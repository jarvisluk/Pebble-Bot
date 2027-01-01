package eventlog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DurableLeaseEventKind matches durable.EventLogKindLease without importing
	// internal/durable (keeping the dependency graph acyclic).
	DurableLeaseEventKind = "durable.lease"

	walTruncateThresholdBytes          = 8 << 20  // 8 MiB
	walWarnThresholdBytes              = 64 << 20 // 64 MiB
	staleTempBlobTTL                   = time.Hour
	defaultDurableLeaseCompactMinAge   = 5 * time.Minute
	defaultDurableLeaseVacuumMinDelete = 500
	durableLeaseDeleteChunkSize        = 500
)

// StorageDiagHook receives structured eventlog storage telemetry events.
type StorageDiagHook func(level, event, msg string, fields map[string]string)

// CompactDurableLeasesOptions configures safe compaction of historical
// superseded durable.lease events.
type CompactDurableLeasesOptions struct {
	// MinAge protects recently written durable.lease events (within MinAge of
	// Now) so in-flight lease transitions are not disturbed. Zero compacts all
	// strictly superseded durable.lease events immediately.
	MinAge time.Duration
	// Now overrides the current wall clock when evaluating MinAge (for tests).
	Now time.Time
	// Vacuum triggers a SQLite VACUUM on file-backed logs when at least
	// VacuumMinDeleted rows are removed.
	Vacuum           bool
	VacuumMinDeleted int
}

// CompactDurableLeasesReport summarizes the outcome of Log.CompactDurableLeases.
type CompactDurableLeasesReport struct {
	StreamsScanned int  `json:"streamsScanned"`
	EventsScanned  int  `json:"eventsScanned"`
	EventsDeleted  int  `json:"eventsDeleted"`
	EventsRetained int  `json:"eventsRetained"`
	Vacuumed       bool `json:"vacuumed"`
}

// MaintenanceReport summarizes the outcome of Log.RunMaintenance.
type MaintenanceReport struct {
	EventCount             int64  `json:"eventCount"`
	BlobCount              int64  `json:"blobCount"`
	DBBytes                int64  `json:"dbBytes"`
	WALBytes               int64  `json:"walBytes"`
	WALBytesBefore         int64  `json:"walBytesBefore"`
	WALBytesAfter          int64  `json:"walBytesAfter"`
	WALCheckpointMode      string `json:"walCheckpointMode,omitempty"`
	WALBusy                int    `json:"walBusy"`
	WALLocked              int    `json:"walLocked"`
	WALCheckpointed        int    `json:"walCheckpointed"`
	OrphanBlobsCleaned     int    `json:"orphanBlobsCleaned"`
	DurableLeasesCompacted int    `json:"durableLeasesCompacted"`
	Vacuumed               bool   `json:"vacuumed,omitempty"`
	DurationMs             int64  `json:"durationMs"`
	CompletedAt            string `json:"completedAt,omitempty"`
	Error                  string `json:"error,omitempty"`
}

// StorageTelemetrySnapshot summarizes live eventlog DB/WAL sizes and maintenance history.
type StorageTelemetrySnapshot struct {
	DBName          string            `json:"dbName,omitempty"`
	EventCount      int64             `json:"eventCount"`
	CurrentDBBytes  int64             `json:"currentDbBytes"`
	CurrentWALBytes int64             `json:"currentWalBytes"`
	RunCount        uint64            `json:"runCount"`
	ErrorCount      uint64            `json:"errorCount"`
	BusyCount       uint64            `json:"busyCount"`
	LastMaintenance MaintenanceReport `json:"lastMaintenance"`
}

// SetStorageDiagHook installs an optional callback invoked on eventlog WAL
// checkpoint contention, oversize WAL, or maintenance failures.
func (l *Log) SetStorageDiagHook(fn StorageDiagHook) {
	if l == nil {
		return
	}
	l.diagHookMu.Lock()
	l.diagHook = fn
	l.diagHookMu.Unlock()
}

