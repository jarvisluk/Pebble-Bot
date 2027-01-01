package config

import (
	"maps"
	"testing"
)

func fieldMergeBoolPtr(v bool) *bool { return &v }

type fieldMergeNode struct {
	hostID                 string
	cfg                    *HubConfig
	botMeta                map[string]PortableBotMeta
	botDigests             map[string]string
	botFieldDigests        map[string]map[string]string
	settingsFieldDigests   map[string]string
	settingsFieldUpdatedAt map[string]string
	legacyOldNode          bool // simulates pre-upgrade node without per-field timestamps
}

func newFieldMergeNode(hostID string, cfg *HubConfig, baseTS string, legacy bool) *fieldMergeNode {
	n := &fieldMergeNode{
		hostID:          hostID,
		cfg:             cfg,
		botMeta:         make(map[string]PortableBotMeta),
		botDigests:      make(map[string]string),
		botFieldDigests: make(map[string]map[string]string),
		legacyOldNode:   legacy,
	}
	for _, b := range cfg.Bots {
		fd := PortableBotFieldDigests(b)
		fts := make(map[string]string, len(fd))
		for k := range fd {
			fts[k] = baseTS
		}
		n.botDigests[b.ID] = PortableBotDigest(b)
		n.botFieldDigests[b.ID] = fd
		n.botMeta[b.ID] = PortableBotMeta{
			UpdatedAt:      baseTS,
			UpdatedBy:      hostID,
			FieldUpdatedAt: fts,
		}
	}
	sfd := PortableSettingsFieldDigests(cfg)
	sfts := make(map[string]string, len(sfd))
	for k := range sfd {
		sfts[k] = baseTS
	}
	n.settingsFieldDigests = sfd
	n.settingsFieldUpdatedAt = sfts
	return n
}

func (n *fieldMergeNode) recordLocalMutation(ts string) {
	for _, b := range n.cfg.Bots {
		bm := n.botMeta[b.ID]
		curFD := PortableBotFieldDigests(b)
		nextFD, nextFTS, changed := ReconcileFieldMeta(n.botFieldDigests[b.ID], bm.FieldUpdatedAt, curFD, bm.UpdatedAt, ts)
		n.botFieldDigests[b.ID] = nextFD
		bm.FieldUpdatedAt = nextFTS
		curDigest := PortableBotDigest(b)
		if changed || n.botDigests[b.ID] != curDigest {
			n.botDigests[b.ID] = curDigest
			bm.UpdatedAt = ts
			bm.UpdatedBy = n.hostID
		}
		n.botMeta[b.ID] = bm
	}
	curSFD := PortableSettingsFieldDigests(n.cfg)
	n.settingsFieldDigests, n.settingsFieldUpdatedAt, _ = ReconcileFieldMeta(n.settingsFieldDigests, n.settingsFieldUpdatedAt, curSFD, "", ts)
}

func (n *fieldMergeNode) export() PortableBundle {
	if n.legacyOldNode {
		oldMeta := make(map[string]PortableBotMeta, len(n.botMeta))
		for id, m := range n.botMeta {
			m.FieldUpdatedAt = nil
			oldMeta[id] = m
		}
		return ExportPortableWithOptions(n.cfg, n.hostID, PortableExportOptions{BotMeta: oldMeta})
	}
	return ExportPortableWithOptions(n.cfg, n.hostID, PortableExportOptions{
		BotMeta:                n.botMeta,
		SettingsFieldUpdatedAt: n.settingsFieldUpdatedAt,
	})
}

func (n *fieldMergeNode) apply(t *testing.T, bundle PortableBundle) PortableApplyResult {
	t.Helper()
	opts := PortableApplyOptions{
		LocalHost:                   n.hostID,
		LocalBotMeta:                n.botMeta,
		LocalSettingsFieldUpdatedAt: n.settingsFieldUpdatedAt,
	}
	if n.legacyOldNode {
		oldMeta := make(map[string]PortableBotMeta, len(n.botMeta))
		for id, m := range n.botMeta {
			m.FieldUpdatedAt = nil
			oldMeta[id] = m
		}
		opts.LocalBotMeta = oldMeta
		opts.LocalSettingsFieldUpdatedAt = nil
	}
	plan, err := PlanPortableMerge(n.cfg, bundle, opts)
	if err != nil {
		t.Fatalf("PlanPortableMerge on %s: %v", n.hostID, err)
	}
	if !plan.Result.Changed {
		return plan.Result
	}
	plan.ApplyToMemory(n.cfg)
	rawCopy := *n.cfg
	if err := plan.ApplyToRaw(&rawCopy); err != nil {
		t.Fatalf("ApplyToRaw on %s: %v", n.hostID, err)
	}

	if len(plan.MetaDelta.SettingsFieldUpdatedAt) > 0 {
		if n.settingsFieldUpdatedAt == nil {
			n.settingsFieldUpdatedAt = make(map[string]string)
		}
		maps.Copy(n.settingsFieldUpdatedAt, plan.MetaDelta.SettingsFieldUpdatedAt)
		n.settingsFieldDigests = PortableSettingsFieldDigests(n.cfg)
	}
	for _, bd := range plan.MetaDelta.Bots {
		if !bd.Upsert {
			continue
		}
		bm := n.botMeta[bd.BotID]
		bm.UpdatedAt = bd.UpdatedAt
		bm.UpdatedBy = bd.UpdatedBy
		for _, b := range n.cfg.Bots {
			if b.ID == bd.BotID {
				n.botDigests[bd.BotID] = PortableBotDigest(b)
				n.botFieldDigests[bd.BotID] = PortableBotFieldDigests(b)
				break
			}
		}
		if len(bd.FieldUpdatedAt) > 0 {
			if bm.FieldUpdatedAt == nil {
				bm.FieldUpdatedAt = make(map[string]string)
			}
			maps.Copy(bm.FieldUpdatedAt, bd.FieldUpdatedAt)
		}
		n.botMeta[bd.BotID] = bm
	}
	return plan.Result
}

