package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type isolatedTestHarness struct {
	mu          sync.Mutex
	mainStarted chan struct{}
	mainRelease chan struct{}
	calls       []harness.RunOptions
	failNext    atomic.Bool
}

func (i *isolatedTestHarness) Kind() string { return "isotest" }

func (i *isolatedTestHarness) Label() string { return "IsoTest" }

func (i *isolatedTestHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (i *isolatedTestHarness) Close() {}

func (i *isolatedTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	i.mu.Lock()
	i.calls = append(i.calls, opts)
	i.mu.Unlock()

	if !opts.Ephemeral && i.mainStarted != nil && i.mainRelease != nil {
		select {
		case <-i.mainStarted:
		default:
			close(i.mainStarted)
		}
		select {
		case <-i.mainRelease:
		case <-ctx.Done():
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_ses"}, ctx.Err()
		}
	}
	if i.failNext.Swap(false) {
		return nil, errors.New("transient failure")
	}
	sid := opts.SessionID
	if opts.Ephemeral {
		sid = "eph_1"
	} else if sid == "" {
		sid = "main_ses"
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: sid,
		Text:      "reply:" + opts.Prompt,
	}, nil
}

func TestRunIsolatedConcurrentAndReceiptInjection(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	ih := &isolatedTestHarness{
		mainStarted: make(chan struct{}),
		mainRelease: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(ih)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "isotest", Model: "main-model"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "main turn", SendOptions{})
		mainDone <- err
	}()
	<-ih.mainStarted

	isoRes, err := h.RunIsolated(context.Background(), "ops", "check disk", IsolatedOptions{
		Source: "schedule:disk",
		Model:  "cheap-model",
	})
	if err != nil {
		t.Fatalf("RunIsolated failed while main busy: %v", err)
	}
	if isoRes.SessionID != "eph_1" {
		t.Fatalf("unexpected ephemeral session ID: %q", isoRes.SessionID)
	}

	close(ih.mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main turn failed: %v", err)
	}
	ih.mainStarted = nil
	ih.mainRelease = nil

	rec, ok := store.Get("ops")
	if !ok || rec.RuntimeSessionID != "main_ses" || rec.TurnCount != 1 {
		t.Fatalf("main active session corrupted by RunIsolated: %+v ok=%v", rec, ok)
	}

	run1, err := h.RecordRoutineRun(state.RoutineRun{
		BotID: "ops", RoutineID: "disk", RoutineName: "磁盘巡检",
		Trigger: "schedule", Status: "ok", Delivery: "receipt",
		Output: "发现 /var 使用率 91%",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.AppendRoutineReceipt("ops", "磁盘巡检", run1.Output, 120, 0.001, 50, 20)

	ih.failNext.Store(true)
	if _, err := h.Send(context.Background(), "ops", "user ask 1", SendOptions{}); err == nil {
		t.Fatal("expected transient failure on turn")
	}
	pending, _ := store.ListPendingReceipts("ops", 5)
	if len(pending) != 1 || pending[0].ID != run1.ID {
		t.Fatalf("receipt should stay pending after failed turn, got %+v", pending)
	}

	if _, err := h.Send(context.Background(), "ops", "user ask 2", SendOptions{}); err != nil {
		t.Fatalf("second user turn failed: %v", err)
	}
	pending, _ = store.ListPendingReceipts("ops", 5)
	if len(pending) != 0 {
		t.Fatalf("receipt should be marked injected after succeeded turn, got %+v", pending)
	}

	ih.mu.Lock()
	var lastPrompt string
	var ephCall *harness.RunOptions
	for idx := range ih.calls {
		if ih.calls[idx].Ephemeral {
			c := ih.calls[idx]
			ephCall = &c
		} else {
			lastPrompt = ih.calls[idx].Prompt
		}
	}
	ih.mu.Unlock()
	if ephCall == nil || ephCall.Bot.Model != "cheap-model" || ephCall.SessionID != "" {
		t.Fatalf("unexpected ephemeral RunOptions: %+v", ephCall)
	}
	if !strings.Contains(lastPrompt, "[Background routine receipt") || !strings.Contains(lastPrompt, "发现 /var 使用率 91%") || !strings.Contains(lastPrompt, "user ask 2") {
		t.Fatalf("expected receipt injected into main prompt, got:\n%s", lastPrompt)
	}

	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID: "ops", RoutineID: "stale", RoutineName: "旧巡检",
		Trigger: "schedule", Status: "ok", Delivery: "receipt", Output: "旧警报",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.ResetSession("ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "ops", "fresh turn", SendOptions{}); err != nil {
		t.Fatal(err)
	}
	ih.mu.Lock()
	freshPrompt := ih.calls[len(ih.calls)-1].Prompt
	ih.mu.Unlock()
	if strings.Contains(freshPrompt, "旧警报") {
		t.Fatalf("dismissed receipt leaked into post-reset session:\n%s", freshPrompt)
	}
}

func TestRoutineCRUDPreservesEnvRefsOnDisk(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_R_MODEL", "openai/gpt-4o-mini")
	rawCfg := `{"bots":[{"id":"ops","name":"Ops","schedules":[{"id":"morning","name":"Morning","dailyAt":"09:00","prompt":"check","model":"${TEST_R_MODEL}"}]}]}`
	cfgPath := filepath.Join(cfgDir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(rawCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, loadedPath, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg.Bots[0].Harness = "fake"

	h := New(cfg, store, nil, reg)
	defer h.Close()

	var changes atomic.Int32
	h.SetOnSchedulesChanged(func() { changes.Add(1) })

	updated, err := h.UpdateRoutine("ops", "morning", RoutinePatch{
		Prompt: ptrString("updated check"),
		Model:  ptrString("openai/gpt-4o-mini"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Model != "openai/gpt-4o-mini" || updated.Prompt != "updated check" {
		t.Fatalf("unexpected updated routine: %+v", updated)
	}
	diskBytes, _ := os.ReadFile(loadedPath)
	diskStr := string(diskBytes)
	if !strings.Contains(diskStr, "${TEST_R_MODEL}") || strings.Contains(diskStr, "openai/gpt-4o-mini") {
		t.Fatalf("env refs were flattened on disk:\n%s", diskStr)
	}

	created, err := h.CreateRoutine("ops", config.ScheduleConfig{
		Name:         "Disk Watch",
		EveryMinutes: 15,
		Prompt:       "df -h",
	})
	if err != nil || created.ID != "disk-watch" {
		t.Fatalf("CreateRoutine failed: %+v err=%v", created, err)
	}
	if err := h.DeleteRoutine("ops", "disk-watch"); err != nil {
		t.Fatal(err)
	}
	list, _ := h.ListRoutines("ops")
	if len(list) != 1 || list[0].ID != "morning" {
		t.Fatalf("unexpected routine list after delete: %+v", list)
	}
	if changes.Load() != 3 {
		t.Fatalf("expected 3 schedule change notifications, got %d", changes.Load())
	}
}

func TestRoutineNewFieldsPatchAndWatchStateReset(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, loadedPath, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg.Bots[0].Harness = "fake"

	h := New(cfg, store, nil, reg)
	defer h.Close()

	created, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "disk-watch",
		Name:            "Disk Watch",
		EveryMinutes:    5,
		Timezone:        "Asia/Shanghai",
		WatchCommand:    "echo ok",
		WatchTimeoutSec: 25,
		Prompt:          "check disk",
	})
	if err != nil {
		t.Fatalf("CreateRoutine failed: %v", err)
	}
	if created.Timezone != "Asia/Shanghai" || created.WatchCommand != "echo ok" || created.WatchTimeoutSec != 25 {
		t.Fatalf("unexpected created routine: %+v", created)
	}

	if err := h.UpsertRoutineWatchState(state.RoutineWatchState{
		BotID:        "ops",
		RoutineID:    "disk-watch",
		LastHash:     "oldhash",
		LastExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	timeout45 := 45
	updated, err := h.UpdateRoutine("ops", "disk-watch", RoutinePatch{
		WatchCommand:    ptrString("echo changed"),
		WatchTimeoutSec: &timeout45,
		Timezone:        ptrString("UTC"),
	})
	if err != nil {
		t.Fatalf("UpdateRoutine failed: %v", err)
	}
	if updated.WatchCommand != "echo changed" || updated.WatchTimeoutSec != 45 || updated.Timezone != "UTC" {
		t.Fatalf("unexpected updated routine: %+v", updated)
	}
	if _, exists := h.GetRoutineWatchState("ops", "disk-watch"); exists {
		t.Fatal("expected watch state cleared when WatchCommand changed")
	}

	if _, err := h.UpdateRoutine("ops", "disk-watch", RoutinePatch{Timezone: ptrString("Invalid/Zone")}); err == nil {
		t.Fatal("expected invalid timezone patch to fail")
	}
	badTimeout := 301
	if _, err := h.UpdateRoutine("ops", "disk-watch", RoutinePatch{WatchTimeoutSec: &badTimeout}); err == nil {
		t.Fatal("expected watchTimeoutSec=301 to fail")
	}

	once, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:       "once-alert",
		Name:     "Once Alert",
		RunAt:    "2026-12-13 02:30",
		Timezone: "Asia/Shanghai",
		Prompt:   "remind me",
	})
	if err != nil {
		t.Fatalf("CreateRoutine runAt failed: %v", err)
	}
	if once.RunAt != "2026-12-13 02:30" || once.Timezone != "Asia/Shanghai" {
		t.Fatalf("unexpected once routine: %+v", once)
	}
	diskBytes, err := os.ReadFile(loadedPath)
	if err != nil {
		t.Fatal(err)
	}
	diskStr := string(diskBytes)
	if !strings.Contains(diskStr, `"watchCommand": "echo changed"`) || !strings.Contains(diskStr, `"runAt": "2026-12-13 02:30"`) {
		t.Fatalf("expected new routine fields persisted to bots.json:\n%s", diskStr)
	}

	if err := h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "disk-watch", LastHash: "h2"}); err != nil {
		t.Fatal(err)
	}
	if err := h.DeleteRoutine("ops", "disk-watch"); err != nil {
		t.Fatal(err)
	}
	if _, exists := h.GetRoutineWatchState("ops", "disk-watch"); exists {
		t.Fatal("expected watch state deleted with routine")
	}
}

func TestBotStatusRoutineErrorCountAndCacheInvalidation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "job-run",
		Name:         "Job Run",
		EveryMinutes: 10,
		Prompt:       "check",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "job-watch",
		Name:         "Job Watch",
		EveryMinutes: 5,
		WatchCommand: "echo ok",
		Prompt:       "inspect",
	}); err != nil {
		t.Fatal(err)
	}

	assertErrCount := func(want int, label string) {
		t.Helper()
		sts, err := h.Status("ops")
		if err != nil || len(sts) != 1 {
			t.Fatalf("%s: Status failed: %+v err=%v", label, sts, err)
		}
		if sts[0].RoutineErrorCount != want {
			t.Fatalf("%s: RoutineErrorCount = %d, want %d", label, sts[0].RoutineErrorCount, want)
		}
	}

	assertErrCount(0, "initial")

	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID: "ops", RoutineID: "job-run", RoutineName: "Job Run",
		Trigger: "schedule", Status: "error", Error: "timeout",
	}); err != nil {
		t.Fatal(err)
	}
	assertErrCount(1, "after run error")

	if err := h.UpsertRoutineWatchState(state.RoutineWatchState{
		BotID: "ops", RoutineID: "job-watch", LastExitCode: 2, LastHash: "errhash",
	}); err != nil {
		t.Fatal(err)
	}
	assertErrCount(2, "after watch non-zero exit")

	disabled := false
	if _, err := h.UpdateRoutine("ops", "job-run", RoutinePatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	assertErrCount(1, "after disabling job-run")

	if err := h.UpsertRoutineWatchState(state.RoutineWatchState{
		BotID: "ops", RoutineID: "job-watch", LastExitCode: 0, LastHash: "okhash",
	}); err != nil {
		t.Fatal(err)
	}
	assertErrCount(0, "after watch exit 0 recovery")

	msg := h.AppendRoutineError("ops", "Job Run", "context deadline exceeded")
	if msg.Role != "system" || msg.From != "error" || !strings.Contains(msg.Text, `Routine "Job Run" failed: context deadline exceeded`) {
		t.Fatalf("unexpected routine error chat message: %+v", msg)
	}
}

