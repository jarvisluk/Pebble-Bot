package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedR8BenchStore(b *testing.B, fileBacked bool) *Store {
	b.Helper()
	path := ":memory:"
	if fileBacked {
		path = filepath.Join(b.TempDir(), "hub.db")
	}
	st, err := NewStore(path)
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	now := formatFixedUTC(time.Now())
	files := make([]SyncFileRecord, 200)
	for i := range files {
		files[i] = SyncFileRecord{
			Path:      fmt.Sprintf("workspaces/bot-%02d/notes/doc-%03d.md", i%10, i),
			SHA256:    fmt.Sprintf("%064x", i+1),
			Size:      int64(1024 + i*17),
			MTimeUnix: 1734480000 + int64(i),
			VCJSON:    fmt.Sprintf(`{"mac-mini":%d,"predator":%d}`, i+1, i),
			UpdatedBy: "mac-mini",
			UpdatedAt: now,
		}
	}
	if err := st.UpsertSyncFilesBatch(files); err != nil {
		b.Fatalf("UpsertSyncFilesBatch: %v", err)
	}

	meta := PortableMetaState{
		PrimaryBotID:        "bot-00",
		PrimaryBotUpdatedAt: now,
		Bots:                make(map[string]PortableBotMeta, 20),
		Projects:            make(map[string]PortableProjectMeta, 8),
	}
	for i := 0; i < 20; i++ {
		scheds := make(map[string]PortableScheduleMeta, 3)
		for j := 0; j < 3; j++ {
			scheds[fmt.Sprintf("sched-%d", j)] = PortableScheduleMeta{
				UpdatedAt: now,
				UpdatedBy: "mac-mini",
				Digest:    fmt.Sprintf("sd-%02d-%d", i, j),
			}
		}
		meta.Bots[fmt.Sprintf("bot-%02d", i)] = PortableBotMeta{
			UpdatedAt: now,
			UpdatedBy: "mac-mini",
			Digest:    fmt.Sprintf("bd-%02d", i),
			Schedules: scheds,
		}
	}
	for i := 0; i < 8; i++ {
		meta.Projects[fmt.Sprintf("proj-%02d", i)] = PortableProjectMeta{
			UpdatedAt: now,
			UpdatedBy: "mac-mini",
			Digest:    fmt.Sprintf("pd-%02d", i),
		}
	}
	if err := st.SavePortableMeta(meta); err != nil {
		b.Fatalf("SavePortableMeta: %v", err)
	}

	runs := make([]RoutineRun, 50)
	base := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	for i := range runs {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Minute))
		runs[i] = RoutineRun{
			ID:         fmt.Sprintf("run-%03d", i),
			BotID:      fmt.Sprintf("bot-%02d", i%5),
			RoutineID:  "daily-check",
			Status:     "ok",
			Delivery:   "receipt",
			StartedAt:  ts,
			FinishedAt: ts,
		}
	}
	if _, err := st.ImportRoutineRuns(runs); err != nil {
		b.Fatalf("ImportRoutineRuns: %v", err)
	}

	if err := st.UpsertAttachment(AttachmentRecord{
		ID:        "att-bench-1",
		BotID:     "bot-00",
		SessionID: "ses-bench-1",
		SHA256:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		BlobHash:  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Filename:  "spec.pdf",
		Kind:      "file",
		MimeType:  "application/pdf",
		Size:      4096,
		Status:    AttachmentStatusCommitted,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		b.Fatalf("CreateAttachment: %v", err)
	}

	return st
}

func BenchmarkR8_ListSyncFiles(b *testing.B) {
	st := seedR8BenchStore(b, true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		recs, err := st.ListSyncFiles()
		if err != nil || len(recs) != 200 {
			b.Fatalf("ListSyncFiles: len=%d err=%v", len(recs), err)
		}
	}
}

func BenchmarkR8_GetSyncFile(b *testing.B) {
	st := seedR8BenchStore(b, true)
	_, _ = st.ListSyncFiles()
	target := "workspaces/bot-05/notes/doc-105.md"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec, ok, err := st.GetSyncFile(target)
		if err != nil || !ok || rec.Path != target {
			b.Fatalf("GetSyncFile: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR8_LoadPortableMeta(b *testing.B) {
	st := seedR8BenchStore(b, true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		meta, err := st.LoadPortableMeta()
		if err != nil || len(meta.Bots) != 20 {
			b.Fatalf("LoadPortableMeta: len=%d err=%v", len(meta.Bots), err)
		}
	}
}

func BenchmarkR8_UpdatePortableMetaNoop(b *testing.B) {
	st := seedR8BenchStore(b, true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := st.UpdatePortableMeta(func(m *PortableMetaState) error {
			return nil
		})
		if err != nil {
			b.Fatalf("UpdatePortableMeta: %v", err)
		}
	}
}

func BenchmarkR8_NormalizeTimestampUTC_FixedWidth(b *testing.B) {
	samples := []string{
		"2026-12-18T04:09:57.123456789Z",
		"2026-12-18T04:09:57.000000000Z",
		"2026-01-02T15:04:05.987654321Z",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = NormalizeTimestampUTC(samples[i%len(samples)])
	}
	_ = sink
}

func BenchmarkR8_ExportRoutineRunsSince(b *testing.B) {
	st := seedR8BenchStore(b, true)
	cursor := FormatRoutineRunCursor("2026-12-18T01:49:00.000000000Z", "run-049")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runs, _, err := st.ExportRoutineRunsSince(cursor, 100)
		if err != nil || len(runs) != 0 {
			b.Fatalf("ExportRoutineRunsSince: len=%d err=%v", len(runs), err)
		}
	}
}

func BenchmarkR8_GetAttachmentParallel(b *testing.B) {
	st := seedR8BenchStore(b, true)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			rec, ok, err := st.GetAttachment("att-bench-1")
			if err != nil || !ok || rec.ID != "att-bench-1" {
				b.Fatalf("GetAttachment: ok=%v err=%v", ok, err)
			}
		}
	})
}
