package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func newDay8DreamTestHub(t *testing.T) (*Hub, func()) {
	t.Helper()
	st, err := state.NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	h := &Hub{
		store: st,
		cfg:   &config.HubConfig{},
	}
	return h, func() {
		_ = st.Close()
	}
}

func insertDay8Task(t *testing.T, h *Hub, id, botID, projectID, title, status, errStr, output, finishedAt string) {
	t.Helper()
	_, err := h.store.DB().Exec(`
		INSERT INTO bot_tasks (id, bot_id, kind, title, status, project_id, error, output, created_at, finished_at)
		VALUES (?, ?, 'worker', ?, ?, ?, ?, ?, ?, ?)
	`, id, botID, title, status, projectID, errStr, output, finishedAt, finishedAt)
	if err != nil {
		t.Fatalf("insert task %s: %v", id, err)
	}
}

func insertDay8TaskEvent(t *testing.T, h *Hub, taskID, botID, evType, payloadJSON, createdAt string) {
	t.Helper()
	_, err := h.store.DB().Exec(`
		INSERT INTO bot_task_events (task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, taskID, botID, evType, payloadJSON, createdAt)
	if err != nil {
		t.Fatalf("insert task event for %s: %v", taskID, err)
	}
}

func insertDay8Ripple(t *testing.T, h *Hub, id, botID, projectID, title, createdAt string) {
	t.Helper()
	_, err := h.store.DB().Exec(`
		INSERT INTO ripples (id, bot_id, title, project_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, id, botID, title, projectID, createdAt, createdAt)
	if err != nil {
		t.Fatalf("insert ripple %s: %v", id, err)
	}
}

func insertDay8RipplePost(t *testing.T, h *Hub, rippleID, botID, author, kind, body, createdAt string) {
	t.Helper()
	_, err := h.store.DB().Exec(`
		INSERT INTO ripple_posts (ripple_id, bot_id, author_alias, kind, body, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, rippleID, botID, author, kind, body, createdAt)
	if err != nil {
		t.Fatalf("insert ripple post for %s: %v", rippleID, err)
	}
}

func TestCollectDreamTaskLessonsIncrementalOverflowPreservesCursor(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay8DreamTestHub(t)
	defer cleanup()

	botID := "bot-inc"
	projID := "proj-inc"
	t1 := "2026-12-30T10:01:00Z"
	t2 := "2026-12-30T10:02:00Z"
	t3 := "2026-12-30T10:03:00Z"
	t4 := "2026-12-30T10:04:00Z"

	insertDay8Task(t, h, "task-1", botID, projID, "First failure", state.TaskStatusFailed, "root cause alpha", "", t1)
	insertDay8Task(t, h, "task-2", botID, projID, "Second failure", state.TaskStatusFailed, "root cause beta", "", t2)
	insertDay8Task(t, h, "task-3", botID, projID, "Third failure", state.TaskStatusFailed, "root cause gamma", "", t3)

	// Add a newer ripple post that must NOT advance latestAt past truncated tasks.
	insertDay8Ripple(t, h, "rip-1", botID, projID, "Ripple One", t1)
	insertDay8RipplePost(t, h, "rip-1", botID, "dev", "update", "error: newer ripple pitfall must wait", t4)

	// First incremental pass capped at maxItems=2.
	lessons1, latest1 := h.collectDreamTaskLessons(botID, projID, "2026-12-30T10:00:00Z", 2, 10000)
	if len(lessons1) != 2 {
		t.Fatalf("expected 2 lessons on first pass, got %d: %v", len(lessons1), lessons1)
	}
	if !strings.Contains(lessons1[0], "First failure") || !strings.Contains(lessons1[1], "Second failure") {
		t.Fatalf("expected oldest two tasks in ASC order, got %v", lessons1)
	}
	if latest1 != t2 {
		t.Fatalf("expected watermark %s (not jumped to %s or %s), got %s", t2, t3, t4, latest1)
	}

	// Second incremental pass picks up task-3 and then the newer ripple post.
	lessons2, latest2 := h.collectDreamTaskLessons(botID, projID, latest1, 2, 10000)
	if len(lessons2) != 2 {
		t.Fatalf("expected 2 lessons (task-3 + ripple) on second pass, got %d: %v", len(lessons2), lessons2)
	}
	if !strings.Contains(lessons2[0], "Third failure") {
		t.Fatalf("expected Third failure first on second pass, got %v", lessons2)
	}
	if !strings.Contains(lessons2[1], "newer ripple pitfall must wait") {
		t.Fatalf("expected ripple post on second pass, got %v", lessons2)
	}
	if latest2 != t4 {
		t.Fatalf("expected latest2 %s, got %s", t4, latest2)
	}

	// Budget overflow test: room for only 1 task entry.
	lessonsBudget, latestBudget := h.collectDreamTaskLessons(botID, projID, "2026-12-30T10:00:00Z", 10, len([]rune(lessons1[0]))+5)
	if len(lessonsBudget) != 1 {
		t.Fatalf("expected 1 lesson under tight budget, got %d: %v", len(lessonsBudget), lessonsBudget)
	}
	if latestBudget != t1 {
		t.Fatalf("expected budget watermark %s, got %s", t1, latestBudget)
	}
}

func TestCollectDreamTaskLessonsOversizedSingleItemDoesNotLivelock(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay8DreamTestHub(t)
	defer cleanup()

	botID := "bot-big"
	projID := "proj-big"
	t1 := "2026-12-30T11:01:00Z"
	t2 := "2026-12-30T11:02:00Z"

	insertDay8Task(t, h, "task-big", botID, projID, "Oversized task", state.TaskStatusFailed, strings.Repeat("x", 300), "", t1)
	insertDay8Task(t, h, "task-small", botID, projID, "Small next", state.TaskStatusFailed, "err", "", t2)

	// Budget smaller than task-big's entry length.
	lessons, latest := h.collectDreamTaskLessons(botID, projID, "2026-12-30T11:00:00Z", 5, 40)
	if len(lessons) != 0 {
		t.Fatalf("expected 0 lessons when single entries exceed budget, got %d: %v", len(lessons), lessons)
	}
	if latest != t2 {
		t.Fatalf("expected cursor to advance past oversized items to %s, got %s", t2, latest)
	}
}

func TestCollectDreamTaskLessonsFreshCursorPrefersNewest(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay8DreamTestHub(t)
	defer cleanup()

	botID := "bot-fresh"
	projID := "proj-fresh"
	t1 := "2026-12-30T09:01:00Z"
	t2 := "2026-12-30T09:02:00Z"
	t3 := "2026-12-30T09:03:00Z"

	insertDay8Task(t, h, "task-old", botID, projID, "Old failure", state.TaskStatusFailed, "old err", "", t1)
	insertDay8Task(t, h, "task-mid", botID, projID, "Mid failure", state.TaskStatusFailed, "mid err", "", t2)
	insertDay8Task(t, h, "task-new", botID, projID, "New failure", state.TaskStatusFailed, "new err", "", t3)

	lessons, latest := h.collectDreamTaskLessons(botID, projID, "", 2, 10000)
	if len(lessons) != 2 {
		t.Fatalf("expected 2 lessons, got %d: %v", len(lessons), lessons)
	}
	if !strings.Contains(lessons[0], "New failure") || !strings.Contains(lessons[1], "Mid failure") {
		t.Fatalf("expected newest tasks first (DESC), got %v", lessons)
	}
	if latest != t3 {
		t.Fatalf("expected latest %s, got %s", t3, latest)
	}

	// Verify fresh ripple post scan also prefers newest posts (DESC).
	insertDay8Ripple(t, h, "rip-fresh", botID, projID, "Fresh Ripple", t1)
	insertDay8RipplePost(t, h, "rip-fresh", botID, "dev", "update", "error: old ripple post", t1)
	insertDay8RipplePost(t, h, "rip-fresh", botID, "dev", "update", "error: new ripple post", t3)
	rLessons, rLatest := h.collectDreamRipplePostLessons(botID, projID, "", 1, 10000, map[string]bool{})
	if len(rLessons) != 1 || !strings.Contains(rLessons[0], "new ripple post") {
		t.Fatalf("expected newest ripple post on fresh cursor, got %v", rLessons)
	}
	if rLatest != t3 {
		t.Fatalf("expected rLatest %s, got %s", t3, rLatest)
	}
}

func TestCollectDreamRipplePostLessonsOverflowPreservesCursor(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay8DreamTestHub(t)
	defer cleanup()

	botID := "bot-rip"
	projID := "proj-rip"
	t0 := "2026-12-30T12:00:00Z"
	t1 := "2026-12-30T12:01:00Z"
	t2 := "2026-12-30T12:02:00Z"
	t3 := "2026-12-30T12:03:00Z"

	insertDay8Ripple(t, h, "rip-ov", botID, projID, "Overflow Ripple", t0)
	insertDay8RipplePost(t, h, "rip-ov", botID, "dev", "update", "error: post one pitfall", t1)
	insertDay8RipplePost(t, h, "rip-ov", botID, "dev", "update", "error: post two pitfall", t2)
	insertDay8RipplePost(t, h, "rip-ov", botID, "dev", "update", "error: post three pitfall", t3)

	seen := map[string]bool{}
	out1, latest1 := h.collectDreamRipplePostLessons(botID, projID, t0, 2, 10000, seen)
	if len(out1) != 2 {
		t.Fatalf("expected 2 posts on first pass, got %d: %v", len(out1), out1)
	}
	if !strings.Contains(out1[0], "post one") || !strings.Contains(out1[1], "post two") {
		t.Fatalf("expected first two posts in ASC order, got %v", out1)
	}
	if latest1 != t2 {
		t.Fatalf("expected latest1 %s, got %s", t2, latest1)
	}

	out2, latest2 := h.collectDreamRipplePostLessons(botID, projID, latest1, 2, 10000, seen)
	if len(out2) != 1 || !strings.Contains(out2[0], "post three") {
		t.Fatalf("expected post three on second pass, got %v", out2)
	}
	if latest2 != t3 {
		t.Fatalf("expected latest2 %s, got %s", t3, latest2)
	}
}

func TestCollectTaskErrorEventNotesBatchMatchesSingle(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay8DreamTestHub(t)
	defer cleanup()

	botID := "bot-ev"
	ts := "2026-12-30T13:00:00Z"

	// Task with >3 error/clamp events to verify the 3-note cap in seq DESC order.
	for i := 1; i <= 5; i++ {
		insertDay8TaskEvent(t, h, "t-cap", botID, state.TaskEventError, fmt.Sprintf(`{"error":"err-%d"}`, i), ts)
	}
	// Task with mixed event types including ignored info event.
	insertDay8TaskEvent(t, h, "t-mix", botID, "info", `{"message":"ignored"}`, ts)
	insertDay8TaskEvent(t, h, "t-mix", botID, state.TaskEventPermissionClamped, `{"reason":"clamped-rw"}`, ts)
	insertDay8TaskEvent(t, h, "t-mix", botID, state.TaskEventError, `{"error":"boom"}`, ts)

	// >200 task IDs to exercise batch chunking at 200.
	ids := make([]string, 0, 215)
	ids = append(ids, "t-cap", "t-mix", "t-empty", "")
	for i := 0; i < 211; i++ {
		tid := fmt.Sprintf("t-bulk-%03d", i)
		ids = append(ids, tid)
		if i == 0 || i == 199 || i == 200 || i == 210 {
			insertDay8TaskEvent(t, h, tid, botID, state.TaskEventError, fmt.Sprintf(`{"error":"bulk-%d"}`, i), ts)
		}
	}

	batch := h.collectTaskErrorEventNotesBatch(ids)
	for _, tid := range []string{"t-cap", "t-mix", "t-empty", "t-bulk-000", "t-bulk-199", "t-bulk-200", "t-bulk-210"} {
		want := h.collectTaskErrorEventNote(tid)
		got := batch[tid]
		if got != want {
			t.Fatalf("task %s: batch=%q != single=%q", tid, got, want)
		}
	}
	if !strings.Contains(batch["t-cap"], "err-5") || !strings.Contains(batch["t-cap"], "err-4") || !strings.Contains(batch["t-cap"], "err-3") {
		t.Fatalf("expected newest 3 events for t-cap, got %q", batch["t-cap"])
	}
	if strings.Contains(batch["t-cap"], "err-2") || strings.Contains(batch["t-cap"], "err-1") {
		t.Fatalf("expected t-cap capped at 3 events, got %q", batch["t-cap"])
	}
	if batch["t-empty"] != "" {
		t.Fatalf("expected empty note for t-empty, got %q", batch["t-empty"])
	}
	if batch["t-bulk-200"] == "" || batch["t-bulk-210"] == "" {
		t.Fatalf("expected chunk >200 tasks populated, got 200=%q 210=%q", batch["t-bulk-200"], batch["t-bulk-210"])
	}
}
