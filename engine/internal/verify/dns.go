package verify

import (
	"context"
	"net"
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
