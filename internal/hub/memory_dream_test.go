package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDreamScopeProjectIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	ms, err := memory.NewStore(wsDir, st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	defer ms.Close()

	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	// 1. Verify sanitizePrivateBotDreamPlan hard-blocks ScopeProject AND ScopeGlobal AND foreign bots.
	plan := &memory.DreamPlan{
		Summary: "private test",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionAdd, Scope: memory.ScopeProject, Title: "Proj Secret", Text: "Should be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: "PROJECT", Title: "Proj Upper", Text: "Should also be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: memory.ScopeGlobal, Title: "Global Leak", Text: "Should be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: memory.ScopeBot, BotID: "other-bot", Title: "Cross Bot", Text: "Should be forced to own bot scope"},
		},
	}
	sanitizePrivateBotDreamPlan(plan, "priv-bot")
	for i, op := range plan.Operations {
		if op.Scope != memory.ScopeBot || op.BotID != "priv-bot" {
			t.Fatalf("op[%d] not forced to private bot scope: %+v", i, op)
		}
	}

	// 2. Verify private bot is hard-blocked from dreamProjectsForBot and runProjectDreamPass.
	privBot := config.BotConfig{ID: "priv-bot", PrivateSessions: true, ProjectTarget: "proj-a"}
	if got := h.dreamProjectsForBot(privBot); len(got) != 0 {
		t.Fatalf("expected private bot dreamProjectsForBot empty, got %v", got)
	}
	projRes := h.runProjectDreamPass(ctx, privBot, "proj-a", false, 1, true)
	if !projRes.Skipped {
		t.Fatalf("expected private bot project dream pass to be skipped, got %+v", projRes)
	}

	// 3. Verify project dream cursor does NOT collide with bot dream cursor of same ID.
	botCur := memory.DreamCursor{RunCount: 7, LastDailyDate: "2026-12-20"}
	if err := ms.SetDreamCursor(memory.ScopeBot, "alpha", botCur); err != nil {
		t.Fatalf("SetDreamCursor bot: %v", err)
	}
	projCur := projectDreamCursor{DreamCursor: memory.DreamCursor{RunCount: 3, LastDailyDate: "2026-12-23"}}
	if err := h.setProjectDreamCursor("alpha", projCur); err != nil {
		t.Fatalf("setProjectDreamCursor: %v", err)
	}
	if got := ms.GetDreamCursor(memory.ScopeBot, "alpha"); got.RunCount != 7 {
		t.Fatalf("bot cursor clobbered by project cursor: %+v", got)
	}
	if got := h.getProjectDreamCursor("alpha"); got.RunCount != 3 || got.LastDailyDate != "2026-12-23" {
		t.Fatalf("unexpected project cursor: %+v", got)
	}

	// 4. Verify applyProjectDreamPlan isolates ScopeProject items from ScopeBot and other projects.
	projPlanA := &memory.DreamPlan{
		Summary: "proj-a dream",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionAdd, Scope: memory.ScopeBot, Title: "ProjA Arch", Text: "proj-a uses hexagonal ports and adapters."},
		},
	}
	appliedA, err := h.applyProjectDreamPlan(ctx, "proj-a", projPlanA, "worker", []string{"sess-1"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-a: %v", err)
	}
	if appliedA.Added != 1 {
		t.Fatalf("expected 1 item added to proj-a, got %+v", appliedA)
	}

	// Item must exist in proj-a only (not ScopeBot, not proj-b).
	resA, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "proj-a", Query: "hexagonal"})
	if err != nil || len(resA.Items) != 1 || resA.Items[0].ProjectID != "proj-a" || resA.Items[0].Scope != memory.ScopeProject {
		t.Fatalf("expected item in proj-a, got err=%v items=%+v", err, resA)
	}
	resB, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "proj-b", Query: "hexagonal"})
	if err != nil || len(resB.Items) != 0 {
		t.Fatalf("expected item absent from proj-b, got err=%v items=%+v", err, resB)
	}
	resBot, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: "worker", Query: "hexagonal"})
	if err != nil || len(resBot.Items) != 0 {
		t.Fatalf("expected item absent from bot scope, got err=%v items=%+v", err, resBot)
	}

	// Cross-project UPDATE from proj-b must be skipped/blocked and leave proj-a untouched.
	projPlanB := &memory.DreamPlan{
		Summary: "proj-b attempt",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionUpdate, ID: resA.Items[0].ID, Title: "Hijacked", Text: "should not overwrite"},
		},
	}
	appliedB, err := h.applyProjectDreamPlan(ctx, "proj-b", projPlanB, "worker", []string{"sess-2"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-b: %v", err)
	}
	if appliedB.Updated != 0 {
		t.Fatalf("expected cross-project UPDATE blocked/skipped, got %+v", appliedB)
	}
	gotA, err := ms.Get(ctx, memory.GetOpts{ID: resA.Items[0].ID, Scope: memory.ScopeProject, ProjectID: "proj-a"})
	if err != nil || gotA.Item.Title != "ProjA Arch" {
		t.Fatalf("proj-a item was mutated: err=%v item=%+v", err, gotA)
	}
}

