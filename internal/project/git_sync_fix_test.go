package project

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestIsGitLockError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"file exists single quote", errors.New("fatal: Unable to create '/tmp/repo/.git/index.lock': File exists."), true},
		{"another git process", errors.New("Another git process seems to be running in this repository"), true},
		{"cannot lock ref", errors.New("error: cannot lock ref 'refs/remotes/pebble/n1/heads/main': Unable to create '.git/refs/remotes/pebble/n1/heads/main.lock': File exists."), true},
		{"unrelated error", errors.New("fatal: could not read from remote repository"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGitLockError(tc.err); got != tc.want {
				t.Fatalf("isGitLockError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestCleanStaleTmpPacks(t *testing.T) {
	bareDir := t.TempDir()
	packDir := filepath.Join(bareDir, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}
	now := time.Now()
	stalePath := filepath.Join(packDir, "tmp_pack_stale1")
	freshPath := filepath.Join(packDir, "tmp_pack_fresh1")
	normalPack := filepath.Join(packDir, "pack-abc123.pack")
	for p, content := range map[string]string{
		stalePath:  "0123456789",
		freshPath:  "abcdefghij",
		normalPack: "keep-me",
	} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	staleTime := now.Add(-15 * time.Minute)
	if err := os.Chtimes(stalePath, staleTime, staleTime); err != nil {
		t.Fatalf("chtimes stale: %v", err)
	}

	removed, reclaimed := CleanStaleTmpPacks(bareDir, DefaultStaleTmpPackThreshold)
	if removed != 1 || reclaimed != 10 {
		t.Fatalf("CleanStaleTmpPacks() = (%d, %d), want (1, 10)", removed, reclaimed)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp_pack removed, stat err = %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("expected fresh tmp_pack kept, stat err = %v", err)
	}
	if _, err := os.Stat(normalPack); err != nil {
		t.Fatalf("expected normal pack kept, stat err = %v", err)
	}

	// Simulate post-failure cleanup with pre-existing snapshot skipped.
	pre := snapshotTmpPackNames(bareDir)
	orphanPath := filepath.Join(packDir, "tmp_pack_orphan2")
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o644); err != nil {
		t.Fatalf("write orphan: %v", err)
	}
	removed2, reclaimed2 := cleanStaleTmpPacksAt(bareDir, 0, now, pre)
	if removed2 != 1 || reclaimed2 != 6 {
		t.Fatalf("cleanStaleTmpPacksAt() = (%d, %d), want (1, 6)", removed2, reclaimed2)
	}
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("expected orphan tmp_pack removed, stat err = %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("expected pre-existing tmp_pack kept, stat err = %v", err)
	}
}

func TestHandleReceivePack413CleansStaleTmpPacks(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "proj-413")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	packDir := filepath.Join(mirrorPath, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}
	stalePath := filepath.Join(packDir, "tmp_pack_old")
	freshPath := filepath.Join(packDir, "tmp_pack_new")
	_ = os.WriteFile(stalePath, []byte("stale-bytes"), 0o644)
	_ = os.WriteFile(freshPath, []byte("fresh-bytes"), 0o644)
	old := time.Now().Add(-20 * time.Minute)
	_ = os.Chtimes(stalePath, old, old)

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 64,
		AutoEnsure:   false,
	})
	body := bytes.Repeat([]byte("x"), 128)
	req := httptest.NewRequest(http.MethodPost, "/api/git/proj-413.git/git-receive-pack", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp_pack removed on 413, err = %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("expected fresh tmp_pack preserved on 413, err = %v", err)
	}
}

func TestHandleReceivePackMidStream413CleansNewTmpPacks(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "proj-413-stream")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	packDir := filepath.Join(mirrorPath, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}

	// Build a valid receive-pack pkt-line header followed by a PACK body that exceeds MaxBodyBytes
	// AFTER command header parsing, so git-receive-pack is actually spawned and aborted mid-stream.
	zeroSHA := "0000000000000000000000000000000000000000"
	newSHA := "1111111111111111111111111111111111111111"
	header := pktLine(zeroSHA+" "+newSHA+" refs/heads/main\x00report-status\n") + "0000"
	packStub := append([]byte("PACK\x00\x00\x00\x02\x00\x00\x00\x01"), bytes.Repeat([]byte{0xAB}, 4096)...)
	payload := append([]byte(header), packStub...)

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: int64(len(header) + 64),
		AutoEnsure:   false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/git/proj-413-stream.git/git-receive-pack", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
	}
	entries, err := os.ReadDir(packDir)
	if err != nil {
		t.Fatalf("readdir packDir: %v", err)
	}
	for _, de := range entries {
		if len(de.Name()) >= 9 && de.Name()[:9] == "tmp_pack_" {
			t.Fatalf("expected no orphan tmp_pack_* left after mid-stream 413, found %s", de.Name())
		}
	}
}

func TestFetchNodeRefsConcurrentSerializationAndStaleLockCleanup(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "proj-conc")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}

	// Create a source repo and push into the mirror.
	srcRepo := initTestRepo(t, map[string]string{"a.txt": "hello\n"})
	_, err = PushNodeRefs(ctx, PushOptions{
		Dir:          srcRepo,
		NodeID:       "node-a",
		RemoteName:   DefaultRemoteName,
		RemoteURL:    mirrorPath,
		RefNamespace: DefaultRefNamespace,
	})
	if err != nil {
		t.Fatalf("PushNodeRefs: %v", err)
	}

	// Create a consumer repo with a stale index.lock and a stale remote ref lock.
	consumerRepo := initTestRepo(t, map[string]string{"b.txt": "world\n"})

	staleIndexLock := filepath.Join(consumerRepo, ".git", "index.lock")
	staleRefDir := filepath.Join(consumerRepo, ".git", "refs", "remotes", "pebble", "node-a", "heads")
	if err := os.MkdirAll(staleRefDir, 0o755); err != nil {
		t.Fatalf("mkdir staleRefDir: %v", err)
	}
	staleRefLock := filepath.Join(staleRefDir, "main.lock")
	oldTime := time.Now().Add(-10 * time.Minute)
	for _, lp := range []string{staleIndexLock, staleRefLock} {
		if err := os.WriteFile(lp, nil, 0o644); err != nil {
			t.Fatalf("write lock %s: %v", lp, err)
		}
		if err := os.Chtimes(lp, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes lock %s: %v", lp, err)
		}
	}

	// Fire concurrent FetchNodeRefs calls; serialization prevents lock races and
	// stale lock auto-cleanup removes the dead locks before retrying.
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, ferr := FetchNodeRefs(ctx, FetchOptions{
				Dir:          consumerRepo,
				SelfNodeID:   "node-b",
				RemoteName:   DefaultRemoteName,
				RemoteURL:    mirrorPath,
				RefNamespace: DefaultRefNamespace,
			})
			if ferr != nil {
				errs <- ferr
				return
			}
			if res == nil || res.Deferred || !res.Fetched {
				errs <- errors.New("expected fetched=true and deferred=false")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for ferr := range errs {
		t.Fatalf("concurrent FetchNodeRefs failed: %v", ferr)
	}
	if _, err := os.Stat(staleIndexLock); !os.IsNotExist(err) {
		t.Fatalf("expected stale index.lock cleaned, stat err = %v", err)
	}
	if _, err := os.Stat(staleRefLock); !os.IsNotExist(err) {
		t.Fatalf("expected stale ref lock cleaned, stat err = %v", err)
	}
}
