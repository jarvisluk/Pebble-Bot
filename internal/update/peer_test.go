package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFakePebbleBinary(t *testing.T, path, ver, commit string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell script fake binary unsupported on windows")
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '{\"version\":\"%s\",\"commit\":\"%s\"}\\n'\n", ver, commit)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary %s: %v", path, err)
	}
}

func TestPrepareSelfBundleBinaryAndCompat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	t.Parallel()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "pebble")
	writeFakePebbleBinary(t, binPath, "0.2.0", "abc1234")

	mgr := NewManager(Options{
		StateDir:          filepath.Join(dir, "state"),
		CurrentVersion:    "0.2.0",
		InstallTargetPath: binPath,
	})

	b1, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	if err != nil {
		t.Fatalf("PrepareSelfBundle: %v", err)
	}
	if b1.Meta.Format != BundleFormatBinary || b1.Meta.Kind != InstallKindBinary || b1.Meta.Version != "0.2.0" {
		t.Fatalf("unexpected bundle meta: %+v", b1.Meta)
	}
	wantBinPath, _ := filepath.EvalSymlinks(binPath)
	if len(b1.Meta.SHA256) != 64 || b1.FilePath != wantBinPath {
		t.Fatalf("unexpected bundle path/sha: %+v (want %s)", b1, wantBinPath)
	}

	// Second call hits cache with identical SHA.
	b2, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	if err != nil || b2.Meta.SHA256 != b1.Meta.SHA256 {
		t.Fatalf("cached PrepareSelfBundle mismatch: err=%v b2=%+v", err, b2)
	}

	// Different OS / arch or macOS app requested from binary host -> incompatible.
	otherOS := "linux"
	if runtime.GOOS == "linux" {
		otherOS = "darwin"
	}
	if _, err := mgr.PrepareSelfBundle(context.Background(), otherOS, runtime.GOARCH, InstallKindBinary); ErrorCodeOf(err) != ErrCodeBundleIncompatible {
		t.Fatalf("expected ErrCodeBundleIncompatible for other OS, got %v", err)
	}
	if _, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindMacOSApp); ErrorCodeOf(err) != ErrCodeBundleIncompatible {
		t.Fatalf("expected ErrCodeBundleIncompatible for macos_app on binary host, got %v", err)
	}

	// Verify CanServeSelfBundleFor downward compatibility: macos_app can serve darwin/binary.
	macTarget := InstallTarget{Supported: true, Kind: InstallKindMacOSApp, Path: "/Applications/Pebble.app"}
	if kind, ok := CanServeSelfBundleFor(macTarget, "darwin", "arm64", "darwin", "arm64", InstallKindBinary); !ok || kind != InstallKindBinary {
		t.Fatalf("expected macos_app to serve darwin/arm64 binary, got kind=%q ok=%v", kind, ok)
	}
}

