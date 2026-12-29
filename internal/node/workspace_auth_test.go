package node

import (
	"bot-hub/internal/protocol"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNodeWorkspaceAuthParentUncreatedTraversalAndSymlink(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	parentWS := filepath.Join(realBase, "codespace")
	outsideDir := filepath.Join(realBase, "outside")
	tbMust(t, os.MkdirAll(parentWS, 0o755))
	tbMust(t, os.MkdirAll(outsideDir, 0o755))

	// Create symlink escapes (existing target, dangling target, and loop).
	evilLink := filepath.Join(parentWS, "evil-link")
	tbMust(t, os.Symlink(outsideDir, evilLink))
	danglingLink := filepath.Join(parentWS, "dangling-link")
	tbMust(t, os.Symlink(filepath.Join(outsideDir, "future-dir"), danglingLink))
	loopA := filepath.Join(parentWS, "loop-a")
	loopB := filepath.Join(parentWS, "loop-b")
	tbMust(t, os.Symlink(loopB, loopA))
	tbMust(t, os.Symlink(loopA, loopB))

	agent := NewAgent(AgentOptions{
		NodeID:             "ws-auth-node",
		Permissions:        []string{PermAgent, PermExec, PermFiles},
		Workspaces:         []NodeWorkspace{{ID: "codespace", Name: "Codespace", Path: parentWS}},
		RestrictWorkspaces: true,
	})
	defer agent.Close()

	// 1. Existing parent and uncreated nested subdir are allowed.
	uncreated := filepath.Join(parentWS, "new-repo", "sub")
	gotDir, _, err := agent.resolveTaskWorkdir("", uncreated, "tsk-1")
	tbFailIf(t, err != nil || gotDir != uncreated, "resolveTaskWorkdir(uncreated) = (%q, %v), want (%q, nil)", gotDir, err, uncreated)
	gotValid, err := agent.validateWorkspacePath(uncreated)
	tbFailIf(t, err != nil || gotValid != uncreated, "validateWorkspacePath(uncreated) = (%q, %v), want (%q, nil)", gotValid, err, uncreated)

	// 2. Traversal (".."), relative paths, and symlink escapes MUST NOT carry ErrCodeWorkspaceNotAuthorized.
	badInputs := []string{
		parentWS + "/../outside",
		"../outside",
		evilLink,
		filepath.Join(evilLink, "sub"),
		danglingLink,
		loopA,
	}
	for _, bad := range badInputs {
		if _, _, err := agent.resolveTaskWorkdir("", bad, "tsk-bad"); err == nil {
			t.Fatalf("resolveTaskWorkdir(%q) unexpectedly succeeded", bad)
		} else if protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("resolveTaskWorkdir(%q) must NOT return ErrCodeWorkspaceNotAuthorized, got %v", bad, err)
		}
		if _, err := agent.validateWorkspacePath(bad); err == nil {
			t.Fatalf("validateWorkspacePath(%q) unexpectedly succeeded", bad)
		} else if protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("validateWorkspacePath(%q) must NOT return ErrCodeWorkspaceNotAuthorized, got %v", bad, err)
		}
	}

	// 3. Normal unauthorized directory MUST return ErrCodeWorkspaceNotAuthorized with Path.
	if _, _, err := agent.resolveTaskWorkdir("", outsideDir, "tsk-unauth"); err == nil {
		t.Fatal("resolveTaskWorkdir(outside) expected error")
	} else if werr, ok := protocol.AsWorkspaceNotAuthorized(err); !ok || werr.Path != outsideDir {
		t.Fatalf("resolveTaskWorkdir(outside) expected WorkspaceNotAuthorizedError(%q), got %T %v", outsideDir, err, err)
	}
	if _, err := agent.validateWorkspacePath(outsideDir); err == nil {
		t.Fatal("validateWorkspacePath(outside) expected error")
	} else if werr, ok := protocol.AsWorkspaceNotAuthorized(err); !ok || werr.Path != outsideDir {
		t.Fatalf("validateWorkspacePath(outside) expected WorkspaceNotAuthorizedError(%q), got %T %v", outsideDir, err, err)
	}
	// RPC file_read propagates ErrorCode and ErrorPath.
	readRes := agent.fileRead(mustMarshalJSON(map[string]any{"path": filepath.Join(outsideDir, "a.txt")}))
	tbFailIf(t, readRes.OK || readRes.ErrorCode != protocol.ErrCodeWorkspaceNotAuthorized || readRes.ErrorPath != filepath.Join(outsideDir, "a.txt"),
		"fileRead outside expected workspace_not_authorized, got %+v", readRes)

	// 4. Temp grant: one-shot is consumed on first match; task-scoped survives multiple checks and is revoked on cancel/evict.
	_, err = agent.GrantTempWorkspaceOnce(WorkspaceGrantOnceArgs{Path: outsideDir, TTLSeconds: 60})
	tbMust(t, err)
	if _, err := agent.validateWorkspacePath(filepath.Join(outsideDir, "sub.txt")); err != nil {
		t.Fatalf("one-shot grant should allow first access: %v", err)
	}
	if _, err := agent.validateWorkspacePath(filepath.Join(outsideDir, "sub.txt")); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("one-shot grant must be consumed after first access, got %v", err)
	}

	_, err = agent.GrantTempWorkspaceOnce(WorkspaceGrantOnceArgs{Path: outsideDir, TaskID: "tsk-temp", TTLSeconds: 60})
	tbMust(t, err)
	if _, _, err := agent.resolveTaskWorkdir("", filepath.Join(outsideDir, "child"), "tsk-temp"); err != nil {
		t.Fatalf("task-scoped grant should allow matching task: %v", err)
	}
	if _, _, err := agent.resolveTaskWorkdir("", filepath.Join(outsideDir, "child2"), "tsk-temp"); err != nil {
		t.Fatalf("task-scoped grant should allow repeated access for same task: %v", err)
	}
	if _, _, err := agent.resolveTaskWorkdir("", filepath.Join(outsideDir, "child"), "tsk-other"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("task-scoped grant must reject other taskID, got %v", err)
	}
	agent.RevokeTempWorkspaceGrantsByTask("tsk-temp")
	if _, _, err := agent.resolveTaskWorkdir("", filepath.Join(outsideDir, "child"), "tsk-temp"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("revoked task grant must be rejected, got %v", err)
	}

	// Expired grant is rejected.
	agent.tempGrantsMu.Lock()
	agent.tempGrants = append(agent.tempGrants, &tempWorkspaceGrant{
		id:        "twg_expired",
		rawPath:   outsideDir,
		path:      outsideDir,
		taskID:    "tsk-exp",
		expiresAt: time.Now().UTC().Add(-1 * time.Second),
	})
	agent.tempGrantsMu.Unlock()
	if _, _, err := agent.resolveTaskWorkdir("", outsideDir, "tsk-exp"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("expired temp grant must be rejected, got %v", err)
	}

	// 5. Unconfigured workspaces fail closed WITH ErrCodeWorkspaceNotAuthorized when restricted or in ask mode.
	emptyAgent := NewAgent(AgentOptions{NodeID: "empty-ws-node", Permissions: []string{PermAgent, PermFiles}, RestrictWorkspaces: true})
	defer emptyAgent.Close()
	if _, _, err := emptyAgent.resolveTaskWorkdir("", outsideDir, "tsk-e"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("empty workspaces resolveTaskWorkdir expected ErrCodeWorkspaceNotAuthorized, got %v", err)
	}
	if _, err := emptyAgent.validateWorkspacePath(outsideDir); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("empty workspaces validateWorkspacePath expected ErrCodeWorkspaceNotAuthorized, got %v", err)
	}
}

