package push

import "testing"

func TestEndpointAllowed(t *testing.T) {
	allowed := []string{
		"https://fcm.googleapis.com/wp/example",
		"https://fcm.googleapis.com/fcm/send/example",
		"https://updates.push.services.mozilla.com/wpush/v2/example",
		"https://web.push.apple.com/example",
		"https://wns2-pn1p.notify.windows.com/w/?token=abc",
		"https://push.example.test/sub",
	}
	for _, endpoint := range allowed {
		if !EndpointAllowed(endpoint, []string{"push.example.test"}) {
			t.Errorf("expected allow %s", endpoint)
		}
	}

	rejected := []string{
		"http://fcm.googleapis.com/wp/example",
		"https://example.com/push",
		"https://169.254.169.254/computeMetadata/v1/",
		"https://metadata.google.internal/",
		"https://localhost/push",
		"https://user:pass@fcm.googleapis.com/wp/example",
		"https://fcm.googleapis.com.evil.example/wp/example",
		"not a url",
		"",
	}
	for _, endpoint := range rejected {
		if EndpointAllowed(endpoint, nil) {
			t.Errorf("expected reject %s", endpoint)
		}
	}
}
