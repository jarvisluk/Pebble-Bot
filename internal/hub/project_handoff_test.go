package hub

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestProjectHandoffOfflineMeshPeerShortCircuit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	enabled := true
	dummy := &taskTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
		cfg.Node = &config.NodeConfig{
			ID:          "local-hub",
			Name:        "Local Hub",
			Permissions: []string{node.PermFiles, node.PermExec},
		}
		cfg.Projects = []project.ProjectConfig{{ID: "handoff-proj", Name: "Handoff Proj"}}
	})
	tbFailNowIf(t, h.MeshNode() == nil, "expected MeshNode to be running")

	// Register an offline Mesh peer that still has a stale static address
	// (so PeerAddrs is non-empty, making m.Online=true, while PeerRemoteAddr is nil).
	offlineID, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity: %v", err)
	h.RegisterDeviceMeshPeer("offline-laptop", offlineID.PeerID, "127.0.0.1:1")
	syncOn := true
	h.SetPeerProjectWorkspaces("offline-laptop", "Offline Laptop", true, []cluster.PeerWorkspace{{
		ID:          "ws-remote",
		Name:        "Remote Repo",
		Path:        "/tmp/remote-repo",
		IsGit:       true,
		ProjectID:   "handoff-proj",
		SyncEnabled: &syncOn,
	}})

	proj := project.ProjectConfig{ID: "handoff-proj", Name: "Handoff Proj"}

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			flushed := h.handoffFlushOtherPeersForProject(ctx, proj, "local", "", false)
			if len(flushed) != 0 {
				t.Errorf("expected 0 flushed peers for disconnected mesh peer, got %v", flushed)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("expected offline mesh peer handoff flush to short-circuit immediately, took %v", elapsed)
	}

	h.projectsMu.Lock()
	st := h.handoffPeerBreakers["offline-laptop"]
	offlineLogged := st != nil && st.offlineLogged
	h.projectsMu.Unlock()
	if !offlineLogged {
		t.Fatalf("expected offline-laptop to be marked offlineLogged in handoffPeerBreakers")
	}
}

func TestProjectHandoffCircuitBreakerBackoffAndReset(t *testing.T) {
	// Modifies package-level handoffPeerNowFunc / cooldown vars; not t.Parallel.
	origBase := handoffPeerBaseCooldown
	origMax := handoffPeerMaxCooldown
	origNow := handoffPeerNowFunc
	t.Cleanup(func() {
		handoffPeerBaseCooldown = origBase
		handoffPeerMaxCooldown = origMax
		handoffPeerNowFunc = origNow
	})

	var clkMu sync.Mutex
	curNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	handoffPeerNowFunc = func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		clkMu.Lock()
		curNow = curNow.Add(d)
		clkMu.Unlock()
	}
	handoffPeerBaseCooldown = 200 * time.Millisecond
	handoffPeerMaxCooldown = 800 * time.Millisecond

	dummy := &taskTestHarness{kind: "codex"}
	h, _ := newTaskTestHub(t, dummy, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "local-hub", Name: "Local Hub"}
	})

	const peerID = "degraded-node"

	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); skip {
		t.Fatalf("expected clean peer not to be short-circuited")
	}

	// 1st failure -> open for 200ms.
	h.recordHandoffPeerFailure(peerID, context.DeadlineExceeded)
	if skip, reason := h.shouldShortCircuitHandoffPeer(peerID); !skip || reason != "circuit_open" {
		t.Fatalf("expected circuit_open after 1st failure, got skip=%v reason=%q", skip, reason)
	}
	advance(150 * time.Millisecond)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); !skip {
		t.Fatalf("expected circuit still open at +150ms")
	}
	advance(60 * time.Millisecond)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); skip {
		t.Fatalf("expected half-open probe allowed after 200ms cooldown")
	}

	// 2nd failure -> exponential backoff doubles to 400ms.
	h.recordHandoffPeerFailure(peerID, context.DeadlineExceeded)
	advance(250 * time.Millisecond)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); !skip {
		t.Fatalf("expected circuit still open at +250ms during 400ms cooldown")
	}
	advance(160 * time.Millisecond)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); skip {
		t.Fatalf("expected probe allowed after 400ms cooldown")
	}

	// 3rd & 4th failures -> capped at 800ms.
	h.recordHandoffPeerFailure(peerID, context.DeadlineExceeded)
	h.recordHandoffPeerFailure(peerID, context.DeadlineExceeded)
	advance(700 * time.Millisecond)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); !skip {
		t.Fatalf("expected circuit still open at +700ms during 800ms max cooldown")
	}

	// Reconnect / explicit reset clears breaker immediately.
	h.ResetProjectHandoffPeer(peerID)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); skip {
		t.Fatalf("expected breaker cleared immediately after ResetProjectHandoffPeer")
	}

	// context.Canceled from caller must NOT trip breaker.
	h.recordHandoffPeerFailure(peerID, context.Canceled)
	if skip, _ := h.shouldShortCircuitHandoffPeer(peerID); skip {
		t.Fatalf("expected context.Canceled not to trip circuit breaker")
	}

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				h.shouldShortCircuitHandoffPeer(peerID)
				if (id+j)%3 == 0 {
					h.recordHandoffPeerFailure(peerID, context.DeadlineExceeded)
				} else if (id+j)%3 == 1 {
					h.recordHandoffPeerSuccess(peerID)
				} else {
					h.ResetProjectHandoffPeer(peerID)
				}
			}
		}(i)
	}
	wg.Wait()
}
