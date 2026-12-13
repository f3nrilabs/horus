package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"f3nri.com/horus/internal/agent"
	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/collect"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/score"
	"f3nri.com/horus/internal/store"
	"f3nri.com/horus/internal/verify"
	"f3nri.com/horus/internal/visual"
)

// Runner orchestrates collection -> verification -> visual/agent -> scoring ->
// alerting passes (PRD §7). It never fabricates data: every candidate comes
// from a real CT/Certstream row, NRD feed line, or resolving active DNS probe.
type Runner struct {
	cfg      *config.Config
	st       *store.Store
	al       *alert.Dispatcher
	log      *slog.Logger
	verifier *verify.Verifier
	crt      *collect.CRTClient
	nrd      *collect.NRDClient
	agent    agent.Suite
}

func newRunner(cfg *config.Config, st *store.Store, al *alert.Dispatcher, log *slog.Logger) *Runner {
	return &Runner{
		cfg:      cfg,
		st:       st,
		al:       al,
		log:      log,
		verifier: verify.NewVerifier(cfg),
		crt:      collect.NewCRTClient(),
		nrd:      collect.NewNRDClient(cfg.NRDURLs...),
		agent:    agent.NewClient(cfg.LLMProvider, cfg.LLMEndpoint, cfg.LLMModel, cfg.VisionModel, cfg.LLMAPIKey),
	}
}

// Scan run statuses stored in scan_runs.status.
const (
	scanOK      = "ok"      // every requested collector ran without error
	scanPartial = "partial" // at least one collector failed, at least one worked
	scanError   = "error"   // every requested collector failed, or setup failed
	scanIdle    = "idle"    // nothing to do: no active brands
)

// Run executes a single scan of the given kind ("ct", "nrd", or "full").
//
// A collector failure no longer disappears into a warning: the run is stored
// as "partial" or "error" with the reason in detail.errors, logged at error
// level, and surfaced through the stats endpoints.
func (r *Runner) Run(ctx context.Context, kind string) error {
	runID, err := r.st.StartScanRun(kind, now())
	if err != nil {
		return err
	}
	status := scanOK
	detail := ""
	defer func() {
		_ = r.st.FinishScanRun(runID, status, detail, now())
	}()

	start := time.Now()
	brands, err := r.st.ListAllActiveBrands()
	if err != nil {
		status, detail = scanError, err.Error()
		return err
	}
	if len(brands) == 0 {
		status, detail = scanIdle, "no active brands"
		r.log.Info("scan: no active brands", "kind", kind)
		return nil
	}

	filters := make(map[int64]*collect.BrandFilter, len(brands))
	for _, b := range brands {
		filters[b.ID] = collect.NewBrandFilter(b.ID, b.Keywords, b.OfficialDomains, b.Exclusions)
	}
	allowlist, err := r.st.ListAllowlist()
	if err != nil {
		status, detail = scanError, err.Error()
		return err
	}

	inserted := 0
	requested, failed := 0, 0
	collectErrs := map[string]string{}
	if kind == "ct" || kind == "full" {
		requested++
		n, err := r.collectCT(ctx, brands, filters, allowlist)
		inserted += n
		if err != nil {
			failed++
			collectErrs["ct"] = err.Error()
			r.log.Error("ct collection failed", "err", err, "inserted_before_failure", n)
		}
	}
	if kind == "nrd" || kind == "full" {
		requested++
		n, err := r.collectNRD(ctx, filters, allowlist)
		inserted += n
		if err != nil {
			failed++
			collectErrs["nrd"] = err.Error()
			r.log.Error("nrd collection failed", "err", err)
		}
	}
	switch {
	case failed == 0:
		status = scanOK
	case failed < requested:
		status = scanPartial
	default:
		status = scanError
	}

	verified, scored, alerted := r.verifyScoreAlert(ctx, brands)
	r.cleanupRetention()

	d := map[string]any{"inserted": inserted, "verified": verified, "scored": scored, "alerted": alerted}
	if len(collectErrs) > 0 {
		d["errors"] = collectErrs
	}
	if b, err := json.Marshal(d); err == nil {
		detail = string(b)
	}
	r.log.Info("scan complete",
		"kind", kind,
		"status", status,
		"inserted", inserted,
		"verified", verified,
		"scored", scored,
		"alerted", alerted,
		"duration", time.Since(start).String(),
	)
	return nil
}

