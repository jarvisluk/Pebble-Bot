package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestTailcatStartupFailureBackoffRetryAndExitClearsReady(t *testing.T) {
	origInitial := tailcatRetryInitialDelay
	origMax := tailcatRetryMaxDelay
	origListen := tailcatListenHandleFn
	defer func() {
		tailcatRetryInitialDelay = origInitial
		tailcatRetryMaxDelay = origMax
		tailcatListenHandleFn = origListen
	}()
	tailcatRetryInitialDelay = 20 * time.Millisecond
	tailcatRetryMaxDelay = 60 * time.Millisecond

	var attempts atomic.Int32
	var activeLn atomic.Pointer[net.Listener]
	tailcatListenHandleFn = func(ctx context.Context, _, _ string) (*tunnel.TailcatHandle, error) {
		n := attempts.Add(1)
		if n <= 2 {
			return nil, errors.New("derp unavailable at boot")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		activeLn.Store(&ln)
		link := "tailcat://connect/recovered-a?port=3789"
		if n >= 4 {
			link = "tailcat://connect/recovered-b?port=3789"
		}
		return &tunnel.TailcatHandle{
			TCPListener: ln,
			Link:        link,
			Addr:        "recovered",
			RegionRTT:   20 * time.Millisecond,
		}, nil
	}

	dir := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		StateFile:      filepath.Join(dir, "state", "hub.db"),
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok", Tailcat: &config.TailcatConfig{Enabled: true}},
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: dir, Harness: "opencode"}},
	}
	st, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	h := hub.New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.tailcat.shutdown(ctx)
	}()

	srv.startTailcat(http.NewServeMux())

	waitForStatus := func(wantState, wantLink string) {
		t.Helper()
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			st := srv.tailcatStatus(false)
			if st["state"] == wantState && (wantLink == "" || st["link"] == wantLink) {
				return
			}
			select {
			case <-deadline.C:
				t.Fatalf("timed out waiting for tailcat state=%q link=%q; got=%+v attempts=%d", wantState, wantLink, srv.tailcatStatus(false), attempts.Load())
			case <-ticker.C:
			}
		}
	}

	// 1. After 2 boot failures, exponential backoff retry recovers to ready.
	waitForStatus("ready", "tailcat://connect/recovered-a?port=3789")
	if got := attempts.Load(); got < 3 {
		t.Fatalf("expected at least 3 listen attempts, got %d", got)
	}

	// 2. Simulate listener exit while running: ready state must clear immediately
	// (no false-online!) and then reconnect to the next handle.
	// Pause the 4th attempt behind a gate so we can deterministically observe
	// that ready state was cleared immediately after listener exit!
	gate := make(chan struct{})
	exitObserved := make(chan struct{}, 1)
	tailcatListenHandleFn = func(ctx context.Context, _, _ string) (*tunnel.TailcatHandle, error) {
		select {
		case exitObserved <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		return &tunnel.TailcatHandle{
			TCPListener: ln,
			Link:        "tailcat://connect/recovered-b?port=3789",
			Addr:        "recovered-b",
			RegionRTT:   20 * time.Millisecond,
		}, nil
	}

	lnPtr := activeLn.Load()
	if lnPtr == nil {
		t.Fatal("expected active listener")
	}
	_ = (*lnPtr).Close()

	// Wait until state leaves ready immediately upon exit.
	clearDeadline := time.NewTimer(3 * time.Second)
	defer clearDeadline.Stop()
	clearTick := time.NewTicker(5 * time.Millisecond)
	defer clearTick.Stop()
	cleared := false
	for !cleared {
		st := srv.tailcatStatus(false)
		if st["state"] != "ready" && st["link"] == "" {
			cleared = true
			break
		}
		select {
		case <-clearDeadline.C:
			t.Fatalf("tailcat kept false-online ready state after listener exit: %+v", srv.tailcatStatus(false))
		case <-clearTick.C:
		}
	}

	// Release reconnect gate and verify automatic self-healing to new ready handle.
	close(gate)
	waitForStatus("ready", "tailcat://connect/recovered-b?port=3789")
}
