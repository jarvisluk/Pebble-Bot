package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func (h *Hub) SetUpdateConfigHook(fn func(update.ConfigPatch) error) {
	if h == nil {
		return
	}
	h.cardHooksMu.Lock()
	h.updateConfigHook = fn
	h.cardHooksMu.Unlock()
}
func (h *Hub) SetRemoteNodePriorityHook(fn func(nodeID string, tier *string, weight *int) error) {
	if h == nil {
		return
	}
	h.cardHooksMu.Lock()
	h.remoteNodePriorityHook = fn
	h.cardHooksMu.Unlock()
}
func (h *Hub) applyUpdateConfigPatch(patch update.ConfigPatch) error {
	h.cardHooksMu.RLock()
	fn := h.updateConfigHook
	h.cardHooksMu.RUnlock()
	if fn == nil {
		return fmt.Errorf("update settings unavailable")
	}
	return fn(patch)
}
func (h *Hub) applyRemoteNodePriority(nodeID string, tier *string, weight *int) error {
	h.cardHooksMu.RLock()
	fn := h.remoteNodePriorityHook
	h.cardHooksMu.RUnlock()
	if fn == nil {
		return fmt.Errorf("remote node priority unavailable")
	}
	return fn(nodeID, tier, weight)
}
func applySessionContextField(sc *config.SessionContextConfig, field string, val any) {
	switch field {
	case "autoRotate":
		b := val.(bool)
		sc.AutoRotate = &b
	case "showContextStats":
		b := val.(bool)
		sc.ShowContextStats = &b
	case "recentMessages":
		n := val.(int)
		sc.RecentMessages = &n
	case "minRotateTokens":
		sc.MinRotateTokens = val.(int)
	case "seedMaxChars":
		sc.SeedMaxChars = val.(int)
	case "fallbackTtlSec":
		sc.FallbackTTLSec = val.(int)
	case "contextWindowTokens":
		n := val.(int)
		sc.ContextWindowTokens = n
		zzIf(n == 0, func() { sc.ClearContextWindow = true })
	case "autoCompactThresholdPct":
		sc.AutoCompactThresholdPct = val.(int)
	case "compactionMode":
		sc.CompactionMode = val.(string)
	case "minCompactGrowthTokens":
		sc.MinCompactGrowthTokens = val.(int)
	case "softCompactThresholdPct":
		sc.SoftCompactThresholdPct = val.(int)
	case "idleCompactGraceSec":
		sc.IdleCompactGraceSec = val.(int)
	}
}
func formatSettingValueSummary(val any) string {
	switch v := val.(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	case int:
		return strconv.Itoa(v)
	case string:
		if strings.TrimSpace(v) == "" {
			return "default"
		}
		return firstLineSummary(v, 48)
	case []string:
		if len(v) == 0 {
			return "none"
		}
		return strings.Join(v, ", ")
	default:
		return fmt.Sprintf("%v", v)
	}
}
func (h *Hub) applyCardSettings(ctx context.Context, defaultBotID string, items []state.ChatCardSetting, overrides map[string]any) (res []state.ChatCardSetting, summary string, mutatedBots bool, mutatedSettings bool, err error) {
	if len(items) == 0 {
		return nil, "", false, false, fmt.Errorf("card has no settings to apply")
	}
	resolved := make([]state.ChatCardSetting, len(items))
	copy(resolved, items)
	var (
		hasDeskHarness    bool
		deskHarnessVal    string
		hasDeskModel      bool
		deskModelVal      string
		hasSubHarness     bool
		subHarnessVal     string
		hasSubModel       bool
		subModelVal       string
		hasDefHarness     bool
		defHarnessVal     string
		hasDefModel       bool
		defModelVal       string
		hasDefPerm        bool
		defPermVal        string
		hasDefRunningMode     bool
		defRunningModeVal     string
		hasDefCoordApprove    bool
		defCoordApproveVal    bool
		hasDefComposerPred    bool
		defComposerPredVal    bool
		hasDefTimezone        bool
		defTimezoneVal        string
		hasDefStrictIsolation bool
		defStrictIsolationVal bool
		hasDefPrimaryBot      bool
		defPrimaryBotVal      string
		defPerHarness         map[string]string
		bgModelPatch          *BackgroundModelConfigPatch
		voicePolishPatch      *BackgroundModelConfigPatch
		voicePrefsPatch       *VoicePrefsConfigPatch
		voiceASRPatch         *VoiceASRConfigPatch
		pushCatsDirty         bool
		pushCatsVal           PushCategoriesView
		quotaAlertsDirty      bool
		quotaAlertsVal        state.QuotaAlertsConfig
		botPatches            = make(map[string]*BotUpdate)
		botSC                 = make(map[string]*config.SessionContextConfig)
		botOrder              []string
		globalSC              *config.SessionContextConfig
		memPatch              *MemoryConfigPatch
		hostPatches           = make(map[string]*RemoteHostSettingsPatch)
		hostOrder             []string
		hasUserMD             bool
		userMDVal             string
	)
	ensureHostPatch := func(nodeID string) *RemoteHostSettingsPatch {
		if p, ok := hostPatches[nodeID]; ok {
			return p
		}
		p := &RemoteHostSettingsPatch{}
		hostPatches[nodeID], hostOrder = p, append(hostOrder, nodeID)
		return p
	}
	ensureHostLocalASR := func(nodeID string) *HostLocalASRConfigPatch {
		hp := ensureHostPatch(nodeID)
		zzIf(hp.LocalAsr == nil, func() { hp.LocalAsr = &HostLocalASRConfigPatch{} })
		return hp.LocalAsr
	}
	ensureHostLocalEmbed := func(nodeID string) *HostLocalEmbedConfigPatch {
		hp := ensureHostPatch(nodeID)
		zzIf(hp.LocalEmbed == nil, func() { hp.LocalEmbed = &HostLocalEmbedConfigPatch{} })
		return hp.LocalEmbed
	}
	ensureHostUpdate := func(nodeID string) *update.ConfigPatch {
		hp := ensureHostPatch(nodeID)
		zzIf(hp.Update == nil, func() { hp.Update = &update.ConfigPatch{} })
		return hp.Update
	}
	ensureBgModelPatch := func() *BackgroundModelConfigPatch {
		zzIf(bgModelPatch == nil, func() { bgModelPatch = &BackgroundModelConfigPatch{} })
		return bgModelPatch
	}
	ensureVoicePolishPatch := func() *BackgroundModelConfigPatch {
		zzIf(voicePolishPatch == nil, func() { voicePolishPatch = &BackgroundModelConfigPatch{} })
		return voicePolishPatch
	}
	ensureVoicePrefsPatch := func() *VoicePrefsConfigPatch {
		zzIf(voicePrefsPatch == nil, func() { voicePrefsPatch = &VoicePrefsConfigPatch{} })
		return voicePrefsPatch
	}
	ensureVoiceASRPatch := func() *VoiceASRConfigPatch {
		zzIf(voiceASRPatch == nil, func() { voiceASRPatch = &VoiceASRConfigPatch{} })
		return voiceASRPatch
	}
	ensurePushCats := func() *PushCategoriesView {
		if !pushCatsDirty {
			pushCatsVal = h.GetPushCategories()
			pushCatsDirty = true
		}
		return &pushCatsVal
	}
	ensureQuotaAlerts := func() *state.QuotaAlertsConfig {
		if !quotaAlertsDirty {
			quotaAlertsVal = h.GetQuotaAlertsConfig()
			quotaAlertsDirty = true
		}
		return &quotaAlertsVal
	}
	ensureBotPatch := func(bid string) *BotUpdate {
		if p, ok := botPatches[bid]; ok {
			return p
		}
		p := &BotUpdate{}
		botPatches[bid], botOrder = p, append(botOrder, bid)
		return p
	}
	ensureBotSC := func(bid string) *config.SessionContextConfig {
		if sc, ok := botSC[bid]; ok {
			return sc
		}
		var base *config.SessionContextConfig
		if b, ok := h.GetBot(bid); ok && b.SessionContext != nil {
			base = cloneSessionContextConfig(b.SessionContext)
		}
		zzIf(base == nil, func() { base = &config.SessionContextConfig{} })
		botSC[bid] = base
		return base
	}
	ensureGlobalSC := func() *config.SessionContextConfig {
		zzIf(globalSC == nil, func() { globalSC = &config.SessionContextConfig{} })
		return globalSC
	}
	ensureMemPatch := func() *MemoryConfigPatch {
		zzIf(memPatch == nil, func() { memPatch = &MemoryConfigPatch{} })
		return memPatch
	}
	for i := range resolved {
		item := &resolved[i]
		spec, err := h.resolveCardSettingSpec(item.Key)
		if err != nil {
			return nil, "", false, false, err
		}
		rawVal, slot := item.Value, cardSettingSlotKey(*item)
		if overrides != nil {
			if ov, ok := overrides[slot]; ok {
				rawVal = ov
			} else if ov, ok := overrides[item.Key]; ok {
				rawVal = ov
			}
		}
		val, err := h.coerceAndValidateSettingValue(item.Key, spec, rawVal)
		if err != nil {
			return nil, "", false, false, err
		}
		item.Applied = val
		targetBot := strings.TrimSpace(item.Target)
		zzIf(spec.isBotScoped && targetBot == "", func() { targetBot = defaultBotID })
		switch {
		case item.Key == "desktop.harness":
			hasDeskHarness, deskHarnessVal = true, val.(string)
		case item.Key == "desktop.model":
			hasDeskModel, deskModelVal = true, val.(string)
		case item.Key == "subagent.harness":
			hasSubHarness, subHarnessVal = true, val.(string)
		case item.Key == "subagent.model":
			hasSubModel, subModelVal = true, val.(string)
		case item.Key == "defaults.harness":
			hasDefHarness, defHarnessVal = true, val.(string)
		case item.Key == "defaults.model":
			hasDefModel, defModelVal = true, val.(string)
		case item.Key == "defaults.permissionMode":
			hasDefPerm, defPermVal = true, val.(string)
		case item.Key == "defaults.runningSendMode":
			hasDefRunningMode, defRunningModeVal = true, val.(string)
		case item.Key == "defaults.coordinatorCanApprove":
			hasDefCoordApprove, defCoordApproveVal = true, val.(bool)
		case item.Key == "defaults.composerPredictionsEnabled":
			hasDefComposerPred, defComposerPredVal = true, val.(bool)
		case item.Key == "defaults.timezone":
			hasDefTimezone, defTimezoneVal = true, val.(string)
		case item.Key == "defaults.strictHarnessIsolation":
			hasDefStrictIsolation, defStrictIsolationVal = true, val.(bool)
		case item.Key == "defaults.primaryBotId":
			hasDefPrimaryBot, defPrimaryBotVal = true, val.(string)
		case strings.HasPrefix(item.Key, "backgroundModel."):
			applyBackgroundModelSettingField(ensureBgModelPatch(), strings.TrimPrefix(item.Key, "backgroundModel."), val)
		case strings.HasPrefix(item.Key, "voicePolishModel."):
			applyBackgroundModelSettingField(ensureVoicePolishPatch(), strings.TrimPrefix(item.Key, "voicePolishModel."), val)
		case item.Key == "voice.language":
			s := val.(string)
			ensureVoicePrefsPatch().Language = &s
		case item.Key == "voice.polishEnabled":
			b := val.(bool)
			ensureVoicePrefsPatch().PolishEnabled = &b
		case item.Key == "voice.customVocabulary":
			terms := parseCardVocabularyTerms(val.(string))
			ensureVoicePrefsPatch().CustomVocabulary = &terms
		case strings.HasPrefix(item.Key, "voice.asr."):
			applyVoiceASRSettingField(ensureVoiceASRPatch(), strings.TrimPrefix(item.Key, "voice.asr."), val)
		case strings.HasPrefix(item.Key, "push.categories."):
			pc := ensurePushCats()
			b := val.(bool)
			switch strings.TrimPrefix(item.Key, "push.categories.") {
			case "bot":
				pc.Bot = b
			case "approvalsAndTakeover":
				pc.ApprovalsAndTakeover = b
			case "projectSync":
				pc.ProjectSync = b
			case "quota":
				pc.Quota = b
			case "systemAndMesh":
				pc.SystemAndMesh = b
			}
		case strings.HasPrefix(item.Key, "quotaAlerts."):
			qa := ensureQuotaAlerts()
			switch strings.TrimPrefix(item.Key, "quotaAlerts.") {
			case "enabled":
				qa.Enabled = val.(bool)
			case "warnPercent":
				qa.WarnPercent = val.(int)
			case "criticalPercent":
				qa.CriticalPercent = val.(int)
			case "dailyCap":
				qa.DailyCap = val.(int)
			case "quietHoursEnabled":
				qa.QuietHoursEnabled = val.(bool)
			case "quietHoursStart":
				qa.QuietHoursStart = val.(string)
			case "quietHoursEnd":
				qa.QuietHoursEnd = val.(string)
			}
		case strings.HasPrefix(item.Key, "defaults.models."):
			zzIf(defPerHarness == nil, func() { defPerHarness = make(map[string]string) })
			defPerHarness[strings.TrimPrefix(item.Key, "defaults.models.")] = val.(string)
		case strings.HasPrefix(item.Key, "bot.sessionContext."):
			field, sc := strings.TrimPrefix(item.Key, "bot.sessionContext."), ensureBotSC(targetBot)
			applySessionContextField(sc, field, val)
			ensureBotPatch(targetBot).SessionContext = sc
		case strings.HasPrefix(item.Key, "bot."):
			p := ensureBotPatch(targetBot)
			switch item.Key {
			case "bot.harness":
				s := val.(string)
				p.Harness = &s
			case "bot.model":
				s := val.(string)
				p.Model = &s
			case "bot.subagentHarness":
				s := val.(string)
				p.SubagentHarness = &s
			case "bot.subagentModel":
				s := val.(string)
				p.SubagentModel = &s
			case "bot.permissionMode":
				s := val.(string)
				p.PermissionMode = &s
			case "bot.browserMode":
				s := val.(string)
				p.BrowserMode = &s
			case "bot.desktopTarget":
				s := val.(string)
				p.DesktopTarget = &s
			case "bot.projectTarget":
				s := val.(string)
				p.ProjectTarget = &s
			case "bot.workspaceSandbox":
				b := val.(bool)
				p.WorkspaceSandbox = &b
			case "bot.privateSessions":
				b := val.(bool)
				p.PrivateSessions = &b
			case "bot.coordinatorCanApprove":
				b := val.(bool)
				p.CoordinatorCanApprove = &b
			case "bot.name":
				s := val.(string)
				p.Name = &s
			case "bot.tag":
				s := val.(string)
				p.Tag = &s
			case "bot.description":
				s := val.(string)
				p.Description = &s
			case "bot.instructions":
				s := val.(string)
				p.Instructions = &s
			case "bot.avatar":
				s := val.(string)
				p.Avatar = &s
			case "bot.color":
				s := val.(string)
				p.Color = &s
			case "bot.allowedProjects":
				list := val.([]string)
				cp := make([]string, len(list))
				copy(cp, list)
				p.AllowedProjects = cp
			}
		case strings.HasPrefix(item.Key, "sessionContext."):
			field := strings.TrimPrefix(item.Key, "sessionContext.")
			applySessionContextField(ensureGlobalSC(), field, val)
		case item.Key == "memory.embedding.idleTimeoutSec":
			nodeTarget := ""
			if !h.isLocalCardHostTarget(item.Target) {
				nodeTarget = strings.TrimSpace(item.Target)
			}
			n := val.(int)
			ensureHostLocalEmbed(nodeTarget).IdleTimeoutSec = &n
		case item.Key == "memory.embedding.mirrorUrl":
			nodeTarget := ""
			if !h.isLocalCardHostTarget(item.Target) {
				nodeTarget = strings.TrimSpace(item.Target)
			}
			s := val.(string)
			ensureHostLocalEmbed(nodeTarget).MirrorURL = &s
		case strings.HasPrefix(item.Key, "memory."):
			applyMemorySettingPatch(ensureMemPatch(), item.Key, val)
		case spec.isNodeScoped:
			nodeTarget := ""
			if !h.isLocalCardHostTarget(item.Target) {
				nodeTarget = strings.TrimSpace(item.Target)
			}
			switch item.Key {
			case "node.name":
				s := val.(string)
				ensureHostPatch(nodeTarget).NodeName = &s
			case "node.priorityTier":
				s := val.(string)
				ensureHostPatch(nodeTarget).PriorityTier = &s
			case "node.priorityWeight":
				n := val.(int)
				ensureHostPatch(nodeTarget).PriorityWeight = &n
			case "node.maxPermissionMode":
				s := val.(string)
				ensureHostPatch(nodeTarget).MaxPermissionMode = &s
			case "node.permissions":
				list := append([]string(nil), val.([]string)...)
				ensureHostPatch(nodeTarget).Permissions = &list
			case "desktop.allowPeerView":
				b := val.(bool)
				ensureHostPatch(nodeTarget).AllowPeerView = &b
			case "desktop.allowPeerControl":
				b := val.(bool)
				ensureHostPatch(nodeTarget).AllowPeerControl = &b
			case "intranet.allowPeerAccess":
				b := val.(bool)
				ensureHostPatch(nodeTarget).AllowPeerIntranet = &b
			case "host.localAsr.enabled":
				b := val.(bool)
				ensureHostLocalASR(nodeTarget).Enabled = &b
			case "host.localAsr.baseUrl":
				s := val.(string)
				ensureHostLocalASR(nodeTarget).BaseURL = &s
			case "host.localAsr.model":
				s := val.(string)
				ensureHostLocalASR(nodeTarget).Model = &s
			case "host.localAsr.idleTimeoutSec":
				n := val.(int)
				ensureHostLocalASR(nodeTarget).IdleTimeoutSec = &n
			case "host.localAsr.mirrorUrl":
				s := val.(string)
				ensureHostLocalASR(nodeTarget).MirrorURL = &s
			case "host.localEmbed.enabled":
				b := val.(bool)
				ensureHostLocalEmbed(nodeTarget).Enabled = &b
			case "host.localEmbed.baseUrl":
				s := val.(string)
				ensureHostLocalEmbed(nodeTarget).BaseURL = &s
			case "host.localEmbed.model":
				s := val.(string)
				ensureHostLocalEmbed(nodeTarget).Model = &s
			case "host.localEmbed.idleTimeoutSec":
				n := val.(int)
				ensureHostLocalEmbed(nodeTarget).IdleTimeoutSec = &n
			case "host.localEmbed.mirrorUrl":
				s := val.(string)
				ensureHostLocalEmbed(nodeTarget).MirrorURL = &s
			default:
				if strings.HasPrefix(item.Key, "update.") {
					applyUpdateSettingField(ensureHostUpdate(nodeTarget), item.Key, val)
				}
			}
		case item.Key == "general.sharedUserMd":
			hasUserMD, userMDVal = true, val.(string)
		}
	}
	curDeskHarness, curDeskModel := h.DesktopWorkerSnapshot()
	nextDeskHarness, nextDeskModel := curDeskHarness, curDeskModel
	zzIf(hasDeskHarness, func() { nextDeskHarness = deskHarnessVal })
	zzIf(hasDeskModel, func() { nextDeskModel = deskModelVal })
	if hasDeskHarness && nextDeskHarness != "" {
		if err := h.ValidateHarnessReady(ctx, nextDeskHarness); err != nil {
			return nil, "", false, false, err
		}
	}
	if (hasDeskHarness || hasDeskModel) && nextDeskModel != "" && nextDeskHarness != "" {
		if err := h.ValidateModelForHarness(ctx, nextDeskHarness, nextDeskModel); err != nil {
			return nil, "", false, false, err
		}
	}
	curSubHarness, curSubModel := h.SubagentWorkerSnapshot()
	nextSubHarness, nextSubModel := curSubHarness, curSubModel
	zzIf(hasSubHarness, func() { nextSubHarness = subHarnessVal })
	zzIf(hasSubModel, func() { nextSubModel = subModelVal })
	if hasSubHarness && nextSubHarness != "" {
		if err := h.ValidateHarnessReady(ctx, nextSubHarness); err != nil {
			return nil, "", false, false, err
		}
	}
	if (hasSubHarness || hasSubModel) && nextSubModel != "" && nextSubHarness != "" {
		if err := h.ValidateModelForHarness(ctx, nextSubHarness, nextSubModel); err != nil {
			return nil, "", false, false, err
		}
	}
	curDefHarness := h.DefaultHarness()
	nextDefHarness := curDefHarness
	if hasDefHarness {
		if err := h.ValidateHarnessReady(ctx, defHarnessVal); err != nil {
			return nil, "", false, false, err
		}
		nextDefHarness = defHarnessVal
	}
	curDefModel, curPerHarness := h.DefaultModelsSnapshot()
	nextDefModel := curDefModel
	if hasDefModel {
		if nextDefModel = defModelVal; nextDefModel != "" && nextDefHarness != "" {
			if err := h.ValidateGlobalDefaultModel(ctx, nextDefHarness, nextDefModel); err != nil {
				return nil, "", false, false, err
			}
		}
	}
	nextPerHarness := make(map[string]string, len(curPerHarness)+len(defPerHarness))
	for k, v := range curPerHarness {
		nextPerHarness[k] = v
	}
	if len(defPerHarness) > 0 {
		keys := make([]string, 0, len(defPerHarness))
		for k := range defPerHarness {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := defPerHarness[k]
			if v == "" {
				delete(nextPerHarness, k)
				continue
			}
			if err := h.ValidateHarnessReady(ctx, k); err != nil {
				return nil, "", false, false, err
			}
			if err := h.ValidateModelForHarness(ctx, k, v); err != nil {
				return nil, "", false, false, err
			}
			nextPerHarness[k] = v
		}
	}
	for _, bid := range botOrder {
		upd := botPatches[bid]
		curBot, ok := h.GetBot(bid)
		if !ok {
			return nil, "", false, false, fmt.Errorf("bot %q not found: %w", bid, ErrBotNotFound)
		}
		if _, err := h.ValidateBotUpdate(ctx, bid, *upd, true); err != nil {
			return nil, "", false, false, err
		}
		effHarness := curBot.Harness
		if upd.Harness != nil {
			if *upd.Harness == "" {
				effHarness = nextDefHarness
			} else {
				effHarness = *upd.Harness
			}
		}
		if upd.PermissionMode != nil && *upd.PermissionMode != "" {
			if runner, err := h.registry.Get(effHarness); err == nil {
				if caps := harness.CapabilitiesOf(runner); !caps.SupportsMode(*upd.PermissionMode) {
					return nil, "", false, false, fmt.Errorf("harness %q does not support permission mode %q", effHarness, *upd.PermissionMode)
				}
			}
		}
	}
	if globalSC != nil {
		if err := config.ValidateSessionContextConfig(globalSC); err != nil {
			return nil, "", false, false, err
		}
	}
	if memPatch != nil {
		if err := h.ValidateMemoryConfigPatch(*memPatch); err != nil {
			return nil, "", false, false, err
		}
	}
	if bgModelPatch != nil {
		if err := h.ValidateBackgroundModelPatch(*bgModelPatch); err != nil {
			return nil, "", false, false, err
		}
	}
	if voicePolishPatch != nil {
		if err := h.ValidateVoicePolishModelPatch(*voicePolishPatch); err != nil {
			return nil, "", false, false, err
		}
	}
	if voicePrefsPatch != nil {
		if err := h.ValidateVoicePrefsPatch(*voicePrefsPatch); err != nil {
			return nil, "", false, false, err
		}
	}
	if voiceASRPatch != nil {
		if err := h.ValidateVoiceASRPatch(*voiceASRPatch); err != nil {
			return nil, "", false, false, err
		}
	}
	if hasDefPrimaryBot {
		if _, ok := h.GetBot(defPrimaryBotVal); !ok {
			return nil, "", false, false, fmt.Errorf("bot %q not found: %w", defPrimaryBotVal, ErrBotNotFound)
		}
	}
	if quotaAlertsDirty {
		if err := state.NormalizeAndValidateQuotaAlertsConfig(&quotaAlertsVal); err != nil {
			return nil, "", false, false, err
		}
	}
	hasLocalUpdate := false
	hasRemoteHost := false
	hasRemoteUpdate := false
	for _, nid := range hostOrder {
		hp := hostPatches[nid]
		if hp.NodeName != nil && len(strings.TrimSpace(*hp.NodeName)) > 64 {
			return nil, "", false, false, fmt.Errorf("device name must be at most 64 characters")
		}
		if hp.PriorityTier != nil {
			if _, err := protocol.NormalizePriorityTier(*hp.PriorityTier); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.PriorityWeight != nil {
			if err := protocol.ValidatePriorityWeight(*hp.PriorityWeight); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.Permissions != nil {
			if _, err := node.ValidatePermissionsList(*hp.Permissions); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.MaxPermissionMode != nil {
			if _, err := config.NormalizePermissionMode(*hp.MaxPermissionMode); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.LocalAsr != nil {
			if err := config.ValidateHostLocalASRConfig(mergeHostLocalASRExpanded(nil, *hp.LocalAsr)); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.LocalEmbed != nil {
			if err := config.ValidateHostLocalEmbedConfig(mergeHostLocalEmbedExpanded(nil, *hp.LocalEmbed)); err != nil {
				return nil, "", false, false, err
			}
		}
		if nid == "" {
			zzIf(hp.Update != nil, func() { hasLocalUpdate = true })
		} else {
			zzIf(hp.HasHostSettingsFields(), func() { hasRemoteHost = true })
			zzIf(hp.Update != nil, func() { hasRemoteUpdate = true })
		}
	}
	if hasLocalUpdate {
		h.cardHooksMu.RLock()
		hasHook := h.updateConfigHook != nil
		h.cardHooksMu.RUnlock()
		if !hasHook {
			return nil, "", false, false, fmt.Errorf("update settings unavailable")
		}
	}
	if hasRemoteHost {
		h.cardHooksMu.RLock()
		hasApply := h.remoteHostSettingsApplyHook != nil || h.remoteNodePriorityHook != nil
		h.cardHooksMu.RUnlock()
		if !hasApply {
			return nil, "", false, false, fmt.Errorf("remote host settings unavailable")
		}
	}
	if hasRemoteUpdate {
		h.cardHooksMu.RLock()
		hasHook := h.remoteUpdateConfigHook != nil
		h.cardHooksMu.RUnlock()
		if !hasHook {
			return nil, "", false, false, fmt.Errorf("remote host update settings unavailable")
		}
	}
	// Apply remote host patches first so an offline/unreachable remote host fails
	// cleanly before mutating local/global state.
	for _, nid := range hostOrder {
		if nid == "" {
			continue
		}
		if err := h.applyRemoteHostSettings(ctx, nid, *hostPatches[nid]); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	h.cfgPersist.beginBatch()
	batchEnded := false
	defer func() {
		if !batchEnded {
			_ = h.cfgPersist.endBatch()
		}
	}()
	if hasDeskHarness || hasDeskModel {
		if err := h.SetDesktopWorker(nextDeskHarness, nextDeskModel); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasSubHarness || hasSubModel {
		if err := h.SetSubagentWorker(nextSubHarness, nextSubModel); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasDefHarness {
		if err := h.SetDefaultHarness(nextDefHarness); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	if hasDefPerm {
		if err := h.SetDefaultPermissionMode(defPermVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	if hasDefRunningMode {
		if err := h.SetDefaultRunningSendMode(defRunningModeVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	if hasDefCoordApprove {
		if err := h.SetCoordinatorCanApprove(defCoordApproveVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	if hasDefComposerPred {
		if err := h.SetComposerPredictionsEnabled(defComposerPredVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasDefTimezone {
		if err := h.SetDefaultTimezone(defTimezoneVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasDefStrictIsolation {
		if err := h.SetStrictHarnessIsolation(defStrictIsolationVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasDefPrimaryBot {
		if err := h.SetPrimaryBotID(defPrimaryBotVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	if bgModelPatch != nil {
		if err := h.SetBackgroundModelConfig(*bgModelPatch); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if voicePolishPatch != nil {
		if err := h.SetVoicePolishModelConfig(*voicePolishPatch); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if voicePrefsPatch != nil {
		if err := h.SetVoicePrefsConfig(*voicePrefsPatch); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if voiceASRPatch != nil {
		if err := h.SetVoiceASRConfig(*voiceASRPatch); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if pushCatsDirty {
		if _, err := h.SetPushCategories(pushCatsVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if quotaAlertsDirty {
		if err := h.SetQuotaAlertsConfig(quotaAlertsVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hasDefModel || len(defPerHarness) > 0 {
		if err := h.SetDefaultModels(nextDefModel, nextPerHarness); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
		mutatedBots = true
	}
	for _, bid := range botOrder {
		if _, err := h.UpdateBot(bid, *botPatches[bid]); err != nil {
			return nil, "", false, false, err
		}
		mutatedBots = true
	}
	if globalSC != nil {
		if err := h.SetSessionContextConfig(globalSC); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if memPatch != nil {
		if err := h.SetMemoryConfig(*memPatch); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	if hp, ok := hostPatches[""]; ok {
		if hp.NodeName != nil {
			if err := h.SetNodeName(*hp.NodeName); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.PriorityTier != nil || hp.PriorityWeight != nil {
			if err := h.SetNodePriority(hp.PriorityTier, hp.PriorityWeight); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.Permissions != nil {
			if err := h.SetNodePermissions(*hp.Permissions); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.MaxPermissionMode != nil {
			if err := h.SetNodeMaxPermissionMode(*hp.MaxPermissionMode); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.AllowPeerView != nil || hp.AllowPeerControl != nil {
			if _, err := h.SetDesktopSharing(hp.AllowPeerView, hp.AllowPeerControl); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.AllowPeerIntranet != nil {
			if _, err := h.SetIntranetAllowPeerAccess(hp.AllowPeerIntranet); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.LocalAsr != nil {
			if err := h.SetHostLocalASRConfig(*hp.LocalAsr); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.LocalEmbed != nil {
			if err := h.SetHostLocalEmbedConfig(*hp.LocalEmbed); err != nil {
				return nil, "", false, false, err
			}
		}
		if hp.Update != nil {
			if err := h.applyUpdateConfigPatch(*hp.Update); err != nil {
				return nil, "", false, false, err
			}
		}
		mutatedSettings = true
	}
	if hasUserMD {
		if err := h.SetSharedUserMD(userMDVal); err != nil {
			return nil, "", false, false, err
		}
		mutatedSettings = true
	}
	batchEnded = true
	if flushErr := h.cfgPersist.endBatch(); flushErr != nil {
		return nil, "", false, false, fmt.Errorf("save config: %w", flushErr)
	}
	summary = buildAppliedSettingsSummary(resolved)
	if hasUserMD {
		if st := EvaluateSharedUserMD(userMDVal); st.OverLimit {
			summary += fmt.Sprintf("\nWarning: _shared/USER.md is %d chars (recommended <= %d, ~%d tokens). Full content is injected into every engine and subtask; consider trimming.", st.Chars, st.RecommendedMax, st.EstimatedTokens)
		}
	}
	return resolved, summary, mutatedBots, mutatedSettings, nil
}
func applyMemorySettingPatch(mp *MemoryConfigPatch, key string, val any) {
	switch key {
	case "memory.enabled":
		b := val.(bool)
		mp.Enabled = &b
	case "memory.coexistence":
		s := val.(string)
		mp.Coexistence = &s
	case "memory.snapshotMaxChars":
		n := val.(int)
		mp.SnapshotMaxChars = &n
	case "memory.disableClaudeAutoMemory":
		b := val.(bool)
		mp.DisableClaudeAutoMemory = &b
	case "memory.dream.enabled":
		zzIf(mp.Dream == nil, func() { mp.Dream = &MemoryDreamConfigPatch{} })
		b := val.(bool)
		mp.Dream.Enabled = &b
	case "memory.dream.dailyAt":
		zzIf(mp.Dream == nil, func() { mp.Dream = &MemoryDreamConfigPatch{} })
		s := val.(string)
		mp.Dream.DailyAt = &s
	case "memory.dream.model":
		zzIf(mp.Dream == nil, func() { mp.Dream = &MemoryDreamConfigPatch{} })
		s := val.(string)
		mp.Dream.Model = &s
	case "memory.dream.minNewMessages":
		zzIf(mp.Dream == nil, func() { mp.Dream = &MemoryDreamConfigPatch{} })
		n := val.(int)
		mp.Dream.MinNewMessages = &n
	case "memory.embedding.mode":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		if mode := strings.ToLower(strings.TrimSpace(val.(string))); mode == "off" {
			f := false
			mp.Embedding.Enabled = &f
		} else {
			t := true
			mp.Embedding.Enabled, mp.Embedding.Provider = &t, &mode
		}
	case "memory.embedding.enabled":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		b := val.(bool)
		mp.Embedding.Enabled = &b
	case "memory.embedding.provider":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.Provider = &s
	case "memory.embedding.localModel":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.LocalModel = &s
	case "memory.embedding.preferredHost":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.PreferredHost = &s
	case "memory.embedding.idleTimeoutSec":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		n := val.(int)
		mp.Embedding.IdleTimeoutSec = &n
	case "memory.embedding.mirrorUrl":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.MirrorURL = &s
	case "memory.embedding.baseUrl":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.BaseURL = &s
	case "memory.embedding.model":
		zzIf(mp.Embedding == nil, func() { mp.Embedding = &MemoryEmbedConfigPatch{} })
		s := val.(string)
		mp.Embedding.Model = &s
	}
}
func applyBackgroundModelSettingField(p *BackgroundModelConfigPatch, field string, val any) {
	s := val.(string)
	switch field {
	case "provider":
		p.Provider = &s
	case "harness":
		p.Harness = &s
	case "model":
		p.Model = &s
	case "baseUrl":
		p.BaseURL = &s
	}
}
func applyVoiceASRSettingField(p *VoiceASRConfigPatch, field string, val any) {
	s := val.(string)
	switch field {
	case "provider":
		p.Provider = &s
	case "localModel":
		p.LocalModel = &s
	case "preferredHost":
		p.PreferredHost = &s
	case "baseUrl":
		p.BaseURL = &s
	case "model":
		p.Model = &s
	}
}
func parseCardVocabularyTerms(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	}) {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return config.NormalizeVoiceVocabulary(out)
}
func applyUpdateSettingField(up *update.ConfigPatch, key string, val any) {
	switch key {
	case "update.autoCheck":
		b := val.(bool)
		up.AutoCheck = &b
	case "update.autoApply":
		b := val.(bool)
		up.AutoApply = &b
	case "update.autoFollowPeers":
		b := val.(bool)
		up.AutoFollowPeers = &b
	case "update.interval":
		s := val.(string)
		up.Interval = &s
	case "update.channel":
		s := val.(string)
		up.Channel = &s
	case "update.proxy":
		s := val.(string)
		up.Proxy = &s
	}
}
func buildAppliedSettingsSummary(items []state.ChatCardSetting) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) == 2 {
		k0, k1 := items[0].Key, items[1].Key
		if (k0 == "desktop.harness" && k1 == "desktop.model") || (k0 == "subagent.harness" && k1 == "subagent.model") || (k0 == "defaults.harness" && k1 == "defaults.model") || (k0 == "bot.harness" && k1 == "bot.model") || (k0 == "bot.subagentHarness" && k1 == "bot.subagentModel") {
			hStr, _ := items[0].Applied.(string)
			mStr, _ := items[1].Applied.(string)
			if hStr != "" && mStr != "" {
				return hStr + " / " + mStr
			}
			if mStr != "" {
				return mStr
			}
			if hStr != "" {
				return hStr
			}
		}
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		valText := formatSettingValueSummary(item.Applied)
		if len(items) == 1 {
			parts = append(parts, valText)
			continue
		}
		parts = append(parts, item.Key+"="+valText)
	}
	return strings.Join(parts, ", ")
}
