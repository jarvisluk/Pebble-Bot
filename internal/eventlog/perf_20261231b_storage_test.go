package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"path/filepath"
	"slices"
	"testing"
)

func openPerf20261231bBenchLog(b *testing.B) *Log {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("generate key: %v", err)
	}
	log, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatalf("open eventlog: %v", err)
	}
	b.Cleanup(func() { _ = log.Close() })
	return log
}

func makeSortedBenchIDs(n int, salt byte) [][32]byte {
	ids := make([][32]byte, n)
	var buf [9]byte
	buf[0] = salt
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint64(buf[1:], uint64(i))
		ids[i] = sha256.Sum256(buf[:])
	}
	slices.SortFunc(ids, func(a, b [32]byte) int {
		return bytes.Compare(a[:], b[:])
	})
	return ids
}

func BenchmarkPerf20261231b_InsertPeerSuppressedDB_2048(b *testing.B) {
	log := openPerf20261231bBenchLog(b)
	ctx := context.Background()
	var peer [32]byte
	peer[0] = 0x42
	ids := makeSortedBenchIDs(2048, 0x01)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		_, _ = log.db.ExecContext(ctx, `DELETE FROM reconcile_suppressed_ids WHERE peer_id = ?`, peer[:])
		b.StartTimer()
		if err := log.insertPeerSuppressedToDB(ctx, peer, ids); err != nil {
			b.Fatalf("insertPeerSuppressedToDB: %v", err)
		}
	}
}

func BenchmarkPerf20261231b_IDIndexRemoveBatch_SmallFrom50k(b *testing.B) {
	base := makeSortedBenchIDs(50_000, 0x02)
	toRemove := [][32]byte{base[100], base[12345], base[25000], base[49900]}
	var idx idIndex

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		idx.load(base)
		b.StartTimer()
		idx.removeBatch(toRemove)
	}
}

func BenchmarkPerf20261231b_LoadPeerSuppressed_OverlapCheck_20k(b *testing.B) {
	log := openPerf20261231bBenchLog(b)
	ctx := context.Background()
	liveIDs := makeSortedBenchIDs(20_000, 0x03)
	log.idIdx.load(liveIDs)

	supIDs := makeSortedBenchIDs(20_000, 0x04)
	var peer [32]byte
	peer[0] = 0x77
	if err := log.insertPeerSuppressedToDB(ctx, peer, supIDs); err != nil {
		b.Fatalf("seed suppressed: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.suppressedMu.Lock()
		delete(log.peerSuppressed, peer)
		log.suppressedMu.Unlock()
		idx := log.loadPeerSuppressed(ctx, peer)
		if idx == nil || idx.len() != len(supIDs) {
			b.Fatalf("unexpected suppressed len: %v", idx)
		}
	}
}

func BenchmarkPerf20261231b_EvictSuppressedAllPeers_4Peers_16IDs(b *testing.B) {
	log := openPerf20261231bBenchLog(b)
	log.suppressedMu.Lock()
	log.peerSuppressed = make(map[[32]byte]*peerSuppressedSet, 4)
	for p := 0; p < 4; p++ {
		var peer [32]byte
		peer[0] = byte(p + 1)
		entry := &peerSuppressedSet{loaded: true}
		entry.idx.load(makeSortedBenchIDs(10_000, byte(0x10+p)))
		log.peerSuppressed[peer] = entry
	}
	log.suppressedMu.Unlock()
	log.hasSuppressedPeers.Store(true)

	missIDs := makeSortedBenchIDs(16, 0xFF)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.evictSuppressedIDsAllPeers(missIDs)
	}
}
