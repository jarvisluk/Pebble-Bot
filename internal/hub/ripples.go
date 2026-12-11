package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxRipplePingPongHop = 12
	defaultWatchdogTick  = 15 * time.Second
)

// ErrUnlandedWorktreeChanges indicates a Ripple member cannot be retired without force
// because its isolated worktree contains unlanded changes.
var ErrUnlandedWorktreeChanges = errors.New("worktree has unlanded changes")

// UnlandedWorktreeChangesError carries structured diff details for HTTP 409 conflict responses.
type UnlandedWorktreeChangesError struct {
	Alias  string
	Branch string
	Files  []string
}

func (e *UnlandedWorktreeChangesError) Error() string {
	return fmt.Sprintf("member @%s has %d unlanded modified file(s) in its worktree; land changes first or pass force=true", e.Alias, len(e.Files))
}

func (e *UnlandedWorktreeChangesError) Unwrap() error {
	return ErrUnlandedWorktreeChanges
}

func generateRippleID() string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return fmt.Sprintf("rpl_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(buf[:]))
}

var (
	rippleAliasRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)
	rippleMentionRe = regexp.MustCompile(`(?:^|[^a-zA-Z0-9_@.-])@([a-zA-Z0-9][a-zA-Z0-9_-]{0,23})`)
)

// RippleCreateRequest starts a new Ripple collaborative group under a Bot.
type RippleCreateRequest struct {
	BotID           string `json:"botId"`
	Title           string `json:"title,omitempty"`
	Goal            string `json:"goal"`
	Workdir         string `json:"workdir,omitempty"`
	TargetBranch    string `json:"targetBranch,omitempty"`
	SetupCmd        string `json:"setupCmd,omitempty"`
	MaxTurns        int    `json:"maxTurns,omitempty"`
	StallTimeoutSec int    `json:"stallTimeoutSec,omitempty"`
	OpenStage       *bool  `json:"openStage,omitempty"` // default true
}

// RippleUpdateRequest updates a Ripple's metadata or lifecycle status.
type RippleUpdateRequest struct {
	Title                 *string `json:"title,omitempty"`
	Goal                  *string `json:"goal,omitempty"`
	Status                *string `json:"status,omitempty"` // active | paused | completed | cancelled
	Summary               string  `json:"summary,omitempty"`
	CleanupWorktrees      bool    `json:"cleanupWorktrees,omitempty"`
	ForceCleanupWorktrees bool    `json:"forceCleanupWorktrees,omitempty"`
}

// RippleAddMembersRequest adds one named member or a numbered group to a Ripple.
type RippleAddMembersRequest struct {
	Alias          string   `json:"alias"`
	Role           string   `json:"role,omitempty"` // worker (default) | verifier | reviewer
	Brief          string   `json:"brief"`
	Count          int      `json:"count,omitempty"` // >1 spawns <alias>-1..<alias>-<count>
	Tasks          []string `json:"tasks,omitempty"` // per-slice briefs; spawns <alias>-1..<alias>-<len>
	Harness        string   `json:"harness,omitempty"`
	Model          string   `json:"model,omitempty"`
	Isolation      string   `json:"isolation,omitempty"`    // current | worktree | temp_dir
	IncludeDirty   *bool    `json:"includeDirty,omitempty"` // defaults to true when isolation=worktree
	Workdir        string   `json:"workdir,omitempty"`
	SetupCmd       string   `json:"setupCmd,omitempty"`
	DeviceID       string   `json:"deviceId,omitempty"`
	WorkspaceID    string   `json:"workspaceId,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	FromRef        string   `json:"fromRef,omitempty"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	ForkFrom       string   `json:"forkFrom,omitempty"` // "coordinator" or an existing member alias
	TimeoutSec     int      `json:"timeoutSec,omitempty"`
}

// RipplePostRequest posts a public message onto a Ripple's shared board.
type RipplePostRequest struct {
	AuthorKind           string         `json:"authorKind,omitempty"` // coordinator | worker | user | system
	AuthorID             string         `json:"authorId,omitempty"`
	AuthorAlias          string         `json:"authorAlias,omitempty"`
	Kind                 string         `json:"kind,omitempty"` // brief | update | question | review | decision | system
	Body                 string         `json:"body"`
	Mentions             []string       `json:"mentions,omitempty"`
	Attachments          map[string]any `json:"attachments,omitempty"`
	Hop                  int            `json:"hop,omitempty"`
	SuppressWake         bool           `json:"-"`
	ExplicitMentionsOnly bool           `json:"-"`
}

// RippleModelSwitchRequest moves a waiting or quota-paused Ripple member onto a new model/harness.
type RippleModelSwitchRequest struct {
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Resume  *bool  `json:"resume,omitempty"` // defaults to true when member was paused_quota
}

func isReservedRippleAlias(alias string) bool {
	switch strings.ToLower(strings.TrimSpace(alias)) {
	case "", "all", "coordinator", "user", "system":
		return true
	default:
		return false
	}
}

func validateRippleAlias(alias string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(alias, "@")))
	if isReservedRippleAlias(norm) {
		return "", fmt.Errorf("alias %q is reserved", alias)
	}
	if !rippleAliasRe.MatchString(norm) {
		return "", fmt.Errorf("invalid alias %q (use 1-24 chars of a-z, 0-9, -, _)", alias)
	}
	return norm, nil
}

func parseRippleMentions(body string, extra []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		m := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "@")))
		if m == "" || seen[m] {
			return
		}
		seen[m] = true
		out = append(out, m)
	}
	for _, e := range extra {
		add(e)
	}
	for _, match := range rippleMentionRe.FindAllStringSubmatch(body, -1) {
		if len(match) >= 2 {
			add(match[1])
		}
	}
	return out
}

func isRippleQuotaError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"quota",
		"rate limit",
		"rate_limit",
		"too many requests",
		"429",
		"insufficient_quota",
		"resource_exhausted",
		"credit balance",
		"usage limit",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (h *Hub) hydrateRipple(r state.Ripple, includeMembers bool) state.Ripple {
	if h.store == nil {
		return r
	}
	members, err := h.store.ListRippleMembers(r.ID)
	if err == nil {
		r.ActiveCount = 0
		r.WaitingCount = 0
		r.PausedCount = 0
		r.RetiredCount = 0
		for _, m := range members {
			switch m.Status {
			case state.TaskStatusWaiting:
				r.WaitingCount++
			case state.TaskStatusPausedQuota:
				r.PausedCount++
			case state.TaskStatusCompleted, state.TaskStatusFailed, state.TaskStatusCancelled:
				r.RetiredCount++
			default:
				r.ActiveCount++
			}
		}
		if includeMembers {
			h.hydrateTasksLiveState(members)
			r.Members = members
		}
	}
	if n, err := h.store.CountRipplePosts(r.ID); err == nil {
		r.PostCount = n
	}
	if latest, err := h.store.LatestRipplePost(r.ID); err == nil {
		r.LatestPost = latest
	}
	return r
}

func (h *Hub) broadcastRippleUpdated(rippleID string) {
	if h.store == nil || strings.TrimSpace(rippleID) == "" {
		return
	}
	r, ok, err := h.store.GetRipple(rippleID)
	if err != nil || !ok {
		return
	}
	hydrated := h.hydrateRipple(r, true)
	h.broadcast(Event{
		Type:    "ripple_updated",
		BotID:   hydrated.BotID,
		Payload: hydrated,
	})
}

// CreateRipple creates a new Ripple owned by req.BotID and optionally submits its Stage tab.
func (h *Hub) CreateRipple(ctx context.Context, req RippleCreateRequest) (*state.Ripple, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	goal := strings.TrimSpace(req.Goal)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		if goal != "" {
			title = firstLineSummary(goal, 72)
		} else {
			title = "Ripple"
		}
	}
	if goal == "" {
		goal = title
	}

	workdir := strings.TrimSpace(req.Workdir)
	targetBranch := strings.TrimSpace(req.TargetBranch)
	setupCmd := strings.TrimSpace(req.SetupCmd)
	var repoRoot, targetWorktreePath string

	if workdir != "" {
		if !filepath.IsAbs(workdir) && strings.TrimSpace(bot.Workspace) != "" {
			workdir = filepath.Join(bot.Workspace, workdir)
		}
		info, serr := os.Stat(workdir)
		if serr != nil || !info.IsDir() {
			return nil, fmt.Errorf("workdir %q does not exist or is not a directory", req.Workdir)
		}
		workdir = evalCleanPath(workdir)
		if callerBotID := callerBotIDFromContext(ctx); callerBotID != "" {
			if err := h.checkPrivateBotWorkdirAccess(callerBotID, workdir); err != nil {
				return nil, err
			}
		}
		if root, isGit := gitRepoTopLevel(ctx, workdir); isGit {
			repoRoot = root
		}
	} else if targetBranch != "" && strings.TrimSpace(bot.Workspace) != "" {
		if root, isGit := gitRepoTopLevel(ctx, bot.Workspace); isGit {
			repoRoot = root
		}
	}

	rippleID := ""
	var createdBranch bool
	rollbackTargetWT := func() {
		if targetWorktreePath == "" {
			return
		}
		_ = h.CleanupRippleTargetWorktree(ctx, repoRoot, targetWorktreePath)
		if createdBranch && targetBranch != "" && repoRoot != "" {
			cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
			if mainRepo, isMain := gitMainRepoRoot(cleanCtx, repoRoot); isMain {
				unlockRepo := h.lockRepos(mainRepo)
				_, _ = runGit(cleanCtx, mainRepo, nil, "branch", "-D", targetBranch)
				unlockRepo()
			}
			cancel()
		}
	}

	if targetBranch != "" {
		if repoRoot == "" {
			return nil, errors.New("targetBranch requires workdir to be inside a git repository")
		}
		rippleID = generateRippleID()
		releaseInFlight := h.acquireInFlightManagedDir("ripple-" + sanitizeTaskPathSegment(rippleID))
		defer releaseInFlight()
		wtPath, createdBr, wtErr := h.EnsureRippleTargetWorktree(ctx, repoRoot, rippleID, targetBranch)
		if wtErr != nil {
			return nil, wtErr
		}
		targetWorktreePath = wtPath
		createdBranch = createdBr
		if setupCmd != "" {
			if serr := runWorktreeSetupCmd(ctx, targetWorktreePath, setupCmd); serr != nil {
				rollbackTargetWT()
				return nil, fmt.Errorf("target worktree setup command failed: %w", serr)
			}
		}
	}

	created, err := h.store.CreateRipple(state.Ripple{
		ID:                 rippleID,
		BotID:              botID,
		Title:              title,
		Goal:               goal,
		Status:             state.RippleStatusActive,
		Workdir:            workdir,
		RepoRoot:           repoRoot,
		TargetBranch:       targetBranch,
		TargetWorktreePath: targetWorktreePath,
		SetupCmd:           setupCmd,
		MaxTurns:           req.MaxTurns,
		StallTimeoutSec:    req.StallTimeoutSec,
	})
	if err != nil {
		rollbackTargetWT()
		return nil, err
	}

	var briefLines []string
	briefLines = append(briefLines, fmt.Sprintf("Started Ripple **%s**", created.Title))
	briefLines = append(briefLines, "Goal: "+created.Goal)
	if created.Workdir != "" {
		briefLines = append(briefLines, "Project: `"+created.Workdir+"`")
	}
	if created.TargetBranch != "" {
		briefLines = append(briefLines, "Target branch: `"+created.TargetBranch+"`")
	}

	_, _ = h.store.AppendRipplePost(state.RipplePost{
		RippleID:    created.ID,
		BotID:       botID,
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Kind:        state.RipplePostKindBrief,
		Body:        strings.Join(briefLines, "\n\n"),
	})

	hydrated := h.hydrateRipple(created, true)
	h.broadcast(Event{
		Type:    "ripple_created",
		BotID:   botID,
		Payload: hydrated,
	})

	if req.OpenStage == nil || *req.OpenStage {
		_, _ = h.OpenBotStage(botID, StageOpenPayload{
			Kind:     "ripple",
			RippleID: created.ID,
			Title:    created.Title,
			Subtitle: firstLineSummary(created.Goal, 80),
		})
	}
	return &hydrated, nil
}

