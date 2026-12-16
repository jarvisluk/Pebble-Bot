package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestApplyRemoteFileEntryOversizedLocalSkipsFetchData(t *testing.T) {
	t.Parallel()

	for _, withStore := range []bool{true, false} {
		name := "without_store"
		if withStore {
			name = "with_store"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			var st *state.Store
			if withStore {
				var err error
				st, err = state.NewStore(filepath.Join(root, "state", "sessions.json"))
				if err != nil {
					t.Fatalf("NewStore: %v", err)
				}
				defer st.Close()
			}
			rel := "workspaces/echo/live-records/part01.flv"
			abs := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			f, err := os.Create(abs)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if err := f.Truncate(MaxSyncFileSize + 4096); err != nil {
				f.Close()
				t.Fatalf("Truncate: %v", err)
			}
			f.Close()

			fetchCalled := false
			remote := FileEntry{
				Path:        rel,
				Size:        128,
				ModTimeUnix: time.Now().Unix(),
				SHA256:      "abc",
				VC:          VectorClock{"peer-b": 1},
				UpdatedBy:   "peer-b",
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
			}
			applied, conflict, err := ApplyRemoteFileEntry(root, "host-a", st, remote, func() ([]byte, error) {
				fetchCalled = true
				return []byte("small-remote"), nil
			})
			if !errors.Is(err, ErrLocalFileExceedsMaxSyncSize) {
				t.Fatalf("expected ErrLocalFileExceedsMaxSyncSize, got applied=%v conflict=%q err=%v", applied, conflict, err)
			}
			if fetchCalled {
				t.Fatalf("fetchData must NOT be called when local file exceeds MaxSyncFileSize")
			}
		})
	}
}

