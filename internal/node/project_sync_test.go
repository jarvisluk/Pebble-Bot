package node

import (
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func runTestGitWithEnv(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Tester", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Tester", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	tbFailIf(t, err != nil, "git %v in %s failed: %v\n%s", args, dir, err, string(out))
	return strings.TrimSpace(string(out))
}
func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return runTestGitWithEnv(t, dir, nil, args...)
}
func initTestRepo(t *testing.T, dir, filename, content string) string {
	t.Helper()
	tbMust(t, os.MkdirAll(dir, 0o755))
	runTestGit(t, dir, "init", "-b", "main")
	tbMust(t, os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o644))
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
	t.Parallel()
	for _, action := range []string{"project_probe", "project_attach", "project_sync", "project_checkout"} {
		perm, err := RequiredPerm(action)
		tbFailIf(t, err != nil, "RequiredPerm(%q) failed: %v", action, err)
		tbFailIf(t, perm != PermFiles, "RequiredPerm(%q) = %q, want %q", action, perm, PermFiles)
	}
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
	agent := NewAgent(AgentOptions{NodeID: "files-only", Name: "Files Only", BaseURL: srv.URL, Permissions: []string{PermFiles}, Workspaces: []NodeWorkspace{{ID: "ws1", Name: "repo", Path: repoDir, IsGit: true}}, Enabled: true})
	defer agent.Close()
	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("files-only")
		return ok && info.Connected
	}, "files-only WS connect")
	info, _ := reg.Get("files-only")
	tbLazyF(t, !info.HasCapability(protocol.CapNodeProjectSync), "expected capability %q, got %v", func() []any { return []any{protocol.CapNodeProjectSync, info.Capabilities} })
	tbLazyF(t, len(info.Workspaces) != 1 || info.Workspaces[0].ID != "ws1", "expected workspaces advertised without PermAgent, got %+v", func() []any { return []any{info.Workspaces} })
	mu.Lock()
	beforeChanges := changeCount
	mu.Unlock()
	agent.SetWorkspaces([]NodeWorkspace{{ID: "ws1", Name: "repo", Path: repoDir, IsGit: true, ProjectID: "proj-x", AutoFastForward: project.AutoFFNonCurrent}})
	waitNodeCond(t, 5*time.Second, func() bool {
		cur, ok := reg.Get("files-only")
		mu.Lock()
		c := changeCount
		mu.Unlock()
		return ok && len(cur.Workspaces) == 1 && cur.Workspaces[0].ProjectID == "proj-x" && c > beforeChanges
	},
		"in-place workspace metadata change detection",
	)
	agentNoFiles := NewAgent(AgentOptions{NodeID: "no-files", BaseURL: srv.URL, Permissions: []string{PermExec}, Enabled: false})
	defer agentNoFiles.Close()
	execRes := agentNoFiles.execute(context.Background(), Command{Action: "project_probe", Args: json.RawMessage(`{"path":"/tmp"}`)})
	tbFailNowIf(t, execRes.OK, "expected Agent.execute to reject project_probe without PermFiles")
}
func TestNodeProjectSyncAutoPushLockDeferAndPeerFetch(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	mirrors := project.NewMirrorManagerFromStateDir(filepath.Join(tmp, "state"))
	tbMust(t, tbDrop1(mirrors.EnsureMirror(context.Background(), "demo")))
	upstreamBare := filepath.Join(tmp, "upstream.git")
	tbMust(t, os.MkdirAll(upstreamBare, 0o755))
	runTestGit(t, upstreamBare, "init", "--bare", "-b", "main")
	repoA := filepath.Join(tmp, "node-a-repo")
	rootSHA := initTestRepo(t, repoA, "main.txt", "v1\n")
	runTestGit(t, repoA, "remote", "add", "origin", upstreamBare)
	runTestGit(t, repoA, "push", "-u", "origin", "main")
	reg := NewRegistry(nil)
	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors: mirrors, PathPrefix: "/api/git/",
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
			reg.BroadcastProjectSyncNotify(context.Background(), ProjectSyncNotifyPayload{ProjectID: projectID, SourceNodeID: nodeID, Source: "node", RelayMode: project.RelayModeHubMirror, RefNamespace: project.DefaultRefNamespace, UpdatedRefs: refs}, nodeID)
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
	agentA := NewAgent(AgentOptions{NodeID: "node-a", BaseURL: srv.URL, Token: "tok-a", Permissions: []string{PermFiles}, Enabled: true, ProjectSyncPollInterval: 40 * time.Millisecond, ProjectSyncDebounce: 60 * time.Millisecond, ProjectSyncReconcileInterval: 10 * time.Second})
	defer agentA.Close()
	agentB := NewAgent(AgentOptions{NodeID: "node-b", BaseURL: srv.URL, Token: "tok-b", Permissions: []string{PermFiles}, Enabled: true, ProjectSyncPollInterval: 40 * time.Millisecond, ProjectSyncDebounce: 60 * time.Millisecond, ProjectSyncReconcileInterval: 10 * time.Second})
	defer agentB.Close()
	waitNodeCond(t, 5*time.Second, func() bool {
		a, okA := reg.Get("node-a")
		b, okB := reg.Get("node-b")
		return okA && a.Connected && okB && b.Connected
	}, "node-a and node-b WS connected")
	attachRes, _, err := reg.Call(context.Background(), "node-a", "project_attach", ProjectAttachArgs{ProjectID: "demo", Path: repoA, RelayMode: project.RelayModeHubMirror}, 30*time.Second)
	tbFailIf(t, err != nil || !attachRes.OK, "project_attach failed: err=%v res=%+v", err, attachRes)
	if origin := runTestGit(t, repoA, "remote", "get-url", "origin"); origin != upstreamBare {
		t.Fatalf("origin remote mutated: got %q, want %q", origin, upstreamBare)
	}
	gitCfg, _ := os.ReadFile(filepath.Join(repoA, ".git", "config"))
	tbFailNowIf(t, strings.Contains(string(gitCfg), "tok-a"), "bearer token leaked into .git/config")
	waitNodeCond(t, 5*time.Second, func() bool {
		st, err := mirrors.InspectMirror(context.Background(), "demo")
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].NodeID == "node-a" && len(st.Nodes[0].Branches) == 1 && st.Nodes[0].Branches[0].SHA == rootSHA
	}, "node-a initial auto-push to mirror")
	repoB := filepath.Join(tmp, "node-b-repo")
	coRes, _, err := reg.Call(context.Background(), "node-b", "project_checkout", ProjectCheckoutArgs{ProjectID: "demo", TargetDir: repoB, UpstreamURL: upstreamBare, RelayMode: project.RelayModeHubMirror, FromRef: "refs/nodes/node-a/heads/main", Branch: "main"}, 30*time.Second)
	tbFailIf(t, err != nil || !coRes.OK, "project_checkout failed: err=%v res=%+v", err, coRes)
	if originB := runTestGit(t, repoB, "remote", "get-url", "origin"); originB != upstreamBare {
		t.Fatalf("node-b origin = %q, want %q", originB, upstreamBare)
	}
	lockPath := filepath.Join(repoA, ".git", "index.lock")
	tbMust(t, os.WriteFile(lockPath, []byte("locked"), 0o600))
	tmpIdx := filepath.Join(tmp, "feat-auto.idx")
	idxEnv := []string{"GIT_INDEX_FILE=" + tmpIdx}
	runTestGitWithEnv(t, repoA, idxEnv, "checkout", "-b", "feat/auto")
	tbMust(t, os.WriteFile(filepath.Join(repoA, "feat.txt"), []byte("new feature\n"), 0o644))
	runTestGitWithEnv(t, repoA, idxEnv, "add", "feat.txt")
	runTestGitWithEnv(t, repoA, idxEnv, "commit", "-m", "feat commit")
	featSHA := runTestGit(t, repoA, "rev-parse", "HEAD")
	time.Sleep(180 * time.Millisecond)
	stLocked, err := mirrors.InspectMirror(context.Background(), "demo")
	tbMust(t, err)
	for _, n := range stLocked.Nodes {
		for _, b := range n.Branches {
			tbFailIf(t, b.Name == "feat/auto", "expected push deferred while index.lock is held")
		}
	}
	_ = os.Remove(lockPath)
	waitNodeCond(t, 5*time.Second, func() bool {
		out, err := exec.Command("git", "-C", repoB, "rev-parse", "--verify", "refs/remotes/pebble/node-a/heads/feat/auto").Output()
		return err == nil && strings.TrimSpace(string(out)) == featSHA
	}, "node-b auto-fetch after WS project_sync_notify")
}
func TestNodeProjectSyncExternalRelayEmitsPushedFrame(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "external-relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")
	repoA := filepath.Join(tmp, "ext-a")
	initTestRepo(t, repoA, "a.txt", "hello external\n")
	pushedCh, reg := make(chan ProjectSyncPushedPayload, 4), NewRegistry(nil)
	reg.SetLifecycleHooks(NodeLifecycleHooks{OnProjectSyncPushed: func(nodeID string, payload ProjectSyncPushedPayload) { pushedCh <- payload }})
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
	agentA := NewAgent(AgentOptions{NodeID: "ext-node", BaseURL: srv.URL, Permissions: []string{PermFiles}, Enabled: true, ProjectSyncPollInterval: 40 * time.Millisecond, ProjectSyncDebounce: 50 * time.Millisecond, ProjectSyncReconcileInterval: 10 * time.Second})
	defer agentA.Close()
	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("ext-node")
		return ok && info.Connected
	}, "ext-node WS connected")
	res, _, err := reg.Call(context.Background(), "ext-node", "project_attach", ProjectAttachArgs{ProjectID: "ext-proj", Path: repoA, RelayMode: project.RelayModeExternal, RelayURL: extRelay, RefNamespace: "refs/heads/pebble"}, 30*time.Second)
	tbFailIf(t, err != nil || !res.OK, "external project_attach failed: err=%v res=%+v", err, res)
	select {
	case payload := <-pushedCh:
		tbFailIf(t, payload.ProjectID != "ext-proj" || payload.NodeID != "ext-node", "unexpected pushed payload: %+v", payload)
		tbFailIf(t, len(payload.PushedRefs) == 0, "expected pushedRefs populated, got %+v", payload)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for FrameProjectSyncPushed after external relay push")
	}
}
func TestProjectSyncFetchPreservesCachedShadowWIP(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")
	repoA := filepath.Join(tmp, "repo-a")
	initTestRepo(t, repoA, "file.txt", "hello\n")
	agent := NewAgent(AgentOptions{NodeID: "wip-node", BaseURL: "http://127.0.0.1:1", Permissions: []string{PermFiles}, Workspaces: []NodeWorkspace{{ID: "ws-wip", Name: "repo-a", Path: repoA, IsGit: true, ProjectID: "wip-proj"}}, Enabled: false})
	defer agent.Close()
	swTrue := true
	pushRaw, _ := json.Marshal(ProjectSyncArgs{ProjectID: "wip-proj", WorkspaceID: "ws-wip", Direction: "push", RelayMode: project.RelayModeExternal, RelayURL: extRelay, RefNamespace: project.DefaultRefNamespace, ShadowWIP: &swTrue})
	res := agent.execute(context.Background(), Command{Action: "project_sync", Args: pushRaw})
	tbFailIf(t, !res.OK, "push project_sync failed: %+v", res)
	meta := agent.relayMetaFor("wip-proj")
	tbFailIf(t, meta.ShadowWIP == nil || !*meta.ShadowWIP, "expected cached ShadowWIP=true after push, got %+v", meta.ShadowWIP)
	fetchRaw, _ := json.Marshal(ProjectSyncArgs{ProjectID: "wip-proj", WorkspaceID: "ws-wip", Direction: "fetch", RelayMode: project.RelayModeExternal, RelayURL: extRelay, RefNamespace: project.DefaultRefNamespace})
	res = agent.execute(context.Background(), Command{Action: "project_sync", Args: fetchRaw})
	tbFailIf(t, !res.OK, "fetch project_sync failed: %+v", res)
	meta = agent.relayMetaFor("wip-proj")
	tbFailIf(t, meta.ShadowWIP == nil || !*meta.ShadowWIP, "expected cached ShadowWIP=true preserved after fetch with nil ShadowWIP, got %+v", meta.ShadowWIP)
}
func TestNodeRelayMetaEffectiveAutoFastForwardDefaultsToCleanCurrent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"", project.AutoFFCleanCurrent},
		{"  ", project.AutoFFCleanCurrent},
		{"unknown", project.AutoFFCleanCurrent},
		{project.AutoFFOff, project.AutoFFOff},
		{project.AutoFFNonCurrent, project.AutoFFNonCurrent},
		{project.AutoFFCleanCurrent, project.AutoFFCleanCurrent},
	}
	for _, tc := range cases {
		m := nodeProjectRelayMeta{AutoFastForward: tc.in}
		if got := m.effectiveAutoFastForward(); got != tc.want {
			t.Fatalf("effectiveAutoFastForward(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func findWorkspaceDiag(diags []WorkspaceSyncDiagnostic, projectID, dir string) (WorkspaceSyncDiagnostic, bool) {
	want := canonicalNodePath(dir)
	for _, d := range diags {
		if d.ProjectID == projectID && canonicalNodePath(d.Path) == want {
			return d, true
		}
	}
	return WorkspaceSyncDiagnostic{}, false
}

func TestProjectSyncFastWIPChangeDetectionWithoutReconcile(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "wip-relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")
	repoA := filepath.Join(tmp, "repo-a")
	initTestRepo(t, repoA, "main.txt", "v1\n")

	swTrue := true
	agent := NewAgent(AgentOptions{
		NodeID:                       "wip-fast",
		BaseURL:                      "http://127.0.0.1:1",
		Permissions:                  []string{PermFiles},
		Workspaces:                   []NodeWorkspace{{ID: "ws-wip", Name: "repo-a", Path: repoA, IsGit: true, ProjectID: "wip-fast-proj", ShadowWIP: &swTrue}},
		Enabled:                      false,
		DisableWS:                    true,
		ProjectSyncPollInterval:      30 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Minute,
	})
	defer agent.Close()
	agent.SetProjectSyncWIPInterval(40 * time.Millisecond)

	attachRaw, _ := json.Marshal(ProjectAttachArgs{
		ProjectID:    "wip-fast-proj",
		WorkspaceID:  "ws-wip",
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: project.DefaultRefNamespace,
		ShadowWIP:    &swTrue,
	})
	attachRes := agent.execute(context.Background(), Command{Action: "project_attach", Args: attachRaw})
	tbFailIf(t, !attachRes.OK, "project_attach failed: %+v", attachRes)

	loopCtx, loopCancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		agent.runProjectSyncLoop(loopCtx)
	}()
	defer func() {
		loopCancel()
		<-loopDone
	}()

	waitNodeCond(t, 5*time.Second, func() bool {
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-fast-proj", repoA)
		return ok && !d.LastPushAt.IsZero() && d.LastWIPDigest == wipCleanDigest
	}, "initial clean push with shadowWIP enabled")

	tbMust(t, os.WriteFile(filepath.Join(repoA, "main.txt"), []byte("v2 uncommitted\n"), 0o644))
	wipRef := "refs/nodes/wip-fast/wip/main"
	waitNodeCond(t, 5*time.Second, func() bool {
		out, err := exec.Command("git", "-C", extRelay, "show", wipRef+":main.txt").Output()
		if err != nil {
			return false
		}
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-fast-proj", repoA)
		return strings.TrimSpace(string(out)) == "v2 uncommitted" && ok && d.LastWIPDigest != "" && d.LastWIPDigest != wipCleanDigest
	}, "fast WIP push after first uncommitted edit without waiting for reconcileInterval")

	firstDiag, _ := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-fast-proj", repoA)
	tbMust(t, os.WriteFile(filepath.Join(repoA, "main.txt"), []byte("v3 uncommitted second edit\n"), 0o644))
	waitNodeCond(t, 5*time.Second, func() bool {
		out, err := exec.Command("git", "-C", extRelay, "show", wipRef+":main.txt").Output()
		if err != nil {
			return false
		}
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-fast-proj", repoA)
		return strings.TrimSpace(string(out)) == "v3 uncommitted second edit" && ok && d.LastWIPDigest != firstDiag.LastWIPDigest
	}, "fast WIP push after second edit to already-dirty tracked file")
}

