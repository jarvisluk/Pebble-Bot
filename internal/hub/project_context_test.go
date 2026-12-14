package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type capturePromptHarness struct {
	kind    string
	mu      sync.Mutex
	prompts []string
}

func (c *capturePromptHarness) Kind() string                             { return c.kind }
func (c *capturePromptHarness) Label() string                            { return c.kind }
func (c *capturePromptHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *capturePromptHarness) Close()                                   {}
func (c *capturePromptHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.prompts = append(c.prompts, opts.Prompt)
	c.mu.Unlock()
	sid := opts.SessionID
	if sid == "" {
		sid = "rt-sess-1"
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: sid,
		Text:      "ack",
	}, nil
}

func TestProjectTargetValidationAndSlashProjectCommand(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"pebble", "pebble"},
		{"pebble@macbook", "pebble@macbook"},
		{"pebble@LOCAL", "pebble@local"},
	} {
		got, err := config.NormalizeProjectTarget(tc.in)
		if err != nil {
			t.Fatalf("NormalizeProjectTarget(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeProjectTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"pebble@", "@macbook", "a@b@c", "bad id"} {
		if _, err := config.NormalizeProjectTarget(bad); err == nil {
			t.Fatalf("expected NormalizeProjectTarget(%q) to fail", bad)
		}
	}

	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})
	repo := filepath.Join(tmp, "repo")
	initHubTestRepo(t, repo, "AGENTS.md", "# Repo\nRule alpha\n")

	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID:   "demo",
		Name: "Demo",
		InitialMount: &ProjectInitialMount{
			NodeID: "local",
			Path:   repo,
		},
	}); err != nil {
		t.Fatalf("AddProject: %v", err)
	}

	// /project lists available projects
	res, err := h.HandleInput(context.Background(), "ops", "/project", SendOptions{})
	if err != nil {
		t.Fatalf("/project error: %v", err)
	}
	if !strings.Contains(res.Text, "Focused project: (none)") || !strings.Contains(res.Text, "- demo:") {
		t.Fatalf("unexpected /project output: %s", res.Text)
	}

	// /project demo binds projectTarget
	res, err = h.HandleInput(context.Background(), "ops", "/project demo", SendOptions{})
	if err != nil {
		t.Fatalf("/project demo error: %v", err)
	}
	if !strings.Contains(res.Text, "demo") {
		t.Fatalf("unexpected bind output: %s", res.Text)
	}
	bot, ok := h.GetBot("ops")
	if !ok || bot.ProjectTarget != "demo" {
		t.Fatalf("expected bot.ProjectTarget=demo, got %q", bot.ProjectTarget)
	}

	// /status reflects focused project
	stRes, err := h.HandleInput(context.Background(), "ops", "/status", SendOptions{})
	if err != nil {
		t.Fatalf("/status error: %v", err)
	}
	if !strings.Contains(stRes.Text, "Project: demo") {
		t.Fatalf("expected Project: demo in /status output:\n%s", stRes.Text)
	}

	// /project off clears binding
	res, err = h.HandleInput(context.Background(), "ops", "/project off", SendOptions{})
	if err != nil {
		t.Fatalf("/project off error: %v", err)
	}
	bot, _ = h.GetBot("ops")
	if bot.ProjectTarget != "" {
		t.Fatalf("expected cleared ProjectTarget, got %q", bot.ProjectTarget)
	}

	// Unknown project returns error
	if _, err := h.HandleInput(context.Background(), "ops", "/project nope", SendOptions{}); err == nil {
		t.Fatal("expected error for unknown project")
	}
}

