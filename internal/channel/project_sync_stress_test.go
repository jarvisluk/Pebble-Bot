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
	"sync"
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
	tbMust(tb, os.WriteFile(filepath.Join(dir, "README.md"), []byte(seed+"\n"), 0o644))
	run("add", ".")
	run("commit", "-m", "chore: init "+seed)
}
func setupPeerMirrorStressEnv(tb testing.TB, projectCount int) (hubA, hubB *hub.Hub, srvA *httptest.Server, repos []string) {
	tb.Helper()
	ctx, tmpA, tmpB := context.Background(), tb.TempDir(), tb.TempDir()
	makeHub := func(root string) *hub.Hub {
		cfgPath := filepath.Join(root, "config", "hub.json")
		_ = os.MkdirAll(filepath.Dir(cfgPath), 0o755)
		_ = os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"peer-tok"},"bots":[{"id":"stress","name":"Stress"}]}`), 0o600)
		cfg, _ := tbVal2(config.Load(root, cfgPath))(tb, "config.Load: %v")
		st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(tb, "state.NewStore: %v")
		tb.Cleanup(func() { _ = st.Close() })
		ms := tbVal(state.NewMessageStore(filepath.Join(root, "state", "messages")))(tb, "state.NewMessageStore: %v")
		h := hub.New(cfg, st, ms, harness.NewRegistry())
		tb.Cleanup(h.Close)
		return h
	}
	hubA = makeHub(tmpA)
	hubB = makeHub(tmpB)
	httpA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "peer-tok"})
	srvA = httptest.NewServer(httpA.srv.Handler)
	tb.Cleanup(srvA.Close)
	repos = make([]string, projectCount)
	repoBase := tb.TempDir()
	var wg sync.WaitGroup
	initErrs := make([]error, projectCount)
	for i := 0; i < projectCount; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		repoDir := filepath.Join(repoBase, pid)
		repos[i] = repoDir
		wg.Add(1)
		go func(idx int, id, dir string) {
			defer wg.Done()
			if err := os.MkdirAll(dir, 0o755); err != nil {
				initErrs[idx] = err
				return
			}
			for _, args := range [][]string{
				{"init", "-b", "main"},
			} {
				full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)
				if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
					initErrs[idx] = fmt.Errorf("git %v: %v\n%s", args, err, out)
					return
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(id+"\n"), 0o644); err != nil {
				initErrs[idx] = err
				return
			}
			for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Stress", "-c", "user.email=stress@example.com", "commit", "-m", "chore: init " + id}} {
				full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)
				if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
					initErrs[idx] = fmt.Errorf("git %v: %v\n%s", args, err, out)
					return
				}
			}
		}(i, pid, repoDir)
	}
	wg.Wait()
	for i, err := range initErrs {
		if err != nil {
			tb.Fatalf("initTempGitRepo(proj-%02d): %v", i, err)
		}
	}
	setupErrs := make([]error, projectCount)
	var setupWG sync.WaitGroup
	for i := 0; i < projectCount; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		repoDir := repos[i]
		setupWG.Add(1)
		go func(idx int, id, dir string) {
			defer setupWG.Done()
			if _, err := hubA.AddProject(ctx, hub.ProjectCreateRequest{ID: id, Name: id, InitialMount: &hub.ProjectInitialMount{Path: dir}}); err != nil {
				setupErrs[idx] = fmt.Errorf("hubA.AddProject(%s): %w", id, err)
				return
			}
			if _, err := hubA.SyncProject(ctx, id, hub.ProjectSyncRequest{Direction: "push"}); err != nil {
				setupErrs[idx] = fmt.Errorf("hubA.SyncProject(%s): %w", id, err)
				return
			}
			if _, err := hubB.AddProject(ctx, hub.ProjectCreateRequest{ID: id, Name: id}); err != nil {
				setupErrs[idx] = fmt.Errorf("hubB.AddProject(%s): %w", id, err)
				return
			}
		}(i, pid, repoDir)
	}
	setupWG.Wait()
	for _, err := range setupErrs {
		if err != nil {
			tb.Fatalf("%v", err)
		}
	}
	return hubA, hubB, srvA, repos
}
func TestProjectPeerMirrorSyncIncrementalAndSkipStress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hubA, hubB, srvA, repos := setupPeerMirrorStressEnv(t, 12)
	synced, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
	tbFailIf(t, err != nil, "initial SyncProjectMirrorsFromPeer failed: %v", err)
	tbFailIf(t, synced != 12, "expected initial sync of 12 mirrors, got %d", synced)
	syncedIdle, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
	tbFailIf(t, err != nil, "idle SyncProjectMirrorsFromPeer failed: %v", err)
	tbFailIf(t, syncedIdle != 0, "expected 0 git fetches on unchanged mirrors, got %d", syncedIdle)
	for _, idx := range []int{2, 7} {
		repo := repos[idx]
		tbMust(t, os.WriteFile(filepath.Join(repo, "delta.txt"), []byte("updated\n"), 0o644))
		for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Stress", "-c", "user.email=stress@example.com", "commit", "-m", "chore: delta"}} {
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
	syncedDelta := tbVal(hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok"))(t, "delta SyncProjectMirrorsFromPeer failed: %v")
	tbFailIf(t, syncedDelta != 2, "expected exactly 2 changed mirrors fetched, got %d", syncedDelta)
	digA, digB := hubA.ProjectMirrorDigests(), hubB.ProjectMirrorDigests()
	for i := 0; i < 12; i++ {
		if pid := fmt.Sprintf("proj-%02d", i); digA[pid] == "" || digA[pid] != digB[pid] {
			t.Fatalf("mirror digest mismatch for %s: A=%q B=%q", pid, digA[pid], digB[pid])
		}
	}
}
func BenchmarkSyncProjectMirrorsFromPeerIdle12(b *testing.B) {
	ctx := context.Background()
	_, hubB, srvA, _ := setupPeerMirrorStressEnv(b, 12)
	tbMustf(b, tbDrop1(hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")), "warmup sync failed: %v")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		synced, err := hubB.SyncProjectMirrorsFromPeer(ctx, srvA.URL, "peer-tok")
		tbFailIf(b, err != nil || synced != 0, "idle sync: synced=%d err=%v", synced, err)
	}
}
