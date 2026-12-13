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
	ctx := context.Background()

	plain := t.TempDir()
	probe, err := ProbeRepo(ctx, plain)
	if err != nil || probe.IsGit {
		t.Fatalf("ProbeRepo(non-git) = (%+v, %v), want IsGit=false", probe, err)
	}
	if _, err := ComputeRefsDigest(ctx, plain); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("ComputeRefsDigest(non-git) = %v, want ErrNotGitRepo", err)
	}

	unborn := t.TempDir()
	testRunGit(t, unborn, "init", "-b", "main")
	if d, err := ComputeRefsDigest(ctx, unborn); err != nil || d != "" {
		t.Fatalf("ComputeRefsDigest(unborn) = (%q, %v), want empty", d, err)
	}

	repo := initTestRepo(t, map[string]string{"hello.txt": "world\n"})
	rootSHA := testRunGit(t, repo, "rev-parse", "HEAD")
	testRunGit(t, repo, "remote", "add", "origin", "git@github.com:ExampleOrg/DemoRepo.git")

	probe, err = ProbeRepo(ctx, repo)
	if err != nil {
		t.Fatalf("ProbeRepo: %v", err)
	}
	if !probe.IsGit || probe.RootCommit != rootSHA || probe.CurrentBranch != "main" || probe.Dirty || probe.BusyOp != "" {
		t.Fatalf("unexpected probe: %+v", probe)
	}
	if probe.CanonicalOrigin != "github.com/exampleorg/demorepo" {
		t.Errorf("CanonicalOrigin = %q", probe.CanonicalOrigin)
	}

	d1, err := ComputeRefsDigest(ctx, repo)
	if err != nil || d1 == "" {
		t.Fatalf("ComputeRefsDigest: (%q, %v)", d1, err)
	}
	writeAndCommit(t, repo, "hello.txt", "world2\n", "second")
	d2, err := ComputeRefsDigest(ctx, repo)
	if err != nil || d2 == "" || d2 == d1 {
		t.Fatalf("expected digest change after commit: d1=%q d2=%q err=%v", d1, d2, err)
	}

	if err := EnsureSyncRemote(ctx, repo, DefaultRemoteName, "http://127.0.0.1:3789/api/git/demo.git"); err != nil {
		t.Fatalf("EnsureSyncRemote: %v", err)
	}
	if origin := testRunGit(t, repo, "remote", "get-url", "origin"); origin != "git@github.com:ExampleOrg/DemoRepo.git" {
		t.Fatalf("origin was modified: %q", origin)
	}
	if err := EnsureSyncRemote(ctx, repo, "origin", "http://127.0.0.1:3789/api/git/demo.git"); err == nil {
		t.Fatal("EnsureSyncRemote must refuse remoteName=origin")
	}

	lockPath := filepath.Join(repo, ".git", "index.lock")
	if err := os.WriteFile(lockPath, []byte("lock"), 0o600); err != nil {
		t.Fatal(err)
	}
	if busy, op := IsRepoBusy(repo); !busy || op != "index_lock" {
		t.Fatalf("IsRepoBusy(index.lock) = (%v, %q), want (true, index_lock)", busy, op)
	}
	pushRes, err := PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "node-1"})
	if err != nil || !pushRes.Deferred || pushRes.BusyOp != "index_lock" {
		t.Fatalf("PushNodeRefs while locked = (%+v, %v), want Deferred index_lock", pushRes, err)
	}
	fetchRes, err := FetchNodeRefs(ctx, FetchOptions{Dir: repo, SelfNodeID: "node-1"})
	if err != nil || !fetchRes.Deferred || fetchRes.BusyOp != "index_lock" {
		t.Fatalf("FetchNodeRefs while locked = (%+v, %v), want Deferred index_lock", fetchRes, err)
	}
	_ = os.Remove(lockPath)

	rebaseDir := filepath.Join(repo, ".git", "rebase-merge")
	_ = os.MkdirAll(rebaseDir, 0o755)
	if busy, op := IsRepoBusy(repo); !busy || op != "rebase" {
		t.Fatalf("IsRepoBusy(rebase-merge) = (%v, %q), want (true, rebase)", busy, op)
	}
	_ = os.RemoveAll(rebaseDir)
}

