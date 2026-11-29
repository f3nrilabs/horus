// Package collect generates and classifies lookalike candidate domains.
//
// The permutation engine is a from-scratch Go equivalent of dnstwist. It is
// used two ways:
//
//  1. As a match set: the NRD daily feed is filtered against the generated
//     permutations (plus a plain substring match on each brand keyword).
//  2. As a classifier: an *observed* domain (from CT logs or the NRD feed) is
//     tagged with the permutation kind that produced it, which feeds the
//     scoring weights.
//
// Horus never fabricates findings: the permutation engine never inserts a
// candidate into the database on its own. A domain becomes a candidate only
// when it is actually observed in the CT log or the NRD feed.
package collect

import (
	"strings"

	"golang.org/x/net/idna"
)

// Permutation kind constants. These are persisted (as part of score_breakdown)
// and are therefore a stable interface.
const (
	KindOriginal      = "original"      // the brand's own SLD (not itself a candidate)
	KindInsertion     = "insertion"     // an extra character inserted
	KindOmission      = "omission"      // a character removed
	KindRepetition    = "repetition"    // a character doubled
	KindTransposition = "transposition" // two adjacent characters swapped
	KindVowelSwap     = "vowelswap"     // a vowel swapped for another
	KindHomoglyph     = "homoglyph"     // a latin letter swapped for a cyrillic/greek lookalike
	KindSubdomain     = "subdomain"     // brand moved into/around a subdomain
	KindTLD           = "tld"           // same name on a different TLD
	KindBitsquat      = "bitsquat"      // a single bit flipped
	KindSubstring     = "substring"     // keyword appears as a substring (not a strict permutation)
)

// Permutation is a single generated candidate.
type Permutation struct {
	// Domain is a bare SLD for the SLD-level kinds (insertion, omission, …,
	// bitsquat) or a full domain for the domain-level kinds (subdomain, tld).
	Domain string
	// Kind is one of the Kind* constants.
	Kind string
}

// DefaultTLDs is the TLD set used for TLD-variant and subdomain candidates.
var DefaultTLDs = []string{
	"com", "net", "org", "io", "co", "app", "dev", "xyz", "info", "biz",
	"site", "online", "me", "ai", "cloud", "shop",
}

// subdomainTokens are common tokens prepended/appended when generating
// subdomain-style lookalikes.
var subdomainTokens = []string{
	"www", "mail", "login", "account", "secure", "verify", "portal", "app", "api", "admin",
}

const insertionAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

const vowels = "aeiou"

// homoglyphs maps an ASCII letter to its visually-similar cyrillic/greek
// code points. Only single-character substitutions are generated to keep the
// candidate set bounded.
var homoglyphs = map[rune][]rune{
	'a': {'а', 'α'}, // cyrillic small a, greek alpha
	'c': {'с'},      // cyrillic small es
	'e': {'е'},      // cyrillic small ie
	'i': {'і', 'ι'}, // ukrainian i, greek iota
	'j': {'ј'},      // cyrillic je
	'l': {'ӏ'},      // cyrillic palochka
	'm': {'м'},      // cyrillic small em
	'n': {'п'},      // cyrillic small pe
	'o': {'о', 'ο'}, // cyrillic small o, greek omicron
	'p': {'р', 'ρ'}, // cyrillic small er, greek rho
	'r': {'г'},      // cyrillic small ghe
	's': {'ѕ'},      // cyrillic small dze
	't': {'т'},      // cyrillic small te
	'x': {'х', 'χ'}, // cyrillic small ha, greek chi
	'y': {'у'},      // cyrillic small u
	'v': {'ν'},      // greek nu
	'w': {'ω'},      // greek omega
	'k': {'κ'},      // greek kappa
}

// NormalizeSLD lower-cases and validates a single-label SLD. It returns the
// normalized value and whether it is a plausible label (lowercase letters,
// digits and hyphens only, at least one character).
func NormalizeSLD(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return "", false
	}
	return s, true
}

// ValidDomain reports whether d is a plausible domain (ASCII, IDN punycode
// xn-- labels, or valid internationalized labels convertible via UTS #46 IDNA).
func ValidDomain(d string) bool {
	return NormalizeDomain(d) != ""
}

