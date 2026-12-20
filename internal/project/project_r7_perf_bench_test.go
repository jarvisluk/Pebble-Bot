package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupR7BareMirror(tb testing.TB, mirrorsDir, projectID string, numPacked, numLoose int) {
	tb.Helper()
	mirrorPath := filepath.Join(mirrorsDir, projectID+".git")
	nsDir := filepath.FromSlash(DefaultRefNamespace)
	for _, sub := range []string{"objects", "refs/heads", filepath.Join(nsDir, "node-a", "heads"), filepath.Join(nsDir, "node-b", "heads"), "refs/upstream/heads", "refs/upstream/tags"} {
		if err := os.MkdirAll(filepath.Join(mirrorPath, sub), 0o755); err != nil {
			tb.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	if err := os.WriteFile(filepath.Join(mirrorPath, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		tb.Fatalf("write HEAD: %v", err)
	}
	var packed strings.Builder
	packed.WriteString("# pack-refs with: peeled fully-peeled sorted\n")
	for i := 0; i < numPacked; i++ {
		oid := fmt.Sprintf("%040x", i+1)
		if i%2 == 0 {
			fmt.Fprintf(&packed, "%s refs/upstream/tags/v0.%d.0\n", oid, i)
		} else {
			fmt.Fprintf(&packed, "%s %s/node-a/heads/feat-%03d\n", oid, DefaultRefNamespace, i)
		}
	}
	if err := os.WriteFile(filepath.Join(mirrorPath, "packed-refs"), []byte(packed.String()), 0o644); err != nil {
		tb.Fatalf("write packed-refs: %v", err)
	}
	for i := 0; i < numLoose; i++ {
		oid := fmt.Sprintf("%040x\n", 10000+i)
		refPath := filepath.Join(mirrorPath, nsDir, "node-b", "heads", fmt.Sprintf("branch-%03d", i))
		if err := os.WriteFile(refPath, []byte(oid), 0o644); err != nil {
			tb.Fatalf("write loose ref: %v", err)
		}
	}
}

func BenchmarkR7MirrorRefsDigestSingle(b *testing.B) {
	mirrorsDir := b.TempDir()
	setupR7BareMirror(b, mirrorsDir, "proj-00", 250, 20)
	mgr := NewMirrorManager(mirrorsDir)
	// Warm once.
	if d, ok := mgr.MirrorRefsDigest("proj-00", DefaultRefNamespace); !ok || d == "" {
		b.Fatalf("expected valid digest, got ok=%v d=%q", ok, d)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, ok := mgr.MirrorRefsDigest("proj-00", DefaultRefNamespace)
		if !ok || d == "" {
			b.Fatalf("digest failed")
		}
	}
}

func BenchmarkR7MirrorRefsDigest10Projects(b *testing.B) {
	mirrorsDir := b.TempDir()
	ids := make([]string, 10)
	for i := range ids {
		ids[i] = fmt.Sprintf("proj-%02d", i)
		setupR7BareMirror(b, mirrorsDir, ids[i], 250, 20)
	}
	mgr := NewMirrorManager(mirrorsDir)
	for _, id := range ids {
		if d, ok := mgr.MirrorRefsDigest(id, DefaultRefNamespace); !ok || d == "" {
			b.Fatalf("warm %s failed", id)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range ids {
			d, ok := mgr.MirrorRefsDigest(id, DefaultRefNamespace)
			if !ok || d == "" {
				b.Fatalf("digest %s failed", id)
			}
		}
	}
}

func TestR7MirrorRefsDigestCacheInvalidation(t *testing.T) {
	t.Parallel()
	mirrorsDir := t.TempDir()
	setupR7BareMirror(t, mirrorsDir, "proj-cache", 50, 5)
	mgr := NewMirrorManager(mirrorsDir)

	d1, ok := mgr.MirrorRefsDigest("proj-cache", DefaultRefNamespace)
	if !ok || d1 == "" {
		t.Fatalf("initial digest failed: ok=%v d=%q", ok, d1)
	}
	// Repeat call hits stat-validated cache and returns exact same digest.
	d2, ok := mgr.MirrorRefsDigest("proj-cache", DefaultRefNamespace)
	if !ok || d2 != d1 {
		t.Fatalf("cached digest mismatch: got %q want %q", d2, d1)
	}

	// 1. Atomic rename update of an existing loose ref (how git updates refs) -> SameFile/inode changes immediately.
	nsDir := filepath.FromSlash(DefaultRefNamespace)
	loosePath := filepath.Join(mirrorsDir, "proj-cache.git", nsDir, "node-b", "heads", "branch-000")
	lockPath := loosePath + ".lock"
	if err := os.WriteFile(lockPath, []byte(fmt.Sprintf("%040x\n", 999999)), 0o644); err != nil {
		t.Fatalf("write loose ref lock: %v", err)
	}
	if err := os.Rename(lockPath, loosePath); err != nil {
		t.Fatalf("rename loose ref: %v", err)
	}
	d3, ok := mgr.MirrorRefsDigest("proj-cache", DefaultRefNamespace)
	if !ok || d3 == "" || d3 == d1 {
		t.Fatalf("expected digest to change after atomic loose ref update: d3=%q d1=%q", d3, d1)
	}

	// 2. Add a brand new loose ref -> directory mtime changes -> must detect.
	newRefPath := filepath.Join(mirrorsDir, "proj-cache.git", nsDir, "node-b", "heads", "branch-new")
	if err := os.WriteFile(newRefPath, []byte(fmt.Sprintf("%040x\n", 888888)), 0o644); err != nil {
		t.Fatalf("create loose ref: %v", err)
	}
	d4, ok := mgr.MirrorRefsDigest("proj-cache", DefaultRefNamespace)
	if !ok || d4 == "" || d4 == d3 {
		t.Fatalf("expected digest to change after new loose ref: d4=%q d3=%q", d4, d3)
	}

	// 3. Delete mirror externally -> must return ok=false.
	if err := os.RemoveAll(filepath.Join(mirrorsDir, "proj-cache.git")); err != nil {
		t.Fatalf("remove mirror: %v", err)
	}
	if d5, ok := mgr.MirrorRefsDigest("proj-cache", DefaultRefNamespace); ok || d5 != "" {
		t.Fatalf("expected ok=false after external mirror removal, got ok=%v d=%q", ok, d5)
	}
}
