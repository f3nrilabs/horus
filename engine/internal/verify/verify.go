// Package verify performs live verification of candidate domains: DNS
// resolution through a pinned resolver, an SSRF-guarded HTTP fetch, and an
// optional Cloudflare URL Scanner screenshot pass.
package verify

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"f3nri.com/horus/internal/config"
)

// Verifier owns the resolver, DNS rate limiter, HTTP client and (optional)
// screenshot scanner used to verify candidates.
type Verifier struct {
	cfg      *config.Config
	resolver *net.Resolver
	limiter  *qpsLimiter
	http     *http.Client
	scanner  *Scanner
}

// NewVerifier builds a Verifier from configuration.
func NewVerifier(cfg *config.Config) *Verifier {
	v := &Verifier{
		cfg:      cfg,
		limiter:  newQPSLimiter(cfg.DNSQPS),
		resolver: newResolver(cfg.DNSServer),
		scanner:  NewScanner(cfg.CFAPIToken, cfg.CFAccountID, cfg.EvidenceDir),
	}
	v.http = v.newHTTPClient()
	return v
}

// Result is the outcome of verifying one domain.
type Result struct {
	Domain        string
	DNSResolves   bool
	IPs           []string
	HTTPStatus    int // 0 if no HTTP response
	Title         string
	TLSIssuer     string
	CertNotBefore time.Time
	Text          string // visible-text snippet for content similarity
}

// Verify resolves and fetches a single domain, returning the collected facts.
// It never blocks indefinitely: the limiter and HTTP client both honour ctx.
func (v *Verifier) Verify(ctx context.Context, domain string) Result {
	res := Result{Domain: domain}
	ips, ok := v.Resolve(ctx, domain)
	res.DNSResolves = ok
	res.IPs = ips
	if ok {
		fr := v.Fetch(ctx, domain)
		res.HTTPStatus = fr.Status
		res.Title = fr.Title
		res.TLSIssuer = fr.TLSIssuer
		res.CertNotBefore = fr.CertNotBefore
		res.Text = fr.Text
	}
	return res
}

// ScreenshotsEnabled reports whether the optional URL Scanner integration is
// configured.
func (v *Verifier) ScreenshotsEnabled() bool {
	return v.scanner != nil
}

// SubmitScreenshot queues a capture for domain and returns the task UUID.
func (v *Verifier) SubmitScreenshot(ctx context.Context, domain string) (string, error) {
	if v.scanner == nil {
		return "", nil
	}
	return v.scanner.Submit(ctx, domain)
}

// FinishScreenshot performs one status check for a queued capture.
func (v *Verifier) FinishScreenshot(ctx context.Context, domain, uuid string) (string, bool, error) {
	if v.scanner == nil {
		return "", true, nil
	}
	return v.scanner.FinishScreenshot(ctx, domain, uuid)
}

// VerifyAll verifies domains concurrently with at most cfg.VerifyWorkers
// workers. The DNS rate limiter is shared, so aggregate lookups stay within
// the configured QPS cap regardless of worker count.
func (v *Verifier) VerifyAll(ctx context.Context, domains []string) []Result {
	results := make([]Result, len(domains))
	if len(domains) == 0 {
		return results
	}
	workers := v.cfg.VerifyWorkers
	if workers > len(domains) {
		workers = len(domains)
	}
	if workers < 1 {
		workers = 1
	}

	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = v.Verify(ctx, domains[i])
			}
		}()
	}

	go func() {
		defer close(jobs)
		for i := range domains {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()

	wg.Wait()
	return results
}
