package eventlog

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	maxSuppressedIDsPerPeer    = 500_000
	maxSuppressedPeers         = 64
	suppressedSQLChunkSize     = 500
	suppressedInsertChunkSize  = 400
	suppressedPersistThreshold = 2048
)

var (
	suppressedInsertFullQuery = buildSuppressedInsertQuery(suppressedInsertChunkSize)
	suppressedDeleteFullPH    = buildPlaceholders(suppressedSQLChunkSize)
)

func buildPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

func buildSuppressedInsertQuery(n int) string {
	if n <= 0 {
		return ""
	}
	return `INSERT OR IGNORE INTO reconcile_suppressed_ids(peer_id, event_id) VALUES ` +
		strings.Repeat("(?,?),", n-1) + `(?,?)`
}

type peerSuppressedSet struct {
	idx      idIndex
	loaded   bool
	lastUsed time.Time
}

func (l *Log) loadPeerSuppressed(ctx context.Context, peer [32]byte) *idIndex {
	if l == nil || peer == [32]byte{} || l.closedAtomic.Load() {
		return nil
	}
	now := time.Now()
	l.suppressedMu.Lock()
	if l.peerSuppressed == nil {
		l.peerSuppressed = make(map[[32]byte]*peerSuppressedSet)
	}
	if entry, ok := l.peerSuppressed[peer]; ok && entry.loaded {
		entry.lastUsed = now
		l.suppressedMu.Unlock()
		return &entry.idx
	}
	l.suppressedMu.Unlock()

	ids, err := l.loadPeerSuppressedFromDB(ctx, peer)
	if err != nil {
		return nil
	}
	// Enforce strict disjointness: any ID currently in live l.idIdx must not
	// also live in the suppressed set (would double-count / cancel XOR).
	ids, liveOverlap := l.idIdx.filterOutExisting(ids)
	if len(liveOverlap) > 0 {
		_ = l.deletePeerSuppressedFromDB(ctx, peer, liveOverlap)
	}

	l.suppressedMu.Lock()
	if l.peerSuppressed == nil {
		l.peerSuppressed = make(map[[32]byte]*peerSuppressedSet)
	}
	entry, ok := l.peerSuppressed[peer]
	if !ok {
		entry = &peerSuppressedSet{}
		l.peerSuppressed[peer] = entry
	}
	if !entry.loaded {
		entry.idx.load(ids)
		entry.loaded = true
	}
	entry.lastUsed = now
	if len(ids) > 0 {
		l.hasSuppressedPeers.Store(true)
	}
	l.suppressedMu.Unlock()
	return &entry.idx
}

