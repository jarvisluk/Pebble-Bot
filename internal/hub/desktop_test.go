package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"errors"
	"github.com/coder/websocket"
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

type desktopWorkerFakeHarness struct {
	kind             string
	started, release chan struct{}
	mu               sync.Mutex
	calls            []harness.RunOptions
}

func (d *desktopWorkerFakeHarness) Kind() string                             { return d.kind }
func (d *desktopWorkerFakeHarness) Label() string                            { return d.kind }
func (d *desktopWorkerFakeHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (d *desktopWorkerFakeHarness) Close()                                   {}
func (d *desktopWorkerFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	d.mu.Lock()
	d.calls = append(d.calls, opts)
	started, release := d.started, d.release
	d.mu.Unlock()
	if started != nil {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return &harness.TurnResult{BotID: opts.Bot.ID}, ctx.Err()
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "desk_eph", Text: "clicked submit"}, nil
}
func TestRunDesktopTaskRequiresDesktopModel(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	fakeH, reg := &desktopWorkerFakeHarness{kind: "opencode"}, harness.NewRegistry()
	reg.Register(fakeH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Model: "anthropic/claude-opus-4-6"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	_, err = h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Mode: DesktopTaskModeBrowser, Goal: "open example.com"})
	tbFailIf(t, !errors.Is(err, ErrDesktopModelNotConfigured), "expected ErrDesktopModelNotConfigured, got %v", err)
	fakeH.mu.Lock()
	calls := len(fakeH.calls)
	fakeH.mu.Unlock()
	tbFailIf(t, calls != 0, "expected zero harness invocations when desktopModel is unset, got %d", calls)
}
func TestRunDesktopTaskOverrideGuardAndInterrupt(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	mainH, deskH, reg := &desktopWorkerFakeHarness{kind: "claude"}, &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{}), release: make(chan struct{})}, harness.NewRegistry()
	reg.Register(mainH)
	reg.Register(deskH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "claude", Model: "opus"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	type taskOut struct {
		res *harness.TurnResult
		err error
	}
	done := make(chan taskOut, 1)
	go func() {
		res, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Goal: "open Safari", App: "Safari"})
		done <- taskOut{res, err}
	}()
	<-deskH.started
	if activeBot := h.ActiveDesktopTaskBot("local"); activeBot != "ops" {
		t.Fatalf("expected ActiveDesktopTaskBot=ops, got %q", activeBot)
	}
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Goal: "nested call"}); !errors.Is(err, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy, got %v", err)
	}
	interrupted, err := h.Interrupt("ops")
	tbFailIf(t, err != nil || !interrupted, "expected Interrupt=true, got %v err=%v", interrupted, err)
	if out := <-done; !errors.Is(out.err, context.Canceled) {
		t.Fatalf("expected context.Canceled after Interrupt, got %v", out.err)
	}
	if activeBot := h.ActiveDesktopTaskBot("local"); activeBot != "" {
		t.Fatalf("expected active desktop task cleared after exit, got %q", activeBot)
	}
	deskH.mu.Lock()
	deskH.started, deskH.release = nil, nil
	deskH.mu.Unlock()
	res, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Goal: "click button"})
	tbFailIf(t, err != nil || res.Text != "clicked submit", "RunDesktopTask failed: res=%+v err=%v", res, err)
	deskH.mu.Lock()
	lastCall := deskH.calls[len(deskH.calls)-1]
	deskH.mu.Unlock()
	tbFailIf(t, lastCall.Ephemeral || !lastCall.NoPool || lastCall.Bot.Harness != "opencode" || lastCall.Bot.Model != "anthropic/claude-haiku-4-5", "unexpected desktop worker RunOptions: %+v", lastCall)
	tbFailIf(t, lastCall.ExtraEnv["PEBBLE_MCP_ROLE"] != "computer_use" || lastCall.MCPEnv["PEBBLE_MCP_ROLE"] != "computer_use", "expected PEBBLE_MCP_ROLE=computer_use in env, got extra=%v mcp=%v", lastCall.ExtraEnv, lastCall.MCPEnv)
	tbFailIf(t, lastCall.PlatformInstructionsPath != "", "expected computer_use worker to skip full PEBBLE.md injection, got %q", lastCall.PlatformInstructionsPath)
	tbFailIf(t, lastCall.Bot.Workspace == cfg.Bots[0].Workspace || lastCall.Bot.Workspace == "", "expected desktop worker to run in isolated scratch dir, got %q (bot workspace=%q)", lastCall.Bot.Workspace, cfg.Bots[0].Workspace)
	if _, statErr := os.Stat(lastCall.Bot.Workspace); !os.IsNotExist(statErr) {
		t.Fatalf("expected scratch workdir %q to be cleaned up after completion", lastCall.Bot.Workspace)
	}
	tbFailIf(t, res.Provider != "opencode" || res.Model != "anthropic/claude-haiku-4-5", "expected returned provider/model to reflect desktop worker, got provider=%q model=%q", res.Provider, res.Model)
}
func TestRunDesktopTaskBrowserModeAndIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	deskBlocking := &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{}), release: make(chan struct{})}
	modeAwareH, reg := &modeAwareFakeHarness{inner: deskBlocking}, harness.NewRegistry()
	reg.Register(modeAwareH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Model: "anthropic/claude-opus-4-6", BrowserMode: "isolated"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	closedCh := make(chan string, 4)
	h.closeBrowserSessionFn = func(sess string) {
		closedCh <- sess
	}
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Mode: "invalid", Goal: "check page"}); err == nil || !strings.Contains(err.Error(), "invalid mode") {
		t.Fatalf("expected invalid mode error, got %v", err)
	}
	deskDone := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "hold visible screen"})
		deskDone <- rerr
	}()
	<-deskBlocking.started
	if active := h.ActiveDesktopTaskBot("local"); active != "ops" {
		t.Fatalf("expected visible desktop lock held by ops, got %q", active)
	}
	browserDone, browserErrs := make(chan *harness.TurnResult, 2), make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Mode: DesktopTaskModeBrowser, Goal: "extract pricing table"})
			browserErrs <- rerr
			browserDone <- res
		}()
	}
	wg.Wait()
	close(browserErrs)
	close(browserDone)
	close(deskBlocking.release)
	tbMustf(t, <-deskDone, "visible desktop task failed: %v")
	for rerr := range browserErrs {
		tbFailIf(t, rerr != nil, "browser-mode desktop task failed: %v", rerr)
	}
	for res := range browserDone {
		tbFailIf(t, res.Provider != "opencode" || res.Model != "anthropic/claude-haiku-4-5", "expected browser-mode task to use cheap desktop model, got %+v", res)
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected screen lock cleared after desktop exit, got %q", active)
	}
	modeAwareH.mu.Lock()
	calls := append([]harness.RunOptions(nil), modeAwareH.browserCalls...)
	modeAwareH.mu.Unlock()
	tbFailIf(t, len(calls) != 2, "expected 2 browser-mode calls, got %d", len(calls))
	sessions := map[string]bool{}
	for _, c := range calls {
		tbFailIf(t, c.PlatformInstructionsPath != "", "expected empty PlatformInstructionsPath for browser worker, got %q", c.PlatformInstructionsPath)
		tbFailIf(t, c.ExtraEnv["PEBBLE_MCP_ROLE"] != "computer_use", "expected PEBBLE_MCP_ROLE=computer_use, got %v", c.ExtraEnv)
		sess := c.ExtraEnv["AGENT_BROWSER_SESSION"]
		tbFailIf(t, !strings.HasPrefix(sess, "bot-ops-"), "expected per-task AGENT_BROWSER_SESSION with prefix bot-ops-, got %q", sess)
		if _, hasProf := c.ExtraEnv["AGENT_BROWSER_PROFILE"]; hasProf {
			t.Fatalf("expected browser-mode task to skip shared AGENT_BROWSER_PROFILE lock, got %v", c.ExtraEnv)
		}
		if !strings.Contains(c.Prompt, "[Computer Use Worker · Browser]") {
			t.Fatalf("expected browser worker prompt header, got:\n%s", c.Prompt)
		}
		tbFailIf(t, c.Bot.Workspace == cfg.Bots[0].Workspace, "expected isolated temp workdir, got main bot workspace %q", c.Bot.Workspace)
		sessions[sess] = true
	}
	tbFailIf(t, len(sessions) != 2, "expected distinct per-task browser sessions, got %v", sessions)
	closed, deadline := map[string]bool{}, time.After(2*time.Second)
	for len(closed) < 2 {
		select {
		case s := <-closedCh:
			closed[s] = true
		case <-deadline:
			t.Fatalf("timed out waiting for browser session cleanup; closed=%v want=%v", closed, sessions)
		}
	}
	for s := range sessions {
		tbFailIf(t, !closed[s], "expected session %q to be closed, closed=%v", s, closed)
	}
}

