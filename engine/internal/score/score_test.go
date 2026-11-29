package score

import "testing"

func TestScore(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		want int
		band string
		perm string
		tld  string
	}{
		{
			name: "homoglyph live and deceptive",
			in: Input{
				Kind:         "homoglyph",
				Domain:       "f3\u043Fri.xyz", // cyrillic pe -> no literal keyword substring
				Keywords:     []string{"f3nri"},
				DNSResolves:  true,
				HTTPStatus:   200,
				Title:        "F3nri account login",
				OfficialText: "",
				TLSAgeDays:   5,
			},
			// 30 (homoglyph) + 0 (no literal keyword) + 10 (dns) + 15 (http) + 15 (title) + 8 (tld) + 8 (tls) = 86
			want: 86,
			band: BandHigh,
			perm: "homoglyph",
			tld:  "xyz",
		},
		{
			name: "substring dead domain",
			in: Input{
				Kind:     "substring",
				Domain:   "secure-f3nri.com",
				Keywords: []string{"f3nri"},
			},
			// 8 (substring) + 10 (keyword in domain) = 18
			want: 18,
			band: BandLow,
			perm: "substring",
			tld:  "com",
		},
		{
			name: "tld variant resolving but erroring",
			in: Input{
				Kind:        "tld",
				Domain:      "f3nri.net",
				Keywords:    []string{"f3nri"},
				DNSResolves: true,
				HTTPStatus:  404,
			},
			// 12 (tld) + 10 (keyword) + 10 (dns) + 5 (http 4xx) = 37
			want: 37,
			band: BandLow,
			perm: "tld",
			tld:  "net",
		},
		{
			name: "high-risk watch band with similarity",
			in: Input{
				Kind:          "bitsquat",
				Domain:        "f3nrl.top",
				Keywords:      []string{"f3nri"},
				DNSResolves:   true,
				HTTPStatus:    200,
				Title:         "some page",
				CandidateText: "login account password sign in",
				OfficialText:  "login account sign in",
				TLSAgeDays:    120,
			},
			// 22 (bitsquat) + 0 keyword + 10 dns + 15 http + 0 title + 8 tld + 0 tls + 8 content = 63
			want: 63,
			band: BandWatch,
			perm: "bitsquat",
			tld:  "top",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Score(tc.in)
			if got.Score != tc.want {
				t.Errorf("Score = %d, want %d (breakdown: %v)", got.Score, tc.want, got.Breakdown)
			}
			if got.Band != tc.band {
				t.Errorf("Band = %q, want %q", got.Band, tc.band)
			}
			if got.Breakdown["permutation_type"] != tc.perm {
				t.Errorf("permutation_type = %v, want %q", got.Breakdown["permutation_type"], tc.perm)
			}
			if got.Breakdown["tld"] != tc.tld {
				t.Errorf("tld = %v, want %q", got.Breakdown["tld"], tc.tld)
			}
			if total, ok := got.Breakdown["total"].(int); !ok || total != tc.want {
				t.Errorf("breakdown total = %v, want %d", got.Breakdown["total"], tc.want)
			}
			if band, ok := got.Breakdown["band"].(string); !ok || band != tc.band {
				t.Errorf("breakdown band = %v, want %q", got.Breakdown["band"], tc.band)
			}
		})
	}
}

func TestScoreDeterministic(t *testing.T) {
	in := Input{Kind: "transposition", Domain: "f3rni.com", Keywords: []string{"f3nri"}, DNSResolves: true, HTTPStatus: 200, Title: "f3nri"}
	a := Score(in)
	b := Score(in)
	if a.Score != b.Score || a.Band != b.Band {
		t.Fatalf("scoring is not deterministic: %v vs %v", a, b)
	}
}

func TestScoreBounds(t *testing.T) {
	// A maximally-suspicious candidate must be capped at 100.
	in := Input{
		Kind: "homoglyph", Domain: "f3nri.xyz", Keywords: []string{"f3nri"},
		DNSResolves: true, HTTPStatus: 200, Title: "f3nri login",
		CandidateText: "f3nri login account", OfficialText: "f3nri login account",
		TLSAgeDays: 1,
	}
	got := Score(in)
	if got.Score > 100 || got.Score < 0 {
		t.Fatalf("score %d out of bounds", got.Score)
	}
}

func TestBand(t *testing.T) {
	cases := []struct {
		score int
		band  string
	}{
		{100, BandHigh}, {70, BandHigh}, {69, BandWatch}, {40, BandWatch},
		{39, BandLow}, {0, BandLow},
	}
	for _, tc := range cases {
		if got := Band(tc.score); got != tc.band {
			t.Errorf("Band(%d) = %q, want %q", tc.score, got, tc.band)
		}
	}
}

func TestScoreNewSignalsAndParked(t *testing.T) {
	// Same-day cert (TLSAgeDays == 0, HasCert == true) + MX + login + hotlink + fresh RDAP age.
	phish := Score(Input{
		Kind:             "substring",
		Domain:           "f3nri-auth.com",
		Keywords:         []string{"f3nri"},
		DNSResolves:      true,
		HTTPStatus:       200,
		Title:            "Sign in",
		HasCert:          true,
		TLSAgeDays:       0,
		HasMX:            true,
		HasLoginForm:     true,
		HotlinksOfficial: true,
		HasDomainAge:     true,
		DomainAgeDays:    3,
		VisualSimilarity: 0.92,
	})
	if phish.Score < 85 || phish.Band != BandHigh {
		t.Fatalf("expected high-risk score for enriched phishing candidate, got %d (%+v)", phish.Score, phish.Breakdown)
	}

	// Parked domain without login form or hotlinking gets -25 penalty.
	parked := Score(Input{
		Kind:        "substring",
		Domain:      "f3nri-shop.com",
		Keywords:    []string{"f3nri"},
		DNSResolves: true,
		HTTPStatus:  200,
		IsParked:    true,
	})
	if parked.Score >= 30 {
		t.Fatalf("expected parked penalty to suppress score, got %d (%+v)", parked.Score, parked.Breakdown)
	}

	// Long-established (5+ yr) unrelated domain without impersonation signals avoids high-alert noise.
	legacy := Score(Input{
		Kind:          "omission",
		Domain:        "fnri.com",
		Keywords:      []string{"f3nri"},
		DNSResolves:   true,
		HTTPStatus:    200,
		Title:         "Food and Nutrition Research Institute",
		HasCert:       true,
		TLSAgeDays:    29,
		HasMX:         true,
		HasDomainAge:  true,
		DomainAgeDays: 9786,
	})
	if legacy.Score >= 50 {
		t.Fatalf("expected 26-year-old unrelated domain below alert threshold 50, got %d (%+v)", legacy.Score, legacy.Breakdown)
	}

	// Live unrelated business without RDAP age or impersonation evidence stays below alert threshold.
	unrelatedNoAge := Score(Input{
		Kind:        "tld",
		Domain:      "a101.ru",
		Keywords:    []string{"a101"},
		DNSResolves: true,
		HTTPStatus:  200,
		Title:       "Официальный сайт ГК «А101» – новостройки в Новой Москве",
		HasCert:     true,
		TLSAgeDays:  12,
		HasMX:       true,
	})
	if unrelatedNoAge.Score >= 50 {
		t.Fatalf("expected unrelated live site without brand impersonation signals < 50, got %d (%+v)", unrelatedNoAge.Score, unrelatedNoAge.Breakdown)
	}
}
