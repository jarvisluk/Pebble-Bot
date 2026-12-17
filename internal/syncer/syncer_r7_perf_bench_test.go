package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setupR7SyncManifestEnv(tb testing.TB, numBots, filesPerBot, numMedia, numTombstones int) (string, *state.Store, *Syncer) {
	tb.Helper()
	root := tb.TempDir()
	store, err := state.NewStore(filepath.Join(root, "state", "pebble.db"))
	if err != nil {
		tb.Fatalf("open state store: %v", err)
	}
	tb.Cleanup(func() { _ = store.Close() })

	for b := 0; b < numBots; b++ {
		botDir := filepath.Join(root, "workspaces", fmt.Sprintf("bot-%02d", b), "memory")
		if err := os.MkdirAll(botDir, 0o755); err != nil {
			tb.Fatalf("mkdir bot dir: %v", err)
		}
		for f := 0; f < filesPerBot; f++ {
			p := filepath.Join(botDir, fmt.Sprintf("note-%03d.md", f))
			if err := os.WriteFile(p, []byte(fmt.Sprintf("# Bot %d Note %d\ncontent line\n", b, f)), 0o644); err != nil {
				tb.Fatalf("write note: %v", err)
			}
		}
		// Excluded _shared subdir inside a bot workspace (ShouldSyncPath rejects it).
		sharedDir := filepath.Join(root, "workspaces", fmt.Sprintf("bot-%02d", b), "_shared")
		if err := os.MkdirAll(sharedDir, 0o755); err != nil {
			tb.Fatalf("mkdir _shared: %v", err)
		}
		for f := 0; f < 25; f++ {
			_ = os.WriteFile(filepath.Join(sharedDir, fmt.Sprintf("shared-%02d.md", f)), []byte("shared"), 0o644)
		}
	}
	mediaDir := filepath.Join(root, filepath.FromSlash(config.DefaultMediaRelDir), "2026-12")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		tb.Fatalf("mkdir media dir: %v", err)
	}
	for i := 0; i < numMedia; i++ {
		p := filepath.Join(mediaDir, fmt.Sprintf("img-%03d.bin", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("media-payload-%03d", i)), 0o644); err != nil {
			tb.Fatalf("write media: %v", err)
		}
	}

	// Seed initial sync_files table + tombstones.
	if _, err := BuildManifestWithStore(root, "host-a", store, true); err != nil {
		tb.Fatalf("seed manifest: %v", err)
	}
	if numTombstones > 0 {
		tombstones := make([]state.SyncFileRecord, 0, numTombstones)
		now := time.Now().UTC().Format(time.RFC3339)
		for i := 0; i < numTombstones; i++ {
			tombstones = append(tombstones, state.SyncFileRecord{
				Path:      fmt.Sprintf("workspaces/bot-00/memory/deleted-%03d.md", i),
				Deleted:   true,
				MTimeUnix: time.Now().Unix(),
				VCJSON:    `{"host-a":2}`,
				UpdatedBy: "host-a",
				UpdatedAt: now,
			})
		}
		if err := store.UpsertSyncFilesBatch(tombstones); err != nil {
			tb.Fatalf("seed tombstones: %v", err)
		}
	}
	cfg := &config.HubConfig{ProjectRoot: root}
	svc := NewWithStore(cfg, store)
	return root, store, svc
}

func BenchmarkR7BuildManifestWithStoreCold(b *testing.B) {
	root, store, _ := setupR7SyncManifestEnv(b, 8, 60, 200, 250)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := BuildManifestWithStore(root, "host-a", store, true)
		if err != nil {
			b.Fatalf("BuildManifestWithStore: %v", err)
		}
		if len(m.Files) < 680 {
			b.Fatalf("unexpected file count: %d", len(m.Files))
		}
	}
}

func BenchmarkR7BuildManifestSnapshotCoalescedIdle90s(b *testing.B) {
	root, store, svc := setupR7SyncManifestEnv(b, 8, 60, 200, 250)
	// Populate cache once.
	if _, err := svc.BuildManifestSnapshotCoalesced(root, store, true); err != nil {
		b.Fatalf("warm manifest: %v", err)
	}
	key := manifestCacheKey{projectRoot: root, includeMedia: true}
	freshTTL, staleTTL := svc.manifestTTLsLocked()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Simulate a 90s idle gap since the snapshot was built.
		builtAt := time.Now().Add(-90 * time.Second)
		svc.manifestMu.Lock()
		if ent, ok := svc.manifestCache[key]; ok {
			ent.expiresAt = builtAt.Add(freshTTL)
			if staleTTL > 0 {
				ent.staleUntil = builtAt.Add(freshTTL + staleTTL)
			}
			svc.manifestCache[key] = ent
		}
		svc.manifestMu.Unlock()

		snap, err := svc.BuildManifestSnapshotCoalesced(root, store, true)
		if err != nil || snap == nil {
			b.Fatalf("BuildManifestSnapshotCoalesced: %v", err)
		}
	}
}

func TestR7BuildManifestWithStoreParallelWalkAndSymlinkSafety(t *testing.T) {
	root, store, _ := setupR7SyncManifestEnv(t, 4, 10, 10, 5)

	// Replace one tracked file with a symlink -> must NOT emit a false tombstone.
	targetFile := filepath.Join(root, "workspaces", "bot-00", "memory", "note-000.md")
	otherFile := filepath.Join(root, "workspaces", "bot-00", "memory", "note-001.md")
	if err := os.Remove(targetFile); err != nil {
		t.Fatalf("remove target: %v", err)
	}
	if err := os.Symlink(otherFile, targetFile); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	m, err := BuildManifestWithStore(root, "host-a", store, true)
	if err != nil {
		t.Fatalf("BuildManifestWithStore: %v", err)
	}
	for _, f := range m.Files {
		if f.Path == "workspaces/bot-00/memory/note-000.md" {
			t.Fatalf("expected symlinked path to be skipped without tombstone, got entry: %+v", f)
		}
	}
}
