package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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
	sid = cmp.Or(sid, "rt-sess-1")
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "ack"}, nil
}
func TestProjectTargetValidationAndSlashProjectCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in, want string
	}{{"", ""}, {"pebble", "pebble"}, {"pebble@macbook", "pebble@macbook"}, {"pebble@LOCAL", "pebble@local"}} {
		got, err := config.NormalizeProjectTarget(tc.in)
		tbLazyF(t, err != nil, "NormalizeProjectTarget(%q) unexpected error: %v", func() []any { return []any{tc.in, err} })
		tbFailIf(t, got != tc.want, "NormalizeProjectTarget(%q) = %q, want %q", tc.in, got, tc.want)
	}
	for _, bad := range []string{"pebble@", "@macbook", "a@b@c", "bad id"} {
		if _, err := config.NormalizeProjectTarget(bad); err == nil {
			t.Fatalf("expected NormalizeProjectTarget(%q) to fail", bad)
		}
	}
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"} })
	repo := filepath.Join(tmp, "repo")
	initHubTestRepo(t, repo, "AGENTS.md", "# Repo\nRule alpha\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "demo", Name: "Demo", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repo}})), "AddProject: %v")
	res, err := h.HandleInput(context.Background(), "ops", "/project", SendOptions{})
	tbFailIf(t, err != nil, "/project error: %v", err)
	tbLazyF(t, !strings.Contains(res.Text, "Focused project: (none)") || !strings.Contains(res.Text, "- demo:"), "unexpected /project output: %s", func() []any { return []any{res.Text} })
	res, err = h.HandleInput(context.Background(), "ops", "/project demo", SendOptions{})
	tbFailIf(t, err != nil, "/project demo error: %v", err)
	tbLazyF(t, !strings.Contains(res.Text, "demo"), "unexpected bind output: %s", func() []any { return []any{res.Text} })
	bot, ok := h.GetBot("ops")
	tbLazyF(t, !ok || bot.ProjectTarget != "demo", "expected bot.ProjectTarget=demo, got %q", func() []any { return []any{bot.ProjectTarget} })
	stRes, err := h.HandleInput(context.Background(), "ops", "/status", SendOptions{})
	tbFailIf(t, err != nil, "/status error: %v", err)
	tbLazyF(t, !strings.Contains(stRes.Text, "Project: demo"), "expected Project: demo in /status output:\n%s", func() []any { return []any{stRes.Text} })
	res, err = h.HandleInput(context.Background(), "ops", "/project off", SendOptions{})
	tbFailIf(t, err != nil, "/project off error: %v", err)
	bot, _ = h.GetBot("ops")
	tbFailIf(t, bot.ProjectTarget != "", "expected cleared ProjectTarget, got %q", bot.ProjectTarget)
	tbFailNowIf(t, tbDrop1(h.HandleInput(context.Background(), "ops", "/project nope", SendOptions{})) == nil, "expected error for unknown project")
}
func TestMainBotProjectContextAutoInjectionPromptCacheSafe(t *testing.T) {
	t.Parallel()
	tmp, capH := t.TempDir(), &capturePromptHarness{kind: "fake"}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"} })
	repo := filepath.Join(tmp, "app")
	initHubTestRepo(t, repo, "AGENTS.md", "# App Rules\nRule version 1\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "app", Name: "App", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repo}})), "AddProject: %v")
	target := "app"
	tbMustf(t, tbDrop1(h.UpdateBot("ops", BotUpdate{ProjectTarget: &target})), "UpdateBot: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "hello turn 1", SendOptions{})), "turn 1: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "hello turn 2", SendOptions{})), "turn 2: %v")
	tbMust(t, os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# App Rules\nRule version 2\n"), 0o644))
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "hello turn 3", SendOptions{})), "turn 3: %v")
	empty := ""
	tbMustf(t, tbDrop1(h.UpdateBot("ops", BotUpdate{ProjectTarget: &empty})), "UpdateBot clear: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "hello turn 4", SendOptions{})), "turn 4: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "hello turn 5", SendOptions{})), "turn 5: %v")
	capH.mu.Lock()
	prompts := append([]string(nil), capH.prompts...)
	capH.mu.Unlock()
	tbFailIf(t, len(prompts) != 5, "expected 5 turns, got %d", len(prompts))
	tbLazyF(t, !strings.Contains(prompts[0], "[Project Context]") || !strings.Contains(prompts[0], "Rule version 1"), "turn 1 missing project context:\n%s", func() []any { return []any{prompts[0]} })
	tbLazyF(t, strings.Contains(prompts[1], "[Project Context]"), "turn 2 should NOT re-inject unchanged project context:\n%s", func() []any { return []any{prompts[1]} })
	tbLazyF(t, !strings.Contains(prompts[2], "[Project Context]") || !strings.Contains(prompts[2], "Rule version 2"), "turn 3 should re-inject updated project context:\n%s", func() []any { return []any{prompts[2]} })
	tbLazyF(t, !strings.Contains(prompts[3], "[Focused Project cleared"), "turn 4 should note project cleared:\n%s", func() []any { return []any{prompts[3]} })
	tbLazyF(t, strings.Contains(prompts[4], "[Project Context]") || strings.Contains(prompts[4], "[Focused Project"), "turn 5 should be plain prompt:\n%s", func() []any { return []any{prompts[4]} })
}
func TestGetProjectContextOfflineMirrorFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"} })
	repo := filepath.Join(tmp, "remote-only-src")
	initHubTestRepo(t, repo, "AGENTS.md", "# Remote Repo\nMirror fallback rule.\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "remote-app", Name: "Remote App"})), "AddProject: %v")
	mirrorPath := tbVal(h.Mirrors().EnsureMirror(context.Background(), "remote-app"))(t, "EnsureMirror: %v")
	tbMustf(t, tbDrop1(project.PushNodeRefs(context.Background(), project.PushOptions{Dir: repo, NodeID: "macbook", RemoteName: project.DefaultRemoteName, RemoteURL: mirrorPath})), "PushNodeRefs: %v")
	pctx := tbVal(h.GetProjectContext(context.Background(), ProjectContextRequest{ProjectID: "remote-app", NodeID: "macbook"}))(t, "GetProjectContext offline fallback failed: %v")
	tbFailIf(t, pctx.Source != project.ContextSourceMirror, "expected source=mirror, got %q", pctx.Source)
	tbLazyF(t, len(pctx.Instructions) == 0 || !strings.Contains(pctx.Instructions[0].Content, "Mirror fallback rule."), "missing mirror instructions: %+v", func() []any { return []any{pctx.Instructions} })
}
func TestSpawnTaskAndRemoteRippleInheritProjectTarget(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	remoteRepo := filepath.Join(tmp, "mac-repo")
	initHubTestRepo(t, remoteRepo, "AGENTS.md", "# Mac Project\nRun go test ./...\n")
	remoteCap, remoteReg := &capturePromptHarness{kind: "fake"}, harness.NewRegistry()
	remoteReg.Register(remoteCap)
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-acer", Name: "Acer"} })
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "pebble", Name: "Pebble"})), "AddProject: %v")
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		h.Nodes().ServeWS(r.Context(), c)
	}))
	defer wsSrv.Close()
	agent := node.NewAgent(node.AgentOptions{NodeID: "macbook", Name: "MacBook", BaseURL: wsSrv.URL, Permissions: []string{node.PermFiles, node.PermAgent}, Enabled: true, HarnessRegistry: remoteReg, Workspaces: []node.NodeWorkspace{{ID: "ws-pebble", Name: "pebble", Path: remoteRepo, ProjectID: "pebble", IsGit: true}}})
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
	target := "pebble@macbook"
	tbMustf(t, tbDrop1(h.UpdateBot("ops", BotUpdate{ProjectTarget: &target})), "UpdateBot: %v")
	pctx, err := h.GetProjectContext(context.Background(), ProjectContextRequest{ProjectID: "pebble", NodeID: "macbook"})
	tbFailIf(t, err != nil, "GetProjectContext remote RPC: %v", err)
	tbFailIf(t, pctx.Source != project.ContextSourceNode || pctx.NodeID != "macbook", "expected source=node nodeId=macbook, got %+v", pctx)
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "check tests", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask with inherited projectTarget failed: %v", err)
	tbFailIf(t, task.DeviceID != "macbook" || task.WorkspaceID != "ws-pebble", "expected inherited deviceId=macbook workspaceId=ws-pebble, got device=%q ws=%q", task.DeviceID, task.WorkspaceID)
	tbMustf(t, tbDrop1(h.WaitTask(context.Background(), task.ID)), "WaitTask failed: %v")
	openStage := false
	r, err := h.CreateRipple(context.Background(), RippleCreateRequest{BotID: "ops", Goal: "remote feature", OpenStage: &openStage})
	tbFailIf(t, err != nil, "CreateRipple remote inherited failed: %v", err)
	tbFailIf(t, r.DeviceID != "macbook" || r.ProjectID != "pebble" || r.WorkspaceID != "ws-pebble" || r.Workdir != remoteRepo, "unexpected remote ripple metadata: %+v", r)
	tbFailIf(t, !strings.HasPrefix(r.TargetBranch, "pebble/remote-feature-") || r.TargetWorktreePath == "", "expected auto-created remote targetBranch and targetWorktreePath, got %+v", r)
	rExplicit := tbVal(h.CreateRipple(context.Background(), RippleCreateRequest{BotID: "ops", Goal: "explicit remote branch", TargetBranch: "feat/remote", OpenStage: &openStage}))(t, "expected explicit targetBranch on remote ripple to succeed, got %v")
	tbFailIf(t, rExplicit.TargetBranch != "feat/remote" || rExplicit.TargetWorktreePath == "", "unexpected explicit remote targetBranch metadata: %+v", rExplicit)
	_, _ = h.UpdateRipple(context.Background(), rExplicit.ID, RippleUpdateRequest{Status: strPtr(state.RippleStatusCancelled), CleanupWorktrees: true})
	members := tbVal(h.AddRippleMembers(context.Background(), r.ID, RippleAddMembersRequest{Alias: "dev", Brief: "implement feature"}))(t, "AddRippleMembers remote failed: %v")
	tbFailIf(t, len(members) != 1 || members[0].DeviceID != "macbook" || members[0].WorkspaceID != "ws-pebble" || members[0].Isolation != state.TaskIsolationWorktree || members[0].WorktreePath == "", "expected remote ripple member inheriting macbook/ws-pebble with worktree isolation, got %+v", members)
	_, _ = h.UpdateRipple(context.Background(), r.ID, RippleUpdateRequest{Status: strPtr(state.RippleStatusCancelled), ForceCleanupWorktrees: true})
}
func TestLocalExternalWorkdirTaskInjectsBotAndProjectContext(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRepo := filepath.Join(tmp, "ext-project")
	initHubTestRepo(t, extRepo, "AGENTS.md", "# External Project Rules\nProject rule alpha.\n")
	tbMust(t, os.WriteFile(filepath.Join(extRepo, "CLAUDE.md"), []byte("# Claude Native Rules\nClaude rule beta.\n"), 0o644))
	skillDir := filepath.Join(extRepo, ".agents", "skills", "deploy-check")
	tbMust(t, os.MkdirAll(skillDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: deploy-check\ndescription: Verify release checks.\n---\n# Deploy Check\n"), 0o644))
	gitEnv := []string{"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com"}
	tbMust(t, tbDrop1(runGit(context.Background(), extRepo, gitEnv, "add", ".")))
	tbMust(t, tbDrop1(runGit(context.Background(), extRepo, gitEnv, "commit", "-m", "add claude and skill")))
	var mu sync.Mutex
	var captured harness.RunOptions
	fakeClaude := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			captured = opts
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-ext", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeClaude, func(cfg *config.HubConfig) { cfg.Bots[0].Harness = "claude" })
	tbMust(t, os.MkdirAll(h.cfg.Bots[0].Workspace, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.Bots[0].Workspace, "AGENTS.md"), []byte("# Ops Bot Role\nAlways verify diffs carefully.\n"), 0o644))
	tbMust(t, os.MkdirAll(h.cfg.SharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.SharedDir, "USER.md"), []byte("Prefer concise Chinese replies.\n"), 0o644))
	beforeEntries, err := os.ReadDir(extRepo)
	tbMust(t, err)
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "inspect external repo", Workdir: extRepo, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask external workdir: %v", err)
	tbFailIf(t, task.Isolation != state.TaskIsolationWorktree || !strings.HasPrefix(task.WorktreeBranch, "pebble/inspect-external-repo-"), "expected auto-worktree with readable branch, got iso=%q branch=%q", task.Isolation, task.WorktreeBranch)
	if done, err := h.WaitTask(context.Background(), task.ID); err != nil || done.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask failed: status=%v err=%v", done.Status, err)
	}
	mu.Lock()
	opts := captured
	mu.Unlock()
	tbFailIf(t, evalCleanPath(opts.Bot.Workspace) == evalCleanPath(extRepo), "expected worker to execute inside isolated worktree, not project root %q", extRepo)
	tbFailIf(t, opts.PlatformInstructionsPath != "", "expected empty PlatformInstructionsPath for sub-bot worker, got %q", opts.PlatformInstructionsPath)
	tbFailNowIf(t, !opts.SkipWorkspaceWrites, "expected SkipWorkspaceWrites=true for external workdir task")
	app := opts.SystemPromptAppend
	idxPlat, idxUser, idxProj := strings.Index(app, "# Pebble Sub-bot Worker Guide"), strings.Index(app, "User Preferences (_shared/USER.md):"), strings.Index(app, "[Supplemental Project Context]")
	tbFailIf(t, idxPlat < 0 || idxUser < 0 || idxProj < 0, "SystemPromptAppend missing expected sections:\n%s", app)
	tbFailIf(t, !(idxPlat < idxUser && idxUser < idxProj), "unexpected section order (plat=%d user=%d proj=%d):\n%s", idxPlat, idxUser, idxProj, app)
	tbFailIf(t, strings.Contains(app, "Bot Role (AGENTS.md):") || strings.Contains(app, "Always verify diffs carefully."), "sub-bot worker SystemPromptAppend must not leak parent bot AGENTS.md:\n%s", app)
	tbFailIf(t, !strings.Contains(app, "Prefer concise Chinese replies."), "missing _shared/USER.md body in SystemPromptAppend:\n%s", app)
	tbFailIf(t, !strings.Contains(app, "Project rule alpha.") || !strings.Contains(app, "deploy-check"), "missing project supplemental AGENTS.md/skill in SystemPromptAppend:\n%s", app)
	tbFailIf(t, strings.Contains(app, "Claude rule beta."), "claude supplemental context should not duplicate natively-loaded CLAUDE.md:\n%s", app)
	afterEntries := tbVal(os.ReadDir(extRepo))(t)
	tbFailIf(t, len(afterEntries) != len(beforeEntries), "external project directory was modified: before=%d after=%d", len(beforeEntries), len(afterEntries))
}
func TestSessionAndPersistentProjectFocusLifecycle(t *testing.T) {
	t.Parallel()
	tmp, capH := t.TempDir(), &capturePromptHarness{kind: "fake"}
	h, store := newTaskTestHub(t, capH, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"} })
	repoA, repoB := filepath.Join(tmp, "proj-a"), filepath.Join(tmp, "proj-b")
	initHubTestRepo(t, repoA, "AGENTS.md", "# Project A Rules\nAlpha rule 1\n")
	initHubTestRepo(t, repoB, "AGENTS.md", "# Project B Rules\nBeta rule 1\n")
	for _, item := range []struct {
		id, name, dir string
	}{{"proj-a", "Proj A", repoA}, {"proj-b", "Proj B", repoB}} {
		if _, err := h.AddProject(context.Background(), ProjectCreateRequest{ID: item.id, Name: item.name, InitialMount: &ProjectInitialMount{NodeID: "local", Path: item.dir}}); err != nil {
			t.Fatalf("AddProject %s: %v", item.id, err)
		}
	}
	focus, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{Target: "proj-a", Scope: ProjectFocusScopeSession})
	tbFailIf(t, err != nil, "SetBotProjectFocus session: %v", err)
	tbFailIf(t, focus.EffectiveTarget != "proj-a" || focus.ActiveScope != ProjectFocusScopeSession || focus.PersistentTarget != "", "unexpected session focus: %+v", focus)
	tbLazyF(t, !strings.Contains(focus.ContextMarkdown, "Alpha rule 1"), "expected ContextMarkdown with Alpha rule 1, got %q", func() []any { return []any{focus.ContextMarkdown} })
	tbGotEq(t, h.EffectiveBotProjectTarget("ops"), "proj-a", "EffectiveBotProjectTarget = %q, want proj-a")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "turn 1 on proj-a", SendOptions{})), "turn 1: %v")
	rpl, err := h.CreateRipple(context.Background(), RippleCreateRequest{BotID: "ops", Title: "Session Inherited Ripple", Goal: "Verify session focus inheritance"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	tbFailIf(t, rpl.ProjectID != "proj-a", "expected ripple to inherit session project proj-a, got %q", rpl.ProjectID)
	sessBefore, _ := store.Get("ops")
	tbMustf(t, tbDrop2(store.ArchiveSessionByID(sessBefore.ID, "manual_rotate", "", "")), "ArchiveSessionByID: %v")
	tbMustf(t, tbDrop1(store.EnsureActiveSession("ops", "fake", "")), "EnsureActiveSession: %v")
	afterRotate, err := h.GetBotProjectFocus("ops")
	tbFailIf(t, err != nil, "GetBotProjectFocus after rotate: %v", err)
	tbFailIf(t, afterRotate.EffectiveTarget != "" || afterRotate.SessionTarget != "", "expected session focus to expire after session rotation, got %+v", afterRotate)
	pers, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{Target: "proj-a", Scope: ProjectFocusScopePersistent})
	tbFailIf(t, err != nil, "SetBotProjectFocus persistent: %v", err)
	tbFailIf(t, pers.EffectiveTarget != "proj-a" || pers.ActiveScope != ProjectFocusScopePersistent || pers.PersistentTarget != "proj-a", "unexpected persistent focus: %+v", pers)
	over, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{Target: "proj-b", Scope: ProjectFocusScopeSession})
	tbFailIf(t, err != nil, "SetBotProjectFocus session override: %v", err)
	tbFailIf(t, over.EffectiveTarget != "proj-b" || over.ActiveScope != ProjectFocusScopeSession || over.PersistentTarget != "proj-a", "expected session override of persistent target, got %+v", over)
	restored, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{Scope: ProjectFocusScopeSession})
	tbFailIf(t, err != nil, "clear session override: %v", err)
	tbFailIf(t, restored.EffectiveTarget != "proj-a" || restored.ActiveScope != ProjectFocusScopePersistent, "expected clearing session focus to restore persistent proj-a, got %+v", restored)
	tbMustf(t, tbDrop1(h.UpdateBot("ops", BotUpdate{AllowedProjects: []string{"proj-a"}})), "UpdateBot AllowedProjects: %v")
	if _, err := h.SetBotProjectFocus(context.Background(), "ops", SetBotProjectFocusRequest{Target: "proj-b", Scope: ProjectFocusScopeSession}); !errors.Is(err, ErrProjectForbidden) {
		t.Fatalf("expected ErrProjectForbidden for disallowed project, got %v", err)
	}
}

