package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func initRippleTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@local",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "base.txt")
	run("commit", "--no-verify", "-m", "chore: init")
}

func waitCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestRippleBoardWakeupWaitingAndClose(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var coordWoken bool

	th := &taskTestHarness{
		kind: "ripplefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			mu.Lock()
			if alias == "" {
				coordWoken = true
				calls = append(calls, "coordinator:"+firstLineSummary(opts.Prompt, 40))
			} else {
				calls = append(calls, alias+":"+opts.SessionID)
			}
			mu.Unlock()
			if alias == "parser" {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt_parser_1",
					Text:      "@verifier parser implementation ready",
					Usage:     harness.Usage{CostUSD: 0.01},
				}, nil
			}
			if alias == "verifier" {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt_verifier_1",
					Text:      "@coordinator verified parser cleanly",
					Usage:     harness.Usage{CostUSD: 0.02},
				}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_coord", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Parser Upgrade",
		Goal:  "Implement parser and verify",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	if r.Status != state.RippleStatusActive {
		t.Fatalf("expected active ripple, got %s", r.Status)
	}

	msgs, _ := h.Messages("ops", 10)
	foundStage := false
	for _, m := range msgs {
		if m.Stage != nil && m.Stage.Kind == "ripple" && m.Stage.RippleID == r.ID {
			foundStage = true
		}
	}
	if !foundStage {
		t.Fatalf("expected ripple Stage jump card in bot timeline")
	}

	vMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "verifier",
		Role:  state.TaskRoleVerifier,
		Brief: "Stand by to verify parser work.",
	})
	if err != nil || len(vMembers) != 1 {
		t.Fatalf("AddRippleMembers verifier: %v len=%d", err, len(vMembers))
	}
	waitCondition(t, 3*time.Second, "verifier completed", func() bool {
		tk, err := h.GetTask(vMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})

	pMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "parser",
		Role:  state.TaskRoleWorker,
		Brief: "Build parser and notify @verifier.",
	})
	if err != nil || len(pMembers) != 1 {
		t.Fatalf("AddRippleMembers parser: %v len=%d", err, len(pMembers))
	}

	waitCondition(t, 4*time.Second, "verifier woken and coordinator notified", func() bool {
		mu.Lock()
		defer mu.Unlock()
		vTurns := 0
		for _, c := range calls {
			if strings.HasPrefix(c, "verifier:") {
				vTurns++
			}
		}
		return vTurns >= 2 && coordWoken
	})

	mu.Lock()
	reused := false
	for _, c := range calls {
		if c == "verifier:rt_verifier_1" {
			reused = true
		}
	}
	mu.Unlock()
	if !reused {
		t.Fatalf("expected verifier to reuse runtimeSessionId rt_verifier_1, calls=%v", calls)
	}

	mentions, err := h.ListBotMentions(ctx, "ops", "ver", 10)
	if err != nil {
		t.Fatalf("ListBotMentions: %v", err)
	}
	hasVerifierMention := false
	for _, mc := range mentions {
		if mc.Kind == "member" && mc.Value == "verifier" {
			hasVerifierMention = true
		}
	}
	if !hasVerifierMention {
		t.Fatalf("expected active ripple member @verifier in mentions, got %+v", mentions)
	}

	closedStatus := state.RippleStatusCompleted
	closed, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
		Status:  &closedStatus,
		Summary: "All verified and done.",
	})
	if err != nil {
		t.Fatalf("UpdateRipple close: %v", err)
	}
	if closed.Status != state.RippleStatusCompleted || closed.RetiredCount != 2 {
		t.Fatalf("unexpected closed ripple state: %+v", closed)
	}
}

func TestRippleQuotaPauseAndCrossHarnessModelSwitch(t *testing.T) {
	var primaryAttempts atomic.Int32
	var secondHarnessUsed bool
	var secondPrompt string
	var mu sync.Mutex

	h1 := &taskTestHarness{
		kind: "primary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "builder" {
				primaryAttempts.Add(1)
				return nil, errors.New("HTTP 429 resource_exhausted: quota limit reached")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "ok"}, nil
		},
	}
	h2 := &taskTestHarness{
		kind: "backup",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			secondHarnessUsed = true
			secondPrompt = opts.Prompt
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_backup_1", Text: "@coordinator resumed on backup harness"}, nil
		},
	}

	h, _ := newTaskTestHub(t, h1, nil)
	h.registry.Register(h2)
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Failover", Goal: "Test quota pause"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "builder",
		Brief: "Build module A",
	})
	if err != nil {
		t.Fatal(err)
	}

	waitCondition(t, 3*time.Second, "builder paused_quota", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusPausedQuota
	})
	if got := primaryAttempts.Load(); got != maxTransientTurnRetries+1 {
		t.Fatalf("expected %d attempts on primary quota error before paused_quota, got %d", maxTransientTurnRetries+1, got)
	}

	switched, err := h.SwitchRippleMemberModel(ctx, r.ID, "builder", RippleModelSwitchRequest{
		Harness: "backup",
		Model:   "backup-pro",
		Reason:  "quota failover",
	})
	if err != nil {
		t.Fatalf("SwitchRippleMemberModel: %v", err)
	}
	if switched.Harness != "backup" || switched.Model != "backup-pro" {
		t.Fatalf("unexpected switched member: %+v", switched)
	}

	waitCondition(t, 3*time.Second, "backup harness resumed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return secondHarnessUsed
	})
	mu.Lock()
	gotPrompt := secondPrompt
	mu.Unlock()
	if !strings.Contains(gotPrompt, "Continued on harness backup") {
		t.Fatalf("expected cross-harness handoff brief in prompt, got: %s", gotPrompt)
	}
}

