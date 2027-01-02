package eventlog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
)

const defaultAppendGCMaxBatch = 128

type appendGCItem struct {
	ev           Event
	observeClock bool
	inserted     bool
	err          error
	done         chan struct{}
	handoff      chan struct{}
}

// appendGroupCommitter coalesces concurrent Append/AppendLocal writes into
// single SQLite transactions using leader-follower handoff.
//
// Properties:
//   - Zero background goroutines and zero shutdown races.
//   - Zero artificial sleep latency for sequential callers (commits immediately).
//   - True N-way batch commit when multiple writers overlap an active tx.
//   - Per-item error isolation via single-item fallback on batch errors.
//   - 100% durable & read-your-own-writes: callers return only after commit.
type appendGroupCommitter struct {
	log      *Log
	mu       sync.Mutex
	closed   bool
	flushing bool
	pending  []*appendGCItem
	idleCh   chan struct{}
	maxBatch int
}

func newAppendGroupCommitter(l *Log, maxBatch int) *appendGroupCommitter {
	if maxBatch <= 0 {
		maxBatch = defaultAppendGCMaxBatch
	}
	return &appendGroupCommitter{
		log:      l,
		maxBatch: maxBatch,
	}
}

func (g *appendGroupCommitter) submit(ctx context.Context, ev Event, observeClock bool) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	it := &appendGCItem{
		ev:           ev,
		observeClock: observeClock,
		done:         make(chan struct{}),
	}

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return false, ErrLogClosed
	}
	if !g.flushing {
		g.flushing = true
		g.mu.Unlock()
		g.runAsLeader([]*appendGCItem{it})
		return it.inserted, it.err
	}
	it.handoff = make(chan struct{}, 1)
	g.pending = append(g.pending, it)
	g.mu.Unlock()

	select {
	case <-it.done:
		return it.inserted, it.err
	case <-it.handoff:
		batch := g.takeNextBatch(it)
		if len(batch) > 0 {
			g.runAsLeader(batch)
		} else {
			g.releaseOrHandoff()
		}
		<-it.done
		return it.inserted, it.err
	}
}

func (g *appendGroupCommitter) takeNextBatch(fallback *appendGCItem) []*appendGCItem {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.pending) == 0 {
		return nil
	}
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
	batch := make([]*appendGCItem, n)
	copy(batch, g.pending[:n])
	remaining := copy(g.pending, g.pending[n:])
	clear(g.pending[remaining:])
	g.pending = g.pending[:remaining]
	return batch
}

func (g *appendGroupCommitter) runAsLeader(batch []*appendGCItem) {
	g.commitBatch(batch)
	for _, it := range batch {
		close(it.done)
	}
	g.releaseOrHandoff()
}

