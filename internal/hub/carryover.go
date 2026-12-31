package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	pebbleCarryoverOpenTag   = "<pebble_unclosed_carryover>"
	pebbleCarryoverCloseTag  = "</pebble_unclosed_carryover>"
	carryoverGatherTimeout   = 1500 * time.Millisecond
	maxCarryoverSummaryRunes = 1600
	maxCarryoverTasks        = 6
	maxCarryoverWorktrees    = 6
	maxCarryoverBranches     = 6
	maxCarryoverRipples      = 4
	maxCarryoverBacklogItems = 4
	maxCarryoverLocalRepos   = 4
)

var carryoverNonTerminalTaskStatuses = []string{
	state.TaskStatusQueued,
	state.TaskStatusRunning,
	state.TaskStatusWaiting,
	state.TaskStatusPausedQuota,
	state.TaskStatusWaitingApproval,
	state.TaskStatusWaitingQuestion,
	state.TaskStatusWaitingSecret,
	state.TaskStatusWaitingTakeover,
	state.TaskStatusWaitingConfirm,
}

var carryoverBacklogTags = map[string]bool{
	"backlog":       true,
	"delivery":      true,
	"handoff":       true,
	"prism-handoff": true,
	"todo":          true,
	"pending":       true,
	"unclosed":      true,
	"in-progress":   true,
	"batch-plan":    true,
	"milestone":     true,
	"guardrail":     true,
	"unmerged":      true,
}

func stripCarryoverBlock(note string) string {
	s := strings.TrimSpace(note)
	if s == "" {
		return ""
	}
	for {
		start := strings.Index(s, pebbleCarryoverOpenTag)
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], pebbleCarryoverCloseTag)
		if end < 0 {
			s = strings.TrimSpace(s[:start])
			break
		}
		after := start + end + len(pebbleCarryoverCloseTag)
		left := strings.TrimRight(s[:start], " \t\r\n")
		right := strings.TrimLeft(s[after:], " \t\r\n")
		switch {
		case left == "":
			s = right
		case right == "":
			s = left
		default:
			s = left + "\n\n" + right
		}
	}
	return strings.TrimSpace(s)
}

func appendCarryoverToHandoffNote(note, carryover string) string {
	base := stripCarryoverBlock(note)
	carryover = strings.TrimSpace(carryover)
	if carryover == "" {
		return base
	}
	tagged := pebbleCarryoverOpenTag + "\n" + carryover + "\n" + pebbleCarryoverCloseTag
	if base == "" {
		return tagged
	}
	return base + "\n\n" + tagged
}

