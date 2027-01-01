package memory

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxSearchCacheDocs = 10000

type SearchCacheStatsSnapshot struct {
	Hits           int64 `json:"hits"`
	Misses         int64 `json:"misses"`
	Rebuilds       int64 `json:"rebuilds"`
	Invalidations  int64 `json:"invalidations"`
	LastRebuildMs  int64 `json:"lastRebuildMs"`
	DocsCached     int   `json:"docsCached"`
	ChunksCached   int   `json:"chunksCached"`
	EstimatedBytes int64 `json:"estimatedBytes"`
	Overflow       bool  `json:"overflow,omitempty"`
}

type searchCacheCounters struct {
	hits          atomic.Int64
	misses        atomic.Int64
	rebuilds      atomic.Int64
	invalidations atomic.Int64
	lastRebuildMs atomic.Int64
}

var searchCacheStatsRegistry sync.Map // map[*Store]*searchCacheCounters

func (s *Store) searchCacheStats() *searchCacheCounters {
	if s == nil {
		return nil
	}
	if v, ok := searchCacheStatsRegistry.Load(s); ok {
		return v.(*searchCacheCounters)
	}
	c := &searchCacheCounters{}
	actual, _ := searchCacheStatsRegistry.LoadOrStore(s, c)
	return actual.(*searchCacheCounters)
}

func (s *Store) SearchCacheStats() SearchCacheStatsSnapshot {
	c := s.searchCacheStats()
	if c == nil {
		return SearchCacheStatsSnapshot{}
	}
	snap := SearchCacheStatsSnapshot{
		Hits:          c.hits.Load(),
		Misses:        c.misses.Load(),
		Rebuilds:      c.rebuilds.Load(),
		Invalidations: c.invalidations.Load(),
		LastRebuildMs: c.lastRebuildMs.Load(),
	}
	s.vecCacheMu.RLock()
	sc := s.searchCache
	snap.Overflow = s.searchCacheOverflow
	s.vecCacheMu.RUnlock()
	if sc != nil {
		snap.DocsCached = len(sc.docs)
		snap.ChunksCached = len(sc.chunks)
		snap.EstimatedBytes = sc.estimatedBytes
	}
	return snap
}

type cachedSearchChunk struct {
	chunkID, text, lowerText string
	docIdx, tokenLen         int32
}
type cachedSearchDoc struct {
	meta                             cachedDocMeta
	item                             Item
	defaultSnippet                   string
	lowerTitle, lowerTags, lowerBody string
	chunkStart, chunkEnd             int32
}
type ngramIndex struct {
	postings map[uint64][]int32
	docLens  []int
}
type memUniPosting struct {
	chunkIdx, docIdx        int32
	tfTitle, tfTags, tfText uint16
}
type memTriPosting struct {
	chunkIdx, docIdx int32
	fieldMask        uint8
}
type searchCacheSnapshot struct {
	docs           []cachedSearchDoc
	docNgrams      []atomic.Pointer[[]uint64]
	ngramOnce      sync.Once
	ngramIdx       *ngramIndex
	chunks         []cachedSearchChunk
	docIdxByID     map[string]int32
	chunkByID      map[string]string
	uniPostings    map[string][]memUniPosting
	triPostings    map[uint64][]memTriPosting
	avgChunkLen    float64
	totalChunks    int
	estimatedBytes int64
	accessMu       sync.RWMutex
	accessCounts   map[string]int
}

func estimateSearchCacheBytes(docs []cachedSearchDoc, chunks []cachedSearchChunk, uniPostings map[string][]memUniPosting, triPostings map[uint64][]memTriPosting) int64 {
	var total int64
	for i := range docs {
		d := &docs[i]
		total += 512 // struct + slice/map metadata overhead
		total += int64(len(d.item.ID) + len(d.item.Path) + len(d.item.Title) + len(d.item.Text) + len(d.item.Why))
		total += int64(len(d.defaultSnippet) + len(d.lowerTitle) + len(d.lowerTags) + len(d.lowerBody))
	}
	for i := range chunks {
		c := &chunks[i]
		total += 96
		total += int64(len(c.chunkID) + len(c.text) + len(c.lowerText))
	}
	for k, pl := range uniPostings {
		total += 64 + int64(len(k)) + int64(len(pl))*16
	}
	for _, pl := range triPostings {
		total += 48 + int64(len(pl))*12
	}
	return total
}