// GetRipple returns a hydrated Ripple including its members, post count, and latest post.
func (h *Hub) GetRipple(rippleID string) (*state.Ripple, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	hydrated := h.hydrateRipple(r, true)
	return &hydrated, nil
}

// ListRipples returns Ripples for botID (or all bots if botID is empty).
func (h *Hub) ListRipples(botID string, filter state.RippleListFilter) ([]state.Ripple, error) {
	if strings.TrimSpace(botID) != "" {
		if _, ok := h.GetBot(botID); !ok {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	if h.store == nil {
		return []state.Ripple{}, nil
	}
	rows, err := h.store.ListRipples(botID, filter)
	if err != nil {
		return nil, err
	}
	out := make([]state.Ripple, 0, len(rows))
	for _, r := range rows {
		out = append(out, h.hydrateRipple(r, true))
	}
	return out, nil
}

// ListRipplePosts returns board posts for rippleID matching filter.
func (h *Hub) ListRipplePosts(rippleID string, filter state.RipplePostFilter) ([]state.RipplePost, error) {
	if h.store == nil {
		return []state.RipplePost{}, nil
	}
	if _, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID)); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	return h.store.ListRipplePosts(rippleID, filter)
}

// UpdateRipple updates a Ripple's title, goal, or status (and retires/cancels members when closing).
func (h *Hub) UpdateRipple(ctx context.Context, rippleID string, req RippleUpdateRequest) (*state.Ripple, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	if req.Title != nil {
		if t := strings.TrimSpace(*req.Title); t != "" {
			r.Title = t
		}
	}
	if req.Goal != nil {
		if g := strings.TrimSpace(*req.Goal); g != "" {
			r.Goal = g
		}
	}

	wasTerminal := state.IsRippleTerminalStatus(r.Status)
	closing := false
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		switch st {
		case state.RippleStatusActive, state.RippleStatusPaused, state.RippleStatusCompleted, state.RippleStatusCancelled:
			if state.IsRippleTerminalStatus(st) && !wasTerminal {
				closing = true
				r.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			if st == state.RippleStatusActive {
				r.FinishedAt = ""
			}
			r.Status = st
		default:
			return nil, fmt.Errorf("invalid ripple status %q", *req.Status)
		}
	}

	if err := h.store.UpdateRipple(r); err != nil {
		return nil, err
	}

	type preservedDirtyMember struct {
		alias      string
		taskID     string
		branch     string
		dirtyFiles int
	}

	cleanupMemberWorktrees := func(force bool) []preservedDirtyMember {
		members, _ := h.store.ListRippleMembers(r.ID)
		protectedBranches := make(map[string]bool)
		if tb := strings.TrimSpace(r.TargetBranch); tb != "" {
			protectedBranches[tb] = true
		}
		cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
		defer cancel()

		touchedRepos := make(map[string]bool)
		var preserved []preservedDirtyMember

		for _, m := range members {
			if isRemoteAgentTask(m.Kind, m.DeviceID) {
				continue
			}
			h.waitTaskRunStopped(m.ID, 5*time.Second)
			if fresh, found, gerr := h.store.GetBotTask(m.ID); gerr == nil && found {
				m = fresh
			}
			if !state.IsTaskTerminalStatus(m.Status) {
				continue
			}
			if m.WorktreePath == "" && m.WorktreeBranch == "" && m.CheckpointRef == "" && m.BaseRef == "" {
				continue
			}

			switch {
			case m.Isolation == state.TaskIsolationTempDir:
				entry := WorktreeEntry{
					ID:           m.ID,
					TaskID:       m.ID,
					BotID:        m.BotID,
					RippleID:     m.RippleID,
					Alias:        m.Alias,
					WorktreePath: m.WorktreePath,
					Isolation:    state.TaskIsolationTempDir,
					TaskStatus:   m.Status,
					State:        WorktreeStateTerminalClean,
				}
				_ = h.removeWorktreeEntry(cleanCtx, entry, protectedBranches)

			case m.Isolation == state.TaskIsolationWorktree || m.WorktreePath != "" || m.WorktreeBranch != "":
				var taskRepo string
				if m.Workdir != "" {
					taskRepo, _ = gitMainRepoRoot(cleanCtx, m.Workdir)
				}
				if taskRepo == "" && m.WorktreePath != "" {
					taskRepo, _ = gitMainRepoRoot(cleanCtx, m.WorktreePath)
				}
				if taskRepo == "" && r.RepoRoot != "" {
					taskRepo, _ = gitMainRepoRoot(cleanCtx, r.RepoRoot)
				}

				if !force {
					dirty := 0
					if m.WorktreePath != "" {
						if info, serr := os.Stat(m.WorktreePath); serr == nil && info.IsDir() {
							n, derr := countGitWorktreeDirtyFilesStrict(cleanCtx, m.WorktreePath, m.BaseRef, taskBaseRefName(m.ID))
							if derr != nil && n == 0 {
								n = 1 // fail closed: never silently drop edits on inspection error
							}
							dirty = n
						} else if m.WorktreeBranch != "" && taskRepo != "" {
							n, derr := countBranchUnlandedCommitsStrict(cleanCtx, taskRepo, m.WorktreeBranch, m.BaseRef, taskBaseRefName(m.ID))
							if derr != nil && n == 0 {
								n = 1
							}
							dirty = n
						}
					} else if m.WorktreeBranch != "" && taskRepo != "" {
						n, derr := countBranchUnlandedCommitsStrict(cleanCtx, taskRepo, m.WorktreeBranch, m.BaseRef, taskBaseRefName(m.ID))
						if derr != nil && n == 0 {
							n = 1
						}
						dirty = n
					}
					if dirty > 0 {
						alias := strings.TrimSpace(m.Alias)
						if alias == "" {
							alias = m.ID
						}
						preserved = append(preserved, preservedDirtyMember{
							alias:      alias,
							taskID:     m.ID,
							branch:     m.WorktreeBranch,
							dirtyFiles: dirty,
						})
						continue
					}
				}

				entry := WorktreeEntry{
					ID:           m.ID,
					TaskID:       m.ID,
					BotID:        m.BotID,
					RippleID:     m.RippleID,
					Alias:        m.Alias,
					RepoRoot:     taskRepo,
					WorktreePath: m.WorktreePath,
					Branch:       m.WorktreeBranch,
					Isolation:    state.TaskIsolationWorktree,
					TaskStatus:   m.Status,
					State:        WorktreeStateTerminalClean,
				}
				if err := h.removeWorktreeEntry(cleanCtx, entry, protectedBranches); err == nil && taskRepo != "" {
					touchedRepos[taskRepo] = true
				}

			default:
				// Current-isolation member: remove only hidden refs/pebble/* without touching user workspace files.
				releaseOp, opErr := h.AcquireTaskOp(m.ID, "prune", true)
				if opErr != nil {
					continue
				}
				mainRepo := h.resolveCurrentTaskMainRepo(cleanCtx, m, []string{r.RepoRoot, r.Workdir})
				if mainRepo != "" {
					unlockRepo := h.lockRepos(mainRepo)
					deleteTaskRefs(cleanCtx, mainRepo, m)
					unlockRepo()
				}
				_ = h.store.UpdateBotTaskWorktree(m.ID, "", "", "", "")
				releaseOp()
			}
		}

		for rr := range touchedRepos {
			unlockRepo := h.lockRepos(rr)
			_, _ = runGit(cleanCtx, rr, nil, "worktree", "prune")
			unlockRepo()
		}
		return preserved
	}

	postPreservedDirtyNotice := func(preserved []preservedDirtyMember) {
		if len(preserved) == 0 {
			return
		}
		parts := make([]string, 0, len(preserved))
		for _, item := range preserved {
			if item.branch != "" {
				parts = append(parts, fmt.Sprintf("@%s (`%s`, %d file(s))", item.alias, item.branch, item.dirtyFiles))
			} else {
				parts = append(parts, fmt.Sprintf("@%s (%d file(s))", item.alias, item.dirtyFiles))
			}
		}
		notice := fmt.Sprintf(
			"Preserved %d dirty member worktree(s) with unlanded changes: %s. Land them first, or remove explicitly via `pebble ripple close --id %s --cleanup-worktrees --force` or `pebble worktree remove --id <taskId> --force`.",
			len(preserved), strings.Join(parts, ", "), r.ID,
		)
		if p, pErr := h.store.AppendRipplePost(state.RipplePost{
			RippleID:    r.ID,
			BotID:       r.BotID,
			AuthorKind:  state.RippleAuthorSystem,
			AuthorID:    "system",
			AuthorAlias: "system",
			Kind:        state.RipplePostKindSystem,
			Body:        notice,
		}); pErr == nil {
			h.broadcast(Event{
				Type:    "ripple_post",
				BotID:   r.BotID,
				Payload: p,
			})
		}
	}

	cleanupTargetWorktree := func() {
		if strings.TrimSpace(r.TargetWorktreePath) == "" {
			return
		}
		if err := h.CleanupRippleTargetWorktree(ctx, r.RepoRoot, r.TargetWorktreePath); err == nil {
			r.TargetWorktreePath = ""
			_ = h.store.UpdateRipple(r)
		}
	}

	doCleanup := req.CleanupWorktrees || req.ForceCleanupWorktrees

	if closing {
		members, _ := h.store.ListRippleMembers(r.ID)
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, m := range members {
			if state.IsTaskTerminalStatus(m.Status) {
				continue
			}
			if m.Status == state.TaskStatusWaiting || m.Status == state.TaskStatusPausedQuota {
				var settled *state.BotTask
				h.tasksMu.Lock()
				if cur, found, gerr := h.store.GetBotTask(m.ID); gerr == nil && found && !state.IsTaskTerminalStatus(cur.Status) {
					if r.Status == state.RippleStatusCancelled {
						cur.Status = state.TaskStatusCancelled
					} else {
						cur.Status = state.TaskStatusCompleted
					}
					if cur.FinishedAt == "" {
						cur.FinishedAt = now
					}
					_ = h.store.UpdateBotTask(cur)
					settled = &cur
				}
				h.tasksMu.Unlock()
				if settled != nil {
					_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, settled.ID)
					_, _ = h.store.AppendBotTaskEvent(settled.ID, settled.BotID, state.TaskEventStatus, map[string]any{
						"status": settled.Status,
					})
					h.broadcast(Event{
						Type:    "task_completed",
						BotID:   settled.BotID,
						Payload: *settled,
					})
				}
			} else {
				_, _ = h.CancelTask(m.ID)
				if doCleanup || m.WorktreePath != "" {
					h.waitTaskRunStopped(m.ID, 5*time.Second)
				}
			}
		}
		var preservedDirty []preservedDirtyMember
		if doCleanup {
			preservedDirty = cleanupMemberWorktrees(req.ForceCleanupWorktrees)
		}
		// Always remove the temporary target integration worktree directory on close
		// while preserving TargetBranch so the user can checkout/merge/PR it cleanly.
		cleanupTargetWorktree()

		summary := strings.TrimSpace(req.Summary)
		if summary == "" {
			summary = fmt.Sprintf("Ripple marked **%s**.", r.Status)
		}
		post, err := h.store.AppendRipplePost(state.RipplePost{
			RippleID:    r.ID,
			BotID:       r.BotID,
			AuthorKind:  state.RippleAuthorCoordinator,
			AuthorID:    "coordinator",
			AuthorAlias: "coordinator",
			Kind:        state.RipplePostKindDecision,
			Body:        summary,
		})
		if err == nil {
			h.broadcast(Event{
				Type:    "ripple_post",
				BotID:   r.BotID,
				Payload: post,
			})
		}
		postPreservedDirtyNotice(preservedDirty)
	} else if doCleanup && state.IsRippleTerminalStatus(r.Status) {
		// Idempotent post-close worktree cleanup on an already-terminal Ripple.
		preservedDirty := cleanupMemberWorktrees(req.ForceCleanupWorktrees)
		cleanupTargetWorktree()
		postPreservedDirtyNotice(preservedDirty)
	}

	hydrated := h.hydrateRipple(r, true)
	h.broadcast(Event{
		Type:    "ripple_updated",
		BotID:   hydrated.BotID,
		Payload: hydrated,
	})
	return &hydrated, nil
}

