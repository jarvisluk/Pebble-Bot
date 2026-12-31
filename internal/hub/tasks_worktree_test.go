package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func initWorktreeTestRepo(t *testing.T, files map[string][]byte) string {
	t.Helper()
	repo, ctx := t.TempDir(), context.Background()
	if _, err := runGit(ctx, repo, nil, "init", "-b", "main"); err != nil {
		tbMust(t, tbDrop1(runGit(ctx, repo, nil, "init")))
	}
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "config", "user.name", "Test User")))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "config", "user.email", "test@example.com")))
	tbIf(len(files) == 0, func() { files = map[string][]byte{"README.md": []byte("hello\n")} })
	for rel, content := range files {
		full := filepath.Join(repo, rel)
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.WriteFile(full, content, 0o644))
	}
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "add", "-A")))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "-c", "commit.gpgsign=false", "commit", "-m", "chore: initial")))
	return repo
}
func TestLandTaskHappyPathDoubleLandAndTempDirRejection(t *testing.T) {
	t.Parallel()
	repo, binPayload := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("hello\n"), "delete.txt": []byte("goodbye\n")}), []byte{0x00, 0x01, 0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0xff}
	th := &taskTestHarness{
		kind: "landhappy",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "edit-files":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "README.md"), []byte("hello\nlanded!\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "added.txt"), []byte("new file\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "bin.dat"), binPayload, 0o644); err != nil {
					return nil, err
				}
				if err := os.Remove(filepath.Join(opts.Bot.Workspace, "delete.txt")); err != nil {
					return nil, err
				}
			case "noop":
			case "tempdir":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "tmp.txt"), []byte("x\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit-files", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask: %v", err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	tbFailIf(t, err != nil, "GetTaskDiff: %v", err)
	var sawBin bool
	for _, f := range diff.Files {
		tbIf(f.Path == "bin.dat" && f.Binary, func() { sawBin = true })
	}
	tbLazyF(t, !sawBin, "expected bin.dat with Binary=true in diff, got %+v", func() []any { return []any{diff.Files} })
	landRes, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil, "LandTask: %v", err)
	tbFailIf(t, !landRes.Landed || landRes.Clean || !landRes.RemovedWorktree || len(landRes.AppliedFiles) != 4, "unexpected LandTask result: %+v", landRes)
	if got, _ := os.ReadFile(filepath.Join(repo, "README.md")); string(got) != "hello\nlanded!\n" {
		t.Fatalf("README.md not landed: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "added.txt")); string(got) != "new file\n" {
		t.Fatalf("added.txt not landed: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "bin.dat")); !bytes.Equal(got, binPayload) {
		t.Fatalf("bin.dat mismatch after land")
	}
	if _, err := os.Stat(filepath.Join(repo, "delete.txt")); !os.IsNotExist(err) {
		t.Fatal("delete.txt should have been deleted by land")
	}
	tbFailNowIf(t, tbDrop1(h.LandTask(context.Background(), tk.ID, false)) == nil, "expected second LandTask after removal to fail")
	tbFailNowIf(t, tbDrop1(h.GetTaskDiff(context.Background(), tk.ID)) == nil, "expected GetTaskDiff after worktree removal to fail (must not fall back to main repo)")
	tbFailNowIf(t, tbDrop1(h.RollbackTask(context.Background(), tk.ID, false)) == nil, "expected RollbackTask(false) after worktree removal to fail")
	noopTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "noop", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), noopTk.ID)))
	noopRes, err := h.LandTask(context.Background(), noopTk.ID, true)
	tbFailIf(t, err != nil || !noopRes.Landed || !noopRes.Clean || !noopRes.RemovedWorktree, "expected clean no-op land, got %+v err=%v", noopRes, err)
	tmpTk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "tempdir", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent}))(t)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tmpTk.ID)))
	tbFailNowIf(t, tbDrop1(h.LandTask(context.Background(), tmpTk.ID, false)) == nil, "expected temp_dir LandTask to fail")
	tbFailNowIf(t, tbDrop1(h.GetTaskDiff(context.Background(), tmpTk.ID)) == nil, "expected temp_dir GetTaskDiff to fail")
	tbFailNowIf(t, tbDrop1(h.RollbackTask(context.Background(), tmpTk.ID, false)) == nil, "expected temp_dir RollbackTask(false) to fail")
}
func TestLandTaskThreeWayFallbackAndTrueConflictWithSpaces(t *testing.T) {
	t.Parallel()
	spacedPath := "my docs/notes file.txt"
	repo := initWorktreeTestRepo(t, map[string][]byte{spacedPath: []byte("line1\nline2\nline3\nline4\nline5\n")})
	th := &taskTestHarness{
		kind: "land3way",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "edit-line4":
				err := os.WriteFile(filepath.Join(opts.Bot.Workspace, spacedPath), []byte("line1\nline2\nline3\nLINE4_FROM_TASK\nline5\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, err
			case "conflict-line2":
				err := os.WriteFile(filepath.Join(opts.Bot.Workspace, spacedPath), []byte("line1\nLINE2_FROM_TASK\nline3\nline4\nline5\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tkClean3Way, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit-line4", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tkConflict, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "conflict-line2", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tkClean3Way.ID)))
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tkConflict.ID)))
	mainEdited := "line1\nLINE2_FROM_MAIN\nline3\nline4\nline5\n"
	tbMust(t, os.WriteFile(filepath.Join(repo, spacedPath), []byte(mainEdited), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(repo, "keep_me.txt"), []byte("user untracked\n"), 0o644))
	res3, err := h.LandTaskWithOptions(context.Background(), tkClean3Way.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil, "expected 3-way clean merge to succeed, got err=%v res=%+v", err, res3)
	tbFailIf(t, !res3.Landed, "expected Landed=true, got %+v", res3)
	gotMerged, _ := os.ReadFile(filepath.Join(repo, spacedPath))
	wantMerged := "line1\nLINE2_FROM_MAIN\nline3\nLINE4_FROM_TASK\nline5\n"
	tbFailIf(t, string(gotMerged) != wantMerged, "unexpected 3-way merged file:\ngot:\n%s\nwant:\n%s", string(gotMerged), wantMerged)
	if gotKeep, _ := os.ReadFile(filepath.Join(repo, "keep_me.txt")); string(gotKeep) != "user untracked\n" {
		t.Fatalf("unrelated untracked user file clobbered: %q", string(gotKeep))
	}
	confRes, err := h.LandTaskWithOptions(context.Background(), tkConflict.ID, TaskLandOptions{RemoveWorktree: false, LandToMain: true})
	tbFailIf(t, !errors.Is(err, ErrLandConflict), "expected ErrLandConflict, got err=%v res=%+v", err, confRes)
	tbFailIf(t, confRes == nil || confRes.Landed || !slices.Contains(confRes.Conflicts, spacedPath), "expected Conflicts to contain %q, got %+v", spacedPath, confRes)
	afterConflict, _ := os.ReadFile(filepath.Join(repo, spacedPath))
	tbFailIf(t, string(afterConflict) != wantMerged || strings.Contains(string(afterConflict), "<<<<<<<"), "target file was mutated on conflict:\n%s", string(afterConflict))
	parsed := parseGitApplyConflicts("error: patch failed: dir with spaces/foo bar.txt:12\n" + "error: dir with spaces/foo bar.txt: patch does not apply\n" + "error: another dir/baz qux.go: already exists in working directory\n")
	tbFailIf(t, !slices.Contains(parsed, "dir with spaces/foo bar.txt") || !slices.Contains(parsed, "another dir/baz qux.go"), "parseGitApplyConflicts failed on spaces: %+v", parsed)
}
func TestLandTaskMultiTurnWithGitGCPruneNowAndActiveDiff(t *testing.T) {
	t.Parallel()
	repo, turn2Hold, turn2Started := initWorktreeTestRepo(t, map[string][]byte{"app.txt": []byte("v0\n")}), make(chan struct{}), make(chan struct{})
	var turn2StartedOnce sync.Once
	th := &taskTestHarness{
		kind: "multiturn",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "turn-1":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "t1.txt"), []byte("turn1\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "mt-1", Text: "t1"}, nil
			case "turn-2":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "t2.txt"), []byte("turn2\n"), 0o644); err != nil {
					return nil, err
				}
				turn2StartedOnce.Do(func() { close(turn2Started) })
				<-turn2Hold
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "mt-1", Text: "t2"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "turn-1", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	land1, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: false, LandToMain: true})
	tbFailIf(t, err != nil || !land1.Landed || land1.RemovedWorktree || len(land1.AppliedFiles) != 1 || land1.AppliedFiles[0] != "t1.txt", "unexpected land1: %+v err=%v", land1, err)
	if afterLand1, _ := h.GetTask(tk.ID); afterLand1.BaseRef != taskBaseRefName(tk.ID) {
		t.Fatalf("expected BaseRef pinned to %s, got %q", taskBaseRefName(tk.ID), afterLand1.BaseRef)
	}
	tbMustf(t, tbDrop1(runGit(context.Background(), repo, nil, "gc", "--prune=now")), "git gc --prune=now: %v")
	tbMustf(t, tbDrop1(h.SendToTask(context.Background(), tk.ID, "turn-2")), "SendToTask turn-2: %v")
	<-turn2Started
	activeDiff, err := h.GetTaskDiff(context.Background(), tk.ID)
	if err != nil {
		close(turn2Hold)
		t.Fatalf("active GetTaskDiff during turn-2 failed: %v", err)
	}
	if len(activeDiff.Files) != 1 || activeDiff.Files[0].Path != "t2.txt" {
		close(turn2Hold)
		t.Fatalf("expected active diff to show ONLY t2.txt, got %+v", activeDiff.Files)
	}
	close(turn2Hold)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	tbMustf(t, tbDrop1(runGit(context.Background(), repo, nil, "gc", "--prune=now")), "second git gc --prune=now: %v")
	land2, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil || !land2.Landed || !land2.RemovedWorktree || len(land2.AppliedFiles) != 1 || land2.AppliedFiles[0] != "t2.txt", "unexpected land2: %+v err=%v", land2, err)
	if got, _ := os.ReadFile(filepath.Join(repo, "t1.txt")); string(got) != "turn1\n" {
		t.Fatalf("t1.txt missing after land2: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "t2.txt")); string(got) != "turn2\n" {
		t.Fatalf("t2.txt missing after land2: %q", string(got))
	}
}
func TestLandTaskConcurrentRaceAndTaskOpMutualExclusion(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"base.txt": []byte("init\n")})
	th := &taskTestHarness{
		kind: "landrace",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			fname := fmt.Sprintf("worker_%s.txt", opts.Prompt)
			err := os.WriteFile(filepath.Join(opts.Bot.Workspace, fname), []byte("data-"+opts.Prompt+"\n"), 0o644)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, err
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	const workers = 6
	taskIDs := make([]string, workers)
	for i := 0; i < workers; i++ {
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: fmt.Sprintf("w%d", i), Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
		tbFailIf(t, err != nil, "spawn worker %d: %v", i, err)
		taskIDs[i] = tk.ID
	}
	for _, id := range taskIDs {
		tbMust(t, tbDrop1(h.WaitTask(context.Background(), id)))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i, id := range taskIDs {
		wg.Add(1)
		go func(idx int, tid string) {
			defer wg.Done()
			res, err := h.LandTaskWithOptions(context.Background(), tid, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
			if err != nil {
				errs[idx] = err
				return
			}
			tbIf(!res.Landed || !res.RemovedWorktree, func() { errs[idx] = fmt.Errorf("unexpected land result: %+v", res) })
		}(i, id)
	}
	wg.Wait()
	for i, err := range errs {
		tbFailIf(t, err != nil, "concurrent LandTask worker %d failed: %v", i, err)
		wantFile := filepath.Join(repo, fmt.Sprintf("worker_w%d.txt", i))
		if got, rerr := os.ReadFile(wantFile); rerr != nil || string(got) != fmt.Sprintf("data-w%d\n", i) {
			t.Fatalf("missing or corrupted %s: %q err=%v", wantFile, string(got), rerr)
		}
	}
	tkBusy, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "busy", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tkBusy.ID)))
	release, err := h.AcquireTaskOp(tkBusy.ID, "retire", true)
	tbFailIf(t, err != nil, "AcquireTaskOp: %v", err)
	if _, err := h.LandTask(context.Background(), tkBusy.ID, false); err == nil || !strings.Contains(err.Error(), "retire in progress") {
		release()
		t.Fatalf("expected LandTask blocked by active taskOp, got %v", err)
	}
	if _, err := h.RollbackTask(context.Background(), tkBusy.ID, false); err == nil || !strings.Contains(err.Error(), "retire in progress") {
		release()
		t.Fatalf("expected RollbackTask blocked by active taskOp, got %v", err)
	}
	if _, err := h.SendToTask(context.Background(), tkBusy.ID, "ping"); err == nil || !strings.Contains(err.Error(), "retire is in progress") {
		release()
		t.Fatalf("expected SendToTask blocked by active taskOp, got %v", err)
	}
	newModel := "m2"
	if _, err := h.UpdateTask(context.Background(), tkBusy.ID, TaskUpdate{Model: &newModel}); err == nil || !strings.Contains(err.Error(), "retire is in progress") {
		release()
		t.Fatalf("expected UpdateTask blocked by active taskOp, got %v", err)
	}
	release()
}
func TestGitConfigPollutionAndEnvScrubbingImmunity(t *testing.T) {
	fakeHome := t.TempDir()
	hookDir := filepath.Join(fakeHome, "evil-hooks")
	tbMust(t, os.MkdirAll(hookDir, 0o755))
	for _, hook := range []string{"post-checkout", "pre-commit"} {
		p := filepath.Join(hookDir, hook)
		tbMust(t, os.WriteFile(p, []byte("#!/bin/sh\necho hook-fail >&2\nexit 1\n"), 0o755))
	}
	gitconfig := fmt.Sprintf(
		`[diff]
	noprefix = true
[apply]
	whitespace = error
[status]
	showUntrackedFiles = no
[core]
	hooksPath = %s
[commit]
	gpgsign = true
`,
		hookDir,
	)
	tbMust(t, os.WriteFile(filepath.Join(fakeHome, ".gitconfig"), []byte(gitconfig), 0o644))
	t.Setenv("HOME", fakeHome)
	t.Setenv("GIT_DIR", "/nonexistent/poison-git-dir")
	t.Setenv("GIT_WORK_TREE", "/nonexistent/poison-work-tree")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'diff.noprefix=true'")
	repo := initWorktreeTestRepo(t, map[string][]byte{"ws.txt": []byte("hello\n")})
	_, _ = runGit(context.Background(), repo, nil, "config", "diff.noprefix", "true")
	_, _ = runGit(context.Background(), repo, nil, "config", "apply.whitespace", "error")
	_, _ = runGit(context.Background(), repo, nil, "config", "status.showUntrackedFiles", "no")
	tbMust(t, os.WriteFile(filepath.Join(repo, "dirty_untracked.txt"), []byte("wip  \n"), 0o644))
	th := &taskTestHarness{
		kind: "polluted",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "ws.txt"), []byte("hello   \ntrailing whitespace   \n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "brand_new.txt"), []byte("untracked in wt  \n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit", Isolation: state.TaskIsolationWorktree, IncludeDirty: true, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask failed under polluted gitconfig: %v", err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	if got, err := os.ReadFile(filepath.Join(tk.WorktreePath, "dirty_untracked.txt")); err != nil || string(got) != "wip  \n" {
		t.Fatalf("expected dirty_untracked.txt copied via includeDirty despite showUntrackedFiles=no, got %q err=%v", string(got), err)
	}
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	tbFailIf(t, err != nil, "GetTaskDiff failed under polluted gitconfig: %v", err)
	tbLazyF(t, !strings.Contains(diff.Patch, "a/ws.txt") || !strings.Contains(diff.Patch, "b/ws.txt"), "expected standard a/ b/ diff prefixes despite diff.noprefix=true:\n%s", func() []any { return []any{diff.Patch} })
	landRes, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil || !landRes.Landed || len(landRes.AppliedFiles) != 2, "LandTask failed under polluted gitconfig: res=%+v err=%v", landRes, err)
}
func TestPebbleSecretFilesExcludedFromIncludeDirtyDiffAndLand(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"main.go": []byte("package main\n")})
	writeFile := func(base, rel, body string) {
		p := filepath.Join(base, rel)
		tbMust(t, os.MkdirAll(filepath.Dir(p), 0o755))
		tbMust(t, os.WriteFile(p, []byte(body), 0o644))
	}
	writeFile(repo, ".pebble/context.json", `{"token":"secret"}`)
	writeFile(repo, "opencode.json", `{"mcp":"secret"}`)
	writeFile(repo, ".agents/mcp_config.json", `{"secret":true}`)
	writeFile(repo, ".pi/mcp.json", `{"secret":true}`)
	writeFile(repo, "_shared/USER.md", "shared")
	writeFile(repo, ".agents/rules/pebble.md", "rule")
	writeFile(repo, "CLAUDE.md", "user claude doc\n")
	writeFile(repo, "user_wip.txt", "real user dirty\n")
	th := &taskTestHarness{
		kind: "secretcheck",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			writeFile(opts.Bot.Workspace, ".pebble/runtime.json", `{"tok":"wt-secret"}`)
			writeFile(opts.Bot.Workspace, "sub/opencode.json", `{"tok":"nested-secret"}`)
			writeFile(opts.Bot.Workspace, "feature.go", "package main\n// feat\n")
			writeFile(opts.Bot.Workspace, "CLAUDE.md", "user claude doc\nupdated\n")
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "work", Isolation: state.TaskIsolationWorktree, IncludeDirty: true, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask: %v", err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	for _, secretRel := range []string{"opencode.json", ".agents/mcp_config.json", ".pi/mcp.json", "_shared/USER.md", ".agents/rules/pebble.md"} {
		if _, err := os.Stat(filepath.Join(tk.WorktreePath, secretRel)); !os.IsNotExist(err) {
			t.Fatalf("excluded Pebble file %q leaked into worktree via includeDirty", secretRel)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(tk.WorktreePath, "user_wip.txt")); string(got) != "real user dirty\n" {
		t.Fatalf("expected user_wip.txt preserved in worktree, got %q", string(got))
	}
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	tbFailIf(t, err != nil, "GetTaskDiff: %v", err)
	gotPaths := make([]string, 0, len(diff.Files))
	for _, f := range diff.Files {
		gotPaths = append(gotPaths, f.Path)
	}
	tbFailIf(t, len(gotPaths) != 2 || !slices.Contains(gotPaths, "feature.go") || !slices.Contains(gotPaths, "CLAUDE.md"), "expected only [feature.go, CLAUDE.md] in diff, got %+v", gotPaths)
	landRes, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil || !landRes.Landed, "LandTask: res=%+v err=%v", landRes, err)
	if _, err := os.Stat(filepath.Join(repo, "sub", "opencode.json")); !os.IsNotExist(err) {
		t.Fatal("sub/opencode.json leaked into main repo on LandTask")
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "CLAUDE.md")); string(got) != "user claude doc\nupdated\n" {
		t.Fatalf("user CLAUDE.md edit should be landed, got %q", string(got))
	}
}
func TestCancelTaskAndRollbackOnCurrentIsolation(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"tracked.txt": []byte("original\n"), "user.txt": []byte("base\n")})
	tbMust(t, os.WriteFile(filepath.Join(repo, "user.txt"), []byte("user draft\n"), 0o644))
	edited := make(chan struct{})
	var editedOnce sync.Once
	th := &taskTestHarness{
		kind: "curcancel",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "tracked.txt"), []byte("partial edit before cancel\n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "partial_new.txt"), []byte("half written\n"), 0o644); err != nil {
				return nil, err
			}
			editedOnce.Do(func() { close(edited) })
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit and block", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-edited
	cancelled, err := h.CancelTask(tk.ID)
	tbFailIf(t, err != nil || cancelled.Status != state.TaskStatusCancelled, "CancelTask: %+v err=%v", cancelled, err)
	h.waitTaskRunStopped(tk.ID, 5*time.Second)
	afterCancel, err := h.GetTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, afterCancel.Status != state.TaskStatusCancelled, "expected status=cancelled preserved, got %q", afterCancel.Status)
	tbFailNowIf(t, afterCancel.CheckpointRef == "", "expected CheckpointRef captured on cancelled current-isolation turn")
	rb, err := h.RollbackTask(context.Background(), tk.ID, false)
	tbFailIf(t, err != nil || !rb.RolledBack, "RollbackTask after cancel failed: %+v err=%v", rb, err)
	if got, _ := os.ReadFile(filepath.Join(repo, "tracked.txt")); string(got) != "original\n" {
		t.Fatalf("tracked.txt not restored: %q", string(got))
	}
	if _, err := os.Stat(filepath.Join(repo, "partial_new.txt")); !os.IsNotExist(err) {
		t.Fatal("partial_new.txt should have been removed by rollback")
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "user.txt")); string(got) != "user draft\n" {
		t.Fatalf("pre-existing user.txt draft was clobbered: %q", string(got))
	}
}
func TestTargetBranchIntegrationLandingCommitAndCleanup(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("root\n")})
	origMainHead, _ := runGit(context.Background(), repo, nil, "rev-parse", "HEAD")
	curMainBranch, _ := runGit(context.Background(), repo, nil, "symbolic-ref", "--short", "HEAD")
	th := &taskTestHarness{
		kind: "targetbr",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			fname := opts.Prompt + ".txt"
			err := os.WriteFile(filepath.Join(opts.Bot.Workspace, fname), []byte("from "+opts.Prompt+"\n"), 0o644)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, err
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	if _, _, err := h.EnsureRippleTargetWorktree(context.Background(), repo, "rpl_conflict", curMainBranch); err == nil {
		t.Fatalf("expected error when targetBranch %q is already checked out in main repo", curMainBranch)
	}
	targetBranch := "feat/ripple-integration"
	ripple, err := store.CreateRipple(state.Ripple{BotID: "ops", Title: "Integration Test", Goal: "Land to branch", Workdir: repo, RepoRoot: repo, TargetBranch: targetBranch})
	tbMust(t, err)
	wtPath, created, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, targetBranch)
	tbFailIf(t, err != nil || !created || wtPath == "", "EnsureRippleTargetWorktree first call: wt=%q created=%v err=%v", wtPath, created, err)
	wtPath2, created2, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, targetBranch)
	tbFailIf(t, err != nil || created2 || evalCleanPath(wtPath2) != evalCleanPath(wtPath), "EnsureRippleTargetWorktree reuse: wt=%q created=%v err=%v", wtPath2, created2, err)
	ripple.TargetWorktreePath = wtPath
	tbMust(t, store.UpdateRipple(ripple))
	tk1, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "alpha", RippleID: ripple.ID, Alias: "api-author", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask worker 1: %v", err)
	tbLazyF(t, !strings.HasPrefix(tk1.WorktreeBranch, "pebble/") || !strings.Contains(tk1.WorktreeBranch, "api-author"), "expected readable ripple branch name, got %q", func() []any { return []any{tk1.WorktreeBranch} })
	tk2, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "beta", RippleID: ripple.ID, Alias: "api-author", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask colliding alias: %v", err)
	tbFailIf(t, tk2.WorktreeBranch == tk1.WorktreeBranch || !strings.HasPrefix(tk2.WorktreeBranch, "pebble/"), "expected distinct collision-fallback branch, got %q vs %q", tk2.WorktreeBranch, tk1.WorktreeBranch)
	for _, id := range []string{tk1.ID, tk2.ID} {
		wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cur, err := h.WaitTask(wctx, id)
		cancel()
		tbFailIf(t, err != nil || cur.Status != state.TaskStatusCompleted, "ripple member completed %s: task=%+v err=%v", id, cur, err)
	}
	res1, err := h.LandTask(context.Background(), tk1.ID, true)
	tbFailIf(t, err != nil || !res1.Landed || res1.TargetBranch != targetBranch || res1.CommitSHA == "", "LandTask worker 1 to targetBranch: res=%+v err=%v", res1, err)
	res2, err := h.LandTask(context.Background(), tk2.ID, true)
	tbFailIf(t, err != nil || !res2.Landed || res2.TargetBranch != targetBranch || res2.CommitSHA == "" || res2.CommitSHA == res1.CommitSHA, "LandTask worker 2 to targetBranch: res=%+v err=%v", res2, err)
	curHead, _ := runGit(context.Background(), repo, nil, "rev-parse", "HEAD")
	mainStatus, _ := runGit(context.Background(), repo, nil, "status", "--porcelain", "-unormal")
	tbFailIf(t, curHead != origMainHead || mainStatus != "", "main repo was modified by targetBranch landing: head=%s vs %s status=%q", curHead, origMainHead, mainStatus)
	tbMustf(t, h.CleanupRippleTargetWorktree(context.Background(), repo, wtPath), "CleanupRippleTargetWorktree: %v")
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected integration worktree dir removed: %s", wtPath)
	}
	branchHead, err := runGit(context.Background(), repo, nil, "rev-parse", "--verify", "refs/heads/"+targetBranch)
	tbLazyF(t, err != nil || branchHead != res2.CommitSHA, "expected targetBranch %q preserved at %s, got %q err=%v", func() []any { return []any{targetBranch, res2.CommitSHA, branchHead, err} })
	if content, err := runGit(context.Background(), repo, nil, "show", targetBranch+":alpha.txt"); err != nil || content != "from alpha" {
		t.Fatalf("expected alpha.txt committed on targetBranch, got %q err=%v", content, err)
	}
	if content, err := runGit(context.Background(), repo, nil, "show", targetBranch+":beta.txt"); err != nil || content != "from beta" {
		t.Fatalf("expected beta.txt committed on targetBranch, got %q err=%v", content, err)
	}
}
func TestWorktreeSetupCmdSuccessFailureAndCancelRace(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("hello\n")})
	var ranTasks sync.Map
	th := &taskTestHarness{
		kind: "setupcmd",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			ranTasks.Store(opts.Prompt, true)
			data, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, ".setup_marker"))
			if err != nil {
				return nil, fmt.Errorf("missing setup marker: %w", err)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "saw:" + strings.TrimSpace(string(data))}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "with-setup", Isolation: state.TaskIsolationWorktree, SetupCmd: "printf 'bootstrapped' > .setup_marker", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask with SetupCmd: %v", err)
	done, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted || done.Output != "saw:bootstrapped", "unexpected task with setup cmd: %+v err=%v", done, err)
	branchesBefore, _ := runGit(context.Background(), repo, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/pebble/")
	_, err = h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "failing-setup", Isolation: state.TaskIsolationWorktree, SetupCmd: "echo setup-boom >&2; exit 42", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "setup-boom"), "expected setup failure error containing setup-boom, got %v", err)
	branchesAfter, _ := runGit(context.Background(), repo, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/pebble/")
	tbFailIf(t, branchesAfter != branchesBefore, "failed setup_cmd leaked branch: before=%q after=%q", branchesBefore, branchesAfter)
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	markerFile, spawnDone := filepath.Join(t.TempDir(), "setup_started"), make(chan struct{})
	var spawnTask *state.BotTask
	var spawnErr error
	go func() {
		defer close(spawnDone)
		spawnTask, spawnErr = h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "cancel-during-prepare", Isolation: state.TaskIsolationWorktree, SetupCmd: fmt.Sprintf("touch %q && sleep 0.4", markerFile), Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	}()
	waitForHubCondition(t, 5*time.Second, func() bool {
		_, err := os.Stat(markerFile)
		return err == nil
	}, "setup_cmd started")
	var raceTaskID string
	tasks, _ := store.ListBotTasks("ops", state.TaskListFilter{Limit: 20})
	for _, item := range tasks {
		if item.Prompt == "cancel-during-prepare" {
			raceTaskID = item.ID
			break
		}
	}
	tbFailNowIf(t, raceTaskID == "", "failed to find in-flight prepare task in store")
	tbMustf(t, tbDrop1(h.CancelTask(raceTaskID)), "CancelTask during prepare: %v")
	<-spawnDone
	tbFailIf(t, !errors.Is(spawnErr, context.Canceled), "expected context.Canceled from cancelled SpawnTask, got: %v", spawnErr)
	tbFailIf(t, spawnTask != nil, "expected nil task from cancelled SpawnTask, got %+v", spawnTask)
	cancelledCur, okCur, errCur := store.GetBotTask(raceTaskID)
	tbFailIf(t, errCur != nil || !okCur || cancelledCur.Status != state.TaskStatusCancelled || cancelledCur.WorktreePath != "", "expected cancelled task with cleared WorktreePath in store, got %+v ok=%v err=%v", cancelledCur, okCur, errCur)
	if _, ran := ranTasks.Load("cancel-during-prepare"); ran {
		t.Fatal("runBotTask must NOT execute when task was cancelled during prepareTaskIsolation")
	}
	wtDir := filepath.Join(h.stateDir(), "worktrees", sanitizeTaskPathSegment(raceTaskID))
	if _, err := os.Stat(wtDir); !os.IsNotExist(err) {
		t.Fatalf("worktree dir %s leaked after cancel during prepare", wtDir)
	}
drain:
	for {
		select {
		case ev := <-subCh:
			if ev.Type == "task_created" {
				if bt, ok := ev.Payload.(state.BotTask); ok && bt.ID == raceTaskID {
					t.Fatal("task_created must NOT be emitted when cancelled during prepareTaskIsolation")
				}
			}
		default:
			break drain
		}
	}
}
func TestWorktreeInventoryPruneRemoveAndStartupGC(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("hello\n")})
	th := &taskTestHarness{
		kind: "gctest",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "dirty-task" {
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("important\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	h.waitStartupGC()
	cleanTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "clean-task", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	dirtyTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "dirty-task", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), cleanTk.ID)))
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), dirtyTk.ID)))
	cleanOrphanPath, dirtyOrphanPath := filepath.Join(h.stateDir(), "worktrees", "orphan_clean_wt"), filepath.Join(h.stateDir(), "worktrees", "orphan_dirty_wt")
	tbMust(t, tbDrop1(runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-orphan_clean_wt", cleanOrphanPath, "HEAD")))
	tbMust(t, tbDrop1(runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-orphan_dirty_wt", dirtyOrphanPath, "HEAD")))
	tbMust(t, os.WriteFile(filepath.Join(dirtyOrphanPath, "unsaved.txt"), []byte("keep me\n"), 0o644))
	ripple, err := store.CreateRipple(state.Ripple{BotID: "ops", Title: "Live Target", Goal: "Protected", RepoRoot: repo, TargetBranch: "pebble/protected-target"})
	tbMust(t, err)
	targetWT, _, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, "pebble/protected-target")
	tbMust(t, err)
	ripple.TargetWorktreePath = targetWT
	tbMust(t, store.UpdateRipple(ripple))
	all, err := h.ListWorktrees(context.Background(), "", "", "")
	tbFailIf(t, err != nil, "ListWorktrees: %v", err)
	byID := make(map[string]WorktreeEntry, len(all))
	for _, e := range all {
		byID[e.ID] = e
	}
	tbFailIf(t, byID[cleanTk.ID].State != WorktreeStateTerminalClean || byID[cleanTk.ID].DirtyFiles != 0, "expected cleanTk terminal_clean, got %+v", byID[cleanTk.ID])
	tbFailIf(t, byID[dirtyTk.ID].State != WorktreeStateTerminalDirty || byID[dirtyTk.ID].DirtyFiles != 1, "expected dirtyTk terminal_dirty(1), got %+v", byID[dirtyTk.ID])
	tbFailIf(t, byID["orphan:worktree:orphan_clean_wt"].State != WorktreeStateOrphan || byID["orphan:worktree:orphan_clean_wt"].DirtyFiles != 0, "expected clean orphan, got %+v", byID["orphan:worktree:orphan_clean_wt"])
	tbFailIf(t, byID["orphan:worktree:orphan_dirty_wt"].State != WorktreeStateOrphan || byID["orphan:worktree:orphan_dirty_wt"].DirtyFiles != 1, "expected dirty orphan(1), got %+v", byID["orphan:worktree:orphan_dirty_wt"])
	if _, leaked := byID["orphan:worktree:ripple-"+sanitizeTaskPathSegment(ripple.ID)]; leaked {
		t.Fatal("Ripple TargetWorktreePath must NOT be reported as an orphan")
	}
	dryRes, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{DryRun: true, IncludeDirty: false})
	tbFailIf(t, err != nil, "PruneWorktrees dryRun: %v", err)
	tbLazyF(t, len(dryRes.Removed) != 2, "expected 2 entries in dry-run removed (cleanTk + cleanOrphan), got %+v", func() []any { return []any{dryRes.Removed} })
	pruneRes, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{IncludeDirty: false})
	tbFailIf(t, err != nil, "PruneWorktrees: %v", err)
	tbFailIf(t, len(pruneRes.Removed) != 2 || len(pruneRes.Errors) != 0, "unexpected PruneWorktrees result: %+v", pruneRes)
	if _, err := os.Stat(cleanTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected cleanTk worktree removed")
	}
	if _, err := os.Stat(cleanOrphanPath); !os.IsNotExist(err) {
		t.Fatal("expected clean orphan worktree removed")
	}
	tbMustf(t, tbDrop1(os.Stat(dirtyTk.WorktreePath)), "terminal_dirty worktree must be preserved: %v")
	tbMustf(t, tbDrop1(os.Stat(dirtyOrphanPath)), "dirty orphan worktree must be preserved: %v")
	tbMustf(t, tbDrop1(os.Stat(targetWT)), "Ripple target worktree must be preserved: %v")
	tbFailNowIf(t, tbDrop1(h.RemoveWorktree(context.Background(), dirtyTk.ID, false)) == nil, "expected RemoveWorktree without force to reject dirty worktree")
	tbMustf(t, tbDrop1(h.RemoveWorktree(context.Background(), dirtyTk.ID, true)), "RemoveWorktree(force=true) failed: %v")
	if _, err := os.Stat(dirtyTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected dirtyTk worktree removed after force=true")
	}
	pruneDirty, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{OrphanOnly: true, IncludeDirty: true})
	tbFailIf(t, err != nil || len(pruneDirty.Removed) != 1, "expected dirty orphan pruned with IncludeDirty=true, got %+v err=%v", pruneDirty, err)
}
func TestWorktreeSecurityBoundariesAndHelpers(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	privWS, pubWS := filepath.Join(tmp, "workspaces", "secret-bot"), filepath.Join(tmp, "workspaces", "ops")
	_ = os.MkdirAll(filepath.Join(privWS, "nested"), 0o755)
	_ = os.MkdirAll(pubWS, 0o755)
	th := &taskTestHarness{
		kind: "secfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots = []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: pubWS, Harness: "secfake"}, {ID: "secret", Name: "Secret", Workspace: privWS, Harness: "secfake", PrivateSessions: true}}
	})
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", CallerBotID: "ops", Prompt: "peek", Workdir: filepath.Join(privWS, "nested"), Delivery: state.TaskDeliverySilent, AllowNonWake: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when callerBot accesses private bot workspace, got %v", err)
	}
	for _, bad := range []string{"foo..bar", "evil.lock", "a..b.lock", "...lock", "-leading"} {
		seg := sanitizeTaskPathSegment(bad)
		tbFailIf(t, strings.Contains(seg, "..") || strings.HasSuffix(strings.ToLower(seg), ".lock") || strings.HasPrefix(seg, "-") || seg == "", "sanitizeTaskPathSegment(%q) = %q is invalid", bad, seg)
	}
	sd := h.stateDir()
	tbFailNowIf(t, isWithinManagedTaskDir(sd, sd) || isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees")) || isWithinManagedTaskDir(sd, filepath.Join(sd, "task-dirs")) || isWithinManagedTaskDir(sd, pubWS) || isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees", "..", "other")), "isWithinManagedTaskDir allowed unmanaged or root directory")
	tbFailNowIf(t, !isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees", "tsk_1")) || !isWithinManagedTaskDir(sd, filepath.Join(sd, "task-dirs", "tsk_2")), "isWithinManagedTaskDir rejected valid managed task directory")
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("x\n")})
	dotdotSub := filepath.Join(repo, "..foo", "empty_sub")
	tbMust(t, os.MkdirAll(dotdotSub, 0o755))
	wtDir := filepath.Join(sd, "worktrees", "execdir_test")
	tbMust(t, os.MkdirAll(wtDir, 0o755))
	gotExec, wantExec := h.effectiveTaskExecDir(state.BotTask{Isolation: state.TaskIsolationWorktree, Workdir: dotdotSub, WorktreePath: wtDir}, repo), filepath.Join(wtDir, "..foo", "empty_sub")
	tbFailIf(t, evalCleanPath(gotExec) != evalCleanPath(wantExec), "effectiveTaskExecDir = %q, want %q", gotExec, wantExec)
	if info, err := os.Stat(gotExec); err != nil || !info.IsDir() {
		t.Fatalf("expected missing empty subdirectory materialized inside worktree: %v", err)
	}
	s := []byte("hello 世界!")
	for cut := 1; cut <= len(s); cut++ {
		trimmed := trimIncompleteUTF8(s[:cut])
		tbFailIf(t, !utf8.Valid(trimmed), "trimIncompleteUTF8(s[:%d]) produced invalid UTF-8: %x", cut, trimmed)
	}
}
func TestLandTaskRejectsGitlinkSubmodule(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("root\n")})
	th := &taskTestHarness{
		kind: "gitlink",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			nested := filepath.Join(opts.Bot.Workspace, "vendor", "sub")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				return nil, err
			}
			if _, err := runGit(context.Background(), nested, nil, "init"); err != nil {
				return nil, err
			}
			_, _ = runGit(context.Background(), nested, nil, "config", "user.name", "T")
			_, _ = runGit(context.Background(), nested, nil, "config", "user.email", "t@t")
			if err := os.WriteFile(filepath.Join(nested, "sub.txt"), []byte("v1\n"), 0o644); err != nil {
				return nil, err
			}
			if _, err := runGit(context.Background(), nested, nil, "add", "sub.txt"); err != nil {
				return nil, err
			}
			if _, err := runGit(context.Background(), nested, nil, "-c", "commit.gpgsign=false", "commit", "-m", "sub init"); err != nil {
				return nil, err
			}
			if _, err := runGit(context.Background(), opts.Bot.Workspace, nil, "add", "vendor/sub"); err != nil {
				return nil, err
			}
			if _, err := runGit(context.Background(), opts.Bot.Workspace, nil, "-c", "commit.gpgsign=false", "commit", "-m", "add gitlink"); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "submod", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	if _, err := h.LandTask(context.Background(), tk.ID, false); err == nil || !strings.Contains(err.Error(), "submodule/gitlink") {
		t.Fatalf("expected gitlink rejection error, got %v", err)
	}
	untrackedNested := filepath.Join(tk.WorktreePath, "scratch-nested-repo")
	tbMust(t, os.MkdirAll(untrackedNested, 0o755))
	tbMust(t, tbDrop1(runGit(context.Background(), untrackedNested, nil, "init")))
	tbMustf(t, tbDrop1(h.RollbackTask(context.Background(), tk.ID, false)), "RollbackTask(false) with nested git repo failed: %v")
	if _, err := os.Stat(untrackedNested); !os.IsNotExist(err) {
		t.Fatal("expected untracked nested git repo removed by git clean -ffd")
	}
}
func TestHubStartupGCPrunesCleanOrphanAndPreservesDirtyOrphan(t *testing.T) {
	t.Parallel()
	repo, tmp := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("init\n")}), t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	wtRoot := filepath.Join(tmp, "worktrees")
	tbMust(t, os.MkdirAll(wtRoot, 0o755))
	cleanOrphan, dirtyOrphan := filepath.Join(wtRoot, "crash_clean"), filepath.Join(wtRoot, "crash_dirty")
	tbMust(t, tbDrop1(runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-crash_clean", cleanOrphan, "HEAD")))
	tbMust(t, tbDrop1(runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-crash_dirty", dirtyOrphan, "HEAD")))
	tbMust(t, os.WriteFile(filepath.Join(dirtyOrphan, "unsaved.go"), []byte("package main\n"), 0o644))
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "startupgc",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repo, Harness: "startupgc"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		_, err := os.Stat(cleanOrphan)
		return os.IsNotExist(err)
	}, "startup GC removes clean crash-orphan")
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(dirtyOrphan, "unsaved.go"))), "startup GC must NOT touch dirty orphan: %v")
}
func TestLandTaskStreamsBeyondDiffPreviewCap(t *testing.T) {
	repo, bigPayload := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("init\n")}), bytes.Repeat([]byte("A"), 64*1024)
	th := &taskTestHarness{
		kind: "streamland",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, os.WriteFile(filepath.Join(opts.Bot.Workspace, "large.txt"), bigPayload, 0o644)
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "big", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	origCap := maxTaskDiffBytes
	maxTaskDiffBytes = 256
	defer func() { maxTaskDiffBytes = origCap }()
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	tbLazyF(t, err != nil || !diff.Truncated, "expected truncated preview diff, got trunc=%v err=%v", func() []any { return []any{diff != nil && diff.Truncated, err} })
	res, err := h.LandTaskWithOptions(context.Background(), tk.ID, TaskLandOptions{RemoveWorktree: true, LandToMain: true})
	tbFailIf(t, err != nil || !res.Landed, "streaming LandTask failed under small maxTaskDiffBytes: res=%+v err=%v", res, err)
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(repo, "large.txt"))), "expected large.txt present: %v")
	got, err := os.ReadFile(filepath.Join(repo, "large.txt"))
	tbFailIf(t, err != nil || !bytes.Equal(got, bigPayload), "landed large.txt mismatch: len=%d err=%v", len(got), err)
}
func TestPeriodicWorktreeGCAndTempDirTTL(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("init\n")})
	th := &taskTestHarness{
		kind: "periodicgc",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "dirty-wt":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unsaved.go"), []byte("package main\n"), 0o644)
			case "temp-with-files":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "report.csv"), []byte("a,b\n1,2\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	ctx := context.Background()
	cleanTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "clean-wt", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	dirtyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "dirty-wt", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	tempFilesTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "temp-with-files", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	tempEmptyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "temp-empty", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	for _, id := range []string{cleanTk.ID, dirtyTk.ID, tempFilesTk.ID, tempEmptyTk.ID} {
		tbMust(t, tbDrop1(h.WaitTask(ctx, id)))
	}
	ripple, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Active", Goal: "Wait", Workdir: repo})
	tbMust(t, err)
	waitingMembers, err := h.AddRippleMembers(ctx, ripple.ID, RippleAddMembersRequest{Alias: "sleeper", Role: state.TaskRoleWorker, Brief: "sleep"})
	tbFailIf(t, err != nil || len(waitingMembers) != 1, "AddRippleMembers: %v", err)
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cur, err := h.WaitTask(wctx, waitingMembers[0].ID)
	cancel()
	tbFailIf(t, err != nil || cur.Status != state.TaskStatusCompleted, "completed active ripple member: task=%+v err=%v", cur, err)
	entries, err := h.ListWorktrees(ctx, "ops", "", "")
	tbMust(t, err)
	byID := make(map[string]WorktreeEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	tbFailIf(t, byID[tempFilesTk.ID].State != WorktreeStateTerminalClean || byID[tempFilesTk.ID].DirtyFiles != 0, "expected non-empty terminal temp_dir to be terminal_clean(0), got %+v", byID[tempFilesTk.ID])
	baseNow := time.Now().UTC()
	res30m, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(30*time.Minute), false)
	tbFailIf(t, err != nil || len(res30m.Removed) != 0, "at T+30m expected 0 removals, got %+v err=%v", res30m, err)
	res2h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(2*time.Hour), false)
	tbFailIf(t, err != nil, "runWorktreeGCPassAt(2h): %v", err)
	removed2h := make(map[string]bool)
	for _, e := range res2h.Removed {
		removed2h[e.ID] = true
	}
	tbLazyF(t, !removed2h[cleanTk.ID] || !removed2h[tempEmptyTk.ID], "expected cleanTk and tempEmptyTk removed at T+2h, got %+v", func() []any { return []any{res2h.Removed} })
	tbLazyF(t, removed2h[tempFilesTk.ID] || removed2h[dirtyTk.ID] || removed2h[waitingMembers[0].ID], "must NOT remove non-empty temp_dir, dirty worktree, or waiting member at T+2h: %+v", func() []any { return []any{res2h.Removed} })
	if _, err := os.Stat(cleanTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected cleanTk worktree removed from disk")
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+cleanTk.WorktreeBranch); err == nil {
		t.Fatalf("expected cleanTk branch %q deleted", cleanTk.WorktreeBranch)
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(tempFilesTk.WorktreePath, "report.csv"))), "expected non-empty temp_dir preserved within 24h TTL: %v")
	res25h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(25*time.Hour), false)
	tbFailIf(t, err != nil, "runWorktreeGCPassAt(25h): %v", err)
	tbLazyF(t, len(res25h.Removed) != 1 || res25h.Removed[0].ID != tempFilesTk.ID, "expected only tempFilesTk removed at T+25h, got %+v", func() []any { return []any{res25h.Removed} })
	if _, err := os.Stat(tempFilesTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected expired temp_dir removed at T+25h")
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(dirtyTk.WorktreePath, "unsaved.go"))), "terminal_dirty worktree must NEVER be pruned by background GC: %v")
	tbMustf(t, tbDrop1(os.Stat(waitingMembers[0].WorktreePath)), "waiting member worktree must NEVER be pruned by background GC: %v")
	landRes, err := h.LandTask(ctx, waitingMembers[0].ID, true)
	tbFailIf(t, err != nil || !landRes.Landed || !landRes.RemovedWorktree, "direct LandTask(removeWorktree=true) on waiting member failed: %+v err=%v", landRes, err)
	if afterLand, _, _ := store.GetBotTask(waitingMembers[0].ID); afterLand.Status != state.TaskStatusCompleted || afterLand.WorktreePath != "" {
		t.Fatalf("expected direct LandTask(removeWorktree=true) to complete waiting ripple member, got %+v", afterLand)
	}
}
func TestCurrentIsolationHiddenRefsCleanupGCAndDeleteBot(t *testing.T) {
	t.Parallel()
	repo, delRepo := initWorktreeTestRepo(t, map[string][]byte{"app.txt": []byte("v1\n")}), initWorktreeTestRepo(t, map[string][]byte{"del.txt": []byte("keep-me\n")})
	th := &taskTestHarness{
		kind: "currefs",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "edit-in-current" {
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "app.txt"), []byte("v2-user-kept\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots = []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repo, Harness: "currefs"}, {ID: "tempbot", Name: "TempBot", Workspace: delRepo, Harness: "currefs"}}
	})
	h.waitStartupGC()
	ctx := context.Background()
	curTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "edit-in-current", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	doneCur, err := h.WaitTask(ctx, curTk.ID)
	tbFailIf(t, err != nil || doneCur.Status != state.TaskStatusCompleted || doneCur.BaseRef == "" || doneCur.CheckpointRef == "", "expected completed current task with base+checkpoint refs, got %+v err=%v", doneCur, err)
	headSHA, _ := runGit(ctx, repo, nil, "rev-parse", "HEAD")
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "update-ref", "refs/pebble/checkpoints/orphan_ghost_ref", headSHA)))
	baseNow := time.Now().UTC()
	res2h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(2*time.Hour), false)
	tbFailIf(t, err != nil, "runWorktreeGCPassAt(2h): %v", err)
	tbFailIf(t, res2h.CleanedRefs < 1, "expected orphan hidden ref cleaned at T+2h, got CleanedRefs=%d", res2h.CleanedRefs)
	tbFailNowIf(t, tbDrop1(runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", "refs/pebble/checkpoints/orphan_ghost_ref")) == nil, "expected orphan hidden ref deleted")
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.CheckpointRef); err != nil {
		t.Fatal("expected recent current task checkpoint ref preserved at T+2h")
	}
	res25h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(25*time.Hour), false)
	tbFailIf(t, err != nil || res25h.CleanedRefs < 1, "expected current task refs cleaned at T+25h, got %+v err=%v", res25h, err)
	tbFailNowIf(t, tbDrop1(runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.BaseRef)) == nil, "expected current task base ref deleted at T+25h")
	tbFailNowIf(t, tbDrop1(runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.CheckpointRef)) == nil, "expected current task checkpoint ref deleted at T+25h")
	afterCur, _, _ := store.GetBotTask(doneCur.ID)
	tbFailIf(t, afterCur.BaseRef != "" || afterCur.CheckpointRef != "", "expected DB base_ref & checkpoint_ref cleared, got %+v", afterCur)
	if got, _ := os.ReadFile(filepath.Join(repo, "app.txt")); string(got) != "v2-user-kept\n" {
		t.Fatalf("user workspace file must NEVER be modified by ref GC, got %q", string(got))
	}
	curTk2, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "fresh-current", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	doneCur2, err := h.WaitTask(ctx, curTk2.ID)
	tbMust(t, err)
	pruneRes, err := h.PruneWorktrees(ctx, WorktreePruneRequest{BotID: "ops"})
	tbFailIf(t, err != nil || pruneRes.CleanedRefs < 1, "expected explicit PruneWorktrees to clean current task refs, got %+v err=%v", pruneRes, err)
	tbFailNowIf(t, tbDrop1(runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur2.CheckpointRef)) == nil, "expected doneCur2 checkpoint ref deleted by PruneWorktrees")
	delCur := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: "tempbot", Prompt: "bot-del-current", Isolation: state.TaskIsolationCurrent, Delivery: state.TaskDeliverySilent}))(t)
	doneDelCur := tbVal(h.WaitTask(ctx, delCur.ID))(t)
	delHead, _ := runGit(ctx, delRepo, nil, "rev-parse", "HEAD")
	tbMust(t, tbDrop1(runGit(ctx, delRepo, nil, "update-ref", "refs/pebble/base/tsk_base_only", delHead)))
	tbMust(t, tbDrop1(store.CreateBotTask(state.BotTask{ID: "tsk_base_only", BotID: "tempbot", Kind: state.TaskKindWorker, Prompt: "crashed before checkpoint", Status: state.TaskStatusFailed, Isolation: state.TaskIsolationCurrent, BaseRef: "refs/pebble/base/tsk_base_only"})))
	tbMustf(t, h.DeleteBot("tempbot"), "DeleteBot: %v")
	if refsOut, _ := runGit(ctx, delRepo, nil, "for-each-ref", "refs/pebble/"); strings.TrimSpace(refsOut) != "" {
		t.Fatalf("expected all refs/pebble/* cleaned on DeleteBot, remaining:\n%s", refsOut)
	}
	if got, _ := os.ReadFile(filepath.Join(delRepo, "del.txt")); string(got) != "keep-me\n" {
		t.Fatalf("DeleteBot must preserve user workspace files, got %q", string(got))
	}
	if afterDel, _, _ := store.GetBotTask(doneDelCur.ID); afterDel.BaseRef != "" || afterDel.CheckpointRef != "" {
		t.Fatalf("expected deleted bot current task refs cleared in DB, got %+v", afterDel)
	}
}
func TestWorktreeGCEdgeCasesPrunableMultiRepoStaleTargetAndInFlight(t *testing.T) {
	t.Parallel()
	mainRepo, extRepo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("main\n")}), initWorktreeTestRepo(t, map[string][]byte{"ext.txt": []byte("ext\n")})
	th := &taskTestHarness{
		kind: "edgegc",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = mainRepo })
	h.waitStartupGC()
	ctx, staleWT := context.Background(), filepath.Join(t.TempDir(), "vanished-wt")
	tbMust(t, tbDrop1(runGit(ctx, mainRepo, nil, "worktree", "add", "-b", "pebble/task-vanished", staleWT, "HEAD")))
	tbMust(t, os.RemoveAll(staleWT))
	tbMust(t, tbDrop1(store.CreateRipple(state.Ripple{BotID: "ops", Title: "External No Target", Goal: "Multi-repo discovery", Status: state.RippleStatusCompleted, Workdir: extRepo, RepoRoot: extRepo})))
	tbMust(t, tbDrop1(runGit(ctx, extRepo, nil, "branch", "pebble/ext-orphan")))
	extHead, _ := runGit(ctx, extRepo, nil, "rev-parse", "HEAD")
	tbMust(t, tbDrop1(runGit(ctx, extRepo, nil, "update-ref", "refs/pebble/base/ext_ghost", extHead)))
	staleRip, err := store.CreateRipple(state.Ripple{BotID: "ops", Title: "Stale Target", Goal: "Recover leaked target worktree", Status: state.RippleStatusCompleted, RepoRoot: mainRepo, TargetBranch: "pebble/user-target-branch", FinishedAt: time.Now().UTC().Add(-3 * time.Hour).Format(time.RFC3339Nano)})
	tbMust(t, err)
	staleTargetWT, _, err := h.EnsureRippleTargetWorktree(ctx, mainRepo, staleRip.ID, "pebble/user-target-branch")
	tbMust(t, err)
	staleRip.TargetWorktreePath = staleTargetWT
	tbMust(t, store.UpdateRipple(staleRip))
	inFlightID := "rpl_inflight_race"
	releaseInFlight := h.acquireInFlightManagedDir("ripple-" + sanitizeTaskPathSegment(inFlightID))
	inFlightWT, _, err := h.EnsureRippleTargetWorktree(ctx, mainRepo, inFlightID, "feat/inflight-target")
	if err != nil {
		releaseInFlight()
		t.Fatal(err)
	}
	defer func() {
		releaseInFlight()
		_ = h.CleanupRippleTargetWorktree(ctx, mainRepo, inFlightWT)
	}()
	entries, err := h.ListWorktrees(ctx, "", "", "")
	tbFailIf(t, err != nil, "ListWorktrees: %v", err)
	foundVanished, foundExtOrphan := false, false
	for _, e := range entries {
		tbIf(e.Branch == "pebble/task-vanished", func() { foundVanished = true })
		tbIf(e.Branch == "pebble/ext-orphan", func() { foundExtOrphan = true })
		tbFailIf(t, evalCleanPath(e.WorktreePath) == evalCleanPath(inFlightWT), "in-flight ripple target worktree must NOT be listed as orphan: %+v", e)
	}
	tbFailIf(t, !foundVanished || !foundExtOrphan, "expected vanished=%v and extOrphan=%v in ListWorktrees: %+v", foundVanished, foundExtOrphan, entries)
	tbMustf(t, tbDrop1(h.PruneWorktrees(ctx, WorktreePruneRequest{IncludeDirty: false})), "PruneWorktrees: %v")
	tbFailNowIf(t, tbDrop1(runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/task-vanished")) == nil, "expected pebble/task-vanished deleted after pruning prunable worktree")
	tbFailNowIf(t, tbDrop1(runGit(ctx, extRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/ext-orphan")) == nil, "expected external repo orphan branch pebble/ext-orphan deleted")
	tbFailNowIf(t, tbDrop1(runGit(ctx, extRepo, nil, "show-ref", "--verify", "--quiet", "refs/pebble/base/ext_ghost")) == nil, "expected external repo orphan hidden ref deleted")
	if _, err := os.Stat(staleTargetWT); !os.IsNotExist(err) {
		t.Fatalf("expected stale terminal Ripple TargetWorktreePath removed: %s", staleTargetWT)
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/user-target-branch"); err != nil {
		t.Fatal("TargetBranch pebble/user-target-branch MUST be preserved!")
	}
	if gotRip, _, _ := store.GetRipple(staleRip.ID); gotRip.TargetWorktreePath != "" {
		t.Fatalf("expected staleRip.TargetWorktreePath cleared in DB, got %+v", gotRip)
	}
	tbMustf(t, tbDrop1(os.Stat(inFlightWT)), "in-flight ripple target worktree must remain intact: %v")
}
