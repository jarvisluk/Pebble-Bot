package state

import (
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
  owner_host, created_at, last_active_at, ended_at
`

func (s *Store) Get(botID string) (SessionRecord, bool) {
	if cached, ver, hit := s.activeSessionCache.get(botID); hit {
		return cached.val, cached.ok
	} else {
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtGetActiveSession); st != nil {
			row = st.QueryRow(botID)
		} else {
			row = s.reader().QueryRow(`
				SELECT `+sessionSelectCols+`
				FROM sessions
				WHERE bot_id = ? AND status = 'active'
				ORDER BY `+activeSessionOrderSQL+`
				LIMIT 1
			`, botID)
		}
		rec, err := scanSessionRow(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				s.activeSessionCache.put(botID, ver, optVal[SessionRecord]{}, 128)
			}
			return SessionRecord{}, false
		}
		s.activeSessionCache.put(botID, ver, optVal[SessionRecord]{val: rec, ok: true}, 128)
		return rec, true
	}
}
func (s *Store) GetSessionByID(sessionID string) (SessionRecord, bool) {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return SessionRecord{}, false
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetSessionByID); st != nil {
		row = st.QueryRow(sessionID)
	} else {
		row = s.reader().QueryRow(`
			SELECT `+sessionSelectCols+`
			FROM sessions
			WHERE id = ?
			LIMIT 1
		`, sessionID)
	}
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	if st := s.getLazyStmt(lazyStmtGetSessionByRuntimeID); st != nil {
		row = st.QueryRow(sessionID)
	} else {
		row = s.reader().QueryRow(`
			SELECT `+sessionSelectCols+`
			FROM sessions
			WHERE runtime_session_id = ?
			ORDER BY `+runtimeSessionOrderSQL+`
			LIMIT 1
		`, sessionID)
	}
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	if st := s.getLazyStmt(lazyStmtGetSessionByBindingRuntimeID); st != nil {
		row = st.QueryRow(HarnessBindingOwnerSession, sessionID)
	} else {
		row = s.reader().QueryRow(`
			SELECT `+sessionSelectCols+`
			FROM sessions
			WHERE id = (
				SELECT owner_id
				FROM harness_bindings
				WHERE owner_kind = ? AND runtime_session_id = ? AND runtime_session_id != ''
				ORDER BY updated_at DESC LIMIT 1
			)
			LIMIT 1
		`, HarnessBindingOwnerSession, sessionID)
	}
	if rec, err := scanSessionRow(row); err == nil {
		return rec, true
	}
	return SessionRecord{}, false
}
func switchSessionHarnessTx(tx *sql.Tx, existing SessionRecord, prevHarnessFallback, nextHarness, nextModel, localHost, now string) (SessionRecord, error) {
	outgoingHarness := strings.TrimSpace(nonEmpty(existing.Harness, prevHarnessFallback))
	nextHarness = strings.TrimSpace(nextHarness)
	if nextModel = strings.TrimSpace(nextModel); outgoingHarness != "" && outgoingHarness != nextHarness && strings.TrimSpace(existing.RuntimeSessionID) != "" {
		prevBinding, hasPrev, err := getHarnessBindingTx(tx, HarnessBindingOwnerSession, existing.ID, outgoingHarness)
		if err != nil {
			return SessionRecord{}, err
		}
		if needsSave := !hasPrev ||
			prevBinding.RuntimeSessionID != strings.TrimSpace(existing.RuntimeSessionID) ||
			existing.LastContextTokens != prevBinding.LastContextTokens ||
			existing.LastContextWindowTokens != prevBinding.LastContextWindowTokens ||
			(existing.Provider != "" && existing.Provider != prevBinding.LastProvider) ||
			(existing.Model != "" && existing.Model != prevBinding.LastModel) ||
			(existing.LastCacheTouchAt != "" && existing.LastCacheTouchAt > prevBinding.LastCacheTouchAt); needsSave {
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
			if err := upsertHarnessBindingTx(tx, HarnessBinding{
				OwnerKind:               HarnessBindingOwnerSession,
				OwnerID:                 existing.ID,
				Harness:                 outgoingHarness,
				RuntimeSessionID:        existing.RuntimeSessionID,
				LastSyncedSeq:           seq,
				LastProvider:            nonEmpty(existing.Provider, prevBinding.LastProvider),
				LastModel:               nonEmpty(existing.Model, prevBinding.LastModel),
				LastContextTokens:       savedContextTokens,
				LastContextWindowTokens: savedWindowTokens,
				LastCacheTouchAt:        nonEmpty(existing.LastCacheTouchAt, prevBinding.LastCacheTouchAt),
				LastCacheTTLSec:         maxIntVal(existing.LastCacheTTLSec, prevBinding.LastCacheTTLSec),
				HostID:                  nonEmpty(prevBinding.HostID, localHost),
				InjectedProjectTarget:   prevBinding.InjectedProjectTarget,
				InjectedProjectDigest:   prevBinding.InjectedProjectDigest,
				InjectedProjectsDigest:  prevBinding.InjectedProjectsDigest,
				LastColdReason:          prevBinding.LastColdReason,
				LastCompactTurn:         prevBinding.LastCompactTurn,
				LastCompactAt:           prevBinding.LastCompactAt,
				LastCompactAfterTokens:  prevBinding.LastCompactAfterTokens,
				CompactFailures:         prevBinding.CompactFailures,
				CompactLowGain:          prevBinding.CompactLowGain,
				UpdatedAt:               now,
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
	nextCacheTTL := 0
	nextProvider := ""
	nextContextTokens := 0
	nextContextWindowTokens := 0
	resolvedModel := nextModel
	if hasIncoming {
		nextRuntime = incoming.RuntimeSessionID
		nextCacheTouch = incoming.LastCacheTouchAt
		nextCacheTTL = incoming.LastCacheTTLSec
		nextProvider = incoming.LastProvider
		nextContextTokens = incoming.LastContextTokens
		if nextContextWindowTokens = incoming.LastContextWindowTokens; resolvedModel == "" {
			resolvedModel = incoming.LastModel
		}
	}
	if _, err := tx.Exec(`
		UPDATE sessions
		SET harness = ?, provider = ?, model = ?, runtime_session_id = ?,
		    last_cache_read_tokens = 0, last_cache_write_tokens = 0,
		    last_context_tokens = ?, last_context_window_tokens = ?,
		    last_cache_touch_at = ?, last_cache_ttl_sec = ?
		WHERE id = ?
	`, nextHarness, nextProvider, resolvedModel, nextRuntime, nextContextTokens, nextContextWindowTokens, nextCacheTouch, nextCacheTTL, existing.ID); err != nil {
		return SessionRecord{}, err
	}
	if outgoingHarness != "" && nextHarness != "" && !strings.EqualFold(outgoingHarness, nextHarness) && existing.TurnCount > 0 && strings.TrimSpace(nextRuntime) == "" {
		if err := setPendingColdReasonTx(tx, existing.BotID, existing.ID, ColdReasonHarnessSwitched); err != nil {
			return SessionRecord{}, err
		}
	}
	existing.Harness = nextHarness
	existing.Provider = nextProvider
	existing.Model = resolvedModel
	existing.RuntimeSessionID = nextRuntime
	existing.SessionID = nonEmpty(nextRuntime, existing.ID)
	existing.LastCacheReadTokens = 0
	existing.LastCacheWriteTokens = 0
	existing.LastContextTokens = nextContextTokens
	existing.LastContextWindowTokens = nextContextWindowTokens
	existing.LastCacheTouchAt = nextCacheTouch
	existing.LastCacheTTLSec = nextCacheTTL
	return existing, nil
}
func maxIntVal(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func (s *Store) SwitchActiveSessionHarness(botID, prevHarness, nextHarness, nextModel string) (SessionRecord, bool, error) {
	if s == nil || s.db == nil {
		return SessionRecord{}, false, nil
	}
	nextHarness = strings.TrimSpace(nextHarness)
	nextModel = strings.TrimSpace(nextModel)
	localHost := s.HostID()
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := reconcileActiveSessionsTxWithGuard(tx, botID, now, s.IsSessionProtected); err != nil {
		return SessionRecord{}, false, err
	}
	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY `+activeSessionOrderSQL+`
		LIMIT 1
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
		s.activeSessionCache.bump()
		return existing, true, nil
	}
	updated, err := switchSessionHarnessTx(tx, existing, prevHarness, nextHarness, nextModel, localHost, now)
	if err != nil {
		return SessionRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	s.activeSessionCache.bump()
	s.bindingCache.bump()
	s.bindingListCache.bump()
	return updated, true, nil
}
func (s *Store) ClearSessionHarnessRuntime(sessionID, harness string) error {
	return s.ClearSessionHarnessRuntimeWithReason(sessionID, harness, ColdReasonNone)
}
func (s *Store) ClearSessionHarnessRuntimeWithReason(sessionID, harness string, reason ColdReason) error {
	if s == nil || s.db == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if harness = strings.TrimSpace(harness); sessionID == "" || harness == "" {
		return nil
	}
	reason = NormalizeColdReason(string(reason))
	hostID := s.HostID()
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`
		UPDATE harness_bindings
		SET runtime_session_id = '', last_synced_seq = 0, last_provider = '',
		    last_context_tokens = 0, last_context_window_tokens = 0,
		    last_cache_touch_at = '', last_cache_ttl_sec = 0,
		    host_id = ?,
		    injected_project_target = '', injected_project_digest = '', injected_projects_digest = '',
		    last_cold_reason = ?,
		    last_compact_turn = 0, last_compact_at = '', last_compact_after_tokens = 0,
		    compact_failures = 0, compact_low_gain = 0,
		    updated_at = ?
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`, hostID, string(reason), now, HarnessBindingOwnerSession, sessionID, harness)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 && reason != ColdReasonNone {
		if _, err := tx.Exec(`
			INSERT INTO harness_bindings(
				owner_kind, owner_id, harness, host_id, last_cold_reason, updated_at
			) VALUES (?, ?, ?, ?, ?, ?)
		`, HarnessBindingOwnerSession, sessionID, harness, hostID, string(reason), now); err != nil {
			return err
		}
	}
	var prevLastRaw, prevCreatedRaw, prevEndedRaw string
	_ = tx.QueryRow(`SELECT last_active_at, created_at, ended_at FROM sessions WHERE id = ?`, sessionID).Scan(&prevLastRaw, &prevCreatedRaw, &prevEndedRaw)
	sessActiveAt := now
	for _, raw := range []string{prevLastRaw, prevCreatedRaw, prevEndedRaw} {
		if norm := NormalizeTimestampUTC(raw); norm != "" && norm >= sessActiveAt {
			if parsed, pErr := time.Parse(FixedWidthUTCFormat, norm); pErr == nil {
				sessActiveAt = formatFixedUTC(parsed.Add(time.Millisecond))
			}
		}
	}
	if _, err := tx.Exec(`
		UPDATE sessions
		SET runtime_session_id = CASE WHEN harness = ? THEN '' ELSE runtime_session_id END,
		    last_context_tokens = 0, last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0,
		    last_active_at = ?
		WHERE id = ?
	`, harness, sessActiveAt, sessionID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.activeSessionCache.bump()
	s.bindingCache.bump()
	s.bindingListCache.bump()
	return nil
}
func (s *Store) needsActiveSessionModelContextInvalidation(botID string) bool {
	if cached, _, hit := s.activeSessionCache.get(botID); hit {
		if !cached.ok {
			return false
		}
		if cached.val.LastContextWindowTokens == 0 && cached.val.LastCacheTouchAt == "" && cached.val.LastCacheTTLSec == 0 {
			return false
		}
	}
	return true
}
func (s *Store) InvalidateActiveSessionModelContext(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return nil
	}
	if !s.needsActiveSessionModelContextInvalidation(botID) {
		return nil
	}
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtInvalidateActiveSessionModelCtx); st != nil {
		res, err = st.Exec(botID)
	} else {
		res, err = s.db.Exec(`
		UPDATE sessions
		SET last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE bot_id = ? AND status = 'active'
	`, botID)
	}
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.activeSessionCache.bump()
		}
	}
	return err
}
func (s *Store) InvalidateActiveSessionModelContextBatch(botIDs []string) error {
	if s == nil || s.db == nil || len(botIDs) == 0 {
		return nil
	}
	if len(botIDs) == 1 {
		return s.InvalidateActiveSessionModelContext(botIDs[0])
	}
	args := make([]any, 0, len(botIDs))
	placeholders := make([]string, 0, len(botIDs))
	seen := make(map[string]struct{}, len(botIDs))
	for _, id := range botIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if !s.needsActiveSessionModelContextInvalidation(id) {
			continue
		}
		args = append(args, id)
		placeholders = append(placeholders, "?")
	}
	if len(args) == 0 {
		return nil
	}
	res, err := s.db.Exec(`
		UPDATE sessions
		SET last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE status = 'active' AND bot_id IN (`+strings.Join(placeholders, ",")+`)
	`, args...)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.activeSessionCache.bump()
		}
	}
	return err
}
func (s *Store) EnsureActiveSession(botID, harness, model string) (SessionRecord, error) {
	localHost := s.HostID()
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := reconcileActiveSessionsTxWithGuard(tx, botID, now, s.IsSessionProtected); err != nil {
		return SessionRecord{}, err
	}
	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY `+activeSessionOrderSQL+`
		LIMIT 1
	`, botID)
	existing, err := scanSessionRow(row)
	if err == nil {
		if existing.Harness != "" && harness != "" && existing.Harness != harness {
			updated, err := switchSessionHarnessTx(tx, existing, existing.Harness, harness, model, localHost, formatFixedUTC(time.Now()))
			if err != nil {
				return SessionRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return SessionRecord{}, err
			}
			s.activeSessionCache.bump()
			s.bindingCache.bump()
	s.bindingListCache.bump()
			return updated, nil
		}
		if (existing.Harness == "" && harness != "") || (existing.TurnCount == 0 && existing.RuntimeSessionID == "" && model != "" && existing.Model != model) {
			nextHarness := nonEmpty(existing.Harness, harness)
			nextModel := existing.Model
			if existing.TurnCount == 0 && existing.RuntimeSessionID == "" && model != "" {
				nextModel = model
			}
			_, _ = tx.Exec(`UPDATE sessions SET harness = ?, model = ? WHERE id = ?`, nextHarness, nextModel, existing.ID)
			existing.Harness = nextHarness
			existing.Model = nextModel
		}
		if err := tx.Commit(); err != nil {
			return SessionRecord{}, err
		}
		s.activeSessionCache.bump()
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, err
	}
	hubID := newSessionID()
	if _, err := tx.Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, owner_host, created_at, last_active_at, ended_at)
		VALUES (?, ?, '', ?, ?, 'active', '', '', '', 0, 0, 0, ?, ?, ?, '')
	`, hubID, botID, harness, model, localHost, now, now); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	s.activeSessionCache.bump()
	return SessionRecord{ID: hubID, BotID: botID, SessionID: hubID, Harness: harness, Model: model, Status: "active", OwnerHost: localHost, CreatedAt: now, LastActiveAt: now}, nil
}
func (s *Store) LatestArchivedSession(botID string) (SessionRecord, bool) {
	row := s.reader().QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status != 'active'
		ORDER BY CASE WHEN ended_at != '' THEN ended_at ELSE last_active_at END DESC, id DESC
		LIMIT 1
	`, botID)
	rec, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, false
	}
	return rec, true
}
func (s *Store) ArchivedCount(botID string) int {
	ver := s.activeSessionCache.ver.Load() + 1
	s.archivedCountMu.RLock()
	ent, hit := s.archivedCountCache[botID]
	s.archivedCountMu.RUnlock()
	if hit && ent.ver == ver {
		return ent.val
	}
	var n int
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtCountArchivedSessions); st != nil {
		row = st.QueryRow(botID)
	} else {
		row = s.reader().QueryRow(`SELECT COUNT(*) FROM sessions WHERE bot_id = ? AND status != 'active'`, botID)
	}
	if err := row.Scan(&n); err != nil {
		return 0
	}
	if s.activeSessionCache.ver.Load()+1 == ver {
		s.archivedCountMu.Lock()
		if s.activeSessionCache.ver.Load()+1 == ver {
			if s.archivedCountCache == nil || len(s.archivedCountCache) >= 128 {
				s.archivedCountCache = make(map[string]versionedCacheEntry[int], 16)
			}
			s.archivedCountCache[botID] = versionedCacheEntry[int]{ver: ver, val: n}
		}
		s.archivedCountMu.Unlock()
	}
	return n
}
func (s *Store) RecordTurn(botID, runtimeSessionID string, costUSD float64) (SessionRecord, error) {
	localHost := s.HostID()
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := reconcileActiveSessionsTxWithGuard(tx, botID, now, s.IsSessionProtected); err != nil {
		return SessionRecord{}, err
	}
	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY `+activeSessionOrderSQL+`
		LIMIT 1
	`, botID)
	existing, err := scanSessionRow(row)
	if err == nil {
		if existing.RuntimeSessionID == "" || existing.RuntimeSessionID == runtimeSessionID || runtimeSessionID == "" {
			nextRuntime := nonEmpty(runtimeSessionID, existing.RuntimeSessionID)
			nextCost := roundCost(existing.TotalCostUSD + costUSD)
			nextTurns := existing.TurnCount + 1
			nextOwnerHost := nonEmpty(localHost, existing.OwnerHost)
			if _, err := tx.Exec(`
				UPDATE sessions
				SET runtime_session_id = ?, last_active_at = ?, last_cache_touch_at = ?, turn_count = ?, total_cost_usd = ?, owner_host = ?
				WHERE id = ?
			`, nextRuntime, now, now, nextTurns, nextCost, nextOwnerHost, existing.ID); err != nil {
				return SessionRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return SessionRecord{}, err
			}
			s.activeSessionCache.bump()
			existing.RuntimeSessionID = nextRuntime
			existing.SessionID = nonEmpty(nextRuntime, existing.ID)
			existing.LastActiveAt = now
			existing.LastCacheTouchAt = now
			existing.TurnCount = nextTurns
			existing.TotalCostUSD = nextCost
			existing.OwnerHost = nextOwnerHost
			return existing, nil
		}
		if _, err := tx.Exec(`
			UPDATE sessions
			SET status = 'superseded', ended_at = ?
			WHERE bot_id = ? AND status = 'active'
		`, now, botID); err != nil {
			return SessionRecord{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, err
	}
	hubID := newSessionID()
	cost := roundCost(costUSD)
	if _, err := tx.Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, last_cache_touch_at, owner_host, created_at, last_active_at, ended_at)
		VALUES (?, ?, ?, '', '', 'active', '', '', '', 1, ?, 0, ?, ?, ?, ?, '')
	`, hubID, botID, runtimeSessionID, cost, now, localHost, now, now); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	s.activeSessionCache.bump()
	return SessionRecord{ID: hubID, BotID: botID, SessionID: nonEmpty(runtimeSessionID, hubID), RuntimeSessionID: runtimeSessionID, Status: "active", OwnerHost: localHost, CreatedAt: now, LastActiveAt: now, LastCacheTouchAt: now, TurnCount: 1, TotalCostUSD: cost}, nil
}
func recordTurnDetailTx(tx *sql.Tx, sessionID string, upd TurnRecordUpdate, localHost string) (SessionRecord, error) {
	now := NormalizeTimestampUTC(upd.TouchAt)
	if now == "" {
		now = formatFixedUTC(time.Now())
	}
	row := tx.QueryRow(`SELECT `+sessionSelectCols+` FROM sessions WHERE id = ? LIMIT 1`, sessionID)
	existing, err := scanSessionRow(row)
	if err != nil {
		return SessionRecord{}, err
	}
	nextRuntime := nonEmpty(upd.RuntimeSessionID, existing.RuntimeSessionID)
	nextHarness := nonEmpty(upd.Harness, existing.Harness)
	nextProvider := nonEmpty(upd.Provider, existing.Provider)
	if upd.Provider == "" && upd.Model != "" && existing.Model != "" && upd.Model != existing.Model {
		nextProvider = ""
	}
	nextModel := nonEmpty(upd.Model, existing.Model)
	nextTitle := existing.Title
	if nextTitle == "" && upd.PromptTitle != "" {
		nextTitle = CleanAutoTitle(upd.PromptTitle, 120)
	}
	nextTurns := existing.TurnCount
	nextCacheRead := existing.LastCacheReadTokens
	nextCacheWrite := existing.LastCacheWriteTokens
	nextContext := existing.LastContextTokens
	nextContextWindow := existing.LastContextWindowTokens
	if upd.ContextWindowTokens > 0 {
		nextContextWindow = upd.ContextWindowTokens
	} else if upd.ClearContextWindow {
		nextContextWindow = 0
	}
	nextCacheTouchAt := existing.LastCacheTouchAt
	nextCacheTTLSec := existing.LastCacheTTLSec
	if upd.IncrementTurn {
		nextTurns++
		hasLLMUsage := upd.ContextTokens > 0 || upd.InputTokens > 0 || upd.CacheReadTokens > 0 || upd.CacheWriteTokens > 0
		if upd.ClearCacheTouchAt {
			nextCacheTouchAt = ""
			nextCacheRead = 0
			nextCacheWrite = 0
			nextCacheTTLSec = 0
		} else if hasLLMUsage {
			nextCacheTouchAt = now
			nextCacheRead = upd.CacheReadTokens
			nextCacheWrite = upd.CacheWriteTokens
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
			nextCacheTouchAt = ""
			nextCacheRead = 0
			nextCacheWrite = 0
			nextCacheTTLSec = 0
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
	nextCost := roundCost(existing.TotalCostUSD + upd.CostUSD)
	nextInput := existing.LastInputTokens
	if upd.InputTokens > 0 {
		nextInput = upd.InputTokens
	}
	nextOwnerHost := nonEmpty(localHost, existing.OwnerHost)
	if _, err := tx.Exec(`
		UPDATE sessions
		SET runtime_session_id = ?, harness = ?, provider = ?, model = ?, title = ?,
		    last_active_at = ?, turn_count = ?, total_cost_usd = ?, last_input_tokens = ?,
		    last_cache_read_tokens = ?, last_cache_write_tokens = ?, last_context_tokens = ?,
		    last_context_window_tokens = ?, last_cache_touch_at = ?, last_cache_ttl_sec = ?,
		    owner_host = ?
		WHERE id = ?
	`, nextRuntime, nextHarness, nextProvider, nextModel, nextTitle, now, nextTurns, nextCost, nextInput,
		nextCacheRead, nextCacheWrite, nextContext, nextContextWindow, nextCacheTouchAt, nextCacheTTLSec, nextOwnerHost, existing.ID); err != nil {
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
	existing.LastCacheTTLSec = nextCacheTTLSec
	existing.OwnerHost = nextOwnerHost
	return existing, nil
}
func (s *Store) RecordTurnDetail(sessionID string, upd TurnRecordUpdate) (SessionRecord, error) {
	localHost := s.HostID()
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	rec, err := recordTurnDetailTx(tx, sessionID, upd, localHost)
	if err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, err
	}
	s.activeSessionCache.bump()
	return rec, nil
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
	row := tx.QueryRow(`
		SELECT `+sessionSelectCols+`
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY `+activeSessionOrderSQL+`
		LIMIT 1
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
		    handoff_note = CASE WHEN ? IN ('cleared', 'reset') THEN ? WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ?
	`, status, lastError, lastError, status, handoffNote, handoffNote, handoffNote, now, prev.ID); err != nil {
		return SessionRecord{}, false, err
	}
	if _, err := tx.Exec(`
		UPDATE sessions
		SET status = 'superseded', ended_at = ?
		WHERE bot_id = ? AND status = 'active' AND id != ?
	`, now, botID, prev.ID); err != nil {
		return SessionRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	s.activeSessionCache.bump()
	if prev.Status = status; lastError != "" {
		prev.LastError = lastError
	}
	if status == "cleared" || status == "reset" || handoffNote != "" {
		prev.HandoffNote = handoffNote
	}
	prev.EndedAt = now
	return prev, true, nil
}
func (s *Store) SetActiveSessionHandoffNote(sessionID, handoffNote string) error {
	if s == nil || s.db == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	res, err := s.db.Exec(`
		UPDATE sessions
		SET handoff_note = ?
		WHERE id = ? AND status = 'active'
	`, handoffNote, sessionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.activeSessionCache.bump()
	}
	return nil
}
func archiveSessionByIDTx(tx *sql.Tx, sessionID, status, lastError, handoffNote, now string) (SessionRecord, bool, error) {
	if status == "" || status == "active" {
		status = "reset"
	}
	if strings.TrimSpace(now) == "" {
		now = formatFixedUTC(time.Now())
	}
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
		    handoff_note = CASE WHEN ? IN ('cleared', 'reset') THEN ? WHEN ? != '' THEN ? ELSE handoff_note END,
		    ended_at = ?
		WHERE id = ? AND status = 'active'
	`, status, lastError, lastError, status, handoffNote, handoffNote, handoffNote, now, prev.ID); err != nil {
		return SessionRecord{}, false, err
	}
	if prev.Status = status; lastError != "" {
		prev.LastError = lastError
	}
	if status == "cleared" || status == "reset" || handoffNote != "" {
		prev.HandoffNote = handoffNote
	}
	prev.EndedAt = now
	return prev, true, nil
}
func (s *Store) ArchiveSessionByID(sessionID, status, lastError, handoffNote string) (SessionRecord, bool, error) {
	now := formatFixedUTC(time.Now())
	tx, err := s.db.Begin()
	if err != nil {
		return SessionRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	prev, ok, err := archiveSessionByIDTx(tx, sessionID, status, lastError, handoffNote, now)
	if err != nil || !ok {
		return prev, ok, err
	}
	if err := tx.Commit(); err != nil {
		return SessionRecord{}, false, err
	}
	s.activeSessionCache.bump()
	return prev, true, nil
}
func (s *Store) Reset(botID string) (SessionRecord, bool, error) {
	return s.ArchiveActive(botID, "reset", "", "")
}

type SyncSessionRow struct {
	ID                      string  `json:"id"`
	BotID                   string  `json:"botId"`
	Title                   string  `json:"title,omitempty"`
	Status                  string  `json:"status,omitempty"`
	HandoffNote             string  `json:"handoffNote,omitempty"`
	LastError               string  `json:"lastError,omitempty"`
	CreatedAt               string  `json:"createdAt"`
	LastActiveAt            string  `json:"lastActiveAt"`
	EndedAt                 string  `json:"endedAt,omitempty"`
	TurnCount               int     `json:"turnCount,omitempty"`
	CostUSD                 float64 `json:"costUsd,omitempty"`
	Harness                 string  `json:"harness,omitempty"`
	Model                   string  `json:"model,omitempty"`
	OwnerHost               string  `json:"ownerHost,omitempty"`
	Provider                string  `json:"provider,omitempty"`
	LastInputTokens         int     `json:"lastInputTokens,omitempty"`
	LastCacheReadTokens     int     `json:"lastCacheReadTokens,omitempty"`
	LastCacheWriteTokens    int     `json:"lastCacheWriteTokens,omitempty"`
	LastContextTokens       int     `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int     `json:"lastContextWindowTokens,omitempty"`
	LastCacheTouchAt        string  `json:"lastCacheTouchAt,omitempty"`
	LastCacheTTLSec         int     `json:"lastCacheTtlSec,omitempty"`
}

func FormatSessionSyncCursor(ts, id string) string {
	return FormatRoutineRunCursor(ts, id)
}
func ParseSessionSyncCursor(cursor string) (ts string, id string, hasID bool) {
	return ParseRoutineRunCursor(cursor)
}
func CompareSessionSyncCursor(a, b string) int {
	return CompareRoutineRunCursor(a, b)
}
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
	hasLegacyRows := false
	if !s.sessionsNoLegacyTS.Load() {
		var legacyMarker int
		hasLegacyRows = s.reader().QueryRow(
			`SELECT 1 FROM sessions INDEXED BY idx_sessions_legacy_ts WHERE LENGTH(created_at) != 30 OR LENGTH(last_active_at) != 30 OR (ended_at != '' AND LENGTH(ended_at) != 30) LIMIT 1`,
		).Scan(&legacyMarker) == nil
		if !hasLegacyRows {
			s.sessionsNoLegacyTS.Store(true)
		}
	}
	if !hasLegacyRows {
		if afterTS != "" {
			if st := s.getLazyStmt(lazyStmtLatestSessionSyncCursor); st != nil {
				var maxTS, maxID string
				err := st.QueryRow().Scan(&maxTS, &maxID)
				if err == sql.ErrNoRows {
					return nil, afterCursor, nil
				}
				if err == nil {
					if hasID {
						if maxTS < afterTS || (maxTS == afterTS && maxID <= afterID) {
							return nil, afterCursor, nil
						}
					} else if maxTS <= afterTS {
						return nil, afterCursor, nil
					}
				}
			}
		}
		var (
			rows *sql.Rows
			err  error
		)
		const cols = `id, bot_id, title, status, handoff_note, last_error, created_at, last_active_at, ended_at, turn_count, total_cost_usd, harness, model, owner_host, provider, last_input_tokens, last_cache_read_tokens, last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at, last_cache_ttl_sec, MAX(created_at, last_active_at, ended_at)`
		switch {
		case afterTS == "":
			if st := s.getLazyStmt(lazyStmtExportSessionsSinceAll); st != nil {
				rows, err = st.Query(limit)
			} else {
				rows, err = s.reader().Query(`
					SELECT `+cols+`
					FROM sessions
					ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
					LIMIT ?
				`, limit)
			}
		case hasID:
			if st := s.getLazyStmt(lazyStmtExportSessionsSinceTSID); st != nil {
				rows, err = st.Query(afterTS, afterTS, afterID, limit)
			} else {
				rows, err = s.reader().Query(`
					SELECT `+cols+`
					FROM sessions
					WHERE MAX(created_at, last_active_at, ended_at) >= ?
					  AND (MAX(created_at, last_active_at, ended_at), id) > (?, ?)
					ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
					LIMIT ?
				`, afterTS, afterTS, afterID, limit)
			}
		default:
			if st := s.getLazyStmt(lazyStmtExportSessionsSinceTS); st != nil {
				rows, err = st.Query(afterTS, limit)
			} else {
				rows, err = s.reader().Query(`
					SELECT `+cols+`
					FROM sessions
					WHERE MAX(created_at, last_active_at, ended_at) > ?
					ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
					LIMIT ?
				`, afterTS, limit)
			}
		}
		if err != nil {
			return nil, afterCursor, err
		}
		defer rows.Close()
		var out []SyncSessionRow
		lastTS := ""
		for rows.Next() {
			var r SyncSessionRow
			var wm string
			if err := rows.Scan(&r.ID, &r.BotID, &r.Title, &r.Status, &r.HandoffNote, &r.LastError, &r.CreatedAt, &r.LastActiveAt, &r.EndedAt, &r.TurnCount, &r.CostUSD, &r.Harness, &r.Model, &r.OwnerHost, &r.Provider, &r.LastInputTokens, &r.LastCacheReadTokens, &r.LastCacheWriteTokens, &r.LastContextTokens, &r.LastContextWindowTokens, &r.LastCacheTouchAt, &r.LastCacheTTLSec, &wm); err != nil {
				return nil, afterCursor, err
			}
			r.LastCacheTouchAt = NormalizeTimestampUTC(r.LastCacheTouchAt)
			out = append(out, r)
			lastTS = wm
		}
		if err := rows.Err(); err != nil {
			return nil, afterCursor, err
		}
		next := afterCursor
		if len(out) > 0 {
			next = FormatSessionSyncCursor(lastTS, out[len(out)-1].ID)
		}
		return out, next, nil
	}
	rows, err := s.reader().Query(`
		SELECT id, bot_id, title, status, handoff_note, last_error,
		       created_at, last_active_at, ended_at, turn_count, total_cost_usd,
		       harness, model, owner_host, provider, last_input_tokens, last_cache_read_tokens,
		       last_cache_write_tokens, last_context_tokens, last_context_window_tokens,
		       last_cache_touch_at, last_cache_ttl_sec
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
		if err := rows.Scan(&r.ID, &r.BotID, &r.Title, &r.Status, &r.HandoffNote, &r.LastError, &r.CreatedAt, &r.LastActiveAt, &r.EndedAt, &r.TurnCount, &r.CostUSD, &r.Harness, &r.Model, &r.OwnerHost, &r.Provider, &r.LastInputTokens, &r.LastCacheReadTokens, &r.LastCacheWriteTokens, &r.LastContextTokens, &r.LastContextWindowTokens, &r.LastCacheTouchAt, &r.LastCacheTTLSec); err != nil {
			return nil, afterCursor, err
		}
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
		r.LastActiveAt = NormalizeTimestampUTC(r.LastActiveAt)
		r.EndedAt = NormalizeTimestampUTC(r.EndedAt)
		r.LastCacheTouchAt = NormalizeTimestampUTC(r.LastCacheTouchAt)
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
	out := make([]SyncSessionRow, len(matched))
	next := afterCursor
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
	seen := make(map[string]bool, len(ids))
	args := make([]any, 0, len(ids))
	placeholders := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		args = append(args, id)
		placeholders = append(placeholders, "?")
	}
	if len(args) == 0 {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT id, bot_id, title, status, handoff_note, last_error,
		       created_at, last_active_at, ended_at, turn_count, total_cost_usd,
		       harness, model, owner_host, provider, last_input_tokens, last_cache_read_tokens,
		       last_cache_write_tokens, last_context_tokens, last_context_window_tokens,
		       last_cache_touch_at, last_cache_ttl_sec
		FROM sessions
		WHERE id IN (`+strings.Join(placeholders, ",")+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncSessionRow
	for rows.Next() {
		var r SyncSessionRow
		if err := rows.Scan(&r.ID, &r.BotID, &r.Title, &r.Status, &r.HandoffNote, &r.LastError, &r.CreatedAt, &r.LastActiveAt, &r.EndedAt, &r.TurnCount, &r.CostUSD, &r.Harness, &r.Model, &r.OwnerHost, &r.Provider, &r.LastInputTokens, &r.LastCacheReadTokens, &r.LastCacheWriteTokens, &r.LastContextTokens, &r.LastContextWindowTokens, &r.LastCacheTouchAt, &r.LastCacheTTLSec); err != nil {
			return nil, err
		}
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
		r.LastActiveAt = NormalizeTimestampUTC(r.LastActiveAt)
		r.EndedAt = NormalizeTimestampUTC(r.EndedAt)
		r.LastCacheTouchAt = NormalizeTimestampUTC(r.LastCacheTouchAt)
		out = append(out, r)
	}
	return out, rows.Err()
}
const (
	importSessionSelectSQL = `
		SELECT s.runtime_session_id, s.harness, s.provider, s.model, s.status, s.title, s.last_error,
		       s.handoff_note, s.turn_count, s.total_cost_usd, s.owner_host,
		       s.last_input_tokens, s.last_cache_read_tokens, s.last_cache_write_tokens,
		       s.last_context_tokens, s.last_context_window_tokens, s.last_cache_touch_at, s.last_cache_ttl_sec,
		       s.created_at, s.last_active_at, s.ended_at,
		       EXISTS(
		           SELECT 1 FROM inflight_runs r
		           WHERE r.session_id = s.id AND r.status = ?
		       ) AS has_inflight,
		       EXISTS(
		           SELECT 1 FROM harness_bindings b
		           WHERE b.owner_kind = ? AND b.owner_id = s.id AND b.runtime_session_id != ''
		       ) AS has_local_binding
		FROM sessions s
		WHERE s.id = ?
		LIMIT 1
	`
	importSessionInsertSQL = `
		INSERT OR IGNORE INTO sessions(
			id, bot_id, runtime_session_id, harness, provider, model, status, title,
			last_error, handoff_note, turn_count, total_cost_usd,
			last_input_tokens, last_cache_read_tokens, last_cache_write_tokens,
			last_context_tokens, last_context_window_tokens, last_cache_touch_at, last_cache_ttl_sec,
			owner_host, created_at, last_active_at, ended_at
		) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	importSessionUpdateSQL = `
		UPDATE sessions
		SET harness = ?, provider = ?, model = ?, status = ?, title = ?, last_error = ?,
		    handoff_note = ?, turn_count = ?, total_cost_usd = ?,
		    last_input_tokens = ?, last_cache_read_tokens = ?, last_cache_write_tokens = ?,
		    last_context_tokens = ?, last_context_window_tokens = ?, last_cache_touch_at = ?, last_cache_ttl_sec = ?,
		    owner_host = ?, created_at = ?, last_active_at = ?, ended_at = ?
		WHERE id = ?
	`
)

func (s *Store) ImportSessions(rows []SyncSessionRow) (int, error) {
	if s == nil || s.db == nil || len(rows) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	applied, err := s.importSessionsTx(tx, rows)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.activeSessionCache.bump()
	return applied, nil
}

func (s *Store) importSessionsTx(tx *sql.Tx, rows []SyncSessionRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	selStmt, err := tx.Prepare(importSessionSelectSQL)
	if err != nil {
		return 0, err
	}
	defer selStmt.Close()
	insStmt, err := tx.Prepare(importSessionInsertSQL)
	if err != nil {
		return 0, err
	}
	defer insStmt.Close()
	updStmt, err := tx.Prepare(importSessionUpdateSQL)
	if err != nil {
		return 0, err
	}
	defer updStmt.Close()
	now := formatFixedUTC(time.Now())
	localHost := ""
	if cached, ok := s.hostIDCache.Load().(string); ok {
		localHost = strings.TrimSpace(cached)
	}
	if localHost == "" {
		_ = tx.QueryRow(`SELECT value FROM meta WHERE key = 'sync_host_id'`).Scan(&localHost)
		localHost = strings.TrimSpace(localHost)
	}
	applied := 0
	touchedActiveBots := make(map[string]struct{})
	for _, r := range rows {
		id := strings.TrimSpace(r.ID)
		botID := strings.TrimSpace(r.BotID)
		if id == "" || botID == "" {
			continue
		}
		rStatus := strings.TrimSpace(r.Status)
		if rStatus == "" {
			rStatus = "active"
		}
		if rStatus == "active" {
			touchedActiveBots[botID] = struct{}{}
		}
		rCreated := NormalizeTimestampUTC(r.CreatedAt)
		if rCreated == "" {
			rCreated = now
		}
		rLast := NormalizeTimestampUTC(r.LastActiveAt)
		if rLast == "" {
			rLast = rCreated
		}
		rEnded := NormalizeTimestampUTC(r.EndedAt)
		rTurns := max(0, r.TurnCount)
		rCost := roundCost(max(0, r.CostUSD))
		rHarness := strings.TrimSpace(r.Harness)
		rProvider := strings.TrimSpace(r.Provider)
		rModel := strings.TrimSpace(r.Model)
		rOwnerHost := strings.TrimSpace(r.OwnerHost)
		rInput := max(0, r.LastInputTokens)
		rCacheRead := max(0, r.LastCacheReadTokens)
		rCacheWrite := max(0, r.LastCacheWriteTokens)
		rContext := max(0, r.LastContextTokens)
		rContextWindow := max(0, r.LastContextWindowTokens)
		rCacheTouch := NormalizeTimestampUTC(r.LastCacheTouchAt)
		rCacheTTL := max(0, r.LastCacheTTLSec)
		var (
			lRuntime, lHarness, lProvider, lModel, lStatus, lTitle, lLastErr, lHandoff, lOwnerHost string
			lTurns                                                                                 int
			lCost                                                                                  float64
			lInput, lCacheRead, lCacheWrite, lContext, lContextWindow, lCacheTTL                   int
			lCacheTouchRaw                                                                         string
			lCreatedRaw, lLastRaw, lEndedRaw                                                       string
			hasInFlightInt, hasLocalBindingInt                                                     int
		)
		scanErr := selStmt.QueryRow(InFlightStatusRunning, HarnessBindingOwnerSession, id).Scan(
			&lRuntime, &lHarness, &lProvider, &lModel, &lStatus, &lTitle, &lLastErr, &lHandoff,
			&lTurns, &lCost, &lOwnerHost,
			&lInput, &lCacheRead, &lCacheWrite, &lContext, &lContextWindow, &lCacheTouchRaw, &lCacheTTL,
			&lCreatedRaw, &lLastRaw, &lEndedRaw,
			&hasInFlightInt, &hasLocalBindingInt,
		)
		if errors.Is(scanErr, sql.ErrNoRows) {
			res, err := insStmt.Exec(
				id, botID, rHarness, rProvider, rModel, rStatus, r.Title, r.LastError, r.HandoffNote, rTurns, rCost,
				rInput, rCacheRead, rCacheWrite, rContext, rContextWindow, rCacheTouch, rCacheTTL,
				rOwnerHost, rCreated, rLast, rEnded,
			)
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
		localHasInFlight := hasInFlightInt != 0 || s.IsSessionProtected(id)
		localWarm := strings.TrimSpace(lRuntime) != "" || hasLocalBindingInt != 0
		lCreated := NormalizeTimestampUTC(lCreatedRaw)
		lLast := NormalizeTimestampUTC(lLastRaw)
		lEnded := NormalizeTimestampUTC(lEndedRaw)
		nextCreated := lCreated
		if nextCreated == "" || (rCreated != "" && rCreated < nextCreated) {
			nextCreated = rCreated
		}
		nextLast := lLast
		remoteNewer := rLast > lLast
		if remoteNewer {
			nextLast = rLast
		}
		nextStatus := lStatus
		nextEnded := lEnded
		if lStatus == "active" && rStatus != "active" {
			// Protect in-flight local turns from any remote archival, and do not
			// blindly apply remote "superseded" to a warm local active session;
			// defer to local reconcileActiveSessionsTx instead.
			if localHasInFlight || (rStatus == "superseded" && localWarm) {
				touchedActiveBots[botID] = struct{}{}
			} else {
				remoteArchiveTS := rEnded
				if remoteArchiveTS == "" {
					remoteArchiveTS = rLast
				}
				if remoteArchiveTS >= lLast {
					if nextStatus = rStatus; rEnded != "" {
						nextEnded = rEnded
					} else {
						nextEnded = nextLast
					}
				}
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
		nextTurns := max(lTurns, rTurns)
		nextCost := roundCost(max(lCost, rCost))
		nextOwnerHost := lOwnerHost
		if rOwnerHost != "" && !localHasInFlight && (lOwnerHost == "" || remoteNewer) {
			nextOwnerHost = rOwnerHost
		}
		nextHarness := lHarness
		nextProvider := lProvider
		nextModel := lModel
		nextInput := lInput
		nextCacheRead := lCacheRead
		nextCacheWrite := lCacheWrite
		nextContext := lContext
		nextContextWindow := lContextWindow
		nextCacheTouch := lCacheTouchRaw
		nextCacheTTL := lCacheTTL
		remoteHasTelemetry := rContext > 0 || rContextWindow > 0 || rCacheTouch != "" || rCacheTTL > 0 || rInput > 0 || rCacheRead > 0 || rCacheWrite > 0 || rProvider != ""
		remoteIsPostCreationReset := remoteNewer && !remoteHasTelemetry && rLast > rCreated
		remoteSupersededOwner := rOwnerHost != "" && ((localHost != "" && !strings.EqualFold(rOwnerHost, localHost)) || (lOwnerHost != "" && !strings.EqualFold(rOwnerHost, lOwnerHost)))
		if strings.TrimSpace(lRuntime) == "" && !localHasInFlight {
			if rHarness != "" && (lHarness == "" || remoteNewer) {
				nextHarness = rHarness
			}
			if rModel != "" && (lModel == "" || remoteNewer) {
				nextModel = rModel
			}
		}
		if !localHasInFlight && (strings.TrimSpace(lRuntime) == "" || remoteSupersededOwner) {
			if (remoteNewer && (remoteHasTelemetry || remoteIsPostCreationReset)) || (rLast == lLast && lContext == 0 && rContext > 0) {
				nextProvider = rProvider
				nextInput = rInput
				nextCacheRead = rCacheRead
				nextCacheWrite = rCacheWrite
				nextContext = rContext
				nextContextWindow = rContextWindow
				nextCacheTouch = rCacheTouch
				nextCacheTTL = rCacheTTL
			}
		}
		if nextHarness == lHarness &&
			nextProvider == lProvider &&
			nextModel == lModel &&
			nextStatus == lStatus &&
			nextTitle == lTitle &&
			nextLastErr == lLastErr &&
			nextHandoff == lHandoff &&
			nextTurns == lTurns &&
			nextCost == roundCost(lCost) &&
			nextInput == lInput &&
			nextCacheRead == lCacheRead &&
			nextCacheWrite == lCacheWrite &&
			nextContext == lContext &&
			nextContextWindow == lContextWindow &&
			nextCacheTouch == lCacheTouchRaw &&
			nextCacheTTL == lCacheTTL &&
			nextOwnerHost == lOwnerHost &&
			nextCreated == lCreatedRaw &&
			nextLast == lLastRaw &&
			nextEnded == lEndedRaw {
			continue
		}
		if _, err := updStmt.Exec(
			nextHarness, nextProvider, nextModel, nextStatus, nextTitle, nextLastErr, nextHandoff, nextTurns, nextCost,
			nextInput, nextCacheRead, nextCacheWrite, nextContext, nextContextWindow, nextCacheTouch, nextCacheTTL,
			nextOwnerHost, nextCreated, nextLast, nextEnded, id,
		); err != nil {
			return 0, err
		}
		if nextStatus == "active" {
			touchedActiveBots[botID] = struct{}{}
		}
		applied++
	}
	if len(touchedActiveBots) > 0 {
		bots := make([]string, 0, len(touchedActiveBots))
		for botID := range touchedActiveBots {
			bots = append(bots, botID)
		}
		sort.Strings(bots)
		for _, botID := range bots {
			if _, err := reconcileActiveSessionsTxWithGuard(tx, botID, now, s.IsSessionProtected); err != nil {
				return 0, err
			}
		}
	}
	return applied, nil
}
