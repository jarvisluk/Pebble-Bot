package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func attachTestPushSender(t *testing.T, h *Hub) *hubTestPushSender {
	t.Helper()
	sender := &hubTestPushSender{ch: make(chan push.SendRequest, 32)}
	oldPush := h.push
	mgr := push.NewManagerWithSender(h.Store(), sender)
	mgr.SetDispatchGuard(h.shouldDispatchPush)
	mgr.SetAlertDedup(h.claimMeshPushAlert)
	mgr.SetAlertDedupRelease(h.releaseMeshPushAlert)
	mgr.SetDiagLogger(h.LogDiag)
	h.push = mgr
	if oldPush != nil {
		oldPush.Close()
	}
	tbMust(t, h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-wake-test",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef1111",
		Enabled:   true,
	}))
	return sender
}

func waitBotMessagePushAlert(t *testing.T, sender *hubTestPushSender, wantBotID, wantBodySubstr string) push.APNSPayload {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case req := <-sender.ch:
			if req.PushType != push.PushTypeAlert {
				continue
			}
			pl, ok := req.Payload.(push.APNSPayload)
			if !ok || pl.Kind != "bot_message" || pl.BotID != wantBotID {
				continue
			}
			if wantBodySubstr == "" || (pl.APS.Alert != nil && strings.Contains(pl.APS.Alert.Body, wantBodySubstr)) {
				return pl
			}
		case <-deadline:
			t.Fatalf("timed out waiting for bot_message push alert for bot=%s containing %q", wantBotID, wantBodySubstr)
		}
	}
}

func assertNoBotMessagePushAlert(t *testing.T, sender *hubTestPushSender, wait time.Duration) {
	t.Helper()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case req := <-sender.ch:
			if req.PushType == push.PushTypeAlert {
				if pl, ok := req.Payload.(push.APNSPayload); ok && pl.Kind == "bot_message" {
					t.Fatalf("unexpected bot_message push alert: %+v", pl)
				}
			}
		case <-timer.C:
			return
		}
	}
}

func countVisibleAssistantMsgs(t *testing.T, h *Hub, botID string) []state.ChatMessage {
	t.Helper()
	msgs, err := h.Messages(botID, 200)
	tbMust(t, err)
	var out []state.ChatMessage
	for _, m := range msgs {
		if m.Role == "assistant" {
			out = append(out, m)
		}
	}
	return out
}

func TestWakeTurnAutoDeliverAndPush(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "wakeautofake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "s_wake_auto",
				Text:       "Digest ready for " + opts.Prompt,
				DurationMs: 25, // < alertMinRunDuration to prove forcePushAlert fires on fast wake turns
			}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	sender := attachTestPushSender(t, h)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	sources := []struct {
		name   string
		source string
		prompt string
	}{
		{name: "task_wake", source: "task:tsk_auto_1", prompt: "task-alpha"},
		{name: "scheduled_wakeup", source: "system:wakeup", prompt: "wakeup-beta"},
		{name: "ripple_wake", source: "ripple:rpl_auto_1", prompt: "ripple-gamma"},
		{name: "routine_notify_wake", source: "routine:Morning Digest", prompt: "routine-delta"},
	}

	for i, tc := range sources {
		_, err := h.Send(ctx, "ops", tc.prompt, SendOptions{Source: tc.source})
		tbMustf(t, err, "%s Send failed: %v", tc.name)

		wantText := "Digest ready for " + tc.prompt
		asst := countVisibleAssistantMsgs(t, h, "ops")
		tbFailIf(t, len(asst) != i+1, "%s: expected %d assistant messages, got %d: %+v", tc.name, i+1, len(asst), asst)
		tbFailIf(t, asst[i].Text != wantText, "%s: assistant text = %q, want %q", tc.name, asst[i].Text, wantText)

		// Verify SSE message event broadcast to online clients.
		sawSSE := false
		deadline := time.After(2 * time.Second)
		for !sawSSE {
			select {
			case ev := <-evCh:
				if ev.Type == "message" && ev.BotID == "ops" {
					if m, ok := ev.Payload.(state.ChatMessage); ok && m.Role == "assistant" && m.Text == wantText {
						sawSSE = true
					}
				}
			case <-deadline:
				t.Fatalf("%s: timed out waiting for SSE assistant message %q", tc.name, wantText)
			}
		}

		// Verify push notification triggered immediately despite <5s turn duration.
		waitBotMessagePushAlert(t, sender, "ops", wantText)

		// Verify BotStatus preview/lastMessage updated to the auto-delivered assistant message.
		statuses, err := h.Status("ops")
		tbMust(t, err)
		tbFailIf(t, len(statuses) != 1 || statuses[0].LastMessage == nil || statuses[0].LastMessage.Text != wantText,
			"%s: expected status LastMessage=%q, got %+v", tc.name, wantText, statuses)
	}

	// Inbound wake prompts must never leak as role="user".
	allVisible, err := h.Messages("ops", 200)
	tbMust(t, err)
	for _, m := range allVisible {
		tbFailIf(t, m.Role == "user", "wake prompt leaked as visible user message: %+v", m)
	}
}

