package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type failReadConn struct {
	net.Conn
	err error
}

func (c failReadConn) Read([]byte) (int, error) { return 0, c.err }

func waitSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", desc)
	}
}

func TestAdaptiveTransportDirectDegradeCooldownAndRecoveryProbe(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	advertised := FormatMeshLinkWithOptions(id.PeerID, "203.0.113.9:51234", mesh.PeerLinkOptions{})

	var mu sync.Mutex
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var fallbackHits atomic.Int32
	var directHits atomic.Int32
	var connectCalls atomic.Int32
	var probeCalls atomic.Int32
	var probeShouldFail atomic.Bool
	var directReadTimeout atomic.Bool

	upgradedCh := make(chan struct{}, 4)
	probeDoneCh := make(chan struct{}, 4)

	fallbackSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		w.Header().Set(HeaderPebbleDirectMesh, advertised)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fallback"))
	}))
	directSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("direct"))
	}))

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", fallbackSrv.Listener.Addr().String())
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			DirectUpgradeCooldown:  30 * time.Second,
			DirectMaxCooldown:      5 * time.Minute,
			DirectFailureThreshold: 2,
			Now:                    getNow,
			OnDirectUpgrade: func() {
				upgradedCh <- struct{}{}
			},
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				connectCalls.Add(1)
				return func(dctx context.Context) (net.Conn, error) {
					c, derr := (&net.Dialer{}).DialContext(dctx, "tcp", directSrv.Listener.Addr().String())
					if derr != nil {
						return nil, derr
					}
					if directReadTimeout.Load() {
						return failReadConn{Conn: c, err: context.DeadlineExceeded}, nil
					}
					return c, nil
				}, func() error { return nil }, nil
			},
			DirectProbe: func(ctx context.Context, dial func(context.Context) (net.Conn, error)) error {
				probeCalls.Add(1)
				defer func() { probeDoneCh <- struct{}{} }()
				if probeShouldFail.Load() {
					return errors.New("probe still degraded")
				}
				c, derr := dial(ctx)
				if derr != nil {
					return derr
				}
				return c.Close()
			},
		},
	)
	defer func() { _ = tr.Close() }()
	cli := &http.Client{Transport: tr}

	// 1. First request goes over fallback and triggers initial direct upgrade.
	resp, err := cli.Get("http://pebble.local/init")
	if err != nil {
		t.Fatalf("init GET: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	waitSignal(t, upgradedCh, "initial direct upgrade")
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected IsDirectUpgraded() == true")
	}
	if connectCalls.Load() != 1 {
		t.Fatalf("connectCalls = %d, want 1", connectCalls.Load())
	}

	// 2. Two consecutive stream deadline exceeded errors demote direct path to cooldown.
	directReadTimeout.Store(true)
	tr.CloseIdleConnections()
	if _, err := cli.Get("http://pebble.local/timeout-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout-1 err = %v, want DeadlineExceeded", err)
	}
	if !tr.IsDirectUpgraded() {
		t.Fatal("single deadline exceeded must not demote yet")
	}
	if _, err := cli.Get("http://pebble.local/timeout-2"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout-2 err = %v, want DeadlineExceeded", err)
	}
	if tr.IsDirectUpgraded() {
		t.Fatal("two consecutive deadline exceeded errors must demote direct path")
	}
	if !tr.IsDirectDegraded() {
		t.Fatal("expected IsDirectDegraded() == true after demotion")
	}

	// 3. During cooldown, traffic stays on fallback and does NOT re-probe or flap.
	fbBefore := fallbackHits.Load()
	r2, err := cli.Get("http://pebble.local/during-cooldown")
	if err != nil {
		t.Fatalf("during-cooldown GET: %v", err)
	}
	b2, _ := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if string(b2) != "fallback" || fallbackHits.Load() <= fbBefore {
		t.Fatalf("expected fallback during cooldown, got body=%q", string(b2))
	}
	if connectCalls.Load() != 1 || probeCalls.Load() != 0 {
		t.Fatalf("must not re-probe during cooldown: connect=%d probe=%d", connectCalls.Load(), probeCalls.Load())
	}

	// 4. Advance past 30s cooldown with failing recovery probe: must stay on fallback and back off to 60s.
	directReadTimeout.Store(false)
	probeShouldFail.Store(true)
	advance(31 * time.Second)
	r3, err := cli.Get("http://pebble.local/probe-fail")
	if err != nil {
		t.Fatalf("probe-fail GET: %v", err)
	}
	_, _ = io.ReadAll(r3.Body)
	_ = r3.Body.Close()
	waitSignal(t, probeDoneCh, "failed recovery probe")
	// DirectProbe signals probeDoneCh in defer before AdaptiveTransport's
	// probe goroutine records the failure, computes lastFailUntil using
	// tr.now(), and clears probingLink. Wait until that state transition
	// finishes so advancing the fake clock cannot race with it.
	settleTicker := time.NewTicker(time.Millisecond)
	defer settleTicker.Stop()
	settleTimer := time.NewTimer(2 * time.Second)
	defer settleTimer.Stop()
	for {
		tr.mu.Lock()
		settled := tr.probingLink == "" && tr.directBackoffLevel >= 2
		tr.mu.Unlock()
		if settled {
			break
		}
		select {
		case <-settleTicker.C:
		case <-settleTimer.C:
			t.Fatal("timed out waiting for failed recovery probe backoff state to settle")
		}
	}
	if tr.IsDirectUpgraded() {
		t.Fatal("failed recovery probe must not re-enable direct path")
	}
	// Still inside 60s backed-off cooldown at +31s: no second probe allowed.
	advance(31 * time.Second)
	r4, err := cli.Get("http://pebble.local/backoff-hold")
	if err != nil {
		t.Fatalf("backoff-hold GET: %v", err)
	}
	_, _ = io.ReadAll(r4.Body)
	_ = r4.Body.Close()
	if probeCalls.Load() != 1 {
		t.Fatalf("expected no re-probe during 60s backoff window, probeCalls=%d", probeCalls.Load())
	}

	// 5. Advance past 60s backoff with healthy probe: switches back to direct path.
	probeShouldFail.Store(false)
	advance(31 * time.Second)
	r5, err := cli.Get("http://pebble.local/probe-ok")
	if err != nil {
		t.Fatalf("probe-ok GET: %v", err)
	}
	_, _ = io.ReadAll(r5.Body)
	_ = r5.Body.Close()
	waitSignal(t, probeDoneCh, "healthy recovery probe")
	waitSignal(t, upgradedCh, "direct path recovery")

	r6, err := cli.Get("http://pebble.local/after-recovery")
	if err != nil {
		t.Fatalf("after-recovery GET: %v", err)
	}
	b6, _ := io.ReadAll(r6.Body)
	_ = r6.Body.Close()
	if string(b6) != "direct" || directHits.Load() < 1 {
		t.Fatalf("expected direct traffic after recovery, got body=%q directHits=%d", string(b6), directHits.Load())
	}
}

