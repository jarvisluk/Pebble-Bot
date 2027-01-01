package state

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func isWakeupTerminalStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case WakeupStatusFired, WakeupStatusCancelled, WakeupStatusExpired, WakeupStatusFailed:
		return true
	default:
		return false
	}
}

func taskEffectiveUpdatedAt(t BotTask) string {
	best := NormalizeTimestampUTC(strings.TrimSpace(t.UpdatedAt))
	for _, cand := range []string{t.FinishedAt, t.LastProgressAt, t.StalledAt, t.StartedAt, t.CreatedAt} {
		n := NormalizeTimestampUTC(strings.TrimSpace(cand))
		if n != "" && n > best {
			best = n
		}
	}
	if t.StallMeta != nil {
		if n := NormalizeTimestampUTC(strings.TrimSpace(t.StallMeta.LastKeepWaitingAt)); n != "" && n > best {
			best = n
		}
	}
	return best
}

func botTasksLedgerEquivalent(a, b BotTask) bool {
	return a.Status == b.Status &&
		a.Title == b.Title &&
		a.DeviceID == b.DeviceID &&
		a.Harness == b.Harness &&
		a.Model == b.Model &&
		a.PermissionMode == b.PermissionMode &&
		a.Workdir == b.Workdir &&
		a.WorkspaceID == b.WorkspaceID &&
		a.ProjectID == b.ProjectID &&
		a.Isolation == b.Isolation &&
		a.WorktreeBranch == b.WorktreeBranch &&
		a.WorktreePath == b.WorktreePath &&
		a.CheckpointRef == b.CheckpointRef &&
		a.BaseRef == b.BaseRef &&
		a.TargetBranch == b.TargetBranch &&
		a.LandToMain == b.LandToMain &&
		a.RippleID == b.RippleID &&
		a.Alias == b.Alias &&
		a.Role == b.Role &&
		a.GroupName == b.GroupName &&
		a.LastReadSeq == b.LastReadSeq &&
		a.DispatchSeq == b.DispatchSeq &&
		a.Delivery == b.Delivery &&
		a.ReplyToBotID == b.ReplyToBotID &&
		a.ReplyDelivery == b.ReplyDelivery &&
		slices.Equal(a.DependsOn, b.DependsOn) &&
		a.Output == b.Output &&
		a.Error == b.Error &&
		slices.Equal(a.Tools, b.Tools) &&
		a.DurationMs == b.DurationMs &&
		a.FinishedAt == b.FinishedAt &&
		a.InjectedAt == b.InjectedAt &&
		a.LastProgressAt == b.LastProgressAt &&
		a.CurrentAction == b.CurrentAction &&
		a.StalledAt == b.StalledAt &&
		a.StallAlertCardID == b.StallAlertCardID &&
		TaskStallMetaEqual(a.StallMeta, b.StallMeta) &&
		a.RecoveryState == b.RecoveryState &&
		a.RecoverySummary == b.RecoverySummary &&
		LocalizedNoticesEqual(a.StatusReason, b.StatusReason) &&
		a.OriginHost == b.OriginHost
}

// UpsertSyncedBotTask merges a BotTask snapshot replicated from a peer host into
// local SQLite. Local RuntimeSessionID bindings are never overwritten across hosts,
// terminal states are monotonic against stale updates, and identical snapshots
// return changed=false to prevent sync echo loops.
func (s *Store) UpsertSyncedBotTask(in BotTask) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	in.ID = strings.TrimSpace(in.ID)
	in.BotID = strings.TrimSpace(in.BotID)
	if in.ID == "" || in.BotID == "" {
		return false, nil
	}
	in.Kind = cmp.Or(strings.TrimSpace(in.Kind), TaskKindWorker)
	in.Status = cmp.Or(strings.TrimSpace(in.Status), TaskStatusQueued)
	in.DeviceID = cmp.Or(strings.TrimSpace(in.DeviceID), "local")
	in.Delivery = cmp.Or(strings.TrimSpace(in.Delivery), TaskDeliveryReceipt)
	in.OriginHost = strings.TrimSpace(in.OriginHost)
	// Never import a remote host's local runtime_session_id handle.
	in.RuntimeSessionID = ""
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = formatFixedUTC(time.Now())
	} else {
		in.CreatedAt = NormalizeTimestampUTC(in.CreatedAt)
	}
	inUpd := taskEffectiveUpdatedAt(in)
	if inUpd == "" {
		inUpd = in.CreatedAt
	}
	in.UpdatedAt = inUpd
	in.CostUSD = roundCost(in.CostUSD)

	cur, exists, err := s.GetBotTaskFresh(in.ID)
	if err != nil {
		return false, err
	}
	if !exists {
		if _, err := s.CreateBotTask(in); err != nil {
			// Handle rare concurrent insert race by falling through to merge.
			cur, exists, gErr := s.GetBotTaskFresh(in.ID)
			if gErr != nil || !exists {
				return false, err
			}
			return s.mergeExistingSyncedBotTask(cur, in)
		}
		return true, nil
	}
	return s.mergeExistingSyncedBotTask(cur, in)
}

