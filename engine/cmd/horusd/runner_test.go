package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/collect"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// lastRun returns status and detail of the most recent scan run.
func lastRun(t *testing.T, path string) (string, map[string]any) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	status, err := st.LastScanStatus()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var detail string
	if err := db.QueryRow(`SELECT COALESCE(detail, '') FROM scan_runs ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	d := map[string]any{}
	_ = json.Unmarshal([]byte(detail), &d)
	return status, d
}

func newTestRunner(t *testing.T, withBrand bool, crtStatus int, nrdBody string, nrdStatus int) (*Runner, string) {
	t.Helper()
	crt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(crtStatus)
		if crtStatus == http.StatusOK {
			_, _ = io.WriteString(w, "[]")
		}
	}))
	t.Cleanup(crt.Close)
	nrd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(nrdStatus)
		_, _ = io.WriteString(w, nrdBody)
	}))
	t.Cleanup(nrd.Close)

	path := filepath.Join(t.TempDir(), "horus.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if withBrand {
		uid, err := st.CreateUser("owner@example.invalid", "x", now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateBrand(uid, "acme", `["acmebank"]`, `["acmebank.invalid"]`, now()); err != nil {
			t.Fatal(err)
		}
	}
	// Sane verifier limits; the official domain is on .invalid (RFC 2606) so
	// the baseline fetch fails fast without touching the network.
	cfg := &config.Config{DNSQPS: 10, HTTPTimeout: 2 * time.Second}
	r := newRunner(cfg, st, alert.New(cfg), slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.crt = collect.NewCRTClientWithBase(crt.URL)
	r.nrd = collect.NewNRDClient(nrd.URL)
	return r, path
}

func TestRunStatusIdleWithoutBrands(t *testing.T) {
	r, path := newTestRunner(t, false, http.StatusOK, "", http.StatusOK)
	if err := r.Run(context.Background(), "full"); err != nil {
		t.Fatal(err)
	}
	if status, _ := lastRun(t, path); status != scanIdle {
		t.Fatalf("status = %q, want %q", status, scanIdle)
	}
}

func TestRunStatusOK(t *testing.T) {
	r, path := newTestRunner(t, true, http.StatusOK, "example.com\n", http.StatusOK)
	if err := r.Run(context.Background(), "full"); err != nil {
		t.Fatal(err)
	}
	status, d := lastRun(t, path)
	if status != scanOK {
		t.Fatalf("status = %q, want %q (detail %v)", status, scanOK, d)
	}
	if _, has := d["errors"]; has {
		t.Fatalf("ok run must not carry errors: %v", d)
	}
}

func TestRunStatusPartialWhenCTFails(t *testing.T) {
	// 400 is not retried, so the test does not wait on backoff.
	r, path := newTestRunner(t, true, http.StatusBadRequest, "example.com\n", http.StatusOK)
	if err := r.Run(context.Background(), "full"); err != nil {
		t.Fatal(err)
	}
	status, d := lastRun(t, path)
	if status != scanPartial {
		t.Fatalf("status = %q, want %q (detail %v)", status, scanPartial, d)
	}
	errs, _ := d["errors"].(map[string]any)
	if errs["ct"] == nil || errs["nrd"] != nil {
		t.Fatalf("want a ct error only, got %v", d["errors"])
	}
}

func TestRunStatusErrorWhenEveryCollectorFails(t *testing.T) {
	r, path := newTestRunner(t, true, http.StatusBadRequest, "", http.StatusForbidden)
	if err := r.Run(context.Background(), "full"); err != nil {
		t.Fatal(err)
	}
	status, d := lastRun(t, path)
	if status != scanError {
		t.Fatalf("status = %q, want %q (detail %v)", status, scanError, d)
	}
	errs, _ := d["errors"].(map[string]any)
	if errs["ct"] == nil || errs["nrd"] == nil {
		t.Fatalf("want ct and nrd errors, got %v", d["errors"])
	}
}