func insertTestDreamMessage(t *testing.T, st *state.Store, uid, sessID, botID, role, text string, turn int) int64 {
	t.Helper()
	res, err := st.DB().Exec(
		`INSERT INTO messages (msg_uid, session_id, bot_id, turn, role, text, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uid, sessID, botID, turn, role, text, "2026-12-24T12:00:00.000000000Z",
	)
	if err != nil {
		t.Fatalf("insert message %s: %v", uid, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id %s: %v", uid, err)
	}
	return id
}

func newTestProjectDreamHub(t *testing.T, srvURL string, bots []config.BotConfig) (*Hub, *state.Store, *memory.Store) {
	t.Helper()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ms, err := memory.NewStore(wsDir, st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	t.Cleanup(func() { ms.Close() })
	cfg := &config.HubConfig{
		Bots: bots,
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  srvURL,
			Model:    "gpt-test",
			APIKey:   "sk-test",
		},
	}
	reg := harness.NewRegistry()
	h := New(cfg, st, nil, reg)
	h.memory = ms
	t.Cleanup(func() { h.Close() })
	return h, st, ms
}

func TestProjectDreamMinNewGateAndPerBotCursor(t *testing.T) {
	t.Parallel()
	var llmCalls atomic.Int32
	var shouldFail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		if shouldFail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	botA := config.BotConfig{ID: "bot-a", Name: "Bot A", ProjectTarget: "proj-gate"}
	botB := config.BotConfig{ID: "bot-b", Name: "Bot B", ProjectTarget: "proj-shared"}
	botC := config.BotConfig{ID: "bot-c", Name: "Bot C", ProjectTarget: "proj-shared"}
	privBot := config.BotConfig{ID: "priv-bot", Name: "Private", PrivateSessions: true, ProjectTarget: "proj-priv"}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{botA, botB, botC, privBot})
	ctx := context.Background()
	defaultMinNew := (&config.MemoryConfig{}).EffectiveDreamMinNewMessages()
	if defaultMinNew != 4 {
		t.Fatalf("expected default EffectiveDreamMinNewMessages == 4, got %d", defaultMinNew)
	}

	// 1. Default minNew = 4: 3 messages must skip runProjectDreamPass and write NO project cursor.
	for i := 1; i <= 3; i++ {
		insertTestDreamMessage(t, st, fmt.Sprintf("a-%d", i), "sa-1", botA.ID, "user", fmt.Sprintf("msg %d", i), i)
	}
	resSkip := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false)
	if !resSkip.Skipped {
		t.Fatalf("expected 3 messages to skip with minNew=%d, got %+v", defaultMinNew, resSkip)
	}
	if raw := strings.TrimSpace(st.GetMeta(projectDreamCursorKey("proj-gate"))); raw != "" {
		t.Fatalf("expected no project cursor written on skip, got %q", raw)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls on skip, got %d", llmCalls.Load())
	}

	// 2. 4th message with failure must NOT advance BotMessageRowIDs[botA.ID].
	maxRowA := insertTestDreamMessage(t, st, "a-4", "sa-1", botA.ID, "user", "msg 4", 4)
	shouldFail.Store(true)
	resFail := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false)
	if resFail.Error == "" {
		t.Fatalf("expected error on simulated LLM failure, got %+v", resFail)
	}
	if raw := strings.TrimSpace(st.GetMeta(projectDreamCursorKey("proj-gate"))); raw != "" {
		t.Fatalf("expected cursor unchanged after failure, got %q", raw)
	}

	// 3. 4 messages with success must run and record BotMessageRowIDs[botA.ID] == maxRowA.
	shouldFail.Store(false)
	resRun := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false)
	if resRun.Skipped || resRun.Error != "" {
		t.Fatalf("expected 4 messages to run with minNew=%d, got %+v", defaultMinNew, resRun)
	}
	gotCurA := h.getProjectDreamCursor("proj-gate")
	if gotCurA.BotMessageRowIDs[botA.ID] != maxRowA || gotCurA.LastMessageRowID != maxRowA || gotCurA.RunCount != 1 {
		t.Fatalf("unexpected proj-gate cursor: %+v (want bot-a=%d)", gotCurA, maxRowA)
	}

	// 4. Red-Team multi-bot shared project: botB's messages are OLDER (lower row IDs) than botC's.
	var maxRowB, maxRowC int64
	for i := 1; i <= 4; i++ {
		maxRowB = insertTestDreamMessage(t, st, fmt.Sprintf("b-%d", i), "sb-1", botB.ID, "user", fmt.Sprintf("old b msg %d", i), i)
	}
	for i := 1; i <= 4; i++ {
		maxRowC = insertTestDreamMessage(t, st, fmt.Sprintf("c-%d", i), "sc-1", botC.ID, "user", fmt.Sprintf("new c msg %d", i), i)
	}
	if maxRowC <= maxRowB {
		t.Fatalf("test setup expected maxRowC (%d) > maxRowB (%d)", maxRowC, maxRowB)
	}
	// botC runs first and advances LastMessageRowID past botB's messages.
	resC := h.runProjectDreamPass(ctx, botC, "proj-shared", true, defaultMinNew, false)
	if resC.Skipped || resC.Error != "" {
		t.Fatalf("expected botC project dream pass to run, got %+v", resC)
	}
	// botB must NOT be starved by botC's LastMessageRowID.
	resB := h.runProjectDreamPass(ctx, botB, "proj-shared", true, defaultMinNew, false)
	if resB.Skipped || resB.Error != "" {
		t.Fatalf("expected botB NOT starved by botC cursor, got %+v", resB)
	}
	gotShared := h.getProjectDreamCursor("proj-shared")
	if gotShared.BotMessageRowIDs[botC.ID] != maxRowC || gotShared.BotMessageRowIDs[botB.ID] != maxRowB || gotShared.LastMessageRowID != maxRowC {
		t.Fatalf("unexpected proj-shared cursor: %+v (want botC=%d botB=%d last=%d)", gotShared, maxRowC, maxRowB, maxRowC)
	}
	// Re-running botB immediately must now skip because its per-bot cursor is caught up.
	resB2 := h.runProjectDreamPass(ctx, botB, "proj-shared", true, defaultMinNew, false)
	if !resB2.Skipped {
		t.Fatalf("expected botB second pass skipped after cursor advanced, got %+v", resB2)
	}

	// 5. PrivateSessions isolation: >= 4 messages still produces 0 project dream runs and no project cursor.
	for i := 1; i <= 5; i++ {
		insertTestDreamMessage(t, st, fmt.Sprintf("p-%d", i), "sp-1", privBot.ID, "user", fmt.Sprintf("private msg %d", i), i)
	}
	callsBeforePriv := llmCalls.Load()
	resPriv := h.runProjectDreamPass(ctx, privBot, "proj-priv", true, defaultMinNew, false)
	if !resPriv.Skipped {
		t.Fatalf("expected PrivateSessions bot project dream skipped, got %+v", resPriv)
	}
	if raw := strings.TrimSpace(st.GetMeta(projectDreamCursorKey("proj-priv"))); raw != "" {
		t.Fatalf("expected no project cursor for PrivateSessions bot, got %q", raw)
	}
	if llmCalls.Load() != callsBeforePriv {
		t.Fatalf("expected no LLM call for PrivateSessions project dream")
	}

	// 6. Legacy cursor migration: empty BotMessageRowIDs with LastMessageRowID > 0 still prevents re-reading old rows.
	legacyCur := projectDreamCursor{DreamCursor: memory.DreamCursor{LastMessageRowID: maxRowA, RunCount: 1}}
	if err := h.setProjectDreamCursor("proj-legacy", legacyCur); err != nil {
		t.Fatalf("setProjectDreamCursor legacy: %v", err)
	}
	resLegacy := h.runProjectDreamPass(ctx, botA, "proj-legacy", true, defaultMinNew, false)
	if !resLegacy.Skipped {
		t.Fatalf("expected legacy cursor to skip already-processed rows, got %+v", resLegacy)
	}
}

func insertTestBotTask(t *testing.T, st *state.Store, id, botID, projectID, createdAt string) {
	t.Helper()
	_, err := st.DB().Exec(
		`INSERT INTO bot_tasks (id, bot_id, kind, title, prompt, status, project_id, created_at) VALUES (?, ?, 'worker', ?, 'prompt', 'done', ?, ?)`,
		id, botID, id, projectID, createdAt,
	)
	if err != nil {
		t.Fatalf("insert bot_tasks %s: %v", id, err)
	}
}

func assertDiagFieldsOnlyAllowedKeys(t *testing.T, entry diaglog.Entry) {
	t.Helper()
	allowed := map[string]bool{"bot": true, "project": true, "reason": true}
	for k := range entry.Fields {
		if !allowed[k] {
			t.Fatalf("unexpected diag field %q in %s: %+v", k, entry.Message, entry.Fields)
		}
	}
}

func TestDreamProjectsForBotHardeningAndDiagnostics(t *testing.T) {
	t.Parallel()
	var shouldFail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shouldFail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	botFallback := config.BotConfig{
		ID:              "bot-fallback",
		Name:            "Fallback",
		AllowedProjects: []string{"p1", "missing-proj", "p2", "p3", "p4", "p5", "p6"},
	}
	botEmpty := config.BotConfig{
		ID:   "bot-empty",
		Name: "Empty",
	}
	botTaskStale := config.BotConfig{
		ID:   "bot-task-stale",
		Name: "TaskStale",
	}
	botPriv := config.BotConfig{
		ID:              "bot-priv",
		Name:            "Private",
		PrivateSessions: true,
		AllowedProjects: []string{"p1", "p2"},
	}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{botFallback, botEmpty, botTaskStale, botPriv})
	h.cfg.Projects = []project.ProjectConfig{
		{ID: "p1"}, {ID: "p2"}, {ID: "p3"}, {ID: "p4"}, {ID: "p5"}, {ID: "p6"},
	}

	// 1. AllowedProjects fallback activates when projectTarget is empty and bot_tasks has 0 rows,
	// rejecting non-existent IDs and capping at 5.
	gotFallback := h.dreamProjectsForBot(botFallback)
	wantFallback := []string{"p1", "p2", "p3", "p4", "p5"}
	if !reflect.DeepEqual(gotFallback, wantFallback) {
		t.Fatalf("dreamProjectsForBot(fallback) = %v, want %v", gotFallback, wantFallback)
	}

	// 2. Empty/nil AllowedProjects with no projectTarget and no bot_tasks yields 0 projects (no fan-out).
	if gotEmpty := h.dreamProjectsForBot(botEmpty); len(gotEmpty) != 0 {
		t.Fatalf("expected no fan-out for unrestricted bot with no target/tasks, got %v", gotEmpty)
	}

	// 3. Stale/unconfigured project ID in bot_tasks is rejected by h.ProjectExists(pid); valid one passes.
	insertTestBotTask(t, st, "t-stale", botTaskStale.ID, "deleted-proj", "2026-12-25T10:00:00Z")
	insertTestBotTask(t, st, "t-valid", botTaskStale.ID, "p2", "2026-12-25T09:00:00Z")
	gotTask := h.dreamProjectsForBot(botTaskStale)
	if !reflect.DeepEqual(gotTask, []string{"p2"}) {
		t.Fatalf("dreamProjectsForBot(taskStale) = %v, want [p2]", gotTask)
	}

	// 4. PrivateSessions=true bot never runs ScopeProject dream even with AllowedProjects configured.
	if gotPriv := h.dreamProjectsForBot(botPriv); len(gotPriv) != 0 {
		t.Fatalf("expected PrivateSessions bot dreamProjectsForBot empty, got %v", gotPriv)
	}
	resPriv := h.runDreamForBot(context.Background(), botPriv, true, 4, false)
	if len(resPriv.ProjectResults) != 0 {
		t.Fatalf("expected no project dream results for PrivateSessions bot, got %+v", resPriv.ProjectResults)
	}

	// 5. Verify diagnostic logs for skipped and error paths use exact schema and expected reasons.
	resEmpty := h.runDreamForBot(context.Background(), botEmpty, true, 4, false)
	if !resEmpty.Skipped {
		t.Fatalf("expected botEmpty dream skipped, got %+v", resEmpty)
	}

	shouldFail.Store(true)
	resErr := h.runProjectDreamPass(context.Background(), botFallback, "p1", true, 4, true)
	if resErr.Error == "" {
		t.Fatalf("expected error from failing LLM backend, got %+v", resErr)
	}

	entries := h.DiagLogs().Query(diaglog.QueryFilter{Category: "cache", Limit: 100}).Entries
	var sawNotFoundFallback, sawNotFoundTask, sawPrivSkip, sawNoProjectsSkip, sawBgErr bool
	for _, e := range entries {
		if e.Message != "memory_dream_project_skipped" && e.Message != "memory_dream_project_error" {
			continue
		}
		assertDiagFieldsOnlyAllowedKeys(t, e)
		if e.Message == "memory_dream_project_skipped" {
			if e.Level != "info" {
				t.Fatalf("expected info level for memory_dream_project_skipped, got %q (%+v)", e.Level, e)
			}
			switch {
			case e.Fields["bot"] == botFallback.ID && e.Fields["project"] == "missing-proj" && e.Fields["reason"] == "project_not_found":
				sawNotFoundFallback = true
			case e.Fields["bot"] == botTaskStale.ID && e.Fields["project"] == "deleted-proj" && e.Fields["reason"] == "project_not_found":
				sawNotFoundTask = true
			case e.Fields["bot"] == botPriv.ID && e.Fields["reason"] == "private_sessions":
				sawPrivSkip = true
			case e.Fields["bot"] == botEmpty.ID && e.Fields["reason"] == "no_projects_resolved":
				sawNoProjectsSkip = true
			}
		}
		if e.Message == "memory_dream_project_error" &&
			e.Level == "error" &&
			e.Fields["bot"] == botFallback.ID &&
			e.Fields["project"] == "p1" &&
			e.Fields["reason"] == "background_task_failed" {
			sawBgErr = true
		}
	}
	if !sawNotFoundFallback || !sawNotFoundTask || !sawPrivSkip || !sawNoProjectsSkip || !sawBgErr {
		t.Fatalf(
			"missing expected diagnostics: notFoundFallback=%v notFoundTask=%v privSkip=%v noProjectsSkip=%v bgErr=%v (entries=%+v)",
			sawNotFoundFallback, sawNotFoundTask, sawPrivSkip, sawNoProjectsSkip, sawBgErr, entries,
		)
	}
}

func TestCollectDreamCompactionBlocksEmptyReturnsBlankTimestamp(t *testing.T) {
	t.Parallel()
	var llmCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "bot-compact", Name: "Compact", ProjectTarget: "proj-compact"}
	h, _, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-compact"}}

	const botSince = "2026-12-25T10:00:00Z"
	if err := ms.SetDreamCursor(memory.ScopeBot, bot.ID, memory.DreamCursor{LastCompactionBlockAt: botSince}); err != nil {
		t.Fatalf("SetDreamCursor: %v", err)
	}
	blocks, latestAt, sessionIDs := h.collectDreamCompactionBlocks(bot.ID, botSince)
	if len(blocks) != 0 || latestAt != "" || len(sessionIDs) != 0 {
		t.Fatalf("expected empty blocks and blank latestCreatedAt, got blocks=%d latestAt=%q sessions=%v", len(blocks), latestAt, sessionIDs)
	}

	// Nil store guard also returns blank timestamp.
	nilStoreHub := &Hub{}
	if b, ts, s := nilStoreHub.collectDreamCompactionBlocks(bot.ID, botSince); len(b) != 0 || ts != "" || len(s) != 0 {
		t.Fatalf("expected nil store collectDreamCompactionBlocks empty, got b=%d ts=%q s=%v", len(b), ts, s)
	}

	// runProjectDreamPass must skip with no_new_project_activity and not advance project cursor.
	projRes := h.runProjectDreamPass(context.Background(), bot, "proj-compact", true, 4, false)
	if !projRes.Skipped || projRes.Reason != "no new project activity" {
		t.Fatalf("expected project dream skipped (no new project activity), got %+v", projRes)
	}
	if cur := h.getProjectDreamCursor("proj-compact"); cur.LastCompactionBlockAt != "" || len(cur.BotCompactionBlockAt) != 0 || cur.RunCount != 0 {
		t.Fatalf("expected project cursor untouched on skip, got %+v", cur)
	}
	// Even if a legacy scalar LastCompactionBlockAt is set with 0 blocks in store, guard blocks false trigger.
	if err := h.setProjectDreamCursor("proj-compact", projectDreamCursor{DreamCursor: memory.DreamCursor{LastCompactionBlockAt: botSince}}); err != nil {
		t.Fatalf("setProjectDreamCursor: %v", err)
	}
	projResStale := h.runProjectDreamPass(context.Background(), bot, "proj-compact", true, 4, false)
	if !projResStale.Skipped || projResStale.Reason != "no new project activity" {
		t.Fatalf("expected stale timestamp with 0 blocks to skip, got %+v", projResStale)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls, got %d", llmCalls.Load())
	}
}

func TestProjectDreamBotAheadOfProjectCompactionCursor(t *testing.T) {
	t.Parallel()
	var llmCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"picked up compaction block\",\"operations\":[{\"action\":\"ADD\",\"scope\":\"project\",\"kind\":\"fact\",\"title\":\"Compacted Arch\",\"text\":\"Project uses WAL mode.\"}]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "bot-ahead", Name: "AheadBot", ProjectTarget: "proj-ahead"}
	h, st, ms := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-ahead"}}

	t1 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	blk, err := st.CreateCompactionBlock(state.CompactionBlock{
		ID:        "cmp_ahead_1",
		BotID:     bot.ID,
		SessionID: "sess-ahead-1",
		Topic:     "WAL architecture",
		Summary:   "Confirmed SQLite WAL mode decision.",
		CreatedAt: t1,
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock: %v", err)
	}
	// Simulate bot dream having already advanced past blk while project cursor is empty.
	if err := ms.SetDreamCursor(memory.ScopeBot, bot.ID, memory.DreamCursor{LastCompactionBlockAt: blk.CreatedAt}); err != nil {
		t.Fatalf("SetDreamCursor: %v", err)
	}
	callerSessions := []string{"caller-sess-orig"}
	res := h.runProjectDreamPass(context.Background(), bot, "proj-ahead", true, 4, false)
	if res.Skipped || res.Error != "" {
		t.Fatalf("expected project dream to pick up compaction block even though bot cursor is ahead, got %+v", res)
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", llmCalls.Load())
	}
	if callerSessions[0] != "caller-sess-orig" || len(callerSessions) != 1 {
		t.Fatalf("caller sessionIDs slice mutated: %v", callerSessions)
	}
	gotCur := h.getProjectDreamCursor("proj-ahead")
	if gotCur.BotCompactionBlockAt[bot.ID] != blk.CreatedAt || gotCur.LastCompactionBlockAt != blk.CreatedAt || gotCur.RunCount != 1 {
		t.Fatalf("unexpected proj-ahead cursor: %+v (want %s)", gotCur, blk.CreatedAt)
	}
	// Verify blockSessionIDs was merged into applied memory evidence.
	searchRes, err := ms.Search(context.Background(), memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "proj-ahead", Query: "WAL"})
	if err != nil || len(searchRes.Items) != 1 {
		t.Fatalf("expected saved project memory, err=%v items=%+v", err, searchRes)
	}
	gotItem, err := ms.Get(context.Background(), memory.GetOpts{ID: searchRes.Items[0].ID, Scope: memory.ScopeProject, ProjectID: "proj-ahead"})
	if err != nil || gotItem == nil || gotItem.Item == nil {
		t.Fatalf("ms.Get project memory: err=%v got=%+v", err, gotItem)
	}
	if len(gotItem.Item.EvidenceSessions) != 1 || gotItem.Item.EvidenceSessions[0] != "sess-ahead-1" {
		t.Fatalf("expected merged block session id in evidence, got %v (SourceSession=%q)", gotItem.Item.EvidenceSessions, gotItem.Item.SourceSession)
	}
	// Second pass must now skip because BotCompactionBlockAt[bot.ID] is caught up.
	res2 := h.runProjectDreamPass(context.Background(), bot, "proj-ahead", true, 4, false)
	if !res2.Skipped {
		t.Fatalf("expected second pass skipped after per-bot compaction cursor updated, got %+v", res2)
	}
}

func TestProjectDreamMultiBotCompactionNonInterference(t *testing.T) {
	t.Parallel()
	var llmCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	botA := config.BotConfig{ID: "botA", Name: "Bot A", ProjectTarget: "proj-multi"}
	botB := config.BotConfig{ID: "botB", Name: "Bot B", ProjectTarget: "proj-multi"}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{botA, botB})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-multi"}}

	t1 := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	t2 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	blkB, err := st.CreateCompactionBlock(state.CompactionBlock{
		ID: "cmp_b_t1", BotID: botB.ID, SessionID: "sb-1", Topic: "Bot B older", CreatedAt: t1,
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock botB: %v", err)
	}
	blkA, err := st.CreateCompactionBlock(state.CompactionBlock{
		ID: "cmp_a_t2", BotID: botA.ID, SessionID: "sa-1", Topic: "Bot A newer", CreatedAt: t2,
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock botA: %v", err)
	}

	// Bot A dreams T2 first, advancing scalar LastCompactionBlockAt to T2.
	resA := h.runProjectDreamPass(context.Background(), botA, "proj-multi", true, 4, false)
	if resA.Skipped || resA.Error != "" {
		t.Fatalf("expected botA project dream to run, got %+v", resA)
	}
	// Bot B has an un-dreamed block at T1 < T2 and must NOT be skipped.
	resB := h.runProjectDreamPass(context.Background(), botB, "proj-multi", true, 4, false)
	if resB.Skipped || resB.Error != "" {
		t.Fatalf("expected botB NOT skipped despite botA cursor T2 > T1, got %+v", resB)
	}
	if llmCalls.Load() != 2 {
		t.Fatalf("expected 2 LLM calls (botA + botB), got %d", llmCalls.Load())
	}
	gotCur := h.getProjectDreamCursor("proj-multi")
	if gotCur.BotCompactionBlockAt[botA.ID] != blkA.CreatedAt {
		t.Fatalf("expected BotCompactionBlockAt[botA]=%s preserved, got %+v", blkA.CreatedAt, gotCur)
	}
	if gotCur.BotCompactionBlockAt[botB.ID] != blkB.CreatedAt {
		t.Fatalf("expected BotCompactionBlockAt[botB]=%s, got %+v", blkB.CreatedAt, gotCur)
	}
	if gotCur.LastCompactionBlockAt != blkA.CreatedAt {
		t.Fatalf("expected scalar LastCompactionBlockAt monotonic at %s, got %+v", blkA.CreatedAt, gotCur)
	}
}

func TestProjectDreamLegacyCompactionCursorFallback(t *testing.T) {
	t.Parallel()
	var llmCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "bot-legacy", Name: "LegacyBot", ProjectTarget: "proj-legacy-compact"}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-legacy-compact"}}

	t1 := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	t2 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	if _, err := st.CreateCompactionBlock(state.CompactionBlock{
		ID: "cmp_legacy_t1", BotID: bot.ID, SessionID: "sl-1", Topic: "Old block", CreatedAt: t1,
	}); err != nil {
		t.Fatalf("CreateCompactionBlock t1: %v", err)
	}
	// Legacy cursor with LastCompactionBlockAt=T1 and nil BotCompactionBlockAt.
	if err := h.setProjectDreamCursor("proj-legacy-compact", projectDreamCursor{
		DreamCursor: memory.DreamCursor{LastCompactionBlockAt: t1, RunCount: 1},
	}); err != nil {
		t.Fatalf("setProjectDreamCursor: %v", err)
	}

	// Block <= T1 must be skipped.
	resSkip := h.runProjectDreamPass(context.Background(), bot, "proj-legacy-compact", true, 4, false)
	if !resSkip.Skipped {
		t.Fatalf("expected legacy cursor to skip block <= T1, got %+v", resSkip)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls on legacy skip, got %d", llmCalls.Load())
	}

	// Block > T1 must trigger and populate BotCompactionBlockAt[bot.ID].
	blk2, err := st.CreateCompactionBlock(state.CompactionBlock{
		ID: "cmp_legacy_t2", BotID: bot.ID, SessionID: "sl-2", Topic: "New block", CreatedAt: t2,
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock t2: %v", err)
	}
	resRun := h.runProjectDreamPass(context.Background(), bot, "proj-legacy-compact", true, 4, false)
	if resRun.Skipped || resRun.Error != "" {
		t.Fatalf("expected legacy cursor to trigger on block > T1, got %+v", resRun)
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", llmCalls.Load())
	}
	gotCur := h.getProjectDreamCursor("proj-legacy-compact")
	if gotCur.BotCompactionBlockAt[bot.ID] != blk2.CreatedAt || gotCur.LastCompactionBlockAt != blk2.CreatedAt {
		t.Fatalf("expected BotCompactionBlockAt[%s]=%s and LastCompactionBlockAt=%s, got %+v", bot.ID, blk2.CreatedAt, blk2.CreatedAt, gotCur)
	}
}

func TestRunDreamForBotRunsProjectDreamsOnBotError(t *testing.T) {
	t.Parallel()
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			// First call (bot dream): invalid JSON triggers memory.ParseDreamPlan error.
			_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"not-valid-json"}}]}`))
			return
		}
		// Subsequent calls (project dream): valid empty plan.
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"proj ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "bot-err", Name: "ErrBot", ProjectTarget: "proj-err"}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-err"}}
	for i := 1; i <= 4; i++ {
		insertTestDreamMessage(t, st, fmt.Sprintf("err-%d", i), "se-1", bot.ID, "user", fmt.Sprintf("msg %d", i), i)
	}

	res := h.runDreamForBot(context.Background(), bot, true, 4, false)
	if res.Error == "" {
		t.Fatalf("expected bot dream error from invalid JSON, got %+v", res)
	}
	if len(res.ProjectResults) != 1 {
		t.Fatalf("expected 1 project dream result even on bot error, got %+v", res.ProjectResults)
	}
	if res.ProjectResults[0].Error != "" || res.ProjectResults[0].Skipped {
		t.Fatalf("expected project dream to succeed cleanly, got %+v", res.ProjectResults[0])
	}
	if got := h.getProjectDreamCursor("proj-err"); got.RunCount != 1 {
		t.Fatalf("expected proj-err cursor RunCount=1, got %+v", got)
	}

	// Cancelled ctx must skip the deferred project dream.
	callsBeforeCancel := reqCount.Load()
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	resCancelled := h.runDreamForBot(cancelCtx, bot, true, 4, false)
	if len(resCancelled.ProjectResults) != 0 {
		t.Fatalf("expected cancelled ctx to skip deferred project dream, got %+v", resCancelled.ProjectResults)
	}
	if reqCount.Load() != callsBeforeCancel {
		t.Fatalf("expected 0 LLM calls with cancelled ctx, got %d", reqCount.Load()-callsBeforeCancel)
	}
}

