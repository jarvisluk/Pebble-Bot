package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestClusterStatusAdvertisesAndProbesNodeCapabilities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	srvB, _ := newTestServer(t, `{"bots":[{"id":"ops","name":"Ops"}],"node":{"id":"mac-mini-peer","name":"Mac Mini"}}`)
	tsB := httptest.NewServer(http.HandlerFunc(srvB.handleClusterStatus))
	defer tsB.Close()

	rawCfgA := fmt.Sprintf(`{"bots":[{"id":"ops","name":"Ops"}],"node":{"id":"predator-local","name":"Predator"},"sync":{"peers":[{"id":"mac-mini-peer","label":"Mac Mini","url":%q,"priority":20}]}}`, tsB.URL)
	srvA, hubA := newTestServer(t, rawCfgA)

	pr := srvA.probePeerClusterStatus(ctx, config.SyncPeerConfig{ID: "mac-mini-peer", Label: "Mac Mini", URL: tsB.URL})
	if !pr.online {
		t.Fatalf("expected peer probe online")
	}
	for _, want := range []string{
		protocol.CapNodeWorktrees,
		protocol.CapNodeMeshTurnReattach,
		protocol.CapNodeRemoteEnv,
		protocol.CapNodeRemoteSetup,
	} {
		if !slices.Contains(pr.capabilities, want) {
			t.Fatalf("expected probed peer capabilities to include %q, got %v", want, pr.capabilities)
		}
	}

	srvA.evaluateFleetOwnership(ctx)
	srvA.fleetObsMu.Lock()
	obs := srvA.fleetPeerObs["mac-mini-peer"]
	srvA.fleetObsMu.Unlock()
	if !slices.Contains(obs.Capabilities, protocol.CapNodeWorktrees) || !slices.Contains(obs.Capabilities, protocol.CapNodeMeshTurnReattach) {
		t.Fatalf("expected fleetPeerObs capabilities to include worktrees & reattach, got %v", obs.Capabilities)
	}
	// Also verify hubA's local capabilities match.
	if !slices.Contains(hubA.LocalNodeCapabilities(), protocol.CapNodeWorktrees) {
		t.Fatalf("expected hubA.LocalNodeCapabilities() to include %s", protocol.CapNodeWorktrees)
	}
}
