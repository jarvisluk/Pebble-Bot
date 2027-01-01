package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type recoveryTestHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (r *recoveryTestHarness) Kind() string                             { return r.kind }
func (r *recoveryTestHarness) Label() string                            { return r.kind }
func (r *recoveryTestHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (r *recoveryTestHarness) Close()                                   {}
func (r *recoveryTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if r == nil || r.fn == nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID}, nil
	}
	return r.fn(ctx, opts)
}
func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}
func TestHubRestartSeamlessReattachBotTurn(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir, started, allowFinish := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner"), make(chan struct{}), make(chan struct{})
	var canceled atomic.Int32
	rh := &recoveryTestHarness{
		kind: "reattachfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnText != nil, func() { opts.OnText("step-1 ") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			}
			tbIf(opts.OnText != nil, func() { opts.OnText("step-2 done") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-reattach-1", Text: "step-1 step-2 done"}, nil
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.52", Commit: "abc111", Registry: runnerReg})
	tbFailIf(t, err != nil, "NewServer: %v", err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()
	newHubInstance := func() (*Hub, *state.Store) {
		st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
		reg.Register(rh)
		cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}
	h1, st1 := newHubInstance()
	tbMustf(t, tbDrop1(h1.SendAsync("forge", "deploy everything", SendOptions{Source: "http"})), "SendAsync: %v")
	<-started
	time.Sleep(40 * time.Millisecond)
	h1.Close()
	_ = st1.Close()
	tbFailNowIf(t, canceled.Load() != 0, "Hub.Close must detach from runnerd without canceling running turn")
	close(allowFinish)
	time.Sleep(50 * time.Millisecond)
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	waitUntil(t, 5*time.Second, "reattached bot turn commits assistant reply", func() bool {
		msgs, err := st2.ListMessages("forge", 20)
		if err != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, "step-2 done") {
				return true
			}
		}
		return false
	})
	msgs, err := st2.ListMessages("forge", 20)
	tbMust(t, err)
	userCount, foundTool := 0, false
	for _, m := range msgs {
		tbIf(m.Role == "user", func() { userCount++ })
		for _, tl := range m.Tools {
			tbIf(strings.Contains(tl, "read_file"), func() { foundTool = true })
		}
		tbFailIf(t, m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown"), "unexpected shutdown error message: %+v", m)
	}
	tbFailIf(t, !foundTool, "expected replayed read_file tool in committed messages, got %+v", msgs)
	tbFailIf(t, userCount != 1, "expected exactly 1 user message, got %d (msgs=%+v)", userCount, msgs)
	waitUntil(t, 3*time.Second, "inflight_runs cleared and runnerd acked", func() bool {
		if rows, _ := st2.ListRunningInFlightRuns(); len(rows) != 0 {
			return false
		}
		runs, _ := h2.RunnerClient().ListRuns(context.Background())
		return len(runs) == 0
	})
}
func TestHubRestartSeamlessReattachWorkerTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir, started, allowFinish := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner"), make(chan struct{}), make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "taskreattachfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("run_command") })
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-task-1", Text: "task completed across hub restart"}, nil
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.52", Commit: "abc222", Registry: runnerReg}))(t, "NewServer: %v")
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()
	newHubInstance := func() (*Hub, *state.Store) {
		st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
		reg.Register(rh)
		cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}
	h1, st1 := newHubInstance()
	tk := tbVal(h1.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "forge", Title: "Long Worker", Prompt: "run long build"}))(t, "SpawnTask: %v")
	<-started
	time.Sleep(40 * time.Millisecond)
	h1.Close()
	_ = st1.Close()
	close(allowFinish)
	time.Sleep(50 * time.Millisecond)
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	waitUntil(t, 5*time.Second, "reattached worker task completes", func() bool {
		got, ok, _ := st2.GetBotTask(tk.ID)
		return ok && got.Status == state.TaskStatusCompleted && strings.Contains(got.Output, "task completed across hub restart")
	})
	waitUntil(t, 3*time.Second, "task inflight_runs cleared", func() bool {
		rows, _ := st2.ListRunningInFlightRuns()
		return len(rows) == 0
	})
}
func TestCrashAutoRecoveryBotTurnAndTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	var mu sync.Mutex
	var botPrompts, taskPrompts []string
	var botAttempt, taskAttempt int
	var botStarted1, taskStarted1 = make(chan struct{}), make(chan struct{})
	ch := &recoveryTestHarness{
		kind: "crashrecfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			isTask := opts.ExtraEnv["PEBBLE_TASK_ID"] != ""
			mu.Lock()
			if isTask {
				taskAttempt++
				cur := taskAttempt
				taskPrompts = append(taskPrompts, opts.Prompt)
				mu.Unlock()
				if cur == 1 {
					tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("write_file") })
					close(taskStarted1)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-task-rec", Text: "task recovered cleanly"}, nil
			}
			botAttempt++
			cur := botAttempt
			botPrompts = append(botPrompts, opts.Prompt)
			mu.Unlock()
			if cur == 1 {
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("edit_file") })
				close(botStarted1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-bot-rec", Text: "bot recovered cleanly"}, nil
		},
	}
	newHubInstance := func() (*Hub, *state.Store) {
		st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
		reg.Register(ch)
		cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: ch.Kind()}}}
		h := New(cfg, st, nil, reg)
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}
	h1, st1 := newHubInstance()
	tbMustf(t, tbDrop1(h1.SendAsync("forge", "fix auth bug", SendOptions{Source: "http"})), "SendAsync: %v")
	tk := tbVal(h1.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "forge", Title: "Worker Crash Test", Prompt: "refactor module"}))(t, "SpawnTask: %v")
	<-botStarted1
	<-taskStarted1
	time.Sleep(40 * time.Millisecond)
	h1.Close()
	_ = st1.Close()
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	waitUntil(t, 5*time.Second, "crashed bot turn auto-recovers", func() bool {
		msgs, _ := st2.ListMessages("forge", 20)
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, "bot recovered cleanly") {
				return true
			}
		}
		return false
	})
	waitUntil(t, 5*time.Second, "crashed worker task auto-recovers", func() bool {
		got, ok, _ := st2.GetBotTask(tk.ID)
		return ok && got.Status == state.TaskStatusCompleted && strings.Contains(got.Output, "task recovered cleanly")
	})
	mu.Lock()
	tbFailIf(t, len(botPrompts) != 2 || !strings.Contains(botPrompts[1], "edit_file") || !strings.Contains(botPrompts[1], "fix auth bug"), "expected recovery prompt with edit_file context, got %+v", botPrompts)
	tbFailIf(t, len(taskPrompts) != 2 || !strings.Contains(taskPrompts[1], "write_file") || !strings.Contains(taskPrompts[1], "refactor module"), "expected task recovery prompt with write_file context, got %+v", taskPrompts)
	mu.Unlock()
	msgs, _ := st2.ListMessages("forge", 20)
	userCount := 0
	for _, m := range msgs {
		tbIf(m.Role == "user", func() { userCount++ })
		tbFailIf(t, m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown"), "should not emit shutdown error during auto-recovery: %+v", m)
	}
	tbFailIf(t, userCount != 1, "expected 1 user message (no duplicate on recovery), got %d", userCount)
}
func TestCrashAutoRecoveryStopsAfterMaxAttempts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st := tbVal(state.NewStore(stateFile))(t)
	tbMust(t, st.UpsertInFlightRun(state.InFlightRun{RunID: "turn:forge:exhausted", OwnerKind: state.InFlightOwnerBot, OwnerID: "forge", BotID: "forge", SessionID: "sess_1", TurnNum: 1, Prompt: "doomed turn", Source: "http", RecoveryCount: maxAutoRecoveries, Status: state.InFlightStatusRunning}))
	var calls atomic.Int32
	rh := &recoveryTestHarness{
		kind: "exhaustfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			calls.Add(1)
			return &harness.TurnResult{Text: "should not run"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(rh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()}}}
	h := New(cfg, st, nil, reg)
	defer func() {
		h.Close()
		_ = st.Close()
	}()
	time.Sleep(100 * time.Millisecond)
	tbLazyF(t, calls.Load() != 0, "expected 0 harness calls after max recoveries exhausted, got %d", func() []any { return []any{calls.Load()} })
	rows, _ := st.ListRunningInFlightRuns()
	tbFailIf(t, len(rows) != 0, "expected exhausted inflight row deleted, got %+v", rows)
	msgs, _ := st.ListMessages("forge", 20)
	foundErr := false
	for _, m := range msgs {
		tbIf(m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown"), func() { foundErr = true })
	}
	tbFailIf(t, !foundErr, "expected shutdown error message once max recoveries exhausted, got %+v", msgs)
}
func TestHubRestartSeamlessReattachDesktopTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir, started, allowFinish := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner"), make(chan struct{}), make(chan struct{})
	var seenMu sync.Mutex
	var seenToken string
	var seenTimeoutSec int
	var seenWorkdir string
	var canceled atomic.Int32
	rh := &recoveryTestHarness{
		kind: "deskreattach",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenMu.Lock()
			seenToken, seenTimeoutSec, seenWorkdir = opts.MCPEnv["PEBBLE_API_TOKEN"], opts.Bot.TimeoutSec, opts.Bot.Workspace
			seenMu.Unlock()
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("node_exec") })
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-desk-reattach-1", Text: "desktop task completed across restart"}, nil
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.83", Commit: "def222", Registry: runnerReg}))(t, "NewServer: %v")
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()
	newHubInstance := func() (*Hub, *state.Store) {
		st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
		reg.Register(rh)
		cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, DesktopHarness: rh.Kind(), DesktopModel: "m1", Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind(), TimeoutSec: config.LegacyDefaultBotTimeoutSec}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}
	h1, st1 := newHubInstance()
	res := tbVal(h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "forge", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Verify desktop task survives hub restart", Async: true, Delivery: state.TaskDeliveryReceipt}))(t, "RunDesktopTaskResult: %v")
	taskID := res.TaskID
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for desktop task to start")
	}
	seenMu.Lock()
	tok, gotTimeout, workdir := seenToken, seenTimeoutSec, seenWorkdir
	seenMu.Unlock()
	tbFailIf(t, gotTimeout != 0, "expected desktop task to run with TimeoutSec=0 (no default 300s cap), got %d", gotTimeout)
	tbFailNowIf(t, tok == "", "expected PEBBLE_API_TOKEN to be issued for desktop task")
	h1.Close()
	_ = st1.Close()
	tbFailIf(t, canceled.Load() != 0, "runnerd desktop run was canceled during hub shutdown")
	if _, statErr := os.Stat(workdir); statErr != nil {
		t.Fatalf("expected desktop cuWorkdir %q to survive hub shutdown, got err=%v", workdir, statErr)
	}
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	waitUntil(t, 4*time.Second, "scoped token hash restored on restarted hub", func() bool {
		claims, ok := h2.LookupScopedToken(tok)
		return ok && claims.BotID == "forge" && claims.TaskID == taskID && claims.TaskKind == state.TaskKindDesktop && claims.Role == "computer_use"
	})
	tbGotEq(t, h2.ActiveDesktopTaskBot("local"), "forge", "expected recovered desktop lease held by forge, got %q")
	close(allowFinish)
	waitUntil(t, 4*time.Second, "reattached desktop task completed", func() bool {
		tk, ok, _ := st2.GetBotTask(taskID)
		return ok && tk.Status == state.TaskStatusCompleted && tk.Output == "desktop task completed across restart"
	})
	waitUntil(t, 4*time.Second, "desktop lease and workdir cleaned up after completion", func() bool {
		if h2.ActiveDesktopTaskBot("local") != "" {
			return false
		}
		_, statErr := os.Stat(workdir)
		return os.IsNotExist(statErr)
	})
}
func TestHubRestartAutoRecoverDesktopTaskWithoutRunnerd(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, started1 := filepath.Join(tmp, "state", "sessions.json"), make(chan struct{})
	var calls atomic.Int32
	rh := &recoveryTestHarness{
		kind: "deskrecover",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if n := calls.Add(1); n == 1 {
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("node_exec") })
				close(started1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-desk-recover-2", Text: "desktop auto-recovered:" + opts.Prompt}, nil
		},
	}
	newHubInstance := func() (*Hub, *state.Store) {
		st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, DesktopHarness: rh.Kind(), DesktopModel: "m1", Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()}}}
		h := New(cfg, st, nil, reg)
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}
	h1, st1 := newHubInstance()
	res := tbVal(h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "forge", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Continue Gemini check after restart", Async: true, Delivery: state.TaskDeliveryReceipt}))(t, "RunDesktopTaskResult: %v")
	taskID := res.TaskID
	select {
	case <-started1:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for first desktop attempt")
	}
	h1.Close()
	_ = st1.Close()
	h2, st2 := newHubInstance()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()
	waitUntil(t, 4*time.Second, "desktop task auto-recovered after hub restart", func() bool {
		tk, ok, _ := st2.GetBotTask(taskID)
		return ok && tk.Status == state.TaskStatusCompleted && strings.Contains(tk.Output, "desktop auto-recovered:")
	})
}
func TestRoutineAndManagedTasksDoNotUseDetachedRunnerdOrInflateSafeRestart(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner")
	routineStarted, routineRelease := make(chan struct{}), make(chan struct{})
	triageStarted, triageRelease := make(chan struct{}), make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "rtguardfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "triage-job") {
				close(triageStarted)
				select {
				case <-triageRelease:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "triage-ok"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			close(routineStarted)
			select {
			case <-routineRelease:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "routine-ok"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.151", Commit: "test1", Registry: runnerReg}))(t, "NewServer: %v")
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()
	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	reg.Register(rh)
	cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
	defer h.Close()

	rtTk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Watch", Prompt: "routine-job", Delivery: state.TaskDeliveryReceipt, ManagedDelivery: true}))(t, "SpawnTask routine: %v")
	<-routineStarted
	act := h.DrainActivity()
	tbFailIf(t, act.ActiveTasks != 1 || h.DetachedRunnerRuns() != 0 || h.HasOnlyDetachedRunnerActivity(act), "routine must not be treated as detachable runnerd work: act=%+v detached=%d", act, h.DetachedRunnerRuns())

	trTk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Triage", Prompt: "triage-job", Delivery: state.TaskDeliverySilent, ManagedDelivery: true}))(t, "SpawnTask managed worker: %v")
	<-triageStarted
	act = h.DrainActivity()
	tbFailIf(t, act.ActiveTasks != 2 || h.DetachedRunnerRuns() != 0 || h.HasOnlyDetachedRunnerActivity(act), "managed worker must not be treated as detachable runnerd work: act=%+v detached=%d", act, h.DetachedRunnerRuns())

	runs, err := rc.ListRuns(context.Background())
	tbFailIf(t, err != nil || len(runs) != 0, "non-detachable tasks must not leak runs into runnerd: runs=%+v err=%v", runs, err)

	close(routineRelease)
	close(triageRelease)
	waitUntil(t, 3*time.Second, "routine and managed worker complete", func() bool {
		g1, ok1, _ := st.GetBotTask(rtTk.ID)
		g2, ok2, _ := st.GetBotTask(trTk.ID)
		return ok1 && g1.Status == state.TaskStatusCompleted && ok2 && g2.Status == state.TaskStatusCompleted
	})
	runs, err = rc.ListRuns(context.Background())
	tbFailIf(t, err != nil || len(runs) != 0, "expected 0 leaked runs in runnerd after completion: runs=%+v err=%v", runs, err)
}
func TestMixedRoutineAndDetachableWorkerDrainTransitionsToDetach(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner")
	workerStarted, workerRelease := make(chan struct{}), make(chan struct{})
	routineStarted, routineRelease := make(chan struct{}), make(chan struct{})
	var workerCanceled atomic.Int32
	rh := &recoveryTestHarness{
		kind: "mixeddrainfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "worker-job") {
				close(workerStarted)
				select {
				case <-workerRelease:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-worker-1", Text: "worker-done"}, nil
				case <-ctx.Done():
					workerCanceled.Add(1)
					return nil, ctx.Err()
				}
			}
			close(routineStarted)
			select {
			case <-routineRelease:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "routine-done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.151", Commit: "test2", Registry: runnerReg}))(t, "NewServer: %v")
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()
	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	reg.Register(rh)
	cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
	defer h.Close()

	_ = tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Long Worker", Prompt: "worker-job"}))(t, "SpawnTask worker: %v")
	<-workerStarted
	rtTk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Routine", Prompt: "routine-job", ManagedDelivery: true}))(t, "SpawnTask routine: %v")
	<-routineStarted

	act := h.BeginDrain("shutdown")
	tbFailIf(t, act.ActiveTasks != 2 || h.DetachedRunnerRuns() != 1 || h.HasOnlyDetachedRunnerActivity(act), "expected 2 active tasks (1 detachable, 1 routine): act=%+v detached=%d", act, h.DetachedRunnerRuns())

	waitDone := make(chan error, 1)
	go func() { waitDone <- h.WaitDrainedOrDetachable(context.Background(), nil) }()
	select {
	case err := <-waitDone:
		t.Fatalf("WaitDrainedOrDetachable returned early while routine still active: %v", err)
	case <-time.After(60 * time.Millisecond):
	}

	close(routineRelease)
	select {
	case err := <-waitDone:
		tbMustf(t, err, "WaitDrainedOrDetachable: %v")
	case <-time.After(3 * time.Second):
		t.Fatal("WaitDrainedOrDetachable did not unblock after routine finished")
	}
	gotRt, ok, _ := st.GetBotTask(rtTk.ID)
	tbFailIf(t, !ok || gotRt.Status != state.TaskStatusCompleted, "expected routine completed, got ok=%v status=%s", ok, gotRt.Status)
	tbFailIf(t, !h.HasOnlyDetachedRunnerActivity(h.DrainActivity()), "expected remaining activity to be detachable runnerd worker")

	h.BeginDetach()
	detachCtx, detachCancel := context.WithTimeout(context.Background(), 3*time.Second)
	tbMustf(t, h.WaitDrained(detachCtx, nil), "WaitDrained after BeginDetach: %v")
	detachCancel()
	tbFailIf(t, workerCanceled.Load() != 0, "detachable worker must not be canceled on BeginDetach")
	close(workerRelease)
}
func TestRoutineExecutionLifecycleBlocksDrainWithoutDoubleCounting(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	started, release := make(chan struct{}), make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "rtlifefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			<-release
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	reg.Register(rh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}}}
	h := New(cfg, st, nil, reg)
	defer h.Close()

	finish := h.BeginRoutineExecution()
	tbFailIf(t, h.DrainActivity().ActiveTasks != 1, "expected ActiveTasks=1 during pre-task routine probe, got %+v", h.DrainActivity())

	tk := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Probe", Prompt: "go", ManagedDelivery: true}))(t, "SpawnTask: %v")
	<-started
	tbFailIf(t, h.DrainActivity().ActiveTasks != 1, "expected ActiveTasks=1 (no double-counting) while routine task runs, got %+v", h.DrainActivity())

	close(release)
	gotTk, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || gotTk == nil || gotTk.Status != state.TaskStatusCompleted, "WaitTask routine failed: tk=%+v err=%v", gotTk, err)
	tbFailIf(t, h.DrainActivity().ActiveTasks != 1, "expected ActiveTasks=1 during post-task routine commit, got %+v", h.DrainActivity())

	finish()
	finish()
	tbFailIf(t, h.DrainActivity().ActiveTasks != 0, "expected ActiveTasks=0 after finish, got %+v", h.DrainActivity())
}

