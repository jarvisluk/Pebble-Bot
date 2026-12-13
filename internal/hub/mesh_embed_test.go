package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/memory"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type stubEmbedProvider struct {
	models []string
	warm   bool
	fail   atomic.Bool
	calls  atomic.Int32
	tag    float32
}

func (s *stubEmbedProvider) InstalledModelIDs() []string { return append([]string(nil), s.models...) }
func (s *stubEmbedProvider) IsWarm(string) bool          { return s.warm }
func (s *stubEmbedProvider) Embed(_ context.Context, _ string, inputs []string) ([][]float32, error) {
	s.calls.Add(1)
	if s.fail.Load() {
		return nil, errors.New("provider unavailable")
	}
	out := make([][]float32, len(inputs))
	for i := range inputs {
		out[i] = []float32{s.tag, float32(i + 1), 1.0}
	}
	return out, nil
}

func TestHubMeshEmbeddingPriorityOrderAndFailover(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{
			Embedding: &config.MemoryEmbedConfig{
				Enabled:    true,
				Provider:   memory.EmbedProviderLocal,
				LocalModel: "embeddinggemma-300m",
			},
		}
	})
	h.SetLocalBatteryHook(func() bool { return false })

	wsSrv := startTestNodeWSServer(t, h, nil)

	provPrimary := &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 10}
	provSecondary := &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: false, tag: 20}

	agentPrimary := node.NewAgent(node.AgentOptions{
		NodeID:         "predator",
		Name:           "Predator",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityPrimary,
		PriorityWeight: 800,
		Permissions:    []string{node.PermFiles},
		Enabled:        true,
		EmbedProvider:  provPrimary,
	})
	defer agentPrimary.Close()

	agentSecondary := node.NewAgent(node.AgentOptions{
		NodeID:         "mac-mini",
		Name:           "Mac mini",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityStandard,
		PriorityWeight: 500,
		Permissions:    []string{node.PermFiles},
		Enabled:        true,
		EmbedProvider:  provSecondary,
	})
	defer agentSecondary.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cands := h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")
		if len(cands) == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	cands := h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")
	if len(cands) != 2 || cands[0].PeerID != "predator" || cands[1].PeerID != "mac-mini" {
		t.Fatalf("unexpected initial candidate order: %+v", cands)
	}

	router := newHubMeshEmbedRouter(h)
	if !router.Ready("embeddinggemma-300m") {
		t.Fatalf("expected router.Ready to be true via remote peers")
	}

	vecs, err := router.Embed(context.Background(), "embeddinggemma-300m", []string{"alpha"})
	if err != nil {
		t.Fatalf("Embed via primary: %v", err)
	}
	if len(vecs) != 1 || vecs[0][0] != 10 {
		t.Fatalf("expected vector from predator (tag=10), got %+v", vecs)
	}

	provPrimary.fail.Store(true)
	vecs, err = router.Embed(context.Background(), "embeddinggemma-300m", []string{"beta"})
	if err != nil {
		t.Fatalf("Embed failover to mac-mini: %v", err)
	}
	if len(vecs) != 1 || vecs[0][0] != 20 {
		t.Fatalf("expected failover vector from mac-mini (tag=20), got %+v", vecs)
	}

	provPrimary.fail.Store(false)
	if _, err := h.SetMeshDeviceSchedule([]string{"mac-mini", "predator"}, nil); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}
	vecs, err = router.Embed(context.Background(), "embeddinggemma-300m", []string{"gamma"})
	if err != nil {
		t.Fatalf("Embed after DeviceOrder override: %v", err)
	}
	if len(vecs) != 1 || vecs[0][0] != 20 {
		t.Fatalf("expected DeviceOrder to route to mac-mini first (tag=20), got %+v", vecs)
	}
}

