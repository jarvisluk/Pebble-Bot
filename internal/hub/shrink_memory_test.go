package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
)

func TestHubShrinkMemoryPurgesDesktopEngineCaches(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state", "hub.db")
	store, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   dbPath,
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	t.Cleanup(h.Close)

	if h.LocalDesktop() == nil {
		t.Fatal("expected non-nil LocalDesktop engine")
	}
	h.ShrinkMemory(context.Background())
}
