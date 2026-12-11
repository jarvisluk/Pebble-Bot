package cli

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type drainTestHarness struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (d *drainTestHarness) Kind() string                             { return "drainfake" }
func (d *drainTestHarness) Label() string                            { return "DrainFake" }
func (d *drainTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (d *drainTestHarness) Close()                                   {}
func (d *drainTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	d.once.Do(func() {
		if d.started != nil {
			close(d.started)
		}
	})
	select {
	case <-d.release:
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_drain", Text: "finished-cleanly"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func newServeDrainTestHub(t *testing.T, dh *drainTestHarness) (*hub.Hub, string) {
	t.Helper()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	store, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(dh)
	httpEnabled := false
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		HTTP:        config.HTTPConfig{Enabled: &httpEnabled},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: dh.Kind()},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	return h, filepath.Join(tmp, "config", "bots.json")
}

func TestShutdownDrainTimeoutEnvParsing(t *testing.T) {
	t.Setenv("PEBBLE_SHUTDOWN_DRAIN_SEC", "")
	if got := shutdownDrainTimeout(); got != 30*time.Second {
		t.Fatalf("empty env = %s, want 30s", got)
	}

	t.Setenv("PEBBLE_SHUTDOWN_DRAIN_SEC", "12")
	if got := shutdownDrainTimeout(); got != 12*time.Second {
		t.Fatalf("12 env = %s, want 12s", got)
	}

	t.Setenv("PEBBLE_SHUTDOWN_DRAIN_SEC", "0")
	if got := shutdownDrainTimeout(); got != 0 {
		t.Fatalf("0 env = %s, want 0", got)
	}

	t.Setenv("PEBBLE_SHUTDOWN_DRAIN_SEC", "-5")
	if got := shutdownDrainTimeout(); got != 0 {
		t.Fatalf("-5 env = %s, want 0", got)
	}

	t.Setenv("PEBBLE_SHUTDOWN_DRAIN_SEC", "not-a-number")
	if got := shutdownDrainTimeout(); got != 30*time.Second {
		t.Fatalf("invalid env = %s, want default 30s", got)
	}
}

func TestRunServeGracefulDrainWaitsForInFlightTurn(t *testing.T) {
	dh := &drainTestHarness{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	h, cfgPath := newServeDrainTestHub(t, dh)

	parentCtx, parentCancel := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	go func() {
		_, err := runServeWithDrain(parentCtx, h, cfgPath, 5*time.Second, nil)
		serveDone <- err
	}()

	// Start an in-flight turn on the hub.
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "important work", hub.SendOptions{Source: "web"})
		turnDone <- err
	}()
	<-dh.started

	// Trigger shutdown signal (parent context cancel).
	parentCancel()

	// Wait until Hub enters drain mode and rejects new external work.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.IsDraining() {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.IsDraining() {
		t.Fatal("expected Hub to enter drain mode on shutdown")
	}
	if _, err := h.SendAsync("ops", "rejected-during-drain", hub.SendOptions{Source: "web"}); !errors.Is(err, hub.ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining during shutdown drain, got %v", err)
	}

	// runServeWithDrain must stay blocked while the in-flight turn is running.
	select {
	case err := <-serveDone:
		t.Fatalf("runServeWithDrain returned before in-flight turn finished: %v", err)
	case <-time.After(60 * time.Millisecond):
	}

	// Release the in-flight turn: both the turn and runServeWithDrain must complete cleanly.
	close(dh.release)
	if err := <-turnDone; err != nil {
		t.Fatalf("in-flight turn failed during graceful drain: %v", err)
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("runServeWithDrain returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runServeWithDrain did not finish after in-flight turn completed")
	}
}

func TestRunServeDrainImmediateAndSecondSignalAbort(t *testing.T) {
	t.Run("zero_timeout_returns_immediately", func(t *testing.T) {
		dh := &drainTestHarness{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		defer close(dh.release)
		h, cfgPath := newServeDrainTestHub(t, dh)

		parentCtx, parentCancel := context.WithCancel(context.Background())
		serveDone := make(chan error, 1)
		go func() {
			_, err := runServeWithDrain(parentCtx, h, cfgPath, 0, nil)
			serveDone <- err
		}()

		go func() {
			_, _ = h.Send(context.Background(), "ops", "long work", hub.SendOptions{Source: "web"})
		}()
		<-dh.started

		start := time.Now()
		parentCancel()
		select {
		case err := <-serveDone:
			if err != nil {
				t.Fatalf("runServeWithDrain(0) error: %v", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("zero drain timeout took %s, want immediate shutdown", elapsed)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runServeWithDrain(0) did not return immediately")
		}
	})

	t.Run("second_signal_abort_unblocks_drain_immediately", func(t *testing.T) {
		dh := &drainTestHarness{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		defer close(dh.release)
		h, cfgPath := newServeDrainTestHub(t, dh)

		parentCtx, parentCancel := context.WithCancel(context.Background())
		abortCh := make(chan struct{})
		serveDone := make(chan error, 1)
		go func() {
			_, err := runServeWithDrain(parentCtx, h, cfgPath, 15*time.Second, abortCh)
			serveDone <- err
		}()

		go func() {
			_, _ = h.Send(context.Background(), "ops", "stuck work", hub.SendOptions{Source: "web"})
		}()
		<-dh.started

		parentCancel()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && !h.IsDraining() {
			time.Sleep(10 * time.Millisecond)
		}
		if !h.IsDraining() {
			t.Fatal("expected hub draining before second signal abort")
		}

		start := time.Now()
		close(abortCh)
		select {
		case err := <-serveDone:
			if err != nil {
				t.Fatalf("runServeWithDrain abort error: %v", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("second signal abort took %s, expected immediate exit", elapsed)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runServeWithDrain did not abort promptly on second signal")
		}
	})

	t.Run("bounded_timeout_forces_shutdown", func(t *testing.T) {
		dh := &drainTestHarness{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		defer close(dh.release)
		h, cfgPath := newServeDrainTestHub(t, dh)

		parentCtx, parentCancel := context.WithCancel(context.Background())
		serveDone := make(chan error, 1)
		go func() {
			_, err := runServeWithDrain(parentCtx, h, cfgPath, 150*time.Millisecond, nil)
			serveDone <- err
		}()

		go func() {
			_, _ = h.Send(context.Background(), "ops", "slow work", hub.SendOptions{Source: "web"})
		}()
		<-dh.started

		start := time.Now()
		parentCancel()
		select {
		case err := <-serveDone:
			if err != nil {
				t.Fatalf("runServeWithDrain bounded timeout error: %v", err)
			}
			if elapsed := time.Since(start); elapsed < 100*time.Millisecond || elapsed > 3*time.Second {
				t.Fatalf("bounded drain elapsed = %s, want ~150ms", elapsed)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("runServeWithDrain did not exit after bounded drain timeout")
		}
	})
}