func TestExternalBareRelayAmendForcePushAndCustomNamespace(t *testing.T) {
	ctx := context.Background()

	extBare := filepath.Join(t.TempDir(), "ext-relay.git")
	testRunGit(t, "", "init", "--bare", extBare)

	nodeA := initTestRepo(t, map[string]string{"file.txt": "v1\n"})
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)

	const customNS = "refs/heads/pebble"

	writeAndCommit(t, nodeA, "file.txt", "v2\n", "commit 2")
	testRunGit(t, nodeA, "tag", "v0.1")
	testRunGit(t, nodeA, "checkout", "-b", "temp-branch")
	writeAndCommit(t, nodeA, "tmp.txt", "tmp\n", "temp commit")
	testRunGit(t, nodeA, "checkout", "main")

	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:          nodeA,
		NodeID:       "mac",
		RemoteURL:    extBare,
		RefNamespace: customNS,
	}); err != nil {
		t.Fatalf("nodeA initial external push failed: %v", err)
	}

	if err := os.WriteFile(filepath.Join(nodeA, "file.txt"), []byte("v2-amended\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testRunGit(t, nodeA, "add", "file.txt")
	testRunGit(t, nodeA, "commit", "--amend", "-m", "commit 2 amended")
	amendedSHA := testRunGit(t, nodeA, "rev-parse", "HEAD")
	testRunGit(t, nodeA, "branch", "-D", "temp-branch")

	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:          nodeA,
		NodeID:       "mac",
		RemoteURL:    extBare,
		RefNamespace: customNS,
	}); err != nil {
		t.Fatalf("nodeA amend force-push failed: %v", err)
	}

	if got := testRunGit(t, extBare, "rev-parse", customNS+"/mac/heads/main"); got != amendedSHA {
		t.Fatalf("relay main = %q, want amended %q", got, amendedSHA)
	}
	if _, err := runGitReadOnly(ctx, extBare, "show-ref", "--verify", customNS+"/mac/heads/temp-branch"); err == nil {
		t.Fatal("deleted branch temp-branch was not pruned on relay")
	}

	writeAndCommit(t, nodeB, "b.txt", "from-linux\n", "linux commit")
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:          nodeB,
		NodeID:       "linux",
		RemoteURL:    extBare,
		RefNamespace: customNS,
	}); err != nil {
		t.Fatalf("nodeB push failed: %v", err)
	}

	fetchRes, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:          nodeB,
		SelfNodeID:   "linux",
		RemoteURL:    extBare,
		RefNamespace: customNS,
	})
	if err != nil || !fetchRes.Fetched {
		t.Fatalf("nodeB fetch failed: (%+v, %v)", fetchRes, err)
	}

	if got := testRunGit(t, nodeB, "rev-parse", "refs/remotes/pebble/mac/heads/main"); got != amendedSHA {
		t.Errorf("nodeB fetched mac/main = %q, want %q", got, amendedSHA)
	}
	if _, err := runGitReadOnly(ctx, nodeB, "show-ref", "--verify", "refs/remotes/pebble/mac/tags/v0.1"); err != nil {
		t.Errorf("nodeB missing mac/tags/v0.1: %v", err)
	}
	selfRefs := testRunGit(t, nodeB, "for-each-ref", "--format=%(refname)", "refs/remotes/pebble/linux")
	if selfRefs != "" {
		t.Errorf("nodeB must skip self refs, but found:\n%s", selfRefs)
	}
}

