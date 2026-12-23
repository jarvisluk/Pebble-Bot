package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoutinePreflightRejectsUninstalledAndNeedsLoginHarness(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "slate")
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{
				ID:        "slate",
				Name:      "Slate",
				Workspace: ws,
				Harness:   "opencode",
				Schedules: []config.ScheduleConfig{
					{
						ID:           "fleet-health-watch",
						Name:         "Fleet Health Watch",
						EveryMinutes: 30,
						Prompt:       "check health",
					},
				},
			},
		},
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	sched := New(h)

	t.Run("uninstalled harness blocked before SpawnTask", func(t *testing.T) {
		defer hub.SetHarnessDetectorForTest(func(kind string) (bool, string) {
			return kind != "opencode", "/usr/bin/" + kind
		})()
		defer hub.SetHarnessAuthDetectorForTest(func(_ context.Context, _ string) (string, string) {
			return "ready", ""
		})()

		run, runErr := sched.RunNow(context.Background(), "slate", "fleet-health-watch")
		if runErr == nil || !strings.Contains(runErr.Error(), "not installed") {
			t.Fatalf("expected not installed error, got run=%+v err=%v", run, runErr)
		}
		if run == nil || run.Status != "error" || !strings.Contains(run.Error, "not installed") {
			t.Fatalf("expected recorded error run, got %+v", run)
		}
	})

	t.Run("needs_login harness blocked before SpawnTask", func(t *testing.T) {
		defer hub.SetHarnessDetectorForTest(func(kind string) (bool, string) {
			return true, "/usr/bin/" + kind
		})()
		defer hub.SetHarnessAuthDetectorForTest(func(_ context.Context, kind string) (string, string) {
			if kind == "opencode" {
				return "needs_login", "API key missing"
			}
			return "ready", ""
		})()

		run, runErr := sched.RunNow(context.Background(), "slate", "fleet-health-watch")
		if runErr == nil || !strings.Contains(runErr.Error(), "requires login") {
			t.Fatalf("expected requires login error, got run=%+v err=%v", run, runErr)
		}
		if run == nil || run.Status != "error" || !strings.Contains(run.Error, "requires login") {
			t.Fatalf("expected recorded error run, got %+v", run)
		}
	})
}
