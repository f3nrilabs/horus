package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// verifyUserAgent is the honest user agent for verification requests
// (PRD §7.5): it identifies the tool and carries a contact URL.
const verifyUserAgent = "Horus/2.0 (+https://f3nri.com/products/horus)"

// maxRedirects caps HTTP redirects (PRD §7.5: max 3).
const maxRedirects = 3

// maxBodyRead caps how much of a response body is read (never execute JS,
// never store whole pages — just enough for title and shingles).
const maxBodyRead = 512 << 10

// FetchResult is the outcome of an HTTP GET against a candidate.
type FetchResult struct {
	Status           int       // HTTP status code, 0 if no response
	Title            string    // <title> content
	TLSIssuer        string    // TLS certificate issuer CN (empty if unknown)
	CertNotBefore    time.Time // TLS cert issuance time (zero if unknown)
	Text             string    // visible text snippet for content similarity
	FinalURL         string
	HTMLHash         string // SHA-256 hex digest of bounded response body
	HasLoginForm     bool   // true when <form> + password/credential input detected
	HotlinksOfficial bool   // true when HTML loads assets/links from an official domain
	IsParked         bool   // true when known registrar parking markers are matched
}

var (
	titleRe       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	scriptStyleRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	tagRe         = regexp.MustCompile(`(?s)<[^>]*>`)
	wsRe          = regexp.MustCompile(`\s+`)
	passwordRe    = regexp.MustCompile(`(?is)<input[^>]*type\s*=\s*["']?password["']?`)
	formRe        = regexp.MustCompile(`(?is)<form\b`)
	attrURLRe     = regexp.MustCompile(`(?is)(?:src|href)\s*=\s*["'](https?://[^"'\s>]+)`)
)

var parkedMarkers = []string{
	"this domain is for sale",
	"buy this domain",
	"domain is parked",
	"courtesy of godaddy",
	"godaddy.com/domainsearch",
	"sedoparking.com",
	"parkingcrew.net",
	"bodis.com",
	"dan.com/buy-domain",
	"afternic.com",
	"hugedomains.com",
	"domainhasexpired",
	"is registered at namecheap",
	"future home of something quite cool",
}

// noProxy disables proxy-from-environment so verification requests always go
// direct (and so a configured proxy cannot bypass the SSRF guard).
func noProxy(*http.Request) (*url.URL, error) { return nil, nil }

// NewSafeHTTPClient returns an *http.Client that refuses SSRF-blocked
// addresses on connect and on every redirect hop, pins each connection to the
// resolved IP, and never uses a proxy from the environment. The verifier and
// the webhook alert sender both use it, so every outbound request to an
// attacker-influenced URL goes through the same guard.
//
// resolver may be nil to use net.DefaultResolver. timeout bounds the dial, TLS
// handshake, response headers and the overall request.
func NewSafeHTTPClient(resolver *net.Resolver, timeout time.Duration) *http.Client {
	return newSafeHTTPClient(resolver, nil, timeout)
}

func newSafeHTTPClient(resolver *net.Resolver, limiter *qpsLimiter, timeout time.Duration) *http.Client {
	dialer := &SafeDialer{Resolver: resolver, Timeout: timeout, Limiter: limiter}
	tr := &http.Transport{
		Proxy:                 noProxy,
		DialContext:           dialer.DialContext,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: redirectPolicy(maxRedirects, func(ctx context.Context, host string) error {
			return dialer.GuardHost(ctx, host)
		}),
	}
}

// newHTTPClient builds the SSRF-safe HTTP client used by the verifier.
func (v *Verifier) newHTTPClient() *http.Client {
	return newSafeHTTPClient(v.resolver, v.limiter, v.cfg.HTTPTimeout)
}

// redirectPolicy returns a CheckRedirect func that caps redirects and
// re-validates every hop's host against the SSRF guard.
func redirectPolicy(max int, guard func(context.Context, string) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= max {
			return fmt.Errorf("stopped after %d redirects", max)
		}
		return guard(req.Context(), req.URL.Hostname())
	}
}

