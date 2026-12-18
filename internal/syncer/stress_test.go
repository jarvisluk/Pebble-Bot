package syncer_test

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stressPeer struct {
	id    string
	root  string
	cfg   *config.HubConfig
	store *state.Store
	svc   *syncer.Syncer
	srv   *httptest.Server
}

func newStressPeer(t *testing.T, id string) *stressPeer {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "workspaces", "echo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "workspaces", "_shared"), 0o755); err != nil {
		t.Fatalf("mkdir shared: %v", err)
	}
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore(%s): %v", id, err)
	}
	_ = st.SetMeta("host_id", id)
	cfg := &config.HubConfig{
		ProjectRoot:    root,
		SharedDir:      filepath.Join(root, "workspaces", "_shared"),
		StateFile:      filepath.Join(root, "state", "hub.db"),
		DefaultHarness: "opencode",
		Bots: []config.BotConfig{
			{ID: "echo", Name: "Echo", Workspace: ws, Harness: "opencode"},
		},
	}
	svc := syncer.NewWithStore(cfg, st)
	p := &stressPeer{id: id, root: root, cfg: cfg, store: st, svc: svc}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(cfg, svc.HostID()))
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		var b config.PortableBundle
		_ = json.NewDecoder(r.Body).Decode(&b)
		changed, _, _, _ := config.ApplyPortable(cfg, b)
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, r *http.Request) {
		inc := r.URL.Query().Get("media") == "1"
		m, err := syncer.BuildManifestWithStore(root, svc.HostID(), st, inc)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		rc, entry, err := svc.OpenSyncedFile(root, r.URL.Query().Get("path"), st)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(entry.Size, 10))
		w.Header().Set("X-Sync-SHA256", entry.SHA256)
		_, _ = io.Copy(w, io.LimitReader(rc, entry.Size))
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Query().Get("path")
		if !syncer.ShouldSyncPath(rel) {
			http.Error(w, "path is not syncable", http.StatusBadRequest)
			return
		}
		deleted := r.URL.Query().Get("deleted") == "1"
		var data []byte
		var actualSHA string
		if !deleted {
			var rErr error
			data, rErr = io.ReadAll(r.Body)
			if rErr != nil {
				http.Error(w, rErr.Error(), http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256(data)
			actualSHA = hex.EncodeToString(sum[:])
			if want := strings.TrimSpace(r.URL.Query().Get("sha256")); want != "" && !strings.EqualFold(want, actualSHA) {
				http.Error(w, "sha256 mismatch", http.StatusBadRequest)
				return
			}
		}
		mtimeSec, _ := strconv.ParseInt(r.URL.Query().Get("mtime"), 10, 64)
		entry := syncer.FileEntry{
			Path:        rel,
			Size:        int64(len(data)),
			ModTimeUnix: mtimeSec,
			SHA256:      actualSHA,
			Deleted:     deleted,
			VC:          syncer.ParseVectorClock(r.URL.Query().Get("vc")),
			UpdatedBy:   r.URL.Query().Get("host"),
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		applied, conflict, err := svc.ApplyRemoteFileEntryVerified(root, st, entry, data, actualSHA)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if applied || conflict != "" {
			svc.InvalidateManifestCache()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": rel, "conflictPath": conflict})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(state.SyncDelta{})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": 0, "routineRunsInserted": 0})
	})

	p.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		p.srv.Close()
		_ = p.store.Close()
	})
	return p
}

