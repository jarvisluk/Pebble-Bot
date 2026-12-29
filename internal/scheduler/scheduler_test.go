package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRoutineHarness struct {
	mu               sync.Mutex
	reply            string
	mainReply        string
	blockCh, started chan struct{}
	onTurn           func(opts harness.RunOptions)
	calls            []harness.RunOptions
}

func (f *fakeRoutineHarness) Kind() string                             { return "rtfake" }
func (f *fakeRoutineHarness) Label() string                            { return "RTFake" }
func (f *fakeRoutineHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeRoutineHarness) Close()                                   {}
func (f *fakeRoutineHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	reply, mainReply, block, started, onTurn := f.reply, f.mainReply, f.blockCh, f.started, f.onTurn
	f.mu.Unlock()
	if onTurn != nil {
		onTurn(opts)
	}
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
		if mainReply != "" {
			reply = mainReply
		} else {
			reply = "main-ack:" + opts.Prompt
		}
	}
	sid := zzPick(!opts.Ephemeral, "main_1", "eph")
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: reply, DurationMs: 12, Usage: harness.Usage{CostUSD: 0.002, InputTokens: 100, OutputTokens: 20}}, nil
}
func newTestSchedulerHub(t *testing.T, fh *fakeRoutineHarness) (*hub.Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "rtfake"}}}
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
	r1, err := h.CreateRoutine("ops", config.ScheduleConfig{ID: "disk", Name: "Disk Check", EveryMinutes: 30, Prompt: "check df", MainDelivery: "receipt", Enabled: &enabled})
	tbMust(t, err)
	stMap := s.Status("ops")
	tbFailIf(t, stMap[r1.ID].NextRunAt == "", "expected armed job with NextRunAt after CreateRoutine, got %+v", stMap)
	res, err := s.RunNow(ctx, "ops", "disk")
	tbFailIf(t, err != nil || res.Status != "silent", "expected silent run, got %+v err=%v", res, err)
	if msgs, _ := h.Messages("ops", 10); len(msgs) != 0 {
		t.Fatalf("expected 0 timeline messages for NO_REPLY, got %+v", msgs)
	}
	fh.mu.Lock()
	fh.reply = "告警：根分区 92%"
	fh.mu.Unlock()
	res, err = s.RunNow(ctx, "ops", "disk")
	tbFailIf(t, err != nil || res.Status != "ok", "expected ok run, got %+v err=%v", res, err)
	msgs, _ := h.Messages("ops", 10)
	tbFailIf(t, len(msgs) != 1 || msgs[0].From != "routine:Disk Check", "expected timeline receipt message, got %+v", msgs)
	if _, ok := store.Get("ops"); ok {
		t.Fatal("receipt delivery must not start or wake main session")
	}
	pending, _ := store.ListPendingReceipts("ops", 5)
	tbFailIf(t, len(pending) != 1, "expected 1 pending receipt, got %d", len(pending))
	tbMust(t, tbDrop1(h.UpdateRoutine("ops", "disk", hub.RoutinePatch{MainDelivery: strPtr("notify")})))
	res, err = s.RunNow(ctx, "ops", "disk")
	tbFailIf(t, err != nil || res.Status != "ok", "notify run failed: %+v err=%v", res, err)
	if rec, ok := store.Get("ops"); !ok || rec.TurnCount != 1 {
		t.Fatalf("expected main session to receive 1 turn for notify delivery, got %+v ok=%v", rec, ok)
	}
	tbMust(t, tbDrop1(h.UpdateRoutine("ops", "disk", hub.RoutinePatch{MainDelivery: strPtr("none")})))
	msgsBefore, _ := h.Messages("ops", 50)
	tbMust(t, tbDrop1(s.RunNow(ctx, "ops", "disk")))
	msgsAfter, _ := h.Messages("ops", 50)
	tbFailIf(t, len(msgsAfter) != len(msgsBefore), "none delivery should not write main timeline: before=%d after=%d", len(msgsBefore), len(msgsAfter))
	fh.mu.Lock()
	fh.blockCh, fh.started = make(chan struct{}), make(chan struct{})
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
	tbFailNowIf(t, !s.Status("ops")["disk"].Running, "expected Running=true while executing")
	close(fh.blockCh)
	tbMustf(t, <-done, "blocked run failed: %v")
	dis := false
	tbMust(t, tbDrop1(h.UpdateRoutine("ops", "disk", hub.RoutinePatch{Enabled: &dis})))
	tbLazyF(t, s.Status("ops")["disk"].NextRunAt != "", "disabled routine should not have NextRunAt: %+v", func() []any { return []any{s.Status("ops")["disk"]} })
	tbMust(t, h.DeleteRoutine("ops", "disk"))
	tbLazyF(t, len(s.Status("ops")) != 0, "expected 0 statuses after delete, got %+v", func() []any { return []any{s.Status("ops")} })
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
	morning, wantToday := time.Date(2026, 11, 21, 8, 30, 0, 0, loc), time.Date(2026, 11, 21, 9, 0, 0, 0, loc)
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
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "hook-job", Name: "Hook Job", WebhookTrigger: true, WebhookURL: srv.URL, Prompt: "handle event"})))
	res, err := s.TriggerWebhook(ctx, "ops", "hook-job", `{"ok":true}`)
	tbFailIf(t, err != nil || res.Status != "silent", "expected silent webhook run, got %+v err=%v", res, err)
	recMu.Lock()
	tbFailIf(t, len(received) != 0, "expected 0 outbound webhooks on NO_REPLY, got %d", len(received))
	recMu.Unlock()
	fh.mu.Lock()
	fh.reply = "alert handled"
	fh.mu.Unlock()
	res, err = s.TriggerWebhook(ctx, "ops", "hook-job", `{"event":"deploy"}`)
	tbFailIf(t, err != nil || res.Status != "ok", "expected ok webhook run, got %+v err=%v", res, err)
	fh.mu.Lock()
	lastCall := fh.calls[len(fh.calls)-1]
	fh.mu.Unlock()
	tbLazyF(t, !strings.Contains(lastCall.Prompt, "[Webhook Payload]") || !strings.Contains(lastCall.Prompt, `{"event":"deploy"}`), "expected webhook payload in prompt, got:\n%s", func() []any { return []any{lastCall.Prompt} })
	recMu.Lock()
	tbFailIf(t, len(received) != 1 || received[0]["event"] != "routine.completed" || received[0]["output"] != "alert handled", "unexpected outbound webhook payload: %+v", received)
	recMu.Unlock()
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "sec-cron", Name: "Sec Cron", Cron: "@every 1s", Prompt: "ping"})))
	st := s.Status("ops")["sec-cron"]
	tbFailIf(t, st.NextRunAt == "", "expected NextRunAt for second-level cron, got %+v", st)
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
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "ro-check", Name: "RO Check", Cron: "@every 1h", PermissionMode: config.PermissionModePlan, Prompt: "audit logs"})))
	res, err := s.RunNow(ctx, "ops", "ro-check")
	tbFailIf(t, err != nil || res.Status != "ok", "RunNow failed: res=%+v err=%v", res, err)
	fh.mu.Lock()
	defer fh.mu.Unlock()
	tbFailNowIf(t, len(fh.calls) == 0, "expected harness call")
	last := fh.calls[len(fh.calls)-1]
	tbLazyF(t, last.PermissionMode != config.PermissionModePlan || last.Bot.EffectivePermissionMode() != config.PermissionModePlan, "expected routine permissionMode=plan, got opts=%q bot=%q", func() []any { return []any{last.PermissionMode, last.Bot.EffectivePermissionMode()} })
	tbFailNowIf(t, last.OnPermission == nil, "expected routine to wire OnPermission callback")
	tasks, err := h.ListTasks("ops", state.TaskListFilter{Kind: state.TaskKindRoutine})
	tbFailIf(t, err != nil || len(tasks) != 1, "expected 1 routine BotTask, got %+v err=%v", tasks, err)
	tbFailIf(t, tasks[0].ID != res.ID || tasks[0].RoutineID != "ro-check" || tasks[0].Status != state.TaskStatusCompleted, "unexpected routine BotTask: %+v (run=%+v)", tasks[0], res)
}

