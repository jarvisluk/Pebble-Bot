package config

import (
	"cmp"
	"maps"
	"sort"
	"strconv"
	"strings"
)

// PortableBotFieldDigests computes deterministic per-field digests for all
// portable fields of a BotConfig so offline edits on different fields can be
// tracked with independent timestamps and merged field-by-field without LWW
// clobbering unrelated fields.
func PortableBotFieldDigests(b BotConfig) map[string]string {
	out := make(map[string]string, 32)
	out["name"] = strings.TrimSpace(b.Name)
	tag, _ := NormalizeBotTag(b.Tag)
	out["tag"] = tag
	out["description"] = b.Description
	out["avatar"] = b.Avatar
	out["color"] = b.Color
	out["harness"] = portableBotHarness(b)
	out["model"] = portableBotModel(b)
	opts := SanitizePortableModelOptions(b.ModelOptions)
	out["modelOptions"] = portableDigestHex(opts, 8)
	for k, v := range opts {
		out["modelOptions."+k] = v
	}
	out["subagentHarness"] = strings.TrimSpace(b.SubagentHarness)
	out["subagentModel"] = strings.TrimSpace(b.SubagentModel)
	out["privateSessions"] = strconv.FormatBool(b.PrivateSessions)
	out["workspaceSandbox"] = strconv.FormatBool(b.WorkspaceSandbox)
	dt, _ := NormalizeDesktopTarget(b.DesktopTarget)
	out["desktopTarget"] = dt
	pt, ptErr := NormalizeProjectTarget(b.ProjectTarget)
	if ptErr != nil {
		pt = ""
	}
	out["projectTarget"] = pt
	out["allowedProjects"] = portableDigestHex(SanitizePortableAllowedProjects(b.AllowedProjects), 8)
	out["envRefs"] = portableDigestHex(SanitizePortableEnvRefs(b.EnvRefs), 8)
	out["mcpAllow"] = portableDigestHex(SanitizePortableMCPPolicyList(b.MCPAllow), 8)
	out["mcpDeny"] = portableDigestHex(SanitizePortableMCPPolicyList(b.MCPDeny), 8)
	out["requiresBins"] = portableDigestHex(SanitizePortableBins(b.RequiresBins), 8)
	out["setupCommand"] = strings.TrimSpace(b.SetupCommand)
	out["autoApprove"] = formatOptBoolDigest(b.AutoApprove)
	out["permissionMode"] = portableBotPermissionMode(b)
	out["timeoutSec"] = strconv.Itoa(portableBotTimeoutSec(b))
	out["browserMode"] = sanitizePortableBrowserMode(b.BrowserMode)
	out["coordinatorCanApprove"] = formatOptBoolDigest(b.CoordinatorCanApprove)
	out["sessionContext"] = portableDigestHex(ExportPortableSessionContext(b.SessionContext), 8)
	scheds := SanitizePortableSchedules(b.Schedules)
	out["schedules"] = portableDigestHex(scheds, 8)
	return out
}