type modeAwareFakeHarness struct {
	inner        *desktopWorkerFakeHarness
	mu           sync.Mutex
	browserCalls []harness.RunOptions
}

func (m *modeAwareFakeHarness) Kind() string  { return m.inner.Kind() }
func (m *modeAwareFakeHarness) Label() string { return m.inner.Label() }
func (m *modeAwareFakeHarness) Models(ctx context.Context) ([]string, error) {
	return m.inner.Models(ctx)
}
func (m *modeAwareFakeHarness) Close() { m.inner.Close() }
func (m *modeAwareFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if strings.Contains(opts.Prompt, "[Computer Use Worker · Browser]") {
		m.mu.Lock()
		m.browserCalls = append(m.browserCalls, opts)
		m.mu.Unlock()
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "browser_eph", Text: "extracted pricing"}, nil
	}
	return m.inner.RunTurn(ctx, opts)
}
func TestRunDesktopTaskRemoteBrowserSessionIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, fakeH, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &desktopWorkerFakeHarness{kind: "opencode"}, harness.NewRegistry()
	reg.Register(fakeH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", BrowserMode: "isolated", DesktopTarget: "remote-mac"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	var localCloseCount atomic.Int32
	h.closeBrowserSessionFn = func(string) {
		localCloseCount.Add(1)
	}
	cancelNode := startFakeNodePoll(t, h, "remote-mac", "Remote Mac", []string{node.PermDesktop, node.PermExec})
	defer cancelNode()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Mode: DesktopTaskModeBrowser, Goal: "read remote dashboard"})
			errs <- rerr
		}()
	}
	wg.Wait()
	close(errs)
	for rerr := range errs {
		tbFailIf(t, rerr != nil, "remote browser task failed: %v", rerr)
	}
	fakeH.mu.Lock()
	calls := append([]harness.RunOptions(nil), fakeH.calls...)
	fakeH.mu.Unlock()
	tbFailIf(t, len(calls) != 2, "expected 2 remote browser calls, got %d", len(calls))
	sessions := map[string]bool{}
	for _, c := range calls {
		sess := c.ExtraEnv["AGENT_BROWSER_SESSION"]
		if !strings.HasPrefix(sess, "bot-ops-") {
			t.Fatalf("expected per-task AGENT_BROWSER_SESSION for remote browser task, got %q (env=%v)", sess, c.ExtraEnv)
		}
		if _, hasProf := c.ExtraEnv["AGENT_BROWSER_PROFILE"]; hasProf {
			t.Fatalf("expected remote browser task to skip shared AGENT_BROWSER_PROFILE, got %v", c.ExtraEnv)
		}
		if !strings.Contains(c.Prompt, "Target: remote-mac") || !strings.Contains(c.Prompt, "Browser session: "+sess) {
			t.Fatalf("expected remote target and browser session in prompt, got:\n%s", c.Prompt)
		}
		sessions[sess] = true
	}
	tbFailIf(t, len(sessions) != 2, "expected 2 distinct remote browser sessions, got %v", sessions)
	time.Sleep(40 * time.Millisecond)
	if localCloseCount.Load() != 0 {
		t.Fatalf("expected local closeBrowserSession not invoked for remote browser tasks, got %d calls", localCloseCount.Load())
	}
}

