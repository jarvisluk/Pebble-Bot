package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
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

type desktopWorkerFakeHarness struct {
	kind    string
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	calls   []harness.RunOptions
}

func (d *desktopWorkerFakeHarness) Kind() string { return d.kind }

func (d *desktopWorkerFakeHarness) Label() string { return d.kind }

func (d *desktopWorkerFakeHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (d *desktopWorkerFakeHarness) Close() {}

func (d *desktopWorkerFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	d.mu.Lock()
	d.calls = append(d.calls, opts)
	started := d.started
	release := d.release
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
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "desk_eph",
		Text:      "clicked submit",
	}, nil
}

func TestRunDesktopTaskRequiresDesktopModel(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	fakeH := &desktopWorkerFakeHarness{kind: "opencode"}
	reg := harness.NewRegistry()
	reg.Register(fakeH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "",
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops",
				Workspace: filepath.Join(tmp, "workspaces", "ops"),
				Harness:   "opencode",
				Model:     "anthropic/claude-opus-4-6",
			},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	_, err = h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID: "ops",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "open example.com",
	})
	if !errors.Is(err, ErrDesktopModelNotConfigured) {
		t.Fatalf("expected ErrDesktopModelNotConfigured, got %v", err)
	}
	fakeH.mu.Lock()
	calls := len(fakeH.calls)
	fakeH.mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected zero harness invocations when desktopModel is unset, got %d", calls)
	}
}

func TestRunDesktopTaskOverrideGuardAndInterrupt(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	mainH := &desktopWorkerFakeHarness{kind: "claude"}
	deskH := &desktopWorkerFakeHarness{
		kind:    "opencode",
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(mainH)
	reg.Register(deskH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "claude", Model: "opus"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	type taskOut struct {
		res *harness.TurnResult
		err error
	}
	done := make(chan taskOut, 1)
	go func() {
		res, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Goal:   "open Safari",
			App:    "Safari",
		})
		done <- taskOut{res, err}
	}()
	<-deskH.started

	if activeBot := h.ActiveDesktopTaskBot("local"); activeBot != "ops" {
		t.Fatalf("expected ActiveDesktopTaskBot=ops, got %q", activeBot)
	}

	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Goal:   "nested call",
	}); !errors.Is(err, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy, got %v", err)
	}

	interrupted, err := h.Interrupt("ops")
	if err != nil || !interrupted {
		t.Fatalf("expected Interrupt=true, got %v err=%v", interrupted, err)
	}
	out := <-done
	if !errors.Is(out.err, context.Canceled) {
		t.Fatalf("expected context.Canceled after Interrupt, got %v", out.err)
	}
	if activeBot := h.ActiveDesktopTaskBot("local"); activeBot != "" {
		t.Fatalf("expected active desktop task cleared after exit, got %q", activeBot)
	}

	deskH.mu.Lock()
	deskH.started = nil
	deskH.release = nil
	deskH.mu.Unlock()

	res, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID: "ops",
		Goal:  "click button",
	})
	if err != nil || res.Text != "clicked submit" {
		t.Fatalf("RunDesktopTask failed: res=%+v err=%v", res, err)
	}

	deskH.mu.Lock()
	lastCall := deskH.calls[len(deskH.calls)-1]
	deskH.mu.Unlock()
	if !lastCall.Ephemeral || lastCall.Bot.Harness != "opencode" || lastCall.Bot.Model != "anthropic/claude-haiku-4-5" {
		t.Fatalf("unexpected desktop worker RunOptions: %+v", lastCall)
	}
	if lastCall.ExtraEnv["PEBBLE_MCP_ROLE"] != "computer_use" || lastCall.MCPEnv["PEBBLE_MCP_ROLE"] != "computer_use" {
		t.Fatalf("expected PEBBLE_MCP_ROLE=computer_use in env, got extra=%v mcp=%v", lastCall.ExtraEnv, lastCall.MCPEnv)
	}
	if lastCall.PlatformInstructionsPath != "" {
		t.Fatalf("expected computer_use worker to skip full PEBBLE.md injection, got %q", lastCall.PlatformInstructionsPath)
	}
	if lastCall.Bot.Workspace == cfg.Bots[0].Workspace || lastCall.Bot.Workspace == "" {
		t.Fatalf("expected desktop worker to run in isolated scratch dir, got %q (bot workspace=%q)", lastCall.Bot.Workspace, cfg.Bots[0].Workspace)
	}
	if _, statErr := os.Stat(lastCall.Bot.Workspace); !os.IsNotExist(statErr) {
		t.Fatalf("expected scratch workdir %q to be cleaned up after completion", lastCall.Bot.Workspace)
	}
	if res.Provider != "opencode" || res.Model != "anthropic/claude-haiku-4-5" {
		t.Fatalf("expected returned provider/model to reflect desktop worker, got provider=%q model=%q", res.Provider, res.Model)
	}
}

func TestRunDesktopTaskBrowserModeAndIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	deskBlocking := &desktopWorkerFakeHarness{
		kind:    "opencode",
		started: make(chan struct{}),
		release: make(chan struct{}),
	}

	modeAwareH := &modeAwareFakeHarness{inner: deskBlocking}
	reg := harness.NewRegistry()
	reg.Register(modeAwareH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{
				ID:          "ops",
				Name:        "Ops",
				Workspace:   filepath.Join(tmp, "workspaces", "ops"),
				Harness:     "opencode",
				Model:       "anthropic/claude-opus-4-6",
				BrowserMode: "isolated",
			},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	closedCh := make(chan string, 4)
	h.closeBrowserSessionFn = func(sess string) {
		closedCh <- sess
	}

	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID: "ops",
		Mode:  "invalid",
		Goal:  "check page",
	}); err == nil || !strings.Contains(err.Error(), "invalid mode") {
		t.Fatalf("expected invalid mode error, got %v", err)
	}

	deskDone := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Mode:   DesktopTaskModeDesktop,
			Goal:   "hold visible screen",
		})
		deskDone <- rerr
	}()
	<-deskBlocking.started

	if active := h.ActiveDesktopTaskBot("local"); active != "ops" {
		t.Fatalf("expected visible desktop lock held by ops, got %q", active)
	}

	browserDone := make(chan *harness.TurnResult, 2)
	browserErrs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
				BotID: "ops",
				Mode:  DesktopTaskModeBrowser,
				Goal:  "extract pricing table",
			})
			browserErrs <- rerr
			browserDone <- res
		}()
	}
	wg.Wait()
	close(browserErrs)
	close(browserDone)

	close(deskBlocking.release)
	if err := <-deskDone; err != nil {
		t.Fatalf("visible desktop task failed: %v", err)
	}

	for rerr := range browserErrs {
		if rerr != nil {
			t.Fatalf("browser-mode desktop task failed: %v", rerr)
		}
	}
	for res := range browserDone {
		if res.Provider != "opencode" || res.Model != "anthropic/claude-haiku-4-5" {
			t.Fatalf("expected browser-mode task to use cheap desktop model, got %+v", res)
		}
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected screen lock cleared after desktop exit, got %q", active)
	}

	modeAwareH.mu.Lock()
	calls := append([]harness.RunOptions(nil), modeAwareH.browserCalls...)
	modeAwareH.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected 2 browser-mode calls, got %d", len(calls))
	}
	sessions := map[string]bool{}
	for _, c := range calls {
		if c.PlatformInstructionsPath != "" {
			t.Fatalf("expected empty PlatformInstructionsPath for browser worker, got %q", c.PlatformInstructionsPath)
		}
		if c.ExtraEnv["PEBBLE_MCP_ROLE"] != "computer_use" {
			t.Fatalf("expected PEBBLE_MCP_ROLE=computer_use, got %v", c.ExtraEnv)
		}
		sess := c.ExtraEnv["AGENT_BROWSER_SESSION"]
		if !strings.HasPrefix(sess, "bot-ops-") {
			t.Fatalf("expected per-task AGENT_BROWSER_SESSION with prefix bot-ops-, got %q", sess)
		}
		if _, hasProf := c.ExtraEnv["AGENT_BROWSER_PROFILE"]; hasProf {
			t.Fatalf("expected browser-mode task to skip shared AGENT_BROWSER_PROFILE lock, got %v", c.ExtraEnv)
		}
		if !strings.Contains(c.Prompt, "[Computer Use Worker · Browser]") {
			t.Fatalf("expected browser worker prompt header, got:\n%s", c.Prompt)
		}
		if c.Bot.Workspace == cfg.Bots[0].Workspace {
			t.Fatalf("expected isolated temp workdir, got main bot workspace %q", c.Bot.Workspace)
		}
		sessions[sess] = true
	}
	if len(sessions) != 2 {
		t.Fatalf("expected distinct per-task browser sessions, got %v", sessions)
	}

	closed := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for len(closed) < 2 {
		select {
		case s := <-closedCh:
			closed[s] = true
		case <-deadline:
			t.Fatalf("timed out waiting for browser session cleanup; closed=%v want=%v", closed, sessions)
		}
	}
	for s := range sessions {
		if !closed[s] {
			t.Fatalf("expected session %q to be closed, closed=%v", s, closed)
		}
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
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: "browser_eph",
			Text:      "extracted pricing",
		}, nil
	}
	return m.inner.RunTurn(ctx, opts)
}

