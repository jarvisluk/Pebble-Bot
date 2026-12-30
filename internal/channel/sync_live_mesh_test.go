package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveSyncPeerHostsIncludesTrustedConnectedMeshPeersAndExcludesUntrustedOrRevoked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hubA, srvA := newTestMeshHTTPServer(t, "host-a-tok")
	hubTrusted, _ := newTestMeshHTTPServer(t, "host-trusted-tok")
	hubUntrusted, _ := newTestMeshHTTPServer(t, "host-untrusted-tok")
	hubStatic, _ := newTestMeshHTTPServer(t, "host-static-tok")

	mnA := hubA.MeshNode()
	mnTrusted := hubTrusted.MeshNode()
	mnUntrusted := hubUntrusted.MeshNode()
	mnStatic := hubStatic.MeshNode()

	// Trust node-trusted and node-static on A; leave node-untrusted untrusted.
	hubA.RegisterDeviceMeshPeer("node-trusted", mnTrusted.PeerID(), mnTrusted.LocalAddr().String())
	hubA.RegisterDeviceMeshPeer("node-static", mnStatic.PeerID(), mnStatic.LocalAddr().String())
	if err := hubA.UpsertClusterPeer(config.SyncPeerConfig{
		ID:       "node-static",
		Label:    "node-static",
		URL:      "pebble://mesh/" + mnStatic.PeerID().String(),
		Priority: 20,
	}); err != nil {
		t.Fatalf("UpsertClusterPeer: %v", err)
	}

	// Establish mesh connections from A to all three peers.
	// Note: for untrusted, initiate the connection from untrusted->A so A never registers it as trusted.
	hubUntrusted.RegisterDeviceMeshPeer("node-a", mnA.PeerID(), mnA.LocalAddr().String())
	if _, err := mnA.Ping(ctx, mnTrusted.PeerID()); err != nil {
		t.Fatalf("Ping trusted: %v", err)
	}
	if _, err := mnA.Ping(ctx, mnStatic.PeerID()); err != nil {
		t.Fatalf("Ping static: %v", err)
	}
	if _, err := mnUntrusted.Ping(ctx, mnA.PeerID()); err != nil {
		// Untrusted peer may be rejected at handshake; if rejected, liveSyncPeerHosts will also exclude it.
		t.Logf("Ping from untrusted->A returned err (expected if strict handshake): %v", err)
	}

	got := srvA.liveSyncPeerHosts()
	var (
		hasStatic    bool
		hasTrusted   bool
		hasUntrusted bool
		staticCount  int
	)
	for _, p := range got {
		switch {
		case p.ID == "node-static" || strings.Contains(p.URL, mnStatic.PeerID().String()):
			hasStatic = true
			staticCount++
		case strings.Contains(p.URL, mnTrusted.PeerID().String()):
			hasTrusted = true
		case strings.Contains(p.URL, mnUntrusted.PeerID().String()):
			hasUntrusted = true
		}
	}
	if !hasStatic || staticCount != 1 {
		t.Fatalf("expected exactly 1 entry for static peer, got hasStatic=%v count=%d peers=%+v", hasStatic, staticCount, got)
	}
	if !hasTrusted {
		t.Fatalf("expected connected trusted mesh peer to be included in liveSyncPeerHosts, got %+v", got)
	}
	if hasUntrusted {
		t.Fatalf("expected connected untrusted mesh peer to be excluded from liveSyncPeerHosts, got %+v", got)
	}

	// Verify static configuredPeerHosts() still only returns the static entry.
	if staticOnly := srvA.configuredPeerHosts(); len(staticOnly) != 1 || staticOnly[0].ID != "node-static" {
		t.Fatalf("expected configuredPeerHosts() to stay static-only, got %+v", staticOnly)
	}

	// Revoke node-trusted and verify it is immediately excluded from liveSyncPeerHosts().
	hubA.RevokeMeshPeer(mnTrusted.PeerID())
	afterRevoke := srvA.liveSyncPeerHosts()
	for _, p := range afterRevoke {
		if strings.Contains(p.URL, mnTrusted.PeerID().String()) {
			t.Fatalf("expected revoked peer to be excluded from liveSyncPeerHosts, got %+v", afterRevoke)
		}
	}
}

