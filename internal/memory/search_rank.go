package memory

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"
)

func (s *Store) rankAndRerank(ctx context.Context, cands map[string]*searchCandidate, vecActive bool, limit int) []*searchCandidate {
	if len(cands) == 0 {
		return nil
	}

	statsMap := s.loadAccessCounts(ctx, cands)

	var lexList, vecList []*searchCandidate
	for _, c := range cands {
		c.accessCount = statsMap[c.docID]
		if c.lexScore > 0 {
			lexList = append(lexList, c)
		}
		if c.vecScore > 0 {
			vecList = append(vecList, c)
		}
	}
	sort.Slice(lexList, func(i, j int) bool {
		if lexList[i].lexScore != lexList[j].lexScore {
			return lexList[i].lexScore > lexList[j].lexScore
		}
		return lexList[i].updatedAt > lexList[j].updatedAt
	})
	sort.Slice(vecList, func(i, j int) bool {
		if vecList[i].vecScore != vecList[j].vecScore {
			return vecList[i].vecScore > vecList[j].vecScore
		}
		return vecList[i].updatedAt > vecList[j].updatedAt
	})

	const rrfK = 60.0
	rrf := make(map[string]float64, len(cands))
	for i, c := range lexList {
		rrf[c.docID] += 1.0 / (rrfK + float64(i+1))
	}
	if vecActive {
		for i, c := range vecList {
			rrf[c.docID] += 1.0 / (rrfK + float64(i+1))
		}
	}

	now := s.now().UTC()
	pool := make([]*searchCandidate, 0, len(cands))
	for _, c := range cands {
		base := rrf[c.docID]
		if !vecActive && c.lexScore > 0 {
			base *= 1.0 + 0.25*math.Log1p(c.lexScore)
		}
		if vecActive && c.vecScore > 0 {
			base *= 1.0 + 0.15*c.vecScore
		}
		recency := recencyFactorFields(c.pin, c.kind, c.updatedAt, c.createdAt, now)
		pinBoost := 1.0
		if c.pin {
			pinBoost = 1.20
		}
		freqBoost := math.Min(1.40, 1.0+0.08*math.Log1p(float64(c.accessCount)))
		c.finalScore = base * recency * pinBoost * freqBoost
		pool = append(pool, c)
	}

	sort.Slice(pool, func(i, j int) bool {
		if pool[i].finalScore != pool[j].finalScore {
			return pool[i].finalScore > pool[j].finalScore
		}
		return pool[i].updatedAt > pool[j].updatedAt
	})

	if len(pool) <= 1 {
		return pool
	}
	s.hydrateTextForLexicalMMR(ctx, pool)

	const lambda = 0.75
	maxScore := pool[0].finalScore
	if maxScore <= 0 {
		maxScore = 1
	}

	selected := make([]*searchCandidate, 0, min(limit, len(pool)))
	used := make([]bool, len(pool))
	selected = append(selected, pool[0])
	used[0] = true

	for len(selected) < limit && len(selected) < len(pool) {
		bestIdx := -1
		bestVal := -math.MaxFloat64
		for i, cand := range pool {
			if used[i] {
				continue
			}
			rel := cand.finalScore / maxScore
			maxSim := 0.0
			for _, sel := range selected {
				if sim := candidateSimilarity(cand, sel); sim > maxSim {
					maxSim = sim
				}
			}
			val := lambda*rel - (1.0-lambda)*maxSim
			if val > bestVal {
				bestVal = val
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}
		used[bestIdx] = true
		selected = append(selected, pool[bestIdx])
	}
	return selected
}

func (s *Store) loadAccessCounts(ctx context.Context, cands map[string]*searchCandidate) map[string]int {
	out := make(map[string]int, len(cands))
	if s.readerDB() == nil || len(cands) == 0 {
		return out
	}
	placeholders := make([]string, 0, len(cands))
	args := make([]any, 0, len(cands))
	for id := range cands {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	rows, err := s.readerDB().QueryContext(ctx, `SELECT doc_id, access_count FROM memory_stats WHERE doc_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var cnt int
		if rows.Scan(&id, &cnt) == nil {
			out[id] = cnt
		}
	}
	return out
}

func (s *Store) searchSessions(ctx context.Context, opts SearchOpts, query string, limit int) []Item {
	if s.readerDB() == nil || limit <= 0 || opts.Scope == ScopeGlobal {
		return nil
	}
	where := []string{"m.text != ''", "m.role NOT IN ('internal', 'context_rotation')"}
	var args []any

	if opts.BotID != "" && opts.BotID != "*" {
		where = append(where, "m.bot_id = ?")
		args = append(args, opts.BotID)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = append(where, "m.bot_id NOT IN ("+strings.Join(ph, ",")+")")
	}

	runQuery := func(textCond string, textArg any) (*sql.Rows, error) {
		w := append(append([]string(nil), where...), textCond)
		a := append(append([]any(nil), args...), textArg, limit)
		return s.readerDB().QueryContext(ctx, `
			SELECT m.msg_uid, m.session_id, m.bot_id, m.role, m.text, m.created_at
			FROM messages m
			WHERE `+strings.Join(w, " AND ")+`
			ORDER BY m.id DESC
			LIMIT ?
		`, a...)
	}

	var (
		rows *sql.Rows
		err  error
	)
	usedFTS := false
	if triQ := buildTrigramMatchQuery(query); triQ != "" && !hasShortToken(query) {
		usedFTS = true
		rows, err = runQuery(`m.id IN (SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?)`, triQ)
	}
	if !usedFTS || err != nil {
		like := "%" + escapeLike(strings.ToLower(query)) + "%"
		rows, err = runQuery(`LOWER(m.text) LIKE ? ESCAPE '\'`, like)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []Item
	for rows.Next() {
		var msgUID, sessID, botID, role, text, createdAt string
		if rows.Scan(&msgUID, &sessID, &botID, &role, &text, &createdAt) != nil {
			continue
		}
		out = append(out, Item{
			ID:            "session:" + sessID + ":" + msgUID,
			Scope:         ScopeBot,
			BotID:         botID,
			Kind:          KindEpisode,
			Title:         "Session " + sessID + " (" + role + ")",
			Text:          text,
			Snippet:       buildSnippet(text, query, 240),
			Status:        StatusActive,
			SourceSession: sessID,
			Origin:        OriginSession,
			Score:         0.01,
			CreatedAt:     createdAt,
			UpdatedAt:     createdAt,
		})
	}
	return out
}

func (s *Store) FindSimilar(ctx context.Context, scope, botID, title, text string, limit int) ([]Item, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.ensureSynced(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}
	targetGrams := textNgrams(title + " " + text)
	if len(targetGrams) == 0 {
		return nil, nil
	}

	where := []string{"doc_type = ?", "status = ?", "scope = ?"}
	args := []any{DocTypeItem, StatusActive, scope}
	if scope == ScopeBot {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT `+docSelectCols+`
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY updated_at DESC
		LIMIT 200
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type scored struct {
		item Item
		sim  float64
	}
	var hits []scored
	for rows.Next() {
		it, _, err := itemFromDocRow(rows)
		if err != nil {
			continue
		}
		if sim := jaccardSets(targetGrams, textNgrams(it.Title+" "+it.Text)); sim >= 0.45 {
			it.Score = math.Round(sim*1000) / 1000
			it.Snippet = buildSnippet(it.Text, "", 200)
			hits = append(hits, scored{item: it, sim: sim})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].sim > hits[j].sim })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Item, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out, nil
}

func (s *Store) queryCounts(ctx context.Context, scope, botID string, excludedBotIDs []string) (Counts, error) {
	var c Counts
	snap, err := s.getOrLoadMetaCache(ctx)
	if err != nil || snap == nil {
		return c, err
	}
	var excluded map[string]struct{}
	if len(excludedBotIDs) > 0 {
		excluded = make(map[string]struct{}, len(excludedBotIDs))
		for _, id := range excludedBotIDs {
			excluded[id] = struct{}{}
		}
	}
	for _, b := range snap.buckets {
		if scope == ScopeGlobal {
			if b.scope != ScopeGlobal {
				continue
			}
		} else if scope == ScopeBot && botID != "" && botID != "*" {
			if b.scope != ScopeBot || b.botID != botID {
				continue
			}
		}
		if len(excluded) > 0 && b.scope != ScopeGlobal {
			if _, skip := excluded[b.botID]; skip {
				continue
			}
		}
		switch b.docType {
		case DocTypeDaily:
			c.Daily += b.count
		case DocTypeDream:
			c.Dream += b.count
		case DocTypeItem:
			c.Total += b.count
			switch b.status {
			case StatusActive:
				c.Active += b.count
			case StatusCandidate:
				c.Candidate += b.count
			case StatusSuperseded:
				c.Superseded += b.count
			case StatusArchived:
				c.Archived += b.count
			}
			if b.scope == ScopeGlobal {
				c.Global += b.count
			} else {
				c.Bot += b.count
			}
		}
	}
	return c, nil
}

func buildDocFilterSQL(alias string, opts SearchOpts) ([]string, []any) {
	var where []string
	var args []any

	if opts.IncludeDaily {
		where = append(where, alias+".doc_type IN (?, ?)")
		args = append(args, DocTypeItem, DocTypeDaily)
	} else {
		where = append(where, alias+".doc_type = ?")
		args = append(args, DocTypeItem)
	}

	switch opts.Scope {
	case ScopeGlobal:
		where = append(where, alias+".scope = ?")
		args = append(args, ScopeGlobal)
	case ScopeBot:
		if opts.BotID != "" && opts.BotID != "*" {
			where = append(where, alias+".scope = ? AND "+alias+".bot_id = ?")
			args = append(args, ScopeBot, opts.BotID)
		} else {
			where = append(where, alias+".scope = ?")
			args = append(args, ScopeBot)
		}
	case ScopeAll:
		if opts.BotID != "" && opts.BotID != "*" {
			where = append(where, "("+alias+".scope = ? OR ("+alias+".scope = ? AND "+alias+".bot_id = ?))")
			args = append(args, ScopeGlobal, ScopeBot, opts.BotID)
		}
	}

	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = append(where, "("+alias+".scope = 'global' OR "+alias+".bot_id NOT IN ("+strings.Join(ph, ",")+"))")
	}
	if k := strings.TrimSpace(opts.Kind); k != "" {
		where = append(where, alias+".kind = ?")
		args = append(args, NormalizeKind(k))
	}

	st := strings.ToLower(strings.TrimSpace(opts.Status))
	if st == "" {
		st = StatusActive
	}
	if st != "all" {
		parts := strings.Split(st, ",")
		if len(parts) == 1 {
			where = append(where, alias+".status = ?")
			args = append(args, NormalizeStatus(parts[0]))
		} else {
			var ph []string
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					ph = append(ph, "?")
					args = append(args, NormalizeStatus(trimmed))
				}
			}
			if len(ph) > 0 {
				where = append(where, alias+".status IN ("+strings.Join(ph, ",")+")")
			}
		}
	}
	if reqTags := NormalizeTags(opts.Tags); len(reqTags) > 0 {
		for _, tag := range reqTags {
			where = append(where, "EXISTS (SELECT 1 FROM json_each("+alias+".tags_json) je WHERE LOWER(LTRIM(TRIM(je.value), '#')) = ?)")
			args = append(args, strings.ToLower(tag))
		}
	}
	return where, args
}