func TestRippleWorktreeDirtyInheritLandConflictAndRetireGuard(t *testing.T) {
	var repoDir string
	th := &taskTestHarness{
		kind: "wtfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			if alias == "editor" {
				dirtyBytes, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, "dirty.txt"))
				if err != nil || string(dirtyBytes) != "uncommitted-before-spawn\n" {
					return nil, errors.New("dirty file not inherited into worktree")
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "feature.txt"), []byte("hello from worker\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wt_s1", Text: "wrote feature.txt"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wt_main", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		repoDir = cfg.Bots[0].Workspace
	})
	initRippleTestGitRepo(t, repoDir)
	if err := os.WriteFile(filepath.Join(repoDir, "dirty.txt"), []byte("uncommitted-before-spawn\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "WT Test", Goal: "Test dirty worktree + land", LandToMain: true})
	if err != nil {
		t.Fatal(err)
	}
	includeDirty := true
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias:        "editor",
		Role:         state.TaskRoleWorker,
		Isolation:    state.TaskIsolationWorktree,
		IncludeDirty: &includeDirty,
		Brief:        "Create feature.txt",
	})
	if err != nil {
		t.Fatalf("AddRippleMembers: %v", err)
	}
	waitCondition(t, 4*time.Second, "editor completed", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})

	diff, err := h.GetTaskDiff(ctx, members[0].ID)
	if err != nil {
		t.Fatalf("GetTaskDiff: %v", err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "feature.txt" {
		t.Fatalf("expected only feature.txt in worker incremental diff, got %+v", diff.Files)
	}

	if _, err := h.RetireRippleMember(ctx, r.ID, "editor", false); err == nil {
		t.Fatalf("expected retire guard to block unlanded worktree edits")
	}

	landRes, err := h.LandRippleMember(ctx, r.ID, "editor", true)
	if err != nil {
		t.Fatalf("LandRippleMember: %v", err)
	}
	if !landRes.Landed || !landRes.RemovedWorktree || len(landRes.AppliedFiles) != 1 || landRes.AppliedFiles[0] != "feature.txt" {
		t.Fatalf("unexpected land result: %+v", landRes)
	}
	gotFeature, err := os.ReadFile(filepath.Join(repoDir, "feature.txt"))
	if err != nil || string(gotFeature) != "hello from worker\n" {
		t.Fatalf("expected feature.txt landed into main repo, got %q err=%v", string(gotFeature), err)
	}

	retired, err := h.RetireRippleMember(ctx, r.ID, "editor", false)
	if err != nil || retired.Status != state.TaskStatusCompleted {
		t.Fatalf("expected clean retire after land, got %+v err=%v", retired, err)
	}
}

func TestRippleWatchdogAndSlashCommand(t *testing.T) {
	var coordPrompts []string
	var mu sync.Mutex
	th := &taskTestHarness{
		kind: "cmdfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordPrompts = append(coordPrompts, opts.Prompt)
			}
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_cmd", Text: "ack"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	if _, err := h.HandleInput(ctx, "ops", "/ripple Refactor auth and billing in parallel", SendOptions{}); err != nil {
		t.Fatalf("HandleInput /ripple: %v", err)
	}
	ripples, err := h.ListRipples("ops", state.RippleListFilter{Status: state.RippleStatusActive})
	if err != nil || len(ripples) != 1 {
		t.Fatalf("expected 1 active ripple from /ripple, got %d err=%v", len(ripples), err)
	}
	mu.Lock()
	if len(coordPrompts) == 0 || !strings.Contains(coordPrompts[0], "Ripple Coordinator Mode Active") {
		t.Fatalf("expected coordinator directive in prompt, got %v", coordPrompts)
	}
	mu.Unlock()

	members, err := h.AddRippleMembers(ctx, ripples[0].ID, RippleAddMembersRequest{
		Alias: "fix",
		Brief: "Fix package tests",
		Tasks: []string{"pkg/auth", "pkg/billing"},
	})
	if err != nil || len(members) != 2 || members[0].Alias != "fix-1" || members[1].Alias != "fix-2" {
		t.Fatalf("unexpected sharded group: %+v err=%v", members, err)
	}
	waitCondition(t, 3*time.Second, "group completed and coordinator idle", func() bool {
		t1, _ := h.GetTask(members[0].ID)
		t2, _ := h.GetTask(members[1].ID)
		h.lanesMu.RLock()
		lane := h.lanes["ops"]
		h.lanesMu.RUnlock()
		coordIdle := lane == nil || (!lane.busy.Load() && lane.queued.Load() == 0)
		return t1 != nil && t2 != nil && t1.Status == state.TaskStatusCompleted && t2.Status == state.TaskStatusCompleted && coordIdle
	})

	countWatchdog := func() int {
		posts, _ := h.ListRipplePosts(ripples[0].ID, state.RipplePostFilter{})
		n := 0
		for _, p := range posts {
			if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Watchdog notice") {
				n++
			}
		}
		return n
	}

	future := time.Now().UTC().Add(5 * time.Minute)
	h.checkStalledRipplesAt(future)
	if n := countWatchdog(); n != 0 {
		t.Fatalf("expected 0 watchdog notices when all members are cleanly completed, got %d", n)
	}

	if cur, ok, err := h.store.GetBotTask(members[0].ID); err == nil && ok {
		cur.Status = state.TaskStatusPausedQuota
		if err := h.store.UpdateBotTask(cur); err != nil {
			t.Fatalf("mark paused_quota: %v", err)
		}
	}
	h.checkStalledRipplesAt(future.Add(5 * time.Minute))
	if n := countWatchdog(); n != 1 {
		t.Fatalf("expected exactly 1 watchdog notice when a member is paused_quota, got %d", n)
	}

	h.checkStalledRipplesAt(future.Add(10 * time.Minute))
	if n := countWatchdog(); n != 1 {
		t.Fatalf("expected watchdog runaway guard to prevent duplicate notice, got %d", n)
	}
}

