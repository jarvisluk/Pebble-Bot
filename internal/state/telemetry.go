package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// SlowSQLiteThreshold marks writes or queries exceeding 200ms as slow.
	SlowSQLiteThreshold = 200 * time.Millisecond
	// WALWarnThresholdBytes triggers storage diaglog + health warning when WAL exceeds 64 MiB.
	WALWarnThresholdBytes int64 = 64 << 20
	// storageDiagMinInterval rate-limits repeated slow-op/busy diaglog entries.
	storageDiagMinInterval = 10 * time.Second
)

// StorageDiagHook receives structured storage telemetry events for diaglog(category=storage).
type StorageDiagHook func(level, event, msg string, fields map[string]string)

// GroupCommitStats summarizes batch coalescing size, queue wait latency, and commit duration.
type GroupCommitStats struct {
	Batches          uint64  `json:"batches"`
	Items            uint64  `json:"items"`
	MaxBatchSize     int64   `json:"maxBatchSize"`
	AvgBatchSize     float64 `json:"avgBatchSize"`
	Fallbacks        uint64  `json:"fallbacks,omitempty"`
	TotalQueueWaitMs int64   `json:"totalQueueWaitMs"`
	AvgQueueWaitMs   float64 `json:"avgQueueWaitMs"`
	MaxQueueWaitMs   int64   `json:"maxQueueWaitMs"`
	MaxCommitMs      int64   `json:"maxCommitMs"`
}

// MaintenanceTelemetry preserves the most recent SQLite maintenance report and cumulative stats.
type MaintenanceTelemetry struct {
	LastRunAt         string `json:"lastRunAt,omitempty"`
	RunCount          uint64 `json:"runCount"`
	ErrorCount        uint64 `json:"errorCount"`
	BusyCount         uint64 `json:"busyCount"`
	WALBytesBefore    int64  `json:"walBytesBefore"`
	WALBytesAfter     int64  `json:"walBytesAfter"`
	WALCheckpointMode string `json:"walCheckpointMode,omitempty"`
	WALBusy           int    `json:"walBusy"`
	WALLocked         int    `json:"walLocked"`
	WALCheckpointed   int    `json:"walCheckpointed"`
	DurationMs        int64  `json:"durationMs"`
	LastError         string `json:"lastError,omitempty"`
}

// SQLiteTelemetrySnapshot aggregates live SQLite health, WAL, busy/slow counters, and group-commit metrics.
type SQLiteTelemetrySnapshot struct {
	DBName                   string               `json:"dbName,omitempty"`
	CurrentDBBytes           int64                `json:"currentDbBytes"`
	CurrentWALBytes          int64                `json:"currentWalBytes"`
	BusyErrors               uint64               `json:"busyErrors"`
	SlowWrites               uint64               `json:"slowWrites"`
	SlowQueries              uint64               `json:"slowQueries"`
	MaxWriteMs               int64                `json:"maxWriteMs"`
	MaxQueryMs               int64                `json:"maxQueryMs"`
	LastSlowOp               string               `json:"lastSlowOp,omitempty"`
	LastSlowMs               int64                `json:"lastSlowMs,omitempty"`
	LastSlowAt               string               `json:"lastSlowAt,omitempty"`
	TaskEventGroupCommit     GroupCommitStats     `json:"taskEventGroupCommit"`
	TurnTelemetryGroupCommit GroupCommitStats     `json:"turnTelemetryGroupCommit"`
	Maintenance              MaintenanceTelemetry `json:"maintenance"`
}

type storeTelemetryState struct {
	busyErrors  atomic.Uint64
	slowWrites  atomic.Uint64
	slowQueries atomic.Uint64
	maxWriteMs  atomic.Int64
	maxQueryMs  atomic.Int64

	lastSlowMu    sync.RWMutex
	lastSlowOp    string
	lastSlowMs    int64
	lastSlowAt    string
	lastSlowLogAt time.Time
	lastBusyLogAt time.Time

	maintMu       sync.RWMutex
	maintRuns     uint64
	maintErrors   uint64
	maintBusy     uint64
	lastMaint     MaintenanceTelemetry

	diagHookMu sync.RWMutex
	diagHook   StorageDiagHook
}

