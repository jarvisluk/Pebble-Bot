package state

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const TaskKindWorker, TaskKindRoutine, TaskKindDesktop, TaskIsolationCurrent, TaskIsolationWorktree, TaskIsolationTempDir, TaskStatusQueued, TaskStatusRunning, TaskStatusWaiting, TaskStatusPausedQuota, TaskStatusPausedOffline, TaskStatusWaitingApproval, TaskStatusWaitingQuestion = "worker", "routine", "desktop", "current", "worktree", "temp_dir", "queued", "running", "waiting", "paused_quota", "paused_offline", "waiting_approval", "waiting_question"
const TaskStatusWaitingSecret, TaskStatusWaitingTakeover, TaskStatusWaitingConfirm, TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled, TaskRoleWorker, TaskRoleVerifier, TaskRoleReviewer, TaskDeliveryWake, TaskDeliveryReceipt, TaskDeliverySilent, TaskReplyDeliveryRecord = "waiting_secret", "waiting_takeover", "waiting_confirm", "completed", "failed", "cancelled", "worker", "verifier", "reviewer", "wake", "receipt", "silent", "record"
const TaskRecoveryAutoResumed, TaskRecoveryNeedsConfirm, TaskRecoveryDeviceOffline = "auto_resumed", "needs_confirm", "device_offline"
const TaskReplyDeliveryWake, TaskEventStatus, TaskEventChunk, TaskEventToolUse, TaskEventMessage, TaskEventApproval, TaskEventQuestion, TaskEventSecret, TaskEventTakeover, TaskEventError, TaskEventNotice, TaskEventPermissionClamped = "wake", "status", "chunk", "tool_use", "message", "approval", "question", "secret", "takeover", "error", "notice", "permission_clamped"

var ErrTaskNotFound = errors.New("task not found")

type TaskPlacementView struct {
	Mode             string `json:"mode"`
	AgentHostID      string `json:"agentHostId,omitempty"`
	AgentHostName    string `json:"agentHostName,omitempty"`
	TargetDeviceID   string `json:"targetDeviceId,omitempty"`
	TargetDeviceName string `json:"targetDeviceName,omitempty"`
	Reason           string `json:"reason,omitempty"`
}
type PermissionClampInfo struct {
	RequestedMode string `json:"requestedMode"`
	EffectiveMode string `json:"effectiveMode"`
	CeilingMode   string `json:"ceilingMode"`
	DeviceID      string `json:"deviceId,omitempty"`
	DeviceName    string `json:"deviceName,omitempty"`
	Reason        string `json:"reason"`
}
type TaskDeliveryGuardrail struct {
	RequestedDelivery string `json:"requestedDelivery"`
	EffectiveDelivery string `json:"effectiveDelivery"`
	Reason            string `json:"reason"`
}
type TaskStallAlertView struct {
	CardID     string `json:"cardId"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Label      string `json:"label,omitempty"`
	Summary    string `json:"summary,omitempty"`
	TaskTitle  string `json:"taskTitle,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	ResolvedAt string `json:"resolvedAt,omitempty"`
}
type TaskKeepWaitingRecord struct {
	At                 string `json:"at"`
	Source             string `json:"source,omitempty"`
	ExtendMinutes      int    `json:"extendMinutes,omitempty"`
	Reason             string `json:"reason,omitempty"`
	Action             string `json:"action,omitempty"`
	SilentSec          int    `json:"silentSec,omitempty"`
	CommandDurationSec int    `json:"commandDurationSec,omitempty"`
	TaskDurationSec    int    `json:"taskDurationSec,omitempty"`
}
type TaskStallMeta struct {
	CheckCount            int                     `json:"checkCount,omitempty"`
	ConsecutiveCheckCount int                     `json:"consecutiveCheckCount,omitempty"`
	ProgressEpoch         int                     `json:"progressEpoch,omitempty"`
	KeepWaitingCount      int                     `json:"keepWaitingCount,omitempty"`
	ActionStartedAt       string                  `json:"actionStartedAt,omitempty"`
	LastKeepWaitingAt     string                  `json:"lastKeepWaitingAt,omitempty"`
	SnoozedUntil          string                  `json:"snoozedUntil,omitempty"`
	HardStopDeadline      string                  `json:"hardStopDeadline,omitempty"`
	KeepWaitingHistory    []TaskKeepWaitingRecord `json:"keepWaitingHistory,omitempty"`
}

const maxTaskKeepWaitingHistoryEntries = 8

func CloneTaskStallMeta(m *TaskStallMeta) *TaskStallMeta {
	if m == nil {
		return nil
	}
	cp := *m
	if len(m.KeepWaitingHistory) > 0 {
		cp.KeepWaitingHistory = append([]TaskKeepWaitingRecord(nil), m.KeepWaitingHistory...)
	}
	return &cp
}

func isEmptyTaskStallMeta(m *TaskStallMeta) bool {
	return m == nil || (m.CheckCount == 0 &&
		m.ConsecutiveCheckCount == 0 &&
		m.ProgressEpoch == 0 &&
		m.KeepWaitingCount == 0 &&
		m.ActionStartedAt == "" &&
		m.LastKeepWaitingAt == "" &&
		m.SnoozedUntil == "" &&
		m.HardStopDeadline == "" &&
		len(m.KeepWaitingHistory) == 0)
}

// TaskStallMetaEqual reports whether two TaskStallMeta pointers represent the
// same logical stall/keep-waiting state (treating nil and empty structs equally).
func TaskStallMetaEqual(a, b *TaskStallMeta) bool {
	if isEmptyTaskStallMeta(a) && isEmptyTaskStallMeta(b) {
		return true
	}
	if isEmptyTaskStallMeta(a) || isEmptyTaskStallMeta(b) {
		return false
	}
	if a.CheckCount != b.CheckCount ||
		a.ConsecutiveCheckCount != b.ConsecutiveCheckCount ||
		a.ProgressEpoch != b.ProgressEpoch ||
		a.KeepWaitingCount != b.KeepWaitingCount ||
		a.ActionStartedAt != b.ActionStartedAt ||
		a.LastKeepWaitingAt != b.LastKeepWaitingAt ||
		a.SnoozedUntil != b.SnoozedUntil ||
		a.HardStopDeadline != b.HardStopDeadline {
		return false
	}
	return slices.Equal(a.KeepWaitingHistory, b.KeepWaitingHistory)
}

