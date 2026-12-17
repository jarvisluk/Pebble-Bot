package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func legacyManifestETag(m *Manifest) string {
	h := sha256.New()
	_, _ = io.WriteString(h, m.HostID)
	for _, f := range m.Files {
		_, _ = io.WriteString(h, "\x00")
		_, _ = io.WriteString(h, f.Path)
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, f.SHA256)
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, strconv.FormatInt(f.Size, 10))
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, strconv.FormatInt(f.ModTimeUnix, 10))
		if f.Deleted {
			_, _ = io.WriteString(h, "|D")
		}
		if len(f.VC) > 0 {
			b, _ := json.Marshal(f.VC)
			_, _ = io.WriteString(h, "|")
			_, _ = io.WriteString(h, string(b))
		}
	}
	sum := h.Sum(nil)
	return "W/\"" + hex.EncodeToString(sum[:16]) + "\""
}

func TestVectorClockMarshalJSONStringMatchesStdlib(t *testing.T) {
	t.Parallel()
	cases := []VectorClock{
		{},
		{"host-a": 1},
		{"host-b": 99, "host-a": 2},
		{"z": 1, "a": 2, "m": 3, "b": 4, "c": 5, "d": 6, "e": 7, "f": 8, "g": 9, "h": 10},
		{`host"quote`: 3, "plain": 1},
		{"host<angle>": 7},
	}
	for i, vc := range cases {
		got := vc.MarshalJSONString()
		wantBytes, err := json.Marshal(vc)
		if err != nil {
			t.Fatalf("case %d json.Marshal: %v", i, err)
		}
		if got != string(wantBytes) {
			t.Fatalf("case %d: got %q, want %q", i, got, string(wantBytes))
		}
	}
}

func TestComputeManifestETagMatchesLegacy(t *testing.T) {
	t.Parallel()
	m := &Manifest{
		HostID:      "mac-mini-1",
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Files: []FileEntry{
			{Path: "workspaces/a/doc.md", Size: 123, ModTimeUnix: 1700000000, SHA256: "deadbeef", VC: VectorClock{"mac-mini-1": 4}},
			{Path: "workspaces/b/removed.txt", Size: 0, ModTimeUnix: 1700000005, Deleted: true, VC: VectorClock{"mac-mini-1": 2, "macbook": 5}},
			{Path: "state/media/pic.png", Size: 4096, ModTimeUnix: 1700000010, SHA256: "cafebabe", VC: VectorClock{`weird"host`: 1, "a": 2}},
		},
	}
	got := ComputeManifestETag(m)
	want := legacyManifestETag(m)
	if got != want {
		t.Fatalf("ComputeManifestETag = %q, want %q", got, want)
	}
	// GeneratedAt must not affect ETag.
	m2 := *m
	m2.GeneratedAt = time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if ComputeManifestETag(&m2) != got {
		t.Fatalf("ETag changed when only GeneratedAt changed")
	}
}

func TestShouldSyncPathParity(t *testing.T) {
	t.Parallel()
	allowed := []string{
		"workspaces/alpha/notes.md",
		"workspaces/_shared/guide.md",
		"state/media/photo.png",
		"workspaces/alpha/sub/file.txt",
		`workspaces\alpha\win.md`,
	}
	for _, p := range allowed {
		if !ShouldSyncPath(p) {
			t.Fatalf("expected ShouldSyncPath(%q) = true", p)
		}
	}
	blocked := []string{
		"",
		"/workspaces/alpha/a.md",
		"../workspaces/alpha/a.md",
		"workspaces",
		"state/media",
		"state/hub.db",
		"state/hub.db-wal",
		"state/tailcat-identity.json",
		"workspaces/alpha/.git/HEAD",
		"workspaces/alpha/node_modules/pkg/index.js",
		"workspaces/alpha/.env",
		"workspaces/alpha/.env.local",
		"workspaces/alpha/.pebble/state.json",
		"workspaces/alpha/_shared/link.md",
		"workspaces/alpha/CLAUDE.md",
		"workspaces/alpha/opencode.json",
		"workspaces/alpha/foo.conflict-peer.md",
		"workspaces/alpha/.agents/mcp_config.json",
		"workspaces/alpha/.pi/mcp.json",
		"workspaces/alpha/data.db",
		"workspaces/alpha/cache.pyc",
	}
	for _, p := range blocked {
		if ShouldSyncPath(p) {
			t.Fatalf("expected ShouldSyncPath(%q) = false", p)
		}
	}
}

