package scheduler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

type fakeRoutineHarness struct {
	mu      sync.Mutex
	reply   string
	blockCh chan struct{}
	started chan struct{}
	calls   []harness.RunOptions
}

func (f *fakeRoutineHarness) Kind() string                             { return "rtfake" }
func (f *fakeRoutineHarness) Label() string                            { return "RTFake" }
func (f *fakeRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeRoutineHarness) Close()                                   {}

func (f *fakeRoutineHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	reply := f.reply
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
	if !opts.Ephemeral {
		reply = "main-ack:" + opts.Prompt
	}
	sid := "eph"
	if !opts.Ephemeral {
		sid = "main_1"
	}
	return &harness.TurnResult{
		BotID:      opts.Bot.ID,
		SessionID:  sid,
		Text:       reply,
		DurationMs: 12,
		Usage:      harness.Usage{CostUSD: 0.002, InputTokens: 100, OutputTokens: 20},
	}, nil
}

func newTestSchedulerHub(t *testing.T, fh *fakeRoutineHarness) (*hub.Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "rtfake"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, store
}

func TestSchedulerSilentReceiptNotifyNoneAndOverlap(t *testing.T) {
	t.Parallel()
	fh := &fakeRoutineHarness{reply: "`NO_REPLY`"}
	h, store := newTestSchedulerHub(t, fh)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	enabled := true
	r1, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "disk",
		Name:         "Disk Check",
		EveryMinutes: 30,
		Prompt:       "check df",
		MainDelivery: "receipt",
		Enabled:      &enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	stMap := s.Status("ops")
	if stMap[r1.ID].NextRunAt == "" {
		t.Fatalf("expected armed job with NextRunAt after CreateRoutine, got %+v", stMap)
	}

	res, err := s.RunNow(ctx, "ops", "disk")
	if err != nil || res.Status != "silent" {
		t.Fatalf("expected silent run, got %+v err=%v", res, err)
	}
	if msgs, _ := h.Messages("ops", 10); len(msgs) != 0 {
		t.Fatalf("expected 0 timeline messages for NO_REPLY, got %+v", msgs)
	}

	fh.mu.Lock()
	fh.reply = "告警：根分区 92%"
	fh.mu.Unlock()
	res, err = s.RunNow(ctx, "ops", "disk")
	if err != nil || res.Status != "ok" {
		t.Fatalf("expected ok run, got %+v err=%v", res, err)
	}
	msgs, _ := h.Messages("ops", 10)
	if len(msgs) != 1 || msgs[0].From != "routine:Disk Check" {
		t.Fatalf("expected timeline receipt message, got %+v", msgs)
	}
	if _, ok := store.Get("ops"); ok {
		t.Fatal("receipt delivery must not start or wake main session")
	}
	pending, _ := store.ListPendingReceipts("ops", 5)
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending receipt, got %d", len(pending))
	}

	if _, err := h.UpdateRoutine("ops", "disk", hub.RoutinePatch{
		MainDelivery: strPtr("notify"),
	}); err != nil {
		t.Fatal(err)
	}
	res, err = s.RunNow(ctx, "ops", "disk")
	if err != nil || res.Status != "ok" {
		t.Fatalf("notify run failed: %+v err=%v", res, err)
	}
	if rec, ok := store.Get("ops"); !ok || rec.TurnCount != 1 {
		t.Fatalf("expected main session to receive 1 turn for notify delivery, got %+v ok=%v", rec, ok)
	}

	if _, err := h.UpdateRoutine("ops", "disk", hub.RoutinePatch{
		MainDelivery: strPtr("none"),
	}); err != nil {
		t.Fatal(err)
	}
	msgsBefore, _ := h.Messages("ops", 50)
	if _, err := s.RunNow(ctx, "ops", "disk"); err != nil {
		t.Fatal(err)
	}
	msgsAfter, _ := h.Messages("ops", 50)
	if len(msgsAfter) != len(msgsBefore) {
		t.Fatalf("none delivery should not write main timeline: before=%d after=%d", len(msgsBefore), len(msgsAfter))
	}

	fh.mu.Lock()
	fh.blockCh = make(chan struct{})
	fh.started = make(chan struct{})
	fh.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := s.RunNow(ctx, "ops", "disk")
		done <- err
	}()
	<-fh.started

	if _, err := s.RunNow(ctx, "ops", "disk"); err != ErrRoutineAlreadyRunning {
		t.Fatalf("expected ErrRoutineAlreadyRunning on concurrent trigger, got %v", err)
	}
	if !s.Status("ops")["disk"].Running {
		t.Fatal("expected Running=true while executing")
	}
	close(fh.blockCh)
	if err := <-done; err != nil {
		t.Fatalf("blocked run failed: %v", err)
	}

	dis := false
	if _, err := h.UpdateRoutine("ops", "disk", hub.RoutinePatch{Enabled: &dis}); err != nil {
		t.Fatal(err)
	}
	if s.Status("ops")["disk"].NextRunAt != "" {
		t.Fatalf("disabled routine should not have NextRunAt: %+v", s.Status("ops")["disk"])
	}
	if err := h.DeleteRoutine("ops", "disk"); err != nil {
		t.Fatal(err)
	}
	if len(s.Status("ops")) != 0 {
		t.Fatalf("expected 0 statuses after delete, got %+v", s.Status("ops"))
	}
}

