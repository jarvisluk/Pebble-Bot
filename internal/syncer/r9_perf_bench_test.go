package syncer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestR9SafeJoinStatRejectsSymlinkAndTraversal(t *testing.T) {
	root := t.TempDir()
	goodDir := filepath.Join(root, "workspaces", "bot-a", "memory")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	goodFile := filepath.Join(goodDir, "note.md")
	if err := os.WriteFile(goodFile, []byte("hello sync"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	verified := make(map[string]bool, 4)
	abs, fi, statErr, err := safeJoinStat(root, "workspaces/bot-a/memory/note.md", verified)
	if err != nil || statErr != nil || fi == nil {
		t.Fatalf("expected valid file, got abs=%q fi=%v statErr=%v err=%v", abs, fi, statErr, err)
	}
	if fi.Size() != int64(len("hello sync")) {
		t.Fatalf("size mismatch: got %d", fi.Size())
	}
	// Second lookup reuses verifiedDirs cache.
	abs2, fi2, statErr2, err2 := safeJoinStat(root, "workspaces/bot-a/memory/note.md", verified)
	if err2 != nil || statErr2 != nil || fi2 == nil || abs2 != abs {
		t.Fatalf("cached lookup failed: abs=%q fi=%v statErr=%v err=%v", abs2, fi2, statErr2, err2)
	}

	// Traversal escaping projectRoot must fail.
	if _, _, _, err := safeJoinStat(root, "workspaces/bot-a/../../../etc/passwd", nil); err == nil {
		t.Fatalf("expected traversal path to be rejected")
	}

	// Symlink component must fail (Unix).
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		linkPath := filepath.Join(root, "workspaces", "bot-a", "escape")
		if err := os.Symlink(outside, linkPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, _, _, err := safeJoinStat(root, "workspaces/bot-a/escape/secret.md", nil); err == nil {
			t.Fatalf("expected symlink component to be rejected")
		}
	}
}

func BenchmarkR9SafeJoinStat_DeepPath(b *testing.B) {
	root := b.TempDir()
	rel := "workspaces/bot-01/memory/2026/12/note.md"
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte("payload"), 0o644); err != nil {
		b.Fatalf("write: %v", err)
	}

	b.Run("Uncached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, fi, statErr, err := safeJoinStat(root, rel, nil)
			if err != nil || statErr != nil || fi == nil {
				b.Fatalf("safeJoinStat: %v %v", statErr, err)
			}
		}
	})
	b.Run("VerifiedDirsCache", func(b *testing.B) {
		verified := make(map[string]bool, 8)
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, fi, statErr, err := safeJoinStat(root, rel, verified)
			if err != nil || statErr != nil || fi == nil {
				b.Fatalf("safeJoinStat: %v %v", statErr, err)
			}
		}
	})
}

func BenchmarkR9ManifestSnapshotWarm_ZeroAlloc(b *testing.B) {
	root, store, svc := setupR7SyncManifestEnv(b, 4, 30, 50, 10)
	if _, err := svc.BuildManifestSnapshotCoalesced(root, store, true); err != nil {
		b.Fatalf("warm snapshot: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := svc.BuildManifestSnapshotCoalesced(root, store, true)
		if err != nil || snap == nil {
			b.Fatalf("BuildManifestSnapshotCoalesced: %v", err)
		}
	}
}
