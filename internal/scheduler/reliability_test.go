package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type controllableRoutineHarness struct {
	mu                      sync.Mutex
	reply                   string
	failEphemeral, failMain error
	blockCh, started        chan struct{}
	calls                   []harness.RunOptions
}

func (f *controllableRoutineHarness) Kind() string                             { return "rtctrl" }
func (f *controllableRoutineHarness) Label() string                            { return "RTCtrl" }
func (f *controllableRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *controllableRoutineHarness) Close()                                   {}
func (f *controllableRoutineHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	reply, failEph, failMain, block, started := f.reply, f.failEphemeral, f.failMain, f.blockCh, f.started
	f.mu.Unlock()
	if opts.Ephemeral && started != nil {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	if opts.Ephemeral && block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if opts.Ephemeral && failEph != nil {
		return nil, failEph
	}
	if !opts.Ephemeral && failMain != nil {
		return nil, failMain
	}
	sid := "eph"
	if !opts.Ephemeral {
		sid, reply = "main_1", "main-ack:"+opts.Prompt
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: reply, DurationMs: 10, Usage: harness.Usage{CostUSD: 0.001, InputTokens: 50, OutputTokens: 10}}, nil
}
func (f *controllableRoutineHarness) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}
func (f *controllableRoutineHarness) lastCall() harness.RunOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}
func newControllableTestHub(t *testing.T, fh *controllableRoutineHarness, env map[string]string, apiToken string, withConfigFile bool) (*hub.Hub, *state.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "ops")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(fh)
	cfgPath := ""
	if withConfigFile {
		cfgDir := filepath.Join(tmp, "config")
		tbMust(t, os.MkdirAll(cfgDir, 0o755))
		cfgPath = filepath.Join(cfgDir, "bots.json")
		tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops","harness":"rtctrl"}]}`), 0o600))
	}
	cfg := &config.HubConfig{ConfigPath: cfgPath, ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: ws, Harness: "rtctrl", Env: env}}}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, store, cfgPath
}
func TestWatchCommandZeroTokenSkipTriggerFailurePreservationAndManualBypass(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "handled alert"}
	h, store, _ := newControllableTestHub(t, fh, map[string]string{"MY_BOT_FLAG": "green"}, "master-secret-xyz", false)
	s, ws := New(h), h.Config().Bots[0].Workspace
	probeFile, modeFile, watchCmd := filepath.Join(ws, "probe.txt"), filepath.Join(ws, "mode.txt"), `mode=$(cat mode.txt 2>/dev/null || echo ok); if [ "$mode" = "err" ]; then echo "disk fail stderr" >&2; cat probe.txt 2>/dev/null; exit 2; fi; cat probe.txt 2>/dev/null || true`
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "disk-watch", Name: "Disk Watch", EveryMinutes: 5, WatchCommand: watchCmd, WatchTimeoutSec: 10, Prompt: "Investigate probe output.", MainDelivery: config.RoutineDeliveryReceipt})
	tbMust(t, err)
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	slot := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	tbMust(t, os.WriteFile(probeFile, []byte("   \n"), 0o644))
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(0), "interval")
	tbFailIf(t, err != nil || run != nil, "expected zero-token skip on empty stdout, got run=%+v err=%v", run, err)
	if fh.callCount() != 0 {
		t.Fatalf("expected 0 LLM calls on empty watch stdout, got %d", fh.callCount())
	}
	wsState, ok := store.GetRoutineWatchState("ops", "disk-watch")
	tbFailIf(t, !ok || wsState.LastHash != sha256Hex("") || wsState.LastExitCode != 0 || wsState.LastCheckedAt == "" || wsState.LastTriggeredAt != "", "unexpected watch state after empty skip: ok=%v state=%+v", ok, wsState)
	if runs, _ := store.ListRoutineRuns("ops", "disk-watch", 10); len(runs) != 0 {
		t.Fatalf("expected 0 routine runs on zero-token skip, got %d", len(runs))
	}
	tbMust(t, os.WriteFile(probeFile, []byte("ALERT: /var 95%"), 0o644))
	fh.mu.Lock()
	fh.failEphemeral = errors.New("llm upstream 503")
	fh.mu.Unlock()
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(5), "interval")
	tbFailIf(t, err == nil || run == nil || run.Status != "error", "expected error run on transient LLM failure, got run=%+v err=%v", run, err)
	if fh.callCount() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Output]\nALERT: /var 95%") {
		t.Fatalf("expected watch probe output in prompt, got:\n%s", fh.lastCall().Prompt)
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	tbFailIf(t, wsState.LastHash != sha256Hex(""), "transient LLM failure must preserve previous hash, got %q", wsState.LastHash)
	fh.mu.Lock()
	fh.failEphemeral = nil
	fh.mu.Unlock()
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(10), "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "expected retry run to succeed, got run=%+v err=%v", run, err)
	if fh.callCount() != 2 {
		t.Fatalf("expected 2 LLM calls after recovery retry, got %d", fh.callCount())
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	tbFailIf(t, wsState.LastHash != sha256Hex("ALERT: /var 95%") || wsState.LastExitCode != 0 || wsState.LastTriggeredAt == "", "expected committed watch hash after successful LLM run, got %+v", wsState)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(15), "interval")
	tbFailIf(t, err != nil || run != nil, "expected zero-token skip on unchanged output, got run=%+v err=%v", run, err)
	if fh.callCount() != 2 {
		t.Fatalf("expected LLM call count unchanged (2), got %d", fh.callCount())
	}
	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	tbFailIf(t, err != nil || run == nil || run.Status != "silent" || run.Trigger != "manual", "manual RunNow on unchanged output should skip LLM silently, got run=%+v err=%v", run, err)
	if fh.callCount() != 2 {
		t.Fatalf("expected manual RunNow on unchanged watch output to make 0 LLM calls (stay 2), got %d", fh.callCount())
	}
	tbMust(t, os.WriteFile(probeFile, []byte("ALERT: /var 98%"), 0o644))
	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "manual RunNow on changed output failed: run=%+v err=%v", run, err)
	if fh.callCount() != 3 {
		t.Fatalf("expected manual RunNow on changed watch output to wake LLM (3 calls), got %d", fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Output]\nALERT: /var 98%") {
		t.Fatalf("expected manual RunNow prompt to include changed probe output, got:\n%s", fh.lastCall().Prompt)
	}
	tbMust(t, os.WriteFile(probeFile, []byte(""), 0o644))
	if run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(20), "interval"); err != nil || run != nil || fh.callCount() != 3 {
		t.Fatalf("expected zero-token skip on cleared output, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	tbMust(t, os.WriteFile(probeFile, []byte("ALERT: /var 95%"), 0o644))
	if run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(25), "interval"); err != nil || run == nil || run.Status != "ok" || fh.callCount() != 4 {
		t.Fatalf("expected re-appearing alert to wake LLM again, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	tbMust(t, os.WriteFile(modeFile, []byte("err"), 0o644))
	if run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(30), "interval"); err != nil || run == nil || run.Status != "ok" || fh.callCount() != 5 {
		t.Fatalf("expected non-zero watch error to wake LLM, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Error (exit=2)]\ndisk fail stderr\nALERT: /var 95%") {
		t.Fatalf("expected Watch Probe Error in prompt, got:\n%s", fh.lastCall().Prompt)
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	tbFailIf(t, wsState.LastExitCode != 2, "expected LastExitCode=2, got %+v", wsState)
	if run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(35), "interval"); err != nil || run != nil || fh.callCount() != 5 {
		t.Fatalf("expected unchanged watch error to skip, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if run, err = s.RunNow(context.Background(), "ops", "disk-watch"); err == nil || run == nil || run.Status != "error" || run.Trigger != "manual" || fh.callCount() != 5 {
		t.Fatalf("expected manual RunNow on unchanged watch error to report error without calling LLM (calls=5), run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if !strings.Contains(run.Error, "watch probe failed (exit 2)") {
		t.Fatalf("expected manual watch error detail, got %q", run.Error)
	}
	tbMust(t, os.WriteFile(modeFile, []byte("ok"), 0o644))
	tbMust(t, os.WriteFile(probeFile, []byte(""), 0o644))
	if run, err = s.RunNow(context.Background(), "ops", "disk-watch"); err != nil || run == nil || run.Status != "silent" || run.Trigger != "manual" || fh.callCount() != 5 {
		t.Fatalf("expected manual RunNow with empty probe to skip LLM silently (calls=5), run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	tbFailIf(t, wsState.LastExitCode != 0 || wsState.LastHash != sha256Hex(""), "expected manual RunNow empty probe to reset watch state to clean exit=0, got %+v", wsState)
}
func TestWatchCommandSafeEnvTimeoutAndTruncation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Setenv("PEBBLE_API_TOKEN", "leaked-host-master-token")
	t.Setenv("BOT_HUB_API_TOKEN", "leaked-legacy-token")
	t.Setenv("PEBBLE_WEBHOOK_SECRET", "leaked-webhook-secret")
	t.Setenv("CUSTOM_MASTER_ALIAS", "cfg-master-token")
	fh := &controllableRoutineHarness{reply: "ok"}
	h, _, _ := newControllableTestHub(t, fh, map[string]string{"CUSTOM_BOT_VAR": "hello-bot"}, "cfg-master-token", false)
	s, envSched := New(h), tbVal(h.CreateRoutine("ops", config.ScheduleConfig{ID: "env-watch", Name: "Env Watch", EveryMinutes: 5, WatchCommand: `printf "bot=%s url=%s custom=%s tok=%s legacy=%s hook=%s alias=%s pwd=%s" "$PEBBLE_BOT_ID" "$PEBBLE_URL" "$CUSTOM_BOT_VAR" "$PEBBLE_API_TOKEN" "$BOT_HUB_API_TOKEN" "$PEBBLE_WEBHOOK_SECRET" "$CUSTOM_MASTER_ALIAS" "$(pwd)"`, Prompt: "check env"}))(t)
	tbMustf(t, tbDrop1(s.RunNow(context.Background(), "ops", envSched.ID)), "RunNow env-watch failed: %v")
	prompt := fh.lastCall().Prompt
	tbFailIf(t, !strings.Contains(prompt, "bot=ops url=http://127.0.0.1:3789 custom=hello-bot tok="+hub.ScopedTokenPrefix), "expected bot-scoped PEBBLE_API_TOKEN in watch env output:\n%s", prompt)
	tbFailIf(t, !strings.Contains(prompt, " legacy= hook= alias="), "unexpected leaked env vars in watch output:\n%s", prompt)
	if _, rest, ok := strings.Cut(prompt, "tok="); ok {
		tok := strings.Fields(rest)[0]
		if _, alive := h.LookupScopedToken(tok); alive {
			t.Fatalf("expected watch probe scoped token %q to be revoked after probe", tok)
		}
	}
	tbFailIf(t, strings.Contains(prompt, "leaked-") || strings.Contains(prompt, "cfg-master-token"), "master token leaked into watch command prompt:\n%s", prompt)
	toSched, start := tbVal(h.CreateRoutine("ops", config.ScheduleConfig{ID: "timeout-watch", Name: "Timeout Watch", EveryMinutes: 5, WatchCommand: "sleep 10", WatchTimeoutSec: 1, Prompt: "check timeout"}))(t), time.Now()
	callsBeforeTimeout := fh.callCount()
	toRun, toErr := s.RunNow(context.Background(), "ops", toSched.ID)
	tbDurLe(t, time.Since(start), 5*time.Second, "watch timeout took too long: %v")
	tbFailIf(t, toErr == nil || toRun == nil || toRun.Status != "error", "expected watch timeout to fail fast with error run, got run=%+v err=%v", toRun, toErr)
	if fh.callCount() != callsBeforeTimeout {
		t.Fatalf("expected 0 LLM calls on watch timeout, got %d extra calls", fh.callCount()-callsBeforeTimeout)
	}
	if !strings.Contains(toRun.Error, "watch probe failed (exit 124)") || !strings.Contains(toRun.Error, "timed out after 1s") {
		t.Fatalf("expected timeout error detail in run.Error, got:\n%s", toRun.Error)
	}
	big := strings.Repeat("a", maxWatchPromptBytes+4096)
	if trunc := truncateWatchOutput(big, maxWatchPromptBytes); len(trunc) > maxWatchPromptBytes+32 || !strings.HasSuffix(trunc, "... (truncated)") {
		t.Fatalf("unexpected truncation result: len=%d suffix=%q", len(trunc), trunc[len(trunc)-20:])
	}
}
func TestRunAtOneShotFireAutoDisableCatchUpAndErrorPreservation(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "reminder delivered"}
	h, store, cfgPath := newControllableTestHub(t, fh, nil, "", true)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)
	now := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "once-catchup", Name: "Once Catchup", RunAt: "2026-12-13T02:30:00Z", Timezone: "UTC", Prompt: "send reminder"})))
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if list, _ := h.ListRoutines("ops"); len(list) == 1 && !list[0].IsEnabled() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	list, _ := h.ListRoutines("ops")
	tbFailIf(t, len(list) != 1 || list[0].IsEnabled(), "expected one-shot routine auto-disabled after ok run, got %+v", list)
	if fh.callCount() != 1 {
		t.Fatalf("expected exactly 1 LLM call for one-shot routine, got %d", fh.callCount())
	}
	diskRaw := tbVal(os.ReadFile(cfgPath))(t)
	tbFailIf(t, !strings.Contains(string(diskRaw), `"enabled": false`), "expected enabled:false persisted to bots.json:\n%s", diskRaw)
	en := true
	tbMust(t, tbDrop1(h.UpdateRoutine("ops", "once-catchup", hub.RoutinePatch{Enabled: &en})))
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if list, _ = h.ListRoutines("ops"); len(list) == 1 && !list[0].IsEnabled() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if fh.callCount() != 1 {
		t.Fatalf("completed one-shot routine must not re-fire after restart, got %d calls", fh.callCount())
	}
	if list, _ = h.ListRoutines("ops"); list[0].IsEnabled() {
		t.Fatalf("expected already-completed one-shot routine re-disabled on Sync, got %+v", list[0])
	}
	fh.mu.Lock()
	fh.reply = "NO_REPLY"
	fh.mu.Unlock()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "once-silent", Name: "Once Silent", RunAt: "2026-12-13T02:45:00Z", Prompt: "quiet check"})))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, _ := h.ListRoutines("ops")
		var disabled bool
		for _, r := range list {
			zzSet(r.ID == "once-silent" && !r.IsEnabled(), &disabled, true)
		}
		if disabled {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	runs, _ := store.ListRoutineRuns("ops", "once-silent", 5)
	tbFailIf(t, len(runs) != 1 || runs[0].Status != "silent", "expected 1 silent run for once-silent, got %+v", runs)
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		tbFailIf(t, r.ID == "once-silent" && r.IsEnabled(), "expected silent one-shot routine to auto-disable, got %+v", r)
	}
	fh.mu.Lock()
	fh.failEphemeral, fh.reply = errors.New("boom"), "ok"
	fh.mu.Unlock()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "once-fail", Name: "Once Fail", RunAt: "2026-12-13T02:50:00Z", Prompt: "will fail first"})))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runs, _ := store.ListRoutineRuns("ops", "once-fail", 5); len(runs) >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	runs, _ = store.ListRoutineRuns("ops", "once-fail", 5)
	tbFailIf(t, len(runs) != 1 || runs[0].Status != "error" || runs[0].SlotKey != "", "expected error run without poisoned slotKey, got %+v", runs)
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		tbFailIf(t, r.ID == "once-fail" && !r.IsEnabled(), "failed one-shot routine must remain enabled, got %+v", r)
	}
	fh.mu.Lock()
	fh.failEphemeral, fh.reply = nil, "manual test ok"
	fh.mu.Unlock()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "once-future", Name: "Once Future", RunAt: "2026-12-14T09:00:00Z", Prompt: "future reminder"})))
	if st := s.Status("ops")["once-future"]; st.NextRunAt != "2026-12-14T09:00:00Z" {
		t.Fatalf("expected NextRunAt=2026-12-14T09:00:00Z, got %+v", st)
	}
	tbMustf(t, tbDrop1(s.RunNow(ctx, "ops", "once-future")), "manual RunNow on future one-shot failed: %v")
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		tbFailIf(t, r.ID == "once-future" && !r.IsEnabled(), "manual RunNow must NOT auto-disable future one-shot routine, got %+v", r)
	}
}
func TestScheduleTimezoneDailyCronAndRunAt(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "ok"}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s, shLoc, nyLoc, now, dailySpec := New(h), tbVal(time.LoadLocation("Asia/Shanghai"))(t), tbVal(time.LoadLocation("America/New_York"))(t), time.Date(2026, 12, 12, 0, 30, 0, 0, time.UTC), config.ScheduleConfig{ID: "sh-daily", Name: "Shanghai Daily", DailyAt: "09:00", Timezone: "Asia/Shanghai", Prompt: "morning"}
	_, dailyNext, _, _, _ := s.computeNext("ops", dailySpec, now)
	if wantDaily := time.Date(2026, 12, 12, 9, 0, 0, 0, shLoc); !dailyNext.Equal(wantDaily) {
		t.Fatalf("DailyAt in Asia/Shanghai = %v (UTC %v), want %v (UTC %v)", dailyNext, dailyNext.UTC(), wantDaily, wantDaily.UTC())
	}
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "sh-daily", Trigger: "schedule", Status: "ok", StartedAt: "2026-12-12T00:15:00Z", SlotKey: "ops:sh-daily:daily:2026-12-12T00:15"})))
	_, dailyNext2, _, _, _ := s.computeNext("ops", dailySpec, now)
	wantTomorrow := time.Date(2026, 12, 13, 9, 0, 0, 0, shLoc)
	tbFailIf(t, !dailyNext2.Equal(wantTomorrow), "DailyAt after today's run in Asia/Shanghai = %v, want %v", dailyNext2, wantTomorrow)
	cronSpec := config.ScheduleConfig{ID: "ny-cron", Name: "NY Cron", Cron: "0 20 * * *", Timezone: "America/New_York", Prompt: "evening"}
	_, _, cronNext, _, _ := s.computeNext("ops", cronSpec, now)
	if wantCron := time.Date(2026, 12, 11, 20, 0, 0, 0, nyLoc); !cronNext.Equal(wantCron) {
		t.Fatalf("Cron in America/New_York = %v (UTC %v), want %v (UTC %v)", cronNext, cronNext.UTC(), wantCron, wantCron.UTC())
	}
	onceSpec := config.ScheduleConfig{ID: "sh-once", Name: "SH Once", RunAt: "2026-12-13 02:30", Timezone: "Asia/Shanghai", Prompt: "once"}
	_, _, _, onceNext, _ := s.computeNext("ops", onceSpec, now)
	if wantOnce := time.Date(2026, 12, 13, 2, 30, 0, 0, shLoc); !onceNext.Equal(wantOnce) {
		t.Fatalf("RunAt in Asia/Shanghai = %v (UTC %v), want %v (UTC %v)", onceNext, onceNext.UTC(), wantOnce, wantOnce.UTC())
	}
}
func TestSchedulerSyncDoesNotCancelInFlightRun(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "finished cleanly", blockCh: make(chan struct{}), started: make(chan struct{})}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "inflight", Name: "In-Flight Routine", Cron: "@every 1s", Prompt: "initial prompt"})))
	select {
	case <-fh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for scheduled routine to start")
	}
	tbMustf(t, tbDrop1(h.UpdateRoutine("ops", "inflight", hub.RoutinePatch{Prompt: strPtr("updated prompt while running"), Cron: strPtr("@every 1h")})), "UpdateRoutine failed: %v")
	time.Sleep(50 * time.Millisecond)
	close(fh.blockCh)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runs, _ := store.ListRoutineRuns("ops", "inflight", 5); len(runs) >= 1 {
			tbFailIf(t, runs[0].Status != "ok" || runs[0].Output != "finished cleanly", "expected in-flight run to complete with status=ok after Sync(), got %+v", runs[0])
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for in-flight routine run to be recorded")
}
func TestNotifyDeliveryFallsBackToReceiptOnMainSendFailure(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "CRITICAL: service down", failMain: errors.New("main session busy/unavailable")}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "notify-job", Name: "Notify Job", EveryMinutes: 10, Prompt: "check service", MainDelivery: config.RoutineDeliveryNotify})))
	run, err := s.RunNow(context.Background(), "ops", "notify-job")
	tbFailIf(t, err != nil || run == nil, "expected notify fallback run to succeed, got run=%+v err=%v", run, err)
	tbFailIf(t, run.Status != "ok" || run.Delivery != config.RoutineDeliveryReceipt || run.InjectedAt != "", "expected fallback run delivery=receipt with empty injectedAt, got %+v", run)
	pending, err := store.ListPendingReceipts("ops", 5)
	tbFailIf(t, err != nil || len(pending) != 1 || pending[0].ID != run.ID || pending[0].Output != "CRITICAL: service down", "expected 1 pending receipt after notify fallback, got %+v err=%v", pending, err)
	msgs, foundReceipt := tbVal(h.Messages("ops", 10))(t), false
	for _, m := range msgs {
		if m.From == "routine:Notify Job" && m.Text == "CRITICAL: service down" {
			foundReceipt = true
			break
		}
	}
	tbFailIf(t, !foundReceipt, "expected fallback receipt message on main timeline, got %+v", msgs)
}
func TestOutboundWebhookBoundedRetryAndContextCancel(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	bot, sched, run, fastBackoffs := config.BotConfig{ID: "ops", Name: "Ops"}, config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv.URL}, state.RoutineRun{Trigger: "schedule", Output: "alert", DurationMs: 5, FinishedAt: "2026-12-12T00:00:00Z"}, []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	tbMustf(t, postWebhookWithBackoffs(context.Background(), bot, sched, run, fastBackoffs), "expected webhook retry to succeed on 3rd attempt, got %v")
	tbGotEq(t, attempts.Load(), 3, "expected 3 attempts, got %d")
	var permAttempts atomic.Int32
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		permAttempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv500.Close()
	sched500 := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv500.URL}
	tbFailNowIf(t, postWebhookWithBackoffs(context.Background(), bot, sched500, run, fastBackoffs) == nil, "expected error after 3 failed 502 attempts")
	tbGotEq(t, permAttempts.Load(), 3, "expected bounded 3 attempts on persistent 502, got %d")
	var badReqAttempts atomic.Int32
	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badReqAttempts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv400.Close()
	sched400 := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv400.URL}
	tbFailNowIf(t, postWebhookWithBackoffs(context.Background(), bot, sched400, run, fastBackoffs) == nil, "expected error on HTTP 400")
	tbGotEq(t, badReqAttempts.Load(), 1, "expected fail-fast 1 attempt on HTTP 400, got %d")
	var cancelAttempts atomic.Int32
	srvCancel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancelAttempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvCancel.Close()
	schedCancel := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srvCancel.URL}
	cctx, ccancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer ccancel()
	start, err := time.Now(), postWebhookWithBackoffs(cctx, bot, schedCancel, run, []time.Duration{5 * time.Second, 5 * time.Second})
	tbFailIf(t, err == nil || !errors.Is(err, context.DeadlineExceeded), "expected context deadline error during backoff, got %v", err)
	tbDurLe(t, time.Since(start), time.Second, "backoff did not respect context cancellation (took %v)")
	tbGotEq(t, cancelAttempts.Load(), 1, "expected 1 attempt before cancelled backoff, got %d")
	_ = fmt.Sprintf("%d", len(defaultWebhookRetryBackoff))
	tbFailIf(t, len(defaultWebhookRetryBackoff) != 2 || defaultWebhookRetryBackoff[0] != time.Second || defaultWebhookRetryBackoff[1] != 3*time.Second, "unexpected default webhook retry backoff: %v", defaultWebhookRetryBackoff)
}
func TestWatchFailureBackoffChatErrorDedupAndRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "handled", failEphemeral: errors.New("acp initialize timeout")}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s, now := New(h), time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		now = now.Add(d)
		return now
	}
	s.watchFailBackoffs = []time.Duration{0, 15 * time.Minute, 30 * time.Minute}
	ws := h.Config().Bots[0].Workspace
	probeFile := filepath.Join(ws, "probe.txt")
	tbMust(t, os.WriteFile(probeFile, []byte("ALERT: dns unreachable"), 0o644))
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "dns-watch", Name: "DNS Watch", EveryMinutes: 5, WatchCommand: `cat probe.txt 2>/dev/null || true`, WatchTimeoutSec: 10, Prompt: "Investigate alert.", MainDelivery: config.RoutineDeliveryReceipt})
	tbMust(t, err)
	countRoutineCalls := func() int {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		n := 0
		for _, c := range fh.calls {
			if c.Ephemeral && strings.Contains(c.Prompt, "[Scheduled Routine:") {
				n++
			}
		}
		return n
	}
	countWakeAlerts := func(name string) []string {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		var out []string
		for _, c := range fh.calls {
			if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: "+name+"]") {
				out = append(out, c.Prompt)
			}
		}
		return out
	}
	waitForWakes := func(name string, want int) []string {
		t.Helper()
		waitForCondition(t, 10*time.Second, "main bot wakes for "+name, func() bool {
			return len(countWakeAlerts(name)) >= want
		})
		return countWakeAlerts(name)
	}
	countErrorCards := func() []state.ChatMessage {
		msgs := tbVal(h.Messages("ops", 100))(t)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "system" && m.From == "error" {
				out = append(out, m)
			}
		}
		return out
	}
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected failure #1 error run, got run=%+v err=%v", run, err)
	}
	if countRoutineCalls() != 1 {
		t.Fatalf("expected 1 routine LLM call, got %d", countRoutineCalls())
	}
	// Single transient timeout stays silent in chat (no raw error bar, no wake).
	if errs := countErrorCards(); len(errs) != 0 {
		t.Fatalf("expected 0 raw chat error bars on single transient failure, got %+v", errs)
	}
	if wakes := countWakeAlerts("DNS Watch"); len(wakes) != 0 {
		t.Fatalf("expected 0 main bot wakes on single transient failure, got %+v", wakes)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1 after failure, got %+v err=%v", sts, err)
	}
	t5 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t5, "interval"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected failure #2 error run, got run=%+v err=%v", run, err)
	}
	if countRoutineCalls() != 2 {
		t.Fatalf("expected 2 routine LLM calls after confirmation retry, got %d", countRoutineCalls())
	}
	if errs := countErrorCards(); len(errs) != 0 {
		t.Fatalf("expected 0 raw chat error bars after failure #2, got %d", len(errs))
	}
	t10 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t10, "interval"); err != nil || run != nil {
		t.Fatalf("expected backoff skip at +10m, got run=%+v err=%v", run, err)
	}
	if countRoutineCalls() != 2 {
		t.Fatalf("expected 0 extra routine LLM calls during backoff, got %d", countRoutineCalls())
	}
	if run, err := s.RunNow(context.Background(), "ops", "dns-watch"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected manual RunNow to execute and fail, got run=%+v err=%v", run, err)
	}
	if countRoutineCalls() != 3 {
		t.Fatalf("expected manual RunNow to bypass backoff (3 routine calls), got %d", countRoutineCalls())
	}
	// Failure #3 hits persistent threshold -> escalates via triage -> main bot wake (0 raw error bars).
	s.Wait()
	if wakes := waitForWakes("DNS Watch", 1); len(wakes) != 1 {
		t.Fatalf("expected 1 main bot wake after 3rd consecutive failure, got %d", len(wakes))
	}
	if errs := countErrorCards(); len(errs) != 0 {
		t.Fatalf("expected 0 raw chat error bars, got %d", len(errs))
	}
	tbMust(t, os.WriteFile(probeFile, []byte("ALERT: secondary endpoint down"), 0o644))
	fh.mu.Lock()
	fh.failEphemeral = errors.New("HTTP 401 Unauthorized: token expired")
	fh.mu.Unlock()
	t15 := advance(5 * time.Minute)
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t15, "interval")
	tbFailIf(t, err == nil || run == nil || run.Status != "error", "expected new probe output to bypass backoff, got run=%+v err=%v", run, err)
	if wantTS := t15.UTC().Format(state.FixedWidthUTCFormat); run.StartedAt != wantTS {
		t.Fatalf("expected error run StartedAt=%q (scheduler clock), got %q", wantTS, run.StartedAt)
	}
	if countRoutineCalls() != 4 {
		t.Fatalf("expected 4 routine LLM calls on new probe hash, got %d", countRoutineCalls())
	}
	// Distinct failure class (auth_required) triggers a new wake immediately.
	if wakes := waitForWakes("DNS Watch", 2); len(wakes) != 2 || !strings.Contains(wakes[1], "auth_required") {
		t.Fatalf("expected 2nd wake for distinct auth_required failure class, got %+v", wakes)
	}
	tbMust(t, os.WriteFile(probeFile, []byte(""), 0o644))
	t20 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t20, "interval"); err != nil || run == nil || run.Status != "silent" {
		t.Fatalf("expected watch recovery silent run, got run=%+v err=%v", run, err)
	}
	if countRoutineCalls() != 4 {
		t.Fatalf("expected 0 extra routine LLM calls on recovery, got %d", countRoutineCalls())
	}
	lastRun, ok := store.LatestRoutineRun("ops", "dns-watch")
	tbFailIf(t, !ok || lastRun.Status != "silent", "expected silent recovery run recorded after error -> empty watch, got ok=%v run=%+v", ok, lastRun)
	if wantTS := t20.UTC().Format(state.FixedWidthUTCFormat); lastRun.StartedAt != wantTS {
		t.Fatalf("expected silent recovery run StartedAt=%q, got %q", wantTS, lastRun.StartedAt)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after watch recovery, got %+v err=%v", sts, err)
	}
}
func TestWatchMissingScriptFailsFastPostsChatErrorAndRecovers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "NO_REPLY"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s, now := New(h), time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	advance := func(d time.Duration) time.Time {
		now = now.Add(d)
		return now
	}
	ws := h.Config().Bots[0].Workspace
	scriptPath := filepath.Join(ws, "scripts", "check_mail.sh")
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "mail-watch", Name: "Mail Watch", EveryMinutes: 10, WatchCommand: scriptPath, WatchTimeoutSec: 10, Prompt: "Notify on urgent emails, otherwise reply NO_REPLY.", MainDelivery: config.RoutineDeliveryReceipt})
	tbMust(t, err)
	countRoutineCalls := func() int {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		n := 0
		for _, c := range fh.calls {
			if c.Ephemeral && strings.Contains(c.Prompt, "[Scheduled Routine:") {
				n++
			}
		}
		return n
	}
	countWakeAlerts := func(name string) []string {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		var out []string
		for _, c := range fh.calls {
			if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: "+name+"]") {
				out = append(out, c.Prompt)
			}
		}
		return out
	}
	waitForWakes := func(name string, want int) []string {
		t.Helper()
		waitForCondition(t, 10*time.Second, "main bot wakes for "+name, func() bool {
			return len(countWakeAlerts(name)) >= want
		})
		return countWakeAlerts(name)
	}
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, err == nil || run == nil || run.Status != "error", "expected error run on missing watch script, got run=%+v err=%v", run, err)
	if countRoutineCalls() != 0 {
		t.Fatalf("expected 0 routine LLM calls when watch script is missing, got %d", countRoutineCalls())
	}
	if !strings.Contains(run.Error, "watch probe failed") {
		t.Fatalf("expected watch probe failure detail in run.Error, got %q", run.Error)
	}
	wsState, ok := store.GetRoutineWatchState("ops", "mail-watch")
	tbFailIf(t, !ok || wsState.LastExitCode == 0, "expected non-zero watch LastExitCode, got ok=%v state=%+v", ok, wsState)
	s.Wait()
	if wakes := waitForWakes("Mail Watch", 1); len(wakes) != 1 {
		t.Fatalf("expected 1 main bot wake for missing watch script hard failure, got %+v", wakes)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1, got %+v err=%v", sts, err)
	}
	t10 := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t10, "interval")
	tbFailIf(t, err != nil || run != nil, "expected unchanged missing-script error to deduplicate on schedule tick, got run=%+v err=%v", run, err)
	if countRoutineCalls() != 0 {
		t.Fatalf("expected 0 routine LLM calls on repeated missing script, got %d", countRoutineCalls())
	}
	s.Wait()
	if wakes := countWakeAlerts("Mail Watch"); len(wakes) != 1 {
		t.Fatalf("expected folded main bot wake count=1, got %d", len(wakes))
	}
	run, err = s.RunNow(context.Background(), "ops", "mail-watch")
	tbFailIf(t, err == nil || run == nil || run.Status != "error" || run.Trigger != "manual", "expected manual RunNow on missing script to fail with error, got run=%+v err=%v", run, err)
	if countRoutineCalls() != 0 {
		t.Fatalf("expected 0 routine LLM calls on manual RunNow with missing script, got %d", countRoutineCalls())
	}
	s.Wait()
	if wakes := countWakeAlerts("Mail Watch"); len(wakes) != 1 {
		t.Fatalf("expected repeated same-cause wake to remain folded (count=1), got %d", len(wakes))
	}
	tbMust(t, os.MkdirAll(filepath.Dir(scriptPath), 0o755))
	tbMust(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	t20 := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t20, "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "silent", "expected silent recovery run after script restored, got run=%+v err=%v", run, err)
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after recovery, got %+v err=%v", sts, err)
	}
	interpSched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "py-mail-watch", Name: "Python Mail Watch", EveryMinutes: 10, WatchCommand: `echo "python3: can't open file '/tmp/missing_mail.py': [Errno 2] No such file or directory" >&2; exit 2`, WatchTimeoutSec: 10, Prompt: "Check mail.", MainDelivery: config.RoutineDeliveryReceipt})
	tbMust(t, err)
	if run, err = s.executeWithSlotKind(context.Background(), "ops", interpSched, "schedule", "", advance(10*time.Minute), "interval"); err == nil || run == nil || run.Status != "error" || countRoutineCalls() != 0 {
		t.Fatalf("expected interpreter missing-script error to fail fast with 0 routine LLM calls, got run=%+v err=%v calls=%d", run, err, countRoutineCalls())
	}
	if !strings.Contains(run.Error, "No such file or directory") {
		t.Fatalf("expected stderr detail in run.Error, got %q", run.Error)
	}
}
func TestWatchNonZeroExitNotSwallowedBySilentLLMReply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "NO_REPLY"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s := New(h)
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "api-watch", Name: "API Watch", EveryMinutes: 10, WatchCommand: `echo "upstream returned 500" >&2; exit 2`, WatchTimeoutSec: 10, Prompt: "Only reply if urgent, otherwise NO_REPLY.", MainDelivery: config.RoutineDeliveryReceipt})
	tbMust(t, err)
	t0 := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0, "interval")
	tbFailIf(t, err == nil || run == nil || run.Status != "error", "expected non-zero watch error not to be swallowed as silent, got run=%+v err=%v", run, err)
	if fh.callCount() != 1 {
		t.Fatalf("expected 1 LLM call for non-exec watch error, got %d", fh.callCount())
	}
	if !strings.Contains(run.Error, "watch probe failed (exit 2)") {
		t.Fatalf("expected watch probe error message, got %q", run.Error)
	}
	msgs, _ := store.ListMessages("ops", 20)
	errCards := 0
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, `Routine "API Watch" failed:`) {
			errCards++
		}
	}
	tbFailIf(t, errCards != 0, "expected 0 raw chat error bars on single transient watch probe failure, got %d", errCards)
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1 so non-zero watch error is preserved in history/status, got %+v err=%v", sts, stErr)
	}
}
func TestWatchSyntaxAndImportErrorsFailFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	cases := []struct {
		id, stderr string
	}{{id: "py-syntax", stderr: `SyntaxError: invalid syntax`}, {id: "py-import", stderr: `ModuleNotFoundError: No module named 'httpx'`}, {id: "sh-syntax", stderr: `sh: 1: Syntax error: unexpected end of file`}}
	fh := &controllableRoutineHarness{reply: "looks fine"}
	h, _, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s, t0 := New(h), time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	countRoutineCalls := func() int {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		n := 0
		for _, c := range fh.calls {
			if c.Ephemeral && strings.Contains(c.Prompt, "[Scheduled Routine:") {
				n++
			}
		}
		return n
	}
	for i, tc := range cases {
		sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: tc.id, Name: "Watch " + tc.id, EveryMinutes: 10, WatchCommand: fmt.Sprintf(`printf '%%s\n' %q >&2; exit 1`, tc.stderr), WatchTimeoutSec: 10, Prompt: "Handle watch output.", MainDelivery: config.RoutineDeliveryReceipt})
		tbMust(t, err)
		run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(time.Duration(i)*time.Minute), "interval")
		if err == nil || run == nil || run.Status != "error" || countRoutineCalls() != 0 {
			t.Fatalf("%s: expected fail-fast error with 0 routine LLM calls, got run=%+v err=%v calls=%d", tc.id, run, err, countRoutineCalls())
		}
		if !strings.Contains(run.Error, tc.stderr) {
			t.Fatalf("%s: expected stderr in run.Error, got %q", tc.id, run.Error)
		}
	}
	s.Wait()
	allCasesAlerted := func() int {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		seen := make(map[string]bool, len(cases))
		for _, c := range fh.calls {
			if c.Ephemeral {
				continue
			}
			for _, tc := range cases {
				if strings.Contains(c.Prompt, "[Background Failure Alert: Watch "+tc.id+"]") {
					seen[tc.id] = true
				}
			}
		}
		return len(seen)
	}
	waitForCondition(t, 10*time.Second, "all hard watch script errors alerted to main bot", func() bool {
		return allCasesAlerted() == len(cases)
	})
	tbFailIf(t, allCasesAlerted() != len(cases), "expected all %d hard watch script errors alerted to main bot, got %d", len(cases), allCasesAlerted())
}
func TestOutboundWebhookFailureNotifiesChatAndDeduplicates(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("downstream down"))
	}))
	defer srv.Close()
	fh := &controllableRoutineHarness{reply: "daily report ready"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s := New(h)
	s.webhookBackoffs = []time.Duration{time.Millisecond}
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "webhook-report", Name: "Webhook Report", EveryMinutes: 10, Prompt: "Generate report.", MainDelivery: config.RoutineDeliveryReceipt, WebhookURL: srv.URL})
	tbMust(t, err)
	t0 := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return t0 }
	countWebhookWakes := func() int {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		n := 0
		for _, c := range fh.calls {
			if !c.Ephemeral && strings.Contains(c.Prompt, "[Background Failure Alert: Webhook Report]") && strings.Contains(c.Prompt, "webhook_delivery_failed") {
				n++
			}
		}
		return n
	}
	// 1st & 2nd transient 500 webhook failures truthfully record status="error" and stay silent in chat/wake.
	for i := 0; i < 2; i++ {
		s.nowFn = func() time.Time { return t0.Add(time.Duration(i*10) * time.Minute) }
		run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(time.Duration(i*10)*time.Minute), "interval")
		if err == nil || run == nil || run.Status != "error" || !strings.Contains(run.Error, "webhook delivery failed:") {
			t.Fatalf("attempt %d: expected truthful webhook error run, got run=%+v err=%v", i+1, run, err)
		}
	}
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1 after webhook failure, got %+v err=%v", sts, stErr)
	}
	msgs, _ := store.ListMessages("ops", 50)
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" {
			t.Fatalf("unexpected raw system error bar on transient webhook failure: %+v", m)
		}
	}
	tbFailIf(t, countWebhookWakes() != 0, "unexpected early wake before 3rd consecutive transient webhook failure")
	// 3rd consecutive webhook failure triggers tiered governance -> wakes main bot once; 4th is folded.
	s.nowFn = func() time.Time { return t0.Add(20 * time.Minute) }
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(20*time.Minute), "interval"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected 3rd run webhook error, got run=%+v err=%v", run, err)
	}
	s.Wait()
	waitForCondition(t, 10*time.Second, "webhook failure wake", func() bool {
		return countWebhookWakes() >= 1
	})
	s.nowFn = func() time.Time { return t0.Add(30 * time.Minute) }
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(30*time.Minute), "interval"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected 4th run webhook error, got run=%+v err=%v", run, err)
	}
	s.Wait()
	tbFailIf(t, countWebhookWakes() != 1, "expected 1 folded main bot wake across repeated webhook failures, got %d", countWebhookWakes())
}

