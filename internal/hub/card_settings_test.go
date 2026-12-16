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
	return harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, SupportsNativeSandbox: true}
}
func TestChatCardSettingsDesktopOverrideAndUnblock(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash", "gemini-lite"})
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "slate", Mode: DesktopTaskModeBrowser, Goal: "open example.com"}); !errors.Is(err, ErrDesktopModelNotConfigured) {
		t.Fatalf("expected ErrDesktopModelNotConfigured before settings card, got %v", err)
	}
	msg := tbVal(h.CreateChatCard("slate", ChatCardCreateRequest{Title: "Configure browser submodel", Settings: []state.ChatCardSetting{{Key: "desktop.harness", Value: "agy"}, {Key: "desktop.model", Value: "gemini-flash"}}, WakeOnResolve: boolPtr(false)}))(t, "CreateChatCard settings failed: %v")
	tbFailIf(t, msg.Card == nil || msg.Card.Kind != "settings", "expected auto-defaulted kind=settings, got %+v", msg.Card)
	if len(msg.Card.Settings) != 2 {
		t.Fatalf("expected 2 settings, got %d", len(msg.Card.Settings))
	}
	tbFailIf(t, msg.Card.Settings[0].Control != "harness" || msg.Card.Settings[1].Control != "model" || msg.Card.Settings[1].HarnessKey != "desktop.harness", "unexpected enriched setting metadata: %+v", msg.Card.Settings)
	if len(msg.Card.Actions) != 2 || msg.Card.Actions[0].Kind != "dismiss" || msg.Card.Actions[1].Kind != "apply_settings" {
		t.Fatalf("expected auto default [dismiss, apply_settings] actions, got %+v", msg.Card.Actions)
	}
	res := tbVal(h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply", Values: map[string]any{"desktop.harness": "agy", "desktop.model": "gemini-lite"}}))(t, "RespondChatCard failed: %v")
	tbFailIf(t, res.Message.Card.Status != state.ChatCardStatusConfirmed, "expected confirmed status, got %q", res.Message.Card.Status)
	tbFailIf(t, res.ResultSummary != "agy / gemini-lite", "expected concise summary agy / gemini-lite, got %q", res.ResultSummary)
	tbFailIf(t, res.Message.Card.Settings[1].Applied != "gemini-lite", "expected Applied=gemini-lite, got %v", res.Message.Card.Settings[1].Applied)
	dh, dm := h.DesktopWorkerSnapshot()
	tbFailIf(t, dh != "agy" || dm != "gemini-lite", "expected desktop worker agy/gemini-lite, got %q/%q", dh, dm)
	tbMustf(t, tbDrop1(h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "slate", Mode: DesktopTaskModeBrowser, Goal: "open example.com"})), "expected desktop task unblocked after settings card apply, got %v")
}
func TestChatCardSettingsRejectsSecretsAndUnsupportedKeys(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})
	rejected := []string{"memory.embedding.apiKey", "http.apiToken", "bot.apiKey", "routine.webhookSecret", "node.authKey", "unknown.setting"}
	for _, key := range rejected {
		_, err := h.CreateChatCard("slate", ChatCardCreateRequest{Title: "Bad setting " + key, Settings: []state.ChatCardSetting{{Key: key, Value: "secret-val"}}})
		tbFailIf(t, err == nil, "expected error rejecting secret/unsupported key %q", key)
	}
}
func TestChatCardSettingsAllDomainsAndRetryOnValidationError(t *testing.T) {
	origDetect, origAuth := detectHarnessFunc, detectHarnessAuthFunc
	detectHarnessFunc = func(kind string) (bool, string) { return true, "/usr/bin/" + kind }
	detectHarnessAuthFunc = func(ctx context.Context, kind string) (string, string) { return "ready", "" }
	t.Cleanup(func() {
		detectHarnessFunc, detectHarnessAuthFunc = origDetect, origAuth
	})
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})
	h.registry.Register(&cardTestCompactHarness{cardTestFakeHarness: &cardTestFakeHarness{kind: "claude", models: []string{"claude-sonnet-4", "claude-haiku-4"}}})
	var capturedUpdate update.ConfigPatch
	h.SetUpdateConfigHook(func(patch update.ConfigPatch) error {
		capturedUpdate = patch
		return nil
	})
	var remoteNodeID, remoteNodeTier string
	var remoteNodeWeight int
	h.SetRemoteNodePriorityHook(func(nodeID string, tier *string, weight *int) error {
		if remoteNodeID = nodeID; tier != nil {
			remoteNodeTier = *tier
		}
		if weight != nil {
			remoteNodeWeight = *weight
		}
		return nil
	})
	preRotate, preRecent := true, 12
	tbMustf(t, tbDrop1(h.UpdateBot("slate", BotUpdate{AllowedProjects: []string{"proj-alpha"}, SessionContext: &config.SessionContextConfig{AutoRotate: &preRotate, RecentMessages: &preRecent}})), "seed bot update failed: %v")
	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{Title: "Full settings update", Settings: []state.ChatCardSetting{{Key: "defaults.harness", Value: "agy"}, {Key: "defaults.model", Value: "gemini-flash"}, {Key: "defaults.models.agy", Value: "gemini-flash"}, {Key: "defaults.permissionMode", Value: "ask"}, {Key: "bot.harness", Value: "claude"}, {Key: "bot.model", Value: "claude-haiku-4"}, {Key: "bot.permissionMode", Value: "plan"}, {Key: "bot.browserMode", Value: "isolated"}, {Key: "bot.workspaceSandbox", Value: true}, {Key: "bot.privateSessions", Value: true}, {Key: "bot.coordinatorCanApprove", Value: true}, {Key: "bot.description", Value: "Updated via card"}, {Key: "bot.instructions", Value: "Always reply concisely."}, {Key: "bot.avatar", Value: "pebble-3"}, {Key: "bot.color", Value: "#4a90e2"}, {Key: "bot.allowedProjects", Value: []string{}}, {Key: "bot.sessionContext.autoCompactThresholdPct", Value: 75}, {Key: "sessionContext.autoCompactThresholdPct", Value: 80}, {Key: "memory.enabled", Value: true}, {Key: "memory.coexistence", Value: "isolated"}, {Key: "memory.snapshotMaxChars", Value: 12000}, {Key: "memory.dream.enabled", Value: true}, {Key: "memory.dream.dailyAt", Value: "04:30"}, {Key: "memory.dream.model", Value: "gemini-flash"}, {Key: "memory.dream.minNewMessages", Value: 15}, {Key: "memory.embedding.mode", Value: "local"}, {Key: "memory.embedding.localModel", Value: "qwen3-embedding-0.6b"}, {Key: "memory.embedding.idleTimeoutSec", Value: 600}, {Key: "node.priorityTier", Value: "primary"}, {Key: "node.priorityWeight", Value: 250}, {Key: "node.priorityTier", Target: "mac-mini", Value: "on_demand"}, {Key: "node.priorityWeight", Target: "mac-mini", Value: 50}, {Key: "general.sharedUserMd", Value: "Prefer concise replies."}, {Key: "update.autoCheck", Value: false}, {Key: "update.autoFollowPeers", Value: false}, {Key: "update.interval", Value: "6h"}, {Key: "update.channel", Value: "prerelease"}, {Key: "update.proxy", Value: "http://127.0.0.1:7890"}}, WakeOnResolve: boolPtr(false)})
	tbFailIf(t, err != nil, "CreateChatCard all domains failed: %v", err)
	_, failErr := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply", Values: map[string]any{"defaults.model": "nonexistent-model-xyz"}})
	tbFailNowIf(t, failErr == nil, "expected error for unknown model override")
	storedFailed, found, err := h.store.GetMessageByUID(msg.Card.ID)
	if err != nil || !found || storedFailed.Card == nil || storedFailed.Card.Status != state.ChatCardStatusFailed {
		t.Fatalf("expected failed retryable card status in store, got found=%v card=%+v err=%v", found, storedFailed.Card, err)
	}
	okRes, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply"})
	tbFailIf(t, err != nil, "retry RespondChatCard failed: %v", err)
	tbFailIf(t, okRes.Message.Card.Status != state.ChatCardStatusConfirmed, "expected confirmed after retry, got %q", okRes.Message.Card.Status)
	defModel, perHarness := h.DefaultModelsSnapshot()
	tbFailIf(t, defModel != "gemini-flash" || perHarness["agy"] != "gemini-flash", "unexpected defaults models: %q %+v", defModel, perHarness)
	if h.DefaultPermissionMode() != "ask" {
		t.Fatalf("expected defaults.permissionMode=ask, got %q", h.DefaultPermissionMode())
	}
	bot, ok := h.GetBot("slate")
	tbFailNowIf(t, !ok, "expected slate bot")
	tbFailIf(t, bot.Harness != "claude" || bot.Model != "claude-haiku-4" || bot.PermissionMode != "plan" || bot.BrowserMode != "isolated" || !bot.WorkspaceSandbox || !bot.PrivateSessions, "unexpected bot fields: %+v", bot)
	tbFailIf(t, bot.CoordinatorCanApprove == nil || !*bot.CoordinatorCanApprove, "expected bot.CoordinatorCanApprove=true")
	tbFailIf(t, bot.Description != "Updated via card" || bot.Avatar != "pebble-3" || bot.Color != "#4a90e2", "unexpected bot profile fields: desc=%q avatar=%q color=%q", bot.Description, bot.Avatar, bot.Color)
	if detail, err := h.GetBotDetail("slate"); err != nil || !strings.Contains(detail.Instructions, "Always reply concisely.") {
		t.Fatalf("expected updated bot instructions, got err=%v detail=%+v", err, detail)
	}
	if len(bot.AllowedProjects) != 0 {
		t.Fatalf("expected cleared AllowedProjects, got %+v", bot.AllowedProjects)
	}
	tbFailIf(t, bot.SessionContext == nil || bot.SessionContext.AutoCompactThresholdPct != 75, "unexpected bot.SessionContext: %+v", bot.SessionContext)
	tbFailIf(t, bot.SessionContext.RecentMessages == nil || *bot.SessionContext.RecentMessages != 12, "expected existing bot.SessionContext.RecentMessages=12 preserved, got %+v", bot.SessionContext)
	sc := h.SessionContextConfig()
	tbFailIf(t, sc == nil || sc.AutoCompactThresholdPct != 80, "unexpected global sessionContext: %+v", sc)
	memCfg := h.MemoryConfig()
	tbFailIf(t, !memCfg.Enabled || memCfg.Coexistence != "isolated" || memCfg.SnapshotMaxChars != 12000, "unexpected memory config: %+v", memCfg)
	tbFailIf(t, memCfg.Dream.DailyAt != "04:30" || memCfg.Dream.Model != "gemini-flash" || memCfg.Dream.MinNewMessages != 15, "unexpected memory dream config: %+v", memCfg.Dream)
	tbFailIf(t, !memCfg.Embedding.Enabled || memCfg.Embedding.LocalModel != "qwen3-embedding-0.6b" || memCfg.Embedding.IdleTimeoutSec != 600, "unexpected memory embedding config: %+v", memCfg.Embedding)
	nodeSnap := h.NodeSettings()
	tbFailIf(t, nodeSnap.PriorityTier != "primary" || nodeSnap.PriorityWeight != 250, "unexpected node priority: %+v", nodeSnap)
	tbFailIf(t, remoteNodeID != "mac-mini" || remoteNodeTier != "on_demand" || remoteNodeWeight != 50, "unexpected remote node priority hook call: id=%q tier=%q weight=%d", remoteNodeID, remoteNodeTier, remoteNodeWeight)
	if strings.TrimSpace(h.SharedUserMD()) != "Prefer concise replies." {
		t.Fatalf("unexpected sharedUserMd: %q", h.SharedUserMD())
	}
	tbFailIf(t, capturedUpdate.AutoCheck == nil || *capturedUpdate.AutoCheck != false || capturedUpdate.AutoFollowPeers == nil || *capturedUpdate.AutoFollowPeers != false || capturedUpdate.Interval == nil || *capturedUpdate.Interval != "6h" || capturedUpdate.Channel == nil || *capturedUpdate.Channel != "prerelease" || capturedUpdate.Proxy == nil || *capturedUpdate.Proxy != "http://127.0.0.1:7890", "unexpected update patch forwarded to hook: %+v", capturedUpdate)
}
func TestCardSettingCatalogSyncAndRunningSendMode(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-flash"})
	for _, rawKey := range protocol.CardSettingKeys() {
		key := strings.ReplaceAll(rawKey, "<harness>", "agy")
		if _, err := h.resolveCardSettingSpec(key); err != nil {
			t.Fatalf("protocol.CardSettingKeys() contains unsupported key %q: %v", rawKey, err)
		}
	}
	msg := tbVal(h.CreateChatCard("slate", ChatCardCreateRequest{Title: "Running send mode", Settings: []state.ChatCardSetting{{Key: "defaults.runningSendMode", Value: config.RunningSendModeQueue}}}))(t, "CreateChatCard(defaults.runningSendMode): %v")
	res := tbVal(h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply"}))(t, "RespondChatCard(defaults.runningSendMode): %v")
	tbFailIf(t, res.Message.Card == nil || res.Message.Card.Status != state.ChatCardStatusConfirmed, "expected confirmed card, got %+v", res.Message.Card)
	if got := h.DefaultRunningSendMode(); got != config.RunningSendModeQueue {
		t.Fatalf("DefaultRunningSendMode = %q, want %q", got, config.RunningSendModeQueue)
	}
}
func TestCardSettingAvatarShuffleGeneratesStone(t *testing.T) {
	h := &Hub{}
	spec, err := h.resolveCardSettingSpec("bot.avatar")
	tbMust(t, err)
	got, err := h.coerceAndValidateSettingValue("bot.avatar", spec, "Shuffle")
	tbMust(t, err)
	av, _ := got.(string)
	if norm, err := config.NormalizeBotAvatar(av); err != nil || norm != av || !strings.HasPrefix(av, "pebble:") {
		t.Fatalf("shuffle produced %q (%q, %v)", av, norm, err)
	}
	if got, err := h.coerceAndValidateSettingValue("bot.avatar", spec, "pebble:K3F9A2QZ"); err != nil || got != "pebble:k3f9a2qz" {
		t.Fatalf("generated avatar = %v, %v", got, err)
	}
}

func TestCardSettingsPreExpiryWarmCompact(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-flash"})
	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Title: "Pre-expiry warm compact settings",
		Settings: []state.ChatCardSetting{
			{Key: "sessionContext.preExpiryWarmCompact", Value: false},
			{Key: "bot.sessionContext.preExpiryWarmCompact", Value: true},
		},
		WakeOnResolve: boolPtr(false),
	})
	tbFailIf(t, err != nil, "CreateChatCard preExpiryWarmCompact failed: %v", err)
	res, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply"})
	tbFailIf(t, err != nil || res.Message.Card.Status != state.ChatCardStatusConfirmed, "RespondChatCard failed: err=%v card=%+v", err, res.Message.Card)
	sc := h.SessionContextConfig()
	tbFailIf(t, sc == nil || sc.IsPreExpiryWarmCompact(), "expected global preExpiryWarmCompact=false, got %+v", sc)
	bot, ok := h.GetBot("slate")
	tbFailIf(t, !ok || bot.SessionContext == nil || !bot.SessionContext.IsPreExpiryWarmCompact(), "expected bot.SessionContext.preExpiryWarmCompact=true, got %+v", bot.SessionContext)
}
