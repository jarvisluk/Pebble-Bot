package protocol

import (
	"slices"
	"strings"
)

var stageKinds = []string{"file", "files", "desktop", "task", "ripple", "terminal", "browser", "artifact", "mcp-app"}

func StageKinds() []string {
	out := make([]string, len(stageKinds))
	copy(out, stageKinds)
	return out
}
func IsValidStageKind(kind string) bool {
	k := strings.TrimSpace(kind)
	for _, v := range stageKinds {
		if v == k {
			return true
		}
	}
	return false
}

var sessionContextSettingFields = []string{"autoRotate", "showContextStats", "recentMessages", "minRotateTokens", "seedMaxChars", "fallbackTtlSec", "contextWindowTokens", "autoCompactThresholdPct", "compactionMode", "minCompactGrowthTokens", "softCompactThresholdPct", "idleCompactGraceSec"}
var cardSettingKeys = []string{
	"desktop.harness", "desktop.model",
	"subagent.harness", "subagent.model",
	"defaults.harness", "defaults.model", "defaults.models.<harness>", "defaults.permissionMode", "defaults.runningSendMode", "defaults.coordinatorCanApprove", "defaults.composerPredictionsEnabled", "defaults.timezone", "defaults.strictHarnessIsolation", "defaults.primaryBotId",
	"backgroundModel.provider", "backgroundModel.harness", "backgroundModel.model", "backgroundModel.baseUrl",
	"voicePolishModel.provider", "voicePolishModel.harness", "voicePolishModel.model", "voicePolishModel.baseUrl",
	"voice.language", "voice.polishEnabled", "voice.customVocabulary",
	"voice.asr.provider", "voice.asr.localModel", "voice.asr.preferredHost", "voice.asr.baseUrl", "voice.asr.model",
	"bot.harness", "bot.model", "bot.subagentHarness", "bot.subagentModel", "bot.permissionMode", "bot.browserMode", "bot.desktopTarget", "bot.projectTarget", "bot.workspaceSandbox", "bot.privateSessions", "bot.coordinatorCanApprove", "bot.name", "bot.tag", "bot.description", "bot.instructions", "bot.avatar", "bot.color", "bot.allowedProjects",
	"memory.enabled", "memory.coexistence", "memory.snapshotMaxChars", "memory.disableClaudeAutoMemory", "memory.dream.enabled", "memory.dream.dailyAt", "memory.dream.model", "memory.dream.minNewMessages",
	"memory.embedding.mode", "memory.embedding.enabled", "memory.embedding.provider", "memory.embedding.localModel", "memory.embedding.preferredHost", "memory.embedding.idleTimeoutSec", "memory.embedding.mirrorUrl", "memory.embedding.baseUrl", "memory.embedding.model",
	"push.categories.bot", "push.categories.approvalsAndTakeover", "push.categories.projectSync", "push.categories.quota", "push.categories.systemAndMesh",
	"quotaAlerts.enabled", "quotaAlerts.warnPercent", "quotaAlerts.criticalPercent", "quotaAlerts.dailyCap", "quotaAlerts.quietHoursEnabled", "quotaAlerts.quietHoursStart", "quotaAlerts.quietHoursEnd",
	"node.name", "node.priorityTier", "node.priorityWeight", "node.maxPermissionMode", "node.permissions",
	"desktop.allowPeerView", "desktop.allowPeerControl", "intranet.allowPeerAccess",
	"host.localAsr.enabled", "host.localAsr.baseUrl", "host.localAsr.model", "host.localAsr.idleTimeoutSec", "host.localAsr.mirrorUrl",
	"host.localEmbed.enabled", "host.localEmbed.baseUrl", "host.localEmbed.model", "host.localEmbed.idleTimeoutSec", "host.localEmbed.mirrorUrl",
	"general.sharedUserMd",
	"update.autoCheck", "update.autoApply", "update.autoFollowPeers", "update.interval", "update.channel", "update.proxy",
}

var (
	allCardSettingKeysCached = func() []string {
		out := make([]string, 0, len(cardSettingKeys)+len(sessionContextSettingFields)*2)
		out = append(out, cardSettingKeys...)
		for _, f := range sessionContextSettingFields {
			out = append(out, "sessionContext."+f)
		}
		for _, f := range sessionContextSettingFields {
			out = append(out, "bot.sessionContext."+f)
		}
		return out
	}()
	cardSettingKeysDescriptionCached = "Global: defaults.*, desktop.(harness|model), subagent.*, backgroundModel.*, voicePolishModel.*, voice.*, voice.asr.*, memory.*, push.categories.*, quotaAlerts.*, general.sharedUserMd; Host (scope='host', targetHost): node.*, desktop.(allowPeerView|allowPeerControl), intranet.allowPeerAccess, host.localAsr.*, host.localEmbed.*, update.*; Bot: bot.*; sessionContext.* / bot.sessionContext.*"
)

func SessionContextSettingFields() []string {
	out := make([]string, len(sessionContextSettingFields))
	copy(out, sessionContextSettingFields)
	return out
}
func CardSettingKeys() []string {
	return slices.Clone(allCardSettingKeysCached)
}
func CardSettingKeysDescription() string {
	return cardSettingKeysDescriptionCached
}