// Fetch attempts HTTPS then HTTP and returns the first response observed.
func (v *Verifier) Fetch(ctx context.Context, domain string) *FetchResult {
	return v.FetchForBrand(ctx, domain, nil)
}

// FetchForBrand fetches domain and evaluates brand-specific HTML indicators
// (login forms, official asset hotlinking, and registrar parking markers).
func (v *Verifier) FetchForBrand(ctx context.Context, domain string, officialDomains []string) *FetchResult {
	for _, scheme := range []string{"https", "http"} {
		res, err := v.fetchOnce(ctx, scheme+"://"+strings.TrimPrefix(domain, scheme+"://"), officialDomains)
		if err == nil {
			return res
		}
		// Never retry a blocked target over plain HTTP.
		if IsBlockedError(err) {
			break
		}
	}
	return &FetchResult{}
}

func (v *Verifier) fetchOnce(ctx context.Context, rawurl string, officialDomains []string) (*FetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", verifyUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	resp, err := v.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyRead))
	title, text := extractText(body)
	sum := sha256.Sum256(body)
	hasForm, hotlinks, parked := inspectHTMLSignals(body, title, text, officialDomains)

	return &FetchResult{
		Status:           resp.StatusCode,
		Title:            title,
		TLSIssuer:        tlsIssuer(resp),
		CertNotBefore:    certNotBefore(resp),
		Text:             text,
		FinalURL:         resp.Request.URL.String(),
		HTMLHash:         hex.EncodeToString(sum[:]),
		HasLoginForm:     hasForm,
		HotlinksOfficial: hotlinks,
		IsParked:         parked,
	}, nil
}

func inspectHTMLSignals(body []byte, title, text string, officialDomains []string) (hasLogin, hotlinks, parked bool) {
	raw := string(body)
	lowerRaw := strings.ToLower(raw)
	hasLogin = formRe.MatchString(raw) && passwordRe.MatchString(raw)

	if len(officialDomains) > 0 {
		for _, m := range attrURLRe.FindAllStringSubmatch(raw, 40) {
			if len(m) < 2 {
				continue
			}
			u, err := url.Parse(m[1])
			if err != nil {
				continue
			}
			host := strings.ToLower(u.Hostname())
			for _, off := range officialDomains {
				off = strings.ToLower(strings.TrimSpace(off))
				if off != "" && (host == off || strings.HasSuffix(host, "."+off)) {
					hotlinks = true
					break
				}
			}
			if hotlinks {
				break
			}
		}
	}

	if !hasLogin {
		combined := strings.ToLower(title + " " + text + " " + lowerRaw)
		for _, marker := range parkedMarkers {
			if strings.Contains(combined, marker) {
				parked = true
				break
			}
		}
	}
	return hasLogin, hotlinks, parked
}

func tlsIssuer(resp *http.Response) string {
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return ""
	}
	cert := resp.TLS.PeerCertificates[0]
	if cert.Issuer.CommonName != "" {
		return cert.Issuer.CommonName
	}
	if len(cert.Issuer.Organization) > 0 {
		return cert.Issuer.Organization[0]
	}
	return ""
}

func certNotBefore(resp *http.Response) time.Time {
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return time.Time{}
	}
	return resp.TLS.PeerCertificates[0].NotBefore
}

// extractText returns the page <title> and a whitespace-normalized visible
// text snippet. It never executes scripts and only does a naive tag strip,
// which is sufficient for title extraction and word-shingle similarity.
func extractText(body []byte) (title, text string) {
	s := string(body)

	if m := titleRe.FindStringSubmatch(s); len(m) > 1 {
		title = wsRe.ReplaceAllString(strings.TrimSpace(m[1]), " ")
	}

	t := scriptStyleRe.ReplaceAllString(s, " ")
	t = tagRe.ReplaceAllString(t, " ")
	text = wsRe.ReplaceAllString(strings.TrimSpace(t), " ")
	if len(text) > 8192 {
		text = text[:8192]
	}
	return title, text
}
