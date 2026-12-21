package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"testing"
)

func TestSpawnTaskSubagentDefaultsAndDesktopIsolation(t *testing.T) {
	t.Parallel()
	type captured struct {
		harness string
		model   string
	}
	ch := make(chan captured, 8)
	makeFake := func(kind string) *taskTestHarness {
		return &taskTestHarness{
			kind: kind,
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				ch <- captured{harness: kind, model: opts.Bot.Model}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + kind, Text: "ok"}, nil
			},
		}
	}
	mainH := makeFake("mainh")
	subH := makeFake("subh")
	deskH := makeFake("deskh")

	h, _ := newTaskTestHub(t, mainH, func(cfg *config.HubConfig) {
		cfg.SubagentHarness = "subh"
		cfg.SubagentModel = "sub-debug-model"
		cfg.DesktopHarness = "deskh"
		cfg.DesktopModel = "desk-fast-model"
		cfg.Bots[0].Model = "main-fast-model"
	})
	h.registry.Register(subH)
	h.registry.Register(deskH)

	// 1. Worker task picks up global subagentHarness/subagentModel.
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Title:    "worker-global",
		Prompt:   "debug issue",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	got := <-ch
	tbGotEq(t, got.harness, "subh", "worker global harness mismatch: %q")
	tbGotEq(t, got.model, "sub-debug-model", "worker global model mismatch: %q")

	// 2. Desktop task must stay isolated from subagent defaults (uses bot main harness/model in SpawnTask, never subh/sub-debug-model).
	dk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindDesktop,
		Title:    "desktop-isolated",
		Prompt:   "click button",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = h.WaitTask(context.Background(), dk.ID)
	tbMust(t, err)
	got = <-ch
	tbGotEq(t, got.harness, "mainh", "desktop task harness should not use subagent default: %q")
	tbGotEq(t, got.model, "main-fast-model", "desktop task model should not use subagent default: %q")

	// 3. Per-bot override beats global default.
	subModel := "bot-override-model"
	subHarness := "mainh"
	_, err = h.UpdateBot("ops", BotUpdate{SubagentHarness: &subHarness, SubagentModel: &subModel})
	tbMust(t, err)
	tk2, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Title:    "worker-bot-override",
		Prompt:   "deep debug",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = h.WaitTask(context.Background(), tk2.ID)
	tbMust(t, err)
	got = <-ch
	tbGotEq(t, got.harness, "mainh", "worker bot override harness mismatch: %q")
	tbGotEq(t, got.model, "bot-override-model", "worker bot override model mismatch: %q")

	// 4. Explicit request harness/model beats per-bot override.
	tk3, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Title:    "worker-explicit",
		Prompt:   "quick check",
		Harness:  "subh",
		Model:    "explicit-model",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	_, err = h.WaitTask(context.Background(), tk3.ID)
	tbMust(t, err)
	got = <-ch
	tbGotEq(t, got.harness, "subh", "worker explicit harness mismatch: %q")
	tbGotEq(t, got.model, "explicit-model", "worker explicit model mismatch: %q")
}

func TestSubagentWorkerSnapshotAndValidation(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{
		kind: "taskfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	// SetSubagentWorker round-trip.
	tbMust(t, h.SetSubagentWorker("taskfake", "strong-model"))
	gotH, gotM := h.SubagentWorkerSnapshot()
	tbGotEq(t, gotH, "taskfake", "SubagentWorkerSnapshot harness mismatch: %q")
	tbGotEq(t, gotM, "strong-model", "SubagentWorkerSnapshot model mismatch: %q")

	// Invalid harness rejected.
	if err := h.SetSubagentWorker("unknown-harness", "strong-model"); err == nil {
		t.Fatalf("expected error for unknown harness in SetSubagentWorker")
	}

	// Invalid model ID rejected.
	if err := h.SetSubagentWorker("taskfake", "bad model with spaces!"); err == nil {
		t.Fatalf("expected error for invalid model ID in SetSubagentWorker")
	}

	// ValidateBotUpdate rejects invalid subagentHarness and subagentModel.
	badH := "unknown-harness"
	if _, err := h.ValidateBotUpdate(context.Background(), "ops", BotUpdate{SubagentHarness: &badH}, false); err == nil {
		t.Fatalf("expected ValidateBotUpdate error for invalid subagentHarness")
	}
	badM := "bad model!"
	if _, err := h.ValidateBotUpdate(context.Background(), "ops", BotUpdate{SubagentModel: &badM}, false); err == nil {
		t.Fatalf("expected ValidateBotUpdate error for invalid subagentModel")
	}

	// ValidateCreateBot rejects invalid subagentHarness and subagentModel.
	if err := h.ValidateCreateBot(context.Background(), CreateBotRequest{Name: "NewBot", Harness: "taskfake", SubagentHarness: "nonexistent"}, false); err == nil {
		t.Fatalf("expected ValidateCreateBot error for invalid subagentHarness")
	}
	if err := h.ValidateCreateBot(context.Background(), CreateBotRequest{Name: "NewBot", Harness: "taskfake", SubagentModel: "bad model!"}, false); err == nil {
		t.Fatalf("expected ValidateCreateBot error for invalid subagentModel")
	}
}