func TestMainBotProjectContextAutoInjectionPromptCacheSafe(t *testing.T) {
	tmp := t.TempDir()
	capH := &capturePromptHarness{kind: "fake"}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})

	repo := filepath.Join(tmp, "app")
	initHubTestRepo(t, repo, "AGENTS.md", "# App Rules\nRule version 1\n")

	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID:   "app",
		Name: "App",
		InitialMount: &ProjectInitialMount{
			NodeID: "local",
			Path:   repo,
		},
	}); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	target := "app"
	if _, err := h.UpdateBot("ops", BotUpdate{ProjectTarget: &target}); err != nil {
		t.Fatalf("UpdateBot: %v", err)
	}

	// Turn 1: fresh session -> injects Project Context
	if _, err := h.Send(context.Background(), "ops", "hello turn 1", SendOptions{}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	// Turn 2: unchanged project digest -> must NOT re-inject Project Context
	if _, err := h.Send(context.Background(), "ops", "hello turn 2", SendOptions{}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	// Modify AGENTS.md -> digest changes -> Turn 3 must re-inject updated Project Context
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# App Rules\nRule version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "ops", "hello turn 3", SendOptions{}); err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	// Clear project focus -> Turn 4 notifies cleared, Turn 5 is plain
	empty := ""
	if _, err := h.UpdateBot("ops", BotUpdate{ProjectTarget: &empty}); err != nil {
		t.Fatalf("UpdateBot clear: %v", err)
	}
	if _, err := h.Send(context.Background(), "ops", "hello turn 4", SendOptions{}); err != nil {
		t.Fatalf("turn 4: %v", err)
	}
	if _, err := h.Send(context.Background(), "ops", "hello turn 5", SendOptions{}); err != nil {
		t.Fatalf("turn 5: %v", err)
	}

	capH.mu.Lock()
	prompts := append([]string(nil), capH.prompts...)
	capH.mu.Unlock()
	if len(prompts) != 5 {
		t.Fatalf("expected 5 turns, got %d", len(prompts))
	}
	if !strings.Contains(prompts[0], "[Project Context]") || !strings.Contains(prompts[0], "Rule version 1") {
		t.Fatalf("turn 1 missing project context:\n%s", prompts[0])
	}
	if strings.Contains(prompts[1], "[Project Context]") {
		t.Fatalf("turn 2 should NOT re-inject unchanged project context:\n%s", prompts[1])
	}
	if !strings.Contains(prompts[2], "[Project Context]") || !strings.Contains(prompts[2], "Rule version 2") {
		t.Fatalf("turn 3 should re-inject updated project context:\n%s", prompts[2])
	}
	if !strings.Contains(prompts[3], "[Focused Project cleared") {
		t.Fatalf("turn 4 should note project cleared:\n%s", prompts[3])
	}
	if strings.Contains(prompts[4], "[Project Context]") || strings.Contains(prompts[4], "[Focused Project") {
		t.Fatalf("turn 5 should be plain prompt:\n%s", prompts[4])
	}
}

func TestGetProjectContextOfflineMirrorFallback(t *testing.T) {
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})

	repo := filepath.Join(tmp, "remote-only-src")
	initHubTestRepo(t, repo, "AGENTS.md", "# Remote Repo\nMirror fallback rule.\n")

	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID:   "remote-app",
		Name: "Remote App",
	}); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	mirrorPath, err := h.Mirrors().EnsureMirror(context.Background(), "remote-app")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	if _, err := project.PushNodeRefs(context.Background(), project.PushOptions{
		Dir:        repo,
		NodeID:     "macbook",
		RemoteName: project.DefaultRemoteName,
		RemoteURL:  mirrorPath,
	}); err != nil {
		t.Fatalf("PushNodeRefs: %v", err)
	}

	// Node "macbook" is offline and project is not mounted locally -> must fall back to mirror!
	pctx, err := h.GetProjectContext(context.Background(), ProjectContextRequest{
		ProjectID: "remote-app",
		NodeID:    "macbook",
	})
	if err != nil {
		t.Fatalf("GetProjectContext offline fallback failed: %v", err)
	}
	if pctx.Source != project.ContextSourceMirror {
		t.Fatalf("expected source=mirror, got %q", pctx.Source)
	}
	if len(pctx.Instructions) == 0 || !strings.Contains(pctx.Instructions[0].Content, "Mirror fallback rule.") {
		t.Fatalf("missing mirror instructions: %+v", pctx.Instructions)
	}
}

