package memory

import (
	"bot-hub/internal/diaglog"
	"cmp"
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// SearchTelemetrySnapshot summarizes recall_memory latency quantiles, vector retrieval
// latency, lexical-only fallback count, and empty-result rate.
type SearchTelemetrySnapshot struct {
	RecallLatency   diaglog.LatencyStats `json:"recallLatency"`
	VectorLatency   diaglog.LatencyStats `json:"vectorLatency"`
	VectorQueries   uint64               `json:"vectorQueries"`
	VectorFallbacks uint64               `json:"vectorFallbacks"`
	EmptyResults    uint64               `json:"emptyResults"`
	EmptyResultRate float64              `json:"emptyResultRate"`
}

func (s *Store) ensureSearchTelemetry() {
	s.searchTeleOnce.Do(func() {
		s.recallLatency = diaglog.NewLatencyBuckets()
		s.vectorLatency = diaglog.NewLatencyBuckets()
	})
}

// SearchTelemetry returns a lock-free snapshot of recall_memory latency and quality metrics.
func (s *Store) SearchTelemetry() SearchTelemetrySnapshot {
	if s == nil {
		return SearchTelemetrySnapshot{}
	}
	s.ensureSearchTelemetry()
	recall := s.recallLatency.Snapshot()
	vec := s.vectorLatency.Snapshot()
	empty := s.recallEmptyResults.Load()
	var emptyRate float64
	if recall.Count > 0 {
		emptyRate = float64(empty) / float64(recall.Count)
	}
	return SearchTelemetrySnapshot{
		RecallLatency:   recall,
		VectorLatency:   vec,
		VectorQueries:   s.vectorQueries.Load(),
		VectorFallbacks: s.vectorFallbacks.Load(),
		EmptyResults:    empty,
		EmptyResultRate: emptyRate,
	}
}

type searchCandidate struct {
	docID                  string
	item                   Item
	hydrated               bool
	docType, kind          string
	pin                    bool
	createdAt, updatedAt   string
	recencyTime            time.Time
	hasRecencyTime         bool
	lexScore, vecScore     float64
	rrfScore               float64
	bestChunkID, bestChunk string
	vec                    []float32
	vecNorm                float64
	ngramHashes            []uint64
	hasNgramHashes         bool
	accessCount            int
	cacheDocIdx            int32
	finalScore             float64
}

func (s *Store) Search(ctx context.Context, opts SearchOpts) (*ListResponse, error) {
	if s == nil || s.db == nil {
		return &ListResponse{Backend: BackendPebble, Installed: true, Available: false, Error: "memory database not initialized", Items: []Item{}}, nil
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
	zzSet(opts.Limit <= 0, &opts.Limit, 30)
	opts.Limit = min(opts.Limit, 100)
	counts, err := s.queryCounts(ctx, opts)
	if err != nil {
		return nil, err
	}
	semantic, query := s.semanticStatus(ctx), strings.TrimSpace(opts.Query)
	if query == "" {
		items, err := s.browseDocs(ctx, opts)
		if err != nil {
			return nil, err
		}
		return &ListResponse{Backend: BackendPebble, Installed: true, Available: true, Semantic: semantic, Counts: counts, Items: items}, nil
	}
	s.ensureSearchTelemetry()
	searchStart := time.Now()
	scratch := acquireSearchCandidateScratch()
	defer releaseSearchCandidateScratch(scratch)
	candidates, vecActive, vecErr := s.retrieveCandidatesWithScratch(ctx, opts, query, scratch)
	if vecErr != "" && semantic != nil {
		semantic.Error = vecErr
	}
	ranked := s.rankAndRerank(ctx, candidates, vecActive, opts.Limit)
	s.hydrateRankedCandidates(ctx, ranked)
	var lowerQueryTokens []string
	if rawToks := extractSearchTokens(query); len(rawToks) > 0 {
		lowerQueryTokens = make([]string, len(rawToks))
		for i, t := range rawToks {
			lowerQueryTokens[i] = toLowerFastASCII(t)
		}
	}
	hitIDs, items := make([]string, 0, len(ranked)), make([]Item, 0, len(ranked))
	for _, c := range ranked {
		if !c.hydrated {
			continue
		}
		it := c.item
		it.Score = math.Round(c.finalScore*10000) / 10000
		if it.Snippet = buildSnippetWithLowerTokens(firstNonEmpty(c.bestChunk, it.Text), lowerQueryTokens, 240); opts.Compact {
			it.Text = ""
		}
		items, hitIDs = append(items, it), append(hitIDs, it.ID)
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
			if items = append(items, sessHits...); len(items) > opts.Limit {
				items = items[:opts.Limit]
			}
		}
	}
	zzSet(items == nil, &items, []Item{})
	s.recallLatency.Observe(time.Since(searchStart), false)
	if len(items) == 0 {
		s.recallEmptyResults.Add(1)
	}
	return &ListResponse{Backend: BackendPebble, Installed: true, Available: true, Semantic: semantic, Counts: counts, Items: items}, nil
}
func (s *Store) browseDocs(ctx context.Context, opts SearchOpts) ([]Item, error) {
	if snap, err := s.getOrLoadSearchCache(ctx); err == nil && snap != nil {
		return snap.browseDocs(opts), nil
	}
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
		if it.Snippet = buildSnippet(it.Text, "", 240); opts.Compact {
			it.Text = ""
		}
		out = append(out, it)
	}
	zzSet(out == nil, &out, []Item{})
	return out, rows.Err()
}
const (
	candSlabChunk       = 16
	maxPooledCandChunks = 8
)

