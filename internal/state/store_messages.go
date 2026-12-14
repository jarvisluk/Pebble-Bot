package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const messageSelectColsNoTS = `
  msg_uid, session_id, bot_id, turn, role, sender, recipient,
  text, media_json, stage_json, card_json, tools_json, duration_ms, cost_usd,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
  context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, client_msg_id, origin_host,
  steered, bot_read_at
`

const messageSelectCols = `
  msg_uid, session_id, bot_id, turn, role, sender, recipient,
  text, media_json, stage_json, card_json, tools_json, duration_ms, cost_usd,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
  context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, client_msg_id, origin_host,
  steered, bot_read_at, created_at
`

const messageNormCreatedAtSQL = `CASE
  WHEN LENGTH(created_at) = 30 AND SUBSTR(created_at, 20, 1) = '.' AND SUBSTR(created_at, 30, 1) = 'Z' THEN created_at
  WHEN LENGTH(created_at) = 20 AND SUBSTR(created_at, 20, 1) = 'Z' THEN SUBSTR(created_at, 1, 19) || '.000000000Z'
  WHEN LENGTH(created_at) > 20 AND SUBSTR(created_at, 20, 1) = '.' AND SUBSTR(created_at, -1, 1) = 'Z' THEN SUBSTR(RTRIM(created_at, 'Z') || '000000000', 1, 29) || 'Z'
  ELSE COALESCE(SUBSTR(RTRIM(strftime('%Y-%m-%dT%H:%M:%fZ', created_at), 'Z') || '000000000', 1, 29) || 'Z', created_at)
END`

type MessageTurnMeta struct {
	Tools            []string
	DurationMs       int64
	CostUSD          float64
	InputTokens      int
	OutputTokens     int
	CacheReadTokens        int
	CacheWriteTokens       int
	ContextTokens          int
	FirstStepContextTokens int
	CacheHitRate           *float64
	Stage            *StageRef
}

func (s *Store) AppendMessage(msg ChatMessage) (ChatMessage, error) {
	if msg.ID == "" {
		msg.ID = s.newMessageUID()
	}
	if strings.TrimSpace(msg.CreatedAt) == "" {
		msg.CreatedAt = formatFixedUTC(time.Now())
	} else {
		msg.CreatedAt = NormalizeTimestampUTC(msg.CreatedAt)
	}
	mediaJSON := "[]"
	if len(msg.Media) > 0 {
		if b, err := json.Marshal(msg.Media); err == nil {
			mediaJSON = string(b)
		}
	}
	stageJSON := ""
	if msg.Stage != nil {
		if b, err := json.Marshal(msg.Stage); err == nil {
			stageJSON = string(b)
		}
	}
	cardJSON := ""
	if msg.Card != nil {
		if b, err := json.Marshal(msg.Card); err == nil {
			cardJSON = string(b)
		}
	}
	toolsJSON := "[]"
	if len(msg.Tools) > 0 {
		if b, err := json.Marshal(msg.Tools); err == nil {
			toolsJSON = string(b)
		}
	}
	cacheHitRate := -1.0
	if msg.CacheHitRate != nil {
		cacheHitRate = *msg.CacheHitRate
	}
	rotationJSON := ""
	if msg.Rotation != nil {
		if b, err := json.Marshal(msg.Rotation); err == nil {
			rotationJSON = string(b)
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return msg, err
	}
	defer func() { _ = tx.Rollback() }()

	steeredInt := 0
	if msg.Steered {
		steeredInt = 1
	}
	if _, err := tx.Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, stage_json, card_json, tools_json, duration_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, client_msg_id, origin_host, steered, bot_read_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, msg.ID, msg.SessionID, msg.BotID, msg.Turn, msg.Role, msg.From, msg.To, msg.Text, mediaJSON, stageJSON, cardJSON, toolsJSON, msg.DurationMs, msg.CostUSD, msg.InputTokens, msg.OutputTokens, msg.CacheReadTokens, msg.CacheWriteTokens, msg.ContextTokens, msg.FirstStepContextTokens, cacheHitRate, rotationJSON, msg.ClientMsgID, msg.OriginHost, steeredInt, strings.TrimSpace(msg.BotReadAt), msg.CreatedAt); err != nil {
		return msg, err
	}

	if msg.SessionID != "" && (msg.Role == "user" || (msg.Role == "bot_in" && msg.To == "")) {
		summary := firstLineSummary(msg.Text, 120)
		if summary != "" {
			_, _ = tx.Exec(`
				UPDATE sessions
				SET title = CASE WHEN title = '' THEN ? ELSE title END,
				    last_active_at = ?
				WHERE id = ?
			`, summary, msg.CreatedAt, msg.SessionID)
		}
	}

	if err := tx.Commit(); err != nil {
		return msg, err
	}
	return msg, nil
}

