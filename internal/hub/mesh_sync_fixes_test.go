package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newMeshSyncTestHub(t *testing.T, rawCfg string) (*Hub, string) {
	t.Helper()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "load config: %v", err)
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h, cfgPath
}

func TestCreateBotInvalidModelOptionsDoesNotDeadlock(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	_, err := h.CreateBot(CreateBotRequest{
		ID:           "badbot",
		Name:         "Bad Bot",
		Harness:      "fake",
		ModelOptions: map[string]string{"": "invalid-empty-key"},
	})
	if err == nil {
		t.Fatal("expected ValidateModelOptions error, got nil")
	}
	done := make(chan struct{})
	go func() {
		_ = h.Bots()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Hub deadlocked after CreateBot ValidateModelOptions failure")
	}
}

func TestGlobalSettingsWriteTimestampsBroadcastAndSyncNotify(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	var mu sync.Mutex
	var syncKinds []string
	h.SetOnLocalSyncChange(func(kind, _ string) {
		mu.Lock()
		syncKinds = append(syncKinds, kind)
		mu.Unlock()
	})
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	drainEvent := func(wantType string) bool {
		deadline := time.After(500 * time.Millisecond)
		for {
			select {
			case ev := <-evCh:
				if ev.Type == wantType {
					return true
				}
			case <-deadline:
				return false
			}
		}
	}

	autoRot := true
	tbMust(t, h.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: &autoRot, MinRotateTokens: 32000}))
	if !drainEvent("settings_changed") {
		t.Fatal("SetSessionContextConfig did not broadcast settings_changed")
	}
	bundle := h.ExportPortableBundle("self")
	if bundle.SessionContext == nil || bundle.SessionContext.UpdatedAt == "" || bundle.SessionContext.MinRotateTokens != 32000 {
		t.Fatalf("ExportPortableBundle missing SessionContext/UpdatedAt: %+v", bundle.SessionContext)
	}

	tbMust(t, h.SetDefaultPermissionMode(config.PermissionModeAsk))
	if !drainEvent("settings_changed") {
		t.Fatal("SetDefaultPermissionMode did not broadcast settings_changed")
	}
	tbMust(t, h.SetDefaultRunningSendMode(config.RunningSendModeQueue))
	if !drainEvent("settings_changed") {
		t.Fatal("SetDefaultRunningSendMode did not broadcast settings_changed")
	}
	enabled := true
	tbMust(t, h.SetMemoryConfig(MemoryConfigPatch{Enabled: &enabled}))
	if !drainEvent("settings_changed") {
		t.Fatal("SetMemoryConfig did not broadcast settings_changed")
	}
	prov, model := config.BackgroundModelProviderHarness, "fast-model"
	tbMust(t, h.SetBackgroundModelConfig(BackgroundModelConfigPatch{Provider: &prov, Model: &model}))
	if !drainEvent("settings_changed") {
		t.Fatal("SetBackgroundModelConfig did not broadcast settings_changed")
	}
	tbMust(t, h.SetSharedUserMD("Always write concise Go."))
	if !drainEvent("settings_changed") {
		t.Fatal("SetSharedUserMD did not broadcast settings_changed")
	}

	bundle2 := h.ExportPortableBundle("self")
	if bundle2.DefaultPermissionMode != config.PermissionModeAsk || bundle2.DefaultPermissionModeUpdatedAt == "" {
		t.Fatalf("missing DefaultPermissionMode/UpdatedAt: %+v", bundle2)
	}
	if bundle2.DefaultRunningSendMode != config.RunningSendModeQueue || bundle2.DefaultRunningSendModeUpdatedAt == "" {
		t.Fatalf("missing DefaultRunningSendMode/UpdatedAt: %+v", bundle2)
	}
	if bundle2.Memory == nil || bundle2.Memory.UpdatedAt == "" {
		t.Fatalf("missing Memory.UpdatedAt: %+v", bundle2.Memory)
	}
	if bundle2.BackgroundModel == nil || bundle2.BackgroundModel.UpdatedAt == "" {
		t.Fatalf("missing BackgroundModel.UpdatedAt: %+v", bundle2.BackgroundModel)
	}

	mu.Lock()
	defer mu.Unlock()
	portableCount, filesCount := 0, 0
	for _, k := range syncKinds {
		switch k {
		case "portable":
			portableCount++
		case "files":
			filesCount++
		}
	}
	if portableCount < 5 || filesCount < 1 {
		t.Fatalf("expected >=5 portable and >=1 files sync notifications, got %v", syncKinds)
	}
}

