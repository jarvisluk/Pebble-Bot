package hub

import (
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestHubSetUIModePlanAPreservesLegacyModeAndMonotonicGlobalUpdatedAt(t *testing.T) {
	cfg := &config.HubConfig{
		Node: &config.NodeConfig{ID: "macbook-pro", Name: "MacBook Pro"},
		UIMode: &config.UIModeConfig{
			Mode:       config.UIModeDeveloper,
			ChatDetail: config.ChatDetailDetailed,
			UpdatedAt:  "2027-01-01T01:00:00Z",
		},
	}
	h := &Hub{cfg: cfg}

	// Plan A client syncs only chatDetail + chatFlags (omitting legacy mode).
	if err := h.SetUIMode(&config.UIModeConfig{
		ChatDetail:       config.ChatDetailMinimal,
		ChatFlags:        map[string]bool{config.ChatFlagTools: true},
		ExplicitlyChosen: true,
	}); err != nil {
		t.Fatalf("SetUIMode: %v", err)
	}

	got := h.UIMode()
	if got == nil {
		t.Fatalf("expected non-nil UIMode")
	}
	if got.Mode != config.UIModeDeveloper {
		t.Fatalf("expected legacy mode %q preserved when omitted, got %q", config.UIModeDeveloper, got.Mode)
	}
	if got.ChatDetail != config.ChatDetailMinimal || !got.ChatFlags[config.ChatFlagTools] {
		t.Fatalf("unexpected chatDetail/chatFlags: %+v", got)
	}
	prevTS, err := time.Parse(time.RFC3339Nano, "2027-01-01T01:00:00Z")
	if err != nil {
		t.Fatalf("parse prevTS: %v", err)
	}
	gotTS, err := time.Parse(time.RFC3339Nano, got.UpdatedAt)
	if err != nil {
		t.Fatalf("parse got.UpdatedAt %q: %v", got.UpdatedAt, err)
	}
	if !gotTS.After(prevTS) {
		t.Fatalf("expected monotonic UpdatedAt after %v, got %q", prevTS, got.UpdatedAt)
	}

	resolved := h.ResolvedUIMode("macbook-pro")
	if resolved.ChatDetail != config.ChatDetailMinimal || !resolved.ChatCustom || !resolved.ChatFlags[config.ChatFlagTools] {
		t.Fatalf("unexpected resolved UIMode: %+v", resolved)
	}
	if resolved.GlobalUpdatedAt != got.UpdatedAt {
		t.Fatalf("expected GlobalUpdatedAt=%q, got %q", got.UpdatedAt, resolved.GlobalUpdatedAt)
	}
}
