package state

import (
	"cmp"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

const sessionSelectCols = `
  id, bot_id, runtime_session_id, harness, provider, model, status, title,
  last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens,
  last_cache_read_tokens, last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at, last_cache_ttl_sec,
  created_at, last_active_at, ended_at
`

func (s *Store) Get(botID string) (SessionRecord, bool) {
	row := s.reader().QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`,
		botID,
	)
	rec, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, false
	}
	return rec, true
}
func (s *Store) GetSessionByID(sessionID string) (SessionRecord, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return SessionRecord{}, false
	}
	row := s.reader().QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE id = ?
		LIMIT 1
	`,
		sessionID,
	)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	row = s.reader().QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE runtime_session_id = ?
		ORDER BY rowid DESC LIMIT 1
	`,
		sessionID,
	)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	row = s.reader().QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE id = (
			SELECT owner_id
			FROM harness_bindings
			WHERE owner_kind = ? AND runtime_session_id = ?
			ORDER BY updated_at DESC LIMIT 1
		)
		LIMIT 1
	`,
		HarnessBindingOwnerSession, sessionID,
	)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	return SessionRecord{}, false
}
func switchSessionHarnessTx(tx *sql.Tx, existing SessionRecord, prevHarnessFallback, nextHarness, nextModel, now string) (SessionRecord, error) {
	outgoingHarness := strings.TrimSpace(nonEmpty(existing.Harness, prevHarnessFallback))
	nextHarness, nextModel = strings.TrimSpace(nextHarness), strings.TrimSpace(nextModel)
	if outgoingHarness != "" && outgoingHarness != nextHarness && strings.TrimSpace(existing.RuntimeSessionID) != "" {
		prevBinding, hasPrev, err := getHarnessBindingTx(tx, HarnessBindingOwnerSession, existing.ID, outgoingHarness)
		if err != nil {
			return SessionRecord{}, err
		}
		needsSave := !hasPrev || prevBinding.RuntimeSessionID != strings.TrimSpace(existing.RuntimeSessionID) || existing.LastContextTokens != prevBinding.LastContextTokens || existing.LastContextWindowTokens != prevBinding.LastContextWindowTokens || (existing.Provider != "" && existing.Provider != prevBinding.LastProvider) || (existing.Model != "" && existing.Model != prevBinding.LastModel) || (existing.LastCacheTouchAt != "" && existing.LastCacheTouchAt > prevBinding.LastCacheTouchAt)
		if needsSave {
			latestSeq, err := latestSessionMessageSeqTx(tx, existing.ID)
			if err != nil {
				return SessionRecord{}, err
			}
			seq := latestSeq
			if hasPrev && prevBinding.LastSyncedSeq > seq {
				seq = prevBinding.LastSyncedSeq
			}
			savedContextTokens := existing.LastContextTokens
			if savedContextTokens == 0 && hasPrev {
				savedContextTokens = prevBinding.LastContextTokens
			}
			savedWindowTokens := existing.LastContextWindowTokens
			if savedWindowTokens == 0 && hasPrev {
				savedWindowTokens = prevBinding.LastContextWindowTokens
			}
			if err := upsertHarnessBindingTx(tx, HarnessBinding{OwnerKind: HarnessBindingOwnerSession, OwnerID: existing.ID, Harness: outgoingHarness, RuntimeSessionID: existing.RuntimeSessionID, LastSyncedSeq: seq, LastProvider: nonEmpty(existing.Provider, prevBinding.LastProvider), LastModel: nonEmpty(existing.Model, prevBinding.LastModel), LastContextTokens: savedContextTokens, LastContextWindowTokens: savedWindowTokens, LastCacheTouchAt: nonEmpty(existing.LastCacheTouchAt, prevBinding.LastCacheTouchAt), LastCacheTTLSec: maxIntVal(existing.LastCacheTTLSec, prevBinding.LastCacheTTLSec), UpdatedAt: now}); err != nil {
				return SessionRecord{}, err
			}
		}
	}
	incoming, hasIncoming, err := getHarnessBindingTx(tx, HarnessBindingOwnerSession, existing.ID, nextHarness)
	if err != nil {
		return SessionRecord{}, err
	}
	nextRuntime, nextCacheTouch, nextCacheTTL, nextProvider, nextContextTokens, nextContextWindowTokens, resolvedModel := "", "", 0, "", 0, 0, nextModel
	if hasIncoming {
		nextRuntime, nextCacheTouch, nextCacheTTL, nextProvider, nextContextTokens, nextContextWindowTokens, resolvedModel = incoming.RuntimeSessionID, incoming.LastCacheTouchAt, incoming.LastCacheTTLSec, incoming.LastProvider, incoming.LastContextTokens, incoming.LastContextWindowTokens, cmp.Or(resolvedModel, incoming.LastModel)
	}
	if _, err := tx.Exec(
		`
		UPDATE sessions
		SET harness = ?, provider = ?, model = ?, runtime_session_id = ?,
		    last_cache_read_tokens = 0, last_cache_write_tokens = 0,
		    last_context_tokens = ?, last_context_window_tokens = ?,
		    last_cache_touch_at = ?, last_cache_ttl_sec = ?
		WHERE id = ?
	`,
		nextHarness, nextProvider, resolvedModel, nextRuntime, nextContextTokens, nextContextWindowTokens, nextCacheTouch, nextCacheTTL, existing.ID,
	); err != nil {
		return SessionRecord{}, err
	}
	existing.Harness, existing.Provider, existing.Model, existing.RuntimeSessionID = nextHarness, nextProvider, resolvedModel, nextRuntime
	existing.SessionID = nonEmpty(nextRuntime, existing.ID)
	existing.LastCacheReadTokens, existing.LastCacheWriteTokens, existing.LastContextTokens, existing.LastContextWindowTokens, existing.LastCacheTouchAt, existing.LastCacheTTLSec = 0, 0, nextContextTokens, nextContextWindowTokens, nextCacheTouch, nextCacheTTL
	return existing, nil
}
func maxIntVal(a, b int) int { return zzPick(a > b, a, b) }
func (s *Store) SwitchActiveSessionHarness(botID, prevHarness, nextHarness, nextModel string) (SessionRecord, bool, error) {
	if s == nil || s.db == nil {
		return SessionRecord{}, false, nil
	}
	nextHarness, nextModel = strings.TrimSpace(nextHarness), strings.TrimSpace(nextModel)
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`,
		botID,
	)
	existing, err := scanSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, false, nil
	}
	if err != nil {
		return SessionRecord{}, false, err
	}
	if existing.Harness != "" && nextHarness != "" && existing.Harness == nextHarness {
		if nextModel != "" && existing.Model != nextModel {
			if _, err := tx.Exec(`UPDATE sessions SET model = ? WHERE id = ?`, nextModel, existing.ID); err != nil {
				return SessionRecord{}, false, err
			}
			existing.Model = nextModel
		}
		if err := tx.Commit(); err != nil {
			return SessionRecord{}, false, err
		}
		return existing, true, nil
	}
	updated, err := switchSessionHarnessTx(tx, existing, prevHarness, nextHarness, nextModel, now)
	if err != nil {
		return SessionRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	return updated, true, nil
}
func (s *Store) ClearSessionHarnessRuntime(sessionID, harness string) error {
	if s == nil || s.db == nil {
		return nil
	}
	sessionID, harness = strings.TrimSpace(sessionID), strings.TrimSpace(harness)
	if sessionID == "" || harness == "" {
		return nil
	}
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`
		UPDATE harness_bindings
		SET runtime_session_id = '', last_synced_seq = 0, last_provider = '',
		    last_context_tokens = 0, last_context_window_tokens = 0,
		    last_cache_touch_at = '', last_cache_ttl_sec = 0, updated_at = ?
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`,
		now, HarnessBindingOwnerSession, sessionID, harness,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`
		UPDATE sessions
		SET runtime_session_id = '', last_context_tokens = 0, last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE id = ? AND harness = ?
	`,
		sessionID, harness,
	); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) InvalidateActiveSessionModelContext(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return nil
	}
	_, err := s.db.Exec(
		`
		UPDATE sessions
		SET last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE bot_id = ? AND status = 'active'
	`,
		botID,
	)
	return err
}
func (s *Store) EnsureActiveSession(botID, harness, model string) (SessionRecord, error) {
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`,
		botID,
	)
	existing, err := scanSessionRow(row)
	if err == nil {
		if existing.Harness != "" && harness != "" && existing.Harness != harness {
			updated, err := switchSessionHarnessTx(tx, existing, existing.Harness, harness, model, formatFixedUTC(time.Now()))
			if err != nil {
				return SessionRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return SessionRecord{}, err
			}
			return updated, nil
		}
		if (existing.Harness == "" && harness != "") || (existing.TurnCount == 0 && existing.RuntimeSessionID == "" && model != "" && existing.Model != model) {
			nextHarness, nextModel := nonEmpty(existing.Harness, harness), existing.Model
			if existing.TurnCount == 0 && existing.RuntimeSessionID == "" && model != "" {
				nextModel = model
			}
			_, _ = tx.Exec(`UPDATE sessions SET harness = ?, model = ? WHERE id = ?`, nextHarness, nextModel, existing.ID)
			existing.Harness, existing.Model = nextHarness, nextModel
		}
		if err := tx.Commit(); err != nil {
			return SessionRecord{}, err
		}
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, err
	}
	hubID := newSessionID()
	if _, err := tx.Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, created_at, last_active_at, ended_at)
		VALUES (?, ?, '', ?, ?, 'active', '', '', '', 0, 0, 0, ?, ?, '')
	`, hubID, botID, harness, model, now, now); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	return SessionRecord{ID: hubID, BotID: botID, SessionID: hubID, Harness: harness, Model: model, Status: "active", CreatedAt: now, LastActiveAt: now}, nil
}
func (s *Store) LatestArchivedSession(botID string) (SessionRecord, bool) {
	row := s.reader().QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status != 'active'
		ORDER BY CASE WHEN ended_at != '' THEN ended_at ELSE last_active_at END DESC, rowid DESC
		LIMIT 1
	`,
		botID,
	)
	rec, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, false
	}
	return rec, true
}
func (s *Store) ArchivedCount(botID string) int {
	var n int
	_ = s.reader().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id = ? AND status != 'active'`, botID).Scan(&n)
	return n
}
func (s *Store) RecordTurn(botID, runtimeSessionID string, costUSD float64) (SessionRecord, error) {
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`,
		botID,
	)
	existing, err := scanSessionRow(row)
	if err == nil {
		if existing.RuntimeSessionID == "" || existing.RuntimeSessionID == runtimeSessionID || runtimeSessionID == "" {
			nextRuntime, nextCost, nextTurns := nonEmpty(runtimeSessionID, existing.RuntimeSessionID), roundCost(existing.TotalCostUSD+costUSD), existing.TurnCount+1
			if _, err := tx.Exec(
				`
				UPDATE sessions
				SET runtime_session_id = ?, last_active_at = ?, last_cache_touch_at = ?, turn_count = ?, total_cost_usd = ?
				WHERE id = ?
			`,
				nextRuntime, now, now, nextTurns, nextCost, existing.ID,
			); err != nil {
				return SessionRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return SessionRecord{}, err
			}
			existing.RuntimeSessionID = nextRuntime
			existing.SessionID = nonEmpty(nextRuntime, existing.ID)
			existing.LastActiveAt, existing.LastCacheTouchAt, existing.TurnCount, existing.TotalCostUSD = now, now, nextTurns, nextCost
			return existing, nil
		}
		if _, err := tx.Exec(
			`
			UPDATE sessions
			SET status = 'superseded', ended_at = ?
			WHERE id = ?
		`,
			now, existing.ID,
		); err != nil {
			return SessionRecord{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, err
	}
	hubID, cost := newSessionID(), roundCost(costUSD)
	if _, err := tx.Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, last_cache_touch_at, created_at, last_active_at, ended_at)
		VALUES (?, ?, ?, '', '', 'active', '', '', '', 1, ?, 0, ?, ?, ?, '')
	`, hubID, botID, runtimeSessionID, cost, now, now, now); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	return SessionRecord{ID: hubID, BotID: botID, SessionID: nonEmpty(runtimeSessionID, hubID), RuntimeSessionID: runtimeSessionID, Status: "active", CreatedAt: now, LastActiveAt: now, LastCacheTouchAt: now, TurnCount: 1, TotalCostUSD: cost}, nil
}
func (s *Store) RecordTurnDetail(sessionID string, upd TurnRecordUpdate) (SessionRecord, error) {
	now := NormalizeTimestampUTC(upd.TouchAt)
	if now == "" {
		now = formatFixedUTC(time.Now())
	}
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(`SELECT `+sessionSelectCols+` FROM sessions WHERE id = ? LIMIT 1`, sessionID)
	existing, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, err
	}
	nextRuntime, nextHarness, nextProvider := nonEmpty(upd.RuntimeSessionID, existing.RuntimeSessionID), nonEmpty(upd.Harness, existing.Harness), nonEmpty(upd.Provider, existing.Provider)
	if upd.Provider == "" && upd.Model != "" && existing.Model != "" && upd.Model != existing.Model {
		nextProvider = ""
	}
	nextModel, nextTitle := nonEmpty(upd.Model, existing.Model), existing.Title
	if nextTitle == "" && upd.PromptTitle != "" {
		nextTitle = firstLineSummary(upd.PromptTitle, 120)
	}
	nextTurns, nextCacheRead, nextCacheWrite, nextContext, nextContextWindow := existing.TurnCount, existing.LastCacheReadTokens, existing.LastCacheWriteTokens, existing.LastContextTokens, existing.LastContextWindowTokens
	if upd.ContextWindowTokens > 0 {
		nextContextWindow = upd.ContextWindowTokens
	} else if upd.ClearContextWindow {
		nextContextWindow = 0
	}
	nextCacheTouchAt, nextCacheTTLSec := existing.LastCacheTouchAt, existing.LastCacheTTLSec
	if upd.IncrementTurn {
		nextTurns++
		hasLLMUsage := upd.ContextTokens > 0 || upd.InputTokens > 0 || upd.CacheReadTokens > 0 || upd.CacheWriteTokens > 0
		if upd.ClearCacheTouchAt {
			nextCacheTouchAt, nextCacheRead, nextCacheWrite, nextCacheTTLSec = "", 0, 0, 0
		} else if hasLLMUsage {
			nextCacheTouchAt, nextCacheRead, nextCacheWrite = now, upd.CacheReadTokens, upd.CacheWriteTokens
		}
		if upd.ClearCacheTTLSec {
			nextCacheTTLSec = 0
		} else if upd.CacheTTLSec > 0 {
			nextCacheTTLSec = upd.CacheTTLSec
		}
		if upd.ContextTokens > 0 {
			nextContext = upd.ContextTokens
		} else if upd.ClearContextTokens {
			nextContext = 0
		} else if hasLLMUsage && !upd.ContextUnknown {
			nextContext = upd.InputTokens + upd.CacheReadTokens + upd.CacheWriteTokens
		}
	} else {
		if upd.ClearCacheTouchAt {
			nextCacheTouchAt, nextCacheRead, nextCacheWrite, nextCacheTTLSec = "", 0, 0, 0
		} else {
			if upd.CacheReadTokens > 0 {
				nextCacheRead = upd.CacheReadTokens
			}
			if upd.CacheWriteTokens > 0 {
				nextCacheWrite = upd.CacheWriteTokens
			}
		}
		if upd.ClearCacheTTLSec {
			nextCacheTTLSec = 0
		} else if upd.CacheTTLSec > 0 {
			nextCacheTTLSec = upd.CacheTTLSec
		}
		if upd.ContextTokens > 0 {
			nextContext = upd.ContextTokens
		} else if upd.ClearContextTokens {
			nextContext = 0
		}
	}
	nextCost, nextInput := roundCost(existing.TotalCostUSD+upd.CostUSD), existing.LastInputTokens
	if upd.InputTokens > 0 {
		nextInput = upd.InputTokens
	}
	if _, err := tx.Exec(
		`
		UPDATE sessions
		SET runtime_session_id = ?, harness = ?, provider = ?, model = ?, title = ?,
		    last_active_at = ?, turn_count = ?, total_cost_usd = ?, last_input_tokens = ?,
		    last_cache_read_tokens = ?, last_cache_write_tokens = ?, last_context_tokens = ?,
		    last_context_window_tokens = ?, last_cache_touch_at = ?, last_cache_ttl_sec = ?
		WHERE id = ?
	`,
		nextRuntime, nextHarness, nextProvider, nextModel, nextTitle, now, nextTurns, nextCost, nextInput, nextCacheRead, nextCacheWrite, nextContext, nextContextWindow, nextCacheTouchAt, nextCacheTTLSec, existing.ID,
	); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	existing.RuntimeSessionID = nextRuntime
	existing.SessionID = nonEmpty(nextRuntime, existing.ID)
	existing.Harness, existing.Provider, existing.Model, existing.Title, existing.LastActiveAt, existing.TurnCount, existing.TotalCostUSD, existing.LastInputTokens = nextHarness, nextProvider, nextModel, nextTitle, now, nextTurns, nextCost, nextInput
	existing.LastCacheReadTokens, existing.LastCacheWriteTokens, existing.LastContextTokens, existing.LastContextWindowTokens, existing.LastCacheTouchAt, existing.LastCacheTTLSec = nextCacheRead, nextCacheWrite, nextContext, nextContextWindow, nextCacheTouchAt, nextCacheTTLSec
	return existing, nil
}
func (s *Store) ArchiveActive(botID, status, lastError, handoffNote string) (SessionRecord, bool, error) {
	if status == "" || status == "active" {
		status = "reset"
	}
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`,
		botID,
	)
	prev, err := scanSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, false, nil
	}
	if err != nil {
		return SessionRecord{}, false, err
	}
	if _, err := tx.Exec(
		`
		UPDATE sessions
		SET status = ?, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END,
		    handoff_note = CASE WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ?
	`,
		status, lastError, lastError, handoffNote, handoffNote, now, prev.ID,
	); err != nil {
		return SessionRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	prev.Status = status
	if lastError != "" {
		prev.LastError = lastError
	}
	if handoffNote != "" {
		prev.HandoffNote = handoffNote
	}
	prev.EndedAt = now
	return prev, true, nil
}
func (s *Store) ArchiveSessionByID(sessionID, status, lastError, handoffNote string) (SessionRecord, bool, error) {
	if status == "" || status == "active" {
		status = "reset"
	}
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(`SELECT `+sessionSelectCols+` FROM sessions WHERE id = ? AND status = 'active' LIMIT 1`, sessionID)
	prev, err := scanSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, false, nil
	}
	if err != nil {
		return SessionRecord{}, false, err
	}
	if _, err := tx.Exec(
		`
		UPDATE sessions
		SET status = ?, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END,
		    handoff_note = CASE WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ? AND status = 'active'
	`,
		status, lastError, lastError, handoffNote, handoffNote, now, prev.ID,
	); err != nil {
		return SessionRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	prev.Status = status
	if lastError != "" {
		prev.LastError = lastError
	}
	if handoffNote != "" {
		prev.HandoffNote = handoffNote
	}
	prev.EndedAt = now
	return prev, true, nil
}
func (s *Store) Reset(botID string) (SessionRecord, bool, error) {
	return s.ArchiveActive(botID, "reset", "", "")
}

