package state

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestOpenSQLiteMigratesLegacyRoutineRunsSlotKey(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.Exec(`
CREATE TABLE routine_runs (
  id            TEXT PRIMARY KEY,
  bot_id        TEXT NOT NULL,
  routine_id    TEXT NOT NULL,
  routine_name  TEXT NOT NULL,
  trigger       TEXT NOT NULL DEFAULT 'schedule',
  status        TEXT NOT NULL DEFAULT 'ok',
  delivery      TEXT NOT NULL DEFAULT 'receipt',
  model         TEXT NOT NULL DEFAULT '',
  output        TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT '',
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  cost_usd      REAL NOT NULL DEFAULT 0,
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  started_at    TEXT NOT NULL,
  finished_at   TEXT NOT NULL,
  injected_at   TEXT NOT NULL DEFAULT ''
);`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()

	db, err := openSQLite(dbPath)
	if err != nil {
		t.Fatalf("openSQLite failed on legacy routine_runs table: %v", err)
	}
	defer db.Close()

	rows, err := db.Query(`PRAGMA table_info(routine_runs)`)
	if err != nil {
		t.Fatal(err)
	}
	hasSlotKey := false
	hasHarness := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		if name == "slot_key" {
			hasSlotKey = true
		}
		if name == "harness" {
			hasHarness = true
		}
	}
	_ = rows.Close()
	if !hasSlotKey {
		t.Fatalf("expected slot_key column to be migrated onto legacy routine_runs table")
	}
	if !hasHarness {
		t.Fatalf("expected harness column to be migrated onto legacy routine_runs table")
	}

	idxRows, err := db.Query(`PRAGMA index_list(routine_runs)`)
	if err != nil {
		t.Fatal(err)
	}
	hasSlotKeyIdx := false
	for idxRows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := idxRows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			_ = idxRows.Close()
			t.Fatal(err)
		}
		if name == "idx_routine_runs_slot_key" {
			hasSlotKeyIdx = true
		}
	}
	_ = idxRows.Close()
	if !hasSlotKeyIdx {
		t.Fatalf("expected idx_routine_runs_slot_key index to be created")
	}
}

func TestPushDeviceStore(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(PushDevice{
		DeviceID:               "dev-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "tok-push-1",
		LiveActivityStartToken: "tok-start-1",
		Enabled:                true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	if err := store.SetPushActivityToken("dev-1", "bot:alpha", "tok-act-1"); err != nil {
		t.Fatalf("SetPushActivityToken: %v", err)
	}

	got, ok, err := store.GetPushDevice("dev-1")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice: ok=%v err=%v", ok, err)
	}
	if got.PushToken != "tok-push-1" || got.LiveActivityStartToken != "tok-start-1" || got.ActivityTokens["bot:alpha"] != "tok-act-1" {
		t.Fatalf("unexpected device: %+v", got)
	}

	if err := store.UpsertPushDevice(PushDevice{
		DeviceID: "dev-1",
		Platform: "ios",
		Env:      "sandbox",
		Enabled:  true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice preserve: %v", err)
	}
	got2, _, _ := store.GetPushDevice("dev-1")
	if got2.PushToken != "tok-push-1" || got2.ActivityTokens["bot:alpha"] != "tok-act-1" {
		t.Fatalf("expected preserved tokens, got %+v", got2)
	}

	if err := store.ClearInvalidPushToken("dev-1", "activity", "bot:alpha"); err != nil {
		t.Fatalf("ClearInvalidPushToken activity: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-1", "push", ""); err != nil {
		t.Fatalf("ClearInvalidPushToken push: %v", err)
	}
	got3, _, _ := store.GetPushDevice("dev-1")
	if got3.PushToken != "" || got3.ActivityTokens["bot:alpha"] != "" {
		t.Fatalf("expected cleared tokens, got %+v", got3)
	}

	list, err := store.ListPushDevices()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListPushDevices: len=%d err=%v", len(list), err)
	}

	if err := store.DeletePushDevice("dev-1"); err != nil {
		t.Fatalf("DeletePushDevice: %v", err)
	}
	if _, ok, err := store.GetPushDevice("dev-1"); err != nil || ok {
		t.Fatalf("expected deleted device, got ok=%v err=%v", ok, err)
	}
}

func TestOpenSQLiteCreatesMemoryTablesIdempotently(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	legacy, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	_ = legacy.Close()

	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore failed on legacy db: %v", err)
	}
	defer store.Close()

	if store.DB() == nil {
		t.Fatal("expected Store.DB() to return non-nil *sql.DB")
	}

	wantTables := []string{
		"memory_docs",
		"memory_chunks",
		"memory_fts_uni",
		"memory_fts_tri",
		"memory_embeddings",
		"memory_stats",
		"memory_dismissed",
	}
	for _, tbl := range wantTables {
		var name string
		if err := store.DB().QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, tbl).Scan(&name); err != nil {
			t.Fatalf("expected table %s to exist: %v", tbl, err)
		}
	}

	_ = store.Close()
	store2, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("second NewStore open failed: %v", err)
	}
	defer store2.Close()
}

