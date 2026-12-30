package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStartTunnelRaceConnectsToFastestLiveMeshNode(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"node":"live-b"}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadLink := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadLink, Token: "race-tok"},
			{Link: srvTr.Link(), Token: "race-tok"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       500,
		DirectOnly:      true,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "race-tok")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "" || resp.Token != "race-tok", "unexpected race resp: %+v", resp)
	tbFailIf(t, !strings.Contains(resp.MatchedLink, srvTr.PeerID().String()), "expected winner matchedLink to be live peer, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 1200*time.Millisecond, "multi-node race should beat dead primary quickly, took %v", elapsed)

	req, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	req.Header.Set("Authorization", "Bearer race-tok")
	httpResp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	tbMust(t, err)
	defer httpResp.Body.Close()
	body, _ := io.ReadAll(httpResp.Body)
	tbFailIf(t, httpResp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"live-b"`), "unexpected proxied response: %d %q", httpResp.StatusCode, string(body))
}

func TestStartTunnelRaceStaggersIntoFallbackWhenDirectDead(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		stopTunnelInternal()
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = ln.Close() }()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"via":"tailcat-fallback"}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		addr := ln.Addr().String()
		return func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", addr)
		}, func() error { return nil }, nil
	}

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadMesh := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadMesh, Token: "fb-tok"},
			{Link: tcLink, Token: "fb-tok"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       150,
		DirectOnly:      false,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "fb-tok")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "unexpected fallback race resp: %+v", resp)
	tbFailIf(t, resp.MatchedLink != tcLink, "expected tailcat fallback winner, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 1000*time.Millisecond, "staggered fallback took too long: %v", elapsed)
}

func startBlackholeUDP(t testing.TB) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, rerr := pc.ReadFrom(buf); rerr != nil {
				return
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestStartTunnelRaceBlackholePrimaryFailoverFast(t *testing.T) {
	t.Cleanup(func() {
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	// Primary peer points to a real local UDP blackhole (packets silently dropped,
	// simulating an unreachable cellular peer like predator with blocked UDP).
	blackholeAddr := startBlackholeUDP(t)
	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	blackholeLink := mesh.FormatPeerLink(deadID.PeerID, blackholeAddr)

	// Secondary peer is a live mesh HTTP node.
	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"node":"healthy-backup"}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: blackholeLink, Token: "tok-fast"},
			{Link: srvTr.Link(), Token: "tok-fast"},
		},
		DirectTimeoutMs: 900,
		StaggerMs:       120,
		DirectOnly:      false,
		ProbePath:       "/api/health",
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "tok-fast")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "unexpected failover resp: %+v", resp)
	tbFailIf(t, !strings.Contains(resp.MatchedLink, srvTr.PeerID().String()), "expected healthy backup peer, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 500*time.Millisecond, "blackhole primary failover should complete well under 500ms, took %v", elapsed)
	tbFailIf(t, currentLastFastPeer() != srvTr.PeerID(), "expected lastFastPeerID to cache winning peer")
	t.Logf("blackhole-primary failover elapsed: %v (vs sequential timeout >=1500ms..13500ms)", elapsed)
}

func TestStartTunnelRaceHealthProbeSkipsHungTransport(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	// Primary TCP listener accepts connections immediately but never responds to HTTP (hung backend).
	hungLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = hungLn.Close() }()
	hungRelease := make(chan struct{})
	defer close(hungRelease)
	go func() {
		for {
			c, aerr := hungLn.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				<-hungRelease
			}(c)
		}
	}()

	// Backup listener responds immediately to /api/health with 200 OK.
	okLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = okLn.Close() }()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"node":"healthy-tc"}`))
	})
	okSrv := &http.Server{Handler: mux}
	go func() { _ = okSrv.Serve(okLn) }()
	defer func() { _ = okSrv.Close() }()

	hungLink := makeValidTailcatTestLink(t, "")
	okLink := makeValidTailcatTestLink(t, "")

	tunnelConnectFn = func(_ context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		targetAddr := okLn.Addr().String()
		if link == hungLink {
			targetAddr = hungLn.Addr().String()
		}
		return func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", targetAddr)
		}, func() error { return nil }, nil
	}

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: hungLink, Token: "probe-tok"},
			{Link: okLink, Token: "probe-tok"},
		},
		DirectTimeoutMs: 900,
		StaggerMs:       120,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  800,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "probe-tok")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "unexpected probe race resp: %+v", resp)
	tbFailIf(t, resp.MatchedLink != okLink, "expected healthy backup to win over hung transport, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 600*time.Millisecond, "health-probed failover took too long: %v", elapsed)
	t.Logf("hung-transport health-probe failover elapsed: %v", elapsed)
}

