package syncstress

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/project"
	"bot-hub/internal/worktree"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type gitNode struct {
	id       string
	dir      string
	repoDir  string
	stateDir string
	locker   *worktree.Locker
}

func initSeedGitRepo(ctx context.Context, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if _, err := worktree.RunGit(ctx, dir, nil, "init", "-b", "main"); err != nil {
		if _, err2 := worktree.RunGit(ctx, dir, nil, "init"); err2 != nil {
			return "", err2
		}
		_, _ = worktree.RunGit(ctx, dir, nil, "checkout", "-B", "main")
	}
	_, _ = worktree.RunGit(ctx, dir, nil, "config", "user.name", "Pebble Stress")
	_, _ = worktree.RunGit(ctx, dir, nil, "config", "user.email", "stress@pebble.local")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Pebble Sync Stress Repo\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "check.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		return "", err
	}
	if _, err := worktree.RunGit(ctx, dir, nil, "add", "-A"); err != nil {
		return "", err
	}
	if _, err := worktree.RunGit(ctx, dir, nil, "commit", "-m", "chore: initial seed commit"); err != nil {
		return "", err
	}
	rootSHA, err := worktree.RunGit(ctx, dir, nil, "rev-parse", "HEAD")
	return strings.TrimSpace(rootSHA), err
}

func cloneGitNode(ctx context.Context, id, baseDir, seedRepo string) (*gitNode, error) {
	nodeDir := filepath.Join(baseDir, id)
	repoDir := filepath.Join(nodeDir, "repo")
	stateDir := filepath.Join(nodeDir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, err
	}
	if _, err := worktree.RunGit(ctx, baseDir, nil, "clone", "--quiet", seedRepo, repoDir); err != nil {
		return nil, fmt.Errorf("clone for %s: %w", id, err)
	}
	_, _ = worktree.RunGit(ctx, repoDir, nil, "config", "user.name", "Pebble "+id)
	_, _ = worktree.RunGit(ctx, repoDir, nil, "config", "user.email", id+"@pebble.local")
	return &gitNode{
		id:       id,
		dir:      nodeDir,
		repoDir:  repoDir,
		stateDir: stateDir,
		locker:   worktree.NewLocker(),
	}, nil
}

// startChaosMirrorServer launches a real project.SmartHTTPHandler backed by a
// bare MirrorManager, wrapped by a ChaosController-aware HTTP gate so partitions,
// latency, and byte transfers are accurately injected and accounted for.
func startChaosMirrorServer(ctx context.Context, mirrorsDir, projectID string, chaos *ChaosController) (*project.MirrorManager, *httptest.Server, string, error) {
	mgr := project.NewMirrorManager(mirrorsDir)
	if _, err := mgr.EnsureMirror(ctx, projectID); err != nil {
		return nil, nil, "", err
	}
	smart := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/git/",
		AutoEnsure: true,
	})
	gate := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		src := strings.TrimSpace(r.Header.Get("X-Pebble-Stress-Node"))
		if src == "" {
			src = "git-client"
		}
		if chaos != nil {
			chaos.requestsTotal.Add(1)
			if chaos.IsPartitioned(src, "mirror-hub") {
				chaos.requestsPartition.Add(1)
				http.Error(w, ErrChaosPartitioned.Error(), http.StatusServiceUnavailable)
				return
			}
			delay, reordered := chaos.sampleDelay()
			if reordered {
				chaos.requestsReordered.Add(1)
			}
			if err := sleepWithContext(r.Context(), delay); err != nil {
				return
			}
			if r.ContentLength > 0 {
				chaos.bytesSent.Add(r.ContentLength)
			}
		}
		cw := &countingHTTPResponseWriter{ResponseWriter: w, chaos: chaos}
		smart.ServeHTTP(cw, r)
	})
	srv := httptest.NewServer(gate)
	mirrorURL := srv.URL + "/git/" + projectID + ".git"
	return mgr, srv, mirrorURL, nil
}

type countingHTTPResponseWriter struct {
	http.ResponseWriter
	chaos *ChaosController
}

func (w *countingHTTPResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 && w.chaos != nil {
		w.chaos.bytesReceived.Add(int64(n))
	}
	return n, err
}