// NormalizeDomain trims, lowercases, and converts internationalized labels
// into canonical Punycode ASCII form (e.g. f3пri.com -> xn--f3ri-n3a.com).
// Returns "" when invalid.
func NormalizeDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimSuffix(d, ".")
	if d == "" || len(d) > 253 {
		return ""
	}
	ascii, err := idna.Lookup.ToASCII(d)
	if err != nil || ascii == "" || len(ascii) > 253 {
		return ""
	}
	for _, r := range ascii {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			continue
		}
		return ""
	}
	if !strings.Contains(ascii, ".") || strings.HasPrefix(ascii, ".") || strings.HasSuffix(ascii, ".") {
		return ""
	}
	return ascii
}

// DecodeIDN converts a Punycode domain back to its Unicode visual form for
// homoglyph matching and human display.
func DecodeIDN(d string) string {
	u, err := idna.Lookup.ToUnicode(strings.ToLower(strings.TrimSpace(d)))
	if err != nil || u == "" {
		return strings.ToLower(strings.TrimSpace(d))
	}
	return u
}

// ActiveCandidates builds a bounded list of high-probability lookalike
// domains for proactive DNS probing when a brand is onboarded.
func ActiveCandidates(keywords []string, official map[string]bool, maxTotal int) []Permutation {
	topTLDs := []string{"com", "net", "org", "io", "co", "app", "xyz", "site", "online"}
	var raw []Permutation
	for _, kw := range keywords {
		sld, ok := NormalizeSLD(kw)
		if !ok {
			continue
		}
		// High-signal SLD typos on .com + primary TLDs.
		// Omit single-char deletions on <=4-char brands to avoid 3-letter generic collisions.
		var sldTypos []Permutation
		if len(sld) >= 5 {
			sldTypos = append(sldTypos, omissions(sld)...)
		}
		sldTypos = append(sldTypos, transpositions(sld)...)
		sldTypos = append(sldTypos, repetitions(sld)...)
		sldTypos = append(sldTypos, bitsquats(sld)...)
		sldTypos = append(sldTypos, vowelSwaps(sld)...)
		for _, p := range dedupe(sldTypos) {
			raw = append(raw, Permutation{Domain: p.Domain + ".com", Kind: p.Kind})
			raw = append(raw, Permutation{Domain: p.Domain + ".net", Kind: p.Kind})
		}
		// Exact keyword on alternate TLDs + common phishing prefixes.
		for _, tld := range topTLDs {
			raw = append(raw, Permutation{Domain: sld + "." + tld, Kind: KindTLD})
		}
		for _, tok := range subdomainTokens {
			raw = append(raw, Permutation{Domain: sld + "-" + tok + ".com", Kind: KindSubstring})
			raw = append(raw, Permutation{Domain: tok + "-" + sld + ".com", Kind: KindSubstring})
		}
		// Homoglyph ASCII punycodes.
		for _, h := range homoglyphSwaps(sld) {
			if ascii := NormalizeDomain(h.Domain + ".com"); ascii != "" {
				raw = append(raw, Permutation{Domain: ascii, Kind: KindHomoglyph})
			}
		}
	}
	seen := make(map[string]bool, len(raw))
	out := make([]Permutation, 0, len(raw))
	for _, p := range raw {
		if seen[p.Domain] || official[p.Domain] {
			continue
		}
		seen[p.Domain] = true
		out = append(out, p)
		if maxTotal > 0 && len(out) >= maxTotal {
			break
		}
	}
	return out
}

// PermuteSLD generates the SLD-level permutations (insertion, omission,
// repetition, transposition, vowel-swap, homoglyph, bitsquat) for a bare SLD.
// The returned Domain values are bare SLDs; the original SLD is not included.
// For short keywords (<=4 chars), omission and arbitrary insertion are omitted
// because shrinking a 4-char brand to 3 chars generates heavy generic noise.
func PermuteSLD(sld string) []Permutation {
	sld, ok := NormalizeSLD(sld)
	if !ok {
		return nil
	}
	var out []Permutation
	if len(sld) >= 5 {
		out = append(out, insertions(sld)...)
		out = append(out, omissions(sld)...)
	}
	out = append(out, repetitions(sld)...)
	out = append(out, transpositions(sld)...)
	out = append(out, vowelSwaps(sld)...)
	out = append(out, homoglyphSwaps(sld)...)
	out = append(out, bitsquats(sld)...)
	return dedupe(out)
}

