package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"bot-hub/internal/worktree"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxRipplePingPongHop, defaultWatchdogTick, defaultRippleCoordWakeCoalesceWindow = 12, 15 * time.Second, 150 * time.Millisecond

type rippleWakeFailureState struct {
	TaskID       string
	Alias        string
	FailCount    int
	LastError    string
	LastFailedAt time.Time
	Active       bool
}

type rippleStallTracker struct {
	ProgressSeq      int64
	ProgressAt       time.Time
	AlertCount       int
	LastAlertAt      time.Time
	LastAlertPostSeq int64
}

func formatCompactDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", max(1, int(d.Round(time.Second).Seconds())))
	}
	totalMins := int(d.Round(time.Minute).Minutes())
	if totalMins < 60 {
		return fmt.Sprintf("%dm", totalMins)
	}
	hours := totalMins / 60
	mins := totalMins % 60
	if mins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}

func (h *Hub) recordRippleWakeFailure(rippleID, memberKey, alias string, err error) int {
	if h == nil || strings.TrimSpace(rippleID) == "" || strings.TrimSpace(memberKey) == "" {
		return 1
	}
	errStr := ""
	if err != nil {
		errStr = firstLineSummary(err.Error(), 200)
	}
	errStr = cmp.Or(errStr, "wake failed")
	now := h.now().UTC()
	h.rippleMu.Lock()
	defer h.rippleMu.Unlock()
	if h.rippleWakeFailures == nil {
		h.rippleWakeFailures = make(map[string]map[string]*rippleWakeFailureState)
	}
	byMember := h.rippleWakeFailures[rippleID]
	if byMember == nil {
		byMember = make(map[string]*rippleWakeFailureState)
		h.rippleWakeFailures[rippleID] = byMember
	}
	st := byMember[memberKey]
	if st == nil {
		st = &rippleWakeFailureState{TaskID: memberKey, Alias: alias}
		byMember[memberKey] = st
	}
	if strings.TrimSpace(alias) != "" {
		st.Alias = strings.TrimSpace(alias)
	}
	st.FailCount++
	st.LastError = errStr
	st.LastFailedAt = now
	st.Active = true
	return st.FailCount
}

func (h *Hub) clearRippleWakeFailureActive(rippleID, memberKey string) {
	if h == nil || strings.TrimSpace(rippleID) == "" || strings.TrimSpace(memberKey) == "" {
		return
	}
	h.rippleMu.Lock()
	if byMember := h.rippleWakeFailures[rippleID]; byMember != nil {
		if st := byMember[memberKey]; st != nil {
			st.Active = false
			st.LastError = ""
		}
	}
	h.rippleMu.Unlock()
}

func (h *Hub) clearRippleTracking(rippleID string) {
	if h == nil || strings.TrimSpace(rippleID) == "" {
		return
	}
	h.rippleMu.Lock()
	delete(h.rippleStallNotified, rippleID)
	delete(h.rippleStallNoticeCount, rippleID)
	delete(h.rippleStallState, rippleID)
	delete(h.rippleWakeFailures, rippleID)
	h.rippleMu.Unlock()
}

func (h *Hub) snapshotRippleWakeFailures(rippleID string) map[string]rippleWakeFailureState {
	if h == nil || strings.TrimSpace(rippleID) == "" {
		return nil
	}
	h.rippleMu.Lock()
	defer h.rippleMu.Unlock()
	src := h.rippleWakeFailures[rippleID]
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]rippleWakeFailureState, len(src))
	for k, v := range src {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

func (h *Hub) appendRippleWakeFailureChatAlert(r state.Ripple, targetAlias, taskID string, failCount int, reason string) {
	if h == nil || strings.TrimSpace(r.BotID) == "" {
		return
	}
	if _, ok := h.GetBot(r.BotID); !ok {
		return
	}
	sessID, turn := h.currentMessageTurnContext(r.BotID)
	var text string
	if targetAlias == "coordinator" {
		text = fmt.Sprintf("Ripple %q (%s): failed to wake @coordinator (attempt #%d): %s", r.Title, r.ID, failCount, reason)
	} else {
		text = fmt.Sprintf("Ripple %q (%s): failed to wake @%s (task=%s, attempt #%d): %s", r.Title, r.ID, targetAlias, taskID, failCount, reason)
	}
	h.appendMessage(state.ChatMessage{
		BotID:     r.BotID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "system",
		From:      "error",
		Text:      text,
		TaskID:    strings.TrimSpace(taskID),
		Stage:     &state.StageRef{Kind: "ripple", RippleID: r.ID, Title: r.Title},
	})
}

func (h *Hub) alertRippleMemberWakeFailure(r state.Ripple, m state.BotTask, wakeErr error, postAuthorKind string) {
	alias := cmp.Or(strings.TrimSpace(m.Alias), m.ID)
	reason := "wake failed"
	if wakeErr != nil {
		reason = firstLineSummary(wakeErr.Error(), 200)
	}
	failCount := h.recordRippleWakeFailure(r.ID, m.ID, alias, wakeErr)
	h.LogDiag("error", "ripple", fmt.Sprintf("Failed to wake Ripple member @%s (attempt #%d): %s", alias, failCount, reason), map[string]string{
		"rippleId":  r.ID,
		"botId":     r.BotID,
		"taskId":    m.ID,
		"alias":     alias,
		"failCount": fmt.Sprintf("%d", failCount),
		"err":       reason,
	})
	h.broadcast(Event{Type: "ripple_wake_failed", BotID: r.BotID, Payload: map[string]any{
		"rippleId":  r.ID,
		"target":    alias,
		"taskId":    m.ID,
		"failCount": failCount,
		"error":     reason,
	}})
	if postAuthorKind != state.RippleAuthorSystem {
		_, _ = h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{
			AuthorKind:           state.RippleAuthorSystem,
			AuthorID:             "system",
			AuthorAlias:          "system",
			Kind:                 state.RipplePostKindSystem,
			Mentions:             []string{"coordinator"},
			ExplicitMentionsOnly: true,
			SuppressWake:         true,
			Body:                 fmt.Sprintf("@coordinator Could not wake @%s (attempt #%d): %s", alias, failCount, reason),
		})
	}
	if strings.TrimSpace(r.BotID) == "" || h.isClosed() || h.IsDraining() {
		return
	}
	alertPrompt := fmt.Sprintf("[Ripple Wake Failure Alert: %s (id=%s)]\nFailed to wake member @%s (task=%s, cumulative wake failures: #%d).\nReason: %s\n\nAction required: Inspect member/device health (`pebble ripple status --id %s`), switch model/harness (`pebble ripple model --id %s --alias %s ...`), retry (`pebble task send --id %s ...`), or retire the member (`pebble ripple retire --id %s --alias %s`) so this Ripple does not stall.",
		r.Title, r.ID, alias, m.ID, failCount, reason, r.ID, r.ID, alias, m.ID, r.ID, alias)
	if _, sendErr := h.SendAsync(r.BotID, alertPrompt, SendOptions{Source: "ripple:" + r.ID, TaskID: m.ID}); sendErr != nil {
		log.Printf("[ripple] immediate wake alert to coordinator bot=%s for member @%s failed: %v", r.BotID, alias, sendErr)
		coordFailCount := h.recordRippleWakeFailure(r.ID, "coordinator", "coordinator", sendErr)
		h.appendRippleWakeFailureChatAlert(r, alias, m.ID, failCount, fmt.Sprintf("%s (coordinator wake also failed #%d: %s)", reason, coordFailCount, firstLineSummary(sendErr.Error(), 120)))
	}
}

func (h *Hub) alertRippleCoordinatorWakeFailure(r state.Ripple, wakeErr error) {
	reason := "coordinator wake failed"
	if wakeErr != nil {
		reason = firstLineSummary(wakeErr.Error(), 200)
	}
	failCount := h.recordRippleWakeFailure(r.ID, "coordinator", "coordinator", wakeErr)
	h.LogDiag("error", "ripple", fmt.Sprintf("Failed to wake Ripple coordinator bot=%s (attempt #%d): %s", r.BotID, failCount, reason), map[string]string{
		"rippleId":  r.ID,
		"botId":     r.BotID,
		"failCount": fmt.Sprintf("%d", failCount),
		"err":       reason,
	})
	h.broadcast(Event{Type: "ripple_wake_failed", BotID: r.BotID, Payload: map[string]any{
		"rippleId":  r.ID,
		"target":    "coordinator",
		"failCount": failCount,
		"error":     reason,
	}})
	h.appendRippleWakeFailureChatAlert(r, "coordinator", "", failCount, reason)
}

var ErrUnlandedWorktreeChanges = errors.New("worktree has unlanded changes")

type UnlandedWorktreeChangesError struct {
	Alias, Branch string
	Files         []string
}

func (e *UnlandedWorktreeChangesError) Error() string {
	return fmt.Sprintf("member @%s has %d unlanded modified file(s) in its worktree; land changes first or pass force=true", e.Alias, len(e.Files))
}
func (e *UnlandedWorktreeChangesError) Unwrap() error { return ErrUnlandedWorktreeChanges }
func generateRippleID() string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return fmt.Sprintf("rpl_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(buf[:]))
}

// isValidRippleAlias matches `^[a-z0-9][a-z0-9_-]{0,23}$`.
func isValidRippleAlias(s string) bool {
	if len(s) == 0 || len(s) > 24 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isRippleMentionPreBlocked(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '@' || c == '.' || c == '-'
}

func isRippleMentionFirst(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isRippleMentionRest(c byte) bool {
	return isRippleMentionFirst(c) || c == '_' || c == '-'
}

// scanRippleMentions matches `(?:^|[^a-zA-Z0-9_@.-])@([a-zA-Z0-9][a-zA-Z0-9_-]{0,23})`.
func scanRippleMentions(s string, add func(string)) {
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], '@')
		if rel < 0 {
			return
		}
		at := off + rel
		if at > 0 && isRippleMentionPreBlocked(s[at-1]) {
			off = at + 1
			continue
		}
		start := at + 1
		if start >= len(s) || !isRippleMentionFirst(s[start]) {
			off = start
			continue
		}
		end := start + 1
		limit := start + 24
		if limit > len(s) {
			limit = len(s)
		}
		for end < limit && isRippleMentionRest(s[end]) {
			end++
		}
		add(s[start:end])
		off = end
	}
}

