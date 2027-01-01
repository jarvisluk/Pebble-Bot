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

func isIntentionalNonRotationDecision(decision string) bool {
	switch strings.TrimSpace(decision) {
	case "skip:insufficient_token_savings",
		"skip:below_min_rotate_tokens",
		"skip:skipped_for_ttl_exploration",
		"skip:auto_rotate_disabled",
		"skip:telemetry_unsupported",
		"skip:warm_rotation_retired",
		"skip:active_session":
		return true
	default:
		return false
	}
}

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
	var idleSec, effTTL, prevCtx, seedMsgs, seedChars, memChars, estSeed, actualFirst, savedTok, warmHitInt, recalledInt int64
	err := scanner.Scan(&rec.ID, &rec.BotID, &rec.OldSessionID, &rec.NewSessionID, &rec.Harness, &rec.Provider, &rec.Model, &rec.Reason, &rec.TTLSource, &idleSec, &effTTL, &rec.HitProb, &prevCtx, &seedMsgs, &seedChars, &memChars, &estSeed, &actualFirst, &savedTok, &warmHitInt, &recalledInt, &rec.DividerMsgUID, &rec.CreatedAt, &rec.CompletedAt)
	rec.IdleSec = int(idleSec)
	rec.EffectiveTTLSec = int(effTTL)
	rec.PrevContextTokens = int(prevCtx)
	rec.SeedMessages = int(seedMsgs)
	rec.SeedChars = int(seedChars)
	rec.MemorySnapshotChars = int(memChars)
	rec.EstSeedTokens = int(estSeed)
	rec.ActualFirstTurnContextTokens = int(actualFirst)
	rec.SavedTokens = int(savedTok)
	rec.WarmHit = decodeWarmHit(int(warmHitInt))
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
func upsertContextRotationFromJSONTx(tx *sql.Tx, dividerMsgUID, rotationJSON string) error {
	rotationJSON = strings.TrimSpace(rotationJSON)
	if rotationJSON == "" {
		return nil
	}
	var rec ContextRotationRecord
	if err := json.Unmarshal([]byte(rotationJSON), &rec); err != nil {
		return nil
	}
	rec.ID = strings.TrimSpace(rec.ID)
	rec.BotID = strings.TrimSpace(rec.BotID)
	if rec.ID == "" || rec.BotID == "" {
		return nil
	}
	if strings.TrimSpace(rec.DividerMsgUID) == "" {
		rec.DividerMsgUID = strings.TrimSpace(dividerMsgUID)
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	recalledInt := zzPick(rec.RecalledAfter, 1, 0)
	_, err := tx.Exec(
		`
		INSERT INTO context_rotations(
			id, bot_id, old_session_id, new_session_id, harness, provider, model, reason, ttl_source,
			idle_sec, effective_ttl_sec, hit_prob, prev_context_tokens, seed_messages,
			seed_chars, memory_snapshot_chars, est_seed_tokens,
			actual_first_turn_context_tokens, saved_tokens, warm_hit, recalled_after, divider_msg_uid,
			created_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			new_session_id = CASE WHEN context_rotations.new_session_id = '' AND excluded.new_session_id != '' THEN excluded.new_session_id ELSE context_rotations.new_session_id END,
			divider_msg_uid = CASE WHEN context_rotations.divider_msg_uid = '' AND excluded.divider_msg_uid != '' THEN excluded.divider_msg_uid ELSE context_rotations.divider_msg_uid END,
			actual_first_turn_context_tokens = CASE WHEN context_rotations.actual_first_turn_context_tokens <= 0 AND excluded.actual_first_turn_context_tokens > 0 THEN excluded.actual_first_turn_context_tokens ELSE context_rotations.actual_first_turn_context_tokens END,
			saved_tokens = CASE WHEN context_rotations.actual_first_turn_context_tokens <= 0 AND excluded.actual_first_turn_context_tokens > 0 THEN excluded.saved_tokens ELSE context_rotations.saved_tokens END,
			completed_at = CASE WHEN context_rotations.completed_at = '' AND excluded.completed_at != '' THEN excluded.completed_at ELSE context_rotations.completed_at END,
			recalled_after = CASE WHEN context_rotations.recalled_after = 0 AND excluded.recalled_after != 0 THEN excluded.recalled_after ELSE context_rotations.recalled_after END
		WHERE
			(context_rotations.new_session_id = '' AND excluded.new_session_id != '') OR
			(context_rotations.divider_msg_uid = '' AND excluded.divider_msg_uid != '') OR
			(context_rotations.actual_first_turn_context_tokens <= 0 AND excluded.actual_first_turn_context_tokens > 0) OR
			(context_rotations.completed_at = '' AND excluded.completed_at != '') OR
			(context_rotations.recalled_after = 0 AND excluded.recalled_after != 0)
	`,
		rec.ID, rec.BotID, rec.OldSessionID, rec.NewSessionID, rec.Harness, rec.Provider, rec.Model, rec.Reason, rec.TTLSource, rec.IdleSec, rec.EffectiveTTLSec, rec.HitProb, rec.PrevContextTokens, rec.SeedMessages, rec.SeedChars, rec.MemorySnapshotChars, rec.EstSeedTokens, rec.ActualFirstTurnContextTokens, rec.SavedTokens, encodeWarmHit(rec.WarmHit), recalledInt, rec.DividerMsgUID, rec.CreatedAt, rec.CompletedAt,
	)
	return err
}
func (s *Store) backfillContextRotationsFromMessages() {
	if s == nil || s.db == nil {
		return
	}
	rows, err := s.db.Query(`SELECT msg_uid, rotation_json FROM messages WHERE role = 'context_rotation' AND rotation_json != ''`)
	if err != nil {
		return
	}
	type item struct{ uid, json string }
	var items []item
	for rows.Next() {
		var it item
		if scanErr := rows.Scan(&it.uid, &it.json); scanErr == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()
	if len(items) == 0 {
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, it := range items {
		if err := upsertContextRotationFromJSONTx(tx, it.uid, it.json); err != nil {
			return
		}
	}
	_ = tx.Commit()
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
	if st := s.getLazyStmt(lazyStmtMarkRecentRotationRecalled); st != nil {
		_, err := st.Exec(botID, sessionID)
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
func completeContextRotationByNewSessionExec(q interface {
	QueryRow(query string, args ...any) *sql.Row
}, newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	if newSessionID = strings.TrimSpace(newSessionID); newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return nil, nil
	}
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)
	row := q.QueryRow(
		`
		UPDATE context_rotations
		SET actual_first_turn_context_tokens = ?,
		    saved_tokens = prev_context_tokens - ?,
		    completed_at = ?
		WHERE id = (
			SELECT id FROM context_rotations
			WHERE new_session_id = ? AND completed_at = ''
			ORDER BY created_at DESC
			LIMIT 1
		)
		RETURNING `+contextRotationSelectCols,
		actualFirstTurnContextTokens, actualFirstTurnContextTokens, completedAt, newSessionID,
	)
	rec, err := scanContextRotationRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &rec, nil
}
func completeContextRotationByNewSessionTx(tx *sql.Tx, newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	return completeContextRotationByNewSessionExec(tx, newSessionID, actualFirstTurnContextTokens)
}
func (s *Store) CompleteContextRotationByNewSession(newSessionID string, actualFirstTurnContextTokens int) (*ContextRotationRecord, error) {
	return completeContextRotationByNewSessionExec(s.db, newSessionID, actualFirstTurnContextTokens)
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
	row := tx.QueryRow(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, string(b), dividerMsgUID)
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
func parseRotationTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, FixedWidthUTCFormat} {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts.UTC(), true
		}
	}
	return time.Time{}, false
}

// FindPendingOrRecentSameSessionRotation checks whether the given (bot, session, reason)
// already has either (a) an uncompleted pending rotation row or (b) a recently created
// rotation row within the dedup window relative to now.
func (s *Store) FindPendingOrRecentSameSessionRotation(botID, sessionID, reason string, within time.Duration, now time.Time) (rec ContextRotationRecord, isPending bool, found bool, err error) {
	botID, sessionID, reason = strings.TrimSpace(botID), strings.TrimSpace(sessionID), strings.TrimSpace(reason)
	if botID == "" || sessionID == "" || reason == "" {
		return ContextRotationRecord{}, false, false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	rows, qErr := s.db.Query(`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE bot_id = ? AND new_session_id = ? AND reason = ?
		ORDER BY created_at DESC
		LIMIT 8
	`, botID, sessionID, reason)
	if qErr != nil {
		return ContextRotationRecord{}, false, false, qErr
	}
	defer rows.Close()
	var recent *ContextRotationRecord
	for rows.Next() {
		r, sErr := scanContextRotationRow(rows)
		if sErr != nil {
			return ContextRotationRecord{}, false, false, sErr
		}
		if r.ActualFirstTurnContextTokens == 0 && strings.TrimSpace(r.CompletedAt) == "" {
			return r, true, true, nil
		}
		if recent == nil && within > 0 {
			if ts, ok := parseRotationTimestamp(r.CreatedAt); ok {
				age := now.Sub(ts)
				if age >= -time.Minute && age <= within {
					cp := r
					recent = &cp
				}
			}
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return ContextRotationRecord{}, false, false, rErr
	}
	if recent != nil {
		return *recent, false, true, nil
	}
	return ContextRotationRecord{}, false, false, nil
}

// BackfillRotationByIDAndDivider atomically backfills one specific pending
// rotation row by its ID (e.g. a pre-turn cross_host_superseded / model_switched
// record owned by the completing turn) and updates its divider message.
func (s *Store) BackfillRotationByIDAndDivider(rotationID, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	rotationID, newSessionID = strings.TrimSpace(rotationID), strings.TrimSpace(newSessionID)
	if rotationID == "" || newSessionID == "" || actualFirstTurnContextTokens <= 0 {
		return ChatMessage{}, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatMessage{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE id = ?
		  AND actual_first_turn_context_tokens = 0 AND completed_at = ''
		LIMIT 1
	`, rotationID)
	rec, err := scanContextRotationRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	if rec.NewSessionID != "" && rec.NewSessionID != newSessionID {
		return ChatMessage{}, false, nil
	}
	return s.completeBackfillRotationTx(tx, rec, newSessionID, actualFirstTurnContextTokens)
}

func (s *Store) BackfillPendingManualRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	return s.backfillPendingRotationAndDivider(botID, newSessionID, actualFirstTurnContextTokens, []string{"manual"}, nil, time.Time{})
}
func (s *Store) BackfillPendingRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	return s.BackfillPendingRotationAndDividerForTurn(botID, newSessionID, actualFirstTurnContextTokens, time.Time{}, true)
}

// BackfillPendingRotationAndDividerForTurn reconciles an eligible pending
// rotation for the completing turn while guarding against concurrent turns:
//   - when allowCrossHost is false, pending cross_host_superseded rows are
//     excluded so unrelated warm turns never corrupt a handoff divider's saved_tokens;
//   - when turnStart is non-zero, any pending rotation created strictly after
//     turnStart is skipped so an earlier concurrent turn never steals a later turn's rotation.
func (s *Store) BackfillPendingRotationAndDividerForTurn(botID, newSessionID string, actualFirstTurnContextTokens int, turnStart time.Time, allowCrossHost bool) (ChatMessage, bool, error) {
	sameSessionReasons := []string{"auto_compact", "model_switched", "harness_switched"}
	if allowCrossHost {
		sameSessionReasons = append(sameSessionReasons, "cross_host_superseded")
	}
	return s.backfillPendingRotationAndDivider(
		botID,
		newSessionID,
		actualFirstTurnContextTokens,
		[]string{"manual", "checkpoint_session", "pebble_compact"},
		sameSessionReasons,
		turnStart,
	)
}

func (s *Store) backfillPendingRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int, crossSessionReasons, sameSessionReasons []string, turnStart time.Time) (ChatMessage, bool, error) {
	botID, newSessionID = strings.TrimSpace(botID), strings.TrimSpace(newSessionID)
	if botID == "" || newSessionID == "" || actualFirstTurnContextTokens <= 0 || (len(crossSessionReasons) == 0 && len(sameSessionReasons) == 0) {
		return ChatMessage{}, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatMessage{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var branches []string
	queryArgs := make([]any, 0, len(crossSessionReasons)+len(sameSessionReasons)+3)
	queryArgs = append(queryArgs, botID)
	if len(sameSessionReasons) > 0 {
		placeholders := make([]string, len(sameSessionReasons))
		for i, r := range sameSessionReasons {
			placeholders[i] = "?"
			queryArgs = append(queryArgs, r)
		}
		queryArgs = append(queryArgs, newSessionID)
		branches = append(branches, `(reason IN (`+strings.Join(placeholders, ", ")+`) AND new_session_id = ?)`)
	}
	if len(crossSessionReasons) > 0 {
		placeholders := make([]string, len(crossSessionReasons))
		for i, r := range crossSessionReasons {
			placeholders[i] = "?"
			queryArgs = append(queryArgs, r)
		}
		queryArgs = append(queryArgs, newSessionID)
		branches = append(branches, `(reason IN (`+strings.Join(placeholders, ", ")+`) AND new_session_id = '' AND (old_session_id = '' OR old_session_id != ?))`)
	}
	rows, err := tx.Query(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE bot_id = ?
		  AND actual_first_turn_context_tokens = 0 AND completed_at = ''
		  AND (`+strings.Join(branches, " OR ")+`)
		ORDER BY created_at DESC
		LIMIT 8
	`,
		queryArgs...,
	)
	if err != nil {
		return ChatMessage{}, false, err
	}
	var (
		matched ContextRotationRecord
		hasMatch bool
	)
	turnStartUTC := turnStart.UTC()
	for rows.Next() {
		cand, sErr := scanContextRotationRow(rows)
		if sErr != nil {
			_ = rows.Close()
			return ChatMessage{}, false, sErr
		}
		if !turnStart.IsZero() {
			if createdAt, ok := parseRotationTimestamp(cand.CreatedAt); ok && createdAt.After(turnStartUTC) {
				continue
			}
		}
		matched = cand
		hasMatch = true
		break
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return ChatMessage{}, false, rErr
	}
	_ = rows.Close()
	if !hasMatch {
		return ChatMessage{}, false, nil
	}
	return s.completeBackfillRotationTx(tx, matched, newSessionID, actualFirstTurnContextTokens)
}

func (s *Store) completeBackfillRotationTx(tx *sql.Tx, rec ContextRotationRecord, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	rec.NewSessionID = newSessionID
	rec.ActualFirstTurnContextTokens = actualFirstTurnContextTokens
	if rec.Reason != "manual" {
		if rec.PrevContextTokens > 0 {
			rec.SavedTokens = rec.PrevContextTokens - actualFirstTurnContextTokens
		}
		rec.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if _, err := tx.Exec(
		`
		UPDATE context_rotations
		SET new_session_id = ?, actual_first_turn_context_tokens = ?, saved_tokens = ?, completed_at = ?
		WHERE id = ?
	`,
		rec.NewSessionID, rec.ActualFirstTurnContextTokens, rec.SavedTokens, rec.CompletedAt, rec.ID,
	); err != nil {
		return ChatMessage{}, false, err
	}
	dividerUID := strings.TrimSpace(rec.DividerMsgUID)
	if dividerUID == "" {
		if err := tx.Commit(); err != nil {
			return ChatMessage{}, false, err
		}
		return ChatMessage{}, false, nil
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return ChatMessage{}, false, err
	}
	msgRow := tx.QueryRow(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, string(b), dividerUID)
	msg, err := scanMessageRow(msgRow)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			if cErr := tx.Commit(); cErr != nil {
				return ChatMessage{}, false, cErr
			}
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

const (
	ColdStartNoisyPromptMaxRunes = 6000
	ColdStartMediaTokenEstimate  = 1000
)

// EstimateMixedTextTokens approximates prompt tokens for mixed ASCII/CJK text
// (ASCII/3.6 + non-ASCII*0.8, aligned with hub.estimateTextTokens).
func EstimateMixedTextTokens(s string) int {
	if s == "" {
		return 0
	}
	var ascii, nonASCII int
	for _, r := range s {
		if r < 0x80 {
			ascii++
		} else {
			nonASCII++
		}
	}
	return int(math.Round(float64(ascii)/3.6 + float64(nonASCII)*0.8))
}

func countMediaJSONItems(raw string) int {
	t := strings.TrimSpace(raw)
	if t == "" || t == "[]" {
		return 0
	}
	if len(t) >= 2 && t[0] == '[' && t[len(t)-1] == ']' {
		count := 0
		depth := 0
		inStr := false
		escaped := false
		hasToken := false
		valid := true
		for i := 1; i < len(t)-1; i++ {
			c := t[i]
			if inStr {
				if escaped {
					escaped = false
				} else if c == '\\' {
					escaped = true
				} else if c == '"' {
					inStr = false
				}
				continue
			}
			switch c {
			case ' ', '\t', '\r', '\n':
				continue
			case '"':
				inStr = true
				hasToken = true
			case '{', '[':
				depth++
				hasToken = true
			case '}', ']':
				depth--
				if depth < 0 {
					valid = false
				}
			case ',':
				if depth == 0 {
					if !hasToken {
						valid = false
					} else {
						count++
						hasToken = false
					}
				}
			default:
				hasToken = true
			}
			if !valid {
				break
			}
		}
		if valid && !inStr && depth == 0 {
			if hasToken {
				return count + 1
			}
			if count == 0 {
				return 0
			}
		}
	}
	var arr []json.RawMessage
	if json.Unmarshal([]byte(t), &arr) != nil {
		return 0
	}
	return len(arr)
}

// estimateColdStartVarTokens converts persisted seed/memory character counts
// into an approximate token count (~1/3 tok/char for typical mixed prose).
func estimateColdStartVarTokens(seedChars, memChars int) int {
	total := seedChars + memChars
	if total <= 0 {
		return 0
	}
	return total / 3
}

// EmpiricalColdStartBaseTokens estimates the fixed cold-start base prompt
// tokens for a (bot, harness) pair directly from turn_telemetry via partial
// index idx_turn_telemetry_cold_base with zero lookups to messages.
func (s *Store) EmpiricalColdStartBaseTokens(botID, harnessKind string) int {
	if s == nil || s.db == nil {
		return 0
	}
	queryTelemetry := func(where string, args ...any) []int {
		rows, err := s.reader().Query(
			`
			SELECT first_step_context_tokens, prompt_var_est_tokens, prompt_noisy, cold_reason
			FROM turn_telemetry
			WHERE turn = 1
			  AND first_step_context_tokens > 0
			  AND cold_reason NOT IN ('auto_compact', 'auto_compacted', 'pebble_compact', 'manual_compact', 'provider_ttl_expired', 'implicit_cache_miss')
			  AND `+where+`
			ORDER BY created_at DESC
			LIMIT 6
		`,
			args...,
		)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var cleanVals, noisyVals []int
		var cleanConfirmed, noisyConfirmed bool
		for rows.Next() {
			var firstStep, promptVarEst, promptNoisy int
			var coldReason string
			if rows.Scan(&firstStep, &promptVarEst, &promptNoisy, &coldReason) != nil || firstStep <= 0 {
				continue
			}
			base := firstStep - promptVarEst
			if base < 1000 {
				base = firstStep / 2
			}
			if base > 0 {
				confirmed := NormalizeColdReason(coldReason) != ColdReasonNewSession
				if promptNoisy != 0 {
					if len(noisyVals) < 3 {
						noisyVals = append(noisyVals, base)
						if confirmed {
							noisyConfirmed = true
						}
					}
				} else if len(cleanVals) < 3 {
					cleanVals = append(cleanVals, base)
					if confirmed {
						cleanConfirmed = true
					}
				}
			}
			if len(cleanVals) >= 3 {
				break
			}
		}
		if len(cleanVals) > 0 {
			if len(cleanVals) == 1 && !cleanConfirmed {
				return nil
			}
			return cleanVals
		}
		if len(noisyVals) == 1 && !noisyConfirmed {
			return nil
		}
		return noisyVals
	}
	queryRotations := func(where string, args ...any) []int {
		rows, err := s.reader().Query(
			`
			SELECT actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
			FROM context_rotations
			WHERE actual_first_turn_context_tokens > 0
			  AND reason NOT IN ('auto_compact', 'pebble_compact', 'manual_compact')
			  AND NOT (reason = 'checkpoint_session' AND new_session_id = '')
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
			if rows.Scan(&actual, &seedChars, &memChars) != nil || actual <= 0 {
				continue
			}
			base := actual - estimateColdStartVarTokens(seedChars, memChars)
			if base < 1000 {
				base = actual / 2
			}
			if base > 0 {
				vals = append(vals, base)
			}
		}
		return vals
	}
	b := strings.TrimSpace(botID)
	h := strings.ToLower(strings.TrimSpace(harnessKind))
	var samples []int
	switch {
	case b != "" && h != "":
		samples = queryTelemetry(`harness = ? AND bot_id = ?`, h, b)
		if len(samples) == 0 {
			samples = queryRotations(`bot_id = ? AND LOWER(harness) = ?`, b, h)
		}
		if len(samples) == 0 {
			samples = queryTelemetry(`harness = ?`, h)
		}
		if len(samples) == 0 {
			samples = queryRotations(`LOWER(harness) = ?`, h)
		}
	case h != "":
		samples = queryTelemetry(`harness = ?`, h)
		if len(samples) == 0 {
			samples = queryRotations(`LOWER(harness) = ?`, h)
		}
	case b != "":
		samples = queryTelemetry(`bot_id = ?`, b)
		if len(samples) == 0 {
			samples = queryRotations(`bot_id = ?`, b)
		}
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

const (
	contextRotationsAggCols = `
		COUNT(*),
		COALESCE(SUM(CASE WHEN completed_at != '' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN completed_at != '' THEN actual_first_turn_context_tokens ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN completed_at != '' THEN saved_tokens ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN completed_at != '' THEN prev_context_tokens ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN completed_at != '' AND saved_tokens <= 0 AND TRIM(reason) NOT IN ('manual', 'model_switched', 'harness_switched', 'cross_host_superseded', 'instructions_updated') THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN warm_hit >= 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN warm_hit = 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN recalled_after != 0 THEN 1 ELSE 0 END), 0)
	`
	contextRotationsAggAllSQL = `SELECT ` + contextRotationsAggCols + ` FROM context_rotations WHERE created_at >= ?`
	contextRotationsAggBotSQL = `SELECT ` + contextRotationsAggCols + ` FROM context_rotations WHERE bot_id = ? AND created_at >= ?`

	contextRotationsRecentAllSQL = `SELECT ` + contextRotationSelectCols + ` FROM context_rotations WHERE created_at >= ? ORDER BY created_at DESC LIMIT ?`
	contextRotationsRecentBotSQL = `SELECT ` + contextRotationSelectCols + ` FROM context_rotations WHERE bot_id = ? AND created_at >= ? ORDER BY created_at DESC LIMIT ?`

	contextRotationsNarrowCols = `
		new_session_id,
		CASE WHEN old_session_id = '' OR old_session_id != new_session_id THEN 1 ELSE 0 END,
		harness, provider, model,
		CASE WHEN reason IN ('cache_expired', 'cost_optimal_uncertain_zone') THEN 1 ELSE 0 END,
		CASE WHEN TRIM(reason) IN ('manual', 'model_switched', 'harness_switched', 'cross_host_superseded', 'instructions_updated') THEN 1 ELSE 0 END,
		CASE WHEN reason != 'auto_compact' AND NOT (reason IN ('checkpoint_session', 'pebble_compact') AND new_session_id = '') THEN 1 ELSE 0 END,
		idle_sec, actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars,
		CASE WHEN completed_at != '' THEN 1 ELSE 0 END
	`
	contextRotationsNarrowAllSQL = `SELECT ` + contextRotationsNarrowCols + ` FROM context_rotations WHERE created_at >= ? ORDER BY created_at DESC`
	contextRotationsNarrowBotSQL = `SELECT ` + contextRotationsNarrowCols + ` FROM context_rotations WHERE bot_id = ? AND created_at >= ? ORDER BY created_at DESC`

	turnTelemetryStatsCols = `
		session_id, turn, bot_id, harness, provider, model,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		context_tokens, first_step_context_tokens, cache_hit_rate,
		passive_hit, idle_sec, effective_ttl_sec,
		CASE WHEN passive_hit = 0 AND TRIM(rotate_decision) IN (
			'skip:insufficient_token_savings',
			'skip:below_min_rotate_tokens',
			'skip:skipped_for_ttl_exploration',
			'skip:auto_rotate_disabled',
			'skip:telemetry_unsupported',
			'skip:warm_rotation_retired',
			'skip:active_session'
		) THEN 1 ELSE 0 END,
		cold_reason, has_tools, duration_ms, created_at
	`
	turnTelemetryStatsAllSQL = `SELECT ` + turnTelemetryStatsCols + ` FROM turn_telemetry WHERE created_at >= ? ORDER BY created_at ASC, session_id ASC, turn ASC`
	turnTelemetryStatsBotSQL = `SELECT ` + turnTelemetryStatsCols + ` FROM turn_telemetry WHERE bot_id = ? AND created_at >= ? ORDER BY created_at ASC, session_id ASC, turn ASC`
)

func (s *Store) queryReadStmt(slot lazyStmtSlot, fallbackSQL string, args ...any) (*sql.Rows, error) {
	if st := s.getLazyStmt(slot); st != nil {
		return st.Query(args...)
	}
	return s.reader().Query(fallbackSQL, args...)
}

func (s *Store) queryRowReadStmt(slot lazyStmtSlot, fallbackSQL string, args ...any) *sql.Row {
	if st := s.getLazyStmt(slot); st != nil {
		return st.QueryRow(args...)
	}
	return s.reader().QueryRow(fallbackSQL, args...)
}

func (s *Store) GetContextStats(botID string, days, limit int) (*ContextStatsSummary, error) {
	zzIf(days <= 0, func() { days = 30 })
	zzIf(limit <= 0, func() { limit = 20 })
	limit, botID = min(limit, 200), strings.TrimSpace(botID)
	cutoff := formatFixedUTC(time.Now().UTC().AddDate(0, 0, -days))
	summary := &ContextStatsSummary{
		Days:               days,
		BotID:              botID,
		HarnessEvaluations: []HarnessCacheEval{},
		Diagnostics:        []ContextRotationDiagnostic{},
		RecentRotations:    make([]ContextRotationRecord, 0, min(limit, 32)),
	}

	// 1. Load precomputed profile bounds & TTLs once (0 SQL queries & 0 map allocs on cache hit).
	var lowerByKey, profileTTLByKey map[string]int
	if profSnap, err := s.loadCacheWindowProfilesSnapshot(); err == nil {
		lowerByKey = profSnap.lowerByKey
		profileTTLByKey = profSnap.profileTTLByKey
	}

	type hpmKey struct{ harness, provider, model string }
	resolvedLB := make(map[hpmKey]int, len(lowerByKey))
	lookupLowerBound := func(harnessName, provider, model string) int {
		if len(lowerByKey) == 0 {
			return 0
		}
		k := hpmKey{harness: harnessName, provider: provider, model: model}
		if lb, cached := resolvedLB[k]; cached {
			return lb
		}
		canonKey := cachewindow.NormalizeTarget(harnessName, provider, model, "").Key()
		lb, ok := lowerByKey[canonKey]
		if !ok {
			lb = lowerByKey[cachewindow.ProfileKey(harnessName, provider, model)]
		}
		resolvedLB[k] = lb
		return lb
	}

	// 2a. Push scalar rotation aggregates to SQLite (returns 1 row, 9 int64 cols).
	var (
		rotCount, compCount, sumActualFirst, sumSaved, sumPrevComp int64
		negSavings, warmAction, warmTooLate, recallCount           int64
	)
	var aggRow *sql.Row
	if botID != "" {
		aggRow = s.queryRowReadStmt(lazyStmtContextRotationsAggBot, contextRotationsAggBotSQL, botID, cutoff)
	} else {
		aggRow = s.queryRowReadStmt(lazyStmtContextRotationsAggAll, contextRotationsAggAllSQL, cutoff)
	}
	if err := aggRow.Scan(
		&rotCount, &compCount, &sumActualFirst, &sumSaved, &sumPrevComp,
		&negSavings, &warmAction, &warmTooLate, &recallCount,
	); err != nil {
		return nil, err
	}
	summary.RotationCount = int(rotCount)
	summary.CompletedRotationCount = int(compCount)
	summary.TotalSavedTokens = int(sumSaved)
	summary.NegativeSavingsCount = int(negSavings)
	summary.WarmActionCount = int(warmAction)
	summary.WarmTooLateCount = int(warmTooLate)
	summary.PostRotationRecallCount = int(recallCount)
	sumActualFirstTurn := int(sumActualFirst)
	sumPrevCompleted := int(sumPrevComp)

	rotFirstBySession := map[string]int{}
	var rotSamples []harnessEvalRotSample
	baseByHarness := map[string][]int{}
	rotatedSessions := map[string]bool{}

	if rotCount > 0 {
		// 2b. Fetch only the top `limit` rows for RecentRotations.
		var recRows *sql.Rows
		var err error
		if botID != "" {
			recRows, err = s.queryReadStmt(lazyStmtContextRotationsRecentBot, contextRotationsRecentBotSQL, botID, cutoff, limit)
		} else {
			recRows, err = s.queryReadStmt(lazyStmtContextRotationsRecentAll, contextRotationsRecentAllSQL, cutoff, limit)
		}
		if err != nil {
			return nil, err
		}
		var (
			rec                                                                                            ContextRotationRecord
			rrIdle, rrEffTTL, rrPrevCtx, rrSeedMsgs, rrSeedChars, rrMemChars, rrEstSeed, rrActual, rrSaved int64
			rrWarmHit, rrRecalled                                                                          int64
		)
		recScanArgs := []any{
			&rec.ID, &rec.BotID, &rec.OldSessionID, &rec.NewSessionID,
			&rec.Harness, &rec.Provider, &rec.Model, &rec.Reason, &rec.TTLSource,
			&rrIdle, &rrEffTTL, &rec.HitProb, &rrPrevCtx, &rrSeedMsgs, &rrSeedChars, &rrMemChars, &rrEstSeed,
			&rrActual, &rrSaved, &rrWarmHit, &rrRecalled, &rec.DividerMsgUID, &rec.CreatedAt, &rec.CompletedAt,
		}
		for recRows.Next() {
			if scanErr := recRows.Scan(recScanArgs...); scanErr != nil {
				_ = recRows.Close()
				return nil, scanErr
			}
			rec.IdleSec = int(rrIdle)
			rec.EffectiveTTLSec = int(rrEffTTL)
			rec.PrevContextTokens = int(rrPrevCtx)
			rec.SeedMessages = int(rrSeedMsgs)
			rec.SeedChars = int(rrSeedChars)
			rec.MemorySnapshotChars = int(rrMemChars)
			rec.EstSeedTokens = int(rrEstSeed)
			rec.ActualFirstTurnContextTokens = int(rrActual)
			rec.SavedTokens = int(rrSaved)
			rec.WarmHit = decodeWarmHit(int(rrWarmHit))
			rec.RecalledAfter = rrRecalled != 0
			summary.RecentRotations = append(summary.RecentRotations, rec)
		}
		if err := recRows.Err(); err != nil {
			_ = recRows.Close()
			return nil, err
		}
		_ = recRows.Close()

		// 2c. Narrow scan of context_rotations (reason/completed_at/old_session_id pushed to SQL flags).
		var rotRows *sql.Rows
		if botID != "" {
			rotRows, err = s.queryReadStmt(lazyStmtContextRotationsNarrowBot, contextRotationsNarrowBotSQL, botID, cutoff)
		} else {
			rotRows, err = s.queryReadStmt(lazyStmtContextRotationsNarrowAll, contextRotationsNarrowAllSQL, cutoff)
		}
		if err != nil {
			return nil, err
		}
		var (
			rNewSess, rHarness, rProvider, rModel                  string
			rOldDiff, rPremReason, rIsForced, rEligibleSample      int64
			rIdleSec, rActualFirst, rSeedChars, rMemChars, rIsComp int64
		)
		rotScanArgs := []any{
			&rNewSess, &rOldDiff, &rHarness, &rProvider, &rModel,
			&rPremReason, &rIsForced, &rEligibleSample,
			&rIdleSec, &rActualFirst, &rSeedChars, &rMemChars, &rIsComp,
		}
		for rotRows.Next() {
			if err := rotRows.Scan(rotScanArgs...); err != nil {
				_ = rotRows.Close()
				return nil, err
			}
			if len(lowerByKey) > 0 && rIdleSec > 0 && rPremReason != 0 {
				if lb := lookupLowerBound(rHarness, rProvider, rModel); lb > int(rIdleSec) {
					summary.PrematureRotationCount++
				}
			}
			if rIsComp != 0 && rActualFirst > 0 && rEligibleSample != 0 && rHarness != "" {
				if hk := strings.ToLower(strings.TrimSpace(rHarness)); hk != "" {
					actual := int(rActualFirst)
					if rNewSess != "" {
						if _, exists := rotFirstBySession[rNewSess]; !exists {
							rotFirstBySession[rNewSess] = actual
						}
					}
					rotSamples = append(rotSamples, harnessEvalRotSample{
						harnessName: hk,
						newSessID:   rNewSess,
						actual:      actual,
					})
					varEst := estimateColdStartVarTokens(int(rSeedChars), int(rMemChars))
					base := actual - varEst
					if base < 1000 {
						base = actual / 2
					}
					if base > 0 {
						baseByHarness[hk] = append(baseByHarness[hk], base)
					}
				}
			}
			if rNewSess != "" && rOldDiff != 0 && rIsForced == 0 {
				if ns := strings.TrimSpace(rNewSess); ns != "" {
					rotatedSessions[ns] = true
				}
			}
		}
		if err := rotRows.Err(); err != nil {
			_ = rotRows.Close()
			return nil, err
		}
		_ = rotRows.Close()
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

	// 3. Single sequential index-ordered narrow scan of turn_telemetry produces
	// global cache hit rate, missed cold turns, per-harness evaluations,
	// itemized USD cost breakdown, and cache miss attribution in one pass.
	var telRows *sql.Rows
	var err error
	if botID != "" {
		telRows, err = s.queryReadStmt(lazyStmtTurnTelemetryStatsBot, turnTelemetryStatsBotSQL, botID, cutoff)
	} else {
		telRows, err = s.queryReadStmt(lazyStmtTurnTelemetryStatsAll, turnTelemetryStatsAllSQL, cutoff)
	}
	if err != nil {
		return nil, err
	}

	type botHarnessKey struct{ botID, harness string }
	type botPrevState struct {
		sessionID string
		model     string
		provider  string
		createdAt time.Time
		hasTime   bool
	}
	type missedCandidate struct {
		botID   string
		harness string
		missTok int
	}

	evalAgg := newHarnessEvalAggregator(rotFirstBySession, baseByHarness)
	ttlByTriple := make(map[hpmKey]int, 8)
	prevByBot := make(map[string]botPrevState, 8)
	seenSession := make(map[string]bool, 16)
	var missedCandidates []missedCandidate
	var globalEvalCount int
	var globalHitSum float64
	var sumWrite5m, sumWrite1h, sumCacheRead, sumUncachedIn, sumOutput, sumLongSurcharge, sumTotal, sumSavings float64
	var missAttr CacheMissAttribution

	var (
		tSess, tBot, tHarness, tProvider, tModel, tColdReason, tCreatedAt      string
		tTurn, tInTok, tOutTok, tCacheRead, tCacheWrite, tCacheWrite1h         int64
		tCtxTok, tFirstStepTok, tPassiveHit, tIdleSec, tEffTTL, tIntentional   int64
		tHasTools, tDurationMs                                                 int64
		tCacheHitRate                                                          float64
	)
	telScanArgs := []any{
		&tSess, &tTurn, &tBot, &tHarness, &tProvider, &tModel,
		&tInTok, &tOutTok, &tCacheRead, &tCacheWrite, &tCacheWrite1h,
		&tCtxTok, &tFirstStepTok, &tCacheHitRate,
		&tPassiveHit, &tIdleSec, &tEffTTL, &tIntentional,
		&tColdReason, &tHasTools, &tDurationMs, &tCreatedAt,
	}

	for telRows.Next() {
		if scanErr := telRows.Scan(telScanArgs...); scanErr != nil {
			_ = telRows.Close()
			return nil, scanErr
		}
		r := TurnTelemetryRow{
			SessionID:              tSess,
			Turn:                   int(tTurn),
			BotID:                  tBot,
			Harness:                tHarness,
			Provider:               tProvider,
			Model:                  tModel,
			InputTokens:            int(tInTok),
			OutputTokens:           int(tOutTok),
			CacheReadTokens:        tCacheRead,
			CacheWriteTokens:       tCacheWrite,
			CacheWrite1hTokens:     tCacheWrite1h,
			ContextTokens:          int(tCtxTok),
			FirstStepContextTokens: int(tFirstStepTok),
			CacheHitRate:           tCacheHitRate,
			PassiveHit:             int(tPassiveHit),
			IdleSec:                int(tIdleSec),
			EffectiveTTLSec:        int(tEffTTL),
			ColdReason:             ColdReason(strings.TrimSpace(tColdReason)),
			HasTools:               tHasTools != 0,
			DurationMs:             tDurationMs,
		}
		warmEvaluated, warmRate := evalAgg.addTurn(r)
		if r.PassiveHit >= 0 {
			globalEvalCount++
			if r.PassiveHit != 0 {
				globalHitSum += 1.0
			} else if tIntentional == 0 {
				missTok := r.FirstStepContextTokens
				if missTok <= 0 {
					missTok = r.ContextTokens
				}
				if missTok >= defaultMissedColdMinContextTokens {
					lb := lookupLowerBound(r.Harness, r.Provider, r.Model)
					if lb <= 0 || r.IdleSec >= lb {
						missedCandidates = append(missedCandidates, missedCandidate{
							botID:   strings.TrimSpace(r.BotID),
							harness: strings.ToLower(strings.TrimSpace(r.Harness)),
							missTok: missTok,
						})
					}
				}
			}
		} else if warmEvaluated {
			globalEvalCount++
			globalHitSum += warmRate
		}

		// Orphan legacy passive observations (turn <= 0) only contribute to
		// passive hit rate and missed cold turns.
		if r.Turn <= 0 {
			continue
		}

		ctxTok := r.ContextTokens
		if ctxTok <= 0 {
			ctxTok = r.FirstStepContextTokens
		}
		cb := ComputeTurnCostBreakdown(r.Model, TurnCostInput{
			InputTokens:        r.InputTokens,
			OutputTokens:       r.OutputTokens,
			CacheReadTokens:    int(r.CacheReadTokens),
			CacheWriteTokens:   int(r.CacheWriteTokens),
			CacheWrite1hTokens: int(r.CacheWrite1hTokens),
			ContextTokens:      ctxTok,
		})
		sumWrite5m += cb.CacheWrite5mUSD
		sumWrite1h += cb.CacheWrite1hUSD
		sumCacheRead += cb.CacheReadUSD
		sumUncachedIn += cb.UncachedInputUSD
		sumOutput += cb.OutputUSD
		sumLongSurcharge += cb.LongContextSurchargeUSD
		sumTotal += cb.TotalUSD
		sumSavings += cb.EstimatedCacheSavingsUSD

		createdAt, hasTime := parseFixedUTC(tCreatedAt)
		if !hasTime {
			var parseErr error
			createdAt, parseErr = time.Parse(time.RFC3339Nano, tCreatedAt)
			hasTime = parseErr == nil
		}
		prev, hasPrev := prevByBot[r.BotID]
		idleSec := r.IdleSec
		if idleSec < 0 {
			idleSec = 0
			if hasPrev && prev.hasTime && hasTime {
				if diff := createdAt.Sub(prev.createdAt).Seconds(); diff > 0 {
					idleSec = int(diff)
				}
			}
		}
		effTTL := r.EffectiveTTLSec
		if effTTL <= 0 {
			tk := hpmKey{harness: r.Harness, provider: r.Provider, model: r.Model}
			if cached, ok := ttlByTriple[tk]; ok {
				effTTL = cached
			} else {
				canonKey := cachewindow.NormalizeTarget(r.Harness, r.Provider, r.Model, "").Key()
				if ttl := profileTTLByKey[canonKey]; ttl > 0 {
					effTTL = ttl
				} else if ttl := profileTTLByKey[cachewindow.ProfileKey(r.Harness, r.Provider, r.Model)]; ttl > 0 {
					effTTL = ttl
				} else {
					effTTL = cachewindow.DefaultShortPriorTTLSec
				}
				ttlByTriple[tk] = effTTL
			}
		}
		isFirstInSess := !seenSession[r.SessionID]
		seenSession[r.SessionID] = true
		afterCompaction := isFirstInSess && r.Turn == 1 && rotatedSessions[r.SessionID]

		switch ClassifyCacheMiss(CacheMissTurnInput{
			ColdReason:       string(r.ColdReason),
			CacheHitRate:     r.CacheHitRate,
			CacheReadTokens:  r.CacheReadTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			ContextTokens:    ctxTok,
			IdleSec:          idleSec,
			EffectiveTTLSec:  effTTL,
			Model:            r.Model,
			PrevModel:        prev.model,
			Provider:         r.Provider,
			PrevProvider:     prev.provider,
			AfterCompaction:  afterCompaction,
			IsFirstTurn:      isFirstInSess && r.Turn <= 1,
		}) {
		case "ttl_expired":
			missAttr.TTLExpired++
		case "model_switch":
			missAttr.ModelSwitch++
		case "prefix_drift":
			missAttr.PrefixDrift++
		case "compaction":
			missAttr.Compaction++
		}

		prevByBot[r.BotID] = botPrevState{
			sessionID: r.SessionID,
			model:     r.Model,
			provider:  r.Provider,
			createdAt: createdAt,
			hasTime:   hasTime,
		}
	}
	if err := telRows.Err(); err != nil {
		_ = telRows.Close()
		return nil, err
	}
	_ = telRows.Close()

	if len(missedCandidates) > 0 {
		baseCache := make(map[botHarnessKey]int, 4)
		for _, c := range missedCandidates {
			k := botHarnessKey{botID: c.botID, harness: c.harness}
			empiricalBase, ok := baseCache[k]
			if !ok {
				empiricalBase = s.EmpiricalColdStartBaseTokens(k.botID, k.harness)
				baseCache[k] = empiricalBase
			}
			minMissedTokens := max(defaultMissedColdMinContextTokens, int(math.Ceil(float64(empiricalBase)*missedColdRotatableMultiplier)))
			if c.missTok >= minMissedTokens {
				summary.MissedColdTurns++
				summary.MissedColdTokens += c.missTok
			}
		}
	}

	if globalEvalCount > 0 {
		summary.CacheEvalCount = globalEvalCount
		summary.CacheHitCount = int(math.Round(globalHitSum))
		summary.TotalCacheHitRate = math.Round(globalHitSum/float64(globalEvalCount)*10000) / 10000
	}
	summary.HarnessEvaluations = evalAgg.finalize(rotSamples)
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
	summary.Diagnostics = buildContextRotationDiagnostics(summary)
	return summary, nil
}
func isForcedColdResetReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "manual", "model_switched", "harness_switched", "cross_host_superseded", "instructions_updated":
		return true
	default:
		return false
	}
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
