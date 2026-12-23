package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// crtshUserAgent is the honest user agent used for certificate-transparency
// polling (PRD §7.5: honest UA with contact URL).
const crtshUserAgent = "Horus/2.0 (+https://f3nri.com/products/horus)"

const (
	crtshMaxAttempts = 5
	crtshBaseBackoff = 2 * time.Second
)

// CTEntry is one certificate-log row returned by crt.sh's JSON output.
type CTEntry struct {
	IssuerName     string `json:"issuer_name"`
	CommonName     string `json:"common_name"`
	NameValue      string `json:"name_value"`
	EntryTimestamp string `json:"entry_timestamp"`
	NotBefore      string `json:"not_before"`
}

// CTCandidate is a domain observed in the CT log, already tagged with the
// permutation kind it matches for a given brand.
type CTCandidate struct {
	Domain     string
	Kind       string
	IssuerName string
	EntryTime  string // RFC3339, empty if unknown
	NotBefore  string // RFC3339, empty if unknown
}

// CRTClient polls crt.sh for brand-substring matches with a per-(brand, hour)
// result cache, exponential backoff on 429/5xx, and at most one request in flight.
type CRTClient struct {
	base        string
	http        *http.Client
	baseBackoff time.Duration

	flight sync.Mutex // serializes requests: at most one in flight
	mu     sync.Mutex // guards cache
	cache  map[string]crtCacheEntry
}

type crtCacheEntry struct {
	hour    string
	entries []CTEntry
}

// NewCRTClient returns a client polling the default crt.sh endpoint.
func NewCRTClient() *CRTClient {
	return &CRTClient{
		base:        "https://crt.sh",
		http:        &http.Client{Timeout: 45 * time.Second},
		baseBackoff: crtshBaseBackoff,
		cache:       make(map[string]crtCacheEntry),
	}
}

// NewCRTClientWithBase returns a client polling a crt.sh-compatible endpoint
// at base (tests point it at an httptest server).
func NewCRTClientWithBase(base string) *CRTClient {
	c := NewCRTClient()
	c.base = strings.TrimSuffix(base, "/")
	return c
}

// hourBucket returns the current UTC hour bucket used as the cache boundary.
func hourBucket(t time.Time) string {
	return t.UTC().Format("2006-01-02T15")
}

// Query returns CT entries whose common name / SANs contain keyword (a
// substring). Results are cached for the remainder of the current hour.
func (c *CRTClient) Query(ctx context.Context, brandID int64, keyword string) ([]CTEntry, error) {
	key := fmt.Sprintf("%d|%s", brandID, keyword)
	now := time.Now()

	c.mu.Lock()
	if e, ok := c.cache[key]; ok && e.hour == hourBucket(now) {
		entries := e.entries
		c.mu.Unlock()
		return entries, nil
	}
	c.mu.Unlock()

	// At most one request in flight at a time.
	c.flight.Lock()
	defer c.flight.Unlock()

	// Another goroutine may have filled the cache while we waited.
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && e.hour == hourBucket(now) {
		entries := e.entries
		c.mu.Unlock()
		return entries, nil
	}
	c.mu.Unlock()

	entries, err := c.fetch(ctx, keyword)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.cache[key] = crtCacheEntry{hour: hourBucket(time.Now()), entries: entries}
	c.mu.Unlock()
	return entries, nil
}

// fetch performs the HTTP request with exponential backoff on 429, 5xx, and
// transient network errors.
func (c *CRTClient) fetch(ctx context.Context, keyword string) ([]CTEntry, error) {
	q := "%" + keyword + "%"
	u := c.base + "/?q=" + url.QueryEscape(q) + "&output=json"

	backoff := c.baseBackoff
	if backoff <= 0 {
		backoff = crtshBaseBackoff
	}

	var lastErr error
	for attempt := 0; attempt < crtshMaxAttempts; attempt++ {
		entries, retry, err := c.once(ctx, u)
		if err == nil {
			return entries, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
		if attempt == crtshMaxAttempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
	}
	return nil, fmt.Errorf("crt.sh: giving up after %d attempts: %w", crtshMaxAttempts, lastErr)
}

// once performs a single request. retry is true when a backoff retry is
// warranted (429, 5xx, or transient network error).
func (c *CRTClient) once(ctx context.Context, u string) ([]CTEntry, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", crtshUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, true, err
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		var entries []CTEntry
		if err := json.Unmarshal(body, &entries); err != nil {
			// crt.sh can return an empty body or a plain-text note instead of
			// JSON; treat as no results rather than a hard failure.
			return nil, false, fmt.Errorf("crt.sh: decode response: %w", err)
		}
		return entries, false, nil
	case resp.StatusCode == http.StatusNotFound:
		// crt.sh returns 404 when the substring query matches nothing (its
		// backends are inconsistent: empty results can come back as 200 "[]"
		// or as 404). A no-match is a successful, empty collection — not an
		// error worth alarming on.
		return nil, false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, true, fmt.Errorf("crt.sh: status %d", resp.StatusCode)
	default:
		return nil, false, fmt.Errorf("crt.sh: status %d", resp.StatusCode)
	}
}
