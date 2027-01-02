package state

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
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
	ID            string             `json:"id"`
	BotID         string             `json:"botId"`
	RoutineID     string             `json:"routineId"`
	RoutineName   string             `json:"routineName,omitempty"`
	Trigger       string             `json:"trigger"`
	Status        string             `json:"status"`
	Delivery      string             `json:"delivery"`
	Harness       string             `json:"harness,omitempty"`
	Model         string             `json:"model,omitempty"`
	ModelFallback *ModelFallbackInfo `json:"modelFallback,omitempty"`
	Output        string             `json:"output,omitempty"`
	Error         string             `json:"error,omitempty"`
	DurationMs    int64              `json:"durationMs,omitempty"`
	CostUSD       float64            `json:"costUsd,omitempty"`
	InputTokens   int                `json:"inputTokens,omitempty"`
	OutputTokens  int                `json:"outputTokens,omitempty"`
	StartedAt     string             `json:"startedAt"`
	FinishedAt    string             `json:"finishedAt"`
	InjectedAt    string             `json:"injectedAt,omitempty"`
	SlotKey       string             `json:"slotKey,omitempty"`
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
	projectRootCache                              atomic.Value
	msgVerMu                                      sync.RWMutex
	msgVers                                       map[string]*atomic.Uint64
	msgGlobalVer                                  atomic.Uint64
	msgRewriteVers                                map[string]*atomic.Uint64
	msgGlobalRewriteVer                           atomic.Uint64
	msgMaxCreatedAt                               map[string]string
	msgCacheMu                                    sync.RWMutex
	msgListCache                                  map[msgListCacheKey]msgListCacheEntry
	lastPreviewCache                              map[string]lastPreviewCacheEntry
	readStateMu                                   sync.RWMutex
	readStateWriteMu                              sync.Mutex
	pinnedArtifactWriteMu                         sync.Mutex
	readStateVer                                  atomic.Uint64
	readStateBotVer                               map[string]uint64
	unreadSummaryCache                            map[string]unreadSummaryCacheEntry
	taskVer                                       atomic.Uint64
	taskCacheMu                                   sync.RWMutex
	taskListCache                                 map[taskListCacheKey]taskListCacheEntry
	deliveryVer                                   atomic.Uint64
	delivCacheMu                                  sync.RWMutex
	taskDelivCnt                                  int64
	taskDelivVer                                  uint64
	wakeupIdx                                     wakeupPendingIndex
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
	protectedSessionsMu                           sync.RWMutex
	protectedSessions                             map[string]int
	archivedCountMu                               sync.RWMutex
	archivedCountCache                            map[string]versionedCacheEntry[int]
	bindingCache                                  versionedCache[harnessBindingCacheKey, optVal[HarnessBinding]]
	bindingListCache                              versionedCache[harnessBindingListKey, []HarnessBinding]
	pushListCache                                 versionedCache[struct{}, pushDevicesSnapshot]
	pushWriteMu                                   sync.Mutex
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
	composerPredVer                               atomic.Uint64
	taskEventGC                                   *groupCommitter[taskEventGCReq, BotTaskEvent]
	turnTelemetryGC                               *groupCommitter[TurnTelemetryRow, struct{}]
	telemetry                                     storeTelemetryState
}

type stageCardCacheKey struct {
	botID  string
	taskID string
}

type stageCardCacheEntry struct {
	missing bool
	msg     ChatMessage
}

func resolveStoreDBPath(filePath string) (dbPath, legacySessions, legacyMsgs string) {
	dbPath = filePath
	if strings.HasSuffix(strings.ToLower(filePath), ".json") {
		dir := filepath.Dir(filePath)
		dbPath, legacySessions, legacyMsgs = filepath.Join(dir, "hub.db"), filePath, filepath.Join(dir, "messages")
	} else if filePath == "" {
		dbPath = ":memory:"
	}
	return dbPath, legacySessions, legacyMsgs
}