// AddRippleMembers adds one named worker/verifier or a numbered shard group to an active Ripple.
func (h *Hub) AddRippleMembers(ctx context.Context, rippleID string, req RippleAddMembersRequest) ([]state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	if state.IsRippleTerminalStatus(r.Status) {
		return nil, fmt.Errorf("cannot add members to %s ripple", r.Status)
	}
	bot, ok := h.GetBot(r.BotID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", r.BotID, ErrBotNotFound)
	}

	baseAlias, err := validateRippleAlias(req.Alias)
	if err != nil {
		return nil, err
	}
	brief := strings.TrimSpace(req.Brief)
	if brief == "" && len(req.Tasks) == 0 {
		return nil, errors.New("brief is required")
	}

	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		if strings.Contains(baseAlias, "verif") {
			role = state.TaskRoleVerifier
		} else if strings.Contains(baseAlias, "review") {
			role = state.TaskRoleReviewer
		} else {
			role = state.TaskRoleWorker
		}
	}
	switch role {
	case state.TaskRoleWorker, state.TaskRoleVerifier, state.TaskRoleReviewer:
	default:
		return nil, fmt.Errorf("invalid role %q (expected worker, verifier, or reviewer)", req.Role)
	}

	type memberSpec struct {
		alias     string
		groupName string
		brief     string
	}
	var specs []memberSpec
	switch {
	case len(req.Tasks) > 0:
		for i, slice := range req.Tasks {
			sliceText := strings.TrimSpace(slice)
			if sliceText == "" {
				continue
			}
			alias := fmt.Sprintf("%s-%d", baseAlias, i+1)
			if _, err := validateRippleAlias(alias); err != nil {
				return nil, err
			}
			fullBrief := sliceText
			if brief != "" {
				fullBrief = brief + "\n\nAssigned slice:\n" + sliceText
			}
			specs = append(specs, memberSpec{alias: alias, groupName: baseAlias, brief: fullBrief})
		}
	case req.Count > 1:
		if req.Count > 16 {
			return nil, errors.New("count must be <= 16")
		}
		for i := 1; i <= req.Count; i++ {
			alias := fmt.Sprintf("%s-%d", baseAlias, i)
			if _, err := validateRippleAlias(alias); err != nil {
				return nil, err
			}
			specs = append(specs, memberSpec{alias: alias, groupName: baseAlias, brief: brief})
		}
	default:
		specs = append(specs, memberSpec{alias: baseAlias, brief: brief})
	}
	if len(specs) == 0 {
		return nil, errors.New("at least one member brief is required")
	}

	// Ensure aliases do not collide with active/waiting members in this Ripple or within this batch.
	existing, _ := h.store.ListRippleMembers(r.ID)
	taken := make(map[string]bool, len(existing)+len(specs))
	for _, m := range existing {
		if !state.IsTaskTerminalStatus(m.Status) && m.Alias != "" {
			taken[strings.ToLower(m.Alias)] = true
		}
	}
	for _, sp := range specs {
		if taken[sp.alias] {
			return nil, fmt.Errorf("member alias %q already exists in ripple %s", sp.alias, r.ID)
		}
		taken[sp.alias] = true
	}

	// Inherit project Workdir and SetupCmd from Ripple when omitted.
	workdir := strings.TrimSpace(req.Workdir)
	if workdir == "" {
		workdir = strings.TrimSpace(r.Workdir)
	}
	setupCmd := strings.TrimSpace(req.SetupCmd)
	if setupCmd == "" {
		setupCmd = strings.TrimSpace(r.SetupCmd)
	}

	// Pre-validate device, permission mode, harness, workdir, and isolation BEFORE posting
	// the public brief or spawning any shard so failures leave zero orphaned board posts or shards.
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" || strings.EqualFold(deviceID, "local") {
		deviceID = "local"
	}
	remote := isRemoteAgentTask(state.TaskKindWorker, deviceID)

	if pm := strings.TrimSpace(req.PermissionMode); pm != "" {
		if _, err := config.NormalizePermissionMode(pm); err != nil {
			return nil, err
		}
	}

	targetHarness := strings.TrimSpace(req.Harness)
	if targetHarness == "" {
		targetHarness = bot.Harness
	}
	if !remote {
		if _, err := h.registry.Get(targetHarness); err != nil {
			return nil, err
		}
	}

	resolvedWorkdir := workdir
	if !remote {
		if strings.TrimSpace(req.ProjectID) != "" {
			if _, projectWorkdir, perr := h.prepareTaskProjectContext(ctx, req.ProjectID, req.FromRef, deviceID, req.WorkspaceID, resolvedWorkdir); perr != nil {
				return nil, perr
			} else if projectWorkdir != "" {
				resolvedWorkdir = projectWorkdir
			}
		}
		if resolvedWorkdir == "" {
			resolvedWorkdir = bot.Workspace
		} else if !filepath.IsAbs(resolvedWorkdir) && bot.Workspace != "" {
			resolvedWorkdir = filepath.Join(bot.Workspace, resolvedWorkdir)
		}
		if callerBotID := callerBotIDFromContext(ctx); callerBotID != "" && workdir != "" {
			if err := h.checkPrivateBotWorkdirAccess(callerBotID, resolvedWorkdir); err != nil {
				return nil, err
			}
		}
	}

	isolation, err := normalizeTaskIsolation(req.Isolation)
	if err != nil {
		return nil, err
	}
	if isolation == "" {
		defaultIso := ResolveRippleWorktreeDefault(role)
		if defaultIso == state.TaskIsolationWorktree {
			if !remote {
				if repoRoot, isGit := gitRepoTopLevel(ctx, resolvedWorkdir); isGit {
					if headSHA, herr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
						isolation = state.TaskIsolationWorktree
					}
				}
			}
			if isolation == "" {
				isolation = state.TaskIsolationCurrent
			}
		} else {
			isolation = defaultIso
		}
	}

	if remote {
		if isolation == state.TaskIsolationWorktree || isolation == state.TaskIsolationTempDir {
			return nil, fmt.Errorf("isolation %q is not supported for remote device %q", isolation, deviceID)
		}
		if _, err := h.validateRemoteAgentNode(deviceID); err != nil {
			return nil, err
		}
	} else if isolation == state.TaskIsolationWorktree {
		if strings.TrimSpace(resolvedWorkdir) == "" {
			return nil, errors.New("workdir is required for worktree isolation")
		}
		repoRoot, isGit := gitRepoTopLevel(ctx, resolvedWorkdir)
		if !isGit {
			return nil, fmt.Errorf("isolation %q requires workdir %q to be inside a git repository", state.TaskIsolationWorktree, resolvedWorkdir)
		}
		if headSHA, herr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr != nil || headSHA == "" {
			return nil, fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", repoRoot, herr)
		}
	}

	// Optional fork context from coordinator or an existing member.
	forkContext := ""
	forkFrom := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(req.ForkFrom, "@")))
	if forkFrom != "" {
		forkContext = h.buildRippleForkContext(r, forkFrom)
	}

	// Publish the public brief(s) on the Board first so every member sees assignments.
	var briefMentions []string
	if len(specs) > 1 && specs[0].groupName != "" {
		briefMentions = []string{specs[0].groupName}
	} else {
		briefMentions = []string{specs[0].alias}
	}
	var mentionPrefix []string
	for _, m := range briefMentions {
		mentionPrefix = append(mentionPrefix, "@"+m)
	}
	publicBody := strings.Join(mentionPrefix, " ") + " " + brief
	if len(req.Tasks) > 0 {
		var lines []string
		lines = append(lines, strings.Join(mentionPrefix, " "))
		if brief != "" {
			lines = append(lines, brief)
		}
		for _, sp := range specs {
			lines = append(lines, fmt.Sprintf("- **@%s**: %s", sp.alias, firstLineSummary(sp.brief, 160)))
		}
		publicBody = strings.Join(lines, "\n")
	}

	briefPost, err := h.store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       r.BotID,
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Mentions:    briefMentions,
		Kind:        state.RipplePostKindBrief,
		Body:        publicBody,
	})
	if err != nil {
		return nil, err
	}
	h.broadcast(Event{
		Type:    "ripple_post",
		BotID:   r.BotID,
		Payload: briefPost,
	})

	includeDirty := isolation == state.TaskIsolationWorktree
	if req.IncludeDirty != nil {
		includeDirty = *req.IncludeDirty
	}

	spawned := make([]state.BotTask, 0, len(specs))
	for _, sp := range specs {
		workerPrompt := formatRippleMemberInitialPrompt(r, sp.alias, role, sp.brief, forkContext)
		task, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:          r.BotID,
			Kind:           state.TaskKindWorker,
			Title:          "@" + sp.alias,
			Prompt:         workerPrompt,
			DeviceID:       deviceID,
			WorkspaceID:    req.WorkspaceID,
			ProjectID:      req.ProjectID,
			FromRef:        req.FromRef,
			Isolation:      isolation,
			IncludeDirty:   includeDirty,
			SetupCmd:       setupCmd,
			RippleID:       r.ID,
			Alias:          sp.alias,
			Role:           role,
			GroupName:      sp.groupName,
			LastReadSeq:    briefPost.Seq,
			ForkedFrom:     forkFrom,
			Harness:        req.Harness,
			Model:          req.Model,
			PermissionMode: req.PermissionMode,
			Workdir:        workdir,
			Delivery:       state.TaskDeliverySilent,
			TimeoutSec:     req.TimeoutSec,
		})
		if err != nil {
			// Roll back any shards already spawned in this batch so partial shards never leak.
			for _, prev := range spawned {
				_, _ = h.CancelTask(prev.ID)
				h.waitTaskRunStopped(prev.ID, 5*time.Second)
				if prev.WorktreePath != "" || prev.WorktreeBranch != "" {
					_, _ = h.RollbackTask(ctx, prev.ID, true)
				} else if prev.BaseRef != "" || prev.CheckpointRef != "" {
					cleanCtx, cleanCancel := detachedGitContext(ctx, taskCleanupTimeout)
					if mainRepo := h.resolveCurrentTaskMainRepo(cleanCtx, prev, []string{r.RepoRoot, r.Workdir}); mainRepo != "" {
						unlockRepo := h.lockRepos(mainRepo)
						deleteTaskRefs(cleanCtx, mainRepo, prev)
						unlockRepo()
					}
					cleanCancel()
					_ = h.store.UpdateBotTaskWorktree(prev.ID, "", "", "", "")
				}
			}
			h.broadcastRippleUpdated(r.ID)
			return nil, err
		}
		spawned = append(spawned, *task)
	}

	h.broadcastRippleUpdated(r.ID)
	return spawned, nil
}