type RippleCreateRequest struct {
	BotID           string                    `json:"botId"`
	Title           string                    `json:"title,omitempty"`
	Goal            string                    `json:"goal"`
	Workdir         string                    `json:"workdir,omitempty"`
	DeviceID        string                    `json:"deviceId,omitempty"`
	ProjectID       string                    `json:"projectId,omitempty"`
	WorkspaceID     string                    `json:"workspaceId,omitempty"`
	TargetBranch    string                    `json:"targetBranch,omitempty"`
	LandToMain      bool                      `json:"landToMain,omitempty"`
	SetupCmd        string                    `json:"setupCmd,omitempty"`
	MaxTurns        int                       `json:"maxTurns,omitempty"`
	StallTimeoutSec int                       `json:"stallTimeoutSec,omitempty"`
	OpenStage       *bool                     `json:"openStage,omitempty"`
	Members         []RippleAddMembersRequest `json:"members,omitempty"`
}
type RippleUpdateRequest struct {
	Title                 *string `json:"title,omitempty"`
	Goal                  *string `json:"goal,omitempty"`
	Status                *string `json:"status,omitempty"`
	Summary               string  `json:"summary,omitempty"`
	CleanupWorktrees      bool    `json:"cleanupWorktrees,omitempty"`
	ForceCleanupWorktrees bool    `json:"forceCleanupWorktrees,omitempty"`
}
type RippleAddMembersRequest struct {
	Alias          string   `json:"alias"`
	Role           string   `json:"role,omitempty"`
	Brief          string   `json:"brief"`
	Count          int      `json:"count,omitempty"`
	Tasks          []string `json:"tasks,omitempty"`
	DependsOn      []string `json:"dependsOn,omitempty"`
	Harness        string   `json:"harness,omitempty"`
	Model          string   `json:"model,omitempty"`
	Isolation      string   `json:"isolation,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	TargetBranch   string   `json:"targetBranch,omitempty"`
	LandToMain     *bool    `json:"landToMain,omitempty"`
	IncludeDirty   *bool    `json:"includeDirty,omitempty"`
	Workdir        string   `json:"workdir,omitempty"`
	SetupCmd       string   `json:"setupCmd,omitempty"`
	DeviceID       string   `json:"deviceId,omitempty"`
	WorkspaceID    string   `json:"workspaceId,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	FromRef        string   `json:"fromRef,omitempty"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	ForkFrom       string   `json:"forkFrom,omitempty"`
	TimeoutSec     int      `json:"timeoutSec,omitempty"`
}
type RipplePostRequest struct {
	AuthorKind                         string         `json:"authorKind,omitempty"`
	AuthorID                           string         `json:"authorId,omitempty"`
	AuthorAlias                        string         `json:"authorAlias,omitempty"`
	Kind                               string         `json:"kind,omitempty"`
	Body                               string         `json:"body"`
	Mentions                           []string       `json:"mentions,omitempty"`
	Attachments                        map[string]any `json:"attachments,omitempty"`
	Hop                                int            `json:"hop,omitempty"`
	SuppressWake, ExplicitMentionsOnly bool           `json:"-"`
}
type RippleModelSwitchRequest struct {
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Resume  *bool  `json:"resume,omitempty"`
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
	if !isValidRippleAlias(norm) {
		return "", fmt.Errorf("invalid alias %q (use 1-24 chars of a-z, 0-9, -, _)", alias)
	}
	return norm, nil
}
func stripMarkdownCodeForMentions(s string) string {
	if !strings.ContainsAny(s, "`~") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	n, i := len(s), 0
	for i < n {
		if i == 0 || s[i-1] == '\n' {
			j := i
			for j < n && j-i < 3 && s[j] == ' ' {
				j++
			}
			if j < n && (s[j] == '`' || s[j] == '~') {
				ch, k := s[j], j
				for k < n && s[k] == ch {
					k++
				}
				if fenceLen := k - j; fenceLen >= 3 {
					eol := strings.IndexByte(s[k:], '\n')
					if eol < 0 {
						break
					}
					pos := k + eol + 1
					for pos < n {
						lineEnd := strings.IndexByte(s[pos:], '\n')
						var line string
						nextPos := n
						if lineEnd >= 0 {
							line, nextPos = s[pos:pos+lineEnd], pos+lineEnd+1
						} else {
							line = s[pos:]
						}
						if trimmed := strings.TrimLeft(line, " "); len(line)-len(trimmed) <= 3 && len(trimmed) >= fenceLen {
							m := 0
							for m < len(trimmed) && trimmed[m] == ch {
								m++
							}
							if m >= fenceLen && strings.TrimSpace(trimmed[m:]) == "" {
								pos = nextPos
								break
							}
						}
						pos = nextPos
					}
					out.WriteByte(' ')
					i = pos
					continue
				}
			}
		}
		if s[i] == '`' {
			j := i
			for j < n && s[j] == '`' {
				j++
			}
			ticks, closeStart := j-i, -1
			for p := j; p < n; {
				if s[p] == '`' {
					q := p
					for q < n && s[q] == '`' {
						q++
					}
					if q-p == ticks {
						closeStart = q
						break
					}
					p = q
					continue
				}
				p++
			}
			if closeStart >= 0 {
				out.WriteByte(' ')
				i = closeStart
				continue
			}
			out.WriteString(s[i:j])
			i = j
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}
func parseRippleMentions(body string, extra []string) []string {
	hasAt := strings.IndexByte(body, '@') >= 0
	if !hasAt && len(extra) == 0 {
		return nil
	}
	var seen map[string]bool
	var out []string
	add := func(raw string) {
		m := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "@")))
		if m == "" {
			return
		}
		if len(out) == 0 {
			out = append(out, m)
			return
		}
		if seen == nil {
			if out[0] == m {
				return
			}
			seen = make(map[string]bool, 4)
			seen[out[0]] = true
		} else if seen[m] {
			return
		}
		seen[m], out = true, append(out, m)
	}
	for _, e := range extra {
		add(e)
	}
	if hasAt {
		cleaned := stripMarkdownCodeForMentions(body)
		scanRippleMentions(cleaned, add)
	}
	return out
}
func isRippleQuotaError(err error) bool {
	if err == nil {
		return false
	}
	var ce harness.ClassifiedError
	if errors.As(err, &ce) && ce.Kind != harness.ErrorKindNone {
		return ce.Kind == harness.ErrorKindUsageLimit
	}
	return harness.ClassifyError(err, "").Kind == harness.ErrorKindUsageLimit
}
func (h *Hub) hydrateRipple(r state.Ripple, includeMembers bool) state.Ripple {
	if h.store == nil {
		return r
	}
	members, err := h.store.ListRippleMembers(r.ID)
	if err == nil {
		if includeMembers {
			h.hydrateTasksLiveState(members)
		}
		memberByID := make(map[string]state.BotTask, len(members))
		for _, m := range members {
			memberByID[m.ID] = m
		}
		r.ActiveCount, r.WaitingCount, r.WaitingDepsCount, r.PausedCount, r.RetiredCount = 0, 0, 0, 0, 0
		for i := range members {
			m := &members[i]
			if len(m.DependsOn) > 0 {
				depAliases := make([]string, 0, len(m.DependsOn))
				var waitingOn []string
				for _, depID := range m.DependsOn {
					depLabel := depID
					depStatus := ""
					if dm, ok := memberByID[depID]; ok {
						if strings.TrimSpace(dm.Alias) != "" {
							depLabel = dm.Alias
						}
						depStatus = dm.Status
					}
					depAliases = append(depAliases, depLabel)
					if m.Status == state.TaskStatusQueued && depStatus != state.TaskStatusCompleted {
						waitingOn = append(waitingOn, depLabel)
					}
				}
				m.DependsOnAliases = depAliases
				if len(waitingOn) > 0 {
					m.WaitingOnDeps = waitingOn
					if strings.TrimSpace(m.CurrentAction) == "" {
						m.CurrentAction = "waiting_deps"
					}
					r.WaitingDepsCount++
				}
			}
			switch m.Status {
			case state.TaskStatusWaiting:
				r.WaitingCount++
			case state.TaskStatusPausedQuota, state.TaskStatusPausedOffline, state.TaskStatusWaitingConfirm:
				r.PausedCount++
			case state.TaskStatusCompleted, state.TaskStatusFailed, state.TaskStatusCancelled:
				r.RetiredCount++
			case state.TaskStatusQueued:
				// Queued tasks (including waiting_deps) are not yet running and must not inflate ActiveCount.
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
	h.broadcast(Event{Type: "ripple_updated", BotID: hydrated.BotID, Payload: hydrated})
}

// TaskCanStartRipple reports whether the given sub-task is an eligible cross-bot
// handoff worker (not already inside a Ripple) permitted to create a Ripple on
// its own bot.
func (h *Hub) TaskCanStartRipple(taskID, botID string) bool {
	if h == nil || h.store == nil {
		return false
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return false
	}
	task, ok, err := h.store.GetBotTask(tid)
	if err != nil || !ok {
		return false
	}
	if botID != "" && task.BotID != botID {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(task.Kind), state.TaskKindWorker) &&
		strings.TrimSpace(task.ReplyToBotID) != "" &&
		strings.TrimSpace(task.RippleID) == ""
}
func (h *Hub) CreateRipple(ctx context.Context, req RippleCreateRequest) (*state.Ripple, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.IsDraining() {
		return nil, ErrHubDraining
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
	goal, title := strings.TrimSpace(req.Goal), state.CleanExplicitTitle(req.Title)
	if title == "" {
		if goal != "" {
			title = state.CleanAutoTitle(goal, 72)
		} else if strings.TrimSpace(req.Title) != "" {
			title = firstLineSummary(req.Title, 72)
		} else {
			title = "Ripple"
		}
	}
	goal = cmp.Or(goal, title)
	workdir, deviceID, projectID, workspaceID, targetBranch, setupCmd := strings.TrimSpace(req.Workdir), strings.TrimSpace(req.DeviceID), strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.WorkspaceID), strings.TrimSpace(req.TargetBranch), strings.TrimSpace(req.SetupCmd)
	var repoRoot, targetWorktreePath string
	if projectID == "" && workdir == "" && workspaceID == "" && deviceID == "" {
		if effTarget := h.EffectiveBotProjectTarget(bot.ID); effTarget != "" {
			if inheritedProj, inheritedNode := config.ParseProjectTarget(effTarget); inheritedProj != "" && h.ProjectExists(inheritedProj) {
				if projectID = inheritedProj; inheritedNode != "" {
					deviceID = inheritedNode
				}
			}
		}
	}
	if projectID != "" && deviceID == "" {
		autoDev, autoErr := h.resolveProjectAutoDevice(projectID, "")
		if autoErr != nil {
			return nil, autoErr
		}
		if autoDev != "" {
			deviceID = autoDev
		}
	}
	zzSet(strings.EqualFold(deviceID, "local"), &deviceID, "local")
	remote := isRemoteAgentTask(state.TaskKindWorker, deviceID)
	if remote {
		info, err := h.validateRemoteAgentNode(deviceID)
		if err != nil {
			return nil, err
		}
		if projectID != "" {
			resolvedWSID, resolvedWorkdir, projErr := h.prepareTaskProjectContext(ctx, projectID, "", deviceID, workspaceID, workdir)
			if projErr != nil {
				return nil, projErr
			}
			workspaceID, workdir = resolvedWSID, resolvedWorkdir
		} else if workspaceID != "" && workdir == "" {
			for _, ws := range info.Workspaces {
				if ws.ID == workspaceID {
					workdir = ws.Path
					break
				}
			}
		}
	} else {
		if projectID != "" {
			resolvedWSID, resolvedWorkdir, projErr := h.prepareTaskProjectContext(ctx, projectID, "", "local", workspaceID, workdir)
			if projErr != nil {
				return nil, projErr
			}
			workspaceID, workdir = resolvedWSID, resolvedWorkdir
		}
		if workdir != "" {
			if !filepath.IsAbs(workdir) && strings.TrimSpace(bot.Workspace) != "" {
				workdir = filepath.Join(bot.Workspace, workdir)
			}
			if info, serr := os.Stat(workdir); serr != nil || !info.IsDir() {
				return nil, fmt.Errorf("workdir %q does not exist or is not a directory", workdir)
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
	}
	rippleID := generateRippleID()
	var createdBranch bool
	rollbackTargetWT := func() {
		if targetWorktreePath == "" {
			return
		}
		_ = h.CleanupRippleTargetWorktreeForDevice(ctx, deviceID, workspaceID, firstNonEmpty(repoRoot, workdir), targetWorktreePath, targetBranch, createdBranch)
	}
	explicitRippleWorkdir := strings.TrimSpace(req.Workdir) != "" || strings.TrimSpace(req.ProjectID) != "" || strings.TrimSpace(req.WorkspaceID) != ""
	if !remote && targetBranch == "" && !req.LandToMain && repoRoot != "" {
		if headSHA, herr := runGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
			mainRepo, ok := gitMainRepoRoot(ctx, repoRoot)
			if !ok {
				mainRepo = repoRoot
			}
			slugSrc := title
			zzSet(slugSrc == "" || slugSrc == "Ripple", &slugSrc, goal)
			targetBranch = worktree.ChooseRippleTargetBranch(ctx, mainRepo, rippleID, slugSrc)
		}
	}
	if !remote && targetBranch != "" && repoRoot == "" && (explicitRippleWorkdir || len(req.Members) == 0) {
		return nil, errors.New("targetBranch requires workdir to be inside a git repository")
	}
	var plannedMembers []plannedRippleMember
	var plannedBriefGroups []plannedRippleBriefGroup
	if len(req.Members) > 0 {
		previewRipple := state.Ripple{
			ID:           rippleID,
			BotID:        botID,
			Title:        title,
			Goal:         goal,
			Status:       state.RippleStatusActive,
			Workdir:      workdir,
			DeviceID:     deviceID,
			ProjectID:    projectID,
			WorkspaceID:  workspaceID,
			RepoRoot:     repoRoot,
			TargetBranch: targetBranch,
			LandToMain:   req.LandToMain,
			SetupCmd:     setupCmd,
		}
		var planErr error
		plannedMembers, plannedBriefGroups, planErr = h.planRippleMembers(ctx, bot, previewRipple, nil, req.Members)
		if planErr != nil {
			return nil, planErr
		}
	}
	if remote && (targetBranch != "" || (!req.LandToMain && (workspaceID != "" || workdir != ""))) && (workspaceID != "" || workdir != "") {
		slugSrc := title
		zzSet(slugSrc == "" || slugSrc == "Ripple", &slugSrc, goal)
		ensured, wtErr := h.ensureRemoteRippleTargetWorktree(ctx, deviceID, workspaceID, workdir, bot.EffectivePermissionMode(), rippleID, targetBranch, slugSrc, targetBranch == "", setupCmd)
		if wtErr != nil {
			return nil, wtErr
		}
		if ensured != nil {
			if ensured.RepoRoot != "" {
				repoRoot = ensured.RepoRoot
			}
			if ensured.TargetBranch != "" {
				targetBranch = ensured.TargetBranch
			}
			if ensured.TargetWorktreePath != "" {
				targetWorktreePath = ensured.TargetWorktreePath
			}
			createdBranch = ensured.CreatedBranch
		}
	}
	if !remote && targetBranch != "" && repoRoot != "" {
		releaseInFlight := h.acquireInFlightManagedDir("ripple-" + sanitizeTaskPathSegment(rippleID))
		defer releaseInFlight()
		wtPath, createdBr, wtErr := h.EnsureRippleTargetWorktree(ctx, repoRoot, rippleID, targetBranch)
		if wtErr != nil {
			return nil, wtErr
		}
		targetWorktreePath, createdBranch = wtPath, createdBr
		if setupCmd != "" {
			if serr := runWorktreeSetupCmd(ctx, targetWorktreePath, setupCmd); serr != nil {
				rollbackTargetWT()
				return nil, fmt.Errorf("target worktree setup command failed: %w", serr)
			}
		}
	}
	created, err := h.store.CreateRipple(state.Ripple{ID: rippleID, BotID: botID, Title: title, Goal: goal, Status: state.RippleStatusActive, Workdir: workdir, DeviceID: deviceID, ProjectID: projectID, WorkspaceID: workspaceID, RepoRoot: repoRoot, TargetBranch: targetBranch, TargetWorktreePath: targetWorktreePath, LandToMain: req.LandToMain, SetupCmd: setupCmd, MaxTurns: req.MaxTurns, StallTimeoutSec: req.StallTimeoutSec, OriginHost: h.selfCanonicalScheduleID()})
	if err != nil {
		rollbackTargetWT()
		return nil, err
	}
	var briefLines []string
	briefLines = append(briefLines, fmt.Sprintf("Started Ripple **%s**", created.Title))
	if briefLines = append(briefLines, "Goal: "+created.Goal); created.ProjectID != "" {
		briefLines = append(briefLines, "Project ID: `"+created.ProjectID+"`")
	}
	if created.DeviceID != "" && created.DeviceID != "local" {
		briefLines = append(briefLines, "Device: `"+created.DeviceID+"`")
	}
	if created.Workdir != "" {
		briefLines = append(briefLines, "Project: `"+created.Workdir+"`")
	}
	if created.TargetBranch != "" {
		briefLines = append(briefLines, "Target branch: `"+created.TargetBranch+"`")
	}
	if initPost, pErr := h.store.AppendRipplePost(state.RipplePost{RippleID: created.ID, BotID: botID, AuthorKind: state.RippleAuthorCoordinator, AuthorID: "coordinator", AuthorAlias: "coordinator", Kind: state.RipplePostKindBrief, Body: strings.Join(briefLines, "\n\n"), OriginHost: h.selfCanonicalScheduleID()}); pErr == nil {
		h.publishMeshLedgerRipplePost(initPost)
	}
	if len(plannedMembers) > 0 {
		if _, spawnErr := h.spawnPlannedRippleMembers(ctx, created, plannedMembers, plannedBriefGroups); spawnErr != nil {
			rollbackTargetWT()
			_ = h.store.DeleteRipple(created.ID)
			return nil, spawnErr
		}
	}
	hydrated := h.hydrateRipple(created, true)
	h.clearComposerPredictionIfActive(botID)
	h.broadcast(Event{Type: "ripple_created", BotID: botID, Payload: hydrated})
	if req.OpenStage == nil || *req.OpenStage {
		_, _ = h.OpenBotStage(botID, StageOpenPayload{Kind: "ripple", RippleID: created.ID, Title: created.Title, Subtitle: state.CleanAutoTitle(created.Goal, 80)})
	}
	return &hydrated, nil
}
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
	wasTerminal, closing := state.IsRippleTerminalStatus(r.Status), false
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
		alias, taskID, branch string
		dirtyFiles            int
	}
	cleanupMemberWorktrees := func(force bool) []preservedDirtyMember {
		members, _ := h.store.ListRippleMembers(r.ID)
		protectedBranches := make(map[string]bool)
		if tb := strings.TrimSpace(r.TargetBranch); tb != "" {
			protectedBranches[tb] = true
		}
		for _, m := range members {
			if tb := strings.TrimSpace(m.TargetBranch); tb != "" {
				protectedBranches[tb] = true
			}
		}
		cleanCtx, cancel := detachedGitContext(ctx, taskCleanupTimeout)
		defer cancel()
		touchedRepos := make(map[string]bool)
		mainRepoCache := make(map[string]string)
		cachedMainRepo := func(dir string) string {
			if dir == "" {
				return ""
			}
			if root, ok := mainRepoCache[dir]; ok {
				return root
			}
			root, _ := gitMainRepoRoot(cleanCtx, dir)
			mainRepoCache[dir] = root
			return root
		}
		var preserved []preservedDirtyMember
		for _, m := range members {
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
			if isRemoteAgentTask(m.Kind, m.DeviceID) {
				if !force && (m.Isolation == state.TaskIsolationWorktree || m.WorktreePath != "" || m.WorktreeBranch != "") {
					dirty := 1
					if rl, lerr := h.listRemoteWorktrees(cleanCtx, m.DeviceID, []node.WorktreeInspectSpec{{TaskID: m.ID, Isolation: m.Isolation, WorkspaceID: m.WorkspaceID, Workdir: m.Workdir, WorktreePath: m.WorktreePath, Branch: m.WorktreeBranch, BaseRef: m.BaseRef, CheckpointRef: m.CheckpointRef}}, nil); lerr == nil && rl != nil && len(rl.Items) > 0 {
						dirty = rl.Items[0].DirtyFiles
					}
					if dirty > 0 {
						alias := strings.TrimSpace(m.Alias)
						alias = cmp.Or(alias, m.ID)
						preserved = append(preserved, preservedDirtyMember{alias: alias, taskID: m.ID, branch: m.WorktreeBranch, dirtyFiles: dirty})
						continue
					}
				}
				entry := WorktreeEntry{ID: m.ID, TaskID: m.ID, BotID: m.BotID, DeviceID: m.DeviceID, RippleID: m.RippleID, Alias: m.Alias, WorktreePath: m.WorktreePath, Branch: m.WorktreeBranch, Isolation: m.Isolation, TaskStatus: m.Status, State: WorktreeStateTerminalClean}
				_ = h.removeWorktreeEntry(cleanCtx, entry, protectedBranches)
				continue
			}
			switch {
			case m.Isolation == state.TaskIsolationTempDir:
				entry := WorktreeEntry{ID: m.ID, TaskID: m.ID, BotID: m.BotID, RippleID: m.RippleID, Alias: m.Alias, WorktreePath: m.WorktreePath, Isolation: state.TaskIsolationTempDir, TaskStatus: m.Status, State: WorktreeStateTerminalClean}
				_ = h.removeWorktreeEntry(cleanCtx, entry, protectedBranches)
			case m.Isolation == state.TaskIsolationWorktree || m.WorktreePath != "" || m.WorktreeBranch != "":
				var taskRepo string
				if m.Workdir != "" {
					taskRepo = cachedMainRepo(m.Workdir)
				}
				if taskRepo == "" && m.WorktreePath != "" {
					taskRepo = cachedMainRepo(m.WorktreePath)
				}
				if taskRepo == "" && m.Workdir == "" && r.RepoRoot != "" {
					taskRepo = cachedMainRepo(r.RepoRoot)
				}
				if !force {
					dirty := 0
					if m.WorktreePath != "" {
						if info, serr := os.Stat(m.WorktreePath); serr == nil && info.IsDir() {
							n, derr := countGitWorktreeDirtyFilesStrict(cleanCtx, m.WorktreePath, m.BaseRef, taskBaseRefName(m.ID))
							zzSet(derr != nil && n == 0, &n, 1)
							dirty = n
						} else if m.WorktreeBranch != "" && taskRepo != "" {
							n, derr := countBranchUnlandedCommitsStrict(cleanCtx, taskRepo, m.WorktreeBranch, m.BaseRef, taskBaseRefName(m.ID))
							zzSet(derr != nil && n == 0, &n, 1)
							dirty = n
						}
					} else if m.WorktreeBranch != "" && taskRepo != "" {
						n, derr := countBranchUnlandedCommitsStrict(cleanCtx, taskRepo, m.WorktreeBranch, m.BaseRef, taskBaseRefName(m.ID))
						zzSet(derr != nil && n == 0, &n, 1)
						dirty = n
					}
					if dirty > 0 {
						alias := strings.TrimSpace(m.Alias)
						alias = cmp.Or(alias, m.ID)
						preserved = append(preserved, preservedDirtyMember{alias: alias, taskID: m.ID, branch: m.WorktreeBranch, dirtyFiles: dirty})
						continue
					}
				}
				entry := WorktreeEntry{ID: m.ID, TaskID: m.ID, BotID: m.BotID, RippleID: m.RippleID, Alias: m.Alias, RepoRoot: taskRepo, WorktreePath: m.WorktreePath, Branch: m.WorktreeBranch, Isolation: state.TaskIsolationWorktree, TaskStatus: m.Status, State: WorktreeStateTerminalClean}
				if err := h.removeWorktreeEntry(cleanCtx, entry, protectedBranches); err == nil && taskRepo != "" {
					touchedRepos[taskRepo] = true
				}
			default:
				releaseOp, opErr := h.AcquireTaskOp(m.ID, "prune", true)
				if opErr != nil {
					continue
				}
				if mainRepo := h.resolveCurrentTaskMainRepo(cleanCtx, m, []string{r.RepoRoot, r.Workdir}); mainRepo != "" {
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
		notice := fmt.Sprintf("Preserved %d dirty member worktree(s) with unlanded changes: %s. Land them first, or remove explicitly via `pebble ripple close --id %s --cleanup-worktrees --force` or `pebble worktree remove --id <taskId> --force`.", len(preserved), strings.Join(parts, ", "), r.ID)
		if p, pErr := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Body: notice}); pErr == nil {
			h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: p})
		}
	}
	cleanupTargetWorktree := func() {
		if strings.TrimSpace(r.TargetWorktreePath) == "" {
			return
		}
		if err := h.CleanupRippleTargetWorktreeForDevice(ctx, r.DeviceID, r.WorkspaceID, firstNonEmpty(r.RepoRoot, r.Workdir), r.TargetWorktreePath, r.TargetBranch, false); err == nil {
			r.TargetWorktreePath = ""
			_ = h.store.UpdateRipple(r)
		}
	}
	if doCleanup := req.CleanupWorktrees || req.ForceCleanupWorktrees; closing {
		h.cancelRippleCoordWake(r.ID)
		h.clearRippleTracking(r.ID)
		members, _ := h.store.ListRippleMembers(r.ID)
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, m := range members {
			if state.IsTaskTerminalStatus(m.Status) {
				continue
			}
			if m.Status == state.TaskStatusWaiting || m.Status == state.TaskStatusPausedQuota || m.Status == state.TaskStatusPausedOffline {
				var settled *state.BotTask
				h.tasksMu.Lock()
				if cur, found, gerr := h.store.GetBotTask(m.ID); gerr == nil && found && !state.IsTaskTerminalStatus(cur.Status) {
					if r.Status == state.RippleStatusCancelled {
						cur.Status = state.TaskStatusCancelled
					} else {
						cur.Status = state.TaskStatusCompleted
					}
					cur.FinishedAt = cmp.Or(cur.FinishedAt, now)
					_ = h.store.UpdateBotTask(cur)
					settled = &cur
				}
				h.tasksMu.Unlock()
				if settled != nil {
					_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, settled.ID)
					_, _ = h.store.AppendBotTaskEvent(settled.ID, settled.BotID, state.TaskEventStatus, map[string]any{"status": settled.Status})
					h.broadcast(Event{Type: "task_completed", BotID: settled.BotID, Payload: *settled})
					h.notifyTaskWaiters(settled.ID)
				}
			} else {
				if _, _ = h.cancelTask(m.ID, true); doCleanup || m.WorktreePath != "" {
					h.waitTaskRunStopped(m.ID, 5*time.Second)
				}
			}
		}
		var preservedDirty []preservedDirtyMember
		if doCleanup {
			preservedDirty = cleanupMemberWorktrees(req.ForceCleanupWorktrees)
		}
		cleanupTargetWorktree()
		summary := strings.TrimSpace(req.Summary)
		zzSet(summary == "", &summary, fmt.Sprintf("Ripple marked **%s**.", r.Status))
		if post, err := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorCoordinator, AuthorID: "coordinator", AuthorAlias: "coordinator", Kind: state.RipplePostKindDecision, Body: summary}); err == nil {
			h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
		}
		postPreservedDirtyNotice(preservedDirty)
	} else if doCleanup && state.IsRippleTerminalStatus(r.Status) {
		preservedDirty := cleanupMemberWorktrees(req.ForceCleanupWorktrees)
		cleanupTargetWorktree()
		postPreservedDirtyNotice(preservedDirty)
	}
	hydrated := h.hydrateRipple(r, true)
	h.broadcast(Event{Type: "ripple_updated", BotID: hydrated.BotID, Payload: hydrated})
	return &hydrated, nil
}
type plannedRippleBriefGroup struct {
	mentions   []string
	publicBody string
}

