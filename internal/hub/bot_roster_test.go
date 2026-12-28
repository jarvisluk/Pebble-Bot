package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"path/filepath"
	"testing"
)

func TestBotRosterReflectsLiveMutations(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "hub.db"),
		DefaultHarness: "fake",
		PrimaryBotID:   "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Pebble", Tag: "Chief", Description: "Coordinator", Workspace: filepath.Join(tmp, "workspaces", "chief"), Harness: "fake"},
			{ID: "vault", Name: "Secret", Tag: "Priv", Description: "Private assistant", Workspace: filepath.Join(tmp, "workspaces", "vault"), Harness: "fake", PrivateSessions: true},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	roster := h.BotRoster()
	if len(roster) != 2 {
		t.Fatalf("expected 2 bots in roster, got %d", len(roster))
	}
	tbFailIf(t, roster[0].ID != "chief" || roster[0].Name != "Pebble" || roster[0].Tag != "Chief" || roster[0].Description != "Coordinator" || !roster[0].IsPrimary || roster[0].PrivateSessions, "unexpected chief entry: %+v", roster[0])
	tbFailIf(t, roster[1].ID != "vault" || roster[1].Name != "Secret" || roster[1].Tag != "Priv" || roster[1].Description != "Private assistant" || roster[1].IsPrimary || !roster[1].PrivateSessions, "unexpected vault entry: %+v", roster[1])

	// Create a new bot and immediately verify live roster reflects it.
	_, err = h.CreateBot(CreateBotRequest{ID: "prism", Name: "Prism", Tag: "PM", Description: "Product decisions", Harness: "fake"})
	tbMust(t, err)
	roster = h.BotRoster()
	if len(roster) != 3 {
		t.Fatalf("expected 3 bots after create, got %d", len(roster))
	}
	tbFailIf(t, roster[2].ID != "prism" || roster[2].Name != "Prism" || roster[2].Tag != "PM" || roster[2].Description != "Product decisions", "unexpected created bot in roster: %+v", roster[2])

	// Rename and update tag/description; roster immediately updates.
	newName, newTag, newDesc := "Prism PM", "Product", "User scenarios and MVP scoping"
	_, err = h.UpdateBot("prism", BotUpdate{Name: &newName, Tag: &newTag, Description: &newDesc})
	tbMust(t, err)
	roster = h.BotRoster()
	tbFailIf(t, roster[2].Name != newName || roster[2].Tag != newTag || roster[2].Description != newDesc, "expected updated roster metadata, got %+v", roster[2])

	// Delete bot; roster removes it immediately.
	tbMust(t, h.DeleteBot("prism"))
	roster = h.BotRoster()
	if len(roster) != 2 {
		t.Fatalf("expected 2 bots after delete, got %d", len(roster))
	}
}
