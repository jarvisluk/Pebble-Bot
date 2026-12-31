package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCrossBotAutoTitleStripsSystemPrefixes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "titlefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
		}
	})

	// 1. MessageBotAsync derives title from real message content instead of "Message from flint".
	asyncTask, err := h.MessageBotAsync(ctx, "flint", "prism", "排查移动端登录超时问题\n详细日志见附件", 0)
	tbFailIf(t, err != nil, "MessageBotAsync: %v", err)
	tbFailIf(t, asyncTask.Title != "排查移动端登录超时问题 详细日志见附件", "async cross-bot title = %q, want clean message body", asyncTask.Title)
	tbMust(t, tbDrop1(h.WaitTask(ctx, asyncTask.ID)))

	// 2. SpawnTask without Title strips [Message from bot:...] prefix from prompt.
	tk1, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "prism",
		Prompt:   "[Message from bot:flint]\n核对发布窗口并汇总风险\n\n[Cross-bot routing note: plain text goes back to flint]",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil, "SpawnTask 1: %v", err)
	tbFailIf(t, tk1.Title != "核对发布窗口并汇总风险", "SpawnTask auto title = %q, want %q", tk1.Title, "核对发布窗口并汇总风险")
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk1.ID)))

	// 3. SpawnTask with explicit wrapper-only title ("message from bot" / "[Message from bot:flint]") falls back to cleaned prompt.
	tk2, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "prism",
		Title:    "message from bot",
		Prompt:   "[Message from bot:flint]\n修复后台任务列表标题展示",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil, "SpawnTask 2: %v", err)
	tbFailIf(t, tk2.Title != "修复后台任务列表标题展示", "SpawnTask bare wrapper title = %q, want %q", tk2.Title, "修复后台任务列表标题展示")
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk2.ID)))

	// 4. SpawnTask with prefixed explicit title strips the prefix.
	tk3, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "prism",
		Title:    "[Message from bot:flint] 补齐回归单测",
		Prompt:   "ignored prompt",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil, "SpawnTask 3: %v", err)
	tbFailIf(t, tk3.Title != "补齐回归单测", "SpawnTask prefixed explicit title = %q, want %q", tk3.Title, "补齐回归单测")
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk3.ID)))

	// 5. CreateRipple strips system prefixes from goal when deriving title.
	rip, err := h.CreateRipple(ctx, RippleCreateRequest{
		BotID: "prism",
		Goal:  "[Message from bot:flint]\n重做跨端同步状态机",
	})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	tbFailIf(t, rip.Title != "重做跨端同步状态机", "Ripple title = %q, want %q", rip.Title, "重做跨端同步状态机")
}