type plannedRippleMember struct {
	alias            string
	groupName        string
	role             string
	brief            string
	briefGroupIdx    int
	workdir          string
	resolvedWorkdir  string
	setupCmd         string
	projectID        string
	workspaceID      string
	deviceID         string
	remote           bool
	isolation        string
	includeDirty     bool
	branch           string
	targetBranch     string
	landToMain       bool
	sameRepoAsRipple bool
	fromRef          string
	harness          string
	model            string
	permissionMode   string
	forkFrom         string
	timeoutSec       int
	depRawAliases    []string
	depExistingIDs   []string
	depPlannedIdxs   []int
	depDisplayAlias  []string
}

func normalizeRippleDepAliases(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(part, "@")))
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func (h *Hub) planRippleMembers(ctx context.Context, bot config.BotConfig, r state.Ripple, existing []state.BotTask, reqs []RippleAddMembersRequest) ([]plannedRippleMember, []plannedRippleBriefGroup, error) {
	if len(reqs) == 0 {
		return nil, nil, nil
	}
	taken := make(map[string]bool, len(existing)+len(reqs))
	existingByAlias := make(map[string]state.BotTask, len(existing))
	existingByGroup := make(map[string][]state.BotTask)
	for _, m := range existing {
		al := strings.ToLower(strings.TrimSpace(m.Alias))
		if al == "" {
			continue
		}
		// Keep latest record per alias so active/completed supersedes earlier failed attempts.
		existingByAlias[al] = m
		if gn := strings.ToLower(strings.TrimSpace(m.GroupName)); gn != "" {
			existingByGroup[gn] = append(existingByGroup[gn], m)
		}
		if m.Status == state.TaskStatusCancelled || m.Status == state.TaskStatusFailed {
			continue
		}
		if m.Status == state.TaskStatusCompleted && (m.Isolation == state.TaskIsolationWorktree || m.Isolation == state.TaskIsolationTempDir) && strings.TrimSpace(m.WorktreePath) == "" {
			continue
		}
		taken[al] = true
	}

	type gitProbeResult struct {
		val string
		ok  bool
	}
	type gitHeadResult struct {
		sha string
		err error
	}
	topLevelCache := make(map[string]gitProbeResult)
	cachedGitTopLevel := func(dir string) (string, bool) {
		if entry, ok := topLevelCache[dir]; ok {
			return entry.val, entry.ok
		}
		root, isGit := gitRepoTopLevel(ctx, dir)
		topLevelCache[dir] = gitProbeResult{val: root, ok: isGit}
		return root, isGit
	}
	mainRepoCache := make(map[string]gitProbeResult)
	cachedGitMainRepo := func(dir string) (string, bool) {
		if entry, ok := mainRepoCache[dir]; ok {
			return entry.val, entry.ok
		}
		root, ok := gitMainRepoRoot(ctx, dir)
		mainRepoCache[dir] = gitProbeResult{val: root, ok: ok}
		return root, ok
	}
	cleanPathCache := make(map[string]string)
	cachedCleanPath := func(p string) string {
		if cleaned, ok := cleanPathCache[p]; ok {
			return cleaned
		}
		cleaned := evalCleanPath(p)
		cleanPathCache[p] = cleaned
		return cleaned
	}
	headCache := make(map[string]gitHeadResult)
	cachedHeadSHA := func(repo string) (string, error) {
		if entry, ok := headCache[repo]; ok {
			return entry.sha, entry.err
		}
		sha, err := runGit(ctx, repo, nil, "rev-parse", "--verify", "HEAD")
		headCache[repo] = gitHeadResult{sha: sha, err: err}
		return sha, err
	}
	refFormatCache := make(map[string]error)
	cachedCheckBranchRef := func(repo, branch string) error {
		key := repo + "\x00" + branch
		if err, ok := refFormatCache[key]; ok {
			return err
		}
		_, err := runGit(ctx, repo, nil, "check-ref-format", "--branch", branch)
		refFormatCache[key] = err
		return err
	}
	targetBranchCache := make(map[string]string)
	cachedChooseTargetBranch := func(repo string) string {
		if br, ok := targetBranchCache[repo]; ok {
			return br
		}
		slugSrc := r.Title
		zzSet(slugSrc == "" || slugSrc == "Ripple", &slugSrc, r.Goal)
		br := worktree.ChooseRippleTargetBranch(ctx, repo, r.ID, slugSrc)
		targetBranchCache[repo] = br
		return br
	}

	rippleDev := normalizeRippleDeviceID(r.DeviceID)
	rippleRemote := isRemoteAgentTask(state.TaskKindWorker, rippleDev)
	rippleMainRepo := ""
	if !rippleRemote {
		if strings.TrimSpace(r.RepoRoot) != "" {
			rippleMainRepo, _ = cachedGitMainRepo(r.RepoRoot)
		}
		if rippleMainRepo == "" && strings.TrimSpace(r.Workdir) != "" {
			rippleMainRepo, _ = cachedGitMainRepo(r.Workdir)
		}
	}

	var planned []plannedRippleMember
	var briefGroups []plannedRippleBriefGroup

	for _, req := range reqs {
		baseAlias, err := validateRippleAlias(req.Alias)
		if err != nil {
			return nil, nil, err
		}
		brief := strings.TrimSpace(req.Brief)
		if brief == "" && len(req.Tasks) == 0 {
			return nil, nil, fmt.Errorf("brief is required for member @%s", baseAlias)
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
			return nil, nil, fmt.Errorf("invalid role %q (expected worker, verifier, or reviewer)", req.Role)
		}
		type memberSpec struct {
			alias, groupName, brief string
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
					return nil, nil, err
				}
				fullBrief := sliceText
				if brief != "" {
					fullBrief = brief + "\n\nAssigned slice:\n" + sliceText
				}
				specs = append(specs, memberSpec{alias: alias, groupName: baseAlias, brief: fullBrief})
			}
		case req.Count > 1:
			if req.Count > 16 {
				return nil, nil, errors.New("count must be <= 16")
			}
			for i := 1; i <= req.Count; i++ {
				alias := fmt.Sprintf("%s-%d", baseAlias, i)
				if _, err := validateRippleAlias(alias); err != nil {
					return nil, nil, err
				}
				specs = append(specs, memberSpec{alias: alias, groupName: baseAlias, brief: brief})
			}
		default:
			specs = append(specs, memberSpec{alias: baseAlias, brief: brief})
		}
		if len(specs) == 0 {
			return nil, nil, errors.New("at least one member brief is required")
		}
		for _, sp := range specs {
			if taken[sp.alias] {
				return nil, nil, fmt.Errorf("member alias %q already exists in ripple %s", sp.alias, r.ID)
			}
			taken[sp.alias] = true
		}

		// Cross-repo safe inheritance: only inherit Ripple's workdir/projectId/workspaceId/deviceId
		// when the member did not explicitly override its target repository or device.
		explicitProject := strings.TrimSpace(req.ProjectID)
		explicitWorkdir := strings.TrimSpace(req.Workdir)
		explicitWorkspace := strings.TrimSpace(req.WorkspaceID)
		explicitDevice := strings.TrimSpace(req.DeviceID)
		explicitDeviceDiffers := explicitDevice != "" && !strings.EqualFold(normalizeRippleDeviceID(explicitDevice), rippleDev)
		explicitRepoOverride := explicitProject != "" || explicitWorkdir != "" || explicitWorkspace != "" || explicitDeviceDiffers

		var workdir, projectID, workspaceID, deviceID string
		if !explicitRepoOverride {
			workdir = strings.TrimSpace(r.Workdir)
			projectID = strings.TrimSpace(r.ProjectID)
			workspaceID = strings.TrimSpace(r.WorkspaceID)
			deviceID = rippleDev
		} else if explicitProject != "" {
			projectID = explicitProject
			sameProj := strings.TrimSpace(r.ProjectID) != "" && explicitProject == strings.TrimSpace(r.ProjectID)
			if explicitDevice != "" {
				deviceID = normalizeRippleDeviceID(explicitDevice)
			} else if sameProj {
				deviceID = rippleDev
			} else if autoDev, autoErr := h.resolveProjectAutoDevice(projectID, ""); autoErr != nil {
				return nil, nil, autoErr
			} else if autoDev != "" {
				deviceID = normalizeRippleDeviceID(autoDev)
			} else {
				deviceID = rippleDev
			}
			sameDev := deviceID == rippleDev
			if explicitWorkspace != "" {
				workspaceID = explicitWorkspace
			} else if sameProj && sameDev && explicitWorkdir == "" {
				workspaceID = strings.TrimSpace(r.WorkspaceID)
			}
			if explicitWorkdir != "" {
				workdir = explicitWorkdir
			} else if sameProj && sameDev && explicitWorkspace == "" {
				workdir = strings.TrimSpace(r.Workdir)
			}
		} else {
			deviceID = rippleDev
			if explicitDevice != "" {
				deviceID = normalizeRippleDeviceID(explicitDevice)
			}
			sameDev := deviceID == rippleDev
			if sameDev {
				workdir = explicitWorkdir
				workspaceID = explicitWorkspace
			} else {
				workdir = explicitWorkdir
				workspaceID = explicitWorkspace
			}
		}
		deviceID = normalizeRippleDeviceID(deviceID)
		remote := isRemoteAgentTask(state.TaskKindWorker, deviceID)

		if pm := strings.TrimSpace(req.PermissionMode); pm != "" {
			if _, err := config.NormalizePermissionMode(pm); err != nil {
				return nil, nil, err
			}
		}
		h.lanesMu.RLock()
		target := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
			Bot:                 &bot,
			RequestedHarness:    req.Harness,
			RequestedModel:      req.Model,
			UseSubagentDefaults: true,
		})
		targetHarness := target.Harness
		h.lanesMu.RUnlock()
		if !remote {
			if _, err := h.registry.Get(targetHarness); err != nil {
				return nil, nil, err
			}
		}
		resolvedWorkdir := workdir
		var memberMainRepo string
		if !remote {
			if projectID != "" {
				if resolvedWS, projectWorkdir, perr := h.prepareTaskProjectContext(ctx, projectID, req.FromRef, deviceID, workspaceID, resolvedWorkdir); perr != nil {
					return nil, nil, perr
				} else {
					if workspaceID == "" && resolvedWS != "" {
						workspaceID = resolvedWS
					}
					if projectWorkdir != "" {
						resolvedWorkdir = projectWorkdir
						workdir = projectWorkdir
					}
				}
			}
			if resolvedWorkdir == "" {
				resolvedWorkdir = bot.Workspace
			} else if !filepath.IsAbs(resolvedWorkdir) && bot.Workspace != "" {
				resolvedWorkdir = filepath.Join(bot.Workspace, resolvedWorkdir)
			}
			if explicitWorkdir != "" {
				if info, serr := os.Stat(resolvedWorkdir); serr != nil || !info.IsDir() {
					return nil, nil, fmt.Errorf("workdir %q for member @%s does not exist or is not a directory", resolvedWorkdir, baseAlias)
				}
				resolvedWorkdir = evalCleanPath(resolvedWorkdir)
				workdir = resolvedWorkdir
			}
			if callerBotID := callerBotIDFromContext(ctx); callerBotID != "" && workdir != "" {
				if err := h.checkPrivateBotWorkdirAccess(callerBotID, resolvedWorkdir); err != nil {
					return nil, nil, err
				}
			}
			if repoRoot, isGit := cachedGitTopLevel(resolvedWorkdir); isGit {
				memberMainRepo, _ = cachedGitMainRepo(repoRoot)
				if memberMainRepo == "" {
					memberMainRepo = repoRoot
				}
			}
		} else {
			if _, err := h.validateRemoteAgentNode(deviceID); err != nil {
				return nil, nil, err
			}
			if projectID != "" {
				if resolvedWS, projectWorkdir, perr := h.prepareTaskProjectContext(ctx, projectID, req.FromRef, deviceID, workspaceID, resolvedWorkdir); perr != nil {
					return nil, nil, perr
				} else {
					if workspaceID == "" && resolvedWS != "" {
						workspaceID = resolvedWS
					}
					if projectWorkdir != "" {
						resolvedWorkdir = projectWorkdir
						workdir = projectWorkdir
					}
				}
			}
		}
		isolation, err := normalizeTaskIsolation(req.Isolation)
		if err != nil {
			return nil, nil, err
		}
		if isolation == "" {
			if defaultIso := ResolveRippleWorktreeDefault(role); defaultIso == state.TaskIsolationWorktree {
				if !remote {
					if memberMainRepo != "" {
						if headSHA, herr := cachedHeadSHA(memberMainRepo); herr == nil && headSHA != "" {
							isolation = state.TaskIsolationWorktree
						}
					}
					isolation = cmp.Or(isolation, state.TaskIsolationCurrent)
				} else if projectID == "" && workspaceID == "" && workdir == "" {
					isolation = state.TaskIsolationCurrent
				}
			} else {
				isolation = defaultIso
			}
		}
		if !remote && isolation == state.TaskIsolationWorktree {
			if strings.TrimSpace(resolvedWorkdir) == "" {
				return nil, nil, errors.New("workdir is required for worktree isolation")
			}
			if memberMainRepo == "" {
				return nil, nil, fmt.Errorf("isolation %q requires workdir %q to be inside a git repository", state.TaskIsolationWorktree, resolvedWorkdir)
			}
			if headSHA, herr := cachedHeadSHA(memberMainRepo); herr != nil || headSHA == "" {
				return nil, nil, fmt.Errorf("git repository %q has no HEAD commit for worktree isolation: %w", memberMainRepo, herr)
			}
		}

		sameRepoAsRipple := false
		if !remote && !rippleRemote && rippleMainRepo != "" && memberMainRepo != "" {
			sameRepoAsRipple = cachedCleanPath(rippleMainRepo) == cachedCleanPath(memberMainRepo)
		} else if remote && rippleRemote && deviceID == rippleDev {
			sameRepoAsRipple = isSameRemoteRippleRepo(r.RepoRoot, r.Workdir, r.WorkspaceID, r.ProjectID, workdir, workspaceID, projectID)
		}

		setupCmd := strings.TrimSpace(req.SetupCmd)
		if setupCmd == "" && strings.TrimSpace(r.SetupCmd) != "" {
			if strings.TrimSpace(r.RepoRoot) == "" || sameRepoAsRipple {
				setupCmd = strings.TrimSpace(r.SetupCmd)
			}
		}

		// Resolve per-member targetBranch / landToMain for clean cross-repo landing.
		memberTargetBranch := strings.TrimSpace(req.TargetBranch)
		memberLandToMain := false
		switch {
		case memberTargetBranch != "":
			memberLandToMain = false
			if !remote {
				if memberMainRepo == "" {
					return nil, nil, fmt.Errorf("targetBranch %q for member @%s requires workdir to be inside a git repository", memberTargetBranch, baseAlias)
				}
				if berr := cachedCheckBranchRef(memberMainRepo, memberTargetBranch); berr != nil {
					return nil, nil, fmt.Errorf("invalid targetBranch %q for member @%s: %w", memberTargetBranch, baseAlias, berr)
				}
			}
		case req.LandToMain != nil && *req.LandToMain:
			memberTargetBranch = ""
			memberLandToMain = true
		case r.LandToMain:
			memberTargetBranch = ""
			memberLandToMain = true
		case strings.TrimSpace(r.TargetBranch) != "":
			memberTargetBranch = strings.TrimSpace(r.TargetBranch)
			memberLandToMain = false
			if !remote && memberMainRepo != "" {
				if berr := cachedCheckBranchRef(memberMainRepo, memberTargetBranch); berr != nil {
					return nil, nil, fmt.Errorf("invalid targetBranch %q for member @%s: %w", memberTargetBranch, baseAlias, berr)
				}
			}
		case !remote && isolation == state.TaskIsolationWorktree && memberMainRepo != "":
			if headSHA, herr := cachedHeadSHA(memberMainRepo); herr == nil && headSHA != "" {
				memberTargetBranch = cachedChooseTargetBranch(memberMainRepo)
			}
		}

		depRawAliases := normalizeRippleDepAliases(req.DependsOn)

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
		depSuffix := ""
		if len(depRawAliases) > 0 {
			tags := make([]string, 0, len(depRawAliases))
			for _, d := range depRawAliases {
				tags = append(tags, "@"+d)
			}
			depSuffix = " (after " + strings.Join(tags, ", ") + ")"
		}
		publicBody := strings.Join(mentionPrefix, " ") + depSuffix + " " + brief
		if len(req.Tasks) > 0 {
			var lines []string
			if lines = append(lines, strings.Join(mentionPrefix, " ")+depSuffix); brief != "" {
				lines = append(lines, brief)
			}
			for _, sp := range specs {
				lines = append(lines, fmt.Sprintf("- **@%s**: %s", sp.alias, firstLineSummary(sp.brief, 160)))
			}
			publicBody = strings.Join(lines, "\n")
		}
		bgIdx := len(briefGroups)
		briefGroups = append(briefGroups, plannedRippleBriefGroup{mentions: briefMentions, publicBody: publicBody})

		includeDirty := false
		if req.IncludeDirty != nil {
			includeDirty = *req.IncludeDirty
		}
		forkFrom := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(req.ForkFrom, "@")))
		for _, sp := range specs {
			memberBranch := ""
			if len(specs) == 1 {
				memberBranch = strings.TrimSpace(req.Branch)
			}
			planned = append(planned, plannedRippleMember{
				alias:            sp.alias,
				groupName:        sp.groupName,
				role:             role,
				brief:            sp.brief,
				briefGroupIdx:    bgIdx,
				workdir:          workdir,
				resolvedWorkdir:  resolvedWorkdir,
				setupCmd:         setupCmd,
				projectID:        projectID,
				workspaceID:      workspaceID,
				deviceID:         deviceID,
				remote:           remote,
				isolation:        isolation,
				includeDirty:     includeDirty,
				branch:           memberBranch,
				targetBranch:     memberTargetBranch,
				landToMain:       memberLandToMain,
				sameRepoAsRipple: sameRepoAsRipple,
				fromRef:          strings.TrimSpace(req.FromRef),
				harness:          req.Harness,
				model:            req.Model,
				permissionMode:   req.PermissionMode,
				forkFrom:         forkFrom,
				timeoutSec:       req.TimeoutSec,
				depRawAliases:    depRawAliases,
			})
		}
	}

	// Build lookup maps for planned members and resolve all dependsOn edges + DAG cycle validation.
	plannedByAlias := make(map[string]int, len(planned))
	plannedByGroup := make(map[string][]int)
	for i, pm := range planned {
		plannedByAlias[pm.alias] = i
		if pm.groupName != "" {
			plannedByGroup[pm.groupName] = append(plannedByGroup[pm.groupName], i)
		}
	}

	n := len(planned)
	adj := make([][]int, n)
	inDegree := make([]int, n)
	for i := range planned {
		pm := &planned[i]
		seenPlannedDep := make(map[int]bool)
		seenExistingDep := make(map[string]bool)
		for _, depAlias := range pm.depRawAliases {
			if depAlias == pm.alias {
				return nil, nil, fmt.Errorf("member @%s cannot depend on itself", pm.alias)
			}
			if depIdx, ok := plannedByAlias[depAlias]; ok {
				if !seenPlannedDep[depIdx] {
					seenPlannedDep[depIdx] = true
					pm.depPlannedIdxs = append(pm.depPlannedIdxs, depIdx)
					pm.depDisplayAlias = append(pm.depDisplayAlias, planned[depIdx].alias)
					adj[depIdx] = append(adj[depIdx], i)
					inDegree[i]++
				}
				continue
			}
			if groupIdxs, ok := plannedByGroup[depAlias]; ok && len(groupIdxs) > 0 {
				for _, depIdx := range groupIdxs {
					if depIdx == i {
						return nil, nil, fmt.Errorf("member @%s cannot depend on its own group %q", pm.alias, depAlias)
					}
					if !seenPlannedDep[depIdx] {
						seenPlannedDep[depIdx] = true
						pm.depPlannedIdxs = append(pm.depPlannedIdxs, depIdx)
						pm.depDisplayAlias = append(pm.depDisplayAlias, planned[depIdx].alias)
						adj[depIdx] = append(adj[depIdx], i)
						inDegree[i]++
					}
				}
				continue
			}
			if ex, ok := existingByAlias[depAlias]; ok {
				if ex.Status == state.TaskStatusFailed || ex.Status == state.TaskStatusCancelled {
					return nil, nil, fmt.Errorf("member @%s cannot depend on @%s (status: %s)", pm.alias, depAlias, ex.Status)
				}
				if !seenExistingDep[ex.ID] {
					seenExistingDep[ex.ID] = true
					pm.depExistingIDs = append(pm.depExistingIDs, ex.ID)
					pm.depDisplayAlias = append(pm.depDisplayAlias, ex.Alias)
				}
				continue
			}
			if exGroup, ok := existingByGroup[depAlias]; ok && len(exGroup) > 0 {
				addedAny := false
				for _, ex := range exGroup {
					if ex.Status == state.TaskStatusFailed || ex.Status == state.TaskStatusCancelled {
						return nil, nil, fmt.Errorf("member @%s cannot depend on group %q (@%s status: %s)", pm.alias, depAlias, ex.Alias, ex.Status)
					}
					if !seenExistingDep[ex.ID] {
						seenExistingDep[ex.ID] = true
						pm.depExistingIDs = append(pm.depExistingIDs, ex.ID)
						pm.depDisplayAlias = append(pm.depDisplayAlias, ex.Alias)
						addedAny = true
					}
				}
				if addedAny {
					continue
				}
			}
			return nil, nil, fmt.Errorf("member @%s depends on unknown member alias %q", pm.alias, depAlias)
		}
	}

	// Kahn's topological sort with deterministic original-index tie-breaker.
	order := make([]int, 0, n)
	visited := make([]bool, n)
	for len(order) < n {
		next := -1
		for i := 0; i < n; i++ {
			if !visited[i] && inDegree[i] == 0 {
				next = i
				break
			}
		}
		if next < 0 {
			var cycleAliases []string
			for i := 0; i < n; i++ {
				if !visited[i] {
					cycleAliases = append(cycleAliases, "@"+planned[i].alias)
				}
			}
			return nil, nil, fmt.Errorf("circular dependency detected among ripple members: %s", strings.Join(cycleAliases, ", "))
		}
		visited[next] = true
		order = append(order, next)
		for _, depOf := range adj[next] {
			inDegree[depOf]--
		}
	}

	// Remap depPlannedIdxs to the new topological positions.
	oldToNew := make([]int, n)
	sorted := make([]plannedRippleMember, n)
	for newIdx, oldIdx := range order {
		oldToNew[oldIdx] = newIdx
		sorted[newIdx] = planned[oldIdx]
	}
	for i := range sorted {
		if len(sorted[i].depPlannedIdxs) > 0 {
			remapped := make([]int, len(sorted[i].depPlannedIdxs))
			for j, oldDep := range sorted[i].depPlannedIdxs {
				remapped[j] = oldToNew[oldDep]
			}
			sorted[i].depPlannedIdxs = remapped
		}
	}
	return sorted, briefGroups, nil
}

