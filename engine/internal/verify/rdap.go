package verify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// RDAPInfo holds domain registration metadata resolved from rdap.org.
type RDAPInfo struct {
	Registrar  string
	CreatedAt  time.Time
	AgeDays    int // -1 when registration timestamp is absent
	AbuseEmail string
}

// RDAPClient fetches registrar, registration date, and abuse contact via RDAP
// with a simple per-domain in-memory cache and low QPS rate limit.
type RDAPClient struct {
	base    string
	enabled bool
	http    *http.Client
	limiter *qpsLimiter
	mu      sync.Mutex
	cache   map[string]RDAPInfo
}

// NewRDAPClient creates an RDAP client (disabled when enabled=false).
func NewRDAPClient(enabled bool) *RDAPClient {
	return &RDAPClient{
		base:    "https://rdap.org/domain/",
		enabled: enabled,
		http:    &http.Client{Timeout: 8 * time.Second},
		limiter: newQPSLimiter(2),
		cache:   make(map[string]RDAPInfo),
	}
}

// Lookup queries RDAP for the registrable domain and returns metadata.
// Errors are non-fatal and return AgeDays = -1.
func (c *RDAPClient) Lookup(ctx context.Context, domain string) (RDAPInfo, bool) {
	if c == nil || !c.enabled {
		return RDAPInfo{AgeDays: -1}, false
	}
	regDom := registrableDomain(domain)
	if regDom == "" {
		return RDAPInfo{AgeDays: -1}, false
	}

	c.mu.Lock()
	if cached, ok := c.cache[regDom]; ok {
		c.mu.Unlock()
		return cached, true
	}
	c.mu.Unlock()

	if err := c.limiter.Wait(ctx); err != nil {
		return RDAPInfo{AgeDays: -1}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+url.PathEscape(regDom), nil)
	if err != nil {
		return RDAPInfo{AgeDays: -1}, false
	}
	req.Header.Set("User-Agent", verifyUserAgent)
	req.Header.Set("Accept", "application/rdap+json, application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return RDAPInfo{AgeDays: -1}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return RDAPInfo{AgeDays: -1}, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return RDAPInfo{AgeDays: -1}, false
	}

	info := ParseRDAPResponse(body, time.Now().UTC())
	c.mu.Lock()
	c.cache[regDom] = info
	c.mu.Unlock()
	return info, true
}

type rdapDoc struct {
	Events []struct {
		EventAction string `json:"eventAction"`
		EventDate   string `json:"eventDate"`
	} `json:"events"`
	Entities []rdapEntity `json:"entities"`
}

type rdapEntity struct {
	Roles      []string     `json:"roles"`
	VCardArray []any        `json:"vcardArray"`
	Entities   []rdapEntity `json:"entities"`
}

// ParseRDAPResponse extracts registrar, registration age, and abuse contact from
// an RDAP JSON payload. Exported for unit testing.
func ParseRDAPResponse(body []byte, now time.Time) RDAPInfo {
	info := RDAPInfo{AgeDays: -1}
	var doc rdapDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return info
	}
	for _, ev := range doc.Events {
		if strings.EqualFold(ev.EventAction, "registration") {
			if t, err := parseRDAPTime(ev.EventDate); err == nil {
				info.CreatedAt = t
				days := int(now.Sub(t).Hours() / 24)
				if days < 0 {
					days = 0
				}
				info.AgeDays = days
			}
			break
		}
	}
	for _, ent := range doc.Entities {
		extractEntityInfo(ent, &info)
	}
	return info
}

func extractEntityInfo(ent rdapEntity, info *RDAPInfo) {
	hasRole := func(target string) bool {
		for _, r := range ent.Roles {
			if strings.EqualFold(r, target) {
				return true
			}
		}
		return false
	}
	fn, email := parseVCard(ent.VCardArray)
	if hasRole("registrar") && info.Registrar == "" && fn != "" {
		info.Registrar = fn
	}
	if hasRole("abuse") && info.AbuseEmail == "" && email != "" {
		info.AbuseEmail = email
	}
	for _, sub := range ent.Entities {
		extractEntityInfo(sub, info)
	}
}

func parseVCard(vcard []any) (fn, email string) {
	if len(vcard) < 2 {
		return "", ""
	}
	props, ok := vcard[1].([]any)
	if !ok {
		return "", ""
	}
	for _, p := range props {
		arr, ok := p.([]any)
		if !ok || len(arr) < 4 {
			continue
		}
		name, _ := arr[0].(string)
		val, _ := arr[3].(string)
		val = strings.TrimSpace(val)
		switch strings.ToLower(name) {
		case "fn":
			if fn == "" {
				fn = val
			}
		case "email":
			if email == "" {
				email = val
			}
		}
	}
	return fn, email
}

func parseRDAPTime(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05Z", "2006-01-02"} {
		if t, err := time.Parse(layout, strings.TrimSpace(raw)); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, context.Canceled
}

// registrableDomain reduces subdomains like login.example.com -> example.com
// (handling common two-label ccTLD patterns like .co.uk / .com.tr).
func registrableDomain(domain string) string {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	parts := strings.Split(d, ".")
	if len(parts) < 2 {
		return ""
	}
	if len(parts) == 2 {
		return d
	}
	secondLast := parts[len(parts)-2]
	last := parts[len(parts)-1]
	if len(last) == 2 && (secondLast == "co" || secondLast == "com" || secondLast == "org" || secondLast == "net" || secondLast == "gov" || secondLast == "edu") && len(parts) >= 3 {
		return strings.Join(parts[len(parts)-3:], ".")
	}
	return strings.Join(parts[len(parts)-2:], ".")
}
