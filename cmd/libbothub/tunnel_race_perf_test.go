package main

import (
	"bot-hub/internal/tunnel"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestTunnelRaceParallelMDNSRecoveryBeatsStaleDirectIP(t *testing.T) {
	resetLastFastPeerForTest()
	defer resetLastFastPeerForTest()

	srvID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{
		Identity:   srvID,
		ListenAddr: "127.0.0.1:0",
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport: %v", err)
	}
	defer srvTr.Close()

	// Serve a minimal HTTP health endpoint over the mesh transport.
	ln, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	_, realAddr, err := tunnel.ParseMeshLink(srvTr.Link())
	if err != nil || realAddr == "" {
		t.Fatalf("ParseMeshLink(%q): %v", srvTr.Link(), err)
	}
	// Stale LAN IP (RFC 5737 blackhole) that would otherwise wait out full directTimeout.
	staleLink := tunnel.FormatMeshLink(srvID.PeerID, "192.0.2.1:4789")

	origBrowse := browseLANPeersForRaceFn
	browseLANPeersForRaceFn = func(ctx context.Context, timeout time.Duration, excludePeerID string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{{
			PeerID: srvID.PeerID.String(),
			Addrs:  []string{realAddr},
		}}, nil
	}
	defer func() { browseLANPeersForRaceFn = origBrowse }()

	spec := tunnelRaceSpec{
		Candidates:      []tunnelRaceCandidate{{Link: staleLink, Token: "tok-mdns"}},
		DirectTimeoutMs: 2000,
		StaggerMs:       80,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  800,
	}

	start := time.Now()
	localURL, tok, matched, err := startTunnelRaceInternal(spec, "tok-mdns")
	elapsed := time.Since(start)
	defer stopTunnelInternal()
	if err != nil {
		t.Fatalf("startTunnelRaceInternal failed: %v", err)
	}
	if localURL == "" || tok != "tok-mdns" {
		t.Fatalf("unexpected tunnel result: url=%q tok=%q", localURL, tok)
	}
	if !strings.Contains(matched, realAddr) {
		t.Fatalf("expected matchedLink to contain recovered addr %q, got %q", realAddr, matched)
	}
	if gotAddr := currentLastFastPeerAddr(srvID.PeerID); gotAddr != realAddr {
		t.Fatalf("expected remembered fast peer addr %q, got %q", realAddr, gotAddr)
	}

	// Verify the loopback proxy serves live HTTP through the recovered mesh link.
	req, _ := http.NewRequest(http.MethodGet, localURL+"/api/health", nil)
	req.Header.Set("Authorization", "Bearer tok-mdns")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy health request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected proxy status: %d", resp.StatusCode)
	}

	// Baseline serial timeout would have waited the full 2000ms DirectTimeoutMs before even attempting mDNS.
	baselineMs := 2000.0
	optMs := float64(elapsed.Microseconds()) / 1000.0
	t.Logf("[GoTunnelRaceBench] stale_ip_serial_baseline=%.1fms parallel_mdns_recovery=%.2fms speedup=%.1fx", baselineMs, optMs, baselineMs/max(optMs, 0.01))
}

func TestTunnelRaceMDNSRecoveryRacesPeersConcurrently(t *testing.T) {
	resetLastFastPeerForTest()
	defer resetLastFastPeerForTest()

	deadID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity(dead): %v", err)
	}
	srvID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity(live): %v", err)
	}
	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{
		Identity:   srvID,
		ListenAddr: "127.0.0.1:0",
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport: %v", err)
	}
	defer srvTr.Close()

	ln, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	_, realAddr, err := tunnel.ParseMeshLink(srvTr.Link())
	if err != nil || realAddr == "" {
		t.Fatalf("ParseMeshLink(%q): %v", srvTr.Link(), err)
	}

	staleDeadLink := tunnel.FormatMeshLink(deadID.PeerID, "192.0.2.10:4789")
	staleLiveLink := tunnel.FormatMeshLink(srvID.PeerID, "192.0.2.20:4789")

	origBrowse := browseLANPeersForRaceFn
	browseLANPeersForRaceFn = func(ctx context.Context, timeout time.Duration, excludePeerID string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{
			{PeerID: deadID.PeerID.String(), Addrs: []string{"192.0.2.99:4789"}},
			{PeerID: srvID.PeerID.String(), Addrs: []string{realAddr}},
		}, nil
	}
	defer func() { browseLANPeersForRaceFn = origBrowse }()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: staleDeadLink, Token: "tok-race"},
			{Link: staleLiveLink, Token: "tok-race"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       80,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  800,
	}

	start := time.Now()
	localURL, tok, matched, err := startTunnelRaceInternal(spec, "tok-race")
	elapsed := time.Since(start)
	defer stopTunnelInternal()
	if err != nil {
		t.Fatalf("startTunnelRaceInternal failed: %v", err)
	}
	if localURL == "" || tok != "tok-race" {
		t.Fatalf("unexpected tunnel result: url=%q tok=%q", localURL, tok)
	}
	if !strings.Contains(matched, realAddr) {
		t.Fatalf("expected matchedLink to contain live addr %q, got %q", realAddr, matched)
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("expected concurrent mDNS recovery to bypass dead peer #0 (<600ms), took %v", elapsed)
	}
	optMs := float64(elapsed.Microseconds()) / 1000.0
	t.Logf("[GoTunnelRaceBench] mdns_multi_peer_serial_baseline=1500.0ms concurrent=%.2fms speedup=%.1fx", optMs, 1500.0/max(optMs, 0.01))
}