type slowExitDesktopHarness struct {
	started  chan harness.RunOptions
	exitGate chan struct{}
	writeErr chan error
}

func (s *slowExitDesktopHarness) Kind() string                             { return "opencode" }
func (s *slowExitDesktopHarness) Label() string                            { return "opencode" }
func (s *slowExitDesktopHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *slowExitDesktopHarness) Close()                                   {}
func (s *slowExitDesktopHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	s.started <- opts
	<-ctx.Done()
	<-s.exitGate
	err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "exit-marker.txt"), []byte("done"), 0o600)
	s.writeErr <- err
	return &harness.TurnResult{BotID: opts.Bot.ID}, ctx.Err()
}
func TestRunDesktopTaskBindsRealTaskIDAndSafeWorkdirCleanup(t *testing.T) {
	prevWait := cuWorkdirCleanupWaitNs.Swap(int64(40 * time.Millisecond))
	t.Cleanup(func() { cuWorkdirCleanupWaitNs.Store(prevWait) })
	tmp := t.TempDir()
	store, slowH, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &slowExitDesktopHarness{started: make(chan harness.RunOptions, 1), exitGate: make(chan struct{}), writeErr: make(chan error, 1)}, harness.NewRegistry()
	reg.Register(slowH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(runCtx, DesktopTaskRequest{BotID: "ops", Target: "local", Goal: "open settings"})
		runDone <- rerr
	}()
	var opts harness.RunOptions
	select {
	case opts = <-slowH.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop worker to start")
	}
	wantTaskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
	if wantTaskID == "" {
		t.Fatalf("expected PEBBLE_TASK_ID in worker env, got %v", opts.ExtraEnv)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := h.Desktop().ScreenState("local"); st.Owner == desktop.OwnerAI && st.TaskID == wantTaskID {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerAI || st.TaskID != wantTaskID {
		t.Fatalf("expected desktop coordinator lease bound to real taskID %q, got %+v", wantTaskID, st)
	}
	cancelRun()
	select {
	case rerr := <-runDone:
		tbFailIf(t, !errors.Is(rerr, context.Canceled), "expected context.Canceled from RunDesktopTask, got %v", rerr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RunDesktopTask to return after cancel")
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerIdle {
		t.Fatalf("expected desktop lease released after task return, got %+v", st)
	}
	cuDir := opts.Bot.Workspace
	if _, statErr := os.Stat(cuDir); statErr != nil {
		t.Fatalf("expected cuWorkdir %q to remain intact while harness is still exiting, got err=%v", cuDir, statErr)
	}
	close(slowH.exitGate)
	select {
	case werr := <-slowH.writeErr:
		tbFailIf(t, werr != nil, "exiting harness failed writing to cuWorkdir (cleanup raced): %v", werr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow harness exit")
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(cuDir); os.IsNotExist(statErr) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected cuWorkdir %q to be deleted after exiting harness finished", cuDir)
}
func TestRunDesktopTaskWaitHumanYieldBlocksUntilRelease(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	deskH := &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{})}
	modeAwareH, reg := &modeAwareFakeHarness{inner: deskH}, harness.NewRegistry()
	reg.Register(modeAwareH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.Desktop().SetControlLeaseTTL(5 * time.Second)
	h.closeBrowserSessionFn = func(string) {}
	tbMustf(t, tbDrop1(h.Desktop().ClaimControl("local", "viewer-1", "MacBook", false)), "ClaimControl: %v")
	browserRes, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "scrape status"})
	tbFailIf(t, err != nil || browserRes.Text != "extracted pricing", "expected browser mode to bypass WaitHumanYield, res=%+v err=%v", browserRes, err)
	type taskOut struct {
		res *harness.TurnResult
		err error
	}
	done := make(chan taskOut, 1)
	go func() {
		res, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "click button"})
		done <- taskOut{res, rerr}
	}()
	select {
	case <-deskH.started:
		t.Fatal("desktop AI task started while remote human viewer still held OwnerHumanManual lease")
	case <-time.After(80 * time.Millisecond):
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected active desktop lock not acquired while yielding to human, got %q", active)
	}
	h.Desktop().ReleaseControl("local", "viewer-1")
	select {
	case out := <-done:
		tbFailIf(t, out.err != nil || out.res == nil || out.res.Text != "clicked submit", "desktop task after ReleaseControl failed: res=%+v err=%v", out.res, out.err)
	case <-time.After(3 * time.Second):
		t.Fatal("desktop task did not unblock after human released control lease")
	}
	tbMustf(t, tbDrop1(h.Desktop().ClaimControl("local", "viewer-2", "iPad", false)), "ClaimControl viewer-2: %v")
	defer h.Desktop().ReleaseControl("local", "viewer-2")
	cancelCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := h.RunDesktopTask(cancelCtx, DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "should cancel while human holds screen"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while human holds lease, got %v", err)
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected no leaked desktop lock after cancelled wait, got %q", active)
	}
}
func TestRunDesktopTaskPhysicalUserIdleGate(t *testing.T) {
	prevMin, prevPoll := desktopPhysicalIdleMinNs.Swap(int64(200*time.Millisecond)), desktopPhysicalIdlePollNs.Swap(int64(15*time.Millisecond))
	t.Cleanup(func() {
		desktopPhysicalIdleMinNs.Store(prevMin)
		desktopPhysicalIdlePollNs.Store(prevPoll)
	})
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	deskH, reg := &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{})}, harness.NewRegistry()
	reg.Register(deskH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Desktop: config.DesktopConfig{Mode: "native"}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	var idleNs atomic.Int64
	idleNs.Store(int64(20 * time.Millisecond))
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return time.Duration(idleNs.Load()), true
	})
	done := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "open Finder"})
		done <- rerr
	}()
	select {
	case <-deskH.started:
		t.Fatal("desktop AI task grabbed physical desktop while local HID user was active")
	case <-time.After(70 * time.Millisecond):
	}
	idleNs.Store(int64(500 * time.Millisecond))
	select {
	case rerr := <-done:
		tbFailIf(t, rerr != nil, "RunDesktopTask failed after physical user became idle: %v", rerr)
	case <-time.After(3 * time.Second):
		t.Fatal("RunDesktopTask did not proceed after physical user became idle")
	}
	idleNs.Store(int64(10 * time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := h.RunDesktopTask(ctx, DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "should wait out"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while physical user active, got %v", err)
	}
}
func TestRunDesktopTaskAsyncNonBlockingAndCleanup(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	deskH, reg := &desktopWorkerFakeHarness{kind: "opencode", started: make(chan struct{}), release: make(chan struct{})}, harness.NewRegistry()
	reg.Register(deskH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	closedSessions := make(chan string, 2)
	h.closeBrowserSessionFn = func(sess string) {
		closedSessions <- sess
	}
	start := time.Now()
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "export quarterly report", Async: true})
	tbFailIf(t, err != nil, "RunDesktopTaskResult(async=true) failed: %v", err)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("async desktop_task blocked for %v", elapsed)
	}
	tbFailIf(t, !res.Async || res.TaskID == "" || res.Status == "" || res.Target != "local" || res.Mode != DesktopTaskModeDesktop || res.Delivery != state.TaskDeliveryWake || res.Message == "", "unexpected async desktop task result: %+v", res)
	select {
	case <-deskH.started:
	case <-time.After(10 * time.Second):
		t.Fatal("async desktop worker did not start")
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "ops" {
		t.Fatalf("expected active desktop lock held by ops during async task, got %q", active)
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerAI || st.TaskID != res.TaskID {
		t.Fatalf("expected OwnerAI with taskID=%q during async task, got %+v", res.TaskID, st)
	}
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Goal: "conflicting task", Async: true}); !errors.Is(err, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy while async desktop task holds screen, got %v", err)
	}
	deskH.mu.Lock()
	cuDir := deskH.calls[0].Bot.Workspace
	deskH.mu.Unlock()
	if _, statErr := os.Stat(cuDir); statErr != nil {
		t.Fatalf("expected cuWorkdir %q to exist while async worker runs, got %v", cuDir, statErr)
	}
	close(deskH.release)
	finished, err := h.WaitTask(context.Background(), res.TaskID)
	if err != nil {
		t.Fatalf("WaitTask(%s) failed: %v", res.TaskID, err)
	}
	tbFailIf(t, finished.Status != state.TaskStatusCompleted || finished.Output != "clicked submit", "unexpected finished async task: %+v", finished)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.ActiveDesktopTaskBot("local") == "" && h.Desktop().ScreenState("local").Owner == desktop.OwnerIdle {
			if _, statErr := os.Stat(cuDir); os.IsNotExist(statErr) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected active desktop lock released after async completion, got %q", active)
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerIdle {
		t.Fatalf("expected OwnerIdle after async completion, got %+v", st)
	}
	if _, statErr := os.Stat(cuDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected cuWorkdir %q removed after async completion", cuDir)
	}
	wakeDeadline, wokeParent := time.Now().Add(10*time.Second), false
	for time.Now().Before(wakeDeadline) {
		deskH.mu.Lock()
		for _, c := range deskH.calls {
			if strings.Contains(c.Prompt, "[Task completed:") && strings.Contains(c.Prompt, "clicked submit") && strings.Contains(c.Prompt, "[Coordinator action:") {
				wokeParent = true
				break
			}
		}
		deskH.mu.Unlock()
		if wokeParent {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailIf(t, !wokeParent, "expected async desktop_task completion to wake parent bot session")
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "bad delivery check", Async: true, Delivery: "bogus"}); err == nil || !strings.Contains(err.Error(), "invalid delivery") {
		t.Fatalf("expected invalid delivery error, got %v", err)
	}
	deskH.mu.Lock()
	deskH.started, deskH.release = nil, nil
	deskH.mu.Unlock()
	bRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "background page check", Async: true, Delivery: state.TaskDeliveryReceipt})
	tbFailIf(t, err != nil || !bRes.Async || bRes.TaskID == "" || bRes.Mode != DesktopTaskModeBrowser || bRes.Delivery != state.TaskDeliveryReceipt, "async browser task failed: res=%+v err=%v", bRes, err)
	if _, err := h.WaitTask(context.Background(), bRes.TaskID); err != nil {
		t.Fatalf("WaitTask(browser %s): %v", bRes.TaskID, err)
	}
	select {
	case sess := <-closedSessions:
		tbFailIf(t, !strings.HasPrefix(sess, "bot-ops-"), "unexpected closed browser session: %q", sess)
	case <-time.After(10 * time.Second):
		t.Fatal("expected async browser session to be closed after completion")
	}
}

