package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestHubMeshWorkspaceAuthParentUncreatedTraversalSymlinkAndSecurity(t *testing.T) {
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

	evilLink := filepath.Join(parentWS, "evil-link")
	tbMust(t, os.Symlink(outsideDir, evilLink))
	danglingLink := filepath.Join(parentWS, "dangling-link")
	tbMust(t, os.Symlink(filepath.Join(outsideDir, "not-there"), danglingLink))
	loopA := filepath.Join(parentWS, "loop-a")
	loopB := filepath.Join(parentWS, "loop-b")
	tbMust(t, os.Symlink(loopB, loopA))
	tbMust(t, os.Symlink(loopA, loopB))

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:                 "hub-sec",
			Name:               "Hub Sec",
			Permissions:        []string{node.PermAgent, node.PermExec, node.PermFiles},
			Workspaces:         []config.NodeWorkspaceConfig{{ID: "codespace", Name: "Codespace", Path: parentWS}},
			RestrictWorkspaces: true,
		}
	})
	trustedID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	untrustedID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("trusted-peer", trustedID.PeerID)

	// 1. Existing parent and uncreated child dir succeed in both authorizeMeshWorkspace and authorizeMeshAgentTurn.
	uncreated := filepath.Join(parentWS, "new-repo", "nested")
	root, wd, _, _, err := h.authorizeMeshWorkspace(trustedID.PeerID, uncreated)
	tbFailIf(t, err != nil || root != parentWS || wd != uncreated, "authorizeMeshWorkspace(uncreated) = (%q, %q, %v)", root, wd, err)
	pol, err := h.authorizeMeshAgentTurn(trustedID.PeerID, &execplane.MeshTurnStartReq{TaskID: "tsk-1", Workdir: uncreated})
	tbFailIf(t, err != nil || pol.AllowedWorkdir != uncreated, "authorizeMeshAgentTurn(uncreated) = (%+v, %v)", pol, err)
	polSub, err := h.authorizeMeshAgentTurn(trustedID.PeerID, &execplane.MeshTurnStartReq{TaskID: "tsk-2", WorkspaceID: "codespace", Workdir: "new-sub/app"})
	tbFailIf(t, err != nil || polSub.AllowedWorkdir != filepath.Join(parentWS, "new-sub", "app"), "authorizeMeshAgentTurn(ws+uncreated rel) = (%+v, %v)", polSub, err)

	// 2. Traversal, relative path bypass, and symlink escapes fail WITHOUT ErrCodeWorkspaceNotAuthorized.
	for _, bad := range []string{
		parentWS + "/../outside",
		"relative/sub",
		"../outside",
		evilLink,
		filepath.Join(evilLink, "sub"),
		danglingLink,
		loopA,
	} {
		if _, _, _, _, err := h.authorizeMeshWorkspace(trustedID.PeerID, bad); err == nil {
			t.Fatalf("authorizeMeshWorkspace(%q) unexpectedly succeeded", bad)
		} else if protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("authorizeMeshWorkspace(%q) must NOT carry ErrCodeWorkspaceNotAuthorized, got %v", bad, err)
		}
		if _, err := h.authorizeMeshAgentTurn(trustedID.PeerID, &execplane.MeshTurnStartReq{TaskID: "tsk-bad", Workdir: bad}); err == nil {
			t.Fatalf("authorizeMeshAgentTurn(%q) unexpectedly succeeded", bad)
		} else if protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("authorizeMeshAgentTurn(%q) must NOT carry ErrCodeWorkspaceNotAuthorized, got %v", bad, err)
		}
	}

	// 3. Untrusted, revoked, client_only, missing PermAgent fail WITHOUT ErrCodeWorkspaceNotAuthorized.
	if _, _, _, _, err := h.authorizeMeshWorkspace(untrustedID.PeerID, parentWS); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("untrusted peer must hard-reject without workspace_not_authorized, got %v", err)
	}
	h.lanesMu.Lock()
	h.cfg.Node.PriorityTier = protocol.PeerPriorityClientOnly
	h.lanesMu.Unlock()
	if _, _, _, _, err := h.authorizeMeshWorkspace(trustedID.PeerID, outsideDir); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("client_only must hard-reject without workspace_not_authorized, got %v", err)
	}
	h.lanesMu.Lock()
	h.cfg.Node.PriorityTier = protocol.PeerPriorityStandard
	h.cfg.Node.Permissions = []string{node.PermFiles}
	h.lanesMu.Unlock()
	if _, err := h.authorizeMeshAgentTurn(trustedID.PeerID, &execplane.MeshTurnStartReq{TaskID: "tsk-noperm", Workdir: outsideDir}); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("missing PermAgent must hard-reject without workspace_not_authorized, got %v", err)
	}
	h.lanesMu.Lock()
	h.cfg.Node.Permissions = []string{node.PermAgent, node.PermExec, node.PermFiles}
	h.lanesMu.Unlock()

	// 4. Plain unauthorized folder MUST carry ErrCodeWorkspaceNotAuthorized with Path.
	_, _, _, _, err = h.authorizeMeshWorkspace(trustedID.PeerID, outsideDir)
	werr, ok := protocol.AsWorkspaceNotAuthorized(err)
	tbFailIf(t, !ok || werr.Path != outsideDir, "expected WorkspaceNotAuthorizedError(%q), got %T %v", outsideDir, err, err)

	// 5. localProjectNodeExecutor.resolveLocalDir strictRemotePaths mirrors the exact same contract.
	execLocal := h.localProjectExecutor(true)
	if dir, _, err := execLocal.resolveLocalDir("", "", uncreated); err != nil || dir != uncreated {
		t.Fatalf("resolveLocalDir(uncreated) = (%q, %v), want (%q, nil)", dir, err, uncreated)
	}
	if _, _, err := execLocal.resolveLocalDir("", "", evilLink); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("resolveLocalDir(evilLink) must hard-reject without workspace_not_authorized, got %v", err)
	}
	if _, _, err := execLocal.resolveLocalDir("", "", outsideDir); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("resolveLocalDir(outside) expected WorkspaceNotAuthorizedError, got %v", err)
	}

	// Revoked peer fails closed even with valid workspace.
	h.RevokeMeshPeer(trustedID.PeerID)
	if _, _, _, _, err := h.authorizeMeshWorkspace(trustedID.PeerID, parentWS); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("revoked peer must hard-reject without workspace_not_authorized, got %v", err)
	}
}