func TestProjectSyncBusyRepoSkipsWIPDigestAndPush(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "busy-relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")
	repoA := filepath.Join(tmp, "repo-busy")
	initTestRepo(t, repoA, "main.txt", "v1\n")

	lockPath := filepath.Join(repoA, ".git", "index.lock")
	tbMust(t, os.WriteFile(lockPath, []byte("locked"), 0o600))
	if _, err := computeNodeWIPDigest(context.Background(), repoA); project.ErrorCode(err) != project.ErrCodeRepoBusy {
		t.Fatalf("computeNodeWIPDigest while locked err=%v (code=%q), want %q", err, project.ErrorCode(err), project.ErrCodeRepoBusy)
	}
	_ = os.Remove(lockPath)

	swTrue := true
	agent := NewAgent(AgentOptions{
		NodeID:                       "wip-busy",
		BaseURL:                      "http://127.0.0.1:1",
		Permissions:                  []string{PermFiles},
		Workspaces:                   []NodeWorkspace{{ID: "ws-busy", Name: "repo-busy", Path: repoA, IsGit: true, ProjectID: "wip-busy-proj", ShadowWIP: &swTrue}},
		Enabled:                      false,
		DisableWS:                    true,
		ProjectSyncPollInterval:      30 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Minute,
	})
	defer agent.Close()
	agent.SetProjectSyncWIPInterval(40 * time.Millisecond)

	attachRaw, _ := json.Marshal(ProjectAttachArgs{
		ProjectID:    "wip-busy-proj",
		WorkspaceID:  "ws-busy",
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: project.DefaultRefNamespace,
		ShadowWIP:    &swTrue,
	})
	attachRes := agent.execute(context.Background(), Command{Action: "project_attach", Args: attachRaw})
	tbFailIf(t, !attachRes.OK, "project_attach failed: %+v", attachRes)

	loopCtx, loopCancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		agent.runProjectSyncLoop(loopCtx)
	}()
	defer func() {
		loopCancel()
		<-loopDone
	}()

	waitNodeCond(t, 5*time.Second, func() bool {
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-busy-proj", repoA)
		return ok && !d.LastPushAt.IsZero() && d.LastWIPDigest == wipCleanDigest
	}, "initial clean push before locking repo")

	tbMust(t, os.WriteFile(lockPath, []byte("locked"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(repoA, "main.txt"), []byte("dirty while locked\n"), 0o644))

	waitNodeCond(t, 5*time.Second, func() bool {
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-busy-proj", repoA)
		return ok && d.LastBusyOp == "index_lock"
	}, "busyOp index_lock recorded while index.lock is held")

	wipRef := "refs/nodes/wip-busy/wip/main"
	if out, err := exec.Command("git", "-C", extRelay, "rev-parse", "--verify", wipRef).CombinedOutput(); err == nil {
		t.Fatalf("expected WIP push skipped while index.lock is held, but ref exists: %s", strings.TrimSpace(string(out)))
	}

	_ = os.Remove(lockPath)
	waitNodeCond(t, 5*time.Second, func() bool {
		out, err := exec.Command("git", "-C", extRelay, "show", wipRef+":main.txt").Output()
		if err != nil {
			return false
		}
		d, ok := findWorkspaceDiag(agent.WorkspaceSyncDiagnostics(), "wip-busy-proj", repoA)
		return strings.TrimSpace(string(out)) == "dirty while locked" && ok && d.LastBusyOp == ""
	}, "WIP push resumes and clears busyOp after index.lock is removed")
}

