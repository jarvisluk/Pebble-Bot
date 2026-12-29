package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/state"
)

func BenchmarkPerf20261229e_GetItemByPath(b *testing.B) {
	ctx := context.Background()
	tmp := b.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		b.Fatal(err)
	}
	itemDir := filepath.Join(wsDir, "alpha", "memory", "items")
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		b.Fatal(err)
	}
	body := strings.Repeat("Memory paragraph with searchable technical details about SQLite WAL and caching.\n", 120)
	content := "---\nid: mem_bench_1\ntitle: Benchmark Note\nkind: fact\nstatus: active\ntags: [perf, sqlite]\ncreated_at: 2026-12-29T00:00:00Z\nupdated_at: 2026-12-29T00:00:00Z\n---\n\n" + body
	relPath := "alpha/memory/items/mem_bench_1.md"
	if err := os.WriteFile(filepath.Join(wsDir, relPath), []byte(content), 0o600); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ms.Get(ctx, GetOpts{Path: relPath, Scope: ScopeBot, BotID: "alpha"}); err != nil {
			b.Fatalf("Get failed: %v", err)
		}
	}
}
