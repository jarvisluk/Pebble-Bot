package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const BotPlanAddFromRemote, BotPlanKeepLocalOnly, BotPlanIdentical, BotPlanCollision, BotStrategyKeepRemote, BotStrategyRenameLocal, BotStrategyMerge, BotStrategyKeepLocal, ProjectPlanAddFromRemote, ProjectPlanKeepLocalOnly, ProjectPlanIdentical, ProjectPlanUpdateFromRemote = "add_from_remote", "keep_local_only", "identical", "collision", "keep_remote", "rename_local", "merge", "keep_local", "add_from_remote", "keep_local_only", "identical", "update_from_remote"
const ProjectPlanIDCollisionDiffRepo, ProjectPlanSameRepoDiffID, ProjectStrategyKeepLocal, ProjectStrategyRenameLocal, ProjectStrategyRenameRemote, ProjectStrategyUnifyRemote, ProjectStrategyUnifyLocal, ProjectStrategySkip = "id_collision_different_repo", "same_repo_different_id", "keep_local", "rename_local", "rename_remote", "unify_remote_id", "unify_local_id", "skip"

type BotMergeItem struct {
	BotID               string   `json:"botId"`
	Classification      string   `json:"classification"`
	LocalName           string   `json:"localName,omitempty"`
	RemoteName          string   `json:"remoteName,omitempty"`
	LocalDescription    string   `json:"localDescription,omitempty"`
	RemoteDescription   string   `json:"remoteDescription,omitempty"`
	LocalScheduleCount  int      `json:"localScheduleCount,omitempty"`
	RemoteScheduleCount int      `json:"remoteScheduleCount,omitempty"`
	RemoteUpdatedAt     string   `json:"remoteUpdatedAt,omitempty"`
	SuggestedRenameID   string   `json:"suggestedRenameId,omitempty"`
	DefaultStrategy     string   `json:"defaultStrategy,omitempty"`
	StrategyOptions     []string `json:"strategyOptions,omitempty"`
	DiffFields          []string `json:"diffFields,omitempty"`
}
type ProjectMergeItem struct {
	ProjectID         string   `json:"projectId"`
	LocalProjectID    string   `json:"localProjectId,omitempty"`
	RemoteProjectID   string   `json:"remoteProjectId,omitempty"`
	Classification    string   `json:"classification"`
	LocalName         string   `json:"localName,omitempty"`
	RemoteName        string   `json:"remoteName,omitempty"`
	LocalRootCommit   string   `json:"localRootCommit,omitempty"`
	RemoteRootCommit  string   `json:"remoteRootCommit,omitempty"`
	Suggestion        string   `json:"suggestion,omitempty"`
	SuggestedRenameID string   `json:"suggestedRenameId,omitempty"`
	DefaultStrategy   string   `json:"defaultStrategy,omitempty"`
	StrategyOptions   []string `json:"strategyOptions,omitempty"`
}
type JoinMergeSummary struct {
	BotsAddFromRemote           int  `json:"botsAddFromRemote"`
	BotsKeepLocalOnly           int  `json:"botsKeepLocalOnly"`
	BotsIdentical               int  `json:"botsIdentical"`
	BotsCollision               int  `json:"botsCollision"`
	ProjectsAddFromRemote       int  `json:"projectsAddFromRemote"`
	ProjectsKeepLocalOnly       int  `json:"projectsKeepLocalOnly"`
	ProjectsIdentical           int  `json:"projectsIdentical"`
	ProjectsUpdateFromRemote    int  `json:"projectsUpdateFromRemote"`
	ProjectsIDCollisionDiffRepo int  `json:"projectsIdCollisionDifferentRepo"`
	ProjectsSameRepoDiffID      int  `json:"projectsSameRepoDifferentId"`
	RequiresResolution          bool `json:"requiresResolution"`
}
type JoinMergePlan struct {
	LocalHostID  string             `json:"localHostId"`
	RemoteHostID string             `json:"remoteHostId,omitempty"`
	GeneratedAt  string             `json:"generatedAt"`
	Bots         []BotMergeItem     `json:"bots"`
	Projects     []ProjectMergeItem `json:"projects"`
	Summary      JoinMergeSummary   `json:"summary"`
}
type ResolutionChoice struct {
	Strategy string `json:"strategy"`
	NewID    string `json:"newId,omitempty"`
}

