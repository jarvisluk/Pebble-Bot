package state

import (
	"bot-hub/internal/cachewindow"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const MaxCacheWindowObservationsPerProfile = 1000

const metaKeyMigrationBackfillCacheObsFromTelemetry = "migration_backfill_cache_obs_from_telemetry_v1"

// FormatTurnCacheObsSourceKey formats the deterministic deduplication key for
// a passive cache window observation derived from (sessionID, turn).
func FormatTurnCacheObsSourceKey(sessionID string, turn int) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || turn <= 0 {
		return ""
	}
	return "turn:" + sid + ":" + strconv.Itoa(turn)
}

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
	SourceKey        string `json:"sourceKey,omitempty"`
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
		lowerByKey := make(map[string]int, len(list)*2)
		profileTTLByKey := make(map[string]int, len(list)*2)
		for _, p := range list {
			byKey[p.ProfileKey] = p
			pk := strings.TrimSpace(p.ProfileKey)
			canonKey := cachewindow.NormalizeTarget(p.Harness, p.Provider, p.Model, "").Key()
			if p.LowerBoundSec > 0 {
				if pk != "" && p.LowerBoundSec > lowerByKey[pk] {
					lowerByKey[pk] = p.LowerBoundSec
				}
				if p.LowerBoundSec > lowerByKey[canonKey] {
					lowerByKey[canonKey] = p.LowerBoundSec
				}
			}
			if p.EstimatedTTLSec > 0 {
				if pk != "" && p.EstimatedTTLSec > profileTTLByKey[pk] {
					profileTTLByKey[pk] = p.EstimatedTTLSec
				}
				if p.EstimatedTTLSec > profileTTLByKey[canonKey] {
					profileTTLByKey[canonKey] = p.EstimatedTTLSec
				}
			}
		}
		snap := cacheWindowProfilesSnapshot{
			list:            list,
			byKey:           byKey,
			lowerByKey:      lowerByKey,
			profileTTLByKey: profileTTLByKey,
		}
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
	if st := s.getLazyStmt(lazyStmtUpsertCacheWindowProfile); st != nil {
		_, err = st.Exec(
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
	obs.SourceKey = strings.TrimSpace(obs.SourceKey)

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

func (s *Store) rollbackCacheWindowObsCount(profileKey string) {
	s.cacheWindowObsMu.Lock()
	if s.cacheWindowObsCounts != nil && s.cacheWindowObsCounts[profileKey] > 0 {
		s.cacheWindowObsCounts[profileKey]--
	}
	s.cacheWindowObsMu.Unlock()
}

const (
	insertCacheWindowObsSQL = `
		INSERT INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	insertCacheWindowObsIgnoreSQL = `
		INSERT OR IGNORE INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
)

func (s *Store) appendCacheWindowObservationWithCount(obs CacheWindowObservation, botID, sessionID string, hitInt, nextCount int) (CacheWindowObservation, error) {
	slot := lazyStmtInsertCacheWindowObs
	rawSQL := insertCacheWindowObsSQL
	if obs.SourceKey != "" {
		slot = lazyStmtInsertCacheWindowObsIgnore
		rawSQL = insertCacheWindowObsIgnoreSQL
	}

	if nextCount <= MaxCacheWindowObservationsPerProfile {
		var (
			res sql.Result
			err error
		)
		if st := s.getLazyStmt(slot); st != nil {
			res, err = st.Exec(obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.SourceKey, obs.CreatedAt)
		} else {
			res, err = s.db.Exec(
				rawSQL,
				obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.SourceKey, obs.CreatedAt,
			)
		}
		if err != nil {
			s.rollbackCacheWindowObsCount(obs.ProfileKey)
			return obs, err
		}
		if obs.SourceKey != "" {
			if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
				s.rollbackCacheWindowObsCount(obs.ProfileKey)
				return obs, nil
			}
		}
		if id, idErr := res.LastInsertId(); idErr == nil {
			obs.ID = id
		}
		return obs, nil
	}

	_ = s.getLazyStmt(slot)
	tx, err := s.db.Begin()
	if err != nil {
		s.rollbackCacheWindowObsCount(obs.ProfileKey)
		return obs, err
	}
	defer func() { _ = tx.Rollback() }()
	var res sql.Result
	if st := s.getCachedLazyStmt(slot); st != nil {
		ins := tx.Stmt(st)
		res, err = ins.Exec(obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.SourceKey, obs.CreatedAt)
		_ = ins.Close()
	} else {
		res, err = tx.Exec(
			rawSQL,
			obs.ProfileKey, botID, sessionID, obs.Harness, obs.Provider, obs.Model, obs.Source, obs.IdleSec, hitInt, obs.ContextTokens, obs.CacheReadTokens, obs.CacheWriteTokens, obs.RotateDecision, obs.SourceKey, obs.CreatedAt,
		)
	}
	if err != nil {
		s.rollbackCacheWindowObsCount(obs.ProfileKey)
		return obs, err
	}
	if obs.SourceKey != "" {
		if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
			s.rollbackCacheWindowObsCount(obs.ProfileKey)
			return obs, nil
		}
	}
	if id, idErr := res.LastInsertId(); idErr == nil {
		obs.ID = id
	}
	if err := trimCacheWindowObservationsTx(tx, obs.ProfileKey); err != nil {
		s.rollbackCacheWindowObsCount(obs.ProfileKey)
		return obs, err
	}
	if err := tx.Commit(); err != nil {
		s.rollbackCacheWindowObsCount(obs.ProfileKey)
		return obs, err
	}
	s.cacheWindowObsMu.Lock()
	if s.cacheWindowObsCounts != nil {
		s.cacheWindowObsCounts[obs.ProfileKey] = MaxCacheWindowObservationsPerProfile
	}
	s.cacheWindowObsMu.Unlock()
	return obs, nil
}

