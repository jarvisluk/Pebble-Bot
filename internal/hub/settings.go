package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const localSetupCompletedMetaKey = "local_setup_completed"

type NodeSettingsSnapshot struct {
	ID                  string              `json:"id,omitempty"`
	Name                string              `json:"name,omitempty"`
	PriorityTier        string              `json:"priorityTier"`
	PriorityWeight      int                 `json:"priorityWeight"`
	Permissions         []string            `json:"permissions"`
	PermissionsExplicit bool                `json:"permissionsExplicit"`
	MaxPermissionMode   string              `json:"maxPermissionMode,omitempty"`
	HomeDir             string              `json:"homeDir,omitempty"`
	RestrictWorkspaces  bool                `json:"restrictWorkspaces"`
	Workspaces          []NodeWorkspaceView `json:"workspaces,omitempty"`
}

func defaultCanonicalNodePermissions() []string {
	return []string{node.PermAgent, node.PermExec, node.PermFiles, node.PermDesktop}
}

func (h *Hub) LocalNodeMaxPermissionMode() string {
	return h.localNodeMaxPermissionMode()
}

func (h *Hub) NodeSettings() NodeSettingsSnapshot {
	h.lanesMu.RLock()
	var nc *config.NodeConfig
	if h.cfg != nil {
		nc = h.cfg.Node
	}
	snap := NodeSettingsSnapshot{
		PriorityTier:   nc.EffectivePriorityTier(),
		PriorityWeight: nc.EffectivePriorityWeight(),
		Permissions:    defaultCanonicalNodePermissions(),
	}
	if nc != nil {
		snap.ID, snap.Name = strings.TrimSpace(nc.ID), strings.TrimSpace(nc.Name)
		if nc.Permissions != nil {
			snap.PermissionsExplicit = true
			valid, err := node.ValidatePermissionsList(nc.Permissions)
			if err != nil {
				valid = node.ValidPerms(nc.Permissions)
			}
			if valid == nil {
				valid = []string{}
			}
			snap.Permissions = valid
		}
		if norm, err := config.NormalizePermissionMode(nc.MaxPermissionMode); err == nil && norm != config.PermissionModeAuto {
			snap.MaxPermissionMode = norm
		}
	}
	h.lanesMu.RUnlock()
	if snap.Name == "" {
		if snap.ID != "" {
			snap.Name = snap.ID
		} else {
			snap.Name = strings.TrimSpace(h.HostID())
		}
	}
	wsSnap := h.ListNodeWorkspaces()
	snap.HomeDir = wsSnap.HomeDir
	snap.RestrictWorkspaces = wsSnap.RestrictWorkspaces
	snap.Workspaces = wsSnap.Workspaces
	return snap
}
func (h *Hub) SetNodePermissions(perms []string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	norm, err := node.ValidatePermissionsList(perms)
	if err != nil {
		return err
	}
	if norm == nil {
		norm = []string{}
	}
	h.lanesMu.Lock()
	if h.cfg.ConfigPath != "" {
		normCopy := append([]string{}, norm...)
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.Permissions = append([]string{}, normCopy...)
				return nil
			},
		); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	var nextNode config.NodeConfig
	if h.cfg.Node != nil {
		nextNode = *h.cfg.Node
	}
	nextNode.Permissions = append([]string{}, norm...)
	h.cfg.Node = &nextNode
	h.lanesMu.Unlock()
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": h.HostID(), "permissions": norm})
	return nil
}
func (h *Hub) SetNodeMaxPermissionMode(mode string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	norm, err := config.NormalizePermissionMode(mode)
	if err != nil {
		return err
	}
	if norm == config.PermissionModeAuto {
		norm = ""
	}
	h.lanesMu.Lock()
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.MaxPermissionMode = norm
				return nil
			},
		); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	var nextNode config.NodeConfig
	if h.cfg.Node != nil {
		nextNode = *h.cfg.Node
	}
	nextNode.MaxPermissionMode = norm
	h.cfg.Node = &nextNode
	h.lanesMu.Unlock()
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": h.HostID(), "maxPermissionMode": norm})
	return nil
}
func (h *Hub) SetNodePriority(tier *string, weight *int) error {
	if tier == nil && weight == nil {
		return nil
	}
	var normTier string
	if tier != nil {
		var err error
		if normTier, err = protocol.NormalizePriorityTier(*tier); err != nil {
			return err
		}
		normTier = cmp.Or(normTier, protocol.PeerPriorityStandard)
	}
	if weight != nil {
		if err := protocol.ValidatePriorityWeight(*weight); err != nil {
			return err
		}
	}
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	nextTier, nextWeight := h.cfg.Node.EffectivePriorityTier(), 0
	if h.cfg.Node != nil {
		nextWeight = h.cfg.Node.PriorityWeight
	}
	if tier != nil {
		if nextTier = normTier; weight == nil {
			nextWeight = 0
		}
	}
	if weight != nil {
		nextWeight = *weight
	}
	if nextTier == protocol.PeerPriorityClientOnly {
		nextWeight = 0
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawFast(
			h.cfg,
			func(raw *config.HubConfig) error {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.PriorityTier = nextTier
				raw.Node.PriorityWeight = nextWeight
				return nil
			},
		); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
	}
	var nextNode config.NodeConfig
	if h.cfg.Node != nil {
		nextNode = *h.cfg.Node
	}
	nextNode.PriorityTier = nextTier
	nextNode.PriorityWeight = nextWeight
	h.cfg.Node = &nextNode
	return nil
}
func (h *Hub) SetNodeName(name string) error {
	clean := strings.TrimSpace(name)
	if len(clean) > 64 {
		return errors.New("device name must be at most 64 characters")
	}
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				if raw.Node == nil {
					raw.Node = &config.NodeConfig{}
				}
				raw.Node.Name = clean
				return nil
			},
		); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
	}
	var nextNode config.NodeConfig
	if h.cfg.Node != nil {
		nextNode = *h.cfg.Node
	}
	nextNode.Name = clean
	h.cfg.Node = &nextNode
	return nil
}
func (h *Hub) detectDefaultHarness() string {
	detect := currentDetectHarnessFunc()
	if installed, _ := detect("opencode"); installed {
		return "opencode"
	}
	if h != nil && h.registry != nil {
		for _, r := range h.registry.All() {
			if bd, ok := r.(harness.BinaryDetector); ok && bd.IsCustom() {
				continue
			}
			if installed, _ := detect(r.Kind()); installed {
				return r.Kind()
			}
		}
	}
	return "opencode"
}
func (h *Hub) EffectiveDetectedDefaultHarness() string {
	return h.detectDefaultHarness()
}
func (h *Hub) DefaultHarness() string {
	h.lanesMu.RLock()
	explicit := strings.TrimSpace(h.cfg.DefaultHarness)
	h.lanesMu.RUnlock()
	if explicit != "" {
		return explicit
	}
	return h.detectDefaultHarness()
}
func (h *Hub) SetDefaultHarness(harnessKind string) error {
	return h.applyDefaultHarnessModelsChange(true, harnessKind, false, "", nil)
}
func (h *Hub) SetDefaultHarnessAndModels(harnessKind, defaultModel string, perHarness map[string]string) error {
	return h.applyDefaultHarnessModelsChange(true, harnessKind, true, defaultModel, perHarness)
}
func (h *Hub) applyDefaultHarnessModelsChange(setHarness bool, harnessKind string, setModels bool, defaultModel string, perHarness map[string]string) error {
	var detectedDefault string
	if setHarness {
		harnessKind = strings.TrimSpace(harnessKind)
		if harnessKind != "" {
			if _, err := h.registry.Get(harnessKind); err != nil {
				return err
			}
		} else {
			detectedDefault = h.detectDefaultHarness()
		}
	}
	var clean map[string]string
	if setModels {
		defaultModel = strings.TrimSpace(defaultModel)
		if err := config.ValidateModelID(defaultModel); err != nil {
			return err
		}
		clean = map[string]string{}
		for k, v := range perHarness {
			if v = strings.TrimSpace(v); v != "" {
				if _, err := h.registry.Get(k); err != nil {
					return err
				}
				if err := config.ValidateModelID(v); err != nil {
					return err
				}
				clean[k] = v
			}
		}
	}
	h.lanesMu.Lock()
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	var harnessUpdatedAt, modelsUpdatedAt string
	var prevDefault string
	var prevModels map[string]string
	effHarness := strings.TrimSpace(h.cfg.DefaultHarness)
	if setHarness {
		harnessUpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.DefaultHarnessUpdatedAt)
		h.cfg.DefaultHarness = harnessKind
		h.cfg.DefaultHarnessUpdatedAt = harnessUpdatedAt
		effHarness = harnessKind
		if effHarness == "" {
			effHarness = detectedDefault
		}
	} else if effHarness == "" {
		effHarness = h.cfg.EffectiveDefaultHarness()
	}
	if setModels {
		modelsUpdatedAt = nextMonotonicEmbedTimestamp(h.cfg.DefaultModelsUpdatedAt)
		prevDefault = h.cfg.DefaultModel
		prevModels = make(map[string]string, len(h.cfg.DefaultModels))
		for k, v := range h.cfg.DefaultModels {
			prevModels[k] = v
		}
		h.cfg.DefaultModel = defaultModel
		h.cfg.DefaultModels = clean
		h.cfg.DefaultModelsUpdatedAt = modelsUpdatedAt
	}
	type harnessChangedEntry struct {
		bot         config.BotConfig
		prevHarness string
	}
	var changedSnaps []botLaneSnapshot
	var harnessChangedBots []harnessChangedEntry
	var changedBotIDs []string
	var modelOnlyInvalidateIDs []string
	var permChangedBotIDs []string
	hasSubs := h.hasActiveSubscribers()
	effDefaultPM := h.cfg.EffectiveDefaultPermissionMode()
	for i := range h.cfg.Bots {
		b := &h.cfg.Bots[i]
		prevHarness, prevModel, prevPerm := b.Harness, b.Model, b.EffectivePermissionMode()
		prevSandbox := b.WorkspaceSandbox
		if setHarness && b.HarnessInherited {
			b.Harness = effHarness
		}
		harnessChanged := b.Harness != prevHarness
		if harnessChanged {
			b.ModelOptions = nil
			if b.PermissionModeInherited {
				b.PermissionMode = effDefaultPM
			}
			if runner, err := h.registry.Get(b.Harness); err == nil {
				caps := harness.CapabilitiesOf(runner)
				if !caps.SupportsMode(b.EffectivePermissionMode()) {
					b.PermissionMode = config.PermissionModeAuto
					if !b.PermissionModeInherited {
						b.AutoApprove = nil
					}
				}
				if b.WorkspaceSandbox && !caps.SupportsNativeSandbox {
					b.WorkspaceSandbox = false
				}
			}
		} else if setHarness && b.PermissionModeInherited {
			b.PermissionMode = h.clampPermissionModeForHarness(b.Harness, effDefaultPM)
		}
		if b.ModelInherited {
			b.Model = h.cfg.DefaultModelFor(b.Harness)
		}
		if lane := h.lanes[b.ID]; lane != nil {
			lane.bot.Harness = b.Harness
			lane.bot.Model = b.Model
			lane.bot.ModelOptions = b.ModelOptions
			lane.bot.PermissionMode = b.PermissionMode
			lane.bot.AutoApprove = b.AutoApprove
			lane.bot.WorkspaceSandbox = b.WorkspaceSandbox
			permChanged := b.EffectivePermissionMode() != prevPerm
			sandboxChanged := b.WorkspaceSandbox != prevSandbox
			if harnessChanged || permChanged {
				permChangedBotIDs = append(permChangedBotIDs, b.ID)
			}
			if harnessChanged || b.Model != prevModel || permChanged || sandboxChanged {
				changedBotIDs = append(changedBotIDs, b.ID)
				if harnessChanged {
					lane.sessionGen.Add(1)
					harnessChangedBots = append(harnessChangedBots, harnessChangedEntry{
						bot:         cloneBotsSlice([]config.BotConfig{*b})[0],
						prevHarness: prevHarness,
					})
				} else {
					if !sameConfiguredModelIdentity(b.Harness, prevModel, b.Model, b.Env) {
						lane.sessionGen.Add(1)
						modelOnlyInvalidateIDs = append(modelOnlyInvalidateIDs, b.ID)
					}
					if hasSubs {
						changedSnaps = append(changedSnaps, h.snapshotLaneLocked(lane))
					}
				}
			}
		}
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		var cleanCopy map[string]string
		if setModels {
			cleanCopy = make(map[string]string, len(clean))
			for k, v := range clean {
				cleanCopy[k] = v
			}
		}
		tag := "defaultHarness"
		if setModels && !setHarness {
			tag = "defaultModels"
		} else if setModels && setHarness {
			tag = "defaultHarnessAndModels"
		}
		h.cfgPersist.enqueue(cfgPath, projectRoot, tag, func(raw *config.HubConfig) error {
			if setHarness {
				raw.DefaultHarness = harnessKind
				raw.DefaultHarnessUpdatedAt = harnessUpdatedAt
			}
			if setModels {
				if !(defaultModel == prevDefault && config.ContainsEnvRef(raw.DefaultModel)) {
					raw.DefaultModel = defaultModel
				}
				if len(cleanCopy) == 0 {
					raw.DefaultModels = nil
				} else {
					merged := make(map[string]string, len(cleanCopy))
					for k, v := range cleanCopy {
						if raw.DefaultModels != nil && v == prevModels[k] && config.ContainsEnvRef(raw.DefaultModels[k]) {
							merged[k] = raw.DefaultModels[k]
						} else {
							merged[k] = v
						}
					}
					raw.DefaultModels = merged
				}
				raw.DefaultModelsUpdatedAt = modelsUpdatedAt
			}
			return nil
		})
	}
	for _, hc := range harnessChangedBots {
		if hc.bot.Harness == "claude" {
			_ = config.EnsureWorkspaceSkill(&hc.bot)
		}
		h.InvalidateBotCommandsCache(hc.bot.ID)
		if h.store != nil {
			if switched, existed, _ := h.store.SwitchActiveSessionHarness(hc.bot.ID, hc.prevHarness, hc.bot.Harness, hc.bot.Model); existed {
				text := fmt.Sprintf("Switched harness to %s (continuing session %s).", hc.bot.Harness, switched.ID)
				if hc.prevHarness != "" {
					text = fmt.Sprintf("Switched harness from %s to %s (continuing session %s).", hc.prevHarness, hc.bot.Harness, switched.ID)
				}
				h.appendMessage(state.ChatMessage{
					BotID:     hc.bot.ID,
					SessionID: switched.ID,
					Role:      "system",
					From:      "system",
					Text:      text,
					Notice:    state.NewLocalizedNotice(state.NoticeHarnessSwitched, map[string]string{"from": hc.prevHarness, "to": hc.bot.Harness, "sessionId": switched.ID}),
				})
			}
		}
	}
	for _, id := range permChangedBotIDs {
		h.CancelApprovalsByBot(id)
		h.clearSessionAllow(id)
	}
	if h.store != nil && len(modelOnlyInvalidateIDs) > 0 {
		idsCopy := modelOnlyInvalidateIDs
		h.GoBackground(func() {
			_ = h.store.InvalidateActiveSessionModelContextBatch(idsCopy)
		})
	}
	for _, id := range changedBotIDs {
		h.InvalidateBotStatusCache(id)
	}
	if hasSubs {
		for _, hc := range harnessChangedBots {
			if st, err := h.statusOne(hc.bot.ID); err == nil {
				h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
			}
		}
		for _, snap := range changedSnaps {
			st := h.buildBotStatus(snap)
			h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
		}
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) DefaultRunningSendMode() string {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.EffectiveDefaultRunningSendMode()
}
func (h *Hub) SetDefaultRunningSendMode(mode string) error {
	norm, err := config.NormalizeRunningSendMode(mode)
	if err != nil {
		return err
	}
	h.lanesMu.Lock()
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.DefaultRunningSendModeUpdatedAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.DefaultRunningSendMode = norm
	h.cfg.DefaultRunningSendModeUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "defaultRunningSendMode", func(raw *config.HubConfig) error {
			raw.DefaultRunningSendMode = norm
			raw.DefaultRunningSendModeUpdatedAt = updatedAt
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}

type RoutineTimezoneCount struct {
	Timezone     string `json:"timezone"`
	Count        int    `json:"count"`
	UTCOffsetSec int    `json:"utcOffsetSec"`
}
type RoutineTimezoneSummary struct {
	TotalClockRoutines       int                    `json:"totalClockRoutines"`
	InheritCount             int                    `json:"inheritCount"`
	Pinned                   []RoutineTimezoneCount `json:"pinned,omitempty"`
	DefaultTimezoneOffsetSec int                    `json:"defaultTimezoneOffsetSec"`
}

func (h *Hub) DefaultTimezone() string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.EffectiveDefaultTimezone()
}
func (h *Hub) DefaultTimezoneUpdatedAt() string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return ""
	}
	return strings.TrimSpace(h.cfg.DefaultTimezoneUpdatedAt)
}
func (h *Hub) DefaultLocation() *time.Location {
	if h == nil {
		return time.Local
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.EffectiveDefaultLocation()
}
func (h *Hub) RoutineTimezoneSummary() RoutineTimezoneSummary {
	if h == nil {
		return RoutineTimezoneSummary{}
	}
	now := h.now()
	h.lanesMu.RLock()
	defLoc := h.cfg.EffectiveDefaultLocation()
	if defLoc == nil {
		defLoc = time.Local
	}
	_, defOffset := now.In(defLoc).Zone()
	summary := RoutineTimezoneSummary{DefaultTimezoneOffsetSec: defOffset}
	pinnedCounts := make(map[string]int)
	for _, b := range h.cfg.Bots {
		for _, sc := range b.Schedules {
			if !sc.UsesTimezone() {
				continue
			}
			summary.TotalClockRoutines++
			if tz := strings.TrimSpace(sc.Timezone); tz == "" {
				summary.InheritCount++
			} else {
				pinnedCounts[tz]++
			}
		}
	}
	h.lanesMu.RUnlock()
	if len(pinnedCounts) > 0 {
		summary.Pinned = make([]RoutineTimezoneCount, 0, len(pinnedCounts))
		for tz, cnt := range pinnedCounts {
			offsetSec := 0
			if loc, err := config.ResolveLocation(tz); err == nil && loc != nil {
				_, offsetSec = now.In(loc).Zone()
			}
			summary.Pinned = append(summary.Pinned, RoutineTimezoneCount{
				Timezone:     tz,
				Count:        cnt,
				UTCOffsetSec: offsetSec,
			})
		}
		slices.SortFunc(summary.Pinned, func(a, b RoutineTimezoneCount) int {
			return cmp.Compare(a.Timezone, b.Timezone)
		})
	}
	return summary
}
func (h *Hub) SetDefaultTimezone(tz string) error {
	norm, err := config.NormalizeTimezone(tz)
	if err != nil {
		return err
	}
	h.lanesMu.Lock()
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.DefaultTimezoneUpdatedAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.DefaultTimezone = norm
	h.cfg.DefaultTimezoneUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "defaultTimezone", func(raw *config.HubConfig) error {
			raw.DefaultTimezone = norm
			raw.DefaultTimezoneUpdatedAt = updatedAt
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.notifySchedulesChanged()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) MigratePinnedRoutineTimezones(fromTZ, toTZ, mode string) (int, error) {
	normMode, err := config.NormalizeRoutineTimezoneSyncMode(mode)
	if err != nil {
		return 0, err
	}
	if normMode == config.RoutineTimezoneSyncNone {
		return 0, nil
	}
	normToTZ, err := config.NormalizeTimezone(toTZ)
	if err != nil {
		return 0, err
	}
	if normMode == config.RoutineTimezoneSyncSet && normToTZ == "" {
		return 0, errors.New("syncPinnedRoutines \"set\" requires a non-empty defaultTimezone")
	}
	normFromTZ := strings.TrimSpace(fromTZ)
	if normFromTZ != "" {
		if _, err := config.NormalizeTimezone(normFromTZ); err != nil {
			return 0, fmt.Errorf("invalid migrateFromTimezone %q: %w", fromTZ, err)
		}
	}
	targetTZ := ""
	if normMode == config.RoutineTimezoneSyncSet {
		targetTZ = normToTZ
	}
	now := h.now()
	h.lanesMu.Lock()
	type botMigration struct {
		botID     string
		lane      *botLane
		next      []config.ScheduleConfig
		targetIDs map[string]bool
	}
	var migrations []botMigration
	totalMigrated := 0
	for botID, lane := range h.lanes {
		if len(lane.bot.Schedules) == 0 {
			continue
		}
		var next []config.ScheduleConfig
		var targetIDs map[string]bool
		for i, sc := range lane.bot.Schedules {
			if !sc.UsesTimezone() || !config.TimezoneMatchesMigrationSource(sc.Timezone, normFromTZ, normToTZ, now) {
				continue
			}
			if strings.TrimSpace(sc.Timezone) == targetTZ {
				continue
			}
			if next == nil {
				next = append([]config.ScheduleConfig(nil), lane.bot.Schedules...)
				targetIDs = make(map[string]bool)
			}
			next[i].Timezone = targetTZ
			targetIDs[sc.EffectiveID()] = true
			totalMigrated++
		}
		if len(targetIDs) > 0 {
			migrations = append(migrations, botMigration{botID: botID, lane: lane, next: next, targetIDs: targetIDs})
		}
	}
	if totalMigrated == 0 {
		h.lanesMu.Unlock()
		return 0, nil
	}
	if h.cfg.ConfigPath != "" {
		byBot := make(map[string]map[string]bool, len(migrations))
		for _, m := range migrations {
			byBot[m.botID] = m.targetIDs
		}
		if err := h.cfgPersist.updateRawSync(h.cfg, func(rawCfg *config.HubConfig) error {
			for i := range rawCfg.Bots {
				rb := &rawCfg.Bots[i]
				idSet, ok := byBot[rb.ID]
				if !ok {
					continue
				}
				normExisting := config.NormalizeSchedules(rb.Schedules)
				for j := range rb.Schedules {
					if j < len(normExisting) && idSet[normExisting[j].EffectiveID()] {
						rb.Schedules[j].Timezone = targetTZ
					}
				}
			}
			return nil
		}); err != nil {
			h.lanesMu.Unlock()
			return 0, fmt.Errorf("save config: %w", err)
		}
	}
	for _, m := range migrations {
		h.setBotSchedulesLocked(m.lane, config.NormalizeSchedules(m.next))
	}
	h.lanesMu.Unlock()
	for _, m := range migrations {
		h.InvalidateBotStatusCache(m.botID)
		h.broadcast(Event{Type: "routine_updated", BotID: m.botID, Payload: map[string]any{"botId": m.botID}})
		for rid := range m.targetIDs {
			h.SyncPortableMetaSnapshotForSchedule(m.botID, rid)
		}
	}
	h.InvalidateAppliedPortableHashes()
	h.notifySchedulesChanged()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSyncChange("portable", "")
	return totalMigrated, nil
}
func (h *Hub) StrictHarnessIsolation() bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.EffectiveStrictHarnessIsolation()
}
func (h *Hub) ComposerPredictionsEnabled() bool {
	if h == nil {
		return true
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return true
	}
	return h.cfg.EffectiveComposerPredictionsEnabled()
}
func (h *Hub) SetComposerPredictionsEnabled(enabled bool) error {
	h.lanesMu.Lock()
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.ComposerPredictionsEnabledUpdatedAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	val := enabled
	h.cfg.ComposerPredictionsEnabled = &val
	h.cfg.ComposerPredictionsEnabledUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "composerPredictionsEnabled", func(raw *config.HubConfig) error {
			v := enabled
			raw.ComposerPredictionsEnabled = &v
			raw.ComposerPredictionsEnabledUpdatedAt = updatedAt
			return nil
		})
	}
	if !enabled {
		h.ClearAllComposerPredictions()
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) UIMode() *config.UIModeConfig {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return config.CloneUIModeConfig(h.cfg.UIMode)
}
func (h *Hub) ResolvedUIMode(hostID string) config.ResolvedUIMode {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if hostID == "" {
		hostID = strings.TrimSpace(h.HostID())
	}
	return config.ResolveEffectiveUIMode(h.cfg, hostID)
}
func (h *Hub) SetUIMode(patch *config.UIModeConfig) error {
	norm := config.NormalizeUIModeConfig(patch)
	h.lanesMu.Lock()
	var prevUpdated string
	var prevMode string
	if h.cfg.UIMode != nil {
		prevUpdated = h.cfg.UIMode.UpdatedAt
		prevMode = h.cfg.UIMode.Mode
	}
	updatedAt := nextMonotonicEmbedTimestamp(prevUpdated)
	if norm == nil {
		norm = &config.UIModeConfig{}
	}
	if norm.Mode == "" && prevMode != "" {
		norm.Mode = prevMode
	}
	norm.UpdatedAt = updatedAt
	if norm.UpdatedBy == "" {
		norm.UpdatedBy = strings.TrimSpace(h.HostID())
	}
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.UIMode = config.CloneUIModeConfig(norm)
	h.lanesMu.Unlock()
	if cfgPath != "" {
		saved := config.CloneUIModeConfig(norm)
		h.cfgPersist.enqueue(cfgPath, projectRoot, "uiMode", func(raw *config.HubConfig) error {
			raw.UIMode = config.CloneUIModeConfig(saved)
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) SetStrictHarnessIsolation(enabled bool) error {
	h.lanesMu.Lock()
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.StrictHarnessIsolationUpdatedAt)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	val := enabled
	h.cfg.StrictHarnessIsolation = &val
	h.cfg.StrictHarnessIsolationUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if h.registry != nil {
		h.registry.SetStrictIsolation(enabled)
	}
	h.cmdCacheMu.Lock()
	h.cmdCache = nil
	h.cmdCacheMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "strictHarnessIsolation", func(raw *config.HubConfig) error {
			v := enabled
			raw.StrictHarnessIsolation = &v
			raw.StrictHarnessIsolationUpdatedAt = updatedAt
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) clampPermissionModeForHarness(harnessKind, mode string) string {
	pm := mode
	if pm == "" {
		pm = config.PermissionModeAuto
	}
	if h != nil && h.registry != nil {
		if runner, err := h.registry.Get(harnessKind); err == nil {
			if !harness.CapabilitiesOf(runner).SupportsMode(pm) {
				return config.PermissionModeAuto
			}
		}
	}
	return pm
}
func (h *Hub) CoordinatorCanApprove() bool {
	if h == nil || h.cfg == nil {
		return false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.CoordinatorCanApprove != nil && *h.cfg.CoordinatorCanApprove
}
func (h *Hub) SetCoordinatorCanApprove(enabled bool) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	h.lanesMu.Lock()
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.CoordinatorCanApproveUpdatedAt)
	val := enabled
	h.cfg.CoordinatorCanApprove = &val
	h.cfg.CoordinatorCanApproveUpdatedAt = updatedAt
	hasSubs := h.hasActiveSubscribers()
	var changedBotIDs []string
	var changedSnaps []botLaneSnapshot
	for _, id := range h.order {
		if lane := h.lanes[id]; lane != nil && lane.bot.CoordinatorCanApprove == nil {
			changedBotIDs = append(changedBotIDs, id)
			if hasSubs {
				changedSnaps = append(changedSnaps, h.snapshotLaneLocked(lane))
			}
		}
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "coordinatorCanApprove", func(raw *config.HubConfig) error {
			v := enabled
			raw.CoordinatorCanApprove = &v
			raw.CoordinatorCanApproveUpdatedAt = updatedAt
			return nil
		})
	}
	for _, id := range changedBotIDs {
		h.InvalidateBotStatusCache(id)
	}
	for _, snap := range changedSnaps {
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) DefaultPermissionMode() string {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.EffectiveDefaultPermissionMode()
}
func (h *Hub) SetDefaultPermissionMode(mode string) error {
	norm, err := config.NormalizePermissionMode(mode)
	if err != nil {
		return err
	}
	h.lanesMu.Lock()
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.DefaultPermissionModeUpdatedAt)
	h.cfg.DefaultPermissionMode = norm
	h.cfg.DefaultPermissionModeUpdatedAt = updatedAt
	effDefault := h.cfg.EffectiveDefaultPermissionMode()
	var changedSnaps []botLaneSnapshot
	var changedBotIDs []string
	var permChangedBotIDs []string
	hasSubs := h.hasActiveSubscribers()
	for i := range h.cfg.Bots {
		if b := &h.cfg.Bots[i]; b.PermissionModeInherited {
			prevPerm := b.EffectivePermissionMode()
			nextPerm := h.clampPermissionModeForHarness(b.Harness, effDefault)
			b.PermissionMode = nextPerm
			if lane := h.lanes[b.ID]; lane != nil {
				lane.bot.PermissionMode = nextPerm
				if nextPerm != prevPerm {
					permChangedBotIDs = append(permChangedBotIDs, b.ID)
					changedBotIDs = append(changedBotIDs, b.ID)
					if hasSubs {
						changedSnaps = append(changedSnaps, h.snapshotLaneLocked(lane))
					}
				}
			}
		}
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "defaultPermissionMode", func(raw *config.HubConfig) error {
			raw.DefaultPermissionMode = norm
			raw.DefaultPermissionModeUpdatedAt = updatedAt
			return nil
		})
	}
	for _, id := range permChangedBotIDs {
		h.CancelApprovalsByBot(id)
		h.clearSessionAllow(id)
	}
	for _, id := range changedBotIDs {
		h.InvalidateBotStatusCache(id)
	}
	for _, snap := range changedSnaps {
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) DefaultModelsSnapshot() (string, map[string]string) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	m := make(map[string]string, len(h.cfg.DefaultModels))
	for k, v := range h.cfg.DefaultModels {
		m[k] = v
	}
	return h.cfg.DefaultModel, m
}
func (h *Hub) SetDefaultModels(defaultModel string, perHarness map[string]string) error {
	return h.applyDefaultHarnessModelsChange(false, "", true, defaultModel, perHarness)
}
func (h *Hub) OnboardingCompleted() bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.OnboardingCompleted
}
func (h *Hub) SetOnboardingCompleted(done bool) error {
	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(h.cfg, func(raw *config.HubConfig) error {
			raw.OnboardingCompleted = done
			return nil
		}); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
	}
	if h.cfg.OnboardingCompleted = done; done && h.store != nil {
		_ = h.store.SetMeta(localSetupCompletedMetaKey, "1")
	}
	return nil
}
func (h *Hub) LocalSetupCompleted() bool {
	if h == nil {
		return true
	}
	if h.store != nil {
		switch strings.TrimSpace(h.store.GetMeta(localSetupCompletedMetaKey)) {
		case "1", "true":
			return true
		case "0", "false":
			return false
		}
	}
	return h.OnboardingCompleted() || h.HasAnyConversation()
}
func (h *Hub) SetLocalSetupCompleted(done bool) error {
	if h == nil {
		return errors.New("hub unavailable")
	}
	val := "0"
	if done {
		val = "1"
	}
	if h.store != nil {
		if err := h.store.SetMeta(localSetupCompletedMetaKey, val); err != nil {
			return err
		}
	}
	if done && !h.OnboardingCompleted() {
		return h.SetOnboardingCompleted(true)
	}
	return nil
}
func (h *Hub) RecommendedPriorityTier(hasOtherPrimary bool, onBattery bool) string {
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		if hasOtherPrimary {
			return protocol.PeerPriorityOnDemand
		}
		return protocol.PeerPriorityPrimary
	}
	if hasOtherPrimary {
		return protocol.PeerPriorityStandard
	}
	if onBattery {
		return protocol.PeerPriorityStandard
	}
	return protocol.PeerPriorityPrimary
}
func (h *Hub) HasAnyConversation() bool {
	if h.store != nil {
		return h.store.HasAnyConversation()
	}
	if h.messages == nil {
		return false
	}
	h.lanesMu.RLock()
	ids := append([]string(nil), h.order...)
	h.lanesMu.RUnlock()
	for _, id := range ids {
		if msgs, err := h.messages.List(id, 1); err == nil && len(msgs) > 0 {
			return true
		}
	}
	return false
}
type SharedUserMDStats struct {
	Chars           int  `json:"chars"`
	RecommendedMax  int  `json:"recommendedMax"`
	EstimatedTokens int  `json:"estimatedTokens"`
	OverLimit       bool `json:"overLimit"`
}

