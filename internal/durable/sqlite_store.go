package durable

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const durableSchemaSQL = `
CREATE TABLE IF NOT EXISTS durable_leases (
  task_id     TEXT PRIMARY KEY,
  owner_peer  TEXT NOT NULL,
  epoch       INTEGER NOT NULL,
  active      INTEGER NOT NULL DEFAULT 1,
  acquired_at TEXT NOT NULL,
  expires_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS durable_steps (
  log_seq         INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id         TEXT NOT NULL,
  step_seq        INTEGER NOT NULL DEFAULT 0,
  event_kind      TEXT NOT NULL,
  step_kind       TEXT NOT NULL DEFAULT '',
  state           TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL DEFAULT '',
  lease_epoch     INTEGER NOT NULL DEFAULT 0,
  owner_peer      TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT NOT NULL DEFAULT '',
  payload_json    TEXT NOT NULL DEFAULT '',
  error_text      TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_durable_steps_task_seq
  ON durable_steps(task_id, log_seq ASC);
CREATE INDEX IF NOT EXISTS idx_durable_steps_task_step
  ON durable_steps(task_id, step_seq, event_kind);
`

const (
	defaultMaxCachedTasks  = 512
	defaultMaxTaskIDsCache = 2048
	defaultPruneBatchLimit = 500
)

type SQLiteOption func(*SQLiteStepStore)

func WithSQLiteClock(clock func() time.Time) SQLiteOption {
	return func(s *SQLiteStepStore) { zzIf(clock != nil, func() { s.clock = clock }) }
}

func WithSQLiteCacheLimits(maxCachedTasks, maxTaskIDsCache int) SQLiteOption {
	return func(s *SQLiteStepStore) {
		if maxCachedTasks > 0 {
			s.maxCachedTasks = maxCachedTasks
		}
		if maxTaskIDsCache > 0 {
			s.maxTaskIDsCache = maxTaskIDsCache
		}
	}
}

type cachedCompletedStep struct {
	res StepResult
	ok  bool
}

type lruOrder struct {
	ll    list.List
	index map[string]*list.Element
}

func (o *lruOrder) touch(key string) {
	if o.index == nil {
		o.index = make(map[string]*list.Element)
	}
	if el, ok := o.index[key]; ok {
		o.ll.MoveToBack(el)
		return
	}
	o.index[key] = o.ll.PushBack(key)
}

func (o *lruOrder) remove(key string) {
	if o.index == nil {
		return
	}
	if el, ok := o.index[key]; ok {
		o.ll.Remove(el)
		delete(o.index, key)
	}
}

func (o *lruOrder) evictOldest() (string, bool) {
	el := o.ll.Front()
	if el == nil {
		return "", false
	}
	key := el.Value.(string)
	o.ll.Remove(el)
	delete(o.index, key)
	return key, true
}

func (o *lruOrder) reset() {
	o.ll.Init()
	o.index = nil
}

type SQLiteStepStore struct {
	db                    *sql.DB
	conn                  *sql.Conn
	isMemory              bool
	dbMu                  sync.Mutex // guards conn, prepared statements, and DB transactions
	cacheMu               sync.Mutex // guards in-memory caches; lock order is strictly dbMu -> cacheMu
	busyRetries           atomic.Int64
	clock                 func() time.Time
	stmtCurrentLease      *sql.Stmt
	stmtLoadCompletedStep *sql.Stmt
	stmtLoadSteps         *sql.Stmt
	stmtInsertLease       *sql.Stmt
	stmtUpdateLease       *sql.Stmt
	stmtRenewLease        *sql.Stmt
	stmtReleaseLease      *sql.Stmt
	stmtInsertStep        *sql.Stmt
	stmtListTaskIDs       *sql.Stmt
	stepsCache            map[string][]StepRecord
	stepsCacheOrder       lruOrder
	completedCache        map[string]map[uint64]cachedCompletedStep
	completedCacheOrder   lruOrder
	taskIDsCache          []string
	taskIDsValid          bool
	knownTaskIDs          map[string]struct{}
	maxCachedTasks        int
	maxTaskIDsCache       int
}

// BusyRetries returns the total number of SQLITE_BUSY retries attempted by beginImmediateLocked.
func (s *SQLiteStepStore) BusyRetries() int64 {
	if s == nil {
		return 0
	}
	return s.busyRetries.Load()
}

