package push

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Coddielam/web-push-demo/backend/internal/store"
	"github.com/SherClockHolmes/webpush-go"
)

func TestSenderSignsAndMarksUrgent(t *testing.T) {
	privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	capture := &captureClient{}
	sender := &Sender{
		Subject:    "mailto:push-lab@example.com",
		PublicKey:  publicKey,
		PrivateKey: privateKey,
		TTL:        86400,
		Client:     capture,
	}
	status, err := sender.Send(context.Background(), store.Subscription{
		Endpoint: "https://updates.push.services.mozilla.com/wpush/v2/gAAAAA",
		Keys: store.Keys{
			P256dh: "BNNL5ZaTfK81qhXOx23-wewhigUeFb632jN6LvRWCFH1ubQr77FE_9qV1FuojuRmHP42zmf34rXgW80OvUVDgTk",
			Auth:   "zqbxT6JKstKSY9JKibZLSQ",
		},
	}, []byte(`{"title":"Hi","body":"There","url":"/"}`))
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusCreated {
		t.Fatalf("status = %d", status)
	}
	if capture.header.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("encoding = %s", capture.header.Get("Content-Encoding"))
	}
	if capture.header.Get("Urgency") != "high" {
		t.Fatalf("urgency = %s", capture.header.Get("Urgency"))
	}
	if capture.header.Get("TTL") != "86400" {
		t.Fatalf("ttl = %s", capture.header.Get("TTL"))
	}
	if len(capture.body) == 0 {
		t.Fatal("expected encrypted body")
	}
	sub := jwtClaim(t, capture.header.Get("Authorization"), "sub")
	if sub != "mailto:push-lab@example.com" {
		t.Fatalf("sub = %q", sub)
	}
}

func jwtClaim(t *testing.T, authorization, claim string) string {
	t.Helper()
	token := strings.TrimPrefix(authorization, "vapid t=")
	token, _, _ = strings.Cut(token, ",")
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		t.Fatalf("authorization = %s", authorization)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	value, _ := payload[claim].(string)
	return value
}

type captureClient struct {
	header http.Header
	body   []byte
}

func (c *captureClient) Do(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	c.header = req.Header.Clone()
	c.body = body
	return &http.Response{
		StatusCode: http.StatusCreated,
		Body:       io.NopCloser(strings.NewReader("")),
		Header:     make(http.Header),
	}, nil
}