func TestWakeTurnOutboundToolDedupNoSecondMessage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu       sync.Mutex
		hRef     *Hub
		scenario string
	)
	th := &taskTestHarness{
		kind: "wakededupfake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sc := scenario
			hInst := hRef
			mu.Unlock()
			switch sc {
			case "send_message_then_note":
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Explicit summary via send_message", nil); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "Sent the summary to the user."}, nil
			case "send_message_then_no_reply":
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Explicit summary 2", nil); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "NO_REPLY"}, nil
			case "send_card_then_note":
				if _, err := hInst.CreateChatCard(opts.Bot.ID, ChatCardCreateRequest{
					Kind:  "confirm",
					Title: "Approve deploy?",
				}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "Sent confirmation card to user."}, nil
			case "request_secret_then_note":
				if _, err := hInst.RequestSecret(runCtx, opts.Bot.ID, SecretRequestParams{
					Label:  "Prod API Token",
					Preset: SecretPresetAPIToken,
					Async:  true,
				}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "Waiting for user to enter token."}, nil
			case "request_takeover_then_note":
				if _, ok := hInst.BeginBotTakeover(opts.Bot.ID, "local", "Ops", "Scan QR code", "Browser", "local"); !ok {
					return nil, errors.New("BeginBotTakeover returned false")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "Waiting for manual takeover."}, nil
			case "vault_auto_approve_then_plain_report":
				if _, err := hInst.RequestSecret(runCtx, opts.Bot.ID, SecretRequestParams{
					Label:  "Auto Login",
					Preset: SecretPresetWebsiteLogin,
					URL:    "https://auto.example.com",
					Async:  true,
				}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "Checked service using vault token: healthy."}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dedup", Text: "NO_REPLY"}, nil
			}
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	mu.Lock()
	hRef = h
	mu.Unlock()

	runScenario := func(sc, source string) {
		t.Helper()
		mu.Lock()
		scenario = sc
		mu.Unlock()
		_, err := h.Send(ctx, "ops", "wake:"+sc, SendOptions{Source: source})
		tbMustf(t, err, "scenario %s failed: %v", sc)
	}

	// 1. send_message + trailing closing text -> only 1 assistant message (no duplicate).
	runScenario("send_message_then_note", "task:tsk_d1")
	asst := countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 1 || asst[0].Text != "Explicit summary via send_message", "send_message+note must not duplicate: %+v", asst)

	// 2. send_message + NO_REPLY -> only 1 new assistant message.
	runScenario("send_message_then_no_reply", "system:wakeup")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 2 || asst[1].Text != "Explicit summary 2", "send_message+NO_REPLY must not duplicate: %+v", asst)

	// 3. send_card + trailing text -> 0 new assistant messages (card already shown to user).
	runScenario("send_card_then_note", "ripple:rpl_d1")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 2, "send_card+note must not emit duplicate assistant message: %+v", asst)

	// 4. request_secret (async pending prompt) + trailing text -> 0 new assistant messages.
	runScenario("request_secret_then_note", "task:tsk_d2")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 2, "request_secret+note must not emit duplicate assistant message: %+v", asst)

	// 5. request_takeover (BeginBotTakeover) + trailing text -> 0 new assistant messages.
	runScenario("request_takeover_then_note", "routine:Check")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 2, "request_takeover+note must not emit duplicate assistant message: %+v", asst)

	// 6. Silent Vault auto-approve (no user prompt shown) MUST NOT suppress plain-text report.
	svc, err := h.EnsureVault()
	tbMust(t, err)
	pwAuto := "secret-auto-pw"
	trueVal := true
	_, err = svc.UpsertItem(vault.UpsertInput{
		Title:       "Auto Login",
		Kind:        vault.KindWebsiteLogin,
		URL:         "https://auto.example.com",
		Username:    "u1",
		Password:    &pwAuto,
		AutoApprove: &trueVal,
	})
	tbMust(t, err)
	runScenario("vault_auto_approve_then_plain_report", "task:tsk_d3")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != 3 || asst[2].Text != "Checked service using vault token: healthy.",
		"silent vault auto-approve must still allow wake plain-text auto-delivery: %+v", asst)
}

