package memory

import (
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoreMemoryConflictDiscoveryAndDreamAbsorption(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	t.Cleanup(func() { ms.Close() })

	ctx := context.Background()
	itemsDir := filepath.Join(wsDir, "ops", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	canonPath := filepath.Join(itemsDir, "rule-release.md")
	conflictPath := filepath.Join(itemsDir, "rule-release.conflict-host-a.md")
	canonContent := "---\nid: mem_rel01\ntitle: Release Rule\nkind: rule\ntags:\n  - ops\nupdated_at: 2026-12-31T12:05:00Z\n---\nVerify checksums before publish.\n"
	conflictContent := "---\nid: mem_rel01\ntitle: Release Rule\nkind: rule\ntags:\n  - ops\n  - sync-conflict\nconflict_of: workspaces/ops/memory/items/rule-release.md\nconflict_source_host: host-a\nconflict_detected_at: 2026-12-31T12:06:00Z\nupdated_at: 2026-12-31T12:00:00Z\n---\nVerify checksums before publish.\nRun canary smoke check on staging first.\n"
	if err := os.WriteFile(canonPath, []byte(canonContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conflictPath, []byte(conflictContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Record matching open SQLite sync_conflict row so we can verify resolution.
	conflictRel := "workspaces/ops/memory/items/rule-release.conflict-host-a.md"
	if _, err := st.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/memory/items/rule-release.md",
		ConflictPath: conflictRel,
		RemoteHost:   "host-a",
	}); err != nil {
		t.Fatalf("RecordSyncConflict: %v", err)
	}

	conflicts, err := ms.ListCoreMemoryConflicts(ScopeBot, "ops", "")
	if err != nil {
		t.Fatalf("ListCoreMemoryConflicts: %v", err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("expected 1 core memory conflict, got %d", len(conflicts))
	}
	if conflicts[0].ItemID != "mem_rel01" || conflicts[0].SourceHost != "host-a" {
		t.Fatalf("unexpected conflict metadata: %+v", conflicts[0])
	}

	// Test deterministic fallback absorption (Dream did not touch mem_rel01 directly).
	absorbed, fallbackMerged, err := ms.AbsorbCoreMemoryConflicts(ctx, conflicts, nil)
	if err != nil {
		t.Fatalf("AbsorbCoreMemoryConflicts: %v", err)
	}
	if absorbed != 1 || fallbackMerged != 1 {
		t.Fatalf("expected absorbed=1 fallbackMerged=1, got absorbed=%d fallbackMerged=%d", absorbed, fallbackMerged)
	}

	// Conflict file must be removed and canonical file must contain BOTH unique edits without duplicating the shared line.
	if _, statErr := os.Stat(conflictPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected conflict copy removed, statErr=%v", statErr)
	}
	mergedRaw, err := os.ReadFile(canonPath)
	if err != nil {
		t.Fatal(err)
	}
	mergedStr := string(mergedRaw)
	if !strings.Contains(mergedStr, "Verify checksums before publish.") || !strings.Contains(mergedStr, "Run canary smoke check on staging first.") {
		t.Fatalf("merged canonical memory missing edits:\n%s", mergedStr)
	}
	if strings.Count(mergedStr, "Verify checksums before publish.") != 1 {
		t.Fatalf("expected shared line deduplicated, got:\n%s", mergedStr)
	}
	if strings.Contains(mergedStr, "sync-conflict") {
		t.Fatalf("sync-conflict tag must not leak onto canonical item:\n%s", mergedStr)
	}

	// Open SQLite sync_conflicts must now be resolved.
	openConflicts, err := st.ListSyncConflicts(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(openConflicts) != 0 {
		t.Fatalf("expected 0 open sync conflicts after Dream merge, got %+v", openConflicts)
	}

	// recall_memory (Search) must immediately find both phrases without restart.
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Query: "canary smoke check"})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("expected immediate recall_memory hit for absorbed conflict, err=%v items=%+v", err, res)
	}
}