// MergeTaskStallMeta deterministically merges two TaskStallMeta snapshots as a
// commutative, associative, idempotent monotonic lattice so cross-node sync
// converges in a single round without losing keep-waiting counts, grace
// deadlines, consecutive stall check counts, or history.
func MergeTaskStallMeta(a, b *TaskStallMeta) *TaskStallMeta {
	if isEmptyTaskStallMeta(a) && isEmptyTaskStallMeta(b) {
		return nil
	}
	if isEmptyTaskStallMeta(a) {
		return CloneTaskStallMeta(b)
	}
	if isEmptyTaskStallMeta(b) {
		return CloneTaskStallMeta(a)
	}
	out := CloneTaskStallMeta(a)
	if b.CheckCount > out.CheckCount {
		out.CheckCount = b.CheckCount
	}
	if b.KeepWaitingCount > out.KeepWaitingCount {
		out.KeepWaitingCount = b.KeepWaitingCount
	}
	if b.ActionStartedAt != "" && (out.ActionStartedAt == "" || b.ActionStartedAt > out.ActionStartedAt) {
		out.ActionStartedAt = b.ActionStartedAt
	}
	if b.LastKeepWaitingAt != "" && (out.LastKeepWaitingAt == "" || b.LastKeepWaitingAt > out.LastKeepWaitingAt) {
		out.LastKeepWaitingAt = b.LastKeepWaitingAt
	}
	// Epoch-scoped tuple (ProgressEpoch, ConsecutiveCheckCount, SnoozedUntil, HardStopDeadline):
	// higher ProgressEpoch reflects a newer real-progress reset and supersedes older epochs;
	// within the same epoch, each field advances monotonically by max.
	switch {
	case b.ProgressEpoch > out.ProgressEpoch:
		out.ProgressEpoch = b.ProgressEpoch
		out.ConsecutiveCheckCount = b.ConsecutiveCheckCount
		out.SnoozedUntil = b.SnoozedUntil
		out.HardStopDeadline = b.HardStopDeadline
	case b.ProgressEpoch == out.ProgressEpoch:
		if b.ConsecutiveCheckCount > out.ConsecutiveCheckCount {
			out.ConsecutiveCheckCount = b.ConsecutiveCheckCount
		}
		if b.SnoozedUntil != "" && (out.SnoozedUntil == "" || b.SnoozedUntil > out.SnoozedUntil) {
			out.SnoozedUntil = b.SnoozedUntil
		}
		if b.HardStopDeadline != "" && (out.HardStopDeadline == "" || b.HardStopDeadline > out.HardStopDeadline) {
			out.HardStopDeadline = b.HardStopDeadline
		}
	}
	if len(a.KeepWaitingHistory) > 0 || len(b.KeepWaitingHistory) > 0 {
		type histKey struct {
			at            string
			source        string
			extendMinutes int
			reason        string
		}
		seen := make(map[histKey]int, len(a.KeepWaitingHistory)+len(b.KeepWaitingHistory))
		merged := make([]TaskKeepWaitingRecord, 0, len(a.KeepWaitingHistory)+len(b.KeepWaitingHistory))
		addRec := func(rec TaskKeepWaitingRecord) {
			k := histKey{
				at:            strings.TrimSpace(rec.At),
				source:        strings.TrimSpace(rec.Source),
				extendMinutes: rec.ExtendMinutes,
				reason:        strings.TrimSpace(rec.Reason),
			}
			if idx, exists := seen[k]; exists {
				// Prefer the richer record deterministically.
				cur := merged[idx]
				if (cur.Action == "" && rec.Action != "") || rec.SilentSec > cur.SilentSec || rec.CommandDurationSec > cur.CommandDurationSec || rec.TaskDurationSec > cur.TaskDurationSec {
					merged[idx] = rec
				}
				return
			}
			seen[k] = len(merged)
			merged = append(merged, rec)
		}
		for _, rec := range a.KeepWaitingHistory {
			addRec(rec)
		}
		for _, rec := range b.KeepWaitingHistory {
			addRec(rec)
		}
		slices.SortFunc(merged, func(x, y TaskKeepWaitingRecord) int {
			if c := strings.Compare(x.At, y.At); c != 0 {
				return c
			}
			if c := strings.Compare(x.Source, y.Source); c != 0 {
				return c
			}
			if c := strings.Compare(x.Reason, y.Reason); c != 0 {
				return c
			}
			return cmp.Compare(x.ExtendMinutes, y.ExtendMinutes)
		})
		if len(merged) > maxTaskKeepWaitingHistoryEntries {
			merged = append([]TaskKeepWaitingRecord(nil), merged[len(merged)-maxTaskKeepWaitingHistoryEntries:]...)
		}
		out.KeepWaitingHistory = merged
	}
	return out
}
type BotTask struct {
	ID                      string               `json:"id"`
	BotID                   string               `json:"botId"`
	Kind                    string               `json:"kind"`
	Title                   string               `json:"title,omitempty"`
	Prompt                  string               `json:"prompt"`
	Status                  string               `json:"status"`
	DeviceID                string               `json:"deviceId"`
	Placement               *TaskPlacementView   `json:"placement,omitempty"`
	Harness                 string               `json:"harness,omitempty"`
	Model                   string               `json:"model,omitempty"`
	PermissionMode          string               `json:"permissionMode,omitempty"`
	PermissionClamp         *PermissionClampInfo `json:"permissionClamp,omitempty"`
	StatusReason            *LocalizedNotice     `json:"statusReason,omitempty"`
	Workdir                 string             `json:"workdir,omitempty"`
	WorkspaceID             string             `json:"workspaceId,omitempty"`
	ProjectID               string             `json:"projectId,omitempty"`
	Isolation               string             `json:"isolation,omitempty"`
	WorktreeBranch          string              `json:"worktreeBranch,omitempty"`
	WorktreePath            string              `json:"worktreePath,omitempty"`
	CheckpointRef           string              `json:"checkpointRef,omitempty"`
	BaseRef                 string              `json:"baseRef,omitempty"`
	WorktreeSync            *WorktreeSyncStatus `json:"worktreeSync,omitempty"`
	TargetBranch            string             `json:"targetBranch,omitempty"`
	LandToMain              bool               `json:"landToMain,omitempty"`
	RippleID                string             `json:"rippleId,omitempty"`
	Alias                   string             `json:"alias,omitempty"`
	Role                    string             `json:"role,omitempty"`
	GroupName               string             `json:"groupName,omitempty"`
	LastReadSeq             int64              `json:"lastReadSeq,omitempty"`
	ForkedFrom              string             `json:"forkedFrom,omitempty"`
	DispatchSeq             int64              `json:"dispatchSeq,omitempty"`
	Delivery                string                 `json:"delivery"`
	DeliveryGuardrail       *TaskDeliveryGuardrail `json:"deliveryGuardrail,omitempty"`
	ReplyToBotID            string             `json:"replyToBotId,omitempty"`
	ReplyDelivery           string             `json:"replyDelivery,omitempty"`
	DependsOn               []string           `json:"dependsOn,omitempty"`
	DependsOnAliases        []string           `json:"dependsOnAliases,omitempty"`
	WaitingOnDeps           []string           `json:"waitingOnDeps,omitempty"`
	ParentTaskID            string             `json:"parentTaskId,omitempty"`
	RoutineID               string             `json:"routineId,omitempty"`
	RoutineName             string             `json:"routineName,omitempty"`
	Trigger                 string             `json:"trigger,omitempty"`
	SlotKey                 string             `json:"slotKey,omitempty"`
	RuntimeSessionID        string             `json:"runtimeSessionId,omitempty"`
	Output                  string             `json:"output,omitempty"`
	LiveText                string             `json:"liveText,omitempty"`
	SupportsSteer           bool               `json:"supportsSteer,omitempty"`
	Queued                  int                `json:"queued,omitempty"`
	QueueHeld               bool               `json:"queueHeld,omitempty"`
	QueuedItems             []QueuedItem       `json:"queuedItems,omitempty"`
	Error                   string             `json:"error,omitempty"`
	Tools                   []string           `json:"tools,omitempty"`
	DurationMs              int64              `json:"durationMs,omitempty"`
	CostUSD                 float64            `json:"costUsd,omitempty"`
	InputTokens             int                `json:"inputTokens,omitempty"`
	OutputTokens            int                `json:"outputTokens,omitempty"`
	LastContextTokens       int                `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int                `json:"lastContextWindowTokens,omitempty"`
	ContextWindowTokens     int                `json:"contextWindowTokens,omitempty"`
	CreatedAt               string             `json:"createdAt"`
	StartedAt               string             `json:"startedAt,omitempty"`
	FinishedAt              string             `json:"finishedAt,omitempty"`
	InjectedAt              string             `json:"injectedAt,omitempty"`
	LastProgressAt          string             `json:"lastProgressAt,omitempty"`
	CurrentAction           string             `json:"currentAction,omitempty"`
	StalledAt               string              `json:"stalledAt,omitempty"`
	StallAlertCardID        string              `json:"stallAlertCardId,omitempty"`
	StallAlert              *TaskStallAlertView `json:"stallAlert,omitempty"`
	StallMeta               *TaskStallMeta      `json:"stallMeta,omitempty"`
	RecoveryState           string              `json:"recoveryState,omitempty"`
	RecoverySummary         string             `json:"recoverySummary,omitempty"`
	TimeoutSec              int                `json:"timeoutSec,omitempty"`
	OriginHost              string             `json:"originHost,omitempty"`
	UpdatedAt               string             `json:"updatedAt,omitempty"`
	PendingSummary          bool               `json:"pendingSummary,omitempty"`
}

func (t BotTask) IsCrossBotCollab() bool {
	return strings.TrimSpace(t.ReplyToBotID) != ""
}

type BotTaskEvent struct {
	Seq       int64  `json:"seq"`
	TaskID    string `json:"taskId"`
	BotID     string `json:"botId"`
	EventType string `json:"eventType"`
	Payload   any    `json:"payload,omitempty"`
	CreatedAt string `json:"createdAt"`
}
type TaskListFilter struct {
	Kind, Status, RippleID string
	Statuses               []string
	Limit                  int
	BypassCache            bool
}
type taskListCacheKey struct {
	botID, kind, status, statusesKey, rippleID string
	limit                                      int
}

func normalizeFilterStatuses(single string, many []string) ([]string, string) {
	st := strings.TrimSpace(single)
	if len(many) == 0 {
		if st == "" {
			return nil, ""
		}
		return []string{st}, st
	}
	seen := make(map[string]struct{}, len(many)+1)
	out := make([]string, 0, len(many)+1)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	add(st)
	for _, s := range many {
		add(s)
	}
	if len(out) == 0 {
		return nil, ""
	}
	slices.Sort(out)
	return out, strings.Join(out, "\x00")
}

type taskListCacheEntry struct {
	ver   uint64
	tasks []BotTask
}

func (s *Store) bumpTaskVersion() {
	if s == nil {
		return
	}
	s.taskVer.Add(1)
	s.taskByIDCache.bump()
	s.rippleMembersCache.bump()
}
func cloneBotTask(t BotTask) BotTask {
	if len(t.DependsOn) > 0 {
		t.DependsOn = append([]string(nil), t.DependsOn...)
	}
	if len(t.DependsOnAliases) > 0 {
		t.DependsOnAliases = append([]string(nil), t.DependsOnAliases...)
	}
	if len(t.WaitingOnDeps) > 0 {
		t.WaitingOnDeps = append([]string(nil), t.WaitingOnDeps...)
	}
	if len(t.Tools) > 0 {
		t.Tools = append([]string(nil), t.Tools...)
	}
	if len(t.QueuedItems) > 0 {
		t.QueuedItems = append([]QueuedItem(nil), t.QueuedItems...)
	}
	if t.Placement != nil {
		cp := *t.Placement
		t.Placement = &cp
	}
	if t.PermissionClamp != nil {
		cp := *t.PermissionClamp
		t.PermissionClamp = &cp
	}
	if t.StatusReason != nil {
		t.StatusReason = CloneLocalizedNotice(t.StatusReason)
	}
	if t.DeliveryGuardrail != nil {
		cp := *t.DeliveryGuardrail
		t.DeliveryGuardrail = &cp
	}
	if t.WorktreeSync != nil {
		t.WorktreeSync = CloneWorktreeSyncStatus(t.WorktreeSync)
	}
	if t.StallAlert != nil {
		cp := *t.StallAlert
		t.StallAlert = &cp
	}
	if t.StallMeta != nil {
		t.StallMeta = CloneTaskStallMeta(t.StallMeta)
	}
	return t
}
func cloneBotTasks(in []BotTask) []BotTask {
	if len(in) == 0 {
		return make([]BotTask, 0)
	}
	out := make([]BotTask, len(in))
	copy(out, in)
	var strCount, queuedCount, placementCount, clampCount, guardrailCount, reasonCount, worktreeSyncCount, stallAlertCount, stallMetaCount int
	for i := range out {
		strCount += len(out[i].DependsOn) + len(out[i].DependsOnAliases) + len(out[i].WaitingOnDeps) + len(out[i].Tools)
		queuedCount += len(out[i].QueuedItems)
		if out[i].Placement != nil {
			placementCount++
		}
		if out[i].PermissionClamp != nil {
			clampCount++
		}
		if out[i].DeliveryGuardrail != nil {
			guardrailCount++
		}
		if out[i].StatusReason != nil {
			reasonCount++
		}
		if out[i].WorktreeSync != nil {
			worktreeSyncCount++
		}
		if out[i].StallAlert != nil {
			stallAlertCount++
		}
		if out[i].StallMeta != nil {
			stallMetaCount++
		}
	}
	if strCount == 0 && queuedCount == 0 && placementCount == 0 && clampCount == 0 && guardrailCount == 0 && reasonCount == 0 && worktreeSyncCount == 0 && stallAlertCount == 0 && stallMetaCount == 0 {
		return out
	}
	var strSlab []string
	if strCount > 0 {
		strSlab = make([]string, strCount)
	}
	var queuedSlab []QueuedItem
	if queuedCount > 0 {
		queuedSlab = make([]QueuedItem, queuedCount)
	}
	var placementSlab []TaskPlacementView
	if placementCount > 0 {
		placementSlab = make([]TaskPlacementView, placementCount)
	}
	var clampSlab []PermissionClampInfo
	if clampCount > 0 {
		clampSlab = make([]PermissionClampInfo, clampCount)
	}
	var guardrailSlab []TaskDeliveryGuardrail
	if guardrailCount > 0 {
		guardrailSlab = make([]TaskDeliveryGuardrail, guardrailCount)
	}
	strOff, queuedOff, placementOff, clampOff, guardrailOff := 0, 0, 0, 0, 0
	for i := range out {
		if n := len(out[i].DependsOn); n > 0 {
			cp := strSlab[strOff : strOff+n : strOff+n]
			copy(cp, out[i].DependsOn)
			out[i].DependsOn = cp
			strOff += n
		}
		if n := len(out[i].DependsOnAliases); n > 0 {
			cp := strSlab[strOff : strOff+n : strOff+n]
			copy(cp, out[i].DependsOnAliases)
			out[i].DependsOnAliases = cp
			strOff += n
		}
		if n := len(out[i].WaitingOnDeps); n > 0 {
			cp := strSlab[strOff : strOff+n : strOff+n]
			copy(cp, out[i].WaitingOnDeps)
			out[i].WaitingOnDeps = cp
			strOff += n
		}
		if n := len(out[i].Tools); n > 0 {
			cp := strSlab[strOff : strOff+n : strOff+n]
			copy(cp, out[i].Tools)
			out[i].Tools = cp
			strOff += n
		}
		if n := len(out[i].QueuedItems); n > 0 {
			cp := queuedSlab[queuedOff : queuedOff+n : queuedOff+n]
			copy(cp, out[i].QueuedItems)
			out[i].QueuedItems = cp
			queuedOff += n
		}
		if out[i].Placement != nil {
			placementSlab[placementOff] = *out[i].Placement
			out[i].Placement = &placementSlab[placementOff]
			placementOff++
		}
		if out[i].PermissionClamp != nil {
			clampSlab[clampOff] = *out[i].PermissionClamp
			out[i].PermissionClamp = &clampSlab[clampOff]
			clampOff++
		}
		if out[i].StatusReason != nil {
			out[i].StatusReason = CloneLocalizedNotice(out[i].StatusReason)
		}
		if out[i].DeliveryGuardrail != nil {
			guardrailSlab[guardrailOff] = *out[i].DeliveryGuardrail
			out[i].DeliveryGuardrail = &guardrailSlab[guardrailOff]
			guardrailOff++
		}
		if out[i].WorktreeSync != nil {
			out[i].WorktreeSync = CloneWorktreeSyncStatus(out[i].WorktreeSync)
		}
		if out[i].StallAlert != nil {
			cp := *out[i].StallAlert
			out[i].StallAlert = &cp
		}
		if out[i].StallMeta != nil {
			out[i].StallMeta = CloneTaskStallMeta(out[i].StallMeta)
		}
	}
	return out
}

const botTaskSelectCols = `
  id, bot_id, kind, title, prompt, status, device_id, harness, model, permission_mode,
  workdir, workspace_id, project_id, isolation, worktree_branch, worktree_path, checkpoint_ref,
  base_ref, target_branch, land_to_main, ripple_id, alias, role, group_name, last_read_seq, forked_from, dispatch_seq,
  delivery, reply_to_bot_id, reply_delivery, depends_on_json, parent_task_id, routine_id, routine_name, trigger,
  slot_key, runtime_session_id, output, error, tools_json, duration_ms, cost_usd,
  input_tokens, output_tokens, last_context_tokens, last_context_window_tokens,
  created_at, started_at, finished_at, injected_at,
  last_progress_at, current_action, stalled_at, stall_alert_card_id, recovery_state, recovery_summary, permission_clamp_json, status_reason_json, timeout_sec, origin_host, updated_at, stall_meta_json
`
const botTaskUpdateSetSQL = `
	title = ?, prompt = ?, status = ?, device_id = ?, harness = ?, model = ?,
	permission_mode = ?, workdir = ?, workspace_id = ?, project_id = ?, isolation = ?,
	worktree_branch = ?, worktree_path = ?, checkpoint_ref = ?, base_ref = ?,
	target_branch = ?, land_to_main = ?,
	ripple_id = ?, alias = ?, role = ?, group_name = ?, last_read_seq = ?, forked_from = ?,
	delivery = ?, reply_to_bot_id = ?, reply_delivery = ?, runtime_session_id = ?,
	output = ?, error = ?, tools_json = ?, duration_ms = ?, cost_usd = ?,
	input_tokens = ?, output_tokens = ?, last_context_tokens = ?, last_context_window_tokens = ?,
	started_at = ?, finished_at = ?, injected_at = ?,
	last_progress_at = ?, current_action = ?, stalled_at = ?, stall_alert_card_id = ?, recovery_state = ?, recovery_summary = ?, permission_clamp_json = ?, status_reason_json = ?, timeout_sec = ?,
	origin_host = CASE WHEN ? != '' THEN ? ELSE origin_host END, updated_at = ?, stall_meta_json = ?
`

func encodeTaskStallMetaJSON(m *TaskStallMeta) string {
	if m == nil || (m.CheckCount == 0 && m.KeepWaitingCount == 0 && m.ActionStartedAt == "" && m.LastKeepWaitingAt == "" && len(m.KeepWaitingHistory) == 0) {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
func decodeTaskStallMetaJSON(raw string) *TaskStallMeta {
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out TaskStallMeta
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	if out.CheckCount == 0 && out.KeepWaitingCount == 0 && out.ActionStartedAt == "" && out.LastKeepWaitingAt == "" && len(out.KeepWaitingHistory) == 0 {
		return nil
	}
	return &out
}

func encodePermissionClampJSON(c *PermissionClampInfo) string {
	if c == nil {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}
func decodePermissionClampJSON(raw string) *PermissionClampInfo {
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out PermissionClampInfo
	if json.Unmarshal([]byte(raw), &out) != nil || (out.EffectiveMode == "" && out.RequestedMode == "") {
		return nil
	}
	return &out
}
func botTaskUpdateArgs(t BotTask) []any {
	updAt := strings.TrimSpace(t.UpdatedAt)
	if updAt == "" {
		updAt = formatFixedUTC(time.Now())
	} else {
		updAt = NormalizeTimestampUTC(updAt)
	}
	origin := strings.TrimSpace(t.OriginHost)
	return []any{t.Title, t.Prompt, t.Status, t.DeviceID, t.Harness, t.Model, t.PermissionMode, t.Workdir, t.WorkspaceID, t.ProjectID, t.Isolation, t.WorktreeBranch, t.WorktreePath, t.CheckpointRef, t.BaseRef, t.TargetBranch, boolToInt(t.LandToMain), t.RippleID, t.Alias, t.Role, t.GroupName, t.LastReadSeq, t.ForkedFrom, t.Delivery, t.ReplyToBotID, t.ReplyDelivery, t.RuntimeSessionID, t.Output, t.Error, encodeStringSliceJSON(t.Tools), t.DurationMs, t.CostUSD, t.InputTokens, t.OutputTokens, t.LastContextTokens, t.LastContextWindowTokens, t.StartedAt, t.FinishedAt, t.InjectedAt, t.LastProgressAt, t.CurrentAction, t.StalledAt, t.StallAlertCardID, t.RecoveryState, t.RecoverySummary, encodePermissionClampJSON(t.PermissionClamp), encodeLocalizedNoticeJSON(t.StatusReason), t.TimeoutSec, origin, origin, updAt, encodeTaskStallMetaJSON(t.StallMeta)}
}
func IsTaskTerminalStatus(status string) bool {
	switch status {
	case TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled:
		return true
	default:
		return false
	}
}
func encodeStringSliceJSON(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}
func decodeStringSliceJSON(raw string) []string {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}
func scanBotTaskRow(scanner rowScanner) (BotTask, error) {
	var t BotTask
	var depsJSON, toolsJSON, clampJSON, statusReasonJSON, stallMetaJSON string
	var landToMain int
	if err := scanner.Scan(&t.ID, &t.BotID, &t.Kind, &t.Title, &t.Prompt, &t.Status, &t.DeviceID, &t.Harness, &t.Model, &t.PermissionMode, &t.Workdir, &t.WorkspaceID, &t.ProjectID, &t.Isolation, &t.WorktreeBranch, &t.WorktreePath, &t.CheckpointRef, &t.BaseRef, &t.TargetBranch, &landToMain, &t.RippleID, &t.Alias, &t.Role, &t.GroupName, &t.LastReadSeq, &t.ForkedFrom, &t.DispatchSeq, &t.Delivery, &t.ReplyToBotID, &t.ReplyDelivery, &depsJSON, &t.ParentTaskID, &t.RoutineID, &t.RoutineName, &t.Trigger, &t.SlotKey, &t.RuntimeSessionID, &t.Output, &t.Error, &toolsJSON, &t.DurationMs, &t.CostUSD, &t.InputTokens, &t.OutputTokens, &t.LastContextTokens, &t.LastContextWindowTokens, &t.CreatedAt, &t.StartedAt, &t.FinishedAt, &t.InjectedAt, &t.LastProgressAt, &t.CurrentAction, &t.StalledAt, &t.StallAlertCardID, &t.RecoveryState, &t.RecoverySummary, &clampJSON, &statusReasonJSON, &t.TimeoutSec, &t.OriginHost, &t.UpdatedAt, &stallMetaJSON); err != nil {
		return BotTask{}, err
	}
	t.LandToMain = landToMain != 0
	t.DependsOn = decodeStringSliceJSON(depsJSON)
	t.Tools = decodeStringSliceJSON(toolsJSON)
	t.PermissionClamp = decodePermissionClampJSON(clampJSON)
	t.StatusReason = decodeLocalizedNoticeJSON(statusReasonJSON)
	t.StallMeta = decodeTaskStallMetaJSON(stallMetaJSON)
	return t, nil
}
func (s *Store) NewTaskID() string {
	if s == nil {
		return formatTimedRandID("tsk_")
	}
	return formatTimedSeqID("tsk_", s.seq.Add(1))
}
func (s *Store) CreateBotTask(t BotTask) (BotTask, error) {
	if s == nil || s.db == nil {
		return t, errors.New("state store unavailable")
	}
	t.ID = strings.TrimSpace(t.ID)
	if t.ID == "" {
		t.ID = s.NewTaskID()
	}
	zzIf(strings.TrimSpace(t.Kind) == "", func() { t.Kind = TaskKindWorker })
	zzIf(strings.TrimSpace(t.Status) == "", func() { t.Status = TaskStatusQueued })
	zzIf(strings.TrimSpace(t.DeviceID) == "", func() { t.DeviceID = "local" })
	zzIf(strings.TrimSpace(t.Delivery) == "", func() { t.Delivery = TaskDeliveryReceipt })
	if strings.TrimSpace(t.CreatedAt) == "" {
		t.CreatedAt = formatFixedUTC(time.Now())
	} else {
		t.CreatedAt = NormalizeTimestampUTC(t.CreatedAt)
	}
	if strings.TrimSpace(t.UpdatedAt) == "" {
		t.UpdatedAt = t.CreatedAt
	} else {
		t.UpdatedAt = NormalizeTimestampUTC(t.UpdatedAt)
	}
	t.OriginHost = strings.TrimSpace(t.OriginHost)
	t.CostUSD = roundCost(t.CostUSD)
	clampJSON := encodePermissionClampJSON(t.PermissionClamp)
	statusReasonJSON := encodeLocalizedNoticeJSON(t.StatusReason)
	stallMetaJSON := encodeTaskStallMetaJSON(t.StallMeta)
	var err error
	if st := s.getLazyStmt(lazyStmtCreateBotTask); st != nil {
		_, err = st.Exec(
			t.ID, t.BotID, t.Kind, t.Title, t.Prompt, t.Status, t.DeviceID, t.Harness, t.Model, t.PermissionMode, t.Workdir, t.WorkspaceID, t.ProjectID, t.Isolation, t.WorktreeBranch, t.WorktreePath, t.CheckpointRef, t.BaseRef, t.TargetBranch, boolToInt(t.LandToMain), t.RippleID, t.Alias, t.Role, t.GroupName, t.LastReadSeq, t.ForkedFrom, t.DispatchSeq, t.Delivery, t.ReplyToBotID, t.ReplyDelivery, encodeStringSliceJSON(t.DependsOn), t.ParentTaskID, t.RoutineID, t.RoutineName, t.Trigger, t.SlotKey, t.RuntimeSessionID, t.Output, t.Error, encodeStringSliceJSON(t.Tools), t.DurationMs, t.CostUSD, t.InputTokens, t.OutputTokens, t.LastContextTokens, t.LastContextWindowTokens, t.CreatedAt,
			t.StartedAt, t.FinishedAt, t.InjectedAt,
			t.LastProgressAt, t.CurrentAction, t.StalledAt, t.StallAlertCardID, t.RecoveryState, t.RecoverySummary, clampJSON, statusReasonJSON, t.TimeoutSec, t.OriginHost, t.UpdatedAt, stallMetaJSON,
		)
	} else {
		_, err = s.db.Exec(
			`
			INSERT INTO bot_tasks(`+botTaskSelectCols+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			t.ID, t.BotID, t.Kind, t.Title, t.Prompt, t.Status, t.DeviceID, t.Harness, t.Model, t.PermissionMode, t.Workdir, t.WorkspaceID, t.ProjectID, t.Isolation, t.WorktreeBranch, t.WorktreePath, t.CheckpointRef, t.BaseRef, t.TargetBranch, boolToInt(t.LandToMain), t.RippleID, t.Alias, t.Role, t.GroupName, t.LastReadSeq, t.ForkedFrom, t.DispatchSeq, t.Delivery, t.ReplyToBotID, t.ReplyDelivery, encodeStringSliceJSON(t.DependsOn), t.ParentTaskID, t.RoutineID, t.RoutineName, t.Trigger, t.SlotKey, t.RuntimeSessionID, t.Output, t.Error, encodeStringSliceJSON(t.Tools), t.DurationMs, t.CostUSD, t.InputTokens, t.OutputTokens, t.LastContextTokens, t.LastContextWindowTokens, t.CreatedAt,
			t.StartedAt, t.FinishedAt, t.InjectedAt,
			t.LastProgressAt, t.CurrentAction, t.StalledAt, t.StallAlertCardID, t.RecoveryState, t.RecoverySummary, clampJSON, statusReasonJSON, t.TimeoutSec, t.OriginHost, t.UpdatedAt, stallMetaJSON,
		)
	}
	zzIf(err == nil, func() { s.bumpTaskVersion() })
	return t, err
}
func (s *Store) GetBotTask(taskID string) (BotTask, bool, error) {
	if s == nil || s.reader() == nil {
		return BotTask{}, false, errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	cached, ver, hit := s.taskByIDCache.get(id)
	if hit {
		if !cached.ok {
			return BotTask{}, false, nil
		}
		return cloneBotTask(cached.val), true, nil
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetBotTask); st != nil {
		row = st.QueryRow(id)
	} else {
		row = s.reader().QueryRow(`SELECT `+botTaskSelectCols+` FROM bot_tasks WHERE id = ?`, id)
	}
	t, err := scanBotTaskRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		s.taskByIDCache.put(id, ver, optVal[BotTask]{}, 256)
		return BotTask{}, false, nil
	}
	if err != nil {
		return BotTask{}, false, err
	}
	s.taskByIDCache.put(id, ver, optVal[BotTask]{val: cloneBotTask(t), ok: true}, 256)
	return t, true, nil
}

// GetBotTaskFresh reads a bot task directly from SQLite, bypassing the
// in-process taskByIDCache. Use this in fencing, watchdog, and recovery paths
// where another process may have mutated dispatch_seq or status.
func (s *Store) GetBotTaskFresh(taskID string) (BotTask, bool, error) {
	if s == nil || s.reader() == nil {
		return BotTask{}, false, errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetBotTask); st != nil {
		row = st.QueryRow(id)
	} else {
		row = s.reader().QueryRow(`SELECT `+botTaskSelectCols+` FROM bot_tasks WHERE id = ?`, id)
	}
	t, err := scanBotTaskRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return BotTask{}, false, nil
	}
	if err != nil {
		return BotTask{}, false, err
	}
	return t, true, nil
}
func (s *Store) UpdateBotTask(t BotTask) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	t.CostUSD = roundCost(t.CostUSD)
	t.UpdatedAt = formatFixedUTC(time.Now())
	origin := strings.TrimSpace(t.OriginHost)
	toolsJSON := encodeStringSliceJSON(t.Tools)
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateBotTask); st != nil {
		res, err = st.Exec(
			t.Title, t.Prompt, t.Status, t.DeviceID, t.Harness, t.Model, t.PermissionMode, t.Workdir, t.WorkspaceID, t.ProjectID, t.Isolation, t.WorktreeBranch, t.WorktreePath, t.CheckpointRef, t.BaseRef, t.TargetBranch, boolToInt(t.LandToMain), t.RippleID, t.Alias, t.Role, t.GroupName, t.LastReadSeq, t.ForkedFrom, t.Delivery, t.ReplyToBotID, t.ReplyDelivery, t.RuntimeSessionID, t.Output, t.Error, toolsJSON, t.DurationMs, t.CostUSD, t.InputTokens, t.OutputTokens, t.LastContextTokens, t.LastContextWindowTokens, t.StartedAt, t.FinishedAt, t.InjectedAt, t.LastProgressAt, t.CurrentAction, t.StalledAt, t.StallAlertCardID, t.RecoveryState, t.RecoverySummary, encodePermissionClampJSON(t.PermissionClamp), encodeLocalizedNoticeJSON(t.StatusReason), t.TimeoutSec, origin, origin, t.UpdatedAt, encodeTaskStallMetaJSON(t.StallMeta), t.ID,
		)
	} else {
		args := append(botTaskUpdateArgs(t), t.ID)
		res, err = s.db.Exec(
			`
			UPDATE bot_tasks
			SET `+botTaskUpdateSetSQL+`
			WHERE id = ?
		`,
			args...,
		)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) UpdateBotTaskIfNotCancelled(t BotTask) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	t.CostUSD = roundCost(t.CostUSD)
	args := append(botTaskUpdateArgs(t), t.ID, TaskStatusCancelled)
	res, err := s.db.Exec(
		`
			UPDATE bot_tasks
			SET `+botTaskUpdateSetSQL+`
			WHERE id = ? AND status != ?
		`,
		args...,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	zzIf(n > 0, func() { s.bumpTaskVersion() })
	return n > 0, nil
}
func (s *Store) UpdateBotTaskWorktree(taskID, worktreePath, worktreeBranch, baseRef, checkpointRef string) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateBotTaskWorktree); st != nil {
		res, err = st.Exec(worktreePath, worktreeBranch, baseRef, checkpointRef, strings.TrimSpace(taskID))
	} else {
		res, err = s.db.Exec(
			`
			UPDATE bot_tasks
			SET worktree_path = ?, worktree_branch = ?, base_ref = ?, checkpoint_ref = ?
			WHERE id = ?
		`,
			worktreePath, worktreeBranch, baseRef, checkpointRef, strings.TrimSpace(taskID),
		)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) UpdateBotTaskCheckpoint(taskID, checkpointRef string) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateBotTaskCheckpoint); st != nil {
		res, err = st.Exec(checkpointRef, strings.TrimSpace(taskID))
	} else {
		res, err = s.db.Exec(
			`
			UPDATE bot_tasks
			SET checkpoint_ref = ?
			WHERE id = ?
		`,
			checkpointRef, strings.TrimSpace(taskID),
		)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) UpdateBotTaskProgress(taskID, lastProgressAt, currentAction, stalledAt, stallAlertCardID string) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return ErrTaskNotFound
	}
	updAt := formatFixedUTC(time.Now())
	for _, cand := range []string{lastProgressAt, stalledAt} {
		if n := NormalizeTimestampUTC(strings.TrimSpace(cand)); n != "" && n > updAt {
			updAt = n
		}
	}
	res, err := s.db.Exec(
		`
		UPDATE bot_tasks
		SET last_progress_at = ?, current_action = ?, stalled_at = ?, stall_alert_card_id = ?,
		    updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END
		WHERE id = ?
	`,
		lastProgressAt, currentAction, stalledAt, stallAlertCardID, updAt, updAt, id,
	)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) UpdateBotTaskStallMeta(taskID string, meta *TaskStallMeta) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return ErrTaskNotFound
	}
	updAt := formatFixedUTC(time.Now())
	if meta != nil {
		for _, cand := range []string{meta.LastKeepWaitingAt, meta.ActionStartedAt} {
			if n := NormalizeTimestampUTC(strings.TrimSpace(cand)); n != "" && n > updAt {
				updAt = n
			}
		}
	}
	res, err := s.db.Exec(
		`
		UPDATE bot_tasks
		SET stall_meta_json = ?,
		    updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END
		WHERE id = ?
	`,
		encodeTaskStallMetaJSON(meta), updAt, updAt, id,
	)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) UpdateBotTaskLastReadSeq(taskID string, seq int64) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	var res sql.Result
	var err error
	if st := s.getLazyStmt(lazyStmtUpdateBotTaskLastReadSeq); st != nil {
		res, err = st.Exec(seq, strings.TrimSpace(taskID))
	} else {
		res, err = s.db.Exec(
			`
		UPDATE bot_tasks
		SET last_read_seq = MAX(last_read_seq, ?)
		WHERE id = ?
	`,
			seq, strings.TrimSpace(taskID),
		)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrTaskNotFound
	}
	s.bumpTaskVersion()
	return nil
}
func (s *Store) ListBotTasksWithWorktree(botID string) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	var rows *sql.Rows
	var err error
	if b := strings.TrimSpace(botID); b != "" {
		rows, err = s.reader().Query(
			`
			SELECT `+botTaskSelectCols+`
			FROM bot_tasks
			WHERE bot_id = ?
			  AND (worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != '')
			ORDER BY created_at DESC, rowid DESC
		`,
			b,
		)
	} else {
		rows, err = s.reader().Query(`
			SELECT ` + botTaskSelectCols + `
			FROM bot_tasks
			WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != ''
			ORDER BY created_at DESC, rowid DESC
		`)
	}
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanBotTaskRow, 8)
}
func (s *Store) ListDistinctKnownRepoDirs(limit int) ([]string, error) {
	if s == nil || s.reader() == nil {
		return []string{}, nil
	}
	zzIf(limit <= 0, func() { limit = 200 })
	rows, err := s.reader().Query(
		`
		SELECT dir FROM (
			SELECT repo_root AS dir FROM ripples WHERE repo_root != ''
			UNION
			SELECT workdir AS dir FROM ripples WHERE workdir != ''
			UNION
			SELECT workdir AS dir FROM bot_tasks WHERE workdir != '' AND (device_id = '' OR device_id = 'local')
		)
		LIMIT ?
	`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var dir string
		if err := rows.Scan(&dir); err != nil {
			return nil, err
		}
		if d := strings.TrimSpace(dir); d != "" {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}
func (s *Store) BumpBotTaskDispatchSeq(taskID string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return 0, ErrTaskNotFound
	}
	if st := s.getLazyStmt(lazyStmtBumpBotTaskDispatchSeq); st != nil {
		var next int64
		if err := st.QueryRow(id).Scan(&next); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, ErrTaskNotFound
			}
			return 0, err
		}
		s.bumpTaskVersion()
		return next, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE bot_tasks SET dispatch_seq = dispatch_seq + 1 WHERE id = ?`, id)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return 0, ErrTaskNotFound
	}
	var next int64
	if err := tx.QueryRow(`SELECT dispatch_seq FROM bot_tasks WHERE id = ?`, id).Scan(&next); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrTaskNotFound
		}
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.bumpTaskVersion()
	return next, nil
}
func (s *Store) UpdateBotTaskFenced(t BotTask, expectedDispatchSeq int64) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	t.CostUSD = roundCost(t.CostUSD)
	t.UpdatedAt = formatFixedUTC(time.Now())
	origin := strings.TrimSpace(t.OriginHost)
	toolsJSON := encodeStringSliceJSON(t.Tools)
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateBotTaskFenced); st != nil {
		res, err = st.Exec(
			t.Title, t.Prompt, t.Status, t.DeviceID, t.Harness, t.Model, t.PermissionMode, t.Workdir, t.WorkspaceID, t.ProjectID, t.Isolation, t.WorktreeBranch, t.WorktreePath, t.CheckpointRef, t.BaseRef, t.TargetBranch, boolToInt(t.LandToMain), t.RippleID, t.Alias, t.Role, t.GroupName, t.LastReadSeq, t.ForkedFrom, t.Delivery, t.ReplyToBotID, t.ReplyDelivery, t.RuntimeSessionID, t.Output, t.Error, toolsJSON, t.DurationMs, t.CostUSD, t.InputTokens, t.OutputTokens, t.LastContextTokens, t.LastContextWindowTokens, t.StartedAt, t.FinishedAt, t.InjectedAt, t.LastProgressAt, t.CurrentAction, t.StalledAt, t.StallAlertCardID, t.RecoveryState, t.RecoverySummary, encodePermissionClampJSON(t.PermissionClamp), encodeLocalizedNoticeJSON(t.StatusReason), t.TimeoutSec, origin, origin, t.UpdatedAt, encodeTaskStallMetaJSON(t.StallMeta), t.ID, expectedDispatchSeq,
		)
	} else {
		args := append(botTaskUpdateArgs(t), t.ID, expectedDispatchSeq)
		res, err = s.db.Exec(
			`
			UPDATE bot_tasks
			SET `+botTaskUpdateSetSQL+`
			WHERE id = ? AND dispatch_seq = ?
		`,
			args...,
		)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	// Always bump task cache version — even when n == 0 (fenced out by an
	// external writer) — so subsequent GetBotTask/ListBotTasks calls see the
	// updated dispatch_seq/status rather than stale in-process cache entries.
	s.bumpTaskVersion()
	return n > 0, nil
}
func (s *Store) ListBotTasks(botID string, filter TaskListFilter) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	limit := filter.Limit
	zzIf(limit <= 0, func() { limit = 50 })
	limit = min(limit, 200)
	b, k, rid := strings.TrimSpace(botID), strings.TrimSpace(filter.Kind), strings.TrimSpace(filter.RippleID)
	statuses, statusesKey := normalizeFilterStatuses(filter.Status, filter.Statuses)
	st := ""
	if len(statuses) == 1 {
		st = statuses[0]
		statusesKey = ""
	}
	ver, key := s.taskVer.Load()+1, taskListCacheKey{botID: b, kind: k, status: st, statusesKey: statusesKey, rippleID: rid, limit: limit}
	if !filter.BypassCache {
		s.taskCacheMu.RLock()
		ent, ok := s.taskListCache[key]
		s.taskCacheMu.RUnlock()
		if ok && ent.ver == ver {
			return cloneBotTasks(ent.tasks), nil
		}
	}
	var where []string
	var args []any
	zzIf(b != "", func() { where, args = append(where, "bot_id = ?"), append(args, b) })
	zzIf(k != "", func() { where, args = append(where, "kind = ?"), append(args, k) })
	if len(statuses) == 1 {
		where, args = append(where, "status = ?"), append(args, statuses[0])
	} else if len(statuses) > 1 {
		placeholders := strings.Repeat("?,", len(statuses))
		placeholders = placeholders[:len(placeholders)-1]
		where = append(where, "status IN ("+placeholders+")")
		for _, sv := range statuses {
			args = append(args, sv)
		}
	}
	zzIf(rid != "", func() { where, args = append(where, "ripple_id = ?"), append(args, rid) })
	clause := ""
	zzIf(len(where) > 0, func() { clause = "WHERE " + strings.Join(where, " AND ") })
	args = append(args, limit)
	rows, err := s.reader().Query(
		`
		SELECT `+botTaskSelectCols+`
		FROM bot_tasks
		`+clause+`
		ORDER BY created_at DESC, rowid DESC
		LIMIT ?
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, scanBotTaskRow, min(limit, 32))
	if err != nil {
		return nil, err
	}
	if !filter.BypassCache && s.taskVer.Load()+1 == ver {
		cached := cloneBotTasks(out)
		s.taskCacheMu.Lock()
		if s.taskVer.Load()+1 == ver {
			zzIf(s.taskListCache == nil || len(s.taskListCache) >= 64, func() { s.taskListCache = make(map[taskListCacheKey]taskListCacheEntry, 16) })
			s.taskListCache[key] = taskListCacheEntry{ver: ver, tasks: cached}
		}
		s.taskCacheMu.Unlock()
	}
	return out, nil
}

type BotTaskEventInput struct {
	TaskID, BotID, EventType string
	Payload                  any
}

func (s *Store) AppendBotTaskEventsBatch(items []BotTaskEventInput) ([]BotTaskEvent, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("state store unavailable")
	}
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) == 1 {
		ev, err := s.AppendBotTaskEvent(items[0].TaskID, items[0].BotID, items[0].EventType, items[0].Payload)
		if err != nil {
			return nil, err
		}
		return []BotTaskEvent{ev}, nil
	}
	_ = s.getLazyStmt(lazyStmtAppendBotTaskEvent)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { zzIf(tx != nil, func() { _ = tx.Rollback() }) }()
	var stmt *sql.Stmt
	if st := s.getCachedLazyStmt(lazyStmtAppendBotTaskEvent); st != nil {
		stmt = tx.Stmt(st)
	} else {
		var pErr error
		stmt, pErr = tx.Prepare(`
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`)
		if pErr != nil {
			return nil, pErr
		}
	}
	defer stmt.Close()
	now, out := formatFixedUTC(time.Now()), make([]BotTaskEvent, 0, len(items))
	for _, it := range items {
		payloadJSON := "{}"
		if it.Payload != nil {
			if b, mErr := json.Marshal(it.Payload); mErr == nil {
				payloadJSON = string(b)
			}
		}
		res, execErr := stmt.Exec(it.TaskID, it.BotID, it.EventType, payloadJSON, now)
		if execErr != nil {
			return nil, execErr
		}
		seq, _ := res.LastInsertId()
		out = append(out, BotTaskEvent{Seq: seq, TaskID: it.TaskID, BotID: it.BotID, EventType: it.EventType, Payload: it.Payload, CreatedAt: now})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	tx = nil
	return out, nil
}
func (s *Store) AppendBotTaskEvent(taskID, botID, eventType string, payload any) (BotTaskEvent, error) {
	if s == nil || s.db == nil {
		return BotTaskEvent{}, errors.New("state store unavailable")
	}
	req := buildTaskEventGCReq(taskID, botID, eventType, payload)
	if s.taskEventGC != nil {
		return s.taskEventGC.submit(req)
	}
	res, err := s.execSingleTaskEvent(req)
	if err != nil {
		return BotTaskEvent{}, err
	}
	seq, _ := res.LastInsertId()
	return BotTaskEvent{Seq: seq, TaskID: taskID, BotID: botID, EventType: eventType, Payload: payload, CreatedAt: req.createdAt}, nil
}
func (s *Store) MarkBotTaskEventsBotRead(taskID string, seqs []int64, readAt string) ([]BotTaskEvent, error) {
	if s == nil || s.db == nil || strings.TrimSpace(taskID) == "" || len(seqs) == 0 {
		return nil, nil
	}
	if readAt = strings.TrimSpace(readAt); readAt == "" {
		readAt = formatFixedUTC(time.Now())
	} else {
		readAt = NormalizeTimestampUTC(readAt)
	}
	taskID = strings.TrimSpace(taskID)
	uniqueSeqs := make([]int64, 0, len(seqs))
	seen := make(map[int64]bool, len(seqs))
	for _, seq := range seqs {
		if seq <= 0 || seen[seq] {
			continue
		}
		seen[seq] = true
		uniqueSeqs = append(uniqueSeqs, seq)
	}
	if len(uniqueSeqs) == 0 {
		return nil, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	type rawEvent struct {
		seq         int64
		botID       string
		eventType   string
		payloadJSON string
		createdAt   string
	}
	bySeq := make(map[int64]rawEvent, len(uniqueSeqs))
	const chunkSize = 500
	for start := 0; start < len(uniqueSeqs); start += chunkSize {
		end := min(start+chunkSize, len(uniqueSeqs))
		chunk := uniqueSeqs[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		args = append(args, taskID)
		for _, seq := range chunk {
			args = append(args, seq)
		}
		rows, qerr := tx.Query(
			`SELECT seq, bot_id, event_type, payload_json, created_at FROM bot_task_events WHERE task_id = ? AND seq IN (`+placeholders+`)`,
			args...,
		)
		if qerr != nil {
			return nil, qerr
		}
		for rows.Next() {
			var r rawEvent
			if serr := rows.Scan(&r.seq, &r.botID, &r.eventType, &r.payloadJSON, &r.createdAt); serr != nil {
				_ = rows.Close()
				return nil, serr
			}
			bySeq[r.seq] = r
		}
		if rerr := rows.Err(); rerr != nil {
			_ = rows.Close()
			return nil, rerr
		}
		_ = rows.Close()
	}
	if len(bySeq) == 0 {
		return []BotTaskEvent{}, nil
	}

	var updStmt *sql.Stmt
	defer func() {
		if updStmt != nil {
			_ = updStmt.Close()
		}
	}()

	updated := make([]BotTaskEvent, 0, len(bySeq))
	for _, seq := range uniqueSeqs {
		r, ok := bySeq[seq]
		if !ok {
			continue
		}
		payloadMap := map[string]any{}
		zzIf(strings.TrimSpace(r.payloadJSON) != "", func() { _ = json.Unmarshal([]byte(r.payloadJSON), &payloadMap) })
		if existing, _ := payloadMap["botReadAt"].(string); strings.TrimSpace(existing) != "" {
			continue
		}
		payloadMap["botReadAt"] = readAt
		b, merr := json.Marshal(payloadMap)
		if merr != nil {
			continue
		}
		if updStmt == nil {
			var perr error
			updStmt, perr = tx.Prepare(`UPDATE bot_task_events SET payload_json = ? WHERE task_id = ? AND seq = ?`)
			if perr != nil {
				return updated, perr
			}
		}
		if _, uerr := updStmt.Exec(string(b), taskID, seq); uerr != nil {
			return updated, uerr
		}
		updated = append(updated, BotTaskEvent{Seq: seq, TaskID: taskID, BotID: r.botID, EventType: r.eventType, Payload: payloadMap, CreatedAt: r.createdAt})
	}
	if len(updated) == 0 {
		return updated, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}
func (s *Store) ListBotTaskEvents(taskID string, afterSeq int64, limit int) ([]BotTaskEvent, error) {
	return s.ListBotTaskEventsFiltered(taskID, afterSeq, limit, false)
}
func (s *Store) ListBotTaskEventsFiltered(taskID string, afterSeq int64, limit int, excludeChunks bool) ([]BotTaskEvent, error) {
	if s == nil || s.db == nil {
		return []BotTaskEvent{}, nil
	}
	zzIf(limit <= 0, func() { limit = 200 })
	limit = min(limit, 1000)
	tid := strings.TrimSpace(taskID)
	var rows *sql.Rows
	var err error
	var st *sql.Stmt
	if excludeChunks {
		st = s.getLazyStmt(lazyStmtListBotTaskEventsNonChunk)
	} else {
		st = s.getLazyStmt(lazyStmtListBotTaskEvents)
	}
	if st != nil {
		rows, err = st.Query(tid, afterSeq, limit)
	} else {
		query := `
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND seq > ?
	`
		args := []any{tid, afterSeq}
		if excludeChunks {
			// Use literal 'chunk' so SQLite matches partial index idx_bot_task_events_nonchunk.
			query += ` AND event_type != 'chunk'`
		}
		query += ` ORDER BY seq ASC LIMIT ?`
		args = append(args, limit)
		rows, err = s.reader().Query(query, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BotTaskEvent, 0, min(limit, 32))
	for rows.Next() {
		var ev BotTaskEvent
		var payloadJSON string
		if err := rows.Scan(&ev.Seq, &ev.TaskID, &ev.BotID, &ev.EventType, &payloadJSON, &ev.CreatedAt); err != nil {
			return nil, err
		}
		if payloadJSON != "" && payloadJSON != "{}" && payloadJSON != "null" {
			var decoded any
			ev.Payload = zzPick[any](json.Unmarshal([]byte(payloadJSON), &decoded) == nil, decoded, payloadJSON)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
func decodeBotTaskEventPayloadBytes(raw []byte) any {
	if len(raw) == 0 || (len(raw) == 2 && raw[0] == '{' && raw[1] == '}') || (len(raw) == 4 && string(raw) == "null") {
		return nil
	}
	var decoded any
	if json.Unmarshal(raw, &decoded) == nil {
		return decoded
	}
	return string(raw)
}
func decodeBotTaskEventPayload(payloadJSON string) any {
	if payloadJSON == "" || payloadJSON == "{}" || payloadJSON == "null" {
		return nil
	}
	var decoded any
	if json.Unmarshal([]byte(payloadJSON), &decoded) == nil {
		return decoded
	}
	return payloadJSON
}
func (s *Store) GetLatestBotTaskEventByType(taskID, eventType string) (BotTaskEvent, bool, error) {
	if s == nil || s.reader() == nil {
		return BotTaskEvent{}, false, nil
	}
	id, et := strings.TrimSpace(taskID), strings.TrimSpace(eventType)
	if id == "" || et == "" {
		return BotTaskEvent{}, false, nil
	}
	var ev BotTaskEvent
	var payloadJSON string
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetLatestBotTaskEventByType); st != nil {
		row = st.QueryRow(id, et)
	} else {
		row = s.reader().QueryRow(
			`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ?
		ORDER BY seq DESC
		LIMIT 1
	`,
			id, et,
		)
	}
	err := row.Scan(&ev.Seq, &ev.TaskID, &ev.BotID, &ev.EventType, &payloadJSON, &ev.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BotTaskEvent{}, false, nil
	}
	if err != nil {
		return BotTaskEvent{}, false, err
	}
	ev.Payload = decodeBotTaskEventPayload(payloadJSON)
	return ev, true, nil
}
func (s *Store) GetLatestBotTaskEventsByType(taskIDs []string, eventType string) (map[string]BotTaskEvent, error) {
	if s == nil || s.reader() == nil || len(taskIDs) == 0 {
		return map[string]BotTaskEvent{}, nil
	}
	et := strings.TrimSpace(eventType)
	if et == "" {
		return map[string]BotTaskEvent{}, nil
	}
	unique := make([]string, 0, len(taskIDs))
	if len(taskIDs) <= 16 {
		for _, raw := range taskIDs {
			id := strings.TrimSpace(raw)
			if id == "" || slices.Contains(unique, id) {
				continue
			}
			unique = append(unique, id)
		}
	} else {
		seen := make(map[string]struct{}, len(taskIDs))
		for _, raw := range taskIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id], unique = struct{}{}, append(unique, id)
		}
	}
	if len(unique) == 0 {
		return map[string]BotTaskEvent{}, nil
	}
	out := make(map[string]BotTaskEvent, min(len(unique), 16))
	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		end := min(start+chunkSize, len(unique))
		chunk := unique[start:end]
		placeholders, args := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ","), make([]any, 0, len(chunk)+1)
		args = append(args, et)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.reader().Query(
			`
			SELECT e.seq, e.task_id, e.bot_id, e.event_type, e.payload_json, e.created_at
			FROM bot_task_events e
			INNER JOIN (
				SELECT task_id, MAX(seq) AS max_seq
				FROM bot_task_events
				WHERE event_type = ? AND task_id IN (`+placeholders+`)
				GROUP BY task_id
			) latest ON e.seq = latest.max_seq
		`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		var rawPayload sql.RawBytes
		for rows.Next() {
			var ev BotTaskEvent
			if err := rows.Scan(&ev.Seq, &ev.TaskID, &ev.BotID, &ev.EventType, &rawPayload, &ev.CreatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			ev.Payload = decodeBotTaskEventPayloadBytes(rawPayload)
			out[ev.TaskID] = ev
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}
func (s *Store) LatestBotTaskMessageEventSeq(taskID string) (int64, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return 0, nil
	}
	var seq int64
	if err := s.reader().QueryRow(
		`
		SELECT COALESCE(MAX(seq), 0)
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ?
	`,
		id, TaskEventMessage,
	).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}
func (s *Store) ListBotTaskMessageEventsAfter(taskID string, afterSeq int64, limit int) ([]BotTaskEvent, error) {
	if s == nil || s.reader() == nil {
		return []BotTaskEvent{}, nil
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return []BotTaskEvent{}, nil
	}
	zzIf(limit <= 0, func() { limit = 200 })
	limit = min(limit, 1000)
	rows, err := s.reader().Query(
		`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`,
		id, TaskEventMessage, afterSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BotTaskEvent{}
	for rows.Next() {
		var ev BotTaskEvent
		var payloadJSON string
		if err := rows.Scan(&ev.Seq, &ev.TaskID, &ev.BotID, &ev.EventType, &payloadJSON, &ev.CreatedAt); err != nil {
			return nil, err
		}
		if payloadJSON != "" && payloadJSON != "{}" && payloadJSON != "null" {
			var decoded any
			ev.Payload = zzPick[any](json.Unmarshal([]byte(payloadJSON), &decoded) == nil, decoded, payloadJSON)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
func (s *Store) ClaimTaskReplyDelivery(taskID string) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return false, nil
	}
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(
		`
		UPDATE bot_tasks
		SET injected_at = ?
		WHERE id = ? AND injected_at = '' AND reply_to_bot_id != ''
	`,
		now, id,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	zzIf(n > 0, func() { s.bumpTaskVersion() })
	return n > 0, nil
}
func (s *Store) SettleInterruptedTasks(reason string) (int, error) {
	return s.SettleInterruptedTasksExcept(nil, reason)
}
func (s *Store) SettleInterruptedTasksExcept(excludeTaskIDs map[string]bool, reason string) (int, error) {
	settled, err := s.SettleInterruptedTasksReturningExcept(excludeTaskIDs, reason)
	return len(settled), err
}
func (s *Store) SettleInterruptedTasksReturningExcept(excludeTaskIDs map[string]bool, reason string) ([]BotTask, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	zzIf(strings.TrimSpace(reason) == "", func() { reason = "interrupted by hub restart" })
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`
		SELECT id, bot_id
		FROM bot_tasks
		WHERE status IN ('queued', 'running', 'waiting_approval', 'waiting_question', 'waiting_secret', 'waiting_takeover')
	`)
	if err != nil {
		return nil, err
	}
	type pair struct {
		id, botID string
	}
	var pending []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.botID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if len(excludeTaskIDs) > 0 && excludeTaskIDs[p.id] {
			continue
		}
		pending = append(pending, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if _ = rows.Close(); len(pending) == 0 {
		return nil, nil
	}
	now := formatFixedUTC(time.Now())
	updStmt, err := tx.Prepare(`
		UPDATE bot_tasks
		SET status = 'failed',
		    error = CASE WHEN error = '' THEN ? ELSE error END,
		    finished_at = CASE WHEN finished_at = '' THEN ? ELSE finished_at END
		WHERE id = ?
		  AND status IN ('queued', 'running', 'waiting_approval', 'waiting_question', 'waiting_secret', 'waiting_takeover')
	`)
	if err != nil {
		return nil, err
	}
	defer updStmt.Close()
	payloadJSON := "{}"
	if b, err := json.Marshal(map[string]any{"status": TaskStatusFailed, "error": reason}); err == nil {
		payloadJSON = string(b)
	}
	evtStmt, err := tx.Prepare(`
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, err
	}
	defer evtStmt.Close()
	settledIDs := make([]string, 0, len(pending))
	for _, p := range pending {
		res, err := updStmt.Exec(reason, now, p.id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			settledIDs = append(settledIDs, p.id)
			if _, err := evtStmt.Exec(p.id, p.botID, TaskEventStatus, payloadJSON, now); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	zzIf(len(settledIDs) > 0, func() { s.bumpTaskVersion() })
	settledTasks := make([]BotTask, 0, len(settledIDs))
	for _, id := range settledIDs {
		if tk, ok, gErr := s.GetBotTask(id); gErr == nil && ok {
			settledTasks = append(settledTasks, tk)
		}
	}
	return settledTasks, nil
}
func (s *Store) ListPendingTaskReceipts(botID string, limit int) ([]BotTask, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	zzIf(limit <= 0, func() { limit = 5 })
	rows, err := s.reader().Query(
		`
		SELECT `+botTaskSelectCols+`
		FROM (
			SELECT `+botTaskSelectCols+`, rowid AS _rid
			FROM bot_tasks
			WHERE bot_id = ?
			  AND delivery = 'receipt'
			  AND status = 'completed'
			  AND output != ''
			  AND injected_at = ''
			  AND reply_to_bot_id = ''
			  AND NOT EXISTS (SELECT 1 FROM routine_runs rr WHERE rr.id = bot_tasks.id)
			ORDER BY _rid DESC
			LIMIT ?
		) sub
		ORDER BY _rid ASC
	`,
		botID, limit,
	)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanBotTaskRow, limit)
}
func (s *Store) FindTaskMessageEventByClientMsgID(taskID, clientMsgID string) (BotTaskEvent, bool) {
	if s == nil || s.reader() == nil {
		return BotTaskEvent{}, false
	}
	taskID = strings.TrimSpace(taskID)
	clientMsgID = strings.TrimSpace(clientMsgID)
	if taskID == "" || clientMsgID == "" {
		return BotTaskEvent{}, false
	}
	encodedNeedle, err := json.Marshal(clientMsgID)
	if err != nil {
		return BotTaskEvent{}, false
	}
	rows, err := s.reader().Query(
		`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ? AND instr(payload_json, ?) > 0
		ORDER BY seq DESC
		LIMIT 32
	`,
		taskID, TaskEventMessage, string(encodedNeedle),
	)
	if err != nil {
		return BotTaskEvent{}, false
	}
	defer rows.Close()
	for rows.Next() {
		var (
			ev          BotTaskEvent
			payloadJSON string
		)
		if scanErr := rows.Scan(&ev.Seq, &ev.TaskID, &ev.BotID, &ev.EventType, &payloadJSON, &ev.CreatedAt); scanErr != nil {
			continue
		}
		var payload map[string]any
		if json.Unmarshal([]byte(payloadJSON), &payload) != nil {
			continue
		}
		if got, _ := payload["clientMsgId"].(string); got == clientMsgID {
			ev.Payload = payload
			return ev, true
		}
	}
	return BotTaskEvent{}, false
}
