package syncer

import (
	"encoding/json"
	"strings"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/project"
)

func TestBuildJoinMergePlanClassifiesBotsAndProjects(t *testing.T) {
	t.Parallel()

	localCfg := &config.HubConfig{
		Bots: []config.BotConfig{
			{
				ID:          "assistant",
				Name:        "MacBook Assistant",
				Description: "Local personal assistant",
				Schedules:   []config.ScheduleConfig{{ID: "local-daily", Name: "Local Daily", DailyAt: "08:00", Prompt: "hi"}},
			},
			{
				ID:          "ops",
				Name:        "Ops",
				Description: "Same everywhere",
			},
			{
				ID:          "writer",
				Name:        "Local Writer",
				Description: "Only on laptop",
			},
		},
		Projects: []project.ProjectConfig{
			{
				ID:         "app",
				Name:       "Local App",
				RootCommit: "1111111111111111111111111111111111111111",
			},
			{
				ID:         "my-sdk",
				Name:       "Local SDK Alias",
				RootCommit: "2222222222222222222222222222222222222222",
			},
			{
				ID:         "common",
				Name:       "Common",
				RootCommit: "3333333333333333333333333333333333333333",
			},
			{
				ID:         "laptop-only",
				Name:       "Laptop Only",
				RootCommit: "4444444444444444444444444444444444444444",
			},
		},
	}

	remoteBundle := config.PortableBundle{
		Version:    1,
		SourceHost: "mac-mini",
		Bots: []config.PortableBotConfig{
			{
				ID:          "assistant",
				Name:        "Mac mini Assistant",
				Description: "Primary home server assistant",
				UpdatedAt:   "2026-12-12T10:00:00Z",
			},
			{
				ID:          "ops",
				Name:        "Ops",
				Description: "Same everywhere",
			},
			{
				ID:          "coder",
				Name:        "Coder",
				Description: "Remote coding bot",
			},
			{
				ID:      "old-deleted",
				Deleted: true,
			},
		},
		Projects: []project.ProjectConfig{
			{
				ID:         "app",
				Name:       "Remote Unrelated App",
				RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			},
			{
				ID:         "pebble-sdk",
				Name:       "Pebble SDK",
				RootCommit: "2222222222222222222222222222222222222222",
			},
			{
				ID:         "common",
				Name:       "Common",
				RootCommit: "3333333333333333333333333333333333333333",
			},
			{
				ID:         "server-only",
				Name:       "Server Only",
				RootCommit: "5555555555555555555555555555555555555555",
			},
		},
	}

	plan := BuildJoinMergePlan(localCfg, remoteBundle, "MacBook.Pro")
	if !plan.Summary.RequiresResolution {
		t.Fatalf("expected RequiresResolution=true, got %+v", plan.Summary)
	}
	if plan.Summary.BotsCollision != 1 || plan.Summary.BotsIdentical != 1 || plan.Summary.BotsAddFromRemote != 1 || plan.Summary.BotsKeepLocalOnly != 1 {
		t.Fatalf("unexpected bot summary: %+v", plan.Summary)
	}
	if plan.Summary.ProjectsIDCollisionDiffRepo != 1 || plan.Summary.ProjectsSameRepoDiffID != 1 || plan.Summary.ProjectsIdentical != 1 || plan.Summary.ProjectsAddFromRemote != 1 || plan.Summary.ProjectsKeepLocalOnly != 1 {
		t.Fatalf("unexpected project summary: %+v", plan.Summary)
	}

	botsByID := make(map[string]BotMergeItem, len(plan.Bots))
	for _, b := range plan.Bots {
		botsByID[b.BotID] = b
	}
	if _, hasDeleted := botsByID["old-deleted"]; hasDeleted {
		t.Fatal("deleted remote tombstone should not appear as bot to add in join plan")
	}
	asst := botsByID["assistant"]
	if asst.Classification != BotPlanCollision {
		t.Fatalf("expected assistant collision, got %+v", asst)
	}
	if strings.Join(asst.StrategyOptions, ",") != "keep_remote,rename_local,merge" {
		t.Fatalf("unexpected assistant strategy options: %v", asst.StrategyOptions)
	}
	if asst.SuggestedRenameID != "assistant-macbook-pro" {
		t.Fatalf("unexpected suggested rename ID: %q", asst.SuggestedRenameID)
	}
	if botsByID["ops"].Classification != BotPlanIdentical ||
		botsByID["coder"].Classification != BotPlanAddFromRemote ||
		botsByID["writer"].Classification != BotPlanKeepLocalOnly {
		t.Fatalf("unexpected bot classifications: %+v", botsByID)
	}

	projsByID := make(map[string]ProjectMergeItem, len(plan.Projects))
	for _, p := range plan.Projects {
		projsByID[p.ProjectID] = p
	}
	if projsByID["app"].Classification != ProjectPlanIDCollisionDiffRepo {
		t.Fatalf("expected app id_collision_different_repo, got %+v", projsByID["app"])
	}
	if projsByID["pebble-sdk"].Classification != ProjectPlanSameRepoDiffID || projsByID["pebble-sdk"].LocalProjectID != "my-sdk" {
		t.Fatalf("expected pebble-sdk same_repo_different_id with my-sdk, got %+v", projsByID["pebble-sdk"])
	}
	if !strings.Contains(strings.ToLower(projsByID["pebble-sdk"].Suggestion), "unify") {
		t.Fatalf("expected unification suggestion, got %q", projsByID["pebble-sdk"].Suggestion)
	}
	if projsByID["common"].Classification != ProjectPlanIdentical ||
		projsByID["server-only"].Classification != ProjectPlanAddFromRemote ||
		projsByID["laptop-only"].Classification != ProjectPlanKeepLocalOnly {
		t.Fatalf("unexpected project classifications: %+v", projsByID)
	}
}

func TestResolutionChoiceJSONUnmarshal(t *testing.T) {
	t.Parallel()
	var shorthand ResolutionChoice
	if err := json.Unmarshal([]byte(`"rename_local"`), &shorthand); err != nil {
		t.Fatal(err)
	}
	if shorthand.Strategy != "rename_local" || shorthand.NewID != "" {
		t.Fatalf("unexpected shorthand choice: %+v", shorthand)
	}
	var full ResolutionChoice
	if err := json.Unmarshal([]byte(`{"strategy":"rename_local","newId":"assistant-2"}`), &full); err != nil {
		t.Fatal(err)
	}
	if full.Strategy != "rename_local" || full.NewID != "assistant-2" {
		t.Fatalf("unexpected full choice: %+v", full)
	}
}

func TestBuildJoinMergePlanDetectsAllowedProjectsDiff(t *testing.T) {
	t.Parallel()
	localCfg := &config.HubConfig{
		Bots: []config.BotConfig{
			{ID: "qa", Name: "QA", AllowedProjects: []string{"proj-a"}},
		},
	}
	remoteBundle := config.PortableBundle{
		Version:    1,
		SourceHost: "mac-mini",
		Bots: []config.PortableBotConfig{
			{ID: "qa", Name: "QA", AllowedProjects: []string{"proj-b"}},
		},
	}
	plan := BuildJoinMergePlan(localCfg, remoteBundle, "laptop")
	if len(plan.Bots) != 1 || plan.Bots[0].Classification != BotPlanCollision {
		t.Fatalf("expected collision when AllowedProjects differs, got %+v", plan.Bots)
	}
	if !strings.Contains(strings.Join(plan.Bots[0].DiffFields, ","), "allowedProjects") {
		t.Fatalf("expected allowedProjects in DiffFields, got %v", plan.Bots[0].DiffFields)
	}
}
