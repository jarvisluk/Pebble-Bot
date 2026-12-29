package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerTunnelPoolReusesTunnelAcrossRequestsAndSingleflightsColdStart(t *testing.T) {
	t.Parallel()
	var peerRequests atomic.Int32
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/peer/desktop/") {
			peerRequests.Add(1)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer peer-tok-1" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "bad token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": r.URL.Path})
	}))
	defer peerSrv.Close()
	peerAddr := peerSrv.Listener.Addr().String()
	var connectCalls, closeCalls atomic.Int32
	gate := make(chan struct{})
	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL: 5 * time.Second, sweepInterval: 2 * time.Second,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			var dialer net.Dialer
			return func(dctx context.Context) (net.Conn, error) { return dialer.DialContext(dctx, "tcp", peerAddr) }, func() error {
				closeCalls.Add(1)
				return nil
			}, nil
		},
	})
	defer pool.Close()
	s, _ := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "standby-mac", "label": "Standby", "url": "tailcat://connect/fake-addr?port=3789#token=peer-tok-1"}
			]
		}
	}`,
	)
	restore := s.setPeerPoolForTest(pool)
	defer restore()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var resp map[string]any
			if err := s.callPeerDesktopJSON(ctx, "standby-mac", http.MethodGet, fmt.Sprintf("/api/peer/desktop/thumb?seq=%d", idx), nil, &resp); err != nil {
				errs <- err
				return
			}
			if ok, _ := resp["ok"].(bool); !ok {
				errs <- fmt.Errorf("unexpected response: %+v", resp)
			}
		}(i)
	}
	time.Sleep(25 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent callPeerDesktopJSON failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var resp map[string]any
		err := s.callPeerDesktopJSON(ctx, "standby-mac", http.MethodPost, "/api/peer/desktop/input", map[string]any{"kind": "move"}, &resp)
		cancel()
		tbFailIf(t, err != nil, "sequential call %d failed: %v", i, err)
	}
	tbGotEq(t, connectCalls.Load(), 1, "tailcatConnect calls = %d, want 1 (tunnel must be reused)")
	tbGotEq(t, closeCalls.Load(), 0, "closeCalls while active/warm = %d, want 0")
	tbGotEq(t, peerRequests.Load(), 10, "peerRequests = %d, want 10")
}
func TestPeerTunnelPoolIdleTTLEvictionAndActiveProtection(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	fakeNow := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return fakeNow
	}
	advance := func(d time.Duration) {
		mu.Lock()
		fakeNow = fakeNow.Add(d)
		mu.Unlock()
	}
	var connectCalls, closeCalls atomic.Int32
	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL: 100 * time.Millisecond, sweepInterval: 20 * time.Millisecond, now: nowFn,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			return func(dctx context.Context) (net.Conn, error) { return nil, errors.New("unused in idle test") }, func() error {
				closeCalls.Add(1)
				return nil
			}, nil
		},
	})
	defer pool.Close()
	peer := config.SyncPeerConfig{ID: "p1", URL: "tailcat://connect/idle-test?port=3789"}
	entry, _ := tbVal2(pool.acquire(context.Background(), peer))(t, "acquire: %v")
	advance(500 * time.Millisecond)
	pool.sweepIdle()
	tbLazyF(t, closeCalls.Load() != 0 || pool.len() != 1, "active entry was evicted early: closeCalls=%d len=%d", func() []any { return []any{closeCalls.Load(), pool.len()} })
	pool.release(entry)
	advance(150 * time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if closeCalls.Load() == 1 && pool.len() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbLazyF(t, closeCalls.Load() != 1 || pool.len() != 0, "expected idle entry to be evicted and closed: closeCalls=%d len=%d", func() []any { return []any{closeCalls.Load(), pool.len()} })
	entry2, _ := tbVal2(pool.acquire(context.Background(), peer))(t, "re-acquire after eviction: %v")
	pool.release(entry2)
	tbLazyF(t, connectCalls.Load() != 2, "connectCalls = %d, want 2", func() []any { return []any{connectCalls.Load()} })
}
func TestPeerTunnelPoolEvictsOnTransportErrorAndShutdownCloses(t *testing.T) {
	t.Parallel()
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) }))
	defer peerSrv.Close()
	peerAddr := peerSrv.Listener.Addr().String()
	var connectCalls, closeCalls atomic.Int32
	var failDial atomic.Bool
	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL: time.Minute, sweepInterval: time.Minute,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			n := connectCalls.Add(1)
			var dialer net.Dialer
			return func(dctx context.Context) (net.Conn, error) {
					if n == 1 && failDial.Load() {
						return nil, errors.New("simulated broken tailcat tunnel")
					}
					return dialer.DialContext(dctx, "tcp", peerAddr)
				}, func() error {
					closeCalls.Add(1)
					return nil
				}, nil
		},
	})
	s, _ := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "p-err", "url": "tailcat://connect/err-test?port=3789"}
			]
		}
	}`,
	)
	restore := s.setPeerPoolForTest(pool)
	defer restore()
	failDial.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := s.callPeerDesktopJSON(ctx, "p-err", http.MethodGet, "/api/peer/desktop/state", nil, nil)
	cancel()
	tbFailNowIf(t, err == nil, "expected error from broken tunnel dial")
	tbLazyF(t, closeCalls.Load() != 1 || pool.len() != 0, "broken entry not evicted/closed: closeCalls=%d len=%d", func() []any { return []any{closeCalls.Load(), pool.len()} })
	failDial.Store(false)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	var out map[string]any
	err = s.callPeerDesktopJSON(ctx2, "p-err", http.MethodGet, "/api/peer/desktop/state", nil, &out)
	cancel2()
	tbFailIf(t, err != nil, "recovery call failed: %v", err)
	tbLazyF(t, connectCalls.Load() != 2 || pool.len() != 1, "expected 2nd tunnel active in pool: connectCalls=%d len=%d", func() []any { return []any{connectCalls.Load(), pool.len()} })
	pool.Close()
	pool.Close()
	tbLazyF(t, closeCalls.Load() != 2 || pool.len() != 0, "after pool.Close: closeCalls=%d len=%d, want 2/0", func() []any { return []any{closeCalls.Load(), pool.len()} })
}
func TestHTTPServerShutdownClosesPeerTunnelPool(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}]
	}`)
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) }))
	defer peerSrv.Close()
	cli, base, _, cleanup, err := s.dialPeerHTTP(context.Background(), config.SyncPeerConfig{ID: "http-peer", URL: peerSrv.URL}, 3*time.Second)
	tbFailIf(t, err != nil, "dialPeerHTTP: %v", err)
	resp, err := cli.Get(base + "/healthz")
	if err != nil {
		cleanup()
		t.Fatalf("peer GET: %v", err)
	}
	resp.Body.Close()
	cleanup()
	p := s.peerPool()
	tbLazyF(t, p.len() != 1, "expected 1 cached peer entry before Shutdown, got %d", func() []any { return []any{p.len()} })
	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer scancel()
	tbMustf(t, s.Shutdown(sctx), "HTTPServer.Shutdown: %v")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		closed, n := p.closed, len(p.entries)
		p.mu.Unlock()
		if closed && n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected HTTPServer.Shutdown to close and drain peerTunnelPool")
}
func TestDialPeerWebSocketAndSpliceOverPooledTunnel(t *testing.T) {
	t.Parallel()
	var seenProto, seenAuth atomic.Value
	var seenOriginPresent atomic.Bool
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/peer/desktop/state" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		if r.URL.Path == "/api/peer/desktop/v2/video/ws" {
			seenProto.Store(r.Header.Get(protocol.HeaderProtocol))
			seenAuth.Store(r.Header.Get("Authorization"))
			seenOriginPresent.Store(len(r.Header.Values("Origin")) > 0)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			frame, err := BuildV2StillJPEGFrame(V2StillJPEGParams{StreamEpoch: 1, Seq: 1, PTSUs: 1000, Flags: V2FlagRemoteFallback, Width: 640, Height: 360, LogicalW: 1280, LogicalH: 720, JPEG: []byte{0xff, 0xd8, 0xff, 0xd9}})
			if err != nil {
				return
			}
			if err := conn.Write(r.Context(), websocket.MessageBinary, frame); err != nil {
				return
			}
			typ, msg, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			_ = conn.Write(r.Context(), typ, append([]byte("peer-echo:"), msg...))
			_ = conn.Close(websocket.StatusNormalClosure, "peer done")
			return
		}
		http.NotFound(w, r)
	}))
	defer peerSrv.Close()
	peerAddr := peerSrv.Listener.Addr().String()
	var connectCalls atomic.Int32
	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL: time.Minute, sweepInterval: time.Minute,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			var d net.Dialer
			return func(dctx context.Context) (net.Conn, error) { return d.DialContext(dctx, "tcp", peerAddr) }, func() error { return nil }, nil
		},
	})
	defer pool.Close()
	s, _ := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "remote-peer", "url": "tailcat://connect/ws-peer?port=3789", "token": "ws-peer-secret"}
			]
		}
	}`,
	)
	restore := s.setPeerPoolForTest(pool)
	defer restore()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tbMustf(t, s.callPeerDesktopJSON(ctx, "remote-peer", http.MethodGet, "/api/peer/desktop/state", nil, nil), "warm HTTP call failed: %v")
	spliceErrCh := make(chan error, 1)
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer clientConn.CloseNow()
		peerConn, _, cleanup, err := s.dialPeerWebSocket(r.Context(), "remote-peer", "/api/peer/desktop/v2/video/ws?codec=jpeg", nil)
		if err != nil {
			spliceErrCh <- err
			return
		}
		defer cleanup()
		defer peerConn.CloseNow()
		spliceErrCh <- splicePeerWebSockets(r.Context(), clientConn, peerConn, 64<<10, 4<<20)
	}))
	defer relaySrv.Close()
	clientWSURL := "ws" + strings.TrimPrefix(relaySrv.URL, "http")
	clientConn, _, err := websocket.Dial(ctx, clientWSURL, nil)
	tbFailIf(t, err != nil, "dial relay WS: %v", err)
	defer clientConn.CloseNow()
	typ, binFrame, err := clientConn.Read(ctx)
	tbFailIf(t, err != nil, "read spliced binary frame: %v", err)
	tbFailIf(t, typ != websocket.MessageBinary, "message type = %v, want MessageBinary", typ)
	hdr, jpegBytes := tbVal2(DecodeV2Frame(binFrame))(t, "DecodeV2Frame on spliced frame: %v")
	tbFailIf(t, hdr.MsgType != V2MsgStillJPEG || hdr.Width != 640 || hdr.LogicalW != 1280 || !bytes.Equal(jpegBytes, []byte{0xff, 0xd8, 0xff, 0xd9}), "unexpected spliced v2 frame: header=%+v payload=%x", hdr, jpegBytes)
	tbMustf(t, clientConn.Write(ctx, websocket.MessageText, []byte(`{"type":"keyframe"}`)), "write text to relay: %v")
	typ2, echo := tbVal2(clientConn.Read(ctx))(t, "read spliced echo: %v")
	tbFailIf(t, typ2 != websocket.MessageText || string(echo) != `peer-echo:{"type":"keyframe"}`, "unexpected spliced echo: typ=%v body=%q", typ2, string(echo))
	_, _, closeErr := clientConn.Read(ctx)
	if code := websocket.CloseStatus(closeErr); code != websocket.StatusNormalClosure {
		t.Fatalf("expected clean StatusNormalClosure, got code=%v err=%v", code, closeErr)
	}
	select {
	case serr := <-spliceErrCh:
		tbFailIf(t, serr != nil, "splicePeerWebSockets returned error: %v", serr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for splicePeerWebSockets exit")
	}
	tbGotEq(t, connectCalls.Load(), 1, "tailcatConnect calls = %d, want 1 (HTTP + WS must share pooled tunnel)")
	tbGotEq(t, seenAuth.Load().(string), "Bearer ws-peer-secret", "peer WS Authorization = %q, want Bearer ws-peer-secret")
	if got := seenProto.Load().(string); got != fmt.Sprintf("%d", protocol.CurrentProtocol) {
		t.Fatalf("peer WS %s = %q, want %d", protocol.HeaderProtocol, got, protocol.CurrentProtocol)
	}
	tbFailNowIf(t, seenOriginPresent.Load(), "expected peer WS dial not to inject a synthetic Origin header")
	_, resp404, cleanup404, err404 := s.dialPeerWebSocket(ctx, "remote-peer", "/api/peer/desktop/v2/missing", nil)
	cleanup404()
	tbFailIf(t, err404 == nil || resp404 == nil || resp404.StatusCode != http.StatusNotFound, "expected 404 from missing peer endpoint, got resp=%v err=%v", resp404, err404)
	tbLazyF(t, pool.len() != 1 || connectCalls.Load() != 1, "HTTP 404 should keep healthy tunnel pooled: len=%d connectCalls=%d", func() []any { return []any{pool.len(), connectCalls.Load()} })
}