func TestHubSnapshotLocalAdvertisedWorkspacesAndProjectIsolation(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	genDir := filepath.Join(base, "general-folder")
	projDir := filepath.Join(base, "proj-repo")
	tbMust(t, os.MkdirAll(genDir, 0o755))
	tbMust(t, os.MkdirAll(projDir, 0o755))

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{
			ID:   "hub-adv",
			Name: "Hub Adv",
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "general", Name: "General", Path: genDir},
				{ID: "synced", Name: "Synced", Path: projDir, ProjectID: "proj-alpha", DefaultBranch: "main"},
			},
		}
	})

	// SnapshotLocalAdvertisedWorkspaces includes BOTH general and project workspaces.
	adv := h.SnapshotLocalAdvertisedWorkspaces(context.Background())
	tbFailIf(t, len(adv) != 2, "expected 2 advertised workspaces, got %+v", adv)
	tbFailIf(t, adv[0].ID != "general" || adv[0].ProjectID != "" || adv[0].Path != genDir, "unexpected general workspace: %+v", adv[0])
	tbFailIf(t, adv[1].ID != "synced" || adv[1].ProjectID != "proj-alpha", "unexpected project workspace: %+v", adv[1])

	// SnapshotLocalProjectWorkspaces still filters strictly to ProjectID != "".
	projOnly := h.SnapshotLocalProjectWorkspaces(context.Background())
	tbFailIf(t, len(projOnly) != 1 || projOnly[0].ProjectID != "proj-alpha", "expected 1 project workspace, got %+v", projOnly)

	// SetPeerProjectWorkspaces fed the full advertised slice MUST ONLY retain ProjectID != "".
	h.SetPeerProjectWorkspaces("peer-b", "Peer B", true, adv)
	snap := h.snapshotMeshPeerWorkspaces()
	tbFailIf(t, len(snap) != 1 || len(snap[0].Workspaces) != 1 || snap[0].Workspaces[0].ProjectID != "proj-alpha",
		"SetPeerProjectWorkspaces must not be polluted by general workspaces: %+v", snap)
	// Confirm PeerCapabilities preserves general workspaces too.
	caps := h.PeerCapabilities(context.Background())
	foundGeneralInCap := false
	for _, c := range caps {
		if c.IsLocal {
			for _, ws := range c.Workspaces {
				if ws.ID == "general" && ws.ProjectID == "" {
					foundGeneralInCap = true
				}
			}
		}
	}
	tbFailIf(t, !foundGeneralInCap, "expected local PeerCapability to retain general workspace")
	// Verify Cluster PeerWorkspace JSON round-trips IsGit cleanly.
	var decoded cluster.PeerWorkspace
	raw, _ := json.Marshal(cluster.PeerWorkspace{ID: "g", Name: "G", Path: genDir, IsGit: true})
	tbMust(t, json.Unmarshal(raw, &decoded))
	tbFailIf(t, !decoded.IsGit, "expected IsGit to round-trip")
}

