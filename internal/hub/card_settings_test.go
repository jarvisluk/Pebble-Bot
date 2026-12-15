package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"context"
	"errors"
	"strings"
	"testing"
)

type cardTestCompactHarness struct {
	*cardTestFakeHarness
}

func (c *cardTestCompactHarness) SupportsCompact() bool { return true }

func (c *cardTestCompactHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{
		Modes:                 []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan},
		SupportsNativeSandbox: true,
	}
}

func TestChatCardSettingsDesktopOverrideAndUnblock(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash", "gemini-lite"})

	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID: "slate",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "open example.com",
	}); !errors.Is(err, ErrDesktopModelNotConfigured) {
		t.Fatalf("expected ErrDesktopModelNotConfigured before settings card, got %v", err)
	}

	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Title: "Configure browser submodel",
		Settings: []state.ChatCardSetting{
			{Key: "desktop.harness", Value: "agy"},
			{Key: "desktop.model", Value: "gemini-flash"},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("CreateChatCard settings failed: %v", err)
	}
	if msg.Card == nil || msg.Card.Kind != "settings" {
		t.Fatalf("expected auto-defaulted kind=settings, got %+v", msg.Card)
	}
	if len(msg.Card.Settings) != 2 {
		t.Fatalf("expected 2 settings, got %d", len(msg.Card.Settings))
	}
	if msg.Card.Settings[0].Control != "harness" || msg.Card.Settings[1].Control != "model" || msg.Card.Settings[1].HarnessKey != "desktop.harness" {
		t.Fatalf("unexpected enriched setting metadata: %+v", msg.Card.Settings)
	}
	if len(msg.Card.Actions) != 2 || msg.Card.Actions[0].Kind != "dismiss" || msg.Card.Actions[1].Kind != "apply_settings" {
		t.Fatalf("expected auto default [dismiss, apply_settings] actions, got %+v", msg.Card.Actions)
	}

	res, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID: "apply",
		Values: map[string]any{
			"desktop.harness": "agy",
			"desktop.model":   "gemini-lite",
		},
	})
	if err != nil {
		t.Fatalf("RespondChatCard failed: %v", err)
	}
	if res.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected confirmed status, got %q", res.Message.Card.Status)
	}
	if res.ResultSummary != "agy / gemini-lite" {
		t.Fatalf("expected concise summary agy / gemini-lite, got %q", res.ResultSummary)
	}
	if res.Message.Card.Settings[1].Applied != "gemini-lite" {
		t.Fatalf("expected Applied=gemini-lite, got %v", res.Message.Card.Settings[1].Applied)
	}

	dh, dm := h.DesktopWorkerSnapshot()
	if dh != "agy" || dm != "gemini-lite" {
		t.Fatalf("expected desktop worker agy/gemini-lite, got %q/%q", dh, dm)
	}
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID: "slate",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "open example.com",
	}); err != nil {
		t.Fatalf("expected desktop task unblocked after settings card apply, got %v", err)
	}
}

func TestChatCardSettingsRejectsSecretsAndUnsupportedKeys(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})

	rejected := []string{
		"memory.embedding.apiKey",
		"http.apiToken",
		"bot.apiKey",
		"routine.webhookSecret",
		"node.authKey",
		"unknown.setting",
	}
	for _, key := range rejected {
		_, err := h.CreateChatCard("slate", ChatCardCreateRequest{
			Title: "Bad setting " + key,
			Settings: []state.ChatCardSetting{
				{Key: key, Value: "secret-val"},
			},
		})
		if err == nil {
			t.Fatalf("expected error rejecting secret/unsupported key %q", key)
		}
	}
}