func TestRippleProjectScopedWorkdirTargetBranchSetupCmdAndCleanup(t *testing.T) {
	extRepo := filepath.Join(t.TempDir(), "ext-project")
	initRippleTestGitRepo(t, extRepo)
	if err := os.WriteFile(filepath.Join(extRepo, ".gitignore"), []byte(".setup_ran\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "--no-verify", "-m", "chore: gitignore"}} {
		cmd := exec.Command("git", append([]string{"-C", extRepo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}

	var mu sync.Mutex
	var builderConfigWS, builderExecWS, verifierPrompt string
	var botWS string

	th := &taskTestHarness{
		kind: "projfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			alias := opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			switch alias {
			case "builder":
				mu.Lock()
				builderConfigWS = opts.ConfigWorkspace
				builderExecWS = opts.Bot.Workspace
				mu.Unlock()
				if _, err := os.Stat(filepath.Join(opts.Bot.Workspace, ".setup_ran")); err != nil {
					return nil, errors.New("setupCmd did not run in worker worktree: " + err.Error())
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "module.go"), []byte("package ext\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_builder", Text: "implemented module.go"}, nil
			case "qa":
				mu.Lock()
				verifierPrompt = opts.Prompt
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_qa", Text: "verified"}, nil
			case "leftover":
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "scratch.txt"), []byte("leftover\n"), 0o644); err != nil {
					return nil, err
				}
				return nil, errors.New("simulated failure")
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ok"}, nil
			}
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		botWS = cfg.Bots[0].Workspace
	})
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:        "ops",
		Title:        "External Project",
		Goal:         "Build module on integration branch",
		Workdir:      extRepo,
		TargetBranch: "feat/ripple-int",
		SetupCmd:     "echo ready > .setup_ran",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	if r.RepoRoot == "" || r.TargetBranch != "feat/ripple-int" || r.TargetWorktreePath == "" {
		t.Fatalf("unexpected project-scoped ripple fields: %+v", r)
	}
	if _, err := os.Stat(r.TargetWorktreePath); err != nil {
		t.Fatalf("expected target worktree directory on disk: %v", err)
	}

	bMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "builder",
		Role:  state.TaskRoleWorker,
		Brief: "Write module.go",
	})
	if err != nil || len(bMembers) != 1 {
		t.Fatalf("AddRippleMembers builder: %v len=%d", err, len(bMembers))
	}
	if bMembers[0].Isolation != state.TaskIsolationWorktree {
		t.Fatalf("expected worker to default to worktree in git repo, got %q", bMembers[0].Isolation)
	}
	waitCondition(t, 4*time.Second, "builder completed", func() bool {
		tk, err := h.GetTask(bMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})

	mu.Lock()
	gotConfigWS := builderConfigWS
	gotExecWS := builderExecWS
	mu.Unlock()
	if gotConfigWS != botWS {
		t.Fatalf("ConfigWorkspace = %q, want original bot workspace %q", gotConfigWS, botWS)
	}
	if gotExecWS == "" || gotExecWS == botWS || gotExecWS == extRepo {
		t.Fatalf("expected isolated worktree exec workspace, got %q", gotExecWS)
	}

	vMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "qa",
		Role:  state.TaskRoleVerifier,
		Brief: "Verify builder changes",
	})
	if err != nil || len(vMembers) != 1 {
		t.Fatalf("AddRippleMembers qa: %v", err)
	}
	if vMembers[0].Isolation != state.TaskIsolationCurrent {
		t.Fatalf("expected verifier to default to current isolation, got %q", vMembers[0].Isolation)
	}
	waitCondition(t, 4*time.Second, "qa completed", func() bool {
		tk, err := h.GetTask(vMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	mu.Lock()
	gotVPrompt := verifierPrompt
	mu.Unlock()
	if !strings.Contains(gotVPrompt, "pebble ripple diff") || !strings.Contains(gotVPrompt, "worktreePath") || !strings.Contains(gotVPrompt, "feat/ripple-int") {
		t.Fatalf("expected verifier prompt to guide diff & worktree verification, got:\n%s", gotVPrompt)
	}

	diff, err := h.GetRippleMemberDiff(ctx, r.ID, "builder")
	if err != nil || len(diff.Files) != 1 || diff.Files[0].Path != "module.go" {
		t.Fatalf("unexpected GetRippleMemberDiff: %+v err=%v", diff, err)
	}

	landRes, err := h.LandRippleMember(ctx, r.ID, "builder", true)
	if err != nil {
		t.Fatalf("LandRippleMember: %v", err)
	}
	if !landRes.Landed || !landRes.RemovedWorktree || landRes.TargetBranch != "feat/ripple-int" || landRes.CommitSHA == "" {
		t.Fatalf("unexpected target-branch land result: %+v", landRes)
	}
	if _, err := os.Stat(filepath.Join(extRepo, "module.go")); !os.IsNotExist(err) {
		t.Fatalf("expected main extRepo working tree to stay untouched, stat err=%v", err)
	}
	builderAfter, err := h.GetTask(bMembers[0].ID)
	if err != nil || builderAfter.Status != state.TaskStatusCompleted || builderAfter.FinishedAt == "" {
		t.Fatalf("expected builder transitioned to completed with FinishedAt after land+removeWorktree, got %+v err=%v", builderAfter, err)
	}
	posts, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	foundTargetPost := false
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "feat/ripple-int") && strings.Contains(p.Body, landRes.CommitSHA[:7]) {
			foundTargetPost = true
		}
	}
	if !foundTargetPost {
		t.Fatalf("expected system board post with targetBranch and commit SHA, posts=%+v", posts)
	}

	cMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "cleanw",
		Role:  state.TaskRoleWorker,
		Brief: "Inspect without editing",
	})
	if err != nil || len(cMembers) != 1 {
		t.Fatalf("AddRippleMembers cleanw: %v", err)
	}
	waitCondition(t, 4*time.Second, "cleanw completed", func() bool {
		tk, err := h.GetTask(cMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})
	cleanWTPath := cMembers[0].WorktreePath
	if cleanWTPath == "" {
		t.Fatalf("expected cleanw to have worktree path")
	}

	fMembers, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "leftover",
		Role:  state.TaskRoleWorker,
		Brief: "Fail with leftover worktree",
	})
	if err != nil || len(fMembers) != 1 {
		t.Fatalf("AddRippleMembers leftover: %v", err)
	}
	waitCondition(t, 4*time.Second, "leftover failed", func() bool {
		tk, err := h.GetTask(fMembers[0].ID)
		return err == nil && tk.Status == state.TaskStatusFailed
	})
	failedBefore, _ := h.GetTask(fMembers[0].ID)
	if failedBefore.WorktreePath == "" {
		t.Fatalf("expected failed member to still have leftover worktree before cleanup")
	}
	leftoverWTPath := failedBefore.WorktreePath
	targetWTPath := r.TargetWorktreePath

	completedStatus := state.RippleStatusCompleted
	closed, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
		Status:  &completedStatus,
		Summary: "Done on feat/ripple-int",
	})
	if err != nil {
		t.Fatalf("UpdateRipple close: %v", err)
	}
	if closed.TargetWorktreePath != "" || closed.TargetBranch != "feat/ripple-int" {
		t.Fatalf("expected TargetWorktreePath cleared and TargetBranch preserved on close, got %+v", closed)
	}
	if _, err := os.Stat(targetWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected temporary target worktree directory removed on close, stat err=%v", err)
	}

	if _, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{CleanupWorktrees: true}); err != nil {
		t.Fatalf("idempotent post-close UpdateRipple(cleanupWorktrees=true): %v", err)
	}
	if _, err := os.Stat(cleanWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected clean member worktree cleaned up, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(leftoverWTPath, "scratch.txt")); err != nil {
		t.Fatalf("dirty leftover worktree must be preserved without ForceCleanupWorktrees: %v", err)
	}
	qaAfter, _ := h.GetTask(vMembers[0].ID)
	if qaAfter.BaseRef != "" || qaAfter.CheckpointRef != "" {
		t.Fatalf("expected current-isolation qa hidden refs cleared on cleanup, got %+v", qaAfter)
	}
	postsAfterClean, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	sawPreservedNotice := false
	for _, p := range postsAfterClean {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "@leftover") && strings.Contains(p.Body, "--force") {
			sawPreservedNotice = true
			break
		}
	}
	if !sawPreservedNotice {
		t.Fatalf("expected system notice about preserved dirty @leftover worktree, posts=%+v", postsAfterClean)
	}

	if _, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{CleanupWorktrees: true, ForceCleanupWorktrees: true}); err != nil {
		t.Fatalf("post-close UpdateRipple(ForceCleanupWorktrees=true): %v", err)
	}
	if _, err := os.Stat(leftoverWTPath); !os.IsNotExist(err) {
		t.Fatalf("expected dirty leftover member worktree cleaned up with ForceCleanupWorktrees=true, stat err=%v", err)
	}
	failedAfter, _ := h.GetTask(fMembers[0].ID)
	if failedAfter.WorktreePath != "" || failedAfter.WorktreeBranch != "" {
		t.Fatalf("expected failed member worktree metadata cleared, got %+v", failedAfter)
	}

	out, err := exec.Command("git", "-C", extRepo, "show", "feat/ripple-int:module.go").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "package ext" {
		t.Fatalf("expected feat/ripple-int branch preserved with module.go, out=%q err=%v", string(out), err)
	}
}

