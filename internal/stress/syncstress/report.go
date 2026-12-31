package syncstress

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WriteReports writes both structured JSON (sync-stress-report.json) and
// human-readable Markdown (sync-stress-report.md) reports into outDir.
func WriteReports(outDir string, report SuiteReport) (jsonPath string, mdPath string, err error) {
	if strings.TrimSpace(outDir) == "" {
		return "", "", fmt.Errorf("report output directory is empty")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create report dir: %w", err)
	}
	jsonPath = filepath.Join(outDir, "sync-stress-report.json")
	mdPath = filepath.Join(outDir, "sync-stress-report.md")

	rawJSON, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", "", fmt.Errorf("marshal report json: %w", err)
	}
	rawJSON = append(rawJSON, '\n')
	if err := os.WriteFile(jsonPath, rawJSON, 0o644); err != nil {
		return "", "", fmt.Errorf("write json report: %w", err)
	}
	md := FormatMarkdown(report)
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return "", "", fmt.Errorf("write markdown report: %w", err)
	}
	return jsonPath, mdPath, nil
}

// FormatMarkdown renders a SuiteReport into a structured Markdown report.
func FormatMarkdown(r SuiteReport) string {
	var b strings.Builder
	status := "PASS"
	if !r.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "# Pebble Sync Stress & Chaos Report (%s)\n\n", status)
	fmt.Fprintf(&b, "- **GeneratedAt**: `%s`\n", r.GeneratedAt)
	fmt.Fprintf(&b, "- **Profile**: `%s` | **Seed**: `%d` | **Platform**: `%s` (%s)\n", r.Profile, r.Seed, r.Platform, r.GoVersion)
	fmt.Fprintf(&b, "- **Summary**: `%d/%d` passed (`%d` failed) in `%.1f ms`\n\n", r.PassedCount, r.TotalCount, r.FailedCount, r.TotalDuration)

	b.WriteString("## Scenario Matrix & Metrics\n\n")
	b.WriteString("| Scenario | Plane | Nodes / Topology | Result | Rounds | P50 / P95 / P99 (ms) | Throughput | Recovery (ms) | Peak Heap (MB) | CPU (ms) | Chaos (drop/part/kill) |\n")
	b.WriteString("|---|---|---|---|---:|---|---|---:|---:|---:|---|\n")
	for _, sc := range r.Scenarios {
		res := "PASS"
		if !sc.Passed {
			res = "FAIL"
		}
		m := sc.Metrics
		lat := fmt.Sprintf("%.2f / %.2f / %.2f", m.Latency.P50Ms, m.Latency.P95Ms, m.Latency.P99Ms)
		tput := fmt.Sprintf("%.1f ops/s (%.2f MB/s)", m.ThroughputOpsPerSec, m.BandwidthMBPerSec)
		chaos := fmt.Sprintf("%d / %d / %d", m.Chaos.RequestsDropped, m.Chaos.RequestsPartition, m.Chaos.HardKillsInjected+m.Chaos.StreamAborts)
		fmt.Fprintf(&b, "| `%s` | `%s` | %d / `%s` | **%s** | %d (+%d steady) | %s | %s | %.1f | %.2f | %.1f | %s |\n",
			sc.Name, sc.Plane, sc.NodeCount, sc.Topology, res,
			m.ConvergenceRounds, m.SteadyStateRounds, lat, tput,
			m.RecoveryDurationMs, m.PeakHeapMB, m.CPUTimeMs, chaos)
	}
	b.WriteString("\n## Invariant Audit\n\n")
	for _, sc := range r.Scenarios {
		fmt.Fprintf(&b, "### `%s` (`%s`)\n\n", sc.Name, sc.Plane)
		if sc.Error != "" {
			fmt.Fprintf(&b, "- **Error**: `%s`\n", sc.Error)
		}
		for _, inv := range sc.Invariants {
			mark := "PASS"
			if !inv.Passed {
				mark = "FAIL"
			}
			fmt.Fprintf(&b, "- [%s] `%s`: %s\n", mark, inv.Name, inv.Details)
		}
		for _, note := range sc.Notes {
			fmt.Fprintf(&b, "- Note: %s\n", note)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
