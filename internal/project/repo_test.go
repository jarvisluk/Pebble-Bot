package project

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeRepoAndDigestAndBusyLocks(t *testing.T) {
	t.Parallel()
	ctx, plain := context.Background(), t.TempDir()
	probe, err := ProbeRepo(ctx, plain)
	tbFailIf(t, err != nil || probe.IsGit, "ProbeRepo(non-git) = (%+v, %v), want IsGit=false", probe, err)
	if _, err := ComputeRefsDigest(ctx, plain); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("ComputeRefsDigest(non-git) = %v, want ErrNotGitRepo", err)
	}
	unborn := t.TempDir()
	if !cloneProjectEmptyGitTemplate(t, unborn) {
		testRunGit(t, unborn, "init", "-b", "main")
	}
	if d, err := ComputeRefsDigest(ctx, unborn); err != nil || d != "" {
		t.Fatalf("ComputeRefsDigest(unborn) = (%q, %v), want empty", d, err)
	}
	repo := initTestRepo(t, map[string]string{"hello.txt": "world\n"})
	rootSHA := testRunGit(t, repo, "rev-parse", "HEAD")
	testRunGit(t, repo, "remote", "add", "origin", "git@github.com:ExampleOrg/DemoRepo.git")
	probe, err = ProbeRepo(ctx, repo)
	tbFailIf(t, err != nil, "ProbeRepo: %v", err)
	tbFailIf(t, !probe.IsGit || probe.RootCommit != rootSHA || probe.CurrentBranch != "main" || probe.Dirty || probe.BusyOp != "", "unexpected probe: %+v", probe)
	tbErrIf(t, probe.CanonicalOrigin != "github.com/exampleorg/demorepo", "CanonicalOrigin = %q", probe.CanonicalOrigin)
	d1, err := ComputeRefsDigest(ctx, repo)
	tbFailIf(t, err != nil || d1 == "", "ComputeRefsDigest: (%q, %v)", d1, err)
	writeAndCommit(t, repo, "hello.txt", "world2\n", "second")
	d2, err := ComputeRefsDigest(ctx, repo)
	tbFailIf(t, err != nil || d2 == "" || d2 == d1, "expected digest change after commit: d1=%q d2=%q err=%v", d1, d2, err)
	tbMustf(t, EnsureSyncRemote(ctx, repo, DefaultRemoteName, "http://127.0.0.1:3789/api/git/demo.git"), "EnsureSyncRemote: %v")
	tbGotEq(t, testRunGit(t, repo, "remote", "get-url", "origin"), "git@github.com:ExampleOrg/DemoRepo.git", "origin was modified: %q")
	tbFailNowIf(t, EnsureSyncRemote(ctx, repo, "origin", "http://127.0.0.1:3789/api/git/demo.git") == nil, "EnsureSyncRemote must refuse remoteName=origin")
	lockPath := filepath.Join(repo, ".git", "index.lock")
	tbMust(t, os.WriteFile(lockPath, []byte("lock"), 0o600))
	if busy, op := IsRepoBusy(repo); !busy || op != "index_lock" {
		t.Fatalf("IsRepoBusy(index.lock) = (%v, %q), want (true, index_lock)", busy, op)
	}
	pushRes, err := PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "node-1"})
	tbFailIf(t, err != nil || !pushRes.Deferred || pushRes.BusyOp != "index_lock", "PushNodeRefs while locked = (%+v, %v), want Deferred index_lock", pushRes, err)
	fetchRes, err := FetchNodeRefs(ctx, FetchOptions{Dir: repo, SelfNodeID: "node-1"})
	tbFailIf(t, err != nil || !fetchRes.Deferred || fetchRes.BusyOp != "index_lock", "FetchNodeRefs while locked = (%+v, %v), want Deferred index_lock", fetchRes, err)
	_ = os.Remove(lockPath)
	rebaseDir := filepath.Join(repo, ".git", "rebase-merge")
	_ = os.MkdirAll(rebaseDir, 0o755)
	if busy, op := IsRepoBusy(repo); !busy || op != "rebase" {
		t.Fatalf("IsRepoBusy(rebase-merge) = (%v, %q), want (true, rebase)", busy, op)
	}
	_ = os.RemoveAll(rebaseDir)
}
func TestExternalBareRelayAmendForcePushAndCustomNamespace(t *testing.T) {
	t.Parallel()
	ctx, extBare := context.Background(), filepath.Join(t.TempDir(), "ext-relay.git")
	if !cloneProjectBareGitTemplate(t, extBare) {
		testRunGit(t, "", "init", "--bare", extBare)
	}
	nodeA, nodeB := initTestRepo(t, map[string]string{"file.txt": "v1\n"}), filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)
	const customNS = "refs/heads/pebble"
	writeAndCommit(t, nodeA, "file.txt", "v2\n", "commit 2")
	testRunGit(t, nodeA, "tag", "v0.1")
	testRunGit(t, nodeA, "checkout", "-b", "temp-branch")
	writeAndCommit(t, nodeA, "tmp.txt", "tmp\n", "temp commit")
	testRunGit(t, nodeA, "checkout", "main")
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "mac", RemoteURL: extBare, RefNamespace: customNS})), "nodeA initial external push failed: %v")
	tbMust(t, os.WriteFile(filepath.Join(nodeA, "file.txt"), []byte("v2-amended\n"), 0o644))
	testRunGit(t, nodeA, "add", "file.txt")
	testRunGit(t, nodeA, "commit", "--amend", "-m", "commit 2 amended")
	amendedSHA := testRunGit(t, nodeA, "rev-parse", "HEAD")
	testRunGit(t, nodeA, "branch", "-D", "temp-branch")
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "mac", RemoteURL: extBare, RefNamespace: customNS})), "nodeA amend force-push failed: %v")
	if got := testRunGit(t, extBare, "rev-parse", customNS+"/mac/heads/main"); got != amendedSHA {
		t.Fatalf("relay main = %q, want amended %q", got, amendedSHA)
	}
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, extBare, "show-ref", "--verify", customNS+"/mac/heads/temp-branch")) == nil, "deleted branch temp-branch was not pruned on relay")
	writeAndCommit(t, nodeB, "b.txt", "from-linux\n", "linux commit")
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "linux", RemoteURL: extBare, RefNamespace: customNS})), "nodeB push failed: %v")
	fetchRes, err := FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "linux", RemoteURL: extBare, RefNamespace: customNS})
	tbFailIf(t, err != nil || !fetchRes.Fetched, "nodeB fetch failed: (%+v, %v)", fetchRes, err)
	if got := testRunGit(t, nodeB, "rev-parse", "refs/remotes/pebble/mac/heads/main"); got != amendedSHA {
		t.Errorf("nodeB fetched mac/main = %q, want %q", got, amendedSHA)
	}
	if _, err := runGitReadOnly(ctx, nodeB, "show-ref", "--verify", "refs/remotes/pebble/mac/tags/v0.1"); err != nil {
		t.Errorf("nodeB missing mac/tags/v0.1: %v", err)
	}
	selfRefs := testRunGit(t, nodeB, "for-each-ref", "--format=%(refname)", "refs/remotes/pebble/linux")
	tbErrIf(t, selfRefs != "", "nodeB must skip self refs, but found:\n%s", selfRefs)
}
func TestShadowWIPExcludesSensitiveAndUntrackedFiles(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	repo := initTestRepo(t, map[string]string{"app.go": "package app\n// clean\n", ".env": "PLACEHOLDER=1\n", "config/bots.json": "{}\n", "opencode.json": "{}\n"})
	_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n// dirty wip edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".env"), []byte("API_KEY=super-secret-env\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "config/bots.json"), []byte(`{"apiToken":"secret-bot-tok"}`), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "opencode.json"), []byte(`{"key":"secret-oc"}`), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "untracked_notes.txt"), []byte("never snapshot untracked\n"), 0o644)
	pushRes := tbVal(PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true}))(t, "PushNodeRefs(ShadowWIP): %v")
	tbFailIf(t, !pushRes.Pushed || pushRes.WIPRef != "refs/pebble/wip/main" || pushRes.WIPSkipped != 3, "unexpected ShadowWIP PushResult: %+v", pushRes)
	wipRef := "refs/nodes/laptop/wip/main"
	wipApp := testRunGit(t, bare, "show", wipRef+":app.go")
	tbErrIf(t, !strings.Contains(wipApp, "dirty wip edit"), "WIP app.go missing dirty edit: %q", wipApp)
	wipEnv := testRunGit(t, bare, "show", wipRef+":.env")
	tbFailIf(t, strings.Contains(wipEnv, "super-secret-env"), "CRITICAL: dirty .env secret leaked into Shadow WIP: %q", wipEnv)
	wipBots := testRunGit(t, bare, "show", wipRef+":config/bots.json")
	tbFailIf(t, strings.Contains(wipBots, "secret-bot-tok"), "CRITICAL: dirty config/bots.json leaked into Shadow WIP: %q", wipBots)
	wipOC := testRunGit(t, bare, "show", wipRef+":opencode.json")
	tbFailIf(t, strings.Contains(wipOC, "secret-oc"), "CRITICAL: dirty opencode.json leaked into Shadow WIP: %q", wipOC)
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, bare, "cat-file", "-e", wipRef+":untracked_notes.txt")) == nil, "untracked file must never appear in Shadow WIP")
	realStaged := testRunGit(t, repo, "diff", "--cached", "--name-only")
	tbErrIf(t, realStaged != "", "real git index was mutated: %q", realStaged)
	diskEnv, _ := os.ReadFile(filepath.Join(repo, ".env"))
	tbErrNowIf(t, !strings.Contains(string(diskEnv), "super-secret-env"), "working tree .env was altered")
	testRunGit(t, repo, "checkout", "--", "app.go", ".env", "config/bots.json", "opencode.json")
	pushRes2 := tbVal(PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true}))(t, "second PushNodeRefs(ShadowWIP): %v")
	tbErrIf(t, pushRes2.WIPRef != "", "expected empty WIPRef after clean tree, got %q", pushRes2.WIPRef)
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, bare, "show-ref", "--verify", wipRef)) == nil, "stale WIP ref was not pruned from mirror after working tree became clean")
}
func TestAutoFastForwardLevels0_1_2AndDivergenceSafety(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	nodeA := initTestRepo(t, map[string]string{"a.txt": "base\n"})
	baseSHA := testRunGit(t, nodeA, "rev-parse", "HEAD")
	testRunGit(t, nodeA, "branch", "dev")
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)
	testRunGit(t, nodeB, "branch", "dev", baseSHA)
	mainNewSHA := writeAndCommit(t, nodeA, "a.txt", "main-v2\n", "main v2")
	testRunGit(t, nodeA, "checkout", "dev")
	devNewSHA := writeAndCommit(t, nodeA, "dev.txt", "dev-v2\n", "dev v2")
	testRunGit(t, nodeA, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare})))
	res0, err := FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFOff})
	tbFailIf(t, err != nil || len(res0.FastForwarded) != 0, "Level 0 unexpected: (%+v, %v)", res0, err)
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 0 moved main to %s", got)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/dev"); got != baseSHA {
		t.Fatalf("Level 0 moved dev to %s", got)
	}
	if res1 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFNonCurrent}))(t, "Level 1 failed: %v"); len(res1.FastForwarded) != 1 || res1.FastForwarded[0].Branch != "dev" || res1.FastForwarded[0].ToSHA != devNewSHA {
		t.Fatalf("Level 1 FastForwarded = %+v, want dev->%s", res1.FastForwarded, devNewSHA)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 1 must not move current branch main; got %s", got)
	}
	_ = os.WriteFile(filepath.Join(nodeB, "a.txt"), []byte("uncommitted local edit\n"), 0o644)
	if res2Dirty := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "Level 2 dirty failed: %v"); len(res2Dirty.FastForwarded) != 0 {
		t.Fatalf("Level 2 dirty must not FF: %+v", res2Dirty.FastForwarded)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 2 dirty moved main to %s", got)
	}
	testRunGit(t, nodeB, "checkout", "--", "a.txt")
	if res2Clean := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "Level 2 clean failed: %v"); len(res2Clean.FastForwarded) != 1 || res2Clean.FastForwarded[0].Branch != "main" || res2Clean.FastForwarded[0].ToSHA != mainNewSHA {
		t.Fatalf("Level 2 clean FastForwarded = %+v, want main->%s", res2Clean.FastForwarded, mainNewSHA)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "HEAD"); got != mainNewSHA {
		t.Fatalf("Level 2 clean HEAD = %s, want %s", got, mainNewSHA)
	}
	nodeC := filepath.Join(t.TempDir(), "nodeC")
	testRunGit(t, "", "clone", nodeA, nodeC)
	writeAndCommit(t, nodeA, "a.txt", "diverge-A\n", "diverge A")
	writeAndCommit(t, nodeC, "c.txt", "diverge-C\n", "diverge C")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare})))
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeC, NodeID: "node-c", RemoteURL: bare})))
	if resDiv := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "diverged fetch failed: %v"); len(resDiv.FastForwarded) != 0 {
		t.Fatalf("must not fast-forward when peers diverged: %+v", resDiv.FastForwarded)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "HEAD"); got != mainNewSHA {
		t.Fatalf("HEAD moved despite divergence: %s", got)
	}
}
func TestCheckoutProjectDualRemoteAndFallback(t *testing.T) {
	t.Parallel()
	ctx, upBare := context.Background(), filepath.Join(t.TempDir(), "upstream.git")
	if !cloneProjectBareGitTemplate(t, upBare) {
		testRunGit(t, "", "init", "--bare", "-b", "main", upBare)
	}
	seed := initTestRepo(t, map[string]string{"readme.md": "upstream v1\n"})
	rootSHA := testRunGit(t, seed, "rev-parse", "HEAD")
	testRunGit(t, seed, "remote", "add", "origin", upBare)
	testRunGit(t, seed, "push", "origin", "main")
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	tbMustf(t, tbDrop1(mgr.CloneBareFromUpstream(ctx, "dual", upBare, "")), "CloneBareFromUpstream: %v")
	const bearer = "tok-checkout-node"
	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors: mgr, PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (SmartHTTPAuth, error) {
			if r.Header.Get("Authorization") != "Bearer "+bearer {
				return SmartHTTPAuth{}, newError(ErrCodeWriteForbidden, "bad token", ErrWriteForbidden)
			}
			return SmartHTTPAuth{AuthorizedNodeID: "", AllowWrite: true}, nil
		},
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	relayURL := srv.URL + "/api/git/dual.git"
	testRunGit(t, seed, "checkout", "-b", "feat/sync")
	featSHA := writeAndCommit(t, seed, "feat.go", "package feat\n", "feature work on mac")
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: seed, NodeID: "mac", RemoteURL: relayURL, BearerToken: bearer})), "seed push to relay: %v")
	target1 := filepath.Join(t.TempDir(), "co-dual")
	res1 := tbVal(CheckoutProject(ctx, CheckoutOptions{TargetDir: target1, UpstreamURL: upBare, RelayURL: relayURL, SelfNodeID: "linux", BearerToken: bearer, FromRef: "refs/nodes/mac/heads/feat/sync", ExpectedRoot: rootSHA}))(t, "CheckoutProject(dual): %v")
	tbFailIf(t, res1.ClonedFrom != "upstream" || res1.HeadSHA != featSHA || res1.CurrentBranch != "feat/sync", "unexpected CheckoutResult(dual): %+v", res1)
	if origin := testRunGit(t, target1, "remote", "get-url", "origin"); origin != upBare {
		t.Errorf("origin = %q, want %q", origin, upBare)
	}
	if pebble := testRunGit(t, target1, "remote", "get-url", "pebble"); pebble != relayURL {
		t.Errorf("pebble = %q, want %q", pebble, relayURL)
	}
	cfg1, _ := os.ReadFile(filepath.Join(target1, ".git", "config"))
	tbFailIf(t, strings.Contains(string(cfg1), bearer), "bearer token leaked into checked-out .git/config")
	allowUpFalse, target2 := false, filepath.Join(t.TempDir(), "co-fallback")
	res2 := tbVal(CheckoutProject(ctx, CheckoutOptions{TargetDir: target2, UpstreamURL: "https://github.com/offline/repo.git", AllowUpstream: &allowUpFalse, RelayURL: relayURL, SelfNodeID: "linux", BearerToken: bearer, ExpectedRoot: rootSHA}))(t, "CheckoutProject(fallback): %v")
	tbFailIf(t, res2.ClonedFrom != "relay" || res2.CurrentBranch != "main" || res2.RootCommit != rootSHA, "unexpected CheckoutResult(fallback): %+v", res2)
	if origin := testRunGit(t, target2, "config", "--get", "remote.origin.url"); origin != "https://github.com/offline/repo.git" {
		t.Errorf("fallback origin = %q, want preserved upstream URL", origin)
	}
	if pebble := testRunGit(t, target2, "config", "--get", "remote.pebble.url"); pebble != relayURL {
		t.Errorf("fallback pebble = %q, want %q", pebble, relayURL)
	}
	target3 := filepath.Join(t.TempDir(), "co-badroot")
	_, badErr := CheckoutProject(ctx, CheckoutOptions{TargetDir: target3, RelayURL: relayURL, BearerToken: bearer, ExpectedRoot: strings.Repeat("a", 40)})
	tbFailIf(t, !errors.Is(badErr, ErrRootCommitMismatch), "expected ErrRootCommitMismatch, got %v", badErr)
	if _, statErr := os.Stat(target3); !os.IsNotExist(statErr) {
		t.Errorf("failed checkout did not clean up %s", target3)
	}
	target4, unreachableUpstream := filepath.Join(t.TempDir(), "co-unreachable-upstream"), filepath.Join(t.TempDir(), "does-not-exist-upstream.git")
	res4 := tbVal(CheckoutProject(ctx, CheckoutOptions{TargetDir: target4, UpstreamURL: unreachableUpstream, RelayURL: relayURL, SelfNodeID: "linux", BearerToken: bearer, ExpectedRoot: rootSHA}))(t, "CheckoutProject(unreachable upstream fallback): %v")
	tbFailIf(t, res4.ClonedFrom != "relay" || res4.RootCommit != rootSHA, "unexpected fallback result: %+v", res4)
	if origin := testRunGit(t, target4, "config", "--get", "remote.origin.url"); origin != unreachableUpstream {
		t.Errorf("origin = %q, want %q", origin, unreachableUpstream)
	}
}
func TestProbeRepoAndBusyOnLinkedWorktree(t *testing.T) {
	t.Parallel()
	ctx, mainRepo, wtDir := context.Background(), initTestRepo(t, map[string]string{"x.txt": "1\n"}), filepath.Join(t.TempDir(), "wt-feature")
	testRunGit(t, mainRepo, "worktree", "add", "-b", "wt-branch", wtDir)
	probe := tbVal(ProbeRepo(ctx, wtDir))(t, "ProbeRepo(worktree): %v")
	tbFailIf(t, !probe.IsGit || probe.CurrentBranch != "wt-branch" || probe.GitDir == probe.CommonDir, "unexpected linked worktree probe: %+v", probe)
	lockFile := filepath.Join(probe.GitDir, "index.lock")
	tbMust(t, os.WriteFile(lockFile, []byte("locked"), 0o600))
	if busy, op := IsRepoBusy(wtDir); !busy || op != "index_lock" {
		t.Fatalf("IsRepoBusy(worktree) = (%v, %q), want (true, index_lock)", busy, op)
	}
	_ = os.Remove(lockFile)
}
func TestSecurityHardeningFSMonitorShadowWIPSubdirAndDFSwitch(t *testing.T) {
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	repo, marker := initTestRepo(t, map[string]string{"sub/work.go": "package sub\n// v1\n", ".env": "SAFE=1\n", "dir[1]/.env": "SAFE=2\n"}), filepath.Join(t.TempDir(), "fsmonitor-ran")
	testRunGit(t, repo, "config", "core.fsmonitor", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor=sh -c \"touch "+marker+"\"'")
	tbMustf(t, tbDrop1(ProbeRepo(ctx, repo)), "ProbeRepo: %v")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: core.fsmonitor executed during ProbeRepo")
	}
	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// dirty\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".env"), []byte("LEAK=root-env-secret\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "dir[1]/.env"), []byte("LEAK=glob-env-secret\n"), 0o600)
	subDir := filepath.Join(repo, "sub")
	pushRes := tbVal(PushNodeRefs(ctx, PushOptions{Dir: subDir, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true}))(t, "PushNodeRefs from subdir: %v")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: core.fsmonitor executed during PushNodeRefs")
	}
	tbFailIf(t, pushRes.WIPSkipped != 2, "WIPSkipped = %d, want 2", pushRes.WIPSkipped)
	wipRootEnv := testRunGit(t, bare, "show", "refs/nodes/laptop/wip/main:.env")
	tbFailIf(t, strings.Contains(wipRootEnv, "root-env-secret"), "CRITICAL: root .env leaked when ShadowWIP ran from subdir: %q", wipRootEnv)
	wipGlobEnv := testRunGit(t, bare, "show", "refs/nodes/laptop/wip/main:dir[1]/.env")
	tbFailIf(t, strings.Contains(wipGlobEnv, "glob-env-secret"), "CRITICAL: glob-path sensitive file leaked into ShadowWIP: %q", wipGlobEnv)
	testRunGit(t, repo, "checkout", "--", ".env", "dir[1]/.env", "sub/work.go")
	testRunGit(t, repo, "checkout", "-b", "feat")
	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// feat wip\n"), 0o644)
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true})), "ShadowWIP on feat: %v")
	testRunGit(t, repo, "checkout", "--", "sub/work.go")
	testRunGit(t, repo, "checkout", "main")
	testRunGit(t, repo, "branch", "-D", "feat")
	testRunGit(t, repo, "checkout", "-b", "feat/sub")
	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// feat/sub wip\n"), 0o644)
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true})), "ShadowWIP after D/F switch feat -> feat/sub failed: %v")
	tbMustf(t, tbDrop1(runGitReadOnly(ctx, bare, "show-ref", "--verify", "refs/nodes/laptop/wip/feat/sub")), "missing refs/nodes/laptop/wip/feat/sub: %v")
}
func TestCheckoutFlagInjectionSelfNodeFromRefAndExactBranchMatch(t *testing.T) {
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "relay.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	seed := initTestRepo(t, map[string]string{"file.txt": "base\n"})
	mainSHA := testRunGit(t, seed, "rev-parse", "HEAD")
	testRunGit(t, seed, "checkout", "-b", "foo/bar")
	writeAndCommit(t, seed, "bar.txt", "nested\n", "nested branch")
	testRunGit(t, seed, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: seed, NodeID: "mac", RemoteURL: bare})))
	tbFailNowIf(t, tbDrop1(CheckoutProject(ctx, CheckoutOptions{TargetDir: filepath.Join(t.TempDir(), "bad-branch"), RelayURL: bare, Branch: "-evil"})) == nil, "CheckoutProject must reject leading-dash Branch")
	origWD, _ := os.Getwd()
	tmpWD := t.TempDir()
	tbMust(t, os.Chdir(tmpWD))
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	tbMustf(t, tbDrop1(CheckoutProject(ctx, CheckoutOptions{TargetDir: "--template=literal-dir", UpstreamURL: seed})), "CheckoutProject with --template=... literal dir failed: %v")
	if st, err := os.Stat(filepath.Join(tmpWD, "--template=literal-dir", ".git")); err != nil || !st.IsDir() {
		t.Fatalf("expected literal repo at --template=literal-dir, stat err=%v", err)
	}
	coSelf := filepath.Join(t.TempDir(), "co-self-ref")
	resSelf, err := CheckoutProject(ctx, CheckoutOptions{TargetDir: coSelf, RelayURL: bare, SelfNodeID: "mac", FromRef: "refs/nodes/mac/heads/main"})
	tbFailIf(t, err != nil, "CheckoutProject(SelfNodeID + own FromRef): %v", err)
	tbFailIf(t, resSelf.HeadSHA != mainSHA || resSelf.CurrentBranch != "main", "unexpected self-ref checkout: %+v", resSelf)
	if selfRefs := testRunGit(t, coSelf, "for-each-ref", "--format=%(refname)", "refs/remotes/pebble/mac"); selfRefs != "" {
		t.Errorf("self tracking refs were not pruned after checkout: %s", selfRefs)
	}
	coSole := filepath.Join(t.TempDir(), "co-sole")
	resSole, err := CheckoutProject(ctx, CheckoutOptions{TargetDir: coSole, RelayURL: bare, SelfNodeID: "mac"})
	tbFailIf(t, err != nil || resSole.HeadSHA != mainSHA, "CheckoutProject(sole-node relay): (%+v, %v)", resSole, err)
	coSHA := filepath.Join(t.TempDir(), "co-sha")
	resSHA, err := CheckoutProject(ctx, CheckoutOptions{TargetDir: coSHA, RelayURL: bare, SelfNodeID: "linux", FromRef: mainSHA})
	tbFailIf(t, err != nil || resSHA.HeadSHA != mainSHA || resSHA.CurrentBranch != "", "CheckoutProject(raw SHA detached): (%+v, %v)", resSHA, err)
	tbFailNowIf(t, tbDrop1(CheckoutProject(ctx, CheckoutOptions{TargetDir: filepath.Join(t.TempDir(), "co-no-false-suffix"), RelayURL: bare, SelfNodeID: "linux", FromRef: "bar"})) == nil, "FromRef \"bar\" must not match \"foo/bar\"")
}
func TestAutoFastForwardNewBranchAndDeletionNoResurrection(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	nodeA, nodeB := initTestRepo(t, map[string]string{"a.txt": "base\n"}), filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)
	testRunGit(t, nodeA, "checkout", "-b", "feat/auto-sync")
	featC1 := writeAndCommit(t, nodeA, "feat.txt", "v1\n", "feat v1")
	testRunGit(t, nodeA, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare})))
	resB1 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "nodeB initial fetch failed: %v")
	tbLazyF(t, len(resB1.FastForwarded) != 1 || resB1.FastForwarded[0].Branch != "feat/auto-sync" || resB1.FastForwarded[0].FromSHA != "" || resB1.FastForwarded[0].ToSHA != featC1, "expected nodeB to auto-create feat/auto-sync@%s, got %+v", func() []any { return []any{featC1, resB1.FastForwarded} })
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/feat/auto-sync"); got != featC1 {
		t.Fatalf("nodeB feat/auto-sync = %s, want %s", got, featC1)
	}
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "node-b", RemoteURL: bare})))
	testRunGit(t, nodeB, "branch", "-D", "feat/auto-sync")
	resB2 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "nodeB post-delete fetch failed: %v")
	tbLazyF(t, len(resB2.FastForwarded) != 0, "nodeB must not resurrect deleted branch: %+v", func() []any { return []any{resB2.FastForwarded} })
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, nodeB, "rev-parse", "--verify", "refs/heads/feat/auto-sync")) == nil, "deleted branch feat/auto-sync was resurrected on nodeB")
	testRunGit(t, nodeA, "branch", "-D", "feat/auto-sync")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare})))
	if resA1 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeA, SelfNodeID: "node-a", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "nodeA post-delete fetch failed: %v"); len(resA1.FastForwarded) != 0 {
		t.Fatalf("nodeA must not resurrect its own deleted branch from nodeB copy: %+v", resA1.FastForwarded)
	}
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, nodeA, "rev-parse", "--verify", "refs/heads/feat/auto-sync")) == nil, "deleted branch feat/auto-sync was resurrected on nodeA from nodeB")
	testRunGit(t, nodeB, "checkout", "-b", "feat/auto-sync", featC1)
	featC2 := writeAndCommit(t, nodeB, "feat.txt", "v2\n", "feat v2")
	testRunGit(t, nodeB, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "node-b", RemoteURL: bare})))
	if resA2 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeA, SelfNodeID: "node-a", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "nodeA fetch after new commit failed: %v"); len(resA2.FastForwarded) != 1 || resA2.FastForwarded[0].Branch != "feat/auto-sync" || resA2.FastForwarded[0].ToSHA != featC2 {
		t.Fatalf("expected nodeA to sync strictly newer commit %s on feat/auto-sync, got %+v", featC2, resA2.FastForwarded)
	}
	testRunGit(t, nodeA, "checkout", "-b", "feat/diverged")
	writeAndCommit(t, nodeA, "d.txt", "from-a\n", "div a")
	testRunGit(t, nodeA, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare})))
	nodeC := filepath.Join(t.TempDir(), "nodeC")
	testRunGit(t, "", "clone", nodeA, nodeC)
	testRunGit(t, nodeC, "checkout", "-b", "feat/diverged", "main")
	writeAndCommit(t, nodeC, "d.txt", "from-c\n", "div c")
	testRunGit(t, nodeC, "checkout", "main")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: nodeC, NodeID: "node-c", RemoteURL: bare})))
	resB3 := tbVal(FetchNodeRefs(ctx, FetchOptions{Dir: nodeB, SelfNodeID: "node-b", RemoteURL: bare, AutoFastForward: AutoFFCleanCurrent}))(t, "nodeB diverged new-branch fetch failed: %v")
	tbFailNowIf(t, tbDrop1(runGitReadOnly(ctx, nodeB, "rev-parse", "--verify", "refs/heads/feat/diverged")) == nil, "diverged new branch feat/diverged must not be auto-created on nodeB")
	foundSkipped := false
	for _, s := range resB3.SkippedFF {
		if s == "feat/diverged" {
			foundSkipped = true
			break
		}
	}
	tbLazyF(t, !foundSkipped, "expected feat/diverged in SkippedFF, got %+v", func() []any { return []any{resB3.SkippedFF} })
}

