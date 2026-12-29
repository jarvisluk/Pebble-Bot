package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCrossBotCollabTitleAndRoutingGuardrails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu            sync.Mutex
		prismBehavior string
		hRef          *Hub
	)
	th := &taskTestHarness{
		kind: "xbotcollabfake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			behavior := prismBehavior
			hInst := hRef
			mu.Unlock()
			if opts.Bot.ID == "prism" && opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.HasPrefix(opts.Prompt, "[Task completed:") {
					return &harness.TurnResult{BotID: "prism", SessionID: "s_p", Text: "NO_REPLY"}, nil
				}
				switch behavior {
				case "user_forgot_send_message":
					return &harness.TurnResult{BotID: "prism", SessionID: "s_p", Text: "Junrong，请拍板：选方案 A 还是 B？"}, nil
				case "user_delegated_wake_task":
					if _, err := hInst.SpawnTask(runCtx, TaskSpawnRequest{
						BotID:    "prism",
						Title:    "整理方案对比",
						Prompt:   "Prepare A vs B summary for user",
						Delivery: state.TaskDeliveryWake,
					}); err != nil {
						return nil, err
					}
					return &harness.TurnResult{BotID: "prism", SessionID: "s_p", Text: "已派后台整理后推送给 Junrong"}, nil
				case "user_requested_secret":
					hInst.markBotCrossBotUserHandled("prism")
					return &harness.TurnResult{BotID: "prism", SessionID: "s_p", Text: "已发凭证卡片给 Junrong"}, nil
				case "user_send_message_then_no_reply":
					if _, err := hInst.SendOutboundMessage("prism", "User-visible update", nil); err != nil {
						return nil, err
					}
					return &harness.TurnResult{BotID: "prism", SessionID: "s_p", Text: "NO_REPLY"}, nil
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_w", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmp, "workspaces", "flint"), Harness: th.Kind()},
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
		}
	})
	mu.Lock()
	hRef = h
	mu.Unlock()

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

	// 1. SpawnTask strips sender-bot generic title ("Message from flint") and inline sender prefix ("Message from flint: ...").
	tk1, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: "prism", CallerBotID: "flint", Title: "Message from flint",
		Prompt:   "[Message from bot:flint]\nCheck TLS certificate expiry",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil || tk1.Title != "Check TLS certificate expiry", "SpawnTask sender generic title: tk=%+v err=%v", tk1, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk1.ID)))

	tk2, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: "prism", CallerBotID: "flint", Title: "Message from flint: Verify staging deploy",
		Prompt:   "Details",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil || tk2.Title != "Verify staging deploy", "SpawnTask sender inline prefix: tk=%+v err=%v", tk2, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk2.ID)))

	tk3, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: "prism", CallerBotID: "flint", Title: "Message from customer about billing",
		Prompt:   "Look up order #42",
		Delivery: state.TaskDeliverySilent,
	})
	tbFailIf(t, err != nil || tk3.Title != "Message from customer about billing", "SpawnTask customer title preserved: tk=%+v err=%v", tk3, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk3.ID)))

	// 2. audience=user alias triggers user-facing safety net when target bot returns plain text only.
	mu.Lock()
	prismBehavior = "user_forgot_send_message"
	mu.Unlock()
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "需要 Junrong 拍板", 0, MessageBotOptions{Audience: CrossBotAudienceUser})
	tbMust(t, err)
	asst := countAssistant("prism")
	tbFailIf(t, len(asst) != 1 || asst[0].Text != "Junrong，请拍板：选方案 A 还是 B？", "expected audience=user fallback assistant msg, got %+v", asst)

	// 3. Delegating via task_spawn(delivery=wake) suppresses false-positive fallback so peer ack is NOT leaked to user chat.
	mu.Lock()
	prismBehavior = "user_delegated_wake_task"
	mu.Unlock()
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "先整理再找 Junrong 拍板", 0, MessageBotOptions{Audience: CrossBotAudienceUser})
	tbMust(t, err)
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 1, "delegated wake task must not leak internal peer ack to user chat, got %+v", asst)

	// 4. Requesting secret/interactive handoff suppresses false-positive fallback.
	mu.Lock()
	prismBehavior = "user_requested_secret"
	mu.Unlock()
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "需要凭证登录", 0, MessageBotOptions{NotifyUser: true})
	tbMust(t, err)
	asst = countAssistant("prism")
	tbFailIf(t, len(asst) != 1, "secret handoff must not leak internal peer ack to user chat, got %+v", asst)

	// 5. NO_REPLY hygiene: send_message + NO_REPLY does not pollute bot_out or caller's bot_in with literal "NO_REPLY".
	mu.Lock()
	prismBehavior = "user_send_message_then_no_reply"
	mu.Unlock()
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "Notify user about outage", 0, MessageBotOptions{Audience: CrossBotAudienceUser})
	tbMust(t, err)
	prismCollab, err := h.CollabMessages("prism", "flint", 50)
	tbMust(t, err)
	for _, m := range prismCollab {
		tbFailIf(t, m.Role == "bot_out" && strings.TrimSpace(m.Text) == "NO_REPLY", "NO_REPLY leaked into prism bot_out: %+v", m)
	}
	flintCollab, err := h.CollabMessages("flint", "prism", 50)
	tbMust(t, err)
	for _, m := range flintCollab {
		tbFailIf(t, m.Role == "bot_in" && strings.TrimSpace(m.Text) == "NO_REPLY", "NO_REPLY leaked into flint bot_in: %+v", m)
	}

	// 6. Invalid audience rejected cleanly on sync, steer, and async paths.
	_, err = h.MessageBotWithOptions(ctx, "flint", "prism", "hi", 0, MessageBotOptions{Audience: "everyone"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid audience"), "expected invalid audience error on sync, got %v", err)
	_, err = h.MessageBotSteerWithOptions(ctx, "flint", "prism", "hi", 0, MessageBotOptions{Audience: "everyone"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid audience"), "expected invalid audience error on steer, got %v", err)
	_, err = h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "hi", 0, MessageBotOptions{Audience: "everyone"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid audience"), "expected invalid audience error on async, got %v", err)

	// 7. MessageBotAsyncWithOptions with Audience=user enables receipt fallback just like NotifyUser=true.
	asyncUserTask, err := h.MessageBotAsyncWithOptions(ctx, "flint", "prism", "找 Junrong 拍板发布时间", 0, MessageBotOptions{Audience: CrossBotAudienceUser})
	tbMust(t, err)
	tbFailIf(t, asyncUserTask.Delivery != state.TaskDeliveryReceipt, "expected Delivery=receipt for audience=user async handoff, got %q", asyncUserTask.Delivery)
	tbMust(t, tbDrop1(h.WaitTask(ctx, asyncUserTask.ID)))

	// 8. botInFlightMeta round-trips NotifyUser for recovery fidelity.
	rawMeta, err := json.Marshal(botInFlightMeta{NotifyUser: true})
	tbMust(t, err)
	var decodedMeta botInFlightMeta
	tbMust(t, json.Unmarshal(rawMeta, &decodedMeta))
	tbFailIf(t, !decodedMeta.NotifyUser, "expected NotifyUser preserved in botInFlightMeta")
}
