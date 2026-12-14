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
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")

	started := make(chan struct{})
	allowFinish := make(chan struct{})
	var canceled atomic.Int32

	rh := &recoveryTestHarness{
		kind: "reattachfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnText != nil {
				opts.OnText("step-1 ")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			}
			if opts.OnText != nil {
				opts.OnText("step-2 done")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-reattach-1",
				Text:      "step-1 step-2 done",
			}, nil
		},
	}

	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{
		StateDir: runnerDir,
		Version:  "0.2.52",
		Commit:   "abc111",
		Registry: runnerReg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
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
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
			},
		}
		rc := runnerd.NewClient(runnerd.ClientOptions{
			StateDir:     runnerDir,
			MetaOverride: &meta,
		})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	h1, st1 := newHubInstance()
	if _, err := h1.SendAsync("forge", "deploy everything", SendOptions{Source: "http"}); err != nil {
		t.Fatalf("SendAsync: %v", err)
	}
	<-started
	time.Sleep(40 * time.Millisecond)

	h1.Close()
	_ = st1.Close()

	if canceled.Load() != 0 {
		t.Fatal("Hub.Close must detach from runnerd without canceling running turn")
	}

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
	if err != nil {
		t.Fatal(err)
	}
	userCount := 0
	foundTool := false
	for _, m := range msgs {
		if m.Role == "user" {
			userCount++
		}
		for _, tl := range m.Tools {
			if strings.Contains(tl, "read_file") {
				foundTool = true
			}
		}
		if m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown") {
			t.Fatalf("unexpected shutdown error message: %+v", m)
		}
	}
	if !foundTool {
		t.Fatalf("expected replayed read_file tool in committed messages, got %+v", msgs)
	}
	if userCount != 1 {
		t.Fatalf("expected exactly 1 user message, got %d (msgs=%+v)", userCount, msgs)
	}

	waitUntil(t, 3*time.Second, "inflight_runs cleared and runnerd acked", func() bool {
		rows, _ := st2.ListRunningInFlightRuns()
		if len(rows) != 0 {
			return false
		}
		runs, _ := h2.RunnerClient().ListRuns(context.Background())
		return len(runs) == 0
	})
}

func TestHubRestartSeamlessReattachWorkerTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")

	started := make(chan struct{})
	allowFinish := make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "taskreattachfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnToolUse != nil {
				opts.OnToolUse("run_command")
			}
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-task-1",
				Text:      "task completed across hub restart",
			}, nil
		},
	}

	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{
		StateDir: runnerDir,
		Version:  "0.2.52",
		Commit:   "abc222",
		Registry: runnerReg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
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
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
			},
		}
		rc := runnerd.NewClient(runnerd.ClientOptions{
			StateDir:     runnerDir,
			MetaOverride: &meta,
		})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	h1, st1 := newHubInstance()
	tk, err := h1.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:  "forge",
		Title:  "Long Worker",
		Prompt: "run long build",
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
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

	var (
		mu             sync.Mutex
		botPrompts     []string
		taskPrompts    []string
		botAttempt     int
		taskAttempt    int
		botStarted1    = make(chan struct{})
		taskStarted1   = make(chan struct{})
	)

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
					if opts.OnToolUse != nil {
						opts.OnToolUse("write_file")
					}
					close(taskStarted1)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt-task-rec",
					Text:      "task recovered cleanly",
				}, nil
			}
			botAttempt++
			cur := botAttempt
			botPrompts = append(botPrompts, opts.Prompt)
			mu.Unlock()
			if cur == 1 {
				if opts.OnToolUse != nil {
					opts.OnToolUse("edit_file")
				}
				close(botStarted1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-bot-rec",
				Text:      "bot recovered cleanly",
			}, nil
		},
	}

	newHubInstance := func() (*Hub, *state.Store) {
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(ch)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: ch.Kind()},
			},
		}
		h := New(cfg, st, nil, reg)
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	h1, st1 := newHubInstance()
	if _, err := h1.SendAsync("forge", "fix auth bug", SendOptions{Source: "http"}); err != nil {
		t.Fatalf("SendAsync: %v", err)
	}
	tk, err := h1.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:  "forge",
		Title:  "Worker Crash Test",
		Prompt: "refactor module",
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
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
	if len(botPrompts) != 2 || !strings.Contains(botPrompts[1], "edit_file") || !strings.Contains(botPrompts[1], "fix auth bug") {
		t.Fatalf("expected recovery prompt with edit_file context, got %+v", botPrompts)
	}
	if len(taskPrompts) != 2 || !strings.Contains(taskPrompts[1], "write_file") || !strings.Contains(taskPrompts[1], "refactor module") {
		t.Fatalf("expected task recovery prompt with write_file context, got %+v", taskPrompts)
	}
	mu.Unlock()

	msgs, _ := st2.ListMessages("forge", 20)
	userCount := 0
	for _, m := range msgs {
		if m.Role == "user" {
			userCount++
		}
		if m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown") {
			t.Fatalf("should not emit shutdown error during auto-recovery: %+v", m)
		}
	}
	if userCount != 1 {
		t.Fatalf("expected 1 user message (no duplicate on recovery), got %d", userCount)
	}
}

