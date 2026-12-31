package main

import (
	"bot-hub/internal/stress/syncstress"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	var (
		profileStr = flag.String("profile", "standard", "stress profile: short, standard, heavy")
		planesStr  = flag.String("planes", "all", "comma-separated planes: all, workspace_files, cluster_ledger, git_worktree")
		filter     = flag.String("filter", "", "optional substring filter on scenario name")
		seed       = flag.Int64("seed", 20270101, "deterministic RNG seed for chaos injection")
		reportDir  = flag.String("report-dir", "", "optional directory to write sync-stress-report.json and sync-stress-report.md")
		timeout    = flag.Duration("timeout", 10*time.Minute, "overall timeout for the stress suite")
	)
	flag.Parse()

	cfg := syncstress.DefaultSuiteConfig(syncstress.Profile(strings.ToLower(strings.TrimSpace(*profileStr))))
	cfg.Seed = *seed
	cfg.ScenarioFilter = *filter
	cfg.ReportDir = strings.TrimSpace(*reportDir)

	if p := strings.ToLower(strings.TrimSpace(*planesStr)); p != "" && p != "all" {
		var selected []syncstress.Plane
		for _, tok := range strings.Split(p, ",") {
			switch strings.TrimSpace(tok) {
			case "workspace", "workspace_files":
				selected = append(selected, syncstress.PlaneWorkspaceFiles)
			case "ledger", "cluster_ledger":
				selected = append(selected, syncstress.PlaneClusterLedger)
			case "git", "worktree", "git_worktree":
				selected = append(selected, syncstress.PlaneGitWorktree)
			default:
				fmt.Fprintf(os.Stderr, "unknown plane %q\n", tok)
				os.Exit(2)
			}
		}
		cfg.Planes = selected
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	report := syncstress.RunSuite(ctx, cfg)
	md := syncstress.FormatMarkdown(report)
	fmt.Print(md)

	if cfg.ReportDir != "" {
		jsonPath, mdPath, err := syncstress.WriteReports(cfg.ReportDir, report)
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to write reports: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "Reports written:\n  JSON: %s\n  MD:   %s\n", jsonPath, mdPath)
	}

	if !report.Passed {
		os.Exit(1)
	}
}
