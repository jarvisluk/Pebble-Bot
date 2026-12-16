package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const HarnessBindingOwnerSession, HarnessBindingOwnerTask = "session", "task"

type HarnessBinding struct {
	OwnerKind               string     `json:"ownerKind"`
	OwnerID                 string     `json:"ownerId"`
	Harness                 string     `json:"harness"`
	RuntimeSessionID        string     `json:"runtimeSessionId,omitempty"`
	LastSyncedSeq           int64      `json:"lastSyncedSeq,omitempty"`
	LastProvider            string     `json:"lastProvider,omitempty"`
	LastModel               string     `json:"lastModel,omitempty"`
	LastContextTokens       int        `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int        `json:"lastContextWindowTokens,omitempty"`
	LastCacheTouchAt        string     `json:"lastCacheTouchAt,omitempty"`
	LastCacheTTLSec         int        `json:"lastCacheTtlSec,omitempty"`
	HostID                  string     `json:"hostId,omitempty"`
	InjectedProjectTarget   string     `json:"injectedProjectTarget,omitempty"`
	InjectedProjectDigest   string     `json:"injectedProjectDigest,omitempty"`
	InjectedProjectsDigest  string     `json:"injectedProjectsDigest,omitempty"`
	LastColdReason          ColdReason `json:"lastColdReason,omitempty"`
	LastCompactTurn         int        `json:"lastCompactTurn,omitempty"`
	LastCompactAt           string     `json:"lastCompactAt,omitempty"`
	LastCompactAfterTokens  int        `json:"lastCompactAfterTokens,omitempty"`
	CompactFailures         int        `json:"compactFailures,omitempty"`
	CompactLowGain          int        `json:"compactLowGain,omitempty"`
	UpdatedAt               string     `json:"updatedAt,omitempty"`
}

const harnessBindingSelectCols = `
  owner_kind, owner_id, harness, runtime_session_id,
  last_synced_seq, last_provider, last_model,
  last_context_tokens, last_context_window_tokens,
  last_cache_touch_at, last_cache_ttl_sec,
  host_id, injected_project_target, injected_project_digest, injected_projects_digest,
  last_cold_reason, last_compact_turn, last_compact_at, last_compact_after_tokens,
  compact_failures, compact_low_gain, updated_at
`

func scanHarnessBinding(scanner interface{ Scan(...any) error }) (HarnessBinding, error) {
	var b HarnessBinding
	var lastColdReason string
	if err := scanner.Scan(
		&b.OwnerKind, &b.OwnerID, &b.Harness, &b.RuntimeSessionID,
		&b.LastSyncedSeq, &b.LastProvider, &b.LastModel,
		&b.LastContextTokens, &b.LastContextWindowTokens,
		&b.LastCacheTouchAt, &b.LastCacheTTLSec,
		&b.HostID, &b.InjectedProjectTarget, &b.InjectedProjectDigest, &b.InjectedProjectsDigest,
		&lastColdReason, &b.LastCompactTurn, &b.LastCompactAt, &b.LastCompactAfterTokens,
		&b.CompactFailures, &b.CompactLowGain, &b.UpdatedAt,
	); err != nil {
		return HarnessBinding{}, err
	}
	b.LastColdReason = ColdReason(lastColdReason)
	return b, nil
}
func (s *Store) GetHarnessBinding(ownerKind, ownerID, harness string) (HarnessBinding, bool, error) {
	if s == nil || s.reader() == nil {
		return HarnessBinding{}, false, nil
	}
	ownerKind, ownerID, harness = strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID), strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return HarnessBinding{}, false, nil
	}
	row := s.reader().QueryRow(
		`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`,
		ownerKind, ownerID, harness,
	)
	b, err := scanHarnessBinding(row)
	if errors.Is(err, sql.ErrNoRows) {
		return HarnessBinding{}, false, nil
	}
	if err != nil {
		return HarnessBinding{}, false, err
	}
	return b, true, nil
}
func getHarnessBindingTx(tx *sql.Tx, ownerKind, ownerID, harness string) (HarnessBinding, bool, error) {
	ownerKind, ownerID, harness = strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID), strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return HarnessBinding{}, false, nil
	}
	row := tx.QueryRow(
		`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`,
		ownerKind, ownerID, harness,
	)
	b, err := scanHarnessBinding(row)
	if errors.Is(err, sql.ErrNoRows) {
		return HarnessBinding{}, false, nil
	}
	if err != nil {
		return HarnessBinding{}, false, err
	}
	return b, true, nil
}
func (s *Store) UpsertHarnessBinding(b HarnessBinding) error {
	if s == nil || s.db == nil {
		return nil
	}
	if strings.TrimSpace(b.HostID) == "" {
		b.HostID = s.HostID()
	}
	b, err := normalizeHarnessBinding(b)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`
		INSERT INTO harness_bindings(
			owner_kind, owner_id, harness, runtime_session_id,
			last_synced_seq, last_provider, last_model,
			last_context_tokens, last_context_window_tokens,
			last_cache_touch_at, last_cache_ttl_sec,
			host_id, injected_project_target, injected_project_digest, injected_projects_digest,
			last_cold_reason, last_compact_turn, last_compact_at, last_compact_after_tokens,
			compact_failures, compact_low_gain, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
			runtime_session_id         = excluded.runtime_session_id,
			last_synced_seq            = excluded.last_synced_seq,
			last_provider              = excluded.last_provider,
			last_model                 = excluded.last_model,
			last_context_tokens        = excluded.last_context_tokens,
			last_context_window_tokens = excluded.last_context_window_tokens,
			last_cache_touch_at        = excluded.last_cache_touch_at,
			last_cache_ttl_sec         = excluded.last_cache_ttl_sec,
			host_id                    = excluded.host_id,
			injected_project_target    = excluded.injected_project_target,
			injected_project_digest    = excluded.injected_project_digest,
			injected_projects_digest   = excluded.injected_projects_digest,
			last_cold_reason           = excluded.last_cold_reason,
			last_compact_turn          = excluded.last_compact_turn,
			last_compact_at            = excluded.last_compact_at,
			last_compact_after_tokens  = excluded.last_compact_after_tokens,
			compact_failures           = excluded.compact_failures,
			compact_low_gain           = excluded.compact_low_gain,
			updated_at                 = excluded.updated_at
	`,
		b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID,
		b.LastSyncedSeq, b.LastProvider, b.LastModel,
		b.LastContextTokens, b.LastContextWindowTokens,
		b.LastCacheTouchAt, b.LastCacheTTLSec,
		b.HostID, b.InjectedProjectTarget, b.InjectedProjectDigest, b.InjectedProjectsDigest,
		string(b.LastColdReason), b.LastCompactTurn, b.LastCompactAt, b.LastCompactAfterTokens,
		b.CompactFailures, b.CompactLowGain, b.UpdatedAt,
	)
	return err
}
func upsertHarnessBindingTx(tx *sql.Tx, b HarnessBinding) error {
	b, err := normalizeHarnessBinding(b)
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		`
		INSERT INTO harness_bindings(
			owner_kind, owner_id, harness, runtime_session_id,
			last_synced_seq, last_provider, last_model,
			last_context_tokens, last_context_window_tokens,
			last_cache_touch_at, last_cache_ttl_sec,
			host_id, injected_project_target, injected_project_digest, injected_projects_digest,
			last_cold_reason, last_compact_turn, last_compact_at, last_compact_after_tokens,
			compact_failures, compact_low_gain, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
			runtime_session_id         = excluded.runtime_session_id,
			last_synced_seq            = excluded.last_synced_seq,
			last_provider              = excluded.last_provider,
			last_model                 = excluded.last_model,
			last_context_tokens        = excluded.last_context_tokens,
			last_context_window_tokens = excluded.last_context_window_tokens,
			last_cache_touch_at        = excluded.last_cache_touch_at,
			last_cache_ttl_sec         = excluded.last_cache_ttl_sec,
			host_id                    = excluded.host_id,
			injected_project_target    = excluded.injected_project_target,
			injected_project_digest    = excluded.injected_project_digest,
			injected_projects_digest   = excluded.injected_projects_digest,
			last_cold_reason           = excluded.last_cold_reason,
			last_compact_turn          = excluded.last_compact_turn,
			last_compact_at            = excluded.last_compact_at,
			last_compact_after_tokens  = excluded.last_compact_after_tokens,
			compact_failures           = excluded.compact_failures,
			compact_low_gain           = excluded.compact_low_gain,
			updated_at                 = excluded.updated_at
	`,
		b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID,
		b.LastSyncedSeq, b.LastProvider, b.LastModel,
		b.LastContextTokens, b.LastContextWindowTokens,
		b.LastCacheTouchAt, b.LastCacheTTLSec,
		b.HostID, b.InjectedProjectTarget, b.InjectedProjectDigest, b.InjectedProjectsDigest,
		string(b.LastColdReason), b.LastCompactTurn, b.LastCompactAt, b.LastCompactAfterTokens,
		b.CompactFailures, b.CompactLowGain, b.UpdatedAt,
	)
	return err
}
func normalizeHarnessBinding(b HarnessBinding) (HarnessBinding, error) {
	b.OwnerKind = strings.TrimSpace(b.OwnerKind)
	b.OwnerID = strings.TrimSpace(b.OwnerID)
	b.Harness = strings.TrimSpace(b.Harness)
	b.RuntimeSessionID = strings.TrimSpace(b.RuntimeSessionID)
	b.LastProvider = strings.TrimSpace(b.LastProvider)
	b.LastModel = strings.TrimSpace(b.LastModel)
	b.LastCacheTouchAt = strings.TrimSpace(b.LastCacheTouchAt)
	b.HostID = strings.TrimSpace(b.HostID)
	b.InjectedProjectTarget = strings.TrimSpace(b.InjectedProjectTarget)
	b.InjectedProjectDigest = strings.TrimSpace(b.InjectedProjectDigest)
	b.InjectedProjectsDigest = strings.TrimSpace(b.InjectedProjectsDigest)
	b.LastColdReason = NormalizeColdReason(string(b.LastColdReason))
	b.LastCompactAt = NormalizeTimestampUTC(b.LastCompactAt)
	if b.UpdatedAt = strings.TrimSpace(b.UpdatedAt); b.OwnerKind == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding owner_kind is required")
	}
	if b.OwnerID == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding owner_id is required")
	}
	if b.Harness == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding harness is required")
	}
	b.LastSyncedSeq = max(b.LastSyncedSeq, 0)
	b.LastContextTokens = max(b.LastContextTokens, 0)
	b.LastContextWindowTokens = max(b.LastContextWindowTokens, 0)
	b.LastCompactTurn = max(b.LastCompactTurn, 0)
	b.LastCompactAfterTokens = max(b.LastCompactAfterTokens, 0)
	b.CompactFailures = max(b.CompactFailures, 0)
	b.CompactLowGain = max(b.CompactLowGain, 0)
	zzIf(b.UpdatedAt == "", func() { b.UpdatedAt = formatFixedUTC(time.Now()) })
	return b, nil
}

func (s *Store) RecordHarnessCompactOutcome(ownerKind, ownerID, harness string, turn int, at string, afterTokens int, failed, lowGain bool) error {
	if s == nil || s.db == nil {
		return nil
	}
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	harness = strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return nil
	}
	turn = max(turn, 0)
	afterTokens = max(afterTokens, 0)
	now := formatFixedUTC(time.Now())
	compactAt := NormalizeTimestampUTC(at)
	if compactAt == "" {
		compactAt = now
	}
	hostID := s.HostID()
	initFailures := zzPick(failed, 1, 0)
	initLowGain := zzPick(!failed && lowGain, 1, 0)
	if failed {
		_, err := s.db.Exec(`
			INSERT INTO harness_bindings(
				owner_kind, owner_id, harness, host_id,
				last_compact_turn, last_compact_at, last_compact_after_tokens,
				compact_failures, compact_low_gain, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
				host_id                   = CASE WHEN harness_bindings.host_id = '' THEN excluded.host_id ELSE harness_bindings.host_id END,
				last_compact_turn         = CASE WHEN excluded.last_compact_turn > 0 THEN excluded.last_compact_turn ELSE harness_bindings.last_compact_turn END,
				last_compact_at           = excluded.last_compact_at,
				last_compact_after_tokens = CASE WHEN excluded.last_compact_after_tokens > 0 THEN excluded.last_compact_after_tokens ELSE harness_bindings.last_compact_after_tokens END,
				compact_failures          = harness_bindings.compact_failures + 1,
				updated_at                = excluded.updated_at
		`, ownerKind, ownerID, harness, hostID, turn, compactAt, afterTokens, initFailures, initLowGain, now)
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO harness_bindings(
			owner_kind, owner_id, harness, host_id,
			last_compact_turn, last_compact_at, last_compact_after_tokens,
			compact_failures, compact_low_gain, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
			host_id                   = CASE WHEN harness_bindings.host_id = '' THEN excluded.host_id ELSE harness_bindings.host_id END,
			last_compact_turn         = excluded.last_compact_turn,
			last_compact_at           = excluded.last_compact_at,
			last_compact_after_tokens = excluded.last_compact_after_tokens,
			compact_failures          = 0,
			compact_low_gain          = CASE WHEN ? != 0 THEN harness_bindings.compact_low_gain + 1 ELSE 0 END,
			updated_at                = excluded.updated_at
	`, ownerKind, ownerID, harness, hostID, turn, compactAt, afterTokens, initLowGain, now, initLowGain)
	return err
}

func pendingColdReasonMetaKey(botID, sessionID string) string {
	return "pending_cold_reason:" + strings.TrimSpace(botID) + ":" + strings.TrimSpace(sessionID)
}

func setPendingColdReasonTx(tx *sql.Tx, botID, sessionID string, reason ColdReason) error {
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	reason = NormalizeColdReason(string(reason))
	if tx == nil || botID == "" || sessionID == "" || reason == ColdReasonNone {
		return nil
	}
	_, err := tx.Exec(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, pendingColdReasonMetaKey(botID, sessionID), string(reason))
	return err
}

func (s *Store) SetPendingColdReason(botID, sessionID string, reason ColdReason) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	reason = NormalizeColdReason(string(reason))
	if botID == "" || sessionID == "" || reason == ColdReasonNone {
		return nil
	}
	return s.SetMeta(pendingColdReasonMetaKey(botID, sessionID), string(reason))
}

func (s *Store) ConsumePendingColdReason(botID, sessionID string) (ColdReason, error) {
	if s == nil || s.db == nil {
		return ColdReasonNone, nil
	}
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	if botID == "" || sessionID == "" {
		return ColdReasonNone, nil
	}
	key := pendingColdReasonMetaKey(botID, sessionID)
	tx, err := s.db.Begin()
	if err != nil {
		return ColdReasonNone, err
	}
	defer func() { _ = tx.Rollback() }()
	var val string
	err = tx.QueryRow(`SELECT value FROM meta WHERE key = ? LIMIT 1`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return ColdReasonNone, nil
	}
	if err != nil {
		return ColdReasonNone, err
	}
	if _, err := tx.Exec(`DELETE FROM meta WHERE key = ?`, key); err != nil {
		return ColdReasonNone, err
	}
	if err := tx.Commit(); err != nil {
		return ColdReasonNone, err
	}
	return NormalizeColdReason(val), nil
}
func (s *Store) ListHarnessBindings(ownerKind, ownerID string) ([]HarnessBinding, error) {
	if s == nil || s.reader() == nil {
		return []HarnessBinding{}, nil
	}
	ownerKind, ownerID = strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID)
	if ownerKind == "" || ownerID == "" {
		return []HarnessBinding{}, nil
	}
	rows, err := s.reader().Query(
		`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ?
		ORDER BY harness ASC
	`,
		ownerKind, ownerID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HarnessBinding{}
	for rows.Next() {
		b, err := scanHarnessBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (s *Store) DeleteHarnessBinding(ownerKind, ownerID, harness string) error {
	if s == nil || s.db == nil {
		return nil
	}
	ownerKind, ownerID, harness = strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID), strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return nil
	}
	_, err := s.db.Exec(`
		DELETE FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`, ownerKind, ownerID, harness)
	return err
}
func (s *Store) DeleteHarnessBindingsByOwner(ownerKind, ownerID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	ownerKind, ownerID = strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID)
	if ownerKind == "" || ownerID == "" {
		return nil
	}
	_, err := s.db.Exec(`
		DELETE FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ?
	`, ownerKind, ownerID)
	return err
}
func (s *Store) LatestSessionMessageSeq(sessionID string) (int64, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return 0, nil
	}
	var seq int64
	if err := s.reader().QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}
