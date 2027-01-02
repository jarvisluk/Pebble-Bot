package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type modelAwareRoutineHarness struct {
	kind         string
	mu           sync.Mutex
	models       []string
	modelsErr    error
	displayNames map[string]string
	turnFn       func(opts harness.RunOptions) (*harness.TurnResult, error)
	calls        []harness.RunOptions
}

func (m *modelAwareRoutineHarness) Kind() string  { return m.kind }
func (m *modelAwareRoutineHarness) Label() string { return m.kind }
func (m *modelAwareRoutineHarness) Close()        {}
func (m *modelAwareRoutineHarness) Models(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.modelsErr != nil {
		return nil, m.modelsErr
	}
	if m.models == nil {
		return nil, nil
	}
	return append([]string(nil), m.models...), nil
}
func (m *modelAwareRoutineHarness) ModelDisplayNames(context.Context) map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.displayNames) == 0 {
		return nil
	}
	out := make(map[string]string, len(m.displayNames))
	for k, v := range m.displayNames {
		out[k] = v
	}
	return out
}
func (m *modelAwareRoutineHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	m.mu.Lock()
	m.calls = append(m.calls, opts)
	fn := m.turnFn
	m.mu.Unlock()
	if fn != nil {
		return fn(opts)
	}
	return &harness.TurnResult{
		BotID:      opts.Bot.ID,
		SessionID:  "eph_" + m.kind,
		Model:      opts.Bot.Model,
		Text:       "ok:" + opts.Bot.Model,
		DurationMs: 10,
	}, nil
}
func (m *modelAwareRoutineHarness) callModels() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.calls))
	for i, c := range m.calls {
		out[i] = c.Bot.Model
	}
	return out
}
func (m *modelAwareRoutineHarness) resetCalls() {
	m.mu.Lock()
	m.calls = nil
	m.mu.Unlock()
}

func newModelFallbackTestEnv(t *testing.T, cfg *config.HubConfig, runners ...harness.Harness) (*hub.Hub, *state.Store, *Scheduler) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	for _, r := range runners {
		reg.Register(r)
	}
	cfg.ProjectRoot = tmp
	cfg.SharedDir = filepath.Join(tmp, "workspaces", "_shared")
	cfg.StateFile = filepath.Join(tmp, "sessions.json")
	for i := range cfg.Bots {
		if cfg.Bots[i].Workspace == "" {
			cfg.Bots[i].Workspace = filepath.Join(tmp, "workspaces", cfg.Bots[i].ID)
		}
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	s := New(h)
	return h, store, s
}

func TestRoutineModelFallbackNormalExecutionAndNoReplyPreserved(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: []string{"model-valid", "model-bot", "model-global"},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "quiet") {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "eph", Model: opts.Bot.Model, Text: "NO_REPLY"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "eph", Model: opts.Bot.Model, Text: "all systems healthy"}, nil
		},
	}
	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultModels: map[string]string{"rtmod": "model-global"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "model-bot",
			ModelInherited: false,
		}},
	}, rh)

	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "check-ok", Name: "Check OK", EveryMinutes: 15, Model: "model-valid", Prompt: "inspect", MainDelivery: config.RoutineDeliveryReceipt,
	})))
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "check-quiet", Name: "Check Quiet", EveryMinutes: 15, Model: "model-valid", Prompt: "quiet inspect", MainDelivery: config.RoutineDeliveryReceipt,
	})))

	runOK, err := s.RunNow(context.Background(), "ops", "check-ok")
	tbFailIf(t, err != nil || runOK == nil || runOK.Status != "ok", "expected ok run, got run=%+v err=%v", runOK, err)
	tbFailIf(t, runOK.Model != "model-valid" || runOK.Output != "all systems healthy", "normal run should not include fallback notice: %+v", runOK)

	runSilent, err := s.RunNow(context.Background(), "ops", "check-quiet")
	tbFailIf(t, err != nil || runSilent == nil || runSilent.Status != "silent", "expected silent run, got run=%+v err=%v", runSilent, err)
	tbFailIf(t, runSilent.Output != "", "normal NO_REPLY run must keep empty Output, got %q", runSilent.Output)

	msgs, _ := store.ListMessages("ops", 20)
	tbFailIf(t, len(msgs) != 1 || msgs[0].From != "routine:Check OK" || msgs[0].Text != "all systems healthy", "expected only 1 normal receipt and 0 messages for NO_REPLY, got %+v", msgs)
	tbFailIf(t, strings.Join(rh.callModels(), ",") != "model-valid,model-valid", "unexpected called models: %v", rh.callModels())
}

