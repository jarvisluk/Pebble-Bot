package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGlobalPermissionModeOneTimeMigrationAndIdempotency(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")

	// Unmigrated config: defaultPermissionMode="ask".
	// - bot-match: permissionMode="ask" (matches default) -> migrated to inherited ("" on disk)
	// - bot-empty: permissionMode="" -> inherited ("" on disk)
	// - bot-override: permissionMode="plan" (differs from default) -> stays explicit override
	// - bot-legacy: autoApprove=false (legacy explicit) -> stays non-inherited
	raw := `{
		"defaultPermissionMode": "ask",
		"bots": [
			{"id": "bot-match", "name": "Match", "permissionMode": "ask"},
			{"id": "bot-empty", "name": "Empty"},
			{"id": "bot-override", "name": "Override", "permissionMode": "plan"},
			{"id": "bot-legacy", "name": "Legacy", "autoApprove": false}
		]
	}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))

	cfg, _, err := Load(root, cfgPath)
	tbMust(t, err)
	tbFailIf(t, !cfg.GlobalPermissionModeMigrated, "expected GlobalPermissionModeMigrated=true after Load")

	byID := map[string]BotConfig{}
	for _, b := range cfg.Bots {
		byID[b.ID] = b
	}
	tbFailIf(t, !byID["bot-match"].PermissionModeInherited || byID["bot-match"].PermissionMode != PermissionModeAsk,
		"bot-match should be migrated to inherited ask, got %+v", byID["bot-match"])
	tbFailIf(t, !byID["bot-empty"].PermissionModeInherited || byID["bot-empty"].PermissionMode != PermissionModeAsk,
		"bot-empty should be inherited ask, got %+v", byID["bot-empty"])
	tbFailIf(t, byID["bot-override"].PermissionModeInherited || byID["bot-override"].PermissionMode != PermissionModePlan,
		"bot-override should remain explicit plan, got %+v", byID["bot-override"])
	tbFailIf(t, byID["bot-legacy"].PermissionModeInherited || byID["bot-legacy"].AutoApprove == nil || *byID["bot-legacy"].AutoApprove,
		"bot-legacy with autoApprove=false must not be migrated, got %+v", byID["bot-legacy"])

	// Verify persisted disk JSON cleared bot-match permissionMode and marked globalPermissionModeMigrated=true.
	diskBytes, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	var diskCfg HubConfig
	tbMust(t, json.Unmarshal(diskBytes, &diskCfg))
	tbFailIf(t, !diskCfg.GlobalPermissionModeMigrated, "disk config must persist globalPermissionModeMigrated=true")
	diskByID := map[string]BotConfig{}
	for _, b := range diskCfg.Bots {
		diskByID[b.ID] = b
	}
	tbFailIf(t, diskByID["bot-match"].PermissionMode != "", "disk bot-match permissionMode must be cleared, got %q", diskByID["bot-match"].PermissionMode)
	tbFailIf(t, diskByID["bot-empty"].PermissionMode != "", "disk bot-empty permissionMode must remain empty, got %q", diskByID["bot-empty"].PermissionMode)
	tbFailIf(t, diskByID["bot-override"].PermissionMode != PermissionModePlan, "disk bot-override must keep plan, got %q", diskByID["bot-override"].PermissionMode)
	tbFailIf(t, diskByID["bot-legacy"].AutoApprove == nil || *diskByID["bot-legacy"].AutoApprove, "disk bot-legacy must keep autoApprove=false")

	// Idempotency: after migration is marked true, an explicit override matching defaultPermissionMode MUST stay non-inherited on reload.
	tbMust(t, UpdateRaw(cfg, func(rawCfg *HubConfig) error {
		for i := range rawCfg.Bots {
			if rawCfg.Bots[i].ID == "bot-match" {
				rawCfg.Bots[i].PermissionMode = PermissionModeAsk
			}
		}
		return nil
	}))
	reloaded, _, err := Load(root, cfgPath)
	tbMust(t, err)
	for _, b := range reloaded.Bots {
		if b.ID == "bot-match" && b.PermissionModeInherited {
			t.Fatalf("already-migrated config must not re-migrate explicit override bot-match: %+v", b)
		}
	}
}

func TestPortableSyncDefaultPermissionModeAndInheritedBot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"globalPermissionModeMigrated":true,"defaultPermissionMode":"auto","bots":[{"id":"inh","name":"Inh","workspace":"./inh"},{"id":"exp","name":"Exp","workspace":"./exp","permissionMode":"plan"}]}`), 0o600))

	localCfg, _, err := Load(dir, cfgPath)
	tbMust(t, err)
	tbFailIf(t, !localCfg.Bots[0].PermissionModeInherited || localCfg.Bots[0].PermissionMode != PermissionModeAuto,
		"expected inh to inherit auto, got %+v", localCfg.Bots[0])
	tbFailIf(t, localCfg.Bots[1].PermissionModeInherited || localCfg.Bots[1].PermissionMode != PermissionModePlan,
		"expected exp to override plan, got %+v", localCfg.Bots[1])

	// Exported portable bot must omit permissionMode for inherited bots and preserve it for explicit bots.
	exported := ExportPortable(localCfg, "host-a")
	tbFailIf(t, len(exported.Bots) != 2, "expected 2 exported bots")
	tbFailIf(t, exported.Bots[0].PermissionMode != "", "inherited bot must export empty permissionMode, got %q", exported.Bots[0].PermissionMode)
	tbFailIf(t, exported.Bots[1].PermissionMode != PermissionModePlan, "explicit bot must export plan, got %q", exported.Bots[1].PermissionMode)

	// Applying a remote defaultPermissionMode=ask updates inherited bot in memory while keeping disk permissionMode="".
	remoteSettings := ExportPortableSettings(&HubConfig{
		DefaultPermissionMode:          PermissionModeAsk,
		DefaultPermissionModeUpdatedAt: "2026-12-29T18:00:00.000000000Z",
	}, "host-b")
	plan, err := PlanPortableMerge(localCfg, remoteSettings, PortableApplyOptions{LocalHost: "host-a"})
	tbMust(t, err)
	tbFailIf(t, !plan.Changes.DefaultPermissionMode, "expected DefaultPermissionMode change")
	plan.ApplyToMemory(localCfg)
	tbFailIf(t, localCfg.Bots[0].PermissionMode != PermissionModeAsk || !localCfg.Bots[0].PermissionModeInherited,
		"inherited bot should update to ask in memory, got %+v", localCfg.Bots[0])
	tbFailIf(t, localCfg.Bots[1].PermissionMode != PermissionModePlan || localCfg.Bots[1].PermissionModeInherited,
		"explicit bot should remain plan, got %+v", localCfg.Bots[1])
	tbMust(t, UpdateRaw(localCfg, plan.ApplyToRaw))
	var rawDisk HubConfig
	bDisk, err := os.ReadFile(cfgPath)
	tbMust(t, err)
	tbMust(t, json.Unmarshal(bDisk, &rawDisk))
	tbFailIf(t, rawDisk.DefaultPermissionMode != PermissionModeAsk, "disk defaultPermissionMode = %q, want ask", rawDisk.DefaultPermissionMode)
	tbFailIf(t, rawDisk.Bots[0].PermissionMode != "", "disk inherited bot must stay empty permissionMode, got %q", rawDisk.Bots[0].PermissionMode)
}
