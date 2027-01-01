package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func seedPB2BCompactionBlocks(b *testing.B, store *Store, count int) []string {
	b.Helper()
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		blk, err := store.CreateCompactionBlock(CompactionBlock{
			BotID:              "coder",
			SessionID:          fmt.Sprintf("ses_%d", i),
			Tier:               1,
			Topic:              fmt.Sprintf("Compaction topic %d", i),
			Goal:               "Optimize storage hot paths",
			Summary:            "Summarized session covering JSON serialization, SQLite statement reuse, and cache hydration.",
			KeyFiles:           []string{"internal/state/store_messages.go", "internal/state/compaction_blocks.go"},
			OpenTasks:          []string{"Run benchmarks", "Verify race detector"},
			ConfirmedDecisions: []string{"Preserve DB JSON format compatibility"},
			ActiveErrors:       []string{},
			MsgCount:           24,
			TokenBefore:        80000,
			TokenAfter:         12000,
		})
		if err != nil {
			b.Fatalf("CreateCompactionBlock: %v", err)
		}
		ids = append(ids, blk.ID)
	}
	return ids
}

func BenchmarkPB2B_HydrateCompactionCache_200(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	seedPB2BCompactionBlocks(b, store, 200)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.compactionCache.hydrated.Store(false)
		if err := store.hydrateCompactionCache(); err != nil {
			b.Fatalf("hydrateCompactionCache: %v", err)
		}
	}
}

func BenchmarkPB2B_ExportCompactionBlocksSince_200(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	seedPB2BCompactionBlocks(b, store, 200)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		blocks, _, err := store.ExportCompactionBlocksSince("", 250)
		if err != nil || len(blocks) != 200 {
			b.Fatalf("ExportCompactionBlocksSince: len=%d err=%v", len(blocks), err)
		}
	}
}

func BenchmarkPB2B_DistillCompactionBlocks(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	childIDs := seedPB2BCompactionBlocks(b, store, 16)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parent := CompactionBlock{
			BotID:              "coder",
			SessionID:          fmt.Sprintf("ses_parent_%d", i),
			Tier:               2,
			Topic:              "Distilled parent",
			Summary:            "Merged child blocks.",
			KeyFiles:           []string{"internal/state/compaction_blocks.go"},
			ChildBlockIDs:      childIDs[:4],
			MsgCount:           96,
			TokenBefore:        240000,
			TokenAfter:         18000,
		}
		if _, err := store.DistillCompactionBlocks(parent, childIDs[:4]); err != nil {
			b.Fatalf("DistillCompactionBlocks: %v", err)
		}
	}
}