func TestRoutineModelFallbackPreflightToBotDefaultAndGlobalDefault(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: []string{"model-bot-live", "model-global-live"},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "eph",
				Model:      opts.Bot.Model,
				Text:       "nightly patrol completed with " + opts.Bot.Model,
				DurationMs: 15,
			}, nil
		},
	}
	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultModels: map[string]string{"rtmod": "model-global-live"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "model-bot-live",
			ModelInherited: false,
		}},
	}, rh)

	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "nightly", Name: "Nightly Patrol", EveryMinutes: 60, Model: "model-retired-v1", Prompt: "check backlog", MainDelivery: config.RoutineDeliveryReceipt,
	})))

	// 1. Preflight detects configured model-retired-v1 is unavailable -> skips straight to bot default model-bot-live.
	run1, err := s.RunNow(context.Background(), "ops", "nightly")
	tbFailIf(t, err != nil || run1 == nil || run1.Status != "ok", "expected fallback to bot default to succeed, got run=%+v err=%v", run1, err)
	tbFailIf(t, run1.Model != "model-bot-live", "expected fallback model-bot-live, got %q", run1.Model)
	tbFailIf(t, run1.Output != "nightly patrol completed with model-bot-live", "run.Output must remain clean without appended English fallback notice, got %q", run1.Output)
	tbFailIf(t, run1.ModelFallback == nil || run1.ModelFallback.FromModel != "model-retired-v1" || run1.ModelFallback.ToModel != "model-bot-live" || run1.ModelFallback.Tier != string(routineModelTierBotDefault),
		"expected structured ModelFallback metadata on run1, got %+v", run1.ModelFallback)
	tbFailIf(t, strings.Join(rh.callModels(), ",") != "model-bot-live", "preflight should avoid spawning unavailable model, got calls=%v", rh.callModels())

	// Persisted history & chat receipt carry structured ModelFallback while keeping Text/Output clean.
	storedRuns, _ := store.ListRoutineRuns("ops", "nightly", 5)
	tbFailIf(t, len(storedRuns) != 1 || storedRuns[0].Output != run1.Output || storedRuns[0].Model != "model-bot-live" || storedRuns[0].ModelFallback == nil || storedRuns[0].ModelFallback.FromModel != "model-retired-v1" || storedRuns[0].ModelFallback.ToModel != "model-bot-live", "unexpected stored run: %+v", storedRuns)
	msgs, _ := store.ListMessages("ops", 10)
	tbFailIf(t, len(msgs) != 1 || msgs[0].From != "routine:Nightly Patrol" || msgs[0].Text != "nightly patrol completed with model-bot-live" || strings.Contains(msgs[0].Text, "[Model fallback:") || msgs[0].ModelFallback == nil || msgs[0].ModelFallback.FromModel != "model-retired-v1" || msgs[0].ModelFallback.ToModel != "model-bot-live", "expected 1 clean receipt with structured ModelFallback, got %+v", msgs)

	// 2. Now retire bot default model-bot-live as well -> falls back to global default model-global-live.
	rh.mu.Lock()
	rh.models = []string{"model-global-live"}
	rh.calls = nil
	rh.mu.Unlock()

	run2, err := s.RunNow(context.Background(), "ops", "nightly")
	tbFailIf(t, err != nil || run2 == nil || run2.Status != "ok", "expected fallback to global default to succeed, got run=%+v err=%v", run2, err)
	tbFailIf(t, run2.Model != "model-global-live", "expected global default model-global-live, got %q", run2.Model)
	tbFailIf(t, run2.Output != "nightly patrol completed with model-global-live", "run2.Output must stay clean, got %q", run2.Output)
	tbFailIf(t, run2.ModelFallback == nil || run2.ModelFallback.FromModel != "model-retired-v1" || run2.ModelFallback.ToModel != "model-global-live" || run2.ModelFallback.Tier != string(routineModelTierGlobal),
		"expected global default structured ModelFallback on run2, got %+v", run2.ModelFallback)
	tbFailIf(t, strings.Join(rh.callModels(), ",") != "model-global-live", "preflight should skip both unavailable routine and bot models, got calls=%v", rh.callModels())
}