func TestApplyPortableBundleRollbackAndHotApply(t *testing.T) {
	t.Parallel()
	h, cfgPath := newMeshSyncTestHub(t, `{"primaryBotId":"a","bots":[{"id":"a","name":"Bot A","harness":"fake"},{"id":"b","name":"Bot B","harness":"fake"}]}`)
	boolPtr := func(v bool) *bool { return &v }

	// 1. Hot-apply events for primary bot, sessionContext, defaults, projects, meshSchedule, schedules.
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	futureTS := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	remoteBundle := config.PortableBundle{
		Version:                         1,
		SourceHost:                      "peer-1",
		PrimaryBotID:                    "b",
		PrimaryBotUpdatedAt:             futureTS,
		SessionContext:                  &config.SessionContextConfig{AutoRotate: boolPtr(true), MinRotateTokens: 45000, UpdatedAt: futureTS},
		DefaultPermissionMode:           config.PermissionModeAsk,
		DefaultPermissionModeUpdatedAt:  futureTS,
		DefaultRunningSendMode:          config.RunningSendModeQueue,
		DefaultRunningSendModeUpdatedAt: futureTS,
		CoordinatorCanApprove:           boolPtr(true),
		CoordinatorCanApproveUpdatedAt:  futureTS,
		BackgroundModel:                 &config.BackgroundModelConfig{Provider: config.BackgroundModelProviderHarness, Harness: "fake", Model: "bg-1", UpdatedAt: futureTS},
		MeshSchedule:                    &config.PortableMeshSchedule{DeviceOrder: []string{"peer-1", "self"}, UpdatedAt: futureTS},
		Projects:                        []project.ProjectConfig{{ID: "proj-sync", Name: "Synced Proj", UpdatedAt: futureTS}},
		Bots: []config.PortableBotConfig{
			{ID: "a", Name: "Bot A", PermissionMode: config.PermissionModeAsk, Schedules: []config.ScheduleConfig{{ID: "r1", Name: "R1", EveryMinutes: 30, Prompt: "hi"}}, UpdatedAt: futureTS},
			{ID: "b", Name: "Bot B", UpdatedAt: futureTS},
		},
	}
	res, snap, err := h.ApplyPortableBundleWithOptions(remoteBundle, config.PortableApplyOptions{})
	tbMust(t, err)
	if !res.Changed || snap == nil || snap.PrimaryBotID != "b" {
		t.Fatalf("unexpected apply result: res=%+v snap=%+v", res, snap)
	}

	seen := map[string]int{}
	botStatusIDs := map[string]bool{}
	timeout := time.After(400 * time.Millisecond)
collect:
	for {
		select {
		case ev := <-evCh:
			seen[ev.Type]++
			if ev.Type == "bot_status" && ev.BotID != "" {
				botStatusIDs[ev.BotID] = true
			}
		case <-timeout:
			break collect
		}
	}
	for _, want := range []string{"settings_changed", "projects_changed", "cluster_status", "routine_updated"} {
		if seen[want] == 0 {
			t.Fatalf("expected SSE event %q after ApplyPortableBundleWithOptions, got %v", want, seen)
		}
	}
	if !botStatusIDs["a"] || !botStatusIDs["b"] {
		t.Fatalf("expected bot_status for both old and new primary bots (a & b), got %v", botStatusIDs)
	}

	// 2. Rollback when disk persistence fails (replace config file with a directory).
	tbMust(t, os.Remove(cfgPath))
	tbMust(t, os.MkdirAll(cfgPath, 0o755))

	futureTS2 := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	failBundle := config.PortableBundle{
		Version:                         1,
		SourceHost:                      "peer-2",
		SessionContext:                  &config.SessionContextConfig{AutoRotate: boolPtr(false), MinRotateTokens: 99000, UpdatedAt: futureTS2},
		DefaultPermissionMode:           config.PermissionModePlan,
		DefaultPermissionModeUpdatedAt:  futureTS2,
		DefaultRunningSendMode:          config.RunningSendModeSteer,
		DefaultRunningSendModeUpdatedAt: futureTS2,
		CoordinatorCanApprove:           boolPtr(false),
		CoordinatorCanApproveUpdatedAt:  futureTS2,
		BackgroundModel:                 &config.BackgroundModelConfig{Provider: config.BackgroundModelProviderHarness, Harness: "fake", Model: "should-rollback", UpdatedAt: futureTS2},
	}
	_, _, err = h.ApplyPortableBundleWithOptions(failBundle, config.PortableApplyOptions{})
	if err == nil {
		t.Fatal("expected disk persistence error, got nil")
	}
	after := h.ExportPortableBundle("self")
	if after.DefaultPermissionMode != config.PermissionModeAsk || after.DefaultRunningSendMode != config.RunningSendModeQueue || after.CoordinatorCanApprove == nil || !*after.CoordinatorCanApprove {
		t.Fatalf("global defaults were not rolled back on write error: %+v", after)
	}
	if after.SessionContext == nil || after.SessionContext.MinRotateTokens != 45000 {
		t.Fatalf("SessionContext was not rolled back: %+v", after.SessionContext)
	}
	if after.BackgroundModel == nil || after.BackgroundModel.Model != "bg-1" {
		t.Fatalf("BackgroundModel was not rolled back: %+v", after.BackgroundModel)
	}
}

