//go:build windows

package runnerd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jarvisluk/pebble-kit/procutil"
)

func resolveSocketAddress(_ string) (network string, addr string) { return "tcp", "127.0.0.1:0" }
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}
func terminateProcessGraceful(pid int) {
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil && p != nil {
		_ = p.Kill()
	}
}
func spawnDetachedDaemon(binaryPath, stateDir, configPath string) error {
	logPath := filepath.Join(stateDir, "runner-daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	zzSet(err != nil, &logFile, nil)
	defer func() {
		if logFile != nil {
			_ = logFile.Close()
		}
	}()
	args := []string{"runner-daemon", "--state-dir", stateDir}
	if strings.TrimSpace(configPath) != "" {
		args = append(args, "--config", configPath)
	}
	cmd := exec.Command(binaryPath, args...)
	if workDir := resolveDaemonWorkDir(stateDir, configPath); workDir != "" {
		cmd.Dir = workDir
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008}
	procutil.HideWindow(cmd)
	if logFile != nil {
		cmd.Stdout, cmd.Stderr = logFile, logFile
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
