package state

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

type SessionRecord struct {
	ID                      string  `json:"id,omitempty"`
	BotID                   string  `json:"botId,omitempty"`
	SessionID               string  `json:"sessionId"`
	RuntimeSessionID        string  `json:"runtimeSessionId,omitempty"`
	Harness                 string  `json:"harness,omitempty"`
	Provider                string  `json:"provider,omitempty"`
	Model                   string  `json:"model,omitempty"`
	Status                  string  `json:"status,omitempty"`
	Title                   string  `json:"title,omitempty"`
	LastError               string  `json:"lastError,omitempty"`
	HandoffNote             string  `json:"handoffNote,omitempty"`
	CreatedAt               string  `json:"createdAt"`
	LastActiveAt            string  `json:"lastActiveAt"`
	EndedAt                 string  `json:"endedAt,omitempty"`
	TurnCount               int     `json:"turnCount"`
	TotalCostUSD            float64 `json:"totalCostUsd"`
	LastInputTokens         int     `json:"lastInputTokens,omitempty"`
	LastCacheReadTokens     int     `json:"lastCacheReadTokens,omitempty"`
	LastCacheWriteTokens    int     `json:"lastCacheWriteTokens,omitempty"`
	LastContextTokens       int     `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int     `json:"lastContextWindowTokens,omitempty"`
	ContextWindowTokens     int     `json:"contextWindowTokens,omitempty"`
	LastCacheTouchAt        string  `json:"lastCacheTouchAt,omitempty"`
	LastCacheTTLSec         int     `json:"lastCacheTtlSec,omitempty"`
	OwnerHost               string  `json:"ownerHost,omitempty"`
	EffectiveTTLSec         int     `json:"effectiveTtlSec,omitempty"`
	EffectiveTTLSource      string  `json:"effectiveTtlSource,omitempty"`
}
type SearchSnippet struct {
	MessageID string `json:"messageId"`
	Turn      int    `json:"turn"`
	Role      string `json:"role"`
	Excerpt   string `json:"excerpt"`
	CreatedAt string `json:"createdAt"`
}
type SessionSummary struct {
	SessionID               string          `json:"sessionId"`
	RuntimeSessionID        string          `json:"runtimeSessionId,omitempty"`
	BotID                   string          `json:"botId"`
	BotName                 string          `json:"botName,omitempty"`
	Busy                    bool            `json:"busy"`
	Harness                 string          `json:"harness,omitempty"`
	Provider                string          `json:"provider,omitempty"`
	Model                   string          `json:"model,omitempty"`
	Status                  string          `json:"status"`
	Title                   string          `json:"title,omitempty"`
	LastMessagePreview      string          `json:"lastMessagePreview,omitempty"`
	LastError               string          `json:"lastError,omitempty"`
	HandoffNote             string          `json:"handoffNote,omitempty"`
	TurnCount               int             `json:"turnCount"`
	TotalCostUSD            float64         `json:"totalCostUsd"`
	LastInputTokens         int             `json:"lastInputTokens,omitempty"`
	LastCacheReadTokens     int             `json:"lastCacheReadTokens,omitempty"`
	LastCacheWriteTokens    int             `json:"lastCacheWriteTokens,omitempty"`
	LastContextTokens       int             `json:"lastContextTokens,omitempty"`
	LastContextWindowTokens int             `json:"lastContextWindowTokens,omitempty"`
	LastCacheTouchAt        string          `json:"lastCacheTouchAt,omitempty"`
	CreatedAt               string          `json:"createdAt"`
	LastActiveAt            string          `json:"lastActiveAt"`
	EndedAt                 string          `json:"endedAt,omitempty"`
	Snippets                []SearchSnippet `json:"snippets,omitempty"`
}
type SessionListOptions struct {
	BotID          string
	ExcludedBotIDs []string
	Query          string
	Limit          int
	IncludeActive  bool
	ActiveOnly     bool
}
type RecallOptions struct {
	SessionID, BotID    string
	Tail, Offset, Limit int
	Query               string
	MaxChars            int
	MessageID           string
	SkipRecallTrack     bool `json:"-"`
}
type RecallResult struct {
	Session    SessionSummary `json:"session"`
	TotalCount int            `json:"totalCount"`
	Returned   int            `json:"returned"`
	Offset     int            `json:"offset"`
	HasMore    bool           `json:"hasMore"`
	Messages   []ChatMessage  `json:"messages"`
}
type TurnRecordUpdate struct {
	RuntimeSessionID, Harness, Provider, Model, PromptTitle                            string
	CostUSD                                                                            float64
	InputTokens, CacheReadTokens, CacheWriteTokens, ContextTokens, ContextWindowTokens int
	ContextUnknown, ClearContextTokens, ClearContextWindow, ClearCacheTouchAt          bool
	CacheTTLSec                                                                        int
	ClearCacheTTLSec                                                                   bool
	TouchAt                                                                            string
	IncrementTurn                                                                      bool
}
type RoutineRun struct {
	ID           string  `json:"id"`
	BotID        string  `json:"botId"`
	RoutineID    string  `json:"routineId"`
	RoutineName  string  `json:"routineName,omitempty"`
	Trigger      string  `json:"trigger"`
	Status       string  `json:"status"`
	Delivery     string  `json:"delivery"`
	Harness      string  `json:"harness,omitempty"`
	Model        string  `json:"model,omitempty"`
	Output       string  `json:"output,omitempty"`
	Error        string  `json:"error,omitempty"`
	DurationMs   int64   `json:"durationMs,omitempty"`
	CostUSD      float64 `json:"costUsd,omitempty"`
	InputTokens  int     `json:"inputTokens,omitempty"`
	OutputTokens int     `json:"outputTokens,omitempty"`
	StartedAt    string  `json:"startedAt"`
	FinishedAt   string  `json:"finishedAt"`
	InjectedAt   string  `json:"injectedAt,omitempty"`
	SlotKey      string  `json:"slotKey,omitempty"`
}
type Store struct {
	db, readDB                                    *sql.DB
	dbPath, legacySessionsPath, legacyMessagesDir string
	seq                                           atomic.Uint64
	closeMu                                       sync.Mutex
	closed                                        bool
	hostIDMu                                      sync.Mutex
	hostID, msgVerEpoch                           string
	hostIDCache                                   atomic.Value
	msgVerMu                                      sync.RWMutex
	msgVers                                       map[string]*atomic.Uint64
	msgGlobalVer                                  atomic.Uint64
	msgRewriteVers                                map[string]*atomic.Uint64
	msgGlobalRewriteVer                           atomic.Uint64
	msgCacheMu                                    sync.RWMutex
	msgListCache                                  map[msgListCacheKey]msgListCacheEntry
	lastPreviewCache                              map[string]lastPreviewCacheEntry
	taskVer                                       atomic.Uint64
	taskCacheMu                                   sync.RWMutex
	taskListCache                                 map[taskListCacheKey]taskListCacheEntry
	deliveryVer                                   atomic.Uint64
	delivCacheMu                                  sync.RWMutex
	taskDelivCnt                                  int64
	taskDelivVer                                  uint64
	wakeupIdx                                     wakeupPendingIndex
	stmtCreateWakeup                              *sql.Stmt
	stmtGetWakeup                                 *sql.Stmt
	stmtUpdateWakeup                              *sql.Stmt
	stmtTransitionWakeup                          *sql.Stmt
	stmtInsertMessage, stmtTouchSession           *sql.Stmt
	stmtGetMessageByUID                           *sql.Stmt
	stmtUpdateMessageCard                         *sql.Stmt
	stmtUpdateMessageNextSteps                    *sql.Stmt
	stmtUpdateMessageStage                        *sql.Stmt
	stmtFindTaskStageCard                         *sql.Stmt
	stmtGetSyncFile                               *sql.Stmt
	stmtUpsertSyncFile                            *sql.Stmt
	stmtGetAttachment                             *sql.Stmt
	stmtInsertCacheWindowObs                      *sql.Stmt
	stmtMarkMessageBotRead                        *sql.Stmt
	stmtUpdateInFlightRunProgress                 *sql.Stmt
	stmtEnqueueDelivery                           *sql.Stmt
	stmtClaimPendingDeliveries                    *sql.Stmt
	stmtAckDeliveries                             *sql.Stmt
	stmtReleaseDeliveries                         *sql.Stmt
	stmtListPendingDeliveries                     *sql.Stmt
	stmtAppendBotTaskEvent                        *sql.Stmt
	stmtBumpBotTaskDispatchSeq                    *sql.Stmt
	stmtUpdateBotTaskLastReadSeq                  *sql.Stmt
	stmtGetLatestBotTaskEventByType               *sql.Stmt
	stmtListBotTaskEvents                         *sql.Stmt
	stmtListBotTaskEventsNonChunk                 *sql.Stmt
	stmtGetMeta                                   *sql.Stmt
	stmtSetMeta                                   *sql.Stmt
	stmtUpsertVaultRecord                         *sql.Stmt
	stmtExportMessagesSince                       *sql.Stmt
	stmtExportRoutineRunsSinceAll                 *sql.Stmt
	stmtExportRoutineRunsSinceTS                  *sql.Stmt
	stmtExportRoutineRunsSinceTSID                *sql.Stmt
	stmtExportRoutineErrorAcksAll                 *sql.Stmt
	stmtExportRoutineErrorAcksAfter               *sql.Stmt
	stmtExportSessionsSinceAll                    *sql.Stmt
	stmtExportSessionsSinceTS                     *sql.Stmt
	stmtExportSessionsSinceTSID                   *sql.Stmt
	stmtCreateBotTask                             *sql.Stmt
	stmtGetBotTask                                *sql.Stmt
	stmtUpdateBotTask                             *sql.Stmt
	stmtUpdateBotTaskFenced                       *sql.Stmt
	stmtUpdateBotTaskWorktree                     *sql.Stmt
	stmtUpdateBotTaskCheckpoint                   *sql.Stmt
	stmtGetRipple                                 *sql.Stmt
	stmtUpdateRipple                              *sql.Stmt
	stmtIncrementRippleStats                      *sql.Stmt
	stmtListRippleMembers                         *sql.Stmt
	stmtGetRippleMemberByAlias                    *sql.Stmt
	stmtInsertRipplePost                          *sql.Stmt
	stmtTouchRippleUpdatedAt                      *sql.Stmt
	stmtListRipplePostsAsc                        *sql.Stmt
	stmtListRipplePostsDesc                       *sql.Stmt
	stmtCountRipplePosts                          *sql.Stmt
	stmtLatestRipplePost                          *sql.Stmt
	stmtRecordRoutineRun                          *sql.Stmt
	stmtGetRoutineRun                             *sql.Stmt
	stmtLatestRoutineRun                          *sql.Stmt
	stmtGetActiveSession                          *sql.Stmt
	stmtGetSessionByID                            *sql.Stmt
	stmtGetSessionByRuntimeID                     *sql.Stmt
	stmtGetSessionByBindingRuntimeID              *sql.Stmt
	stmtGetHarnessBinding                         *sql.Stmt
	stmtUpsertHarnessBinding                      *sql.Stmt
	stmtUpsertCacheWindowProfile                  *sql.Stmt
	stmtListSyncFiles                             *sql.Stmt
	stmtMaxMessageID                              *sql.Stmt
	stmtExportMessagesSinceExclOrigin             *sql.Stmt
	stmtGetBotHostAffinity                        *sql.Stmt
	stmtUpsertBotHostAffinity                     *sql.Stmt
	stmtGetBotLatestStage                         *sql.Stmt
	stmtUpsertBotLatestStage                      *sql.Stmt
	stmtDeleteBotLatestStage                      *sql.Stmt
	stmtUpsertAttachment                          *sql.Stmt
	stmtGetAttachmentBySHA256                     *sql.Stmt
	stmtListBotAttachments                        *sql.Stmt
	stmtListBotSessionAttachments                 *sql.Stmt
	stmtUpdateAttachmentBlobHash                  *sql.Stmt
	stmtDeleteAttachment                          *sql.Stmt
	stmtCountStorageMediaRefs                     *sql.Stmt
	stmtCountBlobHashRefs                         *sql.Stmt
	stmtGetBotScopedToken                         *sql.Stmt
	stmtUpsertBotScopedToken                      *sql.Stmt
	stmtDeleteBotScopedToken                      *sql.Stmt
	stmtGetMsgRowIDAndCreatedAt                   *sql.Stmt
	stmtRecentContextMessages                     *sql.Stmt
	stmtRecentContextMessagesBefore               *sql.Stmt
	stmtUpdateMessageRotation                     *sql.Stmt
	stmtCountArchivedSessions                     *sql.Stmt
	stmtInvalidateActiveSessionModelCtx           *sql.Stmt
	stmtMarkRecentRotationRecalled                *sql.Stmt
	stmtListPushDevices                           *sql.Stmt
	stmtUpsertInFlightRun                         *sql.Stmt
	stmtDeleteInFlightRun                         *sql.Stmt
	stmtDeleteInFlightRunsByOwner                 *sql.Stmt
	stmtIncrementInFlightRunRecovery              *sql.Stmt
	stmtGetInFlightRunRecoveryCount               *sql.Stmt
	stmtCreateRipple                              *sql.Stmt
	stmtMarkDeliveriesDead                        *sql.Stmt
	stmtImportSessionSelect                       *sql.Stmt
	stmtImportSessionInsert                       *sql.Stmt
	stmtImportSessionUpdate                       *sql.Stmt
	stmtImportMessageUpsert                       *sql.Stmt
	stmtImportRoutineRunCheckSlot                 *sql.Stmt
	stmtImportRoutineRunInsert                    *sql.Stmt
	stmtImportRoutineErrorAckUpsert               *sql.Stmt
	stageCardMu                                   sync.RWMutex
	stageCardCache                                map[stageCardCacheKey]stageCardCacheEntry
	interactiveMsgMu                              sync.RWMutex
	interactiveMsgCache                           map[string]ChatMessage
	stmtInsertCompactionBlock                     *sql.Stmt
	compactionCache                               compactionBlockCache
	histIdxMu                                     sync.RWMutex
	histIdx                                       *historySearchIndex
	histIdxOverflow                               bool
	histIdxGen                                    uint64
	portableMetaMu                                sync.Mutex
	meshCleanupMu                                 sync.Mutex
	pushDevicesDirty                              atomic.Bool
	clusterManifestDirty                          atomic.Bool
	routineRunsNoLegacyTS                         atomic.Bool
	sessionsNoLegacyTS                            atomic.Bool
	metaCache                                     versionedCache[string, string]
	syncFilesWriteMu                              sync.Mutex
	syncConflictsWriteMu                          sync.Mutex
	syncFilesCache                                versionedCache[struct{}, syncFilesSnapshot]
	portableMetaCache                             versionedCache[struct{}, portableMetaSnapshot]
	activeSessionCache                            versionedCache[string, optVal[SessionRecord]]
	archivedCountMu                               sync.RWMutex
	archivedCountCache                            map[string]versionedCacheEntry[int]
	bindingCache                                  versionedCache[harnessBindingCacheKey, optVal[HarnessBinding]]
	bindingListCache                              versionedCache[harnessBindingListKey, []HarnessBinding]
	pushListCache                                 versionedCache[struct{}, pushDevicesSnapshot]
	taskByIDCache                                 versionedCache[string, optVal[BotTask]]
	rippleMembersCache                            versionedCache[string, []BotTask]
	routineErrCache                               versionedCache[string, int]
	latestStageCache                              versionedCache[string, *StageRef]
	hostAffinityCache                             versionedCache[string, optVal[BotHostAffinity]]
	scopedTokenCache                              versionedCache[string, optVal[BotScopedTokenRecord]]
	cacheWindowProfilesCache                      versionedCache[struct{}, cacheWindowProfilesSnapshot]
	cacheWindowObsMu                              sync.Mutex
	cacheWindowObsCounts                          map[string]int
	vaultRecordsCache                             versionedCache[struct{}, vaultRecordsSnapshot]
	pendingDelivCountCache                        versionedCache[pendingDelivCacheKey, int]
	rippleByIDCache                               versionedCache[string, optVal[Ripple]]
	ripplePostCountCache                          versionedCache[string, int]
	rippleLatestPostCache                         versionedCache[string, *RipplePost]
	latestRoutineRunCache                         versionedCache[routinePairKey, optVal[RoutineRun]]
	routineSlotDoneCache                          versionedCache[string, bool]
	routineWatchCache                             versionedCache[routinePairKey, optVal[RoutineWatchState]]
	routineAckMapCache                            versionedCache[string, map[string]RoutineErrorAck]
	attachmentByIDCache                           versionedCache[string, optVal[AttachmentRecord]]
	syncConflictsCache                            versionedCache[bool, []SyncConflict]
	trashedBotsCache                              versionedCache[struct{}, []TrashedBotRecord]
	vaultAuditWrites                              atomic.Uint64
	vaultRecVer                                   atomic.Uint64
}

type stageCardCacheKey struct {
	botID  string
	taskID string
}

type stageCardCacheEntry struct {
	missing bool
	msg     ChatMessage
}

func NewStore(filePath string) (*Store, error) {
	dbPath := filePath
	var legacySessions, legacyMsgs string
	if strings.HasSuffix(strings.ToLower(filePath), ".json") {
		dir := filepath.Dir(filePath)
		dbPath, legacySessions, legacyMsgs = filepath.Join(dir, "hub.db"), filePath, filepath.Join(dir, "messages")
	} else if filePath == "" {
		dbPath = ":memory:"
	}
	db, fromTemplate, err := openSQLiteForStore(dbPath)
	if err != nil {
		return nil, err
	}
	if !fromTemplate {
		if err := ensureCompactionBlocksSchema(db); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("init compaction_blocks schema: %w", err)
		}
	}
	s := &Store{db: db, dbPath: dbPath, legacySessionsPath: legacySessions, legacyMessagesDir: legacyMsgs, msgVerEpoch: randomIDSuffix(6), msgVers: make(map[string]*atomic.Uint64), msgRewriteVers: make(map[string]*atomic.Uint64)}
	s.pushDevicesDirty.Store(true)
	s.clusterManifestDirty.Store(true)
	if err := s.migrateLegacyIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate legacy state: %w", err)
	}
	if dbPath != ":memory:" {
		readDB, err := openSQLiteReadOnly(dbPath)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		s.readDB = readDB
	}
	s.stmtInsertMessage, _ = db.Prepare(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtTouchSession, _ = db.Prepare(`
		UPDATE sessions
		SET title = CASE WHEN title = '' THEN ? ELSE title END,
		    last_active_at = CASE WHEN last_active_at = '' OR ? > last_active_at THEN ? ELSE last_active_at END
		WHERE id = ?
	`)
	s.stmtGetMessageByUID, _ = s.reader().Prepare(`SELECT ` + messageSelectCols + ` FROM messages WHERE msg_uid = ? LIMIT 1`)
	s.stmtUpdateMessageCard, _ = db.Prepare(`UPDATE messages SET card_json = ? WHERE msg_uid = ?`)
	s.stmtUpdateMessageNextSteps, _ = db.Prepare(`UPDATE messages SET next_steps_json = ? WHERE msg_uid = ?`)
	s.stmtUpdateMessageStage, _ = db.Prepare(`UPDATE messages SET stage_json = ? WHERE msg_uid = ?`)
	s.stmtFindTaskStageCard, _ = s.reader().Prepare(`SELECT msg_uid, stage_json FROM messages WHERE bot_id = ? AND role = 'stage' AND stage_json LIKE ? ORDER BY created_at DESC, id DESC LIMIT 1`)
	s.stmtGetSyncFile, _ = s.reader().Prepare(`SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at FROM sync_files WHERE path = ?`)
	s.stmtUpsertSyncFile, _ = db.Prepare(`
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
	`)
	s.stmtGetAttachment, _ = s.reader().Prepare(`SELECT ` + attachmentSelectCols + ` FROM attachments WHERE id = ?`)
	s.stmtInsertCacheWindowObs, _ = db.Prepare(`
		INSERT INTO cache_window_observations(
			profile_key, bot_id, session_id, harness, provider, model, source,
			idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtMarkMessageBotRead, _ = db.Prepare(`UPDATE messages SET bot_read_at = ? WHERE msg_uid = ? AND bot_read_at = ''`)
	s.stmtUpdateInFlightRunProgress, _ = db.Prepare(`
		UPDATE inflight_runs
		SET last_seq = CASE WHEN ? > last_seq THEN ? ELSE last_seq END,
		    runtime_session_id = CASE WHEN ? <> '' THEN ? ELSE runtime_session_id END,
		    partial_text = ?,
		    tools_json = ?,
		    updated_at = ?
		WHERE run_id = ?
	`)
	s.stmtInsertCompactionBlock, _ = db.Prepare(`
		INSERT INTO compaction_blocks (
			id, bot_id, session_id, tier, topic, summary,
			key_files_json, open_tasks_json, from_msg_id, to_msg_id,
			msg_count, token_before, token_after, child_block_ids_json,
			superseded_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtEnqueueDelivery, _ = db.Prepare(`
		INSERT INTO agent_deliveries(
			target_kind, target_id, source, board_seq, payload_json,
			status, dispatch_seq, priority, mode, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtClaimPendingDeliveries, _ = db.Prepare(`
		UPDATE agent_deliveries
		SET status = 'in_flight', dispatch_seq = ?, updated_at = ?
		WHERE id IN (
			SELECT id FROM agent_deliveries
			WHERE target_kind = ? AND target_id = ? AND status = 'pending'
			ORDER BY priority ASC, id ASC
			LIMIT ?
		)
		RETURNING ` + agentDeliverySelectCols)
	s.stmtAckDeliveries, _ = db.Prepare(`
		UPDATE agent_deliveries
		SET status = 'acked', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`)
	s.stmtReleaseDeliveries, _ = db.Prepare(`
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`)
	s.stmtListPendingDeliveries, _ = s.reader().Prepare(`
		SELECT ` + agentDeliverySelectCols + `
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY priority ASC, id ASC
		LIMIT ?
	`)
	s.stmtAppendBotTaskEvent, _ = db.Prepare(`
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`)
	s.stmtBumpBotTaskDispatchSeq, _ = db.Prepare(`
		UPDATE bot_tasks SET dispatch_seq = dispatch_seq + 1 WHERE id = ? RETURNING dispatch_seq
	`)
	s.stmtUpdateBotTaskLastReadSeq, _ = db.Prepare(`
		UPDATE bot_tasks SET last_read_seq = MAX(last_read_seq, ?) WHERE id = ?
	`)
	s.stmtGetLatestBotTaskEventByType, _ = s.reader().Prepare(`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND event_type = ?
		ORDER BY seq DESC
		LIMIT 1
	`)
	s.stmtListBotTaskEvents, _ = s.reader().Prepare(`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`)
	s.stmtListBotTaskEventsNonChunk, _ = s.reader().Prepare(`
		SELECT seq, task_id, bot_id, event_type, payload_json, created_at
		FROM bot_task_events
		WHERE task_id = ? AND seq > ? AND event_type != 'chunk'
		ORDER BY seq ASC
		LIMIT ?
	`)
	s.stmtGetMeta, _ = s.reader().Prepare(`SELECT value FROM meta WHERE key = ?`)
	s.stmtSetMeta, _ = db.Prepare(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`)
	s.stmtUpsertVaultRecord, _ = db.Prepare(vaultUpsertSQL)
	s.stmtExportMessagesSince, _ = s.reader().Prepare(`
		SELECT ` + syncMessageSelectCols + `
		FROM messages
		WHERE id > ?
		ORDER BY id ASC -- archcheck:allow
		LIMIT ?
	`)
	s.stmtExportRoutineRunsSinceAll, _ = s.reader().Prepare(`
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`)
	s.stmtExportRoutineRunsSinceTS, _ = s.reader().Prepare(`
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE started_at > ?
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`)
	s.stmtExportRoutineRunsSinceTSID, _ = s.reader().Prepare(`
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE started_at > ? OR (started_at = ? AND id > ?)
		ORDER BY started_at ASC, id ASC
		LIMIT ?
	`)
	s.stmtExportRoutineErrorAcksAll, _ = s.reader().Prepare(`
		SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
		FROM routine_error_acks
		ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
		LIMIT ?
	`)
	s.stmtExportRoutineErrorAcksAfter, _ = s.reader().Prepare(`
		SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
		FROM routine_error_acks
		WHERE acked_at > ?
		ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
		LIMIT ?
	`)
	const syncSessionExportCols = `id, bot_id, title, status, handoff_note, last_error, created_at, last_active_at, ended_at, turn_count, total_cost_usd, harness, model, owner_host, provider, last_input_tokens, last_cache_read_tokens, last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at, last_cache_ttl_sec, MAX(created_at, last_active_at, ended_at)`
	s.stmtExportSessionsSinceAll, _ = s.reader().Prepare(`
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`)
	s.stmtExportSessionsSinceTS, _ = s.reader().Prepare(`
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		WHERE MAX(created_at, last_active_at, ended_at) > ?
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`)
	s.stmtExportSessionsSinceTSID, _ = s.reader().Prepare(`
		SELECT ` + syncSessionExportCols + `
		FROM sessions
		WHERE MAX(created_at, last_active_at, ended_at) > ?
		   OR (MAX(created_at, last_active_at, ended_at) = ? AND id > ?)
		ORDER BY MAX(created_at, last_active_at, ended_at) ASC, id ASC
		LIMIT ?
	`)
	s.stmtCreateBotTask, _ = db.Prepare(`
		INSERT INTO bot_tasks(` + botTaskSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtGetBotTask, _ = s.reader().Prepare(`SELECT ` + botTaskSelectCols + ` FROM bot_tasks WHERE id = ?`)
	s.stmtUpdateBotTask, _ = db.Prepare(`
		UPDATE bot_tasks
		SET ` + botTaskUpdateSetSQL + `
		WHERE id = ?
	`)
	s.stmtUpdateBotTaskFenced, _ = db.Prepare(`
		UPDATE bot_tasks
		SET ` + botTaskUpdateSetSQL + `
		WHERE id = ? AND dispatch_seq = ?
	`)
	s.stmtUpdateBotTaskWorktree, _ = db.Prepare(`
		UPDATE bot_tasks
		SET worktree_path = ?, worktree_branch = ?, base_ref = ?, checkpoint_ref = ?
		WHERE id = ?
	`)
	s.stmtUpdateBotTaskCheckpoint, _ = db.Prepare(`
		UPDATE bot_tasks
		SET checkpoint_ref = ?
		WHERE id = ?
	`)
	s.stmtCreateWakeup, _ = db.Prepare(`
		INSERT INTO deferred_wakeups (
			id, target_kind, target_id, wait_targets_json, wait_mode,
			fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
			hop, created_by_bot_id, created_by_task_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtGetWakeup, _ = s.reader().Prepare(`SELECT ` + deferredWakeupSelectCols + ` FROM deferred_wakeups WHERE id = ?`)
	s.stmtUpdateWakeup, _ = db.Prepare(`
		UPDATE deferred_wakeups
		SET wait_targets_json = ?, wait_mode = ?, fire_at = ?, timeout_at = ?,
		    prompt = ?, pass_summary = ?, status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ?
	`)
	s.stmtTransitionWakeup, _ = db.Prepare(`
		UPDATE deferred_wakeups
		SET status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ? AND status = ?
	`)
	s.stmtGetRipple, _ = s.reader().Prepare(`SELECT ` + rippleSelectCols + ` FROM ripples WHERE id = ?`)
	s.stmtUpdateRipple, _ = db.Prepare(`
		UPDATE ripples
		SET title = ?, goal = ?, status = ?, workdir = ?, device_id = ?, project_id = ?, workspace_id = ?,
		    repo_root = ?, target_branch = ?, target_worktree_path = ?, setup_cmd = ?,
		    coordinator_read_seq = ?, max_turns = ?, total_turns = ?,
		    total_cost_usd = ?, stall_timeout_sec = ?, updated_at = ?, finished_at = ?
		WHERE id = ?
	`)
	s.stmtIncrementRippleStats, _ = db.Prepare(`
		UPDATE ripples
		SET total_turns = total_turns + ?,
		    total_cost_usd = ROUND(total_cost_usd + ?, 6),
		    updated_at = ?
		WHERE id = ?
	`)
	s.stmtListRippleMembers, _ = s.reader().Prepare(`
		SELECT ` + botTaskSelectCols + `
		FROM bot_tasks
		WHERE ripple_id = ?
		ORDER BY created_at ASC, rowid ASC
	`)
	s.stmtGetRippleMemberByAlias, _ = s.reader().Prepare(`
		SELECT ` + botTaskSelectCols + `
		FROM bot_tasks
		WHERE ripple_id = ? AND LOWER(alias) = LOWER(?)
		ORDER BY rowid DESC
		LIMIT 1
	`)
	s.stmtInsertRipplePost, _ = db.Prepare(`
		INSERT INTO ripple_posts(
			ripple_id, bot_id, author_kind, author_id, author_alias,
			mentions_json, kind, body, attachments_json, hop, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtTouchRippleUpdatedAt, _ = db.Prepare(`UPDATE ripples SET updated_at = ? WHERE id = ?`)
	s.stmtListRipplePostsAsc, _ = s.reader().Prepare(`
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at
		FROM ripple_posts
		WHERE ripple_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`)
	s.stmtListRipplePostsDesc, _ = s.reader().Prepare(`
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at
		FROM ripple_posts
		WHERE ripple_id = ? AND seq > ?
		ORDER BY seq DESC
		LIMIT ?
	`)
	s.stmtCountRipplePosts, _ = s.reader().Prepare(`SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = ?`)
	s.stmtLatestRipplePost, _ = s.reader().Prepare(`
		SELECT seq, ripple_id, bot_id, author_kind, author_id, author_alias,
		       mentions_json, kind, body, attachments_json, hop, created_at
		FROM ripple_posts
		WHERE ripple_id = ?
		ORDER BY seq DESC
		LIMIT 1
	`)
	s.stmtRecordRoutineRun, _ = db.Prepare(`
		INSERT INTO routine_runs(` + routineRunSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtGetRoutineRun, _ = s.reader().Prepare(`
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE id = ?
	`)
	s.stmtLatestRoutineRun, _ = s.reader().Prepare(`
		SELECT ` + routineRunSelectCols + `
		FROM routine_runs
		WHERE bot_id = ? AND routine_id = ?
		ORDER BY started_at DESC, rowid DESC
		LIMIT 1
	`)
	s.stmtGetActiveSession, _ = s.reader().Prepare(`
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE bot_id = ? AND status = 'active'
		ORDER BY ` + activeSessionOrderSQL + `
		LIMIT 1
	`)
	s.stmtGetSessionByID, _ = s.reader().Prepare(`
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE id = ?
		LIMIT 1
	`)
	s.stmtGetSessionByRuntimeID, _ = s.reader().Prepare(`
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE runtime_session_id = ?
		ORDER BY ` + runtimeSessionOrderSQL + `
		LIMIT 1
	`)
	s.stmtGetSessionByBindingRuntimeID, _ = s.reader().Prepare(`
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE id = (
			SELECT owner_id
			FROM harness_bindings
			WHERE owner_kind = ? AND runtime_session_id = ?
			ORDER BY updated_at DESC LIMIT 1
		)
		LIMIT 1
	`)
	s.stmtGetHarnessBinding, _ = s.reader().Prepare(`
		SELECT ` + harnessBindingSelectCols + `
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
		LIMIT 1
	`)
	s.stmtUpsertHarnessBinding, _ = db.Prepare(harnessBindingUpsertSQL)
	s.stmtUpsertCacheWindowProfile, _ = db.Prepare(cacheWindowProfileUpsertSQL)
	s.stmtListSyncFiles, _ = s.reader().Prepare(`
		SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
		FROM sync_files
		ORDER BY path ASC
	`)
	s.stmtMaxMessageID, _ = s.reader().Prepare(`SELECT COALESCE(MAX(id), 0) FROM messages`)
	s.stmtExportMessagesSinceExclOrigin, _ = s.reader().Prepare(`
		SELECT ` + syncMessageSelectCols + `
		FROM messages
		WHERE id > ? AND id <= ? AND LOWER(TRIM(origin_host)) != LOWER(?)
		ORDER BY id ASC -- archcheck:allow
		LIMIT ?
	`)
	s.stmtGetBotHostAffinity, _ = s.reader().Prepare(`
		SELECT bot_id, host_id, last_run_at, source, updated_at
		FROM bot_host_affinity
		WHERE bot_id = ?
	`)
	s.stmtUpsertBotHostAffinity, _ = db.Prepare(`
		INSERT INTO bot_host_affinity(bot_id, host_id, last_run_at, source, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			host_id     = excluded.host_id,
			last_run_at = excluded.last_run_at,
			source      = excluded.source,
			updated_at  = excluded.updated_at
		WHERE excluded.updated_at >= bot_host_affinity.updated_at
	`)
	s.stmtGetBotLatestStage, _ = s.reader().Prepare(`SELECT stage_json FROM bot_stage_latest WHERE bot_id = ? LIMIT 1`)
	s.stmtUpsertBotLatestStage, _ = db.Prepare(`
		INSERT INTO bot_stage_latest(bot_id, stage_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET stage_json = excluded.stage_json, updated_at = excluded.updated_at
	`)
	s.stmtDeleteBotLatestStage, _ = db.Prepare(`DELETE FROM bot_stage_latest WHERE bot_id = ?`)
	s.stmtUpsertAttachment, _ = db.Prepare(`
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
	`)
	s.stmtGetAttachmentBySHA256, _ = s.reader().Prepare(`
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE sha256 = ? AND status != ?
		ORDER BY created_at DESC
		LIMIT 1
	`)
	s.stmtListBotSessionAttachments, _ = s.reader().Prepare(`
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE bot_id = ? AND session_id = ? AND status = ?
		ORDER BY created_at DESC
		LIMIT ?
	`)
	s.stmtListBotAttachments, _ = s.reader().Prepare(`
		SELECT ` + attachmentSelectCols + `
		FROM attachments
		WHERE bot_id = ? AND status = ?
		ORDER BY created_at DESC
		LIMIT ?
	`)
	s.stmtUpdateAttachmentBlobHash, _ = db.Prepare(`
		UPDATE attachments
		SET blob_hash = ?,
			origin_peer = CASE WHEN ? != '' THEN ? ELSE origin_peer END,
			updated_at = ?
		WHERE id = ?
	`)
	s.stmtDeleteAttachment, _ = db.Prepare(`DELETE FROM attachments WHERE id = ?`)
	s.stmtCountStorageMediaRefs, _ = s.reader().Prepare(`
		SELECT COUNT(*)
		FROM attachments
		WHERE status != ? AND (id = ? OR metadata_json LIKE ?)
	`)
	s.stmtCountBlobHashRefs, _ = s.reader().Prepare(`
		SELECT COUNT(*)
		FROM attachments
		WHERE status != ? AND blob_hash = ?
	`)
	s.stmtGetBotScopedToken, _ = s.reader().Prepare(`
		SELECT bot_id, token, token_hash, created_at, updated_at
		FROM bot_scoped_tokens
		WHERE bot_id = ?
		LIMIT 1
	`)
	s.stmtUpsertBotScopedToken, _ = db.Prepare(`
		INSERT INTO bot_scoped_tokens(bot_id, token, token_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			token      = excluded.token,
			token_hash = excluded.token_hash,
			updated_at = excluded.updated_at
	`)
	s.stmtDeleteBotScopedToken, _ = db.Prepare(`DELETE FROM bot_scoped_tokens WHERE bot_id = ?`)
	s.stmtImportSessionSelect, _ = db.Prepare(importSessionSelectSQL)
	s.stmtImportSessionInsert, _ = db.Prepare(importSessionInsertSQL)
	s.stmtImportSessionUpdate, _ = db.Prepare(importSessionUpdateSQL)
	s.stmtImportMessageUpsert, _ = db.Prepare(importMessageUpsertSQL)
	s.stmtImportRoutineRunCheckSlot, _ = db.Prepare(importRoutineRunCheckSlotSQL)
	s.stmtImportRoutineRunInsert, _ = db.Prepare(importRoutineRunInsertSQL)
	s.stmtImportRoutineErrorAckUpsert, _ = db.Prepare(importRoutineErrorAckUpsertSQL)
	s.stmtGetMsgRowIDAndCreatedAt, _ = s.reader().Prepare(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`)
	s.stmtRecentContextMessagesBefore, _ = s.reader().Prepare(`
		SELECT ` + messageSelectCols + `
		FROM messages
		WHERE bot_id = ?
		  AND role != 'internal'
		  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
		  AND sender NOT LIKE 'routine:%'
		  AND TRIM(text) != ''
		  AND (created_at < ? OR (created_at = ? AND id < ?))
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`)
	s.stmtRecentContextMessages, _ = s.reader().Prepare(`
		SELECT ` + messageSelectCols + `
		FROM messages
		WHERE bot_id = ?
		  AND role != 'internal'
		  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
		  AND sender NOT LIKE 'routine:%'
		  AND TRIM(text) != ''
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`)
	s.stmtUpdateMessageRotation, _ = db.Prepare(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ?`)
	s.stmtCountArchivedSessions, _ = s.reader().Prepare(`SELECT COUNT(*) FROM sessions WHERE bot_id = ? AND status != 'active'`)
	s.stmtInvalidateActiveSessionModelCtx, _ = db.Prepare(`
		UPDATE sessions
		SET last_context_window_tokens = 0, last_cache_touch_at = '', last_cache_ttl_sec = 0
		WHERE bot_id = ? AND status = 'active'
	`)
	s.stmtMarkRecentRotationRecalled, _ = db.Prepare(`
		UPDATE context_rotations
		SET recalled_after = 1
		WHERE id = (
			SELECT id FROM context_rotations
			WHERE bot_id = ? AND new_session_id = ? AND recalled_after = 0
			ORDER BY created_at DESC
			LIMIT 1
		)
	`)
	s.stmtListPushDevices, _ = s.reader().Prepare(`SELECT ` + pushDeviceSelectCols + ` FROM push_devices ORDER BY updated_at DESC`)
	s.stmtUpsertInFlightRun, _ = db.Prepare(`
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
	`)
	s.stmtDeleteInFlightRun, _ = db.Prepare(`DELETE FROM inflight_runs WHERE run_id = ?`)
	s.stmtDeleteInFlightRunsByOwner, _ = db.Prepare(`DELETE FROM inflight_runs WHERE owner_kind = ? AND owner_id = ?`)
	s.stmtIncrementInFlightRunRecovery, _ = db.Prepare(`
		UPDATE inflight_runs
		SET recovery_count = recovery_count + 1,
		    runner_detached = 0,
		    last_seq = 0,
		    updated_at = ?
		WHERE run_id = ?
	`)
	s.stmtGetInFlightRunRecoveryCount, _ = db.Prepare(`SELECT recovery_count FROM inflight_runs WHERE run_id = ?`)
	s.stmtCreateRipple, _ = db.Prepare(`INSERT INTO ripples(` + rippleSelectCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	s.stmtMarkDeliveriesDead, _ = db.Prepare(`
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status IN ('pending', 'in_flight')
	`)
	return s, nil
}
func (s *Store) reader() *sql.DB {
	if s == nil {
		return nil
	}
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}
func (s *Store) ReadDB() *sql.DB { return s.reader() }
func (s *Store) DBPath() string  { return s.dbPath }
func (s *Store) HostID() string {
	if s == nil {
		return ""
	}
	return s.GetOrCreateHostID("")
}
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.invalidateHistoryIndex()
	s.clearStageCardCache("")
	s.clearInteractiveMsgCache("")
	for _, stmt := range []*sql.Stmt{
		s.stmtInsertMessage,
		s.stmtTouchSession,
		s.stmtGetMessageByUID,
		s.stmtUpdateMessageCard,
		s.stmtUpdateMessageNextSteps,
		s.stmtUpdateMessageStage,
		s.stmtFindTaskStageCard,
		s.stmtGetSyncFile,
		s.stmtUpsertSyncFile,
		s.stmtGetAttachment,
		s.stmtInsertCacheWindowObs,
		s.stmtMarkMessageBotRead,
		s.stmtUpdateInFlightRunProgress,
		s.stmtEnqueueDelivery,
		s.stmtClaimPendingDeliveries,
		s.stmtAckDeliveries,
		s.stmtReleaseDeliveries,
		s.stmtListPendingDeliveries,
		s.stmtAppendBotTaskEvent,
		s.stmtBumpBotTaskDispatchSeq,
		s.stmtUpdateBotTaskLastReadSeq,
		s.stmtGetLatestBotTaskEventByType,
		s.stmtListBotTaskEvents,
		s.stmtListBotTaskEventsNonChunk,
		s.stmtGetMeta,
		s.stmtSetMeta,
		s.stmtUpsertVaultRecord,
		s.stmtExportMessagesSince,
		s.stmtExportRoutineRunsSinceAll,
		s.stmtExportRoutineRunsSinceTS,
		s.stmtExportRoutineRunsSinceTSID,
		s.stmtExportRoutineErrorAcksAll,
		s.stmtExportRoutineErrorAcksAfter,
		s.stmtExportSessionsSinceAll,
		s.stmtExportSessionsSinceTS,
		s.stmtExportSessionsSinceTSID,
		s.stmtCreateBotTask,
		s.stmtGetBotTask,
		s.stmtUpdateBotTask,
		s.stmtUpdateBotTaskFenced,
		s.stmtUpdateBotTaskWorktree,
		s.stmtUpdateBotTaskCheckpoint,
		s.stmtCreateWakeup,
		s.stmtGetWakeup,
		s.stmtUpdateWakeup,
		s.stmtTransitionWakeup,
		s.stmtGetRipple,
		s.stmtUpdateRipple,
		s.stmtIncrementRippleStats,
		s.stmtListRippleMembers,
		s.stmtGetRippleMemberByAlias,
		s.stmtInsertRipplePost,
		s.stmtTouchRippleUpdatedAt,
		s.stmtListRipplePostsAsc,
		s.stmtListRipplePostsDesc,
		s.stmtCountRipplePosts,
		s.stmtLatestRipplePost,
		s.stmtRecordRoutineRun,
		s.stmtGetRoutineRun,
		s.stmtLatestRoutineRun,
		s.stmtGetActiveSession,
		s.stmtGetSessionByID,
		s.stmtGetSessionByRuntimeID,
		s.stmtGetSessionByBindingRuntimeID,
		s.stmtGetHarnessBinding,
		s.stmtUpsertHarnessBinding,
		s.stmtUpsertCacheWindowProfile,
		s.stmtListSyncFiles,
		s.stmtMaxMessageID,
		s.stmtExportMessagesSinceExclOrigin,
		s.stmtGetBotHostAffinity,
		s.stmtUpsertBotHostAffinity,
		s.stmtGetBotLatestStage,
		s.stmtUpsertBotLatestStage,
		s.stmtDeleteBotLatestStage,
		s.stmtUpsertAttachment,
		s.stmtGetAttachmentBySHA256,
		s.stmtListBotAttachments,
		s.stmtListBotSessionAttachments,
		s.stmtUpdateAttachmentBlobHash,
		s.stmtDeleteAttachment,
		s.stmtCountStorageMediaRefs,
		s.stmtCountBlobHashRefs,
		s.stmtGetBotScopedToken,
		s.stmtUpsertBotScopedToken,
		s.stmtDeleteBotScopedToken,
		s.stmtGetMsgRowIDAndCreatedAt,
		s.stmtRecentContextMessages,
		s.stmtRecentContextMessagesBefore,
		s.stmtUpdateMessageRotation,
		s.stmtCountArchivedSessions,
		s.stmtInvalidateActiveSessionModelCtx,
		s.stmtMarkRecentRotationRecalled,
		s.stmtListPushDevices,
		s.stmtUpsertInFlightRun,
		s.stmtDeleteInFlightRun,
		s.stmtDeleteInFlightRunsByOwner,
		s.stmtIncrementInFlightRunRecovery,
		s.stmtGetInFlightRunRecoveryCount,
		s.stmtCreateRipple,
		s.stmtMarkDeliveriesDead,
		s.stmtImportSessionSelect,
		s.stmtImportSessionInsert,
		s.stmtImportSessionUpdate,
		s.stmtImportMessageUpsert,
		s.stmtImportRoutineRunCheckSlot,
		s.stmtImportRoutineRunInsert,
		s.stmtImportRoutineErrorAckUpsert,
	} {
		if stmt != nil {
			_ = stmt.Close()
		}
	}
	s.stmtInsertMessage = nil
	s.stmtTouchSession = nil
	s.stmtGetMessageByUID = nil
	s.stmtUpdateMessageCard = nil
	s.stmtUpdateMessageNextSteps = nil
	s.stmtUpdateMessageStage = nil
	s.stmtFindTaskStageCard = nil
	s.stmtGetSyncFile = nil
	s.stmtUpsertSyncFile = nil
	s.stmtGetAttachment = nil
	s.stmtInsertCacheWindowObs = nil
	s.stmtMarkMessageBotRead = nil
	s.stmtUpdateInFlightRunProgress = nil
	s.stmtEnqueueDelivery = nil
	s.stmtClaimPendingDeliveries = nil
	s.stmtAckDeliveries = nil
	s.stmtReleaseDeliveries = nil
	s.stmtListPendingDeliveries = nil
	s.stmtAppendBotTaskEvent = nil
	s.stmtBumpBotTaskDispatchSeq = nil
	s.stmtUpdateBotTaskLastReadSeq = nil
	s.stmtGetLatestBotTaskEventByType = nil
	s.stmtListBotTaskEvents = nil
	s.stmtListBotTaskEventsNonChunk = nil
	s.stmtGetMeta = nil
	s.stmtSetMeta = nil
	s.stmtUpsertVaultRecord = nil
	s.stmtExportMessagesSince = nil
	s.stmtExportRoutineRunsSinceAll = nil
	s.stmtExportRoutineRunsSinceTS = nil
	s.stmtExportRoutineRunsSinceTSID = nil
	s.stmtExportRoutineErrorAcksAll = nil
	s.stmtExportRoutineErrorAcksAfter = nil
	s.stmtExportSessionsSinceAll = nil
	s.stmtExportSessionsSinceTS = nil
	s.stmtExportSessionsSinceTSID = nil
	s.stmtCreateBotTask = nil
	s.stmtGetBotTask = nil
	s.stmtUpdateBotTask = nil
	s.stmtUpdateBotTaskFenced = nil
	s.stmtUpdateBotTaskWorktree = nil
	s.stmtUpdateBotTaskCheckpoint = nil
	s.stmtCreateWakeup = nil
	s.stmtGetWakeup = nil
	s.stmtUpdateWakeup = nil
	s.stmtTransitionWakeup = nil
	s.stmtGetRipple = nil
	s.stmtUpdateRipple = nil
	s.stmtIncrementRippleStats = nil
	s.stmtListRippleMembers = nil
	s.stmtGetRippleMemberByAlias = nil
	s.stmtInsertRipplePost = nil
	s.stmtTouchRippleUpdatedAt = nil
	s.stmtListRipplePostsAsc = nil
	s.stmtListRipplePostsDesc = nil
	s.stmtCountRipplePosts = nil
	s.stmtLatestRipplePost = nil
	s.stmtRecordRoutineRun = nil
	s.stmtGetRoutineRun = nil
	s.stmtLatestRoutineRun = nil
	s.stmtGetActiveSession = nil
	s.stmtGetSessionByID = nil
	s.stmtGetSessionByRuntimeID = nil
	s.stmtGetSessionByBindingRuntimeID = nil
	s.stmtGetHarnessBinding = nil
	s.stmtUpsertHarnessBinding = nil
	s.stmtUpsertCacheWindowProfile = nil
	s.stmtListSyncFiles = nil
	s.stmtMaxMessageID = nil
	s.stmtExportMessagesSinceExclOrigin = nil
	s.stmtGetBotHostAffinity = nil
	s.stmtUpsertBotHostAffinity = nil
	s.stmtGetBotLatestStage = nil
	s.stmtUpsertBotLatestStage = nil
	s.stmtDeleteBotLatestStage = nil
	s.stmtImportSessionSelect = nil
	s.stmtImportSessionInsert = nil
	s.stmtImportSessionUpdate = nil
	s.stmtImportMessageUpsert = nil
	s.stmtImportRoutineRunCheckSlot = nil
	s.stmtImportRoutineRunInsert = nil
	s.stmtImportRoutineErrorAckUpsert = nil
	if s.stmtInsertCompactionBlock != nil {
		_ = s.stmtInsertCompactionBlock.Close()
		s.stmtInsertCompactionBlock = nil
	}
	var readErr, writeErr error
	if s.readDB != nil {
		readErr = s.readDB.Close()
	}
	if s.db != nil {
		writeErr = s.db.Close()
	}
	return errors.Join(readErr, writeErr)
}
