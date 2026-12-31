package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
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

func TestStartupClusterSyncReadyGateAndBoundedTimeout(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(fh)

	// Hub with configured peer must wait until SignalClusterReconciled.
	cfg := &config.HubConfig{
		SharedDir: filepath.Join(tmp, "_shared"),
		Sync:      &config.SyncConfig{Peers: []config.SyncPeerConfig{{URL: "http://127.0.0.1:19999"}}},
		Bots:      []config.BotConfig{{ID: "ops", Workspace: filepath.Join(tmp, "ws_ops"), Harness: fh.Kind()}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if h.IsClusterSyncReady() {
		t.Fatalf("expected IsClusterSyncReady=false before initial peer reconciliation")
	}

	unblocked := make(chan bool, 1)
	go func() {
		unblocked <- h.WaitClusterSyncReady(context.Background())
	}()

	select {
	case v := <-unblocked:
		t.Fatalf("WaitClusterSyncReady returned prematurely before reconcile signal: %v", v)
	case <-time.After(40 * time.Millisecond):
	}

	h.SignalClusterReconciled()
	select {
	case v := <-unblocked:
		if !v {
			t.Fatalf("expected WaitClusterSyncReady=true after SignalClusterReconciled")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitClusterSyncReady did not unblock after SignalClusterReconciled")
	}
	if !h.IsClusterSyncReady() {
		t.Fatalf("expected IsClusterSyncReady=true after SignalClusterReconciled")
	}

	// Bounded fallback timeout prevents solo surviving node from deadlocking.
	tmp2 := t.TempDir()
	store2, err := state.NewStore(filepath.Join(tmp2, "state2.db"))
	if err != nil {
		t.Fatalf("NewStore 2: %v", err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	cfg2 := &config.HubConfig{
		SharedDir: filepath.Join(tmp2, "_shared"),
		Sync:      &config.SyncConfig{Peers: []config.SyncPeerConfig{{URL: "http://127.0.0.1:19999"}}},
		Bots:      []config.BotConfig{{ID: "ops", Workspace: filepath.Join(tmp2, "ws_ops"), Harness: fh.Kind()}},
	}
	h2 := New(cfg2, store2, nil, reg)
	t.Cleanup(func() { h2.Close() })
	h2.SetClusterReconcileTimeout(80 * time.Millisecond)

	done2 := make(chan bool, 1)
	go func() {
		done2 <- h2.WaitClusterSyncReady(context.Background())
	}()
	select {
	case v := <-done2:
		if !v {
			t.Fatalf("expected bounded fallback timeout to return true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitClusterSyncReady did not fall back on bounded timeout")
	}
	if !h2.IsClusterSyncReady() {
		t.Fatalf("expected IsClusterSyncReady=true after bounded timeout fallback")
	}
}

func TestFourStepOfflineFailoverAndStreamingFreeze(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh, config.BotConfig{ID: "forge", Name: "Forge"})

	nowMs := time.Now().UnixMilli()
	// Step 1/2 setup: peer host "predator" is streaming BOTH a main bot reply
	// and a background worker task.
	task := state.BotTask{
		ID:             "tsk_failover_freeze_1",
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Refactor sync pipeline",
		Prompt:         "Refactor sync pipeline",
		Status:         state.TaskStatusRunning,
		DeviceID:       "predator",
		OriginHost:     "predator",
		Isolation:      state.TaskIsolationWorktree,
		WorktreeBranch: "pebble/refactor-sync",
		WorktreePath:   "/remote/worktrees/tsk_failover_freeze_1",
		UpdatedAt:      time.Now().UTC().Format(state.FixedWidthUTCFormat),
	}
	if _, err := store.CreateBotTask(task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	h.ReconcileRemoteLiveHost(
		"predator",
		[]RemoteBotLiveState{{
			OriginHost: "predator",
			BotID:      "forge",
			Busy:       true,
			UpdatedAt:  nowMs,
			LiveTurn: &LiveTurnStatus{
				TurnID:    "turn-pred-1",
				StartedAt: nowMs - 5000,
				Text:      "Halfway through diagnosing cluster failover...",
			},
		}},
		[]state.BotTask{{
			ID:         task.ID,
			BotID:      task.BotID,
			Status:     state.TaskStatusRunning,
			DeviceID:   "predator",
			OriginHost: "predator",
			LiveText:   "Step 2/4: patched mirror sync, running tests...",
		}},
	)

	// Trigger peer offline failover.
	res := h.HandlePeerHostOffline("predator")
	if len(res.PausedTaskIDs) != 1 || res.PausedTaskIDs[0] != task.ID {
		t.Fatalf("expected task %s paused, got %+v", task.ID, res)
	}

	// Assert 1: Main chat streaming partial prose was frozen and persisted with interrupted metadata.
	msgs, err := store.ListMessages("forge", 20)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var frozenMain *state.ChatMessage
	for i := range msgs {
		if msgs[i].Interrupted && strings.Contains(msgs[i].Text, "Halfway through diagnosing cluster failover...") {
			cp := msgs[i]
			frozenMain = &cp
			break
		}
	}
	if frozenMain == nil {
		t.Fatalf("expected frozen interrupted main assistant message, got %+v", msgs)
	}
	if frozenMain.InterruptedReason != "host_offline" {
		t.Fatalf("frozen main InterruptedReason = %q, want host_offline", frozenMain.InterruptedReason)
	}
	// Remote live status cleared (no infinite spinner).
	if st, err := h.statusOne("forge"); err == nil && st.LiveTurn != nil && st.LiveTurn.Text != "" {
		t.Fatalf("expected remote liveTurn cleared after freeze, got %+v", st.LiveTurn)
	}

	// Assert 2: Sub-task transitioned to paused_offline with frozen live text preserved.
	pausedTask, ok, err := store.GetBotTask(task.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
	}
	if pausedTask.Status != state.TaskStatusPausedOffline {
		t.Fatalf("task status = %q, want paused_offline", pausedTask.Status)
	}
	if !strings.Contains(pausedTask.Output, "Step 2/4: patched mirror sync, running tests...") {
		t.Fatalf("expected frozen task live text persisted to Output, got %q", pausedTask.Output)
	}

	// Assert 3: Main bot woke up with offline host, stopped task inventory, AND explicit worktree_synced status.
	var handoffPrompt string
	waitUntil(t, 3*time.Second, "main bot handoff prompt with worktree_synced", func() bool {
		for _, p := range fh.promptsFor("forge") {
			if strings.Contains(p, task.ID) && strings.Contains(p, "worktree_synced=") {
				handoffPrompt = p
				return true
			}
		}
		return false
	})
	if !strings.Contains(handoffPrompt, "predator") || !strings.Contains(handoffPrompt, "paused_offline") {
		t.Fatalf("handoff prompt missing offline host or paused_offline state:\n%s", handoffPrompt)
	}

	// Assert 4 (Step 4): Original host coming back online does NOT hijack old paused_offline task.
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{OriginHost: "predator", BotID: "forge", Busy: false, UpdatedAt: time.Now().UnixMilli()})
	rechecked, ok, err := store.GetBotTask(task.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask recheck: ok=%v err=%v", ok, err)
	}
	if rechecked.Status != state.TaskStatusPausedOffline {
		t.Fatalf("returning original host must not hijack paused_offline task, got status=%q", rechecked.Status)
	}
}

func TestStaleOver24hWakeupEmitsConfirmationCardAndActions(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh, config.BotConfig{ID: "ops", Name: "Ops"})

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return now })

	// Overdue by 26 hours (>24h threshold).
	staleDue := now.Add(-26 * time.Hour).Format(state.FixedWidthUTCFormat)
	wCancel := state.DeferredWakeup{
		ID:             "wkp_stale_cancel",
		CreatedByBotID: "ops",
		TargetKind:     state.WakeupTargetBot,
		TargetID:       "ops",
		FireAt:         staleDue,
		Prompt:         "Run overdue report A",
		Status:         state.WakeupStatusPending,
		OriginHost:     "mac-mini",
		CreatedAt:      now.Add(-30 * time.Hour).Format(state.FixedWidthUTCFormat),
		UpdatedAt:      now.Add(-30 * time.Hour).Format(state.FixedWidthUTCFormat),
	}
	wRun := state.DeferredWakeup{
		ID:             "wkp_stale_run",
		CreatedByBotID: "ops",
		TargetKind:     state.WakeupTargetBot,
		TargetID:       "ops",
		FireAt:         staleDue,
		Prompt:         "Run overdue report B",
		Status:         state.WakeupStatusPending,
		OriginHost:     "mac-mini",
		CreatedAt:      now.Add(-30 * time.Hour).Format(state.FixedWidthUTCFormat),
		UpdatedAt:      now.Add(-30 * time.Hour).Format(state.FixedWidthUTCFormat),
	}
	if _, err := store.CreateDeferredWakeup(wCancel); err != nil {
		t.Fatalf("CreateDeferredWakeup cancel: %v", err)
	}
	if _, err := store.CreateDeferredWakeup(wRun); err != nil {
		t.Fatalf("CreateDeferredWakeup run: %v", err)
	}

	h.armWakeupTimer(wCancel)
	h.armWakeupTimer(wRun)

	// Neither wakeup may auto-fire!
	if prompts := fh.promptsFor("ops"); len(prompts) != 0 {
		t.Fatalf("overdue >24h wakeup must NOT auto-fire, got prompts=%v", prompts)
	}

	gotCancel, ok, err := store.GetDeferredWakeup(wCancel.ID)
	if err != nil || !ok || gotCancel.Status != state.WakeupStatusPending || gotCancel.TriggerReason != WakeupReasonStaleConfirmPending {
		t.Fatalf("expected stale_confirm_pending state for wCancel, got %+v (ok=%v err=%v)", gotCancel, ok, err)
	}

	// Verify confirmation cards exist with Run now & Cancel actions.
	msgs, err := store.ListMessages("ops", 20)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var cancelCardID, runCardID string
	for _, m := range msgs {
		if m.Card != nil && m.Card.Code == CardCodeStaleWakeupConfirm {
			for _, act := range m.Card.Actions {
				if wid, _ := act.Payload["wakeupId"].(string); wid == wCancel.ID && act.Kind == "stale_wakeup_cancel" {
					cancelCardID = m.Card.ID
				}
				if wid, _ := act.Payload["wakeupId"].(string); wid == wRun.ID && act.Kind == "stale_wakeup_run" {
					runCardID = m.Card.ID
				}
			}
		}
	}
	if cancelCardID == "" || runCardID == "" {
		t.Fatalf("expected stale_wakeup_confirm cards for both wakeups, cancel=%q run=%q", cancelCardID, runCardID)
	}

	// User chooses Cancel on wCancel -> no harness turn triggered.
	if _, err := h.RespondChatCard(context.Background(), cancelCardID, ChatCardRespondRequest{ActionID: "cancel"}); err != nil {
		t.Fatalf("RespondChatCard cancel: %v", err)
	}
	if prompts := fh.promptsFor("ops"); len(prompts) != 0 {
		t.Fatalf("cancelling stale wakeup must not trigger turn, got %v", prompts)
	}

	// User chooses Run now on wRun -> executes wakeup turn!
	if _, err := h.RespondChatCard(context.Background(), runCardID, ChatCardRespondRequest{ActionID: "run_now"}); err != nil {
		t.Fatalf("RespondChatCard run_now: %v", err)
	}
	waitUntil(t, 3*time.Second, "stale_wakeup_run fires wakeup prompt", func() bool {
		for _, p := range fh.promptsFor("ops") {
			if strings.Contains(p, "Run overdue report B") {
				return true
			}
		}
		return false
	})
}

func TestRoutineMidRunOfflineFailoverPortableVsPinned(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh, config.BotConfig{
		ID:   "ops",
		Name: "Ops",
		Schedules: []config.ScheduleConfig{
			{ID: "portable-patrol", Name: "Portable Patrol", EveryMinutes: 30, Prompt: "Check status"},
			{ID: "pinned-browser", Name: "Pinned Browser", EveryMinutes: 30, TargetDevice: "predator", FailoverPolicy: "primary_only", Prompt: "Run browser"},
		},
	})

	var mu sync.Mutex
	var takenOver []string
	takeoverDone := make(chan string, 4)
	h.SetRoutineRunNowHook(func(ctx context.Context, botID, routineID string) error {
		mu.Lock()
		takenOver = append(takenOver, botID+"/"+routineID)
		mu.Unlock()
		takeoverDone <- botID + "/" + routineID
		return nil
	})

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	for _, tc := range []struct {
		id, rid, title string
	}{
		{"tsk_rt_portable", "portable-patrol", "Routine: Portable Patrol"},
		{"tsk_rt_pinned", "pinned-browser", "Routine: Pinned Browser"},
	} {
		if _, err := store.CreateBotTask(state.BotTask{
			ID:          tc.id,
			BotID:       "ops",
			Kind:        state.TaskKindRoutine,
			RoutineID:   tc.rid,
			RoutineName: strings.TrimPrefix(tc.title, "Routine: "),
			Title:       tc.title,
			Prompt:      tc.title,
			Status:      state.TaskStatusRunning,
			DeviceID:    "predator",
			OriginHost:  "predator",
			UpdatedAt:   nowStr,
		}); err != nil {
			t.Fatalf("CreateBotTask %s: %v", tc.id, err)
		}
	}

	h.HandlePeerHostOffline("predator")

	// Portable routine must trigger takeover on online host.
	select {
	case got := <-takeoverDone:
		if got != "ops/portable-patrol" {
			t.Fatalf("unexpected routine takeover target: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for portable routine takeover")
	}

	// Hard-pinned routine must NOT migrate, and must post an explicit interrupted run + notice.
	mu.Lock()
	for _, item := range takenOver {
		if item == "ops/pinned-browser" {
			t.Fatalf("hard-pinned routine must NOT be migrated to another host")
		}
	}
	mu.Unlock()

	pinnedRun, ok := store.LatestRoutineRun("ops", "pinned-browser")
	if !ok || pinnedRun.Status != "interrupted" {
		t.Fatalf("expected pinned routine latest run status=interrupted, got ok=%v run=%+v", ok, pinnedRun)
	}
	msgs, err := store.ListMessages("ops", 20)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundPinnedNotice := false
	for _, m := range msgs {
		if strings.Contains(m.Text, "Pinned Browser") && strings.Contains(m.Text, "predator") {
			foundPinnedNotice = true
			break
		}
	}
	if !foundPinnedNotice {
		t.Fatalf("expected explicit offline notice for hard-pinned routine, got msgs=%+v", msgs)
	}
}

func runGitForTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@local",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestProjectMirrorPeerSyncAntiBackfill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fh := newWakeupTestHarness()

	// Create online hub with project "demo".
	onlineHub, _ := newWakeupTestHub(t, fh, config.BotConfig{ID: "ops"})
	onlineHub.cfg.Node = &config.NodeConfig{ID: "node-online"}
	onlineHub.cfg.Projects = []project.ProjectConfig{{
		ID:    "demo",
		Relay: project.RelayConfig{Mode: project.RelayModeHubMirror, RefNamespace: project.DefaultRefNamespace},
	}}
	onlineMirror, err := onlineHub.mirrors.EnsureMirror(ctx, "demo")
	if err != nil {
		t.Fatalf("EnsureMirror online: %v", err)
	}

	// Create stale rejoining peer mirror served via SmartHTTP.
	peerMirrors := project.NewMirrorManagerFromStateDir(t.TempDir())
	peerMirror, err := peerMirrors.EnsureMirror(ctx, "demo")
	if err != nil {
		t.Fatalf("EnsureMirror peer: %v", err)
	}
	peerHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    peerMirrors,
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
			return project.SmartHTTPAuth{RefNamespace: project.DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	mux := http.NewServeMux()
	mux.Handle("/api/git/", peerHTTP)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// Build repo with C1 -> C2 -> C3.
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, repo, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repo, "f.txt"), []byte("v1\n"), 0o644)
	runGitForTest(t, repo, "add", ".")
	runGitForTest(t, repo, "commit", "-m", "c1")
	c1 := runGitForTest(t, repo, "rev-parse", "HEAD")

	_ = os.WriteFile(filepath.Join(repo, "f.txt"), []byte("v2\n"), 0o644)
	runGitForTest(t, repo, "add", ".")
	runGitForTest(t, repo, "commit", "-m", "c2")
	c2 := runGitForTest(t, repo, "rev-parse", "HEAD")

	// Seed onlineMirror with newer C2 on node-a AND live ref on node-b.
	runGitForTest(t, repo, "push", onlineMirror, c2+":refs/nodes/node-a/heads/main", c2+":refs/nodes/node-b/heads/main")
	// Seed stale peerMirror with older ancestor C1 on node-a ONLY (missing node-b!).
	runGitForTest(t, repo, "push", peerMirror, c1+":refs/nodes/node-a/heads/main")

	// Sync onlineHub from stale peer -> must REJECT C1 backfill and PRESERVE node-b!
	if _, err := onlineHub.SyncProjectMirrorsFromPeer(ctx, srv.URL, ""); err != nil {
		t.Fatalf("SyncProjectMirrorsFromPeer stale: %v", err)
	}
	gotA := runGitForTest(t, onlineMirror, "rev-parse", "--verify", "refs/nodes/node-a/heads/main")
	if gotA != c2 {
		t.Fatalf("anti-backfill failed: refs/nodes/node-a/heads/main = %s, want C2 (%s)", gotA, c2)
	}
	gotB := runGitForTest(t, onlineMirror, "rev-parse", "--verify", "refs/nodes/node-b/heads/main")
	if gotB != c2 {
		t.Fatalf("peer sync must not prune other nodes' refs: node-b = %s, want %s", gotB, c2)
	}

	// Now peer advances to strictly newer C3 -> fast-forward MUST succeed!
	_ = os.WriteFile(filepath.Join(repo, "f.txt"), []byte("v3\n"), 0o644)
	runGitForTest(t, repo, "add", ".")
	runGitForTest(t, repo, "commit", "-m", "c3")
	c3 := runGitForTest(t, repo, "rev-parse", "HEAD")
	runGitForTest(t, repo, "push", peerMirror, "+"+c3+":refs/nodes/node-a/heads/main")

	if _, err := onlineHub.SyncProjectMirrorsFromPeer(ctx, srv.URL, ""); err != nil {
		t.Fatalf("SyncProjectMirrorsFromPeer ff: %v", err)
	}
	gotA2 := runGitForTest(t, onlineMirror, "rev-parse", "--verify", "refs/nodes/node-a/heads/main")
	if gotA2 != c3 {
		t.Fatalf("fast-forward failed: refs/nodes/node-a/heads/main = %s, want C3 (%s)", gotA2, c3)
	}
}

