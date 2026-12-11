package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const sessionSelectCols = `
  id, bot_id, runtime_session_id, harness, provider, model, status, title,
  last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens,
  last_cache_read_tokens, last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at,
  created_at, last_active_at, ended_at
`

func (s *Store) Get(botID string) (SessionRecord, bool) {
	row := s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`, botID)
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
	row := s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE id = ?
		LIMIT 1
	`, sessionID)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	row = s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE runtime_session_id = ?
		ORDER BY rowid DESC LIMIT 1
	`, sessionID)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	row = s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE id = (
			SELECT owner_id
			FROM harness_bindings
			WHERE owner_kind = ? AND runtime_session_id = ?
			ORDER BY updated_at DESC LIMIT 1
		)
		LIMIT 1
	`, HarnessBindingOwnerSession, sessionID)
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	return SessionRecord{}, false
}

func switchSessionHarnessTx(tx *sql.Tx, existing SessionRecord, prevHarnessFallback, nextHarness, nextModel, now string) (SessionRecord, error) {
	outgoingHarness := strings.TrimSpace(nonEmpty(existing.Harness, prevHarnessFallback))
	nextHarness = strings.TrimSpace(nextHarness)
	nextModel = strings.TrimSpace(nextModel)

	if outgoingHarness != "" && outgoingHarness != nextHarness && strings.TrimSpace(existing.RuntimeSessionID) != "" {
		prevBinding, hasPrev, err := getHarnessBindingTx(tx, HarnessBindingOwnerSession, existing.ID, outgoingHarness)
		if err != nil {
			return SessionRecord{}, err
		}
		needsSave := !hasPrev ||
			prevBinding.RuntimeSessionID != strings.TrimSpace(existing.RuntimeSessionID) ||
			(existing.LastCacheTouchAt != "" && existing.LastCacheTouchAt > prevBinding.LastCacheTouchAt)
		if needsSave {
			latestSeq, err := latestSessionMessageSeqTx(tx, existing.ID)
			if err != nil {
				return SessionRecord{}, err
			}
			seq := latestSeq
			if hasPrev && prevBinding.LastSyncedSeq > seq {
				seq = prevBinding.LastSyncedSeq
			}
			if err := upsertHarnessBindingTx(tx, HarnessBinding{
				OwnerKind:        HarnessBindingOwnerSession,
				OwnerID:          existing.ID,
				Harness:          outgoingHarness,
				RuntimeSessionID: existing.RuntimeSessionID,
				LastSyncedSeq:    seq,
				LastModel:        nonEmpty(existing.Model, prevBinding.LastModel),
				LastCacheTouchAt: nonEmpty(existing.LastCacheTouchAt, prevBinding.LastCacheTouchAt),
				UpdatedAt:        now,
			}); err != nil {
				return SessionRecord{}, err
			}
		}
	}

	incoming, hasIncoming, err := getHarnessBindingTx(tx, HarnessBindingOwnerSession, existing.ID, nextHarness)
	if err != nil {
		return SessionRecord{}, err
	}
	nextRuntime := ""
	nextCacheTouch := ""
	resolvedModel := nextModel
	if hasIncoming {
		nextRuntime = incoming.RuntimeSessionID
		nextCacheTouch = incoming.LastCacheTouchAt
		if resolvedModel == "" {
			resolvedModel = incoming.LastModel
		}
	}

	if _, err := tx.Exec(`
		UPDATE sessions
		SET harness = ?, provider = '', model = ?, runtime_session_id = ?,
		    last_cache_read_tokens = 0, last_cache_write_tokens = 0,
		    last_context_tokens = 0, last_context_window_tokens = 0,
		    last_cache_touch_at = ?
		WHERE id = ?
	`, nextHarness, resolvedModel, nextRuntime, nextCacheTouch, existing.ID); err != nil {
		return SessionRecord{}, err
	}

	existing.Harness = nextHarness
	existing.Provider = ""
	existing.Model = resolvedModel
	existing.RuntimeSessionID = nextRuntime
	existing.SessionID = nonEmpty(nextRuntime, existing.ID)
	existing.LastCacheReadTokens = 0
	existing.LastCacheWriteTokens = 0
	existing.LastContextTokens = 0
	existing.LastContextWindowTokens = 0
	existing.LastCacheTouchAt = nextCacheTouch
	return existing, nil
}

