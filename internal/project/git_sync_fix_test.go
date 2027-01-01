package project

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestCleanStaleTmpObjDirsAndLiveHolderGuard(t *testing.T) {
	bareDir := t.TempDir()
	objectsDir := filepath.Join(bareDir, "objects")
	packDir := filepath.Join(objectsDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}
	now := time.Now()
	oldTime := now.Add(-20 * time.Minute)

	// 1. Stale quarantine directory (both dir and inner file are old) -> MUST be removed.
	staleObjDir := filepath.Join(objectsDir, "tmp_objdir-incoming-stale1")
	staleObjPackDir := filepath.Join(staleObjDir, "pack")
	if err := os.MkdirAll(staleObjPackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staleInner := filepath.Join(staleObjPackDir, "tmp_pack_inner1")
	if err := os.WriteFile(staleInner, []byte("0123456789abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(staleInner, oldTime, oldTime)
	_ = os.Chtimes(staleObjPackDir, oldTime, oldTime)
	_ = os.Chtimes(staleObjDir, oldTime, oldTime)

	// 2. Active quarantine directory (dir mtime is old, but inner file is fresh) -> MUST be kept.
	activeObjDir := filepath.Join(objectsDir, "tmp_objdir-incoming-active1")
	activeObjPackDir := filepath.Join(activeObjDir, "pack")
	if err := os.MkdirAll(activeObjPackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	activeInner := filepath.Join(activeObjPackDir, "tmp_pack_active1")
	if err := os.WriteFile(activeInner, []byte("still-writing"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(activeObjDir, oldTime, oldTime)

	// 3. Stale quarantine directory currently held open by a live process -> MUST be kept.
	liveObjDir := filepath.Join(objectsDir, "tmp_objdir-incoming-live1")
	liveObjPackDir := filepath.Join(liveObjDir, "pack")
	if err := os.MkdirAll(liveObjPackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	liveInner := filepath.Join(liveObjPackDir, "tmp_pack_live1")
	if err := os.WriteFile(liveInner, []byte("live-holder"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(liveInner, oldTime, oldTime)
	_ = os.Chtimes(liveObjPackDir, oldTime, oldTime)
	_ = os.Chtimes(liveObjDir, oldTime, oldTime)

	// 4. Stale tmp_idx_* in objects/pack -> MUST be removed.
	staleIdx := filepath.Join(packDir, "tmp_idx_old1")
	if err := os.WriteFile(staleIdx, []byte("idxdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(staleIdx, oldTime, oldTime)

	// Keep liveInner actually open on Linux (also works via real /proc/*/fd check);
	// on non-Linux platforms, inject deterministic live-holder hook.
	var openFile *os.File
	if runtime.GOOS == "linux" {
		var oerr error
		openFile, oerr = os.Open(liveInner)
		if oerr != nil {
			t.Fatalf("open liveInner: %v", oerr)
		}
		defer openFile.Close()
	} else {
		prevHook := mirrorTmpLiveHolderCheck
		mirrorTmpLiveHolderCheck = func(_ context.Context, _ string, candidates []string) map[string]bool {
			return map[string]bool{liveObjDir: true}
		}
		defer func() { mirrorTmpLiveHolderCheck = prevHook }()
	}

	cntBefore, bytesBefore := InspectMirrorTmpArtifacts(bareDir)
	if cntBefore != 4 {
		t.Fatalf("InspectMirrorTmpArtifacts count before = %d, want 4", cntBefore)
	}
	wantBytesBefore := int64(len("0123456789abcdef") + len("still-writing") + len("live-holder") + len("idxdata"))
	if bytesBefore != wantBytesBefore {
		t.Fatalf("InspectMirrorTmpArtifacts bytes before = %d, want %d", bytesBefore, wantBytesBefore)
	}

	removed, reclaimed := CleanStaleTmpPacks(bareDir, DefaultStaleTmpPackThreshold)
	if removed != 2 {
		t.Fatalf("CleanStaleTmpPacks removed = %d, want 2", removed)
	}
	wantReclaimed := int64(len("0123456789abcdef") + len("idxdata"))
	if reclaimed != wantReclaimed {
		t.Fatalf("CleanStaleTmpPacks reclaimed = %d, want %d", reclaimed, wantReclaimed)
	}
	if _, err := os.Stat(staleObjDir); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp_objdir removed, err = %v", err)
	}
	if _, err := os.Stat(staleIdx); !os.IsNotExist(err) {
		t.Fatalf("expected stale tmp_idx removed, err = %v", err)
	}
	if _, err := os.Stat(activeObjDir); err != nil {
		t.Fatalf("expected active tmp_objdir kept, err = %v", err)
	}
	if _, err := os.Stat(liveObjDir); err != nil {
		t.Fatalf("expected live-held tmp_objdir kept, err = %v", err)
	}
}

func TestRealGitReceivePack413AndCancelNoTmpObjdirLeak(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "proj-real-413")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}

	// Build a real repo with ~256 KiB of random incompressible data so git push
	// streams a real pack that forces git-receive-pack to create objects/tmp_objdir-incoming-*
	// before hitting the 64 KiB SmartHTTP MaxBodyBytes cap.
	srcRepo := initTestRepo(t, map[string]string{"readme.txt": "hello\n"})
	blob := make([]byte, 256<<10)
	if _, err := io.ReadFull(rand.Reader, blob); err != nil {
		t.Fatalf("rand: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "large.bin"), blob, 0o644); err != nil {
		t.Fatalf("write large.bin: %v", err)
	}
	testRunGit(t, srcRepo, "add", "large.bin")
	testRunGit(t, srcRepo, "commit", "-m", "add large binary")

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 64 << 10,
		AutoEnsure:   false,
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 1. Trigger multiple real HTTP 413 mid-stream aborts.
	for i := 0; i < 3; i++ {
		_, pushErr := PushNodeRefs(ctx, PushOptions{
			Dir:          srcRepo,
			NodeID:       "node-big",
			RemoteName:   DefaultRemoteName,
			RemoteURL:    srv.URL + "/api/git/proj-real-413.git",
			RefNamespace: DefaultRefNamespace,
		})
		if pushErr == nil {
			t.Fatalf("attempt %d: expected HTTP 413 push error, got nil", i)
		}
		if !IsPayloadTooLargeError(pushErr) {
			t.Fatalf("attempt %d: expected IsPayloadTooLargeError=true, got err=%v", i, pushErr)
		}
		cnt, sz := InspectMirrorTmpArtifacts(mirrorPath)
		if cnt != 0 || sz != 0 {
			t.Fatalf("attempt %d: leaked mirror tmp artifacts after 413: count=%d bytes=%d", i, cnt, sz)
		}
	}

	// 2. Simulate truncated/aborted client body mid-receive-pack (without report-status
	// so git-receive-pack exits with empty stdout, verifying 408 instead of 500 AND
	// zero leaked tmp_objdir-* quarantine dirs).
	headSHA := testRunGit(t, srcRepo, "rev-parse", "HEAD")
	cmdLine := zeroGitOID + " " + headSHA + " refs/nodes/node-big/heads/main\n"
	pkt := pktLine(cmdLine) + "0000" + "PACK\x00\x00\x00\x02\x00\x00\x00\x01truncated"
	abortReq := httptest.NewRequest(http.MethodPost, "/api/git/proj-real-413.git/git-receive-pack", &errAfterReader{
		data: []byte(pkt),
		err:  io.ErrUnexpectedEOF,
	})
	abortRec := httptest.NewRecorder()
	handler.ServeHTTP(abortRec, abortReq)
	if abortRec.Code != http.StatusRequestTimeout {
		t.Fatalf("aborted stream status = %d, want %d (408, not 500)", abortRec.Code, http.StatusRequestTimeout)
	}
	cnt, sz := InspectMirrorTmpArtifacts(mirrorPath)
	if cnt != 0 || sz != 0 {
		t.Fatalf("leaked mirror tmp artifacts after aborted stream: count=%d bytes=%d", cnt, sz)
	}

	// 3. Also verify aborted stream WITH report-status (git writes unpack error to stdout)
	// still cleans up tmp_objdir-* completely.
	cmdLineReport := zeroGitOID + " " + headSHA + " refs/nodes/node-big/heads/main\x00report-status\n"
	pktReport := pktLine(cmdLineReport) + "0000" + "PACK\x00\x00\x00\x02\x00\x00\x00\x01truncated"
	reportReq := httptest.NewRequest(http.MethodPost, "/api/git/proj-real-413.git/git-receive-pack", &errAfterReader{
		data: []byte(pktReport),
		err:  io.ErrUnexpectedEOF,
	})
	reportRec := httptest.NewRecorder()
	handler.ServeHTTP(reportRec, reportReq)
	if reportRec.Code != http.StatusOK && reportRec.Code != http.StatusRequestTimeout {
		t.Fatalf("aborted report-status stream status = %d, want 200 or 408", reportRec.Code)
	}
	cnt, sz = InspectMirrorTmpArtifacts(mirrorPath)
	if cnt != 0 || sz != 0 {
		t.Fatalf("leaked mirror tmp artifacts after aborted report-status stream: count=%d bytes=%d", cnt, sz)
	}
}

type errAfterReader struct {
	data []byte
	pos  int
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, r.err
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, r.err
	}
	return n, nil
}

func TestMirrorManagerCleanAllStaleTmpArtifactsSkipsLockedMirror(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	m1, err := mirrors.EnsureMirror(ctx, "locked-proj")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := mirrors.EnsureMirror(ctx, "free-proj")
	if err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-30 * time.Minute)
	makeStaleObjDir := func(mirrorPath string) string {
		d := filepath.Join(mirrorPath, "objects", "tmp_objdir-incoming-stale")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(d, "tmp_pack_1")
		if err := os.WriteFile(f, []byte("abcdef"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, oldTime, oldTime)
		_ = os.Chtimes(d, oldTime, oldTime)
		return d
	}
	d1 := makeStaleObjDir(m1)
	d2 := makeStaleObjDir(m2)

	unlock1 := mirrors.LockProject("locked-proj")
	removed, reclaimed := mirrors.CleanAllStaleTmpArtifacts(DefaultStaleTmpPackThreshold)
	if removed != 1 || reclaimed != 6 {
		unlock1()
		t.Fatalf("CleanAllStaleTmpArtifacts while m1 locked = (%d, %d), want (1, 6)", removed, reclaimed)
	}
	if _, err := os.Stat(d1); err != nil {
		unlock1()
		t.Fatalf("expected locked mirror m1 skipped, err = %v", err)
	}
	if _, err := os.Stat(d2); !os.IsNotExist(err) {
		unlock1()
		t.Fatalf("expected unlocked mirror m2 cleaned, err = %v", err)
	}
	unlock1()

	removed2, reclaimed2 := mirrors.CleanAllStaleTmpArtifacts(DefaultStaleTmpPackThreshold)
	if removed2 != 1 || reclaimed2 != 6 {
		t.Fatalf("CleanAllStaleTmpArtifacts after unlock = (%d, %d), want (1, 6)", removed2, reclaimed2)
	}
	if _, err := os.Stat(d1); !os.IsNotExist(err) {
		t.Fatalf("expected m1 cleaned after unlock, err = %v", err)
	}
}

func TestMirrorPrefixRefsDigestIsolation(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "prefix-iso")
	if err != nil {
		t.Fatal(err)
	}
	repoA := initTestRepo(t, map[string]string{"a.txt": "a\n"})
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: repoA, NodeID: "node-a", RemoteURL: mirrorPath}); err != nil {
		t.Fatal(err)
	}
	dA1, ok := mirrors.MirrorPrefixRefsDigest(ctx, "prefix-iso", "refs/nodes/node-a")
	if !ok || dA1 == "" {
		t.Fatalf("expected non-empty node-a digest, got (%q, %v)", dA1, ok)
	}
	repoB := initTestRepo(t, map[string]string{"b.txt": "b\n"})
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: repoB, NodeID: "node-b", RemoteURL: mirrorPath}); err != nil {
		t.Fatal(err)
	}
	dA2, ok := mirrors.MirrorPrefixRefsDigest(ctx, "prefix-iso", "refs/nodes/node-a")
	if !ok || dA2 != dA1 {
		t.Fatalf("node-a prefix digest changed after node-b push: %q -> %q", dA1, dA2)
	}
}

func TestWaitGitProcessGroupExitReapsGrandchildBeforeTmpCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process-group test")
	}
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "pgid-drain")
	if err != nil {
		t.Fatal(err)
	}
	packDir := filepath.Join(mirrorPath, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	preTmp := SnapshotMirrorTmpArtifacts(mirrorPath)
	tmpPack := filepath.Join(packDir, "tmp_pack_pgid_child")

	// Spawn a process group where a background subshell holds tmp_pack open
	// (simulating git-index-pack lingering after parent git exits).
	script := fmt.Sprintf("exec 3>%q; echo READY; sleep 30 & wait", tmpPack)
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "sh", "-c", script)
	ConfigureGitProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}

	readyCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 64)
		_, rerr := stdout.Read(buf)
		readyCh <- rerr
	}()
	select {
	case rerr := <-readyCh:
		if rerr != nil {
			cancel()
			_ = cmd.Wait()
			t.Fatalf("helper failed before opening tmp_pack: %v", rerr)
		}
	case <-time.After(3 * time.Second):
		cancel()
		_ = cmd.Wait()
		t.Fatal("helper did not open tmp_pack in time")
	}

	cancel()
	_ = cmd.Wait()
	WaitGitProcessGroupExit(cmd.Process.Pid, 2*time.Second)

	removed, _ := CleanOrphanMirrorTmpArtifacts(mirrorPath, preTmp)
	if removed != 1 {
		t.Fatalf("CleanOrphanMirrorTmpArtifacts after WaitGitProcessGroupExit removed=%d, want 1", removed)
	}
	if _, err := os.Stat(tmpPack); !os.IsNotExist(err) {
		t.Fatalf("expected tmp_pack removed after process group drain, stat err = %v", err)
	}
}

