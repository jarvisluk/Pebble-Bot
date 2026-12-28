package config

import (
	"bot-hub/internal/project"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EffectiveConfigHistoryDir resolves the local Git repository path for
// automatic sanitized portable config snapshots.
func EffectiveConfigHistoryDir(cfg *HubConfig) string {
	if cfg == nil {
		return ""
	}
	if cfg.ConfigHistory != nil {
		if raw := strings.TrimSpace(cfg.ConfigHistory.RepoDir); raw != "" {
			if strings.HasPrefix(raw, "~/") {
				if home, err := os.UserHomeDir(); err == nil && home != "" {
					raw = filepath.Join(home, raw[2:])
				}
			}
			if !filepath.IsAbs(raw) && strings.TrimSpace(cfg.ProjectRoot) != "" {
				raw = filepath.Join(cfg.ProjectRoot, raw)
			}
			return filepath.Clean(raw)
		}
	}
	if cp := strings.TrimSpace(cfg.ConfigPath); cp != "" {
		return filepath.Join(filepath.Dir(cp), "history")
	}
	if pr := strings.TrimSpace(cfg.ProjectRoot); pr != "" {
		return filepath.Join(pr, "config-history")
	}
	return ""
}

var snapshotSecretEnvMarkers = []string{
	"KEY", "TOKEN", "SECRET", "PASS", "AUTH", "CREDENTIAL", "COOKIE", "PRIVATE",
}

func isSecretEnvKey(k string) bool {
	upper := strings.ToUpper(strings.TrimSpace(k))
	if upper == "" {
		return false
	}
	for _, marker := range snapshotSecretEnvMarkers {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// SanitizePortableBundleForSnapshot produces a deterministic, secret-free copy
// of a PortableBundle suitable for Git-backed config history and human-readable
// diffs. Volatile timestamps/host metadata are cleared so unchanged config
// never generates noisy commits, and all secret-bearing fields are scrubbed.
func SanitizePortableBundleForSnapshot(in PortableBundle) PortableBundle {
	out := PortableBundle{
		Version:               1,
		PrimaryBotID:          strings.TrimSpace(in.PrimaryBotID),
		PinnedBots:            SanitizePinnedBots(in.PinnedBots),
		DefaultHarness:        cloneStrPtr(in.DefaultHarness),
		DefaultModel:          cloneStrPtr(in.DefaultModel),
		DesktopHarness:        cloneStrPtr(in.DesktopHarness),
		DesktopModel:          cloneStrPtr(in.DesktopModel),
		SubagentHarness:       cloneStrPtr(in.SubagentHarness),
		SubagentModel:         cloneStrPtr(in.SubagentModel),
		DefaultPermissionMode: sanitizePortablePermissionMode(in.DefaultPermissionMode),
		DefaultRunningSendMode: func() string {
			if m, err := NormalizeRunningSendMode(in.DefaultRunningSendMode); err == nil && strings.TrimSpace(in.DefaultRunningSendMode) != "" {
				return m
			}
			return ""
		}(),
		DefaultTimezone: func() string {
			if tz, err := NormalizeTimezone(in.DefaultTimezone); err == nil && tz != "" {
				return tz
			}
			return ""
		}(),
		CoordinatorCanApprove:      cloneBoolPtr(in.CoordinatorCanApprove),
		ComposerPredictionsEnabled: cloneBoolPtr(in.ComposerPredictionsEnabled),
	}

	if in.DefaultModels != nil {
		dm := SanitizePortableDefaultModels(*in.DefaultModels)
		if dm == nil {
			dm = map[string]string{}
		}
		out.DefaultModels = &dm
	}

	if in.CustomHarnesses != nil {
		list := CloneCustomHarnesses(*in.CustomHarnesses)
		for i := range list {
			if len(list[i].Env) > 0 {
				cleaned := make(map[string]string, len(list[i].Env))
				for k, v := range list[i].Env {
					if isSecretEnvKey(k) {
						continue
					}
					cleaned[k] = v
				}
				if len(cleaned) == 0 {
					list[i].Env = nil
				} else {
					list[i].Env = cleaned
				}
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		out.CustomHarnesses = &list
	}

	if in.SessionContext != nil {
		sc := *in.SessionContext
		sc.UpdatedAt = ""
		if len(in.SessionContext.PreExpiryWarmHarnesses) > 0 {
			sc.PreExpiryWarmHarnesses = append([]string(nil), in.SessionContext.PreExpiryWarmHarnesses...)
			sort.Strings(sc.PreExpiryWarmHarnesses)
		}
		if in.SessionContext.HarnessAutoRotate != nil {
			sc.HarnessAutoRotate = maps.Clone(in.SessionContext.HarnessAutoRotate)
		}
		if in.SessionContext.HarnessDefaultTTLSec != nil {
			sc.HarnessDefaultTTLSec = maps.Clone(in.SessionContext.HarnessDefaultTTLSec)
		}
		out.SessionContext = &sc
	}

	if in.Memory != nil {
		mem := *in.Memory
		mem.UpdatedAt = ""
		if in.Memory.Enabled != nil {
			v := *in.Memory.Enabled
			mem.Enabled = &v
		}
		if in.Memory.DisableClaudeAutoMemory != nil {
			v := *in.Memory.DisableClaudeAutoMemory
			mem.DisableClaudeAutoMemory = &v
		}
		if in.Memory.Dream != nil {
			d := *in.Memory.Dream
			if in.Memory.Dream.Enabled != nil {
				v := *in.Memory.Dream.Enabled
				d.Enabled = &v
			}
			mem.Dream = &d
		}
		if in.Memory.Embedding != nil {
			emb := *in.Memory.Embedding
			emb.APIKey = ""
			emb.UpdatedAt = ""
			mem.Embedding = &emb
		}
		out.Memory = &mem
	}

	if in.BackgroundModel != nil {
		bg := *in.BackgroundModel
		bg.APIKey = ""
		bg.UpdatedAt = ""
		out.BackgroundModel = &bg
	}

	if in.VoicePolishModel != nil {
		vp := *in.VoicePolishModel
		vp.APIKey = ""
		vp.UpdatedAt = ""
		out.VoicePolishModel = &vp
	}

	if in.VoiceASR != nil {
		asr := *in.VoiceASR
		asr.APIKey = ""
		asr.UpdatedAt = ""
		out.VoiceASR = &asr
	}

	if in.MeshSchedule != nil {
		ms := PortableMeshSchedule{
			DeviceOrder:     append([]string(nil), in.MeshSchedule.DeviceOrder...),
			OnDemandDevices: append([]string(nil), in.MeshSchedule.OnDemandDevices...),
		}
		out.MeshSchedule = &ms
	}

	if in.VaultSecurity != nil {
		vs := *in.VaultSecurity
		vs.UpdatedAt = ""
		vs.UpdatedBy = ""
		vs.VaultLockOnSleep = cloneBoolPtr(in.VaultSecurity.VaultLockOnSleep)
		vs.RequireBiometricAutofill = cloneBoolPtr(in.VaultSecurity.RequireBiometricAutofill)
		out.VaultSecurity = &vs
	}

	if in.UIMode != nil {
		clonedUI := CloneUIModeConfig(&UIModeConfig{
			Mode:               in.UIMode.Mode,
			ChatDetail:         in.UIMode.ChatDetail,
			ChatFlags:          in.UIMode.ChatFlags,
			Categories:         in.UIMode.Categories,
			NodeOverrides:      in.UIMode.NodeOverrides,
			ExplicitlyChosen:   in.UIMode.ExplicitlyChosen,
			LegacyAutoDetected: in.UIMode.LegacyAutoDetected,
		})
		if clonedUI != nil {
			for hostID, ov := range clonedUI.NodeOverrides {
				ov.UpdatedAt = ""
				clonedUI.NodeOverrides[hostID] = ov
			}
			ui := PortableUIMode{
				Mode:               clonedUI.Mode,
				ChatDetail:         clonedUI.ChatDetail,
				ChatFlags:          clonedUI.ChatFlags,
				Categories:         clonedUI.Categories,
				NodeOverrides:      clonedUI.NodeOverrides,
				ExplicitlyChosen:   clonedUI.ExplicitlyChosen,
				LegacyAutoDetected: clonedUI.LegacyAutoDetected,
			}
			out.UIMode = &ui
		}
	}

	if in.QuotaAlerts != nil {
		qa := CloneQuotaAlertsConfig(in.QuotaAlerts)
		qa.UpdatedAt = ""
		qa.UpdatedBy = ""
		out.QuotaAlerts = qa
	}

	if in.PushCategories != nil {
		pc := ClonePushCategoriesConfig(*in.PushCategories)
		out.PushCategories = &pc
	}

	if len(in.MCPAllow) > 0 {
		allow := SanitizePortableMCPPolicyList(in.MCPAllow)
		sort.Strings(allow)
		out.MCPAllow = allow
	}
	if len(in.MCPDeny) > 0 {
		deny := SanitizePortableMCPPolicyList(in.MCPDeny)
		sort.Strings(deny)
		out.MCPDeny = deny
	}

	if len(in.Projects) > 0 {
		projs := make([]project.ProjectConfig, len(in.Projects))
		for i, p := range in.Projects {
			p.UpdatedAt = ""
			projs[i] = p
		}
		sort.Slice(projs, func(i, j int) bool { return projs[i].ID < projs[j].ID })
		out.Projects = projs
	}

	bots := make([]PortableBotConfig, 0, len(in.Bots))
	for _, b := range in.Bots {
		if b.Deleted || strings.TrimSpace(b.ID) == "" {
			continue
		}
		cp := b
		cp.ID = strings.TrimSpace(b.ID)
		cp.Harness = cloneStrPtr(b.Harness)
		cp.Model = cloneStrPtr(b.Model)
		if b.ModelOptions != nil {
			mo := maps.Clone(*b.ModelOptions)
			cp.ModelOptions = &mo
		}
		cp.SubagentHarness = cloneStrPtr(b.SubagentHarness)
		cp.SubagentModel = cloneStrPtr(b.SubagentModel)
		cp.DesktopTarget = cloneStrPtr(b.DesktopTarget)
		cp.AllowedProjects = append([]string(nil), b.AllowedProjects...)
		sort.Strings(cp.AllowedProjects)
		cp.EnvRefs = append([]string(nil), b.EnvRefs...)
		sort.Strings(cp.EnvRefs)
		cp.MCPAllow = SanitizePortableMCPPolicyList(b.MCPAllow)
		sort.Strings(cp.MCPAllow)
		cp.MCPDeny = SanitizePortableMCPPolicyList(b.MCPDeny)
		sort.Strings(cp.MCPDeny)
		cp.RequiresBins = append([]string(nil), b.RequiresBins...)
		sort.Strings(cp.RequiresBins)
		cp.AutoApprove = cloneBoolPtr(b.AutoApprove)
		cp.CoordinatorCanApprove = cloneBoolPtr(b.CoordinatorCanApprove)
		if b.SessionContext != nil {
			sc := *b.SessionContext
			sc.UpdatedAt = ""
			cp.SessionContext = &sc
		}
		cp.Schedules = SanitizePortableSchedules(b.Schedules)
		sort.Slice(cp.Schedules, func(i, j int) bool {
			return cp.Schedules[i].EffectiveID() < cp.Schedules[j].EffectiveID()
		})
		cp.Deleted = false
		cp.DeletedSchedules = nil
		cp.UpdatedAt = ""
		cp.UpdatedBy = ""
		bots = append(bots, cp)
	}
	sort.Slice(bots, func(i, j int) bool { return bots[i].ID < bots[j].ID })
	out.Bots = bots
	return out
}

func cloneStrPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

// RenderSnapshotFiles converts a PortableBundle into deterministic, pretty-printed
// JSON files for the config-history Git repository:
//   - bundle.json: full canonical sanitized bundle (authoritative rollback source)
//   - settings.json: global portable settings (without bots/projects)
//   - projects.json: portable project definitions
//   - bots/<id>.json: one file per active bot for clear per-bot git diffs
func RenderSnapshotFiles(bundle PortableBundle) (files map[string][]byte, contentHash string, err error) {
	sanitized := SanitizePortableBundleForSnapshot(bundle)
	bundleBytes, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return nil, "", fmt.Errorf("marshal snapshot bundle: %w", err)
	}
	bundleBytes = append(bundleBytes, '\n')
	sum := sha256.Sum256(bundleBytes)
	contentHash = hex.EncodeToString(sum[:])

	settingsOnly := sanitized
	settingsOnly.Bots = nil
	settingsOnly.Projects = nil
	settingsOnly.DeletedProjects = nil
	settingsBytes, err := json.MarshalIndent(settingsOnly, "", "  ")
	if err != nil {
		return nil, "", fmt.Errorf("marshal snapshot settings: %w", err)
	}
	settingsBytes = append(settingsBytes, '\n')

	projs := sanitized.Projects
	if projs == nil {
		projs = []project.ProjectConfig{}
	}
	projectsBytes, err := json.MarshalIndent(projs, "", "  ")
	if err != nil {
		return nil, "", fmt.Errorf("marshal snapshot projects: %w", err)
	}
	projectsBytes = append(projectsBytes, '\n')

	files = make(map[string][]byte, len(sanitized.Bots)+3)
	files["bundle.json"] = bundleBytes
	files["settings.json"] = settingsBytes
	files["projects.json"] = projectsBytes
	for _, bot := range sanitized.Bots {
		if !isBotIDValid(bot.ID) {
			continue
		}
		bb, err := json.MarshalIndent(bot, "", "  ")
		if err != nil {
			return nil, "", fmt.Errorf("marshal snapshot bot %s: %w", bot.ID, err)
		}
		bb = append(bb, '\n')
		files["bots/"+bot.ID+".json"] = bb
	}
	return files, contentHash, nil
}