func TestChatCardSettingsAllDomainsAndRetryOnValidationError(t *testing.T) {
	origDetect := detectHarnessFunc
	origAuth := detectHarnessAuthFunc
	detectHarnessFunc = func(kind string) (bool, string) { return true, "/usr/bin/" + kind }
	detectHarnessAuthFunc = func(ctx context.Context, kind string) (string, string) { return "ready", "" }
	t.Cleanup(func() {
		detectHarnessFunc = origDetect
		detectHarnessAuthFunc = origAuth
	})

	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})
	h.registry.Register(&cardTestCompactHarness{
		cardTestFakeHarness: &cardTestFakeHarness{
			kind:   "claude",
			models: []string{"claude-sonnet-4", "claude-haiku-4"},
		},
	})

	var capturedUpdate update.ConfigPatch
	h.SetUpdateConfigHook(func(patch update.ConfigPatch) error {
		capturedUpdate = patch
		return nil
	})
	var remoteNodeID string
	var remoteNodeTier string
	var remoteNodeWeight int
	h.SetRemoteNodePriorityHook(func(nodeID string, tier *string, weight *int) error {
		remoteNodeID = nodeID
		if tier != nil {
			remoteNodeTier = *tier
		}
		if weight != nil {
			remoteNodeWeight = *weight
		}
		return nil
	})

	preRotate := true
	preRecent := 12
	if _, err := h.UpdateBot("slate", BotUpdate{
		AllowedProjects: []string{"proj-alpha"},
		SessionContext: &config.SessionContextConfig{
			AutoRotate:     &preRotate,
			RecentMessages: &preRecent,
		},
	}); err != nil {
		t.Fatalf("seed bot update failed: %v", err)
	}

	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Title: "Full settings update",
		Settings: []state.ChatCardSetting{
			{Key: "defaults.harness", Value: "agy"},
			{Key: "defaults.model", Value: "gemini-flash"},
			{Key: "defaults.models.agy", Value: "gemini-flash"},
			{Key: "defaults.permissionMode", Value: "ask"},
			{Key: "bot.harness", Value: "claude"},
			{Key: "bot.model", Value: "claude-haiku-4"},
			{Key: "bot.permissionMode", Value: "plan"},
			{Key: "bot.browserMode", Value: "isolated"},
			{Key: "bot.workspaceSandbox", Value: true},
			{Key: "bot.privateSessions", Value: true},
			{Key: "bot.coordinatorCanApprove", Value: true},
			{Key: "bot.description", Value: "Updated via card"},
			{Key: "bot.instructions", Value: "Always reply concisely."},
			{Key: "bot.avatar", Value: "pebble-3"},
			{Key: "bot.color", Value: "#4a90e2"},
			{Key: "bot.allowedProjects", Value: []string{}},
			{Key: "bot.sessionContext.autoCompact", Value: true},
			{Key: "bot.sessionContext.autoCompactThresholdPct", Value: 75},
			{Key: "sessionContext.autoCompact", Value: true},
			{Key: "sessionContext.autoCompactThresholdPct", Value: 80},
			{Key: "sessionContext.autoCompactHarnesses", Value: []string{"claude"}},
			{Key: "memory.enabled", Value: true},
			{Key: "memory.coexistence", Value: "isolated"},
			{Key: "memory.snapshotMaxChars", Value: 12000},
			{Key: "memory.dream.enabled", Value: true},
			{Key: "memory.dream.dailyAt", Value: "04:30"},
			{Key: "memory.dream.model", Value: "gemini-flash"},
			{Key: "memory.dream.minNewMessages", Value: 15},
			{Key: "memory.embedding.mode", Value: "local"},
			{Key: "memory.embedding.localModel", Value: "qwen3-embedding-0.6b"},
			{Key: "memory.embedding.idleTimeoutSec", Value: 600},
			{Key: "node.priorityTier", Value: "primary"},
			{Key: "node.priorityWeight", Value: 250},
			{Key: "node.priorityTier", Target: "mac-mini", Value: "on_demand"},
			{Key: "node.priorityWeight", Target: "mac-mini", Value: 50},
			{Key: "general.sharedUserMd", Value: "Prefer concise replies."},
			{Key: "update.autoCheck", Value: false},
			{Key: "update.autoFollowPeers", Value: false},
			{Key: "update.interval", Value: "6h"},
			{Key: "update.channel", Value: "prerelease"},
			{Key: "update.proxy", Value: "http://127.0.0.1:7890"},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("CreateChatCard all domains failed: %v", err)
	}

	_, failErr := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID: "apply",
		Values: map[string]any{
			"defaults.model": "nonexistent-model-xyz",
		},
	})
	if failErr == nil {
		t.Fatal("expected error for unknown model override")
	}
	storedFailed, found, err := h.store.GetMessageByUID(msg.Card.ID)
	if err != nil || !found || storedFailed.Card == nil || storedFailed.Card.Status != state.ChatCardStatusFailed {
		t.Fatalf("expected failed retryable card status in store, got found=%v card=%+v err=%v", found, storedFailed.Card, err)
	}

	okRes, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID: "apply",
	})
	if err != nil {
		t.Fatalf("retry RespondChatCard failed: %v", err)
	}
	if okRes.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected confirmed after retry, got %q", okRes.Message.Card.Status)
	}

	defModel, perHarness := h.DefaultModelsSnapshot()
	if defModel != "gemini-flash" || perHarness["agy"] != "gemini-flash" {
		t.Fatalf("unexpected defaults models: %q %+v", defModel, perHarness)
	}
	if h.DefaultPermissionMode() != "ask" {
		t.Fatalf("expected defaults.permissionMode=ask, got %q", h.DefaultPermissionMode())
	}

	bot, ok := h.GetBot("slate")
	if !ok {
		t.Fatal("expected slate bot")
	}
	if bot.Harness != "claude" || bot.Model != "claude-haiku-4" || bot.PermissionMode != "plan" || bot.BrowserMode != "isolated" || !bot.WorkspaceSandbox || !bot.PrivateSessions {
		t.Fatalf("unexpected bot fields: %+v", bot)
	}
	if bot.CoordinatorCanApprove == nil || !*bot.CoordinatorCanApprove {
		t.Fatalf("expected bot.CoordinatorCanApprove=true")
	}
	if bot.Description != "Updated via card" || bot.Avatar != "pebble-3" || bot.Color != "#4a90e2" {
		t.Fatalf("unexpected bot profile fields: desc=%q avatar=%q color=%q", bot.Description, bot.Avatar, bot.Color)
	}
	if detail, err := h.GetBotDetail("slate"); err != nil || !strings.Contains(detail.Instructions, "Always reply concisely.") {
		t.Fatalf("expected updated bot instructions, got err=%v detail=%+v", err, detail)
	}
	if len(bot.AllowedProjects) != 0 {
		t.Fatalf("expected cleared AllowedProjects, got %+v", bot.AllowedProjects)
	}
	if bot.SessionContext == nil || bot.SessionContext.AutoCompact == nil || !*bot.SessionContext.AutoCompact || bot.SessionContext.AutoCompactThresholdPct != 75 {
		t.Fatalf("unexpected bot.SessionContext: %+v", bot.SessionContext)
	}
	if bot.SessionContext.RecentMessages == nil || *bot.SessionContext.RecentMessages != 12 {
		t.Fatalf("expected existing bot.SessionContext.RecentMessages=12 preserved, got %+v", bot.SessionContext)
	}

	sc := h.SessionContextConfig()
	if sc == nil || sc.AutoCompact == nil || !*sc.AutoCompact || sc.AutoCompactThresholdPct != 80 || len(sc.AutoCompactHarnesses) != 1 || sc.AutoCompactHarnesses[0] != "claude" {
		t.Fatalf("unexpected global sessionContext: %+v", sc)
	}

	memCfg := h.MemoryConfig()
	if !memCfg.Enabled || memCfg.Coexistence != "isolated" || memCfg.SnapshotMaxChars != 12000 {
		t.Fatalf("unexpected memory config: %+v", memCfg)
	}
	if memCfg.Dream.DailyAt != "04:30" || memCfg.Dream.Model != "gemini-flash" || memCfg.Dream.MinNewMessages != 15 {
		t.Fatalf("unexpected memory dream config: %+v", memCfg.Dream)
	}
	if !memCfg.Embedding.Enabled || memCfg.Embedding.LocalModel != "qwen3-embedding-0.6b" || memCfg.Embedding.IdleTimeoutSec != 600 {
		t.Fatalf("unexpected memory embedding config: %+v", memCfg.Embedding)
	}

	nodeSnap := h.NodeSettings()
	if nodeSnap.PriorityTier != "primary" || nodeSnap.PriorityWeight != 250 {
		t.Fatalf("unexpected node priority: %+v", nodeSnap)
	}
	if remoteNodeID != "mac-mini" || remoteNodeTier != "on_demand" || remoteNodeWeight != 50 {
		t.Fatalf("unexpected remote node priority hook call: id=%q tier=%q weight=%d", remoteNodeID, remoteNodeTier, remoteNodeWeight)
	}
	if strings.TrimSpace(h.SharedUserMD()) != "Prefer concise replies." {
		t.Fatalf("unexpected sharedUserMd: %q", h.SharedUserMD())
	}

	if capturedUpdate.AutoCheck == nil || *capturedUpdate.AutoCheck != false ||
		capturedUpdate.AutoFollowPeers == nil || *capturedUpdate.AutoFollowPeers != false ||
		capturedUpdate.Interval == nil || *capturedUpdate.Interval != "6h" ||
		capturedUpdate.Channel == nil || *capturedUpdate.Channel != "prerelease" ||
		capturedUpdate.Proxy == nil || *capturedUpdate.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("unexpected update patch forwarded to hook: %+v", capturedUpdate)
	}
}

