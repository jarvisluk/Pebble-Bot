package project

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

func r15BaselineListRefNamesUnderPrefixFast(commonDir, prefix string) ([]string, bool) {
	normPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	seen := make(map[string]struct{})
	prefixSlash := normPrefix + "/"
	if f, err := os.Open(filepath.Join(commonDir, "packed-refs")); err == nil {
		sc := bufio.NewScanner(f)
		buf := make([]byte, 0, 16*1024)
		sc.Buffer(buf, 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' || line[0] == '^' {
				continue
			}
			_, name, hasSpace := strings.Cut(line, " ")
			if hasSpace && (name == normPrefix || strings.HasPrefix(name, prefixSlash)) {
				seen[name] = struct{}{}
			}
		}
		_ = f.Close()
	}
	root := filepath.Join(commonDir, filepath.FromSlash(normPrefix))
	if _, err := os.Stat(root); err == nil {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(d.Name(), ".lock") {
				return nil
			}
			rel, rerr := filepath.Rel(commonDir, p)
			if rerr != nil {
				return rerr
			}
			seen[filepath.ToSlash(rel)] = struct{}{}
			return nil
		})
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, true
}

func makeR15PackedRefsFixture(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	var buf bytes.Buffer
	buf.WriteString("# pack-refs with: peeled fully-peeled sorted\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&buf, "0123456789abcdef0123456789abcdef01234567 refs/tags/v0.1.%d\n", i)
	}
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&buf, "0123456789abcdef0123456789abcdef01234567 refs/heads/feat-%02d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "packed-refs"), buf.Bytes(), 0o644); err != nil {
		tb.Fatal(err)
	}
	headsDir := filepath.Join(dir, "refs", "heads")
	if err := os.MkdirAll(headsDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := os.WriteFile(filepath.Join(headsDir, fmt.Sprintf("loose-%02d", i)), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return dir
}

func TestR15ListRefNamesUnderPrefixFastParity(t *testing.T) {
	t.Parallel()
	dir := makeR15PackedRefsFixture(t)
	want, ok1 := r15BaselineListRefNamesUnderPrefixFast(dir, "refs/heads")
	got, ok2 := listRefNamesUnderPrefixFast(dir, "refs/heads")
	if !ok1 || !ok2 || !slices.Equal(got, want) {
		t.Fatalf("parity mismatch: ok=(%v,%v) len=(%d,%d)", ok1, ok2, len(got), len(want))
	}
}

func BenchmarkR15ListRefNamesUnderPrefixFast_Baseline(b *testing.B) {
	dir := makeR15PackedRefsFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		refs, ok := r15BaselineListRefNamesUnderPrefixFast(dir, "refs/heads")
		if !ok || len(refs) != 50 {
			b.Fatalf("ok=%v len=%d", ok, len(refs))
		}
	}
}

func BenchmarkR15ListRefNamesUnderPrefixFast_Optimized(b *testing.B) {
	dir := makeR15PackedRefsFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		refs, ok := listRefNamesUnderPrefixFast(dir, "refs/heads")
		if !ok || len(refs) != 50 {
			b.Fatalf("ok=%v len=%d", ok, len(refs))
		}
	}
}
