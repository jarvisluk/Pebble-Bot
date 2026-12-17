package memory

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func BenchmarkR7TokenizeUnicode61ASCII(b *testing.B) {
	text := "configured sqlite wal mode and mmap_size for memory_docs indexing pipeline with 10000 cached chunks and bm25 scoring"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		toks := tokenizeUnicode61(text)
		if len(toks) == 0 {
			b.Fatal("expected tokens")
		}
	}
}

func BenchmarkR7NormalizeForFingerprint(b *testing.B) {
	text := "Pebble Bot-Hub: Configure SQLite WAL Mode, EventLog Sync & Memory Indexing Pipeline (2026-12-18)"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		norm := normalizeForFingerprint(text)
		if norm == "" {
			b.Fatal("expected non-empty")
		}
	}
}

func BenchmarkR7RankAndRerankMMR(b *testing.B) {
	s := &Store{}
	baseCands := make([]searchCandidate, 60)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for i := range baseCands {
		txt := fmt.Sprintf("Memory document %d about pebble architecture sqlite wal indexing routine scheduler cluster mesh sync performance optimization pass %d", i, i%7)
		hashes := textNgramHashes(txt)
		baseCands[i] = searchCandidate{
			docID:          fmt.Sprintf("doc-%03d", i),
			docType:        DocTypeItem,
			kind:           KindFact,
			updatedAt:      now.Format(time.RFC3339),
			recencyTime:    now,
			hasRecencyTime: true,
			lexScore:       float64(60-i) * 0.25,
			ngramHashes:    hashes,
			hasNgramHashes: true,
			cacheDocIdx:    -1,
		}
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cands := make(map[string]*searchCandidate, len(baseCands))
		for j := range baseCands {
			cp := baseCands[j]
			cands[cp.docID] = &cp
		}
		ranked := s.rankAndRerank(ctx, cands, false, 30)
		if len(ranked) != 30 {
			b.Fatalf("expected 30 ranked, got %d", len(ranked))
		}
	}
}

func TestR7TokenizeAndNormalizeEquivalence(t *testing.T) {
	got := tokenizeUnicode61("Hello_World 123, foo-BAR!")
	want := []string{"hello_world", "123", "foo", "bar"}
	if len(got) != len(want) {
		t.Fatalf("tokenize ASCII got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// Non-ASCII diacritic folding path
	uni := tokenizeUnicode61("Café naïve 日本語")
	if len(uni) != 3 || uni[0] != "cafe" || uni[1] != "naive" || uni[2] != "日本語" {
		t.Errorf("tokenize Unicode got %v", uni)
	}
	if norm := normalizeForFingerprint("  ...Hello,  WORLD!! 2026  "); norm != "hello world 2026" {
		t.Errorf("normalizeForFingerprint got %q", norm)
	}
	if norm := normalizeForFingerprint("  Café — 東京!  "); norm != "café 東京" {
		t.Errorf("normalizeForFingerprint unicode got %q", norm)
	}
}