func TestHubTempWorkspaceGrantExpirationAndPathBoundary(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	dirA := filepath.Join(realBase, "dir-a")
	dirB := filepath.Join(realBase, "dir-b")
	tbMust(t, os.MkdirAll(dirA, 0o755))
	tbMust(t, os.MkdirAll(dirB, 0o755))

	dummy := &taskTestHarness{kind: "codex", fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
	}}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "grant-hub", Name: "Grant Hub", Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles}, RestrictWorkspaces: true}
	})
	peer1, err := mesh.GenerateIdentity()
	tbMust(t, err)
	peer2, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("peer-1", peer1.PeerID)
	h.RegisterDeviceMeshPeer("peer-2", peer2.PeerID)

	// Task-scoped grant bound to peer1 and dirA.
	_, err = h.GrantTempWorkspaceOnce(TempWorkspaceGrantRequest{
		Path:       dirA,
		TaskID:     "tsk-100",
		PeerID:     peer1.PeerID.String(),
		TTLSeconds: 60,
	})
	tbMust(t, err)

	// Matching peer + task + subdir passes.
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer1.PeerID, filepath.Join(dirA, "sub"), "tsk-100"); err != nil {
		t.Fatalf("matching temp grant failed: %v", err)
	}
	// Different path fails.
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer1.PeerID, dirB, "tsk-100"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("different path must fail with workspace_not_authorized, got %v", err)
	}
	// Different peer fails.
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer2.PeerID, dirA, "tsk-100"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("different peer must fail with workspace_not_authorized, got %v", err)
	}
	// Different task fails.
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer1.PeerID, dirA, "tsk-other"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("different task must fail with workspace_not_authorized, got %v", err)
	}
	// Revoking task clears grant.
	tbFailIf(t, h.RevokeTempWorkspaceGrantsByTask("tsk-100") != 1, "expected 1 revoked grant")
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer1.PeerID, dirA, "tsk-100"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("revoked grant must fail, got %v", err)
	}

	// Expired grant fails.
	h.tempWorkspaceGrantsMu.Lock()
	h.tempWorkspaceGrants = append(h.tempWorkspaceGrants, &hubTempWorkspaceGrant{
		id:           "twg_exp",
		rawPath:      dirA,
		path:         dirA,
		callerPeerID: strings.ToLower(peer1.PeerID.String()),
		taskID:       "tsk-exp",
		expiresAt:    time.Now().UTC().Add(-2 * time.Second),
	})
	h.tempWorkspaceGrantsMu.Unlock()
	if _, _, _, _, err := h.authorizeMeshWorkspaceForTask(peer1.PeerID, dirA, "tsk-exp"); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("expired grant must fail, got %v", err)
	}
}

func waitForWorkspaceApproval(t *testing.T, h *Hub, timeout time.Duration) PendingApproval {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, ap := range h.ListApprovals("") {
			if ap.Kind == WorkspaceAuthApprovalKind && ap.ToolName == WorkspaceAuthApprovalToolName {
				return ap
			}
		}
		select {
		case <-timer.C:
			t.Fatal("timed out waiting for workspace_auth approval card")
			return PendingApproval{}
		case <-ticker.C:
		}
	}
}

