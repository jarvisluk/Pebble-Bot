package state

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// ContextRotationRecord captures a single cache-aware session rotation event
// and its post-Turn-1 actual context measurement and token savings backfill.
type ContextRotationRecord struct {
	ID                           string  `json:"id"`
	BotID                        string  `json:"botId"`
	OldSessionID                 string  `json:"oldSessionId,omitempty"`
	NewSessionID                 string  `json:"newSessionId,omitempty"`
	Harness                      string  `json:"harness,omitempty"`
	Provider                     string  `json:"provider,omitempty"`
	Model                        string  `json:"model,omitempty"`
	Reason                       string  `json:"reason"`
	IdleSec                      int     `json:"idleSec"`
	EffectiveTTLSec              int     `json:"effectiveTtlSec"`
	HitProb                      float64 `json:"hitProb"`
	PrevContextTokens            int     `json:"prevContextTokens"`
	SeedMessages                 int     `json:"seedMessages"`
	SeedChars                    int     `json:"seedChars"`
	MemorySnapshotChars          int     `json:"memorySnapshotChars"`
	EstSeedTokens                int     `json:"estSeedTokens"`
	ActualFirstTurnContextTokens int     `json:"actualFirstTurnContextTokens"`
	SavedTokens                  int     `json:"savedTokens"`
	DividerMsgUID                string  `json:"-"`
	CreatedAt                    string  `json:"createdAt"`
	CompletedAt                  string  `json:"completedAt,omitempty"`
}

// ContextStatsSummary aggregates prompt cache hit-rate and session rotation
// telemetry over a trailing window of days.
type ContextStatsSummary struct {
	Days                      int                     `json:"days"`
	BotID                     string                  `json:"botId,omitempty"`
	TotalCacheHitRate         float64                 `json:"totalCacheHitRate"`
	CacheHitCount             int                     `json:"cacheHitCount"`
	CacheEvalCount            int                     `json:"cacheEvalCount"`
	RotationCount             int                     `json:"rotationCount"`
	CompletedRotationCount    int                     `json:"completedRotationCount"`
	AvgFirstTurnContextTokens int                     `json:"avgFirstTurnContextTokens"`
	TotalSavedTokens          int                     `json:"totalSavedTokens"`
	RecentRotations           []ContextRotationRecord `json:"recentRotations"`
}

const contextRotationSelectCols = `
  id, bot_id, old_session_id, new_session_id, harness, provider, model, reason,
  idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
  seed_chars, memory_snapshot_chars, est_seed_tokens,
  actual_first_turn_context_tokens, saved_tokens, divider_msg_uid,
  created_at, completed_at
`

// NewContextRotationID creates a unique identifier for a context_rotations row.
func NewContextRotationID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("rot_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b))
}

func scanContextRotationRow(scanner interface{ Scan(...any) error }) (ContextRotationRecord, error) {
	var rec ContextRotationRecord
	err := scanner.Scan(
		&rec.ID,
		&rec.BotID,
		&rec.OldSessionID,
		&rec.NewSessionID,
		&rec.Harness,
		&rec.Provider,
		&rec.Model,
		&rec.Reason,
		&rec.IdleSec,
		&rec.EffectiveTTLSec,
		&rec.HitProb,
		&rec.PrevContextTokens,
		&rec.SeedMessages,
		&rec.SeedChars,
		&rec.MemorySnapshotChars,
		&rec.EstSeedTokens,
		&rec.ActualFirstTurnContextTokens,
		&rec.SavedTokens,
		&rec.DividerMsgUID,
		&rec.CreatedAt,
		&rec.CompletedAt,
	)
	return rec, err
}