func TestShouldClearLiveRunnerInFlight(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	fresh := now.Add(-10 * time.Minute).Format(state.FixedWidthUTCFormat)
	expired := now.Add(-(maxInFlightRecoveryAge + time.Hour)).Format(state.FixedWidthUTCFormat)

	clear, reason := shouldClearLiveRunnerInFlight(
		state.InFlightRun{RunID: "r1", CreatedAt: expired, UpdatedAt: fresh},
		runnerd.RunSummary{RunID: "r1", Status: runnerd.RunStatusRunning},
		now,
	)
	tbFailIf(t, !clear || reason != "inflight_max_age_exceeded", "expected max age clear, got clear=%v reason=%s", clear, reason)

	clear, reason = shouldClearLiveRunnerInFlight(
		state.InFlightRun{RunID: "r2", CreatedAt: fresh, UpdatedAt: fresh},
		runnerd.RunSummary{RunID: "r2", Status: "cancelled"},
		now,
	)
	tbFailIf(t, !clear || !strings.HasPrefix(reason, "runner_terminal_status:"), "expected terminal status clear, got clear=%v reason=%s", clear, reason)

	clear, reason = shouldClearLiveRunnerInFlight(
		state.InFlightRun{RunID: "r3", CreatedAt: fresh, UpdatedAt: fresh},
		runnerd.RunSummary{RunID: "r3", Status: runnerd.RunStatusDone, FinishedAt: expired},
		now,
	)
	tbFailIf(t, !clear || reason != "runner_finished_expired", "expected expired finished clear, got clear=%v reason=%s", clear, reason)

	clear, reason = shouldClearLiveRunnerInFlight(
		state.InFlightRun{RunID: "r4", CreatedAt: fresh, UpdatedAt: fresh},
		runnerd.RunSummary{RunID: "r4", Status: runnerd.RunStatusDone, FinishedAt: fresh},
		now,
	)
	tbFailIf(t, clear, "expected fresh done run to remain replayable, got clear=%v reason=%s", clear, reason)
}