// collectCT polls crt.sh for each brand keyword, filters to domains with
// active DNS or MX records so dead historical certs never clutter findings,
// and upserts resolving lookalike domains as candidates.
func (r *Runner) collectCT(ctx context.Context, brands []store.Brand, filters map[int64]*collect.BrandFilter, allowlist map[int64]map[string]bool) (count int, err error) {
	ts := now()
	var queryErrs []error
	defer func() {
		if err == nil && len(queryErrs) > 0 {
			err = errors.Join(queryErrs...)
		}
	}()
	type ctMatch struct {
		dom    string
		kind   string
		issuer string
	}
	for _, b := range brands {
		f := filters[b.ID]
		seen := make(map[string]bool)
		var matches []ctMatch
		for _, kw := range f.Keywords {
			entries, err := r.crt.Query(ctx, b.ID, kw)
			if err != nil {
				// One failing keyword must not silence every other brand:
				// remember it and keep going.
				queryErrs = append(queryErrs, fmt.Errorf("crt.sh %q: %w", kw, err))
				continue
			}
			for _, e := range entries {
				for _, dom := range entryDomains(e) {
					dom = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(dom)), "*.")
					dom = collect.NormalizeDomain(dom)
					if dom == "" || seen[dom] {
						continue
					}
					seen[dom] = true
					kind, ok := f.Classify(dom)
					if !ok || allowlist[b.ID][dom] {
						continue
					}
					matches = append(matches, ctMatch{dom: dom, kind: kind, issuer: e.IssuerName})
				}
			}
		}
		if len(matches) == 0 {
			continue
		}
		// Bounded concurrent DNS/MX liveness gate so expired/dead CT certs are skipped.
		live := make([]bool, len(matches))
		workers := 12
		if len(matches) < workers {
			workers = len(matches)
		}
		ch := make(chan int, len(matches))
		for i := range matches {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range ch {
					if ctx.Err() != nil {
						return
					}
					dom := matches[idx].dom
					if ips, ok := r.verifier.Resolve(ctx, dom); ok && len(ips) > 0 {
						live[idx] = true
						continue
					}
					if es := r.verifier.LookupEmailSignals(ctx, dom); len(es.MXHosts) > 0 {
						live[idx] = true
					}
				}
			}()
		}
		wg.Wait()

		for i, m := range matches {
			if !live[i] {
				continue
			}
			id, isNew, err := r.st.UpsertCandidate(b.ID, m.dom, m.kind, ts, ts)
			if err != nil {
				return count, err
			}
			if isNew {
				_ = r.st.AddEvidence(id, store.EvidenceCT, ts, "observed in certificate transparency log", m.issuer)
			}
			count++
		}
	}
	return count, nil
}

// collectNRD streams the daily NRD feed and upserts matching candidates.
func (r *Runner) collectNRD(ctx context.Context, filters map[int64]*collect.BrandFilter, allowlist map[int64]map[string]bool) (int, error) {
	ts := now()
	count := 0
	filterList := make([]*collect.BrandFilter, 0, len(filters))
	for _, f := range filters {
		filterList = append(filterList, f)
	}
	sort.Slice(filterList, func(i, j int) bool { return filterList[i].ID < filterList[j].ID })

	processed, err := r.nrd.Stream(ctx, filterList, func(c collect.NRDCandidate) error {
		if allowlist[c.BrandID][c.Domain] {
			return nil
		}
		id, isNew, err := r.st.UpsertCandidate(c.BrandID, c.Domain, c.Kind, ts, ts)
		if err != nil {
			return err
		}
		if isNew {
			_ = r.st.AddEvidence(id, store.EvidenceNRD, ts, "observed in newly-registered-domains feed", "")
		}
		count++
		return nil
	})
	r.log.Info("nrd pass", "lines", processed, "matches", count)
	return count, err
}