func TestProjectSyncDirtyWorkingTreeRecordsSkippedFF(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "ff-relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")

	repoA := filepath.Join(tmp, "repo-a")
	rootSHA := initTestRepo(t, repoA, "main.txt", "v1\n")
	repoB := filepath.Join(tmp, "repo-b")
	runTestGit(t, tmp, "clone", repoA, repoB)

	agentA := NewAgent(AgentOptions{
		NodeID:      "node-a",
		BaseURL:     "http://127.0.0.1:1",
		Permissions: []string{PermFiles},
		Workspaces:  []NodeWorkspace{{ID: "ws-a", Name: "repo-a", Path: repoA, IsGit: true, ProjectID: "ff-proj"}},
		Enabled:     false,
		DisableWS:   true,
	})
	defer agentA.Close()

	agentB := NewAgent(AgentOptions{
		NodeID:                       "node-b",
		BaseURL:                      "http://127.0.0.1:1",
		Permissions:                  []string{PermFiles},
		Workspaces:                   []NodeWorkspace{{ID: "ws-b", Name: "repo-b", Path: repoB, IsGit: true, ProjectID: "ff-proj", AutoFastForward: project.AutoFFCleanCurrent}},
		Enabled:                      false,
		DisableWS:                    true,
		ProjectSyncPollInterval:      30 * time.Millisecond,
		ProjectSyncDebounce:          60 * time.Millisecond,
		ProjectSyncReconcileInterval: 10 * time.Minute,
	})
	defer agentB.Close()

	attachB, _ := json.Marshal(ProjectAttachArgs{
		ProjectID:       "ff-proj",
		WorkspaceID:     "ws-b",
		RelayMode:       project.RelayModeExternal,
		RelayURL:        extRelay,
		RefNamespace:    project.DefaultRefNamespace,
		AutoFastForward: project.AutoFFCleanCurrent,
	})
	resB := agentB.execute(context.Background(), Command{Action: "project_attach", Args: attachB})
	tbFailIf(t, !resB.OK, "agentB project_attach failed: %+v", resB)

	// Make a human dirty edit on repoB's current branch before peer pushes.
	dirtyContent := "human dirty edit on main\n"
	tbMust(t, os.WriteFile(filepath.Join(repoB, "main.txt"), []byte(dirtyContent), 0o644))

	// Advance main on repoA and push to relay.
	tbMust(t, os.WriteFile(filepath.Join(repoA, "peer.txt"), []byte("peer commit\n"), 0o644))
	runTestGit(t, repoA, "add", "peer.txt")
	runTestGit(t, repoA, "commit", "-m", "peer advance")
	peerSHA := runTestGit(t, repoA, "rev-parse", "HEAD")

	pushA, _ := json.Marshal(ProjectSyncArgs{
		ProjectID:    "ff-proj",
		WorkspaceID:  "ws-a",
		Direction:    "push",
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		RefNamespace: project.DefaultRefNamespace,
	})
	resPushA := agentA.execute(context.Background(), Command{Action: "project_sync", Args: pushA})
	tbFailIf(t, !resPushA.OK, "agentA project_sync push failed: %+v", resPushA)

	// Notify agentB so its background loop fetches and attempts clean_current fast-forward.
	loopCtx, loopCancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		agentB.runProjectSyncLoop(loopCtx)
	}()
	defer func() {
		loopCancel()
		<-loopDone
	}()

	agentB.handleProjectSyncNotify(ProjectSyncNotifyPayload{
		ProjectID:       "ff-proj",
		SourceNodeID:    "node-a",
		Source:          "node",
		RelayMode:       project.RelayModeExternal,
		RelayURL:        extRelay,
		RefNamespace:    project.DefaultRefNamespace,
		AutoFastForward: project.AutoFFCleanCurrent,
	})

	waitNodeCond(t, 5*time.Second, func() bool {
		d, ok := findWorkspaceDiag(agentB.WorkspaceSyncDiagnostics(), "ff-proj", repoB)
		if !ok || d.LastFetchAt.IsZero() {
			return false
		}
		for _, b := range d.LastSkippedFF {
			if b == "main" {
				return true
			}
		}
		return false
	}, "dirty working tree records main in LastSkippedFF")

	// Verify working tree and HEAD were NOT mutated.
	if headB := runTestGit(t, repoB, "rev-parse", "HEAD"); headB != rootSHA {
		t.Fatalf("dirty repoB HEAD mutated to %s (peer %s), want %s", headB, peerSHA, rootSHA)
	}
	gotContent, err := os.ReadFile(filepath.Join(repoB, "main.txt"))
	tbMust(t, err)
	if string(gotContent) != dirtyContent {
		t.Fatalf("dirty repoB main.txt mutated: got %q, want %q", string(gotContent), dirtyContent)
	}
	if gotRef := runTestGit(t, repoB, "rev-parse", "--verify", "refs/remotes/pebble/node-a/heads/main"); gotRef != peerSHA {
		t.Fatalf("expected peer tracking ref updated to %s, got %s", peerSHA, gotRef)
	}

	// Verify WorkspaceSyncDiagnostics returns a defensive copy of LastSkippedFF.
	diags := agentB.WorkspaceSyncDiagnostics()
	d, ok := findWorkspaceDiag(diags, "ff-proj", repoB)
	tbFailIf(t, !ok || len(d.LastSkippedFF) == 0, "expected diagnostics entry with LastSkippedFF")
	d.LastSkippedFF[0] = "mutated"
	d2, _ := findWorkspaceDiag(agentB.WorkspaceSyncDiagnostics(), "ff-proj", repoB)
	if d2.LastSkippedFF[0] != "main" {
		t.Fatalf("expected defensive copy of LastSkippedFF, got %v", d2.LastSkippedFF)
	}
}