func TestRoutineModelFallbackRuntimeErrorChainBotThenGlobal(t *testing.T) {
	t.Parallel()
	// Models() returns nil (simulates harness without pre-populated catalog);
	// invalid models are rejected at runtime.
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: nil,
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Bot.Model {
			case "legacy-routine-model":
				return nil, errors.New("agy session/set_model error (-32602): Unknown model ID: legacy-routine-model")
			case "legacy-bot-model":
				return nil, errors.New(`{"type":"error","error":{"type":"not_found_error","message":"model: legacy-bot-model"}}`)
			case "global-healthy-model":
				return &harness.TurnResult{
					BotID:      opts.Bot.ID,
					SessionID:  "eph",
					Model:      opts.Bot.Model,
					Text:       "backlog synced",
					DurationMs: 20,
				}, nil
			default:
				return nil, fmt.Errorf("unexpected model %q", opts.Bot.Model)
			}
		},
	}
	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultModels: map[string]string{"rtmod": "global-healthy-model"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "legacy-bot-model",
			ModelInherited: false,
		}},
	}, rh)

	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "runtime-fb", Name: "Runtime Fallback", EveryMinutes: 30, Model: "legacy-routine-model", Prompt: "sync backlog", MainDelivery: config.RoutineDeliveryReceipt,
	})))

	run, err := s.RunNow(context.Background(), "ops", "runtime-fb")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "expected runtime fallback chain to succeed, got run=%+v err=%v", run, err)
	tbFailIf(t, run.Model != "global-healthy-model", "expected final model global-healthy-model, got %q", run.Model)
	tbFailIf(t, run.Output != "backlog synced", "run.Output must remain clean, got %q", run.Output)
	tbFailIf(t, run.ModelFallback == nil || run.ModelFallback.FromModel != "legacy-routine-model" || run.ModelFallback.ToModel != "global-healthy-model" || run.ModelFallback.Tier != string(routineModelTierGlobal),
		"unexpected run.ModelFallback: %+v", run.ModelFallback)
	tbFailIf(t, strings.Join(rh.callModels(), ",") != "legacy-routine-model,legacy-bot-model,global-healthy-model",
		"expected exact ordered chain routine -> bot -> global, got %v", rh.callModels())

	// Intermediate failed attempts must NOT post spurious error cards to chat.
	msgs, _ := store.ListMessages("ops", 20)
	tbFailIf(t, len(msgs) != 1 || msgs[0].Role != "assistant" || msgs[0].From != "routine:Runtime Fallback",
		"expected only 1 receipt message and 0 spurious error cards, got %+v", msgs)
}

