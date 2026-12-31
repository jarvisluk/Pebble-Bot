package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type capturePromptHarness struct {
	mu      sync.Mutex
	prompts []string
}

func (c *capturePromptHarness) Kind() string                             { return "cap" }
func (c *capturePromptHarness) Label() string                            { return "Cap" }
func (c *capturePromptHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *capturePromptHarness) Close()                                   {}
func (c *capturePromptHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.prompts = append(c.prompts, opts.Prompt)
	c.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_cap", Text: "handled"}, nil
}

func TestSyncedScriptExecutesDirectlyAfterHostSwitch(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test requires Unix")
	}

	tmpA, tmpB := t.TempDir(), t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "sessions.json"))
	tbMust(t, err)
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	tbMust(t, err)
	defer storeB.Close()

	meshEnabled := true
	cfgA := &config.HubConfig{
		ProjectRoot: tmpA,
		SharedDir:   filepath.Join(tmpA, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmpA, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"},
		Node:        &config.NodeConfig{ID: "predator-a0c1", Name: "Predator", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 1000},
		Bots:        []config.BotConfig{{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmpA, "workspaces", "flint"), Harness: "cap"}},
	}
	cfgB := &config.HubConfig{
		ProjectRoot: tmpB,
		SharedDir:   filepath.Join(tmpB, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmpB, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0", DeviceOrder: []string{"predator-a0c1", "mac-mini"}},
		Node:        &config.NodeConfig{ID: "mac-mini", Name: "Mac mini", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999},
		Bots:        []config.BotConfig{{ID: "flint", Name: "Flint", Workspace: filepath.Join(tmpB, "workspaces", "flint"), Harness: "cap"}},
	}
	tbMust(t, syncer.RebuildWorkspaceGlue(cfgA))
	tbMust(t, syncer.RebuildWorkspaceGlue(cfgB))

	// Author routine scripts on primary Host A under synced directories.
	botScript := filepath.Join(tmpA, "workspaces", "flint", "scripts", "ci_probe.sh")
	sharedScript := filepath.Join(tmpA, "workspaces", "_shared", "scripts", "ci_helper.sh")
	tbMust(t, os.WriteFile(botScript, []byte("#!/bin/sh\necho \"bot-probe dir=$PEBBLE_SCRIPTS_DIR shared=$PEBBLE_SHARED_SCRIPTS_DIR\"\n./_shared/scripts/ci_helper.sh\n"), 0o755))
	tbMust(t, os.WriteFile(sharedScript, []byte("#!/bin/sh\necho \"shared-helper-ok\"\n"), 0o755))

	// Sync workspace assets from Host A to Host B.
	mA, err := syncer.BuildManifestWithStore(tmpA, "predator-a0c1", storeA, false)
	tbMust(t, err)
	var items []syncer.RemoteFileApplyItem
	for _, f := range mA.Files {
		data, _, rErr := syncer.ReadSyncedFile(tmpA, f.Path)
		tbMust(t, rErr)
		items = append(items, syncer.RemoteFileApplyItem{Entry: f, Data: data, VerifiedSHA256: f.SHA256})
	}
	_, conflicts, err := syncer.ApplyRemoteFileEntriesBatch(tmpB, "mac-mini", storeB, items)
	tbMust(t, err)
	tbFailIf(t, len(conflicts) != 0, "unexpected sync conflicts: %v", conflicts)

	// Host A goes offline; Host B takes over the portable routine directly.
	capH := &capturePromptHarness{}
	regB := harness.NewRegistry()
	regB.Register(capH)
	hubB := hub.New(cfgB, storeB, nil, regB)
	defer hubB.Close()
	hubB.SetLocalBatteryHook(func() bool { return false })

	idPred, err := mesh.GenerateIdentity()
	tbMust(t, err)
	hubB.RegisterDeviceMeshPeer("predator-a0c1", idPred.PeerID)
	hubB.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{
		PeerID: "predator-a0c1", Name: "Predator", Online: false,
		PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000,
	})

	sched := New(hubB)
	sched.standbyWaitFn = func(context.Context, time.Duration) bool { return true }
	sched.SetStandbyIslandCheck(func(context.Context) (bool, string) { return false, "" })
	now := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	sched.nowFn = func() time.Time { return now }

	portableCI := config.ScheduleConfig{
		ID:           "ci-mail-watch",
		Name:         "CI Watch",
		EveryMinutes: 10,
		WatchCommand: "./scripts/ci_probe.sh",
		Prompt:       "Inspect CI failure.",
	}
	run, err := sched.executeWithSlotKind(context.Background(), "flint", portableCI, "schedule", "", now, "interval")
	tbMust(t, err)
	tbFailIf(t, run == nil || run.Status != "ok", "expected failover host B to execute synced script directly, got run=%+v", run)

	capH.mu.Lock()
	defer capH.mu.Unlock()
	tbFailIf(t, len(capH.prompts) != 1, "expected 1 turn on host B, got %d", len(capH.prompts))
	gotPrompt := capH.prompts[0]
	if !strings.Contains(gotPrompt, "shared-helper-ok") || !strings.Contains(gotPrompt, filepath.Join(tmpB, "workspaces", "flint", "scripts")) {
		t.Fatalf("expected watch probe output from synced scripts + env vars on host B, got:\n%s", gotPrompt)
	}
}

