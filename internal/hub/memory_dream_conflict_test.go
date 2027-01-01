package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunMemoryDreamAutoAbsorbsCoreMemoryConflicts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var sawConflictInPrompt atomic.Bool
	th := &taskTestHarness{
		kind: "dream-conflict-test",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "sync-conflict") || strings.Contains(opts.Prompt, "Verify offsite encryption key rotation monthly.") {
				sawConflictInPrompt.Store(true)
			}
			// Return a valid empty-op plan so we verify Dream still deterministically absorbs the conflict without data loss.
			return &harness.TurnResult{Text: `{"summary":"reviewed conflicts","operations":[]}`}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		DefaultHarness: "dream-conflict-test",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(wsDir, "ops"), Harness: "dream-conflict-test"},
		},
	}
	h := New(cfg, st, nil, reg)
	t.Cleanup(func() { h.Close() })

	itemsDir := filepath.Join(wsDir, "ops", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	canonPath := filepath.Join(itemsDir, "rule-backup.md")
	conflictPath := filepath.Join(itemsDir, "rule-backup.conflict-host-b.md")
	if err := os.WriteFile(canonPath, []byte("---\nid: mem_bkp01\ntitle: Backup Rule\nkind: rule\ntags:\n  - backup\nupdated_at: 2026-12-31T10:00:00Z\n---\nKeep daily snapshots for 14 days.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conflictPath, []byte("---\nid: mem_bkp01\ntitle: Backup Rule\nkind: rule\ntags:\n  - backup\n  - sync-conflict\nconflict_of: workspaces/ops/memory/items/rule-backup.md\nconflict_source_host: host-b\nconflict_detected_at: 2026-12-31T10:01:00Z\nupdated_at: 2026-12-31T09:59:00Z\n---\nVerify offsite encryption key rotation monthly.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Note: 0 new messages exist! Dream MUST NOT skip because a pending core memory conflict exists.
	results, err := h.RunMemoryDream(context.Background(), "ops", false)
	if err != nil || len(results) != 1 {
		t.Fatalf("RunMemoryDream failed: err=%v results=%+v", err, results)
	}
	res := results[0]
	if res.Error != "" {
		t.Fatalf("RunMemoryDream result error: %s", res.Error)
	}
	if res.Skipped {
		t.Fatalf("RunMemoryDream should not skip when pending core memory conflicts exist: %+v", res)
	}
	if !sawConflictInPrompt.Load() {
		t.Fatalf("expected Dream prompt to include pending core memory conflict details")
	}
	if res.Applied == nil || res.Applied.ConflictsAbsorbed != 1 {
		t.Fatalf("expected ConflictsAbsorbed=1, got %+v", res.Applied)
	}
	if _, statErr := os.Stat(conflictPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected conflict copy removed by Dream, statErr=%v", statErr)
	}

	// Both edits must be preserved and searchable via recall_memory.
	ctx := context.Background()
	ms := h.Memory()
	r1, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: "ops", Query: "14 days"})
	if err != nil || len(r1.Items) != 1 {
		t.Fatalf("expected original edit searchable, err=%v items=%+v", err, r1)
	}
	r2, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: "ops", Query: "offsite encryption key rotation"})
	if err != nil || len(r2.Items) != 1 {
		t.Fatalf("expected absorbed conflict edit searchable, err=%v items=%+v", err, r2)
	}
}
