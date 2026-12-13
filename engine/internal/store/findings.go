package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ---- JSON helpers ----

func encodeStrings(ss []string) string {
	if ss == nil {
		ss = []string{}
	}
	b, _ := json.Marshal(ss)
	return string(b)
}

func decodeStrings(s string) []string {
	var out []string
	if s == "" {
		return []string{}
	}
	_ = json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func encodeBreakdown(m map[string]any) string {
	if m == nil {
		return ""
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func decodeBreakdown(s string) map[string]any {
	if s == "" {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(s), &m)
	return m
}

// ---- candidates / findings ----

// UpsertCandidate records an observed candidate, deduplicating on
// (brand_id, domain). It returns the row id and whether the candidate is new
// (first observation). isNew drives the alert decision.
//
// NOTE: this relies on the store being single-writer (MaxOpenConns(1)) and the
// collectors running sequentially; there is no concurrent-insert race to guard.
func (s *Store) UpsertCandidate(brandID int64, domain, kind, firstSeen, lastSeen string) (int64, bool, error) {
	var id int64
	err := s.db.QueryRow(
		`SELECT id FROM candidates WHERE brand_id = ? AND domain = ?`,
		brandID, domain,
	).Scan(&id)
	switch {
	case err == nil:
		if _, e := s.db.Exec(`UPDATE candidates SET last_seen = ? WHERE id = ?`, lastSeen, id); e != nil {
			return 0, false, fmt.Errorf("store: touch candidate: %w", e)
		}
		return id, false, nil
	case errors.Is(err, sql.ErrNoRows):
		res, e := s.db.Exec(
			`INSERT INTO candidates (brand_id, domain, kind, status, score, first_seen, last_seen)
			 VALUES (?, ?, ?, 'new', 0, ?, ?)`,
			brandID, domain, kind, firstSeen, lastSeen,
		)
		if e != nil {
			return 0, false, fmt.Errorf("store: insert candidate: %w", e)
		}
		id, _ = res.LastInsertId()
		return id, true, nil
	default:
		return 0, false, fmt.Errorf("store: lookup candidate: %w", err)
	}
}

const findingColumns = `c.id, c.brand_id, c.domain, c.status, c.score, COALESCE(c.score_breakdown, ''),
	c.first_seen, c.last_seen, c.dns_resolves, COALESCE(c.http_status, 0), COALESCE(c.title, ''),
	COALESCE(c.ip_addresses, '[]'), COALESCE(c.registrar, ''), COALESCE(c.tls_issuer, ''), COALESCE(c.screenshot_path, '')`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFinding(sc rowScanner) (Finding, error) {
	var f Finding
	var breakdown string
	var ips string
	var dns int
	err := sc.Scan(
		&f.ID, &f.BrandID, &f.Domain, &f.Status, &f.Score, &breakdown,
		&f.FirstSeen, &f.LastSeen, &dns, &f.HTTPStatus, &f.Title,
		&ips, &f.Registrar, &f.TLSIssuer, &f.ScreenshotPath,
	)
	if err != nil {
		return f, err
	}
	f.DNSResolves = dns != 0
	f.ScoreBreakdown = decodeBreakdown(breakdown)
	if f.ScoreBreakdown == nil {
		f.ScoreBreakdown = map[string]any{}
	}
	f.IPAddresses = decodeStrings(ips)
	return f, nil
}

// GetFinding returns a finding by id (no ownership check).
func (s *Store) GetFinding(id int64) (*Finding, error) {
	row := s.db.QueryRow(`SELECT `+findingColumns+` FROM candidates c WHERE c.id = ?`, id)
	f, err := scanFinding(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get finding: %w", err)
	}
	return &f, nil
}

// GetFindingForUser returns a finding only if it belongs to a brand owned by
// userID; otherwise ErrNotFound.
func (s *Store) GetFindingForUser(id, userID int64) (*Finding, error) {
	row := s.db.QueryRow(
		`SELECT `+findingColumns+` FROM candidates c
		 JOIN brands b ON b.id = c.brand_id
		 WHERE c.id = ? AND b.user_id = ?`,
		id, userID,
	)
	f, err := scanFinding(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get finding for user: %w", err)
	}
	return &f, nil
}

// ListFindings pages a user's findings with optional brand and status filters.
// sort/order select the ORDER BY from a fixed whitelist (never interpolated
// user input); an empty sort preserves the default newest-first order.
func (s *Store) ListFindings(userID int64, brandID *int64, status, sort, order string, page, perPage int) (int, []Finding, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}

	dir := "DESC"
	if order == "asc" {
		dir = "ASC"
	}
	orderBy := "c.id DESC" // existing default: newest first
	switch sort {
	case "score":
		orderBy = "c.score " + dir + ", c.id DESC"
	case "first_seen":
		orderBy = "c.first_seen " + dir + ", c.id DESC"
	}

	where := []string{"b.user_id = ?"}
	args := []any{userID}
	if brandID != nil {
		where = append(where, "c.brand_id = ?")
		args = append(args, *brandID)
	}
	if status != "" {
		where = append(where, "c.status = ?")
		args = append(args, status)
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM candidates c JOIN brands b ON b.id = c.brand_id WHERE `+cond,
		args...,
	).Scan(&total); err != nil {
		return 0, nil, fmt.Errorf("store: count findings: %w", err)
	}

	offset := (page - 1) * perPage
	query := `SELECT ` + findingColumns + ` FROM candidates c
		JOIN brands b ON b.id = c.brand_id
		WHERE ` + cond + ` ORDER BY ` + orderBy + ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), perPage, offset)

	rows, err := s.db.Query(query, queryArgs...)
	if err != nil {
		return 0, nil, fmt.Errorf("store: list findings: %w", err)
	}
	defer rows.Close()

	var items []Finding
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return 0, nil, err
		}
		items = append(items, f)
	}
	if items == nil {
		items = []Finding{}
	}
	return total, items, rows.Err()
}

// ListCandidatesToVerify returns candidates that need (re)verification,
// ordered oldest-first, capped at limit (0 = unlimited).
func (s *Store) ListCandidatesToVerify(limit int) ([]CandidateToVerify, error) {
	query := `SELECT id, brand_id, domain, kind, COALESCE(signal_digest, '') FROM candidates
		WHERE status != 'benign'
		  AND (last_verified_at IS NULL OR last_verified_at < last_seen)
		ORDER BY first_seen ASC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	return s.scanCandidatesToVerify(query, args...)
}

// ListStaleCandidates returns non-benign candidates whose last verification is
// older than cutoff (RFC3339), so dormant/parked domains are periodically
// re-checked for phishing activation.
func (s *Store) ListStaleCandidates(limit int, cutoff string) ([]CandidateToVerify, error) {
	query := `SELECT id, brand_id, domain, kind, COALESCE(signal_digest, '') FROM candidates
		WHERE status != 'benign'
		  AND last_verified_at IS NOT NULL
		  AND last_verified_at < ?
		ORDER BY last_verified_at ASC`
	args := []any{cutoff}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	return s.scanCandidatesToVerify(query, args...)
}

func (s *Store) scanCandidatesToVerify(query string, args ...any) ([]CandidateToVerify, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list candidates to verify: %w", err)
	}
	defer rows.Close()
	var out []CandidateToVerify
	for rows.Next() {
		var c CandidateToVerify
		if err := rows.Scan(&c.ID, &c.BrandID, &c.Domain, &c.Kind, &c.PreviousSig); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateCandidateVerified persists verification results and stamps the verify
// time so the candidate is not re-verified until re-observed.
func (s *Store) UpdateCandidateVerified(id int64, dnsResolves bool, httpStatus int, title, ipsJSON, tlsIssuer, verifiedAt string) error {
	dns := 0
	if dnsResolves {
		dns = 1
	}
	_, err := s.db.Exec(
		`UPDATE candidates SET dns_resolves = ?, http_status = ?, title = ?, ip_addresses = ?, tls_issuer = ?, last_verified_at = ? WHERE id = ?`,
		dns, httpStatus, title, ipsJSON, tlsIssuer, verifiedAt, id,
	)
	if err != nil {
		return fmt.Errorf("store: update candidate verified: %w", err)
	}
	return nil
}

// SetCandidateScore persists the score and its breakdown.
func (s *Store) SetCandidateScore(id int64, score int, breakdown map[string]any) error {
	_, err := s.db.Exec(
		`UPDATE candidates SET score = ?, score_breakdown = ? WHERE id = ?`,
		score, encodeBreakdown(breakdown), id,
	)
	if err != nil {
		return fmt.Errorf("store: set candidate score: %w", err)
	}
	return nil
}

// SetCandidateScreenshot persists a screenshot path and clears the pending
// capture task.
func (s *Store) SetCandidateScreenshot(id int64, path string) error {
	_, err := s.db.Exec(`UPDATE candidates SET screenshot_path = ?, screenshot_task_uuid = NULL WHERE id = ?`, path, id)
	return err
}

// SetCandidateScreenshotTask records an in-flight Cloudflare URL Scanner task
// so a later scan can collect the finished screenshot without blocking.
func (s *Store) SetCandidateScreenshotTask(id int64, uuid string) error {
	_, err := s.db.Exec(`UPDATE candidates SET screenshot_task_uuid = ? WHERE id = ?`, uuid, id)
	return err
}

// ClearScreenshotTask forgets a capture task (failed or no longer wanted).
func (s *Store) ClearScreenshotTask(id int64) error {
	_, err := s.db.Exec(`UPDATE candidates SET screenshot_task_uuid = NULL WHERE id = ?`, id)
	return err
}

// ScreenshotState reports whether a candidate already has a screenshot or an
// in-flight capture task.
func (s *Store) ScreenshotState(id int64) (path, taskUUID string, err error) {
	var p, u sql.NullString
	err = s.db.QueryRow(`SELECT screenshot_path, screenshot_task_uuid FROM candidates WHERE id = ?`, id).Scan(&p, &u)
	if err != nil {
		return "", "", err
	}
	return p.String, u.String, nil
}

// PendingShot is a candidate with an in-flight screenshot capture.
type PendingShot struct {
	ID     int64
	Domain string
	UUID   string
}

// PendingScreenshots lists candidates whose Cloudflare scan has been submitted
// but not yet collected, oldest first.
func (s *Store) PendingScreenshots(limit int) ([]PendingShot, error) {
	q := `SELECT id, domain, screenshot_task_uuid FROM candidates
		WHERE screenshot_task_uuid IS NOT NULL AND screenshot_task_uuid != ''
		  AND (screenshot_path IS NULL OR screenshot_path = '')
		ORDER BY last_seen DESC`
	args := []any{}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: pending screenshots: %w", err)
	}
	defer rows.Close()
	var out []PendingShot
	for rows.Next() {
		var p PendingShot
		if err := rows.Scan(&p.ID, &p.Domain, &p.UUID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ReviewFinding sets the review status. Marking benign also allowlists the
// domain (never re-alerted), and any status change re-arms alerting.
func (s *Store) ReviewFinding(id int64, status string, now string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: review begin: %w", err)
	}
	defer tx.Rollback()

	var brandID int64
	var domain, prev string
	err = tx.QueryRow(`SELECT brand_id, domain, status FROM candidates WHERE id = ?`, id).Scan(&brandID, &domain, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: review lookup: %w", err)
	}

	if _, err := tx.Exec(`UPDATE candidates SET status = ?, last_alerted_at = NULL, last_alert_band = NULL WHERE id = ?`, status, id); err != nil {
		return fmt.Errorf("store: review update: %w", err)
	}
	if status == StatusBenign {
		if _, err := tx.Exec(
			`INSERT INTO allowlist (brand_id, domain, created_at) VALUES (?, ?, ?)
			 ON CONFLICT(brand_id, domain) DO NOTHING`,
			brandID, domain, now,
		); err != nil {
			return fmt.Errorf("store: review allowlist: %w", err)
		}
	}
	_ = prev
	return tx.Commit()
}

// ---- evidence ----

func (s *Store) AddEvidence(findingID int64, kind, observedAt, summary, detail string) error {
	// Deduplicate: re-verification passes observe the same DNS/HTTP facts over
	// and over. Only store an observation when it differs from what is already
	// recorded for this finding, so the evidence chain stays readable.
	_, err := s.db.Exec(
		`INSERT INTO evidence (finding_id, kind, observed_at, summary, detail)
		 SELECT ?, ?, ?, ?, ?
		 WHERE NOT EXISTS (
		   SELECT 1 FROM evidence
		   WHERE finding_id = ? AND kind = ? AND summary = ? AND detail = ?
		 )`,
		findingID, kind, observedAt, summary, detail,
		findingID, kind, summary, detail,
	)
	if err != nil {
		return fmt.Errorf("store: add evidence: %w", err)
	}
	return nil
}

// ListEvidence returns a finding's evidence items in chronological order.
func (s *Store) ListEvidence(findingID int64) ([]EvidenceItem, error) {
	rows, err := s.db.Query(
		`SELECT kind, observed_at, COALESCE(summary, ''), COALESCE(detail, '') FROM evidence WHERE finding_id = ? ORDER BY observed_at ASC, id ASC`,
		findingID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list evidence: %w", err)
	}
	defer rows.Close()
	var out []EvidenceItem
	for rows.Next() {
		var e EvidenceItem
		if err := rows.Scan(&e.Kind, &e.ObservedAt, &e.Summary, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- allowlist ----

// IsAllowlisted reports whether domain is allowlisted for brandID.
func (s *Store) IsAllowlisted(brandID int64, domain string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM allowlist WHERE brand_id = ? AND domain = ?`, brandID, domain).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: allowlist lookup: %w", err)
	}
	return true, nil
}

// ListAllowlist returns the full allowlist as brandID -> set of domains, for
// in-memory filtering during a scan.
func (s *Store) ListAllowlist() (map[int64]map[string]bool, error) {
	rows, err := s.db.Query(`SELECT brand_id, domain FROM allowlist`)
	if err != nil {
		return nil, fmt.Errorf("store: list allowlist: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]map[string]bool)
	for rows.Next() {
		var brandID int64
		var domain string
		if err := rows.Scan(&brandID, &domain); err != nil {
			return nil, err
		}
		if out[brandID] == nil {
			out[brandID] = make(map[string]bool)
		}
		out[brandID][domain] = true
	}
	return out, rows.Err()
}

// ---- seen_domains ----

func (s *Store) UpsertSeenDomain(domain, firstSeen, lastSeen string) error {
	_, err := s.db.Exec(
		`INSERT INTO seen_domains (domain, first_seen, last_seen) VALUES (?, ?, ?)
		 ON CONFLICT(domain) DO UPDATE SET last_seen = excluded.last_seen`,
		domain, firstSeen, lastSeen,
	)
	if err != nil {
		return fmt.Errorf("store: upsert seen domain: %w", err)
	}
	return nil
}

// ---- scan_runs ----

func (s *Store) StartScanRun(kind, startedAt string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO scan_runs (kind, started_at, status) VALUES (?, ?, 'running')`,
		kind, startedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: start scan run: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) FinishScanRun(id int64, status, detail, finishedAt string) error {
	_, err := s.db.Exec(
		`UPDATE scan_runs SET status = ?, detail = ?, finished_at = ? WHERE id = ?`,
		status, detail, finishedAt, id,
	)
	if err != nil {
		return fmt.Errorf("store: finish scan run: %w", err)
	}
	return nil
}

// LastScanAt returns the latest finished scan timestamp, or "" if none.
func (s *Store) LastScanAt() (string, error) {
	var ts sql.NullString
	err := s.db.QueryRow(
		`SELECT finished_at FROM scan_runs WHERE finished_at IS NOT NULL ORDER BY finished_at DESC LIMIT 1`,
	).Scan(&ts)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store: last scan at: %w", err)
	}
	return ts.String, nil
}

// LastScanStatus returns the status of the latest finished scan run
// ("ok", "partial", "error", "idle"), or "" if none has finished.
func (s *Store) LastScanStatus() (string, error) {
	var st sql.NullString
	err := s.db.QueryRow(
		`SELECT status FROM scan_runs WHERE finished_at IS NOT NULL ORDER BY finished_at DESC, id DESC LIMIT 1`,
	).Scan(&st)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store: last scan status: %w", err)
	}
	return st.String, nil
}

// ---- stats ----

// BrandStats returns the candidate total and per-status counts for a brand.
func (s *Store) BrandStats(brandID int64) (BrandStats, error) {
	var st BrandStats
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM candidates WHERE brand_id = ? GROUP BY status`, brandID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	st.StatusCounts = make(map[string]int)
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return st, err
		}
		st.StatusCounts[status] = n
		st.Candidates += n
	}
	return st, rows.Err()
}

// CountActiveBrandsAll counts active brands across all users.
func (s *Store) CountActiveBrandsAll() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM brands WHERE is_active = 1`).Scan(&n)
	return n, err
}

// CountCandidatesAll counts all candidates.
func (s *Store) CountCandidatesAll() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM candidates`).Scan(&n)
	return n, err
}

// CountAlertedAll counts candidates that have been alerted at least once.
func (s *Store) CountAlertedAll() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM candidates WHERE last_alerted_at IS NOT NULL`).Scan(&n)
	return n, err
}

// CountCandidates24h counts a user's candidates first seen in the last 24h.
func (s *Store) CountCandidates24h(userID int64, since string) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM candidates c JOIN brands b ON b.id = c.brand_id
		 WHERE b.user_id = ? AND c.first_seen >= ?`,
		userID, since,
	).Scan(&n)
	return n, err
}

// CountConfirmed counts a user's confirmed findings.
func (s *Store) CountConfirmed(userID int64) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM candidates c JOIN brands b ON b.id = c.brand_id
		 WHERE b.user_id = ? AND c.status = 'confirmed'`,
		userID,
	).Scan(&n)
	return n, err
}

// ---- alert state ----

// GetCandidateAlertState returns the last alert timestamp and band ("" when
// never alerted), plus the candidate's current status and score.
func (s *Store) GetCandidateAlertState(id int64) (lastAt, lastBand, status string, score int, err error) {
	err = s.db.QueryRow(
		`SELECT COALESCE(last_alerted_at, ''), COALESCE(last_alert_band, ''), status, score FROM candidates WHERE id = ?`,
		id,
	).Scan(&lastAt, &lastBand, &status, &score)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", 0, ErrNotFound
	}
	if err != nil {
		return "", "", "", 0, fmt.Errorf("store: candidate alert state: %w", err)
	}
	return lastAt, lastBand, status, score, nil
}