func (l *Log) recordMaintenanceOutcome(rep MaintenanceReport, err error) {
	if l == nil {
		return
	}
	if err != nil && rep.Error == "" {
		rep.Error = err.Error()
	}
	if rep.CompletedAt == "" {
		rep.CompletedAt = time.Now().UTC().Format(time.RFC3339)
	}
	l.maintMu.Lock()
	l.maintRuns++
	if err != nil {
		l.maintErrors++
	}
	if rep.WALBusy > 0 {
		l.maintBusy++
	}
	l.lastMaint = rep
	l.maintMu.Unlock()

	if err != nil || rep.WALBusy > 0 || rep.WALBytesAfter >= walWarnThresholdBytes || rep.WALBytesBefore >= walWarnThresholdBytes {
		l.diagHookMu.RLock()
		fn := l.diagHook
		l.diagHookMu.RUnlock()
		if fn != nil {
			fields := map[string]string{
				"db":             "eventlog",
				"mode":           rep.WALCheckpointMode,
				"walBytesBefore": strconv.FormatInt(rep.WALBytesBefore, 10),
				"walBytesAfter":  strconv.FormatInt(rep.WALBytesAfter, 10),
				"walBusy":        strconv.Itoa(rep.WALBusy),
				"durationMs":     strconv.FormatInt(rep.DurationMs, 10),
			}
			if rep.Error != "" {
				fields["error"] = rep.Error
			}
			event := "sqlite_wal_alert"
			msg := fmt.Sprintf("EventLog SQLite WAL maintenance alert (busy=%d walBefore=%d walAfter=%d durationMs=%d)", rep.WALBusy, rep.WALBytesBefore, rep.WALBytesAfter, rep.DurationMs)
			if err != nil {
				event = "sqlite_maintenance_error"
				msg = fmt.Sprintf("EventLog SQLite maintenance failed: %s", rep.Error)
			}
			fn("warn", event, msg, fields)
		}
	}
}

// TelemetrySnapshot returns current eventlog DB/WAL sizes and retained maintenance metrics.
func (l *Log) TelemetrySnapshot() StorageTelemetrySnapshot {
	if l == nil {
		return StorageTelemetrySnapshot{}
	}
	snap := StorageTelemetrySnapshot{
		EventCount: l.eventCount.Load(),
	}
	if l.dbPath != "" && l.dbPath != ":memory:" {
		snap.DBName = filepath.Base(l.dbPath)
		if info, err := os.Stat(l.dbPath); err == nil && !info.IsDir() {
			snap.CurrentDBBytes = info.Size()
		}
		if info, err := os.Stat(l.dbPath + "-wal"); err == nil && !info.IsDir() {
			snap.CurrentWALBytes = info.Size()
		}
	} else if l.dbPath != "" {
		snap.DBName = l.dbPath
	}
	l.maintMu.RLock()
	snap.RunCount = l.maintRuns
	snap.ErrorCount = l.maintErrors
	snap.BusyCount = l.maintBusy
	snap.LastMaintenance = l.lastMaint
	l.maintMu.RUnlock()
	return snap
}