func (p *stressPeer) writeFile(t *testing.T, rel string, content []byte) {
	t.Helper()
	abs := filepath.Join(p.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(abs, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func (p *stressPeer) readFile(rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(p.root, filepath.FromSlash(rel)))
}

// TestStressSamePathOverwriteStorm3Peers runs 3 simulated peers rapidly overwriting
// the exact same file 50x concurrently while syncing bidirectionally under -race.
// Verifies:
//   - no duplicate unresolved conflict rows per (path, conflict_path)
//   - no SQLite lock errors or panics
//   - main file on every peer is always valid JSON (never truncated/corrupt)
//   - all 3 peers converge cleanly after the storm settles
func TestStressSamePathOverwriteStorm3Peers(t *testing.T) {
	t.Parallel()
	peers := []*stressPeer{
		newStressPeer(t, "peer-alpha"),
		newStressPeer(t, "peer-beta"),
		newStressPeer(t, "peer-gamma"),
	}
	const targetRel = "workspaces/echo/shared_state.json"
	for i, p := range peers {
		payload := fmt.Sprintf(`{"peer":%q,"seq":0,"init":%d}`, p.id, i)
		p.writeFile(t, targetRel, []byte(payload))
		if _, err := syncer.BuildManifestWithStore(p.root, p.id, p.store, true); err != nil {
			t.Fatalf("init manifest %s: %v", p.id, err)
		}
	}

	ctx := context.Background()
	stormRounds := 50
	if testing.Short() {
		stormRounds = 15
	}
	var (
		wg       sync.WaitGroup
		syncErrs atomic.Int64
	)

	// 3 peers concurrently overwrite targetRel AND push/pull to each other.
	for idx, p := range peers {
		wg.Add(1)
		go func(peerIdx int, self *stressPeer) {
			defer wg.Done()
			for seq := 1; seq <= stormRounds; seq++ {
				payload := fmt.Sprintf(`{"peer":%q,"seq":%d,"pad":"%s"}`, self.id, seq, strings.Repeat("x", 64+seq))
				abs := filepath.Join(self.root, filepath.FromSlash(targetRel))
				// Atomic write to simulate realistic app updates.
				tmp := abs + fmt.Sprintf(".tmp-%d-%d", peerIdx, seq)
				if err := os.WriteFile(tmp, []byte(payload), 0o644); err == nil {
					_ = os.Rename(tmp, abs)
				}
				// Sync against the next peer in the ring on every 3rd write.
				if seq%3 == 0 {
					target := peers[(peerIdx+1)%len(peers)]
					if _, err := self.svc.SyncWithPeer(ctx, target.srv.Client(), target.srv.URL, "", "both"); err != nil {
						// Transient SHA mismatch during concurrent local overwrite is acceptable,
						// but SQLite lock errors are NOT.
						if strings.Contains(strings.ToLower(err.Error()), "locked") || strings.Contains(strings.ToLower(err.Error()), "busy") {
							syncErrs.Add(1)
							t.Errorf("SQLite lock error during storm on %s: %v", self.id, err)
						}
					}
				}
			}
		}(idx, p)
	}
	wg.Wait()

	if syncErrs.Load() > 0 {
		t.Fatalf("detected %d SQLite lock errors during 3-peer storm", syncErrs.Load())
	}

	// Settle: run 2 full convergence rounds across all 3 peers.
	for round := 0; round < 2; round++ {
		for i := 0; i < len(peers); i++ {
			next := peers[(i+1)%len(peers)]
			if _, err := peers[i].svc.SyncWithPeer(ctx, next.srv.Client(), next.srv.URL, "", "both"); err != nil {
				t.Fatalf("settle round %d (%s -> %s): %v", round, peers[i].id, next.id, err)
			}
		}
	}

	// Verify convergence, JSON validity, and zero duplicate unresolved conflicts per (path, conflict_path).
	var convergedBytes []byte
	for i, p := range peers {
		raw, err := p.readFile(targetRel)
		if err != nil {
			t.Fatalf("peer %s missing %s: %v", p.id, targetRel, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("peer %s has corrupt/truncated JSON in %s: %v (raw=%q)", p.id, targetRel, err, string(raw))
		}
		if i == 0 {
			convergedBytes = raw
		} else if !bytes.Equal(raw, convergedBytes) {
			t.Fatalf("peers did not converge on %s: %s=%q vs %s=%q", targetRel, peers[0].id, string(convergedBytes), p.id, string(raw))
		}

		unresolved, err := p.store.ListSyncConflicts(false)
		if err != nil {
			t.Fatalf("peer %s ListSyncConflicts: %v", p.id, err)
		}
		seen := make(map[string]int)
		for _, c := range unresolved {
			key := c.Path + "|" + c.ConflictPath
			seen[key]++
			if seen[key] > 1 {
				t.Fatalf("peer %s accumulated duplicate unresolved conflict rows for %s (count=%d)", p.id, key, seen[key])
			}
		}
	}
}

// TestStressVolatileAndLiveMediaChurn hammers volatile temp/lock/swap/SQLite/session
// files and live .mp3 chunk updates while continuously building manifests and syncing.
// Verifies:
//   - zero volatile files ever appear in manifests or sync to peers
//   - zero spurious conflict rows are generated
//   - rapid .mp3 atomic chunk updates never leave truncated/corrupt files on the peer
func TestStressVolatileAndLiveMediaChurn(t *testing.T) {
	t.Parallel()
	peerA := newStressPeer(t, "peer-a")
	peerB := newStressPeer(t, "peer-b")

	volatileNames := []string{
		"workspaces/echo/job.tmp",
		"workspaces/echo/run.lock",
		"workspaces/echo/notes.md.swp",
		"workspaces/echo/notes.md.swo",
		"workspaces/echo/audio.mp3.part",
		"workspaces/echo/tg.session",
		"workspaces/echo/tg.session-wal",
		"workspaces/echo/tg.session-shm",
		"workspaces/echo/tg.session-journal",
		"workspaces/echo/cache.db",
		"workspaces/echo/cache.db-wal",
		"workspaces/echo/cache.db-shm",
		"workspaces/echo/cache.db-journal",
		"workspaces/echo/local.sqlite",
		"workspaces/echo/local.sqlite-wal",
		"workspaces/echo/local.sqlite-shm",
		"workspaces/echo/local.sqlite-journal",
		"workspaces/echo/local.sqlite3",
		"workspaces/echo/local.sqlite3-wal",
		"workspaces/echo/.sync-987654321",
	}

	for _, rel := range volatileNames {
		if syncer.ShouldSyncPath(rel) {
			t.Errorf("ShouldSyncPath(%q) = true, want false for volatile file", rel)
		}
	}

	// Seed a real baseline file so sync does real work.
	peerA.writeFile(t, "workspaces/echo/readme.md", []byte("stable content"))

	ctx := context.Background()
	var stop atomic.Bool
	var churnWG sync.WaitGroup
	defer func() {
		stop.Store(true)
		churnWG.Wait()
	}()

	// Goroutine 1: rapid create/write/rename/delete of volatile files.
	churnWG.Add(1)
	go func() {
		defer churnWG.Done()
		for iter := 0; !stop.Load() && iter < 200; iter++ {
			for _, rel := range volatileNames {
				abs := filepath.Join(peerA.root, filepath.FromSlash(rel))
				_ = os.WriteFile(abs, []byte(fmt.Sprintf("volatile-%d", iter)), 0o644)
				if iter%2 == 0 {
					_ = os.Remove(abs)
				}
			}
		}
	}()

	// Goroutine 2: rapid live .mp3 chunk updates via atomic .part -> .mp3 rename.
	const mp3Rel = "workspaces/echo/live_stream.mp3"
	const mp3Header = "ID3\x03\x00\x00\x00\x00\x00\x00"
	churnWG.Add(1)
	go func() {
		defer churnWG.Done()
		mp3Abs := filepath.Join(peerA.root, filepath.FromSlash(mp3Rel))
		for chunk := 1; !stop.Load() && chunk <= 60; chunk++ {
			partAbs := mp3Abs + ".part"
			payload := append([]byte(mp3Header), bytes.Repeat([]byte{byte(chunk)}, 4096*chunk%32768+512)...)
			if err := os.WriteFile(partAbs, payload, 0o644); err == nil {
				_ = os.Rename(partAbs, mp3Abs)
			}
			// archcheck:allow intentional churn pacing to overlap with concurrent pulls
			time.Sleep(2 * time.Millisecond)
		}
	}()

	// Concurrently pull from peerA to peerB 15 times during the churn.
	for i := 0; i < 15; i++ {
		_, _ = peerB.svc.PullFromPeer(ctx, peerA.srv.Client(), peerA.srv.URL, "")
		m, err := syncer.BuildManifestWithStore(peerA.root, peerA.id, peerA.store, true)
		if err != nil {
			t.Fatalf("BuildManifestWithStore during churn: %v", err)
		}
		for _, f := range m.Files {
			for _, v := range volatileNames {
				if f.Path == v {
					t.Fatalf("volatile file %q leaked into manifest!", v)
				}
			}
		}
	}

	stop.Store(true)
	churnWG.Wait()

	// Final clean pull after churn stops.
	if _, err := peerB.svc.PullFromPeer(ctx, peerA.srv.Client(), peerA.srv.URL, ""); err != nil {
		t.Fatalf("final PullFromPeer: %v", err)
	}

	// Verify zero volatile files exist on peerB.
	for _, rel := range volatileNames {
		if _, err := os.Lstat(filepath.Join(peerB.root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("volatile file %q synced to peerB (err=%v)", rel, err)
		}
	}
	// Verify zero spurious conflicts on both peers.
	for _, p := range []*stressPeer{peerA, peerB} {
		conflicts, err := p.store.ListSyncConflicts(true)
		if err != nil {
			t.Fatalf("ListSyncConflicts(%s): %v", p.id, err)
		}
		if len(conflicts) != 0 {
			t.Fatalf("expected 0 conflict rows during volatile/media churn on %s, got %+v", p.id, conflicts)
		}
	}
	// Verify live_stream.mp3 on peerB matches peerA and has valid header.
	gotA, errA := peerA.readFile(mp3Rel)
	gotB, errB := peerB.readFile(mp3Rel)
	if errA == nil {
		if errB != nil || !bytes.Equal(gotA, gotB) || !bytes.HasPrefix(gotB, []byte(mp3Header)) {
			t.Fatalf("mp3 mismatch after churn: errB=%v lenA=%d lenB=%d", errB, len(gotA), len(gotB))
		}
	}
}

// TestStressOfflineSplitBrainAndReconnectBurst simulates two peers diverging offline
// with concurrent edits, deletes, and renames, then bursting bidirectional sync on reconnect.
// Verifies deterministic convergence, zero silent data loss, and accurate conflict records.
func TestStressOfflineSplitBrainAndReconnectBurst(t *testing.T) {
	t.Parallel()
	peerA := newStressPeer(t, "peer-a")
	peerB := newStressPeer(t, "peer-b")
	ctx := context.Background()

	// Step 1: Converge initial 7 files on both peers.
	for i := 0; i < 7; i++ {
		rel := fmt.Sprintf("workspaces/echo/file%d.md", i)
		peerA.writeFile(t, rel, []byte(fmt.Sprintf("v0-file-%d", i)))
	}
	if _, err := peerB.svc.SyncWithPeer(ctx, peerA.srv.Client(), peerA.srv.URL, "", "both"); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	// Step 2: Offline split-brain mutations.
	// file0: both A and B edit (true concurrent conflict)
	peerA.writeFile(t, "workspaces/echo/file0.md", []byte("A-edited-file0"))
	peerB.writeFile(t, "workspaces/echo/file0.md", []byte("B-edited-file0-longer"))

	// file1, file2: only A edits
	peerA.writeFile(t, "workspaces/echo/file1.md", []byte("A-edited-file1"))
	peerA.writeFile(t, "workspaces/echo/file2.md", []byte("A-edited-file2"))

	// file3: A deletes, B edits (edit must win over delete -> zero silent data loss!)
	_ = os.Remove(filepath.Join(peerA.root, "workspaces", "echo", "file3.md"))
	peerB.writeFile(t, "workspaces/echo/file3.md", []byte("B-saved-file3-from-delete"))

	// file4: only A deletes (clean delete)
	_ = os.Remove(filepath.Join(peerA.root, "workspaces", "echo", "file4.md"))

	// file5: A renames file5.md -> file5_renamed.md; B edits file5.md
	_ = os.Rename(
		filepath.Join(peerA.root, "workspaces", "echo", "file5.md"),
		filepath.Join(peerA.root, "workspaces", "echo", "file5_renamed.md"),
	)
	peerB.writeFile(t, "workspaces/echo/file5.md", []byte("B-edited-file5-before-rename"))

	// file6: only B deletes (clean delete)
	_ = os.Remove(filepath.Join(peerB.root, "workspaces", "echo", "file6.md"))

	// New disjoint files
	peerA.writeFile(t, "workspaces/echo/only_a.md", []byte("created-on-A"))
	peerB.writeFile(t, "workspaces/echo/only_b.md", []byte("created-on-B"))

	// Step 3: Reconnect burst — both peers simultaneously trigger SyncWithPeer("both").
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = peerA.svc.SyncWithPeer(ctx, peerB.srv.Client(), peerB.srv.URL, "", "both")
	}()
	go func() {
		defer wg.Done()
		_, _ = peerB.svc.SyncWithPeer(ctx, peerA.srv.Client(), peerA.srv.URL, "", "both")
	}()
	wg.Wait()

	// Final settle round so both sides have identical converged state.
	if _, err := peerA.svc.SyncWithPeer(ctx, peerB.srv.Client(), peerB.srv.URL, "", "both"); err != nil {
		t.Fatalf("settle A->B: %v", err)
	}
	if _, err := peerB.svc.SyncWithPeer(ctx, peerA.srv.Client(), peerA.srv.URL, "", "both"); err != nil {
		t.Fatalf("settle B->A: %v", err)
	}

	// Verify convergence & zero silent data loss!
	assertSame := func(rel, want string) {
		t.Helper()
		a, errA := peerA.readFile(rel)
		b, errB := peerB.readFile(rel)
		if errA != nil || errB != nil {
			t.Fatalf("%s missing: errA=%v errB=%v", rel, errA, errB)
		}
		if string(a) != string(b) {
			t.Fatalf("%s diverged: A=%q B=%q", rel, string(a), string(b))
		}
		if want != "" && string(a) != want {
			t.Fatalf("%s = %q, want %q", rel, string(a), want)
		}
	}
	assertDeleted := func(rel string) {
		t.Helper()
		if _, err := peerA.readFile(rel); !os.IsNotExist(err) {
			t.Fatalf("expected %s deleted on A, got err=%v", rel, err)
		}
		if _, err := peerB.readFile(rel); !os.IsNotExist(err) {
			t.Fatalf("expected %s deleted on B, got err=%v", rel, err)
		}
	}

	assertSame("workspaces/echo/file1.md", "A-edited-file1")
	assertSame("workspaces/echo/file2.md", "A-edited-file2")
	assertSame("workspaces/echo/file3.md", "B-saved-file3-from-delete")
	assertDeleted("workspaces/echo/file4.md")
	assertSame("workspaces/echo/file5.md", "B-edited-file5-before-rename")
	assertSame("workspaces/echo/file5_renamed.md", "v0-file-5")
	assertDeleted("workspaces/echo/file6.md")
	assertSame("workspaces/echo/only_a.md", "created-on-A")
	assertSame("workspaces/echo/only_b.md", "created-on-B")

	// file0.md must converge on main path AND preserve the losing version in a conflict record.
	assertSame("workspaces/echo/file0.md", "")
	a0, _ := peerA.readFile("workspaces/echo/file0.md")
	if string(a0) != "A-edited-file0" && string(a0) != "B-edited-file0-longer" {
		t.Fatalf("unexpected file0.md content: %q", string(a0))
	}
	// At least one peer must have recorded the conflict and preserved the losing content on disk.
	var foundLoser bool
	for _, p := range []*stressPeer{peerA, peerB} {
		list, err := p.store.ListSyncConflicts(false)
		if err != nil {
			t.Fatalf("ListSyncConflicts(%s): %v", p.id, err)
		}
		for _, c := range list {
			if c.Path == "workspaces/echo/file0.md" {
				raw, rerr := p.readFile(c.ConflictPath)
				if rerr == nil && len(raw) > 0 && !bytes.Equal(raw, a0) {
					foundLoser = true
				}
			}
		}
	}
	if !foundLoser {
		t.Fatalf("losing version of conflicted file0.md was not preserved on either peer!")
	}
}

// TestStressGhostConflictAndDoubleResolve tests:
//   1. Conflict file deleted on disk before ResolveConflict is called (ghost conflict)
//   2. Concurrent double-resolve on the same conflict ID
//   3. Resolving an already-superseded conflict MUST NOT delete the newer conflict's file on disk
func TestStressGhostConflictAndDoubleResolve(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	mainRel := "workspaces/echo/notes.md"
	conflictRel := "workspaces/echo/notes.conflict-peer-b.md"
	mainAbs := filepath.Join(root, filepath.FromSlash(mainRel))
	conflictAbs := filepath.Join(root, filepath.FromSlash(conflictRel))
	if err := os.MkdirAll(filepath.Dir(mainAbs), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(mainAbs, []byte("local-winner"), 0o644); err != nil {
		t.Fatalf("write main: %v", err)
	}

	// 1. Ghost conflict: conflict file does NOT exist on disk.
	ghost1, err := st.RecordSyncConflict(state.SyncConflict{
		Path:         mainRel,
		LocalHost:    "host-a",
		RemoteHost:   "peer-b",
		WinnerSHA:    "gw1",
		ConflictSHA:  "gc1",
		ConflictPath: conflictRel,
	})
	if err != nil {
		t.Fatalf("record ghost1: %v", err)
	}
	// keep_conflict on missing file must return an error and NOT corrupt main or mark resolved.
	if _, err := syncer.ResolveConflict(root, "host-a", st, ghost1.ConflictID, "keep_conflict"); err == nil {
		t.Fatalf("expected error on keep_conflict when conflict file is missing on disk")
	}
	if got, _ := os.ReadFile(mainAbs); string(got) != "local-winner" {
		t.Fatalf("main file corrupted after failed ghost keep_conflict: %q", string(got))
	}
	if c, _, _ := st.GetSyncConflict(ghost1.ConflictID); c.Status != "unresolved" {
		t.Fatalf("ghost conflict should remain unresolved after failed keep_conflict, got %+v", c)
	}
	// keep_local on ghost conflict must succeed cleanly.
	if res, err := syncer.ResolveConflict(root, "host-a", st, ghost1.ConflictID, "keep_local"); err != nil || res.Status != "resolved" {
		t.Fatalf("keep_local on ghost conflict failed: res=%+v err=%v", res, err)
	}

	// 2. Superseded conflict guard: resolving superseded cf1 MUST NOT delete cf2's shared conflict file!
	if err := os.WriteFile(conflictAbs, []byte("newer-conflict-v2"), 0o644); err != nil {
		t.Fatalf("write conflict v2: %v", err)
	}
	cf1, err := st.RecordSyncConflict(state.SyncConflict{
		Path:         mainRel,
		LocalHost:    "host-a",
		RemoteHost:   "peer-b",
		WinnerSHA:    "sw1",
		ConflictSHA:  "sc1",
		ConflictPath: conflictRel,
	})
	if err != nil {
		t.Fatalf("record cf1: %v", err)
	}
	cf2, err := st.RecordSyncConflict(state.SyncConflict{
		Path:         mainRel,
		LocalHost:    "host-a",
		RemoteHost:   "peer-b",
		WinnerSHA:    "sw2",
		ConflictSHA:  "sc2",
		ConflictPath: conflictRel,
	})
	if err != nil {
		t.Fatalf("record cf2: %v", err)
	}
	// Stale UI tries to resolve superseded cf1 with keep_local:
	_, _ = syncer.ResolveConflict(root, "host-a", st, cf1.ConflictID, "keep_local")
	if got, err := os.ReadFile(conflictAbs); err != nil || string(got) != "newer-conflict-v2" {
		t.Fatalf("resolving superseded conflict cf1 deleted/corrupted active cf2's conflict file on disk! err=%v got=%q", err, string(got))
	}

	// 3. Concurrent double-resolve on active cf2 (12 goroutines racing with keep_conflict & keep_local).
	const racers = 12
	start := make(chan struct{})
	var (
		wg      sync.WaitGroup
		okCount atomic.Int64
	)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		act := "keep_conflict"
		if i%2 == 1 {
			act = "keep_local"
		}
		go func(action string) {
			defer wg.Done()
			<-start
			if _, rerr := syncer.ResolveConflict(root, "host-a", st, cf2.ConflictID, action); rerr == nil {
				okCount.Add(1)
			}
		}(act)
	}
	close(start)
	wg.Wait()

	finalCF, ok, err := st.GetSyncConflict(cf2.ConflictID)
	if err != nil || !ok || finalCF.Status != "resolved" {
		t.Fatalf("expected cf2 resolved, got %+v ok=%v err=%v", finalCF, ok, err)
	}
	finalMain, err := os.ReadFile(mainAbs)
	if err != nil {
		t.Fatalf("read main after concurrent resolve: %v", err)
	}
	if finalCF.Resolution == "keep_conflict" && string(finalMain) != "newer-conflict-v2" {
		t.Fatalf("DB says keep_conflict but main file has %q", string(finalMain))
	}
	if finalCF.Resolution == "keep_local" && string(finalMain) != "local-winner" {
		t.Fatalf("DB says keep_local but main file has %q", string(finalMain))
	}
}

// TestStressColdStartBootstrapAgentsMDCollision verifies that when a cold-started peer
// has an untouched default bootstrap AGENTS.md template (generated by EnsureWorkspace)
// and syncs with a peer holding a customized AGENTS.md, the customized file wins cleanly
// with zero spurious conflict files or conflict rows—even if the cold-start template has
// a newer mtime. Conversely, two genuinely customized AGENTS.md files still conflict.
func TestStressColdStartBootstrapAgentsMDCollision(t *testing.T) {
	t.Parallel()
	peerA := newStressPeer(t, "peer-a")
	peerB := newStressPeer(t, "peer-b")
	ctx := context.Background()

	const agentsRel = "workspaces/echo/AGENTS.md"
	customContent := "# Echo\n\nCustom production persona with specialized tools and strict rules.\n"
	peerA.writeFile(t, agentsRel, []byte(customContent))
	// Give Peer A an OLDER mtime (1 hour ago) so a naive mtime tie-breaker would pick cold-start B!
	oldTime := time.Now().Add(-1 * time.Hour)
	_ = os.Chtimes(filepath.Join(peerA.root, filepath.FromSlash(agentsRel)), oldTime, oldTime)
	if _, err := syncer.BuildManifestWithStore(peerA.root, peerA.id, peerA.store, true); err != nil {
		t.Fatalf("peerA manifest: %v", err)
	}

	// Cold-start Peer B via real config.EnsureWorkspace (writes default bootstrap AGENTS.md with current mtime).
	if err := config.EnsureWorkspace(&peerB.cfg.Bots[0], peerB.cfg, ""); err != nil {
		t.Fatalf("EnsureWorkspace(peerB): %v", err)
	}
	if _, err := syncer.BuildManifestWithStore(peerB.root, peerB.id, peerB.store, true); err != nil {
		t.Fatalf("peerB manifest: %v", err)
	}

	// Sync Peer B <-> Peer A.
	if _, err := peerB.svc.SyncWithPeer(ctx, peerA.srv.Client(), peerA.srv.URL, "", "both"); err != nil {
		t.Fatalf("SyncWithPeer(B->A): %v", err)
	}

	gotA, err := peerA.readFile(agentsRel)
	if err != nil || string(gotA) != customContent {
		t.Fatalf("peerA customized AGENTS.md was overwritten! err=%v got=%q", err, string(gotA))
	}
	gotB, err := peerB.readFile(agentsRel)
	if err != nil || string(gotB) != customContent {
		t.Fatalf("peerB cold-start AGENTS.md did not adopt customized content! err=%v got=%q", err, string(gotB))
	}
	for _, p := range []*stressPeer{peerA, peerB} {
		conflicts, err := p.store.ListSyncConflicts(false)
		if err != nil {
			t.Fatalf("ListSyncConflicts(%s): %v", p.id, err)
		}
		if len(conflicts) != 0 {
			t.Fatalf("expected 0 conflicts for cold-start bootstrap AGENTS.md on %s, got %+v", p.id, conflicts)
		}
	}

	// Counter-check: genuine two-sided customization MUST still produce a conflict.
	peerA.writeFile(t, agentsRel, []byte(customContent+"\nRule A\n"))
	peerB.writeFile(t, agentsRel, []byte(customContent+"\nRule B\n"))
	if _, err := peerB.svc.PullFromPeer(ctx, peerA.srv.Client(), peerA.srv.URL, ""); err != nil {
		t.Fatalf("PullFromPeer(real conflict): %v", err)
	}
	conflictsB, err := peerB.store.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts(peerB): %v", err)
	}
	if len(conflictsB) != 1 {
		t.Fatalf("expected 1 conflict for genuinely diverging customized AGENTS.md, got %d: %+v", len(conflictsB), conflictsB)
	}
}

// TestStressPartialWriteAtomicRenameAndLargeFileCancel simulates mid-transfer context
// cancellation and truncated HTTP bodies on a 4 MiB file while the receiver already has
// a valid version on disk. Verifies:
//   - existing valid main file is NEVER truncated or corrupted
//   - zero orphaned .sync-* temp files survive on disk
//   - subsequent uncanceled sync converges cleanly to the exact 4 MiB payload
func TestStressPartialWriteAtomicRenameAndLargeFileCancel(t *testing.T) {
	t.Parallel()
	const (
		relPath   = "workspaces/echo/large_artifact.bin"
		largeSize = 4 * 1024 * 1024 // 4 MiB
	)
	largePayload := bytes.Repeat([]byte("PEBBLE-LARGE-BLOCK-0123456789ABCDEF"), largeSize/35+1)[:largeSize]
	largeSum := sha256.Sum256(largePayload)
	largeSHA := hex.EncodeToString(largeSum[:])

	existingPayload := []byte("valid-existing-version-must-never-corrupt")
	peerB := newStressPeer(t, "peer-b")
	peerB.writeFile(t, relPath, existingPayload)
	if _, err := syncer.BuildManifestWithStore(peerB.root, peerB.id, peerB.store, true); err != nil {
		t.Fatalf("peerB init manifest: %v", err)
	}

	// Fault-injecting peer server: modes 0=truncate mid-stream, 1=stall until ctx cancel, 2=clean full transfer.
	var mode atomic.Int32
	faultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{Version: 1, SourceHost: "peer-fault"})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(syncer.Manifest{
				HostID: "peer-fault",
				Files: []syncer.FileEntry{{
					Path:        relPath,
					Size:        int64(len(largePayload)),
					ModTimeUnix: time.Now().Unix(),
					SHA256:      largeSHA,
					VC:          syncer.VectorClock{"peer-b": 1, "peer-fault": 2},
					UpdatedBy:   "peer-fault",
					UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
				}},
			})
		case "/api/sync/file":
			switch mode.Load() {
			case 0: // Truncated body (only 256 KiB of 4 MiB)
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(largePayload[:256*1024])
			case 1: // Slow stream canceled mid-flight
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				flusher, _ := w.(http.Flusher)
				for off := 0; off < len(largePayload); off += 64 * 1024 {
					if r.Context().Err() != nil {
						return
					}
					end := off + 64*1024
					if end > len(largePayload) {
						end = len(largePayload)
					}
					_, _ = w.Write(largePayload[off:end])
					if flusher != nil {
						flusher.Flush()
					}
					select {
					case <-r.Context().Done():
						return
					case <-time.After(15 * time.Millisecond):
					}
				}
			default: // Clean full transfer
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Content-Length", strconv.Itoa(len(largePayload)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(largePayload)
			}
		case "/api/sync/delta":
			_ = json.NewEncoder(w).Encode(state.SyncDelta{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer faultSrv.Close()

	// Phase 1: 10 truncated-body pulls -> must fail SHA verification and leave existing file intact.
	mode.Store(0)
	for i := 0; i < 10; i++ {
		if _, err := peerB.svc.PullFromPeer(context.Background(), faultSrv.Client(), faultSrv.URL, ""); err == nil {
			t.Fatalf("expected truncated pull #%d to fail", i)
		}
		got, err := peerB.readFile(relPath)
		if err != nil || !bytes.Equal(got, existingPayload) {
			t.Fatalf("existing file corrupted after truncated pull #%d: err=%v len=%d", i, err, len(got))
		}
	}

	// Phase 2: 10 mid-flight context-canceled pulls -> must fail cleanly and leave existing file intact.
	mode.Store(1)
	for i := 0; i < 10; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		_, err := peerB.svc.PullFromPeer(ctx, faultSrv.Client(), faultSrv.URL, "")
		cancel()
		if err == nil {
			t.Fatalf("expected canceled pull #%d to fail", i)
		}
		if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline") && !strings.Contains(err.Error(), "canceled") {
			// Accept any transport/EOF error caused by mid-flight cancel.
			_ = err
		}
		got, rerr := peerB.readFile(relPath)
		if rerr != nil || !bytes.Equal(got, existingPayload) {
			t.Fatalf("existing file corrupted after canceled pull #%d: err=%v len=%d", i, rerr, len(got))
		}
	}

	// Verify zero orphaned .sync-* temp files exist.
	entries, err := os.ReadDir(filepath.Join(peerB.root, "workspaces", "echo"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".sync-") {
			t.Fatalf("orphaned atomic temp file survived cancellation: %s", ent.Name())
		}
	}

	// Phase 3: Clean pull succeeds and converges to exact 4 MiB payload.
	mode.Store(2)
	if _, err := peerB.svc.PullFromPeer(context.Background(), faultSrv.Client(), faultSrv.URL, ""); err != nil {
		t.Fatalf("clean PullFromPeer failed: %v", err)
	}
	gotFinal, err := peerB.readFile(relPath)
	if err != nil || !bytes.Equal(gotFinal, largePayload) {
		t.Fatalf("final 4 MiB payload mismatch: err=%v len=%d want=%d", err, len(gotFinal), len(largePayload))
	}
}

// TestStressConcurrentDirectFilePutSamePath hammers Syncer.ApplyRemoteFileEntryVerified
// (the serialized PUT /api/sync/file entry point) from 30 concurrent goroutines on the
// same file path. Verifies zero lost vector-clock entries, zero data races, and at most
// 1 unresolved conflict per (path, conflict_path).
func TestStressConcurrentDirectFilePutSamePath(t *testing.T) {
	t.Parallel()
	peer := newStressPeer(t, "receiver")
	const relPath = "workspaces/echo/concurrent_put.json"
	peer.writeFile(t, relPath, []byte(`{"origin":"receiver","v":0}`))
	if _, err := syncer.BuildManifestWithStore(peer.root, peer.id, peer.store, true); err != nil {
		t.Fatalf("init manifest: %v", err)
	}

	const writers = 30
	start := make(chan struct{})
	var (
		wg      sync.WaitGroup
		errCnt  atomic.Int64
		firstEr atomic.Value
	)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			sender := fmt.Sprintf("sender-%02d", idx)
			data := []byte(fmt.Sprintf(`{"origin":%q,"v":%d}`, sender, idx+1))
			sum := sha256.Sum256(data)
			sha := hex.EncodeToString(sum[:])
			entry := syncer.FileEntry{
				Path:        relPath,
				Size:        int64(len(data)),
				ModTimeUnix: time.Now().Unix() + int64(idx),
				SHA256:      sha,
				VC:          syncer.VectorClock{sender: 1},
				UpdatedBy:   sender,
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
			}
			if _, _, err := peer.svc.ApplyRemoteFileEntryVerified(peer.root, peer.store, entry, data, sha); err != nil {
				errCnt.Add(1)
				firstEr.CompareAndSwap(nil, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if n := errCnt.Load(); n > 0 {
		t.Fatalf("encountered %d ApplyRemoteFileEntryVerified errors; first: %v", n, firstEr.Load())
	}

	// Verify final vector clock merged ALL 30 concurrent senders (zero lost VC updates!).
	rec, ok, err := peer.store.GetSyncFile(relPath)
	if err != nil || !ok {
		t.Fatalf("GetSyncFile: ok=%v err=%v", ok, err)
	}
	vc := syncer.ParseVectorClock(rec.VCJSON)
	for i := 0; i < writers; i++ {
		sender := fmt.Sprintf("sender-%02d", i)
		if vc[sender] < 1 {
			t.Fatalf("vector clock regression: lost sender %q from final VC %v", sender, vc)
		}
	}

	// Verify main file is valid JSON and no duplicate unresolved conflict rows per (path, conflict_path).
	raw, err := peer.readFile(relPath)
	if err != nil {
		t.Fatalf("readFile: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("corrupt JSON after concurrent PUT storm: %v (raw=%q)", err, string(raw))
	}
	unresolved, err := peer.store.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts: %v", err)
	}
	seen := make(map[string]int)
	for _, c := range unresolved {
		k := c.Path + "|" + c.ConflictPath
		seen[k]++
		if seen[k] > 1 {
			t.Fatalf("duplicate unresolved conflict row for %s (count=%d)", k, seen[k])
		}
	}
}