func (s *Store) mergeExistingSyncedBotTask(cur, in BotTask) (bool, error) {
	curUpd := taskEffectiveUpdatedAt(cur)
	inUpd := taskEffectiveUpdatedAt(in)

	curTerm := IsTaskTerminalStatus(cur.Status)
	inTerm := IsTaskTerminalStatus(in.Status)

	// paused_offline must NEVER overwrite a locally completed or cancelled task,
	// regardless of timestamps.
	if in.Status == TaskStatusPausedOffline && (cur.Status == TaskStatusCompleted || cur.Status == TaskStatusCancelled) {
		return false, nil
	}
	// Never regress a terminal task back to non-terminal via a stale/older peer snapshot.
	if curTerm && !inTerm && inUpd <= curUpd {
		return false, nil
	}
	// Allow a surviving host's active takeover update to supersede a local
	// paused_offline snapshot even if the rebooting host stamped a slightly later UpdatedAt.
	inTakenOverActive := cur.Status == TaskStatusPausedOffline && in.Status != TaskStatusPausedOffline &&
		((strings.TrimSpace(in.OriginHost) != "" && !strings.EqualFold(strings.TrimSpace(in.OriginHost), strings.TrimSpace(cur.OriginHost))) ||
			(strings.TrimSpace(in.DeviceID) != "" && !strings.EqualFold(strings.TrimSpace(in.DeviceID), strings.TrimSpace(cur.DeviceID))))
	// Allow a keep-waiting count, grace deadline, or progress-epoch advance
	// (e.g. from originHost under minor clock skew or heterogeneous old/new
	// nodes) to clear stale stall flags and sync stall state monotonically.
	curEpoch := 0
	if cur.StallMeta != nil {
		curEpoch = cur.StallMeta.ProgressEpoch
	}
	inKeepWaitingAdvance := in.StallMeta != nil &&
		((in.StallMeta.KeepWaitingCount > 0 && (cur.StallMeta == nil || in.StallMeta.KeepWaitingCount > cur.StallMeta.KeepWaitingCount)) ||
			(in.StallMeta.ProgressEpoch > curEpoch) ||
			(in.StallMeta.ProgressEpoch == curEpoch && strings.TrimSpace(in.StallMeta.SnoozedUntil) != "" &&
				(cur.StallMeta == nil || strings.TrimSpace(in.StallMeta.SnoozedUntil) > strings.TrimSpace(cur.StallMeta.SnoozedUntil))))
	// If local snapshot is strictly newer and incoming isn't moving a non-terminal task to terminal, skip.
	if curUpd != "" && inUpd != "" && inUpd < curUpd && !(inTerm && !curTerm) && !inTakenOverActive && !inKeepWaitingAdvance {
		return false, nil
	}

	merged := in
	// Preserve host-local runtime session binding unconditionally.
	merged.RuntimeSessionID = cur.RuntimeSessionID
	if merged.OriginHost == "" {
		merged.OriginHost = cur.OriginHost
	}
	if merged.Prompt == "" {
		merged.Prompt = cur.Prompt
	}
	if merged.Title == "" {
		merged.Title = cur.Title
	}
	if len(merged.DependsOn) == 0 && len(cur.DependsOn) > 0 {
		merged.DependsOn = append([]string(nil), cur.DependsOn...)
	}
	if cur.LastReadSeq > merged.LastReadSeq {
		merged.LastReadSeq = cur.LastReadSeq
	}
	if cur.DispatchSeq > merged.DispatchSeq {
		merged.DispatchSeq = cur.DispatchSeq
	}
	if cur.InjectedAt != "" && merged.InjectedAt == "" {
		merged.InjectedAt = cur.InjectedAt
	}
	if cur.CreatedAt != "" && (merged.CreatedAt == "" || cur.CreatedAt < merged.CreatedAt) {
		merged.CreatedAt = cur.CreatedAt
	}
	if cur.StartedAt != "" && merged.StartedAt == "" {
		merged.StartedAt = cur.StartedAt
	}
	if cur.WorktreeBranch != "" && merged.WorktreeBranch == "" {
		merged.WorktreeBranch = cur.WorktreeBranch
	}
	if cur.WorktreePath != "" && merged.WorktreePath == "" {
		merged.WorktreePath = cur.WorktreePath
	}
	if cur.CheckpointRef != "" && merged.CheckpointRef == "" {
		merged.CheckpointRef = cur.CheckpointRef
	}
	if cur.BaseRef != "" && merged.BaseRef == "" {
		merged.BaseRef = cur.BaseRef
	}
	if cur.Output != "" && merged.Output == "" {
		merged.Output = cur.Output
	}
	if cur.RecoverySummary != "" && merged.RecoverySummary == "" {
		merged.RecoverySummary = cur.RecoverySummary
	}
	if cur.StatusReason.HasContent() && !merged.StatusReason.HasContent() {
		merged.StatusReason = CloneLocalizedNotice(cur.StatusReason)
	}
	if len(merged.Tools) == 0 && len(cur.Tools) > 0 {
		merged.Tools = append([]string(nil), cur.Tools...)
	}
	merged.StallMeta = MergeTaskStallMeta(cur.StallMeta, in.StallMeta)
	if inUpd >= curUpd {
		merged.UpdatedAt = inUpd
	} else {
		merged.UpdatedAt = curUpd
	}
	if botTasksLedgerEquivalent(cur, merged) {
		return false, nil
	}

	merged.CostUSD = roundCost(merged.CostUSD)
	_, err := s.db.Exec(
		`UPDATE bot_tasks SET
			title = ?, prompt = ?, status = ?, device_id = ?, harness = ?, model = ?,
			permission_mode = ?, workdir = ?, workspace_id = ?, project_id = ?, isolation = ?,
			worktree_branch = ?, worktree_path = ?, checkpoint_ref = ?, base_ref = ?,
			target_branch = ?, land_to_main = ?,
			ripple_id = ?, alias = ?, role = ?, group_name = ?, last_read_seq = ?, forked_from = ?,
			dispatch_seq = ?, delivery = ?, reply_to_bot_id = ?, reply_delivery = ?, depends_on_json = ?,
			runtime_session_id = ?, output = ?, error = ?, tools_json = ?, duration_ms = ?, cost_usd = ?,
			input_tokens = ?, output_tokens = ?, last_context_tokens = ?, last_context_window_tokens = ?,
			started_at = ?, finished_at = ?, injected_at = ?,
			last_progress_at = ?, current_action = ?, stalled_at = ?, stall_alert_card_id = ?,
			recovery_state = ?, recovery_summary = ?, permission_clamp_json = ?, status_reason_json = ?, timeout_sec = ?,
			origin_host = ?, updated_at = ?, stall_meta_json = ?
		WHERE id = ?`,
		merged.Title, merged.Prompt, merged.Status, merged.DeviceID, merged.Harness, merged.Model,
		merged.PermissionMode, merged.Workdir, merged.WorkspaceID, merged.ProjectID, merged.Isolation,
		merged.WorktreeBranch, merged.WorktreePath, merged.CheckpointRef, merged.BaseRef,
		merged.TargetBranch, boolToInt(merged.LandToMain),
		merged.RippleID, merged.Alias, merged.Role, merged.GroupName, merged.LastReadSeq, merged.ForkedFrom,
		merged.DispatchSeq, merged.Delivery, merged.ReplyToBotID, merged.ReplyDelivery, encodeStringSliceJSON(merged.DependsOn),
		merged.RuntimeSessionID, merged.Output, merged.Error, encodeStringSliceJSON(merged.Tools), merged.DurationMs, merged.CostUSD,
		merged.InputTokens, merged.OutputTokens, merged.LastContextTokens, merged.LastContextWindowTokens,
		merged.StartedAt, merged.FinishedAt, merged.InjectedAt,
		merged.LastProgressAt, merged.CurrentAction, merged.StalledAt, merged.StallAlertCardID,
		merged.RecoveryState, merged.RecoverySummary, encodePermissionClampJSON(merged.PermissionClamp), encodeLocalizedNoticeJSON(merged.StatusReason), merged.TimeoutSec,
		merged.OriginHost, merged.UpdatedAt, encodeTaskStallMetaJSON(merged.StallMeta), merged.ID,
	)
	if err != nil {
		return false, err
	}
	s.bumpTaskVersion()
	return true, nil
}

