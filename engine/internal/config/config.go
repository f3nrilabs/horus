// Package config loads Horus runtime configuration from environment variables
// and applies safe defaults. Every tunable has a default that keeps the engine
// working with zero external services, so an empty environment is a valid
// configuration.
package config

import (
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the fully-resolved runtime configuration for horusd.
type Config struct {
	// DBPath is the SQLite database file path.
	DBPath string
	// Listen is the HTTP listen address (host:port). Default 127.0.0.1:8095.
	Listen string
	// SessionSecret is the HMAC key used to sign session cookies.
	// It is always non-empty at runtime: an ephemeral random secret is
	// generated when HORUS_SESSION_SECRET is unset.
	SessionSecret []byte
	// CookieSecure adds the Secure attribute to the session cookie. Defaults to
	// false so local development over plain HTTP works; set true behind TLS.
	CookieSecure bool
	// EvidenceDir is where screenshots and other evidence files are stored.
	EvidenceDir string

	// DNSServer is the resolver address used for verification lookups.
	DNSServer string
	// DNSQPS caps verification DNS lookups (queries per second).
	DNSQPS float64
	// VerifyWorkers is the verification worker-pool size (capped at 8).
	VerifyWorkers int
	// HTTPTimeout bounds the verification HTTP GET.
	HTTPTimeout time.Duration
	// MaxVerifyPerRun caps how many candidates a single scan verifies
	// (0 = unlimited). Protects against unbounded permutation sweeps.
	MaxVerifyPerRun int

	// CTInterval is how often the certificate-transparency poll runs.
	CTInterval time.Duration
	// CertstreamURL enables the optional real-time Certstream WebSocket
	// consumer when non-empty (e.g. ws://127.0.0.1:8080). Unset = off.
	CertstreamURL string
	// NRDTime is the daily NRD run time in "HH:MM" (UTC).
	NRDTime string
	// NRDURL is the primary newly-registered-domains daily list URL.
	NRDURL string
	// NRDURLs holds all configured NRD feeds in priority order (comma-separated
	// HORUS_NRD_URLS, falling back to NRDURL + community backup mirror).
	NRDURLs []string

	// ReverifyAfter controls when non-benign candidates are re-probed even if
	// they were not seen again in CT/NRD (default 24h).
	ReverifyAfter time.Duration
	// RetentionDays controls cleanup of expired screenshot evidence files
	// (default 90 days).
	RetentionDays int
	// RDAPEnabled toggles registrar / domain-age lookup via rdap.org.
	RDAPEnabled bool
	// ActiveProbeEnabled toggles immediate background CT + high-signal DNS
	// probing when a new brand is created.
	ActiveProbeEnabled bool

	// TelegramBotToken enables Telegram alerting when non-empty.
	TelegramBotToken string
	// WebhookSecret is the HMAC key used to sign webhook alert payloads.
	WebhookSecret string

	// LLMProvider selects "auto", "cloudflare", "openai", "opencode", "gemini", or "off".
	LLMProvider string
	// LLMEndpoint enables the optional LLM triage pass when non-empty.
	LLMEndpoint string
	LLMModel    string
	LLMAPIKey   string
	// VisionModel overrides the multimodal model used for screenshot diffing.
	VisionModel string
	// LLMTriageAll lets server-configured LLM triage run on all plans (not only Pro/Team).
	LLMTriageAll bool

	// CFAPIToken / CFAccountID enable Cloudflare URL Scanner screenshots
	// when both are set. Screenshots are skipped silently when unset.
	CFAPIToken  string
	CFAccountID string

	// AlertMinScore is the minimum score for a finding to trigger an alert.
	AlertMinScore int

	// RegistrationOpen gates POST /api/register. Default true (product
	// self-serve); set HORUS_REGISTRATION_OPEN=false to close public signups.
	RegistrationOpen bool
}

// Load reads the process environment and returns a validated Config.
func Load() (*Config, error) {
	c := &Config{
		DBPath:           getStr("HORUS_DB_PATH", "horus.db"),
		Listen:           getStr("HORUS_LISTEN", "127.0.0.1:8095"),
		CookieSecure:     getBool("HORUS_COOKIE_SECURE", false),
		EvidenceDir:      getStr("HORUS_EVIDENCE_DIR", "evidence"),
		DNSServer:        getStr("HORUS_DNS_SERVER", "1.1.1.1:53"),
		DNSQPS:           getFloat("HORUS_DNS_QPS", 10),
		VerifyWorkers:    getInt("HORUS_VERIFY_WORKERS", 8),
		HTTPTimeout:      getDur("HORUS_HTTP_TIMEOUT", 5*time.Second),
		MaxVerifyPerRun:  getInt("HORUS_MAX_VERIFY_PER_RUN", 0),
		CTInterval:         getDur("HORUS_CT_INTERVAL", 15*time.Minute),
		CertstreamURL:      getStr("HORUS_CERTSTREAM_URL", ""),
		NRDTime:            getStr("HORUS_NRD_TIME", "06:10"),
		NRDURL:             getStr("HORUS_NRD_URL", "https://smet.cz/nrd/data/today.txt"),
		ReverifyAfter:      getDur("HORUS_REVERIFY_AFTER", 24*time.Hour),
		RetentionDays:      getInt("HORUS_RETENTION_DAYS", 90),
		RDAPEnabled:        getBool("HORUS_RDAP_ENABLED", true),
		ActiveProbeEnabled: getBool("HORUS_ACTIVE_PROBE", true),
		TelegramBotToken:   getStr("HORUS_TELEGRAM_BOT_TOKEN", ""),
		WebhookSecret:      getStr("HORUS_WEBHOOK_SECRET", ""),
		LLMProvider:        strings.ToLower(getStr("HORUS_LLM_PROVIDER", "auto")),
		LLMEndpoint:        getStr("HORUS_LLM_ENDPOINT", ""),
		LLMModel:           getStr("HORUS_LLM_MODEL", "gpt-4o-mini"),
		LLMAPIKey:          getStr("HORUS_LLM_API_KEY", ""),
		VisionModel:        getStr("HORUS_VISION_MODEL", ""),
		LLMTriageAll:       getBool("HORUS_LLM_TRIAGE_ALL", true),
		CFAPIToken:         getStr("HORUS_CF_API_TOKEN", ""),
		CFAccountID:        getStr("HORUS_CF_ACCOUNT_ID", ""),
		AlertMinScore:      getInt("HORUS_ALERT_MIN_SCORE", 50),
		RegistrationOpen:   getBool("HORUS_REGISTRATION_OPEN", true),
	}
	// Auto-wire Cloudflare Workers AI when no custom LLM endpoint is provided
	// and Cloudflare API credentials already exist on the server.
	if (c.LLMProvider == "auto" || c.LLMProvider == "cloudflare") && c.LLMEndpoint == "" && c.LLMAPIKey == "" && c.CFAPIToken != "" && c.CFAccountID != "" {
		c.LLMProvider = "cloudflare"
		c.LLMEndpoint = "https://api.cloudflare.com/client/v4/accounts/" + c.CFAccountID + "/ai/v1/chat/completions"
		if os.Getenv("HORUS_LLM_MODEL") == "" {
			c.LLMModel = "@cf/meta/llama-3.3-70b-instruct-fp8-fast"
		}
		c.LLMAPIKey = c.CFAPIToken
	}
	c.NRDURLs = resolveNRDURLs(c.NRDURL)

	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := c.resolveSessionSecret(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("HORUS_LISTEN %q is not a valid host:port: %w", c.Listen, err)
	}
	if _, _, err := net.SplitHostPort(c.DNSServer); err != nil {
		return fmt.Errorf("HORUS_DNS_SERVER %q is not a valid host:port: %w", c.DNSServer, err)
	}
	if c.DNSQPS <= 0 || c.DNSQPS > 10 {
		return fmt.Errorf("HORUS_DNS_QPS must be in (0,10], got %v", c.DNSQPS)
	}
	if c.VerifyWorkers < 1 || c.VerifyWorkers > 8 {
		return fmt.Errorf("HORUS_VERIFY_WORKERS must be in [1,8], got %d", c.VerifyWorkers)
	}
	if c.HTTPTimeout <= 0 {
		return fmt.Errorf("HORUS_HTTP_TIMEOUT must be positive")
	}
	if c.CTInterval < time.Minute {
		return fmt.Errorf("HORUS_CT_INTERVAL must be at least 1m")
	}
	if c.AlertMinScore < 0 || c.AlertMinScore > 100 {
		return fmt.Errorf("HORUS_ALERT_MIN_SCORE must be in [0,100]")
	}
	if c.MaxVerifyPerRun < 0 {
		return fmt.Errorf("HORUS_MAX_VERIFY_PER_RUN must be >= 0")
	}
	if _, err := time.Parse("15:04", c.NRDTime); err != nil {
		return fmt.Errorf("HORUS_NRD_TIME %q is not valid HH:MM: %w", c.NRDTime, err)
	}
	return nil
}

func (c *Config) resolveSessionSecret() error {
	if s := os.Getenv("HORUS_SESSION_SECRET"); s != "" {
		if len(s) < 32 {
			return fmt.Errorf("HORUS_SESSION_SECRET must be at least 32 characters")
		}
		c.SessionSecret = []byte(s)
		return nil
	}
	// Ephemeral secret: sessions do not survive a restart. Logged by the caller.
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("generating session secret: %w", err)
	}
	c.SessionSecret = buf
	return nil
}