func TestOpenSQLiteMigratesLegacyBotTasksWorktreeColumns(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.Exec(`
CREATE TABLE bot_tasks (
  id                 TEXT PRIMARY KEY,
  bot_id             TEXT NOT NULL,
  kind               TEXT NOT NULL DEFAULT 'worker',
  title              TEXT NOT NULL DEFAULT '',
  prompt             TEXT NOT NULL DEFAULT '',
  status             TEXT NOT NULL DEFAULT 'queued',
  device_id          TEXT NOT NULL DEFAULT 'local',
  harness            TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  permission_mode    TEXT NOT NULL DEFAULT '',
  workdir            TEXT NOT NULL DEFAULT '',
  delivery           TEXT NOT NULL DEFAULT 'receipt',
  depends_on_json    TEXT NOT NULL DEFAULT '[]',
  parent_task_id     TEXT NOT NULL DEFAULT '',
  routine_id         TEXT NOT NULL DEFAULT '',
  routine_name       TEXT NOT NULL DEFAULT '',
  trigger            TEXT NOT NULL DEFAULT '',
  slot_key           TEXT NOT NULL DEFAULT '',
  runtime_session_id TEXT NOT NULL DEFAULT '',
  output             TEXT NOT NULL DEFAULT '',
  error              TEXT NOT NULL DEFAULT '',
  tools_json         TEXT NOT NULL DEFAULT '[]',
  duration_ms        INTEGER NOT NULL DEFAULT 0,
  cost_usd           REAL NOT NULL DEFAULT 0,
  input_tokens       INTEGER NOT NULL DEFAULT 0,
  output_tokens      INTEGER NOT NULL DEFAULT 0,
  created_at         TEXT NOT NULL,
  started_at         TEXT NOT NULL DEFAULT '',
  finished_at        TEXT NOT NULL DEFAULT '',
  injected_at        TEXT NOT NULL DEFAULT ''
);`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()

	db, err := openSQLite(dbPath)
	if err != nil {
		t.Fatalf("openSQLite failed on legacy bot_tasks table: %v", err)
	}
	defer db.Close()

	rows, err := db.Query(`PRAGMA table_info(bot_tasks)`)
	if err != nil {
		t.Fatal(err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		cols[name] = true
	}
	_ = rows.Close()
	for _, want := range []string{"workspace_id", "isolation", "worktree_branch", "worktree_path", "checkpoint_ref"} {
		if !cols[want] {
			t.Fatalf("expected migrated column %q on bot_tasks", want)
		}
	}

	idxRows, err := db.Query(`PRAGMA index_list(bot_tasks)`)
	if err != nil {
		t.Fatal(err)
	}
	hasWorktreeIdx := false
	for idxRows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := idxRows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			_ = idxRows.Close()
			t.Fatal(err)
		}
		if name == "idx_bot_tasks_worktree" && partial == 1 {
			hasWorktreeIdx = true
		}
	}
	_ = idxRows.Close()
	if !hasWorktreeIdx {
		t.Fatal("expected partial index idx_bot_tasks_worktree on bot_tasks")
	}
}