func TestNodeRPCProjectAttachMultiRootAndMismatch(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	extRelay := filepath.Join(tmp, "relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")

	multiRepo := filepath.Join(tmp, "multi-root")
	origRoot := initTestRepo(t, multiRepo, "orig.txt", "original\n")
	runTestGit(t, multiRepo, "checkout", "--orphan", "newer")
	runTestGit(t, multiRepo, "rm", "-rf", ".")
	tbMust(t, os.WriteFile(filepath.Join(multiRepo, "newer.txt"), []byte("newer\n"), 0o644))
	runTestGit(t, multiRepo, "add", "newer.txt")
	runTestGit(t, multiRepo, "commit", "-m", "newer root")
	newerRoot := runTestGit(t, multiRepo, "rev-parse", "HEAD")
	runTestGit(t, multiRepo, "merge", "--allow-unrelated-histories", "-m", "merge orig", "main")
	runTestGit(t, multiRepo, "checkout", "-B", "main")
	runTestGit(t, multiRepo, "branch", "-D", "newer")

	unrelatedRepo := filepath.Join(tmp, "unrelated")
	initTestRepo(t, unrelatedRepo, "other.txt", "other\n")

	agent := NewAgent(AgentOptions{
		NodeID:      "node-multi",
		BaseURL:     "http://127.0.0.1:1",
		Permissions: []string{PermFiles},
		Workspaces:  []NodeWorkspace{{ID: "root", Name: "root", Path: tmp}},
		Enabled:     false,
	})
	defer agent.Close()

	// 1. Multi-root repo where --first-parent is newerRoot, but ExpectedRoot is second-parent origRoot -> must succeed.
	attachArgs, err := json.Marshal(ProjectAttachArgs{
		ProjectID:    "multi-proj",
		Path:         multiRepo,
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		ExpectedRoot: origRoot,
	})
	tbMust(t, err)
	res := agent.execute(context.Background(), Command{Action: "project_attach", Args: attachArgs})
	tbFailIf(t, !res.OK, "expected multi-root project_attach to succeed, got %+v", res)

	var resp ProjectAttachResponse
	tbMust(t, json.Unmarshal([]byte(res.Output), &resp))
	tbFailIf(t, !resp.Attached || resp.Probe == nil, "unexpected attach response: %+v", resp)
	tbFailIf(t, resp.Probe.RootCommit != newerRoot || !resp.Probe.MatchesRootCommit(origRoot), "expected probe first-parent=%s matching origRoot=%s, got %+v", newerRoot, origRoot, resp.Probe)

	wsList := agent.snapshotWorkspaces()
	foundMulti := false
	for _, ws := range wsList {
		if ws.ProjectID == "multi-proj" && ws.RootCommit == origRoot {
			foundMulti = true
			break
		}
	}
	tbFailIf(t, !foundMulti, "expected persisted workspace with RootCommit=%s, got %+v", origRoot, wsList)
	if meta := agent.relayMetaFor("multi-proj"); meta.ExpectedRoot != origRoot {
		t.Fatalf("expected relay meta ExpectedRoot=%s, got %q", origRoot, meta.ExpectedRoot)
	}

	// 2. Unrelated repo where no root matches ExpectedRoot -> must fail with root_commit_mismatch.
	badArgs, err := json.Marshal(ProjectAttachArgs{
		ProjectID:    "other-proj",
		Path:         unrelatedRepo,
		RelayMode:    project.RelayModeExternal,
		RelayURL:     extRelay,
		ExpectedRoot: origRoot,
	})
	tbMust(t, err)
	badRes := agent.execute(context.Background(), Command{Action: "project_attach", Args: badArgs})
	tbFailIf(t, badRes.OK, "expected unrelated project_attach to fail, got %+v", badRes)
	var errPayload struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	tbMust(t, json.Unmarshal([]byte(badRes.Output), &errPayload))
	tbFailIf(t, errPayload.Code != project.ErrCodeRootCommitMismatch, "expected error code %q, got %+v", project.ErrCodeRootCommitMismatch, errPayload)
}

