package execplane

import "testing"

func TestHighComputePriorityModelHostScheduling(t *testing.T) {
	t.Parallel()
	r := NewRouter()

	laptopBattery := PeerCapability{
		PeerID:          "macbook",
		Name:            "MacBook Pro",
		Online:          true,
		PriorityTier:    PriorityStandard,
		PriorityWeight:  100,
		OnBattery:       true,
		CPUCores:        12,
		MemoryGB:        32,
		ComputeScore:    450,
		HasEmbedding:    true,
		EmbeddingModels: []string{"embeddinggemma-300m"},
		HasASR:          true,
		ASRModels:       []string{"whisper-large-v3-turbo-q5"},
	}
	miniAC := PeerCapability{
		PeerID:          "mac-mini",
		Name:            "Mac mini",
		Online:          true,
		PriorityTier:    PriorityStandard,
		PriorityWeight:  100,
		OnBattery:       false,
		CPUCores:        10,
		MemoryGB:        24,
		ComputeScore:    796,
		HasEmbedding:    true,
		EmbeddingModels: []string{"embeddinggemma-300m"},
		HasASR:          true,
		ASRModels:       []string{"whisper-large-v3-turbo-q5"},
	}
	gpuWorkstation := PeerCapability{
		PeerID:          "predator",
		Name:            "Predator GPU",
		Online:          true,
		PriorityTier:    PriorityStandard,
		PriorityWeight:  100,
		OnBattery:       false,
		CPUCores:        24,
		MemoryGB:        64,
		HasDiscreteGPU:  true,
		GPUName:         "RTX 4090",
		GPUMemoryGB:     24,
		ComputeScore:    1636,
		HasEmbedding:    true,
		EmbeddingModels: []string{"embeddinggemma-300m"},
		HasASR:          true,
		ASRModels:       []string{"whisper-large-v3-turbo-q5"},
	}
	peers := []PeerCapability{laptopBattery, miniAC, gpuWorkstation}

	// 1. RecommendPrimaryModelHost picks plugged-in discrete GPU workstation first.
	rec, ok := r.RecommendPrimaryModelHost(peers)
	if !ok || rec.PeerID != "predator" {
		t.Fatalf("expected recommended host=predator, got %q (ok=%v)", rec.PeerID, ok)
	}

	// 2. SelectEmbeddingPeers orders: GPU AC > Mini AC > Battery Laptop.
	embOrder := r.SelectEmbeddingPeers(peers, "embeddinggemma-300m")
	if len(embOrder) != 3 || embOrder[0].PeerID != "predator" || embOrder[1].PeerID != "mac-mini" || embOrder[2].PeerID != "macbook" {
		t.Fatalf("unexpected embedding order: %+v", embOrder)
	}

	// 3. Explicit preferredHost overrides auto order while preserving fallback chain.
	embPref := r.SelectEmbeddingPeersWithPref(peers, "embeddinggemma-300m", "mac-mini", "")
	if len(embPref) != 3 || embPref[0].PeerID != "mac-mini" || embPref[1].PeerID != "predator" {
		t.Fatalf("unexpected preferred embedding order: %+v", embPref)
	}

	// 4. Loopback ownerHostID strictly pins to owner host (never leaks to other peers).
	ownerOnly := r.SelectEmbeddingPeersWithPref(peers, "custom-ollama-embed", "", "mac-mini")
	if len(ownerOnly) != 1 || ownerOnly[0].PeerID != "mac-mini" {
		t.Fatalf("expected owner-only [mac-mini], got %+v", ownerOnly)
	}

	// 5. SelectASRPeers mirrors high-compute priority and preferred/owner pinning.
	asrOrder := r.SelectASRPeers(peers, "whisper-large-v3-turbo-q5", "", "")
	if len(asrOrder) != 3 || asrOrder[0].PeerID != "predator" || asrOrder[1].PeerID != "mac-mini" {
		t.Fatalf("unexpected ASR order: %+v", asrOrder)
	}
	asrOwner := r.SelectASRPeers(peers, "custom-whisper", "", "predator")
	if len(asrOwner) != 1 || asrOwner[0].PeerID != "predator" {
		t.Fatalf("expected ASR owner-only [predator], got %+v", asrOwner)
	}
}