func formatRippleMemberInitialPrompt(r state.Ripple, alias, role, brief, forkContext string) string {
	var headerLines []string
	headerLines = append(headerLines,
		"[Ripple Member Session]",
		fmt.Sprintf("Ripple: %s (id=%s)", r.Title, r.ID),
		fmt.Sprintf("Your alias: @%s | Role: %s", alias, role),
		"Overall goal: "+r.Goal,
	)
	if strings.TrimSpace(r.Workdir) != "" {
		headerLines = append(headerLines, "Project workdir: "+r.Workdir)
	}
	if strings.TrimSpace(r.TargetBranch) != "" {
		line := "Target integration branch: " + r.TargetBranch
		if strings.TrimSpace(r.TargetWorktreePath) != "" {
			line += " (integration worktree: " + r.TargetWorktreePath + ")"
		}
		headerLines = append(headerLines, line)
	}
	var parts []string
	parts = append(parts, strings.Join(headerLines, "\n"))
	parts = append(parts, strings.Join([]string{
		"Collaboration rules:",
		fmt.Sprintf("- All team communication happens on the shared Ripple board. Post updates, questions, diff summaries, or review results via `pebble ripple post --id %s --body \"...\"` (and read board history via `pebble ripple read --id %s`).", r.ID, r.ID),
		"- Mention teammates with `@alias` (for example `@verifier` or `@coordinator`) to wake them. Idle members sleep at zero token cost until mentioned.",
		"- Stay strictly within your assigned files/scope; do not silently touch another member's ownership.",
		"- When your step is complete (or blocked), post a concise report on the board mentioning `@verifier` or `@coordinator` and end your turn to wait for follow-up.",
	}, "\n"))
	if role == state.TaskRoleVerifier || role == state.TaskRoleReviewer {
		targetNote := ""
		if strings.TrimSpace(r.TargetBranch) != "" && strings.TrimSpace(r.TargetWorktreePath) != "" {
			targetNote = fmt.Sprintf(" After changes are landed onto `%s`, run integrated verification inside `%s`.", r.TargetBranch, r.TargetWorktreePath)
		}
		parts = append(parts, fmt.Sprintf(
			"Verification role note: independently inspect worker diffs (`pebble ripple diff --id %s --alias <worker>` or `pebble task diff --id <taskId>`). Workers edit inside isolated git worktrees, NOT the unmodified main repo — get each worker's `worktreePath` from `pebble ripple status --id %s` or `pebble ripple diff` and run real build/test commands inside that worker's `worktreePath`, NOT the main repository.%s Report concrete pass/fail evidence. If fixes are needed, `@<worker>` directly on the board with exact findings; once clean, `@coordinator` for landing.",
			r.ID, r.ID, targetNote,
		))
	}
	if strings.TrimSpace(forkContext) != "" {
		parts = append(parts, forkContext)
	}
	parts = append(parts, "Assigned brief:\n"+brief)
	return strings.Join(parts, "\n\n")
}

func (h *Hub) buildRippleForkContext(r state.Ripple, source string) string {
	if source == "coordinator" {
		msgs := h.loadRecentSeedMessages(r.BotID, 12, "")
		if len(msgs) == 0 {
			return ""
		}
		return "[Forked context from @coordinator]\n" + formatRecentSeedMessages(msgs, 8000)
	}
	srcTask, ok, err := h.store.GetRippleMemberByAlias(r.ID, source)
	if err != nil || !ok {
		return ""
	}
	return h.buildTaskHandoffSummary(srcTask, fmt.Sprintf("Forked context from @%s", srcTask.Alias))
}

func (h *Hub) buildTaskHandoffSummary(t state.BotTask, header string) string {
	return h.buildTaskHandoffSummaryExcluding(t, header, nil)
}

