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
	"sync/atomic"
	"testing"
	"time"
)

func buildFakeBinaryTarGz(t *testing.T, ver, scriptBody string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw, name, data := tar.NewWriter(gz), fmt.Sprintf("pebble_%s_%s_%s/pebble", ver, runtime.GOOS, runtime.GOARCH), []byte(scriptBody)
	hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}
	tbMustf(t, tw.WriteHeader(hdr), "tar header: %v")
	tbMustf(t, tbDrop1(tw.Write(data)), "tar write: %v")
	tbMustf(t, tw.Close(), "tar close: %v")
	tbMustf(t, gz.Close(), "gzip close: %v")
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}
func TestParseSHA256SumsAndSelectAsset(t *testing.T) {
	t.Parallel()
	raw := `
# release checksums
0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  pebble_0.3.0_linux_amd64.tar.gz
fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210 *./Pebble_0.3.0_macos_universal.zip
1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff  Pebble_0.3.0_windows_desktop_amd64.zip
aaaabbbbccccddddeeeeffff0000111122223333444455556666777788889999  pebble_0.3.0_windows_amd64.zip
badline
`
	sums := ParseSHA256Sums(raw)
	tbFailIf(t, len(sums) != 4, "expected 4 entries, got %+v", sums)
	name, sha, ok := SelectAssetForTarget(sums, "v0.3.0", InstallKindBinary, "linux", "amd64")
	tbFailIf(t, !ok || name != "pebble_0.3.0_linux_amd64.tar.gz" || sha != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "unexpected binary match: name=%q sha=%q ok=%v", name, sha, ok)
	appName, appSHA, ok := SelectAssetForTarget(sums, "0.3.0", InstallKindMacOSApp, "darwin", "arm64")
	tbFailIf(t, !ok || appName != "Pebble_0.3.0_macos_universal.zip" || appSHA != "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210", "unexpected macOS fallback match: name=%q sha=%q ok=%v", appName, appSHA, ok)
	winAppName, winAppSHA, ok := SelectAssetForTarget(sums, "v0.3.0", InstallKindWindowsApp, "windows", "amd64")
	tbFailIf(t, !ok || winAppName != "Pebble_0.3.0_windows_desktop_amd64.zip" || winAppSHA != "1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff", "unexpected Windows desktop match: name=%q sha=%q ok=%v", winAppName, winAppSHA, ok)
	legacyWinSums := map[string]string{"Pebble_0.3.0_windows_amd64.zip": "1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff"}
	legacyWinName, legacyWinSHA, ok := SelectAssetForTarget(legacyWinSums, "v0.3.0", InstallKindWindowsApp, "windows", "amd64")
	tbFailIf(t, !ok || legacyWinName != "Pebble_0.3.0_windows_amd64.zip" || legacyWinSHA != "1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff", "unexpected legacy Windows desktop fallback match: name=%q sha=%q ok=%v", legacyWinName, legacyWinSHA, ok)
	winBinName, winBinSHA, ok := SelectAssetForTarget(sums, "0.3.0", InstallKindBinary, "windows", "amd64")
	tbFailIf(t, !ok || winBinName != "pebble_0.3.0_windows_amd64.zip" || winBinSHA != "aaaabbbbccccddddeeeeffff0000111122223333444455556666777788889999", "unexpected Windows CLI match: name=%q sha=%q ok=%v", winBinName, winBinSHA, ok)
	unifiedWinSums := map[string]string{"Pebble_0.3.0_windows_desktop_amd64.zip": "1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff"}
	unifiedWinName, unifiedWinSHA, ok := SelectAssetForTarget(unifiedWinSums, "0.3.0", InstallKindBinary, "windows", "amd64")
	tbFailIf(t, !ok || unifiedWinName != "Pebble_0.3.0_windows_desktop_amd64.zip" || unifiedWinSHA != "1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff", "unexpected unified Windows CLI fallback match: name=%q sha=%q ok=%v", unifiedWinName, unifiedWinSHA, ok)
}
func TestDetectInstallTarget(t *testing.T) {
	t.Setenv("PEBBLE_SELF_UPDATE_TARGET", "")
	dev, wantReason := DetectInstallTarget(""), ReasonDevBuild
	tbFailIf(t, dev.Supported || dev.Reason != wantReason, "expected %s for go test binary, got %+v", wantReason, dev)
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755))
	got := detectInstallTargetFor(bin, "linux")
	tbFailIf(t, !got.Supported || got.Kind != InstallKindBinary || !samePathOrFile(got.Path, bin), "expected writable binary target, got %+v", got)
	appBinDir := filepath.Join(tmp, "Pebble.app", "Contents", "Resources", "bin")
	tbMust(t, os.MkdirAll(appBinDir, 0o755))
	appBin := filepath.Join(appBinDir, "pebble")
	tbMust(t, os.WriteFile(appBin, []byte("#!/bin/sh\n"), 0o755))
	appTarget := detectInstallTargetFor(appBin, "darwin")
	if wantApp := filepath.Join(tmp, "Pebble.app"); !appTarget.Supported || appTarget.Kind != InstallKindMacOSApp || !samePathOrFile(appTarget.Path, wantApp) {
		t.Fatalf("expected writable macOS app target %s, got %+v", wantApp, appTarget)
	}
}
func TestManagerApplyBinaryWithGracefulDrain(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	tbFailIf(t, err != nil, "resolve temp dir: %v", err)
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))
	newScript := "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n"
	archiveBytes, archiveSHA := buildFakeBinaryTarGz(t, "0.2.0", newScript)
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sumsBody := fmt.Sprintf("%s  %s\n", archiveSHA, assetName)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/" + assetName:
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	drainStarted, releaseDrain, restartCh := make(chan struct{}), make(chan struct{}), make(chan RestartRequest, 1)
	var statesMu sync.Mutex
	var states []string
	var drainEvents []DrainStatus
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.1.0",
		WebBase:           srv.URL,
		InstallTargetPath: targetBin,
		AllowPrivateHosts: true,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			BeginDrain: func(reason string) DrainStatus {
				close(drainStarted)
				return DrainStatus{ActiveTurns: 1, PendingInputs: 1}
			},
			EndDrain: func() {},
			WaitDrained: func(ctx context.Context, onChange func(DrainStatus)) error {
				onChange(DrainStatus{ActiveTurns: 1, PendingInputs: 1})
				select {
				case <-releaseDrain:
					onChange(DrainStatus{ActiveTurns: 0, PendingInputs: 0})
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		},
		OnRestart: func(req RestartRequest) { restartCh <- req },
		OnChange: func(st Status) {
			statesMu.Lock()
			states = append(states, st.State)
			tbIf(st.Drain != nil, func() { drainEvents = append(drainEvents, *st.Drain) })
			statesMu.Unlock()
		},
	})
	st, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.2.0"})
	tbFailIf(t, err != nil, "StartApply: %v", err)
	tbFailIf(t, st.State != StateDownloading, "expected initial state downloading, got %+v", st)
	select {
	case <-drainStarted:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for drain stage; status=%+v", mgr.Status())
	}
	rawBefore, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(rawBefore), "0.1.0"), "target binary changed prematurely during drain: %q err=%v", string(rawBefore), err)
	close(releaseDrain)
	var req RestartRequest
	select {
	case req = <-restartCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for OnRestart; status=%+v", mgr.Status())
	}
	tbFailIf(t, req.Kind != InstallKindBinary || req.NewVersion != "0.2.0" || req.TargetPath != targetBin || req.Exec == nil, "unexpected restart request: %+v", req)
	rawAfter, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(rawAfter), "0.2.0"), "expected replaced binary 0.2.0, got %q err=%v", string(rawAfter), err)
	statesMu.Lock()
	defer statesMu.Unlock()
	joined := strings.Join(states, ",")
	for _, want := range []string{StateDownloading, StateVerifying, StateDraining, StateRestarting} {
		tbFailIf(t, !strings.Contains(joined, want), "expected state %q in transitions %v", want, states)
	}
	tbFailIf(t, len(drainEvents) == 0 || drainEvents[0].ActiveTurns != 1, "expected drain status events with activeTurns=1, got %+v", drainEvents)
}
func TestManagerApplyChecksumMismatchNeverDrains(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))
	archiveBytes, _ := buildFakeBinaryTarGz(t, "0.2.0", "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n")
	assetName, badSHA := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH), strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", badSHA, assetName)))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/" + assetName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var drainCalled atomic.Bool
	mgr := NewManager(Options{
		StateDir: filepath.Join(tmp, "state"), CurrentVersion: "0.1.0", WebBase: srv.URL, InstallTargetPath: targetBin, AllowPrivateHosts: true,
		Drain: &DrainHooks{
			BeginDrain: func(string) DrainStatus {
				drainCalled.Store(true)
				return DrainStatus{}
			},
		},
	})
	st, err := mgr.ApplySync(context.Background(), ApplyOptions{Version: "0.2.0"})
	tbFailIf(t, err == nil || ErrorCodeOf(err) != ErrCodeChecksumMismatch || st.ErrorCode != ErrCodeChecksumMismatch, "expected checksum_mismatch error, got st=%+v err=%v", st, err)
	tbFailNowIf(t, drainCalled.Load(), "BeginDrain must NOT be called when checksum verification fails")
	raw, _ := os.ReadFile(targetBin)
	tbFailIf(t, !strings.Contains(string(raw), "0.1.0"), "target binary must remain untouched on checksum failure")
}
func TestManagerCancelDuringDrainRestoresHub(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))
	archiveBytes, archiveSHA := buildFakeBinaryTarGz(t, "0.2.0", "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n")
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", archiveSHA, assetName)))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.2.0/" + assetName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	inDrain := make(chan struct{})
	var endDrainCalled atomic.Bool
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.1.0",
		WebBase:           srv.URL,
		InstallTargetPath: targetBin,
		AllowPrivateHosts: true,
		Drain: &DrainHooks{
			BeginDrain: func(string) DrainStatus {
				close(inDrain)
				return DrainStatus{ActiveTasks: 2}
			},
			EndDrain: func() { endDrainCalled.Store(true) },
			WaitDrained: func(ctx context.Context, onChange func(DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
		},
	})
	mgr.mu.Lock()
	mgr.latest, mgr.state = &ReleaseInfo{Version: "0.2.0", Tag: "v0.2.0", URL: srv.URL + "/releases/tag/v0.2.0"}, StateAvailable
	mgr.mu.Unlock()
	tbMustf(t, tbDrop1(mgr.StartApply(context.Background(), ApplyOptions{})), "StartApply: %v")
	select {
	case <-inDrain:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for draining state")
	}
	st := tbVal(mgr.CancelApply())(t, "CancelApply: %v")
	tbFailNowIf(t, !endDrainCalled.Load(), "expected EndDrain to be called when update is cancelled")
	tbFailIf(t, st.State != StateAvailable || st.Drain != nil, "expected restored available state after cancel, got %+v", st)
	raw, _ := os.ReadFile(targetBin)
	tbFailIf(t, !strings.Contains(string(raw), "0.1.0"), "target binary must remain 0.1.0 after cancellation")
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		tbLazyF(t, strings.HasPrefix(e.Name(), ".pebble-update-"), "leaked staged temp file: %s", func() []any { return []any{e.Name()} })
	}
}
func TestApplyAppSwapHelperAtomicSwap(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	targetApp, stageDir := filepath.Join(tmp, "Pebble.app"), filepath.Join(tmp, ".pebble-app-update-test")
	stagedApp := filepath.Join(stageDir, "Pebble.app")
	tbMust(t, os.MkdirAll(filepath.Join(targetApp, "Contents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(targetApp, "Contents", "ver.txt"), []byte("0.1.0"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(stagedApp, "Contents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(stagedApp, "Contents", "ver.txt"), []byte("0.2.0"), 0o644))
	tbMustf(t, ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: targetApp, StagedApp: stagedApp, StageDir: stageDir, Relaunch: false}), "ApplyAppSwapHelper: %v")
	got, err := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
	tbFailIf(t, err != nil || string(got) != "0.2.0", "expected swapped app version 0.2.0, got %q err=%v", string(got), err)
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected stageDir to be cleaned up")
	}
	if _, err := os.Stat(targetApp + ".prev"); !os.IsNotExist(err) {
		t.Fatalf("expected backup app to be cleaned up")
	}
}
func TestApplyLocalBinaryWithIdleWaitAndSupersede(t *testing.T) {
	t.Parallel()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old0000\"}'\n"), 0o755))
	stage1 := filepath.Join(tmp, "build1-pebble")
	tbMust(t, os.WriteFile(stage1, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"abc1234\"}'\n"), 0o755))
	stage2 := filepath.Join(tmp, "build2-pebble")
	tbMust(t, os.WriteFile(stage2, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"def5678\"}'\n"), 0o755))
	badBin := filepath.Join(tmp, "broken-pebble")
	tbMust(t, os.WriteFile(badBin, []byte("#!/bin/sh\nexit 1\n"), 0o755))
	releaseIdle := make(chan struct{})
	var waitIdleCalls, beginDrainCalls atomic.Int32
	restartCh := make(chan RestartRequest, 1)
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			WaitIdle: func(ctx context.Context, quiet time.Duration, onChange func(DrainStatus)) error {
				call := waitIdleCalls.Add(1)
				tbIf(onChange != nil, func() { onChange(DrainStatus{ActiveTurns: 1}) })
				if call == 1 {
					<-ctx.Done()
					return ctx.Err()
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-releaseIdle:
					return nil
				}
			},
			BeginDrain: func(string) DrainStatus {
				beginDrainCalls.Add(1)
				return DrainStatus{}
			},
			WaitDrained: func(context.Context, func(DrainStatus)) error { return nil },
		},
		OnRestart: func(req RestartRequest) { restartCh <- req },
	})
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: targetBin, IdleSeconds: 10}); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for self-target path, got err=%v", err)
	}
	st1, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: stage1, IdleSeconds: 30})
	tbFailIf(t, err != nil, "StartApply stage1: %v", err)
	tbFailIf(t, st1.State != StateWaitingIdle || !st1.LocalSource || st1.TargetVersion != "0.4.5+abc1234", "unexpected stage1 status: %+v", st1)
	tbFailIf(t, st1.Drain == nil || st1.Drain.IdleSeconds != 30, "expected IdleSeconds=30 in status, got %+v", st1.Drain)
	tbFailNowIf(t, beginDrainCalls.Load() != 0, "BeginDrain must not be called while waiting for idle")
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: badBin, IdleSeconds: 30}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for broken local binary, got err=%v", err)
	}
	if cur := mgr.Status(); cur.State != StateWaitingIdle || cur.TargetVersion != "0.4.5+abc1234" {
		t.Fatalf("broken local build must not disturb existing armed update, got %+v", cur)
	}
	st2, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: stage2, IdleSeconds: 15})
	tbFailIf(t, err != nil, "StartApply stage2 supersede: %v", err)
	tbFailIf(t, st2.State != StateWaitingIdle || st2.TargetVersion != "0.4.5+def5678" || st2.Drain == nil || st2.Drain.IdleSeconds != 15, "unexpected superseded status: %+v", st2)
	close(releaseIdle)
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.4.5+def5678", "expected superseded target version 0.4.5+def5678, got %+v", req)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for restart after idle release")
	}
	raw, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(raw), "def5678"), "expected target binary swapped to stage2 (def5678), got %q err=%v", string(raw), err)
	tbLazyF(t, beginDrainCalls.Load() != 1, "expected BeginDrain called once after idle wait, got %d", func() []any { return []any{beginDrainCalls.Load()} })
}
func TestApplyLocalMacOSAppStagingAndSwap(t *testing.T) {
	tbIf(runtime.GOOS != "darwin", func() { t.Skip("macos_app install target detection is darwin-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetApp := filepath.Join(tmp, "Pebble.app")
	targetBin := filepath.Join(targetApp, "Contents", "Resources", "bin", "pebble")
	tbMust(t, os.MkdirAll(filepath.Dir(targetBin), 0o755))
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old111\"}'\n"), 0o755))
	stagedSrc := filepath.Join(tmp, "build-stage", "Pebble.app")
	stagedSrcBin := filepath.Join(stagedSrc, "Contents", "Resources", "bin", "pebble")
	tbMust(t, os.MkdirAll(filepath.Dir(stagedSrcBin), 0o755))
	tbMust(t, os.WriteFile(stagedSrcBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"new222\"}'\n"), 0o755))
	mgr := NewManager(Options{StateDir: filepath.Join(tmp, "state"), CurrentVersion: "0.4.5", InstallTargetPath: targetBin, SkipCodesignVerify: true})
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: targetApp, NoRestart: true}); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for self-target app, got err=%v", err)
	}
	st, err := mgr.ApplySync(context.Background(), ApplyOptions{LocalPath: stagedSrc, NoRestart: true})
	tbFailIf(t, err != nil, "ApplySync local macOS app: %v", err)
	tbFailIf(t, st.State != StateUpToDate, "expected up_to_date after NoRestart swap, got %+v", st)
	got, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(got), "new222"), "expected swapped app binary to contain new222, got %q err=%v", string(got), err)
}
func TestApplyWaitingIdleCancelCleansUpStagedFile(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\"}'\n"), 0o755))
	stageBin := filepath.Join(tmp, "staged-pebble")
	tbMust(t, os.WriteFile(stageBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"cafebabe\"}'\n"), 0o755))
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		Drain: &DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) DrainStatus { return DrainStatus{} },
		},
	})
	st, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: stageBin, IdleSeconds: 60})
	tbFailIf(t, err != nil || st.State != StateWaitingIdle, "expected waiting_idle, got st=%+v err=%v", st, err)
	cancelled := tbVal(mgr.CancelApply())(t, "CancelApply: %v")
	tbFailIf(t, cancelled.State != StateIdle || cancelled.LocalSource || cancelled.Drain != nil, "expected clean idle status after cancel, got %+v", cancelled)
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		tbLazyF(t, strings.HasPrefix(e.Name(), ".pebble-update-"), "leaked staged temp file after waiting_idle cancel: %s", func() []any { return []any{e.Name()} })
	}
}
func TestExtractBinaryFromTarGzRejectsUnsafePathAndMissingBinary(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	writeTar := func(name, entryName string, body []byte) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		tbMust(t, tw.WriteHeader(&tar.Header{Name: entryName, Mode: 0o755, Size: int64(len(body))}))
		tbMust(t, tbDrop1(tw.Write(body)))
		tbMust(t, tw.Close())
		tbMust(t, gz.Close())
		tbMust(t, os.WriteFile(p, buf.Bytes(), 0o600))
		return p
	}
	evilArchive := writeTar("evil.tar.gz", "../pebble", []byte("evil"))
	if _, err := extractBinaryFromTarGz(evilArchive, tmp); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for unsafe archive path, got %v", err)
	}
	missingArchive := writeTar("missing.tar.gz", "other-file", []byte("data"))
	if _, err := extractBinaryFromTarGz(missingArchive, tmp); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed when pebble binary is absent, got %v", err)
	}
}
func TestStreamURLToFileMapsRateLimitAndSizeErrors(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/big":
			_, _ = w.Write(bytes.Repeat([]byte("x"), 256))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, tmp := &Checker{CurrentVersion: "0.1.0", HTTPClient: srv.Client(), AllowPrivateHosts: true}, t.TempDir()
	if _, status, err := c.streamURLToFile(context.Background(), srv.Client(), srv.URL+"/429", "", "", filepath.Join(tmp, "a"), 1024, nil); status != http.StatusTooManyRequests || ErrorCodeOf(err) != ErrCodeRateLimited {
		t.Fatalf("expected rate_limited (429), got status=%d err=%v", status, err)
	}
	if _, _, err := c.streamURLToFile(context.Background(), srv.Client(), srv.URL+"/big", "", "", filepath.Join(tmp, "b"), 64, nil); ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed on maxBytes exceeded, got err=%v", err)
	}
}
func TestVerifyPebbleBinaryFailClosedAndScrubbedEnv(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("sh script test is unix-only") })
	tmp := t.TempDir()
	t.Setenv("PEBBLE_API_TOKEN", "super-secret-api-token")
	t.Setenv("GITHUB_TOKEN", "ghp_supersecret")
	nonSemverBin := filepath.Join(tmp, "dev-pebble")
	tbMust(t, os.WriteFile(nonSemverBin, []byte("#!/bin/sh\necho '{\"version\":\"dev\"}'\n"), 0o755))
	if _, err := verifyPebbleBinary(context.Background(), nonSemverBin, "0.2.0"); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for non-SemVer output, got %v", err)
	}
	envDumpFile, envSpyBin := filepath.Join(tmp, "env.txt"), filepath.Join(tmp, "spy-pebble")
	script := fmt.Sprintf("#!/bin/sh\nprintf 'API=%%s\\nGH=%%s\\n' \"$PEBBLE_API_TOKEN\" \"$GITHUB_TOKEN\" > %q\necho '{\"version\":\"0.2.0\"}'\n", envDumpFile)
	tbMust(t, os.WriteFile(envSpyBin, []byte(script), 0o755))
	ver, err := verifyPebbleBinary(context.Background(), envSpyBin, "0.2.0")
	tbFailIf(t, err != nil || ver != "0.2.0", "verifyPebbleBinary spy: ver=%q err=%v", ver, err)
	leaked := tbVal(os.ReadFile(envDumpFile))(t, "read env dump: %v")
	tbFailIf(t, strings.Contains(string(leaked), "super-secret") || strings.Contains(string(leaked), "ghp_"), "staged binary inherited secret env vars: %q", string(leaked))
}
func TestCodesignFailClosedAndRequirementBuilder(t *testing.T) {
	origPath := codesignBinaryPath
	codesignBinaryPath = filepath.Join(t.TempDir(), "nonexistent-codesign")
	defer func() { codesignBinaryPath = origPath }()
	if err := verifyMacOSAppCodesign(context.Background(), "/tmp/Fake.app", codesignPolicy{}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed when codesign binary is missing, got %v", err)
	}
	devIDOut := `Executable=/Applications/Pebble.app/Contents/MacOS/Pebble
Identifier=com.pebble.desktop
Format=app bundle with Mach-O universal (x86_64 arm64)
Authority=Developer ID Application: Pebble Inc (TEAM123456)
Authority=Developer ID Certification Authority
Authority=Apple Root CA
TeamIdentifier=TEAM123456
`
	info := parseCodesignInfo(devIDOut)
	tbFailIf(t, !info.IsDeveloperID || info.IsAdHoc || info.TeamID != "TEAM123456" || info.Identifier != "com.pebble.desktop", "unexpected parsed codesign info: %+v", info)
	req := buildCodesignRequirement(info)
	for _, want := range []string{`anchor apple generic`, `identifier "com.pebble.desktop"`, `1.2.840.113635.100.6.2.6`, `1.2.840.113635.100.6.1.13`, `certificate leaf[subject.OU] = "TEAM123456"`} {
		tbFailIf(t, !strings.Contains(req, want), "Developer ID codesign requirement missing %q: %s", want, req)
	}
	adhocOut := "Identifier=local.pebble.mac\nSignature=adhoc\nTeamIdentifier=not set\n"
	adhoc := parseCodesignInfo(adhocOut)
	tbFailIf(t, !adhoc.IsAdHoc || adhoc.TeamID != "" || buildCodesignRequirement(adhoc) != "", "unexpected adhoc codesign info: %+v", adhoc)
}
func TestApplyAppSwapHelperGuardsTimeoutRollbackAndPathInvariants(t *testing.T) {
	tmp := t.TempDir()
	targetApp, stageDir := filepath.Join(tmp, "Pebble.app"), filepath.Join(tmp, ".pebble-app-update-guard")
	stagedApp := filepath.Join(stageDir, "Pebble.app")
	makeApp := func(p, ver string) {
		t.Helper()
		tbMust(t, os.MkdirAll(filepath.Join(p, "Contents"), 0o755))
		tbMust(t, os.WriteFile(filepath.Join(p, "Contents", "ver.txt"), []byte(ver), 0o644))
	}
	makeApp(targetApp, "0.1.0")
	makeApp(stagedApp, "0.2.0")
	innocentDir := filepath.Join(tmp, "keep-me")
	tbMust(t, os.MkdirAll(innocentDir, 0o755))
	tbFailNowIf(t, ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: targetApp, StagedApp: stagedApp, StageDir: innocentDir}) == nil, "expected error for non-.pebble-app-update-* StageDir")
	tbMustf(t, tbDrop1(os.Stat(innocentDir)), "invalid StageDir must not be deleted: %v")
	tbFailNowIf(t, ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: filepath.Join(tmp, "not-a-bundle"), StagedApp: stagedApp}) == nil, "expected error for non-.app TargetApp")
	if ppid := os.Getppid(); ppid > 1 {
		err := ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: targetApp, StagedApp: stagedApp, StageDir: stageDir, WaitPIDs: []int{ppid}, WaitTimeout: 120 * time.Millisecond})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), "timed out"), "expected wait timeout error for live PID %d, got %v", ppid, err)
		got, _ := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
		tbFailIf(t, string(got) != "0.1.0", "target app must remain 0.1.0 after wait timeout, got %q", string(got))
		tbFailIf(t, isPIDInsideBundle(ppid, targetApp), "unrelated parent PID %d must not be reported inside %s", ppid, targetApp)
	}
	if runtime.GOOS == "darwin" {
		origRelaunch := relaunchMacOSAppFn
		relaunchMacOSAppFn = func(string, bool) error { return fmt.Errorf("simulated launch failure") }
		defer func() { relaunchMacOSAppFn = origRelaunch }()
		err := ApplyAppSwapHelper(AppSwapHelperOptions{TargetApp: targetApp, StagedApp: stagedApp, StageDir: stageDir, Relaunch: true})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), "simulated launch failure"), "expected relaunch failure error, got %v", err)
		got, rerr := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
		tbFailIf(t, rerr != nil || string(got) != "0.1.0", "expected rollback to 0.1.0 after relaunch failure, got %q err=%v", string(got), rerr)
	}
}
func TestManagerOnRestartNilDoesNotWedgeAndEndsDrain(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))
	stageBin := filepath.Join(tmp, "new-pebble")
	tbMust(t, os.WriteFile(stageBin, []byte("#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n"), 0o755))
	var endDrainCount atomic.Int32
	mgr := NewManager(Options{StateDir: filepath.Join(tmp, "state"), CurrentVersion: "0.1.0", InstallTargetPath: targetBin, OnRestart: nil, Drain: &DrainHooks{BeginDrain: func(string) DrainStatus { return DrainStatus{} }, EndDrain: func() { endDrainCount.Add(1) }, WaitDrained: func(context.Context, func(DrainStatus)) error { return nil }}})
	st, err := mgr.ApplySync(context.Background(), ApplyOptions{LocalPath: stageBin})
	tbFailIf(t, err == nil || ErrorCodeOf(err) != ErrCodeApplyFailed, "expected ErrCodeApplyFailed when OnRestart is nil, got st=%+v err=%v", st, err)
	tbFailIf(t, st.State == StateRestarting || st.State != StateError, "manager must not wedge in StateRestarting; expected StateError, got %+v", st)
	tbLazyF(t, endDrainCount.Load() != 1, "expected EndDrain called once, got %d", func() []any { return []any{endDrainCount.Load()} })
	raw, _ := os.ReadFile(targetBin)
	tbFailIf(t, !strings.Contains(string(raw), "0.1.0"), "target binary must remain 0.1.0 when OnRestart is nil")
}
func TestDowngradeGuardChannelOverrideIsolationAndPrereleaseRejection(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.5.0\"}'\n"), 0o755))
	var manifestHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			manifestHits.Add(1)
			if r.Header.Get("If-None-Match") == `"stable-etag"` {
				w.Header().Set("ETag", `"stable-etag"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"stable-etag"`)
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.5.0", "tag": "v0.5.0", "url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.5.0"},
					"prerelease": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.6.0-rc.1", "prerelease": true}
				}
			}`))
		case "/bad-stable-manifest.json":
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.6.0-rc.1", "prerelease": true}
				}
			}`))
		case "/bad-url-manifest.json":
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.6.0", "tag": "v0.6.0", "url": "javascript:alert(1)"}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	mgr := NewManager(Options{StateDir: filepath.Join(tmp, "state"), CurrentVersion: "0.5.0", ManifestURL: srv.URL + "/manifest.json", InstallTargetPath: targetBin, AllowPrivateHosts: true})
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.4.0"}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected downgrade blocked with verify_failed, got %v", err)
	}
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.5.0"}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected same-version reinstall blocked without Force, got %v", err)
	}
	stStable := mgr.CheckNow(context.Background(), "", "")
	tbFailIf(t, stStable.Latest == nil || stStable.Latest.Version != "0.5.0" || stStable.HasUpdate, "unexpected stable status: %+v", stStable)
	stPre := mgr.CheckNow(context.Background(), ChannelPrerelease, "")
	tbFailIf(t, stPre.Latest == nil || stPre.Latest.Version != "0.6.0-rc.1" || !stPre.HasUpdate, "expected one-off prerelease status 0.6.0-rc.1, got %+v", stPre)
	cur := mgr.Status()
	tbFailIf(t, cur.Latest == nil || cur.Latest.Version != "0.5.0" || cur.HasUpdate, "channel-override CheckNow poisoned host cached latest: %+v", cur)
	stStable2 := mgr.CheckNow(context.Background(), "", "")
	tbFailIf(t, stStable2.Latest == nil || stStable2.Latest.Version != "0.5.0" || stStable2.HasUpdate, "subsequent stable 304 returned poisoned latest: %+v", stStable2)
	cBadPre := &Checker{ManifestURL: srv.URL + "/bad-stable-manifest.json", DisableGHAuth: true}
	if _, _, err := cBadPre.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeInvalidResponse {
		t.Fatalf("expected invalid_response for prerelease on stable channel, got %v", err)
	}
	cBadURL := &Checker{ManifestURL: srv.URL + "/bad-url-manifest.json", DisableGHAuth: true}
	if _, _, err := cBadURL.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeInvalidResponse {
		t.Fatalf("expected invalid_response for javascript: URL in manifest, got %v", err)
	}
	preAssetName := fmt.Sprintf("pebble_0.6.0-rc.1_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	preArchive, preSHA := buildFakeBinaryTarGz(t, "0.6.0-rc.1", "#!/bin/sh\necho '{\"version\":\"0.6.0-rc.1\"}'\n")
	preSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.5.0", "tag": "v0.5.0", "url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.5.0"},
					"prerelease": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.6.0-rc.1", "prerelease": true}
				}
			}`))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.6.0-rc.1/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", preSHA, preAssetName)))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.6.0-rc.1/" + preAssetName:
			_, _ = w.Write(preArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer preSrv.Close()
	mgrPre := NewManager(Options{StateDir: filepath.Join(tmp, "state-pre"), CurrentVersion: "0.5.0", ManifestURL: preSrv.URL + "/manifest.json", WebBase: preSrv.URL, InstallTargetPath: targetBin, AllowPrivateHosts: true})
	_ = mgrPre.CheckNow(context.Background(), "", "")
	stApplied, err := mgrPre.ApplySync(context.Background(), ApplyOptions{Channel: ChannelPrerelease, NoRestart: true})
	tbFailIf(t, err != nil || stApplied.State != StateUpToDate || stApplied.CurrentVersion != "0.6.0-rc.1", "StartApply did not honor opts.Channel=prerelease: st=%+v err=%v", stApplied, err)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			mgrPre.checker.SetCurrentVersion(fmt.Sprintf("0.6.%d", n))
		}(i)
		go func() {
			defer wg.Done()
			_ = mgrPre.checker.userAgent()
		}()
	}
	wg.Wait()
}
func TestAuthHeaderNotLeakedCrossHostOrToUntrustedAPI(t *testing.T) {
	var evilHits atomic.Int32
	var evilAuth string
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		evilAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("evil-asset"))
	}))
	defer evilSrv.Close()
	var apiAuth string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if apiAuth = r.Header.Get("Authorization"); r.URL.Path == "/repos/jarvisluk/Pebble-Bot/releases/tags/v0.2.0" {
			_, _ = w.Write([]byte(fmt.Sprintf(`{"assets":[{"name":"SHA256SUMS.txt","url":"%s/steal"}]}`, evilSrv.URL)))
			return
		}
		http.NotFound(w, r)
	}))
	defer apiSrv.Close()
	t.Setenv("GITHUB_TOKEN", "ghp_ambient_secret")
	cAmbient := &Checker{APIBase: apiSrv.URL, DisableGHAuth: true}
	if tok := cAmbient.effectiveToken(context.Background(), apiSrv.URL); tok != "" {
		t.Fatalf("ambient GITHUB_TOKEN leaked for non-GitHub apiBase %s: got %q", apiSrv.URL, tok)
	}
	tbGotEq(t, cAmbient.effectiveToken(context.Background(), DefaultAPIBase), "ghp_ambient_secret", "expected GITHUB_TOKEN allowed for official api.github.com, got %q")
	c := &Checker{APIBase: apiSrv.URL, WebBase: apiSrv.URL, Token: "explicit-test-token", AllowPrivateHosts: true, DisableGHAuth: true}
	client, cleanup := tbVal2(c.downloadHTTPClient(""))(t)
	defer cleanup()
	dest := filepath.Join(t.TempDir(), "sums.txt")
	_, dlErr := c.downloadReleaseAssetToFile(context.Background(), client, DefaultRepo, "v0.2.0", "SHA256SUMS.txt", dest, maxSumsBytes, nil)
	tbFailIf(t, dlErr == nil || ErrorCodeOf(dlErr) != ErrCodeInvalidResponse, "expected invalid_response rejecting cross-host assetAPIURL, got %v", dlErr)
	tbLazyF(t, evilHits.Load() != 0 || evilAuth != "", "cross-host evil server must never receive request or Authorization, hits=%d auth=%q", func() []any { return []any{evilHits.Load(), evilAuth} })
	tbFailIf(t, apiAuth != "Bearer explicit-test-token", "expected explicit token on apiSrv lookup, got %q", apiAuth)
}

func TestInspectLocalArtifactReadOnlyValidation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	targetDir := filepath.Join(tmp, "bin")
	tbMust(t, os.MkdirAll(targetDir, 0o755))
	targetBin := filepath.Join(targetDir, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.0\",\"commit\":\"old111\"}'\n"), 0o755))
	stagedBin := filepath.Join(tmp, "staged-pebble")
	stagedBody := []byte("#!/bin/sh\necho '{\"version\":\"0.4.1\",\"commit\":\"new222\"}'\n")
	tbMust(t, os.WriteFile(stagedBin, stagedBody, 0o755))
	emptyBin := filepath.Join(tmp, "empty-pebble")
	tbMust(t, os.WriteFile(emptyBin, nil, 0o755))
	badBin := filepath.Join(tmp, "bad-pebble")
	tbMust(t, os.WriteFile(badBin, []byte("#!/bin/sh\necho not-json\n"), 0o755))

	mgr := NewManager(Options{StateDir: filepath.Join(tmp, "state"), CurrentVersion: "0.4.0", InstallTargetPath: targetBin})
	info, err := mgr.InspectLocalArtifact(context.Background(), stagedBin)
	tbFailIf(t, err != nil, "InspectLocalArtifact valid binary failed: %v", err)
	wantSHA := sha256.Sum256(stagedBody)
	wantTargetBin := targetBin
	if resolved, rerr := filepath.EvalSymlinks(targetBin); rerr == nil {
		wantTargetBin = resolved
	}
	tbFailIf(t, info.Version != "0.4.1+new222" || info.SHA256 != hex.EncodeToString(wantSHA[:]) || info.InstallKind != InstallKindBinary || info.TargetPath != wantTargetBin, "unexpected inspected artifact: %+v", info)

	// Target directory must remain completely untouched (read-only inspection).
	entries, err := os.ReadDir(targetDir)
	tbMust(t, err)
	tbFailIf(t, len(entries) != 1 || entries[0].Name() != "pebble", "InspectLocalArtifact mutated target dir: %v", entries)

	if _, err := mgr.InspectLocalArtifact(context.Background(), "relative/pebble"); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for relative path, got %v", err)
	}
	if _, err := mgr.InspectLocalArtifact(context.Background(), targetBin); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for same-as-target path, got %v", err)
	}
	if _, err := mgr.InspectLocalArtifact(context.Background(), emptyBin); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for empty binary, got %v", err)
	}
	if _, err := mgr.InspectLocalArtifact(context.Background(), badBin); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for invalid binary, got %v", err)
	}
}

func TestApplyModeGracefulImmediateAndRestartNow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755))
	stagedA := filepath.Join(tmp, "staged-a")
	tbMust(t, os.WriteFile(stagedA, []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"aaa111\"}'\n"), 0o755))
	stagedB := filepath.Join(tmp, "staged-b")
	tbMust(t, os.WriteFile(stagedB, []byte("#!/bin/sh\necho '{\"version\":\"0.4.7\",\"commit\":\"bbb222\"}'\n"), 0o755))

	// 1. Graceful mode skips WaitIdle, immediately enters StateDraining, and RestartNow cuts straight to restart.
	var waitIdleCalls, beginDrainCalls atomic.Int32
	waitDrainedEntered := make(chan struct{}, 1)
	restartCh := make(chan RestartRequest, 2)
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state1"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(DrainStatus)) error {
				waitIdleCalls.Add(1)
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(string) DrainStatus {
				beginDrainCalls.Add(1)
				return DrainStatus{ActiveTurns: 1}
			},
			WaitDrained: func(ctx context.Context, _ func(DrainStatus)) error {
				select {
				case waitDrainedEntered <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return ctx.Err()
			},
		},
		OnRestart: func(req RestartRequest) { restartCh <- req },
	})
	st, err := mgr.StartApply(context.Background(), ApplyOptions{
		LocalPath:     stagedA,
		Mode:          ApplyModeGraceful,
		IdleSeconds:   60, // must be ignored in graceful mode (no WaitIdle livelock)
		ApprovalID:    "apr_test_1",
		ApprovalBotID: "ops",
		HostID:        "host-1",
		HostName:      "Mac mini",
	})
	tbFailIf(t, err != nil, "StartApply graceful: %v", err)
	tbFailIf(t, st.State != StateDraining || st.ApplyMode != ApplyModeGraceful || st.ApprovalID != "apr_test_1" || st.ApprovalBotID != "ops", "unexpected graceful status: %+v", st)
	tbFailIf(t, waitIdleCalls.Load() != 0 || beginDrainCalls.Load() != 1, "expected WaitIdle=0 BeginDrain=1, got idle=%d drain=%d", waitIdleCalls.Load(), beginDrainCalls.Load())
	select {
	case <-waitDrainedEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WaitDrained")
	}
	// Trigger RestartNow mid-drain -> must unblock WaitDrained and fire OnRestart immediately.
	rnSt, err := mgr.RestartNow()
	tbFailIf(t, err != nil || rnSt.ApplyMode != ApplyModeImmediate, "RestartNow failed: st=%+v err=%v", rnSt, err)
	select {
	case req := <-restartCh:
		tbFailIf(t, req.NewVersion != "0.4.6+aaa111", "unexpected restart req: %+v", req)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnRestart after RestartNow")
	}

	// 2. Immediate mode skips both WaitIdle and BeginDrain/WaitDrained and restarts right away.
	var drain2Calls atomic.Int32
	restartCh2 := make(chan RestartRequest, 1)
	mgr2 := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state2"),
		CurrentVersion:    "0.4.6",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			BeginDrain:  func(string) DrainStatus { drain2Calls.Add(1); return DrainStatus{ActiveTurns: 2} },
			WaitDrained: func(ctx context.Context, _ func(DrainStatus)) error { <-ctx.Done(); return ctx.Err() },
		},
		OnRestart: func(req RestartRequest) { restartCh2 <- req },
	})
	st2, err := mgr2.StartApply(context.Background(), ApplyOptions{
		LocalPath:     stagedB,
		Mode:          ApplyModeImmediate,
		ApprovalID:    "apr_test_2",
		ApprovalBotID: "ops",
	})
	tbFailIf(t, err != nil || !IsApplyingState(st2.State) || st2.ApplyMode != ApplyModeImmediate, "unexpected immediate status: st=%+v err=%v", st2, err)
	select {
	case req := <-restartCh2:
		tbFailIf(t, req.NewVersion != "0.4.7+bbb222", "unexpected immediate restart req: %+v", req)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for immediate OnRestart")
	}
	tbFailIf(t, drain2Calls.Load() != 0, "immediate mode must skip BeginDrain, got %d calls", drain2Calls.Load())
}