func TestDesktopBrowserModePromptAndHints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, fakeH, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &desktopWorkerFakeHarness{kind: "opencode"}, harness.NewRegistry()
	reg.Register(fakeH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Desktop: config.DesktopConfig{Mode: "native"}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.closeBrowserSessionFn = func(string) {}

	_, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "Sign in to portal"})
	tbMust(t, err)

	fakeH.mu.Lock()
	if len(fakeH.calls) != 1 {
		fakeH.mu.Unlock()
		t.Fatalf("expected 1 browser worker call, got %d", len(fakeH.calls))
	}
	prompt := fakeH.calls[0].Prompt
	fakeH.mu.Unlock()

	tbFailIf(t, strings.Contains(prompt, "or report that clearly for visible desktop takeover"), "browser prompt still has escape hatch:\n%s", prompt)
	tbFailIf(t, strings.Contains(prompt, "Do not lock or disturb"), "browser prompt still discourages headed login:\n%s", prompt)
	for _, want := range []string{"pebble browser --headed", "request_takeover(reason=...)", "waiting_takeover", "Done & Resume AI"} {
		tbFailIf(t, !strings.Contains(prompt, want), "browser prompt missing %q:\n%s", want, prompt)
	}

	busyErr := h.desktopTaskBusyError("local", "local", "ops")
	for _, want := range []string{`mode="browser"`, "virtual:<slot>", "send_card"} {
		tbFailIf(t, !strings.Contains(busyErr.Error(), want), "desktopTaskBusyError missing %q: %v", want, busyErr)
	}
	tbFailIf(t, !errors.Is(busyErr, ErrDesktopTaskBusy), "desktopTaskBusyError must wrap ErrDesktopTaskBusy: %v", busyErr)

	// Verify local physical desktop busy timeout wraps context.DeadlineExceeded with actionable recovery hints.
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return 0, true })
	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, idleErr := h.RunDesktopTaskResult(shortCtx, DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Click button"})
	if !errors.Is(idleErr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on busy local desktop, got %v", idleErr)
	}
	tbFailIf(t, !strings.Contains(idleErr.Error(), "send_card") || !strings.Contains(idleErr.Error(), `mode="browser"`), "expected actionable hint in local busy error, got %v", idleErr)
}