// SwitchActiveSessionHarness updates the bot's active logical session in place
// to point at nextHarness without archiving the session. The outgoing harness's
// binding is preserved in harness_bindings and any existing binding for
// nextHarness is loaded back onto the session row.
func (s *Store) SwitchActiveSessionHarness(botID, prevHarness, nextHarness, nextModel string) (SessionRecord, bool, error) {
	if s == nil || s.db == nil {
		return SessionRecord{}, false, nil
	}
	nextHarness = strings.TrimSpace(nextHarness)
	nextModel = strings.TrimSpace(nextModel)
	now := formatFixedUTC(time.Now())

	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`, botID)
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

// ClearSessionHarnessRuntime clears the stored native runtime session ID and
// sync cursor for (sessionID, harness) so the next turn retries cleanly with a
// fresh native harness session on the same logical session.
func (s *Store) ClearSessionHarnessRuntime(sessionID, harness string) error {
	if s == nil || s.db == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	harness = strings.TrimSpace(harness)
	if sessionID == "" || harness == "" {
		return nil
	}
	now := formatFixedUTC(time.Now())

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		UPDATE harness_bindings
		SET runtime_session_id = '', last_synced_seq = 0, last_cache_touch_at = '', updated_at = ?
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`, now, HarnessBindingOwnerSession, sessionID, harness); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE sessions
		SET runtime_session_id = '', last_cache_touch_at = ''
		WHERE id = ? AND harness = ?
	`, sessionID, harness); err != nil {
		return err
	}
	return tx.Commit()
}

// EnsureActiveSession returns the active session for botID, creating a new Hub
// session row if none exists. If an active session exists on a different
// harness, it switches the active harness binding in place while keeping the
// logical session continuous.
func (s *Store) EnsureActiveSession(botID, harness, model string) (SessionRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`, botID)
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
		if (existing.Harness == "" && harness != "") || (model != "" && existing.Model != model) {
			nextHarness := nonEmpty(existing.Harness, harness)
			nextModel := nonEmpty(model, existing.Model)
			_, _ = tx.Exec(`UPDATE sessions SET harness = ?, model = ? WHERE id = ?`, nextHarness, nextModel, existing.ID)
			existing.Harness = nextHarness
			existing.Model = nextModel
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
	return SessionRecord{
		ID:           hubID,
		BotID:        botID,
		SessionID:    hubID,
		Harness:      harness,
		Model:        model,
		Status:       "active",
		CreatedAt:    now,
		LastActiveAt: now,
	}, nil
}

// LatestArchivedSession returns the most recently ended non-active session for botID.
func (s *Store) LatestArchivedSession(botID string) (SessionRecord, bool) {
	row := s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status != 'active'
		ORDER BY CASE WHEN ended_at != '' THEN ended_at ELSE last_active_at END DESC, rowid DESC
		LIMIT 1
	`, botID)
	rec, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, false
	}
	return rec, true
}

// ArchivedCount returns the number of archived (non-active) sessions for botID.
func (s *Store) ArchivedCount(botID string) int {
	var n int
	_ = s.reader().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id = ? AND status != 'active'`, botID).Scan(&n)
	return n
}

