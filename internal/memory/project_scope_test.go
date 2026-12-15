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
	tbMust(t, os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "_shared", "USER.md"), []byte("Prefer terse Go.\n"), 0o644))
	tbMustf(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Title: "Global convention", Text: "Always run go test before commit."})), "Save global: %v")
	tbMustf(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Title: "Dev bot habit", Text: "Keep coordinator answers under 5 lines."})), "Save bot: %v")
	alphaSaved, err := ms.Save(ctx, SaveReq{Scope: ScopeProject, ProjectID: "alpha", Title: "Alpha DB migration rule", Text: "Alpha uses goose migrations under db/migrations.", Kind: KindRule, Tags: []string{"db"}})
	tbFailIf(t, err != nil, "Save project alpha: %v", err)
	tbFailIf(t, alphaSaved.Item.Scope != ScopeProject || alphaSaved.Item.ProjectID != "alpha" || alphaSaved.Item.BotID != "", "unexpected alpha saved item: %+v", alphaSaved.Item)
	tbLazyF(t, !strings.HasPrefix(alphaSaved.Path, "_shared/projects/alpha/memory/items/"), "unexpected alpha path: %q", func() []any { return []any{alphaSaved.Path} })
	betaSaved, err := ms.Save(ctx, SaveReq{Scope: ScopeProject, ProjectID: "beta", Title: "Beta deployment rule", Text: "Beta uses fly.io canary deployments.", Kind: KindRule})
	tbFailIf(t, err != nil, "Save project beta: %v", err)
	tbMustf(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeProject, ProjectID: "alpha", Title: "Migrated schema v4", Text: "Added users_idx to alpha.", Daily: true, Date: ms.now().UTC().Format("2006-01-02")})), "Save project daily: %v")
	tbMustf(t, tbDrop1(ms.WriteIndexFor(ctx, ScopeProject, "", "alpha", "# Alpha Memory\n- Goose migrations live in db/migrations\n")), "WriteIndexFor alpha: %v")
	tbMustf(t, tbDrop1(ms.Reindex(ctx)), "Reindex: %v")
	resAlpha, err := ms.Search(ctx, SearchOpts{Scope: ScopeProject, ProjectID: "alpha", Query: "goose"})
	tbFailIf(t, err != nil, "Search alpha: %v", err)
	tbLazyF(t, len(resAlpha.Items) != 1 || resAlpha.Items[0].ID != alphaSaved.Item.ID || resAlpha.Items[0].ProjectID != "alpha", "unexpected alpha search result: %+v", func() []any { return []any{resAlpha.Items} })
	tbFailIf(t, resAlpha.Counts.Project != 1, "expected Counts.Project=1 for alpha filter, got %+v", resAlpha.Counts)
	resACL, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, ProjectACLRestricted: true, AllowedProjects: []string{"alpha"}})
	tbFailIf(t, err != nil, "Search with ACL: %v", err)
	for _, it := range resACL.Items {
		tbFailIf(t, it.ProjectID == "beta" || it.ID == betaSaved.Item.ID, "ACL search leaked disallowed project beta: %+v", it)
	}
	tbFailIf(t, resACL.Counts.Project != 1, "expected ACL Counts.Project=1 (only alpha), got %+v", resACL.Counts)
	gotIdx, err := ms.Get(ctx, GetOpts{Path: "MEMORY.md", Scope: ScopeProject, ProjectID: "alpha"})
	tbFailIf(t, err != nil || !strings.Contains(gotIdx.Content, "Goose migrations"), "Get project alpha MEMORY.md failed: got=%+v err=%v", gotIdx, err)
	if _, err := ms.Get(ctx, GetOpts{Path: "_shared/projects/beta/memory/MEMORY.md", Scope: ScopeProject, ProjectID: "alpha"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected cross-project scope mismatch to fail jail check, got %v", err)
	}
	mainSnap := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "dev"}))(t, "BuildSnapshot main bot: %v")
	tbFailIf(t, !strings.Contains(mainSnap, "## Bot Memory (dev)") || !strings.Contains(mainSnap, "## Global Memory"), "main bot snapshot missing expected sections:\n%s", mainSnap)
	tbFailIf(t, strings.Contains(mainSnap, "Goose migrations") || strings.Contains(mainSnap, "fly.io") || strings.Contains(mainSnap, "## Project Memory"), "main bot snapshot must not dump project memory details:\n%s", mainSnap)
	workerSnap := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{ProjectID: "alpha"}))(t, "BuildSnapshot project worker: %v")
	for _, want := range []string{"## User Profile", "## Global Memory", "## Project Memory (alpha)", "Goose migrations", "Migrated schema v4"} {
		tbFailIf(t, !strings.Contains(workerSnap, want), "project worker snapshot missing %q:\n%s", want, workerSnap)
	}
	for _, forbid := range []string{"## Bot Memory", "coordinator answers", "fly.io"} {
		tbFailIf(t, strings.Contains(workerSnap, forbid), "project worker snapshot leaked %q:\n%s", forbid, workerSnap)
	}
}
