package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStandaloneBackgroundTaskQuotaPauseAndPush(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var wakeMu sync.Mutex
	var mainWakes []string
	th := &taskTestHarness{
		kind: "standalonequotafake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				mainWakes = append(mainWakes, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "NO_REPLY"}, nil
			}
			return nil, errors.New("HTTP 429 resource_exhausted: quota limit reached")
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	h.setTaskWakeCoalesceWindow(-1)

	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-q",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "aabbccddeeff00112233445566778899",
		Enabled:   true,
	}))
	sender := &hubTestPushSender{ch: make(chan push.SendRequest, 16)}
	mgr := push.NewManagerWithSender(store, sender)
	defer mgr.Close()
	h.SetPushManager(mgr)

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Title:    "Standalone Quota Worker",
		Prompt:   "do quota work",
		Delivery: state.TaskDeliveryWake,
	})
	tbMust(t, err)

	// WaitTask must unblock on paused_quota instead of hanging.
	waited, err := h.WaitTask(ctx, tk.ID)
	tbMust(t, err)
	if waited.Status != state.TaskStatusPausedQuota {
		t.Fatalf("expected standalone worker to transition to paused_quota, got %q (err=%q)", waited.Status, waited.Error)
	}
	if waited.StatusReason == nil || waited.StatusReason.Code != state.TaskReasonQuotaPaused {
		t.Fatalf("expected StatusReason=%q, got %+v", state.TaskReasonQuotaPaused, waited.StatusReason)
	}

	// Phone push alert for task_paused_quota must be dispatched.
	deadline := time.After(3 * time.Second)
	sawQuotaPush := false
	for !sawQuotaPush {
		select {
		case req := <-sender.ch:
			if pl, ok := req.Payload.(push.APNSPayload); ok && req.PushType == push.PushTypeAlert && pl.Kind == "task_paused_quota" {
				sawQuotaPush = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for task_paused_quota push alert")
		}
	}

	// Main bot must be woken to handle or switch model.
	waitCondition(t, 3*time.Second, "main bot woken on standalone paused_quota", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range mainWakes {
			if strings.Contains(p, "Standalone Quota Worker") && strings.Contains(p, "paused_quota") {
				return true
			}
		}
		return false
	})
}

func TestFailedStandaloneSubtasksAlwaysWakeMainBotAcrossDeliveryModes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var wakeMu sync.Mutex
	var wakePrompts []string
	th := &taskTestHarness{
		kind: "failalwayswake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "NO_REPLY"}, nil
			}
			return nil, errors.New("permanent fatal error")
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	h.setTaskWakeCoalesceWindow(-1)

	for _, tc := range []struct {
		title    string
		delivery string
	}{
		{title: "SilentFailJob", delivery: state.TaskDeliverySilent},
		{title: "ReceiptFailJob", delivery: state.TaskDeliveryReceipt},
	} {
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:        "ops",
			Kind:         state.TaskKindWorker,
			Title:        tc.title,
			Prompt:       "fail",
			Delivery:     tc.delivery,
			AllowNonWake: true,
		})
		tbMust(t, err)
		done, err := h.WaitTask(ctx, tk.ID)
		tbMust(t, err)
		if done.Status != state.TaskStatusFailed {
			t.Fatalf("%s: expected failed, got %s", tc.title, done.Status)
		}
	}

	waitCondition(t, 4*time.Second, "both silent and receipt failed sub-tasks wake main bot", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		var sawSilent, sawReceipt bool
		for _, p := range wakePrompts {
			if strings.Contains(p, "SilentFailJob") {
				sawSilent = true
			}
			if strings.Contains(p, "ReceiptFailJob") {
				sawReceipt = true
			}
		}
		return sawSilent && sawReceipt
	})
}