func hashNodeMirrorRefs(ctx context.Context, repoDir, refPrefix string) (string, map[string]string, error) {
	out, err := worktree.RunGit(ctx, repoDir, nil, "for-each-ref", "--format=%(refname) %(objectname)", refPrefix)
	if err != nil {
		return "", nil, err
	}
	refs := make(map[string]string)
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) == 2 {
			refs[parts[0]] = parts[1]
			lines = append(lines, parts[0]+" "+parts[1])
		}
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:]), refs, nil
}

// RunGitWorktreeConcurrentSync exercises Plane 3 across 3 nodes creating
// concurrent isolated worktrees via worktree.Prepare, committing and authoring
// dirty uncommitted edits (+x scripts, new/modified/deleted files), syncing
// branch refs via project.PushNodeRefs/FetchNodeRefs over SmartHTTP Mirror and
// dirty working trees via anonymous eventlog GitSnapshot packs.
func RunGitWorktreeConcurrentSync(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	worktreesPerNode := 2
	if cfg.Profile == ProfileStandard {
		worktreesPerNode = 3
	} else if cfg.Profile == ProfileHeavy {
		worktreesPerNode = 5
	}
	res := ScenarioResult{
		Name:      "git_worktree_concurrent_sync",
		Plane:     PlaneGitWorktree,
		Topology:  TopologyStar,
		NodeCount: 3,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 301,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(64)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:       res.Seed,
		LatencyMin: 500 * time.Microsecond,
		LatencyMax: 2 * time.Millisecond,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-git-wt-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	seedRepo := filepath.Join(baseDir, "seed-repo")
	rootCommit, err := initSeedGitRepo(ctx, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	projectID := "pebble-stress-proj"
	_, srv, mirrorURL, err := startChaosMirrorServer(ctx, filepath.Join(baseDir, "mirrors"), projectID, chaos)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer srv.Close()

	nodes := make([]*gitNode, 0, 3)
	for i := 0; i < 3; i++ {
		n, nErr := cloneGitNode(ctx, fmt.Sprintf("git-node-%d", i+1), baseDir, seedRepo)
		if nErr != nil {
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}

	type dirtyRecord struct {
		ownerNode  *gitNode
		wtPath     string
		branch     string
		packBytes  []byte
		snap       eventlog.GitSnapshot
		sourceHash string
	}
	var dirtyRecs []*dirtyRecord
	var mu sync.Mutex
	var ops int64

	// Concurrently prepare isolated worktrees on all 3 nodes, commit, add dirty uncommitted
	// edits (including +x scripts), push refs to mirror, and export GitSnapshot packs.
	var wg sync.WaitGroup
	var firstErr error
	setErr := func(e error) {
		if e == nil {
			return
		}
		mu.Lock()
		if firstErr == nil {
			firstErr = e
		}
		mu.Unlock()
	}

	for _, n := range nodes {
		wg.Add(1)
		go func(node *gitNode) {
			defer wg.Done()
			for w := 0; w < worktreesPerNode; w++ {
				taskID := fmt.Sprintf("tsk_wt_%s_%02d", node.id, w)
				prep, pErr := worktree.Prepare(ctx, node.locker, worktree.PrepareRequest{
					TaskID:    taskID,
					StateDir:  node.stateDir,
					BaseDir:   node.repoDir,
					Isolation: worktree.IsolationWorktree,
					Title:     fmt.Sprintf("wt-%s-%d", node.id, w),
				})
				if pErr != nil {
					setErr(fmt.Errorf("prepare %s: %w", taskID, pErr))
					return
				}

				// 1. Committed change inside isolated worktree.
				committedRel := fmt.Sprintf("pkg/%s_wt_%02d.go", node.id, w)
				committedAbs := filepath.Join(prep.WorktreePath, filepath.FromSlash(committedRel))
				_ = os.MkdirAll(filepath.Dir(committedAbs), 0o755)
				_ = os.WriteFile(committedAbs, []byte(fmt.Sprintf("package pkg\n// from %s wt %d\n", node.id, w)), 0o644)
				if _, gErr := worktree.RunGit(ctx, prep.WorktreePath, nil, "add", "-A"); gErr != nil {
					setErr(gErr)
					return
				}
				if _, gErr := worktree.RunGit(ctx, prep.WorktreePath, nil, "commit", "-m", "feat: "+taskID); gErr != nil {
					setErr(gErr)
					return
				}

				// 2. Uncommitted dirty changes: new file + executable script (never committed).
				dirtyRel := fmt.Sprintf("dirty/%s_wt_%02d.sh", node.id, w)
				dirtyAbs := filepath.Join(prep.WorktreePath, filepath.FromSlash(dirtyRel))
				_ = os.MkdirAll(filepath.Dir(dirtyAbs), 0o755)
				_ = os.WriteFile(dirtyAbs, []byte(fmt.Sprintf("#!/bin/sh\necho dirty-%s-%d\n", node.id, w)), 0o755)

				// Capture anonymous snapshot + pack without mutating the worktree HEAD or index.
				tSnap := time.Now()
				snap, sErr := eventlog.CreateGitSnapshot(ctx, prep.WorktreePath, "syncstress dirty snapshot "+taskID)
				if sErr != nil {
					setErr(sErr)
					return
				}
				var packBuf bytes.Buffer
				if eErr := eventlog.ExportGitPack(ctx, prep.WorktreePath, snap.CommitSHA, rootCommit, &packBuf); eErr != nil {
					setErr(eErr)
					return
				}
				lat.Record(time.Since(tSnap))
				srcHash, _, _ := HashDirectoryContents(prep.WorktreePath)

				mu.Lock()
				dirtyRecs = append(dirtyRecs, &dirtyRecord{
					ownerNode:  node,
					wtPath:     prep.WorktreePath,
					branch:     prep.Branch,
					packBytes:  packBuf.Bytes(),
					snap:       snap,
					sourceHash: srcHash,
				})
				ops += 2
				mu.Unlock()
			}

			// Push all node refs (including worktree branches) to SmartHTTP Mirror.
			tPush := time.Now()
			_, pushErr := project.PushNodeRefs(ctx, project.PushOptions{
				Dir:          node.repoDir,
				NodeID:       node.id,
				RemoteName:   "pebble-sync",
				RemoteURL:    mirrorURL,
				RefNamespace: project.DefaultRefNamespace,
				ExpectedRoot: rootCommit,
			})
			lat.Record(time.Since(tPush))
			setErr(pushErr)
		}(n)
	}
	wg.Wait()
	if firstErr != nil {
		res.Error = firstErr.Error()
	}

	// Fetch mirror refs on all 3 nodes + restore each node's dirty worktree snapshot on a peer.
	rounds := 1
	for _, n := range nodes {
		tFetch := time.Now()
		_, fErr := project.FetchNodeRefs(ctx, project.FetchOptions{
			Dir:          n.repoDir,
			SelfNodeID:   n.id,
			RemoteName:   "pebble-sync",
			RemoteURL:    mirrorURL,
			RefNamespace: project.DefaultRefNamespace,
			SkipUpstream: true,
		})
		lat.Record(time.Since(tFetch))
		if fErr != nil && res.Error == "" {
			res.Error = fErr.Error()
		}
	}

	// Restore every dirty worktree pack onto the next peer node and verify byte+perm equality.
	dirtyMismatches := 0
	dirtyExecMissing := 0
	for i, dr := range dirtyRecs {
		peer := nodes[(i+1)%len(nodes)]
		restoreDir := filepath.Join(peer.stateDir, "restored-wt", fmt.Sprintf("wt-%02d", i))
		tRest := time.Now()
		restSnap, rErr := eventlog.RestoreGitPackToWorktree(ctx, peer.repoDir, bytes.NewReader(dr.packBytes), restoreDir)
		lat.Record(time.Since(tRest))
		if rErr != nil {
			dirtyMismatches++
			if res.Error == "" {
				res.Error = fmt.Sprintf("restore pack to %s: %v", peer.id, rErr)
			}
			continue
		}
		if restSnap.TreeSHA != dr.snap.TreeSHA {
			dirtyMismatches++
		}
		restHash, restFiles, _ := HashDirectoryContents(restoreDir)
		if restHash != dr.sourceHash {
			dirtyMismatches++
		}
		if runtime.GOOS != "windows" {
			for rel, d := range restFiles {
				if strings.HasPrefix(rel, "dirty/") && strings.HasSuffix(rel, ".sh") && !d.Executable {
					dirtyExecMissing++
				}
			}
		}
		if cfg.WorktreeSyncHook != nil {
			if hErr := cfg.WorktreeSyncHook(ctx, dr.ownerNode.id, peer.id, dr.wtPath); hErr != nil && res.Error == "" {
				res.Error = hErr.Error()
			}
		}
	}

	// Steady-state check: 2 consecutive fetch rounds must report 0 updated refs.
	steadyRounds := 2
	var steadyTransfers int64
	for sr := 0; sr < steadyRounds; sr++ {
		for _, n := range nodes {
			fr, fErr := project.FetchNodeRefs(ctx, project.FetchOptions{
				Dir:          n.repoDir,
				SelfNodeID:   n.id,
				RemoteName:   "pebble-sync",
				RemoteURL:    mirrorURL,
				RefNamespace: project.DefaultRefNamespace,
				SkipUpstream: true,
			})
			if fErr != nil && res.Error == "" {
				res.Error = fErr.Error()
			}
			if fr != nil {
				steadyTransfers += int64(len(fr.UpdatedRefs))
			}
		}
	}

	// Compare mirror refs across all nodes.
	hashes := make(map[string]string, len(nodes))
	expectedTotalBranches := 3 * (1 + worktreesPerNode) // main + worktree branches per node
	missingBranches := 0
	for _, n := range nodes {
		// Each node stores its own branches in refs/heads/* and peer branches in project.LocalNodeTrackingBase/<peerID>/heads/*.
		out, _ := worktree.RunGit(ctx, n.repoDir, nil, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", project.LocalNodeTrackingBase)
		canon := make(map[string]string)
		prefix := project.LocalNodeTrackingBase + "/"
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			parts := strings.Fields(line)
			if len(parts) != 2 {
				continue
			}
			ref, sha := parts[0], parts[1]
			if strings.HasPrefix(ref, "refs/heads/") {
				canon[n.id+"/"+strings.TrimPrefix(ref, "refs/heads/")] = sha
			} else if strings.HasPrefix(ref, prefix) {
				rest := strings.TrimPrefix(ref, prefix)
				rest = strings.Replace(rest, "/heads/", "/", 1)
				canon[rest] = sha
			}
		}
		if len(canon) < expectedTotalBranches {
			missingBranches++
		}
		keys := make([]string, 0, len(canon))
		for k := range canon {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(canon[k])
			b.WriteByte('\n')
		}
		s := sha256.Sum256([]byte(b.String()))
		hashes[n.id] = hex.EncodeToString(s[:])
	}

	ic.CheckStrongHashEquality("strong_git_refs_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)
	ic.Check("zero_missing_worktree_branches", missingBranches == 0, "nodesMissingWorktreeBranches=%d (expected >=%d branches)", missingBranches, expectedTotalBranches)
	ic.Check("dirty_worktree_snapshot_exact_parity", dirtyMismatches == 0 && dirtyExecMissing == 0,
		"dirtyMismatches=%d dirtyExecMissing=%d snapshots=%d", dirtyMismatches, dirtyExecMissing, len(dirtyRecs))

	srv.Close()
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, 0, ops, hashes)
	return res
}

// RunGitWorktreePartitionFailover simulates Node A editing an isolated worktree
// (commit + uncommitted dirty edits), syncing before sudden power loss/partition,
// then Node B seamlessly taking over without Node A online (restoring dirty tree,
// inspecting diff, continuing development, and landing to main), followed by
// Node A healing and converging cleanly.
func RunGitWorktreePartitionFailover(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	res := ScenarioResult{
		Name:      "git_worktree_partition_failover",
		Plane:     PlaneGitWorktree,
		Topology:  TopologyStar,
		NodeCount: 2,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 302,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(32)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:             res.Seed,
		EnablePartitions: true,
		EnableHardKill:   true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-git-failover-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	seedRepo := filepath.Join(baseDir, "seed-repo")
	rootCommit, err := initSeedGitRepo(ctx, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	projectID := "pebble-failover-proj"
	_, srv, mirrorURL, err := startChaosMirrorServer(ctx, filepath.Join(baseDir, "mirrors"), projectID, chaos)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer srv.Close()

	nodeA, err := cloneGitNode(ctx, "node-a", baseDir, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	nodeB, err := cloneGitNode(ctx, "node-b", baseDir, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	// Node A prepares an isolated worktree, commits step 1, and authors uncommitted dirty step 2.
	prepA, err := worktree.Prepare(ctx, nodeA.locker, worktree.PrepareRequest{
		TaskID:    "tsk_failover_01",
		StateDir:  nodeA.stateDir,
		BaseDir:   nodeA.repoDir,
		Isolation: worktree.IsolationWorktree,
		Title:     "failover-feature",
	})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = os.WriteFile(filepath.Join(prepA.WorktreePath, "feature_step1.txt"), []byte("step1 committed on nodeA\n"), 0o644)
	_, _ = worktree.RunGit(ctx, prepA.WorktreePath, nil, "add", "-A")
	_, _ = worktree.RunGit(ctx, prepA.WorktreePath, nil, "commit", "-m", "feat: step1 on nodeA")
	_ = os.WriteFile(filepath.Join(prepA.WorktreePath, "feature_step2_dirty.txt"), []byte("step2 uncommitted on nodeA\n"), 0o644)

	// Continuous background sync before Node A crashes: push refs + snapshot pack.
	snapA, err := eventlog.CreateGitSnapshot(ctx, prepA.WorktreePath, "auto-sync before crash")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	var packBuf bytes.Buffer
	if err := eventlog.ExportGitPack(ctx, prepA.WorktreePath, snapA.CommitSHA, rootCommit, &packBuf); err != nil {
		res.Error = err.Error()
		return res
	}
	if _, err := project.PushNodeRefs(ctx, project.PushOptions{
		Dir:          nodeA.repoDir,
		NodeID:       nodeA.id,
		RemoteName:   "pebble-sync",
		RemoteURL:    mirrorURL,
		RefNamespace: project.DefaultRefNamespace,
		ExpectedRoot: rootCommit,
	}); err != nil {
		res.Error = err.Error()
		return res
	}

	// Node A suffers sudden power loss / network isolation!
	chaos.IsolateNode(nodeA.id)
	chaos.RecordHardKill()

	// Node B takes over seamlessly WITHOUT Node A online!
	takeoverStart := time.Now()
	_, err = project.FetchNodeRefs(ctx, project.FetchOptions{
		Dir:          nodeB.repoDir,
		SelfNodeID:   nodeB.id,
		RemoteName:   "pebble-sync",
		RemoteURL:    mirrorURL,
		RefNamespace: project.DefaultRefNamespace,
		SkipUpstream: true,
	})
	if err != nil {
		res.Error = fmt.Sprintf("nodeB fetch during takeover: %v", err)
	}
	takeoverWT := filepath.Join(nodeB.stateDir, "worktrees", "takeover-tsk_failover_01")
	_, err = eventlog.RestoreGitPackToWorktree(ctx, nodeB.repoDir, bytes.NewReader(packBuf.Bytes()), takeoverWT)
	if err != nil {
		res.Error = fmt.Sprintf("nodeB restore worktree pack: %v", err)
	}

	// Verify Node B sees BOTH committed step 1 and uncommitted dirty step 2.
	step1Raw, err1 := os.ReadFile(filepath.Join(takeoverWT, "feature_step1.txt"))
	step2Raw, err2 := os.ReadFile(filepath.Join(takeoverWT, "feature_step2_dirty.txt"))
	takeoverHasBoth := err1 == nil && err2 == nil &&
		string(step1Raw) == "step1 committed on nodeA\n" &&
		string(step2Raw) == "step2 uncommitted on nodeA\n"

	// Node B continues work (step 3) and lands cleanly onto main without Node A!
	_, _ = worktree.RunGit(ctx, takeoverWT, nil, "checkout", "-B", "takeover-branch")
	_ = os.WriteFile(filepath.Join(takeoverWT, "feature_step3_nodeB.txt"), []byte("step3 completed on nodeB\n"), 0o644)
	_, _ = worktree.RunGit(ctx, takeoverWT, nil, "add", "-A")
	_, _ = worktree.RunGit(ctx, takeoverWT, nil, "commit", "-m", "feat: finish failover on nodeB")

	// Land takeover-branch into Node B's main via fast-forward merge, then push to mirror.
	_, _ = worktree.RunGit(ctx, nodeB.repoDir, nil, "merge", "--ff-only", "takeover-branch")
	_, _ = project.PushNodeRefs(ctx, project.PushOptions{
		Dir:          nodeB.repoDir,
		NodeID:       nodeB.id,
		RemoteName:   "pebble-sync",
		RemoteURL:    mirrorURL,
		RefNamespace: project.DefaultRefNamespace,
		ExpectedRoot: rootCommit,
	})
	takeoverMs := round3(float64(time.Since(takeoverStart)) / float64(time.Millisecond))
	lat.Record(time.Since(takeoverStart))

	// Heal Node A and fast-forward Node A's main from mirror.
	chaos.HealAll()
	_, fErr := project.FetchNodeRefs(ctx, project.FetchOptions{
		Dir:             nodeA.repoDir,
		SelfNodeID:      nodeA.id,
		RemoteName:      "pebble-sync",
		RemoteURL:       mirrorURL,
		RefNamespace:    project.DefaultRefNamespace,
		SkipUpstream:    true,
		AutoFastForward: project.AutoFFCleanCurrent,
	})
	if fErr != nil && res.Error == "" {
		res.Error = fErr.Error()
	}

	headA, _ := worktree.RunGit(ctx, nodeA.repoDir, nil, "rev-parse", "main")
	headB, _ := worktree.RunGit(ctx, nodeB.repoDir, nil, "rev-parse", "main")
	treeHashA, _, _ := HashDirectoryContents(nodeA.repoDir)
	treeHashB, _, _ := HashDirectoryContents(nodeB.repoDir)

	// Steady-state 2 extra fetch rounds -> 0 updates.
	var steadyTransfers int64
	for sr := 0; sr < 2; sr++ {
		for _, n := range []*gitNode{nodeA, nodeB} {
			fr, _ := project.FetchNodeRefs(ctx, project.FetchOptions{
				Dir:          n.repoDir,
				SelfNodeID:   n.id,
				RemoteName:   "pebble-sync",
				RemoteURL:    mirrorURL,
				RefNamespace: project.DefaultRefNamespace,
				SkipUpstream: true,
			})
			if fr != nil {
				steadyTransfers += int64(len(fr.UpdatedRefs))
			}
		}
	}

	hashes := map[string]string{
		"node-a": strings.TrimSpace(headA) + "|" + treeHashA,
		"node-b": strings.TrimSpace(headB) + "|" + treeHashB,
	}
	ic.Check("offline_takeover_preserved_committed_and_dirty_work", takeoverHasBoth, "step1OK=%t step2DirtyOK=%t", err1 == nil, err2 == nil)
	ic.CheckStrongHashEquality("strong_main_branch_and_tree_equality", hashes)
	ic.CheckBoundedConvergence(1, cfg.MaxRounds, 2, steadyTransfers)

	srv.Close()
	finalizeScenario(&res, sampler, lat, chaos, ic, 1, 2, steadyTransfers, takeoverMs, 6, hashes)
	return res
}

// RunGitWorktreeHeterogeneousOldNew verifies multi-round convergence between a
// legacy node (pushing only plain branch refs) and a new node (pushing worktree
// branches + WIP shadow refs + strict RootCommit collision protection).
func RunGitWorktreeHeterogeneousOldNew(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	res := ScenarioResult{
		Name:      "git_worktree_heterogeneous_old_new",
		Plane:     PlaneGitWorktree,
		Topology:  TopologyStar,
		NodeCount: 2,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 303,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(32)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:              res.Seed,
		EnableHeteroPeers: true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-git-hetero-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	seedRepo := filepath.Join(baseDir, "seed-repo")
	rootCommit, err := initSeedGitRepo(ctx, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	// Unrelated rogue repo with different root commit to test RootCommit safety guard.
	rogueRepo := filepath.Join(baseDir, "rogue-repo")
	if _, err := initSeedGitRepo(ctx, rogueRepo); err != nil {
		res.Error = err.Error()
		return res
	}
	_ = os.WriteFile(filepath.Join(rogueRepo, "rogue.txt"), []byte("unrelated history\n"), 0o644)
	_, _ = worktree.RunGit(ctx, rogueRepo, nil, "add", "-A")
	_, _ = worktree.RunGit(ctx, rogueRepo, nil, "commit", "--amend", "-m", "rogue root commit")

	projectID := "pebble-hetero-proj"
	_, srv, mirrorURL, err := startChaosMirrorServer(ctx, filepath.Join(baseDir, "mirrors"), projectID, chaos)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer srv.Close()

	oldNode, err := cloneGitNode(ctx, "git-old", baseDir, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	newNode, err := cloneGitNode(ctx, "git-new", baseDir, seedRepo)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	// Old node pushes plain branch without ShadowWIP; New node pushes with ShadowWIP + worktree branch.
	_ = os.WriteFile(filepath.Join(oldNode.repoDir, "legacy_edit.txt"), []byte("legacy\n"), 0o644)
	_, _ = worktree.RunGit(ctx, oldNode.repoDir, nil, "add", "-A")
	_, _ = worktree.RunGit(ctx, oldNode.repoDir, nil, "commit", "-m", "legacy commit")
	_, _ = project.PushNodeRefs(ctx, project.PushOptions{
		Dir:          oldNode.repoDir,
		NodeID:       oldNode.id,
		RemoteName:   "pebble-sync",
		RemoteURL:    mirrorURL,
		RefNamespace: project.DefaultRefNamespace,
		ShadowWIP:    false,
		ExpectedRoot: rootCommit,
	})

	_ = os.WriteFile(filepath.Join(newNode.repoDir, "new_wip.txt"), []byte("new wip untracked\n"), 0o644)
	_, _ = project.PushNodeRefs(ctx, project.PushOptions{
		Dir:              newNode.repoDir,
		NodeID:           newNode.id,
		RemoteName:       "pebble-sync",
		RemoteURL:        mirrorURL,
		RefNamespace:     project.DefaultRefNamespace,
		ShadowWIP:        true,
		IncludeUntracked: true,
		ExpectedRoot:     rootCommit,
	})

	// RootCommit collision guard must reject pushing unrelated repo with expected rootCommit.
	_, roguePushErr := project.PushNodeRefs(ctx, project.PushOptions{
		Dir:          rogueRepo,
		NodeID:       "rogue-node",
		RemoteName:   "pebble-sync",
		RemoteURL:    mirrorURL,
		RefNamespace: project.DefaultRefNamespace,
		ExpectedRoot: rootCommit,
	})
	rootGuardTriggered := roguePushErr != nil

	// Round 1 sync on both old and new nodes.
	for _, n := range []*gitNode{oldNode, newNode} {
		t0 := time.Now()
		_, fErr := project.FetchNodeRefs(ctx, project.FetchOptions{
			Dir:          n.repoDir,
			SelfNodeID:   n.id,
			RemoteName:   "pebble-sync",
			RemoteURL:    mirrorURL,
			RefNamespace: project.DefaultRefNamespace,
			SkipUpstream: true,
		})
		lat.Record(time.Since(t0))
		if fErr != nil && res.Error == "" {
			res.Error = fErr.Error()
		}
	}

	// Rounds 2..5 (4 consecutive rounds): strictly 0 updated refs across heterogeneous peers.
	steadyRounds := 4
	var steadyTransfers int64
	for r := 2; r <= 5; r++ {
		for _, n := range []*gitNode{oldNode, newNode} {
			t0 := time.Now()
			fr, fErr := project.FetchNodeRefs(ctx, project.FetchOptions{
				Dir:          n.repoDir,
				SelfNodeID:   n.id,
				RemoteName:   "pebble-sync",
				RemoteURL:    mirrorURL,
				RefNamespace: project.DefaultRefNamespace,
				SkipUpstream: true,
			})
			lat.Record(time.Since(t0))
			if fErr != nil && res.Error == "" {
				res.Error = fErr.Error()
			}
			if fr != nil {
				steadyTransfers += int64(len(fr.UpdatedRefs))
			}
		}
	}

	oldHash, oldRefs, _ := hashNodeMirrorRefs(ctx, oldNode.repoDir, project.LocalNodeTrackingBase+"/git-new")
	newHash, newRefs, _ := hashNodeMirrorRefs(ctx, newNode.repoDir, project.LocalNodeTrackingBase+"/git-old")
	hashes := map[string]string{
		"git-old-sees-new": oldHash,
		"git-new-sees-old": newHash,
	}

	ic.Check("root_commit_mismatch_rejected", rootGuardTriggered, "roguePushErr=%v", roguePushErr)
	ic.CheckBoundedConvergence(1, cfg.MaxRounds, steadyRounds, steadyTransfers)
	ic.Check("heterogeneous_refs_visible_both_sides", len(oldRefs) > 0 && len(newRefs) > 0, "oldSeesNewRefs=%d (%s) newSeesOldRefs=%d (%s)", len(oldRefs), shortHash(oldHash), len(newRefs), shortHash(newHash))

	srv.Close()
	finalizeScenario(&res, sampler, lat, chaos, ic, 1, steadyRounds, steadyTransfers, 0, 4, hashes)
	return res
}
