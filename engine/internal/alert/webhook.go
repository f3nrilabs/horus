package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"f3nri.com/horus/internal/verify"
)

// Webhook posts alert payloads to a webhook URL with an HMAC signature header
// so the receiver can authenticate the sender (PRD §7.8).
type Webhook struct {
	secret []byte
	http   *http.Client
}

// NewWebhook returns a Webhook client. The secret may be empty (the signature
// header is then computed with an empty key); set HORUS_WEBHOOK_SECRET in
// production.
//
// The webhook target is user-supplied, so the HTTP client reuses the verifier's
// SSRF guard: private/loopback/link-local/metadata addresses are refused on
// connect and on every redirect hop, and connections are pinned to the
// resolved IP.
func NewWebhook(secret string) *Webhook {
	return &Webhook{
		secret: []byte(secret),
		http:   verify.NewSafeHTTPClient(nil, 10*time.Second),
	}
}

type webhookPayload struct {
	Type      string   `json:"type"`
	Domain    string   `json:"domain"`
	Brand     string   `json:"brand"`
	Score     int      `json:"score"`
	Band      string   `json:"band"`
	Why       []string `json:"why"`
	FindingID int64    `json:"finding_id"`
	Timestamp string   `json:"timestamp"`
}

// SignatureHeader is the header carrying the HMAC signature.
const SignatureHeader = "X-Horus-Signature"

// Send posts the message to target and signs the body with HMAC-SHA256.
func (w *Webhook) Send(ctx context.Context, target string, m Message) error {
	payload := webhookPayload{
		Type:      "horus.alert",
		Domain:    m.Domain,
		Brand:     m.BrandName,
		Score:     m.Score,
		Band:      m.Band,
		Why:       m.Why,
		FindingID: m.FindingID,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(SignatureHeader, w.sign(body))

	resp, err := w.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook: status %d", resp.StatusCode)
	}
	return nil
}

func (w *Webhook) sign(body []byte) string {
	mac := hmac.New(sha256.New, w.secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