func cloneStepRecordSlice(in []StepRecord) []StepRecord {
	if len(in) == 0 {
		return nil
	}
	totalBytes := 0
	for i := range in {
		totalBytes += len(in[i].Payload)
	}
	out := make([]StepRecord, len(in))
	copy(out, in)
	if totalBytes > 0 {
		slab := make([]byte, totalBytes)
		off := 0
		for i := range out {
			if n := len(in[i].Payload); n > 0 {
				copy(slab[off:off+n], in[i].Payload)
				out[i].Payload = json.RawMessage(slab[off : off+n])
				off += n
			}
		}
	}
	return out
}

func cloneStepResult(r StepResult) StepResult {
	if len(r.Output) > 0 {
		cp := make(json.RawMessage, len(r.Output))
		copy(cp, r.Output)
		r.Output = cp
	}
	return r
}

func (s *SQLiteStepStore) cachedTaskLimit() int {
	if s.maxCachedTasks > 0 {
		return s.maxCachedTasks
	}
	return defaultMaxCachedTasks
}

func (s *SQLiteStepStore) taskIDsCacheLimit() int {
	if s.maxTaskIDsCache > 0 {
		return s.maxTaskIDsCache
	}
	return defaultMaxTaskIDsCache
}

func (s *SQLiteStepStore) putStepsCacheLocked(taskID string, steps []StepRecord) {
	if s.stepsCache == nil {
		s.stepsCache = make(map[string][]StepRecord)
	}
	s.stepsCache[taskID] = steps
	s.stepsCacheOrder.touch(taskID)
	limit := s.cachedTaskLimit()
	for len(s.stepsCache) > limit {
		evictID, ok := s.stepsCacheOrder.evictOldest()
		if !ok {
			break
		}
		delete(s.stepsCache, evictID)
	}
}

func (s *SQLiteStepStore) putCompletedCacheLocked(taskID string, stepSeq uint64, entry cachedCompletedStep) {
	if s.completedCache == nil {
		s.completedCache = make(map[string]map[uint64]cachedCompletedStep)
	}
	bySeq := s.completedCache[taskID]
	if bySeq == nil {
		bySeq = make(map[uint64]cachedCompletedStep)
		s.completedCache[taskID] = bySeq
	}
	bySeq[stepSeq] = entry
	s.completedCacheOrder.touch(taskID)
	limit := s.cachedTaskLimit()
	for len(s.completedCache) > limit {
		evictID, ok := s.completedCacheOrder.evictOldest()
		if !ok {
			break
		}
		delete(s.completedCache, evictID)
	}
}

func (s *SQLiteStepStore) applyAppendedStepCacheLocked(record StepRecord, logSeq int64, logSeqOK bool, createdAt time.Time) {
	if s.stepsCache != nil {
		if cached, hit := s.stepsCache[record.TaskID]; hit {
			if logSeqOK {
				rec := record
				rec.LogSeq = uint64(logSeq)
				rec.CreatedAt = createdAt
				if len(record.Payload) > 0 {
					cp := make(json.RawMessage, len(record.Payload))
					copy(cp, record.Payload)
					rec.Payload = cp
				}
				s.putStepsCacheLocked(record.TaskID, append(cached, rec))
			} else {
				delete(s.stepsCache, record.TaskID)
				s.stepsCacheOrder.remove(record.TaskID)
			}
		}
	}
	if record.EventKind == EventStepCompleted && s.completedCache != nil {
		if bySeq := s.completedCache[record.TaskID]; bySeq != nil {
			status := record.Status
			zzIf(status == "", func() { status = zzPick(record.Error != "", StepStatusFailed, StepStatusDone) })
			res := StepResult{
				TaskID:     record.TaskID,
				StepSeq:    record.StepSeq,
				Kind:       record.StepKind,
				Status:     status,
				Output:     record.Payload,
				Error:      record.Error,
				Replayed:   true,
				LeaseEpoch: record.LeaseEpoch,
			}
			s.putCompletedCacheLocked(record.TaskID, record.StepSeq, cachedCompletedStep{res: cloneStepResult(res), ok: true})
		}
	}
	if s.taskIDsValid {
		if _, known := s.knownTaskIDs[record.TaskID]; !known {
			if len(s.taskIDsCache) >= s.taskIDsCacheLimit() {
				s.taskIDsValid = false
				s.taskIDsCache = nil
				s.knownTaskIDs = nil
			} else {
				if s.knownTaskIDs == nil {
					s.knownTaskIDs = make(map[string]struct{}, 1)
				}
				s.knownTaskIDs[record.TaskID] = struct{}{}
				s.taskIDsCache = append(s.taskIDsCache, record.TaskID)
			}
		}
	}
}

