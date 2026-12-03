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

	// Non-git dir.
	plain := t.TempDir()
	probe, err := ProbeRepo(ctx, plain)
	if err != nil || probe.IsGit {
		t.Fatalf("ProbeRepo(non-git) = (%+v, %v), want IsGit=false", probe, err)
	}
	if _, err := ComputeRefsDigest(ctx, plain); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("ComputeRefsDigest(non-git) = %v, want ErrNotGitRepo", err)
	}

	// Unborn git repo.
	unborn := t.TempDir()
	testRunGit(t, unborn, "init", "-b", "main")
	if d, err := ComputeRefsDigest(ctx, unborn); err != nil || d != "" {
		t.Fatalf("ComputeRefsDigest(unborn) = (%q, %v), want empty", d, err)
	}

	// Normal repo with origin remote.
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

	// EnsureSyncRemote never touches origin.
	if err := EnsureSyncRemote(ctx, repo, DefaultRemoteName, "http://127.0.0.1:3789/api/git/demo.git"); err != nil {
		t.Fatalf("EnsureSyncRemote: %v", err)
	}
	if origin := testRunGit(t, repo, "remote", "get-url", "origin"); origin != "git@github.com:ExampleOrg/DemoRepo.git" {
		t.Fatalf("origin was modified: %q", origin)
	}
	if err := EnsureSyncRemote(ctx, repo, "origin", "http://127.0.0.1:3789/api/git/demo.git"); err == nil {
		t.Fatal("EnsureSyncRemote must refuse remoteName=origin")
	}

	// Busy lock detection: index.lock & rebase-merge.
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

	// External bare repo acting as a custom Gitea/Forgejo relay using refs/heads/pebble namespace.
	extBare := filepath.Join(t.TempDir(), "ext-relay.git")
	testRunGit(t, "", "init", "--bare", extBare)

	nodeA := initTestRepo(t, map[string]string{"file.txt": "v1\n"})
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)

	const customNS = "refs/heads/pebble"

	// Node A creates commit + branch + tag and pushes to custom namespace.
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

	// Amend commit on main and delete temp-branch -> force-push + prune must succeed cleanly!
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

	// Verify mirror has amended SHA and pruned temp-branch.
	if got := testRunGit(t, extBare, "rev-parse", customNS+"/mac/heads/main"); got != amendedSHA {
		t.Fatalf("relay main = %q, want amended %q", got, amendedSHA)
	}
	if _, err := runGitReadOnly(ctx, extBare, "show-ref", "--verify", customNS+"/mac/heads/temp-branch"); err == nil {
		t.Fatal("deleted branch temp-branch was not pruned on relay")
	}

	// Node B pushes its own ref, then fetches from custom namespace (skipping self).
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

	// Verify nodeB fetched mac's amended main and tag, and skipped self (linux).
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

	// Track normal file + tracked sensitive files to test both untracked exclusion and tracked sensitive filtering.
	repo := initTestRepo(t, map[string]string{
		"app.go":           "package app\n// clean\n",
		".env":             "PLACEHOLDER=1\n",
		"config/bots.json": "{}\n",
		"opencode.json":    "{}\n",
	})

	// Modify tracked normal file, modify tracked sensitive files, and add an untracked secret file.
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

	// Inspect the pushed WIP tree on the bare mirror.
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

	// Verify user's real working tree & real git index were untouched.
	realStaged := testRunGit(t, repo, "diff", "--cached", "--name-only")
	if realStaged != "" {
		t.Errorf("real git index was mutated: %q", realStaged)
	}
	diskEnv, _ := os.ReadFile(filepath.Join(repo, ".env"))
	if !strings.Contains(string(diskEnv), "super-secret-env") {
		t.Error("working tree .env was altered")
	}

	// Clean tracked edits -> next ShadowWIP push prunes the WIP ref from mirror.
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

	// Create base repo with two branches: main and dev.
	nodeA := initTestRepo(t, map[string]string{"a.txt": "base\n"})
	baseSHA := testRunGit(t, nodeA, "rev-parse", "HEAD")
	testRunGit(t, nodeA, "branch", "dev")

	// Clone to nodeB (starts at baseSHA on both main and dev, checked out on main).
	nodeB := filepath.Join(t.TempDir(), "nodeB")
	testRunGit(t, "", "clone", nodeA, nodeB)
	testRunGit(t, nodeB, "branch", "dev", baseSHA)

	// Node A advances both main and dev and pushes.
	mainNewSHA := writeAndCommit(t, nodeA, "a.txt", "main-v2\n", "main v2")
	testRunGit(t, nodeA, "checkout", "dev")
	devNewSHA := writeAndCommit(t, nodeA, "dev.txt", "dev-v2\n", "dev v2")
	testRunGit(t, nodeA, "checkout", "main")
	if _, err := PushNodeRefs(ctx, PushOptions{Dir: nodeA, NodeID: "node-a", RemoteURL: bare}); err != nil {
		t.Fatal(err)
	}

	// Level 0 ("off"): neither main nor dev moves.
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

	// Level 1 ("non_current"): dev fast-forwards, current branch main stays at baseSHA.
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

	// Level 2 ("clean_current") with DIRTY working tree: main MUST NOT move!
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

	// Clean working tree -> Level 2 ("clean_current") fast-forwards main!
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

	// Divergence safety: node-a and node-c both push conflicting commits on main -> node-b must skip FF!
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

	// Setup upstream bare repo + Hub Smart HTTP mirror.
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

	// Push a feature branch from node-mac to the Hub mirror (NOT pushed to upstream).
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

	// 1. Checkout preferring upstream + checking out node-mac's feature ref from relay!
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

	// 2. Fallback to relay when upstream is disallowed (or unreachable), still preserving origin!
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

	// 3. Mismatched expected root commit rejects and cleans up TargetDir!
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

	// 4. Real unreachable upstream triggers automatic fallback to relay while preserving origin.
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

	// Simulate index.lock inside the linked worktree's gitDir.
	lockFile := filepath.Join(probe.GitDir, "index.lock")
	if err := os.WriteFile(lockFile, []byte("locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if busy, op := IsRepoBusy(wtDir); !busy || op != "index_lock" {
		t.Fatalf("IsRepoBusy(worktree) = (%v, %q), want (true, index_lock)", busy, op)
	}
	_ = os.Remove(lockFile)
}