func TestRippleAddMembersPreValidationAndNonGitFallback(t *testing.T) {
	nonGitDir := t.TempDir()
	th := &taskTestHarness{
		kind: "valfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	if _, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:        "ops",
		Title:        "Bad Target",
		Workdir:      nonGitDir,
		TargetBranch: "feat/no-git",
	}); err == nil {
		t.Fatal("expected CreateRipple with targetBranch in non-git dir to fail")
	}

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:   "ops",
		Title:   "NonGit",
		Goal:    "Check pre-validation",
		Workdir: nonGitDir,
	})
	if err != nil {
		t.Fatalf("CreateRipple non-git: %v", err)
	}
	postsBefore, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})

	if _, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias:     "badwt",
		Role:      state.TaskRoleWorker,
		Isolation: state.TaskIsolationWorktree,
		Brief:     "Should never appear on board",
	}); err == nil {
		t.Fatal("expected explicit isolation=worktree in non-git dir to fail")
	}
	postsAfter, _ := h.ListRipplePosts(r.ID, state.RipplePostFilter{})
	if len(postsAfter) != len(postsBefore) {
		t.Fatalf("failed AddRippleMembers leaked %d board posts", len(postsAfter)-len(postsBefore))
	}

	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "plain",
		Role:  state.TaskRoleWorker,
		Brief: "Work in non-git dir",
	})
	if err != nil || len(members) != 1 || members[0].Isolation != state.TaskIsolationCurrent {
		t.Fatalf("expected non-git worker fallback to current, got %+v err=%v", members, err)
	}
}

func TestRippleRetireStopsActiveWorkerAndFailsClosed(t *testing.T) {
	started := make(chan struct{})
	var repoDir string
	th := &taskTestHarness{
		kind: "retirefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "busy" {
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("wip\n"), 0o644); err != nil {
					return nil, err
				}
				select {
				case <-started:
				default:
					close(started)
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_ok", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		repoDir = cfg.Bots[0].Workspace
	})
	initRippleTestGitRepo(t, repoDir)
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Retire Guard", Goal: "Test active retire"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias:     "busy",
		Role:      state.TaskRoleWorker,
		Isolation: state.TaskIsolationWorktree,
		Brief:     "Write unlanded.txt and stay active",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for busy worker to start")
	}

	_, err = h.RetireRippleMember(ctx, r.ID, "busy", false)
	var unlanded *UnlandedWorktreeChangesError
	if !errors.Is(err, ErrUnlandedWorktreeChanges) || !errors.As(err, &unlanded) {
		t.Fatalf("expected UnlandedWorktreeChangesError, got %v", err)
	}
	if unlanded.Alias != "busy" || len(unlanded.Files) != 1 || unlanded.Files[0] != "unlanded.txt" {
		t.Fatalf("unexpected UnlandedWorktreeChangesError payload: %+v", unlanded)
	}

	tk, _ := h.GetTask(members[0].ID)
	if err := os.RemoveAll(tk.WorktreePath); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RetireRippleMember(ctx, r.ID, "busy", false); err == nil {
		t.Fatal("expected RetireRippleMember(force=false) to fail closed when worktree diff inspection fails")
	}

	retired, err := h.RetireRippleMember(ctx, r.ID, "busy", true)
	if err != nil || (retired.Status != state.TaskStatusCompleted && retired.Status != state.TaskStatusCancelled && retired.Status != state.TaskStatusFailed) {
		t.Fatalf("expected force retire to succeed, got %+v err=%v", retired, err)
	}
}

func TestRippleSwitchHarnessClearsStaleModelAndRemoteUpdateTask(t *testing.T) {
	h1 := &taskTestHarness{
		kind: "primary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done"}, nil
		},
	}
	h2 := &taskTestHarness{
		kind: "secondary",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s2", Text: "done"}, nil
		},
	}
	h, store := newTaskTestHub(t, h1, func(cfg *config.HubConfig) {
		cfg.DefaultModels = map[string]string{"secondary": "sec-default"}
	})
	h.registry.Register(h2)
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Model Switch", Goal: "Clear stale model"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "coder",
		Model: "primary-only-model",
		Brief: "Do work",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 3*time.Second, "coder completed", func() bool {
		tk, err := h.GetTask(members[0].ID)
		return err == nil && tk.Status == state.TaskStatusCompleted
	})

	noResume := false
	switched, err := h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{
		Harness: "secondary",
		Model:   "",
		Resume:  &noResume,
	})
	if err != nil {
		t.Fatalf("SwitchRippleMemberModel: %v", err)
	}
	if switched.Harness != "secondary" || switched.Model != "sec-default" {
		t.Fatalf("expected harness=secondary model=sec-default, got harness=%q model=%q", switched.Harness, switched.Model)
	}

	remoteTask := state.BotTask{
		ID:       "tsk_remote_upd",
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Status:   state.TaskStatusWaiting,
		DeviceID: "remote-node-1",
		Harness:  "claude",
		Model:    "sonnet",
	}
	if _, err := store.CreateBotTask(remoteTask); err != nil {
		t.Fatal(err)
	}
	h.tasksMu.Lock()
	if h.remoteTasks == nil {
		h.remoteTasks = make(map[string]*remoteTaskBridge)
	}
	h.remoteTasks[remoteTask.ID] = &remoteTaskBridge{taskID: remoteTask.ID}
	h.tasksMu.Unlock()

	remoteOnlyHarness := "remote-only-harness"
	remoteNewModel := "remote-v2"
	updated, err := h.UpdateTask(ctx, remoteTask.ID, TaskUpdate{
		Harness: &remoteOnlyHarness,
		Model:   &remoteNewModel,
	})
	if err != nil {
		t.Fatalf("UpdateTask on remote task failed (should skip local registry check): %v", err)
	}
	if updated.Harness != remoteOnlyHarness || updated.Model != remoteNewModel {
		t.Fatalf("unexpected updated remote task: %+v", updated)
	}
	h.tasksMu.Lock()
	_, stillCached := h.remoteTasks[remoteTask.ID]
	h.tasksMu.Unlock()
	if stillCached {
		t.Fatal("expected cached remoteTaskBridge to be evicted on harness/model update")
	}
}

