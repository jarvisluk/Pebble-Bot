package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type drainTestHarness struct {
	started, release chan struct{}
	once             sync.Once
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
	store, reg := tbVal(state.NewStore(stateFile))(t), harness.NewRegistry()
	reg.Register(dh)
	httpEnabled, meshEnabled := false, false
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, HTTP: config.HTTPConfig{Enabled: &httpEnabled}, Mesh: &config.MeshConfig{Enabled: &meshEnabled}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: dh.Kind()}}}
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
	t.Parallel()
	dh := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
	h, cfgPath := newServeDrainTestHub(t, dh)
	parentCtx, parentCancel := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	go func() {
		_, err := runServeWithDrain(parentCtx, h, cfgPath, 5*time.Second, nil)
		serveDone <- err
	}()
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "ops", "important work", hub.SendOptions{Source: "web"})
		turnDone <- err
	}()
	<-dh.started
	parentCancel()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.IsDraining() {
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, !h.IsDraining(), "expected Hub to enter drain mode on shutdown")
	if _, err := h.SendAsync("ops", "rejected-during-drain", hub.SendOptions{Source: "web"}); !errors.Is(err, hub.ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining during shutdown drain, got %v", err)
	}
	select {
	case err := <-serveDone:
		t.Fatalf("runServeWithDrain returned before in-flight turn finished: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	close(dh.release)
	tbMustf(t, <-turnDone, "in-flight turn failed during graceful drain: %v")
	select {
	case err := <-serveDone:
		tbFailIf(t, err != nil, "runServeWithDrain returned error: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("runServeWithDrain did not finish after in-flight turn completed")
	}
}
func TestRunServeDrainImmediateAndSecondSignalAbort(t *testing.T) {
	t.Parallel()
	t.Run(
		"zero_timeout_returns_immediately",
		func(t *testing.T) {
			dh := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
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
				tbFailIf(t, err != nil, "runServeWithDrain(0) error: %v", err)
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("zero drain timeout took %s, want immediate shutdown", elapsed)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("runServeWithDrain(0) did not return immediately")
			}
		},
	)
	t.Run(
		"second_signal_abort_unblocks_drain_immediately",
		func(t *testing.T) {
			dh := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
			defer close(dh.release)
			h, cfgPath := newServeDrainTestHub(t, dh)
			parentCtx, parentCancel := context.WithCancel(context.Background())
			abortCh, serveDone := make(chan struct{}), make(chan error, 1)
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
			tbFailNowIf(t, !h.IsDraining(), "expected hub draining before second signal abort")
			start := time.Now()
			close(abortCh)
			select {
			case err := <-serveDone:
				tbFailIf(t, err != nil, "runServeWithDrain abort error: %v", err)
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("second signal abort took %s, expected immediate exit", elapsed)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("runServeWithDrain did not abort promptly on second signal")
			}
		},
	)
	t.Run(
		"bounded_timeout_forces_shutdown",
		func(t *testing.T) {
			dh := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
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
				tbFailIf(t, err != nil, "runServeWithDrain bounded timeout error: %v", err)
				if elapsed := time.Since(start); elapsed < 100*time.Millisecond || elapsed > 3*time.Second {
					t.Fatalf("bounded drain elapsed = %s, want ~150ms", elapsed)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("runServeWithDrain did not exit after bounded drain timeout")
			}
		},
	)
}
func TestRunServeGracefulDrainWaitsForRoutineAndDetachesWorker(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner")
	workerStarted, workerRelease := make(chan struct{}), make(chan struct{})
	routineStarted, routineRelease := make(chan struct{}), make(chan struct{})
	var workerCanceled atomic.Int32
	rh := &mixedServeDrainHarness{
		kind: "servedrainmixed",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "worker-run") {
				close(workerStarted)
				select {
				case <-workerRelease:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-w1", Text: "worker-ok"}, nil
				case <-ctx.Done():
					workerCanceled.Add(1)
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
	rsrv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.151", Commit: "sd1", Registry: runnerReg}))(t, "NewServer: %v")
	rsrvCtx, rsrvCancel := context.WithCancel(context.Background())
	rsrvDone := make(chan error, 1)
	go func() { rsrvDone <- rsrv.Serve(rsrvCtx) }()
	defer func() {
		rsrvCancel()
		rsrv.Close()
		<-rsrvDone
	}()
	meta := rsrv.Meta()
	store, reg := tbVal(state.NewStore(stateFile))(t), harness.NewRegistry()
	reg.Register(rh)
	httpEnabled, meshEnabled := false, false
	cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, HTTP: config.HTTPConfig{Enabled: &httpEnabled}, Mesh: &config.MeshConfig{Enabled: &meshEnabled}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	h := hub.NewWithOptions(cfg, store, nil, reg, hub.HubOptions{RunnerClient: rc})
	t.Cleanup(func() {
		h.Close()
		_ = store.Close()
	})
	cfgPath := filepath.Join(tmp, "config", "bots.json")

	parentCtx, parentCancel := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	go func() {
		_, err := runServeWithDrain(parentCtx, h, cfgPath, 10*time.Second, nil)
		serveDone <- err
	}()

	_ = tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Worker", Prompt: "worker-run"}))(t)
	<-workerStarted
	rtTk := tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Routine", Prompt: "routine-run", ManagedDelivery: true}))(t)
	<-routineStarted

	parentCancel()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.IsDraining() {
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, !h.IsDraining(), "expected hub to enter drain mode")
	select {
	case err := <-serveDone:
		t.Fatalf("runServeWithDrain returned early while routine still active: %v", err)
	case <-time.After(80 * time.Millisecond):
	}

	close(routineRelease)
	select {
	case err := <-serveDone:
		tbFailIf(t, err != nil, "runServeWithDrain error: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("runServeWithDrain did not transition to detach and exit after routine finished")
	}
	gotRt, ok, _ := store.GetBotTask(rtTk.ID)
	tbFailIf(t, !ok || gotRt.Status != state.TaskStatusCompleted, "routine should finish cleanly during drain, got ok=%v status=%s err=%q", ok, gotRt.Status, gotRt.Error)
	tbFailIf(t, workerCanceled.Load() != 0, "detachable worker must survive shutdown without cancellation")
	close(workerRelease)
}

type mixedServeDrainHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (m *mixedServeDrainHarness) Kind() string                             { return m.kind }
func (m *mixedServeDrainHarness) Label() string                            { return m.kind }
func (m *mixedServeDrainHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (m *mixedServeDrainHarness) Close()                                   {}
func (m *mixedServeDrainHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return m.fn(ctx, opts)
}

func TestWaitShutdownComponentBoundsHungWait(t *testing.T) {
	t.Parallel()
	if !waitShutdownComponent("fast", 200*time.Millisecond, func() {}) {
		t.Fatal("expected fast shutdown component to complete before timeout")
	}
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	if waitShutdownComponent("hung", 40*time.Millisecond, func() { <-block }) {
		t.Fatal("expected hung shutdown component to time out rather than wedge shutdown")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("hung shutdown component took %s, want bounded timeout", elapsed)
	}
}

func TestRunServeHandoverDuringGracefulDrain(t *testing.T) {
	t.Parallel()
	// Allocate a free ephemeral port (never touching 3789).
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	newHTTPHub := func(dh *drainTestHarness) (*hub.Hub, string) {
		tmp := t.TempDir()
		stateFile := filepath.Join(tmp, "state", "sessions.json")
		store, reg := tbVal(state.NewStore(stateFile))(t), harness.NewRegistry()
		tbMust(t, store.SetMeta("sync_host_id", "handover-host-1"))
		reg.Register(dh)
		httpEnabled, meshEnabled := true, false
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			HTTP:        config.HTTPConfig{Enabled: &httpEnabled, Host: "127.0.0.1", Port: port, APIToken: "handover-tok"},
			Mesh:        &config.MeshConfig{Enabled: &meshEnabled},
			Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: dh.Kind()}},
		}
		h := hub.New(cfg, store, nil, reg)
		t.Cleanup(func() { h.Close() })
		return h, filepath.Join(tmp, "config", "bots.json")
	}

	dh1 := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
	h1, cfgPath1 := newHTTPHub(dh1)
	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() {
		_, serr := runServeWithDrain(ctx1, h1, cfgPath1, 10*time.Second, nil)
		done1 <- serr
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: time.Second}
	waitHTTPReady := func(wantDraining bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for time.Now().Before(deadline) {
			req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/meta", nil)
			req.Header.Set("Authorization", "Bearer handover-tok")
			if resp, rerr := client.Do(req); rerr == nil {
				draining := resp.Header.Get("X-Pebble-Draining") == "1"
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK && draining == wantDraining {
					return
				}
			}
			<-ticker.C
		}
		t.Fatalf("timed out waiting for %s/api/meta (wantDraining=%v)", baseURL, wantDraining)
	}
	waitHTTPReady(false)

	// Start an in-flight turn on Server 1 so shutdown enters graceful drain while still holding port.
	turnDone := make(chan error, 1)
	go func() {
		_, terr := h1.Send(context.Background(), "ops", "in-flight work", hub.SendOptions{Source: "web"})
		turnDone <- terr
	}()
	<-dh1.started

	// Trigger Server 1 graceful drain.
	cancel1()
	waitHTTPReady(true)

	// Launch Server 2 on the EXACT SAME port while Server 1 is still draining!
	dh2 := &drainTestHarness{started: make(chan struct{}), release: make(chan struct{})}
	defer close(dh2.release)
	h2, cfgPath2 := newHTTPHub(dh2)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() {
		_, serr := runServeWithDrain(ctx2, h2, cfgPath2, 2*time.Second, nil)
		done2 <- serr
	}()

	// Give Server 2 a moment to hit EADDRINUSE and wait on Server 1's drain header.
	select {
	case serr := <-done2:
		t.Fatalf("Server 2 exited prematurely during Server 1 drain: %v", serr)
	case <-time.After(250 * time.Millisecond):
	}

	// Finish Server 1's in-flight turn; Server 1 should complete drain and release port.
	close(dh1.release)
	tbMustf(t, <-turnDone, "Server 1 in-flight turn failed: %v")
	select {
	case serr := <-done1:
		tbFailIf(t, serr != nil, "Server 1 exited with error: %v", serr)
	case <-time.After(5 * time.Second):
		t.Fatal("Server 1 did not finish shutting down")
	}

	// Server 2 must now automatically acquire the port and serve /api/meta as non-draining.
	waitHTTPReady(false)

	cancel2()
	select {
	case serr := <-done2:
		tbFailIf(t, serr != nil, "Server 2 exited with error: %v", serr)
	case <-time.After(5 * time.Second):
		t.Fatal("Server 2 did not shut down cleanly")
	}
}
