package syncer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointRunGitValidatesDir(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing-dir")
	if _, err := runGit(context.Background(), missing, "status"); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected runGit on missing dir to fail validation, got %v", err)
	}
	filePath := filepath.Join(t.TempDir(), "regular.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitBytes(context.Background(), filePath, "status"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected runGitBytes on file path to fail validation, got %v", err)
	}
}
