package memory

import (
	"strings"
	"testing"
)

func BenchmarkR9ChunkMarkdownWithTitle(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 20; i++ {
		sb.WriteString("## Section Heading Number ")
		sb.WriteString(strings.Repeat("alpha beta gamma delta ", 3))
		sb.WriteString("\n\n")
		for j := 0; j < 6; j++ {
			sb.WriteString("- Bullet item describing Pebble memory indexing, SQLite WAL mode, trigram search, and BM25 ranking pipeline details.\n")
		}
		sb.WriteString("\n")
	}
	body := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		chunks := chunkMarkdownWithTitle("doc_bench", "Architecture Notes", body, 12)
		if len(chunks) == 0 {
			b.Fatal("expected chunks")
		}
	}
}

func BenchmarkR9TextNgramHashes(b *testing.B) {
	text := "Pebble Bot-Hub: Configure SQLite WAL Mode, EventLog Sync & Memory Indexing Pipeline — 東京開発環境設定 2026"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h := textNgramHashes(text)
		if len(h) == 0 {
			b.Fatal("expected hashes")
		}
	}
}

func BenchmarkR9ExtractTrigrams(b *testing.B) {
	text := strings.ToLower(strings.Repeat("configured sqlite wal mode and mmap_size for memory_docs indexing pipeline with 10000 cached chunks ", 20))
	dst := make(map[uint64]struct{}, 512)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(dst)
		extractTrigrams(text, dst)
		if len(dst) == 0 {
			b.Fatal("expected trigrams")
		}
	}
}

func BenchmarkR9BuildSnippetASCII(b *testing.B) {
	text := strings.Repeat("Pebble runtime engine processes streaming NDJSON events and updates durable step logs efficiently. ", 30) +
		"Target keyword: sqlite_wal_checkpoint tuning reduces tail latency dramatically. " +
		strings.Repeat("Additional context paragraph describing cluster mesh reconciliation and memory search caches. ", 15)
	lowerTokens := []string{"sqlite_wal_checkpoint"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := buildSnippetWithLowerTokens(text, lowerTokens, 240)
		if s == "" {
			b.Fatal("expected snippet")
		}
	}
}

func BenchmarkR9DecodeTagsJSON(b *testing.B) {
	raw := `["golang","sqlite","performance","memory","indexing"]`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tags := decodeTagsJSON(raw)
		if len(tags) != 5 {
			b.Fatalf("expected 5 tags, got %d", len(tags))
		}
	}
}

func BenchmarkR9MatchesAllTags(b *testing.B) {
	itemTags := []string{"golang", "sqlite", "performance", "memory"}
	reqTags := []string{"#SQLite", "memory"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !matchesAllTags(itemTags, reqTags) {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkR9EscapeLike(b *testing.B) {
	s := `memory_docs%test\path_100%`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := escapeLike(s)
		if out == "" {
			b.Fatal("expected escaped")
		}
	}
}

func TestR9MemoryFastPathEquivalence(t *testing.T) {
	// Verify textNgramHashes matches FNV-1a64 of textNgrams on ASCII, mixed-case, punctuation, and CJK inputs.
	samples := []string{
		"Pebble SQLite WAL mode 100x performance!",
		"中文记忆检索测试 and mixed English123 tokens_here",
		"   ",
		"Café naïve résumé 日本語テスト",
	}
	for _, s := range samples {
		wantSet := textNgrams(s)
		wantHashes := make(map[uint64]struct{}, len(wantSet))
		for w := range wantSet {
			h := uint64(fnvOffset64)
			for j := 0; j < len(w); j++ {
				h ^= uint64(w[j])
				h *= fnvPrime64
			}
			wantHashes[h] = struct{}{}
		}
		gotHashes := textNgramHashes(s)
		gotSet := make(map[uint64]struct{}, len(gotHashes))
		for _, h := range gotHashes {
			gotSet[h] = struct{}{}
		}
		if len(gotSet) != len(wantHashes) {
			t.Fatalf("textNgramHashes(%q): unique len=%d want=%d (%v)", s, len(gotSet), len(wantHashes), wantSet)
		}
		for h := range wantHashes {
			if _, ok := gotSet[h]; !ok {
				t.Fatalf("textNgramHashes(%q): missing hash %x", s, h)
			}
		}
	}

	// Verify decodeTagsJSON fast path and escaped fallback.
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{`["work","pebble","sqlite"]`, []string{"work", "pebble", "sqlite"}},
		{`[ "alpha" , "beta" ]`, []string{"alpha", "beta"}},
		{`[]`, nil},
		{`["a\"b","c\\d"]`, []string{`a"b`, `c\d`}},
	} {
		got := decodeTagsJSON(tc.raw)
		if len(got) != len(tc.want) {
			t.Fatalf("decodeTagsJSON(%s): got=%v want=%v", tc.raw, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("decodeTagsJSON(%s)[%d]: got=%q want=%q", tc.raw, i, got[i], tc.want[i])
			}
		}
	}

	// Verify matchesAllTags fast path and large-tag-set path.
	if !matchesAllTags([]string{"Work", "SQLite", "Go"}, []string{"sqlite", "GO"}) {
		t.Fatal("expected matchesAllTags to match case-insensitively")
	}
	if matchesAllTags([]string{"Work", "SQLite"}, []string{"sqlite", "missing"}) {
		t.Fatal("expected matchesAllTags to reject missing tag")
	}
}