func TestRippleLastReadSeqPostConsumptionAndRapidMentionCoalescing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu              sync.Mutex
		verifierPrompts []string
		failNext        bool
		blockTurn       bool
		turnEntered     chan struct{}
		releaseTurn     chan struct{}
	)

	primary := &taskTestHarness{
		kind: "rcursorprimary",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "verifier" {
				mu.Lock()
				verifierPrompts = append(verifierPrompts, opts.Prompt)
				shouldFail := failNext
				shouldBlock := blockTurn
				blockTurn = false
				entered := turnEntered
				release := releaseTurn
				mu.Unlock()
				if shouldFail {
					return nil, errors.New("HTTP 429 quota limit reached")
				}
				if shouldBlock {
					close(entered)
					<-release
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "v_primary_1", Text: ""}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_1", Text: "ok"}, nil
		},
	}
	backup := &taskTestHarness{
		kind: "rcursorbackup",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "verifier" {
				mu.Lock()
				verifierPrompts = append(verifierPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "v_backup_1", Text: ""}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_2", Text: "ok"}, nil
		},
	}

	h, store := newTaskTestHub(t, primary, nil)
	h.registry.Register(backup)

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Cursor Durability", Goal: "No swallowed mentions"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "verifier",
		Role:  state.TaskRoleVerifier,
		Brief: "Verify work",
	})
	if err != nil {
		t.Fatal(err)
	}
	verifierID := members[0].ID
	waitCondition(t, 4*time.Second, "verifier initial completed", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted
	})
	initialTk, _ := h.GetTask(verifierID)
	initialCursor := initialTk.LastReadSeq

	mu.Lock()
	failNext = true
	mu.Unlock()
	p1, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier please inspect patch one",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "verifier paused_quota", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusPausedQuota
	})
	mu.Lock()
	failNext = false
	mu.Unlock()
	pausedTk, _ := h.GetTask(verifierID)
	if pausedTk.LastReadSeq != initialCursor {
		t.Fatalf("LastReadSeq must NOT advance on failed/paused wakeup: got %d, want %d (post seq=%d)", pausedTk.LastReadSeq, initialCursor, p1.Seq)
	}
	pendAfterFail, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, verifierID, 20)
	if len(pendAfterFail) != 1 || pendAfterFail[0].BoardSeq != p1.Seq {
		t.Fatalf("expected unconsumed ripple delivery preserved in pending, got %+v", pendAfterFail)
	}

	p2, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier also inspect patch two",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := h.SwitchRippleMemberModel(ctx, r.ID, "verifier", RippleModelSwitchRequest{
		Harness: "rcursorbackup",
		Model:   "backup-1",
	}); err != nil {
		t.Fatalf("SwitchRippleMemberModel: %v", err)
	}
	waitCondition(t, 4*time.Second, "verifier completed after backup consumption", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == p2.Seq
	})
	if pendNow, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, verifierID, 10); len(pendNow) != 0 {
		t.Fatalf("expected 0 pending deliveries after consumption, got %+v", pendNow)
	}
	mu.Lock()
	recoveredPrompt := verifierPrompts[len(verifierPrompts)-1]
	mu.Unlock()
	if !strings.Contains(recoveredPrompt, "please inspect patch one") || !strings.Contains(recoveredPrompt, "also inspect patch two") {
		t.Fatalf("expected coalesced unread digest containing both posts, got:\n%s", recoveredPrompt)
	}

	resumeFalse := false
	if _, err := h.SwitchRippleMemberModel(ctx, r.ID, "verifier", RippleModelSwitchRequest{
		Harness: "rcursorprimary",
		Model:   "primary-1",
		Resume:  &resumeFalse,
	}); err != nil {
		t.Fatalf("SwitchRippleMemberModel back to primary: %v", err)
	}
	turnEntered = make(chan struct{})
	releaseTurn = make(chan struct{})
	mu.Lock()
	blockTurn = true
	promptsBeforeStorm := len(verifierPrompts)
	mu.Unlock()

	pBlock, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier start blocking turn",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-turnEntered

	pStorm1, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier storm item one",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:   state.RippleAuthorUser,
		AuthorAlias:  "user",
		Body:         "intermediate context note",
		SuppressWake: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pStorm2, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier storm item two",
	})
	if err != nil {
		t.Fatal(err)
	}
	pStorm3, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "@verifier storm item three",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pBlock
	_ = pStorm1
	_ = pStorm2

	midTk, _ := h.GetTask(verifierID)
	if midTk.LastReadSeq >= pStorm3.Seq {
		t.Fatalf("LastReadSeq prematurely advanced to %d before consumption of %d", midTk.LastReadSeq, pStorm3.Seq)
	}

	close(releaseTurn)
	waitCondition(t, 4*time.Second, "verifier consumed coalesced storm", func() bool {
		tk, gerr := h.GetTask(verifierID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == pStorm3.Seq
	})

	mu.Lock()
	stormPrompts := append([]string(nil), verifierPrompts[promptsBeforeStorm:]...)
	mu.Unlock()
	if len(stormPrompts) != 2 {
		t.Fatalf("expected 2 turns (1 blocked + 1 coalesced storm), got %d", len(stormPrompts))
	}
	coalesced := stormPrompts[1]
	for _, want := range []string{"storm item one", "intermediate context note", "storm item two", "storm item three"} {
		if !strings.Contains(coalesced, want) {
			t.Fatalf("expected coalesced digest to include %q, got:\n%s", want, coalesced)
		}
		if strings.Count(coalesced, want) != 1 {
			t.Fatalf("expected %q exactly once (deduplicated), got %d in:\n%s", want, strings.Count(coalesced, want), coalesced)
		}
	}

	beforeCoord, _ := h.GetRipple(r.ID)
	bogusRipple := *beforeCoord
	bogusRipple.BotID = "missing-bot"
	h.wakeRippleCoordinator(bogusRipple, *pStorm3)
	afterFailedCoord, _ := h.GetRipple(r.ID)
	if afterFailedCoord.CoordinatorReadSeq != beforeCoord.CoordinatorReadSeq {
		t.Fatalf("CoordinatorReadSeq advanced despite failed SendAsync: before=%d after=%d", beforeCoord.CoordinatorReadSeq, afterFailedCoord.CoordinatorReadSeq)
	}
}

