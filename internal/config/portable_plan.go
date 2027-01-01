package config

import (
	"bot-hub/internal/project"
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// PortableChangeFlags records which top-level sections of HubConfig are
// modified by a PortableMergePlan so callers (such as Hub) do not have to
// snapshot and diff 20+ fields manually.
type PortableChangeFlags struct {
	DefaultHarness         bool
	CustomHarnesses        bool
	DefaultModels          bool
	DesktopWorker          bool
	SubagentWorker         bool
	SessionContext         bool
	DefaultPermissionMode  bool
	DefaultRunningSendMode     bool
	DefaultTimezone            bool
	CoordinatorCanApprove      bool
	ComposerPredictionsEnabled bool
	Memory                 bool
	BackgroundModel        bool
	VoicePolishModel       bool
	VoiceASR               bool
	VoicePrefs             bool
	MeshSchedule           bool
	DeviceTokens           bool
	VaultSecurity          bool
	UIMode                 bool
	QuotaAlerts            bool
	PushCategories         bool
	MCPPolicy              bool
	Projects               bool
	PrimaryBot             bool
	PinnedBots             bool
	Bots                   bool
}

// PortableBotMetaDelta describes the portable metadata update for a single bot
// resulting from a PortableMergePlan.
type PortableBotMetaDelta struct {
	BotID            string
	Deleted          bool
	Upsert           bool
	ResurrectLocal   bool
	UseLocalClock    bool
	UpdatedAt        string
	UpdatedBy        string
	DeletedSchedules []string
	FieldUpdatedAt   map[string]string
	Bot              BotConfig
}

// PortableProjectMetaDelta describes the portable metadata update for a single
// project resulting from a PortableMergePlan.
type PortableProjectMetaDelta struct {
	ProjectID string
	Deleted   bool
	Upsert    bool
	UpdatedAt string
	UpdatedBy string
	Project   project.ProjectConfig
}

// PortableMetaDelta captures the exact portableMeta state transitions computed
// during PlanPortableMerge so Hub can apply them directly without recomputing
// merge decisions.
type PortableMetaDelta struct {
	PrimaryBotID           string
	PrimaryBotUpdatedAt    string
	SettingsFieldUpdatedAt map[string]string
	Bots                   []PortableBotMetaDelta
	Projects               []PortableProjectMetaDelta
}

// HasUpdates reports whether the delta contains any metadata transitions.
func (d PortableMetaDelta) HasUpdates() bool {
	return d.PrimaryBotID != "" || len(d.Bots) > 0 || len(d.Projects) > 0 || len(d.SettingsFieldUpdatedAt) > 0
}

type plannedBotOp struct {
	id          string
	deleted     bool
	resolved    BotConfig
	appliedPB   PortableBotConfig
	localMeta   PortableBotMeta
	forceRemote bool
}

// PortableMergePlan is an immutable, precomputed merge plan produced by
// PlanPortableMerge without mutating the input HubConfig. It can be applied
// atomically to in-memory config (ApplyToMemory) and on-disk raw config
// (ApplyToRaw) without double-running merge logic or rolling back on failure.
type PortableMergePlan struct {
	Result    PortableApplyResult
	Changes   PortableChangeFlags
	MetaDelta PortableMetaDelta

	nextDefHarness        string
	nextDefHarnessAt      string
	nextCustomHarnesses   []CustomHarnessConfig
	nextCustomHarnessesAt string
	nextDefModel          string
	nextDefModels         map[string]string
	nextDefModelsAt       string
	nextDeskHarness       string
	nextDeskModel         string
	nextDeskWorkerAt      string
	nextSubHarness        string
	nextSubModel          string
	nextSubWorkerAt       string
	nextSessionCtx        *SessionContextConfig
	nextDefPerm           string
	nextDefPermAt         string
	nextDefRunSend            string
	nextDefRunSendAt          string
	nextDefTz                 string
	nextDefTzAt               string
	nextCoordApprove          *bool
	nextCoordApproveAt        string
	nextComposerPredictions   *bool
	nextComposerPredictionsAt string
	nextMem               *MemoryConfig
	nextBGModel           *BackgroundModelConfig
	nextVoicePolish       *BackgroundModelConfig
	nextVoiceASR          *VoiceASRConfig
	nextVoicePrefs        *VoicePrefsConfig
	nextMesh              *MeshConfig
	nextDeviceTokens      []DeviceTokenConfig
	bundleDeviceTokens    []DeviceTokenConfig
	nextVaultSecurity     *VaultSecurityConfig
	nextUIMode            *UIModeConfig
	nextQuotaAlerts       *QuotaAlertsConfig
	nextPushCats          PushCategoriesConfig
	nextPushCatsAt        string
	nextPushCatsBy        string
	nextMCPAllow          []string
	nextMCPDeny           []string
	nextMCPPolicyAt       string
	nextProjects          []project.ProjectConfig
	nextPrimary           string
	nextPinned            []string
	nextPinnedAt          string

	botsSliceChanged bool
	nextBots         []BotConfig
	botOps           []plannedBotOp
}

// PlanPortableMerge computes a pure merge plan for applying bundle to cfg
// without mutating cfg.
func PlanPortableMerge(cfg *HubConfig, bundle PortableBundle, opts PortableApplyOptions) (*PortableMergePlan, error) {
	plan := &PortableMergePlan{}
	if cfg == nil {
		return plan, nil
	}

	remoteHost := strings.TrimSpace(bundle.SourceHost)
	localHost := strings.TrimSpace(opts.LocalHost)
	if localHost == "" && cfg.Node != nil {
		localHost = strings.TrimSpace(cfg.Node.ID)
	}
	var mergedSettingsFieldTS map[string]string
	if len(bundle.SettingsFieldUpdatedAt) > 0 {
		mergedSettingsFieldTS = maps.Clone(opts.LocalSettingsFieldUpdatedAt)
		if mergedSettingsFieldTS == nil {
			mergedSettingsFieldTS = make(map[string]string, len(bundle.SettingsFieldUpdatedAt))
		}
	}

	nextDefHarness, nextDefHarnessAt, defHarnessChanged := applyPortableDefaultHarness(
		cfg.DefaultHarness, cfg.DefaultHarnessUpdatedAt,
		bundle.DefaultHarness, bundle.DefaultHarnessUpdatedAt,
		remoteHost, localHost,
	)
	if defHarnessChanged {
		plan.Changes.DefaultHarness = true
		plan.nextDefHarness, plan.nextDefHarnessAt = nextDefHarness, nextDefHarnessAt
		plan.Result.Changed = true
	}

	nextCustomHarnesses, nextCustomHarnessesAt, customHarnessesChanged := applyPortableCustomHarnesses(
		cfg.CustomHarnesses, cfg.CustomHarnessesUpdatedAt,
		bundle.CustomHarnesses, bundle.CustomHarnessesUpdatedAt,
		remoteHost, localHost,
	)
	if customHarnessesChanged {
		plan.Changes.CustomHarnesses = true
		plan.nextCustomHarnesses, plan.nextCustomHarnessesAt = nextCustomHarnesses, nextCustomHarnessesAt
		plan.Result.Changed = true
	}

	nextDefModel, nextDefModels, nextDefModelsAt, defModelsChanged := applyPortableDefaultModelsFieldLevel(
		cfg.DefaultModel, cfg.DefaultModels, cfg.DefaultModelsUpdatedAt, opts.LocalSettingsFieldUpdatedAt,
		bundle.DefaultModel, bundle.DefaultModels, bundle.DefaultModelsUpdatedAt, bundle.SettingsFieldUpdatedAt,
		remoteHost, localHost, mergedSettingsFieldTS,
	)
	if defModelsChanged {
		plan.Changes.DefaultModels = true
		plan.nextDefModel, plan.nextDefModels, plan.nextDefModelsAt = nextDefModel, nextDefModels, nextDefModelsAt
		plan.Result.Changed = true
	}

	nextDeskHarness, nextDeskModel, nextDeskWorkerAt, deskWorkerChanged := applyPortableWorkerFieldLevel(
		"desktop",
		cfg.DesktopHarness, cfg.DesktopModel, cfg.DesktopWorkerUpdatedAt, opts.LocalSettingsFieldUpdatedAt,
		bundle.DesktopHarness, bundle.DesktopModel, bundle.DesktopWorkerUpdatedAt, bundle.SettingsFieldUpdatedAt,
		remoteHost, localHost, mergedSettingsFieldTS,
	)
	if deskWorkerChanged {
		plan.Changes.DesktopWorker = true
		plan.nextDeskHarness, plan.nextDeskModel, plan.nextDeskWorkerAt = nextDeskHarness, nextDeskModel, nextDeskWorkerAt
		plan.Result.Changed = true
	}

	nextSubHarness, nextSubModel, nextSubWorkerAt, subWorkerChanged := applyPortableWorkerFieldLevel(
		"subagent",
		cfg.SubagentHarness, cfg.SubagentModel, cfg.SubagentWorkerUpdatedAt, opts.LocalSettingsFieldUpdatedAt,
		bundle.SubagentHarness, bundle.SubagentModel, bundle.SubagentWorkerUpdatedAt, bundle.SettingsFieldUpdatedAt,
		remoteHost, localHost, mergedSettingsFieldTS,
	)
	if subWorkerChanged {
		plan.Changes.SubagentWorker = true
		plan.nextSubHarness, plan.nextSubModel, plan.nextSubWorkerAt = nextSubHarness, nextSubModel, nextSubWorkerAt
		plan.Result.Changed = true
	}

	nextDefPerm, nextDefPermAt, defPermChanged := applyPortableDefaultPermissionMode(
		cfg.DefaultPermissionMode, cfg.DefaultPermissionModeUpdatedAt,
		bundle.DefaultPermissionMode, bundle.DefaultPermissionModeUpdatedAt,
		remoteHost, localHost,
	)
	if defPermChanged {
		plan.Changes.DefaultPermissionMode = true
		plan.nextDefPerm, plan.nextDefPermAt = nextDefPerm, nextDefPermAt
		plan.Result.Changed = true
	}

	// Build a read-only view of effective defaults for bot inheritance calculations.
	effCfg := HubConfig{
		ProjectRoot:           cfg.ProjectRoot,
		DefaultHarness:        cfg.DefaultHarness,
		DefaultModel:          cfg.DefaultModel,
		DefaultModels:         cfg.DefaultModels,
		DefaultPermissionMode: cfg.DefaultPermissionMode,
	}
	if defHarnessChanged {
		effCfg.DefaultHarness = nextDefHarness
	}
	if defModelsChanged {
		effCfg.DefaultModel = nextDefModel
		effCfg.DefaultModels = nextDefModels
	}
	if defPermChanged {
		effCfg.DefaultPermissionMode = nextDefPerm
	}

	needBotWorkingCopy := defHarnessChanged || defModelsChanged || defPermChanged || (!bundle.SettingsOnly && len(bundle.Bots) > 0)
	var workBots []BotConfig
	if needBotWorkingCopy {
		workBots = make([]BotConfig, len(cfg.Bots))
		copy(workBots, cfg.Bots)
		if defHarnessChanged || defModelsChanged || defPermChanged {
			effHarness := effCfg.EffectiveDefaultHarness()
			effPerm := effCfg.EffectiveDefaultPermissionMode()
			for i := range workBots {
				if workBots[i].HarnessInherited {
					workBots[i].Harness = effHarness
				}
				if workBots[i].ModelInherited {
					workBots[i].Model = effCfg.DefaultModelFor(workBots[i].Harness)
				}
				if workBots[i].PermissionModeInherited {
					workBots[i].PermissionMode = effPerm
				}
			}
			plan.botsSliceChanged = true
		}
	}

	var (
		skippedBots map[string]bool
		addedSet    map[string]bool
		updatedSet  map[string]bool
	)
	if !bundle.SettingsOnly && len(bundle.Bots) > 0 {
		byID := make(map[string]int, len(workBots))
		for i, b := range workBots {
			byID[b.ID] = i
		}
		defHarness := cmp.Or(strings.TrimSpace(effCfg.DefaultHarness), "opencode")
		for _, pb := range bundle.Bots {
			id := strings.TrimSpace(pb.ID)
			if id == "" || !isBotIDValid(id) {
				continue
			}
			if opts.SkipBots[id] {
				if skippedBots == nil {
					skippedBots = make(map[string]bool)
				}
				skippedBots[id] = true
				plan.Result.SkippedBots = append(plan.Result.SkippedBots, id)
				if idx, ok := byID[id]; ok {
					plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
						BotID:          id,
						ResurrectLocal: true,
						UpdatedBy:      localHost,
						Bot:            workBots[idx],
					})
				}
				continue
			}
			localMeta, forceRemote, mergeMode := opts.LocalBotMeta[id], opts.ForceRemoteBots[id], opts.MergeBots[id]
			by := strings.TrimSpace(pb.UpdatedBy)
			if by == "" {
				by = remoteHost
			}
			if pb.Deleted {
				if idx, exists := byID[id]; exists {
					if !forceRemote && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
						if skippedBots == nil {
							skippedBots = make(map[string]bool)
						}
						skippedBots[id] = true
						plan.Result.SkippedBots = append(plan.Result.SkippedBots, id)
						continue
					}
					workBots = append(workBots[:idx], workBots[idx+1:]...)
					delete(byID, id)
					for i, b := range workBots {
						byID[b.ID] = i
					}
					plan.botsSliceChanged = true
					plan.Changes.Bots = true
					plan.Result.Changed = true
					plan.Result.Deleted = append(plan.Result.Deleted, id)
					plan.Result.Updated = append(plan.Result.Updated, id)
					plan.Result.NeedsWorkspaceGlue = true
					plan.botOps = append(plan.botOps, plannedBotOp{id: id, deleted: true})
					plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
						BotID:     id,
						Deleted:   true,
						UpdatedAt: pb.UpdatedAt,
						UpdatedBy: by,
					})
				} else {
					plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
						BotID:     id,
						Deleted:   true,
						UpdatedAt: pb.UpdatedAt,
						UpdatedBy: by,
					})
				}
				continue
			}
			name := cmp.Or(strings.TrimSpace(pb.Name), id)
			projTarget, ptErr := NormalizeProjectTarget(pb.ProjectTarget)
			zzSet(ptErr != nil, &projTarget, "")
			remoteAllowed := SanitizePortableAllowedProjects(pb.AllowedProjects)
			remoteEnvRefs := SanitizePortableEnvRefs(pb.EnvRefs)
			remoteMCPAllow := SanitizePortableMCPPolicyList(pb.MCPAllow)
			remoteMCPDeny := SanitizePortableMCPPolicyList(pb.MCPDeny)
			remoteBins := SanitizePortableBins(pb.RequiresBins)
			remoteSetupCmd := strings.TrimSpace(pb.SetupCommand)
			remoteAutoApprove := cloneBoolPtr(pb.AutoApprove)
			remotePermMode := sanitizePortablePermissionMode(pb.PermissionMode)
			remoteTimeoutSec := pb.TimeoutSec
			if remoteTimeoutSec < 0 {
				remoteTimeoutSec = 0
			}
			remoteBrowserMode := sanitizePortableBrowserMode(pb.BrowserMode)
			remoteCoordApprove := cloneBoolPtr(pb.CoordinatorCanApprove)
			remoteSessionCtx := ExportPortableSessionContext(pb.SessionContext)
			if remoteSessionCtx != nil && ValidateSessionContextConfig(remoteSessionCtx) != nil {
				remoteSessionCtx = nil
			}
			if idx, exists := byID[id]; exists {
				useFieldMerge := !forceRemote && !mergeMode && len(pb.FieldUpdatedAt) > 0 && len(localMeta.FieldUpdatedAt) > 0
				if !forceRemote && !mergeMode && !useFieldMerge && isLocalNewerThanRemote(localMeta.UpdatedAt, pb.UpdatedAt) {
					if skippedBots == nil {
						skippedBots = make(map[string]bool)
					}
					skippedBots[id] = true
					plan.Result.SkippedBots = append(plan.Result.SkippedBots, id)
					continue
				}
				cur := workBots[idx]
				mergedScheds := mergeSchedulesWithTombstones(cur.Schedules, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote)
				curAllowed := SanitizePortableAllowedProjects(cur.AllowedProjects)
				curEnvRefs := SanitizePortableEnvRefs(cur.EnvRefs)
				curMCPAllow := SanitizePortableMCPPolicyList(cur.MCPAllow)
				curMCPDeny := SanitizePortableMCPPolicyList(cur.MCPDeny)
				curBins := SanitizePortableBins(cur.RequiresBins)
				curSetupCmd := strings.TrimSpace(cur.SetupCommand)
				curPermMode := portableBotPermissionMode(cur)
				curTimeoutSec := portableBotTimeoutSec(cur)
				curBrowserMode := sanitizePortableBrowserMode(cur.BrowserMode)
				curSessionCtx := ExportPortableSessionContext(cur.SessionContext)
				curRawHarness := portableBotHarness(cur)
				curRawModel := portableBotModel(cur)
				curModelOpts := SanitizePortableModelOptions(cur.ModelOptions)
				curHarnessWasInherited := cur.HarnessInherited || strings.TrimSpace(cur.Harness) == ""
				curModelWasInherited := cur.ModelInherited || strings.TrimSpace(cur.Model) == ""
				curSubHarness, curSubModel := strings.TrimSpace(cur.SubagentHarness), strings.TrimSpace(cur.SubagentModel)
				curDeskTarget, _ := NormalizeDesktopTarget(cur.DesktopTarget)
				curTag, _ := NormalizeBotTag(cur.Tag)
				remTag, _ := NormalizeBotTag(pb.Tag)

				var (
					nextHarness, nextHarnessInherited = cur.Harness, cur.HarnessInherited
					nextModel, nextModelInherited     = cur.Model, cur.ModelInherited
					nextModelOpts                     = curModelOpts
					nextSubHarness, nextSubModel      = curSubHarness, curSubModel
					nextDeskTarget                    = curDeskTarget
					nextName                          = name
					nextTag                           = remTag
					nextDesc                          = pb.Description
					nextAvatar                        = pb.Avatar
					nextColor                         = pb.Color
					nextPrivate                       = pb.PrivateSessions
					nextWorkspaceSandbox              = pb.WorkspaceSandbox
					nextProjTarget                    = projTarget
					nextAllowed                       = remoteAllowed
					nextEnvRefs                       = remoteEnvRefs
					nextMCPAllow                      = remoteMCPAllow
					nextMCPDeny                       = remoteMCPDeny
					nextBins                          = remoteBins
					nextSetupCmd                      = remoteSetupCmd
					nextAutoApprove                   = remoteAutoApprove
					nextPermMode                      = remotePermMode
					nextTimeoutSec                    = remoteTimeoutSec
					nextBrowserMode                   = remoteBrowserMode
					nextCoordApprove                  = remoteCoordApprove
					nextSessionCtx                    = remoteSessionCtx
					mergedBotFieldTS                  map[string]string
					metaBotUpdatedAt                  = pb.UpdatedAt
				)

				if useFieldMerge {
					mergedBotFieldTS = maps.Clone(localMeta.FieldUpdatedAt)
					if mergedBotFieldTS == nil {
						mergedBotFieldTS = make(map[string]string, len(pb.FieldUpdatedAt))
					}
					locHost := cmp.Or(strings.TrimSpace(localMeta.UpdatedBy), localHost)
					maxTS := maxPortableTS(localMeta.UpdatedAt, pb.UpdatedAt)
					pickBotField := func(field, remTie, locTie string) bool {
						remTS := pickFieldTS(pb.FieldUpdatedAt, field, pb.UpdatedAt)
						locTS := pickFieldTS(localMeta.FieldUpdatedAt, field, localMeta.UpdatedAt)
						wins, winTS := fieldRemoteWins(remTS, locTS, by, locHost, remTie, locTie)
						if winTS != "" {
							mergedBotFieldTS[field] = winTS
							maxTS = maxPortableTS(maxTS, winTS)
						}
						return wins
					}

					nextName = cur.Name
					if pickBotField("name", name, strings.TrimSpace(cur.Name)) {
						nextName = name
					}
					nextTag = curTag
					if pickBotField("tag", remTag, curTag) {
						nextTag = remTag
					}
					nextDesc = cur.Description
					if pickBotField("description", pb.Description, cur.Description) {
						nextDesc = pb.Description
					}
					nextAvatar = cur.Avatar
					if pickBotField("avatar", pb.Avatar, cur.Avatar) {
						nextAvatar = pb.Avatar
					}
					nextColor = cur.Color
					if pickBotField("color", pb.Color, cur.Color) {
						nextColor = pb.Color
					}
					nextPrivate = cur.PrivateSessions
					if pickBotField("privateSessions", canonicalTieValue(pb.PrivateSessions), canonicalTieValue(cur.PrivateSessions)) {
						nextPrivate = pb.PrivateSessions
					}
					nextWorkspaceSandbox = cur.WorkspaceSandbox
					if pickBotField("workspaceSandbox", canonicalTieValue(pb.WorkspaceSandbox), canonicalTieValue(cur.WorkspaceSandbox)) {
						nextWorkspaceSandbox = pb.WorkspaceSandbox
					}
					nextProjTarget = cur.ProjectTarget
					if pickBotField("projectTarget", projTarget, cur.ProjectTarget) {
						nextProjTarget = projTarget
					}
					nextAllowed = curAllowed
					if pickBotField("allowedProjects", canonicalTieValue(remoteAllowed), canonicalTieValue(curAllowed)) {
						nextAllowed = remoteAllowed
					}
					nextEnvRefs = curEnvRefs
					if pickBotField("envRefs", canonicalTieValue(remoteEnvRefs), canonicalTieValue(curEnvRefs)) {
						nextEnvRefs = remoteEnvRefs
					}
					nextMCPAllow = curMCPAllow
					if pickBotField("mcpAllow", canonicalTieValue(remoteMCPAllow), canonicalTieValue(curMCPAllow)) {
						nextMCPAllow = remoteMCPAllow
					}
					nextMCPDeny = curMCPDeny
					if pickBotField("mcpDeny", canonicalTieValue(remoteMCPDeny), canonicalTieValue(curMCPDeny)) {
						nextMCPDeny = remoteMCPDeny
					}
					nextBins = curBins
					if pickBotField("requiresBins", canonicalTieValue(remoteBins), canonicalTieValue(curBins)) {
						nextBins = remoteBins
					}
					nextSetupCmd = curSetupCmd
					if pickBotField("setupCommand", remoteSetupCmd, curSetupCmd) {
						nextSetupCmd = remoteSetupCmd
					}
					nextAutoApprove = cloneBoolPtr(cur.AutoApprove)
					if pickBotField("autoApprove", formatOptBoolDigest(remoteAutoApprove), formatOptBoolDigest(cur.AutoApprove)) {
						nextAutoApprove = remoteAutoApprove
					}
					nextPermMode = curPermMode
					if pickBotField("permissionMode", remotePermMode, curPermMode) {
						nextPermMode = remotePermMode
					}
					nextTimeoutSec = curTimeoutSec
					if pickBotField("timeoutSec", canonicalTieValue(remoteTimeoutSec), canonicalTieValue(curTimeoutSec)) {
						nextTimeoutSec = remoteTimeoutSec
					}
					nextBrowserMode = curBrowserMode
					if pickBotField("browserMode", remoteBrowserMode, curBrowserMode) {
						nextBrowserMode = remoteBrowserMode
					}
					nextCoordApprove = cloneBoolPtr(cur.CoordinatorCanApprove)
					if pickBotField("coordinatorCanApprove", formatOptBoolDigest(remoteCoordApprove), formatOptBoolDigest(cur.CoordinatorCanApprove)) {
						nextCoordApprove = remoteCoordApprove
					}
					nextSessionCtx = curSessionCtx
					if pickBotField("sessionContext", canonicalTieValue(remoteSessionCtx), canonicalTieValue(curSessionCtx)) {
						nextSessionCtx = remoteSessionCtx
					}

					if pb.Harness != nil {
						if rh := strings.TrimSpace(*pb.Harness); !ContainsEnvRef(rh) {
							if pickBotField("harness", rh, curRawHarness) {
								if rh == "" {
									if !curHarnessWasInherited {
										nextHarness, nextHarnessInherited = defHarness, true
									}
								} else {
									nextHarness, nextHarnessInherited = rh, false
								}
							}
						}
					}
					modelPickedRemote := false
					if pb.Model != nil {
						if rm := strings.TrimSpace(*pb.Model); !ContainsEnvRef(rm) && !ContainsEnvRef(cur.Model) {
							if pickBotField("model", rm, curRawModel) {
								modelPickedRemote = true
								if rm == "" {
									if !curModelWasInherited || nextHarness != cur.Harness {
										nextModel, nextModelInherited = effCfg.DefaultModelFor(nextHarness), true
									}
								} else {
									nextModel, nextModelInherited = rm, false
								}
							}
						}
					}
					if !modelPickedRemote && nextHarness != cur.Harness && curModelWasInherited {
						nextModel = effCfg.DefaultModelFor(nextHarness)
					}
					if pb.ModelOptions != nil {
						remOpts := SanitizePortableModelOptions(*pb.ModelOptions)
						var optTS string
						nextModelOpts, optTS = mergeModelOptionsFieldLevel(curModelOpts, remOpts, localMeta.FieldUpdatedAt, pb.FieldUpdatedAt, localMeta.UpdatedAt, pb.UpdatedAt, by, locHost, mergedBotFieldTS)
						maxTS = maxPortableTS(maxTS, optTS)
					}
					if pb.SubagentHarness != nil {
						if rh := strings.TrimSpace(*pb.SubagentHarness); !ContainsEnvRef(rh) && !ContainsEnvRef(cur.SubagentHarness) {
							if pickBotField("subagentHarness", rh, curSubHarness) {
								nextSubHarness = rh
							}
						}
					}
					if pb.SubagentModel != nil {
						if rm := strings.TrimSpace(*pb.SubagentModel); ValidateModelID(rm) == nil && !ContainsEnvRef(rm) && !ContainsEnvRef(cur.SubagentModel) {
							if pickBotField("subagentModel", rm, curSubModel) {
								nextSubModel = rm
							}
						}
					}
					if pb.DesktopTarget != nil {
						if normDT, dtErr := NormalizeDesktopTarget(*pb.DesktopTarget); dtErr == nil {
							if pickBotField("desktopTarget", normDT, curDeskTarget) {
								nextDeskTarget = normDT
							}
						}
					}
					metaBotUpdatedAt = maxTS
				} else {
					if pb.Harness != nil {
						if rh := strings.TrimSpace(*pb.Harness); !ContainsEnvRef(rh) {
							if !mergeMode || curRawHarness == "" {
								if rh == "" {
									if !curHarnessWasInherited {
										nextHarness, nextHarnessInherited = defHarness, true
									}
								} else {
									nextHarness, nextHarnessInherited = rh, false
								}
							}
						}
					}
					if pb.Model != nil {
						if rm := strings.TrimSpace(*pb.Model); !ContainsEnvRef(rm) && !ContainsEnvRef(cur.Model) {
							if !mergeMode || curRawModel == "" {
								if rm == "" {
									if !curModelWasInherited || nextHarness != cur.Harness {
										nextModel, nextModelInherited = effCfg.DefaultModelFor(nextHarness), true
									}
								} else {
									nextModel, nextModelInherited = rm, false
								}
							}
						}
					} else if nextHarness != cur.Harness && curModelWasInherited {
						nextModel = effCfg.DefaultModelFor(nextHarness)
					}
					if pb.ModelOptions != nil {
						remOpts := SanitizePortableModelOptions(*pb.ModelOptions)
						if mergeMode {
							nextModelOpts = mergePortableModelOptions(curModelOpts, remOpts)
						} else {
							nextModelOpts = remOpts
						}
					}
					if pb.SubagentHarness != nil {
						if rh := strings.TrimSpace(*pb.SubagentHarness); !ContainsEnvRef(rh) && !ContainsEnvRef(cur.SubagentHarness) {
							if !mergeMode || curSubHarness == "" {
								nextSubHarness = rh
							}
						}
					}
					if pb.SubagentModel != nil {
						if rm := strings.TrimSpace(*pb.SubagentModel); ValidateModelID(rm) == nil && !ContainsEnvRef(rm) && !ContainsEnvRef(cur.SubagentModel) {
							if !mergeMode || curSubModel == "" {
								nextSubModel = rm
							}
						}
					}
					if pb.DesktopTarget != nil {
						if normDT, dtErr := NormalizeDesktopTarget(*pb.DesktopTarget); dtErr == nil {
							if !mergeMode || curDeskTarget == "" {
								nextDeskTarget = normDT
							}
						}
					}
					if mergeMode {
						zzSet(strings.TrimSpace(cur.Name) != "", &nextName, cur.Name)
						zzSet(strings.TrimSpace(cur.Tag) != "", &nextTag, cur.Tag)
						zzSet(strings.TrimSpace(cur.Description) != "", &nextDesc, cur.Description)
						zzSet(strings.TrimSpace(cur.Avatar) != "", &nextAvatar, cur.Avatar)
						zzSet(strings.TrimSpace(cur.Color) != "", &nextColor, cur.Color)
						nextPrivate, nextWorkspaceSandbox = cur.PrivateSessions || pb.PrivateSessions, cur.WorkspaceSandbox || pb.WorkspaceSandbox
						zzSet(strings.TrimSpace(cur.ProjectTarget) != "", &nextProjTarget, cur.ProjectTarget)
						nextAllowed = mergePortableAllowedProjects(curAllowed, remoteAllowed)
						nextEnvRefs = mergePortableEnvRefs(curEnvRefs, remoteEnvRefs)
						nextMCPAllow = mergePortableMCPPolicyList(curMCPAllow, remoteMCPAllow)
						nextMCPDeny = mergePortableMCPPolicyList(curMCPDeny, remoteMCPDeny)
						nextBins = mergePortableBins(curBins, remoteBins)
						zzSet(curSetupCmd != "", &nextSetupCmd, curSetupCmd)
						if cur.AutoApprove != nil {
							nextAutoApprove = cloneBoolPtr(cur.AutoApprove)
						}
						zzSet(curPermMode != "", &nextPermMode, curPermMode)
						zzSet(curTimeoutSec > 0, &nextTimeoutSec, curTimeoutSec)
						zzSet(curBrowserMode != "", &nextBrowserMode, curBrowserMode)
						if cur.CoordinatorCanApprove != nil {
							nextCoordApprove = cloneBoolPtr(cur.CoordinatorCanApprove)
						}
						if curSessionCtx != nil {
							nextSessionCtx = curSessionCtx
						}
					}
				}
				nextRawHarness := portableBotHarness(BotConfig{Harness: nextHarness, HarnessInherited: nextHarnessInherited})
				nextRawModel := portableBotModel(BotConfig{Model: nextModel, ModelInherited: nextModelInherited})
				nextPermInherited := nextPermMode == "" && nextAutoApprove == nil
				resolvedPermMode := nextPermMode
				if nextPermInherited {
					resolvedPermMode = effCfg.EffectiveDefaultPermissionMode()
				}
				runtimeChanged := curRawHarness != nextRawHarness || cur.Harness != nextHarness || cur.HarnessInherited != nextHarnessInherited || curRawModel != nextRawModel || cur.Model != nextModel || cur.ModelInherited != nextModelInherited || !maps.Equal(curModelOpts, nextModelOpts) || curSubHarness != nextSubHarness || curSubModel != nextSubModel || curDeskTarget != nextDeskTarget
				if runtimeChanged || cur.Name != nextName || cur.Tag != nextTag || cur.Description != nextDesc || cur.Avatar != nextAvatar || cur.Color != nextColor || cur.PrivateSessions != nextPrivate || cur.WorkspaceSandbox != nextWorkspaceSandbox || cur.ProjectTarget != nextProjTarget || !slices.Equal(curAllowed, nextAllowed) || !slices.Equal(curEnvRefs, nextEnvRefs) || !slices.Equal(curMCPAllow, nextMCPAllow) || !slices.Equal(curMCPDeny, nextMCPDeny) || !slices.Equal(curBins, nextBins) || curSetupCmd != nextSetupCmd || !boolPtrEqual(cur.AutoApprove, nextAutoApprove) || curPermMode != nextPermMode || curTimeoutSec != nextTimeoutSec || curBrowserMode != nextBrowserMode || !boolPtrEqual(cur.CoordinatorCanApprove, nextCoordApprove) || !sessionContextEqual(curSessionCtx, nextSessionCtx) || !schedulesEqual(cur.Schedules, mergedScheds) {
					if cur.Harness != nextHarness {
						plan.Result.NeedsWorkspaceGlue = true
					}
					cur.Name, cur.Tag, cur.Description, cur.Avatar, cur.Color, cur.PrivateSessions, cur.WorkspaceSandbox, cur.DesktopTarget, cur.ProjectTarget = nextName, nextTag, nextDesc, nextAvatar, nextColor, nextPrivate, nextWorkspaceSandbox, nextDeskTarget, nextProjTarget
					cur.Harness, cur.HarnessInherited = nextHarness, nextHarnessInherited
					cur.Model, cur.ModelInherited = nextModel, nextModelInherited
					cur.ModelOptions = CloneModelOptions(nextModelOpts)
					cur.SubagentHarness, cur.SubagentModel = nextSubHarness, nextSubModel
					cur.AllowedProjects = CloneAllowedProjects(nextAllowed)
					cur.EnvRefs = CloneEnvRefs(nextEnvRefs)
					cur.MCPAllow = CloneStringSlice(nextMCPAllow)
					cur.MCPDeny = CloneStringSlice(nextMCPDeny)
					cur.RequiresBins = CloneStringSlice(nextBins)
					cur.SetupCommand = nextSetupCmd
					cur.AutoApprove = cloneBoolPtr(nextAutoApprove)
					cur.PermissionMode = resolvedPermMode
					cur.PermissionModeInherited = nextPermInherited
					if nextTimeoutSec > 0 {
						cur.TimeoutSec, cur.TimeoutInherited = nextTimeoutSec, false
					} else {
						cur.TimeoutSec, cur.TimeoutInherited = DefaultBotTimeoutSec, true
					}
					cur.BrowserMode = nextBrowserMode
					cur.CoordinatorCanApprove = cloneBoolPtr(nextCoordApprove)
					cur.SessionContext = ExportPortableSessionContext(nextSessionCtx)
					cur.Schedules = mergedScheds
					workBots[idx] = cur
					if updatedSet == nil {
						updatedSet = make(map[string]bool)
					}
					updatedSet[id] = true
					plan.botsSliceChanged = true
					plan.Changes.Bots = true
					plan.Result.Changed = true
					plan.Result.Updated = append(plan.Result.Updated, id)
					plan.botOps = append(plan.botOps, plannedBotOp{
						id:          id,
						resolved:    cur,
						appliedPB:   pb,
						localMeta:   localMeta,
						forceRemote: forceRemote,
					})
					if mergedBotFieldTS == nil && len(pb.FieldUpdatedAt) > 0 {
						mergedBotFieldTS = maps.Clone(pb.FieldUpdatedAt)
					}
					plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
						BotID:            id,
						Upsert:           true,
						UseLocalClock:    mergeMode,
						UpdatedAt:        metaBotUpdatedAt,
						UpdatedBy:        by,
						DeletedSchedules: CloneStringSlice(pb.DeletedSchedules),
						FieldUpdatedAt:   mergedBotFieldTS,
						Bot:              cur,
					})
				} else if len(pb.DeletedSchedules) > 0 {
					plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
						BotID:            id,
						UpdatedAt:        pb.UpdatedAt,
						UpdatedBy:        by,
						DeletedSchedules: CloneStringSlice(pb.DeletedSchedules),
					})
				}
				continue
			}
			if !forceRemote && localMeta.Deleted && !isRemoteStrictlyNewer(localMeta.UpdatedAt, pb.UpdatedAt) {
				if skippedBots == nil {
					skippedBots = make(map[string]bool)
				}
				skippedBots[id] = true
				plan.Result.SkippedBots = append(plan.Result.SkippedBots, id)
				continue
			}
			scheds, ws := mergeSchedulesWithTombstones(nil, pb.Schedules, pb.DeletedSchedules, localMeta, pb.UpdatedAt, forceRemote), "./workspaces/"+id
			zzSet(effCfg.ProjectRoot != "", &ws, filepath.Join(effCfg.ProjectRoot, "workspaces", id))
			nbHarness, nbHarnessInherited := defHarness, true
			if pb.Harness != nil {
				if rh := strings.TrimSpace(*pb.Harness); rh != "" && !ContainsEnvRef(rh) {
					nbHarness, nbHarnessInherited = rh, false
				}
			}
			nbModel, nbModelInherited := effCfg.DefaultModelFor(nbHarness), true
			if pb.Model != nil {
				if rm := strings.TrimSpace(*pb.Model); rm != "" && !ContainsEnvRef(rm) {
					nbModel, nbModelInherited = rm, false
				}
			}
			var nbModelOpts map[string]string
			if pb.ModelOptions != nil {
				nbModelOpts = SanitizePortableModelOptions(*pb.ModelOptions)
			}
			nbDeskTarget := ""
			if pb.DesktopTarget != nil {
				if normDT, dtErr := NormalizeDesktopTarget(*pb.DesktopTarget); dtErr == nil {
					nbDeskTarget = normDT
				}
			}
			nbTag, _ := NormalizeBotTag(pb.Tag)
			nbTimeout, nbTimeoutInherited := remoteTimeoutSec, remoteTimeoutSec <= 0
			if nbTimeoutInherited {
				nbTimeout = DefaultBotTimeoutSec
			}
			var nbSubHarness, nbSubModel string
			if pb.SubagentHarness != nil {
				if rh := strings.TrimSpace(*pb.SubagentHarness); !ContainsEnvRef(rh) {
					nbSubHarness = rh
				}
			}
			if pb.SubagentModel != nil {
				if rm := strings.TrimSpace(*pb.SubagentModel); ValidateModelID(rm) == nil && !ContainsEnvRef(rm) {
					nbSubModel = rm
				}
			}
			nbPermInherited := remotePermMode == "" && remoteAutoApprove == nil
			nbPermMode := remotePermMode
			if nbPermInherited {
				nbPermMode = effCfg.EffectiveDefaultPermissionMode()
			}
			nb := BotConfig{
				ID:                      id,
				Name:                    name,
				Tag:                     nbTag,
				Description:             pb.Description,
				Avatar:                  pb.Avatar,
				Color:                   pb.Color,
				Workspace:               ws,
				Harness:                 nbHarness,
				HarnessInherited:        nbHarnessInherited,
				Model:                   nbModel,
				ModelInherited:          nbModelInherited,
				ModelOptions:            nbModelOpts,
				SubagentHarness:         nbSubHarness,
				SubagentModel:           nbSubModel,
				PrivateSessions:         pb.PrivateSessions,
				WorkspaceSandbox:        pb.WorkspaceSandbox,
				DesktopTarget:           nbDeskTarget,
				ProjectTarget:           projTarget,
				AllowedProjects:         CloneAllowedProjects(remoteAllowed),
				EnvRefs:                 CloneEnvRefs(remoteEnvRefs),
				MCPAllow:                CloneStringSlice(remoteMCPAllow),
				MCPDeny:                 CloneStringSlice(remoteMCPDeny),
				RequiresBins:            CloneStringSlice(remoteBins),
				SetupCommand:            remoteSetupCmd,
				AutoApprove:             cloneBoolPtr(remoteAutoApprove),
				PermissionMode:          nbPermMode,
				PermissionModeInherited: nbPermInherited,
				TimeoutSec:            nbTimeout,
				TimeoutInherited:      nbTimeoutInherited,
				BrowserMode:           remoteBrowserMode,
				CoordinatorCanApprove: cloneBoolPtr(remoteCoordApprove),
				SessionContext:        ExportPortableSessionContext(remoteSessionCtx),
				Schedules:             scheds,
			}
			byID[id] = len(workBots)
			workBots = append(workBots, nb)
			if addedSet == nil {
				addedSet = make(map[string]bool)
			}
			addedSet[id] = true
			plan.botsSliceChanged = true
			plan.Changes.Bots = true
			plan.Result.Changed = true
			plan.Result.NeedsWorkspaceGlue = true
			plan.Result.Added = append(plan.Result.Added, id)
			plan.botOps = append(plan.botOps, plannedBotOp{
				id:          id,
				resolved:    nb,
				appliedPB:   pb,
				localMeta:   localMeta,
				forceRemote: forceRemote,
			})
			plan.MetaDelta.Bots = append(plan.MetaDelta.Bots, PortableBotMetaDelta{
				BotID:            id,
				Upsert:           true,
				UseLocalClock:    mergeMode,
				UpdatedAt:        pb.UpdatedAt,
				UpdatedBy:        by,
				DeletedSchedules: CloneStringSlice(pb.DeletedSchedules),
				FieldUpdatedAt:   maps.Clone(pb.FieldUpdatedAt),
				Bot:              nb,
			})
		}
	}
	if plan.botsSliceChanged {
		plan.nextBots = workBots
	}

	activeBots := cfg.Bots
	if plan.botsSliceChanged {
		activeBots = plan.nextBots
	}

	if bundle.SessionContext != nil {
		if nextSC, scChanged := applyPortableSessionContextFieldLevel(cfg.SessionContext, bundle.SessionContext, opts.LocalSettingsFieldUpdatedAt, bundle.SettingsFieldUpdatedAt, remoteHost, localHost, mergedSettingsFieldTS); scChanged {
			plan.Changes.SessionContext = true
			plan.nextSessionCtx = nextSC
			plan.Result.Changed = true
		}
	}

	nextDefRunSend, nextDefRunSendAt, defRunSendChanged := applyPortableDefaultRunningSendMode(
		cfg.DefaultRunningSendMode, cfg.DefaultRunningSendModeUpdatedAt,
		bundle.DefaultRunningSendMode, bundle.DefaultRunningSendModeUpdatedAt,
		remoteHost, localHost,
	)
	if defRunSendChanged {
		plan.Changes.DefaultRunningSendMode = true
		plan.nextDefRunSend, plan.nextDefRunSendAt = nextDefRunSend, nextDefRunSendAt
		plan.Result.Changed = true
	}

	nextDefTz, nextDefTzAt, defTzChanged := applyPortableDefaultTimezone(
		cfg.DefaultTimezone, cfg.DefaultTimezoneUpdatedAt,
		bundle.DefaultTimezone, bundle.DefaultTimezoneUpdatedAt,
		remoteHost, localHost,
	)
	if defTzChanged {
		plan.Changes.DefaultTimezone = true
		plan.nextDefTz, plan.nextDefTzAt = nextDefTz, nextDefTzAt
		plan.Result.Changed = true
	}

	nextCoordApprove, nextCoordApproveAt, coordApproveChanged := applyPortableCoordinatorCanApprove(
		cfg.CoordinatorCanApprove, cfg.CoordinatorCanApproveUpdatedAt,
		bundle.CoordinatorCanApprove, bundle.CoordinatorCanApproveUpdatedAt,
		remoteHost, localHost,
	)
	if coordApproveChanged {
		plan.Changes.CoordinatorCanApprove = true
		plan.nextCoordApprove, plan.nextCoordApproveAt = nextCoordApprove, nextCoordApproveAt
		plan.Result.Changed = true
	}

	nextComposerPred, nextComposerPredAt, composerPredChanged := applyPortableComposerPredictionsEnabled(
		cfg.ComposerPredictionsEnabled, cfg.ComposerPredictionsEnabledUpdatedAt,
		bundle.ComposerPredictionsEnabled, bundle.ComposerPredictionsEnabledUpdatedAt,
		remoteHost, localHost,
	)
	if composerPredChanged {
		plan.Changes.ComposerPredictionsEnabled = true
		plan.nextComposerPredictions, plan.nextComposerPredictionsAt = nextComposerPred, nextComposerPredAt
		plan.Result.Changed = true
	}

	if bundle.Memory != nil {
		if nextMem, memChanged := applyPortableMemoryFieldLevel(cfg.Memory, bundle.Memory, opts.LocalSettingsFieldUpdatedAt, bundle.SettingsFieldUpdatedAt, remoteHost, localHost, mergedSettingsFieldTS); memChanged {
			plan.Changes.Memory = true
			plan.nextMem = nextMem
			plan.Result.Changed = true
		}
	}
	if bundle.BackgroundModel != nil {
		if nextBG, bgChanged := applyPortableBackgroundModel(cfg.BackgroundModel, bundle.BackgroundModel, remoteHost, localHost); bgChanged {
			plan.Changes.BackgroundModel = true
			plan.nextBGModel = nextBG
			plan.Result.Changed = true
		}
	}
	if bundle.VoicePolishModel != nil {
		if nextVP, vpChanged := applyPortableBackgroundModel(cfg.VoicePolishModel, bundle.VoicePolishModel, remoteHost, localHost); vpChanged {
			plan.Changes.VoicePolishModel = true
			plan.nextVoicePolish = nextVP
			plan.Result.Changed = true
		}
	}
	if bundle.VoiceASR != nil {
		if nextASR, asrChanged := applyPortableVoiceASR(cfg.VoiceASR, bundle.VoiceASR, remoteHost, localHost); asrChanged {
			plan.Changes.VoiceASR = true
			plan.nextVoiceASR = nextASR
			plan.Result.Changed = true
		}
	}
	if bundle.VoicePrefs != nil {
		if nextVP, vpChanged := applyPortableVoicePrefsFieldLevel(cfg.VoicePrefs, bundle.VoicePrefs, opts.LocalSettingsFieldUpdatedAt, bundle.SettingsFieldUpdatedAt, remoteHost, localHost, mergedSettingsFieldTS); vpChanged {
			plan.Changes.VoicePrefs = true
			plan.nextVoicePrefs = nextVP
			plan.Result.Changed = true
		}
	}
	if bundle.MeshSchedule != nil {
		if nextMesh, meshChanged := applyPortableMeshSchedule(cfg.Mesh, bundle.MeshSchedule, remoteHost, localHost); meshChanged {
			plan.Changes.MeshSchedule = true
			plan.nextMesh = nextMesh
			plan.Result.Changed = true
		}
	}
	if len(bundle.DeviceTokens) > 0 {
		if nextTokens, tokensChanged := MergePortableDeviceTokens(cfg.HTTP.DeviceTokens, bundle.DeviceTokens); tokensChanged {
			plan.Changes.DeviceTokens = true
			plan.nextDeviceTokens = nextTokens
			plan.bundleDeviceTokens = append([]DeviceTokenConfig(nil), bundle.DeviceTokens...)
			plan.Result.Changed = true
		}
	}
	if bundle.VaultSecurity != nil {
		if nextVS, vsChanged := applyPortableVaultSecurityFieldLevel(cfg.VaultSecurity, bundle.VaultSecurity, opts.LocalSettingsFieldUpdatedAt, bundle.SettingsFieldUpdatedAt, remoteHost, localHost, mergedSettingsFieldTS); vsChanged {
			plan.Changes.VaultSecurity = true
			plan.nextVaultSecurity = nextVS
			plan.Result.Changed = true
		}
	}
	if bundle.UIMode != nil {
		if nextUM, umChanged := applyPortableUIModeFieldLevel(cfg.UIMode, bundle.UIMode, opts.LocalSettingsFieldUpdatedAt, bundle.SettingsFieldUpdatedAt, remoteHost, localHost, mergedSettingsFieldTS); umChanged {
			plan.Changes.UIMode = true
			plan.nextUIMode = nextUM
			plan.Result.Changed = true
		}
	}
	if bundle.QuotaAlerts != nil {
		if nextQA, qaChanged := applyPortableQuotaAlerts(cfg.QuotaAlerts, bundle.QuotaAlerts, remoteHost, localHost); qaChanged {
			plan.Changes.QuotaAlerts = true
			plan.nextQuotaAlerts = nextQA
			plan.Result.Changed = true
		}
	}
	if bundle.PushCategories != nil {
		if nextPC, nextPCAt, nextPCBy, pcChanged := applyPortablePushCategoriesFieldLevel(
			cfg.Push.Categories, cfg.PushCategoriesUpdatedAt, cfg.PushCategoriesUpdatedBy, opts.LocalSettingsFieldUpdatedAt,
			bundle.PushCategories, bundle.PushCategoriesUpdatedAt, bundle.PushCategoriesUpdatedBy, bundle.SettingsFieldUpdatedAt,
			remoteHost, localHost, mergedSettingsFieldTS,
		); pcChanged {
			plan.Changes.PushCategories = true
			plan.nextPushCats, plan.nextPushCatsAt, plan.nextPushCatsBy = nextPC, nextPCAt, nextPCBy
			plan.Result.Changed = true
		}
	}
	if nextMCPAllow, nextMCPDeny, nextMCPAt, mcpChanged := applyPortableMCPPolicyFieldLevel(
		cfg.MCPAllow, cfg.MCPDeny, cfg.MCPPolicyUpdatedAt, opts.LocalSettingsFieldUpdatedAt,
		bundle.MCPAllow, bundle.MCPDeny, bundle.MCPPolicyUpdatedAt, bundle.SettingsFieldUpdatedAt,
		remoteHost, localHost, mergedSettingsFieldTS,
	); mcpChanged {
		plan.Changes.MCPPolicy = true
		plan.nextMCPAllow, plan.nextMCPDeny, plan.nextMCPPolicyAt = nextMCPAllow, nextMCPDeny, nextMCPAt
		plan.Result.Changed = true
	}
	if len(mergedSettingsFieldTS) > 0 && plan.Result.Changed {
		plan.MetaDelta.SettingsFieldUpdatedAt = mergedSettingsFieldTS
	}

	if !bundle.SettingsOnly && (len(bundle.Projects) > 0 || len(bundle.DeletedProjects) > 0) {
		nextProjs, projChanged, collisions := mergePortableProjectsWithOptions(
			cfg.Projects, bundle.Projects, bundle.DeletedProjects,
			opts.LocalProjectMeta, opts.SkipProjects,
		)
		plan.Result.ProjectCollisions = collisions
		if projChanged {
			plan.Changes.Projects = true
			plan.nextProjects = nextProjs
			plan.Result.Changed = true
			projByID := make(map[string]project.ProjectConfig, len(nextProjs))
			for _, p := range nextProjs {
				projByID[strings.TrimSpace(p.ID)] = p
			}
			for _, rp := range bundle.Projects {
				pid := strings.TrimSpace(rp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if curProj, ok := projByID[pid]; ok {
					by := cmp.Or(remoteHost, localHost)
					plan.MetaDelta.Projects = append(plan.MetaDelta.Projects, PortableProjectMetaDelta{
						ProjectID: pid,
						Upsert:    true,
						UpdatedAt: curProj.UpdatedAt,
						UpdatedBy: by,
						Project:   curProj,
					})
				}
			}
			for _, dp := range bundle.DeletedProjects {
				pid := strings.TrimSpace(dp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if _, stillActive := projByID[pid]; stillActive {
					continue
				}
				by := strings.TrimSpace(dp.UpdatedBy)
				if by == "" {
					by = remoteHost
				}
				plan.MetaDelta.Projects = append(plan.MetaDelta.Projects, PortableProjectMetaDelta{
					ProjectID: pid,
					Deleted:   true,
					UpdatedAt: dp.DeletedAt,
					UpdatedBy: by,
				})
			}
		}
	}

	nextPrimary, primaryChanged := applyPortablePrimaryBot(
		cfg.PrimaryBotID, opts.LocalPrimaryBotUpdatedAt,
		bundle.PrimaryBotID, bundle.PrimaryBotUpdatedAt,
		activeBots, remoteHost, localHost,
	)
	if primaryChanged {
		plan.Changes.PrimaryBot = true
		plan.nextPrimary = nextPrimary
		plan.Result.Changed = true
		if nextPrimary != "" {
			plan.MetaDelta.PrimaryBotID = nextPrimary
			plan.MetaDelta.PrimaryBotUpdatedAt = bundle.PrimaryBotUpdatedAt
		}
	}

	nextPinned, nextPinnedAt, pinnedChanged := applyPortablePinnedBots(
		cfg.PinnedBots, cfg.PinnedBotsUpdatedAt,
		bundle.PinnedBots, bundle.PinnedBotsUpdatedAt,
		activeBots, remoteHost, localHost,
	)
	if pinnedChanged {
		plan.Changes.PinnedBots = true
		plan.nextPinned, plan.nextPinnedAt = nextPinned, nextPinnedAt
		plan.Result.Changed = true
	}

	return plan, nil
}

// ApplyToMemory applies the precomputed plan directly to an in-memory HubConfig.
// It performs no I/O and cannot fail.
func (p *PortableMergePlan) ApplyToMemory(cfg *HubConfig) {
	if p == nil || cfg == nil || !p.Result.Changed {
		return
	}
	if p.Changes.DefaultHarness {
		cfg.DefaultHarness, cfg.DefaultHarnessUpdatedAt = p.nextDefHarness, p.nextDefHarnessAt
	}
	if p.Changes.CustomHarnesses {
		cfg.CustomHarnesses, cfg.CustomHarnessesUpdatedAt = CloneCustomHarnesses(p.nextCustomHarnesses), p.nextCustomHarnessesAt
	}
	if p.Changes.DefaultModels {
		cfg.DefaultModel, cfg.DefaultModels, cfg.DefaultModelsUpdatedAt = p.nextDefModel, maps.Clone(p.nextDefModels), p.nextDefModelsAt
	}
	if p.Changes.DesktopWorker {
		cfg.DesktopHarness, cfg.DesktopModel, cfg.DesktopWorkerUpdatedAt = p.nextDeskHarness, p.nextDeskModel, p.nextDeskWorkerAt
	}
	if p.Changes.SubagentWorker {
		cfg.SubagentHarness, cfg.SubagentModel, cfg.SubagentWorkerUpdatedAt = p.nextSubHarness, p.nextSubModel, p.nextSubWorkerAt
	}
	if p.botsSliceChanged {
		cfg.Bots = p.nextBots
	}
	if p.Changes.SessionContext {
		cfg.SessionContext = ExportPortableSessionContext(p.nextSessionCtx)
	}
	if p.Changes.DefaultPermissionMode {
		cfg.DefaultPermissionMode, cfg.DefaultPermissionModeUpdatedAt = p.nextDefPerm, p.nextDefPermAt
	}
	if p.Changes.DefaultRunningSendMode {
		cfg.DefaultRunningSendMode, cfg.DefaultRunningSendModeUpdatedAt = p.nextDefRunSend, p.nextDefRunSendAt
	}
	if p.Changes.DefaultTimezone {
		cfg.DefaultTimezone, cfg.DefaultTimezoneUpdatedAt = p.nextDefTz, p.nextDefTzAt
	}
	if p.Changes.CoordinatorCanApprove {
		cfg.CoordinatorCanApprove, cfg.CoordinatorCanApproveUpdatedAt = cloneBoolPtr(p.nextCoordApprove), p.nextCoordApproveAt
	}
	if p.Changes.ComposerPredictionsEnabled {
		cfg.ComposerPredictionsEnabled, cfg.ComposerPredictionsEnabledUpdatedAt = cloneBoolPtr(p.nextComposerPredictions), p.nextComposerPredictionsAt
	}
	if p.Changes.Memory {
		cfg.Memory = cloneMemoryConfigPlan(p.nextMem)
	}
	if p.Changes.BackgroundModel {
		cfg.BackgroundModel = CloneBackgroundModelConfig(p.nextBGModel)
	}
	if p.Changes.VoicePolishModel {
		cfg.VoicePolishModel = CloneBackgroundModelConfig(p.nextVoicePolish)
	}
	if p.Changes.VoiceASR {
		cfg.VoiceASR = CloneVoiceASRConfig(p.nextVoiceASR)
	}
	if p.Changes.VoicePrefs {
		cfg.VoicePrefs = CloneVoicePrefsConfig(p.nextVoicePrefs)
	}
	if p.Changes.MeshSchedule {
		cfg.Mesh = CloneMeshConfig(p.nextMesh)
	}
	if p.Changes.DeviceTokens {
		cfg.HTTP.DeviceTokens = append([]DeviceTokenConfig(nil), p.nextDeviceTokens...)
	}
	if p.Changes.VaultSecurity {
		cfg.VaultSecurity = CloneVaultSecurityConfig(p.nextVaultSecurity)
	}
	if p.Changes.UIMode {
		cfg.UIMode = CloneUIModeConfig(p.nextUIMode)
	}
	if p.Changes.QuotaAlerts {
		cfg.QuotaAlerts = CloneQuotaAlertsConfig(p.nextQuotaAlerts)
	}
	if p.Changes.PushCategories {
		cfg.Push.Categories = ClonePushCategoriesConfig(p.nextPushCats)
		cfg.PushCategoriesUpdatedAt = p.nextPushCatsAt
		cfg.PushCategoriesUpdatedBy = p.nextPushCatsBy
	}
	if p.Changes.MCPPolicy {
		cfg.MCPAllow = CloneStringSlice(p.nextMCPAllow)
		cfg.MCPDeny = CloneStringSlice(p.nextMCPDeny)
		cfg.MCPPolicyUpdatedAt = p.nextMCPPolicyAt
	}
	if p.Changes.Projects {
		cfg.Projects = CloneProjects(p.nextProjects)
	}
	if p.Changes.PrimaryBot {
		cfg.PrimaryBotID = p.nextPrimary
	}
	if p.Changes.PinnedBots {
		if len(p.nextPinned) > 0 {
			cfg.PinnedBots = append([]string(nil), p.nextPinned...)
		} else {
			cfg.PinnedBots = nil
		}
		cfg.PinnedBotsUpdatedAt = p.nextPinnedAt
	}
}

// ApplyToRaw applies the precomputed plan to an unexpanded on-disk HubConfig
// (inside config.UpdateRaw), strictly preserving all ${ENV_VAR} placeholders,
// local-only secrets (API keys, webhook secrets, relay tokens), and inherited
// empty-string conventions so plaintext secrets never leak to disk.
func (p *PortableMergePlan) ApplyToRaw(raw *HubConfig) error {
	if p == nil || raw == nil || !p.Result.Changed {
		return nil
	}
	if p.Changes.PrimaryBot {
		raw.PrimaryBotID = p.nextPrimary
	}
	if p.Changes.PinnedBots {
		if len(p.nextPinned) > 0 {
			raw.PinnedBots = append([]string(nil), p.nextPinned...)
		} else {
			raw.PinnedBots = nil
		}
		raw.PinnedBotsUpdatedAt = p.nextPinnedAt
	}
	if p.Changes.SessionContext {
		raw.SessionContext = ExportPortableSessionContext(p.nextSessionCtx)
	}
	if p.Changes.DefaultPermissionMode {
		raw.DefaultPermissionMode, raw.DefaultPermissionModeUpdatedAt = p.nextDefPerm, p.nextDefPermAt
	}
	if p.Changes.DefaultHarness {
		if !ContainsEnvRef(raw.DefaultHarness) {
			raw.DefaultHarness = p.nextDefHarness
		}
		raw.DefaultHarnessUpdatedAt = p.nextDefHarnessAt
	}
	if p.Changes.CustomHarnesses {
		raw.CustomHarnesses = applyCustomHarnessesPlanToRaw(raw.CustomHarnesses, p.nextCustomHarnesses)
		raw.CustomHarnessesUpdatedAt = p.nextCustomHarnessesAt
	}
	if p.Changes.DefaultModels {
		if !ContainsEnvRef(raw.DefaultModel) {
			raw.DefaultModel = p.nextDefModel
		}
		if len(p.nextDefModels) == 0 {
			var keptEnv map[string]string
			for k, v := range raw.DefaultModels {
				if ContainsEnvRef(v) {
					if keptEnv == nil {
						keptEnv = make(map[string]string)
					}
					keptEnv[k] = v
				}
			}
			raw.DefaultModels = keptEnv
		} else {
			merged := make(map[string]string, len(p.nextDefModels))
			for k, v := range p.nextDefModels {
				merged[k] = v
			}
			for k, v := range raw.DefaultModels {
				if ContainsEnvRef(v) {
					merged[k] = v
				}
			}
			raw.DefaultModels = merged
		}
		raw.DefaultModelsUpdatedAt = p.nextDefModelsAt
	}
	if p.Changes.DesktopWorker {
		if !ContainsEnvRef(raw.DesktopHarness) {
			raw.DesktopHarness = p.nextDeskHarness
		}
		if !ContainsEnvRef(raw.DesktopModel) {
			raw.DesktopModel = p.nextDeskModel
		}
		raw.DesktopWorkerUpdatedAt = p.nextDeskWorkerAt
	}
	if p.Changes.SubagentWorker {
		if !ContainsEnvRef(raw.SubagentHarness) {
			raw.SubagentHarness = p.nextSubHarness
		}
		if !ContainsEnvRef(raw.SubagentModel) {
			raw.SubagentModel = p.nextSubModel
		}
		raw.SubagentWorkerUpdatedAt = p.nextSubWorkerAt
	}
	if p.Changes.DefaultRunningSendMode {
		raw.DefaultRunningSendMode, raw.DefaultRunningSendModeUpdatedAt = p.nextDefRunSend, p.nextDefRunSendAt
	}
	if p.Changes.DefaultTimezone {
		raw.DefaultTimezone, raw.DefaultTimezoneUpdatedAt = p.nextDefTz, p.nextDefTzAt
	}
	if p.Changes.CoordinatorCanApprove {
		raw.CoordinatorCanApprove, raw.CoordinatorCanApproveUpdatedAt = cloneBoolPtr(p.nextCoordApprove), p.nextCoordApproveAt
	}
	if p.Changes.ComposerPredictionsEnabled {
		raw.ComposerPredictionsEnabled, raw.ComposerPredictionsEnabledUpdatedAt = cloneBoolPtr(p.nextComposerPredictions), p.nextComposerPredictionsAt
	}
	if p.Changes.Memory && p.nextMem != nil {
		raw.Memory = applyMemoryPlanToRaw(raw.Memory, p.nextMem)
	}
	if p.Changes.BackgroundModel && p.nextBGModel != nil {
		raw.BackgroundModel = applyBackgroundModelPlanToRaw(raw.BackgroundModel, p.nextBGModel)
	}
	if p.Changes.VoicePolishModel && p.nextVoicePolish != nil {
		raw.VoicePolishModel = applyBackgroundModelPlanToRaw(raw.VoicePolishModel, p.nextVoicePolish)
	}
	if p.Changes.VoiceASR && p.nextVoiceASR != nil {
		raw.VoiceASR = applyVoiceASRPlanToRaw(raw.VoiceASR, p.nextVoiceASR)
	}
	if p.Changes.VoicePrefs {
		raw.VoicePrefs = CloneVoicePrefsConfig(p.nextVoicePrefs)
	}
	if p.Changes.MeshSchedule && p.nextMesh != nil {
		raw.Mesh = applyMeshSchedulePlanToRaw(raw.Mesh, p.nextMesh)
	}
	if p.Changes.DeviceTokens && len(p.bundleDeviceTokens) > 0 {
		if nextTokens, tokensChanged := MergePortableDeviceTokens(raw.HTTP.DeviceTokens, p.bundleDeviceTokens); tokensChanged {
			raw.HTTP.DeviceTokens = nextTokens
		}
	}
	if p.Changes.VaultSecurity {
		raw.VaultSecurity = CloneVaultSecurityConfig(p.nextVaultSecurity)
	}
	if p.Changes.UIMode {
		raw.UIMode = CloneUIModeConfig(p.nextUIMode)
	}
	if p.Changes.QuotaAlerts {
		raw.QuotaAlerts = CloneQuotaAlertsConfig(p.nextQuotaAlerts)
	}
	if p.Changes.PushCategories {
		raw.Push.Categories = ClonePushCategoriesConfig(p.nextPushCats)
		raw.PushCategoriesUpdatedAt = p.nextPushCatsAt
		raw.PushCategoriesUpdatedBy = p.nextPushCatsBy
	}
	if p.Changes.MCPPolicy {
		raw.MCPAllow = CloneStringSlice(p.nextMCPAllow)
		raw.MCPDeny = CloneStringSlice(p.nextMCPDeny)
		raw.MCPPolicyUpdatedAt = p.nextMCPPolicyAt
	}
	if p.Changes.Projects {
		raw.Projects = applyProjectsPlanToRaw(raw.Projects, p.nextProjects)
	}
	if len(p.botOps) > 0 {
		rawIdx := make(map[string]int, len(raw.Bots))
		for i, b := range raw.Bots {
			rawIdx[b.ID] = i
		}
		for _, op := range p.botOps {
			if op.deleted {
				if idx, ok := rawIdx[op.id]; ok {
					raw.Bots = append(raw.Bots[:idx], raw.Bots[idx+1:]...)
					delete(rawIdx, op.id)
					for i, b := range raw.Bots {
						rawIdx[b.ID] = i
					}
				}
				continue
			}
			resolved, appliedPB := op.resolved, op.appliedPB
			if idx, ok := rawIdx[op.id]; ok {
				cur := raw.Bots[idx]
				cur.Name, cur.Tag, cur.Description, cur.Avatar, cur.Color, cur.PrivateSessions, cur.WorkspaceSandbox, cur.ProjectTarget = resolved.Name, resolved.Tag, resolved.Description, resolved.Avatar, resolved.Color, resolved.PrivateSessions, resolved.WorkspaceSandbox, resolved.ProjectTarget
				if appliedPB.Harness != nil && !ContainsEnvRef(cur.Harness) {
					cur.Harness = portableBotHarness(resolved)
				}
				if appliedPB.Model != nil && !ContainsEnvRef(cur.Model) {
					cur.Model = portableBotModel(resolved)
				}
				if appliedPB.ModelOptions != nil {
					cur.ModelOptions = CloneModelOptions(resolved.ModelOptions)
				}
				if appliedPB.SubagentHarness != nil && !ContainsEnvRef(cur.SubagentHarness) {
					cur.SubagentHarness = strings.TrimSpace(resolved.SubagentHarness)
				}
				if appliedPB.SubagentModel != nil && !ContainsEnvRef(cur.SubagentModel) {
					cur.SubagentModel = strings.TrimSpace(resolved.SubagentModel)
				}
				if appliedPB.DesktopTarget != nil {
					cur.DesktopTarget = resolved.DesktopTarget
				}
				cur.AllowedProjects = CloneAllowedProjects(resolved.AllowedProjects)
				cur.EnvRefs = CloneEnvRefs(resolved.EnvRefs)
				cur.MCPAllow = CloneStringSlice(resolved.MCPAllow)
				cur.MCPDeny = CloneStringSlice(resolved.MCPDeny)
				cur.RequiresBins = CloneStringSlice(resolved.RequiresBins)
				cur.SetupCommand = strings.TrimSpace(resolved.SetupCommand)
				cur.AutoApprove = cloneBoolPtr(resolved.AutoApprove)
				cur.PermissionMode = portableBotPermissionMode(resolved)
				cur.TimeoutSec = portableBotTimeoutSec(resolved)
				cur.BrowserMode = resolved.BrowserMode
				cur.CoordinatorCanApprove = cloneBoolPtr(resolved.CoordinatorCanApprove)
				cur.SessionContext = ExportPortableSessionContext(resolved.SessionContext)
				cur.Schedules = mergeSchedulesWithTombstones(cur.Schedules, appliedPB.Schedules, appliedPB.DeletedSchedules, op.localMeta, appliedPB.UpdatedAt, op.forceRemote)
				raw.Bots[idx] = cur
			} else {
				rawIdx[op.id] = len(raw.Bots)
				raw.Bots = append(raw.Bots, BotConfig{
					ID:                    op.id,
					Name:                  resolved.Name,
					Tag:                   resolved.Tag,
					Description:           resolved.Description,
					Avatar:                resolved.Avatar,
					Color:                 resolved.Color,
					Workspace:             "./workspaces/" + op.id,
					Harness:               portableBotHarness(resolved),
					Model:                 portableBotModel(resolved),
					ModelOptions:          CloneModelOptions(resolved.ModelOptions),
					SubagentHarness:       strings.TrimSpace(resolved.SubagentHarness),
					SubagentModel:         strings.TrimSpace(resolved.SubagentModel),
					PrivateSessions:       resolved.PrivateSessions,
					WorkspaceSandbox:      resolved.WorkspaceSandbox,
					DesktopTarget:         resolved.DesktopTarget,
					ProjectTarget:         resolved.ProjectTarget,
					AllowedProjects:       CloneAllowedProjects(resolved.AllowedProjects),
					EnvRefs:               CloneEnvRefs(resolved.EnvRefs),
					MCPAllow:              CloneStringSlice(resolved.MCPAllow),
					MCPDeny:               CloneStringSlice(resolved.MCPDeny),
					RequiresBins:          CloneStringSlice(resolved.RequiresBins),
					SetupCommand:          strings.TrimSpace(resolved.SetupCommand),
					AutoApprove:           cloneBoolPtr(resolved.AutoApprove),
					PermissionMode:        portableBotPermissionMode(resolved),
					TimeoutSec:            portableBotTimeoutSec(resolved),
					BrowserMode:           resolved.BrowserMode,
					CoordinatorCanApprove: cloneBoolPtr(resolved.CoordinatorCanApprove),
					SessionContext:        ExportPortableSessionContext(resolved.SessionContext),
					Schedules:             mergeSchedulesWithTombstones(nil, appliedPB.Schedules, appliedPB.DeletedSchedules, op.localMeta, appliedPB.UpdatedAt, op.forceRemote),
				})
			}
		}
	}
	return nil
}

func cloneMemoryConfigPlan(m *MemoryConfig) *MemoryConfig {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Enabled = cloneBoolPtr(m.Enabled)
	cp.DisableClaudeAutoMemory = cloneBoolPtr(m.DisableClaudeAutoMemory)
	if m.Dream != nil {
		d := *m.Dream
		d.Enabled = cloneBoolPtr(m.Dream.Enabled)
		cp.Dream = &d
	}
	if m.Embedding != nil {
		e := *m.Embedding
		cp.Embedding = &e
	}
	return &cp
}

func applyBackgroundModelPlanToRaw(raw, planned *BackgroundModelConfig) *BackgroundModelConfig {
	next := CloneBackgroundModelConfig(planned)
	if next == nil {
		return raw
	}
	if raw != nil {
		if next.APIKeyVaultRef != "" && !ContainsEnvRef(raw.APIKey) {
			next.APIKey = ""
		} else {
			next.APIKey = raw.APIKey
		}
		if ContainsEnvRef(raw.BaseURL) {
			next.BaseURL = raw.BaseURL
		}
		if ContainsEnvRef(raw.Model) {
			next.Model = raw.Model
		}
	} else {
		next.APIKey = ""
	}
	return next
}

func applyVoiceASRPlanToRaw(raw, planned *VoiceASRConfig) *VoiceASRConfig {
	next := CloneVoiceASRConfig(planned)
	if next == nil {
		return raw
	}
	if raw != nil {
		if next.APIKeyVaultRef != "" && !ContainsEnvRef(raw.APIKey) {
			next.APIKey = ""
		} else {
			next.APIKey = raw.APIKey
		}
		if ContainsEnvRef(raw.BaseURL) {
			next.BaseURL = raw.BaseURL
		}
		if ContainsEnvRef(raw.Model) {
			next.Model = raw.Model
		}
	} else {
		next.APIKey = ""
	}
	return next
}

func applyMemoryPlanToRaw(raw, planned *MemoryConfig) *MemoryConfig {
	next := cloneMemoryConfigPlan(planned)
	if next == nil {
		return raw
	}
	if raw != nil {
		if raw.Dream != nil && ContainsEnvRef(raw.Dream.Model) && next.Dream != nil {
			next.Dream.Model = raw.Dream.Model
		}
		if next.Embedding != nil {
			if raw.Embedding != nil {
				if next.Embedding.APIKeyVaultRef != "" && !ContainsEnvRef(raw.Embedding.APIKey) {
					next.Embedding.APIKey = ""
				} else {
					next.Embedding.APIKey = raw.Embedding.APIKey
				}
				next.Embedding.IdleTimeoutSec = raw.Embedding.IdleTimeoutSec
				next.Embedding.MirrorURL = raw.Embedding.MirrorURL
				if ContainsEnvRef(raw.Embedding.BaseURL) {
					next.Embedding.BaseURL = raw.Embedding.BaseURL
				}
				if ContainsEnvRef(raw.Embedding.Model) {
					next.Embedding.Model = raw.Embedding.Model
				}
			} else {
				next.Embedding.APIKey = ""
			}
		}
	} else if next.Embedding != nil {
		next.Embedding.APIKey = ""
	}
	return next
}

func applyMeshSchedulePlanToRaw(raw, planned *MeshConfig) *MeshConfig {
	var next *MeshConfig
	if raw != nil {
		next = CloneMeshConfig(raw)
	} else {
		next = &MeshConfig{}
	}
	next.DeviceOrder = CloneStringSlice(planned.DeviceOrder)
	next.OnDemandDevices = CloneStringSlice(planned.OnDemandDevices)
	next.DeviceOrderUpdatedAt = planned.DeviceOrderUpdatedAt
	return next
}

func applyProjectsPlanToRaw(raw, planned []project.ProjectConfig) []project.ProjectConfig {
	next := CloneProjects(planned)
	if len(raw) == 0 {
		return next
	}
	rawByID := make(map[string]project.ProjectConfig, len(raw))
	for _, p := range raw {
		rawByID[strings.TrimSpace(p.ID)] = p
	}
	for i := range next {
		cur, ok := rawByID[strings.TrimSpace(next[i].ID)]
		if !ok {
			continue
		}
		if ContainsEnvRef(cur.Relay.URL) {
			next[i].Relay.URL = cur.Relay.URL
		}
		if cur.Upstream != nil && ContainsEnvRef(cur.Upstream.URL) {
			if next[i].Upstream == nil {
				u := *cur.Upstream
				next[i].Upstream = &u
			} else {
				next[i].Upstream.URL = cur.Upstream.URL
			}
		}
	}
	return next
}

func applyCustomHarnessesPlanToRaw(raw, planned []CustomHarnessConfig) []CustomHarnessConfig {
	next := CloneCustomHarnesses(planned)
	if len(raw) == 0 {
		return next
	}
	rawByID := make(map[string]CustomHarnessConfig, len(raw))
	for _, h := range raw {
		rawByID[strings.TrimSpace(h.ID)] = h
	}
	for i := range next {
		cur, ok := rawByID[strings.TrimSpace(next[i].ID)]
		if !ok {
			continue
		}
		if ContainsEnvRef(cur.Command) {
			next[i].Command = cur.Command
		}
		if ContainsEnvRef(cur.ConfigDir) {
			next[i].ConfigDir = cur.ConfigDir
		}
		for k, v := range cur.Env {
			if ContainsEnvRef(v) || isSecretEnvKey(k) {
				if next[i].Env == nil {
					next[i].Env = make(map[string]string)
				}
				if _, exists := next[i].Env[k]; !exists || ContainsEnvRef(v) {
					next[i].Env[k] = v
				}
			}
		}
	}
	return next
}
