package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func runHubTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=HubTest", "GIT_AUTHOR_EMAIL=hub@example.com", "GIT_COMMITTER_NAME=HubTest", "GIT_COMMITTER_EMAIL=hub@example.com", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	tbFailIf(t, err != nil, "git %v in %s failed: %v\n%s", args, dir, err, string(out))
	return strings.TrimSpace(string(out))
}
func initHubTestRepo(t *testing.T, dir, filename, content string) string {
	t.Helper()
	tbMust(t, os.MkdirAll(dir, 0o755))
	runHubTestGit(t, dir, "init", "-b", "main")
	tbMust(t, os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o644))
	runHubTestGit(t, dir, "add", ".")
	runHubTestGit(t, dir, "commit", "-m", "initial commit")
	return runHubTestGit(t, dir, "rev-parse", "HEAD")
}
func TestHubProjectCRUDAttachUpstreamMirrorAndOfflineInspection(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"} })
	upstreamBare := filepath.Join(tmp, "github-upstream.git")
	tbMust(t, os.MkdirAll(upstreamBare, 0o755))
	runHubTestGit(t, upstreamBare, "init", "--bare", "-b", "main")
	localRepo := filepath.Join(tmp, "local-repo")
	rootSHA := initHubTestRepo(t, localRepo, "app.go", "package app\n")
	runHubTestGit(t, localRepo, "remote", "add", "origin", upstreamBare)
	runHubTestGit(t, localRepo, "push", "-u", "origin", "main")
	view, err := h.AddProject(context.Background(), ProjectCreateRequest{ID: "pebble-demo", Name: "Pebble Demo", InitialMount: &ProjectInitialMount{NodeID: "local", Path: localRepo}})
	tbFailIf(t, err != nil, "AddProject failed: %v", err)
	tbFailIf(t, view.Config.RootCommit != rootSHA, "expected rootCommit=%s, got %q", rootSHA, view.Config.RootCommit)
	tbFailIf(t, view.Config.Upstream == nil || view.Config.Upstream.URL != upstreamBare, "expected captured upstream.url=%q, got %+v", upstreamBare, view.Config.Upstream)
	if origin := runHubTestGit(t, localRepo, "remote", "get-url", "origin"); origin != upstreamBare {
		t.Fatalf("origin remote was mutated: %q", origin)
	}
	unrelatedRepo := filepath.Join(tmp, "unrelated")
	initHubTestRepo(t, unrelatedRepo, "other.txt", "different history\n")
	if _, err := h.AttachProject(context.Background(), "pebble-demo", ProjectAttachRequest{NodeID: "local", Path: unrelatedRepo}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch, got %v", err)
	}
	upWork := filepath.Join(tmp, "up-work")
	runHubTestGit(t, tmp, "clone", upstreamBare, upWork)
	tbMust(t, os.WriteFile(filepath.Join(upWork, "upstream.txt"), []byte("from github\n"), 0o644))
	runHubTestGit(t, upWork, "add", "upstream.txt")
	runHubTestGit(t, upWork, "commit", "-m", "upstream commit")
	upHead := runHubTestGit(t, upWork, "rev-parse", "HEAD")
	runHubTestGit(t, upWork, "push", "origin", "main")
	fetchUp := true
	syncResp, err := h.SyncProject(context.Background(), "pebble-demo", ProjectSyncRequest{FetchUpstream: &fetchUp, Direction: "both"})
	tbFailIf(t, err != nil, "SyncProject failed: %v", err)
	tbFailIf(t, syncResp.Upstream == nil || !syncResp.Upstream.Changed, "expected upstream mirror fetch changed=true, got %+v", syncResp.Upstream)
	st, err := h.GetProjectStatus(context.Background(), "pebble-demo")
	tbFailIf(t, err != nil, "GetProjectStatus failed: %v", err)
	tbFailIf(t, st.Upstream == nil || len(st.Upstream.Branches) == 0 || st.Upstream.Branches[0].SHA != upHead, "expected upstream branch at %s, got %+v", upHead, st.Upstream)
	commits, resolvedRef, err := h.GetProjectLog(context.Background(), "pebble-demo", "refs/upstream/heads/main", 10)
	tbFailIf(t, err != nil || resolvedRef != "refs/upstream/heads/main" || len(commits) < 2, "GetProjectLog unexpected: ref=%q commits=%d err=%v", resolvedRef, len(commits), err)
	diffRes, err := h.GetProjectDiff(context.Background(), "pebble-demo", "refs/nodes/hub-main/heads/main", "refs/upstream/heads/main", 0)
	tbFailIf(t, err != nil || len(diffRes.Files) != 1 || diffRes.Files[0].Path != "upstream.txt", "GetProjectDiff unexpected: res=%+v err=%v", diffRes, err)
	desc := "Updated project"
	upd, err := h.UpdateProject(context.Background(), "pebble-demo", ProjectUpdateRequest{Description: &desc})
	tbFailIf(t, err != nil || upd.Config.Description != desc, "UpdateProject failed: upd=%+v err=%v", upd, err)
	tbMustf(t, h.RemoveProject(context.Background(), "pebble-demo", true), "RemoveProject failed: %v")
	tbFailNowIf(t, h.Mirrors().MirrorExists("pebble-demo"), "expected bare mirror deleted on RemoveProject(deleteMirror=true)")
}
func TestHubPeriodicUpstreamFetchAndStandbyMirrorSync(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h1, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-primary"} })
	h1.SetProjectSyncIntervals(50*time.Millisecond, 50*time.Millisecond, time.Hour)
	upstreamBare := filepath.Join(tmp, "upstream.git")
	_ = os.MkdirAll(upstreamBare, 0o755)
	runHubTestGit(t, upstreamBare, "init", "--bare", "-b", "main")
	seed := filepath.Join(tmp, "seed")
	initHubTestRepo(t, seed, "f.txt", "v1\n")
	runHubTestGit(t, seed, "remote", "add", "origin", upstreamBare)
	runHubTestGit(t, seed, "push", "-u", "origin", "main")
	mirrorFetch := true
	tbMustf(t, tbDrop1(h1.AddProject(context.Background(), ProjectCreateRequest{ID: "periodic-proj", Upstream: &project.UpstreamConfig{URL: upstreamBare, MirrorFetch: &mirrorFetch, IntervalSec: 1}})), "AddProject failed: %v")
	tbMust(t, os.WriteFile(filepath.Join(seed, "f.txt"), []byte("v2\n"), 0o644))
	runHubTestGit(t, seed, "add", "f.txt")
	runHubTestGit(t, seed, "commit", "-m", "v2")
	v2SHA := runHubTestGit(t, seed, "rev-parse", "HEAD")
	runHubTestGit(t, seed, "push", "origin", "main")
	waitForHubCondition(t, 5*time.Second, func() bool {
		st, err := h1.GetProjectStatus(context.Background(), "periodic-proj")
		return err == nil && st.Upstream != nil && len(st.Upstream.Branches) > 0 && st.Upstream.Branches[0].SHA == v2SHA
	}, "periodic upstream mirror fetch")
	const peerTok = "standby-secret-token"
	gitHandler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors: h1.Mirrors(), PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			if r.Header.Get("Authorization") != "Bearer "+peerTok {
				return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "bad token"}
			}
			return project.SmartHTTPAuth{RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	primarySrv := httptest.NewServer(gitHandler)
	defer primarySrv.Close()
	h2, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-standby"} })
	tbMustf(t, tbDrop1(h2.AddProject(context.Background(), ProjectCreateRequest{ID: "periodic-proj"})), "h2.AddProject failed: %v")
	synced, err := h2.SyncProjectMirrorsFromPeer(context.Background(), primarySrv.URL, peerTok)
	tbFailIf(t, err != nil || synced != 1, "SyncProjectMirrorsFromPeer failed: synced=%d err=%v", synced, err)
	st2, err := h2.GetProjectStatus(context.Background(), "periodic-proj")
	tbFailIf(t, err != nil || st2.Upstream == nil || len(st2.Upstream.Branches) == 0 || st2.Upstream.Branches[0].SHA != v2SHA, "expected standby mirror to have v2SHA=%s, got %+v", v2SHA, st2)
	mirrorPath, _ := h2.Mirrors().MirrorPath("periodic-proj")
	mirrorCfg, _ := os.ReadFile(filepath.Join(mirrorPath, "config"))
	tbFailNowIf(t, strings.Contains(string(mirrorCfg), peerTok), "standby peer token leaked into bare mirror git config")
}
func TestSpawnTaskAndRippleWithProjectAndFromRef(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	var (
		gotMu             sync.Mutex
		gotEnvProjectID   string
		gotWorkdirContent string
	)
	fakeH := &taskTestHarness{
		kind: "projfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			envPID := opts.ExtraEnv["PEBBLE_PROJECT_ID"]
			b, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, "feature.txt"))
			gotMu.Lock()
			if envPID != "" || gotEnvProjectID == "" {
				gotEnvProjectID = envPID
			}
			if err == nil {
				gotWorkdirContent = strings.TrimSpace(string(b))
			}
			gotMu.Unlock()
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "task-out.txt"), []byte("created by task\n"), 0o644); err != nil {
				return nil, err
			}
			runHubTestGit(t, opts.Bot.Workspace, "add", "task-out.txt")
			runHubTestGit(t, opts.Bot.Workspace, "commit", "-m", "task worktree commit")
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-proj", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-host"}, config.PermissionModeAuto
	})
	hubRepo := filepath.Join(tmp, "hub-checkout")
	initHubTestRepo(t, hubRepo, "base.txt", "base\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "sync-proj", InitialMount: &ProjectInitialMount{NodeID: "local", Path: hubRepo}})), "AddProject failed: %v")
	peerRepo := filepath.Join(tmp, "macbook-checkout")
	runHubTestGit(t, tmp, "clone", hubRepo, peerRepo)
	runHubTestGit(t, peerRepo, "checkout", "-b", "feat/cross-node")
	tbMust(t, os.WriteFile(filepath.Join(peerRepo, "feature.txt"), []byte("from-macbook\n"), 0o644))
	runHubTestGit(t, peerRepo, "add", "feature.txt")
	runHubTestGit(t, peerRepo, "commit", "-m", "macbook feature commit")
	macFeatureSHA, gitHTTP := runHubTestGit(t, peerRepo, "rev-parse", "HEAD"), project.NewSmartHTTPHandler(project.SmartHTTPOptions{Mirrors: h.Mirrors(), PathPrefix: "/api/git/", OnPush: h.OnMirrorPush})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	peerAgent := node.NewAgent(node.AgentOptions{NodeID: "macbook", BaseURL: wsSrv.URL, Permissions: []string{node.PermFiles}, Workspaces: []node.NodeWorkspace{{ID: "ws-mac", Name: "sync-proj", Path: peerRepo, IsGit: true, ProjectID: "sync-proj"}}, Enabled: true})
	defer peerAgent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "macbook connected with bound workspace")
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: h.cfg.Bots[0].ID, Prompt: "build on macbook feature", ProjectID: "sync-proj", FromRef: "macbook/feat/cross-node", Isolation: state.TaskIsolationWorktree})
	tbFailIf(t, err != nil, "SpawnTask with ProjectID+FromRef failed: %v", err)
	expectedBaseRef := "refs/pebble/base/" + task.ID
	tbFailIf(t, task.BaseRef != expectedBaseRef, "expected task.BaseRef=%s, got %q", expectedBaseRef, task.BaseRef)
	if baseSHA := runHubTestGit(t, hubRepo, "rev-parse", "--verify", task.BaseRef); baseSHA != macFeatureSHA {
		t.Fatalf("expected base ref %s to resolve to %s, got %q", task.BaseRef, macFeatureSHA, baseSHA)
	}
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "task completion")
	gotMu.Lock()
	envProjectID, workdirContent := gotEnvProjectID, gotWorkdirContent
	gotMu.Unlock()
	tbFailIf(t, envProjectID != "sync-proj", "expected PEBBLE_PROJECT_ID=sync-proj, got %q", envProjectID)
	tbFailIf(t, workdirContent != "from-macbook", "expected worktree seeded from macbook feature branch, got %q", workdirContent)
	waitForHubCondition(t, 5*time.Second, func() bool {
		st, err := h.GetProjectStatus(context.Background(), "sync-proj")
		if err != nil {
			return false
		}
		for _, n := range st.Nodes {
			if n.NodeID != "hub-host" {
				continue
			}
			for _, b := range n.Branches {
				if b.Name == task.WorktreeBranch {
					return true
				}
			}
		}
		return false
	},
		"post-task sync push of worktree branch to mirror",
	)
	rip, err := h.CreateRipple(context.Background(), RippleCreateRequest{BotID: h.cfg.Bots[0].ID, Goal: "verify ripple project ref"})
	tbFailIf(t, err != nil, "CreateRipple failed: %v", err)
	members, err := h.AddRippleMembers(context.Background(), rip.ID, RippleAddMembersRequest{Alias: "worker", Brief: "work on feature", ProjectID: "sync-proj", FromRef: "refs/nodes/macbook/heads/feat/cross-node", Isolation: state.TaskIsolationWorktree})
	tbFailIf(t, err != nil || len(members) != 1, "AddRippleMembers failed: err=%v members=%d", err, len(members))
	expectedMemberBaseRef := "refs/pebble/base/" + members[0].ID
	tbFailIf(t, members[0].BaseRef != expectedMemberBaseRef, "expected ripple member BaseRef=%s, got %q", expectedMemberBaseRef, members[0].BaseRef)
}
func startTestNodeWSAndGitServer(t *testing.T, h *Hub, gitHandler http.Handler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWS(r.Context(), conn)
	})
	mux.Handle("GET /api/git/{rest...}", gitHandler)
	mux.Handle("POST /api/git/{rest...}", gitHandler)
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
func TestRemoteTaskReceivesPebbleProjectIDAndHubHardening(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-hardening"}, config.PermissionModeAuto
	})
	for _, badURL := range []string{"file:///tmp/repo.git", "/tmp/local/repo.git", "ssh://git@example.com/repo.git", "https://user:pass@example.com", "https://example.com?foo=bar"} {
		if _, err := h.SyncProjectMirrorsFromPeer(context.Background(), badURL, "tok"); err == nil {
			t.Fatalf("expected SyncProjectMirrorsFromPeer to reject %q", badURL)
		}
	}
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "trav-proj"})), "AddProject failed: %v")
	if _, err := h.AttachProject(context.Background(), "trav-proj", ProjectAttachRequest{NodeID: "local", Path: filepath.Join(tmp, "a", "..", "b")}); err == nil {
	}
	tbFailNowIf(t, tbDrop1(h.AttachProject(context.Background(), "trav-proj", ProjectAttachRequest{NodeID: "local", Path: tmp + "/a/../b"})) == nil, "expected AttachProject to reject '..' traversal segment")
	tbFailNowIf(t, tbDrop1(h.CheckoutProject(context.Background(), "trav-proj", ProjectCheckoutRequest{NodeID: "local", TargetDir: tmp + "/x/../y"})) == nil, "expected CheckoutProject to reject '..' traversal segment")
	remoteRepo := filepath.Join(tmp, "remote-proj")
	initHubTestRepo(t, remoteRepo, "r.txt", "remote\n")
	var (
		gotProjMu    sync.Mutex
		gotProjectID string
	)
	remoteH := &taskTestHarness{
		kind: "remotefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotProjMu.Lock()
			gotProjectID = opts.ExtraEnv["PEBBLE_PROJECT_ID"]
			gotProjMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rs1", Text: "remote-done"}, nil
		},
	}
	remoteReg := harness.NewRegistry()
	remoteReg.Register(remoteH)
	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{Mirrors: h.Mirrors(), PathPrefix: "/api/git/"})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	remoteAgent := node.NewAgent(node.AgentOptions{NodeID: "remote-exec", BaseURL: wsSrv.URL, Permissions: []string{node.PermFiles, node.PermAgent}, HarnessRegistry: remoteReg, Workspaces: []node.NodeWorkspace{{ID: "ws-rem", Name: "trav-proj", Path: remoteRepo, IsGit: true, ProjectID: "trav-proj"}}, Enabled: true})
	defer remoteAgent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-exec")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "remote-exec connected")
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: h.cfg.Bots[0].ID, DeviceID: "remote-exec", Harness: "remotefake", ProjectID: "trav-proj", Prompt: "check remote PEBBLE_PROJECT_ID"})
	tbFailIf(t, err != nil, "SpawnTask on remote node failed: %v", err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "remote task completion")
	gotProjMu.Lock()
	remoteProjectID := gotProjectID
	gotProjMu.Unlock()
	tbFailIf(t, remoteProjectID != "trav-proj", "expected remote task PEBBLE_PROJECT_ID=%q, got %q", "trav-proj", remoteProjectID)
}
func TestBuildBotProjectsContextAndTurn1Injection(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	var mu sync.Mutex
	var prompts []string
	capH := &taskTestHarness{
		kind: "ctxh",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-sess-1", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-ctx", Name: "Hub Ctx"}
		cfg.Bots = append(cfg.Bots, config.BotConfig{ID: "scoped-qa", Name: "Scoped QA", Workspace: filepath.Join(tmp, "ws-scoped-qa"), Harness: "ctxh", AllowedProjects: []string{"alpha"}})
	})
	openBotID := h.cfg.Bots[0].ID
	tbGotEq(t, h.BuildBotProjectsContext(openBotID), "", "expected empty context without projects/worktrees, got:\n%s")
	tbMustf(t, tbDrop1(h.Send(context.Background(), openBotID, "turn before projects", SendOptions{Source: "web"})), "Send before projects failed: %v")
	mu.Lock()
	if len(prompts) != 1 || strings.Contains(prompts[0], "<pebble_projects_context") {
		mu.Unlock()
		t.Fatalf("expected no projects context when none registered, got: %v", prompts)
	}
	prompts = nil
	mu.Unlock()
	_, _, _ = h.store.Reset(openBotID)
	alphaRepo := filepath.Join(tmp, "alpha-repo")
	initHubTestRepo(t, alphaRepo, "main.go", "package alpha\n")
	tbMust(t, os.WriteFile(filepath.Join(alphaRepo, "dirty.txt"), []byte("uncommitted\n"), 0o644))
	betaRepo := filepath.Join(tmp, "beta-repo")
	initHubTestRepo(t, betaRepo, "main.go", "package beta\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "alpha", Name: "Alpha Service", DefaultBranch: "main", InitialMount: &ProjectInitialMount{NodeID: "local", Path: alphaRepo}})), "AddProject alpha failed: %v")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{ID: "beta", Name: "Beta Service", DefaultBranch: "develop", InitialMount: &ProjectInitialMount{NodeID: "local", Path: betaRepo}})), "AddProject beta failed: %v")
	remoteAlpha := filepath.Join(tmp, "remote-alpha")
	initHubTestRepo(t, remoteAlpha, "r.txt", "remote\n")
	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{Mirrors: h.Mirrors(), PathPrefix: "/api/git/"})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	onlineAgent := node.NewAgent(node.AgentOptions{NodeID: "macbook-online", BaseURL: wsSrv.URL, Permissions: []string{node.PermFiles}, Workspaces: []node.NodeWorkspace{{ID: "ws-mac-alpha", Name: "alpha", Path: remoteAlpha, IsGit: true, DefaultBranch: "feat/remote", ProjectID: "alpha"}}, Enabled: true})
	defer onlineAgent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook-online")
		return ok && info.Connected
	}, "macbook-online connected")
	now := time.Now().UTC().Format(time.RFC3339)
	seedTasks := []state.BotTask{{ID: "tsk_active_alpha", BotID: "scoped-qa", Kind: state.TaskKindWorker, Prompt: "run alpha tests", Status: state.TaskStatusWaiting, DeviceID: "local", Workdir: alphaRepo, Isolation: state.TaskIsolationWorktree, WorktreeBranch: "pebble/tsk_active_alpha", WorktreePath: filepath.Join(tmp, "wt-alpha"), Alias: "tester", Delivery: state.TaskDeliveryWake, CreatedAt: now}, {ID: "tsk_done_alpha", BotID: "scoped-qa", Kind: state.TaskKindWorker, Prompt: "finished work", Status: state.TaskStatusCompleted, DeviceID: "local", Workdir: alphaRepo, Isolation: state.TaskIsolationWorktree, WorktreeBranch: "pebble/tsk_done_alpha", WorktreePath: filepath.Join(tmp, "wt-done"), Delivery: state.TaskDeliveryWake, CreatedAt: now}, {ID: "tsk_disallowed_beta", BotID: "scoped-qa", Kind: state.TaskKindWorker, Prompt: "beta work", Status: state.TaskStatusRunning, DeviceID: "local", Workdir: betaRepo, Isolation: state.TaskIsolationWorktree, WorktreeBranch: "pebble/tsk_disallowed_beta", WorktreePath: filepath.Join(tmp, "wt-beta"), Delivery: state.TaskDeliveryWake, CreatedAt: now}}
	for _, tk := range seedTasks {
		if _, err := h.store.CreateBotTask(tk); err != nil {
			t.Fatalf("CreateBotTask(%s): %v", tk.ID, err)
		}
	}
	openCtx1, openCtx2 := h.BuildBotProjectsContext(openBotID), h.BuildBotProjectsContext(openBotID)
	tbFailIf(t, openCtx1 != openCtx2, "BuildBotProjectsContext is not deterministic:\n%s\nvs\n%s", openCtx1, openCtx2)
	tbFailIf(t, !strings.HasPrefix(openCtx1, projectsContextOpenTag) || !strings.HasSuffix(openCtx1, projectsContextCloseTag), "missing reference-data wrapper tags:\n%s", openCtx1)
	for _, wantSub := range []string{"alpha", "Alpha Service", "defaultBranch=main", alphaRepo, "macbook-online", remoteAlpha, "beta", "Beta Service", "defaultBranch=develop", betaRepo, "pebble project status", "pebble worktree list"} {
		tbFailIf(t, !strings.Contains(openCtx1, wantSub), "open bot context missing %q:\n%s", wantSub, openCtx1)
	}
	for _, forbidVolatile := range []string{"dirty=true", "dirty=false", "## Active Worktrees", "tsk_active_alpha"} {
		tbFailIf(t, strings.Contains(openCtx1, forbidVolatile), "static projects context must not include volatile runtime probe %q:\n%s", forbidVolatile, openCtx1)
	}
	scopedCtx := h.BuildBotProjectsContext("scoped-qa")
	for _, wantSub := range []string{"alpha", alphaRepo, "macbook-online", remoteAlpha} {
		tbFailIf(t, !strings.Contains(scopedCtx, wantSub), "scoped bot context missing %q:\n%s", wantSub, scopedCtx)
	}
	for _, forbidSub := range []string{"beta", "tsk_active_alpha", "tsk_done_alpha", "tsk_disallowed_beta"} {
		tbFailIf(t, strings.Contains(scopedCtx, forbidSub), "scoped bot context leaked %q:\n%s", forbidSub, scopedCtx)
	}
	tbMustf(t, tbDrop1(h.Send(context.Background(), "scoped-qa", "hello turn 1", SendOptions{Source: "web"})), "Turn 1 Send failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "scoped-qa", "hello turn 2", SendOptions{Source: "web"})), "Turn 2 Send failed: %v")
	tbMustf(t, tbDrop1(h.UpdateBot("scoped-qa", BotUpdate{AllowedProjects: []string{"alpha", "beta"}})), "UpdateBot AllowedProjects failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "scoped-qa", "hello turn 3", SendOptions{Source: "web"})), "Turn 3 Send failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "scoped-qa", "hello turn 4", SendOptions{Source: "web"})), "Turn 4 Send failed: %v")
	mu.Lock()
	gotPrompts := append([]string(nil), prompts...)
	mu.Unlock()
	tbFailIf(t, len(gotPrompts) != 4, "expected 4 turns, got %d", len(gotPrompts))
	if !strings.Contains(gotPrompts[0], projectsContextOpenTag) || !strings.Contains(gotPrompts[0], "alpha") || strings.Contains(gotPrompts[0], "beta") {
		t.Fatalf("Turn 1 prompt missing scoped projects context:\n%s", gotPrompts[0])
	}
	if strings.Contains(gotPrompts[1], projectsContextOpenTag) {
		t.Fatalf("Turn 2 prompt must not re-inject projects context:\n%s", gotPrompts[1])
	}
	if !strings.Contains(gotPrompts[2], "[Projects context updated — reference only]") || !strings.Contains(gotPrompts[2], "beta") {
		t.Fatalf("Turn 3 prompt must include append-only projects delta after AllowedProjects change:\n%s", gotPrompts[2])
	}
	if strings.Contains(gotPrompts[3], "[Projects context updated") || strings.Contains(gotPrompts[3], projectsContextOpenTag) {
		t.Fatalf("Turn 4 prompt must not re-inject projects delta when unchanged:\n%s", gotPrompts[3])
	}
	var bigBody strings.Builder
	bigBody.WriteString("## Projects\n")
	for i := 0; i < 80; i++ {
		bigBody.WriteString(fmt.Sprintf("- proj-%02d (name=%q, defaultBranch=main)\n  - node=hub [local] path=/very/long/path/to/workspace/project-%02d branch=main dirty=false\n", i, fmt.Sprintf("Project Number %02d", i), i))
	}
	bounded := formatBoundedProjectsContext(bigBody.String(), maxBotProjectsContextChars)
	if utf8.RuneCountInString(bounded) > maxBotProjectsContextChars {
		t.Fatalf("bounded projects context exceeded %d runes: got %d", maxBotProjectsContextChars, utf8.RuneCountInString(bounded))
	}
	tbFailIf(t, !strings.HasPrefix(bounded, projectsContextOpenTag) || !strings.HasSuffix(bounded, projectsContextCloseTag), "bounded projects context broke wrapper tags:\n%s", bounded)
	tbFailIf(t, !strings.Contains(bounded, "truncated"), "expected truncation note in bounded context:\n%s", bounded)
}
func TestMeshPeerProjectWorkspacesAggregation(t *testing.T) {
	t.Parallel()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "mh"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "macbook-local", Name: "MacBook Pro"}
	})
	proj, syncEnabled := project.ProjectConfig{ID: "copy-strategy", Name: "copy strategy", DefaultBranch: "main"}, true
	h.SetPeerProjectWorkspaces("mac-mini-5c08", "Junrongs-Mac-mini", true, []cluster.PeerWorkspace{{ID: "ws-copy", Name: "copy-strategy", Path: "/Users/junrong/codespace/copy-strategy", ProjectID: "copy-strategy", DefaultBranch: "main", CurrentBranch: "main", Dirty: true, SyncEnabled: &syncEnabled}, {ID: "ws-other", Path: "/Users/junrong/codespace/other", ProjectID: "other-proj"}})
	mounts := h.buildProjectMounts(context.Background(), proj)
	tbFailIf(t, len(mounts) != 1, "expected 1 mesh peer mount, got %d: %+v", len(mounts), mounts)
	tbFailIf(t, mounts[0].NodeID != "mac-mini-5c08" || mounts[0].NodeName != "Junrongs-Mac-mini" || !mounts[0].Online, "unexpected mount metadata: %+v", mounts[0])
	tbFailIf(t, mounts[0].CurrentBranch != "main" || !mounts[0].Dirty || !mounts[0].SyncEnabled, "unexpected mount git state: %+v", mounts[0])
	tbFailIf(t, !h.peerHasProjectMount("mac-mini-5c08", "copy-strategy"), "expected peerHasProjectMount to return true for mesh peer workspace")
	tbFailIf(t, h.peerHasProjectMount("mac-mini-5c08", "missing-proj"), "expected peerHasProjectMount to return false for unmounted project")
}
func TestHubLocalPushFansOutToPeerMirrorAndAutoFetchesWithoutLoop(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h1, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Hub A"} })
	h2, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) { cfg.Node = &config.NodeConfig{ID: "hub-b", Name: "Hub B"} })
	h1.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, time.Hour)
	h2.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, time.Hour)

	repoA := filepath.Join(tmp, "repo-a")
	initHubTestRepo(t, repoA, "readme.txt", "v1\n")
	repoB := filepath.Join(tmp, "repo-b")
	runHubTestGit(t, tmp, "clone", repoA, repoB)

	const peerTok = "mesh-peer-token"
	var h2RebroadcastHubA atomic.Int32
	h2.SetPeerMirrorPushFunc(func(ctx context.Context, projectID, refNamespace, sourceNodeID string) {
		if sourceNodeID != "hub-b" {
			h2RebroadcastHubA.Add(1)
		}
	})
	h2GitHandler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors: h2.Mirrors(), PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			if r.Header.Get("Authorization") != "Bearer "+peerTok {
				return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "bad token"}
			}
			if service == "git-receive-pack" {
				_ = h2.EnsureKnownProjectMirror(r.Context(), projectID)
			}
			return project.SmartHTTPAuth{RefNamespace: h2.ProjectRefNamespace(projectID), AllowWrite: true}, nil
		},
		OnPush: func(projectID, nodeID string, updatedRefs []project.RefUpdate) {
			h2.OnMirrorPush(projectID, nodeID, updatedRefs)
		},
	})
	h2Srv := httptest.NewServer(h2GitHandler)
	defer h2Srv.Close()

	// Configure both peers with default SyncPolicy (no upstream required).
	tbMustf(t, tbDrop1(h2.AddProject(context.Background(), ProjectCreateRequest{ID: "mesh-proj", Name: "Mesh Project", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoB}})), "h2.AddProject failed: %v")

	pushErrCh := make(chan error, 8)
	h1.SetPeerMirrorPushFunc(func(ctx context.Context, projectID, refNamespace, sourceNodeID string) {
		pushErrCh <- h1.PushProjectMirrorToPeer(ctx, h2Srv.URL, peerTok, projectID, refNamespace, sourceNodeID)
	})
	tbMustf(t, tbDrop1(h1.AddProject(context.Background(), ProjectCreateRequest{ID: "mesh-proj", Name: "Mesh Project", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoA}})), "h1.AddProject failed: %v")

	// Drain initial attach fan-out push from h1.
	select {
	case err := <-pushErrCh:
		tbFailIf(t, err != nil, "initial peer mirror push failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial peer mirror push")
	}

	// Commit locally on Hub A (with zero upstream remote) and expect Hub B to fast-forward automatically.
	tbMust(t, os.WriteFile(filepath.Join(repoA, "readme.txt"), []byte("v2 from hub-a\n"), 0o644))
	runHubTestGit(t, repoA, "add", "readme.txt")
	runHubTestGit(t, repoA, "commit", "-m", "v2 local mesh commit")
	v2SHA := runHubTestGit(t, repoA, "rev-parse", "HEAD")

	select {
	case err := <-pushErrCh:
		tbFailIf(t, err != nil, "peer mirror push on commit failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for peer mirror push after local commit")
	}

	waitForHubCondition(t, 5*time.Second, func() bool {
		return runHubTestGit(t, repoB, "rev-parse", "HEAD") == v2SHA
	}, "hub-b auto-fetch and clean_current fast-forward after mesh peer push")

	if got := h2RebroadcastHubA.Load(); got != 0 {
		t.Fatalf("expected receiving peer h2 not to re-fan-out foreign sourceNodeID pushes, got %d", got)
	}
}