func TestShadowWIPExcludesSensitiveAndUntrackedFiles(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "mirror.git")
	testRunGit(t, "", "init", "--bare", bare)

	repo := initTestRepo(t, map[string]string{
		"app.go":           "package app\n// clean\n",
		".env":             "PLACEHOLDER=1\n",
		"config/bots.json": "{}\n",
		"opencode.json":    "{}\n",
	})

	_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n// dirty wip edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".env"), []byte("API_KEY=super-secret-env\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "config/bots.json"), []byte(`{"apiToken":"secret-bot-tok"}`), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "opencode.json"), []byte(`{"key":"secret-oc"}`), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "untracked_notes.txt"), []byte("never snapshot untracked\n"), 0o644)

	pushRes, err := PushNodeRefs(ctx, PushOptions{
		Dir:       repo,
		NodeID:    "laptop",
		RemoteURL: bare,
		ShadowWIP: true,
	})
	if err != nil {
		t.Fatalf("PushNodeRefs(ShadowWIP): %v", err)
	}
	if !pushRes.Pushed || pushRes.WIPRef != "refs/pebble/wip/main" || pushRes.WIPSkipped != 3 {
		t.Fatalf("unexpected ShadowWIP PushResult: %+v", pushRes)
	}

	wipRef := "refs/nodes/laptop/wip/main"
	wipApp := testRunGit(t, bare, "show", wipRef+":app.go")
	if !strings.Contains(wipApp, "dirty wip edit") {
		t.Errorf("WIP app.go missing dirty edit: %q", wipApp)
	}
	wipEnv := testRunGit(t, bare, "show", wipRef+":.env")
	if strings.Contains(wipEnv, "super-secret-env") {
		t.Fatalf("CRITICAL: dirty .env secret leaked into Shadow WIP: %q", wipEnv)
	}
	wipBots := testRunGit(t, bare, "show", wipRef+":config/bots.json")
	if strings.Contains(wipBots, "secret-bot-tok") {
		t.Fatalf("CRITICAL: dirty config/bots.json leaked into Shadow WIP: %q", wipBots)
	}
	wipOC := testRunGit(t, bare, "show", wipRef+":opencode.json")
	if strings.Contains(wipOC, "secret-oc") {
		t.Fatalf("CRITICAL: dirty opencode.json leaked into Shadow WIP: %q", wipOC)
	}
	if _, err := runGitReadOnly(ctx, bare, "cat-file", "-e", wipRef+":untracked_notes.txt"); err == nil {
		t.Fatal("untracked file must never appear in Shadow WIP")
	}

	realStaged := testRunGit(t, repo, "diff", "--cached", "--name-only")
	if realStaged != "" {
		t.Errorf("real git index was mutated: %q", realStaged)
	}
	diskEnv, _ := os.ReadFile(filepath.Join(repo, ".env"))
	if !strings.Contains(string(diskEnv), "super-secret-env") {
		t.Error("working tree .env was altered")
	}

	testRunGit(t, repo, "checkout", "--", "app.go", ".env", "config/bots.json", "opencode.json")
	pushRes2, err := PushNodeRefs(ctx, PushOptions{
		Dir:       repo,
		NodeID:    "laptop",
		RemoteURL: bare,
		ShadowWIP: true,
	})
	if err != nil {
		t.Fatalf("second PushNodeRefs(ShadowWIP): %v", err)
	}
	if pushRes2.WIPRef != "" {
		t.Errorf("expected empty WIPRef after clean tree, got %q", pushRes2.WIPRef)
	}
	if _, err := runGitReadOnly(ctx, bare, "show-ref", "--verify", wipRef); err == nil {
		t.Fatal("stale WIP ref was not pruned from mirror after working tree became clean")
	}
}