var _ StepLog = (*SQLiteStepStore)(nil)
var _ LeaseFencer = (*SQLiteStepStore)(nil)
var _ completedStepLoader = (*SQLiteStepStore)(nil)
var _ readOnlyStepsLoader = (*SQLiteStepStore)(nil)

func OpenSQLiteStepStore(dbPath string, opts ...SQLiteOption) (*SQLiteStepStore, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, fmt.Errorf("sqlite db path is required")
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create durable sqlite dir for %s: %w", dbPath, err)
		}
	}
	dsn, err := buildSQLiteDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("build durable sqlite dsn for %s: %w", dbPath, err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open durable sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping durable sqlite %s: %w", dbPath, err)
	}
	if _, err := db.Exec(durableSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init durable sqlite schema: %w", err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("acquire durable sqlite conn: %w", err)
	}
	s := &SQLiteStepStore{
		db:              db,
		conn:            conn,
		isMemory:        dbPath == ":memory:",
		clock:           func() time.Time { return time.Now().UTC() },
		maxCachedTasks:  defaultMaxCachedTasks,
		maxTaskIDsCache: defaultMaxTaskIDsCache,
	}
	for _, opt := range opts {
		zzIf(opt != nil, func() { opt(s) })
	}
	if err := s.prepareStatements(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}
