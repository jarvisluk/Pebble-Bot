package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"path/filepath"
	"testing"
	"time"
)

func newTestHubWithEventLog(t *testing.T, bots []config.BotConfig, primaryID string) (*Hub, *eventlog.Log) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	cfg := &config.HubConfig{
		ProjectRoot:  dir,
		ConfigPath:   cfgPath,
		SharedDir:    filepath.Join(dir, "workspaces", "_shared"),
		StateFile:    filepath.Join(dir, "state", "hub.db"),
		MessagesDir:  filepath.Join(dir, "state", "messages"),
		PrimaryBotID: primaryID,
		Bots:         bots,
	}
	for i := range cfg.Bots {
		if cfg.Bots[i].Workspace == "" {
			cfg.Bots[i].Workspace = filepath.Join(dir, "workspaces", cfg.Bots[i].ID)
		}
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatalf("SaveLocal: %v", err)
	}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	h := New(cfg, st, nil, harness.NewRegistry())
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	evLog, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), priv)
	if err != nil {
		t.Fatalf("OpenEventLog: %v", err)
	}
	t.Cleanup(h.Close)
	return h, evLog
}

func TestPassiveSyncDoesNotResurrectTombstonedBotInEventLogOrMeta(t *testing.T) {
	starter := config.BotConfig{
		ID:          config.StarterBotID,
		Name:        config.StarterBotName,
		Description: config.StarterBotDescription,
		Color:       config.StarterBotColor,
		Harness:     "opencode",
	}
	chief := config.BotConfig{
		ID:      "pebble",
		Name:    "Pebble",
		Tag:     "Chief",
		Harness: "opencode",
	}
	h, evLog := newTestHubWithEventLog(t, []config.BotConfig{chief, starter}, "pebble")

	h.RecordBotDeletionTombstone(config.StarterBotID)

	ctx := context.Background()
	// Bot entity streams are no longer dual-written to eventlog.db; tombstones live in portableMeta.
	if ent, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID); err != nil {
		t.Fatalf("GetEntity: %v", err)
	} else if ok {
		t.Fatalf("expected no bot.* entity dual-write in eventlog, got %+v", ent)
	}
	metaBefore, err := h.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta: %v", err)
	}
	if bm := metaBefore.Bots[config.StarterBotID]; !bm.Deleted {
		t.Fatalf("expected assistant tombstone in portableMeta, got %+v", bm)
	}

	h.SyncPortableMetaSnapshot()

	meta, err := h.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta: %v", err)
	}
	if bm := meta.Bots[config.StarterBotID]; !bm.Deleted {
		t.Fatalf("passive SyncPortableMetaSnapshot cleared local portableMeta tombstone: %+v", bm)
	}
	if entAfter, okAfter, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID); err != nil {
		t.Fatalf("GetEntity after passive sync: %v", err)
	} else if okAfter {
		t.Fatalf("expected no bot.* entity dual-write after passive sync, got %+v", entAfter)
	}

	h.SyncPortableMetaSnapshotForBot(config.StarterBotID)
	metaExplicit, err := h.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta after explicit sync: %v", err)
	}
	if bm := metaExplicit.Bots[config.StarterBotID]; bm.Deleted {
		t.Fatalf("explicit SyncPortableMetaSnapshotForBot failed to resurrect bot in portableMeta: %+v", bm)
	}
}

