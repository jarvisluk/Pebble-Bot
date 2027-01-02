package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveOrPinBatchBaseRefAndDepSync(t *testing.T) {
	ctx := context.Background()
	repoDir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := runGit(ctx, repoDir, []string{
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local",
		}, args...)
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, out)
		}
		return strings.TrimSpace(out)
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "initial")
	sha1 := run("rev-parse", "HEAD")

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repoDir}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)

	proj := project.ProjectConfig{ID: "demo", DefaultBranch: "main"}
	rpl, err := store.CreateRipple(state.Ripple{ID: "rpl_anchor_1", BotID: "ops", Title: "Anchor", Goal: "Test", ProjectID: "demo"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. First task in ripple anchors base_ref to sha1 and persists to DB.
	got1, notice1 := h.resolveOrPinBatchBaseRef(ctx, proj, taskProjectHandoffRequest{
		ProjectID: "demo",
		DeviceID:  "local",
		RippleID:  rpl.ID,
	}, repoDir, "", "")
	if got1 != sha1 || notice1 != "" {
		t.Fatalf("first anchor = (%q, %q), want (%q, \"\")", got1, notice1, sha1)
	}
	persisted, ok, err := store.GetRipple(rpl.ID)
	if err != nil || !ok || persisted.BaseRef != sha1 {
		t.Fatalf("expected persisted ripple.BaseRef=%q, got ok=%v baseRef=%q err=%v", sha1, ok, persisted.BaseRef, err)
	}

	// Advance local HEAD to sha2; second task in SAME ripple must still reuse sha1.
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "second")
	sha2 := run("rev-parse", "HEAD")
	if sha2 == sha1 {
		t.Fatalf("expected sha2 != sha1")
	}

	got2, _ := h.resolveOrPinBatchBaseRef(ctx, proj, taskProjectHandoffRequest{
		ProjectID: "demo",
		DeviceID:  "remote-node",
		RippleID:  rpl.ID,
	}, "", "", "")
	if got2 != sha1 {
		t.Fatalf("second task in same ripple got %q, want anchored %q (not drifted %q)", got2, sha1, sha2)
	}

	// 2. Same parent_task_id batch also pins and reuses sha2.
	p1, _ := h.resolveOrPinBatchBaseRef(ctx, proj, taskProjectHandoffRequest{
		ProjectID:    "demo",
		DeviceID:     "local",
		ParentTaskID: "tsk_parent_1",
	}, repoDir, "", "")
	if p1 != sha2 {
		t.Fatalf("parent batch first = %q, want %q", p1, sha2)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "third")
	p2, _ := h.resolveOrPinBatchBaseRef(ctx, proj, taskProjectHandoffRequest{
		ProjectID:    "demo",
		DeviceID:     "remote-node",
		ParentTaskID: "tsk_parent_1",
	}, "", "", "")
	if p2 != sha2 {
		t.Fatalf("parent batch second = %q, want pinned %q", p2, sha2)
	}

	// 3. Unresolved divergence must NOT silently pin a drifting SHA.
	divRef, divNotice := h.resolveOrPinBatchBaseRef(ctx, proj, taskProjectHandoffRequest{
		ProjectID: "demo",
		DeviceID:  "local",
		RippleID:  "rpl_diverged",
	}, repoDir, sha2, "branch diverged")
	if divRef != "" || divNotice != "branch diverged" {
		t.Fatalf("diverged batch = (%q, %q), want (\"\", \"branch diverged\")", divRef, divNotice)
	}

	// 4. syncUpstreamDepsBeforeRun emits clear warning when project is missing (never silently swallows).
	warn := h.syncUpstreamDepsBeforeRun(ctx, state.BotTask{
		ID:        "tsk_down",
		ProjectID: "missing-proj",
		DependsOn: []string{"tsk_up"},
	})
	if !strings.Contains(warn, "Mirror Sync Warning") || !strings.Contains(warn, "missing-proj") {
		t.Fatalf("expected Mirror Sync Warning for missing project, got %q", warn)
	}
}