func ptrString(s string) *string { return &s }

type altRoutineHarness struct {
	kind  string
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (a *altRoutineHarness) Kind() string                             { return a.kind }
func (a *altRoutineHarness) Label() string                            { return a.kind }
func (a *altRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (a *altRoutineHarness) Close()                                   {}
func (a *altRoutineHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	a.mu.Lock()
	a.calls = append(a.calls, opts)
	a.mu.Unlock()
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "alt_ses",
		Text:      "ok:" + a.kind,
	}, nil
}

func TestRoutineHarnessOverrideAndExplicitModelIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	primary := &altRoutineHarness{kind: "primary"}
	secondary := &altRoutineHarness{kind: "secondary"}
	bare := &altRoutineHarness{kind: "bare"}
	reg := harness.NewRegistry()
	reg.Register(primary)
	reg.Register(secondary)
	reg.Register(bare)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		DefaultModels: map[string]string{
			"primary":   "primary-def",
			"secondary": "secondary-def",
		},
		Bots: []config.BotConfig{
			{
				ID:             "ops",
				Name:           "Ops",
				Workspace:      filepath.Join(tmp, "workspaces", "ops"),
				Harness:        "primary",
				Model:          "primary-explicit",
				ModelInherited: false,
			},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "bad-harness",
		Name:         "Bad Harness",
		EveryMinutes: 10,
		Harness:      "nonexistent",
		Prompt:       "ping",
	}); err == nil {
		t.Fatal("expected unknown routine harness to fail")
	}

	created, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "alt-job",
		Name:         "Alt Job",
		EveryMinutes: 10,
		Harness:      "  secondary  ",
		Prompt:       "ping",
	})
	if err != nil {
		t.Fatalf("CreateRoutine failed: %v", err)
	}
	if created.Harness != "secondary" {
		t.Fatalf("expected trimmed routine harness 'secondary', got %q", created.Harness)
	}

	if _, err := h.UpdateRoutine("ops", "alt-job", RoutinePatch{
		Harness: ptrString("nonexistent"),
	}); err == nil {
		t.Fatal("expected unknown routine harness patch to fail")
	}

	updated, err := h.UpdateRoutine("ops", "alt-job", RoutinePatch{
		Harness: ptrString("primary"),
		Model:   ptrString("primary-mini"),
	})
	if err != nil {
		t.Fatalf("UpdateRoutine failed: %v", err)
	}
	if updated.Harness != "primary" || updated.Model != "primary-mini" {
		t.Fatalf("unexpected updated routine: %+v", updated)
	}

	if _, err := h.RunIsolated(context.Background(), "ops", "check alt default", IsolatedOptions{
		Source:  "schedule:alt-default",
		Harness: "secondary",
	}); err != nil {
		t.Fatalf("RunIsolated secondary default failed: %v", err)
	}
	if _, err := h.RunIsolated(context.Background(), "ops", "check bare default", IsolatedOptions{
		Source:  "schedule:bare-default",
		Harness: "bare",
	}); err != nil {
		t.Fatalf("RunIsolated bare default failed: %v", err)
	}

	secondary.mu.Lock()
	secCalls := append([]harness.RunOptions(nil), secondary.calls...)
	secondary.mu.Unlock()
	if len(secCalls) != 1 || secCalls[0].Bot.Harness != "secondary" || secCalls[0].Bot.Model != "secondary-def" {
		t.Fatalf("expected secondary harness default model, got %+v", secCalls)
	}

	bare.mu.Lock()
	bareCalls := append([]harness.RunOptions(nil), bare.calls...)
	bare.mu.Unlock()
	if len(bareCalls) != 1 || bareCalls[0].Bot.Harness != "bare" || bareCalls[0].Bot.Model != "" {
		t.Fatalf("expected bare harness empty model without leaking primary-explicit, got %+v", bareCalls)
	}

	taskDefault, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:   "ops",
		Kind:    state.TaskKindRoutine,
		Title:   "Alt Default",
		Prompt:  "run task default",
		Harness: "secondary",
	})
	if err != nil {
		t.Fatalf("SpawnTask default failed: %v", err)
	}
	finishedDefault, err := h.WaitTask(context.Background(), taskDefault.ID)
	if err != nil {
		t.Fatalf("WaitTask default failed: %v", err)
	}
	if finishedDefault.Harness != "secondary" || finishedDefault.Model != "secondary-def" {
		t.Fatalf("expected task harness=secondary model=secondary-def, got harness=%q model=%q", finishedDefault.Harness, finishedDefault.Model)
	}

	taskBare, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:   "ops",
		Kind:    state.TaskKindRoutine,
		Title:   "Bare Default",
		Prompt:  "run task bare",
		Harness: "bare",
	})
	if err != nil {
		t.Fatalf("SpawnTask bare failed: %v", err)
	}
	finishedBare, err := h.WaitTask(context.Background(), taskBare.ID)
	if err != nil {
		t.Fatalf("WaitTask bare failed: %v", err)
	}
	if finishedBare.Harness != "bare" || finishedBare.Model != "" {
		t.Fatalf("expected task harness=bare empty model, got harness=%q model=%q", finishedBare.Harness, finishedBare.Model)
	}

	taskExplicit, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:   "ops",
		Kind:    state.TaskKindRoutine,
		Title:   "Alt Explicit",
		Prompt:  "run task explicit",
		Harness: "secondary",
		Model:   "secondary-custom",
	})
	if err != nil {
		t.Fatalf("SpawnTask explicit failed: %v", err)
	}
	finishedExplicit, err := h.WaitTask(context.Background(), taskExplicit.ID)
	if err != nil {
		t.Fatalf("WaitTask explicit failed: %v", err)
	}
	if finishedExplicit.Harness != "secondary" || finishedExplicit.Model != "secondary-custom" {
		t.Fatalf("expected task harness=secondary model=secondary-custom, got harness=%q model=%q", finishedExplicit.Harness, finishedExplicit.Model)
	}
}
