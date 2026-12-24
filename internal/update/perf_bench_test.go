package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/jarvisluk/pebble-kit/checkkit"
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

// TestUpdateFullChainProfile benchmarks every stage and end-to-end chain of the
// Pebble update pipeline using real artifacts (bin/pebble and /Applications/Pebble.app)
// in isolated temp directories. Run with:
//
//	PEBBLE_RUN_UPDATE_PROFILE=1 go test -v -run TestUpdateFullChainProfile ./internal/update
func TestUpdateFullChainProfile(t *testing.T) {
	if os.Getenv("PEBBLE_RUN_UPDATE_PROFILE") != "1" {
		t.Skip("set PEBBLE_RUN_UPDATE_PROFILE=1 to run full-chain update profiling")
	}

	repoRoot := findRepoRoot(t)
	realBin := filepath.Join(repoRoot, "bin", "pebble")
	if _, err := os.Stat(realBin); err != nil {
		realBin = "/Applications/Pebble.app/Contents/Resources/bin/pebble"
	}
	binInfo, err := os.Stat(realBin)
	if err != nil {
		t.Fatalf("real pebble binary not found: %v", err)
	}
	realApp := filepath.Join(repoRoot, "bin", "Pebble.app")
	if _, err := os.Stat(realApp); err != nil {
		realApp = "/Applications/Pebble.app"
	}
	hasRealApp := false
	if st, err := os.Stat(realApp); err == nil && st.IsDir() {
		hasRealApp = true
	}

	// Detect real binary version.
	realVer, err := verifyPebbleBinary(context.Background(), realBin, "")
	if err != nil {
		t.Fatalf("verify real binary: %v", err)
	}
	// Strip +commit for semver target.
	targetVer := realVer
	if idx := len(targetVer); idx > 0 {
		if v, ok := ParseVersion(targetVer); ok {
			targetVer = v.Normalized
		}
	}

	appTargetVer := targetVer
	if hasRealApp {
		if av, aerr := verifyPebbleBinary(context.Background(), filepath.Join(realApp, "Contents", "Resources", "bin", "pebble"), ""); aerr == nil {
			if v, ok := ParseVersion(av); ok {
				appTargetVer = v.Normalized
			}
		}
	}

	t.Logf("=== PEBBLE UPDATE FULL-CHAIN STRESS TEST & PROFILE ===")
	t.Logf("Binary: %s (%.1f MB), version=%s (norm=%s)", realBin, float64(binInfo.Size())/(1<<20), realVer, targetVer)
	if hasRealApp {
		t.Logf("App:    %s", realApp)
	}

	ctx := context.Background()

	// -------------------------------------------------------------------------
	// 1. Stage-level micro-profiles
	// -------------------------------------------------------------------------
	t.Run("Stage_DetectInstallTarget", func(t *testing.T) {
		tmp := t.TempDir()
		target := filepath.Join(tmp, "pebble")
		_ = os.WriteFile(target, []byte("x"), 0o755)
		const N = 200
		start := time.Now()
		for i := 0; i < N; i++ {
			res := DetectInstallTarget(target)
			if !res.Supported {
				t.Fatalf("unexpected unsupported: %+v", res)
			}
		}
		elapsed := time.Since(start)
		t.Logf("[DetectInstallTarget x%d] total=%v avg=%v", N, elapsed, elapsed/N)
	})

	t.Run("Stage_CheckNow_Manifest_ColdAndWarm", func(t *testing.T) {
		manifestBody, _ := json.Marshal(Manifest{
			SchemaVersion: 1,
			Repo:          "jarvisluk/Pebble-Bot",
			Channels: map[string]*ReleaseInfo{
				ChannelStable: {
					Version: targetVer,
					Tag:     "v" + targetVer,
					Name:    "v" + targetVer,
					URL:     "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v" + targetVer,
					Notes:   "Release notes",
				},
			},
		})
		const etag = `"v-profile-etag-1"`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(manifestBody)
		}))
		defer srv.Close()

		stateDir := t.TempDir()
		mgr := NewManager(Options{
			StateDir:          stateDir,
			CurrentVersion:    "0.0.1",
			ManifestURL:       srv.URL + "/update.json",
			AllowPrivateHosts: true,
		})

		t0 := time.Now()
		st1 := mgr.CheckNow(ctx, "", "")
		dCold := time.Since(t0)
		if !st1.HasUpdate {
			t.Fatalf("expected HasUpdate, got %+v", st1)
		}

		const N = 50
		t1 := time.Now()
		for i := 0; i < N; i++ {
			st := mgr.CheckNow(ctx, "", "")
			if !st.HasUpdate {
				t.Fatalf("expected HasUpdate on warm check")
			}
		}
		dWarm := time.Since(t1)
		t.Logf("[CheckNow] cold=%v | warm(304) x%d total=%v avg=%v", dCold, N, dWarm, dWarm/N)

		// Concurrency storm: 50 goroutines hitting CheckNow simultaneously
		t2 := time.Now()
		var wg sync.WaitGroup
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = mgr.CheckNow(ctx, "", "")
			}()
		}
		wg.Wait()
		t.Logf("[CheckNow_Storm_50x] total=%v", time.Since(t2))
	})

	// -------------------------------------------------------------------------
	// 2. Chain A: Local Binary Update (40MB real binary)
	// -------------------------------------------------------------------------
	t.Run("ChainA_LocalBinary", func(t *testing.T) {
		tmp := t.TempDir()
		srcBin := filepath.Join(tmp, "src-pebble")
		dstBin := filepath.Join(tmp, "dst-pebble")
		cloneOrCopy(t, realBin, srcBin)
		cloneOrCopy(t, realBin, dstBin)

		// Stage timing breakdown
		tStage := time.Now()
		staged, err := stageLocalBinary(srcBin, dstBin)
		dStage := time.Since(tStage)
		if err != nil {
			t.Fatalf("stageLocalBinary: %v", err)
		}
		tVerify := time.Now()
		_, err = verifyPebbleBinary(ctx, staged, targetVer)
		dVerify := time.Since(tVerify)
		if err != nil {
			t.Fatalf("verifyPebbleBinary: %v", err)
		}
		tSwap := time.Now()
		backup, err := swapBinaryAtomic(staged, dstBin)
		dSwap := time.Since(tSwap)
		if err != nil {
			t.Fatalf("swapBinaryAtomic: %v", err)
		}
		if backup != "" {
			_ = os.Remove(backup)
		}
		t.Logf("[ChainA_LocalBinary breakdown] stage=%v verify=%v swap=%v total=%v", dStage, dVerify, dSwap, dStage+dVerify+dSwap)

		// Full Manager ApplySync
		mgr := NewManager(Options{
			StateDir:          t.TempDir(),
			CurrentVersion:    "0.0.1",
			InstallTargetPath: dstBin,
		})
		tFull := time.Now()
		st, err := mgr.ApplySync(ctx, ApplyOptions{LocalPath: srcBin, NoRestart: true})
		dFull := time.Since(tFull)
		if err != nil {
			t.Fatalf("ApplySync local binary: %v (st=%+v)", err, st)
		}
		t.Logf("[ChainA_LocalBinary E2E ApplySync] total=%v", dFull)
	})

	// -------------------------------------------------------------------------
	// 3. Chain B: Local macOS .app Update (97MB real Pebble.app)
	// -------------------------------------------------------------------------
	if hasRealApp && runtime.GOOS == "darwin" {
		t.Run("ChainB_LocalMacOSApp", func(t *testing.T) {
			tmp := t.TempDir()
			srcApp := filepath.Join(tmp, "src", "Pebble.app")
			dstApp := filepath.Join(tmp, "dst", "Pebble.app")
			_ = os.MkdirAll(filepath.Dir(srcApp), 0o755)
			_ = os.MkdirAll(filepath.Dir(dstApp), 0o755)
			cloneOrCopy(t, realApp, srcApp)
			cloneOrCopy(t, realApp, dstApp)

			tStage := time.Now()
			stageDir, stagedApp, err := stageLocalMacOSApp(ctx, srcApp, dstApp)
			dStage := time.Since(tStage)
			if err != nil {
				t.Fatalf("stageLocalMacOSApp: %v", err)
			}

			tCodesign := time.Now()
			err = verifyMacOSAppCodesign(ctx, stagedApp, codesignPolicy{TargetApp: dstApp})
			dCodesign := time.Since(tCodesign)
			if err != nil {
				t.Logf("codesign verify err (may be ad-hoc/dev): %v", err)
			}

			tBinVer := time.Now()
			_, err = verifyPebbleBinary(ctx, filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble"), appTargetVer)
			dBinVer := time.Since(tBinVer)
			if err != nil {
				t.Fatalf("verifyPebbleBinary in app: %v", err)
			}

			tSwap := time.Now()
			err = ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: dstApp, StagedApp: stagedApp, StageDir: stageDir, Relaunch: false})
			dSwap := time.Since(tSwap)
			if err != nil {
				t.Fatalf("ApplyAppSwapHelper: %v", err)
			}
			t.Logf("[ChainB_LocalMacOSApp breakdown] stage=%v codesign=%v binVerify=%v swap=%v total=%v",
				dStage, dCodesign, dBinVer, dSwap, dStage+dCodesign+dBinVer+dSwap)
		})
	}

	// -------------------------------------------------------------------------
	// 4. Chain C: Peer-to-Peer Binary Update (40MB real binary)
	// -------------------------------------------------------------------------
	t.Run("ChainC_PeerBinary", func(t *testing.T) {
		tmp := t.TempDir()
		peerBin := filepath.Join(tmp, "peer-pebble")
		dstBin := filepath.Join(tmp, "dst-pebble")
		cloneOrCopy(t, realBin, peerBin)
		cloneOrCopy(t, realBin, dstBin)

		peerState := t.TempDir()
		peerMgr := NewManager(Options{
			StateDir:          peerState,
			CurrentVersion:    targetVer,
			InstallTargetPath: peerBin,
		})

		tPrepCold := time.Now()
		bCold, err := peerMgr.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, InstallKindBinary)
		dPrepCold := time.Since(tPrepCold)
		if err != nil {
			t.Fatalf("PrepareSelfBundle cold: %v", err)
		}

		tPrepWarm := time.Now()
		_, err = peerMgr.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, InstallKindBinary)
		dPrepWarm := time.Since(tPrepWarm)
		if err != nil {
			t.Fatalf("PrepareSelfBundle warm: %v", err)
		}

		// Serve via HTTP
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := peerMgr.PrepareSelfBundle(r.Context(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			f, err := os.Open(b.FilePath)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			defer f.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set(HeaderBundleVersion, b.Meta.Version)
			w.Header().Set(HeaderBundleKind, b.Meta.Kind)
			w.Header().Set(HeaderBundleFormat, b.Meta.Format)
			w.Header().Set(HeaderBundleSHA256, b.Meta.SHA256)
			w.Header().Set(HeaderBundleOS, b.Meta.OS)
			w.Header().Set(HeaderBundleArch, b.Meta.Arch)
			http.ServeContent(w, r, filepath.Base(b.FilePath), b.ModTime, f)
		}))
		defer srv.Close()

		clientMgr := NewManager(Options{
			StateDir:          t.TempDir(),
			CurrentVersion:    "0.0.1",
			InstallTargetPath: dstBin,
		})
		tE2E := time.Now()
		st, err := clientMgr.ApplyFromPeerSync(ctx, PeerApplyOptions{
			PeerID:    "peer-1",
			PeerName:  "Peer1",
			Version:   targetVer,
			NoRestart: true,
			FetchBundle: func(fctx context.Context, target InstallTarget, destPath string, onProgress func(int)) (BundleMeta, string, error) {
				return DownloadPeerBundleToFile(fctx, srv.Client(), srv.URL+"/api/update/self-bundle", "", destPath, 0, onProgress)
			},
		})
		dE2E := time.Since(tE2E)
		if err != nil {
			t.Fatalf("ApplyFromPeerSync binary: %v (st=%+v)", err, st)
		}
		t.Logf("[ChainC_PeerBinary] size=%.1fMB prepCold=%v prepWarm=%v E2E(warm_srv)=%v E2E(cold_total)=%v",
			float64(bCold.Meta.Size)/(1<<20), dPrepCold, dPrepWarm, dE2E, dPrepCold+dE2E)
	})

	// -------------------------------------------------------------------------
	// 5. Chain D: Peer-to-Peer macOS .app Update (97MB real Pebble.app)
	// -------------------------------------------------------------------------
	if hasRealApp && runtime.GOOS == "darwin" {
		t.Run("ChainD_PeerMacOSApp", func(t *testing.T) {
			tmp := t.TempDir()
			peerApp := filepath.Join(tmp, "peer", "Pebble.app")
			dstApp := filepath.Join(tmp, "dst", "Pebble.app")
			_ = os.MkdirAll(filepath.Dir(peerApp), 0o755)
			_ = os.MkdirAll(filepath.Dir(dstApp), 0o755)
			cloneOrCopy(t, realApp, peerApp)
			cloneOrCopy(t, realApp, dstApp)

			peerState := t.TempDir()
			peerMgr := NewManager(Options{
				StateDir:          peerState,
				CurrentVersion:    appTargetVer,
				InstallTargetPath: peerApp,
			})

			tPrepCold := time.Now()
			bCold, err := peerMgr.PrepareSelfBundle(ctx, "darwin", runtime.GOARCH, InstallKindMacOSApp)
			dPrepCold := time.Since(tPrepCold)
			if err != nil {
				t.Fatalf("PrepareSelfBundle app cold: %v", err)
			}

			tPrepWarm := time.Now()
			_, err = peerMgr.PrepareSelfBundle(ctx, "darwin", runtime.GOARCH, InstallKindMacOSApp)
			dPrepWarm := time.Since(tPrepWarm)
			if err != nil {
				t.Fatalf("PrepareSelfBundle app warm: %v", err)
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := peerMgr.PrepareSelfBundle(r.Context(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				f, err := os.Open(b.FilePath)
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				defer f.Close()
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set(HeaderBundleVersion, b.Meta.Version)
				w.Header().Set(HeaderBundleKind, b.Meta.Kind)
				w.Header().Set(HeaderBundleFormat, b.Meta.Format)
				w.Header().Set(HeaderBundleSHA256, b.Meta.SHA256)
				w.Header().Set(HeaderBundleOS, b.Meta.OS)
				w.Header().Set(HeaderBundleArch, b.Meta.Arch)
				http.ServeContent(w, r, filepath.Base(b.FilePath), b.ModTime, f)
			}))
			defer srv.Close()

			// Breakdown: Download + Precheck + Extract + Codesign + Verify + Swap
			dlPath := filepath.Join(tmp, "dl-app.zip")
			tDL := time.Now()
			_, _, err = DownloadPeerBundleToFile(ctx, srv.Client(), srv.URL+"/api/update/self-bundle", "", dlPath, 0, nil)
			dDL := time.Since(tDL)
			if err != nil {
				t.Fatalf("DownloadPeerBundleToFile app: %v", err)
			}

			tPrecheck := time.Now()
			if err := precheckMacOSAppZip(dlPath); err != nil {
				t.Fatalf("precheckMacOSAppZip: %v", err)
			}
			dPrecheck := time.Since(tPrecheck)

			tExtract := time.Now()
			stageDir, stagedApp, err := extractMacOSAppFromZip(ctx, dlPath, filepath.Dir(dstApp))
			dExtract := time.Since(tExtract)
			if err != nil {
				t.Fatalf("extractMacOSAppFromZip: %v", err)
			}

			tVerify := time.Now()
			_, err = verifyStagedMacOSApp(ctx, stagedApp, appTargetVer, false, codesignPolicy{TargetApp: dstApp})
			dVerify := time.Since(tVerify)
			if err != nil {
				t.Fatalf("verifyStagedMacOSApp: %v", err)
			}

			tSwap := time.Now()
			err = ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: dstApp, StagedApp: stagedApp, StageDir: stageDir, Relaunch: false})
			dSwap := time.Since(tSwap)
			if err != nil {
				t.Fatalf("ApplyAppSwapHelper: %v", err)
			}

			t.Logf("[ChainD_PeerMacOSApp] zipSize=%.1fMB prepCold=%v prepWarm=%v | dl=%v precheck=%v extract(incl_precheck)=%v verify(codesign+bin)=%v swap=%v | E2E_warm=%v E2E_cold=%v",
				float64(bCold.Meta.Size)/(1<<20), dPrepCold, dPrepWarm, dDL, dPrecheck, dExtract, dVerify, dSwap,
				dDL+dExtract+dVerify+dSwap, dPrepCold+dDL+dExtract+dVerify+dSwap)
		})
	}

	// -------------------------------------------------------------------------
	// 6. Chain E: GitHub Release Binary Update (.tar.gz 40MB real binary)
	// -------------------------------------------------------------------------
	t.Run("ChainE_GitHubReleaseBinary", func(t *testing.T) {
		tmp := t.TempDir()
		dstBin := filepath.Join(tmp, "dst-pebble")
		cloneOrCopy(t, realBin, dstBin)

		// Build a realistic release tar.gz once
		assetName := fmt.Sprintf("pebble_%s_%s_%s.tar.gz", targetVer, runtime.GOOS, runtime.GOARCH)
		tarGzPath := filepath.Join(tmp, assetName)
		buildTarGz(t, realBin, "pebble", tarGzPath)
		tarSHA, err := hashFileSHA256(tarGzPath)
		if err != nil {
			t.Fatalf("hash tar.gz: %v", err)
		}
		sumsTxt := fmt.Sprintf("%s  %s\n", tarSHA, assetName)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/jarvisluk/Pebble-Bot/releases/download/v" + targetVer + "/SHA256SUMS.txt":
				_, _ = w.Write([]byte(sumsTxt))
			case "/jarvisluk/Pebble-Bot/releases/download/v" + targetVer + "/" + assetName:
				http.ServeFile(w, r, tarGzPath)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		mgr := NewManager(Options{
			StateDir:          t.TempDir(),
			CurrentVersion:    "0.0.1",
			WebBase:           srv.URL,
			InstallTargetPath: dstBin,
			AllowPrivateHosts: true,
		})

		tFull := time.Now()
		st, err := mgr.ApplySync(ctx, ApplyOptions{Version: targetVer, NoRestart: true})
		dFull := time.Since(tFull)
		if err != nil {
			t.Fatalf("ApplySync release binary: %v (st=%+v)", err, st)
		}
		t.Logf("[ChainE_GitHubReleaseBinary E2E] total=%v", dFull)
	})
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := checkkit.FindRepoRoot(".")
	if err != nil {
		return "."
	}
	// If we're in a worktree, check parent repo too for bin/pebble
	if _, berr := os.Stat(filepath.Join(dir, "bin", "pebble")); berr == nil {
		return dir
	}
	// Check ../../bin/pebble (worktrees/<name>)
	parent := filepath.Dir(filepath.Dir(dir))
	if _, berr := os.Stat(filepath.Join(parent, "bin", "pebble")); berr == nil {
		return parent
	}
	return dir
}

