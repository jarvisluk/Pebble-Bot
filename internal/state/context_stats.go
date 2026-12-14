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

type ContextRotationRecord struct {
	ID                           string  `json:"id"`
	BotID                        string  `json:"botId"`
	OldSessionID                 string  `json:"oldSessionId,omitempty"`
	NewSessionID                 string  `json:"newSessionId,omitempty"`
	Harness                      string  `json:"harness,omitempty"`
	Provider                     string  `json:"provider,omitempty"`
	Model                        string  `json:"model,omitempty"`
	Reason                       string  `json:"reason"`
	TTLSource                    string  `json:"ttlSource,omitempty"`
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
	WarmHit                      *bool   `json:"warmHit,omitempty"`
	RecalledAfter                bool    `json:"recalledAfter,omitempty"`
	DividerMsgUID                string  `json:"-"`
	CreatedAt                    string  `json:"createdAt"`
	CompletedAt                  string  `json:"completedAt,omitempty"`
}

type ContextRotationDiagnostic struct {
	Code     string  `json:"code"`
	Severity string  `json:"severity"`
	Count    int     `json:"count,omitempty"`
	Rate     float64 `json:"rate,omitempty"`
	Tokens   int     `json:"tokens,omitempty"`
}

type ContextStatsSummary struct {
	Days                      int                         `json:"days"`
	BotID                     string                      `json:"botId,omitempty"`
	TotalCacheHitRate         float64                     `json:"totalCacheHitRate"`
	CacheHitCount             int                         `json:"cacheHitCount"`
	CacheEvalCount            int                         `json:"cacheEvalCount"`
	RotationCount             int                         `json:"rotationCount"`
	CompletedRotationCount    int                         `json:"completedRotationCount"`
	AvgFirstTurnContextTokens int                         `json:"avgFirstTurnContextTokens"`
	TotalSavedTokens          int                         `json:"totalSavedTokens"`
	PlatformPromptChars       int                         `json:"platformPromptChars"`
	PlatformPromptEstTokens   int                         `json:"platformPromptEstTokens"`
	HarnessEvaluations        []HarnessCacheEval          `json:"harnessEvaluations"`
	EffectiveSavingsRatio     float64                     `json:"effectiveSavingsRatio"`
	MissedColdTurns           int                         `json:"missedColdTurns"`
	MissedColdTokens          int                         `json:"missedColdTokens"`
	PrematureRotationCount    int                         `json:"prematureRotationCount"`
	WarmActionCount           int                         `json:"warmActionCount"`
	WarmTooLateCount          int                         `json:"warmTooLateCount"`
	WarmHitRate               float64                     `json:"warmHitRate"`
	PostRotationRecallCount   int                         `json:"postRotationRecallCount"`
	PostRotationRecallRate    float64                     `json:"postRotationRecallRate"`
	NegativeSavingsCount      int                         `json:"negativeSavingsCount"`
	Diagnostics               []ContextRotationDiagnostic `json:"diagnostics"`
	RecentRotations           []ContextRotationRecord     `json:"recentRotations"`
}

const contextRotationSelectCols = `
  id, bot_id, old_session_id, new_session_id, harness, provider, model, reason, ttl_source,
  idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
  seed_chars, memory_snapshot_chars, est_seed_tokens,
  actual_first_turn_context_tokens, saved_tokens, warm_hit, recalled_after, divider_msg_uid,
  created_at, completed_at
`

const defaultMissedColdMinContextTokens = 24000

func NewContextRotationID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("rot_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b))
}

func encodeWarmHit(v *bool) int {
	if v == nil {
		return -1
	}
	if *v {
		return 1
	}
	return 0
}

func decodeWarmHit(n int) *bool {
	if n < 0 {
		return nil
	}
	v := n != 0
	return &v
}

func scanContextRotationRow(scanner interface{ Scan(...any) error }) (ContextRotationRecord, error) {
	var rec ContextRotationRecord
	var warmHitInt int
	var recalledInt int
	err := scanner.Scan(
		&rec.ID,
		&rec.BotID,
		&rec.OldSessionID,
		&rec.NewSessionID,
		&rec.Harness,
		&rec.Provider,
		&rec.Model,
		&rec.Reason,
		&rec.TTLSource,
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
		&warmHitInt,
		&recalledInt,
		&rec.DividerMsgUID,
		&rec.CreatedAt,
		&rec.CompletedAt,
	)
	rec.WarmHit = decodeWarmHit(warmHitInt)
	rec.RecalledAfter = recalledInt != 0
	return rec, err
}