func BenchmarkStartTunnelRaceBlackholeFailover(b *testing.B) {
	b.Cleanup(func() {
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	blackholeAddr := startBlackholeUDP(b)
	deadID, err := mesh.GenerateIdentity()
	tbMust(b, err)
	blackholeLink := mesh.FormatPeerLink(deadID.PeerID, blackholeAddr)

	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(b, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(b, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: blackholeLink, Token: "bench-tok"},
			{Link: srvTr.Link(), Token: "bench-tok"},
		},
		DirectTimeoutMs: 900,
		StaggerMs:       120,
		DirectOnly:      false,
		ProbePath:       "/api/health",
	}
	specBytes, err := json.Marshal(spec)
	tbMust(b, err)
	specJSON := string(specBytes)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resetLastFastPeerForTest()
		raw := startTunnelJSON(specJSON, "bench-tok")
		var resp tunnelResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil || resp.Error != "" || resp.URL == "" {
			b.Fatalf("race failed: %v %+v", err, resp)
		}
		stopTunnelInternal()
	}
}

func TestPrepareRaceTargetsOnCellularSkipsPrivateLANWhenRemoteExists(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	tbMust(t, err)
	link := tunnel.FormatMeshLinkWithOptions(id.PeerID, "192.168.31.86:4433", mesh.PeerLinkOptions{
		ExtraAddrs:  []string{"192.168.31.186:4433", "[2409:8a55:2a2:b930::264]:4433"},
		TailcatAddr: "tc-sample",
	})

	// On Wi-Fi (OnCellular=false): keep all LAN + WAN addresses.
	wifiPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: link}},
		OnCellular: false,
	}, "tok")
	tbFailIf(t, len(wifiPeers) != 1, "expected 1 wifi peer, got %d", len(wifiPeers))
	tbFailIf(t, len(wifiPeers[0].directAddrs) != 3, "expected 3 directAddrs on wifi, got %+v", wifiPeers[0].directAddrs)

	// On Cellular (OnCellular=true): drop RFC1918 LAN addresses when public WAN IPv6/underlay exists.
	cellPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: link}},
		OnCellular: true,
	}, "tok")
	tbFailIf(t, len(cellPeers) != 1, "expected 1 cellular peer, got %d", len(cellPeers))
	tbFailIf(t, len(cellPeers[0].directAddrs) != 1 || cellPeers[0].directAddrs[0] != "[2409:8a55:2a2:b930::264]:4433",
		"expected only public WAN IPv6 directAddr on cellular, got %+v", cellPeers[0].directAddrs)

	// On Cellular when link has ONLY private LAN + tailcat underlay: drop LAN so underlay connects immediately.
	lanAndTailcat := tunnel.FormatMeshLinkWithOptions(id.PeerID, "192.168.31.86:4433", mesh.PeerLinkOptions{
		TailcatAddr: "tc-sample",
	})
	underlayPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: lanAndTailcat}},
		OnCellular: true,
	}, "tok")
	tbFailIf(t, len(underlayPeers) != 1 || len(underlayPeers[0].directAddrs) != 0 || underlayPeers[0].tailcatAddr != "tc-sample",
		"expected private LAN dropped in favor of tailcat underlay, got %+v", underlayPeers)

	// On Cellular when peer link advertises Tailscale CGNAT 100.64.0.0/10 + tailcat underlay: drop CGNAT IP.
	cgnatAndTailcat := tunnel.FormatMeshLinkWithOptions(id.PeerID, "100.119.227.117:43237", mesh.PeerLinkOptions{
		TailcatAddr: "tc-sample",
	})
	cgnatPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: cgnatAndTailcat}},
		OnCellular: true,
	}, "tok")
	tbFailIf(t, len(cgnatPeers) != 1 || len(cgnatPeers[0].directAddrs) != 0 || cgnatPeers[0].tailcatAddr != "tc-sample",
		"expected unreachable Tailscale CGNAT 100.64/10 dropped on pure cellular in favor of tailcat, got %+v", cgnatPeers)

	// On Cellular when link has ONLY private LAN and NO WAN/underlay: keep as last-resort fallback.
	lanOnly := mesh.FormatPeerLink(id.PeerID, "192.168.31.86:4433")
	fallbackPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{{Link: lanOnly}},
		OnCellular: true,
	}, "tok")
	tbFailIf(t, len(fallbackPeers) != 1 || len(fallbackPeers[0].directAddrs) != 1,
		"expected LAN-only link kept as fallback when no remote path exists, got %+v", fallbackPeers)
}

