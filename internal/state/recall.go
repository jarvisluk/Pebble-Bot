package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func (s *Store) ListSessions(opts SessionListOptions) ([]SessionSummary, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	where := []string{"1=1"}
	var args []any

	if !opts.IncludeActive {
		where = append(where, "s.status != 'active'")
	}

	botFilter := strings.TrimSpace(opts.BotID)
	if botFilter != "" && botFilter != "*" {
		where = append(where, "s.bot_id = ?")
		args = append(args, botFilter)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		placeholders := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			placeholders[i] = "?"
			args = append(args, id)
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
			         s.rowid DESC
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
		if out == nil {
			out = []SessionSummary{}
		}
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
		ORDER BY s.last_active_at DESC, s.rowid DESC
		LIMIT ?
	`
	rows, err := s.reader().Query(sqlStr, qArgs...)
	if err != nil && canUseTrigramFTS(query) {
		matchedMsgCond = `LOWER(m.text) LIKE ? ESCAPE '\'`
		qArgs = nil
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
			ORDER BY s.last_active_at DESC, s.rowid DESC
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
		if trimmed != "" {
			parts[i] = prefix + trimmed
		}
	}
	return strings.Join(parts, ", ")
}

func (s *Store) messageTextCondition(query string) (string, []any) {
	if canUseTrigramFTS(query) {
		ftsQ := buildFTSQuery(query)
		if ftsQ != "" {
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

	rows, err := s.reader().Query(`
		SELECT msg_uid, turn, role, text, created_at
		FROM (
			SELECT m.id, m.msg_uid, m.turn, m.role, m.text, `+messageNormCreatedAtSQL+` AS created_at
			FROM messages m
			WHERE m.session_id = ?
			  AND m.role NOT IN ('internal', 'context_rotation')
			  AND `+cond+`
		) norm
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		like := "%" + escapeLike(strings.ToLower(strings.TrimSpace(query))) + "%"
		rows, err = s.reader().Query(`
			SELECT msg_uid, turn, role, text, created_at
			FROM (
				SELECT m.id, m.msg_uid, m.turn, m.role, m.text, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages m
				WHERE m.session_id = ?
				  AND m.role NOT IN ('internal', 'context_rotation')
				  AND LOWER(m.text) LIKE ? ESCAPE '\'
			) norm
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`, sessionID, like, max)
		if err != nil {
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
		snips = append(snips, SearchSnippet{
			MessageID: id,
			Turn:      turn,
			Role:      role,
			Excerpt:   buildSnippetExcerpt(text, query, 160),
			CreatedAt: createdAt,
		})
	}
	for i, j := 0, len(snips)-1; i < j; i, j = i+1, j-1 {
		snips[i], snips[j] = snips[j], snips[i]
	}
	return snips, rows.Err()
}

func (s *Store) RecallSession(opts RecallOptions) (*RecallResult, error) {
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = defaultRecallMaxChars
	}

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
		if m.SessionID != "" {
			sess, found = s.GetSessionByID(m.SessionID)
		}
		if !found {
			sess = SessionRecord{ID: m.SessionID, BotID: m.BotID, Status: "unknown"}
		}
		botIDFilter := strings.TrimSpace(opts.BotID)
		if botIDFilter != "" && botIDFilter != "*" && sess.BotID != "" && botIDFilter != sess.BotID {
			return nil, fmt.Errorf("%w: message %q does not belong to bot %q", ErrSessionNotFound, msgID, opts.BotID)
		}
		return &RecallResult{
			Session:    toSummary(sess),
			TotalCount: 1,
			Returned:   1,
			Offset:     0,
			HasMore:    false,
			Messages:   []ChatMessage{m},
		}, nil
	}

	var sess SessionRecord
	var found bool
	sid := strings.TrimSpace(opts.SessionID)
	botID := strings.TrimSpace(opts.BotID)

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
			if botID == "" || botID == "*" || r.BotID == botID {
				sess, found = r, true
			}
		}
		if !found {
			q := `SELECT ` + sessionSelectCols + ` FROM sessions WHERE runtime_session_id = ?`
			args := []any{sid}
			if botID != "" && botID != "*" {
				q += ` AND bot_id = ?`
				args = append(args, botID)
			}
			q += ` ORDER BY rowid DESC LIMIT 1`
			if r, err := scanSessionRow(s.reader().QueryRow(q, args...)); err == nil {
				sess, found = r, true
			}
		}
	}
	if !found {
		return nil, ErrSessionNotFound
	}

	q := strings.TrimSpace(opts.Query)
	var (
		total       int
		sliced      []ChatMessage
		startOffset int
		hasMore     bool
	)

	if q == "" {
		if err := s.reader().QueryRow(`SELECT COUNT(*) FROM messages WHERE session_id = ?`, sess.ID).Scan(&total); err != nil {
			return nil, err
		}
		var (
			rows *sql.Rows
			err  error
		)
		if opts.Offset > 0 || opts.Limit > 0 {
			off := max(0, opts.Offset)
			lim := opts.Limit
			if lim <= 0 {
				lim = 20
			}
			if lim > 100 {
				lim = 100
			}
			if off < total {
				rows, err = s.reader().Query(`
					SELECT `+messageSelectCols+`
					FROM (
						SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
						FROM messages
						WHERE session_id = ?
					) norm
					ORDER BY created_at ASC, id ASC
					LIMIT ? OFFSET ?
				`, sess.ID, lim, off)
				if err != nil {
					return nil, err
				}
				startOffset = off
				hasMore = off+lim < total
			} else {
				startOffset = total
				sliced = []ChatMessage{}
			}
		} else {
			tail := opts.Tail
			if tail <= 0 {
				tail = 20
			}
			if tail > 100 {
				tail = 100
			}
			if total > tail {
				startOffset = total - tail
				hasMore = true
			}
			rows, err = s.reader().Query(`
				SELECT `+messageSelectCols+`
				FROM (
					SELECT `+messageSelectCols+`, id AS _row_id
					FROM (
						SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
						FROM messages
						WHERE session_id = ?
					) norm
					ORDER BY created_at DESC, id DESC
					LIMIT ?
				) sub
				ORDER BY created_at ASC, _row_id ASC
			`, sess.ID, tail)
			if err != nil {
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
		}
	} else {
		rows, err := s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM (
				SELECT id, `+messageSelectColsNoTS+`, `+messageNormCreatedAtSQL+` AS created_at
				FROM messages
				WHERE session_id = ?
			) norm
			ORDER BY created_at ASC, id ASC
		`, sess.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		var (
			pool        []ChatMessage
			prev        ChatMessage
			hasPrev     bool
			prevAdded   bool
			includeNext bool
		)
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return nil, err
			}
			matched := containsCaseInsensitive(m.Text, q)
			if !matched && len(m.Tools) > 0 {
				matched = containsCaseInsensitive(strings.Join(m.Tools, " "), q)
			}
			if matched {
				if hasPrev && !prevAdded {
					pool = append(pool, prev)
				}
				pool = append(pool, m)
				prevAdded = true
				includeNext = true
			} else if includeNext {
				pool = append(pool, m)
				prevAdded = true
				includeNext = false
			} else {
				prevAdded = false
			}
			prev = m
			hasPrev = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		total = len(pool)
		if opts.Offset > 0 || opts.Limit > 0 {
			off := max(0, opts.Offset)
			lim := opts.Limit
			if lim <= 0 {
				lim = 20
			}
			if lim > 100 {
				lim = 100
			}
			if off < total {
				end := min(total, off+lim)
				sliced = append(sliced, pool[off:end]...)
				startOffset = off
				hasMore = end < total
			} else {
				startOffset = total
				sliced = []ChatMessage{}
			}
		} else {
			tail := opts.Tail
			if tail <= 0 {
				tail = 20
			}
			if tail > 100 {
				tail = 100
			}
			if total > tail {
				startOffset = total - tail
				hasMore = true
			}
			sliced = append(sliced, pool[startOffset:]...)
		}
	}

	for i := range sliced {
		truncateMessageText(&sliced[i], maxChars)
	}
	if sliced == nil {
		sliced = []ChatMessage{}
	}

	return &RecallResult{
		Session:    toSummary(sess),
		TotalCount: total,
		Returned:   len(sliced),
		Offset:     startOffset,
		HasMore:    hasMore,
		Messages:   sliced,
	}, nil
}