func (s *Store) ReassignMessageSession(msgID, sessionID string, turn int) error {
	if msgID == "" || sessionID == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var text, createdAt string
	err = tx.QueryRow(`SELECT text, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, msgID).Scan(&text, &createdAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE messages SET session_id = ?, turn = ? WHERE msg_uid = ?`, sessionID, turn, msgID); err != nil {
		return err
	}
	if summary := firstLineSummary(text, 120); summary != "" {
		_, _ = tx.Exec(`
			UPDATE sessions
			SET title = CASE WHEN title = '' THEN ? ELSE title END,
			    last_active_at = ?
			WHERE id = ?
		`, summary, createdAt, sessionID)
	}
	return tx.Commit()
}

func (s *Store) UpdateMessageMeta(msgID string, tools []string, durationMs int64, costUSD float64, inTok, outTok int, cacheToks ...int) (ChatMessage, bool, error) {
	if msgID == "" {
		return ChatMessage{}, false, nil
	}
	toolsJSON := "[]"
	if len(tools) > 0 {
		if b, err := json.Marshal(tools); err == nil {
			toolsJSON = string(b)
		}
	}
	var (
		res sql.Result
		err error
	)
	if len(cacheToks) > 0 {
		cacheRead := cacheToks[0]
		cacheWrite := 0
		if len(cacheToks) > 1 {
			cacheWrite = cacheToks[1]
		}
		res, err = s.db.Exec(`
			UPDATE messages
			SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?,
			    cache_read_tokens = ?, cache_write_tokens = ?
			WHERE msg_uid = ?
		`, toolsJSON, durationMs, costUSD, inTok, outTok, cacheRead, cacheWrite, msgID)
	} else {
		res, err = s.db.Exec(`
			UPDATE messages
			SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?
			WHERE msg_uid = ?
		`, toolsJSON, durationMs, costUSD, inTok, outTok, msgID)
	}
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
	row := s.db.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) UpdateMessageTurnMeta(msgID string, meta MessageTurnMeta) (ChatMessage, bool, error) {
	if msgID == "" {
		return ChatMessage{}, false, nil
	}
	toolsJSON := "[]"
	if len(meta.Tools) > 0 {
		if b, err := json.Marshal(meta.Tools); err == nil {
			toolsJSON = string(b)
		}
	}
	cacheHitRate := -1.0
	if meta.CacheHitRate != nil {
		cacheHitRate = *meta.CacheHitRate
	}
	stageJSON := ""
	if meta.Stage != nil {
		if b, err := json.Marshal(meta.Stage); err == nil {
			stageJSON = string(b)
		}
	}
	res, err := s.db.Exec(`
		UPDATE messages
		SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?,
		    cache_read_tokens = ?, cache_write_tokens = ?, context_tokens = ?, first_step_context_tokens = ?, cache_hit_rate = ?,
		    stage_json = CASE WHEN ? != '' AND stage_json = '' THEN ? ELSE stage_json END
		WHERE msg_uid = ?
	`, toolsJSON, meta.DurationMs, meta.CostUSD, meta.InputTokens, meta.OutputTokens,
		meta.CacheReadTokens, meta.CacheWriteTokens, meta.ContextTokens, meta.FirstStepContextTokens, cacheHitRate, stageJSON, stageJSON, msgID)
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
	row := s.db.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) UpdateMessageRotation(msgUID string, rec ContextRotationRecord) (ChatMessage, bool, error) {
	if msgUID == "" {
		return ChatMessage{}, false, nil
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return ChatMessage{}, false, err
	}
	res, err := s.db.Exec(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ?`, string(b), msgUID)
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
	row := s.db.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgUID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) GetMessageByUID(msgUID string) (ChatMessage, bool, error) {
	if s == nil || s.reader() == nil || strings.TrimSpace(msgUID) == "" {
		return ChatMessage{}, false, nil
	}
	row := s.reader().QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgUID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) UpdateMessageCard(msgUID string, card ChatCard) (ChatMessage, bool, error) {
	if s == nil || s.db == nil || strings.TrimSpace(msgUID) == "" {
		return ChatMessage{}, false, nil
	}
	b, err := json.Marshal(card)
	if err != nil {
		return ChatMessage{}, false, err
	}
	res, err := s.db.Exec(`UPDATE messages SET card_json = ? WHERE msg_uid = ?`, string(b), msgUID)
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
	row := s.db.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgUID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) MarkMessagesBotRead(msgUIDs []string, readAt string) ([]ChatMessage, error) {
	if s == nil || s.db == nil || len(msgUIDs) == 0 {
		return nil, nil
	}
	readAt = strings.TrimSpace(readAt)
	if readAt == "" {
		readAt = formatFixedUTC(time.Now())
	} else {
		readAt = NormalizeTimestampUTC(readAt)
	}
	updated := make([]ChatMessage, 0, len(msgUIDs))
	seen := make(map[string]bool, len(msgUIDs))
	for _, id := range msgUIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		res, err := s.db.Exec(`UPDATE messages SET bot_read_at = ? WHERE msg_uid = ? AND bot_read_at = ''`, readAt, id)
		if err != nil {
			return updated, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			row := s.db.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, id)
			if m, err := scanMessageRow(row); err == nil {
				updated = append(updated, m)
			}
		}
	}
	return updated, nil
}

func (s *Store) RecentContextMessages(botID string, limit int) ([]ChatMessage, error) {
	return s.RecentContextMessagesBefore(botID, limit, "")
}

func (s *Store) RecentContextMessagesBefore(botID string, limit int, beforeMsgUID string) ([]ChatMessage, error) {
	if limit <= 0 {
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
					WHERE bot_id = ?
					  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
					  AND sender NOT LIKE 'routine:%'
					  AND TRIM(text) != ''
				) norm
				WHERE created_at < ? OR (created_at = ? AND id < ?)
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			) sub
			ORDER BY created_at ASC, _row_id ASC
		`, botID, beforeCreatedAt, beforeCreatedAt, beforeRowID, limit)
	} else {
		rows, err = s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT `+messageSelectCols+`, id AS _row_id
				FROM (
					SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
					FROM messages
					WHERE bot_id = ?
					  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
					  AND sender NOT LIKE 'routine:%'
					  AND TRIM(text) != ''
				) norm
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			) sub
			ORDER BY created_at ASC, _row_id ASC
		`, botID, limit)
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

func (s *Store) ListMessages(botID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.reader().Query(`
		SELECT `+messageSelectCols+`
		FROM (
			SELECT `+messageSelectCols+`, id AS _row_id
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE bot_id = ? AND role != 'internal'
			) norm
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		) sub
		ORDER BY created_at ASC, _row_id ASC
	`, botID, limit)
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
	return reorderRotationDividers(out), nil
}

func reorderRotationDividers(msgs []ChatMessage) []ChatMessage {
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role != "context_rotation" || m.SessionID == "" || m.Turn != 0 {
			continue
		}
		target := i
		for j := 0; j < i; j++ {
			if msgs[j].SessionID == m.SessionID && msgs[j].Role != "context_rotation" {
				target = j
				break
			}
		}
		if target < i {
			copy(msgs[target+1:i+1], msgs[target:i])
			msgs[target] = m
		}
	}
	return msgs
}

func (s *Store) ListCollabMessages(botID, peerID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	peerTag := "bot:" + peerID
	rows, err := s.reader().Query(`
		SELECT `+messageSelectCols+`
		FROM (
			SELECT `+messageSelectCols+`, id AS _row_id
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE bot_id = ? AND role IN ('bot_out', 'bot_in') AND (sender = ? OR recipient = ?)
			) norm
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		) sub
		ORDER BY created_at ASC, _row_id ASC
	`, botID, peerTag, peerTag, limit)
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
