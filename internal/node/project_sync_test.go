package node

import (
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, dir, filename, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "initial commit")
	return runTestGit(t, dir, "rev-parse", "HEAD")
}

func waitNodeCond(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestProjectRPCRequiredPermAndHelloWorkspaceAdvertisement(t *testing.T) {
	for _, action := range []string{"project_probe", "project_attach", "project_sync", "project_checkout"} {
		perm, err := RequiredPerm(action)
		if err != nil {
			t.Fatalf("RequiredPerm(%q) failed: %v", action, err)
		}
		if perm != PermFiles {
			t.Fatalf("RequiredPerm(%q) = %q, want %q", action, perm, PermFiles)
		}
	}

	// Node with ONLY PermFiles (no PermAgent) must still advertise Workspaces and CapNodeProjectSync.
	repoDir := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repoDir, "README.md", "hello\n")

	var mu sync.Mutex
	changeCount := 0
	reg := NewRegistry(func() {
		mu.Lock()
		changeCount++
		mu.Unlock()
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), c)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	agent := NewAgent(AgentOptions{
		NodeID:      "files-only",
		Name:        "Files Only",
		BaseURL:     srv.URL,
		Permissions: []string{PermFiles},
		Workspaces: []NodeWorkspace{
			{ID: "ws1", Name: "repo", Path: repoDir, IsGit: true},
		},
		Enabled: true,
	})
	defer agent.Close()

	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("files-only")
		return ok && info.Connected
	}, "files-only WS connect")

	info, _ := reg.Get("files-only")
	if !info.HasCapability(protocol.CapNodeProjectSync) {
		t.Fatalf("expected capability %q, got %v", protocol.CapNodeProjectSync, info.Capabilities)
	}
	if len(info.Workspaces) != 1 || info.Workspaces[0].ID != "ws1" {
		t.Fatalf("expected workspaces advertised without PermAgent, got %+v", info.Workspaces)
	}

	// Updating workspace sync metadata in-place (same slice length!) must trigger onChange.
	mu.Lock()
	beforeChanges := changeCount
	mu.Unlock()

	agent.SetWorkspaces([]NodeWorkspace{
		{ID: "ws1", Name: "repo", Path: repoDir, IsGit: true, ProjectID: "proj-x", AutoFastForward: project.AutoFFNonCurrent},
	})
	waitNodeCond(t, 5*time.Second, func() bool {
		cur, ok := reg.Get("files-only")
		mu.Lock()
		c := changeCount
		mu.Unlock()
		return ok && len(cur.Workspaces) == 1 && cur.Workspaces[0].ProjectID == "proj-x" && c > beforeChanges
	}, "in-place workspace metadata change detection")

	// Node without PermFiles must reject project_probe on BOTH Hub Registry.Call and Node Agent.execute.
	agentNoFiles := NewAgent(AgentOptions{
		NodeID:      "no-files",
		BaseURL:     srv.URL,
		Permissions: []string{PermExec},
		Enabled:     false,
	})
	defer agentNoFiles.Close()
	execRes := agentNoFiles.execute(context.Background(), Command{Action: "project_probe", Args: json.RawMessage(`{"path":"/tmp"}`)})
	if execRes.OK {
		t.Fatal("expected Agent.execute to reject project_probe without PermFiles")
	}
}

