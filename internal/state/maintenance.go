package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaintenanceInterval          = time.Hour
	defaultMaintenanceInitialDelay      = 5 * time.Minute
	defaultMaxTurnOutboxRows            = 2000
	defaultTurnOutboxMaxAge             = 7 * 24 * time.Hour
	defaultMaxRoutineRunsPerRoutine     = 200
	defaultRoutineRunsMaxAge            = 30 * 24 * time.Hour
	defaultMaxTaskEventRows             = 50000
	defaultTaskEventsMaxAge             = 30 * 24 * time.Hour
	defaultTurnTelemetryMaxAge          = 90 * 24 * time.Hour
	defaultSyncConflictsMaxAge          = 30 * 24 * time.Hour
	defaultContextRotationsMaxAge       = 90 * 24 * time.Hour
	defaultMaxContextRotationRows       = 5000
	defaultAgentDeliveriesMaxAge        = 30 * 24 * time.Hour
	defaultWALTruncateThresholdBytes    = 8 * 1024 * 1024 // 8 MiB
	defaultIncrementalVacuumPages       = 200
)

// StorageMaintenanceOptions configures periodic pruning and SQLite maintenance
// performed by Store.RunStorageMaintenance. Zero values fall back to safe defaults.
type StorageMaintenanceOptions struct {
	MaxTurnOutboxRows         int
	TurnOutboxMaxAge          time.Duration
	MaxRoutineRunsPerRoutine  int
	RoutineRunsMaxAge         time.Duration
	MaxTaskEventRows          int
	TaskEventsMaxAge          time.Duration
	TurnTelemetryMaxAge       time.Duration
	SyncConflictsMaxAge       time.Duration
	ContextRotationsMaxAge    time.Duration
	MaxContextRotationRows    int
	AgentDeliveriesMaxAge     time.Duration
	WALTruncateThresholdBytes int64
	IncrementalVacuumPages    int
	SkipWALCheckpoint         bool
	SkipOptimize              bool
	ProjectRoot               string
	Now                       time.Time
}

// StorageMaintenanceReport summarizes work performed by a single maintenance pass.
type StorageMaintenanceReport struct {
	TurnOutboxPruned             int64
	RoutineRunsPruned            int64
	TaskEventsPruned             int64
	TurnTelemetryPruned          int64
	SyncConflictsMissingArchived int64
	SyncConflictsPruned          int64
	ContextRotationsPruned       int64
	AgentDeliveriesPruned        int64
	WALBytesBefore         int64
	WALBytesAfter          int64
	WALCheckpointMode      string
	WALBusy                int
	WALLocked              int
	WALCheckpointed        int
	IncrementalVacuumed    bool
	Optimized              bool
	Duration               time.Duration
}

func (o StorageMaintenanceOptions) withDefaults() StorageMaintenanceOptions {
	if o.MaxTurnOutboxRows <= 0 {
		o.MaxTurnOutboxRows = defaultMaxTurnOutboxRows
	}
	if o.TurnOutboxMaxAge <= 0 {
		o.TurnOutboxMaxAge = defaultTurnOutboxMaxAge
	}
	if o.MaxRoutineRunsPerRoutine <= 0 {
		o.MaxRoutineRunsPerRoutine = defaultMaxRoutineRunsPerRoutine
	}
	if o.RoutineRunsMaxAge <= 0 {
		o.RoutineRunsMaxAge = defaultRoutineRunsMaxAge
	}
	if o.MaxTaskEventRows <= 0 {
		o.MaxTaskEventRows = defaultMaxTaskEventRows
	}
	if o.TaskEventsMaxAge <= 0 {
		o.TaskEventsMaxAge = defaultTaskEventsMaxAge
	}
	if o.TurnTelemetryMaxAge <= 0 {
		o.TurnTelemetryMaxAge = defaultTurnTelemetryMaxAge
	}
	if o.SyncConflictsMaxAge <= 0 {
		o.SyncConflictsMaxAge = defaultSyncConflictsMaxAge
	}
	if o.ContextRotationsMaxAge <= 0 {
		o.ContextRotationsMaxAge = defaultContextRotationsMaxAge
	}
	if o.MaxContextRotationRows <= 0 {
		o.MaxContextRotationRows = defaultMaxContextRotationRows
	}
	if o.AgentDeliveriesMaxAge <= 0 {
		o.AgentDeliveriesMaxAge = defaultAgentDeliveriesMaxAge
	}
	if o.WALTruncateThresholdBytes <= 0 {
		o.WALTruncateThresholdBytes = defaultWALTruncateThresholdBytes
	}
	if o.IncrementalVacuumPages <= 0 {
		o.IncrementalVacuumPages = defaultIncrementalVacuumPages
	}
	if o.Now.IsZero() {
		o.Now = time.Now().UTC()
	} else {
		o.Now = o.Now.UTC()
	}
	return o
}

