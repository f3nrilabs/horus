package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ---- users ----

func (s *Store) CreateUser(email, passwordHash, createdAt string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO users (email, password_hash, created_at) VALUES (?, ?, ?)`,
		email, passwordHash, createdAt,
	)
	if err != nil {
		if IsUniqueConstraint(err) {
			return 0, fmt.Errorf("%w: %v", ErrEmailTaken, err)
		}
		return 0, fmt.Errorf("store: create user: %w", err)
	}
	return res.LastInsertId()
}

// GetUserByEmail returns the user and their password hash.
func (s *Store) GetUserByEmail(email string) (*User, string, error) {
	var u User
	var hash string
	err := s.db.QueryRow(
		`SELECT id, email, COALESCE(NULLIF(plan, ''), 'free'), created_at, password_hash FROM users WHERE email = ?`,
		email,
	).Scan(&u.ID, &u.Email, &u.Plan, &u.CreatedAt, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("store: get user by email: %w", err)
	}
	return &u, hash, nil
}

// GetUserByID returns a user by id.
func (s *Store) GetUserByID(id int64) (*User, error) {
	var u User
	err := s.db.QueryRow(
		`SELECT id, email, COALESCE(NULLIF(plan, ''), 'free'), created_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Email, &u.Plan, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get user: %w", err)
	}
	return &u, nil
}

// SetUserPlan sets the subscription/capability plan ("free" or "pro").
func (s *Store) SetUserPlan(userID int64, plan string) error {
	_, err := s.db.Exec(`UPDATE users SET plan = ? WHERE id = ?`, plan, userID)
	return err
}

// ---- brands ----

func (s *Store) CreateBrand(userID int64, name, keywords, officialDomains, createdAt string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO brands (user_id, name, keywords, official_domains, is_active, created_at)
		 VALUES (?, ?, ?, ?, 1, ?)`,
		userID, name, keywords, officialDomains, createdAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: create brand: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) CountBrands(userID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM brands WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ListBrands returns a user's brands (active and inactive).
func (s *Store) ListBrands(userID int64) ([]Brand, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, name, keywords, official_domains, COALESCE(exclusions, ''), COALESCE(baseline_screenshot_path, ''), COALESCE(baseline_captured_at, ''), is_active, created_at
		 FROM brands WHERE user_id = ? ORDER BY id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list brands: %w", err)
	}
	defer rows.Close()
	return scanBrands(rows)
}

// ListAllActiveBrands returns every active brand across all users (for the
// background scan pipeline).
func (s *Store) ListAllActiveBrands() ([]Brand, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, name, keywords, official_domains, COALESCE(exclusions, ''), COALESCE(baseline_screenshot_path, ''), COALESCE(baseline_captured_at, ''), is_active, created_at
		 FROM brands WHERE is_active = 1 ORDER BY id`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list active brands: %w", err)
	}
	defer rows.Close()
	return scanBrands(rows)
}