type searchCandidateScratch struct {
	cands      map[string]*searchCandidate
	chunks     []*[candSlabChunk]searchCandidate
	chunkIdx   int
	slotIdx    int
	usedChunks int
}

var searchCandidateScratchPool = sync.Pool{
	New: func() any {
		return &searchCandidateScratch{
			cands: make(map[string]*searchCandidate, 64),
		}
	},
}

func acquireSearchCandidateScratch() *searchCandidateScratch {
	sc := searchCandidateScratchPool.Get().(*searchCandidateScratch)
	sc.chunkIdx = 0
	sc.slotIdx = 0
	sc.usedChunks = 0
	return sc
}

func (sc *searchCandidateScratch) alloc() *searchCandidate {
	if sc.usedChunks == 0 || sc.slotIdx >= candSlabChunk {
		if sc.usedChunks > 0 {
			sc.chunkIdx++
		}
		sc.slotIdx = 0
		if sc.chunkIdx >= len(sc.chunks) {
			sc.chunks = append(sc.chunks, new([candSlabChunk]searchCandidate))
		}
		sc.usedChunks = sc.chunkIdx + 1
	}
	c := &sc.chunks[sc.chunkIdx][sc.slotIdx]
	sc.slotIdx++
	return c
}

func releaseSearchCandidateScratch(sc *searchCandidateScratch) {
	if sc == nil {
		return
	}
	if len(sc.cands) > 512 {
		sc.cands = make(map[string]*searchCandidate, 64)
	} else {
		clear(sc.cands)
	}
	for i := 0; i < sc.usedChunks; i++ {
		if i < maxPooledCandChunks {
			clear(sc.chunks[i][:])
		}
	}
	if len(sc.chunks) > maxPooledCandChunks {
		clear(sc.chunks[maxPooledCandChunks:])
		sc.chunks = sc.chunks[:maxPooledCandChunks]
	}
	sc.chunkIdx = 0
	sc.slotIdx = 0
	sc.usedChunks = 0
	searchCandidateScratchPool.Put(sc)
}

func (s *Store) retrieveCandidates(ctx context.Context, opts SearchOpts, query string) (map[string]*searchCandidate, bool, string) {
	return s.retrieveCandidatesWithScratch(ctx, opts, query, nil)
}

