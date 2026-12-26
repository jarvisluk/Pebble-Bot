package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var sessionSelectColsS = prefixCols(sessionSelectCols, "s.")

func (s *Store) ListSessions(opts SessionListOptions) ([]SessionSummary, error) {
	limit := opts.Limit
	zzIf(limit <= 0, func() { limit = 20 })
	limit = min(limit, 100)
	where := []string{"1=1"}
	var args []any
	if opts.ActiveOnly {
		where = append(where, "s.status = 'active'")
	} else if !opts.IncludeActive {
		where = append(where, "s.status != 'active'")
	}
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
			SELECT ` + sessionSelectColsS + `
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
		return scanAllRows(rows, func(r rowScanner) (SessionSummary, error) {
			rec, err := scanSessionRow(r)
			return toSummary(rec), err
		}, min(limit, 32))
	}
	buildSearchSQL := func(msgClause string) string {
		return `
		SELECT DISTINCT ` + sessionSelectColsS + `
		FROM sessions s
		WHERE ` + strings.Join(where, " AND ") + `
		  AND (
		    LOWER(s.title) LIKE ? ESCAPE '\'
		    OR LOWER(s.last_error) LIKE ? ESCAPE '\'
		    OR LOWER(s.handoff_note) LIKE ? ESCAPE '\'
		    OR ` + msgClause + `
		  )
		ORDER BY s.last_active_at DESC, s.id DESC
		LIMIT ?`
	}
	metaLike := "%" + escapeLike(strings.ToLower(query)) + "%"
	var rows *sql.Rows
	var err error
	if canUseTrigramFTS(query) {
		if ftsQ := buildFTSQuery(query); ftsQ != "" {
			ftsClause := `s.id IN (
		      SELECT m.session_id
		      FROM messages_fts f
		      JOIN messages m ON m.id = f.rowid
		      WHERE messages_fts MATCH ?
		        AND m.role NOT IN ('internal', 'context_rotation')
		    )`
			qArgs := append(append([]any{}, args...), metaLike, metaLike, metaLike, ftsQ, limit)
			rows, err = s.reader().Query(buildSearchSQL(ftsClause), qArgs...)
		}
	}
	if rows == nil {
		likeClause := `EXISTS (
		      SELECT 1 FROM messages m
		      WHERE m.session_id = s.id
		        AND m.role NOT IN ('internal', 'context_rotation')
		        AND LOWER(m.text) LIKE ? ESCAPE '\'
		    )`
		qArgs := append(append([]any{}, args...), metaLike, metaLike, metaLike, metaLike, limit)
		rows, err = s.reader().Query(buildSearchSQL(likeClause), qArgs...)
	}
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, func(r rowScanner) (SessionSummary, error) {
		rec, err := scanSessionRow(r)
		return toSummary(rec), err
	}, min(limit, 32))
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		sids := make([]string, len(out))
		for i := range out {
			sids[i] = out[i].SessionID
		}
		if snipsBySession, sErr := s.sessionSnippetsBatch(sids, query, 3); sErr == nil {
			for i := range out {
				out[i].Snippets = snipsBySession[out[i].SessionID]
			}
		} else {
			for i := range out {
				snips, _ := s.sessionSnippets(out[i].SessionID, query, 3)
				out[i].Snippets = snips
			}
		}
	}
	return out, nil
}
func (s *Store) sessionSnippetsBatch(sessionIDs []string, query string, maxPerSession int) (map[string][]SearchSnippet, error) {
	result := make(map[string][]SearchSnippet, len(sessionIDs))
	if len(sessionIDs) == 0 || maxPerSession <= 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(sessionIDs)), ",")
	var rows *sql.Rows
	var err error
	if canUseTrigramFTS(query) {
		if ftsQ := buildFTSQuery(query); ftsQ != "" {
			args := make([]any, 0, len(sessionIDs)+1)
			args = append(args, ftsQ)
			for _, sid := range sessionIDs {
				args = append(args, sid)
			}
			rows, err = s.reader().Query(
				`
				SELECT m.session_id, m.msg_uid, m.turn, m.role, m.text, m.created_at
				FROM messages_fts f
				JOIN messages m ON m.id = f.rowid
				WHERE messages_fts MATCH ?
				  AND m.session_id IN (`+placeholders+`)
				  AND m.role NOT IN ('internal', 'context_rotation')
				  AND NOT (
				    m.role = 'agent_reply'
				    AND m.session_id != ''
				    AND m.turn > 0
				    AND EXISTS (
				      SELECT 1 FROM messages m2
				      WHERE m2.bot_id = m.bot_id
				        AND m2.session_id = m.session_id
				        AND m2.turn = m.turn
				        AND m2.role = 'assistant'
				        AND TRIM(m2.text) != ''
				    )
				  )
				ORDER BY m.created_at DESC, m.id DESC
			`,
				args...,
			)
		}
	}
	if rows == nil {
		like := "%" + escapeLike(strings.ToLower(strings.TrimSpace(query))) + "%"
		args := make([]any, 0, len(sessionIDs)+1)
		for _, sid := range sessionIDs {
			args = append(args, sid)
		}
		args = append(args, like)
		rows, err = s.reader().Query(
			`
			SELECT m.session_id, m.msg_uid, m.turn, m.role, m.text, m.created_at
			FROM messages m
			WHERE m.session_id IN (`+placeholders+`)
			  AND m.role NOT IN ('internal', 'context_rotation')
			  AND NOT (
			    m.role = 'agent_reply'
			    AND m.session_id != ''
			    AND m.turn > 0
			    AND EXISTS (
			      SELECT 1 FROM messages m2
			      WHERE m2.bot_id = m.bot_id
			        AND m2.session_id = m.session_id
			        AND m2.turn = m.turn
			        AND m2.role = 'assistant'
			        AND TRIM(m2.text) != ''
			    )
			  )
			  AND LOWER(m.text) LIKE ? ESCAPE '\'
			ORDER BY m.created_at DESC, m.id DESC
		`,
			args...,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rawSID, rawID, rawRole, rawText, rawCreatedAt sql.RawBytes
	targetSessions := len(sessionIDs)
	filledSessions := 0
	for rows.Next() {
		var turn int
		if err := rows.Scan(&rawSID, &rawID, &turn, &rawRole, &rawText, &rawCreatedAt); err != nil {
			continue
		}
		snips := result[string(rawSID)]
		if len(snips) >= maxPerSession {
			continue
		}
		sid := string(rawSID)
		if snips == nil {
			snips = make([]SearchSnippet, 0, maxPerSession)
		}
		snips = append(snips, SearchSnippet{
			MessageID: string(rawID),
			Turn:      turn,
			Role:      string(rawRole),
			Excerpt:   buildSnippetExcerpt(string(rawText), query, 160),
			CreatedAt: string(rawCreatedAt),
		})
		result[sid] = snips
		if len(snips) == maxPerSession {
			filledSessions++
			if filledSessions >= targetSessions {
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for sid, snips := range result {
		for i, j := 0, len(snips)-1; i < j; i, j = i+1, j-1 {
			snips[i], snips[j] = snips[j], snips[i]
		}
		result[sid] = snips
	}
	return result, nil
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
		  AND NOT (
		    m.role = 'agent_reply'
		    AND m.session_id != ''
		    AND m.turn > 0
		    AND EXISTS (
		      SELECT 1 FROM messages m2
		      WHERE m2.bot_id = m.bot_id
		        AND m2.session_id = m.session_id
		        AND m2.turn = m.turn
		        AND m2.role = 'assistant'
		        AND TRIM(m2.text) != ''
		    )
		  )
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
			  AND NOT (
			    m.role = 'agent_reply'
			    AND m.session_id != ''
			    AND m.turn > 0
			    AND EXISTS (
			      SELECT 1 FROM messages m2
			      WHERE m2.bot_id = m.bot_id
			        AND m2.session_id = m.session_id
			        AND m2.turn = m.turn
			        AND m2.role = 'assistant'
			        AND TRIM(m2.text) != ''
			    )
			  )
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
		if err := s.reader().QueryRow(`SELECT COUNT(*) FROM messages WHERE session_id = ? AND NOT (messages.role = 'agent_reply' AND messages.session_id != '' AND messages.turn > 0 AND EXISTS (SELECT 1 FROM messages m2 WHERE m2.bot_id = messages.bot_id AND m2.session_id = messages.session_id AND m2.turn = messages.turn AND m2.role = 'assistant' AND TRIM(m2.text) != ''))`, sess.ID).Scan(&total); err != nil {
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
					  AND NOT (messages.role = 'agent_reply' AND messages.session_id != '' AND messages.turn > 0 AND EXISTS (SELECT 1 FROM messages m2 WHERE m2.bot_id = messages.bot_id AND m2.session_id = messages.session_id AND m2.turn = messages.turn AND m2.role = 'assistant' AND TRIM(m2.text) != ''))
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
				  AND NOT (messages.role = 'agent_reply' AND messages.session_id != '' AND messages.turn > 0 AND EXISTS (SELECT 1 FROM messages m2 WHERE m2.bot_id = messages.bot_id AND m2.session_id = messages.session_id AND m2.turn = messages.turn AND m2.role = 'assistant' AND TRIM(m2.text) != ''))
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
			  AND NOT (messages.role = 'agent_reply' AND messages.session_id != '' AND messages.turn > 0 AND EXISTS (SELECT 1 FROM messages m2 WHERE m2.bot_id = messages.bot_id AND m2.session_id = messages.session_id AND m2.turn = messages.turn AND m2.role = 'assistant' AND TRIM(m2.text) != ''))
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
			if !matched && len(m.Tools) > 0 {
				if strings.ContainsRune(q, ' ') {
					matched = containsCaseInsensitive(strings.Join(m.Tools, " "), q)
				} else {
					for _, tool := range m.Tools {
						if containsCaseInsensitive(tool, q) {
							matched = true
							break
						}
					}
				}
			}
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
