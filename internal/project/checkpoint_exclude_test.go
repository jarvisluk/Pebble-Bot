package project

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestIsExcludedBuildArtifactPath(t *testing.T) {
	excluded := []string{
		"build/output.bin",
		"apps/apple/build/Release/Pebble",
		"build/",
		"Pebble.app.dSYM/Contents/Resources/DWARF/Pebble",
		"Derived/Test.xcresult/Info.plist",
		"App.debug.dylib",
		"lib/libfoo.dylib",
		"out/libbar.a",
		"obj/main.o",
		"CompilationCache.noindex/abc/data",
		"apps/apple/CompilationCache.noindex/entry",
		"bot-hub-desktop",
		"./bin/bot-hub-desktop",
		`apps\apple\build\Foo.o`,
	}
	for _, p := range excluded {
		if !IsExcludedBuildArtifactPath(p) {
			t.Errorf("expected %q to be excluded as build artifact", p)
		}
	}

	allowed := []string{
		"",
		".",
		"README.md",
		"internal/project/checkpoint_exclude.go",
		"internal/project/builder.go",
		"docs/build-guide.md",
		"cmd/bot-hub-desktop-helper/main.go",
		"src/libfoo.dylib.go",
		"src/foo.os",
	}
	for _, p := range allowed {
		if IsExcludedBuildArtifactPath(p) {
			t.Errorf("expected %q NOT to be excluded as build artifact", p)
		}
	}
}

func TestBuildArtifactIgnorePatternsImmutableCopy(t *testing.T) {
	p1 := BuildArtifactIgnorePatterns()
	if len(p1) == 0 {
		t.Fatal("expected non-empty ignore patterns")
	}
	p1[0] = "mutated/"
	p2 := BuildArtifactIgnorePatterns()
	if p2[0] != "build/" {
		t.Fatalf("expected defensive copy, got %q", p2[0])
	}
}

func TestBuildArtifactExcludePathspecsAndShouldSkipCheckpointFile(t *testing.T) {
	specs := BuildArtifactExcludePathspecs()
	if len(specs) == 0 {
		t.Fatal("expected non-empty exclude pathspecs")
	}
	dir := t.TempDir()
	bigBin := filepath.Join(dir, "huge.bin")
	if err := os.WriteFile(bigBin, bytes.Repeat([]byte{0x00, 0x01}, 512), 0o644); err != nil {
		t.Fatalf("write bigBin: %v", err)
	}
	bigText := filepath.Join(dir, "huge.txt")
	if err := os.WriteFile(bigText, bytes.Repeat([]byte("a"), 1024), 0o644); err != nil {
		t.Fatalf("write bigText: %v", err)
	}
	smallBin := filepath.Join(dir, "small.bin")
	if err := os.WriteFile(smallBin, []byte{0x00, 0x01}, 0o644); err != nil {
		t.Fatalf("write smallBin: %v", err)
	}

	if skip, reason := ShouldSkipCheckpointFile("build/apple-macos/app", bigText, 512); !skip || reason != "build_artifact" {
		t.Fatalf("expected build_artifact skip, got (%v, %q)", skip, reason)
	}
	if skip, reason := ShouldSkipCheckpointFile("assets/huge.bin", bigBin, 512); !skip || reason != "oversized_binary" {
		t.Fatalf("expected oversized_binary skip, got (%v, %q)", skip, reason)
	}
	if skip, reason := ShouldSkipCheckpointFile("docs/huge.txt", bigText, 512); skip {
		t.Fatalf("expected oversized text file NOT skipped, got (%v, %q)", skip, reason)
	}
	if skip, reason := ShouldSkipCheckpointFile("assets/small.bin", smallBin, 512); skip {
		t.Fatalf("expected small binary file NOT skipped, got (%v, %q)", skip, reason)
	}
}
