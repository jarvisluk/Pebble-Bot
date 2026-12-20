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
	ent, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID)
	if err != nil || !ok || !ent.Deleted {
		t.Fatalf("expected assistant tombstone in eventlog, got ok=%v deleted=%v err=%v", ok, ent.Deleted, err)
	}

	h.SyncPortableMetaSnapshot()

	entAfter, okAfter, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID)
	if err != nil || !okAfter || !entAfter.Deleted {
		t.Fatalf("passive SyncPortableMetaSnapshot resurrected tombstoned bot in eventlog: ok=%v deleted=%v err=%v", okAfter, entAfter.Deleted, err)
	}
	meta, err := h.store.LoadPortableMeta()
	if err != nil {
		t.Fatalf("LoadPortableMeta: %v", err)
	}
	if bm := meta.Bots[config.StarterBotID]; !bm.Deleted {
		t.Fatalf("passive SyncPortableMetaSnapshot cleared local portableMeta tombstone: %+v", bm)
	}

	h.SyncPortableMetaSnapshotForBot(config.StarterBotID)
	entExplicit, okExplicit, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, config.StarterBotID)
	if err != nil || !okExplicit || entExplicit.Deleted {
		t.Fatalf("explicit SyncPortableMetaSnapshotForBot failed to resurrect bot: ok=%v deleted=%v err=%v", okExplicit, entExplicit.Deleted, err)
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
