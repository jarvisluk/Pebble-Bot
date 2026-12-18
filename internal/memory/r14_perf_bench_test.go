package memory

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func BenchmarkR14_TruncateEmbedInput_Short(b *testing.B) {
	s := strings.Repeat("hello world memory search benchmark ", 6)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := truncateEmbedInput(s, 4000)
		if len(out) != len(s) {
			b.Fatal("unexpected truncation")
		}
	}
}

func BenchmarkR14_TruncateEmbedInput_Long(b *testing.B) {
	s := strings.Repeat("hello world 记忆检索 benchmark ", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := truncateEmbedInput(s, 4000)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR14_TrimRunesCompact_Long(b *testing.B) {
	s := strings.Repeat("User asked about performance optimization and memory indexing. ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := trimRunesCompact(s, 320)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR14_ScanSessionVecCache_TopK(b *testing.B) {
	const numEntries = 2000
	const dims = 128
	qVec := make([]float32, dims)
	for i := range qVec {
		qVec[i] = float32(i%7+1) * 0.1
	}
	qNorm := vecNorm(qVec)
	entries := make([]cachedSessionVec, numEntries)
	for i := range entries {
		v := make([]float32, dims)
		for d := range v {
			v[d] = float32((i+d)%7+1) * 0.1
		}
		entries[i] = cachedSessionVec{
			messageID: fmt.Sprintf("msg_%04d", i),
			sessionID: fmt.Sprintf("sess_%02d", i%10),
			botID:     "bot-1",
			turn:      i + 1,
			excerpt:   "cached session turn excerpt text",
			createdAt: fmt.Sprintf("2026-12-18T10:%02d:%02dZ", (i/60)%60, i%60),
			vec:       v,
			norm:      vecNorm(v),
		}
	}
	snap := &sessionVecCacheSnapshot{model: "test-embed", entries: entries, complete: true}
	opts := SessionVectorSearchOpts{BotID: "bot-1", Limit: 10, MinScore: 0.1}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, ok := scanSessionVecCache(snap, qVec, qNorm, opts, 10, 0.1)
		if !ok || len(hits) != 10 || math.IsNaN(hits[0].Score) {
			b.Fatalf("unexpected hits=%d ok=%v", len(hits), ok)
		}
	}
}

func BenchmarkR14_ValidateProjectID(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := validateProjectID("pebble-bot.main_v2"); err != nil {
			b.Fatal(err)
		}
	}
}