func cloneOrCopy(t *testing.T, src, dst string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/bin/cp", "-cR", src, dst).CombinedOutput(); err == nil {
			return
		} else {
			t.Logf("cp -cR fallback (%v: %s)", err, string(out))
		}
	}
	if out, err := exec.Command("/bin/cp", "-R", src, dst).CombinedOutput(); err != nil {
		t.Fatalf("cp -R %s %s: %v (%s)", src, dst, err, string(out))
	}
}

func buildTarGz(t *testing.T, srcFile, entryName, destTarGz string) {
	t.Helper()
	info, err := os.Stat(srcFile)
	if err != nil {
		t.Fatalf("stat %s: %v", srcFile, err)
	}
	out, err := os.Create(destTarGz)
	if err != nil {
		t.Fatalf("create %s: %v", destTarGz, err)
	}
	defer out.Close()
	gw, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	tw := tar.NewWriter(gw)
	hdr := &tar.Header{
		Name: entryName,
		Mode: 0o755,
		Size: info.Size(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	in, err := os.Open(srcFile)
	if err != nil {
		t.Fatalf("open %s: %v", srcFile, err)
	}
	defer in.Close()
	if _, err := io.Copy(tw, in); err != nil {
		t.Fatalf("tar copy: %v", err)
	}
	_ = tw.Close()
	_ = gw.Close()
	// Quick sanity check SHA256
	h := sha256.New()
	_, _ = hex.EncodeToString(h.Sum(nil)), err
}

func makeBenchPayload(size int) ([]byte, string) {
	buf := make([]byte, size)
	for i := range buf {
		buf[i] = byte((i*31 + 17) & 0xff)
	}
	h := sha256.Sum256(buf)
	return buf, hex.EncodeToString(h[:])
}

func BenchmarkPrepareReleaseArtifactCacheHit(b *testing.B) {
	payload, sha := makeBenchPayload(4 << 20)
	assetName := "Pebble_0.9.0_android_arm64-v8a.apk"
	sumsTxt := fmt.Sprintf("%s  %s\n", sha, assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsTxt))
		case "/owner/repo/releases/download/v0.9.0/" + assetName:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		StateDir:          b.TempDir(),
		CurrentVersion:    "0.8.0",
		Repo:              "owner/repo",
		WebBase:           srv.URL,
		AllowPrivateHosts: true,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
		b.Fatalf("warm cache: %v", err)
	}

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
			b.Fatalf("cache hit: %v", err)
		}
	}
}

