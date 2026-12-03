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
	tw := tar.NewWriter(gz)
	name := fmt.Sprintf("pebble_%s_%s_%s/pebble", ver, runtime.GOOS, runtime.GOARCH)
	data := []byte(scriptBody)
	hdr := &tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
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
badline
`
	sums := ParseSHA256Sums(raw)
	if len(sums) != 2 {
		t.Fatalf("expected 2 entries, got %+v", sums)
	}

	name, sha, ok := SelectAssetForTarget(sums, "v0.3.0", InstallKindBinary, "linux", "amd64")
	if !ok || name != "pebble_0.3.0_linux_amd64.tar.gz" || sha != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected binary match: name=%q sha=%q ok=%v", name, sha, ok)
	}

	// macOS arm64 should fall back to universal zip when arch-specific zip is absent.
	appName, appSHA, ok := SelectAssetForTarget(sums, "0.3.0", InstallKindMacOSApp, "darwin", "arm64")
	if !ok || appName != "Pebble_0.3.0_macos_universal.zip" || appSHA != "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210" {
		t.Fatalf("unexpected macOS fallback match: name=%q sha=%q ok=%v", appName, appSHA, ok)
	}
}

func TestDetectInstallTarget(t *testing.T) {
	// Default go test binary should report dev_build on unix (unsupported_platform on windows).
	t.Setenv("PEBBLE_SELF_UPDATE_TARGET", "")
	dev := DetectInstallTarget("")
	wantReason := ReasonDevBuild
	if runtime.GOOS == "windows" {
		wantReason = ReasonUnsupportedPlatform
	}
	if dev.Supported || dev.Reason != wantReason {
		t.Fatalf("expected %s for go test binary, got %+v", wantReason, dev)
	}

	// Writable standalone binary.
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := detectInstallTargetFor(bin, "linux")
	if !got.Supported || got.Kind != InstallKindBinary || !samePathOrFile(got.Path, bin) {
		t.Fatalf("expected writable binary target, got %+v", got)
	}

	// Writable macOS .app bundle detected from bundled sidecar binary.
	appBinDir := filepath.Join(tmp, "Pebble.app", "Contents", "Resources", "bin")
	if err := os.MkdirAll(appBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	appBin := filepath.Join(appBinDir, "pebble")
	if err := os.WriteFile(appBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	appTarget := detectInstallTargetFor(appBin, "darwin")
	wantApp := filepath.Join(tmp, "Pebble.app")
	if !appTarget.Supported || appTarget.Kind != InstallKindMacOSApp || !samePathOrFile(appTarget.Path, wantApp) {
		t.Fatalf("expected writable macOS app target %s, got %+v", wantApp, appTarget)
	}
}

func TestManagerApplyBinaryWithGracefulDrain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	// DetectInstallTarget resolves symlinks, and macOS t.TempDir() lives under
	// /var which resolves to /private/var; align the expected path so the
	// TargetPath assertion below compares like with like.
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	newScript := "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n"
	archiveBytes, archiveSHA := buildFakeBinaryTarGz(t, "0.2.0", newScript)
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sumsBody := fmt.Sprintf("%s  %s\n", archiveSHA, assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/jarvisluk/pebble/releases/download/v0.2.0/" + assetName:
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	drainStarted := make(chan struct{})
	releaseDrain := make(chan struct{})
	restartCh := make(chan RestartRequest, 1)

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
		OnRestart: func(req RestartRequest) {
			restartCh <- req
		},
		OnChange: func(st Status) {
			statesMu.Lock()
			states = append(states, st.State)
			if st.Drain != nil {
				drainEvents = append(drainEvents, *st.Drain)
			}
			statesMu.Unlock()
		},
	})

	st, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.2.0"})
	if err != nil {
		t.Fatalf("StartApply: %v", err)
	}
	if st.State != StateDownloading {
		t.Fatalf("expected initial state downloading, got %+v", st)
	}

	// Wait until download & verification complete and Hub enters drain mode.
	select {
	case <-drainStarted:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for drain stage; status=%+v", mgr.Status())
	}

	// Target binary must NOT be swapped while draining!
	rawBefore, err := os.ReadFile(targetBin)
	if err != nil || !strings.Contains(string(rawBefore), "0.1.0") {
		t.Fatalf("target binary changed prematurely during drain: %q err=%v", string(rawBefore), err)
	}

	// Release active turn so drain finishes cleanly.
	close(releaseDrain)

	var req RestartRequest
	select {
	case req = <-restartCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for OnRestart; status=%+v", mgr.Status())
	}

	if req.Kind != InstallKindBinary || req.NewVersion != "0.2.0" || req.TargetPath != targetBin || req.Exec == nil {
		t.Fatalf("unexpected restart request: %+v", req)
	}

	// Target binary on disk must now be atomically replaced with 0.2.0.
	rawAfter, err := os.ReadFile(targetBin)
	if err != nil || !strings.Contains(string(rawAfter), "0.2.0") {
		t.Fatalf("expected replaced binary 0.2.0, got %q err=%v", string(rawAfter), err)
	}

	statesMu.Lock()
	defer statesMu.Unlock()
	joined := strings.Join(states, ",")
	for _, want := range []string{StateDownloading, StateVerifying, StateDraining, StateRestarting} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected state %q in transitions %v", want, states)
		}
	}
	if len(drainEvents) == 0 || drainEvents[0].ActiveTurns != 1 {
		t.Fatalf("expected drain status events with activeTurns=1, got %+v", drainEvents)
	}
}

func TestManagerApplyChecksumMismatchNeverDrains(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	archiveBytes, _ := buildFakeBinaryTarGz(t, "0.2.0", "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n")
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	badSHA := strings.Repeat("a", 64)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", badSHA, assetName)))
		case "/jarvisluk/pebble/releases/download/v0.2.0/" + assetName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var drainCalled atomic.Bool
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.1.0",
		WebBase:           srv.URL,
		InstallTargetPath: targetBin,
		AllowPrivateHosts: true,
		Drain: &DrainHooks{
			BeginDrain: func(string) DrainStatus {
				drainCalled.Store(true)
				return DrainStatus{}
			},
		},
	})

	st, err := mgr.ApplySync(context.Background(), ApplyOptions{Version: "0.2.0"})
	if err == nil || ErrorCodeOf(err) != ErrCodeChecksumMismatch || st.ErrorCode != ErrCodeChecksumMismatch {
		t.Fatalf("expected checksum_mismatch error, got st=%+v err=%v", st, err)
	}
	if drainCalled.Load() {
		t.Fatal("BeginDrain must NOT be called when checksum verification fails")
	}
	raw, _ := os.ReadFile(targetBin)
	if !strings.Contains(string(raw), "0.1.0") {
		t.Fatalf("target binary must remain untouched on checksum failure")
	}
}

func TestManagerCancelDuringDrainRestoresHub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	archiveBytes, archiveSHA := buildFakeBinaryTarGz(t, "0.2.0", "#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n")
	assetName := fmt.Sprintf("pebble_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", archiveSHA, assetName)))
		case "/jarvisluk/pebble/releases/download/v0.2.0/" + assetName:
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
			EndDrain: func() {
				endDrainCalled.Store(true)
			},
			WaitDrained: func(ctx context.Context, onChange func(DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
		},
	})
	mgr.mu.Lock()
	mgr.latest = &ReleaseInfo{Version: "0.2.0", Tag: "v0.2.0", URL: srv.URL + "/releases/tag/v0.2.0"}
	mgr.state = StateAvailable
	mgr.mu.Unlock()

	if _, err := mgr.StartApply(context.Background(), ApplyOptions{}); err != nil {
		t.Fatalf("StartApply: %v", err)
	}
	select {
	case <-inDrain:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for draining state")
	}

	st, err := mgr.CancelApply()
	if err != nil {
		t.Fatalf("CancelApply: %v", err)
	}
	if !endDrainCalled.Load() {
		t.Fatal("expected EndDrain to be called when update is cancelled")
	}
	if st.State != StateAvailable || st.Drain != nil {
		t.Fatalf("expected restored available state after cancel, got %+v", st)
	}
	raw, _ := os.ReadFile(targetBin)
	if !strings.Contains(string(raw), "0.1.0") {
		t.Fatalf("target binary must remain 0.1.0 after cancellation")
	}
	// Staged temporary files must be cleaned up.
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pebble-update-") {
			t.Fatalf("leaked staged temp file: %s", e.Name())
		}
	}
}

func TestApplyAppSwapHelperAtomicSwap(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	targetApp := filepath.Join(tmp, "Pebble.app")
	stageDir := filepath.Join(tmp, ".pebble-app-update-test")
	stagedApp := filepath.Join(stageDir, "Pebble.app")

	if err := os.MkdirAll(filepath.Join(targetApp, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetApp, "Contents", "ver.txt"), []byte("0.1.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stagedApp, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagedApp, "Contents", "ver.txt"), []byte("0.2.0"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ApplyAppSwapHelper(AppSwapHelperOptions{
		TargetApp: targetApp,
		StagedApp: stagedApp,
		StageDir:  stageDir,
		Relaunch:  false,
	}); err != nil {
		t.Fatalf("ApplyAppSwapHelper: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
	if err != nil || string(got) != "0.2.0" {
		t.Fatalf("expected swapped app version 0.2.0, got %q err=%v", string(got), err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected stageDir to be cleaned up")
	}
	if _, err := os.Stat(targetApp + ".prev"); !os.IsNotExist(err) {
		t.Fatalf("expected backup app to be cleaned up")
	}
}

func TestApplyLocalBinaryWithIdleWaitAndSupersede(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old0000\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stage1 := filepath.Join(tmp, "build1-pebble")
	if err := os.WriteFile(stage1, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"abc1234\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stage2 := filepath.Join(tmp, "build2-pebble")
	if err := os.WriteFile(stage2, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"def5678\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	badBin := filepath.Join(tmp, "broken-pebble")
	if err := os.WriteFile(badBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	releaseIdle := make(chan struct{})
	var waitIdleCalls atomic.Int32
	var beginDrainCalls atomic.Int32
	restartCh := make(chan RestartRequest, 1)

	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			WaitIdle: func(ctx context.Context, quiet time.Duration, onChange func(DrainStatus)) error {
				call := waitIdleCalls.Add(1)
				if onChange != nil {
					onChange(DrainStatus{ActiveTurns: 1})
				}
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
		OnRestart: func(req RestartRequest) {
			restartCh <- req
		},
	})

	// Reject using the running target binary itself as localPath.
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: targetBin, IdleSeconds: 10}); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for self-target path, got err=%v", err)
	}

	// Arm first valid local build with idle wait.
	st1, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: stage1, IdleSeconds: 30})
	if err != nil {
		t.Fatalf("StartApply stage1: %v", err)
	}
	if st1.State != StateWaitingIdle || !st1.LocalSource || st1.TargetVersion != "0.4.5+abc1234" {
		t.Fatalf("unexpected stage1 status: %+v", st1)
	}
	if st1.Drain == nil || st1.Drain.IdleSeconds != 30 {
		t.Fatalf("expected IdleSeconds=30 in status, got %+v", st1.Drain)
	}
	if beginDrainCalls.Load() != 0 {
		t.Fatal("BeginDrain must not be called while waiting for idle")
	}

	// Broken replacement must fail synchronously AND leave the previously armed stage1 intact.
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: badBin, IdleSeconds: 30}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for broken local binary, got err=%v", err)
	}
	if cur := mgr.Status(); cur.State != StateWaitingIdle || cur.TargetVersion != "0.4.5+abc1234" {
		t.Fatalf("broken local build must not disturb existing armed update, got %+v", cur)
	}

	// Valid newer local build must cleanly supersede stage1.
	st2, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: stage2, IdleSeconds: 15})
	if err != nil {
		t.Fatalf("StartApply stage2 supersede: %v", err)
	}
	if st2.State != StateWaitingIdle || st2.TargetVersion != "0.4.5+def5678" || st2.Drain == nil || st2.Drain.IdleSeconds != 15 {
		t.Fatalf("unexpected superseded status: %+v", st2)
	}

	// Release idle wait and verify atomic swap + restart handoff.
	close(releaseIdle)
	select {
	case req := <-restartCh:
		if req.NewVersion != "0.4.5+def5678" {
			t.Fatalf("expected superseded target version 0.4.5+def5678, got %+v", req)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for restart after idle release")
	}

	raw, err := os.ReadFile(targetBin)
	if err != nil || !strings.Contains(string(raw), "def5678") {
		t.Fatalf("expected target binary swapped to stage2 (def5678), got %q err=%v", string(raw), err)
	}
	if beginDrainCalls.Load() != 1 {
		t.Fatalf("expected BeginDrain called once after idle wait, got %d", beginDrainCalls.Load())
	}
}

func TestApplyLocalMacOSAppStagingAndSwap(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macos_app install target detection is darwin-only")
	}
	tmp := t.TempDir()
	targetApp := filepath.Join(tmp, "Pebble.app")
	targetBin := filepath.Join(targetApp, "Contents", "Resources", "bin", "pebble")
	if err := os.MkdirAll(filepath.Dir(targetBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old111\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	stagedSrc := filepath.Join(tmp, "build-stage", "Pebble.app")
	stagedSrcBin := filepath.Join(stagedSrc, "Contents", "Resources", "bin", "pebble")
	if err := os.MkdirAll(filepath.Dir(stagedSrcBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedSrcBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"new222\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Options{
		StateDir:           filepath.Join(tmp, "state"),
		CurrentVersion:     "0.4.5",
		InstallTargetPath:  targetBin,
		SkipCodesignVerify: true,
	})

	// Reject swapping an app onto itself.
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{LocalPath: targetApp, NoRestart: true}); err == nil || ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for self-target app, got err=%v", err)
	}

	st, err := mgr.ApplySync(context.Background(), ApplyOptions{LocalPath: stagedSrc, NoRestart: true})
	if err != nil {
		t.Fatalf("ApplySync local macOS app: %v", err)
	}
	if st.State != StateUpToDate {
		t.Fatalf("expected up_to_date after NoRestart swap, got %+v", st)
	}
	got, err := os.ReadFile(targetBin)
	if err != nil || !strings.Contains(string(got), "new222") {
		t.Fatalf("expected swapped app binary to contain new222, got %q err=%v", string(got), err)
	}
}

func TestApplyWaitingIdleCancelCleansUpStagedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stageBin := filepath.Join(tmp, "staged-pebble")
	if err := os.WriteFile(stageBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"cafebabe\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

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
	if err != nil || st.State != StateWaitingIdle {
		t.Fatalf("expected waiting_idle, got st=%+v err=%v", st, err)
	}

	cancelled, err := mgr.CancelApply()
	if err != nil {
		t.Fatalf("CancelApply: %v", err)
	}
	if cancelled.State != StateIdle || cancelled.LocalSource || cancelled.Drain != nil {
		t.Fatalf("expected clean idle status after cancel, got %+v", cancelled)
	}
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pebble-update-") {
			t.Fatalf("leaked staged temp file after waiting_idle cancel: %s", e.Name())
		}
	}
}

func TestExtractBinaryFromTarGzRejectsUnsafePathAndMissingBinary(t *testing.T) {
	tmp := t.TempDir()

	writeTar := func(name string, entryName string, body []byte) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: entryName, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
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

	c := &Checker{CurrentVersion: "0.1.0", HTTPClient: srv.Client(), AllowPrivateHosts: true}
	tmp := t.TempDir()

	if _, status, err := c.streamURLToFile(context.Background(), srv.Client(), srv.URL+"/429", "", "", filepath.Join(tmp, "a"), 1024, nil); status != http.StatusTooManyRequests || ErrorCodeOf(err) != ErrCodeRateLimited {
		t.Fatalf("expected rate_limited (429), got status=%d err=%v", status, err)
	}
	if _, _, err := c.streamURLToFile(context.Background(), srv.Client(), srv.URL+"/big", "", "", filepath.Join(tmp, "b"), 64, nil); ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed on maxBytes exceeded, got err=%v", err)
	}
}

func TestVerifyPebbleBinaryFailClosedAndScrubbedEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script test is unix-only")
	}
	tmp := t.TempDir()
	t.Setenv("PEBBLE_API_TOKEN", "super-secret-api-token")
	t.Setenv("GITHUB_TOKEN", "ghp_supersecret")

	// 1. Non-SemVer version output must fail closed when expectedVersion is SemVer.
	nonSemverBin := filepath.Join(tmp, "dev-pebble")
	if err := os.WriteFile(nonSemverBin, []byte("#!/bin/sh\necho '{\"version\":\"dev\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPebbleBinary(context.Background(), nonSemverBin, "0.2.0"); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for non-SemVer output, got %v", err)
	}

	// 2. verifyPebbleBinary must scrub sensitive environment variables before executing staged binary.
	envDumpFile := filepath.Join(tmp, "env.txt")
	envSpyBin := filepath.Join(tmp, "spy-pebble")
	script := fmt.Sprintf("#!/bin/sh\nprintf 'API=%%s\\nGH=%%s\\n' \"$PEBBLE_API_TOKEN\" \"$GITHUB_TOKEN\" > %q\necho '{\"version\":\"0.2.0\"}'\n", envDumpFile)
	if err := os.WriteFile(envSpyBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ver, err := verifyPebbleBinary(context.Background(), envSpyBin, "0.2.0")
	if err != nil || ver != "0.2.0" {
		t.Fatalf("verifyPebbleBinary spy: ver=%q err=%v", ver, err)
	}
	leaked, err := os.ReadFile(envDumpFile)
	if err != nil {
		t.Fatalf("read env dump: %v", err)
	}
	if strings.Contains(string(leaked), "super-secret") || strings.Contains(string(leaked), "ghp_") {
		t.Fatalf("staged binary inherited secret env vars: %q", string(leaked))
	}
}

func TestCodesignFailClosedAndRequirementBuilder(t *testing.T) {
	// 1. Missing codesign binary must fail closed (never silently return nil).
	origPath := codesignBinaryPath
	codesignBinaryPath = filepath.Join(t.TempDir(), "nonexistent-codesign")
	defer func() { codesignBinaryPath = origPath }()

	if err := verifyMacOSAppCodesign(context.Background(), "/tmp/Fake.app", codesignPolicy{}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed when codesign binary is missing, got %v", err)
	}

	// 2. Developer ID signed bundle builds strict requirement pinning Developer ID OID + Team ID + Bundle ID.
	devIDOut := `Executable=/Applications/Pebble.app/Contents/MacOS/Pebble