type SyncSessionRow struct {
	ID           string  `json:"id"`
	BotID        string  `json:"botId"`
	Title        string  `json:"title,omitempty"`
	Status       string  `json:"status,omitempty"`
	HandoffNote  string  `json:"handoffNote,omitempty"`
	LastError    string  `json:"lastError,omitempty"`
	CreatedAt    string  `json:"createdAt"`
	LastActiveAt string  `json:"lastActiveAt"`
	EndedAt      string  `json:"endedAt,omitempty"`
	TurnCount    int     `json:"turnCount,omitempty"`
	CostUSD      float64 `json:"costUsd,omitempty"`
	Harness      string  `json:"harness,omitempty"`
	Model        string  `json:"model,omitempty"`
}

func FormatSessionSyncCursor(ts, id string) string { return FormatRoutineRunCursor(ts, id) }
func ParseSessionSyncCursor(cursor string) (ts string, id string, hasID bool) {
	return ParseRoutineRunCursor(cursor)
}
func CompareSessionSyncCursor(a, b string) int { return CompareRoutineRunCursor(a, b) }
func sessionSyncWatermarkTS(row SyncSessionRow) string {
	best := NormalizeTimestampUTC(row.CreatedAt)
	if la := NormalizeTimestampUTC(row.LastActiveAt); la > best {
		best = la
	}
	if ea := NormalizeTimestampUTC(row.EndedAt); ea > best {
		best = ea
	}
	return best
}
func (s *Store) ExportSessionsSince(afterCursor string, limit int) ([]SyncSessionRow, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterID, hasID := ParseSessionSyncCursor(afterCursor)
	rows, err := s.reader().Query(`
		SELECT id, bot_id, title, status, handoff_note, last_error,
		       created_at, last_active_at, ended_at, turn_count, total_cost_usd,
		       harness, model
		FROM sessions
	`)
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()
	type stamped struct {
		row SyncSessionRow
		ts  string
	}
	var matched []stamped
	for rows.Next() {
		var r SyncSessionRow
		if err := rows.Scan(&r.ID, &r.BotID, &r.Title, &r.Status, &r.HandoffNote, &r.LastError, &r.CreatedAt, &r.LastActiveAt, &r.EndedAt, &r.TurnCount, &r.CostUSD, &r.Harness, &r.Model); err != nil {
			return nil, afterCursor, err
		}
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
		r.LastActiveAt = NormalizeTimestampUTC(r.LastActiveAt)
		r.EndedAt = NormalizeTimestampUTC(r.EndedAt)
		ts := sessionSyncWatermarkTS(r)
		if afterTS != "" {
			if hasID {
				if ts < afterTS || (ts == afterTS && r.ID <= afterID) {
					continue
				}
			} else if ts <= afterTS {
				continue
			}
		}
		matched = append(matched, stamped{row: r, ts: ts})
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].ts != matched[j].ts {
			return matched[i].ts < matched[j].ts
		}
		return matched[i].row.ID < matched[j].row.ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out, next := make([]SyncSessionRow, len(matched)), afterCursor
	for i, m := range matched {
		out[i] = m.row
	}
	if len(matched) > 0 {
		last := matched[len(matched)-1]
		next = FormatSessionSyncCursor(last.ts, last.row.ID)
	}
	return out, next, nil
}
func (s *Store) ExportSessionsByIDs(ids []string) ([]SyncSessionRow, error) {
	if s == nil || s.reader() == nil || len(ids) == 0 {
		return nil, nil
	}
	seen, args, placeholders := make(map[string]bool, len(ids)), make([]any, 0, len(ids)), make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id], args, placeholders = true, append(args, id), append(placeholders, "?")
	}
	if len(args) == 0 {
		return nil, nil
	}
	rows, err := s.reader().Query(
		`
		SELECT id, bot_id, title, status, handoff_note, last_error,
		       created_at, last_active_at, ended_at, turn_count, total_cost_usd,
		       harness, model
		FROM sessions
		WHERE id IN (`+strings.Join(placeholders, ",")+`)
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncSessionRow
	for rows.Next() {
		var r SyncSessionRow
		if err := rows.Scan(&r.ID, &r.BotID, &r.Title, &r.Status, &r.HandoffNote, &r.LastError, &r.CreatedAt, &r.LastActiveAt, &r.EndedAt, &r.TurnCount, &r.CostUSD, &r.Harness, &r.Model); err != nil {
			return nil, err
		}
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
		r.LastActiveAt = NormalizeTimestampUTC(r.LastActiveAt)
		r.EndedAt = NormalizeTimestampUTC(r.EndedAt)
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) ImportSessions(rows []SyncSessionRow) (int, error) {
	if s == nil || s.db == nil || len(rows) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	selStmt, err := tx.Prepare(`
		SELECT runtime_session_id, harness, model, status, title, last_error,
		       handoff_note, turn_count, total_cost_usd, created_at, last_active_at, ended_at
		FROM sessions
		WHERE id = ?
		LIMIT 1
	`)
	if err != nil {
		return 0, err
	}
	defer selStmt.Close()
	insStmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO sessions(
			id, bot_id, runtime_session_id, harness, model, status, title,
			last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens,
			created_at, last_active_at, ended_at
		) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer insStmt.Close()
	updStmt, err := tx.Prepare(`
		UPDATE sessions
		SET harness = ?, model = ?, status = ?, title = ?, last_error = ?,
		    handoff_note = ?, turn_count = ?, total_cost_usd = ?,
		    created_at = ?, last_active_at = ?, ended_at = ?
		WHERE id = ?
	`)
	if err != nil {
		return 0, err
	}
	defer updStmt.Close()
	now, applied := formatFixedUTC(time.Now()), 0
	for _, r := range rows {
		id, botID := strings.TrimSpace(r.ID), strings.TrimSpace(r.BotID)
		if id == "" || botID == "" {
			continue
		}
		rStatus, rCreated := cmp.Or(strings.TrimSpace(r.Status), "active"), NormalizeTimestampUTC(r.CreatedAt)
		rCreated = cmp.Or(rCreated, now)
		rLast := NormalizeTimestampUTC(r.LastActiveAt)
		rLast = cmp.Or(rLast, rCreated)
		rEnded, rTurns, rCost, rHarness, rModel := NormalizeTimestampUTC(r.EndedAt), max(0, r.TurnCount), roundCost(max(0, r.CostUSD)), strings.TrimSpace(r.Harness), strings.TrimSpace(r.Model)
		var lRuntime, lHarness, lModel, lStatus, lTitle, lLastErr, lHandoff string
		var lTurns int
		var lCost float64
		var lCreatedRaw, lLastRaw, lEndedRaw string
		scanErr := selStmt.QueryRow(id).Scan(&lRuntime, &lHarness, &lModel, &lStatus, &lTitle, &lLastErr, &lHandoff, &lTurns, &lCost, &lCreatedRaw, &lLastRaw, &lEndedRaw)
		if errors.Is(scanErr, sql.ErrNoRows) {
			res, err := insStmt.Exec(id, botID, rHarness, rModel, rStatus, r.Title, r.LastError, r.HandoffNote, rTurns, rCost, rCreated, rLast, rEnded)
			if err != nil {
				return 0, err
			}
			if n, err := res.RowsAffected(); err == nil && n > 0 {
				applied += int(n)
			}
			continue
		}
		if scanErr != nil {
			return 0, scanErr
		}
		lCreated, lLast, lEnded := NormalizeTimestampUTC(lCreatedRaw), NormalizeTimestampUTC(lLastRaw), NormalizeTimestampUTC(lEndedRaw)
		nextCreated := lCreated
		if nextCreated == "" || (rCreated != "" && rCreated < nextCreated) {
			nextCreated = rCreated
		}
		nextLast, remoteNewer := lLast, rLast > lLast
		if remoteNewer {
			nextLast = rLast
		}
		nextStatus, nextEnded := lStatus, lEnded
		if lStatus == "active" && rStatus != "active" {
			remoteArchiveTS := rEnded
			remoteArchiveTS = cmp.Or(remoteArchiveTS, rLast)
			if remoteArchiveTS >= lLast {
				nextStatus, nextEnded = rStatus, zzPick(rEnded != "", rEnded, nextLast)
			}
		} else if lStatus != "active" && lEnded == "" && rEnded != "" {
			nextEnded = rEnded
		}
		nextTitle := lTitle
		if r.Title != "" && (lTitle == "" || remoteNewer) {
			nextTitle = r.Title
		}
		nextHandoff := lHandoff
		if r.HandoffNote != "" && (lHandoff == "" || remoteNewer || (lStatus == "active" && nextStatus != "active")) {
			nextHandoff = r.HandoffNote
		}
		nextLastErr := lLastErr
		if r.LastError != "" && (lLastErr == "" || remoteNewer) {
			nextLastErr = r.LastError
		}
		nextTurns, nextCost, nextHarness, nextModel := max(lTurns, rTurns), roundCost(max(lCost, rCost)), lHarness, lModel
		if strings.TrimSpace(lRuntime) == "" {
			if rHarness != "" && (lHarness == "" || remoteNewer) {
				nextHarness = rHarness
			}
			if rModel != "" && (lModel == "" || remoteNewer) {
				nextModel = rModel
			}
		}
		if nextHarness == lHarness && nextModel == lModel && nextStatus == lStatus && nextTitle == lTitle && nextLastErr == lLastErr && nextHandoff == lHandoff && nextTurns == lTurns && nextCost == roundCost(lCost) && nextCreated == lCreatedRaw && nextLast == lLastRaw && nextEnded == lEndedRaw {
			continue
		}
		if _, err := updStmt.Exec(nextHarness, nextModel, nextStatus, nextTitle, nextLastErr, nextHandoff, nextTurns, nextCost, nextCreated, nextLast, nextEnded, id); err != nil {
			return 0, err
		}
		applied++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return applied, nil
}
