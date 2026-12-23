package state

import (
	"path/filepath"
	"testing"
)

func BenchmarkNewStoreDisk(b *testing.B) {
	dir := b.TempDir()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st, err := NewStore(filepath.Join(dir, "hub.db"))
		if err != nil {
			b.Fatalf("NewStore: %v", err)
		}
		_ = st.Close()
	}
}
