package project

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func r17BaselineListFiles(s *fsContextSource, relDir string, maxDepth int) []string {
	norm, ok := isSafeContextRelPath(relDir)
	if !ok {
		return nil
	}
	baseFull := filepath.Join(s.rootReal, filepath.FromSlash(norm))
	resolvedBase, err := filepath.EvalSymlinks(baseFull)
	if err != nil {
		return nil
	}
	if resolvedBase = filepath.Clean(resolvedBase); !isWithinCleanRoot(s.rootReal, resolvedBase) {
		return nil
	}
	info, err := os.Stat(resolvedBase)
	if err != nil || !info.IsDir() {
		return nil
	}
	var out []string
	var walk func(curAbs, curRel string, depth int)
	walk = func(curAbs, curRel string, depth int) {
		if depth > maxDepth || len(out) >= maxContextDirEntries {
			return
		}
		entries, err := os.ReadDir(curAbs)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if len(out) >= maxContextDirEntries {
				return
			}
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			childRel, childAbs := curRel+"/"+name, filepath.Join(curAbs, name)
			resolved, rerr := filepath.EvalSymlinks(childAbs)
			if rerr != nil {
				continue
			}
			if resolved = filepath.Clean(resolved); !isWithinCleanRoot(s.rootReal, resolved) {
				continue
			}
			st, serr := os.Stat(resolved)
			if serr != nil {
				continue
			}
			if st.IsDir() {
				if depth < maxDepth {
					walk(resolved, childRel, depth+1)
				}
				continue
			}
			out = append(out, childRel)
		}
	}
	walk(resolvedBase, norm, 0)
	slices.Sort(out)
	return out
}

func makeR17ContextFixture(tb testing.TB) (*fsContextSource, string) {
	tb.Helper()
	root := tb.TempDir()
	outside := tb.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.md"), []byte("secret"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Agents\nRules here\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	docsDir := filepath.Join(root, "docs")
	for d := 0; d < 6; d++ {
		sub := filepath.Join(docsDir, fmt.Sprintf("section-%02d", d))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			tb.Fatal(err)
		}
		for f := 0; f < 16; f++ {
			p := filepath.Join(sub, fmt.Sprintf("guide-%02d.md", f))
			if err := os.WriteFile(p, []byte("# Guide\ncontent\n"), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	// Symlink inside root (allowed) and outside root (must be rejected).
	_ = os.Symlink(filepath.Join(root, "AGENTS.md"), filepath.Join(docsDir, "agents-link.md"))
	_ = os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(docsDir, "escape-link.md"))
	_ = os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "ESCAPE.md"))

	src, err := newFSContextSource(root)
	if err != nil {
		tb.Fatal(err)
	}
	return src, root
}

func TestR17FSContextSourceFastPathParityAndSymlinkSafety(t *testing.T) {
	t.Parallel()
	src, _ := makeR17ContextFixture(t)
	ctx := context.Background()

	want := r17BaselineListFiles(src, "docs", 2)
	got := src.listFiles(ctx, "docs", 2)
	if !slices.Equal(got, want) {
		t.Fatalf("listFiles parity mismatch:\ngot:  %v\nwant: %v", got, want)
	}
	for _, p := range got {
		if strings.Contains(p, "escape-link.md") {
			t.Fatalf("symlink escape leaked into listFiles: %s", p)
		}
	}
	if _, _, ok := src.readFile(ctx, "AGENTS.md", maxContextSingleFileBytes); !ok {
		t.Fatalf("expected AGENTS.md read to succeed")
	}
	if _, _, ok := src.readFile(ctx, "ESCAPE.md", maxContextSingleFileBytes); ok {
		t.Fatalf("expected ESCAPE.md symlink outside root to be rejected")
	}
}

func BenchmarkR17FSContextListFiles_BaselineEvalSymlinks(b *testing.B) {
	src, _ := makeR17ContextFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := r17BaselineListFiles(src, "docs", 2)
		if len(got) == 0 {
			b.Fatal("empty list")
		}
	}
}

func BenchmarkR17FSContextListFiles_OptimizedFastDType(b *testing.B) {
	src, _ := makeR17ContextFixture(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := src.listFiles(ctx, "docs", 2)
		if len(got) == 0 {
			b.Fatal("empty list")
		}
	}
}
