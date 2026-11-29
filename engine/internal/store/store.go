package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no CGO
)

// schema is the full DDL. CREATE TABLE IF NOT EXISTS makes migration
// idempotent; new columns in future releases are added here as the schema
// grows. All timestamps are UTC RFC3339 strings.
const schema = `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	email         TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS brands (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name             TEXT NOT NULL,
	keywords         TEXT NOT NULL,
	official_domains TEXT NOT NULL,
	is_active        INTEGER NOT NULL DEFAULT 1,
	created_at       TEXT NOT NULL,
	UNIQUE(user_id, name)
);

CREATE TABLE IF NOT EXISTS channels (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind       TEXT NOT NULL,
	target     TEXT NOT NULL,
	created_at TEXT NOT NULL,
	last_test  TEXT
);

CREATE TABLE IF NOT EXISTS candidates (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	brand_id         INTEGER NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
	domain           TEXT NOT NULL,
	kind             TEXT NOT NULL DEFAULT '',
	status           TEXT NOT NULL DEFAULT 'new',
	score            INTEGER NOT NULL DEFAULT 0,
	score_breakdown  TEXT,
	first_seen       TEXT NOT NULL,
	last_seen        TEXT NOT NULL,
	last_verified_at TEXT,
	dns_resolves     INTEGER NOT NULL DEFAULT 0,
	http_status      INTEGER,
	title            TEXT,
	ip_addresses     TEXT,
	registrar        TEXT,
	tls_issuer       TEXT,
	screenshot_path  TEXT,
	screenshot_task_uuid TEXT,
	last_alerted_at  TEXT,
	last_alert_band  TEXT,
	UNIQUE(brand_id, domain)
);
CREATE INDEX IF NOT EXISTS idx_candidates_brand ON candidates(brand_id);
CREATE INDEX IF NOT EXISTS idx_candidates_status ON candidates(status);
CREATE INDEX IF NOT EXISTS idx_candidates_first_seen ON candidates(first_seen);

CREATE TABLE IF NOT EXISTS evidence (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	finding_id  INTEGER NOT NULL REFERENCES candidates(id) ON DELETE CASCADE,
	kind        TEXT NOT NULL,
	observed_at TEXT NOT NULL,
	summary     TEXT,
	detail      TEXT
);
CREATE INDEX IF NOT EXISTS idx_evidence_finding ON evidence(finding_id);

CREATE TABLE IF NOT EXISTS allowlist (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	brand_id   INTEGER NOT NULL REFERENCES brands(id) ON DELETE CASCADE,
	domain     TEXT NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE(brand_id, domain)
);

CREATE TABLE IF NOT EXISTS seen_domains (
	domain     TEXT PRIMARY KEY,
	first_seen TEXT NOT NULL,
	last_seen  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS scan_runs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	kind        TEXT NOT NULL,
	started_at  TEXT NOT NULL,
	finished_at TEXT,
	status      TEXT NOT NULL DEFAULT 'running',
	detail      TEXT
);
`

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the SQLite database at path, applies the
// schema, and configures WAL mode. The modernc.org/sqlite driver is pure Go,
// so this works with CGO_ENABLED=0.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("store: create db dir: %w", err)
		}
	}

	dsn := fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)",
		path,
	)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// A single connection serializes writes and avoids SQLITE_BUSY under the
	// low concurrency Horus actually sees. WAL keeps reads non-blocking.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	s := &Store{db: db}
	if err := s.Migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Migrate applies the schema (idempotent).
func (s *Store) Migrate() error {
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	// Incremental column additions for databases created by older releases.
	// SQLite has no ADD COLUMN IF NOT EXISTS; a duplicate-column error is the
	// expected no-op and is ignored.
	for _, stmt := range []string{
		`ALTER TABLE candidates ADD COLUMN screenshot_task_uuid TEXT`,
		`ALTER TABLE users ADD COLUMN plan TEXT NOT NULL DEFAULT 'free'`,
		`ALTER TABLE brands ADD COLUMN exclusions TEXT`,
		`ALTER TABLE brands ADD COLUMN baseline_screenshot_path TEXT`,
		`ALTER TABLE brands ADD COLUMN baseline_captured_at TEXT`,
		`ALTER TABLE candidates ADD COLUMN mx_hosts TEXT`,
		`ALTER TABLE candidates ADD COLUMN has_spf INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE candidates ADD COLUMN has_dmarc INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE candidates ADD COLUMN html_hash TEXT`,
		`ALTER TABLE candidates ADD COLUMN has_login_form INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE candidates ADD COLUMN hotlinks_official INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE candidates ADD COLUMN is_parked INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE candidates ADD COLUMN domain_age_days INTEGER`,
		`ALTER TABLE candidates ADD COLUMN abuse_email TEXT`,
		`ALTER TABLE candidates ADD COLUMN visual_hash TEXT`,
		`ALTER TABLE candidates ADD COLUMN visual_similarity REAL`,
		`ALTER TABLE candidates ADD COLUMN signal_digest TEXT`,
	} {
		if _, err := s.db.Exec(stmt); err != nil && !isDuplicateColumn(err) {
			return fmt.Errorf("store: migrate: %w", err)
		}
	}
	return nil
}

func isDuplicateColumn(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "duplicate column")
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}
