package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadLocalDefaultsGenerateKeys(t *testing.T) {
	clearConfigEnv(t)
	dir := t.TempDir()
	keys := filepath.Join(dir, "vapid.json")
	t.Setenv("VAPID_KEYS_FILE", keys)
	t.Setenv("SUBSCRIPTIONS_FILE", filepath.Join(dir, "subs.json"))

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.VAPIDKeysGenerated {
		t.Fatal("expected generated keys")
	}
	if err := validateVAPIDKeys(cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(keys)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode = %o", info.Mode().Perm())
	}

	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.VAPIDKeysGenerated {
		t.Fatal("keys were regenerated")
	}
	if again.VAPIDPublicKey != cfg.VAPIDPublicKey || again.VAPIDPrivateKey != cfg.VAPIDPrivateKey {
		t.Fatal("key pair changed across loads")
	}
	if len(cfg.AllowedOrigins) != 2 {
		t.Fatalf("origins = %#v", cfg.AllowedOrigins)
	}
}

func TestLoadCloudRunRequiresKeys(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("K_SERVICE", "push-lab")
	t.Setenv("VAPID_SUBJECT", "mailto:person@example.com")
	if _, err := Load(); err == nil {
		t.Fatal("expected missing VAPID keys to fail on Cloud Run")
	}
}

func TestLoadRejectsPartialKeysAndBadSubject(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("VAPID_PUBLIC_KEY", "abc")
	if _, err := Load(); err == nil {
		t.Fatal("expected partial key pair to fail")
	}

	clearConfigEnv(t)
	t.Setenv("VAPID_SUBJECT", "http://example.com")
	t.Setenv("VAPID_KEYS_FILE", filepath.Join(t.TempDir(), "vapid.json"))
	if _, err := Load(); err == nil {
		t.Fatal("expected http subject to fail")
	}
}

func TestLoadRejectsBadPushHost(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("PUSH_ENDPOINT_HOSTS", "https://evil.example")
	t.Setenv("VAPID_KEYS_FILE", filepath.Join(t.TempDir(), "vapid.json"))
	if _, err := Load(); err == nil {
		t.Fatal("expected URL host entry to fail")
	}
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"PORT",
		"K_SERVICE",
		"VAPID_SUBJECT",
		"VAPID_PUBLIC_KEY",
		"VAPID_PRIVATE_KEY",
		"VAPID_KEYS_FILE",
		"ALLOWED_ORIGINS",
		"PUSH_ENDPOINT_HOSTS",
		"SUBSCRIPTIONS_FILE",
		"NOTIFY_TOKEN",
		"PUSH_TTL",
		"MAX_SUBSCRIPTIONS",
	} {
		t.Setenv(key, "")
	}
}
