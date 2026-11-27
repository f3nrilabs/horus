package collect

import (
	"strings"
	"testing"
)

// buildFixture returns 1000 domain lines (996 random + 4 planted lookalikes).
func buildFixture(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	// 996 noise domains that must not match.
	for i := 1; i <= 996; i++ {
		b.WriteString("random")
		b.WriteString(strings.Repeat("0", 6-len(itoa(i))))
		b.WriteString(itoa(i))
		b.WriteString(".com\n")
	}
	// Planted lookalikes of f3nri.
	b.WriteString("f3rni.com\n")       // transposition
	b.WriteString("f3nri-login.com\n") // substring
	b.WriteString("f3nri.net\n")       // tld variant
	b.WriteString("f3nri.com\n")       // official -> must be skipped
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestFilterStream(t *testing.T) {
	fixture := buildFixture(t)
	filters := []*BrandFilter{NewBrandFilter(1, []string{"f3nri"}, []string{"f3nri.com"})}

	found := make(map[string]string)
	matches := 0
	_, err := FilterStream(strings.NewReader(fixture), filters, func(c NRDCandidate) error {
		found[c.Domain] = c.Kind
		matches++
		return nil
	})
	if err != nil {
		t.Fatalf("FilterStream: %v", err)
	}

	if matches != 3 {
		t.Fatalf("expected 3 matching candidates, got %d (found: %v)", matches, found)
	}
	if kind, ok := found["f3rni.com"]; !ok || kind != KindTransposition {
		t.Errorf("f3rni.com = (%q, %v), want transposition", kind, ok)
	}
	if kind, ok := found["f3nri-login.com"]; !ok || kind != KindSubstring {
		t.Errorf("f3nri-login.com = (%q, %v), want substring", kind, ok)
	}
	if kind, ok := found["f3nri.net"]; !ok || kind != KindTLD {
		t.Errorf("f3nri.net = (%q, %v), want tld", kind, ok)
	}
	if _, ok := found["f3nri.com"]; ok {
		t.Error("official domain f3nri.com must not be emitted")
	}
}

func TestFilterStreamLineCount(t *testing.T) {
	// A 1000-line fixture must report 1000 processed lines (count sanity; the
	// real NRD file is ~500k lines and must stream in bounded memory).
	processed, err := FilterStream(strings.NewReader(buildFixture(t)), nil, func(NRDCandidate) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed != 1000 {
		t.Fatalf("processed %d lines, want 1000", processed)
	}
}
