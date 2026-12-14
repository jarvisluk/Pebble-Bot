package scheduler

import (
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

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type controllableRoutineHarness struct {
	mu            sync.Mutex
	reply         string
	failEphemeral error
	failMain      error
	blockCh       chan struct{}
	started       chan struct{}
	calls         []harness.RunOptions
}

func (f *controllableRoutineHarness) Kind() string                             { return "rtctrl" }
func (f *controllableRoutineHarness) Label() string                            { return "RTCtrl" }
func (f *controllableRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *controllableRoutineHarness) Close()                                   {}

func (f *controllableRoutineHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	reply := f.reply
	failEph := f.failEphemeral
	failMain := f.failMain
	block := f.blockCh
	started := f.started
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
		sid = "main_1"
		reply = "main-ack:" + opts.Prompt
	}
	return &harness.TurnResult{
		BotID:      opts.Bot.ID,
		SessionID:  sid,
		Text:       reply,
		DurationMs: 10,
		Usage:      harness.Usage{CostUSD: 0.001, InputTokens: 50, OutputTokens: 10},
	}, nil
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
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfgPath := ""
	if withConfigFile {
		cfgDir := filepath.Join(tmp, "config")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		cfgPath = filepath.Join(cfgDir, "bots.json")
		if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops","harness":"rtctrl"}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: ws, Harness: "rtctrl", Env: env},
		},
	}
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
	s := New(h)

	ws := h.Config().Bots[0].Workspace
	probeFile := filepath.Join(ws, "probe.txt")
	modeFile := filepath.Join(ws, "mode.txt")
	watchCmd := `mode=$(cat mode.txt 2>/dev/null || echo ok); if [ "$mode" = "err" ]; then echo "disk fail stderr" >&2; cat probe.txt 2>/dev/null; exit 2; fi; cat probe.txt 2>/dev/null || true`

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "disk-watch",
		Name:            "Disk Watch",
		EveryMinutes:    5,
		WatchCommand:    watchCmd,
		WatchTimeoutSec: 10,
		Prompt:          "Investigate probe output.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	slot := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

	if err := os.WriteFile(probeFile, []byte("   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(0), "interval")
	if err != nil || run != nil {
		t.Fatalf("expected zero-token skip on empty stdout, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 0 {
		t.Fatalf("expected 0 LLM calls on empty watch stdout, got %d", fh.callCount())
	}
	wsState, ok := store.GetRoutineWatchState("ops", "disk-watch")
	if !ok || wsState.LastHash != sha256Hex("") || wsState.LastExitCode != 0 || wsState.LastCheckedAt == "" || wsState.LastTriggeredAt != "" {
		t.Fatalf("unexpected watch state after empty skip: ok=%v state=%+v", ok, wsState)
	}
	if runs, _ := store.ListRoutineRuns("ops", "disk-watch", 10); len(runs) != 0 {
		t.Fatalf("expected 0 routine runs on zero-token skip, got %d", len(runs))
	}

	if err := os.WriteFile(probeFile, []byte("ALERT: /var 95%"), 0o644); err != nil {
		t.Fatal(err)
	}
	fh.mu.Lock()
	fh.failEphemeral = errors.New("llm upstream 503")
	fh.mu.Unlock()
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(5), "interval")
	if err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected error run on transient LLM failure, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Output]\nALERT: /var 95%") {
		t.Fatalf("expected watch probe output in prompt, got:\n%s", fh.lastCall().Prompt)
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	if wsState.LastHash != sha256Hex("") {
		t.Fatalf("transient LLM failure must preserve previous hash, got %q", wsState.LastHash)
	}

	fh.mu.Lock()
	fh.failEphemeral = nil
	fh.mu.Unlock()
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(10), "interval")
	if err != nil || run == nil || run.Status != "ok" {
		t.Fatalf("expected retry run to succeed, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 2 {
		t.Fatalf("expected 2 LLM calls after recovery retry, got %d", fh.callCount())
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	if wsState.LastHash != sha256Hex("ALERT: /var 95%") || wsState.LastExitCode != 0 || wsState.LastTriggeredAt == "" {
		t.Fatalf("expected committed watch hash after successful LLM run, got %+v", wsState)
	}

	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(15), "interval")
	if err != nil || run != nil {
		t.Fatalf("expected zero-token skip on unchanged output, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 2 {
		t.Fatalf("expected LLM call count unchanged (2), got %d", fh.callCount())
	}

	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	if err != nil || run == nil || run.Status != "silent" || run.Trigger != "manual" {
		t.Fatalf("manual RunNow on unchanged output should skip LLM silently, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 2 {
		t.Fatalf("expected manual RunNow on unchanged watch output to make 0 LLM calls (stay 2), got %d", fh.callCount())
	}

	if err := os.WriteFile(probeFile, []byte("ALERT: /var 98%"), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	if err != nil || run == nil || run.Status != "ok" {
		t.Fatalf("manual RunNow on changed output failed: run=%+v err=%v", run, err)
	}
	if fh.callCount() != 3 {
		t.Fatalf("expected manual RunNow on changed watch output to wake LLM (3 calls), got %d", fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Output]\nALERT: /var 98%") {
		t.Fatalf("expected manual RunNow prompt to include changed probe output, got:\n%s", fh.lastCall().Prompt)
	}

	if err := os.WriteFile(probeFile, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(20), "interval")
	if err != nil || run != nil || fh.callCount() != 3 {
		t.Fatalf("expected zero-token skip on cleared output, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if err := os.WriteFile(probeFile, []byte("ALERT: /var 95%"), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(25), "interval")
	if err != nil || run == nil || run.Status != "ok" || fh.callCount() != 4 {
		t.Fatalf("expected re-appearing alert to wake LLM again, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}

	if err := os.WriteFile(modeFile, []byte("err"), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(30), "interval")
	if err != nil || run == nil || run.Status != "ok" || fh.callCount() != 5 {
		t.Fatalf("expected non-zero watch error to wake LLM, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Error (exit=2)]\ndisk fail stderr\nALERT: /var 95%") {
		t.Fatalf("expected Watch Probe Error in prompt, got:\n%s", fh.lastCall().Prompt)
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	if wsState.LastExitCode != 2 {
		t.Fatalf("expected LastExitCode=2, got %+v", wsState)
	}
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", slot(35), "interval")
	if err != nil || run != nil || fh.callCount() != 5 {
		t.Fatalf("expected unchanged watch error to skip, run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	if err == nil || run == nil || run.Status != "error" || run.Trigger != "manual" || fh.callCount() != 5 {
		t.Fatalf("expected manual RunNow on unchanged watch error to report error without calling LLM (calls=5), run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	if !strings.Contains(run.Error, "watch probe failed (exit 2)") {
		t.Fatalf("expected manual watch error detail, got %q", run.Error)
	}

	if err := os.WriteFile(modeFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(probeFile, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err = s.RunNow(context.Background(), "ops", "disk-watch")
	if err != nil || run == nil || run.Status != "silent" || run.Trigger != "manual" || fh.callCount() != 5 {
		t.Fatalf("expected manual RunNow with empty probe to skip LLM silently (calls=5), run=%+v err=%v calls=%d", run, err, fh.callCount())
	}
	wsState, _ = store.GetRoutineWatchState("ops", "disk-watch")
	if wsState.LastExitCode != 0 || wsState.LastHash != sha256Hex("") {
		t.Fatalf("expected manual RunNow empty probe to reset watch state to clean exit=0, got %+v", wsState)
	}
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
	s := New(h)

	envSched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "env-watch",
		Name:         "Env Watch",
		EveryMinutes: 5,
		WatchCommand: `printf "bot=%s url=%s custom=%s tok=%s legacy=%s hook=%s alias=%s pwd=%s" "$PEBBLE_BOT_ID" "$PEBBLE_URL" "$CUSTOM_BOT_VAR" "$PEBBLE_API_TOKEN" "$BOT_HUB_API_TOKEN" "$PEBBLE_WEBHOOK_SECRET" "$CUSTOM_MASTER_ALIAS" "$(pwd)"`,
		Prompt:       "check env",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunNow(context.Background(), "ops", envSched.ID); err != nil {
		t.Fatalf("RunNow env-watch failed: %v", err)
	}
	prompt := fh.lastCall().Prompt
	if !strings.Contains(prompt, "bot=ops url=http://127.0.0.1:3789 custom=hello-bot tok="+hub.ScopedTokenPrefix) {
		t.Fatalf("expected bot-scoped PEBBLE_API_TOKEN in watch env output:\n%s", prompt)
	}
	if !strings.Contains(prompt, " legacy= hook= alias=") {
		t.Fatalf("unexpected leaked env vars in watch output:\n%s", prompt)
	}
	if _, rest, ok := strings.Cut(prompt, "tok="); ok {
		tok := strings.Fields(rest)[0]
		if _, alive := h.LookupScopedToken(tok); alive {
			t.Fatalf("expected watch probe scoped token %q to be revoked after probe", tok)
		}
	}
	if strings.Contains(prompt, "leaked-") || strings.Contains(prompt, "cfg-master-token") {
		t.Fatalf("master token leaked into watch command prompt:\n%s", prompt)
	}

	toSched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "timeout-watch",
		Name:            "Timeout Watch",
		EveryMinutes:    5,
		WatchCommand:    "sleep 10",
		WatchTimeoutSec: 1,
		Prompt:          "check timeout",
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := s.RunNow(context.Background(), "ops", toSched.ID); err != nil {
		t.Fatalf("RunNow timeout-watch failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("watch timeout took too long: %v", elapsed)
	}
	if !strings.Contains(fh.lastCall().Prompt, "[Watch Probe Error (exit=124)]") || !strings.Contains(fh.lastCall().Prompt, "timed out after 1s") {
		t.Fatalf("expected timeout error in prompt, got:\n%s", fh.lastCall().Prompt)
	}

	big := strings.Repeat("a", maxWatchPromptBytes+4096)
	trunc := truncateWatchOutput(big, maxWatchPromptBytes)
	if len(trunc) > maxWatchPromptBytes+32 || !strings.HasSuffix(trunc, "... (truncated)") {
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

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:       "once-catchup",
		Name:     "Once Catchup",
		RunAt:    "2026-12-13T02:30:00Z",
		Timezone: "UTC",
		Prompt:   "send reminder",
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, _ := h.ListRoutines("ops")
		if len(list) == 1 && !list[0].IsEnabled() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	list, _ := h.ListRoutines("ops")
	if len(list) != 1 || list[0].IsEnabled() {
		t.Fatalf("expected one-shot routine auto-disabled after ok run, got %+v", list)
	}
	if fh.callCount() != 1 {
		t.Fatalf("expected exactly 1 LLM call for one-shot routine, got %d", fh.callCount())
	}
	diskRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diskRaw), `"enabled": false`) {
		t.Fatalf("expected enabled:false persisted to bots.json:\n%s", diskRaw)
	}

	en := true
	if _, err := h.UpdateRoutine("ops", "once-catchup", hub.RoutinePatch{Enabled: &en}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if fh.callCount() != 1 {
		t.Fatalf("completed one-shot routine must not re-fire after restart, got %d calls", fh.callCount())
	}
	list, _ = h.ListRoutines("ops")
	if list[0].IsEnabled() {
		t.Fatalf("expected already-completed one-shot routine re-disabled on Sync, got %+v", list[0])
	}

	fh.mu.Lock()
	fh.reply = "NO_REPLY"
	fh.mu.Unlock()
	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "once-silent",
		Name:   "Once Silent",
		RunAt:  "2026-12-13T02:45:00Z",
		Prompt: "quiet check",
	}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, _ := h.ListRoutines("ops")
		var disabled bool
		for _, r := range list {
			if r.ID == "once-silent" && !r.IsEnabled() {
				disabled = true
			}
		}
		if disabled {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	runs, _ := store.ListRoutineRuns("ops", "once-silent", 5)
	if len(runs) != 1 || runs[0].Status != "silent" {
		t.Fatalf("expected 1 silent run for once-silent, got %+v", runs)
	}
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		if r.ID == "once-silent" && r.IsEnabled() {
			t.Fatalf("expected silent one-shot routine to auto-disable, got %+v", r)
		}
	}

	fh.mu.Lock()
	fh.failEphemeral = errors.New("boom")
	fh.reply = "ok"
	fh.mu.Unlock()
	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "once-fail",
		Name:   "Once Fail",
		RunAt:  "2026-12-13T02:50:00Z",
		Prompt: "will fail first",
	}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := store.ListRoutineRuns("ops", "once-fail", 5)
		if len(runs) >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	runs, _ = store.ListRoutineRuns("ops", "once-fail", 5)
	if len(runs) != 1 || runs[0].Status != "error" || runs[0].SlotKey != "" {
		t.Fatalf("expected error run without poisoned slotKey, got %+v", runs)
	}
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		if r.ID == "once-fail" && !r.IsEnabled() {
			t.Fatalf("failed one-shot routine must remain enabled, got %+v", r)
		}
	}

	fh.mu.Lock()
	fh.failEphemeral = nil
	fh.reply = "manual test ok"
	fh.mu.Unlock()
	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "once-future",
		Name:   "Once Future",
		RunAt:  "2026-12-14T09:00:00Z",
		Prompt: "future reminder",
	}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status("ops")["once-future"]; st.NextRunAt != "2026-12-14T09:00:00Z" {
		t.Fatalf("expected NextRunAt=2026-12-14T09:00:00Z, got %+v", st)
	}
	if _, err := s.RunNow(ctx, "ops", "once-future"); err != nil {
		t.Fatalf("manual RunNow on future one-shot failed: %v", err)
	}
	list, _ = h.ListRoutines("ops")
	for _, r := range list {
		if r.ID == "once-future" && !r.IsEnabled() {
			t.Fatalf("manual RunNow must NOT auto-disable future one-shot routine, got %+v", r)
		}
	}
}

func TestScheduleTimezoneDailyCronAndRunAt(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{reply: "ok"}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)

	shLoc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 12, 0, 30, 0, 0, time.UTC)

	dailySpec := config.ScheduleConfig{
		ID:       "sh-daily",
		Name:     "Shanghai Daily",
		DailyAt:  "09:00",
		Timezone: "Asia/Shanghai",
		Prompt:   "morning",
	}
	_, dailyNext, _, _, _ := s.computeNext("ops", dailySpec, now)
	wantDaily := time.Date(2026, 12, 12, 9, 0, 0, 0, shLoc)
	if !dailyNext.Equal(wantDaily) {
		t.Fatalf("DailyAt in Asia/Shanghai = %v (UTC %v), want %v (UTC %v)", dailyNext, dailyNext.UTC(), wantDaily, wantDaily.UTC())
	}

	if _, err := store.RecordRoutineRun(state.RoutineRun{
		BotID:     "ops",
		RoutineID: "sh-daily",
		Trigger:   "schedule",
		Status:    "ok",
		StartedAt: "2026-12-12T00:15:00Z",
		SlotKey:   "ops:sh-daily:daily:2026-12-12T00:15",
	}); err != nil {
		t.Fatal(err)
	}
	_, dailyNext2, _, _, _ := s.computeNext("ops", dailySpec, now)
	wantTomorrow := time.Date(2026, 12, 13, 9, 0, 0, 0, shLoc)
	if !dailyNext2.Equal(wantTomorrow) {
		t.Fatalf("DailyAt after today's run in Asia/Shanghai = %v, want %v", dailyNext2, wantTomorrow)
	}

	cronSpec := config.ScheduleConfig{
		ID:       "ny-cron",
		Name:     "NY Cron",
		Cron:     "0 20 * * *",
		Timezone: "America/New_York",
		Prompt:   "evening",
	}
	_, _, cronNext, _, _ := s.computeNext("ops", cronSpec, now)
	wantCron := time.Date(2026, 12, 11, 20, 0, 0, 0, nyLoc)
	if !cronNext.Equal(wantCron) {
		t.Fatalf("Cron in America/New_York = %v (UTC %v), want %v (UTC %v)", cronNext, cronNext.UTC(), wantCron, wantCron.UTC())
	}

	onceSpec := config.ScheduleConfig{
		ID:       "sh-once",
		Name:     "SH Once",
		RunAt:    "2026-12-13 02:30",
		Timezone: "Asia/Shanghai",
		Prompt:   "once",
	}
	_, _, _, onceNext, _ := s.computeNext("ops", onceSpec, now)
	wantOnce := time.Date(2026, 12, 13, 2, 30, 0, 0, shLoc)
	if !onceNext.Equal(wantOnce) {
		t.Fatalf("RunAt in Asia/Shanghai = %v (UTC %v), want %v (UTC %v)", onceNext, onceNext.UTC(), wantOnce, wantOnce.UTC())
	}
}

func TestSchedulerSyncDoesNotCancelInFlightRun(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{
		reply:   "finished cleanly",
		blockCh: make(chan struct{}),
		started: make(chan struct{}),
	}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "inflight",
		Name:   "In-Flight Routine",
		Cron:   "@every 1s",
		Prompt: "initial prompt",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-fh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for scheduled routine to start")
	}

	if _, err := h.UpdateRoutine("ops", "inflight", hub.RoutinePatch{
		Prompt: strPtr("updated prompt while running"),
		Cron:   strPtr("@every 1h"),
	}); err != nil {
		t.Fatalf("UpdateRoutine failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)
	close(fh.blockCh)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := store.ListRoutineRuns("ops", "inflight", 5)
		if len(runs) >= 1 {
			if runs[0].Status != "ok" || runs[0].Output != "finished cleanly" {
				t.Fatalf("expected in-flight run to complete with status=ok after Sync(), got %+v", runs[0])
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for in-flight routine run to be recorded")
}

func TestNotifyDeliveryFallsBackToReceiptOnMainSendFailure(t *testing.T) {
	t.Parallel()
	fh := &controllableRoutineHarness{
		reply:    "CRITICAL: service down",
		failMain: errors.New("main session busy/unavailable"),
	}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "notify-job",
		Name:         "Notify Job",
		EveryMinutes: 10,
		Prompt:       "check service",
		MainDelivery: config.RoutineDeliveryNotify,
	}); err != nil {
		t.Fatal(err)
	}

	run, err := s.RunNow(context.Background(), "ops", "notify-job")
	if err != nil || run == nil {
		t.Fatalf("expected notify fallback run to succeed, got run=%+v err=%v", run, err)
	}
	if run.Status != "ok" || run.Delivery != config.RoutineDeliveryReceipt || run.InjectedAt != "" {
		t.Fatalf("expected fallback run delivery=receipt with empty injectedAt, got %+v", run)
	}

	pending, err := store.ListPendingReceipts("ops", 5)
	if err != nil || len(pending) != 1 || pending[0].ID != run.ID || pending[0].Output != "CRITICAL: service down" {
		t.Fatalf("expected 1 pending receipt after notify fallback, got %+v err=%v", pending, err)
	}

	msgs, err := h.Messages("ops", 10)
	if err != nil {
		t.Fatal(err)
	}
	foundReceipt := false
	for _, m := range msgs {
		if m.From == "routine:Notify Job" && m.Text == "CRITICAL: service down" {
			foundReceipt = true
			break
		}
	}
	if !foundReceipt {
		t.Fatalf("expected fallback receipt message on main timeline, got %+v", msgs)
	}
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

	bot := config.BotConfig{ID: "ops", Name: "Ops"}
	sched := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv.URL}
	run := state.RoutineRun{Trigger: "schedule", Output: "alert", DurationMs: 5, FinishedAt: "2026-12-12T00:00:00Z"}

	fastBackoffs := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	if err := postWebhookWithBackoffs(context.Background(), bot, sched, run, fastBackoffs); err != nil {
		t.Fatalf("expected webhook retry to succeed on 3rd attempt, got %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("expected 3 attempts, got %d", got)
	}

	var permAttempts atomic.Int32
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		permAttempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv500.Close()
	sched500 := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv500.URL}
	if err := postWebhookWithBackoffs(context.Background(), bot, sched500, run, fastBackoffs); err == nil {
		t.Fatal("expected error after 3 failed 502 attempts")
	}
	if got := permAttempts.Load(); got != 3 {
		t.Fatalf("expected bounded 3 attempts on persistent 502, got %d", got)
	}

	var badReqAttempts atomic.Int32
	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badReqAttempts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv400.Close()
	sched400 := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srv400.URL}
	if err := postWebhookWithBackoffs(context.Background(), bot, sched400, run, fastBackoffs); err == nil {
		t.Fatal("expected error on HTTP 400")
	}
	if got := badReqAttempts.Load(); got != 1 {
		t.Fatalf("expected fail-fast 1 attempt on HTTP 400, got %d", got)
	}

	var cancelAttempts atomic.Int32
	srvCancel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancelAttempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvCancel.Close()
	schedCancel := config.ScheduleConfig{ID: "hook", Name: "Hook", WebhookURL: srvCancel.URL}

	cctx, ccancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer ccancel()
	start := time.Now()
	err := postWebhookWithBackoffs(cctx, bot, schedCancel, run, []time.Duration{5 * time.Second, 5 * time.Second})
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline error during backoff, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("backoff did not respect context cancellation (took %v)", elapsed)
	}
	if got := cancelAttempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt before cancelled backoff, got %d", got)
	}

	_ = fmt.Sprintf("%d", len(defaultWebhookRetryBackoff))
	if len(defaultWebhookRetryBackoff) != 2 || defaultWebhookRetryBackoff[0] != time.Second || defaultWebhookRetryBackoff[1] != 3*time.Second {
		t.Fatalf("unexpected default webhook retry backoff: %v", defaultWebhookRetryBackoff)
	}
}

func TestWatchFailureBackoffChatErrorDedupAndRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()

	fh := &controllableRoutineHarness{
		reply:         "handled",
		failEphemeral: errors.New("acp initialize timeout"),
	}
	h, store, _ := newControllableTestHub(t, fh, nil, "", false)
	s := New(h)

	now := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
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
	if err := os.WriteFile(probeFile, []byte("ALERT: dns unreachable"), 0o644); err != nil {
		t.Fatal(err)
	}
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "dns-watch",
		Name:            "DNS Watch",
		EveryMinutes:    5,
		WatchCommand:    `cat probe.txt 2>/dev/null || true`,
		WatchTimeoutSec: 10,
		Prompt:          "Investigate alert.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	if err != nil {
		t.Fatal(err)
	}

	countErrorCards := func() []state.ChatMessage {
		msgs, err := h.Messages("ops", 50)
		if err != nil {
			t.Fatal(err)
		}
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
	if fh.callCount() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 1 || !strings.Contains(errs[0].Text, `Routine "DNS Watch" failed:`) || !strings.Contains(errs[0].Text, "acp initialize timeout") {
		t.Fatalf("expected 1 routine error card in chat, got %+v", errs)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1 after failure, got %+v err=%v", sts, err)
	}

	t5 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t5, "interval"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected failure #2 error run, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 2 {
		t.Fatalf("expected 2 LLM calls after confirmation retry, got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 1 {
		t.Fatalf("identical consecutive error must be deduplicated in chat, got %d cards", len(errs))
	}

	t10 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t10, "interval"); err != nil || run != nil {
		t.Fatalf("expected backoff skip at +10m, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 2 {
		t.Fatalf("expected 0 extra LLM calls during backoff, got %d", fh.callCount())
	}

	if run, err := s.RunNow(context.Background(), "ops", "dns-watch"); err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected manual RunNow to execute and fail, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 3 {
		t.Fatalf("expected manual RunNow to bypass backoff (3 calls), got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 2 {
		t.Fatalf("manual failure should post a fresh error card, got %d", len(errs))
	}

	if err := os.WriteFile(probeFile, []byte("ALERT: secondary endpoint down"), 0o644); err != nil {
		t.Fatal(err)
	}
	fh.mu.Lock()
	fh.failEphemeral = errors.New("acp auth rejected")
	fh.mu.Unlock()
	t15 := advance(5 * time.Minute)
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t15, "interval")
	if err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected new probe output to bypass backoff, got run=%+v err=%v", run, err)
	}
	if wantTS := t15.UTC().Format(state.FixedWidthUTCFormat); run.StartedAt != wantTS {
		t.Fatalf("expected error run StartedAt=%q (scheduler clock), got %q", wantTS, run.StartedAt)
	}
	if fh.callCount() != 4 {
		t.Fatalf("expected 4 LLM calls on new probe hash, got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 3 || !strings.Contains(errs[2].Text, "acp auth rejected") {
		t.Fatalf("expected new error message card in chat, got %+v", errs)
	}

	if err := os.WriteFile(probeFile, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	t20 := advance(5 * time.Minute)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t20, "interval"); err != nil || run == nil || run.Status != "silent" {
		t.Fatalf("expected watch recovery silent run, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 4 {
		t.Fatalf("expected 0 extra LLM calls on recovery, got %d", fh.callCount())
	}
	lastRun, ok := store.LatestRoutineRun("ops", "dns-watch")
	if !ok || lastRun.Status != "silent" {
		t.Fatalf("expected silent recovery run recorded after error -> empty watch, got ok=%v run=%+v", ok, lastRun)
	}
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
	s := New(h)

	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	advance := func(d time.Duration) time.Time {
		now = now.Add(d)
		return now
	}

	ws := h.Config().Bots[0].Workspace
	scriptPath := filepath.Join(ws, "scripts", "check_mail.sh")
	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "mail-watch",
		Name:            "Mail Watch",
		EveryMinutes:    10,
		WatchCommand:    scriptPath,
		WatchTimeoutSec: 10,
		Prompt:          "Notify on urgent emails, otherwise reply NO_REPLY.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	if err != nil {
		t.Fatal(err)
	}

	countErrorCards := func() []state.ChatMessage {
		msgs, _ := store.ListMessages("ops", 50)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "system" && m.From == "error" {
				out = append(out, m)
			}
		}
		return out
	}

	// 1. Missing script on scheduled tick: fails fast without waking LLM, records error run, posts chat error card.
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "interval")
	if err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected error run on missing watch script, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 0 {
		t.Fatalf("expected 0 LLM calls when watch script is missing, got %d", fh.callCount())
	}
	if !strings.Contains(run.Error, "watch probe failed") {
		t.Fatalf("expected watch probe failure detail in run.Error, got %q", run.Error)
	}
	wsState, ok := store.GetRoutineWatchState("ops", "mail-watch")
	if !ok || wsState.LastExitCode == 0 {
		t.Fatalf("expected non-zero watch LastExitCode, got ok=%v state=%+v", ok, wsState)
	}
	if errs := countErrorCards(); len(errs) != 1 || !strings.Contains(errs[0].Text, `Routine "Mail Watch" failed:`) {
		t.Fatalf("expected 1 chat error card for missing watch script, got %+v", errs)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 1 {
		t.Fatalf("expected RoutineErrorCount=1, got %+v err=%v", sts, err)
	}

	// 2. Repeated scheduled tick with identical missing-script error deduplicates run & chat card.
	t10 := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t10, "interval")
	if err != nil || run != nil {
		t.Fatalf("expected unchanged missing-script error to deduplicate on schedule tick, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 0 {
		t.Fatalf("expected 0 LLM calls on repeated missing script, got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 1 {
		t.Fatalf("expected deduplicated chat error card count=1, got %d", len(errs))
	}

	// 3. Manual RunNow on missing script must STILL return error (never silent) and post fresh error card.
	run, err = s.RunNow(context.Background(), "ops", "mail-watch")
	if err == nil || run == nil || run.Status != "error" || run.Trigger != "manual" {
		t.Fatalf("expected manual RunNow on missing script to fail with error, got run=%+v err=%v", run, err)
	}
	if fh.callCount() != 0 {
		t.Fatalf("expected 0 LLM calls on manual RunNow with missing script, got %d", fh.callCount())
	}
	if errs := countErrorCards(); len(errs) != 2 {
		t.Fatalf("expected manual RunNow failure to post fresh error card (count=2), got %d", len(errs))
	}

	// 4. Restoring the script clears error state cleanly on next tick.
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t20 := advance(10 * time.Minute)
	run, err = s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t20, "interval")
	if err != nil || run == nil || run.Status != "silent" {
		t.Fatalf("expected silent recovery run after script restored, got run=%+v err=%v", run, err)
	}
	if sts, err := h.Status("ops"); err != nil || len(sts) != 1 || sts[0].RoutineErrorCount != 0 {
		t.Fatalf("expected RoutineErrorCount=0 after recovery, got %+v err=%v", sts, err)
	}

	// 5. Interpreter missing-file error (e.g. python3 exit 2 "can't open file ... No such file or directory") also fails fast.
	interpSched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "py-mail-watch",
		Name:            "Python Mail Watch",
		EveryMinutes:    10,
		WatchCommand:    `echo "python3: can't open file '/tmp/missing_mail.py': [Errno 2] No such file or directory" >&2; exit 2`,
		WatchTimeoutSec: 10,
		Prompt:          "Check mail.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err = s.executeWithSlotKind(context.Background(), "ops", interpSched, "schedule", "", advance(10*time.Minute), "interval")
	if err == nil || run == nil || run.Status != "error" || fh.callCount() != 0 {
		t.Fatalf("expected interpreter missing-script error to fail fast with 0 LLM calls, got run=%+v err=%v calls=%d", run, err, fh.callCount())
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

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:              "api-watch",
		Name:            "API Watch",
		EveryMinutes:    10,
		WatchCommand:    `echo "upstream returned 500" >&2; exit 2`,
		WatchTimeoutSec: 10,
		Prompt:          "Only reply if urgent, otherwise NO_REPLY.",
		MainDelivery:    config.RoutineDeliveryReceipt,
	})
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0, "interval")
	if err == nil || run == nil || run.Status != "error" {
		t.Fatalf("expected non-zero watch error not to be swallowed as silent, got run=%+v err=%v", run, err)
	}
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
	if errCards != 1 {
		t.Fatalf("expected 1 chat error card when LLM replied NO_REPLY to failing watch probe, got %d", errCards)
	}
}

func TestWatchSyntaxAndImportErrorsFailFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh commands")
	}
	t.Parallel()

	cases := []struct {
		id     string
		stderr string
	}{
		{id: "py-syntax", stderr: `SyntaxError: invalid syntax`},
		{id: "py-import", stderr: `ModuleNotFoundError: No module named 'httpx'`},
		{id: "sh-syntax", stderr: `sh: 1: Syntax error: unexpected end of file`},
	}

	fh := &controllableRoutineHarness{reply: "looks fine"}
	h, store, _ := newControllableTestHub(t, fh, nil, "master-secret", false)
	s := New(h)
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	for i, tc := range cases {
		sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
			ID:              tc.id,
			Name:            "Watch " + tc.id,
			EveryMinutes:    10,
			WatchCommand:    fmt.Sprintf(`printf '%%s\n' %q >&2; exit 1`, tc.stderr),
			WatchTimeoutSec: 10,
			Prompt:          "Handle watch output.",
			MainDelivery:    config.RoutineDeliveryReceipt,
		})
		if err != nil {
			t.Fatal(err)
		}
		run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(time.Duration(i)*time.Minute), "interval")
		if err == nil || run == nil || run.Status != "error" || fh.callCount() != 0 {
			t.Fatalf("%s: expected fail-fast error with 0 LLM calls, got run=%+v err=%v calls=%d", tc.id, run, err, fh.callCount())
		}
		if !strings.Contains(run.Error, tc.stderr) {
			t.Fatalf("%s: expected stderr in run.Error, got %q", tc.id, run.Error)
		}
	}

	msgs, _ := store.ListMessages("ops", 20)
	errCards := 0
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" {
			errCards++
		}
	}
	if errCards != len(cases) {
		t.Fatalf("expected %d chat error cards, got %d", len(cases), errCards)
	}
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

	sched, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "webhook-report",
		Name:         "Webhook Report",
		EveryMinutes: 10,
		Prompt:       "Generate report.",
		MainDelivery: config.RoutineDeliveryReceipt,
		WebhookURL:   srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0, "interval"); err != nil || run == nil || run.Status != "ok" {
		t.Fatalf("expected routine run itself to succeed even when webhook fails, got run=%+v err=%v", run, err)
	}
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", t0.Add(10*time.Minute), "interval"); err != nil || run == nil || run.Status != "ok" {
		t.Fatalf("expected second run to succeed, got run=%+v err=%v", run, err)
	}

	msgs, _ := store.ListMessages("ops", 20)
	errCards := 0
	for _, m := range msgs {
		if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, "webhook delivery failed:") {
			errCards++
		}
	}
	if errCards != 1 {
		t.Fatalf("expected 1 deduplicated chat error card for repeated webhook failure, got %d", errCards)
	}
}

