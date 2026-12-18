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
	Harness                 string          `json:"harness,omitempty"`
	Provider                string          `json:"provider,omitempty"`
	Model                   string          `json:"model,omitempty"`
	Status                  string          `json:"status"`
	Title                   string          `json:"title,omitempty"`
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
}
type RecallOptions struct {
	SessionID, BotID    string
	Tail, Offset, Limit int
	Query               string
	MaxChars            int
	MessageID           string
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
	metaCache                                     versionedCache[string, string]
	syncFilesCache                                versionedCache[struct{}, syncFilesSnapshot]
	portableMetaCache                             versionedCache[struct{}, portableMetaSnapshot]
	activeSessionCache                            versionedCache[string, optVal[SessionRecord]]
	archivedCountMu                               sync.RWMutex
	archivedCountCache                            map[string]versionedCacheEntry[int]
	bindingCache                                  versionedCache[harnessBindingCacheKey, optVal[HarnessBinding]]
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
	db, err := openSQLite(dbPath)
	if err != nil {
		return nil, err
	}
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
	if dbPath != ":memory:" {
		readDB, err := openSQLiteReadOnly(dbPath)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		s.readDB = readDB
	}
	s.stmtInsertMessage, _ = db.Prepare(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	s.stmtTouchSession, _ = db.Prepare(`
		UPDATE sessions
		SET title = CASE WHEN title = '' THEN ? ELSE title END,
		    last_active_at = ?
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
