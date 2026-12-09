// Package httpapi is the HTTP surface of the push experiment.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Coddielam/web-push-demo/backend/internal/push"
	"github.com/Coddielam/web-push-demo/backend/internal/store"
)

const (
	maxBodyBytes     = 8192
	maxTitleRunes    = 80
	maxBodyRunes     = 240
	maxURLBytes      = 200
	maxDelaySeconds  = 60
	maxPayloadBytes  = 3072
	defaultRateLimit = 30
)

// Store is the subscription persistence the handlers need.
type Store interface {
	Upsert(ctx context.Context, sub store.Subscription) error
	Delete(ctx context.Context, endpoint string) error
	List(ctx context.Context) ([]store.Subscription, error)
}

// Sender delivers one encrypted notification.
type Sender interface {
	Send(ctx context.Context, sub store.Subscription, payload []byte) (status int, err error)
}

// Options configures the API handler.
type Options struct {
	Logger           *slog.Logger
	Store            Store
	Sender           Sender
	PublicKey        string
	AllowedOrigins   []string
	ExtraPushHosts   []string
	NotifyToken      string
	MaxSubscriptions int
	RateLimit        int
	Now              func() time.Time
	Sleep            func(ctx context.Context, d time.Duration) error
}

// Server is the API.
type Server struct {
	log        *slog.Logger
	store      Store
	sender     Sender
	publicKey  string
	origins    map[string]struct{}
	extraHosts []string
	token      string
	maxSubs    int
	limit      int
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) error
	hits       map[string][]time.Time
	hitsMu     sync.Mutex
	slots      chan struct{}
	mux        *http.ServeMux
}

type notifyResult struct {
	Sent     int `json:"sent"`
	Failed   int `json:"failed"`
	Removed  int `json:"removed"`
	Targeted int `json:"targeted"`
}

type notifyRequest struct {
	Title        string              `json:"title"`
	Body         string              `json:"body"`
	URL          string              `json:"url"`
	DelaySeconds int                 `json:"delaySeconds"`
	Subscription *store.Subscription `json:"subscription"`
}

// New builds the API handler.
func New(opts Options) *Server {
	if opts.Store == nil || opts.Sender == nil || opts.PublicKey == "" {
		panic("httpapi: store, sender, and public key are required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.MaxSubscriptions <= 0 {
		opts.MaxSubscriptions = 200
	}
	if opts.RateLimit == 0 {
		opts.RateLimit = defaultRateLimit
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	origins := make(map[string]struct{}, len(opts.AllowedOrigins))
	for _, origin := range opts.AllowedOrigins {
		origins[origin] = struct{}{}
	}
	server := &Server{
		log:        opts.Logger,
		store:      opts.Store,
		sender:     opts.Sender,
		publicKey:  opts.PublicKey,
		origins:    origins,
		extraHosts: opts.ExtraPushHosts,
		token:      opts.NotifyToken,
		maxSubs:    opts.MaxSubscriptions,
		limit:      opts.RateLimit,
		now:        opts.Now,
		sleep:      opts.Sleep,
		hits:       map[string][]time.Time{},
		slots:      make(chan struct{}, 4),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", server.root)
	mux.HandleFunc("GET /api/health", server.health)
	mux.HandleFunc("GET /api/vapid-public-key", server.public)
	mux.HandleFunc("GET /api/subscriptions", server.count)
	mux.HandleFunc("POST /api/subscriptions", server.subscribe)
	mux.HandleFunc("DELETE /api/subscriptions", server.unsubscribe)
	mux.HandleFunc("POST /api/notifications", server.notify)
	server.mux = mux
	return server
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ServeHTTP applies CORS, recovery, and request logging around the routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	start := s.now()
	defer func() {
		if recovered := recover(); recovered != nil {
			s.log.Error("panic", "path", r.URL.Path, "err", recovered)
			if !rec.wrote {
				writeError(rec, http.StatusInternalServerError, "internal error")
			}
		}
		s.log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"ms", s.now().Sub(start).Milliseconds(),
		)
	}()

	rec.Header().Set("X-Content-Type-Options", "nosniff")
	rec.Header().Set("Referrer-Policy", "no-referrer")
	rec.Header().Set("Cache-Control", "no-store")

	if _, ok := s.origins[r.Header.Get("Origin")]; ok {
		rec.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		rec.Header().Set("Vary", "Origin")
		rec.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		rec.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Notify-Token")
		rec.Header().Set("Access-Control-Max-Age", "600")
	}
	if r.Method == http.MethodOptions {
		if _, ok := s.origins[r.Header.Get("Origin")]; !ok {
			writeError(rec, http.StatusForbidden, "origin not allowed")
			return
		}
		rec.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(rec, r)
}

func (s *Server) root(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "Push Lab API\n")
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) public(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"publicKey": s.publicKey})
}