// SetCandidateAlertState records that an alert was sent for a candidate.
func (s *Store) SetCandidateAlertState(id int64, at, band string) error {
	_, err := s.db.Exec(
		`UPDATE candidates SET last_alerted_at = ?, last_alert_band = ? WHERE id = ?`,
		at, band, id,
	)
	if err != nil {
		return fmt.Errorf("store: set candidate alert state: %w", err)
	}
	return nil
}

// UpdateCandidateEnriched persists MX/SPF/DMARC, HTML intent/hash, RDAP, and
// state-change digest alongside the base verification columns.
func (s *Store) UpdateCandidateEnriched(id int64, e CandidateEnrichment, sigDigest string) error {
	b2i := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	_, err := s.db.Exec(
		`UPDATE candidates SET
			mx_hosts = ?, has_spf = ?, has_dmarc = ?,
			html_hash = ?, has_login_form = ?, hotlinks_official = ?, is_parked = ?,
			registrar = CASE WHEN ? != '' THEN ? ELSE registrar END,
			domain_age_days = ?, abuse_email = ?, signal_digest = ?
		 WHERE id = ?`,
		encodeStrings(e.MXHosts), b2i(e.HasSPF), b2i(e.HasDMARC),
		e.HTMLHash, b2i(e.HasLoginForm), b2i(e.HotlinksOfficial), b2i(e.IsParked),
		e.Registrar, e.Registrar,
		e.DomainAgeDays, e.AbuseEmail, sigDigest,
		id,
	)
	if err != nil {
		return fmt.Errorf("store: update candidate enriched: %w", err)
	}
	return nil
}

