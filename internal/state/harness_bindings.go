package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	HarnessBindingOwnerSession = "session"
	HarnessBindingOwnerTask    = "task"
)

type HarnessBinding struct {
	OwnerKind               string `json:"ownerKind"`
	OwnerID                 string `json:"ownerId"`
	Harness                 string `json:"harness"`
	RuntimeSessionID        string `json:"runtimeSessionId,omitempty"`
	LastSyncedSeq           int64  `json:"lastSyncedSeq,omitempty"`
	LastProvider            string `json:"lastProvider,omitempty"`
	LastModel               string `json:"lastModel,omitempty"`
	LastContextTokens       int    `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int    `json:"lastContextWindowTokens,omitempty"`
	LastCacheTouchAt        string `json:"lastCacheTouchAt,omitempty"`
	LastCacheTTLSec         int    `json:"lastCacheTtlSec,omitempty"`
	UpdatedAt               string `json:"updatedAt,omitempty"`
}

const harnessBindingSelectCols = `
  owner_kind, owner_id, harness, runtime_session_id,
  last_synced_seq, last_provider, last_model,
  last_context_tokens, last_context_window_tokens,
  last_cache_touch_at, last_cache_ttl_sec, updated_at
`

func scanHarnessBinding(scanner interface{ Scan(...any) error }) (HarnessBinding, error) {
	var b HarnessBinding
	err := scanner.Scan(
		&b.OwnerKind,
		&b.OwnerID,
		&b.Harness,
		&b.RuntimeSessionID,
		&b.LastSyncedSeq,
		&b.LastProvider,
		&b.LastModel,
		&b.LastContextTokens,
		&b.LastContextWindowTokens,
		&b.LastCacheTouchAt,
		&b.LastCacheTTLSec,
		&b.UpdatedAt,
	)
	if err != nil {
		return HarnessBinding{}, err
	}
	return b, nil
}

func (s *Store) GetHarnessBinding(ownerKind, ownerID, harness string) (HarnessBinding, bool, error) {
	if s == nil || s.reader() == nil {
		return HarnessBinding{}, false, nil
	}
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	harness = strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return HarnessBinding{}, false, nil
	}
	row := s.reader().QueryRow(`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`, ownerKind, ownerID, harness)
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
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	harness = strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return HarnessBinding{}, false, nil
	}
	row := tx.QueryRow(`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`, ownerKind, ownerID, harness)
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
	b, err := normalizeHarnessBinding(b)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO harness_bindings(
			owner_kind, owner_id, harness, runtime_session_id,
			last_synced_seq, last_provider, last_model,
			last_context_tokens, last_context_window_tokens,
			last_cache_touch_at, last_cache_ttl_sec, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
			runtime_session_id         = excluded.runtime_session_id,
			last_synced_seq            = excluded.last_synced_seq,
			last_provider              = excluded.last_provider,
			last_model                 = excluded.last_model,
			last_context_tokens        = excluded.last_context_tokens,
			last_context_window_tokens = excluded.last_context_window_tokens,
			last_cache_touch_at        = excluded.last_cache_touch_at,
			last_cache_ttl_sec         = excluded.last_cache_ttl_sec,
			updated_at                 = excluded.updated_at
	`, b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastSyncedSeq, b.LastProvider, b.LastModel, b.LastContextTokens, b.LastContextWindowTokens, b.LastCacheTouchAt, b.LastCacheTTLSec, b.UpdatedAt)
	return err
}