type trackingReader struct {
	data []byte
	pos  int
}

func (r *trackingReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, errors.New("unexpected read past end")
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

func TestHandleReceivePack413FastRejectAndQuarantineCleanup(t *testing.T) {
	ctx := context.Background()
	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "proj-fast413")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 512,
		AutoEnsure:   false,
	})

	cmdLine := zeroGitOID + " 1111111111111111111111111111111111111111 refs/nodes/node-a/heads/main\x00report-status\n"
	header := pktLine(cmdLine) + "0000"
	// Build a streaming (unknown ContentLength) oversized pack payload (> 512 bytes).
	payload := append([]byte(header), bytes.Repeat([]byte("PACK"), 512)...)

	// 1st request: streams into git-receive-pack, hits 413, cleans up quarantine dirs, records fast-reject.
	req1 := httptest.NewRequest(http.MethodPost, "/api/git/proj-fast413.git/git-receive-pack", &trackingReader{data: payload})
	req1.ContentLength = -1
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("1st push status = %d, want 413 (body=%q)", rec1.Code, rec1.Body.String())
	}
	if cnt, sz := InspectMirrorTmpArtifacts(mirrorPath); cnt != 0 || sz != 0 {
		t.Fatalf("expected zero leftover tmp_pack/tmp_objdir after 1st 413, got count=%d bytes=%d", cnt, sz)
	}

	// 2nd identical request: fast-rejected right after header parse without reading pack body.
	tr2 := &trackingReader{data: payload}
	req2 := httptest.NewRequest(http.MethodPost, "/api/git/proj-fast413.git/git-receive-pack", tr2)
	req2.ContentLength = -1
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("2nd push status = %d, want 413", rec2.Code)
	}
	if tr2.pos > len(header) {
		t.Fatalf("expected fast-reject to stop right after header (%d bytes), but read %d bytes", len(header), tr2.pos)
	}
	if cnt, sz := InspectMirrorTmpArtifacts(mirrorPath); cnt != 0 || sz != 0 {
		t.Fatalf("expected zero leftover tmp_pack/tmp_objdir after fast-reject, got count=%d bytes=%d", cnt, sz)
	}

	// After mirror state changes (InvalidateInspectCache bumps epoch), fast-reject must not fire.
	mirrors.InvalidateInspectCache("proj-fast413")
	tr3 := &trackingReader{data: payload}
	req3 := httptest.NewRequest(http.MethodPost, "/api/git/proj-fast413.git/git-receive-pack", tr3)
	req3.ContentLength = -1
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("3rd push status = %d, want 413", rec3.Code)
	}
	if tr3.pos <= len(header) {
		t.Fatalf("expected cache epoch bump to bypass fast-reject and stream pack, read only %d bytes", tr3.pos)
	}
}
