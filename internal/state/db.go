package state

import (
	"bufio"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

var (
	ErrSessionNotFound = errors.New("session not found")

	legacyResetSessionRe = regexp.MustCompile(`(?:旧 Session:|previous:)\s*([^\s）)]+)`) // i18n:allow-cjk
)

const defaultRecallMaxChars = 2000

const schemaSQL = `
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  id                      TEXT PRIMARY KEY,
  bot_id                  TEXT NOT NULL,
  runtime_session_id      TEXT NOT NULL DEFAULT '',
  harness                 TEXT NOT NULL DEFAULT '',
  provider                TEXT NOT NULL DEFAULT '',
  model                   TEXT NOT NULL DEFAULT '',
  status                  TEXT NOT NULL DEFAULT 'active',
  title                   TEXT NOT NULL DEFAULT '',
  last_error              TEXT NOT NULL DEFAULT '',
  handoff_note            TEXT NOT NULL DEFAULT '',
  turn_count              INTEGER NOT NULL DEFAULT 0,
  total_cost_usd          REAL NOT NULL DEFAULT 0,
  last_input_tokens       INTEGER NOT NULL DEFAULT 0,
  last_cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
  last_cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  last_context_tokens        INTEGER NOT NULL DEFAULT 0,
  last_context_window_tokens INTEGER NOT NULL DEFAULT 0,
  last_cache_touch_at        TEXT NOT NULL DEFAULT '',
  last_cache_ttl_sec         INTEGER NOT NULL DEFAULT 0,
  created_at              TEXT NOT NULL,
  last_active_at          TEXT NOT NULL,
  ended_at                TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_bot_active ON sessions(bot_id, last_active_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_runtime    ON sessions(runtime_session_id);
CREATE INDEX IF NOT EXISTS idx_sessions_sync_watermark ON sessions(MAX(created_at, last_active_at, ended_at) ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_sessions_legacy_ts ON sessions(id) WHERE LENGTH(created_at) != 30 OR LENGTH(last_active_at) != 30 OR (ended_at != '' AND LENGTH(ended_at) != 30);

CREATE TABLE IF NOT EXISTS messages (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  msg_uid            TEXT NOT NULL UNIQUE,
  session_id         TEXT NOT NULL DEFAULT '',
  bot_id             TEXT NOT NULL,
  turn               INTEGER NOT NULL DEFAULT 0,
  role               TEXT NOT NULL,
  sender             TEXT NOT NULL DEFAULT '',
  recipient          TEXT NOT NULL DEFAULT '',
  text               TEXT NOT NULL,
  media_json         TEXT NOT NULL DEFAULT '[]',
  stage_json         TEXT NOT NULL DEFAULT '',
  card_json          TEXT NOT NULL DEFAULT '',
  tools_json         TEXT NOT NULL DEFAULT '[]',
  duration_ms        INTEGER NOT NULL DEFAULT 0,
  cost_usd           REAL NOT NULL DEFAULT 0,
  input_tokens       INTEGER NOT NULL DEFAULT 0,
  output_tokens      INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens        INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens       INTEGER NOT NULL DEFAULT 0,
  context_tokens           INTEGER NOT NULL DEFAULT 0,
  first_step_context_tokens INTEGER NOT NULL DEFAULT 0,
  cache_hit_rate           REAL NOT NULL DEFAULT -1,
  rotation_json      TEXT NOT NULL DEFAULT '',
  reply_to_json      TEXT NOT NULL DEFAULT '',
  steered            INTEGER NOT NULL DEFAULT 0,
  bot_read_at        TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_session_turn    ON messages(session_id, turn, id);
CREATE INDEX IF NOT EXISTS idx_messages_bot_id          ON messages(bot_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_messages_bot_created     ON messages(bot_id, created_at DESC, id DESC) WHERE role != 'internal';
CREATE INDEX IF NOT EXISTS idx_messages_session_created ON messages(session_id, created_at DESC, id DESC);

CREATE TRIGGER IF NOT EXISTS messages_norm_ts_ai AFTER INSERT ON messages
WHEN LENGTH(new.created_at) != 30 OR SUBSTR(new.created_at, 20, 1) != '.' OR SUBSTR(new.created_at, 30, 1) != 'Z'
BEGIN
  UPDATE messages
  SET created_at = CASE
    WHEN LENGTH(new.created_at) = 20 AND SUBSTR(new.created_at, 20, 1) = 'Z' THEN SUBSTR(new.created_at, 1, 19) || '.000000000Z'
    WHEN LENGTH(new.created_at) > 20 AND SUBSTR(new.created_at, 20, 1) = '.' AND SUBSTR(new.created_at, -1, 1) = 'Z' THEN SUBSTR(RTRIM(new.created_at, 'Z') || '000000000', 1, 29) || 'Z'
    ELSE COALESCE(SUBSTR(RTRIM(strftime('%Y-%m-%dT%H:%M:%fZ', new.created_at), 'Z') || '000000000', 1, 29) || 'Z', new.created_at)
  END
  WHERE id = new.id;
END;

CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
  text,
  content='messages',
  content_rowid='id',
  tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
  INSERT INTO messages_fts(rowid, text) VALUES (new.id, new.text);
END;

CREATE TRIGGER IF NOT EXISTS messages_ad AFTER DELETE ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.id, old.text);
END;

CREATE TRIGGER IF NOT EXISTS messages_au AFTER UPDATE OF text ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.id, old.text);
  INSERT INTO messages_fts(rowid, text) VALUES (new.id, new.text);
END;

CREATE TABLE IF NOT EXISTS routine_runs (
  id            TEXT PRIMARY KEY,
  bot_id        TEXT NOT NULL,
  routine_id    TEXT NOT NULL,
  routine_name  TEXT NOT NULL DEFAULT '',
  trigger       TEXT NOT NULL DEFAULT 'schedule',
  status        TEXT NOT NULL DEFAULT 'ok',
  delivery      TEXT NOT NULL DEFAULT 'receipt',
  harness       TEXT NOT NULL DEFAULT '',
  model         TEXT NOT NULL DEFAULT '',
  output        TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT '',
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  cost_usd      REAL NOT NULL DEFAULT 0,
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  started_at    TEXT NOT NULL,
  finished_at   TEXT NOT NULL,
  injected_at   TEXT NOT NULL DEFAULT '',
  slot_key      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_routine_runs_bot_routine ON routine_runs(bot_id, routine_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_pending     ON routine_runs(bot_id, delivery, status, injected_at);
CREATE INDEX IF NOT EXISTS idx_routine_runs_started_id  ON routine_runs(started_at ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_legacy_ts   ON routine_runs(id) WHERE LENGTH(started_at) != 30;

CREATE TABLE IF NOT EXISTS routine_watch_state (
  bot_id            TEXT NOT NULL,
  routine_id        TEXT NOT NULL,
  last_hash         TEXT NOT NULL DEFAULT '',
  last_exit_code    INTEGER NOT NULL DEFAULT 0,
  last_checked_at   TEXT NOT NULL DEFAULT '',
  last_triggered_at TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (bot_id, routine_id)
);

CREATE TABLE IF NOT EXISTS routine_error_acks (
  bot_id         TEXT NOT NULL,
  routine_id     TEXT NOT NULL,
  acked_run_id   TEXT NOT NULL DEFAULT '',
  acked_watch_at TEXT NOT NULL DEFAULT '',
  acked_at       TEXT NOT NULL DEFAULT '',
  origin_host    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (bot_id, routine_id)
);
CREATE INDEX IF NOT EXISTS idx_routine_error_acks_acked_at ON routine_error_acks(acked_at);

CREATE TABLE IF NOT EXISTS push_devices (
  device_id                 TEXT PRIMARY KEY,
  platform                  TEXT NOT NULL,
  env                       TEXT NOT NULL DEFAULT 'production',
  bundle_id                 TEXT NOT NULL DEFAULT '',
  push_token                TEXT NOT NULL DEFAULT '',
  live_activity_start_token TEXT NOT NULL DEFAULT '',
  activity_tokens_json      TEXT NOT NULL DEFAULT '{}',
  enabled                   INTEGER NOT NULL DEFAULT 1,
  updated_at                TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_files (
  path       TEXT PRIMARY KEY,
  sha256     TEXT NOT NULL DEFAULT '',
  size       INTEGER NOT NULL DEFAULT 0,
  mtime_unix INTEGER NOT NULL DEFAULT 0,
  deleted    INTEGER NOT NULL DEFAULT 0,
  vc_json    TEXT NOT NULL DEFAULT '{}',
  updated_by TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS memory_docs (
  doc_id         TEXT PRIMARY KEY,
  path           TEXT NOT NULL UNIQUE,
  scope          TEXT NOT NULL DEFAULT 'global',
  bot_id         TEXT NOT NULL DEFAULT '',
  project_id     TEXT NOT NULL DEFAULT '',
  doc_type       TEXT NOT NULL DEFAULT 'item',
  kind           TEXT NOT NULL DEFAULT '',
  title          TEXT NOT NULL DEFAULT '',
  body           TEXT NOT NULL DEFAULT '',
  why            TEXT NOT NULL DEFAULT '',
  tags_json      TEXT NOT NULL DEFAULT '[]',
  status         TEXT NOT NULL DEFAULT 'active',
  pin            INTEGER NOT NULL DEFAULT 0,
  confidence     REAL NOT NULL DEFAULT 0.8,
  valid_from     TEXT NOT NULL DEFAULT '',
  valid_until    TEXT NOT NULL DEFAULT '',
  superseded_by  TEXT NOT NULL DEFAULT '',
  source_session TEXT NOT NULL DEFAULT '',
  source_author  TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL DEFAULT '',
  updated_at     TEXT NOT NULL DEFAULT '',
  mtime_unix     INTEGER NOT NULL DEFAULT 0,
  size           INTEGER NOT NULL DEFAULT 0,
  sha256         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_memory_docs_scope_bot ON memory_docs(scope, bot_id, status);
CREATE INDEX IF NOT EXISTS idx_memory_docs_type      ON memory_docs(doc_type, updated_at DESC);

CREATE TABLE IF NOT EXISTS memory_chunks (
  chunk_id    TEXT PRIMARY KEY,
  doc_id      TEXT NOT NULL,
  chunk_index INTEGER NOT NULL DEFAULT 0,
  heading     TEXT NOT NULL DEFAULT '',
  start_line  INTEGER NOT NULL DEFAULT 1,
  end_line    INTEGER NOT NULL DEFAULT 1,
  text        TEXT NOT NULL,
  sha256      TEXT NOT NULL DEFAULT '',
  FOREIGN KEY(doc_id) REFERENCES memory_docs(doc_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_memory_chunks_doc ON memory_chunks(doc_id, chunk_index);

CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts_uni USING fts5(
  chunk_id UNINDEXED,
  doc_id UNINDEXED,
  title,
  tags,
  text,
  tokenize='unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts_tri USING fts5(
  chunk_id UNINDEXED,
  doc_id UNINDEXED,
  title,
  tags,
  text,
  tokenize='trigram'
);

CREATE TABLE IF NOT EXISTS memory_embeddings (
  chunk_id   TEXT PRIMARY KEY,
  model      TEXT NOT NULL DEFAULT '',
  dim        INTEGER NOT NULL DEFAULT 0,
  vec        BLOB NOT NULL,
  updated_at TEXT NOT NULL DEFAULT '',
  FOREIGN KEY(chunk_id) REFERENCES memory_chunks(chunk_id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS memory_stats (
  doc_id           TEXT PRIMARY KEY,
  access_count     INTEGER NOT NULL DEFAULT 0,
  last_accessed_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS memory_dismissed (
  fingerprint  TEXT PRIMARY KEY,
  scope        TEXT NOT NULL DEFAULT '',
  bot_id       TEXT NOT NULL DEFAULT '',
  summary      TEXT NOT NULL DEFAULT '',
  dismissed_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS bot_tasks (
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
  workspace_id       TEXT NOT NULL DEFAULT '',
  project_id         TEXT NOT NULL DEFAULT '',
  isolation          TEXT NOT NULL DEFAULT '',
  worktree_branch    TEXT NOT NULL DEFAULT '',
  worktree_path      TEXT NOT NULL DEFAULT '',
  checkpoint_ref     TEXT NOT NULL DEFAULT '',
  base_ref           TEXT NOT NULL DEFAULT '',
  ripple_id          TEXT NOT NULL DEFAULT '',
  alias              TEXT NOT NULL DEFAULT '',
  role               TEXT NOT NULL DEFAULT '',
  group_name         TEXT NOT NULL DEFAULT '',
  last_read_seq      INTEGER NOT NULL DEFAULT 0,
  forked_from        TEXT NOT NULL DEFAULT '',
  dispatch_seq       INTEGER NOT NULL DEFAULT 0,
  delivery           TEXT NOT NULL DEFAULT 'receipt',
  reply_to_bot_id    TEXT NOT NULL DEFAULT '',
  reply_delivery     TEXT NOT NULL DEFAULT '',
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
  input_tokens               INTEGER NOT NULL DEFAULT 0,
  output_tokens              INTEGER NOT NULL DEFAULT 0,
  last_context_tokens        INTEGER NOT NULL DEFAULT 0,
  last_context_window_tokens INTEGER NOT NULL DEFAULT 0,
  created_at                 TEXT NOT NULL,
  started_at         TEXT NOT NULL DEFAULT '',
  finished_at        TEXT NOT NULL DEFAULT '',
  injected_at        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_created    ON bot_tasks(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_status         ON bot_tasks(status);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_status_created ON bot_tasks(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_routine        ON bot_tasks(bot_id, routine_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_slot_key       ON bot_tasks(slot_key);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_pending        ON bot_tasks(bot_id, delivery, status, injected_at);

CREATE TABLE IF NOT EXISTS bot_task_events (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id      TEXT NOT NULL,
  bot_id       TEXT NOT NULL,
  event_type   TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_task_events_task_seq  ON bot_task_events(task_id, seq);
CREATE INDEX IF NOT EXISTS idx_bot_task_events_nonchunk  ON bot_task_events(task_id, seq) WHERE event_type != 'chunk';
CREATE INDEX IF NOT EXISTS idx_bot_task_events_placement ON bot_task_events(task_id, seq DESC) WHERE event_type = 'placement';

CREATE TABLE IF NOT EXISTS ripples (
  id                   TEXT PRIMARY KEY,
  bot_id               TEXT NOT NULL,
  title                TEXT NOT NULL DEFAULT '',
  goal                 TEXT NOT NULL DEFAULT '',
  status               TEXT NOT NULL DEFAULT 'active',
  workdir              TEXT NOT NULL DEFAULT '',
  device_id            TEXT NOT NULL DEFAULT '',
  project_id           TEXT NOT NULL DEFAULT '',
  workspace_id         TEXT NOT NULL DEFAULT '',
  repo_root            TEXT NOT NULL DEFAULT '',
  target_branch        TEXT NOT NULL DEFAULT '',
  target_worktree_path TEXT NOT NULL DEFAULT '',
  setup_cmd            TEXT NOT NULL DEFAULT '',
  coordinator_read_seq INTEGER NOT NULL DEFAULT 0,
  max_turns            INTEGER NOT NULL DEFAULT 80,
  total_turns          INTEGER NOT NULL DEFAULT 0,
  total_cost_usd       REAL NOT NULL DEFAULT 0,
  stall_timeout_sec    INTEGER NOT NULL DEFAULT 60,
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL,
  finished_at          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ripples_bot_created ON ripples(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ripples_status      ON ripples(status);

CREATE TABLE IF NOT EXISTS ripple_posts (
  seq              INTEGER PRIMARY KEY AUTOINCREMENT,
  ripple_id        TEXT NOT NULL,
  bot_id           TEXT NOT NULL,
  author_kind      TEXT NOT NULL DEFAULT 'worker',
  author_id        TEXT NOT NULL DEFAULT '',
  author_alias     TEXT NOT NULL DEFAULT '',
  mentions_json    TEXT NOT NULL DEFAULT '[]',
  kind             TEXT NOT NULL DEFAULT 'update',
  body             TEXT NOT NULL DEFAULT '',
  attachments_json TEXT NOT NULL DEFAULT '{}',
  hop              INTEGER NOT NULL DEFAULT 0,
  created_at       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ripple_posts_ripple_seq ON ripple_posts(ripple_id, seq);

CREATE TABLE IF NOT EXISTS bot_stage_latest (
  bot_id     TEXT PRIMARY KEY,
  stage_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_conflicts (
  conflict_id   TEXT PRIMARY KEY,
  path          TEXT NOT NULL,
  local_host    TEXT NOT NULL DEFAULT '',
  remote_host   TEXT NOT NULL DEFAULT '',
  winner_sha    TEXT NOT NULL DEFAULT '',
  conflict_sha  TEXT NOT NULL DEFAULT '',
  conflict_path TEXT NOT NULL DEFAULT '',
  status        TEXT NOT NULL DEFAULT 'unresolved',
  resolution    TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  resolved_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sync_conflicts_status ON sync_conflicts(status, created_at DESC);

CREATE TABLE IF NOT EXISTS cache_window_profiles (
  profile_key       TEXT PRIMARY KEY,
  harness           TEXT NOT NULL,
  provider          TEXT NOT NULL DEFAULT '',
  model             TEXT NOT NULL DEFAULT '',
  status            TEXT NOT NULL DEFAULT 'unknown',
  lower_bound_sec   INTEGER NOT NULL DEFAULT 0,
  upper_bound_sec   INTEGER NOT NULL DEFAULT 0,
  estimated_ttl_sec INTEGER NOT NULL DEFAULT 0,
  confidence        REAL NOT NULL DEFAULT 0,
  sample_count      INTEGER NOT NULL DEFAULT 0,
  last_probed_at    TEXT NOT NULL DEFAULT '',
  last_observed_at  TEXT NOT NULL DEFAULT '',
  updated_at        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS cache_window_observations (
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
  created_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_profile_created
  ON cache_window_observations(profile_key, created_at DESC);

CREATE TABLE IF NOT EXISTS context_rotations (
  id                               TEXT PRIMARY KEY,
  bot_id                           TEXT NOT NULL,
  old_session_id                   TEXT NOT NULL DEFAULT '',
  new_session_id                   TEXT NOT NULL DEFAULT '',
  harness                          TEXT NOT NULL DEFAULT '',
  provider                         TEXT NOT NULL DEFAULT '',
  model                            TEXT NOT NULL DEFAULT '',
  reason                           TEXT NOT NULL DEFAULT '',
  ttl_source                       TEXT NOT NULL DEFAULT '',
  idle_sec                         INTEGER NOT NULL DEFAULT 0,
  effective_ttl_sec                INTEGER NOT NULL DEFAULT 0,
  hit_prob                         REAL NOT NULL DEFAULT 0,
  prev_context_tokens              INTEGER NOT NULL DEFAULT 0,
  seed_messages                    INTEGER NOT NULL DEFAULT 0,
  seed_chars                       INTEGER NOT NULL DEFAULT 0,
  memory_snapshot_chars            INTEGER NOT NULL DEFAULT 0,
  est_seed_tokens                  INTEGER NOT NULL DEFAULT 0,
  actual_first_turn_context_tokens INTEGER NOT NULL DEFAULT 0,
  saved_tokens                     INTEGER NOT NULL DEFAULT 0,
  warm_hit                         INTEGER NOT NULL DEFAULT -1,
  recalled_after                   INTEGER NOT NULL DEFAULT 0,
  divider_msg_uid                  TEXT NOT NULL DEFAULT '',
  created_at                       TEXT NOT NULL,
  completed_at                     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_context_rotations_bot_created
  ON context_rotations(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_context_rotations_new_session
  ON context_rotations(new_session_id);

CREATE TABLE IF NOT EXISTS harness_bindings (
  owner_kind                 TEXT NOT NULL, -- 'session' | 'task'
  owner_id                   TEXT NOT NULL, -- sessions.id or bot_tasks.id
  harness                    TEXT NOT NULL,
  runtime_session_id         TEXT NOT NULL DEFAULT '',
  last_synced_seq            INTEGER NOT NULL DEFAULT 0,
  last_provider              TEXT NOT NULL DEFAULT '',
  last_model                 TEXT NOT NULL DEFAULT '',
  last_context_tokens        INTEGER NOT NULL DEFAULT 0,
  last_context_window_tokens INTEGER NOT NULL DEFAULT 0,
  last_cache_touch_at        TEXT NOT NULL DEFAULT '',
  last_cache_ttl_sec         INTEGER NOT NULL DEFAULT 0,
  updated_at                 TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (owner_kind, owner_id, harness)
);

CREATE TABLE IF NOT EXISTS session_turn_embeddings (
  msg_uid      TEXT NOT NULL,
  session_id   TEXT NOT NULL,
  bot_id       TEXT NOT NULL,
  turn         INTEGER NOT NULL DEFAULT 0,
  model        TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  excerpt      TEXT NOT NULL DEFAULT '',
  dims         INTEGER NOT NULL,
  vector       BLOB NOT NULL,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  PRIMARY KEY (msg_uid, model)
);
CREATE INDEX IF NOT EXISTS idx_session_turn_embed_bot_model
  ON session_turn_embeddings(bot_id, model, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_session_turn_embed_session
  ON session_turn_embeddings(session_id, model);

CREATE TABLE IF NOT EXISTS agent_deliveries (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  target_kind  TEXT NOT NULL, -- 'bot' | 'task'
  target_id    TEXT NOT NULL,
  source       TEXT NOT NULL DEFAULT '', -- 'ripple:<id>' | 'followup' | 'bot_reply:<id>'
  board_seq    INTEGER NOT NULL DEFAULT 0,
  payload_json TEXT NOT NULL DEFAULT '{}',
  status       TEXT NOT NULL DEFAULT 'pending', -- 'pending' | 'in_flight' | 'acked' | 'dead'
  dispatch_seq INTEGER NOT NULL DEFAULT 0,
  priority     INTEGER NOT NULL DEFAULT 20,
  mode         TEXT NOT NULL DEFAULT 'queue',
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_target_status ON agent_deliveries(target_kind, target_id, status, id);

CREATE TABLE IF NOT EXISTS attachments (
  id            TEXT PRIMARY KEY,
  bot_id        TEXT NOT NULL,
  session_id    TEXT NOT NULL DEFAULT '',
  message_uid   TEXT NOT NULL DEFAULT '',
  blob_hash     TEXT NOT NULL DEFAULT '',
  sha256        TEXT NOT NULL DEFAULT '',
  filename      TEXT NOT NULL,
  kind          TEXT NOT NULL DEFAULT 'file',
  mime_type     TEXT NOT NULL DEFAULT 'application/octet-stream',
  size          INTEGER NOT NULL DEFAULT 0,
  status        TEXT NOT NULL DEFAULT 'staged',
  origin_host   TEXT NOT NULL DEFAULT '',
  origin_peer   TEXT NOT NULL DEFAULT '',
  metadata_json TEXT NOT NULL DEFAULT '{}',
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  expires_at    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_attachments_bot_status ON attachments(bot_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_session ON attachments(bot_id, session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_sha256 ON attachments(sha256);
CREATE INDEX IF NOT EXISTS idx_attachments_blob ON attachments(blob_hash);
CREATE INDEX IF NOT EXISTS idx_attachments_expires ON attachments(status, expires_at);

CREATE TABLE IF NOT EXISTS trashed_bots (
  id           TEXT PRIMARY KEY,
  bot_json     TEXT NOT NULL,
  instructions TEXT NOT NULL DEFAULT '',
  deleted_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  deleted_by   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_trashed_bots_expires ON trashed_bots(expires_at ASC);

CREATE TABLE IF NOT EXISTS inflight_runs (
  run_id             TEXT PRIMARY KEY,
  owner_kind         TEXT NOT NULL,
  owner_id           TEXT NOT NULL,
  bot_id             TEXT NOT NULL,
  session_id         TEXT NOT NULL DEFAULT '',
  runtime_session_id TEXT NOT NULL DEFAULT '',
  harness            TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  turn_num           INTEGER NOT NULL DEFAULT 0,
  dispatch_seq       INTEGER NOT NULL DEFAULT 0,
  user_msg_id        TEXT NOT NULL DEFAULT '',
  prompt             TEXT NOT NULL DEFAULT '',
  display_text       TEXT NOT NULL DEFAULT '',
  source             TEXT NOT NULL DEFAULT '',
  from_bot_id        TEXT NOT NULL DEFAULT '',
  hop                INTEGER NOT NULL DEFAULT 0,
  attachments_json   TEXT NOT NULL DEFAULT '[]',
  stage_json         TEXT NOT NULL DEFAULT '',
  meta_json          TEXT NOT NULL DEFAULT '{}',
  runner_detached    INTEGER NOT NULL DEFAULT 0,
  last_seq           INTEGER NOT NULL DEFAULT 0,
  partial_text       TEXT NOT NULL DEFAULT '',
  tools_json         TEXT NOT NULL DEFAULT '[]',
  recovery_count     INTEGER NOT NULL DEFAULT 0,
  status             TEXT NOT NULL DEFAULT 'running',
  error              TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL,
  updated_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_inflight_runs_status ON inflight_runs(status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_inflight_runs_owner  ON inflight_runs(owner_kind, owner_id, status);

CREATE TABLE IF NOT EXISTS vault_items (
  id                TEXT PRIMARY KEY,
  kind              TEXT NOT NULL,
  subkind           TEXT NOT NULL DEFAULT '',
  title             TEXT NOT NULL,
  subtitle          TEXT NOT NULL DEFAULT '',
  url               TEXT NOT NULL DEFAULT '',
  hosts_json        TEXT NOT NULL DEFAULT '[]',
  username          TEXT NOT NULL DEFAULT '',
  env_keys_json     TEXT NOT NULL DEFAULT '[]',
  ssh_public_key    TEXT NOT NULL DEFAULT '',
  ssh_fingerprint   TEXT NOT NULL DEFAULT '',
  ssh_algorithm     TEXT NOT NULL DEFAULT '',
  ssh_host          TEXT NOT NULL DEFAULT '',
  ssh_port          INTEGER NOT NULL DEFAULT 0,
  target_node_id    TEXT NOT NULL DEFAULT '',
  tags_json         TEXT NOT NULL DEFAULT '[]',
  auto_approve      INTEGER NOT NULL DEFAULT 1,
  allowed_bots_json TEXT NOT NULL DEFAULT '[]',
  has_totp          INTEGER NOT NULL DEFAULT 0,
  has_note          INTEGER NOT NULL DEFAULT 0,
  key_id            TEXT NOT NULL,
  salt_hex          TEXT NOT NULL,
  nonce_hex         TEXT NOT NULL,
  ciphertext_b64    TEXT NOT NULL,
  origin_host       TEXT NOT NULL DEFAULT '',
  origin_peer_id    TEXT NOT NULL DEFAULT '',
  pq_sig_json       TEXT NOT NULL DEFAULT '',
  last_used_at      TEXT NOT NULL DEFAULT '',
  last_used_by      TEXT NOT NULL DEFAULT '',
  usage_count       INTEGER NOT NULL DEFAULT 0,
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL,
  deleted_at        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_vault_items_kind_updated ON vault_items(kind, updated_at DESC) WHERE deleted_at = '';
CREATE INDEX IF NOT EXISTS idx_vault_items_updated      ON vault_items(updated_at ASC);

CREATE TABLE IF NOT EXISTS vault_audit (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id    TEXT NOT NULL,
  item_title TEXT NOT NULL DEFAULT '',
  actor_kind TEXT NOT NULL DEFAULT '',
  actor_id   TEXT NOT NULL DEFAULT '',
  caller_cwd TEXT NOT NULL DEFAULT '',
  action     TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vault_audit_created ON vault_audit(created_at DESC, id DESC);
`

func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

const FixedWidthUTCFormat = "2006-01-02T15:04:05.000000000Z"

func formatFixedUTC(t time.Time) string {
	return t.UTC().Format(FixedWidthUTCFormat)
}

func NormalizeTimestampUTC(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return formatFixedUTC(t)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return formatFixedUTC(t)
	}
	return s
}

