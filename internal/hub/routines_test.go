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
	"time"
)

type isolatedTestHarness struct {
	mu                       sync.Mutex
	mainStarted, mainRelease chan struct{}
	calls                    []harness.RunOptions
	failNext                 atomic.Bool
}

func (i *isolatedTestHarness) Kind() string                             { return "isotest" }
func (i *isolatedTestHarness) Label() string                            { return "IsoTest" }
func (i *isolatedTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (i *isolatedTestHarness) Close()                                   {}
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
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "reply:" + opts.Prompt}, nil
}
func TestRunIsolatedConcurrentAndReceiptInjection(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	ih, reg := &isolatedTestHarness{mainStarted: make(chan struct{}), mainRelease: make(chan struct{})}, harness.NewRegistry()
	reg.Register(ih)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "isotest", Model: "main-model"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "main turn", SendOptions{})
		mainDone <- err
	}()
	<-ih.mainStarted
	isoRes := tbVal(h.RunIsolated(context.Background(), "ops", "check disk", IsolatedOptions{Source: "schedule:disk", Model: "cheap-model"}))(t, "RunIsolated failed while main busy: %v")
	tbFailIf(t, isoRes.SessionID != "eph_1", "unexpected ephemeral session ID: %q", isoRes.SessionID)
	close(ih.mainRelease)
	tbMustf(t, <-mainDone, "main turn failed: %v")
	ih.mainStarted, ih.mainRelease = nil, nil
	rec, ok := store.Get("ops")
	tbFailIf(t, !ok || rec.RuntimeSessionID != "main_ses" || rec.TurnCount != 1, "main active session corrupted by RunIsolated: %+v ok=%v", rec, ok)
	run1 := tbVal(h.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "disk", RoutineName: "磁盘巡检", Trigger: "schedule", Status: "ok", Delivery: "receipt", Output: "发现 /var 使用率 91%"}))(t)
	h.AppendRoutineReceipt("ops", "磁盘巡检", run1.Output, 120, 0.001, 50, 20)
	ih.failNext.Store(true)
	tbFailNowIf(t, tbDrop1(h.Send(context.Background(), "ops", "user ask 1", SendOptions{})) == nil, "expected transient failure on turn")
	pending, _ := store.ListPendingReceipts("ops", 5)
	tbFailIf(t, len(pending) != 1 || pending[0].ID != run1.ID, "receipt should stay pending after failed turn, got %+v", pending)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "user ask 2", SendOptions{})), "second user turn failed: %v")
	pending, _ = store.ListPendingReceipts("ops", 5)
	tbFailIf(t, len(pending) != 0, "receipt should be marked injected after succeeded turn, got %+v", pending)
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
	tbFailIf(t, ephCall == nil || ephCall.Bot.Model != "cheap-model" || ephCall.SessionID != "", "unexpected ephemeral RunOptions: %+v", ephCall)
	tbFailIf(t, !strings.Contains(lastPrompt, "[Background routine receipt") || !strings.Contains(lastPrompt, "发现 /var 使用率 91%") || !strings.Contains(lastPrompt, "user ask 2"), "expected receipt injected into main prompt, got:\n%s", lastPrompt)
	tbMust(t, tbDrop1(h.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "stale", RoutineName: "旧巡检", Trigger: "schedule", Status: "ok", Delivery: "receipt", Output: "旧警报"})))
	tbMust(t, tbDrop2(h.ResetSession("ops")))
	tbMust(t, tbDrop1(h.Send(context.Background(), "ops", "fresh turn", SendOptions{})))
	ih.mu.Lock()
	freshPrompt := ih.calls[len(ih.calls)-1].Prompt
	ih.mu.Unlock()
	tbFailIf(t, strings.Contains(freshPrompt, "旧警报"), "dismissed receipt leaked into post-reset session:\n%s", freshPrompt)
}
func TestRoutineCRUDPreservesEnvRefsOnDisk(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	t.Setenv("TEST_R_MODEL", "openai/gpt-4o-mini")
	rawCfg, cfgPath := `{"bots":[{"id":"ops","name":"Ops","schedules":[{"id":"morning","name":"Morning","dailyAt":"09:00","prompt":"check","model":"${TEST_R_MODEL}"}]}]}`, filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg, loadedPath, err := config.Load(tmp, cfgPath)
	tbMust(t, err)
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg.Bots[0].Harness = "fake"
	h := New(cfg, store, nil, reg)
	defer h.Close()
	var changes atomic.Int32
	h.SetOnSchedulesChanged(func() { changes.Add(1) })
	updated, err := h.UpdateRoutine("ops", "morning", RoutinePatch{Prompt: ptrString("updated check"), Model: ptrString("openai/gpt-4o-mini")})
	tbMust(t, err)
	tbFailIf(t, updated.Model != "openai/gpt-4o-mini" || updated.Prompt != "updated check", "unexpected updated routine: %+v", updated)
	diskBytes, _ := os.ReadFile(loadedPath)
	diskStr := string(diskBytes)
	tbFailIf(t, !strings.Contains(diskStr, "${TEST_R_MODEL}") || strings.Contains(diskStr, "openai/gpt-4o-mini"), "env refs were flattened on disk:\n%s", diskStr)
	created, err := h.CreateRoutine("ops", config.ScheduleConfig{Name: "Disk Watch", EveryMinutes: 15, Prompt: "df -h"})
	tbFailIf(t, err != nil || created.ID != "disk-watch", "CreateRoutine failed: %+v err=%v", created, err)
	tbMust(t, h.DeleteRoutine("ops", "disk-watch"))
	list, _ := h.ListRoutines("ops")
	tbFailIf(t, len(list) != 1 || list[0].ID != "morning", "unexpected routine list after delete: %+v", list)
	if changes.Load() != 3 {
		t.Fatalf("expected 3 schedule change notifications, got %d", changes.Load())
	}
}
func TestRoutineNewFieldsPatchAndWatchStateReset(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops"}]}`), 0o600))
	cfg, loadedPath := tbVal2(config.Load(tmp, cfgPath))(t)
	store, reg := tbVal(state.NewStore(cfg.StateFile))(t), harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg.Bots[0].Harness = "fake"
	h := New(cfg, store, nil, reg)
	defer h.Close()
	created := tbVal(h.CreateRoutine("ops", config.ScheduleConfig{ID: "disk-watch", Name: "Disk Watch", EveryMinutes: 5, Timezone: "Asia/Shanghai", WatchCommand: "echo ok", WatchTimeoutSec: 25, Prompt: "check disk"}))(t, "CreateRoutine failed: %v")
	tbFailIf(t, created.Timezone != "Asia/Shanghai" || created.WatchCommand != "echo ok" || created.WatchTimeoutSec != 25, "unexpected created routine: %+v", created)
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "disk-watch", LastHash: "oldhash", LastExitCode: 0}))
	timeout45 := 45
	updated := tbVal(h.UpdateRoutine("ops", "disk-watch", RoutinePatch{WatchCommand: ptrString("echo changed"), WatchTimeoutSec: &timeout45, Timezone: ptrString("UTC")}))(t, "UpdateRoutine failed: %v")
	tbFailIf(t, updated.WatchCommand != "echo changed" || updated.WatchTimeoutSec != 45 || updated.Timezone != "UTC", "unexpected updated routine: %+v", updated)
	if _, exists := h.GetRoutineWatchState("ops", "disk-watch"); exists {
		t.Fatal("expected watch state cleared when WatchCommand changed")
	}
	tbFailNowIf(t, tbDrop1(h.UpdateRoutine("ops", "disk-watch", RoutinePatch{Timezone: ptrString("Invalid/Zone")})) == nil, "expected invalid timezone patch to fail")
	badTimeout := 301
	tbFailNowIf(t, tbDrop1(h.UpdateRoutine("ops", "disk-watch", RoutinePatch{WatchTimeoutSec: &badTimeout})) == nil, "expected watchTimeoutSec=301 to fail")
	once := tbVal(h.CreateRoutine("ops", config.ScheduleConfig{ID: "once-alert", Name: "Once Alert", RunAt: "2026-12-13 02:30", Timezone: "Asia/Shanghai", Prompt: "remind me"}))(t, "CreateRoutine runAt failed: %v")
	tbFailIf(t, once.RunAt != "2026-12-13 02:30" || once.Timezone != "Asia/Shanghai", "unexpected once routine: %+v", once)
	diskBytes := tbVal(os.ReadFile(loadedPath))(t)
	if diskStr := string(diskBytes); !strings.Contains(diskStr, `"watchCommand": "echo changed"`) || !strings.Contains(diskStr, `"runAt": "2026-12-13 02:30"`) {
		t.Fatalf("expected new routine fields persisted to bots.json:\n%s", diskStr)
	}
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "disk-watch", LastHash: "h2"}))
	tbMust(t, h.DeleteRoutine("ops", "disk-watch"))
	if _, exists := h.GetRoutineWatchState("ops", "disk-watch"); exists {
		t.Fatal("expected watch state deleted with routine")
	}
}
func TestBotStatusRoutineErrorCountAndCacheInvalidation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "job-run", Name: "Job Run", EveryMinutes: 10, Prompt: "check"})))
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "job-watch", Name: "Job Watch", EveryMinutes: 5, WatchCommand: "echo ok", Prompt: "inspect"})))
	assertErrCount := func(want int, label string) {
		t.Helper()
		sts, err := h.Status("ops")
		tbFailIf(t, err != nil || len(sts) != 1, "%s: Status failed: %+v err=%v", label, sts, err)
		tbFailIf(t, sts[0].RoutineErrorCount != want, "%s: RoutineErrorCount = %d, want %d", label, sts[0].RoutineErrorCount, want)
	}
	assertErrCount(0, "initial")
	tbMust(t, tbDrop1(h.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "job-run", RoutineName: "Job Run", Trigger: "schedule", Status: "error", Error: "timeout"})))
	assertErrCount(1, "after run error")
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "job-watch", LastExitCode: 2, LastHash: "errhash"}))
	assertErrCount(2, "after watch non-zero exit")
	disabled := false
	tbMust(t, tbDrop1(h.UpdateRoutine("ops", "job-run", RoutinePatch{Enabled: &disabled})))
	assertErrCount(1, "after disabling job-run")
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "job-watch", LastExitCode: 0, LastHash: "okhash"}))
	assertErrCount(0, "after watch exit 0 recovery")
	msg := h.AppendRoutineError("ops", "Job Run", "context deadline exceeded")
	tbFailIf(t, msg.Role != "system" || msg.From != "error" || msg.Text != `Routine "Job Run" failed: context deadline exceeded`, "unexpected routine error chat message: %+v", msg)
	msgTask := h.AppendRoutineErrorWithTask("ops", `Disk "Root" Check`, "  ", "tsk_rt_1")
	tbFailIf(t, msgTask.Text != `Routine "Disk \"Root\" Check" failed: execution failed` || msgTask.Stage == nil || msgTask.Stage.TaskID != "tsk_rt_1", "unexpected routine error task message: %+v", msgTask)
	msgUnnamed := h.AppendRoutineError("ops", "  ", "permission denied")
	tbFailIf(t, msgUnnamed.Text != "permission denied", "unexpected unnamed routine error: %+v", msgUnnamed)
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
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "alt_ses", Text: "ok:" + a.kind}, nil
}
func TestRoutineHarnessOverrideAndExplicitModelIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, primary, secondary, bare, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &altRoutineHarness{kind: "primary"}, &altRoutineHarness{kind: "secondary"}, &altRoutineHarness{kind: "bare"}, harness.NewRegistry()
	reg.Register(primary)
	reg.Register(secondary)
	reg.Register(bare)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DefaultModels: map[string]string{"primary": "primary-def", "secondary": "secondary-def"}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "primary", Model: "primary-explicit", ModelInherited: false}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbFailNowIf(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "bad-harness", Name: "Bad Harness", EveryMinutes: 10, Harness: "nonexistent", Prompt: "ping"})) == nil, "expected unknown routine harness to fail")
	created := tbVal(h.CreateRoutine("ops", config.ScheduleConfig{ID: "alt-job", Name: "Alt Job", EveryMinutes: 10, Harness: "  secondary  ", Prompt: "ping"}))(t, "CreateRoutine failed: %v")
	tbFailIf(t, created.Harness != "secondary", "expected trimmed routine harness 'secondary', got %q", created.Harness)
	tbFailNowIf(t, tbDrop1(h.UpdateRoutine("ops", "alt-job", RoutinePatch{Harness: ptrString("nonexistent")})) == nil, "expected unknown routine harness patch to fail")
	updated := tbVal(h.UpdateRoutine("ops", "alt-job", RoutinePatch{Harness: ptrString("primary"), Model: ptrString("primary-mini")}))(t, "UpdateRoutine failed: %v")
	tbFailIf(t, updated.Harness != "primary" || updated.Model != "primary-mini", "unexpected updated routine: %+v", updated)
	tbMustf(t, tbDrop1(h.RunIsolated(context.Background(), "ops", "check alt default", IsolatedOptions{Source: "schedule:alt-default", Harness: "secondary"})), "RunIsolated secondary default failed: %v")
	tbMustf(t, tbDrop1(h.RunIsolated(context.Background(), "ops", "check bare default", IsolatedOptions{Source: "schedule:bare-default", Harness: "bare"})), "RunIsolated bare default failed: %v")
	secondary.mu.Lock()
	secCalls := append([]harness.RunOptions(nil), secondary.calls...)
	secondary.mu.Unlock()
	tbFailIf(t, len(secCalls) != 1 || secCalls[0].Bot.Harness != "secondary" || secCalls[0].Bot.Model != "secondary-def", "expected secondary harness default model, got %+v", secCalls)
	bare.mu.Lock()
	bareCalls := append([]harness.RunOptions(nil), bare.calls...)
	bare.mu.Unlock()
	tbFailIf(t, len(bareCalls) != 1 || bareCalls[0].Bot.Harness != "bare" || bareCalls[0].Bot.Model != "", "expected bare harness empty model without leaking primary-explicit, got %+v", bareCalls)
	taskDefault := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Alt Default", Prompt: "run task default", Harness: "secondary"}))(t, "SpawnTask default failed: %v")
	finishedDefault := tbVal(h.WaitTask(context.Background(), taskDefault.ID))(t, "WaitTask default failed: %v")
	tbFailIf(t, finishedDefault.Harness != "secondary" || finishedDefault.Model != "secondary-def", "expected task harness=secondary model=secondary-def, got harness=%q model=%q", finishedDefault.Harness, finishedDefault.Model)
	taskBare := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Bare Default", Prompt: "run task bare", Harness: "bare"}))(t, "SpawnTask bare failed: %v")
	finishedBare := tbVal(h.WaitTask(context.Background(), taskBare.ID))(t, "WaitTask bare failed: %v")
	tbFailIf(t, finishedBare.Harness != "bare" || finishedBare.Model != "", "expected task harness=bare empty model, got harness=%q model=%q", finishedBare.Harness, finishedBare.Model)
	taskExplicit := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Alt Explicit", Prompt: "run task explicit", Harness: "secondary", Model: "secondary-custom"}))(t, "SpawnTask explicit failed: %v")
	finishedExplicit := tbVal(h.WaitTask(context.Background(), taskExplicit.ID))(t, "WaitTask explicit failed: %v")
	tbFailIf(t, finishedExplicit.Harness != "secondary" || finishedExplicit.Model != "secondary-custom", "expected task harness=secondary model=secondary-custom, got harness=%q model=%q", finishedExplicit.Harness, finishedExplicit.Model)
}

