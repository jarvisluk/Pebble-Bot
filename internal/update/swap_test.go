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
	tbLazyF(t, !isProcessAlive(os.Getpid()), "expected current pid %d to be reported alive", func() []any { return []any{os.Getpid()} })
	tbFailNowIf(t, isProcessAlive(0) || isProcessAlive(-1), "expected non-positive pids to be reported not alive")
	cmd := exec.Command(os.Args[0], "-test.run=^TestUpdateHelperProcessExit$")
	cmd.Env = append(os.Environ(), "PEBBLE_TEST_UPDATE_EXIT_HELPER=1")
	tbMustf(t, cmd.Start(), "start helper: %v")
	deadPID := cmd.Process.Pid
	tbMustf(t, cmd.Wait(), "wait helper: %v")
	tbFailIf(t, isProcessAlive(deadPID), "expected reaped pid %d to be reported not alive", deadPID)
	configureDetachedProcess(nil)
	detached := exec.Command(os.Args[0])
	configureDetachedProcess(detached)
	tbFailNowIf(t, detached.SysProcAttr == nil, "expected configureDetachedProcess to set SysProcAttr")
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
		goos, goarch, wantName, wantSHA string
	}{{"windows", "amd64", "pebble_0.5.0_windows_amd64.zip", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, {"windows", "arm64", "pebble_0.5.0_windows_arm64.zip", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}, {"linux", "arm64", "pebble_0.5.0_linux_arm64.tar.gz", "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}} {
		if name, sha, ok := SelectAssetForTarget(sums, "0.5.0", InstallKindBinary, tc.goos, tc.goarch); !ok || name != tc.wantName || sha != tc.wantSHA {
			t.Fatalf("SelectAssetForTarget(%s/%s) = (%q, %q, %v), want (%q, %q, true)", tc.goos, tc.goarch, name, sha, ok, tc.wantName, tc.wantSHA)
		}
	}
	winBin := filepath.Join(t.TempDir(), "pebble.exe")
	got := detectInstallTargetFor(winBin, "windows")
	tbFailIf(t, !got.Supported || got.Kind != InstallKindBinary, "expected supported binary target for windows self-update, got %+v", got)
	winAppDir := filepath.Join(t.TempDir(), "PebbleDesktop")
	tbMust(t, os.MkdirAll(filepath.Join(winAppDir, "resources"), 0o755))
	winAppBin := filepath.Join(winAppDir, "pebble.exe")
	gotApp := detectInstallTargetFor(winAppBin, "windows")
	tbFailIf(t, !gotApp.Supported || gotApp.Kind != InstallKindWindowsApp, "expected supported windows_app target for windows desktop bundle, got %+v", gotApp)
	if runtime.GOOS == "windows" {
		tbFailNowIf(t, replaceCurrentProcess(winBin, nil, nil) == nil, "expected replaceCurrentProcess to return error on windows")
	}
}