func (h *Hub) spawnPlannedRippleMembers(ctx context.Context, r state.Ripple, planned []plannedRippleMember, briefGroups []plannedRippleBriefGroup) ([]state.BotTask, error) {
	if len(planned) == 0 {
		return []state.BotTask{}, nil
	}
	groupPostSeq := make([]int64, len(briefGroups))
	for i, bg := range briefGroups {
		briefPost, err := h.store.AppendRipplePost(state.RipplePost{
			RippleID:    r.ID,
			BotID:       r.BotID,
			AuthorKind:  state.RippleAuthorCoordinator,
			AuthorID:    "coordinator",
			AuthorAlias: "coordinator",
			Mentions:    bg.mentions,
			Kind:        state.RipplePostKindBrief,
			Body:        bg.publicBody,
		})
		if err != nil {
			return nil, err
		}
		groupPostSeq[i] = briefPost.Seq
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: briefPost})
	}

	spawned := make([]state.BotTask, 0, len(planned))
	spawnedIDByIdx := make([]string, len(planned))
	for i, pm := range planned {
		var depIDs []string
		depIDs = append(depIDs, pm.depExistingIDs...)
		for _, depIdx := range pm.depPlannedIdxs {
			depIDs = append(depIDs, spawnedIDByIdx[depIdx])
		}
		forkContext := ""
		if pm.forkFrom != "" {
			forkContext = h.buildRippleForkContext(r, pm.forkFrom)
		}
		promptCtx := rippleMemberPromptContext{
			projectID:        pm.projectID,
			deviceID:         pm.deviceID,
			workdir:          pm.workdir,
			targetBranch:     pm.targetBranch,
			dependsOnAliases: pm.depDisplayAlias,
		}
		if pm.sameRepoAsRipple && strings.TrimSpace(r.TargetWorktreePath) != "" && strings.TrimSpace(r.TargetBranch) == strings.TrimSpace(pm.targetBranch) {
			promptCtx.targetWorktreePath = r.TargetWorktreePath
		}
		workerPrompt := formatRippleMemberInitialPromptWithContext(r, pm.alias, pm.role, pm.brief, forkContext, promptCtx)
		var lastReadSeq int64
		if pm.briefGroupIdx >= 0 && pm.briefGroupIdx < len(groupPostSeq) {
			lastReadSeq = groupPostSeq[pm.briefGroupIdx]
		}
		task, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:          r.BotID,
			Kind:           state.TaskKindWorker,
			Title:          "@" + pm.alias,
			Prompt:         workerPrompt,
			DeviceID:       pm.deviceID,
			WorkspaceID:    pm.workspaceID,
			ProjectID:      pm.projectID,
			FromRef:        pm.fromRef,
			Branch:         pm.branch,
			TargetBranch:   pm.targetBranch,
			LandToMain:     pm.landToMain,
			Isolation:      pm.isolation,
			IncludeDirty:   pm.includeDirty,
			SetupCmd:       pm.setupCmd,
			RippleID:       r.ID,
			Alias:          pm.alias,
			Role:           pm.role,
			GroupName:      pm.groupName,
			LastReadSeq:    lastReadSeq,
			ForkedFrom:     pm.forkFrom,
			DependsOn:      depIDs,
			Harness:        pm.harness,
			Model:          pm.model,
			PermissionMode: pm.permissionMode,
			Workdir:        pm.workdir,
			Delivery:       state.TaskDeliverySilent,
			TimeoutSec:     pm.timeoutSec,
		})
		if err != nil {
			for _, prev := range spawned {
				_, _ = h.cancelTask(prev.ID, true)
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
		outTask := *task
		if len(pm.depDisplayAlias) > 0 {
			outTask.DependsOnAliases = append([]string(nil), pm.depDisplayAlias...)
		}
		spawnedIDByIdx[i] = outTask.ID
		spawned = append(spawned, outTask)
	}
	return spawned, nil
}

