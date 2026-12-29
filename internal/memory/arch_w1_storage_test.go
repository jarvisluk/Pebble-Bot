package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestArchW1Storage_PruneOldDatedFilesFromProjection(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	st, err := NewStore(ws, nil, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	dailyDir := filepath.Join(ws, "alpha", "memory", "daily")
	if err := os.MkdirAll(dailyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(dailyDir, "2020-01-01.md")
	newFile := filepath.Join(dailyDir, "2026-12-28.md")
	if err := os.WriteFile(oldFile, []byte("old daily log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte("new daily log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	pruned := st.pruneOldDatedFiles(ctx, ScopeBot, "alpha", "daily", 30, now)
	if pruned != 1 {
		t.Fatalf("expected 1 pruned file, got %d", pruned)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected old daily file to be removed")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected recent daily file to remain: %v", err)
	}
}

func BenchmarkArchW1_Storage_MemoryHygiene(b *testing.B) {
	ctx := context.Background()
	ws := b.TempDir()
	st, err := NewStore(ws, nil, Config{})
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	itemsDir := filepath.Join(ws, "alpha", "memory", "items")
	dailyDir := filepath.Join(ws, "alpha", "memory", "daily")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(dailyDir, 0o755); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 60; i++ {
		content := fmt.Sprintf("---\nid: mem_bench_%03d\nkind: fact\ntitle: Fact %d\nstatus: active\nconfidence: 0.8\ncreated_at: %s\nupdated_at: %s\n---\nBody %d\n", i, i, now.Format(time.RFC3339), now.Format(time.RFC3339), i)
		if err := os.WriteFile(filepath.Join(itemsDir, fmt.Sprintf("mem_bench_%03d.md", i)), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		dateStr := now.Add(-time.Duration(i) * 24 * time.Hour).Format("2006-01-02")
		if err := os.WriteFile(filepath.Join(dailyDir, dateStr+".md"), []byte("daily\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := st.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := &DreamApplyResult{}
		var ops []string
		_ = st.maintainScopeHygiene(ctx, ScopeBot, "alpha", now, res, &ops)
	}
}
