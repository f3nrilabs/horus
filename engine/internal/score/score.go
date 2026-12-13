// Package score computes a deterministic 0-100 risk score for a candidate
// domain together with a machine-readable score_breakdown map, so the UI can
// always show *why* a finding scored the way it did (PRD §7.7).
//
// The score is rule-based and deterministic: identical inputs always produce
// identical outputs. There is no machine learning and no nondeterminism.
package score

import (
	"math"
	"strings"
)

// Band thresholds (PRD §7.7: ≥70 "high", 40-69 "watch", <40 "low").
const (
	BandHigh  = "high"
	BandWatch = "watch"
	BandLow   = "low"

	thresholdHigh = 70
	thresholdLow  = 40
)

// Permutation-kind base weights. Homoglyph and bitsquat are the most
// deceptive (visually near-identical), so they carry the highest weight.
var kindWeight = map[string]int{
	"homoglyph":     30,
	"bitsquat":      22,
	"transposition": 20,
	"typo":          18, // keyboard-neighbour / one-letter replacement (collect/fuzzy.go)
	"hyphenation":   16, // brand split by hyphens: ak-bank
	"combosquat":    14, // brand lookalike plus bait words: qaranti-giris
	"omission":      16,
	"vowelswap":     16,
	"repetition":    14,
	"insertion":     12,
	"tld":           12,
	"subdomain":     10,
	"substring":     8,
	"original":      0,
	"":              0,
}

// riskTLDs are TLDs commonly used for abuse. A candidate on one of these is
// weighted as higher risk.
var riskTLDs = map[string]bool{
	"xyz": true, "top": true, "site": true, "online": true, "info": true,
	"biz": true, "vip": true, "club": true, "shop": true, "store": true,
	"work": true, "live": true, "click": true, "link": true, "stream": true,
	"download": true, "racing": true, "win": true, "loan": true, "men": true,
	"faith": true, "date": true, "review": true, "science": true, "party": true,
	"bid": true, "trade": true, "webcam": true, "cfd": true, "rest": true,
	"hair": true, "casa": true, "college": true, "cyou": true, "digital": true,
	"gdn": true, "icu": true, "kim": true, "monster": true, "ml": true,
	"quest": true, "sbs": true, "tk": true, "cf": true, "ga": true, "gq": true,
	"zip": true, "mov": true, "fun": true, "bond": true, "lol": true,
	"mom": true, "press": true, "ru": true, "su": true,
}

// Input is everything the scorer needs about one candidate.
type Input struct {
	// Kind is the permutation kind (see collect.Kind*). Empty means unknown.
	Kind string
	// Domain is the candidate domain (lowercase).
	Domain string
	// Keywords are the brand's keywords (lowercase).
	Keywords []string
	// DNSResolves is whether the domain resolved A/AAAA.
	DNSResolves bool
	// HTTPStatus is the observed status (0 = no HTTP response).
	HTTPStatus int
	// Title is the observed page <title>.
	Title string
	// CandidateText is the visible text snippet from the candidate page.
	CandidateText string
	// OfficialText is the visible text from the brand's official domain.
	OfficialText string
	// TLSAgeDays is the age of the most recent cert issuance in days.
	TLSAgeDays int
	// HasCert indicates an HTTPS TLS leaf certificate was observed (allows 0-day fresh certs to score).
	HasCert bool
	// HasMX indicates the domain publishes MX mail servers (BEC/phishing email risk).
	HasMX bool
	// HasLoginForm indicates an HTML <form> with a password input was detected.
	HasLoginForm bool
	// HotlinksOfficial indicates candidate HTML loads assets from an official brand domain.
	HotlinksOfficial bool
	// IsParked indicates registrar parking markers were detected without a login form.
	IsParked bool
	// HasDomainAge signals whether RDAP returned a valid creation timestamp.
	HasDomainAge bool
	// DomainAgeDays is domain age in days from RDAP (when HasDomainAge=true).
	DomainAgeDays int
	// VisualSimilarity is the [0,1] perceptual image similarity to the brand baseline screenshot.
	VisualSimilarity float64
}

// Result is the computed score and its breakdown.
type Result struct {
	Score     int
	Band      string
	Breakdown map[string]any
}

// Band returns the band for a raw score.
func Band(s int) string {
	switch {
	case s >= thresholdHigh:
		return BandHigh
	case s >= thresholdLow:
		return BandWatch
	default:
		return BandLow
	}
}

