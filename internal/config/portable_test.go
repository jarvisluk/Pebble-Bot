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
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOT_HUB_API_TOKEN", "tok-123")
	t.Setenv("MY_SECRET", "sec-456")

	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	remoteCfg := &HubConfig{
		Bots: []BotConfig{
			{
				ID:          "assistant",
				Name:        "Mac mini Assistant",
				Description: "Synced description",
				Avatar:      "pebble-2",
				Color:       "#7fa14a",
				Harness:     "opencode",
				Model:       "anthropic/claude-sonnet-4-5",
				Schedules: []ScheduleConfig{
					{
						ID:              "daily",
						Name:            "Daily",
						DailyAt:         "09:00",
						Timezone:        "Asia/Shanghai",
						WatchCommand:    "df -h",
						WatchTimeoutSec: 20,
						Harness:         "codex",
						Model:           "gpt-5",
						Prompt:          "Hi",
					},
					{
						ID:       "once-reminder",
						Name:     "Once",
						RunAt:    "2026-12-13T02:30:00+08:00",
						Timezone: "Asia/Shanghai",
						Prompt:   "Remind",
					},
				},
			},
			{
				ID:          "researcher",
				Name:        "Researcher",
				Description: "New synced bot",
				Harness:     "dsh",
				Model:       "deepseek-chat",
			},
		},
	}

	bundle := ExportPortable(remoteCfg, "mac-mini")
	if len(bundle.Bots) != 2 {
		t.Fatalf("expected 2 portable bots, got %d", len(bundle.Bots))
	}

	changed, added, updated, err := ApplyPortable(localCfg, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || len(added) != 1 || added[0] != "researcher" || len(updated) != 1 || updated[0] != "assistant" {
		t.Fatalf("unexpected apply result: changed=%v added=%v updated=%v", changed, added, updated)
	}

	if localCfg.Bots[0].Harness != "claude" || localCfg.Bots[0].Model != "opus" {
		t.Fatalf("local harness/model overwritten: %+v", localCfg.Bots[0])
	}
	if localCfg.Bots[0].Name != "Mac mini Assistant" || len(localCfg.Bots[0].Schedules) != 2 {
		t.Fatalf("portable fields not updated: %+v", localCfg.Bots[0])
	}
	if s0 := localCfg.Bots[0].Schedules[0]; s0.Timezone != "Asia/Shanghai" || s0.WatchCommand != "df -h" || s0.WatchTimeoutSec != 20 || s0.Harness != "codex" || s0.Model != "gpt-5" {
		t.Fatalf("portable schedule fields lost: %+v", s0)
	}
	if s1 := localCfg.Bots[0].Schedules[1]; s1.RunAt != "2026-12-13T02:30:00+08:00" || s1.Timezone != "Asia/Shanghai" {
		t.Fatalf("portable schedule runAt fields lost: %+v", s1)
	}

	if localCfg.Bots[1].Harness != "claude" || localCfg.Bots[1].Model != "sonnet" {
		t.Fatalf("new bot should inherit local defaults, got harness=%q model=%q", localCfg.Bots[1].Harness, localCfg.Bots[1].Model)
	}

	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "${BOT_HUB_API_TOKEN}") || !strings.Contains(disk, "${MY_SECRET}") {
		t.Fatalf("env var references were expanded on disk:\n%s", disk)
	}
}

