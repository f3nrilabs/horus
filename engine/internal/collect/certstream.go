package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// CertstreamClient connects to a Certstream-compatible WebSocket server (such as
// a self-hosted certstream-server-rust or certstream-server-go sidecar) and
// emits normalized domains observed in real-time CT certificates.
type CertstreamClient struct {
	wsURL string
}

// NewCertstreamClient returns nil when wsURL is empty (feature off).
func NewCertstreamClient(wsURL string) *CertstreamClient {
	u := strings.TrimSpace(wsURL)
	if u == "" {
		return nil
	}
	return &CertstreamClient{wsURL: u}
}

type certstreamMsg struct {
	MessageType string `json:"message_type"`
	Data        struct {
		LeafCert struct {
			AllDomains []string `json:"all_domains"`
			Issuer     struct {
				O  string `json:"O"`
				CN string `json:"CN"`
			} `json:"issuer"`
		} `json:"leaf_cert"`
	} `json:"data"`
}

// Run streams certificates until ctx is cancelled, automatically reconnecting
// with exponential backoff. onDomain receives (domain, issuer).
func (c *CertstreamClient) Run(ctx context.Context, onDomain func(domain, issuer string)) error {
	if c == nil {
		return nil
	}
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := c.connectAndRead(ctx, onDomain)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = err
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		if backoff < 60*time.Second {
			backoff *= 2
		}
	}
}

func (c *CertstreamClient) connectAndRead(ctx context.Context, onDomain func(domain, issuer string)) error {
	originURL, err := websocketOrigin(c.wsURL)
	if err != nil {
		return err
	}
	cfg, err := websocket.NewConfig(c.wsURL, originURL)
	if err != nil {
		return err
	}
	cfg.Header.Set("User-Agent", crtshUserAgent)

	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		return err
	}
	defer ws.Close()

	go func() {
		<-ctx.Done()
		_ = ws.Close()
	}()

	var raw string
	for {
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if err := websocket.Message.Receive(ws, &raw); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		var msg certstreamMsg
		if err := json.Unmarshal([]byte(raw), &msg); err != nil {
			continue
		}
		if msg.MessageType != "" && msg.MessageType != "certificate_update" {
			continue
		}
		issuer := msg.Data.LeafCert.Issuer.CN
		if issuer == "" {
			issuer = msg.Data.LeafCert.Issuer.O
		}
		for _, d := range msg.Data.LeafCert.AllDomains {
			d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "*.")
			if norm := NormalizeDomain(d); norm != "" {
				onDomain(norm, issuer)
			}
		}
	}
}

func websocketOrigin(wsURL string) (string, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return "", fmt.Errorf("certstream url: %w", err)
	}
	scheme := "http"
	if strings.EqualFold(u.Scheme, "wss") {
		scheme = "https"
	}
	return scheme + "://" + u.Host, nil
}