func TestSpawnTaskAndRemoteRippleInheritProjectTarget(t *testing.T) {
	tmp := t.TempDir()
	remoteRepo := filepath.Join(tmp, "mac-repo")
	initHubTestRepo(t, remoteRepo, "AGENTS.md", "# Mac Project\nRun go test ./...\n")

	remoteCap := &capturePromptHarness{kind: "fake"}
	remoteReg := harness.NewRegistry()
	remoteReg.Register(remoteCap)

	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-acer", Name: "Acer"}
	})
	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID:   "pebble",
		Name: "Pebble",
	}); err != nil {
		t.Fatalf("AddProject: %v", err)
	}

	// Connect an in-memory remote node "macbook" mounting project "pebble".
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		h.Nodes().ServeWS(r.Context(), c)
	}))
	defer wsSrv.Close()

	agent := node.NewAgent(node.AgentOptions{
		NodeID:          "macbook",
		Name:            "MacBook",
		BaseURL:         wsSrv.URL,
		Permissions:     []string{node.PermFiles, node.PermAgent},
		Enabled:         true,
		HarnessRegistry: remoteReg,
		Workspaces: []node.NodeWorkspace{
			{ID: "ws-pebble", Name: "pebble", Path: remoteRepo, ProjectID: "pebble", IsGit: true},
		},
	})
	defer agent.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("macbook"); ok && info.Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if info, ok := h.Nodes().Get("macbook"); !ok || !info.Connected {
		t.Fatal("macbook node failed to connect")
	}

	// Bind coder bot on Acer to pebble@macbook.
	target := "pebble@macbook"
	if _, err := h.UpdateBot("ops", BotUpdate{ProjectTarget: &target}); err != nil {
		t.Fatalf("UpdateBot: %v", err)
	}

	// Live remote context via RPC!
	pctx, err := h.GetProjectContext(context.Background(), ProjectContextRequest{
		ProjectID: "pebble",
		NodeID:    "macbook",
	})
	if err != nil {
		t.Fatalf("GetProjectContext remote RPC: %v", err)
	}
	if pctx.Source != project.ContextSourceNode || pctx.NodeID != "macbook" {
		t.Fatalf("expected source=node nodeId=macbook, got %+v", pctx)
	}

	// 1. SpawnTask without explicit --project/--device inherits pebble@macbook!
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "check tests",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask with inherited projectTarget failed: %v", err)
	}
	if task.DeviceID != "macbook" || task.WorkspaceID != "ws-pebble" {
		t.Fatalf("expected inherited deviceId=macbook workspaceId=ws-pebble, got device=%q ws=%q", task.DeviceID, task.WorkspaceID)
	}
	if _, err := h.WaitTask(context.Background(), task.ID); err != nil {
		t.Fatalf("WaitTask failed: %v", err)
	}

	// 2. CreateRipple without explicit device/workdir inherits pebble@macbook and auto-creates a remote target branch.
	openStage := false
	r, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID:     "ops",
		Goal:      "remote feature",
		OpenStage: &openStage,
	})
	if err != nil {
		t.Fatalf("CreateRipple remote inherited failed: %v", err)
	}
	if r.DeviceID != "macbook" || r.ProjectID != "pebble" || r.WorkspaceID != "ws-pebble" || r.Workdir != remoteRepo {
		t.Fatalf("unexpected remote ripple metadata: %+v", r)
	}
	if !strings.HasPrefix(r.TargetBranch, "pebble/remote-feature-") || r.TargetWorktreePath == "" {
		t.Fatalf("expected auto-created remote targetBranch and targetWorktreePath, got %+v", r)
	}

	// Explicit TargetBranch on remote ripple succeeds natively.
	rExplicit, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID:        "ops",
		Goal:         "explicit remote branch",
		TargetBranch: "feat/remote",
		OpenStage:    &openStage,
	})
	if err != nil {
		t.Fatalf("expected explicit targetBranch on remote ripple to succeed, got %v", err)
	}
	if rExplicit.TargetBranch != "feat/remote" || rExplicit.TargetWorktreePath == "" {
		t.Fatalf("unexpected explicit remote targetBranch metadata: %+v", rExplicit)
	}
	_, _ = h.UpdateRipple(context.Background(), rExplicit.ID, RippleUpdateRequest{
		Status:           strPtr(state.RippleStatusCancelled),
		CleanupWorktrees: true,
	})

	// AddRippleMembers inherits ripple's remote device/project/workspace and isolates worker in a remote worktree!
	members, err := h.AddRippleMembers(context.Background(), r.ID, RippleAddMembersRequest{
		Alias: "dev",
		Brief: "implement feature",
	})
	if err != nil {
		t.Fatalf("AddRippleMembers remote failed: %v", err)
	}
	if len(members) != 1 || members[0].DeviceID != "macbook" || members[0].WorkspaceID != "ws-pebble" || members[0].Isolation != state.TaskIsolationWorktree || members[0].WorktreePath == "" {
		t.Fatalf("expected remote ripple member inheriting macbook/ws-pebble with worktree isolation, got %+v", members)
	}
	_, _ = h.UpdateRipple(context.Background(), r.ID, RippleUpdateRequest{
		Status:                strPtr(state.RippleStatusCancelled),
		ForceCleanupWorktrees: true,
	})
}

