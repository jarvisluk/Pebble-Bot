package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestR11_IndexQueryPlans(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "r11_idx.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	cases := []struct {
		name      string
		query     string
		args      []any
		wantIndex string
	}{
		{
			name:      "GetContextStats_ObservationsBot",
			query:     `EXPLAIN QUERY PLAN SELECT COUNT(*) FROM cache_window_observations o WHERE o.source = 'passive' AND o.created_at >= ? AND o.bot_id = ?`,
			args:      []any{"2026-01-01T00:00:00.000000000Z", "bot-1"},
			wantIndex: "idx_cache_window_obs_source_bot_created",
		},
		{
			name:      "GetContextStats_Observations",
			query:     `EXPLAIN QUERY PLAN SELECT COUNT(*) FROM cache_window_observations o WHERE o.source = 'passive' AND o.created_at >= ?`,
			args:      []any{"2026-01-01T00:00:00.000000000Z"},
			wantIndex: "idx_cache_window_obs_source_created",
		},
		{
			name:      "GetContextStats_RotationsGlobal",
			query:     `EXPLAIN QUERY PLAN SELECT COUNT(*) FROM context_rotations WHERE created_at >= ?`,
			args:      []any{"2026-01-01T00:00:00.000000000Z"},
			wantIndex: "idx_context_rotations_created",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := st.reader().Query(tc.query, tc.args...)
			if err != nil {
				t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
			}
			defer rows.Close()
			var details []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatal(err)
				}
				details = append(details, detail)
			}
			joined := strings.Join(details, " | ")
			if !strings.Contains(joined, tc.wantIndex) {
				t.Fatalf("expected index %q in query plan, got: %s", tc.wantIndex, joined)
			}
		})
	}
}