func (snap *searchCacheSnapshot) getDocNgramHashes(docIdx int32) []uint64 {
	if snap == nil || docIdx < 0 || int(docIdx) >= len(snap.docNgrams) {
		return nil
	}
	if ptr := snap.docNgrams[docIdx].Load(); ptr != nil {
		return *ptr
	}
	doc := &snap.docs[docIdx]
	g := textNgramHashesPair(doc.item.Title, doc.item.Text)
	snap.docNgrams[docIdx].Store(&g)
	return g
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
	// Fast path for pure ASCII strings (common case for English/code/identifiers
	// and pre-lowercased FTS index payloads). Zero string copies for already-lowercase tokens.
	isASCII := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			isASCII = false
			break
		}
	}
	if isASCII {
		capHint := len(s)/5 + 1
		if capHint > 4096 {
			capHint = 4096
		}
		out := make([]string, 0, capHint)
		var stackLower [64]byte
		lowerBuf := stackLower[:0]
		start := -1
		hasUpper := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
				if start < 0 {
					start = i
					hasUpper = false
				}
			} else if c >= 'A' && c <= 'Z' {
				if start < 0 {
					start = i
				}
				hasUpper = true
			} else if start >= 0 {
				if !hasUpper {
					out = append(out, s[start:i])
				} else {
					lowerBuf = appendLowerASCII(lowerBuf[:0], s[start:i])
					out = append(out, string(lowerBuf))
				}
				start = -1
			}
		}
		if start >= 0 {
			if !hasUpper {
				out = append(out, s[start:])
			} else {
				lowerBuf = appendLowerASCII(lowerBuf[:0], s[start:])
				out = append(out, string(lowerBuf))
			}
		}
		return out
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
			out, buf = append(out, string(buf)), buf[:0]
		}
	}
	if len(buf) > 0 {
		out = append(out, string(buf))
	}
	return out
}

func toLowerFastASCII(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
	}
	return s
}

func appendLowerASCII(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst
}
func extractTrigrams(s string, dst map[uint64]struct{}) {
	if len(s) < 3 {
		return
	}
	isASCII := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			isASCII = false
			break
		}
	}
	if isASCII {
		b0 := s[0]
		if b0 >= 'A' && b0 <= 'Z' {
			b0 += 'a' - 'A'
		}
		b1 := s[1]
		if b1 >= 'A' && b1 <= 'Z' {
			b1 += 'a' - 'A'
		}
		for i := 2; i < len(s); i++ {
			b2 := s[i]
			if b2 >= 'A' && b2 <= 'Z' {
				b2 += 'a' - 'A'
			}
			dst[(uint64(b0)<<42)|(uint64(b1)<<21)|uint64(b2)] = struct{}{}
			b0, b1 = b1, b2
		}
		return
	}
	var r0, r1 rune
	n := 0
	for _, r := range s {
		if r = unicode.ToLower(r); n >= 2 {
			dst[packTrigram(r0, r1, r)] = struct{}{}
		}
		r0, r1 = r1, r
		n++
	}
}

func extractTrigramsMask(s string, dst map[uint64]uint8, mask uint8) {
	if len(s) < 3 {
		return
	}
	isASCII := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			isASCII = false
			break
		}
	}
	if isASCII {
		b0 := s[0]
		if b0 >= 'A' && b0 <= 'Z' {
			b0 += 'a' - 'A'
		}
		b1 := s[1]
		if b1 >= 'A' && b1 <= 'Z' {
			b1 += 'a' - 'A'
		}
		for i := 2; i < len(s); i++ {
			b2 := s[i]
			if b2 >= 'A' && b2 <= 'Z' {
				b2 += 'a' - 'A'
			}
			dst[(uint64(b0)<<42)|(uint64(b1)<<21)|uint64(b2)] |= mask
			b0, b1 = b1, b2
		}
		return
	}
	var r0, r1 rune
	n := 0
	for _, r := range s {
		if r = unicode.ToLower(r); n >= 2 {
			dst[packTrigram(r0, r1, r)] |= mask
		}
		r0, r1 = r1, r
		n++
	}
}
type searchCacheFlight struct {
	done     chan struct{}
	gen      uint64
	snap     *searchCacheSnapshot
	overflow bool
	err      error
}

var searchCacheLoadFn func(ctx context.Context, s *Store) (*searchCacheSnapshot, bool, error)

