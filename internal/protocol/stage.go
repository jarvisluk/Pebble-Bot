package protocol

import "strings"

var stageKinds = []string{
	"file",
	"files",
	"desktop",
	"task",
	"ripple",
	"terminal",
	"browser",
	"artifact",
	"mcp-app",
}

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

var sessionContextSettingFields = []string{
	"autoRotate",
	"showContextStats",
	"recentMessages",
	"minRotateTokens",
	"seedMaxChars",
	"fallbackTtlSec",
	"contextWindowTokens",
	"autoCompact",
	"autoCompactThresholdPct",
	"autoCompactHarnesses",
}

var cardSettingKeys = []string{
	"desktop.harness",
	"desktop.model",
	"defaults.harness",
	"defaults.model",
	"defaults.models.<harness>",
	"defaults.permissionMode",
	"defaults.runningSendMode",
	"bot.harness",
	"bot.model",
	"bot.permissionMode",
	"bot.browserMode",
	"bot.desktopTarget",
	"bot.projectTarget",
	"bot.workspaceSandbox",
	"bot.privateSessions",
	"bot.coordinatorCanApprove",
	"bot.name",
	"bot.description",
	"bot.instructions",
	"bot.avatar",
	"bot.color",
	"bot.allowedProjects",
	"memory.enabled",
	"memory.coexistence",
	"memory.snapshotMaxChars",
	"memory.disableClaudeAutoMemory",
	"memory.dream.enabled",
	"memory.dream.dailyAt",
	"memory.dream.model",
	"memory.dream.minNewMessages",
	"memory.embedding.mode",
	"memory.embedding.enabled",
	"memory.embedding.provider",
	"memory.embedding.localModel",
	"memory.embedding.idleTimeoutSec",
	"memory.embedding.mirrorUrl",
	"memory.embedding.baseUrl",
	"memory.embedding.model",
	"node.priorityTier",
	"node.priorityWeight",
	"general.sharedUserMd",
	"update.autoCheck",
	"update.autoFollowPeers",
	"update.interval",
	"update.channel",
	"update.proxy",
}

func SessionContextSettingFields() []string {
	out := make([]string, len(sessionContextSettingFields))
	copy(out, sessionContextSettingFields)
	return out
}

func CardSettingKeys() []string {
	out := make([]string, 0, len(cardSettingKeys)+len(sessionContextSettingFields)*2)
	out = append(out, cardSettingKeys...)
	for _, f := range sessionContextSettingFields {
		out = append(out, "sessionContext."+f)
	}
	for _, f := range sessionContextSettingFields {
		out = append(out, "bot.sessionContext."+f)
	}
	return out
}

func CardSettingKeysDescription() string {
	return strings.Join(cardSettingKeys, ", ") +
		", sessionContext.* / bot.sessionContext.* (" +
		strings.Join(sessionContextSettingFields, ", ") + ")"
}
