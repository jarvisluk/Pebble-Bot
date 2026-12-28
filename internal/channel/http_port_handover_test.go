package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/coalesce"
)

func TestHandleMetaExposesDrainingHeaderAndJSON(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "secret-tok"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)

	doMeta := func() (*httptest.ResponseRecorder, protocol.ServerInfo) {
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer secret-tok")
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		tbFailIf(t, rec.Code != http.StatusOK, "GET /api/meta = %d, want 200", rec.Code)
		var info protocol.ServerInfo
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &info))
		return rec, info
	}

	rec, info := doMeta()
	tbFailIf(t, rec.Header().Get("X-Pebble-PID") == "", "expected X-Pebble-PID on local /api/meta")
	tbFailIf(t, rec.Header().Get("X-Pebble-Draining") != "", "expected empty X-Pebble-Draining before BeginDrain, got %q", rec.Header().Get("X-Pebble-Draining"))
	tbFailIf(t, info.Draining, "expected info.Draining=false before BeginDrain")

	h.BeginDrain("shutdown")
	rec, info = doMeta()
	tbFailIf(t, rec.Header().Get("X-Pebble-Draining") != "1", "expected X-Pebble-Draining=1 during drain, got %q", rec.Header().Get("X-Pebble-Draining"))
	tbFailIf(t, !info.Draining, "expected info.Draining=true during drain")

	h.EndDrain()
	rec, info = doMeta()
	tbFailIf(t, rec.Header().Get("X-Pebble-Draining") != "", "expected empty X-Pebble-Draining after EndDrain, got %q", rec.Header().Get("X-Pebble-Draining"))
	tbFailIf(t, info.Draining, "expected info.Draining=false after EndDrain")
}

func TestHTTPServerListenWaitsForDrainingPebbleHandover(t *testing.T) {
	origPoll, origDrain, origGrace := httpListenRetryPollInterval, httpListenDrainRetryTimeout, httpListenOtherPebbleGrace
	httpListenRetryPollInterval = 20 * time.Millisecond
	httpListenDrainRetryTimeout = 5 * time.Second
	httpListenOtherPebbleGrace = 80 * time.Millisecond
	t.Cleanup(func() {
		httpListenRetryPollInterval = origPoll
		httpListenDrainRetryTimeout = origDrain
		httpListenOtherPebbleGrace = origGrace
	})

	oldLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := oldLn.Addr().(*net.TCPAddr).Port

	probed := make(chan struct{}, 1)
	oldMux := http.NewServeMux()
	oldMux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hand-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Pebble-PID", "999999")
		w.Header().Set("X-Pebble-Draining", "1")
		writeJSON(w, http.StatusOK, protocol.ServerInfo{ProtocolVersion: protocol.CurrentProtocol, Draining: true})
		select {
		case probed <- struct{}{}:
		default:
		}
	})
	oldSrv := &http.Server{Handler: oldMux}
	oldDone := make(chan struct{})
	go func() {
		_ = oldSrv.Serve(oldLn)
		close(oldDone)
	}()
	defer func() {
		_ = oldSrv.Close()
		<-oldDone
	}()

	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: port, APIToken: "hand-tok"})
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Shutdown(sctx)
	}()

	// Release old server once the new server has observed the draining occupant (beyond otherPebbleGrace).
	go func() {
		select {
		case <-probed:
			<-time.After(150 * time.Millisecond)
			_ = oldSrv.Close()
		case <-time.After(3 * time.Second):
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ln, lerr := s.Listen(ctx)
	tbMust(t, lerr)
	defer ln.Close()
	tbFailIf(t, ln.Addr().(*net.TCPAddr).Port != port, "acquired port = %d, want %d", ln.Addr().(*net.TCPAddr).Port, port)
}

func TestHTTPServerListenWaitsForVersionMismatchUpgradeHandover(t *testing.T) {
	origPoll, origDrain, origGrace := httpListenRetryPollInterval, httpListenDrainRetryTimeout, httpListenOtherPebbleGrace
	httpListenRetryPollInterval = 20 * time.Millisecond
	httpListenDrainRetryTimeout = 5 * time.Second
	httpListenOtherPebbleGrace = 80 * time.Millisecond
	t.Cleanup(func() {
		httpListenRetryPollInterval = origPoll
		httpListenDrainRetryTimeout = origDrain
		httpListenOtherPebbleGrace = origGrace
	})

	oldLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := oldLn.Addr().(*net.TCPAddr).Port

	probed := make(chan struct{}, 1)
	oldMux := http.NewServeMux()
	oldMux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pebble-PID", "999998")
		// Older Pebble binary without X-Pebble-Draining header, reporting an older version.
		writeJSON(w, http.StatusOK, protocol.ServerInfo{ProtocolVersion: protocol.CurrentProtocol, Version: "0.0.1-old"})
		select {
		case probed <- struct{}{}:
		default:
		}
	})
	oldSrv := &http.Server{Handler: oldMux}
	oldDone := make(chan struct{})
	go func() {
		_ = oldSrv.Serve(oldLn)
		close(oldDone)
	}()
	defer func() {
		_ = oldSrv.Close()
		<-oldDone
	}()

	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: port})
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Shutdown(sctx)
	}()

	go func() {
		select {
		case <-probed:
			// Exceed otherPebbleGrace (80ms) to prove version mismatch uses drain retry budget.
			<-time.After(180 * time.Millisecond)
			_ = oldSrv.Close()
		case <-time.After(3 * time.Second):
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ln, lerr := s.Listen(ctx)
	tbMust(t, lerr)
	defer ln.Close()
}

func TestHTTPServerListenFailsFastOnForeignPortConflict(t *testing.T) {
	origPoll, origDrain, origGrace := httpListenRetryPollInterval, httpListenDrainRetryTimeout, httpListenOtherPebbleGrace
	httpListenRetryPollInterval = 20 * time.Millisecond
	httpListenDrainRetryTimeout = 5 * time.Second
	httpListenOtherPebbleGrace = 3 * time.Second
	t.Cleanup(func() {
		httpListenRetryPollInterval = origPoll
		httpListenDrainRetryTimeout = origDrain
		httpListenOtherPebbleGrace = origGrace
	})

	otherLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := otherLn.Addr().(*net.TCPAddr).Port
	otherSrv := &http.Server{Handler: http.NotFoundHandler()}
	otherDone := make(chan struct{})
	go func() {
		_ = otherSrv.Serve(otherLn)
		close(otherDone)
	}()
	defer func() {
		_ = otherSrv.Close()
		<-otherDone
	}()

	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: port})
	t0 := time.Now()
	ln, lerr := s.Listen(context.Background())
	elapsed := time.Since(t0)
	if ln != nil {
		_ = ln.Close()
		t.Fatal("expected Listen to fail when foreign server occupies port")
	}
	tbFailIf(t, !isHTTPAddrInUseError(lerr), "expected EADDRINUSE, got %v", lerr)
	tbFailIf(t, elapsed > 2*time.Second, "expected fast failure on foreign port conflict, took %v", elapsed)
}

