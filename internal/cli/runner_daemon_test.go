package cli

import (
	"bot-hub/internal/runnerd"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunnerDaemonSubprocessSpawnAndUpgradeDrain(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess build test in short mode")
	}
	tmp := t.TempDir()
	binPath := strings.TrimSpace(os.Getenv("PEBBLE_TEST_BIN"))
	if binPath != "" {
		if info, err := os.Stat(binPath); err != nil || info.IsDir() {
			binPath = ""
		}
	}
	if binPath == "" {
		binName := "pebble-test"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		binPath = filepath.Join(tmp, binName)
		buildCmd := exec.Command("go", "build", "-o", binPath, "../../cmd/pebble")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			t.Fatalf("build pebble binary: %v\n%s", err, string(out))
		}
	}

	stateDir := filepath.Join(tmp, "state")
	client1 := runnerd.NewClient(runnerd.ClientOptions{
		StateDir:   stateDir,
		BinaryPath: binPath,
		Version:    "0.0.0-dev",
		AutoSpawn:  true,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	meta1, err := client1.EnsureReady(ctx)
	if err != nil {
		t.Fatalf("EnsureReady subprocess spawn failed: %v", err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(meta1.PID); err == nil {
			_ = p.Kill()
		}
	})
	if meta1.PID <= 0 || meta1.PID == os.Getpid() {
		t.Fatalf("expected separate daemon PID, got %d (self=%d)", meta1.PID, os.Getpid())
	}

	runs, err := client1.ListRuns(ctx)
	if err != nil || len(runs) != 0 {
		t.Fatalf("ListRuns on fresh daemon: runs=%+v err=%v", runs, err)
	}

	client2 := runnerd.NewClient(runnerd.ClientOptions{
		StateDir:   stateDir,
		BinaryPath: binPath,
		Version:    "9.9.9-upgrade",
		Commit:     "newcommit",
		AutoSpawn:  true,
	})
	meta2, err := client2.EnsureReady(ctx)
	if err != nil {
		t.Fatalf("EnsureReady upgrade respawn failed: %v", err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(meta2.PID); err == nil {
			_ = p.Kill()
		}
	})
	if meta2.PID == meta1.PID {
		t.Fatalf("expected idle daemon to exit and respawn with new PID on version change, still pid=%d", meta2.PID)
	}
}
