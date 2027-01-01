package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestBuildManifestWithStoreReusesCachedSHA256(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	rel := "workspaces/alpha/notes.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	tbMust(t, os.WriteFile(abs, []byte("hello world"), 0o644))
	oldTime := time.Now().Add(-5 * time.Second)
	tbMust(t, os.Chtimes(abs, oldTime, oldTime))
	fi, m1 := tbVal(os.Stat(abs))(t), tbVal(BuildManifestWithStore(root, "host-a", st, false))(t)
	tbLazyF(t, len(m1.Files) != 1 || m1.Files[0].SHA256 == "", "unexpected manifest1: %+v", func() []any { return []any{m1.Files} })
	origSHA, sentinelSHA := m1.Files[0].SHA256, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tbMust(t, st.UpsertSyncFile(state.SyncFileRecord{Path: rel, SHA256: sentinelSHA, Size: fi.Size(), MTimeUnix: fi.ModTime().Unix(), Deleted: false, VCJSON: `{"host-a":1}`, UpdatedBy: "host-a", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}))
	if m2 := tbVal(BuildManifestWithStore(root, "host-a", st, false))(t); len(m2.Files) != 1 || m2.Files[0].SHA256 != sentinelSHA {
		t.Fatalf("expected cached SHA256 reuse when size+mtime match, got %+v", m2.Files)
	}
	tbMust(t, os.WriteFile(abs, []byte("hello world updated!"), 0o644))
	if m3 := tbVal(BuildManifestWithStore(root, "host-a", st, false))(t); len(m3.Files) != 1 || m3.Files[0].SHA256 == sentinelSHA || m3.Files[0].SHA256 == origSHA {
		t.Fatalf("expected recomputed SHA256 after content change, got %+v", m3.Files)
	}
}

func TestBuildManifestWithStoreDoesNotTrustRacySecondRecord(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	rel := "workspaces/alpha/live.mp3"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))

	// Simulate a file overwritten in the same second with the exact same size
	// after sync_files recorded the earlier hash during that same second, and
	// then scanned again >2s later when mtime < now-1s.
	payload := []byte("second-version!")
	tbMust(t, os.WriteFile(abs, payload, 0o644))
	oldTime := time.Now().Add(-5 * time.Second).Truncate(time.Second)
	tbMust(t, os.Chtimes(abs, oldTime, oldTime))
	wantSum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(wantSum[:])

	staleSHA := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	tbMust(t, st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    staleSHA,
		Size:      int64(len(payload)),
		MTimeUnix: oldTime.Unix(),
		Deleted:   false,
		VCJSON:    `{"host-a":1}`,
		UpdatedBy: "host-a",
		UpdatedAt: oldTime.UTC().Format(time.RFC3339),
	}))

	m := tbVal(BuildManifestWithStore(root, "host-a", st, false))(t)
	if len(m.Files) != 1 || m.Files[0].SHA256 != wantSHA {
		t.Fatalf("expected racy-second record to be re-hashed: got %+v want %s", m.Files, wantSHA)
	}

	// OpenSyncedFileWithStore must also refuse the racy-second record.
	tbMust(t, st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    staleSHA,
		Size:      int64(len(payload)),
		MTimeUnix: oldTime.Unix(),
		Deleted:   false,
		VCJSON:    `{"host-a":2}`,
		UpdatedBy: "host-a",
		UpdatedAt: oldTime.UTC().Format(time.RFC3339),
	}))
	rc, entry, err := OpenSyncedFileWithStore(root, rel, st)
	tbMust(t, err)
	_ = rc.Close()
	if entry.SHA256 != wantSHA {
		t.Fatalf("OpenSyncedFileWithStore trusted racy-second record: got %s want %s", entry.SHA256, wantSHA)
	}
}

func TestBuildManifestSkipsPythonCacheAndVenvDirs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	keep := filepath.Join(root, "workspaces", "bot", "app.py")
	tbMust(t, os.MkdirAll(filepath.Dir(keep), 0o755))
	tbMust(t, os.WriteFile(keep, []byte("print('ok')"), 0o644))
	for _, skipDir := range []string{".venv", "venv", "__pycache__", ".mypy_cache", ".pytest_cache"} {
		p := filepath.Join(root, "workspaces", "bot", skipDir, "nested", "ignored.txt")
		tbMust(t, os.MkdirAll(filepath.Dir(p), 0o755))
		tbMust(t, os.WriteFile(p, []byte("ignore me"), 0o644))
	}
	m := tbVal(BuildManifest(root, "host-a", false))(t)
	if len(m.Files) != 1 || m.Files[0].Path != "workspaces/bot/app.py" {
		t.Fatalf("expected only app.py, got %+v", m.Files)
	}
}

