package verify

import (
	"context"
	"net"
	"net/http"
	"testing"
)

func TestIsBlocked(t *testing.T) {
	blocked := []string{
		// RFC1918 private
		"10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.1.1", "192.168.255.255",
		// loopback
		"127.0.0.1", "127.255.255.255",
		// link-local + cloud metadata
		"169.254.169.254", "169.254.0.1",
		// Azure WireServer metadata
		"168.63.129.16",
		// CGNAT + alibaba metadata
		"100.100.100.200", "100.64.0.1",
		// "this" network
		"0.0.0.0", "0.255.255.255",
		// test nets / benchmark
		"192.0.2.1", "198.51.100.1", "203.0.113.1", "198.18.0.1", "192.0.0.1",
		// multicast / reserved
		"224.0.0.1", "240.0.0.1", "255.255.255.255",
		// IPv6 loopback, unspecified
		"::1", "::",
		// IPv6 ULA
		"fc00::1", "fd12:3456::1",
		// IPv6 link-local
		"fe80::1",
		// IPv6 multicast
		"ff02::1",
		// IPv4-mapped private/loopback
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad test IP %q", s)
		}
		if !IsBlocked(ip) {
			t.Errorf("IsBlocked(%s) = false, want true", s)
		}
	}

	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34", "151.101.1.140",
		"2606:4700:4700::1111", "2001:4860:4860::8888",
	}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad test IP %q", s)
		}
		if IsBlocked(ip) {
			t.Errorf("IsBlocked(%s) = true, want false", s)
		}
	}
}

func TestSSRFGuardNilAndInvalid(t *testing.T) {
	if !IsBlocked(nil) {
		t.Error("IsBlocked(nil) = false, want true (fail closed)")
	}
}

func TestSSRFGuardRedirectHop(t *testing.T) {
	dialer := &SafeDialer{}
	policy := redirectPolicy(3, dialer.GuardHost)

	// A redirect to the cloud metadata address must be refused.
	req, err := http.NewRequest(http.MethodGet, "http://169.254.169.254/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy(req, nil); err == nil {
		t.Fatal("redirect to metadata IP was not refused")
	} else if !IsBlockedError(err) {
		t.Fatalf("redirect to metadata IP returned %v, want a blocked error", err)
	}

	// A redirect to a private RFC1918 address must be refused too.
	req2, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/", nil)
	if err := policy(req2, nil); err == nil {
		t.Fatal("redirect to private IP was not refused")
	} else if !IsBlockedError(err) {
		t.Fatalf("redirect to private IP returned %v, want a blocked error", err)
	}

	// Too many redirects is also refused (via the hop counter).
	var via []*http.Request
	for i := 0; i < 3; i++ {
		via = append(via, &http.Request{})
	}
	req3, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	if err := policy(req3, via); err == nil {
		t.Fatal("expected too-many-redirects to be refused")
	}
}

func TestSafeDialerRefusesBlockedLiteral(t *testing.T) {
	dialer := &SafeDialer{}
	_, err := dialer.DialContext(context.Background(), "tcp", "127.0.0.1:80")
	if err == nil || !IsBlockedError(err) {
		t.Fatalf("dial to loopback returned %v, want blocked error", err)
	}
}