func (h *Hub) buildTaskHandoffSummaryExcluding(t state.BotTask, header string, excludeSeqs map[int64]bool) string {
	var lines []string
	lines = append(lines, "["+header+"]")
	if t.Alias != "" {
		lines = append(lines, fmt.Sprintf("Member: @%s (role=%s, harness=%s, model=%s)", t.Alias, t.Role, t.Harness, t.Model))
	} else if t.Title != "" || t.ID != "" {
		lines = append(lines, fmt.Sprintf("Task: %s (id=%s, harness=%s, model=%s)", t.Title, t.ID, t.Harness, t.Model))
	}
	if t.WorktreePath != "" {
		lines = append(lines, fmt.Sprintf("Worktree: %s (branch=%s)", t.WorktreePath, t.WorktreeBranch))
	}
	var msgs []string
	if h.store != nil {
		if events, err := h.store.ListBotTaskMessageEventsAfter(t.ID, 0, 200); err == nil && len(events) > 0 {
			for _, ev := range events {
				if excludeSeqs[ev.Seq] {
					continue
				}
				m, ok := ev.Payload.(map[string]any)
				if !ok {
					continue
				}
				role, _ := m["role"].(string)
				text, _ := m["text"].(string)
				text = strings.TrimSpace(text)
				if text == "" {
					continue
				}
				msgs = append(msgs, fmt.Sprintf("- %s: %s", role, truncateRunes(text, 800)))
			}
		}
	}
	if len(msgs) > 10 {
		msgs = msgs[len(msgs)-10:]
	}
	if len(msgs) > 0 {
		lines = append(lines, "Recent turns:\n"+strings.Join(msgs, "\n"))
	} else if strings.TrimSpace(t.Output) != "" {
		lines = append(lines, "Last output:\n"+truncateRunes(strings.TrimSpace(t.Output), 1500))
	} else if strings.TrimSpace(t.Prompt) != "" {
		lines = append(lines, "Original task prompt:\n"+truncateRunes(strings.TrimSpace(t.Prompt), 2000))
	}
	return strings.Join(lines, "\n")
}

// PostRippleBoard appends a public post to a Ripple's board and wakes any mentioned members or coordinator.
func (h *Hub) PostRippleBoard(ctx context.Context, rippleID string, req RipplePostRequest) (*state.RipplePost, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return nil, errors.New("post body is required")
	}

	authorKind := strings.ToLower(strings.TrimSpace(req.AuthorKind))
	authorID := strings.TrimSpace(req.AuthorID)
	authorAlias := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(req.AuthorAlias, "@")))

	if authorID != "" && (authorKind == "" || authorKind == state.RippleAuthorWorker) && authorID != "coordinator" && authorID != "user" && authorID != "system" {
		if t, found, _ := h.store.GetBotTask(authorID); found && t.RippleID == r.ID {
			authorKind = state.RippleAuthorWorker
			if authorAlias == "" {
				authorAlias = t.Alias
			}
		}
	}
	if authorKind == "" {
		switch authorAlias {
		case "coordinator":
			authorKind = state.RippleAuthorCoordinator
		case "user":
			authorKind = state.RippleAuthorUser
		case "system":
			authorKind = state.RippleAuthorSystem
		case "":
			authorKind = state.RippleAuthorCoordinator
			authorAlias = "coordinator"
		default:
			authorKind = state.RippleAuthorWorker
		}
	}
	if authorAlias == "" {
		authorAlias = authorKind
	}

	postKind := strings.ToLower(strings.TrimSpace(req.Kind))
	if postKind == "" {
		switch authorKind {
		case state.RippleAuthorSystem:
			postKind = state.RipplePostKindSystem
		case state.RippleAuthorCoordinator:
			postKind = state.RipplePostKindDecision
		default:
			postKind = state.RipplePostKindUpdate
		}
	}

	var mentions []string
	if req.ExplicitMentionsOnly {
		mentions = parseRippleMentions("", req.Mentions)
	} else {
		mentions = parseRippleMentions(body, req.Mentions)
	}
	// Restrict @all to coordinator/user/system so workers cannot fan-out wake everyone uncontrollably.
	if authorKind == state.RippleAuthorWorker {
		filtered := make([]string, 0, len(mentions))
		sawAll := false
		for _, m := range mentions {
			if m == "all" {
				sawAll = true
				continue
			}
			filtered = append(filtered, m)
		}
		if sawAll {
			hasCoord := false
			for _, m := range filtered {
				if m == "coordinator" {
					hasCoord = true
					break
				}
			}
			if !hasCoord {
				filtered = append(filtered, "coordinator")
			}
		}
		mentions = filtered
	}

	hop := req.Hop
	if authorKind == state.RippleAuthorWorker {
		// Derive causal hop from the previous post if not explicitly set.
		if hop == 0 {
			if prev, err := h.store.LatestRipplePost(r.ID); err == nil && prev != nil && prev.AuthorKind == state.RippleAuthorWorker {
				hop = prev.Hop + 1
			}
		}
	} else {
		// Human or coordinator posts reset the worker-to-worker ping-pong counter.
		hop = 0
	}

	post, err := h.store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       r.BotID,
		AuthorKind:  authorKind,
		AuthorID:    authorID,
		AuthorAlias: authorAlias,
		Mentions:    mentions,
		Kind:        postKind,
		Body:        body,
		Attachments: req.Attachments,
		Hop:         hop,
	})
	if err != nil {
		return nil, err
	}

	// Advance the author's read cursor only when no unread posts by other authors
	// sit between the author's previous cursor and this new post, using field-scoped
	// monotonic updates so concurrent status/worktree mutations are never clobbered.
	if authorKind == state.RippleAuthorWorker && authorID != "" {
		if t, found, _ := h.store.GetBotTask(authorID); found && post.Seq > t.LastReadSeq {
			hasUnreadOther := false
			if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, authorID, 1); pErr == nil && len(pend) > 0 {
				hasUnreadOther = true
			}
			if !hasUnreadOther {
				if between, bErr := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: t.LastReadSeq, Limit: 50}); bErr == nil {
					for _, bp := range between {
						if bp.Seq >= post.Seq {
							break
						}
						if bp.AuthorID != authorID {
							hasUnreadOther = true
							break
						}
					}
				}
			}
			if !hasUnreadOther {
				_ = h.store.UpdateBotTaskLastReadSeq(authorID, post.Seq)
			}
		}
	} else if authorKind == state.RippleAuthorCoordinator && post.Seq > r.CoordinatorReadSeq {
		hasUnreadOther := false
		if between, bErr := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: r.CoordinatorReadSeq, Limit: 50}); bErr == nil {
			for _, bp := range between {
				if bp.Seq >= post.Seq {
					break
				}
				if bp.AuthorKind != state.RippleAuthorCoordinator {
					hasUnreadOther = true
					break
				}
			}
		}
		if !hasUnreadOther {
			if fresh, found, ferr := h.store.GetRipple(r.ID); ferr == nil && found && post.Seq > fresh.CoordinatorReadSeq {
				fresh.CoordinatorReadSeq = post.Seq
				_ = h.store.UpdateRipple(fresh)
				r = fresh
			}
		}
	}

	h.broadcast(Event{
		Type:    "ripple_post",
		BotID:   r.BotID,
		Payload: post,
	})
	h.broadcastRippleUpdated(r.ID)

	if !req.SuppressWake && r.Status == state.RippleStatusActive {
		h.routeRipplePostWakeups(ctx, r, post)
	}
	return &post, nil
}

func (h *Hub) routeRipplePostWakeups(ctx context.Context, r state.Ripple, post state.RipplePost) {
	if len(post.Mentions) == 0 && post.AuthorKind != state.RippleAuthorUser {
		return
	}

	// Guardrail: worker ping-pong loop or turn budget reached -> escalate to coordinator instead of waking workers.
	budgetExceeded := r.MaxTurns > 0 && r.TotalTurns >= r.MaxTurns
	hopExceeded := post.AuthorKind == state.RippleAuthorWorker && post.Hop >= maxRipplePingPongHop
	if budgetExceeded || hopExceeded {
		reason := fmt.Sprintf("Ripple turn budget reached (%d/%d).", r.TotalTurns, r.MaxTurns)
		if hopExceeded {
			reason = fmt.Sprintf("Worker-to-worker ping-pong limit reached (%d hops).", post.Hop)
		}
		if post.AuthorKind != state.RippleAuthorSystem {
			sysPost, err := h.store.AppendRipplePost(state.RipplePost{
				RippleID:    r.ID,
				BotID:       r.BotID,
				AuthorKind:  state.RippleAuthorSystem,
				AuthorID:    "system",
				AuthorAlias: "system",
				Mentions:    []string{"coordinator"},
				Kind:        state.RipplePostKindSystem,
				Body:        fmt.Sprintf("@coordinator %s Pausing automatic worker wakeups; please review the board and decide next steps.", reason),
			})
			if err == nil {
				h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: sysPost})
				h.wakeRippleCoordinator(r, sysPost)
			}
		}
		return
	}

	members, err := h.store.ListRippleMembers(r.ID)
	if err != nil {
		return
	}

	mentionSet := make(map[string]bool, len(post.Mentions))
	for _, m := range post.Mentions {
		mentionSet[strings.ToLower(m)] = true
	}

	wakeAll := mentionSet["all"]
	wakeCoord := mentionSet["coordinator"] || (post.AuthorKind == state.RippleAuthorUser && len(post.Mentions) == 0)

	wokenTaskIDs := make(map[string]bool)
	for _, m := range members {
		if state.IsTaskTerminalStatus(m.Status) {
			continue
		}
		if m.Status == state.TaskStatusPausedQuota && post.AuthorKind == state.RippleAuthorSystem {
			continue
		}
		if m.ID == post.AuthorID || strings.EqualFold(m.Alias, post.AuthorAlias) {
			continue
		}
		matched := wakeAll ||
			mentionSet[strings.ToLower(m.Alias)] ||
			(m.GroupName != "" && mentionSet[strings.ToLower(m.GroupName)])
		if !matched || wokenTaskIDs[m.ID] {
			continue
		}
		wokenTaskIDs[m.ID] = true

		// Never advance m.LastReadSeq before consumption: enqueue a durable
		// pending delivery and wake the worker (which advances LastReadSeq only
		// after completing its turn). For quota-paused members, enqueue durably
		// without waking until the coordinator switches their model/harness.
		if m.Status == state.TaskStatusPausedQuota {
			if _, err := h.store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    m.ID,
				Source:      "ripple:" + r.ID,
				BoardSeq:    post.Seq,
				PayloadJSON: "{}",
			}); err != nil {
				log.Printf("[ripple] enqueue paused member @%s (task=%s) failed: %v", m.Alias, m.ID, err)
			}
			continue
		}
		if err := h.enqueueRippleTaskDeliveryAndWake(ctx, m.ID, r.ID, post.Seq); err != nil {
			log.Printf("[ripple] wake member @%s (task=%s) failed: %v", m.Alias, m.ID, err)
		}
	}

	if wakeCoord && post.AuthorKind != state.RippleAuthorCoordinator {
		h.wakeRippleCoordinator(r, post)
	}
}

