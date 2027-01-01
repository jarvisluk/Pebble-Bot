package hub

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
)

func seedPerf20270101dQuestions(tb testing.TB, h *Hub, count int, base time.Time) func() {
	tb.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		ts := base.Add(time.Duration(count-i) * time.Second)
		h.setNowFunc(func() time.Time { return ts })
		bot := config.BotConfig{ID: fmt.Sprintf("bot-%02d", i%4), Name: fmt.Sprintf("Bot %02d", i%4)}
		req := harness.QuestionRequest{
			Title:  fmt.Sprintf("Question %02d", i),
			Fields: []harness.QuestionField{{Key: "ans", Title: "Answer", Type: "text"}},
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.AskQuestion(ctx, bot, req)
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			h.questionsMu.Lock()
			n := len(h.questions)
			h.questionsMu.Unlock()
			if n >= i+1 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	evalNow := base.Add(time.Duration(count+10) * time.Second)
	h.setNowFunc(func() time.Time { return evalNow })
	return func() {
		cancel()
		wg.Wait()
	}
}

func seedPerf20270101dApprovals(tb testing.TB, h *Hub, count int, base time.Time) func() {
	tb.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		ts := base.Add(time.Duration(count-i) * time.Second)
		h.setNowFunc(func() time.Time { return ts })
		bot := config.BotConfig{ID: fmt.Sprintf("bot-%02d", i%4), Name: fmt.Sprintf("Bot %02d", i%4)}
		req := harness.PermissionRequest{
			ToolName: fmt.Sprintf("tool_%02d", i),
			Kind:     "write",
			Title:    fmt.Sprintf("Approval %02d", i),
			Summary:  "benchmark approval",
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.RequestApproval(ctx, bot, config.PermissionModeAsk, req)
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			h.approvalsMu.Lock()
			n := len(h.approvals)
			h.approvalsMu.Unlock()
			if n >= i+1 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	evalNow := base.Add(time.Duration(count+10) * time.Second)
	h.setNowFunc(func() time.Time { return evalNow })
	return func() {
		cancel()
		wg.Wait()
	}
}

func TestPerf20270101d_ListQuestions_OrderingAndWaitingSec(t *testing.T) {
	h := setupPerf20261231aHub(t, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dQuestions(t, h, 4, base)
	defer cleanup()

	// Also inject a raw entry with only CreatedAt set (no pre-parsed timestamp).
	rawTS := base.Add(1 * time.Second).Format(time.RFC3339Nano)
	h.questionsMu.Lock()
	h.questions["q_raw_a"] = &pendingQuestionEntry{item: PendingQuestion{ID: "q_raw_a", BotID: "bot-00", CreatedAt: rawTS}}
	h.questions["q_raw_b"] = &pendingQuestionEntry{item: PendingQuestion{ID: "q_raw_b", BotID: "bot-00", CreatedAt: rawTS}}
	h.questionsMu.Unlock()

	items := h.ListQuestions("")
	if len(items) != 6 {
		t.Fatalf("expected 6 questions, got %d", len(items))
	}
	for i := 1; i < len(items); i++ {
		prev, cur := items[i-1], items[i]
		if prev.CreatedAt > cur.CreatedAt || (prev.CreatedAt == cur.CreatedAt && prev.ID >= cur.ID) {
			t.Fatalf("questions not sorted at %d: %+v vs %+v", i, prev, cur)
		}
	}
	for _, it := range items {
		if it.WaitingSec <= 0 {
			t.Fatalf("expected positive WaitingSec for %s, got %d", it.ID, it.WaitingSec)
		}
	}

	bot0 := h.ListQuestions("bot-00")
	for _, it := range bot0 {
		if it.BotID != "bot-00" {
			t.Fatalf("expected bot-00 only, got %s", it.BotID)
		}
	}
	if n := h.countQuestions(); n != 6 {
		t.Fatalf("expected countQuestions=6, got %d", n)
	}
}

func TestPerf20270101d_ListApprovals_OrderingAndWaitingSec(t *testing.T) {
	h := setupPerf20261231aHub(t, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dApprovals(t, h, 4, base)
	defer cleanup()

	rawTS := base.Add(1 * time.Second).Format(time.RFC3339Nano)
	h.approvalsMu.Lock()
	h.approvals["apr_raw_a"] = &pendingApprovalEntry{item: PendingApproval{ID: "apr_raw_a", BotID: "bot-01", CreatedAt: rawTS}}
	h.approvals["apr_raw_b"] = &pendingApprovalEntry{item: PendingApproval{ID: "apr_raw_b", BotID: "bot-01", CreatedAt: rawTS}}
	h.approvalsMu.Unlock()

	items := h.ListApprovals("")
	if len(items) != 6 {
		t.Fatalf("expected 6 approvals, got %d", len(items))
	}
	for i := 1; i < len(items); i++ {
		prev, cur := items[i-1], items[i]
		if prev.CreatedAt > cur.CreatedAt || (prev.CreatedAt == cur.CreatedAt && prev.ID >= cur.ID) {
			t.Fatalf("approvals not sorted at %d: %+v vs %+v", i, prev, cur)
		}
	}
	for _, it := range items {
		if it.WaitingSec <= 0 {
			t.Fatalf("expected positive WaitingSec for %s, got %d", it.ID, it.WaitingSec)
		}
	}
	if n := h.countApprovals(); n != 6 {
		t.Fatalf("expected countApprovals=6, got %d", n)
	}
}

func TestPerf20270101d_LookupTaskAttribution_AndConcurrent(t *testing.T) {
	h := setupPerf20261231aHub(t, 4)
	h.tasksMu.Lock()
	h.taskStateLocked("task-active").run = &activeTaskRun{
		alias:    "alpha",
		title:    "Active Task",
		rippleID: "rip-1",
	}
	h.tasksMu.Unlock()

	alias, title, ripple := h.lookupTaskAttribution("task-active")
	if alias != "alpha" || title != "Active Task" || ripple != "rip-1" {
		t.Fatalf("unexpected attribution: %q %q %q", alias, title, ripple)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					a, ti, r := h.lookupTaskAttribution("task-active")
					if a != "alpha" || ti != "Active Task" || r != "rip-1" {
						t.Errorf("goroutine %d bad attribution: %q %q %q", id, a, ti, r)
						return
					}
					_ = h.ListQuestions("")
					_ = h.countQuestions()
					_ = h.SnapshotActiveLocalQuestions()
					_ = h.hasPendingQuestionForTask("task-active")
					_ = h.ListApprovals("")
					_ = h.countApprovals()
					_ = h.SnapshotActiveLocalApprovals()
					_ = h.hasPendingApprovalForTask("task-active")
					_ = h.isSessionAllowed("bot-00", "local\x00main\x00shell")
				}
			}
		}(g)
	}

	h.addSessionAllow("bot-00", "local\x00main\x00shell")
	for i := 0; i < 20; i++ {
		qID := fmt.Sprintf("q_conc_%d", i)
		aID := fmt.Sprintf("apr_conc_%d", i)
		nowStr := h.now().UTC().Format(time.RFC3339Nano)
		h.questionsMu.Lock()
		h.questions[qID] = &pendingQuestionEntry{item: PendingQuestion{ID: qID, BotID: "bot-00", TaskID: "task-active", CreatedAt: nowStr}}
		h.questionsMu.Unlock()
		h.approvalsMu.Lock()
		h.approvals[aID] = &pendingApprovalEntry{item: PendingApproval{ID: aID, BotID: "bot-00", TaskID: "task-active", CreatedAt: nowStr}}
		h.approvalsMu.Unlock()
		h.CancelQuestionsByTask("task-active")
		h.CancelApprovalsByTask("task-active")
	}
	close(stop)
	wg.Wait()
}

func BenchmarkPerf20270101d_ListQuestions_32(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dQuestions(b, h, 32, base)
	defer cleanup()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items := h.ListQuestions("")
		if len(items) != 32 {
			b.Fatalf("expected 32 questions, got %d", len(items))
		}
	}
}

