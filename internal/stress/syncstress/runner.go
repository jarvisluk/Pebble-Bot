package syncstress

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"time"
)

type scenarioSpec struct {
	name  string
	plane Plane
	run   func(ctx context.Context, cfg SuiteConfig) ScenarioResult
}

func allScenarioSpecs() []scenarioSpec {
	return []scenarioSpec{
		// Plane 1: Workspace / Routine Scripts / Assets / Media Sync
		{name: "workspace_concurrent_storm", plane: PlaneWorkspaceFiles, run: RunWorkspaceConcurrentStorm},
		{name: "workspace_deep_large_storm", plane: PlaneWorkspaceFiles, run: RunWorkspaceDeepLargeStorm},
		{name: "workspace_partition_hardkill", plane: PlaneWorkspaceFiles, run: RunWorkspacePartitionAndHardKill},
		{name: "workspace_heterogeneous_old_new", plane: PlaneWorkspaceFiles, run: RunWorkspaceHeterogeneousOldNew},

		// Plane 2: Cluster Ledger / Tasks / Ripples / Portable Config / EventLog Sync
		{name: "ledger_concurrent_mutation", plane: PlaneClusterLedger, run: RunLedgerConcurrentMutation},
		{name: "ledger_partition_crash_heal", plane: PlaneClusterLedger, run: RunLedgerPartitionCrashAndHeal},
		{name: "ledger_heterogeneous_compacted", plane: PlaneClusterLedger, run: RunLedgerHeterogeneousCompacted},
		{
			name:  "ledger_reboot_reconnect_auth_storm",
			plane: PlaneClusterLedger,
			run: func(ctx context.Context, cfg SuiteConfig) ScenarioResult {
				return RunLedgerRebootReconnectAuthStorm(ctx, cfg, nil)
			},
		},

		// Plane 3: Git Repo & Isolated Worktree Concurrent Sync
		{name: "git_worktree_concurrent_sync", plane: PlaneGitWorktree, run: RunGitWorktreeConcurrentSync},
		{name: "git_worktree_partition_failover", plane: PlaneGitWorktree, run: RunGitWorktreePartitionFailover},
		{name: "git_worktree_heterogeneous_old_new", plane: PlaneGitWorktree, run: RunGitWorktreeHeterogeneousOldNew},
	}
}

// RunSuite executes all matching sync stress scenarios and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	if cfg.Profile == "" {
		cfg.Profile = ProfileStandard
	}
	if cfg.Seed == 0 {
		cfg.Seed = 20270101
	}
	if cfg.MaxRounds <= 0 {
		cfg.MaxRounds = DefaultSuiteConfig(cfg.Profile).MaxRounds
	}
	if len(cfg.Planes) == 0 {
		cfg.Planes = []Plane{PlaneWorkspaceFiles, PlaneClusterLedger, PlaneGitWorktree}
	}

	filter := strings.ToLower(strings.TrimSpace(cfg.ScenarioFilter))
	started := time.Now()
	report := SuiteReport{
		GeneratedAt: started.UTC().Format(time.RFC3339),
		Profile:     cfg.Profile,
		Seed:        cfg.Seed,
		GoVersion:   runtime.Version(),
		Platform:    runtime.GOOS + "/" + runtime.GOARCH,
		Passed:      true,
	}

	for _, spec := range allScenarioSpecs() {
		if !slices.Contains(cfg.Planes, spec.plane) {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(spec.name), filter) {
			continue
		}
		res := spec.run(ctx, cfg)
		report.Scenarios = append(report.Scenarios, res)
		report.TotalCount++
		if res.Passed {
			report.PassedCount++
		} else {
			report.FailedCount++
			report.Passed = false
		}
	}
	report.TotalDuration = round3(float64(time.Since(started)) / float64(time.Millisecond))
	return report
}
