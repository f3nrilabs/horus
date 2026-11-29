// Package store owns the SQLite schema and all persistence queries for Horus.
// Queries are parameterized (never string-concatenated), and all timestamps
// are stored as UTC RFC3339 strings.
package store

// User is an account. PasswordHash is never exposed over the API.
type User struct {
	ID        int64  `json:"id"`
	Email     string `json:"email"`
	Plan      string `json:"plan"`
	CreatedAt string `json:"created_at"`
}

// Brand is a monitored brand.
type Brand struct {
	ID                     int64    `json:"id"`
	UserID                 int64    `json:"-"`
	Name                   string   `json:"name"`
	Keywords               []string `json:"keywords"`
	OfficialDomains        []string `json:"official_domains"`
	Exclusions             []string `json:"exclusions,omitempty"`
	BaselineScreenshotPath string   `json:"-"`
	BaselineCapturedAt     string   `json:"-"`
	IsActive               bool     `json:"is_active"`
	CreatedAt              string   `json:"created_at"`
}

// BrandStats is the per-brand rollup embedded in the brand listing.
type BrandStats struct {
	Candidates   int            `json:"candidates"`
	StatusCounts map[string]int `json:"status_counts"`
}

// Channel is an alert destination.
type Channel struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	CreatedAt string `json:"created_at"`
	LastTest  string `json:"last_test"`
}

// Finding status values (the user-facing review state, PRD §6).
const (
	StatusNew       = "new"
	StatusConfirmed = "confirmed"
	StatusBenign    = "benign"
)

// Finding is a candidate that was actually observed in CT or NRD.
type Finding struct {
	ID             int64          `json:"id"`
	BrandID        int64          `json:"brand_id"`
	Domain         string         `json:"domain"`
	Status         string         `json:"status"`
	Score          int            `json:"score"`
	ScoreBreakdown map[string]any `json:"score_breakdown"`
	FirstSeen      string         `json:"first_seen"`
	LastSeen       string         `json:"last_seen"`
	DNSResolves    bool           `json:"dns_resolves"`
	HTTPStatus     int            `json:"http_status"`
	Title          string         `json:"title"`
	IPAddresses    []string       `json:"ip_addresses"`
	Registrar      string         `json:"registrar,omitempty"`
	TLSIssuer      string         `json:"tls_issuer,omitempty"`
	ScreenshotPath string         `json:"screenshot_path,omitempty"`
}

// EvidenceItem is one recorded observation about a finding.
type EvidenceItem struct {
	Kind       string `json:"kind"`
	ObservedAt string `json:"observed_at"`
	Summary    string `json:"summary"`
	Detail     string `json:"detail"`
}

// Evidence kinds (PRD §6).
const (
	EvidenceDNS        = "dns"
	EvidenceHTTP       = "http"
	EvidenceCT         = "ct"
	EvidenceNRD        = "nrd"
	EvidenceContent    = "content"
	EvidenceScreenshot = "screenshot"
	EvidenceWhois      = "whois"
	EvidenceVisual     = "visual"
	EvidenceAgent      = "agent"
)

// CandidateToVerify is a lightweight row used by the verification pass.
type CandidateToVerify struct {
	ID          int64
	BrandID     int64
	Domain      string
	Kind        string
	PreviousSig string
}

// CandidateEnrichment carries extended live verification signals stored alongside
// the core fields.
type CandidateEnrichment struct {
	MXHosts          []string
	HasSPF           bool
	HasDMARC         bool
	HTMLHash         string
	HasLoginForm     bool
	HotlinksOfficial bool
	IsParked         bool
	Registrar        string
	DomainAgeDays    int
	AbuseEmail       string
	VisualHash       string
	VisualSimilarity float64
}
