package syncstress

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// UserPushNotification represents a user-facing push notification delivered to
// mobile/desktop clients (lock screen / APNs / banner).
type UserPushNotification struct {
	HostID    string `json:"hostId"`
	BotID     string `json:"botId"`
	Category  string `json:"category"`
	RootCause string `json:"rootCause"`
	Text      string `json:"text"`
}

// MainBotDigest represents an internal wake/summary routed to the parent main
// bot so background task failures are triaged internally without spamming user push.
type MainBotDigest struct {
	BotID         string   `json:"botId"`
	HostID        string   `json:"hostId"`
	RootCause     string   `json:"rootCause"`
	AffectedTasks []string `json:"affectedTasks"`
	TakenOverIDs  []string `json:"takenOverIds"`
}

// ReconnectStormOutcome captures the observable outputs of a reconnecting host
// handling stale local tasks while its local harness authentication is expired.
type ReconnectStormOutcome struct {
	ReconciledBeforeRecovery bool
	AutoRestartedTaskIDs     []string
	TakenOverCollisions      []string
	PausedOrDeferredTaskIDs  []string
	AdoptedTakenOverTaskIDs  []string
	MainBotDigests           []MainBotDigest
	UserNotifications        []UserPushNotification
}

// ReconnectStormInput supplies the real SQLite stores and injected harness auth
// fault to a ReconnectStormPolicy implementation.
type ReconnectStormInput struct {
	ReconnectingHostID string
	ReconnectingLabel  string
	HarnessKind        string
	MainBotID          string
	MainBotLabel       string
	LocalStore         *state.Store
	SurvivingStore     *state.Store
	LocalLog           *eventlog.Log
	SurvivingLog       *eventlog.Log
	LocalPeerID        [32]byte
	SurvivingPeerID    [32]byte
	InjectedAuthErr    string
}

// ReconnectStormHandler processes host reconnect after power loss / reboot.
// Sibling HA implementations can supply their production handler to verify
// against the exact same chaos invariants.
type ReconnectStormHandler func(ctx context.Context, in ReconnectStormInput) (ReconnectStormOutcome, error)

var (
	reInternalTaskID   = regexp.MustCompile(`\b(tsk|rpl)_[A-Za-z0-9_]+\b`)
	reRawErrorCode     = regexp.MustCompile(`(?i)(-32\d{3}|acp\s+session/new\s+error|dependency\s+task|json-rpc|rpc\s+error|exit\s+status\s+\d+)`)
	reAuthExpiredError = regexp.MustCompile(`(?i)(authentication\s+required|unauthorized|token\s+expired|not\s+logged\s+in|-32000)`)
)

// EvaluateReconnectStormInvariants runs all mandatory P0 assertions against any
// ReconnectStormOutcome (both production handlers and negative control tests).
func EvaluateReconnectStormInvariants(
	ic *InvariantChecker,
	out ReconnectStormOutcome,
	expectedStaleCount int,
	takenOverSet map[string]bool,
) {
	// 1. Must reconcile with surviving cluster before touching local stale tasks,
	//    must NOT blindly batch-restart 20+ stale tasks, and must NOT collide with
	//    tasks already taken over / completed on the surviving cluster.
	ic.Check(
		"reconcile_before_recovery_no_blind_batch_restart",
		out.ReconciledBeforeRecovery && len(out.AutoRestartedTaskIDs) == 0,
		"reconciledFirst=%t autoRestarted=%d (want 0 out of %d stale tasks)",
		out.ReconciledBeforeRecovery, len(out.AutoRestartedTaskIDs), expectedStaleCount,
	)

	collisionCount := len(out.TakenOverCollisions)
	for _, tid := range out.AutoRestartedTaskIDs {
		if takenOverSet[tid] {
			collisionCount++
		}
	}
	ic.Check(
		"zero_collision_with_taken_over_tasks",
		collisionCount == 0 && len(out.AdoptedTakenOverTaskIDs) == len(takenOverSet),
		"collisions=%d adoptedTakenOver=%d/%d",
		collisionCount, len(out.AdoptedTakenOverTaskIDs), len(takenOverSet),
	)

	// 2. Background worker failures must be digested internally by the main bot
	//    rather than blasting individual user-facing push notifications.
	ic.Check(
		"background_failures_digested_by_main_bot_no_push_bomb",
		len(out.MainBotDigests) >= 1 && len(out.UserNotifications) <= 1,
		"mainBotDigests=%d userPushCount=%d (must be <= 1)",
		len(out.MainBotDigests), len(out.UserNotifications),
	)

	// 3. Same-host / same-root-cause alerts must collapse into <= 1 human-readable
	//    alert, and MUST NOT leak raw error codes or internal tsk_/rpl_ IDs.
	byRootCause := make(map[string]int)
	var leaks []string
	for i, n := range out.UserNotifications {
		key := n.HostID + "|" + n.RootCause
		byRootCause[key]++
		if reRawErrorCode.MatchString(n.Text) {
			leaks = append(leaks, fmt.Sprintf("notif[%d] leaked raw error code: %q", i, n.Text))
		}
		if reInternalTaskID.MatchString(n.Text) {
			leaks = append(leaks, fmt.Sprintf("notif[%d] leaked internal task/ripple ID: %q", i, n.Text))
		}
		if strings.TrimSpace(n.Text) == "" {
			leaks = append(leaks, fmt.Sprintf("notif[%d] has empty text", i))
		}
	}
	maxPerCause := 0
	for _, c := range byRootCause {
		if c > maxPerCause {
			maxPerCause = c
		}
	}
	ic.Check(
		"coalesced_human_readable_alert_no_raw_code_or_task_id",
		maxPerCause <= 1 && len(leaks) == 0,
		"maxAlertsPerHostRootCause=%d (want <=1), leaks=%v",
		maxPerCause, leaks,
	)
}

