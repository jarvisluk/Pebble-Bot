package state

import (
	"bot-hub/internal/cachewindow"
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	reCreateIndexName   = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+([A-Za-z0-9_]+)`)
	reCreateTriggerName = regexp.MustCompile(`(?i)CREATE\s+TRIGGER\s+IF\s+NOT\s+EXISTS\s+([A-Za-z0-9_]+)`)
	reAnyCreateIndex    = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\b`)
	reAnyCreateTrigger  = regexp.MustCompile(`(?i)CREATE\s+TRIGGER\b`)
)

func collectExpectedIndexNames() []string {
	seen := make(map[string]bool)
	var names []string
	addFrom := func(s string) {
		for _, m := range reCreateIndexName.FindAllStringSubmatch(s, -1) {
			if len(m) >= 2 && !seen[m[1]] {
				seen[m[1]] = true
				names = append(names, m[1])
			}
		}
	}
	addFrom(schemaIndexesSQL)
	for _, m := range schemaMigrations {
		for _, idx := range m.indexes {
			addFrom(idx)
		}
	}
	addFrom(compactionBlocksIndexesSQL)
	return names
}

func collectExpectedTriggerNames() []string {
	seen := make(map[string]bool)
	var names []string
	addFrom := func(s string) {
		for _, m := range reCreateTriggerName.FindAllStringSubmatch(s, -1) {
			if len(m) >= 2 && !seen[m[1]] {
				seen[m[1]] = true
				names = append(names, m[1])
			}
		}
	}
	addFrom(schemaTriggersSQL)
	addFrom(compactionBlocksIndexesSQL)
	return names
}

