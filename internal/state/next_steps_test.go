package state

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestMessageNextStepsSQLiteRoundtripAndUpdate(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	card := &NextStepCard{
		Title: "Where next?",
		Options: []NextStepOption{
			{ID: "a", Label: "Option A", Description: "Fast path", Prompt: "Do A", Style: "primary"},
			{ID: "b", Label: "Option B", Description: "Safe path", Prompt: "Do B", Style: "secondary"},
		},
	}
	saved, err := store.AppendMessage(ChatMessage{
		BotID:     "bot1",
		Role:      "assistant",
		Text:      "Summary",
		NextSteps: card,
	})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	got, ok, err := store.GetMessageByUID(saved.ID)
	if err != nil || !ok {
		t.Fatalf("GetMessageByUID failed: ok=%v err=%v", ok, err)
	}
	if got.NextSteps == nil || got.NextSteps.Title != "Where next?" || len(got.NextSteps.Options) != 2 || got.NextSteps.Options[0].Prompt != "Do A" {
		t.Fatalf("unexpected NextSteps after roundtrip: %+v", got.NextSteps)
	}

	_, verBefore := store.BotMessageVersion("bot1")
	card.SelectedOptionID = "a"
	card.SelectedLabel = "Option A"
	card.SelectedAt = "2026-12-16T10:00:00Z"
	updated, err := store.UpdateMessageNextSteps(saved.ID, card)
	if err != nil {
		t.Fatalf("UpdateMessageNextSteps failed: %v", err)
	}
	_, verAfter := store.BotMessageVersion("bot1")
	if verAfter <= verBefore {
		t.Fatalf("expected bot message version bump: before=%d after=%d", verBefore, verAfter)
	}
	if updated.NextSteps == nil || updated.NextSteps.SelectedOptionID != "a" || updated.NextSteps.SelectedLabel != "Option A" {
		t.Fatalf("unexpected updated NextSteps: %+v", updated.NextSteps)
	}
}

func TestImportMessagesDetailedNextStepsMonotonicMerge(t *testing.T) {
	t.Parallel()
	storeA, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	unselected := &NextStepCard{
		Title: "Next",
		Options: []NextStepOption{
			{ID: "a", Label: "A", Prompt: "Prompt A", Style: "primary"},
			{ID: "b", Label: "B", Prompt: "Prompt B", Style: "secondary"},
		},
	}
	saved, err := storeA.AppendMessage(ChatMessage{
		ID:        "msg_ns_sync_1",
		BotID:     "bot1",
		Role:      "assistant",
		Text:      "Done.",
		NextSteps: unselected,
	})
	if err != nil {
		t.Fatal(err)
	}

	exported, _, err := storeA.ExportMessagesSince(0, 100)
	if err != nil || len(exported) != 1 {
		t.Fatalf("ExportMessagesSince: len=%d err=%v", len(exported), err)
	}
	imp1, err := storeB.ImportMessagesDetailed(exported)
	if err != nil || len(imp1.Inserted) != 1 || imp1.Inserted[0].NextSteps == nil {
		t.Fatalf("initial import failed: %+v err=%v", imp1, err)
	}

	// Transition unselected -> selected ("a") must merge monotonically.
	selectedA := *unselected
	selectedA.SelectedOptionID = "a"
	selectedA.SelectedLabel = "A"
	selectedA.SelectedAt = "2026-12-16T10:05:00Z"
	if _, err := storeA.UpdateMessageNextSteps(saved.ID, &selectedA); err != nil {
		t.Fatal(err)
	}
	exportedSel, err := storeA.ExportMessagesByUIDs([]string{saved.ID}, "")
	if err != nil || len(exportedSel) != 1 {
		t.Fatalf("ExportMessagesByUIDs: len=%d err=%v", len(exportedSel), err)
	}
	imp2, err := storeB.ImportMessagesDetailed(exportedSel)
	if err != nil || imp2.Affected != 1 || len(imp2.Updated) != 1 || imp2.Updated[0].NextSteps.SelectedOptionID != "a" {
		t.Fatalf("expected monotonic upgrade to selected=a, got %+v err=%v", imp2, err)
	}

	// Re-importing unselected or a conflicting selection ("b") must NOT overwrite "a".
	selectedB := *unselected
	selectedB.SelectedOptionID = "b"
	selectedB.SelectedLabel = "B"
	selectedB.SelectedAt = "2026-12-16T10:06:00Z"
	rawB, _ := json.Marshal(selectedB)
	conflictRow := exportedSel[0]
	conflictRow.NextStepsJSON = string(rawB)
	imp3, err := storeB.ImportMessagesDetailed([]SyncMessageRow{exported[0], conflictRow})
	if err != nil {
		t.Fatal(err)
	}
	if imp3.Affected != 0 {
		t.Fatalf("expected 0 affected on stale/conflicting selection, got %d", imp3.Affected)
	}
	finalMsg, ok, err := storeB.GetMessageByUID(saved.ID)
	if err != nil || !ok || finalMsg.NextSteps == nil || finalMsg.NextSteps.SelectedOptionID != "a" {
		t.Fatalf("expected SelectedOptionID to remain 'a', got %+v", finalMsg.NextSteps)
	}
}