func TestAdaptiveTransportStaleProbeRespectsActiveCooldown(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	advertised := FormatMeshLinkWithOptions(id.PeerID, "203.0.113.9:51234", mesh.PeerLinkOptions{})
	directLink := sanitizeDirectMeshLink(advertised)
	if directLink == "" {
		t.Fatalf("expected valid sanitized directLink")
	}

	now := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
	probeStarted := make(chan struct{}, 1)
	probeClosed := make(chan struct{}, 1)
	releaseProbe := make(chan struct{})
	var closedCount atomic.Int32

	tr := &AdaptiveTransport{
		ctx:                 context.Background(),
		allowDirect:         true,
		disableH2C:          true,
		upgradeTimeout:      2 * time.Second,
		directFailThreshold: 1,
		directDemotedLinks:  make(map[string]bool),
		nowFn:               func() time.Time { return now },
		directConnect: func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			<-releaseProbe
			return func(context.Context) (net.Conn, error) { return nil, errors.New("unused") }, func() error {
				closedCount.Add(1)
				select {
				case probeClosed <- struct{}{}:
				default:
				}
				return nil
			}, nil
		},
		h1Tr: &http.Transport{},
		h2Tr: &http.Transport{},
	}

	tr.maybeUpgradeDirectMesh(advertised)
	waitSignal(t, probeStarted, "direct mesh probe start")

	// Demote the link into a 30s cooldown while the probe is still in flight.
	tr.mu.Lock()
	tr.lastFailLink = directLink
	tr.lastFailUntil = now.Add(30 * time.Second)
	tr.directDemotedLinks[directLink] = true
	tr.mu.Unlock()

	close(releaseProbe)
	waitSignal(t, probeClosed, "rejected stale probe close")

	if tr.directUpgraded.Load() {
		t.Fatalf("stale in-flight probe bypassed active demotion cooldown and upgraded direct link")
	}
	tr.mu.Lock()
	gotUntil := tr.lastFailUntil
	gotDemoted := tr.directDemotedLinks[directLink]
	tr.mu.Unlock()
	if !gotDemoted || !now.Before(gotUntil) {
		t.Fatalf("expected active demotion cooldown to be preserved, got demoted=%v until=%v", gotDemoted, gotUntil)
	}
	if got := closedCount.Load(); got != 1 {
		t.Fatalf("expected rejected probe connection to be closed once, got %d", got)
	}
}

