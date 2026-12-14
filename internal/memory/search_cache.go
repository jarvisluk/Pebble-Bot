package memory

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const maxSearchCacheDocs = 10000

type cachedSearchChunk struct {
	chunkID   string
	text      string
	lowerText string
	docIdx    int32
	tokenLen  int32
}

type cachedSearchDoc struct {
	meta       cachedDocMeta
	item       Item
	lowerTitle string
	lowerTags  string
	lowerBody  string
	chunkStart int32
	chunkEnd   int32
}

type memUniPosting struct {
	chunkIdx int32
	docIdx   int32
	tfTitle  uint16
	tfTags   uint16
	tfText   uint16
}

type memTriPosting struct {
	chunkIdx  int32
	docIdx    int32
	fieldMask uint8
}

type searchCacheSnapshot struct {
	docs        []cachedSearchDoc
	chunks      []cachedSearchChunk
	docIdxByID  map[string]int32
	chunkByID   map[string]string
	uniPostings map[string][]memUniPosting
	triPostings map[uint64][]memTriPosting
	avgChunkLen float64
	totalChunks int

	accessMu     sync.RWMutex
	accessCounts map[string]int
}

func packTrigram(r0, r1, r2 rune) uint64 {
	return (uint64(uint32(r0)&0x1FFFFF) << 42) | (uint64(uint32(r1)&0x1FFFFF) << 21) | uint64(uint32(r2)&0x1FFFFF)
}

func foldLatinDiacritic(r rune) rune {
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
		return 'a'
	case 'ç', 'ć', 'ĉ', 'ċ', 'č':
		return 'c'
	case 'ď', 'đ':
		return 'd'
	case 'è', 'é', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return 'e'
	case 'ĝ', 'ğ', 'ġ', 'ģ':
		return 'g'
	case 'ĥ', 'ħ':
		return 'h'
	case 'ì', 'í', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į', 'ı':
		return 'i'
	case 'ĵ':
		return 'j'
	case 'ķ':
		return 'k'
	case 'ĺ', 'ļ', 'ľ', 'ŀ', 'ł':
		return 'l'
	case 'ñ', 'ń', 'ņ', 'ň':
		return 'n'
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø', 'ō', 'ŏ', 'ő':
		return 'o'
	case 'ŕ', 'ŗ', 'ř':
		return 'r'
	case 'ś', 'ŝ', 'ş', 'š':
		return 's'
	case 'ţ', 'ť', 'ŧ':
		return 't'
	case 'ù', 'ú', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return 'u'
	case 'ŵ':
		return 'w'
	case 'ý', 'ÿ', 'ŷ':
		return 'y'
	case 'ź', 'ż', 'ž':
		return 'z'
	}
	return r
}

func tokenizeUnicode61(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	var buf []rune
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' {
			lr := unicode.ToLower(r)
			if lr >= 0xC0 && lr <= 0x17F {
				lr = foldLatinDiacritic(lr)
			}
			buf = append(buf, lr)
		} else if len(buf) > 0 {
			out = append(out, string(buf))
			buf = buf[:0]
		}
	}
	if len(buf) > 0 {
		out = append(out, string(buf))
	}
	return out
}

func extractTrigrams(s string, dst map[uint64]struct{}) {
	if len(s) < 3 {
		return
	}
	var r0, r1 rune
	n := 0
	for _, r := range s {
		r = unicode.ToLower(r)
		if n >= 2 {
			dst[packTrigram(r0, r1, r)] = struct{}{}
		}
		r0, r1 = r1, r
		n++
	}
}