// GetCandidateEnrichment reads extended verification fields for abuse reports
// and visual/agent analysis.
func (s *Store) GetCandidateEnrichment(id int64) (CandidateEnrichment, error) {
	var e CandidateEnrichment
	var mx string
	var spf, dmarc, login, hotlink, parked int
	var age sql.NullInt64
	err := s.db.QueryRow(
		`SELECT COALESCE(mx_hosts, '[]'), has_spf, has_dmarc, COALESCE(html_hash, ''),
			has_login_form, hotlinks_official, is_parked, COALESCE(registrar, ''),
			domain_age_days, COALESCE(abuse_email, ''), COALESCE(visual_hash, ''),
			COALESCE(visual_similarity, 0)
		 FROM candidates WHERE id = ?`,
		id,
	).Scan(
		&mx, &spf, &dmarc, &e.HTMLHash,
		&login, &hotlink, &parked, &e.Registrar,
		&age, &e.AbuseEmail, &e.VisualHash, &e.VisualSimilarity,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, fmt.Errorf("store: get candidate enrichment: %w", err)
	}
	e.MXHosts = decodeStrings(mx)
	e.HasSPF = spf != 0
	e.HasDMARC = dmarc != 0
	e.HasLoginForm = login != 0
	e.HotlinksOfficial = hotlink != 0
	e.IsParked = parked != 0
	if age.Valid {
		e.DomainAgeDays = int(age.Int64)
	} else {
		e.DomainAgeDays = -1
	}
	return e, nil
}

// SetCandidateVisual records the perceptual hash and similarity score.
func (s *Store) SetCandidateVisual(id int64, vhash string, similarity float64) error {
	_, err := s.db.Exec(
		`UPDATE candidates SET visual_hash = ?, visual_similarity = ? WHERE id = ?`,
		vhash, similarity, id,
	)
	return err
}

// ClearExpiredScreenshots clears screenshot_path on candidates whose last_seen
// is older than cutoff and returns those paths for file removal.
func (s *Store) ClearExpiredScreenshots(cutoff string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT id, screenshot_path FROM candidates
		 WHERE screenshot_path IS NOT NULL AND screenshot_path != '' AND last_seen < ?`,
		cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	var paths []string
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		ids = append(ids, id)
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := s.db.Exec(`UPDATE candidates SET screenshot_path = NULL WHERE id = ?`, id); err != nil {
			return paths, err
		}
	}
	return paths, nil
}
