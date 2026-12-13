package collect

import "testing"

func TestSkeleton(t *testing.T) {
	cases := map[string]string{
		"garanti": "garantl",
		"qaranti": "garantl",
		"garantı": "garantl", // Turkish dotless i
		"a101":    "alol",
		"a1o1":    "alol",
		"ak-bank": "akbank",
		"rnicro":  "mlcro", // rn reads as m
		"vvallet": "wallet",
		"tеst":    "test", // cyrillic ie
	}
	for in, want := range cases {
		if got := skeleton(in); got != want {
			t.Errorf("skeleton(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEditDistance(t *testing.T) {
	cases := []struct {
		a, b  string
		limit int
		want  int
	}{
		{"garanti", "garanti", 2, 0},
		{"garanty", "garanti", 2, 1},
		{"garnati", "garanti", 2, 1}, // transposition counts as one edit
		{"garant", "garanti", 2, 1},
		{"guarantee", "garanti", 2, 3}, // over the limit: limit+1
		{"akbsnk", "akbank", 1, 1},
	}
	for _, c := range cases {
		if got := editDistance(c.a, c.b, c.limit); got != c.want {
			t.Errorf("editDistance(%q, %q, %d) = %d, want %d", c.a, c.b, c.limit, got, c.want)
		}
	}
}

// Real-world lookalike shapes the single-edit permutation set missed
// (from the 2026-12-13 dnstwist comparison).
func TestFuzzyCatchesRealLookalikes(t *testing.T) {
	cases := []struct {
		keyword, official, domain, want string
	}{
		{"garanti", "garanti.com.tr", "qaranti.com", KindHomoglyph},
		{"garanti", "garanti.com.tr", "garantl.com", KindHomoglyph},
		{"garanti", "garanti.com.tr", NormalizeDomain("garantı.com"), KindHomoglyph},
		{"garanti", "garanti.com.tr", "garamti.com", KindTypo}, // n -> m, keyboard neighbour
		{"garanti", "garanti.com.tr", "qaranti-giris.com", KindCombosquat},
		{"garanti", "garanti.com.tr", "qarantigiris.com", KindCombosquat},
		{"garanti", "garanti.com.tr", "giris.qaranti-bbva.com", KindCombosquat},
		{"akbank", "akbank.com", "ak-bank.com", KindHyphenation},
		{"akbank", "akbank.com", "akbsnk.com", KindTypo}, // keyboard neighbour
		{"akbank", "akbank.com", "akbanq-online.net", KindCombosquat},
		{"a101", "a101.com.tr", "a1o1.com", KindHomoglyph},
		{"a101", "a101.com.tr", "a-101.com", KindHyphenation},
		{"a101", "a101.com.tr", "a1o1-kampanya.com", KindCombosquat},
		{"turkcell", "turkcell.com.tr", "turkceii.com", KindHomoglyph},
		{"turkcell", "turkcell.com.tr", "turkcel-fatura.com", KindCombosquat},
	}
	for _, c := range cases {
		f := NewBrandFilter(1, []string{c.keyword}, []string{c.official})
		got, ok := f.Classify(c.domain)
		if !ok || got != c.want {
			t.Errorf("[%s] Classify(%q) = (%q, %v), want (%q, true)", c.keyword, c.domain, got, ok, c.want)
		}
	}
}

func TestFuzzyKeepsUnrelatedDomainsOut(t *testing.T) {
	cases := []struct {
		keyword, official string
		domains           []string
	}{
		{"garanti", "garanti.com.tr", []string{"guarantee.com", "garden.com", "grant.com", "warranty.com"}},
		{"akbank", "akbank.com", []string{"bank.com", "akbar.com"}},
		{"a101", "a101.com.tr", []string{"a102.com", "al.com", "global.com", "alolo.com", "kalol1.com"}},
		{"turkcell", "turkcell.com.tr", []string{"turkcel.com.tr.example", "turkish.com"}},
	}
	for _, c := range cases {
		f := NewBrandFilter(1, []string{c.keyword}, []string{c.official})
		for _, d := range c.domains {
			if c.keyword == "turkcell" && d == "turkcel.com.tr.example" {
				// one letter off an 8-letter brand: a real typo, must match
				if _, ok := f.Classify(d); !ok {
					t.Errorf("[%s] expected %q to match as a typo", c.keyword, d)
				}
				continue
			}
			if k, ok := f.Classify(d); ok {
				t.Errorf("[%s] unrelated %q matched as %q", c.keyword, d, k)
			}
		}
	}
}

func TestFuzzyRespectsOfficialAndExclusions(t *testing.T) {
	f := NewBrandFilter(1, []string{"garanti"}, []string{"garanti.com.tr", "garantibbva.com.tr"}, []string{"garantie"})
	for _, d := range []string{"garanti.com.tr", "www.garantibbva.com.tr", "garantie-qaranti.fr"} {
		if k, ok := f.Classify(d); ok {
			t.Errorf("Classify(%q) = %q, want no match (official or excluded)", d, k)
		}
	}
}
