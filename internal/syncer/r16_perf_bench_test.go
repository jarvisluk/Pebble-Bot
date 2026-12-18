package syncer

import (
	"bot-hub/internal/config"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestR16ManifestHashCacheAndPreFilterParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		rel  string
		base string
	}{
		{"workspaces/bot-1/notes.md", "notes.md"},
		{"workspaces/bot-1/CLAUDE.md", "CLAUDE.md"},
		{"workspaces/bot-1/opencode.json", "opencode.json"},
		{"workspaces/bot-1/state.db", "state.db"},
		{"workspaces/bot-1/state.db-wal", "state.db-wal"},
		{"workspaces/bot-1/state.db-shm", "state.db-shm"},
		{"workspaces/bot-1/mod.pyc", "mod.pyc"},
		{"workspaces/bot-1/doc.conflict-peer1.md", "doc.conflict-peer1.md"},
		{"workspaces/bot-1/.env", ".env"},
		{"workspaces/bot-1/.env.local", ".env.local"},
		{"workspaces/bot-1/.pi/mcp.json", "mcp.json"},
		{"workspaces/bot-1/.agents/mcp_config.json", "mcp_config.json"},
		{"workspaces/bot-1/.claude/skills/" + config.PebbleSetupSkillName + "/SKILL.md", "SKILL.md"},
		{"workspaces/bot-1/mcp.json", "mcp.json"},
	}
	for _, tc := range cases {
		want := shouldSyncWalkedFile(tc.rel, tc.base)
		got := !shouldSkipWalkedFileName(tc.base) && !shouldSkipWalkedFileRel(tc.rel, tc.base)
		if got != want {
			t.Fatalf("parity mismatch for (%q, %q): got %v want %v", tc.rel, tc.base, got, want)
		}
	}

	// Verify Syncer.BuildManifestSnapshotCoalesced reuses fileHashCache after InvalidateManifestCache
	// when store == nil (sentinel hash preserved when size+mtime match).
	root := t.TempDir()
	rel := "workspaces/alpha/big.txt"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, bytes.Repeat([]byte("abc123"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(abs, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, nil)
	snap1, err := svc.BuildManifestSnapshotCoalesced(root, nil, false)
	if err != nil || len(snap1.Manifest.Files) != 1 {
		t.Fatalf("initial build failed: snap=%v err=%v", snap1, err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	svc.storeFileHash(rel, fi.Size(), fi.ModTime().Unix(), sentinel)
	svc.InvalidateManifestCache()
	snap2, err := svc.BuildManifestSnapshotCoalesced(root, nil, false)
	if err != nil || len(snap2.Manifest.Files) != 1 {
		t.Fatalf("second build failed: snap=%v err=%v", snap2, err)
	}
	if snap2.Manifest.Files[0].SHA256 != sentinel {
		t.Fatalf("expected fileHashCache sentinel reuse, got %q", snap2.Manifest.Files[0].SHA256)
	}
}

func makeR16ManifestBenchWorkspace(tb testing.TB, bots, syncedFiles, ignoredFiles int) string {
	tb.Helper()
	root := tb.TempDir()
	payload := bytes.Repeat([]byte("synced workspace content line\n"), 256) // ~7.5 KB
	for b := 0; b < bots; b++ {
		dir := filepath.Join(root, "workspaces", fmt.Sprintf("bot-%02d", b))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		for f := 0; f < syncedFiles; f++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("doc-%02d.md", f)), payload, 0o644); err != nil {
				tb.Fatal(err)
			}
		}
		for ig := 0; ig < ignoredFiles; ig++ {
			ext := ".pyc"
			if ig%3 == 0 {
				ext = ".db-wal"
			} else if ig%3 == 1 {
				ext = ".conflict-peer.md"
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("tmp-%02d%s", ig, ext)), []byte("x"), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return root
}

func BenchmarkR16ManifestRebuild_NoStore_BaselineRehash(b *testing.B) {
	root := makeR16ManifestBenchWorkspace(b, 8, 12, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := BuildManifest(root, "host-a", false)
		if err != nil || len(m.Files) != 96 {
			b.Fatalf("unexpected manifest: err=%v len=%d", err, len(m.Files))
		}
	}
}

func BenchmarkR16ManifestRebuild_NoStore_OptimizedFileHashCache(b *testing.B) {
	root := makeR16ManifestBenchWorkspace(b, 8, 12, 16)
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, nil)
	if _, err := svc.BuildManifestSnapshotCoalesced(root, nil, false); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		svc.InvalidateManifestCache()
		snap, err := svc.BuildManifestSnapshotCoalesced(root, nil, false)
		if err != nil || len(snap.Manifest.Files) != 96 {
			b.Fatalf("unexpected manifest: err=%v len=%d", err, len(snap.Manifest.Files))
		}
	}
}