func TestPeerDesktopStateCacheHardening(t *testing.T) {
	t.Parallel()
	srv, _, _ := newPerfR2TestServer(t, "tok")

	// 1. Invalid/arbitrary slot keys must never populate peerDesktopStateCache.
	for i := 0; i < 40; i++ {
		badSlot := fmt.Sprintf("../invalid slot %d", i)
		if _, err := srv.loadPeerDesktopState(context.Background(), badSlot, false); err == nil {
			t.Fatalf("expected error for invalid slot %q", badSlot)
		}
		if _, err := srv.loadPeerDesktopState(context.Background(), badSlot, true); err == nil {
			t.Fatalf("expected error for fresh invalid slot %q", badSlot)
		}
	}
	srv.peerDesktopStateMu.Lock()
	invalidCount := len(srv.peerDesktopStateCache)
	srv.peerDesktopStateMu.Unlock()
	if invalidCount != 0 {
		t.Fatalf("invalid slots leaked into peerDesktopStateCache: len=%d, want 0", invalidCount)
	}

	// 2. Cache size is strictly bounded by maxPeerDesktopStateCacheEntries.
	srv.peerDesktopStateMu.Lock()
	base := time.Now().Add(-time.Hour)
	for i := 0; i < maxPeerDesktopStateCacheEntries+20; i++ {
		ent, stored := srv.getOrCreatePeerDesktopStateEntryLocked(fmt.Sprintf("slot-%02d", i))
		if !stored || ent == nil {
			srv.peerDesktopStateMu.Unlock()
			t.Fatalf("expected entry stored for slot-%02d", i)
		}
		ent.updatedAt = base.Add(time.Duration(i) * time.Second)
	}
	boundedCount := len(srv.peerDesktopStateCache)
	srv.peerDesktopStateMu.Unlock()
	if boundedCount > maxPeerDesktopStateCacheEntries {
		t.Fatalf("peerDesktopStateCache exceeded cap: len=%d, cap=%d", boundedCount, maxPeerDesktopStateCacheEntries)
	}

	// 3. Concurrent invalidation during fresh=true must prevent stale snapshot write (ent.gen == gen guard).
	srv2, _, _ := newPerfR2TestServer(t, "tok")
	inFlight := make(chan struct{})
	release := make(chan struct{})
	var callNum atomic.Int32
	srv2.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(_ context.Context, _ string) desktop.DisplayMetrics {
			n := callNum.Add(1)
			if n == 1 {
				close(inFlight)
				<-release
				return desktop.DisplayMetrics{LogicalWidth: 1111, LogicalHeight: 777}
			}
			return desktop.DisplayMetrics{LogicalWidth: 2222, LogicalHeight: 888}
		},
	}

	doneFresh := make(chan peerDesktopStateSnap, 1)
	go func() {
		snap, err := srv2.loadPeerDesktopState(context.Background(), "", true)
		if err != nil {
			t.Errorf("fresh loadPeerDesktopState failed: %v", err)
			return
		}
		doneFresh <- snap
	}()
	<-inFlight
	// Invalidate while fresh=true computePeerDesktopState is still in flight.
	srv2.invalidatePeerDesktopStateCache("")
	close(release)
	freshSnap := <-doneFresh
	if freshSnap.status == nil || freshSnap.status.LogicalWidth != 1111 {
		t.Fatalf("unexpected freshSnap: %+v", freshSnap.status)
	}
	// Cache entry must NOT hold the stale pre-invalidation snapshot (updatedAt must remain zero).
	srv2.peerDesktopStateMu.Lock()
	ent := srv2.peerDesktopStateCache[""]
	staleCached := ent != nil && !ent.updatedAt.IsZero()
	srv2.peerDesktopStateMu.Unlock()
	if staleCached {
		t.Fatalf("fresh=true overwrote cache despite concurrent invalidation (updatedAt=%v)", ent.updatedAt)
	}
	// Next non-fresh read must recompute and see the new 2222 width.
	nextSnap, err := srv2.loadPeerDesktopState(context.Background(), "", false)
	if err != nil || nextSnap.status == nil || nextSnap.status.LogicalWidth != 2222 {
		t.Fatalf("expected recomputed LogicalWidth=2222 after concurrent invalidation, got %+v err=%v", nextSnap.status, err)
	}
}