func TestHardPinnedRoutineSkipsGracefullyWhenTargetOffline(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	capH := &capturePromptHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)
	meshEnabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"},
		Node:        &config.NodeConfig{ID: "mac-mini", Name: "Mac mini", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999},
		Bots:        []config.BotConfig{{ID: "lark", Name: "Lark", Workspace: filepath.Join(tmp, "workspaces", "lark"), Harness: "cap"}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	idPred, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("predator-a0c1", idPred.PeerID)
	h.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{
		PeerID: "predator-a0c1", Name: "Predator", Online: false,
		PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000,
	})

	// Omitting FailoverPolicy on a pinned TargetDevice defaults to primary_only (strict pin).
	pinned, err := h.CreateRoutine("lark", config.ScheduleConfig{
		ID:           "fingerprint-browser-job",
		Name:         "Fingerprint Browser Job",
		EveryMinutes: 15,
		TargetDevice: "predator-a0c1",
		WatchCommand: "bash ~/local-browser-check.sh",
		Prompt:       "Run fingerprint browser check.",
	})
	tbMust(t, err)
	tbFailIf(t, pinned.EffectiveFailoverPolicy() != config.RoutineFailoverPrimaryOnly, "expected pinned routine to default to primary_only, got %q", pinned.EffectiveFailoverPolicy())

	s := New(h)
	now := time.Date(2026, 12, 31, 16, 15, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	// Tick 1: skips quietly, records 1 deduplicated "skipped" run (NOT an error, NO harness invocation).
	run1, err := s.executeWithSlotKind(context.Background(), "lark", pinned, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run1 != nil, "expected quiet skip on tick 1, got run=%+v err=%v", run1, err)

	// Tick 2 & 3 while still offline: must NOT spam duplicate skipped runs.
	_, _ = s.executeWithSlotKind(context.Background(), "lark", pinned, "schedule", "", now.Add(15*time.Minute), "interval")
	_, _ = s.executeWithSlotKind(context.Background(), "lark", pinned, "schedule", "", now.Add(30*time.Minute), "interval")

	capH.mu.Lock()
	turns := len(capH.prompts)
	capH.mu.Unlock()
	tbFailIf(t, turns != 0, "pinned offline routine must NEVER fail over and execute locally, got %d turns", turns)

	runs, err := h.ListRoutineRuns("lark", "fingerprint-browser-job", 10)
	tbMust(t, err)
	tbFailIf(t, len(runs) != 1, "expected exactly 1 deduplicated skipped run across 3 offline ticks, got %d: %+v", len(runs), runs)
	tbFailIf(t, runs[0].Status != "skipped" || runs[0].Error != "" || !strings.Contains(runs[0].Output, "Predator"), "unexpected skipped run record: %+v", runs[0])

	// Verify skipped status does NOT raise RoutineErrorCount (no red error badge / alert spam).
	botSt, err := h.Status("lark")
	tbMust(t, err)
	tbFailIf(t, len(botSt) != 1 || botSt[0].RoutineErrorCount != 0, "expected RoutineErrorCount=0 for skipped offline host, got %+v", botSt)

	// Direct manual trigger when target device is offline returns ErrTargetDeviceOffline instead of running locally.
	_, manErr := s.RunNow(context.Background(), "lark", "fingerprint-browser-job")
	tbFailIf(t, !errors.Is(manErr, ErrTargetDeviceOffline), "expected ErrTargetDeviceOffline on manual run when pinned host offline, got %v", manErr)
}