func TestCrashAutoRecoveryStopsAfterMaxAttempts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	st, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertInFlightRun(state.InFlightRun{
		RunID:         "turn:forge:exhausted",
		OwnerKind:     state.InFlightOwnerBot,
		OwnerID:       "forge",
		BotID:         "forge",
		SessionID:     "sess_1",
		TurnNum:       1,
		Prompt:        "doomed turn",
		Source:        "http",
		RecoveryCount: maxAutoRecoveries,
		Status:        state.InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}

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
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
		},
	}
	h := New(cfg, st, nil, reg)
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("expected 0 harness calls after max recoveries exhausted, got %d", calls.Load())
	}
	rows, _ := st.ListRunningInFlightRuns()
	if len(rows) != 0 {
		t.Fatalf("expected exhausted inflight row deleted, got %+v", rows)
	}
	msgs, _ := st.ListMessages("forge", 20)
	foundErr := false
	for _, m := range msgs {
		if m.Role == "system" && strings.Contains(m.Text, "interrupted by hub shutdown") {
			foundErr = true
		}
	}
	if !foundErr {
		t.Fatalf("expected shutdown error message once max recoveries exhausted, got %+v", msgs)
	}
}

func TestHubRestartSeamlessReattachDesktopTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")

	started := make(chan struct{})
	allowFinish := make(chan struct{})
	var (
		seenMu         sync.Mutex
		seenToken      string
		seenTimeoutSec int
		seenWorkdir    string
		canceled       atomic.Int32
	)

	rh := &recoveryTestHarness{
		kind: "deskreattach",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenMu.Lock()
			seenToken = opts.MCPEnv["PEBBLE_API_TOKEN"]
			seenTimeoutSec = opts.Bot.TimeoutSec
			seenWorkdir = opts.Bot.Workspace
			seenMu.Unlock()
			if opts.OnToolUse != nil {
				opts.OnToolUse("node_exec")
			}
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-desk-reattach-1",
				Text:      "desktop task completed across restart",
			}, nil
		},
	}

	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{
		StateDir: runnerDir,
		Version:  "0.2.83",
		Commit:   "def222",
		Registry: runnerReg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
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
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot:    tmp,
			SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:      stateFile,
			DesktopHarness: rh.Kind(),
			DesktopModel:   "m1",
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind(), TimeoutSec: config.LegacyDefaultBotTimeoutSec},
			},
		}
		rc := runnerd.NewClient(runnerd.ClientOptions{
			StateDir:     runnerDir,
			MetaOverride: &meta,
		})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	h1, st1 := newHubInstance()
	res, err := h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "forge",
		Target:   "local",
		Mode:     DesktopTaskModeDesktop,
		Goal:     "Verify desktop task survives hub restart",
		Async:    true,
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult: %v", err)
	}
	taskID := res.TaskID

	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for desktop task to start")
	}

	seenMu.Lock()
	tok := seenToken
	gotTimeout := seenTimeoutSec
	workdir := seenWorkdir
	seenMu.Unlock()
	if gotTimeout != 0 {
		t.Fatalf("expected desktop task to run with TimeoutSec=0 (no default 300s cap), got %d", gotTimeout)
	}
	if tok == "" {
		t.Fatal("expected PEBBLE_API_TOKEN to be issued for desktop task")
	}

	h1.Close()
	_ = st1.Close()

	if canceled.Load() != 0 {
		t.Fatalf("runnerd desktop run was canceled during hub shutdown")
	}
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

	if holder := h2.ActiveDesktopTaskBot("local"); holder != "forge" {
		t.Fatalf("expected recovered desktop lease held by forge, got %q", holder)
	}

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
	stateFile := filepath.Join(tmp, "state", "sessions.json")

	started1 := make(chan struct{})
	var calls atomic.Int32
	rh := &recoveryTestHarness{
		kind: "deskrecover",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := calls.Add(1)
			if n == 1 {
				if opts.OnToolUse != nil {
					opts.OnToolUse("node_exec")
				}
				close(started1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-desk-recover-2",
				Text:      "desktop auto-recovered:" + opts.Prompt,
			}, nil
		},
	}

	newHubInstance := func() (*Hub, *state.Store) {
		st, err := state.NewStore(stateFile)
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot:    tmp,
			SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:      stateFile,
			DesktopHarness: rh.Kind(),
			DesktopModel:   "m1",
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: rh.Kind()},
			},
		}
		h := New(cfg, st, nil, reg)
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	h1, st1 := newHubInstance()
	res, err := h1.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "forge",
		Target:   "local",
		Mode:     DesktopTaskModeDesktop,
		Goal:     "Continue Gemini check after restart",
		Async:    true,
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult: %v", err)
	}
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
