package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestChaosConcurrentFetchNodeRefsAndStaleLocks(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "chaos-sync")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}

	srcRepo := initTestRepo(t, map[string]string{"src.txt": "chaos-payload\n"})
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:          srcRepo,
		NodeID:       "node-chaos-a",
		RemoteName:   DefaultRemoteName,
		RemoteURL:    mirrorPath,
		RefNamespace: DefaultRefNamespace,
	}); err != nil {
		t.Fatalf("PushNodeRefs: %v", err)
	}

	consumerRepo := initTestRepo(t, map[string]string{"dst.txt": "consumer\n"})
	staleLocks := []string{
		filepath.Join(consumerRepo, ".git", "index.lock"),
		filepath.Join(consumerRepo, ".git", "refs", "remotes", "pebble", "node-chaos-a", "heads", "main.lock"),
	}
	oldTime := time.Now().Add(-15 * time.Minute)
	for _, lp := range staleLocks {
		if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(lp), err)
		}
		if err := os.WriteFile(lp, nil, 0o644); err != nil {
			t.Fatalf("write lock %s: %v", lp, err)
		}
		if err := os.Chtimes(lp, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes lock %s: %v", lp, err)
		}
	}

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, ferr := FetchNodeRefs(ctx, FetchOptions{
				Dir:          consumerRepo,
				SelfNodeID:   "node-chaos-b",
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
		t.Fatalf("concurrent FetchNodeRefs chaos failed: %v", ferr)
	}
	for _, lp := range staleLocks {
		if _, err := os.Stat(lp); !os.IsNotExist(err) {
			t.Fatalf("expected stale lock %s cleaned, stat err = %v", lp, err)
		}
	}
}

func TestChaosReceivePack413NoTmpPackAccumulation(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "chaos-413-burst")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	packDir := filepath.Join(mirrorPath, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 64,
		AutoEnsure:   false,
	})
	oldTime := time.Now().Add(-20 * time.Minute)
	for i := 0; i < 5; i++ {
		stale := filepath.Join(packDir, fmt.Sprintf("tmp_pack_burst_%d", i))
		if err := os.WriteFile(stale, []byte("orphan"), 0o644); err != nil {
			t.Fatalf("write stale pack: %v", err)
		}
		if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes stale pack: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/git/chaos-413-burst.git/git-receive-pack", bytes.NewReader(bytes.Repeat([]byte("a"), 192)))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("burst %d status = %d, want %d", i, rec.Code, http.StatusRequestEntityTooLarge)
		}
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Fatalf("burst %d expected stale tmp_pack removed, stat err = %v", i, err)
		}
	}
}
