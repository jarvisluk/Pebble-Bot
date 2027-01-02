package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type cardSettingSpec struct {
	control, labelKey, harnessKey, harness string
	allowEmpty                             bool
	min, max                               *int
	unit                                   string
	choices                                []state.ChatCardChoice
	isBotScoped, isNodeScoped              bool
}

func intPtr(v int) *int { return &v }

var (
	permModeChoices              = []state.ChatCardChoice{{Value: config.PermissionModeAuto, LabelKey: "permMode_auto"}, {Value: config.PermissionModeAsk, LabelKey: "permMode_ask"}, {Value: config.PermissionModePlan, LabelKey: "permMode_plan"}}
	runningSendModeChoices       = []state.ChatCardChoice{{Value: config.RunningSendModeSteer, LabelKey: "runningSendModeSteer"}, {Value: config.RunningSendModeQueue, LabelKey: "runningSendModeQueue"}}
	browserModeChoices           = []state.ChatCardChoice{{Value: "auto", LabelKey: "browserModeAuto"}, {Value: "isolated", LabelKey: "browserModeIsolated"}, {Value: "attach", LabelKey: "browserModeAttach"}}
	botAvatarChoices             = []state.ChatCardChoice{{Value: "blob", LabelKey: "avBlob"}, {Value: "shuffle", LabelKey: "avShuffle"}}
	memoryCoexistenceChoices     = []state.ChatCardChoice{{Value: config.MemoryCoexistenceAuto, LabelKey: "cardSettingMemoryCoexistenceAuto"}, {Value: config.MemoryCoexistenceIsolated, LabelKey: "cardSettingMemoryCoexistenceIsolated"}}
	memoryEmbedModeChoices       = []state.ChatCardChoice{{Value: "off", LabelKey: "memEmbedModeOff"}, {Value: config.MemoryEmbedProviderLocal, LabelKey: "memEmbedModeLocal"}, {Value: config.MemoryEmbedProviderCustom, LabelKey: "memEmbedModeCustom"}}
	memoryEmbedProviderChoices   = []state.ChatCardChoice{{Value: config.MemoryEmbedProviderLocal, LabelKey: "memEmbedModeLocal"}, {Value: config.MemoryEmbedProviderCustom, LabelKey: "memEmbedModeCustom"}}
	memoryEmbedLocalModelChoices = []state.ChatCardChoice{{Value: "embeddinggemma-300m", Label: "EmbeddingGemma 300M (Q8_0)"}, {Value: "qwen3-embedding-0.6b", Label: "Qwen3-Embedding 0.6B (Q8_0)"}}
	nodePriorityTierChoices      = []state.ChatCardChoice{{Value: protocol.PeerPriorityPrimary, LabelKey: "nodePriorityPrimary"}, {Value: protocol.PeerPriorityStandard, LabelKey: "nodePriorityStandard"}, {Value: protocol.PeerPriorityOnDemand, LabelKey: "nodePriorityOnDemand"}, {Value: protocol.PeerPriorityClientOnly, LabelKey: "nodePriorityClientOnly"}}
	nodeMaxPermModeChoices       = []state.ChatCardChoice{{Value: "", LabelKey: "cardSettingFollowDefault"}, {Value: config.PermissionModeAuto, LabelKey: "permMode_auto"}, {Value: config.PermissionModeAsk, LabelKey: "permMode_ask"}, {Value: config.PermissionModePlan, LabelKey: "permMode_plan"}}
	updateIntervalChoices        = []state.ChatCardChoice{{Value: "30m", LabelKey: "updateInterval_30m"}, {Value: "1h", LabelKey: "updateInterval_1h"}, {Value: "6h", LabelKey: "updateInterval_6h"}, {Value: "24h", LabelKey: "updateInterval_24h"}}
	updateChannelChoices         = []state.ChatCardChoice{{Value: update.ChannelStable, LabelKey: "updateChannel_stable"}, {Value: update.ChannelPrerelease, LabelKey: "updateChannel_prerelease"}}
	bgModelProviderChoices       = []state.ChatCardChoice{{Value: config.BackgroundModelProviderHarness, LabelKey: "bgModelProviderHarness"}, {Value: config.BackgroundModelProviderOpenAI, LabelKey: "bgModelProviderOpenAI"}}
	voiceLanguageChoices         = []state.ChatCardChoice{{Value: "auto", LabelKey: "voiceLangAuto"}, {Value: "zh", LabelKey: "voiceLangZh"}, {Value: "en", LabelKey: "voiceLangEn"}}
	voiceASRProviderChoices      = []state.ChatCardChoice{{Value: config.VoiceASRProviderLocal, LabelKey: "voiceAsrProviderLocal"}, {Value: config.VoiceASRProviderCustom, LabelKey: "voiceAsrProviderCustom"}}
	voiceASRLocalModelChoices    = []state.ChatCardChoice{{Value: "whisper-large-v3-turbo-q5", Label: "Whisper Large v3 Turbo (Q5_0)"}, {Value: "whisper-medium-q5", Label: "Whisper Medium (Q5_0)"}, {Value: "whisper-small-q5", Label: "Whisper Small (Q5_0)"}}
	compactionModeChoices        = []state.ChatCardChoice{{Value: config.CompactionModeAuto, LabelKey: "compactionModeAuto"}, {Value: config.CompactionModePebbleRollover, LabelKey: "compactionModePebbleRollover"}, {Value: config.CompactionModeNative, LabelKey: "compactionModeNative"}}
)

