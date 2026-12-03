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
	repo := t.TempDir()
	ctx := context.Background()
	if _, err := runGit(ctx, repo, nil, "init", "-b", "main"); err != nil {
		if _, err2 := runGit(ctx, repo, nil, "init"); err2 != nil {
			t.Fatal(err2)
		}
	}
	if _, err := runGit(ctx, repo, nil, "config", "user.name", "Test User"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, nil, "config", "user.email", "test@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		files = map[string][]byte{"README.md": []byte("hello\n")}
	}
	for rel, content := range files {
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runGit(ctx, repo, nil, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, nil, "-c", "commit.gpgsign=false", "commit", "-m", "chore: initial"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestLandTaskHappyPathDoubleLandAndTempDirRejection(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md":  []byte("hello\n"),
		"delete.txt": []byte("goodbye\n"),
	})
	binPayload := []byte{0x00, 0x01, 0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0xff}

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

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	// 1. Happy path: tracked edit, untracked file, binary file, deletion + Binary flag in GetTaskDiff.
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "edit-files",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	if err != nil {
		t.Fatalf("GetTaskDiff: %v", err)
	}
	var sawBin bool
	for _, f := range diff.Files {
		if f.Path == "bin.dat" && f.Binary {
			sawBin = true
		}
	}
	if !sawBin {
		t.Fatalf("expected bin.dat with Binary=true in diff, got %+v", diff.Files)
	}

	landRes, err := h.LandTask(context.Background(), tk.ID, true)
	if err != nil {
		t.Fatalf("LandTask: %v", err)
	}
	if !landRes.Landed || landRes.Clean || !landRes.RemovedWorktree || len(landRes.AppliedFiles) != 4 {
		t.Fatalf("unexpected LandTask result: %+v", landRes)
	}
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

	// 2. Double-land after worktree removal MUST be rejected.
	if _, err := h.LandTask(context.Background(), tk.ID, false); err == nil {
		t.Fatal("expected second LandTask after removal to fail")
	}
	if _, err := h.GetTaskDiff(context.Background(), tk.ID); err == nil {
		t.Fatal("expected GetTaskDiff after worktree removal to fail (must not fall back to main repo)")
	}
	if _, err := h.RollbackTask(context.Background(), tk.ID, false); err == nil {
		t.Fatal("expected RollbackTask(false) after worktree removal to fail")
	}

	// 3. Clean no-op land reports Clean=true.
	noopTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "noop",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), noopTk.ID); err != nil {
		t.Fatal(err)
	}
	noopRes, err := h.LandTask(context.Background(), noopTk.ID, true)
	if err != nil || !noopRes.Landed || !noopRes.Clean || !noopRes.RemovedWorktree {
		t.Fatalf("expected clean no-op land, got %+v err=%v", noopRes, err)
	}

	// 4. temp_dir task MUST reject LandTask, GetTaskDiff, and RollbackTask(false).
	tmpTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "tempdir",
		Isolation: state.TaskIsolationTempDir,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tmpTk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.LandTask(context.Background(), tmpTk.ID, false); err == nil {
		t.Fatal("expected temp_dir LandTask to fail")
	}
	if _, err := h.GetTaskDiff(context.Background(), tmpTk.ID); err == nil {
		t.Fatal("expected temp_dir GetTaskDiff to fail")
	}
	if _, err := h.RollbackTask(context.Background(), tmpTk.ID, false); err == nil {
		t.Fatal("expected temp_dir RollbackTask(false) to fail")
	}
}

func TestLandTaskThreeWayFallbackAndTrueConflictWithSpaces(t *testing.T) {
	t.Parallel()
	spacedPath := "my docs/notes file.txt"
	repo := initWorktreeTestRepo(t, map[string][]byte{
		spacedPath: []byte("line1\nline2\nline3\nline4\nline5\n"),
	})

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

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	// Spawn both tasks from the same initial HEAD.
	tkClean3Way, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "edit-line4",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	tkConflict, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "conflict-line2",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tkClean3Way.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tkConflict.ID); err != nil {
		t.Fatal(err)
	}

	// Main working tree edits line 2 (within 3-line context of line 4!) and has an unrelated untracked file.
	mainEdited := "line1\nLINE2_FROM_MAIN\nline3\nline4\nline5\n"
	if err := os.WriteFile(filepath.Join(repo, spacedPath), []byte(mainEdited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "keep_me.txt"), []byte("user untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Clean 3-way fallback: exact `git apply` fails because line 2 changed inside hunk context,
	//    but 3-way merge resolves cleanly with ZERO conflict markers and preserves keep_me.txt!
	res3, err := h.LandTask(context.Background(), tkClean3Way.ID, true)
	if err != nil {
		t.Fatalf("expected 3-way clean merge to succeed, got err=%v res=%+v", err, res3)
	}
	if !res3.Landed {
		t.Fatalf("expected Landed=true, got %+v", res3)
	}
	gotMerged, _ := os.ReadFile(filepath.Join(repo, spacedPath))
	wantMerged := "line1\nLINE2_FROM_MAIN\nline3\nLINE4_FROM_TASK\nline5\n"
	if string(gotMerged) != wantMerged {
		t.Fatalf("unexpected 3-way merged file:\ngot:\n%s\nwant:\n%s", string(gotMerged), wantMerged)
	}
	if gotKeep, _ := os.ReadFile(filepath.Join(repo, "keep_me.txt")); string(gotKeep) != "user untracked\n" {
		t.Fatalf("unrelated untracked user file clobbered: %q", string(gotKeep))
	}

	// 2. True conflict on line 2 (with spaces in filename): MUST return ErrLandConflict,
	//    report the exact spaced path in res.Conflicts, and leave target file untouched without conflict markers.
	confRes, err := h.LandTask(context.Background(), tkConflict.ID, false)
	if !errors.Is(err, ErrLandConflict) {
		t.Fatalf("expected ErrLandConflict, got err=%v res=%+v", err, confRes)
	}
	if confRes == nil || confRes.Landed || !slices.Contains(confRes.Conflicts, spacedPath) {
		t.Fatalf("expected Conflicts to contain %q, got %+v", spacedPath, confRes)
	}
	afterConflict, _ := os.ReadFile(filepath.Join(repo, spacedPath))
	if string(afterConflict) != wantMerged || strings.Contains(string(afterConflict), "<<<<<<<") {
		t.Fatalf("target file was mutated on conflict:\n%s", string(afterConflict))
	}

	// Verify parseGitApplyConflicts directly handles spaces in both formats.
	parsed := parseGitApplyConflicts(
		"error: patch failed: dir with spaces/foo bar.txt:12\n" +
			"error: dir with spaces/foo bar.txt: patch does not apply\n" +
			"error: another dir/baz qux.go: already exists in working directory\n",
	)
	if !slices.Contains(parsed, "dir with spaces/foo bar.txt") || !slices.Contains(parsed, "another dir/baz qux.go") {
		t.Fatalf("parseGitApplyConflicts failed on spaces: %+v", parsed)
	}
}

func TestLandTaskMultiTurnWithGitGCPruneNowAndActiveDiff(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"app.txt": []byte("v0\n"),
	})

	turn2Hold := make(chan struct{})
	turn2Started := make(chan struct{})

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
				close(turn2Started)
				<-turn2Hold
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "mt-1", Text: "t2"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "turn-1",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	// Land Turn 1 with removeWorktree=false -> advances pinned refs/pebble/base/<seg>.
	land1, err := h.LandTask(context.Background(), tk.ID, false)
	if err != nil || !land1.Landed || land1.RemovedWorktree || len(land1.AppliedFiles) != 1 || land1.AppliedFiles[0] != "t1.txt" {
		t.Fatalf("unexpected land1: %+v err=%v", land1, err)
	}
	afterLand1, _ := h.GetTask(tk.ID)
	if afterLand1.BaseRef != taskBaseRefName(tk.ID) {
		t.Fatalf("expected BaseRef pinned to %s, got %q", taskBaseRefName(tk.ID), afterLand1.BaseRef)
	}

	// Run aggressive git gc --prune=now to verify pinned baseRef is NEVER pruned!
	if _, err := runGit(context.Background(), repo, nil, "gc", "--prune=now"); err != nil {
		t.Fatalf("git gc --prune=now: %v", err)
	}

	// Send Turn 2 -> CheckpointRef must be cleared so active GetTaskDiff inspects live worktree!
	if _, err := h.SendToTask(context.Background(), tk.ID, "turn-2"); err != nil {
		t.Fatalf("SendToTask turn-2: %v", err)
	}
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
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	// Run git gc --prune=now AGAIN after Turn 2 checkpoint overwrote refs/pebble/checkpoints/<seg>!
	if _, err := runGit(context.Background(), repo, nil, "gc", "--prune=now"); err != nil {
		t.Fatalf("second git gc --prune=now: %v", err)
	}

	// Land Turn 2 with removeWorktree=true -> only t2.txt applied, worktree + refs cleaned up!
	land2, err := h.LandTask(context.Background(), tk.ID, true)
	if err != nil || !land2.Landed || !land2.RemovedWorktree || len(land2.AppliedFiles) != 1 || land2.AppliedFiles[0] != "t2.txt" {
		t.Fatalf("unexpected land2: %+v err=%v", land2, err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "t1.txt")); string(got) != "turn1\n" {
		t.Fatalf("t1.txt missing after land2: %q", string(got))
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "t2.txt")); string(got) != "turn2\n" {
		t.Fatalf("t2.txt missing after land2: %q", string(got))
	}
}