func (s *Store) hydrateTextForLexicalMMR(ctx context.Context, pool []*searchCandidate) {
	rdb := s.readerDB()
	if rdb == nil || len(pool) <= 1 {
		return
	}
	vecDim := len(pool[0].vec)
	needLexical := vecDim == 0
	if !needLexical {
		for _, c := range pool[1:] {
			if len(c.vec) != vecDim {
				needLexical = true
				break
			}
		}
	}
	if !needLexical {
		return
	}
	byID := make(map[string]*searchCandidate, len(pool))
	ph := make([]string, 0, len(pool))
	args := make([]any, 0, len(pool))
	for _, c := range pool {
		if c.item.Title != "" || c.item.Text != "" {
			continue
		}
		if _, dup := byID[c.docID]; dup {
			continue
		}
		byID[c.docID] = c
		ph = append(ph, "?")
		args = append(args, c.docID)
	}
	if len(args) == 0 {
		return
	}
	rows, err := rdb.QueryContext(ctx, `SELECT doc_id, title, body FROM memory_docs WHERE doc_id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, body string
		if rows.Scan(&id, &title, &body) == nil {
			if c, ok := byID[id]; ok {
				c.item.Title = title
				c.item.Text = body
			}
		}
	}
}

func recencyFactor(it Item, now time.Time) float64 {
	return recencyFactorFields(it.Pin, it.Kind, it.UpdatedAt, it.CreatedAt, now)
}

func recencyFactorFields(pin bool, kind, updatedAt, createdAt string, now time.Time) float64 {
	if IsRecencyExempt(pin, kind) {
		return 1.0
	}
	ts, err := time.Parse(time.RFC3339, firstNonEmpty(updatedAt, createdAt))
	if err != nil {
		return 0.85
	}
	ageDays := now.Sub(ts).Hours() / 24.0
	if ageDays <= 0 {
		return 1.0
	}
	return 0.5 + 0.5*math.Exp(-ageDays/90.0)
}

func candidateSimilarity(a, b *searchCandidate) float64 {
	if len(a.vec) > 0 && len(a.vec) == len(b.vec) {
		if a.vecNorm > 0 && b.vecNorm > 0 {
			return math.Max(0, cosineSimilarityWithNorms(a.vec, a.vecNorm, b.vec, b.vecNorm))
		}
		return math.Max(0, CosineSimilarity(a.vec, b.vec))
	}
	if a.ngrams == nil {
		a.ngrams = textNgrams(a.item.Title + " " + a.item.Text)
	}
	if b.ngrams == nil {
		b.ngrams = textNgrams(b.item.Title + " " + b.item.Text)
	}
	return jaccardSets(a.ngrams, b.ngrams)
}