func (s *SQLiteStepStore) prepareStatements() error {
	ctx := context.Background()
	var err error
	if s.stmtCurrentLease, err = s.conn.PrepareContext(ctx, `SELECT task_id, owner_peer, epoch, active, acquired_at, expires_at FROM durable_leases WHERE task_id = ?`); err != nil {
		return fmt.Errorf("prepare current lease stmt: %w", err)
	}
	if s.stmtLoadCompletedStep, err = s.conn.PrepareContext(ctx, `SELECT step_kind, status, lease_epoch, payload_json, error_text FROM durable_steps WHERE task_id = ? AND step_seq = ? AND event_kind = ? ORDER BY log_seq DESC LIMIT 1`); err != nil {
		return fmt.Errorf("prepare completed step stmt: %w", err)
	}
	if s.stmtLoadSteps, err = s.conn.PrepareContext(ctx, `SELECT log_seq, task_id, step_seq, event_kind, step_kind, state, status, lease_epoch, owner_peer, idempotency_key, payload_json, error_text, created_at FROM durable_steps WHERE task_id = ? ORDER BY log_seq ASC`); err != nil {
		return fmt.Errorf("prepare load steps stmt: %w", err)
	}
	if s.stmtInsertLease, err = s.conn.PrepareContext(ctx, `INSERT INTO durable_leases (task_id, owner_peer, epoch, active, acquired_at, expires_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?)`); err != nil {
		return fmt.Errorf("prepare insert lease stmt: %w", err)
	}
	if s.stmtUpdateLease, err = s.conn.PrepareContext(ctx, `UPDATE durable_leases SET owner_peer = ?, epoch = ?, active = 1, acquired_at = ?, expires_at = ?, updated_at = ? WHERE task_id = ?`); err != nil {
		return fmt.Errorf("prepare update lease stmt: %w", err)
	}
	if s.stmtRenewLease, err = s.conn.PrepareContext(ctx, `UPDATE durable_leases SET expires_at = ?, updated_at = ? WHERE task_id = ? AND epoch = ? AND active = 1`); err != nil {
		return fmt.Errorf("prepare renew lease stmt: %w", err)
	}
	if s.stmtReleaseLease, err = s.conn.PrepareContext(ctx, `UPDATE durable_leases SET active = 0, updated_at = ? WHERE task_id = ? AND epoch = ?`); err != nil {
		return fmt.Errorf("prepare release lease stmt: %w", err)
	}
	if s.stmtInsertStep, err = s.conn.PrepareContext(ctx, `INSERT INTO durable_steps (task_id, step_seq, event_kind, step_kind, state, status, lease_epoch, owner_peer, idempotency_key, payload_json, error_text, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`); err != nil {
		return fmt.Errorf("prepare insert step stmt: %w", err)
	}
	if s.stmtListTaskIDs, err = s.conn.PrepareContext(ctx, `SELECT task_id FROM durable_steps GROUP BY task_id ORDER BY MIN(log_seq) ASC`); err != nil {
		return fmt.Errorf("prepare list task ids stmt: %w", err)
	}
	return nil
}
func (s *SQLiteStepStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	s.cacheMu.Lock()
	s.stepsCache = nil
	s.stepsCacheOrder.reset()
	s.completedCache = nil
	s.completedCacheOrder.reset()
	s.taskIDsCache = nil
	s.taskIDsValid = false
	s.knownTaskIDs = nil
	s.cacheMu.Unlock()
	for _, st := range []*sql.Stmt{
		s.stmtCurrentLease,
		s.stmtLoadCompletedStep,
		s.stmtLoadSteps,
		s.stmtInsertLease,
		s.stmtUpdateLease,
		s.stmtRenewLease,
		s.stmtReleaseLease,
		s.stmtInsertStep,
		s.stmtListTaskIDs,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
	return s.db.Close()
}
func (s *SQLiteStepStore) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}
func buildSQLiteDSN(dbPath string) (string, error) {
	if dbPath == ":memory:" {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=foreign_keys(ON)&_pragma=cache_size(-8000)", nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	zzIf(!strings.HasPrefix(slash, "/"), func() { slash = "/" + slash })
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=foreign_keys(ON)&_pragma=cache_size(-8000)&_pragma=wal_autocheckpoint(2000)"}
	return u.String(), nil
}
func isSQLiteBusyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}
func (s *SQLiteStepStore) beginImmediateLocked(ctx context.Context) error {
	var beginErr error
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for attempt := 0; attempt < 25; attempt++ {
		if _, beginErr = s.conn.ExecContext(ctx, "BEGIN IMMEDIATE"); beginErr == nil {
			return nil
		}
		if !isSQLiteBusyErr(beginErr) || ctx.Err() != nil {
			return beginErr
		}
		s.busyRetries.Add(1)
		wait := time.Duration(attempt+1) * 5 * time.Millisecond
		if timer == nil {
			timer = time.NewTimer(wait)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return beginErr
}
func (s *SQLiteStepStore) withImmediateTx(ctx context.Context, fn func() error, onCommit ...func()) error {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = s.conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if err := s.beginImmediateLocked(ctx); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	if _, err := s.conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	for _, hook := range onCommit {
		if hook != nil {
			hook()
		}
	}
	return nil
}
func (s *SQLiteStepStore) queryLeaseLocked(ctx context.Context, taskID string) (Lease, bool, error) {
	var l Lease
	var activeInt int
	var acqStr, expStr string
	var epochInt64 int64
	err := s.stmtCurrentLease.QueryRowContext(ctx, taskID).Scan(&l.TaskID, &l.OwnerPeer, &epochInt64, &activeInt, &acqStr, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	l.Epoch, l.Active = uint64(epochInt64), activeInt != 0
	l.AcquiredAt = parseTimeUTC(acqStr)
	l.ExpiresAt = parseTimeUTC(expStr)
	return l, true, nil
}
func (s *SQLiteStepStore) CurrentLease(ctx context.Context, taskID string) (Lease, bool, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return Lease{}, false, fmt.Errorf("task id is required")
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	return s.queryLeaseLocked(ctx, taskID)
}
func (s *SQLiteStepStore) AcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, false)
}
func (s *SQLiteStepStore) ForceAcquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration) (Lease, error) {
	return s.acquireLease(ctx, taskID, ownerPeer, ttl, true)
}
func (s *SQLiteStepStore) acquireLease(ctx context.Context, taskID, ownerPeer string, ttl time.Duration, force bool) (Lease, error) {
	taskID, ownerPeer = strings.TrimSpace(taskID), strings.TrimSpace(ownerPeer)
	if taskID == "" {
		return Lease{}, fmt.Errorf("task id is required")
	}
	if ownerPeer == "" {
		return Lease{}, fmt.Errorf("owner peer is required")
	}
	zzIf(ttl <= 0, func() { ttl = DefaultLeaseTTL })
	var acquired Lease
	if err := s.withImmediateTx(ctx, func() error {
		now := s.now()
		cur, exists, err := s.queryLeaseLocked(ctx, taskID)
		if err != nil {
			return err
		}
		if exists && !force && cur.Active && now.Before(cur.ExpiresAt) {
			return fmt.Errorf("%w: task %q held by %q (epoch %d)", ErrLeaseHeld, taskID, cur.OwnerPeer, cur.Epoch)
		}
		nextEpoch := uint64(1)
		zzIf(exists, func() { nextEpoch = cur.Epoch + 1 })
		expiresAt, nowStr := now.Add(ttl), formatTimeUTC(now)
		if expStr := formatTimeUTC(expiresAt); !exists {
			_, err = s.stmtInsertLease.ExecContext(ctx, taskID, ownerPeer, int64(nextEpoch), nowStr, expStr, nowStr)
		} else {
			_, err = s.stmtUpdateLease.ExecContext(ctx, ownerPeer, int64(nextEpoch), nowStr, expStr, nowStr, taskID)
		}
		if err != nil {
			return err
		}
		acquired = Lease{TaskID: taskID, OwnerPeer: ownerPeer, Epoch: nextEpoch, AcquiredAt: now, ExpiresAt: expiresAt, Active: true}
		return nil
	}); err != nil {
		return Lease{}, err
	}
	return acquired, nil
}
func (s *SQLiteStepStore) RenewLease(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error) {
	taskID := strings.TrimSpace(lease.TaskID)
	if taskID == "" || lease.Epoch == 0 {
		return Lease{}, fmt.Errorf("%w: invalid lease", ErrStaleLease)
	}
	zzIf(ttl <= 0, func() { ttl = DefaultLeaseTTL })
	var renewed Lease
	if err := s.withImmediateTx(ctx, func() error {
		now := s.now()
		cur, exists, err := s.queryLeaseLocked(ctx, taskID)
		if err != nil {
			return err
		}
		if !exists || cur.Epoch != lease.Epoch || !cur.Active || !now.Before(cur.ExpiresAt) || (lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
			return fmt.Errorf("%w: cannot renew task %q epoch %d (current epoch %d, active=%v)", ErrStaleLease, taskID, lease.Epoch, cur.Epoch, cur.Active)
		}
		newExp, nowStr := now.Add(ttl), formatTimeUTC(now)
		expStr := formatTimeUTC(newExp)
		if _, err := s.stmtRenewLease.ExecContext(ctx, expStr, nowStr, taskID, int64(lease.Epoch)); err != nil {
			return err
		}
		renewed = cur
		renewed.ExpiresAt, renewed.Active = newExp, true
		return nil
	}); err != nil {
		return Lease{}, err
	}
	return renewed, nil
}
func (s *SQLiteStepStore) ReleaseLease(ctx context.Context, lease Lease) error {
	taskID := strings.TrimSpace(lease.TaskID)
	if taskID == "" || lease.Epoch == 0 {
		return fmt.Errorf("%w: invalid lease", ErrStaleLease)
	}
	return s.withImmediateTx(ctx, func() error {
		now := s.now()
		cur, exists, err := s.queryLeaseLocked(ctx, taskID)
		if err != nil {
			return err
		}
		if !exists || cur.Epoch != lease.Epoch || (lease.OwnerPeer != "" && cur.OwnerPeer != lease.OwnerPeer) {
			return fmt.Errorf("%w: cannot release task %q epoch %d (current epoch %d)", ErrStaleLease, taskID, lease.Epoch, cur.Epoch)
		}
		if !cur.Active {
			return nil
		}
		_, err = s.stmtReleaseLease.ExecContext(ctx, formatTimeUTC(now), taskID, int64(lease.Epoch))
		return err
	})
}
func (s *SQLiteStepStore) AppendStep(ctx context.Context, record StepRecord) error {
	if record.TaskID = strings.TrimSpace(record.TaskID); record.TaskID == "" {
		return fmt.Errorf("task id is required")
	}
	if record.EventKind == "" {
		return fmt.Errorf("event kind is required")
	}
	var (
		logSeq    int64
		logSeqOK  bool
		createdAt time.Time
	)
	return s.withImmediateTx(ctx, func() error {
		now := s.now()
		cur, exists, err := s.queryLeaseLocked(ctx, record.TaskID)
		if err != nil {
			return err
		}
		if !exists {
			if record.LeaseEpoch != 0 {
				return fmt.Errorf("%w: task %q has no lease for epoch %d", ErrStaleLease, record.TaskID, record.LeaseEpoch)
			}
		} else {
			if record.LeaseEpoch != cur.Epoch {
				return fmt.Errorf("%w: task %q write epoch %d != current epoch %d", ErrStaleLease, record.TaskID, record.LeaseEpoch, cur.Epoch)
			}
			if !cur.Active {
				return fmt.Errorf("%w: task %q lease epoch %d is no longer active", ErrStaleLease, record.TaskID, record.LeaseEpoch)
			}
			if !now.Before(cur.ExpiresAt) {
				return fmt.Errorf("%w: task %q lease epoch %d has expired", ErrStaleLease, record.TaskID, record.LeaseEpoch)
			}
			if record.OwnerPeer != "" && cur.OwnerPeer != "" && record.OwnerPeer != cur.OwnerPeer {
				return fmt.Errorf("%w: task %q write owner %q != lease owner %q", ErrStaleLease, record.TaskID, record.OwnerPeer, cur.OwnerPeer)
			}
		}
		createdAt = record.CreatedAt
		zzIf(createdAt.IsZero(), func() { createdAt = now })
		res, err := s.stmtInsertStep.ExecContext(
			ctx,
			record.TaskID, int64(record.StepSeq), string(record.EventKind), record.StepKind, string(record.State), string(record.Status), int64(record.LeaseEpoch), record.OwnerPeer, record.IdempotencyKey, string(record.Payload), record.Error, formatTimeUTC(createdAt),
		)
		if err != nil {
			return err
		}
		id, idErr := res.LastInsertId()
		logSeq = id
		logSeqOK = idErr == nil && id > 0
		return nil
	}, func() {
		s.cacheMu.Lock()
		s.applyAppendedStepCacheLocked(record, logSeq, logSeqOK, createdAt)
		s.cacheMu.Unlock()
	})
}
func (s *SQLiteStepStore) LoadCompletedStep(ctx context.Context, taskID string, stepSeq uint64) (StepResult, bool, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return StepResult{}, false, fmt.Errorf("task id is required")
	}
	s.cacheMu.Lock()
	if bySeq := s.completedCache[taskID]; bySeq != nil {
		if entry, hit := bySeq[stepSeq]; hit {
			s.completedCacheOrder.touch(taskID)
			if !entry.ok {
				s.cacheMu.Unlock()
				return StepResult{}, false, nil
			}
			res := cloneStepResult(entry.res)
			s.cacheMu.Unlock()
			return res, true, nil
		}
	}
	s.cacheMu.Unlock()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	var stepKind, statusStr, payloadStr, errText string
	var leaseEpoch int64
	err := s.stmtLoadCompletedStep.QueryRowContext(ctx, taskID, int64(stepSeq), string(EventStepCompleted)).Scan(&stepKind, &statusStr, &leaseEpoch, &payloadStr, &errText)
	if errors.Is(err, sql.ErrNoRows) {
		s.cacheMu.Lock()
		s.putCompletedCacheLocked(taskID, stepSeq, cachedCompletedStep{})
		s.cacheMu.Unlock()
		return StepResult{}, false, nil
	}
	if err != nil {
		return StepResult{}, false, err
	}
	status := StepStatus(statusStr)
	zzIf(status == "", func() { status = zzPick(errText != "", StepStatusFailed, StepStatusDone) })
	var out json.RawMessage
	if payloadStr != "" {
		out = json.RawMessage(payloadStr)
	}
	res := StepResult{
		TaskID:     taskID,
		StepSeq:    stepSeq,
		Kind:       stepKind,
		Status:     status,
		Output:     out,
		Error:      errText,
		Replayed:   true,
		LeaseEpoch: uint64(leaseEpoch),
	}
	s.cacheMu.Lock()
	s.putCompletedCacheLocked(taskID, stepSeq, cachedCompletedStep{res: cloneStepResult(res), ok: true})
	s.cacheMu.Unlock()
	return res, true, nil
}
func (s *SQLiteStepStore) loadStepsFromDBLocked(ctx context.Context, taskID string) ([]StepRecord, error) {
	rows, err := s.stmtLoadSteps.QueryContext(ctx, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StepRecord
	for rows.Next() {
		var rec StepRecord
		var logSeq, stepSeq int64
		var eventKind, stateStr, statusStr string
		var leaseEpoch int64
		var payloadStr, createdStr string
		if err := rows.Scan(&logSeq, &rec.TaskID, &stepSeq, &eventKind, &rec.StepKind, &stateStr, &statusStr, &leaseEpoch, &rec.OwnerPeer, &rec.IdempotencyKey, &payloadStr, &rec.Error, &createdStr); err != nil {
			return nil, err
		}
		rec.LogSeq, rec.StepSeq = uint64(logSeq), uint64(stepSeq)
		rec.EventKind = EventKind(eventKind)
		rec.State = TaskState(stateStr)
		rec.Status = StepStatus(statusStr)
		rec.LeaseEpoch = uint64(leaseEpoch)
		zzIf(payloadStr != "", func() { rec.Payload = json.RawMessage(payloadStr) })
		rec.CreatedAt = parseTimeUTC(createdStr)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *SQLiteStepStore) LoadSteps(ctx context.Context, taskID string) ([]StepRecord, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	s.cacheMu.Lock()
	if cached, hit := s.stepsCache[taskID]; hit {
		s.stepsCacheOrder.touch(taskID)
		cp := cloneStepRecordSlice(cached)
		s.cacheMu.Unlock()
		return cp, nil
	}
	s.cacheMu.Unlock()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	out, err := s.loadStepsFromDBLocked(ctx, taskID)
	if err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	s.putStepsCacheLocked(taskID, cloneStepRecordSlice(out))
	s.cacheMu.Unlock()
	return out, nil
}

// LoadStepsReadOnly returns an immutable snapshot view of the cached step slice
// without deep copying. Callers MUST NOT mutate the returned slice or any
// StepRecord.Payload bytes; use LoadSteps when mutation safety is required.
func (s *SQLiteStepStore) LoadStepsReadOnly(ctx context.Context, taskID string) ([]StepRecord, error) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, fmt.Errorf("task id is required")
	}
	s.cacheMu.Lock()
	if cached, hit := s.stepsCache[taskID]; hit {
		s.stepsCacheOrder.touch(taskID)
		view := cached[:len(cached):len(cached)]
		s.cacheMu.Unlock()
		return view, nil
	}
	s.cacheMu.Unlock()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	out, err := s.loadStepsFromDBLocked(ctx, taskID)
	if err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	s.putStepsCacheLocked(taskID, out)
	s.cacheMu.Unlock()
	return out[:len(out):len(out)], nil
}