func TestExportAndApplyPortableStripsAndPreservesWebhookSecret(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCAL_HOOK_SECRET", "super-secret-value")

	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if localCfg.Bots[0].Schedules[0].WebhookSecret != "super-secret-value" {
		t.Fatalf("expected Load to expand local webhookSecret, got %q", localCfg.Bots[0].Schedules[0].WebhookSecret)
	}

	exported := ExportPortable(localCfg, "host-a")
	if len(exported.Bots) != 1 || len(exported.Bots[0].Schedules) != 1 {
		t.Fatalf("unexpected exported bots: %+v", exported.Bots)
	}
	if got := exported.Bots[0].Schedules[0].WebhookSecret; got != "" {
		t.Fatalf("ExportPortable leaked WebhookSecret: %q", got)
	}

	remoteBundle := PortableBundle{
		Version: 1,
		Bots: []PortableBotConfig{
			{
				ID:   "assistant",
				Name: "Updated Assistant",
				Schedules: []ScheduleConfig{
					{
						ID:             "hook-job",
						Name:           "Hook Job",
						WebhookTrigger: true,
						WebhookSecret:  "remote-overwrite-attempt",
						Prompt:         "new prompt",
					},
					{
						ID:             "new-job",
						Name:           "New Job",
						WebhookTrigger: true,
						WebhookSecret:  "remote-injected-secret",
						Prompt:         "hello",
					},
				},
			},
		},
	}
	if _, _, _, err := ApplyPortable(localCfg, remoteBundle); err != nil {
		t.Fatal(err)
	}
	if got := localCfg.Bots[0].Schedules[0].WebhookSecret; got != "super-secret-value" {
		t.Fatalf("local in-memory WebhookSecret overwritten: got %q, want super-secret-value", got)
	}
	if got := localCfg.Bots[0].Schedules[1].WebhookSecret; got != "" {
		t.Fatalf("remote WebhookSecret imported on new schedule: got %q", got)
	}
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := string(diskBytes)
	if !strings.Contains(disk, "${LOCAL_HOOK_SECRET}") {
		t.Fatalf("expected ${LOCAL_HOOK_SECRET} preserved on disk:\n%s", disk)
	}
	if strings.Contains(disk, "remote-overwrite-attempt") || strings.Contains(disk, "remote-injected-secret") || strings.Contains(disk, "super-secret-value") {
		t.Fatalf("plaintext/remote webhook secrets leaked to disk:\n%s", disk)
	}
}

func TestExportPortablePopulatesMetadataAndTombstones(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	cfg := &HubConfig{
		Bots: []BotConfig{
			{
				ID:   "assistant",
				Name: "Assistant",
				Schedules: []ScheduleConfig{
					{ID: "keep-job", Name: "Keep", EveryMinutes: 15, Prompt: "hi"},
				},
			},
		},
	}

	plain := ExportPortable(cfg, "host-a")
	if len(plain.Bots) != 1 || plain.Bots[0].UpdatedAt == "" || plain.Bots[0].UpdatedBy != "host-a" {
		t.Fatalf("expected UpdatedAt and UpdatedBy populated on ExportPortable, got %+v", plain.Bots)
	}

	withMeta := ExportPortableWithOptions(cfg, "host-a", PortableExportOptions{
		Now: fixedNow,
		BotMeta: map[string]PortableBotMeta{
			"assistant": {
				UpdatedAt:        "2026-12-12T09:30:00Z",
				UpdatedBy:        "host-a",
				DeletedSchedules: []string{"removed-job", "keep-job"},
			},
			"retired": {
				UpdatedAt: "2026-12-12T09:45:00Z",
				UpdatedBy: "host-a",
				Deleted:   true,
			},
		},
	})
	if len(withMeta.Bots) != 2 {
		t.Fatalf("expected 1 active bot + 1 tombstone, got %+v", withMeta.Bots)
	}
	if withMeta.Bots[0].UpdatedAt != "2026-12-12T09:30:00Z" || len(withMeta.Bots[0].DeletedSchedules) != 1 || withMeta.Bots[0].DeletedSchedules[0] != "removed-job" {
		t.Fatalf("unexpected active bot metadata/deletedSchedules: %+v", withMeta.Bots[0])
	}
	if !withMeta.Bots[1].Deleted || withMeta.Bots[1].ID != "retired" || withMeta.Bots[1].UpdatedAt != "2026-12-12T09:45:00Z" {
		t.Fatalf("unexpected bot tombstone: %+v", withMeta.Bots[1])
	}
}

