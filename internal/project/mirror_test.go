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
	"sync"
	"testing"
)

func testRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	tbIf(dir != "", func() { cmd.Dir = dir })
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test User", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test User", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	tbFailIf(t, err != nil, "git %v in %s failed: %v\n%s", args, dir, err, string(out))
	return strings.TrimSpace(string(out))
}
func initTestRepo(t *testing.T, initialFiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if !cloneProjectEmptyGitTemplate(t, dir) {
		testRunGit(t, dir, "init", "-b", "main")
	}
	for name, content := range initialFiles {
		full := filepath.Join(dir, name)
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.WriteFile(full, []byte(content), 0o644))
	}
	testRunGit(t, dir, "add", "-A")
	testRunGit(t, dir, "commit", "-m", "initial commit")
	return dir
}
func writeAndCommit(t *testing.T, dir, relPath, content, msg string) string {
	t.Helper()
	full := filepath.Join(dir, relPath)
	tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
	tbMust(t, os.WriteFile(full, []byte(content), 0o644))
	testRunGit(t, dir, "add", relPath)
	testRunGit(t, dir, "commit", "-m", msg)
	return testRunGit(t, dir, "rev-parse", "HEAD")
}
func startAuthenticatedUpstreamHTTPServer(t *testing.T, bareRepoPath, wantUser, wantPass string) *httptest.Server {
	t.Helper()
	mirrorsParent, repoBase := filepath.Dir(bareRepoPath), strings.TrimSuffix(filepath.Base(bareRepoPath), ".git")
	mgr := NewMirrorManager(mirrorsParent)
	inner := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != wantUser || p != wantPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="upstream"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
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
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	tbFailNowIf(t, tbDrop1(mgr.MirrorPath("../escape")) == nil, "expected traversal rejection")
	p := tbVal(mgr.EnsureMirror(ctx, "demo"))(t, "EnsureMirror: %v")
	tbFailNowIf(t, !mgr.MirrorExists("demo"), "MirrorExists returned false after EnsureMirror")
	if got := testRunGit(t, p, "config", "--get", "core.logAllRefUpdates"); got != "true" {
		t.Errorf("core.logAllRefUpdates = %q, want true", got)
	}
	if got := testRunGit(t, p, "config", "--get", "core.hooksPath"); got != "/dev/null" {
		t.Errorf("core.hooksPath = %q, want /dev/null", got)
	}
	if got := testRunGit(t, p, "config", "--get", "receive.denyNonFastForwards"); got != "false" {
		t.Errorf("receive.denyNonFastForwards = %q, want false", got)
	}
	tbMustf(t, mgr.DeleteMirror("demo"), "DeleteMirror: %v")
	tbFailNowIf(t, mgr.MirrorExists("demo"), "MirrorExists returned true after DeleteMirror")
}
func TestMirrorUpstreamCloneFetchAndCredentialNonLeakage(t *testing.T) {
	ctx, upRoot := context.Background(), t.TempDir()
	upBare := filepath.Join(upRoot, "github-repo.git")
	if !cloneProjectBareGitTemplate(t, upBare) {
		testRunGit(t, "", "init", "--bare", "-b", "main", upBare)
	}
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
	res := tbVal(mgr.CloneBareFromUpstream(ctx, "myproj", upURL, "TEST_UPSTREAM_PAT"))(t, "CloneBareFromUpstream: %v")
	tbFailIf(t, !res.Changed || res.BranchCount != 2 || res.TagCount != 1, "unexpected initial fetch result: %+v", res)
	tbErrIf(t, res.DefaultBranch != "main", "DefaultBranch = %q, want main", res.DefaultBranch)
	tbErrIf(t, res.RootCommit != rootSHA, "RootCommit = %q, want %q", res.RootCommit, rootSHA)
	mirrorPath, _ := mgr.MirrorPath("myproj")
	cfgRaw := tbVal(os.ReadFile(filepath.Join(mirrorPath, "config")))(t)
	tbFailIf(t, strings.Contains(string(cfgRaw), secretToken), "CRITICAL: plaintext token leaked into mirror git config:\n%s", string(cfgRaw))
	if pushURL := testRunGit(t, mirrorPath, "remote", "get-url", "--push", UpstreamRemoteName); pushURL != "no_push" {
		t.Errorf("upstream pushurl = %q, want no_push", pushURL)
	}
	heads := testRunGit(t, mirrorPath, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")
	tbErrIf(t, heads != "", "expected empty refs/heads and refs/tags in bare mirror, got:\n%s", heads)
	res2 := tbVal(mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT"))(t, "second FetchUpstream: %v")
	tbErrIf(t, res2.Changed, "expected Changed=false on unchanged upstream")
	testRunGit(t, seed, "checkout", "main")
	writeAndCommit(t, seed, "README.md", "updated upstream\n", "upstream update")
	testRunGit(t, seed, "push", "origin", "main")
	testRunGit(t, seed, "push", "origin", ":release")
	res3 := tbVal(mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT"))(t, "third FetchUpstream: %v")
	tbFailIf(t, !res3.Changed || res3.BranchCount != 1, "expected Changed=true and BranchCount=1 after prune, got %+v", res3)
	t.Setenv("TEST_UPSTREAM_PAT", "ghp_WrongSecretValueShouldBeRedacted")
	_, failErr := mgr.FetchUpstream(ctx, "myproj", "", "TEST_UPSTREAM_PAT")
	tbFailNowIf(t, failErr == nil, "expected auth failure with wrong token")
	tbFailIf(t, strings.Contains(failErr.Error(), "ghp_WrongSecretValueShouldBeRedacted"), "error message leaked secret token: %v", failErr)
}
func TestMirrorInspectLogDiffAndVerifyRootCommit(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "proj1")
	tbMust(t, err)
	baseRepo := initTestRepo(t, map[string]string{"app.go": "package app\nfunc V() int { return 1 }\n"})
	rootSHA := testRunGit(t, baseRepo, "rev-parse", "HEAD")
	testRunGit(t, baseRepo, "push", mirrorPath, "+refs/heads/main:refs/upstream/heads/main")
	nodeA := filepath.Join(t.TempDir(), "nodeA")
	testRunGit(t, "", "clone", baseRepo, nodeA)
	writeAndCommit(t, nodeA, "app.go", "package app\nfunc V() int { return 2 }\n", "node-a commit 1")
	writeAndCommit(t, nodeA, "a.txt", "from A\n", "node-a commit 2")
	testRunGit(t, nodeA, "checkout", "-b", "feat/a")
	writeAndCommit(t, nodeA, "feat.txt", "feature A\n", "feat commit")
	testRunGit(t, nodeA, "push", mirrorPath, "+refs/heads/*:refs/nodes/node-a/heads/*")
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", baseRepo, nodeB)
	writeAndCommit(t, nodeB, "b.txt", "from B\n", "node-b commit 1")
	testRunGit(t, nodeB, "push", mirrorPath, "+refs/heads/*:refs/nodes/node-b/heads/*")
	st, err := mgr.InspectMirror(ctx, "proj1")
	tbFailIf(t, err != nil, "InspectMirror: %v", err)
	tbFailIf(t, !st.Exists || st.RootCommit != rootSHA, "unexpected mirror status header: %+v", st)
	tbFailIf(t, st.Upstream == nil || len(st.Upstream.Branches) != 1, "expected 1 upstream branch, got %+v", st.Upstream)
	tbLazyF(t, len(st.Nodes) != 2, "expected 2 nodes, got %d", func() []any { return []any{len(st.Nodes)} })
	var mainComp *BranchComparison
	for i := range st.Comparisons {
		if st.Comparisons[i].Branch == "main" {
			mainComp = &st.Comparisons[i]
			break
		}
	}
	tbLazyF(t, mainComp == nil, "missing main comparison: %+v", func() []any { return []any{st.Comparisons} })
	tbErrIf(t, mainComp.BaselineName != "upstream", "main baseline = %q, want upstream", mainComp.BaselineName)
	tbErrIf(t, !mainComp.Diverged, "expected main comparison to detect pairwise divergence between node-a and node-b")
	commits, err := mgr.LogRef(ctx, "proj1", "refs/nodes/node-a/heads/main", 10)
	tbFailIf(t, err != nil, "LogRef: %v", err)
	tbFailIf(t, len(commits) != 3 || commits[0].Subject != "node-a commit 2", "unexpected commits: %+v", commits)
	tbFailNowIf(t, tbDrop1(mgr.LogRef(ctx, "proj1", "--all", 5)) == nil, "LogRef must reject option-like ref \"--all\"")
	diff, err := mgr.DiffRefs(ctx, "proj1", "refs/upstream/heads/main", "refs/nodes/node-a/heads/main", 0)
	tbFailIf(t, err != nil, "DiffRefs: %v", err)
	tbLazyF(t, len(diff.Files) != 2 || diff.Truncated, "unexpected diff files/truncated: files=%+v truncated=%v", func() []any { return []any{diff.Files, diff.Truncated} })
	tbLazyErrF(t, !strings.Contains(diff.Patch, "+from A"), "expected patch to contain +from A, got:\n%s", func() []any { return []any{diff.Patch} })
	truncDiff, err := mgr.DiffRefs(ctx, "proj1", "refs/upstream/heads/main", "refs/nodes/node-a/heads/main", 32)
	tbFailIf(t, err != nil, "DiffRefs truncated: %v", err)
	tbLazyErrF(t, !truncDiff.Truncated || len(truncDiff.Patch) > 32, "expected truncated diff <=32 bytes, got truncated=%v len=%d", func() []any { return []any{truncDiff.Truncated, len(truncDiff.Patch)} })
	tbMustf(t, mgr.VerifyRootCommit(ctx, "proj1", rootSHA), "VerifyRootCommit matching failed: %v")
	unrelated := initTestRepo(t, map[string]string{"other.txt": "unrelated\n"})
	otherRoot := testRunGit(t, unrelated, "rev-parse", "HEAD")
	if err := mgr.VerifyRootCommit(ctx, "proj1", otherRoot); !errors.Is(err, ErrRootCommitMismatch) {
		t.Fatalf("VerifyRootCommit unrelated = %v, want ErrRootCommitMismatch", err)
	}
}
func TestMirrorDiffNoExtDiffAndTimezoneSafeTimestamps(t *testing.T) {
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "tzproj")
	tbMust(t, err)
	marker := filepath.Join(t.TempDir(), "ext-diff-ran")
	testRunGit(t, mirrorPath, "config", "diff.external", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_EXTERNAL_DIFF", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'diff.external=sh -c \"touch "+marker+"\"'")
	baseRepo, nodeCST := initTestRepo(t, map[string]string{"a.txt": "v1\n"}), filepath.Join(t.TempDir(), "nodeCST")
	testRunGit(t, "", "clone", baseRepo, nodeCST)
	_ = os.WriteFile(filepath.Join(nodeCST, "a.txt"), []byte("cst\n"), 0o644)
	cmdCST := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "commit", "-am", "cst commit")
	cmdCST.Dir = nodeCST
	cmdCST.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@e.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@e.com", "GIT_AUTHOR_DATE=2026-12-03T10:00:00+08:00", "GIT_COMMITTER_DATE=2026-12-03T10:00:00+08:00")
	if out, err := cmdCST.CombinedOutput(); err != nil {
		t.Fatalf("cst commit: %v\n%s", err, string(out))
	}
	testRunGit(t, nodeCST, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-cst/heads/main")
	nodeUTC := filepath.Join(t.TempDir(), "nodeUTC")
	testRunGit(t, "", "clone", baseRepo, nodeUTC)
	_ = os.WriteFile(filepath.Join(nodeUTC, "a.txt"), []byte("utc\n"), 0o644)
	cmdUTC := exec.Command("git", "-c", "core.hooksPath="+os.DevNull, "commit", "-am", "utc commit")
	cmdUTC.Dir = nodeUTC
	cmdUTC.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@e.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@e.com", "GIT_AUTHOR_DATE=2026-12-03T05:00:00+00:00", "GIT_COMMITTER_DATE=2026-12-03T05:00:00+00:00")
	if out, err := cmdUTC.CombinedOutput(); err != nil {
		t.Fatalf("utc commit: %v\n%s", err, string(out))
	}
	testRunGit(t, nodeUTC, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-utc/heads/main")
	diff := tbVal(mgr.DiffRefs(ctx, "tzproj", "refs/nodes/node-cst/heads/main", "refs/nodes/node-utc/heads/main", 0))(t, "DiffRefs: %v")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: diff.external / GIT_EXTERNAL_DIFF executed during DiffRefs")
	}
	tbLazyErrF(t, !strings.Contains(diff.Patch, "+utc"), "unexpected diff patch:\n%s", func() []any { return []any{diff.Patch} })
	st := tbVal(mgr.InspectMirror(ctx, "tzproj"))(t, "InspectMirror: %v")
	tbErrIf(t, st.UpdatedAt != "2026-12-03T05:00:00Z", "UpdatedAt = %q, want 2026-12-03T05:00:00Z", st.UpdatedAt)
	tbLazyErrF(t, len(st.Comparisons) != 1 || st.Comparisons[0].BaselineName != "node-utc", "expected baseline node-utc (newer instant), got %+v", func() []any { return []any{st.Comparisons} })
}

func TestMirrorInspectCacheHitInvalidationAndCloneIsolation(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "cached-proj")
	tbMust(t, err)

	baseRepo := initTestRepo(t, map[string]string{"a.txt": "v1\n"})
	testRunGit(t, baseRepo, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-a/heads/main")

	// First inspect populates cache.
	st1 := tbVal(mgr.InspectMirror(ctx, "cached-proj"))(t, "first InspectMirror: %v")
	tbFailIf(t, !st1.Exists || len(st1.Nodes) != 1 || len(st1.Nodes[0].Branches) != 1, "unexpected st1: %+v", st1)
	origSHA := st1.Nodes[0].Branches[0].SHA

	mgr.inspectCacheMu.Lock()
	cacheLen := len(mgr.inspectCache)
	mgr.inspectCacheMu.Unlock()
	tbFailIf(t, cacheLen != 1, "expected 1 inspect cache entry, got %d", cacheLen)

	// Mutate returned struct to verify deep-clone isolation.
	st1.DefaultBranch = "mutated-branch"
	st1.Nodes[0].Branches[0].Name = "mutated-name"

	// Second inspect hits cache and must return unmutated values.
	st2 := tbVal(mgr.InspectMirror(ctx, "cached-proj"))(t, "second InspectMirror: %v")
	tbFailIf(t, st2.DefaultBranch == "mutated-branch" || st2.Nodes[0].Branches[0].Name != "main" || st2.Nodes[0].Branches[0].SHA != origSHA, "cache clone isolation violated: %+v", st2)

	// Concurrent inspections with caller mutation must be race-free.
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := mgr.InspectMirror(ctx, "cached-proj")
			if err != nil {
				t.Errorf("concurrent InspectMirror failed: %v", err)
				return
			}
			st.DefaultBranch = "caller-override"
			if len(st.Nodes) != 1 || st.Nodes[0].Branches[0].SHA != origSHA {
				t.Errorf("unexpected concurrent InspectMirror result: %+v", st)
			}
		}()
	}
	wg.Wait()

	// Push a new commit directly to the mirror -> fingerprint changes -> cache misses immediately.
	newSHA := writeAndCommit(t, baseRepo, "a.txt", "v2\n", "second commit")
	testRunGit(t, baseRepo, "push", mirrorPath, "+refs/heads/main:refs/nodes/node-a/heads/main")

	st3 := tbVal(mgr.InspectMirror(ctx, "cached-proj"))(t, "third InspectMirror after push: %v")
	tbFailIf(t, len(st3.Nodes) != 1 || st3.Nodes[0].Branches[0].SHA != newSHA, "expected updated SHA %s after push, got %+v", newSHA, st3)

	// DeleteMirror invalidates cache and InspectMirror reports Exists=false.
	tbMustf(t, mgr.DeleteMirror("cached-proj"), "DeleteMirror: %v")
	st4 := tbVal(mgr.InspectMirror(ctx, "cached-proj"))(t, "InspectMirror after delete: %v")
	tbFailIf(t, st4.Exists, "expected Exists=false after DeleteMirror, got %+v", st4)
}