func TestStartTunnelRaceSkipsUnauthorizedPeerAndConnectsToAuthorizedPeer(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	unauthTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = unauthTr.Close() }()
	unauthLn, err := unauthTr.Listen()
	tbMust(t, err)
	defer func() { _ = unauthLn.Close() }()

	unauthHit := make(chan struct{})
	unauthMux := http.NewServeMux()
	unauthMux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sibling-other-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			select {
			case <-unauthHit:
			default:
				close(unauthHit)
			}
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"node":"wrong-peer"}`))
	})
	unauthSrv := &http.Server{Handler: unauthMux}
	go func() { _ = unauthSrv.Serve(unauthLn) }()
	defer func() { _ = unauthSrv.Close() }()

	authTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = authTr.Close() }()
	authLn, err := authTr.Listen()
	tbMust(t, err)
	defer func() { _ = authLn.Close() }()

	authMux := http.NewServeMux()
	authMux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer profile-primary-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		select {
		case <-unauthHit:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"node":"authorized-peer"}`))
	})
	authSrv := &http.Server{Handler: authMux}
	go func() { _ = authSrv.Serve(authLn) }()
	defer func() { _ = authSrv.Close() }()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: unauthTr.Link(), Token: "profile-primary-token"},
			{Link: authTr.Link(), Token: "profile-primary-token"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       100,
		DirectOnly:      true,
		ProbePath:       "/api/health",
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "profile-primary-token")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "expected authorized peer to win despite fast 401 peer, got %+v", resp)
	tbFailIf(t, !strings.Contains(resp.MatchedLink, authTr.PeerID().String()),
		"expected authorized peer %s to win, got %q", authTr.PeerID().String(), resp.MatchedLink)
}

func TestNormalizeRaceProbePath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"/api/health", "/api/health?checkHarnesses=0"},
		{"api/health", "/api/health?checkHarnesses=0"},
		{"/api/health?stuckSec=60", "/api/health?stuckSec=60&checkHarnesses=0"},
		{"/api/health?checkHarnesses=1", "/api/health?checkHarnesses=1"},
		{"/api/health?checkHarnesses=0", "/api/health?checkHarnesses=0"},
		{"/healthz", "/healthz"},
	}
	for _, tc := range cases {
		if got := normalizeRaceProbePath(tc.in); got != tc.want {
			t.Errorf("normalizeRaceProbePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProbeRaceOutcomeNormalizesAPIHealthAndSanitizesTimeout(t *testing.T) {
	reqURI := make(chan string, 1)
	release := make(chan struct{})
	defer close(release)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case reqURI <- r.URL.RequestURI():
		default:
		}
		<-release
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	addr := ln.Addr().String()
	out := raceDialOutcome{
		dial: func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", addr)
		},
		token: "tok-test",
	}

	err = probeRaceOutcome(context.Background(), out, "/api/health", 120*time.Millisecond)
	tbFailIf(t, err == nil, "expected timeout error from hung /api/health handler")
	gotErr := err.Error()
	tbFailIf(t, strings.Contains(gotErr, "pebble.race.local"), "error must not leak synthetic race hostname: %q", gotErr)
	tbFailIf(t, strings.Contains(gotErr, "net/http:"), "error must not leak raw net/http error: %q", gotErr)
	tbFailIf(t, !strings.Contains(gotErr, "timed out"), "expected clean timeout message, got %q", gotErr)

	select {
	case gotURI := <-reqURI:
		tbFailIf(t, gotURI != "/api/health?checkHarnesses=0", "expected probe URI /api/health?checkHarnesses=0, got %q", gotURI)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for server to receive /api/health probe")
	}
}

func TestProbeRaceOutcomePreservesCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := raceDialOutcome{
		dial: func(dctx context.Context) (net.Conn, error) {
			return nil, dctx.Err()
		},
	}
	err := probeRaceOutcome(ctx, out, "/api/health", 500*time.Millisecond)
	tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
}

func TestProbeRaceOutcomeRetriesOnceOnStaleHeaderTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)

	hungLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = hungLn.Close() }()
	hungSrv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	})}
	go func() { _ = hungSrv.Serve(hungLn) }()
	defer func() { _ = hungSrv.Close() }()

	okLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = okLn.Close() }()
	okSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})}
	go func() { _ = okSrv.Serve(okLn) }()
	defer func() { _ = okSrv.Close() }()

	var attempts int
	hungAddr := hungLn.Addr().String()
	okAddr := okLn.Addr().String()
	out := raceDialOutcome{
		dial: func(dctx context.Context) (net.Conn, error) {
			attempts++
			if attempts == 1 {
				return (&net.Dialer{}).DialContext(dctx, "tcp", hungAddr)
			}
			return (&net.Dialer{}).DialContext(dctx, "tcp", okAddr)
		},
		token: "tok-retry",
	}

	err = probeRaceOutcome(context.Background(), out, "/api/health", 400*time.Millisecond)
	tbFailIf(t, err != nil, "expected retry on fresh dial to recover from stale header timeout, got %v", err)
	tbFailIf(t, attempts != 2, "expected exactly 2 dial attempts, got %d", attempts)
}