func TestAutoFastForwardLevels0_1_2AndDivergenceSafety(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "mirror.git")
	testRunGit(t, "", "init", "--bare", bare)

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
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	res0, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFOff,
	})
	if err != nil || len(res0.FastForwarded) != 0 {
		t.Fatalf("Level 0 unexpected: (%+v, %v)", res0, err)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 0 moved main to %s", got)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/dev"); got != baseSHA {
		t.Fatalf("Level 0 moved dev to %s", got)
	}

	res1, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFNonCurrent,
	})
	if err != nil {
		t.Fatalf("Level 1 failed: %v", err)
	}
	if len(res1.FastForwarded) != 1 || res1.FastForwarded[0].Branch != "dev" || res1.FastForwarded[0].ToSHA != devNewSHA {
		t.Fatalf("Level 1 FastForwarded = %+v, want dev->%s", res1.FastForwarded, devNewSHA)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 1 must not move current branch main; got %s", got)
	}

	_ = os.WriteFile(filepath.Join(nodeB, "a.txt"), []byte("uncommitted local edit\n"), 0o644)
	res2Dirty, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("Level 2 dirty failed: %v", err)
	}
	if len(res2Dirty.FastForwarded) != 0 {
		t.Fatalf("Level 2 dirty must not FF: %+v", res2Dirty.FastForwarded)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/main"); got != baseSHA {
		t.Fatalf("Level 2 dirty moved main to %s", got)
	}

	testRunGit(t, nodeB, "checkout", "--", "a.txt")
	res2Clean, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("Level 2 clean failed: %v", err)
	}
	if len(res2Clean.FastForwarded) != 1 || res2Clean.FastForwarded[0].Branch != "main" || res2Clean.FastForwarded[0].ToSHA != mainNewSHA {
		t.Fatalf("Level 2 clean FastForwarded = %+v, want main->%s", res2Clean.FastForwarded, mainNewSHA)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "HEAD"); got != mainNewSHA {
		t.Fatalf("Level 2 clean HEAD = %s, want %s", got, mainNewSHA)
	}

	nodeC := filepath.Join(t.TempDir(), "nodeC")
	testRunGit(t, "", "clone", nodeA, nodeC)
	writeAndCommit(t, nodeA, "a.txt", "diverge-A\n", "diverge A")
	writeAndCommit(t, nodeC, "c.txt", "diverge-C\n", "diverge C")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeC, NodeID: "node-c", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	resDiv, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("diverged fetch failed: %v", err)
	}
	if len(resDiv.FastForwarded) != 0 {
		t.Fatalf("must not fast-forward when peers diverged: %+v", resDiv.FastForwarded)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "HEAD"); got != mainNewSHA {
		t.Fatalf("HEAD moved despite divergence: %s", got)
	}
}