func (h *Hub) buildUnclosedDeliverablesCarryover(ctx context.Context, bot config.BotConfig) string {
	if h == nil || strings.TrimSpace(bot.ID) == "" {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	gCtx, cancel := context.WithTimeout(ctx, carryoverGatherTimeout)
	defer cancel()

	pendingTasks, extraTasks, activeTaskIDs, seenBranches := h.collectCarryoverPendingTasks(bot.ID)
	repoCache := newCarryoverRepoCache()
	unlandedWorktrees, extraWorktrees := h.collectCarryoverUnlandedWorktreesCached(gCtx, bot.ID, activeTaskIDs, seenBranches, repoCache)
	unmergedBranches, extraBranches := h.collectCarryoverUnmergedBranchesCached(gCtx, bot, seenBranches, repoCache)
	activeRipples, extraRipples := h.collectCarryoverActiveRipples(bot.ID)
	backlogItems, extraBacklog := h.collectCarryoverBacklogItems(gCtx, bot)

	if len(pendingTasks) == 0 && len(unlandedWorktrees) == 0 && len(unmergedBranches) == 0 && len(activeRipples) == 0 && len(backlogItems) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("[Unclosed deliverables carryover — auto-gathered on session compaction/rotation]")
	writeSection := func(header string, items []string, extra int, overflowHint string) {
		if len(items) == 0 {
			return
		}
		b.WriteString("\n")
		b.WriteString(header)
		b.WriteString(":")
		for _, item := range items {
			b.WriteString("\n- ")
			b.WriteString(item)
		}
		if extra > 0 {
			fmt.Fprintf(&b, "\n- ... (+%d more; %s)", extra, overflowHint)
		}
	}
	writeSection("Pending sub-tasks", pendingTasks, extraTasks, "inspect with task_status")
	writeSection("Unlanded worktrees / task branches", unlandedWorktrees, extraWorktrees, "inspect with pebble worktree list / task_diff")
	writeSection("Unmerged local branches / uncommitted workspace changes", unmergedBranches, extraBranches, "inspect with git branch --no-merged / git status")
	writeSection("Active ripples", activeRipples, extraRipples, "inspect with ripple_status")
	writeSection("Active delivery/backlog items", backlogItems, extraBacklog, "inspect with recall_memory")
	b.WriteString("\n[Verify and close unlanded work with task_status, task_diff, task_land, ripple_status, pebble worktree list, or recall_memory.]")

	out := b.String()
	if utf8.RuneCountInString(out) > maxCarryoverSummaryRunes {
		out = truncateRunes(out, maxCarryoverSummaryRunes) + "\n[Carryover truncated; inspect with task_status, pebble worktree list, ripple_status, or recall_memory.]"
	}
	return out
}

func carryoverCleanLabel(s string, maxRunes int) string {
	return firstLineSummary(sanitizeCompactTagInjection(strings.TrimSpace(s)), maxRunes)
}

func (h *Hub) collectCarryoverPendingTasks(botID string) (items []string, extra int, activeIDs map[string]bool, seenBranches map[string]bool) {
	activeIDs = make(map[string]bool)
	seenBranches = make(map[string]bool)
	if h == nil || h.store == nil {
		return nil, 0, activeIDs, seenBranches
	}
	tasks, err := h.store.ListBotTasks(botID, state.TaskListFilter{Statuses: carryoverNonTerminalTaskStatuses, Limit: 32})
	if err != nil || len(tasks) == 0 {
		return nil, 0, activeIDs, seenBranches
	}
	for _, t := range tasks {
		if t.Kind == state.TaskKindRoutine || strings.TrimSpace(t.ReplyToBotID) != "" {
			continue
		}
		activeIDs[t.ID] = true
		if br := strings.TrimSpace(t.WorktreeBranch); br != "" {
			seenBranches[br] = true
		}
		if len(items) >= maxCarryoverTasks {
			extra++
			continue
		}
		label := carryoverCleanLabel(cmp.Or(t.Title, t.Prompt, t.ID), 72)
		var meta []string
		if br := carryoverCleanLabel(t.WorktreeBranch, 48); br != "" {
			meta = append(meta, "branch="+br)
		}
		if dev := strings.TrimSpace(t.DeviceID); dev != "" && !strings.EqualFold(dev, "local") {
			meta = append(meta, "device="+carryoverCleanLabel(dev, 32))
		}
		line := fmt.Sprintf("%s [%s] %s", t.ID, t.Status, label)
		if len(meta) > 0 {
			line += " (" + strings.Join(meta, ", ") + ")"
		}
		items = append(items, line)
	}
	return items, extra, activeIDs, seenBranches
}

func resolveRepoMainBranchRef(ctx context.Context, repoRoot string) (ref, label string, ok bool) {
	if _, err := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "refs/heads/main"); err == nil {
		return "refs/heads/main", "main", true
	}
	if _, err := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "refs/heads/master"); err == nil {
		return "refs/heads/master", "master", true
	}
	if _, err := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); err != nil {
		return "", "", false
	}
	cur, err := runGit(ctx, repoRoot, nil, "symbolic-ref", "--short", "HEAD")
	if err != nil || strings.TrimSpace(cur) == "" {
		return "HEAD", "HEAD", true
	}
	return "HEAD", strings.TrimSpace(cur), true
}

func isGitBranchMergedIntoRef(ctx context.Context, repoRoot, branch, targetRef string) bool {
	if repoRoot == "" || branch == "" || targetRef == "" {
		return false
	}
	_, err := runGit(ctx, repoRoot, nil, "merge-base", "--is-ancestor", "refs/heads/"+branch, targetRef)
	return err == nil
}

type carryoverBranchRef struct {
	ref   string
	label string
	ok    bool
}

type carryoverRepoCache struct {
	mainRepoRoot map[string]struct {
		root string
		ok   bool
	}
	mainBranch map[string]carryoverBranchRef
}

func newCarryoverRepoCache() *carryoverRepoCache {
	return &carryoverRepoCache{
		mainRepoRoot: make(map[string]struct {
			root string
			ok   bool
		}),
		mainBranch: make(map[string]carryoverBranchRef),
	}
}