func (h *Hub) buildRippleUnreadDigest(r state.Ripple, afterSeq, upToSeq int64) string {
	return h.buildRippleUnreadDigestForMember(r, afterSeq, upToSeq, "")
}

func (h *Hub) buildRippleUnreadDigestForMember(r state.Ripple, afterSeq, upToSeq int64, selfTaskID string) string {
	posts, err := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: afterSeq, Limit: 50})
	if err != nil || len(posts) == 0 {
		return fmt.Sprintf("[Ripple %s board update #%d] Check the board (`pebble ripple read --id %s`) and respond via `pebble ripple post --id %s --body \"...\"`.", r.ID, upToSeq, r.ID, r.ID)
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("[Ripple Board Updates: %s (id=%s)]", r.Title, r.ID))
	included := 0
	for _, p := range posts {
		if p.Seq > upToSeq {
			break
		}
		if selfTaskID != "" && p.AuthorID == selfTaskID {
			continue
		}
		mStr := ""
		if len(p.Mentions) > 0 {
			var tags []string
			for _, m := range p.Mentions {
				tags = append(tags, "@"+m)
			}
			mStr = " -> " + strings.Join(tags, " ")
		}
		lines = append(lines, fmt.Sprintf("#%d [@%s%s | %s]:\n%s", p.Seq, p.AuthorAlias, mStr, p.Kind, truncateRunes(strings.TrimSpace(p.Body), 2000)))
		included++
	}
	if included == 0 {
		return fmt.Sprintf("[Ripple %s board update #%d] Check the board (`pebble ripple read --id %s`) and respond via `pebble ripple post --id %s --body \"...\"`.", r.ID, upToSeq, r.ID, r.ID)
	}
	lines = append(lines, fmt.Sprintf("Respond on the board via `pebble ripple post --id %s --body \"...\"` mentioning `@coordinator` or the relevant teammate.", r.ID))
	return strings.Join(lines, "\n\n")
}

func (h *Hub) wakeRippleCoordinator(r state.Ripple, latest state.RipplePost) {
	if h.IsDraining() {
		return
	}
	if fresh, found, ferr := h.store.GetRipple(r.ID); ferr == nil && found && fresh.CoordinatorReadSeq > r.CoordinatorReadSeq {
		r.CoordinatorReadSeq = fresh.CoordinatorReadSeq
	}
	digest := h.buildRippleUnreadDigest(r, r.CoordinatorReadSeq, latest.Seq)
	coordinatorPrompt := fmt.Sprintf(
		"%s\n\n[Coordinator Reminder: You are coordinating Ripple %s (%s). Review board updates, inspect diffs (`pebble ripple diff --id %s --alias <worker>`), delegate follow-ups or verification on the board (`pebble ripple post --id %s --body \"...\"`), land verified worktrees (`pebble ripple land --id %s --alias <worker> --remove-worktree`), and close the Ripple (`pebble ripple close --id %s --cleanup-worktrees`) before reporting to the user via `send_message`.]",
		digest, r.ID, r.Title, r.ID, r.ID, r.ID, r.ID,
	)
	if _, err := h.SendAsync(r.BotID, coordinatorPrompt, SendOptions{Source: "ripple:" + r.ID}); err != nil {
		log.Printf("[ripple] wake coordinator bot=%s for ripple=%s failed: %v", r.BotID, r.ID, err)
		return
	}
	if cur, ok, err := h.store.GetRipple(r.ID); err == nil && ok {
		if latest.Seq > cur.CoordinatorReadSeq {
			cur.CoordinatorReadSeq = latest.Seq
			_ = h.store.UpdateRipple(cur)
		}
	} else if latest.Seq > r.CoordinatorReadSeq {
		r.CoordinatorReadSeq = latest.Seq
		_ = h.store.UpdateRipple(r)
	}
}

// GetRippleMemberDiff returns the git diff for a named member in a Ripple.
func (h *Hub) GetRippleMemberDiff(ctx context.Context, rippleID, alias string) (*TaskDiffResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	member, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
	}
	return h.GetTaskDiff(ctx, member.ID)
}

// SwitchRippleMemberModel switches a waiting or quota-paused member onto a new model (and optionally harness).
func (h *Hub) SwitchRippleMemberModel(ctx context.Context, rippleID, alias string, req RippleModelSwitchRequest) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	member, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
	}

	newHarness := strings.TrimSpace(req.Harness)
	newModel := strings.TrimSpace(req.Model)
	if newHarness == "" && newModel == "" {
		return nil, errors.New("harness or model is required")
	}
	remote := isRemoteAgentTask(member.Kind, member.DeviceID)
	if newHarness != "" && !remote {
		if _, err := h.registry.Get(newHarness); err != nil {
			return nil, err
		}
	}

	// Pre-compute hub default model for newHarness outside tasksMu to preserve lock ordering.
	defaultModelForNewHarness := ""
	if newHarness != "" && newModel == "" {
		h.lanesMu.RLock()
		if h.cfg != nil {
			defaultModelForNewHarness = h.cfg.DefaultModelFor(newHarness)
		}
		h.lanesMu.RUnlock()
	}

	var (
		prevHarness string
		prevModel   string
		wasPaused   bool
	)
	for {
		h.tasksMu.Lock()
		if op := h.taskOps[member.ID]; op != "" {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("cannot switch model while %s is in progress", op)
		}
		fresh, found, gerr := h.store.GetBotTask(member.ID)
		if gerr != nil {
			h.tasksMu.Unlock()
			return nil, gerr
		}
		if !found {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
		}
		member = fresh
		if member.Status != state.TaskStatusWaiting && member.Status != state.TaskStatusPausedQuota {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("member @%s must be waiting or paused_quota to switch model (current: %s)", member.Alias, member.Status)
		}
		if run, active := h.taskRuns[member.ID]; active {
			waitDone := run.done
			h.tasksMu.Unlock()
			timer := time.NewTimer(5 * time.Second)
			select {
			case <-waitDone:
				timer.Stop()
				continue
			case <-timer.C:
				return nil, fmt.Errorf("member @%s is currently running; wait until it is waiting or paused_quota", member.Alias)
			}
		}

		prevHarness, prevModel = member.Harness, member.Model
		if newHarness != "" && newHarness != member.Harness {
			h.switchTaskHarnessBinding(&member, prevHarness, prevModel, newHarness)
			if newModel == "" {
				// Do not carry a stale model from the previous harness across harnesses;
				// restore the new harness's last bound model if available, otherwise fall back to hub default.
				member.Model = defaultModelForNewHarness
				if incoming, found, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, member.ID, newHarness); err == nil && found && strings.TrimSpace(incoming.LastModel) != "" {
					member.Model = strings.TrimSpace(incoming.LastModel)
				}
			}
		}
		if newModel != "" {
			member.Model = newModel
		}

		wasPaused = member.Status == state.TaskStatusPausedQuota
		member.Status = state.TaskStatusWaiting
		member.Error = ""
		if err := h.store.UpdateBotTask(member); err != nil {
			h.tasksMu.Unlock()
			return nil, err
		}
		h.tasksMu.Unlock()
		break
	}

	if remote {
		h.evictRemoteBridge(member.ID)
	}

	reasonSuffix := ""
	if strings.TrimSpace(req.Reason) != "" {
		reasonSuffix = " (" + strings.TrimSpace(req.Reason) + ")"
	}
	sysPost, err := h.store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       r.BotID,
		AuthorKind:  state.RippleAuthorSystem,
		AuthorID:    "system",
		AuthorAlias: "system",
		Mentions:    []string{member.Alias},
		Kind:        state.RipplePostKindSystem,
		Body:        fmt.Sprintf("Switched @%s from `%s/%s` to `%s/%s`%s.", member.Alias, prevHarness, prevModel, member.Harness, member.Model, reasonSuffix),
	})
	if err == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: sysPost})
	}
	h.broadcast(Event{Type: "task_updated", BotID: member.BotID, Payload: member})
	h.broadcastRippleUpdated(r.ID)

	shouldResume := wasPaused
	if req.Resume != nil {
		shouldResume = *req.Resume
	}
	if shouldResume && r.Status == state.RippleStatusActive {
		if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, member.ID, 1); pErr == nil && len(pend) > 0 {
			if updated, err := h.wakeTaskForDeliveries(ctx, member.ID); err == nil && updated != nil {
				member = *updated
			}
		} else {
			msg := fmt.Sprintf("You have been moved to `%s/%s`%s. Resume your pending work and report on the board when ready.", member.Harness, member.Model, reasonSuffix)
			if updated, err := h.SendToTask(ctx, member.ID, msg); err == nil && updated != nil {
				member = *updated
			}
		}
	}
	return &member, nil
}

func (h *Hub) completeRippleMemberAfterWorktreeRemoval(taskID, rippleID string) {
	if h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	var completed *state.BotTask
	h.tasksMu.Lock()
	if cur, found, gerr := h.store.GetBotTask(taskID); gerr == nil && found &&
		(cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusPausedQuota) {
		cur.Status = state.TaskStatusCompleted
		cur.Error = ""
		if cur.FinishedAt == "" {
			cur.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		_ = h.store.UpdateBotTask(cur)
		completed = &cur
	}
	h.tasksMu.Unlock()
	if completed != nil {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, completed.ID)
		_, _ = h.store.AppendBotTaskEvent(completed.ID, completed.BotID, state.TaskEventStatus, map[string]any{
			"status": state.TaskStatusCompleted,
		})
		h.broadcast(Event{
			Type:    "task_completed",
			BotID:   completed.BotID,
			Payload: *completed,
		})
		if strings.TrimSpace(rippleID) != "" {
			h.broadcastRippleUpdated(rippleID)
		}
	}
}

