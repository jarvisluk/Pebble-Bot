package tunnel

import (
	"context"
	"errors"
	"fmt"
	"github.com/tailscale/tailcat"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"tailscale.com/tailcfg"
	"testing"
	"time"
)

func makeValidTestTailcatLink(t *testing.T) string {
	t.Helper()
	pk := tailcat.NewPrivateKey()
	pk.Public.RegionID = 1
	return fmt.Sprintf("tailcat://connect/%s?port=%d", pk.Public.Addr(), Port)
}
func TestParseLinkRejectsAndAccepts(t *testing.T) {
	for _, in := range []string{"", "http://connect/tcx?port=1", "tailcat://connect/tcbad?port=3789", "tailcat://connect/x?port=0", "tailcat://other/x?port=1"} {
		if _, _, err := ParseLink(in); err == nil {
			t.Errorf("ParseLink(%q) accepted", in)
		}
	}
	valid := makeValidTestTailcatLink(t)
	addr, port, err := ParseLink(valid)
	tbFailIf(t, err != nil || addr == "" || port != Port, "ParseLink(%q) = (%q, %d, %v), want valid port %d", valid, addr, port, err, Port)
}
func TestExtractTokenFromLink(t *testing.T) {
	clean, tok := ExtractTokenFromLink("  tailcat://connect/tc123?port=3789#token=abc%2B123  ")
	tbFailIf(t, clean != "tailcat://connect/tc123?port=3789" || tok != "abc+123", "got clean=%q tok=%q", clean, tok)
	clean2, tok2 := ExtractTokenFromLink("tailcat://connect/tc123?port=3789")
	tbFailIf(t, clean2 != "tailcat://connect/tc123?port=3789" || tok2 != "", "without fragment got clean=%q tok=%q", clean2, tok2)
}
func TestWaitForPingBackoffAndCancel(t *testing.T) {
	var calls atomic.Int32
	wantErr := errors.New("derp unreachable")
	err := waitForPing(context.Background(), 120*time.Millisecond, 40*time.Millisecond, func(context.Context) error {
		calls.Add(1)
		return wantErr
	})
	tbFailIf(t, !errors.Is(err, wantErr), "got err=%v, want %v", err, wantErr)
	if got := calls.Load(); got < 2 || got > 6 {
		t.Fatalf("expected bounded retry count (2..6) with timer backoff, got %d", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	pinged, start := make(chan struct{}, 1), time.Now()
	go func() {
		<-pinged
		cancel()
	}()
	err = waitForPing(ctx, 10*time.Second, 5*time.Second, func(context.Context) error {
		select {
		case pinged <- struct{}{}:
		default:
		}
		return wantErr
	})
	tbFailIf(t, !errors.Is(err, context.Canceled), "got err=%v, want context.Canceled", err)
	tbDurLe(t, time.Since(start), time.Second, "waitForPing took %v to cancel during backoff")
	var attempts atomic.Int32
	err = waitForPing(context.Background(), 2*time.Second, 10*time.Millisecond, func(context.Context) error {
		if attempts.Add(1) < 2 {
			return wantErr
		}
		return nil
	})
	tbLazyF(t, err != nil || attempts.Load() != 2, "retry success: err=%v attempts=%d", func() []any { return []any{err, attempts.Load()} })
}
func TestConnectInvalidAndCancelled(t *testing.T) {
	tbFailNowIf(t, tbDrop2(Connect(context.Background(), "not-a-tailcat-link")) == nil, "expected Connect to reject invalid link")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tbFailNowIf(t, tbDrop2(Connect(ctx, makeValidTestTailcatLink(t))) == nil, "expected Connect with cancelled ctx to fail immediately")
}
func TestServeForwardAndIdentityPersistence(t *testing.T) {
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbFailIf(t, err != nil, "listen backend: %v", err)
	defer backendLn.Close()
	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	frontLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbFailIf(t, err != nil, "listen front: %v", err)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-ctx.Done()
		_ = frontLn.Close()
	}()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ServeForward(ctx, frontLn, func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", backendLn.Addr().String())
		})
	}()
	conn, err := net.DialTimeout("tcp", frontLn.Addr().String(), 2*time.Second)
	if err != nil {
		cancel()
		t.Fatalf("dial front: %v", err)
	}
	if _, err := conn.Write([]byte("ping-pebble")); err != nil {
		conn.Close()
		cancel()
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("ping-pebble"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		conn.Close()
		cancel()
		t.Fatalf("read: %v", err)
	}
	conn.Close()
	tbFailIf(t, string(buf) != "ping-pebble", "echo = %q, want ping-pebble", string(buf))
	cancel()
	select {
	case err := <-serveDone:
		tbFailIf(t, !errors.Is(err, context.Canceled), "ServeForward returned %v, want context.Canceled", err)
	case <-time.After(2 * time.Second):
		t.Fatal("ServeForward did not stop after cancel")
	}
	dir := t.TempDir()
	idPath := filepath.Join(dir, "sub", "identity.json")
	id1, err := loadIdentity(idPath)
	tbFailIf(t, err != nil || id1 == nil || id1.Private.IsZero(), "loadIdentity(new) = (%v, %v)", id1, err)
	tbMustf(t, saveIdentity(idPath, id1), "saveIdentity: %v")
	info, err := os.Stat(idPath)
	tbLazyF(t, err != nil || info.Mode().Perm() != 0o600, "identity file perm = %v err = %v, want 0600", func() []any { return []any{info.Mode().Perm(), err} })
	id2, err := loadIdentity(idPath)
	tbFailIf(t, err != nil || !id2.Private.Equal(id1.Private), "reload mismatch: err=%v", err)
	badPath := filepath.Join(dir, "bad.json")
	tbMust(t, os.WriteFile(badPath, []byte(`{"not":"valid"}`), 0o600))
	tbFailNowIf(t, tbDrop1(loadIdentity(badPath)) == nil, "expected loadIdentity to reject corrupt identity")
}
func TestTunnelLookupEnv(t *testing.T) {
	t.Setenv("PEBBLE_TEST_PRIMARY", "")
	t.Setenv("PEBBLE_TEST_FALLBACK", " fallback-val ")
	tbGotEq(t, tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"), "fallback-val", "got %q, want fallback-val")
	t.Setenv("PEBBLE_TEST_PRIMARY", " primary-val ")
	tbGotEq(t, tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"), "primary-val", "got %q, want primary-val")
}

type fakeTailcatClient struct {
	id         int
	pingFn     func(ctx context.Context) error
	dialFn     func(ctx context.Context, port uint16) (net.Conn, error)
	closed     atomic.Bool
	closeCalls atomic.Int32
}

func (f *fakeTailcatClient) Ping(ctx context.Context) error {
	if f.pingFn != nil {
		return f.pingFn(ctx)
	}
	return nil
}
func (f *fakeTailcatClient) DialTCPPort(ctx context.Context, port uint16) (net.Conn, error) {
	if f.dialFn != nil {
		return f.dialFn(ctx, port)
	}
	a, b := net.Pipe()
	_ = b.Close()
	return a, nil
}
func (f *fakeTailcatClient) Close() error {
	f.closed.Store(true)
	f.closeCalls.Add(1)
	return nil
}
func TestManagedTailcatClientAutoReconnectOnStalePeer(t *testing.T) {
	t.Parallel()
	var created atomic.Int32
	var staleMode atomic.Bool
	var clientsMu sync.Mutex
	var clients []*fakeTailcatClient
	factory := func() tailcatClientIface {
		id := int(created.Add(1))
		fc := &fakeTailcatClient{
			id: id,
			pingFn: func(ctx context.Context) error {
				select {
				case <-time.After(25 * time.Millisecond):
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			dialFn: func(ctx context.Context, port uint16) (net.Conn, error) {
				if id == 1 && staleMode.Load() {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				a, b := net.Pipe()
				_ = b.Close()
				return a, nil
			},
		}
		clientsMu.Lock()
		clients = append(clients, fc)
		clientsMu.Unlock()
		return fc
	}
	m, err := newManagedTailcatClient(context.Background(), Port, factory)
	tbFailIf(t, err != nil, "newManagedTailcatClient: %v", err)
	defer m.Close()
	m.dialAttemptTimeout, m.reconnectTimeout, m.minReconnectGap = 60*time.Millisecond, 2*time.Second, 20*time.Millisecond
	c1, err := m.Dial(context.Background())
	tbFailIf(t, err != nil, "initial dial failed: %v", err)
	_ = c1.Close()
	tbLazyF(t, created.Load() != 1, "expected 1 client initially, got %d", func() []any { return []any{created.Load()} })
	staleMode.Store(true)
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer shortCancel()
	if _, err := m.Dial(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller DeadlineExceeded, got %v", err)
	}
	tbLazyF(t, created.Load() != 1, "caller cancel must not trigger reconnect; created=%d", func() []any { return []any{created.Load()} })
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, derr := m.Dial(context.Background())
			if derr != nil {
				errs <- derr
				return
			}
			_ = conn.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for derr := range errs {
		t.Fatalf("concurrent dial after server restart failed: %v", derr)
	}
	tbGotEq(t, created.Load(), 2, "expected singleflight reconnect to create exactly 2 total clients, got %d")
	clientsMu.Lock()
	oldClosed := len(clients) >= 1 && clients[0].closed.Load()
	clientsMu.Unlock()
	tbFailIf(t, !oldClosed, "expected stale client #1 to be closed after replacement")
	tbMustf(t, m.Close(), "Close: %v")
	if _, err := m.Dial(context.Background()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("expected net.ErrClosed after Close, got %v", err)
	}
}
func TestManagedTailcatClientDetachedReconnectCompletesAfterCallerCancel(t *testing.T) {
	t.Parallel()
	var created atomic.Int32
	pingStarted, releasePing := make(chan struct{}, 1), make(chan struct{})
	factory := func() tailcatClientIface {
		id := int(created.Add(1))
		return &fakeTailcatClient{
			id: id,
			pingFn: func(ctx context.Context) error {
				if id == 1 {
					return nil
				}
				select {
				case pingStarted <- struct{}{}:
				default:
				}
				select {
				case <-releasePing:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			dialFn: func(ctx context.Context, port uint16) (net.Conn, error) {
				if id == 1 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				a, b := net.Pipe()
				_ = b.Close()
				return a, nil
			},
		}
	}
	m := tbVal(newManagedTailcatClient(context.Background(), Port, factory))(t, "newManagedTailcatClient: %v")
	defer m.Close()
	m.dialAttemptTimeout, m.reconnectTimeout, m.minReconnectGap = 30*time.Millisecond, 2*time.Second, 20*time.Millisecond
	callerCtx, callerCancel := context.WithCancel(context.Background())
	dialDone := make(chan error, 1)
	go func() {
		_, derr := m.Dial(callerCtx)
		dialDone <- derr
	}()
	select {
	case <-pingStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for background reconnect ping to start")
	}
	callerCancel()
	select {
	case derr := <-dialDone:
		tbFailIf(t, !errors.Is(derr, context.Canceled), "expected caller context.Canceled, got %v", derr)
	case <-time.After(time.Second):
		t.Fatal("caller Dial did not return after cancel")
	}
	close(releasePing)
	conn := tbVal(m.Dial(context.Background()))(t, "subsequent Dial after detached reconnect failed: %v")
	_ = conn.Close()
	tbGotEq(t, created.Load(), 2, "expected exactly 2 clients, got %d")
}
func TestManagedTailcatClientPreservesActiveStreamOnDialTimeout(t *testing.T) {
	t.Parallel()
	var created atomic.Int32
	var slowDial atomic.Bool
	var firstClient *fakeTailcatClient
	factory := func() tailcatClientIface {
		id := int(created.Add(1))
		fc := &fakeTailcatClient{
			id: id,
			dialFn: func(ctx context.Context, port uint16) (net.Conn, error) {
				if id == 1 && slowDial.Load() {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				a, b := net.Pipe()
				go func() {
					defer b.Close()
					_, _ = b.Write([]byte("video-frame"))
					_, _ = io.Copy(io.Discard, b)
				}()
				return a, nil
			},
		}
		tbIf(id == 1, func() { firstClient = fc })
		return fc
	}
	m := tbVal(newManagedTailcatClient(context.Background(), Port, factory))(t, "newManagedTailcatClient: %v")
	defer m.Close()
	m.dialAttemptTimeout, m.reconnectTimeout, m.minReconnectGap, m.recentTrafficWindow = 40*time.Millisecond, time.Second, 20*time.Millisecond, 2*time.Second
	liveConn := tbVal(m.Dial(context.Background()))(t, "initial live stream dial failed: %v")
	defer liveConn.Close()
	buf := make([]byte, len("video-frame"))
	tbMustf(t, tbDrop1(io.ReadFull(liveConn, buf)), "read from live stream failed: %v")
	slowDial.Store(true)
	bgCtx, bgCancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer bgCancel()
	tbFailNowIf(t, tbDrop1(m.Dial(bgCtx)) == nil, "expected slow background dial to fail under cellular stall")
	tbLazyF(t, created.Load() != 1, "active live stream must prevent tearing down client #1; created=%d", func() []any { return []any{created.Load()} })
	tbFailNowIf(t, firstClient.closed.Load(), "client #1 was closed while active video stream had recent inbound traffic")
}

func TestDERPRegionSelectionAndHysteresis(t *testing.T) {
	t.Parallel()
	r301 := &tailcfg.DERPRegion{RegionID: 301, RegionCode: "nyc", Nodes: []*tailcfg.DERPNode{{HostName: "tc301a.ipn.dev"}}}
	r302 := &tailcfg.DERPRegion{RegionID: 302, RegionCode: "sfo", Nodes: []*tailcfg.DERPNode{{HostName: "tc302a.ipn.dev"}}}
	r304 := &tailcfg.DERPRegion{RegionID: 304, RegionCode: "tok", Nodes: []*tailcfg.DERPNode{{HostName: "tc304a.ipn.dev"}}}
	dm := &tailcfg.DERPMap{Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
		301: r301,
		302: r302,
		304: r304,
	}}

	// Keep persisted when gain is below 40ms even if percentage >= 30%.
	got, gotRTT, switched := selectDERPRegion(dm, r301, map[tailcfg.DERPRegionID]time.Duration{
		301: 80 * time.Millisecond,
		302: 45 * time.Millisecond, // 35ms gain (<40ms)
	})
	tbFailIf(t, switched || got.RegionID != 301 || gotRTT != 80*time.Millisecond, "expected keep 301 (<40ms gain), got id=%d rtt=%v switched=%v", got.RegionID, gotRTT, switched)

	// Keep persisted when gain >= 40ms but < 30%.
	got, gotRTT, switched = selectDERPRegion(dm, r301, map[tailcfg.DERPRegionID]time.Duration{
		301: 200 * time.Millisecond,
		302: 150 * time.Millisecond, // 50ms gain, 25% (<30%)
	})
	tbFailIf(t, switched || got.RegionID != 301 || gotRTT != 200*time.Millisecond, "expected keep 301 (<30%% gain), got id=%d rtt=%v switched=%v", got.RegionID, gotRTT, switched)

	// Switch when new region is >= 30% faster AND >= 40ms lower RTT.
	got, gotRTT, switched = selectDERPRegion(dm, r301, map[tailcfg.DERPRegionID]time.Duration{
		301: 180 * time.Millisecond,
		302: 100 * time.Millisecond, // 80ms gain, 44%
		304: 220 * time.Millisecond,
	})
	tbFailIf(t, !switched || got.RegionID != 302 || gotRTT != 100*time.Millisecond, "expected switch to 302, got id=%d rtt=%v switched=%v", got.RegionID, gotRTT, switched)

	// Switch when persisted RTT > 250ms even if gain is small.
	got, gotRTT, switched = selectDERPRegion(dm, r301, map[tailcfg.DERPRegionID]time.Duration{
		301: 300 * time.Millisecond,
		304: 280 * time.Millisecond,
	})
	tbFailIf(t, !switched || got.RegionID != 304 || gotRTT != 280*time.Millisecond, "expected switch to 304 (>250ms persisted), got id=%d rtt=%v switched=%v", got.RegionID, gotRTT, switched)

	// Switch when persisted is missing from map.
	missing := &tailcfg.DERPRegion{RegionID: 999, RegionCode: "old"}
	got, _, switched = selectDERPRegion(dm, missing, map[tailcfg.DERPRegionID]time.Duration{
		302: 60 * time.Millisecond,
	})
	tbFailIf(t, !switched || got.RegionID != 302, "expected switch when persisted missing, got id=%d switched=%v", got.RegionID, switched)

	// Switch when persisted is unreachable.
	got, _, switched = selectDERPRegion(dm, r301, map[tailcfg.DERPRegionID]time.Duration{
		304: 90 * time.Millisecond,
	})
	tbFailIf(t, !switched || got.RegionID != 304, "expected switch when persisted unreachable, got id=%d switched=%v", got.RegionID, switched)

	// autoSelectDERPRegion falls back to persisted on fetch failure.
	got, _, reason := autoSelectDERPRegion(context.Background(), "", r301,
		func(context.Context, string) (*tailcfg.DERPMap, error) { return nil, errors.New("offline") },
		func(context.Context, *tailcfg.DERPRegion) (time.Duration, error) {
			t.Fatal("prober must not be called when fetch fails")
			return 0, nil
		},
	)
	tbFailIf(t, got.RegionID != 301 || reason != "fallback-persisted", "expected fallback-persisted 301, got id=%d reason=%q", got.RegionID, reason)

	// autoSelectDERPRegion probes concurrently and picks best region when cold.
	got, gotRTT, reason = autoSelectDERPRegion(context.Background(), "", nil,
		func(context.Context, string) (*tailcfg.DERPMap, error) { return dm, nil },
		func(_ context.Context, reg *tailcfg.DERPRegion) (time.Duration, error) {
			switch reg.RegionID {
			case 301:
				return 180 * time.Millisecond, nil
			case 302:
				return 40 * time.Millisecond, nil
			case 304:
				return 130 * time.Millisecond, nil
			default:
				return 0, errors.New("unknown")
			}
		},
	)
	tbFailIf(t, got.RegionID != 302 || gotRTT != 40*time.Millisecond || reason != "auto-selected", "expected auto-selected 302 @ 40ms, got id=%d rtt=%v reason=%q", got.RegionID, gotRTT, reason)

	// ShouldReprobeDERPRegion triggers only when region is missing, RTT unknown, or RTT > 300ms.
	tbFailIf(t, !ShouldReprobeDERPRegion(nil, 50*time.Millisecond), "nil region should reprobe")
	tbFailIf(t, !ShouldReprobeDERPRegion(r301, 0), "zero RTT should reprobe")
	tbFailIf(t, !ShouldReprobeDERPRegion(r301, 786*time.Millisecond), "786ms RTT should reprobe")
	tbFailIf(t, ShouldReprobeDERPRegion(r301, 180*time.Millisecond), "180ms RTT should not reprobe")

	// probeBetterDERPRegionWith switches from slow persisted 301 to fast 302, and stays put when 302 is already optimal.
	better, betterRTT, switchedBetter := probeBetterDERPRegionWith(context.Background(), "", r301,
		func(context.Context, string) (*tailcfg.DERPMap, error) { return dm, nil },
		func(_ context.Context, reg *tailcfg.DERPRegion) (time.Duration, error) {
			switch reg.RegionID {
			case 301:
				return 786 * time.Millisecond, nil
			case 302:
				return 45 * time.Millisecond, nil
			default:
				return 200 * time.Millisecond, nil
			}
		},
	)
	tbFailIf(t, !switchedBetter || better == nil || better.RegionID != 302 || betterRTT != 45*time.Millisecond,
		"expected switch to 302 @ 45ms, got id=%v rtt=%v switched=%v", better, betterRTT, switchedBetter)

	_, _, switchedSame := probeBetterDERPRegionWith(context.Background(), "", r302,
		func(context.Context, string) (*tailcfg.DERPMap, error) { return dm, nil },
		func(_ context.Context, reg *tailcfg.DERPRegion) (time.Duration, error) {
			if reg.RegionID == 302 {
				return 45 * time.Millisecond, nil
			}
			return 200 * time.Millisecond, nil
		},
	)
	tbFailIf(t, switchedSame, "expected no switch when current region is already fastest")
}