func (s *SQLiteStepStore) loadStepsReadOnly(ctx context.Context, taskID string) ([]StepRecord, error) {
	return s.LoadStepsReadOnly(ctx, taskID)
}
func (s *SQLiteStepStore) ListTaskIDs(ctx context.Context) ([]string, error) {
	s.cacheMu.Lock()
	if s.taskIDsValid {
		if len(s.taskIDsCache) == 0 {
			s.cacheMu.Unlock()
			return nil, nil
		}
		cp := make([]string, len(s.taskIDsCache))
		copy(cp, s.taskIDsCache)
		s.cacheMu.Unlock()
		return cp, nil
	}
	s.cacheMu.Unlock()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	rows, err := s.stmtListTaskIDs.QueryContext(ctx)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	if len(ids) <= s.taskIDsCacheLimit() {
		known := make(map[string]struct{}, len(ids))
		cp := make([]string, len(ids))
		copy(cp, ids)
		for _, id := range ids {
			known[id] = struct{}{}
		}
		s.taskIDsCache = cp
		s.knownTaskIDs = known
		s.taskIDsValid = true
	} else {
		s.taskIDsCache = nil
		s.knownTaskIDs = nil
		s.taskIDsValid = false
	}
	s.cacheMu.Unlock()
	return ids, nil
}