func TestSnapshotLocalProjectWorkspacesParallel(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	repo1 := filepath.Join(tmp, "repo-1")
	initHubTestRepo(t, repo1, "a.txt", "v1\n")

	repo2 := filepath.Join(tmp, "repo-2")
	initHubTestRepo(t, repo2, "b.txt", "v1\n")
	runHubTestGit(t, repo2, "checkout", "-b", "feat/parallel")
	tbMust(t, os.WriteFile(filepath.Join(repo2, "dirty.txt"), []byte("untracked\n"), 0o644))

	repo3 := filepath.Join(tmp, "repo-3")
	initHubTestRepo(t, repo3, "c.txt", "v1\n")

	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "snap"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:   "hub-snap",
			Name: "Hub Snap",
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-1", Name: "One", Path: repo1, ProjectID: "proj-1", DefaultBranch: "main"},
				{ID: "ws-ignored", Name: "Ignored", Path: tmp},
				{ID: "ws-2", Name: "Two", Path: repo2, ProjectID: "proj-2", DefaultBranch: "main"},
				{ID: "ws-3", Name: "Three", Path: repo3, ProjectID: "proj-3", DefaultBranch: "main"},
			},
		}
	})

	snaps := h.SnapshotLocalProjectWorkspaces(context.Background())
	tbFailIf(t, len(snaps) != 3, "expected 3 project workspaces, got %d: %+v", len(snaps), snaps)
	tbFailIf(t, snaps[0].ID != "ws-1" || snaps[0].CurrentBranch != "main" || snaps[0].Dirty, "unexpected snap[0]: %+v", snaps[0])
	tbFailIf(t, snaps[1].ID != "ws-2" || snaps[1].CurrentBranch != "feat/parallel" || !snaps[1].Dirty, "unexpected snap[1]: %+v", snaps[1])
	tbFailIf(t, snaps[2].ID != "ws-3" || snaps[2].CurrentBranch != "main" || snaps[2].Dirty, "unexpected snap[2]: %+v", snaps[2])

	// Repeated snapshot hits FastProbeBranchAndDirty cache and remains consistent.
	snaps2 := h.SnapshotLocalProjectWorkspaces(context.Background())
	tbFailIf(t, len(snaps2) != 3 || snaps2[1].CurrentBranch != "feat/parallel" || !snaps2[1].Dirty, "unexpected cached snaps2: %+v", snaps2)
}

