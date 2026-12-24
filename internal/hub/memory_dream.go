package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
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
	BotID      string                   `json:"botId"`
	Skipped    bool                     `json:"skipped,omitempty"`
	Reason     string                   `json:"reason,omitempty"`
	Summary    string                   `json:"summary,omitempty"`
	DiaryPath  string                   `json:"diaryPath,omitempty"`
	IndexPath  string                   `json:"indexPath,omitempty"`
	IndexLines int                      `json:"indexLines,omitempty"`
	Applied    *memory.DreamApplyResult `json:"applied,omitempty"`
	Error      string                   `json:"error,omitempty"`
}

func (h *Hub) RunMemoryDream(ctx context.Context, botID string, force bool) ([]DreamRunResult, error) {
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	if h.memory == nil {
		return nil, errors.New("memory store unavailable")
	}
	botID = strings.TrimSpace(botID)
	var targets []config.BotConfig
	if botID != "" {
		b, ok := h.GetBot(botID)
		if !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		targets = []config.BotConfig{b}
	} else {
		targets = h.Bots()
	}
	h.lanesMu.RLock()
	memCfg, bgConfigured := h.cfg.Memory, h.resolveBackgroundTargetLocked(nil).configured
	h.lanesMu.RUnlock()
	minNew, results := memCfg.EffectiveDreamMinNewMessages(), make([]DreamRunResult, 0, len(targets))
	for _, bot := range targets {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		results = append(results, h.runDreamForBot(ctx, bot, bgConfigured, minNew, force))
	}
	return results, nil
}
func (h *Hub) runDreamForBot(ctx context.Context, bot config.BotConfig, bgConfigured bool, minNew int, force bool) DreamRunResult {
	res := DreamRunResult{BotID: bot.ID}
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
	if !force && msgCount < minNew && len(compactionBlocks) == 0 {
		res.Skipped, res.Reason = true, fmt.Sprintf("only %d new messages (min %d) and no new compaction blocks", msgCount, minNew)
		return res
	}
	if len(blockSessionIDs) > 0 {
		sessionIDs = append(sessionIDs, blockSessionIDs...)
	}
	var existingItems []memory.Item
	if list, err := h.memory.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: bot.ID, Status: memory.StatusActive, Limit: 100}); err == nil && list != nil {
		existingItems = list.Items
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
	dismissed := h.collectDismissedHints(bot.ID)
	prompt := memory.BuildDreamPrompt(memory.DreamPromptInput{Scope: memory.ScopeBot, BotID: bot.ID, ExistingItems: existingItems, CandidateItems: candidateItems, DailyLogs: dailyLogs, SessionExcerpts: excerpts, CompactionBlocks: compactionBlocks, DismissedHints: dismissed, MaxIndexLines: memory.BotIndexMaxLines})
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
	applied, err := h.memory.ApplyDreamPlanWithContext(ctx, memory.ScopeBot, bot.ID, plan, now, memory.DreamApplyContext{
		SourceBotID:             bot.ID,
		SessionIDs:              sessionIDs,
		PrivateSessions:         bot.PrivateSessions,
		DeferIndexRewrite:       deferBotIndex,
		DeferGlobalIndexRewrite: deferGlobalIndex,
	})
	if err != nil {
		res.Error = err.Error()
		return res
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
	zzIf(latestCompactionAt != "" && latestCompactionAt > nextCur.LastCompactionBlockAt, func() { nextCur.LastCompactionBlockAt = latestCompactionAt })
	nextCur.RunCount++
	_ = h.memory.SetDreamCursor(memory.ScopeBot, bot.ID, nextCur)
	res.Summary, res.DiaryPath, res.IndexPath, res.IndexLines, res.Applied = plan.Summary, applied.DiaryPath, applied.IndexPath, applied.IndexLines, applied
	return res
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
		zzIf(strings.EqualFold(strings.TrimSpace(op.Scope), memory.ScopeGlobal) || (strings.TrimSpace(op.BotID) != "" && strings.TrimSpace(op.BotID) != botID), func() { op.Scope, op.BotID = memory.ScopeBot, botID })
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
		return nil, sinceUTC, nil
	}
	rawBlocks, err := h.store.ListCompactionBlocksSince(botID, sinceUTC, dreamMaxCompactionBlocks)
	if err != nil || len(rawBlocks) == 0 {
		return nil, sinceUTC, nil
	}
	latestCreatedAt = sinceUTC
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