// brandCtx carries the per-brand facts the scorer and agent need.
type brandCtx struct {
	name            string
	keywords        []string
	officialDomains []string
	officialText    string
	baselinePath    string
}

// verifyScoreAlert verifies candidates (initial + stale re-checks), enriches
// them with MX/SPF/DMARC, HTML intent, RDAP, perceptual visual compare, and
// optional plan-gated agent triage, then scores and dispatches alerts.
func (r *Runner) verifyScoreAlert(ctx context.Context, brands []store.Brand) (verified, scored, alerted int) {
	ctxByBrand := make(map[int64]brandCtx, len(brands))
	brandUser := make(map[int64]int64, len(brands))
	userEnt := make(map[int64]agent.Entitlements)
	for _, b := range brands {
		ctxByBrand[b.ID] = brandCtx{
			name:            b.Name,
			keywords:        b.Keywords,
			officialDomains: b.OfficialDomains,
			baselinePath:    b.BaselineScreenshotPath,
		}
		brandUser[b.ID] = b.UserID
		if _, ok := userEnt[b.UserID]; !ok {
			plan := agent.PlanFree
			if u, err := r.st.GetUserByID(b.UserID); err == nil && u.Plan != "" {
				plan = u.Plan
			}
			userEnt[b.UserID] = agent.EntitlementsFor(plan)
		}
	}

	// Process pending screenshots (both candidates and brand baselines) once per pass.
	r.processBaselineScreenshots(ctx, brands, ctxByBrand)
	r.processScreenshots(ctx, brands, ctxByBrand, brandUser, userEnt)

	// Fetch each brand's official-domain text once (for content similarity & agent).
	for _, b := range brands {
		bc := ctxByBrand[b.ID]
		if len(b.OfficialDomains) > 0 {
			fr := r.verifier.Fetch(ctx, b.OfficialDomains[0])
			bc.officialText = strings.TrimSpace(fr.Title + " " + fr.Text)
		}
		ctxByBrand[b.ID] = bc
	}

	// Load all channels once, grouped by user.
	allChannels, err := r.st.ListAllChannels()
	if err != nil {
		r.log.Warn("list channels", "err", err)
		allChannels = nil
	}
	targetsByUser := make(map[int64][]alert.Target)
	for _, ch := range allChannels {
		targetsByUser[ch.UserID] = append(targetsByUser[ch.UserID], alert.Target{Kind: ch.Kind, Target: ch.Target})
	}

	toVerify, err := r.st.ListCandidatesToVerify(r.cfg.MaxVerifyPerRun)
	if err != nil {
		r.log.Warn("list candidates to verify", "err", err)
		return
	}
	seenID := make(map[int64]bool, len(toVerify))
	for _, c := range toVerify {
		seenID[c.ID] = true
	}
	if r.cfg.ReverifyAfter > 0 {
		cutoff := time.Now().UTC().Add(-r.cfg.ReverifyAfter).Format(time.RFC3339)
		staleCap := 25
		if r.cfg.MaxVerifyPerRun > 0 && r.cfg.MaxVerifyPerRun < staleCap {
			staleCap = r.cfg.MaxVerifyPerRun
		}
		if stale, err := r.st.ListStaleCandidates(staleCap, cutoff); err == nil {
			for _, s := range stale {
				if !seenID[s.ID] {
					seenID[s.ID] = true
					toVerify = append(toVerify, s)
				}
			}
		}
	}

	domains := make([]string, len(toVerify))
	officialByIdx := make([][]string, len(toVerify))
	for i, c := range toVerify {
		domains[i] = c.Domain
		officialByIdx[i] = ctxByBrand[c.BrandID].officialDomains
	}
	results := r.verifier.VerifyAllWithBrands(ctx, domains, officialByIdx)

	for i, c := range toVerify {
		res := results[i]
		bc := ctxByBrand[c.BrandID]
		ent := userEnt[brandUser[c.BrandID]]
		verified++

		_ = r.st.UpdateCandidateVerified(c.ID, res.DNSResolves, res.HTTPStatus, res.Title, encodeIPs(res.IPs), res.TLSIssuer, now())

		enr := store.CandidateEnrichment{
			MXHosts:          res.MXHosts,
			HasSPF:           res.HasSPF,
			HasDMARC:         res.HasDMARC,
			HTMLHash:         res.HTMLHash,
			HasLoginForm:     res.HasLoginForm,
			HotlinksOfficial: res.HotlinksOfficial,
			IsParked:         res.IsParked,
			Registrar:        res.Registrar,
			DomainAgeDays:    res.DomainAgeDays,
			AbuseEmail:       res.AbuseEmail,
		}
		sigDigest := buildSignalDigest(res)
		_ = r.st.UpdateCandidateEnriched(c.ID, enr, sigDigest)

		if c.PreviousSig != "" && c.PreviousSig != sigDigest {
			_ = r.st.AddEvidence(c.ID, store.EvidenceContent, now(), "verification state changed", c.PreviousSig+" -> "+sigDigest)
		}

		if res.DNSResolves {
			detail := strings.Join(res.IPs, ", ")
			if len(res.MXHosts) > 0 {
				detail += fmt.Sprintf(" | MX: %s (SPF=%v, DMARC=%v)", strings.Join(res.MXHosts, ", "), res.HasSPF, res.HasDMARC)
			}
			_ = r.st.AddEvidence(c.ID, store.EvidenceDNS, now(), "dns resolves", detail)
		} else if len(res.MXHosts) > 0 {
			_ = r.st.AddEvidence(c.ID, store.EvidenceDNS, now(), "mx resolves without web", strings.Join(res.MXHosts, ", "))
		} else {
			_ = r.st.AddEvidence(c.ID, store.EvidenceDNS, now(), "dns does not resolve", "")
		}

		if res.HTTPStatus > 0 {
			var flags []string
			if res.HasLoginForm {
				flags = append(flags, "login_form")
			}
			if res.HotlinksOfficial {
				flags = append(flags, "hotlinks_official")
			}
			if res.IsParked {
				flags = append(flags, "parked")
			}
			if res.HTMLHash != "" {
				flags = append(flags, "sha256:"+res.HTMLHash[:12])
			}
			detail := res.Title
			if len(flags) > 0 {
				detail = strings.TrimSpace(res.Title + " [" + strings.Join(flags, ", ") + "]")
			}
			_ = r.st.AddEvidence(c.ID, store.EvidenceHTTP, now(), fmt.Sprintf("http status %d", res.HTTPStatus), detail)
		}

		if res.Registrar != "" || res.DomainAgeDays >= 0 || res.AbuseEmail != "" {
			_ = r.st.AddEvidence(c.ID, store.EvidenceWhois, now(), "rdap registration record",
				fmt.Sprintf("registrar=%s age_days=%d abuse=%s", res.Registrar, res.DomainAgeDays, res.AbuseEmail))
		}

		var existingVisualSim float64
		if prevEnr, err := r.st.GetCandidateEnrichment(c.ID); err == nil {
			existingVisualSim = prevEnr.VisualSimilarity
		}

		tlsAge := 0
		hasCert := !res.CertNotBefore.IsZero()
		if hasCert {
			tlsAge = int(time.Since(res.CertNotBefore).Hours() / 24)
			if tlsAge < 0 {
				tlsAge = 0
			}
		}
		sc := score.Score(score.Input{
			Kind:             c.Kind,
			Domain:           c.Domain,
			Keywords:         bc.keywords,
			DNSResolves:      res.DNSResolves,
			HTTPStatus:       res.HTTPStatus,
			Title:            res.Title,
			CandidateText:    strings.TrimSpace(res.Title + " " + res.Text),
			OfficialText:     bc.officialText,
			TLSAgeDays:       tlsAge,
			HasCert:          hasCert,
			HasMX:            len(res.MXHosts) > 0,
			HasLoginForm:     res.HasLoginForm,
			HotlinksOfficial: res.HotlinksOfficial,
			IsParked:         res.IsParked,
			HasDomainAge:     res.DomainAgeDays >= 0,
			DomainAgeDays:    res.DomainAgeDays,
			VisualSimilarity: existingVisualSim,
		})

		if (ent.AgentTriage || r.cfg.LLMTriageAll) && r.agent != nil && r.agent.Enabled() && !res.IsParked && (sc.Score >= 38 || res.HasLoginForm || res.HotlinksOfficial) {
			llmCtx, llmCancel := context.WithTimeout(context.Background(), 20*time.Second)
			verdict, err := r.agent.AnalyzeCandidate(llmCtx, agent.CandidateAnalysisInput{
				BrandName:        bc.name,
				BrandKeywords:    bc.keywords,
				OfficialDomains:  bc.officialDomains,
				OfficialText:     bc.officialText,
				CandidateDomain:  c.Domain,
				PermutationKind:  c.Kind,
				Score:            sc.Score,
				Title:            res.Title,
				CandidateText:    res.Text,
				HasMX:            len(res.MXHosts) > 0,
				HasLoginForm:     res.HasLoginForm,
				HotlinksOfficial: res.HotlinksOfficial,
				IsParked:         res.IsParked,
				Registrar:        res.Registrar,
				DomainAgeDays:    res.DomainAgeDays,
				VisualSimilarity: existingVisualSim,
			})
			llmCancel()
			if err != nil {
				r.log.Warn("ai triage failed", "domain", c.Domain, "err", err)
			} else if verdict != nil {
				_ = r.st.AddEvidence(c.ID, store.EvidenceAgent, now(),
					fmt.Sprintf("ai triage: %s (%.0f%%)", verdict.Verdict, verdict.Confidence*100),
					fmt.Sprintf("impersonates=%v provider=%s | %s", verdict.Impersonates, verdict.Provider, verdict.Reasoning))
				sc.Breakdown["ai_verdict"] = verdict.Verdict
				sc.Breakdown["ai_confidence"] = verdict.Confidence
				if verdict.Reasoning != "" {
					sc.Breakdown["ai_reasoning"] = verdict.Reasoning
				}
				if verdict.Confidence >= 0.70 {
					vLower := strings.ToLower(strings.TrimSpace(verdict.Verdict))
					if !verdict.Impersonates && (vLower == "unrelated" || vLower == "parked") {
						if reason := aiDiscountBlocked(res); reason != "" {
							// Page text is attacker-controlled: an "unrelated"
							// verdict cannot outweigh hard evidence.
							sc.Breakdown["ai_fp_penalty_skipped"] = reason
						} else {
							sc.Breakdown["ai_fp_penalty"] = -35
							sc.Score -= 35
							if sc.Score < 0 {
								sc.Score = 0
							}
							sc.Band = score.Band(sc.Score)
							sc.Breakdown["total"] = sc.Score
							sc.Breakdown["band"] = sc.Band
						}
					} else if verdict.Impersonates && (vLower == "phishing" || vLower == "suspicious") {
						sc.Breakdown["ai_boost"] = 12
						sc.Score += 12
						if sc.Score > 100 {
							sc.Score = 100
						}
						sc.Band = score.Band(sc.Score)
						sc.Breakdown["total"] = sc.Score
						sc.Breakdown["band"] = sc.Band
					}
				}
			}
		}

		_ = r.st.SetCandidateScore(c.ID, sc.Score, sc.Breakdown)
		scored++

		if sc.Score >= 40 && !res.IsParked && res.DNSResolves && r.verifier.ScreenshotsEnabled() {
			if path, taskUUID, err := r.st.ScreenshotState(c.ID); err == nil && path == "" && taskUUID == "" {
				if uuid, err := r.verifier.SubmitScreenshot(ctx, c.Domain); err == nil && uuid != "" {
					_ = r.st.SetCandidateScreenshotTask(c.ID, uuid)
				}
			}
		}

		if r.alertCandidate(ctx, c, sc, bc, brandUser[c.BrandID], targetsByUser) {
			alerted++
		}
	}
	return
}