func TestHandoffFlushPushThenFetchAndAutoAlignLatestRef(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	var gotWorkdirFile string
	fakeH := &taskTestHarness{
		kind: "handoff-align",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			b, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, "latest.txt"))
			if err == nil {
				gotWorkdirFile = strings.TrimSpace(string(b))
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-align", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-host"}, config.PermissionModeAuto
	})

	hubRepo := filepath.Join(tmp, "hub-checkout")
	initHubTestRepo(t, hubRepo, "base.txt", "v1\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "handoff-proj",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: hubRepo},
	})), "AddProject failed: %v")

	// Peer clones hubRepo and advances main with a new commit that has NOT been pushed yet.
	peerRepo := filepath.Join(tmp, "macbook-checkout")
	runHubTestGit(t, tmp, "clone", hubRepo, peerRepo)
	tbMust(t, os.WriteFile(filepath.Join(peerRepo, "latest.txt"), []byte("from-peer-main\n"), 0o644))
	runHubTestGit(t, peerRepo, "add", "latest.txt")
	runHubTestGit(t, peerRepo, "commit", "-m", "peer advances main")
	peerMainSHA := runHubTestGit(t, peerRepo, "rev-parse", "HEAD")

	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h.Mirrors(),
		PathPrefix: "/api/git/",
		OnPush:     h.OnMirrorPush,
	})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	peerAgent := node.NewAgent(node.AgentOptions{
		NodeID:      "macbook",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces: []node.NodeWorkspace{{
			ID:        "ws-mac",
			Name:      "handoff-proj",
			Path:      peerRepo,
			IsGit:     true,
			ProjectID: "handoff-proj",
		}},
		Enabled: true,
	})
	defer peerAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "macbook connected with bound workspace")

	// Spawn a task on hub-host with EMPTY FromRef: handoff flush must push macbook -> mirror,
	// fetch mirror -> hub-host, and auto-align worktree to macbook's strictly-ahead main commit.
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		Prompt:    "work from latest mesh commit",
		ProjectID: "handoff-proj",
		Isolation: state.TaskIsolationWorktree,
	})
	tbFailIf(t, err != nil, "SpawnTask with handoff auto-align failed: %v", err)

	baseSHA := runHubTestGit(t, hubRepo, "rev-parse", "--verify", task.BaseRef)
	tbFailIf(t, baseSHA != peerMainSHA, "expected task worktree base SHA %s (peer latest), got %s", peerMainSHA, baseSHA)

	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "task completion")
	tbFailIf(t, gotWorkdirFile != "from-peer-main", "expected worktree file from peer main, got %q", gotWorkdirFile)
}

