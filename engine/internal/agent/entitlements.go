// Package agent implements Horus's pluggable, plan-gated agentic modules:
// BrandStrategist (smart onboarding keywords + false-positive exclusions),
// CandidateAnalyst (multi-signal phishing/unrelated triage + abuse draft), and
// VisualComparator (multimodal screenshot comparison).
package agent

import (
	"strings"
	"time"
)

const (
	PlanFree = "free"
	PlanPro  = "pro"
	PlanTeam = "team"
)

// Entitlements describes what deterministic and agentic capabilities a user's
// plan unlocks. Free plans run 100% deterministic verification + perceptual pHash
// at zero external AI cost; Pro/Team unlock AI onboarding, triage, and vision.
type Entitlements struct {
	Plan            string        `json:"plan"`
	MaxBrands       int           `json:"max_brands"`
	ReverifyEvery   time.Duration `json:"-"`
	AgentOnboarding bool          `json:"agent_onboarding"`
	AgentTriage     bool          `json:"agent_triage"`
	VisualAI        bool          `json:"visual_ai"`
	ActiveProbe     bool          `json:"active_probe"`
	PHashVisual     bool          `json:"phash_visual"`
}

// EntitlementsFor resolves capabilities for plan (defaulting to free).
func EntitlementsFor(plan string) Entitlements {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case PlanPro, PlanTeam:
		return Entitlements{
			Plan:            strings.ToLower(strings.TrimSpace(plan)),
			MaxBrands:       25,
			ReverifyEvery:   6 * time.Hour,
			AgentOnboarding: true,
			AgentTriage:     true,
			VisualAI:        true,
			ActiveProbe:     true,
			PHashVisual:     true,
		}
	default:
		return Entitlements{
			Plan:            PlanFree,
			MaxBrands:       5,
			ReverifyEvery:   7 * 24 * time.Hour,
			AgentOnboarding: false,
			AgentTriage:     false,
			VisualAI:        false,
			ActiveProbe:     true,
			PHashVisual:     true,
		}
	}
}
