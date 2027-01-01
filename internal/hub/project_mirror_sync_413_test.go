package hub

import (
	"bot-hub/internal/project"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsPayloadTooLargeError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"sentinel", project.ErrPayloadTooLarge, true},
		{"wrapped sentinel", fmt.Errorf("push failed: %w", project.ErrPayloadTooLarge), true},
		{"error code", &project.Error{Code: project.ErrCodePayloadTooLarge, Message: "too big"}, true},
		{"git returned 413", errors.New("error: RPC failed; HTTP 413 curl 22 The requested URL returned error: 413"), true},
		{"request entity too large", errors.New("413 Request Entity Too Large"), true},
		{"payload too large text", errors.New("payload too large"), true},
		{"exceeds max size", errors.New("request body exceeds maximum allowed size"), true},
		{"standalone 413", errors.New("server replied with status: 413"), true},
		{"sha containing 413", errors.New("commit deadbeef413cafe1234 rejected"), false},
		{"not found 404", errors.New("HTTP 404 not found"), false},
		{"internal 500", errors.New("HTTP 500 internal server error"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPayloadTooLargeError(tc.err); got != tc.want {
				t.Fatalf("isPayloadTooLargeError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestPush413BackoffAndDigestReset(t *testing.T) {
	h := &Hub{}
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	key := push413PeerKey("https://peer-a.example.com", "proj-big")
	otherPeerKey := push413PeerKey("https://peer-b.example.com", "proj-big")
	digestA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	digestC := "cccccccccccccccccccccccccccccccccccccccc"
	err413 := errors.New("RPC failed; HTTP 413 Request Entity Too Large")

	if h.shouldSuppressPush413(key, digestA, t0) {
		t.Fatal("expected initial push not to be suppressed")
	}

	// Attempt 1 -> 5m backoff. Unrelated digest changes must NOT reset backoff.
	h.recordPush413Failure(key, "proj-big", digestA, t0, err413)
	if !h.shouldSuppressPush413(key, digestA, t0.Add(4*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 5m backoff after 1st 413")
	}
	if !h.shouldSuppressPush413(key, digestB, t0.Add(2*time.Minute)) {
		t.Fatal("expected unrelated digest change NOT to reset 5m backoff")
	}
	// Separate peer for the same project must NOT be affected.
	if h.shouldSuppressPush413(otherPeerKey, digestA, t0.Add(2*time.Minute)) {
		t.Fatal("expected backoff to be scoped per (peer, projectID)")
	}
	if h.shouldSuppressPush413(key, digestB, t0.Add(5*time.Minute)) {
		t.Fatal("expected retry allowed after 5m backoff")
	}

	// Attempt 2 with a different digest -> MUST escalate to 30m (not reset to 1/5m).
	t1 := t0.Add(5 * time.Minute)
	h.recordPush413Failure(key, "proj-big", digestB, t1, err413)
	if !h.shouldSuppressPush413(key, digestC, t1.Add(29*time.Minute+59*time.Second)) {
		t.Fatal("expected suppression during 30m backoff even when digest changes")
	}
	if h.shouldSuppressPush413(key, digestC, t1.Add(30*time.Minute)) {
		t.Fatal("expected retry allowed after 30m backoff")
	}

	// Attempt 3 -> suppressed.
	t2 := t1.Add(30 * time.Minute)
	h.recordPush413Failure(key, "proj-big", digestC, t2, err413)
	if !h.shouldSuppressPush413(key, digestC, t2.Add(24*time.Hour)) {
		t.Fatal("expected indefinite suppression for same digest after 3rd 413")
	}
	// Unrelated digest change inside reset window must stay suppressed.
	if !h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter-time.Second)) {
		t.Fatal("expected unrelated digest change within reset window to stay suppressed")
	}
	// After reset window elapses with a changed digest, allow a probe retry.
	if h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter)) {
		t.Fatal("expected probe retry allowed after reset window when digest changed")
	}

	// Explicit clear after success lifts suppression and resets attempt counter.
	h.recordPush413Failure(key, "proj-big", digestA, t2.Add(push413ResetAfter+time.Second), err413)
	h.clearPush413Backoff(key)
	if h.shouldSuppressPush413(key, digestA, t2.Add(push413ResetAfter+2*time.Second)) {
		t.Fatal("expected clearPush413Backoff to lift suppression")
	}
}