func TestOpenSyncedFileWithStoreReusesCachedSHA256AndStreams(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()

	// Large (>1 MiB) file tests streaming path and store SHA256 cache reuse.
	rel := "workspaces/echo/clip.flv"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	largePayload := bytes.Repeat([]byte("FLV-DATA-0123456789"), 70000) // ~1.33 MB
	tbMust(t, os.WriteFile(abs, largePayload, 0o644))
	oldTime := time.Now().Add(-5 * time.Second)
	tbMust(t, os.Chtimes(abs, oldTime, oldTime))
	wantSum := sha256.Sum256(largePayload)
	wantSHA := hex.EncodeToString(wantSum[:])

	// Uncached: streams hash and rewinds cleanly.
	rc1, entry1, err := OpenSyncedFileWithStore(root, rel, st)
	tbMust(t, err)
	got1, err := io.ReadAll(rc1)
	tbMust(t, rc1.Close())
	tbMust(t, err)
	if entry1.SHA256 != wantSHA || entry1.Size != int64(len(largePayload)) || !bytes.Equal(got1, largePayload) {
		t.Fatalf("uncached OpenSyncedFileWithStore mismatch: sha=%s size=%d bodyLen=%d", entry1.SHA256, entry1.Size, len(got1))
	}

	// Cached in store with sentinel SHA256: must reuse sentinel without re-hashing.
	fi := tbVal(os.Stat(abs))(t)
	sentinel := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tbMust(t, st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    sentinel,
		Size:      fi.Size(),
		MTimeUnix: fi.ModTime().Unix(),
		VCJSON:    `{"host-a":1}`,
		UpdatedBy: "host-a",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}))
	rc2, entry2, err := OpenSyncedFileWithStore(root, rel, st)
	tbMust(t, err)
	got2, err := io.ReadAll(rc2)
	tbMust(t, rc2.Close())
	tbMust(t, err)
	if entry2.SHA256 != sentinel || !bytes.Equal(got2, largePayload) {
		t.Fatalf("expected cached sentinel SHA256 reuse, got sha=%s bodyMatch=%v", entry2.SHA256, bytes.Equal(got2, largePayload))
	}
}

func TestApplyRemoteFileEntryVerified(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	payload := []byte("verified sync payload")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])

	entry := FileEntry{
		Path:        "workspaces/ops/verified.md",
		Size:        int64(len(payload)),
		ModTimeUnix: time.Now().Unix(),
		SHA256:      shaHex,
		VC:          VectorClock{"peer-1": 1},
		UpdatedBy:   "peer-1",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	applied, conflict, err := ApplyRemoteFileEntryVerified(root, "local-1", st, entry, payload, shaHex)
	tbMust(t, err)
	if !applied || conflict != "" {
		t.Fatalf("expected applied=true conflict='', got (%v, %q)", applied, conflict)
	}
	entry.SHA256 = "deadbeef"
	entry.VC = VectorClock{"peer-1": 2}
	if _, _, err := ApplyRemoteFileEntryVerified(root, "local-1", st, entry, payload, shaHex); err == nil {
		t.Fatalf("expected sha256 mismatch error")
	}
}

func TestBuildManifestCoalescedConcurrent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	abs := filepath.Join(root, "workspaces", "alpha", "doc.md")
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	tbMust(t, os.WriteFile(abs, []byte("concurrent manifest"), 0o644))
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)

	var wg sync.WaitGroup
	results := make([]*Manifest, 8)
	errs := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = svc.BuildManifestCoalesced(root, st, true)
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i] == nil || len(results[i].Files) != 1 {
			t.Fatalf("worker %d failed: err=%v m=%+v", i, errs[i], results[i])
		}
	}
}

func TestParseVectorClockFastPath(t *testing.T) {
	t.Parallel()
	cases := []string{
		"",
		"{}",
		`{"host-a":1}`,
		`{"junrongs-mac-mini-local-5c08":42,"macbook":7}`,
		` { "a" : 0 , "b-1_2" : 999999 } `,
		`{"escaped\"key":5}`,
		`not-json`,
	}
	for _, raw := range cases {
		got := ParseVectorClock(raw)
		want := make(VectorClock)
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &want)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseVectorClock(%q) = %#v, want %#v", raw, got, want)
		}
	}
}