func TestStartTunnelRaceFallsBackWhenFirstCandidateHangsOnResponseHeaders(t *testing.T) {
	t.Cleanup(stopTunnelInternal)
	release := make(chan struct{})
	defer close(release)
	hungHit := make(chan struct{})

	hungTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = hungTr.Close() }()
	hungLn, err := hungTr.Listen()
	tbMust(t, err)
	defer func() { _ = hungLn.Close() }()
	hungSrv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		select {
		case <-hungHit:
		default:
			close(hungHit)
		}
		<-release
	})}
	go func() { _ = hungSrv.Serve(hungLn) }()
	defer func() { _ = hungSrv.Close() }()

	okTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = okTr.Close() }()
	okLn, err := okTr.Listen()
	tbMust(t, err)
	defer func() { _ = okLn.Close() }()
	okSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hungHit:
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"node":"healthy"}`))
	})}
	go func() { _ = okSrv.Serve(okLn) }()
	defer func() { _ = okSrv.Close() }()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: hungTr.Link(), Token: "tok-race"},
			{Link: okTr.Link(), Token: "tok-race"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       50,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  350,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "tok-race")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "expected healthy fallback peer to win over hung-header peer, got %+v", resp)
	tbFailIf(t, !strings.Contains(resp.MatchedLink, okTr.PeerID().String()),
		"expected healthy peer %s to win, got %q", okTr.PeerID().String(), resp.MatchedLink)
}

func TestSanitizeRaceProbeErrorNeverLeaksSyntheticHost(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "header timeout",
			err:  errors.New(`Get "http://pebble.race.local/api/health": net/http: timeout awaiting response headers`),
			want: "host health probe timed out after 800ms",
		},
		{
			name: "generic net/http error",
			err:  errors.New(`Get "http://pebble.race.local/api/health": net/http: connection reset`),
			want: "host health probe failed:",
		},
	}
	for _, tc := range cases {
		got := sanitizeRaceProbeError(tc.err, 800*time.Millisecond).Error()
		tbFailIf(t, strings.Contains(got, "pebble.race.local"), "%s leaked hostname: %q", tc.name, got)
		tbFailIf(t, strings.Contains(got, "net/http:"), "%s leaked net/http: %q", tc.name, got)
		tbFailIf(t, !strings.Contains(got, tc.want), "%s = %q, want substring %q", tc.name, got, tc.want)
	}
}

func TestProbeRaceOutcomeUnauthorizedNamesHostAndHidesToken(t *testing.T) {
	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	cliTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = cliTr.Close() }()

	secretTok := "super-secret-token-should-not-appear"
	linkWithFrag := srvTr.Link() + "#token=" + secretTok
	out := raceDialOutcome{
		dial:        cliTr.DialFunc(srvTr.Link()),
		token:       secretTok,
		matchedLink: linkWithFrag,
	}
	probeErr := probeRaceOutcomeOnce(context.Background(), out, "/api/health", 2*time.Second)
	tbFailNowIf(t, probeErr == nil, "expected 401 probe error")
	msg := probeErr.Error()
	shortPeer := srvTr.PeerID().String()[:8]
	tbFailIf(t, !isRaceProbeUnauthorizedError(probeErr), "expected unauthorized classifier true for %q", msg)
	tbFailIf(t, !strings.Contains(msg, "status 401"), "expected status 401 in %q", msg)
	tbFailIf(t, !strings.Contains(msg, shortPeer), "expected short peer id %q in %q", shortPeer, msg)
	tbFailIf(t, strings.Contains(msg, secretTok), "secret token leaked in %q", msg)
	tbFailIf(t, strings.Contains(msg, "#token="), "fragment token leaked in %q", msg)
}

func TestRaceOutcomeHostLabelFormatsAllSchemes(t *testing.T) {
	if got := raceOutcomeHostLabel("tailscale://pebble-mac.ts.net:3789#token=abc"); got != "pebble-mac.ts.net:3789" {
		t.Fatalf("tailscale label = %q, want pebble-mac.ts.net:3789", got)
	}
	if got := raceOutcomeHostLabel("tailcat://deadbeef01234567/api#token=xyz"); !strings.HasPrefix(got, "tailcat:deadbeef") {
		t.Fatalf("tailcat label = %q, want tailcat:deadbeef prefix", got)
	}
	if got := raceOutcomeHostLabel(""); got != "" {
		t.Fatalf("empty label = %q, want empty", got)
	}
}

func TestStartTunnelRacePrefersUnauthorizedErrorOverTimeout(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	unauthTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = unauthTr.Close() }()
	unauthLn, err := unauthTr.Listen()
	tbMust(t, err)
	defer func() { _ = unauthLn.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(unauthLn) }()
	defer func() { _ = srv.Close() }()

	deadTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	deadLink := deadTr.Link()
	_ = deadTr.Close()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: unauthTr.Link(), Token: "wrong-token"},
			{Link: deadLink, Token: "other-token"},
		},
		DirectTimeoutMs: 400,
		StaggerMs:       50,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  800,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "default-token")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.URL != "", "expected error, got url=%q", resp.URL)
	shortPeer := unauthTr.PeerID().String()[:8]
	tbFailIf(t, !strings.Contains(resp.Error, "unauthorized status 401"), "expected 401 error, got %q", resp.Error)
	tbFailIf(t, !strings.Contains(resp.Error, shortPeer), "expected rejecting peer %q in %q", shortPeer, resp.Error)
}

func TestStartTunnelRaceSiblingUnauthorizedDoesNotMaskPrimaryTimeout(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	siblingTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = siblingTr.Close() }()
	siblingLn, err := siblingTr.Listen()
	tbMust(t, err)
	defer func() { _ = siblingLn.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(siblingLn) }()
	defer func() { _ = srv.Close() }()

	primaryTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	primaryPeerID := primaryTr.PeerID().String()
	primaryDeadLink := primaryTr.Link()
	_ = primaryTr.Close()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: siblingTr.Link(), Token: "primary-only-token"},
			{Link: primaryDeadLink, Token: "primary-only-token"},
		},
		PrimaryPeerID:   primaryPeerID,
		DirectTimeoutMs: 1200,
		StaggerMs:       50,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  1500,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "primary-only-token")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.URL != "", "expected error, got url=%q", resp.URL)
	tbFailIf(t, strings.Contains(strings.ToLower(resp.Error), "unauthorized status 401"), "sibling 401 must not mask primary timeout, got %q", resp.Error)
	tbFailIf(t, !strings.Contains(resp.Error, "sibling peer rejected token"), "expected sanitized sibling rejection note in %q", resp.Error)
}

func TestStartTunnelRacePrimaryUnauthorizedStillReports401(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	primaryTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = primaryTr.Close() }()
	primaryLn, err := primaryTr.Listen()
	tbMust(t, err)
	defer func() { _ = primaryLn.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(primaryLn) }()
	defer func() { _ = srv.Close() }()

	deadSiblingTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	deadSiblingLink := deadSiblingTr.Link()
	_ = deadSiblingTr.Close()

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: primaryTr.Link(), Token: "revoked-token"},
			{Link: deadSiblingLink, Token: "revoked-token"},
		},
		PrimaryPeerID:   primaryTr.PeerID().String(),
		DirectTimeoutMs: 1200,
		StaggerMs:       50,
		DirectOnly:      true,
		ProbePath:       "/api/health",
		ProbeTimeoutMs:  1500,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "revoked-token")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.URL != "", "expected error, got url=%q", resp.URL)
	shortPeer := primaryTr.PeerID().String()[:8]
	tbFailIf(t, !strings.Contains(resp.Error, "unauthorized status 401"), "primary 401 must still report unauthorized, got %q", resp.Error)
	tbFailIf(t, !strings.Contains(resp.Error, shortPeer), "expected primary rejecting peer %q in %q", shortPeer, resp.Error)
}

func TestStartTunnelRaceClearsStaleLastFastPeerOnFailure(t *testing.T) {
	t.Cleanup(func() {
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	deadTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	deadPeer := deadTr.PeerID()
	deadLink := deadTr.Link()
	_ = deadTr.Close()

	rememberLastFastPeer(deadPeer, "127.0.0.1:59999")
	tbFailIf(t, currentLastFastPeer() != deadPeer, "expected cached lastFastPeer before failing race")

	spec := tunnelRaceSpec{
		Candidates:      []tunnelRaceCandidate{{Link: deadLink, Token: "tok"}},
		DirectTimeoutMs: 200,
		DirectOnly:      true,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "tok")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error == "", "expected race failure against closed peer")
	tbFailIf(t, !currentLastFastPeer().IsZero(), "expected stale lastFastPeer to be cleared after failed race, still got %s", currentLastFastPeer())
}

func TestStartTunnelRaceAggregatesCandidateErrors(t *testing.T) {
	origTC := tunnelConnectFn
	origBrowse := browseLANPeersForRaceFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		browseLANPeersForRaceFn = origBrowse
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	mdnsDone := make(chan struct{})
	var mdnsOnce sync.Once
	browseLANPeersForRaceFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		mdnsOnce.Do(func() { close(mdnsDone) })
		return nil, errors.New("mdns browse boom")
	}
	tunnelConnectFn = func(uctx context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		select {
		case <-mdnsDone:
		case <-uctx.Done():
		}
		return nil, nil, errors.New("tailcat relay timeout")
	}

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadLAN := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadLAN, Token: "tok"},
			{Link: tcLink, Token: "tok"},
		},
		DirectTimeoutMs: 150,
		StaggerMs:       50,
		DirectOnly:      false,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "tok")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.URL != "", "expected failure, got url=%q", resp.URL)
	tbFailIf(t, !strings.Contains(resp.Error, "mdns: mdns browse boom"), "expected mdns error in aggregate, got %q", resp.Error)
	tbFailIf(t, !strings.Contains(resp.Error, "tailcat: tailcat relay timeout"), "expected tailcat error in aggregate, got %q", resp.Error)
	tbFailIf(t, !strings.Contains(resp.Error, "wan:"), "expected direct wan error in aggregate, got %q", resp.Error)
}

func TestResolveRaceGraceClamping(t *testing.T) {
	cases := []struct {
		name     string
		ms       int
		disabled bool
		def      time.Duration
		maxVal   time.Duration
		want     time.Duration
	}{
		{"default on zero", 0, false, defaultIndirectGrace, maxIndirectGrace, defaultIndirectGrace},
		{"default on negative", -20, false, defaultIndirectGrace, maxIndirectGrace, defaultIndirectGrace},
		{"explicit value in range", 75, false, defaultIndirectGrace, maxIndirectGrace, 75 * time.Millisecond},
		{"clamped to max indirect", 999, false, defaultIndirectGrace, maxIndirectGrace, maxIndirectGrace},
		{"clamped to max primary", 600, false, defaultPrimaryGrace, maxPrimaryGrace, maxPrimaryGrace},
		{"disabled overrides value", 200, true, defaultIndirectGrace, maxIndirectGrace, 0},
	}
	for _, tc := range cases {
		if got := resolveRaceGrace(tc.ms, tc.disabled, tc.def, tc.maxVal); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDialTunnelRaceIndirectGracePrefersMDNSOverEarlierTailcat(t *testing.T) {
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
		_, _ = w.Write([]byte(`{"ok":true,"via":"mdns"}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	_, realAddr, err := tunnel.ParseMeshLink(srvTr.Link())
	tbMust(t, err)
	staleLAN := tunnel.FormatMeshLink(srvTr.PeerID(), "192.0.2.1:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	var tailcatClosed sync.WaitGroup
	tailcatClosed.Add(1)
	var closeOnce sync.Once
	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		return func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", "127.0.0.1:0")
		}, func() error {
			closeOnce.Do(tailcatClosed.Done)
			return nil
		}, nil
	}

	// Delay mDNS by 30ms after tailcat wins (which wins right away with no probe).
	browseLANPeersForRaceFn = func(ctx context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		select {
		case <-time.After(35 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []mesh.LANDiscoveredPeer{{
			PeerID: srvTr.PeerID().String(),
			Addrs:  []string{realAddr},
		}}, nil
	}

	meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: staleLAN, Token: "tok-g"},
			{Link: tcLink, Token: "tok-g"},
		},
	}, "tok-g")

	// With indirect grace enabled (500ms headroom for mDNS + QUIC/TLS under -race), mDNS wins over earlier tailcat.
	out := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 800*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 500*time.Millisecond, 250*time.Millisecond)
	tbFailIf(t, out.err != nil, "expected mDNS winner, got err=%v", out.err)
	tbFailIf(t, out.source != "mdns", "expected source=mdns during grace window, got %q (link=%q)", out.source, out.matchedLink)
	tbFailIf(t, !strings.Contains(out.matchedLink, realAddr), "expected recovered addr %q in %q", realAddr, out.matchedLink)
	if out.closeClient != nil {
		defer func() { _ = out.closeClient() }()
	}

	done := make(chan struct{})
	go func() {
		tailcatClosed.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("expected provisional tailcat client to be closed when mDNS won")
	}
}