// PortableSettingsFieldDigests computes deterministic per-field digests for
// composite global settings so concurrent offline edits to different sub-fields
// (e.g. one host changes defaultModels["claude"], another changes
// defaultModels["codex"], or one changes sessionContext.showContextStats while
// another changes sessionContext.autoCompactThresholdPct) merge cleanly without
// clobbering each other.
func PortableSettingsFieldDigests(cfg *HubConfig) map[string]string {
	if cfg == nil {
		return nil
	}
	out := make(map[string]string, 48)
	out["defaultModel"] = strings.TrimSpace(cfg.DefaultModel)
	for k, v := range SanitizePortableDefaultModels(cfg.DefaultModels) {
		out["defaultModels."+k] = v
	}
	out["desktopHarness"] = strings.TrimSpace(cfg.DesktopHarness)
	out["desktopModel"] = strings.TrimSpace(cfg.DesktopModel)
	out["subagentHarness"] = strings.TrimSpace(cfg.SubagentHarness)
	out["subagentModel"] = strings.TrimSpace(cfg.SubagentModel)
	out["mcpAllow"] = portableDigestHex(SanitizePortableMCPPolicyList(cfg.MCPAllow), 8)
	out["mcpDeny"] = portableDigestHex(SanitizePortableMCPPolicyList(cfg.MCPDeny), 8)
	if cfg.Mesh != nil {
		out["meshSchedule.deviceOrder"] = portableDigestHex(sanitizeScheduleDeviceIDs(cfg.Mesh.DeviceOrder), 8)
		out["meshSchedule.onDemandDevices"] = portableDigestHex(sanitizeScheduleDeviceIDs(cfg.Mesh.OnDemandDevices), 8)
	}
	if sc := ExportPortableSessionContext(cfg.SessionContext); sc != nil {
		out["sessionContext.autoRotate"] = formatOptBoolDigest(sc.AutoRotate)
		out["sessionContext.recentMessages"] = formatOptIntDigest(sc.RecentMessages)
		out["sessionContext.minRotateTokens"] = strconv.Itoa(sc.MinRotateTokens)
		out["sessionContext.seedMaxChars"] = strconv.Itoa(sc.SeedMaxChars)
		out["sessionContext.fallbackTTLSec"] = strconv.Itoa(sc.FallbackTTLSec)
		out["sessionContext.showContextStats"] = formatOptBoolDigest(sc.ShowContextStats)
		out["sessionContext.contextWindowTokens"] = strconv.Itoa(sc.ContextWindowTokens)
		out["sessionContext.autoCompactThresholdPct"] = strconv.Itoa(sc.AutoCompactThresholdPct)
		out["sessionContext.compactionMode"] = sc.CompactionMode
		out["sessionContext.minCompactGrowthTokens"] = strconv.Itoa(sc.MinCompactGrowthTokens)
		out["sessionContext.softCompactThresholdPct"] = strconv.Itoa(sc.SoftCompactThresholdPct)
		out["sessionContext.idleCompactGraceSec"] = strconv.Itoa(sc.IdleCompactGraceSec)
		for k, v := range sc.HarnessAutoRotate {
			out["sessionContext.harnessAutoRotate."+k] = strconv.FormatBool(v)
		}
		for k, v := range sc.HarnessDefaultTTLSec {
			out["sessionContext.harnessDefaultTTLSec."+k] = strconv.Itoa(v)
		}
	}
	if cfg.Memory != nil {
		out["memory.enabled"] = formatOptBoolDigest(cfg.Memory.Enabled)
		out["memory.coexistence"] = cfg.Memory.EffectiveCoexistence()
		out["memory.snapshotMaxChars"] = strconv.Itoa(cfg.Memory.SnapshotMaxChars)
		out["memory.disableClaudeAutoMemory"] = formatOptBoolDigest(cfg.Memory.DisableClaudeAutoMemory)
		if cfg.Memory.Dream != nil {
			out["memory.dream.enabled"] = formatOptBoolDigest(cfg.Memory.Dream.Enabled)
			out["memory.dream.dailyAt"] = strings.TrimSpace(cfg.Memory.Dream.DailyAt)
			out["memory.dream.model"] = strings.TrimSpace(cfg.Memory.Dream.Model)
			out["memory.dream.minNewMessages"] = strconv.Itoa(cfg.Memory.Dream.MinNewMessages)
		}
	}
	if cfg.VaultSecurity != nil {
		out["vaultSecurity.vaultAutoLockSeconds"] = strconv.Itoa(cfg.VaultSecurity.VaultAutoLockSeconds)
		out["vaultSecurity.vaultLockOnSleep"] = strconv.FormatBool(cfg.VaultSecurity.EffectiveVaultLockOnSleep())
		out["vaultSecurity.clipboardClearSeconds"] = strconv.Itoa(cfg.VaultSecurity.ClipboardClearSeconds)
		out["vaultSecurity.requireBiometricAutofill"] = strconv.FormatBool(cfg.VaultSecurity.EffectiveRequireBiometricAutofill())
	}
	if u := NormalizeUIModeConfig(cfg.UIMode); u != nil {
		out["uiMode.mode"] = u.Mode
		out["uiMode.chatDetail"] = u.ChatDetail
		out["uiMode.explicitlyChosen"] = strconv.FormatBool(u.ExplicitlyChosen)
		out["uiMode.legacyAutoDetected"] = strconv.FormatBool(u.LegacyAutoDetected)
		for k, v := range u.ChatFlags {
			out["uiMode.chatFlags."+k] = strconv.FormatBool(v)
		}
		for k, v := range u.Categories {
			out["uiMode.categories."+k] = strconv.FormatBool(v)
		}
		for k, v := range u.NodeOverrides {
			out["uiMode.nodeOverrides."+k] = portableDigestHex(v, 8)
		}
	}
	if vp := exportPortableVoicePrefs(cfg.VoicePrefs); vp != nil {
		out["voicePrefs.language"] = vp.Language
		out["voicePrefs.polishEnabled"] = formatOptBoolDigest(vp.PolishEnabled)
		out["voicePrefs.customVocabulary"] = portableDigestHex(vp.CustomVocabulary, 8)
	}
	pc := cfg.Push.Categories
	out["pushCategories.bot"] = formatOptBoolDigest(pc.Bot)
	out["pushCategories.approvalsAndTakeover"] = formatOptBoolDigest(pc.ApprovalsAndTakeover)
	out["pushCategories.projectSync"] = formatOptBoolDigest(pc.ProjectSync)
	out["pushCategories.quota"] = formatOptBoolDigest(pc.Quota)
	out["pushCategories.systemAndMesh"] = formatOptBoolDigest(pc.SystemAndMesh)
	return out
}

func formatOptBoolDigest(v *bool) string {
	if v == nil {
		return "nil"
	}
	if *v {
		return "true"
	}
	return "false"
}

func formatOptIntDigest(v *int) string {
	if v == nil {
		return "nil"
	}
	return strconv.Itoa(*v)
}

// ReconcileFieldMeta compares current per-field digests against previously
// observed digests and bumps FieldUpdatedAt ONLY for fields whose values
// actually changed (or were added/deleted), leaving untouched fields with
// their original timestamps.
func ReconcileFieldMeta(prevDigests, prevUpdatedAt, curDigests map[string]string, fallbackBaseTS, nowStr string) (nextDigests, nextUpdatedAt map[string]string, changed bool) {
	nextDigests = maps.Clone(curDigests)
	nextUpdatedAt = maps.Clone(prevUpdatedAt)
	if nextUpdatedAt == nil {
		nextUpdatedAt = make(map[string]string, len(curDigests))
	}
	fallbackBaseTS = strings.TrimSpace(fallbackBaseTS)
	nowStr = strings.TrimSpace(nowStr)

	if len(prevDigests) == 0 {
		// Initial observation: seed field timestamps from existing fallbackBaseTS
		// without treating baseline fields as freshly modified.
		for k := range curDigests {
			if strings.TrimSpace(nextUpdatedAt[k]) == "" && fallbackBaseTS != "" {
				nextUpdatedAt[k] = fallbackBaseTS
			}
		}
		return nextDigests, nextUpdatedAt, len(curDigests) > 0
	}

	for k, curVal := range curDigests {
		prevVal, existed := prevDigests[k]
		if !existed || prevVal != curVal {
			if nowStr != "" {
				nextUpdatedAt[k] = nowStr
			}
			changed = true
		} else if strings.TrimSpace(nextUpdatedAt[k]) == "" && fallbackBaseTS != "" {
			nextUpdatedAt[k] = fallbackBaseTS
		}
	}
	for k := range prevDigests {
		if _, exists := curDigests[k]; !exists {
			if nowStr != "" {
				nextUpdatedAt[k] = nowStr
			}
			changed = true
		}
	}
	return nextDigests, nextUpdatedAt, changed
}

