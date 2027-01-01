package memory

import (
	"cmp"
	"context"
	"database/sql"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

func (s *Store) rankAndRerank(ctx context.Context, cands map[string]*searchCandidate, vecActive bool, limit int) []*searchCandidate {
	if len(cands) == 0 {
		return nil
	}
	s.vecCacheMu.RLock()
	snap := s.searchCache
	s.vecCacheMu.RUnlock()
	if snap != nil {
		snap.fillAccessCounts(cands)
	} else {
		statsMap := s.loadAccessCounts(ctx, cands)
		for _, c := range cands {
			c.accessCount = statsMap[c.docID]
		}
	}
	lexList := make([]*searchCandidate, 0, len(cands))
	var vecList []*searchCandidate
	if vecActive {
		vecList = make([]*searchCandidate, 0, len(cands))
	}
	for _, c := range cands {
		c.rrfScore = 0
		if c.lexScore > 0 {
			lexList = append(lexList, c)
		}
		if vecActive && c.vecScore > 0 {
			vecList = append(vecList, c)
		}
	}
	slices.SortFunc(lexList, func(a, b *searchCandidate) int {
		if a.lexScore != b.lexScore {
			if a.lexScore > b.lexScore {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.updatedAt, a.updatedAt)
	})
	const rrfK = 60.0
	for i, c := range lexList {
		c.rrfScore += 1.0 / (rrfK + float64(i+1))
	}
	if vecActive && len(vecList) > 0 {
		slices.SortFunc(vecList, func(a, b *searchCandidate) int {
			if a.vecScore != b.vecScore {
				if a.vecScore > b.vecScore {
					return -1
				}
				return 1
			}
			return cmp.Compare(b.updatedAt, a.updatedAt)
		})
		for i, c := range vecList {
			c.rrfScore += 1.0 / (rrfK + float64(i+1))
		}
	}
	now, pool := s.now().UTC(), make([]*searchCandidate, 0, len(cands))
	for _, c := range cands {
		base := c.rrfScore
		if !vecActive && c.lexScore > 0 {
			base *= 1.0 + 0.25*math.Log1p(c.lexScore)
		}
		if vecActive && c.vecScore > 0 {
			base *= 1.0 + 0.15*c.vecScore
		}
		recency, pinBoost := recencyFactorCandidate(c, now), 1.0
		zzSet(c.pin, &pinBoost, 1.20)
		freqBoost := math.Min(1.40, 1.0+0.08*math.Log1p(float64(c.accessCount)))
		c.finalScore = base * recency * pinBoost * freqBoost
		pool = append(pool, c)
	}
	slices.SortFunc(pool, func(a, b *searchCandidate) int {
		if a.finalScore != b.finalScore {
			if a.finalScore > b.finalScore {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.updatedAt, a.updatedAt)
	})
	if len(pool) <= 1 {
		return pool
	}
	s.hydrateTextForLexicalMMR(ctx, pool)
	const lambda = 0.75
	maxScore := pool[0].finalScore
	zzSet(maxScore <= 0, &maxScore, 1)
	selected, used := make([]*searchCandidate, 0, min(limit, len(pool))), make([]bool, len(pool))
	maxSims := make([]float64, len(pool))
	compared := make([]int, len(pool))
	selected, used[0] = append(selected, pool[0]), true
	for len(selected) < limit && len(selected) < len(pool) {
		bestIdx, bestVal := -1, -math.MaxFloat64
		for i, cand := range pool {
			if used[i] {
				continue
			}
			rel := cand.finalScore / maxScore
			baseUpper := lambda * rel
			// pool is sorted descending by finalScore; since maxSims[i] >= 0,
			// no later candidate can beat bestVal once lambda*rel <= bestVal.
			if baseUpper <= bestVal {
				break
			}
			ms := maxSims[i]
			if baseUpper-(1.0-lambda)*ms <= bestVal {
				continue
			}
			k := compared[i]
			for k < len(selected) {
				if sim := candidateSimilarity(cand, selected[k]); sim > ms {
					ms = sim
				}
				k++
				if baseUpper-(1.0-lambda)*ms <= bestVal {
					break
				}
			}
			maxSims[i] = ms
			compared[i] = k
			if k < len(selected) {
				continue
			}
			if val := baseUpper - (1.0-lambda)*ms; val > bestVal {
				bestVal, bestIdx = val, i
			}
		}
		if bestIdx < 0 {
			break
		}
		used[bestIdx], selected = true, append(selected, pool[bestIdx])
	}
	return selected
}
func (s *Store) loadAccessCounts(ctx context.Context, cands map[string]*searchCandidate) map[string]int {
	if len(cands) == 0 {
		return make(map[string]int)
	}
	s.vecCacheMu.RLock()
	snap := s.searchCache
	s.vecCacheMu.RUnlock()
	if snap != nil {
		return snap.getAccessCounts(cands)
	}
	out := make(map[string]int, len(cands))
	if s.readerDB() == nil {
		return out
	}
	placeholders, args := make([]string, 0, len(cands)), make([]any, 0, len(cands))
	for id := range cands {
		placeholders, args = append(placeholders, "?"), append(args, id)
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
	if s.readerDB() == nil || limit <= 0 || opts.Scope == ScopeGlobal || opts.Scope == ScopeProject {
		return nil
	}
	where := []string{"m.text != ''", "m.role NOT IN ('internal', 'context_rotation')"}
	var args []any
	if opts.BotID != "" && opts.BotID != "*" {
		where, args = append(where, "m.bot_id = ?"), append(args, opts.BotID)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i], args = "?", append(args, id)
		}
		where = append(where, "m.bot_id NOT IN ("+strings.Join(ph, ",")+")")
	}
	runQuery := func(textCond string, textArg any) (*sql.Rows, error) {
		w, a := append(append([]string(nil), where...), textCond), append(append([]any(nil), args...), textArg, limit)
		return s.readerDB().QueryContext(
			ctx,
			`
			SELECT m.msg_uid, m.session_id, m.bot_id, m.role, m.text, m.created_at
			FROM messages m
			WHERE `+strings.Join(w, " AND ")+`
			ORDER BY m.id DESC
			LIMIT ?
		`,
			a...,
		)
	}
	var rows *sql.Rows
	var err error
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
	byMsg := make(map[string]Item, limit*2)
	var order []string
	for rows.Next() {
		var msgUID, sessID, botID, role, text, createdAt string
		if rows.Scan(&msgUID, &sessID, &botID, &role, &text, &createdAt) != nil {
			continue
		}
		it := Item{ID: "session:" + sessID + ":" + msgUID, Scope: ScopeBot, BotID: botID, Kind: KindEpisode, Title: "Session " + sessID + " (" + role + ")", Text: text, Snippet: buildSnippet(text, query, 240), Status: StatusActive, SourceSession: sessID, Origin: OriginSession, Score: 0.25, CreatedAt: createdAt, UpdatedAt: createdAt}
		byMsg[msgUID], order = it, append(order, msgUID)
	}
	if vecHits, vErr := s.SearchHistoryVector(ctx, SessionVectorSearchOpts{Query: query, BotID: opts.BotID, ExcludedBotIDs: opts.ExcludedBotIDs, Limit: limit}); vErr == nil {
		for _, vh := range vecHits {
			if existing, ok := byMsg[vh.MessageID]; ok {
				existing.Score = math.Round((existing.Score+vh.Score)*10000) / 10000
				byMsg[vh.MessageID] = existing
				continue
			}
			byMsg[vh.MessageID], order = Item{ID: "session:" + vh.SessionID + ":" + vh.MessageID, Scope: ScopeBot, BotID: vh.BotID, Kind: KindEpisode, Title: "Session " + vh.SessionID, Text: vh.Excerpt, Snippet: vh.Excerpt, Status: StatusActive, SourceSession: vh.SessionID, Origin: OriginSession, Score: vh.Score, CreatedAt: vh.CreatedAt, UpdatedAt: vh.CreatedAt}, append(order, vh.MessageID)
		}
	}
	out := make([]Item, 0, len(order))
	for _, msgUID := range order {
		out = append(out, byMsg[msgUID])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
func (s *Store) FindSimilar(ctx context.Context, scope, botID, title, text string, limit int) ([]Item, error) {
	return s.findSimilarScoped(ctx, scope, botID, "", title, text, limit)
}
func (s *Store) findSimilarScoped(ctx context.Context, scope, botID, projectID, title, text string, limit int) ([]Item, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.ensureSynced(ctx); err != nil {
		return nil, err
	}
	zzSet(limit <= 0, &limit, 5)
	targetHashes := textNgramHashesPair(title, text)
	if len(targetHashes) == 0 {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	snap := s.searchCache
	s.vecCacheMu.RUnlock()
	if snap != nil {
		return snap.findSimilar(scope, botID, projectID, targetHashes, limit), nil
	}
	where, args := []string{"doc_type = ?", "status = ?", "scope = ?"}, []any{DocTypeItem, StatusActive, scope}
	if scope == ScopeBot {
		where, args = append(where, "bot_id = ?"), append(args, botID)
	} else if scope == ScopeProject {
		where, args = append(where, "project_id = ?"), append(args, projectID)
	}
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT doc_id, title, body
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY updated_at DESC
		LIMIT 200
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scoredID struct {
		docID string
		sim   float64
	}
	var hits []scoredID
	docHashes := make([]uint64, 0, 128)
	for rows.Next() {
		var docID, docTitle, docBody string
		if rows.Scan(&docID, &docTitle, &docBody) != nil {
			continue
		}
		docHashes = textNgramHashesPairInto(docHashes[:0], docTitle, docBody)
		if sim := jaccardHashes(targetHashes, docHashes); sim >= 0.45 {
			hits = append(hits, scoredID{docID: docID, sim: sim})
		}
	}
	if len(hits) == 0 {
		return nil, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].sim > hits[j].sim })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	ph := make([]string, len(hits))
	idArgs := make([]any, len(hits))
	for i, h := range hits {
		ph[i] = "?"
		idArgs[i] = h.docID
	}
	hRows, hErr := s.readerDB().QueryContext(
		ctx,
		`
		SELECT `+docSelectCols+`
		FROM memory_docs
		WHERE doc_id IN (`+strings.Join(ph, ",")+`)
	`,
		idArgs...,
	)
	if hErr != nil {
		return nil, hErr
	}
	defer hRows.Close()
	byID := make(map[string]Item, len(hits))
	for hRows.Next() {
		it, _, serr := itemFromDocRow(hRows)
		if serr != nil {
			continue
		}
		byID[it.ID] = it
	}
	out := make([]Item, 0, len(hits))
	for _, h := range hits {
		it, ok := byID[h.docID]
		if !ok {
			continue
		}
		it.Score = math.Round(h.sim*1000) / 1000
		it.Snippet = buildSnippet(it.Text, "", 200)
		out = append(out, it)
	}
	return out, nil
}
func (s *Store) queryCounts(ctx context.Context, opts SearchOpts) (Counts, error) {
	snap, err := s.getOrLoadMetaCache(ctx)
	if err != nil || snap == nil {
		return Counts{}, err
	}
	return countsFromMetaCache(snap, opts), nil
}
func stringSliceContainsTrimmed(items []string, target string) bool {
	if target == "" {
		return false
	}
	for _, item := range items {
		if strings.TrimSpace(item) == target {
			return true
		}
	}
	return false
}

func matchesStatusFilter(status, rawFilter string) bool {
	st := strings.ToLower(strings.TrimSpace(rawFilter))
	if st == "" {
		st = StatusActive
	}
	if st == "all" {
		return true
	}
	if !strings.Contains(st, ",") {
		return status == NormalizeStatus(st)
	}
	matchedAny := false
	for part := range strings.SplitSeq(st, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			matchedAny = true
			if status == NormalizeStatus(trimmed) {
				return true
			}
		}
	}
	return !matchedAny
}

func countsFromMetaCache(snap *metaCacheSnapshot, opts SearchOpts) Counts {
	var c Counts
	if snap == nil {
		return c
	}
	var excluded map[string]struct{}
	if len(opts.ExcludedBotIDs) > 4 {
		excluded = toStringSet(opts.ExcludedBotIDs, false)
	}
	var allowedProj map[string]struct{}
	if opts.ProjectACLRestricted && len(opts.AllowedProjects) > 4 {
		allowedProj = toStringSet(opts.AllowedProjects, true)
	}
	for _, b := range snap.buckets {
		if len(opts.ExcludedBotIDs) > 0 && b.scope == ScopeBot {
			if excluded != nil {
				if _, skip := excluded[b.botID]; skip {
					continue
				}
			} else if slices.Contains(opts.ExcludedBotIDs, b.botID) {
				continue
			}
		}
		if opts.ProjectACLRestricted && b.scope == ScopeProject {
			if allowedProj != nil {
				if _, ok := allowedProj[b.projectID]; !ok {
					continue
				}
			} else if !stringSliceContainsTrimmed(opts.AllowedProjects, b.projectID) {
				continue
			}
		}
		// Status-aware scope totals across all accessible scopes so UI scope
		// tabs keep accurate counts even while viewing a single scope.
		if b.docType == DocTypeItem && matchesStatusFilter(b.status, opts.Status) {
			includeInScopeTotals := true
			if b.scope == ScopeBot && opts.BotID != "" && opts.BotID != "*" && b.botID != opts.BotID {
				includeInScopeTotals = false
			}
			if b.scope == ScopeProject && opts.ProjectID != "" && opts.ProjectID != "*" && b.projectID != opts.ProjectID {
				includeInScopeTotals = false
			}
			if includeInScopeTotals {
				c.ScopeAll += b.count
				switch b.scope {
				case ScopeGlobal:
					c.ScopeGlobal += b.count
				case ScopeBot:
					c.ScopeBot += b.count
				}
			}
		}
		switch opts.Scope {
		case ScopeGlobal:
			if b.scope != ScopeGlobal {
				continue
			}
		case ScopeBot:
			if b.scope != ScopeBot {
				continue
			}
			if opts.BotID != "" && opts.BotID != "*" && b.botID != opts.BotID {
				continue
			}
		case ScopeProject:
			if b.scope != ScopeProject {
				continue
			}
			if opts.ProjectID != "" && opts.ProjectID != "*" && b.projectID != opts.ProjectID {
				continue
			}
		case ScopeAll:
			if b.scope == ScopeBot && opts.BotID != "" && opts.BotID != "*" && b.botID != opts.BotID {
				continue
			}
			if b.scope == ScopeProject && opts.ProjectID != "" && opts.ProjectID != "*" && b.projectID != opts.ProjectID {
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
			switch b.scope {
			case ScopeGlobal:
				c.Global += b.count
			case ScopeProject:
				c.Project += b.count
			default:
				c.Bot += b.count
			}
		}
	}
	return c
}
func buildDocFilterSQL(alias string, opts SearchOpts) ([]string, []any) {
	var where []string
	var args []any
	if opts.IncludeDaily {
		where, args = append(where, alias+".doc_type IN (?, ?)"), append(args, DocTypeItem, DocTypeDaily)
	} else {
		where, args = append(where, alias+".doc_type = ?"), append(args, DocTypeItem)
	}
	switch opts.Scope {
	case ScopeGlobal:
		where, args = append(where, alias+".scope = ?"), append(args, ScopeGlobal)
	case ScopeBot:
		if opts.BotID != "" && opts.BotID != "*" {
			where, args = append(where, alias+".scope = ? AND "+alias+".bot_id = ?"), append(args, ScopeBot, opts.BotID)
		} else {
			where, args = append(where, alias+".scope = ?"), append(args, ScopeBot)
		}
	case ScopeProject:
		if opts.ProjectID != "" && opts.ProjectID != "*" {
			where, args = append(where, alias+".scope = ? AND "+alias+".project_id = ?"), append(args, ScopeProject, opts.ProjectID)
		} else {
			where, args = append(where, alias+".scope = ?"), append(args, ScopeProject)
		}
	case ScopeAll:
		hasBotFilter, hasProjFilter := opts.BotID != "" && opts.BotID != "*", opts.ProjectID != "" && opts.ProjectID != "*"
		if hasBotFilter || hasProjFilter {
			branches := []string{alias + ".scope = ?"}
			if args = append(args, ScopeGlobal); hasBotFilter {
				branches, args = append(branches, "("+alias+".scope = ? AND "+alias+".bot_id = ?)"), append(args, ScopeBot, opts.BotID)
			} else {
				branches, args = append(branches, alias+".scope = ?"), append(args, ScopeBot)
			}
			if hasProjFilter {
				branches, args = append(branches, "("+alias+".scope = ? AND "+alias+".project_id = ?)"), append(args, ScopeProject, opts.ProjectID)
			} else {
				branches, args = append(branches, alias+".scope = ?"), append(args, ScopeProject)
			}
			where = append(where, "("+strings.Join(branches, " OR ")+")")
		}
	}
	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i], args = "?", append(args, id)
		}
		where = append(where, "("+alias+".scope != 'bot' OR "+alias+".bot_id NOT IN ("+strings.Join(ph, ",")+"))")
	}
	if opts.ProjectACLRestricted {
		cleanAllowed := make([]string, 0, len(opts.AllowedProjects))
		for _, id := range opts.AllowedProjects {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				cleanAllowed = append(cleanAllowed, trimmed)
			}
		}
		if len(cleanAllowed) == 0 {
			where = append(where, alias+".scope != 'project'")
		} else {
			ph := make([]string, len(cleanAllowed))
			for i, id := range cleanAllowed {
				ph[i], args = "?", append(args, id)
			}
			where = append(where, "("+alias+".scope != 'project' OR "+alias+".project_id IN ("+strings.Join(ph, ",")+"))")
		}
	}
	if k := strings.TrimSpace(opts.Kind); k != "" {
		where = append(where, alias+".kind = ?")
		args = append(args, NormalizeKind(k))
	}
	st := strings.ToLower(strings.TrimSpace(opts.Status))
	if st = cmp.Or(st, StatusActive); st != "all" {
		if parts := strings.Split(st, ","); len(parts) == 1 {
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
			where, args = append(where, "EXISTS (SELECT 1 FROM json_each("+alias+".tags_json) je WHERE LOWER(LTRIM(TRIM(je.value), '#')) = ?)"), append(args, strings.ToLower(tag))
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
	s.vecCacheMu.RLock()
	snap := s.searchCache
	s.vecCacheMu.RUnlock()
	if snap != nil {
		allCached := true
		for _, c := range pool {
			if c.hasNgramHashes {
				continue
			}
			if c.cacheDocIdx >= 0 {
				c.ngramHashes = snap.getDocNgramHashes(c.cacheDocIdx)
				c.hasNgramHashes = true
			} else if dIdx, ok := snap.docIdxByID[c.docID]; ok {
				c.cacheDocIdx = dIdx
				c.ngramHashes = snap.getDocNgramHashes(dIdx)
				c.hasNgramHashes = true
			} else {
				allCached = false
			}
		}
		if allCached {
			return
		}
		snap.hydrateCandidates(pool)
		return
	}
	byID, ph, args := make(map[string]*searchCandidate, len(pool)), make([]string, 0, len(pool)), make([]any, 0, len(pool))
	for _, c := range pool {
		if c.item.Title != "" || c.item.Text != "" {
			continue
		}
		if _, dup := byID[c.docID]; dup {
			continue
		}
		byID[c.docID], ph, args = c, append(ph, "?"), append(args, c.docID)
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
				c.item.Title, c.item.Text = title, body
			}
		}
	}
}
func parseRecencyTime(updatedAt, createdAt string) (time.Time, bool) {
	raw := firstNonEmpty(updatedAt, createdAt)
	if raw == "" {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}
func recencyFactorCandidate(c *searchCandidate, now time.Time) float64 {
	if IsRecencyExempt(c.pin, c.kind) {
		return 1.0
	}
	if c.hasRecencyTime {
		ageDays := now.Sub(c.recencyTime).Hours() / 24.0
		if ageDays <= 0 {
			return 1.0
		}
		return 0.5 + 0.5*math.Exp(-ageDays/90.0)
	}
	return recencyFactorFields(c.pin, c.kind, c.updatedAt, c.createdAt, now)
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
	if !a.hasNgramHashes {
		a.ngramHashes = textNgramHashesPair(a.item.Title, a.item.Text)
		a.hasNgramHashes = true
	}
	if !b.hasNgramHashes {
		b.ngramHashes = textNgramHashesPair(b.item.Title, b.item.Text)
		b.hasNgramHashes = true
	}
	return jaccardHashes(a.ngramHashes, b.ngramHashes)
}
