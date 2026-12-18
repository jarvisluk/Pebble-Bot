package state

import (
	"bot-hub/internal/cachewindow"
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
	return zzPick(*v, 1, 0)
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
	var warmHitInt, recalledInt int
	err := scanner.Scan(&rec.ID, &rec.BotID, &rec.OldSessionID, &rec.NewSessionID, &rec.Harness, &rec.Provider, &rec.Model, &rec.Reason, &rec.TTLSource, &rec.IdleSec, &rec.EffectiveTTLSec, &rec.HitProb, &rec.PrevContextTokens, &rec.SeedMessages, &rec.SeedChars, &rec.MemorySnapshotChars, &rec.EstSeedTokens, &rec.ActualFirstTurnContextTokens, &rec.SavedTokens, &warmHitInt, &recalledInt, &rec.DividerMsgUID, &rec.CreatedAt, &rec.CompletedAt)
	rec.WarmHit = decodeWarmHit(warmHitInt)
	rec.RecalledAfter = recalledInt != 0
	return rec, err
}
func insertContextRotationTx(tx *sql.Tx, rec ContextRotationRecord) (ContextRotationRecord, error) {
	zzIf(strings.TrimSpace(rec.ID) == "", func() { rec.ID = NewContextRotationID() })
	zzIf(strings.TrimSpace(rec.CreatedAt) == "", func() { rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano) })
	recalledInt := zzPick(rec.RecalledAfter, 1, 0)
	if _, err := tx.Exec(
		`
		INSERT INTO context_rotations(
			id, bot_id, old_session_id, new_session_id, harness, provider, model, reason, ttl_source,
			idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
			seed_chars, memory_snapshot_chars, est_seed_tokens,
			actual_first_turn_context_tokens, saved_tokens, warm_hit, recalled_after, divider_msg_uid,
			created_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		rec.ID, rec.BotID, rec.OldSessionID, rec.NewSessionID, rec.Harness, rec.Provider, rec.Model, rec.Reason, rec.TTLSource, rec.IdleSec, rec.EffectiveTTLSec, rec.HitProb, rec.PrevContextTokens, rec.SeedMessages, rec.SeedChars, rec.MemorySnapshotChars, rec.EstSeedTokens, rec.ActualFirstTurnContextTokens, rec.SavedTokens, encodeWarmHit(rec.WarmHit), recalledInt, rec.DividerMsgUID, rec.CreatedAt, rec.CompletedAt,
	); err != nil {
		return rec, err
	}
	return rec, nil
}
func (s *Store) InsertContextRotation(rec ContextRotationRecord) (ContextRotationRecord, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return rec, err
	}
	defer func() { _ = tx.Rollback() }()
	rec, err = insertContextRotationTx(tx, rec)
	if err != nil {
		return rec, err
	}
	if err := tx.Commit(); err != nil {
		return rec, err
	}
	return rec, nil
}
func (s *Store) MarkRecentRotationRecalled(botID, sessionID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID, sessionID = strings.TrimSpace(botID), strings.TrimSpace(sessionID)
	if botID == "" || sessionID == "" {
		return nil
	}
	if s.stmtMarkRecentRotationRecalled != nil {
		_, err := s.stmtMarkRecentRotationRecalled.Exec(botID, sessionID)
		return err
	}
	_, err := s.db.Exec(
		`
		UPDATE context_rotations
		SET recalled_after = 1
		WHERE id = (
			SELECT id FROM context_rotations
			WHERE bot_id = ? AND new_session_id = ? AND recalled_after = 0
			ORDER BY created_at DESC
			LIMIT 1
		)
	`,
		botID, sessionID,
	)
	return err
}
func completeContextRotationByNewSessionTx(tx *sql.Tx, newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	if newSessionID = strings.TrimSpace(newSessionID); newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return nil, nil
	}
	row := tx.QueryRow(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE new_session_id = ? AND completed_at = ''
		ORDER BY created_at DESC
		LIMIT 1
	`,
		newSessionID,
	)
	rec, err := scanContextRotationRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	saved, completedAt := rec.PrevContextTokens-actualFirstTurnContextTokens, time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(
		`
		UPDATE context_rotations
		SET actual_first_turn_context_tokens = ?, saved_tokens = ?, completed_at = ?
		WHERE id = ?
	`,
		actualFirstTurnContextTokens, saved, completedAt, rec.ID,
	); err != nil {
		return nil, err
	}
	rec.ActualFirstTurnContextTokens, rec.SavedTokens, rec.CompletedAt = actualFirstTurnContextTokens, saved, completedAt
	return &rec, nil
}
func (s *Store) CompleteContextRotationByNewSession(newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	if newSessionID = strings.TrimSpace(newSessionID); newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rec, err := completeContextRotationByNewSessionTx(tx, newSessionID, actualFirstTurnContextTokens)
	if err != nil || rec == nil {
		return rec, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return rec, nil
}
func (s *Store) CompleteContextRotationAndDivider(rotationID, dividerMsgUID string, rec ContextRotationRecord) (ChatMessage, bool, error) {
	rotationID, dividerMsgUID = strings.TrimSpace(rotationID), strings.TrimSpace(dividerMsgUID)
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
		if _, err := tx.Exec(
			`
			UPDATE context_rotations
			SET actual_first_turn_context_tokens = ?, saved_tokens = ?, completed_at = ?
			WHERE id = ?
		`,
			rec.ActualFirstTurnContextTokens, rec.SavedTokens, rec.CompletedAt, rotationID,
		); err != nil {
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
	query := func(where, arg string) []int {
		rows, err := s.reader().Query(
			`
			SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
			FROM context_rotations
			WHERE completed_at != '' AND actual_first_turn_context_tokens > 0
			  AND reason != 'auto_compact'
			  AND (old_session_id = '' OR new_session_id = '' OR old_session_id != new_session_id)
			  AND `+where+`
			ORDER BY created_at DESC
			LIMIT 7
		`,
			arg,
		)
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
				zzIf(base < 1000, func() { base = actual / 2 })
				zzIf(base > 0, func() { vals = append(vals, base) })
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
	zzIf(days <= 0, func() { days = 30 })
	zzIf(limit <= 0, func() { limit = 20 })
	limit, botID = min(limit, 200), strings.TrimSpace(botID)
	cutoff, summary := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339), &ContextStatsSummary{Days: days, BotID: botID, HarnessEvaluations: []HarnessCacheEval{}, Diagnostics: []ContextRotationDiagnostic{}, RecentRotations: []ContextRotationRecord{}}
	obsWhere, obsArgs := `o.source = 'passive' AND o.created_at >= ?`, []any{cutoff}
	if botID != "" {
		obsWhere += ` AND o.bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	if err := s.reader().QueryRow(
		`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN o.hit != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN o.hit = 0 AND o.context_tokens >= ? AND (p.lower_bound_sec IS NULL OR p.lower_bound_sec <= 0 OR o.idle_sec >= p.lower_bound_sec) THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN o.hit = 0 AND o.context_tokens >= ? AND (p.lower_bound_sec IS NULL OR p.lower_bound_sec <= 0 OR o.idle_sec >= p.lower_bound_sec) THEN o.context_tokens ELSE 0 END), 0)
		FROM cache_window_observations o
		LEFT JOIN cache_window_profiles p ON p.profile_key = o.profile_key
		WHERE `+obsWhere,
		append([]any{defaultMissedColdMinContextTokens, defaultMissedColdMinContextTokens}, obsArgs...)...,
	).Scan(
		&summary.CacheEvalCount, &summary.CacheHitCount, &summary.MissedColdTurns, &summary.MissedColdTokens,
	); err != nil {
		return nil, err
	}
	if summary.CacheEvalCount > 0 {
		summary.TotalCacheHitRate = math.Round(float64(summary.CacheHitCount)/float64(summary.CacheEvalCount)*10000) / 10000
	}
	whereSQL, args := `created_at >= ?`, []any{cutoff}
	if botID != "" {
		whereSQL += ` AND bot_id = ?`
		args = append(args, botID)
	}
	var sumActualFirstTurn, sumPrevCompleted int
	if err := s.reader().QueryRow(
		`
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
		WHERE `+whereSQL,
		args...,
	).Scan(
		&summary.RotationCount, &summary.CompletedRotationCount, &sumActualFirstTurn, &summary.TotalSavedTokens, &sumPrevCompleted, &summary.WarmActionCount, &summary.WarmTooLateCount, &summary.PostRotationRecallCount, &summary.NegativeSavingsCount,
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
	summary.PrematureRotationCount = s.countPrematureRotations(whereSQL, args)
	evals, err := s.getHarnessCacheEvaluations(botID, cutoff)
	if err != nil {
		return nil, err
	}
	zzIf(evals != nil, func() { summary.HarnessEvaluations = evals })
	reconcileContextStatsHitRate(summary)
	summary.Diagnostics = buildContextRotationDiagnostics(summary)
	listArgs := append(append([]any(nil), args...), limit)
	rows, err := s.reader().Query(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE `+whereSQL+`
		ORDER BY created_at DESC
		LIMIT ?
	`,
		listArgs...,
	)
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

func (s *Store) countPrematureRotations(whereSQL string, args []any) int {
	profRows, err := s.reader().Query(`
		SELECT profile_key, harness, provider, model, lower_bound_sec
		FROM cache_window_profiles
		WHERE lower_bound_sec > 0
	`)
	if err != nil {
		return 0
	}
	lowerByKey := map[string]int{}
	for profRows.Next() {
		var pKey, harness, provider, model string
		var lb int
		if err := profRows.Scan(&pKey, &harness, &provider, &model, &lb); err != nil || lb <= 0 {
			continue
		}
		if k := strings.TrimSpace(pKey); k != "" && lb > lowerByKey[k] {
			lowerByKey[k] = lb
		}
		canonKey := cachewindow.NormalizeTarget(harness, provider, model, "").Key()
		if lb > lowerByKey[canonKey] {
			lowerByKey[canonKey] = lb
		}
	}
	_ = profRows.Close()
	if len(lowerByKey) == 0 {
		return 0
	}
	rotRows, err := s.reader().Query(
		`
		SELECT harness, provider, model, idle_sec
		FROM context_rotations
		WHERE `+whereSQL+`
		  AND reason IN ('cache_expired', 'cost_optimal_uncertain_zone')
		  AND idle_sec > 0
	`,
		args...,
	)
	if err != nil {
		return 0
	}
	defer rotRows.Close()
	type hpmKey struct {
		harness, provider, model string
	}
	resolvedLB := make(map[hpmKey]int, len(lowerByKey))
	count := 0
	for rotRows.Next() {
		var harness, provider, model string
		var idleSec int
		if err := rotRows.Scan(&harness, &provider, &model, &idleSec); err != nil || idleSec <= 0 {
			continue
		}
		k := hpmKey{harness: harness, provider: provider, model: model}
		lb, cached := resolvedLB[k]
		if !cached {
			canonKey := cachewindow.NormalizeTarget(harness, provider, model, "").Key()
			var ok bool
			lb, ok = lowerByKey[canonKey]
			if !ok {
				lb = lowerByKey[cachewindow.ProfileKey(harness, provider, model)]
			}
			resolvedLB[k] = lb
		}
		if lb > idleSec {
			count++
		}
	}
	return count
}

func reconcileContextStatsHitRate(summary *ContextStatsSummary) {
	if summary == nil || len(summary.HarnessEvaluations) == 0 {
		return
	}
	uncovered := false
	for _, ev := range summary.HarnessEvaluations {
		if ev.WarmTurnCount > 0 && ev.PassiveEvalCount < ev.WarmTurnCount {
			uncovered = true
			break
		}
	}
	if !uncovered {
		return
	}
	totalEvals := summary.CacheEvalCount
	totalHits := float64(summary.CacheHitCount)
	for _, ev := range summary.HarnessEvaluations {
		if ev.WarmTurnCount > 0 && ev.PassiveEvalCount < ev.WarmTurnCount {
			totalEvals += ev.WarmTurnCount - ev.PassiveEvalCount
			totalHits += ev.AvgCacheHitRate*float64(ev.WarmTurnCount) - ev.PassiveHitRate*float64(ev.PassiveEvalCount)
		}
	}
	if totalEvals <= 0 {
		return
	}
	if totalHits < 0 {
		totalHits = 0
	}
	if totalHits > float64(totalEvals) {
		totalHits = float64(totalEvals)
	}
	summary.CacheEvalCount = totalEvals
	summary.CacheHitCount = int(math.Round(totalHits))
	summary.TotalCacheHitRate = math.Round(totalHits/float64(totalEvals)*10000) / 10000
}
func buildContextRotationDiagnostics(s *ContextStatsSummary) []ContextRotationDiagnostic {
	if s == nil {
		return []ContextRotationDiagnostic{}
	}
	diags := make([]ContextRotationDiagnostic, 0, 5)
	if s.WarmTooLateCount > 0 {
		tooLateRate := 0.0
		zzIf(s.WarmActionCount > 0, func() { tooLateRate = math.Round(float64(s.WarmTooLateCount)/float64(s.WarmActionCount)*10000) / 10000 })
		diags = append(diags, ContextRotationDiagnostic{Code: "warm_too_late", Severity: "warn", Count: s.WarmTooLateCount, Rate: tooLateRate})
	}
	if s.PrematureRotationCount > 0 {
		diags = append(diags, ContextRotationDiagnostic{Code: "premature_rotations", Severity: "warn", Count: s.PrematureRotationCount})
	}
	if s.MissedColdTurns >= 2 {
		diags = append(diags, ContextRotationDiagnostic{Code: "missed_cold_turns", Severity: "warn", Count: s.MissedColdTurns, Tokens: s.MissedColdTokens})
	}
	if s.NegativeSavingsCount > 0 {
		diags = append(diags, ContextRotationDiagnostic{Code: "negative_savings", Severity: "warn", Count: s.NegativeSavingsCount})
	}
	if s.RotationCount >= 2 && s.PostRotationRecallRate >= 0.4 {
		diags = append(diags, ContextRotationDiagnostic{Code: "high_recall_after_rotate", Severity: "info", Count: s.PostRotationRecallCount, Rate: s.PostRotationRecallRate})
	}
	if len(diags) == 0 && (s.RotationCount > 0 || s.CacheEvalCount > 0) {
		diags = append(diags, ContextRotationDiagnostic{Code: "healthy", Severity: "ok", Count: s.CompletedRotationCount, Tokens: s.TotalSavedTokens})
	}
	return diags
}
