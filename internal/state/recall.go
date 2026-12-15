package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func (s *Store) ListSessions(opts SessionListOptions) ([]SessionSummary, error) {
	limit := opts.Limit
	zzIf(limit <= 0, func() { limit = 20 })
	limit = min(limit, 100)
	where := []string{"1=1"}
	var args []any
	zzIf(!opts.IncludeActive, func() { where = append(where, "s.status != 'active'") })
	botFilter := strings.TrimSpace(opts.BotID)
	zzIf(botFilter != "" && botFilter != "*", func() { where, args = append(where, "s.bot_id = ?"), append(args, botFilter) })
	if len(opts.ExcludedBotIDs) > 0 {
		placeholders := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			placeholders[i], args = "?", append(args, id)
		}
		where = append(where, "s.bot_id NOT IN ("+strings.Join(placeholders, ",")+")")
	}
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		sqlStr := `
			SELECT ` + prefixCols(sessionSelectCols, "s.") + `
			FROM sessions s
			WHERE ` + strings.Join(where, " AND ") + `
			ORDER BY CASE WHEN s.status = 'active' THEN 1 ELSE 0 END ASC,
			         CASE WHEN s.ended_at != '' THEN s.ended_at ELSE s.last_active_at END DESC,
			         s.id DESC
			LIMIT ?
		`
		args = append(args, limit)
		rows, err := s.reader().Query(sqlStr, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []SessionSummary
		for rows.Next() {
			rec, err := scanSessionRow(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, toSummary(rec))
		}
		zzIf(out == nil, func() { out = []SessionSummary{} })
		return out, rows.Err()
	}
	matchedMsgCond, msgArgs := s.messageTextCondition(query)
	metaLike := "%" + escapeLike(strings.ToLower(query)) + "%"
	var qArgs []any
	qArgs = append(qArgs, args...)
	qArgs = append(qArgs, metaLike, metaLike, metaLike)
	qArgs = append(qArgs, msgArgs...)
	qArgs = append(qArgs, limit)
	sqlStr := `
		SELECT DISTINCT ` + prefixCols(sessionSelectCols, "s.") + `
		FROM sessions s
		WHERE ` + strings.Join(where, " AND ") + `
		  AND (
		    LOWER(s.title) LIKE ? ESCAPE '\'
		    OR LOWER(s.last_error) LIKE ? ESCAPE '\'
		    OR LOWER(s.handoff_note) LIKE ? ESCAPE '\'
		    OR EXISTS (
		      SELECT 1 FROM messages m
		      WHERE m.session_id = s.id
		        AND m.role NOT IN ('internal', 'context_rotation')
		        AND ` + matchedMsgCond + `
		    )
		  )
		ORDER BY s.last_active_at DESC, s.id DESC
		LIMIT ?
	`
	rows, err := s.reader().Query(sqlStr, qArgs...)
	if err != nil && canUseTrigramFTS(query) {
		matchedMsgCond, qArgs = `LOWER(m.text) LIKE ? ESCAPE '\'`, nil
		qArgs = append(qArgs, args...)
		qArgs = append(qArgs, metaLike, metaLike, metaLike, metaLike, limit)
		sqlStr = `
			SELECT DISTINCT ` + prefixCols(sessionSelectCols, "s.") + `
			FROM sessions s
			WHERE ` + strings.Join(where, " AND ") + `
			  AND (
			    LOWER(s.title) LIKE ? ESCAPE '\'
			    OR LOWER(s.last_error) LIKE ? ESCAPE '\'
			    OR LOWER(s.handoff_note) LIKE ? ESCAPE '\'
			    OR EXISTS (
			      SELECT 1 FROM messages m
			      WHERE m.session_id = s.id
			        AND m.role NOT IN ('internal', 'context_rotation')
			        AND ` + matchedMsgCond + `
			    )
			  )
			ORDER BY s.last_active_at DESC, s.id DESC
			LIMIT ?
		`
		rows, err = s.reader().Query(sqlStr, qArgs...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionSummary
	for rows.Next() {
		rec, err := scanSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, toSummary(rec))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		return []SessionSummary{}, nil
	}
	for i := range out {
		snips, _ := s.sessionSnippets(out[i].SessionID, query, 3)
		out[i].Snippets = snips
	}
	return out, nil
}
func prefixCols(cols, prefix string) string {
	parts := strings.Split(cols, ",")
	for i := range parts {
		trimmed := strings.TrimSpace(parts[i])
		zzIf(trimmed != "", func() { parts[i] = prefix + trimmed })
	}
	return strings.Join(parts, ", ")
}
func (s *Store) messageTextCondition(query string) (string, []any) {
	if canUseTrigramFTS(query) {
		if ftsQ := buildFTSQuery(query); ftsQ != "" {
			return `m.id IN (SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?)`, []any{ftsQ}
		}
	}
	like := "%" + escapeLike(strings.ToLower(strings.TrimSpace(query))) + "%"
	return `LOWER(m.text) LIKE ? ESCAPE '\'`, []any{like}
}
func (s *Store) sessionSnippets(sessionID, query string, max int) ([]SearchSnippet, error) {
	cond, args := s.messageTextCondition(query)
	args = append([]any{sessionID}, args...)
	args = append(args, max)
	rows, err := s.reader().Query(
		`
		SELECT m.msg_uid, m.turn, m.role, m.text, m.created_at
		FROM messages m
		WHERE m.session_id = ?
		  AND m.role NOT IN ('internal', 'context_rotation')
		  AND `+cond+`
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT ?
	`,
		args...,
	)
	if err != nil {
		like := "%" + escapeLike(strings.ToLower(strings.TrimSpace(query))) + "%"
		if rows, err = s.reader().Query(
			`
			SELECT m.msg_uid, m.turn, m.role, m.text, m.created_at
			FROM messages m
			WHERE m.session_id = ?
			  AND m.role NOT IN ('internal', 'context_rotation')
			  AND LOWER(m.text) LIKE ? ESCAPE '\'
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		`,
			sessionID, like, max,
		); err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	var snips []SearchSnippet
	for rows.Next() {
		var id, role, text, createdAt string
		var turn int
		if err := rows.Scan(&id, &turn, &role, &text, &createdAt); err != nil {
			continue
		}
		snips = append(snips, SearchSnippet{MessageID: id, Turn: turn, Role: role, Excerpt: buildSnippetExcerpt(text, query, 160), CreatedAt: createdAt})
	}
	for i, j := 0, len(snips)-1; i < j; i, j = i+1, j-1 {
		snips[i], snips[j] = snips[j], snips[i]
	}
	return snips, rows.Err()
}
func (s *Store) RecallSession(opts RecallOptions) (*RecallResult, error) {
	maxChars := opts.MaxChars
	zzIf(maxChars <= 0, func() { maxChars = defaultRecallMaxChars })
	if msgID := strings.TrimSpace(opts.MessageID); msgID != "" {
		row := s.reader().QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgID)
		m, err := scanMessageRow(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: message %q", ErrSessionNotFound, msgID)
			}
			return nil, err
		}
		var sess SessionRecord
		var found bool
		zzIf(m.SessionID != "", func() { sess, found = s.GetSessionByID(m.SessionID) })
		zzIf(!found, func() { sess = SessionRecord{ID: m.SessionID, BotID: m.BotID, Status: "unknown"} })
		if botIDFilter := strings.TrimSpace(opts.BotID); botIDFilter != "" && botIDFilter != "*" && sess.BotID != "" && botIDFilter != sess.BotID {
			return nil, fmt.Errorf("%w: message %q does not belong to bot %q", ErrSessionNotFound, msgID, opts.BotID)
		}
		return &RecallResult{Session: toSummary(sess), TotalCount: 1, Returned: 1, Offset: 0, HasMore: false, Messages: []ChatMessage{m}}, nil
	}
	var sess SessionRecord
	var found bool
	sid, botID := strings.TrimSpace(opts.SessionID), strings.TrimSpace(opts.BotID)
	if sid == "" || strings.EqualFold(sid, "previous") {
		if botID == "" || botID == "*" {
			return nil, fmt.Errorf("%w: botId is required to locate previous session", ErrSessionNotFound)
		}
		sess, found = s.LatestArchivedSession(botID)
	} else if strings.EqualFold(sid, "active") || strings.EqualFold(sid, "current") {
		if botID == "" || botID == "*" {
			return nil, fmt.Errorf("%w: botId is required to locate active session", ErrSessionNotFound)
		}
		sess, found = s.Get(botID)
	} else {
		row := s.reader().QueryRow(`SELECT `+sessionSelectCols+` FROM sessions WHERE id = ? LIMIT 1`, sid)
		if r, err := scanSessionRow(row); err == nil {
			zzIf(botID == "" || botID == "*" || r.BotID == botID, func() { sess, found = r, true })
		}
		if !found {
			q, args := `SELECT `+sessionSelectCols+` FROM sessions WHERE runtime_session_id = ?`, []any{sid}
			if botID != "" && botID != "*" {
				q += ` AND bot_id = ?`
				args = append(args, botID)
			}
			q += ` ORDER BY ` + runtimeSessionOrderSQL + ` LIMIT 1`
			if r, err := scanSessionRow(s.reader().QueryRow(q, args...)); err == nil {
				sess, found = r, true
			}
		}
	}
	if !found {
		return nil, ErrSessionNotFound
	}
	q := strings.TrimSpace(opts.Query)
	var total int
	var sliced []ChatMessage
	var startOffset int
	var hasMore bool
	if q == "" {
		if err := s.reader().QueryRow(`SELECT COUNT(*) FROM messages WHERE session_id = ?`, sess.ID).Scan(&total); err != nil {
			return nil, err
		}
		var rows *sql.Rows
		var err error
		if opts.Offset > 0 || opts.Limit > 0 {
			off, lim := max(0, opts.Offset), opts.Limit
			zzIf(lim <= 0, func() { lim = 20 })
			if lim = min(lim, 100); off < total {
				if rows, err = s.reader().Query(
					`
					SELECT `+messageSelectCols+`
					FROM messages
					WHERE session_id = ?
					ORDER BY created_at ASC, id ASC
					LIMIT ? OFFSET ?
				`,
					sess.ID, lim, off,
				); err != nil {
					return nil, err
				}
				startOffset, hasMore = off, off+lim < total
			} else {
				startOffset, sliced = total, []ChatMessage{}
			}
		} else {
			tail := opts.Tail
			zzIf(tail <= 0, func() { tail = 20 })
			tail = min(tail, 100)
			zzIf(total > tail, func() { startOffset, hasMore = total-tail, true })
			if rows, err = s.reader().Query(
				`
				SELECT `+messageSelectCols+`
				FROM messages
				WHERE session_id = ?
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			`,
				sess.ID, tail,
			); err != nil {
				return nil, err
			}
		}
		if rows != nil {
			defer rows.Close()
			for rows.Next() {
				m, err := scanMessageRow(rows)
				if err != nil {
					return nil, err
				}
				sliced = append(sliced, m)
			}
			if err := rows.Err(); err != nil {
				return nil, err
			}
			zzIf(!(opts.Offset > 0 || opts.Limit > 0), func() { reverseChatMessages(sliced) })
		}
	} else {
		rows, err := s.reader().Query(
			`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE session_id = ?
			ORDER BY created_at ASC, id ASC
		`,
			sess.ID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var pool []ChatMessage
		var prev ChatMessage
		var hasPrev, prevAdded, includeNext bool
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return nil, err
			}
			matched := containsCaseInsensitive(m.Text, q)
			zzIf(!matched && len(m.Tools) > 0, func() { matched = containsCaseInsensitive(strings.Join(m.Tools, " "), q) })
			if matched {
				zzIf(hasPrev && !prevAdded, func() { pool = append(pool, prev) })
				pool, prevAdded, includeNext = append(pool, m), true, true
			} else if includeNext {
				pool, prevAdded, includeNext = append(pool, m), true, false
			} else {
				prevAdded = false
			}
			prev, hasPrev = m, true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if total = len(pool); opts.Offset > 0 || opts.Limit > 0 {
			off, lim := max(0, opts.Offset), opts.Limit
			zzIf(lim <= 0, func() { lim = 20 })
			if lim = min(lim, 100); off < total {
				end := min(total, off+lim)
				sliced, startOffset, hasMore = append(sliced, pool[off:end]...), off, end < total
			} else {
				startOffset, sliced = total, []ChatMessage{}
			}
		} else {
			tail := opts.Tail
			zzIf(tail <= 0, func() { tail = 20 })
			tail = min(tail, 100)
			zzIf(total > tail, func() { startOffset, hasMore = total-tail, true })
			sliced = append(sliced, pool[startOffset:]...)
		}
	}
	for i := range sliced {
		truncateMessageText(&sliced[i], maxChars)
	}
	zzIf(sliced == nil, func() { sliced = []ChatMessage{} })
	return &RecallResult{Session: toSummary(sess), TotalCount: total, Returned: len(sliced), Offset: startOffset, HasMore: hasMore, Messages: sliced}, nil
}