func TestNextDailyTimeAndDuplicateProtection(t *testing.T) {
	t.Parallel()
	loc := time.Local
	now := time.Date(2026, 11, 21, 9, 0, 15, 0, loc)
	if got := nextDailyTime(now, "09:00", false); !got.Equal(now) {
		t.Fatalf("expected immediate fire in 09:00 minute when ranToday=false, got %v", got)
	}
	wantTomorrow := time.Date(2026, 11, 22, 9, 0, 0, 0, loc)
	if got := nextDailyTime(now, "09:00", true); !got.Equal(wantTomorrow) {
		t.Fatalf("expected tomorrow 09:00 when ranToday=true, got %v", got)
	}
	morning := time.Date(2026, 11, 21, 8, 30, 0, 0, loc)
	wantToday := time.Date(2026, 11, 21, 9, 0, 0, 0, loc)
	if got := nextDailyTime(morning, "09:00", false); !got.Equal(wantToday) {
		t.Fatalf("expected today 09:00, got %v", got)
	}
}

func strPtr(s string) *string { return &s }

var _ = atomic.Bool{}

func TestSchedulerCronSecondsAndWebhooks(t *testing.T) {
	t.Parallel()
	var received []map[string]any
	var recMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		recMu.Lock()
		received = append(received, body)
		recMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	fh := &fakeRoutineHarness{reply: "NO_REPLY"}
	h, _ := newTestSchedulerHub(t, fh)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:             "hook-job",
		Name:           "Hook Job",
		WebhookTrigger: true,
		WebhookURL:     srv.URL,
		Prompt:         "handle event",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := s.TriggerWebhook(ctx, "ops", "hook-job", `{"ok":true}`)
	if err != nil || res.Status != "silent" {
		t.Fatalf("expected silent webhook run, got %+v err=%v", res, err)
	}
	recMu.Lock()
	if len(received) != 0 {
		t.Fatalf("expected 0 outbound webhooks on NO_REPLY, got %d", len(received))
	}
	recMu.Unlock()

	fh.mu.Lock()
	fh.reply = "alert handled"
	fh.mu.Unlock()
	res, err = s.TriggerWebhook(ctx, "ops", "hook-job", `{"event":"deploy"}`)
	if err != nil || res.Status != "ok" {
		t.Fatalf("expected ok webhook run, got %+v err=%v", res, err)
	}
	fh.mu.Lock()
	lastCall := fh.calls[len(fh.calls)-1]
	fh.mu.Unlock()
	if !strings.Contains(lastCall.Prompt, "[Webhook Payload]") || !strings.Contains(lastCall.Prompt, `{"event":"deploy"}`) {
		t.Fatalf("expected webhook payload in prompt, got:\n%s", lastCall.Prompt)
	}
	recMu.Lock()
	if len(received) != 1 || received[0]["event"] != "routine.completed" || received[0]["output"] != "alert handled" {
		t.Fatalf("unexpected outbound webhook payload: %+v", received)
	}
	recMu.Unlock()

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "sec-cron",
		Name:   "Sec Cron",
		Cron:   "@every 1s",
		Prompt: "ping",
	}); err != nil {
		t.Fatal(err)
	}
	st := s.Status("ops")["sec-cron"]
	if st.NextRunAt == "" {
		t.Fatalf("expected NextRunAt for second-level cron, got %+v", st)
	}
}

