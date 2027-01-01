package memory

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type MeshEmbedRouter interface {
	Ready(model string) bool
	Embed(ctx context.Context, model string, inputs []string) ([][]float32, error)
}
type Store struct {
	workspacesDir              string
	stateStore                 *state.Store
	db, readDB                 *sql.DB
	cfgMu                      sync.RWMutex
	cfg                        Config
	embedClient                *EmbeddingClient
	localLlama                 *LocalLlamaManager
	meshEmbedRouter            MeshEmbedRouter
	meshVectorCache            MeshVectorCache
	sharedVectorsReused        atomic.Int64
	mu, embedMu                sync.Mutex
	embedInFlight              atomic.Bool
	vecCacheMu                 sync.RWMutex
	vecCache                   *vecCacheSnapshot
	metaCache                  *metaCacheSnapshot
	sessionVecCache            *sessionVecCacheSnapshot
	searchCache                *searchCacheSnapshot
	searchCacheOverflow        bool
	searchCacheFlight          *searchCacheFlight
	snapshotCache              map[snapshotCacheKey]snapshotCacheEntry
	indexCache                 map[indexCacheKey]indexCacheEntry
	vecCacheGen, embedCacheGen, sessionVecGen uint64
	searchCacheGen                            uint64
	sessionVecFlightMu                        sync.Mutex
	sessionVecFlight                          *sessionVecCacheFlight
	diskCache                                 atomic.Pointer[diskSyncSnapshot]
	bgMu                       sync.Mutex
	bgCtx                      context.Context
	bgCancel                   context.CancelFunc
	bgWG                       sync.WaitGroup
	bgEmbedActive, closed      bool
	backfillErrMu              sync.RWMutex
	lastBackfillErr            string
	lastBackfillErrAt          time.Time
	magpieCache                *magpieDetectCache
	clock                      func() time.Time
	recordAccessMu             sync.Mutex
	recordAccessStmts          [65]*sql.Stmt
	accessBatchMu              sync.Mutex
	accessBatchFlushing        bool
	accessBatchPending         []*accessBatchItem
	syncFlightMu               sync.Mutex
	syncFlight                 *diskSyncFlight
	nextSyncFlight             *diskSyncFlight
	dismissedMu                sync.RWMutex
	dismissedGen               uint64
	dismissedLoaded            bool
	dismissedSet               map[string]struct{}
	dismissedRawCache          map[dismissedRawKey]bool
	searchTeleOnce             sync.Once
	recallLatency              *diaglog.LatencyBuckets
	vectorLatency              *diaglog.LatencyBuckets
	recallEmptyResults         atomic.Uint64
	vectorQueries              atomic.Uint64
	vectorFallbacks            atomic.Uint64
}

type dismissedRawKey struct {
	scope string
	botID string
	title string
	text  string
}

func (s *Store) invalidateDismissedCache() {
	s.dismissedMu.Lock()
	s.dismissedGen++
	s.dismissedLoaded = false
	s.dismissedSet = nil
	s.dismissedRawCache = nil
	s.dismissedMu.Unlock()
}

type diskSyncFlight struct {
	done  chan struct{}
	stats SyncStats
	err   error
}

