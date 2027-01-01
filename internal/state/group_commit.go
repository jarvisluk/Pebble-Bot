package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const defaultGroupCommitMaxBatch = 128

var errGroupCommitClosed = errors.New("state store closed")

type gcItem[Req, Res any] struct {
	req        Req
	res        Res
	err        error
	enqueuedAt time.Time
	done       chan struct{}
	handoff    chan struct{}
}

// groupCommitter coalesces concurrent synchronous writes into single SQLite
// transactions using leader-follower handoff.
//
// Properties:
//   - Zero background goroutines and zero shutdown races.
//   - Zero artificial sleep latency for sequential callers (commits immediately).
//   - True N-way batch commit when multiple writers overlap an active tx.
//   - 100% durable & read-your-own-writes: callers return only after commit.
type groupCommitter[Req, Res any] struct {
	mu       sync.Mutex
	closed   bool
	flushing bool
	pending  []*gcItem[Req, Res]
	idleCh   chan struct{}
	maxBatch int
	commit   func(batch []*gcItem[Req, Res])

	batches          atomic.Uint64
	items            atomic.Uint64
	maxBatchSize     atomic.Int64
	fallbacks        atomic.Uint64
	totalQueueWaitNs atomic.Int64
	maxQueueWaitNs   atomic.Int64
	maxCommitNs      atomic.Int64
}

func (g *groupCommitter[Req, Res]) stats() GroupCommitStats {
	if g == nil {
		return GroupCommitStats{}
	}
	batches := g.batches.Load()
	items := g.items.Load()
	totalWaitNs := g.totalQueueWaitNs.Load()
	var avgBatch, avgWaitMs float64
	if batches > 0 {
		avgBatch = float64(items) / float64(batches)
	}
	if items > 0 {
		avgWaitMs = float64(totalWaitNs) / float64(items) / float64(time.Millisecond)
	}
	return GroupCommitStats{
		Batches:          batches,
		Items:            items,
		MaxBatchSize:     g.maxBatchSize.Load(),
		AvgBatchSize:     avgBatch,
		Fallbacks:        g.fallbacks.Load(),
		TotalQueueWaitMs: totalWaitNs / int64(time.Millisecond),
		AvgQueueWaitMs:   avgWaitMs,
		MaxQueueWaitMs:   g.maxQueueWaitNs.Load() / int64(time.Millisecond),
		MaxCommitMs:      g.maxCommitNs.Load() / int64(time.Millisecond),
	}
}

func newGroupCommitter[Req, Res any](maxBatch int, commit func(batch []*gcItem[Req, Res])) *groupCommitter[Req, Res] {
	if maxBatch <= 0 {
		maxBatch = defaultGroupCommitMaxBatch
	}
	return &groupCommitter[Req, Res]{
		maxBatch: maxBatch,
		commit:   commit,
	}
}

func (g *groupCommitter[Req, Res]) submit(req Req) (Res, error) {
	it := &gcItem[Req, Res]{
		req:        req,
		enqueuedAt: time.Now(),
		done:       make(chan struct{}),
	}

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		var zero Res
		return zero, errGroupCommitClosed
	}
	if !g.flushing {
		g.flushing = true
		g.mu.Unlock()
		g.runAsLeader([]*gcItem[Req, Res]{it})
		return it.res, it.err
	}
	it.handoff = make(chan struct{}, 1)
	g.pending = append(g.pending, it)
	g.mu.Unlock()

	select {
	case <-it.done:
		return it.res, it.err
	case <-it.handoff:
		batch := g.takeNextBatch(it)
		if len(batch) > 0 {
			g.runAsLeader(batch)
		} else {
			g.releaseOrHandoff()
		}
		<-it.done
		return it.res, it.err
	}
}