func (h *Hub) AddRippleMembers(ctx context.Context, rippleID string, req RippleAddMembersRequest) ([]state.BotTask, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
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
	existing, _ := h.store.ListRippleMembers(r.ID)
	planned, briefGroups, err := h.planRippleMembers(ctx, bot, r, existing, []RippleAddMembersRequest{req})
	if err != nil {
		return nil, err
	}
	spawned, err := h.spawnPlannedRippleMembers(ctx, r, planned, briefGroups)
	if err != nil {
		return nil, err
	}
	h.broadcastRippleUpdated(r.ID)
	return spawned, nil
}

type rippleMemberPromptContext struct {
	projectID          string
	deviceID           string
	workdir            string
	targetBranch       string
	targetWorktreePath string
	dependsOnAliases   []string
}

func formatRippleMemberInitialPrompt(r state.Ripple, alias, role, brief, forkContext string) string {
	return formatRippleMemberInitialPromptWithContext(r, alias, role, brief, forkContext, rippleMemberPromptContext{
		projectID:          r.ProjectID,
		deviceID:           r.DeviceID,
		workdir:            r.Workdir,
		targetBranch:       r.TargetBranch,
		targetWorktreePath: r.TargetWorktreePath,
	})
}

func formatRippleMemberInitialPromptWithContext(r state.Ripple, alias, role, brief, forkContext string, mc rippleMemberPromptContext) string {
	var b strings.Builder
	b.Grow(1024 + len(r.Title) + len(r.ID)*3 + len(r.Goal) + len(mc.projectID) + len(mc.deviceID) + len(mc.workdir) + len(mc.targetBranch)*2 + len(mc.targetWorktreePath)*2 + len(forkContext) + len(alias) + len(role) + len(brief))
	b.WriteString("[Ripple Member Session]\nRipple: ")
	b.WriteString(r.Title)
	b.WriteString(" (id=")
	b.WriteString(r.ID)
	b.WriteString(")\nOverall goal: ")
	b.WriteString(r.Goal)
	if strings.TrimSpace(mc.projectID) != "" {
		b.WriteString("\nProject ID: ")
		b.WriteString(mc.projectID)
	}
	if strings.TrimSpace(mc.deviceID) != "" && mc.deviceID != "local" {
		b.WriteString("\nExecution device: ")
		b.WriteString(mc.deviceID)
	}
	if strings.TrimSpace(mc.workdir) != "" {
		b.WriteString("\nProject workdir: ")
		b.WriteString(mc.workdir)
	}
	if strings.TrimSpace(mc.targetBranch) != "" {
		b.WriteString("\nTarget integration branch: ")
		b.WriteString(mc.targetBranch)
		if strings.TrimSpace(mc.targetWorktreePath) != "" {
			b.WriteString(" (integration worktree: ")
			b.WriteString(mc.targetWorktreePath)
			b.WriteByte(')')
		}
	}
	if len(mc.dependsOnAliases) > 0 {
		tags := make([]string, 0, len(mc.dependsOnAliases))
		for _, dep := range mc.dependsOnAliases {
			tags = append(tags, "@"+dep)
		}
		b.WriteString("\nDepends on: ")
		b.WriteString(strings.Join(tags, ", "))
	}
	b.WriteString("\n\nExecution rules:\n- Focus strictly on your assigned slice/files; respect other members' ownership.\n- Run relevant local checks or tests for your changes before finishing.\n- On blockers, missing credentials, or decisions needing user input, use interactive primitives (`request_secret`, `request_takeover`, `send_card`) or escalate to `@coordinator`.\n- End with a concise, evidence-backed summary (changed files, verification commands/results, any risks or blockers). Your final output is automatically recorded and reported to @coordinator. If a wake-up requires no action or reply, output ONLY `NO_REPLY` to finish silently without posting.\n- Use `pebble ripple post --id ")
	b.WriteString(r.ID)
	b.WriteString(" --body \"...\"` when you need to coordinate mid-run or explicitly ping a teammate (bare `@alias` outside code spans wakes them; wrap names in backticks `` `@alias` `` for passive references).")
	if strings.TrimSpace(forkContext) != "" {
		b.WriteString("\n\n")
		b.WriteString(forkContext)
	}
	// Place per-member identity & role lines directly above Assigned brief so all sibling workers share a maximal identical prefix.
	b.WriteString("\n\nYour alias: @")
	b.WriteString(alias)
	b.WriteString(" | Role: ")
	b.WriteString(role)
	if role == state.TaskRoleVerifier || role == state.TaskRoleReviewer {
		b.WriteString("\n\nReview role note: inspect worker diffs via `pebble ripple diff --id ")
		b.WriteString(r.ID)
		b.WriteString(" --alias <worker>`, locate each worker's isolated `worktreePath` via `pebble ripple status --id ")
		b.WriteString(r.ID)
		b.WriteString("`, and run build/test checks inside that `worktreePath`.")
		if strings.TrimSpace(mc.targetBranch) != "" && strings.TrimSpace(mc.targetWorktreePath) != "" {
			b.WriteString(" If reviewing landed changes on `")
			b.WriteString(mc.targetBranch)
			b.WriteString("`, inspect and test inside `")
			b.WriteString(mc.targetWorktreePath)
			b.WriteString("`.")
		}
		b.WriteString(" Report concrete pass/fail findings and risks clearly for @coordinator.")
	}
	b.WriteString("\n\nAssigned brief:\n")
	b.WriteString(brief)
	return b.String()
}

func (h *Hub) buildRippleUpstreamDepsContext(rippleID string, depIDs []string) string {
	if h == nil || h.store == nil || len(depIDs) == 0 {
		return ""
	}
	const maxPerDepRunes = 1200
	const maxTotalRunes = 4800
	var lines []string
	lines = append(lines, "[Upstream Dependencies Completed]")
	usedRunes := 0
	for _, depID := range depIDs {
		dep, ok, err := h.store.GetBotTask(depID)
		if err != nil || !ok {
			continue
		}
		label := dep.ID
		if strings.TrimSpace(dep.Alias) != "" {
			label = "@" + strings.TrimSpace(dep.Alias)
		}
		var meta []string
		meta = append(meta, "status="+dep.Status)
		if strings.TrimSpace(dep.Workdir) != "" {
			meta = append(meta, "workdir="+dep.Workdir)
		}
		if strings.TrimSpace(dep.WorktreePath) != "" {
			meta = append(meta, "worktreePath="+dep.WorktreePath)
		}
		if strings.TrimSpace(dep.WorktreeBranch) != "" {
			meta = append(meta, "branch="+dep.WorktreeBranch)
		}
		if strings.TrimSpace(dep.TargetBranch) != "" {
			meta = append(meta, "targetBranch="+dep.TargetBranch)
		}
		entry := fmt.Sprintf("- %s (%s)", label, strings.Join(meta, ", "))
		if out := strings.TrimSpace(dep.Output); out != "" {
			remaining := maxTotalRunes - usedRunes
			if remaining > 0 {
				capRunes := min(maxPerDepRunes, remaining)
				excerpt := truncateRunes(out, capRunes)
				usedRunes += len([]rune(excerpt))
				entry += "\n  Summary: " + excerpt
			}
		}
		lines = append(lines, entry)
	}
	if len(lines) <= 1 {
		return ""
	}
	if strings.TrimSpace(rippleID) != "" {
		lines = append(lines, fmt.Sprintf("Inspect full board posts via `pebble ripple read --id %s` or worker diffs via `pebble ripple diff --id %s --alias <alias>`.", rippleID, rippleID))
	}
	return strings.Join(lines, "\n")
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
	if lines = append(lines, "["+header+"]"); t.Alias != "" {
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
				if text = strings.TrimSpace(text); text == "" {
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
	authorKind, authorID, authorAlias := strings.ToLower(strings.TrimSpace(req.AuthorKind)), strings.TrimSpace(req.AuthorID), strings.ToLower(strings.TrimSpace(strings.TrimPrefix(req.AuthorAlias, "@")))
	if authorID != "" && (authorKind == "" || authorKind == state.RippleAuthorWorker) && authorID != "coordinator" && authorID != "user" && authorID != "system" {
		if t, found, _ := h.store.GetBotTask(authorID); found && t.RippleID == r.ID {
			authorKind, authorAlias = state.RippleAuthorWorker, cmp.Or(authorAlias, t.Alias)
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
			authorKind, authorAlias = state.RippleAuthorCoordinator, "coordinator"
		default:
			authorKind = state.RippleAuthorWorker
		}
	}
	authorAlias = cmp.Or(authorAlias, authorKind)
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
	if authorKind == state.RippleAuthorWorker {
		filtered, sawAll := make([]string, 0, len(mentions)), false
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
		if hop == 0 {
			if prev, err := h.store.LatestRipplePost(r.ID); err == nil && prev != nil && prev.AuthorKind == state.RippleAuthorWorker {
				hop = prev.Hop + 1
			}
		}
	} else {
		hop = 0
	}
	post, err := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: authorKind, AuthorID: authorID, AuthorAlias: authorAlias, Mentions: mentions, Kind: postKind, Body: body, Attachments: req.Attachments, Hop: hop})
	if err != nil {
		return nil, err
	}
	if authorKind == state.RippleAuthorWorker && authorID != "" {
		if t, found, _ := h.store.GetBotTask(authorID); found && post.Seq > t.LastReadSeq {
			hasUnreadOther := false
			if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, authorID, 1); pErr == nil && len(pend) > 0 {
				hasUnreadOther = true
			}
			if !hasUnreadOther && post.Seq-1 > t.LastReadSeq {
				const scanLimit = 50
				if between, bErr := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: t.LastReadSeq, UpToSeq: post.Seq - 1, Limit: scanLimit}); bErr != nil {
					hasUnreadOther = true
				} else {
					for _, bp := range between {
						if bp.AuthorID != authorID {
							hasUnreadOther = true
							break
						}
					}
					zzSet(!hasUnreadOther && len(between) == scanLimit && between[len(between)-1].Seq < post.Seq-1, &hasUnreadOther, true)
				}
			}
			if !hasUnreadOther {
				_ = h.store.UpdateBotTaskLastReadSeq(authorID, post.Seq)
			}
		}
	} else if authorKind == state.RippleAuthorCoordinator && post.Seq > r.CoordinatorReadSeq {
		hasUnreadOther := false
		if post.Seq-1 > r.CoordinatorReadSeq {
			const scanLimit = 50
			if between, bErr := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: r.CoordinatorReadSeq, UpToSeq: post.Seq - 1, Limit: scanLimit}); bErr != nil {
				hasUnreadOther = true
			} else {
				for _, bp := range between {
					if bp.AuthorKind != state.RippleAuthorCoordinator {
						hasUnreadOther = true
						break
					}
				}
				zzSet(!hasUnreadOther && len(between) == scanLimit && between[len(between)-1].Seq < post.Seq-1, &hasUnreadOther, true)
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
	h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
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
	budgetExceeded := r.MaxTurns > 0 && r.TotalTurns >= r.MaxTurns
	if hopExceeded := post.AuthorKind == state.RippleAuthorWorker && post.Hop >= maxRipplePingPongHop; budgetExceeded || hopExceeded {
		reason := fmt.Sprintf("Ripple turn budget reached (%d/%d).", r.TotalTurns, r.MaxTurns)
		if hopExceeded {
			reason = fmt.Sprintf("Worker-to-worker ping-pong limit reached (%d hops).", post.Hop)
		}
		if post.AuthorKind != state.RippleAuthorSystem {
			if sysPost, err := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Mentions: []string{"coordinator"}, Kind: state.RipplePostKindSystem, Body: fmt.Sprintf("@coordinator %s Pausing automatic worker wakeups; please review the board and decide next steps.", reason)}); err == nil {
				h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: sysPost})
				h.broadcastRippleUpdated(r.ID)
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
	wakeAll, wakeCoord, wokenTaskIDs := mentionSet["all"], mentionSet["coordinator"] || (post.AuthorKind == state.RippleAuthorUser && len(post.Mentions) == 0), make(map[string]bool)
	for _, m := range members {
		if m.Status == state.TaskStatusCancelled || m.Status == state.TaskStatusFailed {
			continue
		}
		if m.Status == state.TaskStatusPausedQuota && post.AuthorKind == state.RippleAuthorSystem {
			continue
		}
		if m.ID == post.AuthorID || strings.EqualFold(m.Alias, post.AuthorAlias) {
			continue
		}
		explicitMatch := mentionSet[strings.ToLower(m.Alias)] || (m.GroupName != "" && mentionSet[strings.ToLower(m.GroupName)])
		if m.Status == state.TaskStatusCompleted {
			if !explicitMatch {
				continue
			}
			if (m.Isolation == state.TaskIsolationWorktree || m.Isolation == state.TaskIsolationTempDir) && strings.TrimSpace(m.WorktreePath) == "" {
				continue
			}
		}
		if matched := wakeAll || explicitMatch; !matched || wokenTaskIDs[m.ID] {
			continue
		}
		if wokenTaskIDs[m.ID] = true; m.Status == state.TaskStatusPausedQuota {
			if _, err := h.store.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: m.ID, Source: "ripple:" + r.ID, BoardSeq: post.Seq, PayloadJSON: "{}"}); err != nil {
				log.Printf("[ripple] enqueue paused member @%s (task=%s) failed: %v", m.Alias, m.ID, err)
				h.alertRippleMemberWakeFailure(r, m, err, post.AuthorKind)
			}
			continue
		}
		if err := h.enqueueRippleTaskDeliveryAndWake(ctx, m.ID, r.ID, post.Seq); err != nil {
			log.Printf("[ripple] wake member @%s (task=%s) failed: %v", m.Alias, m.ID, err)
			h.alertRippleMemberWakeFailure(r, m, err, post.AuthorKind)
		} else {
			h.clearRippleWakeFailureActive(r.ID, m.ID)
		}
	}
	if wakeCoord && post.AuthorKind != state.RippleAuthorCoordinator {
		h.wakeRippleCoordinator(r, post)
	}
}