func TestManifestSnapshotStaleWhileRevalidateAndInvalidation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()

	abs1 := filepath.Join(root, "workspaces", "alpha", "one.md")
	tbMust(t, os.MkdirAll(filepath.Dir(abs1), 0o755))
	tbMust(t, os.WriteFile(abs1, []byte("one"), 0o644))

	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)
	svc.manifestMu.Lock()
	svc.manifestCacheTTL = 20 * time.Millisecond
	svc.manifestStaleTTL = 2 * time.Second
	svc.manifestMu.Unlock()

	snap1, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	tbMust(t, err)
	if len(snap1.Manifest.Files) != 1 || snap1.ETag == "" {
		t.Fatalf("unexpected snap1: %+v", snap1)
	}
	raw1, err := snap1.JSONBytes()
	tbMust(t, err)
	if len(raw1) == 0 {
		t.Fatalf("expected non-empty JSONBytes")
	}

	// Write a second file directly without calling InvalidateManifestCache,
	// then wait past fresh TTL (still inside stale window).
	abs2 := filepath.Join(root, "workspaces", "alpha", "two.md")
	tbMust(t, os.WriteFile(abs2, []byte("two"), 0o644))
	time.Sleep(35 * time.Millisecond) // archcheck:allow — wait past fresh TTL to enter SWR window

	// SWR returns snap1 immediately and refreshes asynchronously in background.
	snapStale, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	tbMust(t, err)
	if snapStale != snap1 {
		t.Fatalf("expected immediate stale snapshot pointer during SWR window")
	}

	// Wait for background SWR refresh to publish the updated 2-file snapshot.
	deadline := time.Now().Add(3 * time.Second)
	var refreshed *ManifestSnapshot
	for time.Now().Before(deadline) {
		cur, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
		tbMust(t, err)
		if len(cur.Manifest.Files) == 2 {
			refreshed = cur
			break
		}
		time.Sleep(10 * time.Millisecond) // archcheck:allow — bounded polling interval
	}
	if refreshed == nil {
		t.Fatalf("expected background SWR refresh to pick up second file")
	}
	if refreshed.ETag == snap1.ETag {
		t.Fatalf("expected new ETag after file addition")
	}

	// Immediate invalidation must bypass cache synchronously.
	abs3 := filepath.Join(root, "workspaces", "alpha", "three.md")
	tbMust(t, os.WriteFile(abs3, []byte("three"), 0o644))
	svc.InvalidateManifestCache()
	snap3, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	tbMust(t, err)
	if len(snap3.Manifest.Files) != 3 {
		t.Fatalf("expected 3 files immediately after InvalidateManifestCache, got %d", len(snap3.Manifest.Files))
	}
}

func TestOpenSyncedFileUsesInMemoryHashCache(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()

	rel := "workspaces/alpha/payload.txt"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	content := bytes.Repeat([]byte("sync-hotpath-"), 200)
	tbMust(t, os.WriteFile(abs, content, 0o644))

	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)
	// Seed cache via manifest build.
	_, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	tbMust(t, err)

	// Open with store == nil must still hit the in-memory hash cache and return the exact SHA256.
	rc, entry, err := svc.OpenSyncedFile(root, rel, nil)
	tbMust(t, err)
	gotBytes, err := io.ReadAll(rc)
	tbMust(t, rc.Close())
	tbMust(t, err)
	wantSum := sha256.Sum256(content)
	wantSHA := hex.EncodeToString(wantSum[:])
	if entry.SHA256 != wantSHA || !bytes.Equal(gotBytes, content) {
		t.Fatalf("OpenSyncedFile mismatch: sha=%q want=%q len=%d", entry.SHA256, wantSHA, len(gotBytes))
	}
}

func TestFetchPeerPortableConditional304(t *testing.T) {
	t.Parallel()
	const etag = `W/"portable-ch-v1"`
	var hits, notMod atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			notMod.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(config.PortableBundle{
			SourceHost:  "peer-1",
			ContentHash: "portable-ch-v1",
			Bots:        []config.PortableBotConfig{{ID: "alpha", Name: "Alpha"}},
		})
	}))
	defer ts.Close()

	svc := New(&config.HubConfig{})
	b1, nm1, err := svc.fetchPeerPortable(context.Background(), ts.Client(), ts.URL, "tok")
	tbMust(t, err)
	if nm1 || len(b1.Bots) != 1 {
		t.Fatalf("unexpected first fetch: nm=%v bots=%d", nm1, len(b1.Bots))
	}
	b2, nm2, err := svc.fetchPeerPortable(context.Background(), ts.Client(), ts.URL, "tok")
	tbMust(t, err)
	if !nm2 || len(b2.Bots) != 1 {
		t.Fatalf("unexpected second fetch: nm=%v bots=%d", nm2, len(b2.Bots))
	}
	if hits.Load() != 2 || notMod.Load() != 1 {
		t.Fatalf("expected 2 hits / 1 304, got hits=%d 304=%d", hits.Load(), notMod.Load())
	}
}