func TestRoutinePermissionModeForwarding(t *testing.T) {
	t.Parallel()
	fh := &fakeRoutineHarness{reply: "checked"}
	h, _ := newTestSchedulerHub(t, fh)
	s := New(h)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:             "ro-check",
		Name:           "RO Check",
		Cron:           "@every 1h",
		PermissionMode: config.PermissionModePlan,
		Prompt:         "audit logs",
	}); err != nil {
		t.Fatal(err)
	}

	res, err := s.RunNow(ctx, "ops", "ro-check")
	if err != nil || res.Status != "ok" {
		t.Fatalf("RunNow failed: res=%+v err=%v", res, err)
	}
	fh.mu.Lock()
	defer fh.mu.Unlock()
	if len(fh.calls) == 0 {
		t.Fatal("expected harness call")
	}
	last := fh.calls[len(fh.calls)-1]
	if last.PermissionMode != config.PermissionModePlan || last.Bot.EffectivePermissionMode() != config.PermissionModePlan {
		t.Fatalf("expected routine permissionMode=plan, got opts=%q bot=%q", last.PermissionMode, last.Bot.EffectivePermissionMode())
	}
	if last.OnPermission != nil {
		t.Fatal("expected unattended routine to have OnPermission == nil")
	}

	tasks, err := h.ListTasks("ops", state.TaskListFilter{Kind: state.TaskKindRoutine})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 routine BotTask, got %+v err=%v", tasks, err)
	}
	if tasks[0].ID != res.ID || tasks[0].RoutineID != "ro-check" || tasks[0].Status != state.TaskStatusCompleted {
		t.Fatalf("unexpected routine BotTask: %+v (run=%+v)", tasks[0], res)
	}
}

type namedRoutineHarness struct {
	kind  string
	reply string
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (n *namedRoutineHarness) Kind() string                             { return n.kind }
func (n *namedRoutineHarness) Label() string                            { return n.kind }
func (n *namedRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (n *namedRoutineHarness) Close()                                   {}
func (n *namedRoutineHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	n.mu.Lock()
	n.calls = append(n.calls, opts)
	reply := n.reply
	n.mu.Unlock()
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "eph_" + n.kind,
		Text:      reply,
	}, nil
}

func TestRoutineHarnessAndModelOverrideExecution(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	primary := &namedRoutineHarness{kind: "rtfake", reply: "primary ok"}
	alt := &namedRoutineHarness{kind: "rtalt", reply: "alt ok"}
	bare := &namedRoutineHarness{kind: "rtbare", reply: "bare ok"}
	reg := harness.NewRegistry()
	reg.Register(primary)
	reg.Register(alt)
	reg.Register(bare)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		DefaultModels: map[string]string{
			"rtfake": "rtfake-def",
			"rtalt":  "rtalt-def",
		},
		Bots: []config.BotConfig{
			{
				ID:             "ops",
				Name:           "Ops",
				Workspace:      filepath.Join(tmp, "workspaces", "ops"),
				Harness:        "rtfake",
				Model:          "rtfake-opus",
				ModelInherited: false,
			},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	s := New(h)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "alt-custom",
		Name:         "Alt Custom",
		EveryMinutes: 15,
		Harness:      "rtalt",
		Model:        "rtalt-fast",
		Prompt:       "run custom",
	}); err != nil {
		t.Fatal(err)
	}
	resCustom, err := s.RunNow(ctx, "ops", "alt-custom")
	if err != nil || resCustom.Status != "ok" {
		t.Fatalf("RunNow alt-custom failed: res=%+v err=%v", resCustom, err)
	}
	if resCustom.Harness != "rtalt" || resCustom.Model != "rtalt-fast" {
		t.Fatalf("expected run harness=rtalt model=rtalt-fast, got %+v", resCustom)
	}

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "alt-default",
		Name:         "Alt Default",
		EveryMinutes: 15,
		Harness:      "rtalt",
		Prompt:       "run default",
	}); err != nil {
		t.Fatal(err)
	}
	resDefault, err := s.RunNow(ctx, "ops", "alt-default")
	if err != nil || resDefault.Status != "ok" {
		t.Fatalf("RunNow alt-default failed: res=%+v err=%v", resDefault, err)
	}
	if resDefault.Harness != "rtalt" || resDefault.Model != "rtalt-def" {
		t.Fatalf("expected run harness=rtalt model=rtalt-def, got %+v", resDefault)
	}

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "bare-default",
		Name:         "Bare Default",
		EveryMinutes: 15,
		Harness:      "rtbare",
		Prompt:       "run bare",
	}); err != nil {
		t.Fatal(err)
	}
	resBare, err := s.RunNow(ctx, "ops", "bare-default")
	if err != nil || resBare.Status != "ok" {
		t.Fatalf("RunNow bare-default failed: res=%+v err=%v", resBare, err)
	}
	if resBare.Harness != "rtbare" || resBare.Model != "" {
		t.Fatalf("expected run harness=rtbare empty model without leaking rtfake-opus, got %+v", resBare)
	}

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "watch-skip",
		Name:         "Watch Skip",
		EveryMinutes: 15,
		Harness:      "rtalt",
		WatchCommand: "true",
		Prompt:       "skip check",
	}); err != nil {
		t.Fatal(err)
	}
	resSkip, err := s.RunNow(ctx, "ops", "watch-skip")
	if err != nil || resSkip.Status != "silent" {
		t.Fatalf("RunNow watch-skip failed: res=%+v err=%v", resSkip, err)
	}
	if resSkip.Harness != "rtalt" || resSkip.Model != "rtalt-def" {
		t.Fatalf("expected watch-skip run harness=rtalt model=rtalt-def, got %+v", resSkip)
	}

	alt.mu.Lock()
	altCalls := append([]harness.RunOptions(nil), alt.calls...)
	alt.mu.Unlock()
	if len(altCalls) != 2 || altCalls[0].Bot.Model != "rtalt-fast" || altCalls[1].Bot.Model != "rtalt-def" {
		t.Fatalf("unexpected alt calls: %+v", altCalls)
	}
	bare.mu.Lock()
	bareCalls := append([]harness.RunOptions(nil), bare.calls...)
	bare.mu.Unlock()
	if len(bareCalls) != 1 || bareCalls[0].Bot.Harness != "rtbare" || bareCalls[0].Bot.Model != "" {
		t.Fatalf("unexpected bare calls: %+v", bareCalls)
	}
	primary.mu.Lock()
	primaryCalls := len(primary.calls)
	primary.mu.Unlock()
	if primaryCalls != 0 {
		t.Fatalf("expected 0 calls to primary harness, got %d", primaryCalls)
	}

	stored, err := h.ListRoutineRuns("ops", "alt-default", 5)
	if err != nil || len(stored) != 1 || stored[0].Harness != "rtalt" || stored[0].Model != "rtalt-def" {
		t.Fatalf("expected persisted RoutineRun harness/model, got %+v err=%v", stored, err)
	}
}