func (s *Store) retrieveCandidatesWithScratch(ctx context.Context, opts SearchOpts, query string, scratch *searchCandidateScratch) (map[string]*searchCandidate, bool, string) {
	var cands map[string]*searchCandidate
	var allocCand func() *searchCandidate
	if scratch != nil {
		cands = scratch.cands
		allocCand = scratch.alloc
	} else {
		cands = make(map[string]*searchCandidate, 64)
		var slabChunk *[candSlabChunk]searchCandidate
		slabPos := candSlabChunk
		allocCand = func() *searchCandidate {
			if slabPos >= candSlabChunk {
				slabChunk = new([candSlabChunk]searchCandidate)
				slabPos = 0
			}
			c := &slabChunk[slabPos]
			slabPos++
			return c
		}
	}
	if snap, err := s.getOrLoadSearchCache(ctx); err == nil && snap != nil {
		upsertCached := func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64) {
			if cur, ok := cands[doc.docID]; ok {
				if lexScore > cur.lexScore {
					if cur.lexScore = lexScore; chunkID != "" {
						cur.bestChunkID = chunkID
					}
				}
				return
			}
			c := allocCand()
			*c = searchCandidate{
				docID:          doc.docID,
				docType:        doc.docType,
				kind:           doc.kind,
				pin:            doc.pin,
				createdAt:      doc.createdAt,
				updatedAt:      doc.updatedAt,
				recencyTime:    doc.recencyTime,
				hasRecencyTime: doc.hasRecencyTime,
				lexScore:       lexScore,
				bestChunkID:    chunkID,
				cacheDocIdx:    docIdx,
			}
			cands[doc.docID] = c
		}
		matcher := newDocFilterMatcher(opts)
		uniHits := snap.searchUni(query, true, &matcher, 60, upsertCached)
		if uniHits == 0 {
			uniHits = snap.searchUni(query, false, &matcher, 60, upsertCached)
		}
		if triThreshold := max(opts.Limit*2, 20); queryNeedsTrigram(query) || uniHits < triThreshold {
			snap.searchTri(query, &matcher, 60, upsertCached)
		}
		if hasShortToken(query) || len(cands) == 0 {
			snap.searchLike(query, &matcher, 60, upsertCached)
		}
	} else {
		where, baseArgs := buildDocFilterSQL("d", opts)
		filterClause := strings.Join(where, " AND ")
		upsert := func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64) {
			if cur, ok := cands[docID]; ok {
				if lexScore > cur.lexScore {
					if cur.lexScore = lexScore; chunkID != "" {
						cur.bestChunkID = chunkID
					}
				}
				return
			}
			cands[docID] = &searchCandidate{docID: docID, docType: docType, kind: kind, pin: pin, createdAt: createdAt, updatedAt: updatedAt, lexScore: lexScore, bestChunkID: chunkID, cacheDocIdx: -1}
		}
		uniHits := 0
		if ftsAnd := buildFTSMatchQuery(query, "AND"); ftsAnd != "" {
			uniHits = s.runFTSSearch(ctx, "memory_fts_uni", ftsAnd, filterClause, baseArgs, 60, upsert)
		}
		if uniHits == 0 {
			if ftsOr := buildFTSMatchQuery(query, "OR"); ftsOr != "" {
				uniHits = s.runFTSSearch(ctx, "memory_fts_uni", ftsOr, filterClause, baseArgs, 60, upsert)
			}
		}
		if triThreshold := max(opts.Limit*2, 20); queryNeedsTrigram(query) || uniHits < triThreshold {
			if triQ := buildTrigramMatchQuery(query); triQ != "" {
				s.runFTSSearch(ctx, "memory_fts_tri", triQ, filterClause, baseArgs, 60, upsert)
			}
		}
		if hasShortToken(query) || len(cands) == 0 {
			s.runLikeSearch(ctx, query, filterClause, baseArgs, 60, upsert)
		}
	}
	vecActive, vecErr := false, ""
	cfg, embedClient := s.runtimeConfig()
	if embedClient != nil && embedClient.Ready() {
		vecStart := time.Now()
		if qVec, err := embedClient.EmbedQuery(ctx, query); err != nil {
			s.vectorLatency.Observe(time.Since(vecStart), true)
			s.vectorFallbacks.Add(1)
			if !errors.Is(err, ErrLocalEmbedWarming) {
				vecErr = err.Error()
			}
		} else if len(qVec) > 0 {
			vecActive = s.runVectorScan(ctx, embedClient.Model(), qVec, opts, cands)
			s.vectorLatency.Observe(time.Since(vecStart), !vecActive)
			if vecActive {
				s.vectorQueries.Add(1)
			} else {
				s.vectorFallbacks.Add(1)
			}
		} else {
			s.vectorLatency.Observe(time.Since(vecStart), true)
			s.vectorFallbacks.Add(1)
		}
	} else if cfg.Semantic.Enabled {
		s.vectorFallbacks.Add(1)
	}
	return cands, vecActive, vecErr
}
func (s *Store) runFTSSearch(ctx context.Context, ftsTable, matchExpr, filterClause string, baseArgs []any, limit int, upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64)) int {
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
		var docID, chunkID, docType, kind string
		var pinInt int
		var createdAt, updatedAt string
		var rawBM25 float64
		if rows.Scan(&docID, &chunkID, &docType, &kind, &pinInt, &createdAt, &updatedAt, &rawBM25) != nil {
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
func (s *Store) runLikeSearch(ctx context.Context, query, filterClause string, baseArgs []any, limit int, upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64)) {
	tokens := extractSearchTokens(query)
	if len(tokens) == 0 {
		return
	}
	conds, args := make([]string, 0, len(tokens)), make([]any, 0, len(baseArgs)+len(tokens)*3+1)
	args = append(args, baseArgs...)
	for _, tok := range tokens {
		like := "%" + escapeLike(strings.ToLower(tok)) + "%"
		conds, args = append(conds, `(LOWER(d.title) LIKE ? ESCAPE '\' OR LOWER(d.tags_json) LIKE ? ESCAPE '\' OR LOWER(d.body) LIKE ? ESCAPE '\')`), append(args, like, like, like)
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
		var docID, docType, kind, title string
		var pinInt int
		var createdAt, updatedAt string
		if rows.Scan(&docID, &docType, &kind, &title, &pinInt, &createdAt, &updatedAt) != nil {
			continue
		}
		score, lowTitle := 0.8, strings.ToLower(title)
		for _, tok := range tokens {
			if strings.Contains(lowTitle, strings.ToLower(tok)) {
				score += 0.6
			}
		}
		upsert(docID, docType, kind, pinInt != 0, createdAt, updatedAt, "", score)
	}
}

type docFilterMatcher struct {
	includeDaily            bool
	scope, botID, projectID string
	excludedBots            map[string]struct{}
	projectACLRestricted    bool
	allowedProjects         map[string]struct{}
	kind                    string
	allStatus               bool
	singleStatus            string
	multiStatus, reqTags    []string
}

func newDocFilterMatcher(opts SearchOpts) docFilterMatcher {
	m := docFilterMatcher{
		includeDaily:         opts.IncludeDaily,
		scope:                opts.Scope,
		botID:                opts.BotID,
		projectID:            opts.ProjectID,
		excludedBots:         toStringSet(opts.ExcludedBotIDs, false),
		projectACLRestricted: opts.ProjectACLRestricted,
		allowedProjects:      toStringSet(opts.AllowedProjects, true),
	}
	if k := strings.TrimSpace(opts.Kind); k != "" {
		m.kind = NormalizeKind(k)
	}
	st := strings.ToLower(strings.TrimSpace(opts.Status))
	if st = cmp.Or(st, StatusActive); st == "all" {
		m.allStatus = true
	} else {
		if parts := strings.Split(st, ","); len(parts) == 1 {
			m.singleStatus = NormalizeStatus(parts[0])
		} else {
			for _, p := range parts {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					m.multiStatus = append(m.multiStatus, NormalizeStatus(trimmed))
				}
			}
			zzSet(len(m.multiStatus) == 0, &m.allStatus, true)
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
func (s *Store) runVectorScan(ctx context.Context, model string, queryVec []float32, opts SearchOpts, cands map[string]*searchCandidate) bool {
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
	qLen, qNorm, matcher := len(queryVec), vecNorm(queryVec), newDocFilterMatcher(opts)
	type vecOnlyHit struct {
		doc     *cachedDocMeta
		chunkID string
		sim     float64
		vec     []float32
		norm    float64
	}
	vecOnly, scanned := make([]vecOnlyHit, 0, min(len(snap.docs), max(opts.Limit*4, 60))), false
	for i := range snap.docs {
		doc := &snap.docs[i]
		if !matcher.matches(doc) {
			continue
		}
		bestSim, bestIdx := 0.0, -1
		for j := doc.chunkStart; j < doc.chunkEnd; j++ {
			ch := &snap.chunks[j]
			if len(ch.vec) != qLen {
				continue
			}
			scanned = true
			if sim := cosineSimilarityWithNorms(queryVec, qNorm, ch.vec, ch.norm); sim >= 0.15 && sim > bestSim {
				bestSim, bestIdx = sim, j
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
				cur.bestChunkID = cmp.Or(cur.bestChunkID, bestChunk.chunkID)
			}
		} else {
			vecOnly = append(vecOnly, vecOnlyHit{doc: doc, chunkID: bestChunk.chunkID, sim: bestSim, vec: bestChunk.vec, norm: bestChunk.norm})
		}
	}
	if len(vecOnly) > 0 {
		if topK := max(opts.Limit*4, 60); len(vecOnly) > topK {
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
			slab[i] = searchCandidate{docID: h.doc.docID, docType: h.doc.docType, kind: h.doc.kind, pin: h.doc.pin, createdAt: h.doc.createdAt, updatedAt: h.doc.updatedAt, recencyTime: h.doc.recencyTime, hasRecencyTime: h.doc.hasRecencyTime, vecScore: h.sim, bestChunkID: h.chunkID, vec: h.vec, vecNorm: h.norm, cacheDocIdx: -1}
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
	byDoc, docPH, docArgs, chunkCands := make(map[string]*searchCandidate, len(ranked)), make([]string, 0, len(ranked)), make([]any, 0, len(ranked)), make(map[string][]*searchCandidate)
	for _, c := range ranked {
		if c == nil || c.docID == "" {
			continue
		}
		if _, dup := byDoc[c.docID]; !dup {
			byDoc[c.docID], docPH, docArgs = c, append(docPH, "?"), append(docArgs, c.docID)
		}
		if c.bestChunkID != "" && c.bestChunk == "" {
			chunkCands[c.bestChunkID] = append(chunkCands[c.bestChunkID], c)
		}
	}
	if len(docArgs) > 0 {
		if rows, err := rdb.QueryContext(ctx, `
			SELECT `+docSelectCols+`
			FROM memory_docs
			WHERE doc_id IN (`+strings.Join(docPH, ",")+`)
		`, docArgs...); err == nil {
			defer rows.Close()
			for rows.Next() {
				it, docType, scanErr := itemFromDocRow(rows)
				if scanErr != nil {
					continue
				}
				if c, ok := byDoc[it.ID]; ok {
					c.item, c.docType, c.hydrated = it, docType, true
				}
			}
		}
	}
	if len(chunkCands) > 0 {
		chPH, chArgs := make([]string, 0, len(chunkCands)), make([]any, 0, len(chunkCands))
		for cid := range chunkCands {
			chPH, chArgs = append(chPH, "?"), append(chArgs, cid)
		}
		if rows, err := rdb.QueryContext(ctx, `
			SELECT chunk_id, text
			FROM memory_chunks
			WHERE chunk_id IN (`+strings.Join(chPH, ",")+`)
		`, chArgs...); err == nil {
			defer rows.Close()
			for rows.Next() {
				var cid, text string
				if rows.Scan(&cid, &text) == nil {
					for _, c := range chunkCands[cid] {
						c.bestChunk = cmp.Or(c.bestChunk, text)
					}
				}
			}
		}
	}
}