func maxPortableTS(timestamps ...string) string {
	best := ""
	for _, ts := range timestamps {
		ts = strings.TrimSpace(ts)
		if ts == "" {
			continue
		}
		if best == "" {
			best = ts
			continue
		}
		if c, ok := comparePortableTimes(ts, best); ok {
			if c > 0 {
				best = ts
			}
		} else if ts > best {
			best = ts
		}
	}
	return best
}

func pickFieldTS(fieldMap map[string]string, key, fallback string) string {
	if fieldMap != nil {
		if ts := strings.TrimSpace(fieldMap[key]); ts != "" {
			return ts
		}
	}
	return strings.TrimSpace(fallback)
}

func fieldRemoteWins(remTS, locTS, remHost, locHost, remTie, locTie string) (wins bool, winTS string) {
	remTS = strings.TrimSpace(remTS)
	locTS = strings.TrimSpace(locTS)
	if remTS == "" && locTS == "" {
		return false, ""
	}
	if locTS == "" {
		return true, remTS
	}
	if remTS == "" {
		return false, locTS
	}
	if isRemoteNewerWithTie(remTS, locTS, remHost, locHost, remTie, locTie) {
		return true, remTS
	}
	return false, locTS
}

func applyPortableDefaultModelsFieldLevel(
	localModel string,
	localModels map[string]string,
	localAt string,
	localFieldTS map[string]string,
	remoteModel *string,
	remoteModels *map[string]string,
	remoteAt string,
	remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (string, map[string]string, string, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 {
		return applyPortableDefaultModels(localModel, localModels, localAt, remoteModel, remoteModels, remoteAt, remoteHost, localHost)
	}
	curModel := strings.TrimSpace(localModel)
	curModels := make(map[string]string, len(localModels))
	for k, v := range localModels {
		if nk, nv := strings.TrimSpace(k), strings.TrimSpace(v); nk != "" && nv != "" {
			curModels[nk] = nv
		}
	}

	nextModel := curModel
	maxTS := maxPortableTS(localAt, remoteAt)
	if remoteModel != nil {
		rm := strings.TrimSpace(*remoteModel)
		if ValidateModelID(rm) == nil && !ContainsEnvRef(rm) && !ContainsEnvRef(localModel) {
			locTS := pickFieldTS(localFieldTS, "defaultModel", localAt)
			remTS := pickFieldTS(remoteFieldTS, "defaultModel", remoteAt)
			wins, winTS := fieldRemoteWins(remTS, locTS, remoteHost, localHost, rm, curModel)
			if wins {
				nextModel = rm
			}
			if winTS != "" {
				mergedFieldTS["defaultModel"] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
	}

	nextModels := make(map[string]string, len(curModels)+4)
	if remoteModels != nil {
		remSan := SanitizePortableDefaultModels(*remoteModels)
		allKeys := make(map[string]struct{}, len(curModels)+len(remSan))
		for k := range curModels {
			allKeys[k] = struct{}{}
		}
		for k := range remSan {
			allKeys[k] = struct{}{}
		}
		for k := range allKeys {
			if ContainsEnvRef(curModels[k]) {
				nextModels[k] = curModels[k]
				continue
			}
			fk := "defaultModels." + k
			locVal := curModels[k]
			remVal := remSan[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && locVal != "" {
				locTS = strings.TrimSpace(localAt)
			}
			if remTS == "" && remVal != "" {
				remTS = strings.TrimSpace(remoteAt)
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remoteHost, localHost, remVal, locVal)
			chosen := locVal
			if wins {
				chosen = remVal
			}
			if chosen != "" {
				nextModels[k] = chosen
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
	} else {
		for k, v := range curModels {
			nextModels[k] = v
		}
	}
	if len(nextModels) == 0 {
		nextModels = nil
	}
	if len(curModels) == 0 {
		curModels = nil
	}
	changed := curModel != nextModel || !maps.Equal(curModels, nextModels) || strings.TrimSpace(localAt) != maxTS
	return nextModel, nextModels, maxTS, changed
}

func applyPortableWorkerFieldLevel(
	prefix string,
	localHarness, localModel, localAt string,
	localFieldTS map[string]string,
	remoteHarness, remoteModel *string,
	remoteAt string,
	remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (string, string, string, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 {
		return applyPortableDesktopWorker(localHarness, localModel, localAt, remoteHarness, remoteModel, remoteAt, remoteHost, localHost)
	}
	curH, curM := strings.TrimSpace(localHarness), strings.TrimSpace(localModel)
	nextH, nextM := curH, curM
	maxTS := maxPortableTS(localAt, remoteAt)
	if remoteHarness != nil {
		rh := strings.TrimSpace(*remoteHarness)
		if !ContainsEnvRef(rh) && !ContainsEnvRef(localHarness) {
			hk := prefix + "Harness"
			wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, hk, remoteAt), pickFieldTS(localFieldTS, hk, localAt), remoteHost, localHost, rh, curH)
			if wins {
				nextH = rh
			}
			if winTS != "" {
				mergedFieldTS[hk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
	}
	if remoteModel != nil {
		rm := strings.TrimSpace(*remoteModel)
		if ValidateModelID(rm) == nil && !ContainsEnvRef(rm) && !ContainsEnvRef(localModel) {
			mk := prefix + "Model"
			wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, mk, remoteAt), pickFieldTS(localFieldTS, mk, localAt), remoteHost, localHost, rm, curM)
			if wins {
				nextM = rm
			}
			if winTS != "" {
				mergedFieldTS[mk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
	}
	changed := curH != nextH || curM != nextM || strings.TrimSpace(localAt) != maxTS
	return nextH, nextM, maxTS, changed
}

func seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS map[string]string, prefix string) {
	if mergedFieldTS == nil || len(remoteFieldTS) == 0 {
		return
	}
	for k, ts := range remoteFieldTS {
		if strings.HasPrefix(k, prefix) {
			if ts = strings.TrimSpace(ts); ts != "" {
				mergedFieldTS[k] = ts
			}
		}
	}
}

func applyPortableSessionContextFieldLevel(
	dst, src *SessionContextConfig,
	localFieldTS, remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (*SessionContextConfig, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 {
		next, changed := applyPortableSessionContext(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "sessionContext.")
		}
		return next, changed
	}
	cleanSrc := ExportPortableSessionContext(src)
	if cleanSrc == nil || ValidateSessionContextConfig(cleanSrc) != nil {
		return dst, false
	}
	cur := ExportPortableSessionContext(dst)
	if cur == nil {
		next, changed := applyPortableSessionContext(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "sessionContext.")
		}
		return next, changed
	}
	locAt := strings.TrimSpace(cur.UpdatedAt)
	remAt := strings.TrimSpace(cleanSrc.UpdatedAt)
	next := ExportPortableSessionContext(cur)
	maxTS := maxPortableTS(locAt, remAt)

	pick := func(field, remTie, locTie string) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, locAt), remoteHost, localHost, remTie, locTie)
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}
	if pick("sessionContext.autoRotate", formatOptBoolDigest(cleanSrc.AutoRotate), formatOptBoolDigest(cur.AutoRotate)) {
		next.AutoRotate = cloneBoolPtr(cleanSrc.AutoRotate)
	}
	if pick("sessionContext.recentMessages", formatOptIntDigest(cleanSrc.RecentMessages), formatOptIntDigest(cur.RecentMessages)) {
		if cleanSrc.RecentMessages != nil {
			v := *cleanSrc.RecentMessages
			next.RecentMessages = &v
		} else {
			next.RecentMessages = nil
		}
	}
	if pick("sessionContext.minRotateTokens", strconv.Itoa(cleanSrc.MinRotateTokens), strconv.Itoa(cur.MinRotateTokens)) {
		next.MinRotateTokens = cleanSrc.MinRotateTokens
	}
	if pick("sessionContext.seedMaxChars", strconv.Itoa(cleanSrc.SeedMaxChars), strconv.Itoa(cur.SeedMaxChars)) {
		next.SeedMaxChars = cleanSrc.SeedMaxChars
	}
	if pick("sessionContext.fallbackTTLSec", strconv.Itoa(cleanSrc.FallbackTTLSec), strconv.Itoa(cur.FallbackTTLSec)) {
		next.FallbackTTLSec = cleanSrc.FallbackTTLSec
	}
	if pick("sessionContext.showContextStats", formatOptBoolDigest(cleanSrc.ShowContextStats), formatOptBoolDigest(cur.ShowContextStats)) {
		next.ShowContextStats = cloneBoolPtr(cleanSrc.ShowContextStats)
	}
	if pick("sessionContext.contextWindowTokens", strconv.Itoa(cleanSrc.ContextWindowTokens), strconv.Itoa(cur.ContextWindowTokens)) {
		next.ContextWindowTokens = cleanSrc.ContextWindowTokens
	}
	if pick("sessionContext.autoCompactThresholdPct", strconv.Itoa(cleanSrc.AutoCompactThresholdPct), strconv.Itoa(cur.AutoCompactThresholdPct)) {
		next.AutoCompactThresholdPct = cleanSrc.AutoCompactThresholdPct
	}
	if pick("sessionContext.compactionMode", cleanSrc.CompactionMode, cur.CompactionMode) {
		next.CompactionMode = cleanSrc.CompactionMode
	}
	if pick("sessionContext.minCompactGrowthTokens", strconv.Itoa(cleanSrc.MinCompactGrowthTokens), strconv.Itoa(cur.MinCompactGrowthTokens)) {
		next.MinCompactGrowthTokens = cleanSrc.MinCompactGrowthTokens
	}
	if pick("sessionContext.softCompactThresholdPct", strconv.Itoa(cleanSrc.SoftCompactThresholdPct), strconv.Itoa(cur.SoftCompactThresholdPct)) {
		next.SoftCompactThresholdPct = cleanSrc.SoftCompactThresholdPct
	}
	if pick("sessionContext.idleCompactGraceSec", strconv.Itoa(cleanSrc.IdleCompactGraceSec), strconv.Itoa(cur.IdleCompactGraceSec)) {
		next.IdleCompactGraceSec = cleanSrc.IdleCompactGraceSec
	}

	// Merge HarnessAutoRotate map per key.
	if len(cur.HarnessAutoRotate) > 0 || len(cleanSrc.HarnessAutoRotate) > 0 {
		mergedMap := make(map[string]bool)
		keys := make(map[string]struct{})
		for k := range cur.HarnessAutoRotate {
			keys[k] = struct{}{}
		}
		for k := range cleanSrc.HarnessAutoRotate {
			keys[k] = struct{}{}
		}
		for k := range keys {
			fk := "sessionContext.harnessAutoRotate." + k
			lv, lok := cur.HarnessAutoRotate[k]
			rv, rok := cleanSrc.HarnessAutoRotate[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && lok {
				locTS = locAt
			}
			if remTS == "" && rok {
				remTS = remAt
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remoteHost, localHost, strconv.FormatBool(rv), strconv.FormatBool(lv))
			if wins {
				if rok {
					mergedMap[k] = rv
				}
			} else if lok {
				mergedMap[k] = lv
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
		if len(mergedMap) > 0 {
			next.HarnessAutoRotate = mergedMap
		} else {
			next.HarnessAutoRotate = nil
		}
	}

	// Merge HarnessDefaultTTLSec map per key.
	if len(cur.HarnessDefaultTTLSec) > 0 || len(cleanSrc.HarnessDefaultTTLSec) > 0 {
		mergedMap := make(map[string]int)
		keys := make(map[string]struct{})
		for k := range cur.HarnessDefaultTTLSec {
			keys[k] = struct{}{}
		}
		for k := range cleanSrc.HarnessDefaultTTLSec {
			keys[k] = struct{}{}
		}
		for k := range keys {
			fk := "sessionContext.harnessDefaultTTLSec." + k
			lv, lok := cur.HarnessDefaultTTLSec[k]
			rv, rok := cleanSrc.HarnessDefaultTTLSec[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && lok {
				locTS = locAt
			}
			if remTS == "" && rok {
				remTS = remAt
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remoteHost, localHost, strconv.Itoa(rv), strconv.Itoa(lv))
			if wins {
				if rok && rv > 0 {
					mergedMap[k] = rv
				}
			} else if lok && lv > 0 {
				mergedMap[k] = lv
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
		if len(mergedMap) > 0 {
			next.HarnessDefaultTTLSec = mergedMap
		} else {
			next.HarnessDefaultTTLSec = nil
		}
	}

	next.UpdatedAt = maxTS
	if ValidateSessionContextConfig(next) != nil {
		return applyPortableSessionContext(dst, src, remoteHost, localHost)
	}
	if sessionContextEqual(cur, next) {
		return dst, false
	}
	return next, true
}

func applyPortableMemoryFieldLevel(
	dst *MemoryConfig,
	src *PortableMemoryConfig,
	localFieldTS, remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (*MemoryConfig, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 || dst == nil || src == nil {
		next, changed := applyPortableMemory(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "memory.")
		}
		return next, changed
	}
	next := cloneMemoryConfigPlan(dst)
	locAt := strings.TrimSpace(dst.UpdatedAt)
	remAt := strings.TrimSpace(src.UpdatedAt)
	maxTS := maxPortableTS(locAt, remAt)

	pick := func(field, remTie, locTie string) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, locAt), remoteHost, localHost, remTie, locTie)
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}

	if src.Enabled != nil && pick("memory.enabled", formatOptBoolDigest(src.Enabled), formatOptBoolDigest(dst.Enabled)) {
		next.Enabled = cloneBoolPtr(src.Enabled)
	}
	if c, err := NormalizeMemoryCoexistence(src.Coexistence); err == nil && src.Coexistence != "" {
		if pick("memory.coexistence", c, dst.EffectiveCoexistence()) {
			next.Coexistence = c
		}
	}
	if src.SnapshotMaxChars > 0 && pick("memory.snapshotMaxChars", strconv.Itoa(src.SnapshotMaxChars), strconv.Itoa(dst.SnapshotMaxChars)) {
		next.SnapshotMaxChars = src.SnapshotMaxChars
	}
	if src.DisableClaudeAutoMemory != nil && pick("memory.disableClaudeAutoMemory", formatOptBoolDigest(src.DisableClaudeAutoMemory), formatOptBoolDigest(dst.DisableClaudeAutoMemory)) {
		next.DisableClaudeAutoMemory = cloneBoolPtr(src.DisableClaudeAutoMemory)
	}
	if src.Dream != nil {
		if next.Dream == nil {
			next.Dream = &MemoryDreamConfig{}
		}
		var locDreamEnabled *bool
		var locDailyAt, locModel string
		var locMinMsgs int
		if dst.Dream != nil {
			locDreamEnabled = dst.Dream.Enabled
			locDailyAt = strings.TrimSpace(dst.Dream.DailyAt)
			locModel = strings.TrimSpace(dst.Dream.Model)
			locMinMsgs = dst.Dream.MinNewMessages
		}
		if src.Dream.Enabled != nil && pick("memory.dream.enabled", formatOptBoolDigest(src.Dream.Enabled), formatOptBoolDigest(locDreamEnabled)) {
			next.Dream.Enabled = cloneBoolPtr(src.Dream.Enabled)
		}
		if pick("memory.dream.dailyAt", strings.TrimSpace(src.Dream.DailyAt), locDailyAt) {
			next.Dream.DailyAt = strings.TrimSpace(src.Dream.DailyAt)
		}
		if !ContainsEnvRef(locModel) && pick("memory.dream.model", strings.TrimSpace(src.Dream.Model), locModel) {
			next.Dream.Model = strings.TrimSpace(src.Dream.Model)
		}
		if pick("memory.dream.minNewMessages", strconv.Itoa(src.Dream.MinNewMessages), strconv.Itoa(locMinMsgs)) {
			next.Dream.MinNewMessages = src.Dream.MinNewMessages
		}
	}
	next.UpdatedAt = maxTS

	// Reuse existing embedding merge logic (which already has its own UpdatedAt).
	if src.Embedding != nil {
		embMerged, _ := applyPortableMemory(next, &PortableMemoryConfig{Embedding: src.Embedding, UpdatedAt: next.UpdatedAt}, remoteHost, localHost)
		if embMerged != nil {
			next.Embedding = embMerged.Embedding
		}
	}

	if memoryConfigEqual(dst, next) {
		return dst, false
	}
	return next, true
}

func applyPortableVaultSecurityFieldLevel(
	dst *VaultSecurityConfig,
	src *PortableVaultSecurity,
	localFieldTS, remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (*VaultSecurityConfig, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 || dst == nil || src == nil {
		next, changed := applyPortableVaultSecurity(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "vaultSecurity.")
		}
		return next, changed
	}
	in, ok := sanitizePortableVaultSecurity(src)
	if !ok {
		return dst, false
	}
	locAt := strings.TrimSpace(dst.UpdatedAt)
	remAt := strings.TrimSpace(in.UpdatedAt)
	maxTS := maxPortableTS(locAt, remAt)
	next := CloneVaultSecurityConfig(dst)
	remHost := cmp.Or(in.UpdatedBy, strings.TrimSpace(remoteHost))
	locHost := cmp.Or(strings.TrimSpace(dst.UpdatedBy), strings.TrimSpace(localHost))

	pick := func(field, remTie, locTie string) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, locAt), remHost, locHost, remTie, locTie)
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}
	if pick("vaultSecurity.vaultAutoLockSeconds", strconv.Itoa(in.VaultAutoLockSeconds), strconv.Itoa(dst.VaultAutoLockSeconds)) {
		next.VaultAutoLockSeconds = in.VaultAutoLockSeconds
	}
	if pick("vaultSecurity.vaultLockOnSleep", strconv.FormatBool(in.EffectiveVaultLockOnSleep()), strconv.FormatBool(dst.EffectiveVaultLockOnSleep())) {
		v := in.EffectiveVaultLockOnSleep()
		next.VaultLockOnSleep = &v
	}
	if pick("vaultSecurity.clipboardClearSeconds", strconv.Itoa(in.ClipboardClearSeconds), strconv.Itoa(dst.ClipboardClearSeconds)) {
		next.ClipboardClearSeconds = in.ClipboardClearSeconds
	}
	if pick("vaultSecurity.requireBiometricAutofill", strconv.FormatBool(in.EffectiveRequireBiometricAutofill()), strconv.FormatBool(dst.EffectiveRequireBiometricAutofill())) {
		v := in.EffectiveRequireBiometricAutofill()
		next.RequireBiometricAutofill = &v
	}
	next.UpdatedAt = maxTS
	if next.UpdatedAt == remAt && remHost != "" {
		next.UpdatedBy = remHost
	}
	if dst.VaultAutoLockSeconds == next.VaultAutoLockSeconds &&
		dst.EffectiveVaultLockOnSleep() == next.EffectiveVaultLockOnSleep() &&
		dst.ClipboardClearSeconds == next.ClipboardClearSeconds &&
		dst.EffectiveRequireBiometricAutofill() == next.EffectiveRequireBiometricAutofill() &&
		locAt == next.UpdatedAt &&
		strings.TrimSpace(dst.UpdatedBy) == strings.TrimSpace(next.UpdatedBy) {
		return dst, false
	}
	return next, true
}

func applyPortableUIModeFieldLevel(
	dst *UIModeConfig,
	src *PortableUIMode,
	localFieldTS, remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (*UIModeConfig, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 || dst == nil || src == nil {
		next, changed := applyPortableUIMode(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "uiMode.")
		}
		return next, changed
	}
	in := NormalizeUIModeConfig(&UIModeConfig{
		Mode:               src.Mode,
		ChatDetail:         src.ChatDetail,
		ChatFlags:          src.ChatFlags,
		Categories:         src.Categories,
		NodeOverrides:      src.NodeOverrides,
		ExplicitlyChosen:   src.ExplicitlyChosen,
		LegacyAutoDetected: src.LegacyAutoDetected,
		UpdatedAt:          src.UpdatedAt,
		UpdatedBy:          src.UpdatedBy,
	})
	if in == nil {
		return dst, false
	}
	cur := NormalizeUIModeConfig(dst)
	locAt := strings.TrimSpace(cur.UpdatedAt)
	remAt := strings.TrimSpace(in.UpdatedAt)
	maxTS := maxPortableTS(locAt, remAt)
	remHost := cmp.Or(strings.TrimSpace(in.UpdatedBy), strings.TrimSpace(remoteHost))
	locHost := cmp.Or(strings.TrimSpace(cur.UpdatedBy), strings.TrimSpace(localHost))
	next := CloneUIModeConfig(cur)

	pick := func(field, remTie, locTie string) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, locAt), remHost, locHost, remTie, locTie)
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}
	if pick("uiMode.mode", in.Mode, cur.Mode) {
		next.Mode = in.Mode
	}
	if pick("uiMode.chatDetail", in.ChatDetail, cur.ChatDetail) {
		next.ChatDetail = in.ChatDetail
	}
	if pick("uiMode.explicitlyChosen", strconv.FormatBool(in.ExplicitlyChosen), strconv.FormatBool(cur.ExplicitlyChosen)) {
		next.ExplicitlyChosen = in.ExplicitlyChosen
	}
	if pick("uiMode.legacyAutoDetected", strconv.FormatBool(in.LegacyAutoDetected), strconv.FormatBool(cur.LegacyAutoDetected)) {
		next.LegacyAutoDetected = in.LegacyAutoDetected
	}
	// Merge ChatFlags per key.
	if len(cur.ChatFlags) > 0 || len(in.ChatFlags) > 0 {
		merged := make(map[string]bool)
		keys := make(map[string]struct{})
		for k := range cur.ChatFlags {
			keys[k] = struct{}{}
		}
		for k := range in.ChatFlags {
			keys[k] = struct{}{}
		}
		for k := range keys {
			fk := "uiMode.chatFlags." + k
			lv, lok := cur.ChatFlags[k]
			rv, rok := in.ChatFlags[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && lok {
				locTS = locAt
			}
			if remTS == "" && rok {
				remTS = remAt
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remHost, locHost, strconv.FormatBool(rv), strconv.FormatBool(lv))
			if wins {
				if rok {
					merged[k] = rv
				}
			} else if lok {
				merged[k] = lv
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
		next.ChatFlags = merged
	}
	// Merge Categories per key.
	if len(cur.Categories) > 0 || len(in.Categories) > 0 {
		merged := make(map[string]bool)
		keys := make(map[string]struct{})
		for k := range cur.Categories {
			keys[k] = struct{}{}
		}
		for k := range in.Categories {
			keys[k] = struct{}{}
		}
		for k := range keys {
			fk := "uiMode.categories." + k
			lv, lok := cur.Categories[k]
			rv, rok := in.Categories[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && lok {
				locTS = locAt
			}
			if remTS == "" && rok {
				remTS = remAt
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remHost, locHost, strconv.FormatBool(rv), strconv.FormatBool(lv))
			if wins {
				if rok {
					merged[k] = rv
				}
			} else if lok {
				merged[k] = lv
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
		next.Categories = merged
	}
	// Merge NodeOverrides per node key.
	if len(cur.NodeOverrides) > 0 || len(in.NodeOverrides) > 0 {
		merged := make(map[string]UIModeNodeOverride)
		keys := make(map[string]struct{})
		for k := range cur.NodeOverrides {
			keys[k] = struct{}{}
		}
		for k := range in.NodeOverrides {
			keys[k] = struct{}{}
		}
		for k := range keys {
			fk := "uiMode.nodeOverrides." + k
			lv, lok := cur.NodeOverrides[k]
			rv, rok := in.NodeOverrides[k]
			locTS := pickFieldTS(localFieldTS, fk, "")
			remTS := pickFieldTS(remoteFieldTS, fk, "")
			if locTS == "" && lok {
				locTS = locAt
			}
			if remTS == "" && rok {
				remTS = remAt
			}
			wins, winTS := fieldRemoteWins(remTS, locTS, remHost, locHost, portableDigestHex(rv, 8), portableDigestHex(lv, 8))
			if wins {
				if rok {
					merged[k] = rv
				}
			} else if lok {
				merged[k] = lv
			}
			if winTS != "" {
				mergedFieldTS[fk] = winTS
				maxTS = maxPortableTS(maxTS, winTS)
			}
		}
		next.NodeOverrides = merged
	}

	next.UpdatedAt = maxTS
	if next.UpdatedAt == remAt && remHost != "" {
		next.UpdatedBy = remHost
	}
	normNext := NormalizeUIModeConfig(next)
	if portableDigestHex(cur, 8) == portableDigestHex(normNext, 8) && cur.UpdatedAt == normNext.UpdatedAt {
		return dst, false
	}
	return CloneUIModeConfig(normNext), true
}

func applyPortableVoicePrefsFieldLevel(
	dst, src *VoicePrefsConfig,
	localFieldTS, remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (*VoicePrefsConfig, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 || dst == nil || src == nil {
		next, changed := applyPortableVoicePrefs(dst, src, remoteHost, localHost)
		if changed {
			seedMergedFieldTSFromRemotePrefix(mergedFieldTS, remoteFieldTS, "voicePrefs.")
		}
		return next, changed
	}
	cleanSrc := exportPortableVoicePrefs(src)
	if cleanSrc == nil || ValidateVoicePrefsConfig(cleanSrc) != nil {
		return dst, false
	}
	cur := exportPortableVoicePrefs(dst)
	locAt := strings.TrimSpace(cur.UpdatedAt)
	remAt := strings.TrimSpace(cleanSrc.UpdatedAt)
	maxTS := maxPortableTS(locAt, remAt)
	next := exportPortableVoicePrefs(cur)

	pick := func(field, remTie, locTie string) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, locAt), remoteHost, localHost, remTie, locTie)
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}
	if pick("voicePrefs.language", cleanSrc.Language, cur.Language) {
		next.Language = cleanSrc.Language
	}
	if pick("voicePrefs.polishEnabled", formatOptBoolDigest(cleanSrc.PolishEnabled), formatOptBoolDigest(cur.PolishEnabled)) {
		next.PolishEnabled = cloneBoolPtr(cleanSrc.PolishEnabled)
	}
	if pick("voicePrefs.customVocabulary", portableDigestHex(cleanSrc.CustomVocabulary, 8), portableDigestHex(cur.CustomVocabulary, 8)) {
		next.CustomVocabulary = NormalizeVoiceVocabulary(cleanSrc.CustomVocabulary)
	}
	next.UpdatedAt = maxTS
	if voicePrefsEqual(dst, next) {
		return dst, false
	}
	return next, true
}

func applyPortableMCPPolicyFieldLevel(
	localAllow, localDeny []string,
	localAt string,
	localFieldTS map[string]string,
	remoteAllow, remoteDeny []string,
	remoteAt string,
	remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) ([]string, []string, string, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 {
		return applyPortableMCPPolicy(localAllow, localDeny, localAt, remoteAllow, remoteDeny, remoteAt, remoteHost, localHost)
	}
	curAllow := SanitizePortableMCPPolicyList(localAllow)
	curDeny := SanitizePortableMCPPolicyList(localDeny)
	remAllow := SanitizePortableMCPPolicyList(remoteAllow)
	remDeny := SanitizePortableMCPPolicyList(remoteDeny)
	curAt, remAt := strings.TrimSpace(localAt), strings.TrimSpace(remoteAt)
	if len(remAllow) == 0 && len(remDeny) == 0 && remAt == "" {
		return localAllow, localDeny, curAt, false
	}
	nextAllow, nextDeny := curAllow, curDeny
	maxTS := maxPortableTS(curAt, remAt)
	if wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, "mcpAllow", remAt), pickFieldTS(localFieldTS, "mcpAllow", curAt), remoteHost, localHost, strings.Join(remAllow, ","), strings.Join(curAllow, ",")); wins {
		nextAllow = remAllow
		if winTS != "" {
			mergedFieldTS["mcpAllow"] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
	} else if winTS != "" {
		mergedFieldTS["mcpAllow"] = winTS
		maxTS = maxPortableTS(maxTS, winTS)
	}
	if wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, "mcpDeny", remAt), pickFieldTS(localFieldTS, "mcpDeny", curAt), remoteHost, localHost, strings.Join(remDeny, ","), strings.Join(curDeny, ",")); wins {
		nextDeny = remDeny
		if winTS != "" {
			mergedFieldTS["mcpDeny"] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
	} else if winTS != "" {
		mergedFieldTS["mcpDeny"] = winTS
		maxTS = maxPortableTS(maxTS, winTS)
	}
	changed := !stringSlicesEqual(curAllow, nextAllow) || !stringSlicesEqual(curDeny, nextDeny) || curAt != maxTS
	return nextAllow, nextDeny, maxTS, changed
}

func applyPortablePushCategoriesFieldLevel(
	localCats PushCategoriesConfig,
	localAt, localBy string,
	localFieldTS map[string]string,
	remoteCats *PushCategoriesConfig,
	remoteAt, remoteBy string,
	remoteFieldTS map[string]string,
	remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (PushCategoriesConfig, string, string, bool) {
	if len(remoteFieldTS) == 0 || len(localFieldTS) == 0 || remoteCats == nil {
		return applyPortablePushCategories(localCats, localAt, localBy, remoteCats, remoteAt, remoteBy, remoteHost, localHost)
	}
	curAt := strings.TrimSpace(localAt)
	curBy := strings.TrimSpace(localBy)
	remAt := strings.TrimSpace(remoteAt)
	remBy := cmp.Or(strings.TrimSpace(remoteBy), strings.TrimSpace(remoteHost))
	locHost := cmp.Or(curBy, strings.TrimSpace(localHost))
	next := ClonePushCategoriesConfig(localCats)
	maxTS := maxPortableTS(curAt, remAt)

	pick := func(field string, rv, lv *bool) bool {
		wins, winTS := fieldRemoteWins(pickFieldTS(remoteFieldTS, field, remAt), pickFieldTS(localFieldTS, field, curAt), remBy, locHost, formatOptBoolDigest(rv), formatOptBoolDigest(lv))
		if winTS != "" {
			mergedFieldTS[field] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
		return wins
	}
	if pick("pushCategories.bot", remoteCats.Bot, localCats.Bot) {
		next.Bot = cloneBoolPtr(remoteCats.Bot)
	}
	if pick("pushCategories.approvalsAndTakeover", remoteCats.ApprovalsAndTakeover, localCats.ApprovalsAndTakeover) {
		next.ApprovalsAndTakeover = cloneBoolPtr(remoteCats.ApprovalsAndTakeover)
	}
	if pick("pushCategories.projectSync", remoteCats.ProjectSync, localCats.ProjectSync) {
		next.ProjectSync = cloneBoolPtr(remoteCats.ProjectSync)
	}
	if pick("pushCategories.quota", remoteCats.Quota, localCats.Quota) {
		next.Quota = cloneBoolPtr(remoteCats.Quota)
	}
	if pick("pushCategories.systemAndMesh", remoteCats.SystemAndMesh, localCats.SystemAndMesh) {
		next.SystemAndMesh = cloneBoolPtr(remoteCats.SystemAndMesh)
	}
	nextBy := curBy
	if maxTS == remAt && remBy != "" {
		nextBy = remBy
	}
	changed := !PushCategoriesEqual(localCats, next) || curAt != maxTS || curBy != nextBy
	return next, maxTS, nextBy, changed
}

func mergeModelOptionsFieldLevel(
	curOpts, remOpts map[string]string,
	localFieldTS, remoteFieldTS map[string]string,
	localAt, remoteAt, remoteHost, localHost string,
	mergedFieldTS map[string]string,
) (map[string]string, string) {
	keys := make([]string, 0, len(curOpts)+len(remOpts))
	seen := make(map[string]struct{}, len(curOpts)+len(remOpts))
	for k := range curOpts {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range remOpts {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return nil, maxPortableTS(pickFieldTS(localFieldTS, "modelOptions", localAt), pickFieldTS(remoteFieldTS, "modelOptions", remoteAt))
	}
	out := make(map[string]string, len(keys))
	maxTS := ""
	for _, k := range keys {
		fk := "modelOptions." + k
		lv, lok := curOpts[k]
		rv, rok := remOpts[k]
		locTS := pickFieldTS(localFieldTS, fk, "")
		remTS := pickFieldTS(remoteFieldTS, fk, "")
		if locTS == "" && lok {
			locTS = pickFieldTS(localFieldTS, "modelOptions", localAt)
		}
		if remTS == "" && rok {
			remTS = pickFieldTS(remoteFieldTS, fk, "")
			if remTS == "" {
				remTS = pickFieldTS(remoteFieldTS, "modelOptions", remoteAt)
			}
		}
		wins, winTS := fieldRemoteWins(remTS, locTS, remoteHost, localHost, rv, lv)
		chosen := lv
		if wins {
			chosen = rv
		}
		if chosen != "" {
			out[k] = chosen
		}
		if winTS != "" {
			mergedFieldTS[fk] = winTS
			maxTS = maxPortableTS(maxTS, winTS)
		}
	}
	if maxTS != "" {
		mergedFieldTS["modelOptions"] = maxTS
	}
	if len(out) == 0 {
		return nil, maxTS
	}
	return out, maxTS
}
