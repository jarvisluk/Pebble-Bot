package state

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestArchW1Storage_ConcurrentTaskEventGroupCommit(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	tk, err := st.CreateBotTask(BotTask{ID: "tsk_gc_1", BotID: "alpha", Title: "gc test"})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	const workers = 12
	const perWorker = 25
	var wg sync.WaitGroup
	seqsCh := make(chan int64, workers*perWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				ev, aErr := st.AppendBotTaskEvent(tk.ID, "alpha", TaskEventChunk, map[string]any{"w": id, "i": i})
				if aErr != nil {
					t.Errorf("AppendBotTaskEvent w=%d i=%d: %v", id, i, aErr)
					return
				}
				if ev.Seq <= 0 {
					t.Errorf("expected positive seq, got %d", ev.Seq)
					return
				}
				seqsCh <- ev.Seq
			}
		}(w)
	}
	wg.Wait()
	close(seqsCh)

	if err := st.FlushPendingWrites(); err != nil {
		t.Fatalf("FlushPendingWrites: %v", err)
	}

	seen := make(map[int64]bool, workers*perWorker)
	for seq := range seqsCh {
		if seen[seq] {
			t.Fatalf("duplicate seq assigned: %d", seq)
		}
		seen[seq] = true
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("expected %d unique seqs, got %d", workers*perWorker, len(seen))
	}

	events, err := st.ListBotTaskEvents(tk.ID, 0, workers*perWorker+10)
	if err != nil {
		t.Fatalf("ListBotTaskEvents: %v", err)
	}
	if len(events) != workers*perWorker {
		t.Fatalf("expected %d persisted events, got %d", workers*perWorker, len(events))
	}
}

func TestArchW1Storage_ConcurrentTurnTelemetryGroupCommit(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const workers = 10
	const perWorker = 20
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 1; i <= perWorker; i++ {
				row := TurnTelemetryRow{
					SessionID:   fmt.Sprintf("ses_gc_%d", id),
					Turn:        i,
					BotID:       "alpha",
					Harness:     "claude",
					InputTokens: i * 100,
					CreatedAt:   time.Now().UTC().Format(time.RFC3339),
				}
				if uErr := st.UpsertTurnTelemetry(row); uErr != nil {
					t.Errorf("UpsertTurnTelemetry w=%d i=%d: %v", id, i, uErr)
				}
			}
		}(w)
	}
	wg.Wait()
	if err := st.FlushPendingWrites(); err != nil {
		t.Fatalf("FlushPendingWrites: %v", err)
	}

	var cnt int
	if err := st.ReadDB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry`).Scan(&cnt); err != nil {
		t.Fatalf("count turn_telemetry: %v", err)
	}
	if cnt != workers*perWorker {
		t.Fatalf("expected %d telemetry rows, got %d", workers*perWorker, cnt)
	}
}

func TestArchW1Storage_CloseDrainsAndRejectsAfterClose(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if _, err := st.AppendBotTaskEvent("tsk_close", "alpha", TaskEventStatus, map[string]any{"ok": true}); err != nil {
		t.Fatalf("AppendBotTaskEvent before close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := st.AppendBotTaskEvent("tsk_close", "alpha", TaskEventStatus, map[string]any{"ok": false}); err == nil {
		t.Fatalf("expected error appending after Close")
	}
}

func TestArchW1Storage_ColdCloseConcurrentWritesNoDeadlock(t *testing.T) {
	// Exercise cold stores (unwarmed lazy statements) with concurrent
	// AppendBotTaskEvent, UpsertTurnTelemetry, and Close to guard against
	// closeMu / groupCommitter AB-BA deadlocks.
	for round := 0; round < 20; round++ {
		st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
		if err != nil {
			t.Fatalf("round %d NewStore: %v", round, err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		now := time.Now().UTC().Format(time.RFC3339)

		for w := 0; w < 6; w++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				_, _ = st.AppendBotTaskEvent("tsk_cold", "alpha", TaskEventChunk, map[string]any{"w": id})
				_ = st.UpsertTurnTelemetry(TurnTelemetryRow{
					SessionID:   fmt.Sprintf("ses_cold_%d", id),
					Turn:        1,
					BotID:       "alpha",
					Harness:     "claude",
					InputTokens: 42,
					CreatedAt:   now,
				})
			}(w)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = st.Close()
		}()
		close(start)

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d deadlocked during concurrent cold write + Close", round)
		}
	}
}

func BenchmarkArchW1_Storage_TaskEventSingleTx(b *testing.B) {
	dir := b.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateBotTask(BotTask{ID: "tsk_bench", BotID: "alpha", Title: "bench"}); err != nil {
		b.Fatal(err)
	}
	payloadJSON := `{"delta":"chunk"}`
	now := formatFixedUTC(time.Now())
	var n atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = n.Add(1)
			if _, err := st.db.Exec(`INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at) VALUES (?, ?, ?, ?, ?)`, "tsk_bench", "alpha", TaskEventChunk, payloadJSON, now); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkArchW1_Storage_TaskEventGroupCommit(b *testing.B) {
	dir := b.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateBotTask(BotTask{ID: "tsk_bench", BotID: "alpha", Title: "bench"}); err != nil {
		b.Fatal(err)
	}
	payload := map[string]any{"delta": "chunk"}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := st.AppendBotTaskEvent("tsk_bench", "alpha", TaskEventChunk, payload); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkArchW1_Storage_TelemetrySingleTx(b *testing.B) {
	dir := b.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	var seq atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := int(seq.Add(1))
			row, _ := normalizeTurnTelemetryRow(TurnTelemetryRow{
				SessionID:   fmt.Sprintf("ses_%d", i%16),
				Turn:        i,
				BotID:       "alpha",
				Harness:     "claude",
				InputTokens: 100,
				CreatedAt:   now,
			})
			if _, err := st.db.Exec(upsertTurnTelemetrySQL, turnTelemetryExecArgs(row)...); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkArchW1_Storage_TelemetryGroupCommit(b *testing.B) {
	dir := b.TempDir()
	st, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	var seq atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := int(seq.Add(1))
			row := TurnTelemetryRow{
				SessionID:   fmt.Sprintf("ses_%d", i%16),
				Turn:        i,
				BotID:       "alpha",
				Harness:     "claude",
				InputTokens: 100,
				CreatedAt:   now,
			}
			if err := st.UpsertTurnTelemetry(row); err != nil {
				b.Fatal(err)
			}
		}
	})
}