func TestWorktreeGCProtectsPausedOfflineAndUnmergedAndRemoteRefs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fh := newWakeupTestHarness()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, repo, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644)
	runGitForTest(t, repo, "add", ".")
	runGitForTest(t, repo, "commit", "-m", "base")

	h, store := newWakeupTestHub(t, fh, config.BotConfig{ID: "forge", Workspace: repo})

	// 1. Paused-offline worktree must NEVER be pruned or removed without force=true.
	pausedWT := filepath.Join(h.stateDir(), "worktrees", "tsk_paused_offline_1")
	if err := os.MkdirAll(filepath.Dir(pausedWT), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, repo, "worktree", "add", "-b", "pebble/paused-1", pausedWT, "HEAD")
	oldTS := time.Now().UTC().Add(-48 * time.Hour).Format(state.FixedWidthUTCFormat)
	if _, err := store.CreateBotTask(state.BotTask{
		ID:             "tsk_paused_offline_1",
		BotID:          "forge",
		Title:          "Paused task",
		Status:         state.TaskStatusPausedOffline,
		Isolation:      state.TaskIsolationWorktree,
		Workdir:        repo,
		WorktreePath:   pausedWT,
		WorktreeBranch: "pebble/paused-1",
		CreatedAt:      oldTS,
		UpdatedAt:      oldTS,
	}); err != nil {
		t.Fatalf("CreateBotTask paused: %v", err)
	}

	// 2. Orphan worktree with unmerged commit ahead of HEAD must NOT be deleted by background GC.
	unmergedWT := filepath.Join(h.stateDir(), "worktrees", "tsk_orphan_unmerged")
	runGitForTest(t, repo, "worktree", "add", "-b", "pebble/orphan-unmerged", unmergedWT, "HEAD")
	_ = os.WriteFile(filepath.Join(unmergedWT, "feature.txt"), []byte("unmerged work\n"), 0o644)
	runGitForTest(t, unmergedWT, "add", ".")
	runGitForTest(t, unmergedWT, "commit", "-m", "unmerged work")

	// 3. Orphan pebble/* branch referenced by cluster peer remote ref must NOT be deleted by background GC.
	runGitForTest(t, repo, "branch", "pebble/remote-tracked", "HEAD")
	headSHA := runGitForTest(t, repo, "rev-parse", "HEAD")
	runGitForTest(t, repo, "update-ref", "refs/remotes/pebble/node-b/heads/pebble/remote-tracked", headSHA)

	// Run background GC far in the future (past all grace periods).
	res, err := h.runWorktreeGCPassAt(ctx, time.Now().UTC().Add(72*time.Hour), false)
	if err != nil {
		t.Fatalf("runWorktreeGCPassAt: %v", err)
	}
	if _, statErr := os.Stat(pausedWT); statErr != nil {
		t.Fatalf("paused_offline worktree was mistakenly deleted! err=%v res=%+v", statErr, res)
	}
	if _, statErr := os.Stat(unmergedWT); statErr != nil {
		t.Fatalf("orphan worktree with unmerged commit was mistakenly deleted! err=%v res=%+v", statErr, res)
	}
	if _, bErr := runGit(ctx, repo, nil, "show-ref", "--verify", "--quiet", "refs/heads/pebble/remote-tracked"); bErr != nil {
		t.Fatalf("remote-referenced branch pebble/remote-tracked was mistakenly deleted! res=%+v", res)
	}

	// RemoveWorktree without force=true must reject paused_offline.
	if _, rErr := h.RemoveWorktree(ctx, "tsk_paused_offline_1", false); rErr == nil {
		t.Fatalf("RemoveWorktree(force=false) must refuse paused_offline task")
	}
}

