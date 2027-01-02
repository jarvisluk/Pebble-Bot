package state

import (
	"database/sql"
)

const syncSessionExportCols = `id, bot_id, title, status, handoff_note, last_error, created_at, last_active_at, ended_at, turn_count, total_cost_usd, harness, model, owner_host, provider, last_input_tokens, last_cache_read_tokens, last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at, last_cache_ttl_sec, MAX(created_at, last_active_at, ended_at)`

type lazyStmtSlot uint16

const (
	lazyStmtInsertMessage lazyStmtSlot = iota
	lazyStmtTouchSession
	lazyStmtGetMessageByUID
	lazyStmtUpdateMessageCard
	lazyStmtUpdateMessageNextSteps
	lazyStmtUpdateMessageStage
	lazyStmtFindTaskStageCard
	lazyStmtGetSyncFile
	lazyStmtUpsertSyncFile
	lazyStmtGetAttachment
	lazyStmtInsertCacheWindowObs
	lazyStmtInsertCacheWindowObsIgnore
	lazyStmtMarkMessageBotRead
	lazyStmtUpdateInFlightRunProgress
	lazyStmtInsertCompactionBlock
	lazyStmtEnqueueDelivery
	lazyStmtClaimPendingDeliveries
	lazyStmtAckDeliveries
	lazyStmtReleaseDeliveries
	lazyStmtListPendingDeliveries
	lazyStmtAppendBotTaskEvent
	lazyStmtBumpBotTaskDispatchSeq
	lazyStmtUpdateBotTaskLastReadSeq
	lazyStmtGetLatestBotTaskEventByType
	lazyStmtListBotTaskEvents
	lazyStmtListBotTaskEventsNonChunk
	lazyStmtGetMeta
	lazyStmtSetMeta
	lazyStmtUpsertVaultRecord
	lazyStmtExportMessagesSince
	lazyStmtExportRoutineRunsSinceAll
	lazyStmtExportRoutineRunsSinceTS
	lazyStmtExportRoutineRunsSinceTSID
	lazyStmtLatestRoutineRunCursor
	lazyStmtExportRoutineErrorAcksAll
	lazyStmtExportRoutineErrorAcksAfter
	lazyStmtMaxRoutineErrorAckAt
	lazyStmtExportSessionsSinceAll
	lazyStmtExportSessionsSinceTS
	lazyStmtExportSessionsSinceTSID
	lazyStmtLatestSessionSyncCursor
	lazyStmtCreateBotTask
	lazyStmtGetBotTask
	lazyStmtUpdateBotTask
	lazyStmtUpdateBotTaskFenced
	lazyStmtUpdateBotTaskWorktree
	lazyStmtUpdateBotTaskCheckpoint
	lazyStmtCreateWakeup
	lazyStmtGetWakeup
	lazyStmtUpdateWakeup
	lazyStmtTransitionWakeup
	lazyStmtGetRipple
	lazyStmtUpdateRipple
	lazyStmtIncrementRippleStats
	lazyStmtListRippleMembers
	lazyStmtGetRippleMemberByAlias
	lazyStmtInsertRipplePost
	lazyStmtTouchRippleUpdatedAt
	lazyStmtListRipplePostsAsc
	lazyStmtListRipplePostsDesc
	lazyStmtCountRipplePosts
	lazyStmtLatestRipplePost
	lazyStmtRecordRoutineRun
	lazyStmtGetRoutineRun
	lazyStmtLatestRoutineRun
	lazyStmtGetActiveSession
	lazyStmtGetSessionByRuntimeID
	lazyStmtGetSessionByBindingRuntimeID
	lazyStmtGetHarnessBinding
	lazyStmtGetBotHostAffinity
	lazyStmtLatestBotExecutionHost
	lazyStmtGetBotLatestStage
	lazyStmtDeleteBotLatestStage
	lazyStmtListBotSessionAttachments
	lazyStmtListBotAttachments
	lazyStmtUpdateAttachmentBlobHash
	lazyStmtDeleteAttachment
	lazyStmtCountStorageMediaRefs
	lazyStmtCountBlobHashRefs
	lazyStmtGetBotScopedToken
	lazyStmtUpsertBotScopedToken
	lazyStmtDeleteBotScopedToken
	lazyStmtGetMsgRowIDAndCreatedAt
	lazyStmtRecentContextMessagesBefore
	lazyStmtUpdateMessageRotation
	lazyStmtCountArchivedSessions
	lazyStmtInvalidateActiveSessionModelCtx
	lazyStmtMarkRecentRotationRecalled
	lazyStmtListPushDevices
	lazyStmtDeleteInFlightRunsByOwner
	lazyStmtIncrementInFlightRunRecovery
	lazyStmtGetInFlightRunRecoveryCount
	lazyStmtCreateRipple
	lazyStmtListRipplesAll
	lazyStmtListRipplesByBot
	lazyStmtListRipplesByStatus
	lazyStmtListRipplesByBotStatus
	lazyStmtMarkDeliveriesDead
	lazyStmtGetSessionByID
	lazyStmtUpsertHarnessBinding
	lazyStmtUpsertCacheWindowProfile
	lazyStmtListSyncFiles
	lazyStmtMaxMessageID
	lazyStmtExportMessagesSinceExclOrigin
	lazyStmtUpsertBotHostAffinity
	lazyStmtUpsertBotLatestStage
	lazyStmtUpsertAttachment
	lazyStmtGetAttachmentBySHA256
	lazyStmtRecentContextMessages
	lazyStmtUpsertInFlightRun
	lazyStmtDeleteInFlightRun
	lazyStmtUpsertTurnTelemetry
	lazyStmtUpdateMessageCardReturning
	lazyStmtUpdateMessageNextStepsReturning
	lazyStmtUpdateMessageStageReturning
	lazyStmtUpdateMessageTurnMetaReturning
	lazyStmtUpdateMessageMetaWithCacheReturning
	lazyStmtUpdateMessageMetaReturning
	lazyStmtGetBotReadState
	lazyStmtGetBotReadStateWrite
	lazyStmtUpsertBotReadState
	lazyStmtGetVisibleMessageCreatedAt
	lazyStmtLatestVisibleMessageUIDAndCreatedAt
	lazyStmtClaimWakeupDelivery
	lazyStmtMarkWakeupDeliverySucceeded
	lazyStmtContextRotationsAggAll
	lazyStmtContextRotationsAggBot
	lazyStmtContextRotationsRecentAll
	lazyStmtContextRotationsRecentBot
	lazyStmtContextRotationsNarrowAll
	lazyStmtContextRotationsNarrowBot
	lazyStmtTurnTelemetryStatsAll
	lazyStmtTurnTelemetryStatsBot
	lazyStmtCount
)

