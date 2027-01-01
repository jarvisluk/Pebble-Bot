package worktree

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/project"
)

func TestSnapshotWorkingTreeExcludesBuildArtifactsAndOversizedBinaries(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	mustGit := func(args ...string) string {
		t.Helper()
		out, err := RunGit(ctx, repo, []string{
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@local",
		}, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	mustGit("init", "-b", "main")
	mustWrite(".gitignore", []byte("ignored_dir/\n"))
	mustWrite("src/app.go", []byte("package src\n"))
	mustGit("add", ".")
	mustGit("commit", "-m", "initial")

	// Normal source change (must be included)
	mustWrite("src/new.go", []byte("package src\nfunc New() {}\n"))
	// Ignored by .gitignore (must be excluded)
	mustWrite("ignored_dir/secret.txt", []byte("ignored\n"))
	// Build artifacts NOT in .gitignore (must still be excluded by fallback guard)
	mustWrite("build/apple-macos/app", []byte("fake binary"))
	mustWrite("lib/libfoo.dylib", []byte("fake dylib"))
	mustWrite("Pebble.app.dSYM/Contents/Resources/DWARF/Pebble", []byte("fake dsym"))
	mustWrite("bot-hub-desktop", []byte("fake desktop binary"))
	// Oversized binary file (> DefaultMaxCheckpointBinaryBytes) NOT in .gitignore
	bigBin := bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03}, int(project.DefaultMaxCheckpointBinaryBytes/4)+1024)
	mustWrite("assets/huge.bin", bigBin)
	// Small binary file (must be included)
	mustWrite("assets/icon.bin", []byte{0x00, 0x01, 0x02})

	treeSHA, err := SnapshotWorkingTreeTree(ctx, repo, "")
	if err != nil {
		t.Fatalf("SnapshotWorkingTreeTree: %v", err)
	}
	filesOut := mustGit("ls-tree", "-r", "--name-only", treeSHA)
	files := make(map[string]bool)
	for _, line := range strings.Split(filesOut, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files[line] = true
		}
	}

	for _, want := range []string{"src/app.go", "src/new.go", "assets/icon.bin"} {
		if !files[want] {
			t.Errorf("expected %q to be included in snapshot tree, got files=%v", want, files)
		}
	}
	for _, forbid := range []string{
		"ignored_dir/secret.txt",
		"build/apple-macos/app",
		"lib/libfoo.dylib",
		"Pebble.app.dSYM/Contents/Resources/DWARF/Pebble",
		"bot-hub-desktop",
		"assets/huge.bin",
	} {
		if files[forbid] {
			t.Errorf("expected %q to be excluded from snapshot tree", forbid)
		}
	}
}