// aiDiscountBlocked returns why an "unrelated"/"parked" AI verdict may not
// lower the score of this page, or "" when it may. The model reads text the
// domain owner wrote, so a phishing kit can talk it into "unrelated"; hard
// signals that do not depend on that text win.
func aiDiscountBlocked(res verify.Result) string {
	switch {
	case res.HasLoginForm:
		return "login form on page"
	case res.HotlinksOfficial:
		return "page loads assets from the official domain"
	}
	return ""
}

func buildSignalDigest(res verify.Result) string {
	return fmt.Sprintf("dns=%v;mx=%d;login=%v;hotlink=%v;parked=%v;http=%d",
		res.DNSResolves, len(res.MXHosts), res.HasLoginForm, res.HotlinksOfficial, res.IsParked, res.HTTPStatus)
}

func (r *Runner) processBaselineScreenshots(ctx context.Context, brands []store.Brand, ctxByBrand map[int64]brandCtx) {
	if !r.verifier.ScreenshotsEnabled() {
		return
	}
	for _, b := range brands {
		if len(b.OfficialDomains) == 0 {
			continue
		}
		if strings.HasPrefix(b.BaselineCapturedAt, "pending:") {
			uuid := strings.TrimPrefix(b.BaselineCapturedAt, "pending:")
			path, finished, err := r.verifier.FinishScreenshot(ctx, "baseline_"+b.OfficialDomains[0], uuid)
			if err != nil {
				r.log.Warn("baseline screenshot check", "brand", b.Name, "err", err)
			}
			if !finished {
				continue
			}
			if path == "" {
				_ = r.st.UpdateBrandBaseline(b.ID, "", "")
				continue
			}
			_ = r.st.UpdateBrandBaseline(b.ID, path, now())
			bc := ctxByBrand[b.ID]
			bc.baselinePath = path
			ctxByBrand[b.ID] = bc
			continue
		}
		if b.BaselineScreenshotPath != "" {
			if _, err := os.Stat(b.BaselineScreenshotPath); err == nil {
				continue
			}
		}
		if uuid, err := r.verifier.CaptureBaselineScreenshot(ctx, b.OfficialDomains[0]); err == nil && uuid != "" {
			_ = r.st.UpdateBrandBaseline(b.ID, b.BaselineScreenshotPath, "pending:"+uuid)
		}
	}
}