func TestHandoffFlushNonBlockingWhenPeerDeferred(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	fakeH := &taskTestHarness{
		kind: "handoff-deferred",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-def", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-host"}, config.PermissionModeAuto
	})

	hubRepo := filepath.Join(tmp, "hub-checkout")
	initHubTestRepo(t, hubRepo, "base.txt", "v1\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "busy-proj",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: hubRepo},
	})), "AddProject failed: %v")

	// Peer has an active .git/index.lock so push returns deferred (busy) without blocking task spawn.
	peerRepo := filepath.Join(tmp, "busy-peer")
	runHubTestGit(t, tmp, "clone", hubRepo, peerRepo)
	tbMust(t, os.WriteFile(filepath.Join(peerRepo, ".git", "index.lock"), []byte("locked"), 0o644))

	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h.Mirrors(),
		PathPrefix: "/api/git/",
		OnPush:     h.OnMirrorPush,
	})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	peerAgent := node.NewAgent(node.AgentOptions{
		NodeID:      "busy-mac",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces: []node.NodeWorkspace{{
			ID:        "ws-busy",
			Name:      "busy-proj",
			Path:      peerRepo,
			IsGit:     true,
			ProjectID: "busy-proj",
		}},
		Enabled: true,
	})
	defer peerAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("busy-mac")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "busy-mac connected")

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		Prompt:    "proceed despite busy peer",
		ProjectID: "busy-proj",
		Isolation: state.TaskIsolationWorktree,
	})
	tbFailIf(t, err != nil, "SpawnTask should not fail when peer push is deferred: %v", err)

	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "task completion despite deferred peer")
}