// RunStorageMaintenance prunes unbounded log/queue/history tables while preserving
// uninjected routine receipts and active task events, checkpoints the WAL, runs
// incremental_vacuum when enabled, and executes PRAGMA optimize.
func (s *Store) RunStorageMaintenance(ctx context.Context, opts StorageMaintenanceOptions) (rep StorageMaintenanceReport, retErr error) {
	if s == nil || s.db == nil {
		return rep, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return rep, err
	}

	start := time.Now()
	defer func() {
		if rep.Duration == 0 {
			rep.Duration = time.Since(start)
		}
		s.recordMaintenanceOutcome(rep, retErr)
	}()
	opts = opts.withDefaults()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return rep, fmt.Errorf("begin storage maintenance tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Prune turn_outbox: keep only rows within TurnOutboxMaxAge AND at most MaxTurnOutboxRows.
	outboxCutoff := formatFixedUTC(opts.Now.Add(-opts.TurnOutboxMaxAge))
	if res, err := tx.ExecContext(ctx, `DELETE FROM turn_outbox WHERE created_at < ?`, outboxCutoff); err != nil {
		return rep, fmt.Errorf("prune turn_outbox by age: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.TurnOutboxPruned += n
	}
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM turn_outbox
		WHERE seq <= (
			SELECT seq FROM turn_outbox ORDER BY seq DESC LIMIT 1 OFFSET ?
		)
	`, opts.MaxTurnOutboxRows); err != nil {
		return rep, fmt.Errorf("prune turn_outbox by count: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.TurnOutboxPruned += n
	}

	// 2. Prune routine_runs: delete rows older than RoutineRunsMaxAge or beyond the
	// latest MaxRoutineRunsPerRoutine per (bot_id, routine_id), while NEVER deleting
	// pending uninjected receipts (delivery = 'receipt' AND injected_at = '').
	routineCutoff := formatFixedUTC(opts.Now.Add(-opts.RoutineRunsMaxAge))
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM routine_runs
		WHERE started_at < ?
		  AND NOT (delivery = 'receipt' AND injected_at = '')
	`, routineCutoff); err != nil {
		return rep, fmt.Errorf("prune routine_runs by age: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.RoutineRunsPruned += n
	}
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM routine_runs
		WHERE NOT (delivery = 'receipt' AND injected_at = '')
		  AND id IN (
			SELECT id FROM (
				SELECT id,
				       ROW_NUMBER() OVER (PARTITION BY bot_id, routine_id ORDER BY started_at DESC, id DESC) AS rn
				FROM routine_runs
			)
			WHERE rn > ?
		  )
	`, opts.MaxRoutineRunsPerRoutine); err != nil {
		return rep, fmt.Errorf("prune routine_runs per routine: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.RoutineRunsPruned += n
	}

	// 3. Prune bot_task_events: delete events older than TaskEventsMaxAge belonging to
	// terminal (or deleted) tasks, and cap total rows at MaxTaskEventRows while never
	// pruning events belonging to active/non-terminal tasks.
	taskEventsCutoff := formatFixedUTC(opts.Now.Add(-opts.TaskEventsMaxAge))
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM bot_task_events
		WHERE created_at < ?
		  AND NOT EXISTS (
			SELECT 1 FROM bot_tasks t
			WHERE t.id = bot_task_events.task_id
			  AND t.status NOT IN ('completed', 'failed', 'cancelled')
		  )
	`, taskEventsCutoff); err != nil {
		return rep, fmt.Errorf("prune bot_task_events by age: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.TaskEventsPruned += n
	}
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM bot_task_events
		WHERE seq <= (
			SELECT seq FROM bot_task_events ORDER BY seq DESC LIMIT 1 OFFSET ?
		)
		  AND NOT EXISTS (
			SELECT 1 FROM bot_tasks t
			WHERE t.id = bot_task_events.task_id
			  AND t.status NOT IN ('completed', 'failed', 'cancelled')
		  )
	`, opts.MaxTaskEventRows); err != nil {
		return rep, fmt.Errorf("prune bot_task_events by count: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.TaskEventsPruned += n
	}

	// 3b. Prune turn_telemetry rows older than TurnTelemetryMaxAge (default 90 days).
	telemetryCutoff := formatFixedUTC(opts.Now.Add(-opts.TurnTelemetryMaxAge))
	if res, err := tx.ExecContext(ctx, `DELETE FROM turn_telemetry WHERE created_at < ?`, telemetryCutoff); err != nil {
		return rep, fmt.Errorf("prune turn_telemetry by age: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.TurnTelemetryPruned += n
	}

	// 3c-pre. Reconcile unresolved sync_conflicts whose conflict_path file is missing on disk.
	projectRoot := strings.TrimSpace(opts.ProjectRoot)
	if projectRoot == "" {
		projectRoot = s.ProjectRoot()
	}
	if projectRoot != "" {
		archived, rErr := reconcileMissingSyncConflictsTx(ctx, tx, projectRoot, opts.Now)
		if rErr != nil {
			return rep, fmt.Errorf("reconcile missing sync_conflicts: %w", rErr)
		}
		rep.SyncConflictsMissingArchived = archived
	}

	// 3c. Prune resolved/superseded sync_conflicts older than SyncConflictsMaxAge (default 30 days).
	syncConflictsCutoff := formatFixedUTC(opts.Now.Add(-opts.SyncConflictsMaxAge))
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM sync_conflicts
		WHERE status IN ('resolved', 'superseded')
		  AND (CASE WHEN resolved_at != '' THEN resolved_at ELSE created_at END) < ?
	`, syncConflictsCutoff); err != nil {
		return rep, fmt.Errorf("prune sync_conflicts: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.SyncConflictsPruned += n
	}

	// 3d. Prune context_rotations older than ContextRotationsMaxAge and cap total rows at MaxContextRotationRows.
	rotationsCutoff := formatFixedUTC(opts.Now.Add(-opts.ContextRotationsMaxAge))
	if res, err := tx.ExecContext(ctx, `DELETE FROM context_rotations WHERE created_at < ?`, rotationsCutoff); err != nil {
		return rep, fmt.Errorf("prune context_rotations by age: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.ContextRotationsPruned += n
	}
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM context_rotations
		WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (ORDER BY created_at DESC, id DESC) AS rn
				FROM context_rotations
			)
			WHERE rn > ?
		)
	`, opts.MaxContextRotationRows); err != nil {
		return rep, fmt.Errorf("prune context_rotations by count: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.ContextRotationsPruned += n
	}

	// 3e. Prune terminal agent_deliveries ('acked', 'dead') older than AgentDeliveriesMaxAge (default 30 days).
	deliveriesCutoff := formatFixedUTC(opts.Now.Add(-opts.AgentDeliveriesMaxAge))
	if res, err := tx.ExecContext(ctx, `
		DELETE FROM agent_deliveries
		WHERE status IN ('acked', 'dead')
		  AND (CASE WHEN updated_at != '' THEN updated_at ELSE created_at END) < ?
	`, deliveriesCutoff); err != nil {
		return rep, fmt.Errorf("prune agent_deliveries: %w", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		rep.AgentDeliveriesPruned += n
	}

	if err := tx.Commit(); err != nil {
		return rep, fmt.Errorf("commit storage maintenance tx: %w", err)
	}
	if rep.SyncConflictsMissingArchived > 0 || rep.SyncConflictsPruned > 0 {
		s.syncConflictsCache.bump()
	}
	if rep.RoutineRunsPruned > 0 {
		s.routineErrCache.bump()
		s.latestRoutineRunCache.bump()
		s.routineSlotDoneCache.bump()
	}

	isFileDB := s.dbPath != "" && s.dbPath != ":memory:"

	// 4. WAL checkpoint (file-backed DBs only).
	if isFileDB && !opts.SkipWALCheckpoint {
		walPath := s.dbPath + "-wal"
		if st, err := os.Stat(walPath); err == nil {
			rep.WALBytesBefore = st.Size()
		}
		mode := "PASSIVE"
		if rep.WALBytesBefore >= opts.WALTruncateThresholdBytes {
			mode = "TRUNCATE"
		}
		rep.WALCheckpointMode = mode
		var busy, logPages, checkpointed int
		if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(`+mode+`)`).Scan(&busy, &logPages, &checkpointed); err != nil {
			return rep, fmt.Errorf("wal_checkpoint(%s): %w", mode, err)
		}
		rep.WALBusy = busy
		rep.WALLocked = logPages
		rep.WALCheckpointed = checkpointed
		if st, err := os.Stat(walPath); err == nil {
			rep.WALBytesAfter = st.Size()
		}
	}

	// 5. Incremental vacuum if auto_vacuum is INCREMENTAL (mode 2).
	if isFileDB && opts.IncrementalVacuumPages > 0 {
		var avMode int
		if err := s.db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&avMode); err != nil {
			if ctx.Err() == nil {
				log.Printf("[state] query PRAGMA auto_vacuum failed: %v", err)
			}
		} else if avMode == 2 {
			if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, opts.IncrementalVacuumPages)); err != nil {
				if ctx.Err() == nil {
					log.Printf("[state] PRAGMA incremental_vacuum(%d) failed: %v", opts.IncrementalVacuumPages, err)
				}
			} else {
				rep.IncrementalVacuumed = true
			}
		}
	}

	// 6. Update SQLite query planner statistics and shrink idle page cache.
	if !opts.SkipOptimize {
		if _, err := s.db.ExecContext(ctx, `PRAGMA optimize`); err != nil {
			return rep, fmt.Errorf("pragma optimize: %w", err)
		}
		rep.Optimized = true
	}
	s.ShrinkMemory(ctx)

	rep.Duration = time.Since(start)
	return rep, nil
}

