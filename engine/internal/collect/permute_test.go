package collect

import "testing"

// assertKind checks that every returned permutation has the expected kind and
// that the specific domains in contains are present with that kind.
func assertKind(t *testing.T, name string, perms []Permutation, kind string, contains []string) {
	t.Helper()
	set := make(map[string]string, len(perms))
	for _, p := range perms {
		set[p.Domain] = p.Kind
	}
	for _, w := range contains {
		k, ok := set[w]
		if !ok {
			t.Errorf("[%s] expected %q not generated", name, w)
			continue
		}
		if k != kind {
			t.Errorf("[%s] %q has kind %q, want %q", name, w, k, kind)
		}
	}
	for _, p := range perms {
		if p.Kind != kind {
			t.Errorf("[%s] %q has kind %q, want %q", name, p.Domain, p.Kind, kind)
		}
	}
}

func TestInsertions(t *testing.T) {
	perms := insertions("f3nri")
	if len(perms) != 6*36 { // (len+1) positions x (a-z0-9)
		t.Errorf("insertions count = %d, want %d", len(perms), 6*36)
	}
	assertKind(t, "insertion", perms, KindInsertion, []string{"af3nri", "zf3nri", "f3nrix", "f3xnri"})
}

func TestOmissions(t *testing.T) {
	assertKind(t, "omission", omissions("f3nri"), KindOmission, []string{"3nri", "fnri", "f3ri", "f3ni", "f3nr"})
}

func TestRepetitions(t *testing.T) {
	assertKind(t, "repetition", repetitions("f3nri"), KindRepetition, []string{"ff3nri", "f33nri", "f3nnri", "f3nrri", "f3nrii"})
}

func TestTranspositions(t *testing.T) {
	assertKind(t, "transposition", transpositions("f3nri"), KindTransposition, []string{"3fnri", "fn3ri", "f3rni", "f3nir"})
}

func TestVowelSwaps(t *testing.T) {
	assertKind(t, "vowelswap", vowelSwaps("f3nri"), KindVowelSwap, []string{"f3nra", "f3nre", "f3nro", "f3nru"})
}

func TestHomoglyphSwaps(t *testing.T) {
	// i -> ukrainian i (U+0456), n -> cyrillic pe (U+043F), r -> cyrillic ghe (U+0433)
	assertKind(t, "homoglyph", homoglyphSwaps("f3nri"), KindHomoglyph, []string{"f3nr\u0456", "f3\u043Fri", "f3n\u0433i"})
}

func TestBitsquats(t *testing.T) {
	// f (0x66) ^ 0x01 = g (0x67) -> "g3nri"
	assertKind(t, "bitsquat", bitsquats("f3nri"), KindBitsquat, []string{"g3nri", "v3nri", "f3nsi"})
}

func TestPermuteSLDAggregates(t *testing.T) {
	perms := PermuteSLD("f3nri")
	set := make(map[string]bool, len(perms))
	for _, p := range perms {
		set[p.Domain] = true
	}
	// The original must never appear, and every category must contribute.
	if set["f3nri"] {
		t.Error("original SLD must not appear in permutations")
	}
	for _, want := range []string{"af3nri", "f3ni", "f3nra", "f3nr\u0456", "g3nri", "f3rni", "ff3nri"} {
		if !set[want] {
			t.Errorf("PermuteSLD missing %q", want)
		}
	}
}

func TestPermuteDomain(t *testing.T) {
	perms := PermuteDomain("f3nri", []string{"com", "net"})
	set := make(map[string]string, len(perms))
	for _, p := range perms {
		set[p.Domain] = p.Kind
	}

	if kind, ok := set["f3nri.com"]; !ok || kind != KindTLD {
		t.Errorf("expected f3nri.com as tld, got %q ok=%v", kind, ok)
	}
	if kind, ok := set["f3nri.net"]; !ok || kind != KindTLD {
		t.Errorf("expected f3nri.net as tld, got %q ok=%v", kind, ok)
	}
	if kind, ok := set["login.f3nri.com"]; !ok || kind != KindSubdomain {
		t.Errorf("expected login.f3nri.com as subdomain, got %q ok=%v", kind, ok)
	}
	if kind, ok := set["login-f3nri.com"]; !ok || kind != KindSubdomain {
		t.Errorf("expected login-f3nri.com as subdomain, got %q ok=%v", kind, ok)
	}
	if kind, ok := set["f3nri-login.com"]; !ok || kind != KindSubdomain {
		t.Errorf("expected f3nri-login.com as subdomain, got %q ok=%v", kind, ok)
	}
}

func TestBrandFilterClassify(t *testing.T) {
	f := NewBrandFilter(1, []string{"f3nri"}, []string{"f3nri.com"})

	cases := []struct {
		domain string
		want   string
		ok     bool
	}{
		{"f3nri.com", "", false},       // official
		{"www.f3nri.com", "", false},   // official subdomain
		{"login.f3nri.com", "", false}, // official subdomain
		{"f3nri.net", KindTLD, true},   // same name, different TLD
		{"f3rni.com", KindTransposition, true},
		{"f3nri.evil.com", KindSubdomain, true}, // brand as subdomain of another domain
		{"secure-f3nri.com", KindSubstring, true},
		{"fenri.com", KindHomoglyph, true}, // reads as f3nri (3 for e): visual lookalike
		{"fenry.com", "", false},           // one letter off a five-letter brand AND a digit swap: too far
		{"zzzzzz.com", "", false},
	}

	for _, tc := range cases {
		got, ok := f.Classify(tc.domain)
		if ok != tc.ok || got != tc.want {
			t.Errorf("Classify(%q) = (%q, %v), want (%q, %v)", tc.domain, got, ok, tc.want, tc.ok)
		}
	}
}

func TestShortKeywordNoiseSuppressed(t *testing.T) {
	f := NewBrandFilter(1, []string{"a101"}, []string{"a101.com.tr"})
	noise := []string{"101.com", "a10.com", "a11.com", "a01.net", "a103.com", "a105.com", "a901.com", "ax101.com"}
	for _, dom := range noise {
		if k, ok := f.Classify(dom); ok {
			t.Errorf("short-brand noise domain %q should not match a101, got (%q, true)", dom, k)
		}
	}
	for _, realHit := range []string{"a101-giris.xyz", "aa101.com", "a1001.com", "a110.com"} {
		if _, ok := f.Classify(realHit); !ok {
			t.Errorf("expected real lookalike %q to match a101", realHit)
		}
	}
}
