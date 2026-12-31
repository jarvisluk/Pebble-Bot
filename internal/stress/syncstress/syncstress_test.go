package syncstress

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testSuiteConfig(t *testing.T) SuiteConfig {
	t.Helper()
	profile := ProfileStandard
	if testing.Short() {
		profile = ProfileShort
	}
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("SYNC_STRESS_PROFILE"))); env != "" {
		switch env {
		case "short":
			profile = ProfileShort
		case "standard":
			profile = ProfileStandard
		case "heavy":
			profile = ProfileHeavy
		}
	}
	return DefaultSuiteConfig(profile)
}

func assertScenarioPassed(t *testing.T, res ScenarioResult) {
	t.Helper()
	t.Logf("[%s] passed=%t rounds=%d(+%d steady) dur=%.1fms p50=%.2fms p95=%.2fms p99=%.2fms heap=%.2fMB cpu=%.1fms",
		res.Name, res.Passed, res.Metrics.ConvergenceRounds, res.Metrics.SteadyStateRounds,
		res.Metrics.DurationMs, res.Metrics.Latency.P50Ms, res.Metrics.Latency.P95Ms, res.Metrics.Latency.P99Ms,
		res.Metrics.PeakHeapMB, res.Metrics.CPUTimeMs)
	for _, inv := range res.Invariants {
		if !inv.Passed {
			t.Errorf("scenario %s invariant %q FAILED: %s", res.Name, inv.Name, inv.Details)
		}
	}
	if !res.Passed {
		t.Fatalf("scenario %s failed: %s", res.Name, res.Error)
	}
}

func TestChaosTransportPartitionDropAndByteAccounting(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello-chaos-world"))
	}))
	defer srv.Close()

	chaos := NewChaosController(ChaosConfig{
		Seed:       42,
		LatencyMin: 1 * time.Millisecond,
		LatencyMax: 2 * time.Millisecond,
		DropRate:   0,
	})
	chaos.RegisterNodeURL(srv.URL, "node-b")
	cli := chaos.NewClient("node-a", srv.Client().Transport, 5*time.Second)

	// 1. Healthy request transfers exact bytes.
	resp, err := cli.Get(srv.URL)
	if err != nil {
		t.Fatalf("healthy GET failed: %v", err)
	}
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	_ = resp.Body.Close()
	if n != len("hello-chaos-world") {
		t.Fatalf("read %d bytes, want %d", n, len("hello-chaos-world"))
	}

	// 2. Partition cuts traffic immediately.
	chaos.PartitionPair("node-a", "node-b")
	if _, err := cli.Get(srv.URL); err == nil {
		t.Fatal("expected error under active partition")
	}
	chaos.HealAll()

	// 3. 100% drop rate drops traffic.
	chaos.SetDropRate(1.0)
	if _, err := cli.Get(srv.URL); err == nil {
		t.Fatal("expected error under 100% drop rate")
	}

	st := chaos.Stats()
	if st.RequestsPartition < 1 || st.RequestsDropped < 1 || st.BytesReceived != int64(len("hello-chaos-world")) {
		t.Fatalf("unexpected chaos stats: %+v", st)
	}
}

func TestChaosStreamMidFlightAbort(t *testing.T) {
	t.Parallel()
	c1, c2 := net.Pipe()
	defer c2.Close()

	chaos := NewChaosController(ChaosConfig{Seed: 99})
	s1 := NewChaosStream(c1, "node-a", "node-b", chaos, 16)
	defer s1.Close()

	go func() {
		buf := make([]byte, 128)
		for {
			if _, err := c2.Read(buf); err != nil {
				return
			}
		}
	}()

	if _, err := s1.Write([]byte("0123456789abcdef-overflow")); err == nil {
		t.Fatal("expected mid-flight abort error after exceeding byte limit")
	}
	if chaos.Stats().StreamAborts != 1 {
		t.Fatalf("expected StreamAborts=1, got %d", chaos.Stats().StreamAborts)
	}
}