// SetStorageDiagHook installs an optional callback invoked on SQLite busy errors,
// slow writes/queries (>200ms), or WAL checkpoint contention/oversize events.
func (s *Store) SetStorageDiagHook(fn StorageDiagHook) {
	if s == nil {
		return
	}
	s.telemetry.diagHookMu.Lock()
	s.telemetry.diagHook = fn
	s.telemetry.diagHookMu.Unlock()
}

func (s *Store) emitStorageDiag(level, event, msg string, fields map[string]string) {
	if s == nil {
		return
	}
	s.telemetry.diagHookMu.RLock()
	fn := s.telemetry.diagHook
	s.telemetry.diagHookMu.RUnlock()
	if fn != nil {
		fn(level, event, msg, fields)
	}
}

func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "sqlite_locked")
}

func updateAtomicMaxInt64(target *atomic.Int64, val int64) {
	for {
		cur := target.Load()
		if val <= cur {
			return
		}
		if target.CompareAndSwap(cur, val) {
			return
		}
	}
}

func (s *Store) observeSQLiteOp(op string, isWrite bool, start time.Time, err error) {
	if s == nil {
		return
	}
	dur := time.Since(start)
	ms := dur.Milliseconds()
	if isWrite {
		updateAtomicMaxInt64(&s.telemetry.maxWriteMs, ms)
	} else {
		updateAtomicMaxInt64(&s.telemetry.maxQueryMs, ms)
	}

	busy := isSQLiteBusyError(err)
	slow := dur >= SlowSQLiteThreshold
	if !busy && !slow {
		return
	}
	now := time.Now().UTC()
	if busy {
		cnt := s.telemetry.busyErrors.Add(1)
		shouldLog := false
		s.telemetry.lastSlowMu.Lock()
		if s.telemetry.lastBusyLogAt.IsZero() || now.Sub(s.telemetry.lastBusyLogAt) >= storageDiagMinInterval {
			s.telemetry.lastBusyLogAt = now
			shouldLog = true
		}
		s.telemetry.lastSlowMu.Unlock()
		if shouldLog {
			s.emitStorageDiag("warn", "sqlite_busy", fmt.Sprintf("SQLite busy on %s (%dms)", op, ms), map[string]string{
				"db":         "state",
				"op":         op,
				"durationMs": strconv.FormatInt(ms, 10),
				"busyTotal":  strconv.FormatUint(cnt, 10),
				"error":      err.Error(),
			})
		}
	}

	if slow {
		var slowCnt uint64
		kind := "query"
		if isWrite {
			kind = "write"
			slowCnt = s.telemetry.slowWrites.Add(1)
		} else {
			slowCnt = s.telemetry.slowQueries.Add(1)
		}
		shouldLog := false
		s.telemetry.lastSlowMu.Lock()
		s.telemetry.lastSlowOp = op
		s.telemetry.lastSlowMs = ms
		s.telemetry.lastSlowAt = now.Format(time.RFC3339)
		if s.telemetry.lastSlowLogAt.IsZero() || now.Sub(s.telemetry.lastSlowLogAt) >= storageDiagMinInterval {
			s.telemetry.lastSlowLogAt = now
			shouldLog = true
		}
		s.telemetry.lastSlowMu.Unlock()
		if shouldLog {
			fields := map[string]string{
				"db":         "state",
				"kind":       kind,
				"op":         op,
				"durationMs": strconv.FormatInt(ms, 10),
				"slowTotal":  strconv.FormatUint(slowCnt, 10),
			}
			if err != nil {
				fields["error"] = err.Error()
			}
			s.emitStorageDiag("warn", "sqlite_slow_"+kind, fmt.Sprintf("Slow SQLite %s on %s (%dms)", kind, op, ms), fields)
		}
	}
}

