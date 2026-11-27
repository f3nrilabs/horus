package collect

import (
	"strings"
)

// BrandFilter matches and classifies observed domains against a single
// brand's keywords and official domains.
type BrandFilter struct {
	ID       int64
	SLD      string            // primary SLD (first label of first official domain, else first keyword)
	Keywords []string          // lowercase brand keywords
	Keyword  map[string]bool   // keyword set
	Official map[string]bool   // official domains (full, lowercase)
	PermSet  map[string]string // SLD-level permutation label -> kind
}

// NewBrandFilter builds a filter for one brand. keywords and officialDomains
// are the brand's raw values; they are normalized here.
func NewBrandFilter(id int64, keywords, officialDomains []string) *BrandFilter {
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
		if ValidDomain(d) {
			f.Official[strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))] = true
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
	// Build the permutation match set from every keyword (treated as an SLD).
	for _, k := range f.Keywords {
		for _, p := range PermuteSLD(k) {
			if _, exists := f.PermSet[p.Domain]; !exists {
				f.PermSet[p.Domain] = p.Kind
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
// domains, which are never candidates).
func (f *BrandFilter) Classify(domain string) (kind string, ok bool) {
	d := strings.ToLower(strings.TrimSpace(domain))
	d = strings.TrimSuffix(d, ".")
	if d == "" || !ValidDomain(d) {
		return "", false
	}
	if f.isOfficial(d) {
		return "", false
	}

	labels := strings.Split(d, ".")
	// Exact permutation match on any label (catches subdomains carrying a
	// typosquatted label, e.g. "login.f3rn1.com").
	for _, label := range labels {
		if k, found := f.PermSet[label]; found {
			return k, true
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
		if strings.Contains(d, kw) {
			return KindSubstring, true
		}
	}
	return "", false
}
