package hub

import (
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

const (
	maxRipplePingPongHop = 12
	defaultWatchdogTick  = 15 * time.Second
)

var (
	rippleAliasRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)
	rippleMentionRe = regexp.MustCompile(`(?:^|[^a-zA-Z0-9_@.-])@([a-zA-Z0-9][a-zA-Z0-9_-]{0,23})`)
)

// RippleCreateRequest starts a new Ripple collaborative group under a Bot.
type RippleCreateRequest struct {
	BotID           string `json:"botId"`
	Title           string `json:"title,omitempty"`
	Goal            string `json:"goal"`
	MaxTurns        int    `json:"maxTurns,omitempty"`
	StallTimeoutSec int    `json:"stallTimeoutSec,omitempty"`
	OpenStage       *bool  `json:"openStage,omitempty"` // default true
}

// RippleUpdateRequest updates a Ripple's metadata or lifecycle status.
type RippleUpdateRequest struct {
	Title            *string `json:"title,omitempty"`
	Goal             *string `json:"goal,omitempty"`
	Status           *string `json:"status,omitempty"` // active | paused | completed | cancelled
	Summary          string  `json:"summary,omitempty"`
	CleanupWorktrees bool    `json:"cleanupWorktrees,omitempty"`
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
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	if _, ok := h.GetBot(botID); !ok {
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
	created, err := h.store.CreateRipple(state.Ripple{
		BotID:           botID,
		Title:           title,
		Goal:            goal,
		Status:          state.RippleStatusActive,
		MaxTurns:        req.MaxTurns,
		StallTimeoutSec: req.StallTimeoutSec,
	})
	if err != nil {
		return nil, err
	}

	_, _ = h.store.AppendRipplePost(state.RipplePost{
		RippleID:    created.ID,
		BotID:       botID,
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Kind:        state.RipplePostKindBrief,
		Body:        fmt.Sprintf("Started Ripple **%s**\n\nGoal: %s", created.Title, created.Goal),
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

	closing := false
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		switch st {
		case state.RippleStatusActive, state.RippleStatusPaused, state.RippleStatusCompleted, state.RippleStatusCancelled:
			if state.IsRippleTerminalStatus(st) && !state.IsRippleTerminalStatus(r.Status) {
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

	if closing {
		members, _ := h.store.ListRippleMembers(r.ID)
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, m := range members {
			if state.IsTaskTerminalStatus(m.Status) {
				continue
			}
			if m.Status == state.TaskStatusWaiting || m.Status == state.TaskStatusPausedQuota {
				if r.Status == state.RippleStatusCancelled {
					m.Status = state.TaskStatusCancelled
				} else {
					m.Status = state.TaskStatusCompleted
				}
				m.FinishedAt = now
				_ = h.store.UpdateBotTask(m)
				_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, m.ID)
				_, _ = h.store.AppendBotTaskEvent(m.ID, m.BotID, state.TaskEventStatus, map[string]any{
					"status": m.Status,
				})
				h.broadcast(Event{
					Type:    "task_completed",
					BotID:   m.BotID,
					Payload: m,
				})
			} else {
				_, _ = h.CancelTask(m.ID)
				if req.CleanupWorktrees && m.WorktreePath != "" {
					h.waitTaskRunStopped(m.ID, 5*time.Second)
				}
			}
			if req.CleanupWorktrees && m.WorktreePath != "" {
				_, _ = h.RollbackTask(ctx, m.ID, true)
			}
		}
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

	// Ensure aliases do not collide with active/waiting members in this Ripple.
	existing, _ := h.store.ListRippleMembers(r.ID)
	taken := make(map[string]bool, len(existing))
	for _, m := range existing {
		if !state.IsTaskTerminalStatus(m.Status) && m.Alias != "" {
			taken[strings.ToLower(m.Alias)] = true
		}
	}
	for _, sp := range specs {
		if taken[sp.alias] {
			return nil, fmt.Errorf("member alias %q already exists in ripple %s", sp.alias, r.ID)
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

	isolation := strings.ToLower(strings.TrimSpace(req.Isolation))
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
			DeviceID:       req.DeviceID,
			WorkspaceID:    req.WorkspaceID,
			ProjectID:      req.ProjectID,
			FromRef:        req.FromRef,
			Isolation:      isolation,
			IncludeDirty:   includeDirty,
			RippleID:       r.ID,
			Alias:          sp.alias,
			Role:           role,
			GroupName:      sp.groupName,
			LastReadSeq:    briefPost.Seq,
			ForkedFrom:     forkFrom,
			Harness:        req.Harness,
			Model:          req.Model,
			PermissionMode: req.PermissionMode,
			Workdir:        req.Workdir,
			Delivery:       state.TaskDeliverySilent,
			TimeoutSec:     req.TimeoutSec,
		})
		if err != nil {
			return spawned, err
		}
		spawned = append(spawned, *task)
	}

	h.broadcastRippleUpdated(r.ID)
	return spawned, nil
}

func formatRippleMemberInitialPrompt(r state.Ripple, alias, role, brief, forkContext string) string {
	var parts []string
	parts = append(parts, fmt.Sprintf(
		"[Ripple Member Session]\nRipple: %s (id=%s)\nYour alias: @%s | Role: %s\nOverall goal: %s",
		r.Title, r.ID, alias, role, r.Goal,
	))
	parts = append(parts, strings.Join([]string{
		"Collaboration rules:",
		fmt.Sprintf("- All team communication happens on the shared Ripple board. Post updates, questions, diff summaries, or review results via `pebble ripple post --id %s --body \"...\"` (and read board history via `pebble ripple read --id %s`).", r.ID, r.ID),
		"- Mention teammates with `@alias` (for example `@verifier` or `@coordinator`) to wake them. Idle members sleep at zero token cost until mentioned.",
		"- Stay strictly within your assigned files/scope; do not silently touch another member's ownership.",
		"- When your step is complete (or blocked), post a concise report on the board mentioning `@verifier` or `@coordinator` and end your turn to wait for follow-up.",
	}, "\n"))
	if role == state.TaskRoleVerifier || role == state.TaskRoleReviewer {
		parts = append(parts, "Verification role note: independently inspect diffs (`pebble task diff --id <taskId>`), run real tests/checks, and report concrete pass/fail evidence. If fixes are needed, `@<worker>` directly on the board with exact findings; once clean, `@coordinator` for landing.")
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
	// sit between the author's previous cursor and this new post, so own-posts never
	// accidentally skip over unconsumed teammate mentions.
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
				h.tasksMu.Lock()
				if latestTask, ok, _ := h.store.GetBotTask(authorID); ok && post.Seq > latestTask.LastReadSeq {
					latestTask.LastReadSeq = post.Seq
					_ = h.store.UpdateBotTask(latestTask)
				}
				h.tasksMu.Unlock()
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
			r.CoordinatorReadSeq = post.Seq
			_ = h.store.UpdateRipple(r)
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
	digest := h.buildRippleUnreadDigest(r, r.CoordinatorReadSeq, latest.Seq)

	coordinatorPrompt := fmt.Sprintf(
		"%s\n\n[Coordinator Reminder: You are coordinating Ripple %s (%s). Review board updates, inspect diffs (`pebble task diff`), delegate follow-ups or verification on the board (`pebble ripple post --id %s --body \"...\"`), land verified worktrees (`pebble ripple land`), and close the Ripple (`pebble ripple close`) before reporting to the user via `send_message`.]",
		digest, r.ID, r.Title, r.ID,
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

	newHarness := strings.TrimSpace(req.Harness)
	newModel := strings.TrimSpace(req.Model)
	if newHarness == "" && newModel == "" {
		return nil, errors.New("harness or model is required")
	}

	h.tasksMu.Lock()
	member, ok, err := h.store.GetRippleMemberByAlias(r.ID, alias)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("member %q not found in ripple %s: %w", alias, r.ID, state.ErrTaskNotFound)
	}
	if member.Status != state.TaskStatusWaiting && member.Status != state.TaskStatusPausedQuota {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("member @%s must be waiting or paused_quota to switch model (current: %s)", member.Alias, member.Status)
	}

	prevHarness, prevModel := member.Harness, member.Model
	if newHarness != "" && newHarness != member.Harness {
		if !isRemoteAgentTask(member.Kind, member.DeviceID) {
			if _, err := h.registry.Get(newHarness); err != nil {
				h.tasksMu.Unlock()
				return nil, err
			}
		}
		h.switchTaskHarnessBinding(&member, prevHarness, prevModel, newHarness)
	}
	if newModel != "" {
		member.Model = newModel
	}

	wasPaused := member.Status == state.TaskStatusPausedQuota
	member.Status = state.TaskStatusWaiting
	member.Error = ""
	if err := h.store.UpdateBotTask(member); err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	h.tasksMu.Unlock()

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

// LandRippleMember applies a Ripple member's isolated worktree changes into the main workspace.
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
	var body string
	if landErr != nil {
		body = fmt.Sprintf("Failed to land @%s changes: %v", member.Alias, landErr)
	} else if res.Clean {
		body = fmt.Sprintf("Landed @%s (no file changes).", member.Alias)
	} else {
		body = fmt.Sprintf("Landed @%s (%d files: `%s`).", member.Alias, len(res.AppliedFiles), strings.Join(res.AppliedFiles, "`, `"))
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

	if !force && member.WorktreePath != "" && member.Isolation == state.TaskIsolationWorktree {
		if diff, derr := h.GetTaskDiff(ctx, member.ID); derr == nil && len(diff.Files) > 0 {
			return nil, fmt.Errorf("member @%s has %d unlanded modified file(s) in its worktree; land changes first or pass force=true", member.Alias, len(diff.Files))
		}
	}

	if !state.IsTaskTerminalStatus(member.Status) {
		if member.Status == state.TaskStatusWaiting || member.Status == state.TaskStatusPausedQuota {
			member.Status = state.TaskStatusCompleted
			member.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			_ = h.store.UpdateBotTask(member)
			_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
			_, _ = h.store.AppendBotTaskEvent(member.ID, member.BotID, state.TaskEventStatus, map[string]any{
				"status": member.Status,
			})
			h.broadcast(Event{Type: "task_completed", BotID: member.BotID, Payload: member})
		} else {
			if cancelled, err := h.CancelTask(member.ID); err == nil && cancelled != nil {
				member = *cancelled
			}
			h.waitTaskRunStopped(member.ID, 5*time.Second)
		}
	} else {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
	}

	if member.WorktreePath != "" {
		_, _ = h.RollbackTask(ctx, member.ID, true)
		if latest, ok, _ := h.store.GetBotTask(member.ID); ok {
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
	if h.isClosed() || h.store == nil || h.IsDraining() {
		return
	}
	active, err := h.store.ListRipples("", state.RippleListFilter{Status: state.RippleStatusActive, Limit: 50})
	if err != nil || len(active) == 0 {
		return
	}
	now := time.Now().UTC()
	if h.nowFunc != nil {
		now = h.nowFunc().UTC()
	}
	for _, r := range active {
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
		h.rippleStallNotified[r.ID] = lastSeq
		h.rippleMu.Unlock()
		_, _ = h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{
			AuthorKind:  state.RippleAuthorSystem,
			AuthorID:    "system",
			AuthorAlias: "system",
			Kind:        state.RipplePostKindSystem,
			Mentions:    []string{"coordinator"},
			Body:        fmt.Sprintf("@coordinator Watchdog notice: all %d active member(s) in Ripple **%s** have been idle for %ds (%d waiting, %d paused). Review progress, assign next steps, or close the Ripple.", hydrated.WaitingCount+hydrated.PausedCount, r.Title, timeoutSec, hydrated.WaitingCount, hydrated.PausedCount),
		})
	}
}

func buildCoordinatorDirectivePrompt(r state.Ripple, userGoal string) string {
	return strings.Join([]string{
		fmt.Sprintf("[Ripple Coordinator Mode Active — %s (id=%s)]", r.Title, r.ID),
		"You are the Coordinator for this Ripple. Do NOT directly edit implementation files or run lengthy builds in the main session—keep this main conversation responsive to the user while your sub-sessions execute in parallel.",
		"Workflow:",
		fmt.Sprintf("1. Inspect the scope briefly, then add named members via `pebble ripple add --id %s --alias <name> --role worker --isolation worktree --brief \"...\"` (use `--isolation current` for read-only research or strictly non-overlapping files; use `--harness` / `--model` to mix models).", r.ID),
		fmt.Sprintf("2. Pair implementation workers with an independent verifier (`pebble ripple add --id %s --alias verifier --role verifier --brief \"...\"`, ideally on a different model/harness when available) that inspects `pebble task diff` and runs real tests.", r.ID),
		fmt.Sprintf("3. Coordinate publicly on the board with `pebble ripple post --id %s --body \"@alias ...\"` and read updates via `pebble ripple read --id %s`.", r.ID, r.ID),
		fmt.Sprintf("4. Once verified, land each worktree safely with `pebble ripple land --id %s --alias <name> --remove-worktree`, then close with `pebble ripple close --id %s --summary \"...\"` and deliver the final report via `send_message`.", r.ID, r.ID),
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