func makeBasePortableHubConfig(t0 string) *HubConfig {
	return &HubConfig{
		DefaultHarness:          "claude",
		DefaultHarnessUpdatedAt: t0,
		DefaultModel:            "sonnet",
		DefaultModels:           map[string]string{"claude": "sonnet", "codex": "gpt-5"},
		DefaultModelsUpdatedAt:  t0,
		DesktopHarness:          "claude",
		DesktopModel:            "sonnet",
		DesktopWorkerUpdatedAt:  t0,
		SessionContext: &SessionContextConfig{
			ShowContextStats:        fieldMergeBoolPtr(true),
			AutoCompactThresholdPct: 75,
			UpdatedAt:               t0,
		},
		VoicePrefs: &VoicePrefsConfig{
			Language:      "zh",
			PolishEnabled: fieldMergeBoolPtr(false),
			UpdatedAt:     t0,
		},
		VaultSecurity: &VaultSecurityConfig{
			VaultAutoLockSeconds: 300,
			VaultLockOnSleep:     fieldMergeBoolPtr(true),
			UpdatedAt:            t0,
		},
		MCPAllow:           []string{"github"},
		MCPDeny:            []string{"shell"},
		MCPPolicyUpdatedAt: t0,
		Bots: []BotConfig{
			{
				ID:             "worker",
				Name:           "Worker",
				Harness:        "claude",
				Model:          "sonnet",
				ModelOptions:   map[string]string{"thinking": "low", "effort": "medium"},
				PermissionMode: "ask",
				TimeoutSec:     600,
				SetupCommand:   "echo base",
			},
		},
	}
}

