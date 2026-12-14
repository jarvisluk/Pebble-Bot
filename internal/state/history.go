package state

import (
	"database/sql"
	"strings"
)

const (
	defaultHistorySearchLimit    = 10
	maxHistorySearchLimit        = 100
	defaultHistorySearchMaxChars = 320
)

type HistorySearchOptions struct {
	Query          string
	BotID          string
	ExcludedBotIDs []string
	SessionID      string
	Before         string
	After          string
	Limit          int
	MaxChars       int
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
	CreatedAt string   `json:"createdAt"`
	Tools     []string `json:"tools,omitempty"`
}

type HistorySearchResult struct {
	Query    string       `json:"query"`
	Total    int          `json:"total"`
	Returned int          `json:"returned"`
	HasMore  bool         `json:"hasMore"`
	Hits     []HistoryHit `json:"hits"`
}

func (s *Store) SearchHistory(opts HistorySearchOptions) (*HistorySearchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return &HistorySearchResult{
			Query: "",
			Hits:  []HistoryHit{},
		}, nil
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = defaultHistorySearchLimit
	}
	if limit > maxHistorySearchLimit {
		limit = maxHistorySearchLimit
	}
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = defaultHistorySearchMaxChars
	}

	baseWhere := []string{"m.role NOT IN ('internal', 'context_rotation')"}
	var baseArgs []any

	botFilter := strings.TrimSpace(opts.BotID)
	if botFilter != "" && botFilter != "*" {
		baseWhere = append(baseWhere, "m.bot_id = ?")
		baseArgs = append(baseArgs, botFilter)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		placeholders := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			placeholders[i] = "?"
			baseArgs = append(baseArgs, id)
		}
		baseWhere = append(baseWhere, "m.bot_id NOT IN ("+strings.Join(placeholders, ",")+")")
	}
	resolvedSessionID := strings.TrimSpace(opts.SessionID)
	if resolvedSessionID != "" {
		if rec, ok := s.GetSessionByID(resolvedSessionID); ok && rec.ID != "" {
			resolvedSessionID = rec.ID
		}
	}
	after := strings.TrimSpace(opts.After)
	before := strings.TrimSpace(opts.Before)

	if idx, idxErr := s.getOrLoadHistoryIndex(); idxErr == nil && idx != nil {
		return s.searchHistoryInMemory(idx, query, botFilter, resolvedSessionID, after, before, opts.ExcludedBotIDs, limit, maxChars), nil
	}

	if resolvedSessionID != "" {
		baseWhere = append(baseWhere, "m.session_id = ?")
		baseArgs = append(baseArgs, resolvedSessionID)
	}
	if after != "" {
		baseWhere = append(baseWhere, "m.created_at >= ?")
		baseArgs = append(baseArgs, after)
	}
	if before != "" {
		baseWhere = append(baseWhere, "m.created_at < ?")
		baseArgs = append(baseArgs, before)
	}

	runQuery := func(textCond string, textArgs []any) (int, *sql.Rows, error) {
		where := append(append([]string(nil), baseWhere...), textCond)
		whereSQL := strings.Join(where, " AND ")

		countArgs := append(append([]any(nil), baseArgs...), textArgs...)
		var total int
		if err := s.reader().QueryRow(`SELECT COUNT(*) FROM messages m WHERE `+whereSQL, countArgs...).Scan(&total); err != nil {
			return 0, nil, err
		}

		selectArgs := append(append([]any(nil), baseArgs...), textArgs...)
		selectArgs = append(selectArgs, limit+1)
		rows, err := s.reader().Query(`
			SELECT m.msg_uid, m.session_id, m.bot_id, m.turn, m.role, m.sender, m.recipient,
			       m.text, m.tools_json, m.created_at
			FROM messages m
			WHERE `+whereSQL+`
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		`, selectArgs...)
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

	hits := []HistoryHit{}
	hasMore := false
	for rows.Next() {
		var (
			hit       HistoryHit
			text      string
			toolsJSON string
		)
		if err := rows.Scan(
			&hit.MessageID,
			&hit.SessionID,
			&hit.BotID,
			&hit.Turn,
			&hit.Role,
			&hit.From,
			&hit.To,
			&text,
			&toolsJSON,
			&hit.CreatedAt,
		); err != nil {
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

	return &HistorySearchResult{
		Query:    query,
		Total:    total,
		Returned: len(hits),
		HasMore:  hasMore,
		Hits:     hits,
	}, nil
}