func TestWakeTurnSilentBoundariesNoReplyEmptyLeakedTagAndError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu      sync.Mutex
		nextOut string
		nextErr error
	)
	th := &taskTestHarness{
		kind: "wakesilentfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			out, err := nextOut, nextErr
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_silent", Text: out}, err
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	sender := attachTestPushSender(t, h)

	cases := []struct {
		name   string
		source string
		out    string
		err    error
	}{
		{name: "bare_no_reply", source: "task:tsk_s1", out: "NO_REPLY"},
		{name: "backtick_no_reply", source: "system:wakeup", out: "  `NO_REPLY`  "},
		{name: "bold_no_reply", source: "ripple:rpl_s1", out: "**NO_REPLY**"},
		{name: "punct_no_reply", source: "routine:Quiet", out: "no_reply."},
		{name: "empty", source: "task:tsk_s2", out: ""},
		{name: "whitespace_only", source: "system:wakeup", out: "  \n\t  "},
		{name: "leaked_control_tag", source: "task:tsk_s3", out: "< Thought: waiting for other worker to finish"},
		{name: "error_with_partial_text", source: "task:tsk_s4", out: "half-baked internal crash trace", err: errors.New("synthetic fatal wake error")},
	}

	for _, tc := range cases {
		mu.Lock()
		nextOut, nextErr = tc.out, tc.err
		mu.Unlock()
		_, err := h.Send(ctx, "ops", "wake:"+tc.name, SendOptions{Source: tc.source})
		if tc.err != nil {
			tbFailIf(t, err == nil, "%s: expected error, got nil", tc.name)
		} else {
			tbMustf(t, err, "%s: Send failed: %v", tc.name)
		}
	}

	msgs, err := h.Messages("ops", 200)
	tbMust(t, err)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "assistant", "silent/error wake turn must not emit visible assistant message: %+v", m)
		tbFailIf(t, m.Role == "system" && m.Text == "No response returned.", "wake turn must not emit No response returned.: %+v", m)
		tbFailIf(t, strings.Contains(m.Text, "half-baked internal crash trace"), "partial error text leaked to visible chat: %+v", m)
	}
	assertNoBotMessagePushAlert(t, sender, 150*time.Millisecond)
}

