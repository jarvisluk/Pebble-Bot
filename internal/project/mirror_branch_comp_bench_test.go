package project

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupBranchCompRepo(tb testing.TB, numBranches int) (string, []NodeMirrorState) {
	tb.Helper()
	dir := tb.TempDir()
	run := func(args ...string) string {
		tb.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Bench",
			"GIT_AUTHOR_EMAIL=bench@example.com",
			"GIT_COMMITTER_NAME=Bench",
			"GIT_COMMITTER_EMAIL=bench@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			tb.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	run("add", "base.txt")
	run("commit", "-m", "base")
	baseSHA := run("rev-parse", "HEAD")

	nodeA := NodeMirrorState{NodeID: "macbook", Branches: make([]RefInfo, 0, numBranches)}
	nodeB := NodeMirrorState{NodeID: "predator", Branches: make([]RefInfo, 0, numBranches)}
	nodeC := NodeMirrorState{NodeID: "mini", Branches: make([]RefInfo, 0, numBranches)}

	for i := 0; i < numBranches; i++ {
		bName := fmt.Sprintf("feat/branch-%03d", i)
		run("checkout", "-q", "-B", bName+"-a", baseSHA)
		f := filepath.Join(dir, fmt.Sprintf("a-%03d.txt", i))
		_ = os.WriteFile(f, []byte("a\n"), 0o644)
		run("add", ".")
		run("commit", "-q", "-m", fmt.Sprintf("a %d", i))
		shaA := run("rev-parse", "HEAD")

		var shaB, shaC string
		if i%3 == 0 {
			// Linear chain: A -> B -> C
			_ = os.WriteFile(f, []byte("b\n"), 0o644)
			run("add", ".")
			run("commit", "-q", "-m", fmt.Sprintf("b %d", i))
			shaB = run("rev-parse", "HEAD")
			_ = os.WriteFile(f, []byte("c\n"), 0o644)
			run("add", ".")
			run("commit", "-q", "-m", fmt.Sprintf("c %d", i))
			shaC = run("rev-parse", "HEAD")
		} else {
			// Diverged tips: B and C branch off baseSHA
			run("checkout", "-q", "-B", bName+"-b", baseSHA)
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("b-%03d.txt", i)), []byte("b\n"), 0o644)
			run("add", ".")
			run("commit", "-q", "-m", fmt.Sprintf("b %d", i))
			shaB = run("rev-parse", "HEAD")
			shaC = baseSHA
		}
		nodeA.Branches = append(nodeA.Branches, RefInfo{
			Name: bName, FullRef: "refs/nodes/macbook/heads/" + bName, SHA: shaA, ShortSHA: shaA[:7],
			CommittedAt: "2026-12-20T10:00:00Z",
		})
		nodeB.Branches = append(nodeB.Branches, RefInfo{
			Name: bName, FullRef: "refs/nodes/predator/heads/" + bName, SHA: shaB, ShortSHA: shaB[:7],
			CommittedAt: "2026-12-20T10:01:00Z",
		})
		nodeC.Branches = append(nodeC.Branches, RefInfo{
			Name: bName, FullRef: "refs/nodes/mini/heads/" + bName, SHA: shaC, ShortSHA: shaC[:7],
			CommittedAt: "2026-12-20T10:02:00Z",
		})
	}
	return dir, []NodeMirrorState{nodeA, nodeB, nodeC}
}

func TestComputeBranchComparisonsBaselineCorrectness(t *testing.T) {
	dir, nodes := setupBranchCompRepo(t, 9)
	revListCountCacheMu.Lock()
	clear(revListCountCache)
	revListCountCacheMu.Unlock()

	comps := computeBranchComparisons(context.Background(), dir, nil, nodes)
	if len(comps) != 9 {
		t.Fatalf("expected 9 branch comparisons, got %d", len(comps))
	}
	for i, c := range comps {
		wantBranch := fmt.Sprintf("feat/branch-%03d", i)
		if c.Branch != wantBranch {
			t.Fatalf("index %d: got branch %q, want %q", i, c.Branch, wantBranch)
		}
		if i%3 == 0 {
			if c.Diverged {
				t.Fatalf("branch %s should be linear (not diverged), got diverged=%v peers=%v", c.Branch, c.Diverged, c.DivergedPeers)
			}
			if c.BaselineName != "mini" {
				t.Fatalf("branch %s baseline = %q, want mini", c.Branch, c.BaselineName)
			}
		} else {
			if !c.Diverged {
				t.Fatalf("branch %s should be diverged", c.Branch)
			}
		}
	}
}

func BenchmarkComputeBranchComparisons_Cold(b *testing.B) {
	dir, nodes := setupBranchCompRepo(b, 60)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		revListCountCacheMu.Lock()
		clear(revListCountCache)
		revListCountCacheMu.Unlock()
		comps := computeBranchComparisons(ctx, dir, nil, nodes)
		if len(comps) != 60 {
			b.Fatalf("expected 60 comparisons, got %d", len(comps))
		}
	}
}

func BenchmarkComputeBranchComparisons_Warm(b *testing.B) {
	dir, nodes := setupBranchCompRepo(b, 60)
	ctx := context.Background()
	_ = computeBranchComparisons(ctx, dir, nil, nodes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		comps := computeBranchComparisons(ctx, dir, nil, nodes)
		if len(comps) != 60 {
			b.Fatalf("expected 60 comparisons, got %d", len(comps))
		}
	}
}