func TestPrepareInFlightStartupSettlementListRunsErrorClearsStale(t *testing.T) {
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")
	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	reg.Register(&recoveryTestHarness{kind: "listrunsfailfake"})

	expired := time.Now().UTC().Add(-(maxInFlightRecoveryAge + 2*time.Hour)).Format(state.FixedWidthUTCFormat)
	staleRow := state.InFlightRun{
		RunID:          "turn:ops:stale-on-error",
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         state.InFlightStatusRunning,
		RunnerDetached: true,
		CreatedAt:      expired,
	}
	tbMustf(t, st.UpsertInFlightRun(staleRow), "UpsertInFlightRun: %v")
	// Refresh updated_at to now; created_at must still trigger cleanup.
	tbMustf(t, st.UpsertInFlightRun(staleRow), "UpsertInFlightRun refresh: %v")

	deadMeta := runnerd.Meta{Network: "unix", Address: filepath.Join(runnerDir, "nonexistent.sock"), Token: "bad"}
	rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &deadMeta})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "listrunsfailfake"}}}

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
	log.SetOutput(origOut)
	defer h.Close()

	tbFailIf(t, !strings.Contains(logBuf.String(), "runnerd ListRuns"), "expected ListRuns warning log, got: %s", logBuf.String())
	rows, err := st.ListRunningInFlightRuns()
	tbFailIf(t, err != nil || len(rows) != 0, "expected stale row cleared on startup, got len=%d err=%v", len(rows), err)
}

