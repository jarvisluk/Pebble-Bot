package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type DreamRunResult struct {
	Scope          string                   `json:"scope,omitempty"`
	BotID          string                   `json:"botId"`
	Skipped        bool                     `json:"skipped,omitempty"`
	Reason         string                   `json:"reason,omitempty"`
	Summary        string                   `json:"summary,omitempty"`
	DiaryPath      string                   `json:"diaryPath,omitempty"`
	IndexPath      string                   `json:"indexPath,omitempty"`
	IndexLines     int                      `json:"indexLines,omitempty"`
	Applied        *memory.DreamApplyResult `json:"applied,omitempty"`
	ProjectResults []ProjectDreamResult     `json:"projectResults,omitempty"`
	Error          string                   `json:"error,omitempty"`
}

type DreamRunOptions struct {
	BotID           string `json:"botId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	Force           bool   `json:"force,omitempty"`
	LookbackDays    int    `json:"days,omitempty"`
	ClearCandidates bool   `json:"clearCandidates,omitempty"`
	FlushNoticesNow bool   `json:"flushNoticesNow,omitempty"`
	DryRun          bool   `json:"dryRun,omitempty"`
}

type DreamDryRunPreview struct {
	LookbackDays     int            `json:"lookbackDays,omitempty"`
	LookbackSinceUTC string         `json:"lookbackSinceUtc,omitempty"`
	TaskLessonsByBot map[string]int `json:"taskLessonsByBot,omitempty"`
	RoutineLessons   map[string]int `json:"routineLessonsByBot,omitempty"`
	ProjectLessons   map[string]int `json:"projectLessonsByProject,omitempty"`
}

type DreamRunReport struct {
	Results          []DreamRunResult               `json:"results"`
	CandidateCleanup *memory.CandidateCleanupResult `json:"candidateCleanup,omitempty"`
	NoticesQueued    int                            `json:"noticesQueued,omitempty"`
	NoticesFlushed   int                            `json:"noticesFlushed,omitempty"`
	DryRun           bool                           `json:"dryRun,omitempty"`
	Preview          *DreamDryRunPreview            `json:"preview,omitempty"`
}

type ProjectDreamResult struct {
	ProjectID  string                   `json:"projectId"`
	Skipped    bool                     `json:"skipped,omitempty"`
	Reason     string                   `json:"reason,omitempty"`
	Summary    string                   `json:"summary,omitempty"`
	DiaryPath  string                   `json:"diaryPath,omitempty"`
	IndexPath  string                   `json:"indexPath,omitempty"`
	IndexLines int                      `json:"indexLines,omitempty"`
	Applied    *memory.DreamApplyResult `json:"applied,omitempty"`
	Error      string                   `json:"error,omitempty"`
}

const (
	dreamMaxUserMDRunes      = 16000
	dreamMaxAgentsMDRunes    = 3000
	dreamMaxRoutineSummaries = 20
	dreamRoutinePromptRunes  = 180
)

func (h *Hub) RunMemoryDream(ctx context.Context, botID string, force bool) ([]DreamRunResult, error) {
	report, err := h.RunMemoryDreamWithOptions(ctx, DreamRunOptions{BotID: botID, Force: force})
	if report == nil {
		return nil, err
	}
	return report.Results, err
}

func (h *Hub) RunMemoryDreamWithOptions(ctx context.Context, opts DreamRunOptions) (*DreamRunReport, error) {
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	opts.BotID = strings.TrimSpace(opts.BotID)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	if opts.LookbackDays < 0 {
		return nil, fmt.Errorf("%w: days must be >= 0", memory.ErrInvalidRequest)
	}
	if opts.LookbackDays > 365 {
		opts.LookbackDays = 365
	}
	if opts.ProjectID != "" && len(h.snapshotProjectConfigs()) > 0 && !h.ProjectExists(opts.ProjectID) {
		return nil, fmt.Errorf("project %q not found", opts.ProjectID)
	}
	runGlobalPass := opts.BotID == "" && opts.ProjectID == ""
	var targets []config.BotConfig
	if opts.BotID != "" {
		b, ok := h.GetBot(opts.BotID)
		if !ok {
			return nil, fmt.Errorf("bot %q not found: %w", opts.BotID, ErrBotNotFound)
		}
		targets = []config.BotConfig{b}
	} else {
		targets = h.Bots()
	}

	now := h.now().UTC()
	lookbackSince := ""
	if opts.LookbackDays > 0 {
		lookbackSince = now.Add(-time.Duration(opts.LookbackDays) * 24 * time.Hour).Format(state.FixedWidthUTCFormat)
	}

	report := &DreamRunReport{
		Results: make([]DreamRunResult, 0, len(targets)+1),
		DryRun:  opts.DryRun,
	}

	if opts.DryRun {
		preview := &DreamDryRunPreview{
			LookbackDays:     opts.LookbackDays,
			LookbackSinceUTC: lookbackSince,
			TaskLessonsByBot: map[string]int{},
			RoutineLessons:   map[string]int{},
			ProjectLessons:   map[string]int{},
		}
		maxTasks, maxRoutines, totalBudget := dreamLessonLimits(opts.LookbackDays > 0)
		for _, bot := range targets {
			sinceTask := lookbackSince
			sinceRoutine := lookbackSince
			if sinceTask == "" {
				cur := h.memory.GetDreamCursor(memory.ScopeBot, bot.ID)
				sinceTask = cur.LastTaskLessonAt
				sinceRoutine = cur.LastRoutineLessonAt
			}
			tl, _ := h.collectDreamTaskLessons(bot.ID, opts.ProjectID, sinceTask, maxTasks, totalBudget)
			rl, _ := h.collectDreamRoutineLessons(bot.ID, sinceRoutine, maxRoutines, totalBudget/2)
			if len(tl) > 0 {
				preview.TaskLessonsByBot[bot.ID] = len(tl)
			}
			if len(rl) > 0 {
				preview.RoutineLessons[bot.ID] = len(rl)
			}
			if !bot.PrivateSessions {
				for _, pid := range h.resolveDreamTargetProjects(bot, opts.ProjectID) {
					psince := lookbackSince
					if psince == "" {
						pcur := h.getProjectDreamCursor(pid)
						psince = pcur.BotTaskLessonAt[bot.ID]
					}
					ptl, _ := h.collectDreamTaskLessons(bot.ID, pid, psince, maxTasks, totalBudget)
					if len(ptl) > 0 {
						preview.ProjectLessons[pid] += len(ptl)
					}
				}
			}
		}
		report.Preview = preview
		if opts.ClearCandidates {
			cleanupRes, cErr := h.memory.CleanupCandidates(ctx, memory.CandidateCleanupOpts{
				BotID:     opts.BotID,
				ProjectID: opts.ProjectID,
				DryRun:    true,
			}, now)
			if cErr != nil {
				return report, cErr
			}
			report.CandidateCleanup = cleanupRes
		}
		return report, nil
	}

	h.lanesMu.RLock()
	memCfg, bgConfigured := h.cfg.Memory, h.resolveBackgroundTargetLocked(nil).configured
	h.lanesMu.RUnlock()
	minNew := memCfg.EffectiveDreamMinNewMessages()
	anyPublicBotRan := false
	var newlyActivatedGlobal []memory.DreamAutoActivatedGlobalItem

	for _, bot := range targets {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		r := h.runDreamForBotWithOpts(ctx, bot, bgConfigured, minNew, opts, lookbackSince)
		if !bot.PrivateSessions {
			if !r.Skipped && r.Error == "" {
				anyPublicBotRan = true
			} else {
				for _, pr := range r.ProjectResults {
					if !pr.Skipped && pr.Error == "" {
						anyPublicBotRan = true
						break
					}
				}
			}
		}
		if r.Applied != nil && len(r.Applied.AutoActivatedGlobal) > 0 {
			newlyActivatedGlobal = append(newlyActivatedGlobal, r.Applied.AutoActivatedGlobal...)
		}
		report.Results = append(report.Results, r)
	}
	if runGlobalPass && ctx.Err() == nil {
		gRes := h.runGlobalDream(ctx, targets, bgConfigured, opts.Force || opts.LookbackDays > 0, anyPublicBotRan)
		if gRes.Applied != nil && len(gRes.Applied.AutoActivatedGlobal) > 0 {
			newlyActivatedGlobal = append(newlyActivatedGlobal, gRes.Applied.AutoActivatedGlobal...)
		}
		report.Results = append(report.Results, gRes)
	}
	if opts.ClearCandidates && ctx.Err() == nil {
		cleanupRes, cErr := h.memory.CleanupCandidates(ctx, memory.CandidateCleanupOpts{
			BotID:     opts.BotID,
			ProjectID: opts.ProjectID,
			DryRun:    false,
		}, now)
		if cErr != nil {
			return report, cErr
		}
		report.CandidateCleanup = cleanupRes
		if cleanupRes != nil && len(cleanupRes.AutoActivatedGlobal) > 0 {
			newlyActivatedGlobal = append(newlyActivatedGlobal, cleanupRes.AutoActivatedGlobal...)
		}
	}
	if len(newlyActivatedGlobal) > 0 {
		h.enqueuePendingDreamGlobalNotices(newlyActivatedGlobal, now)
		report.NoticesQueued = len(newlyActivatedGlobal)
	}
	if opts.FlushNoticesNow && ctx.Err() == nil {
		flushed, _ := h.FlushPendingDreamGlobalNotices(ctx, now)
		report.NoticesFlushed = flushed
	}
	return report, nil
}

func dreamLessonLimits(backfill bool) (maxTasks, maxRoutines, totalBudget int) {
	if backfill {
		return dreamBackfillMaxTaskLessons, dreamBackfillMaxRoutineLessons, dreamBackfillLessonsTotalRunes
	}
	return dreamMaxTaskLessons, dreamMaxRoutineLessons, dreamMaxLessonsTotalRunes
}

func (h *Hub) resolveDreamTargetProjects(bot config.BotConfig, projectFilter string) []string {
	if bot.PrivateSessions {
		return nil
	}
	if pid := strings.TrimSpace(projectFilter); pid != "" {
		if !bot.CanAccessProject(pid) {
			return nil
		}
		if len(h.snapshotProjectConfigs()) > 0 && !h.ProjectExists(pid) {
			return nil
		}
		return []string{pid}
	}
	return h.dreamProjectsForBot(bot)
}

func (h *Hub) runDreamForBot(ctx context.Context, bot config.BotConfig, bgConfigured bool, minNew int, force bool) (res DreamRunResult) {
	return h.runDreamForBotWithOpts(ctx, bot, bgConfigured, minNew, DreamRunOptions{Force: force}, "")
}

func (h *Hub) runDreamForBotWithOpts(ctx context.Context, bot config.BotConfig, bgConfigured bool, minNew int, opts DreamRunOptions, lookbackSince string) (res DreamRunResult) {
	force := opts.Force
	res = DreamRunResult{Scope: memory.ScopeBot, BotID: bot.ID}
	h.dreamMu.Lock()
	if h.dreamActive[bot.ID] {
		h.dreamMu.Unlock()
		res.Skipped, res.Reason = true, "dream already running"
		return res
	}
	h.dreamActive[bot.ID] = true
	h.dreamMu.Unlock()
	h.notifyDrainState()
	defer func() {
		h.dreamMu.Lock()
		delete(h.dreamActive, bot.ID)
		h.dreamMu.Unlock()
		h.notifyDrainState()
	}()
	cur := h.memory.GetDreamCursor(memory.ScopeBot, bot.ID)
	excerpts, maxRowID, lastSessID, sessionIDs, msgCount := h.collectDreamMessages(bot.ID, cur.LastMessageRowID)
	dailyLogs, latestDaily := h.collectRecentDailyLogs(bot.ID, cur.LastDailyDate)
	compactionBlocks, latestCompactionAt, blockSessionIDs := h.collectDreamCompactionBlocks(bot.ID, cur.LastCompactionBlockAt)
	maxTasks, maxRoutines, totalBudget := dreamLessonLimits(lookbackSince != "")
	taskSince := cur.LastTaskLessonAt
	routineSince := cur.LastRoutineLessonAt
	if lookbackSince != "" {
		taskSince = lookbackSince
		routineSince = lookbackSince
	}
	taskLessons, latestTaskLessonAt := h.collectDreamTaskLessons(bot.ID, opts.ProjectID, taskSince, maxTasks, totalBudget)
	routineLessons, latestRoutineLessonAt := h.collectDreamRoutineLessons(bot.ID, routineSince, maxRoutines, totalBudget/2)
	botConflicts, _ := h.memory.ListCoreMemoryConflicts(memory.ScopeBot, bot.ID, "")
	defer func() {
		if ctx.Err() != nil || h.IsDraining() {
			return
		}
		res.ProjectResults = h.runProjectDreamsForBotWithOpts(ctx, bot, bgConfigured, minNew, opts, lookbackSince)
	}()
	hasNewLessons := len(taskLessons) > 0 || len(routineLessons) > 0
	if !force && msgCount < minNew && len(compactionBlocks) == 0 && !hasNewLessons && len(botConflicts) == 0 {
		res.Skipped, res.Reason = true, fmt.Sprintf("only %d new messages (min %d) and no new compaction blocks or troubleshooting lessons", msgCount, minNew)
		return res
	}
	if opts.ProjectID != "" && !hasNewLessons && len(botConflicts) == 0 && !force {
		res.Skipped, res.Reason = true, "project-only backfill mode"
		return res
	}
	if len(blockSessionIDs) > 0 {
		sessionIDs = append(sessionIDs, blockSessionIDs...)
	}
	var existingItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: bot.ID, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		existingItems = list.Items
	}
	var globalExistingItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		globalExistingItems = list.Items
	}
	var candidateItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: bot.ID, Status: memory.StatusCandidate, Limit: 30}); err == nil && list != nil {
		candidateItems = append(candidateItems, list.Items...)
	}
	if !bot.PrivateSessions {
		if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusCandidate, Limit: 30}); err == nil && list != nil {
			candidateItems = append(candidateItems, h.memory.FilterGlobalCandidatesForBotDream(ctx, list.Items, bot.ID)...)
		}
	}
	sharedUserMD := h.readSharedUserMDForDream()
	botAgentsMD := h.readBotAgentsMDForDream(bot)
	routineDefs := collectBotRoutineSummaries(bot)
	dismissed := h.collectDismissedHints(bot.ID)
	prompt := memory.BuildDreamPrompt(memory.DreamPromptInput{
		Scope:               memory.ScopeBot,
		BotID:               bot.ID,
		ExistingItems:       existingItems,
		GlobalExistingItems: globalExistingItems,
		CandidateItems:      candidateItems,
		SharedUserMD:        sharedUserMD,
		BotAgentsMD:         botAgentsMD,
		RoutineDefinitions:  routineDefs,
		DailyLogs:           dailyLogs,
		SessionExcerpts:     excerpts,
		SubBotLessons:       taskLessons,
		RoutineLessons:      routineLessons,
		CompactionBlocks:    compactionBlocks,
		MemoryConflicts:     memory.ToDreamMemoryConflicts(botConflicts),
		DismissedHints:      dismissed,
		PrivateSessions:     bot.PrivateSessions,
		MaxIndexLines:       memory.BotIndexMaxLines,
	})
	prompt += "\n- Scope boundary: do NOT store repository-specific architecture, file paths, or project-only conventions in bot scope; keep those for project-scoped memory.\n"
	var outputText string
	if bgConfigured {
		bgRes, err := h.RunBackgroundTask(ctx, BackgroundRunOptions{Kind: BgTaskMemoryDream, BotID: bot.ID, Prompt: prompt, TimeoutSec: 180})
		if err != nil {
			res.Error = err.Error()
			return res
		}
		zzIf(bgRes != nil, func() { outputText = bgRes.Text })
	} else {
		turnRes, err := h.RunIsolated(ctx, bot.ID, prompt, IsolatedOptions{Source: "memory_dream", PermissionMode: config.PermissionModePlan, TimeoutSec: 180, TextOnly: true})
		if err != nil {
			res.Error = err.Error()
			return res
		}
		zzIf(turnRes != nil, func() { outputText = turnRes.Text })
	}
	plan, err := memory.ParseDreamPlan(outputText)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	zzIf(bot.PrivateSessions, func() { sanitizePrivateBotDreamPlan(plan, bot.ID) })
	now := time.Now().UTC()
	deferBotIndex := h.isBotSessionWarmForMemoryIndex(bot)
	deferGlobalIndex := deferBotIndex || h.hasAnyWarmBotSession()
	sourceProjID := strings.TrimSpace(opts.ProjectID)
	if sourceProjID == "" && !bot.PrivateSessions {
		if eff := strings.TrimSpace(h.EffectiveBotProjectTarget(bot.ID)); eff != "" {
			sourceProjID, _ = config.ParseProjectTarget(eff)
		}
	}
	applied, err := h.memory.ApplyDreamPlanWithContext(ctx, memory.ScopeBot, bot.ID, plan, now, memory.DreamApplyContext{
		SourceBotID:             bot.ID,
		SourceProjectID:         sourceProjID,
		SessionIDs:              sessionIDs,
		PrivateSessions:         bot.PrivateSessions,
		DeferIndexRewrite:       deferBotIndex,
		DeferGlobalIndexRewrite: deferGlobalIndex,
	})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if len(botConflicts) > 0 {
		var touched map[string]bool
		if applied != nil {
			touched = applied.TouchedItemIDs
		}
		if absorbed, fallbackMerged, _ := h.memory.AbsorbCoreMemoryConflicts(ctx, botConflicts, touched); absorbed > 0 {
			if applied != nil {
				applied.ConflictsAbsorbed += absorbed
				applied.Updated += fallbackMerged
			}
			if fallbackMerged > 0 && !deferBotIndex {
				if idxDoc, idxErr := h.memory.RebuildIndex(ctx, memory.ScopeBot, bot.ID); idxErr == nil && idxDoc != nil && applied != nil {
					applied.IndexPath, applied.IndexLines = idxDoc.Path, idxDoc.Lines
				}
			}
		}
	}
	if applied != nil && applied.IndexDeferred {
		h.logCacheDiag("info", "memory_dream_index_deferred", map[string]string{
			"bot": bot.ID,
		})
	}
	nextCur := cur
	nextCur.LastRunAt = now.Format(time.RFC3339)
	zzIf(maxRowID > nextCur.LastMessageRowID, func() { nextCur.LastMessageRowID = maxRowID })
	zzIf(lastSessID != "", func() { nextCur.LastSessionID = lastSessID })
	zzIf(latestDaily != "", func() { nextCur.LastDailyDate = latestDaily })
	zzIf(len(compactionBlocks) > 0 && latestCompactionAt != "" && latestCompactionAt > nextCur.LastCompactionBlockAt, func() { nextCur.LastCompactionBlockAt = latestCompactionAt })
	zzIf(latestTaskLessonAt != "" && latestTaskLessonAt > nextCur.LastTaskLessonAt, func() { nextCur.LastTaskLessonAt = latestTaskLessonAt })
	zzIf(latestRoutineLessonAt != "" && latestRoutineLessonAt > nextCur.LastRoutineLessonAt, func() { nextCur.LastRoutineLessonAt = latestRoutineLessonAt })
	nextCur.RunCount++
	if err := h.memory.SetDreamCursor(memory.ScopeBot, bot.ID, nextCur); err != nil {
		h.logCacheDiag("error", "memory_dream_cursor_error", map[string]string{
			"bot":    bot.ID,
			"reason": "cursor_persist_failed",
		})
	}
	res.Summary, res.DiaryPath, res.IndexPath, res.IndexLines, res.Applied = plan.Summary, applied.DiaryPath, applied.IndexPath, applied.IndexLines, applied
	return res
}

func (h *Hub) runProjectDreamsForBot(
	ctx context.Context,
	bot config.BotConfig,
	bgConfigured bool,
	minNew int,
	force bool,
) []ProjectDreamResult {
	return h.runProjectDreamsForBotWithOpts(ctx, bot, bgConfigured, minNew, DreamRunOptions{Force: force}, "")
}

func (h *Hub) runProjectDreamsForBotWithOpts(
	ctx context.Context,
	bot config.BotConfig,
	bgConfigured bool,
	minNew int,
	opts DreamRunOptions,
	lookbackSince string,
) []ProjectDreamResult {
	if bot.PrivateSessions {
		h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
			"bot":     bot.ID,
			"project": "",
			"reason":  "private_sessions",
		})
		return nil
	}
	projIDs := h.resolveDreamTargetProjects(bot, opts.ProjectID)
	if len(projIDs) == 0 {
		h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
			"bot":     bot.ID,
			"project": "",
			"reason":  "no_projects_resolved",
		})
		return nil
	}
	results := make([]ProjectDreamResult, 0, len(projIDs))
	for _, pid := range projIDs {
		results = append(results, h.runProjectDreamPassWithOpts(ctx, bot, pid, bgConfigured, minNew, opts.Force, lookbackSince))
	}
	return results
}

type projectDreamCursor struct {
	memory.DreamCursor
	BotMessageRowIDs     map[string]int64  `json:"botMessageRowIds,omitempty"`
	BotCompactionBlockAt map[string]string `json:"botCompactionBlockAt,omitempty"`
	BotTaskLessonAt      map[string]string `json:"botTaskLessonAt,omitempty"`
}

func projectDreamCursorKey(projectID string) string {
	return "memory_dream_cursor:project:" + strings.TrimSpace(projectID)
}

func (h *Hub) getProjectDreamCursor(projectID string) projectDreamCursor {
	if h == nil || h.store == nil || strings.TrimSpace(projectID) == "" {
		return projectDreamCursor{}
	}
	raw := strings.TrimSpace(h.store.GetMeta(projectDreamCursorKey(projectID)))
	if raw == "" {
		return projectDreamCursor{}
	}
	var cur projectDreamCursor
	if json.Unmarshal([]byte(raw), &cur) != nil {
		return projectDreamCursor{}
	}
	return cur
}

func (h *Hub) setProjectDreamCursor(projectID string, cur projectDreamCursor) error {
	if h == nil || h.store == nil || strings.TrimSpace(projectID) == "" {
		return nil
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	return h.store.SetMeta(projectDreamCursorKey(projectID), string(raw))
}

const maxDreamProjectsPerBot = 5

func (h *Hub) dreamProjectsForBot(bot config.BotConfig) []string {
	if h == nil || bot.PrivateSessions {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		pid := strings.TrimSpace(raw)
		if pid == "" || seen[pid] || len(out) >= maxDreamProjectsPerBot {
			return
		}
		if !bot.CanAccessProject(pid) {
			return
		}
		// Must not be called while holding h.lanesMu (ProjectExists acquires RLock).
		if !h.ProjectExists(pid) {
			h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
				"bot":     bot.ID,
				"project": pid,
				"reason":  "project_not_found",
			})
			return
		}
		seen[pid] = true
		out = append(out, pid)
	}
	if eff := strings.TrimSpace(h.EffectiveBotProjectTarget(bot.ID)); eff != "" {
		pid, _ := config.ParseProjectTarget(eff)
		add(pid)
	}
	if h.store != nil && h.store.DB() != nil {
		rows, err := h.store.DB().Query(
			`SELECT project_id FROM bot_tasks WHERE bot_id = ? AND TRIM(project_id) != '' GROUP BY project_id ORDER BY MAX(created_at) DESC LIMIT 5`,
			bot.ID,
		)
		if err != nil {
			h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
				"bot":     bot.ID,
				"project": "",
				"reason":  "bot_tasks_query_failed",
			})
		} else {
			defer rows.Close()
			for rows.Next() {
				var pid string
				if rows.Scan(&pid) == nil {
					add(pid)
				}
			}
			if err := rows.Err(); err != nil {
				h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
					"bot":     bot.ID,
					"project": "",
					"reason":  "bot_tasks_rows_err",
				})
			}
		}
	}
	if len(out) == 0 && len(bot.AllowedProjects) > 0 {
		for _, pid := range bot.AllowedProjects {
			add(pid)
		}
	}
	return out
}

func (h *Hub) collectProjectDailyLogs(projectID, sinceDate string) (logs []string, latestDate string) {
	if h == nil || h.memory == nil || strings.TrimSpace(projectID) == "" {
		return nil, sinceDate
	}
	projMemRoot := filepath.Join(h.memory.WorkspacesDir(), "_shared", "projects", projectID, "memory")
	dir := filepath.Join(projMemRoot, "daily")
	if info, err := os.Lstat(dir); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, sinceDate
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, sinceDate
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(strings.ToLower(ent.Name()), ".md") {
			continue
		}
		names = append(names, ent.Name())
	}
	sort.Strings(names)
	zzIf(len(names) > 7, func() { names = names[len(names)-7:] })
	latestDate = sinceDate
	for _, name := range names {
		d := strings.TrimSuffix(name, filepath.Ext(name))
		if sinceDate != "" && d < sinceDate {
			continue
		}
		raw, err := readDailyLogWithinMemoryJail(projMemRoot, dir, name)
		if err != nil || strings.TrimSpace(string(raw)) == "" {
			continue
		}
		logs = append(logs, truncateRunes(strings.TrimSpace(string(raw)), 2000))
		zzIf(d > latestDate, func() { latestDate = d })
	}
	return logs, latestDate
}

func (h *Hub) runProjectDreamPass(
	ctx context.Context,
	bot config.BotConfig,
	projectID string,
	bgConfigured bool,
	minNew int,
	force bool,
) ProjectDreamResult {
	return h.runProjectDreamPassWithOpts(ctx, bot, projectID, bgConfigured, minNew, force, "")
}

func (h *Hub) runProjectDreamPassWithOpts(
	ctx context.Context,
	bot config.BotConfig,
	projectID string,
	bgConfigured bool,
	minNew int,
	force bool,
	lookbackSince string,
) ProjectDreamResult {
	res := ProjectDreamResult{ProjectID: projectID}
	if bot.PrivateSessions {
		res.Skipped, res.Reason = true, "privateSessions blocks project dream"
		h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
			"bot":     bot.ID,
			"project": strings.TrimSpace(projectID),
			"reason":  "private_sessions",
		})
		return res
	}
	if projectID = strings.TrimSpace(projectID); projectID == "" || !bot.CanAccessProject(projectID) {
		res.Skipped, res.Reason = true, "project not accessible"
		h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
			"bot":     bot.ID,
			"project": projectID,
			"reason":  "project_not_accessible",
		})
		return res
	}
	cur := h.getProjectDreamCursor(projectID)
	lastRowForBot := cur.BotMessageRowIDs[bot.ID]
	if lastRowForBot == 0 && len(cur.BotMessageRowIDs) == 0 && cur.LastMessageRowID > 0 {
		lastRowForBot = cur.LastMessageRowID
	}
	projExcerpts, projMaxRowID, projLastSessID, projSessionIDs, projMsgCount := h.collectDreamMessages(bot.ID, lastRowForBot)
	projDailyLogs, latestDaily := h.collectProjectDailyLogs(projectID, cur.LastDailyDate)
	lastCompactForBot := cur.BotCompactionBlockAt[bot.ID]
	if lastCompactForBot == "" && len(cur.BotCompactionBlockAt) == 0 && cur.LastCompactionBlockAt != "" {
		lastCompactForBot = cur.LastCompactionBlockAt
	}
	projCompactionBlocks, projLatestCompactAt, blockSessionIDs := h.collectDreamCompactionBlocks(bot.ID, lastCompactForBot)
	maxTasks, _, totalBudget := dreamLessonLimits(lookbackSince != "")
	lastTaskLessonForBot := cur.BotTaskLessonAt[bot.ID]
	if lookbackSince != "" {
		lastTaskLessonForBot = lookbackSince
	}
	projTaskLessons, projLatestTaskLessonAt := h.collectDreamTaskLessons(bot.ID, projectID, lastTaskLessonForBot, maxTasks, totalBudget)
	projConflicts, _ := h.memory.ListCoreMemoryConflicts(memory.ScopeProject, "", projectID)
	hasNewMsgs := projMaxRowID > lastRowForBot && projMsgCount >= minNew
	hasNewCompaction := len(projCompactionBlocks) > 0 && projLatestCompactAt != "" && projLatestCompactAt > lastCompactForBot
	hasNewLessons := len(projTaskLessons) > 0
	if !force && len(projDailyLogs) == 0 && !hasNewMsgs && !hasNewCompaction && !hasNewLessons && len(projConflicts) == 0 {
		res.Skipped, res.Reason = true, "no new project activity"
		h.logCacheDiag("info", "memory_dream_project_skipped", map[string]string{
			"bot":     bot.ID,
			"project": projectID,
			"reason":  "no_new_project_activity",
		})
		return res
	}
	var existingItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: projectID, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		existingItems = list.Items
	}
	var candidateItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: projectID, Status: memory.StatusCandidate, Limit: 30}); err == nil && list != nil {
		candidateItems = list.Items
	}
	prompt := memory.BuildDreamPrompt(memory.DreamPromptInput{
		Scope:            memory.ScopeProject,
		ProjectID:        projectID,
		ExistingItems:    existingItems,
		CandidateItems:   candidateItems,
		DailyLogs:        projDailyLogs,
		SessionExcerpts:  projExcerpts,
		SubBotLessons:    projTaskLessons,
		CompactionBlocks: projCompactionBlocks,
		MemoryConflicts:  memory.ToDreamMemoryConflicts(projConflicts),
		DismissedHints:   h.collectProjectDismissedHints(projectID),
		MaxIndexLines:    memory.ProjectIndexMaxLines,
	})
	prompt += fmt.Sprintf("\n- Target project: %s. Store ONLY repository/project-specific architecture, conventions, file paths, pitfalls, anti-recurrence lessons, and decisions in scope=%q.\n", projectID, memory.ScopeProject)
	var outputText string
	if bgConfigured {
		bgRes, err := h.RunBackgroundTask(ctx, BackgroundRunOptions{Kind: BgTaskMemoryDream, BotID: bot.ID, Prompt: prompt, TimeoutSec: 180})
		if err != nil {
			res.Error = err.Error()
			h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
				"bot":     bot.ID,
				"project": projectID,
				"reason":  "background_task_failed",
			})
			return res
		}
		zzIf(bgRes != nil, func() { outputText = bgRes.Text })
	} else {
		turnRes, err := h.RunIsolated(ctx, bot.ID, prompt, IsolatedOptions{Source: "memory_dream", PermissionMode: config.PermissionModePlan, TimeoutSec: 180, TextOnly: true})
		if err != nil {
			res.Error = err.Error()
			h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
				"bot":     bot.ID,
				"project": projectID,
				"reason":  "isolated_run_failed",
			})
			return res
		}
		zzIf(turnRes != nil, func() { outputText = turnRes.Text })
	}
	plan, err := memory.ParseDreamPlan(outputText)
	if err != nil {
		res.Error = err.Error()
		h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
			"bot":     bot.ID,
			"project": projectID,
			"reason":  "parse_plan_failed",
		})
		return res
	}
	if len(blockSessionIDs) > 0 {
		merged := make([]string, 0, len(projSessionIDs)+len(blockSessionIDs))
		merged = append(merged, projSessionIDs...)
		merged = append(merged, blockSessionIDs...)
		projSessionIDs = merged
	}
	now := time.Now().UTC()
	applied, err := h.applyProjectDreamPlan(ctx, projectID, plan, bot.ID, projSessionIDs, now)
	if err != nil {
		res.Error = err.Error()
		h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
			"bot":     bot.ID,
			"project": projectID,
			"reason":  "apply_plan_failed",
		})
		return res
	}
	if len(projConflicts) > 0 {
		var touched map[string]bool
		if applied != nil {
			touched = applied.TouchedItemIDs
		}
		if absorbed, fallbackMerged, _ := h.memory.AbsorbCoreMemoryConflicts(ctx, projConflicts, touched); absorbed > 0 {
			if applied != nil {
				applied.ConflictsAbsorbed += absorbed
				applied.Updated += fallbackMerged
			}
			if fallbackMerged > 0 {
				if idxDoc, idxErr := h.memory.RebuildIndexFor(ctx, memory.ScopeProject, "", projectID); idxErr == nil && idxDoc != nil && applied != nil {
					applied.IndexPath, applied.IndexLines = idxDoc.Path, idxDoc.Lines
				}
			}
		}
	}
	nextCur := cur
	nextCur.LastRunAt = now.Format(time.RFC3339)
	if projMaxRowID > lastRowForBot {
		cloned := make(map[string]int64, len(nextCur.BotMessageRowIDs)+1)
		for k, v := range nextCur.BotMessageRowIDs {
			cloned[k] = v
		}
		cloned[bot.ID] = projMaxRowID
		nextCur.BotMessageRowIDs = cloned
	}
	zzIf(projMaxRowID > nextCur.LastMessageRowID, func() { nextCur.LastMessageRowID = projMaxRowID })
	zzIf(projLastSessID != "", func() { nextCur.LastSessionID = projLastSessID })
	zzIf(latestDaily != "", func() { nextCur.LastDailyDate = latestDaily })
	if len(projCompactionBlocks) > 0 && projLatestCompactAt != "" && projLatestCompactAt > lastCompactForBot {
		cloned := make(map[string]string, len(nextCur.BotCompactionBlockAt)+1)
		for k, v := range nextCur.BotCompactionBlockAt {
			cloned[k] = v
		}
		cloned[bot.ID] = projLatestCompactAt
		nextCur.BotCompactionBlockAt = cloned
	}
	zzIf(len(projCompactionBlocks) > 0 && projLatestCompactAt != "" && projLatestCompactAt > nextCur.LastCompactionBlockAt, func() { nextCur.LastCompactionBlockAt = projLatestCompactAt })
	if projLatestTaskLessonAt != "" && projLatestTaskLessonAt > nextCur.BotTaskLessonAt[bot.ID] {
		cloned := make(map[string]string, len(nextCur.BotTaskLessonAt)+1)
		for k, v := range nextCur.BotTaskLessonAt {
			cloned[k] = v
		}
		cloned[bot.ID] = projLatestTaskLessonAt
		nextCur.BotTaskLessonAt = cloned
	}
	zzIf(projLatestTaskLessonAt != "" && projLatestTaskLessonAt > nextCur.LastTaskLessonAt, func() { nextCur.LastTaskLessonAt = projLatestTaskLessonAt })
	nextCur.RunCount++
	if err := h.setProjectDreamCursor(projectID, nextCur); err != nil {
		h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
			"bot":     bot.ID,
			"project": projectID,
			"reason":  "cursor_persist_failed",
		})
	}
	res.Summary, res.Applied = plan.Summary, applied
	if applied != nil {
		res.DiaryPath, res.IndexPath, res.IndexLines = applied.DiaryPath, applied.IndexPath, applied.IndexLines
	}
	return res
}

func (h *Hub) applyProjectDreamPlan(ctx context.Context, projectID string, plan *memory.DreamPlan, sourceBotID string, sessionIDs []string, now time.Time) (*memory.DreamApplyResult, error) {
	if h == nil || h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	if plan == nil {
		return nil, errors.New("dream plan is nil")
	}
	if projectID = strings.TrimSpace(projectID); projectID == "" {
		return nil, errors.New("project id is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	nowISO, todayStr := now.Format(time.RFC3339), now.Format("2006-01-02")
	var initBots []string
	if b := strings.TrimSpace(sourceBotID); b != "" {
		initBots = []string{b}
	}
	initSourceSession := ""
	if len(sessionIDs) > 0 {
		initSourceSession = sessionIDs[len(sessionIDs)-1]
	}
	res := &memory.DreamApplyResult{TouchedItemIDs: make(map[string]bool)}
	var diaryOps []string
	activeFPs := make(map[string]bool)
	if existing, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: projectID, Status: memory.StatusActive, Limit: 100}); err == nil && existing != nil {
		for _, it := range existing.Items {
			activeFPs[memory.Fingerprint(memory.ScopeProject, projectID, it.Title, it.Text)] = true
		}
	}
	for _, op := range plan.Operations {
		act := strings.ToUpper(strings.TrimSpace(op.Action))
		if act == memory.DreamActionNoop || act == "" {
			res.Skipped++
			continue
		}
		if secErr := memory.CheckFields(map[string]string{
			"title": op.Title,
			"text":  op.Text,
			"why":   op.Why,
			"tags":  strings.Join(op.Tags, " "),
		}); secErr != nil {
			res.Blocked++
			res.Warnings = append(res.Warnings, fmt.Sprintf("blocked %s by secret guard: %v", act, secErr))
			continue
		}
		switch act {
		case memory.DreamActionAdd:
			if strings.TrimSpace(op.Text) == "" {
				res.Skipped++
				continue
			}
			title := memory.DeriveTitle(op.Title, op.Text)
			if h.memory.IsDismissed(ctx, memory.ScopeProject, projectID, title, op.Text) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked ADD %q: matches dismissed memory", title))
				continue
			}
			fp := memory.Fingerprint(memory.ScopeProject, projectID, title, op.Text)
			if activeFPs[fp] {
				res.Skipped++
				continue
			}
			conf := op.Confidence
			if conf <= 0 {
				conf = memory.DefaultConfidence
			}
			normKind := memory.NormalizeKind(op.Kind)
			saved, err := h.memory.Save(ctx, memory.SaveReq{
				Scope:            memory.ScopeProject,
				ProjectID:        projectID,
				Kind:             normKind,
				Title:            title,
				Text:             strings.TrimSpace(op.Text),
				Why:              strings.TrimSpace(op.Why),
				Tags:             op.Tags,
				Status:           memory.StatusActive,
				Explicit:         op.Explicit,
				Confidence:       &conf,
				EvidenceCount:    max(1, len(sessionIDs)),
				EvidenceBots:     initBots,
				EvidenceSessions: sessionIDs,
				EvidenceDates:    []string{todayStr},
				LastConfirmedAt:  nowISO,
				ValidFrom:        strings.TrimSpace(op.ValidFrom),
				ValidUntil:       strings.TrimSpace(op.ValidUntil),
				SourceSession:    initSourceSession,
				SourceAuthor:     memory.AuthorDream,
			})
			if err != nil {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("project ADD failed: %v", err))
				continue
			}
			activeFPs[fp] = true
			res.Added++
			diaryOps = append(diaryOps, fmt.Sprintf("- ADD `%s` (project:%s/%s): %s", saved.Item.ID, projectID, saved.Item.Kind, saved.Item.Title))
		case memory.DreamActionUpdate:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" {
				res.Skipped++
				continue
			}
			got, err := h.memory.Get(ctx, memory.GetOpts{ID: targetID, Scope: memory.ScopeProject, ProjectID: projectID})
			if err != nil || got == nil || got.Item == nil {
				res.Skipped++
				continue
			}
			if got.Item.Scope != memory.ScopeProject || got.Item.ProjectID != projectID {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked UPDATE %s: outside project %q", targetID, projectID))
				continue
			}
			if got.Item.Pin {
				res.Blocked++
				continue
			}
			titleChanged := strings.TrimSpace(op.Title) != ""
			textChanged := strings.TrimSpace(op.Text) != ""
			if titleChanged || textChanged {
				checkText := got.Item.Text
				if v := strings.TrimSpace(op.Text); v != "" {
					checkText = v
				}
				checkTitle := got.Item.Title
				if v := strings.TrimSpace(op.Title); v != "" {
					checkTitle = memory.DeriveTitle(v, checkText)
				}
				if h.memory.IsDismissed(ctx, memory.ScopeProject, projectID, checkTitle, checkText) {
					res.Blocked++
					res.Warnings = append(res.Warnings, fmt.Sprintf("blocked UPDATE %s: resulting item matches dismissed memory", targetID))
					continue
				}
			}
			patch := memory.PatchReq{}
			if v := strings.TrimSpace(op.Title); v != "" {
				patch.Title = &v
			}
			if v := strings.TrimSpace(op.Text); v != "" {
				patch.Text = &v
			}
			if v := strings.TrimSpace(op.Kind); v != "" {
				nk := memory.NormalizeKind(v)
				patch.Kind = &nk
			}
			if v := strings.TrimSpace(op.Why); v != "" {
				patch.Why = &v
			}
			if len(op.Tags) > 0 {
				nt := memory.NormalizeTags(op.Tags)
				patch.Tags = &nt
			}
			if op.Confidence > 0 {
				c := op.Confidence
				patch.Confidence = &c
			}
			if _, err := h.memory.Patch(ctx, targetID, patch); err != nil {
				res.Blocked++
				continue
			}
			res.Updated++
			res.TouchedItemIDs[targetID] = true
		case memory.DreamActionArchive:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" {
				res.Skipped++
				continue
			}
			got, err := h.memory.Get(ctx, memory.GetOpts{ID: targetID, Scope: memory.ScopeProject, ProjectID: projectID})
			if err != nil || got == nil || got.Item == nil {
				res.Skipped++
				continue
			}
			if got.Item.Scope != memory.ScopeProject || got.Item.ProjectID != projectID || got.Item.Pin {
				res.Blocked++
				continue
			}
			if _, err := h.memory.Forget(ctx, targetID, memory.ForgetOpts{Reason: op.Reason}); err != nil {
				res.Blocked++
				continue
			}
			res.Archived++
		case memory.DreamActionSupersede:
			targetID := strings.TrimSpace(op.ID)
			if targetID == "" || strings.TrimSpace(op.Text) == "" {
				res.Skipped++
				continue
			}
			got, err := h.memory.Get(ctx, memory.GetOpts{ID: targetID, Scope: memory.ScopeProject, ProjectID: projectID})
			if err != nil || got == nil || got.Item == nil {
				res.Skipped++
				continue
			}
			if got.Item.Scope != memory.ScopeProject || got.Item.ProjectID != projectID || got.Item.Pin {
				res.Blocked++
				continue
			}
			title := memory.DeriveTitle(firstNonEmpty(op.Title, got.Item.Title), op.Text)
			if h.memory.IsDismissed(ctx, memory.ScopeProject, projectID, title, op.Text) {
				res.Blocked++
				res.Warnings = append(res.Warnings, fmt.Sprintf("blocked SUPERSEDE %s: replacement matches dismissed memory", targetID))
				continue
			}
			conf := op.Confidence
			if conf <= 0 {
				conf = memory.DefaultConfidence
			}
			created, err := h.memory.Save(ctx, memory.SaveReq{
				Scope:            memory.ScopeProject,
				ProjectID:        projectID,
				Kind:             memory.NormalizeKind(firstNonEmpty(op.Kind, got.Item.Kind)),
				Title:            title,
				Text:             strings.TrimSpace(op.Text),
				Why:              strings.TrimSpace(op.Why),
				Tags:             op.Tags,
				Status:           memory.StatusActive,
				Explicit:         op.Explicit,
				Confidence:       &conf,
				EvidenceCount:    max(1, len(sessionIDs)),
				EvidenceBots:     initBots,
				EvidenceSessions: sessionIDs,
				EvidenceDates:    []string{todayStr},
				LastConfirmedAt:  nowISO,
				ValidFrom:        nowISO,
				SourceSession:    initSourceSession,
				SourceAuthor:     memory.AuthorDream,
			})
			if err != nil {
				res.Blocked++
				continue
			}
			supStatus, supBy, validUntil := memory.StatusSuperseded, created.Item.ID, nowISO
			_, _ = h.memory.Patch(ctx, targetID, memory.PatchReq{Status: &supStatus, SupersededBy: &supBy, ValidUntil: &validUntil})
			res.Superseded++
			res.TouchedItemIDs[targetID] = true
			diaryOps = append(diaryOps, fmt.Sprintf("- SUPERSEDE `%s` -> `%s`: %s", targetID, created.Item.ID, created.Item.Title))
		}
	}
	if idxDoc, idxErr := h.memory.RebuildIndexFor(ctx, memory.ScopeProject, "", projectID); idxErr == nil && idxDoc != nil {
		res.IndexPath, res.IndexLines = idxDoc.Path, idxDoc.Lines
	} else if idxErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("rebuild project index failed: %v", idxErr))
	}
	if diaryPath, dErr := h.memory.AppendDreamDiaryFor(ctx, memory.ScopeProject, "", projectID, plan.Summary, diaryOps, res, now); dErr == nil {
		res.DiaryPath = diaryPath
	}
	return res, nil
}

// projectEligibleForGlobalDream enforces fail-closed project ACL isolation for
// ScopeGlobal consolidation without letting a specialized public bot starve
// unrelated projects.
func projectEligibleForGlobalDream(bots []config.BotConfig, projID string) bool {
	projID = strings.TrimSpace(projID)
	if projID == "" {
		return false
	}
	var privateExplicit, publicExplicit, publicCanAccess bool
	for _, b := range bots {
		if b.PrivateSessions {
			for _, allowed := range b.AllowedProjects {
				if strings.TrimSpace(allowed) == projID {
					privateExplicit = true
					break
				}
			}
			continue
		}
		if b.CanAccessProject(projID) {
			publicCanAccess = true
		}
		for _, allowed := range b.AllowedProjects {
			if strings.TrimSpace(allowed) == projID {
				publicExplicit = true
				break
			}
		}
	}
	if !publicCanAccess {
		return false
	}
	if privateExplicit && !publicExplicit {
		return false
	}
	return true
}

func (h *Hub) runGlobalDream(ctx context.Context, bots []config.BotConfig, bgConfigured, force, anyPublicBotRan bool) DreamRunResult {
	res := DreamRunResult{Scope: memory.ScopeGlobal}
	const globalDreamKey = "_global"
	h.dreamMu.Lock()
	if h.dreamActive[globalDreamKey] {
		h.dreamMu.Unlock()
		res.Skipped, res.Reason = true, "global dream already running"
		return res
	}
	h.dreamActive[globalDreamKey] = true
	h.dreamMu.Unlock()
	h.notifyDrainState()
	defer func() {
		h.dreamMu.Lock()
		delete(h.dreamActive, globalDreamKey)
		h.dreamMu.Unlock()
		h.notifyDrainState()
	}()
	globalConflicts, _ := h.memory.ListCoreMemoryConflicts(memory.ScopeGlobal, "", "")
	if !force && !anyPublicBotRan && len(globalConflicts) == 0 {
		res.Skipped, res.Reason = true, "no new public bot dream activity"
		return res
	}
	var privateBots []string
	var carrierBot *config.BotConfig
	for i := range bots {
		if bots[i].PrivateSessions {
			privateBots = append(privateBots, bots[i].ID)
			continue
		}
		if carrierBot == nil {
			carrierBot = &bots[i]
		}
	}
	if !bgConfigured && carrierBot == nil {
		res.Skipped, res.Reason = true, "no public bot or background model available for global dream"
		return res
	}
	var globalExisting []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		globalExisting = list.Items
	}
	var globalCandidates []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusCandidate, Limit: 50}); err == nil && list != nil {
		globalCandidates = h.memory.FilterGlobalCandidatesForBotDream(ctx, list.Items, "")
	}
	var crossBotItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, Status: memory.StatusActive, ExcludedBotIDs: privateBots, Limit: 100}); err == nil && list != nil {
		crossBotItems = list.Items
	}
	var crossProjectLessons []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		for _, it := range list.Items {
			if !projectEligibleForGlobalDream(bots, it.ProjectID) {
				continue
			}
			if memory.IsHighPriorityLessonOrRule(it.Kind, it.Tags) {
				crossProjectLessons = append(crossProjectLessons, it)
				if len(crossProjectLessons) >= 40 {
					break
				}
			}
		}
	}
	if len(crossBotItems) == 0 && len(globalCandidates) == 0 && len(crossProjectLessons) == 0 && len(globalConflicts) == 0 {
		res.Skipped, res.Reason = true, "no cross-bot memories, project lessons, or global candidates to consolidate"
		return res
	}
	sharedUserMD := h.readSharedUserMDForDream()
	dismissed := h.collectGlobalDismissedHints()
	prompt := memory.BuildDreamPrompt(memory.DreamPromptInput{
		Scope:               memory.ScopeGlobal,
		ExistingItems:       globalExisting,
		CandidateItems:      globalCandidates,
		CrossBotMemories:    crossBotItems,
		CrossProjectLessons: crossProjectLessons,
		MemoryConflicts:     memory.ToDreamMemoryConflicts(globalConflicts),
		SharedUserMD:        sharedUserMD,
		DismissedHints:      dismissed,
		MaxIndexLines:       memory.GlobalIndexMaxLines,
	})
	var outputText string
	if bgConfigured {
		bgRes, err := h.RunBackgroundTask(ctx, BackgroundRunOptions{Kind: BgTaskMemoryDream, Prompt: prompt, TimeoutSec: 180})
		if err != nil {
			res.Error = err.Error()
			return res
		}
		zzIf(bgRes != nil, func() { outputText = bgRes.Text })
	} else {
		turnRes, err := h.RunIsolated(ctx, carrierBot.ID, prompt, IsolatedOptions{Source: "memory_dream", PermissionMode: config.PermissionModePlan, TimeoutSec: 180, TextOnly: true})
		if err != nil {
			res.Error = err.Error()
			return res
		}
		zzIf(turnRes != nil, func() { outputText = turnRes.Text })
	}
	plan, err := memory.ParseDreamPlan(outputText)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	now := time.Now().UTC()
	deferGlobalIndex := h.hasAnyWarmBotSession()
	applied, err := h.memory.ApplyDreamPlanWithContext(ctx, memory.ScopeGlobal, "", plan, now, memory.DreamApplyContext{
		DeferIndexRewrite:       deferGlobalIndex,
		DeferGlobalIndexRewrite: deferGlobalIndex,
	})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if len(globalConflicts) > 0 {
		var touched map[string]bool
		if applied != nil {
			touched = applied.TouchedItemIDs
		}
		if absorbed, fallbackMerged, _ := h.memory.AbsorbCoreMemoryConflicts(ctx, globalConflicts, touched); absorbed > 0 {
			if applied != nil {
				applied.ConflictsAbsorbed += absorbed
				applied.Updated += fallbackMerged
			}
			if fallbackMerged > 0 && !deferGlobalIndex {
				if idxDoc, idxErr := h.memory.RebuildIndex(ctx, memory.ScopeGlobal, ""); idxErr == nil && idxDoc != nil && applied != nil {
					applied.IndexPath, applied.IndexLines = idxDoc.Path, idxDoc.Lines
				}
			}
		}
	}
	if applied != nil && applied.IndexDeferred {
		h.logCacheDiag("info", "memory_dream_index_deferred", map[string]string{
			"scope": memory.ScopeGlobal,
		})
	}
	cur := h.memory.GetDreamCursor(memory.ScopeGlobal, "")
	cur.LastRunAt = now.Format(time.RFC3339)
	cur.RunCount++
	if err := h.memory.SetDreamCursor(memory.ScopeGlobal, "", cur); err != nil {
		h.logCacheDiag("error", "memory_dream_cursor_error", map[string]string{
			"scope":  memory.ScopeGlobal,
			"reason": "cursor_persist_failed",
		})
	}
	res.Summary, res.DiaryPath, res.IndexPath, res.IndexLines, res.Applied = plan.Summary, applied.DiaryPath, applied.IndexPath, applied.IndexLines, applied
	return res
}

func (h *Hub) readSharedUserMDForDream() string {
	txt := strings.TrimSpace(h.SharedUserMD())
	if txt == "" && h.memory != nil {
		p := filepath.Join(h.memory.WorkspacesDir(), "_shared", "USER.md")
		if info, err := os.Lstat(p); err == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			if raw, rerr := os.ReadFile(p); rerr == nil {
				txt = strings.TrimSpace(string(raw))
			}
		}
	}
	return truncateRunes(txt, dreamMaxUserMDRunes)
}

func (h *Hub) readBotAgentsMDForDream(bot config.BotConfig) string {
	ws := strings.TrimSpace(bot.Workspace)
	if ws == "" && h.memory != nil {
		ws = filepath.Join(h.memory.WorkspacesDir(), bot.ID)
	}
	if ws == "" {
		return ""
	}
	p := filepath.Join(ws, "AGENTS.md")
	info, err := os.Lstat(p)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(string(raw)), dreamMaxAgentsMDRunes)
}

func collectBotRoutineSummaries(bot config.BotConfig) []string {
	if len(bot.Schedules) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(bot.Schedules), dreamMaxRoutineSummaries))
	for _, sc := range bot.Schedules {
		if len(out) >= dreamMaxRoutineSummaries {
			break
		}
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			name = strings.TrimSpace(sc.ID)
		}
		prompt := strings.Join(strings.Fields(strings.TrimSpace(sc.Prompt)), " ")
		if name == "" && prompt == "" {
			continue
		}
		if prompt != "" {
			prompt = truncateRunes(prompt, dreamRoutinePromptRunes)
		}
		if name != "" && prompt != "" {
			out = append(out, name+": "+prompt)
		} else if name != "" {
			out = append(out, name)
		} else {
			out = append(out, prompt)
		}
	}
	return out
}

func (h *Hub) collectGlobalDismissedHints() []string {
	if h.store == nil || h.store.DB() == nil {
		return nil
	}
	rows, err := h.store.DB().Query(
		`
		SELECT summary
		FROM memory_dismissed
		WHERE scope = 'global'
		ORDER BY dismissed_at DESC
		LIMIT 50
	`,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var hints []string
	for rows.Next() {
		var s string
		zzIf(rows.Scan(&s) == nil && strings.TrimSpace(s) != "", func() { hints = append(hints, strings.TrimSpace(s)) })
	}
	if err := rows.Err(); err != nil {
		h.logCacheDiag("error", "memory_dream_error", map[string]string{
			"scope":  memory.ScopeGlobal,
			"reason": "dismissed_rows_err",
		})
	}
	return hints
}

func (h *Hub) collectProjectDismissedHints(projectID string) []string {
	projectID = strings.TrimSpace(projectID)
	if h.store == nil || h.store.DB() == nil || projectID == "" {
		return nil
	}
	rows, err := h.store.DB().Query(
		`
		SELECT summary
		FROM memory_dismissed
		WHERE scope = 'project' AND bot_id = ?
		ORDER BY dismissed_at DESC
		LIMIT 50
	`,
		projectID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var hints []string
	for rows.Next() {
		var s string
		zzIf(rows.Scan(&s) == nil && strings.TrimSpace(s) != "", func() { hints = append(hints, strings.TrimSpace(s)) })
	}
	if err := rows.Err(); err != nil {
		h.logCacheDiag("error", "memory_dream_project_error", map[string]string{
			"project": projectID,
			"reason":  "dismissed_rows_err",
		})
	}
	return hints
}

// isBotSessionWarmForMemoryIndex returns true when the bot has an active/busy lane
// or an active session whose KV cache is likely still warm within its TTL window.
func (h *Hub) isBotSessionWarmForMemoryIndex(bot config.BotConfig) bool {
	if h == nil || strings.TrimSpace(bot.ID) == "" {
		return false
	}
	h.lanesMu.RLock()
	lane := h.lanes[bot.ID]
	var sc *config.SessionContextConfig
	if lane != nil {
		sc = lane.bot.EffectiveSessionContext(h.cfg)
	} else {
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if lane != nil && (lane.busy.Load() || lane.compacting.Load() || lane.queued.Load() > 0 || lane.queuedUser.Load() > 0) {
		return true
	}
	if h.store == nil {
		return false
	}
	sess, ok := h.store.Get(bot.ID)
	if !ok || sess.Status != "active" || sess.TurnCount <= 0 {
		return false
	}
	lastTouchStr := strings.TrimSpace(sess.LastCacheTouchAt)
	sessionTTL := sess.LastCacheTTLSec
	if lastTouchStr == "" || sessionTTL <= 0 {
		if b, hasB, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness); err == nil && hasB {
			if lastTouchStr == "" {
				lastTouchStr = strings.TrimSpace(b.LastCacheTouchAt)
			}
			if sessionTTL <= 0 {
				sessionTTL = b.LastCacheTTLSec
			}
		}
	}
	if lastTouchStr == "" {
		return false
	}
	lastTouch, ok := parseTimestamp(lastTouchStr)
	if !ok {
		return false
	}
	idleSec := int(h.now().Sub(lastTouch).Seconds())
	if idleSec < 0 {
		return true
	}
	target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
	resolved := h.resolveTTLForIdleGate(bot, sc, sess, target, sessionTTL)
	ttlSec := resolved.TTLSec
	if ttlSec <= 0 {
		ttlSec = sc.EffectiveFallbackTTLSec()
	}
	if ttlSec <= 0 {
		ttlSec = 300
	}
	return idleSec < ttlSec
}

func (h *Hub) hasAnyWarmBotSession() bool {
	if h == nil {
		return false
	}
	for _, b := range h.Bots() {
		if h.isBotSessionWarmForMemoryIndex(b) {
			return true
		}
	}
	return false
}
func sanitizePrivateBotDreamPlan(plan *memory.DreamPlan, botID string) {
	if plan == nil {
		return
	}
	for i := range plan.Operations {
		op := &plan.Operations[i]
		scope := strings.TrimSpace(op.Scope)
		zzIf(strings.EqualFold(scope, memory.ScopeGlobal) || strings.EqualFold(scope, memory.ScopeProject) || (strings.TrimSpace(op.BotID) != "" && strings.TrimSpace(op.BotID) != botID), func() { op.Scope, op.BotID = memory.ScopeBot, botID })
	}
}
func (h *Hub) collectDreamMessages(botID string, sinceRowID int64) (excerpts []string, maxRowID int64, lastSessionID string, sessionIDs []string, count int) {
	if h.store == nil || h.store.DB() == nil {
		return nil, sinceRowID, "", nil, 0
	}
	rows, err := h.store.DB().Query(
		`
		SELECT id, session_id, role, text, created_at
		FROM messages
		WHERE bot_id = ? AND id > ? AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
		  AND NOT (
		    messages.role = 'agent_reply'
		    AND messages.session_id != ''
		    AND messages.turn > 0
		    AND EXISTS (
		      SELECT 1 FROM messages m2
		      WHERE m2.bot_id = messages.bot_id
		        AND m2.session_id = messages.session_id
		        AND m2.turn = messages.turn
		        AND m2.role = 'assistant'
		        AND TRIM(m2.text) != ''
		    )
		  )
		ORDER BY id ASC
		LIMIT 200
	`,
		botID, sinceRowID,
	)
	if err != nil {
		return nil, sinceRowID, "", nil, 0
	}
	defer rows.Close()
	maxRowID = sinceRowID
	seenSessions := make(map[string]bool)
	var lines []string
	for rows.Next() {
		var rowID int64
		var sessID, role, text, createdAt string
		if rows.Scan(&rowID, &sessID, &role, &text, &createdAt) != nil {
			continue
		}
		zzIf(rowID > maxRowID, func() { maxRowID = rowID })
		if sessID != "" {
			if lastSessionID = sessID; !seenSessions[sessID] {
				seenSessions[sessID], sessionIDs = true, append(sessionIDs, sessID)
			}
		}
		count++
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("[%s] %s: %s", createdAt, role, truncateRunes(trimmed, 400)))
	}
	if err := rows.Err(); err != nil {
		h.logCacheDiag("error", "memory_dream_error", map[string]string{
			"bot":    botID,
			"reason": "messages_rows_err",
		})
	}
	zzIf(len(lines) > 0, func() { excerpts = append(excerpts, strings.Join(lines, "\n")) })
	return excerpts, maxRowID, lastSessionID, sessionIDs, count
}

const (
	dreamMaxCompactionBlocks    = 20
	dreamCompactionTopicRunes   = 160
	dreamCompactionSummaryRunes = 600
	dreamCompactionMaxKeyFiles  = 8
	dreamCompactionMaxOpenTasks = 6
)

func (h *Hub) collectDreamCompactionBlocks(botID, sinceUTC string) (blocks []memory.DreamCompactionBlock, latestCreatedAt string, sessionIDs []string) {
	if h.store == nil {
		return nil, "", nil
	}
	rawBlocks, err := h.store.ListCompactionBlocksSince(botID, sinceUTC, dreamMaxCompactionBlocks)
	if err != nil || len(rawBlocks) == 0 {
		return nil, "", nil
	}
	latestCreatedAt = ""
	seenSessions := make(map[string]bool)
	blocks = make([]memory.DreamCompactionBlock, 0, len(rawBlocks))
	for _, blk := range rawBlocks {
		if blk.CreatedAt > latestCreatedAt {
			latestCreatedAt = blk.CreatedAt
		}
		if sid := strings.TrimSpace(blk.SessionID); sid != "" && !seenSessions[sid] {
			seenSessions[sid] = true
			sessionIDs = append(sessionIDs, sid)
		}
		var keyFiles []string
		for _, f := range blk.KeyFiles {
			if len(keyFiles) >= dreamCompactionMaxKeyFiles {
				break
			}
			if trimmed := strings.TrimSpace(f); trimmed != "" {
				keyFiles = append(keyFiles, truncateRunes(trimmed, 120))
			}
		}
		var openTasks []string
		for _, t := range blk.OpenTasks {
			if len(openTasks) >= dreamCompactionMaxOpenTasks {
				break
			}
			if trimmed := strings.TrimSpace(t); trimmed != "" {
				openTasks = append(openTasks, truncateRunes(trimmed, 160))
			}
		}
		blocks = append(blocks, memory.DreamCompactionBlock{
			ID:        strings.TrimSpace(blk.ID),
			SessionID: strings.TrimSpace(blk.SessionID),
			Tier:      blk.Tier,
			Topic:     truncateRunes(strings.TrimSpace(blk.Topic), dreamCompactionTopicRunes),
			Summary:   truncateRunes(strings.TrimSpace(blk.Summary), dreamCompactionSummaryRunes),
			KeyFiles:  keyFiles,
			OpenTasks: openTasks,
			CreatedAt: blk.CreatedAt,
		})
	}
	return blocks, latestCreatedAt, sessionIDs
}
func readDailyLogWithinMemoryJail(botMemRoot, dailyDir, name string) ([]byte, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, os.ErrPermission
	}
	memInfo, err := os.Lstat(botMemRoot)
	if err != nil || memInfo.Mode()&os.ModeSymlink != 0 || !memInfo.IsDir() {
		return nil, os.ErrPermission
	}
	realMemRoot, err := filepath.EvalSymlinks(botMemRoot)
	if err != nil {
		return nil, err
	}
	dailyInfo, err := os.Lstat(dailyDir)
	if err != nil || dailyInfo.Mode()&os.ModeSymlink != 0 || !dailyInfo.IsDir() {
		return nil, os.ErrPermission
	}
	realDaily, err := filepath.EvalSymlinks(dailyDir)
	if err != nil {
		return nil, err
	}
	if rel, rerr := filepath.Rel(realMemRoot, realDaily); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, os.ErrPermission
	}
	cand := filepath.Join(realDaily, name)
	fi, err := os.Lstat(cand)
	if err != nil || fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return nil, os.ErrPermission
	}
	realPath, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return nil, err
	}
	if rel, rerr := filepath.Rel(realMemRoot, realPath); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, os.ErrPermission
	}
	return os.ReadFile(realPath)
}
func (h *Hub) collectRecentDailyLogs(botID, sinceDate string) (logs []string, latestDate string) {
	if h.memory == nil {
		return nil, sinceDate
	}
	botMemRoot := filepath.Join(h.memory.WorkspacesDir(), botID, "memory")
	dir := filepath.Join(botMemRoot, "daily")
	if info, err := os.Lstat(dir); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, sinceDate
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, sinceDate
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(strings.ToLower(ent.Name()), ".md") {
			continue
		}
		names = append(names, ent.Name())
	}
	sort.Strings(names)
	zzIf(len(names) > 7, func() { names = names[len(names)-7:] })
	latestDate = sinceDate
	for _, name := range names {
		d := strings.TrimSuffix(name, filepath.Ext(name))
		if sinceDate != "" && d < sinceDate {
			continue
		}
		raw, err := readDailyLogWithinMemoryJail(botMemRoot, dir, name)
		if err != nil || strings.TrimSpace(string(raw)) == "" {
			continue
		}
		logs = append(logs, truncateRunes(strings.TrimSpace(string(raw)), 2000))
		zzIf(d > latestDate, func() { latestDate = d })
	}
	return logs, latestDate
}
func (h *Hub) collectDismissedHints(botID string) []string {
	if h.store == nil || h.store.DB() == nil {
		return nil
	}
	rows, err := h.store.DB().Query(
		`
		SELECT summary
		FROM memory_dismissed
		WHERE (scope = 'bot' AND bot_id = ?) OR scope = 'global'
		ORDER BY dismissed_at DESC
		LIMIT 50
	`,
		botID,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var hints []string
	for rows.Next() {
		var s string
		zzIf(rows.Scan(&s) == nil && strings.TrimSpace(s) != "", func() { hints = append(hints, strings.TrimSpace(s)) })
	}
	if err := rows.Err(); err != nil {
		h.logCacheDiag("error", "memory_dream_error", map[string]string{
			"bot":    botID,
			"reason": "dismissed_rows_err",
		})
	}
	return hints
}
func (h *Hub) triggerSessionFlushAsync(botID, sessionID, reason string) {
	if h.memory == nil || h.store == nil || !h.memoryDreamEnabled() || !h.BackgroundModelConfigured() {
		return
	}
	h.closeMu.Lock()
	if h.closed || h.bgCtx == nil {
		h.closeMu.Unlock()
		return
	}
	h.bgWG.Add(1)
	bgCtx := h.bgCtx
	h.closeMu.Unlock()
	go func() {
		defer h.bgWG.Done()
		ctx, cancel := context.WithTimeout(bgCtx, 60*time.Second)
		defer cancel()
		recalled, err := h.store.RecallSession(state.RecallOptions{SessionID: sessionID, BotID: botID, Tail: 24, MaxChars: 1000})
		if err != nil || recalled == nil || len(recalled.Messages) == 0 {
			return
		}
		var lines []string
		for _, m := range recalled.Messages {
			if m.Role == "system" {
				continue
			}
			txt := strings.TrimSpace(m.Text)
			if txt == "" {
				continue
			}
			lines = append(lines, fmt.Sprintf("%s: %s", m.Role, truncateRunes(txt, 500)))
		}
		if len(lines) == 0 || !h.BackgroundModelConfigured() {
			return
		}
		prompt := memory.BuildFlushPrompt(botID, reason, strings.Join(lines, "\n"))
		bgRes, err := h.RunBackgroundTask(ctx, BackgroundRunOptions{Kind: BgTaskSessionFlush, BotID: botID, Prompt: prompt, TimeoutSec: 60})
		if err != nil || bgRes == nil {
			zzIf(err != nil && ctx.Err() == nil, func() { log.Printf("[memory] session flush for %s (%s) failed: %v", botID, reason, err) })
			return
		}
		if _, err := h.memory.ApplyFlushNote(ctx, memory.ScopeBot, botID, bgRes.Text, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("[memory] apply flush note for %s (%s) failed: %v", botID, reason, err)
		}
	}()
}
