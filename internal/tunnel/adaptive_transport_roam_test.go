package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func newTestAdaptiveLink(t *testing.T) (mesh.PeerID, string) {
	t.Helper()
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	return id.PeerID, FormatMeshLinkWithOptions(id.PeerID, "203.0.113.42:51234", mesh.PeerLinkOptions{})
}

func startFallbackAndDirect(t *testing.T, advertised string) (fallbackAddr, directAddr string) {
	t.Helper()
	fb, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleDirectMesh, advertised)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fallback"))
	}))
	dr, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("direct"))
	}))
	return fb.Listener.Addr().String(), dr.Listener.Addr().String()
}

func TestAdaptiveTransportProactiveHealthDemotionTwoBadWindowsAndSevereStall(t *testing.T) {
	_, advertised := newTestAdaptiveLink(t)
	fbAddr, drAddr := startFallbackAndDirect(t, advertised)

	var healthChecks atomic.Int32
	var degraded atomic.Bool
	var severe atomic.Bool
	upgradedCh := make(chan struct{}, 4)

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", fbAddr)
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			DirectUpgradeCooldown:  1 * time.Hour, // keep demoted for assertion
			DirectFailureThreshold: 2,
			DirectHealthInterval:   10 * time.Millisecond,
			DirectHealthCheck: func(peer mesh.PeerID) (bool, string) {
				healthChecks.Add(1)
				if severe.Load() {
					return true, "severe cwnd_stall"
				}
				if degraded.Load() {
					return true, "loss_rate"
				}
				return false, ""
			},
			OnDirectUpgrade: func() {
				select {
				case upgradedCh <- struct{}{}:
				default:
				}
			},
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				return func(dctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(dctx, "tcp", drAddr)
				}, func() error { return nil }, nil
			},
		},
	)
	defer tr.Close()

	tr.maybeUpgradeDirectMesh(advertised)
	waitSignal(t, upgradedCh, "initial upgrade")
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected IsDirectUpgraded() == true")
	}

	// Healthy windows must not demote.
	deadline := time.Now().Add(500 * time.Millisecond)
	for healthChecks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // archcheck:allow bounded polling for health check ticks
	}
	if !tr.IsDirectUpgraded() {
		t.Fatal("healthy direct link must remain upgraded")
	}

	// Two consecutive bad windows must demote without any HTTP 408 or deadline error.
	degraded.Store(true)
	deadline = time.Now().Add(1 * time.Second)
	for tr.IsDirectUpgraded() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // archcheck:allow bounded polling for health check ticks
	}
	if tr.IsDirectUpgraded() {
		t.Fatal("expected proactive health monitor to demote after 2 bad windows")
	}
	if !tr.IsDirectDegraded() {
		t.Fatal("expected IsDirectDegraded() == true after proactive demotion")
	}

	// Re-upgrade via roaming reset and verify immediate single-tick severe stall demotion.
	degraded.Store(false)
	severe.Store(true)
	tr.OnNetworkChanged()
	waitSignal(t, upgradedCh, "upgrade after roaming reset")
	deadline = time.Now().Add(1 * time.Second)
	for tr.IsDirectUpgraded() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // archcheck:allow bounded polling for health check ticks
	}
	if tr.IsDirectUpgraded() {
		t.Fatal("expected immediate demotion on severe stall")
	}

	// Backgrounding must pause health checks.
	severe.Store(false)
	tr.OnNetworkChanged()
	waitSignal(t, upgradedCh, "upgrade before backgrounding")
	tr.SetForeground(false)
	before := healthChecks.Load()
	time.Sleep(40 * time.Millisecond) // archcheck:allow verify health checks pause while backgrounded
	after := healthChecks.Load()
	if after > before+1 {
		t.Fatalf("expected health checks to pause when backgrounded, went from %d to %d", before, after)
	}
}