func TestHandoffDivergenceProtectionAndTaskNotice(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	var sysAppendMu sync.Mutex
	var gotSysAppend, gotPrompt string
	fakeH := &taskTestHarness{
		kind: "handoff-diverge",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			sysAppendMu.Lock()
			gotSysAppend = opts.SystemPromptAppend
			gotPrompt = opts.Prompt
			sysAppendMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-div", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].PermissionMode = &config.NodeConfig{ID: "hub-host"}, config.PermissionModeAuto
	})

	hubRepo := filepath.Join(tmp, "hub-checkout")
	initHubTestRepo(t, hubRepo, "base.txt", "v1\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "div-proj",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: hubRepo},
	})), "AddProject failed: %v")

	// Peer clones base before hub-host diverges.
	peerRepo := filepath.Join(tmp, "macbook-div")
	runHubTestGit(t, tmp, "clone", hubRepo, peerRepo)

	// Hub makes commit A on main.
	tbMust(t, os.WriteFile(filepath.Join(hubRepo, "hub-only.txt"), []byte("hub commit\n"), 0o644))
	runHubTestGit(t, hubRepo, "add", "hub-only.txt")
	runHubTestGit(t, hubRepo, "commit", "-m", "hub diverges on main")
	hubMainSHA := runHubTestGit(t, hubRepo, "rev-parse", "HEAD")

	// Peer makes commit B on main (diverged from hub commit A).
	tbMust(t, os.WriteFile(filepath.Join(peerRepo, "peer-only.txt"), []byte("peer commit\n"), 0o644))
	runHubTestGit(t, peerRepo, "add", "peer-only.txt")
	runHubTestGit(t, peerRepo, "commit", "-m", "peer diverges on main")
	peerMainSHA := runHubTestGit(t, peerRepo, "rev-parse", "HEAD")

	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h.Mirrors(),
		PathPrefix: "/api/git/",
		OnPush:     h.OnMirrorPush,
	})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	peerAgent := node.NewAgent(node.AgentOptions{
		NodeID:      "macbook",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces: []node.NodeWorkspace{{
			ID:        "ws-mac-div",
			Name:      "div-proj",
			Path:      peerRepo,
			IsGit:     true,
			ProjectID: "div-proj",
		}},
		Enabled: true,
	})
	defer peerAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "macbook connected for divergence test")

	// Spawn task with empty FromRef: must NOT silently pick macbook's diverged tip;
	// must stay on local hubMainSHA and inject divergence notice into task context and events.
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		Prompt:    "check divergence behavior",
		ProjectID: "div-proj",
		Isolation: state.TaskIsolationWorktree,
	})
	tbFailIf(t, err != nil, "SpawnTask on diverged project failed: %v", err)

	baseSHA := runHubTestGit(t, hubRepo, "rev-parse", "--verify", task.BaseRef)
	tbFailIf(t, baseSHA != hubMainSHA, "diverged project must not silently switch to peer SHA %s; want local %s, got %s", peerMainSHA, hubMainSHA, baseSHA)

	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "diverged task completion")

	sysAppendMu.Lock()
	capturedAppend := gotSysAppend
	capturedPrompt := gotPrompt
	sysAppendMu.Unlock()
	tbFailIf(t, strings.Contains(capturedAppend, "[Mesh Sync Divergence Notice]"), "divergence notice must NOT be placed in SystemPromptAppend, got %q", capturedAppend)
	tbFailIf(t, !strings.Contains(capturedPrompt, "[Mesh Sync Divergence Notice]"), "expected divergence notice in Turn-1 user prompt, got %q", capturedPrompt)
	tbFailIf(t, !strings.Contains(capturedPrompt, "macbook") || !strings.Contains(capturedPrompt, shortGitSHA(peerMainSHA)), "expected macbook ref and short SHA in divergence notice, got %q", capturedPrompt)
	tbFailIf(t, !strings.Contains(capturedPrompt, "hub-host") || !strings.Contains(capturedPrompt, shortGitSHA(hubMainSHA)), "expected hub-host ref and short SHA in divergence notice, got %q", capturedPrompt)

	// Verify queued task status event also recorded the divergenceNotice.
	events, err := h.ListTaskEvents(task.ID, 0, 50)
	tbFailIf(t, err != nil, "ListTaskEvents failed: %v", err)
	foundEventNotice := false
	for _, ev := range events {
		raw, _ := json.Marshal(ev.Payload)
		if strings.Contains(string(raw), "divergenceNotice") && strings.Contains(string(raw), "macbook") {
			foundEventNotice = true
			break
		}
	}
	tbFailIf(t, !foundEventNotice, "expected divergenceNotice in task status events, got %+v", events)
}

