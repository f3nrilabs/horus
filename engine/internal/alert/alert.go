// Package alert dispatches findings to configured alert channels (Telegram and
// webhook) and owns the alert rate-limiting decision.
package alert

import (
	"context"
	"time"

	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/score"
)

// Target is a single alert destination.
type Target struct {
	Kind   string // "telegram" or "webhook"
	Target string // telegram chat id or webhook URL
}

// Message is the content of an alert.
type Message struct {
	Domain    string
	BrandName string
	Score     int
	Band      string
	Why       []string
	FindingID int64
}

// Dispatcher sends alerts to the configured channels.
type Dispatcher struct {
	cfg      *config.Config
	telegram *Telegram
	webhook  *Webhook
}

// New builds a Dispatcher. Telegram is nil when no bot token is configured.
func New(cfg *config.Config) *Dispatcher {
	return &Dispatcher{
		cfg:      cfg,
		telegram: NewTelegram(cfg.TelegramBotToken),
		webhook:  NewWebhook(cfg.WebhookSecret),
	}
}

// ShouldAlert decides whether a candidate with the given score should be
// alerted now, given its last-alert state. Rules (PRD §7.8):
//
//   - score below minScore never alerts;
//   - never-alerted candidates alert;
//   - more than 24h since the last alert alerts again;
//   - within 24h, only a score-band change re-alerts.
func ShouldAlert(now time.Time, lastAlertedAt, lastBand string, scoreVal, minScore int) bool {
	if scoreVal < minScore {
		return false
	}
	if lastAlertedAt == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, lastAlertedAt)
	if err != nil {
		return true // unparseable -> treat as never alerted
	}
	if now.Sub(t) >= 24*time.Hour {
		return true
	}
	return score.Band(scoreVal) != lastBand
}

// Send dispatches msg to every target. Telegram targets need a configured bot
// token; webhook targets need the webhook secret. Failures are collected and
// returned (one per target) but never abort the scan.
func (d *Dispatcher) Send(ctx context.Context, targets []Target, msg Message) []error {
	var errs []error
	for _, t := range targets {
		switch t.Kind {
		case "telegram":
			if d.telegram == nil {
				continue // no token -> silently skip telegram
			}
			if err := d.telegram.Send(ctx, t.Target, telegramText(msg)); err != nil {
				errs = append(errs, err)
			}
		case "webhook":
			if d.webhook == nil {
				continue
			}
			if err := d.webhook.Send(ctx, t.Target, msg); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

// telegramText renders the plain-language alert body (PRD §7.8: domain +
// score + why + evidence link).
func telegramText(m Message) string {
	text := "Horus alert: " + m.Domain + "\n"
	text += "Brand: " + m.BrandName + "\n"
	text += "Score: " + itoa(m.Score) + " (" + m.Band + ")\n"
	if len(m.Why) > 0 {
		text += "Why: " + joinWhy(m.Why) + "\n"
	}
	text += "https://" + m.Domain
	return text
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func joinWhy(why []string) string {
	out := ""
	for i, w := range why {
		if i > 0 {
			out += "; "
		}
		out += w
	}
	return out
}