func TestNodeWorkspaceAuthPolicyPermissionMatrixAndPlanReadOnly(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	allowedWS := filepath.Join(realBase, "allowed")
	otherDir := filepath.Join(realBase, "other-repo")
	tbMust(t, os.MkdirAll(allowedWS, 0o755))
	tbMust(t, os.MkdirAll(otherDir, 0o755))
	otherFile := filepath.Join(otherDir, "notes.txt")
	tbMust(t, os.WriteFile(otherFile, []byte("hello-other"), 0o644))

	agent := NewAgent(AgentOptions{
		NodeID:      "matrix-node",
		Permissions: []string{PermAgent, PermExec, PermFiles},
		Workspaces:  []NodeWorkspace{{ID: "ws-1", Name: "Allowed", Path: allowedWS}},
	})
	defer agent.Close()
	tbFailIf(t, agent.RestrictWorkspaces(), "RestrictWorkspaces must default to false")

	// 1. restrictWorkspaces=false: auto and plan allow arbitrary valid dirs; ask enforces whitelist.
	if got, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-auto", "auto"); err != nil || got != otherDir {
		t.Fatalf("unrestricted auto expected allow, got (%q, %v)", got, err)
	}
	if got, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-plan", "plan"); err != nil || got != otherDir {
		t.Fatalf("unrestricted plan expected allow, got (%q, %v)", got, err)
	}
	if _, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-ask", "ask"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("unrestricted ask expected workspace_not_authorized, got %v", err)
	}
	// Security invariants still apply when unrestricted + auto: "..", relative path, and "/" are rejected without workspace_not_authorized.
	for _, bad := range []string{"/", "relative/dir", otherDir + "/../escape"} {
		if _, _, err := agent.resolveTaskWorkdirWithMode("", bad, "tsk-inv", "auto"); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("unrestricted auto must hard-reject %q without workspace_not_authorized, got %v", bad, err)
		}
		if _, err := agent.validateWorkspacePathWithMode(bad, "auto"); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("validateWorkspacePathWithMode(%q, auto) must hard-reject, got %v", bad, err)
		}
	}

	// 2. file_read/file_write/execShell under unrestricted auto/plan/ask:
	if res := agent.fileRead(mustMarshalJSON(map[string]any{"path": otherFile, "permissionMode": "auto"})); !res.OK || res.Output != "hello-other" {
		t.Fatalf("unrestricted auto fileRead failed: %+v", res)
	}
	if res := agent.fileRead(mustMarshalJSON(map[string]any{"path": otherFile, "permissionMode": "plan"})); !res.OK || res.Output != "hello-other" {
		t.Fatalf("unrestricted plan fileRead failed: %+v", res)
	}
	if res := agent.fileWrite(mustMarshalJSON(map[string]any{"path": filepath.Join(otherDir, "plan.txt"), "content": "nope", "permissionMode": "plan"})); res.OK || !strings.Contains(res.Error, "plan") {
		t.Fatalf("plan mode must block file_write, got %+v", res)
	}
	if res := agent.fileWrite(mustMarshalJSON(map[string]any{"path": filepath.Join(otherDir, "auto.txt"), "content": "ok", "permissionMode": "auto"})); !res.OK {
		t.Fatalf("unrestricted auto file_write failed: %+v", res)
	}
	if res := agent.fileRead(mustMarshalJSON(map[string]any{"path": otherFile, "permissionMode": "ask"})); res.OK || res.ErrorCode != protocol.ErrCodeWorkspaceNotAuthorized {
		t.Fatalf("unrestricted ask fileRead must require auth, got %+v", res)
	}

	// 3. maxPermissionMode clamps requested mode: auto + ceiling=ask => ask (enforces whitelist); auto + ceiling=plan => plan (read-only).
	agent.SetMaxPermissionMode("ask")
	if _, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-clamp-ask", "auto"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("auto clamped by maxPermissionMode=ask must enforce whitelist, got %v", err)
	}
	agent.SetMaxPermissionMode("plan")
	if _, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-clamp-plan", "auto"); err != nil {
		t.Fatalf("auto clamped by maxPermissionMode=plan (unrestricted) should allow read dir, got %v", err)
	}
	if res := agent.fileWrite(mustMarshalJSON(map[string]any{"path": filepath.Join(otherDir, "clamped.txt"), "content": "no", "permissionMode": "auto"})); res.OK || !strings.Contains(res.Error, "plan") {
		t.Fatalf("auto clamped by maxPermissionMode=plan must block file_write, got %+v", res)
	}
	agent.SetMaxPermissionMode("")

	// 4. workspace_set_policy toggles RestrictWorkspaces=true: auto, ask, and plan all enforce whitelist (and plan still blocks writes).
	polRes := agent.rpcWorkspaceSetPolicy(mustMarshalJSON(WorkspaceSetPolicyArgs{RestrictWorkspaces: true}))
	tbFailIf(t, !polRes.OK || !agent.RestrictWorkspaces(), "workspace_set_policy(true) failed: %+v", polRes)
	for _, mode := range []string{"auto", "ask", "plan"} {
		if _, _, err := agent.resolveTaskWorkdirWithMode("", otherDir, "tsk-r-"+mode, mode); !protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("restricted mode=%q expected workspace_not_authorized, got %v", mode, err)
		}
	}
	if res := agent.fileWrite(mustMarshalJSON(map[string]any{"path": filepath.Join(allowedWS, "plan-in-ws.txt"), "content": "no", "permissionMode": "plan"})); res.OK || !strings.Contains(res.Error, "plan") {
		t.Fatalf("restricted plan mode must still block file_write even inside authorized ws, got %+v", res)
	}

	// 5. Adding/removing workspace via RPC must NOT flip RestrictWorkspaces from false to true.
	polOff := agent.rpcWorkspaceSetPolicy(mustMarshalJSON(WorkspaceSetPolicyArgs{RestrictWorkspaces: false}))
	tbFailIf(t, !polOff.OK || agent.RestrictWorkspaces(), "workspace_set_policy(false) failed: %+v", polOff)
	addRes := agent.rpcWorkspaceAdd(mustMarshalJSON(WorkspaceAddArgs{Path: otherDir, Name: "Other"}))
	tbFailIf(t, !addRes.OK || agent.RestrictWorkspaces(), "workspace_add must not enable RestrictWorkspaces")
}