// LandRippleMember applies a Ripple member's isolated worktree changes into the main workspace
// (or the Ripple's target branch integration worktree when configured).
func (h *Hub) LandRippleMember(ctx context.Context, rippleID, alias string, removeWorktree bool) (*TaskLandResult, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	member, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
	}
	res, landErr := h.LandTask(ctx, member.ID, removeWorktree)

	// LandTask already transitions idle/paused Ripple members to completed when removeWorktree=true;
	// keep this call idempotent as a belt-and-suspenders guard.
	if landErr == nil && removeWorktree {
		h.completeRippleMemberAfterWorktreeRemoval(member.ID, r.ID)
	}

	var body string
	if landErr != nil {
		body = fmt.Sprintf("Failed to land @%s changes: %v", member.Alias, landErr)
	} else if res.Clean {
		body = fmt.Sprintf("Landed @%s (no file changes).", member.Alias)
	} else {
		body = fmt.Sprintf("Landed @%s (%d files: `%s`)", member.Alias, len(res.AppliedFiles), strings.Join(res.AppliedFiles, "`, `"))
		if res.TargetBranch != "" {
			if res.CommitSHA != "" {
				shortSHA := res.CommitSHA
				if len(shortSHA) > 12 {
					shortSHA = shortSHA[:12]
				}
				body += fmt.Sprintf(" onto branch `%s` (commit `%s`)", res.TargetBranch, shortSHA)
			} else {
				body += fmt.Sprintf(" onto branch `%s`", res.TargetBranch)
			}
		}
		body += "."
	}
	post, pErr := h.store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       r.BotID,
		AuthorKind:  state.RippleAuthorSystem,
		AuthorID:    "system",
		AuthorAlias: "system",
		Kind:        state.RipplePostKindSystem,
		Body:        body,
	})
	if pErr == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
	}
	h.broadcastRippleUpdated(r.ID)
	return res, landErr
}

// RetireRippleMember permanently retires a Ripple member, guarding against unlanded worktree edits unless force=true.
func (h *Hub) RetireRippleMember(ctx context.Context, rippleID, alias string, force bool) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r, ok, err := h.store.GetRipple(strings.TrimSpace(rippleID))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ripple %q not found: %w", rippleID, state.ErrRippleNotFound)
	}
	member, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
	}

	releaseOp, err := h.AcquireTaskOp(member.ID, "retire", false)
	if err != nil {
		return nil, err
	}
	defer releaseOp()

	// Re-read fresh member state under exclusive retire op.
	if fresh, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found {
		member = fresh
	}

	// Stop any actively running member BEFORE checking unlanded worktree diffs
	// to eliminate TOCTOU races between a running writer and the diff check.
	if !state.IsTaskTerminalStatus(member.Status) &&
		member.Status != state.TaskStatusWaiting &&
		member.Status != state.TaskStatusPausedQuota {
		if cancelled, cerr := h.CancelTask(member.ID); cerr == nil && cancelled != nil {
			member = *cancelled
		}
		h.waitTaskRunStopped(member.ID, 5*time.Second)
		if fresh, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found {
			member = fresh
		}
	}

	if !force && !isRemoteAgentTask(member.Kind, member.DeviceID) &&
		member.Isolation == state.TaskIsolationWorktree && member.WorktreePath != "" {
		// Refresh checkpoint from the live worktree so post-turn edits are never missed;
		// fail closed if either checkpointing or diffing errors.
		if ckptErr := h.captureTaskCheckpoint(ctx, &member); ckptErr != nil {
			return nil, fmt.Errorf("failed to inspect worktree changes for @%s before retire (pass force=true to override): %w", member.Alias, ckptErr)
		}
		diff, derr := h.GetTaskDiff(ctx, member.ID)
		if derr != nil {
			return nil, fmt.Errorf("failed to inspect worktree changes for @%s before retire (pass force=true to override): %w", member.Alias, derr)
		}
		if len(diff.Files) > 0 {
			filePaths := make([]string, 0, len(diff.Files))
			for _, f := range diff.Files {
				if f.Path != "" {
					filePaths = append(filePaths, f.Path)
				}
			}
			return nil, &UnlandedWorktreeChangesError{
				Alias:  member.Alias,
				Branch: member.WorktreeBranch,
				Files:  filePaths,
			}
		}
	}

	if !state.IsTaskTerminalStatus(member.Status) {
		h.tasksMu.Lock()
		if cur, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found && !state.IsTaskTerminalStatus(cur.Status) {
			cur.Status = state.TaskStatusCompleted
			if cur.FinishedAt == "" {
				cur.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			_ = h.store.UpdateBotTask(cur)
			member = cur
		}
		h.tasksMu.Unlock()
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
		_, _ = h.store.AppendBotTaskEvent(member.ID, member.BotID, state.TaskEventStatus, map[string]any{
			"status": member.Status,
		})
		h.broadcast(Event{Type: "task_completed", BotID: member.BotID, Payload: member})
	} else {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
	}

	if isRemoteAgentTask(member.Kind, member.DeviceID) {
		h.removeRemoteBridge(member.ID)
	}

	// Release retire op before invoking RollbackTask (which acquires exclusive "rollback" op).
	releaseOp()

	if !isRemoteAgentTask(member.Kind, member.DeviceID) &&
		(member.WorktreePath != "" || member.WorktreeBranch != "" ||
			(member.Isolation == state.TaskIsolationWorktree && member.CheckpointRef != "")) {
		if _, rbErr := h.RollbackTask(ctx, member.ID, true); rbErr != nil {
			return nil, fmt.Errorf("remove worktree for @%s: %w", member.Alias, rbErr)
		}
		if latest, found, _ := h.store.GetBotTask(member.ID); found {
			member = latest
		}
	}

	post, pErr := h.store.AppendRipplePost(state.RipplePost{
		RippleID:    r.ID,
		BotID:       r.BotID,
		AuthorKind:  state.RippleAuthorSystem,
		AuthorID:    "system",
		AuthorAlias: "system",
		Kind:        state.RipplePostKindSystem,
		Body:        fmt.Sprintf("Retired @%s.", member.Alias),
	})
	if pErr == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
	}
	h.broadcastRippleUpdated(r.ID)
	return &member, nil
}

// --- Internal helpers called from tasks.go and hub.go ---

func (h *Hub) shouldRippleMemberWait(rippleID string) bool {
	if h.store == nil || strings.TrimSpace(rippleID) == "" {
		return false
	}
	r, ok, err := h.store.GetRipple(rippleID)
	if err != nil || !ok {
		return false
	}
	return !state.IsRippleTerminalStatus(r.Status)
}

func (h *Hub) pauseRippleTaskForQuota(task *state.BotTask, errMsg string) {
	h.tasksMu.Lock()
	if cur, ok, _ := h.store.GetBotTask(task.ID); ok && cur.Status == state.TaskStatusCancelled {
		h.tasksMu.Unlock()
		return
	}
	task.Status = state.TaskStatusPausedQuota
	task.Error = errMsg
	_ = h.store.UpdateBotTask(*task)
	h.tasksMu.Unlock()
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{
		"error": errMsg,
		"code":  "quota_paused",
	})
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{
		"status": state.TaskStatusPausedQuota,
	})
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: *task})
	_, _ = h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{
		AuthorKind:           state.RippleAuthorSystem,
		AuthorID:             "system",
		AuthorAlias:          "system",
		Kind:                 state.RipplePostKindSystem,
		Mentions:             []string{"coordinator"},
		ExplicitMentionsOnly: true,
		Body:                 fmt.Sprintf("@coordinator Member @%s paused due to model quota/rate limit (`%s/%s`): %s\nSwitch its model or harness (`pebble ripple model --id %s --alias %s --model <model>`) to resume.", task.Alias, task.Harness, task.Model, firstLineSummary(errMsg, 180), task.RippleID, task.Alias),
	})
}

func (h *Hub) notifyRippleWorkerFailed(task state.BotTask, errMsg string) {
	_, _ = h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{
		AuthorKind:           state.RippleAuthorSystem,
		AuthorID:             "system",
		AuthorAlias:          "system",
		Kind:                 state.RipplePostKindSystem,
		Mentions:             []string{"coordinator"},
		ExplicitMentionsOnly: true,
		Body:                 fmt.Sprintf("@coordinator Member @%s failed: %s", task.Alias, firstLineSummary(errMsg, 200)),
	})
}

func (h *Hub) maybeAutoPostRippleWorkerOutput(task state.BotTask, output string, turnStartedAt time.Time) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" || h.store == nil {
		return
	}
	// Check whether this member already posted on the board since turnStartedAt.
	posts, err := h.store.ListRipplePosts(task.RippleID, state.RipplePostFilter{AfterSeq: 0, Limit: 200})
	if err == nil {
		for i := len(posts) - 1; i >= 0; i-- {
			p := posts[i]
			if p.AuthorID == task.ID {
				if ts, perr := time.Parse(time.RFC3339Nano, p.CreatedAt); perr == nil && !ts.Before(turnStartedAt) {
					return // worker explicitly posted during this turn
				}
				break
			}
		}
	}
	body := trimmed
	if len(parseRippleMentions(body, nil)) == 0 {
		body = "@coordinator " + body
	}
	_, _ = h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    task.ID,
		AuthorAlias: task.Alias,
		Kind:        state.RipplePostKindUpdate,
		Body:        truncateRunes(body, 4000),
	})
}

func (h *Hub) startRippleWatchdog() {
	if h.store == nil {
		return
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		ticker := time.NewTicker(defaultWatchdogTick)
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.checkStalledRipples()
			}
		}
	}()
}

// checkStalledRipples inspects active ripples and nudges the coordinator once if all members are idle past stallTimeoutSec.
func (h *Hub) checkStalledRipples() {
	now := time.Now().UTC()
	if h.nowFunc != nil {
		now = h.nowFunc().UTC()
	}
	h.checkStalledRipplesAt(now)
}