func TestMirrorStatusSurfacesDivergedPeersAndWIPRefs(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "divwip")
	tbMust(t, err)

	baseRepo := initTestRepo(t, map[string]string{"AGENTS.md": "# Rules\nSync test.\n"})
	nodeA := filepath.Join(t.TempDir(), "nodeA")
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", baseRepo, nodeA)
	testRunGit(t, "", "clone", baseRepo, nodeB)

	writeAndCommit(t, nodeA, "a.txt", "a\n", "node-a commit")
	tbMust(t, os.WriteFile(filepath.Join(nodeA, "wip_a.go"), []byte("package wip\n"), 0o644))
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: mirrorPath, ShadowWIP: true, IncludeUntracked: true})))

	writeAndCommit(t, nodeB, "b.txt", "b\n", "node-b commit")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "node-b", RemoteURL: mirrorPath})))

	st := tbVal(mgr.InspectMirror(ctx, "divwip"))(t, "InspectMirror: %v")
	tbFailIf(t, st.WIPRefCount != 1, "WIPRefCount = %d, want 1", st.WIPRefCount)
	tbFailIf(t, len(st.DivergedBranches) != 1 || st.DivergedBranches[0] != "main", "DivergedBranches = %v, want [main]", st.DivergedBranches)
	tbFailIf(t, len(st.Comparisons) != 1, "Comparisons len = %d, want 1", len(st.Comparisons))
	comp := st.Comparisons[0]
	tbFailIf(t, !comp.Diverged, "expected main Diverged=true")
	tbFailIf(t, len(comp.DivergedPeers) != 2 || comp.DivergedPeers[0] != "node-a" || comp.DivergedPeers[1] != "node-b", "DivergedPeers = %v, want [node-a node-b]", comp.DivergedPeers)
	tbFailIf(t, len(comp.WIPPeers) != 1 || comp.WIPPeers[0] != "node-a", "WIPPeers = %v, want [node-a]", comp.WIPPeers)

	mirrorCtx := tbVal(mgr.CollectProjectContextFromMirror(ctx, "divwip", "", ContextOptions{ProjectID: "divwip", NodeID: "node-a"}))(t, "CollectProjectContextFromMirror: %v")
	tbFailIf(t, mirrorCtx.SyncRelation != RefRelationDiverged, "mirrorCtx.SyncRelation = %q, want %q", mirrorCtx.SyncRelation, RefRelationDiverged)
	tbFailIf(t, len(mirrorCtx.DivergedPeers) != 2 || len(mirrorCtx.WIPPeers) != 1 || mirrorCtx.WIPPeers[0] != "node-a", "mirrorCtx = %+v", mirrorCtx)
}