func randomIDSuffix(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sqliteDSN(dbPath string) (string, error) {
	if dbPath == ":memory:" {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)", nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)",
	}
	return u.String(), nil
}

func sqliteReadOnlyDSN(dbPath string) (string, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(33554432)",
	}
	return u.String(), nil
}

func openSQLiteReadOnly(dbPath string) (*sql.DB, error) {
	dsn, err := sqliteReadOnlyDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("build sqlite ro dsn for %s: %w", dbPath, err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite ro %s: %w", dbPath, err)
	}
	maxOpen := min(max(4, runtime.NumCPU()/3), 6)
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxOpen)
	db.SetConnMaxIdleTime(30 * time.Second)
	return db, nil
}

func openSQLite(dbPath string) (*sql.DB, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create state dir for %s: %w", dbPath, err)
		}
	}
	dsn, err := sqliteDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("build sqlite dsn for %s: %w", dbPath, err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %s: %w", dbPath, err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}
	if err := ensureMessagesMediaColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages.media_json: %w", err)
	}
	if err := ensureMessagesStageColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages.stage_json: %w", err)
	}
	if err := ensureMessagesCardColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages.card_json: %w", err)
	}
	if err := ensureRoutineRunsSlotKeyColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate routine_runs.slot_key: %w", err)
	}
	if err := ensureRoutineRunsHarnessColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate routine_runs.harness: %w", err)
	}
	if err := ensureBotTasksWorktreeColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate bot_tasks worktree columns: %w", err)
	}
	if err := ensureRipplesWorktreeColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate ripples worktree columns: %w", err)
	}
	if err := ensureMessagesSyncColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages sync columns: %w", err)
	}
	if err := ensureSessionsCacheColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sessions cache columns: %w", err)
	}
	if err := ensureMessagesCacheColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate messages cache columns: %w", err)
	}
	if err := ensureCacheWindowObservationBotIDColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate cache_window_observations.bot_id: %w", err)
	}
	if err := ensureContextRotationEvalColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate context_rotations eval columns: %w", err)
	}
	if err := ensureHarnessBindingColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate harness_bindings columns: %w", err)
	}
	if err := ensureMemoryDocsProjectColumn(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate memory_docs.project_id: %w", err)
	}
	if err := ensureAgentDeliveryColumns(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate agent_deliveries columns: %w", err)
	}
	if err := normalizeLegacyMessageTimestamps(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("normalize messages timestamps: %w", err)
	}
	if err := normalizeLegacyRoutineRunTimestamps(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("normalize routine_runs timestamps: %w", err)
	}
	if err := backfillHistoricalUserMessageBotReadAt(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("backfill historical user bot_read_at: %w", err)
	}
	if err := repairNonModelZeroCacheHitRate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("repair non-model cache_hit_rate: %w", err)
	}
	if err := repairUnmeasuredZeroCacheHitRate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("repair unmeasured cache_hit_rate: %w", err)
	}
	return db, nil
}

