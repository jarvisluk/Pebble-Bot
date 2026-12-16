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
		cfg.Memory = &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{Enabled: true, Provider: memory.EmbedProviderLocal, LocalModel: "embeddinggemma-300m"}}
	})
	h.SetLocalBatteryHook(func() bool { return false })
	wsSrv, provPrimary, provSecondary := startTestNodeWSServer(t, h, nil), &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 10}, &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: false, tag: 20}
	agentPrimary := node.NewAgent(node.AgentOptions{NodeID: "predator", Name: "Predator", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 800, Permissions: []string{node.PermFiles}, Enabled: true, EmbedProvider: provPrimary})
	defer agentPrimary.Close()
	agentSecondary := node.NewAgent(node.AgentOptions{NodeID: "mac-mini", Name: "Mac mini", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityStandard, PriorityWeight: 500, Permissions: []string{node.PermFiles}, Enabled: true, EmbedProvider: provSecondary})
	defer agentSecondary.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cands := h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m"); len(cands) == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	cands := h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")
	tbFailIf(t, len(cands) != 2 || cands[0].PeerID != "predator" || cands[1].PeerID != "mac-mini", "unexpected initial candidate order: %+v", cands)
	router := newHubMeshEmbedRouter(h)
	tbFailIf(t, !router.Ready("embeddinggemma-300m"), "expected router.Ready to be true via remote peers")
	vecs, err := router.Embed(context.Background(), "embeddinggemma-300m", []string{"alpha"})
	tbFailIf(t, err != nil, "Embed via primary: %v", err)
	tbFailIf(t, len(vecs) != 1 || vecs[0][0] != 10, "expected vector from predator (tag=10), got %+v", vecs)
	provPrimary.fail.Store(true)
	vecs, err = router.Embed(context.Background(), "embeddinggemma-300m", []string{"beta"})
	tbFailIf(t, err != nil, "Embed failover to mac-mini: %v", err)
	tbFailIf(t, len(vecs) != 1 || vecs[0][0] != 20, "expected failover vector from mac-mini (tag=20), got %+v", vecs)
	provPrimary.fail.Store(false)
	tbMustf(t, tbDrop1(h.SetMeshDeviceSchedule([]string{"mac-mini", "predator"}, nil)), "SetMeshDeviceSchedule: %v")
	vecs, err = router.Embed(context.Background(), "embeddinggemma-300m", []string{"gamma"})
	tbFailIf(t, err != nil, "Embed after DeviceOrder override: %v", err)
	tbFailIf(t, len(vecs) != 1 || vecs[0][0] != 20, "expected DeviceOrder to route to mac-mini first (tag=20), got %+v", vecs)
}
func TestHubDirectQUICMeshEmbedding(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}
	})
	mnA, mnB := hubA.MeshNode(), hubB.MeshNode()
	tbFailIf(t, mnA == nil || mnB == nil, "expected both hubs to start mesh nodes")
	embedSrv := execplane.NewMeshEmbedServer(func(_ context.Context, _ string, inputs []string) ([][]float32, error) {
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
	hubB.RegisterDeviceMeshPeer("peer-a", mnA.PeerID(), mnA.LocalAddr().String())
	hubA.SetDeviceMeshCapability("peer-b", execplane.PeerCapability{PeerID: "peer-b", Name: "Peer B", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 800, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}, EmbeddingWarm: true})
	routerA := newHubMeshEmbedRouter(hubA)
	vecs := tbVal(routerA.Embed(context.Background(), "embeddinggemma-300m", []string{"direct quic"}))(t, "direct QUIC mesh embed failed: %v")
	tbFailIf(t, len(vecs) != 1 || vecs[0][0] != 42, "unexpected direct QUIC vectors: %+v", vecs)
}
func TestHubMemoryStatusEnrichesMeshEmbedPeersAndRoute(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{Enabled: true, Provider: memory.EmbedProviderLocal, LocalModel: "embeddinggemma-300m"}}
	})
	h.SetLocalBatteryHook(func() bool { return false })
	wsSrv := startTestNodeWSServer(t, h, nil)
	agentPrimary := node.NewAgent(node.AgentOptions{NodeID: "predator", Name: "Predator", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 900, Permissions: []string{node.PermFiles}, Enabled: true, EmbedProvider: &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 1}})
	defer agentPrimary.Close()
	agentSecondary := node.NewAgent(node.AgentOptions{NodeID: "mac-mini", Name: "Mac mini", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityOnDemand, PriorityWeight: 600, Permissions: []string{node.PermFiles}, Enabled: true, EmbedProvider: &stubEmbedProvider{models: []string{"embeddinggemma-300m", "qwen3-embedding-0.6b"}, warm: false, tag: 2}})
	defer agentSecondary.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	st := tbVal(h.MemoryStatus(context.Background(), "", ""))(t, "MemoryStatus: %v")
	tbFailIf(t, st.Semantic == nil, "expected non-nil SemanticStatus")
	tbLazyF(t, len(st.Semantic.MeshPeers) != 2, "expected 2 mesh embed peers, got %+v", func() []any { return []any{st.Semantic.MeshPeers} })
	tbFailIf(t, st.Semantic.MeshPeers[0].PeerID != "predator" || !st.Semantic.MeshPeers[0].Warm, "expected predator first and warm, got %+v", st.Semantic.MeshPeers[0])
	tbFailIf(t, st.Semantic.RoutePeerID != "predator" || st.Semantic.RoutePeerName != "Predator" || st.Semantic.RouteIsLocal, "unexpected route peer: id=%q name=%q local=%v", st.Semantic.RoutePeerID, st.Semantic.RoutePeerName, st.Semantic.RouteIsLocal)
	sem2 := &memory.SemanticStatus{Enabled: true, Provider: memory.EmbedProviderLocal, Model: "qwen3-embedding-0.6b"}
	h.enrichSemanticMeshStatus(context.Background(), sem2)
	tbFailIf(t, sem2.RoutePeerID != "mac-mini" || sem2.RoutePeerName != "Mac mini", "expected qwen3 routed to mac-mini, got id=%q name=%q", sem2.RoutePeerID, sem2.RoutePeerName)
}
func TestMeshEmbeddingPolicySyncsAcrossQUICPreservingLocalFields(t *testing.T) {
	meshEnabled := true
	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Memory = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}, &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{Enabled: false, Provider: memory.EmbedProviderLocal, IdleTimeoutSec: 900, MirrorURL: "https://mirror-a.example"}}
	})
	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Mesh, cfg.Memory = &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}, &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{Enabled: false, Provider: memory.EmbedProviderLocal, IdleTimeoutSec: 60, MirrorURL: "https://mirror-b.example"}}
	})
	mnA, mnB, msA := hubA.MeshNode(), hubB.MeshNode(), hubA.MeshSync()
	tbFailIf(t, mnA == nil || mnB == nil || msA == nil, "expected both hubs to have mesh node and mesh sync")
	hubA.RegisterDeviceMeshPeer("hub-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", mnA.PeerID(), mnA.LocalAddr().String())
	enabled, provider, model := true, config.MemoryEmbedProviderLocal, "embeddinggemma-300m"
	tbMustf(t, hubA.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{Enabled: &enabled, Provider: &provider, LocalModel: &model}}), "hubA SetMemoryConfig: %v")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tbMustf(t, tbDrop1(msA.SyncEventLog(ctx, mnB.PeerID())), "SyncEventLog A -> B: %v")
	gotB := hubB.MemoryConfig()
	tbFailIf(t, !gotB.Embedding.Enabled || gotB.Embedding.Provider != config.MemoryEmbedProviderLocal || gotB.Embedding.LocalModel != "embeddinggemma-300m", "expected hubB to adopt cluster embedding policy automatically, got %+v", gotB.Embedding)
	tbFailIf(t, gotB.Embedding.IdleTimeoutSec != 60 || gotB.Embedding.MirrorURL != "https://mirror-b.example", "expected hubB device-local fields preserved, got idle=%d mirror=%q", gotB.Embedding.IdleTimeoutSec, gotB.Embedding.MirrorURL)
}
func TestUninstallLocalEmbedKeepsGlobalEnabledWhenMeshPeerAvailable(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "claude"}, func(cfg *config.HubConfig) {
		cfg.Memory = &config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{Enabled: true, Provider: memory.EmbedProviderLocal, LocalModel: "embeddinggemma-300m"}}
	})
	h.SetLocalBatteryHook(func() bool { return false })
	wsSrv := startTestNodeWSServer(t, h, nil)
	agent := node.NewAgent(node.AgentOptions{NodeID: "predator", Name: "Predator", BaseURL: wsSrv.URL, PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 900, Permissions: []string{node.PermFiles}, Enabled: true, EmbedProvider: &stubEmbedProvider{models: []string{"embeddinggemma-300m"}, warm: true, tag: 1}})
	defer agent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	tbMustf(t, tbDrop1(h.UninstallLocalEmbed("embeddinggemma-300m", false)), "UninstallLocalEmbed with mesh peer: %v")
	tbFailIf(t, !h.MemoryConfig().Embedding.Enabled, "expected global semantic search to stay enabled when Predator still provides the model")
	agent.Close()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.MeshEmbedCandidates(context.Background(), "embeddinggemma-300m")) == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	tbMustf(t, tbDrop1(h.UninstallLocalEmbed("embeddinggemma-300m", false)), "UninstallLocalEmbed without mesh peer: %v")
	tbFailIf(t, h.MemoryConfig().Embedding.Enabled, "expected global semantic search to disable when no device in the mesh has the model")
}
