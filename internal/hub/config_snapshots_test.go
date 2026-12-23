package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigSnapshotsAutoRecordDedupDiffAndRollback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	histDir := filepath.Join(dir, "history")
	enabled := true

	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		ConfigPath:     cfgPath,
		PrimaryBotID:   "pebble",
		DefaultHarness: "agy",
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     3789,
			APIToken: "local-secret-api-token",
		},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{URL: "http://10.0.0.2:3789", Token: "local-secret-peer-token"},
			},
		},
		Mesh: &config.MeshConfig{
			DeviceOrder: []string{"predator", "macbook", "mac-mini", "windows"},
		},
		ConfigHistory: &config.ConfigHistoryConfig{
			Enabled: &enabled,
			RepoDir: histDir,
		},
		Bots: []config.BotConfig{
			{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: filepath.Join(dir, "ws", "pebble")},
			{ID: "slate", Name: "Slate", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: filepath.Join(dir, "ws", "slate")},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatalf("SaveLocal: %v", err)
	}

	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer store.Close()

	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	ctx := context.Background()
	h.SyncPortableMetaSnapshot()
	h.FlushConfigSnapshots(ctx)

	st, err := h.ListConfigSnapshots(ctx, 20)
	if err != nil {
		t.Fatalf("ListConfigSnapshots: %v", err)
	}
	if !st.Enabled || st.RepoDir != histDir {
		t.Fatalf("unexpected snapshot status: %+v", st)
	}
	if len(st.Items) != 1 {
		t.Fatalf("expected 1 initial bootstrap snapshot, got %d (%+v)", len(st.Items), st.Items)
	}
	initialRev := st.Items[0].Rev
	if st.Items[0].Trigger != "bootstrap" {
		t.Fatalf("expected bootstrap trigger, got %q", st.Items[0].Trigger)
	}

	// Verify local secrets never leaked into the Git repo working tree.
	for _, rel := range []string{"bundle.json", "settings.json", "projects.json", "bots/pebble.json", "bots/slate.json"} {
		raw, err := os.ReadFile(filepath.Join(histDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("expected snapshot file %s: %v", rel, err)
		}
		if strings.Contains(string(raw), "local-secret-api-token") || strings.Contains(string(raw), "local-secret-peer-token") {
			t.Fatalf("snapshot file %s leaked local secret", rel)
		}
	}

	// Re-recording identical config must be deduplicated.
	_, created, err := h.RecordConfigSnapshotNow(ctx, "manual", "tester", "noop")
	if err != nil {
		t.Fatalf("RecordConfigSnapshotNow noop: %v", err)
	}
	if created {
		t.Fatalf("expected duplicate snapshot to be skipped")
	}

	// Simulate a remote mesh sync overwriting both bots to opencode.
	opencode := "opencode"
	otherModel := "zai-coding-plan/glm-4.7"
	futureTS := time.Now().UTC().Add(2 * time.Minute).Format(state.FixedWidthUTCFormat)
	remoteBundle := config.PortableBundle{
		Version:    1,
		UpdatedAt:  futureTS,
		SourceHost: "luzr9000p-83fd",
		Bots: []config.PortableBotConfig{
			{ID: "pebble", Name: "Pebble", Harness: &opencode, Model: &otherModel, UpdatedAt: futureTS, UpdatedBy: "luzr9000p-83fd"},
			{ID: "slate", Name: "Slate", Harness: &opencode, Model: &otherModel, UpdatedAt: futureTS, UpdatedBy: "luzr9000p-83fd"},
		},
	}
	applyRes, _, err := h.ApplyPortableBundleWithOptions(remoteBundle, config.PortableApplyOptions{
		ForceRemoteBots: map[string]bool{"pebble": true, "slate": true},
	})
	if err != nil {
		t.Fatalf("ApplyPortableBundleWithOptions: %v", err)
	}
	if !applyRes.Changed {
		t.Fatalf("expected remote bundle to change bots")
	}
	h.FlushConfigSnapshots(ctx)

	st, err = h.ListConfigSnapshots(ctx, 20)
	if err != nil {
		t.Fatalf("ListConfigSnapshots after sync: %v", err)
	}
	if len(st.Items) != 2 {
		t.Fatalf("expected 2 snapshots after sync, got %d", len(st.Items))
	}
	if st.Items[0].Trigger != "sync" || st.Items[0].Actor != "luzr9000p-83fd" {
		t.Fatalf("expected sync snapshot attributed to luzr9000p-83fd, got %+v", st.Items[0])
	}

	// Diff against initial snapshot should clearly flag both bots' harness/model changes.
	diff, err := h.DiffConfigSnapshot(ctx, initialRev)
	if err != nil {
		t.Fatalf("DiffConfigSnapshot: %v", err)
	}
	if !diff.HasChanges || len(diff.BotsChanged) != 2 {
		t.Fatalf("expected 2 changed bots in diff, got %+v", diff)
	}
	if !strings.Contains(diff.UnifiedDiff, "opencode") || !strings.Contains(diff.UnifiedDiff, "agy") {
		t.Fatalf("expected unified diff to show opencode vs agy, got:\n%s", diff.UnifiedDiff)
	}

	// Dry-run rollback must preview without mutating live bots.
	dryRes, err := h.RollbackConfigSnapshot(ctx, initialRev, ConfigRollbackOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run RollbackConfigSnapshot: %v", err)
	}
	if dryRes.Applied || !dryRes.DryRun || !dryRes.Changed {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if got := h.ExportPortableBundle("self").Bots[0].Harness; got == nil || *got != "opencode" {
		t.Fatalf("dry-run mutated live bot harness: %v", got)
	}

	// Selective rollback of only pebble.
	selRes, err := h.RollbackConfigSnapshot(ctx, initialRev, ConfigRollbackOptions{BotIDs: []string{"pebble"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("selective RollbackConfigSnapshot: %v", err)
	}
	if !selRes.Applied || !selRes.Changed || selRes.PostRollbackRev == "" {
		t.Fatalf("unexpected selective rollback result: %+v", selRes)
	}
	botsByID := map[string]config.BotConfig{}
	h.lanesMu.RLock()
	for _, b := range h.cfg.Bots {
		botsByID[b.ID] = b
	}
	h.lanesMu.RUnlock()
	if botsByID["pebble"].Harness != "agy" || botsByID["slate"].Harness != "opencode" {
		t.Fatalf("expected pebble=agy and slate=opencode after selective rollback, got pebble=%s slate=%s",
			botsByID["pebble"].Harness, botsByID["slate"].Harness)
	}

	// Full rollback restores slate as well while preserving local-only tokens.
	fullRes, err := h.RollbackConfigSnapshot(ctx, initialRev, ConfigRollbackOptions{Actor: "admin"})
	if err != nil {
		t.Fatalf("full RollbackConfigSnapshot: %v", err)
	}
	if !fullRes.Applied || !fullRes.Changed {
		t.Fatalf("unexpected full rollback result: %+v", fullRes)
	}
	h.lanesMu.RLock()
	for _, b := range h.cfg.Bots {
		botsByID[b.ID] = b
	}
	gotAPIToken := h.cfg.HTTP.APIToken
	gotPeerToken := h.cfg.Sync.Peers[0].Token
	h.lanesMu.RUnlock()
	if botsByID["pebble"].Harness != "agy" || botsByID["slate"].Harness != "agy" {
		t.Fatalf("expected both bots restored to agy, got pebble=%s slate=%s",
			botsByID["pebble"].Harness, botsByID["slate"].Harness)
	}
	if gotAPIToken != "local-secret-api-token" || gotPeerToken != "local-secret-peer-token" {
		t.Fatalf("rollback clobbered local secrets: apiToken=%q peerToken=%q", gotAPIToken, gotPeerToken)
	}
}

func TestConfigSnapshotsRejectInvalidRev(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "  ", "-n", "--exec=evil", "HEAD..main", "rev;whoami", "rev name"} {
		if _, err := validateSnapshotRev(bad); err == nil {
			t.Fatalf("expected validateSnapshotRev(%q) to fail", bad)
		}
	}
	for _, ok := range []string{"HEAD", "HEAD~1", "abc1234", "abc1234567890def"} {
		if _, err := validateSnapshotRev(ok); err != nil {
			t.Fatalf("expected validateSnapshotRev(%q) to pass, got %v", ok, err)
		}
	}
}
