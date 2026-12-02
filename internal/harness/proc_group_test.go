package harness

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestProcessGroupHelperProcess is a cross-platform helper subprocess invoked via
// os.Args[0] so process-tree kill tests work identically on Unix and Windows without /bin/sh.
func TestProcessGroupHelperProcess(t *testing.T) {
	mode := os.Getenv("PEBBLE_TEST_PROCTREE_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "sleep":
		fmt.Println("READY")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "spawn-child":
		child := exec.Command(os.Args[0], "-test.run=^TestProcessGroupHelperProcess$")
		child.Env = append(os.Environ(), "PEBBLE_TEST_PROCTREE_MODE=sleep")
		stdout, err := child.StdoutPipe()
		if err != nil {
			fmt.Fprintf(os.Stderr, "pipe: %v\n", err)
			os.Exit(2)
		}
		if err := child.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "start child: %v\n", err)
			os.Exit(2)
		}
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		if strings.TrimSpace(line) != "READY" {
			fmt.Fprintf(os.Stderr, "unexpected child line: %q\n", line)
			_ = child.Process.Kill()
			os.Exit(2)
		}
		fmt.Printf("CHILD_PID=%d\n", child.Process.Pid)
		time.Sleep(30 * time.Second)
		_ = child.Process.Kill()
		_ = child.Wait()
		os.Exit(0)
	default:
		os.Exit(0)
	}
}

func startProcTreeHelper(t *testing.T, mode string) (*exec.Cmd, *bufio.Reader) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessGroupHelperProcess$")
	cmd.Env = append(os.Environ(), "PEBBLE_TEST_PROCTREE_MODE="+mode)
	configureProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start helper (%s): %v", mode, err)
	}
	return cmd, bufio.NewReader(stdout)
}

func TestKillProcessGroupKillsDescendantsCrossPlatform(t *testing.T) {
	t.Parallel()
	cmd, r := startProcTreeHelper(t, "spawn-child")
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
	}()

	line, err := r.ReadString('\n')
	if err != nil {
		_ = killProcessGroup(cmd)
		t.Fatalf("read CHILD_PID line: %v", err)
	}
	pidStr, ok := strings.CutPrefix(strings.TrimSpace(line), "CHILD_PID=")
	if !ok {
		_ = killProcessGroup(cmd)
		t.Fatalf("unexpected helper output: %q", line)
	}
	childPID, err := strconv.Atoi(pidStr)
	if err != nil || childPID <= 0 {
		_ = killProcessGroup(cmd)
		t.Fatalf("invalid child pid %q: %v", pidStr, err)
	}
	if !isProcessAlive(childPID) {
		_ = killProcessGroup(cmd)
		t.Fatalf("expected grandchild pid %d to be alive before kill", childPID)
	}

	if err := killProcessGroup(cmd); err != nil {
		t.Fatalf("killProcessGroup failed: %v", err)
	}

	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("parent helper process did not exit promptly after killProcessGroup")
	}

	deadline := time.Now().Add(3 * time.Second)
	for isProcessAlive(childPID) && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if isProcessAlive(childPID) {
		if p, findErr := os.FindProcess(childPID); findErr == nil {
			_ = p.Kill()
		}
		t.Fatalf("grandchild pid %d survived killProcessGroup", childPID)
	}

	// Re-killing an already-exited command must return nil or os.ErrProcessDone without panicking.
	if err := killProcessGroup(cmd); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("killProcessGroup on exited cmd returned unexpected error: %v", err)
	}
}

func TestTerminateProcessGroupCrossPlatform(t *testing.T) {
	t.Parallel()
	cmd, r := startProcTreeHelper(t, "sleep")
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	line, err := r.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "READY" {
		_ = killProcessGroup(cmd)
		t.Fatalf("helper failed to become ready: line=%q err=%v", line, err)
	}

	start := time.Now()
	terminateProcessGroup(cmd, exited, 80*time.Millisecond)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("terminateProcessGroup took too long: %v", time.Since(start))
	}
	select {
	case <-exited:
	default:
		t.Fatal("expected helper process to exit after terminateProcessGroup")
	}

	// Calling again after exited closed must return immediately.
	start = time.Now()
	terminateProcessGroup(cmd, exited, time.Second)
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("terminateProcessGroup blocked on already-exited process: %v", time.Since(start))
	}
}

func TestBinaryCandidateNamesAndExtraDirLookup(t *testing.T) {
	origLookPath := lookPathFunc
	origExtraDirs := extraBinDirsFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		extraBinDirsFunc = origExtraDirs
	})

	tmp := t.TempDir()
	mockName := "mycli"
	if runtime.GOOS == "windows" {
		mockName = "mycli.cmd"
	}
	mockPath := filepath.Join(tmp, mockName)
	if err := os.WriteFile(mockPath, []byte("echo ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	lookPathFunc = func(string) (string, error) { return "", os.ErrNotExist }
	extraBinDirsFunc = func() []string { return []string{tmp} }

	got, ok := findBinary("mycli")
	if !ok || got != mockPath {
		t.Fatalf("findBinary(mycli) = (%q, %v), want (%q, true)", got, ok, mockPath)
	}

	namesWithExt := binaryCandidateNames("tool.exe")
	if len(namesWithExt) != 1 || namesWithExt[0] != "tool.exe" {
		t.Fatalf("binaryCandidateNames(tool.exe) = %v, want [tool.exe]", namesWithExt)
	}
}