func makeHubMultiRootRepo(t *testing.T, dir string) (origRoot, newerRoot string) {
	t.Helper()
	origRoot = initHubTestRepo(t, dir, "orig.txt", "original\n")
	runHubTestGit(t, dir, "checkout", "--orphan", "newer")
	runHubTestGit(t, dir, "rm", "-rf", ".")
	tbMust(t, os.WriteFile(filepath.Join(dir, "newer.txt"), []byte("newer\n"), 0o644))
	runHubTestGit(t, dir, "add", "newer.txt")
	runHubTestGit(t, dir, "commit", "-m", "newer root")
	newerRoot = runHubTestGit(t, dir, "rev-parse", "HEAD")
	runHubTestGit(t, dir, "merge", "--allow-unrelated-histories", "-m", "merge original root", "main")
	runHubTestGit(t, dir, "checkout", "-B", "main")
	runHubTestGit(t, dir, "branch", "-D", "newer")
	return origRoot, newerRoot
}

func TestHubAttachAndAddProjectMultiRootCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	multiRepo := filepath.Join(tmp, "multi-repo")
	origRoot, newerRoot := makeHubMultiRootRepo(t, multiRepo)
	tbFailIf(t, origRoot == newerRoot, "expected distinct roots")

	unrelatedRepo := filepath.Join(tmp, "unrelated-repo")
	unrelatedRoot := initHubTestRepo(t, unrelatedRepo, "other.txt", "other\n")

	// 1. Local AttachProject to an existing project whose RootCommit is the second-parent origRoot.
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-local", Name: "Hub Local"}
		cfg.Projects = []project.ProjectConfig{{ID: "multi-proj", Name: "Multi Proj", RootCommit: origRoot}}
	})
	view, err := h.AttachProject(ctx, "multi-proj", ProjectAttachRequest{NodeID: "local", Path: multiRepo})
	tbFailIf(t, err != nil, "local AttachProject(multi-root) failed: %v", err)
	tbFailIf(t, view.Config.RootCommit != origRoot, "project RootCommit mutated: got %q, want %q", view.Config.RootCommit, origRoot)
	localWS := h.snapshotLocalWorkspaces()
	tbFailIf(t, len(localWS) != 1 || localWS[0].RootCommit != origRoot, "expected attached workspace RootCommit=%s, got %+v", origRoot, localWS)

	// Unrelated repo must still fail with ErrRootCommitMismatch.
	if _, err := h.AttachProject(ctx, "multi-proj", ProjectAttachRequest{NodeID: "local", Path: unrelatedRepo}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch for unrelated local attach, got %v", err)
	}

	// 2. AddProject with InitialMount on a fresh clone of multiRepo:
	//    - No ID -> dedups by matched_root_commit against origRoot.
	//    - Explicit existing ID -> matches and attaches (no ErrRootCommitMismatch).
	//    - Explicit existing ID with unrelated repo -> fails with ErrRootCommitMismatch.
	multiClone := filepath.Join(tmp, "multi-clone")
	runHubTestGit(t, tmp, "clone", multiRepo, multiClone)

	h2, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-dedup", Name: "Hub Dedup"}
		cfg.Projects = []project.ProjectConfig{{ID: "existing-multi", Name: "Existing Multi", RootCommit: origRoot}}
	})
	dedupView, err := h2.AddProject(ctx, ProjectCreateRequest{
		Name:         "Different Name",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: multiClone},
	})
	tbFailIf(t, err != nil, "AddProject dedup(multi-root) failed: %v", err)
	tbFailIf(t, dedupView.Config.ID != "existing-multi" || !dedupView.Deduplicated || dedupView.DedupReason != "matched_root_commit", "unexpected dedup view: %+v", dedupView)

	idMatchView, err := h2.AddProject(ctx, ProjectCreateRequest{
		ID:           "existing-multi",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: multiClone},
	})
	tbFailIf(t, err != nil, "AddProject existing-ID(multi-root) failed: %v", err)
	tbFailIf(t, idMatchView.Config.ID != "existing-multi" || !idMatchView.Deduplicated, "unexpected existing-ID view: %+v", idMatchView)

	if _, err := h2.AddProject(ctx, ProjectCreateRequest{
		ID:           "existing-multi",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: unrelatedRepo},
	}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch for AddProject existing-ID with unrelated repo, got %v", err)
	}

	// 3. AddProject with explicit RootCommit + multi-root upstream mirror fetch.
	multiUpstream := filepath.Join(tmp, "multi-upstream.git")
	tbMust(t, os.MkdirAll(multiUpstream, 0o755))
	runHubTestGit(t, multiUpstream, "init", "--bare", "-b", "main")
	runHubTestGit(t, multiRepo, "push", multiUpstream, "refs/heads/main:refs/heads/main")
	mirrorFetch := true
	upView, err := h2.AddProject(ctx, ProjectCreateRequest{
		ID:         "upstream-multi-ok",
		RootCommit: origRoot,
		Upstream:   &project.UpstreamConfig{URL: multiUpstream, MirrorFetch: &mirrorFetch},
	})
	tbFailIf(t, err != nil, "AddProject upstream multi-root failed: %v", err)
	tbFailIf(t, upView.Config.RootCommit != origRoot, "expected preserved RootCommit=%s, got %q", origRoot, upView.Config.RootCommit)

	if _, err := h2.AddProject(ctx, ProjectCreateRequest{
		ID:         "upstream-multi-bad",
		RootCommit: unrelatedRoot,
		Upstream:   &project.UpstreamConfig{URL: multiUpstream, MirrorFetch: &mirrorFetch},
	}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch for AddProject upstream with unrelated expected root, got %v", err)
	}
}

