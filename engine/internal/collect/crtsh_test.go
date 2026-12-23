package collect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCRTClient_ExhaustedRetriesWrapLastError(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := NewCRTClientWithBase(srv.URL)
	c.baseBackoff = time.Millisecond

	_, err := c.Query(context.Background(), 1, "f3nri")
	if err == nil {
		t.Fatal("expected error after exhausting retries, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "giving up after 5 attempts") {
		t.Fatalf("unexpected error message: %q", msg)
	}
	if !strings.Contains(msg, "status 503") {
		t.Fatalf("expected wrapped last error with status 503, got: %q", msg)
	}
	if strings.Contains(msg, "%!w(<nil>)") {
		t.Fatalf("error message contains nil wrap bug: %q", msg)
	}
	if got := hits.Load(); got != 5 {
		t.Fatalf("expected 5 attempts, got %d", got)
	}
}

func TestCRTClient_Retries429ThenSucceeds(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"issuer_name":"CN=Test","common_name":"f3nri.example","name_value":"f3nri.example","entry_timestamp":"2026-12-24T00:00:00","not_before":"2026-12-24T00:00:00"}]`))
	}))
	defer srv.Close()

	c := NewCRTClientWithBase(srv.URL)
	c.baseBackoff = time.Millisecond

	entries, err := c.Query(context.Background(), 2, "f3nri")
	if err != nil {
		t.Fatalf("expected success after 429 retries, got error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("expected 3 total requests, got %d", got)
	}
}

func TestCRTClient_404ReturnsEmpty(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := NewCRTClientWithBase(srv.URL)
	c.baseBackoff = time.Millisecond

	entries, err := c.Query(context.Background(), 3, "no-match")
	if err != nil {
		t.Fatalf("expected nil error on 404, got: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty entries on 404, got %d", len(entries))
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 request, got %d", got)
	}
}

func TestCRTClient_ContextCanceledDuringBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := NewCRTClientWithBase(srv.URL)
	c.baseBackoff = 500 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, err := c.Query(ctx, 4, "f3nri")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
}
