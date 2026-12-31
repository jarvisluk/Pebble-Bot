package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initPerfRippleGitRepo(b *testing.B, dir string) {
	b.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	run := func(args ...string) {
		b.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Bench",
			"GIT_AUTHOR_EMAIL=bench@local",
			"GIT_COMMITTER_NAME=Bench",
			"GIT_COMMITTER_EMAIL=bench@local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("bench\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	run("add", "base.txt")
	run("commit", "--no-verify", "-m", "chore: init")
}

func newPerfRippleHub(b *testing.B, repoDir string) (*Hub, config.BotConfig, state.Ripple) {
	b.Helper()
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{kind: "ripplefake"})
	cfg := &config.HubConfig{
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops",
				Harness:   "ripplefake",
				Workspace: repoDir,
			},
		},
	}
	h := &Hub{
		cfg:      cfg,
		registry: reg,
	}
	r := state.Ripple{
		ID:           "rpl_bench_20261231e",
		BotID:        "ops",
		Title:        "Parallel Core Optimization",
		Goal:         "Benchmark batch ripple member planning",
		Status:       state.RippleStatusActive,
		Workdir:      repoDir,
		RepoRoot:     repoDir,
		TargetBranch: "ripple/bench-target",
		DeviceID:     "local",
	}
	return h, cfg.Bots[0], r
}

func BenchmarkPerf20261231e_PlanRippleMembers_Batch5(b *testing.B) {
	repoDir := filepath.Join(b.TempDir(), "repo")
	initPerfRippleGitRepo(b, repoDir)
	h, bot, r := newPerfRippleHub(b, repoDir)
	reqs := []RippleAddMembersRequest{
		{Alias: "worker-a", Role: state.TaskRoleWorker, Brief: "Slice A"},
		{Alias: "worker-b", Role: state.TaskRoleWorker, Brief: "Slice B"},
		{Alias: "worker-c", Role: state.TaskRoleWorker, Brief: "Slice C"},
		{Alias: "worker-d", Role: state.TaskRoleWorker, Brief: "Slice D"},
		{Alias: "verifier", Role: state.TaskRoleVerifier, Brief: "Verify A-D", DependsOn: []string{"worker-a", "worker-b", "worker-c", "worker-d"}},
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		planned, _, err := h.planRippleMembers(ctx, bot, r, nil, reqs)
		if err != nil {
			b.Fatal(err)
		}
		if len(planned) != 5 {
			b.Fatalf("expected 5 planned members, got %d", len(planned))
		}
	}
}

func BenchmarkPerf20261231e_PlanRippleMembers_Batch5_AutoBranch(b *testing.B) {
	repoDir := filepath.Join(b.TempDir(), "repo")
	initPerfRippleGitRepo(b, repoDir)
	h, bot, r := newPerfRippleHub(b, repoDir)
	r.TargetBranch = ""
	reqs := []RippleAddMembersRequest{
		{Alias: "worker-a", Role: state.TaskRoleWorker, Brief: "Slice A"},
		{Alias: "worker-b", Role: state.TaskRoleWorker, Brief: "Slice B"},
		{Alias: "worker-c", Role: state.TaskRoleWorker, Brief: "Slice C"},
		{Alias: "worker-d", Role: state.TaskRoleWorker, Brief: "Slice D"},
		{Alias: "worker-e", Role: state.TaskRoleWorker, Brief: "Slice E"},
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		planned, _, err := h.planRippleMembers(ctx, bot, r, nil, reqs)
		if err != nil {
			b.Fatal(err)
		}
		if len(planned) != 5 {
			b.Fatalf("expected 5 planned members, got %d", len(planned))
		}
	}
}
