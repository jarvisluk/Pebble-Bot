package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func runPerfGit(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=PerfTest",
		"GIT_AUTHOR_EMAIL=perf@example.com",
		"GIT_COMMITTER_NAME=PerfTest",
		"GIT_COMMITTER_EMAIL=perf@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tb.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func setupPerfMirrorHub(tb testing.TB, numProjects int) (*Hub, []string) {
	tb.Helper()
	tmp := tb.TempDir()
	mirrorsDir := filepath.Join(tmp, "mirrors")
	mm := project.NewMirrorManager(mirrorsDir)
	cfg := &config.HubConfig{
		Node: &config.NodeConfig{
			ID:   "perf-node",
			Name: "Perf Node",
		},
	}
	h := &Hub{
		cfg:     cfg,
		mirrors: mm,
	}
	ctx := context.Background()
	repos := make([]string, numProjects)
	for i := 0; i < numProjects; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		repoDir := filepath.Join(tmp, "repos", pid)
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			tb.Fatalf("mkdir %s: %v", repoDir, err)
		}
		runPerfGit(tb, repoDir, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte(fmt.Sprintf("# %s\n", pid)), 0o644); err != nil {
			tb.Fatalf("write README: %v", err)
		}
		runPerfGit(tb, repoDir, "add", ".")
		runPerfGit(tb, repoDir, "commit", "-m", "initial commit")
		repos[i] = repoDir

		if _, err := h.AddProject(ctx, ProjectCreateRequest{
			ID:           pid,
			Name:         pid,
			InitialMount: &ProjectInitialMount{NodeID: "local", Path: repoDir},
		}); err != nil {
			tb.Fatalf("AddProject(%s): %v", pid, err)
		}
	}
	return h, repos
}

func TestProjectMirrorDigestsCacheAndInvalidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, repos := setupPerfMirrorHub(t, 4)

	// 1. Cold read populates cache.
	d1 := h.ProjectMirrorDigests()
	if len(d1) != 4 {
		t.Fatalf("expected 4 digests, got %d: %+v", len(d1), d1)
	}
	for i := 0; i < 4; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		if d1[pid] == "" {
			t.Fatalf("expected non-empty digest for %s", pid)
		}
	}

	// 2. Mutating caller's map must not affect cached snapshot.
	origP0 := d1["proj-00"]
	d1["proj-00"] = "corrupted"
	d2 := h.ProjectMirrorDigests()
	if d2["proj-00"] != origP0 {
		t.Fatalf("cache was mutated by caller: got %q want %q", d2["proj-00"], origP0)
	}

	// 3. Local commit + SyncProject push immediately invalidates proj-01.
	if err := os.WriteFile(filepath.Join(repos[1], "change.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("write change.txt: %v", err)
	}
	runPerfGit(t, repos[1], "add", ".")
	runPerfGit(t, repos[1], "commit", "-m", "update proj-01")
	if _, err := h.SyncProject(ctx, "proj-01", ProjectSyncRequest{Direction: "push"}); err != nil {
		t.Fatalf("SyncProject push: %v", err)
	}
	d3 := h.ProjectMirrorDigests()
	if d3["proj-01"] == d2["proj-01"] || d3["proj-01"] == "" {
		t.Fatalf("expected proj-01 digest to change immediately after push, still %q", d3["proj-01"])
	}
	if d3["proj-00"] != d2["proj-00"] {
		t.Fatalf("expected untouched proj-00 digest to remain %q, got %q", d2["proj-00"], d3["proj-00"])
	}

	// 4. Direct mirror ref change + OnMirrorPush invalidates immediately.
	mirror2, err := h.mirrors.MirrorPath("proj-02")
	if err != nil {
		t.Fatalf("MirrorPath: %v", err)
	}
	headSHA := runPerfGit(t, repos[2], "rev-parse", "HEAD")
	extraRef := project.DefaultRefNamespace + "/perf-node/heads/extra-branch"
	runPerfGit(t, mirror2, "update-ref", extraRef, headSHA)
	h.OnMirrorPush("proj-02", "perf-node", []project.RefUpdate{{Ref: extraRef}})
	d4 := h.ProjectMirrorDigests()
	if d4["proj-02"] == d3["proj-02"] {
		t.Fatalf("expected proj-02 digest to change immediately after OnMirrorPush")
	}

	// 5. RemoveProject invalidates immediately.
	if err := h.RemoveProject(ctx, "proj-03", true); err != nil {
		t.Fatalf("RemoveProject: %v", err)
	}
	d5 := h.ProjectMirrorDigests()
	if _, exists := d5["proj-03"]; exists {
		t.Fatalf("expected proj-03 to be removed from digests immediately")
	}
	if len(d5) != 3 {
		t.Fatalf("expected 3 digests after remove, got %d", len(d5))
	}

	// 6. TTL expiration picks up out-of-band external ref update.
	h.setMirrorDigestCacheTTLForTest(15 * time.Millisecond)
	mirror0, err := h.mirrors.MirrorPath("proj-00")
	if err != nil {
		t.Fatalf("MirrorPath: %v", err)
	}
	head0 := runPerfGit(t, repos[0], "rev-parse", "HEAD")
	runPerfGit(t, mirror0, "update-ref", project.DefaultRefNamespace+"/perf-node/heads/out-of-band", head0)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur := h.ProjectMirrorDigests(); cur["proj-00"] != d5["proj-00"] {
			return
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — bounded polling interval
	}
	t.Fatalf("expected TTL expiry to pick up out-of-band ref update for proj-00")
}

