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
	tbMust(t, err)
	if _, err = legacyDB.Exec(`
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
);`); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()
	db, err := openSQLite(dbPath)
	tbFailIf(t, err != nil, "openSQLite failed on legacy routine_runs table: %v", err)
	defer db.Close()
	rows, err := db.Query(`PRAGMA table_info(routine_runs)`)
	tbMust(t, err)
	hasSlotKey, hasHarness := false, false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		tbIf(name == "slot_key", func() { hasSlotKey = true })
		tbIf(name == "harness", func() { hasHarness = true })
	}
	_ = rows.Close()
	tbFailIf(t, !hasSlotKey, "expected slot_key column to be migrated onto legacy routine_runs table")
	tbFailIf(t, !hasHarness, "expected harness column to be migrated onto legacy routine_runs table")
	idxRows, err := db.Query(`PRAGMA index_list(routine_runs)`)
	tbMust(t, err)
	hasSlotKeyIdx := false
	for idxRows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := idxRows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			_ = idxRows.Close()
			t.Fatal(err)
		}
		tbIf(name == "idx_routine_runs_slot_key", func() { hasSlotKeyIdx = true })
	}
	_ = idxRows.Close()
	tbFailIf(t, !hasSlotKeyIdx, "expected idx_routine_runs_slot_key index to be created")
}
func TestPushDeviceStore(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	tbMustf(t, store.UpsertPushDevice(PushDevice{DeviceID: "dev-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "tok-push-1", LiveActivityStartToken: "tok-start-1", Enabled: true}), "UpsertPushDevice: %v")
	tbMustf(t, store.SetPushActivityToken("dev-1", "bot:alpha", "tok-act-1"), "SetPushActivityToken: %v")
	got, ok, err := store.GetPushDevice("dev-1")
	tbFailIf(t, err != nil || !ok, "GetPushDevice: ok=%v err=%v", ok, err)
	tbFailIf(t, got.PushToken != "tok-push-1" || got.LiveActivityStartToken != "tok-start-1" || got.ActivityTokens["bot:alpha"] != "tok-act-1", "unexpected device: %+v", got)
	tbMustf(t, store.UpsertPushDevice(PushDevice{DeviceID: "dev-1", Platform: "ios", Env: "sandbox", Enabled: true}), "UpsertPushDevice preserve: %v")
	got2, _, _ := store.GetPushDevice("dev-1")
	tbFailIf(t, got2.PushToken != "tok-push-1" || got2.ActivityTokens["bot:alpha"] != "tok-act-1", "expected preserved tokens, got %+v", got2)
	tbMustf(t, store.ClearInvalidPushToken("dev-1", "activity", "bot:alpha"), "ClearInvalidPushToken activity: %v")
	tbMustf(t, store.ClearInvalidPushToken("dev-1", "push", ""), "ClearInvalidPushToken push: %v")
	got3, _, _ := store.GetPushDevice("dev-1")
	tbFailIf(t, got3.PushToken != "" || got3.ActivityTokens["bot:alpha"] != "", "expected cleared tokens, got %+v", got3)
	list, err := store.ListPushDevices()
	tbFailIf(t, err != nil || len(list) != 1, "ListPushDevices: len=%d err=%v", len(list), err)
	tbMustf(t, store.DeletePushDevice("dev-1"), "DeletePushDevice: %v")
	if _, ok, err := store.GetPushDevice("dev-1"); err != nil || ok {
		t.Fatalf("expected deleted device, got ok=%v err=%v", ok, err)
	}
}
func TestOpenSQLiteCreatesMemoryTablesIdempotently(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	legacy, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	if _, err := legacy.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	_ = legacy.Close()
	store := tbVal(NewStore(dbPath))(t, "NewStore failed on legacy db: %v")
	defer store.Close()
	tbFailNowIf(t, store.DB() == nil, "expected Store.DB() to return non-nil *sql.DB")
	wantTables := []string{"memory_docs", "memory_chunks", "memory_fts_uni", "memory_fts_tri", "memory_embeddings", "memory_stats", "memory_dismissed"}
	for _, tbl := range wantTables {
		var name string
		tbMustf(t, store.DB().QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, tbl).Scan(&name), "expected table %s to exist: %v", tbl)
	}
	_ = store.Close()
	store2 := tbVal(NewStore(dbPath))(t, "second NewStore open failed: %v")
	defer store2.Close()
}
func TestOpenSQLiteMigratesLegacyBotTasksWorktreeColumns(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	if _, err = legacyDB.Exec(`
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
);`); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()
	db, err := openSQLite(dbPath)
	tbFailIf(t, err != nil, "openSQLite failed on legacy bot_tasks table: %v", err)
	defer db.Close()
	rows, err := db.Query(`PRAGMA table_info(bot_tasks)`)
	tbMust(t, err)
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
		tbFailIf(t, !cols[want], "expected migrated column %q on bot_tasks", want)
	}
	idxRows, err := db.Query(`PRAGMA index_list(bot_tasks)`)
	tbMust(t, err)
	hasWorktreeIdx := false
	for idxRows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := idxRows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			_ = idxRows.Close()
			t.Fatal(err)
		}
		tbIf(name == "idx_bot_tasks_worktree" && partial == 1, func() { hasWorktreeIdx = true })
	}
	_ = idxRows.Close()
	tbFailNowIf(t, !hasWorktreeIdx, "expected partial index idx_bot_tasks_worktree on bot_tasks")
}
func TestOpenSQLiteMigratesLegacyRipplesWorktreeColumns(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	if _, err = legacyDB.Exec(`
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
);`); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()
	st, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "NewStore failed on legacy ripples table: %v", err)
	defer st.Close()
	rows, err := st.DB().Query(`PRAGMA table_info(ripples)`)
	tbMust(t, err)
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
		tbFailIf(t, !cols[want], "expected migrated column %q on ripples", want)
	}
	created, err := st.CreateRipple(Ripple{BotID: "dev", Title: "Target Branch Ripple", Goal: "Integrate cleanly", Workdir: "/repo/sub", RepoRoot: "/repo", TargetBranch: "feat/ripple-int", TargetWorktreePath: "/state/worktrees/ripple-1", SetupCmd: "npm ci"})
	tbFailIf(t, err != nil, "CreateRipple: %v", err)
	got, ok, err := st.GetRipple(created.ID)
	tbFailIf(t, err != nil || !ok, "GetRipple: ok=%v err=%v", ok, err)
	tbFailIf(t, got.Workdir != "/repo/sub" || got.RepoRoot != "/repo" || got.TargetBranch != "feat/ripple-int" || got.TargetWorktreePath != "/state/worktrees/ripple-1" || got.SetupCmd != "npm ci", "unexpected round-trip ripple: %+v", got)
	got.TargetWorktreePath, got.SetupCmd = "", "make deps"
	tbMustf(t, st.UpdateRipple(got), "UpdateRipple: %v")
	got2, _, err := st.GetRipple(created.ID)
	tbMust(t, err)
	tbFailIf(t, got2.TargetWorktreePath != "" || got2.SetupCmd != "make deps" || got2.TargetBranch != "feat/ripple-int", "unexpected updated ripple: %+v", got2)
	withTarget, err := st.ListRipplesWithTargetWorktree()
	tbFailIf(t, err != nil || len(withTarget) != 1 || withTarget[0].ID != created.ID, "ListRipplesWithTargetWorktree: %+v err=%v", withTarget, err)
}
func TestStageMessageAndBotLatestStagePersistence(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(dbPath)
	tbMust(t, err)
	ref := StageRef{ID: "file:memory/notes.md", Kind: "file", Title: "notes.md", Subtitle: "memory/notes.md", Path: "memory/notes.md", CreatedAt: "2026-11-26T22:00:00Z"}
	tbMustf(t, store.UpsertBotLatestStage("assistant", ref), "UpsertBotLatestStage: %v")
	tbMustf(t, tbDrop1(store.AppendMessage(ChatMessage{BotID: "assistant", Role: "stage", From: "stage", Text: "notes.md", Stage: &ref})), "AppendMessage stage: %v")
	_ = store.Close()
	reopened, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "reopen store: %v", err)
	defer reopened.Close()
	gotLatest, ok := reopened.GetBotLatestStage("assistant")
	tbFailIf(t, !ok || gotLatest == nil || gotLatest.Kind != "file" || gotLatest.Path != "memory/notes.md" || gotLatest.Title != "notes.md", "unexpected reopened latestStage: ok=%v ref=%+v", ok, gotLatest)
	msgs, err := reopened.ListMessages("assistant", 20)
	tbFailIf(t, err != nil || len(msgs) != 1, "ListMessages: len=%d err=%v", len(msgs), err)
	tbFailIf(t, msgs[0].Role != "stage" || msgs[0].Stage == nil || msgs[0].Stage.ID != "file:memory/notes.md" || msgs[0].Stage.Subtitle != "memory/notes.md", "unexpected persisted stage message: %+v", msgs[0])
	tbMustf(t, reopened.DeleteBotLatestStage("assistant"), "DeleteBotLatestStage: %v")
	if _, ok := reopened.GetBotLatestStage("assistant"); ok {
		t.Fatalf("expected latestStage to be deleted")
	}
}
func TestLegacyMemoryDocsProjectColumnMigration(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "hub.db")
	rawDB, err := sql.Open("sqlite", dbFile)
	tbMust(t, err)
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
	tbMust(t, err)
	st := tbVal(NewStore(filepath.Join(dir, "sessions.json")))(t, "NewStore on legacy memory_docs db: %v")
	defer st.Close()
	var idxName string
	tbMustf(t, st.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_memory_docs_project'`).Scan(&idxName), "expected idx_memory_docs_project after migration: %v")
}