func TestRippleWatchdogDeadlockBlindSpots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "rippleblindspots",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s", Text: "NO_REPLY"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "ops-a", Name: "OpsA", Workspace: filepath.Join(tmp, "workspaces", "ops-a"), Harness: th.Kind()},
			{ID: "ops-b", Name: "OpsB", Workspace: filepath.Join(tmp, "workspaces", "ops-b"), Harness: th.Kind()},
			{ID: "ops-c", Name: "OpsC", Workspace: filepath.Join(tmp, "workspaces", "ops-c"), Harness: th.Kind()},
		}
	})
	baseNow := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

	countWatchdog := func(rippleID string) int {
		posts, _ := store.ListRipplePosts(rippleID, state.RipplePostFilter{Limit: 50})
		n := 0
		for _, p := range posts {
			if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Watchdog notice") {
				n++
			}
		}
		return n
	}

	// Blind spot 1a: All members finished silently (NO_REPLY -> zero board posts).
	rSilent, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops-a", Title: "Silent Finish Ripple", Goal: "Test silent finish", StallTimeoutSec: 300})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:         "tsk_rip_silent_1",
		BotID:      "ops-a",
		Kind:       state.TaskKindWorker,
		Title:      "Silent Member",
		Prompt:     "work",
		Status:     state.TaskStatusCompleted,
		RippleID:   rSilent.ID,
		Alias:      "silent-1",
		Role:       state.TaskRoleWorker,
		Delivery:   state.TaskDeliverySilent,
		Output:     "NO_REPLY",
		CreatedAt:  baseNow.Format(time.RFC3339Nano),
		FinishedAt: baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	h.checkStalledRipplesAt(baseNow.Add(10 * time.Minute))
	if got := countWatchdog(rSilent.ID); got != 1 {
		t.Fatalf("blind spot 1a (silent finished member, 0 board posts): expected 1 watchdog notice, got %d", got)
	}

	// Blind spot 1b: All members finished with unread board post (coordinator missed wake).
	rUnread, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops-b", Title: "Missed Wake Ripple", Goal: "Test missed wake", StallTimeoutSec: 300})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:         "tsk_rip_unread_1",
		BotID:      "ops-b",
		Kind:       state.TaskKindWorker,
		Title:      "Done Member",
		Prompt:     "work",
		Status:     state.TaskStatusCompleted,
		RippleID:   rUnread.ID,
		Alias:      "done-1",
		Role:       state.TaskRoleWorker,
		Delivery:   state.TaskDeliverySilent,
		Output:     "finished",
		CreatedAt:  baseNow.Format(time.RFC3339Nano),
		FinishedAt: baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	_, err = store.AppendRipplePost(state.RipplePost{
		RippleID:    rUnread.ID,
		BotID:       "ops-b",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_rip_unread_1",
		AuthorAlias: "done-1",
		Kind:        state.RipplePostKindUpdate,
		Body:        "@coordinator all done",
		CreatedAt:   baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	h.checkStalledRipplesAt(baseNow.Add(10 * time.Minute))
	if got := countWatchdog(rUnread.ID); got != 1 {
		t.Fatalf("blind spot 1b (all finished + unread board post): expected 1 watchdog notice, got %d", got)
	}

	// Blind spot 2: Remote-offline paused member must be counted in PausedCount (NOT ActiveCount) so watchdog fires.
	rOffline, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops-c", Title: "Offline Paused Ripple", Goal: "Test paused_offline", StallTimeoutSec: 300})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:        "tsk_rip_off_1",
		BotID:     "ops-c",
		Kind:      state.TaskKindWorker,
		Title:     "Remote Member",
		Prompt:    "work",
		Status:    state.TaskStatusPausedOffline,
		Error:     "host mac-mini offline",
		RippleID:  rOffline.ID,
		Alias:     "remote-1",
		Role:      state.TaskRoleWorker,
		Delivery:  state.TaskDeliverySilent,
		CreatedAt: baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	_, err = store.AppendRipplePost(state.RipplePost{
		RippleID:    rOffline.ID,
		BotID:       "ops-c",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "tsk_rip_off_1",
		AuthorAlias: "remote-1",
		Kind:        state.RipplePostKindUpdate,
		Body:        "starting remote work",
		CreatedAt:   baseNow.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	hydrated := h.hydrateRipple(*rOffline, true)
	if hydrated.ActiveCount != 0 || hydrated.PausedCount != 1 {
		t.Fatalf("expected paused_offline counted as PausedCount=1 ActiveCount=0, got active=%d paused=%d", hydrated.ActiveCount, hydrated.PausedCount)
	}
	h.checkStalledRipplesAt(baseNow.Add(10 * time.Minute))
	if got := countWatchdog(rOffline.ID); got != 1 {
		t.Fatalf("blind spot 2 (paused_offline member): expected 1 watchdog notice, got %d", got)
	}
}

func TestWakeupTimeoutFallbackWakePermanentFailFastAndListVisibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var wakeMu sync.Mutex
	var wakePrompts []string
	th := &taskTestHarness{
		kind: "wakeupgovfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			wakeMu.Lock()
			wakePrompts = append(wakePrompts, opts.Prompt)
			wakeMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_wkp", Text: "NO_REPLY"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	// 1. Waiting wakeup that times out MUST wake the target bot with fallback prompt and status=expired.
	runningTask, err := store.CreateBotTask(state.BotTask{
		ID:     "tsk_slow_dep",
		BotID:  "ops",
		Kind:   state.TaskKindWorker,
		Title:  "Slow upstream",
		Prompt: "slow",
		Status: state.TaskStatusRunning,
	})
	tbMust(t, err)
	res, err := h.ScheduleWakeup(ctx, "ops", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "ops",
		WaitTargets: []state.WakeupWaitTarget{
			{Kind: state.WakeupWaitKindTask, ID: runningTask.ID, Label: "Slow upstream"},
		},
		TimeoutSec: 600,
		Prompt:     "Check upstream progress",
	})
	tbMust(t, err)
	fired, won, fErr := h.fireWakeup(res.Wakeup.ID, state.WakeupStatusExpired, "timeout")
	if fErr != nil || !won || fired.Status != state.WakeupStatusExpired {
		t.Fatalf("fireWakeup(timeout) = (%+v, won=%v, err=%v)", fired, won, fErr)
	}
	waitCondition(t, 3*time.Second, "target bot woken on wait timeout", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, "reason=timeout") && strings.Contains(p, "Wait timeout fallback") && strings.Contains(p, runningTask.ID) {
				return true
			}
		}
		return false
	})

	// 2. Permanent delivery failure (deleted/missing bot) fails immediately on attempt #1 (no 5x retry)
	//    and remains visible in ListWakeups (status="", "all", "failed") with LastError populated.
	permWkp, err := store.CreateDeferredWakeup(state.DeferredWakeup{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "ghost-bot-deleted",
		FireAt:     time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano),
		Prompt:     "Wake deleted bot",
		Status:     state.WakeupStatusPending,
	})
	tbMust(t, err)
	failedWkp, wonPerm, permErr := h.fireWakeup(permWkp.ID, state.WakeupStatusFired, "timer")
	if permErr == nil || !wonPerm || failedWkp.Status != state.WakeupStatusFailed {
		t.Fatalf("expected immediate permanent failure on attempt 1, got wkp=%+v won=%v err=%v", failedWkp, wonPerm, permErr)
	}
	storedFail, ok, err := store.GetDeferredWakeup(permWkp.ID)
	if err != nil || !ok || storedFail.Status != state.WakeupStatusFailed || storedFail.AttemptCount != 1 || storedFail.LastError == "" {
		t.Fatalf("expected attemptCount=1, status=failed, non-empty lastError; got %+v ok=%v err=%v", storedFail, ok, err)
	}
	for _, statusFilter := range []string{"", "all", state.WakeupStatusFailed} {
		list, lErr := h.ListWakeups("", state.WakeupListFilter{Status: statusFilter, Limit: 50})
		tbMust(t, lErr)
		found := false
		for _, item := range list {
			if item.ID == permWkp.ID && item.Status == state.WakeupStatusFailed && item.LastError != "" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("failed wakeup %s invisible in ListWakeups(status=%q): %+v", permWkp.ID, statusFilter, list)
		}
	}
}

