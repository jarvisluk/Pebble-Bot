package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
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