func TestLegacyCacheWindowObservationsMigration_SourceKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "hub.db")
	rawDB, err := sql.Open("sqlite", dbFile)
	tbMust(t, err)
	_, err = rawDB.Exec(`
		CREATE TABLE cache_window_observations (
			id                 INTEGER PRIMARY KEY AUTOINCREMENT,
			profile_key        TEXT NOT NULL,
			harness            TEXT NOT NULL,
			provider           TEXT NOT NULL DEFAULT '',
			model              TEXT NOT NULL DEFAULT '',
			source             TEXT NOT NULL DEFAULT 'passive',
			idle_sec           INTEGER NOT NULL,
			hit                INTEGER NOT NULL,
			context_tokens     INTEGER NOT NULL DEFAULT 0,
			cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
			cache_write_tokens INTEGER NOT NULL DEFAULT 0,
			created_at         TEXT NOT NULL
		);
		INSERT INTO cache_window_observations (
			profile_key, harness, provider, model, source, idle_sec, hit, context_tokens, cache_read_tokens, cache_write_tokens, created_at
		) VALUES
			('prof_1', 'claude', 'anthropic', 'sonnet', 'passive', 120, 1, 1000, 800, 200, '2026-12-20T00:00:00.000000000Z'),
			('prof_1', 'claude', 'anthropic', 'sonnet', 'passive', 600, 0, 1200, 0, 1200, '2026-12-20T00:10:00.000000000Z');
	`)
	_ = rawDB.Close()
	tbMust(t, err)

	st := tbVal(NewStore(filepath.Join(dir, "sessions.json")))(t, "NewStore on legacy cache_window_observations db: %v")
	defer st.Close()

	// Verify migrated columns exist.
	cols := map[string]bool{}
	rows := tbVal(st.db.Query(`PRAGMA table_info(cache_window_observations)`))(t)
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		tbMust(t, rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk))
		cols[name] = true
	}
	tbMust(t, rows.Err())
	for _, want := range []string{"bot_id", "session_id", "rotate_decision", "source_key"} {
		tbFailIf(t, !cols[want], "expected migrated column %q on cache_window_observations", want)
	}

	// Verify indexes exist and idx_cache_window_obs_source_key is unique.
	idxUnique := map[string]int{}
	idxRows := tbVal(st.db.Query(`PRAGMA index_list(cache_window_observations)`))(t)
	defer idxRows.Close()
	for idxRows.Next() {
		var seq, unique, partial int
		var name, origin string
		tbMust(t, idxRows.Scan(&seq, &name, &unique, &origin, &partial))
		idxUnique[name] = unique
	}
	tbMust(t, idxRows.Err())
	u, ok := idxUnique["idx_cache_window_obs_source_key"]
	tbFailIf(t, !ok, "expected idx_cache_window_obs_source_key after migration")
	tbFailIf(t, u != 1, "expected idx_cache_window_obs_source_key to be UNIQUE, got unique=%d", u)
	for _, wantIdx := range []string{"idx_cache_window_obs_source_bot_created", "idx_cache_window_obs_source_bot_created_cover"} {
		_, exists := idxUnique[wantIdx]
		tbFailIf(t, !exists, "expected index %q after migration", wantIdx)
	}

	// Verify historical rows survived intact.
	var count int
	tbMust(t, st.db.QueryRow(`SELECT COUNT(*) FROM cache_window_observations`).Scan(&count))
	tbFailIf(t, count != 2, "expected 2 historical rows, got %d", count)

	// Verify partial unique index enforces uniqueness on non-empty source_key.
	_, err = st.db.Exec(`INSERT INTO cache_window_observations (profile_key, harness, idle_sec, hit, source_key, created_at) VALUES ('p', 'claude', 10, 1, 'src_1', '2026-12-21T00:00:00.000000000Z')`)
	tbMust(t, err)
	_, err = st.db.Exec(`INSERT INTO cache_window_observations (profile_key, harness, idle_sec, hit, source_key, created_at) VALUES ('p', 'claude', 20, 1, 'src_1', '2026-12-21T00:01:00.000000000Z')`)
	tbFailIf(t, err == nil, "expected duplicate non-empty source_key insert to fail UNIQUE constraint")
}