func (s *Store) recordMaintenanceOutcome(rep StorageMaintenanceReport, err error) {
	if s == nil {
		return
	}
	now := time.Now().UTC()
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	s.telemetry.maintMu.Lock()
	s.telemetry.maintRuns++
	if err != nil {
		s.telemetry.maintErrors++
	}
	if rep.WALBusy > 0 {
		s.telemetry.maintBusy++
	}
	rec := MaintenanceTelemetry{
		LastRunAt:         now.Format(time.RFC3339),
		RunCount:          s.telemetry.maintRuns,
		ErrorCount:        s.telemetry.maintErrors,
		BusyCount:         s.telemetry.maintBusy,
		WALBytesBefore:    rep.WALBytesBefore,
		WALBytesAfter:     rep.WALBytesAfter,
		WALCheckpointMode: rep.WALCheckpointMode,
		WALBusy:           rep.WALBusy,
		WALLocked:         rep.WALLocked,
		WALCheckpointed:   rep.WALCheckpointed,
		DurationMs:        rep.Duration.Milliseconds(),
		LastError:         errStr,
	}
	s.telemetry.lastMaint = rec
	s.telemetry.maintMu.Unlock()

	if err != nil || rep.WALBusy > 0 || rep.WALBytesAfter >= WALWarnThresholdBytes || rep.WALBytesBefore >= WALWarnThresholdBytes {
		fields := map[string]string{
			"db":             "state",
			"mode":           rep.WALCheckpointMode,
			"walBytesBefore": strconv.FormatInt(rep.WALBytesBefore, 10),
			"walBytesAfter":  strconv.FormatInt(rep.WALBytesAfter, 10),
			"walBusy":        strconv.Itoa(rep.WALBusy),
			"durationMs":     strconv.FormatInt(rep.Duration.Milliseconds(), 10),
		}
		if errStr != "" {
			fields["error"] = errStr
		}
		event := "sqlite_wal_alert"
		msg := fmt.Sprintf("State SQLite WAL maintenance alert (busy=%d walBefore=%d walAfter=%d durationMs=%d)", rep.WALBusy, rep.WALBytesBefore, rep.WALBytesAfter, rep.Duration.Milliseconds())
		if err != nil {
			event = "sqlite_maintenance_error"
			msg = fmt.Sprintf("State SQLite maintenance failed: %s", errStr)
		}
		s.emitStorageDiag("warn", event, msg, fields)
	}
}

// TelemetrySnapshot returns a point-in-time snapshot of SQLite DB/WAL sizes,
// SQLITE_BUSY counts, slow write/query diagnostics, group-commit stats, and maintenance reports.
func (s *Store) TelemetrySnapshot() SQLiteTelemetrySnapshot {
	if s == nil {
		return SQLiteTelemetrySnapshot{}
	}
	var snap SQLiteTelemetrySnapshot
	if s.dbPath != "" && s.dbPath != ":memory:" {
		snap.DBName = filepath.Base(s.dbPath)
		if info, err := os.Stat(s.dbPath); err == nil && !info.IsDir() {
			snap.CurrentDBBytes = info.Size()
		}
		if info, err := os.Stat(s.dbPath + "-wal"); err == nil && !info.IsDir() {
			snap.CurrentWALBytes = info.Size()
		}
	} else if s.dbPath != "" {
		snap.DBName = s.dbPath
	}
	snap.BusyErrors = s.telemetry.busyErrors.Load()
	snap.SlowWrites = s.telemetry.slowWrites.Load()
	snap.SlowQueries = s.telemetry.slowQueries.Load()
	snap.MaxWriteMs = s.telemetry.maxWriteMs.Load()
	snap.MaxQueryMs = s.telemetry.maxQueryMs.Load()

	s.telemetry.lastSlowMu.RLock()
	snap.LastSlowOp = s.telemetry.lastSlowOp
	snap.LastSlowMs = s.telemetry.lastSlowMs
	snap.LastSlowAt = s.telemetry.lastSlowAt
	s.telemetry.lastSlowMu.RUnlock()

	s.telemetry.maintMu.RLock()
	snap.Maintenance = s.telemetry.lastMaint
	s.telemetry.maintMu.RUnlock()

	if s.taskEventGC != nil {
		snap.TaskEventGroupCommit = s.taskEventGC.stats()
	}
	if s.turnTelemetryGC != nil {
		snap.TurnTelemetryGroupCommit = s.turnTelemetryGC.stats()
	}
	return snap
}
