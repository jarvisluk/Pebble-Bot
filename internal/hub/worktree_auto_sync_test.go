package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newSmartHTTPMirrorServer(t *testing.T, h *Hub, token string) *httptest.Server {
	t.Helper()
	gitHandler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    h.Mirrors(),
		PathPrefix: "/api/git/",
		AutoEnsure: true,
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
				return project.SmartHTTPAuth{}, project.ErrWriteForbidden
			}
			return project.SmartHTTPAuth{RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
		},
		OnPush: h.OnMirrorPush,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/projects/mirrors/digests", func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"digests": h.ProjectMirrorDigests()})
	})
	mux.Handle("/api/git/", gitHandler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func wtWaitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-timer.C:
			if cond() {
				return
			}
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestWorktreeAutoSyncContinuousAndOfflineFailoverDiffTakeoverLand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	// Prepare two hosts with the same synced project repo (zero manual push/pull!).
	repoA := filepath.Join(tmp, "host-a-repo")
	rootSHA := initHubTestRepo(t, repoA, "README.md", "v1\n")
	tbMust(t, os.WriteFile(filepath.Join(repoA, ".gitignore"), []byte("ignored.log\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(repoA, "legacy.txt"), []byte("old file\n"), 0o644))
	runHubTestGit(t, repoA, "add", ".gitignore", "legacy.txt")
	runHubTestGit(t, repoA, "commit", "-m", "add gitignore and legacy")
	baseHeadA := runHubTestGit(t, repoA, "rev-parse", "HEAD")

	repoB := filepath.Join(tmp, "host-b-repo")
	runHubTestGit(t, tmp, "clone", repoA, repoB)

	hA, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a", Name: "Host A"}
	})
	hB, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b", Name: "Host B"}
	})
	const peerTok = "sync-secret-tok"
	srvB := newSmartHTTPMirrorServer(t, hB, peerTok)

	// Wire Host A mirror push -> Host B mirror automatically (mirrors live peer replication).
	hA.SetPeerMirrorPushFunc(func(pctx context.Context, projectID, refNamespace, sourceNodeID string) {
		_ = hA.PushProjectMirrorToPeer(pctx, srvB.URL, peerTok, projectID, refNamespace, sourceNodeID)
	})
	hA.SetProjectSyncIntervals(30*time.Millisecond, 30*time.Millisecond, 30*time.Second)
	hB.SetProjectSyncIntervals(30*time.Millisecond, 30*time.Millisecond, 30*time.Second)

	// Register the same project on both hubs with ShadowWIP=false (linked worktrees MUST still auto-sync!).
	_, err := hA.AddProject(ctx, ProjectCreateRequest{
		ID:           "proj-ha",
		Name:         "HA Project",
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoA},
	})
	tbFailIf(t, err != nil, "hA.AddProject: %v", err)
	_, err = hB.AddProject(ctx, ProjectCreateRequest{
		ID:           "proj-ha",
		Name:         "HA Project",
		RootCommit:   rootSHA,
		InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoB},
	})
	tbFailIf(t, err != nil, "hB.AddProject: %v", err)

	// Start task 1 in an isolated worktree on Host A.
	task1 := state.BotTask{
		ID:        "tsk_wt_ha_1",
		BotID:     "ops",
		Kind:      state.TaskKindWorker,
		Title:     "Offline Takeover Task",
		Prompt:    "implement feature",
		Status:    state.TaskStatusRunning,
		DeviceID:  "local",
		Harness:   "fake",
		ProjectID: "proj-ha",
		Workdir:   repoA,
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliveryWake,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	tbMust(t, hA.prepareTaskIsolation(ctx, &task1, false, false, "", "proj-ha", "", "pebble/feat-ha-1"))
	tbFailIf(t, task1.WorktreePath == "" || task1.WorktreeBranch != "pebble/feat-ha-1", "unexpected task1 worktree: %+v", task1)

	// Make a commit AND uncommitted additions, modifications, deletions, and ignored/sensitive files inside Host A's worktree.
	tbMust(t, os.WriteFile(filepath.Join(task1.WorktreePath, "committed.go"), []byte("package ha\n// committed\n"), 0o644))
	runHubTestGit(t, task1.WorktreePath, "add", "committed.go")
	runHubTestGit(t, task1.WorktreePath, "commit", "-m", "worktree commit 1")
	commit1SHA := runHubTestGit(t, task1.WorktreePath, "rev-parse", "HEAD")

	tbMust(t, os.WriteFile(filepath.Join(task1.WorktreePath, "uncommitted.go"), []byte("package ha\n// uncommitted\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(task1.WorktreePath, "README.md"), []byte("v2 modified in wt\n"), 0o644))
	tbMust(t, os.Remove(filepath.Join(task1.WorktreePath, "legacy.txt")))
	tbMust(t, os.WriteFile(filepath.Join(task1.WorktreePath, "ignored.log"), []byte("ignore me\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(task1.WorktreePath, ".env"), []byte("SECRET=nope\n"), 0o644))

	// Wait for Host A's continuous project sync loop to automatically sync the worktree commits, WIP, and base ref to Host B!
	wtWaitUntil(t, 6*time.Second, "Host B receives auto-synced worktree commits, WIP, and base ref", func() bool {
		snap, serr := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
			RepoDir:      repoB,
			IsBareMirror: false,
			SourceNodeID: "host-a",
			TaskID:       task1.ID,
			Branch:       task1.WorktreeBranch,
		})
		return serr == nil && snap != nil && snap.Found && snap.BaseSHA == baseHeadA && snap.HeadSHA == commit1SHA && snap.HasUncommittedWIP
	})

	// Simulate sudden power-off of Host A: stop Host A and delete Host A's entire directory!
	hA.Close()
	tbMust(t, os.RemoveAll(repoA))
	tbMust(t, os.RemoveAll(task1.WorktreePath))

	// Register the offline task (and a Ripple pointing to it) in Host B's ledger as originating on now-offline "host-a".
	offlineTask := task1
	offlineTask.DeviceID = "host-a"
	offlineTask.Status = state.TaskStatusFailed
	offlineTask.RecoveryState = state.TaskRecoveryDeviceOffline
	offlineTask.Error = "remote device offline"
	offlineTask.Workdir = "/offline/host-a/repo"
	offlineTask.WorktreePath = "/offline/host-a/worktrees/" + task1.ID
	_, err = hB.store.CreateBotTask(offlineTask)
	tbMust(t, err)

	// Also create a Ripple containing this task so GetRippleMemberDiff is tested end-to-end.
	rip := state.Ripple{
		ID:        "rpl_ha_offline_1",
		BotID:     "ops",
		Title:     "HA Offline Ripple",
		Goal:      "verify ripple diff on offline host",
		Status:    state.RippleStatusActive,
		ProjectID: "proj-ha",
		Workdir:   repoB,
		DeviceID:  "local",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	_, err = hB.store.CreateRipple(rip)
	tbMust(t, err)
	offlineTask.RippleID = rip.ID
	offlineTask.Alias = "worker-a"
	tbMust(t, hB.store.UpdateBotTask(offlineTask))

	// 1. Task hydration must surface WorktreeSync offline replica & last-second unsynced tail warning.
	hydrated, err := hB.GetTask(offlineTask.ID)
	tbFailIf(t, err != nil || hydrated == nil, "hB.GetTask: %v", err)
	tbFailIf(t, hydrated.WorktreeSync == nil || !hydrated.WorktreeSync.OriginOffline || !hydrated.WorktreeSync.MayHaveUnsyncedTail, "expected WorktreeSync offline warning on task, got %+v", hydrated.WorktreeSync)
	tbFailIf(t, hydrated.WorktreeSync.WarningCode != state.WorktreeSyncWarningOfflineUnsyncedTail || !strings.Contains(hydrated.WorktreeSync.Warning, "host-a"), "unexpected WorktreeSync warning: %+v", hydrated.WorktreeSync)
	tbFailIf(t, !strings.Contains(hydrated.RecoverySummary, "unsynced"), "expected RecoverySummary to include unsynced tail warning, got %q", hydrated.RecoverySummary)

	// 2. GetTaskDiff AND GetRippleMemberDiff must succeed seamlessly on Host B while Host A is offline!
	diffRes, err := hB.GetTaskDiff(ctx, offlineTask.ID)
	tbFailIf(t, err != nil || diffRes == nil, "hB.GetTaskDiff on offline task failed: %v", err)
	tbFailIf(t, diffRes.WorktreeSync == nil || !diffRes.WorktreeSync.OriginOffline || !diffRes.WorktreeSync.MayHaveUnsyncedTail, "expected WorktreeSync warning on diff: %+v", diffRes.WorktreeSync)
	gotFiles := make(map[string]string, len(diffRes.Files))
	for _, f := range diffRes.Files {
		gotFiles[f.Path] = f.Status
	}
	for path, want := range map[string]string{
		"committed.go":   "A",
		"uncommitted.go": "A",
		"README.md":      "M",
		"legacy.txt":     "D",
	} {
		if gotFiles[path] != want {
			t.Fatalf("offline GetTaskDiff missing/wrong file %q (want %q), got %+v", path, want, gotFiles)
		}
	}
	if _, leaked := gotFiles[".env"]; leaked {
		t.Fatalf(".env leaked into offline diff")
	}
	if _, leaked := gotFiles["ignored.log"]; leaked {
		t.Fatalf("ignored.log leaked into offline diff")
	}

	ripDiff, err := hB.GetRippleMemberDiff(ctx, rip.ID, "worker-a")
	tbFailIf(t, err != nil || ripDiff == nil || len(ripDiff.Files) != 4, "GetRippleMemberDiff failed: res=%+v err=%v", ripDiff, err)

	// 3. Direct LandTask to main directly from synced replica (WITHOUT needing Host A online or manual takeover!).
	offlineLandTask := offlineTask
	offlineLandTask.ID = "tsk_wt_ha_direct_land"
	offlineLandTask.RippleID = ""
	offlineLandTask.Alias = ""
	offlineLandTask.LandToMain = true
	_, err = hB.store.CreateBotTask(offlineLandTask)
	tbMust(t, err)
	// Copy base ref for the second task ID in repoB so its base matches too.
	runHubTestGit(t, repoB, "update-ref", "refs/remotes/pebble/host-a/tasks/base/tsk_wt_ha_direct_land", baseHeadA)

	landRes, err := hB.LandTaskWithOptions(ctx, offlineLandTask.ID, TaskLandOptions{LandToMain: true, RemoveWorktree: true})
	tbFailIf(t, err != nil || landRes == nil || !landRes.Landed, "direct offline LandTask failed: res=%+v err=%v", landRes, err)
	tbFailIf(t, landRes.WorktreeSync == nil || !landRes.WorktreeSync.OriginOffline || !landRes.WorktreeSync.MayHaveUnsyncedTail, "expected WorktreeSync warning on LandResult: %+v", landRes.WorktreeSync)

	// Verify Host B's main repo received ALL committed + uncommitted added/modified/deleted changes!
	if raw, err := os.ReadFile(filepath.Join(repoB, "committed.go")); err != nil || !strings.Contains(string(raw), "// committed") {
		t.Fatalf("committed.go not landed onto Host B: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(repoB, "uncommitted.go")); err != nil || !strings.Contains(string(raw), "// uncommitted") {
		t.Fatalf("uncommitted.go not landed onto Host B: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(repoB, "README.md")); err != nil || strings.TrimSpace(string(raw)) != "v2 modified in wt" {
		t.Fatalf("README.md not landed onto Host B: %q err=%v", string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(repoB, "legacy.txt")); !os.IsNotExist(err) {
		t.Fatalf("legacy.txt deletion not landed onto Host B: err=%v", err)
	}

	// Reset Host B's main working tree to clean base so we can also verify TakeoverTaskWorktree + continue dev!
	runHubTestGit(t, repoB, "reset", "--hard", baseHeadA)
	runHubTestGit(t, repoB, "clean", "-ffd")

	// 4. TakeoverTaskWorktree on Host B: materializes live worktree with commit history + uncommitted files, then continues dev!
	takeoverRes, err := hB.TakeoverTaskWorktree(ctx, offlineTask.ID)
	tbFailIf(t, err != nil || takeoverRes == nil, "TakeoverTaskWorktree failed: %v", err)
	tbFailIf(t, !takeoverRes.RestoredDirtyWT || takeoverRes.HeadSHA != commit1SHA, "unexpected takeover result: %+v", takeoverRes)
	tbFailIf(t, takeoverRes.WorktreeSync == nil || takeoverRes.WorktreeSync.State != state.WorktreeSyncStateTakenOver || !takeoverRes.WorktreeSync.MayHaveUnsyncedTail, "unexpected takeover WorktreeSync: %+v", takeoverRes.WorktreeSync)

	// Verify live materialized worktree has commit1 + uncommitted edits, then add another edit on Host B!
	if gotHead := runHubTestGit(t, takeoverRes.WorktreePath, "rev-parse", "HEAD"); gotHead != commit1SHA {
		t.Fatalf("taken-over worktree HEAD=%s, want %s", gotHead, commit1SHA)
	}
	tbMust(t, os.WriteFile(filepath.Join(takeoverRes.WorktreePath, "continued_on_b.go"), []byte("package ha\n// continued on host-b\n"), 0o644))

	continuedDiff, err := hB.GetTaskDiff(ctx, offlineTask.ID)
	tbFailIf(t, err != nil || continuedDiff == nil, "GetTaskDiff after takeover continuation failed: %v", err)
	contFiles := make(map[string]string, len(continuedDiff.Files))
	for _, f := range continuedDiff.Files {
		contFiles[f.Path] = f.Status
	}
	if contFiles["committed.go"] != "A" || contFiles["uncommitted.go"] != "A" || contFiles["continued_on_b.go"] != "A" || contFiles["README.md"] != "M" || contFiles["legacy.txt"] != "D" {
		t.Fatalf("expected all 5 files in continued diff after takeover, got %+v", contFiles)
	}

	// 5. SendToTask on another offline task must automatically materialize its worktree on Host B and run locally!
	offlineSendTask := offlineTask
	offlineSendTask.ID = "tsk_wt_ha_send_takeover"
	offlineSendTask.RippleID = ""
	offlineSendTask.Alias = ""
	offlineSendTask.DeviceID = "host-a"
	offlineSendTask.Status = state.TaskStatusWaiting
	offlineSendTask.RecoveryState = state.TaskRecoveryDeviceOffline
	offlineSendTask.Workdir = "/offline/host-a/repo"
	offlineSendTask.WorktreePath = "/offline/host-a/worktrees/" + offlineSendTask.ID
	_, err = hB.store.CreateBotTask(offlineSendTask)
	tbMust(t, err)
	runHubTestGit(t, repoB, "update-ref", "refs/remotes/pebble/host-a/tasks/base/tsk_wt_ha_send_takeover", baseHeadA)

	sentTask, _, err := hB.SendToTaskWithReceipt(ctx, offlineSendTask.ID, "finish the remaining unit test", TaskSendOptions{})
	tbFailIf(t, err != nil || sentTask == nil, "SendToTask auto-takeover on offline host failed: %v", err)
	tbFailIf(t, sentTask.DeviceID != "local", "expected SendToTask takeover to rebind DeviceID to local, got %q", sentTask.DeviceID)
	tbFailIf(t, sentTask.WorktreeSync == nil || sentTask.WorktreeSync.State != state.WorktreeSyncStateTakenOver || !sentTask.WorktreeSync.MayHaveUnsyncedTail, "expected taken_over WorktreeSync after SendToTask, got %+v", sentTask.WorktreeSync)
	// Wait for the fake harness run on Host B to settle before test cleanup.
	wtWaitUntil(t, 4*time.Second, "taken-over SendToTask turn completes on Host B", func() bool {
		cur, gErr := hB.GetTask(offlineSendTask.ID)
		return gErr == nil && cur != nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted)
	})
}

// TestPausedOfflineWorktreeFullLifecycleDiffLandTakeoverSendResume verifies all
// #100 B-class workflows specifically for status="paused_offline" tasks (even when
// RecoveryState is empty, ensuring no path only checks TaskRecoveryDeviceOffline):
// GetTaskDiff, GetRippleMemberDiff, direct LandTaskWithOptions, TakeoverTaskWorktree,
// SendToTaskWithReceipt, and ResumeInterruptedTask.
func TestPausedOfflineWorktreeFullLifecycleDiffLandTakeoverSendResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	repoA := filepath.Join(tmp, "repo-a")
	baseSHA := initHubTestRepo(t, repoA, "README.md", "base\n")
	repoB := filepath.Join(tmp, "repo-b")
	runHubTestGit(t, tmp, "clone", repoA, repoB)

	hA, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-a", Name: "Host A"}
	})
	hB, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "host-b", Name: "Host B"}
	})

	const tok = "paused-offline-tok"
	srvB := newSmartHTTPMirrorServer(t, hB, tok)
	hA.SetPeerMirrorPushFunc(func(pctx context.Context, projectID, refNamespace, sourceNodeID string) {
		_ = hA.PushProjectMirrorToPeer(pctx, srvB.URL, tok, projectID, refNamespace, sourceNodeID)
	})
	hA.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, 60*time.Second)
	hB.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, 60*time.Second)

	_, err := hA.AddProject(ctx, ProjectCreateRequest{ID: "proj-po", Name: "PO", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoA}})
	tbMust(t, err)
	_, err = hB.AddProject(ctx, ProjectCreateRequest{ID: "proj-po", Name: "PO", RootCommit: baseSHA, InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoB}})
	tbMust(t, err)

	wtPathA := filepath.Join(hA.stateDir(), "worktrees", "tsk_po_base")
	tbMust(t, os.MkdirAll(filepath.Dir(wtPathA), 0o755))
	runHubTestGit(t, repoA, "worktree", "add", "-b", "pebble/po-work", wtPathA, baseSHA)
	runHubTestGit(t, repoA, "update-ref", taskBaseRefName("tsk_po_base"), baseSHA)
	tbMust(t, os.WriteFile(filepath.Join(wtPathA, "feature.go"), []byte("package po\n// committed\n"), 0o644))
	runHubTestGit(t, wtPathA, "add", "feature.go")
	runHubTestGit(t, wtPathA, "commit", "--no-verify", "-m", "feat: add feature")
	commitSHA := runHubTestGit(t, wtPathA, "rev-parse", "HEAD")
	tbMust(t, os.WriteFile(filepath.Join(wtPathA, "wip.go"), []byte("package po\n// uncommitted\n"), 0o644))

	wtWaitUntil(t, 6*time.Second, "Host B receives synced worktree", func() bool {
		snap, serr := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
			RepoDir: repoB, SourceNodeID: "host-a", TaskID: "tsk_po_base", Branch: "pebble/po-work",
		})
		return serr == nil && snap != nil && snap.Found && snap.HeadSHA == commitSHA && snap.HasUncommittedWIP
	})

	hA.Close()
	tbMust(t, os.RemoveAll(repoA))
	tbMust(t, os.RemoveAll(wtPathA))

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	rip, err := hB.store.CreateRipple(state.Ripple{
		ID: "rpl_po_1", BotID: "ops", Title: "PO Ripple", Goal: "test", Status: state.RippleStatusActive,
		ProjectID: "proj-po", Workdir: repoB, DeviceID: "local", CreatedAt: nowStr, UpdatedAt: nowStr,
	})
	tbMust(t, err)

	makePausedTask := func(id, deviceID, rippleID, alias string) state.BotTask {
		tk := state.BotTask{
			ID: id, BotID: "ops", Kind: state.TaskKindWorker, Title: id, Prompt: "continue work",
			Status: state.TaskStatusPausedOffline, RecoveryState: "", // intentionally blank RecoveryState to verify status="paused_offline" alone works
			DeviceID: deviceID, OriginHost: "host-a", ProjectID: "proj-po",
			Workdir: "/offline/host-a/repo", Isolation: state.TaskIsolationWorktree,
			WorktreePath: "/offline/host-a/worktrees/" + id, WorktreeBranch: "pebble/po-work",
			BaseRef: taskBaseRefName(id), RippleID: rippleID, Alias: alias,
			Delivery: state.TaskDeliverySilent, CreatedAt: nowStr, UpdatedAt: nowStr,
		}
		_, cerr := hB.store.CreateBotTask(tk)
		tbMust(t, cerr)
		runHubTestGit(t, repoB, "update-ref", "refs/remotes/pebble/host-a/tasks/base/"+id, baseSHA)
		return tk
	}

	// 1. GetTaskDiff & GetRippleMemberDiff on paused_offline task (remote deviceID AND synced local deviceID with OriginHost="host-a").
	diffTask := makePausedTask("tsk_po_diff", "host-a", rip.ID, "po-worker")
	dRes, err := hB.GetTaskDiff(ctx, diffTask.ID)
	tbFailIf(t, err != nil || dRes == nil || len(dRes.Files) != 2, "paused_offline GetTaskDiff failed: res=%+v err=%v", dRes, err)
	rRes, err := hB.GetRippleMemberDiff(ctx, rip.ID, "po-worker")
	tbFailIf(t, err != nil || rRes == nil || len(rRes.Files) != 2, "paused_offline GetRippleMemberDiff failed: res=%+v err=%v", rRes, err)

	syncedLocalTask := makePausedTask("tsk_po_synced_local", "local", "", "")
	dLocalRes, err := hB.GetTaskDiff(ctx, syncedLocalTask.ID)
	tbFailIf(t, err != nil || dLocalRes == nil || len(dLocalRes.Files) != 2, "paused_offline synced-local GetTaskDiff failed: res=%+v err=%v", dLocalRes, err)

	// 2. Direct LandTaskWithOptions on paused_offline task.
	landTask := makePausedTask("tsk_po_land", "host-a", "", "")
	lRes, err := hB.LandTaskWithOptions(ctx, landTask.ID, TaskLandOptions{LandToMain: true, RemoveWorktree: true})
	tbFailIf(t, err != nil || lRes == nil || !lRes.Landed, "paused_offline LandTaskWithOptions failed: res=%+v err=%v", lRes, err)
	if _, statErr := os.Stat(filepath.Join(repoB, "wip.go")); statErr != nil {
		t.Fatalf("expected wip.go landed from paused_offline task: %v", statErr)
	}
	runHubTestGit(t, repoB, "reset", "--hard", baseSHA)
	runHubTestGit(t, repoB, "clean", "-ffd")

	// 3. TakeoverTaskWorktree on paused_offline task transitions status to waiting and rebinds to local.
	toTask := makePausedTask("tsk_po_takeover", "host-a", "", "")
	toRes, err := hB.TakeoverTaskWorktree(ctx, toTask.ID)
	tbFailIf(t, err != nil || toRes == nil || !toRes.RestoredDirtyWT, "paused_offline TakeoverTaskWorktree failed: res=%+v err=%v", toRes, err)
	afterTo, err := hB.GetTask(toTask.ID)
	tbFailIf(t, err != nil || afterTo.Status != state.TaskStatusWaiting || afterTo.DeviceID != "local", "expected waiting/local after takeover, got %+v err=%v", afterTo, err)

	// 4. SendToTaskWithReceipt on paused_offline task seamlessly materializes and executes locally.
	sendTask := makePausedTask("tsk_po_send", "host-a", "", "")
	sent, _, err := hB.SendToTaskWithReceipt(ctx, sendTask.ID, "finish paused_offline task", TaskSendOptions{})
	tbFailIf(t, err != nil || sent == nil || sent.DeviceID != "local", "paused_offline SendToTaskWithReceipt failed: res=%+v err=%v", sent, err)
	wtWaitUntil(t, 4*time.Second, "paused_offline SendToTask settles", func() bool {
		cur, gErr := hB.GetTask(sendTask.ID)
		return gErr == nil && cur != nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted)
	})

	// 5. ResumeInterruptedTask on paused_offline task seamlessly materializes and resumes locally.
	resumeTask := makePausedTask("tsk_po_resume", "host-a", "", "")
	resumed, err := hB.ResumeInterruptedTask(ctx, resumeTask.ID)
	tbFailIf(t, err != nil || resumed == nil || resumed.DeviceID != "local", "paused_offline ResumeInterruptedTask failed: res=%+v err=%v", resumed, err)
	wtWaitUntil(t, 4*time.Second, "paused_offline ResumeInterruptedTask settles", func() bool {
		cur, gErr := hB.GetTask(resumeTask.ID)
		return gErr == nil && cur != nil && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusCompleted)
	})
}

func TestWorktreeAutoSyncTwoHubsMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	repoA := filepath.Join(tmp, "hub-a-repo")
	rootSHA := initHubTestRepo(t, repoA, "app.go", "package app\n")
	repoB := filepath.Join(tmp, "hub-b-repo")
	runHubTestGit(t, tmp, "clone", repoA, repoB)

	hA, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-a", Name: "Hub A"}
	})
	hB, _ := newTaskTestHub(t, &taskTestHarness{kind: "fake"}, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-b", Name: "Hub B"}
	})

	const tok = "two-hub-conv-tok"
	srvA := newSmartHTTPMirrorServer(t, hA, tok)
	srvB := newSmartHTTPMirrorServer(t, hB, tok)

	var aToBPushes, bToAPushes atomic.Int32
	hA.SetPeerMirrorPushFunc(func(pctx context.Context, projectID, refNamespace, sourceNodeID string) {
		if err := hA.PushProjectMirrorToPeer(pctx, srvB.URL, tok, projectID, refNamespace, sourceNodeID); err == nil {
			aToBPushes.Add(1)
		}
	})
	hB.SetPeerMirrorPushFunc(func(pctx context.Context, projectID, refNamespace, sourceNodeID string) {
		if err := hB.PushProjectMirrorToPeer(pctx, srvA.URL, tok, projectID, refNamespace, sourceNodeID); err == nil {
			bToAPushes.Add(1)
		}
	})
	hA.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, 60*time.Second)
	hB.SetProjectSyncIntervals(40*time.Millisecond, 40*time.Millisecond, 60*time.Second)

	_, err := hA.AddProject(ctx, ProjectCreateRequest{ID: "conv-proj", Name: "Conv", InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoA}})
	tbFailIf(t, err != nil, "hA.AddProject: %v", err)
	_, err = hB.AddProject(ctx, ProjectCreateRequest{ID: "conv-proj", Name: "Conv", RootCommit: rootSHA, InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoB}})
	tbFailIf(t, err != nil, "hB.AddProject: %v", err)

	// Create dirty worktree on Hub A.
	wtA := filepath.Join(tmp, "wt-a")
	runHubTestGit(t, repoA, "worktree", "add", "-b", "pebble/conv-wt", wtA, "HEAD")
	tbMust(t, os.WriteFile(filepath.Join(wtA, "wip.go"), []byte("package app\n// live wip\n"), 0o644))

	// Wait for Hub B to receive the synced worktree WIP.
	wtWaitUntil(t, 6*time.Second, "Hub B receives Hub A worktree WIP", func() bool {
		snap, serr := project.ResolveSyncedTaskWorktree(ctx, project.ResolveSyncedTaskWorktreeOptions{
			RepoDir:      repoB,
			IsBareMirror: false,
			SourceNodeID: "hub-a",
			Branch:       "pebble/conv-wt",
		})
		return serr == nil && snap != nil && snap.Found && snap.HasUncommittedWIP
	})

	// Run 3 explicit standby mirror sync rounds between Hub A and Hub B and assert strict convergence (0 synced delta).
	// Wait briefly for any in-flight auto-FF head push from Hub B to settle first.
	wtWaitUntil(t, 4*time.Second, "mirror digests stabilize across both hubs", func() bool {
		_, _ = hA.SyncProjectMirrorsFromPeer(ctx, srvB.URL, tok)
		_, _ = hB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, tok)
		dA := hA.ProjectMirrorDigests()["conv-proj"]
		dB := hB.ProjectMirrorDigests()["conv-proj"]
		return dA != "" && dA == dB
	})

	stableDigest := hA.ProjectMirrorDigests()["conv-proj"]
	pushesABefore := aToBPushes.Load()
	pushesBBefore := bToAPushes.Load()

	for round := 1; round <= 3; round++ {
		sA, errA := hA.SyncProjectMirrorsFromPeer(ctx, srvB.URL, tok)
		sB, errB := hB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, tok)
		if errA != nil || errB != nil || sA != 0 || sB != 0 {
			t.Fatalf("round %d: expected 0 mirror sync transfers after convergence, got sA=%d errA=%v sB=%d errB=%v", round, sA, errA, sB, errB)
		}
		if dA, dB := hA.ProjectMirrorDigests()["conv-proj"], hB.ProjectMirrorDigests()["conv-proj"]; dA != stableDigest || dB != stableDigest {
			t.Fatalf("round %d: mirror digests drifted: dA=%s dB=%s want=%s", round, dA, dB, stableDigest)
		}
	}
	if aToBPushes.Load() != pushesABefore || bToAPushes.Load() != pushesBBefore {
		t.Fatalf("unexpected peer mirror pushes during idle convergence rounds: A %d->%d, B %d->%d", pushesABefore, aToBPushes.Load(), pushesBBefore, bToAPushes.Load())
	}
}