func TestNodeWorkspaceRPCAddRemoveAndBoundProtection(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	projDir := filepath.Join(realBase, "synced-proj")
	extraDir := filepath.Join(realBase, "extra")
	tbMust(t, os.MkdirAll(projDir, 0o755))
	tbMust(t, os.MkdirAll(extraDir, 0o755))

	changedCh := make(chan []NodeWorkspace, 4)
	syncOn := true
	agent := NewAgent(AgentOptions{
		NodeID:      "rpc-ws-node",
		Permissions: []string{PermFiles},
		Workspaces: []NodeWorkspace{{
			ID:          "proj-ws",
			Name:        "Synced Proj",
			Path:        projDir,
			ProjectID:   "demo-proj",
			SyncEnabled: &syncOn,
			RootCommit:  "0123456789abcdef0123456789abcdef01234567",
		}},
		OnWorkspacesChanged: func(ws []NodeWorkspace) {
			changedCh <- ws
		},
	})
	defer agent.Close()

	// Add general workspace via RPC.
	resAdd := agent.rpcWorkspaceAdd(mustMarshalJSON(WorkspaceAddArgs{Path: extraDir, Name: "Extra"}))
	tbFailIf(t, !resAdd.OK, "rpcWorkspaceAdd failed: %+v", resAdd)
	var addOut WorkspaceAddResult
	tbMust(t, json.Unmarshal([]byte(resAdd.Output), &addOut))
	tbFailIf(t, addOut.Workspace.Name != "Extra" || len(addOut.Workspaces) != 2, "unexpected add output: %+v", addOut)
	select {
	case <-changedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected OnWorkspacesChanged callback after workspace_add")
	}

	// Idempotent add on bound project path preserves ProjectID & RootCommit while updating Name.
	resDup := agent.rpcWorkspaceAdd(mustMarshalJSON(WorkspaceAddArgs{Path: projDir, Name: "Renamed Proj"}))
	tbFailIf(t, !resDup.OK, "idempotent rpcWorkspaceAdd failed: %+v", resDup)
	var dupOut WorkspaceAddResult
	tbMust(t, json.Unmarshal([]byte(resDup.Output), &dupOut))
	tbFailIf(t, dupOut.Workspace.Name != "Renamed Proj" || dupOut.Workspace.ProjectID != "demo-proj" || dupOut.Workspace.RootCommit != "0123456789abcdef0123456789abcdef01234567",
		"idempotent add must preserve project metadata: %+v", dupOut.Workspace)

	// Removing project-bound workspace fails with workspace_bound_to_project.
	resBound := agent.rpcWorkspaceRemove(mustMarshalJSON(WorkspaceRemoveArgs{ID: "proj-ws"}))
	tbFailIf(t, resBound.OK || resBound.ErrorCode != protocol.ErrCodeWorkspaceBoundToProject,
		"expected workspace_bound_to_project when removing bound workspace, got %+v", resBound)

	// Removing general workspace succeeds.
	resRem := agent.rpcWorkspaceRemove(mustMarshalJSON(WorkspaceRemoveArgs{ID: addOut.Workspace.ID}))
	tbFailIf(t, !resRem.OK, "expected general workspace removal to succeed, got %+v", resRem)
	tbFailIf(t, len(agent.snapshotWorkspaces()) != 1, "expected 1 remaining workspace, got %d", len(agent.snapshotWorkspaces()))

	// Reject filesystem root and traversal on add.
	if resRoot := agent.rpcWorkspaceAdd(mustMarshalJSON(WorkspaceAddArgs{Path: "/"})); resRoot.OK || !strings.Contains(resRoot.Error, "root") {
		t.Fatalf("expected root rejection, got %+v", resRoot)
	}
	if resDot := agent.rpcWorkspaceAdd(mustMarshalJSON(WorkspaceAddArgs{Path: extraDir + "/../bad"})); resDot.OK || !strings.Contains(resDot.Error, "traversal") {
		t.Fatalf("expected traversal rejection, got %+v", resDot)
	}
}