type durableLeaseEnvelopePayload struct {
	Lease struct {
		OwnerPeer string `json:"ownerPeer"`
		Epoch     uint64 `json:"epoch"`
		Active    bool   `json:"active"`
	} `json:"lease"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type durableLeaseCandidate struct {
	id         [32]byte
	hlcMs      int64
	hlcSeq     uint32
	authorPeer [32]byte
	ownerPeer  string
	epoch      uint64
	active     bool
	updatedAt  time.Time
	parsed     bool
}

func parseDurableLeaseCandidate(id [32]byte, hlcMs int64, hlcSeq uint32, authorPeer [32]byte, payload []byte) durableLeaseCandidate {
	cand := durableLeaseCandidate{
		id:         id,
		hlcMs:      hlcMs,
		hlcSeq:     hlcSeq,
		authorPeer: authorPeer,
	}
	var env durableLeaseEnvelopePayload
	if err := json.Unmarshal(payload, &env); err == nil && env.Lease.Epoch > 0 {
		cand.ownerPeer = env.Lease.OwnerPeer
		cand.epoch = env.Lease.Epoch
		cand.active = env.Lease.Active
		cand.updatedAt = env.UpdatedAt
		cand.parsed = true
	}
	return cand
}

// compareDurableLeaseCandidate defines a strict deterministic total order over
// parsed durable.lease events matching durable.EventLogStepStore.readLeaseUnlocked:
// higher epoch > higher ownerPeer > released (!active) > later updatedAt > HLC > id.
// Returns > 0 when a supersedes b, < 0 when b supersedes a, 0 if identical.
func compareDurableLeaseCandidate(a, b durableLeaseCandidate) int {
	if a.epoch != b.epoch {
		if a.epoch > b.epoch {
			return 1
		}
		return -1
	}
	if a.ownerPeer != b.ownerPeer {
		if a.ownerPeer > b.ownerPeer {
			return 1
		}
		return -1
	}
	if a.active != b.active {
		if !a.active && b.active {
			return 1
		}
		return -1
	}
	if !a.updatedAt.Equal(b.updatedAt) {
		if a.updatedAt.After(b.updatedAt) {
			return 1
		}
		return -1
	}
	if a.hlcMs != b.hlcMs {
		if a.hlcMs > b.hlcMs {
			return 1
		}
		return -1
	}
	if a.hlcSeq != b.hlcSeq {
		if a.hlcSeq > b.hlcSeq {
			return 1
		}
		return -1
	}
	if c := bytes.Compare(a.authorPeer[:], b.authorPeer[:]); c != 0 {
		return c
	}
	return bytes.Compare(a.id[:], b.id[:])
}

func scanDurableLeaseWinnerRows(rows *sql.Rows) (durableLeaseCandidate, bool, error) {
	var (
		hasExisting    bool
		existingWinner durableLeaseCandidate
	)
	for rows.Next() {
		var (
			idBytes, peerBytes, payload []byte
			hlcMs, hlcSeq               int64
		)
		if serr := rows.Scan(&idBytes, &hlcMs, &hlcSeq, &peerBytes, &payload); serr != nil {
			return durableLeaseCandidate{}, false, serr
		}
		if len(idBytes) != 32 || len(peerBytes) != 32 {
			continue
		}
		var id, peer [32]byte
		copy(id[:], idBytes)
		copy(peer[:], peerBytes)
		cand := parseDurableLeaseCandidate(id, hlcMs, uint32(hlcSeq), peer, payload)
		if !cand.parsed {
			continue
		}
		if !hasExisting || compareDurableLeaseCandidate(cand, existingWinner) > 0 {
			existingWinner = cand
			hasExisting = true
		}
	}
	if err := rows.Err(); err != nil {
		return durableLeaseCandidate{}, false, err
	}
	return existingWinner, hasExisting, nil
}

func (l *Log) readLocalDurableLeaseWinner(ctx context.Context, streamID string) (durableLeaseCandidate, bool, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if l.readStmts.selectDurableLeaseByStr != nil {
		rows, err = l.readStmts.selectDurableLeaseByStr.QueryContext(ctx, streamID, DurableLeaseEventKind)
	} else {
		rows, err = l.reader().QueryContext(ctx, `
			SELECT event_id, hlc_ms, hlc_seq, author_peer, payload
			FROM events
			WHERE stream_id = ? AND kind = ?
		`, streamID, DurableLeaseEventKind)
	}
	if err != nil {
		return durableLeaseCandidate{}, false, err
	}
	defer rows.Close()
	return scanDurableLeaseWinnerRows(rows)
}

// preFilterSupersededDurableLeases identifies incoming durable.lease events
// that are already strictly superseded by a locally stored verified winner (or
// by a newer winning lease in the same batch) BEFORE running full multi-core
// Ed25519 verification. Superseded events still undergo cheap structural +
// BLAKE2b content-ID checks so no forged event ID can enter the suppressed set;
// all winning leases, unparseable leases, and non-lease events proceed to full
// Ed25519 verification as usual.
func (l *Log) preFilterSupersededDurableLeases(ctx context.Context, events []Event) ([]Event, [][32]byte, error) {
	hasLease := false
	for i := range events {
		if events[i].Kind == DurableLeaseEventKind {
			hasLease = true
			break
		}
	}
	if !hasLease {
		return events, nil, nil
	}

	type streamBatchWin struct {
		winnerIdx int
		winner    durableLeaseCandidate
	}
	byStream := make(map[string]streamBatchWin)
	parsedIdx := make(map[int]bool)

	for i := range events {
		ev := &events[i]
		if ev.Kind != DurableLeaseEventKind {
			continue
		}
		// Live duplicates already in events are not suppressed; let the normal
		// verify + filterNew path handle them.
		if exists, ready := l.idIdx.contains(ev.ID); ready && exists {
			continue
		}
		cand := parseDurableLeaseCandidate(ev.ID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer, ev.Payload)
		if !cand.parsed {
			continue
		}
		parsedIdx[i] = true
		if cur, ok := byStream[ev.StreamID]; !ok || compareDurableLeaseCandidate(cand, cur.winner) > 0 {
			byStream[ev.StreamID] = streamBatchWin{winnerIdx: i, winner: cand}
		}
	}
	if len(byStream) == 0 {
		return events, nil, nil
	}

	keepIdx := make(map[int]bool, len(byStream))
	for streamID, win := range byStream {
		existingWinner, hasExisting, err := l.readLocalDurableLeaseWinner(ctx, streamID)
		if err != nil {
			return nil, nil, err
		}
		if !hasExisting || compareDurableLeaseCandidate(win.winner, existingWinner) > 0 {
			keepIdx[win.winnerIdx] = true
		}
	}

	if len(keepIdx) == len(parsedIdx) {
		// Nothing superseded in this batch.
		return events, nil, nil
	}

	toVerify := make([]Event, 0, len(events)-(len(parsedIdx)-len(keepIdx)))
	suppressed := make([][32]byte, 0, len(parsedIdx)-len(keepIdx))
	seenSup := make(map[[32]byte]struct{}, len(parsedIdx)-len(keepIdx))
	for i := range events {
		if parsedIdx[i] && !keepIdx[i] {
			if err := validateEventStructureAndID(events[i]); err != nil {
				return nil, nil, fmt.Errorf("validate superseded lease %x: %w", events[i].ID[:4], err)
			}
			if _, dup := seenSup[events[i].ID]; !dup {
				seenSup[events[i].ID] = struct{}{}
				suppressed = append(suppressed, events[i].ID)
			}
			continue
		}
		toVerify = append(toVerify, events[i])
	}
	return toVerify, suppressed, nil
}

// filterSupersededDurableLeasesTx collapses incoming durable.lease events in a
// remote batch against both the batch itself and any existing winning
// durable.lease event already stored in events. This prevents un-compacted or
// older peers from re-inserting historical lease heartbeats during Negentropy
// reconciliation while preserving every genuine epoch/owner/release transition
// and leaving all other event kinds untouched.
func filterSupersededDurableLeasesTx(ctx context.Context, tx *sql.Tx, events []Event) ([]Event, error) {
	out, _, err := filterSupersededDurableLeasesTxDetailed(ctx, tx, events)
	return out, err
}

func filterSupersededDurableLeasesTxDetailed(ctx context.Context, tx *sql.Tx, events []Event) ([]Event, [][32]byte, error) {
	hasLease := false
	for i := range events {
		if events[i].Kind == DurableLeaseEventKind {
			hasLease = true
			break
		}
	}
	if !hasLease {
		return events, nil, nil
	}

	type streamBatchWin struct {
		winnerIdx int
		winner    durableLeaseCandidate
	}
	byStream := make(map[string]streamBatchWin)
	parsedIdx := make(map[int]bool)

	for i := range events {
		ev := &events[i]
		if ev.Kind != DurableLeaseEventKind {
			continue
		}
		cand := parseDurableLeaseCandidate(ev.ID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer, ev.Payload)
		if !cand.parsed {
			continue
		}
		parsedIdx[i] = true
		if cur, ok := byStream[ev.StreamID]; !ok || compareDurableLeaseCandidate(cand, cur.winner) > 0 {
			byStream[ev.StreamID] = streamBatchWin{winnerIdx: i, winner: cand}
		}
	}
	if len(byStream) == 0 {
		return events, nil, nil
	}

	stmt, err := tx.PrepareContext(ctx, `
		SELECT event_id, hlc_ms, hlc_seq, author_peer, payload
		FROM events
		WHERE stream_id = ? AND kind = ?
	`)
	if err != nil {
		return nil, nil, err
	}
	defer stmt.Close()

	keepIdx := make(map[int]bool, len(byStream))
	for streamID, win := range byStream {
		rows, qerr := stmt.QueryContext(ctx, streamID, DurableLeaseEventKind)
		if qerr != nil {
			return nil, nil, qerr
		}
		existingWinner, hasExisting, rerr := scanDurableLeaseWinnerRows(rows)
		_ = rows.Close()
		if rerr != nil {
			return nil, nil, rerr
		}
		if !hasExisting || compareDurableLeaseCandidate(win.winner, existingWinner) > 0 {
			keepIdx[win.winnerIdx] = true
		}
	}

	out := make([]Event, 0, len(events))
	var suppressed [][32]byte
	for i := range events {
		if parsedIdx[i] && !keepIdx[i] {
			suppressed = append(suppressed, events[i].ID)
			continue
		}
		out = append(out, events[i])
	}
	return out, suppressed, nil
}

// CompactDurableLeases safely removes historical superseded durable.lease
// events while retaining the single deterministic winning durable.lease event
// per stream (plus any unparseable events or events newer than opts.MinAge).
// All non-lease streams and the Ed25519 signatures of all retained events
// remain completely intact.
func (l *Log) CompactDurableLeases(ctx context.Context, opts CompactDurableLeasesOptions) (CompactDurableLeasesReport, error) {
	if err := l.ensureOpen(); err != nil {
		return CompactDurableLeasesReport{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return CompactDurableLeasesReport{}, err
	}

	l.compactMu.Lock()
	defer l.compactMu.Unlock()

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var cutoffMs int64
	hasCutoff := opts.MinAge > 0
	if hasCutoff {
		cutoffMs = now.Add(-opts.MinAge).UnixMilli()
	}

	var report CompactDurableLeasesReport

	// Find streams containing more than one durable.lease event.
	streamRows, err := l.reader().QueryContext(ctx, `
		SELECT stream_id
		FROM events
		WHERE kind = ?
		GROUP BY stream_id
		HAVING COUNT(*) > 1
	`, DurableLeaseEventKind)
	if err != nil {
		return report, fmt.Errorf("scan durable.lease streams: %w", err)
	}
	var candidateStreams []string
	for streamRows.Next() {
		var streamID string
		if serr := streamRows.Scan(&streamID); serr != nil {
			_ = streamRows.Close()
			return report, fmt.Errorf("scan durable.lease stream id: %w", serr)
		}
		candidateStreams = append(candidateStreams, streamID)
	}
	if rerr := streamRows.Err(); rerr != nil {
		_ = streamRows.Close()
		return report, fmt.Errorf("iterate durable.lease streams: %w", rerr)
	}
	_ = streamRows.Close()

	if len(candidateStreams) == 0 {
		return report, nil
	}

	var toDelete [][32]byte
	for _, streamID := range candidateStreams {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		report.StreamsScanned++
		rows, qerr := l.reader().QueryContext(ctx, `
			SELECT event_id, hlc_ms, hlc_seq, author_peer, payload
			FROM events
			WHERE stream_id = ? AND kind = ?
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`, streamID, DurableLeaseEventKind)
		if qerr != nil {
			return report, fmt.Errorf("query durable.lease stream %q: %w", streamID, qerr)
		}
		var cands []durableLeaseCandidate
		for rows.Next() {
			var (
				idBytes, peerBytes, payload []byte
				hlcMs, hlcSeq               int64
			)
			if serr := rows.Scan(&idBytes, &hlcMs, &hlcSeq, &peerBytes, &payload); serr != nil {
				_ = rows.Close()
				return report, fmt.Errorf("scan durable.lease row in %q: %w", streamID, serr)
			}
			if len(idBytes) != 32 || len(peerBytes) != 32 {
				continue
			}
			var id, peer [32]byte
			copy(id[:], idBytes)
			copy(peer[:], peerBytes)
			cands = append(cands, parseDurableLeaseCandidate(id, hlcMs, uint32(hlcSeq), peer, payload))
		}
		rerr := rows.Err()
		_ = rows.Close()
		if rerr != nil {
			return report, fmt.Errorf("iterate durable.lease rows in %q: %w", streamID, rerr)
		}
		report.EventsScanned += len(cands)
		if len(cands) <= 1 {
			report.EventsRetained += len(cands)
			continue
		}
		winnerIdx := -1
		for i := range cands {
			if !cands[i].parsed {
				continue
			}
			if winnerIdx < 0 || compareDurableLeaseCandidate(cands[i], cands[winnerIdx]) > 0 {
				winnerIdx = i
			}
		}
		if winnerIdx < 0 {
			report.EventsRetained += len(cands)
			continue
		}
		for i := range cands {
			if i == winnerIdx || !cands[i].parsed {
				report.EventsRetained++
				continue
			}
			if hasCutoff && cands[i].hlcMs > cutoffMs {
				report.EventsRetained++
				continue
			}
			toDelete = append(toDelete, cands[i].id)
		}
	}

	if len(toDelete) == 0 {
		return report, nil
	}

	for start := 0; start < len(toDelete); start += durableLeaseDeleteChunkSize {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		end := start + durableLeaseDeleteChunkSize
		if end > len(toDelete) {
			end = len(toDelete)
		}
		chunk := toDelete[start:end]
		tx, err := l.db.BeginTx(ctx, nil)
		if err != nil {
			return report, fmt.Errorf("begin durable.lease compact tx: %w", err)
		}
		ph := strings.Repeat("?,", len(chunk))
		ph = ph[:len(ph)-1]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, DurableLeaseEventKind)
		for i := range chunk {
			args = append(args, chunk[i][:])
		}
		res, execErr := tx.ExecContext(ctx, `DELETE FROM events WHERE kind = ? AND event_id IN (`+ph+`)`, args...)
		if execErr != nil {
			_ = tx.Rollback()
			return report, fmt.Errorf("delete superseded durable.lease events: %w", execErr)
		}
		affected, raErr := res.RowsAffected()
		if raErr != nil {
			_ = tx.Rollback()
			return report, fmt.Errorf("durable.lease compact rows affected: %w", raErr)
		}
		if err := tx.Commit(); err != nil {
			_ = tx.Rollback()
			return report, fmt.Errorf("commit durable.lease compact tx: %w", err)
		}
		if affected > 0 {
			l.eventCount.Add(-affected)
			report.EventsDeleted += int(affected)
		}
		l.idIdx.removeBatch(chunk)
	}

	vacuumMin := opts.VacuumMinDeleted
	if vacuumMin <= 0 {
		vacuumMin = defaultDurableLeaseVacuumMinDelete
	}
	if opts.Vacuum && report.EventsDeleted >= vacuumMin && l.dbPath != "" && l.dbPath != ":memory:" {
		if _, vErr := l.db.ExecContext(ctx, `VACUUM`); vErr == nil {
			report.Vacuumed = true
		} else if ctx.Err() != nil {
			return report, ctx.Err()
		}
	}

	return report, nil
}

// RunMaintenance performs historical durable.lease compaction, periodic SQLite
// WAL hygiene, query-planner optimization, and stale temporary blob cleanup
// without touching non-lease committed events or committed blobs required by
// Negentropy mesh peers.
func (l *Log) RunMaintenance(ctx context.Context) (report MaintenanceReport, retErr error) {
	if err := l.ensureOpen(); err != nil {
		return MaintenanceReport{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return MaintenanceReport{}, err
	}

	start := time.Now()
	defer func() {
		report.DurationMs = time.Since(start).Milliseconds()
		report.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		if retErr != nil {
			report.Error = retErr.Error()
		}
		l.recordMaintenanceOutcome(report, retErr)
	}()

	if compactReport, cerr := l.CompactDurableLeases(ctx, CompactDurableLeasesOptions{
		MinAge:           defaultDurableLeaseCompactMinAge,
		Vacuum:           true,
		VacuumMinDeleted: defaultDurableLeaseVacuumMinDelete,
	}); cerr != nil {
		return report, cerr
	} else {
		report.DurableLeasesCompacted = compactReport.EventsDeleted
		report.Vacuumed = compactReport.Vacuumed
	}

	if l.dbPath != "" && l.dbPath != ":memory:" {
		walPath := l.dbPath + "-wal"
		var walBefore int64
		if info, err := os.Stat(walPath); err == nil && !info.IsDir() {
			walBefore = info.Size()
		}
		report.WALBytesBefore = walBefore
		mode := "PASSIVE"
		if walBefore > walTruncateThresholdBytes {
			mode = "TRUNCATE"
		}
		var busy, logPages, checkpointed int
		if err := l.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint("+mode+")").Scan(&busy, &logPages, &checkpointed); err != nil {
			return report, fmt.Errorf("eventlog wal_checkpoint(%s): %w", mode, err)
		}
		report.WALCheckpointMode = mode
		report.WALBusy = busy
		report.WALLocked = logPages
		report.WALCheckpointed = checkpointed
	}

	if _, err := l.db.ExecContext(ctx, "PRAGMA optimize"); err != nil {
		return report, fmt.Errorf("eventlog pragma optimize: %w", err)
	}

	report.EventCount = l.eventCount.Load()
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM blobs`).Scan(&report.BlobCount); err != nil {
		return report, fmt.Errorf("eventlog count blobs: %w", err)
	}

	if l.dbPath != "" && l.dbPath != ":memory:" {
		if info, err := os.Stat(l.dbPath); err == nil && !info.IsDir() {
			report.DBBytes = info.Size()
		}
		if info, err := os.Stat(l.dbPath + "-wal"); err == nil && !info.IsDir() {
			report.WALBytes = info.Size()
			report.WALBytesAfter = info.Size()
		}
	}

	if l.blobDir != "" {
		report.OrphanBlobsCleaned = cleanStaleTempBlobs(l.blobDir, time.Now(), staleTempBlobTTL)
	}
	l.ShrinkMemory(ctx)

	return report, nil
}