func TestCheckoutProjectDualRemoteAndFallback(t *testing.T) {
	ctx := context.Background()

	upBare := filepath.Join(t.TempDir(), "upstream.git")
	testRunGit(t, "", "init", "--bare", "-b", "main", upBare)

	seed := initTestRepo(t, map[string]string{"readme.md": "upstream v1\n"})
	rootSHA := testRunGit(t, seed, "rev-parse", "HEAD")
	testRunGit(t, seed, "remote", "add", "origin", upBare)
	testRunGit(t, seed, "push", "origin", "main")

	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	if _, err := mgr.CloneBareFromUpstream(ctx, "dual", upBare, ""); err != nil {
		t.Fatalf("CloneBareFromUpstream: %v", err)
	}

	const bearer = "tok-checkout-node"
	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/api/git/",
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
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:         seed,
		NodeID:      "mac",
		RemoteURL:   relayURL,
		BearerToken: bearer,
	}); err != nil {
		t.Fatalf("seed push to relay: %v", err)
	}

	target1 := filepath.Join(t.TempDir(), "co-dual")
	res1, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:    target1,
		UpstreamURL:  upBare,
		RelayURL:     relayURL,
		SelfNodeID:   "linux",
		BearerToken:  bearer,
		FromRef:      "refs/nodes/mac/heads/feat/sync",
		ExpectedRoot: rootSHA,
	})
	if err != nil {
		t.Fatalf("CheckoutProject(dual): %v", err)
	}
	if res1.ClonedFrom != "upstream" || res1.HeadSHA != featSHA || res1.CurrentBranch != "feat/sync" {
		t.Fatalf("unexpected CheckoutResult(dual): %+v", res1)
	}
	if origin := testRunGit(t, target1, "remote", "get-url", "origin"); origin != upBare {
		t.Errorf("origin = %q, want %q", origin, upBare)
	}
	if pebble := testRunGit(t, target1, "remote", "get-url", "pebble"); pebble != relayURL {
		t.Errorf("pebble = %q, want %q", pebble, relayURL)
	}
	cfg1, _ := os.ReadFile(filepath.Join(target1, ".git", "config"))
	if strings.Contains(string(cfg1), bearer) {
		t.Fatalf("bearer token leaked into checked-out .git/config")
	}

	allowUpFalse := false
	target2 := filepath.Join(t.TempDir(), "co-fallback")
	res2, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:     target2,
		UpstreamURL:   "https://github.com/offline/repo.git",
		AllowUpstream: &allowUpFalse,
		RelayURL:      relayURL,
		SelfNodeID:    "linux",
		BearerToken:   bearer,
		ExpectedRoot:  rootSHA,
	})
	if err != nil {
		t.Fatalf("CheckoutProject(fallback): %v", err)
	}
	if res2.ClonedFrom != "relay" || res2.CurrentBranch != "main" || res2.RootCommit != rootSHA {
		t.Fatalf("unexpected CheckoutResult(fallback): %+v", res2)
	}
	if origin := testRunGit(t, target2, "config", "--get", "remote.origin.url"); origin != "https://github.com/offline/repo.git" {
		t.Errorf("fallback origin = %q, want preserved upstream URL", origin)
	}
	if pebble := testRunGit(t, target2, "config", "--get", "remote.pebble.url"); pebble != relayURL {
		t.Errorf("fallback pebble = %q, want %q", pebble, relayURL)
	}

	target3 := filepath.Join(t.TempDir(), "co-badroot")
	_, badErr := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:    target3,
		RelayURL:     relayURL,
		BearerToken:  bearer,
		ExpectedRoot: strings.Repeat("a", 40),
	})
	if !errors.Is(badErr, ErrRootCommitMismatch) {
		t.Fatalf("expected ErrRootCommitMismatch, got %v", badErr)
	}
	if _, statErr := os.Stat(target3); !os.IsNotExist(statErr) {
		t.Errorf("failed checkout did not clean up %s", target3)
	}

	target4 := filepath.Join(t.TempDir(), "co-unreachable-upstream")
	unreachableUpstream := filepath.Join(t.TempDir(), "does-not-exist-upstream.git")
	res4, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:    target4,
		UpstreamURL:  unreachableUpstream,
		RelayURL:     relayURL,
		SelfNodeID:   "linux",
		BearerToken:  bearer,
		ExpectedRoot: rootSHA,
	})
	if err != nil {
		t.Fatalf("CheckoutProject(unreachable upstream fallback): %v", err)
	}
	if res4.ClonedFrom != "relay" || res4.RootCommit != rootSHA {
		t.Fatalf("unexpected fallback result: %+v", res4)
	}
	if origin := testRunGit(t, target4, "config", "--get", "remote.origin.url"); origin != unreachableUpstream {
		t.Errorf("origin = %q, want %q", origin, unreachableUpstream)
	}
}

