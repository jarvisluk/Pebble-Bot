package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func setupR21MentionWorkspace(tb testing.TB) string {
	tb.Helper()
	ws := tb.TempDir()
	for d := 0; d < 25; d++ {
		dir := filepath.Join(ws, fmt.Sprintf("pkg_%02d", d), "sub")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		for f := 0; f < 20; f++ {
			p := filepath.Join(dir, fmt.Sprintf("file_%02d.go", f))
			if err := os.WriteFile(p, []byte("package sub\n"), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return ws
}

func BenchmarkR21ScanWorkspaceMentionFiles(b *testing.B) {
	ws := setupR21MentionWorkspace(b)
	invalidateMentionFilesCache(ws)
	if got := scanWorkspaceMentionFiles(ws); len(got) != 500 {
		b.Fatalf("expected 500 files, got %d", len(got))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		files := scanWorkspaceMentionFiles(ws)
		if len(files) != 500 {
			b.Fatalf("expected 500 files, got %d", len(files))
		}
	}
}

func TestR21_ScanWorkspaceMentionFiles_ParityAndCopySafety(t *testing.T) {
	ws := setupR21MentionWorkspace(t)
	invalidateMentionFilesCache(ws)

	uncached := scanWorkspaceMentionFilesUncached(ws)
	first := scanWorkspaceMentionFiles(ws)
	if !slices.Equal(uncached, first) {
		t.Fatalf("cached result mismatch: len(uncached)=%d len(first)=%d", len(uncached), len(first))
	}

	// Mutate caller slice and verify cached copy is untouched.
	first[0] = "MUTATED_BY_CALLER"
	second := scanWorkspaceMentionFiles(ws)
	if second[0] == "MUTATED_BY_CALLER" {
		t.Fatal("caller mutation leaked into mentionFilesCache")
	}
	if !slices.Equal(uncached, second) {
		t.Fatal("second cached read did not match uncached baseline")
	}

	// Deterministic invalidation picks up a new top-level file.
	newFile := filepath.Join(ws, "brand_new.txt")
	if err := os.WriteFile(newFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	invalidateMentionFilesCache(ws)
	third := scanWorkspaceMentionFiles(ws)
	if len(third) != 501 {
		t.Fatalf("expected 501 files after adding brand_new.txt, got %d", len(third))
	}
}

func TestR21_ScanWorkspaceMentionFiles_ConcurrentRace(t *testing.T) {
	ws := setupR21MentionWorkspace(t)
	invalidateMentionFilesCache(ws)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if id == 0 && i%10 == 0 {
					invalidateMentionFilesCache(ws)
				}
				files := scanWorkspaceMentionFiles(ws)
				if len(files) != 500 {
					t.Errorf("unexpected file count: %d", len(files))
					return
				}
				files[0] = "scratch"
			}
		}(g)
	}
	wg.Wait()
}