func BenchmarkPerf20270101d_ListQuestions_Parallel(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dQuestions(b, h, 32, base)
	defer cleanup()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if n := h.countQuestions(); n != 32 {
				b.Fatalf("expected 32 questions, got %d", n)
			}
			items := h.ListQuestions("")
			if len(items) != 32 {
				b.Fatalf("expected 32 questions, got %d", len(items))
			}
		}
	})
}

func BenchmarkPerf20270101d_ListApprovals_32(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dApprovals(b, h, 32, base)
	defer cleanup()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items := h.ListApprovals("")
		if len(items) != 32 {
			b.Fatalf("expected 32 approvals, got %d", len(items))
		}
	}
}

func BenchmarkPerf20270101d_ListApprovals_Parallel(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	base := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	cleanup := seedPerf20270101dApprovals(b, h, 32, base)
	defer cleanup()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if n := h.countApprovals(); n != 32 {
				b.Fatalf("expected 32 approvals, got %d", n)
			}
			items := h.ListApprovals("")
			if len(items) != 32 {
				b.Fatalf("expected 32 approvals, got %d", len(items))
			}
		}
	})
}

func BenchmarkPerf20270101d_LookupTaskAttribution_Parallel(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	h.tasksMu.Lock()
	h.taskStateLocked("task-active").run = &activeTaskRun{
		alias:    "alpha",
		title:    "Active Task",
		rippleID: "rip-1",
	}
	h.tasksMu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			a, _, _ := h.lookupTaskAttribution("task-active")
			if a != "alpha" {
				b.Fatalf("unexpected alias: %q", a)
			}
		}
	})
}

func BenchmarkPerf20270101d_IsSessionAllowed_Parallel(b *testing.B) {
	h := setupPerf20261231aHub(b, 4)
	h.addSessionAllow("bot-00", "local\x00main\x00shell")

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if !h.isSessionAllowed("bot-00", "local\x00main\x00shell") {
				b.Fatal("expected session allow true")
			}
		}
	})
}
