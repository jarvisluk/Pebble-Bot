package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !cond() {
		t.Fatalf("timed out after %v waiting for: %s", timeout, desc)
	}
}

func spawnDetachedSleep(t *testing.T) (int, <-chan struct{}) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process group test requires non-Windows OS")
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 60")
	setDetachedProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start detached sleep: %v", err)
	}
	pid := cmd.Process.Pid
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		terminateProcess(pid)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	return pid, done
}

func writeRawSessionFile(t *testing.T, stateDir string, st *SessionState) string {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("mkdir stateDir: %v", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	path := sessionFilePath(stateDir, st.Session)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	return path
}

func TestResolveIdleTimeout(t *testing.T) {
	cases := []struct {
		name string
		env  string
		set  bool
		want time.Duration
	}{
		{name: "unset", set: false, want: DefaultIdleTimeout},
		{name: "empty", env: "   ", set: true, want: DefaultIdleTimeout},
		{name: "disabled_zero", env: "0", set: true, want: 0},
		{name: "disabled_zero_dur", env: "0s", set: true, want: 0},
		{name: "disabled_negative", env: "-10s", set: true, want: 0},
		{name: "duration", env: "3m30s", set: true, want: 210 * time.Second},
		{name: "seconds", env: "45", set: true, want: 45 * time.Second},
		{name: "invalid", env: "not-a-duration", set: true, want: DefaultIdleTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv("PEBBLE_BROWSER_IDLE_TIMEOUT", tc.env)
			} else {
				t.Setenv("PEBBLE_BROWSER_IDLE_TIMEOUT", "")
				_ = os.Unsetenv("PEBBLE_BROWSER_IDLE_TIMEOUT")
			}
			if got := ResolveIdleTimeout(); got != tc.want {
				t.Fatalf("ResolveIdleTimeout() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTerminateProcessGroupAndGuards(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process group test requires non-Windows OS")
	}

	// Safety guards: must never kill invalid PIDs, init, or self.
	terminateProcess(0)
	terminateProcess(1)
	terminateProcess(-42)
	terminateProcess(os.Getpid())

	// Spawn a detached shell that spawns a child sleep and prints the child PID.
	cmd := exec.Command("/bin/sh", "-c", "sleep 60 & echo $!; wait")
	setDetachedProcAttr(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start group leader: %v", err)
	}
	leaderPID := cmd.Process.Pid
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		terminateProcess(leaderPID)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || childPID <= 1 {
		t.Fatalf("unexpected child pid %q (err=%v)", line, err)
	}
	t.Cleanup(func() { terminateProcess(childPID) })

	if !processAlive(leaderPID) || !processAlive(childPID) {
		t.Fatalf("expected leader (%d) and child (%d) to be alive before termination", leaderPID, childPID)
	}

	terminateProcess(leaderPID)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("leader process %d did not exit after terminateProcess", leaderPID)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return !processAlive(leaderPID) && !processAlive(childPID)
	}, "both leader and child processes to exit")
}

