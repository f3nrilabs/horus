package collect

import (
	"bufio"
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

// NRDClient downloads the daily NRD list and streams it through the brand
// filters. It is designed to handle hundreds of thousands of lines with
// bounded memory (< 200 MB) by scanning line-by-line.
type NRDClient struct {
	url  string
	http *http.Client
}

// NewNRDClient returns a client for the given NRD list URL.
func NewNRDClient(url string) *NRDClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	return &NRDClient{
		url:  url,
		http: &http.Client{Transport: tr}, // streaming; caller's context bounds the download
	}
}

// Stream downloads the NRD list and emits every matching candidate. It returns
// the number of lines processed.
func (c *NRDClient) Stream(ctx context.Context, filters []*BrandFilter, emit func(NRDCandidate) error) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", crtshUserAgent)
	req.Header.Set("Accept", "text/plain")

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("nrd: unexpected status %d", resp.StatusCode)
	}
	return FilterStream(resp.Body, filters, emit)
}

// FilterStream reads domain lines from r and calls emit for each candidate
// that matches a brand filter. It is the streaming core, separated from the
// HTTP layer so it can be unit-tested against a fixture reader.
//
// Performance: a 500k-line feed with a handful of brands is dominated by the
// substring checks, which run in a few seconds; the bufio.Scanner buffer is
// enlarged well beyond the default 64 KB so long lines never abort the scan.
func FilterStream(r io.Reader, filters []*BrandFilter, emit func(NRDCandidate) error) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 256*1024), 1024*1024)

	var processed int
	for sc.Scan() {
		processed++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		domain := strings.ToLower(strings.TrimSuffix(line, "."))
		if !ValidDomain(domain) {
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