func TestCrossBotAsyncAndSteerFailureLeavesNoGhostMessages(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "crossbotrollback",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: th.Kind()},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: th.Kind()},
		}
	})

	// 1. MessageBotAsyncWithOptions with cancelled ctx -> SpawnTask fails -> zero ghost bot_out / bot_in!
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.MessageBotAsyncWithOptions(cancelledCtx, "alpha", "beta", "ghost async call", 0, MessageBotOptions{ClientMsgID: "cid-async-fail"}); err == nil {
		t.Fatalf("expected MessageBotAsyncWithOptions to fail on cancelled context")
	}
	alphaMsgs, _ := h.Messages("alpha", 20)
	betaMsgs, _ := h.Messages("beta", 20)
	if len(alphaMsgs) != 0 || len(betaMsgs) != 0 {
		t.Fatalf("expected 0 ghost messages after failed async cross-bot dispatch, got alpha=%d beta=%d", len(alphaMsgs), len(betaMsgs))
	}

	// 2. MessageBotSteerWithOptions after hub closed -> SendAsyncWithReceipt fails -> zero ghost bot_out!
	h.Close()
	if _, err := h.MessageBotSteerWithOptions(context.Background(), "alpha", "beta", "ghost steer call", 0, MessageBotOptions{ClientMsgID: "cid-steer-fail"}); err == nil {
		t.Fatalf("expected MessageBotSteerWithOptions to fail after hub close")
	}
	alphaMsgs2, _ := h.Messages("alpha", 20)
	betaMsgs2, _ := h.Messages("beta", 20)
	if len(alphaMsgs2) != 0 || len(betaMsgs2) != 0 {
		t.Fatalf("expected 0 ghost messages after failed cross-bot steer, got alpha=%d beta=%d", len(alphaMsgs2), len(betaMsgs2))
	}
}

