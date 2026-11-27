package verify

import (
	"context"
	"fmt"
	"net"
	"time"
)

// SSRF guard. The verifier must never connect to private, loopback,
// link-local, CGNAT/metadata, IPv6-unique-local, multicast or reserved
// addresses — neither on the initial connect nor on any redirect hop.
//
// The guard is applied in two places:
//   - SafeDialer.DialContext, which resolves the host, refuses blocked
//     addresses, and dials the (already-validated) IP directly to avoid a
//     DNS-rebinding TOCTOU between the check and the connect; and
//   - the HTTP client's CheckRedirect, which re-validates every redirect hop.

// blockedIPv4 is the set of IPv4 ranges that must never be dialed.
var blockedIPv4 = mustCIDRs(
	"0.0.0.0/8",        // "this" network
	"10.0.0.0/8",       // RFC1918 private
	"100.64.0.0/10",    // CGNAT (includes Alibaba metadata 100.100.100.200)
	"127.0.0.0/8",      // loopback
	"169.254.0.0/16",   // link-local (includes 169.254.169.254 cloud metadata)
	"168.63.129.16/32", // Azure WireServer / well-known virtual IP (DNS + health endpoint)
	"172.16.0.0/12",    // RFC1918 private
	"192.168.0.0/16",   // RFC1918 private
	"192.0.0.0/24",     // IETF protocol assignments
	"192.0.2.0/24",     // TEST-NET-1
	"198.18.0.0/15",    // benchmark
	"198.51.100.0/24",  // TEST-NET-2
	"203.0.113.0/24",   // TEST-NET-3
	"224.0.0.0/4",      // multicast
	"240.0.0.0/4",      // reserved
)

// blockedIPv6 is the set of IPv6 ranges that must never be dialed.
var blockedIPv6 = mustCIDRs(
	"::/128",        // unspecified
	"::1/128",       // loopback
	"::ffff:0:0/96", // IPv4-mapped (checked as IPv4 via To4)
	"64:ff9b::/96",  // IPv4/IPv6 translation
	"fc00::/7",      // unique local (ULA)
	"fe80::/10",     // link-local
	"ff00::/8",      // multicast
)

func mustCIDRs(s ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(s))
	for _, c := range s {
		_, ipnet, err := net.ParseCIDR(c)
		if err != nil {
			panic(fmt.Sprintf("bad CIDR %q: %v", c, err))
		}
		out = append(out, ipnet)
	}
	return out
}

// IsBlocked reports whether ip is in any blocked range. A nil or invalid IP is
// treated as blocked (fail closed).
func IsBlocked(ip net.IP) bool {
	if ip == nil {
		return true
	}
	// IPv4-mapped IPv6 addresses are evaluated against the IPv4 ranges.
	if v4 := ip.To4(); v4 != nil {
		for _, cidr := range blockedIPv4 {
			if cidr.Contains(v4) {
				return true
			}
		}
		return false
	}
	for _, cidr := range blockedIPv6 {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// blockedError is the error returned when a dial is refused by the guard.
type blockedError struct {
	ip net.IP
}

func (e *blockedError) Error() string {
	return fmt.Sprintf("ssrf: refusing to connect to blocked address %s", e.ip.String())
}

// IsBlockedError reports whether err is an SSRF refusal.
func IsBlockedError(err error) bool {
	_, ok := err.(*blockedError)
	return ok
}

// SafeDialer is a net.Dialer-compatible dial function that refuses blocked
// addresses and pins the connection to the validated IP.
type SafeDialer struct {
	Resolver *net.Resolver
	Timeout  time.Duration
	Limiter  *qpsLimiter // optional DNS rate limiter (shared with the resolver)
}

// DialContext resolves host (through Resolver), refuses any blocked address,
// and dials the resolved IP directly.
func (d *SafeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}

	// IP literal: no resolution needed.
	if ip := net.ParseIP(host); ip != nil {
		if IsBlocked(ip) {
			return nil, &blockedError{ip: ip}
		}
		return d.dial(ctx, network, net.JoinHostPort(ip.String(), port))
	}

	ips, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("ssrf: no addresses for %q", host)
	}
	// Fail closed: if any resolved address is blocked, refuse the host.
	for _, ip := range ips {
		if IsBlocked(ip) {
			return nil, &blockedError{ip: ip}
		}
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := d.dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("ssrf: dial %s failed", host)
	}
	return nil, lastErr
}

func (d *SafeDialer) lookup(ctx context.Context, host string) ([]net.IP, error) {
	if d.Limiter != nil {
		if err := d.Limiter.Wait(ctx); err != nil {
			return nil, err
		}
	}
	resolver := d.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	return ips, nil
}

func (d *SafeDialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
}

// GuardHost resolves host and returns an error if it resolves to any blocked
// address. Used by the redirect policy to validate each hop.
func (d *SafeDialer) GuardHost(ctx context.Context, host string) error {
	if ip := net.ParseIP(host); ip != nil {
		if IsBlocked(ip) {
			return &blockedError{ip: ip}
		}
		return nil
	}
	ips, err := d.lookup(ctx, host)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if IsBlocked(ip) {
			return &blockedError{ip: ip}
		}
	}
	return nil
}
