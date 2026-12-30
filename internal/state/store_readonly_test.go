package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNewReadOnlyStoreMissingDoesNotCreateFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")
	st, err := NewReadOnlyStore(stateFile)
	if !errors.Is(err, os.ErrNotExist) || st != nil {
		t.Fatalf("NewReadOnlyStore(missing) = (%v, %v), want (nil, os.ErrNotExist)", st, err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "state")); !os.IsNotExist(statErr) {
		t.Fatalf("NewReadOnlyStore must not create state directory, statErr=%v", statErr)
	}
}

func TestNewReadOnlyStoreReadsSessionsAndRejectsWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")

	rw, err := NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer rw.Close()

	if _, err := rw.RecordTurn("forge", "rt-sess-1", 0.1234); err != nil {
		t.Fatalf("RecordTurn: %v", err)
	}
	tk, err := rw.CreateBotTask(BotTask{
		BotID:  "forge",
		Kind:   TaskKindWorker,
		Prompt: "do work",
		Status: TaskStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	ro, err := NewReadOnlyStore(stateFile)
	if err != nil {
		t.Fatalf("NewReadOnlyStore: %v", err)
	}
	defer ro.Close()

	rec, ok := ro.Get("forge")
	if !ok {
		t.Fatal("expected read-only store to read active session for forge")
	}
	if rec.SessionID != "rt-sess-1" || rec.TurnCount != 1 {
		t.Fatalf("unexpected session record: %+v", rec)
	}

	if _, err := ro.BumpBotTaskDispatchSeq(tk.ID); err == nil {
		t.Fatal("expected BumpBotTaskDispatchSeq on read-only store to fail")
	}
	if err := ro.UpdateBotTask(tk); err == nil {
		t.Fatal("expected UpdateBotTask on read-only store to fail")
	}
}