func TestAdaptiveTransportUnifiedBackoffNoDoublePenalty(t *testing.T) {
	_, advertised := newTestAdaptiveLink(t)
	_, drAddr := startFallbackAndDirect(t, advertised)

	var mu sync.Mutex
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	upgradedCh := make(chan struct{}, 2)

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return nil, errors.New("unused")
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
				return func(dctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(dctx, "tcp", drAddr)
				}, func() error { return nil }, nil
			},
		},
	)
	defer tr.Close()

	tr.maybeUpgradeDirectMesh(advertised)
	waitSignal(t, upgradedCh, "initial upgrade")

	if tr.RecordDirectFailure(errors.New("timeout 1")) {
		t.Fatal("first failure should not demote with threshold=2")
	}
	if !tr.RecordDirectFailure(errors.New("timeout 2")) {
		t.Fatal("second failure should demote")
	}
	tr.mu.Lock()
	untilAfterDemote := tr.lastFailUntil
	levelAfterDemote := tr.directBackoffLevel
	tr.mu.Unlock()

	if !untilAfterDemote.Equal(now.Add(30 * time.Second)) {
		t.Fatalf("cooldown = %v, want %v", untilAfterDemote.Sub(now), 30*time.Second)
	}
	// Duplicate/stale failure after demotion must NOT advance backoff or extend cooldown.
	if tr.recordDirectFailure(sanitizeDirectMeshLink(advertised), errors.New("stale timeout")) {
		t.Fatal("stale failure must not demote again")
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.directBackoffLevel != levelAfterDemote {
		t.Fatalf("backoff level changed from %d to %d on stale failure", levelAfterDemote, tr.directBackoffLevel)
	}
	if !tr.lastFailUntil.Equal(untilAfterDemote) {
		t.Fatalf("cooldown extended from %v to %v on stale failure", untilAfterDemote, tr.lastFailUntil)
	}
}

func TestAdaptiveTransportOnNetworkChangedResetsCooldownAndProbesImmediately(t *testing.T) {
	_, advertised := newTestAdaptiveLink(t)
	fbAddr, drAddr := startFallbackAndDirect(t, advertised)

	var connectCalls atomic.Int32
	upgradedCh := make(chan struct{}, 4)

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", fbAddr)
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			DirectUpgradeCooldown:  5 * time.Minute,
			DirectMaxCooldown:      5 * time.Minute,
			DirectFailureThreshold: 1,
			OnDirectUpgrade: func() {
				upgradedCh <- struct{}{}
			},
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				connectCalls.Add(1)
				return func(dctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(dctx, "tcp", drAddr)
				}, func() error { return nil }, nil
			},
		},
	)
	defer tr.Close()

	cli := &http.Client{Transport: tr}
	resp, err := cli.Get("http://pebble.local/init")
	if err != nil {
		t.Fatalf("init GET: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	waitSignal(t, upgradedCh, "initial upgrade")

	if !tr.RecordDirectFailure(errors.New("roaming blackhole")) {
		t.Fatal("expected immediate demotion with threshold=1")
	}
	if !tr.IsDirectDegraded() {
		t.Fatal("expected IsDirectDegraded() == true")
	}

	// Roaming event clears 5m cooldown immediately and triggers immediate probe + upgrade.
	start := time.Now()
	tr.OnNetworkChanged()
	waitSignal(t, upgradedCh, "post-roaming recovery upgrade")
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("expected immediate recovery after OnNetworkChanged, took %v", elapsed)
	}
	if tr.IsDirectDegraded() {
		t.Fatal("expected IsDirectDegraded() == false after OnNetworkChanged")
	}
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected IsDirectUpgraded() == true after OnNetworkChanged")
	}

	// Backgrounded OnNetworkChanged resets cooldown but waits for foreground before probing.
	if !tr.RecordDirectFailure(errors.New("second failure")) {
		t.Fatal("expected demotion")
	}
	tr.SetForeground(false)
	beforeConnects := connectCalls.Load()
	tr.OnNetworkChanged()
	if tr.IsDirectDegraded() {
		t.Fatal("expected cooldown cleared even while backgrounded")
	}
	time.Sleep(30 * time.Millisecond) // archcheck:allow verify no probe fires while backgrounded
	if connectCalls.Load() != beforeConnects {
		t.Fatalf("expected no probe while backgrounded, connects %d -> %d", beforeConnects, connectCalls.Load())
	}
}

