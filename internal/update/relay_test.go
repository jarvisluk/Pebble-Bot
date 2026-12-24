package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

func sha256HexBytes(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestSelectAssetForTargetAndroidAPK(t *testing.T) {
	t.Parallel()
	sums := ParseSHA256Sums(`
1111111111111111111111111111111111111111111111111111111111111111  Pebble_0.4.0_android_arm64-v8a.apk
2222222222222222222222222222222222222222222222222222222222222222  pebble-0.4.0-x86_64.apk
3333333333333333333333333333333333333333333333333333333333333333  Pebble_0.4.0_android_universal.apk
`)
	if name, _, ok := SelectAssetForTarget(sums, "v0.4.0", InstallKindAPK, "android", "arm64"); !ok || name != "Pebble_0.4.0_android_arm64-v8a.apk" {
		t.Fatalf("arm64 apk = (%q, %v), want Pebble_0.4.0_android_arm64-v8a.apk", name, ok)
	}
	if name, _, ok := SelectAssetForTarget(sums, "0.4.0", InstallKindAPK, "android", "amd64"); !ok || name != "pebble-0.4.0-x86_64.apk" {
		t.Fatalf("amd64 apk = (%q, %v), want pebble-0.4.0-x86_64.apk", name, ok)
	}
	if name, _, ok := SelectAssetForTarget(sums, "0.4.0", "", "android", "386"); !ok || name != "Pebble_0.4.0_android_universal.apk" {
		t.Fatalf("fallback universal apk = (%q, %v), want Pebble_0.4.0_android_universal.apk", name, ok)
	}
}

func TestExtractBinaryFromZipAndWindowsSwapHelper(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "pebble_0.5.0_windows_amd64.zip")
	zf, err := os.Create(zipPath)
	tbMust(t, err)
	zw := zip.NewWriter(zf)
	w, err := zw.Create("pebble.exe")
	tbMust(t, err)
	wantBin := []byte("fake-pebble-win-v0.5.0")
	_, err = w.Write(wantBin)
	tbMust(t, err)
	tbMust(t, zw.Close())
	tbMust(t, zf.Close())

	staged, err := extractBinaryFromZip(zipPath, dir)
	tbMust(t, err)
	gotStaged, err := os.ReadFile(staged)
	tbMust(t, err)
	tbGotEq(t, string(gotStaged), string(wantBin), "extracted binary = %q, want %q")

	target := filepath.Join(dir, "pebble.exe")
	tbMust(t, os.WriteFile(target, []byte("old-win-v0.4.0"), 0o755))
	stateDir := filepath.Join(dir, "state")
	err = ApplyWindowsSwapHelper(WindowsSwapHelperOptions{
		TargetPath:      target,
		StagedPath:      staged,
		StateDir:        stateDir,
		PreviousVersion: "0.4.0",
		NewVersion:      "0.5.0",
		Relaunch:        false,
	})
	tbMust(t, err)
	gotTarget, err := os.ReadFile(target)
	tbMust(t, err)
	tbGotEq(t, string(gotTarget), string(wantBin), "swapped target = %q, want %q")
	if _, err := os.Stat(target + ".prev"); err != nil {
		t.Fatalf("expected backup .prev to exist: %v", err)
	}
	if _, err := os.Stat(pendingHealthMarkerPath(stateDir)); err != nil {
		t.Fatalf("expected pending health marker to be written: %v", err)
	}
}

func TestPrepareReleaseArtifactSingleflightAndLRUCache(t *testing.T) {
	t.Parallel()
	apkPayload := []byte("fake-android-apk-bytes-v0.5.0")
	apkSHA := sha256HexBytes(apkPayload)
	winPayload := []byte("fake-windows-zip-bytes-v0.5.0")
	winSHA := sha256HexBytes(winPayload)

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.5.0/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  Pebble_0.5.0_android_arm64-v8a.apk\n%s  pebble_0.5.0_windows_amd64.zip\n", apkSHA, winSHA)
		case "/owner/repo/releases/download/v0.5.0/Pebble_0.5.0_android_arm64-v8a.apk":
			hits.Add(1)
			_, _ = w.Write(apkPayload)
		case "/owner/repo/releases/download/v0.5.0/pebble_0.5.0_windows_amd64.zip":
			hits.Add(1)
			_, _ = w.Write(winPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	localBin := filepath.Join(dir, "pebble")
	tbMust(t, os.WriteFile(localBin, []byte("self-bin"), 0o755))

	mgr := NewManager(Options{
		StateDir:          filepath.Join(dir, "state"),
		CurrentVersion:    "0.5.0",
		Repo:              "owner/repo",
		WebBase:           srv.URL,
		InstallTargetPath: localBin,
		AllowPrivateHosts: true,
	})

	// Fast path: matches host OS/Arch/Kind and currentVersion -> self-bundle.
	if runtime.GOOS != "windows" {
		sb, err := mgr.PrepareReleaseArtifact(context.Background(), "0.5.0", runtime.GOOS, runtime.GOARCH, InstallKindBinary)
		tbMust(t, err)
		tbGotEq(t, sb.Meta.Source, BundleSourceSelfBundle, "fast path source = %q, want %q")
	}

	// Singleflight concurrent fetches for the same Android APK.
	var wg sync.WaitGroup
	errs := make([]error, 4)
	results := make([]SelfBundle, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = mgr.PrepareReleaseArtifact(context.Background(), "0.5.0", "android", "arm64", "")
		}(i)
	}
	wg.Wait()
	for i := 0; i < 4; i++ {
		tbMust(t, errs[i])
		tbGotEq(t, results[i].Meta.Source, BundleSourceRelayCache, "relay source = %q, want %q")
		tbGotEq(t, results[i].Meta.Format, BundleFormatAPK, "relay format = %q, want %q")
		tbGotEq(t, results[i].Meta.SHA256, apkSHA, "relay sha = %q, want %q")
	}
	tbFailIf(t, hits.Load() != 1, "expected singleflight to download APK once, got %d hits", hits.Load())

	// Second call hits disk LRU cache without fetching again.
	cached, err := mgr.PrepareReleaseArtifact(context.Background(), "0.5.0", "android", "arm64", "apk")
	tbMust(t, err)
	tbGotEq(t, cached.Meta.SHA256, apkSHA, "cached sha = %q, want %q")
	tbFailIf(t, hits.Load() != 1, "expected cache hit without extra download, got %d hits", hits.Load())

	// Tight LRU limit evicts the older Android APK when Windows zip is cached.
	mgr.SetRelayCacheMaxBytes(int64(len(winPayload)) + 4)
	winB, err := mgr.PrepareReleaseArtifact(context.Background(), "0.5.0", "windows", "amd64", "binary")
	tbMust(t, err)
	tbGotEq(t, winB.Meta.Format, BundleFormatZip, "windows format = %q, want %q")
	tbFailIf(t, mgr.RelayCacheSize() > int64(len(winPayload))+4, "expected LRU eviction to cap cache size, got %d", mgr.RelayCacheSize())
}