func TestDialTunnelRaceIndirectGracePromotesImmediatelyWhenLANDiesEarly(t *testing.T) {
	origTC := tunnelConnectFn
	origBrowse := browseLANPeersForRaceFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		browseLANPeersForRaceFn = origBrowse
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadLAN := mesh.FormatPeerLink(deadID.PeerID, "192.168.1.250:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	// Force LAN direct worker to fail quickly by returning error from mesh transport.
	origMeshRace := meshRaceTransportFn
	t.Cleanup(func() { meshRaceTransportFn = origMeshRace })
	browseLANPeersForRaceFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		return nil, errors.New("no lan peers")
	}

	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		return func(_ context.Context) (net.Conn, error) { return nil, errors.New("unused") }, func() error { return nil }, nil
	}

	meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadLAN, Token: "tok-e"},
			{Link: tcLink, Token: "tok-e"},
		},
	}, "tok-e")

	// Set a long 400ms indirect grace so we can deterministically prove early promotion.
	// Note: use DirectTimeoutMs=150ms; deadLAN fails at ~150ms, mDNS fails at ~25ms.
	// With tailcat winning immediately (stagger 25ms), it MUST promote right after deadLAN
	// finishes (~150ms), NOT wait an extra 400ms!
	start := time.Now()
	out := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 150*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 400*time.Millisecond, 50*time.Millisecond)
	elapsed := time.Since(start)
	tbFailIf(t, out.err != nil, "expected tailcat fallback, got err=%v", out.err)
	tbFailIf(t, out.source != "tailcat", "expected source=tailcat, got %q", out.source)
	tbFailIf(t, elapsed >= 350*time.Millisecond, "expected immediate promotion when LAN fails early (without 400ms grace), took %v", elapsed)
}