func TestLiveSyncOfflineMeshPeerZeroSpinAndSingleReconnectReconcile(t *testing.T) {
	// Not t.Parallel because we capture standard log output briefly to assert
	// single transition logging without concurrent log interference.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hubA, srvA := newTestMeshHTTPServer(t, "tok-a")
	hubB, srvB := newTestMeshHTTPServer(t, "tok-b")
	srvA.liveSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncHeartbeatOverride = 100 * time.Millisecond

	mnA := hubA.MeshNode()
	mnB := hubB.MeshNode()
	peerBURL := "pebble://mesh/" + mnB.PeerID().String() + "?addr=" + mnB.LocalAddr().String()

	// Trust peers on both sides and add node-b as a static Mesh peer on A,
	// WITHOUT establishing a mesh connection yet (node-b starts offline).
	hubA.RegisterDeviceMeshPeer("node-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("node-a", mnA.PeerID(), mnA.LocalAddr().String())
	if err := hubA.UpsertClusterPeer(config.SyncPeerConfig{
		ID:       "node-b",
		Label:    "Node B",
		URL:      peerBURL,
		Token:    "tok-b",
		Priority: 20,
	}); err != nil {
		t.Fatalf("UpsertClusterPeer: %v", err)
	}

	// Capture log output while firing a burst of live events & reconcile batches
	// against the disconnected Mesh peer.
	var logMu sync.Mutex
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		logMu.Lock()
		defer logMu.Unlock()
		return logBuf.Write(p)
	}))
	defer log.SetOutput(origOut)

	// Fire 40 concurrent live events and 10 explicit Reconcile=true batches while offline.
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			srvA.enqueueLiveSyncEvent(hub.Event{
				Type:    "turn_chunk",
				BotID:   "alpha",
				Payload: map[string]any{"delta": "chunk"},
			})
			if n < 10 {
				srvA.pushLiveSyncBatch(ctx, liveSyncBatch{
					OriginHost: srvA.selfHostID(),
					SentAt:     time.Now().UnixMilli(),
					Reconcile:  true,
				})
			}
		}(i)
	}
	wg.Wait()

	srvA.liveSyncMu.Lock()
	offlineFlag := srvA.liveSyncOfflinePeers["node-b"]
	needsRecFlag := srvA.liveSyncNeedsReconcile["node-b"]
	dispCreated := srvA.liveSyncDispatcher != nil
	hbTimer := srvA.liveSyncHeartbeatTimer
	srvA.liveSyncMu.Unlock()

	if !offlineFlag || !needsRecFlag {
		t.Fatalf("expected offlineFlag=true and needsRecFlag=true for disconnected peer, got offline=%v reconcile=%v", offlineFlag, needsRecFlag)
	}
	if dispCreated {
		t.Fatalf("expected zero dispatcher instantiations/dispatches while all peers are offline")
	}
	if hbTimer != nil {
		t.Fatalf("expected no heartbeat timer armed while all peers are offline")
	}

	logMu.Lock()
	offlineLogs := logBuf.String()
	logMu.Unlock()
	if got := strings.Count(offlineLogs, "mesh disconnected; suppressing batches"); got != 1 {
		t.Fatalf("expected exactly 1 offline transition log line, got %d in:\n%s", got, offlineLogs)
	}
	if strings.Contains(offlineLogs, "dropping batch") {
		t.Fatalf("expected zero legacy 'dropping batch' spam logs, got:\n%s", offlineLogs)
	}

	// Count actual /api/sync/live POSTs arriving at srvB upon reconnect.
	var livePosts atomic.Int32
	reconcileCh := make(chan struct{}, 8)
	srvB.meshHTTP.mu.Lock()
	origHandler := srvB.meshHTTP.srv.Handler
	srvB.meshHTTP.srv.Handler = httpHandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sync/live" {
			livePosts.Add(1)
			select {
			case reconcileCh <- struct{}{}:
			default:
			}
		}
		origHandler.ServeHTTP(w, r)
	})
	srvB.meshHTTP.mu.Unlock()

	// Bring the Mesh link online; PeerEventConnected must trigger a single reconcile.
	if _, err := mnA.Ping(ctx, mnB.PeerID()); err != nil {
		t.Fatalf("mnA.Ping(mnB): %v", err)
	}

	select {
	case <-reconcileCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for single reconnect reconcile POST to node-b")
	}

	// Wait until srvA clears liveSyncNeedsReconcile["node-b"] after 200 OK.
	pollTicker := time.NewTicker(15 * time.Millisecond)
	defer pollTicker.Stop()
	pollTimer := time.NewTimer(3 * time.Second)
	defer pollTimer.Stop()
waitCleared:
	for {
		srvA.liveSyncMu.Lock()
		stillOffline := srvA.liveSyncOfflinePeers["node-b"]
		stillNeedsRec := srvA.liveSyncNeedsReconcile["node-b"]
		srvA.liveSyncMu.Unlock()
		if !stillOffline && !stillNeedsRec {
			break waitCleared
		}
		select {
		case <-pollTicker.C:
		case <-pollTimer.C:
			break waitCleared
		}
	}

	srvA.liveSyncMu.Lock()
	stillOffline := srvA.liveSyncOfflinePeers["node-b"]
	stillNeedsRec := srvA.liveSyncNeedsReconcile["node-b"]
	srvA.liveSyncMu.Unlock()
	if stillOffline || stillNeedsRec {
		t.Fatalf("expected offline=%v and needsReconcile=%v to clear after reconnect reconcile", stillOffline, stillNeedsRec)
	}

	postsAfterReconnect := livePosts.Load()
	if postsAfterReconnect != 1 {
		t.Fatalf("expected exactly 1 reconcile POST on reconnect, got %d", postsAfterReconnect)
	}

	// Calling onMeshPeerConnected again while already healthy (e.g. path change)
	// must NOT trigger another reconcile.
	srvA.onMeshPeerConnected(mnB.PeerID(), mnB.LocalAddr())
	if got := livePosts.Load(); got != postsAfterReconnect {
		t.Fatalf("expected no duplicate reconcile on healthy path-change event, got %d -> %d", postsAfterReconnect, got)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type httpHandlerFunc func(http.ResponseWriter, *http.Request)

func (f httpHandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) { f(w, r) }