func TestHubDirectQUICMeshEmbedding(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
	})

	mnA := hubA.MeshNode()
	mnB := hubB.MeshNode()
	if mnA == nil || mnB == nil {
		t.Fatalf("expected both hubs to start mesh nodes")
	}

	embedSrv := execplane.NewMeshEmbedServer(
		func(_ context.Context, _ string, inputs []string) ([][]float32, error) {
			out := make([][]float32, len(inputs))
			for i := range inputs {
				out[i] = []float32{42, float32(i)}
			}
			return out, nil
		},
		hubB.authorizeMeshEmbedding,
	)
	embedSrv.AttachToNode(mnB)
	defer embedSrv.Close()

	hubA.RegisterDeviceMeshPeer("peer-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("peer-b", execplane.PeerCapability{
		PeerID:          "peer-b",
		Name:            "Peer B",
		Online:          true,
		PriorityTier:    execplane.PriorityPrimary,
		PriorityWeight:  800,
		HasEmbedding:    true,
		EmbeddingModels: []string{"embeddinggemma-300m"},
		EmbeddingWarm:   true,
	})

	routerA := newHubMeshEmbedRouter(hubA)
	vecs, err := routerA.Embed(context.Background(), "embeddinggemma-300m", []string{"direct quic"})
	if err != nil {
		t.Fatalf("direct QUIC mesh embed failed: %v", err)
	}
	if len(vecs) != 1 || vecs[0][0] != 42 {
		t.Fatalf("unexpected direct QUIC vectors: %+v", vecs)
	}
}

func TestHubMemoryStatusEnrichesMeshEmbedPeersAndRoute(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{
			Embedding: &config.MemoryEmbedConfig{
				Enabled:    true,
				Provider:   memory.EmbedProviderLocal,
				LocalModel: "embeddinggemma-300m",
			},
		}
	})
	h.SetLocalBatteryHook(func() bool { return false })

	wsSrv := startTestNodeWSServer(t, h, nil)
	agentPrimary := node.NewAgent(node.AgentOptions{
		NodeID:         "predator",
		Name:           "Predator",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityPrimary,
		PriorityWeight: 900,
		Permissions:    []string{node.PermFiles},
		Enabled:        true,
		EmbedProvider:  &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 1},
	})
	defer agentPrimary.Close()
	agentSecondary := node.NewAgent(node.AgentOptions{
		NodeID:         "mac-mini",
		Name:           "Mac mini",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityOnDemand,
		PriorityWeight: 600,
		Permissions:    []string{node.PermFiles},
		Enabled:        true,
		EmbedProvider:  &stubEmbedProvider{models: []string{"embeddinggemma-300m", "qwen3-embedding-0.6b"}, warm: false, tag: 2},
	})
	defer agentSecondary.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	st, err := h.MemoryStatus(context.Background(), "", "")
	if err != nil {
		t.Fatalf("MemoryStatus: %v", err)
	}
	if st.Semantic == nil {
		t.Fatalf("expected non-nil SemanticStatus")
	}
	if len(st.Semantic.MeshPeers) != 2 {
		t.Fatalf("expected 2 mesh embed peers, got %+v", st.Semantic.MeshPeers)
	}
	if st.Semantic.MeshPeers[0].PeerID != "predator" || !st.Semantic.MeshPeers[0].Warm {
		t.Fatalf("expected predator first and warm, got %+v", st.Semantic.MeshPeers[0])
	}
	if st.Semantic.RoutePeerID != "predator" || st.Semantic.RoutePeerName != "Predator" || st.Semantic.RouteIsLocal {
		t.Fatalf("unexpected route peer: id=%q name=%q local=%v", st.Semantic.RoutePeerID, st.Semantic.RoutePeerName, st.Semantic.RouteIsLocal)
	}

	sem2 := &memory.SemanticStatus{
		Enabled:  true,
		Provider: memory.EmbedProviderLocal,
		Model:    "qwen3-embedding-0.6b",
	}
	h.enrichSemanticMeshStatus(context.Background(), sem2)
	if sem2.RoutePeerID != "mac-mini" || sem2.RoutePeerName != "Mac mini" {
		t.Fatalf("expected qwen3 routed to mac-mini, got id=%q name=%q", sem2.RoutePeerID, sem2.RoutePeerName)
	}
}

