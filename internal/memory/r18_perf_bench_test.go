package memory

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

func baselineSearchTriR18(snap *searchCacheSnapshot, query string, matcher *docFilterMatcher, limit int, upsert func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64)) int {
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
	sort.Slice(postingLists, func(i, j int) bool { return len(postingLists[i]) < len(postingLists[j]) })
	type triCand struct {
		chunkIdx, docIdx int32
		matched          int
		fieldMask        uint8
	}
	candsByChunk, candSlab := make(map[int32]int32, len(postingLists[0])), make([]triCand, 0, len(postingLists[0]))
	for _, p := range postingLists[0] {
		if !matcher.matches(&snap.docs[p.docIdx].meta) {
			continue
		}
		candsByChunk[p.chunkIdx] = int32(len(candSlab))
		candSlab = append(candSlab, triCand{chunkIdx: p.chunkIdx, docIdx: p.docIdx, matched: 1, fieldMask: p.fieldMask})
	}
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
	type scoredHit struct {
		chunkIdx, docIdx int32
		score            float64
	}
	hits := make([]scoredHit, 0, min(len(candSlab), limit))
	for _, c := range candSlab {
		if c.matched < need {
			continue
		}
		doc, ch, allMatch, score := &snap.docs[c.docIdx], &snap.chunks[c.chunkIdx], true, 0.0
		for _, tok := range longTokens {
			inTitle := (c.fieldMask&1) != 0 && strings.Contains(doc.lowerTitle, tok)
			inTags := (c.fieldMask&2) != 0 && strings.Contains(doc.lowerTags, tok)
			inText := (c.fieldMask&4) != 0 && strings.Contains(ch.lowerText, tok)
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
		hits = append(hits, scoredHit{chunkIdx: c.chunkIdx, docIdx: c.docIdx, score: math.Max(0.05, score) * 0.92})
	}
	if len(hits) == 0 {
		return 0
	}
	if len(hits) > limit {
		sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
		hits = hits[:limit]
	}
	for _, h := range hits {
		doc, ch := &snap.docs[h.docIdx], &snap.chunks[h.chunkIdx]
		upsert(h.docIdx, &doc.meta, ch.chunkID, h.score)
	}
	return len(hits)
}

func buildR18TriBenchSnap(n int) *searchCacheSnapshot {
	docs := make([]cachedSearchDoc, n)
	chunks := make([]cachedSearchChunk, n)
	triPostings := make(map[uint64][]memTriPosting, 128)
	triSet := make(map[uint64]struct{}, 16)
	for i := 0; i < n; i++ {
		title := fmt.Sprintf("gpu cluster note %d", i)
		text := fmt.Sprintf("deployment guide for api service %d", i)
		docs[i] = cachedSearchDoc{
			meta:       cachedDocMeta{docID: fmt.Sprintf("d%d", i), scope: ScopeGlobal, docType: DocTypeItem, status: StatusActive},
			lowerTitle: title,
			lowerBody:  text,
		}
		chunks[i] = cachedSearchChunk{chunkID: fmt.Sprintf("c%d", i), text: text, lowerText: text, docIdx: int32(i)}
		clear(triSet)
		extractTrigrams(title, triSet)
		for tri := range triSet {
			triPostings[tri] = append(triPostings[tri], memTriPosting{chunkIdx: int32(i), docIdx: int32(i), fieldMask: 1})
		}
		clear(triSet)
		extractTrigrams(text, triSet)
		for tri := range triSet {
			triPostings[tri] = append(triPostings[tri], memTriPosting{chunkIdx: int32(i), docIdx: int32(i), fieldMask: 4})
		}
	}
	return &searchCacheSnapshot{docs: docs, chunks: chunks, triPostings: triPostings, totalChunks: n}
}

func TestR18SearchTriParity(t *testing.T) {
	snap := buildR18TriBenchSnap(100)
	matcher := newDocFilterMatcher(SearchOpts{Scope: ScopeGlobal})
	var baseCount, optCount int
	baseN := baselineSearchTriR18(snap, "gpu", &matcher, 20, func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64) {
		baseCount++
	})
	optN := snap.searchTri("gpu", &matcher, 20, func(docIdx int32, doc *cachedDocMeta, chunkID string, lexScore float64) {
		optCount++
	})
	if baseN != optN || baseCount != optCount || optN == 0 {
		t.Fatalf("parity mismatch: base=(%d,%d) opt=(%d,%d)", baseN, baseCount, optN, optCount)
	}
}

func BenchmarkR18SearchTriSingleTrigram(b *testing.B) {
	snap := buildR18TriBenchSnap(500)
	matcher := newDocFilterMatcher(SearchOpts{Scope: ScopeGlobal})

	b.Run("Baseline_MapAndSlab", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			n := baselineSearchTriR18(snap, "gpu", &matcher, 30, func(int32, *cachedDocMeta, string, float64) {})
			if n == 0 {
				b.Fatal("expected hits")
			}
		}
	})
	b.Run("Optimized_SingleTrigramDirect", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			n := snap.searchTri("gpu", &matcher, 30, func(int32, *cachedDocMeta, string, float64) {})
			if n == 0 {
				b.Fatal("expected hits")
			}
		}
	})
}
