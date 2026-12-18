package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/state"
)

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func seedWorkspaceFilesForBench(tb testing.TB, count int) (string, *state.Store, *Syncer) {
	tb.Helper()
	dir := tb.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		tb.Fatalf("mkdir ws: %v", err)
	}
	for i := 0; i < count; i++ {
		p := filepath.Join(ws, fmt.Sprintf("note_%04d.md", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("# Note %04d\ncontent line for manifest benchmark\n", i)), 0o644); err != nil {
			tb.Fatalf("write file %d: %v", i, err)
		}
	}
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws}},
	}
	svc := New(cfg)
	// Warm both manifest cache slots (includeMedia=true and false).
	if _, err := svc.BuildManifestSnapshotCoalesced(dir, st, true); err != nil {
		tb.Fatalf("warm manifest media=true: %v", err)
	}
	if _, err := svc.BuildManifestSnapshotCoalesced(dir, st, false); err != nil {
		tb.Fatalf("warm manifest media=false: %v", err)
	}
	return dir, st, svc
}

func TestPatchManifestEntryIncrementalAndExactMatch(t *testing.T) {
	t.Parallel()
	dir, st, svc := seedWorkspaceFilesForBench(t, 20)

	// 1. Update an existing file on disk and patch the warm manifest in memory.
	relExisting := "workspaces/alpha/note_0005.md"
	absExisting := filepath.Join(dir, filepath.FromSlash(relExisting))
	updatedBody := []byte("# Note 0005\npatched content v2\n")
	if err := os.WriteFile(absExisting, updatedBody, 0o644); err != nil {
		t.Fatalf("write updated file: %v", err)
	}
	fi, err := os.Stat(absExisting)
	if err != nil {
		t.Fatalf("stat updated file: %v", err)
	}
	patchedEntry := FileEntry{
		Path:        relExisting,
		SHA256:      sha256HexBytes(updatedBody),
		Size:        fi.Size(),
		ModTimeUnix: fi.ModTime().Unix(),
	}
	if !svc.PatchManifestEntry(dir, patchedEntry) {
		t.Fatalf("expected PatchManifestEntry to patch warm cache")
	}

	patchedSnap, err := svc.BuildManifestSnapshotCoalesced(dir, st, true)
	if err != nil {
		t.Fatalf("BuildManifestSnapshotCoalesced(true): %v", err)
	}
	if len(patchedSnap.Manifest.Files) != 20 {
		t.Fatalf("expected 20 files after update, got %d", len(patchedSnap.Manifest.Files))
	}

	// 2. Insert a brand-new file and patch it in memory.
	relNew := "workspaces/alpha/note_9999.md"
	absNew := filepath.Join(dir, filepath.FromSlash(relNew))
	newBody := []byte("# Brand new note\n")
	if err := os.WriteFile(absNew, newBody, 0o644); err != nil {
		t.Fatalf("write new file: %v", err)
	}
	fiNew, err := os.Stat(absNew)
	if err != nil {
		t.Fatalf("stat new file: %v", err)
	}
	if !svc.PatchManifestEntry(dir, FileEntry{
		Path:        relNew,
		SHA256:      sha256HexBytes(newBody),
		Size:        fiNew.Size(),
		ModTimeUnix: fiNew.ModTime().Unix(),
	}) {
		t.Fatalf("expected PatchManifestEntry to insert new file into warm cache")
	}

	patchedSnap, err = svc.BuildManifestSnapshotCoalesced(dir, st, false)
	if err != nil {
		t.Fatalf("BuildManifestSnapshotCoalesced(false): %v", err)
	}

	// Compare against a full fresh walk from disk.
	svc.InvalidateManifestCache()
	freshSnap, err := svc.BuildManifestSnapshotCoalesced(dir, st, false)
	if err != nil {
		t.Fatalf("fresh BuildManifestSnapshotCoalesced(false): %v", err)
	}
	if len(patchedSnap.Manifest.Files) != len(freshSnap.Manifest.Files) {
		t.Fatalf("patched files=%d != fresh files=%d", len(patchedSnap.Manifest.Files), len(freshSnap.Manifest.Files))
	}
	for i := range freshSnap.Manifest.Files {
		pf := patchedSnap.Manifest.Files[i]
		ff := freshSnap.Manifest.Files[i]
		if pf.Path != ff.Path || pf.SHA256 != ff.SHA256 || pf.Size != ff.Size || pf.ModTimeUnix != ff.ModTimeUnix {
			t.Fatalf("entry %d mismatch:\npatched=%+v\nfresh=%+v", i, pf, ff)
		}
	}
}

func BenchmarkSyncAPI100x_ManifestAfterSingleWrite(b *testing.B) {
	b.Run("Before_InvalidateAndFullWalk_500Files", func(b *testing.B) {
		dir, st, svc := seedWorkspaceFilesForBench(b, 500)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			svc.InvalidateManifestCache()
			snap, err := svc.BuildManifestSnapshotCoalesced(dir, st, true)
			if err != nil || len(snap.Manifest.Files) != 500 {
				b.Fatalf("manifest err=%v files=%d", err, len(snap.Manifest.Files))
			}
		}
	})

	b.Run("After_PatchManifestEntry_500Files", func(b *testing.B) {
		dir, st, svc := seedWorkspaceFilesForBench(b, 500)
		entry := FileEntry{
			Path:        "workspaces/alpha/note_0250.md",
			SHA256:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Size:        42,
			ModTimeUnix: 1797605000,
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			entry.ModTimeUnix = 1797605000 + int64(i)
			if !svc.PatchManifestEntry(dir, entry) {
				b.Fatalf("PatchManifestEntry returned false")
			}
			snap, err := svc.BuildManifestSnapshotCoalesced(dir, st, true)
			if err != nil || len(snap.Manifest.Files) != 500 {
				b.Fatalf("manifest err=%v files=%d", err, len(snap.Manifest.Files))
			}
		}
	})
}
