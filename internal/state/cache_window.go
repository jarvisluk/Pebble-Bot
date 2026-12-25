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
	RotateDecision   string `json:"rotateDecision,omitempty"`
	CreatedAt        string `json:"createdAt"`
}

const cacheWindowProfileSelectCols = `
  profile_key, harness, provider, model, status,
  lower_bound_sec, upper_bound_sec, estimated_ttl_sec,
  confidence, sample_count, last_probed_at, last_observed_at, updated_at
`

func scanCacheWindowProfile(scanner rowScanner) (CacheWindowProfile, error) {
	var p CacheWindowProfile
	err := scanner.Scan(&p.ProfileKey, &p.Harness, &p.Provider, &p.Model, &p.Status, &p.LowerBoundSec, &p.UpperBoundSec, &p.EstimatedTTLSec, &p.Confidence, &p.SampleCount, &p.LastProbedAt, &p.LastObservedAt, &p.UpdatedAt)
	return p, err
}
func (s *Store) loadCacheWindowProfilesSnapshot() (cacheWindowProfilesSnapshot, error) {
	if cached, ver, hit := s.cacheWindowProfilesCache.get(struct{}{}); hit {
		return cached, nil
	} else {
		rows, err := s.reader().Query(`
			SELECT ` + cacheWindowProfileSelectCols + `
			FROM cache_window_profiles
			ORDER BY updated_at DESC, profile_key ASC
		`)
		if err != nil {
			return cacheWindowProfilesSnapshot{}, err
		}
		list, err := scanAllRows(rows, scanCacheWindowProfile, 8)
		if err != nil {
			return cacheWindowProfilesSnapshot{}, err
		}
		byKey := make(map[string]CacheWindowProfile, len(list))
		for _, p := range list {
			byKey[p.ProfileKey] = p
		}
		snap := cacheWindowProfilesSnapshot{list: list, byKey: byKey}
		s.cacheWindowProfilesCache.put(struct{}{}, ver, snap, 1)
		return snap, nil
	}
}
func (s *Store) GetCacheWindowProfile(profileKey string) (CacheWindowProfile, bool, error) {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		return CacheWindowProfile{}, false, nil
	}
	snap, err := s.loadCacheWindowProfilesSnapshot()
	if err != nil {
		return CacheWindowProfile{}, false, err
	}
	p, ok := snap.byKey[profileKey]
	return p, ok, nil
}
func (s *Store) ListCacheWindowProfiles() ([]CacheWindowProfile, error) {
	snap, err := s.loadCacheWindowProfilesSnapshot()
	if err != nil {
		return nil, err
	}
	if len(snap.list) == 0 {
		return []CacheWindowProfile{}, nil
	}
	out := make([]CacheWindowProfile, len(snap.list))
	copy(out, snap.list)
	return out, nil
}

const cacheWindowProfileUpsertSQL = `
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
`

func (s *Store) UpsertCacheWindowProfile(p CacheWindowProfile) error {
	if p.ProfileKey = strings.TrimSpace(p.ProfileKey); p.ProfileKey == "" {
		return errors.New("profileKey is required")
	}
	zzIf(strings.TrimSpace(p.Status) == "", func() { p.Status = "unknown" })
	zzIf(strings.TrimSpace(p.UpdatedAt) == "", func() { p.UpdatedAt = time.Now().UTC().Format(time.RFC3339) })
	var err error
	if s.stmtUpsertCacheWindowProfile != nil {
		_, err = s.stmtUpsertCacheWindowProfile.Exec(
			p.ProfileKey, p.Harness, p.Provider, p.Model, p.Status, p.LowerBoundSec, p.UpperBoundSec, p.EstimatedTTLSec, p.Confidence, p.SampleCount, p.LastProbedAt, p.LastObservedAt, p.UpdatedAt,
		)
	} else {
		_, err = s.db.Exec(
			cacheWindowProfileUpsertSQL,
			p.ProfileKey, p.Harness, p.Provider, p.Model, p.Status, p.LowerBoundSec, p.UpperBoundSec, p.EstimatedTTLSec, p.Confidence, p.SampleCount, p.LastProbedAt, p.LastObservedAt, p.UpdatedAt,
		)
	}
	if err == nil {
		s.cacheWindowProfilesCache.bump()
	}
	return err
}
func (s *Store) DeleteCacheWindowProfile(profileKey string) error {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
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
	if err := tx.Commit(); err != nil {
		return err
	}
	s.cacheWindowProfilesCache.bump()
	s.cacheWindowObsMu.Lock()
	delete(s.cacheWindowObsCounts, profileKey)
	s.cacheWindowObsMu.Unlock()
	return nil
}
func (s *Store) AppendCacheWindowObservation(obs CacheWindowObservation) (CacheWindowObservation, error) {
	if obs.ProfileKey = strings.TrimSpace(obs.ProfileKey); obs.ProfileKey == "" {
		return obs, errors.New("profileKey is required")
	}
	zzIf(strings.TrimSpace(obs.Source) == "", func() { obs.Source = "passive" })
	zzIf(strings.TrimSpace(obs.CreatedAt) == "", func() { obs.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano) })
	hitInt := zzPick(obs.Hit, 1, 0)
	botID, sessionID := strings.TrimSpace(obs.BotID), strings.TrimSpace(obs.SessionID)
	obs.RotateDecision = strings.TrimSpace(obs.RotateDecision)

	s.cacheWindowObsMu.Lock()
	curCount, known := s.cacheWindowObsCounts[obs.ProfileKey]
	if known {
		nextCount := curCount + 1
		s.cacheWindowObsCounts[obs.ProfileKey] = nextCount
		s.cacheWindowObsMu.Unlock()
		return s.appendCacheWindowObservationWithCount(obs, botID, sessionID, hitInt, nextCount)
	}
	s.cacheWindowObsMu.Unlock()
	if err := s.reader().QueryRow(`SELECT COUNT(1) FROM cache_window_observations WHERE profile_key = ?`, obs.ProfileKey).Scan(&curCount); err != nil {
		curCount = MaxCacheWindowObservationsPerProfile
	}
	s.cacheWindowObsMu.Lock()
	if s.cacheWindowObsCounts == nil {
		s.cacheWindowObsCounts = make(map[string]int, 16)
	}
	if existing, ok := s.cacheWindowObsCounts[obs.ProfileKey]; ok {
		curCount = existing
	}
	nextCount := curCount + 1
	s.cacheWindowObsCounts[obs.ProfileKey] = nextCount
	s.cacheWindowObsMu.Unlock()
	return s.appendCacheWindowObservationWithCount(obs, botID, sessionID, hitInt, nextCount)
}