func TestPortableFieldLevelMergeOfflineConcurrentEditsAndConvergence(t *testing.T) {
	t.Parallel()
	t0 := "2026-12-31T00:00:00.000000000Z"
	t1 := "2026-12-31T00:01:00.000000000Z"
	t2 := "2026-12-31T00:02:00.000000000Z"

	nodeA := newFieldMergeNode("host-a", makeBasePortableHubConfig(t0), t0, false)
	nodeB := newFieldMergeNode("host-b", makeBasePortableHubConfig(t0), t0, false)

	// Offline edits on Host A at T1.
	nodeA.cfg.Bots[0].Model = "opus"
	nodeA.cfg.Bots[0].ModelOptions["thinking"] = "high"
	nodeA.cfg.DefaultModels["claude"] = "opus"
	nodeA.cfg.DefaultModelsUpdatedAt = t1
	nodeA.cfg.SessionContext.AutoCompactThresholdPct = 85
	nodeA.cfg.SessionContext.UpdatedAt = t1
	nodeA.cfg.VoicePrefs.PolishEnabled = fieldMergeBoolPtr(true)
	nodeA.cfg.VoicePrefs.UpdatedAt = t1
	nodeA.cfg.MCPAllow = []string{"github", "linear"}
	nodeA.cfg.MCPPolicyUpdatedAt = t1
	nodeA.recordLocalMutation(t1)

	// Offline edits on Host B at T2 (newer overall timestamp, disjoint fields).
	nodeB.cfg.Bots[0].PermissionMode = "auto"
	nodeB.cfg.Bots[0].TimeoutSec = 1200
	nodeB.cfg.Bots[0].ModelOptions["effort"] = "high"
	nodeB.cfg.DefaultModels["codex"] = "gpt-5.4"
	nodeB.cfg.DefaultModelsUpdatedAt = t2
	nodeB.cfg.SessionContext.ShowContextStats = fieldMergeBoolPtr(false)
	nodeB.cfg.SessionContext.UpdatedAt = t2
	nodeB.cfg.VoicePrefs.Language = "en"
	nodeB.cfg.VoicePrefs.UpdatedAt = t2
	nodeB.cfg.MCPDeny = []string{"shell", "danger"}
	nodeB.cfg.MCPPolicyUpdatedAt = t2
	nodeB.recordLocalMutation(t2)

	// Run 4 bidirectional sync rounds; Round 1 merges, Rounds 2..4 MUST report Changed==false.
	for round := 1; round <= 4; round++ {
		resA := nodeA.apply(t, nodeB.export())
		resB := nodeB.apply(t, nodeA.export())
		if round == 1 {
			if !resA.Changed || !resB.Changed {
				t.Fatalf("round 1 expected both nodes to merge changes, got resA.Changed=%v resB.Changed=%v", resA.Changed, resB.Changed)
			}
		} else {
			if resA.Changed || resB.Changed {
				t.Fatalf("round %d expected 0 convergence changes, got resA=%+v resB=%+v", round, resA, resB)
			}
		}
	}

	// Both nodes must retain ALL edits from BOTH offline hosts without silent overwrite.
	for _, n := range []*fieldMergeNode{nodeA, nodeB} {
		b := n.cfg.Bots[0]
		if b.Model != "opus" {
			t.Fatalf("%s lost host-a bot.Model edit: got %q", n.hostID, b.Model)
		}
		if b.PermissionMode != "auto" {
			t.Fatalf("%s lost host-b bot.PermissionMode edit: got %q", n.hostID, b.PermissionMode)
		}
		if b.TimeoutSec != 1200 {
			t.Fatalf("%s lost host-b bot.TimeoutSec edit: got %d", n.hostID, b.TimeoutSec)
		}
		if b.ModelOptions["thinking"] != "high" || b.ModelOptions["effort"] != "high" {
			t.Fatalf("%s lost bot.ModelOptions field merge: got %+v", n.hostID, b.ModelOptions)
		}
		if n.cfg.DefaultModels["claude"] != "opus" || n.cfg.DefaultModels["codex"] != "gpt-5.4" {
			t.Fatalf("%s lost global DefaultModels field merge: got %+v", n.hostID, n.cfg.DefaultModels)
		}
		if n.cfg.SessionContext.AutoCompactThresholdPct != 85 || n.cfg.SessionContext.ShowContextStats == nil || *n.cfg.SessionContext.ShowContextStats != false {
			t.Fatalf("%s lost global SessionContext field merge: got %+v", n.hostID, n.cfg.SessionContext)
		}
		if n.cfg.VoicePrefs.Language != "en" || n.cfg.VoicePrefs.PolishEnabled == nil || *n.cfg.VoicePrefs.PolishEnabled != true {
			t.Fatalf("%s lost global VoicePrefs field merge: got %+v", n.hostID, n.cfg.VoicePrefs)
		}
		if len(n.cfg.MCPAllow) != 2 || len(n.cfg.MCPDeny) != 2 {
			t.Fatalf("%s lost global MCP policy field merge: allow=%v deny=%v", n.hostID, n.cfg.MCPAllow, n.cfg.MCPDeny)
		}
	}
}

func TestPortableFieldLevelMergeHeterogeneousOldNewMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	t0 := "2026-12-31T00:00:00.000000000Z"
	t1 := "2026-12-31T00:01:00.000000000Z"
	t2 := "2026-12-31T00:02:00.000000000Z"

	oldNode := newFieldMergeNode("host-old", makeBasePortableHubConfig(t0), t0, true)
	newNode := newFieldMergeNode("host-new", makeBasePortableHubConfig(t0), t0, false)

	oldNode.cfg.Bots[0].Model = "haiku"
	oldNode.cfg.DefaultModels["claude"] = "haiku"
	oldNode.cfg.DefaultModelsUpdatedAt = t1
	oldNode.recordLocalMutation(t1)

	newNode.cfg.Bots[0].PermissionMode = "auto"
	newNode.cfg.DefaultModels["codex"] = "gpt-5.4"
	newNode.cfg.DefaultModelsUpdatedAt = t2
	newNode.recordLocalMutation(t2)

	for round := 1; round <= 4; round++ {
		resNew := newNode.apply(t, oldNode.export())
		resOld := oldNode.apply(t, newNode.export())
		if round >= 2 && (resNew.Changed || resOld.Changed) {
			t.Fatalf("heterogeneous old<->new round %d did not converge to 0 changes: new=%+v old=%+v", round, resNew, resOld)
		}
	}

	if oldNode.cfg.Bots[0].Model != newNode.cfg.Bots[0].Model ||
		oldNode.cfg.Bots[0].PermissionMode != newNode.cfg.Bots[0].PermissionMode ||
		!maps.Equal(oldNode.cfg.DefaultModels, newNode.cfg.DefaultModels) {
		t.Fatalf("heterogeneous nodes diverged: old=%+v new=%+v", oldNode.cfg.Bots[0], newNode.cfg.Bots[0])
	}
}
