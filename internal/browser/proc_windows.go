//go:build windows

package browser

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	winProcessQueryLimitedInfo = 0x1000
	winStillActive             = 259
)

func setDetachedProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200 | 0x00000008}
	procutil.HideWindow(cmd)
}

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	h, err := syscall.OpenProcess(winProcessQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(h) }()
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winStillActive
}

func terminateProcess(pid int) {
	if pid <= 1 || pid == os.Getpid() {
		return
	}
	if p, err := os.FindProcess(pid); err == nil && p != nil {
		_ = p.Kill()
	}
}

func startIdleWatchdog(_ string, _ int, _ string, _ bool, _ time.Duration) {
	// Windows relies on opportunistic ReapStaleSessions during CLI invocations.
}
