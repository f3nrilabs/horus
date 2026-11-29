package collect

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// NRDCandidate is a domain observed in the newly-registered-domains feed that
// matches a brand filter.
type NRDCandidate struct {
	BrandID int64
	Domain  string
	Kind    string
}

// NRDClient downloads one or more daily NRD lists and streams them through the
// brand filters with bounded memory (< 200 MB).
type NRDClient struct {
	urls []string
	http *http.Client
}

// NewNRDClient returns a client for the given NRD list URLs.
func NewNRDClient(urls ...string) *NRDClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	clean := make([]string, 0, len(urls))
	for _, u := range urls {
		if s := strings.TrimSpace(u); s != "" {
			clean = append(clean, s)
		}
	}
	return &NRDClient{
		urls: clean,
		http: &http.Client{Transport: tr},
	}
}

// Stream downloads the configured NRD feeds in priority order (falling back on
// errors, deduplicating matches across feeds) and emits every match.
func (c *NRDClient) Stream(ctx context.Context, filters []*BrandFilter, emit func(NRDCandidate) error) (int, error) {
	seen := make(map[string]bool)
	totalLines := 0
	var succeeded int
	var lastErr error

	for _, u := range c.urls {
		n, err := c.streamURL(ctx, u, filters, func(cand NRDCandidate) error {
			key := fmt.Sprintf("%d|%s", cand.BrandID, cand.Domain)
			if seen[key] {
				return nil
			}
			seen[key] = true
			return emit(cand)
		})
		totalLines += n
		if err != nil {
			lastErr = err
			continue
		}
		succeeded++
		// Primary feed succeeded; skip mirror unless more feeds are explicitly configured
		// after a failure — wait: run all configured feeds cleanly when CSV mirror supplements
		// missed extensions, or stop on primary? Deduplicating allows running both safely.
	}
	if succeeded == 0 && lastErr != nil {
		return totalLines, lastErr
	}
	return totalLines, nil
}

func (c *NRDClient) streamURL(ctx context.Context, rawURL string, filters []*BrandFilter, emit func(NRDCandidate) error) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", crtshUserAgent)
	req.Header.Set("Accept", "text/plain, text/csv, application/gzip, */*")

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("nrd (%s): unexpected status %d", rawURL, resp.StatusCode)
	}

	var reader io.Reader = resp.Body
	if strings.HasSuffix(strings.ToLower(rawURL), ".gz") || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "gzip") {
		gz, err := gzip.NewReader(resp.Body)
		if err != nil {
			return 0, fmt.Errorf("nrd (%s): gzip: %w", rawURL, err)
		}
		defer gz.Close()
		reader = gz
	}
	return FilterStream(reader, filters, emit)
}

// extractDomainFromLine handles raw domain lines as well as CSV rows (e.g.
// "2026-11-29,example.com" or "example.com,date").
func extractDomainFromLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ""
	}
	if strings.Contains(line, ",") {
		parts := strings.Split(line, ",")
		for _, p := range parts {
			p = strings.Trim(strings.TrimSpace(p), `"'`)
			if d := NormalizeDomain(p); d != "" {
				return d
			}
		}
		return ""
	}
	return NormalizeDomain(line)
}

// FilterStream reads domain lines from r and calls emit for each candidate
// that matches a brand filter.
func FilterStream(r io.Reader, filters []*BrandFilter, emit func(NRDCandidate) error) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 256*1024), 1024*1024)

	var processed int
	for sc.Scan() {
		processed++
		domain := extractDomainFromLine(sc.Text())
		if domain == "" {
			continue
		}
		for _, f := range filters {
			kind, ok := f.Classify(domain)
			if !ok {
				continue
			}
			if err := emit(NRDCandidate{BrandID: f.ID, Domain: domain, Kind: kind}); err != nil {
				return processed, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return processed, fmt.Errorf("nrd: scan: %w", err)
	}
	return processed, nil
}