func (c *carryoverRepoCache) resolveMainRepoRoot(ctx context.Context, dir string) (string, bool) {
	key := strings.TrimSpace(dir)
	if key == "" {
		return "", false
	}
	if c != nil {
		if cached, ok := c.mainRepoRoot[key]; ok {
			return cached.root, cached.ok
		}
	}
	root, ok := gitMainRepoRoot(ctx, key)
	if c != nil && ctx.Err() == nil {
		c.mainRepoRoot[key] = struct {
			root string
			ok   bool
		}{root: root, ok: ok}
	}
	return root, ok
}

func (c *carryoverRepoCache) resolveMainBranchRef(ctx context.Context, repoRoot string) (ref, label string, ok bool) {
	key := strings.TrimSpace(repoRoot)
	if key == "" {
		return "", "", false
	}
	if c != nil {
		if cached, found := c.mainBranch[key]; found {
			return cached.ref, cached.label, cached.ok
		}
	}
	ref, label, ok = resolveRepoMainBranchRef(ctx, key)
	if c != nil && ctx.Err() == nil {
		c.mainBranch[key] = carryoverBranchRef{ref: ref, label: label, ok: ok}
	}
	return ref, label, ok
}

func (h *Hub) collectCarryoverUnlandedWorktrees(ctx context.Context, botID string, activeTaskIDs, seenBranches map[string]bool) ([]string, int) {
	return h.collectCarryoverUnlandedWorktreesCached(ctx, botID, activeTaskIDs, seenBranches, newCarryoverRepoCache())
}

func (h *Hub) collectCarryoverUnlandedWorktreesCached(ctx context.Context, botID string, activeTaskIDs, seenBranches map[string]bool, repoCache *carryoverRepoCache) ([]string, int) {
	if h == nil || h.store == nil {
		return nil, 0
	}
	tasks, err := h.store.ListBotTasksWithWorktree(botID)
	if err != nil || len(tasks) == 0 {
		return nil, 0
	}
	var items []string
	extra := 0
	getMainRef := func(repoRoot string) string {
		if repoRoot == "" {
			return ""
		}
		ref, _, ok := repoCache.resolveMainBranchRef(ctx, repoRoot)
		if !ok {
			return ""
		}
		return ref
	}

	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		if activeTaskIDs[t.ID] || t.Isolation == state.TaskIsolationTempDir || isPureCurrentRefTask(t) {
			continue
		}
		if strings.TrimSpace(t.WorktreePath) == "" && strings.TrimSpace(t.WorktreeBranch) == "" {
			continue
		}
		if isRemoteAgentTask(t.Kind, t.DeviceID) {
			if t.Status != state.TaskStatusCompleted {
				continue
			}
			if br := strings.TrimSpace(t.WorktreeBranch); br != "" {
				seenBranches[br] = true
			}
			if len(items) >= maxCarryoverWorktrees {
				extra++
				continue
			}
			label := carryoverCleanLabel(cmp.Or(t.Title, t.ID), 64)
			line := fmt.Sprintf("%s [%s, remote:%s] %s", t.ID, t.Status, carryoverCleanLabel(t.DeviceID, 32), label)
			if br := carryoverCleanLabel(t.WorktreeBranch, 48); br != "" {
				line += " (branch=" + br + ")"
			}
			items = append(items, line)
			continue
		}

		var taskRepo string
		if t.Workdir != "" {
			taskRepo, _ = repoCache.resolveMainRepoRoot(ctx, t.Workdir)
		}
		if taskRepo == "" && t.WorktreePath != "" {
			taskRepo, _ = repoCache.resolveMainRepoRoot(ctx, t.WorktreePath)
		}
		mainRef := getMainRef(taskRepo)
		branch := strings.TrimSpace(t.WorktreeBranch)

		unlandedCount := 0
		unlandedKind := ""
		wtExists := false
		if t.WorktreePath != "" {
			if info, serr := os.Stat(t.WorktreePath); serr == nil && info.IsDir() {
				wtExists = true
			}
		}
		if wtExists {
			raw, _, rerr := runGitRaw(ctx, t.WorktreePath, nil, 64<<10, "status", "--porcelain", "-unormal", "-z")
			if rerr != nil {
				continue
			}
			uncommitted := countPorcelainZDirtyPaths(raw)
			if uncommitted > 0 {
				unlandedCount = uncommitted
				unlandedKind = "uncommitted"
			} else if branch != "" && taskRepo != "" && !isGitBranchMergedIntoRef(ctx, taskRepo, branch, mainRef) {
				if n, nerr := countBranchUnlandedCommitsStrict(ctx, taskRepo, branch, t.BaseRef, taskBaseRefName(t.ID)); nerr == nil && n > 0 {
					unlandedCount = n
					unlandedKind = "unmerged commits"
				}
			} else if branch == "" {
				if n, nerr := countGitWorktreeDirtyFilesStrict(ctx, t.WorktreePath, t.BaseRef, taskBaseRefName(t.ID)); nerr == nil && n > 0 {
					unlandedCount = n
					unlandedKind = "changes"
				}
			}
		} else if branch != "" && taskRepo != "" {
			if _, serr := runGit(ctx, taskRepo, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); serr != nil {
				continue
			}
			if !isGitBranchMergedIntoRef(ctx, taskRepo, branch, mainRef) {
				if n, nerr := countBranchUnlandedCommitsStrict(ctx, taskRepo, branch, t.BaseRef, taskBaseRefName(t.ID)); nerr == nil && n > 0 {
					unlandedCount = n
					unlandedKind = "unmerged commits"
				}
			}
		}
		if unlandedCount <= 0 {
			continue
		}
		if branch != "" {
			seenBranches[branch] = true
		}
		if len(items) >= maxCarryoverWorktrees {
			extra++
			continue
		}
		label := carryoverCleanLabel(cmp.Or(t.Title, t.ID), 64)
		var meta []string
		if branch != "" {
			meta = append(meta, "branch="+carryoverCleanLabel(branch, 48))
		}
		meta = append(meta, fmt.Sprintf("%d %s", unlandedCount, unlandedKind))
		items = append(items, fmt.Sprintf("%s [%s] %s (%s)", t.ID, t.Status, label, strings.Join(meta, ", ")))
	}
	return items, extra
}