func TestBotAndRoutineCRUDUpdatesMetaBeforeFastSync(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	var mu sync.Mutex
	var checks []string
	h.SetOnLocalSyncChange(func(kind, _ string) {
		if kind != "portable" {
			return
		}
		meta, err := h.store.LoadPortableMeta()
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if bm, ok := meta.Bots["b"]; ok {
			if bm.Deleted {
				checks = append(checks, "b:deleted")
			} else {
				checks = append(checks, "b:active")
			}
		}
		if bm, ok := meta.Bots["a"]; ok {
			if sm, sok := bm.Schedules["r1"]; sok {
				if sm.Deleted {
					checks = append(checks, "r1:deleted")
				} else {
					checks = append(checks, "r1:active")
				}
			}
		}
	})

	_, err := h.CreateBot(CreateBotRequest{ID: "b", Name: "Bot B", Harness: "fake"})
	tbMust(t, err)
	tbMust(t, h.DeleteBotWithActor("b", "test"))
	_, err = h.RestoreTrashedBot("b")
	tbMust(t, err)
	_, err = h.CreateRoutine("a", config.ScheduleConfig{ID: "r1", Name: "R1", EveryMinutes: 10, Prompt: "ping"})
	tbMust(t, err)
	tbMust(t, h.DeleteRoutine("a", "r1"))

	mu.Lock()
	defer mu.Unlock()
	want := map[string]bool{"b:active": false, "b:deleted": false, "r1:active": false, "r1:deleted": false}
	for _, c := range checks {
		if _, ok := want[c]; ok {
			want[c] = true
		}
	}
	for k, ok := range want {
		if !ok {
			t.Fatalf("expected meta snapshot state %q to be persisted BEFORE notifyLocalSyncChange, saw %v", k, checks)
		}
	}
}