func TestRoutineModelFallbackNoReplyRecordsHistoryAndSoftNotice(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: []string{"model-bot-live"},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "eph",
				Model:      opts.Bot.Model,
				Text:       "NO_REPLY",
				DurationMs: 12,
			}, nil
		},
	}
	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "model-bot-live",
			ModelInherited: false,
		}},
	}, rh)

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "quiet-watch", Name: "Quiet Watch", EveryMinutes: 30, Model: "model-retired", Prompt: "check status", MainDelivery: config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)
	t0 := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)

	// 1st scheduled run: NO_REPLY after fallback -> Status="silent", Output stays empty, structured ModelFallback recorded on run & 1 soft system notice in chat.
	run1, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0, "interval")
	tbFailIf(t, err != nil || run1 == nil || run1.Status != "silent", "expected silent run after fallback NO_REPLY, got run=%+v err=%v", run1, err)
	tbFailIf(t, run1.Output != "" || run1.ModelFallback == nil || run1.ModelFallback.FromModel != "model-retired" || run1.ModelFallback.ToModel != "model-bot-live",
		"expected clean Output and structured ModelFallback on silent run, got output=%q fb=%+v", run1.Output, run1.ModelFallback)

	msgs, _ := store.ListMessages("ops", 20)
	tbFailIf(t, len(msgs) != 1 || msgs[0].Role != "system" || msgs[0].From != "system" || strings.Contains(msgs[0].Text, "[Model fallback:") || msgs[0].ModelFallback == nil || msgs[0].ModelFallback.RoutineName != "Quiet Watch" || msgs[0].ModelFallback.FromModel != "model-retired" || msgs[0].ModelFallback.ToModel != "model-bot-live",
		"expected 1 structured system fallback notice in chat, got %+v", msgs)

	// 2nd consecutive scheduled run (next 30m slot) with identical fallback -> deduplicated in chat (still 1 chat message), still recorded in run history.
	run2, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(30*time.Minute), "interval")
	tbFailIf(t, err != nil || run2 == nil || run2.Status != "silent" || run2.ModelFallback == nil || run2.ModelFallback.ToModel != "model-bot-live",
		"expected 2nd run to record structured ModelFallback in history, got run=%+v err=%v", run2, err)
	msgs, _ = store.ListMessages("ops", 20)
	tbFailIf(t, len(msgs) != 1, "expected consecutive identical scheduled fallback notice to be deduplicated in chat, got %d: %+v", len(msgs), msgs)

	// delivery=none keeps chat untouched while still recording fallback metadata in routine_runs history.
	schedNone, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "quiet-none", Name: "Quiet None", EveryMinutes: 30, Model: "model-retired", Prompt: "check status", MainDelivery: config.RoutineDeliveryNone,
	})
	tbMust(t, err)
	runNone, err := s.executeWithSlotKind(context.Background(), "ops", schedNone, "schedule", "", t0, "interval")
	tbFailIf(t, err != nil || runNone == nil || runNone.Status != "silent" || runNone.Output != "" || runNone.ModelFallback == nil || runNone.ModelFallback.ToModel != "model-bot-live",
		"expected delivery=none run to record structured ModelFallback in history, got run=%+v err=%v", runNone, err)
	msgs, _ = store.ListMessages("ops", 20)
	tbFailIf(t, len(msgs) != 1, "delivery=none must not append chat notice, got %d: %+v", len(msgs), msgs)
}

func TestRoutineModelFallbackExhaustedAndFatalErrorTriggerImmediateAlert(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: nil,
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return nil, fmt.Errorf("The model `%s` does not exist or you do not have access to it", opts.Bot.Model)
		},
	}
	h, _, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultModels: map[string]string{"rtmod": "global-dead"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "bot-dead",
			ModelInherited: false,
		}},
	}, rh)

	// Subscribe to Hub events to verify routine_run error broadcast (which drives push alerts).
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Even when OnError=triage is configured, exhausted model failure must alert immediately (never swallowed by doomed triage).
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "all-dead", Name: "All Dead Patrol", EveryMinutes: 30, Model: "routine-dead", Prompt: "check", MainDelivery: config.RoutineDeliveryReceipt, OnError: config.RoutineOnErrorTriage,
	})
	tbMust(t, err)

	run, runErr := s.execute(context.Background(), "ops", sched, "schedule", "")
	tbFailIf(t, runErr == nil || run == nil || run.Status != "error", "expected error run when all models fail, got run=%+v err=%v", run, runErr)
	tbFailIf(t, strings.Join(rh.callModels(), ",") != "routine-dead,bot-dead,global-dead",
		"expected bounded single pass through routine -> bot -> global, got %v", rh.callModels())
	tbFailIf(t, !strings.Contains(run.Error, "routine-dead") || !strings.Contains(run.Error, "global-dead"),
		"expected clear fallback exhaustion error, got %q", run.Error)

	// Verify routine_run error event was broadcast for UI/history subscribers (no raw system error bar in chat).
	sawRoutineErrBroadcast := false
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "routine_run" && ev.BotID == "ops" {
				if rr, ok := ev.Payload.(state.RoutineRun); ok && rr.RoutineID == "all-dead" && rr.Status == "error" {
					sawRoutineErrBroadcast = true
				}
			}
		default:
			goto checkedBroadcast
		}
	}
