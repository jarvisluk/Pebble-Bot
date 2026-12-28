package state

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func BenchmarkStateRWSplit_SharedWriter(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := 0; i < 64; i++ {
		if err := st.SetMeta(fmt.Sprintf("k_%02d", i), "val"); err != nil {
			b.Fatal(err)
		}
	}
	var seq atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			if n%10 == 0 {
				if _, err := st.DB().Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)`, fmt.Sprintf("w_%d", n%8), "v"); err != nil {
					b.Fatal(err)
				}
			} else {
				var v string
				if err := st.DB().QueryRow(`SELECT value FROM meta WHERE key = ?`, fmt.Sprintf("k_%02d", n%64)).Scan(&v); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}

func BenchmarkStateRWSplit_SeparateReadPool(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	if st.ReadDB() == nil || st.ReadDB() == st.DB() {
		b.Fatal("expected separate ReadDB pool for file-backed store")
	}
	for i := 0; i < 64; i++ {
		if err := st.SetMeta(fmt.Sprintf("k_%02d", i), "val"); err != nil {
			b.Fatal(err)
		}
	}
	var seq atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			if n%10 == 0 {
				if _, err := st.DB().Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)`, fmt.Sprintf("w_%d", n%8), "v"); err != nil {
					b.Fatal(err)
				}
			} else {
				var v string
				if err := st.ReadDB().QueryRow(`SELECT value FROM meta WHERE key = ?`, fmt.Sprintf("k_%02d", n%64)).Scan(&v); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}