func TestHubWorkspaceAuthApprovalLifecycleMeshE2E(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	enabled := true
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	onceDir := filepath.Join(realBase, "once-dir")
	alwaysDir := filepath.Join(realBase, "always-dir")
	rejectDir := filepath.Join(realBase, "reject-dir")
	routineDir := filepath.Join(realBase, "routine-dir")
	for _, d := range []string{onceDir, alwaysDir, rejectDir, routineDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}

	var remoteCalls atomic.Int32
	remoteHarness := &taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			remoteCalls.Add(1)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ran:" + opts.Bot.Workspace}, nil
		},
	}
	localHarness := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "local"}, nil
		},
	}

	hubBDir := t.TempDir()
	hubBCfgPath := filepath.Join(hubBDir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(hubBCfgPath), 0o700))
	tbMust(t, os.WriteFile(hubBCfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops"}]}`+"\n"), 0o600))

	hubB, _ := newTaskTestHub(t, remoteHarness, func(cfg *config.HubConfig) {
		cfg.ConfigPath = hubBCfgPath
		cfg.ProjectRoot = hubBDir
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:                 "mac-studio",
			Name:               "Mac Studio",
			Permissions:        []string{node.PermAgent, node.PermExec, node.PermFiles},
			RestrictWorkspaces: true,
		}
	})
	coordApprove := true
	hubA, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.CoordinatorCanApprove = &coordApprove
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "predator", Name: "Predator"}
	})
	hubA.RegisterDeviceMeshPeer("mac-studio", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("predator", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	hubA.SetDeviceMeshCapability("mac-studio", execplane.PeerCapability{
		PeerID:    "mac-studio",
		Name:      "Mac Studio",
		Online:    true,
		HasAgent:  true,
		HasShell:  true,
		Harnesses: []execplane.HarnessCap{{Kind: "claude", Installed: true, AuthStatus: "ready"}},
	})

	// 1. allow_once + Coordinator auto-approve MUST be rejected with ErrForbidden.
	tOnce, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Inspect once dir",
		Prompt:   "check files",
		DeviceID: "mac-studio",
		Harness:  "claude",
		Workdir:  onceDir,
	})
	tbMust(t, err)
	apOnce := waitForWorkspaceApproval(t, hubA, 5*time.Second)
	tbFailIf(t, apOnce.Title != "Authorize folder on Mac Studio", "unexpected approval title: %q", apOnce.Title)
	tbFailIf(t, !strings.Contains(apOnce.Summary, onceDir), "expected path in approval summary, got %q", apOnce.Summary)
	tbFailIf(t, apOnce.RawInput["deviceId"] != "mac-studio" || apOnce.RawInput["path"] != onceDir, "unexpected RawInput: %+v", apOnce.RawInput)
	tbFailIf(t, len(apOnce.Options) != 3, "expected 3 options (allow_once/allow_always/reject), got %+v", apOnce.Options)

	// Coordinator MUST NOT be able to auto-approve workspace_auth.
	if _, cerr := hubA.ReplyApprovalAsCoordinator("ops", apOnce.ID, "allow_once", "allow_once", "auto"); !errors.Is(cerr, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when coordinator tries to approve workspace_auth, got %v", cerr)
	}
	// Human approves allow_once -> task retries and succeeds!
	_, err = hubA.ReplyApproval(apOnce.ID, "allow_once", "allow_once", "")
	tbMust(t, err)
	doneOnce, err := hubA.WaitTask(ctx, tOnce.ID)
	tbMust(t, err)
	tbFailIf(t, doneOnce.Status != state.TaskStatusCompleted || doneOnce.Output != "ran:"+onceDir,
		"allow_once task expected completion with %q, got status=%s output=%q err=%q", onceDir, doneOnce.Status, doneOnce.Output, doneOnce.Error)
	// allow_once MUST NOT persist into hubB's permanent workspaces.
	tbFailIf(t, len(hubB.snapshotLocalWorkspaces()) != 0, "allow_once must not persist permanent workspaces, got %+v", hubB.snapshotLocalWorkspaces())

	// 2. allow_always -> persists to hubB config/bots.json AND retries seamlessly; next task needs no approval.
	tAlways, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Inspect always dir",
		Prompt:   "build project",
		DeviceID: "mac-studio",
		Harness:  "claude",
		Workdir:  alwaysDir,
	})
	tbMust(t, err)
	apAlways := waitForWorkspaceApproval(t, hubA, 5*time.Second)
	_, err = hubA.ReplyApproval(apAlways.ID, "allow_always", "allow_always", "")
	tbMust(t, err)
	doneAlways, err := hubA.WaitTask(ctx, tAlways.ID)
	tbMust(t, err)
	tbFailIf(t, doneAlways.Status != state.TaskStatusCompleted || doneAlways.Output != "ran:"+alwaysDir,
		"allow_always task expected completion, got status=%s output=%q err=%q", doneAlways.Status, doneAlways.Output, doneAlways.Error)
	tbFailIf(t, len(hubB.snapshotLocalWorkspaces()) != 1 || hubB.snapshotLocalWorkspaces()[0].Path != alwaysDir,
		"allow_always must persist workspace on hubB, got %+v", hubB.snapshotLocalWorkspaces())
	rawCfg, err := os.ReadFile(hubBCfgPath)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(rawCfg), alwaysDir), "expected bots.json on hubB to persist %q", alwaysDir)

	// Second task in subdir of alwaysDir succeeds immediately with NO approval card.
	tAlwaysSub, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Subdir run",
		Prompt:   "run in subdir",
		DeviceID: "mac-studio",
		Harness:  "claude",
		Workdir:  filepath.Join(alwaysDir, "new-sub"),
	})
	tbMust(t, err)
	doneSub, err := hubA.WaitTask(ctx, tAlwaysSub.ID)
	tbMust(t, err)
	tbFailIf(t, doneSub.Status != state.TaskStatusCompleted, "expected subdir under allow_always dir to succeed without prompt, got %+v", doneSub)

	// 3. reject -> fails with clear English error containing deviceName, path, reason, and Settings guidance.
	tReject, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Rejected dir",
		Prompt:   "nope",
		DeviceID: "mac-studio",
		Harness:  "claude",
		Workdir:  rejectDir,
	})
	tbMust(t, err)
	apRej := waitForWorkspaceApproval(t, hubA, 5*time.Second)
	_, err = hubA.ReplyApproval(apRej.ID, "reject", "reject", "not this folder")
	tbMust(t, err)
	doneRej, err := hubA.WaitTask(ctx, tReject.ID)
	tbMust(t, err)
	tbFailIf(t, doneRej.Status != state.TaskStatusFailed, "expected rejected task to fail, got %+v", doneRej)
	for _, want := range []string{"Mac Studio", rejectDir, "not this folder", "Settings -> Devices -> Mac Studio -> Authorized Folders"} {
		tbFailIf(t, !strings.Contains(doneRej.Error, want), "rejected error missing %q: %q", want, doneRej.Error)
	}

	// 4. Non-interactive Routine (and cron trigger) MUST skip approval and return clear Settings guidance immediately.
	tRoutine, err := hubA.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Trigger:  "cron",
		Title:    "Nightly check",
		Prompt:   "check dir",
		DeviceID: "mac-studio",
		Harness:  "claude",
		Workdir:  routineDir,
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	doneRoutine, err := hubA.WaitTask(ctx, tRoutine.ID)
	tbMust(t, err)
	tbFailIf(t, doneRoutine.Status != state.TaskStatusFailed, "expected routine task to fail without approval, got %+v", doneRoutine)
	tbFailIf(t, len(hubA.ListApprovals("")) != 0, "routine must NOT leave pending approvals")
	for _, want := range []string{"Mac Studio", routineDir, "Settings -> Devices -> Mac Studio -> Authorized Folders"} {
		tbFailIf(t, !strings.Contains(doneRoutine.Error, want), "routine error missing %q: %q", want, doneRoutine.Error)
	}
}