func (c *ResolutionChoice) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*c = ResolutionChoice{}
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		c.Strategy, c.NewID = strings.TrimSpace(s), ""
		return nil
	}
	type rawChoice ResolutionChoice
	var raw rawChoice
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Strategy, c.NewID = strings.TrimSpace(raw.Strategy), strings.TrimSpace(raw.NewID)
	return nil
}
func SuggestRenamedID(baseID, hostTag string, used map[string]bool) string {
	base, tag := cmp.Or(strings.TrimSpace(baseID), "item"), sanitizeRenameSuffix(hostTag)
	tag = cmp.Or(tag, "local")
	cand := base + "-" + tag
	zzIf(len(cand) > 64, func() { cand = strings.TrimRight(cand[:64], "-_") })
	if !used[cand] {
		return cand
	}
	for i := 2; i < 1000; i++ {
		suf, prefix := "-"+strconv.Itoa(i), cand
		zzIf(len(prefix)+len(suf) > 64, func() { prefix = strings.TrimRight(prefix[:64-len(suf)], "-_") })
		if next := prefix + suf; !used[next] {
			return next
		}
	}
	return cand + "-copy"
}
func sanitizeRenameSuffix(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'); isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if (r == '-' || r == '_') && b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-_")
	zzIf(len(out) > 20, func() { out = strings.TrimRight(out[:20], "-_") })
	return out
}
func diffPortableBot(local config.BotConfig, remote config.PortableBotConfig) []string {
	var diffs []string
	localName, remoteName := strings.TrimSpace(local.Name), strings.TrimSpace(remote.Name)
	zzIf(remoteName == "", func() { remoteName = strings.TrimSpace(remote.ID) })
	zzIf(localName != remoteName, func() { diffs = append(diffs, "name") })
	zzIf(strings.TrimSpace(local.Description) != strings.TrimSpace(remote.Description), func() { diffs = append(diffs, "description") })
	zzIf(strings.TrimSpace(local.Avatar) != strings.TrimSpace(remote.Avatar), func() { diffs = append(diffs, "avatar") })
	zzIf(strings.TrimSpace(local.Color) != strings.TrimSpace(remote.Color), func() { diffs = append(diffs, "color") })
	zzIf(local.PrivateSessions != remote.PrivateSessions, func() { diffs = append(diffs, "privateSessions") })
	if remote.Harness != nil {
		localHarness := ""
		if !local.HarnessInherited {
			localHarness = strings.TrimSpace(local.Harness)
		}
		zzIf(localHarness != strings.TrimSpace(*remote.Harness), func() { diffs = append(diffs, "harness") })
	}
	if remote.Model != nil {
		localModel := ""
		if !local.ModelInherited {
			localModel = strings.TrimSpace(local.Model)
		}
		zzIf(localModel != strings.TrimSpace(*remote.Model), func() { diffs = append(diffs, "model") })
	}
	if remote.ModelOptions != nil {
		localOpts := config.SanitizePortableModelOptions(local.ModelOptions)
		remoteOpts := config.SanitizePortableModelOptions(*remote.ModelOptions)
		zzIf(!maps.Equal(localOpts, remoteOpts), func() { diffs = append(diffs, "modelOptions") })
	}
	if remote.DesktopTarget != nil {
		localDT := config.ExportPortableDesktopTarget(local.DesktopTarget, "")
		remoteDT := config.ExportPortableDesktopTarget(*remote.DesktopTarget, "")
		zzIf(localDT != remoteDT, func() { diffs = append(diffs, "desktopTarget") })
	}
	localAllowed, remoteAllowed := config.SanitizePortableAllowedProjects(local.AllowedProjects), config.SanitizePortableAllowedProjects(remote.AllowedProjects)
	zzIf(!slices.Equal(localAllowed, remoteAllowed), func() { diffs = append(diffs, "allowedProjects") })
	localScheds, remoteScheds := config.SanitizePortableSchedules(local.Schedules), config.SanitizePortableSchedules(remote.Schedules)
	zzIf(!portableSchedulesEqual(localScheds, remoteScheds), func() { diffs = append(diffs, "schedules") })
	return diffs
}
func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
func stringSliceDeepEqual(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}
func portableScheduleEqual(a, b config.ScheduleConfig) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.EveryMinutes == b.EveryMinutes &&
		a.DailyAt == b.DailyAt &&
		a.Cron == b.Cron &&
		a.RunAt == b.RunAt &&
		a.WebhookTrigger == b.WebhookTrigger &&
		a.WebhookSecret == b.WebhookSecret &&
		a.WebhookURL == b.WebhookURL &&
		a.WatchCommand == b.WatchCommand &&
		a.WatchTimeoutSec == b.WatchTimeoutSec &&
		a.Prompt == b.Prompt &&
		a.Harness == b.Harness &&
		a.Model == b.Model &&
		a.MainDelivery == b.MainDelivery &&
		a.TargetDevice == b.TargetDevice &&
		a.FailoverPolicy == b.FailoverPolicy &&
		a.OfflinePolicy == b.OfflinePolicy &&
		a.OnError == b.OnError &&
		a.Timezone == b.Timezone &&
		a.PermissionMode == b.PermissionMode &&
		a.SetupCommand == b.SetupCommand &&
		a.WorkloadKey == b.WorkloadKey &&
		boolPtrEqual(a.Enabled, b.Enabled) &&
		stringSliceDeepEqual(a.EnvRefs, b.EnvRefs) &&
		stringSliceDeepEqual(a.RequiresBins, b.RequiresBins)
}
func portableSchedulesEqual(a, b []config.ScheduleConfig) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !portableScheduleEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}
func projectSyncEqual(a, b project.SyncPolicy) bool {
	return boolPtrEqual(a.AutoPush, b.AutoPush) &&
		boolPtrEqual(a.AutoFetch, b.AutoFetch) &&
		a.IntervalSec == b.IntervalSec &&
		a.ShadowWIP == b.ShadowWIP &&
		boolPtrEqual(a.ShadowWIPUntracked, b.ShadowWIPUntracked) &&
		a.AutoFastForward == b.AutoFastForward
}
func projectsPortableEqual(a, b project.ProjectConfig) bool {
	return strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name) && strings.TrimSpace(a.Description) == strings.TrimSpace(b.Description) && strings.TrimSpace(a.DefaultBranch) == strings.TrimSpace(b.DefaultBranch) && strings.EqualFold(strings.TrimSpace(a.RootCommit), strings.TrimSpace(b.RootCommit)) && strings.TrimSpace(a.CanonicalOrigin) == strings.TrimSpace(b.CanonicalOrigin) && projectSyncEqual(a.Sync, b.Sync)
}
func lowerTrimASCII(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= 'A' && c <= 'Z') || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func formatIDCollisionSuggestion(id string) string {
	buf := make([]byte, 0, len(id)+108)
	buf = append(buf, "Project ID "...)
	buf = strconv.AppendQuote(buf, id)
	buf = append(buf, " refers to different git repositories on local and remote hosts; rename one before merging."...)
	return string(buf)
}

