package state

import (
	"path/filepath"
	"testing"
)

func TestLocalizedNoticePersistenceAndCrossHostSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s1, err := NewStore(filepath.Join(dir, "node1", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore node1: %v", err)
	}
	defer s1.Close()

	s2, err := NewStore(filepath.Join(dir, "node2", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore node2: %v", err)
	}
	defer s2.Close()

	wantNotice := NewLocalizedNotice(NoticeSessionReset, map[string]string{"sessionId": "ses_prev_42"})
	saved, err := s1.AppendMessage(ChatMessage{
		BotID:      "alpha",
		SessionID:  "ses_prev_42",
		Role:       "system",
		From:       "system",
		Text:       "Session reset (previous: ses_prev_42). Workspace and memory/ preserved.",
		Notice:     wantNotice,
		OriginHost: "host-a",
	})
	if err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if !LocalizedNoticesEqual(saved.Notice, wantNotice) {
		t.Fatalf("saved.Notice = %+v, want %+v", saved.Notice, wantNotice)
	}

	listed, err := s1.ListMessages("alpha", 10)
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListMessages: len=%d err=%v", len(listed), err)
	}
	if !LocalizedNoticesEqual(listed[0].Notice, wantNotice) {
		t.Fatalf("reloaded Notice = %+v, want %+v", listed[0].Notice, wantNotice)
	}

	rows, _, err := s1.ExportMessagesSince(0, 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ExportMessagesSince: len=%d err=%v", len(rows), err)
	}
	if rows[0].NoticeJSON == "" {
		t.Fatalf("expected NoticeJSON to be exported, got empty")
	}
	if _, err := s2.ImportMessagesDetailed(rows); err != nil {
		t.Fatalf("ImportMessagesDetailed: %v", err)
	}
	synced, err := s2.ListMessages("alpha", 10)
	if err != nil || len(synced) != 1 {
		t.Fatalf("node2 ListMessages: len=%d err=%v", len(synced), err)
	}
	if !LocalizedNoticesEqual(synced[0].Notice, wantNotice) {
		t.Fatalf("synced Notice = %+v, want %+v", synced[0].Notice, wantNotice)
	}
}

func TestBotTaskStatusReasonPersistenceAndLedgerSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s1, err := NewStore(filepath.Join(dir, "t1", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore t1: %v", err)
	}
	defer s1.Close()

	s2, err := NewStore(filepath.Join(dir, "t2", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore t2: %v", err)
	}
	defer s2.Close()

	wantReason := NewLocalizedNotice(TaskReasonHostOffline, map[string]string{
		"host":   "mac-mini",
		"branch": "pebble/fix-1",
	})
	created, err := s1.CreateBotTask(BotTask{
		ID:           "tsk_reason_1",
		BotID:        "alpha",
		Kind:         TaskKindWorker,
		Title:        "Build fix",
		Prompt:       "fix build",
		Status:       TaskStatusPausedOffline,
		StatusReason: wantReason,
		OriginHost:   "host-a",
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	got, ok, err := s1.GetBotTaskFresh(created.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if !LocalizedNoticesEqual(got.StatusReason, wantReason) {
		t.Fatalf("StatusReason = %+v, want %+v", got.StatusReason, wantReason)
	}

	changed, err := s2.UpsertSyncedBotTask(got)
	if err != nil || !changed {
		t.Fatalf("UpsertSyncedBotTask: changed=%v err=%v", changed, err)
	}
	got2, ok, err := s2.GetBotTaskFresh(created.ID)
	if err != nil || !ok {
		t.Fatalf("node2 GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if !LocalizedNoticesEqual(got2.StatusReason, wantReason) {
		t.Fatalf("synced StatusReason = %+v, want %+v", got2.StatusReason, wantReason)
	}
}