func (s *Store) RecordTurn(botID, runtimeSessionID string, costUSD float64) (SessionRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`, botID)
	existing, err := scanSessionRow(row)
	if err == nil {
		if existing.RuntimeSessionID == "" || existing.RuntimeSessionID == runtimeSessionID || runtimeSessionID == "" {
			nextRuntime := nonEmpty(runtimeSessionID, existing.RuntimeSessionID)
			nextCost := roundCost(existing.TotalCostUSD + costUSD)
			nextTurns := existing.TurnCount + 1
			if _, err := tx.Exec(`
				UPDATE sessions
				SET runtime_session_id = ?, last_active_at = ?, last_cache_touch_at = ?, turn_count = ?, total_cost_usd = ?
				WHERE id = ?
			`, nextRuntime, now, now, nextTurns, nextCost, existing.ID); err != nil {
				return SessionRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return SessionRecord{}, err
			}
			existing.RuntimeSessionID = nextRuntime
			existing.SessionID = nonEmpty(nextRuntime, existing.ID)
			existing.LastActiveAt = now
			existing.LastCacheTouchAt = now
			existing.TurnCount = nextTurns
			existing.TotalCostUSD = nextCost
			return existing, nil
		}
		// Runtime session ID changed under our feet: archive old as superseded.
		if _, err := tx.Exec(`
			UPDATE sessions
			SET status = 'superseded', ended_at = ?
			WHERE id = ?
		`, now, existing.ID); err != nil {
			return SessionRecord{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, err
	}

	hubID := newSessionID()
	cost := roundCost(costUSD)
	if _, err := tx.Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, last_cache_touch_at, created_at, last_active_at, ended_at)
		VALUES (?, ?, ?, '', '', 'active', '', '', '', 1, ?, 0, ?, ?, ?, '')
	`, hubID, botID, runtimeSessionID, cost, now, now, now); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	return SessionRecord{
		ID:               hubID,
		BotID:            botID,
		SessionID:        nonEmpty(runtimeSessionID, hubID),
		RuntimeSessionID: runtimeSessionID,
		Status:           "active",
		CreatedAt:        now,
		LastActiveAt:     now,
		LastCacheTouchAt: now,
		TurnCount:        1,
		TotalCostUSD:     cost,
	}, nil
}

