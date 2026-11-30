package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Coddielam/web-push-demo/backend/internal/store"
)

const (
	sampleEndpoint = "https://updates.push.services.mozilla.com/wpush/v2/gAAAAA"
	sampleP256     = "BNNL5ZaTfK81qhXOx23-wewhigUeFb632jN6LvRWCFH1ubQr77FE_9qV1FuojuRmHP42zmf34rXgW80OvUVDgTk"
	sampleAuth     = "zqbxT6JKstKSY9JKibZLSQ"
)

func TestSubscribeAndNotifyDirect(t *testing.T) {
	server, st, sender := newTestAPI(t, "secret")
	body := subscriptionJSON(sampleEndpoint)
	res := do(t, server, http.MethodPost, "/api/subscriptions", body, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("subscribe status = %d body = %s", res.Code, res.Body.String())
	}

	res = do(t, server, http.MethodPost, "/api/notifications", `{
		"title": "Push Lab",
		"body": "Hello",
		"url": "/",
		"subscription": `+body+`
	}`, map[string]string{"X-Notify-Token": "secret"})
	if res.Code != http.StatusOK {
		t.Fatalf("notify status = %d body = %s", res.Code, res.Body.String())
	}
	var result notifyResult
	decode(t, res, &result)
	if result.Sent != 1 || result.Targeted != 1 || result.Failed != 0 {
		t.Fatalf("result = %#v", result)
	}
	if len(sender.payloads) != 1 || !strings.Contains(string(sender.payloads[0]), `"title":"Push Lab"`) {
		t.Fatalf("payloads = %#v", sender.payloads)
	}
	list, err := st.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("stored = %d err = %v", len(list), err)
	}
}

func TestNotifyBroadcastRemovesExpired(t *testing.T) {
	server, st, sender := newTestAPI(t, "")
	second := "https://fcm.googleapis.com/wp/second"
	for _, endpoint := range []string{sampleEndpoint, second} {
		res := do(t, server, http.MethodPost, "/api/subscriptions", subscriptionJSON(endpoint), nil)
		if res.Code != http.StatusOK {
			t.Fatalf("subscribe %s = %d %s", endpoint, res.Code, res.Body.String())
		}
	}
	sender.mu.Lock()
	sender.status[second] = http.StatusGone
	sender.mu.Unlock()

	res := do(t, server, http.MethodPost, "/api/notifications", `{"title":"All","body":"Devices"}`, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d %s", res.Code, res.Body.String())
	}
	var result notifyResult
	decode(t, res, &result)
	if result.Sent != 1 || result.Removed != 1 || result.Targeted != 2 {
		t.Fatalf("result = %#v", result)
	}
	list, err := st.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Endpoint != sampleEndpoint {
		t.Fatalf("remaining = %#v", list)
	}
}

func TestDelayedNotifyWaitsThenBroadcasts(t *testing.T) {
	server, _, sender := newTestAPI(t, "")
	slept := &sleepLog{}
	server.sleep = slept.Sleep
	res := do(t, server, http.MethodPost, "/api/notifications", `{
		"title": "Later",
		"body": "After you leave",
		"delaySeconds": 20,
		"subscription": `+subscriptionJSON(sampleEndpoint)+`
	}`, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d %s", res.Code, res.Body.String())
	}
	if len(slept.durations) != 1 || slept.durations[0] != 20*time.Second {
		t.Fatalf("sleeps = %#v", slept.durations)
	}
	if len(sender.endpoints) != 1 {
		t.Fatalf("sends = %#v", sender.endpoints)
	}
}

func TestNotifyRejectsBadTokenAndInternalEndpoint(t *testing.T) {
	server, _, sender := newTestAPI(t, "secret")
	res := do(t, server, http.MethodPost, "/api/notifications", `{"title":"Hi","body":"There"}`, nil)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", res.Code)
	}
	res = do(t, server, http.MethodPost, "/api/subscriptions", `{
		"endpoint": "https://169.254.169.254/latest/meta-data",
		"keys": {"p256dh": "`+sampleP256+`", "auth": "`+sampleAuth+`"}
	}`, nil)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("ssrf status = %d %s", res.Code, res.Body.String())
	}
	if len(sender.endpoints) != 0 {
		t.Fatalf("sender was called: %#v", sender.endpoints)
	}
}