// processScreenshots collects finished Cloudflare URL Scanner captures and runs
// deterministic perceptual visual comparison (plus AI Vision if plan allows).
func (r *Runner) processScreenshots(ctx context.Context, brands []store.Brand, ctxByBrand map[int64]brandCtx, brandUser map[int64]int64, userEnt map[int64]agent.Entitlements) {
	if !r.verifier.ScreenshotsEnabled() {
		return
	}
	pending, err := r.st.PendingScreenshots(25)
	if err != nil {
		r.log.Warn("list pending screenshots", "err", err)
		return
	}
	for _, p := range pending {
		path, finished, err := r.verifier.FinishScreenshot(ctx, p.Domain, p.UUID)
		if err != nil {
			r.log.Warn("screenshot check", "domain", p.Domain, "err", err)
		}
		if !finished {
			continue
		}
		if path == "" {
			_ = r.st.ClearScreenshotTask(p.ID)
			continue
		}
		_ = r.st.SetCandidateScreenshot(p.ID, path)
		_ = r.st.AddEvidence(p.ID, store.EvidenceScreenshot, now(), "screenshot captured", "1920\u00d71080 \u00b7 retained 90 days")

		f, err := r.st.GetFinding(p.ID)
		if err != nil {
			continue
		}
		bc := ctxByBrand[f.BrandID]
		if bc.baselinePath == "" {
			continue
		}
		vRes, err := visual.CompareFiles(bc.baselinePath, path)
		if err != nil {
			continue
		}
		_ = r.st.SetCandidateVisual(p.ID, vRes.CandidateHash, vRes.Combined)
		_ = r.st.AddEvidence(p.ID, store.EvidenceVisual, now(),
			fmt.Sprintf("visual similarity %.0f%% (dHash=%d/64)", vRes.Combined*100, vRes.HammingDistance),
			fmt.Sprintf("hash_sim=%.2f color_sim=%.2f", vRes.HashSimilarity, vRes.ColorSimilarity))

		ent := userEnt[brandUser[f.BrandID]]
		if ent.VisualAI && r.agent != nil && r.agent.Enabled() && vRes.Combined >= 0.65 && len(bc.officialDomains) > 0 {
			if visVerdict, err := r.agent.CompareScreenshots(ctx, bc.name, bc.officialDomains[0], f.Domain, bc.baselinePath, path); err == nil && visVerdict != nil {
				_ = r.st.AddEvidence(p.ID, store.EvidenceAgent, now(),
					fmt.Sprintf("vision compare: %s (visual=%d/100)", visVerdict.Verdict, visVerdict.VisualScore0to100),
					fmt.Sprintf("impersonates=%v | %s", visVerdict.Impersonates, visVerdict.Reasoning))
			}
		}
	}
}

