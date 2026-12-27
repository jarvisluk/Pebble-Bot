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
	"unicode"
	"unicode/utf8"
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
	return s.backfillPendingRotationAndDivider(botID, newSessionID, actualFirstTurnContextTokens, []string{"manual"}, nil)
}
func (s *Store) BackfillPendingRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int) (ChatMessage, bool, error) {
	return s.backfillPendingRotationAndDivider(
		botID,
		newSessionID,
		actualFirstTurnContextTokens,
		[]string{"manual", "checkpoint_session", "pebble_compact"},
		[]string{"auto_compact", "model_switched", "cross_host_superseded"},
	)
}
func (s *Store) backfillPendingRotationAndDivider(botID, newSessionID string, actualFirstTurnContextTokens int, crossSessionReasons, sameSessionReasons []string) (ChatMessage, bool, error) {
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
	row := tx.QueryRow(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE bot_id = ?
		  AND actual_first_turn_context_tokens = 0 AND completed_at = ''
		  AND (`+strings.Join(branches, " OR ")+`)
		ORDER BY created_at DESC
		LIMIT 1
	`,
		queryArgs...,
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
	res, err := tx.Exec(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ?`, string(b), dividerUID)
	if err != nil {
		return ChatMessage{}, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ChatMessage{}, false, err
	}
	if affected == 0 {
		if err := tx.Commit(); err != nil {
			return ChatMessage{}, false, err
		}
		return ChatMessage{}, false, nil
	}
	msgRow := tx.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, dividerUID)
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
	coldStartNoisyPromptMaxRunes = 6000
	coldStartMediaTokenEstimate  = 1000
)

func runeASCIICounts(s string) (ascii, nonASCII int) {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if r < 0x80 {
			ascii++
		} else {
			nonASCII++
		}
	}
	return ascii, nonASCII
}