func scanBrands(rows *sql.Rows) ([]Brand, error) {
	var out []Brand
	for rows.Next() {
		var b Brand
		var kw, dom, excl string
		var active int
		if err := rows.Scan(&b.ID, &b.UserID, &b.Name, &kw, &dom, &excl, &b.BaselineScreenshotPath, &b.BaselineCapturedAt, &active, &b.CreatedAt); err != nil {
			return nil, err
		}
		b.Keywords = decodeStrings(kw)
		b.OfficialDomains = decodeStrings(dom)
		b.Exclusions = decodeStrings(excl)
		b.IsActive = active != 0
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetBrand(id int64) (*Brand, error) {
	var b Brand
	var kw, dom, excl string
	var active int
	err := s.db.QueryRow(
		`SELECT id, user_id, name, keywords, official_domains, COALESCE(exclusions, ''), COALESCE(baseline_screenshot_path, ''), COALESCE(baseline_captured_at, ''), is_active, created_at
		 FROM brands WHERE id = ?`,
		id,
	).Scan(&b.ID, &b.UserID, &b.Name, &kw, &dom, &excl, &b.BaselineScreenshotPath, &b.BaselineCapturedAt, &active, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get brand: %w", err)
	}
	b.Keywords = decodeStrings(kw)
	b.OfficialDomains = decodeStrings(dom)
	b.Exclusions = decodeStrings(excl)
	b.IsActive = active != 0
	return &b, nil
}

func (s *Store) UpdateBrandExclusions(id int64, exclusions []string) error {
	_, err := s.db.Exec(`UPDATE brands SET exclusions = ? WHERE id = ?`, encodeStrings(exclusions), id)
	return err
}

func (s *Store) UpdateBrandBaseline(id int64, path, capturedAt string) error {
	_, err := s.db.Exec(`UPDATE brands SET baseline_screenshot_path = ?, baseline_captured_at = ? WHERE id = ?`, path, capturedAt, id)
	return err
}

func (s *Store) UpdateBrand(id int64, name *string, keywords, officialDomains *[]string, isActive *bool) error {
	if name != nil {
		if _, err := s.db.Exec(`UPDATE brands SET name = ? WHERE id = ?`, *name, id); err != nil {
			return fmt.Errorf("store: update brand name: %w", err)
		}
	}
	if keywords != nil {
		if _, err := s.db.Exec(`UPDATE brands SET keywords = ? WHERE id = ?`, encodeStrings(*keywords), id); err != nil {
			return fmt.Errorf("store: update brand keywords: %w", err)
		}
	}
	if officialDomains != nil {
		if _, err := s.db.Exec(`UPDATE brands SET official_domains = ? WHERE id = ?`, encodeStrings(*officialDomains), id); err != nil {
			return fmt.Errorf("store: update brand domains: %w", err)
		}
	}
	if isActive != nil {
		v := 0
		if *isActive {
			v = 1
		}
		if _, err := s.db.Exec(`UPDATE brands SET is_active = ? WHERE id = ?`, v, id); err != nil {
			return fmt.Errorf("store: update brand active: %w", err)
		}
	}
	return nil
}

func (s *Store) DeleteBrand(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM brands WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete brand: %w", err)
	}
	return nil
}

// ---- channels ----

func (s *Store) CreateChannel(userID int64, kind, target, createdAt string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO channels (user_id, kind, target, created_at) VALUES (?, ?, ?, ?)`,
		userID, kind, target, createdAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: create channel: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) ListChannels(userID int64) ([]Channel, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, kind, target, created_at, COALESCE(last_test, '') FROM channels WHERE user_id = ? ORDER BY id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list channels: %w", err)
	}
	defer rows.Close()
	return scanChannels(rows)
}

// ListAllChannels returns every channel across all users (for the background
// alert pass).
func (s *Store) ListAllChannels() ([]Channel, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, kind, target, created_at, COALESCE(last_test, '') FROM channels ORDER BY id`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list all channels: %w", err)
	}
	defer rows.Close()
	return scanChannels(rows)
}

func scanChannels(rows *sql.Rows) ([]Channel, error) {
	var out []Channel
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.UserID, &c.Kind, &c.Target, &c.CreatedAt, &c.LastTest); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(id int64) (*Channel, error) {
	var c Channel
	err := s.db.QueryRow(
		`SELECT id, user_id, kind, target, created_at, COALESCE(last_test, '') FROM channels WHERE id = ?`,
		id,
	).Scan(&c.ID, &c.UserID, &c.Kind, &c.Target, &c.CreatedAt, &c.LastTest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get channel: %w", err)
	}
	return &c, nil
}

func (s *Store) DeleteChannel(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM channels WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete channel: %w", err)
	}
	return nil
}

func (s *Store) SetChannelLastTest(id int64, ts string) error {
	if _, err := s.db.Exec(`UPDATE channels SET last_test = ? WHERE id = ?`, ts, id); err != nil {
		return fmt.Errorf("store: set channel last test: %w", err)
	}
	return nil
}