func TestSelectNextStepRollsBackOnWakeFailureAndAllowsRetry(t *testing.T) {
	t.Parallel()
	var wokeCh = make(chan string, 1)
	th := &taskTestHarness{
		kind: "nextsteprollback",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case wokeCh <- opts.Prompt:
			default:
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_ns", Text: "done"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	saved, err := store.AppendMessage(state.ChatMessage{
		BotID: "ops",
		Role:  "assistant",
		From:  "bot:ops",
		Text:  "Choose next step",
		NextSteps: &state.NextStepCard{
			Title: "Next steps",
			Options: []state.NextStepOption{
				{ID: "opt-a", Label: "Run deploy", Prompt: "Deploy staging now"},
			},
		},
	})
	tbMust(t, err)

	// Put hub into draining so SendAsync fails.
	h.BeginDrain("test-drain")
	if _, woke, selErr := h.SelectNextStep(context.Background(), saved.ID, "opt-a", "web"); selErr == nil || woke {
		t.Fatalf("expected SelectNextStep to fail while draining, got woke=%v err=%v", woke, selErr)
	}
	// Verify DB rolled back SelectedOptionID to empty (not permanently locked).
	cur, ok, err := store.GetMessageByUID(saved.ID)
	if err != nil || !ok || cur.NextSteps == nil || cur.NextSteps.SelectedOptionID != "" {
		t.Fatalf("expected NextSteps rolled back after failed wake, got %+v", cur.NextSteps)
	}

	// End drain and retry: must succeed and wake bot!
	h.EndDrain()
	updated, woke, err := h.SelectNextStep(context.Background(), saved.ID, "opt-a", "web")
	if err != nil || !woke || updated.NextSteps == nil || updated.NextSteps.SelectedOptionID != "opt-a" {
		t.Fatalf("expected retry SelectNextStep to succeed, got woke=%v err=%v nextSteps=%+v", woke, err, updated.NextSteps)
	}
	select {
	case p := <-wokeCh:
		if !strings.Contains(p, "Deploy staging now") {
			t.Fatalf("unexpected wake prompt: %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for bot wake after retried SelectNextStep")
	}
}