func TestAdaptiveTransportDemotesDirectOnHTTP408(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	advertised := FormatMeshLinkWithOptions(id.PeerID, "203.0.113.9:51234", mesh.PeerLinkOptions{})

	var relayHits atomic.Int32
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits.Add(1)
		w.Header().Set(HeaderPebbleDirectMesh, advertised)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("relay"))
	}))
	defer relaySrv.Close()

	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestTimeout)
	}))
	defer directSrv.Close()

	upgradedCh := make(chan struct{}, 2)
	dialer := &net.Dialer{}
	relayAddr := relaySrv.Listener.Addr().String()
	directAddr := directSrv.Listener.Addr().String()

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) { return dialer.DialContext(ctx, "tcp", relayAddr) },
		AdaptiveTransportOptions{
			AllowDirectMeshUpgrade: true,
			DisableH2C:             true,
			DirectFailureThreshold: 1,
			OnDirectUpgrade: func() {
				select {
				case upgradedCh <- struct{}{}:
				default:
				}
			},
			DirectMeshConnect: func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
				return func(ctx context.Context) (net.Conn, error) {
					return dialer.DialContext(ctx, "tcp", directAddr)
				}, func() error { return nil }, nil
			},
		},
	)
	defer tr.Close()

	cli := &http.Client{Transport: tr}
	r0, err := cli.Get("http://pebble.local/bootstrap")
	if err != nil {
		t.Fatalf("bootstrap GET: %v", err)
	}
	_, _ = io.ReadAll(r0.Body)
	_ = r0.Body.Close()
	waitSignal(t, upgradedCh, "direct mesh upgrade")

	r1, err := cli.Post("http://pebble.local/api/sync/portable", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("first POST: %v", err)
	}
	_, _ = io.ReadAll(r1.Body)
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("first POST status = %d, want 408", r1.StatusCode)
	}
	if tr.IsDirectUpgraded() {
		t.Fatalf("expected direct path to be demoted after HTTP 408")
	}

	relayBefore := relayHits.Load()
	r2, err := cli.Post("http://pebble.local/api/sync/portable", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("second POST: %v", err)
	}
	_, _ = io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusOK || relayHits.Load() <= relayBefore {
		t.Fatalf("expected second POST to use relay after 408 demotion, status=%d relayHits=%d->%d", r2.StatusCode, relayBefore, relayHits.Load())
	}
}

func TestAdaptiveTransportHonorsMeshNodeCooldownAcrossFreshTransport(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	mn, err := mesh.NewNode(mesh.NodeConfig{Identity: id, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("mesh.NewNode: %v", err)
	}
	defer func() { _ = mn.Close() }()

	peerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity(peer): %v", err)
	}
	advertised := FormatMeshLinkWithOptions(peerID.PeerID, "[2001:db8::1]:4433", mesh.PeerLinkOptions{})
	noRouteErr := errors.New("write udp [::]:4433->[2001:db8::1]:4433: sendmsg: no route to host")
	mn.ReportDirectPathFailure(peerID.PeerID, noRouteErr)
	if !mn.ReportDirectPathFailure(peerID.PeerID, noRouteErr) {
		t.Fatal("expected second no-route failure to enter direct path cooldown")
	}

	var connectCalls atomic.Int32
	fallbackSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleDirectMesh, advertised)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fallback"))
	}))
	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", fallbackSrv.Listener.Addr().String())
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			MeshNode:               func() *mesh.Node { return mn },
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				connectCalls.Add(1)
				return nil, nil, errors.New("must not probe during active mesh cooldown")
			},
		},
	)
	defer func() { _ = tr.Close() }()

	cli := &http.Client{Transport: tr}
	resp, err := cli.Get("http://pebble.local/ping")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if connectCalls.Load() != 0 || tr.IsDirectUpgraded() {
		t.Fatalf("fresh AdaptiveTransport must honor MeshNode cooldown, connectCalls=%d upgraded=%v", connectCalls.Load(), tr.IsDirectUpgraded())
	}
}