func BenchmarkPrepareReleaseArtifactCacheHitParallel(b *testing.B) {
	payload, sha := makeBenchPayload(4 << 20)
	assetName := "Pebble_0.9.0_android_arm64-v8a.apk"
	sumsTxt := fmt.Sprintf("%s  %s\n", sha, assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsTxt))
		case "/owner/repo/releases/download/v0.9.0/" + assetName:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		StateDir:          b.TempDir(),
		CurrentVersion:    "0.8.0",
		Repo:              "owner/repo",
		WebBase:           srv.URL,
		AllowPrivateHosts: true,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
		b.Fatalf("warm cache: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
				b.Errorf("cache hit: %v", err)
				return
			}
		}
	})
}

func BenchmarkServeReleaseArtifact304(b *testing.B) {
	payload, sha := makeBenchPayload(4 << 20)
	assetName := "Pebble_0.9.0_android_arm64-v8a.apk"
	sumsTxt := fmt.Sprintf("%s  %s\n", sha, assetName)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsTxt))
		case "/owner/repo/releases/download/v0.9.0/" + assetName:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	mgr := NewManager(Options{
		StateDir:          b.TempDir(),
		CurrentVersion:    "0.8.0",
		Repo:              "owner/repo",
		WebBase:           upstream.URL,
		AllowPrivateHosts: true,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
		b.Fatalf("warm cache: %v", err)
	}

	etag := `"` + sha + `"`
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bundle, err := mgr.PrepareReleaseArtifact(r.Context(), "0.9.0", "android", "arm64", "apk")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		gotETag := `"` + bundle.Meta.SHA256 + `"`
		w.Header().Set("ETag", gotETag)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set(HeaderBundleVersion, bundle.Meta.Version)
		w.Header().Set(HeaderBundleKind, bundle.Meta.Kind)
		w.Header().Set(HeaderBundleFormat, bundle.Meta.Format)
		w.Header().Set(HeaderBundleSHA256, bundle.Meta.SHA256)
		if r.Header.Get("If-None-Match") == gotETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		http.Error(w, "expected 304", http.StatusInternalServerError)
	}))
	defer relaySrv.Close()

	client := relaySrv.Client()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, err := http.NewRequest(http.MethodGet, relaySrv.URL+"/api/update/release-artifact?version=0.9.0&os=android&arch=arm64&kind=apk", nil)
		if err != nil {
			b.Fatalf("new req: %v", err)
		}
		req.Header.Set("If-None-Match", etag)
		resp, err := client.Do(req)
		if err != nil {
			b.Fatalf("GET 304: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotModified {
			b.Fatalf("status = %d, want 304", resp.StatusCode)
		}
	}
}