// PruneTerminalRecords deletes up to limit expired terminal task histories from
// durable_steps and up to limit expired/inactive rows from durable_leases older
// than cutoff, invalidates affected caches, and executes PRAGMA wal_checkpoint(PASSIVE)
// on file-backed stores.
func (s *SQLiteStepStore) PruneTerminalRecords(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if cutoff.IsZero() {
		return 0, nil
	}
	if limit <= 0 {
		limit = defaultPruneBatchLimit
	}
	cutoffStr := formatTimeUTC(cutoff.UTC())
	var totalDeleted int64
	var prunedTaskIDs []string

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	nowStr := formatTimeUTC(s.now())
	committed := false
	defer func() {
		if !committed {
			_, _ = s.conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if err := s.beginImmediateLocked(ctx); err != nil {
		return 0, err
	}

	rows, err := s.conn.QueryContext(ctx, `
		SELECT s.task_id
		FROM durable_steps s
		WHERE s.event_kind = ?
		  AND s.state IN (?, ?, ?)
		  AND s.log_seq = (
			SELECT MAX(s2.log_seq)
			FROM durable_steps s2
			WHERE s2.task_id = s.task_id
			  AND s2.event_kind = ?
		  )
		  AND s.created_at < ?
		  AND NOT EXISTS (
			SELECT 1 FROM durable_leases l
			WHERE l.task_id = s.task_id
			  AND l.active = 1
			  AND l.expires_at >= ?
		  )
		ORDER BY s.log_seq ASC
		LIMIT ?
	`, string(EventTaskStateChanged), string(StateCompleted), string(StateFailed), string(StateCancelled), string(EventTaskStateChanged), cutoffStr, nowStr, limit)
	if err != nil {
		return 0, fmt.Errorf("select expired terminal durable tasks: %w", err)
	}
	for rows.Next() {
		var tid string
		if err := rows.Scan(&tid); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan expired terminal durable task: %w", err)
		}
		prunedTaskIDs = append(prunedTaskIDs, tid)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("iterate expired terminal durable tasks: %w", err)
	}
	_ = rows.Close()

	const pruneDeleteChunkSize = 64
	for start := 0; start < len(prunedTaskIDs); start += pruneDeleteChunkSize {
		end := start + pruneDeleteChunkSize
		if end > len(prunedTaskIDs) {
			end = len(prunedTaskIDs)
		}
		chunk := prunedTaskIDs[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]

		stepArgs := make([]any, len(chunk))
		leaseArgs := make([]any, len(chunk)+1)
		for i, tid := range chunk {
			stepArgs[i] = tid
			leaseArgs[i] = tid
		}
		leaseArgs[len(chunk)] = nowStr

		res, err := s.conn.ExecContext(ctx, `DELETE FROM durable_steps WHERE task_id IN (`+placeholders+`)`, stepArgs...)
		if err != nil {
			return 0, fmt.Errorf("delete durable_steps batch: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			totalDeleted += n
		}
		if res, err := s.conn.ExecContext(ctx, `DELETE FROM durable_leases WHERE task_id IN (`+placeholders+`) AND (active = 0 OR expires_at < ?)`, leaseArgs...); err != nil {
			return 0, fmt.Errorf("delete durable_leases batch: %w", err)
		} else if n, _ := res.RowsAffected(); n > 0 {
			totalDeleted += n
		}
	}

	res, err := s.conn.ExecContext(ctx, `
		DELETE FROM durable_leases
		WHERE task_id IN (
			SELECT task_id FROM durable_leases
			WHERE (active = 0 OR expires_at < ?)
			  AND updated_at < ?
			ORDER BY updated_at ASC
			LIMIT ?
		)
	`, nowStr, cutoffStr, limit)
	if err != nil {
		return 0, fmt.Errorf("prune expired durable_leases: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		totalDeleted += n
	}

	if _, err := s.conn.ExecContext(ctx, "COMMIT"); err != nil {
		return 0, fmt.Errorf("commit durable prune tx: %w", err)
	}
	committed = true

	if len(prunedTaskIDs) > 0 {
		s.cacheMu.Lock()
		for _, tid := range prunedTaskIDs {
			delete(s.stepsCache, tid)
			s.stepsCacheOrder.remove(tid)
			delete(s.completedCache, tid)
			s.completedCacheOrder.remove(tid)
		}
		s.taskIDsValid = false
		s.taskIDsCache = nil
		s.knownTaskIDs = nil
		s.cacheMu.Unlock()
	}

	if !s.isMemory {
		_, _ = s.conn.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	}
	return totalDeleted, nil
}
