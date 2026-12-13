package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"f3nri.com/horus/internal/agent"
	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/collect"
	"f3nri.com/horus/internal/store"
	"f3nri.com/horus/internal/verify"
)

const (
	maxBrandsPerUser = 5
	maxKeywords      = 20
	maxDomains       = 10
	minPasswordLen   = 10
	bcryptCost       = 10
)

// ---- auth handlers ----

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Operator switch: HORUS_REGISTRATION_OPEN=false closes public signups.
	if !s.cfg.RegistrationOpen {
		writeError(w, http.StatusForbidden, "registration is closed")
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	if len(req.Password) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "password must be at least 10 characters")
		return
	}
	if _, _, err := s.store.GetUserByEmail(email); err == nil {
		writeError(w, http.StatusConflict, "email already registered")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcryptCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	id, err := s.store.CreateUser(email, string(hash), now())
	if err != nil {
		if errors.Is(err, store.ErrEmailTaken) {
			writeError(w, http.StatusConflict, "email already registered")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(w, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	u, hash, err := s.store.GetUserByEmail(normalizeEmail(req.Email))
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	s.setSessionCookie(w, u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	brands, err := s.store.ListBrands(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	list := make([]brandResponse, 0, len(brands))
	for _, b := range brands {
		list = append(list, s.buildBrandResponse(b))
	}
	ent := agent.EntitlementsFor(u.Plan)
	writeJSON(w, http.StatusOK, map[string]any{
		"email":        u.Email,
		"plan":         ent.Plan,
		"entitlements": ent,
		"created_at":   u.CreatedAt,
		"brands":       list,
	})
}

// ---- brand handlers ----

type brandResponse struct {
	ID              int64              `json:"id"`
	Name            string             `json:"name"`
	Keywords        []string           `json:"keywords"`
	OfficialDomains []string           `json:"official_domains"`
	IsActive        bool               `json:"is_active"`
	CreatedAt       string             `json:"created_at"`
	Stats           brandStatsResponse `json:"stats"`
}

type brandStatsResponse struct {
	Candidates   int            `json:"candidates"`
	StatusCounts map[string]int `json:"status_counts"`
}

func (s *Server) buildBrandResponse(b store.Brand) brandResponse {
	st, err := s.store.BrandStats(b.ID)
	if err != nil {
		st = store.BrandStats{StatusCounts: map[string]int{}}
	}
	return brandResponse{
		ID:              b.ID,
		Name:            b.Name,
		Keywords:        b.Keywords,
		OfficialDomains: b.OfficialDomains,
		IsActive:        b.IsActive,
		CreatedAt:       b.CreatedAt,
		Stats:           brandStatsResponse{Candidates: st.Candidates, StatusCounts: st.StatusCounts},
	}
}

func (s *Server) handleListBrands(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	brands, err := s.store.ListBrands(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	list := make([]brandResponse, 0, len(brands))
	for _, b := range brands {
		list = append(list, s.buildBrandResponse(b))
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateBrand(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		Name            string   `json:"name"`
		Keywords        []string `json:"keywords"`
		OfficialDomains []string `json:"official_domains"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !validName(req.Name) {
		writeError(w, http.StatusBadRequest, "invalid brand name")
		return
	}
	keywords, ok := normalizeKeywords(req.Keywords)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid keyword (lowercase letters, digits, hyphens, dots only)")
		return
	}
	domains, ok := normalizeDomains(req.OfficialDomains)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid official_domains (lowercase letters, digits, hyphens, dots only)")
		return
	}
	ent := agent.EntitlementsFor(u.Plan)
	n, err := s.store.CountBrands(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n >= ent.MaxBrands {
		writeError(w, http.StatusForbidden, fmt.Sprintf("brand limit reached (%d)", ent.MaxBrands))
		return
	}

	id, err := s.store.CreateBrand(u.ID, req.Name, encodeStrings(keywords), encodeStrings(domains), now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	b, err := s.store.GetBrand(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if s.onBrandCreated != nil {
		s.onBrandCreated(*b)
	}
	writeJSON(w, http.StatusOK, s.buildBrandResponse(*b))
}

// handleSuggestBrand assists onboarding with either AI strategy (for entitled
// plans) or deterministic keyword/permutation previews (for free plan).
func (s *Server) handleSuggestBrand(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		Name            string   `json:"name"`
		OfficialDomains []string `json:"official_domains"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !validName(req.Name) {
		writeError(w, http.StatusBadRequest, "invalid brand name")
		return
	}
	domains, ok := normalizeDomains(req.OfficialDomains)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid official_domains")
		return
	}
	ent := agent.EntitlementsFor(u.Plan)
	if (ent.AgentOnboarding || s.cfg.LLMTriageAll) && s.agent != nil && s.agent.Enabled() {
		v := verify.NewVerifier(s.cfg)
		fr := v.Fetch(r.Context(), domains[0])
		if sug, err := s.agent.SuggestBrand(r.Context(), req.Name, domains[0], fr.Title, fr.Text); err == nil && sug != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"agent_enabled": true,
				"suggestion":    sug,
			})
			return
		}
	}
	sld := strings.Split(domains[0], ".")[0]
	detKeywords := []string{sld, sld + "-login", sld + "-verify", sld + "-support"}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_enabled": ent.AgentOnboarding,
		"suggestion": agent.BrandProfileSuggestion{
			SuggestedKeywords: detKeywords,
			Exclusions:        []string{},
			Industry:          "deterministic",
			Notes:             fmt.Sprintf("%d permutations active via deterministic engine.", len(collect.PermuteSLD(sld))),
			Source:            "deterministic",
		},
	})
}

func (s *Server) handleUpdateBrand(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		brandNotFound(w)
		return
	}
	b, err := s.store.GetBrand(id)
	if err != nil || b.UserID != u.ID {
		brandNotFound(w)
		return
	}

	var req struct {
		Name            *string   `json:"name"`
		Keywords        *[]string `json:"keywords"`
		OfficialDomains *[]string `json:"official_domains"`
		IsActive        *bool     `json:"is_active"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name != nil && !validName(*req.Name) {
		writeError(w, http.StatusBadRequest, "invalid brand name")
		return
	}
	var keywords, domains *[]string
	if req.Keywords != nil {
		kw, ok := normalizeKeywords(*req.Keywords)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid keyword (lowercase letters, digits, hyphens, dots only)")
			return
		}
		keywords = &kw
	}
	if req.OfficialDomains != nil {
		dm, ok := normalizeDomains(*req.OfficialDomains)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid official_domains (lowercase letters, digits, hyphens, dots only)")
			return
		}
		domains = &dm
	}
	if err := s.store.UpdateBrand(id, req.Name, keywords, domains, req.IsActive); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	updated, err := s.store.GetBrand(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, s.buildBrandResponse(*updated))
}

func (s *Server) handleDeleteBrand(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		brandNotFound(w)
		return
	}
	b, err := s.store.GetBrand(id)
	if err != nil || b.UserID != u.ID {
		brandNotFound(w)
		return
	}
	if err := s.store.DeleteBrand(id); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- finding handlers ----

// handleListFindings serves GET /api/findings.
//
// Query params:
//   - brand_id  (optional) int — filter to one owned brand
//   - status    (optional) "new"|"confirmed"|"benign"
//   - sort      (optional) "score"|"first_seen" — empty keeps the default
//     newest-first order
//   - order     (optional) "asc"|"desc" (default "desc")
//   - page      (optional) int (default 1)
//   - per_page  (optional) int (default 20, max 100)
func (s *Server) handleListFindings(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	q := r.URL.Query()

	var brandID *int64
	if raw := q.Get("brand_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid brand_id")
			return
		}
		b, err := s.store.GetBrand(id)
		if err != nil || b.UserID != u.ID {
			brandNotFound(w)
			return
		}
		brandID = &id
	}
	status := q.Get("status")
	if status != "" && status != store.StatusNew && status != store.StatusConfirmed && status != store.StatusBenign {
		writeError(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	sortParam := q.Get("sort")
	switch sortParam {
	case "", "score", "first_seen":
	default:
		writeError(w, http.StatusBadRequest, "invalid sort (want \"score\" or \"first_seen\")")
		return
	}
	orderParam := q.Get("order")
	switch orderParam {
	case "", "asc", "desc":
	default:
		writeError(w, http.StatusBadRequest, "invalid order (want \"asc\" or \"desc\")")
		return
	}

	page, _ := strconv.Atoi(q.Get("page"))
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}

	total, items, err := s.store.ListFindings(u.ID, brandID, status, sortParam, orderParam, page, perPage)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":    total,
		"page":     page,
		"per_page": perPage,
		"items":    items,
	})
}

func (s *Server) handleGetFinding(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		findingNotFound(w)
		return
	}
	f, err := s.store.GetFindingForUser(id, u.ID)
	if err != nil {
		findingNotFound(w)
		return
	}
	evidence, err := s.store.ListEvidence(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if evidence == nil {
		evidence = []store.EvidenceItem{}
	}
	timeline := make([]map[string]string, 0, len(evidence))
	for _, e := range evidence {
		timeline = append(timeline, map[string]string{
			"observed_at": e.ObservedAt,
			"kind":        e.Kind,
			"summary":     e.Summary,
		})
	}

	obj := findingToMap(*f)
	if enr, err := s.store.GetCandidateEnrichment(id); err == nil {
		obj["mx_hosts"] = enr.MXHosts
		obj["has_spf"] = enr.HasSPF
		obj["has_dmarc"] = enr.HasDMARC
		obj["html_hash"] = enr.HTMLHash
		obj["has_login_form"] = enr.HasLoginForm
		obj["hotlinks_official"] = enr.HotlinksOfficial
		obj["is_parked"] = enr.IsParked
		if enr.DomainAgeDays >= 0 {
			obj["domain_age_days"] = enr.DomainAgeDays
		}
		if enr.AbuseEmail != "" {
			obj["abuse_email"] = enr.AbuseEmail
		}
		if enr.VisualHash != "" {
			obj["visual_hash"] = enr.VisualHash
			obj["visual_similarity"] = enr.VisualSimilarity
		}
	}
	obj["evidence"] = evidence
	obj["timeline"] = timeline
	writeJSON(w, http.StatusOK, obj)
}

// handleAbuseReport generates a ready-to-send registrar/hosting takedown packet
// backed solely by verified observations recorded for this finding.
func (s *Server) handleAbuseReport(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		findingNotFound(w)
		return
	}
	f, err := s.store.GetFindingForUser(id, u.ID)
	if err != nil {
		findingNotFound(w)
		return
	}
	brand, err := s.store.GetBrand(f.BrandID)
	if err != nil {
		findingNotFound(w)
		return
	}
	enr, _ := s.store.GetCandidateEnrichment(id)
	evidence, _ := s.store.ListEvidence(id)

	var body strings.Builder
	fmt.Fprintf(&body, "Subject: Brand Impersonation / Phishing Abuse Report — %s\n\n", f.Domain)
	fmt.Fprintf(&body, "Target Brand: %s (Official: %s)\n", brand.Name, strings.Join(brand.OfficialDomains, ", "))
	fmt.Fprintf(&body, "Reported Domain: %s\n", f.Domain)
	fmt.Fprintf(&body, "Risk Score: %d / 100\n", f.Score)
	fmt.Fprintf(&body, "First Observed (UTC): %s\n", f.FirstSeen)
	fmt.Fprintf(&body, "Last Observed (UTC): %s\n", f.LastSeen)
	if len(f.IPAddresses) > 0 {
		fmt.Fprintf(&body, "Resolved IPs: %s\n", strings.Join(f.IPAddresses, ", "))
	}
	if enr.Registrar != "" || f.Registrar != "" {
		reg := enr.Registrar
		if reg == "" {
			reg = f.Registrar
		}
		fmt.Fprintf(&body, "Registrar: %s\n", reg)
	}
	if enr.DomainAgeDays >= 0 {
		fmt.Fprintf(&body, "Domain Age (RDAP): %d days\n", enr.DomainAgeDays)
	}
	if f.HTTPStatus > 0 {
		fmt.Fprintf(&body, "HTTP Probe: status %d | Title: %q\n", f.HTTPStatus, f.Title)
	}
	if enr.HTMLHash != "" {
		fmt.Fprintf(&body, "HTTP Body SHA-256: %s\n", enr.HTMLHash)
	}
	if enr.HasLoginForm {
		body.WriteString("Intent Indicator: Credential / password input form observed\n")
	}
	if enr.HotlinksOfficial {
		body.WriteString("Asset Theft: Page hotlinks assets directly from official brand domain\n")
	}
	if len(enr.MXHosts) > 0 {
		fmt.Fprintf(&body, "Mail Infrastructure (MX): %s\n", strings.Join(enr.MXHosts, ", "))
	}
	if f.TLSIssuer != "" {
		fmt.Fprintf(&body, "TLS Issuer: %s\n", f.TLSIssuer)
	}
	body.WriteString("\nRecorded Evidence Timeline:\n")
	for _, ev := range evidence {
		fmt.Fprintf(&body, "- [%s] (%s) %s\n", ev.ObservedAt, ev.Kind, ev.Summary)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"finding_id":    f.ID,
		"domain":        f.Domain,
		"abuse_email":   enr.AbuseEmail,
		"registrar":     enr.Registrar,
		"html_sha256":   enr.HTMLHash,
		"report_text":   body.String(),
		"evidence_rows": len(evidence),
	})
}

func (s *Server) handleReviewFinding(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		findingNotFound(w)
		return
	}
	if _, err := s.store.GetFindingForUser(id, u.ID); err != nil {
		findingNotFound(w)
		return
	}
	var req struct {
		Verdict string `json:"verdict"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Verdict != store.StatusConfirmed && req.Verdict != store.StatusBenign {
		writeError(w, http.StatusBadRequest, "verdict must be \"confirmed\" or \"benign\"")
		return
	}
	if err := s.store.ReviewFinding(id, req.Verdict, now()); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- channel handlers ----

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	channels, err := s.store.ListChannels(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if channels == nil {
		channels = []store.Channel{}
	}
	writeJSON(w, http.StatusOK, channels)
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	switch req.Kind {
	case "telegram":
		if !alert.ValidateChatID(strings.TrimSpace(req.Target)) {
			writeError(w, http.StatusBadRequest, "telegram target must be a numeric chat id")
			return
		}
	case "webhook":
		if !alert.ValidateWebhookTarget(strings.TrimSpace(req.Target)) {
			writeError(w, http.StatusBadRequest, "webhook target must be an http(s) URL")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "kind must be \"telegram\" or \"webhook\"")
		return
	}
	id, err := s.store.CreateChannel(u.ID, req.Kind, strings.TrimSpace(req.Target), now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	c, err := s.store.GetChannel(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		channelNotFound(w)
		return
	}
	c, err := s.store.GetChannel(id)
	if err != nil || c.UserID != u.ID {
		channelNotFound(w)
		return
	}

	msg := alert.Message{Domain: "test", BrandName: "Horus", Score: 0, Band: "low", Why: []string{"channel test"}}
	switch c.Kind {
	case "telegram":
		if s.cfg.TelegramBotToken == "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "telegram not configured"})
			return
		}
	case "webhook":
		// Real alert dispatch signs with an empty key when HORUS_WEBHOOK_SECRET
		// is unset, so the test path must behave identically: allow the test
		// (signed with the empty key) and warn instead of refusing.
		if s.cfg.WebhookSecret == "" {
			s.log.Warn("webhook secret unset; test payload will be signed with an empty key")
		}
	}

	errs := s.alert.Send(r.Context(), []alert.Target{{Kind: c.Kind, Target: c.Target}}, msg)
	if len(errs) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": errs[0].Error()})
		return
	}
	_ = s.store.SetChannelLastTest(id, now())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "sent"})
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		channelNotFound(w)
		return
	}
	c, err := s.store.GetChannel(id)
	if err != nil || c.UserID != u.ID {
		channelNotFound(w)
		return
	}
	if err := s.store.DeleteChannel(id); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- stats handlers ----

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	brands, _ := s.store.CountBrands(u.ID)
	candidates24h, _ := s.store.CountCandidates24h(u.ID, since24h())
	confirmed, _ := s.store.CountConfirmed(u.ID)
	lastScan, _ := s.store.LastScanAt()
	lastStatus, _ := s.store.LastScanStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"brands":           brands,
		"candidates_24h":   candidates24h,
		"confirmed_total":  confirmed,
		"last_scan_at":     lastScan,
		"last_scan_status": lastStatus,
	})
}

func (s *Server) handlePublicStats(w http.ResponseWriter, r *http.Request) {
	monitored, _ := s.store.CountActiveBrandsAll()
	seen, _ := s.store.CountCandidatesAll()
	alerted, _ := s.store.CountAlertedAll()
	lastScan, _ := s.store.LastScanAt()
	lastStatus, _ := s.store.LastScanStatus()
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"monitored_brands": monitored,
		"candidates_seen":  seen,
		"alerts_sent":      alerted,
		"last_scan_at":     lastScan,
		"last_scan_status": lastStatus,
	})
}

// ---- cookie ----

func (s *Server) setSessionCookie(w http.ResponseWriter, userID int64) {
	sess := Session{UserID: userID, Expires: nowUnix() + int64(sessionTTL.Seconds())}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    signSession(s.cfg.SessionSecret, sess),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
		Secure:   s.cfg.CookieSecure,
	})
}