func TestManifestSnapshotGzipBytesValid(t *testing.T) {
	t.Parallel()
	files := make([]FileEntry, 0, 100)
	for i := 0; i < 100; i++ {
		files = append(files, FileEntry{
			Path:        fmt.Sprintf("workspaces/bot-1/file-%03d.md", i),
			Size:        1024,
			ModTimeUnix: 1700000000 + int64(i),
			SHA256:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			VC:          VectorClock{"host-a": uint64(i + 1)},
		})
	}
	snap := NewManifestSnapshot(&Manifest{HostID: "host-a", GeneratedAt: time.Now().UTC().Format(time.RFC3339), Files: files})
	raw, err := snap.JSONBytes()
	tbMust(t, err)
	gz, ok := snap.GzipJSONBytes()
	if !ok || len(gz) == 0 || len(gz) >= len(raw) {
		t.Fatalf("expected compressed gzip bytes smaller than raw: ok=%v gz=%d raw=%d", ok, len(gz), len(raw))
	}
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	tbMust(t, err)
	decoded, err := io.ReadAll(gr)
	tbMust(t, gr.Close())
	tbMust(t, err)
	if !bytes.Equal(decoded, raw) {
		t.Fatalf("gzip roundtrip mismatch")
	}
}

func seedBenchWorkspace(b *testing.B, fileCount int) (string, *state.Store, *Syncer) {
	b.Helper()
	root := b.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	payload := bytes.Repeat([]byte("pebble-sync-bench-line\n"), 64)
	for i := 0; i < fileCount; i++ {
		dir := filepath.Join(root, "workspaces", fmt.Sprintf("bot-%d", i%5), fmt.Sprintf("sub-%d", i%10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatalf("MkdirAll: %v", err)
		}
		p := filepath.Join(dir, fmt.Sprintf("file-%04d.md", i))
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			b.Fatalf("WriteFile: %v", err)
		}
	}
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)
	// Warm SQLite sync_files table once so both cold and warm benchmarks compare steady-state.
	if _, err := BuildManifestWithStore(root, svc.HostID(), st, true); err != nil {
		b.Fatalf("warm BuildManifestWithStore: %v", err)
	}
	return root, st, svc
}

func BenchmarkSyncManifestCold_500Files(b *testing.B) {
	root, st, svc := seedBenchWorkspace(b, 500)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := BuildManifestWithStore(root, svc.HostID(), st, true)
		if err != nil {
			b.Fatal(err)
		}
		_ = legacyManifestETag(m)
		if _, err := json.Marshal(m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncManifestSnapshotWarm_500Files(b *testing.B) {
	root, st, svc := seedBenchWorkspace(b, 500)
	snap, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	if err != nil {
		b.Fatal(err)
	}
	_, _ = snap.JSONBytes()
	_, _ = snap.GzipJSONBytes()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
		if err != nil {
			b.Fatal(err)
		}
		_ = s.ETag
		if _, err := s.JSONBytes(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSyncManifestSnapshotWarmParallel_500Files(b *testing.B) {
	root, st, svc := seedBenchWorkspace(b, 500)
	snap, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	if err != nil {
		b.Fatal(err)
	}
	_, _ = snap.JSONBytes()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			s, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
			if err != nil {
				b.Error(err)
				return
			}
			if s.ETag == "" {
				b.Error("empty etag")
				return
			}
		}
	})
}

func BenchmarkSyncManifestETag_500Files(b *testing.B) {
	root, st, svc := seedBenchWorkspace(b, 500)
	m, err := BuildManifestWithStore(root, svc.HostID(), st, true)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Legacy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = legacyManifestETag(m)
		}
	})
	b.Run("Optimized", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = ComputeManifestETag(m)
		}
	})
}

func BenchmarkSyncShouldSyncPath(b *testing.B) {
	paths := []string{
		"workspaces/alpha/notes.md",
		"workspaces/alpha/sub/dir/report.txt",
		"state/media/img_1234.png",
		"workspaces/alpha/node_modules/pkg/index.js",
		"state/hub.db",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ShouldSyncPath(paths[i%len(paths)])
	}
}

func BenchmarkSyncOpenSyncedFile(b *testing.B) {
	root, st, svc := seedBenchWorkspace(b, 20)
	_, err := svc.BuildManifestSnapshotCoalesced(root, st, true)
	if err != nil {
		b.Fatal(err)
	}
	rel := "workspaces/bot-0/sub-0/file-0000.md"
	b.Run("StoreLookup", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rc, _, err := OpenSyncedFileWithStore(root, rel, st)
			if err != nil {
				b.Fatal(err)
			}
			_ = rc.Close()
		}
	})
	b.Run("InMemoryHashCache", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rc, _, err := svc.OpenSyncedFile(root, rel, st)
			if err != nil {
				b.Fatal(err)
			}
			_ = rc.Close()
		}
	})
	var _ sync.Mutex
}