func TestLandTaskConcurrentRaceAndTaskOpMutualExclusion(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"base.txt": []byte("init\n"),
	})

	th := &taskTestHarness{
		kind: "landrace",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			fname := fmt.Sprintf("worker_%s.txt", opts.Prompt)
			err := os.WriteFile(filepath.Join(opts.Bot.Workspace, fname), []byte("data-"+opts.Prompt+"\n"), 0o644)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, err
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	const workers = 6
	taskIDs := make([]string, workers)
	for i := 0; i < workers; i++ {
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:     "ops",
			Prompt:    fmt.Sprintf("w%d", i),
			Isolation: state.TaskIsolationWorktree,
			Delivery:  state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("spawn worker %d: %v", i, err)
		}
		taskIDs[i] = tk.ID
	}
	for _, id := range taskIDs {
		if _, err := h.WaitTask(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}

	// Land all workers concurrently onto the same repo under -race.
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i, id := range taskIDs {
		wg.Add(1)
		go func(idx int, tid string) {
			defer wg.Done()
			res, err := h.LandTask(context.Background(), tid, true)
			if err != nil {
				errs[idx] = err
				return
			}
			if !res.Landed || !res.RemovedWorktree {
				errs[idx] = fmt.Errorf("unexpected land result: %+v", res)
			}
		}(i, id)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent LandTask worker %d failed: %v", i, err)
		}
		wantFile := filepath.Join(repo, fmt.Sprintf("worker_w%d.txt", i))
		if got, rerr := os.ReadFile(wantFile); rerr != nil || string(got) != fmt.Sprintf("data-w%d\n", i) {
			t.Fatalf("missing or corrupted %s: %q err=%v", wantFile, string(got), rerr)
		}
	}

	// Verify AcquireTaskOp blocks conflicting SendToTask, UpdateTask, RollbackTask, LandTask.
	tkBusy, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "busy",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tkBusy.ID); err != nil {
		t.Fatal(err)
	}
	release, err := h.AcquireTaskOp(tkBusy.ID, "retire", true)
	if err != nil {
		t.Fatalf("AcquireTaskOp: %v", err)
	}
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
	// Not parallel because we mutate process env via t.Setenv.
	fakeHome := t.TempDir()
	hookDir := filepath.Join(fakeHome, "evil-hooks")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"post-checkout", "pre-commit"} {
		p := filepath.Join(hookDir, hook)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho hook-fail >&2\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitconfig := fmt.Sprintf(`[diff]
	noprefix = true
[apply]
	whitespace = error
[status]
	showUntrackedFiles = no
[core]
	hooksPath = %s
[commit]
	gpgsign = true
`, hookDir)
	if err := os.WriteFile(filepath.Join(fakeHome, ".gitconfig"), []byte(gitconfig), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", fakeHome)
	t.Setenv("GIT_DIR", "/nonexistent/poison-git-dir")
	t.Setenv("GIT_WORK_TREE", "/nonexistent/poison-work-tree")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'diff.noprefix=true'")

	repo := initWorktreeTestRepo(t, map[string][]byte{
		"ws.txt": []byte("hello\n"),
	})
	// Also poison local repo config with the same hostile settings.
	_, _ = runGit(context.Background(), repo, nil, "config", "diff.noprefix", "true")
	_, _ = runGit(context.Background(), repo, nil, "config", "apply.whitespace", "error")
	_, _ = runGit(context.Background(), repo, nil, "config", "status.showUntrackedFiles", "no")

	// Create an untracked file in main repo to test includeDirty under status.showUntrackedFiles=no.
	if err := os.WriteFile(filepath.Join(repo, "dirty_untracked.txt"), []byte("wip  \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	th := &taskTestHarness{
		kind: "polluted",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			// Trailing spaces would trigger apply.whitespace=error if --whitespace=nowarn were missing!
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "ws.txt"), []byte("hello   \ntrailing whitespace   \n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "brand_new.txt"), []byte("untracked in wt  \n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "ops",
		Prompt:       "edit",
		Isolation:    state.TaskIsolationWorktree,
		IncludeDirty: true,
		Delivery:     state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed under polluted gitconfig: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	// Verify includeDirty saw dirty_untracked.txt despite status.showUntrackedFiles=no!
	if got, err := os.ReadFile(filepath.Join(tk.WorktreePath, "dirty_untracked.txt")); err != nil || string(got) != "wip  \n" {
		t.Fatalf("expected dirty_untracked.txt copied via includeDirty despite showUntrackedFiles=no, got %q err=%v", string(got), err)
	}

	// Diff and Land MUST succeed despite diff.noprefix=true, apply.whitespace=error, and failing hooksPath!
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	if err != nil {
		t.Fatalf("GetTaskDiff failed under polluted gitconfig: %v", err)
	}
	if !strings.Contains(diff.Patch, "a/ws.txt") || !strings.Contains(diff.Patch, "b/ws.txt") {
		t.Fatalf("expected standard a/ b/ diff prefixes despite diff.noprefix=true:\n%s", diff.Patch)
	}
	landRes, err := h.LandTask(context.Background(), tk.ID, true)
	if err != nil || !landRes.Landed || len(landRes.AppliedFiles) != 2 {
		t.Fatalf("LandTask failed under polluted gitconfig: res=%+v err=%v", landRes, err)
	}
}

func TestPebbleSecretFilesExcludedFromIncludeDirtyDiffAndLand(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"main.go": []byte("package main\n"),
	})

	// Seed Pebble secret/runtime files AND a user CLAUDE.md + user dirty file in main repo.
	writeFile := func(base, rel, body string) {
		p := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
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
			// Also create Pebble secret files inside the worktree during execution.
			writeFile(opts.Bot.Workspace, ".pebble/runtime.json", `{"tok":"wt-secret"}`)
			writeFile(opts.Bot.Workspace, "sub/opencode.json", `{"tok":"nested-secret"}`)
			writeFile(opts.Bot.Workspace, "feature.go", "package main\n// feat\n")
			writeFile(opts.Bot.Workspace, "CLAUDE.md", "user claude doc\nupdated\n")
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "ops",
		Prompt:       "work",
		Isolation:    state.TaskIsolationWorktree,
		IncludeDirty: true,
		Delivery:     state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	// Excluded Pebble files from main repo MUST NOT have been copied into the worktree by includeDirty.
	for _, secretRel := range []string{"opencode.json", ".agents/mcp_config.json", ".pi/mcp.json", "_shared/USER.md", ".agents/rules/pebble.md"} {
		if _, err := os.Stat(filepath.Join(tk.WorktreePath, secretRel)); !os.IsNotExist(err) {
			t.Fatalf("excluded Pebble file %q leaked into worktree via includeDirty", secretRel)
		}
	}
	// Real user dirty files (including CLAUDE.md!) MUST be present.
	if got, _ := os.ReadFile(filepath.Join(tk.WorktreePath, "user_wip.txt")); string(got) != "real user dirty\n" {
		t.Fatalf("expected user_wip.txt preserved in worktree, got %q", string(got))
	}

	// Diff and Land MUST exclude .pebble/* and sub/opencode.json while including feature.go and CLAUDE.md!
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	if err != nil {
		t.Fatalf("GetTaskDiff: %v", err)
	}
	gotPaths := make([]string, 0, len(diff.Files))
	for _, f := range diff.Files {
		gotPaths = append(gotPaths, f.Path)
	}
	if len(gotPaths) != 2 || !slices.Contains(gotPaths, "feature.go") || !slices.Contains(gotPaths, "CLAUDE.md") {
		t.Fatalf("expected only [feature.go, CLAUDE.md] in diff, got %+v", gotPaths)
	}

	landRes, err := h.LandTask(context.Background(), tk.ID, true)
	if err != nil || !landRes.Landed {
		t.Fatalf("LandTask: res=%+v err=%v", landRes, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "sub", "opencode.json")); !os.IsNotExist(err) {
		t.Fatal("sub/opencode.json leaked into main repo on LandTask")
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "CLAUDE.md")); string(got) != "user claude doc\nupdated\n" {
		t.Fatalf("user CLAUDE.md edit should be landed, got %q", string(got))
	}
}

func TestCancelTaskAndRollbackOnCurrentIsolation(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"tracked.txt": []byte("original\n"),
		"user.txt":    []byte("base\n"),
	})
	// Pre-existing uncommitted user edit must be preserved on rollback.
	if err := os.WriteFile(filepath.Join(repo, "user.txt"), []byte("user draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	edited := make(chan struct{})
	th := &taskTestHarness{
		kind: "curcancel",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "tracked.txt"), []byte("partial edit before cancel\n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "partial_new.txt"), []byte("half written\n"), 0o644); err != nil {
				return nil, err
			}
			close(edited)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "edit and block",
		Isolation: state.TaskIsolationCurrent,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-edited

	cancelled, err := h.CancelTask(tk.ID)
	if err != nil || cancelled.Status != state.TaskStatusCancelled {
		t.Fatalf("CancelTask: %+v err=%v", cancelled, err)
	}
	h.waitTaskRunStopped(tk.ID, 5*time.Second)

	// Checkpoint MUST have been captured even though the turn was cancelled!
	afterCancel, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterCancel.Status != state.TaskStatusCancelled {
		t.Fatalf("expected status=cancelled preserved, got %q", afterCancel.Status)
	}
	if afterCancel.CheckpointRef == "" {
		t.Fatal("expected CheckpointRef captured on cancelled current-isolation turn")
	}

	// RollbackTask must cleanly revert partial edits and preserve user.txt!
	rb, err := h.RollbackTask(context.Background(), tk.ID, false)
	if err != nil || !rb.RolledBack {
		t.Fatalf("RollbackTask after cancel failed: %+v err=%v", rb, err)
	}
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
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md": []byte("root\n"),
	})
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

	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	// 1. Reject creating integration worktree on a branch already checked out in main repo.
	if _, _, err := h.EnsureRippleTargetWorktree(context.Background(), repo, "rpl_conflict", curMainBranch); err == nil {
		t.Fatalf("expected error when targetBranch %q is already checked out in main repo", curMainBranch)
	}

	// 2. Create integration worktree on a new target branch and verify idempotent reuse.
	targetBranch := "feat/ripple-integration"
	ripple, err := store.CreateRipple(state.Ripple{
		BotID:        "ops",
		Title:        "Integration Test",
		Goal:         "Land to branch",
		Workdir:      repo,
		RepoRoot:     repo,
		TargetBranch: targetBranch,
	})
	if err != nil {
		t.Fatal(err)
	}

	wtPath, created, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, targetBranch)
	if err != nil || !created || wtPath == "" {
		t.Fatalf("EnsureRippleTargetWorktree first call: wt=%q created=%v err=%v", wtPath, created, err)
	}
	wtPath2, created2, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, targetBranch)
	if err != nil || created2 || evalCleanPath(wtPath2) != evalCleanPath(wtPath) {
		t.Fatalf("EnsureRippleTargetWorktree reuse: wt=%q created=%v err=%v", wtPath2, created2, err)
	}
	ripple.TargetWorktreePath = wtPath
	if err := store.UpdateRipple(ripple); err != nil {
		t.Fatal(err)
	}

	// 3. Spawn two workers in the Ripple; verify readable branch naming pebble/<shortRipple>-<alias>.
	tk1, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "alpha",
		RippleID:  ripple.ID,
		Alias:     "api-author",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask worker 1: %v", err)
	}
	if !strings.HasPrefix(tk1.WorktreeBranch, "pebble/") || !strings.Contains(tk1.WorktreeBranch, "api-author") {
		t.Fatalf("expected readable ripple branch name, got %q", tk1.WorktreeBranch)
	}
	// Spawn colliding alias in same ripple -> must still succeed with suffix!
	tk2, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "beta",
		RippleID:  ripple.ID,
		Alias:     "api-author",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask colliding alias: %v", err)
	}
	if tk2.WorktreeBranch == tk1.WorktreeBranch || !strings.HasPrefix(tk2.WorktreeBranch, "pebble/") {
		t.Fatalf("expected distinct collision-fallback branch, got %q vs %q", tk2.WorktreeBranch, tk1.WorktreeBranch)
	}

	// Members of an active Ripple park in status "waiting" when their turn finishes.
	for _, id := range []string{tk1.ID, tk2.ID} {
		waitForHubCondition(t, 5*time.Second, func() bool {
			cur, err := h.GetTask(id)
			return err == nil && cur.Status == state.TaskStatusWaiting
		}, "ripple member waiting: "+id)
	}

	// 4. Direct LandTask on a task whose Ripple has TargetBranch/TargetWorktreePath MUST automatically
	//    land into TargetWorktreePath and commit on targetBranch without touching main repo!
	res1, err := h.LandTask(context.Background(), tk1.ID, true)
	if err != nil || !res1.Landed || res1.TargetBranch != targetBranch || res1.CommitSHA == "" {
		t.Fatalf("LandTask worker 1 to targetBranch: res=%+v err=%v", res1, err)
	}
	res2, err := h.LandTask(context.Background(), tk2.ID, true)
	if err != nil || !res2.Landed || res2.TargetBranch != targetBranch || res2.CommitSHA == "" || res2.CommitSHA == res1.CommitSHA {
		t.Fatalf("LandTask worker 2 to targetBranch: res=%+v err=%v", res2, err)
	}

	// Main workspace MUST remain completely untouched!
	curHead, _ := runGit(context.Background(), repo, nil, "rev-parse", "HEAD")
	mainStatus, _ := runGit(context.Background(), repo, nil, "status", "--porcelain", "-unormal")
	if curHead != origMainHead || mainStatus != "" {
		t.Fatalf("main repo was modified by targetBranch landing: head=%s vs %s status=%q", curHead, origMainHead, mainStatus)
	}

	// 5. CleanupRippleTargetWorktree removes ONLY the integration worktree while PRESERVING targetBranch!
	if err := h.CleanupRippleTargetWorktree(context.Background(), repo, wtPath); err != nil {
		t.Fatalf("CleanupRippleTargetWorktree: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected integration worktree dir removed: %s", wtPath)
	}
	branchHead, err := runGit(context.Background(), repo, nil, "rev-parse", "--verify", "refs/heads/"+targetBranch)
	if err != nil || branchHead != res2.CommitSHA {
		t.Fatalf("expected targetBranch %q preserved at %s, got %q err=%v", targetBranch, res2.CommitSHA, branchHead, err)
	}
	if content, err := runGit(context.Background(), repo, nil, "show", targetBranch+":alpha.txt"); err != nil || content != "from alpha" {
		t.Fatalf("expected alpha.txt committed on targetBranch, got %q err=%v", content, err)
	}
	if content, err := runGit(context.Background(), repo, nil, "show", targetBranch+":beta.txt"); err != nil || content != "from beta" {
		t.Fatalf("expected beta.txt committed on targetBranch, got %q err=%v", content, err)
	}
}

