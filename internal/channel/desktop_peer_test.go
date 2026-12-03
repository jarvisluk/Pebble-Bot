package channel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
)

func TestPeerTunnelPoolReusesTunnelAcrossRequestsAndSingleflightsColdStart(t *testing.T) {
	t.Parallel()

	var peerRequests atomic.Int32
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peerRequests.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer peer-tok-1" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "bad token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": r.URL.Path})
	}))
	defer peerSrv.Close()

	peerAddr := peerSrv.Listener.Addr().String()
	var connectCalls atomic.Int32
	var closeCalls atomic.Int32
	gate := make(chan struct{})

	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL:       5 * time.Second,
		sweepInterval: 2 * time.Second,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			var dialer net.Dialer
			return func(dctx context.Context) (net.Conn, error) {
					return dialer.DialContext(dctx, "tcp", peerAddr)
				}, func() error {
					closeCalls.Add(1)
					return nil
				}, nil
		},
	})
	defer pool.Close()

	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "standby-mac", "label": "Standby", "url": "tailcat://connect/fake-addr?port=3789#token=peer-tok-1"}
			]
		}
	}`)
	restore := s.setPeerPoolForTest(pool)
	defer restore()

	// 1. 6 concurrent cold-start calls must singleflight into exactly ONE tunnel.Connect.
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var resp map[string]any
			err := s.callPeerDesktopJSON(ctx, "standby-mac", http.MethodGet, fmt.Sprintf("/api/peer/desktop/thumb?seq=%d", idx), nil, &resp)
			if err != nil {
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

	// 2. Subsequent sequential thumb/input calls continue reusing the exact same tunnel.
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var resp map[string]any
		err := s.callPeerDesktopJSON(ctx, "standby-mac", http.MethodPost, "/api/peer/desktop/input", map[string]any{"kind": "move"}, &resp)
		cancel()
		if err != nil {
			t.Fatalf("sequential call %d failed: %v", i, err)
		}
	}

	if got := connectCalls.Load(); got != 1 {
		t.Fatalf("tailcatConnect calls = %d, want 1 (tunnel must be reused)", got)
	}
	if got := closeCalls.Load(); got != 0 {
		t.Fatalf("closeCalls while active/warm = %d, want 0", got)
	}
	if got := peerRequests.Load(); got != 10 {
		t.Fatalf("peerRequests = %d, want 10", got)
	}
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

	var connectCalls atomic.Int32
	var closeCalls atomic.Int32
	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL:       100 * time.Millisecond,
		sweepInterval: 20 * time.Millisecond,
		now:           nowFn,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			return func(dctx context.Context) (net.Conn, error) {
					return nil, errors.New("unused in idle test")
				}, func() error {
					closeCalls.Add(1)
					return nil
				}, nil
		},
	})
	defer pool.Close()

	peer := config.SyncPeerConfig{ID: "p1", URL: "tailcat://connect/idle-test?port=3789"}

	// Acquire and hold active reference; advancing clock past idleTTL must NOT evict while active > 0.
	entry, _, err := pool.acquire(context.Background(), peer)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	advance(500 * time.Millisecond)
	pool.sweepIdle()
	if closeCalls.Load() != 0 || pool.len() != 1 {
		t.Fatalf("active entry was evicted early: closeCalls=%d len=%d", closeCalls.Load(), pool.len())
	}

	// Release entry (resets lastUsed to current fakeNow), then advance past idleTTL and verify proactive sweep closes it.
	pool.release(entry)
	advance(150 * time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if closeCalls.Load() == 1 && pool.len() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if closeCalls.Load() != 1 || pool.len() != 0 {
		t.Fatalf("expected idle entry to be evicted and closed: closeCalls=%d len=%d", closeCalls.Load(), pool.len())
	}

	// Acquiring again after idle eviction dials a fresh tunnel.
	entry2, _, err := pool.acquire(context.Background(), peer)
	if err != nil {
		t.Fatalf("re-acquire after eviction: %v", err)
	}
	pool.release(entry2)
	if connectCalls.Load() != 2 {
		t.Fatalf("connectCalls = %d, want 2", connectCalls.Load())
	}
}

func TestPeerTunnelPoolEvictsOnTransportErrorAndShutdownCloses(t *testing.T) {
	t.Parallel()

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	defer peerSrv.Close()
	peerAddr := peerSrv.Listener.Addr().String()

	var connectCalls atomic.Int32
	var closeCalls atomic.Int32
	var failDial atomic.Bool

	pool := newPeerTunnelPool(peerTunnelPoolOptions{
		idleTTL:       time.Minute,
		sweepInterval: time.Minute,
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

	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "p-err", "url": "tailcat://connect/err-test?port=3789"}
			]
		}
	}`)
	restore := s.setPeerPoolForTest(pool)
	defer restore()

	// 1. Initial call fails on underlying dial -> entry must be evicted and closed cleanly.
	failDial.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := s.callPeerDesktopJSON(ctx, "p-err", http.MethodGet, "/api/peer/desktop/state", nil, nil)
	cancel()
	if err == nil {
		t.Fatal("expected error from broken tunnel dial")
	}
	if closeCalls.Load() != 1 || pool.len() != 0 {
		t.Fatalf("broken entry not evicted/closed: closeCalls=%d len=%d", closeCalls.Load(), pool.len())
	}

	// 2. Subsequent call dials a fresh healthy tunnel and succeeds.
	failDial.Store(false)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	var out map[string]any
	err = s.callPeerDesktopJSON(ctx2, "p-err", http.MethodGet, "/api/peer/desktop/state", nil, &out)
	cancel2()
	if err != nil {
		t.Fatalf("recovery call failed: %v", err)
	}
	if connectCalls.Load() != 2 || pool.len() != 1 {
		t.Fatalf("expected 2nd tunnel active in pool: connectCalls=%d len=%d", connectCalls.Load(), pool.len())
	}

	// 3. Closing pool immediately closes remaining pooled tunnels (and is idempotent).
	pool.Close()
	pool.Close()
	if closeCalls.Load() != 2 || pool.len() != 0 {
		t.Fatalf("after pool.Close: closeCalls=%d len=%d, want 2/0", closeCalls.Load(), pool.len())
	}
}

