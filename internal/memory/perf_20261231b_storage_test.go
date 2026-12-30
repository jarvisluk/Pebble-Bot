package memory

import (
	"fmt"
	"testing"
)

func BenchmarkPerf20261231b_SortItemsForIndexPriority_500(b *testing.B) {
	kinds := []string{KindRule, KindLesson, KindPreference, KindProfile, KindProcedure, KindFact, KindReference, KindDecision, KindEpisode}
	tagSets := [][]string{
		{"#Pitfall", "Backend", "SQLite"},
		{"workflow", "cli"},
		{"guardrail", "anti-recurrence"},
		{"reference", "docs"},
		{"#Lesson", "perf"},
	}
	items := make([]Item, 500)
	for i := range items {
		items[i] = Item{
			ID:        fmt.Sprintf("mem_%04d", i),
			Kind:      kinds[i%len(kinds)],
			Title:     fmt.Sprintf("Memory Item %d", i),
			Tags:      tagSets[i%len(tagSets)],
			Pin:       i%17 == 0,
			UpdatedAt: fmt.Sprintf("2026-12-%02dT%02d:00:00Z", (i%28)+1, i%24),
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := sortItemsForIndexPriority(items)
		if len(out) != len(items) {
			b.Fatalf("unexpected len %d", len(out))
		}
	}
}