func TestCardSettingCatalogSyncAndRunningSendMode(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-flash"})

	for _, rawKey := range protocol.CardSettingKeys() {
		key := strings.ReplaceAll(rawKey, "<harness>", "agy")
		if _, err := h.resolveCardSettingSpec(key); err != nil {
			t.Fatalf("protocol.CardSettingKeys() contains unsupported key %q: %v", rawKey, err)
		}
	}

	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Title: "Running send mode",
		Settings: []state.ChatCardSetting{
			{Key: "defaults.runningSendMode", Value: config.RunningSendModeQueue},
		},
	})
	if err != nil {
		t.Fatalf("CreateChatCard(defaults.runningSendMode): %v", err)
	}
	res, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID: "apply",
	})
	if err != nil {
		t.Fatalf("RespondChatCard(defaults.runningSendMode): %v", err)
	}
	if res.Message.Card == nil || res.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected confirmed card, got %+v", res.Message.Card)
	}
	if got := h.DefaultRunningSendMode(); got != config.RunningSendModeQueue {
		t.Fatalf("DefaultRunningSendMode = %q, want %q", got, config.RunningSendModeQueue)
	}
}

func TestCardSettingAvatarShuffleGeneratesStone(t *testing.T) {
	h := &Hub{}
	spec, err := h.resolveCardSettingSpec("bot.avatar")
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.coerceAndValidateSettingValue("bot.avatar", spec, "Shuffle")
	if err != nil {
		t.Fatal(err)
	}
	av, _ := got.(string)
	if norm, err := config.NormalizeBotAvatar(av); err != nil || norm != av || !strings.HasPrefix(av, "pebble:") {
		t.Fatalf("shuffle produced %q (%q, %v)", av, norm, err)
	}
	if got, err := h.coerceAndValidateSettingValue("bot.avatar", spec, "pebble:K3F9A2QZ"); err != nil || got != "pebble:k3f9a2qz" {
		t.Fatalf("generated avatar = %v, %v", got, err)
	}
}
