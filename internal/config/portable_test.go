package config

import (
	"bot-hub/internal/project"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExportAndApplyPortablePreservesLocalRuntime(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "defaultHarness": "claude",
  "defaultModel": "sonnet",
  "http": { "host": "127.0.0.1", "port": 3789, "apiToken": "${BOT_HUB_API_TOKEN}" },
  "bots": [
    {
      "id": "assistant",
      "name": "Local Assistant",
      "workspace": "./workspaces/assistant",
      "harness": "claude",
      "model": "opus",
      "env": { "SECRET_KEY": "${MY_SECRET}" }
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	t.Setenv("BOT_HUB_API_TOKEN", "tok-123")
	t.Setenv("MY_SECRET", "sec-456")
	localCfg, _, err := Load(tmp, cfgPath)
	tbMust(t, err)
	remoteCfg := &HubConfig{Bots: []BotConfig{{ID: "assistant", Name: "Mac mini Assistant", Description: "Synced description", Avatar: "pebble-2", Color: "#7fa14a", Harness: "opencode", Model: "anthropic/claude-sonnet-4-5", Schedules: []ScheduleConfig{{ID: "daily", Name: "Daily", DailyAt: "09:00", Timezone: "Asia/Shanghai", WatchCommand: "df -h", WatchTimeoutSec: 20, Harness: "codex", Model: "gpt-5", Prompt: "Hi"}, {ID: "once-reminder", Name: "Once", RunAt: "2026-12-13T02:30:00+08:00", Timezone: "Asia/Shanghai", Prompt: "Remind"}}}, {ID: "researcher", Name: "Researcher", Description: "New synced bot", Harness: "dsh", Model: "deepseek-chat"}}}
	bundle := ExportPortable(remoteCfg, "mac-mini")
	if len(bundle.Bots) != 2 {
		t.Fatalf("expected 2 portable bots, got %d", len(bundle.Bots))
	}
	changed, added, updated, err := ApplyPortable(localCfg, bundle)
	tbMust(t, err)
	tbFailIf(t, !changed || len(added) != 1 || added[0] != "researcher" || len(updated) != 1 || updated[0] != "assistant", "unexpected apply result: changed=%v added=%v updated=%v", changed, added, updated)
	tbFailIf(t, localCfg.Bots[0].Harness != "opencode" || localCfg.Bots[0].Model != "anthropic/claude-sonnet-4-5", "synced harness/model mismatch: %+v", localCfg.Bots[0])
	tbFailIf(t, localCfg.Bots[0].Name != "Mac mini Assistant" || len(localCfg.Bots[0].Schedules) != 2, "portable fields not updated: %+v", localCfg.Bots[0])
	if s0 := localCfg.Bots[0].Schedules[0]; s0.Timezone != "Asia/Shanghai" || s0.WatchCommand != "df -h" || s0.WatchTimeoutSec != 20 || s0.Harness != "codex" || s0.Model != "gpt-5" {
		t.Fatalf("portable schedule fields lost: %+v", s0)
	}
	if s1 := localCfg.Bots[0].Schedules[1]; s1.RunAt != "2026-12-13T02:30:00+08:00" || s1.Timezone != "Asia/Shanghai" {
		t.Fatalf("portable schedule runAt fields lost: %+v", s1)
	}
	tbFailIf(t, localCfg.Bots[1].Harness != "dsh" || localCfg.Bots[1].Model != "deepseek-chat", "new bot should sync remote harness/model, got harness=%q model=%q", localCfg.Bots[1].Harness, localCfg.Bots[1].Model)
	diskBytes := tbVal(os.ReadFile(cfgPath))(t)
	disk := string(diskBytes)
	tbFailIf(t, !strings.Contains(disk, "${BOT_HUB_API_TOKEN}") || !strings.Contains(disk, "${MY_SECRET}"), "env var references were expanded on disk:\n%s", disk)
}
func TestExportAndApplyPortableStripsAndPreservesWebhookSecret(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "bots": [
    {
      "id": "assistant",
      "name": "Local Assistant",
      "schedules": [
        {
          "id": "hook-job",
          "name": "Hook Job",
          "webhookTrigger": true,
          "webhookSecret": "${LOCAL_HOOK_SECRET}",
          "prompt": "old prompt"
        }
      ]
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	t.Setenv("LOCAL_HOOK_SECRET", "super-secret-value")
	localCfg, _, err := Load(tmp, cfgPath)
	tbMust(t, err)
	tbFailIf(t, localCfg.Bots[0].Schedules[0].WebhookSecret != "super-secret-value", "expected Load to expand local webhookSecret, got %q", localCfg.Bots[0].Schedules[0].WebhookSecret)
	exported := ExportPortable(localCfg, "host-a")
	if len(exported.Bots) != 1 || len(exported.Bots[0].Schedules) != 1 {
		t.Fatalf("unexpected exported bots: %+v", exported.Bots)
	}
	tbGotEq(t, exported.Bots[0].Schedules[0].WebhookSecret, "", "ExportPortable leaked WebhookSecret: %q")
	remoteBundle := PortableBundle{Version: 1, Bots: []PortableBotConfig{{ID: "assistant", Name: "Updated Assistant", Schedules: []ScheduleConfig{{ID: "hook-job", Name: "Hook Job", WebhookTrigger: true, WebhookSecret: "remote-overwrite-attempt", Prompt: "new prompt"}, {ID: "new-job", Name: "New Job", WebhookTrigger: true, WebhookSecret: "remote-injected-secret", Prompt: "hello"}}}}}
	if _, _, _, err := ApplyPortable(localCfg, remoteBundle); err != nil {
		t.Fatal(err)
	}
	tbGotEq(t, localCfg.Bots[0].Schedules[0].WebhookSecret, "super-secret-value", "local in-memory WebhookSecret overwritten: got %q, want super-secret-value")
	tbGotEq(t, localCfg.Bots[0].Schedules[1].WebhookSecret, "", "remote WebhookSecret imported on new schedule: got %q")
	diskBytes := tbVal(os.ReadFile(cfgPath))(t)
	disk := string(diskBytes)
	tbFailIf(t, !strings.Contains(disk, "${LOCAL_HOOK_SECRET}"), "expected ${LOCAL_HOOK_SECRET} preserved on disk:\n%s", disk)
	tbFailIf(t, strings.Contains(disk, "remote-overwrite-attempt") || strings.Contains(disk, "remote-injected-secret") || strings.Contains(disk, "super-secret-value"), "plaintext/remote webhook secrets leaked to disk:\n%s", disk)
}
func TestExportPortablePopulatesMetadataAndTombstones(t *testing.T) {
	t.Parallel()
	fixedNow, cfg := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC), &HubConfig{Bots: []BotConfig{{ID: "assistant", Name: "Assistant", Schedules: []ScheduleConfig{{ID: "keep-job", Name: "Keep", EveryMinutes: 15, Prompt: "hi"}}}}}
	if plain := ExportPortable(cfg, "host-a"); len(plain.Bots) != 1 || plain.Bots[0].UpdatedAt == "" || plain.Bots[0].UpdatedBy != "host-a" {
		t.Fatalf("expected UpdatedAt and UpdatedBy populated on ExportPortable, got %+v", plain.Bots)
	}
	withMeta := ExportPortableWithOptions(cfg, "host-a", PortableExportOptions{Now: fixedNow, BotMeta: map[string]PortableBotMeta{"assistant": {UpdatedAt: "2026-12-12T09:30:00Z", UpdatedBy: "host-a", DeletedSchedules: []string{"removed-job", "keep-job"}}, "retired": {UpdatedAt: "2026-12-12T09:45:00Z", UpdatedBy: "host-a", Deleted: true}}})
	if len(withMeta.Bots) != 2 {
		t.Fatalf("expected 1 active bot + 1 tombstone, got %+v", withMeta.Bots)
	}
	tbFailIf(t, withMeta.Bots[0].UpdatedAt != "2026-12-12T09:30:00Z" || len(withMeta.Bots[0].DeletedSchedules) != 1 || withMeta.Bots[0].DeletedSchedules[0] != "removed-job", "unexpected active bot metadata/deletedSchedules: %+v", withMeta.Bots[0])
	tbFailIf(t, !withMeta.Bots[1].Deleted || withMeta.Bots[1].ID != "retired" || withMeta.Bots[1].UpdatedAt != "2026-12-12T09:45:00Z", "unexpected bot tombstone: %+v", withMeta.Bots[1])
}
func TestApplyPortableRespectsUpdatedAtAndTombstones(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "bots": [
    {
      "id": "assistant",
      "name": "Newer Local Name",
      "description": "Local fresh edit",
      "schedules": [
        { "id": "s-keep", "name": "Keep", "everyMinutes": 10, "prompt": "local" }
      ]
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	localCfg, _, err := Load(tmp, cfgPath)
	tbMust(t, err)
	staleRemote := PortableBundle{Version: 1, SourceHost: "host-b", Bots: []PortableBotConfig{{ID: "assistant", Name: "Stale Remote Name", Description: "Old remote edit", UpdatedAt: "2026-12-12T08:00:00Z", UpdatedBy: "host-b"}, {ID: "deleted-bot", Name: "Zombie Bot", UpdatedAt: "2026-12-12T08:00:00Z", UpdatedBy: "host-b"}}}
	res, err := ApplyPortableWithOptions(localCfg, staleRemote, PortableApplyOptions{LocalBotMeta: map[string]PortableBotMeta{"assistant": {UpdatedAt: "2026-12-12T09:00:00Z", UpdatedBy: "host-a"}, "deleted-bot": {UpdatedAt: "2026-12-12T09:00:00Z", UpdatedBy: "host-a", Deleted: true}}})
	tbMust(t, err)
	tbFailIf(t, res.Changed || len(res.SkippedBots) != 2, "expected stale overwrite and zombie resurrection skipped, got %+v", res)
	if len(localCfg.Bots) != 1 || localCfg.Bots[0].Name != "Newer Local Name" {
		t.Fatalf("local bot was corrupted by stale remote: %+v", localCfg.Bots)
	}
	schedResurrection := PortableBundle{Version: 1, Bots: []PortableBotConfig{{ID: "assistant", Name: "Updated Name", UpdatedAt: "2026-12-12T09:30:00Z", Schedules: []ScheduleConfig{{ID: "s-keep", Name: "Keep", EveryMinutes: 10, Prompt: "updated"}, {ID: "s-deleted", Name: "Zombie Schedule", EveryMinutes: 5, Prompt: "zombie"}}}}}
	res2, err := ApplyPortableWithOptions(localCfg, schedResurrection, PortableApplyOptions{LocalBotMeta: map[string]PortableBotMeta{"assistant": {UpdatedAt: "2026-12-12T09:00:00Z", DeletedScheduleAt: map[string]string{"s-deleted": "2026-12-12T10:00:00Z"}}}})
	tbFailIf(t, err != nil || !res2.Changed, "expected non-tombstoned updates applied, got res=%+v err=%v", res2, err)
	if len(localCfg.Bots[0].Schedules) != 1 || localCfg.Bots[0].Schedules[0].ID != "s-keep" {
		t.Fatalf("tombstoned schedule resurrected: %+v", localCfg.Bots[0].Schedules)
	}
}
func TestApplyPortableRefusesDifferentRootCommitProjectMerge(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "bots": [{"id":"assistant","name":"Assistant"}],
  "projects": [
    {
      "id": "app",
      "name": "Local App Repo",
      "rootCommit": "1111111111111111111111111111111111111111",
      "defaultBranch": "main"
    },
    {
      "id": "shared",
      "name": "Shared Local",
      "rootCommit": "2222222222222222222222222222222222222222",
      "defaultBranch": "main"
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	localCfg, _ := tbVal2(Load(tmp, cfgPath))(t)
	remote := PortableBundle{Version: 1, Projects: []project.ProjectConfig{{ID: "app", Name: "Completely Different Repo", RootCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", DefaultBranch: "develop"}, {ID: "shared", Name: "Shared Remote Updated", RootCommit: "2222222222222222222222222222222222222222", DefaultBranch: "main"}}}
	if res := tbVal(ApplyPortableWithOptions(localCfg, remote, PortableApplyOptions{}))(t); len(res.ProjectCollisions) != 1 || res.ProjectCollisions[0].ProjectID != "app" || res.ProjectCollisions[0].Reason != "root_commit_mismatch" {
		t.Fatalf("expected project rootCommit collision reported for app, got %+v", res.ProjectCollisions)
	}
	tbFailIf(t, localCfg.Projects[0].Name != "Local App Repo" || localCfg.Projects[0].RootCommit != "1111111111111111111111111111111111111111", "colliding local project was overwritten: %+v", localCfg.Projects[0])
	tbFailIf(t, localCfg.Projects[1].Name != "Shared Remote Updated", "expected matching rootCommit project to merge, got %+v", localCfg.Projects[1])
	diskBytes := tbVal(os.ReadFile(cfgPath))(t)
	tbFailIf(t, strings.Contains(string(diskBytes), "Completely Different Repo") || !strings.Contains(string(diskBytes), "Local App Repo"), "colliding remote project leaked to disk:\n%s", string(diskBytes))
}
func TestExportAndApplyPortableSyncsAllowedProjects(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "defaultHarness": "claude",
  "bots": [
    {
      "id": "assistant",
      "name": "Assistant",
      "workspace": "./workspaces/assistant",
      "allowedProjects": ["proj-local"],
      "env": { "SECRET_KEY": "${MY_SECRET}" }
    },
    {
      "id": "merged-bot",
      "name": "Merged Bot",
      "workspace": "./workspaces/merged-bot",
      "allowedProjects": ["proj-a"]
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	localCfg, _, err := Load(tmp, cfgPath)
	tbMust(t, err)
	if d1, d2 := PortableBotDigest(BotConfig{ID: "assistant", Name: "Assistant", AllowedProjects: []string{"proj-a"}}), PortableBotDigest(BotConfig{ID: "assistant", Name: "Assistant", AllowedProjects: []string{"proj-b"}}); d1 == d2 {
		t.Fatalf("expected PortableBotDigest to differ when AllowedProjects changes (both=%q)", d1)
	}
	remoteCfg := &HubConfig{Bots: []BotConfig{{ID: "assistant", Name: "Assistant", AllowedProjects: []string{" proj-remote ", "proj-shared", "proj-remote", "../invalid"}}, {ID: "merged-bot", Name: "Merged Bot Remote", AllowedProjects: []string{"proj-b", "proj-a"}}, {ID: "scoped-new", Name: "Scoped New", AllowedProjects: []string{"proj-only"}}}}
	bundle := ExportPortable(remoteCfg, "mac-mini")
	if len(bundle.Bots) != 3 {
		t.Fatalf("expected 3 exported bots, got %d", len(bundle.Bots))
	}
	if !slices.Equal(bundle.Bots[0].AllowedProjects, []string{"proj-remote", "proj-shared"}) {
		t.Fatalf("unexpected exported AllowedProjects for assistant: %v", bundle.Bots[0].AllowedProjects)
	}
	if !slices.Equal(bundle.Bots[2].AllowedProjects, []string{"proj-only"}) {
		t.Fatalf("unexpected exported AllowedProjects for scoped-new: %v", bundle.Bots[2].AllowedProjects)
	}
	bundleJSON, err := json.Marshal(bundle)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(bundleJSON), `"allowedProjects":["proj-remote","proj-shared"]`), "expected allowedProjects in exported portable JSON:\n%s", string(bundleJSON))
	res, err := ApplyPortableWithOptions(localCfg, bundle, PortableApplyOptions{MergeBots: map[string]bool{"merged-bot": true}})
	tbMust(t, err)
	tbFailIf(t, !res.Changed || !slices.Equal(res.Added, []string{"scoped-new"}) || len(res.Updated) != 2, "unexpected apply result: %+v", res)
	botsByID := make(map[string]BotConfig, len(localCfg.Bots))
	for _, b := range localCfg.Bots {
		botsByID[b.ID] = b
	}
	if !slices.Equal(botsByID["assistant"].AllowedProjects, []string{"proj-remote", "proj-shared"}) {
		t.Fatalf("assistant AllowedProjects = %v, want [proj-remote proj-shared]", botsByID["assistant"].AllowedProjects)
	}
	if !slices.Equal(botsByID["merged-bot"].AllowedProjects, []string{"proj-a", "proj-b"}) {
		t.Fatalf("merged-bot AllowedProjects = %v, want [proj-a proj-b]", botsByID["merged-bot"].AllowedProjects)
	}
	if !slices.Equal(botsByID["scoped-new"].AllowedProjects, []string{"proj-only"}) {
		t.Fatalf("scoped-new AllowedProjects = %v, want [proj-only]", botsByID["scoped-new"].AllowedProjects)
	}
	diskBytes, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(diskBytes), "${MY_SECRET}"), "expected ${MY_SECRET} placeholder preserved on disk:\n%s", string(diskBytes))
	reloaded, _, err := Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "reload config after ApplyPortable: %v", err)
	reloadedByID := make(map[string]BotConfig, len(reloaded.Bots))
	for _, b := range reloaded.Bots {
		reloadedByID[b.ID] = b
	}
	if !slices.Equal(reloadedByID["assistant"].AllowedProjects, []string{"proj-remote", "proj-shared"}) || !slices.Equal(reloadedByID["merged-bot"].AllowedProjects, []string{"proj-a", "proj-b"}) || !slices.Equal(reloadedByID["scoped-new"].AllowedProjects, []string{"proj-only"}) {
		t.Fatalf("reloaded AllowedProjects mismatch: assistant=%v merged=%v new=%v", reloadedByID["assistant"].AllowedProjects, reloadedByID["merged-bot"].AllowedProjects, reloadedByID["scoped-new"].AllowedProjects)
	}
	clearBundle := PortableBundle{Version: 1, Bots: []PortableBotConfig{{ID: "assistant", Name: "Assistant", UpdatedAt: "2026-12-13T00:00:00Z"}}}
	changed, _, updated, err := ApplyPortable(localCfg, clearBundle)
	tbFailIf(t, err != nil || !changed || !slices.Equal(updated, []string{"assistant"}), "expected clearing AllowedProjects to update assistant, got changed=%v updated=%v err=%v", changed, updated, err)
	if len(localCfg.Bots[0].AllowedProjects) != 0 {
		t.Fatalf("expected assistant AllowedProjects cleared in memory, got %v", localCfg.Bots[0].AllowedProjects)
	}
	if reloadedAfterClear, _ := tbVal2(Load(tmp, cfgPath))(t, "reload config after clearing AllowedProjects: %v"); len(reloadedAfterClear.Bots[0].AllowedProjects) != 0 {
		t.Fatalf("expected assistant AllowedProjects cleared on disk, got %v", reloadedAfterClear.Bots[0].AllowedProjects)
	}
}
func TestApplyPortableProjectTombstonesNoResurrection(t *testing.T) {
	t.Parallel()
	t1, t2, t3 := "2026-06-01T00:00:00Z", "2026-06-01T01:00:00Z", "2026-06-01T02:00:00Z"
	bundle := ExportPortableWithOptions(&HubConfig{Projects: []project.ProjectConfig{{ID: "keep-proj", Name: "Keep", UpdatedAt: t1}}}, "host-a", PortableExportOptions{ProjectMeta: map[string]PortableProjectMeta{"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true}}})
	if len(bundle.DeletedProjects) != 1 || bundle.DeletedProjects[0].ID != "gone-proj" {
		t.Fatalf("expected DeletedProjects to include gone-proj, got %+v", bundle.DeletedProjects)
	}
	localCfg := &HubConfig{Projects: []project.ProjectConfig{{ID: "gone-proj", Name: "Gone", UpdatedAt: t1}}}
	res := tbVal(ApplyPortableWithOptions(localCfg, bundle, PortableApplyOptions{}))(t, "ApplyPortableWithOptions failed: %v")
	tbFailIf(t, !res.Changed, "expected changed=true when remote tombstone deletes local project")
	for _, p := range localCfg.Projects {
		tbFailIf(t, p.ID == "gone-proj", "expected gone-proj to be deleted by remote tombstone")
	}
	staleBundle := PortableBundle{Version: 1, Projects: []project.ProjectConfig{{ID: "gone-proj", Name: "Gone Old", UpdatedAt: t1}}}
	res2 := tbVal(ApplyPortableWithOptions(localCfg, staleBundle, PortableApplyOptions{LocalProjectMeta: map[string]PortableProjectMeta{"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true}}}))(t, "ApplyPortableWithOptions stale failed: %v")
	tbFailIf(t, res2.Changed, "expected stale remote project not to resurrect tombstoned project")
	for _, p := range localCfg.Projects {
		tbFailIf(t, p.ID == "gone-proj", "tombstoned project resurrected unexpectedly")
	}
	recreatedBundle := PortableBundle{Version: 1, Projects: []project.ProjectConfig{{ID: "gone-proj", Name: "Gone Recreated", UpdatedAt: t3}}}
	res3 := tbVal(ApplyPortableWithOptions(localCfg, recreatedBundle, PortableApplyOptions{LocalProjectMeta: map[string]PortableProjectMeta{"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true}}}))(t, "ApplyPortableWithOptions recreated failed: %v")
	tbFailIf(t, !res3.Changed, "expected strictly newer recreated project to restore")
	found := false
	for _, p := range localCfg.Projects {
		zzSet(p.ID == "gone-proj" && p.Name == "Gone Recreated", &found, true)
	}
	if !found {
		t.Fatalf("expected recreated gone-proj in localCfg.Projects, got %+v", localCfg.Projects)
	}
}
func TestExportAndApplyPortableSyncsPinnedBots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"a","name":"A","workspace":"./a"},{"id":"b","name":"B","workspace":"./b"}]}`), 0o600))
	localCfg := &HubConfig{ConfigPath: cfgPath, Bots: []BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(dir, "a")}, {ID: "b", Name: "B", Workspace: filepath.Join(dir, "b")}}, PinnedBots: []string{"a"}, PinnedBotsUpdatedAt: "2026-12-15T01:00:00.000000000Z"}
	staleBundle := ExportPortable(&HubConfig{Bots: localCfg.Bots, PinnedBots: []string{"b"}, PinnedBotsUpdatedAt: "2026-12-15T00:30:00.000000000Z"}, "peer-old")
	resStale := tbVal(ApplyPortableWithOptions(localCfg, staleBundle, PortableApplyOptions{}))(t, "ApplyPortableWithOptions stale: %v")
	tbFailIf(t, resStale.Changed, "expected stale pinnedBots not to overwrite local")
	if len(localCfg.PinnedBots) != 1 || localCfg.PinnedBots[0] != "a" {
		t.Fatalf("local PinnedBots mutated by stale bundle: %+v", localCfg.PinnedBots)
	}
	newerBundle := ExportPortable(&HubConfig{Bots: localCfg.Bots, PinnedBots: []string{"b", "missing", "a", "b"}, PinnedBotsUpdatedAt: "2026-12-15T02:00:00.000000000Z"}, "peer-new")
	resNewer := tbVal(ApplyPortableWithOptions(localCfg, newerBundle, PortableApplyOptions{}))(t, "ApplyPortableWithOptions newer: %v")
	tbFailIf(t, !resNewer.Changed, "expected newer pinnedBots to apply")
	if len(localCfg.PinnedBots) != 2 || localCfg.PinnedBots[0] != "b" || localCfg.PinnedBots[1] != "a" {
		t.Fatalf("unexpected merged PinnedBots: %+v", localCfg.PinnedBots)
	}
	clearBundle := ExportPortable(&HubConfig{Bots: localCfg.Bots, PinnedBots: nil, PinnedBotsUpdatedAt: "2026-12-15T03:00:00.000000000Z"}, "peer-clear")
	resClear := tbVal(ApplyPortableWithOptions(localCfg, clearBundle, PortableApplyOptions{}))(t, "ApplyPortableWithOptions clear: %v")
	tbFailIf(t, !resClear.Changed, "expected newer empty pinnedBots to clear local pins")
	if len(localCfg.PinnedBots) != 0 {
		t.Fatalf("expected PinnedBots cleared, got %+v", localCfg.PinnedBots)
	}
	if reloaded, _ := tbVal2(Load(dir, cfgPath))(t, "Load after ApplyPortableWithOptions: %v"); len(reloaded.PinnedBots) != 0 || reloaded.PinnedBotsUpdatedAt != "2026-12-15T03:00:00.000000000Z" {
		t.Fatalf("persisted pinnedBots mismatch: %+v updatedAt=%q", reloaded.PinnedBots, reloaded.PinnedBotsUpdatedAt)
	}
}

func TestExportAndApplyPortableSessionContextAndGlobalDefaultsLWW(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"a","name":"A","workspace":"./a"}]}`), 0o600))
	boolPtr := func(v bool) *bool { return &v }

	// Verify SessionContextConfig.Merge preserves UpdatedAt when patch lacks UpdatedAt.
	baseSC := &SessionContextConfig{AutoRotate: boolPtr(true), UpdatedAt: "2026-12-16T01:00:00Z"}
	mergedSC := baseSC.Merge(&SessionContextConfig{MinRotateTokens: 32000})
	if mergedSC.UpdatedAt != "2026-12-16T01:00:00Z" || mergedSC.MinRotateTokens != 32000 {
		t.Fatalf("Merge did not preserve UpdatedAt: %+v", mergedSC)
	}

	localCfg := &HubConfig{
		ConfigPath:                      cfgPath,
		Bots:                            []BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(dir, "a")}},
		SessionContext:                  &SessionContextConfig{AutoRotate: boolPtr(true), MinRotateTokens: 30000, PreExpiryWarmHarnesses: []string{"claude"}, UpdatedAt: "2026-12-16T02:00:00Z"},
		DefaultPermissionMode:           PermissionModeAsk,
		DefaultPermissionModeUpdatedAt:  "2026-12-16T02:00:00Z",
		DefaultRunningSendMode:          RunningSendModeQueue,
		DefaultRunningSendModeUpdatedAt: "2026-12-16T02:00:00Z",
		CoordinatorCanApprove:           boolPtr(true),
		CoordinatorCanApproveUpdatedAt:  "2026-12-16T02:00:00Z",
		Memory:                          &MemoryConfig{Enabled: boolPtr(true), SnapshotMaxChars: 15000, UpdatedAt: "2026-12-16T02:00:00Z"},
		BackgroundModel:                 &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "claude", Model: "haiku", UpdatedAt: "2026-12-16T02:00:00Z"},
	}

	// Export must strip runtime-derived PreExpiryWarmHarnesses.
	exported := ExportPortable(localCfg, "host-a")
	if exported.SessionContext == nil || len(exported.SessionContext.PreExpiryWarmHarnesses) != 0 {
		t.Fatalf("expected PreExpiryWarmHarnesses stripped on export, got %+v", exported.SessionContext)
	}
	if exported.DefaultPermissionMode != PermissionModeAsk || exported.DefaultRunningSendMode != RunningSendModeQueue || exported.CoordinatorCanApprove == nil || !*exported.CoordinatorCanApprove {
		t.Fatalf("missing exported global defaults: %+v", exported)
	}

	// Legacy / older remote bundle must NOT overwrite newer timestamped local values.
	legacyRemote := PortableBundle{
		Version:                         1,
		SessionContext:                  &SessionContextConfig{AutoRotate: boolPtr(false), MinRotateTokens: 10000},
		DefaultPermissionMode:           PermissionModeAuto,
		DefaultRunningSendMode:          RunningSendModeSteer,
		CoordinatorCanApprove:           boolPtr(false),
		Memory:                          &PortableMemoryConfig{Enabled: boolPtr(false), SnapshotMaxChars: 8000},
		BackgroundModel:                 &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "opencode", Model: "old"},
	}
	resStale, err := ApplyPortableWithOptions(localCfg, legacyRemote, PortableApplyOptions{})
	tbMust(t, err)
	if resStale.Changed {
		t.Fatalf("expected legacy untimestamped bundle not to overwrite timestamped local values")
	}
	if !localCfg.SessionContext.IsAutoRotate() || localCfg.DefaultPermissionMode != PermissionModeAsk || localCfg.DefaultRunningSendMode != RunningSendModeQueue || !*localCfg.CoordinatorCanApprove || !localCfg.Memory.IsEnabled() || localCfg.BackgroundModel.Model != "haiku" {
		t.Fatalf("timestamped local settings were overwritten by legacy remote")
	}

	// Strictly newer remote bundle MUST apply and persist to disk.
	newerRemote := PortableBundle{
		Version:                         1,
		SessionContext:                  &SessionContextConfig{AutoRotate: boolPtr(false), MinRotateTokens: 48000, PreExpiryWarmHarnesses: []string{"codex"}, UpdatedAt: "2026-12-16T03:00:00Z"},
		DefaultPermissionMode:           PermissionModePlan,
		DefaultPermissionModeUpdatedAt:  "2026-12-16T03:00:00Z",
		DefaultRunningSendMode:          RunningSendModeSteer,
		DefaultRunningSendModeUpdatedAt: "2026-12-16T03:00:00Z",
		CoordinatorCanApprove:           boolPtr(false),
		CoordinatorCanApproveUpdatedAt:  "2026-12-16T03:00:00Z",
		Memory:                          &PortableMemoryConfig{Enabled: boolPtr(false), SnapshotMaxChars: 20000, UpdatedAt: "2026-12-16T03:00:00Z"},
		BackgroundModel:                 &BackgroundModelConfig{Provider: BackgroundModelProviderHarness, Harness: "opencode", Model: "fast", UpdatedAt: "2026-12-16T03:00:00Z"},
	}
	resNewer, err := ApplyPortableWithOptions(localCfg, newerRemote, PortableApplyOptions{})
	tbMust(t, err)
	if !resNewer.Changed {
		t.Fatalf("expected strictly newer bundle to apply")
	}
	if localCfg.SessionContext.IsAutoRotate() || localCfg.SessionContext.MinRotateTokens != 48000 || len(localCfg.SessionContext.PreExpiryWarmHarnesses) != 0 {
		t.Fatalf("unexpected SessionContext after apply: %+v", localCfg.SessionContext)
	}
	if localCfg.DefaultPermissionMode != PermissionModePlan || localCfg.DefaultRunningSendMode != RunningSendModeSteer || localCfg.CoordinatorCanApprove == nil || *localCfg.CoordinatorCanApprove {
		t.Fatalf("unexpected global defaults after apply: perm=%q send=%q coord=%v", localCfg.DefaultPermissionMode, localCfg.DefaultRunningSendMode, localCfg.CoordinatorCanApprove)
	}
	if localCfg.Memory.IsEnabled() || localCfg.Memory.SnapshotMaxChars != 20000 || localCfg.BackgroundModel.Model != "fast" {
		t.Fatalf("unexpected memory/backgroundModel after apply: mem=%+v bg=%+v", localCfg.Memory, localCfg.BackgroundModel)
	}
	reloaded, _, err := Load(dir, cfgPath)
	tbMust(t, err)
	if reloaded.SessionContext == nil || reloaded.SessionContext.MinRotateTokens != 48000 || reloaded.SessionContext.UpdatedAt != "2026-12-16T03:00:00Z" {
		t.Fatalf("persisted SessionContext mismatch: %+v", reloaded.SessionContext)
	}
	if reloaded.DefaultPermissionMode != PermissionModePlan || reloaded.DefaultRunningSendMode != RunningSendModeSteer || reloaded.CoordinatorCanApprove == nil || *reloaded.CoordinatorCanApprove {
		t.Fatalf("persisted global defaults mismatch")
	}
}

func TestPortableBotDigestIncludesProjectTargetAndBotSyncFields(t *testing.T) {
	t.Parallel()
	boolPtr := func(v bool) *bool { return &v }
	base := BotConfig{ID: "ops", Name: "Ops"}
	dBase := PortableBotDigest(base)

	cases := []struct {
		name string
		mod  func(*BotConfig)
	}{
		{"Harness", func(b *BotConfig) { b.Harness = "claude" }},
		{"Model", func(b *BotConfig) { b.Model = "gemini-4-neon-high" }},
		{"ModelOptions", func(b *BotConfig) { b.ModelOptions = map[string]string{"effort": "high"} }},
		{"ProjectTarget", func(b *BotConfig) { b.ProjectTarget = "proj-1" }},
		{"PermissionMode", func(b *BotConfig) { b.PermissionMode = PermissionModeAsk }},
		{"AutoApprove", func(b *BotConfig) { b.AutoApprove = boolPtr(false) }},
		{"TimeoutSec", func(b *BotConfig) { b.TimeoutSec = 900 }},
		{"BrowserMode", func(b *BotConfig) { b.BrowserMode = "isolated" }},
		{"CoordinatorCanApprove", func(b *BotConfig) { b.CoordinatorCanApprove = boolPtr(true) }},
		{"SessionContext", func(b *BotConfig) { b.SessionContext = &SessionContextConfig{AutoRotate: boolPtr(true)} }},
	}
	for _, tc := range cases {
		cp := base
		tc.mod(&cp)
		if d := PortableBotDigest(cp); d == dBase {
			t.Fatalf("expected PortableBotDigest to change when %s changes (both=%q)", tc.name, d)
		}
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"ops","name":"Ops","workspace":"./workspaces/ops"}]}`), 0o600))
	localCfg, _, err := Load(dir, cfgPath)
	tbMust(t, err)

	remoteCfg := &HubConfig{
		Bots: []BotConfig{{
			ID:                    "ops",
			Name:                  "Ops",
			Harness:               "agy",
			Model:                 "gemini-4-neon-high",
			ModelOptions:          map[string]string{"effort": "high", "fastMode": "true"},
			ProjectTarget:         "proj-alpha",
			PermissionMode:        PermissionModeAsk,
			AutoApprove:           boolPtr(false),
			TimeoutSec:            600,
			BrowserMode:           "attach",
			CoordinatorCanApprove: boolPtr(true),
			SessionContext:        &SessionContextConfig{AutoRotate: boolPtr(true), MinRotateTokens: 42000, PreExpiryWarmHarnesses: []string{"claude"}},
		}},
	}
	bundle := ExportPortable(remoteCfg, "host-b")
	if len(bundle.Bots) != 1 || bundle.Bots[0].SessionContext == nil || len(bundle.Bots[0].SessionContext.PreExpiryWarmHarnesses) != 0 {
		t.Fatalf("unexpected exported bot: %+v", bundle.Bots)
	}
	res, err := ApplyPortableWithOptions(localCfg, bundle, PortableApplyOptions{})
	tbMust(t, err)
	if !res.Changed || !slices.Equal(res.Updated, []string{"ops"}) {
		t.Fatalf("expected ops updated, got %+v", res)
	}
	reloaded, _, err := Load(dir, cfgPath)
	tbMust(t, err)
	b := reloaded.Bots[0]
	if b.Harness != "agy" || b.Model != "gemini-4-neon-high" || b.ModelOptions["effort"] != "high" || b.ModelOptions["fastMode"] != "true" || b.ProjectTarget != "proj-alpha" || b.PermissionMode != PermissionModeAsk || b.AutoApprove == nil || *b.AutoApprove || b.TimeoutSec != 600 || b.TimeoutInherited || b.BrowserMode != "attach" || b.CoordinatorCanApprove == nil || !*b.CoordinatorCanApprove || b.SessionContext == nil || b.SessionContext.MinRotateTokens != 42000 {
		t.Fatalf("reloaded bot fields mismatch: %+v", b)
	}
}

func TestPortableBotSyncsThinkingLevelAndLegacyPeerCompat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"defaultHarness":"agy","defaultModel":"gemini-4-neon-medium","bots":[{"id":"pebble","name":"Pebble","workspace":"./workspaces/pebble","harness":"agy","model":"gemini-4-neon-medium","modelOptions":{"effort":"medium"}}]}`), 0o600))
	localCfg, _, err := Load(dir, cfgPath)
	tbMust(t, err)

	// 1. Legacy peer omits harness/model/modelOptions (nil pointers) -> must NOT wipe local values.
	legacyBundle := PortableBundle{Version: 1, SourceHost: "legacy-peer", Bots: []PortableBotConfig{{ID: "pebble", Name: "Pebble"}}}
	resLegacy, err := ApplyPortableWithOptions(localCfg, legacyBundle, PortableApplyOptions{})
	tbMust(t, err)
	if resLegacy.Changed {
		t.Fatalf("expected legacy bundle without model fields to be no-op, got %+v", resLegacy)
	}
	if localCfg.Bots[0].Harness != "agy" || localCfg.Bots[0].Model != "gemini-4-neon-medium" || localCfg.Bots[0].ModelOptions["effort"] != "medium" {
		t.Fatalf("legacy bundle mutated local model/options: %+v", localCfg.Bots[0])
	}

	// 2. New peer changes both suffix-based model (medium -> high) and modelOptions (effort=high).
	remoteHigh := ExportPortable(&HubConfig{Bots: []BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-high", ModelOptions: map[string]string{"effort": "high"}}}}, "macbook")
	resHigh, err := ApplyPortableWithOptions(localCfg, remoteHigh, PortableApplyOptions{})
	tbMust(t, err)
	if !resHigh.Changed || localCfg.Bots[0].Model != "gemini-4-neon-high" || localCfg.Bots[0].ModelOptions["effort"] != "high" {
		t.Fatalf("expected high thinking level synced, got res=%+v bot=%+v", resHigh, localCfg.Bots[0])
	}

	// 3. New peer clears modelOptions ({}) and resets model to inherited ("") -> must clear on both memory and raw disk config.
	remoteClear := ExportPortable(&HubConfig{Bots: []BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", ModelInherited: true, ModelOptions: nil}}}, "macbook")
	resClear, err := ApplyPortableWithOptions(localCfg, remoteClear, PortableApplyOptions{})
	tbMust(t, err)
	if !resClear.Changed || !localCfg.Bots[0].ModelInherited || len(localCfg.Bots[0].ModelOptions) != 0 {
		t.Fatalf("expected cleared modelOptions and inherited model, got res=%+v bot=%+v", resClear, localCfg.Bots[0])
	}
	rawDisk := HubConfig{}
	tbMust(t, json.Unmarshal(tbVal(os.ReadFile(cfgPath))(t), &rawDisk))
	if rawDisk.Bots[0].Model != "" || len(rawDisk.Bots[0].ModelOptions) != 0 {
		t.Fatalf("expected disk bots.json to store empty inherited model and cleared modelOptions, got %+v", rawDisk.Bots[0])
	}

	// 4. ApplyPortableToRawConfig must also keep inherited model as "" on raw disk config.
	rawOnly := &HubConfig{DefaultHarness: "agy", DefaultModel: "gemini-4-neon-medium", Bots: []BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-high", ModelOptions: map[string]string{"effort": "high"}}}}
	tbMust(t, ApplyPortableToRawConfig(rawOnly, remoteClear, PortableApplyOptions{}))
	if rawOnly.Bots[0].Model != "" || len(rawOnly.Bots[0].ModelOptions) != 0 {
		t.Fatalf("ApplyPortableToRawConfig should persist inherited model as empty string and clear modelOptions, got %+v", rawOnly.Bots[0])
	}
}

func TestPortableSyncsGlobalDefaultsDesktopWorkerCompactionAndDesktopTarget(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{
		"defaultHarness": "opencode",
		"defaultModel": "gemini-4-neon-medium",
		"defaultModels": {"claude": "${LOCAL_CLAUDE_MODEL}"},
		"desktopHarness": "opencode",
		"desktopModel": "${LOCAL_DESK_MODEL}",
		"bots": [{"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "desktopTarget": "mac-mini"}]
	}`), 0o600))

	localCfg, _, err := Load(dir, cfgPath)
	tbMust(t, err)
	if !localCfg.Bots[0].HarnessInherited || !localCfg.Bots[0].ModelInherited {
		t.Fatalf("expected pebble to inherit default harness and model, got %+v", localCfg.Bots[0])
	}

	// 1. Export from remote with updated global defaults, desktop worker, compaction settings, and local/virtual desktopTarget.
	remoteCfg := &HubConfig{
		DefaultHarness:          "agy",
		DefaultHarnessUpdatedAt: "2026-12-18T01:00:00.000000000Z",
		DefaultModel:            "gemini-4-neon-high",
		DefaultModels:           map[string]string{"codex": "gpt-5.4"},
		DefaultModelsUpdatedAt:  "2026-12-18T01:00:00.000000000Z",
		DesktopHarness:          "claude",
		DesktopModel:            "claude-sonnet-4-6",
		DesktopWorkerUpdatedAt:  "2026-12-18T01:00:00.000000000Z",
		SessionContext: &SessionContextConfig{
			CompactionMode:          CompactionModePebbleRollover,
			MinCompactGrowthTokens:  60000,
			SoftCompactThresholdPct: 60,
			IdleCompactGraceSec:     30,
			UpdatedAt:               "2026-12-18T01:00:00.000000000Z",
		},
		Bots: []BotConfig{
			{ID: "pebble", Name: "Pebble", Harness: "agy", HarnessInherited: true, Model: "gemini-4-neon-high", ModelInherited: true, DesktopTarget: "local"},
			{ID: "worker", Name: "Worker", Harness: "agy", HarnessInherited: true, Model: "gemini-4-neon-high", ModelInherited: true, DesktopTarget: "virtual:worker"},
		},
	}

	settingsBundle := ExportPortableSettings(remoteCfg, "macbook")
	if settingsBundle.DefaultHarness == nil || *settingsBundle.DefaultHarness != "agy" {
		t.Fatalf("expected settings bundle defaultHarness=agy, got %+v", settingsBundle.DefaultHarness)
	}
	if settingsBundle.DefaultModel == nil || *settingsBundle.DefaultModel != "gemini-4-neon-high" {
		t.Fatalf("expected settings bundle defaultModel=gemini-4-neon-high, got %+v", settingsBundle.DefaultModel)
	}
	if settingsBundle.DesktopHarness == nil || *settingsBundle.DesktopHarness != "claude" || settingsBundle.DesktopModel == nil || *settingsBundle.DesktopModel != "claude-sonnet-4-6" {
		t.Fatalf("expected settings bundle desktop worker claude/claude-sonnet-4-6, got %+v / %+v", settingsBundle.DesktopHarness, settingsBundle.DesktopModel)
	}
	if settingsBundle.SessionContext == nil || settingsBundle.SessionContext.CompactionMode != CompactionModePebbleRollover || settingsBundle.SessionContext.MinCompactGrowthTokens != 60000 || settingsBundle.SessionContext.SoftCompactThresholdPct != 60 || settingsBundle.SessionContext.IdleCompactGraceSec != 30 {
		t.Fatalf("expected compaction fields preserved in ExportPortableSessionContext, got %+v", settingsBundle.SessionContext)
	}

	fullBundle := ExportPortable(remoteCfg, "macbook")
	if len(fullBundle.Bots) != 2 {
		t.Fatalf("expected 2 bots in bundle, got %d", len(fullBundle.Bots))
	}
	if fullBundle.Bots[0].DesktopTarget == nil || *fullBundle.Bots[0].DesktopTarget != "host:macbook" {
		t.Fatalf("expected local desktopTarget normalized to host:macbook, got %+v", fullBundle.Bots[0].DesktopTarget)
	}
	if fullBundle.Bots[1].DesktopTarget == nil || *fullBundle.Bots[1].DesktopTarget != "host:macbook:virtual:worker" {
		t.Fatalf("expected virtual desktopTarget normalized to host:macbook:virtual:worker, got %+v", fullBundle.Bots[1].DesktopTarget)
	}

	res, err := ApplyPortableWithOptions(localCfg, fullBundle, PortableApplyOptions{LocalHost: "mac-mini"})
	tbMust(t, err)
	if !res.Changed {
		t.Fatalf("expected ApplyPortableWithOptions to report Changed=true")
	}
	if localCfg.DefaultHarness != "agy" || localCfg.DefaultModel != "gemini-4-neon-high" || localCfg.DefaultModels["codex"] != "gpt-5.4" {
		t.Fatalf("expected synced global defaults, got harness=%q model=%q models=%v", localCfg.DefaultHarness, localCfg.DefaultModel, localCfg.DefaultModels)
	}
	if localCfg.DesktopHarness != "claude" {
		t.Fatalf("expected synced desktopHarness=claude, got %q", localCfg.DesktopHarness)
	}
	if localCfg.SessionContext == nil || localCfg.SessionContext.CompactionMode != CompactionModePebbleRollover || localCfg.SessionContext.MinCompactGrowthTokens != 60000 || localCfg.SessionContext.SoftCompactThresholdPct != 60 || localCfg.SessionContext.IdleCompactGraceSec != 30 {
		t.Fatalf("expected synced compaction fields, got %+v", localCfg.SessionContext)
	}
	if localCfg.Bots[0].Harness != "agy" || localCfg.Bots[0].Model != "gemini-4-neon-high" || localCfg.Bots[0].DesktopTarget != "host:macbook" {
		t.Fatalf("expected pebble synced with inherited defaults and host:macbook desktopTarget, got %+v", localCfg.Bots[0])
	}
	if localCfg.Bots[1].DesktopTarget != "host:macbook:virtual:worker" {
		t.Fatalf("expected worker desktopTarget host:macbook:virtual:worker, got %+v", localCfg.Bots[1])
	}

	// Verify raw disk config preserved local $ENV refs while persisting synced non-env fields.
	var rawDisk HubConfig
	tbMust(t, json.Unmarshal(tbVal(os.ReadFile(cfgPath))(t), &rawDisk))
	if rawDisk.DefaultModels["claude"] != "${LOCAL_CLAUDE_MODEL}" || rawDisk.DefaultModels["codex"] != "gpt-5.4" {
		t.Fatalf("expected raw disk defaultModels to preserve ${LOCAL_CLAUDE_MODEL} and add codex, got %+v", rawDisk.DefaultModels)
	}
	if rawDisk.DesktopModel != "${LOCAL_DESK_MODEL}" || rawDisk.DesktopHarness != "claude" {
		t.Fatalf("expected raw disk desktopModel to preserve ${LOCAL_DESK_MODEL}, got harness=%q model=%q", rawDisk.DesktopHarness, rawDisk.DesktopModel)
	}
	if rawDisk.Bots[0].DesktopTarget != "host:macbook" {
		t.Fatalf("expected raw disk pebble desktopTarget=host:macbook, got %q", rawDisk.Bots[0].DesktopTarget)
	}

	// 2. Legacy peer omitting new pointer fields must NOT clobber local values.
	legacyBundle := PortableBundle{
		Version:    1,
		SourceHost: "legacy-peer",
		Bots: []PortableBotConfig{{
			ID:   "pebble",
			Name: "Pebble",
		}},
	}
	resLegacy, err := ApplyPortableWithOptions(localCfg, legacyBundle, PortableApplyOptions{LocalHost: "mac-mini"})
	tbMust(t, err)
	if resLegacy.Changed {
		t.Fatalf("expected legacy peer bundle without new pointer fields to be a no-op, got %+v", resLegacy)
	}
	if localCfg.Bots[0].DesktopTarget != "host:macbook" || localCfg.DefaultHarness != "agy" {
		t.Fatalf("legacy peer clobbered synced fields: dt=%q defH=%q", localCfg.Bots[0].DesktopTarget, localCfg.DefaultHarness)
	}
}