// SetProjectRoot associates the store with the Pebble project root so periodic
// storage maintenance can reconcile missing sync conflict copies on disk.
func (s *Store) SetProjectRoot(root string) {
	if s == nil {
		return
	}
	s.projectRootCache.Store(strings.TrimSpace(root))
}

// ProjectRoot returns the configured project root path, if set.
func (s *Store) ProjectRoot() string {
	if s == nil {
		return ""
	}
	if v, ok := s.projectRootCache.Load().(string); ok {
		return v
	}
	return ""
}

func NewStore(filePath string) (*Store, error) {
	dbPath, legacySessions, legacyMsgs := resolveStoreDBPath(filePath)
	db, schemaCurrent, err := openSQLiteForStore(dbPath)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, dbPath: dbPath, legacySessionsPath: legacySessions, legacyMessagesDir: legacyMsgs, msgVerEpoch: randomIDSuffix(6), msgVers: make(map[string]*atomic.Uint64), msgRewriteVers: make(map[string]*atomic.Uint64)}
	s.pushDevicesDirty.Store(true)
	s.clusterManifestDirty.Store(true)
	s.initGroupCommitters()
	if err := s.migrateLegacyIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate legacy state: %w", err)
	}
	if !schemaCurrent {
		s.backfillContextRotationsFromMessages()
	}
	if dbPath != ":memory:" {
		readDB, err := openSQLiteReadOnly(dbPath)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		s.readDB = readDB
	}
	return s, nil
}

// NewReadOnlyStore opens an existing Pebble SQLite database in strict read-only
// mode (mode=ro, query_only=ON) without creating directories, running schema
// migrations, or starting write-path group committers. If the database file
// does not exist, it returns os.ErrNotExist.
func NewReadOnlyStore(filePath string) (*Store, error) {
	dbPath, _, _ := resolveStoreDBPath(filePath)
	if dbPath == "" || dbPath == ":memory:" {
		return nil, os.ErrNotExist
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	readDB, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, err
	}
	if err := readDB.Ping(); err != nil {
		_ = readDB.Close()
		return nil, fmt.Errorf("ping sqlite ro %s: %w", dbPath, err)
	}
	return &Store{
		readDB:         readDB,
		dbPath:         dbPath,
		msgVerEpoch:    randomIDSuffix(6),
		msgVers:        make(map[string]*atomic.Uint64),
		msgRewriteVers: make(map[string]*atomic.Uint64),
	}, nil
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

// ProtectActiveSession registers an in-process turn-preparation guard on
// sessionID so concurrent sync imports or active-session reconciliation cannot
// archive, supersede, or overwrite the session before UpsertInFlightRun runs.
// The returned release function is idempotent.
func (s *Store) ProtectActiveSession(sessionID string) func() {
	id := strings.TrimSpace(sessionID)
	if s == nil || id == "" {
		return func() {}
	}
	s.protectedSessionsMu.Lock()
	if s.protectedSessions == nil {
		s.protectedSessions = make(map[string]int, 8)
	}
	s.protectedSessions[id]++
	s.protectedSessionsMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.protectedSessionsMu.Lock()
			if cur := s.protectedSessions[id]; cur <= 1 {
				delete(s.protectedSessions, id)
			} else {
				s.protectedSessions[id] = cur - 1
			}
			s.protectedSessionsMu.Unlock()
		})
	}
}

// IsSessionProtected reports whether sessionID is currently protected by an
// active in-process turn (including Stage 1 preparation prior to UpsertInFlightRun).
func (s *Store) IsSessionProtected(sessionID string) bool {
	id := strings.TrimSpace(sessionID)
	if s == nil || id == "" {
		return false
	}
	s.protectedSessionsMu.RLock()
	n := s.protectedSessions[id]
	s.protectedSessionsMu.RUnlock()
	return n > 0
}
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
	if s.closed {
		s.closeMu.Unlock()
		return nil
	}
	s.closeMu.Unlock()
	if s.taskEventGC != nil {
		s.taskEventGC.close()
	}
	if s.turnTelemetryGC != nil {
		s.turnTelemetryGC.close()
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