func TestLocalExternalWorkdirTaskInjectsBotAndProjectContext(t *testing.T) {
	tmp := t.TempDir()
	extRepo := filepath.Join(tmp, "ext-project")
	initHubTestRepo(t, extRepo, "AGENTS.md", "# External Project Rules\nProject rule alpha.\n")
	if err := os.WriteFile(filepath.Join(extRepo, "CLAUDE.md"), []byte("# Claude Native Rules\nClaude rule beta.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(extRepo, ".agents", "skills", "deploy-check")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: deploy-check\ndescription: Verify release checks.\n---\n# Deploy Check\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Commit CLAUDE.md and skill so clean-HEAD auto-worktree checks them out.
	gitEnv := []string{
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	}
	if _, err := runGit(context.Background(), extRepo, gitEnv, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), extRepo, gitEnv, "commit", "-m", "add claude and skill"); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		captured harness.RunOptions
	)
	fakeClaude := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			captured = opts
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-ext", Text: "done"}, nil
		},
	}

	h, _ := newTaskTestHub(t, fakeClaude, func(cfg *config.HubConfig) {
		cfg.Bots[0].Harness = "claude"
	})
	if err := os.MkdirAll(h.cfg.Bots[0].Workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.cfg.Bots[0].Workspace, "AGENTS.md"), []byte("# Ops Bot Role\nAlways verify diffs carefully.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.cfg.SharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.cfg.SharedDir, "USER.md"), []byte("Prefer concise Chinese replies.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	beforeEntries, err := os.ReadDir(extRepo)
	if err != nil {
		t.Fatal(err)
	}

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "inspect external repo",
		Workdir:  extRepo,
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask external workdir: %v", err)
	}
	if task.Isolation != state.TaskIsolationWorktree || !strings.HasPrefix(task.WorktreeBranch, "pebble/inspect-external-repo-") {
		t.Fatalf("expected auto-worktree with readable branch, got iso=%q branch=%q", task.Isolation, task.WorktreeBranch)
	}
	done, err := h.WaitTask(context.Background(), task.ID)
	if err != nil || done.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask failed: status=%v err=%v", done.Status, err)
	}

	mu.Lock()
	opts := captured
	mu.Unlock()
	if evalCleanPath(opts.Bot.Workspace) == evalCleanPath(extRepo) {
		t.Fatalf("expected worker to execute inside isolated worktree, not project root %q", extRepo)
	}

	if opts.PlatformInstructionsPath != "" {
		t.Fatalf("expected empty PlatformInstructionsPath for sub-bot worker, got %q", opts.PlatformInstructionsPath)
	}
	if !opts.SkipWorkspaceWrites {
		t.Fatal("expected SkipWorkspaceWrites=true for external workdir task")
	}
	app := opts.SystemPromptAppend
	idxPlat := strings.Index(app, "# Pebble Sub-bot Worker Guide")
	idxUser := strings.Index(app, "User Preferences (_shared/USER.md):")
	idxProj := strings.Index(app, "[Supplemental Project Context]")
	if idxPlat < 0 || idxUser < 0 || idxProj < 0 {
		t.Fatalf("SystemPromptAppend missing expected sections:\n%s", app)
	}
	if !(idxPlat < idxUser && idxUser < idxProj) {
		t.Fatalf("unexpected section order (plat=%d user=%d proj=%d):\n%s", idxPlat, idxUser, idxProj, app)
	}
	// Per P1 persona isolation (docs/rules/orchestration-and-context.md), sub-bot workers
	// must NOT inherit parent bot AGENTS.md, while still receiving shared USER.md and supplemental project rules.
	if strings.Contains(app, "Bot Role (AGENTS.md):") || strings.Contains(app, "Always verify diffs carefully.") {
		t.Fatalf("sub-bot worker SystemPromptAppend must not leak parent bot AGENTS.md:\n%s", app)
	}
	if !strings.Contains(app, "Prefer concise Chinese replies.") {
		t.Fatalf("missing _shared/USER.md body in SystemPromptAppend:\n%s", app)
	}
	if !strings.Contains(app, "Project rule alpha.") || !strings.Contains(app, "deploy-check") {
		t.Fatalf("missing project supplemental AGENTS.md/skill in SystemPromptAppend:\n%s", app)
	}
	if strings.Contains(app, "Claude rule beta.") {
		t.Fatalf("claude supplemental context should not duplicate natively-loaded CLAUDE.md:\n%s", app)
	}

	// Ensure external project directory was not polluted with Pebble files.
	afterEntries, err := os.ReadDir(extRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("external project directory was modified: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
}

func TestSessionAndPersistentProjectFocusLifecycle(t *testing.T) {
	tmp := t.TempDir()
	capH := &capturePromptHarness{kind: "fake"}
	h, store := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})

	repoA := filepath.Join(tmp, "proj-a")
	repoB := filepath.Join(tmp, "proj-b")
	initHubTestRepo(t, repoA, "AGENTS.md", "# Project A Rules\nAlpha rule 1\n")
	initHubTestRepo(t, repoB, "AGENTS.md", "# Project B Rules\nBeta rule 1\n")

	for _, item := range []struct {
		id, name, dir string
	}{
		{"proj-a", "Proj A", repoA},
		{"proj-b", "Proj B", repoB},
	} {
		if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
			ID:           item.id,
			Name:         item.name,
			InitialMount: &ProjectInitialMount{NodeID: "local", Path: item.dir},
		}); err != nil {
			t.Fatalf("AddProject %s: %v", item.id, err)
		}
	}

	focus, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{
		Target: "proj-a",
		Scope:  ProjectFocusScopeSession,
	})
	if err != nil {
		t.Fatalf("SetBotProjectFocus session: %v", err)
	}
	if focus.EffectiveTarget != "proj-a" || focus.ActiveScope != ProjectFocusScopeSession || focus.PersistentTarget != "" {
		t.Fatalf("unexpected session focus: %+v", focus)
	}
	if !strings.Contains(focus.ContextMarkdown, "Alpha rule 1") {
		t.Fatalf("expected ContextMarkdown with Alpha rule 1, got %q", focus.ContextMarkdown)
	}
	if got := h.EffectiveBotProjectTarget("ops"); got != "proj-a" {
		t.Fatalf("EffectiveBotProjectTarget = %q, want proj-a", got)
	}

	if _, err := h.Send(context.Background(), "ops", "turn 1 on proj-a", SendOptions{}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}

	rpl, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID: "ops",
		Title: "Session Inherited Ripple",
		Goal:  "Verify session focus inheritance",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	if rpl.ProjectID != "proj-a" {
		t.Fatalf("expected ripple to inherit session project proj-a, got %q", rpl.ProjectID)
	}

	sessBefore, _ := store.Get("ops")
	if _, _, err := store.ArchiveSessionByID(sessBefore.ID, "manual_rotate", "", ""); err != nil {
		t.Fatalf("ArchiveSessionByID: %v", err)
	}
	if _, err := store.EnsureActiveSession("ops", "fake", ""); err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}

	afterRotate, err := h.GetBotProjectFocus("ops")
	if err != nil {
		t.Fatalf("GetBotProjectFocus after rotate: %v", err)
	}
	if afterRotate.EffectiveTarget != "" || afterRotate.SessionTarget != "" {
		t.Fatalf("expected session focus to expire after session rotation, got %+v", afterRotate)
	}

	pers, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{
		Target: "proj-a",
		Scope:  ProjectFocusScopePersistent,
	})
	if err != nil {
		t.Fatalf("SetBotProjectFocus persistent: %v", err)
	}
	if pers.EffectiveTarget != "proj-a" || pers.ActiveScope != ProjectFocusScopePersistent || pers.PersistentTarget != "proj-a" {
		t.Fatalf("unexpected persistent focus: %+v", pers)
	}

	over, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{
		Target: "proj-b",
		Scope:  ProjectFocusScopeSession,
	})
	if err != nil {
		t.Fatalf("SetBotProjectFocus session override: %v", err)
	}
	if over.EffectiveTarget != "proj-b" || over.ActiveScope != ProjectFocusScopeSession || over.PersistentTarget != "proj-a" {
		t.Fatalf("expected session override of persistent target, got %+v", over)
	}

	restored, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{
		Scope: ProjectFocusScopeSession,
	})
	if err != nil {
		t.Fatalf("clear session override: %v", err)
	}
	if restored.EffectiveTarget != "proj-a" || restored.ActiveScope != ProjectFocusScopePersistent {
		t.Fatalf("expected clearing session focus to restore persistent proj-a, got %+v", restored)
	}

	if _, err := h.UpdateBot("ops", BotUpdate{AllowedProjects: []string{"proj-a"}}); err != nil {
		t.Fatalf("UpdateBot AllowedProjects: %v", err)
	}
	if _, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{
		Target: "proj-b",
		Scope:  ProjectFocusScopeSession,
	}); !errors.Is(err, ErrProjectForbidden) {
		t.Fatalf("expected ErrProjectForbidden for disallowed project, got %v", err)
	}
}