func (h *Hub) collectCarryoverLocalRepos(ctx context.Context, bot config.BotConfig, repoCache *carryoverRepoCache) []struct{ label, root string } {
	type repoTarget struct{ label, root string }
	var out []repoTarget
	seen := make(map[string]bool)
	addDir := func(label, dir string) {
		if len(out) >= maxCarryoverLocalRepos || strings.TrimSpace(dir) == "" {
			return
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return
		}
		root, ok := repoCache.resolveMainRepoRoot(ctx, dir)
		if !ok || root == "" || seen[root] {
			return
		}
		seen[root] = true
		if label == "" {
			label = filepath.Base(root)
		}
		out = append(out, repoTarget{label: carryoverCleanLabel(label, 32), root: root})
	}

	localWS := h.snapshotLocalWorkspaces()
	sort.Slice(localWS, func(i, j int) bool {
		if localWS[i].ProjectID != localWS[j].ProjectID {
			return localWS[i].ProjectID < localWS[j].ProjectID
		}
		return localWS[i].Path < localWS[j].Path
	})
	if focused := strings.TrimSpace(h.EffectiveBotProjectTarget(bot.ID)); focused != "" {
		focusedProj, _ := config.ParseProjectTarget(focused)
		if focusedProj != "" && bot.CanAccessProject(focusedProj) {
			for _, ws := range localWS {
				if strings.TrimSpace(ws.ProjectID) == focusedProj {
					addDir(focusedProj, ws.Path)
				}
			}
		}
	}
	for _, ws := range localWS {
		projID := strings.TrimSpace(ws.ProjectID)
		if projID == "" || !bot.CanAccessProject(projID) {
			continue
		}
		addDir(projID, ws.Path)
	}
	if ws := strings.TrimSpace(bot.Workspace); ws != "" {
		addDir("", ws)
	}
	res := make([]struct{ label, root string }, len(out))
	for i, r := range out {
		res[i] = struct{ label, root string }{label: r.label, root: r.root}
	}
	return res
}

func (h *Hub) collectCarryoverUnmergedBranches(ctx context.Context, bot config.BotConfig, seenBranches map[string]bool) ([]string, int) {
	return h.collectCarryoverUnmergedBranchesCached(ctx, bot, seenBranches, newCarryoverRepoCache())
}

