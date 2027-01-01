package memory

import (
	"bot-hub/internal/state"
	"context"
	"testing"
)

func TestSearchTelemetryAndCacheEstimatedBytes(t *testing.T) {
	dir := t.TempDir()
	stateStore, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer stateStore.Close()
	st, err := NewStore(dir, stateStore, Config{
		Semantic: EmbeddingConfig{
			Enabled:  true,
			Provider: "local",
		},
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	saved, err := st.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Pebble telemetry benchmark",
		Text:  "Runtime memory sampler tracks RSS, HeapSys, goroutines, and open file descriptors.",
		Tags:  []string{"telemetry"},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Non-empty hit query.
	res1, err := st.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "telemetry"})
	if err != nil {
		t.Fatalf("Search hit: %v", err)
	}
	if len(res1.Items) == 0 {
		t.Fatalf("expected at least 1 hit (saved=%+v, counts=%+v, err=%q)", saved.Item.ID, res1.Counts, res1.Error)
	}

	// Empty-result query.
	res2, err := st.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "zzzz_nonexistent_token_999"})
	if err != nil {
		t.Fatalf("Search miss: %v", err)
	}
	if len(res2.Items) != 0 {
		t.Fatalf("expected 0 hits, got %d", len(res2.Items))
	}

	tele := st.SearchTelemetry()
	if tele.RecallLatency.Count != 2 {
		t.Fatalf("RecallLatency.Count = %d, want 2", tele.RecallLatency.Count)
	}
	if tele.EmptyResults != 1 || tele.EmptyResultRate < 0.49 || tele.EmptyResultRate > 0.51 {
		t.Fatalf("unexpected EmptyResults/EmptyResultRate: %+v", tele)
	}
	if tele.VectorFallbacks != 2 {
		t.Fatalf("VectorFallbacks = %d, want 2 (semantic enabled but local embed unavailable)", tele.VectorFallbacks)
	}

	cacheStats := st.SearchCacheStats()
	if cacheStats.DocsCached < 1 || cacheStats.EstimatedBytes <= 0 {
		t.Fatalf("expected DocsCached >= 1 and EstimatedBytes > 0, got %+v", cacheStats)
	}
}