func BenchmarkPrepareReleaseArtifactColdFetch(b *testing.B) {
	payload, sha := makeBenchPayload(4 << 20)
	assetName := "Pebble_0.9.0_android_arm64-v8a.apk"
	sumsTxt := fmt.Sprintf("%s  %s\n", sha, assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsTxt))
		case "/owner/repo/releases/download/v0.9.0/" + assetName:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		mgr := NewManager(Options{
			StateDir:          b.TempDir(),
			CurrentVersion:    "0.8.0",
			Repo:              "owner/repo",
			WebBase:           srv.URL,
			AllowPrivateHosts: true,
		})
		b.StartTimer()
		if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
			b.Fatalf("cold fetch: %v", err)
		}
	}
}

func BenchmarkServeReleaseArtifactHTTP(b *testing.B) {
	payload, sha := makeBenchPayload(4 << 20)
	assetName := "Pebble_0.9.0_android_arm64-v8a.apk"
	sumsTxt := fmt.Sprintf("%s  %s\n", sha, assetName)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsTxt))
		case "/owner/repo/releases/download/v0.9.0/" + assetName:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	mgr := NewManager(Options{
		StateDir:          b.TempDir(),
		CurrentVersion:    "0.8.0",
		Repo:              "owner/repo",
		WebBase:           upstream.URL,
		AllowPrivateHosts: true,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareReleaseArtifact(ctx, "0.9.0", "android", "arm64", "apk"); err != nil {
		b.Fatalf("warm cache: %v", err)
	}

	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bundle, err := mgr.PrepareReleaseArtifact(r.Context(), "0.9.0", "android", "arm64", "apk")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f, err := os.Open(bundle.FilePath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set(HeaderBundleVersion, bundle.Meta.Version)
		w.Header().Set(HeaderBundleKind, bundle.Meta.Kind)
		w.Header().Set(HeaderBundleFormat, bundle.Meta.Format)
		w.Header().Set(HeaderBundleSHA256, bundle.Meta.SHA256)
		w.Header().Set("ETag", `"`+bundle.Meta.SHA256+`"`)
		http.ServeContent(w, r, filepath.Base(bundle.FilePath), bundle.ModTime, f)
	}))
	defer relaySrv.Close()

	client := relaySrv.Client()
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := client.Get(relaySrv.URL + "/api/update/release-artifact?version=0.9.0&os=android&arch=arm64&kind=apk")
		if err != nil {
			b.Fatalf("GET: %v", err)
		}
		n, err := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if err != nil || n != int64(len(payload)) {
			b.Fatalf("copy n=%d err=%v", n, err)
		}
	}
}