func TestStartApplyFromPeerBinaryAndChecksumRejection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	t.Parallel()

	peerDir := t.TempDir()
	peerBin := filepath.Join(peerDir, "pebble")
	writeFakePebbleBinary(t, peerBin, "0.2.0", "feedbeef")
	peerBytes, err := os.ReadFile(peerBin)
	if err != nil {
		t.Fatal(err)
	}
	sumArr := sha256.Sum256(peerBytes)
	peerSHA := hex.EncodeToString(sumArr[:])

	var tamper bool
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		bad := tamper
		mu.Unlock()
		w.Header().Set(HeaderBundleVersion, "0.2.0")
		w.Header().Set(HeaderBundleKind, InstallKindBinary)
		w.Header().Set(HeaderBundleFormat, BundleFormatBinary)
		w.Header().Set(HeaderBundleOS, runtime.GOOS)
		w.Header().Set(HeaderBundleArch, runtime.GOARCH)
		if bad {
			w.Header().Set(HeaderBundleSHA256, strings.Repeat("0", 64))
		} else {
			w.Header().Set(HeaderBundleSHA256, peerSHA)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(peerBytes)
	}))
	defer srv.Close()

	localDir := t.TempDir()
	localBin := filepath.Join(localDir, "pebble")
	writeFakePebbleBinary(t, localBin, "0.1.0", "old1111")

	var restarted RestartRequest
	var restartCalled bool
	mgr := NewManager(Options{
		StateDir:          filepath.Join(localDir, "state"),
		CurrentVersion:    "0.1.0",
		InstallTargetPath: localBin,
		RestartGrace:      time.Millisecond,
		OnRestart: func(req RestartRequest) {
			restartCalled = true
			restarted = req
		},
	})

	fetchFn := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		return DownloadPeerBundleToFile(ctx, srv.Client(), srv.URL+"/api/update/self-bundle", "tok", destPath, 0, onProgress)
	}

	// 1. Tampered SHA-256 fails cleanly without swapping or restarting.
	mu.Lock()
	tamper = true
	mu.Unlock()
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:      "peer-a",
		PeerName:    "Peer A",
		Version:     "0.2.0",
		FetchBundle: fetchFn,
	})
	if ErrorCodeOf(err) != ErrCodeChecksumMismatch {
		t.Fatalf("expected checksum_mismatch on tampered bundle, got %v", err)
	}
	if restartCalled {
		t.Fatal("OnRestart must not be called on checksum mismatch")
	}

	// 2. Valid bundle downloads, verifies, swaps binary, and invokes OnRestart.
	mu.Lock()
	tamper = false
	mu.Unlock()
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:      "peer-a",
		PeerName:    "Peer A",
		Version:     "0.2.0",
		FetchBundle: fetchFn,
	})
	if err != nil {
		t.Fatalf("ApplyFromPeerSync valid bundle: %v", err)
	}
	wantLocalBin, _ := filepath.EvalSymlinks(localBin)
	if !restartCalled || restarted.NewVersion != "0.2.0" || restarted.TargetPath != wantLocalBin {
		t.Fatalf("unexpected restart request: called=%v req=%+v (want target=%s)", restartCalled, restarted, wantLocalBin)
	}
	gotBytes, err := os.ReadFile(localBin)
	if err != nil || !bytes.Equal(gotBytes, peerBytes) {
		t.Fatalf("local binary was not swapped to peer copy (err=%v)", err)
	}
}

func TestStartApplyFromPeerHeterogeneousFallbackToGitHub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	t.Parallel()

	tmpDir := t.TempDir()
	newBin := filepath.Join(tmpDir, "pebble-new")
	writeFakePebbleBinary(t, newBin, "0.2.0", "gh2222")
	binRaw, err := os.ReadFile(newBin)
	if err != nil {
		t.Fatal(err)
	}

	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "pebble_0.2.0/pebble", Mode: 0o755, Size: int64(len(binRaw))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binRaw); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	archiveBytes := tarBuf.Bytes()
	archiveSHA := sha256.Sum256(archiveBytes)
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sumsTxt := fmt.Sprintf("%s  %s\n", hex.EncodeToString(archiveSHA[:]), assetName)

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS.txt"):
			_, _ = w.Write([]byte(sumsTxt))
		case strings.HasSuffix(r.URL.Path, "/"+assetName):
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"incompatible platform","code":"bundle_incompatible"}`))
	}))
	defer peerSrv.Close()

	localBin := filepath.Join(tmpDir, "pebble")
	writeFakePebbleBinary(t, localBin, "0.1.0", "old000")

	var restarted string
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmpDir, "state"),
		CurrentVersion:    "0.1.0",
		WebBase:           ghSrv.URL,
		AllowPrivateHosts: true,
		InstallTargetPath: localBin,
		RestartGrace:      time.Millisecond,
		OnRestart: func(req RestartRequest) {
			restarted = req.NewVersion
		},
	})

	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:           "mac-peer",
		PeerName:         "Mac Peer",
		Version:          "0.2.0",
		FallbackToGitHub: true,
		FetchBundle: func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
			return DownloadPeerBundleToFile(ctx, peerSrv.Client(), peerSrv.URL+"/api/update/self-bundle", "", destPath, 0, onProgress)
		},
	})
	if err != nil {
		t.Fatalf("heterogeneous fallback failed: %v", err)
	}
	if restarted != "0.2.0" {
		t.Fatalf("expected restart into 0.2.0 via GitHub fallback, got %q", restarted)
	}
}

func TestAutoFollowPeersDefaultTrueAndFailureCircuitBreaker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	t.Parallel()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Legacy update.json without autoFollowPeers must load with AutoFollowPeers=true.
	if err := os.WriteFile(filepath.Join(stateDir, "update.json"), []byte(`{"config":{"autoCheck":true,"interval":"6h","channel":"stable"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	localBin := filepath.Join(dir, "pebble")
	writeFakePebbleBinary(t, localBin, "0.1.0", "old")

	mgr := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "0.1.0",
		InstallTargetPath: localBin,
		RestartGrace:      time.Millisecond,
		OnRestart:         func(RestartRequest) {},
	})
	if !mgr.Status().Config.AutoFollowPeers {
		t.Fatal("expected legacy update.json to default AutoFollowPeers=true")
	}

	// Auto-triggered failure trips circuit breaker and avoids repeated downloads.
	calls := 0
	fetchFail := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		calls++
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: "bad signature"}
	}
	_, _ = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:        "p1",
		Version:       "0.2.0",
		AutoTriggered: true,
		FetchBundle:   fetchFail,
	})
	_, _ = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:        "p1",
		Version:       "0.2.0",
		AutoTriggered: true,
		FetchBundle:   fetchFail,
	})
	if calls != 1 {
		t.Fatalf("expected circuit breaker to suppress second auto fetch, got %d calls", calls)
	}

	// Disabling AutoFollowPeers persists and prevents auto-triggered updates.
	off := false
	if _, err := mgr.UpdateConfig(ConfigPatch{AutoFollowPeers: &off}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	mgr2 := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "0.1.0",
		InstallTargetPath: localBin,
	})
	if mgr2.Status().Config.AutoFollowPeers {
		t.Fatal("expected AutoFollowPeers=false to persist across reloads")
	}
}