func TestApplyPortableRespectsUpdatedAtAndTombstones(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	staleRemote := PortableBundle{
		Version:    1,
		SourceHost: "host-b",
		Bots: []PortableBotConfig{
			{
				ID:          "assistant",
				Name:        "Stale Remote Name",
				Description: "Old remote edit",
				UpdatedAt:   "2026-12-12T08:00:00Z",
				UpdatedBy:   "host-b",
			},
			{
				ID:        "deleted-bot",
				Name:      "Zombie Bot",
				UpdatedAt: "2026-12-12T08:00:00Z",
				UpdatedBy: "host-b",
			},
		},
	}

	res, err := ApplyPortableWithOptions(localCfg, staleRemote, PortableApplyOptions{
		LocalBotMeta: map[string]PortableBotMeta{
			"assistant": {
				UpdatedAt: "2026-12-12T09:00:00Z",
				UpdatedBy: "host-a",
			},
			"deleted-bot": {
				UpdatedAt: "2026-12-12T09:00:00Z",
				UpdatedBy: "host-a",
				Deleted:   true,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || len(res.SkippedBots) != 2 {
		t.Fatalf("expected stale overwrite and zombie resurrection skipped, got %+v", res)
	}
	if len(localCfg.Bots) != 1 || localCfg.Bots[0].Name != "Newer Local Name" {
		t.Fatalf("local bot was corrupted by stale remote: %+v", localCfg.Bots)
	}

	// Schedule deletion tombstone prevents resurrection when remote is not newer.
	schedResurrection := PortableBundle{
		Version: 1,
		Bots: []PortableBotConfig{
			{
				ID:        "assistant",
				Name:      "Updated Name",
				UpdatedAt: "2026-12-12T09:30:00Z",
				Schedules: []ScheduleConfig{
					{ID: "s-keep", Name: "Keep", EveryMinutes: 10, Prompt: "updated"},
					{ID: "s-deleted", Name: "Zombie Schedule", EveryMinutes: 5, Prompt: "zombie"},
				},
			},
		},
	}
	res2, err := ApplyPortableWithOptions(localCfg, schedResurrection, PortableApplyOptions{
		LocalBotMeta: map[string]PortableBotMeta{
			"assistant": {
				UpdatedAt: "2026-12-12T09:00:00Z",
				DeletedScheduleAt: map[string]string{
					"s-deleted": "2026-12-12T10:00:00Z",
				},
			},
		},
	})
	if err != nil || !res2.Changed {
		t.Fatalf("expected non-tombstoned updates applied, got res=%+v err=%v", res2, err)
	}
	if len(localCfg.Bots[0].Schedules) != 1 || localCfg.Bots[0].Schedules[0].ID != "s-keep" {
		t.Fatalf("tombstoned schedule resurrected: %+v", localCfg.Bots[0].Schedules)
	}
}

func TestApplyPortableRefusesDifferentRootCommitProjectMerge(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	remote := PortableBundle{
		Version: 1,
		Projects: []project.ProjectConfig{
			{
				ID:            "app",
				Name:          "Completely Different Repo",
				RootCommit:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				DefaultBranch: "develop",
			},
			{
				ID:            "shared",
				Name:          "Shared Remote Updated",
				RootCommit:    "2222222222222222222222222222222222222222",
				DefaultBranch: "main",
			},
		},
	}

	res, err := ApplyPortableWithOptions(localCfg, remote, PortableApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ProjectCollisions) != 1 || res.ProjectCollisions[0].ProjectID != "app" || res.ProjectCollisions[0].Reason != "root_commit_mismatch" {
		t.Fatalf("expected project rootCommit collision reported for app, got %+v", res.ProjectCollisions)
	}
	if localCfg.Projects[0].Name != "Local App Repo" || localCfg.Projects[0].RootCommit != "1111111111111111111111111111111111111111" {
		t.Fatalf("colliding local project was overwritten: %+v", localCfg.Projects[0])
	}
	if localCfg.Projects[1].Name != "Shared Remote Updated" {
		t.Fatalf("expected matching rootCommit project to merge, got %+v", localCfg.Projects[1])
	}
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), "Completely Different Repo") || !strings.Contains(string(diskBytes), "Local App Repo") {
		t.Fatalf("colliding remote project leaked to disk:\n%s", string(diskBytes))
	}
}

func TestExportAndApplyPortableSyncsAllowedProjects(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	localCfg, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	if d1, d2 := PortableBotDigest(BotConfig{ID: "assistant", Name: "Assistant", AllowedProjects: []string{"proj-a"}}),
		PortableBotDigest(BotConfig{ID: "assistant", Name: "Assistant", AllowedProjects: []string{"proj-b"}}); d1 == d2 {
		t.Fatalf("expected PortableBotDigest to differ when AllowedProjects changes (both=%q)", d1)
	}

	remoteCfg := &HubConfig{
		Bots: []BotConfig{
			{
				ID:              "assistant",
				Name:            "Assistant",
				AllowedProjects: []string{" proj-remote ", "proj-shared", "proj-remote", "../invalid"},
			},
			{
				ID:              "merged-bot",
				Name:            "Merged Bot Remote",
				AllowedProjects: []string{"proj-b", "proj-a"},
			},
			{
				ID:              "scoped-new",
				Name:            "Scoped New",
				AllowedProjects: []string{"proj-only"},
			},
		},
	}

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

	// Verify JSON serialization uses allowedProjects and omits empty allowlists.
	bundleJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bundleJSON), `"allowedProjects":["proj-remote","proj-shared"]`) {
		t.Fatalf("expected allowedProjects in exported portable JSON:\n%s", string(bundleJSON))
	}

	res, err := ApplyPortableWithOptions(localCfg, bundle, PortableApplyOptions{
		MergeBots: map[string]bool{"merged-bot": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || !slices.Equal(res.Added, []string{"scoped-new"}) || len(res.Updated) != 2 {
		t.Fatalf("unexpected apply result: %+v", res)
	}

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

	// Reload from disk and verify UpdateRaw persisted AllowedProjects without expanding env placeholders.
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diskBytes), "${MY_SECRET}") {
		t.Fatalf("expected ${MY_SECRET} placeholder preserved on disk:\n%s", string(diskBytes))
	}
	reloaded, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("reload config after ApplyPortable: %v", err)
	}
	reloadedByID := make(map[string]BotConfig, len(reloaded.Bots))
	for _, b := range reloaded.Bots {
		reloadedByID[b.ID] = b
	}
	if !slices.Equal(reloadedByID["assistant"].AllowedProjects, []string{"proj-remote", "proj-shared"}) ||
		!slices.Equal(reloadedByID["merged-bot"].AllowedProjects, []string{"proj-a", "proj-b"}) ||
		!slices.Equal(reloadedByID["scoped-new"].AllowedProjects, []string{"proj-only"}) {
		t.Fatalf("reloaded AllowedProjects mismatch: assistant=%v merged=%v new=%v",
			reloadedByID["assistant"].AllowedProjects,
			reloadedByID["merged-bot"].AllowedProjects,
			reloadedByID["scoped-new"].AllowedProjects)
	}

	// Clearing AllowedProjects on a newer remote bundle propagates and clears local restriction on disk.
	clearBundle := PortableBundle{
		Version: 1,
		Bots: []PortableBotConfig{
			{
				ID:        "assistant",
				Name:      "Assistant",
				UpdatedAt: "2026-12-13T00:00:00Z",
			},
		},
	}
	changed, _, updated, err := ApplyPortable(localCfg, clearBundle)
	if err != nil || !changed || !slices.Equal(updated, []string{"assistant"}) {
		t.Fatalf("expected clearing AllowedProjects to update assistant, got changed=%v updated=%v err=%v", changed, updated, err)
	}
	if len(localCfg.Bots[0].AllowedProjects) != 0 {
		t.Fatalf("expected assistant AllowedProjects cleared in memory, got %v", localCfg.Bots[0].AllowedProjects)
	}
	reloadedAfterClear, _, err := Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("reload config after clearing AllowedProjects: %v", err)
	}
	if len(reloadedAfterClear.Bots[0].AllowedProjects) != 0 {
		t.Fatalf("expected assistant AllowedProjects cleared on disk, got %v", reloadedAfterClear.Bots[0].AllowedProjects)
	}
}