func TestWatchdogNoTotalDurationHardCap(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var emitProgress func()
	started := make(chan struct{})
	finish := make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "longalivefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			mu.Lock()
			emitProgress = func() {
				if opts.OnText != nil {
					opts.OnText("heartbeat progress\n")
				}
			}
			mu.Unlock()
			close(started)
			select {
			case <-finish:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "completed cleanly"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Long running active build",
		Prompt:   "Keep working steadily",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}

	// Advance virtual clock across 6 hours (>10x defaultTaskHardStopThreshold) while
	// emitting progress every 5 minutes (< defaultTaskStallThreshold).
	for i := 0; i < 72; i++ {
		clk.Advance(5 * time.Minute)
		mu.Lock()
		fn := emitProgress
		mu.Unlock()
		if fn != nil {
			fn()
		}
		h.CheckStalledTasksAt(clk.Now())
	}

	got, ok, err := st.GetBotTask(tk.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask: ok=%v err=%v", ok, err)
	}
	if got.Status != state.TaskStatusRunning {
		t.Fatalf("healthy active task must NEVER hit a total-duration cap; got status=%q", got.Status)
	}
	if got.StalledAt != "" || got.StallAlertCardID != "" {
		t.Fatalf("healthy active task must not have stall alert, got stalledAt=%q card=%q", got.StalledAt, got.StallAlertCardID)
	}

	close(finish)
}
