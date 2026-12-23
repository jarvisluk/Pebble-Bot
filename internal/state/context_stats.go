package state

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/harness"
	"database/sql"
	"encoding/json"
	"errors"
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
type CacheMissAttribution struct {
	TTLExpired  int `json:"ttl_expired"`
	ModelSwitch int `json:"model_switch"`
	PrefixDrift int `json:"prefix_drift"`
	Compaction  int `json:"compaction"`
}

func (a *CacheMissAttribution) total() int {
	if a == nil {
		return 0
	}
	return a.TTLExpired + a.ModelSwitch + a.PrefixDrift + a.Compaction
}

type TurnCostInput struct {
	InputTokens        int
	OutputTokens       int
	CacheReadTokens    int
	CacheWriteTokens   int
	CacheWrite1hTokens int
	ContextTokens      int
	InputIncludesCache bool
}

type ContextCostBreakdown struct {
	CacheWrite5mUSD          float64 `json:"cacheWrite5mUsd,omitempty"`
	CacheWrite1hUSD          float64 `json:"cacheWrite1hUsd,omitempty"`
	CacheReadUSD             float64 `json:"cacheReadUsd,omitempty"`
	UncachedInputUSD         float64 `json:"uncachedInputUsd,omitempty"`
	OutputUSD                float64 `json:"outputUsd,omitempty"`
	LongContextSurchargeUSD  float64 `json:"longContextSurchargeUsd,omitempty"`
	TotalUSD                 float64 `json:"totalUsd,omitempty"`
	EstimatedCacheSavingsUSD float64 `json:"estimatedCacheSavingsUsd,omitempty"`
}

func roundUSD(v float64) float64 {
	if v <= 0 {
		return 0
	}
	return math.Round(v*1_000_000) / 1_000_000
}