func TestNodeProjectRPCRejectsOutsideWorkspacesAndPreventsEscalation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	allowedRoot := filepath.Join(tmp, "allowed")
	outsideRoot := filepath.Join(tmp, "outside")
	insideRepo := filepath.Join(allowedRoot, "repo-in")
	outsideRepo := filepath.Join(outsideRoot, "repo-out")
	initTestRepo(t, insideRepo, "in.txt", "in\n")
	initTestRepo(t, outsideRepo, "out.txt", "out\n")
	symEscape := filepath.Join(allowedRoot, "sym-escape")
	tbMust(t, os.Symlink(outsideRepo, symEscape))

	extRelay := filepath.Join(tmp, "relay.git")
	tbMust(t, os.MkdirAll(extRelay, 0o755))
	runTestGit(t, extRelay, "init", "--bare", "-b", "main")

	agent := NewAgent(AgentOptions{
		NodeID:      "jailed-proj-node",
		BaseURL:     "http://127.0.0.1:1",
		Permissions: []string{PermFiles},
		Workspaces:  []NodeWorkspace{{ID: "ws-root", Name: "Allowed Root", Path: allowedRoot}},
		Enabled:     false,
	})
	defer agent.Close()

	// 1. project_probe outside workspaces or via symlink escape must be rejected.
	for _, badPath := range []string{outsideRepo, symEscape} {
		raw, _ := json.Marshal(ProjectProbeArgs{Path: badPath})
		res := agent.execute(context.Background(), Command{Action: "project_probe", Args: raw})
		tbFailIf(t, res.OK || !strings.Contains(res.Error, "outside authorized workspaces"), "project_probe(%q) expected outside rejection, got %+v", badPath, res)
	}

	// 2. project_attach outside workspaces must fail and must NOT add to NodeWorkspaces.
	attachBad, _ := json.Marshal(ProjectAttachArgs{ProjectID: "p-out", Path: outsideRepo, RelayMode: project.RelayModeExternal, RelayURL: extRelay})
	resAttach := agent.execute(context.Background(), Command{Action: "project_attach", Args: attachBad})
	tbFailIf(t, resAttach.OK || !strings.Contains(resAttach.Error, "outside authorized workspaces"), "project_attach(outside) expected rejection, got %+v", resAttach)
	tbFailIf(t, len(agent.snapshotWorkspaces()) != 1, "outside project_attach escalated workspaces: %+v", agent.snapshotWorkspaces())

	// 3. project_checkout to targetDir outside workspaces must fail and must NOT escalate workspaces.
	coBad, _ := json.Marshal(ProjectCheckoutArgs{ProjectID: "p-co", TargetDir: filepath.Join(outsideRoot, "co-out"), RelayMode: project.RelayModeExternal, RelayURL: extRelay})
	resCO := agent.execute(context.Background(), Command{Action: "project_checkout", Args: coBad})
	tbFailIf(t, resCO.OK || !strings.Contains(resCO.Error, "outside authorized workspaces"), "project_checkout(outside) expected rejection, got %+v", resCO)
	tbFailIf(t, len(agent.snapshotWorkspaces()) != 1, "outside project_checkout escalated workspaces: %+v", agent.snapshotWorkspaces())

	// 4. project_probe inside allowedRoot succeeds.
	probeOK, _ := json.Marshal(ProjectProbeArgs{Path: insideRepo})
	resOK := agent.execute(context.Background(), Command{Action: "project_probe", Args: probeOK})
	tbFailIf(t, !resOK.OK, "project_probe(inside) failed: %+v", resOK)
}