func TestSecretTimeoutAndTakeoverExitRecordRealReasons(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Part 1: Sync RequestSecret with context deadline exceeded records SecretStatusTimedOut (not cancelled).
	var hRef *Hub
	var hMu sync.Mutex
	secretWaiting := make(chan string, 1)
	takeoverWaiting := make(chan string, 1)
	th := &taskTestHarness{
		kind: "reasonfake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			hMu.Lock()
			hInst := hRef
			hMu.Unlock()
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "NO_REPLY"}, nil
			}
			tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
			switch {
			case strings.Contains(opts.Prompt, "trigger-secret-timeout"):
				res, err := hInst.RequestSecret(runCtx, opts.Bot.ID, SecretRequestParams{
					TaskID: tid,
					Label:  "OTP Code",
					Preset: SecretPresetOTP,
					Async:  true,
				})
				if err != nil {
					return nil, err
				}
				secretWaiting <- res.SecretID
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_sec", Text: "Waiting for OTP"}, nil
			case strings.Contains(opts.Prompt, "trigger-takeover-exit"):
				handle, ok := hInst.BeginTaskTakeover(tid, "local", opts.Bot.ID, "Ops", "Solve CAPTCHA", "Chrome", "local")
				if !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				takeoverWaiting <- handle.ID
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_tko", Text: "Waiting for takeover"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_ok", Text: "ok"}, nil
			}
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	hMu.Lock()
	hRef = h
	hMu.Unlock()

	// 1a. Sync RequestSecret context.DeadlineExceeded -> timed_out receipt.
	dlCtx, dlCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer dlCancel()
	syncRes, syncErr := h.RequestSecret(dlCtx, "ops", SecretRequestParams{Label: "Sync API Key", Preset: SecretPresetAPIToken})
	if !errors.Is(syncErr, context.DeadlineExceeded) || syncRes.Status != SecretStatusTimedOut {
		t.Fatalf("expected sync ctx deadline -> SecretStatusTimedOut, got status=%q err=%v", syncRes.Status, syncErr)
	}

	// 1b. Async task waiting on secret whose secret expires -> records TaskReasonSecretTimeout.
	secTask, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Secret Task", Prompt: "trigger-secret-timeout", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	var secID string
	select {
	case secID = <-secretWaiting:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for async secret request")
	}
	waitCondition(t, 3*time.Second, "task waiting_secret", func() bool {
		tk, gErr := h.GetTask(secTask.ID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingSecret
	})
	if !h.expirePendingSecret(secID) {
		t.Fatalf("expirePendingSecret(%s) returned false", secID)
	}
	doneSec, err := h.WaitTask(ctx, secTask.ID)
	tbMust(t, err)
	if doneSec.Status != state.TaskStatusCancelled || doneSec.StatusReason == nil || doneSec.StatusReason.Code != state.TaskReasonSecretTimeout || !strings.Contains(strings.ToLower(doneSec.Error), "timed out") {
		t.Fatalf("expected secret timeout reason recorded on task, got status=%s reason=%+v err=%q", doneSec.Status, doneSec.StatusReason, doneSec.Error)
	}

	// 2. Async task waiting on takeover that exits mid-way -> records TaskReasonTakeoverExited and event state=exited.
	tkoTask, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Takeover Task", Prompt: "trigger-takeover-exit", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	select {
	case <-takeoverWaiting:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for takeover request")
	}
	waitCondition(t, 3*time.Second, "task waiting_takeover", func() bool {
		tk, gErr := h.GetTask(tkoTask.ID)
		return gErr == nil && tk.Status == state.TaskStatusWaitingTakeover
	})
	// Simulate takeover ending/exiting mid-way without cancelling the task itself.
	h.Desktop().CancelTakeoversByTask(tkoTask.ID)
	doneTko, err := h.WaitTask(ctx, tkoTask.ID)
	tbMust(t, err)
	if doneTko.Status != state.TaskStatusCancelled || doneTko.StatusReason == nil || doneTko.StatusReason.Code != state.TaskReasonTakeoverExited || !strings.Contains(strings.ToLower(doneTko.Error), "exited") {
		t.Fatalf("expected takeover_exited reason recorded on task, got status=%s reason=%+v err=%q", doneTko.Status, doneTko.StatusReason, doneTko.Error)
	}
	events, err := store.ListBotTaskEvents(tkoTask.ID, 0, 50)
	tbMust(t, err)
	sawExitedEvent := false
	for _, ev := range events {
		if ev.EventType == state.TaskEventTakeover {
			if m, ok := ev.Payload.(map[string]any); ok && m["state"] == "exited" && m["reason"] == "exited" {
				sawExitedEvent = true
			}
		}
	}
	if !sawExitedEvent {
		t.Fatalf("expected TaskEventTakeover with state=exited, reason=exited; events=%+v", events)
	}
}