func TestReapStaleDetachedInFlightRunsMissingFromRunner(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")
	rh := &recoveryTestHarness{kind: "reaperfake"}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.52", Commit: "abc333", Registry: runnerReg})
	tbFailIf(t, err != nil, "NewServer: %v", err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()

	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	reg.Register(rh)
	rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}}}
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc, SkipStartupSettlement: true})
	defer h.Close()

	now := time.Now().UTC()
	staleRunID := "turn:ops:zombie-detached"
	tbMustf(t, st.UpsertInFlightRun(state.InFlightRun{
		RunID:          staleRunID,
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         state.InFlightStatusRunning,
		RunnerDetached: true,
		LastSeq:        7,
		CreatedAt:      now.Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat),
	}), "UpsertInFlightRun: %v")

	reaped := h.reapStaleDetachedInFlightRuns(now, 30*time.Minute)
	tbFailIf(t, reaped != 1, "expected 1 reaped zombie run, got %d", reaped)
	_, ok, err := st.GetInFlightRun(staleRunID)
	tbFailIf(t, err != nil || ok, "expected zombie inflight row deleted, ok=%v err=%v", ok, err)
}

func TestHandleTurnErrorAttachModeClearsInFlightAndReleasesLane(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, reg := tbVal(state.NewStore(stateFile))(t, "NewStore: %v"), harness.NewRegistry()
	defer st.Close()
	rh := &recoveryTestHarness{kind: "attachfailfake"}
	reg.Register(rh)
	bot := config.BotConfig{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{bot}}
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{SkipStartupSettlement: true})
	defer h.Close()

	h.lanesMu.RLock()
	lane := h.lanes["ops"]
	h.lanesMu.RUnlock()
	tbFailIf(t, lane == nil, "expected lane for ops")

	sess, err := st.EnsureActiveSession("ops", bot.Harness, "")
	tbMust(t, err)

	cases := []struct {
		name  string
		runID string
		err   error
	}{
		{name: "unexpected_detach", runID: "turn:ops:attach-detach", err: runnerd.ErrRunDetached},
		{name: "eof", runID: "turn:ops:attach-eof", err: io.EOF},
		{name: "timeout", runID: "turn:ops:attach-timeout", err: context.DeadlineExceeded},
	}

	for _, tc := range cases {
		tbMustf(t, st.UpsertInFlightRun(state.InFlightRun{
			RunID:          tc.runID,
			OwnerKind:      state.InFlightOwnerBot,
			OwnerID:        "ops",
			BotID:          "ops",
			SessionID:      sess.ID,
			Status:         state.InFlightStatusRunning,
			RunnerDetached: true,
		}), "UpsertInFlightRun %s: %v", tc.name)
		lane.cancelMu.Lock()
		lane.activeRunnerRunID = tc.runID
		lane.cancelMu.Unlock()

		pt := &preparedTurn{
			runID:         tc.runID,
			sess:          sess,
			gen:           lane.sessionGen.Load(),
			attachMode:    true,
			trackInFlight: true,
			turnStart:     time.Now().UTC(),
			harnessStart:  time.Now().UTC(),
		}
		inv := &turnInvocation{usedRunnerd: true, err: tc.err}
		retryState := &turnRetryState{rec: turnRecoveryMeta{attachRunID: tc.runID, inFlightRunID: tc.runID}}

		retry, gotErr := h.handleTurnError(context.Background(), lane, bot, pt, inv, SendOptions{}, retryState)
		tbFailIf(t, retry, "%s: expected retry=false, got true", tc.name)
		tbFailIf(t, gotErr == nil, "%s: expected non-nil error", tc.name)
		_, ok, gErr := st.GetInFlightRun(tc.runID)
		tbFailIf(t, gErr != nil || ok, "%s: expected inflight row cleared, ok=%v err=%v", tc.name, ok, gErr)
		tbFailIf(t, retryState.rec.attachRunID != "", "%s: expected attachRunID cleared, got %q", tc.name, retryState.rec.attachRunID)
		lane.cancelMu.Lock()
		activeID := lane.activeRunnerRunID
		lane.cancelMu.Unlock()
		tbFailIf(t, activeID != "", "%s: expected lane activeRunnerRunID released, got %q", tc.name, activeID)
	}
}
