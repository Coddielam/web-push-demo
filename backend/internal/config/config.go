// Package config loads the API process settings.
// VAPID keys come from the environment on Cloud Run. Locally, a missing
// key pair is created once and reused from a file so subscriptions survive
// restarts of the dev server.
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SherClockHolmes/webpush-go"
)

const (
	defaultPort        = "8080"
	defaultSubject     = "mailto:push-lab@localhost"
	defaultTTL         = 86400
	defaultMaxSubs     = 200
	maxTTL             = 2419200
	vapidPublicLength  = 65
	vapidPrivateLength = 32
)

// Config is the process configuration.
type Config struct {
	Port               string
	VAPIDPublicKey     string
	VAPIDPrivateKey    string
	VAPIDSubject       string
	VAPIDKeysFile      string
	VAPIDKeysGenerated bool
	AllowedOrigins     []string
	ExtraPushHosts     []string
	SubscriptionsFile  string
	NotifyToken        string
	PushTTL            int
	MaxSubscriptions   int
}

type vapidFile struct {
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey"`
}

// Load reads configuration from the environment.
func Load() (Config, error) {
	port := getenv("PORT", defaultPort)
	if _, err := strconv.Atoi(port); err != nil || strings.TrimSpace(port) == "" {
		return Config{}, errors.New("PORT must be a number")
	}

	subject := strings.TrimSpace(os.Getenv("VAPID_SUBJECT"))
	if subject == "" {
		if onCloudRun() {
			return Config{}, errors.New("VAPID_SUBJECT is required on Cloud Run (mailto:you@example.com or an https URL)")
		}
		subject = defaultSubject
	}
	if err := validateSubject(subject); err != nil {
		return Config{}, err
	}

	publicKey := strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY"))
	privateKey := strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY"))
	keysFile := strings.TrimSpace(os.Getenv("VAPID_KEYS_FILE"))
	generated := false
	switch {
	case (publicKey == "") != (privateKey == ""):
		return Config{}, errors.New("set both VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY")
	case publicKey == "":
		if keysFile == "" {
			if onCloudRun() {
				return Config{}, errors.New("set VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY on Cloud Run")
			}
			keysFile = filepath.Join("data", "vapid.json")
		}
		var err error
		publicKey, privateKey, generated, err = loadOrCreateVAPID(keysFile)
		if err != nil {
			return Config{}, err
		}
	}
	if err := validateVAPIDKeys(publicKey, privateKey); err != nil {
		return Config{}, err
	}

	origins := splitCSV(os.Getenv("ALLOWED_ORIGINS"))
	if len(origins) == 0 && !onCloudRun() {
		origins = []string{"http://localhost:5173", "http://127.0.0.1:5173"}
	}

	extraHosts, err := parseHosts(splitCSV(os.Getenv("PUSH_ENDPOINT_HOSTS")))
	if err != nil {
		return Config{}, err
	}

	subsFile := strings.TrimSpace(os.Getenv("SUBSCRIPTIONS_FILE"))
	if subsFile == "" {
		if onCloudRun() {
			subsFile = "/tmp/web-push-subscriptions.json"
		} else {
			subsFile = filepath.Join("data", "subscriptions.json")
		}
	}

	ttl, err := getenvInt("PUSH_TTL", defaultTTL)
	if err != nil {
		return Config{}, err
	}
	if ttl < 0 || ttl > maxTTL {
		return Config{}, fmt.Errorf("PUSH_TTL must be between 0 and %d", maxTTL)
	}
	maxSubs, err := getenvInt("MAX_SUBSCRIPTIONS", defaultMaxSubs)
	if err != nil {
		return Config{}, err
	}
	if maxSubs < 1 || maxSubs > 100000 {
		return Config{}, errors.New("MAX_SUBSCRIPTIONS must be between 1 and 100000")
	}

	return Config{
		Port:               port,
		VAPIDPublicKey:     publicKey,
		VAPIDPrivateKey:    privateKey,
		VAPIDSubject:       subject,
		VAPIDKeysFile:      keysFile,
		VAPIDKeysGenerated: generated,
		AllowedOrigins:     origins,
		ExtraPushHosts:     extraHosts,
		SubscriptionsFile:  subsFile,
		NotifyToken:        os.Getenv("NOTIFY_TOKEN"),
		PushTTL:            ttl,
		MaxSubscriptions:   maxSubs,
	}, nil
}

func onCloudRun() bool {
	return os.Getenv("K_SERVICE") != ""
}

func validateSubject(subject string) error {
	if strings.HasPrefix(subject, "mailto:") {
		rest := strings.TrimPrefix(subject, "mailto:")
		if rest == "" || strings.ContainsAny(rest, " \t\r\n") {
			return errors.New("VAPID_SUBJECT is not a usable mailto address")
		}
		return nil
	}
	if strings.HasPrefix(subject, "https://") && !strings.ContainsAny(subject, " \t\r\n") && len(subject) > len("https://") {
		return nil
	}
	return errors.New("VAPID_SUBJECT must be a mailto: address or an https URL")
}

func validateVAPIDKeys(publicKey, privateKey string) error {
	public, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil || len(public) != vapidPublicLength {
		return errors.New("VAPID_PUBLIC_KEY must be the base64url uncompressed P-256 public key")
	}
	private, err := base64.RawURLEncoding.DecodeString(privateKey)
	if err != nil || len(private) != vapidPrivateLength {
		return errors.New("VAPID_PRIVATE_KEY must be the base64url P-256 private scalar")
	}
	return nil
}

func loadOrCreateVAPID(path string) (string, string, bool, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		var file vapidFile
		if err := json.Unmarshal(raw, &file); err != nil {
			return "", "", false, fmt.Errorf("read %s: %w", path, err)
		}
		return file.PublicKey, file.PrivateKey, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", "", false, err
	}
	privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return "", "", false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", "", false, err
	}
	body, err := json.MarshalIndent(vapidFile{PublicKey: publicKey, PrivateKey: privateKey}, "", "  ")
	if err != nil {
		return "", "", false, err
	}
	body = append(body, '\n')
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return "", "", false, err
	}
	return publicKey, privateKey, true, nil
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number", key)
	}
	return value, nil
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseHosts(hosts []string) ([]string, error) {
	for _, host := range hosts {
		if strings.Contains(host, "://") || strings.Contains(host, "/") || strings.Contains(host, " ") {
			return nil, fmt.Errorf("PUSH_ENDPOINT_HOSTS entry %q must be a hostname", host)
		}
	}
	return hosts, nil
}