// PermuteDomain generates domain-level permutations (TLD variants and
// subdomain-style lookalikes) for an SLD across the given TLDs.
func PermuteDomain(sld string, tlds []string) []Permutation {
	sld, ok := NormalizeSLD(sld)
	if !ok {
		return nil
	}
	var out []Permutation
	for _, tld := range tlds {
		tld = strings.ToLower(strings.TrimSpace(tld))
		if tld == "" {
			continue
		}
		out = append(out, Permutation{Domain: sld + "." + tld, Kind: KindTLD})
		for _, tok := range subdomainTokens {
			out = append(out, Permutation{Domain: tok + "." + sld + "." + tld, Kind: KindSubdomain})
			out = append(out, Permutation{Domain: tok + "-" + sld + "." + tld, Kind: KindSubdomain})
			out = append(out, Permutation{Domain: sld + "-" + tok + "." + tld, Kind: KindSubdomain})
		}
	}
	return dedupe(out)
}

func insertions(s string) []Permutation {
	out := make([]Permutation, 0, len(s)*len(insertionAlphabet))
	for i := 0; i <= len(s); i++ {
		for _, c := range insertionAlphabet {
			out = append(out, Permutation{Domain: s[:i] + string(c) + s[i:], Kind: KindInsertion})
		}
	}
	return out
}

func omissions(s string) []Permutation {
	if len(s) < 2 {
		return nil
	}
	out := make([]Permutation, 0, len(s))
	for i := 0; i < len(s); i++ {
		out = append(out, Permutation{Domain: s[:i] + s[i+1:], Kind: KindOmission})
	}
	return out
}

func repetitions(s string) []Permutation {
	out := make([]Permutation, 0, len(s))
	for i := 0; i < len(s); i++ {
		out = append(out, Permutation{Domain: s[:i+1] + string(s[i]) + s[i+1:], Kind: KindRepetition})
	}
	return out
}

func transpositions(s string) []Permutation {
	if len(s) < 2 {
		return nil
	}
	out := make([]Permutation, 0, len(s)-1)
	b := []byte(s)
	for i := 0; i < len(b)-1; i++ {
		if b[i] == b[i+1] {
			continue
		}
		swapped := append([]byte(nil), b...)
		swapped[i], swapped[i+1] = swapped[i+1], swapped[i]
		out = append(out, Permutation{Domain: string(swapped), Kind: KindTransposition})
	}
	return out
}

func vowelSwaps(s string) []Permutation {
	var out []Permutation
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if !strings.ContainsRune(vowels, rune(b[i])) {
			continue
		}
		for _, v := range vowels {
			if v == rune(b[i]) {
				continue
			}
			swapped := append([]byte(nil), b...)
			swapped[i] = byte(v)
			out = append(out, Permutation{Domain: string(swapped), Kind: KindVowelSwap})
		}
	}
	return out
}

func homoglyphSwaps(s string) []Permutation {
	var out []Permutation
	for i, r := range s {
		alts, ok := homoglyphs[r]
		if !ok {
			continue
		}
		for _, alt := range alts {
			runes := []rune(s)
			runes[i] = alt
			out = append(out, Permutation{Domain: string(runes), Kind: KindHomoglyph})
		}
	}
	return out
}

func bitsquats(s string) []Permutation {
	var out []Permutation
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		orig := b[i]
		// Only bit-flip letters: flipping bits in digits ('0'..'9') turns
		// alphanumeric brands (e.g. a101) into unrelated numbered domains (a103, a105).
		if orig < 'a' || orig > 'z' {
			continue
		}
		for bit := 0; bit < 8; bit++ {
			flipped := orig ^ (1 << bit)
			if flipped == orig || !isHostChar(flipped) {
				continue
			}
			swapped := append([]byte(nil), b...)
			swapped[i] = flipped
			out = append(out, Permutation{Domain: string(swapped), Kind: KindBitsquat})
		}
	}
	return out
}

func isHostChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
}

// dedupe removes duplicate (domain) entries, keeping the first occurrence
// (and therefore the first/priority kind).
func dedupe(perms []Permutation) []Permutation {
	seen := make(map[string]bool, len(perms))
	out := make([]Permutation, 0, len(perms))
	for _, p := range perms {
		if seen[p.Domain] {
			continue
		}
		seen[p.Domain] = true
		out = append(out, p)
	}
	return out
}