func TestReapStaleSessions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process lifecycle test requires non-Windows OS")
	}
	stateDir := t.TempDir()
	profileRoot := t.TempDir()
	now := time.Now()
	maxIdle := 10 * time.Minute

	// 1. Owned headless expired -> killed, temp profile & session file removed.
	expiredPID, expiredDone := spawnDetachedSleep(t)
	expiredProfile := filepath.Join(profileRoot, "pebble-browser-profile-expired")
	if err := os.MkdirAll(expiredProfile, 0o700); err != nil {
		t.Fatalf("mkdir expiredProfile: %v", err)
	}
	expiredFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "expired-headless",
		PID:         expiredPID,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: expiredProfile,
		UpdatedAt:   now.Add(-20 * time.Minute).UnixMilli(),
	})

	// 2. Owned headless fresh -> kept alive.
	freshPID, _ := spawnDetachedSleep(t)
	freshProfile := filepath.Join(profileRoot, "pebble-browser-profile-fresh")
	if err := os.MkdirAll(freshProfile, 0o700); err != nil {
		t.Fatalf("mkdir freshProfile: %v", err)
	}
	freshFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "fresh-headless",
		PID:         freshPID,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: freshProfile,
		UpdatedAt:   now.Add(-1 * time.Minute).UnixMilli(),
	})

	// 3. Owned headed old -> kept alive (idle TTL only expires headless).
	headedPID, _ := spawnDetachedSleep(t)
	headedFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:   "old-headed",
		PID:       headedPID,
		Owned:     true,
		Headed:    true,
		UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(),
	})

	// 4. Unowned old -> NEVER killed or removed.
	unownedPID, _ := spawnDetachedSleep(t)
	unownedFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:   "external-cdp",
		PID:       unownedPID,
		Owned:     false,
		Headed:    false,
		UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(),
	})

	// 5. Owned dead PID -> session file + temp profile cleaned.
	deadCmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := deadCmd.Run(); err != nil {
		t.Fatalf("run deadCmd: %v", err)
	}
	deadPID := deadCmd.Process.Pid
	deadProfile := filepath.Join(profileRoot, "pebble-browser-profile-dead")
	if err := os.MkdirAll(deadProfile, 0o700); err != nil {
		t.Fatalf("mkdir deadProfile: %v", err)
	}
	deadFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "dead-owned",
		PID:         deadPID,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: deadProfile,
		UpdatedAt:   now.UnixMilli(),
	})

	reaped := reapStaleSessionsAt(stateDir, maxIdle, now, false)
	if reaped != 2 {
		t.Fatalf("reaped = %d, want 2", reaped)
	}

	// Verify expired-headless was terminated and cleaned.
	select {
	case <-expiredDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("expired headless process %d did not exit", expiredPID)
	}
	if _, err := os.Stat(expiredFile); !os.IsNotExist(err) {
		t.Fatalf("expected expired session file removed, err=%v", err)
	}
	if _, err := os.Stat(expiredProfile); !os.IsNotExist(err) {
		t.Fatalf("expected expired temp profile removed, err=%v", err)
	}

	// Verify dead-owned was cleaned.
	if _, err := os.Stat(deadFile); !os.IsNotExist(err) {
		t.Fatalf("expected dead session file removed, err=%v", err)
	}
	if _, err := os.Stat(deadProfile); !os.IsNotExist(err) {
		t.Fatalf("expected dead temp profile removed, err=%v", err)
	}

	// Verify fresh-headless, old-headed, and external-cdp were untouched.
	for _, tc := range []struct {
		name string
		pid  int
		file string
	}{
		{"fresh-headless", freshPID, freshFile},
		{"old-headed", headedPID, headedFile},
		{"external-cdp", unownedPID, unownedFile},
	} {
		if !processAlive(tc.pid) {
			t.Fatalf("expected %s (pid=%d) to remain alive", tc.name, tc.pid)
		}
		if _, err := os.Stat(tc.file); err != nil {
			t.Fatalf("expected %s session file to remain: %v", tc.name, err)
		}
	}
	if _, err := os.Stat(freshProfile); err != nil {
		t.Fatalf("expected fresh temp profile to remain: %v", err)
	}
}

func TestReapOrphanProfileDirs(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-2 * time.Hour)

	mk := func(name string, mtime time.Time) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
		return p
	}

	orphanOld := mk("pebble-browser-profile-orphan-old", oldTime)
	orphanFresh := mk("pebble-browser-profile-orphan-fresh", now)
	activeOld := mk("pebble-browser-profile-active-old", oldTime)
	unrelatedOld := mk("other-temp-dir-old", oldTime)

	activeDirs := map[string]struct{}{
		filepath.Clean(activeOld): {},
	}
	removed := reapOrphanProfileDirs(root, activeDirs, 30*time.Minute, now)
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(orphanOld); !os.IsNotExist(err) {
		t.Fatalf("expected orphanOld removed, err=%v", err)
	}
	for _, keep := range []string{orphanFresh, activeOld, unrelatedOld} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("expected %s to remain: %v", filepath.Base(keep), err)
		}
	}
}