func TestPush413ChurnAcrossDigestsEnforcesCooldown(t *testing.T) {
	h := &Hub{}
	t0 := time.Date(2027, 1, 1, 16, 0, 0, 0, time.UTC)
	key := "peer:predator:pebble:mac-mini"
	d1 := "1111111111111111111111111111111111111111"
	d2 := "2222222222222222222222222222222222222222"
	d3 := "3333333333333333333333333333333333333333"
	d4 := "4444444444444444444444444444444444444444"
	err413 := errors.New("RPC failed; HTTP 413 Request Entity Too Large")

	// 1st 413 on d1 enforces 5m backoff even if digest churns to d2.
	h.recordPush413Failure(key, "pebble", d1, t0, err413)
	if !h.shouldSuppressPush413(key, d2, t0.Add(30*time.Second)) {
		t.Fatal("expected rapid digest churn d1->d2 to remain suppressed during 5m backoff")
	}
	if h.shouldSuppressPush413(key, d2, t0.Add(push413FirstBackoff)) {
		t.Fatal("expected probe allowed once 5m backoff elapses")
	}
	// 2nd 413 on d2 escalates to 30m backoff even when digest churns to d3.
	t1 := t0.Add(push413FirstBackoff)
	h.recordPush413Failure(key, "pebble", d2, t1, err413)
	if !h.shouldSuppressPush413(key, d3, t1.Add(10*time.Minute)) {
		t.Fatal("expected cross-digest churn to remain suppressed during 30m backoff")
	}
	if h.shouldSuppressPush413(key, d3, t1.Add(push413SecondBackoff)) {
		t.Fatal("expected probe allowed once 30m backoff elapses")
	}
	// 3rd 413 on d3 suppresses across further digest churn until reset window elapses.
	t2 := t1.Add(push413SecondBackoff)
	h.recordPush413Failure(key, "pebble", d3, t2, err413)
	if !h.shouldSuppressPush413(key, d4, t2.Add(push413ResetAfter-time.Minute)) {
		t.Fatal("expected escalated suppression to hold across d3->d4 during reset window")
	}
	if h.shouldSuppressPush413(key, d4, t2.Add(push413ResetAfter)) {
		t.Fatal("expected probe allowed after reset window elapses on changed digest")
	}
}

