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
	stmtMu                                        sync.Mutex
	lazyStmts                                     [lazyStmtCount]atomic.Pointer[sql.Stmt]
	openedLazyStmts                               []*sql.Stmt
	hostIDMu                                      sync.Mutex
	hostID, msgVerEpoch                           string
	hostIDCache                                   atomic.Value
	msgVerMu                                      sync.RWMutex
	msgVers                                       map[string]*atomic.Uint64
	msgGlobalVer                                  atomic.Uint64
	msgRewriteVers                                map[string]*atomic.Uint64
	msgGlobalRewriteVer                           atomic.Uint64
	msgMaxCreatedAt                               map[string]string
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
	stmtGetSessionByID                            *sql.Stmt
	stmtUpsertHarnessBinding                      *sql.Stmt
	stmtUpsertCacheWindowProfile                  *sql.Stmt
	stmtListSyncFiles                             *sql.Stmt
	stmtMaxMessageID                              *sql.Stmt
	stmtExportMessagesSinceExclOrigin             *sql.Stmt
	stmtUpsertBotHostAffinity                     *sql.Stmt
	stmtUpsertBotLatestStage                      *sql.Stmt
	stmtUpsertAttachment                          *sql.Stmt
	stmtGetAttachmentBySHA256                     *sql.Stmt
	stmtRecentContextMessages                     *sql.Stmt
	stmtUpsertInFlightRun                         *sql.Stmt
	stmtDeleteInFlightRun                         *sql.Stmt
	stmtImportSessionSelect                       *sql.Stmt
	stmtImportSessionInsert                       *sql.Stmt
	stmtImportSessionUpdate                       *sql.Stmt
	stmtImportMessageUpsert                       *sql.Stmt
	stmtImportRoutineRunCheckSlot                 *sql.Stmt
	stmtImportRoutineRunInsert                    *sql.Stmt
	stmtImportRoutineErrorAckUpsert               *sql.Stmt
	stmtUpsertTurnTelemetry                       *sql.Stmt
	stmtImportTurnTelemetry                       *sql.Stmt
	stmtProjectTurnTelemetryIgnore                *sql.Stmt
	stageCardMu                                   sync.RWMutex
	stageCardCache                                map[stageCardCacheKey]stageCardCacheEntry
	interactiveMsgMu                              sync.RWMutex
	interactiveMsgCache                           map[string]ChatMessage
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
	rippleListCache                               versionedCache[rippleListCacheKey, []Ripple]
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
	_ = fromTemplate
	if err := ensureCompactionBlocksSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init compaction_blocks schema: %w", err)
	}
	s := &Store{db: db, dbPath: dbPath, legacySessionsPath: legacySessions, legacyMessagesDir: legacyMsgs, msgVerEpoch: randomIDSuffix(6), msgVers: make(map[string]*atomic.Uint64), msgRewriteVers: make(map[string]*atomic.Uint64)}
	s.pushDevicesDirty.Store(true)
	s.clusterManifestDirty.Store(true)
	if err := s.migrateLegacyIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate legacy state: %w", err)
	}
	s.backfillContextRotationsFromMessages()
	if dbPath != ":memory:" {
		readDB, err := openSQLiteReadOnly(dbPath)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		s.readDB = readDB
	}
	s.stmtGetSessionByID, _ = s.reader().Prepare(`
		SELECT ` + sessionSelectCols + `
		FROM sessions
		WHERE id = ?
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
	s.stmtUpsertBotLatestStage, _ = db.Prepare(`
		INSERT INTO bot_stage_latest(bot_id, stage_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET stage_json = excluded.stage_json, updated_at = excluded.updated_at
	`)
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
	s.stmtImportSessionSelect, _ = db.Prepare(importSessionSelectSQL)
	s.stmtImportSessionInsert, _ = db.Prepare(importSessionInsertSQL)
	s.stmtImportSessionUpdate, _ = db.Prepare(importSessionUpdateSQL)
	s.stmtImportMessageUpsert, _ = db.Prepare(importMessageUpsertSQL)
	s.stmtImportRoutineRunCheckSlot, _ = db.Prepare(importRoutineRunCheckSlotSQL)
	s.stmtImportRoutineRunInsert, _ = db.Prepare(importRoutineRunInsertSQL)
	s.stmtImportRoutineErrorAckUpsert, _ = db.Prepare(importRoutineErrorAckUpsertSQL)
	s.stmtUpsertTurnTelemetry, _ = db.Prepare(upsertTurnTelemetrySQL)
	s.stmtImportTurnTelemetry, _ = db.Prepare(importTurnTelemetrySQL)
	s.stmtProjectTurnTelemetryIgnore, _ = db.Prepare(projectTurnTelemetryIgnoreSQL)
	s.stmtRecentContextMessages, _ = s.reader().Prepare(`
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
		  )
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`)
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
		s.stmtGetSessionByID,
		s.stmtUpsertHarnessBinding,
		s.stmtUpsertCacheWindowProfile,
		s.stmtListSyncFiles,
		s.stmtMaxMessageID,
		s.stmtExportMessagesSinceExclOrigin,
		s.stmtUpsertBotHostAffinity,
		s.stmtUpsertBotLatestStage,
		s.stmtUpsertAttachment,
		s.stmtGetAttachmentBySHA256,
		s.stmtRecentContextMessages,
		s.stmtUpsertInFlightRun,
		s.stmtDeleteInFlightRun,
		s.stmtImportSessionSelect,
		s.stmtImportSessionInsert,
		s.stmtImportSessionUpdate,
		s.stmtImportMessageUpsert,
		s.stmtImportRoutineRunCheckSlot,
		s.stmtImportRoutineRunInsert,
		s.stmtImportRoutineErrorAckUpsert,
		s.stmtUpsertTurnTelemetry,
		s.stmtImportTurnTelemetry,
		s.stmtProjectTurnTelemetryIgnore,
	} {
		if stmt != nil {
			_ = stmt.Close()
		}
	}
	s.stmtGetSessionByID = nil
	s.stmtUpsertHarnessBinding = nil
	s.stmtUpsertCacheWindowProfile = nil
	s.stmtListSyncFiles = nil
	s.stmtMaxMessageID = nil
	s.stmtExportMessagesSinceExclOrigin = nil
	s.stmtUpsertBotHostAffinity = nil
	s.stmtUpsertBotLatestStage = nil
	s.stmtImportSessionSelect = nil
	s.stmtImportSessionInsert = nil
	s.stmtImportSessionUpdate = nil
	s.stmtImportMessageUpsert = nil
	s.stmtImportRoutineRunCheckSlot = nil
	s.stmtImportRoutineRunInsert = nil
	s.stmtImportRoutineErrorAckUpsert = nil
	s.stmtUpsertTurnTelemetry = nil
	s.stmtImportTurnTelemetry = nil
	s.stmtProjectTurnTelemetryIgnore = nil
	s.stmtMu.Lock()
	for _, stmt := range s.openedLazyStmts {
		if stmt != nil {
			_ = stmt.Close()
		}
	}
	s.openedLazyStmts = nil
	for i := range s.lazyStmts {
		s.lazyStmts[i].Store(nil)
	}
	s.stmtMu.Unlock()
	var readErr, writeErr error
	if s.readDB != nil {
		readErr = s.readDB.Close()
	}
	if s.db != nil {
		writeErr = s.db.Close()
	}
	return errors.Join(readErr, writeErr)
}