func TestDesktopSyncWaitTimeoutPreservesWaitingTakeover(t *testing.T) {
	t.Parallel()
	var h *Hub
	var turnNum atomic.Int32
	th := &taskTestHarness{
		kind: "desksyncwait",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if turnNum.Add(1) == 1 {
				taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]
				if _, ok := h.BeginTaskTakeover(taskID, "local", opts.Bot.ID, opts.Bot.Name, "Scan QR", "Chrome", "local"); !ok {
					return nil, errors.New("BeginTaskTakeover failed")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "waiting for QR scan"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "login completed"}, nil
		},
	}
	h, _ = newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.DesktopHarness, cfg.DesktopModel = "desksyncwait", "cheap-desktop"
	})

	callCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type syncOut struct {
		res *DesktopTaskResult
		err error
	}
	outCh := make(chan syncOut, 1)
	go func() {
		r, err := h.RunDesktopTaskResult(callCtx, DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Sign in via QR"})
		outCh <- syncOut{res: r, err: err}
	}()

	var taskID string
	waitForHubCondition(t, 3*time.Second, func() bool {
		list, err := h.ListTasks("ops", state.TaskListFilter{Limit: 10})
		if err != nil || len(list) == 0 {
			return false
		}
		taskID = list[0].ID
		return list[0].Status == state.TaskStatusWaitingTakeover && len(h.Desktop().ListTakeovers()) == 1
	}, "task parked in waiting_takeover")

	cancel()
	out := <-outCh
	res, err := out.res, out.err
	tbFailIf(t, err != nil, "expected nil error when sync wait expires while task is waiting_takeover, got %v", err)
	if res == nil || res.TaskID != taskID || res.Status != state.TaskStatusWaitingTakeover {
		t.Fatalf("expected waiting_takeover result for %s, got %+v", taskID, res)
	}

	tk, gErr := h.GetTask(res.TaskID)
	tbFailIf(t, gErr != nil || tk.Status != state.TaskStatusWaitingTakeover, "expected task to remain in waiting_takeover, got tk=%+v err=%v", tk, gErr)
	if len(h.Desktop().ListTakeovers()) != 1 {
		t.Fatalf("expected active takeover preserved, got %+v", h.Desktop().ListTakeovers())
	}

	tbFailNowIf(t, !h.Desktop().ResolveTakeover(h.Desktop().ListTakeovers()[0].ID, "QR scanned"), "ResolveTakeover failed")
	done, wErr := h.WaitTask(context.Background(), res.TaskID)
	tbFailIf(t, wErr != nil || done.Status != state.TaskStatusCompleted || done.Output != "login completed", "expected resumed task completion, got done=%+v err=%v", done, wErr)
}

