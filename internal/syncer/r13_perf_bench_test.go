package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedR13BenchWorkspace(tb testing.TB, bots, subdirsPerBot, filesPerSubdir int) (string, *state.Store, *Syncer, string) {
	tb.Helper()
	root := tb.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	payload := bytes.Repeat([]byte("pebble-r13-sync-bench-line\n"), 64)
	var sampleRel string
	for b := 0; b < bots; b++ {
		for s := 0; s < subdirsPerBot; s++ {
			dir := filepath.Join(root, "workspaces", fmt.Sprintf("bot-%d", b), fmt.Sprintf("sub-%02d", s))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				tb.Fatalf("MkdirAll: %v", err)
			}
			for f := 0; f < filesPerSubdir; f++ {
				name := fmt.Sprintf("file-%03d.md", f)
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, payload, 0o644); err != nil {
					tb.Fatalf("WriteFile: %v", err)
				}
				if sampleRel == "" {
					sampleRel = fmt.Sprintf("workspaces/bot-%d/sub-%02d/%s", b, s, name)
				}
			}
		}
	}
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)
	return root, st, svc, sampleRel
}

func BenchmarkR13_BuildManifestWithStore_Cold_500Files(b *testing.B) {
	root, st, svc, _ := seedR13BenchWorkspace(b, 2, 10, 25)
	if _, err := BuildManifestWithStore(root, svc.HostID(), st, true); err != nil {
		b.Fatalf("warm BuildManifestWithStore: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := BuildManifestWithStore(root, svc.HostID(), st, true)
		if err != nil {
			b.Fatal(err)
		}
		if len(m.Files) != 500 {
			b.Fatalf("expected 500 files, got %d", len(m.Files))
		}
	}
}

func BenchmarkR13_BuildManifest_UncachedHash_100Files(b *testing.B) {
	root, _, svc, _ := seedR13BenchWorkspace(b, 2, 5, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := BuildManifest(root, svc.HostID(), true)
		if err != nil {
			b.Fatal(err)
		}
		if len(m.Files) != 100 {
			b.Fatalf("expected 100 files, got %d", len(m.Files))
		}
	}
}

func BenchmarkR13_OpenSyncedFile_AfterInvalidate(b *testing.B) {
	root, st, svc, sampleRel := seedR13BenchWorkspace(b, 1, 2, 10)
	if _, err := svc.BuildManifestSnapshotCoalesced(root, st, true); err != nil {
		b.Fatalf("BuildManifestSnapshotCoalesced: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		svc.InvalidateManifestCache()
		rc, entry, err := svc.OpenSyncedFile(root, sampleRel, st)
		if err != nil {
			b.Fatal(err)
		}
		_ = rc.Close()
		if entry.SHA256 == "" {
			b.Fatal("empty sha256")
		}
	}
}


func TestR13_ShouldSyncWalkedFileParity(t *testing.T) {
	paths := []string{
		"workspaces/bot-1/notes.md",
		"workspaces/bot-1/CLAUDE.md",
		"workspaces/bot-1/mcp.json",
		"workspaces/bot-1/mcp_config.json",
		"workspaces/bot-1/opencode.json",
		"workspaces/bot-1/skill.md",
		"workspaces/bot-1/.env",
		"workspaces/bot-1/.env.local",
		"workspaces/bot-1/foo.db",
		"workspaces/bot-1/foo.sqlite-wal",
		"workspaces/bot-1/foo.pyc",
		"workspaces/bot-1/doc.conflict-host1.md",
		"workspaces/bot-1/.DS_Store",
		"workspaces/bot-1/temp.tmp",
		"workspaces/bot-1/a/b/c.txt",
		"workspaces/bot-1/.claude/settings.json",
		"workspaces/bot-1/.codex/config.toml",
		"workspaces/bot-1/.cursor/mcp.json",
		"workspaces/bot-1/.vscode/mcp.json",
		"workspaces/bot-1/skills/my-skill/SKILL.md",
		"workspaces/bot-1/skills/my-skill/helper.py",
		"workspaces/bot-1/skills/my-skill/helper.pyc",
	}
	for _, rel := range paths {
		base := rel
		if idx := strings.LastIndexByte(rel, '/'); idx >= 0 {
			base = rel[idx+1:]
		}
		got := shouldSyncWalkedFile(rel, base)
		want := ShouldSyncPath(rel)
		if got != want {
			t.Fatalf("shouldSyncWalkedFile(%q, %q) = %v, want ShouldSyncPath = %v", rel, base, got, want)
		}
	}
}

func TestR13_FileSHA256SizedParity(t *testing.T) {
	dir := t.TempDir()
	sizes := []int{0, 17, 4096, 32*1024 - 1, 32 * 1024, 32*1024 + 1, 150 * 1024}
	for _, sz := range sizes {
		data := bytes.Repeat([]byte("0123456789abcdef"), sz/16+1)[:sz]
		p := filepath.Join(dir, fmt.Sprintf("f-%d.bin", sz))
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := fileSHA256Sized(p, int64(sz))
		if err != nil {
			t.Fatalf("fileSHA256Sized(%d): %v", sz, err)
		}
		sum := sha256.Sum256(data)
		want := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("size=%d: got %s, want %s", sz, got, want)
		}
	}
}

func TestR13_InvalidateManifestCacheDetectsFileMutation(t *testing.T) {
	root, st, svc, sampleRel := seedR13BenchWorkspace(t, 1, 1, 2)
	if _, err := svc.BuildManifestSnapshotCoalesced(root, st, true); err != nil {
		t.Fatal(err)
	}
	rc1, e1, err := svc.OpenSyncedFile(root, sampleRel, st)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc1.Close()

	svc.InvalidateManifestCache()
	abs := filepath.Join(root, filepath.FromSlash(sampleRel))
	newBody := []byte("mutated-content-with-different-length")
	if err := os.WriteFile(abs, newBody, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(5 * time.Second)
	_ = os.Chtimes(abs, future, future)

	rc2, e2, err := svc.OpenSyncedFile(root, sampleRel, st)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc2.Close()
	if e2.SHA256 == e1.SHA256 {
		t.Fatalf("expected mutated file hash to change after InvalidateManifestCache, still %s", e2.SHA256)
	}
	wantSum := sha256.Sum256(newBody)
	if e2.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("got hash %s, want %s", e2.SHA256, hex.EncodeToString(wantSum[:]))
	}
}
