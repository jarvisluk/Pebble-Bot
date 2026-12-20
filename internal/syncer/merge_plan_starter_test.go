package syncer

import (
	"bot-hub/internal/config"
	"testing"
)

func TestBuildJoinMergePlanSkipsUnmodifiedStarterAssistant(t *testing.T) {
	freshLocal := &config.HubConfig{
		Bots: []config.BotConfig{
			{
				ID:          config.StarterBotID,
				Name:        config.StarterBotName,
				Description: config.StarterBotDescription,
				Color:       config.StarterBotColor,
			},
		},
	}
	remote := config.PortableBundle{
		SourceHost: "mac-mini",
		Bots: []config.PortableBotConfig{
			{ID: "pebble", Name: "Pebble", Description: "Chief"},
			{ID: "forge", Name: "Forge", Description: "Code"},
		},
	}
	plan := BuildJoinMergePlan(freshLocal, remote, "macbook-pro")
	if plan.Summary.BotsKeepLocalOnly != 0 || plan.Summary.BotsCollision != 0 || plan.Summary.BotsAddFromRemote != 2 {
		t.Fatalf("expected unmodified starter assistant skipped in join preview, got summary=%+v bots=%+v", plan.Summary, plan.Bots)
	}
	for _, item := range plan.Bots {
		if item.BotID == config.StarterBotID {
			t.Fatalf("did not expect starter assistant in merge plan, got %+v", plan.Bots)
		}
	}

	// If local starter assistant was modified by the user, keep it in the merge plan.
	modifiedLocal := &config.HubConfig{
		Bots: []config.BotConfig{
			{
				ID:          config.StarterBotID,
				Name:        "My Custom Assistant",
				Description: "Customized",
				Color:       config.StarterBotColor,
			},
		},
	}
	modPlan := BuildJoinMergePlan(modifiedLocal, remote, "macbook-pro")
	if modPlan.Summary.BotsKeepLocalOnly != 1 {
		t.Fatalf("expected modified local assistant preserved in merge plan, got summary=%+v", modPlan.Summary)
	}
}