func (h *Hub) collectCarryoverUnmergedBranchesCached(ctx context.Context, bot config.BotConfig, seenBranches map[string]bool, repoCache *carryoverRepoCache) ([]string, int) {
	repos := h.collectCarryoverLocalRepos(ctx, bot, repoCache)
	if len(repos) == 0 {
		return nil, 0
	}
	var items []string
	extra := 0
	for _, repo := range repos {
		if ctx.Err() != nil {
			break
		}
		mainRef, mainLabel, ok := repoCache.resolveMainBranchRef(ctx, repo.root)
		if !ok {
			continue
		}
		rawOut, err := runGit(ctx, repo.root, nil, "branch", "--no-merged", mainRef, "--format=%(refname:short)")
		if err == nil && strings.TrimSpace(rawOut) != "" {
			for _, line := range strings.Split(rawOut, "\n") {
				br := strings.TrimSpace(line)
				if br == "" || br == mainLabel || seenBranches[br] {
					continue
				}
				if len(items) >= maxCarryoverBranches {
					seenBranches[br] = true
					extra++
					continue
				}
				cntOut, cerr := runGit(ctx, repo.root, nil, "rev-list", "--count", mainRef+"..refs/heads/"+br)
				if cerr != nil {
					continue
				}
				ahead, aerr := strconv.Atoi(strings.TrimSpace(cntOut))
				if aerr != nil || ahead <= 0 {
					continue
				}
				seenBranches[br] = true
				items = append(items, fmt.Sprintf("%s: %s (+%d ahead of %s)", repo.label, carryoverCleanLabel(br, 48), ahead, carryoverCleanLabel(mainLabel, 24)))
			}
		}
		if raw, _, rerr := runGitRaw(ctx, repo.root, nil, 64<<10, "status", "--porcelain", "-unormal", "-z"); rerr == nil {
			if dirty := countPorcelainZDirtyPaths(raw); dirty > 0 {
				if len(items) >= maxCarryoverBranches {
					extra++
				} else {
					curBranch, _ := runGit(ctx, repo.root, nil, "symbolic-ref", "--short", "HEAD")
					curBranch = cmp.Or(strings.TrimSpace(curBranch), "detached")
					items = append(items, fmt.Sprintf("%s (checkout %s): %d uncommitted file(s)", repo.label, carryoverCleanLabel(curBranch, 32), dirty))
				}
			}
		}
	}
	return items, extra
}

func (h *Hub) collectCarryoverActiveRipples(botID string) ([]string, int) {
	if h == nil || h.store == nil {
		return nil, 0
	}
	ripples, err := h.store.ListRipples(botID, state.RippleListFilter{Limit: 16})
	if err != nil || len(ripples) == 0 {
		return nil, 0
	}
	var items []string
	extra := 0
	for _, r := range ripples {
		if r.Status != state.RippleStatusActive && r.Status != state.RippleStatusPaused {
			continue
		}
		if len(items) >= maxCarryoverRipples {
			extra++
			continue
		}
		label := carryoverCleanLabel(cmp.Or(r.Title, r.Goal, r.ID), 64)
		line := fmt.Sprintf("%s [%s] %s", r.ID, r.Status, label)
		if tb := carryoverCleanLabel(r.TargetBranch, 48); tb != "" {
			line += " (target=" + tb + ")"
		}
		items = append(items, line)
	}
	return items, extra
}

func isCarryoverBacklogMemory(it memory.Item) bool {
	if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.Title) == "" {
		return false
	}
	if it.Status != "" && it.Status != memory.StatusActive {
		return false
	}
	for _, tag := range it.Tags {
		if carryoverBacklogTags[strings.ToLower(strings.TrimSpace(tag))] {
			return true
		}
	}
	return it.Pin && it.Kind == memory.KindDecision
}

func (h *Hub) collectCarryoverBacklogItems(ctx context.Context, bot config.BotConfig) ([]string, int) {
	if h == nil || h.memory == nil || !h.memoryEnabled() {
		return nil, 0
	}
	projID := ""
	if eff := strings.TrimSpace(h.EffectiveBotProjectTarget(bot.ID)); eff != "" {
		projID, _ = config.ParseProjectTarget(eff)
		if projID != "" && !bot.CanAccessProject(projID) {
			projID = ""
		}
	}
	resp, err := h.memory.Search(ctx, memory.SearchOpts{
		Scope:     memory.ScopeAll,
		BotID:     bot.ID,
		ProjectID: projID,
		Status:    memory.StatusActive,
		Limit:     24,
		Compact:   true,
	})
	if err != nil || resp == nil || len(resp.Items) == 0 {
		return nil, 0
	}
	var items []string
	extra := 0
	for _, it := range resp.Items {
		if !isCarryoverBacklogMemory(it) {
			continue
		}
		if len(items) >= maxCarryoverBacklogItems {
			extra++
			continue
		}
		items = append(items, fmt.Sprintf("%s [%s] %s", it.ID, it.Kind, carryoverCleanLabel(it.Title, 80)))
	}
	return items, extra
}
