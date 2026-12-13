package collect

import (
	"strings"

	"golang.org/x/net/idna"
)

// BrandFilter matches and classifies observed domains against a single
// brand's keywords, official domains, and negative false-positive exclusions.
type BrandFilter struct {
	ID         int64
	SLD        string            // primary SLD (first label of first official domain, else first keyword)
	Keywords   []string          // lowercase brand keywords
	Exclusions []string          // lowercase negative terms (e.g. "canine", "veterinary")
	Keyword    map[string]bool   // keyword set
	Official   map[string]bool   // official domains (full, lowercase)
	PermSet    map[string]string // SLD-level permutation label (Unicode + Punycode) -> kind
	fuzzy      []fuzzyKeyword    // keywords prepared for fuzzy matching (fuzzy.go)
}

// NewBrandFilter builds a filter for one brand. keywords and officialDomains
// are the brand's raw values; they are normalized here. Optional exclusions
// suppress known unrelated domains.
func NewBrandFilter(id int64, keywords, officialDomains []string, exclusions ...[]string) *BrandFilter {
	f := &BrandFilter{
		ID:       id,
		Keyword:  make(map[string]bool),
		Official: make(map[string]bool),
		PermSet:  make(map[string]string),
	}
	for _, k := range keywords {
		if nk, ok := NormalizeSLD(k); ok {
			f.Keywords = append(f.Keywords, nk)
			f.Keyword[nk] = true
		}
	}
	for _, d := range officialDomains {
		if norm := NormalizeDomain(d); norm != "" {
			f.Official[norm] = true
		}
	}
	for _, list := range exclusions {
		for _, ex := range list {
			if clean := strings.ToLower(strings.TrimSpace(ex)); clean != "" {
				f.Exclusions = append(f.Exclusions, clean)
			}
		}
	}
	// Primary SLD.
	if len(officialDomains) > 0 {
		if first := firstLabel(officialDomains[0]); first != "" {
			f.SLD = first
		}
	}
	if f.SLD == "" && len(f.Keywords) > 0 {
		f.SLD = f.Keywords[0]
	}
	for _, k := range f.Keywords {
		if fk, ok := newFuzzyKeyword(k); ok {
			f.fuzzy = append(f.fuzzy, fk)
		}
	}
	// Build the permutation match set from every keyword (both Unicode and
	// Punycode labels so xn-- homoglyphs from CT/NRD match directly).
	for _, k := range f.Keywords {
		for _, p := range PermuteSLD(k) {
			if _, exists := f.PermSet[p.Domain]; !exists {
				f.PermSet[p.Domain] = p.Kind
			}
			if p.Kind == KindHomoglyph {
				if ascii, err := idna.Lookup.ToASCII(p.Domain); err == nil && ascii != "" {
					if _, exists := f.PermSet[ascii]; !exists {
						f.PermSet[ascii] = KindHomoglyph
					}
				}
			}
		}
	}
	return f
}

// firstLabel returns the first dot-separated label of a domain, lowercased.
func firstLabel(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimSuffix(d, ".")
	if i := strings.IndexByte(d, '.'); i >= 0 {
		return d[:i]
	}
	return d
}

// isOfficial reports whether d is a brand's own domain or a subdomain of one.
func (f *BrandFilter) isOfficial(d string) bool {
	if f.Official[d] {
		return true
	}
	for off := range f.Official {
		if strings.HasSuffix(d, "."+off) {
			return true
		}
	}
	return false
}

// Classify returns the permutation kind for an observed domain, or ok=false
// when the domain is not a lookalike of this brand (including the brand's own
// domains and configured exclusions).
func (f *BrandFilter) Classify(domain string) (kind string, ok bool) {
	d := NormalizeDomain(domain)
	if d == "" {
		return "", false
	}
	if f.isOfficial(d) {
		return "", false
	}
	unicodeDom := DecodeIDN(d)
	for _, ex := range f.Exclusions {
		if strings.Contains(d, ex) || strings.Contains(unicodeDom, ex) {
			return "", false
		}
	}

	labels := strings.Split(d, ".")
	// Exact permutation match on any label (ASCII or Punycode xn-- label).
	for _, label := range labels {
		if k, found := f.PermSet[label]; found {
			return k, true
		}
		if decoded := DecodeIDN(label); decoded != label {
			if k, found := f.PermSet[decoded]; found {
				return k, true
			}
		}
	}
	// Same name on a different TLD, or brand moved into a subdomain.
	if f.Keyword[labels[0]] {
		if len(labels) == 2 {
			return KindTLD, true
		}
		if len(labels) >= 3 {
			return KindSubdomain, true
		}
	}
	// Loose substring match (e.g. "secure-f3nri.com").
	for _, kw := range f.Keywords {
		if strings.Contains(d, kw) || strings.Contains(unicodeDom, kw) {
			return KindSubstring, true
		}
	}
	// Lookalikes the single-edit permutation set cannot express: ASCII and
	// Unicode confusables, hyphenation, typos, brand lookalike + extra words.
	return f.fuzzyClassify(unicodeDom)
}