func TestWakeTurnEndToEndEntryPointsAndPeerIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu             sync.Mutex
		wakeupReplyVal string
	)
	th := &taskTestHarness{
		kind: "wakee2efake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			// Sub-bot worker turns (PEBBLE_TASK_ID set)
			if tid := opts.ExtraEnv["PEBBLE_TASK_ID"]; tid != "" {
				if strings.Contains(opts.Prompt, "async peer question") {
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_peer_task", Text: "async peer answer for flint"}, nil
				}
				if strings.Contains(opts.Prompt, "desktop wake goal") {
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_desk_task", Text: "desktop form submitted"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_worker_task", Text: "worker finished audit"}, nil
			}
			// Main session turns
			switch {
			case strings.Contains(opts.Prompt, "[Async reply from bot:prism"):
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_flint", Text: "flint internal ack to prism"}, nil
			case strings.Contains(opts.Prompt, "[Message from bot:flint]") && strings.Contains(opts.Prompt, "sync internal lookup"):
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_peer", Text: "sync internal peer reply"}, nil
			case strings.Contains(opts.Prompt, "[Task completed: Worker Audit"):
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "Audit complete: no regressions found.", DurationMs: 20}, nil
			case strings.Contains(opts.Prompt, "[Task completed: Desktop Submit"):
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "Desktop submission succeeded.", DurationMs: 20}, nil
			case strings.Contains(opts.Prompt, "[Deferred wakeup"):
				mu.Lock()
				reply := wakeupReplyVal
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: reply, DurationMs: 20}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_main", Text: "NO_REPLY"}, nil
			}
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
		}
	})
	h.setTaskWakeCoalesceWindow(-1) // flush immediately in test
	sender := attachTestPushSender(t, h)
	waitBotIdle := func(botID string) {
		t.Helper()
		waitForCondition(t, 3*time.Second, func() bool {
			st, err := h.Status(botID)
			if err != nil || len(st) != 1 || st[0].Busy || st[0].Queued != 0 {
				return false
			}
			h.hopsMu.Lock()
			_, hasActiveHop := h.hops[botID]
			h.hopsMu.Unlock()
			return !hasActiveHop
		}, "bot "+botID+" idle")
	}

	// 1. task_spawn(delivery="wake") -> worker completes -> wakes coordinator -> auto-delivers plain text + push alert.
	tkWorker, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "flint",
		Title:    "Worker Audit",
		Prompt:   "run audit",
		Delivery: state.TaskDeliveryWake,
	})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tkWorker.ID)))
	waitForCondition(t, 3*time.Second, func() bool {
		for _, m := range countVisibleAssistantMsgs(t, h, "flint") {
			if m.Text == "Audit complete: no regressions found." {
				return true
			}
		}
		return false
	}, "worker wake auto-delivered assistant message")
	waitBotMessagePushAlert(t, sender, "flint", "Audit complete: no regressions found.")
	waitBotIdle("flint")

	// 2. desktop_task(delivery="wake") -> desktop worker completes -> wakes coordinator -> auto-delivers plain text + push alert.
	tkDesktop, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "flint",
		Kind:     state.TaskKindDesktop,
		Title:    "Desktop Submit",
		Prompt:   "desktop wake goal",
		Delivery: state.TaskDeliveryWake,
	})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tkDesktop.ID)))
	waitForCondition(t, 3*time.Second, func() bool {
		for _, m := range countVisibleAssistantMsgs(t, h, "flint") {
			if m.Text == "Desktop submission succeeded." {
				return true
			}
		}
		return false
	}, "desktop wake auto-delivered assistant message")
	waitBotMessagePushAlert(t, sender, "flint", "Desktop submission succeeded.")
	waitBotIdle("flint")

	// 3. ScheduleWakeup -> fires -> plain text auto-delivered + push alert; NO_REPLY stays silent.
	clk := newFakeWakeupClock(time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC))
	h.setNowFunc(clk.Now)
	h.setAfterFunc(clk.AfterFunc)

	mu.Lock()
	wakeupReplyVal = "Scheduled health check: all green."
	mu.Unlock()
	_, err = h.ScheduleWakeup(ctx, "flint", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "flint",
		DelaySec:   10,
		Prompt:     "Verify deployment health",
	})
	tbMust(t, err)
	clk.AdvanceAndFireAll(15 * time.Second)
	waitForCondition(t, 3*time.Second, func() bool {
		for _, m := range countVisibleAssistantMsgs(t, h, "flint") {
			if m.Text == "Scheduled health check: all green." {
				return true
			}
		}
		return false
	}, "scheduled wakeup auto-delivered assistant message")
	waitBotMessagePushAlert(t, sender, "flint", "Scheduled health check: all green.")
	waitBotIdle("flint")

	beforeSilentCount := len(countVisibleAssistantMsgs(t, h, "flint"))
	mu.Lock()
	wakeupReplyVal = "NO_REPLY"
	mu.Unlock()
	wQuiet, err := h.ScheduleWakeup(ctx, "flint", ScheduleWakeupRequest{
		TargetKind: state.WakeupTargetBot,
		TargetID:   "flint",
		DelaySec:   10,
		Prompt:     "Quiet check",
	})
	tbMust(t, err)
	clk.AdvanceAndFireAll(15 * time.Second)
	waitForCondition(t, 3*time.Second, func() bool {
		got, ok, _ := h.Store().GetDeferredWakeup(wQuiet.Wakeup.ID)
		return ok && got.Status == state.WakeupStatusFired
	}, "quiet scheduled wakeup fired")
	waitBotIdle("flint")
	assertNoBotMessagePushAlert(t, sender, 150*time.Millisecond)
	tbFailIf(t, len(countVisibleAssistantMsgs(t, h, "flint")) != beforeSilentCount,
		"NO_REPLY scheduled wakeup must not emit visible assistant message")

	// 4. Cross-bot internal peer isolation: sync MessageBot(NotifyUser=false) AND async replyDelivery=wake must NEVER leak to user chat.
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "sync internal lookup", 0, MessageBotOptions{Audience: CrossBotAudiencePeer})
	tbMust(t, err)
	tbFailIf(t, len(countVisibleAssistantMsgs(t, h, "prism")) != 0,
		"sync internal peer handoff must not leak to prism user chat: %+v", countVisibleAssistantMsgs(t, h, "prism"))

	asyncPeerTask, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "async peer question", 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryWake,
		Audience:      CrossBotAudiencePeer,
	})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, asyncPeerTask.ID)))
	waitForCondition(t, 3*time.Second, func() bool {
		collab, cErr := h.CollabMessages("flint", "prism", 20)
		if cErr != nil {
			return false
		}
		for _, m := range collab {
			if m.Role == "bot_out" && strings.Contains(m.Text, "flint internal ack to prism") {
				return true
			}
		}
		return false
	}, "async peer reply wake delivered to flint collab log")
	tbFailIf(t, len(countVisibleAssistantMsgs(t, h, "prism")) != 0,
		"async internal peer handoff must not leak to prism user chat: %+v", countVisibleAssistantMsgs(t, h, "prism"))
	tbFailIf(t, len(countVisibleAssistantMsgs(t, h, "flint")) != beforeSilentCount,
		"async peer reply wake must not leak internal peer ack to flint user chat: %+v", countVisibleAssistantMsgs(t, h, "flint"))
	assertNoBotMessagePushAlert(t, sender, 150*time.Millisecond)
}