func TestShadowWIPIncludeUntrackedFiltersIgnoredSensitiveAndLargeFiles(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	repo := initTestRepo(t, map[string]string{
		"app.go":     "package app\n// clean\n",
		".gitignore": "ignored.log\nbuild/\n",
	})
	tbMust(t, os.WriteFile(filepath.Join(repo, "new_feature.go"), []byte("package app\nfunc NewFeature() {}\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(repo, "docs"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(repo, "docs/notes.txt"), []byte("wip notes\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(repo, "ignored.log"), []byte("ignored log\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(repo, "build"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(repo, "build/out.bin"), []byte("ignored build artifact\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET=untracked-env\n"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(repo, "private.key"), []byte("PRIVATE KEY DATA\n"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(repo, "oversized.dat"), []byte(strings.Repeat("X", 256)), 0o644))
	outside := filepath.Join(t.TempDir(), "outside.txt")
	tbMust(t, os.WriteFile(outside, []byte("outside secret\n"), 0o600))
	_ = os.Symlink(outside, filepath.Join(repo, "link.txt"))

	pushRes := tbVal(PushNodeRefs(ctx, PushOptions{
		Dir:                  repo,
		NodeID:               "laptop",
		RemoteURL:            bare,
		ShadowWIP:            true,
		IncludeUntracked:     true,
		MaxWIPFileBytes:      128,
		MaxWIPUntrackedFiles: 10,
	}))(t, "PushNodeRefs(ShadowWIP+IncludeUntracked): %v")

	tbFailIf(t, !pushRes.Pushed || pushRes.WIPRef != "refs/pebble/wip/main", "unexpected PushResult: %+v", pushRes)
	tbFailIf(t, pushRes.WIPUntrackedCount != 2, "WIPUntrackedCount = %d, want 2", pushRes.WIPUntrackedCount)
	tbFailIf(t, pushRes.WIPSkipped != 2, "WIPSkipped = %d, want 2 (.env and private.key)", pushRes.WIPSkipped)
	tbFailIf(t, pushRes.WIPSkippedLarge != 1, "WIPSkippedLarge = %d, want 1", pushRes.WIPSkippedLarge)

	wipRef := "refs/nodes/laptop/wip/main"
	if got := testRunGit(t, bare, "show", wipRef+":new_feature.go"); !strings.Contains(got, "NewFeature") {
		t.Fatalf("WIP missing new_feature.go: %q", got)
	}
	if got := testRunGit(t, bare, "show", wipRef+":docs/notes.txt"); !strings.Contains(got, "wip notes") {
		t.Fatalf("WIP missing docs/notes.txt: %q", got)
	}
	for _, forbidden := range []string{"ignored.log", "build/out.bin", ".env", "private.key", "oversized.dat", "link.txt"} {
		if _, err := runGitReadOnly(ctx, bare, "cat-file", "-e", wipRef+":"+forbidden); err == nil {
			t.Fatalf("forbidden file %q must not appear in Shadow WIP", forbidden)
		}
	}
	if realStaged := testRunGit(t, repo, "diff", "--cached", "--name-only"); realStaged != "" {
		t.Fatalf("real git index was mutated: %q", realStaged)
	}
	statusOut := testRunGit(t, repo, "status", "--porcelain", "--untracked-files=all")
	if !strings.Contains(statusOut, "?? new_feature.go") || !strings.Contains(statusOut, "?? .env") {
		t.Fatalf("working tree untracked files were unexpectedly altered:\n%s", statusOut)
	}

	// Verify MaxWIPUntrackedFiles cap works cleanly.
	tbMust(t, os.WriteFile(filepath.Join(repo, "extra1.txt"), []byte("1\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(repo, "extra2.txt"), []byte("2\n"), 0o644))
	capRes := tbVal(PushNodeRefs(ctx, PushOptions{
		Dir:                  repo,
		NodeID:               "laptop",
		RemoteURL:            bare,
		ShadowWIP:            true,
		IncludeUntracked:     true,
		MaxWIPFileBytes:      128,
		MaxWIPUntrackedFiles: 2,
	}))(t, "PushNodeRefs(capped): %v")
	tbFailIf(t, capRes.WIPUntrackedCount != 2, "capped WIPUntrackedCount = %d, want 2", capRes.WIPUntrackedCount)
}

func TestResolveLatestBranchRef(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}

	nodeLocal := initTestRepo(t, map[string]string{"file.txt": "base\n"})
	baseSHA := testRunGit(t, nodeLocal, "rev-parse", "HEAD")

	// 1. no_remote when no peer tracking refs exist.
	resNoRemote := tbVal(ResolveLatestBranchRef(ctx, nodeLocal, "main", "local", false))(t, "ResolveLatestBranchRef(no_remote): %v")
	tbFailIf(t, resNoRemote.Relation != RefRelationNoRemote || resNoRemote.LocalSHA != baseSHA, "no_remote = %+v", resNoRemote)

	// Clone peerA and peerB from nodeLocal.
	peerA := filepath.Join(t.TempDir(), "peerA")
	peerB := filepath.Join(t.TempDir(), "peerB")
	testRunGit(t, "", "clone", nodeLocal, peerA)
	testRunGit(t, "", "clone", nodeLocal, peerB)

	// Push peerA at baseSHA -> up_to_date.
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerA, NodeID: "peer-a", RemoteURL: bare})))
	tbMust(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: nodeLocal, SelfNodeID: "local", RemoteURL: bare, AutoFastForward: AutoFFOff})))
	resUpToDate := tbVal(ResolveLatestBranchRef(ctx, nodeLocal, "main", "local", false))(t, "ResolveLatestBranchRef(up_to_date): %v")
	tbFailIf(t, resUpToDate.Relation != RefRelationUpToDate || resUpToDate.LocalSHA != baseSHA || resUpToDate.BestSHA != baseSHA, "up_to_date = %+v", resUpToDate)

	// 2. fast_forward selecting newest ahead peer (peer-b is descendant of peer-a).
	shaA1 := writeAndCommit(t, peerA, "a.txt", "a1\n", "peer-a commit 1")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerA, NodeID: "peer-a", RemoteURL: bare})))
	testRunGit(t, peerB, "pull", "--ff-only", peerA, "main")
	shaB2 := writeAndCommit(t, peerB, "b.txt", "b2\n", "peer-b commit 2")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerB, NodeID: "peer-b", RemoteURL: bare})))
	tbMust(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: nodeLocal, SelfNodeID: "local", RemoteURL: bare, AutoFastForward: AutoFFOff})))

	resFF := tbVal(ResolveLatestBranchRef(ctx, nodeLocal, "main", "local", false))(t, "ResolveLatestBranchRef(fast_forward): %v")
	tbFailIf(t, resFF.Relation != RefRelationFastForward || resFF.BestSHA != shaB2 || resFF.SourceNodeID != "peer-b" || resFF.BestRef != "refs/remotes/pebble/peer-b/heads/main" || resFF.IsWIP, "fast_forward = %+v (shaA1=%s shaB2=%s)", resFF, shaA1, shaB2)

	// 3. includeWIP: true picks peer-b's WIP ref when it extends peer-b's head.
	tbMust(t, os.WriteFile(filepath.Join(peerB, "wip_draft.go"), []byte("package wip\n"), 0o644))
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerB, NodeID: "peer-b", RemoteURL: bare, ShadowWIP: true, IncludeUntracked: true})))
	tbMust(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: nodeLocal, SelfNodeID: "local", RemoteURL: bare, AutoFastForward: AutoFFOff})))
	wipSHA := testRunGit(t, nodeLocal, "rev-parse", "refs/remotes/pebble/peer-b/wip/main")

	resWIP := tbVal(ResolveLatestBranchRef(ctx, nodeLocal, "main", "local", true))(t, "ResolveLatestBranchRef(includeWIP): %v")
	tbFailIf(t, resWIP.Relation != RefRelationFastForward || !resWIP.IsWIP || resWIP.BestSHA != wipSHA || resWIP.SourceNodeID != "peer-b" || resWIP.BestRef != "refs/remotes/pebble/peer-b/wip/main", "includeWIP = %+v", resWIP)

	// 4. diverged when peer-a and peer-b have non-ancestor commits.
	writeAndCommit(t, peerA, "div_a.txt", "diverge-a\n", "peer-a diverged commit")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerA, NodeID: "peer-a", RemoteURL: bare})))
	tbMust(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: nodeLocal, SelfNodeID: "local", RemoteURL: bare, AutoFastForward: AutoFFOff})))

	resDiv := tbVal(ResolveLatestBranchRef(ctx, nodeLocal, "main", "local", false))(t, "ResolveLatestBranchRef(diverged): %v")
	tbFailIf(t, resDiv.Relation != RefRelationDiverged, "diverged = %+v", resDiv)
	if len(resDiv.DivergedPeers) != 2 || resDiv.DivergedPeers[0] != "peer-a" || resDiv.DivergedPeers[1] != "peer-b" {
		t.Fatalf("DivergedPeers = %v, want [peer-a peer-b]", resDiv.DivergedPeers)
	}
}