// OnboardBrand runs an immediate non-blocking CT backfill + bounded proactive DNS
// permutation probe so newly created brands show live findings within a minute.
func (r *Runner) OnboardBrand(ctx context.Context, b store.Brand) {
	if !r.cfg.ActiveProbeEnabled {
		return
	}
	ts := now()
	f := collect.NewBrandFilter(b.ID, b.Keywords, b.OfficialDomains, b.Exclusions)
	allowlist, _ := r.st.ListAllowlist()

	// 1. Immediate crt.sh backfill for this brand.
	_, _ = r.collectCT(ctx, []store.Brand{b}, map[int64]*collect.BrandFilter{b.ID: f}, allowlist)

	// 2. Bounded active DNS probe on top lookalike permutations.
	cands := collect.ActiveCandidates(f.Keywords, f.Official, 300)
	for _, cand := range cands {
		if ctx.Err() != nil {
			return
		}
		if allowlist[b.ID][cand.Domain] {
			continue
		}
		if ips, ok := r.verifier.Resolve(ctx, cand.Domain); ok && len(ips) > 0 {
			id, isNew, err := r.st.UpsertCandidate(b.ID, cand.Domain, cand.Kind, ts, ts)
			if err == nil && isNew {
				_ = r.st.AddEvidence(id, store.EvidenceDNS, ts, "observed via active permutation probe", strings.Join(ips, ", "))
			}
		}
	}
	r.verifyScoreAlert(ctx, []store.Brand{b})
}

