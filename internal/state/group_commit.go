package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const defaultGroupCommitMaxBatch = 128

var errGroupCommitClosed = errors.New("state store closed")

type gcItem[Req, Res any] struct {
	req     Req
	res     Res
	err     error
	done    chan struct{}
	handoff chan struct{}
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
		req:  req,
		done: make(chan struct{}),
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
	g.commit(batch)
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
		res, err := s.execSingleTaskEvent(it.req)
		if err != nil {
			it.err = err
			return
		}
		seq, _ := res.LastInsertId()
		it.res = BotTaskEvent{Seq: seq, TaskID: it.req.taskID, BotID: it.req.botID, EventType: it.req.eventType, Payload: it.req.payload, CreatedAt: it.req.createdAt}
		return
	}
	_ = s.getLazyStmt(lazyStmtAppendBotTaskEvent)
	tx, err := s.db.Begin()
	if err != nil {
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
			s.commitTaskEventBatchFallback(batch)
			return
		}
		seq, _ := res.LastInsertId()
		results[i] = BotTaskEvent{Seq: seq, TaskID: it.req.taskID, BotID: it.req.botID, EventType: it.req.eventType, Payload: it.req.payload, CreatedAt: it.req.createdAt}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		s.commitTaskEventBatchFallback(batch)
		return
	}
	for i, it := range batch {
		it.res = results[i]
	}
}

func (s *Store) commitTaskEventBatchFallback(batch []*gcItem[taskEventGCReq, BotTaskEvent]) {
	for _, it := range batch {
		res, err := s.execSingleTaskEvent(it.req)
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
		args := turnTelemetryExecArgs(it.req)
		if st := s.getLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
			_, it.err = st.Exec(args...)
			return
		}
		_, it.err = s.db.Exec(upsertTurnTelemetrySQL, args...)
		return
	}
	_ = s.getLazyStmt(lazyStmtUpsertTurnTelemetry)
	tx, err := s.db.Begin()
	if err != nil {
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
			s.commitTurnTelemetryBatchFallback(batch)
			return
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		s.commitTurnTelemetryBatchFallback(batch)
	}
}

func (s *Store) commitTurnTelemetryBatchFallback(batch []*gcItem[TurnTelemetryRow, struct{}]) {
	for _, it := range batch {
		args := turnTelemetryExecArgs(it.req)
		if st := s.getLazyStmt(lazyStmtUpsertTurnTelemetry); st != nil {
			_, it.err = st.Exec(args...)
			continue
		}
		_, it.err = s.db.Exec(upsertTurnTelemetrySQL, args...)
	}
}