func TestAdaptiveTransportCooldownExpiryActiveRecoveryIdleAndForegroundResume(t *testing.T) {
	_, advertised := newTestAdaptiveLink(t)
	_, drAddr := startFallbackAndDirect(t, advertised)

	var probeCalls atomic.Int32
	upgradedCh := make(chan struct{}, 4)

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return nil, errors.New("unused")
		},
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: true,
			DirectUpgradeCooldown:  40 * time.Millisecond,
			DirectMaxCooldown:      200 * time.Millisecond,
			DirectFailureThreshold: 1,
			OnDirectUpgrade: func() {
				upgradedCh <- struct{}{}
			},
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				return func(dctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(dctx, "tcp", drAddr)
				}, func() error { return nil }, nil
			},
			DirectProbe: func(ctx context.Context, dial func(context.Context) (net.Conn, error)) error {
				probeCalls.Add(1)
				return nil
			},
		},
	)
	defer tr.Close()

	// 1. Upgrade, then demote with zero subsequent HTTP requests (simulating idle SSE).
	tr.maybeUpgradeDirectMesh(advertised)
	waitSignal(t, upgradedCh, "initial upgrade")
	if !tr.RecordDirectFailure(errors.New("transient blip")) {
		t.Fatal("expected demotion")
	}
	// Must auto-recover right after 40ms cooldown without any new HTTP response headers.
	waitSignal(t, upgradedCh, "idle cooldown-expiry auto-recovery")
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected IsDirectUpgraded() == true after idle cooldown expiry")
	}
	if probeCalls.Load() < 1 {
		t.Fatalf("expected Make-Before-Break recovery probe on cooldown expiry, got %d", probeCalls.Load())
	}

	// 2. Background before cooldown expires -> timer cancelled; resume foreground after expiry -> immediate recovery.
	if !tr.RecordDirectFailure(errors.New("blip 2")) {
		t.Fatal("expected demotion 2")
	}
	tr.SetForeground(false)
	time.Sleep(100 * time.Millisecond) // archcheck:allow verify no auto-recovery fires while backgrounded
	if tr.IsDirectUpgraded() {
		t.Fatal("must not auto-recover while backgrounded")
	}
	tr.SetForeground(true)
	waitSignal(t, upgradedCh, "foreground resume immediate recovery")
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected immediate recovery on SetForeground(true) after cooldown expired")
	}
}

func BenchmarkAdaptiveTransport_OnNetworkChangedReset(b *testing.B) {
	_, advertised := newTestAdaptiveLink(&testing.T{})
	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) { return nil, errors.New("unused") },
		AdaptiveTransportOptions{
			DisableH2C:             true,
			AllowDirectMeshUpgrade: false,
		},
	)
	defer tr.Close()
	link := sanitizeDirectMeshLink(advertised)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.mu.Lock()
		tr.lastFailLink = link
		tr.lastFailUntil = time.Now().Add(5 * time.Minute)
		tr.directFailCount = 2
		tr.directBackoffLevel = 3
		tr.directDemotedLinks[link] = true
		tr.mu.Unlock()
		tr.OnNetworkChanged()
	}
}

func BenchmarkAdaptiveTransport_CheckDirectHealth(b *testing.B) {
	peer, _ := newTestAdaptiveLink(&testing.T{})
	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) { return nil, errors.New("unused") },
		AdaptiveTransportOptions{
			DisableH2C: true,
			DirectHealthCheck: func(mesh.PeerID) (bool, string) {
				return false, ""
			},
		},
	)
	defer tr.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = tr.checkDirectHealth(peer)
	}
}