const maxRippleUnreadDigestPosts = 50

func (h *Hub) buildRippleUnreadDigest(r state.Ripple, afterSeq, upToSeq int64) string {
	digest, _ := h.buildRippleUnreadDigestForMember(r, afterSeq, upToSeq, "")
	return digest
}
func (h *Hub) buildRippleUnreadDigestForMember(r state.Ripple, afterSeq, upToSeq int64, selfTaskID string) (string, int64) {
	fallback := fmt.Sprintf("[Ripple %s board update #%d] Check the board (`pebble ripple read --id %s`) and reply in ordinary text (auto-posted to `@coordinator`; output `NO_REPLY` if no action is needed, or use `pebble ripple post --id %s --body \"...\"` only to ping a teammate).", r.ID, upToSeq, r.ID, r.ID)
	if selfTaskID == "" {
		fallback = fmt.Sprintf("[Ripple %s board update #%d] Check the board (`pebble ripple read --id %s`) and steer teammates via `pebble ripple post --id %s --body \"@alias ...\"` if needed.", r.ID, upToSeq, r.ID, r.ID)
	}
	if h.store == nil {
		return fallback, 0
	}
	posts, err := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{AfterSeq: afterSeq, UpToSeq: upToSeq, Latest: true, Limit: maxRippleUnreadDigestPosts + 1})
	if err != nil || len(posts) == 0 {
		return fallback, 0
	}
	omitted := 0
	if len(posts) > maxRippleUnreadDigestPosts {
		posts = posts[len(posts)-maxRippleUnreadDigestPosts:]
		if n, cerr := h.store.CountRipplePostsInRange(r.ID, afterSeq, posts[0].Seq-1); cerr == nil && n > 0 {
			omitted = n
		} else {
			omitted = 1
		}
	}
	var lines []string
	if lines = append(lines, fmt.Sprintf("[Ripple Board Updates: %s (id=%s)]", r.Title, r.ID)); omitted > 0 {
		lines = append(lines, fmt.Sprintf("[... %d earlier unread post(s) omitted; run `pebble ripple read --id %s --after-seq %d` to inspect earlier messages]", omitted, r.ID, afterSeq))
	}
	included := 0
	var deliveredSeq int64
	for _, p := range posts {
		if upToSeq > 0 && p.Seq > upToSeq {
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
		if p.Seq > deliveredSeq {
			deliveredSeq = p.Seq
		}
	}
	if included == 0 {
		return fallback, 0
	}
	if selfTaskID != "" {
		lines = append(lines, fmt.Sprintf("Reply in ordinary text (auto-posted to `@coordinator`), output `NO_REPLY` if silent, or use `pebble ripple post --id %s --body \"...\"` only for mid-run updates or pinging a teammate.", r.ID))
	} else {
		lines = append(lines, fmt.Sprintf("To steer or reply to a teammate on the board, run `pebble ripple post --id %s --body \"@alias ...\"`.", r.ID))
	}
	return strings.Join(lines, "\n\n"), deliveredSeq
}

type pendingCoordWake struct {
	ripple     state.Ripple
	latestSeq  int64
	cancelCh   chan struct{}
	cancelOnce sync.Once
}

func (w *pendingCoordWake) cancel() {
	if w != nil {
		w.cancelOnce.Do(func() { close(w.cancelCh) })
	}
}

type rippleCoordWakeRegistry struct {
	mu      sync.Mutex
	pending map[string]*pendingCoordWake
	flushMu sync.Mutex
	window  time.Duration
}

var rippleCoordCoalescersMu sync.Mutex
var rippleCoordCoalescers = make(map[*Hub]*rippleCoordWakeRegistry)

