package scheduler

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunWatchProbeChecksMkdirAllError(t *testing.T) {
	t.Parallel()
	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockerFile, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := runWatchProbe(
		context.Background(),
		config.BotConfig{ID: "watch-bot", Workspace: filepath.Join(blockerFile, "child")},
		"",
		"",
		"",
		"echo hello",
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("unexpected context error: %v", err)
	}
	if res.ExitCode == 0 || !strings.Contains(res.StartErr, "prepare watch workspace") {
		t.Fatalf("expected MkdirAll failure captured in StartErr, got %+v", res)
	}
	if !isWatchProbeExecFailure(res) {
		t.Fatalf("expected MkdirAll failure to be classified as watch probe exec failure: %+v", res)
	}
}