// UpsertSyncedRipple merges a peer-replicated Ripple record using LWW + monotonic counters.
func (s *Store) UpsertSyncedRipple(in Ripple) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	in.ID = strings.TrimSpace(in.ID)
	in.BotID = strings.TrimSpace(in.BotID)
	if in.ID == "" || in.BotID == "" {
		return false, nil
	}
	in.Status = cmp.Or(strings.TrimSpace(in.Status), RippleStatusActive)
	in.OriginHost = strings.TrimSpace(in.OriginHost)
	if in.MaxTurns <= 0 {
		in.MaxTurns = DefaultRippleMaxTurns
	}
	if in.StallTimeoutSec <= 0 {
		in.StallTimeoutSec = DefaultRippleStallTimeoutSec
	}
	now := formatFixedUTC(time.Now())
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = now
	} else {
		in.CreatedAt = NormalizeTimestampUTC(in.CreatedAt)
	}
	if strings.TrimSpace(in.UpdatedAt) == "" {
		in.UpdatedAt = in.CreatedAt
	} else {
		in.UpdatedAt = NormalizeTimestampUTC(in.UpdatedAt)
	}
	in.TotalCostUSD = roundCost(in.TotalCostUSD)

	cur, exists, err := s.GetRipple(in.ID)
	if err != nil {
		return false, err
	}
	if !exists {
		if _, err := s.CreateRipple(in); err != nil {
			cur, exists, gErr := s.GetRipple(in.ID)
			if gErr != nil || !exists {
				return false, err
			}
			return s.mergeExistingSyncedRipple(cur, in)
		}
		return true, nil
	}
	return s.mergeExistingSyncedRipple(cur, in)
}