func trimCacheWindowObservationsTx(tx *sql.Tx, profileKey string) error {
	var cutCreatedAt string
	var cutID int64
	err := tx.QueryRow(
		`
		SELECT created_at, id
		FROM cache_window_observations
		WHERE profile_key = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1 OFFSET ?
	`,
		profileKey, MaxCacheWindowObservationsPerProfile,
	).Scan(&cutCreatedAt, &cutID)
	if err == nil {
		if _, delErr := tx.Exec(
			`
			DELETE FROM cache_window_observations
			WHERE profile_key = ?
			  AND (created_at, id) <= (?, ?)
		`,
			profileKey, cutCreatedAt, cutID,
		); delErr != nil {
			return delErr
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Store) ListCacheWindowObservations(profileKey string, limit int) ([]CacheWindowObservation, error) {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		return []CacheWindowObservation{}, nil
	}
	zzIf(limit <= 0 || limit > MaxCacheWindowObservationsPerProfile, func() { limit = MaxCacheWindowObservationsPerProfile })
	rows, err := s.reader().Query(
		`
		SELECT id, profile_key, bot_id, session_id, harness, provider, model, source,
		       idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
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
		if err := rows.Scan(&obs.ID, &obs.ProfileKey, &obs.BotID, &obs.SessionID, &obs.Harness, &obs.Provider, &obs.Model, &obs.Source, &obs.IdleSec, &hitInt, &obs.ContextTokens, &obs.CacheReadTokens, &obs.CacheWriteTokens, &obs.RotateDecision, &obs.SourceKey, &obs.CreatedAt); err != nil {
			return nil, err
		}
		obs.Hit = hitInt != 0
		out = append(out, obs)
	}
	return out, rows.Err()
}

// ListCacheWindowObservationTargets returns distinct (profile_key, harness, provider, model)
// tuples currently present in cache_window_observations so startup recomputation can
// materialize profiles that exist only as observations.
func (s *Store) ListCacheWindowObservationTargets() ([]CacheWindowProfile, error) {
	if s == nil || s.reader() == nil {
		return []CacheWindowProfile{}, nil
	}
	rows, err := s.reader().Query(`
		SELECT profile_key, harness, provider, model
		FROM cache_window_observations
		GROUP BY profile_key
		ORDER BY profile_key ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CacheWindowProfile{}
	for rows.Next() {
		var p CacheWindowProfile
		if err := rows.Scan(&p.ProfileKey, &p.Harness, &p.Provider, &p.Model); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func parseCacheWindowTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, ok := parseFixedUTC(s); ok {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func stateCacheWindowObsToEstimator(row CacheWindowObservation) cachewindow.Observation {
	obs := cachewindow.Observation{
		Source:           row.Source,
		SessionID:        row.SessionID,
		IdleSec:          row.IdleSec,
		Hit:              row.Hit,
		ContextTokens:    row.ContextTokens,
		CacheReadTokens:  row.CacheReadTokens,
		CacheWriteTokens: row.CacheWriteTokens,
	}
	if t, ok := parseCacheWindowTimestamp(row.CreatedAt); ok {
		obs.ObservedAt = t
	}
	return obs
}

func cacheWindowProfileFromEstimator(p cachewindow.Profile, now time.Time) CacheWindowProfile {
	sp := CacheWindowProfile{
		ProfileKey:      p.Key,
		Harness:         p.Harness,
		Provider:        p.Provider,
		Model:           p.Model,
		Status:          p.Status,
		LowerBoundSec:   p.LowerBoundSec,
		UpperBoundSec:   p.UpperBoundSec,
		EstimatedTTLSec: p.EstimatedTTLSec,
		Confidence:      p.Confidence,
		SampleCount:     p.SampleCount,
		UpdatedAt:       now.UTC().Format(time.RFC3339),
	}
	if !p.LastProbedAt.IsZero() {
		sp.LastProbedAt = p.LastProbedAt.UTC().Format(time.RFC3339)
	}
	if !p.LastObservedAt.IsZero() {
		sp.LastObservedAt = p.LastObservedAt.UTC().Format(time.RFC3339)
	}
	return sp
}

func buildRecomputedCacheWindowProfile(profileKey string, target cachewindow.Target, rows []CacheWindowObservation, existing CacheWindowProfile, hasExisting, markProbed bool, now time.Time) CacheWindowProfile {
	obs := make([]cachewindow.Observation, 0, len(rows))
	for _, row := range rows {
		obs = append(obs, stateCacheWindowObsToEstimator(row))
	}
	prof := cachewindow.RecomputeProfileForTarget(target, obs, now)
	if profileKey != "" {
		prof.Key = profileKey
	}
	if markProbed && prof.Status != cachewindow.StatusUnsupported && prof.LowerBoundSec > 0 {
		prof.Status = cachewindow.StatusProbed
		if prof.LastProbedAt.IsZero() {
			prof.LastProbedAt = now
		}
	} else if hasExisting && existing.Status == cachewindow.StatusProbed && prof.Status != cachewindow.StatusUnsupported && prof.LowerBoundSec > 0 {
		prof.Status = cachewindow.StatusProbed
		if prof.LastProbedAt.IsZero() && strings.TrimSpace(existing.LastProbedAt) != "" {
			if ts, ok := parseCacheWindowTimestamp(existing.LastProbedAt); ok {
				prof.LastProbedAt = ts
			}
		}
	}
	return cacheWindowProfileFromEstimator(prof, now)
}

func cacheWindowProfileUnchanged(next, prev CacheWindowProfile) bool {
	return next.Status == prev.Status &&
		next.LowerBoundSec == prev.LowerBoundSec &&
		next.UpperBoundSec == prev.UpperBoundSec &&
		next.EstimatedTTLSec == prev.EstimatedTTLSec &&
		next.SampleCount == prev.SampleCount &&
		math.Abs(next.Confidence-prev.Confidence) < 1e-6
}

// RecomputeAndUpsertCacheWindowProfile recomputes and upserts the profile for
// target from stored observations, preserving existing StatusProbed/LastProbedAt
// semantics. Shared by Hub turn/startup paths and cross-node ImportSyncDelta.
func (s *Store) RecomputeAndUpsertCacheWindowProfile(target cachewindow.Target, markProbed, skipIfUnchanged bool, now time.Time) (bool, error) {
	return s.RecomputeAndUpsertCacheWindowProfileForKey(target.Key(), target, markProbed, skipIfUnchanged, now)
}

// RecomputeAndUpsertCacheWindowProfileForKey is like RecomputeAndUpsertCacheWindowProfile
// but allows preserving an explicit stored profileKey.
func (s *Store) RecomputeAndUpsertCacheWindowProfileForKey(profileKey string, target cachewindow.Target, markProbed, skipIfUnchanged bool, now time.Time) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		profileKey = strings.TrimSpace(target.Key())
	}
	if profileKey == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	rows, err := s.ListCacheWindowObservations(profileKey, 0)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	existing, hasExisting, _ := s.GetCacheWindowProfile(profileKey)
	next := buildRecomputedCacheWindowProfile(profileKey, target, rows, existing, hasExisting, markProbed, now)
	if skipIfUnchanged && hasExisting && cacheWindowProfileUnchanged(next, existing) {
		return false, nil
	}
	if err := s.UpsertCacheWindowProfile(next); err != nil {
		return false, err
	}
	return true, nil
}

// importCacheWindowObsFromTelemetryTx projects qualifying passive observations
// from synced turn_telemetry rows into cache_window_observations idempotently
// using source_key inside an active ImportSyncDelta transaction.
func (s *Store) importCacheWindowObsFromTelemetryTx(tx *sql.Tx, rows []TurnTelemetryRow) (affectedTargets []cachewindow.Target, trimmedKeys []string, insertedByProfile map[string]int, err error) {
	if len(rows) == 0 {
		return nil, nil, nil, nil
	}
	type obsCandidate struct {
		target     cachewindow.Target
		profileKey string
		botID      string
		sessionID  string
		idleSec    int
		hitInt     int
		ctxTokens  int
		cacheRead  int
		cacheWrite int
		rotateDec  string
		sourceKey  string
		createdAt  string
	}
	var cands []obsCandidate
	for _, r := range rows {
		if r.Turn <= 0 || r.PassiveHit < 0 || r.IdleSec < 0 {
			continue
		}
		harnessName := strings.TrimSpace(r.Harness)
		if harnessName == "" {
			continue
		}
		sid := strings.TrimSpace(r.SessionID)
		sourceKey := FormatTurnCacheObsSourceKey(sid, r.Turn)
		if sourceKey == "" {
			continue
		}
		target := cachewindow.NormalizeTarget(harnessName, r.Provider, r.Model, "")
		profileKey := strings.TrimSpace(target.Key())
		if profileKey == "" {
			continue
		}
		ctxTokens := r.FirstStepContextTokens
		if ctxTokens <= 0 {
			ctxTokens = r.ContextTokens
		}
		createdAt := NormalizeTimestampUTC(r.CreatedAt)
		if createdAt == "" {
			createdAt = formatFixedUTC(time.Now())
		}
		cands = append(cands, obsCandidate{
			target:     target,
			profileKey: profileKey,
			botID:      strings.TrimSpace(r.BotID),
			sessionID:  sid,
			idleSec:    r.IdleSec,
			hitInt:     zzPick(r.PassiveHit != 0, 1, 0),
			ctxTokens:  ctxTokens,
			cacheRead:  int(r.CacheReadTokens),
			cacheWrite: int(r.CacheWriteTokens),
			rotateDec:  strings.TrimSpace(r.RotateDecision),
			sourceKey:  sourceKey,
			createdAt:  createdAt,
		})
	}
	if len(cands) == 0 {
		return nil, nil, nil, nil
	}
	stmt, err := tx.Prepare(insertCacheWindowObsIgnoreSQL)
	if err != nil {
		return nil, nil, nil, err
	}
	defer stmt.Close()

	affectedMap := make(map[string]cachewindow.Target)
	insertedByProfile = make(map[string]int)
	for _, c := range cands {
		res, execErr := stmt.Exec(
			c.profileKey, c.botID, c.sessionID, c.target.Harness, c.target.Provider, c.target.Model,
			cachewindow.SourcePassive, c.idleSec, c.hitInt, c.ctxTokens, c.cacheRead, c.cacheWrite,
			c.rotateDec, c.sourceKey, c.createdAt,
		)
		if execErr != nil {
			return nil, nil, nil, execErr
		}
		if n, nErr := res.RowsAffected(); nErr == nil && n > 0 {
			affectedMap[c.profileKey] = c.target
			insertedByProfile[c.profileKey] += int(n)
		}
	}
	if len(affectedMap) == 0 {
		return nil, nil, nil, nil
	}
	keys := make([]string, 0, len(affectedMap))
	for k := range affectedMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	affectedTargets = make([]cachewindow.Target, 0, len(keys))
	for _, k := range keys {
		affectedTargets = append(affectedTargets, affectedMap[k])
		var cutCreatedAt string
		var cutID int64
		qErr := tx.QueryRow(`
			SELECT created_at, id
			FROM cache_window_observations
			WHERE profile_key = ?
			ORDER BY created_at DESC, id DESC
			LIMIT 1 OFFSET ?
		`, k, MaxCacheWindowObservationsPerProfile).Scan(&cutCreatedAt, &cutID)
		if qErr == nil {
			if _, delErr := tx.Exec(`
				DELETE FROM cache_window_observations
				WHERE profile_key = ?
				  AND (created_at, id) <= (?, ?)
			`, k, cutCreatedAt, cutID); delErr != nil {
				return nil, nil, nil, delErr
			}
			trimmedKeys = append(trimmedKeys, k)
		} else if !errors.Is(qErr, sql.ErrNoRows) {
			return nil, nil, nil, qErr
		}
	}
	return affectedTargets, trimmedKeys, insertedByProfile, nil
}

// backfillCacheObsFromTurnTelemetry performs a one-time migration hydrating
// cache_window_observations from passive turn_telemetry rows (including remote
// rows already synced before cross-node cache window hydration existed).
// Existing local rows lacking source_key are matched and tagged in-place rather
// than duplicated, and affected profiles are recomputed once committed.
func backfillCacheObsFromTurnTelemetry(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationBackfillCacheObsFromTelemetry) {
		return nil
	}
	if !tableHasAnyRow(db, "turn_telemetry") {
		return setMetaMarker(db, metaKeyMigrationBackfillCacheObsFromTelemetry)
	}

	type telObsRow struct {
		sessionID      string
		turn           int
		botID          string
		harness        string
		provider       string
		model          string
		firstStepCtx   int
		ctxTokens      int
		cacheRead      int64
		cacheWrite     int64
		passiveHit     int
		idleSec        int
		rotateDecision string
		createdAt      string
	}
	rows, err := db.Query(`
		SELECT session_id, turn, bot_id, harness, provider, model,
		       first_step_context_tokens, context_tokens, cache_read_tokens, cache_write_tokens,
		       passive_hit, idle_sec, rotate_decision, created_at
		FROM turn_telemetry
		WHERE turn > 0
		  AND session_id != ''
		  AND passive_hit IN (0, 1)
		  AND idle_sec >= 0
		  AND TRIM(harness) != ''
		ORDER BY created_at DESC, session_id DESC, turn DESC
	`)
	if err != nil {
		return err
	}
	var telRows []telObsRow
	for rows.Next() {
		var r telObsRow
		if err := rows.Scan(
			&r.sessionID, &r.turn, &r.botID, &r.harness, &r.provider, &r.model,
			&r.firstStepCtx, &r.ctxTokens, &r.cacheRead, &r.cacheWrite,
			&r.passiveHit, &r.idleSec, &r.rotateDecision, &r.createdAt,
		); err != nil {
			_ = rows.Close()
			return err
		}
		telRows = append(telRows, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(telRows) == 0 {
		return setMetaMarker(db, metaKeyMigrationBackfillCacheObsFromTelemetry)
	}

	type legacyObsKey struct {
		profileKey string
		sessionID  string
		idleSec    int
		hit        int
	}
	type legacyObsCandidate struct {
		id        int64
		createdAt time.Time
		hasTime   bool
		claimed   bool
	}
	existingSourceKeys := make(map[string]struct{})
	legacyByKey := make(map[legacyObsKey][]*legacyObsCandidate)

	if tableHasAnyRow(db, "cache_window_observations") {
		oRows, err := db.Query(`
			SELECT id, profile_key, session_id, idle_sec, hit, source_key, created_at
			FROM cache_window_observations
			WHERE source = 'passive'
			ORDER BY created_at ASC, id ASC
		`)
		if err != nil {
			return err
		}
		for oRows.Next() {
			var id int64
			var pk, sid, sk, createdAt string
			var idleSec, hitInt int
			if err := oRows.Scan(&id, &pk, &sid, &idleSec, &hitInt, &sk, &createdAt); err != nil {
				_ = oRows.Close()
				return err
			}
			sk = strings.TrimSpace(sk)
			if sk != "" {
				existingSourceKeys[sk] = struct{}{}
				continue
			}
			t, hasT := parseCacheWindowTimestamp(createdAt)
			k := legacyObsKey{
				profileKey: strings.TrimSpace(pk),
				sessionID:  strings.TrimSpace(sid),
				idleSec:    idleSec,
				hit:        zzPick(hitInt != 0, 1, 0),
			}
			legacyByKey[k] = append(legacyByKey[k], &legacyObsCandidate{id: id, createdAt: t, hasTime: hasT})
		}
		if err := oRows.Err(); err != nil {
			_ = oRows.Close()
			return err
		}
		_ = oRows.Close()
	}

	type tagUpdate struct {
		id        int64
		sourceKey string
	}
	type insertRow struct {
		profileKey string
		botID      string
		sessionID  string
		target     cachewindow.Target
		idleSec    int
		hitInt     int
		ctxTokens  int
		cacheRead  int
		cacheWrite int
		rotateDec  string
		sourceKey  string
		createdAt  string
	}
	var tagUpdates []tagUpdate
	var toInsert []insertRow
	insertCountByProfile := make(map[string]int)
	affectedTargets := make(map[string]cachewindow.Target)

	for _, r := range telRows {
		target := cachewindow.NormalizeTarget(r.harness, r.provider, r.model, "")
		profileKey := strings.TrimSpace(target.Key())
		sourceKey := FormatTurnCacheObsSourceKey(r.sessionID, r.turn)
		if profileKey == "" || sourceKey == "" {
			continue
		}
		if _, exists := existingSourceKeys[sourceKey]; exists {
			continue
		}
		normCreatedAt := NormalizeTimestampUTC(r.createdAt)
		if normCreatedAt == "" {
			normCreatedAt = formatFixedUTC(time.Now())
		}
		rowTime, rowHasTime := parseCacheWindowTimestamp(normCreatedAt)
		hitInt := zzPick(r.passiveHit != 0, 1, 0)
		sid := strings.TrimSpace(r.sessionID)

		lk := legacyObsKey{profileKey: profileKey, sessionID: sid, idleSec: r.idleSec, hit: hitInt}
		var bestCand *legacyObsCandidate
		bestDiff := math.MaxFloat64
		for _, cand := range legacyByKey[lk] {
			if cand.claimed {
				continue
			}
			if rowHasTime && cand.hasTime {
				diff := math.Abs(rowTime.Sub(cand.createdAt).Seconds())
				if diff <= 10.0 && diff < bestDiff {
					bestDiff = diff
					bestCand = cand
				}
			} else if bestCand == nil {
				bestCand = cand
			}
		}
		if bestCand != nil {
			bestCand.claimed = true
			existingSourceKeys[sourceKey] = struct{}{}
			tagUpdates = append(tagUpdates, tagUpdate{id: bestCand.id, sourceKey: sourceKey})
			continue
		}
		if insertCountByProfile[profileKey] >= MaxCacheWindowObservationsPerProfile {
			continue
		}
		ctxTokens := r.firstStepCtx
		if ctxTokens <= 0 {
			ctxTokens = r.ctxTokens
		}
		existingSourceKeys[sourceKey] = struct{}{}
		insertCountByProfile[profileKey]++
		affectedTargets[profileKey] = target
		toInsert = append(toInsert, insertRow{
			profileKey: profileKey,
			botID:      strings.TrimSpace(r.botID),
			sessionID:  sid,
			target:     target,
			idleSec:    r.idleSec,
			hitInt:     hitInt,
			ctxTokens:  ctxTokens,
			cacheRead:  int(r.cacheRead),
			cacheWrite: int(r.cacheWrite),
			rotateDec:  strings.TrimSpace(r.rotateDecision),
			sourceKey:  sourceKey,
			createdAt:  normCreatedAt,
		})
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if len(tagUpdates) > 0 {
		updStmt, err := tx.Prepare(`UPDATE cache_window_observations SET source_key = ? WHERE id = ? AND source_key = ''`)
		if err != nil {
			return err
		}
		for _, u := range tagUpdates {
			if _, err := updStmt.Exec(u.sourceKey, u.id); err != nil {
				_ = updStmt.Close()
				return err
			}
		}
		_ = updStmt.Close()
	}

	if len(toInsert) > 0 {
		insStmt, err := tx.Prepare(insertCacheWindowObsIgnoreSQL)
		if err != nil {
			return err
		}
		for _, ins := range toInsert {
			if _, err := insStmt.Exec(
				ins.profileKey, ins.botID, ins.sessionID, ins.target.Harness, ins.target.Provider, ins.target.Model,
				cachewindow.SourcePassive, ins.idleSec, ins.hitInt, ins.ctxTokens, ins.cacheRead, ins.cacheWrite,
				ins.rotateDec, ins.sourceKey, ins.createdAt,
			); err != nil {
				_ = insStmt.Close()
				return err
			}
		}
		_ = insStmt.Close()

		profileKeys := make([]string, 0, len(affectedTargets))
		for pk := range affectedTargets {
			profileKeys = append(profileKeys, pk)
		}
		sort.Strings(profileKeys)
		for _, pk := range profileKeys {
			if err := trimCacheWindowObservationsTx(tx, pk); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationBackfillCacheObsFromTelemetry); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if len(affectedTargets) > 0 {
		now := time.Now().UTC()
		profileKeys := make([]string, 0, len(affectedTargets))
		for pk := range affectedTargets {
			profileKeys = append(profileKeys, pk)
		}
		sort.Strings(profileKeys)
		for _, pk := range profileKeys {
			if err := recomputeAndUpsertCacheWindowProfileDB(db, pk, affectedTargets[pk], now); err != nil {
				return err
			}
		}
	}
	return nil
}

func recomputeAndUpsertCacheWindowProfileDB(db *sql.DB, profileKey string, target cachewindow.Target, now time.Time) error {
	rows, err := db.Query(`
		SELECT id, profile_key, bot_id, session_id, harness, provider, model, source,
		       idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
		FROM cache_window_observations
		WHERE profile_key = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, profileKey, MaxCacheWindowObservationsPerProfile)
	if err != nil {
		return err
	}
	var obsRows []CacheWindowObservation
	for rows.Next() {
		var obs CacheWindowObservation
		var hitInt int
		if err := rows.Scan(&obs.ID, &obs.ProfileKey, &obs.BotID, &obs.SessionID, &obs.Harness, &obs.Provider, &obs.Model, &obs.Source, &obs.IdleSec, &hitInt, &obs.ContextTokens, &obs.CacheReadTokens, &obs.CacheWriteTokens, &obs.RotateDecision, &obs.SourceKey, &obs.CreatedAt); err != nil {
			_ = rows.Close()
			return err
		}
		obs.Hit = hitInt != 0
		obsRows = append(obsRows, obs)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(obsRows) == 0 {
		return nil
	}

	var existing CacheWindowProfile
	hasExisting := false
	err = db.QueryRow(`SELECT `+cacheWindowProfileSelectCols+` FROM cache_window_profiles WHERE profile_key = ? LIMIT 1`, profileKey).
		Scan(&existing.ProfileKey, &existing.Harness, &existing.Provider, &existing.Model, &existing.Status, &existing.LowerBoundSec, &existing.UpperBoundSec, &existing.EstimatedTTLSec, &existing.Confidence, &existing.SampleCount, &existing.LastProbedAt, &existing.LastObservedAt, &existing.UpdatedAt)
	if err == nil {
		hasExisting = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	next := buildRecomputedCacheWindowProfile(profileKey, target, obsRows, existing, hasExisting, false, now)
	zzIf(strings.TrimSpace(next.Status) == "", func() { next.Status = "unknown" })
	zzIf(strings.TrimSpace(next.UpdatedAt) == "", func() { next.UpdatedAt = now.UTC().Format(time.RFC3339) })
	_, err = db.Exec(
		cacheWindowProfileUpsertSQL,
		next.ProfileKey, next.Harness, next.Provider, next.Model, next.Status,
		next.LowerBoundSec, next.UpperBoundSec, next.EstimatedTTLSec, next.Confidence,
		next.SampleCount, next.LastProbedAt, next.LastObservedAt, next.UpdatedAt,
	)
	return err
}
