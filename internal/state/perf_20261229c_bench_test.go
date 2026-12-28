package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkPerf20261229c_NewStore_ReopenDisk(b *testing.B) {
	dir := b.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatalf("seed NewStore: %v", err)
	}
	if err := st.Close(); err != nil {
		b.Fatalf("seed Close: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := NewStore(dbPath)
		if err != nil {
			b.Fatalf("NewStore: %v", err)
		}
		if err := s.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}

func BenchmarkPerf20261229c_NewStore_FreshDisk(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dbPath := filepath.Join(dir, fmt.Sprintf("fresh_%d.db", i))
		s, err := NewStore(dbPath)
		if err != nil {
			b.Fatalf("NewStore: %v", err)
		}
		if err := s.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}

func BenchmarkPerf20261229c_NewStore_InMemory(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := NewStore(":memory:")
		if err != nil {
			b.Fatalf("NewStore: %v", err)
		}
		if err := s.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}

func BenchmarkPerf20261229c_NewStore_ReopenAndReadWrite(b *testing.B) {
	dir := b.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatalf("seed NewStore: %v", err)
	}
	if _, err := st.EnsureActiveSession("bot-bench", "claude", "opus"); err != nil {
		b.Fatalf("seed session: %v", err)
	}
	if err := st.Close(); err != nil {
		b.Fatalf("seed Close: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := NewStore(dbPath)
		if err != nil {
			b.Fatalf("NewStore: %v", err)
		}
		if _, ok := s.Get("bot-bench"); !ok {
			b.Fatalf("Get: expected active session")
		}
		if err := s.SetMeta("bench_k", "bench_v"); err != nil {
			b.Fatalf("SetMeta: %v", err)
		}
		if err := s.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
	}
}
