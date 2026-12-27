package state

import (
	"path/filepath"
	"testing"
)

func TestDeletePendingTaskWakesByTaskIDs(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	rows := []PendingTaskWakeRow{
		{BotID: "botA", TaskID: "t1", Summary: "s1", Hop: 1},
		{BotID: "botA", TaskID: "t2", Summary: "s2", Hop: 1},
		{BotID: "botA", TaskID: "t3", Summary: "s3", Hop: 1},
		{BotID: "botB", TaskID: "t1", Summary: "b1", Hop: 1},
	}
	for _, r := range rows {
		if err := st.UpsertPendingTaskWake(r); err != nil {
			t.Fatalf("UpsertPendingTaskWake(%+v): %v", r, err)
		}
	}

	if err := st.DeletePendingTaskWakesByTaskIDs("botA", []string{"t1", "t2", "t1", ""}); err != nil {
		t.Fatalf("DeletePendingTaskWakesByTaskIDs: %v", err)
	}

	got, err := st.ListAllPendingTaskWakes()
	if err != nil {
		t.Fatalf("ListAllPendingTaskWakes: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 remaining rows, got %d: %+v", len(got), got)
	}
	seen := make(map[string]bool, len(got))
	for _, r := range got {
		seen[r.BotID+":"+r.TaskID] = true
	}
	if !seen["botA:t3"] || !seen["botB:t1"] {
		t.Fatalf("unexpected remaining rows: %+v", got)
	}
}