func TestR11_CacheInvalidationConsistency(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "r11_cache.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Ripple + post count + latest post cache
	rp, err := st.CreateRipple(Ripple{ID: "rpl-c1", BotID: "bot-1", Title: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetRipple(rp.ID)
	if err != nil || !ok || got.Title != "Initial" {
		t.Fatalf("GetRipple initial: %+v ok=%v err=%v", got, ok, err)
	}
	got.Title = "Updated"
	if err := st.UpdateRipple(got); err != nil {
		t.Fatal(err)
	}
	got2, ok, err := st.GetRipple(rp.ID)
	if err != nil || !ok || got2.Title != "Updated" {
		t.Fatalf("GetRipple after update: %+v ok=%v err=%v", got2, ok, err)
	}
	n0, err := st.CountRipplePosts(rp.ID)
	if err != nil || n0 != 0 {
		t.Fatalf("CountRipplePosts initial: n=%d err=%v", n0, err)
	}
	if lp, err := st.LatestRipplePost(rp.ID); err != nil || lp != nil {
		t.Fatalf("LatestRipplePost initial: lp=%v err=%v", lp, err)
	}
	if _, err := st.AppendRipplePost(RipplePost{RippleID: rp.ID, BotID: "bot-1", AuthorAlias: "a", Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	n1, err := st.CountRipplePosts(rp.ID)
	if err != nil || n1 != 1 {
		t.Fatalf("CountRipplePosts after append: n=%d err=%v", n1, err)
	}
	if lp, err := st.LatestRipplePost(rp.ID); err != nil || lp == nil || lp.Body != "hello" {
		t.Fatalf("LatestRipplePost after append: lp=%+v err=%v", lp, err)
	}

	// Routine caches
	if _, ok := st.LatestRoutineRun("bot-1", "rt-1"); ok {
		t.Fatal("expected LatestRoutineRun miss")
	}
	if _, err := st.RecordRoutineRun(RoutineRun{ID: "run-1", BotID: "bot-1", RoutineID: "rt-1", Status: "error"}); err != nil {
		t.Fatal(err)
	}
	if r, ok := st.LatestRoutineRun("bot-1", "rt-1"); !ok || r.ID != "run-1" {
		t.Fatalf("LatestRoutineRun after record: %+v ok=%v", r, ok)
	}
	if _, ok := st.GetRoutineWatchState("bot-1", "rt-1"); ok {
		t.Fatal("expected watch state miss")
	}
	if err := st.UpsertRoutineWatchState(RoutineWatchState{BotID: "bot-1", RoutineID: "rt-1", LastExitCode: 2}); err != nil {
		t.Fatal(err)
	}
	if ws, ok := st.GetRoutineWatchState("bot-1", "rt-1"); !ok || ws.LastExitCode != 2 {
		t.Fatalf("GetRoutineWatchState after upsert: %+v ok=%v", ws, ok)
	}
	if _, ok := st.GetRoutineErrorAck("bot-1", "rt-1"); ok {
		t.Fatal("expected ack miss")
	}
	if _, err := st.AckRoutineError("bot-1", "rt-1", "run-1", ""); err != nil {
		t.Fatal(err)
	}
	if ack, ok := st.GetRoutineErrorAck("bot-1", "rt-1"); !ok || ack.AckedRunID != "run-1" {
		t.Fatalf("GetRoutineErrorAck after ack: %+v ok=%v", ack, ok)
	}

	// Attachment cache
	if _, ok, err := st.GetAttachment("att-1"); err != nil || ok {
		t.Fatalf("expected attachment miss: ok=%v err=%v", ok, err)
	}
	if err := st.UpsertAttachment(AttachmentRecord{ID: "att-1", BotID: "bot-1", Filename: "a.txt", Status: AttachmentStatusStaged}); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := st.GetAttachment("att-1"); err != nil || !ok || a.Status != AttachmentStatusStaged {
		t.Fatalf("GetAttachment staged: %+v ok=%v err=%v", a, ok, err)
	}
	if err := st.CommitAttachments([]string{"att-1"}, "sess-1", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := st.GetAttachment("att-1"); err != nil || !ok || a.Status != AttachmentStatusCommitted {
		t.Fatalf("GetAttachment committed: %+v ok=%v err=%v", a, ok, err)
	}
	if err := st.DeleteAttachment("att-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetAttachment("att-1"); err != nil || ok {
		t.Fatalf("GetAttachment after delete: ok=%v err=%v", ok, err)
	}

	// Sync conflicts & trashed bots caches
	cf, err := st.RecordSyncConflict(SyncConflict{Path: "p.md", WinnerSHA: "1", ConflictSHA: "2", ConflictPath: "p.c.md"})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListSyncConflicts(false); err != nil || len(list) != 1 {
		t.Fatalf("ListSyncConflicts unresolved: len=%d err=%v", len(list), err)
	}
	if _, err := st.ResolveSyncConflict(cf.ConflictID, "keep_local"); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListSyncConflicts(false); err != nil || len(list) != 0 {
		t.Fatalf("ListSyncConflicts after resolve: len=%d err=%v", len(list), err)
	}

	if err := st.PutTrashedBot(TrashedBotRecord{ID: "tb-1", BotJSON: `{}`}); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListTrashedBots(); err != nil || len(list) != 1 {
		t.Fatalf("ListTrashedBots: len=%d err=%v", len(list), err)
	}
	if _, err := st.DeleteTrashedBot("tb-1"); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListTrashedBots(); err != nil || len(list) != 0 {
		t.Fatalf("ListTrashedBots after delete: len=%d err=%v", len(list), err)
	}
}

func openR11BenchStore(b *testing.B) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "r11.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

func BenchmarkR11_GetRipple(b *testing.B) {
	st := openR11BenchStore(b)
	rp, err := st.CreateRipple(Ripple{
		ID:    "rpl-bench-1",
		BotID: "bot-1",
		Title: "Round 11 Perf Swarm",
		Goal:  "Optimize hot paths across state, channel, and pebbleapi",
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetRipple(rp.ID)
		if err != nil || !ok || got.ID != rp.ID {
			b.Fatalf("GetRipple failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR11_CountAndLatestRipplePost(b *testing.B) {
	st := openR11BenchStore(b)
	rp, err := st.CreateRipple(Ripple{ID: "rpl-posts-1", BotID: "bot-1", Title: "Board"})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		_, err := st.AppendRipplePost(RipplePost{
			RippleID:    rp.ID,
			BotID:       "bot-1",
			AuthorAlias: "spec-1",
			Mentions:    []string{"coordinator", "spec-2"},
			Kind:        RipplePostKindUpdate,
			Body:        fmt.Sprintf("Progress update #%d on benchmark suite", i),
			Attachments: map[string]any{"files": []any{"internal/state/ripples.go"}},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := st.CountRipplePosts(rp.ID)
		if err != nil || n != 40 {
			b.Fatalf("CountRipplePosts: n=%d err=%v", n, err)
		}
		lp, err := st.LatestRipplePost(rp.ID)
		if err != nil || lp == nil {
			b.Fatalf("LatestRipplePost: lp=%v err=%v", lp, err)
		}
	}
}

func BenchmarkR11_ListRippleMembers_ColdIndex(b *testing.B) {
	st := openR11BenchStore(b)
	// Populate 500 non-ripple tasks + 5 ripple members to exercise index vs full table scan.
	for i := 0; i < 500; i++ {
		if _, err := st.CreateBotTask(BotTask{
			ID:     fmt.Sprintf("task-noise-%04d", i),
			BotID:  "bot-1",
			Title:  "Background task",
			Status: TaskStatusCompleted,
		}); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := st.CreateBotTask(BotTask{
			ID:       fmt.Sprintf("task-rpl-%02d", i),
			BotID:    "bot-1",
			Title:    "Specialist",
			Status:   TaskStatusRunning,
			RippleID: "rpl-idx-1",
			Alias:    fmt.Sprintf("spec-%d", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Force cold SQLite query by bumping rippleMembersCache generation.
		st.rippleMembersCache.bump()
		members, err := st.ListRippleMembers("rpl-idx-1")
		if err != nil || len(members) != 5 {
			b.Fatalf("ListRippleMembers: len=%d err=%v", len(members), err)
		}
	}
}

func BenchmarkR11_RoutineReadHotPath(b *testing.B) {
	st := openR11BenchStore(b)
	for i := 0; i < 10; i++ {
		rid := fmt.Sprintf("rt-%d", i)
		_, err := st.RecordRoutineRun(RoutineRun{
			BotID:     "bot-1",
			RoutineID: rid,
			Status:    "error",
			Error:     "timeout",
		})
		if err != nil {
			b.Fatal(err)
		}
		if err := st.UpsertRoutineWatchState(RoutineWatchState{
			BotID:        "bot-1",
			RoutineID:    rid,
			LastHash:     "abc123",
			LastExitCode: 1,
		}); err != nil {
			b.Fatal(err)
		}
		if _, err := st.AckRoutineError("bot-1", rid, "run-1", ""); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rid := fmt.Sprintf("rt-%d", i%10)
		if _, ok := st.LatestRoutineRun("bot-1", rid); !ok {
			b.Fatal("LatestRoutineRun miss")
		}
		if _, ok := st.GetRoutineWatchState("bot-1", rid); !ok {
			b.Fatal("GetRoutineWatchState miss")
		}
		if _, ok := st.GetRoutineErrorAck("bot-1", rid); !ok {
			b.Fatal("GetRoutineErrorAck miss")
		}
	}
}

func BenchmarkR11_GetAttachment(b *testing.B) {
	st := openR11BenchStore(b)
	rec := AttachmentRecord{
		ID:       "att-bench-1",
		BotID:    "bot-1",
		Filename: "report.pdf",
		Kind:     "file",
		MimeType: "application/pdf",
		Size:     102400,
		Status:   AttachmentStatusCommitted,
		Meta: AttachmentMetadata{
			PageCount:  12,
			CSVColumns: []string{"a", "b", "c"},
			Summary:    "Quarterly performance report",
		},
	}
	if err := st.UpsertAttachment(rec); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetAttachment("att-bench-1")
		if err != nil || !ok || got.ID != "att-bench-1" {
			b.Fatalf("GetAttachment failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR11_ListSyncConflicts(b *testing.B) {
	st := openR11BenchStore(b)
	if _, err := st.RecordSyncConflict(SyncConflict{
		Path:         "bots/bot-1/notes.md",
		LocalHost:    "mac-mini",
		RemoteHost:   "macbook",
		WinnerSHA:    "aaaa1111",
		ConflictSHA:  "bbbb2222",
		ConflictPath: "bots/bot-1/notes.conflict.md",
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListSyncConflicts(false)
		if err != nil || len(list) != 1 {
			b.Fatalf("ListSyncConflicts: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR11_ListTrashedBots(b *testing.B) {
	st := openR11BenchStore(b)
	if err := st.PutTrashedBot(TrashedBotRecord{
		ID:      "bot-trashed-1",
		BotJSON: `{"id":"bot-trashed-1","name":"Old Bot"}`,
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListTrashedBots()
		if err != nil || len(list) != 1 {
			b.Fatalf("ListTrashedBots: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR11_UpdateInFlightRunProgress(b *testing.B) {
	st := openR11BenchStore(b)
	if err := st.UpsertInFlightRun(InFlightRun{
		RunID:     "run-bench-1",
		OwnerKind: InFlightOwnerBot,
		OwnerID:   "bot-1",
		BotID:     "bot-1",
		Status:    InFlightStatusRunning,
	}); err != nil {
		b.Fatal(err)
	}
	tools := []string{"read_file", "edit_file", "run_command"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpdateInFlightRunProgress("run-bench-1", int64(i+1), "rt-sess-1", "streaming partial output chunk...", tools); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR11_GetContextStats_Global(b *testing.B) {
	st := openR11BenchStore(b)
	now := time.Now().UTC()
	for i := 0; i < 400; i++ {
		src := "probe"
		if i%4 == 0 {
			src = "passive"
		}
		obsTime := now.Add(-time.Duration(i) * time.Hour)
		if _, err := st.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey:      "claude|anthropic|sonnet",
			BotID:           fmt.Sprintf("bot-%d", i%5),
			Harness:         "claude",
			Provider:        "anthropic",
			Model:           "sonnet",
			Source:          src,
			IdleSec:         120,
			Hit:             i%2 == 0,
			ContextTokens:   15000,
			CacheReadTokens: 12000,
			CreatedAt:       formatFixedUTC(obsTime),
		}); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 150; i++ {
		if _, err := st.InsertContextRotation(ContextRotationRecord{
			BotID:             fmt.Sprintf("bot-%d", i%5),
			OldSessionID:      fmt.Sprintf("old-%d", i),
			NewSessionID:      fmt.Sprintf("new-%d", i),
			Harness:           "claude",
			Provider:          "anthropic",
			Model:             "sonnet",
			Reason:            "cache_expired",
			IdleSec:           3600,
			PrevContextTokens: 40000,
			SavedTokens:       25000,
			CreatedAt:         formatFixedUTC(now.Add(-time.Duration(i) * 2 * time.Hour)),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sum, err := st.GetContextStats("", 30, 20)
		if err != nil || sum == nil {
			b.Fatalf("GetContextStats: %v", err)
		}
	}
}