func (s *Store) mergeExistingSyncedRipple(cur, in Ripple) (bool, error) {
	curUpd := NormalizeTimestampUTC(cur.UpdatedAt)
	inUpd := NormalizeTimestampUTC(in.UpdatedAt)
	curTerm := IsRippleTerminalStatus(cur.Status)
	inTerm := IsRippleTerminalStatus(in.Status)
	if curTerm && !inTerm && inUpd <= curUpd {
		return false, nil
	}
	if curUpd != "" && inUpd != "" && inUpd < curUpd && !(inTerm && !curTerm) {
		return false, nil
	}
	merged := in
	if merged.OriginHost == "" {
		merged.OriginHost = cur.OriginHost
	}
	if cur.CoordinatorReadSeq > merged.CoordinatorReadSeq {
		merged.CoordinatorReadSeq = cur.CoordinatorReadSeq
	}
	if cur.TotalTurns > merged.TotalTurns {
		merged.TotalTurns = cur.TotalTurns
	}
	if cur.TotalCostUSD > merged.TotalCostUSD {
		merged.TotalCostUSD = cur.TotalCostUSD
	}
	if cur.FinishedAt != "" && merged.FinishedAt == "" {
		merged.FinishedAt = cur.FinishedAt
	}
	if inUpd >= curUpd {
		merged.UpdatedAt = inUpd
	} else {
		merged.UpdatedAt = curUpd
	}
	if cur.Title == merged.Title &&
		cur.Goal == merged.Goal &&
		cur.Status == merged.Status &&
		cur.Workdir == merged.Workdir &&
		cur.DeviceID == merged.DeviceID &&
		cur.ProjectID == merged.ProjectID &&
		cur.WorkspaceID == merged.WorkspaceID &&
		cur.RepoRoot == merged.RepoRoot &&
		cur.TargetBranch == merged.TargetBranch &&
		cur.TargetWorktreePath == merged.TargetWorktreePath &&
		cur.LandToMain == merged.LandToMain &&
		cur.SetupCmd == merged.SetupCmd &&
		cur.CoordinatorReadSeq == merged.CoordinatorReadSeq &&
		cur.MaxTurns == merged.MaxTurns &&
		cur.TotalTurns == merged.TotalTurns &&
		cur.TotalCostUSD == merged.TotalCostUSD &&
		cur.FinishedAt == merged.FinishedAt &&
		cur.OriginHost == merged.OriginHost {
		return false, nil
	}
	_, err := s.db.Exec(
		`UPDATE ripples
		SET title = ?, goal = ?, status = ?, workdir = ?, device_id = ?, project_id = ?, workspace_id = ?,
		    repo_root = ?, target_branch = ?, target_worktree_path = ?, land_to_main = ?, setup_cmd = ?,
		    coordinator_read_seq = ?, max_turns = ?, total_turns = ?,
		    total_cost_usd = ?, stall_timeout_sec = ?, updated_at = ?, finished_at = ?, origin_host = ?
		WHERE id = ?`,
		merged.Title, merged.Goal, merged.Status, merged.Workdir, merged.DeviceID, merged.ProjectID, merged.WorkspaceID,
		merged.RepoRoot, merged.TargetBranch, merged.TargetWorktreePath, boolToInt(merged.LandToMain), merged.SetupCmd,
		merged.CoordinatorReadSeq, merged.MaxTurns, merged.TotalTurns,
		merged.TotalCostUSD, merged.StallTimeoutSec, merged.UpdatedAt, merged.FinishedAt, merged.OriginHost,
		merged.ID,
	)
	if err != nil {
		return false, err
	}
	s.rippleByIDCache.bump()
	s.rippleListCache.bump()
	return true, nil
}

