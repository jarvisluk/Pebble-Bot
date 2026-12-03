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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func runHubTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=HubTest",
		"GIT_AUTHOR_EMAIL=hub@example.com",
		"GIT_COMMITTER_NAME=HubTest",
		"GIT_COMMITTER_EMAIL=hub@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initHubTestRepo(t *testing.T, dir, filename, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, dir, "add", ".")
	runHubTestGit(t, dir, "commit", "-m", "initial commit")
	return runHubTestGit(t, dir, "rev-parse", "HEAD")
}

func TestHubProjectCRUDAttachUpstreamMirrorAndOfflineInspection(t *testing.T) {
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-main", Name: "Hub Main"}
	})

	// Create an upstream bare repository simulating GitHub.
	upstreamBare := filepath.Join(tmp, "github-upstream.git")
	if err := os.MkdirAll(upstreamBare, 0o755); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, upstreamBare, "init", "--bare", "-b", "main")

	localRepo := filepath.Join(tmp, "local-repo")
	rootSHA := initHubTestRepo(t, localRepo, "app.go", "package app\n")
	runHubTestGit(t, localRepo, "remote", "add", "origin", upstreamBare)
	runHubTestGit(t, localRepo, "push", "-u", "origin", "main")

	// Create project with initial local mount: should capture origin as upstream.url without mutating origin.
	view, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID:   "pebble-demo",
		Name: "Pebble Demo",
		InitialMount: &ProjectInitialMount{
			NodeID: "local",
			Path:   localRepo,
		},
	})
	if err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}
	if view.Config.RootCommit != rootSHA {
		t.Fatalf("expected rootCommit=%s, got %q", rootSHA, view.Config.RootCommit)
	}
	if view.Config.Upstream == nil || view.Config.Upstream.URL != upstreamBare {
		t.Fatalf("expected captured upstream.url=%q, got %+v", upstreamBare, view.Config.Upstream)
	}
	if origin := runHubTestGit(t, localRepo, "remote", "get-url", "origin"); origin != upstreamBare {
		t.Fatalf("origin remote was mutated: %q", origin)
	}

	// Unrelated repo must be rejected with ErrRootCommitMismatch.
	unrelatedRepo := filepath.Join(tmp, "unrelated")
	initHubTestRepo(t, unrelatedRepo, "other.txt", "different history\n")
	if _, err := h.AttachProject(context.Background(), "pebble-demo", ProjectAttachRequest{
		NodeID: "local",
		Path:   unrelatedRepo,
	}); !errors.Is(err, project.ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch, got %v", err)
	}

	// Push an upstream-only commit directly to upstreamBare and trigger SyncProject.
	upWork := filepath.Join(tmp, "up-work")
	runHubTestGit(t, tmp, "clone", upstreamBare, upWork)
	if err := os.WriteFile(filepath.Join(upWork, "upstream.txt"), []byte("from github\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, upWork, "add", "upstream.txt")
	runHubTestGit(t, upWork, "commit", "-m", "upstream commit")
	upHead := runHubTestGit(t, upWork, "rev-parse", "HEAD")
	runHubTestGit(t, upWork, "push", "origin", "main")

	fetchUp := true
	syncResp, err := h.SyncProject(context.Background(), "pebble-demo", ProjectSyncRequest{
		FetchUpstream: &fetchUp,
		Direction:     "both",
	})
	if err != nil {
		t.Fatalf("SyncProject failed: %v", err)
	}
	if syncResp.Upstream == nil || !syncResp.Upstream.Changed {
		t.Fatalf("expected upstream mirror fetch changed=true, got %+v", syncResp.Upstream)
	}

	// Verify offline inspection (status, log, diff) works directly from Hub bare mirror.
	st, err := h.GetProjectStatus(context.Background(), "pebble-demo")
	if err != nil {
		t.Fatalf("GetProjectStatus failed: %v", err)
	}
	if st.Upstream == nil || len(st.Upstream.Branches) == 0 || st.Upstream.Branches[0].SHA != upHead {
		t.Fatalf("expected upstream branch at %s, got %+v", upHead, st.Upstream)
	}
	commits, resolvedRef, err := h.GetProjectLog(context.Background(), "pebble-demo", "refs/upstream/heads/main", 10)
	if err != nil || resolvedRef != "refs/upstream/heads/main" || len(commits) < 2 {
		t.Fatalf("GetProjectLog unexpected: ref=%q commits=%d err=%v", resolvedRef, len(commits), err)
	}
	diffRes, err := h.GetProjectDiff(context.Background(), "pebble-demo", "refs/nodes/hub-main/heads/main", "refs/upstream/heads/main", 0)
	if err != nil || len(diffRes.Files) != 1 || diffRes.Files[0].Path != "upstream.txt" {
		t.Fatalf("GetProjectDiff unexpected: res=%+v err=%v", diffRes, err)
	}

	// Verify UpdateProject updates description and RemoveProject deletes mirror cleanly.
	desc := "Updated project"
	upd, err := h.UpdateProject(context.Background(), "pebble-demo", ProjectUpdateRequest{Description: &desc})
	if err != nil || upd.Config.Description != desc {
		t.Fatalf("UpdateProject failed: upd=%+v err=%v", upd, err)
	}
	if err := h.RemoveProject(context.Background(), "pebble-demo", true); err != nil {
		t.Fatalf("RemoveProject failed: %v", err)
	}
	if h.Mirrors().MirrorExists("pebble-demo") {
		t.Fatal("expected bare mirror deleted on RemoveProject(deleteMirror=true)")
	}
}

func TestHubPeriodicUpstreamFetchAndStandbyMirrorSync(t *testing.T) {
	tmp := t.TempDir()

	// Primary hub with a 1-second upstream mirror fetch interval.
	h1, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-primary"}
	})
	h1.SetProjectSyncIntervals(50*time.Millisecond, 50*time.Millisecond, time.Hour)

	upstreamBare := filepath.Join(tmp, "upstream.git")
	_ = os.MkdirAll(upstreamBare, 0o755)
	runHubTestGit(t, upstreamBare, "init", "--bare", "-b", "main")
	seed := filepath.Join(tmp, "seed")
	initHubTestRepo(t, seed, "f.txt", "v1\n")
	runHubTestGit(t, seed, "remote", "add", "origin", upstreamBare)
	runHubTestGit(t, seed, "push", "-u", "origin", "main")

	mirrorFetch := true
	if _, err := h1.AddProject(context.Background(), ProjectCreateRequest{
		ID: "periodic-proj",
		Upstream: &project.UpstreamConfig{
			URL:         upstreamBare,
			MirrorFetch: &mirrorFetch,
			IntervalSec: 1,
		},
	}); err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}

	// Push v2 directly to upstream; background loop on h1 should fetch it automatically into refs/upstream/*.
	if err := os.WriteFile(filepath.Join(seed, "f.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, seed, "add", "f.txt")
	runHubTestGit(t, seed, "commit", "-m", "v2")
	v2SHA := runHubTestGit(t, seed, "rev-parse", "HEAD")
	runHubTestGit(t, seed, "push", "origin", "main")

	waitForHubCondition(t, 5*time.Second, func() bool {
		st, err := h1.GetProjectStatus(context.Background(), "periodic-proj")
		return err == nil && st.Upstream != nil && len(st.Upstream.Branches) > 0 && st.Upstream.Branches[0].SHA == v2SHA
	}, "periodic upstream mirror fetch")

	// Standby Hub mirrors bare repo from primary over Smart HTTP with ephemeral Bearer token.
	const peerTok = "standby-secret-token"
	gitHandler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h1.Mirrors(),
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			if r.Header.Get("Authorization") != "Bearer "+peerTok {
				return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "bad token"}
			}
			return project.SmartHTTPAuth{RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	primarySrv := httptest.NewServer(gitHandler)
	defer primarySrv.Close()

	h2, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-standby"}
	})
	if _, err := h2.AddProject(context.Background(), ProjectCreateRequest{ID: "periodic-proj"}); err != nil {
		t.Fatalf("h2.AddProject failed: %v", err)
	}
	synced, err := h2.SyncProjectMirrorsFromPeer(context.Background(), primarySrv.URL, peerTok)
	if err != nil || synced != 1 {
		t.Fatalf("SyncProjectMirrorsFromPeer failed: synced=%d err=%v", synced, err)
	}
	st2, err := h2.GetProjectStatus(context.Background(), "periodic-proj")
	if err != nil || st2.Upstream == nil || len(st2.Upstream.Branches) == 0 || st2.Upstream.Branches[0].SHA != v2SHA {
		t.Fatalf("expected standby mirror to have v2SHA=%s, got %+v", v2SHA, st2)
	}
	// Verify peerTok was never written into standby bare mirror config.
	mirrorPath, _ := h2.Mirrors().MirrorPath("periodic-proj")
	mirrorCfg, _ := os.ReadFile(filepath.Join(mirrorPath, "config"))
	if strings.Contains(string(mirrorCfg), peerTok) {
		t.Fatal("standby peer token leaked into bare mirror git config")
	}
}

