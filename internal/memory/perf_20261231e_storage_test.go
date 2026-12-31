package memory

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkPerf20261231e_ReadIndexWarm_MultiFileWorkspace(b *testing.B) {
	tmp := b.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	dbPath := filepath.Join(tmp, "state", "hub.db")
	stateStore, err := state.NewStore(dbPath)
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	b.Cleanup(func() { _ = stateStore.Close() })

	st, err := NewStore(wsDir, stateStore, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent-magpie")})
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { st.Close() })

	ctx := context.Background()
	if _, err := st.WriteIndex(ctx, ScopeBot, "bot-a", "# Memory Index\n- Prefers concise answers.\n"); err != nil {
		b.Fatalf("WriteIndex: %v", err)
	}
	// Populate 80 markdown files across bot items so diskSnap.isClean()
	// without a kernel watcher must stat many entries.
	itemsDir := filepath.Join(wsDir, "bot-a", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		b.Fatalf("mkdir items: %v", err)
	}
	past := time.Now().Add(-2 * time.Second)
	for i := 0; i < 80; i++ {
		p := filepath.Join(itemsDir, fmt.Sprintf("item-%03d.md", i))
		content := fmt.Sprintf("---\nid: mem-%03d\ntitle: Note %d\nkind: fact\n---\nBody %d.\n", i, i, i)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatalf("write item %d: %v", i, err)
		}
		_ = os.Chtimes(p, past, past)
	}
	for _, d := range []string{wsDir, filepath.Join(wsDir, "bot-a"), filepath.Join(wsDir, "bot-a", "memory"), itemsDir, filepath.Join(wsDir, "bot-a", "memory", "MEMORY.md")} {
		_ = os.Chtimes(d, past, past)
	}
	if _, err := st.SyncFromDisk(ctx); err != nil {
		b.Fatalf("SyncFromDisk: %v", err)
	}
	if st.diskCache.Load() == nil {
		b.Fatalf("expected non-nil diskCache snapshot for settled workspace")
	}
	// Warm indexCache.
	doc, err := st.ReadIndex(ctx, ScopeBot, "bot-a")
	if err != nil || doc == nil || doc.Lines == 0 {
		b.Fatalf("warm ReadIndex: doc=%v err=%v", doc, err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, err := st.ReadIndex(ctx, ScopeBot, "bot-a")
		if err != nil || d == nil {
			b.Fatalf("ReadIndex: d=%v err=%v", d, err)
		}
	}
}

func TestPerf20261231e_ReadIndex_DetectsDiskChangesWithoutFullScan(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	dbPath := filepath.Join(tmp, "state", "hub.db")
	stateStore, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = stateStore.Close() })

	st, err := NewStore(wsDir, stateStore, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent-magpie")})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	ctx := context.Background()
	// Initially missing index -> negative cache.
	d0, err := st.ReadIndex(ctx, ScopeBot, "bot-b")
	if err != nil || d0.Content != "" {
		t.Fatalf("expected empty missing index, got %+v err=%v", d0, err)
	}

	// Write index directly via Store.
	if _, err := st.WriteIndex(ctx, ScopeBot, "bot-b", "# v1\n"); err != nil {
		t.Fatalf("WriteIndex: %v", err)
	}
	past := time.Now().Add(-2 * time.Second)
	idxPath := filepath.Join(wsDir, "bot-b", "memory", "MEMORY.md")
	_ = os.Chtimes(idxPath, past, past)
	if _, err := st.SyncFromDisk(ctx); err != nil {
		t.Fatalf("SyncFromDisk: %v", err)
	}
	d1, err := st.ReadIndex(ctx, ScopeBot, "bot-b")
	if err != nil || d1.Content != "# v1\n" {
		t.Fatalf("expected v1, got %+v err=%v", d1, err)
	}

	// Modify index externally (different size & mtime).
	if err := os.WriteFile(idxPath, []byte("# v2 updated\n"), 0o644); err != nil {
		t.Fatalf("write v2: %v", err)
	}
	d2, err := st.ReadIndex(ctx, ScopeBot, "bot-b")
	if err != nil || d2.Content != "# v2 updated\n" {
		t.Fatalf("expected v2 after external edit, got %+v err=%v", d2, err)
	}

	// Delete index externally.
	if err := os.Remove(idxPath); err != nil {
		t.Fatalf("remove index: %v", err)
	}
	d3, err := st.ReadIndex(ctx, ScopeBot, "bot-b")
	if err != nil || d3.Content != "" {
		t.Fatalf("expected empty after external delete, got %+v err=%v", d3, err)
	}
}