func TestProbeRepoAndBusyOnLinkedWorktree(t *testing.T) {
	ctx := context.Background()
	mainRepo := initTestRepo(t, map[string]string{"x.txt": "1\n"})
	wtDir := filepath.Join(t.TempDir(), "wt-feature")
	testRunGit(t, mainRepo, "worktree", "add", "-b", "wt-branch", wtDir)

	probe, err := ProbeRepo(ctx, wtDir)
	if err != nil {
		t.Fatalf("ProbeRepo(worktree): %v", err)
	}
	if !probe.IsGit || probe.CurrentBranch != "wt-branch" || probe.GitDir == probe.CommonDir {
		t.Fatalf("unexpected linked worktree probe: %+v", probe)
	}

	lockFile := filepath.Join(probe.GitDir, "index.lock")
	if err := os.WriteFile(lockFile, []byte("locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if busy, op := IsRepoBusy(wtDir); !busy || op != "index_lock" {
		t.Fatalf("IsRepoBusy(worktree) = (%v, %q), want (true, index_lock)", busy, op)
	}
	_ = os.Remove(lockFile)
}

func TestSecurityHardeningFSMonitorShadowWIPSubdirAndDFSwitch(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "mirror.git")
	testRunGit(t, "", "init", "--bare", bare)

	repo := initTestRepo(t, map[string]string{
		"sub/work.go": "package sub\n// v1\n",
		".env":        "SAFE=1\n",
		"dir[1]/.env": "SAFE=2\n",
	})

	marker := filepath.Join(t.TempDir(), "fsmonitor-ran")
	testRunGit(t, repo, "config", "core.fsmonitor", "sh -c 'touch "+marker+"'")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor=sh -c \"touch "+marker+"\"'")

	if _, err := ProbeRepo(ctx, repo); err != nil {
		t.Fatalf("ProbeRepo: %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: core.fsmonitor executed during ProbeRepo")
	}

	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// dirty\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".env"), []byte("LEAK=root-env-secret\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "dir[1]/.env"), []byte("LEAK=glob-env-secret\n"), 0o600)

	subDir := filepath.Join(repo, "sub")
	pushRes, err := PushNodeRefs(ctx, PushOptions{
		Dir:       subDir,
		NodeID:    "laptop",
		RemoteURL: bare,
		ShadowWIP: true,
	})
	if err != nil {
		t.Fatalf("PushNodeRefs from subdir: %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: core.fsmonitor executed during PushNodeRefs")
	}
	if pushRes.WIPSkipped != 2 {
		t.Fatalf("WIPSkipped = %d, want 2", pushRes.WIPSkipped)
	}
	wipRootEnv := testRunGit(t, bare, "show", "refs/nodes/laptop/wip/main:.env")
	if strings.Contains(wipRootEnv, "root-env-secret") {
		t.Fatalf("CRITICAL: root .env leaked when ShadowWIP ran from subdir: %q", wipRootEnv)
	}
	wipGlobEnv := testRunGit(t, bare, "show", "refs/nodes/laptop/wip/main:dir[1]/.env")
	if strings.Contains(wipGlobEnv, "glob-env-secret") {
		t.Fatalf("CRITICAL: glob-path sensitive file leaked into ShadowWIP: %q", wipGlobEnv)
	}

	testRunGit(t, repo, "checkout", "--", ".env", "dir[1]/.env", "sub/work.go")
	testRunGit(t, repo, "checkout", "-b", "feat")
	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// feat wip\n"), 0o644)
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true}); err != nil {
		t.Fatalf("ShadowWIP on feat: %v", err)
	}
	testRunGit(t, repo, "checkout", "--", "sub/work.go")
	testRunGit(t, repo, "checkout", "main")
	testRunGit(t, repo, "branch", "-D", "feat")
	testRunGit(t, repo, "checkout", "-b", "feat/sub")
	_ = os.WriteFile(filepath.Join(repo, "sub/work.go"), []byte("package sub\n// feat/sub wip\n"), 0o644)
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "laptop", RemoteURL: bare, ShadowWIP: true}); err != nil {
		t.Fatalf("ShadowWIP after D/F switch feat -> feat/sub failed: %v", err)
	}
	if _, err := runGitReadOnly(ctx, bare, "show-ref", "--verify", "refs/nodes/laptop/wip/feat/sub"); err != nil {
		t.Fatalf("missing refs/nodes/laptop/wip/feat/sub: %v", err)
	}
}