func EvaluateSharedUserMD(content string) SharedUserMDStats {
	trimmed := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	chars := utf8.RuneCountInString(trimmed)
	estTokens := state.EstimateMixedTextTokens(trimmed)
	return SharedUserMDStats{
		Chars:           chars,
		RecommendedMax:  config.SharedUserMDSoftLimitRunes,
		EstimatedTokens: estTokens,
		OverLimit:       chars > config.SharedUserMDSoftLimitRunes,
	}
}

func (h *Hub) SharedUserMDStats() SharedUserMDStats {
	return EvaluateSharedUserMD(h.SharedUserMD())
}

func (h *Hub) SharedUserMD() string {
	h.lanesMu.RLock()
	sharedDir := h.cfg.SharedDir
	h.lanesMu.RUnlock()
	if sharedDir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(sharedDir, config.SharedUserMDFilename))
	if err != nil {
		return ""
	}
	return string(raw)
}
func (h *Hub) SetSharedUserMD(content string) error {
	h.lanesMu.RLock()
	sharedDir := h.cfg.SharedDir
	h.lanesMu.RUnlock()
	if sharedDir == "" {
		return errors.New("sharedDir is not configured")
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		return err
	}
	trimmed := strings.TrimRight(content, " \t\r\n")
	if trimmed != "" {
		trimmed += "\n"
	}
	userMDPath := filepath.Join(sharedDir, config.SharedUserMDFilename)
	prevRaw, prevErr := os.ReadFile(userMDPath)
	prevTrimmed := ""
	if prevErr == nil {
		prevTrimmed = strings.TrimRight(string(prevRaw), " \t\r\n")
		if prevTrimmed != "" {
			prevTrimmed += "\n"
		}
	}
	changed := prevErr != nil || prevTrimmed != trimmed
	if !changed {
		return nil
	}
	if err := writeFileAtomic(userMDPath, []byte(trimmed), 0o644); err != nil {
		return err
	}
	type laneEntry struct {
		botID     string
		workspace string
		harness   string
		lane      *botLane
	}
	h.lanesMu.RLock()
	lanes := make([]laneEntry, 0, len(h.lanes))
	for botID, lane := range h.lanes {
		lanes = append(lanes, laneEntry{botID: botID, workspace: lane.bot.Workspace, harness: lane.bot.Harness, lane: lane})
	}
	h.lanesMu.RUnlock()
	hasUserContent := strings.TrimSpace(trimmed) != ""
	for _, entry := range lanes {
		if ws := strings.TrimSpace(entry.workspace); ws != "" {
			_ = config.SyncOpenCodeUserMDInstruction(ws, hasUserContent)
			if strings.EqualFold(strings.TrimSpace(entry.harness), "agy") {
				_ = harness.SyncAgyUserPrefsRule(ws, trimmed)
			} else if _, serr := os.Stat(filepath.Join(ws, ".agents", "rules")); serr == nil {
				_ = harness.SyncAgyUserPrefsRule(ws, trimmed)
			}
		}
		h.cancelIdleCompactTimer(entry.lane, "instructions_updated")
		if h.store != nil {
			if sess, ok := h.store.Get(entry.botID); ok && sess.ID != "" {
				_ = h.store.SetPendingColdReason(entry.botID, sess.ID, state.ColdReasonInstructionsUpdated)
			}
		}
	}
	if stats := EvaluateSharedUserMD(trimmed); stats.OverLimit {
		h.LogDiag("warn", "instructions", "shared_user_md_over_limit", map[string]string{
			"chars":           strconv.Itoa(stats.Chars),
			"recommendedMax":  strconv.Itoa(stats.RecommendedMax),
			"estimatedTokens": strconv.Itoa(stats.EstimatedTokens),
		})
	}
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSyncChange("files", "")
	return nil
}
func (h *Hub) DesktopWorkerSnapshot() (string, string) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.DesktopHarness, h.cfg.DesktopModel
}
func (h *Hub) SetDesktopWorker(harnessKind, model string) error {
	harnessKind, model = strings.TrimSpace(harnessKind), strings.TrimSpace(model)
	if err := config.ValidateModelID(model); err != nil {
		return err
	}
	if harnessKind != "" {
		if _, err := h.registry.Get(harnessKind); err != nil {
			return err
		}
	}
	h.lanesMu.Lock()
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.DesktopWorkerUpdatedAt)
	prevExpandedModel := h.cfg.DesktopModel
	h.cfg.DesktopHarness = harnessKind
	h.cfg.DesktopModel = model
	h.cfg.DesktopWorkerUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "desktopWorker", func(raw *config.HubConfig) error {
			raw.DesktopHarness = harnessKind
			raw.DesktopWorkerUpdatedAt = updatedAt
			if model == prevExpandedModel && config.ContainsEnvRef(raw.DesktopModel) {
				return nil
			}
			raw.DesktopModel = model
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) SubagentWorkerSnapshot() (string, string) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.cfg.SubagentHarness, h.cfg.SubagentModel
}
func (h *Hub) SetSubagentWorker(harnessKind, model string) error {
	harnessKind, model = strings.TrimSpace(harnessKind), strings.TrimSpace(model)
	if err := config.ValidateModelID(model); err != nil {
		return err
	}
	if harnessKind != "" {
		if _, err := h.registry.Get(harnessKind); err != nil {
			return err
		}
	}
	h.lanesMu.Lock()
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.SubagentWorkerUpdatedAt)
	prevExpandedModel := h.cfg.SubagentModel
	h.cfg.SubagentHarness = harnessKind
	h.cfg.SubagentModel = model
	h.cfg.SubagentWorkerUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "subagentWorker", func(raw *config.HubConfig) error {
			raw.SubagentHarness = harnessKind
			raw.SubagentWorkerUpdatedAt = updatedAt
			if model == prevExpandedModel && config.ContainsEnvRef(raw.SubagentModel) {
				return nil
			}
			raw.SubagentModel = model
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
func (h *Hub) SessionContextConfig() *config.SessionContextConfig {
	h.lanesMu.RLock()
	sc := h.cfg.SessionContext
	h.lanesMu.RUnlock()
	autoRotate, recent, showStats, explicitWindow := sc.IsAutoRotate(), sc.EffectiveRecentMessages(), sc.ShouldShowContextStats(), 0
	if sc != nil && sc.HasExplicitContextWindow() {
		explicitWindow = sc.ContextWindowTokens
	}
	var harnessAutoRotate map[string]bool
	if sc != nil && len(sc.HarnessAutoRotate) > 0 {
		harnessAutoRotate = make(map[string]bool, len(sc.HarnessAutoRotate))
		for k, v := range sc.HarnessAutoRotate {
			harnessAutoRotate[k] = v
		}
	}
	var harnessTTL map[string]int
	if sc != nil && len(sc.HarnessDefaultTTLSec) > 0 {
		harnessTTL = make(map[string]int, len(sc.HarnessDefaultTTLSec))
		for k, v := range sc.HarnessDefaultTTLSec {
			if v > 0 {
				harnessTTL[k] = v
			}
		}
	}
	return &config.SessionContextConfig{AutoRotate: &autoRotate, HarnessAutoRotate: harnessAutoRotate, RecentMessages: &recent, MinRotateTokens: sc.EffectiveMinRotateTokens(), SeedMaxChars: sc.EffectiveSeedMaxChars(), FallbackTTLSec: sc.EffectiveFallbackTTLSec(), HarnessDefaultTTLSec: harnessTTL, ShowContextStats: &showStats, ContextWindowTokens: explicitWindow, AutoCompactThresholdPct: sc.EffectiveAutoCompactThresholdPct()}
}
func (h *Hub) SetSessionContextConfig(patch *config.SessionContextConfig) error {
	if patch == nil {
		return nil
	}
	if err := config.ValidateSessionContextConfig(patch); err != nil {
		return err
	}
	h.lanesMu.Lock()
	prevSessionCtx := h.cfg.SessionContext
	prevAt := ""
	if prevSessionCtx != nil {
		prevAt = strings.TrimSpace(prevSessionCtx.UpdatedAt)
	}
	patchWithTS := *patch
	patchWithTS.UpdatedAt = nextMonotonicEmbedTimestamp(prevAt)
	merged := prevSessionCtx.Merge(&patchWithTS)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	mergedSnap := cloneSessionContextConfig(merged)
	h.cfg.SessionContext = merged
	h.recordSettingsFieldTSLocked(sessionContextChangedFields(prevSessionCtx, merged), patchWithTS.UpdatedAt)
	hasSubs := h.hasActiveSubscribers()
	var snaps []botLaneSnapshot
	if hasSubs {
		snaps = make([]botLaneSnapshot, 0, len(h.order))
		for _, id := range h.order {
			if lane := h.lanes[id]; lane != nil {
				snaps = append(snaps, h.snapshotLaneLocked(lane))
			}
		}
	}
	h.lanesMu.Unlock()
	if cfgPath != "" {
		h.cfgPersist.enqueue(cfgPath, projectRoot, "sessionContext", func(raw *config.HubConfig) error {
			raw.SessionContext = cloneSessionContextConfig(mergedSnap)
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	for _, snap := range snaps {
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	return nil
}

type DesktopSharingSettings struct {
	AllowPeerView    bool `json:"allowPeerView"`
	AllowPeerControl bool `json:"allowPeerControl"`
}

func (h *Hub) DesktopSharingSnapshot() DesktopSharingSettings {
	if h == nil || h.cfg == nil {
		return DesktopSharingSettings{AllowPeerView: true, AllowPeerControl: true}
	}
	h.lanesMu.RLock()
	dc := h.cfg.Desktop
	h.lanesMu.RUnlock()
	return DesktopSharingSettings{AllowPeerView: dc.ShouldAllowPeerView(), AllowPeerControl: dc.ShouldAllowPeerControl()}
}
func (h *Hub) SetDesktopSharing(allowPeerView, allowPeerControl *bool) (DesktopSharingSettings, error) {
	if allowPeerView == nil && allowPeerControl == nil {
		return h.DesktopSharingSnapshot(), nil
	}
	if h == nil || h.cfg == nil {
		return DesktopSharingSettings{}, errors.New("hub unavailable")
	}
	h.lanesMu.Lock()
	nextView, nextControl := h.cfg.Desktop.ShouldAllowPeerView(), h.cfg.Desktop.ShouldAllowPeerControl()
	if allowPeerView != nil && !*allowPeerView {
		nextView, nextControl = false, false
	} else {
		if allowPeerView != nil {
			nextView = *allowPeerView
		}
		if allowPeerControl != nil {
			if nextControl = *allowPeerControl; nextControl {
				nextView = true
			}
		}
		if !nextView {
			nextControl = false
		}
	}
	if h.cfg.ConfigPath != "" {
		if err := h.cfgPersist.updateRawSync(
			h.cfg,
			func(raw *config.HubConfig) error {
				v, c := nextView, nextControl
				raw.Desktop.AllowPeerView = &v
				raw.Desktop.AllowPeerControl = &c
				return nil
			},
		); err != nil {
			h.lanesMu.Unlock()
			return DesktopSharingSettings{}, fmt.Errorf("save config: %w", err)
		}
	}
	v, c := nextView, nextControl
	h.cfg.Desktop.AllowPeerView = &v
	h.cfg.Desktop.AllowPeerControl = &c
	h.lanesMu.Unlock()
	h.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": h.HostID(), "allowPeerView": nextView, "allowPeerControl": nextControl})
	return DesktopSharingSettings{AllowPeerView: nextView, AllowPeerControl: nextControl}, nil
}
func (h *Hub) filterPinnedBotsLocked(botIDs []string) []string {
	sanitized := config.SanitizePinnedBots(botIDs)
	out := make([]string, 0, len(sanitized))
	for _, id := range sanitized {
		if _, ok := h.lanes[id]; ok {
			out = append(out, id)
		}
	}
	return out
}
func (h *Hub) PinnedBotsSnapshot() ([]string, string) {
	if h == nil || h.cfg == nil {
		return []string{}, ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	return h.filterPinnedBotsLocked(h.cfg.PinnedBots), strings.TrimSpace(h.cfg.PinnedBotsUpdatedAt)
}
func (h *Hub) SetPinnedBots(botIDs []string) ([]string, string, error) {
	if h == nil || h.cfg == nil {
		return nil, "", errors.New("hub unavailable")
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return nil, "", ErrHubClosed
	}
	cur, curAt, next := h.filterPinnedBotsLocked(h.cfg.PinnedBots), strings.TrimSpace(h.cfg.PinnedBotsUpdatedAt), h.filterPinnedBotsLocked(botIDs)
	if slices.Equal(cur, next) && curAt != "" {
		h.lanesMu.Unlock()
		return cur, curAt, nil
	}
	now := time.Now().UTC()
	if prevTime, ok := parseMeshScheduleTime(curAt); ok && !now.After(prevTime) {
		now = prevTime.Add(time.Nanosecond)
	}
	updatedAt := now.Format(state.FixedWidthUTCFormat)
	var persisted []string
	if len(next) > 0 {
		persisted = append([]string(nil), next...)
	}
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.cfg.PinnedBots = persisted
	h.cfg.PinnedBotsUpdatedAt = updatedAt
	h.lanesMu.Unlock()
	if cfgPath != "" {
		persistedCopy := append([]string(nil), persisted...)
		h.cfgPersist.enqueue(cfgPath, projectRoot, "pinnedBots", func(raw *config.HubConfig) error {
			if len(persistedCopy) > 0 {
				raw.PinnedBots = append([]string(nil), persistedCopy...)
			} else {
				raw.PinnedBots = nil
			}
			raw.PinnedBotsUpdatedAt = updatedAt
			return nil
		})
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return next, updatedAt, nil
}
func (h *Hub) syncCustomHarnessesLocked() {
	if h == nil || h.registry == nil || h.cfg == nil {
		return
	}
	h.registry.SyncCustomHarnesses(h.cfg.CustomHarnesses, harness.ResolveHarnessStateRoot(h.cfg))
}
func (h *Hub) CustomHarnesses() []config.CustomHarnessConfig {
	if h == nil || h.cfg == nil {
		return []config.CustomHarnessConfig{}
	}
	h.lanesMu.RLock()
	out := config.CloneCustomHarnesses(h.cfg.CustomHarnesses)
	h.lanesMu.RUnlock()
	if out == nil {
		return []config.CustomHarnessConfig{}
	}
	return out
}
func (h *Hub) SetCustomHarnesses(list []config.CustomHarnessConfig) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	norm, err := config.NormalizeCustomHarnesses(list, harness.BuiltinHarnessIDs())
	if err != nil {
		return err
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return ErrHubClosed
	}
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.CustomHarnessesUpdatedAt)
	h.cfg.CustomHarnesses = config.CloneCustomHarnesses(norm)
	h.cfg.CustomHarnessesUpdatedAt = updatedAt
	h.syncCustomHarnessesLocked()
	botIDs := append([]string(nil), h.order...)
	h.lanesMu.Unlock()
	if cfgPath != "" {
		normCopy := config.CloneCustomHarnesses(norm)
		h.cfgPersist.enqueue(cfgPath, projectRoot, "customHarnesses", func(raw *config.HubConfig) error {
			raw.CustomHarnesses = config.CloneCustomHarnesses(normCopy)
			raw.CustomHarnessesUpdatedAt = updatedAt
			return nil
		})
	}
	harness.InvalidateDetectCache()
	for _, id := range botIDs {
		h.InvalidateBotStatusCache(id)
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed"})
	h.notifyLocalSettingsSync()
	return nil
}