const (
	metaKeyMigrationMessagesNormTS               = "migration_messages_norm_ts_v1"
	metaKeyMigrationRoutinesNormTS               = "migration_routine_runs_norm_ts_v1"
	metaKeyMigrationBackfillReadAt               = "migration_backfill_bot_read_at_v1"
	metaKeyMigrationRepairNonModelCacheHitRate   = "migration_repair_non_model_cache_hit_rate_v1"
	metaKeyMigrationRepairUnmeasuredCacheHitRate = "migration_repair_unmeasured_zero_cache_hit_rate_v1"
)

func hasMetaMarker(db *sql.DB, key string) bool {
	var val string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = ? LIMIT 1`, key).Scan(&val); err != nil {
		return false
	}
	return val == "1"
}

func setMetaMarker(db *sql.DB, key string) error {
	_, err := db.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, key)
	return err
}

func tableHasAnyRow(db *sql.DB, table string) bool {
	var one int
	return db.QueryRow(`SELECT 1 FROM `+table+` LIMIT 1`).Scan(&one) == nil
}

func normalizeLegacyMessageTimestamps(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationMessagesNormTS) {
		return nil
	}
	if !tableHasAnyRow(db, "messages") {
		return nil
	}
	rows, err := db.Query(`
		SELECT id, created_at
		FROM messages
		WHERE LENGTH(created_at) != ? OR SUBSTR(created_at, 20, 1) != '.' OR SUBSTR(created_at, 30, 1) != 'Z'
	`, len(FixedWidthUTCFormat))
	if err != nil {
		return err
	}
	type msgTSRow struct {
		id        int64
		createdAt string
	}
	var updates []msgTSRow
	for rows.Next() {
		var r msgTSRow
		if err := rows.Scan(&r.id, &r.createdAt); err != nil {
			_ = rows.Close()
			return err
		}
		norm := NormalizeTimestampUTC(r.createdAt)
		if norm != r.createdAt {
			updates = append(updates, msgTSRow{id: r.id, createdAt: norm})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(updates) == 0 {
		return setMetaMarker(db, metaKeyMigrationMessagesNormTS)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE messages SET created_at = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, u := range updates {
		if _, err := stmt.Exec(u.createdAt, u.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationMessagesNormTS); err != nil {
		return err
	}
	return tx.Commit()
}

func normalizeLegacyRoutineRunTimestamps(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationRoutinesNormTS) {
		return nil
	}
	if !tableHasAnyRow(db, "routine_runs") {
		return nil
	}
	rows, err := db.Query(`
		SELECT id, started_at, finished_at
		FROM routine_runs
		WHERE LENGTH(started_at) != ? OR (finished_at != '' AND LENGTH(finished_at) != ?)
	`, len(FixedWidthUTCFormat), len(FixedWidthUTCFormat))
	if err != nil {
		return err
	}
	type tsRow struct {
		id, startedAt, finishedAt string
	}
	var updates []tsRow
	for rows.Next() {
		var r tsRow
		if err := rows.Scan(&r.id, &r.startedAt, &r.finishedAt); err != nil {
			_ = rows.Close()
			return err
		}
		ns := NormalizeTimestampUTC(r.startedAt)
		nf := NormalizeTimestampUTC(r.finishedAt)
		if ns != r.startedAt || nf != r.finishedAt {
			updates = append(updates, tsRow{id: r.id, startedAt: ns, finishedAt: nf})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(updates) == 0 {
		return setMetaMarker(db, metaKeyMigrationRoutinesNormTS)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE routine_runs SET started_at = ?, finished_at = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, u := range updates {
		if _, err := stmt.Exec(u.startedAt, u.finishedAt, u.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationRoutinesNormTS); err != nil {
		return err
	}
	return tx.Commit()
}

func backfillHistoricalUserMessageBotReadAt(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationBackfillReadAt) {
		return nil
	}
	if !tableHasAnyRow(db, "messages") && !tableHasAnyRow(db, "bot_task_events") {
		return nil
	}
	type userMsgRow struct {
		id        int64
		sessionID string
		botID     string
		createdAt string
	}
	rows, err := db.Query(`
		SELECT id, session_id, bot_id, created_at
		FROM messages
		WHERE role = 'user' AND bot_read_at = '' AND steered = 0
	`)
	if err != nil {
		return err
	}
	var unreadUsers []userMsgRow
	sessionSet := make(map[string]bool)
	for rows.Next() {
		var r userMsgRow
		if err := rows.Scan(&r.id, &r.sessionID, &r.botID, &r.createdAt); err != nil {
			_ = rows.Close()
			return err
		}
		r.createdAt = NormalizeTimestampUTC(r.createdAt)
		unreadUsers = append(unreadUsers, r)
		sessionSet[r.sessionID] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	type replyRow struct {
		id        int64
		createdAt string
	}
	type msgUpdate struct {
		id     int64
		readAt string
	}
	var msgUpdates []msgUpdate
	if len(unreadUsers) > 0 {
		repliesByKey := make(map[string][]replyRow, len(sessionSet))
		rRows, err := db.Query(`
			SELECT id, session_id, bot_id, created_at
			FROM messages
			WHERE role IN ('assistant', 'agent_reply', 'bot_out')
		`)
		if err != nil {
			return err
		}
		for rRows.Next() {
			var (
				id        int64
				sid, bid  string
				createdAt string
			)
			if err := rRows.Scan(&id, &sid, &bid, &createdAt); err != nil {
				_ = rRows.Close()
				return err
			}
			if !sessionSet[sid] {
				continue
			}
			key := sid + "\x00" + bid
			repliesByKey[key] = append(repliesByKey[key], replyRow{
				id:        id,
				createdAt: NormalizeTimestampUTC(createdAt),
			})
		}
		if err := rRows.Err(); err != nil {
			_ = rRows.Close()
			return err
		}
		_ = rRows.Close()

		for _, u := range unreadUsers {
			reps := repliesByKey[u.sessionID+"\x00"+u.botID]
			earliest := ""
			for _, rep := range reps {
				if rep.createdAt > u.createdAt || (rep.createdAt == u.createdAt && rep.id > u.id) {
					if earliest == "" || rep.createdAt < earliest {
						earliest = rep.createdAt
					}
				}
			}
			if earliest != "" {
				msgUpdates = append(msgUpdates, msgUpdate{id: u.id, readAt: earliest})
			}
		}
	}

	type taskEvUpdate struct {
		seq         int64
		payloadJSON string
	}
	var taskUpdates []taskEvUpdate
	type taskMsgEvent struct {
		seq        int64
		taskID     string
		createdAt  string
		role       string
		hasBotRead bool
		payloadMap map[string]any
	}
	tRows, err := db.Query(`
		SELECT seq, task_id, payload_json, created_at
		FROM bot_task_events
		WHERE event_type = 'message'
		ORDER BY task_id, seq ASC
	`)
	if err != nil {
		return err
	}
	taskEventsByID := make(map[string][]taskMsgEvent)
	for tRows.Next() {
		var (
			seq         int64
			taskID      string
			payloadJSON string
			createdAt   string
		)
		if err := tRows.Scan(&seq, &taskID, &payloadJSON, &createdAt); err != nil {
			_ = tRows.Close()
			return err
		}
		var payloadMap map[string]any
		if json.Unmarshal([]byte(payloadJSON), &payloadMap) != nil || payloadMap == nil {
			continue
		}
		role, _ := payloadMap["role"].(string)
		if role != "user" && role != "assistant" {
			continue
		}
		existingRead, _ := payloadMap["botReadAt"].(string)
		taskEventsByID[taskID] = append(taskEventsByID[taskID], taskMsgEvent{
			seq:        seq,
			taskID:     taskID,
			createdAt:  NormalizeTimestampUTC(createdAt),
			role:       role,
			hasBotRead: strings.TrimSpace(existingRead) != "",
			payloadMap: payloadMap,
		})
	}
	if err := tRows.Err(); err != nil {
		_ = tRows.Close()
		return err
	}
	_ = tRows.Close()
	for _, evs := range taskEventsByID {
		for i := range evs {
			if evs[i].role != "user" || evs[i].hasBotRead {
				continue
			}
			replyAt := ""
			for j := i + 1; j < len(evs); j++ {
				if evs[j].role == "assistant" {
					replyAt = evs[j].createdAt
					break
				}
			}
			if replyAt == "" {
				continue
			}
			evs[i].payloadMap["botReadAt"] = replyAt
			raw, mErr := json.Marshal(evs[i].payloadMap)
			if mErr != nil {
				continue
			}
			taskUpdates = append(taskUpdates, taskEvUpdate{seq: evs[i].seq, payloadJSON: string(raw)})
		}
	}

	if len(msgUpdates) == 0 && len(taskUpdates) == 0 {
		return setMetaMarker(db, metaKeyMigrationBackfillReadAt)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, u := range msgUpdates {
		if _, err := tx.Exec(`UPDATE messages SET bot_read_at = ? WHERE id = ? AND bot_read_at = ''`, u.readAt, u.id); err != nil {
			return err
		}
	}
	for _, u := range taskUpdates {
		if _, err := tx.Exec(`UPDATE bot_task_events SET payload_json = ? WHERE seq = ?`, u.payloadJSON, u.seq); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationBackfillReadAt); err != nil {
		return err
	}
	return tx.Commit()
}

func repairNonModelZeroCacheHitRate(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationRepairNonModelCacheHitRate) {
		return nil
	}
	if !tableHasAnyRow(db, "messages") {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		UPDATE messages
		SET cache_hit_rate = -1
		WHERE cache_hit_rate = 0
		  AND input_tokens = 0
		  AND cache_read_tokens = 0
		  AND cache_write_tokens = 0
		  AND context_tokens = 0
		  AND role NOT IN ('assistant', 'internal', 'bot_out', 'agent_reply')
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationRepairNonModelCacheHitRate); err != nil {
		return err
	}
	return tx.Commit()
}

func repairUnmeasuredZeroCacheHitRate(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationRepairUnmeasuredCacheHitRate) {
		return nil
	}
	if !tableHasAnyRow(db, "messages") {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		UPDATE messages
		SET cache_hit_rate = -1
		WHERE cache_hit_rate = 0
		  AND cache_read_tokens = 0
		  AND cache_write_tokens = 0
		  AND context_tokens = 0
		  AND first_step_context_tokens = 0
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationRepairUnmeasuredCacheHitRate); err != nil {
		return err
	}
	return tx.Commit()
}

func ensureSessionsCacheColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		ddl  string
	}{
		{"last_cache_read_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"last_cache_write_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"last_context_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"last_context_window_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"last_cache_touch_at", `TEXT NOT NULL DEFAULT ''`},
		{"last_cache_ttl_sec", `INTEGER NOT NULL DEFAULT 0`},
		{"provider", `TEXT NOT NULL DEFAULT ''`},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN ` + col.name + ` ` + col.ddl); err != nil {
			return err
		}
	}
	return nil
}

func ensureMessagesCacheColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(messages)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		ddl  string
	}{
		{"cache_read_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"cache_write_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"context_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"first_step_context_tokens", `INTEGER NOT NULL DEFAULT 0`},
		{"cache_hit_rate", `REAL NOT NULL DEFAULT -1`},
		{"rotation_json", `TEXT NOT NULL DEFAULT ''`},
		{"reply_to_json", `TEXT NOT NULL DEFAULT ''`},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN ` + col.name + ` ` + col.ddl); err != nil {
			return err
		}
	}
	return nil
}

func ensureCacheWindowObservationBotIDColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(cache_window_observations)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !existing["bot_id"] {
		if _, err := db.Exec(`ALTER TABLE cache_window_observations ADD COLUMN bot_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !existing["session_id"] {
		if _, err := db.Exec(`ALTER TABLE cache_window_observations ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_cache_window_obs_bot_created ON cache_window_observations(bot_id, created_at DESC)`)
	return err
}

func ensureContextRotationEvalColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(context_rotations)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		def  string
	}{
		{"ttl_source", `TEXT NOT NULL DEFAULT ''`},
		{"warm_hit", `INTEGER NOT NULL DEFAULT -1`},
		{"recalled_after", `INTEGER NOT NULL DEFAULT 0`},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE context_rotations ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
			return err
		}
	}
	return nil
}

func ensureBotTasksWorktreeColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(bot_tasks)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		def  string
	}{
		{"workspace_id", "TEXT NOT NULL DEFAULT ''"},
		{"isolation", "TEXT NOT NULL DEFAULT ''"},
		{"worktree_branch", "TEXT NOT NULL DEFAULT ''"},
		{"worktree_path", "TEXT NOT NULL DEFAULT ''"},
		{"checkpoint_ref", "TEXT NOT NULL DEFAULT ''"},
		{"base_ref", "TEXT NOT NULL DEFAULT ''"},
		{"ripple_id", "TEXT NOT NULL DEFAULT ''"},
		{"alias", "TEXT NOT NULL DEFAULT ''"},
		{"role", "TEXT NOT NULL DEFAULT ''"},
		{"group_name", "TEXT NOT NULL DEFAULT ''"},
		{"last_read_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"forked_from", "TEXT NOT NULL DEFAULT ''"},
		{"dispatch_seq", "INTEGER NOT NULL DEFAULT 0"},
		{"reply_to_bot_id", "TEXT NOT NULL DEFAULT ''"},
		{"reply_delivery", "TEXT NOT NULL DEFAULT ''"},
		{"project_id", "TEXT NOT NULL DEFAULT ''"},
		{"last_context_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"last_context_window_tokens", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE bot_tasks ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_bot_tasks_ripple ON bot_tasks(ripple_id, created_at ASC)`); err != nil {
		return err
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_bot_tasks_worktree ON bot_tasks(bot_id, status) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != ''`)
	return err
}

func ensureHarnessBindingColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(harness_bindings)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		def  string
	}{
		{"last_provider", "TEXT NOT NULL DEFAULT ''"},
		{"last_context_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"last_context_window_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"last_cache_ttl_sec", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE harness_bindings ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
			return err
		}
	}
	return nil
}

func ensureMemoryDocsProjectColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(memory_docs)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	hasProjectID := false
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "project_id" {
			hasProjectID = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasProjectID {
		if _, err := db.Exec(`ALTER TABLE memory_docs ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_memory_docs_project ON memory_docs(scope, project_id, status)`)
	return err
}

func ensureRipplesWorktreeColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(ripples)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		def  string
	}{
		{"workdir", "TEXT NOT NULL DEFAULT ''"},
		{"device_id", "TEXT NOT NULL DEFAULT ''"},
		{"project_id", "TEXT NOT NULL DEFAULT ''"},
		{"workspace_id", "TEXT NOT NULL DEFAULT ''"},
		{"repo_root", "TEXT NOT NULL DEFAULT ''"},
		{"target_branch", "TEXT NOT NULL DEFAULT ''"},
		{"target_worktree_path", "TEXT NOT NULL DEFAULT ''"},
		{"setup_cmd", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ripples ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
			return err
		}
	}
	return nil
}

func ensureAgentDeliveryColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(agent_deliveries)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cols := []struct {
		name string
		def  string
	}{
		{"priority", "INTEGER NOT NULL DEFAULT 20"},
		{"mode", "TEXT NOT NULL DEFAULT 'queue'"},
	}
	for _, col := range cols {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE agent_deliveries ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_agent_deliveries_target_prio ON agent_deliveries(target_kind, target_id, status, priority, id)`)
	return err
}

func ensureRoutineRunsSlotKeyColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(routine_runs)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	hasSlotKey := false
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "slot_key" {
			hasSlotKey = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasSlotKey {
		if _, err = db.Exec(`ALTER TABLE routine_runs ADD COLUMN slot_key TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_routine_runs_slot_key ON routine_runs(slot_key)`)
	return err
}

func ensureRoutineRunsHarnessColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(routine_runs)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	hasHarness := false
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "harness" {
			hasHarness = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if hasHarness {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE routine_runs ADD COLUMN harness TEXT NOT NULL DEFAULT ''`)
	return err
}

func ensureMessagesMediaColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(messages)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "media_json" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE messages ADD COLUMN media_json TEXT NOT NULL DEFAULT '[]'`)
	return err
}

func ensureMessagesStageColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(messages)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "stage_json" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE messages ADD COLUMN stage_json TEXT NOT NULL DEFAULT ''`)
	return err
}

func ensureMessagesCardColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(messages)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "card_json" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE messages ADD COLUMN card_json TEXT NOT NULL DEFAULT ''`)
	return err
}