func TestCrossBotSyncRoutingAndNotifyUserFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu          sync.Mutex
		seenPrompts []string
		h           *Hub
	)
	th := &taskTestHarness{
		kind: "syncroutefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenPrompts = append(seenPrompts, opts.Prompt)
			mu.Unlock()
			switch {
			case strings.Contains(opts.Prompt, "CALL_SEND_MSG"):
				if _, err := h.SendOutboundMessage(opts.Bot.ID, "Junrong，关于定价方案需要你拍板：A 还是 B？", nil); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_prism", Text: "已转达 Junrong 等待拍板"}, nil
			case strings.Contains(opts.Prompt, "CALL_SEND_CARD"):
				if _, err := h.CreateChatCard(opts.Bot.ID, ChatCardCreateRequest{
					Kind:  "confirm",
					Title: "确认发布方案",
				}); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_prism", Text: "已发确认卡片给 Junrong"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_prism", Text: "内部核对完成：当前库存 42"}, nil
			}
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
		}
	})

	countAssistant := func(botID string) []state.ChatMessage {
		msgs, err := h.Messages(botID, 100)
		tbMust(t, err)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "assistant" {
				out = append(out, m)
			}
		}
		return out
	}

	// 1. Default peer-to-peer lookup (notifyUser=false, no send_message): zero user chat noise.
	res, err := h.MessageBot(ctx, "flint", "prism", "帮我查下当前库存", 0)
	tbFailIf(t, err != nil || res.Text != "内部核对完成：当前库存 42", "internal peer lookup: res=%+v err=%v", res, err)
	tbFailIf(t, len(countAssistant("prism")) != 0, "expected 0 assistant messages for quiet peer lookup, got %+v", countAssistant("prism"))
	// Session title must be clean without [Message from bot:flint].
	sessRec, ok := h.store.Get("prism")
	tbFailIf(t, !ok || sessRec.Title != "帮我查下当前库存", "prism session title = %q, want clean text", sessRec.Title)
	mu.Lock()
	tbFailIf(t, len(seenPrompts) != 1 || !strings.Contains(seenPrompts[0], "[Cross-bot routing note:"), "expected routing note in prompt, got %q", seenPrompts[0])
	for _, want := range []string{"NEVER stop at saving a memory memo or verbally listing Waves", "`dependsOn`", "with real task IDs"} {
		tbFailIf(t, !strings.Contains(seenPrompts[0], want), "expected anti-drop guidance %q in cross-bot prompt, got %q", want, seenPrompts[0])
	}
	mu.Unlock()

	// 2. Default handoff where Prism explicitly calls send_message: user gets 1 visible assistant message, Flint gets peer ack.
	res2, err := h.MessageBot(ctx, "flint", "prism", "CALL_SEND_MSG 请找 Junrong 拍板定价", 0)
	tbFailIf(t, err != nil || res2.Text != "已转达 Junrong 等待拍板", "explicit send_message handoff: res=%+v err=%v", res2, err)
	asst := countAssistant("prism")
	tbFailIf(t, len(asst) != 1 || !strings.Contains(asst[0].Text, "定价方案"), "expected 1 user-visible assistant msg, got %+v", asst)

	// 3. Explicit notifyUser=true where Prism replies only in plain text: deterministic fallback publishes assistant message to user!
	res3, err := h.MessageBotWithOptions(ctx, "flint", "prism", "请提醒 Junrong 审批版本计划", 0, MessageBotOptions{NotifyUser: true})
	tbFailIf(t, err != nil, "notifyUser sync fallback: %v", err)
	tbFailIf(t, res3.Text != "内部核对完成：当前库存 42", "unexpected res3=%+v", res3)
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 2 || asst[1].Text != "内部核对完成：当前库存 42", "expected fallback assistant message for notifyUser=true, got %+v", asst)

	// 4. Explicit notifyUser=true where Prism calls send_message: no duplicate assistant message!
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "CALL_SEND_MSG 再次对齐", 0, MessageBotOptions{NotifyUser: true})
	tbFailIf(t, err != nil, "notifyUser with send_message: %v", err)
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 3, "expected exactly 1 new assistant msg (no duplicate fallback), got %d: %+v", len(asst), asst)

	// 5. Explicit notifyUser=true where Prism posts a card: no duplicate fallback assistant message!
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "CALL_SEND_CARD 发卡片确认", 0, MessageBotOptions{NotifyUser: true})
	tbFailIf(t, err != nil, "notifyUser with send_card: %v", err)
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 3, "expected 0 new assistant msgs when card was posted, got %d: %+v", len(asst), asst)
}

