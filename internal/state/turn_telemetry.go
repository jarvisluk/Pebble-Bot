package state

import (
	"database/sql"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const metaKeyMigrationBackfillTurnTelemetry = "migration_backfill_turn_telemetry_v1"

// TurnTelemetryRow is the single-source-of-truth per-turn telemetry record
// keyed by (session_id, turn).
type TurnTelemetryRow struct {
	SessionID              string     `json:"sessionId"`
	Turn                   int        `json:"turn"`
	BotID                  string     `json:"botId"`
	Harness                string     `json:"harness,omitempty"`
	Provider               string     `json:"provider,omitempty"`
	Model                  string     `json:"model,omitempty"`
	InputTokens            int        `json:"inputTokens,omitempty"`
	OutputTokens           int        `json:"outputTokens,omitempty"`
	CacheReadTokens        int64      `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       int64      `json:"cacheWriteTokens,omitempty"`
	CacheWrite1hTokens     int64      `json:"cacheWrite1hTokens,omitempty"`
	ContextTokens          int        `json:"contextTokens,omitempty"`
	FirstStepContextTokens int        `json:"firstStepContextTokens,omitempty"`
	CacheHitRate           float64    `json:"cacheHitRate"`
	PassiveHit             int        `json:"passiveHit"`
	IdleSec                int        `json:"idleSec"`
	EffectiveTTLSec        int        `json:"effectiveTtlSec,omitempty"`
	RotateDecision         string     `json:"rotateDecision,omitempty"`
	ColdReason             ColdReason `json:"coldReason,omitempty"`
	HasTools               bool       `json:"hasTools,omitempty"`
	DurationMs             int64      `json:"durationMs,omitempty"`
	PromptVarEstTokens     int        `json:"promptVarEstTokens,omitempty"`
	PromptNoisy            bool       `json:"promptNoisy,omitempty"`
	OriginHost             string     `json:"originHost,omitempty"`
	CreatedAt              string     `json:"createdAt"`
}

const turnTelemetrySelectCols = `
	session_id, turn, bot_id, harness, provider, model,
	input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
	context_tokens, first_step_context_tokens, cache_hit_rate,
	passive_hit, idle_sec, effective_ttl_sec, rotate_decision,
	cold_reason, has_tools, duration_ms,
	prompt_var_est_tokens, prompt_noisy, origin_host, created_at
`

const upsertTurnTelemetrySQL = `
	INSERT INTO turn_telemetry(
		session_id, turn, bot_id, harness, provider, model,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		context_tokens, first_step_context_tokens, cache_hit_rate,
		passive_hit, idle_sec, effective_ttl_sec, rotate_decision,
		cold_reason, has_tools, duration_ms,
		prompt_var_est_tokens, prompt_noisy, origin_host, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(session_id, turn) DO UPDATE SET
		bot_id                    = CASE WHEN excluded.bot_id != '' THEN excluded.bot_id ELSE turn_telemetry.bot_id END,
		harness                   = CASE WHEN excluded.harness != '' THEN excluded.harness ELSE turn_telemetry.harness END,
		provider                  = CASE WHEN excluded.provider != '' THEN excluded.provider ELSE turn_telemetry.provider END,
		model                     = CASE WHEN excluded.model != '' THEN excluded.model ELSE turn_telemetry.model END,
		input_tokens              = excluded.input_tokens,
		output_tokens             = excluded.output_tokens,
		cache_read_tokens         = excluded.cache_read_tokens,
		cache_write_tokens        = excluded.cache_write_tokens,
		cache_write_1h_tokens     = excluded.cache_write_1h_tokens,
		context_tokens            = excluded.context_tokens,
		first_step_context_tokens = excluded.first_step_context_tokens,
		cache_hit_rate            = excluded.cache_hit_rate,
		passive_hit               = excluded.passive_hit,
		idle_sec                  = excluded.idle_sec,
		effective_ttl_sec         = excluded.effective_ttl_sec,
		rotate_decision           = excluded.rotate_decision,
		cold_reason               = excluded.cold_reason,
		has_tools                 = excluded.has_tools,
		duration_ms               = excluded.duration_ms,
		prompt_var_est_tokens     = excluded.prompt_var_est_tokens,
		prompt_noisy              = excluded.prompt_noisy,
		origin_host               = CASE WHEN excluded.origin_host != '' THEN excluded.origin_host ELSE turn_telemetry.origin_host END,
		created_at                = excluded.created_at
`

const importTurnTelemetrySQL = `
	INSERT INTO turn_telemetry(
		session_id, turn, bot_id, harness, provider, model,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		context_tokens, first_step_context_tokens, cache_hit_rate,
		passive_hit, idle_sec, effective_ttl_sec, rotate_decision,
		cold_reason, has_tools, duration_ms,
		prompt_var_est_tokens, prompt_noisy, origin_host, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(session_id, turn) DO UPDATE SET
		bot_id                    = CASE WHEN turn_telemetry.bot_id = '' AND excluded.bot_id != '' THEN excluded.bot_id ELSE turn_telemetry.bot_id END,
		harness                   = CASE WHEN excluded.harness != '' THEN excluded.harness ELSE turn_telemetry.harness END,
		provider                  = CASE WHEN excluded.provider != '' THEN excluded.provider ELSE turn_telemetry.provider END,
		model                     = CASE WHEN excluded.model != '' THEN excluded.model ELSE turn_telemetry.model END,
		input_tokens              = CASE WHEN excluded.input_tokens > turn_telemetry.input_tokens THEN excluded.input_tokens ELSE turn_telemetry.input_tokens END,
		output_tokens             = CASE WHEN excluded.output_tokens > turn_telemetry.output_tokens THEN excluded.output_tokens ELSE turn_telemetry.output_tokens END,
		cache_read_tokens         = CASE WHEN excluded.cache_read_tokens > turn_telemetry.cache_read_tokens THEN excluded.cache_read_tokens ELSE turn_telemetry.cache_read_tokens END,
		cache_write_tokens        = CASE WHEN excluded.cache_write_tokens > turn_telemetry.cache_write_tokens THEN excluded.cache_write_tokens ELSE turn_telemetry.cache_write_tokens END,
		cache_write_1h_tokens     = CASE WHEN excluded.cache_write_1h_tokens > turn_telemetry.cache_write_1h_tokens THEN excluded.cache_write_1h_tokens ELSE turn_telemetry.cache_write_1h_tokens END,
		context_tokens            = CASE WHEN excluded.context_tokens > turn_telemetry.context_tokens THEN excluded.context_tokens ELSE turn_telemetry.context_tokens END,
		first_step_context_tokens = CASE WHEN excluded.first_step_context_tokens > turn_telemetry.first_step_context_tokens THEN excluded.first_step_context_tokens ELSE turn_telemetry.first_step_context_tokens END,
		cache_hit_rate            = CASE WHEN excluded.cache_hit_rate >= 0 THEN excluded.cache_hit_rate ELSE turn_telemetry.cache_hit_rate END,
		passive_hit               = CASE WHEN excluded.passive_hit >= 0 THEN excluded.passive_hit ELSE turn_telemetry.passive_hit END,
		idle_sec                  = CASE WHEN excluded.idle_sec >= 0 THEN excluded.idle_sec ELSE turn_telemetry.idle_sec END,
		effective_ttl_sec         = CASE WHEN excluded.effective_ttl_sec > 0 THEN excluded.effective_ttl_sec ELSE turn_telemetry.effective_ttl_sec END,
		rotate_decision           = CASE WHEN excluded.rotate_decision != '' THEN excluded.rotate_decision ELSE turn_telemetry.rotate_decision END,
		cold_reason               = CASE WHEN excluded.cold_reason != '' THEN excluded.cold_reason ELSE turn_telemetry.cold_reason END,
		has_tools                 = CASE WHEN excluded.has_tools != 0 THEN 1 ELSE turn_telemetry.has_tools END,
		duration_ms               = CASE WHEN excluded.duration_ms > turn_telemetry.duration_ms THEN excluded.duration_ms ELSE turn_telemetry.duration_ms END,
		prompt_var_est_tokens     = CASE WHEN excluded.prompt_var_est_tokens > turn_telemetry.prompt_var_est_tokens THEN excluded.prompt_var_est_tokens ELSE turn_telemetry.prompt_var_est_tokens END,
		prompt_noisy              = CASE WHEN excluded.prompt_noisy != 0 THEN 1 ELSE turn_telemetry.prompt_noisy END,
		origin_host               = CASE WHEN turn_telemetry.origin_host = '' AND excluded.origin_host != '' THEN excluded.origin_host ELSE turn_telemetry.origin_host END
	WHERE
		(turn_telemetry.bot_id = '' AND excluded.bot_id != '') OR
		(excluded.harness != '' AND excluded.harness != turn_telemetry.harness) OR
		(excluded.provider != '' AND excluded.provider != turn_telemetry.provider) OR
		(excluded.model != '' AND excluded.model != turn_telemetry.model) OR
		(excluded.input_tokens > turn_telemetry.input_tokens) OR
		(excluded.output_tokens > turn_telemetry.output_tokens) OR
		(excluded.cache_read_tokens > turn_telemetry.cache_read_tokens) OR
		(excluded.cache_write_tokens > turn_telemetry.cache_write_tokens) OR
		(excluded.cache_write_1h_tokens > turn_telemetry.cache_write_1h_tokens) OR
		(excluded.context_tokens > turn_telemetry.context_tokens) OR
		(excluded.first_step_context_tokens > turn_telemetry.first_step_context_tokens) OR
		(excluded.cache_hit_rate >= 0 AND excluded.cache_hit_rate != turn_telemetry.cache_hit_rate) OR
		(excluded.passive_hit >= 0 AND excluded.passive_hit != turn_telemetry.passive_hit) OR
		(excluded.idle_sec >= 0 AND excluded.idle_sec != turn_telemetry.idle_sec) OR
		(excluded.effective_ttl_sec > 0 AND excluded.effective_ttl_sec != turn_telemetry.effective_ttl_sec) OR
		(excluded.rotate_decision != '' AND excluded.rotate_decision != turn_telemetry.rotate_decision) OR
		(excluded.cold_reason != '' AND excluded.cold_reason != turn_telemetry.cold_reason) OR
		(excluded.has_tools != 0 AND turn_telemetry.has_tools = 0) OR
		(excluded.duration_ms > turn_telemetry.duration_ms) OR
		(excluded.prompt_var_est_tokens > turn_telemetry.prompt_var_est_tokens) OR
		(excluded.prompt_noisy != 0 AND turn_telemetry.prompt_noisy = 0) OR
		(turn_telemetry.origin_host = '' AND excluded.origin_host != '')
`

const projectTurnTelemetryIgnoreSQL = `
	INSERT OR IGNORE INTO turn_telemetry(
		session_id, turn, bot_id, harness, provider, model,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		context_tokens, first_step_context_tokens, cache_hit_rate,
		passive_hit, idle_sec, effective_ttl_sec, rotate_decision,
		cold_reason, has_tools, duration_ms,
		prompt_var_est_tokens, prompt_noisy, origin_host, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

func normalizeTurnTelemetryRow(row TurnTelemetryRow) (TurnTelemetryRow, bool) {
	row.SessionID = strings.TrimSpace(row.SessionID)
	row.BotID = strings.TrimSpace(row.BotID)
	if row.SessionID == "" || row.Turn == 0 || row.BotID == "" {
		return row, false
	}
	row.Harness = strings.ToLower(strings.TrimSpace(row.Harness))
	row.Provider = strings.TrimSpace(row.Provider)
	row.Model = strings.TrimSpace(row.Model)
	row.RotateDecision = strings.TrimSpace(row.RotateDecision)
	row.ColdReason = NormalizeColdReason(string(row.ColdReason))
	row.OriginHost = strings.TrimSpace(row.OriginHost)
	if strings.TrimSpace(row.CreatedAt) == "" {
		row.CreatedAt = formatFixedUTC(time.Now())
	} else {
		row.CreatedAt = NormalizeTimestampUTC(row.CreatedAt)
	}
	if row.CacheHitRate == 0 &&
		row.CacheReadTokens == 0 &&
		row.CacheWriteTokens == 0 &&
		row.ContextTokens == 0 &&
		row.FirstStepContextTokens == 0 {
		row.CacheHitRate = -1
	}
	if row.PassiveHit < -1 {
		row.PassiveHit = -1
	} else if row.PassiveHit > 1 {
		row.PassiveHit = 1
	}
	if row.IdleSec < -1 {
		row.IdleSec = -1
	}
	return row, true
}

func scanTurnTelemetryRow(scanner rowScanner) (TurnTelemetryRow, error) {
	var r TurnTelemetryRow
	var coldReason string
	var turn, inputTok, outputTok, ctxTok, firstStepTok int64
	var passiveHit, idleSec, effTTL, hasToolsInt, promptVarEst, promptNoisyInt int64
	if err := scanner.Scan(
		&r.SessionID, &turn, &r.BotID, &r.Harness, &r.Provider, &r.Model,
		&inputTok, &outputTok, &r.CacheReadTokens, &r.CacheWriteTokens, &r.CacheWrite1hTokens,
		&ctxTok, &firstStepTok, &r.CacheHitRate,
		&passiveHit, &idleSec, &effTTL, &r.RotateDecision,
		&coldReason, &hasToolsInt, &r.DurationMs,
		&promptVarEst, &promptNoisyInt, &r.OriginHost, &r.CreatedAt,
	); err != nil {
		return TurnTelemetryRow{}, err
	}
	r.Turn = int(turn)
	r.InputTokens = int(inputTok)
	r.OutputTokens = int(outputTok)
	r.ContextTokens = int(ctxTok)
	r.FirstStepContextTokens = int(firstStepTok)
	r.PassiveHit = int(passiveHit)
	r.IdleSec = int(idleSec)
	r.EffectiveTTLSec = int(effTTL)
	r.PromptVarEstTokens = int(promptVarEst)
	r.ColdReason = ColdReason(strings.TrimSpace(coldReason))
	r.HasTools = hasToolsInt != 0
	r.PromptNoisy = promptNoisyInt != 0
	r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
	return r, nil
}

func turnTelemetryExecArgs(r TurnTelemetryRow) []any {
	return []any{
		r.SessionID, r.Turn, r.BotID, r.Harness, r.Provider, r.Model,
		r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.CacheWrite1hTokens,
		r.ContextTokens, r.FirstStepContextTokens, r.CacheHitRate,
		r.PassiveHit, r.IdleSec, r.EffectiveTTLSec, r.RotateDecision,
		string(r.ColdReason), zzPick(r.HasTools, 1, 0), r.DurationMs,
		r.PromptVarEstTokens, zzPick(r.PromptNoisy, 1, 0), r.OriginHost, r.CreatedAt,
	}
}

func (s *Store) upsertTurnTelemetryTx(tx *sql.Tx, row TurnTelemetryRow) error {
	norm, ok := normalizeTurnTelemetryRow(row)
	if !ok {
		return nil
	}
	args := turnTelemetryExecArgs(norm)
	if st := s.getCachedLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
		txSt := tx.Stmt(st)
		defer txSt.Close()
		_, err := txSt.Exec(args...)
		return err
	}
	_, err := tx.Exec(upsertTurnTelemetrySQL, args...)
	return err
}

// UpsertTurnTelemetry writes or updates a single turn_telemetry record.
func (s *Store) UpsertTurnTelemetry(row TurnTelemetryRow) error {
	if s == nil || s.db == nil {
		return nil
	}
	norm, ok := normalizeTurnTelemetryRow(row)
	if !ok {
		return nil
	}
	if s.turnTelemetryGC != nil {
		_, err := s.turnTelemetryGC.submit(norm)
		return err
	}
	args := turnTelemetryExecArgs(norm)
	if st := s.getLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
		_, err := st.Exec(args...)
		return err
	}
	_, err := s.db.Exec(upsertTurnTelemetrySQL, args...)
	return err
}

// FormatTurnTelemetryCursor encodes the composite cursor "created_at|session_id|turn".
func FormatTurnTelemetryCursor(createdAt, sessionID string, turn int) string {
	ts := NormalizeTimestampUTC(createdAt)
	sid := strings.TrimSpace(sessionID)
	if ts == "" {
		return ""
	}
	if sid == "" {
		return ts
	}
	return ts + "|" + sid + "|" + strconv.Itoa(turn)
}

// ParseTurnTelemetryCursor parses a composite turn_telemetry sync cursor.
func ParseTurnTelemetryCursor(cursor string) (createdAt, sessionID string, turn int, hasKey bool) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", "", 0, false
	}
	tsPart, rest, ok := strings.Cut(c, "|")
	if !ok {
		return NormalizeTimestampUTC(c), "", 0, false
	}
	idx := strings.LastIndexByte(rest, '|')
	if idx < 0 {
		return NormalizeTimestampUTC(tsPart), strings.TrimSpace(rest), 0, false
	}
	sid := strings.TrimSpace(rest[:idx])
	t, err := strconv.Atoi(strings.TrimSpace(rest[idx+1:]))
	if err != nil {
		return NormalizeTimestampUTC(tsPart), sid, 0, false
	}
	return NormalizeTimestampUTC(tsPart), sid, t, true
}

// CompareTurnTelemetryCursor compares two composite turn_telemetry cursors.
func CompareTurnTelemetryCursor(a, b string) int {
	tsA, sidA, turnA, keyA := ParseTurnTelemetryCursor(a)
	tsB, sidB, turnB, keyB := ParseTurnTelemetryCursor(b)
	if tsA != tsB {
		if tsA < tsB {
			return -1
		}
		return 1
	}
	if sidA != sidB {
		if sidA < sidB {
			return -1
		}
		return 1
	}
	if keyA != keyB {
		if !keyA {
			return -1
		}
		return 1
	}
	if turnA != turnB {
		if turnA < turnB {
			return -1
		}
		return 1
	}
	return 0
}

// ExportTurnTelemetrySinceExcludingOrigin exports turn_telemetry rows ordered by
// composite cursor (created_at, session_id, turn) while excluding rows authored
// by excludeOriginHost to prevent cross-host sync echoes.
func (s *Store) ExportTurnTelemetrySinceExcludingOrigin(afterCursor string, limit int, excludeOriginHost string) ([]TurnTelemetryRow, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterSID, afterTurn, hasKey := ParseTurnTelemetryCursor(afterCursor)
	excludeOrigin := strings.TrimSpace(excludeOriginHost)

	tx, err := s.reader().Begin()
	if err != nil {
		return nil, afterCursor, err
	}
	defer func() { _ = tx.Rollback() }()

	var maxTS, maxSID string
	var maxTurn int
	if err := tx.QueryRow(`
		SELECT created_at, session_id, turn
		FROM turn_telemetry
		WHERE turn > 0
		ORDER BY created_at DESC, session_id DESC, turn DESC
		LIMIT 1
	`).Scan(&maxTS, &maxSID, &maxTurn); err != nil {
		if err == sql.ErrNoRows {
			return nil, afterCursor, nil
		}
		return nil, afterCursor, err
	}
	maxTS = NormalizeTimestampUTC(maxTS)
	maxCursor := FormatTurnTelemetryCursor(maxTS, maxSID, maxTurn)
	if afterTS != "" && CompareTurnTelemetryCursor(maxCursor, afterCursor) <= 0 {
		return nil, afterCursor, nil
	}

	conds := []string{`turn > 0`}
	var args []any
	if afterTS != "" {
		if hasKey {
			conds = append(conds, `(created_at, session_id, turn) > (?, ?, ?)`)
			args = append(args, afterTS, afterSID, afterTurn)
		} else {
			conds = append(conds, `created_at > ?`)
			args = append(args, afterTS)
		}
	}
	conds = append(conds, `(created_at, session_id, turn) <= (?, ?, ?)`)
	args = append(args, maxTS, maxSID, maxTurn)
	if excludeOrigin != "" {
		conds = append(conds, `LOWER(TRIM(origin_host)) != LOWER(?)`)
		args = append(args, excludeOrigin)
	}
	args = append(args, limit)

	rows, err := tx.Query(`
		SELECT `+turnTelemetrySelectCols+`
		FROM turn_telemetry
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY created_at ASC, session_id ASC, turn ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, afterCursor, err
	}
	out, err := scanAllRows(rows, scanTurnTelemetryRow, 16)
	if err != nil {
		return nil, afterCursor, err
	}
	next := afterCursor
	if len(out) > 0 {
		last := out[len(out)-1]
		lastCursor := FormatTurnTelemetryCursor(last.CreatedAt, last.SessionID, last.Turn)
		if CompareTurnTelemetryCursor(lastCursor, next) > 0 {
			next = lastCursor
		}
	}
	if len(out) < limit && CompareTurnTelemetryCursor(maxCursor, next) > 0 {
		next = maxCursor
	}
	return out, next, nil
}

// ImportTurnTelemetry imports synced turn_telemetry rows in a single transaction.
func (s *Store) ImportTurnTelemetry(rows []TurnTelemetryRow) (int, error) {
	if s == nil || s.db == nil || len(rows) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n, err := s.importTurnTelemetryTx(tx, rows)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) importTurnTelemetryTx(tx *sql.Tx, rows []TurnTelemetryRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	stmt, err := tx.Prepare(importTurnTelemetrySQL)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	synced := 0
	for _, r := range rows {
		if r.Turn <= 0 {
			continue
		}
		norm, ok := normalizeTurnTelemetryRow(r)
		if !ok {
			continue
		}
		res, err := stmt.Exec(turnTelemetryExecArgs(norm)...)
		if err != nil {
			return synced, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			synced++
		}
	}
	return synced, nil
}

func isTelemetryModelRole(role string) bool {
	switch role {
	case "assistant", "internal", "bot_out", "agent_reply":
		return true
	default:
		return false
	}
}

// projectMessagesToTurnTelemetryTx projects legacy peer-synced messages that carry
// turn telemetry into turn_telemetry via INSERT OR IGNORE so mixed-version clusters
// retain stats without ever overwriting authoritative turn_telemetry rows.
func (s *Store) projectMessagesToTurnTelemetryTx(tx *sql.Tx, rows []SyncMessageRow) error {
	if len(rows) == 0 {
		return nil
	}
	type projCandidate struct {
		row      SyncMessageRow
		rankBits uint8
		hitRate  float64
		hasTools bool
		created  string
	}
	type turnKey struct {
		sessionID string
		turn      int
	}
	best := make(map[turnKey]projCandidate)
	for _, r := range rows {
		sid := strings.TrimSpace(r.SessionID)
		bid := strings.TrimSpace(r.BotID)
		if sid == "" || bid == "" || r.Turn <= 0 || !isTelemetryModelRole(r.Role) {
			continue
		}
		cacheHitRate := r.CacheHitRate
		if cacheHitRate == 0 && r.CacheReadTokens == 0 && r.CacheWriteTokens == 0 && r.ContextTokens == 0 && r.FirstStepContextTokens == 0 {
			cacheHitRate = -1
		}
		hasEval := cacheHitRate > 0 || r.ContextTokens > 0 || r.FirstStepContextTokens > 0 || r.CacheReadTokens > 0 || r.CacheWriteTokens > 0
		hasCost := hasEval || r.InputTokens > 0 || r.OutputTokens > 0
		if !hasCost {
			continue
		}
		var bits uint8
		if hasEval {
			bits |= 8
		}
		if hasCost {
			bits |= 4
		}
		if strings.TrimSpace(r.OriginHost) != "" {
			bits |= 2
		}
		if cacheHitRate >= 0 {
			bits |= 1
		}
		effHit := -1.0
		if cacheHitRate >= 0 && hasEval {
			effHit = cacheHitRate
		}
		tools := strings.TrimSpace(r.ToolsJSON)
		cand := projCandidate{
			row:      r,
			rankBits: bits,
			hitRate:  effHit,
			hasTools: tools != "" && tools != "[]",
			created:  NormalizeTimestampUTC(r.CreatedAt),
		}
		k := turnKey{sessionID: sid, turn: r.Turn}
		if prev, exists := best[k]; !exists || cand.rankBits > prev.rankBits || (cand.rankBits == prev.rankBits && cand.row.RowID >= prev.row.RowID) {
			best[k] = cand
		}
	}
	if len(best) == 0 {
		return nil
	}
	type sessMeta struct {
		harness  string
		provider string
		model    string
		ttlSec   int
	}
	metaCache := make(map[string]sessMeta, len(best))
	lookupSess := func(sid string) sessMeta {
		if m, ok := metaCache[sid]; ok {
			return m
		}
		var m sessMeta
		_ = tx.QueryRow(`SELECT COALESCE(harness, ''), COALESCE(provider, ''), COALESCE(model, ''), COALESCE(last_cache_ttl_sec, 0) FROM sessions WHERE id = ? LIMIT 1`, sid).
			Scan(&m.harness, &m.provider, &m.model, &m.ttlSec)
		m.harness = strings.ToLower(strings.TrimSpace(m.harness))
		metaCache[sid] = m
		return m
	}

	stmt, err := tx.Prepare(projectTurnTelemetryIgnoreSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, c := range best {
		sm := lookupSess(k.sessionID)
		row, ok := normalizeTurnTelemetryRow(TurnTelemetryRow{
			SessionID:              k.sessionID,
			Turn:                   k.turn,
			BotID:                  c.row.BotID,
			Harness:                sm.harness,
			Provider:               sm.provider,
			Model:                  sm.model,
			InputTokens:            c.row.InputTokens,
			OutputTokens:           c.row.OutputTokens,
			CacheReadTokens:        int64(c.row.CacheReadTokens),
			CacheWriteTokens:       int64(c.row.CacheWriteTokens),
			ContextTokens:          c.row.ContextTokens,
			FirstStepContextTokens: c.row.FirstStepContextTokens,
			CacheHitRate:           c.hitRate,
			PassiveHit:             -1,
			IdleSec:                -1,
			EffectiveTTLSec:        sm.ttlSec,
			ColdReason:             c.row.ColdReason,
			HasTools:               c.hasTools,
			DurationMs:             c.row.DurationMs,
			OriginHost:             c.row.OriginHost,
			CreatedAt:              c.created,
		})
		if !ok {
			continue
		}
		if _, err := stmt.Exec(turnTelemetryExecArgs(row)...); err != nil {
			return err
		}
	}
	return nil
}

// backfillTurnTelemetryFromLegacy performs a one-time lightweight 30-day migration
// from legacy messages + sessions + cache_window_observations + context_rotations
// into turn_telemetry using INSERT OR IGNORE so any rows written by newer code
// are never overwritten.
func backfillTurnTelemetryFromLegacy(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationBackfillTurnTelemetry) {
		return nil
	}
	hasMsgs := tableHasAnyRow(db, "messages")
	hasObs := tableHasAnyRow(db, "cache_window_observations")
	if !hasMsgs && !hasObs {
		return setMetaMarker(db, metaKeyMigrationBackfillTurnTelemetry)
	}

	cutoff := formatFixedUTC(time.Now().UTC().AddDate(0, 0, -30))

	type turnKey struct {
		sessionID string
		turn      int
	}
	type rankedRow struct {
		row      TurnTelemetryRow
		id       int64
		rankBits uint8
	}
	byTurn := make(map[turnKey]rankedRow, 64)
	bySession := make(map[string][]turnKey, 16)
	firstTurnSessions := make(map[string]struct{}, 16)

	if hasMsgs {
		rows, err := db.Query(`
			SELECT
				m.id,
				m.session_id,
				m.turn,
				m.bot_id,
				COALESCE(s.harness, ''),
				COALESCE(s.provider, ''),
				COALESCE(s.model, ''),
				m.input_tokens,
				m.output_tokens,
				m.cache_read_tokens,
				m.cache_write_tokens,
				m.context_tokens,
				m.first_step_context_tokens,
				m.cache_hit_rate,
				COALESCE(s.last_cache_ttl_sec, 0),
				m.cold_reason,
				CASE WHEN TRIM(m.tools_json) NOT IN ('', '[]') THEN 1 ELSE 0 END,
				m.duration_ms,
				m.origin_host,
				m.created_at
			FROM messages m
			LEFT JOIN sessions s ON s.id = m.session_id
			WHERE m.created_at >= ?
			  AND m.session_id != ''
			  AND m.turn > 0
			  AND m.role IN ('assistant', 'internal', 'bot_out', 'agent_reply')
		`, cutoff)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var r TurnTelemetryRow
			var coldReason string
			var hasToolsInt int
			if err := rows.Scan(
				&id, &r.SessionID, &r.Turn, &r.BotID,
				&r.Harness, &r.Provider, &r.Model,
				&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens,
				&r.ContextTokens, &r.FirstStepContextTokens, &r.CacheHitRate,
				&r.EffectiveTTLSec, &coldReason, &hasToolsInt, &r.DurationMs,
				&r.OriginHost, &r.CreatedAt,
			); err != nil {
				_ = rows.Close()
				return err
			}
			r.ColdReason = NormalizeColdReason(coldReason)
			r.HasTools = hasToolsInt != 0
			r.PassiveHit = -1
			r.IdleSec = -1
			r.Harness = strings.ToLower(strings.TrimSpace(r.Harness))
			r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)

			hasEval := r.CacheHitRate > 0 || r.ContextTokens > 0 || r.FirstStepContextTokens > 0 || r.CacheReadTokens > 0 || r.CacheWriteTokens > 0
			hasCost := hasEval || r.InputTokens > 0 || r.OutputTokens > 0
			if r.CacheHitRate >= 0 && !hasEval {
				r.CacheHitRate = -1
			}
			var bits uint8
			if hasEval {
				bits |= 8
			}
			if hasCost {
				bits |= 4
			}
			if strings.TrimSpace(r.OriginHost) != "" {
				bits |= 2
			}
			if r.CacheHitRate >= 0 {
				bits |= 1
			}
			k := turnKey{sessionID: r.SessionID, turn: r.Turn}
			if prev, exists := byTurn[k]; exists {
				if bits < prev.rankBits || (bits == prev.rankBits && id <= prev.id) {
					continue
				}
			} else {
				bySession[r.SessionID] = append(bySession[r.SessionID], k)
				if r.Turn == 1 {
					firstTurnSessions[r.SessionID] = struct{}{}
				}
			}
			byTurn[k] = rankedRow{row: r, id: id, rankBits: bits}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()

		// Populate turn-1 prompt_var_est_tokens and prompt_noisy for backfilled sessions.
		if len(firstTurnSessions) > 0 {
			for sid := range firstTurnSessions {
				k := turnKey{sessionID: sid, turn: 1}
				ent, ok := byTurn[k]
				if !ok {
					continue
				}
				var promptText, mediaJSON string
				_ = db.QueryRow(`
					SELECT text, media_json
					FROM messages
					WHERE bot_id = ? AND session_id = ? AND role = 'user'
					ORDER BY created_at ASC, id ASC
					LIMIT 1
				`, ent.row.BotID, sid).Scan(&promptText, &mediaJSON)
				var seedChars, memChars int
				_ = db.QueryRow(`
					SELECT seed_chars, memory_snapshot_chars
					FROM context_rotations
					WHERE new_session_id = ? AND reason NOT IN ('auto_compact', 'pebble_compact', 'manual_compact')
					ORDER BY created_at DESC
					LIMIT 1
				`, sid).Scan(&seedChars, &memChars)
				mediaCount := countMediaJSONItems(mediaJSON)
				promptRunes := utf8.RuneCountInString(promptText)
				noisy := mediaCount > 0 || promptRunes > ColdStartNoisyPromptMaxRunes
				varEst := estimateColdStartVarTokens(seedChars, memChars) + EstimateMixedTextTokens(promptText)
				if noisy {
					varEst += mediaCount * ColdStartMediaTokenEstimate
				}
				ent.row.PromptVarEstTokens = varEst
				ent.row.PromptNoisy = noisy
				byTurn[k] = ent
			}
		}
	}

	var orphanRows []TurnTelemetryRow
	if hasObs {
		obsRows, err := db.Query(`
			SELECT id, bot_id, session_id, harness, provider, model, idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, created_at
			FROM cache_window_observations
			WHERE source = 'passive' AND created_at >= ?
			ORDER BY created_at ASC, id ASC
		`, cutoff)
		if err != nil {
			return err
		}
		for obsRows.Next() {
			var id int64
			var botID, sessionID, harnessName, provider, model, rotateDecision, createdAt string
			var idleSec, hitInt, ctxTokens int
			var cacheRead, cacheWrite int64
			if err := obsRows.Scan(&id, &botID, &sessionID, &harnessName, &provider, &model, &idleSec, &hitInt, &ctxTokens, &cacheRead, &cacheWrite, &rotateDecision, &createdAt); err != nil {
				_ = obsRows.Close()
				return err
			}
			normTS := NormalizeTimestampUTC(createdAt)
			obsTime, obsHasTime := parseFixedUTC(normTS)
			matched := false
			if sid := strings.TrimSpace(sessionID); sid != "" {
				if keys := bySession[sid]; len(keys) > 0 {
					bestIdx := -1
					bestDiff := math.MaxFloat64
					for idx, k := range keys {
						ent := byTurn[k]
						if ent.row.PassiveHit >= 0 || k.turn <= 1 {
							continue
						}
						rowTime, rowHasTime := parseFixedUTC(ent.row.CreatedAt)
						if obsHasTime && rowHasTime {
							diff := math.Abs(obsTime.Sub(rowTime).Seconds())
							if diff <= 120 && diff < bestDiff {
								bestDiff = diff
								bestIdx = idx
							}
						} else if bestIdx < 0 {
							bestIdx = idx
						}
					}
					if bestIdx >= 0 {
						k := keys[bestIdx]
						ent := byTurn[k]
						ent.row.PassiveHit = zzPick(hitInt != 0, 1, 0)
						ent.row.IdleSec = idleSec
						ent.row.RotateDecision = strings.TrimSpace(rotateDecision)
						if ent.row.Harness == "" {
							ent.row.Harness = strings.ToLower(strings.TrimSpace(harnessName))
						}
						if ent.row.Provider == "" {
							ent.row.Provider = strings.TrimSpace(provider)
						}
						if ent.row.Model == "" {
							ent.row.Model = strings.TrimSpace(model)
						}
						byTurn[k] = ent
						matched = true
					}
				}
			}
			if !matched {
				sid := strings.TrimSpace(sessionID)
				if sid == "" {
					sid = "legacy_obs_" + strconv.FormatInt(id, 10)
				}
				bid := strings.TrimSpace(botID)
				if bid == "" {
					bid = "_legacy"
				}
				orphanRows = append(orphanRows, TurnTelemetryRow{
					SessionID:        sid,
					Turn:             -int(id),
					BotID:            bid,
					Harness:          strings.ToLower(strings.TrimSpace(harnessName)),
					Provider:         strings.TrimSpace(provider),
					Model:            strings.TrimSpace(model),
					CacheReadTokens:  cacheRead,
					CacheWriteTokens: cacheWrite,
					ContextTokens:    ctxTokens,
					CacheHitRate:     -1,
					PassiveHit:       zzPick(hitInt != 0, 1, 0),
					IdleSec:          idleSec,
					RotateDecision:   strings.TrimSpace(rotateDecision),
					CreatedAt:        normTS,
				})
			}
		}
		if err := obsRows.Err(); err != nil {
			_ = obsRows.Close()
			return err
		}
		_ = obsRows.Close()
	}

	allRows := make([]TurnTelemetryRow, 0, len(byTurn)+len(orphanRows))
	for _, ent := range byTurn {
		allRows = append(allRows, ent.row)
	}
	allRows = append(allRows, orphanRows...)
	sort.Slice(allRows, func(i, j int) bool {
		if allRows[i].CreatedAt != allRows[j].CreatedAt {
			return allRows[i].CreatedAt < allRows[j].CreatedAt
		}
		if allRows[i].SessionID != allRows[j].SessionID {
			return allRows[i].SessionID < allRows[j].SessionID
		}
		return allRows[i].Turn < allRows[j].Turn
	})

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if len(allRows) > 0 {
		stmt, err := tx.Prepare(projectTurnTelemetryIgnoreSQL)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range allRows {
			norm, ok := normalizeTurnTelemetryRow(r)
			if !ok {
				continue
			}
			if _, err := stmt.Exec(turnTelemetryExecArgs(norm)...); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationBackfillTurnTelemetry); err != nil {
		return err
	}
	return tx.Commit()
}
