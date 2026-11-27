package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Telegram sends alert messages via the Bot API.
type Telegram struct {
	token string
	http  *http.Client
}

// NewTelegram returns a Telegram client, or nil when token is empty.
func NewTelegram(token string) *Telegram {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	return &Telegram{
		token: strings.TrimSpace(token),
		http:  &http.Client{Timeout: 10 * time.Second},
	}
}

type telegramSend struct {
	ChatID string `json:"chat_id"`
	Text   string `json:"text"`
}

// Send posts a message to chatID. Returns the API error (which may carry a
// useful "detail" for the channel test endpoint).
func (t *Telegram) Send(ctx context.Context, chatID, text string) error {
	if t == nil {
		return fmt.Errorf("telegram: no bot token configured")
	}
	body, _ := json.Marshal(telegramSend{ChatID: chatID, Text: text})
	endpoint := "https://api.telegram.org/bot" + t.token + "/sendMessage"

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Description string `json:"description"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Description != "" {
			return fmt.Errorf("telegram: %s", apiErr.Description)
		}
		return fmt.Errorf("telegram: status %d", resp.StatusCode)
	}
	return nil
}

// ValidateChatID reports whether a Telegram target looks like a numeric chat id.
func ValidateChatID(v string) bool {
	if v == "" {
		return false
	}
	if v[0] == '-' {
		v = v[1:]
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ValidateWebhookTarget reports whether a webhook target is an http(s) URL.
func ValidateWebhookTarget(v string) bool {
	u, err := url.Parse(v)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