// ComputeTurnCostBreakdown calculates the itemized USD cost breakdown for a turn
// using the built-in model pricing table. Returns zero values for unknown models
// or zero/negative token counts without panicking.
func ComputeTurnCostBreakdown(model string, in TurnCostInput) ContextCostBreakdown {
	p, ok := harness.LookupModelPricing(model)
	if !ok {
		return ContextCostBreakdown{}
	}
	inTok := max(0, in.InputTokens)
	outTok := max(0, in.OutputTokens)
	cacheRead := max(0, in.CacheReadTokens)
	cacheWrite := max(0, in.CacheWriteTokens)
	cacheWrite1h := max(0, in.CacheWrite1hTokens)
	if inTok == 0 && outTok == 0 && cacheRead == 0 && cacheWrite == 0 && cacheWrite1h == 0 {
		return ContextCostBreakdown{}
	}

	var cacheWrite5m int
	if cacheWrite > 0 {
		if cacheWrite1h > cacheWrite {
			cacheWrite1h = cacheWrite
		}
		cacheWrite5m = cacheWrite - cacheWrite1h
	}

	uncachedIn := inTok
	if in.InputIncludesCache {
		uncachedIn = max(0, inTok-cacheRead-cacheWrite5m-cacheWrite1h)
	}

	baseInRate := p.InputPerMTok
	baseOutRate := p.OutputPerMTok
	baseCacheReadRate := p.CacheReadPerMTok
	if baseCacheReadRate <= 0 {
		baseCacheReadRate = baseInRate
	}
	baseCacheWrite5mRate := p.CacheWritePerMTok
	if baseCacheWrite5mRate <= 0 {
		baseCacheWrite5mRate = baseInRate
	}
	baseCacheWrite1hRate := baseCacheWrite5mRate
	if p.CacheWritePerMTok > 0 {
		baseCacheWrite1hRate = baseInRate * 2.0
	}

	inRate := baseInRate
	outRate := baseOutRate
	cacheReadRate := baseCacheReadRate
	cacheWrite5mRate := baseCacheWrite5mRate
	cacheWrite1hRate := baseCacheWrite1hRate
	isLong := false
	if p.LongContextThreshold > 0 {
		promptTokens := in.ContextTokens
		if promptTokens <= 0 {
			promptTokens = uncachedIn + cacheRead + cacheWrite5m + cacheWrite1h
		}
		isLong = (p.LongContextInclusive && promptTokens >= p.LongContextThreshold) ||
			(!p.LongContextInclusive && promptTokens > p.LongContextThreshold)
		if isLong {
			if p.LongInputPerMTok > 0 {
				inRate = p.LongInputPerMTok
			}
			if p.LongOutputPerMTok > 0 {
				outRate = p.LongOutputPerMTok
			}
			if p.LongCacheReadPerMTok > 0 {
				cacheReadRate = p.LongCacheReadPerMTok
			}
			if p.LongCacheWritePerMTok > 0 {
				cacheWrite5mRate = p.LongCacheWritePerMTok
			}
			if p.CacheWritePerMTok > 0 {
				cacheWrite1hRate = inRate * 2.0
			} else {
				cacheWrite1hRate = cacheWrite5mRate
			}
		}
	}

	const perMillion = 1_000_000.0
	uncachedInputUSD := float64(uncachedIn) * inRate / perMillion
	outputUSD := float64(outTok) * outRate / perMillion
	cacheReadUSD := float64(cacheRead) * cacheReadRate / perMillion
	cacheWrite5mUSD := float64(cacheWrite5m) * cacheWrite5mRate / perMillion
	cacheWrite1hUSD := float64(cacheWrite1h) * cacheWrite1hRate / perMillion
	totalUSD := uncachedInputUSD + outputUSD + cacheReadUSD + cacheWrite5mUSD + cacheWrite1hUSD

	var longSurchargeUSD float64
	if isLong {
		baseCost := (float64(uncachedIn)*baseInRate +
			float64(outTok)*baseOutRate +
			float64(cacheRead)*baseCacheReadRate +
			float64(cacheWrite5m)*baseCacheWrite5mRate +
			float64(cacheWrite1h)*baseCacheWrite1hRate) / perMillion
		if totalUSD > baseCost {
			longSurchargeUSD = totalUSD - baseCost
		}
	}

	var savingsUSD float64
	if cacheRead > 0 && inRate > cacheReadRate {
		savingsUSD = float64(cacheRead) * (inRate - cacheReadRate) / perMillion
	}

	return ContextCostBreakdown{
		CacheWrite5mUSD:          cacheWrite5mUSD,
		CacheWrite1hUSD:          cacheWrite1hUSD,
		CacheReadUSD:             cacheReadUSD,
		UncachedInputUSD:         uncachedInputUSD,
		OutputUSD:                outputUSD,
		LongContextSurchargeUSD:  longSurchargeUSD,
		TotalUSD:                 totalUSD,
		EstimatedCacheSavingsUSD: savingsUSD,
	}
}

type CacheMissTurnInput struct {
	ColdReason       string
	CacheHitRate     float64 // -1 if unknown
	CacheReadTokens  int64
	CacheWriteTokens int64
	ContextTokens    int
	IdleSec          int
	EffectiveTTLSec  int
	Model            string
	PrevModel        string
	Provider         string
	PrevProvider     string
	AfterCompaction  bool
	IsFirstTurn      bool
}