func TestGetProjectContextIncludesMeshDivergenceNotice(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &capturePromptHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})
	repoA := filepath.Join(tmp, "repo-a")
	initHubTestRepo(t, repoA, "AGENTS.md", "# Rules\nBase rule.\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "ctx-div",
		Name:          "Context Divergence",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: repoA},
	})), "AddProject: %v")

	repoB := filepath.Join(tmp, "repo-b")
	runHubTestGit(t, tmp, "clone", repoA, repoB)

	// Diverge repoA and repoB on main and push both to mirror.
	tbMust(t, os.WriteFile(filepath.Join(repoA, "a.txt"), []byte("commit a\n"), 0o644))
	runHubTestGit(t, repoA, "add", "a.txt")
	runHubTestGit(t, repoA, "commit", "-m", "commit a")

	tbMust(t, os.WriteFile(filepath.Join(repoB, "b.txt"), []byte("commit b\n"), 0o644))
	runHubTestGit(t, repoB, "add", "b.txt")
	runHubTestGit(t, repoB, "commit", "-m", "commit b")

	mirrorPath := tbVal(h.Mirrors().EnsureMirror(context.Background(), "ctx-div"))(t, "EnsureMirror: %v")
	tbMustf(t, tbDrop1(project.PushNodeRefs(context.Background(), project.PushOptions{Dir: repoA, NodeID: "hub-main", RemoteName: project.DefaultRemoteName, RemoteURL: mirrorPath})), "push hub-main: %v")
	tbMustf(t, tbDrop1(project.PushNodeRefs(context.Background(), project.PushOptions{Dir: repoB, NodeID: "macbook", RemoteName: project.DefaultRemoteName, RemoteURL: mirrorPath})), "push macbook: %v")

	pctx := tbVal(h.GetProjectContext(context.Background(), ProjectContextRequest{ProjectID: "ctx-div"}))(t, "GetProjectContext: %v")
	foundNotice := false
	for _, instr := range pctx.Instructions {
		if instr.Path == ".pebble/mesh-divergence-notice.md" &&
			strings.Contains(instr.Content, "[Mesh Sync Divergence Notice]") &&
			strings.Contains(instr.Content, "hub-main") &&
			strings.Contains(instr.Content, "macbook") {
			foundNotice = true
			break
		}
	}
	tbFailIf(t, !foundNotice, "expected mesh divergence notice in ProjectContext.Instructions, got %+v", pctx.Instructions)
}
