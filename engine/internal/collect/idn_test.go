package collect

import (
	"strings"
	"testing"
)

func TestPunycodeAndExclusions(t *testing.T) {
	f := NewBrandFilter(1, []string{"fenrir"}, []string{"fenrir.com"}, []string{"canine", "veterinary"})

	// Cyrillic small pe homoglyph in Punycode must match as homoglyph.
	puny := NormalizeDomain("fe\u043Fri\u0433.com")
	if puny == "" || !strings.HasPrefix(puny, "xn--") {
		t.Fatalf("expected punycode conversion, got %q", puny)
	}

	// Single homoglyph: fеnrir.com (Cyrillic ie 'е')
	hom := NormalizeDomain("f\u0435nrir.com")
	if kind, ok := f.Classify(hom); !ok || kind != KindHomoglyph {
		t.Fatalf("Classify(%q) = (%q, %v), want homoglyph", hom, kind, ok)
	}

	// Exclusion suppresses false positive dog trainer site.
	if kind, ok := f.Classify("fenrircanineleaders.com"); ok {
		t.Fatalf("expected canine domain to be excluded, got (%q, %v)", kind, ok)
	}

	// ActiveCandidates stays bounded and excludes official domains.
	active := ActiveCandidates(f.Keywords, f.Official, 50)
	if len(active) == 0 || len(active) > 50 {
		t.Fatalf("unexpected active candidate count: %d", len(active))
	}
	for _, c := range active {
		if c.Domain == "fenrir.com" {
			t.Fatal("official domain leaked into ActiveCandidates")
		}
	}
}

func TestExtractDomainFromCSV(t *testing.T) {
	csv := "domain,date\nf3nri-login.com,2026-11-29\n2026-11-29,f3rni.com\n"
	f := NewBrandFilter(1, []string{"f3nri"}, []string{"f3nri.com"})
	var got []string
	_, err := FilterStream(strings.NewReader(csv), []*BrandFilter{f}, func(c NRDCandidate) error {
		got = append(got, c.Domain)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 CSV matches, got %v", got)
	}
}