func TestRunIdleWatchdog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX watchdog test requires non-Windows OS")
	}
	stateDir := t.TempDir()
	profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-watchdog")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatalf("mkdir profileDir: %v", err)
	}

	pid, procDone := spawnDetachedSleep(t)
	sfile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "watchdog-go",
		PID:         pid,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: profileDir,
		UpdatedAt:   time.Now().UnixMilli(),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wdDone := make(chan struct{})
	go func() {
		runIdleWatchdog(ctx, sfile, pid, profileDir, true, 150*time.Millisecond, 25*time.Millisecond)
		close(wdDone)
	}()

	select {
	case <-wdDone:
	case <-time.After(4 * time.Second):
		t.Fatalf("runIdleWatchdog did not finish after idle timeout")
	}
	select {
	case <-procDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("watched process %d did not exit", pid)
	}
	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("expected watchdog to remove temp profile, err=%v", err)
	}
	if _, err := os.Stat(sfile); !os.IsNotExist(err) {
		t.Fatalf("expected watchdog to remove session file, err=%v", err)
	}
}

func TestStartIdleWatchdogDetached(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX detached watchdog test requires non-Windows OS")
	}
	stateDir := t.TempDir()
	profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-detached-wd")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatalf("mkdir profileDir: %v", err)
	}

	pid, procDone := spawnDetachedSleep(t)
	sfile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "watchdog-posix",
		PID:         pid,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: profileDir,
		UpdatedAt:   time.Now().UnixMilli(),
	})

	startIdleWatchdog(sfile, pid, profileDir, true, 1*time.Second)

	select {
	case <-procDone:
	case <-time.After(6 * time.Second):
		t.Fatalf("detached watchdog did not terminate idle process %d in time", pid)
	}
	waitUntil(t, 3*time.Second, func() bool {
		_, pErr := os.Stat(profileDir)
		_, sErr := os.Stat(sfile)
		return os.IsNotExist(pErr) && os.IsNotExist(sErr)
	}, "detached watchdog to clean up temp profile and session file")
}

func TestRunIdleWatchdogExitsOnRemovedOrChangedSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX watchdog test requires non-Windows OS")
	}

	t.Run("session_removed", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-wd-removed")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		sfile := writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "watchdog-removed",
			PID:         pid,
			Owned:       true,
			Headed:      false,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().UnixMilli(),
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		wdDone := make(chan struct{})
		go func() {
			runIdleWatchdog(ctx, sfile, pid, profileDir, true, 5*time.Second, 25*time.Millisecond)
			close(wdDone)
		}()

		if err := os.Remove(sfile); err != nil {
			t.Fatalf("remove session file: %v", err)
		}

		select {
		case <-wdDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("runIdleWatchdog did not exit after session file was removed")
		}
		if !processAlive(pid) {
			t.Fatalf("expected process %d to remain alive when session file was removed", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("expected profile dir to remain untouched when session file was removed: %v", err)
		}
	})

	t.Run("pid_changed", func(t *testing.T) {
		stateDir := t.TempDir()
		profileDir := filepath.Join(t.TempDir(), "pebble-browser-profile-wd-pid-changed")
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			t.Fatalf("mkdir profileDir: %v", err)
		}
		pid, _ := spawnDetachedSleep(t)
		sfile := writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "watchdog-pid-changed",
			PID:         pid,
			Owned:       true,
			Headed:      false,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().UnixMilli(),
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		wdDone := make(chan struct{})
		go func() {
			runIdleWatchdog(ctx, sfile, pid, profileDir, true, 5*time.Second, 25*time.Millisecond)
			close(wdDone)
		}()

		writeRawSessionFile(t, stateDir, &SessionState{
			Session:     "watchdog-pid-changed",
			PID:         pid + 100000,
			Owned:       true,
			Headed:      false,
			TempProfile: true,
			UserDataDir: profileDir,
			UpdatedAt:   time.Now().UnixMilli(),
		})

		select {
		case <-wdDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("runIdleWatchdog did not exit after session PID changed")
		}
		if !processAlive(pid) {
			t.Fatalf("expected process %d to remain alive after session PID changed", pid)
		}
		if _, err := os.Stat(profileDir); err != nil {
			t.Fatalf("expected profile dir to remain untouched after session PID changed: %v", err)
		}
	})
}

func TestInspectSessionsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process lifecycle test requires non-Windows OS")
	}
	stateDir := t.TempDir()
	profileRoot := t.TempDir()
	now := time.Now()
	maxIdle := 10 * time.Minute

	mkProfile := func(name string) string {
		p := filepath.Join(profileRoot, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		return p
	}

	// 1. Active owned headless session.
	freshPID, _ := spawnDetachedSleep(t)
	freshProfile := mkProfile("pebble-browser-profile-active")
	freshFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "alpha",
		PID:         freshPID,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: freshProfile,
		UpdatedAt:   now.Add(-1 * time.Minute).UnixMilli(),
	})

	// 2. Active owned headed session (old, but headed does not expire).
	headedPID, _ := spawnDetachedSleep(t)
	headedFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:   "beta-headed",
		PID:       headedPID,
		Owned:     true,
		Headed:    true,
		UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(),
	})

	// 3. Active unowned external session.
	externalFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:   "gamma-external",
		Owned:     false,
		UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(),
	})

	// 4. Stale owned headless session (live PID, expired).
	expiredPID, _ := spawnDetachedSleep(t)
	expiredProfile := mkProfile("pebble-browser-profile-expired")
	expiredFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "stale-expired",
		PID:         expiredPID,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: expiredProfile,
		UpdatedAt:   now.Add(-30 * time.Minute).UnixMilli(),
	})

	// 5. Stale owned session (dead PID).
	deadCmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := deadCmd.Run(); err != nil {
		t.Fatalf("run deadCmd: %v", err)
	}
	deadProfile := mkProfile("pebble-browser-profile-dead")
	deadFile := writeRawSessionFile(t, stateDir, &SessionState{
		Session:     "stale-dead",
		PID:         deadCmd.Process.Pid,
		Owned:       true,
		Headed:      false,
		TempProfile: true,
		UserDataDir: deadProfile,
		UpdatedAt:   now.UnixMilli(),
	})

	// 6. Unreferenced orphan temp profile + unrelated directory.
	orphanProfile := mkProfile("pebble-browser-profile-orphan")
	unrelatedDir := mkProfile("other-temp-dir")

	diag := inspectSessionsAt(stateDir, maxIdle, now, profileRoot)
	if diag.StateDir != stateDir {
		t.Fatalf("StateDir = %q, want %q", diag.StateDir, stateDir)
	}
	if diag.ActiveSessions != 3 {
		t.Fatalf("ActiveSessions = %d, want 3", diag.ActiveSessions)
	}
	if diag.StaleSessions != 2 {
		t.Fatalf("StaleSessions = %d, want 2", diag.StaleSessions)
	}
	if diag.OrphanTempProfiles != 1 {
		t.Fatalf("OrphanTempProfiles = %d, want 1", diag.OrphanTempProfiles)
	}
	wantNames := []string{"alpha", "beta-headed", "gamma-external"}
	if len(diag.SessionNames) != len(wantNames) {
		t.Fatalf("SessionNames = %v, want %v", diag.SessionNames, wantNames)
	}
	for i := range wantNames {
		if diag.SessionNames[i] != wantNames[i] {
			t.Fatalf("SessionNames[%d] = %q, want %q", i, diag.SessionNames[i], wantNames[i])
		}
	}

	// Verify strictly read-only: InspectSessions also does not mutate anything.
	pubDiag := InspectSessions(stateDir, maxIdle)
	if pubDiag.ActiveSessions != 3 || pubDiag.StaleSessions != 2 || pubDiag.OrphanTempProfiles != 0 {
		t.Fatalf("InspectSessions(custom stateDir) = %+v, want active=3 stale=2 orphan=0", pubDiag)
	}

	// Verify processes, session files, and profile dirs were NOT killed or deleted.
	for _, tc := range []struct {
		name string
		pid  int
	}{
		{"fresh", freshPID},
		{"headed", headedPID},
		{"expired", expiredPID},
	} {
		if !processAlive(tc.pid) {
			t.Fatalf("InspectSessions unexpectedly killed %s process %d", tc.name, tc.pid)
		}
	}
	for _, p := range []string{freshFile, headedFile, externalFile, expiredFile, deadFile, freshProfile, expiredProfile, deadProfile, orphanProfile, unrelatedDir} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("InspectSessions unexpectedly removed %s: %v", p, err)
		}
	}
}