func TestWorktreeSetupCmdSuccessFailureAndCancelRace(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md": []byte("hello\n"),
	})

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

	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})

	// 1. SetupCmd success creates marker inside worktree before turn runs.
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "with-setup",
		Isolation: state.TaskIsolationWorktree,
		SetupCmd:  "printf 'bootstrapped' > .setup_marker",
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask with SetupCmd: %v", err)
	}
	done, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil || done.Status != state.TaskStatusCompleted || done.Output != "saw:bootstrapped" {
		t.Fatalf("unexpected task with setup cmd: %+v err=%v", done, err)
	}

	// 2. SetupCmd failure cleans up worktree, branch, and refs cleanly.
	branchesBefore, _ := runGit(context.Background(), repo, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/pebble/")
	_, err = h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "failing-setup",
		Isolation: state.TaskIsolationWorktree,
		SetupCmd:  "echo setup-boom >&2; exit 42",
		Delivery:  state.TaskDeliverySilent,
	})
	if err == nil || !strings.Contains(err.Error(), "setup-boom") {
		t.Fatalf("expected setup failure error containing setup-boom, got %v", err)
	}
	branchesAfter, _ := runGit(context.Background(), repo, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/pebble/")
	if branchesAfter != branchesBefore {
		t.Fatalf("failed setup_cmd leaked branch: before=%q after=%q", branchesBefore, branchesAfter)
	}

	// 3. CancelTask racing prepareTaskIsolation: cleans up worktree/branch/refs, does NOT emit task_created or run turn!
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	markerFile := filepath.Join(t.TempDir(), "setup_started")
	spawnDone := make(chan struct{})
	var spawnTask *state.BotTask
	var spawnErr error
	go func() {
		defer close(spawnDone)
		spawnTask, spawnErr = h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:     "ops",
			Prompt:    "cancel-during-prepare",
			Isolation: state.TaskIsolationWorktree,
			SetupCmd:  fmt.Sprintf("touch %q && sleep 0.4", markerFile),
			Delivery:  state.TaskDeliverySilent,
		})
	}()

	// Wait until setup_cmd has started (so task row exists and prepareTaskIsolation is in flight).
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
	if raceTaskID == "" {
		t.Fatal("failed to find in-flight prepare task in store")
	}
	if _, err := h.CancelTask(raceTaskID); err != nil {
		t.Fatalf("CancelTask during prepare: %v", err)
	}
	<-spawnDone
	if spawnErr != nil {
		t.Fatalf("unexpected error from cancelled SpawnTask: %v", spawnErr)
	}
	if spawnTask == nil || spawnTask.Status != state.TaskStatusCancelled || spawnTask.WorktreePath != "" {
		t.Fatalf("expected cancelled task with cleared WorktreePath, got %+v", spawnTask)
	}
	if _, ran := ranTasks.Load("cancel-during-prepare"); ran {
		t.Fatal("runBotTask must NOT execute when task was cancelled during prepareTaskIsolation")
	}
	wtDir := filepath.Join(h.stateDir(), "worktrees", sanitizeTaskPathSegment(raceTaskID))
	if _, err := os.Stat(wtDir); !os.IsNotExist(err) {
		t.Fatalf("worktree dir %s leaked after cancel during prepare", wtDir)
	}
	// Verify task_created was NOT emitted for raceTaskID.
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
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"README.md": []byte("hello\n"),
	})

	th := &taskTestHarness{
		kind: "gctest",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "dirty-task" {
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("important\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	h.waitStartupGC()

	// 1. Create a terminal_clean task and a terminal_dirty task.
	cleanTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "clean-task",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	dirtyTk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "dirty-task",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), cleanTk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), dirtyTk.ID); err != nil {
		t.Fatal(err)
	}

	// 2. Create a clean crash-orphan worktree and a dirty crash-orphan worktree (no DB rows!).
	cleanOrphanPath := filepath.Join(h.stateDir(), "worktrees", "orphan_clean_wt")
	dirtyOrphanPath := filepath.Join(h.stateDir(), "worktrees", "orphan_dirty_wt")
	if _, err := runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-orphan_clean_wt", cleanOrphanPath, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-orphan_dirty_wt", dirtyOrphanPath, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirtyOrphanPath, "unsaved.txt"), []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Create an active Ripple target worktree — GC MUST NEVER treat it as an orphan!
	ripple, err := store.CreateRipple(state.Ripple{
		BotID:        "ops",
		Title:        "Live Target",
		Goal:         "Protected",
		RepoRoot:     repo,
		TargetBranch: "pebble/protected-target",
	})
	if err != nil {
		t.Fatal(err)
	}
	targetWT, _, err := h.EnsureRippleTargetWorktree(context.Background(), repo, ripple.ID, "pebble/protected-target")
	if err != nil {
		t.Fatal(err)
	}
	ripple.TargetWorktreePath = targetWT
	if err := store.UpdateRipple(ripple); err != nil {
		t.Fatal(err)
	}

	// Verify ListWorktrees classifies every entry accurately.
	all, err := h.ListWorktrees(context.Background(), "", "", "")
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	byID := make(map[string]WorktreeEntry, len(all))
	for _, e := range all {
		byID[e.ID] = e
	}
	if byID[cleanTk.ID].State != WorktreeStateTerminalClean || byID[cleanTk.ID].DirtyFiles != 0 {
		t.Fatalf("expected cleanTk terminal_clean, got %+v", byID[cleanTk.ID])
	}
	if byID[dirtyTk.ID].State != WorktreeStateTerminalDirty || byID[dirtyTk.ID].DirtyFiles != 1 {
		t.Fatalf("expected dirtyTk terminal_dirty(1), got %+v", byID[dirtyTk.ID])
	}
	if byID["orphan:worktree:orphan_clean_wt"].State != WorktreeStateOrphan || byID["orphan:worktree:orphan_clean_wt"].DirtyFiles != 0 {
		t.Fatalf("expected clean orphan, got %+v", byID["orphan:worktree:orphan_clean_wt"])
	}
	if byID["orphan:worktree:orphan_dirty_wt"].State != WorktreeStateOrphan || byID["orphan:worktree:orphan_dirty_wt"].DirtyFiles != 1 {
		t.Fatalf("expected dirty orphan(1), got %+v", byID["orphan:worktree:orphan_dirty_wt"])
	}
	if _, leaked := byID["orphan:worktree:ripple-"+sanitizeTaskPathSegment(ripple.ID)]; leaked {
		t.Fatal("Ripple TargetWorktreePath must NOT be reported as an orphan")
	}

	// 4. Dry-run prune with IncludeDirty=false must preview removing cleanTk + cleanOrphan only!
	dryRes, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{DryRun: true, IncludeDirty: false})
	if err != nil {
		t.Fatalf("PruneWorktrees dryRun: %v", err)
	}
	if len(dryRes.Removed) != 2 {
		t.Fatalf("expected 2 entries in dry-run removed (cleanTk + cleanOrphan), got %+v", dryRes.Removed)
	}

	// 5. Real prune with IncludeDirty=false removes cleanTk & cleanOrphan, preserves dirtyTk & dirtyOrphan & targetWT!
	pruneRes, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{IncludeDirty: false})
	if err != nil {
		t.Fatalf("PruneWorktrees: %v", err)
	}
	if len(pruneRes.Removed) != 2 || len(pruneRes.Errors) != 0 {
		t.Fatalf("unexpected PruneWorktrees result: %+v", pruneRes)
	}
	if _, err := os.Stat(cleanTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected cleanTk worktree removed")
	}
	if _, err := os.Stat(cleanOrphanPath); !os.IsNotExist(err) {
		t.Fatal("expected clean orphan worktree removed")
	}
	if _, err := os.Stat(dirtyTk.WorktreePath); err != nil {
		t.Fatalf("terminal_dirty worktree must be preserved: %v", err)
	}
	if _, err := os.Stat(dirtyOrphanPath); err != nil {
		t.Fatalf("dirty orphan worktree must be preserved: %v", err)
	}
	if _, err := os.Stat(targetWT); err != nil {
		t.Fatalf("Ripple target worktree must be preserved: %v", err)
	}

	// 6. RemoveWorktree refuses dirty without force=true, succeeds with force=true.
	if _, err := h.RemoveWorktree(context.Background(), dirtyTk.ID, false); err == nil {
		t.Fatal("expected RemoveWorktree without force to reject dirty worktree")
	}
	if _, err := h.RemoveWorktree(context.Background(), dirtyTk.ID, true); err != nil {
		t.Fatalf("RemoveWorktree(force=true) failed: %v", err)
	}
	if _, err := os.Stat(dirtyTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected dirtyTk worktree removed after force=true")
	}

	// Clean up remaining orphan with IncludeDirty=true.
	pruneDirty, err := h.PruneWorktrees(context.Background(), WorktreePruneRequest{OrphanOnly: true, IncludeDirty: true})
	if err != nil || len(pruneDirty.Removed) != 1 {
		t.Fatalf("expected dirty orphan pruned with IncludeDirty=true, got %+v err=%v", pruneDirty, err)
	}
}

