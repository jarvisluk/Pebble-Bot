package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkReindexAtomicLocked200Unchanged(b *testing.B) {
	s := openR21MemoryStore(b)
	ctx := context.Background()
	itemsDir := filepath.Join(s.workspacesDir, "_shared", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		b.Fatalf("MkdirAll: %v", err)
	}
	past := time.Now().Add(-10 * time.Minute)
	for i := 0; i < 200; i++ {
		p := filepath.Join(itemsDir, fmt.Sprintf("mem-%03d.md", i))
		content := fmt.Sprintf(
			"---\nid: mem-bench-%03d\nkind: fact\ntitle: Bench Memory %03d\nstatus: active\n---\n\nThis is benchmark memory document number %03d with realistic body text for indexing and hashing.\n",
			i, i, i,
		)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatalf("WriteFile(%d): %v", i, err)
		}
		_ = os.Chtimes(p, past, past)
	}
	if _, err := s.SyncFromDisk(ctx); err != nil {
		b.Fatalf("initial SyncFromDisk: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.mu.Lock()
		stats, err := s.reindexAtomicLocked(ctx)
		s.mu.Unlock()
		if err != nil {
			b.Fatalf("reindexAtomicLocked: %v", err)
		}
		if stats.Indexed != 200 {
			b.Fatalf("stats.Indexed = %d, want 200", stats.Indexed)
		}
	}
}
