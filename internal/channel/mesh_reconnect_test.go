package channel

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOnLANDiscoveredPeerRecoversStalePortAndPersistsEndpoint(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hostA, _ := newTestMeshHTTPServer(t, "host-a-secret")
	hostB, srvB := newTestMeshHTTPServer(t, "host-b-secret")

	peerA := hostA.MeshNode().PeerID()
	liveAddrA := hostA.MeshNode().LocalAddr().String()
	staleLinkA := mesh.FormatPeerLink(peerA, "127.0.0.1:1") + "#token=host-a-secret"
	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "predator", Label: "Predator", URL: staleLinkA, Priority: 20}), "UpsertClusterPeer: %v")

	loopCtx, loopCancel := context.WithCancel(ctx)
	defer loopCancel()
	go srvB.runFleetHeartbeatLoop(loopCtx)

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		srvB.fleetObsMu.Lock()
		_, hasObs := srvB.fleetPeerObs["predator"]
		srvB.fleetObsMu.Unlock()
		if hasObs {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	srvB.fleetObsMu.Lock()
	initialObs := srvB.fleetPeerObs["predator"]
	srvB.fleetObsMu.Unlock()
	tbFailIf(t, initialObs.Online, "expected predator to start offline on stale port")

	start := time.Now()
	srvB.onLANDiscoveredPeer(mesh.LANDiscoveredPeer{
		PeerID:   peerA.String(),
		HostID:   "predator",
		Name:     "Predator",
		Addrs:    []string{liveAddrA},
		MeshLink: mesh.FormatPeerLink(peerA, liveAddrA),
	})

	const maxRecoverWait = 20 * time.Second
	recovered := false
	recoverDeadline := time.Now().Add(maxRecoverWait)
	for time.Now().Before(recoverDeadline) {
		srvB.fleetObsMu.Lock()
		obs := srvB.fleetPeerObs["predator"]
		srvB.fleetObsMu.Unlock()
		if obs.Online {
			recovered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, !recovered, "expected passive LAN discovery to bring peer online quickly (elapsed=%v)", time.Since(start))
	tbFailIf(t, time.Since(start) > maxRecoverWait, "recovery took too long: %v", time.Since(start))

	gotAddrs := hostB.MeshNode().PeerAddrs(peerA)
	tbFailIf(t, len(gotAddrs) == 0 || gotAddrs[0] != liveAddrA, "expected live addr %s at head of peerAddrs, got %v", liveAddrA, gotAddrs)
	tbFailIf(t, !hostB.RefreshPeerMeshEndpoint("predator", peerA, liveAddrA) && !strings.Contains(hostB.Config().Sync.Peers[0].URL, liveAddrA), "expected RefreshPeerMeshEndpoint to support updating mesh url to %s", liveAddrA)
}

func TestEvaluateFleetOwnershipProbesPeersConcurrently(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	hostB, srvB := newTestMeshHTTPServer(t, "tok")
	slowHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(350 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"selfHostId":"slow","roleState":"standby","version":"0.2.150","hosts":[]}`))
	})
	s1 := httptest.NewServer(slowHandler)
	defer s1.Close()
	s2 := httptest.NewServer(slowHandler)
	defer s2.Close()
	s3 := httptest.NewServer(slowHandler)
	defer s3.Close()

	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "p1", URL: s1.URL, Priority: 20}), "p1: %v")
	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "p2", URL: s2.URL, Priority: 21}), "p2: %v")
	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "p3", URL: s3.URL, Priority: 22}), "p3: %v")

	start := time.Now()
	srvB.evaluateFleetOwnership(ctx)
	elapsed := time.Since(start)
	tbFailIf(t, elapsed > 850*time.Millisecond, "expected 3x350ms probes to run concurrently (<850ms), took %v", elapsed)

	srvB.fleetObsMu.Lock()
	defer srvB.fleetObsMu.Unlock()
	for _, id := range []string{"p1", "p2", "p3"} {
		tbFailIf(t, !srvB.fleetPeerObs[id].Online, "expected peer %s online", id)
	}
}

func TestRefreshPeerMeshEndpointPreservesParamsAndRejectsWrongPeer(t *testing.T) {
	t.Parallel()
	hostB, _ := newTestMeshHTTPServer(t, "tok")
	idRight := tbVal(mesh.GenerateIdentity())(t, "idRight: %v")
	idWrong := tbVal(mesh.GenerateIdentity())(t, "idWrong: %v")

	origURL := mesh.FormatPeerLinkWithOptions(idRight.PeerID, "192.168.31.13:46167", mesh.PeerLinkOptions{
		Relay:       "https://relay.example.com",
		TailcatAddr: "tc-predator-123",
	}) + "#token=secret-xyz"
	tbMustf(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: "predator", Label: "Predator", URL: origURL, Priority: 20}), "UpsertClusterPeer: %v")

	tbFailIf(t, hostB.RefreshPeerMeshEndpoint("predator", idWrong.PeerID, "192.168.31.13:55894"), "mismatched peerID must not rewrite configured peer URL")
	tbFailIf(t, hostB.RefreshPeerMeshEndpoint("predator", idRight.PeerID, "127.0.0.1:55894"), "loopback addr must not overwrite non-loopback LAN addr")
	tbFailIf(t, !hostB.RefreshPeerMeshEndpoint("predator", idRight.PeerID, "192.168.31.13:55894"), "expected matching peerID to update LAN port")

	_, peers, _, _ := hostB.ClusterSyncSnapshot()
	tbFailIf(t, len(peers) != 1, "expected 1 peer, got %d", len(peers))
	gotURL := peers[0].URL
	tbFailIf(t, !strings.Contains(gotURL, "@192.168.31.13:55894?"), "expected updated port in %q", gotURL)
	tbFailIf(t, !strings.Contains(gotURL, "relay=https%3A%2F%2Frelay.example.com"), "expected relay preserved in %q", gotURL)
	tbFailIf(t, !strings.Contains(gotURL, "tailcat=tc-predator-123"), "expected tailcat preserved in %q", gotURL)
	tbFailIf(t, !strings.HasSuffix(gotURL, "#token=secret-xyz"), "expected token fragment preserved in %q", gotURL)
}
