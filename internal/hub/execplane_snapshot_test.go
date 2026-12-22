package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestWithExecPlanePeersSnapshotReusesSingleInspection(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	var inspectCalls atomic.Int32
	h.SetLocalBatteryHook(func() bool {
		inspectCalls.Add(1)
		return false
	})

	ctx := WithExecPlanePeersSnapshot(context.Background())
	// Lazily initialized: no inspection until first consumer calls buildExecPlanePeers.
	if got := inspectCalls.Load(); got != 0 {
		t.Fatalf("expected 0 lazy inspections before use, got %d", got)
	}
	for i := 0; i < 10; i++ {
		_, _, _ = h.ResolveRoutineTargetDevice(ctx, "remote-peer-x")
		_, _, _ = h.IsMeshScheduleLeaderFor(ctx, ScheduleLeaderOptions{})
	}
	if got := inspectCalls.Load(); got != 1 {
		t.Fatalf("expected 1 reused local capability inspection across 20 calls, got %d", got)
	}
}