func TestStartApplyFromPeerAutoFallbackUnpublishedSilentSkip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	t.Parallel()

	tmpDir := t.TempDir()
	localBin := filepath.Join(tmpDir, "pebble")
	writeFakePebbleBinary(t, localBin, "0.2.0", "base")

	var ghCalls, peerCalls int
	var mu sync.Mutex
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ghCalls++
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer ghSrv.Close()

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		peerCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"incompatible platform","code":"bundle_incompatible"}`))
	}))
	defer peerSrv.Close()

	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmpDir, "state"),
		CurrentVersion:    "0.2.0",
		WebBase:           ghSrv.URL,
		AllowPrivateHosts: true,
		InstallTargetPath: localBin,
		RestartGrace:      time.Millisecond,
		OnRestart:         func(RestartRequest) {},
	})

	fetchFn := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		return DownloadPeerBundleToFile(ctx, peerSrv.Client(), peerSrv.URL+"/api/update/self-bundle", "", destPath, 0, onProgress)
	}

	// 1. Auto-triggered fallback for an unpublished version skips silently without entering StateError.
	st, err := mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:           "mac-peer",
		PeerName:         "Mac Peer",
		Version:          "0.2.1",
		AutoTriggered:    true,
		FallbackToGitHub: true,
		FetchBundle:      fetchFn,
	})
	if err != nil {
		t.Fatalf("expected nil error on silent unpublished auto-skip, got %v", err)
	}
	if st.State == StateError || st.Error != "" || st.ErrorCode != "" {
		t.Fatalf("expected clean idle status after silent skip, got state=%q err=%q code=%q", st.State, st.Error, st.ErrorCode)
	}

	// 2. Permanent per-version circuit breaker suppresses repeated auto attempts for 0.2.1.
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:           "mac-peer",
		PeerName:         "Mac Peer",
		Version:          "0.2.1",
		AutoTriggered:    true,
		FallbackToGitHub: true,
		FetchBundle:      fetchFn,
	})
	if err != nil {
		t.Fatalf("second auto attempt should be skipped cleanly, got %v", err)
	}
	mu.Lock()
	gotPeerCalls, gotGHCalls := peerCalls, ghCalls
	mu.Unlock()
	if gotPeerCalls != 1 || gotGHCalls != 1 {
		t.Fatalf("expected exactly 1 peer call and 1 GitHub call before circuit breaker tripped, got peer=%d gh=%d", gotPeerCalls, gotGHCalls)
	}

	// 3. Manual update still surfaces ErrCodeAssetNotFound as StateError.
	stManual, err := mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID:           "mac-peer",
		PeerName:         "Mac Peer",
		Version:          "0.2.1",
		AutoTriggered:    false,
		FallbackToGitHub: true,
		FetchBundle:      fetchFn,
	})
	if ErrorCodeOf(err) != ErrCodeAssetNotFound {
		t.Fatalf("expected ErrCodeAssetNotFound on manual fallback, got %v", err)
	}
	if stManual.State != StateError || stManual.ErrorCode != ErrCodeAssetNotFound {
		t.Fatalf("expected StateError with asset_not_found on manual fallback, got state=%q code=%q", stManual.State, stManual.ErrorCode)
	}
}
