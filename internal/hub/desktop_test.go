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

	// Re-entrancy / concurrent task on same target must be rejected.
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Target: "local",
		Goal:   "nested call",
	}); !errors.Is(err, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy, got %v", err)
	}

	// Interrupt(botID) must cancel the in-flight isolated desktop worker.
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

	// Unblocked run verifies harness, model, and PEBBLE_MCP_ROLE=computer_use.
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

	// Wrap RunTurn so only visible desktop tasks block on release, proving
	// mode="browser" can run concurrently while visible desktop lock is held.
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

	closedCh := make(chan string, 4)
	h.closeBrowserSessionFn = func(sess string) {
		closedCh <- sess
	}

	// Invalid mode is rejected cleanly.
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID: "ops",
		Mode:  "invalid",
		Goal:  "check page",
	}); err == nil || !strings.Contains(err.Error(), "invalid mode") {
		t.Fatalf("expected invalid mode error, got %v", err)
	}

	// Start a blocking visible desktop task to verify mode="browser" does NOT contend on screen lock.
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

	// While visible desktop lock is actively held, two concurrent browser-mode tasks must succeed.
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

	// Both ephemeral browser sessions must be closed asynchronously on completion.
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

func (m *modeAwareFakeHarness) Kind() string                                { return m.inner.Kind() }
func (m *modeAwareFakeHarness) Label() string                               { return m.inner.Label() }
func (m *modeAwareFakeHarness) Models(ctx context.Context) ([]string, error) { return m.inner.Models(ctx) }
func (m *modeAwareFakeHarness) Close()                                      { m.inner.Close() }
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