type flakyIsolatedHarness struct {
	mu       sync.Mutex
	attempts int
}

func (f *flakyIsolatedHarness) Kind() string                             { return "flaky-iso" }
func (f *flakyIsolatedHarness) Label() string                            { return "Flaky Iso" }
func (f *flakyIsolatedHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *flakyIsolatedHarness) Close()                                   {}
func (f *flakyIsolatedHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.attempts++
	n := f.attempts
	f.mu.Unlock()
	if n == 1 {
		return nil, errors.New("HTTP 503 Service Unavailable")
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "iso_ok", Text: "recovered-isolated"}, nil
}

func TestRunIsolatedRetriesTransientError(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	flaky := &flakyIsolatedHarness{}
	reg := harness.NewRegistry()
	reg.Register(flaky)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "flaky-iso"}},
	}
	h := New(cfg, store, nil, reg)
	h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })
	defer h.Close()

	res, err := h.RunIsolated(context.Background(), "ops", "dream check", IsolatedOptions{Source: "memory_dream", TextOnly: true})
	tbFailIf(t, err != nil, "expected RunIsolated to retry and succeed, got %v", err)
	tbFailIf(t, res == nil || res.Text != "recovered-isolated", "unexpected result: %+v", res)
	flaky.mu.Lock()
	gotAttempts := flaky.attempts
	flaky.mu.Unlock()
	tbFailIf(t, gotAttempts != 2, "expected 2 attempts, got %d", gotAttempts)
}

