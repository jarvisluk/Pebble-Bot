package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkR12_FrontmatterBodyStartLine(b *testing.B) {
	body := strings.Repeat("This is a line of markdown body text with CRLF.\r\n", 400)
	doc := "---\r\nid: mem_001\r\nkind: fact\r\ntitle: Performance note\r\ntags:\r\n  - perf\r\n  - go\r\n---\r\n" + body
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		line := frontmatterBodyStartLine(doc)
		if line != 9 {
			b.Fatalf("expected 9, got %d", line)
		}
	}
}

func BenchmarkR12_RankAndRerank(b *testing.B) {
	s := &Store{clock: func() time.Time { return time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC) }}
	s.searchCache = &searchCacheSnapshot{accessCounts: map[string]int{}}
	base := make(map[string]*searchCandidate, 120)
	for i := 0; i < 120; i++ {
		id := fmt.Sprintf("doc-%03d", i)
		s.searchCache.accessCounts[id] = i % 10
		base[id] = &searchCandidate{
			docID:     id,
			hydrated:  true,
			lexScore:  float64(120-i) * 0.1,
			vecScore:  float64(i%30) * 0.03,
			updatedAt: "2026-12-17T00:00:00Z",
			item: Item{
				ID:    id,
				Title: fmt.Sprintf("Memory title %d about go performance", i),
				Text:  fmt.Sprintf("Detailed memory body %d covering allocation reduction and indexing.", i),
			},
		}
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cands := make(map[string]*searchCandidate, len(base))
		for k, v := range base {
			cp := *v
			cands[k] = &cp
		}
		res := s.rankAndRerank(ctx, cands, true, 10)
		if len(res) != 10 {
			b.Fatalf("expected 10, got %d", len(res))
		}
	}
}

func BenchmarkR12_CountsFromMetaCache(b *testing.B) {
	buckets := make([]countBucket, 64)
	for i := range buckets {
		buckets[i] = countBucket{
			docType: DocTypeItem,
			scope:   ScopeBot,
			botID:   fmt.Sprintf("bot-%02d", i%16),
			status:  StatusActive,
			count:   5,
		}
	}
	snap := &metaCacheSnapshot{buckets: buckets}
	opts := SearchOpts{
		Scope:          ScopeAll,
		ExcludedBotIDs: []string{"bot-01", "bot-02"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := countsFromMetaCache(snap, opts)
		if c.Active == 0 {
			b.Fatal("expected non-zero counts")
		}
	}
}