func estimateMixedTextTokens(s string) int {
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

func estimateColdStartVarTokensWithRatio(seedChars, memChars int, nonASCIIRatio float64) int {
	total := seedChars + memChars
	if total <= 0 {
		return 0
	}
	if nonASCIIRatio <= 0 {
		return total / 3
	}
	if nonASCIIRatio > 1 {
		nonASCIIRatio = 1
	}
	nonASCII := float64(total) * nonASCIIRatio
	ascii := float64(total) - nonASCII
	return int(math.Round(ascii/3.6 + nonASCII*0.8))
}

// estimateColdStartVarTokens converts persisted seed/memory character counts
// into an approximate token count aligned with hub.estimateTextTokens
// (ASCII/3.6 + non-ASCII*0.8, ~1/3 tok/char for typical mixed prose).
func estimateColdStartVarTokens(seedChars, memChars int) int {
	return estimateColdStartVarTokensWithRatio(seedChars, memChars, 0)
}

func (s *Store) EmpiricalColdStartBaseTokens(botID, harnessKind string) int {
	if s == nil || s.db == nil {
		return 0
	}
	botRatioCache := make(map[string]float64)
	botNonASCIIRatio := func(bid string) float64 {
		if bid == "" {
			return 0
		}
		if r, ok := botRatioCache[bid]; ok {
			return r
		}
		var sample string
		_ = s.reader().QueryRow(
			`SELECT text FROM messages WHERE bot_id = ? AND role IN ('user', 'assistant') AND TRIM(text) != '' ORDER BY id DESC LIMIT 1`,
			bid,
		).Scan(&sample)
		ascii, nonASCII := runeASCIICounts(sample)
		ratio := 0.0
		if ascii+nonASCII > 0 && nonASCII > 0 {
			ratio = float64(nonASCII) / float64(ascii+nonASCII)
		}
		botRatioCache[bid] = ratio
		return ratio
	}
	query := func(where string, args ...any) []int {
		rows, err := s.reader().Query(
			`
			SELECT bot_id, new_session_id, actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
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
			LIMIT 6
		`,
			args...,
		)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var cleanVals, noisyVals []int
		for rows.Next() {
			var rBotID, newSessionID string
			var actual, seedChars, memChars int
			if rows.Scan(&rBotID, &newSessionID, &actual, &seedChars, &memChars) != nil || actual <= 0 {
				continue
			}
			var promptText, mediaJSON string
			if ns := strings.TrimSpace(newSessionID); ns != "" {
				_ = s.reader().QueryRow(
					`SELECT text, media_json FROM messages WHERE bot_id = ? AND session_id = ? AND role = 'user' ORDER BY id ASC LIMIT 1`,
					rBotID, ns,
				).Scan(&promptText, &mediaJSON)
			}
			promptRunes := utf8.RuneCountInString(promptText)
			mediaCount := countMediaJSONItems(mediaJSON)
			noisy := mediaCount > 0 || promptRunes > coldStartNoisyPromptMaxRunes
			ratio := 0.0
			if seedChars+memChars > 0 {
				if ascii, nonASCII := runeASCIICounts(promptText); ascii+nonASCII > 0 && nonASCII > 0 {
					ratio = float64(nonASCII) / float64(ascii+nonASCII)
				} else {
					ratio = botNonASCIIRatio(rBotID)
				}
			}
			varEst := estimateColdStartVarTokensWithRatio(seedChars, memChars, ratio)
			promptEst := estimateMixedTextTokens(promptText)
			base := actual - varEst - promptEst
			if noisy {
				base -= mediaCount * coldStartMediaTokenEstimate
			}
			zzIf(base < 1000, func() { base = actual / 2 })
			if base > 0 {
				if noisy {
					if len(noisyVals) < 3 {
						noisyVals = append(noisyVals, base)
					}
				} else if len(cleanVals) < 3 {
					cleanVals = append(cleanVals, base)
				}
			}
			if len(cleanVals) >= 3 {
				break
			}
		}
		if len(cleanVals) > 0 {
			return cleanVals
		}
		return noisyVals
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

	// Load cached profile bounds & TTLs once (0 SQL queries on cache hit).
	lowerByKey := map[string]int{}
	profileTTLByKey := map[string]int{}
	if profSnap, err := s.loadCacheWindowProfilesSnapshot(); err == nil {
		for _, prof := range profSnap.list {
			pk := strings.TrimSpace(prof.ProfileKey)
			canonKey := cachewindow.NormalizeTarget(prof.Harness, prof.Provider, prof.Model, "").Key()
			if prof.LowerBoundSec > 0 {
				if pk != "" && prof.LowerBoundSec > lowerByKey[pk] {
					lowerByKey[pk] = prof.LowerBoundSec
				}
				if prof.LowerBoundSec > lowerByKey[canonKey] {
					lowerByKey[canonKey] = prof.LowerBoundSec
				}
			}
			if prof.EstimatedTTLSec > 0 {
				if pk != "" && prof.EstimatedTTLSec > profileTTLByKey[pk] {
					profileTTLByKey[pk] = prof.EstimatedTTLSec
				}
				if prof.EstimatedTTLSec > profileTTLByKey[canonKey] {
					profileTTLByKey[canonKey] = prof.EstimatedTTLSec
				}
			}
		}
	}

	// Single GROUP BY scan of cache_window_observations feeds both global totals and per-harness eval.
	obsWhere, obsArgs := `source = 'passive' AND created_at >= ?`, []any{cutoff}
	if botID != "" {
		obsWhere += ` AND bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	obsRows, err := s.reader().Query(
		`
		SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0)
		FROM cache_window_observations
		WHERE `+obsWhere+`
		GROUP BY LOWER(harness)
	`,
		obsArgs...,
	)
	if err != nil {
		return nil, err
	}
	obsByHarness := make(map[string]harnessEvalObsBucket, 8)
	for obsRows.Next() {
		var harnessName string
		var cnt, hits int
		if err := obsRows.Scan(&harnessName, &cnt, &hits); err != nil {
			_ = obsRows.Close()
			return nil, err
		}
		summary.CacheEvalCount += cnt
		summary.CacheHitCount += hits
		if k := strings.ToLower(strings.TrimSpace(harnessName)); k != "" {
			b := obsByHarness[k]
			b.cnt += cnt
			b.hits += hits
			obsByHarness[k] = b
		}
	}
	if err := obsRows.Err(); err != nil {
		_ = obsRows.Close()
		return nil, err
	}
	_ = obsRows.Close()

	type missedColdCandidate struct {
		botID          string
		harness        string
		contextTokens  int
		rotateDecision string
	}
	var missedCandidates []missedColdCandidate
	missWhere, missArgs := `o.source = 'passive' AND o.created_at >= ?`, []any{cutoff}
	if botID != "" {
		missWhere += ` AND o.bot_id = ?`
		missArgs = append(missArgs, botID)
	}
	missRows, err := s.reader().Query(
		`
		SELECT o.bot_id, o.harness, o.context_tokens, o.rotate_decision
		FROM cache_window_observations o
		LEFT JOIN cache_window_profiles p ON p.profile_key = o.profile_key
		WHERE `+missWhere+`
		  AND o.hit = 0
		  AND o.context_tokens >= ?
		  AND (p.lower_bound_sec IS NULL OR p.lower_bound_sec <= 0 OR o.idle_sec >= p.lower_bound_sec)
	`,
		append(missArgs, defaultMissedColdMinContextTokens)...,
	)
	if err != nil {
		return nil, err
	}
	for missRows.Next() {
		var c missedColdCandidate
		if err := missRows.Scan(&c.botID, &c.harness, &c.contextTokens, &c.rotateDecision); err != nil {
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
			if isIntentionalNonRotationDecision(c.rotateDecision) {
				continue
			}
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

	// Single scan of context_rotations feeds aggregates, premature count, harness eval,
	// rotatedSessions lookup, and RecentRotations.
	whereSQL, args := `created_at >= ?`, []any{cutoff}
	if botID != "" {
		whereSQL += ` AND bot_id = ?`
		args = append(args, botID)
	}
	rotRows, err := s.reader().Query(
		`
		SELECT `+contextRotationSelectCols+`
		FROM context_rotations
		WHERE `+whereSQL+`
		ORDER BY created_at DESC
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	type hpmKey struct {
		harness, provider, model string
	}
	resolvedLB := make(map[hpmKey]int, len(lowerByKey))
	rotFirstBySession := map[string]int{}
	var rotSamples []harnessEvalRotSample
	baseByHarness := map[string][]int{}
	rotatedSessions := map[string]bool{}
	var sumActualFirstTurn, sumPrevCompleted int
	for rotRows.Next() {
		rec, err := scanContextRotationRow(rotRows)
		if err != nil {
			_ = rotRows.Close()
			return nil, err
		}
		if len(summary.RecentRotations) < limit {
			summary.RecentRotations = append(summary.RecentRotations, rec)
		}
		summary.RotationCount++
		if rec.CompletedAt != "" {
			summary.CompletedRotationCount++
			sumActualFirstTurn += rec.ActualFirstTurnContextTokens
			summary.TotalSavedTokens += rec.SavedTokens
			sumPrevCompleted += rec.PrevContextTokens
			if rec.SavedTokens <= 0 && !isForcedColdResetReason(rec.Reason) {
				summary.NegativeSavingsCount++
			}
		}
		if rec.WarmHit != nil {
			summary.WarmActionCount++
			if !*rec.WarmHit {
				summary.WarmTooLateCount++
			}
		}
		if rec.RecalledAfter {
			summary.PostRotationRecallCount++
		}
		if len(lowerByKey) > 0 && rec.IdleSec > 0 && (rec.Reason == "cache_expired" || rec.Reason == "cost_optimal_uncertain_zone") {
			k := hpmKey{harness: rec.Harness, provider: rec.Provider, model: rec.Model}
			lb, cached := resolvedLB[k]
			if !cached {
				canonKey := cachewindow.NormalizeTarget(rec.Harness, rec.Provider, rec.Model, "").Key()
				var ok bool
				lb, ok = lowerByKey[canonKey]
				if !ok {
					lb = lowerByKey[cachewindow.ProfileKey(rec.Harness, rec.Provider, rec.Model)]
				}
				resolvedLB[k] = lb
			}
			if lb > rec.IdleSec {
				summary.PrematureRotationCount++
			}
		}
		isUnattachedLegacyCompact := (rec.Reason == "checkpoint_session" || rec.Reason == "pebble_compact") && rec.NewSessionID == ""
		if rec.CompletedAt != "" && rec.ActualFirstTurnContextTokens > 0 && rec.Reason != "auto_compact" && !isUnattachedLegacyCompact && rec.Harness != "" {
			if hk := strings.ToLower(strings.TrimSpace(rec.Harness)); hk != "" {
				if rec.NewSessionID != "" {
					if _, exists := rotFirstBySession[rec.NewSessionID]; !exists {
						rotFirstBySession[rec.NewSessionID] = rec.ActualFirstTurnContextTokens
					}
				}
				rotSamples = append(rotSamples, harnessEvalRotSample{
					harnessName: hk,
					newSessID:   rec.NewSessionID,
					actual:      rec.ActualFirstTurnContextTokens,
				})
				varEst := estimateColdStartVarTokens(rec.SeedChars, rec.MemorySnapshotChars)
				base := rec.ActualFirstTurnContextTokens - varEst
				if base < 1000 {
					base = rec.ActualFirstTurnContextTokens / 2
				}
				if base > 0 {
					baseByHarness[hk] = append(baseByHarness[hk], base)
				}
			}
		}
		if rec.NewSessionID != "" &&
			(rec.OldSessionID == "" || rec.OldSessionID != rec.NewSessionID) &&
			!isForcedColdResetReason(rec.Reason) {
			if ns := strings.TrimSpace(rec.NewSessionID); ns != "" {
				rotatedSessions[ns] = true
			}
		}
	}
	if err := rotRows.Err(); err != nil {
		_ = rotRows.Close()
		return nil, err
	}
	_ = rotRows.Close()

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

	// Single scan of messages LEFT JOIN sessions feeds both harness cache evaluations
	// and itemized cost/miss attribution.
	evalBestByTurn, costBestByTurn, costOrder, err := s.loadContextStatsTurnRows(botID, cutoff)
	if err != nil {
		return nil, err
	}
	if evals := buildHarnessCacheEvaluations(rotFirstBySession, rotSamples, baseByHarness, evalBestByTurn, obsByHarness); evals != nil {
		summary.HarnessEvaluations = evals
	}
	computeContextCostsAndMisses(costBestByTurn, costOrder, profileTTLByKey, rotatedSessions, summary)
	reconcileContextStatsHitRate(summary)
	summary.Diagnostics = buildContextRotationDiagnostics(summary)
	return summary, nil
}

type contextTurnRow struct {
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
	orderIdx        int
	rankBits        uint8
}

type sessionEvalMeta struct {
	harness       string
	provider      string
	model         string
	sessionTTLSec int
}

func (s *Store) loadSessionEvalMetaBatch(sessionIDs []string) (map[string]sessionEvalMeta, error) {
	out := make(map[string]sessionEvalMeta, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	const chunkSize = 500
	for start := 0; start < len(sessionIDs); start += chunkSize {
		end := min(start+chunkSize, len(sessionIDs))
		chunk := sessionIDs[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.reader().Query(
			`SELECT id, COALESCE(harness, ''), COALESCE(provider, ''), COALESCE(model, ''), COALESCE(last_cache_ttl_sec, 0) FROM sessions WHERE id IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var meta sessionEvalMeta
			if err := rows.Scan(&id, &meta.harness, &meta.provider, &meta.model, &meta.sessionTTLSec); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = meta
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func (s *Store) loadContextStatsTurnRows(botID, cutoff string) (map[contextSessionTurnKey]harnessEvalTurnRow, map[contextSessionTurnKey]contextTurnRow, []contextSessionTurnKey, error) {
	msgWhere, msgArgs := `created_at >= ?`, []any{cutoff}
	if botID != "" {
		msgWhere = `bot_id = ? AND created_at >= ?`
		msgArgs = []any{botID, cutoff}
	}
	rows, err := s.reader().Query(
		`
		SELECT
			id,
			bot_id,
			session_id,
			turn,
			input_tokens,
			output_tokens,
			cache_read_tokens,
			cache_write_tokens,
			context_tokens,
			first_step_context_tokens,
			cache_hit_rate,
			cold_reason,
			CASE WHEN TRIM(origin_host) != '' THEN 1 ELSE 0 END,
			created_at,
			CASE WHEN TRIM(tools_json) NOT IN ('', '[]') THEN 1 ELSE 0 END,
			duration_ms
		FROM messages
		WHERE `+msgWhere+`
		  AND turn > 0
		  AND role IN ('assistant', 'internal', 'bot_out', 'agent_reply')
	`,
		msgArgs...,
	)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	type turnOrderEntry struct {
		key       contextSessionTurnKey
		createdAt string
		id        int64
	}
	evalBestByTurn := make(map[contextSessionTurnKey]harnessEvalTurnRow, 64)
	costBestByTurn := make(map[contextSessionTurnKey]contextTurnRow, 64)
	orderEntries := make([]turnOrderEntry, 0, 64)
	seenSessionIDs := make(map[string]struct{}, 16)
	sessionIDs := make([]string, 0, 16)
	var rawBotID, rawColdReason, rawCreatedAt sql.RawBytes
	for rows.Next() {
		var r contextTurnRow
		var hasOriginInt, hasToolsInt int
		var durMs int64
		if err := rows.Scan(
			&r.id, &rawBotID, &r.sessionID, &r.turn,
			&r.inputTokens, &r.outputTokens, &r.cacheRead, &r.cacheWrite,
			&r.contextTokens, &r.firstStepTokens, &r.rawHitRate, &rawColdReason,
			&hasOriginInt, &rawCreatedAt, &hasToolsInt, &durMs,
		); err != nil {
			return nil, nil, nil, err
		}
		hasEvalTelemetry := r.rawHitRate > 0 || r.contextTokens > 0 || r.firstStepTokens > 0 || r.cacheRead > 0 || r.cacheWrite > 0
		hasCostTelemetry := hasEvalTelemetry || r.inputTokens > 0 || r.outputTokens > 0
		var commonBits uint8
		if hasOriginInt != 0 {
			commonBits |= 2
		}
		if r.rawHitRate >= 0 {
			commonBits |= 1
		}
		costBits := commonBits
		if hasCostTelemetry {
			costBits |= 4
		}
		r.rankBits = costBits
		key := contextSessionTurnKey{sessionID: r.sessionID, turn: r.turn}
		if prev, exists := costBestByTurn[key]; exists {
			entry := &orderEntries[prev.orderIdx]
			if string(rawCreatedAt) < entry.createdAt || (string(rawCreatedAt) == entry.createdAt && r.id < entry.id) {
				entry.createdAt = string(rawCreatedAt)
				entry.id = r.id
			}
			if costBits > prev.rankBits || (costBits == prev.rankBits && r.id > prev.id) {
				r.orderIdx = prev.orderIdx
				r.botID = string(rawBotID)
				r.coldReason = string(rawColdReason)
				r.createdAt = string(rawCreatedAt)
				costBestByTurn[key] = r
			}
		} else {
			r.orderIdx = len(orderEntries)
			r.botID = string(rawBotID)
			r.coldReason = string(rawColdReason)
			r.createdAt = string(rawCreatedAt)
			costBestByTurn[key] = r
			orderEntries = append(orderEntries, turnOrderEntry{key: key, createdAt: r.createdAt, id: r.id})
			if r.sessionID != "" {
				if _, ok := seenSessionIDs[r.sessionID]; !ok {
					seenSessionIDs[r.sessionID] = struct{}{}
					sessionIDs = append(sessionIDs, r.sessionID)
				}
			}
		}
		evalBits := commonBits
		if hasEvalTelemetry {
			evalBits |= 4
		}
		if prev, exists := evalBestByTurn[key]; exists {
			if evalBits < prev.rankBits || (evalBits == prev.rankBits && r.id <= prev.id) {
				continue
			}
		}
		effHitRate := -1.0
		if r.rawHitRate >= 0 && hasEvalTelemetry {
			effHitRate = r.rawHitRate
		}
		evalBestByTurn[key] = harnessEvalTurnRow{
			id:              r.id,
			sessionID:       r.sessionID,
			turn:            r.turn,
			ctxTokens:       r.contextTokens,
			firstStepTokens: r.firstStepTokens,
			hasTools:        hasToolsInt != 0,
			cacheRead:       r.cacheRead,
			cacheWrite:      r.cacheWrite,
			effHitRate:      effHitRate,
			coldReason:      strings.TrimSpace(string(rawColdReason)),
			durMs:           durMs,
			rankBits:        evalBits,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	sessionMeta, err := s.loadSessionEvalMetaBatch(sessionIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	for key, r := range costBestByTurn {
		if meta, ok := sessionMeta[key.sessionID]; ok {
			r.harnessName = meta.harness
			r.provider = meta.provider
			r.model = meta.model
			r.sessionTTLSec = meta.sessionTTLSec
			costBestByTurn[key] = r
		}
	}
	for key, ev := range evalBestByTurn {
		meta := sessionMeta[key.sessionID]
		if meta.harness == "" {
			delete(evalBestByTurn, key)
			continue
		}
		ev.harnessName = meta.harness
		evalBestByTurn[key] = ev
	}
	sort.Slice(orderEntries, func(i, j int) bool {
		if orderEntries[i].createdAt != orderEntries[j].createdAt {
			return orderEntries[i].createdAt < orderEntries[j].createdAt
		}
		return orderEntries[i].id < orderEntries[j].id
	})
	order := make([]contextSessionTurnKey, len(orderEntries))
	for i := range orderEntries {
		order[i] = orderEntries[i].key
	}
	return evalBestByTurn, costBestByTurn, order, nil
}

func computeContextCostsAndMisses(
	bestByTurn map[contextSessionTurnKey]contextTurnRow,
	order []contextSessionTurnKey,
	profileTTLByKey map[string]int,
	rotatedSessions map[string]bool,
	summary *ContextStatsSummary,
) {
	if summary == nil || len(order) == 0 {
		return
	}
	type botPrevState struct {
		sessionID string
		model     string
		provider  string
		createdAt time.Time
		hasTime   bool
	}
	type hpmTTLKey struct{ harness, provider, model string }
	ttlByTriple := make(map[hpmTTLKey]int, 8)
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

		createdAt, hasTime := parseFixedUTC(r.createdAt)
		if !hasTime {
			var parseErr error
			createdAt, parseErr = time.Parse(time.RFC3339Nano, r.createdAt)
			hasTime = parseErr == nil
		}
		prev, hasPrev := prevByBot[r.botID]
		idleSec := 0
		if hasPrev && hasPrevTime(prev.hasTime, hasTime) {
			if diff := createdAt.Sub(prev.createdAt).Seconds(); diff > 0 {
				idleSec = int(diff)
			}
		}
		effTTL := r.sessionTTLSec
		if effTTL <= 0 {
			tk := hpmTTLKey{harness: r.harnessName, provider: r.provider, model: r.model}
			if cached, ok := ttlByTriple[tk]; ok {
				effTTL = cached
			} else {
				canonKey := cachewindow.NormalizeTarget(r.harnessName, r.provider, r.model, "").Key()
				if ttl := profileTTLByKey[canonKey]; ttl > 0 {
					effTTL = ttl
				} else if ttl := profileTTLByKey[cachewindow.ProfileKey(r.harnessName, r.provider, r.model)]; ttl > 0 {
					effTTL = ttl
				} else {
					effTTL = cachewindow.DefaultShortPriorTTLSec
				}
				ttlByTriple[tk] = effTTL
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
}

func hasPrevTime(a, b bool) bool {
	return a && b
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
