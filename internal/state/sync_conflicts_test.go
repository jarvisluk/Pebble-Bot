package state

import (
	"path/filepath"
	"testing"
)

func TestRecordSyncConflictSupersedesSameConflictPath(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	first, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/live-tools/tg_record.status.json",
		LocalHost:    "predator",
		RemoteHost:   "mac-mini",
		WinnerSHA:    "w1",
		ConflictSHA:  "c1",
		ConflictPath: "workspaces/echo/live-tools/tg_record.status.conflict-mac-mini.json",
	})
	if err != nil {
		t.Fatalf("first RecordSyncConflict: %v", err)
	}

	second, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/live-tools/tg_record.status.json",
		LocalHost:    "predator",
		RemoteHost:   "mac-mini",
		WinnerSHA:    "w2",
		ConflictSHA:  "c2",
		ConflictPath: "workspaces/echo/live-tools/tg_record.status.conflict-mac-mini.json",
	})
	if err != nil {
		t.Fatalf("second RecordSyncConflict: %v", err)
	}

	otherHost, err := st.RecordSyncConflict(SyncConflict{
		Path:         "workspaces/echo/live-tools/tg_record.status.json",
		LocalHost:    "predator",
		RemoteHost:   "r9000p",
		WinnerSHA:    "w2",
		ConflictSHA:  "c3",
		ConflictPath: "workspaces/echo/live-tools/tg_record.status.conflict-r9000p.json",
	})
	if err != nil {
		t.Fatalf("otherHost RecordSyncConflict: %v", err)
	}

	unresolved, err := st.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts(false): %v", err)
	}
	if len(unresolved) != 2 {
		t.Fatalf("expected 2 unresolved conflicts (latest mac-mini + r9000p), got %d: %+v", len(unresolved), unresolved)
	}
	gotIDs := map[string]bool{}
	for _, c := range unresolved {
		gotIDs[c.ConflictID] = true
	}
	if !gotIDs[second.ConflictID] || !gotIDs[otherHost.ConflictID] {
		t.Fatalf("unexpected unresolved conflict IDs: %+v", gotIDs)
	}

	superseded, ok, err := st.GetSyncConflict(first.ConflictID)
	if err != nil || !ok {
		t.Fatalf("GetSyncConflict(%s): ok=%v err=%v", first.ConflictID, ok, err)
	}
	if superseded.Status != "resolved" || superseded.Resolution != "superseded" {
		t.Fatalf("expected first conflict to be resolved/superseded, got status=%q resolution=%q", superseded.Status, superseded.Resolution)
	}
}

func TestSyncConflictsLegacySchemaMigrationAndResolutionSync(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// Simulate an older DB whose sync_conflicts table lacks winner_host, conflict_host, resolved_by.
	stInit, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore init: %v", err)
	}
	if _, err := stInit.DB().Exec(`DROP TABLE sync_conflicts`); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := stInit.DB().Exec(`
		CREATE TABLE sync_conflicts (
			conflict_id   TEXT PRIMARY KEY,
			path          TEXT NOT NULL,
			local_host    TEXT NOT NULL DEFAULT '',
			remote_host   TEXT NOT NULL DEFAULT '',
			winner_sha    TEXT NOT NULL DEFAULT '',
			conflict_sha  TEXT NOT NULL DEFAULT '',
			conflict_path TEXT NOT NULL DEFAULT '',
			status        TEXT NOT NULL DEFAULT 'unresolved',
			resolution    TEXT NOT NULL DEFAULT '',
			created_at    TEXT NOT NULL,
			resolved_at   TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO sync_conflicts(conflict_id, path, local_host, remote_host, conflict_path, status, created_at)
		VALUES ('cf_legacy_1', 'workspaces/ops/old.md', 'host-a', 'host-b', 'workspaces/ops/old.conflict-host-b.md', 'unresolved', '2026-12-01T00:00:00Z');
	`); err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	// Reset schema version marker so NewStore re-runs migrations on reopen.
	_, _ = stInit.DB().Exec(`DELETE FROM meta WHERE key = 'schema_version'`)
	_ = stInit.Close()

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reopen legacy store: %v", err)
	}
	defer st.Close()

	got, ok, err := st.GetSyncConflict("cf_legacy_1")
	if err != nil || !ok {
		t.Fatalf("GetSyncConflict legacy: ok=%v err=%v", ok, err)
	}
	if got.RemoteHost != "host-b" || got.WinnerHost != "" || got.ConflictHost != "" {
		t.Fatalf("unexpected legacy row after migration: %+v", got)
	}

	resolved, err := st.ResolveSyncConflictBy("cf_legacy_1", "keep_local", "host-a")
	if err != nil {
		t.Fatalf("ResolveSyncConflictBy: %v", err)
	}
	if resolved.ResolvedBy != "host-a" || resolved.Status != "resolved" || resolved.Resolution != "keep_local" {
		t.Fatalf("unexpected resolved row: %+v", resolved)
	}
}