checkedBroadcast:
	tbFailIf(t, !sawRoutineErrBroadcast, "expected routine_run error event broadcast for history/UI updates")

	// Verify main Bot was woken (non-ephemeral turn received background failure alert, no raw AppendRoutineError bar).
	waitForMainWake := func(routineTitle string) {
		t.Helper()
		waitForCondition(t, 10*time.Second, "main bot wake for "+routineTitle, func() bool {
			rh.mu.Lock()
			defer rh.mu.Unlock()
			for _, c := range rh.calls {
				if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: "+routineTitle+"]") {
					return true
				}
			}
			return false
		})
	}
	waitForMainWake("All Dead Patrol")

	// Also verify preflight exhaustion (all models absent from non-empty catalog) wakes main Bot with 0 routine LLM calls.
	rh.mu.Lock()
	rh.models = []string{"some-other-model"}
	rh.calls = nil
	rh.mu.Unlock()
	schedPreflight, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "preflight-dead", Name: "Preflight Dead", EveryMinutes: 30, Model: "routine-dead", Prompt: "check", MainDelivery: config.RoutineDeliveryReceipt, OnError: config.RoutineOnErrorTriage,
	})
	tbMust(t, err)
	pfRun, pfErr := s.execute(context.Background(), "ops", schedPreflight, "schedule", "")
	tbFailIf(t, pfErr == nil || pfRun == nil || pfRun.Status != "error", "expected preflight exhaustion error run, got run=%+v err=%v", pfRun, pfErr)
	ephemeralCalls := 0
	rh.mu.Lock()
	for _, c := range rh.calls {
		if c.Ephemeral {
			ephemeralCalls++
		}
	}
	rh.mu.Unlock()
	tbFailIf(t, ephemeralCalls != 0, "expected 0 routine LLM calls on preflight exhaustion, got %d", ephemeralCalls)
	waitForMainWake("Preflight Dead")
}

func TestRoutineModelFallbackDoesNotTriggerOnNonModelFatalErrors(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: nil,
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return nil, errors.New("HTTP 401 Unauthorized: API key expired")
		},
	}
	h, _, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultModels: map[string]string{"rtmod": "model-global"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "rtmod",
			Model:          "model-bot",
			ModelInherited: false,
		}},
	}, rh)

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "auth-fail", Name: "Auth Fail", EveryMinutes: 30, Model: "model-configured", Prompt: "check", MainDelivery: config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)

	run, runErr := s.execute(context.Background(), "ops", sched, "schedule", "")
	tbFailIf(t, runErr == nil || run == nil || run.Status != "error", "expected auth error run, got run=%+v err=%v", run, runErr)
	var ephModels []string
	rh.mu.Lock()
	for _, c := range rh.calls {
		if c.Ephemeral {
			ephModels = append(ephModels, c.Bot.Model)
		}
	}
	rh.mu.Unlock()
	tbFailIf(t, strings.Join(ephModels, ",") != "model-configured", "non-model auth error must not trigger model fallback chain, got %v", ephModels)

	waitForCondition(t, 10*time.Second, "immediate auth failure wake for main bot", func() bool {
		rh.mu.Lock()
		defer rh.mu.Unlock()
		for _, c := range rh.calls {
			if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: Auth Fail]") && strings.Contains(c.Prompt, "auth_required") {
				return true
			}
		}
		return false
	})
}

