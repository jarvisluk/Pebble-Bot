package main

import (
	"bot-hub/internal/tunnel"
	"context"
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