func TestRunDesktopTaskRemoteBrowserSessionIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	fakeH := &desktopWorkerFakeHarness{kind: "opencode"}
	reg := harness.NewRegistry()
	reg.Register(fakeH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{
				ID:            "ops",
				Name:          "Ops",
				Workspace:     filepath.Join(tmp, "workspaces", "ops"),
				Harness:       "opencode",
				BrowserMode:   "isolated",
				DesktopTarget: "remote-mac",
			},
		},
	}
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
			_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
				BotID: "ops",
				Mode:  DesktopTaskModeBrowser,
				Goal:  "read remote dashboard",
			})
			errs <- rerr
		}()
	}
	wg.Wait()
	close(errs)
	for rerr := range errs {
		if rerr != nil {
			t.Fatalf("remote browser task failed: %v", rerr)
		}
	}

	fakeH.mu.Lock()
	calls := append([]harness.RunOptions(nil), fakeH.calls...)
	fakeH.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected 2 remote browser calls, got %d", len(calls))
	}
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
	if len(sessions) != 2 {
		t.Fatalf("expected 2 distinct remote browser sessions, got %v", sessions)
	}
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
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	slowH := &slowExitDesktopHarness{
		started:  make(chan harness.RunOptions, 1),
		exitGate: make(chan struct{}),
		writeErr: make(chan error, 1),
	}
	reg := harness.NewRegistry()
	reg.Register(slowH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(runCtx, DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Goal:   "open settings",
		})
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
		st := h.Desktop().ScreenState("local")
		if st.Owner == desktop.OwnerAI && st.TaskID == wantTaskID {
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
		if !errors.Is(rerr, context.Canceled) {
			t.Fatalf("expected context.Canceled from RunDesktopTask, got %v", rerr)
		}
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
		if werr != nil {
			t.Fatalf("exiting harness failed writing to cuWorkdir (cleanup raced): %v", werr)
		}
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
	if err != nil {
		t.Fatal(err)
	}
	deskH := &desktopWorkerFakeHarness{
		kind:    "opencode",
		started: make(chan struct{}),
	}
	modeAwareH := &modeAwareFakeHarness{inner: deskH}
	reg := harness.NewRegistry()
	reg.Register(modeAwareH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	h.Desktop().SetControlLeaseTTL(5 * time.Second)
	h.closeBrowserSessionFn = func(string) {}

	if _, err := h.Desktop().ClaimControl("local", "viewer-1", "MacBook", false); err != nil {
		t.Fatalf("ClaimControl: %v", err)
	}

	// Browser mode must NOT be blocked by a manual screen lease.
	browserRes, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeBrowser,
		Goal:   "scrape status",
	})
	if err != nil || browserRes.Text != "extracted pricing" {
		t.Fatalf("expected browser mode to bypass WaitHumanYield, res=%+v err=%v", browserRes, err)
	}

	// Desktop mode MUST block until human releases the manual control lease.
	type taskOut struct {
		res *harness.TurnResult
		err error
	}
	done := make(chan taskOut, 1)
	go func() {
		res, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Mode:   DesktopTaskModeDesktop,
			Goal:   "click button",
		})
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
		if out.err != nil || out.res == nil || out.res.Text != "clicked submit" {
			t.Fatalf("desktop task after ReleaseControl failed: res=%+v err=%v", out.res, out.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("desktop task did not unblock after human released control lease")
	}

	// Context cancellation while waiting on human lease must abort cleanly without starting worker.
	if _, err := h.Desktop().ClaimControl("local", "viewer-2", "iPad", false); err != nil {
		t.Fatalf("ClaimControl viewer-2: %v", err)
	}
	defer h.Desktop().ReleaseControl("local", "viewer-2")

	cancelCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := h.RunDesktopTask(cancelCtx, DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "should cancel while human holds screen",
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while human holds lease, got %v", err)
	}
	if active := h.ActiveDesktopTaskBot("local"); active != "" {
		t.Fatalf("expected no leaked desktop lock after cancelled wait, got %q", active)
	}
}