func TestRoutineModelFallbackCrossHarnessAndInheritedBotModel(t *testing.T) {
	t.Parallel()
	primary := &modelAwareRoutineHarness{
		kind:   "primary",
		models: []string{"primary-bot-live", "primary-global-live"},
	}
	alt := &modelAwareRoutineHarness{
		kind:   "alt",
		models: []string{"alt-live"},
	}
	h, _, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultHarness: "primary",
		DefaultModels:  map[string]string{"primary": "primary-global-live", "alt": "alt-live"},
		Bots: []config.BotConfig{{
			ID:             "ops",
			Name:           "Ops",
			Harness:        "primary",
			Model:          "primary-bot-live",
			ModelInherited: false,
		}},
	}, primary, alt)

	// Routine explicitly sets alt + retired model -> falls back to Bot default (primary/primary-bot-live).
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "cross-h", Name: "Cross Harness", EveryMinutes: 30, Harness: "alt", Model: "alt-retired", Prompt: "check",
	})))
	run, err := s.RunNow(context.Background(), "ops", "cross-h")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "expected cross-harness fallback to succeed, got run=%+v err=%v", run, err)
	tbFailIf(t, run.Harness != "primary" || run.Model != "primary-bot-live", "expected fallback to primary/primary-bot-live, got harness=%q model=%q", run.Harness, run.Model)
	tbFailIf(t, run.ModelFallback == nil || run.ModelFallback.FromHarness != "alt" || run.ModelFallback.FromModel != "alt-retired" || run.ModelFallback.ToHarness != "primary" || run.ModelFallback.ToModel != "primary-bot-live",
		"expected cross-harness metadata in ModelFallback, got %+v", run.ModelFallback)

	// Routine inherits Bot model (sched.Model=="") when Bot's own model becomes retired -> falls back to global default.
	primary.mu.Lock()
	primary.models = []string{"primary-global-live"}
	primary.calls = nil
	primary.mu.Unlock()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "inherit-bot", Name: "Inherit Bot", EveryMinutes: 30, Prompt: "check",
	})))
	run2, err := s.RunNow(context.Background(), "ops", "inherit-bot")
	tbFailIf(t, err != nil || run2 == nil || run2.Status != "ok", "expected inherited bot model fallback to global default, got run=%+v err=%v", run2, err)
	tbFailIf(t, run2.Model != "primary-global-live", "expected primary-global-live, got %q", run2.Model)
	tbFailIf(t, run2.ModelFallback == nil || run2.ModelFallback.FromModel != "primary-bot-live" || run2.ModelFallback.ToModel != "primary-global-live" || run2.ModelFallback.Tier != string(routineModelTierGlobal),
		"expected bot->global structured ModelFallback, got %+v", run2.ModelFallback)
}

