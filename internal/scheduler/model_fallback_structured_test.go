package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRoutineModelFallbackStructuredMetadataAndFriendlyNames(t *testing.T) {
	t.Parallel()

	piH := &modelAwareRoutineHarness{
		kind:   "pi",
		models: []string{"magpie/auto/other-live"},
		displayNames: map[string]string{
			"magpie/auto/deepseek-v4.1-flash": "DeepSeek V4.1 Flash",
		},
	}
	claudeH := &modelAwareRoutineHarness{
		kind:   "claude",
		models: []string{"claude-sonnet-4-6"},
		displayNames: map[string]string{
			"claude-sonnet-4-6": "Claude Sonnet 4.6",
		},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "eph_claude",
				Model:      opts.Bot.Model,
				Text:       "巡检正常，无异常告警。",
				DurationMs: 25,
			}, nil
		},
	}

	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultHarness: "claude",
		DefaultModels:  map[string]string{"claude": "claude-sonnet-4-6"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "claude",
			Model:          "claude-sonnet-4-6",
			ModelInherited: true,
		}},
	}, piH, claudeH)

	// Routine configured with unavailable pi model with :high suffix -> falls back to global default claude-sonnet-4-6.
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "patrol-structured",
		Name:         "Daily Patrol",
		EveryMinutes: 60,
		Harness:      "pi",
		Model:        "magpie/auto/deepseek-v4.1-flash:high",
		Prompt:       "check health",
		MainDelivery: config.RoutineDeliveryReceipt,
	})))

	run, err := s.RunNow(context.Background(), "ops", "patrol-structured")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "expected fallback run to succeed, got run=%+v err=%v", run, err)

	// Body and run.Output must stay completely clean (no English "[Model fallback: ...]" appended).
	tbFailIf(t, run.Output != "巡检正常，无异常告警。", "expected clean run.Output, got %q", run.Output)
	tbFailIf(t, strings.Contains(run.Output, "Model fallback"), "run.Output must not contain raw English fallback text: %q", run.Output)
	tbFailIf(t, run.ModelFallback == nil, "expected run.ModelFallback to be populated")
	tbFailIf(t, run.ModelFallback.FromHarness != "pi" || run.ModelFallback.FromModel != "magpie/auto/deepseek-v4.1-flash:high" || run.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash",
		"unexpected From fields: %+v", run.ModelFallback)
	tbFailIf(t, run.ModelFallback.ToHarness != "claude" || run.ModelFallback.ToModel != "claude-sonnet-4-6" || run.ModelFallback.ToDisplayName != "Claude Sonnet 4.6",
		"unexpected To fields: %+v", run.ModelFallback)

	// Verify persisted ChatMessage and JSON wire serialization.
	msgs, err := store.ListMessages("ops", 10)
	tbMust(t, err)
	tbFailIf(t, len(msgs) != 1, "expected 1 receipt message, got %d", len(msgs))
	msg := msgs[0]
	tbFailIf(t, msg.Role != "assistant" || msg.From != "routine:Daily Patrol" || msg.Text != "巡检正常，无异常告警。",
		"expected clean assistant receipt text, got %+v", msg)
	tbFailIf(t, msg.ModelFallback == nil || msg.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash" || msg.ModelFallback.ToDisplayName != "Claude Sonnet 4.6",
		"expected structured ModelFallback on message, got %+v", msg.ModelFallback)

	wire, err := json.Marshal(msg)
	tbMust(t, err)
	var decoded state.ChatMessage
	tbMust(t, json.Unmarshal(wire, &decoded))
	tbFailIf(t, decoded.Text != "巡检正常，无异常告警。" || decoded.ModelFallback == nil || decoded.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash" || decoded.ModelFallback.ToDisplayName != "Claude Sonnet 4.6",
		"JSON roundtrip lost structured ModelFallback: %+v", decoded)

	// Verify delivery=notify propagates ModelFallback onto the main bot reply without polluting text.
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "patrol-notify",
		Name:         "Notify Patrol",
		EveryMinutes: 60,
		Harness:      "pi",
		Model:        "magpie/auto/deepseek-v4.1-flash:high",
		Prompt:       "check health",
		MainDelivery: config.RoutineDeliveryNotify,
	})))

	runNotify, err := s.RunNow(context.Background(), "ops", "patrol-notify")
	tbFailIf(t, err != nil || runNotify == nil || runNotify.Status != "ok", "expected notify fallback run to succeed, got run=%+v err=%v", runNotify, err)
	tbFailIf(t, runNotify.Output != "巡检正常，无异常告警。" || runNotify.ModelFallback == nil, "expected clean notify run output with metadata, got %+v", runNotify)

	msgsAfter, err := store.ListMessages("ops", 10)
	tbMust(t, err)
	tbFailIf(t, len(msgsAfter) != 2, "expected 2 messages after notify run, got %d: %+v", len(msgsAfter), msgsAfter)
	notifyReply := msgsAfter[1]
	tbFailIf(t, notifyReply.Role != "assistant" || strings.Contains(notifyReply.Text, "Model fallback") || notifyReply.ModelFallback == nil || notifyReply.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash" || notifyReply.ModelFallback.ToDisplayName != "Claude Sonnet 4.6",
		"expected clean notify reply with structured ModelFallback, got %+v", notifyReply)
}
