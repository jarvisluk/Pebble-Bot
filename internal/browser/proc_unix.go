//go:build !windows

package browser

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const idleWatchdogScript = `
pid="$1"
sfile="$2"
idle="$3"
poll="$4"
pdir="$5"
last_active=$(date +%s)

while kill -0 "$pid" 2>/dev/null; do
  if [ ! -f "$sfile" ] || ! grep -Eq "\"pid\":[[:space:]]*$pid([^0-9]|$)" "$sfile" 2>/dev/null || ! grep -Eq '"owned":[[:space:]]*true' "$sfile" 2>/dev/null || grep -Eq '"headed":[[:space:]]*true' "$sfile" 2>/dev/null; then
    exit 0
  fi
  now=$(date +%s)
  mtime=$(stat -c %Y "$sfile" 2>/dev/null || stat -f %m "$sfile" 2>/dev/null || echo "$last_active")
  case "$mtime" in
    ''|*[!0-9]*) mtime="$last_active" ;;
  esac
  if [ "$mtime" -gt "$last_active" ]; then
    last_active="$mtime"
  fi
  elapsed=$((now - last_active))
  if [ "$elapsed" -ge "$idle" ]; then
    if [ ! -f "$sfile" ] || ! grep -Eq "\"pid\":[[:space:]]*$pid([^0-9]|$)" "$sfile" 2>/dev/null || ! grep -Eq '"owned":[[:space:]]*true' "$sfile" 2>/dev/null || grep -Eq '"headed":[[:space:]]*true' "$sfile" 2>/dev/null; then
      exit 0
    fi
    kill -TERM "-$pid" 2>/dev/null || true
    kill -TERM "$pid" 2>/dev/null || true
    i=0
    while [ "$i" -lt 20 ] && kill -0 "$pid" 2>/dev/null; do
      sleep 0.1 2>/dev/null || sleep 1
      i=$((i + 1))
    done
    kill -KILL "-$pid" 2>/dev/null || true
    kill -KILL "$pid" 2>/dev/null || true
    if [ -n "$pdir" ]; then
      case "$pdir" in
        */pebble-browser-profile-*) rm -rf -- "$pdir" 2>/dev/null || true ;;
      esac
    fi
    if [ -f "$sfile" ] && grep -Eq "\"pid\":[[:space:]]*$pid([^0-9]|$)" "$sfile" 2>/dev/null; then
      rm -f -- "$sfile" 2>/dev/null || true
    fi
    exit 0
  fi
  sleep "$poll"
done
`

func setDetachedProcAttr(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func processGroupAlive(pgid int) bool {
	if pgid <= 1 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func canTerminateProcessGroup(pid int) bool {
	if pid <= 1 {
		return false
	}
	selfPID := os.Getpid()
	if pid == selfPID {
		return false
	}
	selfPGID, err := syscall.Getpgid(selfPID)
	if err == nil && selfPGID > 0 && pid == selfPGID {
		return false
	}
	if targetPGID, err := syscall.Getpgid(pid); err == nil && selfPGID > 0 && targetPGID == selfPGID {
		return false
	}
	return true
}

func terminateProcess(pid int) {
	if pid <= 1 || pid == os.Getpid() {
		return
	}
	killGroup := canTerminateProcessGroup(pid)
	if killGroup {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) && (!killGroup || !processGroupAlive(pid)) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	if killGroup {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	killDeadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(killDeadline) {
		if !processAlive(pid) && (!killGroup || !processGroupAlive(pid)) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func startIdleWatchdog(sessionFile string, pid int, userDataDir string, tempProfile bool, idleTimeout time.Duration) {
	if pid <= 1 || pid == os.Getpid() || idleTimeout <= 0 || strings.TrimSpace(sessionFile) == "" {
		return
	}
	idleSecs := int(math.Ceil(idleTimeout.Seconds()))
	if idleSecs < 1 {
		idleSecs = 1
	}
	pollSecs := idleSecs / 4
	if pollSecs < 1 {
		pollSecs = 1
	}
	if pollSecs > 30 {
		pollSecs = 30
	}
	profileDir := ""
	if tempProfile && isSafeTempProfileDir(userDataDir) {
		profileDir = filepath.Clean(userDataDir)
	}
	cmd := exec.Command(
		"/bin/sh",
		"-c",
		idleWatchdogScript,
		"pebble-browser-watchdog",
		strconv.Itoa(pid),
		sessionFile,
		strconv.Itoa(idleSecs),
		strconv.Itoa(pollSecs),
		profileDir,
	)
	setDetachedProcAttr(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}