func TestChatCardMessagePersistenceUpdateAndSync(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(dbPath)
	tbMust(t, err)
	card := ChatCard{ID: "crd_test_1", Kind: "config", Badge: "Desktop", Title: "Configure Desktop Worker Model", Description: "Select a lightweight model for browser automation.", SelectedOption: "opt_fast", Status: ChatCardStatusPending, WakeOnResolve: true, ContinuePrompt: "Retry desktop_task", Fields: []ChatCardField{{Label: "Harness", Value: "agy", Mono: true}}, Options: []ChatCardOption{{ID: "opt_fast", Label: "Gemini 4 Hydrogen (Medium)", Badge: "Recommended", Payload: map[string]any{"model": "gemini-4-hydrogen-medium"}}}, Actions: []ChatCardAction{{ID: "dismiss", Label: "Cancel", Style: "secondary", Kind: "dismiss"}, {ID: "confirm", Label: "Confirm", Style: "primary", Kind: "set_desktop_worker"}}}
	saved, err := store.AppendMessage(ChatMessage{ID: "crd_test_1", BotID: "slate", Role: "card", From: "card", Text: card.Title, Card: &card})
	tbFailIf(t, err != nil, "AppendMessage card: %v", err)
	tbFailIf(t, saved.Card == nil || saved.Card.ID != "crd_test_1", "unexpected saved card: %+v", saved.Card)
	got, ok, err := store.GetMessageByUID("crd_test_1")
	tbFailIf(t, err != nil || !ok || got.Card == nil || len(got.Card.Options) != 1 || got.Card.Options[0].ID != "opt_fast", "GetMessageByUID: ok=%v err=%v msg=%+v", ok, err, got)
	card.Status, card.ResolvedActionID, card.ResolvedLabel, card.ResultSummary, card.ResolvedAt = ChatCardStatusConfirmed, "confirm", "Confirm", "gemini-4-hydrogen-medium", "2026-12-13T09:00:00Z"
	updated, ok, err := store.UpdateMessageCard("crd_test_1", card)
	tbFailIf(t, err != nil || !ok || updated.Card == nil || updated.Card.Status != ChatCardStatusConfirmed, "UpdateMessageCard: ok=%v err=%v updated=%+v", ok, err, updated)
	exported, _, err := store.ExportMessagesSinceExcludingOrigin(0, 50, "")
	tbFailIf(t, err != nil || len(exported) != 1 || exported[0].CardJSON == "", "ExportMessagesSinceExcludingOrigin: len=%d err=%v exported=%+v", len(exported), err, exported)
	_ = store.Close()
	reopened, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "reopen store: %v", err)
	defer reopened.Close()
	msgs, err := reopened.ListMessages("slate", 20)
	tbFailIf(t, err != nil || len(msgs) != 1 || msgs[0].Card == nil || msgs[0].Card.Status != ChatCardStatusConfirmed || msgs[0].Card.ResultSummary != "gemini-4-hydrogen-medium", "ListMessages after reopen: err=%v msgs=%+v", err, msgs)
	targetStore, err := NewStore(filepath.Join(t.TempDir(), "target.json"))
	tbMust(t, err)
	defer targetStore.Close()
	ins, err := targetStore.ImportMessages(exported)
	tbFailIf(t, err != nil || ins != 1, "ImportMessages: ins=%d err=%v", ins, err)
	importedMsg, ok, err := targetStore.GetMessageByUID("crd_test_1")
	tbFailIf(t, err != nil || !ok || importedMsg.Card == nil || importedMsg.Card.ResultSummary != "gemini-4-hydrogen-medium", "GetMessageByUID on targetStore: ok=%v err=%v msg=%+v", ok, err, importedMsg)
}
func TestBackfillHistoricalUserMessageBotReadAt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sessions.json")
	store, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "NewStore: %v", err)
	sess, err := store.EnsureActiveSession("alpha", "agy", "gemini-4-neon")
	tbFailIf(t, err != nil, "EnsureActiveSession: %v", err)
	u1, err := store.AppendMessage(ChatMessage{ID: "msg_hist_u1", BotID: "alpha", SessionID: sess.ID, Turn: 1, Role: "user", From: "web", Text: "answered question", CreatedAt: "2026-12-14T10:00:00.000000000Z"})
	tbFailIf(t, err != nil, "AppendMessage u1: %v", err)
	tbMustf(t, tbDrop1(store.AppendMessage(ChatMessage{ID: "msg_hist_a1", BotID: "alpha", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "bot:alpha", Text: "reply 1", CreatedAt: "2026-12-14T10:00:05.000000000Z"})), "AppendMessage a1: %v")
	u2, err := store.AppendMessage(ChatMessage{ID: "msg_hist_u2", BotID: "alpha", SessionID: sess.ID, Turn: 2, Role: "user", From: "web", Text: "unanswered question", CreatedAt: "2026-12-14T10:01:00.000000000Z"})
	tbFailIf(t, err != nil, "AppendMessage u2: %v", err)
	tk, err := store.CreateBotTask(BotTask{ID: "tsk_hist_read_1", BotID: "alpha", Kind: TaskKindWorker, Title: "hist task", Prompt: "do it", Status: TaskStatusCompleted})
	tbFailIf(t, err != nil, "CreateBotTask: %v", err)
	evU1, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "user", "text": "follow up 1"})
	tbFailIf(t, err != nil, "AppendBotTaskEvent u1: %v", err)
	tbMustf(t, tbDrop1(store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "assistant", "text": "done 1"})), "AppendBotTaskEvent a1: %v")
	evU2, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventMessage, map[string]any{"role": "user", "text": "unanswered follow up"})
	tbFailIf(t, err != nil, "AppendBotTaskEvent u2: %v", err)
	_ = store.Close()
	reopened, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "re-Open: %v", err)
	defer reopened.Close()
	gotU1, ok, err := reopened.GetMessageByUID(u1.ID)
	tbFailIf(t, err != nil || !ok || gotU1.BotReadAt != "2026-12-14T10:00:05.000000000Z", "expected u1 backfilled botReadAt=2026-12-14T10:00:05.000000000Z, got ok=%v err=%v msg=%+v", ok, err, gotU1)
	gotU2, ok, err := reopened.GetMessageByUID(u2.ID)
	tbFailIf(t, err != nil || !ok || gotU2.BotReadAt != "", "expected u2 to remain unread, got ok=%v err=%v msg=%+v", ok, err, gotU2)
	evs := tbVal(reopened.ListBotTaskEvents(tk.ID, 0, 20))(t, "ListBotTaskEvents: %v")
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