func TestSpawnTaskAndRippleWithProjectAndFromRef(t *testing.T) {
	tmp := t.TempDir()

	var gotEnvProjectID string
	var gotWorkdirContent string
	fakeH := &taskTestHarness{
		kind: "projfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotEnvProjectID = opts.ExtraEnv["PEBBLE_PROJECT_ID"]
			b, err := os.ReadFile(filepath.Join(opts.Bot.Workspace, "feature.txt"))
			if err == nil {
				gotWorkdirContent = strings.TrimSpace(string(b))
			}
			// Make a commit inside the isolated worktree so post-task sync pushes it back to the relay!
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "task-out.txt"), []byte("created by task\n"), 0o644); err != nil {
				return nil, err
			}
			runHubTestGit(t, opts.Bot.Workspace, "add", "task-out.txt")
			runHubTestGit(t, opts.Bot.Workspace, "commit", "-m", "task worktree commit")
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-proj", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-host"}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	// Seed shared base commit in local Hub repo and peer node repo.
	hubRepo := filepath.Join(tmp, "hub-checkout")
	initHubTestRepo(t, hubRepo, "base.txt", "base\n")

	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{
		ID: "sync-proj",
		InitialMount: &ProjectInitialMount{
			NodeID: "local",
			Path:   hubRepo,
		},
	}); err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}

	// Simulate remote peer node "macbook" cloning hubRepo, creating feat/cross-node branch,
	// and connecting over WS + Smart HTTP so SpawnTask triggers pre-push from macbook!
	peerRepo := filepath.Join(tmp, "macbook-checkout")
	runHubTestGit(t, tmp, "clone", hubRepo, peerRepo)
	runHubTestGit(t, peerRepo, "checkout", "-b", "feat/cross-node")
	if err := os.WriteFile(filepath.Join(peerRepo, "feature.txt"), []byte("from-macbook\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runHubTestGit(t, peerRepo, "add", "feature.txt")
	runHubTestGit(t, peerRepo, "commit", "-m", "macbook feature commit")
	macFeatureSHA := runHubTestGit(t, peerRepo, "rev-parse", "HEAD")

	// Serve both /api/nodes/ws and /api/git/ for macbook Agent.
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
		Workspaces: []node.NodeWorkspace{
			{ID: "ws-mac", Name: "sync-proj", Path: peerRepo, IsGit: true, ProjectID: "sync-proj"},
		},
		Enabled: true,
	})
	defer peerAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("macbook")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "macbook connected with bound workspace")

	// Spawn a worktree task on Hub referencing macbook/feat/cross-node via --project + --from-ref!
	// Note: macbook has NOT pushed feat/cross-node yet; SpawnTask should pre-push macbook,
	// fetch onto hubRepo, and start the worktree at macFeatureSHA!
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		Prompt:    "build on macbook feature",
		ProjectID: "sync-proj",
		FromRef:   "macbook/feat/cross-node",
		Isolation: state.TaskIsolationWorktree,
	})
	if err != nil {
		t.Fatalf("SpawnTask with ProjectID+FromRef failed: %v", err)
	}
	expectedBaseRef := "refs/pebble/base/" + task.ID
	if task.BaseRef != expectedBaseRef {
		t.Fatalf("expected task.BaseRef=%s, got %q", expectedBaseRef, task.BaseRef)
	}
	baseSHA := runHubTestGit(t, hubRepo, "rev-parse", "--verify", task.BaseRef)
	if baseSHA != macFeatureSHA {
		t.Fatalf("expected base ref %s to resolve to %s, got %q", task.BaseRef, macFeatureSHA, baseSHA)
	}

	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "task completion")

	if gotEnvProjectID != "sync-proj" {
		t.Fatalf("expected PEBBLE_PROJECT_ID=sync-proj, got %q", gotEnvProjectID)
	}
	if gotWorkdirContent != "from-macbook" {
		t.Fatalf("expected worktree seeded from macbook feature branch, got %q", gotWorkdirContent)
	}

	// Verify post-task best-effort push synced the new task worktree branch to the Hub mirror!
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
	}, "post-task sync push of worktree branch to mirror")

	// Also verify Ripple AddRippleMembers forwards ProjectID and FromRef.
	rip, err := h.CreateRipple(context.Background(), RippleCreateRequest{
		BotID: h.cfg.Bots[0].ID,
		Goal:  "verify ripple project ref",
	})
	if err != nil {
		t.Fatalf("CreateRipple failed: %v", err)
	}
	members, err := h.AddRippleMembers(context.Background(), rip.ID, RippleAddMembersRequest{
		Alias:     "worker",
		Brief:     "work on feature",
		ProjectID: "sync-proj",
		FromRef:   "refs/nodes/macbook/heads/feat/cross-node",
		Isolation: state.TaskIsolationWorktree,
	})
	if err != nil || len(members) != 1 {
		t.Fatalf("AddRippleMembers failed: err=%v members=%d", err, len(members))
	}
	expectedMemberBaseRef := "refs/pebble/base/" + members[0].ID
	if members[0].BaseRef != expectedMemberBaseRef {
		t.Fatalf("expected ripple member BaseRef=%s, got %q", expectedMemberBaseRef, members[0].BaseRef)
	}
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
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRemoteTaskReceivesPebbleProjectIDAndHubHardening(t *testing.T) {
	tmp := t.TempDir()
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-hardening"}
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})

	// 1. SyncProjectMirrorsFromPeer rejects non-HTTP(S) URLs, credentials, and query strings.
	for _, badURL := range []string{
		"file:///tmp/repo.git",
		"/tmp/local/repo.git",
		"ssh://git@example.com/repo.git",
		"https://user:pass@example.com",
		"https://example.com?foo=bar",
	} {
		if _, err := h.SyncProjectMirrorsFromPeer(context.Background(), badURL, "tok"); err == nil {
			t.Fatalf("expected SyncProjectMirrorsFromPeer to reject %q", badURL)
		}
	}

	// 2. AttachProject and CheckoutProject reject ".." traversal segments on Hub-local paths.
	if _, err := h.AddProject(context.Background(), ProjectCreateRequest{ID: "trav-proj"}); err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}
	if _, err := h.AttachProject(context.Background(), "trav-proj", ProjectAttachRequest{
		NodeID: "local",
		Path:   filepath.Join(tmp, "a", "..", "b"),
	}); err == nil {
		// Note: filepath.Join cleans ".."; test literal raw ".." segment directly.
	}
	if _, err := h.AttachProject(context.Background(), "trav-proj", ProjectAttachRequest{
		NodeID: "local",
		Path:   tmp + "/a/../b",
	}); err == nil {
		t.Fatal("expected AttachProject to reject '..' traversal segment")
	}
	if _, err := h.CheckoutProject(context.Background(), "trav-proj", ProjectCheckoutRequest{
		NodeID:    "local",
		TargetDir: tmp + "/x/../y",
	}); err == nil {
		t.Fatal("expected CheckoutProject to reject '..' traversal segment")
	}

	// 3. Remote agent task with ProjectID receives PEBBLE_PROJECT_ID in ExtraEnv.
	remoteRepo := filepath.Join(tmp, "remote-proj")
	initHubTestRepo(t, remoteRepo, "r.txt", "remote\n")

	var gotProjectID string
	remoteH := &taskTestHarness{
		kind: "remotefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotProjectID = opts.ExtraEnv["PEBBLE_PROJECT_ID"]
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rs1", Text: "remote-done"}, nil
		},
	}
	remoteReg := harness.NewRegistry()
	remoteReg.Register(remoteH)

	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h.Mirrors(),
		PathPrefix: "/api/git/",
	})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:          "remote-exec",
		BaseURL:         wsSrv.URL,
		Permissions:     []string{node.PermFiles, node.PermAgent},
		HarnessRegistry: remoteReg,
		Workspaces: []node.NodeWorkspace{
			{ID: "ws-rem", Name: "trav-proj", Path: remoteRepo, IsGit: true, ProjectID: "trav-proj"},
		},
		Enabled: true,
	})
	defer remoteAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-exec")
		return ok && info.Connected && len(info.Workspaces) == 1
	}, "remote-exec connected")

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		DeviceID:  "remote-exec",
		Harness:   "remotefake",
		ProjectID: "trav-proj",
		Prompt:    "check remote PEBBLE_PROJECT_ID",
	})
	if err != nil {
		t.Fatalf("SpawnTask on remote node failed: %v", err)
	}
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "remote task completion")

	if gotProjectID != "trav-proj" {
		t.Fatalf("expected remote task PEBBLE_PROJECT_ID=%q, got %q", "trav-proj", gotProjectID)
	}
}