func TestWorktreeSecurityBoundariesAndHelpers(t *testing.T) {
	t.Parallel()

	// 1. Private bot workdir boundary check in SpawnTask.
	tmp := t.TempDir()
	privWS := filepath.Join(tmp, "workspaces", "secret-bot")
	pubWS := filepath.Join(tmp, "workspaces", "ops")
	_ = os.MkdirAll(filepath.Join(privWS, "nested"), 0o755)
	_ = os.MkdirAll(pubWS, 0o755)

	th := &taskTestHarness{
		kind: "secfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: pubWS, Harness: "secfake"},
			{ID: "secret", Name: "Secret", Workspace: privWS, Harness: "secfake", PrivateSessions: true},
		}
	})

	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:       "ops",
		CallerBotID: "ops",
		Prompt:      "peek",
		Workdir:     filepath.Join(privWS, "nested"),
		Delivery:    state.TaskDeliverySilent,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when callerBot accesses private bot workspace, got %v", err)
	}

	// 2. sanitizeTaskPathSegment strips ".." and ".lock" so refnames are always valid.
	for _, bad := range []string{"foo..bar", "evil.lock", "a..b.lock", "...lock", "-leading"} {
		seg := sanitizeTaskPathSegment(bad)
		if strings.Contains(seg, "..") || strings.HasSuffix(strings.ToLower(seg), ".lock") || strings.HasPrefix(seg, "-") || seg == "" {
			t.Fatalf("sanitizeTaskPathSegment(%q) = %q is invalid", bad, seg)
		}
	}

	// 3. isWithinManagedTaskDir rejects unmanaged paths and roots themselves.
	sd := h.stateDir()
	if isWithinManagedTaskDir(sd, sd) ||
		isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees")) ||
		isWithinManagedTaskDir(sd, filepath.Join(sd, "task-dirs")) ||
		isWithinManagedTaskDir(sd, pubWS) ||
		isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees", "..", "other")) {
		t.Fatal("isWithinManagedTaskDir allowed unmanaged or root directory")
	}
	if !isWithinManagedTaskDir(sd, filepath.Join(sd, "worktrees", "tsk_1")) ||
		!isWithinManagedTaskDir(sd, filepath.Join(sd, "task-dirs", "tsk_2")) {
		t.Fatal("isWithinManagedTaskDir rejected valid managed task directory")
	}

	// 4. effectiveTaskExecDir handles "..foo" directory names and missing empty subdirectories.
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("x\n")})
	dotdotSub := filepath.Join(repo, "..foo", "empty_sub")
	if err := os.MkdirAll(dotdotSub, 0o755); err != nil {
		t.Fatal(err)
	}
	wtDir := filepath.Join(sd, "worktrees", "execdir_test")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gotExec := h.effectiveTaskExecDir(state.BotTask{
		Isolation:    state.TaskIsolationWorktree,
		Workdir:      dotdotSub,
		WorktreePath: wtDir,
	}, repo)
	wantExec := filepath.Join(wtDir, "..foo", "empty_sub")
	if evalCleanPath(gotExec) != evalCleanPath(wantExec) {
		t.Fatalf("effectiveTaskExecDir = %q, want %q", gotExec, wantExec)
	}
	if info, err := os.Stat(gotExec); err != nil || !info.IsDir() {
		t.Fatalf("expected missing empty subdirectory materialized inside worktree: %v", err)
	}

	// 5. trimIncompleteUTF8 never leaves broken UTF-8 sequences after truncation.
	s := []byte("hello 世界!")
	for cut := 1; cut <= len(s); cut++ {
		trimmed := trimIncompleteUTF8(s[:cut])
		if !utf8.Valid(trimmed) {
			t.Fatalf("trimIncompleteUTF8(s[:%d]) produced invalid UTF-8: %x", cut, trimmed)
		}
	}
}

