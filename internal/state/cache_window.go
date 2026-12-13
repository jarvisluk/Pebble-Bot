package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const MaxCacheWindowObservationsPerProfile = 1000

type CacheWindowProfile struct {
	ProfileKey      string  `json:"profileKey"`
	Harness         string  `json:"harness"`
	Provider        string  `json:"provider"`
	Model           string  `json:"model"`
	Status          string  `json:"status"`
	LowerBoundSec   int     `json:"lowerBoundSec"`
	UpperBoundSec   int     `json:"upperBoundSec"`
	EstimatedTTLSec int     `json:"estimatedTtlSec"`
	Confidence      float64 `json:"confidence"`
	SampleCount     int     `json:"sampleCount"`
	LastProbedAt    string  `json:"lastProbedAt,omitempty"`
	LastObservedAt  string  `json:"lastObservedAt,omitempty"`
	UpdatedAt       string  `json:"updatedAt,omitempty"`
}

type CacheWindowObservation struct {
	ID               int64  `json:"id"`
	ProfileKey       string `json:"profileKey"`
	BotID            string `json:"botId,omitempty"`
	SessionID        string `json:"sessionId,omitempty"`
	Harness          string `json:"harness"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Source           string `json:"source"`
	IdleSec          int    `json:"idleSec"`
	Hit              bool   `json:"hit"`
	ContextTokens    int    `json:"contextTokens"`
	CacheReadTokens  int    `json:"cacheReadTokens"`
	CacheWriteTokens int    `json:"cacheWriteTokens"`
	CreatedAt        string `json:"createdAt"`
}

const cacheWindowProfileSelectCols = `
  profile_key, harness, provider, model, status,
  lower_bound_sec, upper_bound_sec, estimated_ttl_sec,
  confidence, sample_count, last_probed_at, last_observed_at, updated_at
`

func scanCacheWindowProfile(scanner interface{ Scan(...any) error }) (CacheWindowProfile, error) {
	var p CacheWindowProfile
	err := scanner.Scan(
		&p.ProfileKey,
		&p.Harness,
		&p.Provider,
		&p.Model,
		&p.Status,
		&p.LowerBoundSec,
		&p.UpperBoundSec,
		&p.EstimatedTTLSec,
		&p.Confidence,
		&p.SampleCount,
		&p.LastProbedAt,
		&p.LastObservedAt,
		&p.UpdatedAt,
	)
	return p, err
}

func (s *Store) GetCacheWindowProfile(profileKey string) (CacheWindowProfile, bool, error) {
	profileKey = strings.TrimSpace(profileKey)
	if profileKey == "" {
		return CacheWindowProfile{}, false, nil
	}
	row := s.reader().QueryRow(`
		SELECT `+cacheWindowProfileSelectCols+`
		FROM cache_window_profiles
		WHERE profile_key = ?
		LIMIT 1
	`, profileKey)
	p, err := scanCacheWindowProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CacheWindowProfile{}, false, nil
		}
		return CacheWindowProfile{}, false, err
	}
	return p, true, nil
}

func (s *Store) ListCacheWindowProfiles() ([]CacheWindowProfile, error) {
	rows, err := s.reader().Query(`
		SELECT ` + cacheWindowProfileSelectCols + `
		FROM cache_window_profiles
		ORDER BY updated_at DESC, profile_key ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CacheWindowProfile{}
	for rows.Next() {
		p, err := scanCacheWindowProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertCacheWindowProfile(p CacheWindowProfile) error {
	p.ProfileKey = strings.TrimSpace(p.ProfileKey)
	if p.ProfileKey == "" {
		return errors.New("profileKey is required")
	}
	if strings.TrimSpace(p.Status) == "" {
		p.Status = "unknown"
	}
	if strings.TrimSpace(p.UpdatedAt) == "" {
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`
		INSERT INTO cache_window_profiles(
			profile_key, harness, provider, model, status,
			lower_bound_sec, upper_bound_sec, estimated_ttl_sec,
			confidence, sample_count, last_probed_at, last_observed_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(profile_key) DO UPDATE SET
			harness = excluded.harness,
			provider = excluded.provider,
			model = excluded.model,
			status = excluded.status,
			lower_bound_sec = excluded.lower_bound_sec,
			upper_bound_sec = excluded.upper_bound_sec,
			estimated_ttl_sec = excluded.estimated_ttl_sec,
			confidence = excluded.confidence,
			sample_count = excluded.sample_count,
			last_probed_at = excluded.last_probed_at,
			last_observed_at = excluded.last_observed_at,
			updated_at = excluded.updated_at
	`, p.ProfileKey, p.Harness, p.Provider, p.Model, p.Status,
		p.LowerBoundSec, p.UpperBoundSec, p.EstimatedTTLSec,
		p.Confidence, p.SampleCount, p.LastProbedAt, p.LastObservedAt, p.UpdatedAt)
	return err
}

func (s *Store) DeleteCacheWindowProfile(profileKey string) error {
	profileKey = strings.TrimSpace(profileKey)
	if profileKey == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM cache_window_observations WHERE profile_key = ?`, profileKey); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM cache_window_profiles WHERE profile_key = ?`, profileKey); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AppendCacheWindowObservation(obs CacheWindowObservation) (CacheWindowObservation, error) {
	obs.ProfileKey = strings.TrimSpace(obs.ProfileKey)
	if obs.ProfileKey == "" {
		return obs, errors.New("profileKey is required")
	}
	if strings.TrimSpace(obs.Source) == "" {
		obs.Source = "passive"
	}
	if strings.TrimSpace(obs.CreatedAt) == "" {
		obs.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	hitInt := 0
	if obs.Hit {
		hitInt = 1
	}

	tx, err := s.db.Begin()
	if err != nil {
		return obs, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`
		INSERT INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, obs.ProfileKey, strings.TrimSpace(obs.BotID), strings.TrimSpace(obs.SessionID), obs.Harness, obs.Provider, obs.Model, obs.Source,
		obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.CreatedAt)
	if err != nil {
		return obs, err
	}
	if id, err := res.LastInsertId(); err == nil {
		obs.ID = id
	}

	if _, err := tx.Exec(`
		DELETE FROM cache_window_observations
		WHERE profile_key = ?
		  AND id NOT IN (
			SELECT id FROM cache_window_observations
			WHERE profile_key = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		  )
	`, obs.ProfileKey, obs.ProfileKey, MaxCacheWindowObservationsPerProfile); err != nil {
		return obs, err
	}

	if err := tx.Commit(); err != nil {
		return obs, err
	}
	return obs, nil
}

func (s *Store) ListCacheWindowObservations(profileKey string, limit int) ([]CacheWindowObservation, error) {
	profileKey = strings.TrimSpace(profileKey)
	if profileKey == "" {
		return []CacheWindowObservation{}, nil
	}
	if limit <= 0 || limit > MaxCacheWindowObservationsPerProfile {
		limit = MaxCacheWindowObservationsPerProfile
	}
	rows, err := s.reader().Query(`
		SELECT id, profile_key, bot_id, session_id, harness, provider, model, source,
		       idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, created_at
		FROM cache_window_observations
		WHERE profile_key = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, profileKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CacheWindowObservation{}
	for rows.Next() {
		var obs CacheWindowObservation
		var hitInt int
		if err := rows.Scan(
			&obs.ID,
			&obs.ProfileKey,
			&obs.BotID,
			&obs.SessionID,
			&obs.Harness,
			&obs.Provider,
			&obs.Model,
			&obs.Source,
			&obs.IdleSec,
			&hitInt,
			&obs.ContextTokens,
			&obs.CacheReadTokens,
			&obs.CacheWriteTokens,
			&obs.CreatedAt,
		); err != nil {
			return nil, err
		}
		obs.Hit = hitInt != 0
		out = append(out, obs)
	}
	return out, rows.Err()
}
