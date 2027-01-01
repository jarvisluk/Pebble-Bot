package memory

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiskWatcherDetectsExternalMutationsAndCleanFastPath(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("OS disk watcher only active on linux and darwin")
	}
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	itemsDir := filepath.Join(wsDir, "_shared", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()

	// Seed an item and backdate its mtime past racyMtimeWindow so diskCache + watcher arm immediately.
	itemPath := filepath.Join(itemsDir, "alpha-0001.md")
	fm := Frontmatter{
		ID:        "mem_watch_0001",
		Scope:     ScopeGlobal,
		Kind:      KindFact,
		Title:     "Watcher Alpha",
		Status:    StatusActive,
		CreatedAt: "2026-12-01T00:00:00Z",
		UpdatedAt: "2026-12-01T00:00:00Z",
	}
	if err := os.WriteFile(itemPath, []byte(RenderMarkdownItem(fm, "initial watcher content")), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-5 * time.Second)
	for _, p := range []string{itemPath, itemsDir, filepath.Join(wsDir, "_shared", "memory"), filepath.Join(wsDir, "_shared"), wsDir} {
		_ = os.Chtimes(p, old, old)
	}

	ctx := context.Background()
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}
	snap := ms.diskCache.Load()
	if snap == nil || snap.watcher == nil {
		t.Fatalf("expected armed OS disk watcher on %s, got snap=%v", runtime.GOOS, snap)
	}
	if !snap.isClean() {
		t.Fatalf("expected clean watcher right after sync")
	}

	// External file creation must trip the watcher immediately.
	newPath := filepath.Join(itemsDir, "beta-0002.md")
	fm2 := fm
	fm2.ID = "mem_watch_0002"
	fm2.Title = "Watcher Beta"
	if err := os.WriteFile(newPath, []byte(RenderMarkdownItem(fm2, "external file created")), 0o644); err != nil {
		t.Fatal(err)
	}
	if snap.isClean() {
		t.Fatalf("expected watcher to report dirty after external file creation")
	}
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "Watcher Beta", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) == 0 || res.Items[0].ID != "mem_watch_0002" {
		t.Fatalf("expected external file to be indexed after watcher invalidation, got %+v", res.Items)
	}
}

func TestRecordAccessConcurrentBatchingExactCount(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()

	ctx := context.Background()
	ids := make([]string, 24)
	for i := range ids {
		saved, err := ms.Save(ctx, SaveReq{
			Scope: ScopeGlobal,
			Kind:  KindFact,
			Title: fmt.Sprintf("Batch access doc %d", i),
			Text:  fmt.Sprintf("Shared keyword batchaccessdoc unique token %d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = saved.Item.ID
	}

	const workers = 12
	const loops = 8
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < loops; j++ {
				ms.recordAccess(ctx, ids)
			}
		}()
	}
	wg.Wait()

	want := workers * loops
	for _, id := range ids {
		var got int
		if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, id).Scan(&got); err != nil {
			t.Fatalf("query access_count for %s: %v", id, err)
		}
		if got != want {
			t.Fatalf("doc %s access_count = %d, want %d", id, got, want)
		}
	}
}

func TestBuildSnippetFastPathsParity(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		tokens   []string
		maxRunes int
		want     string
	}{
		{
			name:     "ascii_short_collapse",
			text:     "  hello\n\tworld   from   pebble  ",
			tokens:   nil,
			maxRunes: 40,
			want:     "hello world from pebble",
		},
		{
			name:     "ascii_truncate_no_tokens",
			text:     "alpha\n\nbeta   gamma delta epsilon zeta eta theta",
			tokens:   nil,
			maxRunes: 16,
			want:     "alpha beta ga...",
		},
		{
			name:     "cjk_short_collapse",
			text:     "  跨节点\n\t同步   与压实  收敛规则  ",
			tokens:   nil,
			maxRunes: 30,
			want:     "跨节点 同步 与压实 收敛规则",
		},
		{
			name:     "cjk_truncate_no_tokens",
			text:     "跨节点同步与压实收敛规则验证通过并且没有任何重复事件",
			tokens:   nil,
			maxRunes: 10,
			want:     "跨节点同步与压...",
		},
		{
			name:     "cjk_with_token_window",
			text:     strings.Repeat("前置上下文信息", 10) + "目标关键词命中" + strings.Repeat("后续上下文信息", 10),
			tokens:   []string{"目标关键词"},
			maxRunes: 20,
			want:     "...文信息前置上下文信息目标关键词命中后续上...",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildSnippetWithLowerTokens(tc.text, tc.tokens, tc.maxRunes)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFindSimilarSQLiteFallbackExactResults(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()

	ctx := context.Background()
	targetText := "SQLite WAL checkpoint contention occurs when long readers block passive checkpoints"
	saved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindLesson,
		Title: "SQLite WAL contention",
		Text:  targetText,
		Tags:  []string{"sqlite", "wal"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Ensure searchCache is nil so SQLite fallback executes.
	ms.invalidateVecCache()
	hits, err := ms.FindSimilar(ctx, ScopeGlobal, "", "SQLite WAL contention", targetText, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != saved.Item.ID || len(hits[0].Tags) != 2 || hits[0].Snippet == "" {
		t.Fatalf("unexpected fallback hits: %+v", hits)
	}
}
