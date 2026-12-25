package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	projRes := h.runProjectDreamPass(ctx, privBot, "proj-a", false, 1, true, 10, "s1", []string{"s1"}, nil, nil, "")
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
	resSkip := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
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
	resFail := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
	if resFail.Error == "" {
		t.Fatalf("expected error on simulated LLM failure, got %+v", resFail)
	}
	if raw := strings.TrimSpace(st.GetMeta(projectDreamCursorKey("proj-gate"))); raw != "" {
		t.Fatalf("expected cursor unchanged after failure, got %q", raw)
	}

	// 3. 4 messages with success must run and record BotMessageRowIDs[botA.ID] == maxRowA.
	shouldFail.Store(false)
	resRun := h.runProjectDreamPass(ctx, botA, "proj-gate", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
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
	resC := h.runProjectDreamPass(ctx, botC, "proj-shared", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
	if resC.Skipped || resC.Error != "" {
		t.Fatalf("expected botC project dream pass to run, got %+v", resC)
	}
	// botB must NOT be starved by botC's LastMessageRowID.
	resB := h.runProjectDreamPass(ctx, botB, "proj-shared", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
	if resB.Skipped || resB.Error != "" {
		t.Fatalf("expected botB NOT starved by botC cursor, got %+v", resB)
	}
	gotShared := h.getProjectDreamCursor("proj-shared")
	if gotShared.BotMessageRowIDs[botC.ID] != maxRowC || gotShared.BotMessageRowIDs[botB.ID] != maxRowB || gotShared.LastMessageRowID != maxRowC {
		t.Fatalf("unexpected proj-shared cursor: %+v (want botC=%d botB=%d last=%d)", gotShared, maxRowC, maxRowB, maxRowC)
	}
	// Re-running botB immediately must now skip because its per-bot cursor is caught up.
	resB2 := h.runProjectDreamPass(ctx, botB, "proj-shared", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
	if !resB2.Skipped {
		t.Fatalf("expected botB second pass skipped after cursor advanced, got %+v", resB2)
	}

	// 5. PrivateSessions isolation: >= 4 messages still produces 0 project dream runs and no project cursor.
	for i := 1; i <= 5; i++ {
		insertTestDreamMessage(t, st, fmt.Sprintf("p-%d", i), "sp-1", privBot.ID, "user", fmt.Sprintf("private msg %d", i), i)
	}
	callsBeforePriv := llmCalls.Load()
	resPriv := h.runProjectDreamPass(ctx, privBot, "proj-priv", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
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
	resLegacy := h.runProjectDreamPass(ctx, botA, "proj-legacy", true, defaultMinNew, false, 0, "", nil, nil, nil, "")
	if !resLegacy.Skipped {
		t.Fatalf("expected legacy cursor to skip already-processed rows, got %+v", resLegacy)
	}
}
