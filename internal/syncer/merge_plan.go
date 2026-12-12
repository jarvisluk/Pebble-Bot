package syncer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/project"
)

const (
	BotPlanAddFromRemote = "add_from_remote"
	BotPlanKeepLocalOnly = "keep_local_only"
	BotPlanIdentical     = "identical"
	BotPlanCollision     = "collision"

	BotStrategyKeepRemote  = "keep_remote"
	BotStrategyRenameLocal = "rename_local"
	BotStrategyMerge       = "merge"
	BotStrategyKeepLocal   = "keep_local"

	ProjectPlanAddFromRemote       = "add_from_remote"
	ProjectPlanKeepLocalOnly       = "keep_local_only"
	ProjectPlanIdentical           = "identical"
	ProjectPlanUpdateFromRemote    = "update_from_remote"
	ProjectPlanIDCollisionDiffRepo = "id_collision_different_repo"
	ProjectPlanSameRepoDiffID      = "same_repo_different_id"

	ProjectStrategyKeepLocal    = "keep_local"
	ProjectStrategyRenameLocal  = "rename_local"
	ProjectStrategyRenameRemote = "rename_remote"
	ProjectStrategyUnifyRemote  = "unify_remote_id"
	ProjectStrategyUnifyLocal   = "unify_local_id"
	ProjectStrategySkip         = "skip"
)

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
		c.Strategy = strings.TrimSpace(s)
		c.NewID = ""
		return nil
	}
	type rawChoice ResolutionChoice
	var raw rawChoice
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Strategy = strings.TrimSpace(raw.Strategy)
	c.NewID = strings.TrimSpace(raw.NewID)
	return nil
}

