package api

import (
	"encoding/json"
	"strings"
	"time"

	"f3nri.com/horus/internal/store"
)

// ---- input validation (PRD §14: strict field validation) ----

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func validEmail(s string) bool {
	if len(s) < 3 || len(s) > 254 {
		return false
	}
	at := strings.IndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n")
}

// validName allows a human-readable brand name: letters, digits, spaces,
// hyphens, dots and underscores.
func validName(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || len(t) > 64 {
		return false
	}
	for _, r := range t {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == ' ', r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}

// normalizeKeywords validates each keyword (strictly lowercase letters,
// digits, hyphens and dots; no silent case-folding).
func normalizeKeywords(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	if len(in) > maxKeywords {
		return nil, false
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, k := range in {
		kk := strings.TrimSpace(k)
		if kk == "" || len(kk) > 63 || !charsetOK(kk) || seen[kk] {
			return nil, false
		}
		if strings.HasPrefix(kk, "-") || strings.HasSuffix(kk, "-") ||
			strings.HasPrefix(kk, ".") || strings.HasSuffix(kk, ".") {
			return nil, false
		}
		seen[kk] = true
		out = append(out, kk)
	}
	return out, true
}

// normalizeDomains validates each official domain (strictly lowercase).
func normalizeDomains(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	if len(in) > maxDomains {
		return nil, false
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, d := range in {
		dd := strings.TrimSpace(d)
		dd = strings.TrimSuffix(dd, ".")
		if dd == "" || len(dd) > 253 || !strings.Contains(dd, ".") || !charsetOK(dd) || seen[dd] {
			return nil, false
		}
		if strings.HasPrefix(dd, ".") || strings.HasSuffix(dd, ".") {
			return nil, false
		}
		seen[dd] = true
		out = append(out, dd)
	}
	return out, true
}

// charsetOK reports whether s contains only lowercase letters, digits,
// hyphens and dots.
func charsetOK(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}

// encodeStrings marshals a string slice to JSON (mirrors store's storage
// format without coupling this package to store internals).
func encodeStrings(ss []string) string {
	b, _ := json.Marshal(ss)
	return string(b)
}

// findingToMap converts a Finding to a JSON object map, normalizing nil
// slices/maps so the API never emits null where the contract expects [] or {}.
func findingToMap(f store.Finding) map[string]any {
	if f.ScoreBreakdown == nil {
		f.ScoreBreakdown = map[string]any{}
	}
	if f.IPAddresses == nil {
		f.IPAddresses = []string{}
	}
	b, _ := json.Marshal(f)
	var obj map[string]any
	_ = json.Unmarshal(b, &obj)
	if obj == nil {
		obj = map[string]any{}
	}
	return obj
}

func nowUnix() int64 {
	return time.Now().Unix()
}

func since24h() string {
	return time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
}