func TestWatchUnchangedOutputClearsStaleErrorAndCrossNodeClockSkew(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "initial fingerprint processed"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	var syncCount atomic.Int32
	h.SetPostExecutionSyncHook(func(botID string) {
		if botID == "ops" {
			syncCount.Add(1)
		}
	})
	s := New(h)
	now := time.Date(2026, 12, 30, 3, 15, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		now = now.Add(d)
		return now
	}
	ws := h.Config().Bots[0].Workspace
	probeFile := filepath.Join(ws, "fingerprint.txt")
	tbMust(t, os.WriteFile(probeFile, []byte("digest-v1"), 0o644))
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "ci-mail-watch",
		Name:            "CI Mail Watch",
		EveryMinutes:    10,
		WatchCommand:    `cat fingerprint.txt`,
		WatchTimeoutSec: 10,
		Prompt:          "Process mail fingerprint.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)

	// 1. Baseline healthy run establishes watch hash with exit=0.
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "baseline run failed: run=%+v err=%v", run, err)
	tbFailIf(t, fh.callCount() != 1, "expected 1 LLM call, got %d", fh.callCount())

	// 2. Simulate standby peer syncing a stale error run with slightly future clock skew (+5s).
	skewErrTS := now.Add(10*time.Minute + 5*time.Second).UTC().Format(state.FixedWidthUTCFormat)
	_, err = store.ImportRoutineRuns([]state.RoutineRun{{
		ID:          "tsk_standby_err_1",
		BotID:       "ops",
		RoutineID:   "ci-mail-watch",
		RoutineName: "CI Mail Watch",
		Trigger:     "schedule",
		Status:      "error",
		Delivery:    config.RoutineDeliveryReceipt,
		Error:       "pi first-response timed out after 1m30s",
		StartedAt:   skewErrTS,
		FinishedAt:  skewErrTS,
	}})
	tbMust(t, err)
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1 after synced peer error, got %+v err=%v", sts, stErr)
	}
	// Seed lastChatErrByJob to verify unchanged-output recovery clears it as well.
	s.mu.Lock()
	s.lastChatErrByJob[jobKey("ops", "ci-mail-watch")] = "pi first-response timed out after 1m30s"
	s.mu.Unlock()

	// 3. Next scheduled tick on primary: watch exits 0 with unchanged output -> must clear error with 0 LLM calls.
	syncBefore := syncCount.Load()
	tNext := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", tNext, "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "silent", "expected silent recovery run on unchanged output, got run=%+v err=%v", run, err)
	tbFailIf(t, fh.callCount() != 1, "expected 0 extra LLM calls on unchanged-output recovery, got %d", fh.callCount())
	tbFailIf(t, run.SlotKey != "", "expected empty SlotKey on recovery skip run so cross-node sync never drops it, got %q", run.SlotKey)
	tbFailIf(t, syncCount.Load() <= syncBefore, "expected post-execution sync triggered after recovery skip run")
	lastRun, ok := store.LatestRoutineRun("ops", "ci-mail-watch")
	tbFailIf(t, !ok || lastRun.Status != "silent" || lastRun.StartedAt <= skewErrTS, "expected LatestRoutineRun to be silent and sort after skewed error %q, got ok=%v run=%+v", skewErrTS, ok, lastRun)
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after unchanged-output recovery, got %+v err=%v", sts, stErr)
	}
	s.mu.Lock()
	_, stillHasChatErr := s.lastChatErrByJob[jobKey("ops", "ci-mail-watch")]
	s.mu.Unlock()
	tbFailIf(t, stillHasChatErr, "expected unchanged-output recovery to clear lastChatErrByJob")

	// 4. Subsequent steady-state unchanged skip must NOT write extra routine_runs rows.
	runsBefore, _ := store.ListRoutineRuns("ops", "ci-mail-watch", 20)
	tSteady := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", tSteady, "interval")
	tbFailIf(t, err != nil || run != nil, "expected steady-state unchanged skip to return nil run, got run=%+v err=%v", run, err)
	runsAfter, _ := store.ListRoutineRuns("ops", "ci-mail-watch", 20)
	tbFailIf(t, len(runsAfter) != len(runsBefore), "steady-state unchanged skip should not add rows: before=%d after=%d", len(runsBefore), len(runsAfter))
}

