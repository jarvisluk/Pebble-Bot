package syncer

import (
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkR14_ReadConflictDetail_Preview(b *testing.B) {
	root := b.TempDir()
	localData := strings.Repeat("line of local markdown content for conflict preview\n", 100)
	conflictData := strings.Repeat("line of remote conflict markdown content for preview\n", 100)
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte(localData), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.conflict.md"), []byte(conflictData), 0o644); err != nil {
		b.Fatal(err)
	}
	c := state.SyncConflict{Path: "notes.md", ConflictPath: "notes.conflict.md"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := ReadConflictDetail(root, c, true)
		if len(d.LocalPreview) == 0 || len(d.ConflictPreview) == 0 {
			b.Fatal("empty preview")
		}
	}
}