func TestDialTunnelRacePrimaryGracePrefersPrimaryOverEarlierSibling(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	siblingLink := makeValidTailcatTestLink(t, "")
	primaryLink := makeValidTailcatTestLink(t, "")

	var siblingClosed sync.WaitGroup
	siblingClosed.Add(1)
	var closeOnce sync.Once

	tunnelConnectFn = func(uctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		if link == primaryLink {
			select {
			case <-time.After(20 * time.Millisecond):
			case <-uctx.Done():
				return nil, nil, uctx.Err()
			}
			return func(_ context.Context) (net.Conn, error) { return nil, errors.New("unused") }, func() error { return nil }, nil
		}
		return func(_ context.Context) (net.Conn, error) { return nil, errors.New("unused") }, func() error {
			closeOnce.Do(siblingClosed.Done)
			return nil
		}, nil
	}

	meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: siblingLink, Token: "tok-s", Primary: false},
			{Link: primaryLink, Token: "tok-p", Primary: true},
		},
	}, "tok")

	start := time.Now()
	out := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 500*time.Millisecond, 25*time.Millisecond, 2*time.Second, "", 500*time.Millisecond, false, 500*time.Millisecond, 250*time.Millisecond)
	elapsed := time.Since(start)
	tbFailIf(t, out.err != nil, "expected primary winner, got err=%v", out.err)
	tbFailIf(t, !out.isPrimary || out.matchedLink != primaryLink, "expected primary peer to win, got isPrimary=%v link=%q", out.isPrimary, out.matchedLink)
	tbFailIf(t, elapsed > 500*time.Millisecond, "expected primary grace promotion within window, took %v", elapsed)

	done := make(chan struct{})
	go func() {
		siblingClosed.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("expected provisional sibling client to be closed when primary won")
	}
}

