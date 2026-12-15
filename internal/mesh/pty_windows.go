//go:build windows

package mesh

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

var errPTYUnsupported = errors.New("pty allocation is not supported on windows")

func startCommandPTY(_ *exec.Cmd, _, _ uint16) (*os.File, error) { return nil, errPTYUnsupported }
func resizePTY(_ *os.File, _, _ uint16) error                    { return nil }
func defaultInteractiveShell(preferred string) string {
	if p := strings.TrimSpace(preferred); p != "" {
		return p
	}
	if comspec := strings.TrimSpace(os.Getenv("COMSPEC")); comspec != "" {
		return comspec
	}
	return "cmd.exe"
}
func execCommandArgs(command string) (string, []string) {
	return defaultInteractiveShell(""), []string{"/C", command}
}
func sendProcessSignal(cmd *exec.Cmd, sigName string) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	switch strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(sigName), "SIG")) {
	case "INT", "TERM", "KILL":
		return cmd.Process.Kill()
	default:
		return nil
	}
}
