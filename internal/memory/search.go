package memory

import (
	"context"
	"math"
	"sort"
	"strings"
)

type searchCandidate struct {
	docID       string
	item        Item
	hydrated    bool
	docType     string
	kind        string
	pin         bool
	createdAt   string
	updatedAt   string
	lexScore    float64
	vecScore    float64
	bestChunkID string
	bestChunk   string
	vec         []float32
	vecNorm     float64
	ngrams      map[string]struct{}
	accessCount int
	finalScore  float64
}

func (s *Store) Search(ctx context.Context, opts SearchOpts) (*ListResponse, error) {
	if s == nil || s.db == nil {
		return &ListResponse{
			Backend:   BackendPebble,
			Installed: true,
			Available: false,
			Error:     "memory database not initialized",
			Items:     []Item{},
		}, nil
	}
	if err := s.ensureSynced(ctx); err != nil {
		return nil, err
	}

	normScope, err := NormalizeScopeWithProject(opts.Scope, opts.BotID, opts.ProjectID)
	if err != nil {
		return nil, err
	}
	opts.Scope = normScope
	opts.BotID = strings.TrimSpace(opts.BotID)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	if opts.Limit <= 0 {
		opts.Limit = 30
	}
	if opts.Limit > 100 {
		opts.Limit = 100
	}

	counts, err := s.queryCounts(ctx, opts)
	if err != nil {
		return nil, err
	}
	semantic := s.semanticStatus(ctx)

	query := strings.TrimSpace(opts.Query)
	if query == "" {
		items, err := s.browseDocs(ctx, opts)
		if err != nil {
			return nil, err
		}
		return &ListResponse{
			Backend:   BackendPebble,
			Installed: true,
			Available: true,
			Semantic:  semantic,
			Counts:    counts,
			Items:     items,
		}, nil
	}

	candidates, vecActive, vecErr := s.retrieveCandidates(ctx, opts, query)
	if vecErr != "" && semantic != nil {
		semantic.Error = vecErr
	}

	ranked := s.rankAndRerank(ctx, candidates, vecActive, opts.Limit)
	s.hydrateRankedCandidates(ctx, ranked)

	hitIDs := make([]string, 0, len(ranked))
	items := make([]Item, 0, len(ranked))
	for _, c := range ranked {
		if !c.hydrated {
			continue
		}
		it := c.item
		it.Score = math.Round(c.finalScore*10000) / 10000
		it.Snippet = buildSnippet(firstNonEmpty(c.bestChunk, it.Text), query, 240)
		if opts.Compact {
			it.Text = ""
		}
		items = append(items, it)
		hitIDs = append(hitIDs, it.ID)
	}
	s.recordAccess(ctx, hitIDs)

	if opts.IncludeSessions {
		sessLimit := min(max(opts.Limit/2, 5), 10)
		if sessHits := s.searchSessions(ctx, opts, query, sessLimit); len(sessHits) > 0 {
			for i := range sessHits {
				if opts.Compact {
					sessHits[i].Text = ""
				}
			}
			items = append(items, sessHits...)
			if len(items) > opts.Limit {
				items = items[:opts.Limit]
			}
		}
	}

	if items == nil {
		items = []Item{}
	}
	return &ListResponse{
		Backend:   BackendPebble,
		Installed: true,
		Available: true,
		Semantic:  semantic,
		Counts:    counts,
		Items:     items,
	}, nil
}

func (s *Store) browseDocs(ctx context.Context, opts SearchOpts) ([]Item, error) {
	where, args := buildDocFilterSQL("d", opts)
	sqlStr := `
		SELECT ` + prefixColumns(docSelectCols, "d.") + `
		FROM memory_docs d
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY d.pin DESC, d.updated_at DESC, d.doc_id ASC
		LIMIT ?
	`
	args = append(args, opts.Limit)
	rows, err := s.readerDB().QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Item
	for rows.Next() {
		it, _, err := itemFromDocRow(rows)
		if err != nil {
			return nil, err
		}
		if !matchesAllTags(it.Tags, opts.Tags) {
			continue
		}
		it.Snippet = buildSnippet(it.Text, "", 240)
		if opts.Compact {
			it.Text = ""
		}
		out = append(out, it)
	}
	if out == nil {
		out = []Item{}
	}
	return out, rows.Err()
}

