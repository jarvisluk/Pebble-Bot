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
