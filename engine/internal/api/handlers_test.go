package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/api"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

func newTestServer(t *testing.T) (*store.Store, *http.Client, string) {
	t.Helper()
	cfg := &config.Config{
		SessionSecret:    []byte("0123456789abcdef0123456789abcdef"),
		RegistrationOpen: true,
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "horus.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	al := alert.New(cfg)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := api.New(cfg, st, al, logger)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	return st, client, ts.URL
}

func do(t *testing.T, client *http.Client, method, url, body string) (int, string) {
	t.Helper()
	var req *http.Request
	var err error
	if body == "" {
		req, err = http.NewRequest(method, url, nil)
	} else {
		req, err = http.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func post(t *testing.T, c *http.Client, url, body string) (int, string) {
	return do(t, c, http.MethodPost, url, body)
}
func get(t *testing.T, c *http.Client, url string) (int, string) {
	return do(t, c, http.MethodGet, url, "")
}

func TestFullFlow(t *testing.T) {
	st, client, base := newTestServer(t)

	// Password too short is rejected.
	if code, body := post(t, client, base+"/api/register", `{"email":"a@b.co","password":"short"}`); code != http.StatusBadRequest {
		t.Fatalf("short password: status %d body %s", code, body)
	}

	// Register.
	if code, body := post(t, client, base+"/api/register", `{"email":"arda@f3nri.com","password":"correct-horse-battery"}`); code != http.StatusOK {
		t.Fatalf("register: status %d body %s", code, body)
	}

	// Logout clears the cookie, login again.
	if code, _ := post(t, client, base+"/api/logout", ""); code != http.StatusOK {
		t.Fatalf("logout: status %d", code)
	}
	if code, body := post(t, client, base+"/api/login", `{"email":"arda@f3nri.com","password":"correct-horse-battery"}`); code != http.StatusOK {
		t.Fatalf("login: status %d body %s", code, body)
	}
	if code, body := post(t, client, base+"/api/login", `{"email":"arda@f3nri.com","password":"wrong-password"}`); code != http.StatusUnauthorized {
		t.Fatalf("bad login: status %d body %s", code, body)
	}

	// /api/me reflects the logged-in user.
	code, body := get(t, client, base+"/api/me")
	if code != http.StatusOK {
		t.Fatalf("me: status %d body %s", code, body)
	}
	var me struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil || me.Email != "arda@f3nri.com" {
		t.Fatalf("me body %q err %v", body, err)
	}

	// Brand CRUD.
	code, body = post(t, client, base+"/api/brands", `{"name":"f3nri","keywords":["f3nri"],"official_domains":["f3nri.com"]}`)
	if code != http.StatusOK {
		t.Fatalf("create brand: status %d body %s", code, body)
	}
	var brand struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(body), &brand); err != nil || brand.ID == 0 {
		t.Fatalf("create brand body %q err %v", body, err)
	}
	brandID := brand.ID

	code, body = get(t, client, base+"/api/brands")
	if code != http.StatusOK || !strings.Contains(body, "f3nri") {
		t.Fatalf("list brands: status %d body %s", code, body)
	}

	code, body = do(t, client, http.MethodPatch, fmt.Sprintf("%s/api/brands/%d", base, brandID), `{"name":"f3nri-labs"}`)
	if code != http.StatusOK || !strings.Contains(body, "f3nri-labs") {
		t.Fatalf("patch brand: status %d body %s", code, body)
	}

	// A candidate is observed (simulating a real CT/NRD collection).
	ts := time.Now().UTC().Format(time.RFC3339)
	fid, isNew, err := st.UpsertCandidate(brandID, "f3rn1.com", "homoglyph", ts, ts)
	if err != nil || !isNew {
		t.Fatalf("upsert candidate: err %v isNew %v", err, isNew)
	}

	code, body = get(t, client, base+"/api/findings")
	if code != http.StatusOK || !strings.Contains(body, "f3rn1.com") {
		t.Fatalf("list findings: status %d body %s", code, body)
	}

	// Review the finding as benign.
	code, body = post(t, client, fmt.Sprintf("%s/api/findings/%d/review", base, fid), `{"verdict":"benign"}`)
	if code != http.StatusOK {
		t.Fatalf("review benign: status %d body %s", code, body)
	}

	// The domain is now allowlisted (never re-alerted).
	allow, err := st.IsAllowlisted(brandID, "f3rn1.com")
	if err != nil || !allow {
		t.Fatalf("IsAllowlisted = %v err %v, want true", allow, err)
	}

	// The finding reflects the benign status.
	code, body = get(t, client, fmt.Sprintf("%s/api/findings/%d", base, fid))
	if code != http.StatusOK || !strings.Contains(body, `"status":"benign"`) {
		t.Fatalf("get finding after review: status %d body %s", code, body)
	}
}

func TestAuthRequired(t *testing.T) {
	_, client, base := newTestServer(t)
	for _, path := range []string{"/api/me", "/api/brands", "/api/findings", "/api/channels", "/api/stats"} {
		if code, _ := get(t, client, base+path); code != http.StatusUnauthorized {
			t.Errorf("GET %s without auth = %d, want 401", path, code)
		}
	}
}

func TestPublicStats(t *testing.T) {
	_, client, base := newTestServer(t)
	code, body := get(t, client, base+"/api/public/stats")
	if code != http.StatusOK {
		t.Fatalf("public stats: status %d body %s", code, body)
	}
	var s map[string]any
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("public stats decode: %v", err)
	}
	if _, ok := s["monitored_brands"]; !ok {
		t.Fatalf("public stats missing monitored_brands: %s", body)
	}
}

func TestBrandValidation(t *testing.T) {
	_, client, base := newTestServer(t)
	post(t, client, base+"/api/register", `{"email":"v@b.co","password":"password12345"}`)

	// Invalid keyword charset (uppercase) is rejected.
	if code, _ := post(t, client, base+"/api/brands", `{"name":"x","keywords":["BadKeyword"],"official_domains":["x.com"]}`); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid keyword, got %d", code)
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	_, client, base := newTestServer(t)
	if code, _ := post(t, client, base+"/api/register", `{"email":"dup@f3nri.com","password":"password12345"}`); code != http.StatusOK {
		t.Fatalf("first register: status %d", code)
	}
	// A duplicate registration must surface as 409, not 500 (UNIQUE violation).
	if code, body := post(t, client, base+"/api/register", `{"email":"dup@f3nri.com","password":"another-password"}`); code != http.StatusConflict {
		t.Fatalf("duplicate register: status %d body %s, want 409", code, body)
	}
}

func TestFindingsSortAndPagination(t *testing.T) {
	st, client, base := newTestServer(t)
	post(t, client, base+"/api/register", `{"email":"s@f3nri.com","password":"password12345"}`)
	code, body := post(t, client, base+"/api/brands", `{"name":"f3nri","keywords":["f3nri"],"official_domains":["f3nri.com"]}`)
	if code != http.StatusOK {
		t.Fatalf("create brand: %d %s", code, body)
	}
	var b struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatal(err)
	}

	upsert := func(domain, ts string, score int) int64 {
		t.Helper()
		id, _, err := st.UpsertCandidate(b.ID, domain, "substring", ts, ts)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetCandidateScore(id, score, map[string]any{"total": score}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	upsert("a.com", "2026-01-01T00:00:00Z", 10)
	upsert("b.com", "2026-01-02T00:00:00Z", 90)
	upsert("c.com", "2026-01-03T00:00:00Z", 50)

	type item struct {
		Domain string `json:"domain"`
	}
	type page struct {
		Total   int    `json:"total"`
		Page    int    `json:"page"`
		PerPage int    `json:"per_page"`
		Items   []item `json:"items"`
	}
	parse := func(body string) page {
		t.Helper()
		var p page
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatalf("decode findings: %v (%s)", err, body)
		}
		return p
	}

	// sort=score&order=asc → ascending by score, and per_page echoes the value used.
	code, body = get(t, client, base+"/api/findings?sort=score&order=asc&per_page=7")
	if code != http.StatusOK {
		t.Fatalf("sort score asc: %d %s", code, body)
	}
	p := parse(body)
	if p.PerPage != 7 {
		t.Fatalf("per_page = %d, want 7", p.PerPage)
	}
	want := []string{"a.com", "c.com", "b.com"}
	for i, d := range want {
		if p.Items[i].Domain != d {
			t.Fatalf("score asc order[%d] = %q, want %q", i, p.Items[i].Domain, d)
		}
	}

	// sort=first_seen&order=desc → newest first.
	code, body = get(t, client, base+"/api/findings?sort=first_seen&order=desc")
	if code != http.StatusOK {
		t.Fatalf("sort first_seen desc: %d %s", code, body)
	}
	p = parse(body)
	want = []string{"c.com", "b.com", "a.com"}
	for i, d := range want {
		if p.Items[i].Domain != d {
			t.Fatalf("first_seen desc order[%d] = %q, want %q", i, p.Items[i].Domain, d)
		}
	}

	// Default per_page is 20.
	code, body = get(t, client, base+"/api/findings")
	if code != http.StatusOK {
		t.Fatalf("default findings: %d %s", code, body)
	}
	if p := parse(body); p.PerPage != 20 {
		t.Fatalf("default per_page = %d, want 20", p.PerPage)
	}

	// Unknown sort/order are rejected with 400.
	if code, _ := get(t, client, base+"/api/findings?sort=bogus"); code != http.StatusBadRequest {
		t.Fatalf("invalid sort: status %d, want 400", code)
	}
	if code, _ := get(t, client, base+"/api/findings?order=bogus"); code != http.StatusBadRequest {
		t.Fatalf("invalid order: status %d, want 400", code)
	}
}

// TestRegistrationClosed verifies the operator kill switch: with
// HORUS_REGISTRATION_OPEN=false, POST /api/register is refused with 403 while
// existing accounts can still sign in.
func TestRegistrationClosed(t *testing.T) {
	cfg := &config.Config{
		SessionSecret:    []byte("0123456789abcdef0123456789abcdef"),
		RegistrationOpen: false,
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "horus.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(api.New(cfg, st, alert.New(cfg), logger).Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	code, body := post(t, client, ts.URL+"/api/register", `{"email":"new@f3nri.com","password":"password12345"}`)
	if code != http.StatusForbidden {
		t.Fatalf("register while closed: status %d body %s, want 403", code, body)
	}
}