func TestCORSAndPublicKey(t *testing.T) {
	server, _, _ := newTestAPI(t, "")
	req := httptest.NewRequest(http.MethodOptions, "/api/subscriptions", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("preflight = %d", res.Code)
	}
	if res.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("acao = %s", res.Header().Get("Access-Control-Allow-Origin"))
	}

	req = httptest.NewRequest(http.MethodOptions, "/api/subscriptions", nil)
	req.Header.Set("Origin", "https://evil.example")
	res = httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("evil preflight = %d", res.Code)
	}

	res = do(t, server, http.MethodGet, "/api/vapid-public-key", "", nil)
	if !strings.Contains(res.Body.String(), `"publicKey":"test-public"`) {
		t.Fatalf("body = %s", res.Body.String())
	}
}

func TestRateLimitAndFullStore(t *testing.T) {
	server, _, _ := newTestAPI(t, "")
	server.limit = 2
	for i := 0; i < 2; i++ {
		res := do(t, server, http.MethodPost, "/api/subscriptions", subscriptionJSON(sampleEndpoint), nil)
		if res.Code != http.StatusOK {
			t.Fatalf("attempt %d = %d %s", i, res.Code, res.Body.String())
		}
	}
	res := do(t, server, http.MethodPost, "/api/subscriptions", subscriptionJSON(sampleEndpoint), nil)
	if res.Code != http.StatusTooManyRequests {
		t.Fatalf("rate status = %d", res.Code)
	}

	limited, store, _ := newTestAPI(t, "")
	limited.maxSubs = 1
	if res := do(t, limited, http.MethodPost, "/api/subscriptions", subscriptionJSON(sampleEndpoint), nil); res.Code != http.StatusOK {
		t.Fatal(res.Body.String())
	}
	res = do(t, limited, http.MethodPost, "/api/subscriptions", subscriptionJSON("https://web.push.apple.com/other"), nil)
	if res.Code != http.StatusInsufficientStorage {
		t.Fatalf("full status = %d %s", res.Code, res.Body.String())
	}
	if err := store.Delete(context.Background(), sampleEndpoint); err != nil {
		t.Fatal(err)
	}
}

func TestExtraPushHost(t *testing.T) {
	server, _, _ := newTestAPI(t, "")
	server.extraHosts = []string{"push.example.test"}
	res := do(t, server, http.MethodPost, "/api/subscriptions", subscriptionJSON("https://push.example.test/device"), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d %s", res.Code, res.Body.String())
	}
}

func newTestAPI(t *testing.T, token string) (*Server, *store.FileStore, *fakeSender) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "subs.json"))
	if err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{status: map[string]int{}}
	server := New(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store:          st,
		Sender:         sender,
		PublicKey:      "test-public",
		AllowedOrigins: []string{"http://localhost:5173"},
		NotifyToken:    token,
		RateLimit:      100,
		Sleep:          func(context.Context, time.Duration) error { return nil },
	})
	return server, st, sender
}

func subscriptionJSON(endpoint string) string {
	return `{
		"endpoint": "` + endpoint + `",
		"keys": {"p256dh": "` + sampleP256 + `", "auth": "` + sampleAuth + `"}
	}`
}

func do(t *testing.T, handler http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func decode(t *testing.T, res *httptest.ResponseRecorder, dest any) {
	t.Helper()
	if err := json.Unmarshal(res.Body.Bytes(), dest); err != nil {
		t.Fatal(err)
	}
}

type fakeSender struct {
	mu        sync.Mutex
	status    map[string]int
	endpoints []string
	payloads  [][]byte
}

func (f *fakeSender) Send(_ context.Context, sub store.Subscription, payload []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpoints = append(f.endpoints, sub.Endpoint)
	f.payloads = append(f.payloads, append([]byte(nil), payload...))
	if status, ok := f.status[sub.Endpoint]; ok {
		return status, nil
	}
	return http.StatusCreated, nil
}

type sleepLog struct {
	mu        sync.Mutex
	durations []time.Duration
}

func (s *sleepLog) Sleep(_ context.Context, d time.Duration) error {
	s.mu.Lock()
	s.durations = append(s.durations, d)
	s.mu.Unlock()
	return nil
}