func TestRunDesktopTaskSkipsLocalCUWorkdirWhenBrainIsRemote(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var remoteSeenWS atomic.Value
	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "opencode",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			remoteSeenWS.Store(opts.Bot.Workspace)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "remote desktop done"}, nil
		},
	})
	localHarness := &desktopWorkerFakeHarness{kind: "opencode"}
	hubA, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.DesktopHarness = "opencode"
		cfg.DesktopModel = "anthropic/claude-haiku-4-5"
		cfg.Node = &config.NodeConfig{ID: "local-hub", Name: "Local Hub"}
	})
	hubA.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	hubA.closeRemoteBrowserSessionFn = func(string, string) {}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		hubA.Nodes().ServeWS(r.Context(), c)
	})
	wsSrv := httptest.NewServer(mux)
	defer wsSrv.Close()

	// Remote node has PermAgent+PermDesktop and NO configured workspaces (fail-closed):
	// if desktop.go passed caller-local /tmp/pebble-cu-*, remote resolveTaskWorkdir would reject it.
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:          "remote-desk",
		Name:            "Remote Desk",
		BaseURL:         wsSrv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermDesktop},
		HarnessRegistry: remoteReg,
		Enabled:         true,
	})
	defer remoteAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := hubA.Nodes().Get("remote-desk")
		return ok && info.Connected
	}, "remote-desk WS node connected")

	res, err := hubA.RunDesktopTaskResult(ctx, DesktopTaskRequest{
		BotID:  "ops",
		Target: "remote-desk",
		Mode:   DesktopTaskModeBrowser,
		Goal:   "check remote browser",
	})
	tbFailIf(t, err != nil || res == nil || res.Status != state.TaskStatusCompleted, "RunDesktopTaskResult remote failed: res=%+v err=%v", res, err)
	tk, err := hubA.GetTask(res.TaskID)
	tbFailIf(t, err != nil || tk == nil, "GetTask failed: %v", err)
	tbFailIf(t, strings.Contains(tk.Workdir, "pebble-cu-"), "expected remote-brain desktop task not to receive caller-local pebble-cu-* workdir, got %q", tk.Workdir)
	dec, ok := hubA.GetTaskPlacement(res.TaskID)
	tbFailIf(t, !ok || dec.Mode != execplane.ModeRemoteSamePeer || dec.BrainIsLocal, "expected ModeRemoteSamePeer with BrainIsLocal=false, got ok=%v dec=%+v", ok, dec)
	gotWS, _ := remoteSeenWS.Load().(string)
	tbFailIf(t, gotWS == "" || strings.Contains(gotWS, "pebble-cu-"), "expected remote brain to use its own isolated scratch dir, got %q", gotWS)
}