func TestSyncProjectMirrorsFromPeerSerializesWithLockProject(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	h1, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-primary", Name: "Primary"}
	})
	h2, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-standby", Name: "Standby"}
	})
	repo := filepath.Join(tmp, "repo")
	initHubTestRepo(t, repo, "readme.txt", "v1\n")

	ctx := context.Background()
	tbMustf(t, tbDrop1(h1.AddProject(ctx, ProjectCreateRequest{
		ID:           "lock-race-proj",
		Name:         "Lock Race Proj",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: repo},
	})), "h1.AddProject failed: %v")
	tbMustf(t, tbDrop1(h2.AddProject(ctx, ProjectCreateRequest{
		ID:   "lock-race-proj",
		Name: "Lock Race Proj",
	})), "h2.AddProject failed: %v")

	const peerTok = "lock-test-tok"
	gitHandler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors: h1.Mirrors(), PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			if r.Header.Get("Authorization") != "Bearer "+peerTok {
				return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "bad token"}
			}
			return project.SmartHTTPAuth{RefNamespace: h1.ProjectRefNamespace(projectID), AllowWrite: false}, nil
		},
	})
	primarySrv := httptest.NewServer(gitHandler)
	defer primarySrv.Close()

	// Prime h2's inspect cache before holding the per-project mirror lock.
	_, err := h2.Mirrors().EnsureMirror(ctx, "lock-race-proj")
	tbFailIf(t, err != nil, "EnsureMirror failed: %v", err)
	beforeSt, err := h2.Mirrors().InspectMirror(ctx, "lock-race-proj")
	tbFailIf(t, err != nil || len(beforeSt.Nodes) != 0, "expected empty standby mirror before sync, got nodes=%d err=%v", len(beforeSt.Nodes), err)

	unlock := h2.Mirrors().LockProject("lock-race-proj")
	doneCh := make(chan struct {
		synced int
		err    error
	}, 1)
	go func() {
		synced, syncErr := h2.SyncProjectMirrorsFromPeerWithDigests(ctx, primarySrv.URL, peerTok, map[string]string{"lock-race-proj": "peer-digest-changed"}, true)
		doneCh <- struct {
			synced int
			err    error
		}{synced: synced, err: syncErr}
	}()

	// SyncProjectMirrorsFromPeerWithDigests must block while LockProject is held.
	select {
	case res := <-doneCh:
		unlock()
		t.Fatalf("expected peer mirror sync to wait for LockProject, but it finished early: synced=%d err=%v", res.synced, res.err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()

	select {
	case res := <-doneCh:
		tbFailIf(t, res.err != nil || res.synced != 1, "peer mirror sync failed after unlock: synced=%d err=%v", res.synced, res.err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for peer mirror sync after releasing LockProject")
	}

	// Inspect cache must reflect newly fetched refs after peer mirror sync.
	afterSt, err := h2.Mirrors().InspectMirror(ctx, "lock-race-proj")
	tbFailIf(t, err != nil || len(afterSt.Nodes) != 1, "expected 1 synced node in standby mirror, got nodes=%d err=%v", len(afterSt.Nodes), err)
}

func TestProjectSyncTickRecordsMissingMountError(t *testing.T) {
	t.Parallel()
	missingPath := filepath.Join(t.TempDir(), "does-not-exist-repo")
	syncEnabled := true
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:   "hub-missing-mount",
			Name: "Hub Missing Mount",
			Workspaces: []config.NodeWorkspaceConfig{{
				ID:          "missing-ws",
				Name:        "Missing WS",
				Path:        missingPath,
				ProjectID:   "missing-proj",
				SyncEnabled: &syncEnabled,
			}},
		}
		cfg.Projects = []project.ProjectConfig{{
			ID:   "missing-proj",
			Name: "Missing Project",
		}}
	})
	h.SetProjectSyncIntervals(time.Hour, time.Hour, time.Hour)

	h.projectSyncTick(context.Background())

	_, lastErr, _, _ := h.getMountRuntime("missing-proj", "hub-missing-mount", missingPath)
	tbFailIf(t, strings.TrimSpace(lastErr) == "", "expected projectSyncTick to record lastError for missing mount path %q", missingPath)
}