// UpsertSyncedRipplePost idempotently inserts a peer-replicated RipplePost
// deduplicated by post_uid so repeated sync rounds never create duplicate posts.
func (s *Store) UpsertSyncedRipplePost(in RipplePost) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	rid := strings.TrimSpace(in.RippleID)
	if rid == "" {
		return false, nil
	}
	in.OriginHost = strings.TrimSpace(in.OriginHost)
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = formatFixedUTC(time.Now())
	} else {
		in.CreatedAt = NormalizeTimestampUTC(in.CreatedAt)
	}
	in.AuthorKind = cmp.Or(strings.TrimSpace(in.AuthorKind), RippleAuthorWorker)
	in.Kind = cmp.Or(strings.TrimSpace(in.Kind), RipplePostKindUpdate)
	uid := strings.TrimSpace(in.PostUID)
	if uid == "" {
		uid = fmt.Sprintf("sync:%s:%s:%d:%s", in.OriginHost, rid, in.Seq, in.CreatedAt)
	}
	attJSON := "{}"
	if len(in.Attachments) > 0 {
		if b, err := json.Marshal(in.Attachments); err == nil {
			attJSON = string(b)
		}
	}
	res, err := s.db.Exec(
		`INSERT OR IGNORE INTO ripple_posts(
			ripple_id, bot_id, author_kind, author_id, author_alias,
			mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rid, strings.TrimSpace(in.BotID), in.AuthorKind, strings.TrimSpace(in.AuthorID), strings.TrimSpace(in.AuthorAlias),
		encodeStringSliceJSON(in.Mentions), in.Kind, in.Body, attJSON, in.Hop, in.CreatedAt, in.OriginHost, uid,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	_, _ = s.db.Exec(`UPDATE ripples SET updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END WHERE id = ?`, in.CreatedAt, in.CreatedAt, rid)
	s.rippleByIDCache.bump()
	s.rippleListCache.bump()
	s.ripplePostCountCache.bump()
	s.rippleLatestPostCache.bump()
	return true, nil
}

// UpsertSyncedDeferredWakeup merges a peer-replicated DeferredWakeup record into
// SQLite and updates the in-memory wakeupPendingIndex. Terminal statuses never
// regress back to pending, and wait-target Done flags merge monotonically.
func (s *Store) UpsertSyncedDeferredWakeup(in DeferredWakeup) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("state store unavailable")
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return false, err
	}
	in.ID = strings.TrimSpace(in.ID)
	in.TargetKind = strings.ToLower(strings.TrimSpace(in.TargetKind))
	in.TargetID = strings.TrimSpace(in.TargetID)
	if in.ID == "" || in.TargetKind == "" || in.TargetID == "" {
		return false, nil
	}
	in.WaitMode = cmp.Or(strings.ToLower(strings.TrimSpace(in.WaitMode)), WakeupWaitModeAll)
	in.Status = cmp.Or(strings.ToLower(strings.TrimSpace(in.Status)), WakeupStatusPending)
	// Never import transient local 'delivering' lease state as delivering on a peer; treat as pending until fired.
	if in.Status == WakeupStatusDelivering {
		in.Status = WakeupStatusPending
	}
	in.FireAt = NormalizeTimestampUTC(strings.TrimSpace(in.FireAt))
	in.TimeoutAt = NormalizeTimestampUTC(strings.TrimSpace(in.TimeoutAt))
	now := formatFixedUTC(time.Now())
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = now
	} else {
		in.CreatedAt = NormalizeTimestampUTC(in.CreatedAt)
	}
	if strings.TrimSpace(in.UpdatedAt) == "" {
		in.UpdatedAt = in.CreatedAt
	} else {
		in.UpdatedAt = NormalizeTimestampUTC(in.UpdatedAt)
	}
	in.OriginHost = strings.TrimSpace(in.OriginHost)

	cur, exists, err := s.GetDeferredWakeup(in.ID)
	if err != nil {
		return false, err
	}
	if !exists {
		if _, err := s.CreateDeferredWakeup(in); err != nil {
			cur, exists, gErr := s.GetDeferredWakeup(in.ID)
			if gErr != nil || !exists {
				return false, err
			}
			return s.mergeExistingSyncedWakeup(cur, in)
		}
		return true, nil
	}
	return s.mergeExistingSyncedWakeup(cur, in)
}

func mergeWakeupWaitTargets(cur, in []WakeupWaitTarget) []WakeupWaitTarget {
	if len(in) == 0 {
		return append([]WakeupWaitTarget(nil), cur...)
	}
	curDone := make(map[string]bool, len(cur))
	for _, wt := range cur {
		if wt.Done {
			curDone[wt.Kind+":"+wt.ID] = true
		}
	}
	out := make([]WakeupWaitTarget, len(in))
	copy(out, in)
	for i := range out {
		if curDone[out[i].Kind+":"+out[i].ID] {
			out[i].Done = true
		}
	}
	return out
}

func (s *Store) mergeExistingSyncedWakeup(cur, in DeferredWakeup) (bool, error) {
	curTerm := isWakeupTerminalStatus(cur.Status)
	inTerm := isWakeupTerminalStatus(in.Status)
	curUpd := NormalizeTimestampUTC(cur.UpdatedAt)
	inUpd := NormalizeTimestampUTC(in.UpdatedAt)

	if curTerm && !inTerm {
		return false, nil
	}
	if !inTerm && curUpd != "" && inUpd != "" && inUpd < curUpd {
		return false, nil
	}
	merged := in
	merged.WaitTargets = mergeWakeupWaitTargets(cur.WaitTargets, in.WaitTargets)
	if merged.OriginHost == "" {
		merged.OriginHost = cur.OriginHost
	}
	if cur.CreatedAt != "" && (merged.CreatedAt == "" || cur.CreatedAt < merged.CreatedAt) {
		merged.CreatedAt = cur.CreatedAt
	}
	if inUpd >= curUpd {
		merged.UpdatedAt = inUpd
	} else {
		merged.UpdatedAt = curUpd
	}
	if cur.Status == merged.Status &&
		cur.TriggerReason == merged.TriggerReason &&
		cur.FireAt == merged.FireAt &&
		cur.TimeoutAt == merged.TimeoutAt &&
		cur.Prompt == merged.Prompt &&
		cur.OriginHost == merged.OriginHost &&
		encodeWakeupWaitTargetsJSON(cur.WaitTargets) == encodeWakeupWaitTargetsJSON(merged.WaitTargets) {
		return false, nil
	}
	passInt := 0
	if merged.PassSummary {
		passInt = 1
	}
	waitJSON := encodeWakeupWaitTargetsJSON(merged.WaitTargets)
	_, err := s.db.Exec(
		`UPDATE deferred_wakeups
		SET wait_targets_json = ?, wait_mode = ?, fire_at = ?, timeout_at = ?,
		    prompt = ?, pass_summary = ?, status = ?, trigger_reason = ?,
		    updated_at = ?, origin_host = ?,
		    lease_until = CASE WHEN ? != 'delivering' THEN '' ELSE lease_until END
		WHERE id = ?`,
		waitJSON, merged.WaitMode, merged.FireAt, merged.TimeoutAt,
		merged.Prompt, passInt, merged.Status, merged.TriggerReason,
		merged.UpdatedAt, merged.OriginHost, merged.Status, merged.ID,
	)
	if err != nil {
		return false, err
	}
	s.wakeupIdx.mu.Lock()
	if merged.Status == WakeupStatusPending {
		s.wakeupIdx.addPendingLocked(merged)
	} else {
		s.wakeupIdx.removePendingLocked(merged.ID)
	}
	s.wakeupIdx.mu.Unlock()
	return true, nil
}

// ListActiveTasksForHost returns non-terminal, non-paused-offline tasks whose
// execution device or originating host matches hostID.
func (s *Store) ListActiveTasksForHost(hostID string, limit int) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	target := strings.ToLower(strings.TrimSpace(hostID))
	if target == "" {
		return []BotTask{}, nil
	}
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 500)
	rows, err := s.reader().Query(
		`SELECT `+botTaskSelectCols+`
		FROM bot_tasks
		WHERE status IN ('queued', 'running', 'waiting_approval', 'waiting_question', 'waiting_secret', 'waiting_takeover')
		  AND (LOWER(device_id) = ? OR LOWER(origin_host) = ?)
		ORDER BY created_at ASC, rowid ASC
		LIMIT ?`,
		target, target, limit,
	)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanBotTaskRow, 16)
}

// ListDependentBotTasks returns all non-terminal tasks whose depends_on_json
// references depTaskID.
func (s *Store) ListDependentBotTasks(depTaskID string) ([]BotTask, error) {
	if s == nil || s.reader() == nil {
		return []BotTask{}, nil
	}
	depID := strings.TrimSpace(depTaskID)
	if depID == "" {
		return []BotTask{}, nil
	}
	needle, err := json.Marshal(depID)
	if err != nil {
		return nil, err
	}
	rows, err := s.reader().Query(
		`SELECT `+botTaskSelectCols+`
		FROM bot_tasks
		WHERE status NOT IN ('completed', 'failed', 'cancelled')
		  AND depends_on_json != '[]'
		  AND instr(depends_on_json, ?) > 0
		ORDER BY created_at ASC, rowid ASC
		LIMIT 200`,
		string(needle),
	)
	if err != nil {
		return nil, err
	}
	candidates, err := scanAllRows(rows, scanBotTaskRow, 8)
	if err != nil {
		return nil, err
	}
	var out []BotTask
	for _, tk := range candidates {
		if slices.Contains(tk.DependsOn, depID) {
			out = append(out, tk)
		}
	}
	return out, nil
}