// InsertContextRotation persists a new cache-aware rotation event.
func (s *Store) InsertContextRotation(rec ContextRotationRecord) (ContextRotationRecord, error) {
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = NewContextRotationID()
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(`
		INSERT INTO context_rotations(
			id, bot_id, old_session_id, new_session_id, harness, provider, model, reason,
			idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
			seed_chars, memory_snapshot_chars, est_seed_tokens,
			actual_first_turn_context_tokens, saved_tokens, divider_msg_uid,
			created_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, rec.ID, rec.BotID, rec.OldSessionID, rec.NewSessionID, rec.Harness, rec.Provider, rec.Model, rec.Reason,
		rec.IdleSec, rec.EffectiveTTLSec, rec.HitProb, rec.PrevContextTokens, rec.SeedMessages,
		rec.SeedChars, rec.MemorySnapshotChars, rec.EstSeedTokens,
		rec.ActualFirstTurnContextTokens, rec.SavedTokens, rec.DividerMsgUID,
		rec.CreatedAt, rec.CompletedAt)
	if err != nil {
		return rec, err
	}
	return rec, nil
}

// CompleteContextRotationByNewSession backfills the first-turn actual context
// tokens and saved token delta for the pending rotation that created newSessionID.
func (s *Store) CompleteContextRotationByNewSession(newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	newSessionID = strings.TrimSpace(newSessionID)
	if newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return nil, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE new_session_id = ? AND completed_at = ''
		ORDER BY created_at DESC
		LIMIT 1
	`, newSessionID)
	rec, err := scanContextRotationRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	// Record honest net delta (negative if a rotation unexpectedly increased Turn-1 context)
	// so losing rotations are never masked as zero.
	saved := rec.PrevContextTokens - actualFirstTurnContextTokens
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(`
		UPDATE context_rotations
		SET actual_first_turn_context_tokens = ?, saved_tokens = ?, completed_at = ?
		WHERE id = ?
	`, actualFirstTurnContextTokens, saved, completedAt, rec.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	rec.ActualFirstTurnContextTokens = actualFirstTurnContextTokens
	rec.SavedTokens = saved
	rec.CompletedAt = completedAt
	return &rec, nil
}

// CompleteContextRotationAndDivider atomically backfills actual post-compaction
// context tokens and saved delta on both the context_rotations row and its
// divider message's rotation_json in a single SQLite transaction.
func (s *Store) CompleteContextRotationAndDivider(rotationID, dividerMsgUID string, rec ContextRotationRecord) (ChatMessage, bool, error) {
	rotationID = strings.TrimSpace(rotationID)
	dividerMsgUID = strings.TrimSpace(dividerMsgUID)
	if dividerMsgUID == "" || rec.ActualFirstTurnContextTokens <= 0 {
		return ChatMessage{}, false, nil
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return ChatMessage{}, false, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return ChatMessage{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	if rotationID != "" {
		if _, err := tx.Exec(`
			UPDATE context_rotations
			SET actual_first_turn_context_tokens = ?, saved_tokens = ?, completed_at = ?
			WHERE id = ?
		`, rec.ActualFirstTurnContextTokens, rec.SavedTokens, rec.CompletedAt, rotationID); err != nil {
			return ChatMessage{}, false, err
		}
	}

	res, err := tx.Exec(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ?`, string(b), dividerMsgUID)
	if err != nil {
		return ChatMessage{}, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ChatMessage{}, false, err
	}
	if affected == 0 {
		return ChatMessage{}, false, nil
	}
	row := tx.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, dividerMsgUID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

// EmpiricalColdStartBaseTokens estimates a bot's (or harness's) real cold-start
// baseline tokens (harness system prompt + built-in tools + PEBBLE.md + MCP
// schemas + AGENTS.md + user global config) from recent completed rotations by
// subtracting the estimated variable seed+memory portion from actual Turn-1 context.
// Returns 0 when no completed rotations exist yet.
func (s *Store) EmpiricalColdStartBaseTokens(botID, harnessKind string) int {
	query := func(where string, arg string) []int {
		rows, err := s.reader().Query(`
			SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
			FROM context_rotations
			WHERE completed_at != '' AND actual_first_turn_context_tokens > 0
			  AND reason != 'auto_compact'
			  AND (old_session_id = '' OR new_session_id = '' OR old_session_id != new_session_id)
			  AND `+where+`
			ORDER BY created_at DESC
			LIMIT 7
		`, arg)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var vals []int
		for rows.Next() {
			var actual, seedChars, memChars int
			if rows.Scan(&actual, &seedChars, &memChars) == nil && actual > 0 {
				varEst := (seedChars + memChars) / 3
				base := actual - varEst
				if base < 1000 {
					base = actual / 2
				}
				if base > 0 {
					vals = append(vals, base)
				}
			}
		}
		return vals
	}

	var samples []int
	if b := strings.TrimSpace(botID); b != "" {
		samples = query(`bot_id = ?`, b)
	}
	if len(samples) == 0 {
		if h := strings.ToLower(strings.TrimSpace(harnessKind)); h != "" {
			samples = query(`LOWER(harness) = ?`, h)
		}
	}
	if len(samples) == 0 {
		return 0
	}
	sort.Ints(samples)
	return samples[len(samples)/2]
}

// GetContextStats aggregates passive prompt-cache hit rates and session rotation
// telemetry over the last days (default 30) with up to limit recent rotations.
func (s *Store) GetContextStats(botID string, days, limit int) (*ContextStatsSummary, error) {
	if days <= 0 {
		days = 30
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	botID = strings.TrimSpace(botID)
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)

	summary := &ContextStatsSummary{
		Days:            days,
		BotID:           botID,
		RecentRotations: []ContextRotationRecord{},
	}

	obsWhere := `source = 'passive' AND created_at >= ?`
	obsArgs := []any{cutoff}
	if botID != "" {
		obsWhere += ` AND bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	if err := s.reader().QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0)
		FROM cache_window_observations
		WHERE `+obsWhere, obsArgs...).Scan(&summary.CacheEvalCount, &summary.CacheHitCount); err != nil {
		return nil, err
	}
	if summary.CacheEvalCount > 0 {
		summary.TotalCacheHitRate = math.Round(float64(summary.CacheHitCount)/float64(summary.CacheEvalCount)*10000) / 10000
	}

	whereSQL := `created_at >= ?`
	args := []any{cutoff}
	if botID != "" {
		whereSQL += ` AND bot_id = ?`
		args = append(args, botID)
	}

	var sumActualFirstTurn int
	if err := s.reader().QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN actual_first_turn_context_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN saved_tokens ELSE 0 END), 0)
		FROM context_rotations
		WHERE `+whereSQL, args...).Scan(
		&summary.RotationCount,
		&summary.CompletedRotationCount,
		&sumActualFirstTurn,
		&summary.TotalSavedTokens,
	); err != nil {
		return nil, err
	}
	if summary.CompletedRotationCount > 0 {
		summary.AvgFirstTurnContextTokens = int(math.Round(float64(sumActualFirstTurn) / float64(summary.CompletedRotationCount)))
	}

	listArgs := append(append([]any(nil), args...), limit)
	rows, err := s.reader().Query(`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE `+whereSQL+`
		ORDER BY created_at DESC
		LIMIT ?
	`, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		rec, err := scanContextRotationRow(rows)
		if err != nil {
			return nil, err
		}
		summary.RecentRotations = append(summary.RecentRotations, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return summary, nil
}
