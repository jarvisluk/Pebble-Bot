package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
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
	if err != nil || addr == "" || port != Port {
		t.Fatalf("ParseLink(%q) = (%q, %d, %v), want valid port %d", valid, addr, port, err, Port)
	}
}

func TestExtractTokenFromLink(t *testing.T) {
	clean, tok := ExtractTokenFromLink("  tailcat://connect/tc123?port=3789#token=abc%2B123  ")
	if clean != "tailcat://connect/tc123?port=3789" || tok != "abc+123" {
		t.Fatalf("got clean=%q tok=%q", clean, tok)
	}
	clean2, tok2 := ExtractTokenFromLink("tailcat://connect/tc123?port=3789")
	if clean2 != "tailcat://connect/tc123?port=3789" || tok2 != "" {
		t.Fatalf("without fragment got clean=%q tok=%q", clean2, tok2)
	}
}

func TestWaitForPingBackoffAndCancel(t *testing.T) {
	var calls atomic.Int32
	wantErr := errors.New("derp unreachable")
	err := waitForPing(context.Background(), 120*time.Millisecond, 40*time.Millisecond, func(context.Context) error {
		calls.Add(1)
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err=%v, want %v", err, wantErr)
	}
	if got := calls.Load(); got < 2 || got > 6 {
		t.Fatalf("expected bounded retry count (2..6) with timer backoff, got %d", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	pinged := make(chan struct{}, 1)
	start := time.Now()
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
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got err=%v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waitForPing took %v to cancel during backoff", elapsed)
	}

	var attempts atomic.Int32
	err = waitForPing(context.Background(), 2*time.Second, 10*time.Millisecond, func(context.Context) error {
		if attempts.Add(1) < 2 {
			return wantErr
		}
		return nil
	})
	if err != nil || attempts.Load() != 2 {
		t.Fatalf("retry success: err=%v attempts=%d", err, attempts.Load())
	}
}

func TestConnectInvalidAndCancelled(t *testing.T) {
	if _, _, err := Connect(context.Background(), "not-a-tailcat-link"); err == nil {
		t.Fatal("expected Connect to reject invalid link")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Connect(ctx, makeValidTestTailcatLink(t)); err == nil {
		t.Fatal("expected Connect with cancelled ctx to fail immediately")
	}
}

func TestServeForwardAndIdentityPersistence(t *testing.T) {
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
	}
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
	if err != nil {
		t.Fatalf("listen front: %v", err)
	}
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
	if string(buf) != "ping-pebble" {
		t.Fatalf("echo = %q, want ping-pebble", string(buf))
	}

	cancel()
	select {
	case err := <-serveDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ServeForward returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeForward did not stop after cancel")
	}

	dir := t.TempDir()
	idPath := filepath.Join(dir, "sub", "identity.json")
	id1, err := loadIdentity(idPath)
	if err != nil || id1 == nil || id1.Private.IsZero() {
		t.Fatalf("loadIdentity(new) = (%v, %v)", id1, err)
	}
	if err := saveIdentity(idPath, id1); err != nil {
		t.Fatalf("saveIdentity: %v", err)
	}
	info, err := os.Stat(idPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("identity file perm = %v err = %v, want 0600", info.Mode().Perm(), err)
	}
	id2, err := loadIdentity(idPath)
	if err != nil || !id2.Private.Equal(id1.Private) {
		t.Fatalf("reload mismatch: err=%v", err)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"not":"valid"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(badPath); err == nil {
		t.Fatal("expected loadIdentity to reject corrupt identity")
	}
}

func TestTunnelLookupEnv(t *testing.T) {
	t.Setenv("PEBBLE_TEST_PRIMARY", "")
	t.Setenv("PEBBLE_TEST_FALLBACK", " fallback-val ")
	if got := tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"); got != "fallback-val" {
		t.Fatalf("got %q, want fallback-val", got)
	}
	t.Setenv("PEBBLE_TEST_PRIMARY", " primary-val ")
	if got := tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"); got != "primary-val" {
		t.Fatalf("got %q, want primary-val", got)
	}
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
	if err != nil {
		t.Fatalf("newManagedTailcatClient: %v", err)
	}
	defer m.Close()
	m.dialAttemptTimeout = 60 * time.Millisecond
	m.reconnectTimeout = 2 * time.Second
	m.minReconnectGap = 20 * time.Millisecond

	c1, err := m.Dial(context.Background())
	if err != nil {
		t.Fatalf("initial dial failed: %v", err)
	}
	_ = c1.Close()
	if created.Load() != 1 {
		t.Fatalf("expected 1 client initially, got %d", created.Load())
	}

	staleMode.Store(true)

	shortCtx, shortCancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer shortCancel()
	if _, err := m.Dial(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller DeadlineExceeded, got %v", err)
	}
	if created.Load() != 1 {
		t.Fatalf("caller cancel must not trigger reconnect; created=%d", created.Load())
	}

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
	if got := created.Load(); got != 2 {
		t.Fatalf("expected singleflight reconnect to create exactly 2 total clients, got %d", got)
	}

	clientsMu.Lock()
	oldClosed := len(clients) >= 1 && clients[0].closed.Load()
	clientsMu.Unlock()
	if !oldClosed {
		t.Fatalf("expected stale client #1 to be closed after replacement")
	}

	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := m.Dial(context.Background()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("expected net.ErrClosed after Close, got %v", err)
	}
}

func TestManagedTailcatClientDetachedReconnectCompletesAfterCallerCancel(t *testing.T) {
	t.Parallel()

	var created atomic.Int32
	pingStarted := make(chan struct{}, 1)
	releasePing := make(chan struct{})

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

	m, err := newManagedTailcatClient(context.Background(), Port, factory)
	if err != nil {
		t.Fatalf("newManagedTailcatClient: %v", err)
	}
	defer m.Close()
	m.dialAttemptTimeout = 30 * time.Millisecond
	m.reconnectTimeout = 2 * time.Second
	m.minReconnectGap = 20 * time.Millisecond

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
		if !errors.Is(derr, context.Canceled) {
			t.Fatalf("expected caller context.Canceled, got %v", derr)
		}
	case <-time.After(time.Second):
		t.Fatal("caller Dial did not return after cancel")
	}

	close(releasePing)

	conn, err := m.Dial(context.Background())
	if err != nil {
		t.Fatalf("subsequent Dial after detached reconnect failed: %v", err)
	}
	_ = conn.Close()
	if got := created.Load(); got != 2 {
		t.Fatalf("expected exactly 2 clients, got %d", got)
	}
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
		if id == 1 {
			firstClient = fc
		}
		return fc
	}

	m, err := newManagedTailcatClient(context.Background(), Port, factory)
	if err != nil {
		t.Fatalf("newManagedTailcatClient: %v", err)
	}
	defer m.Close()
	m.dialAttemptTimeout = 40 * time.Millisecond
	m.reconnectTimeout = time.Second
	m.minReconnectGap = 20 * time.Millisecond
	m.recentTrafficWindow = 2 * time.Second

	liveConn, err := m.Dial(context.Background())
	if err != nil {
		t.Fatalf("initial live stream dial failed: %v", err)
	}
	defer liveConn.Close()

	buf := make([]byte, len("video-frame"))
	if _, err := io.ReadFull(liveConn, buf); err != nil {
		t.Fatalf("read from live stream failed: %v", err)
	}

	slowDial.Store(true)
	bgCtx, bgCancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer bgCancel()
	if _, err := m.Dial(bgCtx); err == nil {
		t.Fatal("expected slow background dial to fail under cellular stall")
	}

	if created.Load() != 1 {
		t.Fatalf("active live stream must prevent tearing down client #1; created=%d", created.Load())
	}
	if firstClient.closed.Load() {
		t.Fatal("client #1 was closed while active video stream had recent inbound traffic")
	}
}