type testACPRoutineRunner struct {
	*harness.ACPHarness
}

func TestSchedulerACPRoutineDropsIntermediateWaitingProse(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "amber")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeACP := filepath.Join(tmp, "fake-acp.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-rt-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","title":"eagle_pos.py","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-2","content":{"type":"text","text":"Waiting for eagle_pos.py to finish."}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"tool_call","toolCallId":"c2","title":"eagle_say.py","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c2","title":"eagle_say.py","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-4","content":{"type":"text","text":"Waiting for eagle_say.py to finish."}}}}\n'
      if printf '%s' "$line" | grep -q "silent-mode"; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-6","content":{"type":"text","text":"\\n\\nNO_REPLY"}}}}\n'
      else
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rt-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-6","content":{"type":"text","text":"\\n\\n12-13 14:00 Daily Report\\nPosition unchanged."}}}}\n'
      fi
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeACP, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&testACPRoutineRunner{
		ACPHarness: harness.NewACPHarness(harness.ACPOptions{
			Kind:     "acp-rt",
			Label:    "ACP RT",
			Binaries: []string{fakeACP},
		}),
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "amber", Name: "Amber", Workspace: ws, Harness: "acp-rt", PermissionMode: config.PermissionModeAuto},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	enabled := true
	if _, err := h.CreateRoutine("amber", config.ScheduleConfig{
		ID:           "daily-report",
		Name:         "Daily Report",
		EveryMinutes: 60,
		Prompt:       "run scripts",
		MainDelivery: config.RoutineDeliveryReceipt,
		Enabled:      &enabled,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateRoutine("amber", config.ScheduleConfig{
		ID:           "silent-check",
		Name:         "Silent Check",
		EveryMinutes: 60,
		Prompt:       "silent-mode",
		MainDelivery: config.RoutineDeliveryReceipt,
		Enabled:      &enabled,
	}); err != nil {
		t.Fatal(err)
	}

	runReport, err := s.RunNow(ctx, "amber", "daily-report")
	if err != nil || runReport.Status != "ok" {
		t.Fatalf("RunNow daily-report failed: res=%+v err=%v", runReport, err)
	}
	wantReport := "12-13 14:00 Daily Report\nPosition unchanged."
	if runReport.Output != wantReport {
		t.Fatalf("runReport.Output = %q, want %q", runReport.Output, wantReport)
	}

	runSilent, err := s.RunNow(ctx, "amber", "silent-check")
	if err != nil || runSilent.Status != "silent" {
		t.Fatalf("RunNow silent-check = %+v err=%v, want status=silent", runSilent, err)
	}

	msgs, err := h.Messages("amber", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected exactly 1 routine receipt message (silent check omitted), got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].From != "routine:Daily Report" || msgs[0].Text != wantReport {
		t.Fatalf("unexpected routine receipt message: %+v", msgs[0])
	}
}