// ShrinkMemory asks SQLite to release idle page cache memory back to the heap.
func (l *Log) ShrinkMemory(ctx context.Context) {
	if l == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if l.db != nil {
		_, _ = l.db.ExecContext(ctx, `PRAGMA shrink_memory`)
	}
	if l.readDB != nil && l.readDB != l.db {
		_, _ = l.readDB.ExecContext(ctx, `PRAGMA shrink_memory`)
	}
}

// cleanStaleTempBlobs removes partial/abandoned temporary blob files older than
// maxAge from blobDir/.tmp and any top-level .tmp-* files in blobDir, leaving
// all committed content-addressed blobs untouched.
func cleanStaleTempBlobs(blobDir string, now time.Time, maxAge time.Duration) int {
	cleaned := 0
	tmpDir := filepath.Join(blobDir, ".tmp")
	if entries, err := os.ReadDir(tmpDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			info, ierr := ent.Info()
			if ierr != nil || now.Sub(info.ModTime()) <= maxAge {
				continue
			}
			if os.Remove(filepath.Join(tmpDir, ent.Name())) == nil {
				cleaned++
			}
		}
	}
	if entries, err := os.ReadDir(blobDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasPrefix(ent.Name(), ".tmp-") {
				continue
			}
			info, ierr := ent.Info()
			if ierr != nil || now.Sub(info.ModTime()) <= maxAge {
				continue
			}
			if os.Remove(filepath.Join(blobDir, ent.Name())) == nil {
				cleaned++
			}
		}
	}
	return cleaned
}
