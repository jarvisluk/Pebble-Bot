//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

func defaultShellBinary() string {
	if env := strings.TrimSpace(os.Getenv("SHELL")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env
		}
	}
	for _, cand := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return "/bin/sh"
}

func startShellPTY(shellPath, cwd string, env []string, cols, rows uint16) (*exec.Cmd, *os.File, error) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	cmd := exec.Command(shellPath, "-l")
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		return nil, nil, err
	}
	return cmd, ptmx, nil
}

func resizeShellPTY(f *os.File, cols, rows uint16) error {
	if f == nil || cols == 0 || rows == 0 {
		return nil
	}
	return pty.Setsize(f, &pty.Winsize{
		Cols: cols,
		Rows: rows,
	})
}

func terminateProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.AfterFunc(800*time.Millisecond, func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})
}