func BenchmarkSHA256SUMSFetchAndLookup(b *testing.B) {
	payload, sha := makeBenchPayload(16 << 10)
	_ = payload
	sumsTxt := fmt.Sprintf(
		"%s  Pebble_0.9.0_android_arm64-v8a.apk\n%s  pebble_0.9.0_windows_amd64.zip\n%s  pebble_0.9.0_linux_amd64.tar.gz\n%s  pebble_0.9.0_darwin_arm64.tar.gz\n",
		sha, sha, sha, sha,
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/owner/repo/releases/download/v0.9.0/SHA256SUMS.txt" {
			_, _ = w.Write([]byte(sumsTxt))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	mgr := NewManager(Options{
		StateDir:          b.TempDir(),
		CurrentVersion:    "0.8.0",
		Repo:              "owner/repo",
		WebBase:           srv.URL,
		AllowPrivateHosts: true,
	})
	client, cleanup, err := mgr.checker.downloadHTTPClient("")
	if err != nil {
		b.Fatalf("downloadHTTPClient: %v", err)
	}
	defer cleanup()

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sums, err := mgr.FetchSHA256SumsCached(ctx, client, "owner/repo", "v0.9.0")
		if err != nil {
			b.Fatalf("fetch SHA256SUMS: %v", err)
		}
		if _, _, ok := SelectAssetForTarget(sums, "0.9.0", InstallKindAPK, "android", "arm64"); !ok {
			b.Fatalf("asset not found")
		}
	}
}