// IngestCertstreamDomain filters and records a domain seen on the real-time
// Certstream feed against all currently active brands.
func (r *Runner) IngestCertstreamDomain(ctx context.Context, domain, issuer string) {
	brands, err := r.st.ListAllActiveBrands()
	if err != nil || len(brands) == 0 {
		return
	}
	allowlist, _ := r.st.ListAllowlist()
	ts := now()
	var matchedBrands []store.Brand
	for _, b := range brands {
		f := collect.NewBrandFilter(b.ID, b.Keywords, b.OfficialDomains, b.Exclusions)
		kind, ok := f.Classify(domain)
		if !ok || allowlist[b.ID][domain] {
			continue
		}
		id, isNew, err := r.st.UpsertCandidate(b.ID, domain, kind, ts, ts)
		if err != nil {
			continue
		}
		if isNew {
			_ = r.st.AddEvidence(id, store.EvidenceCT, ts, "observed in real-time certstream", issuer)
			matchedBrands = append(matchedBrands, b)
		}
	}
	if len(matchedBrands) > 0 {
		r.verifyScoreAlert(ctx, matchedBrands)
	}
}

func (r *Runner) cleanupRetention() {
	if r.cfg.RetentionDays <= 0 || r.cfg.EvidenceDir == "" {
		return
	}
	cutoff := time.Now().UTC().Add(-time.Duration(r.cfg.RetentionDays) * 24 * time.Hour).Format(time.RFC3339)
	paths, err := r.st.ClearExpiredScreenshots(cutoff)
	if err != nil {
		return
	}
	absEv, err := filepath.Abs(r.cfg.EvidenceDir)
	if err != nil {
		return
	}
	for _, p := range paths {
		absTarget, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if strings.HasPrefix(absTarget, absEv+string(filepath.Separator)) {
			_ = os.Remove(absTarget)
		}
	}
}