type namedRoutineHarness struct {
	kind, reply string
	mu          sync.Mutex
	calls       []harness.RunOptions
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
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "eph_" + n.kind, Text: reply}, nil
}
func TestRoutineHarnessAndModelOverrideExecution(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	primary, alt, bare, reg := &namedRoutineHarness{kind: "rtfake", reply: "primary ok"}, &namedRoutineHarness{kind: "rtalt", reply: "alt ok"}, &namedRoutineHarness{kind: "rtbare", reply: "bare ok"}, harness.NewRegistry()
	reg.Register(primary)
	reg.Register(alt)
	reg.Register(bare)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DefaultModels: map[string]string{"rtfake": "rtfake-def", "rtalt": "rtalt-def"}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "rtfake", Model: "rtfake-opus", ModelInherited: false}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := New(h)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "alt-custom", Name: "Alt Custom", EveryMinutes: 15, Harness: "rtalt", Model: "rtalt-fast", Prompt: "run custom"})))
	resCustom, err := s.RunNow(ctx, "ops", "alt-custom")
	tbFailIf(t, err != nil || resCustom.Status != "ok", "RunNow alt-custom failed: res=%+v err=%v", resCustom, err)
	tbFailIf(t, resCustom.Harness != "rtalt" || resCustom.Model != "rtalt-fast", "expected run harness=rtalt model=rtalt-fast, got %+v", resCustom)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "alt-default", Name: "Alt Default", EveryMinutes: 15, Harness: "rtalt", Prompt: "run default"})))
	resDefault, err := s.RunNow(ctx, "ops", "alt-default")
	tbFailIf(t, err != nil || resDefault.Status != "ok", "RunNow alt-default failed: res=%+v err=%v", resDefault, err)
	tbFailIf(t, resDefault.Harness != "rtalt" || resDefault.Model != "rtalt-def", "expected run harness=rtalt model=rtalt-def, got %+v", resDefault)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "bare-default", Name: "Bare Default", EveryMinutes: 15, Harness: "rtbare", Prompt: "run bare"})))
	resBare, err := s.RunNow(ctx, "ops", "bare-default")
	tbFailIf(t, err != nil || resBare.Status != "ok", "RunNow bare-default failed: res=%+v err=%v", resBare, err)
	tbFailIf(t, resBare.Harness != "rtbare" || resBare.Model != "", "expected run harness=rtbare empty model without leaking rtfake-opus, got %+v", resBare)
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "watch-skip", Name: "Watch Skip", EveryMinutes: 15, Harness: "rtalt", WatchCommand: "true", Prompt: "skip check"})))
	resSkip, err := s.RunNow(ctx, "ops", "watch-skip")
	tbFailIf(t, err != nil || resSkip.Status != "silent", "RunNow watch-skip failed: res=%+v err=%v", resSkip, err)
	tbFailIf(t, resSkip.Harness != "rtalt" || resSkip.Model != "rtalt-def", "expected watch-skip run harness=rtalt model=rtalt-def, got %+v", resSkip)
	alt.mu.Lock()
	altCalls := append([]harness.RunOptions(nil), alt.calls...)
	alt.mu.Unlock()
	tbFailIf(t, len(altCalls) != 2 || altCalls[0].Bot.Model != "rtalt-fast" || altCalls[1].Bot.Model != "rtalt-def", "unexpected alt calls: %+v", altCalls)
	bare.mu.Lock()
	bareCalls := append([]harness.RunOptions(nil), bare.calls...)
	bare.mu.Unlock()
	tbFailIf(t, len(bareCalls) != 1 || bareCalls[0].Bot.Harness != "rtbare" || bareCalls[0].Bot.Model != "", "unexpected bare calls: %+v", bareCalls)
	primary.mu.Lock()
	primaryCalls := len(primary.calls)
	primary.mu.Unlock()
	tbFailIf(t, primaryCalls != 0, "expected 0 calls to primary harness, got %d", primaryCalls)
	stored, err := h.ListRoutineRuns("ops", "alt-default", 5)
	tbFailIf(t, err != nil || len(stored) != 1 || stored[0].Harness != "rtalt" || stored[0].Model != "rtalt-def", "expected persisted RoutineRun harness/model, got %+v err=%v", stored, err)
}