func TestProjectMirrorDigestsConcurrentSingleflight(t *testing.T) {
	t.Parallel()
	h, _ := setupPerfMirrorHub(t, 8)
	const goroutines = 24
	const iters = 20

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if id%6 == 0 && i%5 == 0 {
					h.InvalidateMirrorDigest(fmt.Sprintf("proj-%02d", i%8))
				}
				d := h.ProjectMirrorDigests()
				if len(d) != 8 {
					errs <- fmt.Errorf("goroutine %d iter %d: expected 8 digests, got %d", id, i, len(d))
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestBotChangedFilesNoteParallelAndCacheInvalidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	botWS := filepath.Join(tmp, "bot-ws-nongit")
	if err := os.MkdirAll(botWS, 0o755); err != nil {
		t.Fatalf("mkdir botWS: %v", err)
	}

	// Create 4 git project workspaces.
	var localWS []config.NodeWorkspaceConfig
	repoDirs := make([]string, 4)
	for i := 0; i < 4; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		dir := filepath.Join(tmp, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		runPerfGit(t, dir, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("init\n"), 0o644); err != nil {
			t.Fatalf("write base.txt: %v", err)
		}
		runPerfGit(t, dir, "add", ".")
		runPerfGit(t, dir, "commit", "-m", "init")
		repoDirs[i] = dir
		localWS = append(localWS, config.NodeWorkspaceConfig{
			ID:        "ws-" + pid,
			ProjectID: pid,
			Path:      dir,
		})
	}
	// Make proj-01 dirty before first scan.
	if err := os.WriteFile(filepath.Join(repoDirs[1], "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatalf("write dirty.txt: %v", err)
	}

	h := &Hub{
		cfg: &config.HubConfig{
			Node: &config.NodeConfig{
				ID:         "local",
				Workspaces: localWS,
			},
		},
	}
	bot := config.BotConfig{
		ID:        "test-bot",
		Workspace: botWS,
	}

	// Cold scan.
	note1 := h.botChangedFilesNote(ctx, bot, time.Time{}, false)
	if !strings.Contains(note1, "[project:proj-01] ?? dirty.txt") {
		t.Fatalf("expected proj-01 dirty file in note1, got:\n%s", note1)
	}
	if strings.Contains(note1, "proj-02") {
		t.Fatalf("did not expect clean proj-02 in note1, got:\n%s", note1)
	}

	// Warm scan returns identical result.
	note2 := h.botChangedFilesNote(ctx, bot, time.Time{}, false)
	if note2 != note1 {
		t.Fatalf("warm note mismatch:\ngot:\n%s\nwant:\n%s", note2, note1)
	}

	// Creating a new file in proj-02 root updates dir mtime -> immediate cache invalidation!
	if err := os.WriteFile(filepath.Join(repoDirs[2], "newfile.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write newfile.txt: %v", err)
	}
	note3 := h.botChangedFilesNote(ctx, bot, time.Time{}, false)
	if !strings.Contains(note3, "[project:proj-02] ?? newfile.txt") {
		t.Fatalf("expected immediate detection of newfile.txt in proj-02, got:\n%s", note3)
	}
	// Verify deterministic ordering: proj-01 appears before proj-02.
	if strings.Index(note3, "proj-01") >= strings.Index(note3, "proj-02") {
		t.Fatalf("expected deterministic order proj-01 before proj-02, got:\n%s", note3)
	}

	// Concurrent calls under -race.
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				if n := h.botChangedFilesNote(ctx, bot, time.Time{}, false); !strings.Contains(n, "newfile.txt") {
					t.Errorf("concurrent note missing newfile.txt: %s", n)
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkProjectMirrorDigestsCold12(b *testing.B) {
	h, _ := setupPerfMirrorHub(b, 12)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.InvalidateMirrorDigest("")
		d := h.ProjectMirrorDigests()
		if len(d) != 12 {
			b.Fatalf("expected 12 digests, got %d", len(d))
		}
	}
}

func BenchmarkProjectMirrorDigestsWarm12(b *testing.B) {
	h, _ := setupPerfMirrorHub(b, 12)
	if d := h.ProjectMirrorDigests(); len(d) != 12 {
		b.Fatalf("warmup expected 12 digests, got %d", len(d))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := h.ProjectMirrorDigests()
		if len(d) != 12 {
			b.Fatalf("expected 12 digests, got %d", len(d))
		}
	}
}

func BenchmarkProjectMirrorDigestsWarmParallel12(b *testing.B) {
	h, _ := setupPerfMirrorHub(b, 12)
	if d := h.ProjectMirrorDigests(); len(d) != 12 {
		b.Fatalf("warmup expected 12 digests, got %d", len(d))
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			d := h.ProjectMirrorDigests()
			if len(d) != 12 {
				b.Fatalf("expected 12 digests, got %d", len(d))
			}
		}
	})
}

func BenchmarkBotChangedFilesNoteCold8(b *testing.B) {
	ctx := context.Background()
	tmp := b.TempDir()
	botWS := filepath.Join(tmp, "bot-ws")
	_ = os.MkdirAll(botWS, 0o755)
	var localWS []config.NodeWorkspaceConfig
	for i := 0; i < 8; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		dir := filepath.Join(tmp, pid)
		_ = os.MkdirAll(dir, 0o755)
		runPerfGit(b, dir, "init", "-b", "main")
		_ = os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o644)
		runPerfGit(b, dir, "add", ".")
		runPerfGit(b, dir, "commit", "-m", "init")
		localWS = append(localWS, config.NodeWorkspaceConfig{ID: "ws-" + pid, ProjectID: pid, Path: dir})
	}
	h := &Hub{cfg: &config.HubConfig{Node: &config.NodeConfig{ID: "local", Workspaces: localWS}}}
	bot := config.BotConfig{ID: "bench-bot", Workspace: botWS}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		invalidateWorkspaceGitStatusCache("")
		_ = h.botChangedFilesNote(ctx, bot, time.Time{}, false)
	}
}

func BenchmarkBotChangedFilesNoteWarm8(b *testing.B) {
	ctx := context.Background()
	tmp := b.TempDir()
	botWS := filepath.Join(tmp, "bot-ws")
	_ = os.MkdirAll(botWS, 0o755)
	var localWS []config.NodeWorkspaceConfig
	for i := 0; i < 8; i++ {
		pid := fmt.Sprintf("proj-%02d", i)
		dir := filepath.Join(tmp, pid)
		_ = os.MkdirAll(dir, 0o755)
		runPerfGit(b, dir, "init", "-b", "main")
		_ = os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o644)
		runPerfGit(b, dir, "add", ".")
		runPerfGit(b, dir, "commit", "-m", "init")
		localWS = append(localWS, config.NodeWorkspaceConfig{ID: "ws-" + pid, ProjectID: pid, Path: dir})
	}
	h := &Hub{cfg: &config.HubConfig{Node: &config.NodeConfig{ID: "local", Workspaces: localWS}}}
	bot := config.BotConfig{ID: "bench-bot", Workspace: botWS}
	_ = h.botChangedFilesNote(ctx, bot, time.Time{}, false) // warmup
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.botChangedFilesNote(ctx, bot, time.Time{}, false)
	}
}