func TestCheckoutFlagInjectionSelfNodeFromRefAndExactBranchMatch(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "relay.git")
	testRunGit(t, "", "init", "--bare", bare)

	seed := initTestRepo(t, map[string]string{"file.txt": "base\n"})
	mainSHA := testRunGit(t, seed, "rev-parse", "HEAD")
	testRunGit(t, seed, "checkout", "-b", "foo/bar")
	writeAndCommit(t, seed, "bar.txt", "nested\n", "nested branch")
	testRunGit(t, seed, "checkout", "main")

	if _, err := PushNodeRefs(ctx, PushOptions{Dir: seed, NodeID: "mac", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	if _, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir: filepath.Join(t.TempDir(), "bad-branch"),
		RelayURL:  bare,
		Branch:    "-evil",
	}); err == nil {
		t.Fatal("CheckoutProject must reject leading-dash Branch")
	}

	origWD, _ := os.Getwd()
	tmpWD := t.TempDir()
	if err := os.Chdir(tmpWD); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	if _, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:   "--template=literal-dir",
		UpstreamURL: seed,
	}); err != nil {
		t.Fatalf("CheckoutProject with --template=... literal dir failed: %v", err)
	}
	if st, err := os.Stat(filepath.Join(tmpWD, "--template=literal-dir", ".git")); err != nil || !st.IsDir() {
		t.Fatalf("expected literal repo at --template=literal-dir, stat err=%v", err)
	}

	coSelf := filepath.Join(t.TempDir(), "co-self-ref")
	resSelf, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:  coSelf,
		RelayURL:   bare,
		SelfNodeID: "mac",
		FromRef:    "refs/nodes/mac/heads/main",
	})
	if err != nil {
		t.Fatalf("CheckoutProject(SelfNodeID + own FromRef): %v", err)
	}
	if resSelf.HeadSHA != mainSHA || resSelf.CurrentBranch != "main" {
		t.Fatalf("unexpected self-ref checkout: %+v", resSelf)
	}
	if selfRefs := testRunGit(t, coSelf, "for-each-ref", "--format=%(refname)", "refs/remotes/pebble/mac"); selfRefs != "" {
		t.Errorf("self tracking refs were not pruned after checkout: %s", selfRefs)
	}

	coSole := filepath.Join(t.TempDir(), "co-sole")
	resSole, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:  coSole,
		RelayURL:   bare,
		SelfNodeID: "mac",
	})
	if err != nil || resSole.HeadSHA != mainSHA {
		t.Fatalf("CheckoutProject(sole-node relay): (%+v, %v)", resSole, err)
	}

	coSHA := filepath.Join(t.TempDir(), "co-sha")
	resSHA, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:  coSHA,
		RelayURL:   bare,
		SelfNodeID: "linux",
		FromRef:    mainSHA,
	})
	if err != nil || resSHA.HeadSHA != mainSHA || resSHA.CurrentBranch != "" {
		t.Fatalf("CheckoutProject(raw SHA detached): (%+v, %v)", resSHA, err)
	}

	if _, err := CheckoutProject(ctx, CheckoutOptions{
		TargetDir:  filepath.Join(t.TempDir(), "co-no-false-suffix"),
		RelayURL:   bare,
		SelfNodeID: "linux",
		FromRef:    "bar",
	}); err == nil {
		t.Fatal("FromRef \"bar\" must not match \"foo/bar\"")
	}
}

