package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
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
		return ok && claims.BotID == "forge" && claims.TaskID == taskID && claims.Role == "computer_use"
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