// Score computes the deterministic score for in.
func Score(in Input) Result {
	bd := make(map[string]any)

	kind := strings.ToLower(in.Kind)
	permWeight := kindWeight[kind]
	bd["permutation_type"] = kind
	bd["permutation_weight"] = permWeight

	keywordInDomain := containsAny(in.Domain, in.Keywords)
	kwWeight := 0
	if keywordInDomain {
		kwWeight = 10
	}
	bd["keyword_in_domain"] = keywordInDomain
	bd["keyword_weight"] = kwWeight

	dnsWeight := 0
	if in.DNSResolves {
		dnsWeight = 10
	}
	bd["dns_resolves"] = in.DNSResolves
	bd["dns_weight"] = dnsWeight

	httpWeight := 0
	switch {
	case in.HTTPStatus >= 200 && in.HTTPStatus < 400:
		httpWeight = 15
	case in.HTTPStatus >= 400 && in.HTTPStatus < 600:
		httpWeight = 5
	}
	bd["http_status"] = in.HTTPStatus
	bd["http_weight"] = httpWeight

	titleKeyword := containsAny(strings.ToLower(in.Title), in.Keywords)
	titleWeight := 0
	if titleKeyword {
		titleWeight = 15
	}
	bd["title_keyword"] = titleKeyword
	bd["title_weight"] = titleWeight

	tld := tldOf(in.Domain)
	tldRisk := riskTLDs[tld]
	tldWeight := 0
	if tldRisk {
		tldWeight = 8
	}
	bd["tld"] = tld
	bd["tld_risk"] = tldRisk
	bd["tld_weight"] = tldWeight

	tlsWeight := 0
	if in.HasCert || in.TLSAgeDays > 0 {
		age := in.TLSAgeDays
		if age < 0 {
			age = 0
		}
		switch {
		case age <= 30:
			tlsWeight = 8
		case age <= 90:
			tlsWeight = 4
		}
	}
	bd["tls_days"] = in.TLSAgeDays
	bd["tls_weight"] = tlsWeight

	sim := Jaccard(WordShingles(in.CandidateText), WordShingles(in.OfficialText))
	contentWeight := int(math.Round(10 * sim))
	bd["content_similarity"] = round(sim, 3)
	bd["content_weight"] = contentWeight

	mxWeight := 0
	if in.HasMX {
		mxWeight = 6
	}
	bd["has_mx"] = in.HasMX
	bd["mx_weight"] = mxWeight

	loginWeight := 0
	if in.HasLoginForm {
		loginWeight = 18
	}
	bd["has_login_form"] = in.HasLoginForm
	bd["login_form_weight"] = loginWeight

	hotlinkWeight := 0
	if in.HotlinksOfficial {
		hotlinkWeight = 20
	}
	bd["hotlinks_official"] = in.HotlinksOfficial
	bd["hotlink_weight"] = hotlinkWeight

	ageWeight := 0
	if in.HasDomainAge {
		switch {
		case in.DomainAgeDays <= 30:
			ageWeight = 10
		case in.DomainAgeDays <= 90:
			ageWeight = 5
		case in.DomainAgeDays >= 1825 && !in.HotlinksOfficial && !titleKeyword && !in.HasLoginForm && sim < 0.25 && in.VisualSimilarity < 0.70:
			// Long-established (5+ years) unrelated sites with no impersonation
			// evidence routinely auto-renew TLS; dampen false alert noise.
			ageWeight = -12
		}
		bd["domain_age_days"] = in.DomainAgeDays
	}
	bd["domain_age_weight"] = ageWeight

	visualWeight := 0
	if in.VisualSimilarity >= 0.78 {
		visualWeight = int(math.Round(15 * ((in.VisualSimilarity - 0.75) / 0.25)))
		if visualWeight > 15 {
			visualWeight = 15
		}
		if visualWeight < 0 {
			visualWeight = 0
		}
	}
	bd["visual_similarity"] = round(in.VisualSimilarity, 3)
	bd["visual_weight"] = visualWeight

	parkedPenalty := 0
	if in.IsParked && !in.HasLoginForm && !in.HotlinksOfficial {
		parkedPenalty = -25
	}
	bd["is_parked"] = in.IsParked
	bd["parked_penalty"] = parkedPenalty

	// Dampen live sites (HTTP 2xx/3xx) that carry zero brand impersonation
	// evidence (no brand title, no login form, no hotlink, negligible text or
	// visual overlap, not a homoglyph, and not newly registered) so unrelated
	// existing businesses do not trip high-priority alerts on DNS+HTTP+MX+TLS.
	unrelatedPenalty := 0
	isFreshReg := in.HasDomainAge && in.DomainAgeDays <= 90
	if in.HTTPStatus >= 200 && in.HTTPStatus < 400 &&
		!titleKeyword && !in.HasLoginForm && !in.HotlinksOfficial &&
		sim < 0.08 && in.VisualSimilarity < 0.70 &&
		kind != "homoglyph" && !isFreshReg && !in.IsParked {
		unrelatedPenalty = -22
	}
	if unrelatedPenalty != 0 {
		bd["unrelated_live_penalty"] = unrelatedPenalty
	}

	total := permWeight + kwWeight + dnsWeight + httpWeight + titleWeight + tldWeight + tlsWeight + contentWeight +
		mxWeight + loginWeight + hotlinkWeight + ageWeight + visualWeight + parkedPenalty + unrelatedPenalty
	if total > 100 {
		total = 100
	}
	if total < 0 {
		total = 0
	}
	bd["total"] = total
	bd["band"] = Band(total)

	return Result{Score: total, Band: Band(total), Breakdown: bd}
}

// tldOf returns the last dot-separated label of a domain (a rough public-suffix
// heuristic; good enough for the risk list).
func tldOf(domain string) string {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	i := strings.LastIndexByte(d, '.')
	if i < 0 {
		return ""
	}
	return d[i+1:]
}

func containsAny(haystack string, needles []string) bool {
	if haystack == "" {
		return false
	}
	for _, n := range needles {
		if n != "" && strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// WordShingles lowercases and tokenizes text into whitespace-separated word
// tokens, returning a deduplicated set (order irrelevant for Jaccard).
func WordShingles(text string) []string {
	fields := strings.Fields(strings.ToLower(text))
	seen := make(map[string]bool, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// Jaccard returns the Jaccard similarity (intersection over union) of two
// shingle sets. Empty inputs yield 0.
func Jaccard(a, b []string) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	set := make(map[string]struct{}, len(a))
	for _, x := range a {
		set[x] = struct{}{}
	}
	inter := 0
	union := len(set)
	seen := make(map[string]bool, len(b))
	for _, x := range b {
		if _, ok := set[x]; ok {
			if !seen[x] {
				inter++
				seen[x] = true
			}
		} else if !seen[x] {
			union++
			seen[x] = true
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func round(f float64, places int) float64 {
	shift := math.Pow(10, float64(places))
	return math.Round(f*shift) / shift
}
