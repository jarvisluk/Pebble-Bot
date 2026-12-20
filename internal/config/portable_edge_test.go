package config

import (
	"bot-hub/internal/project"
	"testing"
)

func TestEmptyRemoteTimestampDoesNotOverrideValidLocalTimestamp(t *testing.T) {
	validLocal := "2026-12-20T08:00:00.000000000Z"
	if !isLocalNewerThanRemote(validLocal, "") {
		t.Fatal("expected valid local timestamp to be newer than empty remote timestamp")
	}
	if isRemoteStrictlyNewer(validLocal, "") {
		t.Fatal("expected empty remote timestamp NOT to be strictly newer than valid local timestamp")
	}
	if isLocalNewerThanRemote("", validLocal) {
		t.Fatal("expected empty local timestamp NOT to be newer than valid remote timestamp")
	}
	if !isRemoteStrictlyNewer("", validLocal) {
		t.Fatal("expected valid remote timestamp to be strictly newer than empty local timestamp")
	}
	if isLocalNewerThanRemote("", "") || isRemoteStrictlyNewer("", "") {
		t.Fatal("expected both-empty timestamps to return false")
	}

	cfg := &HubConfig{
		DefaultHarness: "claude",
		Bots: []BotConfig{
			{ID: "pebble", Name: "Local Pebble", Harness: "claude"},
		},
		Projects: []project.ProjectConfig{
			{ID: "proj-a", Name: "Local Proj A", UpdatedAt: validLocal},
		},
	}
	bundle := PortableBundle{
		Bots: []PortableBotConfig{
			{ID: "pebble", Deleted: true, UpdatedAt: ""},
		},
		DeletedProjects: []PortableDeletedProject{
			{ID: "proj-a", DeletedAt: ""},
		},
	}
	res, err := ApplyPortableWithOptions(cfg, bundle, PortableApplyOptions{
		LocalBotMeta: map[string]PortableBotMeta{
			"pebble": {UpdatedAt: validLocal},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions: %v", err)
	}
	if res.Changed {
		t.Fatalf("expected empty-timestamp remote deletions not to override locally timestamped entities, got res=%+v", res)
	}
	if len(cfg.Bots) != 1 || cfg.Bots[0].ID != "pebble" {
		t.Fatalf("expected bot pebble preserved, got %+v", cfg.Bots)
	}
	if len(cfg.Projects) != 1 || cfg.Projects[0].ID != "proj-a" {
		t.Fatalf("expected project proj-a preserved, got %+v", cfg.Projects)
	}
}