func TestReconnectStormInvariantsRejectNaivePushBombAndCollisions(t *testing.T) {
	t.Parallel()
	ic := NewInvariantChecker()
	takenOver := map[string]bool{"tsk_1798734000000_00_takenover": true}

	// Simulate the real naive failure mode: blindly restarted 20 tasks (including a
	// taken-over task), blasted raw `-32000` and `dependency task tsk_... failed` pushes.
	naiveOutcome := ReconnectStormOutcome{
		ReconciledBeforeRecovery: false,
		AutoRestartedTaskIDs:     []string{"tsk_1798734000000_00_takenover", "tsk_1798734100000_01_stale"},
		TakenOverCollisions:      []string{"tsk_1798734000000_00_takenover"},
		UserNotifications: []UserPushNotification{
			{
				HostID:    "acer",
				BotID:     "forge",
				RootCause: "auth_expired",
				Text:      "agy acp session/new error (-32000): Authentication required",
			},
			{
				HostID:    "acer",
				BotID:     "forge",
				RootCause: "auth_expired",
				Text:      "dependency task tsk_1798734100000_01_stale failed",
			},
		},
	}

	EvaluateReconnectStormInvariants(ic, naiveOutcome, 26, takenOver)
	if ic.AllPassed() {
		t.Fatal("expected naive reconnect storm outcome to FAIL mandatory invariants, but all passed")
	}
	failedCount := 0
	for _, r := range ic.Results() {
		if !r.Passed {
			failedCount++
		}
	}
	if failedCount < 4 {
		t.Fatalf("expected all 4 reconnect storm invariants to fail for naive handler, got %d failures: %+v", failedCount, ic.Results())
	}
}

func TestWorkspaceConcurrentStorm(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunWorkspaceConcurrentStorm(ctx, testSuiteConfig(t)))
}

func TestWorkspaceDeepLargeStorm(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunWorkspaceDeepLargeStorm(ctx, testSuiteConfig(t)))
}

func TestWorkspacePartitionAndHardKill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunWorkspacePartitionAndHardKill(ctx, testSuiteConfig(t)))
}

func TestWorkspaceHeterogeneousOldNew(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunWorkspaceHeterogeneousOldNew(ctx, testSuiteConfig(t)))
}

func TestLedgerConcurrentMutation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunLedgerConcurrentMutation(ctx, testSuiteConfig(t)))
}

func TestLedgerPartitionCrashAndHeal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunLedgerPartitionCrashAndHeal(ctx, testSuiteConfig(t)))
}

func TestLedgerHeterogeneousCompacted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunLedgerHeterogeneousCompacted(ctx, testSuiteConfig(t)))
}

func TestLedgerRebootReconnectAuthExpiredStorm(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunLedgerRebootReconnectAuthStorm(ctx, testSuiteConfig(t), nil))
}

func TestGitWorktreeConcurrentSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunGitWorktreeConcurrentSync(ctx, testSuiteConfig(t)))
}

func TestGitWorktreePartitionFailover(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunGitWorktreePartitionFailover(ctx, testSuiteConfig(t)))
}

func TestGitWorktreeHeterogeneousOldNew(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	assertScenarioPassed(t, RunGitWorktreeHeterogeneousOldNew(ctx, testSuiteConfig(t)))
}

func TestSyncStressSuiteReport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cfg := testSuiteConfig(t)
	report := RunSuite(ctx, cfg)

	outDir := strings.TrimSpace(os.Getenv("SYNC_STRESS_REPORT_DIR"))
	if outDir == "" {
		outDir = t.TempDir()
	}
	jsonPath, mdPath, err := WriteReports(outDir, report)
	if err != nil {
		t.Fatalf("WriteReports: %v", err)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("missing json report %s: %v", jsonPath, err)
	}
	mdBytes, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read markdown report %s: %v", mdPath, err)
	}
	if !strings.Contains(string(mdBytes), "ledger_reboot_reconnect_auth_storm") {
		t.Fatalf("markdown report missing mandatory reconnect storm scenario")
	}
	t.Logf("Sync stress reports written to %s and %s\n%s", filepath.Base(jsonPath), filepath.Base(mdPath), string(mdBytes))
	if !report.Passed {
		t.Fatalf("sync stress suite failed: %d/%d passed", report.PassedCount, report.TotalCount)
	}
}