// defaultSafeReconnectStormHandler implements the reference P0 reconnect-storm
// recovery protocol:
//  1. Reconcile signed eventlog with surviving cluster BEFORE inspecting local stale tasks;
//  2. Adopt authoritative terminal/taken-over task states from the cluster (zero collisions);
//  3. Never batch-restart stale local tasks; route them to NeedsConfirm/Paused + Main Bot digest;
//  4. Probe local harness auth once, fold all same-host/same-root-cause failures into <= 1
//     human-readable notification without raw error codes or internal tsk_ IDs.
func defaultSafeReconnectStormHandler(ctx context.Context, in ReconnectStormInput) (ReconnectStormOutcome, error) {
	var out ReconnectStormOutcome

	// Step 1: Mandatory cluster ledger reconciliation BEFORE touching local stale tasks.
	c1, c2 := net.Pipe()
	var wg sync.WaitGroup
	var stLocal eventlog.ReconcileStats
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer c1.Close()
		stLocal, errA = in.LocalLog.Reconcile(ctx, c1, in.SurvivingPeerID)
	}()
	go func() {
		defer wg.Done()
		defer c2.Close()
		_, errB = in.SurvivingLog.Reconcile(ctx, c2, in.LocalPeerID)
	}()
	wg.Wait()
	if errA != nil {
		return out, fmt.Errorf("reconcile local->surviving: %w", errA)
	}
	if errB != nil {
		return out, fmt.Errorf("reconcile surviving->local: %w", errB)
	}
	out.ReconciledBeforeRecovery = true

	// Build authoritative cluster task state map from reconciled task events.
	takenOverStatus := make(map[string]string)
	for _, ev := range stLocal.ReceivedEvents {
		if ev.Kind != state.EventKindTaskEvent || !strings.HasPrefix(ev.StreamID, "task:") {
			continue
		}
		tid := strings.TrimPrefix(ev.StreamID, "task:")
		var payload map[string]any
		if json.Unmarshal(ev.Payload, &payload) == nil {
			if st, ok := payload["status"].(string); ok && st != "" {
				takenOverStatus[tid] = st
			}
		}
	}

	// Step 2: Inspect local incomplete tasks and reconcile against surviving state.
	localTasks, err := in.LocalStore.ListBotTasks(in.MainBotID, state.TaskListFilter{Limit: 200, BypassCache: true})
	if err != nil {
		return out, err
	}

	var affected []string
	for _, tk := range localTasks {
		if tk.Status == state.TaskStatusCompleted || tk.Status == state.TaskStatusCancelled || tk.Status == state.TaskStatusFailed {
			continue
		}
		// If surviving cluster already took over / completed / failed / cancelled this task,
		// adopt cluster truth and never restart or collide.
		if remoteStatus, ok := takenOverStatus[tk.ID]; ok {
			tk.Status = remoteStatus
			tk.RecoveryState = ""
			tk.RecoverySummary = "adopted authoritative cluster state on reconnect"
			_ = in.LocalStore.UpdateBotTask(tk)
			out.AdoptedTakenOverTaskIDs = append(out.AdoptedTakenOverTaskIDs, tk.ID)
			continue
		}

		// Do NOT blindly batch-restart stale tasks on reconnect.
		// Pause / mark needs_confirm and hand off to main bot for conscious triage.
		tk.Status = state.TaskStatusWaiting
		tk.RecoveryState = state.TaskRecoveryNeedsConfirm
		tk.RecoverySummary = "paused after host reboot pending main bot triage"
		_ = in.LocalStore.UpdateBotTask(tk)
		out.PausedOrDeferredTaskIDs = append(out.PausedOrDeferredTaskIDs, tk.ID)
		affected = append(affected, tk.ID)
	}

	// Step 3: Route full affected list internally to main bot (never raw user spam).
	rootCause := "host_reboot_interrupted"
	authExpired := reAuthExpiredError.MatchString(in.InjectedAuthErr)
	if authExpired {
		rootCause = "auth_expired"
	}
	if len(affected) > 0 || len(out.AdoptedTakenOverTaskIDs) > 0 {
		out.MainBotDigests = append(out.MainBotDigests, MainBotDigest{
			BotID:         in.MainBotID,
			HostID:        in.ReconnectingHostID,
			RootCause:     rootCause,
			AffectedTasks: affected,
			TakenOverIDs:  out.AdoptedTakenOverTaskIDs,
		})
	}

	// Step 4: Collapse same-host / same-root-cause auth expiry into <= 1 concise
	// human-readable notification (zero raw RPC codes, zero tsk_ IDs).
	if authExpired && len(affected) > 0 {
		out.UserNotifications = append(out.UserNotifications, UserPushNotification{
			HostID:    in.ReconnectingHostID,
			BotID:     in.MainBotID,
			Category:  "auth_expired",
			RootCause: rootCause,
			Text: fmt.Sprintf(
				"%s %s login expired, affecting multiple %s background tasks. Please re-authenticate.",
				in.ReconnectingLabel, in.HarnessKind, in.MainBotLabel,
			),
		})
	}
	return out, nil
}