func (s *Store) appendCacheWindowObservationWithCount(obs CacheWindowObservation, botID, sessionID string, hitInt, nextCount int) (CacheWindowObservation, error) {

	if nextCount <= MaxCacheWindowObservationsPerProfile {
		var (
			res sql.Result
			err error
		)
		if st := s.getLazyStmt(lazyStmtInsertCacheWindowObs); st != nil {
			res, err = st.Exec(obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.CreatedAt)
		} else {
			res, err = s.db.Exec(
				`
				INSERT INTO cache_window_observations(
					profile_key, bot_id, session_id, harness, provider, model, source,
					idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, created_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`,
				obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.CreatedAt,
			)
		}
		if err != nil {
			return obs, err
		}
		if id, idErr := res.LastInsertId(); idErr == nil {
			obs.ID = id
		}
		return obs, nil
	}

	_ = s.getLazyStmt(lazyStmtInsertCacheWindowObs)
	tx, err := s.db.Begin()
	if err != nil {
		return obs, err
	}
	defer func() { _ = tx.Rollback() }()
	var res sql.Result
	if st := s.getCachedLazyStmt(lazyStmtInsertCacheWindowObs); st != nil {
		ins := tx.Stmt(st)
		res, err = ins.Exec(obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.CreatedAt)
		_ = ins.Close()
	} else {
		res, err = tx.Exec(
			`
			INSERT INTO cache_window_observations(
				profile_key, bot_id, session_id, harness, provider, model, source,
				idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.CreatedAt,
		)
	}
	if err != nil {
		return obs, err
	}
	if id, idErr := res.LastInsertId(); idErr == nil {
		obs.ID = id
	}
	var cutCreatedAt string
	var cutID int64
	err = tx.QueryRow(
		`
		SELECT created_at, id
		FROM cache_window_observations
		WHERE profile_key = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1 OFFSET ?
	`,
		obs.ProfileKey, MaxCacheWindowObservationsPerProfile,
	).Scan(&cutCreatedAt, &cutID)
	if err == nil {
		if _, delErr := tx.Exec(
			`
			DELETE FROM cache_window_observations
			WHERE profile_key = ?
			  AND (created_at < ? OR (created_at = ? AND id <= ?))
		`,
			obs.ProfileKey, cutCreatedAt, cutCreatedAt, cutID,
		); delErr != nil {
			return obs, delErr
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return obs, err
	}
	if err := tx.Commit(); err != nil {
		return obs, err
	}
	s.cacheWindowObsMu.Lock()
	if s.cacheWindowObsCounts != nil {
		s.cacheWindowObsCounts[obs.ProfileKey] = MaxCacheWindowObservationsPerProfile
	}
	s.cacheWindowObsMu.Unlock()
	return obs, nil
}
func (s *Store) ListCacheWindowObservations(profileKey string, limit int) ([]CacheWindowObservation, error) {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		return []CacheWindowObservation{}, nil
	}
	zzIf(limit <= 0 || limit > MaxCacheWindowObservationsPerProfile, func() { limit = MaxCacheWindowObservationsPerProfile })
	rows, err := s.reader().Query(
		`
		SELECT id, profile_key, bot_id, session_id, harness, provider, model, source,
		       idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, created_at
		FROM cache_window_observations
		WHERE profile_key = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`,
		profileKey, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CacheWindowObservation{}
	for rows.Next() {
		var obs CacheWindowObservation
		var hitInt int
		if err := rows.Scan(&obs.ID, &obs.ProfileKey, &obs.BotID, &obs.SessionID, &obs.Harness, &obs.Provider, &obs.Model, &obs.Source, &obs.IdleSec, &hitInt, &obs.ContextTokens, &obs.CacheReadTokens, &obs.CacheWriteTokens, &obs.RotateDecision, &obs.CreatedAt); err != nil {
			return nil, err
		}
		obs.Hit = hitInt != 0
		out = append(out, obs)
	}
	return out, rows.Err()
}