func TestRippleCrossHarnessRoundTripResumesOriginalSessionWithDelta(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	type rec struct {
		harness   string
		sessionID string
		prompt    string
	}
	var (
		mu    sync.Mutex
		calls []rec
	)
	hA := &taskTestHarness{
		kind: "rha",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "coder" {
				mu.Lock()
				calls = append(calls, rec{harness: "rha", sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_rha_1", Text: "rha-done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_rha", Text: "ok"}, nil
		},
	}
	hB := &taskTestHarness{
		kind: "rhb",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "coder" {
				mu.Lock()
				calls = append(calls, rec{harness: "rhb", sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_rhb_1", Text: "rhb-fixed-tests"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_rhb", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, hA, nil)
	h.registry.Register(hB)

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "RoundTrip", Goal: "A->B->A"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias:   "coder",
		Harness: "rha",
		Model:   "a-pro",
		Brief:   "Initial implementation on A",
	})
	if err != nil {
		t.Fatal(err)
	}
	coderID := members[0].ID
	waitCondition(t, 4*time.Second, "coder completed after turn 1 on A", func() bool {
		tk, gerr := h.GetTask(coderID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.RuntimeSessionID == "rt_rha_1"
	})

	resumeFalse := false
	if _, err := h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{
		Harness: "rhb",
		Model:   "b-pro",
		Resume:  &resumeFalse,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendToTask(ctx, coderID, "fix failing unit tests on B"); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "coder completed after turn 2 on B", func() bool {
		tk, gerr := h.GetTask(coderID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.RuntimeSessionID == "rt_rhb_1"
	})

	switchedBack, err := h.SwitchRippleMemberModel(ctx, r.ID, "coder", RippleModelSwitchRequest{
		Harness: "rha",
		Model:   "a-pro",
		Resume:  &resumeFalse,
	})
	if err != nil || switchedBack.RuntimeSessionID != "rt_rha_1" {
		t.Fatalf("expected rt_rha_1 restored on switch back to A, got %+v err=%v", switchedBack, err)
	}
	if _, err := h.SendToTask(ctx, coderID, "wrap up on A"); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "coder waiting after turn 3 back on A", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(calls) >= 3
	})

	mu.Lock()
	c2, c3 := calls[1], calls[2]
	mu.Unlock()
	if c2.harness != "rhb" || c2.sessionID != "" || !strings.Contains(c2.prompt, "Continued on harness rhb") {
		t.Fatalf("unexpected Turn 2 on B: %+v", c2)
	}
	if c3.harness != "rha" || c3.sessionID != "rt_rha_1" {
		t.Fatalf("expected Turn 3 back on A to resume rt_rha_1, got %+v", c3)
	}
	if !strings.Contains(c3.prompt, "Delta turns since your last turn") || !strings.Contains(c3.prompt, "rhb-fixed-tests") {
		t.Fatalf("expected Turn 3 delta handoff with B's reply, got:\n%s", c3.prompt)
	}
}

func TestRipplePromptsUseCLIToolsNotNonCoreMCP(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "promptfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Prompt Check", Goal: "Verify toolset alignment"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_1",
		AuthorAlias: "worker",
		Mentions:    []string{"coordinator"},
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator status update",
	})
	if err != nil {
		t.Fatal(err)
	}

	prompts := map[string]string{
		"initial":     formatRippleMemberInitialPrompt(*r, "worker", state.TaskRoleWorker, "Do work", ""),
		"digest":      h.buildRippleUnreadDigest(*r, 0, p.Seq),
		"emptyDigest": h.buildRippleUnreadDigest(*r, p.Seq, p.Seq),
		"coordinator": buildCoordinatorDirectivePrompt(*r, "Ship feature"),
	}
	for name, text := range prompts {
		if strings.Contains(text, "`ripple_post`") || strings.Contains(text, "`ripple_read`") {
			t.Fatalf("prompt %s must not reference non-core MCP tool ripple_post/ripple_read:\n%s", name, text)
		}
		if !strings.Contains(text, "pebble ripple post") {
			t.Fatalf("prompt %s should instruct accurate CLI `pebble ripple post`, got:\n%s", name, text)
		}
	}
}

func TestRippleCloseSafeCleanupAndCoordinatorReminder(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{"base.txt": []byte("v1\n")})

	var mu sync.Mutex
	var coordPrompts []string
	th := &taskTestHarness{
		kind: "safeclose",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] {
			case "landedw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "landed.txt"), []byte("ok\n"), 0o644)
			case "dirtyw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded.txt"), []byte("keep\n"), 0o644)
			case "tempw":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "tmp.txt"), []byte("scratch\n"), 0o644)
			case "":
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:      "ops",
		Title:      "Safe Close",
		Goal:       "Verify clean vs dirty cleanup on close",
		Workdir:    repo,
		LandToMain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	mLanded, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "landedw", Role: state.TaskRoleWorker, Brief: "edit landed.txt"})
	if err != nil {
		t.Fatal(err)
	}
	mDirty, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "dirtyw", Role: state.TaskRoleWorker, Brief: "edit unlanded.txt"})
	if err != nil {
		t.Fatal(err)
	}
	mTemp, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "tempw", Role: state.TaskRoleWorker, Isolation: state.TaskIsolationTempDir, Brief: "write temp"})
	if err != nil {
		t.Fatal(err)
	}
	mCur, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "qa", Role: state.TaskRoleVerifier, Brief: "verify"})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{mLanded[0].ID, mDirty[0].ID, mTemp[0].ID, mCur[0].ID} {
		waitCondition(t, 4*time.Second, "member completed: "+id, func() bool {
			tk, gerr := h.GetTask(id)
			return gerr == nil && tk.Status == state.TaskStatusCompleted
		})
	}

	if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    mCur[0].ID,
		AuthorAlias: "qa",
		Body:        "@coordinator ready to land",
	}); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "coordinator woken with reminder", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(coordPrompts) > 0
	})
	mu.Lock()
	gotCoordPrompt := coordPrompts[len(coordPrompts)-1]
	mu.Unlock()
	if !strings.Contains(gotCoordPrompt, "--remove-worktree") || !strings.Contains(gotCoordPrompt, "--cleanup-worktrees") || !strings.Contains(gotCoordPrompt, "plain language") {
		t.Fatalf("expected Coordinator Reminder to include --remove-worktree, --cleanup-worktrees, and plain language guidance, got:\n%s", gotCoordPrompt)
	}

	if res, err := h.LandRippleMember(ctx, r.ID, "landedw", false); err != nil || !res.Landed || res.RemovedWorktree {
		t.Fatalf("LandRippleMember(removeWorktree=false): res=%+v err=%v", res, err)
	}

	completed := state.RippleStatusCompleted
	if _, err := h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
		Status:           &completed,
		Summary:          "Wrapped up",
		CleanupWorktrees: true,
	}); err != nil {
		t.Fatalf("UpdateRipple close with safe cleanup: %v", err)
	}

	if _, err := os.Stat(mLanded[0].WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected clean landed member worktree removed on close, stat err=%v", err)
	}
	if _, err := os.Stat(mTemp[0].WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected temp_dir member removed on close, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(mDirty[0].WorktreePath, "unlanded.txt")); err != nil {
		t.Fatalf("expected dirty member worktree preserved on safe close: %v", err)
	}
	qaAfter, _ := h.GetTask(mCur[0].ID)
	if qaAfter.BaseRef != "" || qaAfter.CheckpointRef != "" {
		t.Fatalf("expected current verifier hidden refs cleared on close, got %+v", qaAfter)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "landed.txt")); string(got) != "ok\n" {
		t.Fatalf("expected landed.txt in main repo intact, got %q", string(got))
	}
}

