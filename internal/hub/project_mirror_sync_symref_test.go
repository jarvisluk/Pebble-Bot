package hub

import (
	"bot-hub/internal/project"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncMirrorRefsSafelyFromPeerWithUpstreamHeadSymref(t *testing.T) {
	ctx := context.Background()
	peerMirrors := project.NewMirrorManager(filepath.Join(t.TempDir(), "peer-mirrors"))
	localMirrors := project.NewMirrorManager(filepath.Join(t.TempDir(), "local-mirrors"))
	peerMirrorPath, err := peerMirrors.EnsureMirror(ctx, "pebble-kit")
	if err != nil {
		t.Fatal(err)
	}
	localMirrorPath, err := localMirrors.EnsureMirror(ctx, "pebble-kit")
	if err != nil {
		t.Fatal(err)
	}

	// Build two sequential commits on main in a seed repo.
	work := t.TempDir()
	runTestGitCmdFor413(t, work, "init", "-b", "main")
	runTestGitCmdFor413(t, work, "config", "user.name", "Test")
	runTestGitCmdFor413(t, work, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "a.txt")
	runTestGitCmdFor413(t, work, "commit", "-m", "v1")
	v1SHA := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")

	// Seed local mirror at v1 with refs/upstream/HEAD -> refs/upstream/heads/main (exact production layout).
	runTestGitCmdFor413(t, work, "push", localMirrorPath, "+"+v1SHA+":refs/upstream/heads/main")
	runTestGitCmdFor413(t, localMirrorPath, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/main")

	// Advance commit to v2 + tag v0.14.9 and push to peer mirror, also with refs/upstream/HEAD symref.
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "a.txt")
	runTestGitCmdFor413(t, work, "commit", "-m", "v2")
	v2SHA := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")
	runTestGitCmdFor413(t, work, "push", peerMirrorPath,
		"+"+v2SHA+":refs/upstream/heads/main",
		"+"+v2SHA+":refs/upstream/tags/v0.14.9",
		"+"+v2SHA+":refs/nodes/peer-node/heads/main",
	)
	runTestGitCmdFor413(t, peerMirrorPath, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/main")

	smartHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:    peerMirrors,
		PathPrefix: "/api/git/",
	})
	srv := httptest.NewServer(smartHTTP)
	defer srv.Close()

	baseEnv := append(filterMirrorGitEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0")

	// Round 1: must NOT fail with "fatal: multiple updates for 'refs/upstream/heads/main' (including one via symref 'refs/upstream/HEAD')".
	skip, rejected, updated, syncErr := syncMirrorRefsSafelyFromPeer(
		ctx,
		localMirrorPath,
		srv.URL+"/api/git/pebble-kit.git",
		project.DefaultRefNamespace,
		"self-node",
		"",
		baseEnv,
	)
	if syncErr != nil {
		t.Fatalf("syncMirrorRefsSafelyFromPeer failed: %v", syncErr)
	}
	if skip || rejected != 0 || !updated {
		t.Fatalf("unexpected sync result: skip=%v rejected=%d updated=%v", skip, rejected, updated)
	}

	// Verify refs/upstream/heads/main and tag updated, and refs/upstream/HEAD stayed a valid symref.
	if got := runTestGitCmdFor413(t, localMirrorPath, "rev-parse", "--verify", "refs/upstream/heads/main"); got != v2SHA {
		t.Fatalf("refs/upstream/heads/main = %s, want %s", got, v2SHA)
	}
	if got := runTestGitCmdFor413(t, localMirrorPath, "rev-parse", "--verify", "refs/upstream/tags/v0.14.9"); got != v2SHA {
		t.Fatalf("refs/upstream/tags/v0.14.9 = %s, want %s", got, v2SHA)
	}
	sym := runTestGitCmdFor413(t, localMirrorPath, "symbolic-ref", "refs/upstream/HEAD")
	if sym != "refs/upstream/heads/main" {
		t.Fatalf("refs/upstream/HEAD symref = %q, want refs/upstream/heads/main", sym)
	}

	// Rounds 2 & 3: multi-round convergence must report updated=false with zero errors.
	for round := 2; round <= 3; round++ {
		_, rej, upd, err := syncMirrorRefsSafelyFromPeer(
			ctx,
			localMirrorPath,
			srv.URL+"/api/git/pebble-kit.git",
			project.DefaultRefNamespace,
			"self-node",
			"",
			baseEnv,
		)
		if err != nil {
			t.Fatalf("round %d failed: %v", round, err)
		}
		if rej != 0 || upd {
			t.Fatalf("round %d expected converged (rej=0, updated=false), got rej=%d updated=%v", round, rej, upd)
		}
	}
}

func TestReconcileStagedMirrorRefsSkipsSymrefsAndHealsDetachedUpstreamHead(t *testing.T) {
	ctx := context.Background()
	mirrors := project.NewMirrorManager(filepath.Join(t.TempDir(), "mirrors"))
	mirrorPath, err := mirrors.EnsureMirror(ctx, "heal-proj")
	if err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	runTestGitCmdFor413(t, work, "init", "-b", "main")
	runTestGitCmdFor413(t, work, "config", "user.name", "Test")
	runTestGitCmdFor413(t, work, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "f.txt")
	runTestGitCmdFor413(t, work, "commit", "-m", "c1")
	c1 := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(work, "f.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitCmdFor413(t, work, "add", "f.txt")
	runTestGitCmdFor413(t, work, "commit", "-m", "c2")
	c2 := runTestGitCmdFor413(t, work, "rev-parse", "HEAD")

	// Simulate a dirty mirror where refs/upstream/HEAD was accidentally written as a detached regular ref.
	runTestGitCmdFor413(t, work, "push", mirrorPath, "+"+c1+":refs/upstream/heads/main")
	runTestGitCmdFor413(t, mirrorPath, "update-ref", "--no-deref", "refs/upstream/HEAD", c1)
	if _, _, symErr := runMirrorGitCmd(ctx, mirrorPath, os.Environ(), "", "symbolic-ref", "-q", "refs/upstream/HEAD"); symErr == nil {
		t.Fatal("expected refs/upstream/HEAD to start detached")
	}

	// Stage BOTH upstream/HEAD and upstream/heads/main (simulating legacy staging pollution).
	stagePrefix := "refs/pebble-staging/s999"
	runTestGitCmdFor413(t, work, "push", mirrorPath,
		"+"+c2+":"+stagePrefix+"/upstream/HEAD",
		"+"+c2+":"+stagePrefix+"/upstream/heads/main",
	)

	// Verify helper rejects HEAD paths explicitly.
	if isEssentialMirrorRef("refs/upstream/HEAD", project.DefaultRefNamespace) {
		t.Fatal("isEssentialMirrorRef must reject refs/upstream/HEAD")
	}
	if _, ok := essentialMirrorStageRefspec("refs/upstream/HEAD", project.DefaultRefNamespace, stagePrefix); ok {
		t.Fatal("essentialMirrorStageRefspec must reject refs/upstream/HEAD")
	}

	baseEnv := append(filterMirrorGitEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0")
	rejected, updated, recErr := reconcileStagedMirrorRefs(ctx, mirrorPath, stagePrefix, project.DefaultRefNamespace, "self-node", baseEnv)
	if recErr != nil {
		t.Fatalf("reconcileStagedMirrorRefs failed: %v", recErr)
	}
	if rejected != 0 || !updated {
		t.Fatalf("expected rejected=0 updated=true, got rejected=%d updated=%v", rejected, updated)
	}

	if got := runTestGitCmdFor413(t, mirrorPath, "rev-parse", "--verify", "refs/upstream/heads/main"); got != c2 {
		t.Fatalf("refs/upstream/heads/main = %s, want %s", got, c2)
	}
	// Detached refs/upstream/HEAD must have been self-healed back to a symref.
	sym := strings.TrimSpace(runTestGitCmdFor413(t, mirrorPath, "symbolic-ref", "refs/upstream/HEAD"))
	if sym != "refs/upstream/heads/main" {
		t.Fatalf("expected self-healed refs/upstream/HEAD -> refs/upstream/heads/main, got %q", sym)
	}
}