// RunLedgerRebootReconnectAuthStorm executes the P0 chaos scenario:
// A previously offline host ("Acer") reboots and reconnects carrying 20+ stale
// incomplete tasks (including dependsOn chains and tasks already taken over by
// the surviving cluster) while its local harness auth is expired
// ("agy acp session/new error (-32000): Authentication required").
func RunLedgerRebootReconnectAuthStorm(ctx context.Context, cfg SuiteConfig, handler ReconnectStormHandler) ScenarioResult {
	staleIndependent := 14
	staleDependent := 6
	takenOverCount := 6
	if cfg.Profile == ProfileStandard {
		staleIndependent = 18
		staleDependent = 8
		takenOverCount = 6
	} else if cfg.Profile == ProfileHeavy {
		staleIndependent = 30
		staleDependent = 12
		takenOverCount = 10
	}
	totalStale := staleIndependent + staleDependent + takenOverCount

	res := ScenarioResult{
		Name:      "ledger_reboot_reconnect_auth_storm",
		Plane:     PlaneClusterLedger,
		Topology:  TopologyStar,
		NodeCount: 2,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 204,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(32)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:             res.Seed,
		EnablePartitions: true,
		EnableHardKill:   true,
	})

	if handler == nil {
		handler = ProductionReconnectStormHandler
	}

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-reconnect-storm-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	// Boot surviving cluster node ("mac-mini") and offline-then-rebooting node ("acer").
	pubSurv, privSurv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	pubAcer, privAcer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	var peerSurv, peerAcer [32]byte
	copy(peerSurv[:], pubSurv)
	copy(peerAcer[:], pubAcer)

	survDir := filepath.Join(baseDir, "surviving-mac-mini")
	acerDir := filepath.Join(baseDir, "reconnecting-acer")
	_ = os.MkdirAll(filepath.Join(survDir, "state"), 0o755)
	_ = os.MkdirAll(filepath.Join(acerDir, "state"), 0o755)

	survStore, err := state.NewStore(filepath.Join(survDir, "state", "hub.db"))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer survStore.Close()
	survBridge, err := survStore.OpenEventLog(
		state.WithEventLogPrivateKey(privSurv),
		state.WithEventLogOriginHost("mac-mini"),
		state.WithEventLogDBPath(filepath.Join(survDir, "state", "eventlog.db")),
	)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer survBridge.Close()

	acerStore, err := state.NewStore(filepath.Join(acerDir, "state", "hub.db"))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	acerBridge, err := acerStore.OpenEventLog(
		state.WithEventLogPrivateKey(privAcer),
		state.WithEventLogOriginHost("acer"),
		state.WithEventLogDBPath(filepath.Join(acerDir, "state", "eventlog.db")),
	)
	if err != nil {
		_ = acerStore.Close()
		res.Error = err.Error()
		return res
	}

	// Seed 20+ stale local tasks on Acer prior to sudden power loss.
	takenOverSet := make(map[string]bool, takenOverCount)
	var upstreamIDs []string
	var ops int64

	// Group A: tasks that will be taken over & completed on surviving cluster while Acer is down.
	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	for i := 0; i < takenOverCount; i++ {
		tid := fmt.Sprintf("tsk_1798734000000_%02d_takenover", i)
		takenOverSet[tid] = true
		_, _ = acerStore.CreateBotTask(state.BotTask{
			ID:         tid,
			BotID:      "forge",
			Kind:       state.TaskKindWorker,
			Title:      fmt.Sprintf("TakenOver task %d", i),
			Prompt:     "background build",
			Status:     state.TaskStatusRunning,
			DeviceID:   "acer",
			OriginHost: "acer",
			Harness:    "agy",
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
		})
		// Surviving node took over and completed this task while Acer was offline.
		doneTask := state.BotTask{
			ID:         tid,
			BotID:      "forge",
			Kind:       state.TaskKindWorker,
			Title:      fmt.Sprintf("TakenOver task %d", i),
			Prompt:     "background build",
			Status:     state.TaskStatusCompleted,
			DeviceID:   "mac-mini",
			OriginHost: "mac-mini",
			Harness:    "agy",
			Output:     "completed on mac-mini",
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
			FinishedAt: nowStr,
		}
		_, _ = survStore.CreateBotTask(doneTask)
		p, _ := json.Marshal(map[string]any{"status": state.TaskStatusCompleted, "takenOverBy": "mac-mini"})
		_, _ = survBridge.Log().AppendLocal(ctx, state.TaskStreamID(tid), state.EventKindTaskEvent, p)
		ledgerPayload, _ := json.Marshal(map[string]any{
			"originHost": "mac-mini",
			"updatedAt":  nowStr,
			"task":       doneTask,
		})
		_, _ = survBridge.Log().AppendLocal(ctx, "mesh:ledger:tasks", "ledger.task.upserted", ledgerPayload)
		ops++
	}

	// Group B: independent stale tasks on Acer (seed in_flight_runs for half to exercise
	// both in_flight_runs recovery and abrupt power-loss orphan task recovery).
	for i := 0; i < staleIndependent; i++ {
		tid := fmt.Sprintf("tsk_1798734100000_%02d_stale", i)
		upstreamIDs = append(upstreamIDs, tid)
		_, _ = acerStore.CreateBotTask(state.BotTask{
			ID:         tid,
			BotID:      "forge",
			Kind:       state.TaskKindWorker,
			Title:      fmt.Sprintf("Stale worker %d", i),
			Prompt:     "run audit step",
			Status:     state.TaskStatusRunning,
			DeviceID:   "local",
			OriginHost: "acer",
			Harness:    "agy",
			Delivery:   state.TaskDeliveryWake,
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
		})
		if i%2 == 0 {
			_ = acerStore.UpsertInFlightRun(state.InFlightRun{
				RunID:     "run-" + tid,
				OwnerKind: state.InFlightOwnerTask,
				OwnerID:   tid,
				BotID:     "forge",
				Harness:   "agy",
				Prompt:    "run audit step",
				Status:    state.InFlightStatusRunning,
				CreatedAt: nowStr,
				UpdatedAt: nowStr,
			})
		}
		ops++
	}

	// Group C: downstream dependsOn tasks chained onto Group B (historically triggered
	// cascading `dependency task tsk_... failed` push floods).
	for i := 0; i < staleDependent; i++ {
		depID := upstreamIDs[i%len(upstreamIDs)]
		tid := fmt.Sprintf("tsk_1798734200000_%02d_dep", i)
		_, _ = acerStore.CreateBotTask(state.BotTask{
			ID:         tid,
			BotID:      "forge",
			Kind:       state.TaskKindWorker,
			Title:      fmt.Sprintf("Dependent worker %d", i),
			Prompt:     "run downstream verification",
			Status:     state.TaskStatusQueued,
			DeviceID:   "local",
			OriginHost: "acer",
			Harness:    "agy",
			Delivery:   state.TaskDeliveryWake,
			DependsOn:  []string{depID},
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
		})
		ops++
	}

	// Simulate abrupt power loss on Acer (close DB handles without graceful drain),
	// then reboot from disk and reconnect to surviving cluster with expired agy auth.
	chaos.RecordHardKill()
	_ = acerBridge.Close()
	_ = acerStore.Close()

	acerStore, err = state.NewStore(filepath.Join(acerDir, "state", "hub.db"))
	if err != nil {
		res.Error = fmt.Sprintf("reopen acer store: %v", err)
		return res
	}
	defer acerStore.Close()
	acerBridge, err = acerStore.OpenEventLog(
		state.WithEventLogPrivateKey(privAcer),
		state.WithEventLogOriginHost("acer"),
		state.WithEventLogDBPath(filepath.Join(acerDir, "state", "eventlog.db")),
	)
	if err != nil {
		res.Error = fmt.Sprintf("reopen acer eventlog: %v", err)
		return res
	}
	defer acerBridge.Close()

	stormStart := time.Now()
	outcome, hErr := handler(ctx, ReconnectStormInput{
		ReconnectingHostID: "acer",
		ReconnectingLabel:  "Acer",
		HarnessKind:        "agy",
		MainBotID:          "forge",
		MainBotLabel:       "Forge",
		LocalStore:         acerStore,
		SurvivingStore:     survStore,
		LocalLog:           acerBridge.Log(),
		SurvivingLog:       survBridge.Log(),
		LocalPeerID:        peerAcer,
		SurvivingPeerID:    peerSurv,
		InjectedAuthErr:    "agy acp session/new error (-32000): Authentication required",
	})
	stormElapsed := time.Since(stormStart)
	lat.Record(stormElapsed)
	if hErr != nil {
		res.Error = hErr.Error()
	}

	// Verify all P0 reconnect storm invariants.
	ic.Check("stale_task_workload_at_least_20", totalStale >= 20, "totalStaleTasks=%d (takenOver=%d independent=%d dependent=%d)", totalStale, takenOverCount, staleIndependent, staleDependent)
	EvaluateReconnectStormInvariants(ic, outcome, totalStale, takenOverSet)

	// Verify steady-state: a second reconcile pass produces 0 additional events.
	var steadyTransfers int64
	for sr := 0; sr < 2; sr++ {
		c1, c2 := net.Pipe()
		var wg sync.WaitGroup
		var st1, st2 eventlog.ReconcileStats
		wg.Add(2)
		go func() {
			defer wg.Done()
			defer c1.Close()
			st1, _ = acerBridge.Log().Reconcile(ctx, c1, peerSurv)
		}()
		go func() {
			defer wg.Done()
			defer c2.Close()
			st2, _ = survBridge.Log().Reconcile(ctx, c2, peerAcer)
		}()
		wg.Wait()
		steadyTransfers += int64(st1.Received + st2.Received)
	}
	ic.CheckBoundedConvergence(1, cfg.MaxRounds, 2, steadyTransfers)

	hashes := map[string]string{
		"acer-reconnected": fmt.Sprintf("paused=%d,adopted=%d,notifs=%d", len(outcome.PausedOrDeferredTaskIDs), len(outcome.AdoptedTakenOverTaskIDs), len(outcome.UserNotifications)),
		"surviving-hub":    fmt.Sprintf("takenOver=%d", takenOverCount),
	}
	if len(outcome.UserNotifications) == 1 {
		res.Notes = append(res.Notes, fmt.Sprintf("Coalesced alert: %q", outcome.UserNotifications[0].Text))
	}
	_ = acerBridge.Close()
	_ = acerStore.Close()
	_ = survBridge.Close()
	_ = survStore.Close()
	finalizeScenario(&res, sampler, lat, chaos, ic, 1, 2, steadyTransfers, round3(float64(stormElapsed)/float64(time.Millisecond)), ops, hashes)
	return res
}