func TestRippleAutoPostDoesNotDuplicateBeyond200Posts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var hRef *Hub
	var rippleIDRef string
	var explicitPost atomic.Bool
	explicitPost.Store(true)

	th := &taskTestHarness{
		kind: "r200fake",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "worker" {
				if explicitPost.Load() {
					_, err := hRef.PostRippleBoard(tctx, rippleIDRef, RipplePostRequest{
						AuthorKind:   state.RippleAuthorWorker,
						AuthorID:     opts.ExtraEnv["PEBBLE_TASK_ID"],
						AuthorAlias:  "worker",
						Kind:         state.RipplePostKindUpdate,
						Body:         "@coordinator explicit update beyond 200 posts",
						SuppressWake: true,
					})
					if err != nil {
						return nil, err
					}
				}
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt_r200",
					Text:      "final turn summary text",
				}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_r200", Text: "ok"}, nil
		},
	}

	h, store := newTaskTestHub(t, th, nil)
	hRef = h

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Long Board Ripple",
		Goal:  "Verify >200 board posts do not trigger auto-post duplicates",
	})
	if err != nil {
		t.Fatal(err)
	}
	rippleIDRef = r.ID

	for i := 0; i < 215; i++ {
		if _, err := store.AppendRipplePost(state.RipplePost{
			RippleID:    r.ID,
			BotID:       "ops",
			AuthorKind:  state.RippleAuthorSystem,
			AuthorID:    "system",
			AuthorAlias: "system",
			Kind:        state.RipplePostKindSystem,
			Body:        fmt.Sprintf("historical post #%d", i+1),
		}); err != nil {
			t.Fatalf("seed post %d: %v", i, err)
		}
	}

	beforeCount, err := store.CountRipplePosts(r.ID)
	if err != nil || beforeCount <= 200 {
		t.Fatalf("expected >200 seeded posts, got %d err=%v", beforeCount, err)
	}

	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "worker",
		Brief: "Post update explicitly",
	})
	if err != nil {
		t.Fatal(err)
	}
	workerID := members[0].ID
	waitCondition(t, 4*time.Second, "worker completed after explicit post", func() bool {
		tk, gErr := h.GetTask(workerID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})

	postsAfterExplicit, err := store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: int64(beforeCount), Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	workerPosts := 0
	for _, p := range postsAfterExplicit {
		if p.AuthorID == workerID {
			workerPosts++
			if strings.Contains(p.Body, "final turn summary text") {
				t.Fatalf("unexpected auto-posted duplicate when worker already posted beyond 200 posts: %+v", postsAfterExplicit)
			}
		}
	}
	if workerPosts != 1 {
		t.Fatalf("expected exactly 1 explicit worker post beyond #200, got %d: %+v", workerPosts, postsAfterExplicit)
	}

	explicitPost.Store(false)
	beforeSecond, _ := store.LatestRipplePost(r.ID)
	if _, err := h.SendToTask(ctx, workerID, "now reply without posting explicitly"); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "worker auto-posted when silent on board", func() bool {
		tail, _ := store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: beforeSecond.Seq, Limit: 20})
		for _, p := range tail {
			if p.AuthorID == workerID && strings.Contains(p.Body, "final turn summary text") {
				return true
			}
		}
		return false
	})
}

func TestRippleCoordinatorWakeCoalescesConcurrentBurst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu             sync.Mutex
		coordPrompts   []string
		blockNextCoord bool
		coordEntered   chan struct{}
		releaseCoord   chan struct{}
	)
	th := &taskTestHarness{
		kind: "rcoalesce",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				shouldBlock := blockNextCoord
				blockNextCoord = false
				entered := coordEntered
				release := releaseCoord
				if !shouldBlock {
					coordPrompts = append(coordPrompts, opts.Prompt)
				}
				mu.Unlock()
				if shouldBlock {
					close(entered)
					<-release
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_coalesce", Text: "ok"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "worker_coalesce", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, nil)

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Burst Coalescing",
		Goal:  "Verify concurrent @coordinator posts coalesce into one coordinator turn",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}

	// 1. Four concurrent @coordinator posts arriving in a burst while coordinator lane is idle
	// must merge into a single consolidated Coordinator turn containing all 4 posts.
	startBarrier := make(chan struct{})
	var wg sync.WaitGroup
	var seqMu sync.Mutex
	var maxBurstSeq int64
	errs := make(chan error, 4)

	for i := 1; i <= 4; i++ {
		wg.Add(1)
		idx := i
		go func() {
			defer wg.Done()
			<-startBarrier
			p, pErr := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
				AuthorKind:  state.RippleAuthorWorker,
				AuthorID:    fmt.Sprintf("tsk_w%d", idx),
				AuthorAlias: fmt.Sprintf("worker-%d", idx),
				Kind:        state.RipplePostKindUpdate,
				Body:        fmt.Sprintf("@coordinator worker-%d finished slice #%d cleanly", idx, idx),
			})
			if pErr != nil {
				errs <- pErr
				return
			}
			seqMu.Lock()
			if p.Seq > maxBurstSeq {
				maxBurstSeq = p.Seq
			}
			seqMu.Unlock()
		}()
	}
	close(startBarrier)
	wg.Wait()
	close(errs)
	for pErr := range errs {
		t.Fatalf("concurrent PostRippleBoard failed: %v", pErr)
	}

	waitCondition(t, 4*time.Second, "consolidated coordinator turn ran", func() bool {
		cur, gErr := h.GetRipple(r.ID)
		mu.Lock()
		n := len(coordPrompts)
		mu.Unlock()
		return gErr == nil && cur.CoordinatorReadSeq == maxBurstSeq && n >= 1
	})

	// Wait past another full coalesce window to confirm no duplicate coordinator turns fire.
	time.Sleep(250 * time.Millisecond)

	mu.Lock()
	burstPrompts := append([]string(nil), coordPrompts...)
	mu.Unlock()
	if len(burstPrompts) != 1 {
		t.Fatalf("expected exactly 1 consolidated coordinator turn for 4 concurrent posts, got %d", len(burstPrompts))
	}
	for i := 1; i <= 4; i++ {
		want := fmt.Sprintf("worker-%d finished slice #%d cleanly", i, i)
		if !strings.Contains(burstPrompts[0], want) {
			t.Fatalf("consolidated coordinator digest missing %q:\n%s", want, burstPrompts[0])
		}
		if strings.Count(burstPrompts[0], want) != 1 {
			t.Fatalf("expected %q once in consolidated digest, got %d:\n%s", want, strings.Count(burstPrompts[0], want), burstPrompts[0])
		}
	}

	// 2. While the coordinator botLane is busy on an in-flight turn, @coordinator posts and
	// failure alerts arriving across multiple coalesce windows merge into one follow-up turn.
	h.setRippleCoordWakeWindow(45 * time.Millisecond)

	coordEntered = make(chan struct{})
	releaseCoord = make(chan struct{})
	mu.Lock()
	blockNextCoord = true
	promptsBeforeBusy := len(coordPrompts)
	mu.Unlock()

	busyDone := make(chan error, 1)
	go func() {
		_, sErr := h.Send(ctx, "ops", "user blocking turn", SendOptions{Source: "web"})
		busyDone <- sErr
	}()
	<-coordEntered

	if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_w1",
		AuthorAlias: "worker-1",
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator busy-wave update A",
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(70 * time.Millisecond)

	if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_w2",
		AuthorAlias: "worker-2",
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator busy-wave update B",
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(70 * time.Millisecond)

	h.notifyRippleWorkerFailed(state.BotTask{
		RippleID: r.ID,
		Alias:    "worker-3",
	}, "simulated worker crash")

	lastBusyPost, err := h.store.LatestRipplePost(r.ID)
	if err != nil || lastBusyPost == nil {
		t.Fatalf("LatestRipplePost: %v", err)
	}

	close(releaseCoord)
	if sErr := <-busyDone; sErr != nil {
		t.Fatalf("blocking Send failed: %v", sErr)
	}

	waitCondition(t, 4*time.Second, "single follow-up coordinator turn after busy lane cleared", func() bool {
		cur, gErr := h.GetRipple(r.ID)
		mu.Lock()
		n := len(coordPrompts)
		mu.Unlock()
		return gErr == nil && cur.CoordinatorReadSeq == lastBusyPost.Seq && n > promptsBeforeBusy
	})
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	busyFollowUps := append([]string(nil), coordPrompts[promptsBeforeBusy:]...)
	mu.Unlock()
	if len(busyFollowUps) != 1 {
		t.Fatalf("expected 1 consolidated follow-up turn after busy lane, got %d", len(busyFollowUps))
	}
	for _, want := range []string{"busy-wave update A", "busy-wave update B", "Member @worker-3 failed: simulated worker crash"} {
		if !strings.Contains(busyFollowUps[0], want) {
			t.Fatalf("expected busy-lane follow-up digest to include %q, got:\n%s", want, busyFollowUps[0])
		}
	}

	// 3. P0 cursor safety: failed SendAsync during coalesced flush must NOT advance CoordinatorReadSeq.
	extraPost, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:   state.RippleAuthorWorker,
		AuthorID:     "tsk_w4",
		AuthorAlias:  "worker-4",
		Kind:         state.RipplePostKindUpdate,
		Body:         "@coordinator unread post for failed-send test",
		SuppressWake: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	beforeFail, _ := h.GetRipple(r.ID)
	badRipple := *beforeFail
	badRipple.BotID = "nonexistent-bot"
	h.wakeRippleCoordinator(badRipple, *extraPost)
	time.Sleep(120 * time.Millisecond)
	afterFail, _ := h.GetRipple(r.ID)
	if afterFail.CoordinatorReadSeq != beforeFail.CoordinatorReadSeq {
		t.Fatalf("CoordinatorReadSeq advanced on failed coalesced SendAsync: before=%d after=%d", beforeFail.CoordinatorReadSeq, afterFail.CoordinatorReadSeq)
	}
}

