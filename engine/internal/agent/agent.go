package agent

import "context"

// BrandProfileSuggestion holds AI-recommended keywords and false-positive
// exclusions produced when onboarding a brand.
type BrandProfileSuggestion struct {
	SuggestedKeywords []string `json:"suggested_keywords"`
	Exclusions        []string `json:"exclusions"`
	Industry          string   `json:"industry"`
	Notes             string   `json:"notes"`
	Source            string   `json:"source"`
}

// CandidateAnalysisInput feeds all deterministic observations into the analyst.
type CandidateAnalysisInput struct {
	BrandName        string
	BrandKeywords    []string
	OfficialDomains  []string
	OfficialText     string
	CandidateDomain  string
	PermutationKind  string
	Score            int
	Title            string
	CandidateText    string
	HasMX            bool
	HasLoginForm     bool
	HotlinksOfficial bool
	IsParked         bool
	Registrar        string
	DomainAgeDays    int
	VisualSimilarity float64
}

// CandidateVerdict is the structured AI analyst assessment.
type CandidateVerdict struct {
	Verdict          string  `json:"verdict"` // phishing | suspicious | parked | unrelated
	Impersonates     bool    `json:"impersonates"`
	Confidence       float64 `json:"confidence"`
	Reasoning        string  `json:"reasoning"`
	AbuseDraft       string  `json:"abuse_draft,omitempty"`
	VisualImitation  bool    `json:"visual_imitation,omitempty"`
	VisualScore0to100 int    `json:"visual_score_0_100,omitempty"`
	Provider         string  `json:"provider"`
}

// Suite bundles the pluggable agent interfaces. When nil or disabled by plan,
// callers fall back silently to deterministic behavior.
type Suite interface {
	Enabled() bool
	ProviderName() string
	SuggestBrand(ctx context.Context, brandName, officialDomain, title, text string) (*BrandProfileSuggestion, error)
	AnalyzeCandidate(ctx context.Context, in CandidateAnalysisInput) (*CandidateVerdict, error)
	CompareScreenshots(ctx context.Context, brandName, officialDomain, candidateDomain, officialPNG, candidatePNG string) (*CandidateVerdict, error)
}