func TestRoutineModelFallbackNoFallbackConfiguredFailsFastWithAlert(t *testing.T) {
	t.Parallel()
	rh := &modelAwareRoutineHarness{
		kind:   "rtmod",
		models: []string{"only-live-model"},
	}
	h, store, s := newModelFallbackTestEnv(t, &config.HubConfig{
		Bots: []config.BotConfig{{
			ID:      "ops",
			Name:    "Ops",
			Harness: "rtmod",
			Model:   "", // no bot default or global default configured
		}},
	}, rh)

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID: "no-fb", Name: "No Fallback", EveryMinutes: 30, Model: "retired-only", Prompt: "check", MainDelivery: config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)

	run, runErr := s.execute(context.Background(), "ops", sched, "schedule", "")
	tbFailIf(t, runErr == nil || run == nil || run.Status != "error", "expected error run when no fallback is configured, got run=%+v err=%v", run, runErr)
	tbFailIf(t, !strings.Contains(run.Error, "no fallback model configured"), "expected no fallback error detail, got %q", run.Error)
	ephemeralCalls := 0
	rh.mu.Lock()
	for _, c := range rh.calls {
		if c.Ephemeral {
			ephemeralCalls++
		}
	}
	rh.mu.Unlock()
	tbFailIf(t, ephemeralCalls != 0, "expected 0 routine LLM calls when preflight fails with no fallback, got %d", ephemeralCalls)

	waitForCondition(t, 10*time.Second, "main bot wake and assistant summary when no fallback is available", func() bool {
		msgs, _ := store.ListMessages("ops", 20)
		for _, m := range msgs {
			if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, `Routine "No Fallback" failed:`) {
				t.Fatalf("expected main bot summary instead of raw system error bar, got %+v", m)
			}
			if m.Role == "assistant" {
				return true
			}
		}
		return false
	})
}

