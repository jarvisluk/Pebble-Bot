package project

import "testing"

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