type catalogRoutineTestHarness struct {
	kind      string
	models    []string
	modelsErr error
}

func (c *catalogRoutineTestHarness) Kind() string  { return c.kind }
func (c *catalogRoutineTestHarness) Label() string { return c.kind }
func (c *catalogRoutineTestHarness) Close()        {}
func (c *catalogRoutineTestHarness) Models(context.Context) ([]string, error) {
	if c.modelsErr != nil {
		return nil, c.modelsErr
	}
	return append([]string(nil), c.models...), nil
}
func (c *catalogRoutineTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "cat_ses", Text: "ok"}, nil
}

func TestCheckRoutineModelAvailableAndAppendRoutineNotice(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	catH := &catalogRoutineTestHarness{kind: "cat", models: []string{"m-live-1", "m-live-2"}}
	emptyH := &catalogRoutineTestHarness{kind: "empty"}
	errH := &catalogRoutineTestHarness{kind: "errh", modelsErr: errors.New("temporary catalog error")}
	reg.Register(catH)
	reg.Register(emptyH)
	reg.Register(errH)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "cat"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "cat", ""); !ok || reason != "" {
		t.Fatalf("empty model should be available, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "cat", "m-live-1"); !ok || reason != "" {
		t.Fatalf("advertised model should be available, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "cat", "m-retired"); ok || !strings.Contains(reason, "not in cat's available model list") {
		t.Fatalf("retired model should be unavailable, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "cat", "bad model"); ok || !strings.Contains(reason, "invalid model ID") {
		t.Fatalf("invalid model ID should be unavailable, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "empty", "any-model"); !ok || reason != "" {
		t.Fatalf("empty catalog should pass preflight to runtime check, got ok=%v reason=%q", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(context.Background(), "errh", "any-model"); !ok || reason != "" {
		t.Fatalf("transient Models() error should pass preflight to runtime check, got ok=%v reason=%q", ok, reason)
	}

	notice := h.AppendRoutineNoticeWithTask("ops", "Nightly Check", "[Model fallback: switched]", "tsk_fb_1")
	tbFailIf(t, notice.Role != "system" || notice.From != "system" || notice.Text != `Routine "Nightly Check": [Model fallback: switched]` || notice.Stage == nil || notice.Stage.TaskID != "tsk_fb_1",
		"unexpected routine notice message: %+v", notice)
}

type optionAwareCatalogHarness struct {
	catalogRoutineTestHarness
	descs []harness.ModelOptionDescriptor
}

func (o *optionAwareCatalogHarness) ModelOptionDescriptors() []harness.ModelOptionDescriptor {
	return append([]harness.ModelOptionDescriptor(nil), o.descs...)
}

func TestCheckRoutineModelAvailablePiThinkingAndStaticCatalogHarnesses(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()

	reg := harness.NewRegistry()
	piH := &catalogRoutineTestHarness{
		kind: "pi",
		models: []string{
			"magpie/auto/deepseek-v4.1-flash:off",
			"magpie/auto/deepseek-v4.1-flash:minimal",
			"magpie/auto/deepseek-v4.1-flash:low",
			"magpie/auto/deepseek-v4.1-flash:medium",
			"magpie/auto/deepseek-v4.1-flash:high",
			"magpie/acer/auto/hy4free",
		},
	}
	agySplitH := &optionAwareCatalogHarness{
		catalogRoutineTestHarness: catalogRoutineTestHarness{
			kind:   "agy",
			models: []string{"gemini-4-hydrogen", "gemini-4-neon"},
		},
		descs: []harness.ModelOptionDescriptor{{
			ID:      "thought_level",
			Kind:    harness.ModelOptionKindSelect,
			Options: []harness.OptionChoice{{Value: "low"}, {Value: "medium"}, {Value: "high"}},
		}},
	}
	reg.Register(piH)
	reg.Register(agySplitH)
	reg.Register(harness.NewClaudeHarness())
	reg.Register(harness.NewTraeHarness())
	reg.Register(harness.NewDshHarness())
	reg.Register(harness.NewCustomACPHarness(config.CustomHarnessConfig{
		ID:            "custom-acp",
		Label:         "Custom ACP",
		Command:       "custom-acp",
		DefaultModels: []string{"static-default-only"},
	}, ""))

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "pi"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	ctx := context.Background()
	// Pi RPC catalog with :level suffixes: valid levels, federated prefix, and bare ID must pass both preflight and ValidateModelForHarness.
	for _, valid := range []string{
		"magpie/auto/deepseek-v4.1-flash:high",
		"magpie/auto/deepseek-v4.1-flash:HIGH",
		"magpie/acer/auto/deepseek-v4.1-flash:high",
		"magpie/auto/deepseek-v4.1-flash",
		"magpie/acer/auto/hy4free",
	} {
		if ok, reason := h.CheckRoutineModelAvailable(ctx, "pi", valid); !ok || reason != "" {
			t.Errorf("CheckRoutineModelAvailable(pi, %q) = (%v, %q), want (true, \"\")", valid, ok, reason)
		}
		if err := h.ValidateModelForHarness(ctx, "pi", valid); err != nil {
			t.Errorf("ValidateModelForHarness(pi, %q) unexpected error: %v", valid, err)
		}
	}
	// Pi unsupported level (:max / :xhigh), bogus suffix, and retired model must still be rejected.
	for _, invalid := range []string{
		"magpie/auto/deepseek-v4.1-flash:max",
		"magpie/auto/deepseek-v4.1-flash:xhigh",
		"magpie/auto/deepseek-v4.1-flash:turbo",
		"magpie/auto/retired-model:high",
		"other/acer/auto/deepseek-v4.1-flash:high",
	} {
		if ok, reason := h.CheckRoutineModelAvailable(ctx, "pi", invalid); ok || !strings.Contains(reason, "not in pi's available model list") {
			t.Errorf("CheckRoutineModelAvailable(pi, %q) = (%v, %q), want (false, not in pi's available model list)", invalid, ok, reason)
		}
		if err := h.ValidateModelForHarness(ctx, "pi", invalid); err == nil {
			t.Errorf("ValidateModelForHarness(pi, %q) expected error, got nil", invalid)
		}
	}

	// Agy ACP configOptions[model] + configOptions[thought_level]: composite IDs pass when level advertised, fail otherwise.
	if ok, reason := h.CheckRoutineModelAvailable(ctx, "agy", "gemini-4-neon-high"); !ok || reason != "" {
		t.Errorf("CheckRoutineModelAvailable(agy, gemini-4-neon-high) = (%v, %q), want (true, \"\")", ok, reason)
	}
	if ok, reason := h.CheckRoutineModelAvailable(ctx, "agy", "default"); !ok || reason != "" {
		t.Errorf("CheckRoutineModelAvailable(agy, default) = (%v, %q), want (true, \"\")", ok, reason)
	}
	if ok, _ := h.CheckRoutineModelAvailable(ctx, "agy", "gemini-4-neon-max"); ok {
		t.Errorf("CheckRoutineModelAvailable(agy, gemini-4-neon-max) = true, want false")
	}

	// Harnesses whose Models() only returns static defaults (claude aliases, cold ACP/custom ACP, cold dsh)
	// must NOT falsely reject valid models in routine preflight.
	for _, tc := range []struct {
		kind  string
		model string
	}{
		{kind: "claude", model: "claude-sonnet-4-6"},
		{kind: "claude", model: "claude-opus-4-6-high"},
		{kind: "trae", model: "claude-sonnet-4-6"},
		{kind: "dsh", model: "deepseek-official/deepseek-v4-pro"},
		{kind: "custom-acp", model: "live-custom-model-v2"},
	} {
		if ok, reason := h.CheckRoutineModelAvailable(ctx, tc.kind, tc.model); !ok || reason != "" {
			t.Errorf("CheckRoutineModelAvailable(%s, %q) = (%v, %q), want (true, \"\")", tc.kind, tc.model, ok, reason)
		}
	}
}

func TestResolveSystemAlertTargetBotPrefersPublicCoordinatorAndExcludesPrivate(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "fake", PrivateSessions: true},
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"},
			{ID: "coordinator", Name: "Coordinator", Workspace: filepath.Join(tmp, "workspaces", "coordinator"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	if got := h.ResolveSystemAlertTargetBot(); got != "coordinator" {
		t.Fatalf("ResolveSystemAlertTargetBot() = %q, want coordinator", got)
	}

	// Only private bots -> returns empty (never leaks system alerts into PrivateSessions bot).
	cfgPriv := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "fake", PrivateSessions: true}},
	}
	hPriv := New(cfgPriv, store, nil, reg)
	defer hPriv.Close()
	if got := hPriv.ResolveSystemAlertTargetBot(); got != "" {
		t.Fatalf("ResolveSystemAlertTargetBot() with only private bot = %q, want empty", got)
	}
}