func TestOpenSQLiteMigratesLegacyRipplesWorktreeColumns(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.Exec(`
CREATE TABLE ripples (
  id                   TEXT PRIMARY KEY,
  bot_id               TEXT NOT NULL,
  title                TEXT NOT NULL DEFAULT '',
  goal                 TEXT NOT NULL DEFAULT '',
  status               TEXT NOT NULL DEFAULT 'active',
  coordinator_read_seq INTEGER NOT NULL DEFAULT 0,
  max_turns            INTEGER NOT NULL DEFAULT 80,
  total_turns          INTEGER NOT NULL DEFAULT 0,
  total_cost_usd       REAL NOT NULL DEFAULT 0,
  stall_timeout_sec    INTEGER NOT NULL DEFAULT 60,
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL,
  finished_at          TEXT NOT NULL DEFAULT ''
);`)
	if err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore failed on legacy ripples table: %v", err)
	}
	defer st.Close()

	rows, err := st.DB().Query(`PRAGMA table_info(ripples)`)
	if err != nil {
		t.Fatal(err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		cols[name] = true
	}
	_ = rows.Close()
	for _, want := range []string{"workdir", "repo_root", "target_branch", "target_worktree_path", "setup_cmd"} {
		if !cols[want] {
			t.Fatalf("expected migrated column %q on ripples", want)
		}
	}

	created, err := st.CreateRipple(Ripple{
		BotID:              "dev",
		Title:              "Target Branch Ripple",
		Goal:               "Integrate cleanly",
		Workdir:            "/repo/sub",
		RepoRoot:           "/repo",
		TargetBranch:       "feat/ripple-int",
		TargetWorktreePath: "/state/worktrees/ripple-1",
		SetupCmd:           "npm ci",
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	got, ok, err := st.GetRipple(created.ID)
	if err != nil || !ok {
		t.Fatalf("GetRipple: ok=%v err=%v", ok, err)
	}
	if got.Workdir != "/repo/sub" || got.RepoRoot != "/repo" || got.TargetBranch != "feat/ripple-int" ||
		got.TargetWorktreePath != "/state/worktrees/ripple-1" || got.SetupCmd != "npm ci" {
		t.Fatalf("unexpected round-trip ripple: %+v", got)
	}

	got.TargetWorktreePath = ""
	got.SetupCmd = "make deps"
	if err := st.UpdateRipple(got); err != nil {
		t.Fatalf("UpdateRipple: %v", err)
	}
	got2, _, err := st.GetRipple(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.TargetWorktreePath != "" || got2.SetupCmd != "make deps" || got2.TargetBranch != "feat/ripple-int" {
		t.Fatalf("unexpected updated ripple: %+v", got2)
	}

	withTarget, err := st.ListRipplesWithTargetWorktree()
	if err != nil || len(withTarget) != 1 || withTarget[0].ID != created.ID {
		t.Fatalf("ListRipplesWithTargetWorktree: %+v err=%v", withTarget, err)
	}
}

func TestStageMessageAndBotLatestStagePersistence(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	ref := StageRef{
		ID:        "file:memory/notes.md",
		Kind:      "file",
		Title:     "notes.md",
		Subtitle:  "memory/notes.md",
		Path:      "memory/notes.md",
		CreatedAt: "2026-11-26T22:00:00Z",
	}
	if err := store.UpsertBotLatestStage("assistant", ref); err != nil {
		t.Fatalf("UpsertBotLatestStage: %v", err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		BotID: "assistant",
		Role:  "stage",
		From:  "stage",
		Text:  "notes.md",
		Stage: &ref,
	}); err != nil {
		t.Fatalf("AppendMessage stage: %v", err)
	}
	_ = store.Close()

	reopened, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	gotLatest, ok := reopened.GetBotLatestStage("assistant")
	if !ok || gotLatest == nil || gotLatest.Kind != "file" || gotLatest.Path != "memory/notes.md" || gotLatest.Title != "notes.md" {
		t.Fatalf("unexpected reopened latestStage: ok=%v ref=%+v", ok, gotLatest)
	}

	msgs, err := reopened.ListMessages("assistant", 20)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages: len=%d err=%v", len(msgs), err)
	}
	if msgs[0].Role != "stage" || msgs[0].Stage == nil || msgs[0].Stage.ID != "file:memory/notes.md" || msgs[0].Stage.Subtitle != "memory/notes.md" {
		t.Fatalf("unexpected persisted stage message: %+v", msgs[0])
	}

	if err := reopened.DeleteBotLatestStage("assistant"); err != nil {
		t.Fatalf("DeleteBotLatestStage: %v", err)
	}
	if _, ok := reopened.GetBotLatestStage("assistant"); ok {
		t.Fatalf("expected latestStage to be deleted")
	}
}

func TestLegacyMemoryDocsProjectColumnMigration(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "hub.db")
	rawDB, err := sql.Open("sqlite", dbFile)
	if err != nil {
		t.Fatal(err)
	}
	// Pre-project_id memory_docs schema (as shipped before project memory scope).
	_, err = rawDB.Exec(`
		CREATE TABLE memory_docs (
			doc_id TEXT PRIMARY KEY,
			path TEXT NOT NULL UNIQUE,
			scope TEXT NOT NULL DEFAULT 'global',
			bot_id TEXT NOT NULL DEFAULT '',
			doc_type TEXT NOT NULL DEFAULT 'item',
			kind TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			why TEXT NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'active',
			pin INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT ''
		);
	`)
	_ = rawDB.Close()
	if err != nil {
		t.Fatal(err)
	}

	st, err := NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore on legacy memory_docs db: %v", err)
	}
	defer st.Close()

	var idxName string
	if err := st.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_memory_docs_project'`).Scan(&idxName); err != nil {
		t.Fatalf("expected idx_memory_docs_project after migration: %v", err)
	}
}