func (h *Hub) checkStalledRipplesAt(now time.Time) {
	if h.isClosed() || h.store == nil || h.IsDraining() {
		return
	}
	active, err := h.store.ListRipples("", state.RippleListFilter{Status: state.RippleStatusActive, Limit: 50})
	if err != nil || len(active) == 0 {
		return
	}
	now = now.UTC()
	for _, r := range active {
		if _, botExists := h.GetBot(r.BotID); !botExists {
			cancelled := state.RippleStatusCancelled
			_, _ = h.UpdateRipple(context.Background(), r.ID, RippleUpdateRequest{
				Status:           &cancelled,
				Summary:          "Ripple cancelled automatically because owning bot no longer exists.",
				CleanupWorktrees: true,
			})
			h.rippleMu.Lock()
			delete(h.rippleStallNotified, r.ID)
			h.rippleMu.Unlock()
			continue
		}
		timeoutSec := r.StallTimeoutSec
		if timeoutSec <= 0 {
			timeoutSec = state.DefaultRippleStallTimeoutSec
		}
		hydrated := h.hydrateRipple(r, false)
		if hydrated.ActiveCount > 0 || (hydrated.WaitingCount == 0 && hydrated.PausedCount == 0) {
			continue
		}
		if hydrated.LatestPost == nil {
			continue
		}
		lastSeq := hydrated.LatestPost.Seq
		h.rippleMu.Lock()
		alreadyNotified := h.rippleStallNotified[r.ID] >= lastSeq
		h.rippleMu.Unlock()
		if alreadyNotified {
			continue
		}
		lastTime, err := time.Parse(time.RFC3339Nano, hydrated.LatestPost.CreatedAt)
		if err != nil {
			continue
		}
		if now.Sub(lastTime) < time.Duration(timeoutSec)*time.Second {
			continue
		}
		// Avoid waking coordinator if the bot's main lane is already actively working.
		if h.isBotLaneBusy(r.BotID) {
			continue
		}
		h.rippleMu.Lock()
		if h.rippleStallNotified[r.ID] >= lastSeq {
			h.rippleMu.Unlock()
			continue
		}
		h.rippleStallNotified[r.ID] = lastSeq
		h.rippleMu.Unlock()
		post, perr := h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{
			AuthorKind:  state.RippleAuthorSystem,
			AuthorID:    "system",
			AuthorAlias: "system",
			Kind:        state.RipplePostKindSystem,
			Mentions:    []string{"coordinator"},
			Body:        fmt.Sprintf("@coordinator Watchdog notice: all %d active member(s) in Ripple **%s** have been idle for %ds (%d waiting, %d paused). Review progress, assign next steps, or close the Ripple.", hydrated.WaitingCount+hydrated.PausedCount, r.Title, timeoutSec, hydrated.WaitingCount, hydrated.PausedCount),
		})
		if perr == nil && post != nil {
			// Record the newly appended stall post seq so the watchdog fires at most once
			// until genuine new activity advances the board beyond post.Seq.
			h.rippleMu.Lock()
			if post.Seq > h.rippleStallNotified[r.ID] {
				h.rippleStallNotified[r.ID] = post.Seq
			}
			h.rippleMu.Unlock()
		}
	}
}

func (h *Hub) cleanupBotRipplesAndWorktrees(botID, botWorkspace string) {
	if h.store == nil || strings.TrimSpace(botID) == "" {
		return
	}
	ctx := context.Background()

	// 1. Cancel any active/paused Ripples for botID and remove temporary integration
	//    worktree directories while preserving any user TargetBranch.
	if ripples, err := h.store.ListRipples(botID, state.RippleListFilter{Limit: 200}); err == nil {
		for _, r := range ripples {
			if !state.IsRippleTerminalStatus(r.Status) {
				cancelled := state.RippleStatusCancelled
				_, _ = h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{
					Status:  &cancelled,
					Summary: "Bot deleted.",
				})
			} else if strings.TrimSpace(r.TargetWorktreePath) != "" {
				if cerr := h.CleanupRippleTargetWorktree(ctx, r.RepoRoot, r.TargetWorktreePath); cerr == nil {
					r.TargetWorktreePath = ""
					_ = h.store.UpdateRipple(r)
				}
			}
			h.rippleMu.Lock()
			delete(h.rippleStallNotified, r.ID)
			h.rippleMu.Unlock()
		}
	}

	// 2. Cancel/settle any remaining non-terminal tasks (including standalone waiting/paused_quota tasks).
	for _, st := range []string{
		state.TaskStatusQueued,
		state.TaskStatusRunning,
		state.TaskStatusWaiting,
		state.TaskStatusPausedQuota,
		state.TaskStatusWaitingApproval,
		state.TaskStatusWaitingQuestion,
		state.TaskStatusWaitingTakeover,
	} {
		tasks, err := h.store.ListBotTasks(botID, state.TaskListFilter{Status: st, Limit: 200})
		if err != nil {
			continue
		}
		for _, t := range tasks {
			_, _ = h.CancelTask(t.ID)
			h.waitTaskRunStopped(t.ID, 5*time.Second)
		}
	}

	// 3. Prune clean worktrees, terminal temp_dirs, branches, and current-isolation hidden refs
	//    belonging to botID while preserving any dirty git worktrees.
	var extraRepos []string
	if ws := strings.TrimSpace(botWorkspace); ws != "" {
		extraRepos = append(extraRepos, ws)
	}
	_, _ = h.pruneWorktreesInternal(ctx, WorktreePruneRequest{
		BotID:        botID,
		IncludeDirty: false,
	}, worktreePruneOpts{
		now:        h.now().UTC(),
		extraRepos: extraRepos,
	})
}

func buildCoordinatorDirectivePrompt(r state.Ripple, userGoal string) string {
	return strings.Join([]string{
		fmt.Sprintf("[Ripple Coordinator Mode Active — %s (id=%s)]", r.Title, r.ID),
		"You are the Coordinator for this Ripple. Do NOT directly edit implementation files or run lengthy builds in the main session—keep this main conversation responsive to the user while your sub-sessions execute in parallel.",
		"Workflow:",
		fmt.Sprintf("1. Inspect the scope briefly, then add named members via `pebble ripple add --id %s --alias <name> --role worker --brief \"...\"` (workers default to isolated git worktrees when the project workdir is a git repo; pass `--isolation current` for read-only research; use `--harness` / `--model` to mix models).", r.ID),
		fmt.Sprintf("2. Pair implementation workers with an independent verifier (`pebble ripple add --id %s --alias verifier --role verifier --brief \"...\"`, ideally on a different model/harness when available) that inspects `pebble ripple diff --id %s --alias <worker>` and runs real tests inside each worker's `worktreePath`.", r.ID, r.ID),
		fmt.Sprintf("3. Coordinate publicly on the board with `pebble ripple post --id %s --body \"@alias ...\"` and read updates via `pebble ripple read --id %s`.", r.ID, r.ID),
		fmt.Sprintf("4. Once verified, land each worktree safely with `pebble ripple land --id %s --alias <name> --remove-worktree`, then close with `pebble ripple close --id %s --cleanup-worktrees --summary \"...\"` and deliver the final report via `send_message`.", r.ID, r.ID),
		"See `.agents/skills/pebble-ripple/SKILL.md` for full coordinator guidelines.",
		"",
		"User task:",
		userGoal,
	}, "\n")
}

// ListActiveRippleMentions returns @alias mention candidates for any active Ripple on botID.
func (h *Hub) ListActiveRippleMentions(botID string) []MentionCandidate {
	if h.store == nil {
		return nil
	}
	ripples, err := h.store.ListRipples(botID, state.RippleListFilter{Status: state.RippleStatusActive, Limit: 5})
	if err != nil || len(ripples) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []MentionCandidate
	for _, r := range ripples {
		members, err := h.store.ListRippleMembers(r.ID)
		if err != nil {
			continue
		}
		for _, m := range members {
			if state.IsTaskTerminalStatus(m.Status) || m.Alias == "" || seen[m.Alias] {
				continue
			}
			seen[m.Alias] = true
			desc := fmt.Sprintf("Ripple %s (%s · %s)", r.Title, m.Role, m.Status)
			if m.Model != "" {
				desc = fmt.Sprintf("Ripple %s (%s · %s · %s)", r.Title, m.Role, m.Harness, m.Model)
			}
			out = append(out, MentionCandidate{
				Kind:        "member",
				Value:       m.Alias,
				Label:       "@" + m.Alias,
				Description: desc,
			})
		}
	}
	return out
}

func (h *Hub) findActiveRippleMember(botID, alias string) (state.BotTask, bool) {
	if h.store == nil || strings.TrimSpace(alias) == "" {
		return state.BotTask{}, false
	}
	ripples, err := h.store.ListRipples(botID, state.RippleListFilter{Status: state.RippleStatusActive, Limit: 5})
	if err != nil {
		return state.BotTask{}, false
	}
	for _, r := range ripples {
		if m, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias); err == nil && ok && !state.IsTaskTerminalStatus(m.Status) {
			return m, true
		}
	}
	return state.BotTask{}, false
}

func (h *Hub) formatBotRipplesStatus(botID string) string {
	if h.store == nil {
		return "No ripples found."
	}
	ripples, err := h.ListRipples(botID, state.RippleListFilter{Limit: 10})
	if err != nil || len(ripples) == 0 {
		return "No ripples yet. Start one with `/ripple <task>`."
	}
	var lines []string
	for _, r := range ripples {
		lines = append(lines, fmt.Sprintf("- %s (%s) [%s] · active=%d waiting=%d retired=%d · posts=%d · $%.4f",
			r.Title, r.ID, r.Status, r.ActiveCount, r.WaitingCount, r.RetiredCount, r.PostCount, r.TotalCostUSD))
	}
	return strings.Join(lines, "\n")
}

// ResolveRippleWorktreeDefault reports the default isolation for a role.
func ResolveRippleWorktreeDefault(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case state.TaskRoleVerifier, state.TaskRoleReviewer:
		return state.TaskIsolationCurrent
	default:
		return state.TaskIsolationWorktree
	}
}