// EphemeralSecret reports whether the session secret was generated at boot
// (i.e. HORUS_SESSION_SECRET was not provided). Used for a startup log line.
func (c *Config) EphemeralSecret() bool {
	return os.Getenv("HORUS_SESSION_SECRET") == ""
}

// ValidateListenSecurity fails when the API would bind to a non-loopback
// address without Secure session cookies. Binding loopback (development) may
// default HORUS_COOKIE_SECRET to false; any non-loopback bind must set it true
// so session cookies are never sent over a non-TLS path.
func (c *Config) ValidateListenSecurity() error {
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return fmt.Errorf("HORUS_LISTEN %q is not a valid host:port: %w", c.Listen, err)
	}
	if c.CookieSecure || isLoopbackHost(host) {
		return nil
	}
	return fmt.Errorf("HORUS_COOKIE_SECURE must be true when HORUS_LISTEN (%q) is not a loopback address", c.Listen)
}

// isLoopbackHost reports whether a listen host binds only to loopback
// (127.0.0.0/8, ::1, or the "localhost" hostname). An empty host binds all
// interfaces and is therefore not loopback.
func isLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false // a non-IP hostname (e.g. a FQDN) is not loopback
	}
	return ip.IsLoopback()
}

func resolveNRDURLs(primary string) []string {
	if raw := getStr("HORUS_NRD_URLS", ""); raw != "" {
		var out []string
		for _, part := range strings.Split(raw, ",") {
			if u := strings.TrimSpace(part); u != "" {
				out = append(out, u)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	urls := []string{primary}
	if !strings.Contains(primary, "shreshta-labs") {
		urls = append(urls, "https://raw.githubusercontent.com/shreshta-labs/newly-registered-domains/main/nrd-1w.csv")
	}
	return urls
}

func getStr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func getFloat(key string, def float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return def
	}
	return f
}

func getBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func getDur(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return d
}