func buildStoreEmbedClient(mgr *LocalLlamaManager, router MeshEmbedRouter, sem EmbeddingConfig) *EmbeddingClient {
	if !sem.Enabled {
		return nil
	}
	if normalizeEmbedProvider(sem.Provider) == EmbedProviderLocal {
		if router != nil {
			modelID := cmp.Or(strings.TrimSpace(sem.LocalModel), DefaultLocalEmbedModelID)
			return NewRoutedEmbeddingClient(sem, func() bool { return router.Ready(modelID) }, router.Embed)
		}
		if mgr == nil {
			return nil
		}
		return NewLocalEmbeddingClient(mgr, sem)
	}
	if strings.TrimSpace(sem.BaseURL) != "" {
		return NewEmbeddingClient(sem)
	}
	// Host-owned loopback custom embedding service: non-owner peers have BaseURL
	// stripped and OwnerHostID set, so they route transparently over Mesh.
	if strings.TrimSpace(sem.OwnerHostID) != "" && strings.TrimSpace(sem.Model) != "" && router != nil {
		modelID := strings.TrimSpace(sem.Model)
		return NewRoutedEmbeddingClient(sem, func() bool { return router.Ready(modelID) }, router.Embed)
	}
	return nil
}
func NewStore(workspacesDir string, st *state.Store, cfg Config) (*Store, error) {
	wsDir := strings.TrimSpace(workspacesDir)
	if wsDir == "" {
		return nil, fmt.Errorf("%w: workspacesDir is required", ErrInvalidRequest)
	}
	absWS, err := filepath.Abs(wsDir)
	if err != nil {
		return nil, err
	}
	var db, readDB *sql.DB
	if st != nil {
		db = st.DB()
		readDB = st.ReadDB()
	}
	var localMgr *LocalLlamaManager
	if dir := strings.TrimSpace(cfg.LocalEmbedDir); dir != "" {
		localMgr = NewLocalLlamaManager(dir)
		activeLocal := ""
		if cfg.Semantic.Enabled && normalizeEmbedProvider(cfg.Semantic.Provider) == EmbedProviderLocal {
			activeLocal = cfg.Semantic.LocalModel
		}
		localMgr.SetConfig(activeLocal, cfg.Semantic.IdleTimeoutSec)
	}
	s := &Store{workspacesDir: absWS, stateStore: st, db: db, readDB: readDB, cfg: cfg, localLlama: localMgr, magpieCache: newMagpieDetectCache(30 * time.Second), clock: time.Now}
	s.embedClient = buildStoreEmbedClient(localMgr, nil, cfg.Semantic)
	return s, nil
}
func (s *Store) SetMeshEmbedRouter(router MeshEmbedRouter) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.meshEmbedRouter = router
	s.embedClient = buildStoreEmbedClient(s.localLlama, router, s.cfg.Semantic)
	s.cfgMu.Unlock()
	s.invalidateVecCache()
}
func (s *Store) LocalEmbedCapabilities() (models []string, warm bool) {
	if s == nil {
		return nil, false
	}
	s.cfgMu.RLock()
	cfg, mgr := s.cfg, s.localLlama
	s.cfgMu.RUnlock()
	if mgr != nil {
		models = mgr.InstalledModelIDs()
		warm = mgr.IsWarm("")
	}
	if cfg.Semantic.Enabled && normalizeEmbedProvider(cfg.Semantic.Provider) == EmbedProviderCustom && strings.TrimSpace(cfg.Semantic.BaseURL) != "" && strings.TrimSpace(cfg.Semantic.Model) != "" {
		customModel, found := strings.TrimSpace(cfg.Semantic.Model), false
		for _, m := range models {
			if strings.EqualFold(m, customModel) {
				found = true
				break
			}
		}
		if !found {
			models = append(models, customModel)
		}
		warm = true
	}
	return models, warm
}
func (s *Store) TriggerEmbedBackfill() {
	if s == nil {
		return
	}
	s.triggerEmbedBackfill()
}
func (s *Store) ServeLocalEmbed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	if s == nil {
		return nil, ErrLocalEmbedNotReady
	}
	s.cfgMu.RLock()
	cfg, mgr := s.cfg, s.localLlama
	s.cfgMu.RUnlock()
	want := strings.TrimSpace(model)
	if mgr != nil {
		if want == "" || mgr.IsModelInstalled(want) {
			return mgr.Embed(ctx, want, inputs)
		}
	}
	if cfg.Semantic.Enabled && normalizeEmbedProvider(cfg.Semantic.Provider) == EmbedProviderCustom && strings.TrimSpace(cfg.Semantic.BaseURL) != "" && (want == "" || strings.EqualFold(strings.TrimSpace(cfg.Semantic.Model), want)) {
		return NewEmbeddingClient(cfg.Semantic).Embed(ctx, inputs)
	}
	return nil, ErrLocalEmbedNotReady
}
func (s *Store) readerDB() *sql.DB {
	if s == nil {
		return nil
	}
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}
func (s *Store) LocalLlama() *LocalLlamaManager {
	if s == nil {
		return nil
	}
	return s.localLlama
}
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	s.closed = true
	cancel := s.bgCancel
	s.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.bgWG.Wait()
	s.invalidateVecCache()
	s.invalidateDismissedCache()
	s.swapDiskCache(nil)
	s.recordAccessMu.Lock()
	for i, st := range s.recordAccessStmts {
		if st != nil {
			_ = st.Close()
			s.recordAccessStmts[i] = nil
		}
	}
	s.recordAccessMu.Unlock()
	if s.localLlama != nil {
		s.localLlama.Close()
	}
}
func (s *Store) swapDiskCache(snap *diskSyncSnapshot) {
	if s == nil {
		return
	}
	if old := s.diskCache.Swap(snap); old != nil && old != snap {
		old.close()
	}
}
func (s *Store) WorkspacesDir() string {
	if s == nil {
		return ""
	}
	return s.workspacesDir
}
func (s *Store) UpdateConfig(cfg Config) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	localMgr, router := s.localLlama, s.meshEmbedRouter
	cfg.LocalEmbedDir = s.cfg.LocalEmbedDir
	nextClient := buildStoreEmbedClient(localMgr, router, cfg.Semantic)
	s.cfg, s.embedClient = cfg, nextClient
	s.cfgMu.Unlock()
	s.invalidateVecCache()
	if localMgr != nil {
		activeLocal := ""
		if cfg.Semantic.Enabled && normalizeEmbedProvider(cfg.Semantic.Provider) == EmbedProviderLocal {
			activeLocal = cfg.Semantic.LocalModel
		}
		localMgr.SetConfig(activeLocal, cfg.Semantic.IdleTimeoutSec)
		if !cfg.Semantic.Enabled || normalizeEmbedProvider(cfg.Semantic.Provider) != EmbedProviderLocal {
			localMgr.StopServer()
		}
	}
	if s.magpieCache != nil {
		s.magpieCache.invalidate()
	}
}
func (s *Store) runtimeConfig() (Config, *EmbeddingClient) {
	if s == nil {
		return Config{}, nil
	}
	s.cfgMu.RLock()
	cfg, client := s.cfg, s.embedClient
	s.cfgMu.RUnlock()
	return cfg, client
}
func (s *Store) now() time.Time {
	if s != nil && s.clock != nil {
		return s.clock()
	}
	return time.Now()
}
func (s *Store) Save(ctx context.Context, req SaveReq) (*SaveResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, fmt.Errorf("%w: memory text cannot be empty", ErrInvalidRequest)
	}
	if err := CheckFields(map[string]string{"title": req.Title, "text": text, "why": req.Why, "tags": strings.Join(req.Tags, " ")}); err != nil {
		return nil, err
	}
	scope, err := NormalizeScopeWithProject(req.Scope, req.BotID, req.ProjectID)
	if err != nil {
		return nil, err
	}
	if scope == ScopeAll {
		return nil, fmt.Errorf("%w: save scope must be global, bot, or project", ErrInvalidScope)
	}
	botID, projectID := strings.TrimSpace(req.BotID), strings.TrimSpace(req.ProjectID)
	switch scope {
	case ScopeGlobal:
		botID, projectID = "", ""
	case ScopeBot:
		projectID = ""
		if err := validateBotID(botID); err != nil {
			return nil, err
		}
	case ScopeProject:
		botID = ""
		if err := validateProjectID(projectID); err != nil {
			return nil, err
		}
	}
	if req.Daily {
		return s.appendDailyEntry(ctx, scope, botID, projectID, req)
	}
	if id := strings.TrimSpace(req.ID); id != "" {
		return s.updateExistingItem(ctx, id, req)
	}
	title := DeriveTitle(req.Title, text)
	similar, _ := s.findSimilarScoped(ctx, scope, botID, projectID, title, text, 5)
	nowISO, shortID := s.now().UTC().Format(time.RFC3339), randomShortID(4)
	id := "mem_" + shortID
	memDir, err := s.memoryDir(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf("%s-%s.md", Slugify(title), shortID)
	absPath := filepath.Join(memDir, "items", fileName)
	relPath, _ := filepath.Rel(s.workspacesDir, absPath)
	relPath = filepath.ToSlash(relPath)
	conf := DefaultConfidence
	if req.Confidence != nil && *req.Confidence > 0 {
		conf = *req.Confidence
	}
	pin := req.Pin != nil && *req.Pin
	fm := Frontmatter{ID: id, Scope: scope, BotID: botID, ProjectID: projectID, Kind: NormalizeKind(req.Kind), Title: title, Status: NormalizeStatus(req.Status), Confidence: conf, Pin: pin, Explicit: req.Explicit, Tags: NormalizeTags(req.Tags), EvidenceCount: req.EvidenceCount, EvidenceBots: dedupeTrimmed(req.EvidenceBots, DreamMaxEvidenceEntries), EvidenceSessions: dedupeTrimmed(req.EvidenceSessions, DreamMaxEvidenceEntries), EvidenceDates: dedupeTrimmed(req.EvidenceDates, DreamMaxEvidenceEntries), LastConfirmedAt: strings.TrimSpace(req.LastConfirmedAt), CreatedAt: nowISO, UpdatedAt: nowISO, ValidFrom: strings.TrimSpace(req.ValidFrom), ValidUntil: strings.TrimSpace(req.ValidUntil), SourceSession: strings.TrimSpace(req.SourceSession), SourceAuthor: NormalizeAuthor(req.SourceAuthor), Why: strings.TrimSpace(req.Why)}
	if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, text)); err != nil {
		return nil, err
	}
	return &SaveResult{Item: itemFromFrontmatter(fm, relPath, text, OriginMemory), Created: true, Path: relPath, SimilarExisting: similar}, nil
}
func (s *Store) appendDailyEntry(ctx context.Context, scope, botID, projectID string, req SaveReq) (*SaveResult, error) {
	memDir, err := s.memoryDir(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	now, dateStr := s.now().UTC(), strings.TrimSpace(req.Date)
	if dateStr == "" {
		dateStr = now.Format("2006-01-02")
	}
	if !isSafeDateString(dateStr) {
		return nil, fmt.Errorf("%w: invalid daily date %q", ErrInvalidRequest, dateStr)
	}
	absPath := filepath.Join(memDir, "daily", dateStr+".md")
	relPath, _ := filepath.Rel(s.workspacesDir, absPath)
	relPath = filepath.ToSlash(relPath)
	heading := now.Format("15:04Z")
	if t := strings.TrimSpace(req.Title); t != "" {
		heading += " " + t
	}
	var entry strings.Builder
	entry.WriteString("## " + heading + "\n\n" + strings.TrimSpace(req.Text) + "\n")
	if tags := NormalizeTags(req.Tags); len(tags) > 0 {
		entry.WriteString("\nTags: #" + strings.Join(tags, " #") + "\n")
	}
	s.mu.Lock()
	var existing string
	if safeAbs, _, safeErr := s.resolveSafeReadPath(relPath, scope, botID, projectID); safeErr != nil {
		s.mu.Unlock()
		return nil, safeErr
	} else if raw, err := os.ReadFile(safeAbs); err == nil {
		existing = strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	next := fmt.Sprintf("# Daily Log %s\n\n%s", dateStr, entry.String())
	if strings.TrimSpace(existing) != "" {
		next = strings.TrimRight(existing, "\n") + "\n\n" + entry.String()
	}
	wErr := AtomicWriteFile(absPath, []byte(next), 0o644)
	if wErr == nil {
		wErr = s.syncSingleFileLocked(ctx, absPath)
	}
	s.mu.Unlock()
	if wErr != nil {
		return nil, wErr
	}
	nowISO := now.Format(time.RFC3339)
	return &SaveResult{Item: Item{ID: dailyDocID(scope, botID, projectID, dateStr), Path: relPath, Scope: scope, BotID: botID, ProjectID: projectID, Kind: KindEpisode, Title: "Daily log " + dateStr, Text: strings.TrimSpace(req.Text), Snippet: buildSnippet(req.Text, "", 240), Tags: NormalizeTags(req.Tags), Status: StatusActive, SourceAuthor: NormalizeAuthor(req.SourceAuthor), Origin: OriginDaily, CreatedAt: nowISO, UpdatedAt: nowISO}, Created: strings.TrimSpace(existing) == "", Path: relPath}, nil
}
func (s *Store) updateExistingItem(ctx context.Context, id string, req SaveReq) (*SaveResult, error) {
	absPath, relPath, fm, oldBody, err := s.loadItemByID(ctx, id)
	if err != nil {
		return nil, err
	}
	text := firstNonEmpty(strings.TrimSpace(req.Text), oldBody)
	if strings.TrimSpace(req.Title) != "" {
		fm.Title = DeriveTitle(req.Title, text)
	} else if fm.Title == "" {
		fm.Title = DeriveTitle("", text)
	}
	if strings.TrimSpace(req.Kind) != "" {
		fm.Kind = NormalizeKind(req.Kind)
	}
	if strings.TrimSpace(req.Why) != "" {
		fm.Why = strings.TrimSpace(req.Why)
	}
	if req.Tags != nil {
		fm.Tags = NormalizeTags(req.Tags)
	}
	if strings.TrimSpace(req.Status) != "" {
		fm.Status = NormalizeStatus(req.Status)
	}
	if req.Pin != nil {
		fm.Pin = *req.Pin
	}
	if req.Confidence != nil && *req.Confidence > 0 {
		fm.Confidence = *req.Confidence
	}
	if strings.TrimSpace(req.ValidFrom) != "" {
		fm.ValidFrom = strings.TrimSpace(req.ValidFrom)
	}
	if strings.TrimSpace(req.ValidUntil) != "" {
		fm.ValidUntil = strings.TrimSpace(req.ValidUntil)
	}
	if strings.TrimSpace(req.SourceSession) != "" {
		fm.SourceSession = strings.TrimSpace(req.SourceSession)
	}
	if strings.TrimSpace(req.SourceAuthor) != "" {
		fm.SourceAuthor = NormalizeAuthor(req.SourceAuthor)
	}
	fm.UpdatedAt = s.now().UTC().Format(time.RFC3339)
	if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, text)); err != nil {
		return nil, err
	}
	return &SaveResult{Item: itemFromFrontmatter(fm, relPath, text, OriginMemory), Created: false, Path: relPath}, nil
}
func (s *Store) Patch(ctx context.Context, id string, req PatchReq) (*Item, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidRequest)
	}
	checkMap := map[string]string{}
	if req.Title != nil {
		checkMap["title"] = *req.Title
	}
	if req.Text != nil {
		checkMap["text"] = *req.Text
	}
	if req.Why != nil {
		checkMap["why"] = *req.Why
	}
	if req.Tags != nil {
		checkMap["tags"] = strings.Join(*req.Tags, " ")
	}
	if err := CheckFields(checkMap); err != nil {
		return nil, err
	}
	absPath, relPath, fm, body, err := s.loadItemByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if req.Text != nil {
		if body = strings.TrimSpace(*req.Text); body == "" {
			return nil, fmt.Errorf("%w: memory text cannot be empty", ErrInvalidRequest)
		}
	}
	if req.Title != nil {
		fm.Title = DeriveTitle(*req.Title, body)
	}
	if req.Kind != nil {
		fm.Kind = NormalizeKind(*req.Kind)
	}
	if req.Tags != nil {
		fm.Tags = NormalizeTags(*req.Tags)
	}
	if req.Why != nil {
		fm.Why = strings.TrimSpace(*req.Why)
	}
	if req.Pin != nil {
		fm.Pin = *req.Pin
	}
	if req.Status != nil {
		fm.Status = NormalizeStatus(*req.Status)
	}
	if req.Confidence != nil && *req.Confidence > 0 {
		fm.Confidence = *req.Confidence
	}
	if req.ValidFrom != nil {
		fm.ValidFrom = strings.TrimSpace(*req.ValidFrom)
	}
	if req.ValidUntil != nil {
		fm.ValidUntil = strings.TrimSpace(*req.ValidUntil)
	}
	if req.SupersededBy != nil {
		fm.SupersededBy = strings.TrimSpace(*req.SupersededBy)
	}
	fm.UpdatedAt = s.now().UTC().Format(time.RFC3339)
	if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, body)); err != nil {
		return nil, err
	}
	it := itemFromFrontmatter(fm, relPath, body, OriginMemory)
	return &it, nil
}
func (s *Store) Forget(ctx context.Context, id string, opts ForgetOpts) (*ForgetResult, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidRequest)
	}
	absPath, relPath, fm, body, err := s.loadItemByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.forgetLoadedItem(ctx, absPath, relPath, fm, body, opts)
}
func (s *Store) forgetLoadedItem(ctx context.Context, absPath, relPath string, fm Frontmatter, body string, opts ForgetOpts) (*ForgetResult, error) {
	nowISO := s.now().UTC().Format(time.RFC3339)
	if opts.Dismiss && s.db != nil {
		ownerID := fm.BotID
		if fm.Scope == ScopeProject {
			ownerID = fm.ProjectID
		}
		fp, summary := Fingerprint(fm.Scope, ownerID, fm.Title, body), DeriveTitle(fm.Title, body)
		s.mu.Lock()
		_, _ = s.db.ExecContext(ctx, `
			INSERT OR REPLACE INTO memory_dismissed(fingerprint, scope, bot_id, summary, dismissed_at)
			VALUES (?, ?, ?, ?, ?)
		`, fp, fm.Scope, ownerID, summary, nowISO)
		s.mu.Unlock()
		s.invalidateDismissedCache()
	}
	if opts.HardDelete {
		s.mu.Lock()
		if err := os.Remove(absPath); err != nil && !os.IsNotExist(err) {
			s.mu.Unlock()
			return nil, err
		}
		if s.db != nil {
			_ = s.deleteDocFromIndexLocked(ctx, fm.ID)
			_, _ = s.db.ExecContext(ctx, `DELETE FROM memory_stats WHERE doc_id = ?`, fm.ID)
		}
		s.swapDiskCache(nil)
		s.mu.Unlock()
		return &ForgetResult{ID: fm.ID, Action: "deleted", Dismissed: opts.Dismiss, Path: relPath}, nil
	}
	fm.Status = StatusArchived
	if fm.ValidUntil = cmp.Or(fm.ValidUntil, nowISO); strings.TrimSpace(opts.SupersededBy) != "" {
		fm.SupersededBy = strings.TrimSpace(opts.SupersededBy)
	}
	fm.UpdatedAt = nowISO
	if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, body)); err != nil {
		return nil, err
	}
	return &ForgetResult{ID: fm.ID, Action: "archived", Dismissed: opts.Dismiss, Path: relPath}, nil
}
func (s *Store) writeAndSyncItem(ctx context.Context, absPath, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := AtomicWriteFile(absPath, []byte(content), 0o644); err != nil {
		return err
	}
	return s.syncSingleFileLocked(ctx, absPath)
}