func (h *Hub) rippleCoordWakeReg(create bool) *rippleCoordWakeRegistry {
	if h == nil {
		return nil
	}
	rippleCoordCoalescersMu.Lock()
	defer rippleCoordCoalescersMu.Unlock()
	reg, ok := rippleCoordCoalescers[h]
	if !ok && create {
		reg = &rippleCoordWakeRegistry{pending: make(map[string]*pendingCoordWake)}
		rippleCoordCoalescers[h] = reg
	}
	return reg
}
func (h *Hub) setRippleCoordWakeWindow(d time.Duration) {
	if h == nil {
		return
	}
	reg := h.rippleCoordWakeReg(true)
	reg.mu.Lock()
	reg.window = d
	reg.mu.Unlock()
}
func (h *Hub) maybePruneRippleCoordWakeRegistry(reg *rippleCoordWakeRegistry) {
	if h == nil || reg == nil {
		return
	}
	rippleCoordCoalescersMu.Lock()
	defer rippleCoordCoalescersMu.Unlock()
	if rippleCoordCoalescers[h] != reg {
		return
	}
	reg.mu.Lock()
	empty := len(reg.pending) == 0 && (reg.window == 0 || h.isClosed())
	reg.mu.Unlock()
	if empty {
		delete(rippleCoordCoalescers, h)
	}
}
func (h *Hub) cleanupRippleCoordWakeRegistry() {
	if h == nil {
		return
	}
	rippleCoordCoalescersMu.Lock()
	reg := rippleCoordCoalescers[h]
	delete(rippleCoordCoalescers, h)
	rippleCoordCoalescersMu.Unlock()
	if reg == nil {
		return
	}
	reg.mu.Lock()
	for id, wake := range reg.pending {
		wake.cancel()
		delete(reg.pending, id)
	}
	reg.mu.Unlock()
}
func (h *Hub) cancelRippleCoordWake(rippleID string) {
	if rippleID = strings.TrimSpace(rippleID); h == nil || rippleID == "" {
		return
	}
	reg := h.rippleCoordWakeReg(false)
	if reg == nil {
		return
	}
	reg.mu.Lock()
	if wake, ok := reg.pending[rippleID]; ok {
		wake.cancel()
		delete(reg.pending, rippleID)
	}
	reg.mu.Unlock()
	h.maybePruneRippleCoordWakeRegistry(reg)
}
func (h *Hub) hasPendingRippleCoordWake(rippleID string) bool {
	if h == nil || strings.TrimSpace(rippleID) == "" {
		return false
	}
	reg := h.rippleCoordWakeReg(false)
	if reg == nil {
		return false
	}
	reg.mu.Lock()
	_, ok := reg.pending[rippleID]
	reg.mu.Unlock()
	return ok
}
func (h *Hub) isBotLaneBusyOrQueued(botID string) bool {
	if h == nil || strings.TrimSpace(botID) == "" {
		return false
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return false
	}
	return lane.busy.Load() || lane.queued.Load() > 0
}
func (h *Hub) wakeRippleCoordinator(r state.Ripple, latest state.RipplePost) {
	if h == nil || h.isClosed() || h.IsDraining() || h.store == nil {
		return
	}
	if strings.TrimSpace(r.ID) == "" {
		return
	}
	if h.bgCtx == nil {
		h.flushRippleCoordinatorWake(r, latest.Seq)
		return
	}
	reg := h.rippleCoordWakeReg(true)
	reg.mu.Lock()
	if existing, ok := reg.pending[r.ID]; ok {
		if latest.Seq > existing.latestSeq {
			existing.latestSeq = latest.Seq
		}
		if r.CoordinatorReadSeq > existing.ripple.CoordinatorReadSeq {
			existing.ripple.CoordinatorReadSeq = r.CoordinatorReadSeq
		}
		if strings.TrimSpace(r.BotID) != "" {
			existing.ripple.BotID = r.BotID
		}
		if strings.TrimSpace(r.Title) != "" {
			existing.ripple.Title = r.Title
		}
		reg.mu.Unlock()
		return
	}
	wake := &pendingCoordWake{ripple: r, latestSeq: latest.Seq, cancelCh: make(chan struct{})}
	reg.pending[r.ID] = wake
	delay := reg.window
	zzSet(delay <= 0, &delay, defaultRippleCoordWakeCoalesceWindow)
	reg.mu.Unlock()
	if !h.GoBackground(func() { h.runPendingCoordWake(reg, r.ID, wake, delay) }) {
		reg.mu.Lock()
		if reg.pending[r.ID] == wake {
			delete(reg.pending, r.ID)
		}
		reg.mu.Unlock()
		wake.cancel()
		h.maybePruneRippleCoordWakeRegistry(reg)
	}
}
func (h *Hub) runPendingCoordWake(reg *rippleCoordWakeRegistry, rippleID string, wake *pendingCoordWake, delay time.Duration) {
	defer h.maybePruneRippleCoordWakeRegistry(reg)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-h.bgCtx.Done():
			reg.mu.Lock()
			if reg.pending[rippleID] == wake {
				delete(reg.pending, rippleID)
			}
			reg.mu.Unlock()
			return
		case <-wake.cancelCh:
			reg.mu.Lock()
			if reg.pending[rippleID] == wake {
				delete(reg.pending, rippleID)
			}
			reg.mu.Unlock()
			return
		case <-timer.C:
		}
		if h.isClosed() || h.IsDraining() {
			reg.mu.Lock()
			if reg.pending[rippleID] == wake {
				delete(reg.pending, rippleID)
			}
			reg.mu.Unlock()
			return
		}
		reg.mu.Lock()
		if reg.pending[rippleID] != wake {
			reg.mu.Unlock()
			return
		}
		botID := wake.ripple.BotID
		reg.mu.Unlock()
		if h.isBotLaneBusyOrQueued(botID) {
			timer.Reset(delay)
			continue
		}
		reg.mu.Lock()
		if reg.pending[rippleID] != wake {
			reg.mu.Unlock()
			return
		}
		r, targetSeq := wake.ripple, wake.latestSeq
		delete(reg.pending, rippleID)
		reg.mu.Unlock()
		reg.flushMu.Lock()
		h.flushRippleCoordinatorWake(r, targetSeq)
		reg.flushMu.Unlock()
		return
	}
}
func (h *Hub) flushRippleCoordinatorWake(r state.Ripple, latestSeq int64) {
	if h == nil || h.isClosed() || h.IsDraining() || h.store == nil {
		return
	}
	if fresh, found, ferr := h.store.GetRipple(r.ID); ferr == nil && found {
		if state.IsRippleTerminalStatus(fresh.Status) {
			return
		}
		if fresh.CoordinatorReadSeq > r.CoordinatorReadSeq {
			r.CoordinatorReadSeq = fresh.CoordinatorReadSeq
		}
		if strings.TrimSpace(fresh.Title) != "" {
			r.Title = fresh.Title
		}
	}
	upToSeq := latestSeq
	if head, err := h.store.LatestRipplePost(r.ID); err == nil && head != nil && head.Seq > upToSeq {
		upToSeq = head.Seq
	}
	if upToSeq > 0 && r.CoordinatorReadSeq >= upToSeq {
		return
	}
	digest, deliveredSeq := h.buildRippleUnreadDigestForMember(r, r.CoordinatorReadSeq, upToSeq, "")
	if upToSeq > 0 && deliveredSeq == 0 {
		return
	}
	memberSummary, summaryBlock := h.buildRippleCoordinatorMemberSummary(r), ""
	if memberSummary != "" {
		summaryBlock = "\n\n" + memberSummary
	}
	coordinatorPrompt := fmt.Sprintf("%s%s\n\n[Coordinator Reminder: You are coordinating Ripple %s (%s). Review the progress and changed files above. For changes touching core capabilities, shared contracts, security/data layers, or overlapping files across workers, dispatch an independent reviewer (`pebble ripple add --id %s --alias review-<topic> --role reviewer --brief \"...\"`) or inspect diffs (`pebble ripple diff --id %s --alias <worker>`). When verified, land worktrees (`pebble ripple land --id %s --alias <worker> --remove-worktree`), close the Ripple (`pebble ripple close --id %s --cleanup-worktrees`), and ensure verified changes merge directly to `main` (start with `--land-to-main`, or merge the integration branch into `main` before closing) unless explicitly held for review, then give the user a concise update in plain language (reply with ONLY `NO_REPLY` to stay silent while waiting on parallel workers; plain text is delivered automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls — if you ran more tools after a mid-turn update, your final non-`NO_REPLY` reply is delivered). For blockers or decisions needing user input, escalate via `send_card`, `request_secret`, or `request_takeover`.]", digest, summaryBlock, r.ID, r.Title, r.ID, r.ID, r.ID, r.ID)
	if _, err := h.SendAsync(r.BotID, coordinatorPrompt, SendOptions{Source: "ripple:" + r.ID}); err != nil {
		log.Printf("[ripple] wake coordinator bot=%s for ripple=%s failed: %v", r.BotID, r.ID, err)
		h.alertRippleCoordinatorWakeFailure(r, err)
		return
	}
	h.clearRippleWakeFailureActive(r.ID, "coordinator")
	if deliveredSeq > 0 {
		if cur, ok, err := h.store.GetRipple(r.ID); err == nil && ok {
			if deliveredSeq > cur.CoordinatorReadSeq {
				cur.CoordinatorReadSeq = deliveredSeq
				_ = h.store.UpdateRipple(cur)
			}
		} else if deliveredSeq > r.CoordinatorReadSeq {
			r.CoordinatorReadSeq = deliveredSeq
			_ = h.store.UpdateRipple(r)
		}
	}
}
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
	newHarness, newModel := strings.TrimSpace(req.Harness), strings.TrimSpace(req.Model)
	if newHarness == "" && newModel == "" {
		return nil, errors.New("harness or model is required")
	}
	remote := isRemoteAgentTask(member.Kind, member.DeviceID)
	if newHarness != "" && !remote {
		if _, err := h.registry.Get(newHarness); err != nil {
			return nil, err
		}
	}
	defaultModelForNewHarness := ""
	if newHarness != "" && newModel == "" {
		h.lanesMu.RLock()
		defaultModelForNewHarness = ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
			RequestedHarness: newHarness,
		}).Model
		h.lanesMu.RUnlock()
	}
	var prevHarness, prevModel string
	var wasPaused bool
	for {
		h.tasksMu.Lock()
		if st := h.getTaskStateLocked(member.ID); st != nil && st.op != "" {
			op := st.op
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
		if member = fresh; member.Status != state.TaskStatusWaiting && member.Status != state.TaskStatusPausedQuota && member.Status != state.TaskStatusCompleted {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("member @%s must be completed, waiting, or paused_quota to switch model (current: %s)", member.Alias, member.Status)
		}
		if member.Status == state.TaskStatusCompleted && (member.Isolation == state.TaskIsolationWorktree || member.Isolation == state.TaskIsolationTempDir) && strings.TrimSpace(member.WorktreePath) == "" {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("member @%s workspace was already removed", member.Alias)
		}
		if run := h.activeTaskRunLocked(member.ID); run != nil {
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
		harnessChanged := false
		if newHarness != "" && newHarness != member.Harness {
			h.switchTaskHarnessBinding(&member, prevHarness, prevModel, newHarness)
			if harnessChanged = true; newModel == "" {
				member.Model = defaultModelForNewHarness
				if incoming, found, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, member.ID, newHarness); err == nil && found && strings.TrimSpace(incoming.LastModel) != "" {
					member.Model = strings.TrimSpace(incoming.LastModel)
				}
			}
		}
		if newModel != "" {
			if !harnessChanged {
				h.applyTaskSameHarnessModelSwitch(&member, prevModel, newModel)
			} else {
				member.LastContextWindowTokens = 0
			}
			member.Model = newModel
		}
		if wasPaused = member.Status == state.TaskStatusPausedQuota; wasPaused {
			member.Status = state.TaskStatusCompleted
		}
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
	sysPost, err := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Mentions: []string{member.Alias}, Kind: state.RipplePostKindSystem, Body: fmt.Sprintf("Switched @%s from `%s/%s` to `%s/%s`%s.", member.Alias, prevHarness, prevModel, member.Harness, member.Model, reasonSuffix)})
	if err == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: sysPost})
	}
	h.hydrateTaskLiveState(&member)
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
	if cur, found, gerr := h.store.GetBotTask(taskID); gerr == nil && found && (cur.Status == state.TaskStatusWaiting || cur.Status == state.TaskStatusPausedQuota) {
		cur.Status, cur.Error = state.TaskStatusCompleted, ""
		if cur.FinishedAt == "" {
			cur.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		_ = h.store.UpdateBotTask(cur)
		completed = &cur
	}
	h.tasksMu.Unlock()
	if completed != nil {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, completed.ID)
		_, _ = h.store.AppendBotTaskEvent(completed.ID, completed.BotID, state.TaskEventStatus, map[string]any{"status": state.TaskStatusCompleted})
		h.hydrateTaskLiveState(completed)
		h.broadcast(Event{Type: "task_completed", BotID: completed.BotID, Payload: *completed})
		h.notifyTaskWaiters(completed.ID)
		if strings.TrimSpace(rippleID) != "" {
			h.broadcastRippleUpdated(rippleID)
		}
	}
}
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
	if landErr == nil && removeWorktree {
		h.completeRippleMemberAfterWorktreeRemoval(member.ID, r.ID)
	}
	var body string
	if landErr != nil {
		body = fmt.Sprintf("Failed to land @%s changes: %v", member.Alias, landErr)
	} else if res.Clean {
		body = fmt.Sprintf("Landed @%s (no file changes).", member.Alias)
	} else {
		if body = fmt.Sprintf("Landed @%s (%d files: `%s`)", member.Alias, len(res.AppliedFiles), strings.Join(res.AppliedFiles, "`, `")); res.TargetBranch != "" {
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
	if post, pErr := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Body: body}); pErr == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
	}
	h.broadcastRippleUpdated(r.ID)
	return res, landErr
}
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
	if fresh, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found {
		member = fresh
	}
	if !state.IsTaskTerminalStatus(member.Status) && member.Status != state.TaskStatusWaiting && member.Status != state.TaskStatusPausedQuota {
		if cancelled, cerr := h.cancelTask(member.ID, true); cerr == nil && cancelled != nil {
			member = *cancelled
		}
		h.waitTaskRunStopped(member.ID, 5*time.Second)
		if fresh, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found {
			member = fresh
		}
	}
	if !force && member.Isolation == state.TaskIsolationWorktree && member.WorktreePath != "" {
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
			return nil, &UnlandedWorktreeChangesError{Alias: member.Alias, Branch: member.WorktreeBranch, Files: filePaths}
		}
	}
	if !state.IsTaskTerminalStatus(member.Status) {
		h.tasksMu.Lock()
		if cur, found, gerr := h.store.GetBotTask(member.ID); gerr == nil && found && !state.IsTaskTerminalStatus(cur.Status) {
			if cur.Status == state.TaskStatusPausedQuota {
				cur.Status = state.TaskStatusCancelled
			} else {
				cur.Status = state.TaskStatusCompleted
			}
			if cur.FinishedAt == "" {
				cur.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
			_ = h.store.UpdateBotTask(cur)
			member = cur
		}
		h.tasksMu.Unlock()
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
		_, _ = h.store.AppendBotTaskEvent(member.ID, member.BotID, state.TaskEventStatus, map[string]any{"status": member.Status})
		h.broadcast(Event{Type: "task_completed", BotID: member.BotID, Payload: member})
		h.notifyTaskWaiters(member.ID)
	} else {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, member.ID)
	}
	if isRemoteAgentTask(member.Kind, member.DeviceID) {
		h.removeRemoteBridge(member.ID)
	}
	releaseOp()
	if member.WorktreePath != "" || member.WorktreeBranch != "" || (member.Isolation == state.TaskIsolationWorktree && member.CheckpointRef != "") {
		if _, rbErr := h.RollbackTask(ctx, member.ID, true); rbErr != nil {
			return nil, fmt.Errorf("remove worktree for @%s: %w", member.Alias, rbErr)
		}
		if latest, found, _ := h.store.GetBotTask(member.ID); found {
			member = latest
		}
	}
	if post, pErr := h.store.AppendRipplePost(state.RipplePost{RippleID: r.ID, BotID: r.BotID, AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Body: fmt.Sprintf("Retired @%s.", member.Alias)}); pErr == nil {
		h.broadcast(Event{Type: "ripple_post", BotID: r.BotID, Payload: post})
	}
	h.broadcastRippleUpdated(r.ID)
	return &member, nil
}
func (h *Hub) shouldRippleMemberWait(rippleID string) bool { return false }
func (h *Hub) buildRippleCoordinatorMemberSummary(r state.Ripple) string {
	if h == nil || h.store == nil || strings.TrimSpace(r.ID) == "" {
		return ""
	}
	hydrated := h.hydrateRipple(r, true)
	members := hydrated.Members
	if len(members) == 0 {
		return ""
	}
	var completedCount, runningCount, blockedCount, failedCount int
	type overlapKey struct {
		repoKey string
		path    string
	}
	fileOwners := make(map[overlapKey][]string)
	repoKeys := make(map[string]bool)
	for _, m := range members {
		rk := normalizeRippleDeviceID(m.DeviceID) + ":" + evalCleanPath(m.Workdir)
		repoKeys[rk] = true
	}
	multiRepo := len(repoKeys) > 1
	var memberLines []string
	diffCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, m := range members {
		switch m.Status {
		case state.TaskStatusCompleted:
			completedCount++
		case state.TaskStatusFailed, state.TaskStatusCancelled:
			failedCount++
		case state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover, state.TaskStatusWaitingConfirm, state.TaskStatusPausedQuota, state.TaskStatusPausedOffline:
			blockedCount++
		default:
			runningCount++
		}
		alias := strings.TrimSpace(m.Alias)
		alias = cmp.Or(alias, m.ID)
		role := strings.TrimSpace(m.Role)
		role = cmp.Or(role, state.TaskRoleWorker)
		statusDesc := m.Status
		if len(m.WaitingOnDeps) > 0 {
			tags := make([]string, 0, len(m.WaitingOnDeps))
			for _, d := range m.WaitingOnDeps {
				tags = append(tags, "@"+d)
			}
			statusDesc += " · waiting_deps: " + strings.Join(tags, ", ")
		}
		line := fmt.Sprintf("- @%s (%s · %s)", alias, role, statusDesc)
		if tb := strings.TrimSpace(m.TargetBranch); tb != "" && tb != strings.TrimSpace(r.TargetBranch) {
			line += fmt.Sprintf(" [target:%s]", tb)
		}
		if m.Isolation == state.TaskIsolationWorktree && (strings.TrimSpace(m.WorktreePath) != "" || strings.TrimSpace(m.CheckpointRef) != "") && m.Status != state.TaskStatusCancelled && m.Status != state.TaskStatusFailed {
			if diff, derr := h.GetTaskDiff(diffCtx, m.ID); derr == nil && diff != nil && len(diff.Files) > 0 {
				const maxFilesShown = 8
				paths := make([]string, 0, len(diff.Files))
				rk := normalizeRippleDeviceID(m.DeviceID) + ":" + evalCleanPath(m.Workdir)
				for _, f := range diff.Files {
					fp := strings.TrimSpace(f.Path)
					if fp == "" {
						continue
					}
					paths = append(paths, fp)
					ok := overlapKey{repoKey: rk, path: fp}
					fileOwners[ok] = append(fileOwners[ok], "@"+alias)
				}
				if len(paths) > 0 {
					shown, extra := paths, 0
					if len(shown) > maxFilesShown {
						extra, shown = len(shown)-maxFilesShown, shown[:maxFilesShown]
					}
					fileSummary := strings.Join(shown, ", ")
					if extra > 0 {
						fileSummary += fmt.Sprintf(" (+%d more)", extra)
					}
					line += fmt.Sprintf(" — %d file(s): %s", len(paths), fileSummary)
				}
			}
		}
		memberLines = append(memberLines, line)
	}
	var overlaps []string
	for k, owners := range fileOwners {
		if len(owners) > 1 {
			label := k.path
			if multiRepo && k.repoKey != "" {
				if idx := strings.IndexByte(k.repoKey, ':'); idx >= 0 && idx+1 < len(k.repoKey) {
					label = filepath.Base(k.repoKey[idx+1:]) + "/" + k.path
				}
			}
			overlaps = append(overlaps, fmt.Sprintf("%s (%s)", label, strings.Join(owners, ", ")))
		}
	}
	header := fmt.Sprintf("[Ripple Progress: %d/%d completed, %d active, %d blocked, %d failed/cancelled]", completedCount, len(members), runningCount, blockedCount, failedCount)
	out := []string{header}
	if out = append(out, memberLines...); len(overlaps) > 0 {
		if len(overlaps) > 10 {
			overlaps = append(overlaps[:10], fmt.Sprintf("... (+%d more)", len(overlaps)-10))
		}
		out = append(out, "Overlapping modified files across members (review/merge carefully): "+strings.Join(overlaps, "; "))
	}
	return strings.Join(out, "\n")
}
func (h *Hub) notifyRippleWorkerFailed(task state.BotTask, errMsg string) {
	body := fmt.Sprintf("@coordinator Member @%s failed: %s", task.Alias, firstLineSummary(errMsg, 200))
	if modelCtx := h.FormatModelHarnessFailureContext(task.Harness, task.Model, task.ID, errors.New(errMsg), false); modelCtx != "" {
		body += "\n" + modelCtx
	}
	_, _ = h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Mentions: []string{"coordinator"}, ExplicitMentionsOnly: true, Body: body})
}
func (h *Hub) notifyRippleWorkerCancelled(task state.BotTask, reason string) bool {
	if h == nil || strings.TrimSpace(task.RippleID) == "" {
		return false
	}
	alias := strings.TrimSpace(task.Alias)
	if alias == "" {
		alias = task.ID
	}
	body := fmt.Sprintf("@coordinator Member @%s (task=%s) was cancelled", alias, task.ID)
	if r := strings.TrimSpace(reason); r != "" {
		body += ": " + firstLineSummary(r, 200)
	}
	_, err := h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{
		AuthorKind:           state.RippleAuthorSystem,
		AuthorID:             "system",
		AuthorAlias:          "system",
		Kind:                 state.RipplePostKindSystem,
		Mentions:             []string{"coordinator"},
		ExplicitMentionsOnly: true,
		Body:                 body,
	})
	return err == nil
}
func (h *Hub) maybeAutoPostRippleWorkerOutput(task state.BotTask, output string, turnStartedAt time.Time, turnStartBoardSeq int64) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" || IsNoReplyMarker(trimmed) || h.store == nil {
		return
	}
	const pageLimit = 200
	afterSeq := turnStartBoardSeq
	for {
		posts, err := h.store.ListRipplePosts(task.RippleID, state.RipplePostFilter{AfterSeq: afterSeq, Limit: pageLimit})
		if err != nil || len(posts) == 0 {
			break
		}
		for _, p := range posts {
			if p.AuthorID == task.ID {
				if turnStartBoardSeq > 0 {
					return
				}
				if ts, perr := time.Parse(time.RFC3339Nano, p.CreatedAt); perr == nil && !ts.Before(turnStartedAt) {
					return
				}
			}
		}
		if len(posts) < pageLimit {
			break
		}
		nextSeq := posts[len(posts)-1].Seq
		if nextSeq <= afterSeq {
			break
		}
		afterSeq = nextSeq
	}
	body := trimmed
	if len(parseRippleMentions(body, nil)) == 0 {
		body = "@coordinator " + body
	}
	_, _ = h.PostRippleBoard(context.Background(), task.RippleID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: task.ID, AuthorAlias: task.Alias, Kind: state.RipplePostKindUpdate, Body: truncateRunes(body, 4000)})
}
func (h *Hub) startRippleWatchdog() {
	if h.store == nil {
		return
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		defer h.cleanupRippleCoordWakeRegistry()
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
func rippleStallNextEscalationInterval(alertCount int, baseTimeout time.Duration) time.Duration {
	switch alertCount {
	case 1:
		return max(15*time.Minute, baseTimeout)
	case 2:
		return max(30*time.Minute, 2*baseTimeout)
	default:
		return max(60*time.Minute, 4*baseTimeout)
	}
}

func (h *Hub) buildRippleAnomalousMemberLines(r state.Ripple, members []state.BotTask, wakeFailures map[string]rippleWakeFailureState) (lines []string, hasActiveWakeFailure bool) {
	seenKeys := make(map[string]bool, len(members)+1)
	for _, m := range members {
		alias := cmp.Or(strings.TrimSpace(m.Alias), m.ID)
		wf, hasWF := wakeFailures[m.ID]
		if hasWF && wf.Active {
			hasActiveWakeFailure = true
		}
		isPaused := m.Status == state.TaskStatusPausedQuota || m.Status == state.TaskStatusPausedOffline || m.Status == state.TaskStatusWaitingConfirm
		isFailed := m.Status == state.TaskStatusFailed
		if !isPaused && !isFailed && (!hasWF || wf.FailCount == 0) {
			continue
		}
		seenKeys[m.ID] = true
		var tags []string
		tags = append(tags, m.Status)
		if hasWF && wf.FailCount > 0 {
			if wf.Active {
				tags = append(tags, fmt.Sprintf("wake_failed x%d", wf.FailCount))
			} else {
				tags = append(tags, fmt.Sprintf("prior_wake_failures=%d", wf.FailCount))
			}
		}
		reason := ""
		if hasWF && strings.TrimSpace(wf.LastError) != "" {
			reason = wf.LastError
		} else if strings.TrimSpace(m.Error) != "" {
			reason = firstLineSummary(m.Error, 160)
		}
		if reason != "" {
			lines = append(lines, fmt.Sprintf("- @%s (%s): %s", alias, strings.Join(tags, ", "), reason))
		} else {
			lines = append(lines, fmt.Sprintf("- @%s (%s)", alias, strings.Join(tags, ", ")))
		}
	}
	if cwf, ok := wakeFailures["coordinator"]; ok && cwf.FailCount > 0 {
		if cwf.Active {
			hasActiveWakeFailure = true
		}
		detail := fmt.Sprintf("- @coordinator (wake_failed x%d)", cwf.FailCount)
		if strings.TrimSpace(cwf.LastError) != "" {
			detail += ": " + cwf.LastError
		}
		lines = append(lines, detail)
	}
	return lines, hasActiveWakeFailure
}

func (h *Hub) hasSilentUnpostedRippleMember(r state.Ripple, members []state.BotTask) bool {
	if h == nil || h.store == nil || len(members) == 0 {
		return false
	}
	posts, err := h.store.ListRipplePosts(r.ID, state.RipplePostFilter{Limit: 500})
	if err != nil {
		return false
	}
	postedByAuthor := make(map[string]bool, len(posts))
	var latestCoordPostTime time.Time
	for _, p := range posts {
		if aid := strings.TrimSpace(p.AuthorID); aid != "" {
			postedByAuthor[aid] = true
		}
		if p.AuthorKind == state.RippleAuthorCoordinator {
			if ts, ok := parseTimestamp(p.CreatedAt); ok && ts.After(latestCoordPostTime) {
				latestCoordPostTime = ts
			}
		}
	}
	for _, m := range members {
		if m.Status != state.TaskStatusCompleted && m.Status != state.TaskStatusFailed {
			continue
		}
		if postedByAuthor[m.ID] {
			continue
		}
		// Member finished without ever posting to the board (e.g. silent NO_REPLY).
		// If the coordinator has not posted after this member finished, coordinator
		// was never woken for its completion.
		finTime, hasFin := parseTimestamp(m.FinishedAt)
		if !hasFin || latestCoordPostTime.IsZero() || latestCoordPostTime.Before(finTime) {
			return true
		}
	}
	return false
}

func (h *Hub) checkStalledRipples() { h.checkStalledRipplesAt(h.now().UTC()) }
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
		if origin := strings.TrimSpace(r.OriginHost); origin != "" && !h.isSelfOriginHost(origin) {
			// Non-owner node must not cancel or emit duplicate watchdog notices
			// for a Ripple actively owned by another cluster host.
			continue
		}
		if _, botExists := h.GetBot(r.BotID); !botExists {
			cancelled := state.RippleStatusCancelled
			_, _ = h.UpdateRipple(context.Background(), r.ID, RippleUpdateRequest{Status: &cancelled, Summary: "Ripple cancelled automatically because owning bot no longer exists.", CleanupWorktrees: true})
			h.clearRippleTracking(r.ID)
			continue
		}
		timeoutSec := r.StallTimeoutSec
		zzSet(timeoutSec <= 0, &timeoutSec, state.DefaultRippleStallTimeoutSec)
		baseTimeout := time.Duration(timeoutSec) * time.Second
		hydrated := h.hydrateRipple(r, true)
		if hydrated.ActiveCount > 0 || hydrated.WaitingDepsCount > 0 {
			h.rippleMu.Lock()
			if st := h.rippleStallState[r.ID]; st != nil && st.AlertCount > 0 {
				delete(h.rippleStallState, r.ID)
				delete(h.rippleStallNotified, r.ID)
			}
			h.rippleMu.Unlock()
			continue
		}
		wakeFailures := h.snapshotRippleWakeFailures(r.ID)
		anomalousLines, hasActiveWakeFailure := h.buildRippleAnomalousMemberLines(r, hydrated.Members, wakeFailures)
		// Check whether all members finished/replied silently while @coordinator never
		// caught a wake (unread board posts, zero board posts, or a completed/failed
		// member that never posted to the board without subsequent coordinator action).
		hasUncaughtFinished := false
		if hydrated.WaitingCount == 0 && hydrated.PausedCount == 0 && !hasActiveWakeFailure && hydrated.RetiredCount > 0 && !h.hasPendingRippleCoordWake(r.ID) {
			if hydrated.LatestPost == nil {
				hasUncaughtFinished = true
			} else if r.CoordinatorReadSeq < hydrated.LatestPost.Seq {
				hasUncaughtFinished = true
			} else {
				hasUncaughtFinished = h.hasSilentUnpostedRippleMember(r, hydrated.Members)
			}
		}
		if hydrated.WaitingCount == 0 && hydrated.PausedCount == 0 && !hasActiveWakeFailure && !hasUncaughtFinished {
			continue
		}
		var (
			lastSeq  int64
			lastTime time.Time
		)
		if hydrated.LatestPost != nil {
			lastSeq = hydrated.LatestPost.Seq
			parsed, err := time.Parse(time.RFC3339Nano, hydrated.LatestPost.CreatedAt)
			if err != nil {
				continue
			}
			lastTime = parsed
		} else {
			// Members may have finished silently (e.g. NO_REPLY or error before posting)
			// leaving zero board posts. Fall back to the latest member completion/update
			// timestamp (or Ripple creation time) so the watchdog still alerts @coordinator.
			for _, m := range hydrated.Members {
				for _, rawTS := range []string{m.FinishedAt, m.UpdatedAt, m.CreatedAt} {
					if ts, ok := parseTimestamp(rawTS); ok && ts.After(lastTime) {
						lastTime = ts
						break
					}
				}
			}
			if lastTime.IsZero() {
				if ts, ok := parseTimestamp(r.CreatedAt); ok {
					lastTime = ts
				} else {
					continue
				}
			}
		}

		if h.isBotLaneBusy(r.BotID) {
			continue
		}

		var (
			shouldFire     bool
			alertNum       int
			totalNoticeNum int
			stalledFor     time.Duration
		)
		isNonProgressSysPost := hydrated.LatestPost != nil &&
			hydrated.LatestPost.AuthorKind == state.RippleAuthorSystem &&
			(strings.Contains(hydrated.LatestPost.Body, "Watchdog notice") || strings.Contains(hydrated.LatestPost.Body, "Could not wake @"))
		h.rippleMu.Lock()
		if h.rippleStallState == nil {
			h.rippleStallState = make(map[string]*rippleStallTracker)
		}
		st := h.rippleStallState[r.ID]
		if st == nil || (!isNonProgressSysPost && lastSeq > st.LastAlertPostSeq && lastSeq > st.ProgressSeq) {
			// Real progress occurred (or first observation): anchor ProgressAt and reset stall alert episode.
			st = &rippleStallTracker{
				ProgressSeq: lastSeq,
				ProgressAt:  lastTime,
			}
			h.rippleStallState[r.ID] = st
			delete(h.rippleStallNotified, r.ID)
			if byMember := h.rippleWakeFailures[r.ID]; byMember != nil {
				for mk, wf := range byMember {
					if wf != nil && !wf.Active {
						delete(byMember, mk)
					}
				}
				if len(byMember) == 0 {
					delete(h.rippleWakeFailures, r.ID)
				}
			}
		}
		stalledFor = now.Sub(st.ProgressAt)
		if st.AlertCount == 0 {
			if stalledFor >= baseTimeout {
				shouldFire = true
			}
		} else {
			nextInterval := rippleStallNextEscalationInterval(st.AlertCount, baseTimeout)
			if now.Sub(st.LastAlertAt) >= nextInterval {
				shouldFire = true
			}
		}
		if shouldFire {
			st.AlertCount++
			st.LastAlertAt = now
			alertNum = st.AlertCount
			if h.rippleStallNoticeCount == nil {
				h.rippleStallNoticeCount = make(map[string]int)
			}
			h.rippleStallNoticeCount[r.ID]++
			totalNoticeNum = h.rippleStallNoticeCount[r.ID]
			h.rippleStallNotified[r.ID] = lastSeq
		}
		h.rippleMu.Unlock()
		if !shouldFire {
			continue
		}
		var elapsedPart string
		if createdAt, ok := parseTimestamp(r.CreatedAt); ok && !now.Before(createdAt) {
			elapsedPart = fmt.Sprintf(", ripple elapsed %s", formatCompactDuration(now.Sub(createdAt)))
		}
		hostCong := h.computeHostCongestionForDevice(now, r.DeviceID, "")
		congPart := fmt.Sprintf("; same-host congestion: %s", hostCong.FormatDetail())
		var body strings.Builder
		finishedPart := ""
		if hydrated.RetiredCount > 0 {
			finishedPart = fmt.Sprintf(", %d finished", hydrated.RetiredCount)
		}
		fmt.Fprintf(&body, "@coordinator Watchdog notice (#%d) [total #%d]: Ripple **%s** has been stalled for %s (idle since last progress; threshold %s%s; %d waiting, %d paused%s%s).",
			alertNum, totalNoticeNum, r.Title, formatCompactDuration(stalledFor), formatCompactDuration(baseTimeout), elapsedPart, hydrated.WaitingCount, hydrated.PausedCount, finishedPart, congPart)
		if len(anomalousLines) > 0 {
			body.WriteString("\nAnomalous members:\n")
			body.WriteString(strings.Join(anomalousLines, "\n"))
		}
		body.WriteString("\nInspect member status before nudging; if repeatedly stalled or host is congested, recover/switch or stop/retire stuck members, pause new dispatches to this host, assign next steps, or close the Ripple.")
		if post, perr := h.PostRippleBoard(context.Background(), r.ID, RipplePostRequest{
			AuthorKind:           state.RippleAuthorSystem,
			AuthorID:             "system",
			AuthorAlias:          "system",
			Kind:                 state.RipplePostKindSystem,
			Mentions:             []string{"coordinator"},
			ExplicitMentionsOnly: true,
			Body:                 body.String(),
		}); perr == nil && post != nil {
			h.rippleMu.Lock()
			if cur := h.rippleStallState[r.ID]; cur != nil && post.Seq > cur.LastAlertPostSeq {
				cur.LastAlertPostSeq = post.Seq
			}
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
	if ripples, err := h.store.ListRipples(botID, state.RippleListFilter{Limit: 200}); err == nil {
		for _, r := range ripples {
			if !state.IsRippleTerminalStatus(r.Status) {
				cancelled := state.RippleStatusCancelled
				_, _ = h.UpdateRipple(ctx, r.ID, RippleUpdateRequest{Status: &cancelled, Summary: "Bot deleted."})
			} else if strings.TrimSpace(r.TargetWorktreePath) != "" {
				if cerr := h.CleanupRippleTargetWorktreeForDevice(ctx, r.DeviceID, r.WorkspaceID, firstNonEmpty(r.RepoRoot, r.Workdir), r.TargetWorktreePath, r.TargetBranch, false); cerr == nil {
					r.TargetWorktreePath = ""
					_ = h.store.UpdateRipple(r)
				}
			}
			h.cancelRippleCoordWake(r.ID)
			h.clearRippleTracking(r.ID)
		}
	}
	for _, st := range []string{state.TaskStatusQueued, state.TaskStatusRunning, state.TaskStatusWaiting, state.TaskStatusPausedQuota, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover} {
		tasks, err := h.store.ListBotTasks(botID, state.TaskListFilter{Status: st, Limit: 200})
		if err != nil {
			continue
		}
		for _, t := range tasks {
			_, _ = h.cancelTask(t.ID, true)
			h.waitTaskRunStopped(t.ID, 5*time.Second)
		}
	}
	var extraRepos []string
	if ws := strings.TrimSpace(botWorkspace); ws != "" {
		extraRepos = append(extraRepos, ws)
	}
	_, _ = h.pruneWorktreesInternal(ctx, WorktreePruneRequest{BotID: botID, IncludeDirty: false}, worktreePruneOpts{now: h.now().UTC(), extraRepos: extraRepos})
}
func buildCoordinatorDirectivePrompt(r state.Ripple, userGoal string) string {
	return strings.Join([]string{
		fmt.Sprintf("[Ripple Coordinator Mode Active — %s (id=%s)]", r.Title, r.ID),
		"You are the Coordinator for this Ripple. Keep the main conversation responsive while scoped sub-bots execute in parallel.",
		"Workflow:",
		fmt.Sprintf("1. Never stop at a memory memo or verbal Wave plan—keep minimum granularity (1 normal feature/fix = 1 worker; never split a single routine feature by backend/Web/Apple/Android + batch merge; split only for independent parallel items or massive/cross-repo epics), scope non-overlapping work, and spawn workers in parallel this turn via `pebble ripple add --id %s --alias <name> --role worker --brief \"...\"` (workers default to isolated git worktrees on git repos; pass `--isolation current` for read-only tasks; use `task_spawn` with `dependsOn` for chained standalone dependencies). Each worker completes automatically and reports back to you.", r.ID),
		fmt.Sprintf("2. Add an independent reviewer (`pebble ripple add --id %s --alias review-<topic> --role reviewer --brief \"...\"`, optionally on another harness/model) when changes touch core capabilities, security/auth/data/protocols, or overlap across workers.", r.ID),
		fmt.Sprintf("3. To request follow-up fixes on a completed member, message it via `pebble ripple post --id %s --body \"@alias ...\"` or `pebble task send --id <taskId> --message \"...\"`.", r.ID),
		fmt.Sprintf("4. Once verified, land worktrees (`pebble ripple land --id %s --alias <name> --remove-worktree`), close with `pebble ripple close --id %s --cleanup-worktrees --summary \"...\"`, ensure verified work merges directly to `main` (prefer `--land-to-main`, or merge the integration branch into `main` so no branch lingers mid-air unless explicitly held for review), and report the outcome to the user in plain language.", r.ID, r.ID),
		"5. On blockers, risk, uncertainty, or permission limits, escalate to the user via `send_card`, `request_secret`, or `request_takeover` so the user decides.",
		"See `.agents/skills/pebble-ripple/SKILL.md` for full coordinator guidelines.",
		"",
		"User task:",
		userGoal,
	}, "\n")
}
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
			if m.Status == state.TaskStatusCancelled || m.Status == state.TaskStatusFailed || m.Alias == "" || seen[m.Alias] {
				continue
			}
			if m.Status == state.TaskStatusCompleted && (m.Isolation == state.TaskIsolationWorktree || m.Isolation == state.TaskIsolationTempDir) && strings.TrimSpace(m.WorktreePath) == "" {
				continue
			}
			seen[m.Alias] = true
			desc := fmt.Sprintf("Ripple %s (%s · %s)", r.Title, m.Role, m.Status)
			if m.Model != "" {
				desc = fmt.Sprintf("Ripple %s (%s · %s · %s)", r.Title, m.Role, m.Harness, m.Model)
			}
			out = append(out, MentionCandidate{Kind: "member", Value: m.Alias, Label: "@" + m.Alias, Description: desc})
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
		lines = append(lines, fmt.Sprintf("- %s (%s) [%s] · active=%d waiting=%d retired=%d · posts=%d · $%.4f", r.Title, r.ID, r.Status, r.ActiveCount, r.WaitingCount, r.RetiredCount, r.PostCount, r.TotalCostUSD))
	}
	return strings.Join(lines, "\n")
}
func ResolveRippleWorktreeDefault(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case state.TaskRoleVerifier, state.TaskRoleReviewer:
		return state.TaskIsolationCurrent
	default:
		return state.TaskIsolationWorktree
	}
}