func (s *Store) retrieveCandidates(ctx context.Context, opts SearchOpts, query string) (map[string]*searchCandidate, bool, string) {
	where, baseArgs := buildDocFilterSQL("d", opts)
	filterClause := strings.Join(where, " AND ")
	cands := make(map[string]*searchCandidate, 64)

	upsert := func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64) {
		if cur, ok := cands[docID]; ok {
			if lexScore > cur.lexScore {
				cur.lexScore = lexScore
				if chunkID != "" {
					cur.bestChunkID = chunkID
				}
			}
			return
		}
		cands[docID] = &searchCandidate{
			docID:       docID,
			docType:     docType,
			kind:        kind,
			pin:         pin,
			createdAt:   createdAt,
			updatedAt:   updatedAt,
			lexScore:    lexScore,
			bestChunkID: chunkID,
		}
	}

	if snap, err := s.getOrLoadSearchCache(ctx); err == nil && snap != nil {
		matcher := newDocFilterMatcher(opts)
		uniHits := snap.searchUni(query, true, &matcher, 60, upsert)
		if uniHits == 0 {
			uniHits = snap.searchUni(query, false, &matcher, 60, upsert)
		}
		triThreshold := max(opts.Limit*2, 20)
		if queryNeedsTrigram(query) || uniHits < triThreshold {
			snap.searchTri(query, &matcher, 60, upsert)
		}
		if hasShortToken(query) || len(cands) == 0 {
			snap.searchLike(query, &matcher, 60, upsert)
		}
	} else {
		uniHits := 0
		if ftsAnd := buildFTSMatchQuery(query, "AND"); ftsAnd != "" {
			uniHits = s.runFTSSearch(ctx, "memory_fts_uni", ftsAnd, filterClause, baseArgs, 60, upsert)
		}
		if uniHits == 0 {
			if ftsOr := buildFTSMatchQuery(query, "OR"); ftsOr != "" {
				uniHits = s.runFTSSearch(ctx, "memory_fts_uni", ftsOr, filterClause, baseArgs, 60, upsert)
			}
		}

		triThreshold := max(opts.Limit*2, 20)
		if queryNeedsTrigram(query) || uniHits < triThreshold {
			if triQ := buildTrigramMatchQuery(query); triQ != "" {
				s.runFTSSearch(ctx, "memory_fts_tri", triQ, filterClause, baseArgs, 60, upsert)
			}
		}

		if hasShortToken(query) || len(cands) == 0 {
			s.runLikeSearch(ctx, query, filterClause, baseArgs, 60, upsert)
		}
	}

	vecActive := false
	vecErr := ""
	_, embedClient := s.runtimeConfig()
	if embedClient != nil && embedClient.Ready() {
		qVec, err := embedClient.EmbedQuery(ctx, query)
		if err != nil {
			vecErr = err.Error()
		} else if len(qVec) > 0 {
			vecActive = s.runVectorScan(ctx, embedClient.Model(), qVec, opts, cands)
		}
	}

	return cands, vecActive, vecErr
}

func (s *Store) runFTSSearch(
	ctx context.Context,
	ftsTable, matchExpr, filterClause string,
	baseArgs []any,
	limit int,
	upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64),
) int {
	sqlStr := `
		SELECT f.doc_id, f.chunk_id, d.doc_type, d.kind, d.pin, d.created_at, d.updated_at,
		       bm25(` + ftsTable + `, 0.0, 0.0, 2.0, 1.5, 1.0) AS score
		FROM ` + ftsTable + ` f
		JOIN memory_docs d ON d.doc_id = f.doc_id
		WHERE ` + ftsTable + ` MATCH ? AND ` + filterClause + `
		ORDER BY score ASC
		LIMIT ?
	`
	args := make([]any, 0, len(baseArgs)+2)
	args = append(args, matchExpr)
	args = append(args, baseArgs...)
	args = append(args, limit)

	rows, err := s.readerDB().QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return 0
	}
	defer rows.Close()

	hits := 0
	for rows.Next() {
		var (
			docID, chunkID, docType, kind string
			pinInt                        int
			createdAt, updatedAt          string
			rawBM25                       float64
		)
		if rows.Scan(
			&docID, &chunkID, &docType, &kind, &pinInt, &createdAt, &updatedAt, &rawBM25,
		) != nil {
			continue
		}
		score := math.Max(0.05, -rawBM25)
		if ftsTable == "memory_fts_tri" {
			score *= 0.92
		}
		upsert(docID, docType, kind, pinInt != 0, createdAt, updatedAt, chunkID, score)
		hits++
	}
	return hits
}

