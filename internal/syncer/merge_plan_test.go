package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildJoinMergePlanClassifiesBotsAndProjects(t *testing.T) {
	t.Parallel()
	localCfg := &config.HubConfig{Bots: []config.BotConfig{{ID: "assistant", Name: "MacBook Assistant", Description: "Local personal assistant", Schedules: []config.ScheduleConfig{{ID: "local-daily", Name: "Local Daily", DailyAt: "08:00", Prompt: "hi"}}}, {ID: "ops", Name: "Ops", Description: "Same everywhere"}, {ID: "writer", Name: "Local Writer", Description: "Only on laptop"}}, Projects: []project.ProjectConfig{{ID: "app", Name: "Local App", RootCommit: "1111111111111111111111111111111111111111"}, {ID: "my-sdk", Name: "Local SDK Alias", RootCommit: "2222222222222222222222222222222222222222"}, {ID: "common", Name: "Common", RootCommit: "3333333333333333333333333333333333333333"}, {ID: "laptop-only", Name: "Laptop Only", RootCommit: "4444444444444444444444444444444444444444"}}}
	remoteBundle := config.PortableBundle{Version: 1, SourceHost: "mac-mini", Bots: []config.PortableBotConfig{{ID: "assistant", Name: "Mac mini Assistant", Description: "Primary home server assistant", UpdatedAt: "2026-12-12T10:00:00Z"}, {ID: "ops", Name: "Ops", Description: "Same everywhere"}, {ID: "coder", Name: "Coder", Description: "Remote coding bot"}, {ID: "old-deleted", Deleted: true}}, Projects: []project.ProjectConfig{{ID: "app", Name: "Remote Unrelated App", RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, {ID: "pebble-sdk", Name: "Pebble SDK", RootCommit: "2222222222222222222222222222222222222222"}, {ID: "common", Name: "Common", RootCommit: "3333333333333333333333333333333333333333"}, {ID: "server-only", Name: "Server Only", RootCommit: "5555555555555555555555555555555555555555"}}}
	plan := BuildJoinMergePlan(localCfg, remoteBundle, "MacBook.Pro")
	tbFailIf(t, !plan.Summary.RequiresResolution, "expected RequiresResolution=true, got %+v", plan.Summary)
	tbFailIf(t, plan.Summary.BotsCollision != 1 || plan.Summary.BotsIdentical != 1 || plan.Summary.BotsAddFromRemote != 1 || plan.Summary.BotsKeepLocalOnly != 1, "unexpected bot summary: %+v", plan.Summary)
	tbFailIf(t, plan.Summary.ProjectsIDCollisionDiffRepo != 1 || plan.Summary.ProjectsSameRepoDiffID != 1 || plan.Summary.ProjectsIdentical != 1 || plan.Summary.ProjectsAddFromRemote != 1 || plan.Summary.ProjectsKeepLocalOnly != 1, "unexpected project summary: %+v", plan.Summary)
	botsByID := make(map[string]BotMergeItem, len(plan.Bots))
	for _, b := range plan.Bots {
		botsByID[b.BotID] = b
	}
	if _, hasDeleted := botsByID["old-deleted"]; hasDeleted {
		t.Fatal("deleted remote tombstone should not appear as bot to add in join plan")
	}
	asst := botsByID["assistant"]
	tbFailIf(t, asst.Classification != BotPlanCollision, "expected assistant collision, got %+v", asst)
	tbLazyF(t, strings.Join(asst.StrategyOptions, ",") != "keep_remote,rename_local,merge", "unexpected assistant strategy options: %v", func() []any { return []any{asst.StrategyOptions} })
	tbFailIf(t, asst.SuggestedRenameID != "assistant-macbook-pro", "unexpected suggested rename ID: %q", asst.SuggestedRenameID)
	tbFailIf(t, botsByID["ops"].Classification != BotPlanIdentical || botsByID["coder"].Classification != BotPlanAddFromRemote || botsByID["writer"].Classification != BotPlanKeepLocalOnly, "unexpected bot classifications: %+v", botsByID)
	projsByID := make(map[string]ProjectMergeItem, len(plan.Projects))
	for _, p := range plan.Projects {
		projsByID[p.ProjectID] = p
	}
	tbFailIf(t, projsByID["app"].Classification != ProjectPlanIDCollisionDiffRepo, "expected app id_collision_different_repo, got %+v", projsByID["app"])
	tbFailIf(t, projsByID["pebble-sdk"].Classification != ProjectPlanSameRepoDiffID || projsByID["pebble-sdk"].LocalProjectID != "my-sdk", "expected pebble-sdk same_repo_different_id with my-sdk, got %+v", projsByID["pebble-sdk"])
	tbLazyF(t, !strings.Contains(strings.ToLower(projsByID["pebble-sdk"].Suggestion), "unify"), "expected unification suggestion, got %q", func() []any { return []any{projsByID["pebble-sdk"].Suggestion} })
	tbFailIf(t, projsByID["common"].Classification != ProjectPlanIdentical || projsByID["server-only"].Classification != ProjectPlanAddFromRemote || projsByID["laptop-only"].Classification != ProjectPlanKeepLocalOnly, "unexpected project classifications: %+v", projsByID)
}
func TestResolutionChoiceJSONUnmarshal(t *testing.T) {
	t.Parallel()
	var shorthand ResolutionChoice
	tbMust(t, json.Unmarshal([]byte(`"rename_local"`), &shorthand))
	tbFailIf(t, shorthand.Strategy != "rename_local" || shorthand.NewID != "", "unexpected shorthand choice: %+v", shorthand)
	var full ResolutionChoice
	tbMust(t, json.Unmarshal([]byte(`{"strategy":"rename_local","newId":"assistant-2"}`), &full))
	tbFailIf(t, full.Strategy != "rename_local" || full.NewID != "assistant-2", "unexpected full choice: %+v", full)
}
func TestBuildJoinMergePlanDetectsAllowedProjectsDiff(t *testing.T) {
	t.Parallel()
	localCfg, remoteBundle := &config.HubConfig{Bots: []config.BotConfig{{ID: "qa", Name: "QA", AllowedProjects: []string{"proj-a"}}}}, config.PortableBundle{Version: 1, SourceHost: "mac-mini", Bots: []config.PortableBotConfig{{ID: "qa", Name: "QA", AllowedProjects: []string{"proj-b"}}}}
	plan := BuildJoinMergePlan(localCfg, remoteBundle, "laptop")
	tbLazyF(t, len(plan.Bots) != 1 || plan.Bots[0].Classification != BotPlanCollision, "expected collision when AllowedProjects differs, got %+v", func() []any { return []any{plan.Bots} })
	tbLazyF(t, !strings.Contains(strings.Join(plan.Bots[0].DiffFields, ","), "allowedProjects"), "expected allowedProjects in DiffFields, got %v", func() []any { return []any{plan.Bots[0].DiffFields} })
}
func TestBuildJoinMergePlanDetectsDesktopTargetDiff(t *testing.T) {
	t.Parallel()
	dt := "host:mac-mini"
	localCfg := &config.HubConfig{Bots: []config.BotConfig{{ID: "qa", Name: "QA", DesktopTarget: "host:macbook"}}}
	remoteBundle := config.PortableBundle{Version: 1, SourceHost: "mac-mini", Bots: []config.PortableBotConfig{{ID: "qa", Name: "QA", DesktopTarget: &dt}}}
	plan := BuildJoinMergePlan(localCfg, remoteBundle, "macbook")
	tbLazyF(t, len(plan.Bots) != 1 || plan.Bots[0].Classification != BotPlanCollision, "expected collision when DesktopTarget differs, got %+v", func() []any { return []any{plan.Bots} })
	tbLazyF(t, !strings.Contains(strings.Join(plan.Bots[0].DiffFields, ","), "desktopTarget"), "expected desktopTarget in DiffFields, got %v", func() []any { return []any{plan.Bots[0].DiffFields} })
}
