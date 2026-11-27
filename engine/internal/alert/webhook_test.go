package alert

import (
	"context"
	"testing"
)

func TestWebhookRefusesInternalTargets(t *testing.T) {
	w := NewWebhook("secret")
	msg := Message{Domain: "example.com", BrandName: "example", Score: 80, Band: "high"}

	for _, target := range []string{
		"http://127.0.0.1:9/hook",
		"http://10.0.0.1:9/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]:9/hook",
	} {
		if err := w.Send(context.Background(), target, msg); err == nil {
			t.Errorf("webhook to %q was not refused; expected an SSRF-blocked error", target)
		}
	}
}