func TestRunDesktopTaskPhysicalUserIdleGate(t *testing.T) {
	prevMin := desktopPhysicalIdleMinNs.Swap(int64(200 * time.Millisecond))
	prevPoll := desktopPhysicalIdlePollNs.Swap(int64(15 * time.Millisecond))
	t.Cleanup(func() {
		desktopPhysicalIdleMinNs.Store(prevMin)
		desktopPhysicalIdlePollNs.Store(prevPoll)
	})

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	deskH := &desktopWorkerFakeHarness{
		kind:    "opencode",
		started: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(deskH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Desktop:        config.DesktopConfig{Mode: "native"},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	var idleNs atomic.Int64
	idleNs.Store(int64(20 * time.Millisecond))
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) {
		return time.Duration(idleNs.Load()), true
	})

	done := make(chan error, 1)
	go func() {
		_, rerr := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Target: "local",
			Mode:   DesktopTaskModeDesktop,
			Goal:   "open Finder",
		})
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
		if rerr != nil {
			t.Fatalf("RunDesktopTask failed after physical user became idle: %v", rerr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunDesktopTask did not proceed after physical user became idle")
	}

	// Active physical user + tight ctx timeout aborts cleanly.
	idleNs.Store(int64(10 * time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := h.RunDesktopTask(ctx, DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "should wait out",
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while physical user active, got %v", err)
	}
}

func TestRunDesktopTaskAsyncNonBlockingAndCleanup(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	deskH := &desktopWorkerFakeHarness{
		kind:    "opencode",
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(deskH)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	closedSessions := make(chan string, 2)
	h.closeBrowserSessionFn = func(sess string) {
		closedSessions <- sess
	}

	start := time.Now()
	res, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Mode:   DesktopTaskModeDesktop,
		Goal:   "export quarterly report",
		Async:  true,
	})
	if err != nil {
		t.Fatalf("RunDesktopTaskResult(async=true) failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("async desktop_task blocked for %v", elapsed)
	}
	if !res.Async || res.TaskID == "" || res.Status == "" || res.Target != "local" || res.Mode != DesktopTaskModeDesktop || res.Delivery != state.TaskDeliveryWake || res.Message == "" {
		t.Fatalf("unexpected async desktop task result: %+v", res)
	}

	select {
	case <-deskH.started:
	case <-time.After(3 * time.Second):
		t.Fatal("async desktop worker did not start")
	}

	if active := h.ActiveDesktopTaskBot("local"); active != "ops" {
		t.Fatalf("expected active desktop lock held by ops during async task, got %q", active)
	}
	if st := h.Desktop().ScreenState("local"); st.Owner != desktop.OwnerAI || st.TaskID != res.TaskID {
		t.Fatalf("expected OwnerAI with taskID=%q during async task, got %+v", res.TaskID, st)
	}
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Goal:   "conflicting task",
		Async:  true,
	}); !errors.Is(err, ErrDesktopTaskBusy) {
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
	if finished.Status != state.TaskStatusCompleted || finished.Output != "clicked submit" {
		t.Fatalf("unexpected finished async task: %+v", finished)
	}

	deadline := time.Now().Add(3 * time.Second)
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

	wakeDeadline := time.Now().Add(3 * time.Second)
	wokeParent := false
	for time.Now().Before(wakeDeadline) {
		deskH.mu.Lock()
		for _, c := range deskH.calls {
			if strings.Contains(c.Prompt, "[Task completed:") &&
				strings.Contains(c.Prompt, "clicked submit") &&
				strings.Contains(c.Prompt, "[Coordinator action:") {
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
	if !wokeParent {
		t.Fatalf("expected async desktop_task completion to wake parent bot session")
	}

	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeBrowser,
		Goal:     "bad delivery check",
		Async:    true,
		Delivery: "bogus",
	}); err == nil || !strings.Contains(err.Error(), "invalid delivery") {
		t.Fatalf("expected invalid delivery error, got %v", err)
	}

	deskH.mu.Lock()
	deskH.started = nil
	deskH.release = nil
	deskH.mu.Unlock()

	bRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID:    "ops",
		Target:   "local",
		Mode:     DesktopTaskModeBrowser,
		Goal:     "background page check",
		Async:    true,
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil || !bRes.Async || bRes.TaskID == "" || bRes.Mode != DesktopTaskModeBrowser || bRes.Delivery != state.TaskDeliveryReceipt {
		t.Fatalf("async browser task failed: res=%+v err=%v", bRes, err)
	}
	if _, err := h.WaitTask(context.Background(), bRes.TaskID); err != nil {
		t.Fatalf("WaitTask(browser %s): %v", bRes.TaskID, err)
	}
	select {
	case sess := <-closedSessions:
		if !strings.HasPrefix(sess, "bot-ops-") {
			t.Fatalf("unexpected closed browser session: %q", sess)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected async browser session to be closed after completion")
	}
}