func (s *Store) getOrLoadSearchCache(ctx context.Context) (*searchCacheSnapshot, error) {
	if s == nil || s.readerDB() == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	stats := s.searchCacheStats()
	s.vecCacheMu.RLock()
	if s.searchCache != nil {
		snap := s.searchCache
		s.vecCacheMu.RUnlock()
		stats.hits.Add(1)
		return snap, nil
	}
	if s.searchCacheOverflow {
		s.vecCacheMu.RUnlock()
		stats.misses.Add(1)
		return nil, nil
	}
	s.vecCacheMu.RUnlock()
	s.vecCacheMu.Lock()
	if s.searchCache != nil {
		snap := s.searchCache
		s.vecCacheMu.Unlock()
		stats.hits.Add(1)
		return snap, nil
	}
	if s.searchCacheOverflow {
		s.vecCacheMu.Unlock()
		stats.misses.Add(1)
		return nil, nil
	}
	if f := s.searchCacheFlight; f != nil {
		s.vecCacheMu.Unlock()
		stats.misses.Add(1)
		select {
		case <-f.done:
			return f.snap, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	gen := s.searchCacheGen
	f := &searchCacheFlight{done: make(chan struct{})}
	s.searchCacheFlight = f
	s.vecCacheMu.Unlock()
	stats.misses.Add(1)

	// Acquire bgMu only after releasing vecCacheMu so lock ordering never nests with Close().
	s.bgMu.Lock()
	if s.closed {
		s.bgMu.Unlock()
		s.vecCacheMu.Lock()
		if s.searchCacheFlight == f {
			s.searchCacheFlight = nil
		}
		s.vecCacheMu.Unlock()
		close(f.done)
		return nil, nil
	}
	zzIf(s.bgCtx == nil, func() { s.bgCtx, s.bgCancel = context.WithCancel(context.Background()) })
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.WithoutCancel(ctx)
	}
	s.bgWG.Add(1)
	s.bgMu.Unlock()

	loadCtx, loadCancel := context.WithTimeout(baseCtx, 15*time.Second)
	loader := searchCacheLoadFn
	go func() {
		defer s.bgWG.Done()
		defer loadCancel()
		finished := false
		defer func() {
			if r := recover(); r != nil {
				s.vecCacheMu.Lock()
				if s.searchCacheFlight == f {
					s.searchCacheFlight = nil
				}
				s.vecCacheMu.Unlock()
				f.err = fmt.Errorf("search cache rebuild panic: %v", r)
				close(f.done)
				return
			}
			if !finished {
				s.vecCacheMu.Lock()
				if s.searchCacheFlight == f {
					s.searchCacheFlight = nil
				}
				s.vecCacheMu.Unlock()
				close(f.done)
			}
		}()

		t0 := time.Now()
		var (
			snap     *searchCacheSnapshot
			overflow bool
			err      error
		)
		if loader != nil {
			snap, overflow, err = loader(loadCtx, s)
		} else {
			snap, overflow, err = s.loadSearchCacheFromDB(loadCtx)
		}
		if err == nil {
			stats.rebuilds.Add(1)
			stats.lastRebuildMs.Store(time.Since(t0).Milliseconds())
		}
		s.vecCacheMu.Lock()
		if s.searchCacheFlight == f {
			s.searchCacheFlight = nil
		}
		sameGen := s.searchCacheGen == gen
		if err == nil && sameGen {
			if overflow {
				s.searchCacheOverflow = true
			} else {
				s.searchCache = snap
			}
		}
		if err == nil && !overflow && sameGen {
			f.snap = snap
		}
		f.err = err
		s.vecCacheMu.Unlock()
		finished = true
		close(f.done)
	}()

	select {
	case <-f.done:
		return f.snap, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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
	rows, err := rdb.QueryContext(
		ctx,
		`
		SELECT `+docSelectCols+`
		FROM memory_docs
		ORDER BY updated_at DESC, doc_id ASC
	`,
	)
	if err != nil {
		return nil, false, err
	}
	docs, docIdxByID := make([]cachedSearchDoc, 0, docCount), make(map[string]int32, docCount)
	for rows.Next() {
		it, docType, scanErr := itemFromDocRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, false, scanErr
		}
		var normTags []string
		if len(it.Tags) > 0 {
			normTags = make([]string, 0, len(it.Tags))
			for _, t := range it.Tags {
				if nt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")); nt != "" {
					normTags = append(normTags, nt)
				}
			}
		}
		idx := int32(len(docs))
		recTime, hasRecTime := parseRecencyTime(it.UpdatedAt, it.CreatedAt)
		docIdxByID[it.ID], docs = idx, append(docs, cachedSearchDoc{
			meta:           cachedDocMeta{docID: it.ID, docType: docType, scope: it.Scope, botID: it.BotID, projectID: it.ProjectID, kind: it.Kind, status: it.Status, pin: it.Pin, createdAt: it.CreatedAt, updatedAt: it.UpdatedAt, recencyTime: recTime, hasRecencyTime: hasRecTime, tags: normTags},
			item:           it,
			defaultSnippet: buildSnippet(it.Text, "", 240),
			lowerTitle:     toLowerFastASCII(it.Title),
			lowerTags:      toLowerFastASCII(strings.Join(it.Tags, " ")),
			lowerBody:      toLowerFastASCII(it.Text),
		})
	}
	rowsErr := rows.Err()
	if _ = rows.Close(); rowsErr != nil {
		return nil, false, rowsErr
	}
	chRows, err := rdb.QueryContext(
		ctx,
		`
		SELECT chunk_id, doc_id, chunk_index, heading, text
		FROM memory_chunks
		ORDER BY doc_id, chunk_index ASC
	`,
	)
	if err != nil {
		return nil, false, err
	}
	type rawChunk struct {
		chunkID       string
		docIdx        int32
		chunkIndex    int
		heading, text string
	}
	rawByDoc, totalRawChunks := make([][]rawChunk, len(docs)), 0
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
		rawByDoc[dIdx] = append(rawByDoc[dIdx], rawChunk{chunkID: cid, docIdx: dIdx, chunkIndex: cIdx, heading: heading, text: text})
		totalRawChunks++
	}
	chErr := chRows.Err()
	if _ = chRows.Close(); chErr != nil {
		return nil, false, chErr
	}
	chunks, chunkByID, uniPostings, triPostings := make([]cachedSearchChunk, 0, totalRawChunks), make(map[string]string, totalRawChunks), make(map[string][]memUniPosting, totalRawChunks*8), make(map[uint64][]memTriPosting, totalRawChunks*16)
	var totalTokens int64
	titleTri, tagsTri, allTri := make(map[uint64]struct{}, 32), make(map[uint64]struct{}, 32), make(map[uint64]uint8, 256)
	type tfAcc struct {
		title, tags, text uint16
	}
	tfMap := make(map[string]tfAcc, 128)
	for dIdx := range docs {
		doc := &docs[dIdx]
		doc.chunkStart = int32(len(chunks))
		titleToks, tagsToks := tokenizeUnicode61(doc.lowerTitle), tokenizeUnicode61(doc.lowerTags)
		clear(titleTri)
		clear(tagsTri)
		extractTrigrams(doc.lowerTitle, titleTri)
		extractTrigrams(doc.lowerTags, tagsTri)
		for _, rc := range rawByDoc[dIdx] {
			ftsText := rc.text
			zzSet(rc.heading != "" && !strings.Contains(ftsText, rc.heading), &ftsText, rc.heading+"\n"+ftsText)
			if doc.item.Why != "" && rc.chunkIndex == 0 {
				ftsText += "\n" + doc.item.Why
			}
			lowerFTSText := toLowerFastASCII(ftsText)
			textToks, cIdx := tokenizeUnicode61(lowerFTSText), int32(len(chunks))
			tokLen := int32(len(titleToks) + len(tagsToks) + len(textToks))
			totalTokens += int64(tokLen)
			chunks, chunkByID[rc.chunkID] = append(chunks, cachedSearchChunk{chunkID: rc.chunkID, text: rc.text, lowerText: lowerFTSText, docIdx: int32(dIdx), tokenLen: tokLen}), rc.text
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
				uniPostings[tok] = append(uniPostings[tok], memUniPosting{chunkIdx: cIdx, docIdx: int32(dIdx), tfTitle: acc.title, tfTags: acc.tags, tfText: acc.text})
			}
			clear(allTri)
			extractTrigramsMask(lowerFTSText, allTri, 4)
			for tri := range titleTri {
				allTri[tri] |= 1
			}
			for tri := range tagsTri {
				allTri[tri] |= 2
			}
			for tri, mask := range allTri {
				triPostings[tri] = append(triPostings[tri], memTriPosting{chunkIdx: cIdx, docIdx: int32(dIdx), fieldMask: mask})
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
	estBytes := estimateSearchCacheBytes(docs, chunks, uniPostings, triPostings)
	return &searchCacheSnapshot{docs: docs, docNgrams: make([]atomic.Pointer[[]uint64], len(docs)), chunks: chunks, docIdxByID: docIdxByID, chunkByID: chunkByID, uniPostings: uniPostings, triPostings: triPostings, avgChunkLen: avgLen, totalChunks: len(chunks), estimatedBytes: estBytes, accessCounts: accessCounts}, false, nil
}
func (snap *searchCacheSnapshot) getNgramIndex() *ngramIndex {
	snap.ngramOnce.Do(func() {
		postings := make(map[uint64][]int32, len(snap.docs)*8)
		docLens := make([]int, len(snap.docs))
		for i := range snap.docs {
			m := &snap.docs[i].meta
			if m.docType != DocTypeItem || m.status != StatusActive {
				continue
			}
			hashes := snap.getDocNgramHashes(int32(i))
			docLens[i] = len(hashes)
			for _, h := range hashes {
				postings[h] = append(postings[h], int32(i))
			}
		}
		snap.ngramIdx = &ngramIndex{postings: postings, docLens: docLens}
	})
	return snap.ngramIdx
}
func (snap *searchCacheSnapshot) browseDocs(opts SearchOpts) []Item {
	matcher := newDocFilterMatcher(opts)
	out := make([]Item, 0, min(opts.Limit, len(snap.docs)))
	appendMatching := func(wantPin bool) {
		for i := range snap.docs {
			if len(out) >= opts.Limit {
				return
			}
			doc := &snap.docs[i]
			if doc.meta.pin != wantPin || !matcher.matches(&doc.meta) {
				continue
			}
			it := doc.item
			it.Snippet = doc.defaultSnippet
			if opts.Compact {
				it.Text = ""
			}
			out = append(out, it)
		}
	}
	appendMatching(true)
	if len(out) < opts.Limit {
		appendMatching(false)
	}
	return out
}
func matchesSimilarScope(m *cachedDocMeta, scope, botID, projectID string) bool {
	if m.scope != scope {
		return false
	}
	if scope == ScopeBot && m.botID != botID {
		return false
	}
	if scope == ScopeProject && m.projectID != projectID {
		return false
	}
	return true
}
func (snap *searchCacheSnapshot) findSimilar(scope, botID, projectID string, targetHashes []uint64, limit int) []Item {
	idx := snap.getNgramIndex()
	maxDocIdx := len(snap.docs) - 1
	if len(snap.docs) > 200 {
		matched := 0
		maxDocIdx = -1
		for i := range snap.docs {
			m := &snap.docs[i].meta
			if m.docType != DocTypeItem || m.status != StatusActive || !matchesSimilarScope(m, scope, botID, projectID) {
				continue
			}
			maxDocIdx = i
			matched++
			if matched >= 200 {
				break
			}
		}
		if maxDocIdx < 0 {
			return nil
		}
	}
	type scored struct {
		item Item
		sim  float64
	}
	var hits []scored
	tLen := len(targetHashes)
	evalHit := func(dIdx int32, inter int) {
		union := tLen + idx.docLens[dIdx] - inter
		if union <= 0 {
			return
		}
		if sim := float64(inter) / float64(union); sim >= 0.45 {
			it := snap.docs[dIdx].item
			it.Score = math.Round(sim*1000) / 1000
			it.Snippet = buildSnippet(it.Text, "", 200)
			hits = append(hits, scored{item: it, sim: sim})
		}
	}
	if maxDocIdx < 256 {
		var counts [256]uint16
		var touched [256]int32
		nTouched := 0
		for _, h := range targetHashes {
			for _, dIdx := range idx.postings[h] {
				if int(dIdx) > maxDocIdx {
					break
				}
				if !matchesSimilarScope(&snap.docs[dIdx].meta, scope, botID, projectID) {
					continue
				}
				if counts[dIdx] == 0 {
					touched[nTouched] = dIdx
					nTouched++
				}
				counts[dIdx]++
			}
		}
		for i := range nTouched {
			dIdx := touched[i]
			evalHit(dIdx, int(counts[dIdx]))
		}
	} else {
		counts := make(map[int32]int, 32)
		for _, h := range targetHashes {
			for _, dIdx := range idx.postings[h] {
				if int(dIdx) > maxDocIdx {
					break
				}
				if !matchesSimilarScope(&snap.docs[dIdx].meta, scope, botID, projectID) {
					continue
				}
				counts[dIdx]++
			}
		}
		for dIdx, inter := range counts {
			evalHit(dIdx, inter)
		}
	}
	if len(hits) == 0 {
		return nil
	}
	slices.SortFunc(hits, func(a, b scored) int { return cmp.Compare(b.sim, a.sim) })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Item, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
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
func (snap *searchCacheSnapshot) bumpAccessCountDeltas(deltas map[string]int) {
	if snap == nil || len(deltas) == 0 {
		return
	}
	snap.accessMu.Lock()
	for id, delta := range deltas {
		if delta > 0 {
			snap.accessCounts[id] += delta
		}
	}
	snap.accessMu.Unlock()
}
func (snap *searchCacheSnapshot) fillAccessCounts(cands map[string]*searchCandidate) {
	if snap == nil || len(cands) == 0 {
		return
	}
	snap.accessMu.RLock()
	for id, c := range cands {
		if cnt, ok := snap.accessCounts[id]; ok {
			c.accessCount = cnt
		}
	}
	snap.accessMu.RUnlock()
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
				c.item, c.docType, c.hydrated = doc.item, doc.meta.docType, true
			}
		}
		if c.bestChunkID != "" && c.bestChunk == "" {
			if txt, ok := snap.chunkByID[c.bestChunkID]; ok {
				c.bestChunk = txt
			}
		}
	}
}
type uniChunkHit struct {
	chunkIdx, docIdx int32
	score            float64
	matched          int
}