func (s *Server) count(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.List(r.Context())
	if err != nil {
		s.log.Error("list subscriptions", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read subscriptions")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": len(list)})
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	sub, err := s.readSubscription(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	list, err := s.store.List(r.Context())
	if err != nil {
		s.log.Error("list subscriptions", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read subscriptions")
		return
	}
	if !containsEndpoint(list, sub.Endpoint) && len(list) >= s.maxSubs {
		writeError(w, http.StatusInsufficientStorage, "subscription store is full")
		return
	}
	if err := s.store.Upsert(r.Context(), sub); err != nil {
		s.log.Error("save subscription", "err", err)
		writeError(w, http.StatusInternalServerError, "could not save subscription")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil || strings.TrimSpace(req.Endpoint) == "" {
		writeError(w, http.StatusBadRequest, "endpoint is required")
		return
	}
	if err := s.store.Delete(r.Context(), req.Endpoint); err != nil {
		s.log.Error("delete subscription", "err", err)
		writeError(w, http.StatusInternalServerError, "could not delete subscription")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) notify(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	if !tokenOK(s.token, r.Header.Get("X-Notify-Token")) {
		writeError(w, http.StatusUnauthorized, "invalid notify token")
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		writeError(w, http.StatusTooManyRequests, "too many notifications in flight")
		return
	}

	var req notifyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid notification")
		return
	}
	title, bodyText, path, err := normalizeNotification(req.Title, req.Body, req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DelaySeconds < 0 || req.DelaySeconds > maxDelaySeconds {
		writeError(w, http.StatusBadRequest, "delaySeconds must be between 0 and 60")
		return
	}
	if req.Subscription != nil {
		normalized, normErr := normalizeSubscription(*req.Subscription, s.extraHosts)
		if normErr != nil {
			writeError(w, http.StatusBadRequest, normErr.Error())
			return
		}
		req.Subscription = &normalized
		if err := s.store.Upsert(r.Context(), normalized); err != nil {
			s.log.Error("save subscription", "err", err)
			writeError(w, http.StatusInternalServerError, "could not save subscription")
			return
		}
	}

	// The wait stays on this request so Cloud Run keeps CPU allocated, but it
	// does not follow the client context. Closing or backgrounding the PWA
	// must not cancel the send.
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.DelaySeconds)*time.Second+25*time.Second)
	defer cancel()

	direct := req.Subscription != nil && req.DelaySeconds == 0
	var targets []store.Subscription
	if direct {
		targets = []store.Subscription{*req.Subscription}
	} else {
		targets, err = s.store.List(ctx)
		if err != nil {
			s.log.Error("list subscriptions", "err", err)
			writeError(w, http.StatusInternalServerError, "could not read subscriptions")
			return
		}
		if len(targets) == 0 {
			writeError(w, http.StatusBadRequest, "no subscriptions yet")
			return
		}
	}

	payload, err := json.Marshal(map[string]string{
		"title": title,
		"body":  bodyText,
		"url":   path,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode notification")
		return
	}
	if len(payload) > maxPayloadBytes {
		writeError(w, http.StatusBadRequest, "notification is too large")
		return
	}

	if req.DelaySeconds > 0 {
		if err := s.sleep(ctx, time.Duration(req.DelaySeconds)*time.Second); err != nil {
			writeError(w, http.StatusServiceUnavailable, "notification was cancelled")
			return
		}
		targets, err = s.store.List(ctx)
		if err != nil {
			s.log.Error("list subscriptions", "err", err)
			writeError(w, http.StatusInternalServerError, "could not read subscriptions")
			return
		}
	}

	writeJSON(w, http.StatusOK, s.deliver(ctx, targets, payload))
}

func (s *Server) deliver(ctx context.Context, subs []store.Subscription, payload []byte) notifyResult {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	var mu sync.Mutex
	var result notifyResult
	result.Targeted = len(subs)
	var gone []string
	for _, sub := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func(sub store.Subscription) {
			defer wg.Done()
			defer func() { <-sem }()
			status, err := s.sender.Send(ctx, sub, payload)
			mu.Lock()
			defer mu.Unlock()
			if err == nil && status >= 200 && status < 300 {
				result.Sent++
				return
			}
			if status == http.StatusNotFound || status == http.StatusGone {
				result.Removed++
				gone = append(gone, sub.Endpoint)
				return
			}
			result.Failed++
			s.log.Warn("push failed", "host", endpointHost(sub.Endpoint), "status", status, "err", err)
		}(sub)
	}
	wg.Wait()
	for _, endpoint := range gone {
		if err := s.store.Delete(context.Background(), endpoint); err != nil {
			s.log.Error("delete expired subscription", "host", endpointHost(endpoint), "err", err)
		}
	}
	return result
}

func (s *Server) readSubscription(w http.ResponseWriter, r *http.Request) (store.Subscription, error) {
	var sub store.Subscription
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&sub); err != nil {
		return store.Subscription{}, errors.New("invalid subscription")
	}
	return normalizeSubscription(sub, s.extraHosts)
}

func (s *Server) allow(w http.ResponseWriter, r *http.Request) bool {
	if s.limit < 0 {
		return true
	}
	key := clientIP(r) + " " + r.Method + " " + r.URL.Path
	now := s.now()
	cutoff := now.Add(-time.Minute)
	s.hitsMu.Lock()
	defer s.hitsMu.Unlock()
	previous := s.hits[key]
	kept := previous[:0]
	for _, hit := range previous {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	if len(kept) >= s.limit {
		s.hits[key] = kept
		writeError(w, http.StatusTooManyRequests, "too many requests")
		return false
	}
	s.hits[key] = append(kept, now)
	return true
}

func normalizeSubscription(sub store.Subscription, extraHosts []string) (store.Subscription, error) {
	sub.Endpoint = strings.TrimSpace(sub.Endpoint)
	sub.Keys.P256dh = strings.TrimSpace(sub.Keys.P256dh)
	sub.Keys.Auth = strings.TrimSpace(sub.Keys.Auth)
	if len(sub.Endpoint) > 2048 || !push.EndpointAllowed(sub.Endpoint, extraHosts) {
		return store.Subscription{}, errors.New("endpoint is not from a known push service")
	}
	p256, err := decodeKey(sub.Keys.P256dh)
	if err != nil || len(p256) != 65 {
		return store.Subscription{}, errors.New("p256dh key is invalid")
	}
	auth, err := decodeKey(sub.Keys.Auth)
	if err != nil || len(auth) != 16 {
		return store.Subscription{}, errors.New("auth key is invalid")
	}
	return sub, nil
}

func normalizeNotification(title, body, rawURL string) (string, string, string, error) {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if title == "" || utf8.RuneCountInString(title) > maxTitleRunes || !plainText(title, false) {
		return "", "", "", errors.New("title must be 1 to 80 characters")
	}
	if utf8.RuneCountInString(body) > maxBodyRunes || !plainText(body, true) {
		return "", "", "", errors.New("body must be 240 characters or fewer")
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		rawURL = "/"
	}
	if len(rawURL) > maxURLBytes || !strings.HasPrefix(rawURL, "/") || strings.HasPrefix(rawURL, "//") || strings.ContainsAny(rawURL, "\\\u0000\r\n ") {
		return "", "", "", errors.New("url must be a path on this app")
	}
	return title, body, rawURL, nil
}

func plainText(value string, allowNewline bool) bool {
	for _, r := range value {
		if r == '\n' && allowNewline {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func decodeKey(value string) ([]byte, error) {
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return nil, errors.New("empty")
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(value); err == nil {
		return decoded, nil
	}
	if decoded, err := base64.URLEncoding.DecodeString(value); err == nil {
		return decoded, nil
	}
	return base64.StdEncoding.DecodeString(value)
}

func tokenOK(want, got string) bool {
	if want == "" {
		return true
	}
	sumWant := sha256.Sum256([]byte(want))
	sumGot := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(sumWant[:], sumGot[:]) == 1
}

func containsEndpoint(subs []store.Subscription, endpoint string) bool {
	for _, sub := range subs {
		if sub.Endpoint == endpoint {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
		if first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func endpointHost(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status = status
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
	}
	return w.ResponseWriter.Write(body)
}
