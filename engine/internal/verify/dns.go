package verify

import (
	"context"
	"net"
	"strings"
	"time"
)

// newResolver returns a resolver pinned to the configured DNS server (default
// 1.1.1.1:53), so verification lookups never touch the host's resolver and
// stay at the plain-DNS QPS cap.
func newResolver(server string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			// network is "udp" or "tcp"; always use the server address we were
			// configured with rather than the address the resolver selected.
			return d.DialContext(ctx, network, server)
		},
	}
}

// Resolve performs A/AAAA lookups for domain through the pinned resolver,
// honouring the DNS QPS limiter. It returns the resolved IPs (as strings) and
// whether the domain resolved at all.
func (v *Verifier) Resolve(ctx context.Context, domain string) (ips []string, ok bool) {
	if err := v.limiter.Wait(ctx); err != nil {
		return nil, false
	}
	addrs, err := v.resolver.LookupIPAddr(ctx, domain)
	if err != nil {
		return nil, false
	}
	out := make([]string, 0, len(addrs))
	seen := make(map[string]bool, len(addrs))
	for _, a := range addrs {
		s := a.IP.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, len(out) > 0
}

// EmailSignals reports mail infrastructure for domain (MX records, SPF, DMARC).
// Lookalikes with MX records can conduct BEC/phishing email even without HTTP.
type EmailSignals struct {
	MXHosts  []string
	HasSPF   bool
	HasDMARC bool
}

// LookupEmailSignals inspects MX, root TXT (SPF), and _dmarc TXT records
// through the pinned, rate-limited resolver.
func (v *Verifier) LookupEmailSignals(ctx context.Context, domain string) EmailSignals {
	var sig EmailSignals
	if err := v.limiter.Wait(ctx); err != nil {
		return sig
	}
	mxs, err := v.resolver.LookupMX(ctx, domain)
	if err == nil && len(mxs) > 0 {
		for _, mx := range mxs {
			h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(mx.Host)), ".")
			if h != "" && h != "." {
				sig.MXHosts = append(sig.MXHosts, h)
			}
		}
	}

	if err := v.limiter.Wait(ctx); err == nil {
		if txts, err := v.resolver.LookupTXT(ctx, domain); err == nil {
			for _, t := range txts {
				if strings.Contains(strings.ToLower(t), "v=spf1") {
					sig.HasSPF = true
					break
				}
			}
		}
	}

	if err := v.limiter.Wait(ctx); err == nil {
		if txts, err := v.resolver.LookupTXT(ctx, "_dmarc."+domain); err == nil {
			for _, t := range txts {
				if strings.Contains(strings.ToLower(t), "v=dmarc1") {
					sig.HasDMARC = true
					break
				}
			}
		}
	}
	return sig
}