func TestBotBrowserModeAttachSetsAutoConnectLocalAndRemote(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Direct botBrowserEnv check for attach mode and explicit override.
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	localH := &desktopWorkerFakeHarness{kind: "opencode"}
	reg := harness.NewRegistry()
	reg.Register(localH)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Node:           &config.NodeConfig{ID: "local-hub", Name: "Local Hub"},
		Bots: []config.BotConfig{
			{ID: "attach-bot", Name: "Attach Bot", Workspace: filepath.Join(tmp, "workspaces", "attach-bot"), Harness: "opencode", BrowserMode: "attach"},
			{ID: "iso-bot", Name: "Iso Bot", Workspace: filepath.Join(tmp, "workspaces", "iso-bot"), Harness: "opencode", BrowserMode: "isolated"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.closeBrowserSessionFn = func(string) {}
	h.closeRemoteBrowserSessionFn = func(string, string) {}

	envAttach := h.botBrowserEnv(config.BotConfig{ID: "attach-bot", BrowserMode: "attach"})
	tbFailIf(t, envAttach["PEBBLE_BROWSER_AUTO_CONNECT"] != "1", "expected PEBBLE_BROWSER_AUTO_CONNECT=1 in attach mode, got %+v", envAttach)
	if _, hasProf := envAttach["AGENT_BROWSER_PROFILE"]; hasProf {
		t.Fatalf("did not expect AGENT_BROWSER_PROFILE in attach mode: %+v", envAttach)
	}
	envOverride := h.botBrowserEnv(config.BotConfig{ID: "attach-bot", BrowserMode: "attach", Env: map[string]string{"PEBBLE_BROWSER_AUTO_CONNECT": "0"}})
	if _, exists := envOverride["PEBBLE_BROWSER_AUTO_CONNECT"]; exists {
		t.Fatalf("expected explicit PEBBLE_BROWSER_AUTO_CONNECT override not overwritten, got %+v", envOverride)
	}

	// 2. Local browser + desktop RunDesktopTaskResult with attach mode and isolated desktop mode.
	_, err := h.RunDesktopTaskResult(ctx, DesktopTaskRequest{BotID: "attach-bot", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "attach local browser"})
	tbMust(t, err)
	_, err = h.RunDesktopTaskResult(ctx, DesktopTaskRequest{BotID: "attach-bot", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "attach local desktop"})
	tbMust(t, err)
	_, err = h.RunDesktopTaskResult(ctx, DesktopTaskRequest{BotID: "iso-bot", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "isolated local desktop"})
	tbMust(t, err)

	localH.mu.Lock()
	tbFailIf(t, len(localH.calls) != 3, "expected 3 local desktop calls, got %d", len(localH.calls))
	localBrowserEnv := localH.calls[0].ExtraEnv
	localDesktopEnv := localH.calls[1].ExtraEnv
	localIsoDesktopEnv := localH.calls[2].ExtraEnv
	localH.mu.Unlock()
	tbFailIf(t, localBrowserEnv["PEBBLE_BROWSER_AUTO_CONNECT"] != "1", "expected local browser task PEBBLE_BROWSER_AUTO_CONNECT=1, got %v", localBrowserEnv)
	tbFailIf(t, localDesktopEnv["PEBBLE_BROWSER_AUTO_CONNECT"] != "1", "expected local desktop task PEBBLE_BROWSER_AUTO_CONNECT=1, got %v", localDesktopEnv)
	tbFailIf(t, localIsoDesktopEnv["AGENT_BROWSER_PROFILE"] != h.BrowserProfileDir("iso-bot"), "expected isolated local desktop task AGENT_BROWSER_PROFILE=%q, got %v", h.BrowserProfileDir("iso-bot"), localIsoDesktopEnv)
	tbFailIf(t, localIsoDesktopEnv["PEBBLE_BROWSER_AUTO_CONNECT"] != "", "did not expect PEBBLE_BROWSER_AUTO_CONNECT in isolated mode, got %v", localIsoDesktopEnv)

	// 3. Remote-brain WS node with attach mode must receive PEBBLE_BROWSER_AUTO_CONNECT=1.
	var remoteEnvMu sync.Mutex
	var remoteSeenEnvs []map[string]string
	remoteReg := harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "opencode",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			cp := make(map[string]string, len(opts.ExtraEnv))
			for k, v := range opts.ExtraEnv {
				cp[k] = v
			}
			remoteEnvMu.Lock()
			remoteSeenEnvs = append(remoteSeenEnvs, cp)
			remoteEnvMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "remote attach done"}, nil
		},
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWS(r.Context(), c)
	})
	wsSrv := httptest.NewServer(mux)
	defer wsSrv.Close()

	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:          "remote-attach-desk",
		Name:            "Remote Attach Desk",
		BaseURL:         wsSrv.URL,
		Permissions:     []string{node.PermAgent, node.PermExec, node.PermDesktop},
		HarnessRegistry: remoteReg,
		Enabled:         true,
	})
	defer remoteAgent.Close()

	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-attach-desk")
		return ok && info.Connected
	}, "remote-attach-desk WS node connected")

	res, err := h.RunDesktopTaskResult(ctx, DesktopTaskRequest{
		BotID:  "attach-bot",
		Target: "remote-attach-desk",
		Mode:   DesktopTaskModeBrowser,
		Goal:   "attach remote browser",
	})
	tbFailIf(t, err != nil || res == nil || res.Status != state.TaskStatusCompleted, "remote attach browser task failed: res=%+v err=%v", res, err)
	remoteEnvMu.Lock()
	tbFailIf(t, len(remoteSeenEnvs) != 1, "expected 1 remote attach call, got %d", len(remoteSeenEnvs))
	gotRemoteEnv := remoteSeenEnvs[0]
	remoteEnvMu.Unlock()
	tbFailIf(t, gotRemoteEnv["PEBBLE_BROWSER_AUTO_CONNECT"] != "1", "expected remote attach task PEBBLE_BROWSER_AUTO_CONNECT=1, got %v", gotRemoteEnv)
	if _, hasProf := gotRemoteEnv["AGENT_BROWSER_PROFILE"]; hasProf {
		t.Fatalf("did not expect local AGENT_BROWSER_PROFILE on remote attach task: %v", gotRemoteEnv)
	}
}

