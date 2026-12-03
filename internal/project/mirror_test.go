package project

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test User",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test User",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, initialFiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	testRunGit(t, dir, "init", "-b", "main")
	for name, content := range initialFiles {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testRunGit(t, dir, "add", "-A")
	testRunGit(t, dir, "commit", "-m", "initial commit")
	return dir
}

func writeAndCommit(t *testing.T, dir, relPath, content, msg string) string {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, dir, "add", relPath)
	testRunGit(t, dir, "commit", "-m", msg)
	return testRunGit(t, dir, "rev-parse", "HEAD")
}

// startAuthenticatedUpstreamHTTPServer simulates a private GitHub-like HTTP Git server
// requiring HTTP Basic auth (username + PAT) and serving a bare repository.
func startAuthenticatedUpstreamHTTPServer(t *testing.T, bareRepoPath, wantUser, wantPass string) *httptest.Server {
	t.Helper()
	mirrorsParent := filepath.Dir(bareRepoPath)
	repoBase := strings.TrimSuffix(filepath.Base(bareRepoPath), ".git")
	mgr := NewMirrorManager(mirrorsParent)
	inner := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="upstream"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// Route /<repoBase>.git/... directly to inner SmartHTTPHandler.
		if !strings.HasPrefix(r.URL.Path, "/"+repoBase+".git/") {
			http.NotFound(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMirrorManagerEnsureDeleteAndPathTraversal(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())

	if _, err := mgr.MirrorPath("../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}

	p, err := mgr.EnsureMirror(ctx, "demo")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	if !mgr.MirrorExists("demo") {
		t.Fatal("MirrorExists returned false after EnsureMirror")
	}

	if got := testRunGit(t, p, "config", "--get", "core.logAllRefUpdates"); got != "true" {
		t.Errorf("core.logAllRefUpdates = %q, want true", got)
	}
	if got := testRunGit(t, p, "config", "--get", "core.hooksPath"); got != "/dev/null" {
		t.Errorf("core.hooksPath = %q, want /dev/null", got)
	}
	if got := testRunGit(t, p, "config", "--get", "receive.denyNonFastForwards"); got != "false" {
		t.Errorf("receive.denyNonFastForwards = %q, want false", got)
	}

	if err := mgr.DeleteMirror("demo"); err != nil {
		t.Fatalf("DeleteMirror: %v", err)
	}
	if mgr.MirrorExists("demo") {
		t.Fatal("MirrorExists returned true after DeleteMirror")
	}
}

func TestMirrorUpstreamCloneFetchAndCredentialNonLeakage(t *testing.T) {
	ctx := context.Background()

	// Prepare an upstream bare repo simulating GitHub.
	upRoot := t.TempDir()
	upBare := filepath.Join(upRoot, "github-repo.git")
	testRunGit(t, "", "init", "--bare", "-b", "main", upBare)
	testRunGit(t, upBare, "config", "http.receivepack", "true")

	seed := initTestRepo(t, map[string]string{"README.md": "hello upstream\n"})
	rootSHA := testRunGit(t, seed, "rev-parse", "HEAD")
	testRunGit(t, seed, "remote", "add", "origin", upBare)
	testRunGit(t, seed, "push", "origin", "main")
	testRunGit(t, seed, "checkout", "-b", "release")
	writeAndCommit(t, seed, "version.txt", "1.0\n", "release v1")
	testRunGit(t, seed, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
	testRunGit(t, seed, "push", "origin", "release", "v1.0.0")

	const secretToken = "ghp_SuperSecretUpstreamToken98765"
	srv := startAuthenticatedUpstreamHTTPServer(t, upBare, "x-access-token", secretToken)
	upURL := srv.URL + "/github-repo.git"

	t.Setenv("TEST_UPSTREAM_PAT", secretToken)

	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	res, err := mgr.CloneBareFromUpstream(ctx, "myproj", upURL, "TEST_UPSTREAM_PAT")
	if err != nil {
		t.Fatalf("CloneBareFromUpstream: %v", err)
	}
	if !res.Changed || res.BranchCount != 2 || res.TagCount != 1 {
		t.Fatalf("unexpected initial fetch result: %+v", res)
	}
	if res.DefaultBranch != "main" {
		t.Errorf("DefaultBranch = %q, want main", res.DefaultBranch)
	}
	if res.RootCommit != rootSHA {
		t.Errorf("RootCommit = %q, want %q", res.RootCommit, rootSHA)
	}

	// Verify mirror config NEVER contains the plaintext token and blocks pushing to upstream.
	mirrorPath, _ := mgr.MirrorPath("myproj")
	cfgRaw, err := os.ReadFile(filepath.Join(mirrorPath, "config"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfgRaw), secretToken) {
		t.Fatalf("CRITICAL: plaintext token leaked into mirror git config:\n%s", string(cfgRaw))
	}
	if pushURL := testRunGit(t, mirrorPath, "remote", "get-url", "--push", UpstreamRemoteName); pushURL != "no_push" {
		t.Errorf("upstream pushurl = %q, want no_push", pushURL)
	}

	// Verify refs landed exclusively under refs/upstream/* (not refs/heads/* or refs/tags/*).
	heads := testRunGit(t, mirrorPath, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")
	if heads != "" {
		t.Errorf("expected empty refs/heads and refs/tags in bare mirror, got:\n%s", heads)
	}

	// Second fetch with no changes should report Changed=false.
	res2, err := mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT")
	if err != nil {
		t.Fatalf("second FetchUpstream: %v", err)
	}
	if res2.Changed {
		t.Errorf("expected Changed=false on unchanged upstream")
	}

	// Add a new commit on main and delete release branch upstream -> FetchUpstream should prune.
	testRunGit(t, seed, "checkout", "main")
	writeAndCommit(t, seed, "README.md", "updated upstream\n", "upstream update")
	testRunGit(t, seed, "push", "origin", "main")
	testRunGit(t, seed, "push", "origin", ":release")

	res3, err := mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT")
	if err != nil {
		t.Fatalf("third FetchUpstream: %v", err)
	}
	if !res3.Changed || res3.BranchCount != 1 {
		t.Fatalf("expected Changed=true and BranchCount=1 after prune, got %+v", res3)
	}

	// Verify failed auth does not leak the secret in error messages.
	t.Setenv("TEST_UPSTREAM_PAT", "ghp_WrongSecretValueShouldBeRedacted")
	_, failErr := mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT")
	if failErr == nil {
		t.Fatal("expected auth failure with wrong token")
	}
	if strings.Contains(failErr.Error(), "ghp_WrongSecretValueShouldBeRedacted") {
		t.Fatalf("error message leaked secret token: %v", failErr)
	}
}

func TestMirrorInspectLogDiffAndVerifyRootCommit(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "proj1")
	if err != nil {
		t.Fatal(err)
	}

	// Seed base commit into upstream and two nodes with diverged history on main.
	baseRepo := initTestRepo(t, map[string]string{"app.go": "package app\nfunc V() int { return 1 }\n"})
	rootSHA := testRunGit(t, baseRepo, "rev-parse", "HEAD")
	testRunGit(t, baseRepo, "push", mirrorPath, "+refs/heads/main:refs/upstream/heads/main")

	// Node A: 2 commits ahead of upstream on main + feat branch.
	nodeA := filepath.Join(t.TempDir(), "nodeA")
	testRunGit(t, "", "clone", baseRepo, nodeA)
	writeAndCommit(t, nodeA, "app.go", "package app\nfunc V() int { return 2 }\n", "node-a commit 1")
	writeAndCommit(t, nodeA, "a.txt", "from A\n", "node-a commit 2")
	testRunGit(t, nodeA, "checkout", "-b", "feat/a")
	writeAndCommit(t, nodeA, "feat.txt", "feature A\n", "feat commit")
	testRunGit(t, nodeA, "push", mirrorPath, "+refs/heads/*:refs/nodes/node-a/heads/*")

	// Node B: 1 independent commit ahead of upstream on main (diverges from Node A!).
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", baseRepo, nodeB)
	writeAndCommit(t, nodeB, "b.txt", "from B\n", "node-b commit 1")
	testRunGit(t, nodeB, "push", mirrorPath, "+refs/heads/*:refs/nodes/node-b/heads/*")

	// Inspect works completely offline from node working copies.
	st, err := mgr.InspectMirror(ctx, "proj1")
	if err != nil {
		t.Fatalf("InspectMirror: %v", err)
	}
	if !st.Exists || st.RootCommit != rootSHA {
		t.Fatalf("unexpected mirror status header: %+v", st)
	}
	if st.Upstream == nil || len(st.Upstream.Branches) != 1 {
		t.Fatalf("expected 1 upstream branch, got %+v", st.Upstream)
	}
	if len(st.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(st.Nodes))
	}

	var mainComp *BranchComparison
	for i := range st.Comparisons {
		if st.Comparisons[i].Branch == "main" {
			mainComp = &st.Comparisons[i]
			break
		}
	}
	if mainComp == nil {
		t.Fatalf("missing main comparison: %+v", st.Comparisons)
	}
	if mainComp.BaselineName != "upstream" {
		t.Errorf("main baseline = %q, want upstream", mainComp.BaselineName)
	}
	if !mainComp.Diverged {
		t.Errorf("expected main comparison to detect pairwise divergence between node-a and node-b")
	}

	// LogRef on node-a main.
	commits, err := mgr.LogRef(ctx, "proj1", "refs/nodes/node-a/heads/main", 10)
	if err != nil {
		t.Fatalf("LogRef: %v", err)
	}
	if len(commits) != 3 || commits[0].Subject != "node-a commit 2" {
		t.Fatalf("unexpected commits: %+v", commits)
	}
	if _, err := mgr.LogRef(ctx, "proj1", "--all", 5); err == nil {
		t.Fatal("LogRef must reject option-like ref \"--all\"")
	}

	// DiffRefs between upstream/main and node-a/main (full + truncated).
	diff, err := mgr.DiffRefs(ctx, "proj1", "refs/upstream/heads/main", "refs/nodes/node-a/heads/main", 0)
	if err != nil {
		t.Fatalf("DiffRefs: %v", err)
	}
	if len(diff.Files) != 2 || diff.Truncated {
		t.Fatalf("unexpected diff files/truncated: files=%+v truncated=%v", diff.Files, diff.Truncated)
	}
	if !strings.Contains(diff.Patch, "+from A") {
		t.Errorf("expected patch to contain +from A, got:\n%s", diff.Patch)
	}

	truncDiff, err := mgr.DiffRefs(ctx, "proj1", "refs/upstream/heads/main", "refs/nodes/node-a/heads/main", 32)
	if err != nil {
		t.Fatalf("DiffRefs truncated: %v", err)
	}
	if !truncDiff.Truncated || len(truncDiff.Patch) > 32 {
		t.Errorf("expected truncated diff <=32 bytes, got truncated=%v len=%d", truncDiff.Truncated, len(truncDiff.Patch))
	}

	// VerifyRootCommit accepts matching root and rejects unrelated repo root.
	if err := mgr.VerifyRootCommit(ctx, "proj1", rootSHA); err != nil {
		t.Fatalf("VerifyRootCommit matching failed: %v", err)
	}
	unrelated := initTestRepo(t, map[string]string{"other.txt": "unrelated\n"})
	otherRoot := testRunGit(t, unrelated, "rev-parse", "HEAD")
	if err := mgr.VerifyRootCommit(ctx, "proj1", otherRoot); !errors.Is(err, ErrRootCommitMismatch) {
		t.Fatalf("VerifyRootCommit unrelated = %v, want ErrRootCommitMismatch", err)
	}
}

func TestMirrorDiffNoExtDiffAndTimezoneSafeTimestamps(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "tzproj")
	if err != nil {
		t.Fatal(err)
	}

	// Plant malicious diff.external in mirror config AND GIT_EXTERNAL_DIFF in env.
	marker := filepath.Join(t.TempDir(), "ext-diff-ran")
	testRunGit(t, mirrorPath, "config", "diff.external", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_EXTERNAL_DIFF", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'diff.external=sh -c \"touch "+marker+"\"'")

	baseRepo := initTestRepo(t, map[string]string{"a.txt": "v1\n"})

	// Create two diverged node commits with different timezones where string comparison
	// would pick the wrong winner:
	// - node-cst: 2026-12-03T10:00:00+08:00 (= 02:00:00Z, EARLIER!)
	// - node-utc: 2026-12-03T05:00:00+00:00 (= 05:00:00Z, NEWER by 3h!)
	nodeCST := filepath.Join(t.TempDir(), "nodeCST")
	testRunGit(t, "", "clone", baseRepo, nodeCST)
	_ = os.WriteFile(filepath.Join(nodeCST, "a.txt"), []byte("cst\n"), 0o644)
	cmdCST := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "commit", "-am", "cst commit")
	cmdCST.Dir = nodeCST
	cmdCST.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@e.com",
		"GIT_AUTHOR_DATE=2026-12-03T10:00:00+08:00",
		"GIT_COMMITTER_DATE=2026-12-03T10:00:00+08:00",
	)
	if out, err := cmdCST.CombinedOutput(); err != nil {
		t.Fatalf("cst commit: %v\n%s", err, string(out))
	}
	testRunGit(t, nodeCST, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-cst/heads/main")

	nodeUTC := filepath.Join(t.TempDir(), "nodeUTC")
	testRunGit(t, "", "clone", baseRepo, nodeUTC)
	_ = os.WriteFile(filepath.Join(nodeUTC, "a.txt"), []byte("utc\n"), 0o644)
	cmdUTC := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "commit", "-am", "utc commit")
	cmdUTC.Dir = nodeUTC
	cmdUTC.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@e.com",
		"GIT_AUTHOR_DATE=2026-12-03T05:00:00+00:00",
		"GIT_COMMITTER_DATE=2026-12-03T05:00:00+00:00",
	)
	if out, err := cmdUTC.CombinedOutput(); err != nil {
		t.Fatalf("utc commit: %v\n%s", err, string(out))
	}
	testRunGit(t, nodeUTC, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-utc/heads/main")

	// DiffRefs must NOT trigger diff.external or GIT_EXTERNAL_DIFF.
	diff, err := mgr.DiffRefs(ctx, "tzproj", "refs/nodes/node-cst/heads/main", "refs/nodes/node-utc/heads/main", 0)
	if err != nil {
		t.Fatalf("DiffRefs: %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: diff.external / GIT_EXTERNAL_DIFF executed during DiffRefs")
	}
	if !strings.Contains(diff.Patch, "+utc") {
		t.Errorf("unexpected diff patch:\n%s", diff.Patch)
	}

	// InspectMirror must pick node-utc (05:00Z) over node-cst (10:00+08:00 = 02:00Z) as newest baseline.
	st, err := mgr.InspectMirror(ctx, "tzproj")
	if err != nil {
		t.Fatalf("InspectMirror: %v", err)
	}
	if st.UpdatedAt != "2026-12-03T05:00:00Z" {
		t.Errorf("UpdatedAt = %q, want 2026-12-03T05:00:00Z", st.UpdatedAt)
	}
	if len(st.Comparisons) != 1 || st.Comparisons[0].BaselineName != "node-utc" {
		t.Errorf("expected baseline node-utc (newer instant), got %+v", st.Comparisons)
	}
}
