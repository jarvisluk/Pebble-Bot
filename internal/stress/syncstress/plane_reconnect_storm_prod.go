package syncstress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type prodStormPushSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
}

func (s *prodStormPushSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	return nil
}

func (s *prodStormPushSender) Mode() string { return "syncstress-mock" }

func (s *prodStormPushSender) list() []push.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]push.SendRequest, len(s.reqs))
	copy(out, s.reqs)
	return out
}

type prodStormHarness struct {
	kind            string
	injectedAuthErr string

	mu                  sync.Mutex
	mainPrompts         []string
	autoRestartedTasks  []string
	mainWakeCh          chan string
}

func newProdStormHarness(kind, injectedAuthErr string) *prodStormHarness {
	return &prodStormHarness{
		kind:            kind,
		injectedAuthErr: injectedAuthErr,
		mainWakeCh:      make(chan string, 16),
	}
}

func (h *prodStormHarness) Kind() string                             { return h.kind }
func (h *prodStormHarness) Label() string                            { return strings.ToUpper(h.kind) }
func (h *prodStormHarness) Models(context.Context) ([]string, error) { return []string{"default"}, nil }
func (h *prodStormHarness) Binary() string                           { return h.kind }
func (h *prodStormHarness) Close()                                   {}
func (h *prodStormHarness) Available(context.Context) (bool, string) { return true, "" }
func (h *prodStormHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	taskID := ""
	if opts.MCPEnv != nil {
		taskID = strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"])
	}
	if taskID == "" && opts.ExtraEnv != nil {
		taskID = strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
	}
	h.mu.Lock()
	if taskID != "" {
		h.autoRestartedTasks = append(h.autoRestartedTasks, taskID)
		h.mu.Unlock()
		return nil, errors.New(h.injectedAuthErr)
	}
	h.mainPrompts = append(h.mainPrompts, opts.Prompt)
	h.mu.Unlock()
	select {
	case h.mainWakeCh <- opts.Prompt:
	default:
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess-prod-storm",
		Text:      "NO_REPLY",
	}, nil
}

func (h *prodStormHarness) snapshot() (mainPrompts, autoRestarted []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	mainPrompts = append([]string(nil), h.mainPrompts...)
	autoRestarted = append([]string(nil), h.autoRestartedTasks...)
	return mainPrompts, autoRestarted
}

