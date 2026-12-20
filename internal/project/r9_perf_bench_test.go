package project

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupR9MirrorWithSymref(tb testing.TB) (*MirrorManager, string, string, string) {
	tb.Helper()
	ctx := context.Background()
	tmp := tb.TempDir()
	srcRepo := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcRepo, 0o755); err != nil {
		tb.Fatal(err)
	}
	mustGit := func(dir string, args ...string) string {
		tb.Helper()
		out, err := runGit(ctx, dir, nil, nil, args...)
		if err != nil {
			tb.Fatalf("git %v in %s failed: %v", args, dir, err)
		}
		return strings.TrimSpace(out)
	}
	mustGit(srcRepo, "init", "-b", "main")
	mustGit(srcRepo, "config", "user.name", "Bench")
	mustGit(srcRepo, "config", "user.email", "bench@example.com")
	if err := os.WriteFile(filepath.Join(srcRepo, "a.txt"), []byte("hello world\nline 2\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	mustGit(srcRepo, "add", ".")
	mustGit(srcRepo, "commit", "-m", "init")
	c1 := mustGit(srcRepo, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(srcRepo, "a.txt"), []byte("hello world\nline 2 updated\nline 3\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "b.txt"), []byte("second file\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	mustGit(srcRepo, "add", ".")
	mustGit(srcRepo, "commit", "-m", "second")
	c2 := mustGit(srcRepo, "rev-parse", "HEAD")

	mm := NewMirrorManager(filepath.Join(tmp, "mirrors"))
	mirrorPath, err := mm.EnsureMirror(ctx, "demo")
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := mm.CloneBareFromUpstream(ctx, "demo", srcRepo, ""); err != nil {
		tb.Fatal(err)
	}
	// Populate additional upstream and node refs to mirror real production repos.
	for i := 0; i < 20; i++ {
		mustGit(mirrorPath, "update-ref", fmt.Sprintf("refs/upstream/heads/feat-%02d", i), c2)
	}
	for n := 0; n < 3; n++ {
		for i := 0; i < 10; i++ {
			sha := c2
			if i%2 == 0 {
				sha = c1
			}
			mustGit(mirrorPath, "update-ref", fmt.Sprintf("%s/node-%d/heads/b-%02d", DefaultRefNamespace, n, i), sha)
		}
	}
	// Ensure refs/upstream/HEAD is a symbolic ref (standard after FetchUpstream/CloneBareFromUpstream).
	mustGit(mirrorPath, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/main")
	return mm, "refs/upstream/heads/main", fmt.Sprintf("%s/node-0/heads/b-00", DefaultRefNamespace), mirrorPath
}

func BenchmarkR9MirrorRefsDigestWithUpstreamSymref(b *testing.B) {
	mm, _, _, _ := setupR9MirrorWithSymref(b)
	// Warm up once
	d, ok := mm.MirrorRefsDigest("demo", DefaultRefNamespace)
	if !ok || d == "" {
		b.Fatalf("expected non-empty digest, got ok=%v d=%q", ok, d)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, ok := mm.MirrorRefsDigest("demo", DefaultRefNamespace)
		if !ok || got != d {
			b.Fatalf("digest mismatch: ok=%v got=%q want=%q", ok, got, d)
		}
	}
}

func BenchmarkR9MirrorInspectCacheHit(b *testing.B) {
	mm, _, _, _ := setupR9MirrorWithSymref(b)
	ctx := context.Background()
	st, err := mm.InspectMirror(ctx, "demo")
	if err != nil || !st.Exists {
		b.Fatalf("InspectMirror failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := mm.InspectMirror(ctx, "demo")
		if err != nil || !got.Exists {
			b.Fatalf("InspectMirror failed: %v", err)
		}
	}
}

func BenchmarkR9MirrorDiffRefs(b *testing.B) {
	mm, toRef, fromRef, _ := setupR9MirrorWithSymref(b)
	ctx := context.Background()
	res, err := mm.DiffRefs(ctx, "demo", fromRef, toRef, 0)
	if err != nil || len(res.Files) == 0 {
		b.Fatalf("DiffRefs failed: err=%v files=%d", err, len(res.Files))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mm.DiffRefs(ctx, "demo", fromRef, toRef, 0); err != nil {
			b.Fatalf("DiffRefs failed: %v", err)
		}
	}
}

func BenchmarkR9ParseReceivePackCommands(b *testing.B) {
	oldSHA := strings.Repeat("a", 40)
	newSHA := strings.Repeat("b", 40)
	var payload bytes.Buffer
	for i := 0; i < 32; i++ {
		line := fmt.Sprintf("%s %s refs/nodes/n1/heads/branch-%02d", oldSHA, newSHA, i)
		if i == 0 {
			line += "\x00report-status side-band-64k atomic"
		}
		line += "\n"
		payload.WriteString(pktLine(line))
	}
	payload.WriteString("0000")
	rawBytes := payload.Bytes()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmds, _, err := parseReceivePackCommands(bytes.NewReader(rawBytes), maxReceivePackHeaderBytes)
		if err != nil || len(cmds) != 32 {
			b.Fatalf("parseReceivePackCommands failed: err=%v len=%d", err, len(cmds))
		}
	}
}

func BenchmarkR9ExtractConfirmedRefUpdates(b *testing.B) {
	oldSHA := strings.Repeat("a", 40)
	newSHA := strings.Repeat("b", 40)
	reqs := make([]RefUpdate, 32)
	var inner bytes.Buffer
	inner.WriteString(pktLine("unpack ok\n"))
	for i := 0; i < 32; i++ {
		ref := fmt.Sprintf("refs/nodes/n1/heads/branch-%02d", i)
		reqs[i] = RefUpdate{OldSHA: oldSHA, NewSHA: newSHA, Ref: ref}
		inner.WriteString(pktLine("ok " + ref + "\n"))
	}
	inner.WriteString("0000")
	var resp bytes.Buffer
	resp.WriteString(pktLine("\x01" + inner.String()))
	resp.WriteString("0000")
	rawResp := resp.Bytes()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		confirmed := extractConfirmedRefUpdates(reqs, rawResp)
		if len(confirmed) != 32 {
			b.Fatalf("expected 32 confirmed refs, got %d", len(confirmed))
		}
	}
}

func TestR9MirrorRefsDigestSymrefTrackingInvalidation(t *testing.T) {
	t.Parallel()
	mm, _, fromRef, mirrorPath := setupR9MirrorWithSymref(t)
	ctx := context.Background()

	d1, ok := mm.MirrorRefsDigest("demo", DefaultRefNamespace)
	if !ok || d1 == "" {
		t.Fatalf("expected non-empty digest, got ok=%v d=%q", ok, d1)
	}
	// Verify refsDigestCache was actually populated even though refs/upstream/HEAD is a symref.
	mm.refsDigestCacheMu.RLock()
	cacheLen := len(mm.refsDigestCache)
	mm.refsDigestCacheMu.RUnlock()
	if cacheLen == 0 {
		t.Fatalf("expected refsDigestCache to be populated for mirror with refs/upstream/HEAD symref")
	}

	// Updating a ref pointed to by refs/upstream/HEAD must invalidate the cached digest.
	fromSHA, err := runGit(ctx, mirrorPath, nil, nil, "rev-parse", fromRef)
	if err != nil {
		t.Fatalf("rev-parse %s: %v", fromRef, err)
	}
	fromSHA = strings.TrimSpace(fromSHA)
	if _, err := runGit(ctx, mirrorPath, nil, nil, "update-ref", "refs/upstream/heads/main", fromSHA); err != nil {
		t.Fatalf("update-ref main: %v", err)
	}
	d2, ok := mm.MirrorRefsDigest("demo", DefaultRefNamespace)
	if !ok || d2 == "" || d2 == d1 {
		t.Fatalf("expected digest to change after updating symref target branch: d1=%q d2=%q ok=%v", d1, d2, ok)
	}

	// Changing refs/upstream/HEAD symref itself to another branch must also invalidate the cached digest.
	if _, err := runGit(ctx, mirrorPath, nil, nil, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/feat-00"); err != nil {
		t.Fatalf("symbolic-ref HEAD: %v", err)
	}
	d3, ok := mm.MirrorRefsDigest("demo", DefaultRefNamespace)
	if !ok || d3 == "" || d3 == d2 {
		t.Fatalf("expected digest to change after retargeting symref: d2=%q d3=%q ok=%v", d2, d3, ok)
	}
}