func TestCrossBotAsyncSendMessagePermissionAndNotifyUserFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu             sync.Mutex
		seenReplyToEnv []string
		seenSysPrompts []string
		h              *Hub
	)
	th := &taskTestHarness{
		kind: "asyncroutefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			mu.Lock()
			seenReplyToEnv = append(seenReplyToEnv, opts.ExtraEnv["PEBBLE_REPLY_TO_BOT_ID"]+"|"+opts.MCPEnv["PEBBLE_REPLY_TO_BOT_ID"])
			seenSysPrompts = append(seenSysPrompts, opts.SystemPromptAppend)
			mu.Unlock()
			switch {
			case strings.Contains(opts.Prompt, "NORMAL_WORKER_TRY_OUTBOUND"):
				if _, err := h.SendOutboundMessageForTask(opts.Bot.ID, taskID, "should fail", nil); err == nil {
					t.Errorf("normal sub-bot worker should NOT be allowed to call SendOutboundMessageForTask")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_w", Text: "worker done"}, nil
			case strings.Contains(opts.Prompt, "CROSS_BOT_SEND_MSG"):
				if _, err := h.SendOutboundMessageForTask(opts.Bot.ID, taskID, "Junrong，Flint 转来待拍板事项：是否开启灰度？", nil); err != nil {
					t.Errorf("cross-bot async worker should be allowed to call SendOutboundMessageForTask, got %v", err)
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_cb", Text: "已推送给 Junrong 等待拍板"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_cb", Text: "请 Junrong 拍板：灰度比例选 10% 还是 20%？"}, nil
			}
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
		}
	})

	countAssistant := func(botID string) []state.ChatMessage {
		msgs, err := h.Messages(botID, 100)
		tbMust(t, err)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "assistant" {
				out = append(out, m)
			}
		}
		return out
	}

	// 1. Ordinary worker sub-bot (ReplyToBotID == "") is STILL forbidden from calling SendOutboundMessageForTask.
	normalTask, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "prism", Prompt: "NORMAL_WORKER_TRY_OUTBOUND", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, normalTask.ID)))
	tbFailIf(t, len(countAssistant("prism")) != 0, "expected 0 assistant msgs from rejected normal worker")

	// 2. Async cross-bot handoff (notifyUser=false) where Prism's worker calls send_message -> reaches user chat, peer gets ack.
	cbSend, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "CROSS_BOT_SEND_MSG 找 Junrong 拍板灰度", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, cbSend.ID)))
	asst := countAssistant("prism")
	tbFailIf(t, len(asst) != 1 || !strings.Contains(asst[0].Text, "是否开启灰度"), "expected 1 user-visible assistant msg from cross-bot worker, got %+v", asst)
	mu.Lock()
	tbFailIf(t, seenReplyToEnv[1] != "flint|flint", "expected PEBBLE_REPLY_TO_BOT_ID=flint in ExtraEnv and MCPEnv, got %q", seenReplyToEnv[1])
	tbFailIf(t, !strings.Contains(seenSysPrompts[1], "# Pebble Cross-Bot Handoff Guide"), "expected Cross-Bot Handoff Guide in system prompt, got %q", seenSysPrompts[1])
	for _, want := range []string{
		"NEVER stop at writing a memory memo or verbally listing Waves",
		"default 1 normal feature/fix = 1 sub-task",
		"NEVER mechanically split one normal item by backend/Web/Apple/Android + batch merge",
		"consolidate >=3 parallel tasks into 1 Ripple board (`ripple_start`)",
		"`dependsOn`",
		"with real task IDs",
		"`task_spawn`",
	} {
		tbFailIf(t, !strings.Contains(seenSysPrompts[1], want), "expected anti-drop/min-granularity guidance %q in Cross-Bot Handoff Guide, got %q", want, seenSysPrompts[1])
	}
	mu.Unlock()

	userHandoffPrompt := buildCrossBotPrompt("flint", "Ship approved change", true)
	for _, want := range []string{
		"[User-facing handoff note:",
		"NEVER stop at saving a memory memo or verbally listing Waves",
		"default 1 normal feature/fix = 1 sub-task",
		"never split 1 normal item by backend/Web/Apple/Android + batch merge",
		"consolidate >=3 parallel tasks into 1 Ripple board (`ripple_start`)",
		"`dependsOn`",
		"with real task IDs",
	} {
		tbFailIf(t, !strings.Contains(userHandoffPrompt, want), "expected %q in user-facing cross-bot prompt, got %q", want, userHandoffPrompt)
	}

	// 3. Async cross-bot internal peer task (notifyUser=false, plain text only) -> zero user chat noise!
	cbQuiet, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "内部查一下配置", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, cbQuiet.ID)))
	tbFailIf(t, len(countAssistant("prism")) != 1, "expected no extra assistant msg for quiet async peer reply, got %+v", countAssistant("prism"))

	// 4. Async cross-bot handoff with notifyUser=true where worker replies only in plain text -> deterministic receipt to user chat!
	cbNotifyFallback, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "找 Junrong 拍板灰度比例", 0, MessageBotOptions{NotifyUser: true, ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbMust(t, err)
	tbFailIf(t, cbNotifyFallback.Delivery != state.TaskDeliveryReceipt, "expected Delivery=receipt when NotifyUser=true, got %q", cbNotifyFallback.Delivery)
	tbMust(t, tbDrop1(h.WaitTask(ctx, cbNotifyFallback.ID)))
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 2 || !strings.Contains(asst[1].Text, "灰度比例"), "expected fallback receipt in user chat for notifyUser=true async task, got %+v", asst)

	// 5. Async cross-bot handoff with notifyUser=true where worker ALREADY called send_message -> no duplicate receipt!
	cbNotifyNoDup, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "CROSS_BOT_SEND_MSG 再次确认灰度", 0, MessageBotOptions{NotifyUser: true, ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, cbNotifyNoDup.ID)))
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 3, "expected exactly 1 new assistant msg (duplicate receipt suppressed), got %d: %+v", len(asst), asst)
}