func newSessionID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("ses_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b))
}

func (s *Store) newMessageUID() string {
	n := s.seq.Add(1)
	return fmt.Sprintf("msg_%d_%d_%s", time.Now().UTC().UnixMilli(), n, randomIDSuffix(4))
}

func roundCost(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func firstLineSummary(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	return truncateRunes(s, max)
}

func (s *Store) migrateLegacyIfNeeded() error {
	var done string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'legacy_imported'`).Scan(&done)
	if err == nil && done == "1" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	type legacySession struct {
		SessionID    string  `json:"sessionId"`
		CreatedAt    string  `json:"createdAt"`
		LastActiveAt string  `json:"lastActiveAt"`
		TurnCount    int     `json:"turnCount"`
		TotalCostUSD float64 `json:"totalCostUsd"`
	}
	legacySessions := map[string]legacySession{}
	if s.legacySessionsPath != "" {
		if raw, err := os.ReadFile(s.legacySessionsPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			_ = json.Unmarshal(raw, &legacySessions)
		}
	}

	legacyMsgsByBot := map[string][]ChatMessage{}
	if s.legacyMessagesDir != "" {
		entries, err := os.ReadDir(s.legacyMessagesDir)
		if err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") {
					continue
				}
				botID := strings.TrimSuffix(ent.Name(), ".jsonl")
				msgs := readLegacyJSONL(filepath.Join(s.legacyMessagesDir, ent.Name()), botID)
				if len(msgs) > 0 {
					legacyMsgsByBot[botID] = msgs
				}
			}
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	botSet := map[string]bool{}
	for botID := range legacySessions {
		botSet[botID] = true
	}
	for botID := range legacyMsgsByBot {
		botSet[botID] = true
	}

	botIDs := make([]string, 0, len(botSet))
	for botID := range botSet {
		botIDs = append(botIDs, botID)
	}
	sort.Strings(botIDs)

	now := time.Now().UTC().Format(time.RFC3339)
	for _, botID := range botIDs {
		msgs := legacyMsgsByBot[botID]
		activeRec, hasActive := legacySessions[botID]

		if len(msgs) == 0 && hasActive {
			id := newSessionID()
			createdAt := nonEmpty(activeRec.CreatedAt, now)
			lastAt := nonEmpty(activeRec.LastActiveAt, createdAt)
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
				VALUES (?, ?, ?, '', '', 'active', '', ?, ?, ?, ?, '')
			`, id, botID, activeRec.SessionID, activeRec.TurnCount, roundCost(activeRec.TotalCostUSD), createdAt, lastAt); err != nil {
				return err
			}
			continue
		}

		segments := splitLegacySegments(msgs)
		activeClaimed := false
		for idx, seg := range segments {
			isLast := idx == len(segments)-1
			runtimeID := seg.runtimeSessionID
			if runtimeID == "" && isLast && hasActive {
				runtimeID = activeRec.SessionID
			}
			hubID := fmt.Sprintf("ses_legacy_%s_%d_%d", botID, time.Now().UTC().UnixMilli(), idx+1)

			status := "superseded"
			lastErr := ""
			hasResetMarker := false
			for _, m := range seg.msgs {
				if m.Role == "system" && (strings.HasPrefix(m.Text, "Session reset") || strings.HasPrefix(m.Text, "Session 已重置")) { // i18n:allow-cjk
					hasResetMarker = true
				}
				if m.Role == "system" && m.From == "error" {
					lastErr = m.Text
				}
			}

			if isLast && hasActive && !hasResetMarker && (activeRec.SessionID == "" || runtimeID == "" || activeRec.SessionID == runtimeID) {
				status = "active"
				activeClaimed = true
			} else if hasResetMarker {
				status = "reset"
			} else if lastErr != "" {
				status = "error"
			}

			createdAt := seg.msgs[0].CreatedAt
			if createdAt == "" {
				createdAt = now
			}
			lastAt := seg.msgs[len(seg.msgs)-1].CreatedAt
			if lastAt == "" {
				lastAt = createdAt
			}
			endedAt := ""
			if status != "active" {
				endedAt = lastAt
			}

			title := ""
			turn := 0
			var totalCost float64
			for i := range seg.msgs {
				m := &seg.msgs[i]
				if m.Role == "user" || (m.Role == "bot_in" && m.From != "" && !strings.HasPrefix(m.From, "bot:") || m.Role == "bot_in") {
					if m.Role == "user" || (m.Role == "bot_in" && m.To == "") {
						turn++
						if title == "" {
							title = firstLineSummary(m.Text, 120)
						}
					}
				} else if turn == 0 {
					turn = 1
				}
				totalCost += m.CostUSD
			}
			if status == "active" && activeRec.TurnCount > turn {
				turn = activeRec.TurnCount
			}
			if status == "active" && activeRec.TotalCostUSD > totalCost {
				totalCost = activeRec.TotalCostUSD
			}
			if status == "active" && activeRec.CreatedAt != "" {
				createdAt = activeRec.CreatedAt
			}
			if status == "active" && activeRec.LastActiveAt != "" {
				lastAt = activeRec.LastActiveAt
			}

			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, last_error, handoff_note, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
				VALUES (?, ?, ?, '', '', ?, ?, ?, '', ?, ?, ?, ?, ?)
			`, hubID, botID, runtimeID, status, title, lastErr, turn, roundCost(totalCost), createdAt, lastAt, endedAt); err != nil {
				return err
			}

			curTurn := 0
			for _, m := range seg.msgs {
				if m.Role == "user" || (m.Role == "bot_in" && m.To == "") {
					curTurn++
				} else if curTurn == 0 {
					curTurn = 1
				}
				uid := m.ID
				if uid == "" {
					uid = s.newMessageUID()
				}
				mCreated := nonEmpty(m.CreatedAt, createdAt)
				toolsJSON := "[]"
				if len(m.Tools) > 0 {
					if b, err := json.Marshal(m.Tools); err == nil {
						toolsJSON = string(b)
					}
				}
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, tools_json, duration_ms, cost_usd, input_tokens, output_tokens, created_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				`, uid, hubID, botID, curTurn, m.Role, m.From, m.To, m.Text, toolsJSON, m.DurationMs, m.CostUSD, m.InputTokens, m.OutputTokens, mCreated); err != nil {
					return err
				}
			}
		}

		if hasActive && !activeClaimed {
			id := newSessionID()
			createdAt := nonEmpty(activeRec.CreatedAt, now)
			lastAt := nonEmpty(activeRec.LastActiveAt, createdAt)
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
				VALUES (?, ?, ?, '', '', 'active', '', ?, ?, ?, ?, '')
			`, id, botID, activeRec.SessionID, activeRec.TurnCount, roundCost(activeRec.TotalCostUSD), createdAt, lastAt); err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('legacy_imported', '1')`); err != nil {
		return err
	}
	return tx.Commit()
}