func TestDialTunnelRacePrimaryGraceDoesNotReplaceDirectLANWithPrimaryIndirect(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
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

	primaryTC := makeValidTailcatTestLink(t, "")
	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		return func(_ context.Context) (net.Conn, error) { return nil, errors.New("unused") }, func() error { return nil }, nil
	}

	meshPeers, others := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: srvTr.Link(), Token: "tok-lan", Primary: false},
			{Link: primaryTC, Token: "tok-pri", Primary: true},
		},
	}, "tok")

	out := dialTunnelRaceWithGrace(context.Background(), meshPeers, others, 800*time.Millisecond, 25*time.Millisecond, 2*time.Second, "/api/health", 500*time.Millisecond, false, 500*time.Millisecond, 250*time.Millisecond)
	tbFailIf(t, out.err != nil, "expected direct LAN winner, got err=%v", out.err)
	tbFailIf(t, !isDirectLANSource(out.source), "expected direct LAN source to win over primary indirect, got %q", out.source)
	tbFailIf(t, out.probeRTT <= 0, "expected probeRTT > 0 when probePath is set, got %v", out.probeRTT)
	if out.closeClient != nil {
		defer func() { _ = out.closeClient() }()
	}
}

func TestPrepareRaceTargetsOnCellularDropsPrivateOnlyPeersWhenRemoteExists(t *testing.T) {
	remoteID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	cgnatOnlyID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	lanOnlyID, err := mesh.GenerateIdentity()
	tbMust(t, err)

	remoteLink := tunnel.FormatMeshLinkWithOptions(remoteID.PeerID, "192.168.50.90:4433", mesh.PeerLinkOptions{
		ExtraAddrs:  []string{"[2409:8a55:2ac:1730::264]:4433"},
		TailcatAddr: "tc-remote",
	})
	cgnatOnlyLink := mesh.FormatPeerLink(cgnatOnlyID.PeerID, "100.68.169.107:4433")
	lanOnlyLink := mesh.FormatPeerLink(lanOnlyID.PeerID, "192.168.50.91:4433")

	cellPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: remoteLink},
			{Link: cgnatOnlyLink},
			{Link: lanOnlyLink},
		},
		OnCellular: true,
	}, "tok")
	tbFailIf(t, len(cellPeers) != 1, "expected only remote peer kept on cellular, got %d peers", len(cellPeers))
	tbFailIf(t, cellPeers[0].peerID != remoteID.PeerID, "expected remote peer kept, got %s", cellPeers[0].peerID)
	tbFailIf(t, len(cellPeers[0].directAddrs) != 1 || cellPeers[0].directAddrs[0] != "[2409:8a55:2ac:1730::264]:4433",
		"expected only WAN IPv6 directAddr, got %+v", cellPeers[0].directAddrs)

	// On Wi-Fi (OnCellular=false), all 3 peers are retained.
	wifiPeers, _ := prepareRaceTargets(tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: remoteLink},
			{Link: cgnatOnlyLink},
			{Link: lanOnlyLink},
		},
		OnCellular: false,
	}, "tok")
	tbFailIf(t, len(wifiPeers) != 3, "expected all 3 peers on wifi, got %d", len(wifiPeers))
}