func TestHTTPServerShutdownClosesPeerTunnelPool(t *testing.T) {
	t.Parallel()

	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}]
	}`)

	// Touch peerPool via a plain HTTP peer so the server-scoped pool is created and wired to baseCtx.
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	defer peerSrv.Close()

	cli, base, _, cleanup, err := s.dialPeerHTTP(context.Background(), config.SyncPeerConfig{ID: "http-peer", URL: peerSrv.URL}, 3*time.Second)
	if err != nil {
		t.Fatalf("dialPeerHTTP: %v", err)
	}
	resp, err := cli.Get(base + "/healthz")
	if err != nil {
		cleanup()
		t.Fatalf("peer GET: %v", err)
	}
	resp.Body.Close()
	cleanup()

	p := s.peerPool()
	if p.len() != 1 {
		t.Fatalf("expected 1 cached peer entry before Shutdown, got %d", p.len())
	}

	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer scancel()
	if err := s.Shutdown(sctx); err != nil {
		t.Fatalf("HTTPServer.Shutdown: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		closed := p.closed
		n := len(p.entries)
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

	// Fake peer Hub serving both HTTP /api/peer/desktop/state and WS /api/peer/desktop/v2/video/ws.
	var seenProto atomic.Value
	var seenAuth atomic.Value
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
			// Push a valid binary v2 StillJPEG frame, echo one text control message, then close cleanly.
			frame, err := BuildV2StillJPEGFrame(V2StillJPEGParams{
				StreamEpoch: 1,
				Seq:         1,
				PTSUs:       1000,
				Flags:       V2FlagRemoteFallback,
				Width:       640,
				Height:      360,
				LogicalW:    1280,
				LogicalH:    720,
				JPEG:        []byte{0xff, 0xd8, 0xff, 0xd9},
			})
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
		idleTTL:       time.Minute,
		sweepInterval: time.Minute,
		tailcatConnect: func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
			connectCalls.Add(1)
			var d net.Dialer
			return func(dctx context.Context) (net.Conn, error) {
				return d.DialContext(dctx, "tcp", peerAddr)
			}, func() error { return nil }, nil
		},
	})
	defer pool.Close()

	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "remote-peer", "url": "tailcat://connect/ws-peer?port=3789", "token": "ws-peer-secret"}
			]
		}
	}`)
	restore := s.setPeerPoolForTest(pool)
	defer restore()

	// Warm the tunnel via HTTP first, then dial WebSocket over the exact same pooled tunnel.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.callPeerDesktopJSON(ctx, "remote-peer", http.MethodGet, "/api/peer/desktop/state", nil, nil); err != nil {
		t.Fatalf("warm HTTP call failed: %v", err)
	}

	// Front-end relay server that uses dialPeerWebSocket + splicePeerWebSockets.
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
	if err != nil {
		t.Fatalf("dial relay WS: %v", err)
	}
	defer clientConn.CloseNow()

	// 1. Receive binary v2 StillJPEG frame spliced from peer -> client.
	typ, binFrame, err := clientConn.Read(ctx)
	if err != nil {
		t.Fatalf("read spliced binary frame: %v", err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("message type = %v, want MessageBinary", typ)
	}
	hdr, jpegBytes, err := DecodeV2Frame(binFrame)
	if err != nil {
		t.Fatalf("DecodeV2Frame on spliced frame: %v", err)
	}
	if hdr.MsgType != V2MsgStillJPEG || hdr.Width != 640 || hdr.LogicalW != 1280 || !bytes.Equal(jpegBytes, []byte{0xff, 0xd8, 0xff, 0xd9}) {
		t.Fatalf("unexpected spliced v2 frame: header=%+v payload=%x", hdr, jpegBytes)
	}

	// 2. Send text frame client -> peer and receive echoed text peer -> client.
	if err := clientConn.Write(ctx, websocket.MessageText, []byte(`{"type":"keyframe"}`)); err != nil {
		t.Fatalf("write text to relay: %v", err)
	}
	typ2, echo, err := clientConn.Read(ctx)
	if err != nil {
		t.Fatalf("read spliced echo: %v", err)
	}
	if typ2 != websocket.MessageText || string(echo) != `peer-echo:{"type":"keyframe"}` {
		t.Fatalf("unexpected spliced echo: typ=%v body=%q", typ2, string(echo))
	}

	// 3. Peer closes cleanly -> client sees StatusNormalClosure and splice exits with nil error.
	_, _, closeErr := clientConn.Read(ctx)
	if code := websocket.CloseStatus(closeErr); code != websocket.StatusNormalClosure {
		t.Fatalf("expected clean StatusNormalClosure, got code=%v err=%v", code, closeErr)
	}
	select {
	case serr := <-spliceErrCh:
		if serr != nil {
			t.Fatalf("splicePeerWebSockets returned error: %v", serr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for splicePeerWebSockets exit")
	}

	// 4. Verify single pooled tunnel was reused across both HTTP and WebSocket, with proper headers and no synthetic Origin.
	if got := connectCalls.Load(); got != 1 {
		t.Fatalf("tailcatConnect calls = %d, want 1 (HTTP + WS must share pooled tunnel)", got)
	}
	if got := seenAuth.Load().(string); got != "Bearer ws-peer-secret" {
		t.Fatalf("peer WS Authorization = %q, want Bearer ws-peer-secret", got)
	}
	if got := seenProto.Load().(string); got != fmt.Sprintf("%d", protocol.CurrentProtocol) {
		t.Fatalf("peer WS %s = %q, want %d", protocol.HeaderProtocol, got, protocol.CurrentProtocol)
	}
	if seenOriginPresent.Load() {
		t.Fatal("expected peer WS dial not to inject a synthetic Origin header")
	}

	// 5. Dialing an unsupported endpoint (HTTP 404 from an older v1 peer) must NOT evict the healthy pooled tunnel.
	_, resp404, cleanup404, err404 := s.dialPeerWebSocket(ctx, "remote-peer", "/api/peer/desktop/v2/missing", nil)
	cleanup404()
	if err404 == nil || resp404 == nil || resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from missing peer endpoint, got resp=%v err=%v", resp404, err404)
	}
	if pool.len() != 1 || connectCalls.Load() != 1 {
		t.Fatalf("HTTP 404 should keep healthy tunnel pooled: len=%d connectCalls=%d", pool.len(), connectCalls.Load())
	}
}