type legacySegment struct {
	runtimeSessionID string
	msgs             []ChatMessage
}

func splitLegacySegments(msgs []ChatMessage) []legacySegment {
	var out []legacySegment
	var cur []ChatMessage
	curRuntime := ""

	flush := func() {
		if len(cur) == 0 {
			return
		}
		out = append(out, legacySegment{runtimeSessionID: curRuntime, msgs: cur})
		cur = nil
		curRuntime = ""
	}

	for _, m := range msgs {
		msgRuntime := strings.TrimSpace(m.SessionID)
		isReset := m.Role == "system" && (strings.HasPrefix(m.Text, "Session reset") || strings.HasPrefix(m.Text, "Session 已重置")) // i18n:allow-cjk
		if isReset && msgRuntime == "" {
			if match := legacyResetSessionRe.FindStringSubmatch(m.Text); len(match) == 2 {
				msgRuntime = strings.TrimSpace(match[1])
			}
		}
		if msgRuntime != "" && curRuntime != "" && msgRuntime != curRuntime {
			if !isReset {
				flush()
			}
		}
		cur = append(cur, m)
		if msgRuntime != "" && curRuntime == "" {
			curRuntime = msgRuntime
		}
		if isReset {
			flush()
		}
	}
	flush()
	return out
}

func readLegacyJSONL(path, botID string) []ChatMessage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var all []ChatMessage
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var m ChatMessage
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.BotID == "" {
			m.BotID = botID
		}
		all = append(all, m)
	}
	return all
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		escaped := strings.ReplaceAll(f, `"`, `""`)
		parts = append(parts, `"`+escaped+`"`)
	}
	return strings.Join(parts, " AND ")
}