func TestSyncDesktopTaskDefaultWaitTimeoutPreventsInfiniteHumanWait(t *testing.T) {
	prevWait := syncDesktopWaitTimeoutNs.Swap(int64(80 * time.Millisecond))
	t.Cleanup(func() { syncDesktopWaitTimeoutNs.Store(prevWait) })

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	deskH := &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(&modeAwareFakeHarness{inner: deskH})
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots:           []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.Desktop().SetControlLeaseTTL(5 * time.Second)
	tbMust(t, tbDrop1(h.Desktop().ClaimControl("local", "human-1", "MacBook", false)))
	defer h.Desktop().ReleaseControl("local", "human-1")

	// Synchronous desktop_task with TimeoutSec=0 and background context MUST hit default safety timeout
	// instead of waiting forever while human uses computer.
	_, err = h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID:      "ops",
		Target:     "local",
		Mode:       DesktopTaskModeDesktop,
		Goal:       "click submit",
		TimeoutSec: 0,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded from default sync desktop wait timeout, got %v", err)
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected no leaked desktop lock after default wait timeout, got %q", active)
	}
	_ = desktop.OwnerHumanManual
}

type failingThenOKPushSender struct {
	fail atomic.Bool
	sent atomic.Int32
}

func (s *failingThenOKPushSender) Mode() string                 { return "direct" }
func (s *failingThenOKPushSender) SupportsPlatform(string) bool { return true }
func (s *failingThenOKPushSender) Send(_ context.Context, _ push.SendRequest) error {
	if s.fail.Load() {
		return errors.New("permanent mock push error")
	}
	s.sent.Add(1)
	return nil
}

func TestQuotaAlertsMarkSentOnlyAfterPushSuccess(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "quotaalertpush",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-qa",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "aabbccddeeff00112233445566778899",
		Enabled:   true,
	}))
	sender := &failingThenOKPushSender{}
	sender.fail.Store(true)
	mgr := push.NewManagerWithSender(store, sender)
	defer mgr.Close()
	h.SetPushManager(mgr)

	cfg := state.DefaultQuotaAlertsConfig()
	cfg.Enabled = true
	cfg.WarnPercent = 20
	cfg.CriticalPercent = 5
	cfg.QuietHoursEnabled = false

	rem := 15.0
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	resetAt := now.Add(3 * time.Hour).Format(time.RFC3339)
	quotas := []harness.HarnessQuota{{
		HarnessID: "codex",
		Label:     "Codex",
		Installed: true,
		Status:    "ok",
		Account:   "acct-qa-1",
		Groups: []harness.QuotaGroup{{
			ID: "g1",
			Buckets: []harness.QuotaBucket{{
				ID:               "5h",
				Label:            "5-hour window",
				Window:           "5h",
				RemainingPercent: &rem,
				ResetAt:          resetAt,
			}},
		}},
	}}
	merged := harness.MergeClusterQuotas(quotas, nil, cfg.AccountAliases, now)
	if len(merged.Accounts) != 1 {
		t.Fatalf("expected 1 merged quota account, got %d", len(merged.Accounts))
	}
	acctKey := merged.Accounts[0].AccountKey

	// Tick 1: push fails -> must NOT mark WarnSentAt in SQLite!
	h.evaluateClusterQuotasForAlerts(cfg, quotas, now)
	if sender.sent.Load() != 0 {
		t.Fatalf("expected 0 delivered pushes on failing tick, got %d", sender.sent.Load())
	}
	st1, err := store.GetQuotaAlertState(acctKey, "5h")
	if err == nil && st1 != nil && st1.WarnSentAt != "" {
		t.Fatalf("expected WarnSentAt empty after failed push so alert can retry, got %+v", st1)
	}

	// Tick 2: push recovers -> warn alert MUST be retried and delivered!
	sender.fail.Store(false)
	h.evaluateClusterQuotasForAlerts(cfg, quotas, now.Add(5*time.Minute))
	if sender.sent.Load() != 1 {
		t.Fatalf("expected warn alert retried and delivered once push recovered, got sent=%d", sender.sent.Load())
	}
	st2, err := store.GetQuotaAlertState(acctKey, "5h")
	if err != nil || st2 == nil || st2.WarnSentAt == "" {
		t.Fatalf("expected WarnSentAt recorded after successful push, got st=%+v err=%v", st2, err)
	}

	// Tick 3: already marked sent in this cycle -> must NOT duplicate!
	h.evaluateClusterQuotasForAlerts(cfg, quotas, now.Add(10*time.Minute))
	if sender.sent.Load() != 1 {
		t.Fatalf("expected no duplicate warn alert in same cycle, got sent=%d", sender.sent.Load())
	}
}