func (s *Store) getOrLoadSearchCache(ctx context.Context) (*searchCacheSnapshot, error) {
	if s == nil || s.readerDB() == nil {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	if s.searchCache != nil {
		snap := s.searchCache
		s.vecCacheMu.RUnlock()
		return snap, nil
	}
	if s.searchCacheOverflow {
		s.vecCacheMu.RUnlock()
		return nil, nil
	}
	gen := s.vecCacheGen
	s.vecCacheMu.RUnlock()

	snap, overflow, err := s.loadSearchCacheFromDB(ctx)
	if err != nil {
		return nil, err
	}

	s.vecCacheMu.Lock()
	if s.vecCacheGen == gen {
		if overflow {
			s.searchCacheOverflow = true
		} else {
			s.searchCache = snap
		}
	}
	s.vecCacheMu.Unlock()
	if overflow {
		return nil, nil
	}
	return snap, nil
}

func (s *Store) loadSearchCacheFromDB(ctx context.Context) (*searchCacheSnapshot, bool, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, false, nil
	}

	var docCount int
	if err := rdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_docs`).Scan(&docCount); err != nil {
		return nil, false, err
	}
	if docCount > maxSearchCacheDocs {
		return nil, true, nil
	}

	rows, err := rdb.QueryContext(ctx, `
		SELECT `+docSelectCols+`
		FROM memory_docs
		ORDER BY updated_at DESC, doc_id ASC
	`)
	if err != nil {
		return nil, false, err
	}
	docs := make([]cachedSearchDoc, 0, docCount)
	docIdxByID := make(map[string]int32, docCount)
	for rows.Next() {
		it, docType, scanErr := itemFromDocRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, false, scanErr
		}
		normTags := make([]string, 0, len(it.Tags))
		for _, t := range it.Tags {
			if nt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")); nt != "" {
				normTags = append(normTags, nt)
			}
		}
		idx := int32(len(docs))
		docIdxByID[it.ID] = idx
		docs = append(docs, cachedSearchDoc{
			meta: cachedDocMeta{
				docID:     it.ID,
				docType:   docType,
				scope:     it.Scope,
				botID:     it.BotID,
				projectID: it.ProjectID,
				kind:      it.Kind,
				status:    it.Status,
				pin:       it.Pin,
				createdAt: it.CreatedAt,
				updatedAt: it.UpdatedAt,
				tags:      normTags,
			},
			item:       it,
			lowerTitle: strings.ToLower(it.Title),
			lowerTags:  strings.ToLower(strings.Join(it.Tags, " ")),
			lowerBody:  strings.ToLower(it.Text),
		})
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, false, rowsErr
	}

	chRows, err := rdb.QueryContext(ctx, `
		SELECT chunk_id, doc_id, chunk_index, heading, text
		FROM memory_chunks
		ORDER BY doc_id, chunk_index ASC
	`)
	if err != nil {
		return nil, false, err
	}
	type rawChunk struct {
		chunkID    string
		docIdx     int32
		chunkIndex int
		heading    string
		text       string
	}
	rawByDoc := make([][]rawChunk, len(docs))
	totalRawChunks := 0
	for chRows.Next() {
		var cid, did, heading, text string
		var cIdx int
		if err := chRows.Scan(&cid, &did, &cIdx, &heading, &text); err != nil {
			_ = chRows.Close()
			return nil, false, err
		}
		dIdx, ok := docIdxByID[did]
		if !ok {
			continue
		}
		rawByDoc[dIdx] = append(rawByDoc[dIdx], rawChunk{
			chunkID:    cid,
			docIdx:     dIdx,
			chunkIndex: cIdx,
			heading:    heading,
			text:       text,
		})
		totalRawChunks++
	}
	chErr := chRows.Err()
	_ = chRows.Close()
	if chErr != nil {
		return nil, false, chErr
	}

	chunks := make([]cachedSearchChunk, 0, totalRawChunks)
	chunkByID := make(map[string]string, totalRawChunks)
	uniPostings := make(map[string][]memUniPosting, totalRawChunks*8)
	triPostings := make(map[uint64][]memTriPosting, totalRawChunks*16)

	var totalTokens int64
	titleTri := make(map[uint64]struct{}, 32)
	tagsTri := make(map[uint64]struct{}, 32)
	textTri := make(map[uint64]struct{}, 256)
	allTri := make(map[uint64]uint8, 256)

	type tfAcc struct {
		title uint16
		tags  uint16
		text  uint16
	}
	tfMap := make(map[string]tfAcc, 128)

	for dIdx := range docs {
		doc := &docs[dIdx]
		doc.chunkStart = int32(len(chunks))
		titleToks := tokenizeUnicode61(doc.lowerTitle)
		tagsToks := tokenizeUnicode61(doc.lowerTags)

		clear(titleTri)
		clear(tagsTri)
		extractTrigrams(doc.lowerTitle, titleTri)
		extractTrigrams(doc.lowerTags, tagsTri)

		for _, rc := range rawByDoc[dIdx] {
			ftsText := rc.text
			if rc.heading != "" && !strings.Contains(ftsText, rc.heading) {
				ftsText = rc.heading + "\n" + ftsText
			}
			if doc.item.Why != "" && rc.chunkIndex == 0 {
				ftsText += "\n" + doc.item.Why
			}
			lowerFTSText := strings.ToLower(ftsText)
			textToks := tokenizeUnicode61(lowerFTSText)

			cIdx := int32(len(chunks))
			tokLen := int32(len(titleToks) + len(tagsToks) + len(textToks))
			totalTokens += int64(tokLen)
			chunks = append(chunks, cachedSearchChunk{
				chunkID:   rc.chunkID,
				text:      rc.text,
				lowerText: lowerFTSText,
				docIdx:    int32(dIdx),
				tokenLen:  tokLen,
			})
			chunkByID[rc.chunkID] = rc.text

			clear(tfMap)
			for _, tok := range titleToks {
				acc := tfMap[tok]
				acc.title++
				tfMap[tok] = acc
			}
			for _, tok := range tagsToks {
				acc := tfMap[tok]
				acc.tags++
				tfMap[tok] = acc
			}
			for _, tok := range textToks {
				acc := tfMap[tok]
				acc.text++
				tfMap[tok] = acc
			}
			for tok, acc := range tfMap {
				uniPostings[tok] = append(uniPostings[tok], memUniPosting{
					chunkIdx: cIdx,
					docIdx:   int32(dIdx),
					tfTitle:  acc.title,
					tfTags:   acc.tags,
					tfText:   acc.text,
				})
			}

			clear(textTri)
			clear(allTri)
			extractTrigrams(lowerFTSText, textTri)
			for tri := range titleTri {
				allTri[tri] |= 1
			}
			for tri := range tagsTri {
				allTri[tri] |= 2
			}
			for tri := range textTri {
				allTri[tri] |= 4
			}
			for tri, mask := range allTri {
				triPostings[tri] = append(triPostings[tri], memTriPosting{
					chunkIdx:  cIdx,
					docIdx:    int32(dIdx),
					fieldMask: mask,
				})
			}
		}
		doc.chunkEnd = int32(len(chunks))
	}

	avgLen := 1.0
	if len(chunks) > 0 {
		avgLen = math.Max(1.0, float64(totalTokens)/float64(len(chunks)))
	}

	accessCounts := make(map[string]int, len(docs))
	if stRows, sErr := rdb.QueryContext(ctx, `SELECT doc_id, access_count FROM memory_stats`); sErr == nil {
		for stRows.Next() {
			var id string
			var cnt int
			if stRows.Scan(&id, &cnt) == nil {
				accessCounts[id] = cnt
			}
		}
		_ = stRows.Close()
	}

	return &searchCacheSnapshot{
		docs:         docs,
		chunks:       chunks,
		docIdxByID:   docIdxByID,
		chunkByID:    chunkByID,
		uniPostings:  uniPostings,
		triPostings:  triPostings,
		avgChunkLen:  avgLen,
		totalChunks:  len(chunks),
		accessCounts: accessCounts,
	}, false, nil
}

func (snap *searchCacheSnapshot) bumpAccessCounts(docIDs []string) {
	if snap == nil || len(docIDs) == 0 {
		return
	}
	snap.accessMu.Lock()
	for _, id := range docIDs {
		snap.accessCounts[id]++
	}
	snap.accessMu.Unlock()
}

func (snap *searchCacheSnapshot) getAccessCounts(cands map[string]*searchCandidate) map[string]int {
	out := make(map[string]int, len(cands))
	if snap == nil || len(cands) == 0 {
		return out
	}
	snap.accessMu.RLock()
	for id := range cands {
		if cnt, ok := snap.accessCounts[id]; ok {
			out[id] = cnt
		}
	}
	snap.accessMu.RUnlock()
	return out
}

func (snap *searchCacheSnapshot) hydrateCandidates(cands []*searchCandidate) {
	if snap == nil || len(cands) == 0 {
		return
	}
	for _, c := range cands {
		if c == nil || c.docID == "" {
			continue
		}
		if !c.hydrated {
			if dIdx, ok := snap.docIdxByID[c.docID]; ok {
				doc := &snap.docs[dIdx]
				c.item = doc.item
				c.docType = doc.meta.docType
				c.hydrated = true
			}
		}
		if c.bestChunkID != "" && c.bestChunk == "" {
			if txt, ok := snap.chunkByID[c.bestChunkID]; ok {
				c.bestChunk = txt
			}
		}
	}
}

func (snap *searchCacheSnapshot) searchUni(
	query string,
	requireAll bool,
	matcher *docFilterMatcher,
	limit int,
	upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64),
) int {
	rawTokens := extractSearchTokens(query)
	if len(rawTokens) == 0 || snap.totalChunks == 0 {
		return 0
	}
	if !requireAll && len(rawTokens) == 1 {
		return 0
	}

	type tokenGroup struct {
		subs []string
	}
	groups := make([]tokenGroup, 0, len(rawTokens))
	for _, rt := range rawTokens {
		subs := tokenizeUnicode61(rt)
		if len(subs) == 0 {
			continue
		}
		if len(subs) > 1 {
			dedup := subs[:0]
			for _, sub := range subs {
				dup := false
				for _, prev := range dedup {
					if prev == sub {
						dup = true
						break
					}
				}
				if !dup {
					dedup = append(dedup, sub)
				}
			}
			subs = dedup
		}
		groups = append(groups, tokenGroup{subs: subs})
	}
	if len(groups) == 0 {
		return 0
	}

	const k1 = 1.2
	const b = 0.75
	N := float64(snap.totalChunks)

	type chunkHit struct {
		chunkIdx int32
		docIdx   int32
		score    float64
		matched  int
	}

	evalGroup := func(subs []string) ([]chunkHit, bool) {
		pls := make([][]memUniPosting, 0, len(subs))
		for _, term := range subs {
			pl := snap.uniPostings[term]
			if len(pl) == 0 {
				return nil, false
			}
			pls = append(pls, pl)
		}
		if len(pls) > 1 {
			sort.Slice(pls, func(i, j int) bool { return len(pls[i]) < len(pls[j]) })
		}
		byChunk := make(map[int32]*chunkHit, min(len(pls[0])*2, 128))
		slab := make([]chunkHit, 0, min(len(pls[0])*2, 128))
		for listIdx, pl := range pls {
			df := float64(len(pl))
			idf := math.Log((N-df+0.5)/(df+0.5) + 1.0)
			for _, p := range pl {
				if listIdx > 0 {
					h, ok := byChunk[p.chunkIdx]
					if !ok {
						continue
					}
					tf := 2.0*float64(p.tfTitle) + 1.5*float64(p.tfTags) + float64(p.tfText)
					dl := float64(snap.chunks[p.chunkIdx].tokenLen)
					h.score += idf * (tf * (k1 + 1.0)) / (tf + k1*(1.0-b+b*dl/snap.avgChunkLen))
					h.matched++
					continue
				}
				if !matcher.matches(&snap.docs[p.docIdx].meta) {
					continue
				}
				tf := 2.0*float64(p.tfTitle) + 1.5*float64(p.tfTags) + float64(p.tfText)
				dl := float64(snap.chunks[p.chunkIdx].tokenLen)
				sc := idf * (tf * (k1 + 1.0)) / (tf + k1*(1.0-b+b*dl/snap.avgChunkLen))
				slab = append(slab, chunkHit{
					chunkIdx: p.chunkIdx,
					docIdx:   p.docIdx,
					score:    sc,
					matched:  1,
				})
				byChunk[p.chunkIdx] = &slab[len(slab)-1]
			}
			if len(slab) == 0 {
				return nil, false
			}
		}
		if len(pls) == 1 {
			return slab, len(slab) > 0
		}
		out := slab[:0]
		for _, h := range slab {
			if h.matched == len(pls) {
				out = append(out, h)
			}
		}
		return out, len(out) > 0
	}

	if requireAll {
		seen := make(map[string]struct{}, len(groups)*2)
		allSubs := make([]string, 0, len(groups)*2)
		for _, g := range groups {
			for _, s := range g.subs {
				if _, ok := seen[s]; !ok {
					seen[s] = struct{}{}
					allSubs = append(allSubs, s)
				}
			}
		}
		qualified, ok := evalGroup(allSubs)
		if !ok {
			return 0
		}
		if len(qualified) > limit {
			sort.Slice(qualified, func(i, j int) bool { return qualified[i].score > qualified[j].score })
			qualified = qualified[:limit]
		}
		for _, h := range qualified {
			doc := &snap.docs[h.docIdx]
			ch := &snap.chunks[h.chunkIdx]
			upsert(doc.meta.docID, doc.meta.docType, doc.meta.kind, doc.meta.pin, doc.meta.createdAt, doc.meta.updatedAt, ch.chunkID, math.Max(0.05, h.score))
		}
		return len(qualified)
	}

	byChunk := make(map[int32]*chunkHit, 64)
	var slab []chunkHit
	for _, g := range groups {
		ghits, ok := evalGroup(g.subs)
		if !ok {
			continue
		}
		for _, h := range ghits {
			if cur, exists := byChunk[h.chunkIdx]; exists {
				cur.score += h.score
			} else {
				slab = append(slab, h)
				byChunk[h.chunkIdx] = &slab[len(slab)-1]
			}
		}
	}
	if len(slab) == 0 {
		return 0
	}
	if len(slab) > limit {
		sort.Slice(slab, func(i, j int) bool { return slab[i].score > slab[j].score })
		slab = slab[:limit]
	}
	for _, h := range slab {
		doc := &snap.docs[h.docIdx]
		ch := &snap.chunks[h.chunkIdx]
		upsert(doc.meta.docID, doc.meta.docType, doc.meta.kind, doc.meta.pin, doc.meta.createdAt, doc.meta.updatedAt, ch.chunkID, math.Max(0.05, h.score))
	}
	return len(slab)
}

func (snap *searchCacheSnapshot) searchTri(
	query string,
	matcher *docFilterMatcher,
	limit int,
	upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64),
) int {
	var longTokens []string
	for _, t := range extractSearchTokens(query) {
		if utf8.RuneCountInString(t) >= 3 {
			longTokens = append(longTokens, strings.ToLower(t))
		}
	}
	if len(longTokens) == 0 || snap.totalChunks == 0 {
		return 0
	}

	triSet := make(map[uint64]struct{}, 16)
	for _, t := range longTokens {
		extractTrigrams(t, triSet)
	}
	if len(triSet) == 0 {
		return 0
	}

	postingLists := make([][]memTriPosting, 0, len(triSet))
	for tri := range triSet {
		pl := snap.triPostings[tri]
		if len(pl) == 0 {
			return 0
		}
		postingLists = append(postingLists, pl)
	}
	sort.Slice(postingLists, func(i, j int) bool {
		return len(postingLists[i]) < len(postingLists[j])
	})

	type triCand struct {
		chunkIdx  int32
		docIdx    int32
		matched   int
		fieldMask uint8
	}
	candsByChunk := make(map[int32]*triCand, len(postingLists[0]))
	candSlab := make([]triCand, 0, len(postingLists[0]))

	for _, p := range postingLists[0] {
		if !matcher.matches(&snap.docs[p.docIdx].meta) {
			continue
		}
		candSlab = append(candSlab, triCand{
			chunkIdx:  p.chunkIdx,
			docIdx:    p.docIdx,
			matched:   1,
			fieldMask: p.fieldMask,
		})
		candsByChunk[p.chunkIdx] = &candSlab[len(candSlab)-1]
	}
	if len(candSlab) == 0 {
		return 0
	}

	for i := 1; i < len(postingLists); i++ {
		for _, p := range postingLists[i] {
			if c, ok := candsByChunk[p.chunkIdx]; ok && c.matched == i {
				c.matched++
				c.fieldMask |= p.fieldMask
			}
		}
	}

	need := len(postingLists)
	type scoredHit struct {
		chunkIdx int32
		docIdx   int32
		score    float64
	}
	hits := make([]scoredHit, 0, min(len(candSlab), limit))
	for _, c := range candSlab {
		if c.matched < need {
			continue
		}
		doc := &snap.docs[c.docIdx]
		ch := &snap.chunks[c.chunkIdx]
		allMatch := true
		score := 0.0
		for _, tok := range longTokens {
			inTitle := strings.Contains(doc.lowerTitle, tok)
			inTags := strings.Contains(doc.lowerTags, tok)
			inText := strings.Contains(ch.lowerText, tok)
			if !inTitle && !inTags && !inText {
				allMatch = false
				break
			}
			if inTitle {
				score += 2.0
			}
			if inTags {
				score += 1.5
			}
			if inText {
				score += 1.0
			}
		}
		if !allMatch {
			continue
		}
		hits = append(hits, scoredHit{
			chunkIdx: c.chunkIdx,
			docIdx:   c.docIdx,
			score:    math.Max(0.05, score) * 0.92,
		})
	}
	if len(hits) == 0 {
		return 0
	}
	if len(hits) > limit {
		sort.Slice(hits, func(i, j int) bool {
			return hits[i].score > hits[j].score
		})
		hits = hits[:limit]
	}
	for _, h := range hits {
		doc := &snap.docs[h.docIdx]
		ch := &snap.chunks[h.chunkIdx]
		upsert(doc.meta.docID, doc.meta.docType, doc.meta.kind, doc.meta.pin, doc.meta.createdAt, doc.meta.updatedAt, ch.chunkID, h.score)
	}
	return len(hits)
}

func (snap *searchCacheSnapshot) searchLike(
	query string,
	matcher *docFilterMatcher,
	limit int,
	upsert func(docID, docType, kind string, pin bool, createdAt, updatedAt, chunkID string, lexScore float64),
) {
	rawTokens := extractSearchTokens(query)
	if len(rawTokens) == 0 {
		return
	}
	lowTokens := make([]string, len(rawTokens))
	for i, t := range rawTokens {
		lowTokens[i] = strings.ToLower(t)
	}
	found := 0
	for i := range snap.docs {
		doc := &snap.docs[i]
		if !matcher.matches(&doc.meta) {
			continue
		}
		matched := true
		score := 0.8
		for _, tok := range lowTokens {
			inTitle := strings.Contains(doc.lowerTitle, tok)
			if !inTitle && !strings.Contains(doc.lowerTags, tok) && !strings.Contains(doc.lowerBody, tok) {
				matched = false
				break
			}
			if inTitle {
				score += 0.6
			}
		}
		if !matched {
			continue
		}
		upsert(doc.meta.docID, doc.meta.docType, doc.meta.kind, doc.meta.pin, doc.meta.createdAt, doc.meta.updatedAt, "", score)
		found++
		if found >= limit {
			break
		}
	}
}