func upsertHarnessBindingTx(tx *sql.Tx, b HarnessBinding) error {
	b, err := normalizeHarnessBinding(b)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO harness_bindings(
			owner_kind, owner_id, harness, runtime_session_id,
			last_synced_seq, last_provider, last_model,
			last_context_tokens, last_context_window_tokens,
			last_cache_touch_at, last_cache_ttl_sec, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(owner_kind, owner_id, harness) DO UPDATE SET
			runtime_session_id         = excluded.runtime_session_id,
			last_synced_seq            = excluded.last_synced_seq,
			last_provider              = excluded.last_provider,
			last_model                 = excluded.last_model,
			last_context_tokens        = excluded.last_context_tokens,
			last_context_window_tokens = excluded.last_context_window_tokens,
			last_cache_touch_at        = excluded.last_cache_touch_at,
			last_cache_ttl_sec         = excluded.last_cache_ttl_sec,
			updated_at                 = excluded.updated_at
	`, b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastSyncedSeq, b.LastProvider, b.LastModel, b.LastContextTokens, b.LastContextWindowTokens, b.LastCacheTouchAt, b.LastCacheTTLSec, b.UpdatedAt)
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
	b.UpdatedAt = strings.TrimSpace(b.UpdatedAt)
	if b.OwnerKind == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding owner_kind is required")
	}
	if b.OwnerID == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding owner_id is required")
	}
	if b.Harness == "" {
		return HarnessBinding{}, fmt.Errorf("harness binding harness is required")
	}
	if b.LastSyncedSeq < 0 {
		b.LastSyncedSeq = 0
	}
	if b.LastContextTokens < 0 {
		b.LastContextTokens = 0
	}
	if b.LastContextWindowTokens < 0 {
		b.LastContextWindowTokens = 0
	}
	if b.UpdatedAt == "" {
		b.UpdatedAt = formatFixedUTC(time.Now())
	}
	return b, nil
}

func (s *Store) ListHarnessBindings(ownerKind, ownerID string) ([]HarnessBinding, error) {
	if s == nil || s.reader() == nil {
		return []HarnessBinding{}, nil
	}
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	if ownerKind == "" || ownerID == "" {
		return []HarnessBinding{}, nil
	}
	rows, err := s.reader().Query(`
		SELECT `+harnessBindingSelectCols+`
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ?
		ORDER BY harness ASC
	`, ownerKind, ownerID)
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
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	harness = strings.TrimSpace(harness)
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
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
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
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0, nil
	}
	var seq int64
	if err := s.reader().QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}

func latestSessionMessageSeqTx(tx *sql.Tx, sessionID string) (int64, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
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
	sessionID = strings.TrimSpace(sessionID)
	beforeMsgUID = strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return []ChatMessage{}, nil
	}
	var (
		beforeRowID     int64
		beforeCreatedAt string
	)
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(
			`SELECT id, `+messageNormCreatedAtSQL+` FROM messages WHERE msg_uid = ? LIMIT 1`,
			beforeMsgUID,
		).Scan(&beforeRowID, &beforeCreatedAt)
	}

	var (
		rows *sql.Rows
		err  error
	)
	if beforeRowID > 0 {
		rows, err = s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
				  AND id > ?
				  AND msg_uid != ?
				  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
				  AND sender NOT LIKE 'routine:%'
				  AND TRIM(text) != ''
			) norm
			WHERE created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out')
			ORDER BY created_at ASC, id ASC
		`, sessionID, afterSeq, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID)
	} else {
		rows, err = s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
				  AND id > ?
				  AND msg_uid != ?
				  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
				  AND sender NOT LIKE 'routine:%'
				  AND TRIM(text) != ''
			) norm
			ORDER BY created_at ASC, id ASC
		`, sessionID, afterSeq, beforeMsgUID)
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
	sessionID = strings.TrimSpace(sessionID)
	beforeMsgUID = strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return []ChatMessage{}, nil
	}
	var (
		beforeRowID     int64
		beforeCreatedAt string
	)
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(
			`SELECT id, `+messageNormCreatedAtSQL+` FROM messages WHERE msg_uid = ? LIMIT 1`,
			beforeMsgUID,
		).Scan(&beforeRowID, &beforeCreatedAt)
	}

	var (
		rows *sql.Rows
		err  error
	)
	if beforeRowID > 0 {
		rows, err = s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT `+messageSelectCols+`, id AS _row_id
				FROM (
					SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
					FROM messages
					WHERE session_id = ?
					  AND msg_uid != ?
					  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
					  AND sender NOT LIKE 'routine:%'
					  AND TRIM(text) != ''
				) norm
				WHERE created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out')
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			) sub
			ORDER BY created_at ASC, _row_id ASC
		`, sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID, limit)
	} else {
		rows, err = s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT `+messageSelectCols+`, id AS _row_id
				FROM (
					SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
					FROM messages
					WHERE session_id = ?
					  AND msg_uid != ?
					  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
					  AND sender NOT LIKE 'routine:%'
					  AND TRIM(text) != ''
				) norm
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			) sub
			ORDER BY created_at ASC, _row_id ASC
		`, sessionID, beforeMsgUID, limit)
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

func (s *Store) FirstSessionUserMessage(sessionID, beforeMsgUID string) (ChatMessage, bool, error) {
	if s == nil || s.reader() == nil {
		return ChatMessage{}, false, nil
	}
	sessionID = strings.TrimSpace(sessionID)
	beforeMsgUID = strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return ChatMessage{}, false, nil
	}
	var (
		beforeRowID     int64
		beforeCreatedAt string
	)
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(
			`SELECT id, `+messageNormCreatedAtSQL+` FROM messages WHERE msg_uid = ? LIMIT 1`,
			beforeMsgUID,
		).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var row *sql.Row
	if beforeRowID > 0 {
		row = s.reader().QueryRow(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
				  AND msg_uid != ?
				  AND role IN ('user', 'bot_in')
				  AND sender NOT LIKE 'routine:%'
				  AND TRIM(text) != ''
			) norm
			WHERE created_at < ? OR (created_at = ? AND id < ?)
			ORDER BY created_at ASC, id ASC
			LIMIT 1
		`, sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID)
	} else {
		row = s.reader().QueryRow(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
				  AND msg_uid != ?
				  AND role IN ('user', 'bot_in')
				  AND sender NOT LIKE 'routine:%'
				  AND TRIM(text) != ''
			) norm
			ORDER BY created_at ASC, id ASC
			LIMIT 1
		`, sessionID, beforeMsgUID)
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
	sessionID = strings.TrimSpace(sessionID)
	beforeMsgUID = strings.TrimSpace(beforeMsgUID)
	if sessionID == "" {
		return 0, nil
	}
	var (
		beforeRowID     int64
		beforeCreatedAt string
	)
	if beforeMsgUID != "" {
		_ = s.reader().QueryRow(
			`SELECT id, `+messageNormCreatedAtSQL+` FROM messages WHERE msg_uid = ? LIMIT 1`,
			beforeMsgUID,
		).Scan(&beforeRowID, &beforeCreatedAt)
	}
	var count int
	var err error
	if beforeRowID > 0 {
		err = s.reader().QueryRow(`
			SELECT COUNT(*)
			FROM (
				SELECT id, role, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
				  AND msg_uid != ?
				  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
				  AND sender NOT LIKE 'routine:%'
				  AND TRIM(text) != ''
			) norm
			WHERE created_at < ? OR (created_at = ? AND id < ?) OR role IN ('assistant', 'agent_reply', 'bot_out')
		`, sessionID, beforeMsgUID, beforeCreatedAt, beforeCreatedAt, beforeRowID).Scan(&count)
	} else {
		err = s.reader().QueryRow(`
			SELECT COUNT(*)
			FROM messages
			WHERE session_id = ?
			  AND msg_uid != ?
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND TRIM(text) != ''
		`, sessionID, beforeMsgUID).Scan(&count)
	}
	return count, err
}