func runTestGitCmdFor413(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestPushProjectMirrorToPeer413SourceDigestIsolationAndHeadsFallback(t *testing.T) {
	ctx := context.Background()
	mirrorsA := project.NewMirrorManager(t.TempDir())
	mirrorPathA, err := mirrorsA.EnsureMirror(ctx, "pebble")
	if err != nil {
		t.Fatal(err)
	}
	hA := &Hub{mirrors: mirrorsA}

	mirrorsB := project.NewMirrorManager(t.TempDir())
	mirrorPathB, err := mirrorsB.EnsureMirror(ctx, "pebble")
	if err != nil {
		t.Fatal(err)
	}

	var receivePackHits atomic.Int32
	smartHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:      mirrorsB,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 64 << 10,
		AutoEnsure:   false,
	})
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			receivePackHits.Add(1)
		}
		smartHTTP.ServeHTTP(w, r)
	}))
	defer srvB.Close()

	// Seed node-a with a small main branch and a bloated wip ref (>192 KiB random data).
	workA := t.TempDir()
	runTestGitCmdFor413(t, workA, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(workA, "main.txt"), []byte("hello main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, workA, "add", "main.txt")
	runTestGitCmdFor413(t, workA, "commit", "-m", "small main")
	mainSHA := runTestGitCmdFor413(t, workA, "rev-parse", "HEAD")

	// Push small main to mirrorA under refs/nodes/node-a/heads/main.
	runTestGitCmdFor413(t, workA, "push", mirrorPathA, "+refs/heads/main:refs/nodes/node-a/heads/main")

	// Create a bloated commit and push it ONLY to refs/nodes/node-a/wip/main.
	runTestGitCmdFor413(t, workA, "checkout", "-b", "bloated")
	big := make([]byte, 192<<10)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workA, "artifact.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, workA, "add", "artifact.bin")
	runTestGitCmdFor413(t, workA, "commit", "-m", "bloated wip")
	runTestGitCmdFor413(t, workA, "push", mirrorPathA, "+refs/heads/bloated:refs/nodes/node-a/wip/main")

	// Push mirror from A to B: full push hits 413, fallback pushes essential heads/main,
	// and B has zero leftover tmp_objdir/tmp_pack files.
	pushErr := hA.PushProjectMirrorToPeerID(ctx, "peer-b", srvB.URL, "", "pebble", project.DefaultRefNamespace, "node-a")
	if pushErr == nil || !isPayloadTooLargeError(pushErr) {
		t.Fatalf("expected HTTP 413 push error, got %v", pushErr)
	}
	gotMainSHA := runTestGitCmdFor413(t, mirrorPathB, "rev-parse", "--verify", "refs/nodes/node-a/heads/main")
	if gotMainSHA != mainSHA {
		t.Fatalf("expected degraded fallback to sync heads/main=%s, got %s", mainSHA, gotMainSHA)
	}
	if cnt, sz := project.InspectMirrorTmpArtifacts(mirrorPathB); cnt != 0 || sz != 0 {
		t.Fatalf("expected zero leftover tmp artifacts on mirrorB after 413, got count=%d bytes=%d", cnt, sz)
	}

	hitsAfterFirst := receivePackHits.Load()
	// Now mutate an UNRELATED node namespace (node-b) in mirrorA.
	workB := t.TempDir()
	runTestGitCmdFor413(t, workB, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(workB, "other.txt"), []byte("other node\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, workB, "add", "other.txt")
	runTestGitCmdFor413(t, workB, "commit", "-m", "other node commit")
	runTestGitCmdFor413(t, workB, "push", mirrorPathA, "+refs/heads/main:refs/nodes/node-b/heads/main")
	hA.InvalidateMirrorDigest("pebble")

	// Retrying node-a push to peer-b MUST remain suppressed because node-a's own prefix digest did not change!
	pushErr2 := hA.PushProjectMirrorToPeerID(ctx, "peer-b", srvB.URL, "", "pebble", project.DefaultRefNamespace, "node-a")
	if pushErr2 == nil || !strings.Contains(pushErr2.Error(), "suppressed after HTTP 413") {
		t.Fatalf("expected node-a push to remain suppressed after unrelated node-b update, got %v", pushErr2)
	}
	if receivePackHits.Load() != hitsAfterFirst {
		t.Fatalf("expected zero additional git-receive-pack requests while suppressed, hits %d -> %d", hitsAfterFirst, receivePackHits.Load())
	}
}

func TestSyncMirrorRefsFromPeerAbortedCleansOrphanTmpPack(t *testing.T) {
	ctx := context.Background()
	mirrors := project.NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "abort-fetch")
	if err != nil {
		t.Fatal(err)
	}

	// Pre-existing tmp_pack should be untouched; newly created orphan during a failed fetch must be removed.
	packDir := filepath.Join(mirrorPath, "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	preExisting := filepath.Join(packDir, "tmp_pack_preexisting")
	if err := os.WriteFile(preExisting, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Serve a peer smart-HTTP endpoint that creates a simulated orphan tmp_pack
	// (mimicking an interrupted git index-pack) and then drops the connection.
	orphanPath := filepath.Join(packDir, "tmp_pack_created_mid_fetch")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = os.WriteFile(orphanPath, []byte("partial-pack-bytes"), 0o644)
		http.Error(w, "upstream aborted", http.StatusBadGateway)
	}))
	defer srv.Close()

	baseEnv := append(filterMirrorGitEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0")
	_, _, _, fetchErr := syncMirrorRefsSafelyFromPeer(ctx, mirrorPath, srv.URL+"/api/git/abort-fetch.git", project.DefaultRefNamespace, "self-node", "", baseEnv)
	if fetchErr == nil {
		t.Fatal("expected fetch error from failing peer")
	}
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("expected orphan tmp_pack created during failed fetch to be cleaned, stat err = %v", err)
	}
	if _, err := os.Stat(preExisting); err != nil {
		t.Fatalf("expected pre-existing tmp_pack preserved, stat err = %v", err)
	}
}

func TestSyncMirrorRefsFromPeerTimeoutCleansTmpAndFallsBackToEssentialRefs(t *testing.T) {
	ctx := context.Background()
	peerMirrors := project.NewMirrorManager(t.TempDir())
	peerMirrorPath, err := peerMirrors.EnsureMirror(ctx, "timeout-fallback")
	if err != nil {
		t.Fatal(err)
	}
	localMirrors := project.NewMirrorManager(t.TempDir())
	localMirrorPath, err := localMirrors.EnsureMirror(ctx, "timeout-fallback")
	if err != nil {
		t.Fatal(err)
	}

	// Seed peer mirror with essential refs (heads, tags, upstream) and non-essential refs (wip, tasks).
	work := t.TempDir()
	runTestGitCmdFor413(t, work, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "app.txt")
	runTestGitCmdFor413(t, work, "commit", "-m", "main commit")
	mainSHA := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")

	runTestGitCmdFor413(t, work, "checkout", "-b", "wip-branch")
	if err := os.WriteFile(filepath.Join(work, "huge.bin"), bytes.Repeat([]byte("W"), 64<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "huge.bin")
	runTestGitCmdFor413(t, work, "commit", "-m", "bloated wip commit")
	wipSHA := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")

	runTestGitCmdFor413(t, work, "push", peerMirrorPath,
		"+"+mainSHA+":refs/nodes/peer-node/heads/main",
		"+"+mainSHA+":refs/nodes/peer-node/tags/v1.0.0",
		"+"+mainSHA+":refs/upstream/heads/main",
		"+"+wipSHA+":refs/nodes/peer-node/wip/main",
		"+"+wipSHA+":refs/nodes/peer-node/tasks/checkpoints/tsk_1",
	)

	// Serve peer mirror: first upload-pack (monolithic fetch) stalls past caller deadline
	// and simulates an orphaned tmp_pack_* created mid-transfer; subsequent essential-refs
	// fallback fetch succeeds immediately.
	smartHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    peerMirrors,
		PathPrefix: "/api/git/",
	})
	orphanPath := filepath.Join(localMirrorPath, "objects", "pack", "tmp_pack_timeout_orphan")
	var uploadCalls atomic.Int32
	stopStall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-upload-pack") && uploadCalls.Add(1) == 1 {
			_ = os.WriteFile(orphanPath, []byte("partial-pack-on-timeout"), 0o644)
			select {
			case <-r.Context().Done():
			case <-stopStall:
			}
			return
		}
		smartHTTP.ServeHTTP(w, r)
	}))
	defer func() {
		close(stopStall)
		srv.CloseClientConnections()
		srv.Close()
	}()

	baseEnv := append(filterMirrorGitEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0")
	timeoutCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()

	skip, _, updated, fetchErr := syncMirrorRefsSafelyFromPeer(
		timeoutCtx,
		localMirrorPath,
		srv.URL+"/api/git/timeout-fallback.git",
		project.DefaultRefNamespace,
		"self-node",
		"",
		baseEnv,
	)
	if skip {
		t.Fatal("expected skip=false")
	}
	if fetchErr == nil {
		t.Fatal("expected timeout error from full fetch so caller engages backoff")
	}
	if !updated {
		t.Fatal("expected degraded essential-refs fallback to report updated=true")
	}
	// Orphan tmp_pack_* created during the timed-out fetch must be cleaned immediately.
	if cnt, sz := project.InspectMirrorTmpArtifacts(localMirrorPath); cnt != 0 || sz != 0 {
		t.Fatalf("expected zero leftover mirror tmp artifacts after timeout, got count=%d bytes=%d", cnt, sz)
	}
	// Essential refs must be synced.
	for _, ref := range []string{
		"refs/nodes/peer-node/heads/main",
		"refs/nodes/peer-node/tags/v1.0.0",
		"refs/upstream/heads/main",
	} {
		got := runTestGitCmdFor413(t, localMirrorPath, "rev-parse", "--verify", ref)
		if got != mainSHA {
			t.Fatalf("essential ref %s = %s, want %s", ref, got, mainSHA)
		}
	}
	// Non-essential wip/ and tasks/ refs must be skipped by degraded fallback.
	for _, skippedRef := range []string{
		"refs/nodes/peer-node/wip/main",
		"refs/nodes/peer-node/tasks/checkpoints/tsk_1",
	} {
		if _, _, err := runMirrorGitCmd(ctx, localMirrorPath, baseEnv, "", "rev-parse", "--verify", skippedRef); err == nil {
			t.Fatalf("non-essential ref %s should not be fetched during degraded fallback", skippedRef)
		}
	}
}
