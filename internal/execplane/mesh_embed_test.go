package execplane

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestSelectEmbeddingPeersPriorityAndTieBreakers(t *testing.T) {
	r := NewRouter()
	r.BatteryPenalty = 250
	peers := []PeerCapability{{PeerID: "offline", Online: false, PriorityTier: PriorityPrimary, PriorityWeight: 900, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}}, {PeerID: "client-only", Online: true, PriorityTier: PriorityClientOnly, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}}, {PeerID: "wrong-model", Online: true, PriorityTier: PriorityPrimary, PriorityWeight: 950, HasEmbedding: true, EmbeddingModels: []string{"bge-m3"}}, {PeerID: "ondemand-warm", Online: true, PriorityTier: PriorityOnDemand, PriorityWeight: 100, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}, EmbeddingWarm: true}, {PeerID: "std-cold", Online: true, PriorityTier: PriorityStandard, PriorityWeight: 500, RTTMs: 5, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}, EmbeddingWarm: false}, {PeerID: "std-warm-remote", Online: true, PriorityTier: PriorityStandard, PriorityWeight: 500, RTTMs: 20, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}, EmbeddingWarm: true}, {PeerID: "local", IsLocal: true, Online: true, PriorityTier: PriorityStandard, PriorityWeight: 500, RTTMs: 0, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}, EmbeddingWarm: true}, {PeerID: "primary-battery", Online: true, PriorityTier: PriorityPrimary, PriorityWeight: 700, OnBattery: true, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}}, {PeerID: "primary-ac", Online: true, PriorityTier: PriorityPrimary, PriorityWeight: 800, OnBattery: false, HasEmbedding: true, EmbeddingModels: []string{"embeddinggemma-300m"}}}
	got, wantIDs := r.SelectEmbeddingPeers(peers, "embeddinggemma-300m"), []string{"primary-ac", "local", "std-warm-remote", "std-cold", "primary-battery", "ondemand-warm"}
	var gotIDs []string
	for _, p := range got {
		gotIDs = append(gotIDs, p.PeerID)
	}
	tbFailIf(t, !reflect.DeepEqual(gotIDs, wantIDs), "SelectEmbeddingPeers order = %v, want %v", gotIDs, wantIDs)
}
func TestMeshEmbedStreamRoundTripAndAuth(t *testing.T) {
	idA := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity A: %v")
	idB, nodeA := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity B: %v"), tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"}))(t, "NewNode A: %v")
	defer nodeA.Close()
	nodeB := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"}))(t, "NewNode B: %v")
	defer nodeB.Close()
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	nodeB.AddPeer(idA.PeerID, nodeA.LocalAddr().String())
	var reject atomic.Bool
	srv := NewMeshEmbedServer(func(_ context.Context, model string, inputs []string) ([][]float32, error) {
		out := make([][]float32, len(inputs))
		for i, in := range inputs {
			out[i] = []float32{float32(len(in)), float32(i + 1), float32(len(model))}
		}
		return out, nil
	},
		func(_ mesh.PeerID, _ MeshEmbedRequest) error {
			if reject.Load() {
				return errors.New("denied")
			}
			return nil
		},
	)
	srv.AttachToNode(nodeB)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	vecs := tbVal(CallMeshEmbed(ctx, nodeA, idB.PeerID, "embeddinggemma-300m", []string{"hello", "mesh world"}))(t, "CallMeshEmbed: %v")
	tbFailIf(t, len(vecs) != 2 || len(vecs[0]) != 3 || vecs[0][0] != 5 || vecs[1][0] != 10, "unexpected vectors: %#v", vecs)
	reject.Store(true)
	tbFailIf(t, tbDrop1(CallMeshEmbed(ctx, nodeA, idB.PeerID, "embeddinggemma-300m", []string{"blocked"})) == nil, "expected authorization error when rejected")
}