func TestLandTaskRejectsGitlinkSubmodule(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("root\n")})

	th := &taskTestHarness{
		kind: "gitlink",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			// Create a real nested git repo at vendor/sub and record its 160000 gitlink in the worktree.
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
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "submod",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.LandTask(context.Background(), tk.ID, false); err == nil || !strings.Contains(err.Error(), "submodule/gitlink") {
		t.Fatalf("expected gitlink rejection error, got %v", err)
	}

	// Also verify RollbackTask(false) uses `git clean -ffd` to remove untracked nested git repos.
	untrackedNested := filepath.Join(tk.WorktreePath, "scratch-nested-repo")
	if err := os.MkdirAll(untrackedNested, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), untrackedNested, nil, "init"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RollbackTask(context.Background(), tk.ID, false); err != nil {
		t.Fatalf("RollbackTask(false) with nested git repo failed: %v", err)
	}
	if _, err := os.Stat(untrackedNested); !os.IsNotExist(err) {
		t.Fatal("expected untracked nested git repo removed by git clean -ffd")
	}
}

func TestHubStartupGCPrunesCleanOrphanAndPreservesDirtyOrphan(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("init\n")})
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}

	// Pre-seed a clean orphan worktree and a dirty orphan worktree before hub.New starts.
	wtRoot := filepath.Join(tmp, "worktrees")
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	cleanOrphan := filepath.Join(wtRoot, "crash_clean")
	dirtyOrphan := filepath.Join(wtRoot, "crash_dirty")
	if _, err := runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-crash_clean", cleanOrphan, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), repo, nil, "worktree", "add", "-b", "pebble/task-crash_dirty", dirtyOrphan, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirtyOrphan, "unsaved.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "startupgc",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repo, Harness: "startupgc"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Wait for async startup GC to remove cleanOrphan.
	waitForHubCondition(t, 5*time.Second, func() bool {
		_, err := os.Stat(cleanOrphan)
		return os.IsNotExist(err)
	}, "startup GC removes clean crash-orphan")

	// Dirty orphan MUST remain untouched on disk!
	if _, err := os.Stat(filepath.Join(dirtyOrphan, "unsaved.go")); err != nil {
		t.Fatalf("startup GC must NOT touch dirty orphan: %v", err)
	}
}