type testACPRoutineRunner struct {
	*harness.ACPHarness
}

func TestSchedulerACPRoutineDropsIntermediateWaitingProse(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "amber")
	tbMust(t, os.MkdirAll(ws, 0o755))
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
	tbMust(t, os.WriteFile(fakeACP, []byte(sh), 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&testACPRoutineRunner{ACPHarness: harness.NewACPHarness(harness.ACPOptions{Kind: "acp-rt", Label: "ACP RT", Binaries: []string{fakeACP}})})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "amber", Name: "Amber", Workspace: ws, Harness: "acp-rt", PermissionMode: config.PermissionModeAuto}}}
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
	tbMust(t, tbDrop1(h.CreateRoutine("amber", config.ScheduleConfig{ID: "daily-report", Name: "Daily Report", EveryMinutes: 60, Prompt: "run scripts", MainDelivery: config.RoutineDeliveryReceipt, Enabled: &enabled})))
	tbMust(t, tbDrop1(h.CreateRoutine("amber", config.ScheduleConfig{ID: "silent-check", Name: "Silent Check", EveryMinutes: 60, Prompt: "silent-mode", MainDelivery: config.RoutineDeliveryReceipt, Enabled: &enabled})))
	runReport, err := s.RunNow(ctx, "amber", "daily-report")
	tbFailIf(t, err != nil || runReport.Status != "ok", "RunNow daily-report failed: res=%+v err=%v", runReport, err)
	wantReport := "12-13 14:00 Daily Report\nPosition unchanged."
	tbFailIf(t, runReport.Output != wantReport, "runReport.Output = %q, want %q", runReport.Output, wantReport)
	runSilent, err := s.RunNow(ctx, "amber", "silent-check")
	tbFailIf(t, err != nil || runSilent.Status != "silent", "RunNow silent-check = %+v err=%v, want status=silent", runSilent, err)
	msgs := tbVal(h.Messages("amber", 20))(t)
	tbFailIf(t, len(msgs) != 1, "expected exactly 1 routine receipt message (silent check omitted), got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[0].From != "routine:Daily Report" || msgs[0].Text != wantReport, "unexpected routine receipt message: %+v", msgs[0])
}
func TestSchedulerShutdownDrainRecordsClearErrorAndSkipsPreSpawnDrainingError(t *testing.T) {
	t.Parallel()
	fh := &fakeRoutineHarness{reply: "ok", started: make(chan struct{}), blockCh: make(chan struct{})}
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
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "slow-job", Name: "Slow Job", EveryMinutes: 30, Prompt: "run slow", MainDelivery: config.RoutineDeliveryReceipt, Enabled: &enabled})))

	runDone := make(chan struct {
		run *state.RoutineRun
		err error
	}, 1)
	go func() {
		r, err := s.RunNow(ctx, "ops", "slow-job")
		runDone <- struct {
			run *state.RoutineRun
			err error
		}{r, err}
	}()
	<-fh.started
	tbFailIf(t, h.DrainActivity().ActiveTasks != 1, "expected ActiveTasks=1 while scheduler routine runs, got %+v", h.DrainActivity())

	h.BeginDrain("shutdown")
	cancel()
	res := <-runDone
	tbFailIf(t, res.err == nil || res.run == nil, "expected cancelled routine run result, got %+v", res)
	tbFailIf(t, res.run.Error != "interrupted by hub shutdown", "expected clear shutdown error, got %q", res.run.Error)
	tbFailIf(t, res.run.SlotKey != "", "expected empty SlotKey on shutdown interruption, got %q", res.run.SlotKey)

	if _, err := s.RunNow(context.Background(), "ops", "slow-job"); !errors.Is(err, hub.ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining during drain, got %v", err)
	}
	runs, err := store.ListRoutineRuns("ops", "slow-job", 10)
	tbMust(t, err)
	tbFailIf(t, len(runs) != 1, "expected only 1 recorded run (draining reject must not record bogus error), got %d: %+v", len(runs), runs)
}

