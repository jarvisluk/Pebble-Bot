//go:build !windows

package runnerd

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func resolveSocketAddress(stateDir string) (network string, addr string) {
	if cand := filepath.Join(stateDir, "runner.sock"); len(cand) <= 96 {
		return "unix", cand
	}
	sum := sha256.Sum256([]byte(stateDir))
	return "unix", filepath.Join(os.TempDir(), "pebble-rd-"+hex.EncodeToString(sum[:8])+".sock")
}
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
func terminateProcessGraceful(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
}
func systemdRunnerScopeUnit(stateDir string) string {
	sum := sha256.Sum256([]byte(stateDir))
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return fmt.Sprintf("pebble-runner-%s-%x", hex.EncodeToString(sum[:6]), time.Now().UnixNano())
	}
	return fmt.Sprintf("pebble-runner-%s-%s", hex.EncodeToString(sum[:6]), hex.EncodeToString(suffix[:]))
}
func spawnDetachedDaemon(binaryPath, stateDir, configPath string) error {
	logPath := filepath.Join(stateDir, "runner-daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	zzSet(err != nil, &logFile, nil)
	args := []string{"runner-daemon", "--state-dir", stateDir}
	if strings.TrimSpace(configPath) != "" {
		args = append(args, "--config", configPath)
	}
	workDir := resolveDaemonWorkDir(stateDir, configPath)
	startCmd := func(name string, cmdArgs []string) error {
		cmd := exec.Command(name, cmdArgs...)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.SysProcAttr, cmd.Stdin = &syscall.SysProcAttr{Setsid: true}, nil
		if logFile != nil {
			cmd.Stdout, cmd.Stderr = logFile, logFile
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
		return nil
	}
	defer func() {
		if logFile != nil {
			_ = logFile.Close()
		}
	}()
	if xdgDir := os.Getenv("XDG_RUNTIME_DIR"); runtime.GOOS == "linux" && xdgDir != "" {
		if _, statErr := os.Stat(filepath.Join(xdgDir, "systemd", "private")); statErr == nil {
			if sdRun, lookErr := exec.LookPath("systemd-run"); lookErr == nil {
				unit := systemdRunnerScopeUnit(stateDir)
				sdArgs := append([]string{"--user", "--scope", "--quiet", "--collect", "--unit=" + unit, "--", binaryPath}, args...)
				if err := startCmd(sdRun, sdArgs); err == nil {
					return nil
				}
			}
		}
	}
	return startCmd(binaryPath, args)
}
