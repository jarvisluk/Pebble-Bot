package state

import (
	"database/sql"
	"strings"
)

const defaultHistorySearchLimit, maxHistorySearchLimit, defaultHistorySearchMaxChars = 10, 100, 320

type HistorySearchOptions struct {
	Query, BotID             string
	AllowedBotIDs            []string
	ExcludedBotIDs           []string
	SessionID, Before, After string
	Limit, MaxChars          int
	SkipRecallTrack          bool `json:"-"`
}
type HistoryHit struct {
	MessageID string   `json:"messageId"`
	SessionID string   `json:"sessionId"`
	BotID     string   `json:"botId,omitempty"`
	Turn      int      `json:"turn"`
	Role      string   `json:"role"`
	From      string   `json:"from,omitempty"`
	To        string   `json:"to,omitempty"`
	Excerpt   string   `json:"excerpt"`
	CreatedAt  string   `json:"createdAt"`
	Tools      []string `json:"tools,omitempty"`
	BlockID    string   `json:"blockId,omitempty"`
	BlockTopic string   `json:"blockTopic,omitempty"`
}
type HistorySearchResult struct {
	Query      string       `json:"query"`
	Total      int          `json:"total"`
	Returned   int          `json:"returned"`
	HasMore    bool         `json:"hasMore"`
	NextBefore string       `json:"nextBefore,omitempty"`
	Hits       []HistoryHit `json:"hits"`
}

func (s *Store) SearchHistory(opts HistorySearchOptions) (*HistorySearchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return &HistorySearchResult{Query: "", Hits: []HistoryHit{}}, nil
	}
	limit := opts.Limit
	zzIf(limit <= 0, func() { limit = defaultHistorySearchLimit })
	limit = min(limit, maxHistorySearchLimit)
	maxChars := opts.MaxChars
	zzIf(maxChars <= 0, func() { maxChars = defaultHistorySearchMaxChars })
	botFilter := strings.TrimSpace(opts.BotID)
	resolvedSessionID := strings.TrimSpace(opts.SessionID)
	if resolvedSessionID != "" {
		if rec, ok := s.GetSessionByID(resolvedSessionID); ok && rec.ID != "" {
			resolvedSessionID = rec.ID
		}
	}
	after, before := NormalizeTimestampUTC(opts.After), NormalizeTimestampUTC(opts.Before)
	if idx, idxErr := s.getOrLoadHistoryIndex(); idxErr == nil && idx != nil {
		return s.searchHistoryInMemory(idx, query, botFilter, resolvedSessionID, after, before, opts.AllowedBotIDs, opts.ExcludedBotIDs, limit, maxChars), nil
	}
	baseWhere := []string{"m.role NOT IN ('internal', 'context_rotation')"}
	var baseArgs []any
	zzIf(botFilter != "" && botFilter != "*", func() { baseWhere, baseArgs = append(baseWhere, "m.bot_id = ?"), append(baseArgs, botFilter) })
	if len(opts.AllowedBotIDs) > 0 {
		placeholders := make([]string, len(opts.AllowedBotIDs))
		for i, id := range opts.AllowedBotIDs {
			placeholders[i], baseArgs = "?", append(baseArgs, id)
		}
		baseWhere = append(baseWhere, "m.bot_id IN ("+strings.Join(placeholders, ",")+")")
	}
	if len(opts.ExcludedBotIDs) > 0 {
		placeholders := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			placeholders[i], baseArgs = "?", append(baseArgs, id)
		}
		baseWhere = append(baseWhere, "m.bot_id NOT IN ("+strings.Join(placeholders, ",")+")")
	}
	if resolvedSessionID != "" {
		baseWhere, baseArgs = append(baseWhere, "m.session_id = ?"), append(baseArgs, resolvedSessionID)
	}
	zzIf(after != "", func() { baseWhere, baseArgs = append(baseWhere, "m.created_at >= ?"), append(baseArgs, after) })
	zzIf(before != "", func() { baseWhere, baseArgs = append(baseWhere, "m.created_at < ?"), append(baseArgs, before) })
	runQuery := func(textCond string, textArgs []any) (int, *sql.Rows, error) {
		where := append(append([]string(nil), baseWhere...), textCond)
		whereSQL, countArgs := strings.Join(where, " AND "), append(append([]any(nil), baseArgs...), textArgs...)
		var total int
		if err := s.reader().QueryRow(`SELECT COUNT(*) FROM messages m WHERE `+whereSQL, countArgs...).Scan(&total); err != nil {
			return 0, nil, err
		}
		selectArgs := append(append([]any(nil), baseArgs...), textArgs...)
		selectArgs = append(selectArgs, limit+1)
		rows, err := s.reader().Query(
			`
			SELECT m.msg_uid, m.session_id, m.bot_id, m.turn, m.role, m.sender, m.recipient,
			       m.text, m.tools_json, m.created_at
			FROM messages m
			WHERE `+whereSQL+`
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		`,
			selectArgs...,
		)
		if err != nil {
			return 0, nil, err
		}
		return total, rows, nil
	}
	textCond, textArgs := s.messageTextCondition(query)
	total, rows, err := runQuery(textCond, textArgs)
	if err != nil && canUseTrigramFTS(query) {
		like := "%" + escapeLike(strings.ToLower(query)) + "%"
		total, rows, err = runQuery(`LOWER(m.text) LIKE ? ESCAPE '\'`, []any{like})
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits, hasMore := []HistoryHit{}, false
	for rows.Next() {
		var hit HistoryHit
		var text, toolsJSON string
		if err := rows.Scan(&hit.MessageID, &hit.SessionID, &hit.BotID, &hit.Turn, &hit.Role, &hit.From, &hit.To, &text, &toolsJSON, &hit.CreatedAt); err != nil {
			return nil, err
		}
		if len(hits) == limit {
			hasMore = true
			break
		}
		hit.Excerpt = buildSnippetExcerpt(text, query, maxChars)
		hit.Tools = decodeToolsJSON(toolsJSON)
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	nextBefore := ""
	if hasMore && len(hits) > 0 {
		nextBefore = hits[len(hits)-1].CreatedAt
	}
	return &HistorySearchResult{Query: query, Total: total, Returned: len(hits), HasMore: hasMore, NextBefore: nextBefore, Hits: hits}, nil
}