func TestSchedulerSuppressesDuplicateDeliveryAfterRoutineSendMessage(t *testing.T) {
	t.Parallel()
	var hRef *hub.Hub
	fh := &fakeRoutineHarness{
		reply: "Completed digest and sent via send_message.",
		onTurn: func(opts harness.RunOptions) {
			if !opts.Ephemeral {
				return
			}
			taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
			if taskID == "" {
				t.Errorf("missing PEBBLE_TASK_ID in routine turn env")
				return
			}
			if _, err := hRef.SendOutboundMessageForTask(opts.Bot.ID, taskID, "Daily digest payload", nil); err != nil {
				t.Errorf("SendOutboundMessageForTask failed: %v", err)
			}
		},
	}
	h, _ := newTestSchedulerHub(t, fh)
	hRef = h
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)
	enabled := true

	// 1. Receipt mode: routine calls send_message AND returns summary text -> only 1 chat message, no duplicate receipt.
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "digest-receipt", Name: "Digest Receipt", EveryMinutes: 60, Prompt: "check mail", MainDelivery: config.RoutineDeliveryReceipt, Enabled: &enabled})))
	run1, err := s.RunNow(ctx, "ops", "digest-receipt")
	tbFailIf(t, err != nil || run1.Status != "ok", "RunNow digest-receipt = %+v err=%v", run1, err)
	msgs := tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 1, "expected exactly 1 message after receipt routine send_message, got %d: %+v", len(msgs), msgs)
	tbFailIf(t, msgs[0].From != "bot:ops" || msgs[0].Text != "Daily digest payload", "unexpected message: %+v", msgs[0])

	// 2. Notify mode: routine calls send_message AND returns summary text -> no duplicate main-bot wake.
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "digest-notify", Name: "Digest Notify", EveryMinutes: 60, Prompt: "check mail", MainDelivery: config.RoutineDeliveryNotify, Enabled: &enabled})))
	run2, err := s.RunNow(ctx, "ops", "digest-notify")
	tbFailIf(t, err != nil || run2.Status != "ok", "RunNow digest-notify = %+v err=%v", run2, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 2, "expected exactly 2 total messages (no main-bot notify duplicate), got %d: %+v", len(msgs), msgs)
	fh.mu.Lock()
	mainCalls := 0
	for _, c := range fh.calls {
		if !c.Ephemeral {
			mainCalls++
		}
	}
	fh.mu.Unlock()
	tbFailIf(t, mainCalls != 0, "expected 0 main-bot wakeups when routine already called send_message, got %d", mainCalls)

	// 3. Routine calls send_message and follows prompt by returning NO_REPLY -> recorded as ok, still only 1 new message.
	fh.mu.Lock()
	fh.reply = "NO_REPLY"
	fh.mu.Unlock()
	run3, err := s.RunNow(ctx, "ops", "digest-receipt")
	tbFailIf(t, err != nil || run3.Status != "ok", "RunNow send_message+NO_REPLY = %+v err=%v, want status=ok", run3, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 3, "expected exactly 3 total messages, got %d: %+v", len(msgs), msgs)
}