func TestProbeRepoAndVerifyLocalRootCommitMultiRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t, map[string]string{"orig.txt": "original\n"})
	origRoot := testRunGit(t, repo, "rev-parse", "HEAD")

	// Create an orphan branch with a newer root and merge the original root as second parent,
	// then point main at the merge commit so --first-parent HEAD resolves to newerRoot.
	testRunGit(t, repo, "checkout", "--orphan", "newer")
	testRunGit(t, repo, "rm", "-rf", ".")
	tbMust(t, os.WriteFile(filepath.Join(repo, "newer.txt"), []byte("newer root\n"), 0o644))
	testRunGit(t, repo, "add", "newer.txt")
	testRunGit(t, repo, "commit", "-m", "newer root")
	newerRoot := testRunGit(t, repo, "rev-parse", "HEAD")
	testRunGit(t, repo, "merge", "--allow-unrelated-histories", "-m", "merge original history", "main")
	testRunGit(t, repo, "checkout", "-B", "main")
	testRunGit(t, repo, "branch", "-D", "newer")

	unrelated := initTestRepo(t, map[string]string{"other.txt": "unrelated\n"})
	unrelatedRoot := testRunGit(t, unrelated, "rev-parse", "HEAD")

	probe, err := ProbeRepo(ctx, repo)
	tbFailIf(t, err != nil, "ProbeRepo(multi-root): %v", err)
	tbFailIf(t, !probe.IsGit || probe.RootCommit != newerRoot, "expected first-parent RootCommit=%s, got %+v", newerRoot, probe)
	tbFailIf(t, !probe.HasRootCommits() || len(probe.RootCommits) != 2, "expected 2 RootCommits, got %+v", probe.RootCommits)
	tbFailIf(t, !probe.MatchesRootCommit(origRoot), "expected probe to match second-parent root %s, got %+v", origRoot, probe.RootCommits)
	tbFailIf(t, !probe.MatchesRootCommit(newerRoot), "expected probe to match first-parent root %s, got %+v", newerRoot, probe.RootCommits)
	tbFailIf(t, probe.MatchesRootCommit(unrelatedRoot), "expected probe NOT to match unrelated root %s", unrelatedRoot)

	tbMustf(t, VerifyLocalRootCommit(ctx, repo, origRoot), "VerifyLocalRootCommit(origRoot) failed: %v")
	tbMustf(t, VerifyLocalRootCommit(ctx, repo, newerRoot), "VerifyLocalRootCommit(newerRoot) failed: %v")
	if err := VerifyLocalRootCommit(ctx, repo, unrelatedRoot); !errors.Is(err, ErrRootCommitMismatch) {
		t.Fatalf("VerifyLocalRootCommit(unrelatedRoot) = %v, want ErrRootCommitMismatch", err)
	}
	if err := VerifyLocalRootCommit(ctx, unrelated, origRoot); !errors.Is(err, ErrRootCommitMismatch) {
		t.Fatalf("VerifyLocalRootCommit(unrelated repo, origRoot) = %v, want ErrRootCommitMismatch", err)
	}

	// CheckoutProject with ExpectedRoot=origRoot should succeed and report matched RootCommit.
	checkoutDir := filepath.Join(t.TempDir(), "co-multi")
	coRes, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:    checkoutDir,
		UpstreamURL:  repo,
		ExpectedRoot: origRoot,
	})
	tbFailIf(t, err != nil, "CheckoutProject(multi-root, ExpectedRoot=origRoot) failed: %v", err)
	tbFailIf(t, coRes.RootCommit != origRoot, "CheckoutResult.RootCommit = %q, want %q", coRes.RootCommit, origRoot)
}
