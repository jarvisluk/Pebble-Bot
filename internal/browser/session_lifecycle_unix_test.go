//go:build !windows

package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestDetachedWatchdogScriptExitsWithoutKillingOnPIDReuse(t *testing.T) {
	runScript := func(t *testing.T, pid int, sfile, profileDir string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(
			ctx,
			"/bin/sh",
			"-c",
			idleWatchdogScript,
			"pebble-browser-watchdog",
			strconv.Itoa(pid),
			sfile,
			"1",
			"1",
			profileDir,
		)
		if err := cmd.Run(); err != nil {
			t.Fatalf("watchdog script exited with error: %v", err)
		}
	}

	t.Run("missing_session_file", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-sh-missing")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		missingFile := sessionFilePath(stateDir, "removed-session")

		runScript(t, pid, missingFile, profileDir)

		if !processAlive(pid) {
			t.Fatalf("watchdog script killed unrelated PID %d when session file was missing", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("watchdog script deleted profileDir when session file was missing: %v", err)
		}
	})

	t.Run("pid_mismatch_in_session_file", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-sh-mismatch")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		sfile := writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "reused-session",
			PID:         pid + 99999,
			Owned:       true,
			Headed:      false,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().UnixMilli(),
		})

		runScript(t, pid, sfile, profileDir)

		if !processAlive(pid) {
			t.Fatalf("watchdog script killed unrelated PID %d when session PID changed", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("watchdog script deleted profileDir when session PID changed: %v", err)
		}
		if _, err := os.Stat(sfile); err != nil {
			t.Fatalf("watchdog script deleted session file when session PID changed: %v", err)
		}
	})

	t.Run("headed_session_never_killed", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-sh-headed")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		sfile := writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "headed-session",
			PID:         pid,
			Owned:       true,
			Headed:      true,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().Add(-1 * time.Hour).UnixMilli(),
		})

		runScript(t, pid, sfile, profileDir)

		if !processAlive(pid) {
			t.Fatalf("watchdog script killed headed PID %d", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("watchdog script deleted headed profileDir: %v", err)
		}
		if _, err := os.Stat(sfile); err != nil {
			t.Fatalf("watchdog script deleted headed session file: %v", err)
		}
	})

	t.Run("unowned_session_never_killed", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-sh-unowned")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		sfile := writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "unowned-session",
			PID:         pid,
			Owned:       false,
			Headed:      false,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().Add(-1 * time.Hour).UnixMilli(),
		})

		runScript(t, pid, sfile, profileDir)

		if !processAlive(pid) {
			t.Fatalf("watchdog script killed unowned PID %d", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("watchdog script deleted unowned profileDir: %v", err)
		}
		if _, err := os.Stat(sfile); err != nil {
			t.Fatalf("watchdog script deleted unowned session file: %v", err)
		}
	})
}