func TestSchedulerNotifyWakeAutoDeliverAndDedup(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		hRef     *hub.Hub
		mainMode string
	)
	fh := &fakeRoutineHarness{
		reply: "Routine check found 2 warnings",
		onTurn: func(opts harness.RunOptions) {
			if opts.Ephemeral {
				return
			}
			mu.Lock()
			mode := mainMode
			hInst := hRef
			mu.Unlock()
			switch mode {
			case "send_message_then_note":
				if opts.OnToolUse != nil {
					opts.OnToolUse("send_message")
				}
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Explicit routine alert", nil); err != nil {
					t.Errorf("SendOutboundMessage failed: %v", err)
				}
			case "send_message_then_tool_then_final":
				if opts.OnToolUse != nil {
					opts.OnToolUse("send_message")
				}
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Investigating routine warnings...", nil); err != nil {
					t.Errorf("SendOutboundMessage failed: %v", err)
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
			case "send_message_then_tool_then_no_reply":
				if opts.OnToolUse != nil {
					opts.OnToolUse("send_message")
				}
				if _, err := hInst.SendOutboundMessage(opts.Bot.ID, "Routine alert dispatched", nil); err != nil {
					t.Errorf("SendOutboundMessage failed: %v", err)
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
			}
		},
	}
	h, _ := newTestSchedulerHub(t, fh)
	mu.Lock()
	hRef = h
	mu.Unlock()
	s := New(h)
	h.SetOnSchedulesChanged(s.Sync)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)
	enabled := true
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{
		ID:           "notify-auto",
		Name:         "Notify Auto",
		EveryMinutes: 60,
		Prompt:       "check alerts",
		MainDelivery: config.RoutineDeliveryNotify,
		Enabled:      &enabled,
	})))

	// 1. Main bot replies with plain text (no send_message) -> auto-delivered to chat.
	fh.mu.Lock()
	fh.mainReply = "Main bot summary of the 2 warnings."
	fh.mu.Unlock()
	mu.Lock()
	mainMode = "plain_text"
	mu.Unlock()
	run1, err := s.RunNow(ctx, "ops", "notify-auto")
	tbFailIf(t, err != nil || run1.Status != "ok", "RunNow plain_text = %+v err=%v", run1, err)
	msgs := tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 1 || msgs[0].Role != "assistant" || msgs[0].Text != "Main bot summary of the 2 warnings.",
		"expected auto-delivered assistant reply on routine notify wake, got %+v", msgs)

	// 2. Main bot replies NO_REPLY -> completely silent.
	fh.mu.Lock()
	fh.mainReply = "NO_REPLY"
	fh.mu.Unlock()
	mu.Lock()
	mainMode = "no_reply"
	mu.Unlock()
	run2, err := s.RunNow(ctx, "ops", "notify-auto")
	tbFailIf(t, err != nil || run2.Status != "ok", "RunNow no_reply = %+v err=%v", run2, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 1, "NO_REPLY on routine notify wake must stay silent, got %+v", msgs)

	// 3. Main bot calls send_message (no subsequent tool) and returns closing text -> only 1 new message (no duplicate).
	fh.mu.Lock()
	fh.mainReply = "Already sent alert to user."
	fh.mu.Unlock()
	mu.Lock()
	mainMode = "send_message_then_note"
	mu.Unlock()
	run3, err := s.RunNow(ctx, "ops", "notify-auto")
	tbFailIf(t, err != nil || run3.Status != "ok", "RunNow send_message_then_note = %+v err=%v", run3, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 2 || msgs[1].Text != "Explicit routine alert",
		"send_message + closing text on routine notify wake must not duplicate, got %+v", msgs)

	// 4. Main bot calls send_message -> subsequent tool -> final non-NO_REPLY reply -> BOTH delivered!
	fh.mu.Lock()
	fh.mainReply = "Confirmed false positive after checking logs."
	fh.mu.Unlock()
	mu.Lock()
	mainMode = "send_message_then_tool_then_final"
	mu.Unlock()
	run4, err := s.RunNow(ctx, "ops", "notify-auto")
	tbFailIf(t, err != nil || run4.Status != "ok", "RunNow send_message_then_tool_then_final = %+v err=%v", run4, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 4 || msgs[2].Text != "Investigating routine warnings..." || msgs[3].Text != "Confirmed false positive after checking logs.",
		"mid-turn send_message + subsequent tool on routine notify wake must deliver final reply, got %+v", msgs)

	// 5. Main bot calls send_message -> subsequent tool -> NO_REPLY -> stays silent (only the send_message bubble).
	fh.mu.Lock()
	fh.mainReply = "NO_REPLY"
	fh.mu.Unlock()
	mu.Lock()
	mainMode = "send_message_then_tool_then_no_reply"
	mu.Unlock()
	run5, err := s.RunNow(ctx, "ops", "notify-auto")
	tbFailIf(t, err != nil || run5.Status != "ok", "RunNow send_message_then_tool_then_no_reply = %+v err=%v", run5, err)
	msgs = tbVal(h.Messages("ops", 20))(t)
	tbFailIf(t, len(msgs) != 5 || msgs[4].Text != "Routine alert dispatched",
		"NO_REPLY after mid-turn send_message + tool on routine notify wake must stay silent, got %+v", msgs)
}