func TestRoutineModelFallbackPiThinkingSuffixNoSpuriousFallback(t *testing.T) {
	t.Parallel()
	piRunner := &modelAwareRoutineHarness{
		kind: "pi",
		models: []string{
			"magpie/auto/deepseek-v4.1-flash:off",
			"magpie/auto/deepseek-v4.1-flash:minimal",
			"magpie/auto/deepseek-v4.1-flash:low",
			"magpie/auto/deepseek-v4.1-flash:medium",
			"magpie/auto/deepseek-v4.1-flash:high",
		},
		displayNames: map[string]string{
			"magpie/auto/deepseek-v4.1-flash:high": "DeepSeek V4.1 Flash",
		},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "eph_pi",
				Model:      opts.Bot.Model,
				Text:       "pi ran " + opts.Bot.Model,
				DurationMs: 12,
			}, nil
		},
	}
	agyRunner := &modelAwareRoutineHarness{
		kind:   "agy",
		models: []string{"gemini-4-neon-medium"},
		turnFn: func(opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "eph_agy",
				Model:      opts.Bot.Model,
				Text:       "agy fallback ran " + opts.Bot.Model,
				DurationMs: 12,
			}, nil
		},
	}
	h, _, s := newModelFallbackTestEnv(t, &config.HubConfig{
		DefaultHarness: "agy",
		DefaultModels:  map[string]string{"agy": "gemini-4-neon-medium"},
		Bots: []config.BotConfig{{
			ID:             "amber",
			Name:           "Amber",
			Harness:        "agy",
			Model:          "gemini-4-neon-medium",
			ModelInherited: true,
		}},
	}, piRunner, agyRunner)

	// 1. Valid :high pi reasoning model (exact reproduction of amber/dongbimao-kb-transcript-watch) must NOT trigger fallback.
	tbMust(t, tbDrop1(h.CreateRoutine("amber", config.ScheduleConfig{
		ID:           "kb-watch",
		Name:         "KB Watch",
		EveryMinutes: 15,
		Harness:      "pi",
		Model:        "magpie/auto/deepseek-v4.1-flash:high",
		Prompt:       "check transcript",
		MainDelivery: config.RoutineDeliveryReceipt,
	})))
	runOK, err := s.RunNow(context.Background(), "amber", "kb-watch")
	tbFailIf(t, err != nil || runOK == nil || runOK.Status != "ok", "expected ok run, got run=%+v err=%v", runOK, err)
	tbFailIf(t, runOK.Harness != "pi" || runOK.Model != "magpie/auto/deepseek-v4.1-flash:high", "expected pi/magpie/auto/deepseek-v4.1-flash:high without fallback, got %s/%s", runOK.Harness, runOK.Model)
	tbFailIf(t, runOK.ModelFallback != nil || strings.Contains(runOK.Output, "[Model fallback:"), "valid pi :high model must not emit fallback metadata or notice: mf=%+v output=%q", runOK.ModelFallback, runOK.Output)
	tbFailIf(t, strings.Join(piRunner.callModels(), ",") != "magpie/auto/deepseek-v4.1-flash:high", "unexpected pi calls: %v", piRunner.callModels())
	tbFailIf(t, len(agyRunner.callModels()) != 0, "agy fallback must not be called for valid pi :high model, got %v", agyRunner.callModels())

	// 2. Unsupported thinking level (:max not advertised for this pi model) must still be caught in preflight and fall back cleanly.
	piRunner.resetCalls()
	agyRunner.resetCalls()
	tbMust(t, tbDrop1(h.CreateRoutine("amber", config.ScheduleConfig{
		ID:           "kb-watch-bad-level",
		Name:         "KB Watch Bad Level",
		EveryMinutes: 15,
		Harness:      "pi",
		Model:        "magpie/auto/deepseek-v4.1-flash:max",
		Prompt:       "check transcript",
		MainDelivery: config.RoutineDeliveryReceipt,
	})))
	runBadLevel, err := s.RunNow(context.Background(), "amber", "kb-watch-bad-level")
	tbFailIf(t, err != nil || runBadLevel == nil || runBadLevel.Status != "ok", "expected fallback ok run, got run=%+v err=%v", runBadLevel, err)
	tbFailIf(t, runBadLevel.Harness != "agy" || runBadLevel.Model != "gemini-4-neon-medium", "expected fallback to agy/gemini-4-neon-medium, got %s/%s", runBadLevel.Harness, runBadLevel.Model)
	tbFailIf(t, runBadLevel.ModelFallback == nil || runBadLevel.ModelFallback.FromHarness != "pi" || runBadLevel.ModelFallback.FromModel != "magpie/auto/deepseek-v4.1-flash:max" || runBadLevel.ModelFallback.ToHarness != "agy" || runBadLevel.ModelFallback.ToModel != "gemini-4-neon-medium", "expected structured fallback metadata for unsupported :max level, got %+v", runBadLevel.ModelFallback)
	tbFailIf(t, strings.Contains(runBadLevel.Output, "[Model fallback:"), "unsupported :max level fallback must not inject legacy English bracket text into output, got %q", runBadLevel.Output)
	tbFailIf(t, len(piRunner.callModels()) != 0, "preflight should block unsupported :max level before spawning pi, got %v", piRunner.callModels())

	// 3. Truly unavailable pi model with valid :high suffix must still fall back cleanly.
	piRunner.resetCalls()
	agyRunner.resetCalls()
	tbMust(t, tbDrop1(h.CreateRoutine("amber", config.ScheduleConfig{
		ID:           "kb-watch-retired",
		Name:         "KB Watch Retired",
		EveryMinutes: 15,
		Harness:      "pi",
		Model:        "magpie/auto/retired-model:high",
		Prompt:       "check transcript",
		MainDelivery: config.RoutineDeliveryReceipt,
	})))
	runRetired, err := s.RunNow(context.Background(), "amber", "kb-watch-retired")
	tbFailIf(t, err != nil || runRetired == nil || runRetired.Status != "ok", "expected fallback ok run, got run=%+v err=%v", runRetired, err)
	tbFailIf(t, runRetired.Harness != "agy" || runRetired.Model != "gemini-4-neon-medium", "expected fallback to agy/gemini-4-neon-medium, got %s/%s", runRetired.Harness, runRetired.Model)
	tbFailIf(t, runRetired.ModelFallback == nil || runRetired.ModelFallback.FromHarness != "pi" || runRetired.ModelFallback.FromModel != "magpie/auto/retired-model:high" || runRetired.ModelFallback.ToHarness != "agy" || runRetired.ModelFallback.ToModel != "gemini-4-neon-medium", "expected structured fallback metadata for retired pi model, got %+v", runRetired.ModelFallback)
	tbFailIf(t, len(piRunner.callModels()) != 0, "preflight should block retired pi model before spawning pi, got %v", piRunner.callModels())
}