func TestPushToPeerSkipsOversizedFileAndCachesSkip(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		skipHeader string
		bodyJSON   string
	}{
		{
			name:       "http_413_local_oversized",
			statusCode: http.StatusRequestEntityTooLarge,
			skipHeader: "local_oversized",
			bodyJSON:   `{"error":"local file exceeds max sync size: \"workspaces/echo/live-records/part01.flv\" (52428800 bytes)","skip":"local_oversized"}`,
		},
		{
			name:       "legacy_http_500_exceeds_max_sync_size",
			statusCode: http.StatusInternalServerError,
			skipHeader: "",
			bodyJSON:   `{"error":"local file \"workspaces/echo/live-records/part01.flv\" exceeds max sync size (52428800 bytes)"}`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
			if err != nil {
				t.Fatalf("NewStore: %v", err)
			}
			defer st.Close()

			bigRel := "workspaces/echo/live-records/part01.flv"
			okRel := "workspaces/echo/notes.md"
			bigAbs := filepath.Join(root, filepath.FromSlash(bigRel))
			okAbs := filepath.Join(root, filepath.FromSlash(okRel))
			if err := os.MkdirAll(filepath.Dir(bigAbs), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(bigAbs, []byte("flv-v1-content"), 0o644); err != nil {
				t.Fatalf("WriteFile big: %v", err)
			}
			if err := os.WriteFile(okAbs, []byte("hello notes"), 0o644); err != nil {
				t.Fatalf("WriteFile ok: %v", err)
			}

			var bigPutCount atomic.Int32
			var okPutCount atomic.Int32
			peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/api/sync/portable":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true,"changed":false}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/sync/manifest":
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(Manifest{HostID: "peer-remote", Files: nil})
				case r.Method == http.MethodPost && r.URL.Path == "/api/sync/delta":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true}`))
				case r.Method == http.MethodPut && r.URL.Path == "/api/sync/file":
					p := r.URL.Query().Get("path")
					if p == bigRel {
						bigPutCount.Add(1)
						if tc.skipHeader != "" {
							w.Header().Set("X-Pebble-Sync-Skip", tc.skipHeader)
						}
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(tc.statusCode)
						_, _ = w.Write([]byte(tc.bodyJSON))
						return
					}
					if p == okRel {
						okPutCount.Add(1)
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer peerSrv.Close()

			cfg := &config.HubConfig{ProjectRoot: root}
			svc := NewWithStore(cfg, st)

			// Cycle 1: bigRel is rejected as oversized (skipped, non-fatal), okRel still syncs cleanly.
			sum1, err := svc.PushToPeer(context.Background(), peerSrv.Client(), peerSrv.URL, "")
			if err != nil {
				t.Fatalf("cycle 1 PushToPeer failed: %v", err)
			}
			if sum1.FilesSynced != 1 {
				t.Fatalf("cycle 1 FilesSynced = %d, want 1", sum1.FilesSynced)
			}
			if gotErr := svc.Status().LastError; gotErr != "" {
				t.Fatalf("cycle 1 poisoned LastError = %q, want empty", gotErr)
			}
			if got := bigPutCount.Load(); got != 1 {
				t.Fatalf("cycle 1 big PUT count = %d, want 1", got)
			}
			if got := okPutCount.Load(); got != 1 {
				t.Fatalf("cycle 1 ok PUT count = %d, want 1", got)
			}

			// Cycle 2: skip cache avoids re-uploading bigRel!
			if _, err := svc.PushToPeer(context.Background(), peerSrv.Client(), peerSrv.URL, ""); err != nil {
				t.Fatalf("cycle 2 PushToPeer failed: %v", err)
			}
			if got := bigPutCount.Load(); got != 1 {
				t.Fatalf("cycle 2 big PUT count = %d, want still 1 (skip cache hit)", got)
			}

			// Cycle 3: modifying bigRel changes its SHA256, invalidating the skip cache.
			if err := os.WriteFile(bigAbs, []byte("flv-v2-modified-content"), 0o644); err != nil {
				t.Fatalf("WriteFile big v2: %v", err)
			}
			if _, err := svc.PushToPeer(context.Background(), peerSrv.Client(), peerSrv.URL, ""); err != nil {
				t.Fatalf("cycle 3 PushToPeer failed: %v", err)
			}
			if got := bigPutCount.Load(); got != 2 {
				t.Fatalf("cycle 3 big PUT count = %d, want 2 (cache invalidated on sha256 change)", got)
			}
		})
	}
}

func TestPullFromPeerSkipsOversizedLocalWithoutDownloading(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	bigRel := "workspaces/echo/live-records/part01.flv"
	okRel := "workspaces/echo/notes.md"
	bigAbs := filepath.Join(root, filepath.FromSlash(bigRel))
	if err := os.MkdirAll(filepath.Dir(bigAbs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	f, err := os.Create(bigAbs)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := f.Truncate(MaxSyncFileSize + 2048); err != nil {
		f.Close()
		t.Fatalf("Truncate: %v", err)
	}
	f.Close()

	okData := []byte("remote-notes-content")
	okSum := sha256.Sum256(okData)
	okSHA := hex.EncodeToString(okSum[:])
	bigData := []byte("remote-small-flv")
	bigSum := sha256.Sum256(bigData)
	bigSHA := hex.EncodeToString(bigSum[:])

	var bigGetCount atomic.Int32
	var okGetCount atomic.Int32
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/portable":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"bots":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/manifest":
			w.Header().Set("Content-Type", "application/json")
			now := time.Now().Unix()
			_ = json.NewEncoder(w).Encode(Manifest{
				HostID: "peer-remote",
				Files: []FileEntry{
					{Path: bigRel, Size: int64(len(bigData)), ModTimeUnix: now, SHA256: bigSHA, VC: VectorClock{"peer-remote": 1}, UpdatedBy: "peer-remote"},
					{Path: okRel, Size: int64(len(okData)), ModTimeUnix: now, SHA256: okSHA, VC: VectorClock{"peer-remote": 1}, UpdatedBy: "peer-remote"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/delta":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/file":
			p := r.URL.Query().Get("path")
			if p == bigRel {
				bigGetCount.Add(1)
				_, _ = w.Write(bigData)
				return
			}
			if p == okRel {
				okGetCount.Add(1)
				_, _ = w.Write(okData)
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer peerSrv.Close()

	cfg := &config.HubConfig{ProjectRoot: root}
	svc := NewWithStore(cfg, st)

	summary, err := svc.PullFromPeerWithOptions(context.Background(), peerSrv.Client(), peerSrv.URL, "", PullOptions{SkipPortable: true})
	if err != nil {
		t.Fatalf("PullFromPeerWithOptions failed: %v", err)
	}
	if summary.FilesSynced != 1 {
		t.Fatalf("FilesSynced = %d, want 1", summary.FilesSynced)
	}
	if gotErr := svc.Status().LastError; gotErr != "" {
		t.Fatalf("LastError = %q, want empty", gotErr)
	}
	if got := bigGetCount.Load(); got != 0 {
		t.Fatalf("big GET count = %d, want 0 (must never download oversized local file)", got)
	}
	if got := okGetCount.Load(); got != 1 {
		t.Fatalf("ok GET count = %d, want 1", got)
	}
	gotNotes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(okRel)))
	if err != nil || string(gotNotes) != string(okData) {
		t.Fatalf("expected notes.md synced, got %q err=%v", string(gotNotes), err)
	}
}