func TestHTTPServerShutdownReleasesListenerDespiteSlowPeerSync(t *testing.T) {
	t.Parallel()
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0})

	// Install a peer sync dispatcher whose delivery blocks until released.
	deliverStarted := make(chan struct{})
	releaseDeliver := make(chan struct{})
	var once sync.Once
	var delivered atomic.Int32
	s.fastSyncMu.Lock()
	s.fastSyncDispatcher = coalesce.NewPeerDispatcher(coalesce.PeerDispatcherConfig[string, fastPeerSyncTask]{
		Deliver: func(_ context.Context, _ string, _ fastPeerSyncTask) error {
			delivered.Add(1)
			once.Do(func() { close(deliverStarted) })
			<-releaseDeliver
			return nil
		},
		Merge:       mergeFastPeerSyncTask,
		SendTimeout: 10 * time.Second,
	})
	s.fastSyncDispatcher.Dispatch("peer-slow", fastPeerSyncTask{})
	s.fastSyncMu.Unlock()
	defer close(releaseDeliver)

	<-deliverStarted

	ln, err := s.Listen(context.Background())
	tbMust(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	serveDone := make(chan error, 1)
	go func() { serveDone <- s.Serve(ln) }()

	// Wait until server accepts HTTP requests before shutting down.
	base := "http://127.0.0.1:" + ln.Addr().String()[len("127.0.0.1:"):]
	client := &http.Client{Timeout: time.Second}
	readyDeadline := time.Now().Add(2 * time.Second)
	readyTicker := time.NewTicker(10 * time.Millisecond)
	defer readyTicker.Stop()
	for time.Now().Before(readyDeadline) {
		if resp, rerr := client.Get(base + "/healthz"); rerr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		<-readyTicker.C
	}

	// Shutdown with a tight 300ms context must NOT hang on the blocked peer sync,
	// and must release the TCP listener promptly so a replacement server can rebind.
	t0 := time.Now()
	shutCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_ = s.Shutdown(shutCtx)
	cancel()
	elapsed := time.Since(t0)
	tbFailIf(t, elapsed > 2*time.Second, "Shutdown hung on slow peer sync for %v", elapsed)

	select {
	case serr := <-serveDone:
		tbFailIf(t, serr != nil, "Serve returned unexpected error: %v", serr)
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit after Shutdown")
	}

	rebindLn, rerr := net.Listen("tcp", net.JoinHostPort("127.0.0.1", ln.Addr().String()[len("127.0.0.1:"):]))
	tbMustf(t, rerr, "expected port %d to be immediately rebindable after Shutdown: %%v", port)
	_ = rebindLn.Close()
}