func TestDesktopAndBrowserPromptsIncludeAttachFirstHiDPIAndKeyboardFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, fakeH, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &desktopWorkerFakeHarness{kind: "opencode"}, harness.NewRegistry()
	reg.Register(fakeH)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots:           []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.closeBrowserSessionFn = func(string) {}

	_, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeBrowser, Goal: "Check dashboard"})
	tbMust(t, err)
	_, err = h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "ops", Target: "local", Mode: DesktopTaskModeDesktop, Goal: "Click form dropdown"})
	tbMust(t, err)

	fakeH.mu.Lock()
	tbFailIf(t, len(fakeH.calls) != 2, "expected 2 calls, got %d", len(fakeH.calls))
	browserPrompt := fakeH.calls[0].Prompt
	desktopPrompt := fakeH.calls[1].Prompt
	fakeH.mu.Unlock()

	for _, want := range []string{
		"pebble browser --auto-connect --pin-tab",
		"--cdp <endpoint>",
		"pebble browser doctor",
		"Do NOT spawn a blank/ephemeral",
		"pebble browser --headed --profile <dir>",
		"Form & Dropdown Keyboard Fallback",
		"`Tab`/`Shift+Tab`",
		"`ArrowUp`/`ArrowDown`",
		"`Escape`",
		"pebble browser press",
		"pebble gui press",
		"never call `request_takeover` for missed form/dropdown clicks",
	} {
		tbFailIf(t, !strings.Contains(browserPrompt, want), "browser prompt missing %q:\n%s", want, browserPrompt)
	}

	for _, want := range []string{
		"pebble browser --auto-connect --pin-tab",
		"pebble browser doctor",
		"pebble browser --headed --profile <dir>",
		"pebble gui snapshot --app <App> -i -c",
		"penetrates web/Electron AX subtrees",
		"--coord-space screenshot_pixel",
		"--image-width <W> --image-height <H>",
		"--coord-space window_logical",
		"Form & Dropdown Keyboard Fallback",
		"never call `request_takeover` for missed form/dropdown clicks",
	} {
		tbFailIf(t, !strings.Contains(desktopPrompt, want), "desktop prompt missing %q:\n%s", want, desktopPrompt)
	}
}