Identifier=com.pebble.desktop
Format=app bundle with Mach-O universal (x86_64 arm64)
Authority=Developer ID Application: Pebble Inc (TEAM123456)
Authority=Developer ID Certification Authority
Authority=Apple Root CA
TeamIdentifier=TEAM123456
`
	info := parseCodesignInfo(devIDOut)
	if !info.IsDeveloperID || info.IsAdHoc || info.TeamID != "TEAM123456" || info.Identifier != "com.pebble.desktop" {
		t.Fatalf("unexpected parsed codesign info: %+v", info)
	}
	req := buildCodesignRequirement(info)
	for _, want := range []string{`anchor apple generic`, `identifier "com.pebble.desktop"`, `1.2.840.113635.100.6.2.6`, `1.2.840.113635.100.6.13`, `certificate leaf[subject.OU] = "TEAM123456"`} {
		if !strings.Contains(req, want) {
			t.Fatalf("Developer ID codesign requirement missing %q: %s", want, req)
		}
	}

	// 3. Ad-hoc signature parses as IsAdHoc=true and produces empty Team ID requirement.
	adhocOut := "Identifier=local.pebble.mac\nSignature=adhoc\nTeamIdentifier=not set\n"
	adhoc := parseCodesignInfo(adhocOut)
	if !adhoc.IsAdHoc || adhoc.TeamID != "" || buildCodesignRequirement(adhoc) != "" {
		t.Fatalf("unexpected adhoc codesign info: %+v", adhoc)
	}
}

func TestApplyAppSwapHelperGuardsTimeoutRollbackAndPathInvariants(t *testing.T) {
	tmp := t.TempDir()
	targetApp := filepath.Join(tmp, "Pebble.app")
	stageDir := filepath.Join(tmp, ".pebble-app-update-guard")
	stagedApp := filepath.Join(stageDir, "Pebble.app")

	makeApp := func(p, ver string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(p, "Contents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "Contents", "ver.txt"), []byte(ver), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	makeApp(targetApp, "0.1.0")
	makeApp(stagedApp, "0.2.0")

	// 1. Reject arbitrary stageDir outside .pebble-app-update-* invariant without deleting anything.
	innocentDir := filepath.Join(tmp, "keep-me")
	if err := os.MkdirAll(innocentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ApplyAppSwapHelper(AppSwapHelperOptions{
		TargetApp: targetApp,
		StagedApp: stagedApp,
		StageDir:  innocentDir,
	}); err == nil {
		t.Fatal("expected error for non-.pebble-app-update-* StageDir")
	}
	if _, err := os.Stat(innocentDir); err != nil {
		t.Fatalf("invalid StageDir must not be deleted: %v", err)
	}

	// 2. Reject non-.app target path.
	if err := ApplyAppSwapHelper(AppSwapHelperOptions{
		TargetApp: filepath.Join(tmp, "not-a-bundle"),
		StagedApp: stagedApp,
	}); err == nil {
		t.Fatal("expected error for non-.app TargetApp")
	}

	// 3. WaitPID timeout must abort WITHOUT swapping while process is still alive (parent process is alive).
	if ppid := os.Getppid(); ppid > 1 {
		err := ApplyAppSwapHelper(AppSwapHelperOptions{
			TargetApp:   targetApp,
			StagedApp:   stagedApp,
			StageDir:    stageDir,
			WaitPIDs:    []int{ppid},
			WaitTimeout: 120 * time.Millisecond,
		})
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected wait timeout error for live PID %d, got %v", ppid, err)
		}
		got, _ := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
		if string(got) != "0.1.0" {
			t.Fatalf("target app must remain 0.1.0 after wait timeout, got %q", string(got))
		}
		if isPIDInsideBundle(ppid, targetApp) {
			t.Fatalf("unrelated parent PID %d must not be reported inside %s", ppid, targetApp)
		}
	}

	// 4. On darwin, relaunch failure must roll back targetApp from backupApp.
	if runtime.GOOS == "darwin" {
		origRelaunch := relaunchMacOSAppFn
		relaunchMacOSAppFn = func(string, bool) error {
			return fmt.Errorf("simulated launch failure")
		}
		defer func() { relaunchMacOSAppFn = origRelaunch }()

		err := ApplyAppSwapHelper(AppSwapHelperOptions{
			TargetApp: targetApp,
			StagedApp: stagedApp,
			StageDir:  stageDir,
			Relaunch:  true,
		})
		if err == nil || !strings.Contains(err.Error(), "simulated launch failure") {
			t.Fatalf("expected relaunch failure error, got %v", err)
		}
		got, rerr := os.ReadFile(filepath.Join(targetApp, "Contents", "ver.txt"))
		if rerr != nil || string(got) != "0.1.0" {
			t.Fatalf("expected rollback to 0.1.0 after relaunch failure, got %q err=%v", string(got), rerr)
		}
	}
}

func TestManagerOnRestartNilDoesNotWedgeAndEndsDrain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stageBin := filepath.Join(tmp, "new-pebble")
	if err := os.WriteFile(stageBin, []byte("#!/bin/sh\necho '{\"version\":\"0.2.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var endDrainCount atomic.Int32
	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.1.0",
		InstallTargetPath: targetBin,
		OnRestart:         nil, // deliberately nil
		Drain: &DrainHooks{
			BeginDrain:  func(string) DrainStatus { return DrainStatus{} },
			EndDrain:    func() { endDrainCount.Add(1) },
			WaitDrained: func(context.Context, func(DrainStatus)) error { return nil },
		},
	})

	st, err := mgr.ApplySync(context.Background(), ApplyOptions{LocalPath: stageBin})
	if err == nil || ErrorCodeOf(err) != ErrCodeApplyFailed {
		t.Fatalf("expected ErrCodeApplyFailed when OnRestart is nil, got st=%+v err=%v", st, err)
	}
	if st.State == StateRestarting || st.State != StateError {
		t.Fatalf("manager must not wedge in StateRestarting; expected StateError, got %+v", st)
	}
	if endDrainCount.Load() != 1 {
		t.Fatalf("expected EndDrain called once, got %d", endDrainCount.Load())
	}
	raw, _ := os.ReadFile(targetBin)
	if !strings.Contains(string(raw), "0.1.0") {
		t.Fatalf("target binary must remain 0.1.0 when OnRestart is nil")
	}
}

func TestDowngradeGuardChannelOverrideIsolationAndPrereleaseRejection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	t.Parallel()
	tmp := t.TempDir()
	targetBin := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.5.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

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
					"stable": {"version": "0.5.0", "tag": "v0.5.0", "url": "https://github.com/jarvisluk/pebble/releases/tag/v0.5.0"},
					"prerelease": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/pebble/releases/tag/v0.6.0-rc.1", "prerelease": true}
				}
			}`))
		case "/bad-stable-manifest.json":
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/pebble/releases/tag/v0.6.0-rc.1", "prerelease": true}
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

	mgr := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.5.0",
		ManifestURL:       srv.URL + "/manifest.json",
		InstallTargetPath: targetBin,
		AllowPrivateHosts: true,
	})

	// 1. Explicit older Version must be blocked when Force=false.
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.4.0"}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected downgrade blocked with verify_failed, got %v", err)
	}
	if _, err := mgr.StartApply(context.Background(), ApplyOptions{Version: "0.5.0"}); err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected same-version reinstall blocked without Force, got %v", err)
	}

	// 2. Stable check caches 0.5.0 + ETag.
	stStable := mgr.CheckNow(context.Background(), "", "")
	if stStable.Latest == nil || stStable.Latest.Version != "0.5.0" || stStable.HasUpdate {
		t.Fatalf("unexpected stable status: %+v", stStable)
	}

	// 3. One-off channel-override CheckNow("prerelease") must return 0.6.0-rc.1 WITHOUT poisoning m.latest or ETag.
	stPre := mgr.CheckNow(context.Background(), ChannelPrerelease, "")
	if stPre.Latest == nil || stPre.Latest.Version != "0.6.0-rc.1" || !stPre.HasUpdate {
		t.Fatalf("expected one-off prerelease status 0.6.0-rc.1, got %+v", stPre)
	}
	cur := mgr.Status()
	if cur.Latest == nil || cur.Latest.Version != "0.5.0" || cur.HasUpdate {
		t.Fatalf("channel-override CheckNow poisoned host cached latest: %+v", cur)
	}
	// Subsequent stable check sends cached ETag -> 304 -> still returns stable 0.5.0, NOT prerelease!
	stStable2 := mgr.CheckNow(context.Background(), "", "")
	if stStable2.Latest == nil || stStable2.Latest.Version != "0.5.0" || stStable2.HasUpdate {
		t.Fatalf("subsequent stable 304 returned poisoned latest: %+v", stStable2)
	}

	// 4. Stable channel must reject prerelease entries and non-https ReleaseInfo.URL schemes.
	cBadPre := &Checker{ManifestURL: srv.URL + "/bad-stable-manifest.json", DisableGHAuth: true}
	if _, _, err := cBadPre.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeInvalidResponse {
		t.Fatalf("expected invalid_response for prerelease on stable channel, got %v", err)
	}
	cBadURL := &Checker{ManifestURL: srv.URL + "/bad-url-manifest.json", DisableGHAuth: true}
	if _, _, err := cBadURL.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeInvalidResponse {
		t.Fatalf("expected invalid_response for javascript: URL in manifest, got %v", err)
	}

	// 5. StartApply must honor opts.Channel even when stable is cached (forcing a prerelease lookup).
	preAssetName := fmt.Sprintf("pebble_0.6.0-rc.1_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	preArchive, preSHA := buildFakeBinaryTarGz(t, "0.6.0-rc.1", "#!/bin/sh\necho '{\"version\":\"0.6.0-rc.1\"}'\n")
	preSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write([]byte(`{
				"schemaVersion": 1,
				"channels": {
					"stable": {"version": "0.5.0", "tag": "v0.5.0", "url": "https://github.com/jarvisluk/pebble/releases/tag/v0.5.0"},
					"prerelease": {"version": "0.6.0-rc.1", "tag": "v0.6.0-rc.1", "url": "https://github.com/jarvisluk/pebble/releases/tag/v0.6.0-rc.1", "prerelease": true}
				}
			}`))
		case "/jarvisluk/pebble/releases/download/v0.6.0-rc.1/SHA256SUMS.txt":
			_, _ = w.Write([]byte(fmt.Sprintf("%s  %s\n", preSHA, preAssetName)))
		case "/jarvisluk/pebble/releases/download/v0.6.0-rc.1/" + preAssetName:
			_, _ = w.Write(preArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer preSrv.Close()

	mgrPre := NewManager(Options{
		StateDir:          filepath.Join(tmp, "state-pre"),
		CurrentVersion:    "0.5.0",
		ManifestURL:       preSrv.URL + "/manifest.json",
		WebBase:           preSrv.URL,
		InstallTargetPath: targetBin,
		AllowPrivateHosts: true,
	})
	_ = mgrPre.CheckNow(context.Background(), "", "") // caches stable 0.5.0
	stApplied, err := mgrPre.ApplySync(context.Background(), ApplyOptions{Channel: ChannelPrerelease, NoRestart: true})
	if err != nil || stApplied.State != StateUpToDate || stApplied.CurrentVersion != "0.6.0-rc.1" {
		t.Fatalf("StartApply did not honor opts.Channel=prerelease: st=%+v err=%v", stApplied, err)
	}
	// Concurrent CurrentVersion update & User-Agent read must be race-free.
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
		apiAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/repos/jarvisluk/pebble/releases/tags/v0.2.0" {
			_, _ = w.Write([]byte(fmt.Sprintf(`{"assets":[{"name":"SHA256SUMS.txt","url":"%s/steal"}]}`, evilSrv.URL)))
			return
		}
		http.NotFound(w, r)
	}))
	defer apiSrv.Close()

	// 1. Ambient GITHUB_TOKEN must NOT be sent to a non-GitHub/HTTP APIBase.
	t.Setenv("GITHUB_TOKEN", "ghp_ambient_secret")
	cAmbient := &Checker{APIBase: apiSrv.URL, DisableGHAuth: true}
	if tok := cAmbient.effectiveToken(context.Background(), apiSrv.URL); tok != "" {
		t.Fatalf("ambient GITHUB_TOKEN leaked for non-GitHub apiBase %s: got %q", apiSrv.URL, tok)
	}
	if tok := cAmbient.effectiveToken(context.Background(), DefaultAPIBase); tok != "ghp_ambient_secret" {
		t.Fatalf("expected GITHUB_TOKEN allowed for official api.github.com, got %q", tok)
	}

	// 2. lookupGitHubAPIAssetURL must reject cross-host asset URLs before attaching Authorization.
	c := &Checker{
		APIBase:           apiSrv.URL,
		WebBase:           apiSrv.URL,
		Token:             "explicit-test-token",
		AllowPrivateHosts: true,
		DisableGHAuth:     true,
	}
	client, cleanup, err := c.downloadHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "sums.txt")
	_, dlErr := c.downloadReleaseAssetToFile(context.Background(), client, DefaultRepo, "v0.2.0", "SHA256SUMS.txt", dest, maxSumsBytes, nil)
	if dlErr == nil || ErrorCodeOf(dlErr) != ErrCodeInvalidResponse {
		t.Fatalf("expected invalid_response rejecting cross-host assetAPIURL, got %v", dlErr)
	}
	if evilHits.Load() != 0 || evilAuth != "" {
		t.Fatalf("cross-host evil server must never receive request or Authorization, hits=%d auth=%q", evilHits.Load(), evilAuth)
	}
	if apiAuth != "Bearer explicit-test-token" {
		t.Fatalf("expected explicit token on apiSrv lookup, got %q", apiAuth)
	}
}
