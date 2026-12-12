package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectScopeCRUDIndexSnapshotAndACL(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "_shared", "USER.md"), []byte("Prefer terse Go.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Save memories in global, bot, project alpha, and project beta.
	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Title: "Global convention",
		Text:  "Always run go test before commit.",
	}); err != nil {
		t.Fatalf("Save global: %v", err)
	}
	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "dev",
		Title: "Dev bot habit",
		Text:  "Keep coordinator answers under 5 lines.",
	}); err != nil {
		t.Fatalf("Save bot: %v", err)
	}
	alphaSaved, err := ms.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "alpha",
		Title:     "Alpha DB migration rule",
		Text:      "Alpha uses goose migrations under db/migrations.",
		Kind:      KindRule,
		Tags:      []string{"db"},
	})
	if err != nil {
		t.Fatalf("Save project alpha: %v", err)
	}
	if alphaSaved.Item.Scope != ScopeProject || alphaSaved.Item.ProjectID != "alpha" || alphaSaved.Item.BotID != "" {
		t.Fatalf("unexpected alpha saved item: %+v", alphaSaved.Item)
	}
	if !strings.HasPrefix(alphaSaved.Path, "_shared/projects/alpha/memory/items/") {
		t.Fatalf("unexpected alpha path: %q", alphaSaved.Path)
	}

	betaSaved, err := ms.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "beta",
		Title:     "Beta deployment rule",
		Text:      "Beta uses fly.io canary deployments.",
		Kind:      KindRule,
	})
	if err != nil {
		t.Fatalf("Save project beta: %v", err)
	}

	// Project daily log & MEMORY.md index.
	if _, err := ms.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "alpha",
		Title:     "Migrated schema v4",
		Text:      "Added users_idx to alpha.",
		Daily:     true,
		Date:      ms.now().UTC().Format("2006-01-02"),
	}); err != nil {
		t.Fatalf("Save project daily: %v", err)
	}
	if _, err := ms.WriteIndexFor(ctx, ScopeProject, "", "alpha", "# Alpha Memory\n- Goose migrations live in db/migrations\n"); err != nil {
		t.Fatalf("WriteIndexFor alpha: %v", err)
	}

	// Reindex from disk and verify project scope survives full disk rebuild.
	if _, err := ms.Reindex(ctx); err != nil {
		t.Fatalf("Reindex: %v", err)
	}

	// Search project alpha only.
	resAlpha, err := ms.Search(ctx, SearchOpts{
		Scope:     ScopeProject,
		ProjectID: "alpha",
		Query:     "goose",
	})
	if err != nil {
		t.Fatalf("Search alpha: %v", err)
	}
	if len(resAlpha.Items) != 1 || resAlpha.Items[0].ID != alphaSaved.Item.ID || resAlpha.Items[0].ProjectID != "alpha" {
		t.Fatalf("unexpected alpha search result: %+v", resAlpha.Items)
	}
	if resAlpha.Counts.Project != 1 {
		t.Fatalf("expected Counts.Project=1 for alpha filter, got %+v", resAlpha.Counts)
	}

	// Project ACL filtering on ScopeAll must exclude disallowed project beta.
	resACL, err := ms.Search(ctx, SearchOpts{
		Scope:                ScopeAll,
		ProjectACLRestricted: true,
		AllowedProjects:      []string{"alpha"},
	})
	if err != nil {
		t.Fatalf("Search with ACL: %v", err)
	}
	for _, it := range resACL.Items {
		if it.ProjectID == "beta" || it.ID == betaSaved.Item.ID {
			t.Fatalf("ACL search leaked disallowed project beta: %+v", it)
		}
	}
	if resACL.Counts.Project != 1 {
		t.Fatalf("expected ACL Counts.Project=1 (only alpha), got %+v", resACL.Counts)
	}

	// Get relative path inside project scope & reject cross-project traversal.
	gotIdx, err := ms.Get(ctx, GetOpts{Path: "MEMORY.md", Scope: ScopeProject, ProjectID: "alpha"})
	if err != nil || !strings.Contains(gotIdx.Content, "Goose migrations") {
		t.Fatalf("Get project alpha MEMORY.md failed: got=%+v err=%v", gotIdx, err)
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "_shared/projects/beta/memory/MEMORY.md", Scope: ScopeProject, ProjectID: "alpha"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected cross-project scope mismatch to fail jail check, got %v", err)
	}

	// Snapshot isolation:
	// 1. Main bot snapshot (ProjectID == "") includes User + Global + Bot, excludes project alpha/beta details.
	mainSnap, err := ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "dev"})
	if err != nil {
		t.Fatalf("BuildSnapshot main bot: %v", err)
	}
	if !strings.Contains(mainSnap, "## Bot Memory (dev)") || !strings.Contains(mainSnap, "## Global Memory") {
		t.Fatalf("main bot snapshot missing expected sections:\n%s", mainSnap)
	}
	if strings.Contains(mainSnap, "Goose migrations") || strings.Contains(mainSnap, "fly.io") || strings.Contains(mainSnap, "## Project Memory") {
		t.Fatalf("main bot snapshot must not dump project memory details:\n%s", mainSnap)
	}

	// 2. Project worker snapshot (ProjectID == "alpha", BotID == "") includes User + Global + Project alpha + alpha daily, excludes beta & bot memory.
	workerSnap, err := ms.BuildSnapshot(ctx, SnapshotOpts{ProjectID: "alpha"})
	if err != nil {
		t.Fatalf("BuildSnapshot project worker: %v", err)
	}
	for _, want := range []string{"## User Profile", "## Global Memory", "## Project Memory (alpha)", "Goose migrations", "Migrated schema v4"} {
		if !strings.Contains(workerSnap, want) {
			t.Fatalf("project worker snapshot missing %q:\n%s", want, workerSnap)
		}
	}
	for _, forbid := range []string{"## Bot Memory", "coordinator answers", "fly.io"} {
		if strings.Contains(workerSnap, forbid) {
			t.Fatalf("project worker snapshot leaked %q:\n%s", forbid, workerSnap)
		}
	}
}
