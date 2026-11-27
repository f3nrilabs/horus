package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Scanner captures screenshots of candidates via the Cloudflare URL Scanner
// API. It is entirely optional: when HORUS_CF_API_TOKEN / HORUS_CF_ACCOUNT_ID
// are unset, NewScanner returns nil and screenshots are skipped silently
// (PRD §7.6).
type Scanner struct {
	token       string
	accountID   string
	http        *http.Client
	evidenceDir string
}

// NewScanner returns a Scanner, or nil when the Cloudflare env vars are unset.
func NewScanner(token, accountID, evidenceDir string) *Scanner {
	if token == "" || accountID == "" {
		return nil
	}
	return &Scanner{
		token:       token,
		accountID:   accountID,
		http:        &http.Client{Timeout: 30 * time.Second},
		evidenceDir: evidenceDir,
	}
}

type scannerSubmit struct {
	Success bool `json:"success"`
	Result  struct {
		UUID string `json:"uuid"`
	} `json:"result"`
}

type scannerStatus struct {
	Success bool `json:"success"`
	Result  struct {
		Task struct {
			Status     string `json:"status"`
			Screenshot string `json:"screenshot"`
		} `json:"task"`
		Page struct {
			Screenshot string `json:"screenshot"`
		} `json:"page"`
		Screenshot string `json:"screenshot"`
	} `json:"result"`
}

// Screenshot captures and stores a screenshot of domain. It returns the stored
// relative path, or "" when the capture could not be completed. It never
// returns a fatal error: screenshot failure must not block a scan.
func (s *Scanner) Screenshot(ctx context.Context, domain string) (string, error) {
	if s == nil {
		return "", nil
	}

	uuid, err := s.submit(ctx, domain)
	if err != nil {
		return "", err
	}
	shotURL, err := s.poll(ctx, uuid)
	if err != nil {
		return "", err
	}
	if shotURL == "" {
		return "", fmt.Errorf("urlscanner: no screenshot URL in result")
	}
	return s.download(ctx, domain, shotURL)
}

func (s *Scanner) submit(ctx context.Context, domain string) (string, error) {
	body, _ := json.Marshal(map[string]string{"url": "https://" + domain})
	u := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/urlscanner/scan", s.accountID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", verifyUserAgent)

	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("urlscanner: submit status %d", resp.StatusCode)
	}
	var out scannerSubmit
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	if !out.Success || out.Result.UUID == "" {
		return "", fmt.Errorf("urlscanner: submit failed")
	}
	return out.Result.UUID, nil
}

func (s *Scanner) poll(ctx context.Context, uuid string) (string, error) {
	u := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/urlscanner/scan/%s", s.accountID, uuid)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+s.token)
		req.Header.Set("User-Agent", verifyUserAgent)

		resp, err := s.http.Do(req)
		if err != nil {
			return "", err
		}
		var out scannerStatus
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		if !out.Success {
			return "", fmt.Errorf("urlscanner: poll failed")
		}
		switch out.Result.Task.Status {
		case "finished":
			return firstNonEmpty(out.Result.Task.Screenshot, out.Result.Page.Screenshot, out.Result.Screenshot), nil
		case "failed":
			return "", fmt.Errorf("urlscanner: scan failed")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return "", fmt.Errorf("urlscanner: poll timed out")
}

func (s *Scanner) download(ctx context.Context, domain, shotURL string) (string, error) {
	if !strings.HasPrefix(shotURL, "https://") {
		return "", fmt.Errorf("urlscanner: refusing non-https screenshot URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shotURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", verifyUserAgent)

	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("urlscanner: screenshot status %d", resp.StatusCode)
	}

	if err := os.MkdirAll(s.evidenceDir, 0o755); err != nil {
		return "", err
	}
	name := sanitizeName(domain) + "-" + fmt.Sprintf("%d", time.Now().UnixNano()) + ".png"
	path := filepath.Join(s.evidenceDir, name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 20<<20)); err != nil {
		return "", err
	}
	return path, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "domain"
	}
	return b.String()
}