func (s *Store) runLikeSearch(
	ctx context.Context,
	query, filterClause string,
	baseArgs []any,
	limit int,
	upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64),
) {
	tokens := extractSearchTokens(query)
	if len(tokens) == 0 {
		return
	}
	conds := make([]string, 0, len(tokens))
	args := make([]any, 0, len(baseArgs)+len(tokens)*3+1)
	args = append(args, baseArgs...)
	for _, tok := range tokens {
		like := "%" + escapeLike(strings.ToLower(tok)) + "%"
		conds = append(conds, `(LOWER(d.title) LIKE ? ESCAPE '\' OR LOWER(d.tags_json) LIKE ? ESCAPE '\' OR LOWER(d.body) LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	args = append(args, limit)

	sqlStr := `
		SELECT d.doc_id, d.doc_type, d.kind, d.title, d.pin, d.created_at, d.updated_at
		FROM memory_docs d
		WHERE ` + filterClause + ` AND (` + strings.Join(conds, " AND ") + `)
		ORDER BY d.updated_at DESC
		LIMIT ?
	`
	rows, err := s.readerDB().QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			docID, docType, kind, title string
			pinInt                      int
			createdAt, updatedAt        string
		)
		if rows.Scan(&docID, &docType, &kind, &title, &pinInt, &createdAt, &updatedAt) != nil {
			continue
		}
		score := 0.8
		lowTitle := strings.ToLower(title)
		for _, tok := range tokens {
			if strings.Contains(lowTitle, strings.ToLower(tok)) {
				score += 0.6
			}
		}
		upsert(docID, docType, kind, pinInt != 0, createdAt, updatedAt, "", score)
	}
}

type docFilterMatcher struct {
	includeDaily         bool
	scope                string
	botID                string
	projectID            string
	excludedBots         map[string]struct{}
	projectACLRestricted bool
	allowedProjects      map[string]struct{}
	kind                 string
	allStatus            bool
	singleStatus         string
	multiStatus          []string
	reqTags              []string
}

func newDocFilterMatcher(opts SearchOpts) docFilterMatcher {
	m := docFilterMatcher{
		includeDaily:         opts.IncludeDaily,
		scope:                opts.Scope,
		botID:                opts.BotID,
		projectID:            opts.ProjectID,
		projectACLRestricted: opts.ProjectACLRestricted,
	}
	if len(opts.ExcludedBotIDs) > 0 {
		m.excludedBots = make(map[string]struct{}, len(opts.ExcludedBotIDs))
		for _, id := range opts.ExcludedBotIDs {
			m.excludedBots[id] = struct{}{}
		}
	}
	if len(opts.AllowedProjects) > 0 {
		m.allowedProjects = make(map[string]struct{}, len(opts.AllowedProjects))
		for _, id := range opts.AllowedProjects {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				m.allowedProjects[trimmed] = struct{}{}
			}
		}
	}
	if k := strings.TrimSpace(opts.Kind); k != "" {
		m.kind = NormalizeKind(k)
	}
	st := strings.ToLower(strings.TrimSpace(opts.Status))
	if st == "" {
		st = StatusActive
	}
	if st == "all" {
		m.allStatus = true
	} else {
		parts := strings.Split(st, ",")
		if len(parts) == 1 {
			m.singleStatus = NormalizeStatus(parts[0])
		} else {
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					m.multiStatus = append(m.multiStatus, NormalizeStatus(trimmed))
				}
			}
			if len(m.multiStatus) == 0 {
				m.allStatus = true
			}
		}
	}
	if len(opts.Tags) > 0 {
		for _, raw := range opts.Tags {
			if nt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#")); nt != "" {
				m.reqTags = append(m.reqTags, nt)
			}
		}
	}
	return m
}

func (m *docFilterMatcher) matches(doc *cachedDocMeta) bool {
	if m.includeDaily {
		if doc.docType != DocTypeItem && doc.docType != DocTypeDaily {
			return false
		}
	} else if doc.docType != DocTypeItem {
		return false
	}

	switch m.scope {
	case ScopeGlobal:
		if doc.scope != ScopeGlobal {
			return false
		}
	case ScopeBot:
		if doc.scope != ScopeBot {
			return false
		}
		if m.botID != "" && m.botID != "*" && doc.botID != m.botID {
			return false
		}
	case ScopeProject:
		if doc.scope != ScopeProject {
			return false
		}
		if m.projectID != "" && m.projectID != "*" && doc.projectID != m.projectID {
			return false
		}
	case ScopeAll:
		switch doc.scope {
		case ScopeGlobal:
		case ScopeBot:
			if m.botID != "" && m.botID != "*" && doc.botID != m.botID {
				return false
			}
		case ScopeProject:
			if m.projectID != "" && m.projectID != "*" && doc.projectID != m.projectID {
				return false
			}
		default:
			return false
		}
	}

	if len(m.excludedBots) > 0 && doc.scope == ScopeBot {
		if _, excluded := m.excludedBots[doc.botID]; excluded {
			return false
		}
	}
	if m.projectACLRestricted && doc.scope == ScopeProject {
		if _, ok := m.allowedProjects[doc.projectID]; !ok {
			return false
		}
	}
	if m.kind != "" && doc.kind != m.kind {
		return false
	}
	if !m.allStatus {
		if m.singleStatus != "" {
			if doc.status != m.singleStatus {
				return false
			}
		} else {
			matched := false
			for _, st := range m.multiStatus {
				if doc.status == st {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
	}
	for _, want := range m.reqTags {
		found := false
		for _, have := range doc.tags {
			if have == want {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (s *Store) runVectorScan(
	ctx context.Context,
	model string,
	queryVec []float32,
	opts SearchOpts,
	cands map[string]*searchCandidate,
) bool {
	if strings.TrimSpace(model) == "" {
		return false
	}
	snap, err := s.getOrLoadVecCache(ctx, model)
	if err != nil || snap == nil {
		return false
	}
	if snap.hasPending && !s.embedInFlight.Load() {
		s.triggerEmbedBackfill()
	}
	if len(snap.docs) == 0 {
		return false
	}

	qLen := len(queryVec)
	qNorm := vecNorm(queryVec)
	matcher := newDocFilterMatcher(opts)

	type vecOnlyHit struct {
		doc     *cachedDocMeta
		chunkID string
		sim     float64
		vec     []float32
		norm    float64
	}
	vecOnly := make([]vecOnlyHit, 0, min(len(snap.docs), max(opts.Limit*4, 60)))
	scanned := false
	for i := range snap.docs {
		doc := &snap.docs[i]
		if !matcher.matches(doc) {
			continue
		}
		bestSim := 0.0
		bestIdx := -1
		for j := doc.chunkStart; j < doc.chunkEnd; j++ {
			ch := &snap.chunks[j]
			if len(ch.vec) != qLen {
				continue
			}
			scanned = true
			sim := cosineSimilarityWithNorms(queryVec, qNorm, ch.vec, ch.norm)
			if sim >= 0.15 && sim > bestSim {
				bestSim = sim
				bestIdx = j
			}
		}
		if bestIdx < 0 {
			continue
		}
		bestChunk := &snap.chunks[bestIdx]
		if cur, ok := cands[doc.docID]; ok {
			if bestSim > cur.vecScore {
				cur.vecScore = bestSim
				cur.vec = bestChunk.vec
				cur.vecNorm = bestChunk.norm
				if cur.bestChunkID == "" {
					cur.bestChunkID = bestChunk.chunkID
				}
			}
		} else {
			vecOnly = append(vecOnly, vecOnlyHit{
				doc:     doc,
				chunkID: bestChunk.chunkID,
				sim:     bestSim,
				vec:     bestChunk.vec,
				norm:    bestChunk.norm,
			})
		}
	}

	if len(vecOnly) > 0 {
		topK := max(opts.Limit*4, 60)
		if len(vecOnly) > topK {
			sort.Slice(vecOnly, func(i, j int) bool {
				if vecOnly[i].sim != vecOnly[j].sim {
					return vecOnly[i].sim > vecOnly[j].sim
				}
				return vecOnly[i].doc.docID < vecOnly[j].doc.docID
			})
			vecOnly = vecOnly[:topK]
		}
		slab := make([]searchCandidate, len(vecOnly))
		for i, h := range vecOnly {
			slab[i] = searchCandidate{
				docID:       h.doc.docID,
				docType:     h.doc.docType,
				kind:        h.doc.kind,
				pin:         h.doc.pin,
				createdAt:   h.doc.createdAt,
				updatedAt:   h.doc.updatedAt,
				vecScore:    h.sim,
				bestChunkID: h.chunkID,
				vec:         h.vec,
				vecNorm:     h.norm,
			}
			cands[h.doc.docID] = &slab[i]
		}
	}
	return scanned
}

func (s *Store) hydrateRankedCandidates(ctx context.Context, ranked []*searchCandidate) {
	if len(ranked) == 0 {
		return
	}
	s.vecCacheMu.RLock()
	snap := s.searchCache
	s.vecCacheMu.RUnlock()
	if snap != nil {
		snap.hydrateCandidates(ranked)
		allDone := true
		for _, c := range ranked {
			if c != nil && c.docID != "" && (!c.hydrated || (c.bestChunkID != "" && c.bestChunk == "")) {
				allDone = false
				break
			}
		}
		if allDone {
			return
		}
	}
	rdb := s.readerDB()
	if rdb == nil {
		return
	}
	byDoc := make(map[string]*searchCandidate, len(ranked))
	docPH := make([]string, 0, len(ranked))
	docArgs := make([]any, 0, len(ranked))
	chunkCands := make(map[string][]*searchCandidate)
	for _, c := range ranked {
		if c == nil || c.docID == "" {
			continue
		}
		if _, dup := byDoc[c.docID]; !dup {
			byDoc[c.docID] = c
			docPH = append(docPH, "?")
			docArgs = append(docArgs, c.docID)
		}
		if c.bestChunkID != "" && c.bestChunk == "" {
			chunkCands[c.bestChunkID] = append(chunkCands[c.bestChunkID], c)
		}
	}
	if len(docArgs) > 0 {
		rows, err := rdb.QueryContext(ctx, `
			SELECT `+docSelectCols+`
			FROM memory_docs
			WHERE doc_id IN (`+strings.Join(docPH, ",")+`)
		`, docArgs...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				it, docType, scanErr := itemFromDocRow(rows)
				if scanErr != nil {
					continue
				}
				if c, ok := byDoc[it.ID]; ok {
					c.item = it
					c.docType = docType
					c.hydrated = true
				}
			}
		}
	}
	if len(chunkCands) > 0 {
		chPH := make([]string, 0, len(chunkCands))
		chArgs := make([]any, 0, len(chunkCands))
		for cid := range chunkCands {
			chPH = append(chPH, "?")
			chArgs = append(chArgs, cid)
		}
		rows, err := rdb.QueryContext(ctx, `
			SELECT chunk_id, text
			FROM memory_chunks
			WHERE chunk_id IN (`+strings.Join(chPH, ",")+`)
		`, chArgs...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var cid, text string
				if rows.Scan(&cid, &text) == nil {
					for _, c := range chunkCands[cid] {
						if c.bestChunk == "" {
							c.bestChunk = text
						}
					}
				}
			}
		}
	}
}