type lazyStmtSpec struct {
	query  string
	isRead bool
}

var lazyStmtSpecs = [lazyStmtCount]lazyStmtSpec{
	lazyStmtInsertMessage: {query: `
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, forwarded_from_json, model_fallback_json, notice_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, task_id, interrupted_reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtTouchSession: {query: `
		UPDATE sessions
		SET title = CASE WHEN title = '' THEN ? ELSE title END,
		    last_active_at = CASE WHEN last_active_at = '' OR ? > last_active_at THEN ? ELSE last_active_at END
		WHERE id = ?
	`, isRead: false},
	lazyStmtGetMessageByUID:        {query: `SELECT ` + messageSelectCols + ` FROM messages WHERE msg_uid = ? LIMIT 1`, isRead: true},
	lazyStmtUpdateMessageCard:      {query: `UPDATE messages SET card_json = ? WHERE msg_uid = ?`, isRead: false},
	lazyStmtUpdateMessageNextSteps: {query: `UPDATE messages SET next_steps_json = ? WHERE msg_uid = ?`, isRead: false},
	lazyStmtUpdateMessageStage:     {query: `UPDATE messages SET stage_json = ? WHERE msg_uid = ?`, isRead: false},
	lazyStmtFindTaskStageCard:      {query: `SELECT msg_uid, stage_json FROM messages WHERE bot_id = ? AND role = 'stage' AND stage_json LIKE ? ORDER BY created_at DESC, id DESC LIMIT 1`, isRead: true},
	lazyStmtGetSyncFile:            {query: `SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at FROM sync_files WHERE path = ?`, isRead: true},
	lazyStmtUpsertSyncFile: {query: `
		INSERT INTO sync_files(path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			sha256     = excluded.sha256,
			size       = excluded.size,
			mtime_unix = excluded.mtime_unix,
			deleted    = excluded.deleted,
			vc_json    = excluded.vc_json,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`, isRead: false},
	lazyStmtGetAttachment: {query: `SELECT ` + attachmentSelectCols + ` FROM attachments WHERE id = ?`, isRead: true},
	lazyStmtInsertCacheWindowObs: {query: `
		INSERT INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtInsertCacheWindowObsIgnore: {query: `
		INSERT OR IGNORE INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, rotate_decision, source_key, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtMarkMessageBotRead: {query: `UPDATE messages SET bot_read_at = ? WHERE msg_uid = ? AND bot_read_at = '' RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtUpdateInFlightRunProgress: {query: `
		UPDATE inflight_runs
		SET last_seq = CASE WHEN ? > last_seq THEN ? ELSE last_seq END,
		    runtime_session_id = CASE WHEN ? <> '' THEN ? ELSE runtime_session_id END,
		    partial_text = ?,
		    tools_json = ?,
		    updated_at = ?
		WHERE run_id = ?
	`, isRead: false},
	lazyStmtInsertCompactionBlock: {query: `
		INSERT INTO compaction_blocks (
			id, bot_id, session_id, tier, topic, summary,
			key_files_json, open_tasks_json, from_msg_id, to_msg_id,
			msg_count, token_before, token_after, child_block_ids_json,
			superseded_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtEnqueueDelivery: {query: `
		INSERT INTO agent_deliveries(
			target_kind, target_id, source, board_seq, payload_json,
			status, dispatch_seq, priority, mode, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtClaimPendingDeliveries: {query: `
		UPDATE agent_deliveries
		SET status = 'in_flight', dispatch_seq = ?, updated_at = ?
		WHERE id IN (
			SELECT id FROM agent_deliveries
			WHERE target_kind = ? AND target_id = ? AND status = 'pending'
			ORDER BY priority ASC, id ASC
			LIMIT ?
		)
		RETURNING ` + agentDeliverySelectCols, isRead: false},
	lazyStmtAckDeliveries: {query: `
		UPDATE agent_deliveries
		SET status = 'acked', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`, isRead: false},
	lazyStmtReleaseDeliveries: {query: `
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`, isRead: false},
	lazyStmtListPendingDeliveries: {query: `
		SELECT ` + agentDeliverySelectCols + `
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY priority ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtAppendBotTaskEvent: {query: `
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtBumpBotTaskDispatchSeq: {query: `
		UPDATE bot_tasks SET dispatch_seq = dispatch_seq + 1 WHERE id = ? RETURNING dispatch_seq
	`, isRead: false},
	lazyStmtUpdateBotTaskLastReadSeq: {query: `
		UPDATE bot_tasks SET last_read_seq = MAX(last_read_seq, ?) WHERE id = ?
	`, isRead: false},
	lazyStmtGetLatestBotTaskEventByType: {query: `
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ?
		ORDER BY seq DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtListBotTaskEvents: {query: `
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtListBotTaskEventsNonChunk: {query: `
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND seq > ? AND event_type != 'chunk'
		ORDER BY seq ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtGetMeta: {query: `SELECT value FROM meta WHERE key = ?`, isRead: true},
	lazyStmtSetMeta: {query: `
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, isRead: false},
	lazyStmtUpsertVaultRecord: {query: vaultUpsertSQL, isRead: false},
	lazyStmtExportMessagesSince: {query: `
		SELECT ` + syncMessageSelectCols + `
		FROM messages
		WHERE id > ?
		ORDER BY id ASC -- archcheck:allow
		LIMIT ?
	`, isRead: true},
	lazyStmtExportRoutineRunsSinceAll: {query: `
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtExportRoutineRunsSinceTS: {query: `
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE started_at > ?
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtExportRoutineRunsSinceTSID: {query: `
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE (started_at, id) > (?, ?)
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtLatestRoutineRunCursor: {query: `
		SELECT started_at, id
		FROM routine_runs
		ORDER BY started_at DESC, id DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtExportRoutineErrorAcksAll: {query: `
		SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
		FROM routine_error_acks
		ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtExportRoutineErrorAcksAfter: {query: `
		SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
		FROM routine_error_acks
		WHERE acked_at > ?
		ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtMaxRoutineErrorAckAt: {query: `
		SELECT COALESCE(MAX(acked_at), '') FROM routine_error_acks
	`, isRead: true},
	lazyStmtExportSessionsSinceAll: {query: `
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtExportSessionsSinceTS: {query: `
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		WHERE MAX(created_at, last_active_at, ended_at) > ?
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtExportSessionsSinceTSID: {query: `
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		WHERE MAX(created_at, last_active_at, ended_at) >= ?
		  AND (MAX(created_at, last_active_at, ended_at), id) > (?, ?)
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtLatestSessionSyncCursor: {query: `
		SELECT MAX(created_at, last_active_at, ended_at), id
		FROM sessions
		ORDER BY MAX(created_at, last_active_at, ended_at) DESC, id DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtCreateBotTask: {query: `
		INSERT INTO bot_tasks(` + botTaskSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtGetBotTask: {query: `SELECT ` + botTaskSelectCols + ` FROM bot_tasks WHERE id = ?`, isRead: true},
	lazyStmtUpdateBotTask: {query: `
		UPDATE bot_tasks
		SET ` + botTaskUpdateSetSQL + `
		WHERE id = ?
	`, isRead: false},
	lazyStmtUpdateBotTaskFenced: {query: `
		UPDATE bot_tasks
		SET ` + botTaskUpdateSetSQL + `
		WHERE id = ? AND dispatch_seq = ?
	`, isRead: false},
	lazyStmtUpdateBotTaskWorktree: {query: `
		UPDATE bot_tasks
		SET worktree_path = ?, worktree_branch = ?, base_ref = ?, checkpoint_ref = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtUpdateBotTaskCheckpoint: {query: `
		UPDATE bot_tasks
		SET checkpoint_ref = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtCreateWakeup: {query: `
		INSERT INTO deferred_wakeups (
			id, target_kind, target_id, wait_targets_json, wait_mode,
			fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
			hop, created_by_bot_id, created_by_task_id, created_at, updated_at, origin_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtGetWakeup: {query: `SELECT ` + deferredWakeupSelectCols + ` FROM deferred_wakeups WHERE id = ?`, isRead: true},
	lazyStmtUpdateWakeup: {query: `
		UPDATE deferred_wakeups
		SET wait_targets_json = ?, wait_mode = ?, fire_at = ?, timeout_at = ?,
		    prompt = ?, pass_summary = ?, status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtTransitionWakeup: {query: `
		UPDATE deferred_wakeups
		SET status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ? AND status = ?
	`, isRead: false},
	lazyStmtGetRipple: {query: `SELECT ` + rippleSelectCols + ` FROM ripples WHERE id = ?`, isRead: true},
	lazyStmtUpdateRipple: {query: `
		UPDATE ripples
		SET title = ?, goal = ?, status = ?, workdir = ?, device_id = ?, project_id = ?, workspace_id = ?,
		    repo_root = ?, base_ref = ?, target_branch = ?, target_worktree_path = ?, land_to_main = ?, setup_cmd = ?,
		    coordinator_read_seq = ?, max_turns = ?, total_turns = ?,
		    total_cost_usd = ?, stall_timeout_sec = ?, updated_at = ?, finished_at = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtIncrementRippleStats: {query: `
		UPDATE ripples
		SET total_turns = total_turns + ?,
		    total_cost_usd = ROUND(total_cost_usd + ?, 6),
		    updated_at = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtListRippleMembers: {query: `
		SELECT ` + botTaskSelectCols + `
		FROM bot_tasks
		WHERE ripple_id = ?
		ORDER BY created_at ASC, rowid ASC
	`, isRead: true},
	lazyStmtGetRippleMemberByAlias: {query: `
		SELECT ` + botTaskSelectCols + `
		FROM bot_tasks
		WHERE ripple_id = ? AND LOWER(alias) = LOWER(?)
		ORDER BY rowid DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtInsertRipplePost: {query: `
		INSERT INTO ripple_posts(
			ripple_id, bot_id, author_kind, author_id, author_alias,
			mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtTouchRippleUpdatedAt: {query: `UPDATE ripples SET updated_at = ? WHERE id = ?`, isRead: false},
	lazyStmtListRipplePostsAsc: {query: `
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
		FROM ripple_posts
		WHERE ripple_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`, isRead: true},
	lazyStmtListRipplePostsDesc: {query: `
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
		FROM ripple_posts
		WHERE ripple_id = ? AND seq > ?
		ORDER BY seq DESC
		LIMIT ?
	`, isRead: true},
	lazyStmtCountRipplePosts: {query: `SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ?`, isRead: true},
	lazyStmtLatestRipplePost: {query: `
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at, origin_host, post_uid
		FROM ripple_posts
		WHERE ripple_id = ?
		ORDER BY seq DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtRecordRoutineRun: {query: `
		INSERT INTO routine_runs(` + routineRunSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, isRead: false},
	lazyStmtGetRoutineRun: {query: `
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE id = ?
	`, isRead: true},
	lazyStmtLatestRoutineRun: {query: `
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE bot_id = ? AND routine_id = ?
		ORDER BY started_at DESC, rowid DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtGetActiveSession: {query: `
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY ` + activeSessionOrderSQL + `
		LIMIT 1
	`, isRead: true},
	lazyStmtGetSessionByRuntimeID: {query: `
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE runtime_session_id = ?
		ORDER BY ` + runtimeSessionOrderSQL + `
		LIMIT 1
	`, isRead: true},
	lazyStmtGetSessionByBindingRuntimeID: {query: `
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE id = (
			SELECT owner_id
			FROM harness_bindings
			WHERE owner_kind = ? AND runtime_session_id = ? AND runtime_session_id != ''
			ORDER BY updated_at DESC LIMIT 1
		)
		LIMIT 1
	`, isRead: true},
	lazyStmtGetHarnessBinding: {query: `
		SELECT ` + harnessBindingSelectCols + `
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`, isRead: true},
	lazyStmtGetBotHostAffinity: {query: `
		SELECT bot_id, host_id, last_run_at, source, updated_at
		FROM bot_host_affinity
		WHERE bot_id = ?
	`, isRead: true},
	lazyStmtGetBotLatestStage:    {query: `SELECT stage_json FROM bot_stage_latest WHERE bot_id = ? LIMIT 1`, isRead: true},
	lazyStmtDeleteBotLatestStage: {query: `DELETE FROM bot_stage_latest WHERE bot_id = ?`, isRead: false},
	lazyStmtListBotSessionAttachments: {query: `
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE bot_id = ? AND session_id = ? AND status = ?
		ORDER BY created_at DESC
		LIMIT ?
	`, isRead: true},
	lazyStmtListBotAttachments: {query: `
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE bot_id = ? AND status = ?
		ORDER BY created_at DESC
		LIMIT ?
	`, isRead: true},
	lazyStmtUpdateAttachmentBlobHash: {query: `
		UPDATE attachments
		SET blob_hash = ?,
			origin_peer = CASE WHEN ? != '' THEN ? ELSE origin_peer END,
			updated_at = ?
		WHERE id = ?
	`, isRead: false},
	lazyStmtDeleteAttachment: {query: `DELETE FROM attachments WHERE id = ?`, isRead: false},
	lazyStmtCountStorageMediaRefs: {query: `
		SELECT
			(SELECT COUNT(*) FROM attachments WHERE id = ? AND status != 'deleted')
			+
			(SELECT COUNT(*) FROM attachments WHERE status != 'deleted' AND id != ? AND instr(metadata_json, '"mediaFileId":"') > 0 AND metadata_json LIKE ?)
	`, isRead: true},
	lazyStmtCountBlobHashRefs: {query: `
		SELECT COUNT(*)
		FROM attachments
		WHERE status != ? AND blob_hash = ?
	`, isRead: true},
	lazyStmtGetBotScopedToken: {query: `
		SELECT bot_id, token, token_hash, created_at, updated_at
		FROM bot_scoped_tokens
		WHERE bot_id = ?
		LIMIT 1
	`, isRead: true},
	lazyStmtUpsertBotScopedToken: {query: `
		INSERT INTO bot_scoped_tokens(bot_id, token, token_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			token      = excluded.token,
			token_hash = excluded.token_hash,
			updated_at = excluded.updated_at
	`, isRead: false},
	lazyStmtDeleteBotScopedToken:    {query: `DELETE FROM bot_scoped_tokens WHERE bot_id = ?`, isRead: false},
	lazyStmtGetMsgRowIDAndCreatedAt: {query: `SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, isRead: true},
	lazyStmtRecentContextMessagesBefore: {query: `
		SELECT ` + messageSelectCols + `
		FROM messages
		WHERE bot_id = ?
		  AND role != 'internal'
		  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
		  AND sender NOT LIKE 'routine:%'
		  AND TRIM(text) != ''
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
		  )` + asyncCrossBotOwnedFilterSQL + `
		  AND (created_at, id) < (?, ?)
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, isRead: true},
	lazyStmtUpdateMessageRotation: {query: `UPDATE messages SET rotation_json = ? WHERE msg_uid = ? RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtCountArchivedSessions: {query: `SELECT COUNT(*) FROM sessions WHERE bot_id = ? AND status != 'active'`, isRead: true},
	lazyStmtInvalidateActiveSessionModelCtx: {query: `
		UPDATE sessions
		SET last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE bot_id = ? AND status = 'active'
	`, isRead: false},
	lazyStmtMarkRecentRotationRecalled: {query: `
		UPDATE context_rotations
		SET recalled_after = 1
		WHERE id = (
			SELECT id FROM context_rotations
			WHERE bot_id = ? AND new_session_id = ? AND recalled_after = 0
			ORDER BY created_at DESC
			LIMIT 1
		)
	`, isRead: false},
	lazyStmtListPushDevices:           {query: `SELECT ` + pushDeviceSelectCols + ` FROM push_devices ORDER BY updated_at DESC`, isRead: true},
	lazyStmtDeleteInFlightRunsByOwner: {query: `DELETE FROM inflight_runs WHERE owner_kind = ? AND owner_id = ?`, isRead: false},
	lazyStmtIncrementInFlightRunRecovery: {query: `
		UPDATE inflight_runs
		SET recovery_count = recovery_count + 1,
		    runner_detached = 0,
		    last_seq = 0,
		    updated_at = ?
		WHERE run_id = ?
		RETURNING recovery_count
	`, isRead: false},
	lazyStmtGetInFlightRunRecoveryCount: {query: `SELECT recovery_count FROM inflight_runs WHERE run_id = ?`, isRead: false},
	lazyStmtCreateRipple:                {query: `INSERT INTO ripples(` + rippleSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, isRead: false},
	lazyStmtListRipplesAll:              {query: `SELECT ` + rippleSelectCols + ` FROM ripples ORDER BY created_at DESC, rowid DESC LIMIT ?`, isRead: true},
	lazyStmtListRipplesByBot:            {query: `SELECT ` + rippleSelectCols + ` FROM ripples WHERE bot_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, isRead: true},
	lazyStmtListRipplesByStatus:         {query: `SELECT ` + rippleSelectCols + ` FROM ripples WHERE status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, isRead: true},
	lazyStmtListRipplesByBotStatus:      {query: `SELECT ` + rippleSelectCols + ` FROM ripples WHERE bot_id = ? AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, isRead: true},
	lazyStmtMarkDeliveriesDead: {query: `
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status IN ('pending', 'in_flight')
	`, isRead: false},
	lazyStmtLatestBotExecutionHost: {query: `
		SELECT origin_host, created_at
		FROM messages
		WHERE bot_id = ?
		  AND origin_host != ''
		  AND role IN ('assistant', 'internal')
		  AND sender NOT LIKE 'routine:%'
		  AND sender NOT LIKE 'task:%'
		  AND (input_tokens > 0 OR output_tokens > 0 OR cache_read_tokens > 0 OR cache_write_tokens > 0 OR context_tokens > 0 OR duration_ms > 0)
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtGetSessionByID: {query: `
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE id = ?
		LIMIT 1
	`, isRead: true},
	lazyStmtUpsertHarnessBinding:     {query: harnessBindingUpsertSQL},
	lazyStmtUpsertCacheWindowProfile: {query: cacheWindowProfileUpsertSQL},
	lazyStmtListSyncFiles: {query: `
		SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
		FROM sync_files
		ORDER BY path ASC
	`, isRead: true},
	lazyStmtMaxMessageID: {query: `SELECT COALESCE(MAX(id), 0) FROM messages`, isRead: true},
	lazyStmtExportMessagesSinceExclOrigin: {query: `
		SELECT ` + syncMessageSelectCols + `
		FROM messages
		WHERE id > ? AND id <= ? AND LOWER(TRIM(origin_host)) != LOWER(?)
		ORDER BY id ASC -- archcheck:allow
		LIMIT ?
	`, isRead: true},
	lazyStmtUpsertBotHostAffinity: {query: `
		INSERT INTO bot_host_affinity(bot_id, host_id, last_run_at, source, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			host_id     = excluded.host_id,
			last_run_at = excluded.last_run_at,
			source      = excluded.source,
			updated_at  = excluded.updated_at
		WHERE excluded.updated_at >= bot_host_affinity.updated_at
	`},
	lazyStmtUpsertBotLatestStage: {query: `
		INSERT INTO bot_stage_latest(bot_id, stage_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET stage_json = excluded.stage_json, updated_at = excluded.updated_at
	`},
	lazyStmtUpsertAttachment: {query: `
		INSERT INTO attachments (
			id, bot_id, session_id, message_uid, blob_hash, sha256,
			filename, kind, mime_type, size, status, origin_host, origin_peer,
			metadata_json, created_at, updated_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			session_id = CASE WHEN excluded.session_id != '' THEN excluded.session_id ELSE attachments.session_id END,
			message_uid = CASE WHEN excluded.message_uid != '' THEN excluded.message_uid ELSE attachments.message_uid END,
			blob_hash = CASE WHEN excluded.blob_hash != '' THEN excluded.blob_hash ELSE attachments.blob_hash END,
			sha256 = CASE WHEN excluded.sha256 != '' THEN excluded.sha256 ELSE attachments.sha256 END,
			filename = excluded.filename,
			kind = excluded.kind,
			mime_type = excluded.mime_type,
			size = excluded.size,
			status = excluded.status,
			origin_host = CASE WHEN excluded.origin_host != '' THEN excluded.origin_host ELSE attachments.origin_host END,
			origin_peer = CASE WHEN excluded.origin_peer != '' THEN excluded.origin_peer ELSE attachments.origin_peer END,
			metadata_json = excluded.metadata_json,
			updated_at = excluded.updated_at,
			expires_at = excluded.expires_at
	`},
	lazyStmtGetAttachmentBySHA256: {query: `
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE sha256 = ? AND status != ?
		ORDER BY created_at DESC
		LIMIT 1
	`, isRead: true},
	lazyStmtRecentContextMessages: {query: `
		SELECT ` + messageSelectCols + `
		FROM messages
		WHERE bot_id = ?
		  AND role != 'internal'
		  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
		  AND sender NOT LIKE 'routine:%'
		  AND TRIM(text) != ''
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
		  )` + asyncCrossBotOwnedFilterSQL + `
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, isRead: true},
	lazyStmtUpsertInFlightRun: {query: `
		INSERT INTO inflight_runs (
			run_id, owner_kind, owner_id, bot_id, session_id, runtime_session_id,
			harness, model, turn_num, dispatch_seq, user_msg_id, prompt, display_text,
			source, from_bot_id, hop, attachments_json, stage_json, meta_json,
			runner_detached, last_seq, partial_text, tools_json, recovery_count,
			status, error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			owner_kind = excluded.owner_kind,
			owner_id = excluded.owner_id,
			bot_id = excluded.bot_id,
			session_id = excluded.session_id,
			runtime_session_id = excluded.runtime_session_id,
			harness = excluded.harness,
			model = excluded.model,
			turn_num = excluded.turn_num,
			dispatch_seq = excluded.dispatch_seq,
			user_msg_id = excluded.user_msg_id,
			prompt = excluded.prompt,
			display_text = excluded.display_text,
			source = excluded.source,
			from_bot_id = excluded.from_bot_id,
			hop = excluded.hop,
			attachments_json = excluded.attachments_json,
			stage_json = excluded.stage_json,
			meta_json = excluded.meta_json,
			runner_detached = excluded.runner_detached,
			last_seq = excluded.last_seq,
			partial_text = excluded.partial_text,
			tools_json = excluded.tools_json,
			recovery_count = excluded.recovery_count,
			status = excluded.status,
			error = excluded.error,
			updated_at = excluded.updated_at
	`},
	lazyStmtDeleteInFlightRun:   {query: `DELETE FROM inflight_runs WHERE run_id = ?`},
	lazyStmtUpsertTurnTelemetry:             {query: upsertTurnTelemetrySQL},
	lazyStmtUpdateMessageCardReturning:      {query: `UPDATE messages SET card_json = ? WHERE msg_uid = ? RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtUpdateMessageNextStepsReturning: {query: `UPDATE messages SET next_steps_json = ? WHERE msg_uid = ? RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtUpdateMessageStageReturning:     {query: `UPDATE messages SET stage_json = ? WHERE msg_uid = ? RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtUpdateMessageTurnMetaReturning:  {query: updateMessageTurnMetaReturningSQL, isRead: false},
	lazyStmtUpdateMessageMetaWithCacheReturning: {query: `
		UPDATE messages
		SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?,
		    cache_read_tokens = ?, cache_write_tokens = ?
		WHERE msg_uid = ?
		RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtUpdateMessageMetaReturning: {query: `
		UPDATE messages
		SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?
		WHERE msg_uid = ?
		RETURNING ` + messageSelectCols, isRead: false},
	lazyStmtGetBotReadState:      {query: getBotReadStateSQL, isRead: true},
	lazyStmtGetBotReadStateWrite: {query: getBotReadStateSQL, isRead: false},
	lazyStmtUpsertBotReadState:   {query: upsertBotReadStateSQL, isRead: false},
	lazyStmtGetVisibleMessageCreatedAt: {query: `
		SELECT created_at FROM messages
		WHERE bot_id = ? AND msg_uid = ? AND role != 'internal'
		LIMIT 1
	`, isRead: false},
	lazyStmtLatestVisibleMessageUIDAndCreatedAt: {query: `
		SELECT msg_uid, created_at
		FROM messages
		WHERE bot_id = ? AND role != 'internal'
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, isRead: false},
	lazyStmtClaimWakeupDelivery: {query: `
		UPDATE deferred_wakeups
		SET status = ?,
		    attempt_count = attempt_count + 1,
		    lease_until = ?,
		    trigger_reason = CASE WHEN ? != '' THEN ? ELSE trigger_reason END,
		    updated_at = ?
		WHERE id = ?
		  AND status = ?
		  AND (next_retry_at = '' OR next_retry_at <= ?)
		RETURNING ` + deferredWakeupSelectCols, isRead: false},
	lazyStmtMarkWakeupDeliverySucceeded: {query: `
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    next_retry_at = '',
		    last_error = '',
		    trigger_reason = CASE WHEN ? != '' THEN ? ELSE trigger_reason END,
		    updated_at = ?
		WHERE id = ? AND status = ?
	`, isRead: false},
	lazyStmtContextRotationsAggAll:    {query: contextRotationsAggAllSQL, isRead: true},
	lazyStmtContextRotationsAggBot:    {query: contextRotationsAggBotSQL, isRead: true},
	lazyStmtContextRotationsRecentAll: {query: contextRotationsRecentAllSQL, isRead: true},
	lazyStmtContextRotationsRecentBot: {query: contextRotationsRecentBotSQL, isRead: true},
	lazyStmtContextRotationsNarrowAll: {query: contextRotationsNarrowAllSQL, isRead: true},
	lazyStmtContextRotationsNarrowBot: {query: contextRotationsNarrowBotSQL, isRead: true},
	lazyStmtTurnTelemetryStatsAll:     {query: turnTelemetryStatsAllSQL, isRead: true},
	lazyStmtTurnTelemetryStatsBot:     {query: turnTelemetryStatsBotSQL, isRead: true},
}

// getCachedLazyStmt returns an already-prepared statement without acquiring
// a new connection from s.db. Use inside open transactions (where calling
// s.db.Prepare can deadlock under MaxOpenConns(1)).
func (s *Store) getCachedLazyStmt(slot lazyStmtSlot) *sql.Stmt {
	if s == nil {
		return nil
	}
	return s.lazyStmts[slot].Load()
}

func (s *Store) getLazyStmt(slot lazyStmtSlot) *sql.Stmt {
	if s == nil {
		return nil
	}
	if st := s.lazyStmts[slot].Load(); st != nil {
		return st
	}
	// Enforce strict closeMu -> stmtMu lock order (matching Store.Close) so
	// concurrent lazy preparation and Close() cannot AB-BA deadlock or close
	// the underlying DB mid-Prepare.
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	if s.closed {
		return nil
	}
	s.stmtMu.Lock()
	defer s.stmtMu.Unlock()
	if st := s.lazyStmts[slot].Load(); st != nil {
		return st
	}
	spec := lazyStmtSpecs[slot]
	target := s.db
	if spec.isRead {
		target = s.reader()
	}
	if target == nil {
		return nil
	}
	st, err := target.Prepare(spec.query)
	if err != nil {
		return nil
	}
	s.lazyStmts[slot].Store(st)
	s.openedLazyStmts = append(s.openedLazyStmts, st)
	return st
}