func TestPendingInitialMeshSyncSuppressesStarterBotAndReplacesOnRemoteBundle(t *testing.T) {
	starter := config.BotConfig{
		ID:          config.StarterBotID,
		Name:        config.StarterBotName,
		Description: config.StarterBotDescription,
		Color:       config.StarterBotColor,
		Harness:     "opencode",
	}
	h, evLog := newTestHubWithEventLog(t, []config.BotConfig{starter}, config.StarterBotID)
	if err := h.store.SetMeta("pending_initial_mesh_sync", "1"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	h.SyncPortableMetaSnapshot()

	ctx := context.Background()
	if ent, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID); err != nil {
		t.Fatalf("GetEntity: %v", err)
	} else if ok {
		t.Fatalf("expected starter bot NOT to be published while pending_initial_mesh_sync=1, got %+v", ent)
	}

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	bundle := config.PortableBundle{
		Version:      1,
		SourceHost:   "remote-chief",
		PrimaryBotID: "pebble",
		Bots: []config.PortableBotConfig{
			{
				ID:          "pebble",
				Name:        "Pebble",
				Tag:         "Chief",
				Description: "Chief of staff",
				UpdatedAt:   nowStr,
				UpdatedBy:   "remote-chief",
			},
		},
	}
	res, cfgSnap, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableBundleWithOptions: %v", err)
	}
	if !res.Changed {
		t.Fatalf("expected bundle apply to change config")
	}
	if cfgSnap.PrimaryBotID != "pebble" {
		t.Fatalf("expected primaryBotId=pebble, got %q", cfgSnap.PrimaryBotID)
	}
	if len(cfgSnap.Bots) != 1 || cfgSnap.Bots[0].ID != "pebble" {
		t.Fatalf("expected starter assistant bot to be replaced by remote pebble bot, got %+v", cfgSnap.Bots)
	}
	if h.isPendingInitialMeshSync() {
		t.Fatalf("expected pending_initial_mesh_sync to be cleared after applying remote bundle")
	}
}

func TestPassiveBootstrapDoesNotOverwriteExistingClusterBotConfig(t *testing.T) {
	// Existing high-priority cluster node with explicit agy config + real timestamp.
	predator, _ := newTestHubWithEventLog(t, []config.BotConfig{
		{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium"},
	}, "pebble")
	predator.SyncPortableMetaSnapshotForBot("pebble")

	predMeta, err := predator.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta(predator): %v", err)
	}
	if predMeta.Bots["pebble"].UpdatedAt == "" {
		t.Fatalf("expected explicit SyncPortableMetaSnapshotForBot to stamp UpdatedAt")
	}

	// Fresh or reset lower-priority node boots later with stale/default opencode config
	// and an empty sync_portable_meta_v1.
	freshNode, _ := newTestHubWithEventLog(t, []config.BotConfig{
		{ID: "pebble", Name: "Pebble", Harness: "opencode"},
	}, "pebble")
	freshNode.SyncPortableMetaSnapshot()

	freshMeta, err := freshNode.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta(freshNode): %v", err)
	}
	if got := freshMeta.Bots["pebble"].UpdatedAt; got != "" {
		t.Fatalf("expected passive bootstrap UpdatedAt to be empty, got %q", got)
	}

	// 1. Fresh node pushes its bundle to predator: predator must NOT be overwritten to opencode.
	freshBundle := freshNode.ExportPortableBundle("luzr9000p-83fd")
	res, snap, err := predator.ApplyPortableBundleWithOptions(freshBundle, config.PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableBundle(fresh -> predator): %v", err)
	}
	if res.Changed {
		t.Fatalf("expected predator to reject untimestamped fresh node bundle, got changed=%+v", res)
	}
	if snap.Bots[0].Harness != "agy" || snap.Bots[0].Model != "gemini-4-neon-medium" {
		t.Fatalf("predator bot overwritten by fresh node: harness=%q model=%q", snap.Bots[0].Harness, snap.Bots[0].Model)
	}

	// 2. Predator pushes its bundle to freshNode: freshNode must accept agy.
	predBundle := predator.ExportPortableBundle("predator-a0c1")
	res2, snap2, err := freshNode.ApplyPortableBundleWithOptions(predBundle, config.PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableBundle(predator -> fresh): %v", err)
	}
	if !res2.Changed || snap2.Bots[0].Harness != "agy" || snap2.Bots[0].Model != "gemini-4-neon-medium" {
		t.Fatalf("expected freshNode to adopt predator agy config, got changed=%v harness=%q model=%q", res2.Changed, snap2.Bots[0].Harness, snap2.Bots[0].Model)
	}
}
