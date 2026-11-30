package push

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Coddielam/web-push-demo/backend/internal/store"
	"github.com/SherClockHolmes/webpush-go"
)

// Sender delivers an encrypted Web Push message.
type Sender struct {
	Subject    string
	PublicKey  string
	PrivateKey string
	TTL        int
	Client     webpush.HTTPClient
}

// Send posts one notification. The status is the push service's HTTP status.
// A transport or encryption failure returns a non-nil error and status 0.
func (s *Sender) Send(ctx context.Context, sub store.Subscription, payload []byte) (int, error) {
	client := s.Client
	if client == nil {
		client = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys: webpush.Keys{
			P256dh: sub.Keys.P256dh,
			Auth:   sub.Keys.Auth,
		},
	}, &webpush.Options{
		HTTPClient:      client,
		Subscriber:      vapidSubscriber(s.Subject),
		VAPIDPublicKey:  s.PublicKey,
		VAPIDPrivateKey: s.PrivateKey,
		TTL:             s.TTL,
		Urgency:         webpush.UrgencyHigh,
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// vapidSubscriber matches the contact string this library expects.
// webpush-go prepends "mailto:" unless the value already starts with "https:".
func vapidSubscriber(subject string) string {
	subject = strings.TrimSpace(subject)
	return strings.TrimPrefix(subject, "mailto:")
}