func (g *groupCommitter[Req, Res]) takeNextBatch(fallback *gcItem[Req, Res]) []*gcItem[Req, Res] {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.pending) == 0 {
		return nil
	}
	// If this item was already drained by a previous leader, nothing to do.
	found := false
	for _, p := range g.pending {
		if p == fallback {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	n := len(g.pending)
	if n > g.maxBatch {
		n = g.maxBatch
	}
	batch := make([]*gcItem[Req, Res], n)
	copy(batch, g.pending[:n])
	remaining := copy(g.pending, g.pending[n:])
	clear(g.pending[remaining:])
	g.pending = g.pending[:remaining]
	return batch
}

func (g *groupCommitter[Req, Res]) runAsLeader(batch []*gcItem[Req, Res]) {
	commitStart := time.Now()
	if n := len(batch); n > 0 {
		g.batches.Add(1)
		g.items.Add(uint64(n))
		updateAtomicMaxInt64(&g.maxBatchSize, int64(n))
		var waitSum int64
		for _, it := range batch {
			if !it.enqueuedAt.IsZero() {
				if w := commitStart.Sub(it.enqueuedAt).Nanoseconds(); w > 0 {
					waitSum += w
					updateAtomicMaxInt64(&g.maxQueueWaitNs, w)
				}
			}
		}
		if waitSum > 0 {
			g.totalQueueWaitNs.Add(waitSum)
		}
	}
	g.commit(batch)
	updateAtomicMaxInt64(&g.maxCommitNs, time.Since(commitStart).Nanoseconds())
	for _, it := range batch {
		close(it.done)
	}
	g.releaseOrHandoff()
}

func (g *groupCommitter[Req, Res]) releaseOrHandoff() {
	g.mu.Lock()
	if len(g.pending) > 0 {
		next := g.pending[0]
		select {
		case next.handoff <- struct{}{}:
		default:
		}
		g.mu.Unlock()
		return
	}
	g.flushing = false
	if g.idleCh != nil {
		close(g.idleCh)
		g.idleCh = nil
	}
	g.mu.Unlock()
}

func (g *groupCommitter[Req, Res]) flush() {
	for {
		g.mu.Lock()
		if !g.flushing && len(g.pending) == 0 {
			g.mu.Unlock()
			return
		}
		if !g.flushing && len(g.pending) > 0 {
			g.flushing = true
			n := len(g.pending)
			if n > g.maxBatch {
				n = g.maxBatch
			}
			batch := make([]*gcItem[Req, Res], n)
			copy(batch, g.pending[:n])
			remaining := copy(g.pending, g.pending[n:])
			clear(g.pending[remaining:])
			g.pending = g.pending[:remaining]
			g.mu.Unlock()
			g.runAsLeader(batch)
			continue
		}
		if g.idleCh == nil {
			g.idleCh = make(chan struct{})
		}
		waitCh := g.idleCh
		g.mu.Unlock()
		<-waitCh
	}
}

func (g *groupCommitter[Req, Res]) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.flush()
}

type taskEventGCReq struct {
	taskID      string
	botID       string
	eventType   string
	payload     any
	payloadJSON string
	createdAt   string
}

func (s *Store) initGroupCommitters() {
	s.taskEventGC = newGroupCommitter(defaultGroupCommitMaxBatch, s.commitTaskEventBatch)
	s.turnTelemetryGC = newGroupCommitter(defaultGroupCommitMaxBatch, s.commitTurnTelemetryBatch)
}

func (s *Store) FlushPendingWrites() error {
	if s == nil {
		return nil
	}
	if s.taskEventGC != nil {
		s.taskEventGC.flush()
	}
	if s.turnTelemetryGC != nil {
		s.turnTelemetryGC.flush()
	}
	return nil
}

func (s *Store) commitTaskEventBatch(batch []*gcItem[taskEventGCReq, BotTaskEvent]) {
	if s == nil || s.db == nil {
		for _, it := range batch {
			it.err = errors.New("state store unavailable")
		}
		return
	}
	if len(batch) == 1 {
		it := batch[0]
		t0 := time.Now()
		res, err := s.execSingleTaskEvent(it.req)
		s.observeSQLiteOp("task_event_single", true, t0, err)
		if err != nil {
			it.err = err
			return
		}
		seq, _ := res.LastInsertId()
		it.res = BotTaskEvent{Seq: seq, TaskID: it.req.taskID, BotID: it.req.botID, EventType: it.req.eventType, Payload: it.req.payload, CreatedAt: it.req.createdAt}
		return
	}
	t0 := time.Now()
	_ = s.getLazyStmt(lazyStmtAppendBotTaskEvent)
	tx, err := s.db.Begin()
	if err != nil {
		s.observeSQLiteOp("task_event_batch_begin", true, t0, err)
		for _, it := range batch {
			it.err = err
		}
		return
	}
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
			_ = tx.Rollback()
			s.observeSQLiteOp("task_event_batch_prepare", true, t0, pErr)
			for _, it := range batch {
				it.err = pErr
			}
			return
		}
	}
	results := make([]BotTaskEvent, len(batch))
	for i, it := range batch {
		res, execErr := stmt.Exec(it.req.taskID, it.req.botID, it.req.eventType, it.req.payloadJSON, it.req.createdAt)
		if execErr != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			s.observeSQLiteOp("task_event_batch_exec", true, t0, execErr)
			if s.taskEventGC != nil {
				s.taskEventGC.fallbacks.Add(1)
			}
			s.commitTaskEventBatchFallback(batch)
			return
		}
		seq, _ := res.LastInsertId()
		results[i] = BotTaskEvent{Seq: seq, TaskID: it.req.taskID, BotID: it.req.botID, EventType: it.req.eventType, Payload: it.req.payload, CreatedAt: it.req.createdAt}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		s.observeSQLiteOp("task_event_batch_commit", true, t0, err)
		if s.taskEventGC != nil {
			s.taskEventGC.fallbacks.Add(1)
		}
		s.commitTaskEventBatchFallback(batch)
		return
	}
	s.observeSQLiteOp("task_event_batch", true, t0, nil)
	for i, it := range batch {
		it.res = results[i]
	}
}