func TestMeshEmbeddingPolicySyncsAcrossQUICPreservingLocalFields(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
		cfg.Memory = &config.MemoryConfig{
			Embedding: &config.MemoryEmbedConfig{
				Enabled:        false,
				Provider:       memory.EmbedProviderLocal,
				IdleTimeoutSec: 900,
				MirrorURL:      "https://mirror-a.example",
			},
		}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{
			Enabled:    &meshEnabled,
			ListenAddr: "127.0.0.1:0",
		}
		cfg.Memory = &config.MemoryConfig{
			Embedding: &config.MemoryEmbedConfig{
				Enabled:        false,
				Provider:       memory.EmbedProviderLocal,
				IdleTimeoutSec: 60,
				MirrorURL:      "https://mirror-b.example",
			},
		}
	})

	mnA := hubA.MeshNode()
	mnB := hubB.MeshNode()
	msA := hubA.MeshSync()
	if mnA == nil || mnB == nil || msA == nil {
		t.Fatalf("expected both hubs to have mesh node and mesh sync")
	}
	mnA.AddPeer(mnB.PeerID(), mnB.LocalAddr().String())
	mnB.AddPeer(mnA.PeerID(), mnA.LocalAddr().String())

	enabled := true
	provider := config.MemoryEmbedProviderLocal
	model := "embeddinggemma-300m"
	if err := hubA.SetMemoryConfig(MemoryConfigPatch{
		Embedding: &MemoryEmbedConfigPatch{
			Enabled:    &enabled,
			Provider:   &provider,
			LocalModel: &model,
		},
	}); err != nil {
		t.Fatalf("hubA SetMemoryConfig: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := msA.SyncEventLog(ctx, mnB.PeerID()); err != nil {
		t.Fatalf("SyncEventLog A -> B: %v", err)
	}

	gotB := hubB.MemoryConfig()
	if !gotB.Embedding.Enabled || gotB.Embedding.Provider != config.MemoryEmbedProviderLocal || gotB.Embedding.LocalModel != "embeddinggemma-300m" {
		t.Fatalf("expected hubB to adopt cluster embedding policy automatically, got %+v", gotB.Embedding)
	}
	if gotB.Embedding.IdleTimeoutSec != 60 || gotB.Embedding.MirrorURL != "https://mirror-b.example" {
		t.Fatalf("expected hubB device-local fields preserved, got idle=%d mirror=%q", gotB.Embedding.IdleTimeoutSec, gotB.Embedding.MirrorURL)
	}
}

func TestUninstallLocalEmbedKeepsGlobalEnabledWhenMeshPeerAvailable(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{
			Embedding: &config.MemoryEmbedConfig{
				Enabled:    true,
				Provider:   memory.EmbedProviderLocal,
				LocalModel: "embeddinggemma-300m",
			},
		}
	})
	h.SetLocalBatteryHook(func() bool { return false })

	wsSrv := startTestNodeWSServer(t, h, nil)
	agent := node.NewAgent(node.AgentOptions{
		NodeID:         "predator",
		Name:           "Predator",
		BaseURL:        wsSrv.URL,
		PriorityTier:   protocol.PeerPriorityPrimary,
		PriorityWeight: 900,
		Permissions:    []string{node.PermFiles},
		Enabled:        true,
		EmbedProvider:  &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 1},
	})
	defer agent.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if _, err := h.UninstallLocalEmbed("embeddinggemma-300m", false); err != nil {
		t.Fatalf("UninstallLocalEmbed with mesh peer: %v", err)
	}
	if !h.MemoryConfig().Embedding.Enabled {
		t.Fatalf("expected global semantic search to stay enabled when Predator still provides the model")
	}

	agent.Close()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if _, err := h.UninstallLocalEmbed("embeddinggemma-300m", false); err != nil {
		t.Fatalf("UninstallLocalEmbed without mesh peer: %v", err)
	}
	if h.MemoryConfig().Embedding.Enabled {
		t.Fatalf("expected global semantic search to disable when no device in the mesh has the model")
	}
}