// ProductionReconnectStormHandler wires the real production Hub startup
// recovery (prepareInFlightStartupSettlement + cluster reconcile-before-wake +
// SyncMeshLedger) and real push.Manager alert folding directly into the
// RunLedgerRebootReconnectAuthStorm chaos scenario.
func ProductionReconnectStormHandler(ctx context.Context, in ReconnectStormInput) (ReconnectStormOutcome, error) {
	var out ReconnectStormOutcome
	if in.LocalStore == nil || in.LocalLog == nil || in.SurvivingLog == nil {
		return out, errors.New("reconnect storm input missing store or eventlog")
	}

	// Register an active iOS push target in the real SQLite store so push.Manager
	// executes its full alert formatting, folding, and dispatch pipeline.
	_ = in.LocalStore.GetOrCreateHostID(in.ReconnectingHostID)
	if err := in.LocalStore.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-syncstress",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "stress-push-token",
		Enabled:   true,
	}); err != nil {
		return out, fmt.Errorf("upsert push device: %w", err)
	}

	hubDir, err := os.MkdirTemp("", "pebble-syncstress-prod-hub-*")
	if err != nil {
		return out, fmt.Errorf("mktemp hub dir: %w", err)
	}
	defer os.RemoveAll(hubDir)

	stormHarness := newProdStormHarness(in.HarnessKind, in.InjectedAuthErr)
	reg := harness.NewRegistry()
	reg.Register(stormHarness)

	cfg := &config.HubConfig{
		ProjectRoot: hubDir,
		SharedDir:   filepath.Join(hubDir, "workspaces", "_shared"),
		StateFile:   filepath.Join(hubDir, "state", "sessions.json"),
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "mac-mini", Label: "Mac mini", URL: "http://127.0.0.1:1"},
			},
		},
		Bots: []config.BotConfig{
			{
				ID:        in.MainBotID,
				Name:      in.MainBotLabel,
				Harness:   in.HarnessKind,
				Workspace: filepath.Join(hubDir, "workspaces", in.MainBotID),
			},
		},
	}

	// Boot real production Hub in cluster mode. prepareInFlightStartupSettlement
	// pauses all pre-crash tasks without restarting any of them, and
	// scheduleRestartPausedTasksNotification waits for cluster reconciliation.
	h := hub.NewWithOptions(cfg, in.LocalStore, nil, reg, hub.HubOptions{
		ClusterReconcileTimeout: 5 * time.Second,
	})
	pushSender := &prodStormPushSender{}
	pushMgr := push.NewManagerWithSender(in.LocalStore, pushSender)
	h.SetPushManager(pushMgr)
	h.AttachEventLog(in.LocalLog)

	// Verify 0 premature main Bot wakes and 0 blind sub-task restarts happened
	// prior to cluster reconciliation.
	prePrompts, preRestarts := stormHarness.snapshot()
	reconciledBeforeWake := len(prePrompts) == 0 && len(preRestarts) == 0

	// Perform real EventLog reconciliation with the surviving cluster node,
	// apply real SyncMeshLedger to SQLite, then signal startup recovery.
	c1, c2 := net.Pipe()
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer c1.Close()
		_, errA = in.LocalLog.Reconcile(ctx, c1, in.SurvivingPeerID)
	}()
	go func() {
		defer wg.Done()
		defer c2.Close()
		_, errB = in.SurvivingLog.Reconcile(ctx, c2, in.LocalPeerID)
	}()
	wg.Wait()
	if errA != nil {
		h.Close()
		return out, fmt.Errorf("reconcile local->surviving: %w", errA)
	}
	if errB != nil {
		h.Close()
		return out, fmt.Errorf("reconcile surviving->local: %w", errB)
	}

	h.SyncMeshLedger(ctx)
	h.SignalClusterReconciled()
	out.ReconciledBeforeRecovery = reconciledBeforeWake

	// Wait for the single coalesced main Bot digest wake produced by production Hub.
	wakeTimer := time.NewTimer(5 * time.Second)
	select {
	case <-stormHarness.mainWakeCh:
		wakeTimer.Stop()
	case <-wakeTimer.C:
		h.Close()
		return out, errors.New("timed out waiting for production Hub coalesced main Bot wake")
	case <-ctx.Done():
		wakeTimer.Stop()
		h.Close()
		return out, ctx.Err()
	}

	// Inspect converged local SQLite task ledger after real SyncMeshLedger.
	localTasks, err := in.LocalStore.ListBotTasks(in.MainBotID, state.TaskListFilter{Limit: 500, BypassCache: true})
	if err != nil {
		h.Close()
		return out, fmt.Errorf("list local tasks: %w", err)
	}

	for _, tk := range localTasks {
		switch tk.Status {
		case state.TaskStatusCompleted:
			out.AdoptedTakenOverTaskIDs = append(out.AdoptedTakenOverTaskIDs, tk.ID)
		case state.TaskStatusPausedOffline:
			out.PausedOrDeferredTaskIDs = append(out.PausedOrDeferredTaskIDs, tk.ID)
		}
	}

	// Exercise real push.Manager under a concurrent auth-expired + dependency failure
	// storm for all affected paused tasks: production push.Manager must drop ordinary
	// dependency failures completely and fold all same-host auth errors into <= 1
	// human-readable lock-screen alert with zero raw RPC codes or internal tsk_ IDs.
	for _, tk := range localTasks {
		if tk.Status != state.TaskStatusPausedOffline {
			continue
		}
		errText := in.InjectedAuthErr
		if len(tk.DependsOn) > 0 {
			errText = fmt.Sprintf("dependency task %s failed", tk.DependsOn[0])
		}
		pushMgr.EnqueueEvent("task_completed", in.MainBotID, map[string]any{
			"id":         tk.ID,
			"botId":      in.MainBotID,
			"kind":       string(state.TaskKindWorker),
			"title":      tk.Title,
			"status":     state.TaskStatusFailed,
			"deviceId":   in.ReconnectingHostID,
			"originHost": in.ReconnectingHostID,
			"harness":    in.HarnessKind,
			"error":      errText,
		})
	}

	// Close Hub cleanly, which drains push.Manager's worker queue synchronously.
	h.Close()

	// Complete one post-recovery sync round so any post-rejoin internal wake
	// message written to LocalLog converges cleanly to SurvivingLog before
	// steady-state zero-transfer verification.
	c3, c4 := net.Pipe()
	var wgPost sync.WaitGroup
	wgPost.Add(2)
	go func() {
		defer wgPost.Done()
		defer c3.Close()
		_, _ = in.LocalLog.Reconcile(ctx, c3, in.SurvivingPeerID)
	}()
	go func() {
		defer wgPost.Done()
		defer c4.Close()
		_, _ = in.SurvivingLog.Reconcile(ctx, c4, in.LocalPeerID)
	}()
	wgPost.Wait()

	mainPrompts, autoRestarted := stormHarness.snapshot()
	out.AutoRestartedTaskIDs = autoRestarted

	rootCause := "host_reboot_interrupted"
	if reAuthExpiredError.MatchString(in.InjectedAuthErr) {
		rootCause = "auth_expired"
	}
	for _, prompt := range mainPrompts {
		// Isolate the restart-paused digest section (excluding any completed-task
		// summary injection that Hub appends for already-completed tasks).
		digestSection := prompt
		if idx := strings.Index(prompt, "[Host restarted in cluster:"); idx >= 0 {
			digestSection = prompt[idx:]
		}
		var listed []string
		for _, tid := range out.PausedOrDeferredTaskIDs {
			if strings.Contains(digestSection, tid) {
				listed = append(listed, tid)
			}
		}
		// Any taken-over/completed task mistakenly listed as paused_offline in
		// the restart digest counts as a collision.
		for _, tid := range out.AdoptedTakenOverTaskIDs {
			if strings.Contains(digestSection, tid) {
				out.TakenOverCollisions = append(out.TakenOverCollisions, tid)
			}
		}
		out.MainBotDigests = append(out.MainBotDigests, MainBotDigest{
			BotID:         in.MainBotID,
			HostID:        in.ReconnectingHostID,
			RootCause:     rootCause,
			AffectedTasks: listed,
			TakenOverIDs:  out.AdoptedTakenOverTaskIDs,
		})
	}

	for _, req := range pushSender.list() {
		if req.PushType != "alert" {
			continue
		}
		pl, ok := req.Payload.(push.APNSPayload)
		if !ok || pl.APS.Alert == nil {
			continue
		}
		text := strings.TrimSpace(pl.APS.Alert.Title + " — " + pl.APS.Alert.Body)
		out.UserNotifications = append(out.UserNotifications, UserPushNotification{
			HostID:    in.ReconnectingHostID,
			BotID:     in.MainBotID,
			Category:  "auth_expired",
			RootCause: rootCause,
			Text:      text,
		})
	}
	return out, nil
}