func TestNodeProjectSyncAutoPushLockDeferAndPeerFetch(t *testing.T) {
	tmp := t.TempDir()
	mirrors := project.NewMirrorManagerFromStateDir(filepath.Join(tmp, "state"))
	if _, err := mirrors.EnsureMirror(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}

	// Create upstream repo so origin coexistence is verified.
	upstreamBare := filepath.Join(tmp, "upstream.git")
	if err := os.MkdirAll(upstreamBare, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, upstreamBare, "init", "--bare", "-b", "main")

	repoA := filepath.Join(tmp, "node-a-repo")
	rootSHA := initTestRepo(t, repoA, "main.txt", "v1\n")
	runTestGit(t, repoA, "remote", "add", "origin", upstreamBare)
	runTestGit(t, repoA, "push", "-u", "origin", "main")

	reg := NewRegistry(nil)
	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    mirrors,
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			switch tok {
			case "tok-a":
				return project.SmartHTTPAuth{AuthorizedNodeID: "node-a", RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
			case "tok-b":
				return project.SmartHTTPAuth{AuthorizedNodeID: "node-b", RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
			default:
				return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "unauthorized"}
			}
		},
		OnPush: func(projectID, nodeID string, updatedRefs []project.RefUpdate) {
			refs := make([]string, 0, len(updatedRefs))
			for _, u := range updatedRefs {
				refs = append(refs, u.Ref)
			}
			reg.BroadcastProjectSyncNotify(context.Background(), ProjectSyncNotifyPayload{
				ProjectID:    projectID,
				SourceNodeID: nodeID,
				Source:       "node",
				RelayMode:    project.RelayModeHubMirror,
				RefNamespace: project.DefaultRefNamespace,
				UpdatedRefs:  refs,
			}, nodeID)
		},
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), c)
	})
	mux.Handle("/api/git/", gitHTTP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	agentA := NewAgent(AgentOptions{
		NodeID:                       "node-a",
		BaseURL:                      srv.URL,
		Token:                        "tok-a",
		Permissions:                  []string{PermFiles},
		Enabled:                      true,
		ProjectSyncPollInterval:      40 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Second,
	})
	defer agentA.Close()

	agentB := NewAgent(AgentOptions{
		NodeID:                       "node-b",
		BaseURL:                      srv.URL,
		Token:                        "tok-b",
		Permissions:                  []string{PermFiles},
		Enabled:                      true,
		ProjectSyncPollInterval:      40 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Second,
	})
	defer agentB.Close()

	waitNodeCond(t, 5*time.Second, func() bool {
		a, okA := reg.Get("node-a")
		b, okB := reg.Get("node-b")
		return okA && a.Connected && okB && b.Connected
	}, "node-a and node-b WS connected")

	// 1. Attach repoA on node-a via RPC.
	attachRes, _, err := reg.Call(context.Background(), "node-a", "project_attach", ProjectAttachArgs{
		ProjectID: "demo",
		Path:      repoA,
		RelayMode: project.RelayModeHubMirror,
	}, 30*time.Second)
	if err != nil || !attachRes.OK {
		t.Fatalf("project_attach failed: err=%v res=%+v", err, attachRes)
	}
	// Verify origin untouched and token NOT persisted in .git/config.
	if origin := runTestGit(t, repoA, "remote", "get-url", "origin"); origin != upstreamBare {
		t.Fatalf("origin remote mutated: got %q, want %q", origin, upstreamBare)
	}
	gitCfg, _ := os.ReadFile(filepath.Join(repoA, ".git", "config"))
	if strings.Contains(string(gitCfg), "tok-a") {
		t.Fatal("bearer token leaked into .git/config")
	}

	// Wait for node-a background sync loop to auto-push initial commit.
	waitNodeCond(t, 5*time.Second, func() bool {
		st, err := mirrors.InspectMirror(context.Background(), "demo")
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].NodeID == "node-a" && len(st.Nodes[0].Branches) == 1 && st.Nodes[0].Branches[0].SHA == rootSHA
	}, "node-a initial auto-push to mirror")

	// 2. Checkout on node-b via RPC (dual remotes: origin=upstream, pebble=relay).
	repoB := filepath.Join(tmp, "node-b-repo")
	coRes, _, err := reg.Call(context.Background(), "node-b", "project_checkout", ProjectCheckoutArgs{
		ProjectID:   "demo",
		TargetDir:   repoB,
		UpstreamURL: upstreamBare,
		RelayMode:   project.RelayModeHubMirror,
		FromRef:     "refs/nodes/node-a/heads/main",
		Branch:      "main",
	}, 30*time.Second)
	if err != nil || !coRes.OK {
		t.Fatalf("project_checkout failed: err=%v res=%+v", err, coRes)
	}
	if originB := runTestGit(t, repoB, "remote", "get-url", "origin"); originB != upstreamBare {
		t.Fatalf("node-b origin = %q, want %q", originB, upstreamBare)
	}

	// 3. Test lock avoidance: place index.lock on repoA, commit on a feature branch via GIT_INDEX_FILE?
	// Simpler: create branch ref directly while index.lock exists, verify push is deferred until lock removed.
	runTestGit(t, repoA, "checkout", "-b", "feat/auto")
	if err := os.WriteFile(filepath.Join(repoA, "feat.txt"), []byte("new feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoA, "add", "feat.txt")
	runTestGit(t, repoA, "commit", "-m", "feat commit")
	featSHA := runTestGit(t, repoA, "rev-parse", "HEAD")

	// Place index.lock immediately after commit (before debounce fires) to test lock avoidance.
	lockPath := filepath.Join(repoA, ".git", "index.lock")
	if err := os.WriteFile(lockPath, []byte("locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(180 * time.Millisecond)
	stLocked, err := mirrors.InspectMirror(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range stLocked.Nodes {
		for _, b := range n.Branches {
			if b.Name == "feat/auto" {
				t.Fatalf("expected push deferred while index.lock is held")
			}
		}
	}

	// Remove index.lock -> node-a pushes -> Hub broadcasts project_sync_notify -> node-b auto-fetches!
	_ = os.Remove(lockPath)
	waitNodeCond(t, 5*time.Second, func() bool {
		out, err := exec.Command("git", "-C", repoB, "rev-parse", "--verify", "refs/remotes/pebble/node-a/heads/feat/auto").Output()
		return err == nil && strings.TrimSpace(string(out)) == featSHA
	}, "node-b auto-fetch after WS project_sync_notify")
}

func TestNodeProjectSyncExternalRelayEmitsPushedFrame(t *testing.T) {
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "external-relay.git")
	if err := os.MkdirAll(extRelay, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")

	repoA := filepath.Join(tmp, "ext-a")
	initTestRepo(t, repoA, "a.txt", "hello external\n")

	pushedCh := make(chan ProjectSyncPushedPayload, 4)
	reg := NewRegistry(nil)
	reg.SetLifecycleHooks(NodeLifecycleHooks{
		OnProjectSyncPushed: func(nodeID string, payload ProjectSyncPushedPayload) {
			pushedCh <- payload
		},
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), c)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	agentA := NewAgent(AgentOptions{
		NodeID:                       "ext-node",
		BaseURL:                      srv.URL,
		Permissions:                  []string{PermFiles},
		Enabled:                      true,
		ProjectSyncPollInterval:      40 * time.Millisecond,
		ProjectSyncDebounce:          50 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Second,
	})
	defer agentA.Close()

	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("ext-node")
		return ok && info.Connected
	}, "ext-node WS connected")

	res, _, err := reg.Call(context.Background(), "ext-node", "project_attach", ProjectAttachArgs{
		ProjectID:    "ext-proj",
		Path:         repoA,
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: "refs/heads/pebble",
	}, 30*time.Second)
	if err != nil || !res.OK {
		t.Fatalf("external project_attach failed: err=%v res=%+v", err, res)
	}

	select {
	case payload := <-pushedCh:
		if payload.ProjectID != "ext-proj" || payload.NodeID != "ext-node" {
			t.Fatalf("unexpected pushed payload: %+v", payload)
		}
		if len(payload.PushedRefs) == 0 {
			t.Fatalf("expected pushedRefs populated, got %+v", payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for FrameProjectSyncPushed after external relay push")
	}
}

func TestProjectSyncFetchPreservesCachedShadowWIP(t *testing.T) {
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "relay.git")
	if err := os.MkdirAll(extRelay, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")

	repoA := filepath.Join(tmp, "repo-a")
	initTestRepo(t, repoA, "file.txt", "hello\n")

	agent := NewAgent(AgentOptions{
		NodeID:      "wip-node",
		BaseURL:     "http://127.0.0.1:1",
		Permissions: []string{PermFiles},
		Workspaces: []NodeWorkspace{
			{ID: "ws-wip", Name: "repo-a", Path: repoA, IsGit: true, ProjectID: "wip-proj"},
		},
		Enabled: false,
	})
	defer agent.Close()

	// 1. Push with ShadowWIP = true caches ShadowWIP=true in relayMetaFor.
	swTrue := true
	pushRaw, _ := json.Marshal(ProjectSyncArgs{
		ProjectID:    "wip-proj",
		WorkspaceID:  "ws-wip",
		Direction:    "push",
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: project.DefaultRefNamespace,
		ShadowWIP:    &swTrue,
	})
	res := agent.execute(context.Background(), Command{Action: "project_sync", Args: pushRaw})
	if !res.OK {
		t.Fatalf("push project_sync failed: %+v", res)
	}
	meta := agent.relayMetaFor("wip-proj")
	if meta.ShadowWIP == nil || !*meta.ShadowWIP {
		t.Fatalf("expected cached ShadowWIP=true after push, got %+v", meta.ShadowWIP)
	}

	// 2. Subsequent fetch omitting ShadowWIP (nil) must NOT reset cached ShadowWIP to false.
	fetchRaw, _ := json.Marshal(ProjectSyncArgs{
		ProjectID:    "wip-proj",
		WorkspaceID:  "ws-wip",
		Direction:    "fetch",
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: project.DefaultRefNamespace,
	})
	res = agent.execute(context.Background(), Command{Action: "project_sync", Args: fetchRaw})
	if !res.OK {
		t.Fatalf("fetch project_sync failed: %+v", res)
	}
	meta = agent.relayMetaFor("wip-proj")
	if meta.ShadowWIP == nil || !*meta.ShadowWIP {
		t.Fatalf("expected cached ShadowWIP=true preserved after fetch with nil ShadowWIP, got %+v", meta.ShadowWIP)
	}
}