func TestHubRemoteWorkspaceAuthPolicyMatrixAndSyncedProjectNonLocking(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	enabled := true
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	allowedDir := filepath.Join(realBase, "allowed")
	otherDir := filepath.Join(realBase, "other-repo")
	tbMust(t, os.MkdirAll(allowedDir, 0o755))
	tbMust(t, os.MkdirAll(otherDir, 0o755))

	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	hubBDir := t.TempDir()
	hubBCfgPath := filepath.Join(hubBDir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(hubBCfgPath), 0o700))
	tbMust(t, os.WriteFile(hubBCfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops"}]}`+"\n"), 0o600))

	hubB, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.ConfigPath = hubBCfgPath
		cfg.ProjectRoot = hubBDir
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "mac-open",
			Name:        "Mac Open",
			Permissions: []string{node.PermAgent, node.PermExec, node.PermFiles},
			Workspaces:  []config.NodeWorkspaceConfig{{ID: "allowed", Name: "Allowed", Path: allowedDir}},
		}
	})
	hubA, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{ID: "predator-a", Name: "Predator A"}
	})
	hubA.RegisterDeviceMeshPeer("mac-open", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("predator-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	// 1. Default RestrictWorkspaces=false; AddNodeWorkspace and RemoveNodeWorkspace MUST NOT enable it.
	tbFailIf(t, hubB.RestrictWorkspaces(), "RestrictWorkspaces must default to false")
	addedWS, _, err := hubB.AddNodeWorkspace(filepath.Join(realBase, "extra-ws"), "Extra")
	tbMust(t, err)
	tbFailIf(t, hubB.RestrictWorkspaces(), "AddNodeWorkspace must never set RestrictWorkspaces=true")
	_, err = hubB.RemoveNodeWorkspace(addedWS.ID)
	tbMust(t, err)
	tbFailIf(t, hubB.RestrictWorkspaces(), "RemoveNodeWorkspace must never set RestrictWorkspaces=true")

	// 2. Matrix on Mesh Turn (restrictWorkspaces=false): auto/plan allow otherDir; ask rejects with workspace_not_authorized.
	peerA := hubA.MeshNode().PeerID()
	for _, tc := range []struct {
		name     string
		restrict bool
		reqMode  string
		maxMode  string
		wantOK   bool
	}{
		{"unrestricted_auto", false, config.PermissionModeAuto, "", true},
		{"unrestricted_plan", false, config.PermissionModePlan, "", true},
		{"unrestricted_ask", false, config.PermissionModeAsk, "", false},
		{"unrestricted_auto_clamped_ask", false, config.PermissionModeAuto, config.PermissionModeAsk, false},
		{"unrestricted_auto_clamped_plan", false, config.PermissionModeAuto, config.PermissionModePlan, true},
		{"restricted_auto", true, config.PermissionModeAuto, "", false},
		{"restricted_ask", true, config.PermissionModeAsk, "", false},
		{"restricted_plan", true, config.PermissionModePlan, "", false},
	} {
		_, err := hubB.SetNodeWorkspaceRestriction(tc.restrict)
		tbMust(t, err)
		hubB.lanesMu.Lock()
		hubB.cfg.Node.MaxPermissionMode = tc.maxMode
		hubB.lanesMu.Unlock()
		pol, err := hubB.authorizeMeshAgentTurn(peerA, &execplane.MeshTurnStartReq{
			TaskID:         "tsk-" + tc.name,
			Workdir:        otherDir,
			PermissionMode: tc.reqMode,
		})
		if tc.wantOK {
			tbFailIf(t, err != nil || pol.AllowedWorkdir != otherDir, "%s: expected allow %q, got pol=%+v err=%v", tc.name, otherDir, pol, err)
		} else {
			tbFailIf(t, !protocol.IsWorkspaceNotAuthorized(err), "%s: expected WorkspaceNotAuthorizedError, got %v", tc.name, err)
		}
	}

	// Reset to unrestricted auto.
	_, err = hubB.SetNodeWorkspaceRestriction(false)
	tbMust(t, err)
	hubB.lanesMu.Lock()
	hubB.cfg.Node.MaxPermissionMode = ""
	hubB.lanesMu.Unlock()

	// 3. Security invariants when unrestricted + auto: "/", relative path, and ".." are STILL hard-rejected without workspace_not_authorized.
	for _, bad := range []string{"/", "rel/path", otherDir + "/../escape"} {
		if _, err := hubB.authorizeMeshAgentTurn(peerA, &execplane.MeshTurnStartReq{
			TaskID:         "tsk-bad",
			Workdir:        bad,
			PermissionMode: config.PermissionModeAuto,
		}); err == nil || protocol.IsWorkspaceNotAuthorized(err) {
			t.Fatalf("unrestricted auto must hard-reject %q without workspace_not_authorized, got %v", bad, err)
		}
	}

	// 4. Empty requested workspace with 0 configured workspaces and !enforceWhitelist falls back to usable default dir instead of no_authorized_workspaces.
	hubB.lanesMu.Lock()
	hubB.cfg.Node.Workspaces = nil
	hubB.lanesMu.Unlock()
	if root, wd, _, _, err := hubB.authorizeMeshWorkspaceWithMode(peerA, "", "", config.PermissionModeAuto, true); err != nil || root == "" || wd == "" {
		t.Fatalf("expected unrestricted empty workspace with 0 workspaces to fall back to default dir, got (%q, %q, %v)", root, wd, err)
	}
	if _, _, _, _, err := hubB.authorizeMeshWorkspaceWithMode(peerA, "", "", config.PermissionModeAsk, true); !protocol.IsWorkspaceNotAuthorized(err) {
		t.Fatalf("expected ask mode empty workspace with 0 workspaces to fail with workspace_not_authorized, got %v", err)
	}

	// 5. RunRemoteShell over Mesh SSH: unrestricted auto succeeds on otherDir; ask mode triggers workspace_check preflight -> WorkspaceNotAuthorizedError!
	resAuto, err := hubA.RunRemoteShell(ctx, "mac-open", execplane.ShellRequest{
		Command:        "pwd",
		Cwd:            otherDir,
		PermissionMode: config.PermissionModeAuto,
	})
	tbFailIf(t, err != nil || resAuto == nil || !resAuto.OK || strings.TrimSpace(resAuto.Output) != otherDir,
		"unrestricted auto RunRemoteShell expected %q, got res=%+v err=%v", otherDir, resAuto, err)

	_, errAsk := hubA.RunRemoteShell(ctx, "mac-open", execplane.ShellRequest{
		Command:        "pwd",
		Cwd:            otherDir,
		PermissionMode: config.PermissionModeAsk,
	})
	tbFailIf(t, !protocol.IsWorkspaceNotAuthorized(errAsk), "ask mode RunRemoteShell on unauthorized dir expected WorkspaceNotAuthorizedError, got %v", errAsk)

	// One-shot grant on hubB unblocks exactly one ask-mode RunRemoteShell call, then subsequent call fails again!
	_, err = hubB.GrantTempWorkspaceOnce(TempWorkspaceGrantRequest{
		Path:       otherDir,
		PeerID:     peerA.String(),
		TTLSeconds: 60,
	})
	tbMust(t, err)
	resAskOnce, err := hubA.RunRemoteShell(ctx, "mac-open", execplane.ShellRequest{
		Command:        "pwd",
		Cwd:            otherDir,
		PermissionMode: config.PermissionModeAsk,
	})
	tbFailIf(t, err != nil || resAskOnce == nil || !resAskOnce.OK, "ask mode RunRemoteShell after one-shot grant failed: res=%+v err=%v", resAskOnce, err)
	_, errAskAgain := hubA.RunRemoteShell(ctx, "mac-open", execplane.ShellRequest{
		Command:        "pwd",
		Cwd:            otherDir,
		PermissionMode: config.PermissionModeAsk,
	})
	tbFailIf(t, !protocol.IsWorkspaceNotAuthorized(errAskAgain), "one-shot grant should be consumed after ask-mode RunRemoteShell, got %v", errAskAgain)

	// 6. SetNodeWorkspaceRestriction persists to bots.json and reflects in NodeSettings + ListNodeWorkspaces.
	snapOn, err := hubB.SetNodeWorkspaceRestriction(true)
	tbMust(t, err)
	tbFailIf(t, !snapOn.RestrictWorkspaces || !hubB.NodeSettings().RestrictWorkspaces, "expected RestrictWorkspaces=true in snapshots")
	diskBytes, err := os.ReadFile(hubBCfgPath)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(diskBytes), `"restrictWorkspaces": true`), "expected restrictWorkspaces=true persisted to bots.json: %s", string(diskBytes))
}
