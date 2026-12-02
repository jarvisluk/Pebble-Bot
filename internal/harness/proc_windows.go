//go:build windows

package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	winProcessQueryLimitedInfo = 0x1000
	winStillActive             = 259
	winTaskkillTimeout         = 3 * time.Second
)

func configureProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

func runTaskkill(pid int, force bool) error {
	if pid <= 0 {
		return os.ErrProcessDone
	}
	args := []string{"/T"}
	if force {
		args = append(args, "/F")
	}
	args = append(args, "/PID", strconv.Itoa(pid))

	ctx, cancel := context.WithTimeout(context.Background(), winTaskkillTimeout)
	defer cancel()
	tk := exec.CommandContext(ctx, "taskkill", args...)
	tk.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return tk.Run()
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(winProcessQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winStillActive
}

func killProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if err := runTaskkill(pid, true); err == nil {
		return nil
	}
	err := cmd.Process.Kill()
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrProcessDone) || !isProcessAlive(pid) {
		return os.ErrProcessDone
	}
	return err
}

func terminateProcessGroup(cmd *exec.Cmd, exited <-chan struct{}, grace time.Duration) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if exited != nil {
		select {
		case <-exited:
			return
		default:
		}
	}
	pid := cmd.Process.Pid
	if grace > 0 && exited != nil {
		// Best-effort graceful tree close before forceful termination.
		if runTaskkill(pid, false) == nil {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-exited:
				return
			case <-timer.C:
			}
			select {
			case <-exited:
				return
			default:
			}
		}
	}
	_ = killProcessGroup(cmd)
	if exited != nil {
		waitTimer := time.NewTimer(2 * time.Second)
		defer waitTimer.Stop()
		select {
		case <-exited:
		case <-waitTimer.C:
		}
	}
}

func binaryCandidateNames(bin string) []string {
	if filepath.Ext(bin) != "" {
		return []string{bin}
	}
	return []string{bin + ".exe", bin + ".cmd", bin + ".bat", bin}
}

func platformExtraBinDirs() []string {
	var dirs []string
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "npm"))
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		dirs = append(dirs, filepath.Join(localAppData, "Programs"))
	}
	return dirs
}