func TestWatchTimeoutFailsFastDeduplicatesAndRecoversOnSchedule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "unexpected llm call"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s := New(h)
	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	ws := h.Config().Bots[0].Workspace
	flagFile := filepath.Join(ws, "hang.flag")
	tbMust(t, os.WriteFile(flagFile, []byte("1"), 0o644))
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "hang-watch",
		Name:            "Hang Watch",
		EveryMinutes:    5,
		WatchCommand:    `if [ -f hang.flag ]; then sleep 10; fi`,
		WatchTimeoutSec: 1,
		Prompt:          "Investigate hang.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	tbMust(t, err)

	// Tick 1: watch times out -> fail fast with 0 LLM calls, record error.
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, err == nil || run == nil || run.Status != "error", "expected error run on scheduled watch timeout, got run=%+v err=%v", run, err)
	tbFailIf(t, fh.callCount() != 0, "expected 0 LLM calls on scheduled watch timeout, got %d", fh.callCount())
	tbFailIf(t, !strings.Contains(run.Error, "watch probe failed (exit 124)"), "unexpected error: %q", run.Error)

	// Tick 2: identical repeated timeout -> deduplicated, still 0 LLM calls.
	now = now.Add(5 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run != nil || fh.callCount() != 0, "expected repeated identical timeout to deduplicate with 0 LLM calls, got run=%+v err=%v calls=%d", run, err, fh.callCount())

	// Tick 3: network recovers -> empty output exit 0 clears error with 0 LLM calls.
	tbMust(t, os.Remove(flagFile))
	now = now.Add(5 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "silent" || fh.callCount() != 0, "expected silent recovery after timeout clears, got run=%+v err=%v calls=%d", run, err, fh.callCount())
	wsState, ok := store.GetRoutineWatchState("ops", "hang-watch")
	tbFailIf(t, !ok || wsState.LastExitCode != 0, "expected watch state exit=0 after recovery, got ok=%v state=%+v", ok, wsState)
	if sts, stErr := h.Status("ops"); stErr != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after timeout recovery, got %+v err=%v", sts, stErr)
	}
}