func (s *Store) InsertContextRotation(rec ContextRotationRecord) (ContextRotationRecord, error) {
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = NewContextRotationID()
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	recalledInt := 0
	if rec.RecalledAfter {
		recalledInt = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO context_rotations(
			id, bot_id, old_session_id, new_session_id, harness, provider, model, reason, ttl_source,
			idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
			seed_chars, memory_snapshot_chars, est_seed_tokens,
			actual_first_turn_context_tokens, saved_tokens, warm_hit, recalled_after, divider_msg_uid,
			created_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, rec.ID, rec.BotID, rec.OldSessionID, rec.NewSessionID, rec.Harness, rec.Provider, rec.Model, rec.Reason, rec.TTLSource,
		rec.IdleSec, rec.EffectiveTTLSec, rec.HitProb, rec.PrevContextTokens, rec.SeedMessages,
		rec.SeedChars, rec.MemorySnapshotChars, rec.EstSeedTokens,
		rec.ActualFirstTurnContextTokens, rec.SavedTokens, encodeWarmHit(rec.WarmHit), recalledInt, rec.DividerMsgUID,
		rec.CreatedAt, rec.CompletedAt)
	if err != nil {
		return rec, err
	}
	return rec, nil
}

func (s *Store) MarkRecentRotationRecalled(botID, sessionID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	if botID == "" || sessionID == "" {
		return nil
	}
	_, err := s.db.Exec(`
		UPDATE context_rotations
		SET recalled_after = 1
		WHERE id = (
			SELECT id FROM context_rotations
			WHERE bot_id = ? AND new_session_id = ? AND recalled_after = 0
			ORDER BY created_at DESC
			LIMIT 1
		)
	`, botID, sessionID)
	return err
}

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
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}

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
		Days:               days,
		BotID:              botID,
		HarnessEvaluations: []HarnessCacheEval{},
		Diagnostics:        []ContextRotationDiagnostic{},
		RecentRotations:    []ContextRotationRecord{},
	}

	obsWhere := `source = 'passive' AND created_at >= ?`
	obsArgs := []any{cutoff}
	if botID != "" {
		obsWhere += ` AND bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	if err := s.reader().QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN hit = 0 AND context_tokens >= ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN hit = 0 AND context_tokens >= ? THEN context_tokens ELSE 0 END), 0)
		FROM cache_window_observations
		WHERE `+obsWhere, append([]any{defaultMissedColdMinContextTokens, defaultMissedColdMinContextTokens}, obsArgs...)...).Scan(
		&summary.CacheEvalCount,
		&summary.CacheHitCount,
		&summary.MissedColdTurns,
		&summary.MissedColdTokens,
	); err != nil {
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
	var sumPrevCompleted int
	if err := s.reader().QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN actual_first_turn_context_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN saved_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' THEN prev_context_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN warm_hit >= 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN warm_hit = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN recalled_after != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN completed_at != '' AND saved_tokens <= 0 THEN 1 ELSE 0 END), 0)
		FROM context_rotations
		WHERE `+whereSQL, args...).Scan(
		&summary.RotationCount,
		&summary.CompletedRotationCount,
		&sumActualFirstTurn,
		&summary.TotalSavedTokens,
		&sumPrevCompleted,
		&summary.WarmActionCount,
		&summary.WarmTooLateCount,
		&summary.PostRotationRecallCount,
		&summary.NegativeSavingsCount,
	); err != nil {
		return nil, err
	}
	if summary.CompletedRotationCount > 0 {
		summary.AvgFirstTurnContextTokens = int(math.Round(float64(sumActualFirstTurn) / float64(summary.CompletedRotationCount)))
	}
	if sumPrevCompleted > 0 {
		summary.EffectiveSavingsRatio = math.Round(float64(summary.TotalSavedTokens)/float64(sumPrevCompleted)*10000) / 10000
	}
	if summary.WarmActionCount > 0 {
		summary.WarmHitRate = math.Round(float64(summary.WarmActionCount-summary.WarmTooLateCount)/float64(summary.WarmActionCount)*10000) / 10000
	}
	if summary.RotationCount > 0 {
		summary.PostRotationRecallRate = math.Round(float64(summary.PostRotationRecallCount)/float64(summary.RotationCount)*10000) / 10000
	}

	_ = s.reader().QueryRow(`
		SELECT COUNT(*)
		FROM context_rotations r
		JOIN cache_window_profiles p
		  ON LOWER(p.harness) = LOWER(r.harness)
		 AND LOWER(p.provider) = LOWER(r.provider)
		 AND LOWER(p.model) = LOWER(r.model)
		WHERE r.`+whereSQL+`
		  AND r.reason IN ('cache_expired', 'cost_optimal_uncertain_zone')
		  AND r.idle_sec > 0
		  AND p.lower_bound_sec > r.idle_sec
	`, args...).Scan(&summary.PrematureRotationCount)

	summary.Diagnostics = buildContextRotationDiagnostics(summary)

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
	evals, err := s.getHarnessCacheEvaluations(botID, cutoff)
	if err != nil {
		return nil, err
	}
	if evals != nil {
		summary.HarnessEvaluations = evals
	}
	return summary, nil
}

func buildContextRotationDiagnostics(s *ContextStatsSummary) []ContextRotationDiagnostic {
	if s == nil {
		return []ContextRotationDiagnostic{}
	}
	diags := make([]ContextRotationDiagnostic, 0, 5)
	if s.WarmTooLateCount > 0 {
		tooLateRate := 0.0
		if s.WarmActionCount > 0 {
			tooLateRate = math.Round(float64(s.WarmTooLateCount)/float64(s.WarmActionCount)*10000) / 10000
		}
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "warm_too_late",
			Severity: "warn",
			Count:    s.WarmTooLateCount,
			Rate:     tooLateRate,
		})
	}
	if s.PrematureRotationCount > 0 {
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "premature_rotations",
			Severity: "warn",
			Count:    s.PrematureRotationCount,
		})
	}
	if s.MissedColdTurns >= 2 {
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "missed_cold_turns",
			Severity: "warn",
			Count:    s.MissedColdTurns,
			Tokens:   s.MissedColdTokens,
		})
	}
	if s.NegativeSavingsCount > 0 {
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "negative_savings",
			Severity: "warn",
			Count:    s.NegativeSavingsCount,
		})
	}
	if s.RotationCount >= 2 && s.PostRotationRecallRate >= 0.4 {
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "high_recall_after_rotate",
			Severity: "info",
			Count:    s.PostRotationRecallCount,
			Rate:     s.PostRotationRecallRate,
		})
	}
	if len(diags) == 0 && (s.RotationCount > 0 || s.CacheEvalCount > 0) {
		diags = append(diags, ContextRotationDiagnostic{
			Code:     "healthy",
			Severity: "ok",
			Count:    s.CompletedRotationCount,
			Tokens:   s.TotalSavedTokens,
		})
	}
	return diags
}
