package memory

import (
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type stubMeshVectorCache struct {
	source        *Store
	memLookups    atomic.Int32
	sessLookups   atomic.Int32
}

func (c *stubMeshVectorCache) LookupMemoryVectors(ctx context.Context, model string, chunkHashes []string) (map[string][]float32, error) {
	c.memLookups.Add(1)
	recs, err := c.source.LookupLocalMemoryVectorsByHash(ctx, model, chunkHashes)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]float32, len(recs))
	for _, r := range recs {
		if vec := DecodeVectorBase64(r.VecB64); len(vec) > 0 {
			out[r.SHA256] = vec
		}
	}
	return out, nil
}

func (c *stubMeshVectorCache) LookupSessionVectors(ctx context.Context, model string, keys []SessionVectorLookupKey) (map[string][]float32, error) {
	c.sessLookups.Add(1)
	recs, err := c.source.LookupLocalSessionVectors(ctx, model, keys)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]float32, len(recs))
	for _, r := range recs {
		if vec := DecodeVectorBase64(r.VecB64); len(vec) > 0 {
			out[r.MsgUID] = vec
		}
	}
	return out, nil
}

type countingEmbedRouter struct {
	calls atomic.Int32
	dims  int
}

func (r *countingEmbedRouter) Ready(model string) bool { return true }
func (r *countingEmbedRouter) Embed(_ context.Context, _ string, inputs []string) ([][]float32, error) {
	r.calls.Add(int32(len(inputs)))
	out := make([][]float32, len(inputs))
	for i := range inputs {
		v := make([]float32, r.dims)
		v[0] = float32(i + 1)
		v[1] = 0.5
		out[i] = v
	}
	return out, nil
}

func TestMeshVectorCacheReuseZeroDuplicateCompute(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()

	stA, err := state.NewStore(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatalf("open state A: %v", err)
	}
	defer stA.Close()
	stB, err := state.NewStore(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatalf("open state B: %v", err)
	}
	defer stB.Close()

	cfgA := Config{
		Semantic: EmbeddingConfig{
			Enabled:    true,
			Provider:   EmbedProviderLocal,
			LocalModel: DefaultLocalEmbedModelID,
		},
	}
	storeA, err := NewStore(ws, stA, cfgA)
	if err != nil {
		t.Fatalf("new store A: %v", err)
	}
	defer storeA.Close()
	routerA := &countingEmbedRouter{dims: 8}
	storeA.SetMeshEmbedRouter(routerA)

	// Save a memory item and index it on host A.
	if _, err := storeA.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindDecision,
		Title: "Distributed vector sharing",
		Text:  "Vectors computed on the primary workstation must be reused across all Mesh peers without recomputation.",
	}); err != nil {
		t.Fatalf("save memory: %v", err)
	}
	if _, err := storeA.SyncFromDisk(ctx); err != nil {
		t.Fatalf("sync disk A: %v", err)
	}
	if _, err := storeA.SyncEmbeddings(ctx); err != nil {
		t.Fatalf("SyncEmbeddings A: err=%v", err)
	}
	nA := int(routerA.calls.Load())
	if nA == 0 {
		t.Fatal("expected host A to compute embeddings at least once")
	}

	// Host B opens the same synced workspace with a custom loopback-owned config
	// (BaseURL stripped, OwnerHostID set -> routes via MeshEmbedRouter).
	cfgB := Config{
		Semantic: EmbeddingConfig{
			Enabled:     true,
			Provider:    EmbedProviderCustom,
			OwnerHostID: "host-a",
			Model:       DefaultLocalEmbedModelID,
		},
	}
	storeB, err := NewStore(ws, stB, cfgB)
	if err != nil {
		t.Fatalf("new store B: %v", err)
	}
	defer storeB.Close()
	routerB := &countingEmbedRouter{dims: 8}
	cacheB := &stubMeshVectorCache{source: storeA}
	storeB.SetMeshEmbedRouter(routerB)
	storeB.SetMeshVectorCache(cacheB)

	if _, err := storeB.SyncFromDisk(ctx); err != nil {
		t.Fatalf("sync disk B: %v", err)
	}
	// SyncFromDisk may kick off an asynchronous backfill goroutine that races
	// with this explicit SyncEmbeddings call on embedMu; once SyncEmbeddings
	// returns, all chunks are guaranteed to be indexed via SharedVectorsReused.
	if _, err := storeB.SyncEmbeddings(ctx); err != nil {
		t.Fatalf("SyncEmbeddings B: %v", err)
	}
	if routerB.calls.Load() != 0 {
		t.Fatalf("expected ZERO embedding compute calls on host B (reused from host A), got %d", routerB.calls.Load())
	}
	if storeB.SharedVectorsReused() != int64(nA) {
		t.Fatalf("expected SharedVectorsReused=%d, got %d", nA, storeB.SharedVectorsReused())
	}

	// Round 2 & 3 on host B must converge with ZERO lookups and ZERO compute.
	lookupsBefore := cacheB.memLookups.Load()
	for round := 2; round <= 3; round++ {
		nAgain, err := storeB.SyncEmbeddings(ctx)
		if err != nil || nAgain != 0 {
			t.Fatalf("round %d expected 0 pending, got n=%d err=%v", round, nAgain, err)
		}
	}
	if cacheB.memLookups.Load() != lookupsBefore {
		t.Fatalf("expected zero additional lookups on converged rounds, got delta=%d", cacheB.memLookups.Load()-lookupsBefore)
	}
}