// ClassifyCacheMiss classifies a cache-miss turn into one of:
// "compaction", "model_switch", "ttl_expired", "prefix_drift", or "" (not a miss).
func ClassifyCacheMiss(in CacheMissTurnInput) string {
	isMiss := in.CacheHitRate == 0 || (in.CacheHitRate < 0 && in.CacheWriteTokens > 0 && in.CacheReadTokens == 0)
	if !isMiss {
		return ""
	}
	cr := NormalizeColdReason(in.ColdReason)
	if cr == ColdReasonAutoCompacted ||
		cr == ColdReasonAutoRotated ||
		cr == ColdReasonContextOverflowReset {
		return "compaction"
	}
	if cr == ColdReasonModelSwitched || cr == ColdReasonHarnessSwitched {
		return "model_switch"
	}
	if cr == ColdReasonCrossHostSuperseded || cr == ColdReasonInstructionsUpdated {
		return ""
	}
	if in.AfterCompaction {
		return "compaction"
	}
	modelChanged := in.PrevModel != "" && in.Model != "" &&
		!strings.EqualFold(strings.TrimSpace(in.PrevModel), strings.TrimSpace(in.Model))
	providerChanged := in.PrevProvider != "" && in.Provider != "" &&
		!strings.EqualFold(strings.TrimSpace(in.PrevProvider), strings.TrimSpace(in.Provider))
	if modelChanged || providerChanged {
		return "model_switch"
	}
	if cr == ColdReasonNewSession {
		return ""
	}
	if in.IsFirstTurn && (cr == ColdReasonNone || cr == ColdReasonNewSession) {
		return ""
	}
	if cr == ColdReasonProviderTTLExpired || cr == ColdReasonProcIdleReaped ||
		(in.EffectiveTTLSec > 0 && in.IdleSec > in.EffectiveTTLSec) {
		return "ttl_expired"
	}
	if cr == ColdReasonPoolEnvDigestChanged || cr == ColdReasonImplicitCacheMiss || !in.IsFirstTurn {
		return "prefix_drift"
	}
	return ""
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
	CacheWrite5mUSD           float64                     `json:"cacheWrite5mUsd,omitempty"`
	CacheWrite1hUSD           float64                     `json:"cacheWrite1hUsd,omitempty"`
	CacheReadUSD              float64                     `json:"cacheReadUsd,omitempty"`
	UncachedInputUSD          float64                     `json:"uncachedInputUsd,omitempty"`
	OutputUSD                 float64                     `json:"outputUsd,omitempty"`
	LongContextSurchargeUSD   float64                     `json:"longContextSurchargeUsd,omitempty"`
	TotalUSD                  float64                     `json:"totalUsd,omitempty"`
	EstimatedCacheSavingsUSD  float64                     `json:"estimatedCacheSavingsUsd,omitempty"`
	CacheMissAttribution      *CacheMissAttribution       `json:"cacheMissAttribution,omitempty"`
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
const (
	defaultMissedColdMinContextTokens = 24000
	missedColdRotatableMultiplier     = 1.6
)

func NewContextRotationID() string { return formatTimedRandID("rot_") }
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
	if s.getLazyStmt(lazyStmtMarkRecentRotationRecalled) != nil {
		_, err := s.getLazyStmt(lazyStmtMarkRecentRotationRecalled).Exec(botID, sessionID)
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
func (s *Store) BackfillPendingManualRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	botID, newSessionID = strings.TrimSpace(botID), strings.TrimSpace(newSessionID)
	if botID == "" || newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return ChatMessage{}, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatMessage{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE bot_id = ? AND reason = 'manual' AND new_session_id = '' AND actual_first_turn_context_tokens = 0 AND divider_msg_uid != ''
		  AND (old_session_id = '' OR old_session_id != ?)
		ORDER BY created_at DESC
		LIMIT 1
	`,
		botID, newSessionID,
	)
	rec, err := scanContextRotationRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	rec.NewSessionID = newSessionID
	rec.ActualFirstTurnContextTokens = actualFirstTurnContextTokens
	b, err := json.Marshal(rec)
	if err != nil {
		return ChatMessage{}, false, err
	}
	if _, err := tx.Exec(
		`
		UPDATE context_rotations
		SET new_session_id = ?, actual_first_turn_context_tokens = ?
		WHERE id = ?
	`,
		newSessionID, actualFirstTurnContextTokens, rec.ID,
	); err != nil {
		return ChatMessage{}, false, err
	}
	res, err := tx.Exec(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ?`, string(b), rec.DividerMsgUID)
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
	msgRow := tx.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, rec.DividerMsgUID)
	msg, err := scanMessageRow(msgRow)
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
	if s == nil || s.db == nil {
		return 0
	}
	query := func(where string, args ...any) []int {
		rows, err := s.reader().Query(
			`
			SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
			FROM context_rotations
			WHERE actual_first_turn_context_tokens > 0
			  AND reason NOT IN ('auto_compact', 'pebble_compact', 'manual_compact')
			  AND (
				(completed_at != '' AND (old_session_id = '' OR new_session_id = '' OR old_session_id != new_session_id OR reason IN ('model_switched', 'harness_switched', 'cross_host_superseded', 'instructions_updated')))
				OR reason = 'manual'
			  )
			  AND `+where+`
			ORDER BY created_at DESC
			LIMIT 3
		`,
			args...,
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
	b := strings.TrimSpace(botID)
	h := strings.ToLower(strings.TrimSpace(harnessKind))
	var samples []int
	switch {
	case b != "" && h != "":
		samples = query(`bot_id = ? AND LOWER(harness) = ?`, b, h)
		if len(samples) == 0 {
			samples = query(`LOWER(harness) = ?`, h)
		}
	case h != "":
		samples = query(`LOWER(harness) = ?`, h)
	case b != "":
		samples = query(`bot_id = ?`, b)
	default:
		return 0
	}
	if len(samples) == 0 {
		return 0
	}
	sort.Ints(samples)
	if len(samples) == 2 {
		return (samples[0] + samples[1]) / 2
	}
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
			COALESCE(SUM(CASE WHEN o.hit != 0 THEN 1 ELSE 0 END), 0)
		FROM cache_window_observations o
		WHERE `+obsWhere,
		obsArgs...,
	).Scan(
		&summary.CacheEvalCount, &summary.CacheHitCount,
	); err != nil {
		return nil, err
	}
	type missedColdCandidate struct {
		botID         string
		harness       string
		contextTokens int
	}
	var missedCandidates []missedColdCandidate
	missRows, err := s.reader().Query(
		`
		SELECT o.bot_id, o.harness, o.context_tokens
		FROM cache_window_observations o
		LEFT JOIN cache_window_profiles p ON p.profile_key = o.profile_key
		WHERE `+obsWhere+`
		  AND o.hit = 0
		  AND o.context_tokens >= ?
		  AND (p.lower_bound_sec IS NULL OR p.lower_bound_sec <= 0 OR o.idle_sec >= p.lower_bound_sec)
	`,
		append(append([]any(nil), obsArgs...), defaultMissedColdMinContextTokens)...,
	)
	if err != nil {
		return nil, err
	}
	for missRows.Next() {
		var c missedColdCandidate
		if err := missRows.Scan(&c.botID, &c.harness, &c.contextTokens); err != nil {
			_ = missRows.Close()
			return nil, err
		}
		missedCandidates = append(missedCandidates, c)
	}
	if err := missRows.Err(); err != nil {
		_ = missRows.Close()
		return nil, err
	}
	_ = missRows.Close()
	if len(missedCandidates) > 0 {
		type botHarnessKey struct {
			botID   string
			harness string
		}
		baseCache := make(map[botHarnessKey]int, 4)
		for _, c := range missedCandidates {
			k := botHarnessKey{
				botID:   strings.TrimSpace(c.botID),
				harness: strings.ToLower(strings.TrimSpace(c.harness)),
			}
			empiricalBase, ok := baseCache[k]
			if !ok {
				empiricalBase = s.EmpiricalColdStartBaseTokens(k.botID, k.harness)
				baseCache[k] = empiricalBase
			}
			minMissedTokens := max(defaultMissedColdMinContextTokens, int(math.Ceil(float64(empiricalBase)*missedColdRotatableMultiplier)))
			if c.contextTokens >= minMissedTokens {
				summary.MissedColdTurns++
				summary.MissedColdTokens += c.contextTokens
			}
		}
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
	if err := s.aggregateContextCostsAndMisses(botID, cutoff, summary); err != nil {
		return nil, err
	}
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

func (s *Store) aggregateContextCostsAndMisses(botID, cutoff string, summary *ContextStatsSummary) error {
	if s == nil || s.db == nil || summary == nil {
		return nil
	}
	// Load profile estimated TTLs for fallback idle-gap attribution.
	profileTTLByKey := map[string]int{}
	if profRows, err := s.reader().Query(`
		SELECT profile_key, harness, provider, model, estimated_ttl_sec
		FROM cache_window_profiles
		WHERE estimated_ttl_sec > 0
	`); err == nil {
		for profRows.Next() {
			var pKey, h, p, m string
			var ttl int
			if profRows.Scan(&pKey, &h, &p, &m, &ttl) == nil && ttl > 0 {
				if k := strings.TrimSpace(pKey); k != "" && ttl > profileTTLByKey[k] {
					profileTTLByKey[k] = ttl
				}
				canonKey := cachewindow.NormalizeTarget(h, p, m, "").Key()
				if ttl > profileTTLByKey[canonKey] {
					profileTTLByKey[canonKey] = ttl
				}
			}
		}
		_ = profRows.Close()
	}

	// Track sessions created by a rotation or compaction so their first turn is attributed to compaction.
	rotatedSessions := map[string]bool{}
	rotWhere, rotArgs := `created_at >= ? AND new_session_id != '' AND (old_session_id = '' OR old_session_id != new_session_id) AND reason NOT IN ('manual', 'model_switched', 'harness_switched', 'cross_host_superseded', 'instructions_updated')`, []any{cutoff}
	if botID != "" {
		rotWhere += ` AND bot_id = ?`
		rotArgs = append(rotArgs, botID)
	}
	if rotRows, err := s.reader().Query(`SELECT new_session_id FROM context_rotations WHERE `+rotWhere, rotArgs...); err == nil {
		for rotRows.Next() {
			var newSessID string
			if rotRows.Scan(&newSessID) == nil && strings.TrimSpace(newSessID) != "" {
				rotatedSessions[strings.TrimSpace(newSessID)] = true
			}
		}
		_ = rotRows.Close()
	}

	msgWhere, msgArgs := `m.created_at >= ?`, []any{cutoff}
	if botID != "" {
		msgWhere = `m.bot_id = ? AND m.created_at >= ?`
		msgArgs = []any{botID, cutoff}
	}
	rows, err := s.reader().Query(
		`
		SELECT
			m.id,
			m.bot_id,
			m.session_id,
			m.turn,
			m.input_tokens,
			m.output_tokens,
			m.cache_read_tokens,
			m.cache_write_tokens,
			m.context_tokens,
			m.first_step_context_tokens,
			m.cache_hit_rate,
			m.cold_reason,
			m.origin_host,
			m.created_at,
			COALESCE(s.harness, ''),
			COALESCE(s.provider, ''),
			COALESCE(s.model, ''),
			COALESCE(s.last_cache_ttl_sec, 0)
		FROM messages m
		LEFT JOIN sessions s ON s.id = m.session_id
		WHERE `+msgWhere+`
		  AND m.turn > 0
		  AND m.role IN ('assistant', 'internal', 'bot_out', 'agent_reply')
		ORDER BY m.created_at ASC, m.id ASC
	`,
		msgArgs...,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	type sessionTurnKey struct {
		sessionID string
		turn      int
	}
	type turnRow struct {
		id              int64
		botID           string
		sessionID       string
		turn            int
		inputTokens     int
		outputTokens    int
		cacheRead       int64
		cacheWrite      int64
		contextTokens   int
		firstStepTokens int
		rawHitRate      float64
		coldReason      string
		createdAt       string
		harnessName     string
		provider        string
		model           string
		sessionTTLSec   int
		rankBits        uint8
	}
	bestByTurn := make(map[sessionTurnKey]turnRow, 64)
	order := make([]sessionTurnKey, 0, 64)
	for rows.Next() {
		var r turnRow
		var originHost string
		if err := rows.Scan(
			&r.id, &r.botID, &r.sessionID, &r.turn,
			&r.inputTokens, &r.outputTokens, &r.cacheRead, &r.cacheWrite,
			&r.contextTokens, &r.firstStepTokens, &r.rawHitRate, &r.coldReason,
			&originHost, &r.createdAt,
			&r.harnessName, &r.provider, &r.model, &r.sessionTTLSec,
		); err != nil {
			return err
		}
		hasTelemetry := r.rawHitRate > 0 || r.inputTokens > 0 || r.outputTokens > 0 || r.contextTokens > 0 || r.firstStepTokens > 0 || r.cacheRead > 0 || r.cacheWrite > 0
		var rankBits uint8
		if hasTelemetry {
			rankBits |= 4
		}
		if strings.TrimSpace(originHost) != "" {
			rankBits |= 2
		}
		if r.rawHitRate >= 0 {
			rankBits |= 1
		}
		r.rankBits = rankBits
		key := sessionTurnKey{sessionID: r.sessionID, turn: r.turn}
		if prev, exists := bestByTurn[key]; exists {
			if rankBits < prev.rankBits || (rankBits == prev.rankBits && r.id <= prev.id) {
				continue
			}
			bestByTurn[key] = r
			continue
		}
		bestByTurn[key] = r
		order = append(order, key)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	type botPrevState struct {
		sessionID string
		model     string
		provider  string
		createdAt time.Time
		hasTime   bool
	}
	prevByBot := make(map[string]botPrevState, 8)
	seenSession := make(map[string]bool, 16)
	var sumWrite5m, sumWrite1h, sumCacheRead, sumUncachedIn, sumOutput, sumLongSurcharge, sumTotal, sumSavings float64
	var missAttr CacheMissAttribution

	for _, key := range order {
		r := bestByTurn[key]
		ctxTok := r.contextTokens
		if ctxTok <= 0 {
			ctxTok = r.firstStepTokens
		}
		cb := ComputeTurnCostBreakdown(r.model, TurnCostInput{
			InputTokens:      r.inputTokens,
			OutputTokens:     r.outputTokens,
			CacheReadTokens:  int(r.cacheRead),
			CacheWriteTokens: int(r.cacheWrite),
			ContextTokens:    ctxTok,
		})
		sumWrite5m += cb.CacheWrite5mUSD
		sumWrite1h += cb.CacheWrite1hUSD
		sumCacheRead += cb.CacheReadUSD
		sumUncachedIn += cb.UncachedInputUSD
		sumOutput += cb.OutputUSD
		sumLongSurcharge += cb.LongContextSurchargeUSD
		sumTotal += cb.TotalUSD
		sumSavings += cb.EstimatedCacheSavingsUSD

		createdAt, parseErr := time.Parse(time.RFC3339Nano, r.createdAt)
		hasTime := parseErr == nil
		prev, hasPrev := prevByBot[r.botID]
		idleSec := 0
		if hasPrev && hasPrevTime(prev.hasTime, hasTime) {
			if diff := createdAt.Sub(prev.createdAt).Seconds(); diff > 0 {
				idleSec = int(diff)
			}
		}
		effTTL := r.sessionTTLSec
		if effTTL <= 0 {
			canonKey := cachewindow.NormalizeTarget(r.harnessName, r.provider, r.model, "").Key()
			if ttl := profileTTLByKey[canonKey]; ttl > 0 {
				effTTL = ttl
			} else if ttl := profileTTLByKey[cachewindow.ProfileKey(r.harnessName, r.provider, r.model)]; ttl > 0 {
				effTTL = ttl
			} else {
				effTTL = cachewindow.DefaultShortPriorTTLSec
			}
		}
		isFirstInSess := !seenSession[r.sessionID]
		seenSession[r.sessionID] = true
		afterCompaction := isFirstInSess && r.turn == 1 && rotatedSessions[r.sessionID]

		bucket := ClassifyCacheMiss(CacheMissTurnInput{
			ColdReason:       r.coldReason,
			CacheHitRate:     r.rawHitRate,
			CacheReadTokens:  r.cacheRead,
			CacheWriteTokens: r.cacheWrite,
			ContextTokens:    ctxTok,
			IdleSec:          idleSec,
			EffectiveTTLSec:  effTTL,
			Model:            r.model,
			PrevModel:        prev.model,
			Provider:         r.provider,
			PrevProvider:     prev.provider,
			AfterCompaction:  afterCompaction,
			IsFirstTurn:      isFirstInSess && r.turn <= 1,
		})
		switch bucket {
		case "ttl_expired":
			missAttr.TTLExpired++
		case "model_switch":
			missAttr.ModelSwitch++
		case "prefix_drift":
			missAttr.PrefixDrift++
		case "compaction":
			missAttr.Compaction++
		}

		prevByBot[r.botID] = botPrevState{
			sessionID: r.sessionID,
			model:     r.model,
			provider:  r.provider,
			createdAt: createdAt,
			hasTime:   hasTime,
		}
	}

	summary.CacheWrite5mUSD = roundUSD(sumWrite5m)
	summary.CacheWrite1hUSD = roundUSD(sumWrite1h)
	summary.CacheReadUSD = roundUSD(sumCacheRead)
	summary.UncachedInputUSD = roundUSD(sumUncachedIn)
	summary.OutputUSD = roundUSD(sumOutput)
	summary.LongContextSurchargeUSD = roundUSD(sumLongSurcharge)
	summary.TotalUSD = roundUSD(sumTotal)
	summary.EstimatedCacheSavingsUSD = roundUSD(sumSavings)
	if missAttr.total() > 0 {
		summary.CacheMissAttribution = &missAttr
	}
	return nil
}

func hasPrevTime(a, b bool) bool {
	return a && b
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