func canUseTrigramFTS(query string) bool {
	fields := strings.Fields(strings.TrimSpace(query))
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if utf8.RuneCountInString(f) < 3 {
			return false
		}
	}
	return true
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func decodeToolsJSON(raw string) []string {
	if raw == "" || raw == "[]" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

func scanSessionRow(scanner interface{ Scan(...any) error }) (SessionRecord, error) {
	var rec SessionRecord
	var hubID, runtimeID string
	err := scanner.Scan(
		&hubID,
		&rec.BotID,
		&runtimeID,
		&rec.Harness,
		&rec.Provider,
		&rec.Model,
		&rec.Status,
		&rec.Title,
		&rec.LastError,
		&rec.HandoffNote,
		&rec.TurnCount,
		&rec.TotalCostUSD,
		&rec.LastInputTokens,
		&rec.LastCacheReadTokens,
		&rec.LastCacheWriteTokens,
		&rec.LastContextTokens,
		&rec.LastContextWindowTokens,
		&rec.LastCacheTouchAt,
		&rec.LastCacheTTLSec,
		&rec.CreatedAt,
		&rec.LastActiveAt,
		&rec.EndedAt,
	)
	if err != nil {
		return SessionRecord{}, err
	}
	rec.ID = hubID
	rec.RuntimeSessionID = runtimeID
	rec.SessionID = nonEmpty(runtimeID, hubID)
	return rec, nil
}

func toSummary(rec SessionRecord) SessionSummary {
	return SessionSummary{
		SessionID:               rec.ID,
		RuntimeSessionID:        rec.RuntimeSessionID,
		BotID:                   rec.BotID,
		Harness:                 rec.Harness,
		Provider:                rec.Provider,
		Model:                   rec.Model,
		Status:                  rec.Status,
		Title:                   rec.Title,
		LastError:               rec.LastError,
		HandoffNote:             rec.HandoffNote,
		TurnCount:               rec.TurnCount,
		TotalCostUSD:            rec.TotalCostUSD,
		LastInputTokens:         rec.LastInputTokens,
		LastCacheReadTokens:     rec.LastCacheReadTokens,
		LastCacheWriteTokens:    rec.LastCacheWriteTokens,
		LastContextTokens:       rec.LastContextTokens,
		LastContextWindowTokens: rec.LastContextWindowTokens,
		LastCacheTouchAt:        rec.LastCacheTouchAt,
		CreatedAt:               rec.CreatedAt,
		LastActiveAt:            rec.LastActiveAt,
		EndedAt:                 rec.EndedAt,
	}
}

func scanMessageRow(scanner interface{ Scan(...any) error }) (ChatMessage, error) {
	var m ChatMessage
	var mediaJSON string
	var stageJSON string
	var cardJSON string
	var toolsJSON string
	var cacheHitRate float64
	var rotationJSON string
	var replyToJSON string
	var steeredInt int
	err := scanner.Scan(
		&m.ID,
		&m.SessionID,
		&m.BotID,
		&m.Turn,
		&m.Role,
		&m.From,
		&m.To,
		&m.Text,
		&mediaJSON,
		&stageJSON,
		&cardJSON,
		&toolsJSON,
		&m.DurationMs,
		&m.CostUSD,
		&m.InputTokens,
		&m.OutputTokens,
		&m.CacheReadTokens,
		&m.CacheWriteTokens,
		&m.ContextTokens,
		&m.FirstStepContextTokens,
		&cacheHitRate,
		&rotationJSON,
		&replyToJSON,
		&m.ClientMsgID,
		&m.OriginHost,
		&steeredInt,
		&m.BotReadAt,
		&m.CreatedAt,
	)
	if err != nil {
		return ChatMessage{}, err
	}
	m.Steered = steeredInt != 0
	m.Media = decodeMediaJSON(mediaJSON)
	m.Stage = decodeStageJSON(stageJSON)
	m.Card = decodeCardJSON(cardJSON)
	m.Tools = decodeToolsJSON(toolsJSON)
	if cacheHitRate >= 0 {
		v := cacheHitRate
		m.CacheHitRate = &v
	}
	m.Rotation = decodeRotationJSON(rotationJSON)
	m.ReplyTo = decodeReplyToJSON(replyToJSON)
	return m, nil
}

func decodeReplyToJSON(raw string) *MessageReplyTo {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out MessageReplyTo
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	if strings.TrimSpace(out.MessageID) == "" {
		return nil
	}
	return &out
}

func decodeRotationJSON(raw string) *ContextRotationRecord {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out ContextRotationRecord
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return &out
}

func decodeMediaJSON(raw string) []MessageMedia {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []MessageMedia
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func decodeStageJSON(raw string) *StageRef {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out StageRef
	if err := json.Unmarshal([]byte(raw), &out); err != nil || strings.TrimSpace(out.Kind) == "" {
		return nil
	}
	return &out
}

func decodeCardJSON(raw string) *ChatCard {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out ChatCard
	if err := json.Unmarshal([]byte(raw), &out); err != nil || strings.TrimSpace(out.Title) == "" {
		return nil
	}
	return &out
}

func (s *Store) UpsertBotLatestStage(botID string, ref StageRef) error {
	if s == nil || s.db == nil || strings.TrimSpace(botID) == "" {
		return nil
	}
	b, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	now := ref.CreatedAt
	if now == "" {
		now = formatFixedUTC(time.Now())
	}
	_, err = s.db.Exec(`
		INSERT INTO bot_stage_latest(bot_id, stage_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET stage_json = excluded.stage_json, updated_at = excluded.updated_at
	`, botID, string(b), now)
	return err
}

func (s *Store) GetBotLatestStage(botID string) (*StageRef, bool) {
	if s == nil || s.reader() == nil || strings.TrimSpace(botID) == "" {
		return nil, false
	}
	var raw string
	if err := s.reader().QueryRow(`SELECT stage_json FROM bot_stage_latest WHERE bot_id = ? LIMIT 1`, botID).Scan(&raw); err != nil {
		return nil, false
	}
	ref := decodeStageJSON(raw)
	if ref == nil {
		return nil, false
	}
	return ref, true
}

func (s *Store) DeleteBotLatestStage(botID string) error {
	if s == nil || s.db == nil || strings.TrimSpace(botID) == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM bot_stage_latest WHERE bot_id = ?`, botID)
	return err
}

func isValidMsgRowID(id string) (int64, bool) {
	if !strings.HasPrefix(id, "row_") {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "row_"), 10, 64)
	return n, err == nil
}

func containsCaseInsensitive(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

func buildSnippetExcerpt(text, query string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	lowerClean := strings.ToLower(clean)
	lowerQ := strings.ToLower(strings.TrimSpace(query))
	if lowerQ != "" {
		if byteIdx := strings.Index(lowerClean, lowerQ); byteIdx >= 0 {
			runeIdx := utf8.RuneCountInString(lowerClean[:byteIdx])
			half := maxRunes / 2
			start := runeIdx - half
			if start < 0 {
				start = 0
			}
			end := start + maxRunes
			if end > len(runes) {
				end = len(runes)
				start = end - maxRunes
				if start < 0 {
					start = 0
				}
			}
			prefix := ""
			suffix := ""
			if start > 0 {
				prefix = "…"
			}
			if end < len(runes) {
				suffix = "…"
			}
			return prefix + string(runes[start:end]) + suffix
		}
	}
	return string(runes[:maxRunes-1]) + "…"
}

func truncateMessageText(m *ChatMessage, maxChars int) {
	if maxChars <= 0 {
		return
	}
	r := []rune(m.Text)
	if len(r) <= maxChars {
		return
	}
	omitted := len(r) - maxChars
	m.Text = string(r[:maxChars]) + fmt.Sprintf("\n[...truncated %d chars, messageId=%s]", omitted, m.ID)
}