func TestRunDreamForBotRunsProjectDreamsOnceOnSkipAndSuccess(t *testing.T) {
	t.Parallel()
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-test","choices":[{"message":{"content":"{\"summary\":\"ok\",\"operations\":[]}"}}]}`))
	}))
	defer srv.Close()

	bot := config.BotConfig{ID: "bot-once", Name: "OnceBot", ProjectTarget: "proj-once"}
	h, st, _ := newTestProjectDreamHub(t, srv.URL, []config.BotConfig{bot})
	h.cfg.Projects = []project.ProjectConfig{{ID: "proj-once"}}

	// Skip path: 0 messages -> bot dream skips, project dream runs exactly once (and skips).
	resSkip := h.runDreamForBot(context.Background(), bot, true, 4, false)
	if !resSkip.Skipped {
		t.Fatalf("expected bot dream skipped, got %+v", resSkip)
	}
	if len(resSkip.ProjectResults) != 1 || !resSkip.ProjectResults[0].Skipped {
		t.Fatalf("expected exactly 1 skipped project dream result on skip path, got %+v", resSkip.ProjectResults)
	}
	if reqCount.Load() != 0 {
		t.Fatalf("expected 0 LLM calls on skip path, got %d", reqCount.Load())
	}

	// Success path: 4 messages -> bot dream runs once + project dream runs once (2 LLM calls total).
	for i := 1; i <= 4; i++ {
		insertTestDreamMessage(t, st, fmt.Sprintf("once-%d", i), "so-1", bot.ID, "user", fmt.Sprintf("msg %d", i), i)
	}
	resOk := h.runDreamForBot(context.Background(), bot, true, 4, false)
	if resOk.Skipped || resOk.Error != "" {
		t.Fatalf("expected bot dream success, got %+v", resOk)
	}
	if len(resOk.ProjectResults) != 1 || resOk.ProjectResults[0].Skipped || resOk.ProjectResults[0].Error != "" {
		t.Fatalf("expected exactly 1 succeeded project dream result on success path, got %+v", resOk.ProjectResults)
	}
	if reqCount.Load() != 2 {
		t.Fatalf("expected exactly 2 LLM calls (1 bot + 1 project), got %d", reqCount.Load())
	}
	if got := h.getProjectDreamCursor("proj-once"); got.RunCount != 1 {
		t.Fatalf("expected proj-once cursor RunCount=1, got %+v", got)
	}
}

func TestHubDreamInjectsGlobalUserAgentsRoutinesAndDedupesAgainstGlobal(t *testing.T) {
	capH := &memoryCaptureHarness{
		dreamOut: `{
			"summary": "dedup check and archive duplicate",
			"operations": [
				{"action":"ADD","scope":"bot","kind":"rule","title":"Oracle 东京登录限制","text":"日本东京 Oracle 账号仅限 Acer 专属指纹浏览器登录"},
				{"action":"ADD","scope":"bot","kind":"fact","title":"Amber Specific Endpoint","text":"Amber monitors copytrade metrics on port 9101."},
				{"action":"ADD","scope":"global","kind":"preference","title":"Absolute Timestamps","text":"Always display dates as YYYY-MM-DD HH:MM in Asia/Taipei.","explicit":true,"confidence":0.9}
			]
		}`,
	}
	h, _ := newMemoryTestHub(t, capH, []config.BotConfig{
		{
			ID:      "amber",
			Name:    "Amber",
			Harness: "memcap",
			Schedules: []config.ScheduleConfig{
				{ID: "watch", Name: "Copytrade Watch", Prompt: "Poll copytrade PnL every 15 minutes and alert on drawdown."},
			},
		},
	})
	tbMust(t, h.SetSharedUserMD("# User Prefs\nDefault language: Simplified Chinese.\nTimezone: Asia/Taipei.\n"))
	amberBot, _ := h.GetBot("amber")
	tbMust(t, os.WriteFile(filepath.Join(amberBot.Workspace, "AGENTS.md"), []byte("# Amber Role\nMonitor crypto copytrade positions read-only.\n"), 0o644))

	// Seed a global active memory that the bot dream must see and must NOT duplicate.
	_, err := h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{
			Scope: memory.ScopeGlobal,
			Kind:  memory.KindRule,
			Title: "Oracle 账号登录限制",
			Text:  "日本东京 Oracle 账号仅限 Acer 专属指纹浏览器登录",
		},
	})
	tbMust(t, err)

	res, err := h.RunMemoryDream(context.Background(), "amber", true)
	tbFailIf(t, err != nil || len(res) != 1 || res[0].Error != "" || res[0].Applied == nil, "unexpected dream result: %+v err=%v", res, err)
	tbFailIf(t, res[0].Applied.Added != 2 || res[0].Applied.Skipped != 1, "expected 2 added (1 bot + 1 global) and 1 global-duplicate skipped, got %+v", res[0].Applied)

	// Verify prompt injected USER.md, AGENTS.md, Routine definitions, and Global Active Memories.
	capH.mu.Lock()
	var dreamPrompt string
	for _, c := range capH.calls {
		if c.Ephemeral && strings.Contains(c.Prompt, "Dream memory consolidation engine") {
			dreamPrompt = c.Prompt
		}
	}
	capH.mu.Unlock()
	for _, want := range []string{
		"Default language: Simplified Chinese.",
		"Monitor crypto copytrade positions read-only.",
		"Copytrade Watch: Poll copytrade PnL every 15 minutes",
		"Existing Global Active Memories",
		"Oracle 账号登录限制",
		"STRICT CROSS-LAYER DEDUPLICATION",
	} {
		tbFailIf(t, !strings.Contains(dreamPrompt, want), "hub dream prompt missing %q:\n%s", want, dreamPrompt)
	}

	// Verify bot scope only has the genuinely new bot memory (duplicate was rejected).
	botList, err := h.MemorySearch(context.Background(), "", memory.SearchOpts{Scope: memory.ScopeBot, BotID: "amber", Status: memory.StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(botList.Items) != 1 || botList.Items[0].Title != "Amber Specific Endpoint", "expected only non-duplicate bot memory saved, got %+v", botList.Items)

	// Verify explicit global preference was promoted into ScopeGlobal.
	globalList, err := h.MemorySearch(context.Background(), "", memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusActive})
	tbMust(t, err)
	foundNewGlobal := false
	for _, it := range globalList.Items {
		if it.Title == "Absolute Timestamps" {
			foundNewGlobal = true
		}
	}
	tbFailIf(t, !foundNewGlobal, "expected explicit global preference distilled into ScopeGlobal, got %+v", globalList.Items)
}

func TestHubRunMemoryDreamAllIncludesGlobalConsolidationPassAndIsolatesPrivateBots(t *testing.T) {
	var mu sync.Mutex
	var dreamPrompts []string
	th := &taskTestHarness{
		kind: "memcap-global",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Ephemeral && strings.Contains(opts.Prompt, "Dream memory consolidation engine") {
				mu.Lock()
				dreamPrompts = append(dreamPrompts, opts.Prompt)
				mu.Unlock()
				if strings.Contains(opts.Prompt, "Target scope: global") {
					return &harness.TurnResult{
						BotID: opts.Bot.ID,
						Text: `{
							"summary": "consolidated cross-bot global preference",
							"operations": [
								{"action":"ADD","scope":"global","kind":"preference","title":"Concise Conclusion First","text":"Lead every report with the conclusion before details.","explicit":true,"confidence":0.9}
							]
						}`,
					}, nil
				}
				return &harness.TurnResult{
					BotID: opts.Bot.ID,
					Text:  `{"summary":"bot dream noop","operations":[{"action":"NOOP"}]}`,
				}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_glob_1", Text: "ok"}, nil
		},
	}

	tmp := t.TempDir()
	h, _ := newMemoryTestHub(t, &memoryCaptureHarness{}, []config.BotConfig{
		{ID: "alpha", Name: "Alpha", Harness: "memcap-global", Workspace: filepath.Join(tmp, "workspaces", "alpha")},
		{ID: "beta", Name: "Beta", Harness: "memcap-global", Workspace: filepath.Join(tmp, "workspaces", "beta")},
		{ID: "vault", Name: "Vault", Harness: "memcap-global", PrivateSessions: true, Workspace: filepath.Join(tmp, "workspaces", "vault")},
	})
	h.registry.Register(th)

	tbMust(t, h.SetSharedUserMD("# User\nShared preference baseline.\n"))
	// Seed active bot memories in public bots and private bot.
	_, err := h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeBot, BotID: "alpha", Kind: memory.KindPreference, Title: "Alpha Conclusion First", Text: "Lead reports with conclusion first."},
	})
	tbMust(t, err)
	_, err = h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeBot, BotID: "beta", Kind: memory.KindPreference, Title: "Beta Conclusion First", Text: "Always give conclusion first in summaries."},
	})
	tbMust(t, err)
	_, err = h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeBot, BotID: "vault", Kind: memory.KindFact, Title: "Private Vault Secret", Text: "TOP_SECRET_PRIVATE_BOT_FACT"},
	})
	tbMust(t, err)

	// Run system-wide dream (botID == "") with force=true -> 3 bot runs + 1 global consolidation run.
	results, err := h.RunMemoryDream(context.Background(), "", true)
	tbFailIf(t, err != nil || len(results) != 4, "expected 4 dream results (3 bots + 1 global), got len=%d err=%v results=%+v", len(results), err, results)

	globalRes := results[len(results)-1]
	tbFailIf(t, globalRes.Scope != memory.ScopeGlobal || globalRes.BotID != "" || globalRes.Skipped || globalRes.Error != "" || globalRes.Applied == nil || globalRes.Applied.Added != 1,
		"unexpected global consolidation result: %+v", globalRes)

	mu.Lock()
	var globalPrompt string
	for _, p := range dreamPrompts {
		if strings.Contains(p, "Target scope: global") {
			globalPrompt = p
		}
	}
	mu.Unlock()
	tbFailIf(t, globalPrompt == "", "expected a global dream prompt to be executed")
	tbFailIf(t, !strings.Contains(globalPrompt, "Alpha Conclusion First") || !strings.Contains(globalPrompt, "Beta Conclusion First"),
		"global dream prompt missing public cross-bot memories:\n%s", globalPrompt)
	tbFailIf(t, strings.Contains(globalPrompt, "TOP_SECRET_PRIVATE_BOT_FACT") || strings.Contains(globalPrompt, "Private Vault Secret"),
		"global dream prompt leaked private bot memory:\n%s", globalPrompt)

	globalItems, err := h.MemorySearch(context.Background(), "", memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(globalItems.Items) != 1 || globalItems.Items[0].Title != "Concise Conclusion First",
		"expected consolidated global memory saved in ScopeGlobal, got %+v", globalItems.Items)

	cur := h.memory.GetDreamCursor(memory.ScopeGlobal, "")
	tbFailIf(t, cur.RunCount != 1 || cur.LastRunAt == "", "expected global dream cursor updated, got %+v", cur)
}

func TestHubDreamArchivesDuplicateBotMemory(t *testing.T) {
	h, _ := newMemoryTestHub(t, &memoryCaptureHarness{}, []config.BotConfig{
		{ID: "ops", Name: "Ops", Harness: "memcap"},
	})
	_, err := h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeGlobal, Kind: memory.KindRule, Title: "No Main Direct Edit", Text: "Never edit main directly."},
	})
	tbMust(t, err)
	dupBot, err := h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeBot, BotID: "ops", Kind: memory.KindRule, Title: "Ops No Main Edit", Text: "Never edit main directly on ops."},
	})
	tbMust(t, err)

	capH := &memoryCaptureHarness{
		dreamOut: `{"summary":"archive duplicate bot memory","operations":[{"action":"ARCHIVE","id":"` + dupBot.Item.ID + `","reason":"duplicated by global memory"}]}`,
	}
	h.registry.Register(capH)

	res, err := h.RunMemoryDream(context.Background(), "ops", true)
	tbFailIf(t, err != nil || len(res) != 1 || res[0].Error != "" || res[0].Applied == nil || res[0].Applied.Archived != 1,
		"expected 1 archived duplicate bot memory, got %+v err=%v", res, err)

	activeBot, err := h.MemorySearch(context.Background(), "", memory.SearchOpts{Scope: memory.ScopeBot, BotID: "ops", Status: memory.StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(activeBot.Items) != 0, "expected archived duplicate removed from active bot memories, got %+v", activeBot.Items)

	archivedBot, err := h.MemorySearch(context.Background(), "", memory.SearchOpts{Scope: memory.ScopeBot, BotID: "ops", Status: memory.StatusArchived})
	tbMust(t, err)
	tbFailIf(t, len(archivedBot.Items) != 1 || archivedBot.Items[0].ID != dupBot.Item.ID, "expected duplicate in archived bot memories, got %+v", archivedBot.Items)
}

func TestApplyProjectDreamPlan_BlocksDismissedProjectMemory(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	ms, err := memory.NewStore(filepath.Join(tmp, "workspaces"), st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	defer ms.Close()

	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	const title = "Dismissed Project Rule"
	const text = "Always use legacy build flags in this repo."

	saved, err := ms.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindRule,
		Title:     title,
		Text:      text,
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("Save proj-a memory: %v", err)
	}
	if _, err := ms.Forget(ctx, saved.Item.ID, memory.ForgetOpts{
		Dismiss:    true,
		HardDelete: true,
		Reason:     "obsolete rule",
	}); err != nil {
		t.Fatalf("Forget proj-a memory: %v", err)
	}

	plan := &memory.DreamPlan{
		Summary: "re-add dismissed memory",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionAdd, Scope: memory.ScopeProject, Kind: memory.KindRule, Title: title, Text: text},
		},
	}

	resA, err := h.applyProjectDreamPlan(ctx, "proj-a", plan, "worker", []string{"sess-a"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-a: %v", err)
	}
	if resA.Blocked != 1 || resA.Added != 0 {
		t.Fatalf("expected proj-a ADD blocked (Blocked=1, Added=0), got %+v", resA)
	}
	var sawDismissedWarning bool
	for _, w := range resA.Warnings {
		if strings.Contains(w, "matches dismissed memory") {
			sawDismissedWarning = true
			break
		}
	}
	if !sawDismissedWarning {
		t.Fatalf("expected warning containing %q, got %v", "matches dismissed memory", resA.Warnings)
	}

	resB, err := h.applyProjectDreamPlan(ctx, "proj-b", plan, "worker", []string{"sess-b"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-b: %v", err)
	}
	if resB.Added != 1 || resB.Blocked != 0 {
		t.Fatalf("expected proj-b ADD allowed (Added=1, Blocked=0), got %+v", resB)
	}
}

func TestApplyProjectDreamPlan_BlocksDismissedProjectSupersede(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	ms, err := memory.NewStore(filepath.Join(tmp, "workspaces"), st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	defer ms.Close()

	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	const dismissedTitle = "Dismissed Project Rule"
	const dismissedText = "Always use legacy build flags in this repo."

	dismissedItem, err := ms.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindRule,
		Title:     dismissedTitle,
		Text:      dismissedText,
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("Save dismissed proj-a memory: %v", err)
	}
	if _, err := ms.Forget(ctx, dismissedItem.Item.ID, memory.ForgetOpts{
		Dismiss:    true,
		HardDelete: true,
		Reason:     "obsolete rule",
	}); err != nil {
		t.Fatalf("Forget proj-a memory: %v", err)
	}

	targetA, err := ms.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindRule,
		Title:     "Active Target A",
		Text:      "Current build convention for proj-a.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("Save targetA: %v", err)
	}
	targetB, err := ms.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-b",
		Kind:      memory.KindRule,
		Title:     "Active Target B",
		Text:      "Current build convention for proj-b.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("Save targetB: %v", err)
	}

	planA := &memory.DreamPlan{
		Summary: "supersede targetA with dismissed memory",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionSupersede, ID: targetA.Item.ID, Scope: memory.ScopeProject, Kind: memory.KindRule, Title: dismissedTitle, Text: dismissedText},
		},
	}
	resA, err := h.applyProjectDreamPlan(ctx, "proj-a", planA, "worker", []string{"sess-a"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-a: %v", err)
	}
	if resA.Blocked != 1 || resA.Superseded != 0 {
		t.Fatalf("expected proj-a SUPERSEDE blocked (Blocked=1, Superseded=0), got %+v", resA)
	}
	var sawWarning bool
	for _, w := range resA.Warnings {
		if strings.Contains(w, "replacement matches dismissed memory") {
			sawWarning = true
			break
		}
	}
	if !sawWarning {
		t.Fatalf("expected warning containing %q, got %v", "replacement matches dismissed memory", resA.Warnings)
	}
	gotA, err := ms.Get(ctx, memory.GetOpts{ID: targetA.Item.ID, Scope: memory.ScopeProject, ProjectID: "proj-a"})
	if err != nil || gotA == nil || gotA.Item == nil || gotA.Item.Status != memory.StatusActive {
		t.Fatalf("expected targetA to remain active, got err=%v item=%+v", err, gotA)
	}

	planB := &memory.DreamPlan{
		Summary: "supersede targetB with same title/text in proj-b",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionSupersede, ID: targetB.Item.ID, Scope: memory.ScopeProject, Kind: memory.KindRule, Title: dismissedTitle, Text: dismissedText},
		},
	}
	resB, err := h.applyProjectDreamPlan(ctx, "proj-b", planB, "worker", []string{"sess-b"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-b: %v", err)
	}
	if resB.Superseded != 1 || resB.Blocked != 0 {
		t.Fatalf("expected proj-b SUPERSEDE allowed (Superseded=1, Blocked=0), got %+v", resB)
	}
}

func TestCollectProjectDismissedHints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	ms, err := memory.NewStore(filepath.Join(tmp, "workspaces"), st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	defer ms.Close()

	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	ctx := context.Background()

	seedDismissed := func(req memory.SaveReq) {
		t.Helper()
		saved, err := ms.Save(ctx, req)
		if err != nil {
			t.Fatalf("Save (%s/%s/%s): %v", req.Scope, req.BotID, req.ProjectID, err)
		}
		if _, err := ms.Forget(ctx, saved.Item.ID, memory.ForgetOpts{
			Dismiss:    true,
			HardDelete: true,
			Reason:     "test dismiss",
		}); err != nil {
			t.Fatalf("Forget (%s): %v", saved.Item.ID, err)
		}
	}

	seedDismissed(memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindRule,
		Title:     "Proj A Dismissed",
		Text:      "Summary unique to proj-a",
		Status:    memory.StatusActive,
	})
	seedDismissed(memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-b",
		Kind:      memory.KindRule,
		Title:     "Proj B Dismissed",
		Text:      "Summary unique to proj-b",
		Status:    memory.StatusActive,
	})
	seedDismissed(memory.SaveReq{
		Scope:  memory.ScopeBot,
		BotID:  "proj-a",
		Kind:   memory.KindRule,
		Title:  "Bot Dismissed",
		Text:   "Summary unique to bot scope",
		Status: memory.StatusActive,
	})
	seedDismissed(memory.SaveReq{
		Scope:  memory.ScopeGlobal,
		Kind:   memory.KindRule,
		Title:  "Global Dismissed",
		Text:   "Summary unique to global scope",
		Status: memory.StatusActive,
	})

	hints := h.collectProjectDismissedHints("proj-a")
	if len(hints) != 1 || !strings.Contains(hints[0], "Proj A Dismissed") {
		t.Fatalf("expected only proj-a dismissed hint, got %v", hints)
	}
	if emptyHints := h.collectProjectDismissedHints(""); emptyHints != nil {
		t.Fatalf("expected nil for empty projectID, got %v", emptyHints)
	}
	if wsHints := h.collectProjectDismissedHints("   "); wsHints != nil {
		t.Fatalf("expected nil for whitespace projectID, got %v", wsHints)
	}
}