func formatSameRepoSuggestion(localID, remoteID, rootCommit string) string {
	buf := make([]byte, 0, len(localID)+len(remoteID)+len(rootCommit)+72)
	buf = append(buf, "Unify local project "...)
	buf = strconv.AppendQuote(buf, localID)
	buf = append(buf, " with remote project "...)
	buf = strconv.AppendQuote(buf, remoteID)
	buf = append(buf, " (same rootCommit "...)
	buf = append(buf, rootCommit...)
	buf = append(buf, ")."...)
	return string(buf)
}

func BuildJoinMergePlan(localCfg *config.HubConfig, remoteBundle config.PortableBundle, localHostID string) JoinMergePlan {
	localBotCap, localProjCap := 0, 0
	if localCfg != nil {
		localBotCap = len(localCfg.Bots)
		localProjCap = len(localCfg.Projects)
	}
	remoteBotCap := len(remoteBundle.Bots)
	remoteProjCap := len(remoteBundle.Projects)

	plan := JoinMergePlan{
		LocalHostID:  strings.TrimSpace(localHostID),
		RemoteHostID: strings.TrimSpace(remoteBundle.SourceHost),
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Bots:         make([]BotMergeItem, 0, localBotCap+remoteBotCap),
		Projects:     make([]ProjectMergeItem, 0, localProjCap+remoteProjCap),
	}
	localBots := make(map[string]config.BotConfig, localBotCap)
	usedBotIDs := make(map[string]bool, localBotCap+remoteBotCap)
	remoteBots := make(map[string]config.PortableBotConfig, remoteBotCap)
	for _, pb := range remoteBundle.Bots {
		id := strings.TrimSpace(pb.ID)
		if id == "" || pb.Deleted {
			continue
		}
		remoteBots[id], usedBotIDs[id] = pb, true
	}
	skipUnmodifiedStarter := localCfg != nil && len(localCfg.Bots) == 1 && config.IsUnmodifiedStarterBot(localCfg.Bots[0]) && len(remoteBots) > 0
	if localCfg != nil && !skipUnmodifiedStarter {
		for _, b := range localCfg.Bots {
			id := strings.TrimSpace(b.ID)
			if id == "" {
				continue
			}
			localBots[id], usedBotIDs[id] = b, true
		}
	}
	allBotIDs := make([]string, 0, len(usedBotIDs))
	for id := range usedBotIDs {
		allBotIDs = append(allBotIDs, id)
	}
	sort.Strings(allBotIDs)
	for _, id := range allBotIDs {
		lb, hasLocal := localBots[id]
		rb, hasRemote := remoteBots[id]
		switch {
		case !hasLocal && hasRemote:
			plan.Bots = append(plan.Bots, BotMergeItem{BotID: id, Classification: BotPlanAddFromRemote, RemoteName: rb.Name, RemoteDescription: rb.Description, RemoteScheduleCount: len(rb.Schedules), RemoteUpdatedAt: rb.UpdatedAt})
			plan.Summary.BotsAddFromRemote++
		case hasLocal && !hasRemote:
			plan.Bots = append(plan.Bots, BotMergeItem{BotID: id, Classification: BotPlanKeepLocalOnly, LocalName: lb.Name, LocalDescription: lb.Description, LocalScheduleCount: len(lb.Schedules)})
			plan.Summary.BotsKeepLocalOnly++
		case hasLocal && hasRemote:
			if diffs := diffPortableBot(lb, rb); len(diffs) == 0 {
				plan.Bots = append(plan.Bots, BotMergeItem{BotID: id, Classification: BotPlanIdentical, LocalName: lb.Name, RemoteName: rb.Name, LocalDescription: lb.Description, RemoteDescription: rb.Description, LocalScheduleCount: len(lb.Schedules), RemoteScheduleCount: len(rb.Schedules), RemoteUpdatedAt: rb.UpdatedAt})
				plan.Summary.BotsIdentical++
			} else {
				suggested := SuggestRenamedID(id, localHostID, usedBotIDs)
				usedBotIDs[suggested], plan.Bots = true, append(plan.Bots, BotMergeItem{BotID: id, Classification: BotPlanCollision, LocalName: lb.Name, RemoteName: rb.Name, LocalDescription: lb.Description, RemoteDescription: rb.Description, LocalScheduleCount: len(lb.Schedules), RemoteScheduleCount: len(rb.Schedules), RemoteUpdatedAt: rb.UpdatedAt, SuggestedRenameID: suggested, DefaultStrategy: BotStrategyMerge, StrategyOptions: []string{BotStrategyKeepRemote, BotStrategyRenameLocal, BotStrategyMerge}, DiffFields: diffs})
				plan.Summary.BotsCollision++
			}
		}
	}
	localProjects := make(map[string]project.ProjectConfig, localProjCap)
	localByRoot := make(map[string][]project.ProjectConfig, localProjCap)
	usedProjectIDs := make(map[string]bool, localProjCap+remoteProjCap)
	if localCfg != nil {
		for _, p := range localCfg.Projects {
			id := strings.TrimSpace(p.ID)
			if id == "" {
				continue
			}
			localProjects[id], usedProjectIDs[id] = p, true
			if rc := lowerTrimASCII(p.RootCommit); rc != "" {
				localByRoot[rc] = append(localByRoot[rc], p)
			}
		}
	}
	remoteProjects := make(map[string]project.ProjectConfig, remoteProjCap)
	for _, p := range remoteBundle.Projects {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			continue
		}
		remoteProjects[id], usedProjectIDs[id] = p, true
	}
	handledLocal := make(map[string]bool, localProjCap)
	handledRemote := make(map[string]bool, remoteProjCap)
	minSharedCap := min(len(localProjects), len(remoteProjects))
	sharedIDs := make([]string, 0, minSharedCap)
	for id := range localProjects {
		if _, ok := remoteProjects[id]; ok {
			sharedIDs = append(sharedIDs, id)
		}
	}
	sort.Strings(sharedIDs)
	for _, id := range sharedIDs {
		lp, rp := localProjects[id], remoteProjects[id]
		lRoot, rRoot := lowerTrimASCII(lp.RootCommit), lowerTrimASCII(rp.RootCommit)
		handledLocal[id], handledRemote[id] = true, true
		if lRoot != "" && rRoot != "" && lRoot != rRoot {
			suggested := SuggestRenamedID(id, localHostID, usedProjectIDs)
			usedProjectIDs[suggested], plan.Projects = true, append(plan.Projects, ProjectMergeItem{ProjectID: id, LocalProjectID: lp.ID, RemoteProjectID: rp.ID, Classification: ProjectPlanIDCollisionDiffRepo, LocalName: lp.Name, RemoteName: rp.Name, LocalRootCommit: lp.RootCommit, RemoteRootCommit: rp.RootCommit, Suggestion: formatIDCollisionSuggestion(id), SuggestedRenameID: suggested, DefaultStrategy: ProjectStrategyKeepLocal, StrategyOptions: []string{ProjectStrategyKeepLocal, ProjectStrategyRenameLocal, ProjectStrategyRenameRemote, ProjectStrategySkip}})
			plan.Summary.ProjectsIDCollisionDiffRepo++
			continue
		}
		if projectsPortableEqual(lp, rp) {
			plan.Projects = append(plan.Projects, ProjectMergeItem{ProjectID: id, LocalProjectID: lp.ID, RemoteProjectID: rp.ID, Classification: ProjectPlanIdentical, LocalName: lp.Name, RemoteName: rp.Name, LocalRootCommit: lp.RootCommit, RemoteRootCommit: rp.RootCommit})
			plan.Summary.ProjectsIdentical++
		} else {
			plan.Projects = append(plan.Projects, ProjectMergeItem{ProjectID: id, LocalProjectID: lp.ID, RemoteProjectID: rp.ID, Classification: ProjectPlanUpdateFromRemote, LocalName: lp.Name, RemoteName: rp.Name, LocalRootCommit: lp.RootCommit, RemoteRootCommit: rp.RootCommit})
			plan.Summary.ProjectsUpdateFromRemote++
		}
	}
	remainingRemoteIDs := make([]string, 0, len(remoteProjects)-len(sharedIDs))
	for id := range remoteProjects {
		if !handledRemote[id] {
			remainingRemoteIDs = append(remainingRemoteIDs, id)
		}
	}
	slices.Sort(remainingRemoteIDs)
	for _, cands := range localByRoot {
		if len(cands) > 1 {
			slices.SortFunc(cands, func(a, b project.ProjectConfig) int { return cmp.Compare(a.ID, b.ID) })
		}
	}
	localByRootCursor := make(map[string]int, len(localByRoot))
	for _, rid := range remainingRemoteIDs {
		rp := remoteProjects[rid]
		rRoot, matchedLocal := lowerTrimASCII(rp.RootCommit), ""
		if rRoot != "" {
			cands := localByRoot[rRoot]
			idx := localByRootCursor[rRoot]
			for idx < len(cands) && handledLocal[strings.TrimSpace(cands[idx].ID)] {
				idx++
			}
			if idx < len(cands) {
				matchedLocal = strings.TrimSpace(cands[idx].ID)
				idx++
			}
			localByRootCursor[rRoot] = idx
		}
		if matchedLocal != "" {
			lp := localProjects[matchedLocal]
			handledLocal[matchedLocal], handledRemote[rid], plan.Projects = true, true, append(plan.Projects, ProjectMergeItem{ProjectID: rp.ID, LocalProjectID: lp.ID, RemoteProjectID: rp.ID, Classification: ProjectPlanSameRepoDiffID, LocalName: lp.Name, RemoteName: rp.Name, LocalRootCommit: lp.RootCommit, RemoteRootCommit: rp.RootCommit, Suggestion: formatSameRepoSuggestion(lp.ID, rp.ID, rp.RootCommit), DefaultStrategy: ProjectStrategyUnifyRemote, StrategyOptions: []string{ProjectStrategyUnifyRemote, ProjectStrategyUnifyLocal, ProjectStrategySkip}})
			plan.Summary.ProjectsSameRepoDiffID++
			continue
		}
		handledRemote[rid], plan.Projects = true, append(plan.Projects, ProjectMergeItem{ProjectID: rp.ID, RemoteProjectID: rp.ID, Classification: ProjectPlanAddFromRemote, RemoteName: rp.Name, RemoteRootCommit: rp.RootCommit})
		plan.Summary.ProjectsAddFromRemote++
	}
	remainingLocalIDs := make([]string, 0, len(localProjects)-len(handledLocal))
	for id := range localProjects {
		if !handledLocal[id] {
			remainingLocalIDs = append(remainingLocalIDs, id)
		}
	}
	slices.Sort(remainingLocalIDs)
	for _, lid := range remainingLocalIDs {
		lp := localProjects[lid]
		plan.Projects = append(plan.Projects, ProjectMergeItem{ProjectID: lp.ID, LocalProjectID: lp.ID, Classification: ProjectPlanKeepLocalOnly, LocalName: lp.Name, LocalRootCommit: lp.RootCommit})
		plan.Summary.ProjectsKeepLocalOnly++
	}
	slices.SortFunc(plan.Projects, func(a, b ProjectMergeItem) int {
		if c := cmp.Compare(a.ProjectID, b.ProjectID); c != 0 {
			return c
		}
		return cmp.Compare(a.LocalProjectID, b.LocalProjectID)
	})
	plan.Summary.RequiresResolution = plan.Summary.BotsCollision > 0 || plan.Summary.ProjectsIDCollisionDiffRepo > 0 || plan.Summary.ProjectsSameRepoDiffID > 0
	return plan
}