func TestLandTaskStreamsBeyondDiffPreviewCap(t *testing.T) {
	// Not parallel because we override maxTaskDiffBytes.
	repo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("init\n")})
	bigPayload := bytes.Repeat([]byte("A"), 64*1024)

	th := &taskTestHarness{
		kind: "streamland",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"},
				os.WriteFile(filepath.Join(opts.Bot.Workspace, "large.txt"), bigPayload, 0o644)
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "big",
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}

	origCap := maxTaskDiffBytes
	maxTaskDiffBytes = 256
	defer func() { maxTaskDiffBytes = origCap }()

	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	if err != nil || !diff.Truncated {
		t.Fatalf("expected truncated preview diff, got trunc=%v err=%v", diff != nil && diff.Truncated, err)
	}

	// Streaming LandTask MUST succeed with full payload intact even though maxTaskDiffBytes is 256!
	res, err := h.LandTask(context.Background(), tk.ID, true)
	if err != nil || !res.Landed {
		t.Fatalf("streaming LandTask failed under small maxTaskDiffBytes: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "large.txt")); err != nil {
		t.Fatalf("expected large.txt present: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(repo, "large.txt"))
	if err != nil || !bytes.Equal(got, bigPayload) {
		t.Fatalf("landed large.txt mismatch: len=%d err=%v", len(got), err)
	}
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
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	ctx := context.Background()

	// 1. Spawn terminal_clean worktree, terminal_dirty worktree, non-empty temp_dir, empty temp_dir, and waiting ripple worktree.
	cleanTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "clean-wt", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	dirtyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "dirty-wt", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	tempFilesTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "temp-with-files", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	tempEmptyTk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "temp-empty", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{cleanTk.ID, dirtyTk.ID, tempFilesTk.ID, tempEmptyTk.ID} {
		if _, err := h.WaitTask(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	ripple, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Active", Goal: "Wait", Workdir: repo})
	if err != nil {
		t.Fatal(err)
	}
	waitingMembers, err := h.AddRippleMembers(ctx, ripple.ID, RippleAddMembersRequest{Alias: "sleeper", Role: state.TaskRoleWorker, Brief: "sleep"})
	if err != nil || len(waitingMembers) != 1 {
		t.Fatalf("AddRippleMembers: %v", err)
	}
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(waitingMembers[0].ID)
		return err == nil && cur.Status == state.TaskStatusWaiting
	}, "waiting ripple member")

	// Verify temp_dir with files is classified as terminal_clean (DirtyFiles==0), NOT terminal_dirty!
	entries, err := h.ListWorktrees(ctx, "ops", "", "")
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]WorktreeEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	if byID[tempFilesTk.ID].State != WorktreeStateTerminalClean || byID[tempFilesTk.ID].DirtyFiles != 0 {
		t.Fatalf("expected non-empty terminal temp_dir to be terminal_clean(0), got %+v", byID[tempFilesTk.ID])
	}

	baseNow := time.Now().UTC()

	// 2. At T+30m (< 1h grace): periodic GC preserves everything.
	res30m, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(30*time.Minute), false)
	if err != nil || len(res30m.Removed) != 0 {
		t.Fatalf("at T+30m expected 0 removals, got %+v err=%v", res30m, err)
	}

	// 3. At T+2h (>= 1h grace, < 24h temp_dir TTL): cleans terminal_clean git worktree & empty temp_dir;
	//    preserves non-empty temp_dir, terminal_dirty worktree, and waiting ripple worktree!
	res2h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(2*time.Hour), false)
	if err != nil {
		t.Fatalf("runWorktreeGCPassAt(2h): %v", err)
	}
	removed2h := make(map[string]bool)
	for _, e := range res2h.Removed {
		removed2h[e.ID] = true
	}
	if !removed2h[cleanTk.ID] || !removed2h[tempEmptyTk.ID] {
		t.Fatalf("expected cleanTk and tempEmptyTk removed at T+2h, got %+v", res2h.Removed)
	}
	if removed2h[tempFilesTk.ID] || removed2h[dirtyTk.ID] || removed2h[waitingMembers[0].ID] {
		t.Fatalf("must NOT remove non-empty temp_dir, dirty worktree, or waiting member at T+2h: %+v", res2h.Removed)
	}
	if _, err := os.Stat(cleanTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected cleanTk worktree removed from disk")
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+cleanTk.WorktreeBranch); err == nil {
		t.Fatalf("expected cleanTk branch %q deleted", cleanTk.WorktreeBranch)
	}
	if _, err := os.Stat(filepath.Join(tempFilesTk.WorktreePath, "report.csv")); err != nil {
		t.Fatalf("expected non-empty temp_dir preserved within 24h TTL: %v", err)
	}

	// 4. At T+25h (>= 24h temp_dir TTL): non-empty temp_dir IS cleaned, while dirtyTk and waiting member remain untouched!
	res25h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(25*time.Hour), false)
	if err != nil {
		t.Fatalf("runWorktreeGCPassAt(25h): %v", err)
	}
	if len(res25h.Removed) != 1 || res25h.Removed[0].ID != tempFilesTk.ID {
		t.Fatalf("expected only tempFilesTk removed at T+25h, got %+v", res25h.Removed)
	}
	if _, err := os.Stat(tempFilesTk.WorktreePath); !os.IsNotExist(err) {
		t.Fatal("expected expired temp_dir removed at T+25h")
	}
	if _, err := os.Stat(filepath.Join(dirtyTk.WorktreePath, "unsaved.go")); err != nil {
		t.Fatalf("terminal_dirty worktree must NEVER be pruned by background GC: %v", err)
	}
	if _, err := os.Stat(waitingMembers[0].WorktreePath); err != nil {
		t.Fatalf("waiting member worktree must NEVER be pruned by background GC: %v", err)
	}
	// Verify direct LandTask(removeWorktree=true) on waiting Ripple member transitions it to completed!
	landRes, err := h.LandTask(ctx, waitingMembers[0].ID, true)
	if err != nil || !landRes.Landed || !landRes.RemovedWorktree {
		t.Fatalf("direct LandTask(removeWorktree=true) on waiting member failed: %+v err=%v", landRes, err)
	}
	afterLand, _, _ := store.GetBotTask(waitingMembers[0].ID)
	if afterLand.Status != state.TaskStatusCompleted || afterLand.WorktreePath != "" {
		t.Fatalf("expected direct LandTask(removeWorktree=true) to complete waiting ripple member, got %+v", afterLand)
	}
}