func TestApplyPortableProjectTombstonesNoResurrection(t *testing.T) {
	t.Parallel()
	t1 := "2026-06-01T00:00:00Z"
	t2 := "2026-06-01T01:00:00Z"
	t3 := "2026-06-01T02:00:00Z"

	bundle := ExportPortableWithOptions(&HubConfig{
		Projects: []project.ProjectConfig{
			{ID: "keep-proj", Name: "Keep", UpdatedAt: t1},
		},
	}, "host-a", PortableExportOptions{
		ProjectMeta: map[string]PortableProjectMeta{
			"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true},
		},
	})
	if len(bundle.DeletedProjects) != 1 || bundle.DeletedProjects[0].ID != "gone-proj" {
		t.Fatalf("expected DeletedProjects to include gone-proj, got %+v", bundle.DeletedProjects)
	}

	localCfg := &HubConfig{
		Projects: []project.ProjectConfig{
			{ID: "gone-proj", Name: "Gone", UpdatedAt: t1},
		},
	}
	res, err := ApplyPortableWithOptions(localCfg, bundle, PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions failed: %v", err)
	}
	if !res.Changed {
		t.Fatalf("expected changed=true when remote tombstone deletes local project")
	}
	for _, p := range localCfg.Projects {
		if p.ID == "gone-proj" {
			t.Fatalf("expected gone-proj to be deleted by remote tombstone")
		}
	}

	staleBundle := PortableBundle{
		Version: 1,
		Projects: []project.ProjectConfig{
			{ID: "gone-proj", Name: "Gone Old", UpdatedAt: t1},
		},
	}
	res2, err := ApplyPortableWithOptions(localCfg, staleBundle, PortableApplyOptions{
		LocalProjectMeta: map[string]PortableProjectMeta{
			"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions stale failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("expected stale remote project not to resurrect tombstoned project")
	}
	for _, p := range localCfg.Projects {
		if p.ID == "gone-proj" {
			t.Fatalf("tombstoned project resurrected unexpectedly")
		}
	}

	recreatedBundle := PortableBundle{
		Version: 1,
		Projects: []project.ProjectConfig{
			{ID: "gone-proj", Name: "Gone Recreated", UpdatedAt: t3},
		},
	}
	res3, err := ApplyPortableWithOptions(localCfg, recreatedBundle, PortableApplyOptions{
		LocalProjectMeta: map[string]PortableProjectMeta{
			"gone-proj": {UpdatedAt: t2, UpdatedBy: "host-a", Deleted: true},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions recreated failed: %v", err)
	}
	if !res3.Changed {
		t.Fatalf("expected strictly newer recreated project to restore")
	}
	found := false
	for _, p := range localCfg.Projects {
		if p.ID == "gone-proj" && p.Name == "Gone Recreated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected recreated gone-proj in localCfg.Projects, got %+v", localCfg.Projects)
	}
}

func TestExportAndApplyPortableSyncsPinnedBots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"a","name":"A","workspace":"./a"},{"id":"b","name":"B","workspace":"./b"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	localCfg := &HubConfig{
		ConfigPath: cfgPath,
		Bots: []BotConfig{
			{ID: "a", Name: "A", Workspace: filepath.Join(dir, "a")},
			{ID: "b", Name: "B", Workspace: filepath.Join(dir, "b")},
		},
		PinnedBots:          []string{"a"},
		PinnedBotsUpdatedAt: "2026-12-15T01:00:00.000000000Z",
	}

	staleBundle := ExportPortable(&HubConfig{
		Bots:                localCfg.Bots,
		PinnedBots:          []string{"b"},
		PinnedBotsUpdatedAt: "2026-12-15T00:30:00.000000000Z",
	}, "peer-old")
	resStale, err := ApplyPortableWithOptions(localCfg, staleBundle, PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions stale: %v", err)
	}
	if resStale.Changed {
		t.Fatalf("expected stale pinnedBots not to overwrite local")
	}
	if len(localCfg.PinnedBots) != 1 || localCfg.PinnedBots[0] != "a" {
		t.Fatalf("local PinnedBots mutated by stale bundle: %+v", localCfg.PinnedBots)
	}

	newerBundle := ExportPortable(&HubConfig{
		Bots:                localCfg.Bots,
		PinnedBots:          []string{"b", "missing", "a", "b"},
		PinnedBotsUpdatedAt: "2026-12-15T02:00:00.000000000Z",
	}, "peer-new")
	resNewer, err := ApplyPortableWithOptions(localCfg, newerBundle, PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions newer: %v", err)
	}
	if !resNewer.Changed {
		t.Fatalf("expected newer pinnedBots to apply")
	}
	if len(localCfg.PinnedBots) != 2 || localCfg.PinnedBots[0] != "b" || localCfg.PinnedBots[1] != "a" {
		t.Fatalf("unexpected merged PinnedBots: %+v", localCfg.PinnedBots)
	}

	clearBundle := ExportPortable(&HubConfig{
		Bots:                localCfg.Bots,
		PinnedBots:          nil,
		PinnedBotsUpdatedAt: "2026-12-15T03:00:00.000000000Z",
	}, "peer-clear")
	resClear, err := ApplyPortableWithOptions(localCfg, clearBundle, PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions clear: %v", err)
	}
	if !resClear.Changed {
		t.Fatalf("expected newer empty pinnedBots to clear local pins")
	}
	if len(localCfg.PinnedBots) != 0 {
		t.Fatalf("expected PinnedBots cleared, got %+v", localCfg.PinnedBots)
	}

	reloaded, _, err := Load(dir, cfgPath)
	if err != nil {
		t.Fatalf("Load after ApplyPortableWithOptions: %v", err)
	}
	if len(reloaded.PinnedBots) != 0 || reloaded.PinnedBotsUpdatedAt != "2026-12-15T03:00:00.000000000Z" {
		t.Fatalf("persisted pinnedBots mismatch: %+v updatedAt=%q", reloaded.PinnedBots, reloaded.PinnedBotsUpdatedAt)
	}
}
