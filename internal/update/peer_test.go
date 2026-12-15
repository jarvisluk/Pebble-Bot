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
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix shell script fake binary unsupported on windows") })
	script := fmt.Sprintf("#!/bin/sh\nprintf '{\"version\":\"%s\",\"commit\":\"%s\"}\\n'\n", ver, commit)
	tbMustf(t, os.WriteFile(path, []byte(script), 0o755), "write fake binary %s: %v", path)
}
func TestPrepareSelfBundleBinaryAndCompat(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	t.Parallel()
	dir := t.TempDir()
	binPath := filepath.Join(dir, "pebble")
	writeFakePebbleBinary(t, binPath, "0.2.0", "abc1234")
	mgr := NewManager(Options{StateDir: filepath.Join(dir, "state"), CurrentVersion: "0.2.0", InstallTargetPath: binPath})
	b1, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	tbFailIf(t, err != nil, "PrepareSelfBundle: %v", err)
	tbFailIf(t, b1.Meta.Format != BundleFormatBinary || b1.Meta.Kind != InstallKindBinary || b1.Meta.Version != "0.2.0", "unexpected bundle meta: %+v", b1.Meta)
	wantBinPath, _ := filepath.EvalSymlinks(binPath)
	tbFailIf(t, len(b1.Meta.SHA256) != 64 || b1.FilePath != wantBinPath, "unexpected bundle path/sha: %+v (want %s)", b1, wantBinPath)
	b2, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	tbFailIf(t, err != nil || b2.Meta.SHA256 != b1.Meta.SHA256, "cached PrepareSelfBundle mismatch: err=%v b2=%+v", err, b2)
	otherOS := zzPick(runtime.GOOS == "linux", "darwin", "linux")
	if _, err := mgr.PrepareSelfBundle(context.Background(), otherOS, runtime.GOARCH, InstallKindBinary); ErrorCodeOf(err) != ErrCodeBundleIncompatible {
		t.Fatalf("expected ErrCodeBundleIncompatible for other OS, got %v", err)
	}
	if _, err := mgr.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindMacOSApp); ErrorCodeOf(err) != ErrCodeBundleIncompatible {
		t.Fatalf("expected ErrCodeBundleIncompatible for macos_app on binary host, got %v", err)
	}
	macTarget := InstallTarget{Supported: true, Kind: InstallKindMacOSApp, Path: "/Applications/Pebble.app"}
	if kind, ok := CanServeSelfBundleFor(macTarget, "darwin", "arm64", "darwin", "arm64", InstallKindBinary); !ok || kind != InstallKindBinary {
		t.Fatalf("expected macos_app to serve darwin/arm64 binary, got kind=%q ok=%v", kind, ok)
	}
}
func TestStartApplyFromPeerBinaryAndChecksumRejection(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	t.Parallel()
	peerDir := t.TempDir()
	peerBin := filepath.Join(peerDir, "pebble")
	writeFakePebbleBinary(t, peerBin, "0.2.0", "feedbeef")
	peerBytes, err := os.ReadFile(peerBin)
	tbMust(t, err)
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
		StateDir: filepath.Join(localDir, "state"), CurrentVersion: "0.1.0", InstallTargetPath: localBin, RestartGrace: time.Millisecond,
		OnRestart: func(req RestartRequest) { restartCalled, restarted = true, req },
	})
	fetchFn := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		return DownloadPeerBundleToFile(ctx, srv.Client(), srv.URL+"/api/update/self-bundle", "tok", destPath, 0, onProgress)
	}
	mu.Lock()
	tamper = true
	mu.Unlock()
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "peer-a", PeerName: "Peer A", Version: "0.2.0", FetchBundle: fetchFn})
	tbFailIf(t, ErrorCodeOf(err) != ErrCodeChecksumMismatch, "expected checksum_mismatch on tampered bundle, got %v", err)
	tbFailNowIf(t, restartCalled, "OnRestart must not be called on checksum mismatch")
	mu.Lock()
	tamper = false
	mu.Unlock()
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "peer-a", PeerName: "Peer A", Version: "0.2.0", FetchBundle: fetchFn})
	tbFailIf(t, err != nil, "ApplyFromPeerSync valid bundle: %v", err)
	if wantLocalBin, _ := filepath.EvalSymlinks(localBin); !restartCalled || restarted.NewVersion != "0.2.0" || restarted.TargetPath != wantLocalBin {
		t.Fatalf("unexpected restart request: called=%v req=%+v (want target=%s)", restartCalled, restarted, wantLocalBin)
	}
	gotBytes, err := os.ReadFile(localBin)
	tbFailIf(t, err != nil || !bytes.Equal(gotBytes, peerBytes), "local binary was not swapped to peer copy (err=%v)", err)
}
func TestStartApplyFromPeerHeterogeneousFallbackToGitHub(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	t.Parallel()
	tmpDir := t.TempDir()
	newBin := filepath.Join(tmpDir, "pebble-new")
	writeFakePebbleBinary(t, newBin, "0.2.0", "gh2222")
	binRaw, err := os.ReadFile(newBin)
	tbMust(t, err)
	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	tbMust(t, tw.WriteHeader(&tar.Header{Name: "pebble_0.2.0/pebble", Mode: 0o755, Size: int64(len(binRaw))}))
	tbMust(t, tbDrop1(tw.Write(binRaw)))
	_ = tw.Close()
	_ = gz.Close()
	archiveBytes := tarBuf.Bytes()
	archiveSHA, assetName := sha256.Sum256(archiveBytes), fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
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
		StateDir: filepath.Join(tmpDir, "state"), CurrentVersion: "0.1.0", WebBase: ghSrv.URL, AllowPrivateHosts: true, InstallTargetPath: localBin, RestartGrace: time.Millisecond,
		OnRestart: func(req RestartRequest) { restarted = req.NewVersion },
	})
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{
		PeerID: "mac-peer", PeerName: "Mac Peer", Version: "0.2.0", FallbackToGitHub: true,
		FetchBundle: func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
			return DownloadPeerBundleToFile(ctx, peerSrv.Client(), peerSrv.URL+"/api/update/self-bundle", "", destPath, 0, onProgress)
		},
	})
	tbFailIf(t, err != nil, "heterogeneous fallback failed: %v", err)
	tbFailIf(t, restarted != "0.2.0", "expected restart into 0.2.0 via GitHub fallback, got %q", restarted)
}
func TestAutoFollowPeersDefaultTrueAndFailureCircuitBreaker(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	t.Parallel()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	tbMust(t, os.MkdirAll(stateDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "update.json"), []byte(`{"config":{"autoCheck":true,"interval":"6h","channel":"stable"}}`), 0o600))
	localBin := filepath.Join(dir, "pebble")
	writeFakePebbleBinary(t, localBin, "0.1.0", "old")
	mgr := NewManager(Options{StateDir: stateDir, CurrentVersion: "0.1.0", InstallTargetPath: localBin, RestartGrace: time.Millisecond, OnRestart: func(RestartRequest) {}})
	tbFailNowIf(t, !mgr.Status().Config.AutoFollowPeers, "expected legacy update.json to default AutoFollowPeers=true")
	calls := 0
	fetchFail := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		calls++
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: "bad signature"}
	}
	_, _ = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "p1", Version: "0.2.0", AutoTriggered: true, FetchBundle: fetchFail})
	_, _ = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "p1", Version: "0.2.0", AutoTriggered: true, FetchBundle: fetchFail})
	tbFailIf(t, calls != 1, "expected circuit breaker to suppress second auto fetch, got %d calls", calls)
	off := false
	tbMustf(t, tbDrop1(mgr.UpdateConfig(ConfigPatch{AutoFollowPeers: &off})), "UpdateConfig: %v")
	mgr2 := NewManager(Options{StateDir: stateDir, CurrentVersion: "0.1.0", InstallTargetPath: localBin})
	tbFailNowIf(t, mgr2.Status().Config.AutoFollowPeers, "expected AutoFollowPeers=false to persist across reloads")
}
func TestStartApplyFromPeerAutoFallbackUnpublishedSilentSkip(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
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
	mgr := NewManager(Options{StateDir: filepath.Join(tmpDir, "state"), CurrentVersion: "0.2.0", WebBase: ghSrv.URL, AllowPrivateHosts: true, InstallTargetPath: localBin, RestartGrace: time.Millisecond, OnRestart: func(RestartRequest) {}})
	fetchFn := func(ctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
		return DownloadPeerBundleToFile(ctx, peerSrv.Client(), peerSrv.URL+"/api/update/self-bundle", "", destPath, 0, onProgress)
	}
	st, err := mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "mac-peer", PeerName: "Mac Peer", Version: "0.2.1", AutoTriggered: true, FallbackToGitHub: true, FetchBundle: fetchFn})
	tbFailIf(t, err != nil, "expected nil error on silent unpublished auto-skip, got %v", err)
	tbFailIf(t, st.State == StateError || st.Error != "" || st.ErrorCode != "", "expected clean idle status after silent skip, got state=%q err=%q code=%q", st.State, st.Error, st.ErrorCode)
	_, err = mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "mac-peer", PeerName: "Mac Peer", Version: "0.2.1", AutoTriggered: true, FallbackToGitHub: true, FetchBundle: fetchFn})
	tbFailIf(t, err != nil, "second auto attempt should be skipped cleanly, got %v", err)
	mu.Lock()
	gotPeerCalls, gotGHCalls := peerCalls, ghCalls
	mu.Unlock()
	tbFailIf(t, gotPeerCalls != 1 || gotGHCalls != 1, "expected exactly 1 peer call and 1 GitHub call before circuit breaker tripped, got peer=%d gh=%d", gotPeerCalls, gotGHCalls)
	stManual, err := mgr.ApplyFromPeerSync(context.Background(), PeerApplyOptions{PeerID: "mac-peer", PeerName: "Mac Peer", Version: "0.2.1", AutoTriggered: false, FallbackToGitHub: true, FetchBundle: fetchFn})
	tbFailIf(t, ErrorCodeOf(err) != ErrCodeAssetNotFound, "expected ErrCodeAssetNotFound on manual fallback, got %v", err)
	tbFailIf(t, stManual.State != StateError || stManual.ErrorCode != ErrCodeAssetNotFound, "expected StateError with asset_not_found on manual fallback, got state=%q code=%q", stManual.State, stManual.ErrorCode)
}
