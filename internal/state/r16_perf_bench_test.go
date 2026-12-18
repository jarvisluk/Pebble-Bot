package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func newR16BenchStore(b *testing.B) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

func BenchmarkR16_ExportMessagesExclOriginIdle_Before(b *testing.B) {
	st := newR16BenchStore(b)
	for i := 0; i < 20; i++ {
		_, err := st.AppendMessage(ChatMessage{
			BotID:      "ops",
			Role:       "assistant",
			Text:       fmt.Sprintf("msg-%d", i),
			OriginHost: "mac-mini",
			CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			b.Fatalf("AppendMessage: %v", err)
		}
	}
	_, cur, err := st.ExportMessagesSinceExcludingOrigin(0, 100, "macbook")
	if err != nil {
		b.Fatalf("seed export: %v", err)
	}
	savedMax := st.stmtMaxMessageID
	savedExcl := st.stmtExportMessagesSinceExclOrigin
	st.stmtMaxMessageID = nil
	st.stmtExportMessagesSinceExclOrigin = nil
	defer func() {
		st.stmtMaxMessageID = savedMax
		st.stmtExportMessagesSinceExclOrigin = savedExcl
	}()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, next, err := st.ExportMessagesSinceExcludingOrigin(cur, 100, "macbook")
		if err != nil || len(msgs) != 0 || next != cur {
			b.Fatalf("unexpected: len=%d next=%d err=%v", len(msgs), next, err)
		}
	}
}

func BenchmarkR16_ExportMessagesExclOriginIdle_After(b *testing.B) {
	st := newR16BenchStore(b)
	for i := 0; i < 20; i++ {
		_, err := st.AppendMessage(ChatMessage{
			BotID:      "ops",
			Role:       "assistant",
			Text:       fmt.Sprintf("msg-%d", i),
			OriginHost: "mac-mini",
			CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			b.Fatalf("AppendMessage: %v", err)
		}
	}
	_, cur, err := st.ExportMessagesSinceExcludingOrigin(0, 100, "macbook")
	if err != nil {
		b.Fatalf("seed export: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, next, err := st.ExportMessagesSinceExcludingOrigin(cur, 100, "macbook")
		if err != nil || len(msgs) != 0 || next != cur {
			b.Fatalf("unexpected: len=%d next=%d err=%v", len(msgs), next, err)
		}
	}
}

func BenchmarkR16_ListSyncFilesCold_Before(b *testing.B) {
	st := newR16BenchStore(b)
	recs := make([]SyncFileRecord, 64)
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range recs {
		recs[i] = SyncFileRecord{
			Path:      fmt.Sprintf("workspaces/ops/doc-%03d.md", i),
			SHA256:    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Size:      1024,
			MTimeUnix: 1700000000 + int64(i),
			VCJSON:    `{"mac-mini":1}`,
			UpdatedBy: "mac-mini",
			UpdatedAt: now,
		}
	}
	if err := st.UpsertSyncFilesBatch(recs); err != nil {
		b.Fatalf("UpsertSyncFilesBatch: %v", err)
	}
	saved := st.stmtListSyncFiles
	st.stmtListSyncFiles = nil
	defer func() { st.stmtListSyncFiles = saved }()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.syncFilesCache.bump()
		list, err := st.ListSyncFiles()
		if err != nil || len(list) != len(recs) {
			b.Fatalf("ListSyncFiles: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR16_ListSyncFilesCold_After(b *testing.B) {
	st := newR16BenchStore(b)
	recs := make([]SyncFileRecord, 64)
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range recs {
		recs[i] = SyncFileRecord{
			Path:      fmt.Sprintf("workspaces/ops/doc-%03d.md", i),
			SHA256:    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Size:      1024,
			MTimeUnix: 1700000000 + int64(i),
			VCJSON:    `{"mac-mini":1}`,
			UpdatedBy: "mac-mini",
			UpdatedAt: now,
		}
	}
	if err := st.UpsertSyncFilesBatch(recs); err != nil {
		b.Fatalf("UpsertSyncFilesBatch: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.syncFilesCache.bump()
		list, err := st.ListSyncFiles()
		if err != nil || len(list) != len(recs) {
			b.Fatalf("ListSyncFiles: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR16_UpsertBotHostAffinity_Before(b *testing.B) {
	st := newR16BenchStore(b)
	saved := st.stmtUpsertBotHostAffinity
	st.stmtUpsertBotHostAffinity = nil
	defer func() { st.stmtUpsertBotHostAffinity = saved }()
	rec := BotHostAffinity{
		BotID:     "ops",
		HostID:    "mac-mini",
		Source:    BotHostAffinitySourceTurn,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.UpsertBotHostAffinity(rec); err != nil {
			b.Fatalf("UpsertBotHostAffinity: %v", err)
		}
	}
}

func BenchmarkR16_UpsertBotHostAffinity_After(b *testing.B) {
	st := newR16BenchStore(b)
	rec := BotHostAffinity{
		BotID:     "ops",
		HostID:    "mac-mini",
		Source:    BotHostAffinitySourceTurn,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.UpsertBotHostAffinity(rec); err != nil {
			b.Fatalf("UpsertBotHostAffinity: %v", err)
		}
	}
}

func BenchmarkR16_UpsertBotLatestStage_Before(b *testing.B) {
	st := newR16BenchStore(b)
	saved := st.stmtUpsertBotLatestStage
	st.stmtUpsertBotLatestStage = nil
	defer func() { st.stmtUpsertBotLatestStage = saved }()
	ref := StageRef{
		Kind:      "task",
		Title:     "Build & Verify",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertBotLatestStage("ops", ref); err != nil {
			b.Fatalf("UpsertBotLatestStage: %v", err)
		}
	}
}

func BenchmarkR16_UpsertBotLatestStage_After(b *testing.B) {
	st := newR16BenchStore(b)
	ref := StageRef{
		Kind:      "task",
		Title:     "Build & Verify",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertBotLatestStage("ops", ref); err != nil {
			b.Fatalf("UpsertBotLatestStage: %v", err)
		}
	}
}
