package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCollectDreamTaskAndRoutineLessonsFilteringAndBudget(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	h := &Hub{store: st, cfg: &config.HubConfig{}}

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	ts := func(d time.Duration) string {
		return now.Add(d).Format(state.FixedWidthUTCFormat)
	}

	// 1. Noisy successful task (must be filtered out).
	_, err = st.DB().Exec(`
		INSERT INTO bot_tasks(id, bot_id, kind, title, prompt, status, project_id, output, created_at, finished_at)
		VALUES ('tsk_noise', 'dev', 'worker', 'Routine status check', 'check', 'completed', 'pebble', 'All healthy. No issues.', ?, ?)
	`, ts(-2*time.Hour), ts(-2*time.Hour))
	if err != nil {
		t.Fatalf("insert noise task: %v", err)
	}

	// 2. Real failed worker task in project pebble (must be included).
	_, err = st.DB().Exec(`
		INSERT INTO bot_tasks(id, bot_id, kind, title, prompt, status, project_id, output, error, created_at, finished_at)
		VALUES ('tsk_fail_pebble', 'dev', 'worker', 'Build Android release', 'build', 'failed', 'pebble', 'Root cause: concurrent Gradle daemon lock contention caused build failure.', 'gradle exit status 1', ?, ?)
	`, ts(-1*time.Hour), ts(-1*time.Hour))
	if err != nil {
		t.Fatalf("insert failed task: %v", err)
	}

	// 3. Completed task with pitfall/rework lesson in another project (must be excluded when filtering project=pebble).
	_, err = st.DB().Exec(`
		INSERT INTO bot_tasks(id, bot_id, kind, title, prompt, status, project_id, output, created_at, finished_at)
		VALUES ('tsk_other_proj', 'dev', 'worker', 'Fix deploy script', 'fix', 'completed', 'other-repo', 'Fixed regression: root cause was missing env quote in deploy.sh.', ?, ?)
	`, ts(-30*time.Minute), ts(-30*time.Minute))
	if err != nil {
		t.Fatalf("insert other project task: %v", err)
	}

	// 4. Ripple post with troubleshooting blocker in project pebble.
	_, err = st.DB().Exec(`
		INSERT INTO ripples(id, bot_id, title, goal, status, project_id, created_at, updated_at)
		VALUES ('rip_1', 'dev', 'Sync Refactor', 'refactor sync', 'completed', 'pebble', ?, ?)
	`, ts(-90*time.Minute), ts(-80*time.Minute))
	if err != nil {
		t.Fatalf("insert ripple: %v", err)
	}
	_, err = st.DB().Exec(`
		INSERT INTO ripple_posts(ripple_id, bot_id, author_kind, author_alias, kind, body, created_at)
		VALUES ('rip_1', 'dev', 'worker', 'verifier', 'review', 'Rework required: data race detected in cursor map under -race.', ?),
		       ('rip_1', 'dev', 'worker', 'builder', 'update', 'ok', ?)
	`, ts(-75*time.Minute), ts(-70*time.Minute))
	if err != nil {
		t.Fatalf("insert ripple_posts: %v", err)
	}

	// 5. Routine runs: 1 noisy NO_REPLY, 5 repeated identical errors, 1 _system memory_dream run (excluded).
	for i := 0; i < 5; i++ {
		_, err = st.RecordRoutineRun(state.RoutineRun{
			BotID:       "dev",
			RoutineID:   "ci_watch",
			RoutineName: "CI Watch",
			Status:      "error",
			Error:       "timeout connecting to build cache",
			StartedAt:   ts(-time.Duration(50-i) * time.Minute),
			FinishedAt:  ts(-time.Duration(49-i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("RecordRoutineRun %d: %v", i, err)
		}
	}
	_, _ = st.RecordRoutineRun(state.RoutineRun{
		BotID:       "dev",
		RoutineID:   "health_ok",
		RoutineName: "Health OK",
		Status:      "ok",
		Output:      "NO_REPLY",
		StartedAt:   ts(-10 * time.Minute),
		FinishedAt:  ts(-9 * time.Minute),
	})
	_, _ = st.RecordRoutineRun(state.RoutineRun{
		BotID:       "_system",
		RoutineID:   "memory_dream",
		RoutineName: "Memory Dream",
		Status:      "error",
		Error:       "self error should never be fed back",
		StartedAt:   ts(-5 * time.Minute),
		FinishedAt:  ts(-4 * time.Minute),
	})

	// Check project-scoped task lessons for pebble: should include tsk_fail_pebble and rip_1 review, exclude noise & other-repo.
	pebbleLessons, latestTask := h.collectDreamTaskLessons("dev", "pebble", "", dreamMaxTaskLessons, dreamMaxLessonsTotalRunes)
	if latestTask == "" {
		t.Fatalf("expected non-empty latestTask timestamp")
	}
	joinedPebble := strings.Join(pebbleLessons, "\n")
	if !strings.Contains(joinedPebble, "Gradle daemon lock") || !strings.Contains(joinedPebble, "data race detected") {
		t.Fatalf("expected failed task and ripple pitfall in pebble lessons, got:\n%s", joinedPebble)
	}
	if strings.Contains(joinedPebble, "All healthy") || strings.Contains(joinedPebble, "other-repo") {
		t.Fatalf("unexpected noise or cross-project leakage in pebble lessons:\n%s", joinedPebble)
	}

	// Check routine lessons: 5 repeated failures collapse into 1 entry with x5; NO_REPLY and memory_dream excluded.
	routineLessons, latestRoutine := h.collectDreamRoutineLessons("dev", "", dreamMaxRoutineLessons, dreamMaxLessonsTotalRunes/2)
	if latestRoutine == "" || len(routineLessons) != 1 {
		t.Fatalf("expected exactly 1 deduplicated routine lesson, got len=%d latest=%q: %+v", len(routineLessons), latestRoutine, routineLessons)
	}
	if !strings.Contains(routineLessons[0], "x5") || !strings.Contains(routineLessons[0], "timeout connecting to build cache") {
		t.Fatalf("expected collapsed x5 routine error, got: %s", routineLessons[0])
	}
}

func TestDreamPitfallEndToEndAutoGlobalNoticeRevertAndDemote(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var capturedPrompts []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt := ""
		for _, m := range body.Messages {
			prompt += m.Content + "\n"
		}
		mu.Lock()
		capturedPrompts = append(capturedPrompts, prompt)
		mu.Unlock()

		var content string
		switch {
		case strings.Contains(prompt, "Target scope: project"):
			content = `{"summary":"project pitfalls","operations":[{"action":"ADD","scope":"project","kind":"lesson","title":"Gradle Lock Contention","text":"Never run parallel Android Gradle builds on the same machine.","tags":["pitfall","gradle"],"confidence":0.92}]}`
		case strings.Contains(prompt, "Target scope: global"):
			content = `{"summary":"global cross-project rule","operations":[{"action":"ADD","scope":"global","sourceProjectId":"pebble","kind":"rule","title":"Verify Concurrency With Race Detector","text":"Always run go test -race -count=5 for concurrent Go tests.","tags":["pitfall","go"],"confidence":0.92},{"action":"ADD","scope":"global","sourceProjectId":"pebble","kind":"lesson","title":"Verify Non-Tailscale Path","text":"Always test a direct LAN or mesh path alongside Tailscale.","tags":["pitfall","network"],"confidence":0.90}]}`
		default:
			content = `{"summary":"bot dream noop","operations":[{"action":"NOOP"}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		resp, _ := json.Marshal(map[string]any{
			"model": "gpt-test",
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "dev", Name: "Dev", ProjectTarget: "pebble"}
	h, st, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "pebble"}}

	// Seed USER.md and AGENTS.md to guarantee Dream NEVER modifies them.
	userMDPath := filepath.Join(ms.WorkspacesDir(), "_shared", "USER.md")
	agentsMDPath := filepath.Join(ms.WorkspacesDir(), "dev", "AGENTS.md")
	origUserMD := "# Shared User\nDo not auto-edit this file.\n"
	origAgentsMD := "# Dev Agents\nDo not auto-edit this file either.\n"
	if err := os.MkdirAll(filepath.Dir(userMDPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(agentsMDPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userMDPath, []byte(origUserMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentsMDPath, []byte(origAgentsMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a failed sub-bot task and failed routine run (0 main-chat messages!).
	tsNow := time.Now().UTC().Add(-1 * time.Hour).Format(state.FixedWidthUTCFormat)
	_, err := st.DB().Exec(`
		INSERT INTO bot_tasks(id, bot_id, kind, title, prompt, status, project_id, output, error, created_at, finished_at)
		VALUES ('tsk_pit_1', 'dev', 'worker', 'Android build', 'build', 'failed', 'pebble', 'Root cause: concurrent Gradle daemon contention', 'gradle failed', ?, ?)
	`, tsNow, tsNow)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.RecordRoutineRun(state.RoutineRun{
		BotID:       "dev",
		RoutineID:   "nightly_check",
		RoutineName: "Nightly Check",
		Status:      "error",
		Error:       "race detected under load",
		StartedAt:   tsNow,
		FinishedAt:  tsNow,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	report, err := h.RunMemoryDreamWithOptions(ctx, DreamRunOptions{Force: false})
	if err != nil {
		t.Fatalf("RunMemoryDreamWithOptions: %v", err)
	}
	if report.NoticesQueued != 2 {
		t.Fatalf("expected 2 auto-activated global rules queued for morning notice, got %+v", report)
	}

	// Verify sub-bot & routine lessons were injected into Dream prompts.
	mu.Lock()
	allPrompts := strings.Join(capturedPrompts, "\n---\n")
	mu.Unlock()
	for _, want := range []string{
		"Sub-Bot & Ripple Troubleshooting Lessons",
		"concurrent Gradle daemon contention",
		"Routine Incident & Inspection Lessons",
		"race detected under load",
		"Cross-Project Pitfalls & Rules",
		"Gradle Lock Contention",
	} {
		if !strings.Contains(allPrompts, want) {
			t.Fatalf("expected prompt content %q in dream prompts:\n%s", want, allPrompts)
		}
	}

	// Verify USER.md and AGENTS.md were NEVER touched.
	if raw, _ := os.ReadFile(userMDPath); string(raw) != origUserMD {
		t.Fatalf("USER.md was mutated: %q", string(raw))
	}
	if raw, _ := os.ReadFile(agentsMDPath); string(raw) != origAgentsMD {
		t.Fatalf("AGENTS.md was mutated: %q", string(raw))
	}

	// Verify project MEMORY.md was rebuilt with the lesson auto-active.
	projIdx, err := ms.ReadIndexFor(ctx, memory.ScopeProject, "", "pebble")
	if err != nil || !strings.Contains(projIdx.Content, "[lesson] Gradle Lock Contention") {
		t.Fatalf("expected project MEMORY.md rebuilt with lesson, got err=%v idx=%+v", err, projIdx)
	}

	// Flush morning notices -> must emit 1 per-item info card with 2 independent items (no radio options, no shared actions) and clear queue.
	flushed, err := h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC())
	if err != nil || flushed != 2 {
		t.Fatalf("FlushPendingDreamGlobalNotices: flushed=%d err=%v", flushed, err)
	}
	if rem := h.ListPendingDreamGlobalNotices(); len(rem) != 0 {
		t.Fatalf("expected pending notice queue cleared after flush, got %+v", rem)
	}
	// Second flush with empty queue must be silent (0 cards).
	if flushed2, err := h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC()); err != nil || flushed2 != 0 {
		t.Fatalf("expected 0 flushed on empty queue, got %d err=%v", flushed2, err)
	}

	msgs, err := st.ListMessages("dev", 10)
	if err != nil {
		t.Fatal(err)
	}
	var noticeCard *state.ChatCard
	for i := range msgs {
		if msgs[i].Role == "card" && msgs[i].Card != nil && msgs[i].Card.Code == CardCodeDreamGlobalRule {
			noticeCard = msgs[i].Card
		}
	}
	if noticeCard == nil || noticeCard.Kind != "info" || noticeCard.WakeOnResolve || len(noticeCard.Items) != 2 || len(noticeCard.Options) != 0 || len(noticeCard.Actions) != 0 {
		t.Fatalf("expected 1 per-item dream_global_rule info card (wakeOnResolve=false, 2 items, 0 options, 0 shared actions), got %+v", noticeCard)
	}

	// Action 1: Revert item 0 via RespondChatCard(itemId=item0.ID) -> global rule deleted + dismissed, item 0 marked reverted, item 1 remains active & pending!
	item0 := noticeCard.Items[0]
	item1 := noticeCard.Items[1]
	respRevert, err := h.RespondChatCard(ctx, noticeCard.ID, ChatCardRespondRequest{
		ItemID:   item0.ID,
		ActionID: "revert",
	})
	if err != nil || !respRevert.MutatedMemory || respRevert.WokeBot {
		t.Fatalf("RespondChatCard revert failed: resp=%+v err=%v", respRevert, err)
	}
	if respRevert.Message.Card == nil || respRevert.Message.Card.Status != state.ChatCardStatusPending || respRevert.Message.Card.Revision != 1 {
		t.Fatalf("expected card still pending with revision=1 after reverting 1 of 2 items, got %+v", respRevert.Message.Card)
	}
	if respRevert.Message.Card.Items[0].Status != state.ChatCardStatusConfirmed || respRevert.Message.Card.Items[0].ResolvedActionKind != "memory_revert_global" {
		t.Fatalf("expected item 0 confirmed as reverted, got %+v", respRevert.Message.Card.Items[0])
	}
	if respRevert.Message.Card.Items[1].Status != state.ChatCardStatusPending {
		t.Fatalf("expected item 1 untouched pending, got %+v", respRevert.Message.Card.Items[1])
	}
	if _, err := ms.Get(ctx, memory.GetOpts{ID: item0.ID, Scope: memory.ScopeGlobal}); err == nil {
		t.Fatalf("expected reverted global rule %s deleted", item0.ID)
	}
	if !ms.IsDismissed(ctx, memory.ScopeGlobal, "", item0.Title, item0.Description) {
		t.Fatalf("expected reverted global rule recorded in memory_dismissed")
	}
	// Item 1 must still be active!
	if got1, err := ms.Get(ctx, memory.GetOpts{ID: item1.ID, Scope: memory.ScopeGlobal}); err != nil || got1.Item.Status != memory.StatusActive {
		t.Fatalf("expected untouched rule %s to remain active, got %+v err=%v", item1.ID, got1, err)
	}

	// Idempotent repeat of item 0 revert -> succeeds without error and MutatedMemory=false.
	respRevertDup, err := h.RespondChatCard(ctx, noticeCard.ID, ChatCardRespondRequest{
		ItemID:   item0.ID,
		ActionID: "revert",
	})
	if err != nil || respRevertDup.MutatedMemory {
		t.Fatalf("expected idempotent repeat revert on item 0 to succeed with MutatedMemory=false, got resp=%+v err=%v", respRevertDup, err)
	}
	// Conflicting action (demote) on already-reverted item 0 -> ErrCardAlreadyResolved.
	if _, err := h.RespondChatCard(ctx, noticeCard.ID, ChatCardRespondRequest{ItemID: item0.ID, ActionID: "demote"}); err == nil {
		t.Fatalf("expected conflicting demote on already-reverted item 0 to fail")
	}

	// Action 2: Demote item 1 directly on the SAME card -> moved from global to project pebble, card becomes confirmed (revision=2)!
	respDemote, err := h.RespondChatCard(ctx, noticeCard.ID, ChatCardRespondRequest{
		ItemID:   item1.ID,
		ActionID: "demote",
	})
	if err != nil || !respDemote.MutatedMemory || respDemote.WokeBot {
		t.Fatalf("RespondChatCard demote failed: resp=%+v err=%v", respDemote, err)
	}
	if respDemote.Message.Card == nil || respDemote.Message.Card.Status != state.ChatCardStatusConfirmed || respDemote.Message.Card.Revision != 2 {
		t.Fatalf("expected card confirmed with revision=2 after resolving all items, got %+v", respDemote.Message.Card)
	}
	if respDemote.Message.Card.Items[1].Status != state.ChatCardStatusConfirmed || respDemote.Message.Card.Items[1].ResolvedActionKind != "memory_demote_to_project" {
		t.Fatalf("expected item 1 confirmed as demoted, got %+v", respDemote.Message.Card.Items[1])
	}
	// Verify re-hydration from persisted SQLite retains both item states.
	rehydrated, err := st.ListMessages("dev", 10)
	if err != nil {
		t.Fatal(err)
	}
	var reloadedCard *state.ChatCard
	for i := range rehydrated {
		if rehydrated[i].ID == noticeCard.ID {
			reloadedCard = rehydrated[i].Card
		}
	}
	if reloadedCard == nil || len(reloadedCard.Items) != 2 ||
		reloadedCard.Items[0].ResolvedActionKind != "memory_revert_global" ||
		reloadedCard.Items[1].ResolvedActionKind != "memory_demote_to_project" {
		t.Fatalf("expected rehydrated card to preserve both item resolved states, got %+v", reloadedCard)
	}
	// Global copy must be deleted & dismissed, and project pebble must now contain the lesson!
	if _, err := ms.Get(ctx, memory.GetOpts{ID: item1.ID, Scope: memory.ScopeGlobal}); err == nil {
		t.Fatalf("expected demoted global rule %s deleted from global scope", item1.ID)
	}
	projSearch, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "pebble", Status: memory.StatusActive, Query: "Non-Tailscale"})
	if err != nil || len(projSearch.Items) != 1 {
		t.Fatalf("expected demoted rule active in project pebble, got %+v err=%v", projSearch, err)
	}
	projIdx2, err := ms.ReadIndexFor(ctx, memory.ScopeProject, "", "pebble")
	if err != nil || !strings.Contains(projIdx2.Content, item1.Title) {
		t.Fatalf("expected demoted rule in project pebble MEMORY.md:\n%s", projIdx2.Content)
	}
}

func TestDreamBackfillLookbackDaysAndCandidateCleanup(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var prompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p := ""
		for _, m := range body.Messages {
			p += m.Content
		}
		mu.Lock()
		prompts = append(prompts, p)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"backfill ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "dev", Name: "Dev", ProjectTarget: "pebble"}
	h, st, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "pebble"}}

	now := time.Now().UTC()
	ts10d := now.Add(-10 * 24 * time.Hour).Format(state.FixedWidthUTCFormat)
	ts30d := now.Add(-30 * 24 * time.Hour).Format(state.FixedWidthUTCFormat)

	_, err := st.DB().Exec(`
		INSERT INTO bot_tasks(id, bot_id, kind, title, prompt, status, project_id, output, error, created_at, finished_at)
		VALUES
		  ('tsk_10d', 'dev', 'worker', 'Recent 10d pitfall', 'p', 'failed', 'pebble', 'Root cause: 10-day-old deadlock', 'deadlock', ?, ?),
		  ('tsk_30d', 'dev', 'worker', 'Ancient 30d pitfall', 'p', 'failed', 'pebble', 'Root cause: 30-day-old legacy bug', 'old err', ?, ?)
	`, ts10d, ts10d, ts30d, ts30d)
	if err != nil {
		t.Fatal(err)
	}

	// Seed a pending candidate to be cleaned up.
	highConf := 0.90
	cand, err := ms.Save(context.Background(), memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusCandidate,
		Title: "Backfill Promoted Rule", Text: "Keep candidate pool empty after cleanup.",
		Confidence: &highConf, SourceAuthor: memory.AuthorDream, EvidenceBots: []string{"dev"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// 1. Dry-run preview for 14-day lookback + candidate cleanup.
	dryReport, err := h.RunMemoryDreamWithOptions(ctx, DreamRunOptions{
		LookbackDays:    14,
		ClearCandidates: true,
		DryRun:          true,
	})
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	if !dryReport.DryRun || dryReport.Preview == nil || dryReport.Preview.ProjectLessons["pebble"] != 1 {
		t.Fatalf("expected 1 project lesson inside 14d window in dry-run preview, got %+v", dryReport)
	}
	if dryReport.CandidateCleanup == nil || dryReport.CandidateCleanup.Promoted != 1 {
		t.Fatalf("expected 1 candidate promotion in dry-run preview, got %+v", dryReport.CandidateCleanup)
	}
	// Verify LLM was NOT called during dry-run.
	mu.Lock()
	dryCalls := len(prompts)
	mu.Unlock()
	if dryCalls != 0 {
		t.Fatalf("expected 0 LLM calls during dry-run, got %d", dryCalls)
	}

	// 2. Real execution with 14-day lookback + candidate cleanup + flush notices.
	realReport, err := h.RunMemoryDreamWithOptions(ctx, DreamRunOptions{
		LookbackDays:    14,
		ClearCandidates: true,
		FlushNoticesNow: true,
		Force:           true,
	})
	if err != nil {
		t.Fatalf("real backfill failed: %v", err)
	}
	if realReport.CandidateCleanup == nil || realReport.CandidateCleanup.Promoted != 1 {
		t.Fatalf("expected candidate cleanup promoted=1, got %+v", realReport.CandidateCleanup)
	}
	if realReport.NoticesQueued != 1 || realReport.NoticesFlushed != 1 {
		t.Fatalf("expected promoted global rule queued and flushed, got queued=%d flushed=%d", realReport.NoticesQueued, realReport.NoticesFlushed)
	}
	if got, err := ms.Get(ctx, memory.GetOpts{ID: cand.Item.ID}); err != nil || got.Item.Status != memory.StatusActive {
		t.Fatalf("expected candidate promoted to active, got %+v err=%v", got, err)
	}

	mu.Lock()
	joined := strings.Join(prompts, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "10-day-old deadlock") {
		t.Fatalf("expected 10d pitfall in backfill prompts")
	}
	if strings.Contains(joined, "30-day-old legacy bug") {
		t.Fatalf("expected 30d pitfall excluded from 14d backfill window")
	}
}

func TestDreamPendingNoticeConcurrencyRace(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "dev", Name: "Dev", ProjectTarget: "pebble"}
	h, _, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "pebble"}}
	ctx := context.Background()

	// Seed 6 active global rules.
	items := make([]memory.DreamAutoActivatedGlobalItem, 0, 6)
	for i := 0; i < 6; i++ {
		saved, err := ms.Save(ctx, memory.SaveReq{
			Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
			Title: fmt.Sprintf("Concurrent Rule %d", i),
			Text:  fmt.Sprintf("Concurrent rule body %d.", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, memory.DreamAutoActivatedGlobalItem{
			ID:              saved.Item.ID,
			Kind:            memory.KindRule,
			Title:           saved.Item.Title,
			Text:            saved.Item.Text,
			SourceBotID:     "dev",
			SourceProjectID: "pebble",
			ActivatedAt:     time.Now().UTC().Format(time.RFC3339),
		})
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 6; i++ {
		it := items[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			h.enqueuePendingDreamGlobalNotices([]memory.DreamAutoActivatedGlobalItem{it}, time.Now().UTC())
			_ = h.ListPendingDreamGlobalNotices()
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC())
		}()
	}
	close(start)
	wg.Wait()

	// Flush any remaining items and verify queue ends completely drained with no panics/races.
	_, err := h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("final flush failed: %v", err)
	}
	if rem := h.ListPendingDreamGlobalNotices(); len(rem) != 0 {
		t.Fatalf("expected empty pending queue after final flush, got %+v", rem)
	}
}

func TestDreamGlobalRuleCardPerItemProjectPresenceConcurrencyAndLegacyUpgrade(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "chief", Name: "Chief"}
	h, st, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "pebble"}}
	ctx := context.Background()

	// Case 1: Mixed rules — one WITH sourceProjectId, one WITHOUT sourceProjectId.
	rWithProj, err := ms.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
		Title: "Pebble Sync Convergence Rule", Text: "Always run 3-round heterogeneous sync convergence tests.",
	})
	if err != nil {
		t.Fatal(err)
	}
	rNoProj, err := ms.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
		Title: "Universal Timezone Rule", Text: "Always use explicit YYYY-MM-DD HH:MM timestamps.",
	})
	if err != nil {
		t.Fatal(err)
	}

	h.enqueuePendingDreamGlobalNotices([]memory.DreamAutoActivatedGlobalItem{
		{ID: rWithProj.Item.ID, Kind: memory.KindRule, Title: rWithProj.Item.Title, Text: rWithProj.Item.Text, SourceProjectID: "pebble", ActivatedAt: time.Now().UTC().Format(time.RFC3339)},
		{ID: rNoProj.Item.ID, Kind: memory.KindRule, Title: rNoProj.Item.Title, Text: rNoProj.Item.Text, ActivatedAt: time.Now().UTC().Format(time.RFC3339)},
	}, time.Now().UTC())

	flushed, err := h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC())
	if err != nil || flushed != 2 {
		t.Fatalf("FlushPendingDreamGlobalNotices: flushed=%d err=%v", flushed, err)
	}
	msgs, err := st.ListMessages("chief", 10)
	if err != nil || len(msgs) == 0 || msgs[len(msgs)-1].Card == nil {
		t.Fatalf("expected dream notice card, got msgs=%+v err=%v", msgs, err)
	}
	mixedCard := msgs[len(msgs)-1].Card
	if len(mixedCard.Items) != 2 {
		t.Fatalf("expected 2 items, got %+v", mixedCard)
	}
	// Item 0 (has project pebble) must have demote + revert; Item 1 (no project) must ONLY have revert.
	if len(mixedCard.Items[0].Actions) != 2 || mixedCard.Items[0].Actions[0].Kind != "memory_demote_to_project" || mixedCard.Items[0].Actions[1].Kind != "memory_revert_global" {
		t.Fatalf("expected item 0 to have demote + revert, got %+v", mixedCard.Items[0].Actions)
	}
	if len(mixedCard.Items[1].Actions) != 1 || mixedCard.Items[1].Actions[0].Kind != "memory_revert_global" {
		t.Fatalf("expected item 1 (no project) to only have revert, got %+v", mixedCard.Items[1].Actions)
	}
	if !strings.Contains(mixedCard.Description, "move back to its project") {
		t.Fatalf("expected mixed card description to mention project demote, got %q", mixedCard.Description)
	}

	// Execute both items concurrently -> both MUST succeed without clobbering each other's persisted state!
	var wg sync.WaitGroup
	start := make(chan struct{})
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, rErr := h.RespondChatCard(ctx, mixedCard.ID, ChatCardRespondRequest{ItemID: rWithProj.Item.ID, ActionID: "demote"})
		errCh <- rErr
	}()
	go func() {
		defer wg.Done()
		<-start
		_, rErr := h.RespondChatCard(ctx, mixedCard.ID, ChatCardRespondRequest{ItemID: rNoProj.Item.ID, ActionID: "revert"})
		errCh <- rErr
	}()
	close(start)
	wg.Wait()
	close(errCh)
	for rErr := range errCh {
		if rErr != nil {
			t.Fatalf("concurrent per-item card response failed: %v", rErr)
		}
	}

	reloaded, found, err := st.GetMessageByUID(mixedCard.ID)
	if err != nil || !found || reloaded.Card == nil {
		t.Fatalf("GetMessageByUID failed: found=%v err=%v", found, err)
	}
	if reloaded.Card.Status != state.ChatCardStatusConfirmed || reloaded.Card.Revision != 2 {
		t.Fatalf("expected both items resolved (status=confirmed, revision=2), got %+v", reloaded.Card)
	}
	if reloaded.Card.Items[0].ResolvedActionKind != "memory_demote_to_project" || reloaded.Card.Items[1].ResolvedActionKind != "memory_revert_global" {
		t.Fatalf("expected persisted demote + revert states, got %+v", reloaded.Card.Items)
	}

	// Case 2: Only rules WITHOUT source project -> description must be revert-only (no misleading demote copy).
	rOnlyNoProj, err := ms.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
		Title: "Standalone Global Rule", Text: "No source project attached.",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.enqueuePendingDreamGlobalNotices([]memory.DreamAutoActivatedGlobalItem{
		{ID: rOnlyNoProj.Item.ID, Kind: memory.KindRule, Title: rOnlyNoProj.Item.Title, Text: rOnlyNoProj.Item.Text, ActivatedAt: time.Now().UTC().Format(time.RFC3339)},
	}, time.Now().UTC())
	if flushed2, err := h.FlushPendingDreamGlobalNotices(ctx, time.Now().UTC()); err != nil || flushed2 != 1 {
		t.Fatalf("flush revert-only card: flushed=%d err=%v", flushed2, err)
	}
	msgs2, _ := st.ListMessages("chief", 10)
	revertOnlyCard := msgs2[len(msgs2)-1].Card
	if strings.Contains(revertOnlyCard.Description, "project") {
		t.Fatalf("expected revert-only description when no rule has source project, got %q", revertOnlyCard.Description)
	}
	if len(revertOnlyCard.Items) != 1 || len(revertOnlyCard.Items[0].Actions) != 1 || revertOnlyCard.Items[0].Actions[0].Kind != "memory_revert_global" {
		t.Fatalf("expected single revert-only item, got %+v", revertOnlyCard.Items)
	}

	// Case 3: Legacy multi-rule choice card (persisted before this fix) -> upgrades cleanly on per-item action!
	rLegA, err := ms.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
		Title: "Legacy Rule A", Text: "Legacy rule A body.",
	})
	if err != nil {
		t.Fatal(err)
	}
	rLegB, err := ms.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusActive,
		Title: "Legacy Rule B", Text: "Legacy rule B body.",
	})
	if err != nil {
		t.Fatal(err)
	}
	wakeFalse := false
	legacyMsg, err := h.CreateChatCard("chief", ChatCardCreateRequest{
		Kind:           "choice",
		Code:           CardCodeDreamGlobalRule,
		Badge:          "Dream",
		Title:          "Global rule auto-activated",
		Description:    "Active by default. Revert or move back to its project anytime.",
		SelectedOption: rLegA.Item.ID,
		Options: []state.ChatCardOption{
			{ID: rLegA.Item.ID, Label: rLegA.Item.Title, Description: rLegA.Item.Text, Badge: "pebble", Payload: map[string]any{"memoryId": rLegA.Item.ID, "projectId": "pebble"}},
			{ID: rLegB.Item.ID, Label: rLegB.Item.Title, Description: rLegB.Item.Text, Payload: map[string]any{"memoryId": rLegB.Item.ID}},
		},
		Actions:       []state.ChatCardAction{{ID: "revert", Label: "Revert", Style: "danger", Kind: "memory_revert_global"}},
		WakeOnResolve: &wakeFalse,
	})
	if err != nil {
		t.Fatalf("CreateChatCard legacy choice: %v", err)
	}
	// Click demote on item A (even though legacy card didn't have a shared demote button!)
	legResp, err := h.RespondChatCard(ctx, legacyMsg.Card.ID, ChatCardRespondRequest{ItemID: rLegA.Item.ID, ActionID: "demote"})
	if err != nil || !legResp.MutatedMemory || legResp.Message.Card == nil {
		t.Fatalf("legacy per-item demote failed: resp=%+v err=%v", legResp, err)
	}
	if len(legResp.Message.Card.Items) != 2 || len(legResp.Message.Card.Options) != 0 {
		t.Fatalf("expected legacy card upgraded to 2 items with 0 options, got %+v", legResp.Message.Card)
	}
	if legResp.Message.Card.Items[0].ResolvedActionKind != "memory_demote_to_project" || legResp.Message.Card.Items[1].Status != state.ChatCardStatusPending {
		t.Fatalf("expected legacy item 0 demoted and item 1 still pending, got %+v", legResp.Message.Card.Items)
	}
}
