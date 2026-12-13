package execplane

import (
	"bot-hub/internal/mesh"
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestSelectEmbeddingPeersPriorityAndTieBreakers(t *testing.T) {
	r := NewRouter()
	r.BatteryPenalty = 250
	peers := []PeerCapability{
		{
			PeerID:          "offline",
			Online:          false,
			PriorityTier:    PriorityPrimary,
			PriorityWeight:  900,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
		},
		{
			PeerID:          "client-only",
			Online:          true,
			PriorityTier:    PriorityClientOnly,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
		},
		{
			PeerID:          "wrong-model",
			Online:          true,
			PriorityTier:    PriorityPrimary,
			PriorityWeight:  950,
			HasEmbedding:    true,
			EmbeddingModels: []string{"bge-m3"},
		},
		{
			PeerID:          "ondemand-warm",
			Online:          true,
			PriorityTier:    PriorityOnDemand,
			PriorityWeight:  100,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
			EmbeddingWarm:   true,
		},
		{
			PeerID:          "std-cold",
			Online:          true,
			PriorityTier:    PriorityStandard,
			PriorityWeight:  500,
			RTTMs:           5,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
			EmbeddingWarm:   false,
		},
		{
			PeerID:          "std-warm-remote",
			Online:          true,
			PriorityTier:    PriorityStandard,
			PriorityWeight:  500,
			RTTMs:           20,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
			EmbeddingWarm:   true,
		},
		{
			PeerID:          "local",
			IsLocal:         true,
			Online:          true,
			PriorityTier:    PriorityStandard,
			PriorityWeight:  500,
			RTTMs:           0,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
			EmbeddingWarm:   true,
		},
		{
			PeerID:          "primary-battery",
			Online:          true,
			PriorityTier:    PriorityPrimary,
			PriorityWeight:  700,
			OnBattery:       true,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
		},
		{
			PeerID:          "primary-ac",
			Online:          true,
			PriorityTier:    PriorityPrimary,
			PriorityWeight:  800,
			OnBattery:       false,
			HasEmbedding:    true,
			EmbeddingModels: []string{"embeddinggemma-300m"},
		},
	}

	got := r.SelectEmbeddingPeers(peers, "embeddinggemma-300m")
	wantIDs := []string{
		"primary-ac",
		"local",
		"std-warm-remote",
		"std-cold",
		"primary-battery",
		"ondemand-warm",
	}
	var gotIDs []string
	for _, p := range got {
		gotIDs = append(gotIDs, p.PeerID)
	}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("SelectEmbeddingPeers order = %v, want %v", gotIDs, wantIDs)
	}
}

func TestMeshEmbedStreamRoundTripAndAuth(t *testing.T) {
	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode A: %v", err)
	}
	defer nodeA.Close()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode B: %v", err)
	}
	defer nodeB.Close()

	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	nodeB.AddPeer(idA.PeerID, nodeA.LocalAddr().String())

	var reject bool
	srv := NewMeshEmbedServer(
		func(_ context.Context, model string, inputs []string) ([][]float32, error) {
			out := make([][]float32, len(inputs))
			for i, in := range inputs {
				out[i] = []float32{float32(len(in)), float32(i + 1), float32(len(model))}
			}
			return out, nil
		},
		func(_ mesh.PeerID, _ MeshEmbedRequest) error {
			if reject {
				return errors.New("denied")
			}
			return nil
		},
	)
	srv.AttachToNode(nodeB)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	vecs, err := CallMeshEmbed(ctx, nodeA, idB.PeerID, "embeddinggemma-300m", []string{"hello", "mesh world"})
	if err != nil {
		t.Fatalf("CallMeshEmbed: %v", err)
	}
	if len(vecs) != 2 || len(vecs[0]) != 3 || vecs[0][0] != 5 || vecs[1][0] != 10 {
		t.Fatalf("unexpected vectors: %#v", vecs)
	}

	reject = true
	if _, err := CallMeshEmbed(ctx, nodeA, idB.PeerID, "embeddinggemma-300m", []string{"blocked"}); err == nil {
		t.Fatalf("expected authorization error when rejected")
	}
}
