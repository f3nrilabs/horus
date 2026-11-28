package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/api"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// newScreenshotServer builds a server whose evidence dir is ev.
func newScreenshotServer(t *testing.T, ev string) (*store.Store, *httptest.Server) {
	t.Helper()
	cfg := &config.Config{
		SessionSecret:    []byte("0123456789abcdef0123456789abcdef"),
		EvidenceDir:      ev,
		RegistrationOpen: true,
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "horus.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(api.New(cfg, st, alert.New(cfg), logger).Handler())
	t.Cleanup(ts.Close)
	return st, ts
}

func newCookieClient(t *testing.T) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// registerAndBrand registers a fresh user and creates a brand, returning the brand id.
func registerAndBrand(t *testing.T, client *http.Client, base, email string) int64 {
	t.Helper()
	if code, body := post(t, client, base+"/api/register", fmt.Sprintf(`{"email":%q,"password":"correct-horse-battery"}`, email)); code != http.StatusOK {
		t.Fatalf("register %s: %d %s", email, code, body)
	}
	code, body := post(t, client, base+"/api/brands", `{"name":"f3nri","keywords":["f3nri"],"official_domains":["f3nri.com"]}`)
	if code != http.StatusOK {
		t.Fatalf("create brand: %d %s", code, body)
	}
	var b struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil || b.ID == 0 {
		t.Fatalf("create brand body %q err %v", body, err)
	}
	return b.ID
}

// getRaw performs a GET and returns status, body bytes and the Content-Type header.
func getRaw(t *testing.T, client *http.Client, url string) (int, []byte, string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header.Get("Content-Type")
}

func TestFindingScreenshot(t *testing.T) {
	tmp := t.TempDir()
	ev := filepath.Join(tmp, "evidence")
	if err := os.MkdirAll(ev, 0o755); err != nil {
		t.Fatal(err)
	}

	// A fake PNG: the 8-byte signature makes http.DetectContentType report image/png.
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-screenshot-payload")...)
	shotPath := filepath.Join(ev, "shot.png")
	if err := os.WriteFile(shotPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	st, ts := newScreenshotServer(t, ev)

	owner := newCookieClient(t)
	brandID := registerAndBrand(t, owner, ts.URL, "owner@f3nri.com")

	tsNow := time.Now().UTC().Format(time.RFC3339)
	fid, _, err := st.UpsertCandidate(brandID, "f3rn1.com", "homoglyph", tsNow, tsNow)
	if err != nil {
		t.Fatalf("upsert candidate: %v", err)
	}
	if err := st.SetCandidateScreenshot(fid, shotPath); err != nil {
		t.Fatalf("set screenshot: %v", err)
	}
	url := fmt.Sprintf("%s/api/findings/%d/screenshot", ts.URL, fid)

	// Owner gets the bytes back with an image Content-Type.
	code, body, ct := getRaw(t, owner, url)
	if code != http.StatusOK {
		t.Fatalf("owner screenshot: status %d", code)
	}
	if string(body) != string(pngBytes) {
		t.Fatalf("screenshot bytes mismatch: got %q", body)
	}
	if ct != "image/png" {
		t.Fatalf("content-type = %q, want image/png", ct)
	}

	// Unauthenticated -> 401.
	anon := newCookieClient(t)
	if code, _, _ := getRaw(t, anon, url); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated screenshot: status %d, want 401", code)
	}

	// Wrong user -> 404.
	other := newCookieClient(t)
	registerAndBrand(t, other, ts.URL, "other@f3nri.com")
	if code, _, _ := getRaw(t, other, url); code != http.StatusNotFound {
		t.Fatalf("wrong-user screenshot: status %d, want 404", code)
	}

	// A finding with no screenshot -> 404 (never 500).
	fid2, _, err := st.UpsertCandidate(brandID, "plain.com", "substring", tsNow, tsNow)
	if err != nil {
		t.Fatalf("upsert candidate 2: %v", err)
	}
	if code, _, _ := getRaw(t, owner, fmt.Sprintf("%s/api/findings/%d/screenshot", ts.URL, fid2)); code != http.StatusNotFound {
		t.Fatalf("no-screenshot finding: status %d, want 404", code)
	}

	// An absolute path outside the evidence dir -> 404.
	outside := filepath.Join(tmp, "outside.png")
	if err := os.WriteFile(outside, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCandidateScreenshot(fid, outside); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := getRaw(t, owner, url); code != http.StatusNotFound {
		t.Fatalf("outside path screenshot: status %d, want 404", code)
	}

	// A `../` traversal that resolves outside the evidence dir -> 404.
	if err := st.SetCandidateScreenshot(fid, filepath.Join(ev, "..", "outside.png")); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := getRaw(t, owner, url); code != http.StatusNotFound {
		t.Fatalf("dotdot traversal screenshot: status %d, want 404", code)
	}

	// A symlink pointing outside the evidence dir -> 404.
	link := filepath.Join(ev, "link.png")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
	if err := st.SetCandidateScreenshot(fid, link); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := getRaw(t, owner, url); code != http.StatusNotFound {
		t.Fatalf("symlink escape screenshot: status %d, want 404", code)
	}
}