func TestRippleCoordinatorWakeCancelledCleanlyOnHubClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var coordCalls atomic.Int32
	th := &taskTestHarness{
		kind: "rclosewake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordCalls.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_close", Text: "ok"}, nil
		},
	}

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()},
		},
	}
	h := New(cfg, store, msgStore, reg)
	h.setRippleCoordWakeWindow(5 * time.Second)

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "ops",
		Title: "Shutdown Cancel",
		Goal:  "Verify pending wake timer stops promptly on Hub.Close",
	})
	if err != nil {
		h.Close()
		t.Fatal(err)
	}
	if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_shutdown",
		AuthorAlias: "w1",
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator pending wake before shutdown",
	}); err != nil {
		h.Close()
		t.Fatal(err)
	}

	if regState := h.rippleCoordWakeReg(false); regState == nil {
		h.Close()
		t.Fatal("expected pending coordinator wake registry entry before Close")
	}

	closeStart := time.Now()
	h.Close()
	if elapsed := time.Since(closeStart); elapsed > 2*time.Second {
		t.Fatalf("Hub.Close waited too long (%v); pending wake timer was not cancelled promptly", elapsed)
	}
	if got := coordCalls.Load(); got != 0 {
		t.Fatalf("expected 0 coordinator turns dispatched after Close cancelled pending wake, got %d", got)
	}
	if regAfter := h.rippleCoordWakeReg(false); regAfter != nil {
		t.Fatalf("expected coordinator wake registry entry removed on Hub.Close")
	}
}

func TestRippleCoordinatorSummaryChangedFilesAndOverlapAlert(t *testing.T) {
	t.Parallel()
	repo := initWorktreeTestRepo(t, map[string][]byte{
		"shared.go": []byte("package app\n"),
		"auth.go":   []byte("package app\n"),
	})

	var (
		mu           sync.Mutex
		coordPrompts []string
	)
	th := &taskTestHarness{
		kind: "overlapfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] {
			case "auth":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "shared.go"), []byte("package app\n// auth\n"), 0o644)
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "auth.go"), []byte("package app\n// rbac\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_auth", Text: "Refactored RBAC and shared helper."}, nil
			case "billing":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "shared.go"), []byte("package app\n// billing\n"), 0o644)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_bill", Text: "Updated billing helper."}, nil
			case "review-auth":
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_rev", Text: "Review passed: no privilege escalation found."}, nil
			case "":
				mu.Lock()
				coordPrompts = append(coordPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_coord", Text: "ack"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "ok"}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Bots[0].Workspace = repo
	})
	ctx := context.Background()

	r, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID:   "ops",
		Title:   "Auth & Billing",
		Goal:    "Refactor auth and billing concurrently",
		Workdir: repo,
	})
	if err != nil {
		t.Fatal(err)
	}

	mAuth, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "auth", Role: state.TaskRoleWorker, Brief: "Refactor auth"})
	if err != nil {
		t.Fatal(err)
	}
	mBill, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "billing", Role: state.TaskRoleWorker, Brief: "Update billing"})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{mAuth[0].ID, mBill[0].ID} {
		waitCondition(t, 5*time.Second, "worker completed: "+id, func() bool {
			tk, gErr := h.GetTask(id)
			return gErr == nil && tk.Status == state.TaskStatusCompleted
		})
	}

	waitCondition(t, 5*time.Second, "coordinator woken with overlap summary", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, "Overlapping modified files across members") && strings.Contains(p, "shared.go") && strings.Contains(p, "auth.go") {
				return true
			}
		}
		return false
	})

	mRev, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "review-auth", Role: state.TaskRoleReviewer, Brief: "Review @auth diff"})
	if err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 5*time.Second, "on-demand reviewer completed", func() bool {
		tk, gErr := h.GetTask(mRev[0].ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted
	})
	waitCondition(t, 5*time.Second, "coordinator received reviewer summary", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, "Review passed: no privilege escalation found.") {
				return true
			}
		}
		return false
	})
}