// RecordTurnDetail updates a specific session row by its Hub sessionID without
// touching any newer active session if the bot was reset mid-flight.
func (s *Store) RecordTurnDetail(sessionID string, upd TurnRecordUpdate) (SessionRecord, error) {
	now := strings.TrimSpace(upd.TouchAt)
	if now == "" {
		now = time.Now().UTC().Format(time.RFC3339)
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

	// If runtime session ID changed from an already-established ID while still active,
	// archive the prior one and migrate caller's turn? No, just record runtime session ID
	// when empty or matching; if changed while active, record as updated runtime ID.
	nextRuntime := nonEmpty(upd.RuntimeSessionID, existing.RuntimeSessionID)
	nextHarness := nonEmpty(upd.Harness, existing.Harness)
	nextProvider := nonEmpty(upd.Provider, existing.Provider)
	nextModel := nonEmpty(upd.Model, existing.Model)
	nextTitle := existing.Title
	if nextTitle == "" && upd.PromptTitle != "" {
		nextTitle = firstLineSummary(upd.PromptTitle, 120)
	}
	nextTurns := existing.TurnCount
	nextCacheRead := existing.LastCacheReadTokens
	nextCacheWrite := existing.LastCacheWriteTokens
	nextContext := existing.LastContextTokens
	nextContextWindow := existing.LastContextWindowTokens
	if upd.ContextWindowTokens > 0 {
		nextContextWindow = upd.ContextWindowTokens
	}
	nextCacheTouchAt := existing.LastCacheTouchAt
	if upd.IncrementTurn {
		nextTurns++
		hasLLMUsage := upd.ContextTokens > 0 || upd.InputTokens > 0 || upd.CacheReadTokens > 0 || upd.CacheWriteTokens > 0
		if upd.ClearCacheTouchAt {
			nextCacheTouchAt = ""
			nextCacheRead = 0
			nextCacheWrite = 0
		} else if hasLLMUsage {
			nextCacheTouchAt = now
			nextCacheRead = upd.CacheReadTokens
			nextCacheWrite = upd.CacheWriteTokens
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
			nextCacheTouchAt = ""
			nextCacheRead = 0
			nextCacheWrite = 0
		} else {
			if upd.CacheReadTokens > 0 {
				nextCacheRead = upd.CacheReadTokens
			}
			if upd.CacheWriteTokens > 0 {
				nextCacheWrite = upd.CacheWriteTokens
			}
		}
		if upd.ContextTokens > 0 {
			nextContext = upd.ContextTokens
		} else if upd.ClearContextTokens {
			nextContext = 0
		}
	}
	nextCost := roundCost(existing.TotalCostUSD + upd.CostUSD)
	nextInput := existing.LastInputTokens
	if upd.InputTokens > 0 {
		nextInput = upd.InputTokens
	}

	if _, err := tx.Exec(`
		UPDATE sessions
		SET runtime_session_id = ?, harness = ?, provider = ?, model = ?, title = ?,
		    last_active_at = ?, turn_count = ?, total_cost_usd = ?, last_input_tokens = ?,
		    last_cache_read_tokens = ?, last_cache_write_tokens = ?, last_context_tokens = ?,
		    last_context_window_tokens = ?, last_cache_touch_at = ?
		WHERE id = ?
	`, nextRuntime, nextHarness, nextProvider, nextModel, nextTitle, now, nextTurns, nextCost, nextInput,
		nextCacheRead, nextCacheWrite, nextContext, nextContextWindow, nextCacheTouchAt, existing.ID); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}

	existing.RuntimeSessionID = nextRuntime
	existing.SessionID = nonEmpty(nextRuntime, existing.ID)
	existing.Harness = nextHarness
	existing.Provider = nextProvider
	existing.Model = nextModel
	existing.Title = nextTitle
	existing.LastActiveAt = now
	existing.TurnCount = nextTurns
	existing.TotalCostUSD = nextCost
	existing.LastInputTokens = nextInput
	existing.LastCacheReadTokens = nextCacheRead
	existing.LastCacheWriteTokens = nextCacheWrite
	existing.LastContextTokens = nextContext
	existing.LastContextWindowTokens = nextContextWindow
	existing.LastCacheTouchAt = nextCacheTouchAt
	return existing, nil
}

// ArchiveActive marks the active session for botID with status ("reset", "error",
// "harness_changed", "superseded") and returns the archived record.
func (s *Store) ArchiveActive(botID, status, lastError, handoffNote string) (SessionRecord, bool, error) {
	if status == "" || status == "active" {
		status = "reset"
	}
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY rowid DESC LIMIT 1
	`, botID)
	prev, err := scanSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, false, nil
	}
	if err != nil {
		return SessionRecord{}, false, err
	}

	if _, err := tx.Exec(`
		UPDATE sessions
		SET status = ?, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END,
		    handoff_note = CASE WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ?
	`, status, lastError, lastError, handoffNote, handoffNote, now, prev.ID); err != nil {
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

// ArchiveSessionByID marks a specific session row (if still active) as archived.
func (s *Store) ArchiveSessionByID(sessionID, status, lastError, handoffNote string) (SessionRecord, bool, error) {
	if status == "" || status == "active" {
		status = "reset"
	}
	now := time.Now().UTC().Format(time.RFC3339)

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

	if _, err := tx.Exec(`
		UPDATE sessions
		SET status = ?, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END,
		    handoff_note = CASE WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ? AND status = 'active'
	`, status, lastError, lastError, handoffNote, handoffNote, now, prev.ID); err != nil {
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

// Reset archives the bot's current active session as "reset".
func (s *Store) Reset(botID string) (SessionRecord, bool, error) {
	return s.ArchiveActive(botID, "reset", "", "")
}
