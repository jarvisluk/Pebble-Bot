package memory

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func setupR16MemoryBenchStore(tb testing.TB, botCount, filesPerBot int) (*Store, string) {
	tb.Helper()
	root := tb.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(ms.Close)

	for b := 0; b < botCount; b++ {
		itemsDir := filepath.Join(wsDir, fmt.Sprintf("bot-%02d", b), "memory", "items")
		if err := os.MkdirAll(itemsDir, 0o755); err != nil {
			tb.Fatal(err)
		}
		for f := 0; f < filesPerBot; f++ {
			id := fmt.Sprintf("mem_b%02d_f%02d", b, f)
			content := fmt.Sprintf("---\nid: %s\nscope: bot\nbot_id: bot-%02d\nkind: fact\ntitle: Memory item %d-%d\nstatus: active\nconfidence: 0.9\npin: false\ntags: [perf, sync]\n---\n\nDetailed memory content for bot-%02d file %d.\n", id, b, b, f, b, f)
			if err := os.WriteFile(filepath.Join(itemsDir, id+".md"), []byte(content), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return ms, wsDir
}

func TestR16CoalescedSyncFromDiskAndBatchParity(t *testing.T) {
	ms, wsDir := setupR16MemoryBenchStore(t, 4, 5)
	ctx := context.Background()

	// Initial batch sync indexes all 20 files in one transaction.
	st1, err := ms.SyncFromDisk(ctx)
	if err != nil {
		t.Fatalf("initial SyncFromDisk: %v", err)
	}
	if st1.Indexed != 20 || st1.Scanned != 20 {
		t.Fatalf("expected 20 indexed / 20 scanned, got %+v", st1)
	}

	// Concurrent writers + SyncFromDisk must preserve strict linearizability:
	// every goroutine's written file must be present in SQLite when its SyncFromDisk returns.
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("mem_conc_%02d", idx)
			p := filepath.Join(wsDir, "bot-00", "memory", "items", id+".md")
			body := fmt.Sprintf("---\nid: %s\nscope: bot\nbot_id: bot-00\nkind: fact\ntitle: Concurrent %d\nstatus: active\n---\n\nConcurrent payload %d.\n", id, idx, idx)
			if wErr := os.WriteFile(p, []byte(body), 0o644); wErr != nil {
				errs[idx] = wErr
				return
			}
			if _, sErr := ms.SyncFromDisk(ctx); sErr != nil {
				errs[idx] = sErr
				return
			}
			var gotID string
			if qErr := ms.db.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE doc_id = ?`, id).Scan(&gotID); qErr != nil {
				errs[idx] = fmt.Errorf("doc %s missing after SyncFromDisk returned: %w", id, qErr)
			}
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("worker %d failed: %v", i, e)
		}
	}

	// Delete 3 files and verify batch delete removes them cleanly.
	for i := 0; i < 3; i++ {
		_ = os.Remove(filepath.Join(wsDir, "bot-00", "memory", "items", fmt.Sprintf("mem_conc_%02d.md", i)))
	}
	stDel, err := ms.SyncFromDisk(ctx)
	if err != nil {
		t.Fatalf("SyncFromDisk delete: %v", err)
	}
	if stDel.Deleted != 3 {
		t.Fatalf("expected 3 deleted, got %+v", stDel)
	}
}

func r16BaselineSyncFromDiskPerDocTx(ctx context.Context, s *Store) (SyncStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var stats SyncStats
	files, snap, err := s.discoverMemoryFilesWithDirs()
	if err != nil {
		return stats, err
	}
	stats.Scanned = len(files)
	existing, err := s.loadExistingDocStates(ctx)
	if err != nil {
		return stats, err
	}
	for _, f := range files {
		prev, hasPrev := existing[f.relPath]
		if hasPrev && prev.mtime == f.mtime && prev.size == f.size {
			stats.Unchanged++
			continue
		}
		rawBytes, readErr := os.ReadFile(f.absPath)
		if readErr != nil {
			continue
		}
		doc := parseDiskDoc(f, string(rawBytes), sha256Hex(rawBytes))
		if err := s.upsertParsedDocLocked(ctx, doc); err != nil {
			return stats, err
		}
		stats.Indexed++
		stats.Chunks += len(doc.chunks)
	}
	s.swapDiskCache(snap)
	return stats, nil
}

func BenchmarkR16SyncFromDisk_BatchUpsert_BaselinePerDocTx(b *testing.B) {
	ms, wsDir := setupR16MemoryBenchStore(b, 4, 5)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ts := time.Now().Add(time.Duration(i+1) * time.Second)
		for bot := 0; bot < 4; bot++ {
			for f := 0; f < 5; f++ {
				id := fmt.Sprintf("mem_b%02d_f%02d", bot, f)
				p := filepath.Join(wsDir, fmt.Sprintf("bot-%02d", bot), "memory", "items", id+".md")
				body := fmt.Sprintf("---\nid: %s\nscope: bot\nbot_id: bot-%02d\nkind: fact\ntitle: Item %d-%d iter %d\nstatus: active\n---\n\nUpdated iter %d.\n", id, bot, bot, f, i, i)
				_ = os.WriteFile(p, []byte(body), 0o644)
				_ = os.Chtimes(p, ts, ts)
			}
		}
		b.StartTimer()
		if _, err := r16BaselineSyncFromDiskPerDocTx(ctx, ms); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR16SyncFromDisk_BatchUpsert_OptimizedSingleTx(b *testing.B) {
	ms, wsDir := setupR16MemoryBenchStore(b, 4, 5)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ts := time.Now().Add(time.Duration(i+1) * time.Second)
		for bot := 0; bot < 4; bot++ {
			for f := 0; f < 5; f++ {
				id := fmt.Sprintf("mem_b%02d_f%02d", bot, f)
				p := filepath.Join(wsDir, fmt.Sprintf("bot-%02d", bot), "memory", "items", id+".md")
				body := fmt.Sprintf("---\nid: %s\nscope: bot\nbot_id: bot-%02d\nkind: fact\ntitle: Item %d-%d iter %d\nstatus: active\n---\n\nUpdated iter %d.\n", id, bot, bot, f, i, i)
				_ = os.WriteFile(p, []byte(body), 0o644)
				_ = os.Chtimes(p, ts, ts)
			}
		}
		b.StartTimer()
		if _, err := ms.SyncFromDisk(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR16SyncFromDisk_Concurrent8_BaselineSerial(b *testing.B) {
	ms, _ := setupR16MemoryBenchStore(b, 6, 8)
	ctx := context.Background()
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ms.mu.Lock()
				_, _ = ms.syncFromDiskLocked(ctx)
				ms.mu.Unlock()
			}()
		}
		wg.Wait()
	}
}

func BenchmarkR16SyncFromDisk_Concurrent8_OptimizedCoalesced(b *testing.B) {
	ms, _ := setupR16MemoryBenchStore(b, 6, 8)
	ctx := context.Background()
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = ms.SyncFromDisk(ctx)
			}()
		}
		wg.Wait()
	}
}