func TestStartTunnelRaceOnCellularSkipsMDNS(t *testing.T) {
	origBrowse := browseLANPeersForRaceFn
	t.Cleanup(func() {
		browseLANPeersForRaceFn = origBrowse
		stopTunnelInternal()
		resetLastFastPeerForTest()
	})
	resetLastFastPeerForTest()

	mdnsCalled := make(chan struct{}, 1)
	browseLANPeersForRaceFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		select {
		case mdnsCalled <- struct{}{}:
		default:
		}
		return nil, errors.New("mdns should not run on cellular")
	}

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadWAN := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")
	spec := tunnelRaceSpec{
		Candidates:      []tunnelRaceCandidate{{Link: deadWAN, Token: "tok"}},
		DirectTimeoutMs: 150,
		StaggerMs:       50,
		OnCellular:      true,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	raw := startTunnelJSON(string(specBytes), "tok")
	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.URL != "", "expected race failure, got url=%q", resp.URL)
	select {
	case <-mdnsCalled:
		t.Fatal("mDNS discovery must not run when OnCellular is true")
	default:
	}
	tbFailIf(t, strings.Contains(resp.Error, "mdns:"), "cellular race error must not include mdns noise, got %q", resp.Error)
	tbFailIf(t, resp.ErrorCode != errCodeTunnelTimeout, "expected tunnel_timeout errorCode, got %q (err=%q)", resp.ErrorCode, resp.Error)
	tbFailIf(t, resp.Detail == "", "expected non-empty technical detail in tunnelResp")
}

func TestSummarizeRaceErrorsDeduplicatesAndPrioritizesFallback(t *testing.T) {
	entries := []mesh.RaceErrorEntry{
		{Source: "mdns", Err: errors.New("mdns no matching lan peer")},
		{Source: "lan", Err: context.DeadlineExceeded},
		{Source: "wan", Err: context.DeadlineExceeded},
		{Source: "wan", Err: context.DeadlineExceeded},
		{Source: "cgnat", Err: context.DeadlineExceeded},
		{Source: "tailcat", Err: errors.New("tailcat dial udp 4433: context deadline exceeded")},
	}
	agg := summarizeRaceErrors(entries, "all tunnel race candidates failed")
	msg := agg.Error()
	tbFailIf(t, !strings.HasPrefix(msg, "tailcat: "), "expected tailcat error prioritized first, got %q", msg)
	tbFailIf(t, !strings.Contains(msg, "wan: context deadline exceeded (x2)"), "expected deduplicated wan count, got %q", msg)
	tbFailIf(t, strings.Count(msg, "wan:") != 1, "expected exactly 1 wan summary entry, got %q", msg)
	resp := tunnelRespFromError(agg)
	tbFailIf(t, resp.ErrorCode != errCodeTunnelTimeout, "expected tunnel_timeout for timeout-only race (ignoring mdns), got %q", resp.ErrorCode)
	tbFailIf(t, resp.Detail != msg, "expected Detail to preserve deduplicated summary, got %q", resp.Detail)

	relayErr := summarizeRaceErrors([]mesh.RaceErrorEntry{
		{Source: "wan", Err: errors.New("connection refused")},
		{Source: "relay", Err: errors.New("relay handshake rejected")},
	}, "all tunnel race candidates failed")
	tbFailIf(t, !strings.HasPrefix(relayErr.Error(), "relay: "), "expected relay error first, got %q", relayErr.Error())
	tbFailIf(t, tunnelRespFromError(relayErr).ErrorCode != errCodeTunnelRelayFailed, "expected tunnel_relay_failed, got %q", tunnelRespFromError(relayErr).ErrorCode)

	unreachErr := summarizeRaceErrors([]mesh.RaceErrorEntry{
		{Source: "wan", Err: errors.New("no route to host")},
	}, "all tunnel race candidates failed")
	tbFailIf(t, tunnelRespFromError(unreachErr).ErrorCode != errCodeTunnelUnreachable, "expected tunnel_unreachable, got %q", tunnelRespFromError(unreachErr).ErrorCode)
}

func TestIsCGNATOnlyAddrs(t *testing.T) {
	tbFailIf(t, !isCGNATOnlyAddrs([]string{"100.68.169.107:4433"}), "single Tailscale CGNAT should be CGNAT-only")
	tbFailIf(t, !isCGNATOnlyAddrs([]string{"100.64.0.1:4433", "100.127.255.254:4433"}), "multiple CGNAT addrs should be CGNAT-only")
	tbFailIf(t, isCGNATOnlyAddrs([]string{"192.168.50.1:4433"}), "RFC1918 is LAN, not CGNAT-only")
	tbFailIf(t, isCGNATOnlyAddrs([]string{"100.68.169.107:4433", "[2409:8a55::1]:4433"}), "mixed CGNAT + public IPv6 is not CGNAT-only")
	tbFailIf(t, isCGNATOnlyAddrs(nil), "empty addrs is not CGNAT-only")
}
