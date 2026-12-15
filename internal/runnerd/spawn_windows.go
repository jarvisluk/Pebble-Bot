//go:build windows

package runnerd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func resolveSocketAddress(_ string) (network string, addr string) { return "tcp", "127.0.0.1:0" }
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}
func spawnDetachedDaemon(binaryPath, stateDir, configPath string) error {
	logPath := filepath.Join(stateDir, "runner-daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	zzIf(err != nil, func() { logFile = nil })
	defer func() { zzIf(logFile != nil, func() { _ = logFile.Close() }) }()
	args := []string{"runner-daemon", "--state-dir", stateDir}
	zzIf(strings.TrimSpace(configPath) != "", func() { args = append(args, "--config", configPath) })
	cmd := exec.Command(binaryPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008}
	zzIf(logFile != nil, func() { cmd.Stdout, cmd.Stderr = logFile, logFile })
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