func isConflictCopyMissingOnDisk(projectRoot, relPath string) bool {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return false
	}
	rel := strings.TrimSpace(relPath)
	if rel == "" {
		return true
	}
	clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") {
		return true
	}
	abs := filepath.Join(root, filepath.FromSlash(clean))
	relCheck, err := filepath.Rel(root, abs)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return true
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return true
	}
	return false
}

func reconcileMissingSyncConflictsTx(ctx context.Context, tx *sql.Tx, projectRoot string, now time.Time) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT conflict_id, conflict_path
		FROM sync_conflicts
		WHERE status = 'unresolved'
	`)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		id           string
		conflictPath string
	}
	var missingIDs []string
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.conflictPath); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if isConflictCopyMissingOnDisk(projectRoot, c.conflictPath) {
			missingIDs = append(missingIDs, c.id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	if len(missingIDs) == 0 {
		return 0, nil
	}
	resolvedAt := formatFixedUTC(now)
	var archived int64
	for _, id := range missingIDs {
		res, err := tx.ExecContext(ctx, `
			UPDATE sync_conflicts
			SET status = 'resolved', resolution = 'missing_copy', resolved_at = ?
			WHERE conflict_id = ? AND status = 'unresolved'
		`, resolvedAt, id)
		if err != nil {
			return archived, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			archived += n
		}
	}
	return archived, nil
}

// ShrinkMemory asks SQLite to release as much cached page memory as possible
// across both the write connection and read-only reader pool.
func (s *Store) ShrinkMemory(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if s.db != nil {
		_, _ = s.db.ExecContext(ctx, `PRAGMA shrink_memory`)
	}
	if s.readDB != nil && s.readDB != s.db {
		_, _ = s.readDB.ExecContext(ctx, `PRAGMA shrink_memory`)
	}
}

var maintenanceLoops sync.Map

// StartMaintenanceLoop starts a single background goroutine per Store that runs
// RunStorageMaintenance periodically until ctx is canceled. Calling it multiple
// times on the same Store is a no-op while an active loop is running. It is safe
// on :memory: stores and delays the first run so hub startup is never slowed.
func (s *Store) StartMaintenanceLoop(ctx context.Context, interval time.Duration) {
	if s == nil || s.db == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if interval <= 0 {
		interval = defaultMaintenanceInterval
	}
	if _, loaded := maintenanceLoops.LoadOrStore(s, struct{}{}); loaded {
		return
	}

	runOnce := func() {
		if _, err := s.RunStorageMaintenance(ctx, StorageMaintenanceOptions{}); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[state] periodic storage maintenance failed: %v", err)
		}
	}

	initialDelay := min(defaultMaintenanceInitialDelay, interval)
	go func() {
		defer maintenanceLoops.Delete(s)
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			runOnce()
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
}
