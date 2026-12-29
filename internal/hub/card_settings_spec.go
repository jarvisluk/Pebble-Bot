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
	updateIntervalChoices        = []state.ChatCardChoice{{Value: "30m", LabelKey: "updateInterval_30m"}, {Value: "1h", LabelKey: "updateInterval_1h"}, {Value: "6h", LabelKey: "updateInterval_6h"}, {Value: "24h", LabelKey: "updateInterval_24h"}}
	updateChannelChoices         = []state.ChatCardChoice{{Value: update.ChannelStable, LabelKey: "updateChannel_stable"}, {Value: update.ChannelPrerelease, LabelKey: "updateChannel_prerelease"}}
)

func sessionContextFieldSpec(field string, botScoped bool) (cardSettingSpec, bool) {
	switch field {
	case "autoRotate":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingAutoRotate", isBotScoped: botScoped}, true
	case "preExpiryWarmCompact":
		return cardSettingSpec{control: "bool", labelKey: "cardSettingPreExpiryWarmCompact", isBotScoped: botScoped}, true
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
	case "defaults.composerPredictionsEnabled":
		return cardSettingSpec{control: "bool", labelKey: "composerPredictionsLabel"}, nil
	case "bot.harness":
		return cardSettingSpec{control: "harness", labelKey: "cardSettingBotHarness", allowEmpty: false, isBotScoped: true}, nil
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
	case "memory.embedding.idleTimeoutSec":
		return cardSettingSpec{control: "int", labelKey: "cardSettingMemoryEmbedIdleSec", min: intPtr(0), max: intPtr(config.MaxMemoryEmbedIdleSec), unit: "s"}, nil
	case "memory.embedding.mirrorUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedMirrorUrl", allowEmpty: true}, nil
	case "memory.embedding.baseUrl":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedBaseUrl", allowEmpty: true}, nil
	case "memory.embedding.model":
		return cardSettingSpec{control: "text", labelKey: "cardSettingMemoryEmbedModel", allowEmpty: true}, nil
	case "node.priorityTier":
		return cardSettingSpec{control: "enum", labelKey: "nodePriorityLabel", choices: nodePriorityTierChoices, isNodeScoped: true}, nil
	case "node.priorityWeight":
		return cardSettingSpec{control: "int", labelKey: "cardSettingNodePriorityWeight", min: intPtr(1), max: intPtr(1000), isNodeScoped: true}, nil
	case "general.sharedUserMd":
		return cardSettingSpec{control: "textarea", labelKey: "cardSettingSharedUserMd", allowEmpty: true}, nil
	case "update.autoCheck":
		return cardSettingSpec{control: "bool", labelKey: "updateAutoCheck"}, nil
	case "update.autoFollowPeers":
		return cardSettingSpec{control: "bool", labelKey: "updateAutoFollowPeers"}, nil
	case "update.interval":
		return cardSettingSpec{control: "enum", labelKey: "updateInterval", choices: updateIntervalChoices}, nil
	case "update.channel":
		return cardSettingSpec{control: "enum", labelKey: "updateChannel", choices: updateChannelChoices}, nil
	case "update.proxy":
		return cardSettingSpec{control: "text", labelKey: "cardSettingUpdateProxy", allowEmpty: true}, nil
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
		if s == "" && !spec.allowEmpty {
			return nil, fmt.Errorf("%s cannot be empty", key)
		}
		return s, nil
	}
}
func (h *Hub) normalizeCardSettings(botID string, raw []state.ChatCardSetting) ([]state.ChatCardSetting, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out, seen, presentBySlot := make([]state.ChatCardSetting, 0, len(raw)), make(map[string]bool, len(raw)), make(map[string]bool, len(raw))
	for _, r := range raw {
		k, t := strings.TrimSpace(r.Key), strings.TrimSpace(r.Target)
		if t == "" && strings.HasPrefix(k, "bot.") {
			t = botID
		}
		presentBySlot[cardSettingSlotKey(state.ChatCardSetting{Key: k, Target: t})] = true
	}
	curDeskHarness, _ := h.DesktopWorkerSnapshot()
	curDefHarness := h.DefaultHarness()
	for _, r := range raw {
		key := strings.TrimSpace(r.Key)
		spec, err := h.resolveCardSettingSpec(key)
		if err != nil {
			return nil, err
		}
		target := strings.TrimSpace(r.Target)
		if spec.isBotScoped {
			target = cmp.Or(target, botID)
			if _, ok := h.GetBot(target); !ok {
				return nil, fmt.Errorf("bot %q not found: %w", target, ErrBotNotFound)
			}
		} else if spec.isNodeScoped {
			if strings.EqualFold(target, "local") {
				target = ""
			}
		} else {
			target = ""
		}
		slot := cardSettingSlotKey(state.ChatCardSetting{Key: key, Target: target})
		if seen[slot] {
			return nil, fmt.Errorf("duplicate setting %q", key)
		}
		seen[slot] = true
		val, err := h.coerceAndValidateSettingValue(key, spec, r.Value)
		if err != nil {
			return nil, err
		}
		item := state.ChatCardSetting{Key: key, Target: target, Control: spec.control, LabelKey: spec.labelKey, Label: strings.TrimSpace(r.Label), AllowEmpty: spec.allowEmpty, Min: spec.min, Max: spec.max, Unit: spec.unit, Value: val}
		if len(spec.choices) > 0 {
			item.Choices = append([]state.ChatCardChoice(nil), spec.choices...)
		}
		if spec.harness != "" {
			item.Harness = spec.harness
		} else if explicitH := strings.TrimSpace(r.Harness); explicitH != "" && (spec.control == "model" || spec.harnessKey != "") {
			if err := h.ValidateHarnessKey(explicitH); err != nil {
				return nil, err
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
				case "bot.harness":
					if b, ok := h.GetBot(target); ok {
						item.Harness = b.Harness
					}
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}