func (s *Store) commitTaskEventBatchFallback(batch []*gcItem[taskEventGCReq, BotTaskEvent]) {
	for _, it := range batch {
		t0 := time.Now()
		res, err := s.execSingleTaskEvent(it.req)
		s.observeSQLiteOp("task_event_fallback", true, t0, err)
		if err != nil {
			it.err = err
			continue
		}
		seq, _ := res.LastInsertId()
		it.res = BotTaskEvent{Seq: seq, TaskID: it.req.taskID, BotID: it.req.botID, EventType: it.req.eventType, Payload: it.req.payload, CreatedAt: it.req.createdAt}
	}
}

func (s *Store) execSingleTaskEvent(req taskEventGCReq) (sql.Result, error) {
	if st := s.getLazyStmt(lazyStmtAppendBotTaskEvent); st != nil {
		return st.Exec(req.taskID, req.botID, req.eventType, req.payloadJSON, req.createdAt)
	}
	return s.db.Exec(`
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, req.taskID, req.botID, req.eventType, req.payloadJSON, req.createdAt)
}

func buildTaskEventGCReq(taskID, botID, eventType string, payload any) taskEventGCReq {
	payloadJSON := "{}"
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			payloadJSON = string(b)
		}
	}
	return taskEventGCReq{
		taskID:      taskID,
		botID:       botID,
		eventType:   eventType,
		payload:     payload,
		payloadJSON: payloadJSON,
		createdAt:   formatFixedUTC(time.Now()),
	}
}

func (s *Store) commitTurnTelemetryBatch(batch []*gcItem[TurnTelemetryRow, struct{}]) {
	if s == nil || s.db == nil {
		return
	}
	if len(batch) == 1 {
		it := batch[0]
		t0 := time.Now()
		args := turnTelemetryExecArgs(it.req)
		if st := s.getLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
			_, it.err = st.Exec(args...)
			s.observeSQLiteOp("turn_telemetry_single", true, t0, it.err)
			return
		}
		_, it.err = s.db.Exec(upsertTurnTelemetrySQL, args...)
		s.observeSQLiteOp("turn_telemetry_single", true, t0, it.err)
		return
	}
	t0 := time.Now()
	_ = s.getLazyStmt(lazyStmtUpsertTurnTelemetry)
	tx, err := s.db.Begin()
	if err != nil {
		s.observeSQLiteOp("turn_telemetry_batch_begin", true, t0, err)
		for _, it := range batch {
			it.err = err
		}
		return
	}
	var stmt *sql.Stmt
	if st := s.getCachedLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
		stmt = tx.Stmt(st)
	} else {
		var pErr error
		stmt, pErr = tx.Prepare(upsertTurnTelemetrySQL)
		if pErr != nil {
			_ = tx.Rollback()
			s.observeSQLiteOp("turn_telemetry_batch_prepare", true, t0, pErr)
			for _, it := range batch {
				it.err = pErr
			}
			return
		}
	}
	for _, it := range batch {
		if _, execErr := stmt.Exec(turnTelemetryExecArgs(it.req)...); execErr != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			s.observeSQLiteOp("turn_telemetry_batch_exec", true, t0, execErr)
			if s.turnTelemetryGC != nil {
				s.turnTelemetryGC.fallbacks.Add(1)
			}
			s.commitTurnTelemetryBatchFallback(batch)
			return
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		s.observeSQLiteOp("turn_telemetry_batch_commit", true, t0, err)
		if s.turnTelemetryGC != nil {
			s.turnTelemetryGC.fallbacks.Add(1)
		}
		s.commitTurnTelemetryBatchFallback(batch)
		return
	}
	s.observeSQLiteOp("turn_telemetry_batch", true, t0, nil)
}

func (s *Store) commitTurnTelemetryBatchFallback(batch []*gcItem[TurnTelemetryRow, struct{}]) {
	for _, it := range batch {
		t0 := time.Now()
		args := turnTelemetryExecArgs(it.req)
		if st := s.getLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
			_, it.err = st.Exec(args...)
			s.observeSQLiteOp("turn_telemetry_fallback", true, t0, it.err)
			continue
		}
		_, it.err = s.db.Exec(upsertTurnTelemetrySQL, args...)
		s.observeSQLiteOp("turn_telemetry_fallback", true, t0, it.err)
	}
}
