package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initTempGitRepo(tb testing.TB, dir, seed string) {
	tb.Helper()
	run := func(args ...string) {
		full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)
		cmd := exec.Command("git", full...)
		if out, err := cmd.CombinedOutput(); err != nil {
			tb.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Stress")
	run("config", "user.email", "stress@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(seed+"\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "chore: init "+seed)
}

func setupPeerMirrorStressEnv(tb testing.TB, projectCount int) (hubA, hubB *hub.Hub, srvA *httptest.Server, repos []string) {
	tb.Helper()
	ctx := context.Background()
	tmpA := tb.TempDir()
	tmpB := tb.TempDir()

	makeHub := func(root string) *hub.Hub {
		cfgPath := filepath.Join(root, "config", "hub.json")
		_ = os.MkdirAll(filepath.Dir(cfgPath), 0o755)
		_ = os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"peer-tok"},"bots":[{"id":"stress","name":"Stress"}]}`), 0o600)
		cfg, _, err := config.Load(root, cfgPath)
		if err != nil {
			tb.Fatalf("config.Load: %v", err)
		}
		st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
		if err != nil {
			tb.Fatalf("state.NewStore: %v", err)
		}
		tb.Cleanup(func() { _ = st.Close() })
		ms, err := state.NewMessageStore(filepath.Join(root, "state", "messages"))
		if err != nil {
			tb.Fatalf("state.NewMessageStore: %v", err)
		}
		h := hub.New(cfg, st, ms, harness.NewRegistry())
		tb.Cleanup(h.Close)
		return h
	}

	hubA = makeHub(tmpA)
	hubB = makeHub(tmpB)

	httpA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "peer-tok"})
	srvA = httptest.NewServer(httpA.srv.Handler)
	tb.Cleanup(srvA.Close)

	repos = make([]string, 0, projectCount)
	for i := 0; i < projectCount; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		repoDir := filepath.Join(tb.TempDir(), pid)
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			tb.Fatal(err)
		}
		initTempGitRepo(tb, repoDir, pid)
		repos = append(repos, repoDir)

		if _, err := hubA.AddProject(ctx, hub.ProjectCreateRequest{
			ID:   pid,
			Name: pid,
			InitialMount: &hub.ProjectInitialMount{
				Path: repoDir,
			},
		}); err != nil {
			tb.Fatalf("hubA.AddProject(%s): %v", pid, err)
		}
		if _, err := hubA.SyncProject(ctx, pid, hub.ProjectSyncRequest{Direction: "push"}); err != nil {
			tb.Fatalf("hubA.SyncProject(%s): %v", pid, err)
		}
		if _, err := hubB.AddProject(ctx, hub.ProjectCreateRequest{
			ID:   pid,
			Name: pid,
		}); err != nil {
			tb.Fatalf("hubB.AddProject(%s): %v", pid, err)
		}
	}
	return hubA, hubB, srvA, repos
}

func TestProjectPeerMirrorSyncIncrementalAndSkipStress(t *testing.T) {
	ctx := context.Background()
	hubA, hubB, srvA, repos := setupPeerMirrorStressEnv(t, 12)

	synced, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
	if err != nil {
		t.Fatalf("initial SyncProjectMirrorsFromPeer failed: %v", err)
	}
	if synced != 12 {
		t.Fatalf("expected initial sync of 12 mirrors, got %d", synced)
	}

	syncedIdle, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
	if err != nil {
		t.Fatalf("idle SyncProjectMirrorsFromPeer failed: %v", err)
	}
	if syncedIdle != 0 {
		t.Fatalf("expected 0 git fetches on unchanged mirrors, got %d", syncedIdle)
	}

	for _, idx := range []int{2, 7} {
		repo := repos[idx]
		if err := os.WriteFile(filepath.Join(repo, "delta.txt"), []byte("updated\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"add", "."}, {"commit", "-m", "chore: delta"}} {
			full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", repo}, args...)
			cmd := exec.Command("git", full...)
			if out, cerr := cmd.CombinedOutput(); cerr != nil {
				t.Fatalf("git %v: %v\n%s", args, cerr, out)
			}
		}
		pid := fmt.Sprintf("proj-%02d", idx)
		if _, err := hubA.SyncProject(ctx, pid, hub.ProjectSyncRequest{Direction: "push"}); err != nil {
			t.Fatalf("push %s: %v", pid, err)
		}
	}

	syncedDelta, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
	if err != nil {
		t.Fatalf("delta SyncProjectMirrorsFromPeer failed: %v", err)
	}
	if syncedDelta != 2 {
		t.Fatalf("expected exactly 2 changed mirrors fetched, got %d", syncedDelta)
	}

	digA := hubA.ProjectMirrorDigests()
	digB := hubB.ProjectMirrorDigests()
	for i := 0; i < 12; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		if digA[pid] == "" || digA[pid] != digB[pid] {
			t.Fatalf("mirror digest mismatch for %s: A=%q B=%q", pid, digA[pid], digB[pid])
		}
	}
}

func BenchmarkSyncProjectMirrorsFromPeerIdle12(b *testing.B) {
	ctx := context.Background()
	_, hubB, srvA, _ := setupPeerMirrorStressEnv(b, 12)
	if _, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok"); err != nil {
		b.Fatalf("warmup sync failed: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		synced, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
		if err != nil || synced != 0 {
			b.Fatalf("idle sync: synced=%d err=%v", synced, err)
		}
	}
}