func TestChatCardMessagePersistenceUpdateAndSync(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	card := ChatCard{
		ID:             "crd_test_1",
		Kind:           "config",
		Badge:          "Desktop",
		Title:          "Configure Desktop Worker Model",
		Description:    "Select a lightweight model for browser automation.",
		SelectedOption: "opt_fast",
		Status:         ChatCardStatusPending,
		WakeOnResolve:  true,
		ContinuePrompt: "Retry desktop_task",
		Fields: []ChatCardField{
			{Label: "Harness", Value: "agy", Mono: true},
		},
		Options: []ChatCardOption{
			{ID: "opt_fast", Label: "Gemini 4 Hydrogen (Medium)", Badge: "Recommended", Payload: map[string]any{"model": "gemini-4-hydrogen-medium"}},
		},
		Actions: []ChatCardAction{
			{ID: "dismiss", Label: "Cancel", Style: "secondary", Kind: "dismiss"},
			{ID: "confirm", Label: "Confirm", Style: "primary", Kind: "set_desktop_worker"},
		},
	}

	saved, err := store.AppendMessage(ChatMessage{
		ID:    "crd_test_1",
		BotID: "slate",
		Role:  "card",
		From:  "card",
		Text:  card.Title,
		Card:  &card,
	})
	if err != nil {
		t.Fatalf("AppendMessage card: %v", err)
	}
	if saved.Card == nil || saved.Card.ID != "crd_test_1" {
		t.Fatalf("unexpected saved card: %+v", saved.Card)
	}

	got, ok, err := store.GetMessageByUID("crd_test_1")
	if err != nil || !ok || got.Card == nil || len(got.Card.Options) != 1 || got.Card.Options[0].ID != "opt_fast" {
		t.Fatalf("GetMessageByUID: ok=%v err=%v msg=%+v", ok, err, got)
	}

	card.Status = ChatCardStatusConfirmed
	card.ResolvedActionID = "confirm"
	card.ResolvedLabel = "Confirm"
	card.ResultSummary = "gemini-4-hydrogen-medium"
	card.ResolvedAt = "2026-12-13T09:00:00Z"

	updated, ok, err := store.UpdateMessageCard("crd_test_1", card)
	if err != nil || !ok || updated.Card == nil || updated.Card.Status != ChatCardStatusConfirmed {
		t.Fatalf("UpdateMessageCard: ok=%v err=%v updated=%+v", ok, err, updated)
	}

	exported, _, err := store.ExportMessagesSinceExcludingOrigin(0, 50, "")
	if err != nil || len(exported) != 1 || exported[0].CardJSON == "" {
		t.Fatalf("ExportMessagesSinceExcludingOrigin: len=%d err=%v exported=%+v", len(exported), err, exported)
	}
	_ = store.Close()

	reopened, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()

	msgs, err := reopened.ListMessages("slate", 20)
	if err != nil || len(msgs) != 1 || msgs[0].Card == nil || msgs[0].Card.Status != ChatCardStatusConfirmed || msgs[0].Card.ResultSummary != "gemini-4-hydrogen-medium" {
		t.Fatalf("ListMessages after reopen: err=%v msgs=%+v", err, msgs)
	}

	targetStore, err := NewStore(filepath.Join(t.TempDir(), "target.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer targetStore.Close()

	ins, err := targetStore.ImportMessages(exported)
	if err != nil || ins != 1 {
		t.Fatalf("ImportMessages: ins=%d err=%v", ins, err)
	}
	importedMsg, ok, err := targetStore.GetMessageByUID("crd_test_1")
	if err != nil || !ok || importedMsg.Card == nil || importedMsg.Card.ResultSummary != "gemini-4-hydrogen-medium" {
		t.Fatalf("GetMessageByUID on targetStore: ok=%v err=%v msg=%+v", ok, err, importedMsg)
	}
}

func TestBackfillHistoricalUserMessageBotReadAt(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sessions.json")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sess, err := store.EnsureActiveSession("alpha", "agy", "gemini-4-neon")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	u1, err := store.AppendMessage(ChatMessage{
		ID:        "msg_hist_u1",
		BotID:     "alpha",
		SessionID: sess.ID,
		Turn:      1,
		Role:      "user",
		From:      "web",
		Text:      "answered question",
		CreatedAt: "2026-12-14T10:00:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage u1: %v", err)
	}
	if _, err := store.AppendMessage(ChatMessage{
		ID:        "msg_hist_a1",
		BotID:     "alpha",
		SessionID: sess.ID,
		Turn:      1,
		Role:      "assistant",
		From:      "bot:alpha",
		Text:      "reply 1",
		CreatedAt: "2026-12-14T10:00:05.000000000Z",
	}); err != nil {
		t.Fatalf("AppendMessage a1: %v", err)
	}
	u2, err := store.AppendMessage(ChatMessage{
		ID:        "msg_hist_u2",
		BotID:     "alpha",
		SessionID: sess.ID,
		Turn:      2,
		Role:      "user",
		From:      "web",
		Text:      "unanswered question",
		CreatedAt: "2026-12-14T10:01:00.000000000Z",
	})
	if err != nil {
		t.Fatalf("AppendMessage u2: %v", err)
	}
	tk, err := store.CreateBotTask(BotTask{
		ID:     "tsk_hist_read_1",
		BotID:  "alpha",
		Kind:   TaskKindWorker,
		Title:  "hist task",
		Prompt: "do it",
		Status: TaskStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	evU1, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "user", "text": "follow up 1"})
	if err != nil {
		t.Fatalf("AppendBotTaskEvent u1: %v", err)
	}
	if _, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "assistant", "text": "done 1"}); err != nil {
		t.Fatalf("AppendBotTaskEvent a1: %v", err)
	}
	evU2, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "user", "text": "unanswered follow up"})
	if err != nil {
		t.Fatalf("AppendBotTaskEvent u2: %v", err)
	}
	_ = store.Close()

	reopened, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	defer reopened.Close()

	gotU1, ok, err := reopened.GetMessageByUID(u1.ID)
	if err != nil || !ok || gotU1.BotReadAt != "2026-12-14T10:00:05.000000000Z" {
		t.Fatalf("expected u1 backfilled botReadAt=2026-12-14T10:00:05.000000000Z, got ok=%v err=%v msg=%+v", ok, err, gotU1)
	}
	gotU2, ok, err := reopened.GetMessageByUID(u2.ID)
	if err != nil || !ok || gotU2.BotReadAt != "" {
		t.Fatalf("expected u2 to remain unread, got ok=%v err=%v msg=%+v", ok, err, gotU2)
	}

	evs, err := reopened.ListBotTaskEvents(tk.ID, 0, 20)
	if err != nil {
		t.Fatalf("ListBotTaskEvents: %v", err)
	}
	bySeq := make(map[int64]map[string]any, len(evs))
	for _, ev := range evs {
		raw, _ := json.Marshal(ev.Payload)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		bySeq[ev.Seq] = m
	}
	if v, _ := bySeq[evU1.Seq]["botReadAt"].(string); v == "" {
		t.Fatalf("expected task user event %d backfilled botReadAt, got %+v", evU1.Seq, bySeq[evU1.Seq])
	}
	if v, _ := bySeq[evU2.Seq]["botReadAt"].(string); v != "" {
		t.Fatalf("expected unanswered task user event %d unread, got %+v", evU2.Seq, bySeq[evU2.Seq])
	}
}