func TestCurrentIsolationHiddenRefsCleanupGCAndDeleteBot(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"app.txt": []byte("v1\n")})
	delRepo := initWorktreeTestRepo(t, map[string][]byte{"del.txt": []byte("keep-me\n")})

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
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: repo, Harness: "currefs"},
			{ID: "tempbot", Name: "TempBot", Workspace: delRepo, Harness: "currefs"},
		}
	})
	h.waitStartupGC()
	ctx := context.Background()

	// 1. Run a normal completed current-isolation task (creates refs/pebble/base/<id> & refs/pebble/checkpoints/<id>).
	curTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "edit-in-current",
		Isolation: state.TaskIsolationCurrent,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneCur, err := h.WaitTask(ctx, curTk.ID)
	if err != nil || doneCur.Status != state.TaskStatusCompleted || doneCur.BaseRef == "" || doneCur.CheckpointRef == "" {
		t.Fatalf("expected completed current task with base+checkpoint refs, got %+v err=%v", doneCur, err)
	}

	// Also plant an orphan hidden ref with no DB task!
	headSHA, _ := runGit(ctx, repo, nil, "rev-parse", "HEAD")
	if _, err := runGit(ctx, repo, nil, "update-ref", "refs/pebble/checkpoints/orphan_ghost_ref", headSHA); err != nil {
		t.Fatal(err)
	}

	baseNow := time.Now().UTC()

	// At T+2h: background GC preserves doneCur's refs (within 24h diff/rollback window),
	// while cleaning the orphan hidden ref!
	res2h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(2*time.Hour), false)
	if err != nil {
		t.Fatalf("runWorktreeGCPassAt(2h): %v", err)
	}
	if res2h.CleanedRefs < 1 {
		t.Fatalf("expected orphan hidden ref cleaned at T+2h, got CleanedRefs=%d", res2h.CleanedRefs)
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", "refs/pebble/checkpoints/orphan_ghost_ref"); err == nil {
		t.Fatal("expected orphan hidden ref deleted")
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.CheckpointRef); err != nil {
		t.Fatal("expected recent current task checkpoint ref preserved at T+2h")
	}

	// At T+25h: background GC cleans doneCur's refs/pebble/* & clears DB columns WITHOUT touching app.txt!
	res25h, err := h.runWorktreeGCPassAt(ctx, baseNow.Add(25*time.Hour), false)
	if err != nil || res25h.CleanedRefs < 1 {
		t.Fatalf("expected current task refs cleaned at T+25h, got %+v err=%v", res25h, err)
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.BaseRef); err == nil {
		t.Fatal("expected current task base ref deleted at T+25h")
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur.CheckpointRef); err == nil {
		t.Fatal("expected current task checkpoint ref deleted at T+25h")
	}
	afterCur, _, _ := store.GetBotTask(doneCur.ID)
	if afterCur.BaseRef != "" || afterCur.CheckpointRef != "" {
		t.Fatalf("expected DB base_ref & checkpoint_ref cleared, got %+v", afterCur)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "app.txt")); string(got) != "v2-user-kept\n" {
		t.Fatalf("user workspace file must NEVER be modified by ref GC, got %q", string(got))
	}

	// 2. Explicit PruneWorktrees cleans a freshly completed current task's hidden refs immediately.
	curTk2, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "fresh-current",
		Isolation: state.TaskIsolationCurrent,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneCur2, err := h.WaitTask(ctx, curTk2.ID)
	if err != nil {
		t.Fatal(err)
	}
	pruneRes, err := h.PruneWorktrees(ctx, WorktreePruneRequest{BotID: "ops"})
	if err != nil || pruneRes.CleanedRefs < 1 {
		t.Fatalf("expected explicit PruneWorktrees to clean current task refs, got %+v err=%v", pruneRes, err)
	}
	if _, err := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", doneCur2.CheckpointRef); err == nil {
		t.Fatal("expected doneCur2 checkpoint ref deleted by PruneWorktrees")
	}

	// 3. DeleteBot cleans terminal current task refs (including base_ref-only failed tasks) without touching user workspace files!
	delCur, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "tempbot",
		Prompt:    "bot-del-current",
		Isolation: state.TaskIsolationCurrent,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneDelCur, err := h.WaitTask(ctx, delCur.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Also simulate a base_ref-only crashed current task on tempbot.
	delHead, _ := runGit(ctx, delRepo, nil, "rev-parse", "HEAD")
	if _, err := runGit(ctx, delRepo, nil, "update-ref", "refs/pebble/base/tsk_base_only", delHead); err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateBotTask(state.BotTask{
		ID:        "tsk_base_only",
		BotID:     "tempbot",
		Kind:      state.TaskKindWorker,
		Prompt:    "crashed before checkpoint",
		Status:    state.TaskStatusFailed,
		Isolation: state.TaskIsolationCurrent,
		BaseRef:   "refs/pebble/base/tsk_base_only",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := h.DeleteBot("tempbot"); err != nil {
		t.Fatalf("DeleteBot: %v", err)
	}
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
	mainRepo := initWorktreeTestRepo(t, map[string][]byte{"README.md": []byte("main\n")})
	extRepo := initWorktreeTestRepo(t, map[string][]byte{"ext.txt": []byte("ext\n")})

	th := &taskTestHarness{
		kind: "edgegc",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = mainRepo
	})
	h.waitStartupGC()
	ctx := context.Background()

	// 1. Externally deleted worktree directory leaves prunable git metadata + pebble/* branch:
	//    ListWorktrees must NOT treat prunable worktree as checked out, and PruneWorktrees must prune metadata & branch!
	staleWT := filepath.Join(t.TempDir(), "vanished-wt")
	if _, err := runGit(ctx, mainRepo, nil, "worktree", "add", "-b", "pebble/task-vanished", staleWT, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(staleWT); err != nil {
		t.Fatal(err)
	}

	// 2. External repo (used by a Ripple WITHOUT targetBranch) has an orphan pebble/* branch & orphan hidden ref.
	if _, err := store.CreateRipple(state.Ripple{
		BotID:    "ops",
		Title:    "External No Target",
		Goal:     "Multi-repo discovery",
		Status:   state.RippleStatusCompleted,
		Workdir:  extRepo,
		RepoRoot: extRepo,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, extRepo, nil, "branch", "pebble/ext-orphan"); err != nil {
		t.Fatal(err)
	}
	extHead, _ := runGit(ctx, extRepo, nil, "rev-parse", "HEAD")
	if _, err := runGit(ctx, extRepo, nil, "update-ref", "refs/pebble/base/ext_ghost", extHead); err != nil {
		t.Fatal(err)
	}

	// 3. Stale terminal Ripple TargetWorktreePath on a pebble/* TargetBranch:
	//    PruneWorktrees must remove ONLY the temporary target worktree dir and PRESERVE TargetBranch!
	staleRip, err := store.CreateRipple(state.Ripple{
		BotID:        "ops",
		Title:        "Stale Target",
		Goal:         "Recover leaked target worktree",
		Status:       state.RippleStatusCompleted,
		RepoRoot:     mainRepo,
		TargetBranch: "pebble/user-target-branch",
		FinishedAt:   time.Now().UTC().Add(-3 * time.Hour).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	staleTargetWT, _, err := h.EnsureRippleTargetWorktree(ctx, mainRepo, staleRip.ID, "pebble/user-target-branch")
	if err != nil {
		t.Fatal(err)
	}
	staleRip.TargetWorktreePath = staleTargetWT
	if err := store.UpdateRipple(staleRip); err != nil {
		t.Fatal(err)
	}

	// 4. In-flight ripple target worktree (not yet persisted to SQLite): must NOT be touched by concurrent PruneWorktrees!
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
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	foundVanished := false
	foundExtOrphan := false
	for _, e := range entries {
		if e.Branch == "pebble/task-vanished" {
			foundVanished = true
		}
		if e.Branch == "pebble/ext-orphan" {
			foundExtOrphan = true
		}
		if evalCleanPath(e.WorktreePath) == evalCleanPath(inFlightWT) {
			t.Fatalf("in-flight ripple target worktree must NOT be listed as orphan: %+v", e)
		}
	}
	if !foundVanished || !foundExtOrphan {
		t.Fatalf("expected vanished=%v and extOrphan=%v in ListWorktrees: %+v", foundVanished, foundExtOrphan, entries)
	}

	if _, err := h.PruneWorktrees(ctx, WorktreePruneRequest{IncludeDirty: false}); err != nil {
		t.Fatalf("PruneWorktrees: %v", err)
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/task-vanished"); err == nil {
		t.Fatal("expected pebble/task-vanished deleted after pruning prunable worktree")
	}
	if _, err := runGit(ctx, extRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/ext-orphan"); err == nil {
		t.Fatal("expected external repo orphan branch pebble/ext-orphan deleted")
	}
	if _, err := runGit(ctx, extRepo, nil, "show-ref", "--verify", "--quiet", "refs/pebble/base/ext_ghost"); err == nil {
		t.Fatal("expected external repo orphan hidden ref deleted")
	}
	if _, err := os.Stat(staleTargetWT); !os.IsNotExist(err) {
		t.Fatalf("expected stale terminal Ripple TargetWorktreePath removed: %s", staleTargetWT)
	}
	if _, err := runGit(ctx, mainRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/user-target-branch"); err != nil {
		t.Fatal("TargetBranch pebble/user-target-branch MUST be preserved!")
	}
	if gotRip, _, _ := store.GetRipple(staleRip.ID); gotRip.TargetWorktreePath != "" {
		t.Fatalf("expected staleRip.TargetWorktreePath cleared in DB, got %+v", gotRip)
	}
	if _, err := os.Stat(inFlightWT); err != nil {
		t.Fatalf("in-flight ripple target worktree must remain intact: %v", err)
	}
}