type searchUniScratch struct {
	slab      []uniChunkHit
	byChunk   map[int32]int32
	orSlab    []uniChunkHit
	orByChunk map[int32]int32
}

var searchUniScratchPool = sync.Pool{
	New: func() any {
		return &searchUniScratch{
			slab:      make([]uniChunkHit, 0, 128),
			byChunk:   make(map[int32]int32, 128),
			orSlab:    make([]uniChunkHit, 0, 64),
			orByChunk: make(map[int32]int32, 64),
		}
	},
}

func (snap *searchCacheSnapshot) searchUni(query string, requireAll bool, matcher *docFilterMatcher, limit int, upsert func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64)) int {
	rawTokens := extractSearchTokens(query)
	if len(rawTokens) == 0 || snap.totalChunks == 0 || !requireAll && len(rawTokens) == 1 {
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
	sc := searchUniScratchPool.Get().(*searchUniScratch)
	defer func() {
		if cap(sc.slab) > 4096 {
			sc.slab = make([]uniChunkHit, 0, 128)
		} else {
			sc.slab = sc.slab[:0]
		}
		if len(sc.byChunk) > 1024 {
			sc.byChunk = make(map[int32]int32, 128)
		} else {
			clear(sc.byChunk)
		}
		if cap(sc.orSlab) > 4096 {
			sc.orSlab = make([]uniChunkHit, 0, 64)
		} else {
			sc.orSlab = sc.orSlab[:0]
		}
		if len(sc.orByChunk) > 1024 {
			sc.orByChunk = make(map[int32]int32, 64)
		} else {
			clear(sc.orByChunk)
		}
		searchUniScratchPool.Put(sc)
	}()
	evalGroup := func(subs []string) ([]uniChunkHit, bool) {
		if len(subs) == 1 {
			pl := snap.uniPostings[subs[0]]
			if len(pl) == 0 {
				return nil, false
			}
			df := float64(len(pl))
			idf := math.Log((N-df+0.5)/(df+0.5) + 1.0)
			slab := sc.slab[:0]
			for _, p := range pl {
				if !matcher.matches(&snap.docs[p.docIdx].meta) {
					continue
				}
				tf, dl := 2.0*float64(p.tfTitle)+1.5*float64(p.tfTags)+float64(p.tfText), float64(snap.chunks[p.chunkIdx].tokenLen)
				scVal := idf * (tf * (k1 + 1.0)) / (tf + k1*(1.0-b+b*dl/snap.avgChunkLen))
				slab = append(slab, uniChunkHit{chunkIdx: p.chunkIdx, docIdx: p.docIdx, score: scVal, matched: 1})
			}
			sc.slab = slab
			return slab, len(slab) > 0
		}
		pls := make([][]memUniPosting, 0, len(subs))
		for _, term := range subs {
			pl := snap.uniPostings[term]
			if len(pl) == 0 {
				return nil, false
			}
			pls = append(pls, pl)
		}
		slices.SortFunc(pls, func(a, b []memUniPosting) int { return cmp.Compare(len(a), len(b)) })
		clear(sc.byChunk)
		byChunk, slab := sc.byChunk, sc.slab[:0]
		for listIdx, pl := range pls {
			df := float64(len(pl))
			idf := math.Log((N-df+0.5)/(df+0.5) + 1.0)
			for _, p := range pl {
				if listIdx > 0 {
					idx, ok := byChunk[p.chunkIdx]
					if !ok {
						continue
					}
					h := &slab[idx]
					tf, dl := 2.0*float64(p.tfTitle)+1.5*float64(p.tfTags)+float64(p.tfText), float64(snap.chunks[p.chunkIdx].tokenLen)
					h.score += idf * (tf * (k1 + 1.0)) / (tf + k1*(1.0-b+b*dl/snap.avgChunkLen))
					h.matched++
					continue
				}
				if !matcher.matches(&snap.docs[p.docIdx].meta) {
					continue
				}
				tf, dl := 2.0*float64(p.tfTitle)+1.5*float64(p.tfTags)+float64(p.tfText), float64(snap.chunks[p.chunkIdx].tokenLen)
				scVal := idf * (tf * (k1 + 1.0)) / (tf + k1*(1.0-b+b*dl/snap.avgChunkLen))
				byChunk[p.chunkIdx] = int32(len(slab))
				slab = append(slab, uniChunkHit{chunkIdx: p.chunkIdx, docIdx: p.docIdx, score: scVal, matched: 1})
			}
			if len(slab) == 0 {
				sc.slab = slab
				return nil, false
			}
		}
		out := slab[:0]
		for _, h := range slab {
			if h.matched == len(pls) {
				out = append(out, h)
			}
		}
		sc.slab = out
		return out, len(out) > 0
	}
	if requireAll {
		var allSubs []string
		if len(groups) == 1 {
			allSubs = groups[0].subs
		} else {
			seen := make(map[string]struct{}, len(groups)*2)
			allSubs = make([]string, 0, len(groups)*2)
			for _, g := range groups {
				for _, s := range g.subs {
					if _, ok := seen[s]; !ok {
						seen[s], allSubs = struct{}{}, append(allSubs, s)
					}
				}
			}
		}
		qualified, ok := evalGroup(allSubs)
		if !ok {
			return 0
		}
		if len(qualified) > limit {
			slices.SortFunc(qualified, func(a, b uniChunkHit) int { return cmp.Compare(b.score, a.score) })
			qualified = qualified[:limit]
		}
		for _, h := range qualified {
			doc, ch := &snap.docs[h.docIdx], &snap.chunks[h.chunkIdx]
			upsert(h.docIdx, &doc.meta, ch.chunkID, math.Max(0.05, h.score))
		}
		return len(qualified)
	}
	clear(sc.orByChunk)
	byChunk, slab := sc.orByChunk, sc.orSlab[:0]
	for _, g := range groups {
		ghits, ok := evalGroup(g.subs)
		if !ok {
			continue
		}
		for _, h := range ghits {
			if idx, exists := byChunk[h.chunkIdx]; exists {
				slab[idx].score += h.score
			} else {
				byChunk[h.chunkIdx] = int32(len(slab))
				slab = append(slab, h)
			}
		}
	}
	if len(slab) == 0 {
		return 0
	}
	if len(slab) > limit {
		slices.SortFunc(slab, func(a, b uniChunkHit) int { return cmp.Compare(b.score, a.score) })
		slab = slab[:limit]
	}
	for _, h := range slab {
		doc, ch := &snap.docs[h.docIdx], &snap.chunks[h.chunkIdx]
		upsert(h.docIdx, &doc.meta, ch.chunkID, math.Max(0.05, h.score))
	}
	return len(slab)
}
func (snap *searchCacheSnapshot) searchTri(query string, matcher *docFilterMatcher, limit int, upsert func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64)) int {
	var longTokens []string
	for _, t := range extractSearchTokens(query) {
		if utf8.RuneCountInString(t) >= 3 {
			longTokens = append(longTokens, toLowerFastASCII(t))
		}
	}
	if len(longTokens) == 0 || snap.totalChunks == 0 {
		return 0
	}
	scTri := searchTriScratchPool.Get().(*searchTriScratch)
	defer func() {
		if len(scTri.triSet) > 256 {
			scTri.triSet = make(map[uint64]struct{}, 16)
		} else {
			clear(scTri.triSet)
		}
		if cap(scTri.postingLists) > 256 {
			scTri.postingLists = make([][]memTriPosting, 0, 16)
		} else {
			clear(scTri.postingLists)
			scTri.postingLists = scTri.postingLists[:0]
		}
		if len(scTri.candsByChunk) > 1024 {
			scTri.candsByChunk = make(map[int32]int32, 64)
		} else {
			clear(scTri.candsByChunk)
		}
		if cap(scTri.candSlab) > 4096 {
			scTri.candSlab = make([]triCandEntry, 0, 64)
		} else {
			scTri.candSlab = scTri.candSlab[:0]
		}
		searchTriScratchPool.Put(scTri)
	}()
	triSet := scTri.triSet
	for _, t := range longTokens {
		extractTrigrams(t, triSet)
	}
	if len(triSet) == 0 {
		return 0
	}
	postingLists := scTri.postingLists[:0]
	for tri := range triSet {
		pl := snap.triPostings[tri]
		if len(pl) == 0 {
			return 0
		}
		postingLists = append(postingLists, pl)
	}
	scTri.postingLists = postingLists
	type scoredHit struct {
		chunkIdx, docIdx int32
		score            float64
	}
	evalTriCand := func(chunkIdx, docIdx int32, fieldMask uint8) (scoredHit, bool) {
		doc, ch, score := &snap.docs[docIdx], &snap.chunks[chunkIdx], 0.0
		for _, tok := range longTokens {
			inTitle := (fieldMask&1) != 0 && strings.Contains(doc.lowerTitle, tok)
			inTags := (fieldMask&2) != 0 && strings.Contains(doc.lowerTags, tok)
			inText := (fieldMask&4) != 0 && strings.Contains(ch.lowerText, tok)
			if !inTitle && !inTags && !inText {
				return scoredHit{}, false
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
		return scoredHit{chunkIdx: chunkIdx, docIdx: docIdx, score: math.Max(0.05, score) * 0.92}, true
	}
	var hits []scoredHit
	if len(postingLists) == 1 {
		pl := postingLists[0]
		hits = make([]scoredHit, 0, min(len(pl), limit))
		for _, p := range pl {
			if !matcher.matches(&snap.docs[p.docIdx].meta) {
				continue
			}
			if hit, ok := evalTriCand(p.chunkIdx, p.docIdx, p.fieldMask); ok {
				hits = append(hits, hit)
			}
		}
	} else {
		slices.SortFunc(postingLists, func(a, b []memTriPosting) int { return cmp.Compare(len(a), len(b)) })
		type triCand struct {
			chunkIdx, docIdx int32
			matched          int
			fieldMask        uint8
		}
		clear(scTri.candsByChunk)
		candsByChunk, candSlab := scTri.candsByChunk, scTri.candSlab[:0]
		for _, p := range postingLists[0] {
			if !matcher.matches(&snap.docs[p.docIdx].meta) {
				continue
			}
			candsByChunk[p.chunkIdx] = int32(len(candSlab))
			candSlab = append(candSlab, triCandEntry{chunkIdx: p.chunkIdx, docIdx: p.docIdx, matched: 1, fieldMask: p.fieldMask})
		}
		scTri.candSlab = candSlab
		if len(candSlab) == 0 {
			return 0
		}
		for i := 1; i < len(postingLists); i++ {
			for _, p := range postingLists[i] {
				if idx, ok := candsByChunk[p.chunkIdx]; ok && candSlab[idx].matched == i {
					candSlab[idx].matched++
					candSlab[idx].fieldMask |= p.fieldMask
				}
			}
		}
		need := len(postingLists)
		hits = make([]scoredHit, 0, min(len(candSlab), limit))
		for _, c := range candSlab {
			if c.matched < need {
				continue
			}
			if hit, ok := evalTriCand(c.chunkIdx, c.docIdx, c.fieldMask); ok {
				hits = append(hits, hit)
			}
		}
	}
	if len(hits) == 0 {
		return 0
	}
	if len(hits) > limit {
		slices.SortFunc(hits, func(a, b scoredHit) int { return cmp.Compare(b.score, a.score) })
		hits = hits[:limit]
	}
	for _, h := range hits {
		doc, ch := &snap.docs[h.docIdx], &snap.chunks[h.chunkIdx]
		upsert(h.docIdx, &doc.meta, ch.chunkID, h.score)
	}
	return len(hits)
}

type triCandEntry struct {
	chunkIdx, docIdx int32
	matched          int
	fieldMask        uint8
}

type searchTriScratch struct {
	triSet       map[uint64]struct{}
	postingLists [][]memTriPosting
	candsByChunk map[int32]int32
	candSlab     []triCandEntry
}

var searchTriScratchPool = sync.Pool{
	New: func() any {
		return &searchTriScratch{
			triSet:       make(map[uint64]struct{}, 16),
			postingLists: make([][]memTriPosting, 0, 16),
			candsByChunk: make(map[int32]int32, 64),
			candSlab:     make([]triCandEntry, 0, 64),
		}
	},
}
func (snap *searchCacheSnapshot) searchLike(query string, matcher *docFilterMatcher, limit int, upsert func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64)) {
	rawTokens := extractSearchTokens(query)
	if len(rawTokens) == 0 {
		return
	}
	lowTokens := make([]string, len(rawTokens))
	for i, t := range rawTokens {
		lowTokens[i] = toLowerFastASCII(t)
	}
	found := 0
	for i := range snap.docs {
		doc := &snap.docs[i]
		if !matcher.matches(&doc.meta) {
			continue
		}
		matched, score := true, 0.8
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
		upsert(int32(i), &doc.meta, "", score)
		found++
		if found >= limit {
			break
		}
	}
}