func SuggestRenamedID(baseID, hostTag string, used map[string]bool) string {
	base := strings.TrimSpace(baseID)
	if base == "" {
		base = "item"
	}
	tag := sanitizeRenameSuffix(hostTag)
	if tag == "" {
		tag = "local"
	}
	cand := base + "-" + tag
	if len(cand) > 64 {
		cand = strings.TrimRight(cand[:64], "-_")
	}
	if !used[cand] {
		return cand
	}
	for i := 2; i < 1000; i++ {
		suf := "-" + strconv.Itoa(i)
		prefix := cand
		if len(prefix)+len(suf) > 64 {
			prefix = strings.TrimRight(prefix[:64-len(suf)], "-_")
		}
		next := prefix + suf
		if !used[next] {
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
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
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
	if len(out) > 20 {
		out = strings.TrimRight(out[:20], "-_")
	}
	return out
}

func diffPortableBot(local config.BotConfig, remote config.PortableBotConfig) []string {
	var diffs []string
	localName := strings.TrimSpace(local.Name)
	remoteName := strings.TrimSpace(remote.Name)
	if remoteName == "" {
		remoteName = strings.TrimSpace(remote.ID)
	}
	if localName != remoteName {
		diffs = append(diffs, "name")
	}
	if strings.TrimSpace(local.Description) != strings.TrimSpace(remote.Description) {
		diffs = append(diffs, "description")
	}
	if strings.TrimSpace(local.Avatar) != strings.TrimSpace(remote.Avatar) {
		diffs = append(diffs, "avatar")
	}
	if strings.TrimSpace(local.Color) != strings.TrimSpace(remote.Color) {
		diffs = append(diffs, "color")
	}
	if local.PrivateSessions != remote.PrivateSessions {
		diffs = append(diffs, "privateSessions")
	}
	localAllowed := config.SanitizePortableAllowedProjects(local.AllowedProjects)
	remoteAllowed := config.SanitizePortableAllowedProjects(remote.AllowedProjects)
	if !slices.Equal(localAllowed, remoteAllowed) {
		diffs = append(diffs, "allowedProjects")
	}
	localScheds := config.SanitizePortableSchedules(local.Schedules)
	remoteScheds := config.SanitizePortableSchedules(remote.Schedules)
	if !reflect.DeepEqual(localScheds, remoteScheds) {
		diffs = append(diffs, "schedules")
	}
	return diffs
}

func projectsPortableEqual(a, b project.ProjectConfig) bool {
	return strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name) &&
		strings.TrimSpace(a.Description) == strings.TrimSpace(b.Description) &&
		strings.TrimSpace(a.DefaultBranch) == strings.TrimSpace(b.DefaultBranch) &&
		strings.EqualFold(strings.TrimSpace(a.RootCommit), strings.TrimSpace(b.RootCommit)) &&
		strings.TrimSpace(a.CanonicalOrigin) == strings.TrimSpace(b.CanonicalOrigin) &&
		reflect.DeepEqual(a.Sync, b.Sync)
}

func BuildJoinMergePlan(localCfg *config.HubConfig, remoteBundle config.PortableBundle, localHostID string) JoinMergePlan {
	plan := JoinMergePlan{
		LocalHostID:  strings.TrimSpace(localHostID),
		RemoteHostID: strings.TrimSpace(remoteBundle.SourceHost),
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Bots:         []BotMergeItem{},
		Projects:     []ProjectMergeItem{},
	}

	localBots := make(map[string]config.BotConfig)
	usedBotIDs := make(map[string]bool)
	if localCfg != nil {
		for _, b := range localCfg.Bots {
			id := strings.TrimSpace(b.ID)
			if id == "" {
				continue
			}
			localBots[id] = b
			usedBotIDs[id] = true
		}
	}
	remoteBots := make(map[string]config.PortableBotConfig)
	for _, pb := range remoteBundle.Bots {
		id := strings.TrimSpace(pb.ID)
		if id == "" || pb.Deleted {
			continue
		}
		remoteBots[id] = pb
		usedBotIDs[id] = true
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
			plan.Bots = append(plan.Bots, BotMergeItem{
				BotID:               id,
				Classification:      BotPlanAddFromRemote,
				RemoteName:          rb.Name,
				RemoteDescription:   rb.Description,
				RemoteScheduleCount: len(rb.Schedules),
				RemoteUpdatedAt:     rb.UpdatedAt,
			})
			plan.Summary.BotsAddFromRemote++

		case hasLocal && !hasRemote:
			plan.Bots = append(plan.Bots, BotMergeItem{
				BotID:              id,
				Classification:     BotPlanKeepLocalOnly,
				LocalName:          lb.Name,
				LocalDescription:   lb.Description,
				LocalScheduleCount: len(lb.Schedules),
			})
			plan.Summary.BotsKeepLocalOnly++

		case hasLocal && hasRemote:
			diffs := diffPortableBot(lb, rb)
			if len(diffs) == 0 {
				plan.Bots = append(plan.Bots, BotMergeItem{
					BotID:               id,
					Classification:      BotPlanIdentical,
					LocalName:           lb.Name,
					RemoteName:          rb.Name,
					LocalDescription:    lb.Description,
					RemoteDescription:   rb.Description,
					LocalScheduleCount:  len(lb.Schedules),
					RemoteScheduleCount: len(rb.Schedules),
					RemoteUpdatedAt:     rb.UpdatedAt,
				})
				plan.Summary.BotsIdentical++
			} else {
				suggested := SuggestRenamedID(id, localHostID, usedBotIDs)
				usedBotIDs[suggested] = true
				plan.Bots = append(plan.Bots, BotMergeItem{
					BotID:               id,
					Classification:      BotPlanCollision,
					LocalName:           lb.Name,
					RemoteName:          rb.Name,
					LocalDescription:    lb.Description,
					RemoteDescription:   rb.Description,
					LocalScheduleCount:  len(lb.Schedules),
					RemoteScheduleCount: len(rb.Schedules),
					RemoteUpdatedAt:     rb.UpdatedAt,
					SuggestedRenameID:   suggested,
					DefaultStrategy:     BotStrategyMerge,
					StrategyOptions:     []string{BotStrategyKeepRemote, BotStrategyRenameLocal, BotStrategyMerge},
					DiffFields:          diffs,
				})
				plan.Summary.BotsCollision++
			}
		}
	}

	localProjects := make(map[string]project.ProjectConfig)
	localByRoot := make(map[string][]project.ProjectConfig)
	usedProjectIDs := make(map[string]bool)
	if localCfg != nil {
		for _, p := range localCfg.Projects {
			id := strings.TrimSpace(p.ID)
			if id == "" {
				continue
			}
			localProjects[id] = p
			usedProjectIDs[id] = true
			if rc := strings.ToLower(strings.TrimSpace(p.RootCommit)); rc != "" {
				localByRoot[rc] = append(localByRoot[rc], p)
			}
		}
	}
	remoteProjects := make(map[string]project.ProjectConfig)
	for _, p := range remoteBundle.Projects {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			continue
		}
		remoteProjects[id] = p
		usedProjectIDs[id] = true
	}

	handledLocal := make(map[string]bool)
	handledRemote := make(map[string]bool)

	sharedIDs := make([]string, 0)
	for id := range localProjects {
		if _, ok := remoteProjects[id]; ok {
			sharedIDs = append(sharedIDs, id)
		}
	}
	sort.Strings(sharedIDs)

	for _, id := range sharedIDs {
		lp := localProjects[id]
		rp := remoteProjects[id]
		lRoot := strings.ToLower(strings.TrimSpace(lp.RootCommit))
		rRoot := strings.ToLower(strings.TrimSpace(rp.RootCommit))
		handledLocal[id] = true
		handledRemote[id] = true

		if lRoot != "" && rRoot != "" && lRoot != rRoot {
			suggested := SuggestRenamedID(id, localHostID, usedProjectIDs)
			usedProjectIDs[suggested] = true
			plan.Projects = append(plan.Projects, ProjectMergeItem{
				ProjectID:         id,
				LocalProjectID:    lp.ID,
				RemoteProjectID:   rp.ID,
				Classification:    ProjectPlanIDCollisionDiffRepo,
				LocalName:         lp.Name,
				RemoteName:        rp.Name,
				LocalRootCommit:   lp.RootCommit,
				RemoteRootCommit:  rp.RootCommit,
				Suggestion:        fmt.Sprintf("Project ID %q refers to different git repositories on local and remote hosts; rename one before merging.", id),
				SuggestedRenameID: suggested,
				DefaultStrategy:   ProjectStrategyKeepLocal,
				StrategyOptions:   []string{ProjectStrategyKeepLocal, ProjectStrategyRenameLocal, ProjectStrategyRenameRemote, ProjectStrategySkip},
			})
			plan.Summary.ProjectsIDCollisionDiffRepo++
			continue
		}

		if projectsPortableEqual(lp, rp) {
			plan.Projects = append(plan.Projects, ProjectMergeItem{
				ProjectID:        id,
				LocalProjectID:   lp.ID,
				RemoteProjectID:  rp.ID,
				Classification:   ProjectPlanIdentical,
				LocalName:        lp.Name,
				RemoteName:       rp.Name,
				LocalRootCommit:  lp.RootCommit,
				RemoteRootCommit: rp.RootCommit,
			})
			plan.Summary.ProjectsIdentical++
		} else {
			plan.Projects = append(plan.Projects, ProjectMergeItem{
				ProjectID:        id,
				LocalProjectID:   lp.ID,
				RemoteProjectID:  rp.ID,
				Classification:   ProjectPlanUpdateFromRemote,
				LocalName:        lp.Name,
				RemoteName:       rp.Name,
				LocalRootCommit:  lp.RootCommit,
				RemoteRootCommit: rp.RootCommit,
			})
			plan.Summary.ProjectsUpdateFromRemote++
		}
	}

	remainingRemoteIDs := make([]string, 0, len(remoteProjects))
	for id := range remoteProjects {
		if !handledRemote[id] {
			remainingRemoteIDs = append(remainingRemoteIDs, id)
		}
	}
	sort.Strings(remainingRemoteIDs)

	for _, rid := range remainingRemoteIDs {
		rp := remoteProjects[rid]
		rRoot := strings.ToLower(strings.TrimSpace(rp.RootCommit))
		matchedLocal := ""
		if rRoot != "" {
			cands := localByRoot[rRoot]
			sort.Slice(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })
			for _, lp := range cands {
				if !handledLocal[lp.ID] {
					matchedLocal = lp.ID
					break
				}
			}
		}
		if matchedLocal != "" {
			lp := localProjects[matchedLocal]
			handledLocal[matchedLocal] = true
			handledRemote[rid] = true
			plan.Projects = append(plan.Projects, ProjectMergeItem{
				ProjectID:        rp.ID,
				LocalProjectID:   lp.ID,
				RemoteProjectID:  rp.ID,
				Classification:   ProjectPlanSameRepoDiffID,
				LocalName:        lp.Name,
				RemoteName:       rp.Name,
				LocalRootCommit:  lp.RootCommit,
				RemoteRootCommit: rp.RootCommit,
				Suggestion:       fmt.Sprintf("Unify local project %q with remote project %q (same rootCommit %s).", lp.ID, rp.ID, rp.RootCommit),
				DefaultStrategy:  ProjectStrategyUnifyRemote,
				StrategyOptions:  []string{ProjectStrategyUnifyRemote, ProjectStrategyUnifyLocal, ProjectStrategySkip},
			})
			plan.Summary.ProjectsSameRepoDiffID++
			continue
		}

		handledRemote[rid] = true
		plan.Projects = append(plan.Projects, ProjectMergeItem{
			ProjectID:        rp.ID,
			RemoteProjectID:  rp.ID,
			Classification:   ProjectPlanAddFromRemote,
			RemoteName:       rp.Name,
			RemoteRootCommit: rp.RootCommit,
		})
		plan.Summary.ProjectsAddFromRemote++
	}

	remainingLocalIDs := make([]string, 0, len(localProjects))
	for id := range localProjects {
		if !handledLocal[id] {
			remainingLocalIDs = append(remainingLocalIDs, id)
		}
	}
	sort.Strings(remainingLocalIDs)
	for _, lid := range remainingLocalIDs {
		lp := localProjects[lid]
		plan.Projects = append(plan.Projects, ProjectMergeItem{
			ProjectID:       lp.ID,
			LocalProjectID:  lp.ID,
			Classification:  ProjectPlanKeepLocalOnly,
			LocalName:       lp.Name,
			LocalRootCommit: lp.RootCommit,
		})
		plan.Summary.ProjectsKeepLocalOnly++
	}

	sort.Slice(plan.Projects, func(i, j int) bool {
		if plan.Projects[i].ProjectID != plan.Projects[j].ProjectID {
			return plan.Projects[i].ProjectID < plan.Projects[j].ProjectID
		}
		return plan.Projects[i].LocalProjectID < plan.Projects[j].LocalProjectID
	})

	plan.Summary.RequiresResolution = plan.Summary.BotsCollision > 0 ||
		plan.Summary.ProjectsIDCollisionDiffRepo > 0 ||
		plan.Summary.ProjectsSameRepoDiffID > 0

	return plan
}
