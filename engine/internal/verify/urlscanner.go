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
//
// Capture is asynchronous by design: real-world scans can take minutes, and a
// scan pass must never block on one. Submit records the Cloudflare task UUID;
// a later pass calls FinishScreenshot to collect the finished capture.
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

// scannerStatus mirrors the v2 result document. The task status is "Finished"
// when the capture is done; the screenshot lives behind task.screenshotURL
// (api.cloudflare.com/.../urlscanner/v2/screenshots/<uuid>), which requires
// the same bearer token to download.
type scannerStatus struct {
	Task struct {
		Status        string `json:"status"`
		ScreenshotURL string `json:"screenshotURL"`
	} `json:"task"`
}

// Submit queues a Cloudflare URL Scanner capture for domain and returns its
// task UUID. Non-blocking: collection happens later via FinishScreenshot.
func (s *Scanner) Submit(ctx context.Context, domain string) (string, error) {
	if s == nil {
		return "", nil
	}
	return s.submit(ctx, domain)
}

// FinishScreenshot performs ONE status check for a submitted capture.
// finished=false means the scan is still queued or running: try again later.
// finished=true with a non-empty path means the screenshot was downloaded.
// finished=true with an empty path means the capture failed and the task
// should be dropped.
func (s *Scanner) FinishScreenshot(ctx context.Context, domain, uuid string) (path string, finished bool, err error) {
	if s == nil {
		return "", true, nil
	}
	shotURL, done, err := s.check(ctx, uuid)
	if err != nil || !done {
		return "", done, err
	}
	if shotURL == "" {
		return "", true, fmt.Errorf("urlscanner: finished without screenshotURL")
	}
	p, err := s.download(ctx, domain, shotURL)
	if err != nil {
		return "", true, err
	}
	return p, true, nil
}

func (s *Scanner) submit(ctx context.Context, domain string) (string, error) {
	// Unlisted: the default visibility is Public, which would list every
	// candidate a customer monitors (and so the brands they watch) in
	// Cloudflare's public scan feed.
	body, _ := json.Marshal(map[string]string{"url": "https://" + domain, "visibility": "Unlisted"})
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

// check performs a single v2 status read. done=true means the task reached a
// terminal state; shotURL is set when it finished successfully.
func (s *Scanner) check(ctx context.Context, uuid string) (shotURL string, done bool, err error) {
	u := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/urlscanner/v2/result/%s", s.accountID, uuid)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", true, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("User-Agent", verifyUserAgent)

	resp, err := s.http.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// 404 while the task propagates; treat as "not ready yet".
		return "", false, fmt.Errorf("urlscanner: status %d", resp.StatusCode)
	}
	var out scannerStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return "", false, err
	}
	switch {
	case strings.EqualFold(out.Task.Status, "finished"):
		return out.Task.ScreenshotURL, true, nil
	case strings.EqualFold(out.Task.Status, "failed"):
		return "", true, fmt.Errorf("urlscanner: scan failed")
	default:
		return "", false, nil
	}
}

func (s *Scanner) download(ctx context.Context, domain, shotURL string) (string, error) {
	if !strings.HasPrefix(shotURL, "https://") {
		return "", fmt.Errorf("urlscanner: refusing non-https screenshot URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shotURL, nil)
	if err != nil {
		return "", err
	}
	// The v2 screenshot URL lives on api.cloudflare.com and requires the same
	// bearer token as the scan endpoints.
	req.Header.Set("Authorization", "Bearer "+s.token)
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
