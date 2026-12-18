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