func TestApplyPortableBundleSyncsBotModelAndThinkingOptions(t *testing.T) {
	t.Parallel()
	h, cfgPath := newMeshSyncTestHub(t, `{"defaultHarness":"fake","defaultModel":"gemini-4-neon-medium","bots":[{"id":"pebble","name":"Pebble","harness":"fake","model":"gemini-4-neon-medium","modelOptions":{"effort":"medium"}}]}`)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	futureTS := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	hStr := "fake"
	mStr := "gemini-4-neon-high"
	opts := map[string]string{"effort": "high"}
	bundle := config.PortableBundle{
		Version:    1,
		SourceHost: "macbook",
		Bots: []config.PortableBotConfig{{
			ID:           "pebble",
			Name:         "Pebble",
			Harness:      &hStr,
			Model:        &mStr,
			ModelOptions: &opts,
			UpdatedAt:    futureTS,
		}},
	}
	res, _, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	tbMust(t, err)
	if !res.Changed || len(res.Updated) != 1 || res.Updated[0] != "pebble" {
		t.Fatalf("expected pebble updated, got %+v", res)
	}

	sts, err := h.Status("pebble")
	tbMust(t, err)
	if len(sts) != 1 || sts[0].Model != "gemini-4-neon-high" || sts[0].ModelOptions["effort"] != "high" {
		t.Fatalf("expected synced model and thinking effort in BotStatus, got %+v", sts)
	}

	var gotSSE *BotStatus
	timeout := time.After(2 * time.Second)
	for gotSSE == nil {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" && ev.BotID == "pebble" {
				if st, ok := ev.Payload.(BotStatus); ok {
					gotSSE = &st
				}
			}
		case <-timeout:
			t.Fatal("timed out waiting for bot_status SSE after portable model sync")
		}
	}
	if gotSSE.Model != "gemini-4-neon-high" || gotSSE.ModelOptions["effort"] != "high" {
		t.Fatalf("SSE bot_status did not carry synced model/options: %+v", gotSSE)
	}

	h.Close()
	reloaded, _, err := config.Load(filepath.Dir(filepath.Dir(cfgPath)), cfgPath)
	tbMust(t, err)
	if len(reloaded.Bots) != 1 || reloaded.Bots[0].Model != "gemini-4-neon-high" || reloaded.Bots[0].ModelOptions["effort"] != "high" {
		t.Fatalf("expected synced model and thinking effort persisted to bots.json, got %+v", reloaded.Bots)
	}
}

func TestApplyPortableSettingsSyncsGlobalDefaultsAndDesktopWorker(t *testing.T) {
	t.Parallel()
	h, cfgPath := newMeshSyncTestHub(t, `{"defaultHarness":"fake","defaultModel":"gemini-4-neon-medium","bots":[{"id":"pebble","name":"Pebble"}]}`)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	remoteCfg := &config.HubConfig{
		DefaultHarness:          "agy",
		DefaultHarnessUpdatedAt: "2026-12-18T02:00:00.000000000Z",
		DefaultModel:            "gemini-4-neon-high",
		DefaultModels:           map[string]string{"agy": "gemini-4-neon-xhigh"},
		DefaultModelsUpdatedAt:  "2026-12-18T02:00:00.000000000Z",
		DesktopHarness:          "claude",
		DesktopModel:            "claude-sonnet-4-6",
		DesktopWorkerUpdatedAt:  "2026-12-18T02:00:00.000000000Z",
	}
	bundle := config.ExportPortableSettings(remoteCfg, "macbook")

	res, _, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	tbMust(t, err)
	if !res.Changed {
		t.Fatalf("expected settings-only portable bundle to report Changed=true")
	}
	if h.DefaultHarness() != "agy" {
		t.Fatalf("expected DefaultHarness=agy, got %q", h.DefaultHarness())
	}
	defModel, perHarness := h.DefaultModelsSnapshot()
	if defModel != "gemini-4-neon-high" || perHarness["agy"] != "gemini-4-neon-xhigh" {
		t.Fatalf("expected synced default models, got default=%q perHarness=%v", defModel, perHarness)
	}
	deskH, deskM := h.DesktopWorkerSnapshot()
	if deskH != "claude" || deskM != "claude-sonnet-4-6" {
		t.Fatalf("expected synced desktop worker claude/claude-sonnet-4-6, got %q/%q", deskH, deskM)
	}

	sts, err := h.Status("pebble")
	tbMust(t, err)
	if len(sts) != 1 || sts[0].Harness != "agy" || sts[0].Model != "gemini-4-neon-xhigh" {
		t.Fatalf("expected inherited bot lane refreshed to agy/gemini-4-neon-xhigh, got %+v", sts)
	}

	var gotSettings, gotBot bool
	timeout := time.After(2 * time.Second)
	for !(gotSettings && gotBot) {
		select {
		case ev := <-evCh:
			if ev.Type == "settings_changed" {
				gotSettings = true
			}
			if ev.Type == "bot_status" && ev.BotID == "pebble" {
				if st, ok := ev.Payload.(BotStatus); ok && st.Harness == "agy" && st.Model == "gemini-4-neon-xhigh" {
					gotBot = true
				}
			}
		case <-timeout:
			t.Fatalf("timed out waiting for SSE events (settings=%v bot=%v)", gotSettings, gotBot)
		}
	}

	h.Close()
	reloaded, _, err := config.Load(filepath.Dir(filepath.Dir(cfgPath)), cfgPath)
	tbMust(t, err)
	if reloaded.DefaultHarness != "agy" || reloaded.DefaultModel != "gemini-4-neon-high" || reloaded.DefaultModels["agy"] != "gemini-4-neon-xhigh" || reloaded.DesktopHarness != "claude" || reloaded.DesktopModel != "claude-sonnet-4-6" {
		t.Fatalf("expected synced global defaults and desktop worker persisted to bots.json, got %+v", reloaded)
	}
}

