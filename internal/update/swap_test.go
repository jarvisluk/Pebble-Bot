package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUpdateHelperProcessExit(t *testing.T) {
	if os.Getenv("PEBBLE_TEST_UPDATE_EXIT_HELPER") == "" {
		return
	}
	os.Exit(0)
}

func TestIsProcessAliveAndDetachedConfig(t *testing.T) {
	t.Parallel()
	if !isProcessAlive(os.Getpid()) {
		t.Fatalf("expected current pid %d to be reported alive", os.Getpid())
	}
	if isProcessAlive(0) || isProcessAlive(-1) {
		t.Fatal("expected non-positive pids to be reported not alive")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestUpdateHelperProcessExit$")
	cmd.Env = append(os.Environ(), "PEBBLE_TEST_UPDATE_EXIT_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	deadPID := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait helper: %v", err)
	}
	if isProcessAlive(deadPID) {
		t.Fatalf("expected reaped pid %d to be reported not alive", deadPID)
	}

	// configureDetachedProcess should populate SysProcAttr and ignore nil safely.
	configureDetachedProcess(nil)
	detached := exec.Command(os.Args[0])
	configureDetachedProcess(detached)
	if detached.SysProcAttr == nil {
		t.Fatal("expected configureDetachedProcess to set SysProcAttr")
	}
}

func TestSelectAssetForTargetWindowsAndTargetSupport(t *testing.T) {
	t.Parallel()
	raw := `
aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  pebble_0.5.0_windows_amd64.zip
bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb  pebble_0.5.0_windows_arm64.zip
cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc  pebble_0.5.0_linux_arm64.tar.gz
`
	sums := ParseSHA256Sums(raw)

	for _, tc := range []struct {
		goos, goarch string
		wantName     string
		wantSHA      string
	}{
		{"windows", "amd64", "pebble_0.5.0_windows_amd64.zip", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"windows", "arm64", "pebble_0.5.0_windows_arm64.zip", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		{"linux", "arm64", "pebble_0.5.0_linux_arm64.tar.gz", "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"},
	} {
		name, sha, ok := SelectAssetForTarget(sums, "0.5.0", InstallKindBinary, tc.goos, tc.goarch)
		if !ok || name != tc.wantName || sha != tc.wantSHA {
			t.Fatalf("SelectAssetForTarget(%s/%s) = (%q, %q, %v), want (%q, %q, true)",
				tc.goos, tc.goarch, name, sha, ok, tc.wantName, tc.wantSHA)
		}
	}

	winBin := filepath.Join(t.TempDir(), "pebble.exe")
	got := detectInstallTargetFor(winBin, "windows")
	if got.Supported || got.Reason != ReasonUnsupportedPlatform {
		t.Fatalf("expected unsupported_platform for windows self-update target, got %+v", got)
	}

	if runtime.GOOS == "windows" {
		if err := replaceCurrentProcess(winBin, nil, nil); err == nil {
			t.Fatal("expected replaceCurrentProcess to return error on windows")
		}
	}
}
