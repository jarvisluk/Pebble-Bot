//go:build !windows

package mesh

import (
	"github.com/creack/pty"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func startCommandPTY(cmd *exec.Cmd, cols, rows uint16) (*os.File, error) {
	zzIf(cols == 0, func() { cols = 80 })
	zzIf(rows == 0, func() { rows = 24 })
	return pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
}
func resizePTY(f *os.File, cols, rows uint16) error {
	if f == nil || cols == 0 || rows == 0 {
		return nil
	}
	return pty.Setsize(f, &pty.Winsize{Cols: cols, Rows: rows})
}
func defaultInteractiveShell(preferred string) string {
	if p := strings.TrimSpace(preferred); p != "" {
		return p
	}
	if env := strings.TrimSpace(os.Getenv("SHELL")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env
		}
	}
	return "/bin/sh"
}
func execCommandArgs(command string) (string, []string) { return "/bin/sh", []string{"-c", command} }
func sendProcessSignal(cmd *exec.Cmd, sigName string) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	var sig syscall.Signal
	switch strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(sigName), "SIG")) {
	case "INT":
		sig = syscall.SIGINT
	case "TERM":
		sig = syscall.SIGTERM
	case "KILL":
		sig = syscall.SIGKILL
	case "HUP":
		sig = syscall.SIGHUP
	case "QUIT":
		sig = syscall.SIGQUIT
	default:
		return nil
	}
	return cmd.Process.Signal(sig)
}