// alertCandidate decides (rate limit + band change) and sends an alert.
func (r *Runner) alertCandidate(ctx context.Context, c store.CandidateToVerify, sc score.Result, bc brandCtx, userID int64, targetsByUser map[int64][]alert.Target) bool {
	lastAt, lastBand, status, _, err := r.st.GetCandidateAlertState(c.ID)
	if err != nil || status == store.StatusBenign {
		return false
	}
	if !alert.ShouldAlert(time.Now().UTC(), lastAt, lastBand, sc.Score, r.cfg.AlertMinScore) {
		return false
	}
	targets := targetsByUser[userID]
	if len(targets) == 0 {
		return false
	}
	msg := alert.Message{
		Domain:    c.Domain,
		BrandName: bc.name,
		Score:     sc.Score,
		Band:      sc.Band,
		Why:       topFactors(sc.Breakdown),
		FindingID: c.ID,
	}
	sendCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if errs := r.al.Send(sendCtx, targets, msg); len(errs) > 0 {
		r.log.Warn("alert send failed", "domain", c.Domain, "errs", len(errs), "err", errs[0])
		return false // leave last_alerted_at unset so it retries next scan
	}
	_ = r.st.SetCandidateAlertState(c.ID, now(), sc.Band)
	return true
}

// topFactors renders the top contributing score factors as human-readable
// reasons for the alert body (PRD §7.8: domain + score + why).
func topFactors(bd map[string]any) []string {
	type factor struct {
		weight int
		label  string
	}
	labels := map[string]string{
		"permutation_weight": "typosquat type",
		"keyword_weight":     "brand keyword in domain",
		"dns_weight":         "domain resolves",
		"http_weight":        "site is live",
		"title_weight":       "brand in page title",
		"tld_weight":         "high-risk TLD",
		"tls_weight":         "recent TLS cert",
		"content_weight":     "content similarity",
		"mx_weight":          "MX mail infrastructure",
		"login_form_weight":  "credential login form",
		"hotlink_weight":     "hotlinks official assets",
		"domain_age_weight":  "newly registered domain",
		"visual_weight":      "visual layout similarity",
	}
	var factors []factor
	for key, label := range labels {
		var weight int
		switch v := bd[key].(type) {
		case float64:
			weight = int(v)
		case int:
			weight = v
		}
		if weight > 0 {
			factors = append(factors, factor{weight: weight, label: label})
		}
	}
	sort.Slice(factors, func(i, j int) bool { return factors[i].weight > factors[j].weight })
	out := make([]string, 0, 4)
	for i, f := range factors {
		if i >= 3 {
			break
		}
		out = append(out, f.label)
	}
	if reason, ok := bd["ai_reasoning"].(string); ok && reason != "" {
		out = append(out, "AI: "+reason)
	}
	return out
}

// entryDomains flattens a CT entry into its observed domain names.
func entryDomains(e collect.CTEntry) []string {
	var out []string
	if cn := strings.TrimSpace(e.CommonName); cn != "" {
		out = append(out, cn)
	}
	for _, d := range strings.Split(e.NameValue, "\n") {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func encodeIPs(ips []string) string {
	if len(ips) == 0 {
		return "[]"
	}
	return fmt.Sprintf(`["%s"]`, strings.Join(ips, `","`))
}

func now() string {
	return time.Now().UTC().Format(time.RFC3339)
}