func (g *appendGroupCommitter) releaseOrHandoff() {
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

func (g *appendGroupCommitter) commitBatch(batch []*appendGCItem) {
	l := g.log
	if l == nil || l.db == nil {
		for _, it := range batch {
			it.err = ErrLogClosed
		}
		return
	}
	ctx := context.Background()
	if len(batch) == 1 {
		it := batch[0]
		ins, err := l.insertEventDirect(ctx, it.ev, it.observeClock)
		it.inserted = ins
		it.err = err
		if ins {
			l.localAppendGen.Add(1)
			l.notifySubscribers(it.ev)
		}
		return
	}

	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		for _, it := range batch {
			it.err = fmt.Errorf("begin event group commit tx: %w", err)
		}
		return
	}
	insStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		g.commitBatchFallback(ctx, batch)
		return
	}

	bp := newBatchProjector(tx, false)
	var stackInserted [defaultAppendGCMaxBatch]*appendGCItem
	var newlyInserted []*appendGCItem
	if len(batch) <= defaultAppendGCMaxBatch {
		newlyInserted = stackInserted[:0]
	} else {
		newlyInserted = make([]*appendGCItem, 0, len(batch))
	}
	anyProjected := false

	var stackIDs [defaultAppendGCMaxBatch][32]byte
	var stackExists [defaultAppendGCMaxBatch]bool
	var batchIDs [][32]byte
	var existsBuf []bool
	if len(batch) <= defaultAppendGCMaxBatch {
		batchIDs = stackIDs[:len(batch)]
		existsBuf = stackExists[:len(batch)]
	} else {
		batchIDs = make([][32]byte, len(batch))
		existsBuf = make([]bool, len(batch))
	}
	for i, it := range batch {
		batchIDs[i] = it.ev.ID
	}
	idxReady := l.idIdx.containsBatchInto(batchIDs, existsBuf)
	if !idxReady {
		if qErr := markExistingEventIDsTx(ctx, tx, batchIDs, existsBuf); qErr != nil {
			bp.Close()
			_ = insStmt.Close()
			_ = tx.Rollback()
			g.commitBatchFallback(ctx, batch)
			return
		}
	}

	for i, it := range batch {
		if existsBuf[i] {
			continue
		}
		if it.observeClock {
			if err := l.clock.ValidateDrift(it.ev.HLC); err != nil {
				bp.Close()
				_ = insStmt.Close()
				_ = tx.Rollback()
				g.commitBatchFallback(ctx, batch)
				return
			}
		}
		payload := it.ev.Payload
		if payload == nil {
			payload = []byte{}
		}
		res, execErr := insStmt.ExecContext(ctx, it.ev.ID[:], it.ev.StreamID, it.ev.HLC.PhysicalMs, it.ev.HLC.Logical, it.ev.AuthorPeer[:], it.ev.Kind, payload, it.ev.Sig)
		if execErr != nil {
			bp.Close()
			_ = insStmt.Close()
			_ = tx.Rollback()
			g.commitBatchFallback(ctx, batch)
			return
		}
		affected, raErr := res.RowsAffected()
		if raErr != nil {
			bp.Close()
			_ = insStmt.Close()
			_ = tx.Rollback()
			g.commitBatchFallback(ctx, batch)
			return
		}
		if affected == 0 {
			continue
		}
		if it.observeClock {
			if _, oErr := l.clock.Observe(it.ev.HLC); oErr != nil {
				bp.Close()
				_ = insStmt.Close()
				_ = tx.Rollback()
				g.commitBatchFallback(ctx, batch)
				return
			}
		}
		projected, pErr := bp.project(ctx, it.ev)
		if pErr != nil {
			bp.Close()
			_ = insStmt.Close()
			_ = tx.Rollback()
			g.commitBatchFallback(ctx, batch)
			return
		}
		if projected {
			anyProjected = true
		}
		newlyInserted = append(newlyInserted, it)
	}
	if err := bp.flush(ctx); err != nil {
		bp.Close()
		_ = insStmt.Close()
		_ = tx.Rollback()
		g.commitBatchFallback(ctx, batch)
		return
	}
	bp.Close()
	_ = insStmt.Close()
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		g.commitBatchFallback(ctx, batch)
		return
	}

	if len(newlyInserted) > 0 {
		if anyProjected {
			l.invalidateEntityCache()
		}
		l.eventCount.Add(int64(len(newlyInserted)))
		l.localAppendGen.Add(1)
		ids := batchIDs[:len(newlyInserted)]
		for i, it := range newlyInserted {
			it.inserted = true
			ids[i] = it.ev.ID
		}
		l.idIdx.addBatch(ids)
		l.evictSuppressedIDsAllPeers(ids)
		for _, it := range newlyInserted {
			l.notifySubscribers(it.ev)
		}
	}
}

func markExistingEventIDsTx(ctx context.Context, tx *sql.Tx, batchIDs [][32]byte, existsBuf []bool) error {
	clear(existsBuf)
	if len(batchIDs) == 0 {
		return nil
	}
	const maxInVars = 500
	var stackArgs [defaultAppendGCMaxBatch]any
	found := make(map[[32]byte]struct{}, len(batchIDs))
	for start := 0; start < len(batchIDs); start += maxInVars {
		end := min(start+maxInVars, len(batchIDs))
		n := end - start
		var q strings.Builder
		q.Grow(42 + n*2)
		q.WriteString(`SELECT event_id FROM events WHERE event_id IN (`)
		var args []any
		if n <= len(stackArgs) {
			args = stackArgs[:n]
		} else {
			args = make([]any, n)
		}
		for i := 0; i < n; i++ {
			if i > 0 {
				q.WriteByte(',')
			}
			q.WriteByte('?')
			args[i] = batchIDs[start+i][:]
		}
		q.WriteByte(')')
		rows, err := tx.QueryContext(ctx, q.String(), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var raw []byte
			if scanErr := rows.Scan(&raw); scanErr != nil {
				_ = rows.Close()
				return scanErr
			}
			if len(raw) == 32 {
				var id [32]byte
				copy(id[:], raw)
				found[id] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	if len(found) == 0 {
		return nil
	}
	for i, id := range batchIDs {
		if _, ok := found[id]; ok {
			existsBuf[i] = true
		}
	}
	return nil
}

func (g *appendGroupCommitter) commitBatchFallback(ctx context.Context, batch []*appendGCItem) {
	l := g.log
	for _, it := range batch {
		ins, err := l.insertEventDirect(ctx, it.ev, it.observeClock)
		it.inserted = ins
		it.err = err
		if ins {
			l.localAppendGen.Add(1)
			l.notifySubscribers(it.ev)
		}
	}
}

func (g *appendGroupCommitter) flush() {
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
			batch := make([]*appendGCItem, n)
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

func (g *appendGroupCommitter) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.flush()
}

// Flush waits until all queued and in-flight append operations have committed.
func (l *Log) Flush() error {
	if l == nil {
		return nil
	}
	if l.appendGC != nil {
		l.appendGC.flush()
	}
	return nil
}