func (l *Log) loadPeerSuppressedFromDB(ctx context.Context, peer [32]byte) ([][32]byte, error) {
	if l.reader() == nil {
		return nil, nil
	}
	rows, err := l.reader().QueryContext(ctx, `
		SELECT event_id
		FROM reconcile_suppressed_ids
		WHERE peer_id = ?
		ORDER BY event_id ASC
	`, peer[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids [][32]byte
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if len(raw) != 32 {
			continue
		}
		var id [32]byte
		copy(id[:], raw)
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (l *Log) recordPeerSuppressed(ctx context.Context, peer [32]byte, ids [][32]byte) int {
	if l == nil || peer == [32]byte{} || len(ids) == 0 || l.closedAtomic.Load() {
		return 0
	}
	supIdx := l.loadPeerSuppressed(ctx, peer)
	if supIdx == nil {
		return 0
	}
	curLen := supIdx.len()
	if curLen >= maxSuppressedIDsPerPeer {
		return 0
	}

	toAdd := make([][32]byte, 0, len(ids))
	seen := make(map[[32]byte]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		if exists, ready := l.idIdx.contains(id); ready && exists {
			continue
		}
		if exists, ready := supIdx.contains(id); ready && exists {
			continue
		}
		seen[id] = struct{}{}
		toAdd = append(toAdd, id)
	}
	if len(toAdd) == 0 {
		return 0
	}
	remaining := maxSuppressedIDsPerPeer - curLen
	if len(toAdd) > remaining {
		toAdd = toAdd[:remaining]
	}

	l.evictOldestSuppressedPeerIfNeeded(ctx, peer)

	if err := l.insertPeerSuppressedToDB(ctx, peer, toAdd); err != nil {
		// Even if DB persistence fails (e.g. closing), still update in-memory
		// index unless the log is already closed.
		if l.closedAtomic.Load() {
			return 0
		}
	}
	supIdx.addBatch(toAdd)
	l.hasSuppressedPeers.Store(true)
	return len(toAdd)
}

func (l *Log) evictPeerSuppressed(ctx context.Context, peer [32]byte, ids [][32]byte) int {
	if l == nil || peer == [32]byte{} || len(ids) == 0 || l.closedAtomic.Load() {
		return 0
	}
	l.suppressedMu.Lock()
	entry := l.peerSuppressed[peer]
	l.suppressedMu.Unlock()
	if entry == nil || !entry.loaded || entry.idx.len() == 0 {
		return 0
	}
	before := entry.idx.len()
	entry.idx.removeBatch(ids)
	removed := before - entry.idx.len()
	if removed <= 0 {
		return 0
	}
	_ = l.deletePeerSuppressedFromDB(ctx, peer, ids)
	l.refreshHasSuppressedPeersFlag()
	return removed
}

// evictSuppressedIDsAllPeers removes newly inserted live event IDs from every
// peer's suppressed set so live l.idIdx and peer suppressed sets stay disjoint.
func (l *Log) evictSuppressedIDsAllPeers(ids [][32]byte) {
	if l == nil || len(ids) == 0 || !l.hasSuppressedPeers.Load() || l.closedAtomic.Load() {
		return
	}
	type peerHit struct {
		peer [32]byte
		ids  [][32]byte
	}
	var hits []peerHit
	l.suppressedMu.Lock()
	for peer, entry := range l.peerSuppressed {
		if entry == nil || !entry.loaded || entry.idx.len() == 0 {
			continue
		}
		if matched := entry.idx.matchExisting(ids); len(matched) > 0 {
			entry.idx.removeBatch(matched)
			hits = append(hits, peerHit{peer: peer, ids: matched})
		}
	}
	l.suppressedMu.Unlock()
	if len(hits) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, h := range hits {
		_ = l.deletePeerSuppressedFromDB(ctx, h.peer, h.ids)
	}
	l.refreshHasSuppressedPeersFlag()
}

func (l *Log) refreshHasSuppressedPeersFlag() {
	l.suppressedMu.Lock()
	anyNonEmpty := false
	for _, entry := range l.peerSuppressed {
		if entry != nil && entry.loaded && entry.idx.len() > 0 {
			anyNonEmpty = true
			break
		}
	}
	l.suppressedMu.Unlock()
	l.hasSuppressedPeers.Store(anyNonEmpty)
}

func (l *Log) evictOldestSuppressedPeerIfNeeded(ctx context.Context, keepPeer [32]byte) {
	l.suppressedMu.Lock()
	nonEmptyCount := 0
	var oldestPeer [32]byte
	var oldestTime time.Time
	hasOldest := false
	for p, entry := range l.peerSuppressed {
		if entry == nil || entry.idx.len() == 0 {
			continue
		}
		nonEmptyCount++
		if p == keepPeer {
			continue
		}
		if !hasOldest || entry.lastUsed.Before(oldestTime) {
			oldestPeer = p
			oldestTime = entry.lastUsed
			hasOldest = true
		}
	}
	if nonEmptyCount < maxSuppressedPeers || !hasOldest {
		l.suppressedMu.Unlock()
		return
	}
	delete(l.peerSuppressed, oldestPeer)
	l.suppressedMu.Unlock()
	if l.db != nil && !l.closedAtomic.Load() {
		_, _ = l.db.ExecContext(ctx, `DELETE FROM reconcile_suppressed_ids WHERE peer_id = ?`, oldestPeer[:])
	}
}

func (l *Log) insertPeerSuppressedToDB(ctx context.Context, peer [32]byte, ids [][32]byte) error {
	if l.db == nil || len(ids) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin suppressed insert tx: %w", err)
	}
	peerBytes := peer[:]
	maxArgs := min(len(ids), suppressedInsertChunkSize) * 2
	args := make([]any, 0, maxArgs)
	for start := 0; start < len(ids); start += suppressedInsertChunkSize {
		end := start + suppressedInsertChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		query := suppressedInsertFullQuery
		if len(chunk) != suppressedInsertChunkSize {
			query = buildSuppressedInsertQuery(len(chunk))
		}
		args = args[:0]
		for i := range chunk {
			args = append(args, peerBytes, chunk[i][:])
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert suppressed id: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("commit suppressed insert tx: %w", err)
	}
	return nil
}

func (l *Log) deletePeerSuppressedFromDB(ctx context.Context, peer [32]byte, ids [][32]byte) error {
	if l.db == nil || len(ids) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	peerBytes := peer[:]
	maxArgs := min(len(ids), suppressedSQLChunkSize) + 1
	args := make([]any, 0, maxArgs)
	for start := 0; start < len(ids); start += suppressedSQLChunkSize {
		end := start + suppressedSQLChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		ph := suppressedDeleteFullPH
		if len(chunk) != suppressedSQLChunkSize {
			ph = buildPlaceholders(len(chunk))
		}
		args = args[:0]
		args = append(args, peerBytes)
		for i := range chunk {
			args = append(args, chunk[i][:])
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM reconcile_suppressed_ids WHERE peer_id = ? AND event_id IN (`+ph+`)`, args...); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return err
	}
	return nil
}

// PeerSuppressedCount returns the number of suppressed remote event IDs
// currently tracked for peer (used in diagnostics and tests).
func (l *Log) PeerSuppressedCount(ctx context.Context, peer [32]byte) int {
	if l == nil || peer == [32]byte{} {
		return 0
	}
	supIdx := l.loadPeerSuppressed(ctx, peer)
	if supIdx == nil {
		return 0
	}
	return supIdx.len()
}

func xorFP16(a, b [16]byte) [16]byte {
	var out [16]byte
	for i := 0; i < 16; i++ {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func mergeSortedUniqueIDs(a, b [][32]byte) [][32]byte {
	if len(a) == 0 {
		out := make([][32]byte, len(b))
		copy(out, b)
		return out
	}
	if len(b) == 0 {
		out := make([][32]byte, len(a))
		copy(out, a)
		return out
	}
	out := make([][32]byte, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		c := bytes.Compare(a[i][:], b[j][:])
		switch {
		case c < 0:
			out = append(out, a[i])
			i++
		case c > 0:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}

// selectKthTwoSorted returns the 0-indexed k-th smallest element across two
// sorted ascending slices a and b (0 <= k < len(a)+len(b)).
func selectKthTwoSorted(a, b [][32]byte, k int) [32]byte {
	na, nb := len(a), len(b)
	if na == 0 {
		return b[k]
	}
	if nb == 0 {
		return a[k]
	}
	lo := k - nb
	if lo < 0 {
		lo = 0
	}
	hi := k
	if hi > na {
		hi = na
	}
	for lo <= hi {
		i := int(uint(lo+hi) >> 1)
		j := k - i
		if i < na && j > 0 && bytes.Compare(b[j-1][:], a[i][:]) > 0 {
			lo = i + 1
		} else if i > 0 && j < nb && bytes.Compare(a[i-1][:], b[j][:]) > 0 {
			hi = i - 1
		} else {
			if i >= na {
				return b[j]
			}
			if j >= nb {
				return a[i]
			}
			if bytes.Compare(a[i][:], b[j][:]) <= 0 {
				return a[i]
			}
			return b[j]
		}
	}
	// Fallback (should be unreachable for valid sorted inputs).
	merged := mergeSortedUniqueIDs(a, b)
	if k >= len(merged) {
		return merged[len(merged)-1]
	}
	return merged[k]
}

// dedupSortedIDs sorts and deduplicates ids in place.
func dedupSortedIDs(ids [][32]byte) [][32]byte {
	if len(ids) <= 1 {
		return ids
	}
	slices.SortFunc(ids, func(a, b [32]byte) int {
		return bytes.Compare(a[:], b[:])
	})
	out := ids[:0]
	for _, id := range ids {
		if len(out) == 0 || out[len(out)-1] != id {
			out = append(out, id)
		}
	}
	return out
}