func TestUnifiedDeliveryPolicyDecisionTable(t *testing.T) {
	t.Parallel()

	// 1. isUserFacingTurn classification across all trigger sources.
	facingCases := []struct {
		name    string
		opts    SendOptions
		steered bool
		want    bool
	}{
		{name: "direct_web", opts: SendOptions{Source: "web"}, want: true},
		{name: "direct_mobile", opts: SendOptions{Source: "mobile"}, want: true},
		{name: "direct_empty", opts: SendOptions{}, want: true},
		{name: "desktop_task", opts: SendOptions{Source: "desktop_task"}, want: true},
		{name: "card_resume", opts: SendOptions{Source: "card:card_1"}, want: true},
		{name: "secret_resume", opts: SendOptions{Source: "system:secret"}, want: true},
		{name: "takeover_resume", opts: SendOptions{Source: "system:takeover"}, want: true},
		{name: "task_wake", opts: SendOptions{Source: "task:tsk_1"}, want: true},
		{name: "ripple_wake", opts: SendOptions{Source: "ripple:rpl_1"}, want: true},
		{name: "routine_wake", opts: SendOptions{Source: "routine:Daily"}, want: true},
		{name: "schedule_wake", opts: SendOptions{Source: "schedule:hourly"}, want: true},
		{name: "scheduled_wakeup", opts: SendOptions{Source: "system:wakeup"}, want: true},
		{name: "cross_bot_notify_user", opts: SendOptions{Source: "bot:flint", FromBotID: "flint", NotifyUser: true}, want: true},
		{name: "user_steered_webhook", opts: SendOptions{Source: "webhook"}, steered: true, want: true},
		{name: "cross_bot_peer_only", opts: SendOptions{Source: "bot:flint", FromBotID: "flint", NotifyUser: false}, want: false},
		{name: "cross_bot_async_reply_peer", opts: SendOptions{Source: "bot_reply:tsk_1", FromBotID: "prism", NotifyUser: false}, want: false},
		{name: "http_webhook", opts: SendOptions{Source: "webhook"}, want: false},
		{name: "auto_compact", opts: SendOptions{Source: "auto_compact", autoCompact: true}, want: false},
		{name: "pebble_compact", opts: SendOptions{Source: "pebble_compact", pebbleCompact: true}, want: false},
	}
	for _, tc := range facingCases {
		if got := isUserFacingTurn(tc.opts, tc.steered); got != tc.want {
			t.Fatalf("isUserFacingTurn(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// 2. isUserOutboundToolName matches all 4 outbound tools across MCP/harness prefixes.
	for _, name := range []string{
		"send_message", "mcp__pebble__send_message", "MCP Tool send_message",
		"send_card", "pebble:send_card",
		"request_secret", "pebble/request_secret",
		"request_takeover", "pebble.request_takeover",
	} {
		tbFailIf(t, !isUserOutboundToolName(name), "expected %q to match isUserOutboundToolName", name)
	}
	for _, name := range []string{"read_file", "bash", "call_tool", "task_spawn", "pebble secret revoke"} {
		tbFailIf(t, isUserOutboundToolName(name), "expected %q NOT to match isUserOutboundToolName", name)
	}

	// 3. decideUserFacingDelivery unified rules across direct, wake, and cross-bot NotifyUser turns.
	for _, mode := range []struct {
		name       string
		directUser bool
		isCrossBot bool
		wantPush   bool
	}{
		{name: "direct_chat", directUser: true, isCrossBot: false, wantPush: false},
		{name: "background_wake", directUser: false, isCrossBot: false, wantPush: true},
		{name: "cross_bot_notify", directUser: false, isCrossBot: true, wantPush: true},
	} {
		// Rule 1: NO_REPLY always silent.
		d := decideUserFacingDelivery(userFacingDeliveryInput{
			RawText: "NO_REPLY", DirectUserTurn: mode.directUser, IsCrossBot: mode.isCrossBot,
		})
		tbFailIf(t, d.Action != deliveryActionSilent, "%s NO_REPLY: got action %v", mode.name, d.Action)

		// Rule 1b: NO_REPLY after mid-turn outbound + subsequent tool -> still silent.
		d = decideUserFacingDelivery(userFacingDeliveryInput{
			RawText: "NO_REPLY", DirectUserTurn: mode.directUser, IsCrossBot: mode.isCrossBot,
			HasSentMessage: true, HasUserOutbound: true, HasWorkAfterOutbound: true,
		})
		tbFailIf(t, d.Action != deliveryActionSilent || !d.BackfillTurnMetaOnLast, "%s outbound+tool+NO_REPLY: got %+v", mode.name, d)

		// Rule 2: Outbound with NO subsequent tool -> trailing text suppressed (no duplicate).
		d = decideUserFacingDelivery(userFacingDeliveryInput{
			RawText: "Done sending above.", DirectUserTurn: mode.directUser, IsCrossBot: mode.isCrossBot,
			HasSentMessage: true, HasUserOutbound: true, HasWorkAfterOutbound: false,
		})
		tbFailIf(t, d.Action != deliveryActionSilent || !d.BackfillTurnMetaOnLast, "%s outbound_no_work: got %+v", mode.name, d)

		// Rule 3a: No outbound + substantive text -> delivered.
		d = decideUserFacingDelivery(userFacingDeliveryInput{
			RawText: "Final conclusion.", DirectUserTurn: mode.directUser, IsCrossBot: mode.isCrossBot,
		})
		tbFailIf(t, d.Action != deliveryActionDeliverAssistant || d.FinalText != "Final conclusion." || d.ForcePushAlert != mode.wantPush,
			"%s plain_deliver: got %+v", mode.name, d)

		// Rule 3b: Mid-turn outbound + subsequent tool + new substantive text -> delivered!
		d = decideUserFacingDelivery(userFacingDeliveryInput{
			RawText: "Checked logs: root cause is OOM.", DirectUserTurn: mode.directUser, IsCrossBot: mode.isCrossBot,
			HasSentMessage: true, HasUserOutbound: true, HasWorkAfterOutbound: true,
			SentTexts: []string{"Checking logs now..."},
		})
		tbFailIf(t, d.Action != deliveryActionDeliverAssistant || d.FinalText != "Checked logs: root cause is OOM." || d.ForcePushAlert != mode.wantPush || d.BackfillTurnMetaOnLast,
			"%s outbound+tool+final: got %+v", mode.name, d)
	}
}

func TestUnifiedUserFacingDeliveryMidTurnOutboundAndSubsequentTools(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu       sync.Mutex
		hRef     *Hub
		scenario string
	)
	th := &taskTestHarness{
		kind: "unifieddeliveryfake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sc := scenario
			hInst := hRef
			mu.Unlock()
			switch sc {
			case "send_msg_then_tool_then_final":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("mcp__pebble__send_message") })
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Checking logs now...", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Found root cause: worker OOM.", DurationMs: 25, Usage: harness.Usage{CostUSD: 0.011}}, nil

			case "send_card_then_tool_then_final":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("call_tool") })
				if _, err := hInst.CreateChatCard(opts.Bot.ID, ChatCardCreateRequest{Kind: "confirm", Title: "Approve fix?"}); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("bash") })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Dry-run verified clean while awaiting approval.", DurationMs: 25}, nil

			case "request_secret_then_tool_then_final":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("call_tool") })
				if _, err := hInst.RequestSecret(runCtx, opts.Bot.ID, SecretRequestParams{Label: "API Key", Preset: SecretPresetAPIToken, Async: true}); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Pre-check completed; ready once token is submitted.", DurationMs: 25}, nil

			case "request_takeover_then_tool_then_final":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("call_tool") })
				if _, ok := hInst.BeginBotTakeover(opts.Bot.ID, "local", "Ops", "Scan QR", "Browser", "local"); !ok {
					return nil, errors.New("BeginBotTakeover returned false")
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("bash") })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Saved snapshot while waiting for takeover.", DurationMs: 25}, nil

			case "send_msg_then_tool_then_second_send_no_dup":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_message") })
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Step 1 progress", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("bash") })
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_message") })
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Step 2 final report", nil); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Already sent final report above.", DurationMs: 25}, nil

			case "send_msg_then_tool_then_send_card_no_dup":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_message") })
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Checking options...", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("call_tool") })
				if _, err := hInst.CreateChatCard(opts.Bot.ID, ChatCardCreateRequest{Kind: "confirm", Title: "Pick option A?"}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Card sent above, waiting.", DurationMs: 25}, nil

			case "send_msg_then_tool_then_no_reply":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_message") })
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Final update already sent", nil); err != nil {
					return nil, err
				}
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("pebble secret revoke") })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "NO_REPLY", DurationMs: 25}, nil

			case "send_card_only_no_dup":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("send_card") })
				if _, err := hInst.CreateChatCard(opts.Bot.ID, ChatCardCreateRequest{Kind: "confirm", Title: "Direct chat confirm"}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "Sent the confirmation card above.", DurationMs: 25}, nil

			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_uni", Text: "NO_REPLY"}, nil
			}
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: th.Kind()},
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
		}
	})
	mu.Lock()
	hRef = h
	mu.Unlock()
	sender := attachTestPushSender(t, h)

	runWake := func(sc, source string) {
		t.Helper()
		mu.Lock()
		scenario = sc
		mu.Unlock()
		_, err := h.Send(ctx, "ops", "trigger:"+sc, SendOptions{Source: source})
		tbMustf(t, err, "%s (%s) failed: %v", sc, source)
	}

	// 1. Mid-turn send_message -> subsequent tool -> final non-NO_REPLY text delivered across ALL user-facing wake sources + direct chat!
	wakeSources := []string{"web", "task:tsk_u1", "system:wakeup", "ripple:rpl_u1", "routine:Hourly"}
	for _, src := range wakeSources {
		before := len(countVisibleAssistantMsgs(t, h, "ops"))
		runWake("send_msg_then_tool_then_final", src)
		asst := countVisibleAssistantMsgs(t, h, "ops")
		tbFailIf(t, len(asst) != before+2, "source=%s: expected 2 assistant messages (mid-turn + final), got %d -> %d: %+v", src, before, len(asst), asst[before:])
		tbFailIf(t, asst[before].Text != "Checking logs now..." || asst[before+1].Text != "Found root cause: worker OOM.",
			"source=%s: unexpected assistant messages: %+v", src, asst[before:])
		if src != "web" {
			// Wait for both push alerts (mid-turn send_message + auto-delivered final answer).
			waitBotMessagePushAlert(t, sender, "ops", "Checking logs now...")
			waitBotMessagePushAlert(t, sender, "ops", "Found root cause: worker OOM.")
		} else {
			waitBotMessagePushAlert(t, sender, "ops", "Checking logs now...")
		}
	}

	// 2. Mid-turn send_card / request_secret / request_takeover -> subsequent tool -> final text delivered + pushed!
	for _, tc := range []struct {
		sc       string
		source   string
		wantText string
	}{
		{sc: "send_card_then_tool_then_final", source: "task:tsk_u2", wantText: "Dry-run verified clean while awaiting approval."},
		{sc: "request_secret_then_tool_then_final", source: "system:wakeup", wantText: "Pre-check completed; ready once token is submitted."},
		{sc: "request_takeover_then_tool_then_final", source: "ripple:rpl_u2", wantText: "Saved snapshot while waiting for takeover."},
	} {
		before := len(countVisibleAssistantMsgs(t, h, "ops"))
		runWake(tc.sc, tc.source)
		asst := countVisibleAssistantMsgs(t, h, "ops")
		tbFailIf(t, len(asst) != before+1 || asst[before].Text != tc.wantText,
			"%s: expected final reply %q delivered after post-outbound tool work, got %+v", tc.sc, tc.wantText, asst[before:])
		waitBotMessagePushAlert(t, sender, "ops", tc.wantText)
	}

	// 3. Mid-turn send_message -> tool -> 2nd send_message (no tool after 2nd) -> trailing chatter NOT duplicated!
	before := len(countVisibleAssistantMsgs(t, h, "ops"))
	runWake("send_msg_then_tool_then_second_send_no_dup", "task:tsk_u3")
	asst := countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before+2 || asst[before].Text != "Step 1 progress" || asst[before+1].Text != "Step 2 final report",
		"2nd send_message without subsequent tool must suppress trailing chatter: %+v", asst[before:])
	waitBotMessagePushAlert(t, sender, "ops", "Step 1 progress")
	waitBotMessagePushAlert(t, sender, "ops", "Step 2 final report")
	assertNoBotMessagePushAlert(t, sender, 120*time.Millisecond)

	// 4. Mid-turn send_message -> tool -> send_card (no tool after send_card) -> trailing chatter NOT duplicated!
	before = len(countVisibleAssistantMsgs(t, h, "ops"))
	runWake("send_msg_then_tool_then_send_card_no_dup", "system:wakeup")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before+1 || asst[before].Text != "Checking options...",
		"send_card as last outbound must suppress trailing chatter: %+v", asst[before:])
	waitBotMessagePushAlert(t, sender, "ops", "Checking options...")
	assertNoBotMessagePushAlert(t, sender, 120*time.Millisecond)

	// 5. Mid-turn send_message -> tool -> NO_REPLY -> stays silent (only the send_message bubble).
	before = len(countVisibleAssistantMsgs(t, h, "ops"))
	runWake("send_msg_then_tool_then_no_reply", "task:tsk_u4")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before+1 || asst[before].Text != "Final update already sent",
		"NO_REPLY after post-send tool must stay silent: %+v", asst[before:])
	waitBotMessagePushAlert(t, sender, "ops", "Final update already sent")
	assertNoBotMessagePushAlert(t, sender, 120*time.Millisecond)

	// 6. Direct user chat (web) with send_card and NO subsequent tool -> trailing chatter NOT duplicated (unified rule!).
	before = len(countVisibleAssistantMsgs(t, h, "ops"))
	runWake("send_card_only_no_dup", "web")
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before, "direct chat send_card without subsequent tool must not emit duplicate assistant bubble: %+v", asst[before:])

	// 7. User-facing cross-bot handoff (NotifyUser=true): mid-turn send_message -> tool -> final reply delivered + pushed!
	before = len(countVisibleAssistantMsgs(t, h, "ops"))
	mu.Lock()
	scenario = "send_msg_then_tool_then_final"
	mu.Unlock()
	_, err := h.MessageBotWithOptions(ctx, "flint", "ops", "Please check logs and report to user", 0, MessageBotOptions{NotifyUser: true})
	tbMust(t, err)
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before+2 || asst[before].Text != "Checking logs now..." || asst[before+1].Text != "Found root cause: worker OOM.",
		"cross-bot NotifyUser mid-turn send_message + tool must deliver final reply: %+v", asst[before:])
	waitBotMessagePushAlert(t, sender, "ops", "Checking logs now...")
	waitBotMessagePushAlert(t, sender, "ops", "Found root cause: worker OOM.")

	// 8. Pure internal peer-to-peer cross-bot (NotifyUser=false): mid-turn send_message -> tool -> peer reply stays internal (bot_out ONLY, NOT leaked to user chat!).
	before = len(countVisibleAssistantMsgs(t, h, "ops"))
	mu.Lock()
	scenario = "send_msg_then_tool_then_final"
	mu.Unlock()
	resPeer, err := h.MessageBotWithOptions(ctx, "flint", "ops", "Internal peer check", 0, MessageBotOptions{NotifyUser: false})
	tbMust(t, err)
	tbFailIf(t, resPeer.Text != "Found root cause: worker OOM.", "unexpected peer return: %+v", resPeer)
	asst = countVisibleAssistantMsgs(t, h, "ops")
	tbFailIf(t, len(asst) != before+1 || asst[before].Text != "Checking logs now...",
		"pure internal peer-to-peer turn must NOT auto-deliver final peer text to user chat: %+v", asst[before:])
	waitBotMessagePushAlert(t, sender, "ops", "Checking logs now...")
	assertNoBotMessagePushAlert(t, sender, 120*time.Millisecond)
}