func TestIsSyncerPrecompressedPath(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"a.flv", "b.pptx", "c.docx", "d.xlsx", "e.ts", "f.opus", "g.mp4", "h.png", "i.pdf"} {
		if !isSyncerPrecompressedPath(p) {
			t.Fatalf("expected %s to be precompressed", p)
		}
	}
	for _, p := range []string{"a.md", "b.json", "c.txt", "d.wav", "e.py"} {
		if isSyncerPrecompressedPath(p) {
			t.Fatalf("expected %s to be compressible", p)
		}
	}
}

func TestBuildManifestCoalescedMicroCacheAndInvalidation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	abs1 := filepath.Join(root, "workspaces", "alpha", "one.md")
	tbMust(t, os.MkdirAll(filepath.Dir(abs1), 0o755))
	tbMust(t, os.WriteFile(abs1, []byte("first"), 0o644))
	svc := NewWithStore(&config.HubConfig{ProjectRoot: root}, st)

	m1, err := svc.BuildManifestCoalesced(root, st, false)
	tbMust(t, err)
	if len(m1.Files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(m1.Files))
	}

	// Sequential call within micro-cache window returns cached snapshot pointer.
	m2, err := svc.BuildManifestCoalesced(root, st, false)
	tbMust(t, err)
	if m2 != m1 {
		t.Fatalf("expected second sequential call within TTL to reuse cached manifest")
	}

	// Add a file and invalidate cache -> next call must rebuild and see 2 files.
	abs2 := filepath.Join(root, "workspaces", "alpha", "two.md")
	tbMust(t, os.WriteFile(abs2, []byte("second"), 0o644))
	svc.InvalidateManifestCache()

	m3, err := svc.BuildManifestCoalesced(root, st, false)
	tbMust(t, err)
	if m3 == m1 || len(m3.Files) != 2 {
		t.Fatalf("expected invalidated manifest rebuild with 2 files, got samePtr=%v count=%d", m3 == m1, len(m3.Files))
	}

	// Derive media=0 from warm media=1 cache without extra media files.
	mediaFile := filepath.Join(root, config.DefaultMediaRelDir, "pic.png")
	tbMust(t, os.MkdirAll(filepath.Dir(mediaFile), 0o755))
	tbMust(t, os.WriteFile(mediaFile, []byte("png"), 0o644))
	svc.InvalidateManifestCache()
	mWithMedia, err := svc.BuildManifestCoalesced(root, st, true)
	tbMust(t, err)
	if len(mWithMedia.Files) != 3 {
		t.Fatalf("expected 3 files with media, got %d", len(mWithMedia.Files))
	}
	mNoMedia, err := svc.BuildManifestCoalesced(root, st, false)
	tbMust(t, err)
	if len(mNoMedia.Files) != 2 {
		t.Fatalf("expected 2 files derived without media, got %d", len(mNoMedia.Files))
	}
}

func TestFetchPeerManifestConditional304(t *testing.T) {
	t.Parallel()
	const etag = `W/"manifest-etag-v1"`
	var hits, notModHits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			notModHits++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Manifest{
			HostID: "peer-1",
			Files:  []FileEntry{{Path: "workspaces/alpha/a.md", SHA256: "abc", Size: 3}},
		})
	}))
	defer ts.Close()

	svc := New(&config.HubConfig{})
	m1, err := svc.fetchPeerManifest(context.Background(), ts.Client(), ts.URL, "tok", true)
	tbMust(t, err)
	if m1.HostID != "peer-1" || len(m1.Files) != 1 {
		t.Fatalf("unexpected m1: %+v", m1)
	}
	m2, err := svc.fetchPeerManifest(context.Background(), ts.Client(), ts.URL, "tok", true)
	tbMust(t, err)
	if m2.HostID != "peer-1" || len(m2.Files) != 1 {
		t.Fatalf("unexpected m2 from 304 cache: %+v", m2)
	}
	if hits != 2 || notModHits != 1 {
		t.Fatalf("expected 2 hits with 1 304 Not Modified, got hits=%d notModHits=%d", hits, notModHits)
	}
}