func TestPrepareRaceTargetsPrioritizesTrueLANOverTailscaleCGNAT(t *testing.T) {
	if !isTruePrivateLANHostPort("192.168.1.10:4789") {
		t.Fatalf("expected RFC1918 IP to be true private LAN")
	}
	if !isTruePrivateLANHostPort("mac-mini.local:4789") {
		t.Fatalf("expected .local hostname to be true private LAN")
	}
	if isTruePrivateLANHostPort("100.100.10.5:4789") {
		t.Fatalf("expected Tailscale CGNAT IP NOT to be classified as true private LAN")
	}
	if !isPrivateLANHostPort("100.100.10.5:4789") {
		t.Fatalf("expected Tailscale CGNAT IP to remain classified as private/CGNAT for cellular filtering")
	}

	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	link := tunnel.FormatMeshLinkWithOptions(id.PeerID, "203.0.113.5:4789", mesh.PeerLinkOptions{
		ExtraAddrs: []string{"100.100.10.5:4789", "192.168.1.42:4789"},
	})
	peers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: link, Token: "tok"}},
	}, "tok")
	if len(peers) != 1 {
		t.Fatalf("expected 1 peer, got %d", len(peers))
	}
	want := []string{"192.168.1.42:4789", "100.100.10.5:4789", "203.0.113.5:4789"}
	got := peers[0].directAddrs
	if len(got) != len(want) {
		t.Fatalf("directAddrs len mismatch: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("directAddrs[%d]: got %q want %q (full=%v)", i, got[i], want[i], got)
		}
	}
}

func TestTunnelRaceIndirectGraceVsBaseline(t *testing.T) {
	origTC := tunnelConnectFn
	origBrowse := browseLANPeersForRaceFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		browseLANPeersForRaceFn = origBrowse
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(t, err)
	defer func() { _ = ln.Close() }()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	_, realAddr, err := tunnel.ParseMeshLink(srvTr.Link())
	tbMust(t, err)
	staleLAN := tunnel.FormatMeshLink(srvTr.PeerID(), "192.0.2.1:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		return func(_ context.Context) (net.Conn, error) { return nil, nil }, func() error { return nil }, nil
	}
	browseLANPeersForRaceFn = func(ctx context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		select {
		case <-time.After(30 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []mesh.LANDiscoveredPeer{{PeerID: srvTr.PeerID().String(), Addrs: []string{realAddr}}}, nil
	}

	const trials = 5
	baseLANWins, optLANWins := 0, 0
	var baseTotal, optTotal time.Duration
	for range trials {
		meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
			Candidates: []tunnelRaceCandidate{{Link: staleLAN, Token: "tok"}, {Link: tcLink, Token: "tok"}},
		}, "tok")
		s := time.Now()
		bo := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 800*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 0, 0)
		baseTotal += time.Since(s)
		if isDirectLANSource(bo.source) {
			baseLANWins++
		}
		if bo.closeClient != nil {
			_ = bo.closeClient()
		}

		s = time.Now()
		// Use a generous indirect grace window (500ms) so mDNS discovery (30ms) + real Mesh QUIC/TLS
		// handshake reliably finish under -race on contended CI runners without delaying fast LAN wins.
		oo := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 800*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 500*time.Millisecond, 250*time.Millisecond)
		optTotal += time.Since(s)
		if isDirectLANSource(oo.source) {
			optLANWins++
		}
		if oo.closeClient != nil {
			_ = oo.closeClient()
		}
	}
	tbFailIf(t, optLANWins != trials, "expected 100%% LAN/mDNS wins with grace, got %d/%d", optLANWins, trials)
	t.Logf("[GoTunnelRaceBench] P0.2 indirect_grace trials=%d baseline_lan_wins=%d/%d(avg=%v) opt_lan_wins=%d/%d(avg=%v)",
		trials, baseLANWins, trials, baseTotal/trials, optLANWins, trials, optTotal/trials)
}

func TestTunnelRacePrimaryGraceVsBaseline(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	siblingLink := makeValidTailcatTestLink(t, "")
	primaryLink := makeValidTailcatTestLink(t, "")

	tunnelConnectFn = func(uctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		if link == primaryLink {
			select {
			case <-time.After(20 * time.Millisecond):
			case <-uctx.Done():
				return nil, nil, uctx.Err()
			}
		}
		return func(_ context.Context) (net.Conn, error) { return nil, nil }, func() error { return nil }, nil
	}

	const trials = 5
	basePriWins, optPriWins := 0, 0
	var baseTotal, optTotal time.Duration
	for range trials {
		meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
			Candidates: []tunnelRaceCandidate{
				{Link: siblingLink, Token: "tok", Primary: false},
				{Link: primaryLink, Token: "tok", Primary: true},
			},
		}, "tok")
		s := time.Now()
		bo := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 500*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 0, 0)
		baseTotal += time.Since(s)
		if bo.isPrimary {
			basePriWins++
		}

		s = time.Now()
		oo := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 500*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 500*time.Millisecond, 250*time.Millisecond)
		optTotal += time.Since(s)
		if oo.isPrimary {
			optPriWins++
		}
	}
	tbFailIf(t, optPriWins != trials, "expected 100%% primary wins with grace, got %d/%d", optPriWins, trials)
	t.Logf("[GoTunnelRaceBench] P2.7 primary_grace trials=%d baseline_primary_wins=%d/%d(avg=%v) opt_primary_wins=%d/%d(avg=%v)",
		trials, basePriWins, trials, baseTotal/trials, optPriWins, trials, optTotal/trials)
}
