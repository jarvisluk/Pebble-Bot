//go:build !darwin || !cgo

package desktop

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
)

func nativeSetCurtain(_ uint32, _ bool, _ *float32) error {
	return nil
}

func nativeLockScreen(ctx context.Context) error {
	switch runtime.GOOS {
	case "linux":
		if path, err := exec.LookPath("loginctl"); err == nil {
			if runErr := exec.CommandContext(ctx, path, "lock-session").Run(); runErr == nil {
				return nil
			}
		}
		if path, err := exec.LookPath("xdg-screensaver"); err == nil {
			return exec.CommandContext(ctx, path, "lock").Run()
		}
		return errors.New("no screen lock utility available on this host")
	case "windows":
		return exec.CommandContext(ctx, "rundll32.exe", "user32.dll,LockWorkStation").Run()
	default:
		return errors.New("screen lock is not supported on this platform")
	}
}