func querySQLiteMasterNames(t *testing.T, db *sql.DB, objType string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = ?`, objType)
	if err != nil {
		t.Fatalf("query sqlite_master(%s): %v", objType, err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan sqlite_master(%s): %v", objType, err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows sqlite_master(%s): %v", objType, err)
	}
	return out
}

func queryTableColumns(t *testing.T, db *sql.DB, table string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows table_info(%s): %v", table, err)
	}
	return cols
}

// TestSchemaPhaseSeparationInvariants structurally enforces that Phase 1 table
// DDL never contains CREATE [UNIQUE] INDEX or CREATE TRIGGER statements, so
// additive column migrations in Phase 2 always run before any index/trigger can
// reference a migrated column.
func TestSchemaPhaseSeparationInvariants(t *testing.T) {
	t.Parallel()

	if reAnyCreateIndex.MatchString(schemaTablesSQL) {
		t.Fatalf("schemaTablesSQL must not contain CREATE [UNIQUE] INDEX statements; put all indexes in schemaIndexesSQL")
	}
	if reAnyCreateTrigger.MatchString(schemaTablesSQL) {
		t.Fatalf("schemaTablesSQL must not contain CREATE TRIGGER statements; put all triggers in schemaTriggersSQL")
	}
	if reAnyCreateIndex.MatchString(compactionBlocksTablesSQL) {
		t.Fatalf("compactionBlocksTablesSQL must not contain CREATE [UNIQUE] INDEX statements; put all indexes in compactionBlocksIndexesSQL")
	}
	if reAnyCreateTrigger.MatchString(compactionBlocksTablesSQL) {
		t.Fatalf("compactionBlocksTablesSQL must not contain CREATE TRIGGER statements; put all triggers in compactionBlocksIndexesSQL")
	}

	// Verify fresh DB initialization creates every expected index and trigger.
	for _, tc := range []struct {
		name string
		path func(t *testing.T) string
	}{
		{name: "memory", path: func(t *testing.T) string { return ":memory:" }},
		{name: "disk", path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "fresh.db") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := NewStore(tc.path(t))
			if err != nil {
				t.Fatalf("NewStore(%s): %v", tc.name, err)
			}
			defer st.Close()

			indexes := querySQLiteMasterNames(t, st.DB(), "index")
			for _, want := range collectExpectedIndexNames() {
				if !indexes[want] {
					t.Errorf("fresh %s db missing index %q", tc.name, want)
				}
			}
			triggers := querySQLiteMasterNames(t, st.DB(), "trigger")
			for _, want := range collectExpectedTriggerNames() {
				if !triggers[want] {
					t.Errorf("fresh %s db missing trigger %q", tc.name, want)
				}
			}
		})
	}
}

// TestLegacyV03161InPlaceUpgrade simulates upgrading real pre-upgrade SQLite
// databases (both exact v0.3.161 missing source_key and older pre-v0.3.161
// schemas missing bot_id, source_key, harness, first_step_context_tokens, etc.)
// in-place via NewStore and verifies smooth migration, full index creation,
// data preservation, and idempotency.
func TestLegacyV03161InPlaceUpgrade(t *testing.T) {
	t.Parallel()

	t.Run("exact_v0_3_161_missing_source_key", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "v0_3_161.db")

		rawDB, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open legacy v0.3.161 sqlite: %v", err)
		}
		// Authentic v0.3.161 schema for meta + cache_window_observations (no source_key)
		// + turn_telemetry + messages + sessions, with stale schema fingerprint.
		profileKey := cachewindow.NormalizeTarget("codex", "openai", "gpt-5", "").Key()
		legacyDDL := fmt.Sprintf(`
CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
INSERT INTO meta(key, value) VALUES ('schema_fingerprint_v1', 'stale-v0.3.161-fingerprint');

CREATE TABLE sessions (
  id                 TEXT PRIMARY KEY,
  bot_id             TEXT NOT NULL,
  runtime_session_id TEXT NOT NULL DEFAULT '',
  harness            TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  status             TEXT NOT NULL DEFAULT 'active',
  title              TEXT NOT NULL DEFAULT '',
  last_error         TEXT NOT NULL DEFAULT '',
  handoff_note       TEXT NOT NULL DEFAULT '',
  turn_count         INTEGER NOT NULL DEFAULT 0,
  total_cost_usd     REAL NOT NULL DEFAULT 0,
  last_input_tokens  INTEGER NOT NULL DEFAULT 0,
  created_at         TEXT NOT NULL,
  last_active_at     TEXT NOT NULL,
  ended_at           TEXT NOT NULL DEFAULT ''
);
INSERT INTO sessions(id, bot_id, harness, model, status, title, turn_count, created_at, last_active_at)
VALUES ('ses_v161', 'bot_a', 'codex', 'gpt-5', 'active', 'Legacy Session', 2, '2026-12-28T10:00:00.000000000Z', '2026-12-28T10:05:00.000000000Z');

CREATE TABLE cache_window_observations (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  profile_key        TEXT NOT NULL,
  bot_id             TEXT NOT NULL DEFAULT '',
  session_id         TEXT NOT NULL DEFAULT '',
  harness            TEXT NOT NULL,
  provider           TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  source             TEXT NOT NULL,
  idle_sec           INTEGER NOT NULL,
  hit                INTEGER NOT NULL,
  context_tokens     INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  rotate_decision    TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL
);
INSERT INTO cache_window_observations(
  profile_key, bot_id, session_id, harness, provider, model, source, idle_sec, hit,
  context_tokens, cache_read_tokens, cache_write_tokens, created_at
) VALUES (
  '%s', 'bot_a', 'ses_v161', 'codex', 'openai', 'gpt-5', 'passive', 120, 1,
  12000, 9000, 0, '2026-12-28T10:05:02.000000000Z'
);

CREATE TABLE turn_telemetry (
  session_id                TEXT NOT NULL,
  turn                      INTEGER NOT NULL,
  bot_id                    TEXT NOT NULL,
  harness                   TEXT NOT NULL DEFAULT '',
  provider                  TEXT NOT NULL DEFAULT '',
  model                     TEXT NOT NULL DEFAULT '',
  input_tokens              INTEGER NOT NULL DEFAULT 0,
  output_tokens             INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens         INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens        INTEGER NOT NULL DEFAULT 0,
  cache_write_1h_tokens     INTEGER NOT NULL DEFAULT 0,
  context_tokens            INTEGER NOT NULL DEFAULT 0,
  first_step_context_tokens INTEGER NOT NULL DEFAULT 0,
  cache_hit_rate            REAL NOT NULL DEFAULT -1,
  passive_hit               INTEGER NOT NULL DEFAULT -1,
  idle_sec                  INTEGER NOT NULL DEFAULT -1,
  effective_ttl_sec         INTEGER NOT NULL DEFAULT 0,
  rotate_decision           TEXT NOT NULL DEFAULT '',
  cold_reason               TEXT NOT NULL DEFAULT '',
  has_tools                 INTEGER NOT NULL DEFAULT 0,
  duration_ms               INTEGER NOT NULL DEFAULT 0,
  prompt_var_est_tokens     INTEGER NOT NULL DEFAULT 0,
  prompt_noisy              INTEGER NOT NULL DEFAULT 0,
  origin_host               TEXT NOT NULL DEFAULT '',
  created_at                TEXT NOT NULL,
  PRIMARY KEY (session_id, turn)
);
INSERT INTO turn_telemetry(
  session_id, turn, bot_id, harness, provider, model, context_tokens, first_step_context_tokens,
  cache_read_tokens, passive_hit, idle_sec, created_at
) VALUES (
  'ses_v161', 2, 'bot_a', 'codex', 'openai', 'gpt-5', 12000, 10000,
  9000, 1, 120, '2026-12-28T10:05:00.000000000Z'
);
`, profileKey)
		if _, err := rawDB.Exec(legacyDDL); err != nil {
			_ = rawDB.Close()
			t.Fatalf("seed legacy v0.3.161 db: %v", err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatalf("close legacy v0.3.161 db: %v", err)
		}

		st, err := NewStore(dbPath)
		if err != nil {
			t.Fatalf("NewStore failed upgrading v0.3.161 db: %v", err)
		}

		// Verify source_key column was added, legacy observation survived, and
		// backfillCacheObsFromTurnTelemetry tagged it in-place without duplicating.
		obsCols := queryTableColumns(t, st.DB(), "cache_window_observations")
		if !obsCols["source_key"] {
			t.Fatalf("cache_window_observations missing migrated column source_key")
		}
		var obsCount int
		var taggedSourceKey string
		if err := st.DB().QueryRow(`SELECT COUNT(*), COALESCE(MAX(source_key), '') FROM cache_window_observations WHERE session_id = 'ses_v161'`).Scan(&obsCount, &taggedSourceKey); err != nil || obsCount != 1 {
			t.Fatalf("expected legacy observation tagged in-place (count=1), got count=%d source_key=%q err=%v", obsCount, taggedSourceKey, err)
		}
		if wantKey := FormatTurnCacheObsSourceKey("ses_v161", 2); taggedSourceKey != wantKey {
			t.Fatalf("expected legacy observation tagged with source_key=%q, got %q", wantKey, taggedSourceKey)
		}

		// Verify all expected indexes exist, including the 4 previously-crashing ones.
		indexes := querySQLiteMasterNames(t, st.DB(), "index")
		for _, critical := range []string{
			"idx_cache_window_obs_source_key",
			"idx_cache_window_obs_source_bot_created",
			"idx_cache_window_obs_source_bot_created_cover",
			"idx_turn_telemetry_cold_base",
			"idx_messages_client_msg_uniq",
		} {
			if !indexes[critical] {
				t.Errorf("missing critical index %q after v0.3.161 upgrade", critical)
			}
		}
		for _, want := range collectExpectedIndexNames() {
			if !indexes[want] {
				t.Errorf("missing index %q after v0.3.161 upgrade", want)
			}
		}

		// Verify fingerprint updated to current value.
		if gotFP := st.GetMeta(metaKeySchemaFingerprint); gotFP != stateSchemaFingerprint() {
			t.Fatalf("schema fingerprint not updated: got %q want %q", gotFP, stateSchemaFingerprint())
		}

		// Verify unique partial index on source_key enforces uniqueness while allowing empty source_key.
		if _, err := st.DB().Exec(`
			INSERT INTO cache_window_observations(profile_key, bot_id, session_id, harness, source, idle_sec, hit, source_key, created_at)
			VALUES ('p1', 'bot_a', 'ses_1', 'codex', 'passive', 60, 1, 'turn:ses_1:1', '2026-12-28T10:10:00.000000000Z')
		`); err != nil {
			t.Fatalf("insert first source_key row: %v", err)
		}
		if _, err := st.DB().Exec(`
			INSERT INTO cache_window_observations(profile_key, bot_id, session_id, harness, source, idle_sec, hit, source_key, created_at)
			VALUES ('p1', 'bot_a', 'ses_1', 'codex', 'passive', 60, 1, 'turn:ses_1:1', '2026-12-28T10:10:01.000000000Z')
		`); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
			t.Fatalf("expected UNIQUE constraint error on duplicate source_key, got %v", err)
		}

		// Verify idempotency of explicit re-runs and reopen.
		if err := initStateSchema(st.DB(), false); err != nil {
			t.Fatalf("idempotent initStateSchema: %v", err)
		}
		if err := ensureCompactionBlocksSchema(st.DB()); err != nil {
			t.Fatalf("idempotent ensureCompactionBlocksSchema: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("close upgraded store: %v", err)
		}

		reopened, err := NewStore(dbPath)
		if err != nil {
			t.Fatalf("reopen upgraded v0.3.161 store: %v", err)
		}
		defer reopened.Close()
		if _, ok := reopened.GetSessionByID("ses_v161"); !ok {
			t.Fatalf("expected legacy session ses_v161 readable after reopen")
		}
	})

	t.Run("ancient_multi_table_missing_migrated_columns", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "ancient_legacy.db")

		rawDB, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open ancient sqlite: %v", err)
		}
		// Pre-migration versions of EVERY table whose indexes reference migrated columns:
		//   - cache_window_observations without bot_id, session_id, rotate_decision, source_key
		//   - turn_telemetry without harness, first_step_context_tokens, etc.
		//   - messages without client_msg_id, origin_host, rotation_json, etc.
		//   - routine_runs without slot_key, harness
		//   - bot_tasks without ripple_id, alias, worktree_*, permission_clamp_json, etc.
		//   - ripples without target_branch, target_worktree_path, etc.
		//   - memory_docs without project_id, explicit, etc.
		//   - agent_deliveries without priority, mode
		//   - compaction_blocks without goal, confirmed_decisions_json, active_errors_json
		//   - vault_items without passkey_* / card_* / otp_* columns
		ancientDDL := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  runtime_session_id TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  title TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  handoff_note TEXT NOT NULL DEFAULT '',
  turn_count INTEGER NOT NULL DEFAULT 0,
  total_cost_usd REAL NOT NULL DEFAULT 0,
  last_input_tokens INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  last_active_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  msg_uid TEXT NOT NULL UNIQUE,
  session_id TEXT NOT NULL DEFAULT '',
  bot_id TEXT NOT NULL,
  turn INTEGER NOT NULL DEFAULT 0,
  role TEXT NOT NULL,
  sender TEXT NOT NULL DEFAULT '',
  recipient TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL,
  tools_json TEXT NOT NULL DEFAULT '[]',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE TABLE routine_runs (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  routine_id TEXT NOT NULL,
  routine_name TEXT NOT NULL DEFAULT '',
  trigger TEXT NOT NULL DEFAULT 'schedule',
  status TEXT NOT NULL DEFAULT 'ok',
  delivery TEXT NOT NULL DEFAULT 'receipt',
  model TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  injected_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE bot_tasks (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'worker',
  title TEXT NOT NULL DEFAULT '',
  prompt TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued',
  device_id TEXT NOT NULL DEFAULT 'local',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  permission_mode TEXT NOT NULL DEFAULT '',
  workdir TEXT NOT NULL DEFAULT '',
  delivery TEXT NOT NULL DEFAULT 'receipt',
  depends_on_json TEXT NOT NULL DEFAULT '[]',
  parent_task_id TEXT NOT NULL DEFAULT '',
  routine_id TEXT NOT NULL DEFAULT '',
  routine_name TEXT NOT NULL DEFAULT '',
  trigger TEXT NOT NULL DEFAULT '',
  slot_key TEXT NOT NULL DEFAULT '',
  runtime_session_id TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  tools_json TEXT NOT NULL DEFAULT '[]',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT '',
  injected_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE ripples (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  goal TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  coordinator_read_seq INTEGER NOT NULL DEFAULT 0,
  max_turns INTEGER NOT NULL DEFAULT 80,
  total_turns INTEGER NOT NULL DEFAULT 0,
  total_cost_usd REAL NOT NULL DEFAULT 0,
  stall_timeout_sec INTEGER NOT NULL DEFAULT 60,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT ''
);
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
  confidence REAL NOT NULL DEFAULT 0.8,
  valid_from TEXT NOT NULL DEFAULT '',
  valid_until TEXT NOT NULL DEFAULT '',
  superseded_by TEXT NOT NULL DEFAULT '',
  source_session TEXT NOT NULL DEFAULT '',
  source_author TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  mtime_unix INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  sha256 TEXT NOT NULL DEFAULT ''
);
CREATE TABLE cache_window_observations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  profile_key TEXT NOT NULL,
  harness TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  idle_sec INTEGER NOT NULL,
  hit INTEGER NOT NULL,
  context_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE TABLE agent_deliveries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  target_kind TEXT NOT NULL,
  target_id TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  board_seq INTEGER NOT NULL DEFAULT 0,
  payload_json TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'pending',
  dispatch_seq INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE turn_telemetry (
  session_id TEXT NOT NULL,
  turn INTEGER NOT NULL,
  bot_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (session_id, turn)
);
CREATE TABLE compaction_blocks (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  tier INTEGER NOT NULL DEFAULT 1,
  topic TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  key_files_json TEXT NOT NULL DEFAULT '[]',
  open_tasks_json TEXT NOT NULL DEFAULT '[]',
  from_msg_id TEXT NOT NULL DEFAULT '',
  to_msg_id TEXT NOT NULL DEFAULT '',
  msg_count INTEGER NOT NULL DEFAULT 0,
  token_before INTEGER NOT NULL DEFAULT 0,
  token_after INTEGER NOT NULL DEFAULT 0,
  child_block_ids_json TEXT NOT NULL DEFAULT '[]',
  superseded_by TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE vault_items (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, subkind TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL, subtitle TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
  hosts_json TEXT NOT NULL DEFAULT '[]', username TEXT NOT NULL DEFAULT '',
  env_keys_json TEXT NOT NULL DEFAULT '[]', ssh_public_key TEXT NOT NULL DEFAULT '',
  ssh_fingerprint TEXT NOT NULL DEFAULT '', ssh_algorithm TEXT NOT NULL DEFAULT '',
  ssh_host TEXT NOT NULL DEFAULT '', ssh_port INTEGER NOT NULL DEFAULT 0,
  target_node_id TEXT NOT NULL DEFAULT '', tags_json TEXT NOT NULL DEFAULT '[]',
  auto_approve INTEGER NOT NULL DEFAULT 1, allowed_bots_json TEXT NOT NULL DEFAULT '[]',
  has_totp INTEGER NOT NULL DEFAULT 0, has_note INTEGER NOT NULL DEFAULT 0,
  key_id TEXT NOT NULL, salt_hex TEXT NOT NULL, nonce_hex TEXT NOT NULL,
  ciphertext_b64 TEXT NOT NULL, origin_host TEXT NOT NULL DEFAULT '',
  origin_peer_id TEXT NOT NULL DEFAULT '', pq_sig_json TEXT NOT NULL DEFAULT '',
  last_used_at TEXT NOT NULL DEFAULT '', last_used_by TEXT NOT NULL DEFAULT '',
  usage_count INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL, deleted_at TEXT NOT NULL DEFAULT ''
);

INSERT INTO sessions(id, bot_id, status, title, created_at, last_active_at)
VALUES ('ses_old', 'bot_old', 'active', 'Ancient', '2026-10-01T00:00:00Z', '2026-10-01T00:01:00Z');
INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, created_at)
VALUES ('msg_old_1', 'ses_old', 'bot_old', 1, 'user', 'hello ancient db', '2026-10-01T00:00:00Z');
INSERT INTO cache_window_observations(profile_key, harness, model, source, idle_sec, hit, created_at)
VALUES ('claude|anthropic|sonnet', 'claude', 'sonnet', 'passive', 300, 1, '2026-10-01T00:01:00Z');
INSERT INTO turn_telemetry(session_id, turn, bot_id, created_at)
VALUES ('ses_old', 1, 'bot_old', '2026-10-01T00:01:00Z');
INSERT INTO compaction_blocks(id, bot_id, session_id, topic, summary)
VALUES ('blk_old_1', 'bot_old', 'ses_old', 'legacy topic', 'legacy summary');
`
		if _, err := rawDB.Exec(ancientDDL); err != nil {
			_ = rawDB.Close()
			t.Fatalf("seed ancient legacy db: %v", err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatalf("close ancient legacy db: %v", err)
		}

		st, err := NewStore(dbPath)
		if err != nil {
			t.Fatalf("NewStore failed upgrading ancient legacy db: %v", err)
		}
		defer st.Close()

		// Verify all migrated columns exist on upgraded tables.
		wantTableCols := map[string][]string{
			"cache_window_observations": {"bot_id", "session_id", "rotate_decision", "source_key"},
			"turn_telemetry":            {"harness", "provider", "model", "first_step_context_tokens", "origin_host"},
			"messages":                  {"client_msg_id", "origin_host", "rotation_json", "forwarded_from_json"},
			"routine_runs":              {"slot_key", "harness"},
			"bot_tasks":                 {"ripple_id", "alias", "worktree_path", "permission_clamp_json"},
			"ripples":                   {"target_branch", "target_worktree_path"},
			"memory_docs":               {"project_id", "explicit", "meta_v"},
			"agent_deliveries":          {"priority", "mode"},
			"compaction_blocks":         {"goal", "confirmed_decisions_json", "active_errors_json"},
			"vault_items":               {"passkey_rp_id", "passkey_credential_id", "billing_address_id"},
		}
		for tbl, cols := range wantTableCols {
			got := queryTableColumns(t, st.DB(), tbl)
			for _, col := range cols {
				if !got[col] {
					t.Errorf("table %s missing migrated column %q", tbl, col)
				}
			}
		}

		// Verify every single expected index and trigger exists.
		indexes := querySQLiteMasterNames(t, st.DB(), "index")
		for _, want := range collectExpectedIndexNames() {
			if !indexes[want] {
				t.Errorf("ancient upgrade missing index %q", want)
			}
		}
		if !indexes["idx_messages_client_msg_uniq"] {
			t.Errorf("ancient upgrade missing index idx_messages_client_msg_uniq")
		}
		triggers := querySQLiteMasterNames(t, st.DB(), "trigger")
		for _, want := range collectExpectedTriggerNames() {
			if !triggers[want] {
				t.Errorf("ancient upgrade missing trigger %q", want)
			}
		}

		// Verify legacy rows survived intact and timestamps were normalized.
		msgs, err := st.ListMessages("bot_old", 10)
		if err != nil || len(msgs) != 1 || msgs[0].ID != "msg_old_1" || msgs[0].Text != "hello ancient db" {
			t.Fatalf("legacy message not preserved cleanly: msgs=%+v err=%v", msgs, err)
		}
		if len(msgs[0].CreatedAt) != len(FixedWidthUTCFormat) {
			t.Fatalf("expected normalized fixed-width timestamp, got %q", msgs[0].CreatedAt)
		}
		blocks, err := st.ListCompactionBlocks("bot_old", false, 10)
		if err != nil || len(blocks) != 1 || blocks[0].ID != "blk_old_1" {
			t.Fatalf("legacy compaction block not preserved: blocks=%+v err=%v", blocks, err)
		}

		// Verify repeated migrations & index init are 100% idempotent.
		for i := 0; i < 2; i++ {
			if err := initStateSchema(st.DB(), false); err != nil {
				t.Fatalf("idempotent initStateSchema #%d: %v", i+1, err)
			}
			if err := ensureCompactionBlocksSchema(st.DB()); err != nil {
				t.Fatalf("idempotent ensureCompactionBlocksSchema #%d: %v", i+1, err)
			}
		}
	})
}