func sessionContextFieldSpec(field string, botScoped bool) (cardSettingSpec, bool) {
	switch field {
	case "autoRotate":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingAutoRotate", isBotScoped: botScoped}, true
	case "showContextStats":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingShowContextStats", isBotScoped: botScoped}, true
	case "recentMessages":
		return cardSettingSpec{control: "int", labelKey: "cardSettingRecentMessages", min: intPtr(0), max: intPtr(config.MaxSessionRecentMessages), isBotScoped: botScoped}, true
	case "minRotateTokens":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMinRotateTokens", min: intPtr(0), max: intPtr(config.MaxSessionMinRotateTokens), isBotScoped: botScoped}, true
	case "seedMaxChars":
		return cardSettingSpec{control: "int", labelKey: "cardSettingSeedMaxChars", min: intPtr(1000), max: intPtr(config.MaxSessionSeedMaxChars), isBotScoped: botScoped}, true
	case "fallbackTtlSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingFallbackTtlSec", min: intPtr(0), max: intPtr(config.MaxSessionFallbackTTLSec), unit: "s", isBotScoped: botScoped}, true
	case "contextWindowTokens":
		return cardSettingSpec{control: "int", labelKey: "cardSettingContextWindowTokens", min: intPtr(0), max: intPtr(config.MaxSessionContextWindowTokens), isBotScoped: botScoped}, true
	case "autoCompactThresholdPct":
		return cardSettingSpec{control: "int", labelKey: "ctxAutoCompactThresholdLabel", min: intPtr(config.MinSessionAutoCompactThreshold), max: intPtr(config.MaxSessionAutoCompactThreshold), unit: "%", isBotScoped: botScoped}, true
	case "compactionMode":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingCompactionMode", choices: compactionModeChoices, isBotScoped: botScoped}, true
	case "minCompactGrowthTokens":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMinCompactGrowthTokens", min: intPtr(config.MinSessionMinCompactGrowthTokens), max: intPtr(config.MaxSessionMinCompactGrowthTokens), isBotScoped: botScoped}, true
	case "softCompactThresholdPct":
		return cardSettingSpec{control: "int", labelKey: "cardSettingSoftCompactThresholdPct", min: intPtr(config.MinSessionSoftCompactThresholdPct), max: intPtr(config.MaxSessionSoftCompactThresholdPct), unit: "%", isBotScoped: botScoped}, true
	case "idleCompactGraceSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingIdleCompactGraceSec", min: intPtr(0), max: intPtr(config.MaxSessionIdleCompactGraceSec), unit: "s", isBotScoped: botScoped}, true
	default:
		return cardSettingSpec{}, false
	}
}
func (h *Hub) resolveCardSettingSpec(key string) (cardSettingSpec, error) {
	if key = strings.TrimSpace(key); key == "" {
		return cardSettingSpec{}, fmt.Errorf("setting key is required")
	}
	if strings.HasPrefix(key, "defaults.models.") {
		hKey := strings.TrimSpace(strings.TrimPrefix(key, "defaults.models."))
		if hKey == "" {
			return cardSettingSpec{}, fmt.Errorf("defaults.models harness key cannot be empty")
		}
		if err := h.ValidateHarnessKey(hKey); err != nil {
			return cardSettingSpec{}, err
		}
		return cardSettingSpec{control: "model", labelKey: "defaultModel", harness: hKey, allowEmpty: true}, nil
	}
	if strings.HasPrefix(key, "sessionContext.") {
		field := strings.TrimPrefix(key, "sessionContext.")
		if spec, ok := sessionContextFieldSpec(field, false); ok {
			return spec, nil
		}
		return cardSettingSpec{}, fmt.Errorf("unsupported setting key %q", key)
	}
	if strings.HasPrefix(key, "bot.sessionContext.") {
		field := strings.TrimPrefix(key, "bot.sessionContext.")
		if spec, ok := sessionContextFieldSpec(field, true); ok {
			return spec, nil
		}
		return cardSettingSpec{}, fmt.Errorf("unsupported setting key %q", key)
	}
	switch key {
	case "desktop.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingDesktopHarness", allowEmpty: true}, nil
	case "desktop.model":
		return cardSettingSpec{control: "model", labelKey: "cardSettingDesktopModel", harnessKey: "desktop.harness", allowEmpty: true}, nil
	case "subagent.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingSubagentHarness", allowEmpty: true}, nil
	case "subagent.model":
		return cardSettingSpec{control: "model", labelKey: "cardSettingSubagentModel", harnessKey: "subagent.harness", allowEmpty: true}, nil
	case "defaults.harness":
		return cardSettingSpec{control: "harness", labelKey: "defaultHarness", allowEmpty: false}, nil
	case "defaults.model":
		return cardSettingSpec{control: "model", labelKey: "defaultModel", harnessKey: "defaults.harness", allowEmpty: true}, nil
	case "defaults.permissionMode":
		return cardSettingSpec{control: "enum", labelKey: "permDefaultMode", choices: permModeChoices}, nil
	case "defaults.runningSendMode":
		return cardSettingSpec{control: "enum", labelKey: "runningSendModeLabel", choices: runningSendModeChoices}, nil
	case "defaults.coordinatorCanApprove":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingCoordinatorCanApprove"}, nil
	case "defaults.composerPredictionsEnabled":
		return cardSettingSpec{control: "bool", labelKey: "composerPredictionsLabel"}, nil
	case "defaults.timezone":
		return cardSettingSpec{control: "text", labelKey: "cardSettingDefaultTimezone", allowEmpty: true}, nil
	case "defaults.strictHarnessIsolation":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingStrictHarnessIsolation"}, nil
	case "defaults.primaryBotId":
		return cardSettingSpec{control: "text", labelKey: "cardSettingPrimaryBotId"}, nil
	case "backgroundModel.provider":
		return cardSettingSpec{control: "enum", labelKey: "bgModelProvider", choices: bgModelProviderChoices}, nil
	case "backgroundModel.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingBgModelHarness", allowEmpty: true}, nil
	case "backgroundModel.model":
		return cardSettingSpec{control: "model", labelKey: "bgModelModel", harnessKey: "backgroundModel.harness", allowEmpty: true}, nil
	case "backgroundModel.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "bgModelBaseUrl", allowEmpty: true}, nil
	case "voicePolishModel.provider":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingVoicePolishProvider", choices: bgModelProviderChoices}, nil
	case "voicePolishModel.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingVoicePolishHarness", allowEmpty: true}, nil
	case "voicePolishModel.model":
		return cardSettingSpec{control: "model", labelKey: "cardSettingVoicePolishModel", harnessKey: "voicePolishModel.harness", allowEmpty: true}, nil
	case "voicePolishModel.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingVoicePolishBaseUrl", allowEmpty: true}, nil
	case "voice.language":
		return cardSettingSpec{control: "enum", labelKey: "voiceLanguageLabel", choices: voiceLanguageChoices}, nil
	case "voice.polishEnabled":
		return cardSettingSpec{control: "bool", labelKey: "voicePolishToggle"}, nil
	case "voice.customVocabulary":
		return cardSettingSpec{control: "textarea", labelKey: "voiceDictionaryTitle", allowEmpty: true}, nil
	case "voice.asr.provider":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingVoiceAsrProvider", choices: voiceASRProviderChoices}, nil
	case "voice.asr.localModel":
		return cardSettingSpec{control: "enum", labelKey: "voiceLocalAsrModelLabel", choices: voiceASRLocalModelChoices}, nil
	case "voice.asr.preferredHost":
		return cardSettingSpec{control: "text", labelKey: "modelHostRunLocationLabel", allowEmpty: true}, nil
	case "voice.asr.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "voiceAsrBaseUrl", allowEmpty: true}, nil
	case "voice.asr.model":
		return cardSettingSpec{control: "text", labelKey: "voiceAsrModel", allowEmpty: true}, nil
	case "bot.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingBotHarness", allowEmpty: true, isBotScoped: true}, nil
	case "bot.model":
		return cardSettingSpec{control: "model", labelKey: "cardSettingBotModel", harnessKey: "bot.harness", allowEmpty: true, isBotScoped: true}, nil
	case "bot.subagentHarness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingBotSubagentHarness", allowEmpty: true, isBotScoped: true}, nil
	case "bot.subagentModel":
		return cardSettingSpec{control: "model", labelKey: "cardSettingBotSubagentModel", harnessKey: "bot.subagentHarness", allowEmpty: true, isBotScoped: true}, nil
	case "bot.permissionMode":
		return cardSettingSpec{control: "enum", labelKey: "permMode", harnessKey: "bot.harness", choices: permModeChoices, allowEmpty: true, isBotScoped: true}, nil
	case "bot.browserMode":
		return cardSettingSpec{control: "enum", labelKey: "botBrowserMode", choices: browserModeChoices, isBotScoped: true}, nil
	case "bot.desktopTarget":
		return cardSettingSpec{control: "desktop_target", labelKey: "botDesktopTarget", allowEmpty: true, isBotScoped: true}, nil
	case "bot.projectTarget":
		return cardSettingSpec{control: "project_target", labelKey: "botProjectTarget", allowEmpty: true, isBotScoped: true}, nil
	case "bot.workspaceSandbox":
		return cardSettingSpec{control: "bool", labelKey: "botWorkspaceSandbox", harnessKey: "bot.harness", isBotScoped: true}, nil
	case "bot.privateSessions":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPrivateSessions", isBotScoped: true}, nil
	case "bot.coordinatorCanApprove":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingCoordinatorCanApprove", isBotScoped: true}, nil
	case "bot.name":
		return cardSettingSpec{control: "text", labelKey: "cardSettingBotName", isBotScoped: true}, nil
	case "bot.tag":
		return cardSettingSpec{control: "text", labelKey: "botTag", allowEmpty: true, isBotScoped: true}, nil
	case "bot.description":
		return cardSettingSpec{control: "text", labelKey: "cardSettingBotDescription", allowEmpty: true, isBotScoped: true}, nil
	case "bot.instructions":
		return cardSettingSpec{control: "textarea", labelKey: "cardSettingBotInstructions", allowEmpty: true, isBotScoped: true}, nil
	case "bot.avatar":
		return cardSettingSpec{control: "enum", labelKey: "avatarShape", choices: botAvatarChoices, isBotScoped: true}, nil
	case "bot.color":
		return cardSettingSpec{control: "text", labelKey: "cardSettingBotColor", allowEmpty: true, isBotScoped: true}, nil
	case "bot.allowedProjects":
		return cardSettingSpec{control: "projects", labelKey: "botAllowedProjects", isBotScoped: true}, nil
	case "memory.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingMemoryEnabled"}, nil
	case "memory.coexistence":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingMemoryCoexistence", choices: memoryCoexistenceChoices}, nil
	case "memory.snapshotMaxChars":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMemorySnapshotMaxChars", min: intPtr(1000), max: intPtr(100000)}, nil
	case "memory.disableClaudeAutoMemory":
		return cardSettingSpec{control: "bool", labelKey: "memDisableClaudeAuto"}, nil
	case "memory.dream.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingMemoryDreamEnabled"}, nil
	case "memory.dream.dailyAt":
		return cardSettingSpec{control: "time", labelKey: "memDreamDailyAt"}, nil
	case "memory.dream.model":
		return cardSettingSpec{control: "model", labelKey: "memDreamModel", allowEmpty: true}, nil
	case "memory.dream.minNewMessages":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMemoryDreamMinMessages", min: intPtr(1), max: intPtr(500)}, nil
	case "memory.embedding.mode":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingMemoryEmbedMode", choices: memoryEmbedModeChoices}, nil
	case "memory.embedding.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingMemoryEmbedEnabled"}, nil
	case "memory.embedding.provider":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingMemoryEmbedProvider", choices: memoryEmbedProviderChoices}, nil
	case "memory.embedding.localModel":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingMemoryEmbedLocalModel", choices: memoryEmbedLocalModelChoices}, nil
	case "memory.embedding.preferredHost":
		return cardSettingSpec{control: "text", labelKey: "modelHostRunLocationLabel", allowEmpty: true}, nil
	case "memory.embedding.idleTimeoutSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMemoryEmbedIdleSec", min: intPtr(0), max: intPtr(config.MaxMemoryEmbedIdleSec), unit: "s", isNodeScoped: true}, nil
	case "memory.embedding.mirrorUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedMirrorUrl", allowEmpty: true, isNodeScoped: true}, nil
	case "memory.embedding.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedBaseUrl", allowEmpty: true}, nil
	case "memory.embedding.model":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedModel", allowEmpty: true}, nil
	case "push.categories.bot":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPushCatBot"}, nil
	case "push.categories.approvalsAndTakeover":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPushCatApprovals"}, nil
	case "push.categories.projectSync":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPushCatProjectSync"}, nil
	case "push.categories.quota":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPushCatQuota"}, nil
	case "push.categories.systemAndMesh":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPushCatSystem"}, nil
	case "quotaAlerts.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingQuotaAlertsEnabled"}, nil
	case "quotaAlerts.warnPercent":
		return cardSettingSpec{control: "int", labelKey: "cardSettingQuotaAlertsWarnPct", min: intPtr(1), max: intPtr(100), unit: "%"}, nil
	case "quotaAlerts.criticalPercent":
		return cardSettingSpec{control: "int", labelKey: "cardSettingQuotaAlertsCriticalPct", min: intPtr(1), max: intPtr(100), unit: "%"}, nil
	case "quotaAlerts.dailyCap":
		return cardSettingSpec{control: "int", labelKey: "cardSettingQuotaAlertsDailyCap", min: intPtr(0), max: intPtr(1000)}, nil
	case "quotaAlerts.quietHoursEnabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingQuotaAlertsQuietEnabled"}, nil
	case "quotaAlerts.quietHoursStart":
		return cardSettingSpec{control: "time", labelKey: "cardSettingQuotaAlertsQuietStart"}, nil
	case "quotaAlerts.quietHoursEnd":
		return cardSettingSpec{control: "time", labelKey: "cardSettingQuotaAlertsQuietEnd"}, nil
	case "node.name":
		return cardSettingSpec{control: "text", labelKey: "cardSettingNodeName", isNodeScoped: true}, nil
	case "node.priorityTier":
		return cardSettingSpec{control: "enum", labelKey: "nodePriorityLabel", choices: nodePriorityTierChoices, isNodeScoped: true}, nil
	case "node.priorityWeight":
		return cardSettingSpec{control: "int", labelKey: "cardSettingNodePriorityWeight", min: intPtr(1), max: intPtr(1000), isNodeScoped: true}, nil
	case "node.maxPermissionMode":
		return cardSettingSpec{control: "enum", labelKey: "cardSettingNodeMaxPermMode", choices: nodeMaxPermModeChoices, allowEmpty: true, isNodeScoped: true}, nil
	case "node.permissions":
		return cardSettingSpec{control: "permissions", labelKey: "cardSettingNodePermissions", isNodeScoped: true}, nil
	case "desktop.allowPeerView":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingDesktopAllowPeerView", isNodeScoped: true}, nil
	case "desktop.allowPeerControl":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingDesktopAllowPeerControl", isNodeScoped: true}, nil
	case "intranet.allowPeerAccess":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingIntranetAllowPeerAccess", isNodeScoped: true}, nil
	case "host.localAsr.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingHostLocalAsrEnabled", isNodeScoped: true}, nil
	case "host.localAsr.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingHostLocalAsrBaseUrl", allowEmpty: true, isNodeScoped: true}, nil
	case "host.localAsr.model":
		return cardSettingSpec{control: "text", labelKey: "cardSettingHostLocalAsrModel", allowEmpty: true, isNodeScoped: true}, nil
	case "host.localAsr.idleTimeoutSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingHostLocalAsrIdleSec", min: intPtr(0), max: intPtr(config.MaxVoiceASRIdleSec), unit: "s", isNodeScoped: true}, nil
	case "host.localAsr.mirrorUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingHostLocalAsrMirrorUrl", allowEmpty: true, isNodeScoped: true}, nil
	case "host.localEmbed.enabled":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingHostLocalEmbedEnabled", isNodeScoped: true}, nil
	case "host.localEmbed.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingHostLocalEmbedBaseUrl", allowEmpty: true, isNodeScoped: true}, nil
	case "host.localEmbed.model":
		return cardSettingSpec{control: "text", labelKey: "cardSettingHostLocalEmbedModel", allowEmpty: true, isNodeScoped: true}, nil
	case "host.localEmbed.idleTimeoutSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMemoryEmbedIdleSec", min: intPtr(0), max: intPtr(config.MaxMemoryEmbedIdleSec), unit: "s", isNodeScoped: true}, nil
	case "host.localEmbed.mirrorUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedMirrorUrl", allowEmpty: true, isNodeScoped: true}, nil
	case "general.sharedUserMd":
		return cardSettingSpec{control: "textarea", labelKey: "cardSettingSharedUserMd", allowEmpty: true}, nil
	case "update.autoCheck":
		return cardSettingSpec{control: "bool", labelKey: "updateAutoCheck", isNodeScoped: true}, nil
	case "update.autoApply":
		return cardSettingSpec{control: "bool", labelKey: "updateAutoApply", isNodeScoped: true}, nil
	case "update.autoFollowPeers":
		return cardSettingSpec{control: "bool", labelKey: "updateAutoFollowPeers", isNodeScoped: true}, nil
	case "update.interval":
		return cardSettingSpec{control: "enum", labelKey: "updateInterval", choices: updateIntervalChoices, isNodeScoped: true}, nil
	case "update.channel":
		return cardSettingSpec{control: "enum", labelKey: "updateChannel", choices: updateChannelChoices, isNodeScoped: true}, nil
	case "update.proxy":
		return cardSettingSpec{control: "text", labelKey: "cardSettingUpdateProxy", allowEmpty: true, isNodeScoped: true}, nil
	default:
		return cardSettingSpec{}, fmt.Errorf("unsupported setting key %q", key)
	}
}
func cardSettingSlotKey(item state.ChatCardSetting) string {
	t, k := strings.TrimSpace(item.Target), strings.TrimSpace(item.Key)
	if t == "" {
		return k
	}
	return t + "::" + k
}
func coerceCardBool(raw any) (bool, error) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		if s == "true" || s == "1" || s == "yes" || s == "on" {
			return true, nil
		}
		if s == "false" || s == "0" || s == "no" || s == "off" {
			return false, nil
		}
		return false, fmt.Errorf("expected boolean, got %q", v)
	default:
		return false, fmt.Errorf("expected boolean")
	}
}
func coerceCardInt(raw any) (int, error) {
	switch v := raw.(type) {
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case float64:
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("expected integer, got %v", v)
		}
		return int(v), nil
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, err
		}
		return int(i), nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, fmt.Errorf("expected integer")
		}
		i, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("expected integer, got %q", v)
		}
		return i, nil
	default:
		return 0, fmt.Errorf("expected integer")
	}
}
func coerceCardString(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v), nil
	default:
		return "", fmt.Errorf("expected string")
	}
}
func coerceCardStringSlice(raw any) ([]string, error) {
	if raw == nil {
		return []string{}, nil
	}
	switch v := raw.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if t := strings.TrimSpace(item); t != "" {
				out = append(out, t)
			}
		}
		return out, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected string array")
			}
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected string array")
	}
}
func (h *Hub) coerceAndValidateSettingValue(key string, spec cardSettingSpec, raw any) (any, error) {
	switch spec.control {
	case "bool":
		return coerceCardBool(raw)
	case "int":
		n, err := coerceCardInt(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if spec.min != nil && n < *spec.min {
			return nil, fmt.Errorf("%s must be >= %d", key, *spec.min)
		}
		if spec.max != nil && n > *spec.max {
			return nil, fmt.Errorf("%s must be <= %d", key, *spec.max)
		}
		if strings.HasSuffix(key, ".contextWindowTokens") && n != 0 && n < config.MinSessionContextWindowTokens {
			return nil, fmt.Errorf("%s must be 0 or >= %d", key, config.MinSessionContextWindowTokens)
		}
		return n, nil
	case "harness":
		s, err := coerceCardString(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if s == "" {
			if !spec.allowEmpty {
				return nil, fmt.Errorf("%s cannot be empty", key)
			}
			return "", nil
		}
		if err := h.ValidateHarnessKey(s); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		return s, nil
	case "model":
		s, err := coerceCardString(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if err := config.ValidateModelID(s); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if s == "" && !spec.allowEmpty {
			return nil, fmt.Errorf("%s cannot be empty", key)
		}
		return s, nil
	case "enum":
		s, err := coerceCardString(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if key == "bot.browserMode" && s == "" {
			return "auto", nil
		}
		if s == "" && spec.allowEmpty {
			return "", nil
		}
		if key == "bot.avatar" {
			if strings.EqualFold(strings.TrimSpace(s), "shuffle") {
				return config.RandomBotAvatar(), nil
			}
			norm, err := config.NormalizeBotAvatar(s)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			return norm, nil
		}
		lower := strings.ToLower(s)
		for _, ch := range spec.choices {
			if strings.EqualFold(ch.Value, lower) {
				return ch.Value, nil
			}
		}
		allowed := make([]string, 0, len(spec.choices))
		for _, ch := range spec.choices {
			allowed = append(allowed, ch.Value)
		}
		return nil, fmt.Errorf("%s: invalid value %q (expected %s)", key, s, strings.Join(allowed, ", "))
	case "harnesses":
		list, err := coerceCardStringSlice(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out := make([]string, 0, len(list))
		seen := make(map[string]bool, len(list))
		for _, item := range list {
			norm := strings.ToLower(strings.TrimSpace(item))
			if norm == "" || seen[norm] {
				continue
			}
			if err := h.ValidateHarnessKey(norm); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			seen[norm] = true
			out = append(out, norm)
		}
		return out, nil
	case "projects":
		list, err := coerceCardStringSlice(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		norm, err := config.NormalizeAllowedProjects(list)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if norm == nil {
			return []string{}, nil
		}
		return norm, nil
	case "permissions":
		var list []string
		var err error
		if s, ok := raw.(string); ok {
			for _, part := range strings.Split(s, ",") {
				if t := strings.TrimSpace(part); t != "" {
					list = append(list, t)
				}
			}
		} else {
			list, err = coerceCardStringSlice(raw)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
		}
		return list, nil
	case "textarea":
		if raw == nil {
			return "", nil
		}
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%s: expected string", key)
		}
		return s, nil
	case "time":
		s, err := coerceCardString(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if s == "" {
			return nil, fmt.Errorf("%s is required (HH:MM)", key)
		}
		return s, nil
	default:
		s, err := coerceCardString(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if key == "bot.tag" {
			norm, err := config.NormalizeBotTag(s)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			return norm, nil
		}
		if key == "bot.color" {
			norm, err := config.NormalizeBotColor(s)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			return norm, nil
		}
		if key == "defaults.timezone" {
			norm, err := config.NormalizeTimezone(s)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			return norm, nil
		}
		if key == "voice.asr.baseUrl" && config.IsLoopbackURL(s) {
			return nil, fmt.Errorf("%s: loopback URLs belong to a single host; use host.localAsr.baseUrl with scope=\"host\" and targetHost", key)
		}
		if key == "memory.embedding.baseUrl" && config.IsLoopbackURL(s) {
			return nil, fmt.Errorf("%s: loopback URLs belong to a single host; use host.localEmbed.baseUrl with scope=\"host\" and targetHost", key)
		}
		if s == "" && !spec.allowEmpty {
			return nil, fmt.Errorf("%s cannot be empty", key)
		}
		return s, nil
	}
}
func (h *Hub) normalizeCardSettings(botID string, raw []state.ChatCardSetting) ([]state.ChatCardSetting, error) {
	items, _, _, _, err := h.normalizeCardSettingsWithScope(botID, "", "", raw)
	return items, err
}
func (h *Hub) normalizeCardSettingsWithScope(botID, reqScope, reqTargetHost string, raw []state.ChatCardSetting) ([]state.ChatCardSetting, string, string, string, error) {
	normScope := strings.ToLower(strings.TrimSpace(reqScope))
	switch normScope {
	case "", "global", "host", "bot":
	case "node", "device":
		normScope = "host"
	default:
		return nil, "", "", "", fmt.Errorf("invalid card scope %q (expected global, host, or bot)", reqScope)
	}
	defaultHostID, defaultHostName, defaultHostLocal := "", "", true
	if strings.TrimSpace(reqTargetHost) != "" {
		defaultHostID, defaultHostName, defaultHostLocal = h.resolveCardTargetHost(reqTargetHost)
		if normScope == "" {
			normScope = "host"
		}
	}
	if len(raw) == 0 {
		if normScope == "host" {
			if defaultHostID == "" && defaultHostLocal {
				defaultHostID, defaultHostName, _ = h.resolveCardTargetHost("local")
			}
			return nil, normScope, defaultHostID, defaultHostName, nil
		}
		return nil, normScope, "", "", nil
	}
	out, seen, presentBySlot := make([]state.ChatCardSetting, 0, len(raw)), make(map[string]bool, len(raw)), make(map[string]bool, len(raw))
	remoteCache := make(map[string]*RemoteHostSettingsSnapshot)
	// First pass: resolve targets so sibling harness lookups match canonical slot keys.
	resolvedTargets := make([]string, len(raw))
	resolvedTargetNames := make([]string, len(raw))
	resolvedSpecs := make([]cardSettingSpec, len(raw))
	for i, r := range raw {
		key := strings.TrimSpace(r.Key)
		spec, err := h.resolveCardSettingSpec(key)
		if err != nil {
			return nil, "", "", "", err
		}
		resolvedSpecs[i] = spec
		target := strings.TrimSpace(r.Target)
		targetName := ""
		if spec.isBotScoped {
			if normScope == "global" || normScope == "host" {
				return nil, "", "", "", fmt.Errorf("setting %q is bot-scoped and cannot be used with scope=%q", key, normScope)
			}
			target = cmp.Or(target, botID)
			b, ok := h.GetBot(target)
			if !ok {
				return nil, "", "", "", fmt.Errorf("bot %q not found: %w", target, ErrBotNotFound)
			}
			targetName = cmp.Or(strings.TrimSpace(b.Name), target)
		} else if spec.isNodeScoped {
			if normScope == "global" || normScope == "bot" {
				return nil, "", "", "", fmt.Errorf("setting %q is host-scoped and cannot be used with scope=%q", key, normScope)
			}
			rawHost := cmp.Or(target, reqTargetHost)
			canonID, dispName, isLocal := h.resolveCardTargetHost(rawHost)
			if isLocal {
				target = ""
				targetName = dispName
			} else {
				target = canonID
				targetName = dispName
			}
		} else {
			if normScope == "host" || normScope == "bot" {
				return nil, "", "", "", fmt.Errorf("setting %q is global-scoped and cannot be used with scope=%q", key, normScope)
			}
			target = ""
		}
		resolvedTargets[i] = target
		resolvedTargetNames[i] = targetName
		presentBySlot[cardSettingSlotKey(state.ChatCardSetting{Key: key, Target: target})] = true
	}
	curDeskHarness, _ := h.DesktopWorkerSnapshot()
	curDefHarness := h.DefaultHarness()
	scopeSet := make(map[string]bool, 3)
	hostTargets := make(map[string]string)
	for i, r := range raw {
		key := strings.TrimSpace(r.Key)
		spec := resolvedSpecs[i]
		target := resolvedTargets[i]
		targetName := resolvedTargetNames[i]
		itemScope := "global"
		if spec.isBotScoped {
			itemScope = "bot"
		} else if spec.isNodeScoped {
			itemScope = "host"
			canonID := target
			if canonID == "" {
				canonID, _, _ = h.resolveCardTargetHost("local")
			}
			hostTargets[canonID] = targetName
		}
		scopeSet[itemScope] = true
		slot := cardSettingSlotKey(state.ChatCardSetting{Key: key, Target: target})
		if seen[slot] {
			return nil, "", "", "", fmt.Errorf("duplicate setting %q", key)
		}
		seen[slot] = true
		val, err := h.coerceAndValidateSettingValue(key, spec, r.Value)
		if err != nil {
			return nil, "", "", "", err
		}
		item := state.ChatCardSetting{
			Key:        key,
			Scope:      itemScope,
			Target:     target,
			TargetName: targetName,
			Control:    spec.control,
			LabelKey:   spec.labelKey,
			Label:      strings.TrimSpace(r.Label),
			AllowEmpty: spec.allowEmpty,
			Min:        spec.min,
			Max:        spec.max,
			Unit:       spec.unit,
			Value:      val,
		}
		if curVal, hasCur := h.readCardSettingCurrentValue(item, spec, remoteCache); hasCur {
			item.CurrentValue = curVal
			item.HasCurrent = true
		}
		if len(spec.choices) > 0 {
			item.Choices = append([]state.ChatCardChoice(nil), spec.choices...)
		}
		if spec.harness != "" {
			item.Harness = spec.harness
		} else if explicitH := strings.TrimSpace(r.Harness); explicitH != "" && (spec.control == "model" || spec.harnessKey != "") {
			if err := h.ValidateHarnessKey(explicitH); err != nil {
				return nil, "", "", "", err
			}
			item.Harness = explicitH
		}
		if spec.harnessKey != "" {
			if sibSlot := cardSettingSlotKey(state.ChatCardSetting{Key: spec.harnessKey, Target: target}); presentBySlot[sibSlot] {
				item.HarnessKey = spec.harnessKey
			} else if item.Harness == "" {
				switch spec.harnessKey {
				case "desktop.harness":
					item.Harness = curDeskHarness
				case "subagent.harness":
					curSubH, _ := h.SubagentWorkerSnapshot()
					item.Harness = curSubH
				case "defaults.harness":
					item.Harness = curDefHarness
				case "backgroundModel.harness":
					item.Harness = h.BackgroundModelConfig().Harness
				case "voicePolishModel.harness":
					item.Harness = h.VoicePolishModelConfig().Harness
				case "bot.harness":
					if b, ok := h.GetBot(target); ok {
						item.Harness = b.Harness
					}
				case "bot.subagentHarness":
					if b, ok := h.GetBot(target); ok {
						item.Harness = b.SubagentHarness
					}
				}
			}
		}
		out = append(out, item)
	}
	inferredScope := normScope
	if inferredScope == "" {
		if len(scopeSet) == 1 {
			for s := range scopeSet {
				inferredScope = s
			}
		} else if len(scopeSet) > 1 {
			inferredScope = "mixed"
		}
	}
	cardHostID, cardHostName := "", ""
	if inferredScope == "host" {
		if len(hostTargets) == 1 {
			for hid, hname := range hostTargets {
				cardHostID = hid
				cardHostName = hname
			}
		} else if defaultHostID != "" {
			cardHostID = defaultHostID
			cardHostName = defaultHostName
		}
	}
	return out, inferredScope, cardHostID, cardHostName, nil
}