func TestSyncSingleBotPortableMetaConcurrentNoStaleRollback(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"defaultHarness":"fake","bots":[{"id":"pebble","name":"Pebble","model":"m0"}]}`)
	defer h.Close()

	// Warm up portableMeta cache.
	h.SyncSingleBotPortableMeta("pebble")

	const iters = 30
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		maxSeen string
	)
	for i := 1; i <= iters; i++ {
		model := fmt.Sprintf("m%d", i)
		h.lanesMu.Lock()
		h.cfg.Bots[0].Model = model
		h.lanesMu.Unlock()

		ready := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.syncSingleBotPortableMetaWithNotify("pebble", func() {
				bundle := h.ExportPortableBotsBundle("local", []string{"pebble"})
				var ts string
				if len(bundle.Bots) > 0 {
					ts = bundle.Bots[0].UpdatedAt
				}
				mu.Lock()
				if ts == "" {
					t.Errorf("expected non-empty BotMeta.UpdatedAt on cache ready")
				} else if maxSeen != "" && ts < maxSeen {
					t.Errorf("portableMeta timestamp regressed: got %s < maxSeen %s", ts, maxSeen)
				} else if ts > maxSeen {
					maxSeen = ts
				}
				mu.Unlock()
				close(ready)
			})
		}()
		<-ready
	}
	wg.Wait()

	h.portableMetaMu.RLock()
	cachedTS := h.portableMetaCached.Bots["pebble"].UpdatedAt
	h.portableMetaMu.RUnlock()
	if cachedTS < maxSeen {
		t.Fatalf("in-memory portableMetaCached regressed: got %s < maxSeen %s", cachedTS, maxSeen)
	}
	storeMeta, err := h.store.LoadPortableMeta()
	tbMust(t, err)
	if storeMeta.Bots["pebble"].UpdatedAt < maxSeen {
		t.Fatalf("persisted store portableMeta regressed: got %s < maxSeen %s", storeMeta.Bots["pebble"].UpdatedAt, maxSeen)
	}
}

func TestExportPortableBundleConcurrentUpdateBotNoFieldTSRollback(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"defaultHarness":"fake","bots":[{"id":"pebble","name":"Pebble","model":"m0","desktopTarget":"local"}]}`)
	defer h.Close()

	h.SyncPortableMetaSnapshot()

	done := make(chan struct{})
	var exportWG sync.WaitGroup
	exportWG.Add(1)
	go func() {
		defer exportWG.Done()
		for {
			select {
			case <-done:
				return
			default:
				h.markPortableEntitiesDirty()
				_ = h.ExportPortableBundle("local")
			}
		}
	}()

	var maxDTTS string
	for i := 0; i < 40; i++ {
		model := fmt.Sprintf("openai/gpt-5.%d", i%5)
		dt := fmt.Sprintf("host:bench-a:virtual:slot-%d", i%3)
		_, err := h.UpdateBot("pebble", BotUpdate{
			Model:         &model,
			DesktopTarget: &dt,
		})
		tbMust(t, err)
		b := h.ExportPortableBotsBundle("local", []string{"pebble"})
		if len(b.Bots) != 1 {
			t.Fatalf("iter %d: expected 1 bot in bundle", i)
		}
		dtTS := b.Bots[0].FieldUpdatedAt["desktopTarget"]
		if dtTS == "" {
			t.Fatalf("iter %d: missing desktopTarget FieldUpdatedAt", i)
		}
		if maxDTTS != "" && dtTS <= maxDTTS {
			close(done)
			exportWG.Wait()
			t.Fatalf("iter %d: desktopTarget FieldUpdatedAt failed to advance (got %s <= prev %s)", i, dtTS, maxDTTS)
		}
		maxDTTS = dtTS
	}
	close(done)
	exportWG.Wait()
}
