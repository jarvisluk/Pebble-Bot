package syncer

import (
	"bot-hub/internal/config"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestR20261229aComputeStablePortableHashParity(t *testing.T) {
	bundle := makeBenchPortableBundle()
	got := computeStablePortableHash(bundle)
	cmpBundle := bundle
	cmpBundle.UpdatedAt = ""
	cmpBundle.ContentHash = ""
	bots := make([]config.PortableBotConfig, len(bundle.Bots))
	copy(bots, bundle.Bots)
	for i := range bots {
		bots[i].UpdatedAt = ""
	}
	cmpBundle.Bots = bots
	raw, err := json.Marshal(cmpBundle)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:16])
	if got != want {
		t.Fatalf("hash mismatch: got %s want %s", got, want)
	}
}

func makeBenchPortableBundle() config.PortableBundle {
	const ts = "2026-12-29T00:00:00Z"
	bots := make([]config.PortableBotConfig, 16)
	for i := range bots {
		bots[i] = config.PortableBotConfig{
			ID:        fmt.Sprintf("bot-%02d", i),
			Name:      fmt.Sprintf("Worker Bot %02d", i),
			UpdatedAt: ts,
		}
	}
	return config.PortableBundle{
		Version:     1,
		ContentHash: "deadbeef01234567",
		UpdatedAt:   ts,
		SourceHost:  "macbook-pro",
		Bots:        bots,
	}
}

func BenchmarkR20261229aComputeStablePortableHash(b *testing.B) {
	bundle := makeBenchPortableBundle()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if h := computeStablePortableHash(bundle); h == "" {
			b.Fatal("empty hash")
		}
	}
}

func BenchmarkR20261229aStoreFileHashAtCapacity(b *testing.B) {
	s := &Syncer{}
	for i := 0; i < fileHashCacheMaxEntries; i++ {
		s.storeFileHash(fmt.Sprintf("src/file_%d.go", i), 1024, 1798470000, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.storeFileHash(fmt.Sprintf("src/hot_%d.go", i%64), 2048, 1798470001, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	}
}

func BenchmarkR20261229aOversizedSkipBatchCheck(b *testing.B) {
	s := &Syncer{}
	now := time.Now()
	const base = "http://peer-a.local"
	s.recordPeerFileOversizedSkip(base, "large/blob.bin", "cccccccc", false, now)
	paths := make([]string, 256)
	for i := range paths {
		paths[i] = fmt.Sprintf("src/pkg/file_%03d.go", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			for _, p := range paths {
				_ = s.isPeerFileOversizedSkipped(base, p, "abc", false, now)
			}
		}
	})
}
