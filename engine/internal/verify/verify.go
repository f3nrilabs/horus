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

// Verifier owns the resolver, DNS rate limiter, HTTP client, RDAP lookup
// client, and (optional) screenshot scanner used to verify candidates.
type Verifier struct {
	cfg      *config.Config
	resolver *net.Resolver
	limiter  *qpsLimiter
	http     *http.Client
	rdap     *RDAPClient
	scanner  *Scanner
}

// NewVerifier builds a Verifier from configuration.
func NewVerifier(cfg *config.Config) *Verifier {
	v := &Verifier{
		cfg:      cfg,
		limiter:  newQPSLimiter(cfg.DNSQPS),
		resolver: newResolver(cfg.DNSServer),
		rdap:     NewRDAPClient(cfg.RDAPEnabled),
		scanner:  NewScanner(cfg.CFAPIToken, cfg.CFAccountID, cfg.EvidenceDir),
	}
	v.http = v.newHTTPClient()
	return v
}

// Result is the outcome of verifying one domain.
type Result struct {
	Domain           string
	DNSResolves      bool
	IPs              []string
	MXHosts          []string
	HasSPF           bool
	HasDMARC         bool
	HTTPStatus       int // 0 if no HTTP response
	Title            string
	TLSIssuer        string
	CertNotBefore    time.Time
	Text             string // visible-text snippet for content similarity
	HTMLHash         string
	HasLoginForm     bool
	HotlinksOfficial bool
	IsParked         bool
	Registrar        string
	DomainAgeDays    int
	AbuseEmail       string
}

// Verify resolves and fetches a single domain, returning the collected facts.
func (v *Verifier) Verify(ctx context.Context, domain string) Result {
	return v.VerifyForBrand(ctx, domain, nil)
}

// VerifyForBrand resolves DNS + MX/SPF/DMARC, fetches HTTP signals, and queries
// RDAP registration metadata for domain.
func (v *Verifier) VerifyForBrand(ctx context.Context, domain string, officialDomains []string) Result {
	res := Result{Domain: domain, DomainAgeDays: -1}
	ips, ok := v.Resolve(ctx, domain)
	res.DNSResolves = ok
	res.IPs = ips

	emailSig := v.LookupEmailSignals(ctx, domain)
	res.MXHosts = emailSig.MXHosts
	res.HasSPF = emailSig.HasSPF
	res.HasDMARC = emailSig.HasDMARC

	if ok {
		fr := v.FetchForBrand(ctx, domain, officialDomains)
		res.HTTPStatus = fr.Status
		res.Title = fr.Title
		res.TLSIssuer = fr.TLSIssuer
		res.CertNotBefore = fr.CertNotBefore
		res.Text = fr.Text
		res.HTMLHash = fr.HTMLHash
		res.HasLoginForm = fr.HasLoginForm
		res.HotlinksOfficial = fr.HotlinksOfficial
		res.IsParked = fr.IsParked
	}

	if ok || len(res.MXHosts) > 0 {
		if info, found := v.rdap.Lookup(ctx, domain); found {
			res.Registrar = info.Registrar
			res.DomainAgeDays = info.AgeDays
			res.AbuseEmail = info.AbuseEmail
		}
	}
	return res
}

// LookupRDAP resolves RDAP info directly for a domain.
func (v *Verifier) LookupRDAP(ctx context.Context, domain string) (RDAPInfo, bool) {
	return v.rdap.Lookup(ctx, domain)
}

// CaptureBaselineScreenshot submits and polls a single Cloudflare URL Scanner
// screenshot for the brand's official domain (with bounded wait for initial setup).
func (v *Verifier) CaptureBaselineScreenshot(ctx context.Context, domain string) (string, error) {
	if v.scanner == nil || domain == "" {
		return "", nil
	}
	return v.scanner.Submit(ctx, domain)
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

// VerifyAll verifies domains concurrently with at most cfg.VerifyWorkers workers.
func (v *Verifier) VerifyAll(ctx context.Context, domains []string) []Result {
	return v.VerifyAllWithBrands(ctx, domains, nil)
}

// VerifyAllWithBrands verifies each domain against its brand's official domains.
func (v *Verifier) VerifyAllWithBrands(ctx context.Context, domains []string, officialByIdx [][]string) []Result {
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
				var offs []string
				if i < len(officialByIdx) {
					offs = officialByIdx[i]
				}
				results[i] = v.VerifyForBrand(ctx, domains[i], offs)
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