func TestAutoFastForwardNewBranchAndDeletionNoResurrection(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "mirror.git")
	testRunGit(t, "", "init", "--bare", bare)

	nodeA := initTestRepo(t, map[string]string{"a.txt": "base\n"})
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)

	testRunGit(t, nodeA, "checkout", "-b", "feat/auto-sync")
	featC1 := writeAndCommit(t, nodeA, "feat.txt", "v1\n", "feat v1")
	testRunGit(t, nodeA, "checkout", "main")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	resB1, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("nodeB initial fetch failed: %v", err)
	}
	if len(resB1.FastForwarded) != 1 || resB1.FastForwarded[0].Branch != "feat/auto-sync" || resB1.FastForwarded[0].FromSHA != "" || resB1.FastForwarded[0].ToSHA != featC1 {
		t.Fatalf("expected nodeB to auto-create feat/auto-sync@%s, got %+v", featC1, resB1.FastForwarded)
	}
	if got := testRunGit(t, nodeB, "rev-parse", "refs/heads/feat/auto-sync"); got != featC1 {
		t.Fatalf("nodeB feat/auto-sync = %s, want %s", got, featC1)
	}

	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "node-b", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	testRunGit(t, nodeB, "branch", "-D", "feat/auto-sync")
	resB2, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("nodeB post-delete fetch failed: %v", err)
	}
	if len(resB2.FastForwarded) != 0 {
		t.Fatalf("nodeB must not resurrect deleted branch: %+v", resB2.FastForwarded)
	}
	if _, err := runGitReadOnly(ctx, nodeB, "rev-parse", "--verify", "refs/heads/feat/auto-sync"); err == nil {
		t.Fatal("deleted branch feat/auto-sync was resurrected on nodeB")
	}

	testRunGit(t, nodeA, "branch", "-D", "feat/auto-sync")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}
	resA1, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeA,
		SelfNodeID:      "node-a",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("nodeA post-delete fetch failed: %v", err)
	}
	if len(resA1.FastForwarded) != 0 {
		t.Fatalf("nodeA must not resurrect its own deleted branch from nodeB copy: %+v", resA1.FastForwarded)
	}
	if _, err := runGitReadOnly(ctx, nodeA, "rev-parse", "--verify", "refs/heads/feat/auto-sync"); err == nil {
		t.Fatal("deleted branch feat/auto-sync was resurrected on nodeA from nodeB")
	}

	testRunGit(t, nodeB, "checkout", "-b", "feat/auto-sync", featC1)
	featC2 := writeAndCommit(t, nodeB, "feat.txt", "v2\n", "feat v2")
	testRunGit(t, nodeB, "checkout", "main")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeB, NodeID: "node-b", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}
	resA2, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeA,
		SelfNodeID:      "node-a",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("nodeA fetch after new commit failed: %v", err)
	}
	if len(resA2.FastForwarded) != 1 || resA2.FastForwarded[0].Branch != "feat/auto-sync" || resA2.FastForwarded[0].ToSHA != featC2 {
		t.Fatalf("expected nodeA to sync strictly newer commit %s on feat/auto-sync, got %+v", featC2, resA2.FastForwarded)
	}

	testRunGit(t, nodeA, "checkout", "-b", "feat/diverged")
	writeAndCommit(t, nodeA, "d.txt", "from-a\n", "div a")
	testRunGit(t, nodeA, "checkout", "main")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}
	nodeC := filepath.Join(t.TempDir(), "nodeC")
	testRunGit(t, "", "clone", nodeA, nodeC)
	testRunGit(t, nodeC, "checkout", "-b", "feat/diverged", "main")
	writeAndCommit(t, nodeC, "d.txt", "from-c\n", "div c")
	testRunGit(t, nodeC, "checkout", "main")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeC, NodeID: "node-c", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	resB3, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:             nodeB,
		SelfNodeID:      "node-b",
		RemoteURL:       bare,
		AutoFastForward: AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("nodeB diverged new-branch fetch failed: %v", err)
	}
	if _, err := runGitReadOnly(ctx, nodeB, "rev-parse", "--verify", "refs/heads/feat/diverged"); err == nil {
		t.Fatal("diverged new branch feat/diverged must not be auto-created on nodeB")
	}
	foundSkipped := false
	for _, s := range resB3.SkippedFF {
		if s == "feat/diverged" {
			foundSkipped = true
			break
		}
	}
	if !foundSkipped {
		t.Fatalf("expected feat/diverged in SkippedFF, got %+v", resB3.SkippedFF)
	}
}