func TestNodeWorkspaceSyncStatePush413BackoffAndChurnCooldown(t *testing.T) {
	t.Parallel()
	var st nodeWorkspaceSyncState
	t0 := time.Date(2027, 1, 1, 16, 0, 0, 0, time.UTC)
	d1 := "aaaa:clean"
	d2 := "bbbb:clean"
	d3 := "cccc:clean"

	if st.shouldSuppressPush413(d1, t0) {
		t.Fatal("expected initial push not suppressed")
	}

	// Attempt 1 -> 5m backoff.
	st.recordPush413Failure(d1, t0)
	if !st.shouldSuppressPush413(d1, t0.Add(4*time.Minute)) {
		t.Fatal("expected suppression during 5m backoff")
	}
	if st.shouldSuppressPush413(d1, t0.Add(nodePush413FirstBackoff)) {
		t.Fatal("expected retry allowed after 5m")
	}

	// Attempt 2 -> 30m backoff.
	t1 := t0.Add(nodePush413FirstBackoff)
	st.recordPush413Failure(d1, t1)
	if !st.shouldSuppressPush413(d1, t1.Add(29*time.Minute)) {
		t.Fatal("expected suppression during 30m backoff")
	}

	// Attempt 3 -> indefinite suppression for d1.
	t2 := t1.Add(nodePush413SecondBackoff)
	st.recordPush413Failure(d1, t2)
	if !st.shouldSuppressPush413(d1, t2.Add(12*time.Hour)) {
		t.Fatal("expected indefinite suppression after 3rd 413 for same digest")
	}

	// First digest change allows one probe; if it also fails, churn cooldown blocks d3.
	if st.shouldSuppressPush413(d2, t2.Add(time.Second)) {
		t.Fatal("expected first digest change to allow one probe")
	}
	t3 := t2.Add(2 * time.Second)
	st.recordPush413Failure(d2, t3)
	if !st.shouldSuppressPush413(d3, t3.Add(2*time.Minute)) {
		t.Fatal("expected churn cooldown to suppress d3 after consecutive cross-digest 413")
	}
	if st.shouldSuppressPush413(d3, t3.Add(nodePush413ChurnFirstCooldown)) {
		t.Fatal("expected d3 allowed after 5m churn cooldown")
	}

	// Explicit clear after success lifts suppression.
	st.clearPush413Backoff()
	if st.shouldSuppressPush413(d3, t3.Add(time.Second)) {
		t.Fatal("expected clearPush413Backoff to lift suppression")
	}
}