func latestSessionMessageSeqTx(tx *sql.Tx, sessionID string) (int64, error) {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return 0, nil
	}
	var seq int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}
func (s *Store) SessionContextMessagesAfterSeq(sessionID string, afterSeq int64, beforeMsgUID string) ([]ChatMessage, error) {
	if s == nil || s.reader() == nil {
		return []ChatMessage{}, nil
	}
	sessionID, beforeMsgUID = strings.TrimSpace(sessionID), strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return []ChatMessage{}, nil
	}
	var beforeRowID int64
	var beforeCreatedAt string
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var rows *sql.Rows
	var err error
	if beforeRowID > 0 {
		rows, err = s.reader().Query(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND id > ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			  AND (created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out'))
			ORDER BY created_at ASC, id ASC
		`,
			sessionID, afterSeq, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID,
		)
	} else {
		rows, err = s.reader().Query(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND id > ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			ORDER BY created_at ASC, id ASC
		`,
			sessionID, afterSeq, beforeMsgUID,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *Store) RecentSessionContextMessagesBefore(sessionID string, limit int, beforeMsgUID string) ([]ChatMessage, error) {
	if s == nil || s.reader() == nil || limit <= 0 {
		return []ChatMessage{}, nil
	}
	sessionID, beforeMsgUID = strings.TrimSpace(sessionID), strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return []ChatMessage{}, nil
	}
	var beforeRowID int64
	var beforeCreatedAt string
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var rows *sql.Rows
	var err error
	if beforeRowID > 0 {
		rows, err = s.reader().Query(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			  AND (created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out'))
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`,
			sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID, limit,
		)
	} else {
		rows, err = s.reader().Query(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`,
			sessionID, beforeMsgUID, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	reverseChatMessages(out)
	return out, nil
}
func (s *Store) FirstSessionUserMessage(sessionID, beforeMsgUID string) (ChatMessage, bool, error) {
	if s == nil || s.reader() == nil {
		return ChatMessage{}, false, nil
	}
	sessionID, beforeMsgUID = strings.TrimSpace(sessionID), strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return ChatMessage{}, false, nil
	}
	var beforeRowID int64
	var beforeCreatedAt string
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var row *sql.Row
	if beforeRowID > 0 {
		row = s.reader().QueryRow(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'bot_in')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			  AND (created_at < ? OR (created_at = ? AND id < ?))
			ORDER BY created_at ASC, id ASC
			LIMIT 1
		`,
			sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID,
		)
	} else {
		row = s.reader().QueryRow(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'bot_in')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			ORDER BY created_at ASC, id ASC
			LIMIT 1
		`,
			sessionID, beforeMsgUID,
		)
	}
	m, err := scanMessageRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatMessage{}, false, nil
	}
	if err != nil {
		return ChatMessage{}, false, err
	}
	return m, true, nil
}
func (s *Store) CountSessionContextMessagesBefore(sessionID, beforeMsgUID string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	sessionID, beforeMsgUID = strings.TrimSpace(sessionID), strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return 0, nil
	}
	var beforeRowID int64
	var beforeCreatedAt string
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var count int
	var err error
	if beforeRowID > 0 {
		err = s.reader().QueryRow(
			`
			SELECT COUNT(*)
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
			  AND (created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out'))
		`,
			sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID,
		).Scan(&count)
	} else {
		err = s.reader().QueryRow(
			`
			SELECT COUNT(*)
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND sender NOT LIKE 'task:%'
			  AND TRIM(text) != ''
		`,
			sessionID, beforeMsgUID,
		).Scan(&count)
	}
	return count, err
}
