package eventlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	walTruncateThresholdBytes = 8 << 20 // 8 MiB
	staleTempBlobTTL          = time.Hour
)

// MaintenanceReport summarizes the outcome of Log.RunMaintenance.
type MaintenanceReport struct {
	EventCount         int64  `json:"eventCount"`
	BlobCount          int64  `json:"blobCount"`
	DBBytes            int64  `json:"dbBytes"`
	WALBytes           int64  `json:"walBytes"`
	WALCheckpointMode  string `json:"walCheckpointMode,omitempty"`
	OrphanBlobsCleaned int    `json:"orphanBlobsCleaned"`
}

// RunMaintenance performs periodic SQLite WAL hygiene, query-planner
// optimization, and stale temporary blob cleanup without touching committed
// events or blobs required by Negentropy mesh peers.
func (l *Log) RunMaintenance(ctx context.Context) (MaintenanceReport, error) {
	if err := l.ensureOpen(); err != nil {
		return MaintenanceReport{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return MaintenanceReport{}, err
	}

	var report MaintenanceReport

	if l.dbPath != "" && l.dbPath != ":memory:" {
		walPath := l.dbPath + "-wal"
		var walBefore int64
		if info, err := os.Stat(walPath); err == nil && !info.IsDir() {
			walBefore = info.Size()
		}
		mode := "PASSIVE"
		if walBefore > walTruncateThresholdBytes {
			mode = "TRUNCATE"
		}
		var busy, logPages, checkpointed int
		if err := l.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint("+mode+")").Scan(&busy, &logPages, &checkpointed); err != nil {
			return report, fmt.Errorf("eventlog wal_checkpoint(%s): %w", mode, err)
		}
		report.WALCheckpointMode = mode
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
