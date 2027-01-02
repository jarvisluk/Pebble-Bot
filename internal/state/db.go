package state

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

var (
	ErrSessionNotFound = errors.New("session not found")
)

// extractLegacyResetSessionID matches `(?:旧 Session:|previous:)\s*([^\s）)]+)`
// without regexp overhead.
func extractLegacyResetSessionID(text string) string {
	const (
		cjkPrefix = "旧 Session:" // i18n:allow-cjk
		enPrefix  = "previous:"
	)
	idxCJK := strings.Index(text, cjkPrefix)
	idxEN := strings.Index(text, enPrefix)
	start := -1
	switch {
	case idxCJK >= 0 && (idxEN < 0 || idxCJK < idxEN):
		start = idxCJK + len(cjkPrefix)
	case idxEN >= 0:
		start = idxEN + len(enPrefix)
	default:
		return ""
	}
	i := start
	for i < len(text) {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' {
			i++
			continue
		}
		break
	}
	valStart := i
	for i < len(text) {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' || c == ')' {
			break
		}
		if c >= utf8.RuneSelf {
			r, sz := utf8.DecodeRuneInString(text[i:])
			if r == '）' { // i18n:allow-cjk
				break
			}
			i += sz
			continue
		}
		i++
	}
	if i == valStart {
		return ""
	}
	return text[valStart:i]
}

const defaultRecallMaxChars = 2000
// Phase 1: Pure table & FTS virtual table DDL.
// NEVER place CREATE [UNIQUE] INDEX or CREATE TRIGGER statements here — they
// belong in schemaIndexesSQL / schemaTriggersSQL (Phase 3) so additive column
// migrations in ensureSchemaMigrations (Phase 2) always run first on legacy DBs.
const schemaTablesSQL = `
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
  owner_host                 TEXT NOT NULL DEFAULT '',
  parent_session_id          TEXT NOT NULL DEFAULT '',
  branch_from_msg_uid        TEXT NOT NULL DEFAULT '',
  created_at              TEXT NOT NULL,
  last_active_at          TEXT NOT NULL,
  ended_at                TEXT NOT NULL DEFAULT ''
);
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
  next_steps_json    TEXT NOT NULL DEFAULT '',
  tools_json         TEXT NOT NULL DEFAULT '[]',
  duration_ms        INTEGER NOT NULL DEFAULT 0,
  generation_duration_ms INTEGER NOT NULL DEFAULT 0,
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
  forwarded_from_json TEXT NOT NULL DEFAULT '',
  model_fallback_json TEXT NOT NULL DEFAULT '',
  notice_json        TEXT NOT NULL DEFAULT '',
  steered            INTEGER NOT NULL DEFAULT 0,
  bot_read_at        TEXT NOT NULL DEFAULT '',
  cold_reason        TEXT NOT NULL DEFAULT '',
  task_id            TEXT NOT NULL DEFAULT '',
  interrupted_reason TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
  text,
  content='messages',
  content_rowid='id',
  tokenize='trigram'
);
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
  model_fallback_json TEXT NOT NULL DEFAULT '',
  notice_json        TEXT NOT NULL DEFAULT '',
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
CREATE TABLE IF NOT EXISTS routine_failure_state (
  bot_id               TEXT NOT NULL,
  routine_id           TEXT NOT NULL,
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  first_failed_at      TEXT NOT NULL DEFAULT '',
  last_failed_at       TEXT NOT NULL DEFAULT '',
  last_error_sig       TEXT NOT NULL DEFAULT '',
  last_escalated_count INTEGER NOT NULL DEFAULT 0,
  last_escalated_at    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (bot_id, routine_id)
);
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
  sha256         TEXT NOT NULL DEFAULT '',
  explicit       INTEGER NOT NULL DEFAULT 0,
  evidence_count INTEGER NOT NULL DEFAULT 0,
  last_confirmed_at TEXT NOT NULL DEFAULT '',
  meta_v         INTEGER NOT NULL DEFAULT 0
);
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
  target_branch      TEXT NOT NULL DEFAULT '',
  land_to_main       INTEGER NOT NULL DEFAULT 0,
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
  injected_at        TEXT NOT NULL DEFAULT '',
  last_progress_at   TEXT NOT NULL DEFAULT '',
  current_action     TEXT NOT NULL DEFAULT '',
  stalled_at         TEXT NOT NULL DEFAULT '',
  stall_alert_card_id TEXT NOT NULL DEFAULT '',
  recovery_state     TEXT NOT NULL DEFAULT '',
  recovery_summary   TEXT NOT NULL DEFAULT '',
  permission_clamp_json TEXT NOT NULL DEFAULT '',
  status_reason_json TEXT NOT NULL DEFAULT '',
  timeout_sec        INTEGER NOT NULL DEFAULT 0,
  origin_host        TEXT NOT NULL DEFAULT '',
  updated_at         TEXT NOT NULL DEFAULT '',
  stall_meta_json    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS bot_task_events (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id      TEXT NOT NULL,
  bot_id       TEXT NOT NULL,
  event_type   TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  created_at   TEXT NOT NULL
);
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
  base_ref             TEXT NOT NULL DEFAULT '',
  target_branch        TEXT NOT NULL DEFAULT '',
  target_worktree_path TEXT NOT NULL DEFAULT '',
  land_to_main         INTEGER NOT NULL DEFAULT 0,
  setup_cmd            TEXT NOT NULL DEFAULT '',
  coordinator_read_seq INTEGER NOT NULL DEFAULT 0,
  max_turns            INTEGER NOT NULL DEFAULT 80,
  total_turns          INTEGER NOT NULL DEFAULT 0,
  total_cost_usd       REAL NOT NULL DEFAULT 0,
  stall_timeout_sec    INTEGER NOT NULL DEFAULT 60,
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL,
  finished_at          TEXT NOT NULL DEFAULT '',
  origin_host          TEXT NOT NULL DEFAULT ''
);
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
  created_at       TEXT NOT NULL,
  origin_host      TEXT NOT NULL DEFAULT '',
  post_uid         TEXT NOT NULL DEFAULT ''
);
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
  winner_host   TEXT NOT NULL DEFAULT '',
  conflict_host TEXT NOT NULL DEFAULT '',
  winner_sha    TEXT NOT NULL DEFAULT '',
  conflict_sha  TEXT NOT NULL DEFAULT '',
  conflict_path TEXT NOT NULL DEFAULT '',
  status        TEXT NOT NULL DEFAULT 'unresolved',
  resolution    TEXT NOT NULL DEFAULT '',
  resolved_by   TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  resolved_at   TEXT NOT NULL DEFAULT ''
);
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
  rotate_decision    TEXT NOT NULL DEFAULT '',
  source_key         TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL
);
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
  host_id                    TEXT NOT NULL DEFAULT '',
  injected_project_target    TEXT NOT NULL DEFAULT '',
  injected_project_digest    TEXT NOT NULL DEFAULT '',
  injected_projects_digest   TEXT NOT NULL DEFAULT '',
  focused_project_target     TEXT NOT NULL DEFAULT '',
  injected_agents_digest     TEXT NOT NULL DEFAULT '',
  injected_project_mem_digest TEXT NOT NULL DEFAULT '',
  injected_platform_digest   TEXT NOT NULL DEFAULT '',
  last_cold_reason           TEXT NOT NULL DEFAULT '',
  last_compact_turn          INTEGER NOT NULL DEFAULT 0,
  last_compact_at            TEXT NOT NULL DEFAULT '',
  last_compact_after_tokens  INTEGER NOT NULL DEFAULT 0,
  compact_failures           INTEGER NOT NULL DEFAULT 0,
  compact_low_gain           INTEGER NOT NULL DEFAULT 0,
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
CREATE TABLE IF NOT EXISTS trashed_bots (
  id           TEXT PRIMARY KEY,
  bot_json     TEXT NOT NULL,
  instructions TEXT NOT NULL DEFAULT '',
  deleted_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  deleted_by   TEXT NOT NULL DEFAULT ''
);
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
CREATE TABLE IF NOT EXISTS vault_items (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, subkind TEXT NOT NULL DEFAULT '', title TEXT NOT NULL, subtitle TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', hosts_json TEXT NOT NULL DEFAULT '[]', username TEXT NOT NULL DEFAULT '', env_keys_json TEXT NOT NULL DEFAULT '[]', ssh_public_key TEXT NOT NULL DEFAULT '', ssh_fingerprint TEXT NOT NULL DEFAULT '', ssh_algorithm TEXT NOT NULL DEFAULT '', ssh_host TEXT NOT NULL DEFAULT '', ssh_port INTEGER NOT NULL DEFAULT 0, target_node_id TEXT NOT NULL DEFAULT '', tags_json TEXT NOT NULL DEFAULT '[]', auto_approve INTEGER NOT NULL DEFAULT 1, allowed_bots_json TEXT NOT NULL DEFAULT '[]', has_totp INTEGER NOT NULL DEFAULT 0, has_note INTEGER NOT NULL DEFAULT 0, key_id TEXT NOT NULL, salt_hex TEXT NOT NULL, nonce_hex TEXT NOT NULL, ciphertext_b64 TEXT NOT NULL, origin_host TEXT NOT NULL DEFAULT '', origin_peer_id TEXT NOT NULL DEFAULT '', pq_sig_json TEXT NOT NULL DEFAULT '', last_used_at TEXT NOT NULL DEFAULT '', last_used_by TEXT NOT NULL DEFAULT '', usage_count INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS vault_audit (
  id INTEGER PRIMARY KEY AUTOINCREMENT, item_id TEXT NOT NULL, item_title TEXT NOT NULL DEFAULT '', actor_kind TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL DEFAULT '', caller_cwd TEXT NOT NULL DEFAULT '', action TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bot_scoped_tokens (
  bot_id     TEXT PRIMARY KEY,
  token      TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS turn_outbox (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  kind       TEXT NOT NULL,
  bot_id     TEXT NOT NULL,
  session_id TEXT NOT NULL,
  payload    TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bot_host_affinity (
  bot_id      TEXT PRIMARY KEY,
  host_id     TEXT NOT NULL DEFAULT '',
  last_run_at TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL DEFAULT '',
  updated_at  TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS deferred_wakeups (
  id                 TEXT PRIMARY KEY,
  target_kind        TEXT NOT NULL,
  target_id          TEXT NOT NULL,
  wait_targets_json  TEXT NOT NULL DEFAULT '[]',
  wait_mode          TEXT NOT NULL DEFAULT 'all',
  fire_at            TEXT NOT NULL DEFAULT '',
  timeout_at         TEXT NOT NULL DEFAULT '',
  prompt             TEXT NOT NULL DEFAULT '',
  pass_summary       INTEGER NOT NULL DEFAULT 1,
  status             TEXT NOT NULL DEFAULT 'pending',
  trigger_reason     TEXT NOT NULL DEFAULT '',
  hop                INTEGER NOT NULL DEFAULT 0,
  created_by_bot_id  TEXT NOT NULL DEFAULT '',
  created_by_task_id TEXT NOT NULL DEFAULT '',
  attempt_count      INTEGER NOT NULL DEFAULT 0,
  lease_until        TEXT NOT NULL DEFAULT '',
  last_error         TEXT NOT NULL DEFAULT '',
  next_retry_at      TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL,
  updated_at         TEXT NOT NULL,
  origin_host        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS pending_task_wakes (
  bot_id      TEXT NOT NULL,
  task_id     TEXT NOT NULL,
  summary     TEXT NOT NULL DEFAULT '',
  stage       TEXT NOT NULL DEFAULT '',
  hop         INTEGER NOT NULL DEFAULT 0,
  enqueued_at TEXT NOT NULL,
  PRIMARY KEY (bot_id, task_id)
);
CREATE TABLE IF NOT EXISTS context_receipts (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_kind     TEXT NOT NULL,
  owner_id       TEXT NOT NULL,
  bot_id         TEXT NOT NULL,
  session_id     TEXT NOT NULL DEFAULT '',
  turn           INTEGER NOT NULL DEFAULT 0,
  harness        TEXT NOT NULL DEFAULT '',
  prefix_hash    TEXT NOT NULL DEFAULT '',
  warm_cache_hit INTEGER NOT NULL DEFAULT -1,
  cold_reason    TEXT NOT NULL DEFAULT '',
  receipt_json   TEXT NOT NULL DEFAULT '{}',
  created_at     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS quota_alert_state (
  account_key           TEXT NOT NULL,
  harness_id            TEXT NOT NULL,
  bucket_id             TEXT NOT NULL,
  last_reset_at         TEXT NOT NULL DEFAULT '',
  cycle_key             TEXT NOT NULL DEFAULT '',
  last_level            TEXT NOT NULL DEFAULT 'ok',
  last_remaining_pct    REAL NOT NULL DEFAULT 100,
  warn_sent_at          TEXT NOT NULL DEFAULT '',
  critical_sent_at      TEXT NOT NULL DEFAULT '',
  reset_soon_sent_at    TEXT NOT NULL DEFAULT '',
  burn_fast_sent_at     TEXT NOT NULL DEFAULT '',
  reset_sent_at         TEXT NOT NULL DEFAULT '',
  reset_sent_cycle      TEXT NOT NULL DEFAULT '',
  last_observed_at      TEXT NOT NULL DEFAULT '',
  last_synthetic_reset  INTEGER NOT NULL DEFAULT 0,
  updated_at            TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (account_key, bucket_id)
);
CREATE TABLE IF NOT EXISTS quota_alert_dispatches (
  dispatch_key TEXT PRIMARY KEY,
  account_key  TEXT NOT NULL,
  harness_id   TEXT NOT NULL DEFAULT '',
  bucket_id    TEXT NOT NULL,
  kind         TEXT NOT NULL,
  sent_at      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS turn_telemetry (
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
CREATE TABLE IF NOT EXISTS bot_read_state (
  bot_id           TEXT PRIMARY KEY,
  last_read_at     TEXT NOT NULL DEFAULT '',
  last_read_msg_id TEXT NOT NULL DEFAULT '',
  manual_unread    INTEGER NOT NULL DEFAULT 0,
  manual_unread_at TEXT NOT NULL DEFAULT '',
  updated_at       TEXT NOT NULL DEFAULT '',
  origin_host      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS vault_save_proposals (
  proposal_id          TEXT PRIMARY KEY,
  card_id              TEXT NOT NULL DEFAULT '',
  bot_id               TEXT NOT NULL DEFAULT '',
  task_id              TEXT NOT NULL DEFAULT '',
  title                TEXT NOT NULL DEFAULT '',
  kind                 TEXT NOT NULL DEFAULT '',
  subkind              TEXT NOT NULL DEFAULT '',
  is_overwrite         INTEGER NOT NULL DEFAULT 0,
  existing_item_id     TEXT NOT NULL DEFAULT '',
  existing_title       TEXT NOT NULL DEFAULT '',
  conflict_fields_json TEXT NOT NULL DEFAULT '[]',
  reason               TEXT NOT NULL DEFAULT '',
  source               TEXT NOT NULL DEFAULT '',
  key_id               TEXT NOT NULL DEFAULT '',
  salt_hex             TEXT NOT NULL DEFAULT '',
  nonce_hex            TEXT NOT NULL DEFAULT '',
  ciphertext_b64       TEXT NOT NULL DEFAULT '',
  status               TEXT NOT NULL DEFAULT 'pending',
  origin_host          TEXT NOT NULL DEFAULT '',
  created_at           TEXT NOT NULL DEFAULT '',
  expires_at           TEXT NOT NULL DEFAULT '',
  updated_at           TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS composer_predictions (
  bot_id      TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL DEFAULT '',
  message_id  TEXT NOT NULL DEFAULT '',
  text        TEXT NOT NULL DEFAULT '',
  epoch       INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT NOT NULL DEFAULT '',
  updated_at  TEXT NOT NULL DEFAULT '',
  origin_host TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS bot_pinned_artifacts (
  bot_id      TEXT NOT NULL,
  path        TEXT NOT NULL,
  title       TEXT NOT NULL DEFAULT '',
  mime_type   TEXT NOT NULL DEFAULT '',
  pinned_by   TEXT NOT NULL DEFAULT 'user',
  pinned_at   TEXT NOT NULL DEFAULT '',
  updated_at  TEXT NOT NULL DEFAULT '',
  deleted     INTEGER NOT NULL DEFAULT 0,
  origin_host TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (bot_id, path)
);
`

// Phase 3: Unified index DDL executed strictly AFTER ensureSchemaMigrations
// finishes all ALTER TABLE column migrations across all tables.
const schemaIndexesSQL = `
-- sessions
CREATE INDEX IF NOT EXISTS idx_sessions_bot_active ON sessions(bot_id, last_active_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_bot_status_active ON sessions(bot_id, status, last_active_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_bot_archived_ended ON sessions(bot_id, (CASE WHEN ended_at != '' THEN ended_at ELSE last_active_at END) DESC, id DESC) WHERE status != 'active';
CREATE INDEX IF NOT EXISTS idx_sessions_runtime ON sessions(runtime_session_id);
CREATE INDEX IF NOT EXISTS idx_sessions_sync_watermark ON sessions(MAX(created_at, last_active_at, ended_at) ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_sessions_legacy_ts ON sessions(id) WHERE LENGTH(created_at) != 30 OR LENGTH(last_active_at) != 30 OR (ended_at != '' AND LENGTH(ended_at) != 30);

-- messages
CREATE INDEX IF NOT EXISTS idx_messages_session_turn ON messages(session_id, turn, id);
CREATE INDEX IF NOT EXISTS idx_messages_bot_id ON messages(bot_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_messages_bot_created ON messages(bot_id, created_at DESC, id DESC) WHERE role != 'internal';
CREATE INDEX IF NOT EXISTS idx_messages_bot_stage ON messages(bot_id, created_at DESC, id DESC) WHERE role = 'stage';
CREATE INDEX IF NOT EXISTS idx_messages_bot_card ON messages(bot_id, created_at DESC, id DESC) WHERE role = 'card';
CREATE INDEX IF NOT EXISTS idx_messages_card_created ON messages(created_at DESC, id DESC) WHERE role = 'card';
CREATE INDEX IF NOT EXISTS idx_messages_bot_session_user_id ON messages(bot_id, session_id, id ASC) WHERE role = 'user';
CREATE INDEX IF NOT EXISTS idx_messages_collab_sender ON messages(bot_id, sender, created_at DESC, id DESC) WHERE role IN ('bot_out', 'bot_in');
CREATE INDEX IF NOT EXISTS idx_messages_collab_recipient ON messages(bot_id, recipient, created_at DESC, id DESC) WHERE role IN ('bot_out', 'bot_in');
CREATE INDEX IF NOT EXISTS idx_messages_session_created ON messages(session_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_messages_cache_eval_created ON messages(created_at, session_id, turn) WHERE turn > 0 AND role IN ('assistant', 'internal', 'bot_out', 'agent_reply');
CREATE INDEX IF NOT EXISTS idx_messages_cache_eval_bot_created ON messages(bot_id, created_at, session_id, turn) WHERE turn > 0 AND role IN ('assistant', 'internal', 'bot_out', 'agent_reply');
CREATE INDEX IF NOT EXISTS idx_messages_client_msg ON messages(bot_id, client_msg_id) WHERE client_msg_id != '';
CREATE INDEX IF NOT EXISTS idx_messages_bot_task ON messages(bot_id, task_id, role, created_at, id) WHERE task_id != '';
CREATE INDEX IF NOT EXISTS idx_messages_bot_exec_host ON messages(bot_id, created_at DESC, id DESC) WHERE origin_host != '' AND role IN ('assistant', 'internal');
CREATE INDEX IF NOT EXISTS idx_messages_bot_exec_host_user ON messages(bot_id, created_at DESC, id DESC) WHERE origin_host != '' AND role IN ('assistant', 'internal') AND sender NOT LIKE 'routine:%' AND sender NOT LIKE 'task:%';
CREATE INDEX IF NOT EXISTS idx_messages_context_rotation ON messages(id) WHERE role = 'context_rotation' AND rotation_json != '';
CREATE INDEX IF NOT EXISTS idx_messages_has_media_created ON messages(created_at DESC, id DESC) WHERE media_json != '[]' AND media_json != '';
CREATE INDEX IF NOT EXISTS idx_messages_has_media_id ON messages(id) WHERE media_json != '[]' AND media_json != '';

-- routine_runs
CREATE INDEX IF NOT EXISTS idx_routine_runs_bot_routine ON routine_runs(bot_id, routine_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_bot_routine_started_asc ON routine_runs(bot_id, routine_id, started_at ASC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_bot_started_asc ON routine_runs(bot_id, started_at ASC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_bot_routine_started_id ON routine_runs(bot_id, routine_id, started_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_pending ON routine_runs(bot_id, delivery, status, injected_at);
CREATE INDEX IF NOT EXISTS idx_routine_runs_started_id ON routine_runs(started_at ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_routine_runs_legacy_ts ON routine_runs(id) WHERE LENGTH(started_at) != 30;
CREATE INDEX IF NOT EXISTS idx_routine_runs_slot_key ON routine_runs(slot_key);
CREATE INDEX IF NOT EXISTS idx_routine_runs_slot_key_status ON routine_runs(slot_key, status);

-- routine_error_acks
CREATE INDEX IF NOT EXISTS idx_routine_error_acks_acked_at ON routine_error_acks(acked_at);
CREATE INDEX IF NOT EXISTS idx_routine_error_acks_acked_cursor ON routine_error_acks(acked_at ASC, bot_id ASC, routine_id ASC);

-- memory_docs / memory_chunks / memory_embeddings
CREATE INDEX IF NOT EXISTS idx_memory_docs_scope_bot ON memory_docs(scope, bot_id, status);
CREATE INDEX IF NOT EXISTS idx_memory_docs_hygiene ON memory_docs(doc_type, scope, bot_id, status, pin);
CREATE INDEX IF NOT EXISTS idx_memory_docs_type ON memory_docs(doc_type, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_memory_docs_project ON memory_docs(scope, project_id, status);
CREATE INDEX IF NOT EXISTS idx_memory_chunks_doc ON memory_chunks(doc_id, chunk_index);
CREATE INDEX IF NOT EXISTS idx_memory_embeddings_model ON memory_embeddings(model, chunk_id);

-- bot_tasks
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_created ON bot_tasks(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_created_asc ON bot_tasks(bot_id, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_status_created ON bot_tasks(bot_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_status_created_asc ON bot_tasks(bot_id, status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_created ON bot_tasks(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_created_asc ON bot_tasks(created_at ASC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_status ON bot_tasks(status);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_status_created ON bot_tasks(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_status_created_asc ON bot_tasks(status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_routine ON bot_tasks(bot_id, routine_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_slot_key ON bot_tasks(slot_key);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_pending ON bot_tasks(bot_id, delivery, status, injected_at);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_ripple ON bot_tasks(ripple_id, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_ripple_alias ON bot_tasks(ripple_id, LOWER(alias));
CREATE INDEX IF NOT EXISTS idx_bot_tasks_worktree ON bot_tasks(bot_id, status) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '';
CREATE INDEX IF NOT EXISTS idx_bot_tasks_worktree_refs ON bot_tasks(created_at DESC) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != '';
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_worktree_refs ON bot_tasks(bot_id, created_at DESC) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != '';
CREATE INDEX IF NOT EXISTS idx_bot_tasks_worktree_refs_asc ON bot_tasks(created_at ASC) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != '';
CREATE INDEX IF NOT EXISTS idx_bot_tasks_bot_worktree_refs_asc ON bot_tasks(bot_id, created_at ASC) WHERE worktree_path != '' OR worktree_branch != '' OR checkpoint_ref != '' OR base_ref != '';
CREATE INDEX IF NOT EXISTS idx_bot_tasks_origin_status ON bot_tasks(origin_host, status);
CREATE INDEX IF NOT EXISTS idx_bot_tasks_dependent_active ON bot_tasks(created_at ASC) WHERE status NOT IN ('completed', 'failed', 'cancelled') AND depends_on_json != '[]';

-- bot_task_events
CREATE INDEX IF NOT EXISTS idx_bot_task_events_task_seq ON bot_task_events(task_id, seq);
CREATE INDEX IF NOT EXISTS idx_bot_task_events_task_type_seq ON bot_task_events(task_id, event_type, seq DESC);
CREATE INDEX IF NOT EXISTS idx_bot_task_events_nonchunk ON bot_task_events(task_id, seq) WHERE event_type != 'chunk';
CREATE INDEX IF NOT EXISTS idx_bot_task_events_placement ON bot_task_events(task_id, seq DESC) WHERE event_type = 'placement';
CREATE INDEX IF NOT EXISTS idx_bot_task_events_created ON bot_task_events(created_at);

-- ripples / ripple_posts
CREATE INDEX IF NOT EXISTS idx_ripples_bot_created ON ripples(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ripples_created ON ripples(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ripples_status_created ON ripples(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ripples_status ON ripples(status);
CREATE INDEX IF NOT EXISTS idx_ripples_created_asc ON ripples(created_at ASC);
CREATE INDEX IF NOT EXISTS idx_ripples_bot_created_asc ON ripples(bot_id, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_ripples_status_created_asc ON ripples(status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_ripples_bot_status_created_asc ON ripples(bot_id, status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_ripples_worktree ON ripples(created_at DESC) WHERE target_branch != '' OR target_worktree_path != '';
CREATE INDEX IF NOT EXISTS idx_ripple_posts_ripple_seq ON ripple_posts(ripple_id, seq);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ripple_posts_uid ON ripple_posts(post_uid) WHERE post_uid != '';

-- sync_conflicts
CREATE INDEX IF NOT EXISTS idx_sync_conflicts_status ON sync_conflicts(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_sync_conflicts_resolved ON sync_conflicts(resolved_at ASC, conflict_id ASC) WHERE status = 'resolved' AND resolved_at != '';

-- cache_window_observations
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_profile_created ON cache_window_observations(profile_key, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_profile_created_id ON cache_window_observations(profile_key, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_source_created ON cache_window_observations(source, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_source_created_cover ON cache_window_observations(source, created_at DESC, harness, hit);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_bot_created ON cache_window_observations(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_source_bot_created ON cache_window_observations(source, bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_cache_window_obs_source_bot_created_cover ON cache_window_observations(source, bot_id, created_at DESC, harness, hit);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cache_window_obs_source_key ON cache_window_observations(source_key) WHERE source_key != '';

-- context_rotations
CREATE INDEX IF NOT EXISTS idx_context_rotations_bot_created ON context_rotations(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_context_rotations_new_session ON context_rotations(new_session_id);
CREATE INDEX IF NOT EXISTS idx_context_rotations_new_session_created ON context_rotations(new_session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_context_rotations_created ON context_rotations(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_context_rotations_bot_harness_lower ON context_rotations(bot_id, LOWER(harness), created_at DESC) WHERE actual_first_turn_context_tokens > 0;
CREATE INDEX IF NOT EXISTS idx_context_rotations_harness_lower ON context_rotations(LOWER(harness), created_at DESC) WHERE actual_first_turn_context_tokens > 0;

-- harness_bindings
CREATE INDEX IF NOT EXISTS idx_harness_bindings_runtime ON harness_bindings(owner_kind, runtime_session_id, updated_at DESC) WHERE runtime_session_id != '';

-- session_turn_embeddings
CREATE INDEX IF NOT EXISTS idx_session_turn_embed_bot_model ON session_turn_embeddings(bot_id, model, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_session_turn_embed_model_created ON session_turn_embeddings(model, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_session_turn_embed_session ON session_turn_embeddings(session_id, model);

-- agent_deliveries
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_target_status ON agent_deliveries(target_kind, target_id, status, id);
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_dispatch ON agent_deliveries(target_kind, target_id, status, dispatch_seq);
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_in_flight ON agent_deliveries(id) WHERE status = 'in_flight';
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_target_prio ON agent_deliveries(target_kind, target_id, status, priority, id);
CREATE INDEX IF NOT EXISTS idx_agent_deliveries_pending ON agent_deliveries(target_kind, target_id, priority ASC, id ASC) WHERE status = 'pending';

-- attachments
CREATE INDEX IF NOT EXISTS idx_attachments_bot_status ON attachments(bot_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_session ON attachments(bot_id, session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_bot_session_status ON attachments(bot_id, session_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_sha256 ON attachments(sha256);
CREATE INDEX IF NOT EXISTS idx_attachments_sha256_created ON attachments(sha256, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_blob ON attachments(blob_hash);
CREATE INDEX IF NOT EXISTS idx_attachments_expires ON attachments(status, expires_at);
CREATE INDEX IF NOT EXISTS idx_attachments_media_file_ref ON attachments(status, id) WHERE status != 'deleted' AND instr(metadata_json, '"mediaFileId":"') > 0;

-- trashed_bots
CREATE INDEX IF NOT EXISTS idx_trashed_bots_expires ON trashed_bots(expires_at ASC);

-- inflight_runs
CREATE INDEX IF NOT EXISTS idx_inflight_runs_status ON inflight_runs(status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_inflight_runs_owner ON inflight_runs(owner_kind, owner_id, status);
CREATE INDEX IF NOT EXISTS idx_inflight_runs_session_status ON inflight_runs(session_id, status);

-- vault_items / vault_audit
CREATE INDEX IF NOT EXISTS idx_vault_items_kind_updated ON vault_items(kind, updated_at DESC) WHERE deleted_at = '';
CREATE INDEX IF NOT EXISTS idx_vault_items_updated ON vault_items(updated_at ASC);
CREATE INDEX IF NOT EXISTS idx_vault_audit_created ON vault_audit(created_at DESC, id DESC);

-- turn_outbox
CREATE INDEX IF NOT EXISTS idx_turn_outbox_session ON turn_outbox(session_id, seq);
CREATE INDEX IF NOT EXISTS idx_turn_outbox_created ON turn_outbox(created_at);

-- deferred_wakeups
CREATE INDEX IF NOT EXISTS idx_deferred_wakeups_target_status ON deferred_wakeups(target_kind, target_id, status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_deferred_wakeups_status_fire ON deferred_wakeups(status, fire_at ASC);
CREATE INDEX IF NOT EXISTS idx_deferred_wakeups_status_created ON deferred_wakeups(status, created_at ASC, id ASC);

-- pending_task_wakes
CREATE INDEX IF NOT EXISTS idx_pending_task_wakes_bot ON pending_task_wakes(bot_id, enqueued_at ASC);
CREATE INDEX IF NOT EXISTS idx_pending_task_wakes_enqueued ON pending_task_wakes(enqueued_at ASC, bot_id ASC, task_id ASC);

-- context_receipts
CREATE INDEX IF NOT EXISTS idx_context_receipts_bot_created ON context_receipts(bot_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_context_receipts_bot_session_created ON context_receipts(bot_id, session_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_context_receipts_owner ON context_receipts(owner_kind, owner_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_context_receipts_owner_id ON context_receipts(owner_kind, owner_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_context_receipts_created ON context_receipts(created_at);

-- turn_telemetry
CREATE INDEX IF NOT EXISTS idx_turn_telemetry_created ON turn_telemetry(created_at ASC, session_id ASC, turn ASC);
CREATE INDEX IF NOT EXISTS idx_turn_telemetry_bot_created ON turn_telemetry(bot_id, created_at ASC, session_id ASC, turn ASC);
CREATE INDEX IF NOT EXISTS idx_turn_telemetry_cold_base ON turn_telemetry(harness, bot_id, created_at DESC) WHERE turn = 1 AND first_step_context_tokens > 0;
-- bot_read_state
CREATE INDEX IF NOT EXISTS idx_bot_read_state_updated ON bot_read_state(updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_read_state_sync_cursor ON bot_read_state(MAX(updated_at, manual_unread_at, last_read_at) ASC, bot_id ASC) WHERE bot_id != '';

-- composer_predictions
CREATE INDEX IF NOT EXISTS idx_composer_predictions_updated ON composer_predictions(updated_at ASC, bot_id ASC);
CREATE INDEX IF NOT EXISTS idx_composer_predictions_updated_nonempty ON composer_predictions(updated_at ASC, bot_id ASC) WHERE updated_at != '';

-- bot_pinned_artifacts
CREATE INDEX IF NOT EXISTS idx_bot_pinned_artifacts_sync ON bot_pinned_artifacts(updated_at ASC, bot_id ASC, path ASC);
CREATE INDEX IF NOT EXISTS idx_bot_pinned_artifacts_bot ON bot_pinned_artifacts(bot_id, deleted, updated_at DESC);

-- quota_alert_dispatches
CREATE INDEX IF NOT EXISTS idx_quota_alert_dispatches_sent_at ON quota_alert_dispatches(sent_at);
`

// Phase 3 triggers executed alongside schemaIndexesSQL after all column migrations complete.
const schemaTriggersSQL = `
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
`

func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

const FixedWidthUTCFormat = "2006-01-02T15:04:05.000000000Z"

func formatFixedUTC(t time.Time) string {
	u := t.UTC()
	y, m, d := u.Date()
	if y < 0 || y > 9999 {
		return u.Format(FixedWidthUTCFormat)
	}
	hh, mm, ss := u.Clock()
	ns := u.Nanosecond()
	var buf [30]byte
	buf[0] = byte('0' + y/1000)
	buf[1] = byte('0' + (y/100)%10)
	buf[2] = byte('0' + (y/10)%10)
	buf[3] = byte('0' + y%10)
	buf[4] = '-'
	buf[5] = byte('0' + m/10)
	buf[6] = byte('0' + m%10)
	buf[7] = '-'
	buf[8] = byte('0' + d/10)
	buf[9] = byte('0' + d%10)
	buf[10] = 'T'
	buf[11] = byte('0' + hh/10)
	buf[12] = byte('0' + hh%10)
	buf[13] = ':'
	buf[14] = byte('0' + mm/10)
	buf[15] = byte('0' + mm%10)
	buf[16] = ':'
	buf[17] = byte('0' + ss/10)
	buf[18] = byte('0' + ss%10)
	buf[19] = '.'
	for i := 28; i >= 20; i-- {
		buf[i] = byte('0' + ns%10)
		ns /= 10
	}
	buf[29] = 'Z'
	return string(buf[:])
}
func isRFC3339UTCSeconds(s string) bool {
	if len(s) != 20 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' || s[19] != 'Z' {
		return false
	}
	for i := 0; i < 19; i++ {
		if i == 4 || i == 7 || i == 10 || i == 13 || i == 16 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	month := (s[5]-'0')*10 + (s[6] - '0')
	day := (s[8]-'0')*10 + (s[9] - '0')
	hour := (s[11]-'0')*10 + (s[12] - '0')
	minute := (s[14]-'0')*10 + (s[15] - '0')
	sec := (s[17]-'0')*10 + (s[18] - '0')
	return month >= 1 && month <= 12 && day >= 1 && day <= 31 && hour <= 23 && minute <= 59 && sec <= 59
}
func isFixedWidthUTC(s string) bool {
	if len(s) != 30 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' || s[19] != '.' || s[29] != 'Z' {
		return false
	}
	for i := 0; i < 29; i++ {
		if i == 4 || i == 7 || i == 10 || i == 13 || i == 16 || i == 19 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	month := (s[5]-'0')*10 + (s[6] - '0')
	day := (s[8]-'0')*10 + (s[9] - '0')
	hour := (s[11]-'0')*10 + (s[12] - '0')
	minute := (s[14]-'0')*10 + (s[15] - '0')
	sec := (s[17]-'0')*10 + (s[18] - '0')
	return month >= 1 && month <= 12 && day >= 1 && day <= 31 && hour <= 23 && minute <= 59 && sec <= 59
}
func parseFixedUTC(s string) (time.Time, bool) {
	if !isFixedWidthUTC(s) {
		return time.Time{}, false
	}
	year := int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0')
	month := time.Month(int(s[5]-'0')*10 + int(s[6]-'0'))
	day := int(s[8]-'0')*10 + int(s[9]-'0')
	hour := int(s[11]-'0')*10 + int(s[12]-'0')
	minute := int(s[14]-'0')*10 + int(s[15]-'0')
	sec := int(s[17]-'0')*10 + int(s[18]-'0')
	nsec := int(s[20]-'0')*100000000 + int(s[21]-'0')*10000000 + int(s[22]-'0')*1000000 +
		int(s[23]-'0')*100000 + int(s[24]-'0')*10000 + int(s[25]-'0')*1000 +
		int(s[26]-'0')*100 + int(s[27]-'0')*10 + int(s[28]-'0')
	return time.Date(year, month, day, hour, minute, sec, nsec, time.UTC), true
}
func NormalizeTimestampUTC(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if isFixedWidthUTC(s) {
		return s
	}
	if isRFC3339UTCSeconds(s) {
		return s[:19] + ".000000000Z"
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return formatFixedUTC(t)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return formatFixedUTC(t)
	}
	return s
}

const hexDigits = "0123456789abcdef"

func appendHexBytes(dst, src []byte) []byte {
	for _, c := range src {
		dst = append(dst, hexDigits[c>>4], hexDigits[c&0x0f])
	}
	return dst
}

func randomIDSuffix(numBytes int) string {
	var stack [8]byte
	var b []byte
	if numBytes <= len(stack) {
		b = stack[:numBytes]
	} else {
		b = make([]byte, numBytes)
	}
	_, _ = rand.Read(b)
	var outStack [16]byte
	if numBytes <= len(stack) {
		return string(appendHexBytes(outStack[:0], b))
	}
	return string(appendHexBytes(make([]byte, 0, numBytes*2), b))
}

func formatTimedRandID(prefix string) string {
	var buf [40]byte
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	dst := append(buf[:0], prefix...)
	dst = strconv.AppendInt(dst, time.Now().UTC().UnixMilli(), 10)
	dst = append(dst, '_')
	dst = appendHexBytes(dst, rnd[:])
	return string(dst)
}

func formatTimedSeqID(prefix string, seq uint64) string {
	var buf [64]byte
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	dst := append(buf[:0], prefix...)
	dst = strconv.AppendInt(dst, time.Now().UTC().UnixMilli(), 10)
	dst = append(dst, '_')
	dst = strconv.AppendUint(dst, seq, 10)
	dst = append(dst, '_')
	dst = appendHexBytes(dst, rnd[:])
	return string(dst)
}
func sqliteDSN(dbPath string) (string, error) {
	syncMode := "NORMAL"
	mmapSize := "33554432"
	if testing.Testing() {
		syncMode = "OFF"
		mmapSize = "0"
	}
	if dbPath == ":memory:" {
		return "file::memory:?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(" + syncMode + ")&_pragma=foreign_keys(ON)&_pragma=cache_size(-8000)&_pragma=temp_store(MEMORY)", nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(WAL)&_pragma=synchronous(" + syncMode + ")&_pragma=foreign_keys(ON)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)&_pragma=wal_autocheckpoint(2000)&_pragma=mmap_size(" + mmapSize + ")"}
	return u.String(), nil
}
func sqliteReadOnlyDSN(dbPath string) (string, error) {
	mmapSize := "16777216"
	if testing.Testing() {
		mmapSize = "0"
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-8000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(" + mmapSize + ")"}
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

var (
	testSchemaTemplateOnce  sync.Once
	testSchemaTemplateBytes []byte
	testSchemaTemplateErr   error
)

func getTestSchemaTemplate() ([]byte, error) {
	testSchemaTemplateOnce.Do(func() {
		tmpDir, err := os.MkdirTemp("", "pebble-state-schema-*")
		if err != nil {
			testSchemaTemplateErr = err
			return
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()
		tmpPath := filepath.Join(tmpDir, "template.db")
		slash := filepath.ToSlash(tmpPath)
		if !strings.HasPrefix(slash, "/") {
			slash = "/" + slash
		}
		// Build a single self-contained DELETE-journal template file once per test binary
		// so every fresh disk test DB can be cloned with a single WriteFile instead of
		// re-executing 34 CREATE TABLEs + VACUUM + migrations under -race.
		u := url.URL{Scheme: "file", Path: slash, RawQuery: "_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(DELETE)&_pragma=synchronous(OFF)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)"}
		db, err := sql.Open("sqlite", u.String())
		if err != nil {
			testSchemaTemplateErr = err
			return
		}
		db.SetMaxOpenConns(1)
		if err := db.Ping(); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = err
			return
		}
		if err := initStateSchema(db, true); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = fmt.Errorf("init template sqlite schema: %w", err)
			return
		}
		if err := ensureCompactionBlocksSchema(db); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = err
			return
		}
		if err := backfillTurnTelemetryFromLegacy(db); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = err
			return
		}
		if err := backfillCacheObsFromTurnTelemetry(db); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = err
			return
		}
		if err := backfillBotReadStateBaseline(db); err != nil {
			_ = db.Close()
			testSchemaTemplateErr = err
			return
		}
		if err := db.Close(); err != nil {
			testSchemaTemplateErr = err
			return
		}
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			testSchemaTemplateErr = err
			return
		}
		testSchemaTemplateBytes = data
	})
	return testSchemaTemplateBytes, testSchemaTemplateErr
}

func execDDL(db *sql.DB, ddl string, wrapTx bool) error {
	if wrapTx {
		if _, err := db.Exec(`BEGIN; ` + ddl + `; COMMIT;`); err == nil {
			return nil
		}
		// Fallback to direct exec if DDL contains statements incompatible with explicit tx.
		_, _ = db.Exec(`ROLLBACK`)
	}
	_, err := db.Exec(ddl)
	return err
}

// initStateSchema initializes the SQLite schema in three strict phases:
//
//	Phase 1: Pure table & FTS virtual table DDL (schemaTablesSQL)
//	Phase 2: Additive column/structural migrations (ensureSchemaMigrations)
//	Phase 3: Unified index & trigger DDL (ensureSchemaIndexes)
//
// Splitting table creation, column migrations, and index creation ensures that
// indexes referencing newly migrated columns can never run before ALTER TABLE
// adds those columns on legacy databases.
func initStateSchema(db *sql.DB, wrapTx bool) error {
	if err := execDDL(db, schemaTablesSQL, wrapTx); err != nil {
		return fmt.Errorf("init sqlite schema tables: %w", err)
	}
	if err := ensureSchemaMigrations(db); err != nil {
		return err
	}
	if err := ensureSchemaIndexes(db, wrapTx); err != nil {
		return err
	}
	return nil
}

func ensureSchemaIndexes(db *sql.DB, wrapTx bool) error {
	if err := execDDL(db, schemaIndexesSQL, wrapTx); err != nil {
		return fmt.Errorf("init sqlite schema indexes: %w", err)
	}
	if err := execDDL(db, schemaTriggersSQL, wrapTx); err != nil {
		return fmt.Errorf("init sqlite schema triggers: %w", err)
	}
	for _, m := range schemaMigrations {
		for _, idxSQL := range m.indexes {
			if _, err := db.Exec(idxSQL); err != nil {
				return fmt.Errorf("migrate %s index: %w", m.table, err)
			}
		}
	}
	return nil
}

func openSQLite(dbPath string) (*sql.DB, error) {
	db, _, err := openSQLiteForStore(dbPath)
	return db, err
}

func openSQLiteForStore(dbPath string) (*sql.DB, bool, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, false, fmt.Errorf("create state dir for %s: %w", dbPath, err)
		}
		if testing.Testing() {
			if _, statErr := os.Stat(dbPath); os.IsNotExist(statErr) {
				if tpl, err := getTestSchemaTemplate(); err == nil && len(tpl) > 0 {
					if err := os.WriteFile(dbPath, tpl, 0o600); err == nil {
						dsn, err := sqliteDSN(dbPath)
						if err == nil {
							db, err := sql.Open("sqlite", dsn)
							if err == nil {
								db.SetMaxOpenConns(1)
								if err := db.Ping(); err == nil {
									return db, true, nil
								}
								_ = db.Close()
							}
						}
					}
				}
			}
		}
	}
	dsn, err := sqliteDSN(dbPath)
	if err != nil {
		return nil, false, fmt.Errorf("build sqlite dsn for %s: %w", dbPath, err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, false, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("ping sqlite %s: %w", dbPath, err)
	}
	// Fast path for already-initialized databases matching the exact current
	// schema + migrations fingerprint: skip re-parsing schemaTablesSQL, PRAGMA
	// table_info calls, CREATE INDEX IF NOT EXISTS checks, and all one-time
	// migration/backfill checks on every cold start / reopen.
	if dbPath != ":memory:" {
		var fp string
		if err := db.QueryRow(`SELECT value FROM meta WHERE key = ? LIMIT 1`, metaKeySchemaFingerprint).Scan(&fp); err == nil && fp == stateSchemaFingerprint() {
			return db, true, nil
		}
	}
	// Enable incremental auto_vacuum on brand-new empty databases before any
	// tables are created so periodic maintenance can reclaim free pages
	// incrementally without blocking VACUUM. Existing databases are left untouched.
	if dbPath != ":memory:" {
		var objCount int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master`).Scan(&objCount); err == nil && objCount == 0 {
			var avMode int
			if err := db.QueryRow(`PRAGMA auto_vacuum`).Scan(&avMode); err == nil && avMode != 2 {
				_, _ = db.Exec(`PRAGMA auto_vacuum = INCREMENTAL; VACUUM`)
			}
		}
	}
	if err := initStateSchema(db, true); err != nil {
		_ = db.Close()
		return nil, false, err
	}
	if err := normalizeLegacyMessageTimestamps(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("normalize messages timestamps: %w", err)
	}
	if err := normalizeLegacyRoutineRunTimestamps(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("normalize routine_runs timestamps: %w", err)
	}
	if err := backfillHistoricalUserMessageBotReadAt(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("backfill historical user bot_read_at: %w", err)
	}
	if err := repairNonModelZeroCacheHitRate(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("repair non-model cache_hit_rate: %w", err)
	}
	if err := repairUnmeasuredZeroCacheHitRate(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("repair unmeasured cache_hit_rate: %w", err)
	}
	if err := normalizeLegacySessionTimestamps(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("normalize sessions timestamps: %w", err)
	}
	if err := reconcileDuplicateActiveSessions(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("reconcile duplicate active sessions: %w", err)
	}
	if err := dedupeDuplicateClientMsgIDs(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("dedupe duplicate client_msg_id messages: %w", err)
	}
	if err := backfillTurnTelemetryFromLegacy(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("backfill turn telemetry: %w", err)
	}
	if err := backfillCacheObsFromTurnTelemetry(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("backfill cache window observations: %w", err)
	}
	if err := backfillBotReadStateBaseline(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("backfill bot read state baseline: %w", err)
	}
	if err := ensureCompactionBlocksSchema(db); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("init compaction_blocks schema: %w", err)
	}
	if err := setMetaValue(db, metaKeySchemaFingerprint, stateSchemaFingerprint()); err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("stamp schema fingerprint: %w", err)
	}
	return db, false, nil
}

const metaKeySchemaFingerprint = "schema_fingerprint_v1"

var (
	schemaFingerprintOnce sync.Once
	schemaFingerprintVal  string
)

func stateSchemaFingerprint() string {
	schemaFingerprintOnce.Do(func() {
		h := sha256.New()
		h.Write([]byte("v2\n"))
		h.Write([]byte(schemaTablesSQL))
		h.Write([]byte("\n"))
		h.Write([]byte(schemaIndexesSQL))
		h.Write([]byte("\n"))
		h.Write([]byte(schemaTriggersSQL))
		h.Write([]byte("\n"))
		h.Write([]byte(compactionBlocksTablesSQL))
		h.Write([]byte("\n"))
		h.Write([]byte(compactionBlocksIndexesSQL))
		h.Write([]byte("\n"))
		for _, col := range compactionBlocksMigrationCols {
			h.Write([]byte(col.name))
			h.Write([]byte("="))
			h.Write([]byte(col.ddl))
			h.Write([]byte("\n"))
		}
		for _, m := range schemaMigrations {
			h.Write([]byte("T:"))
			h.Write([]byte(m.table))
			h.Write([]byte("\n"))
			for _, col := range m.cols {
				h.Write([]byte("C:"))
				h.Write([]byte(col.name))
				h.Write([]byte("="))
				h.Write([]byte(col.ddl))
				h.Write([]byte("\n"))
			}
			for _, idx := range m.indexes {
				h.Write([]byte("I:"))
				h.Write([]byte(idx))
				h.Write([]byte("\n"))
			}
		}
		for _, k := range []string{
			metaKeyMigrationMessagesNormTS,
			metaKeyMigrationRoutinesNormTS,
			metaKeyMigrationBackfillReadAt,
			metaKeyMigrationRepairNonModelCacheHitRate,
			metaKeyMigrationRepairUnmeasuredCacheHitRate,
			metaKeyMigrationDedupeClientMsgID,
			metaKeyMigrationBackfillTurnTelemetry,
			metaKeyMigrationBackfillCacheObsFromTelemetry,
			metaKeyMigrationBackfillBotReadState,
		} {
			h.Write([]byte("M:"))
			h.Write([]byte(k))
			h.Write([]byte("\n"))
		}
		schemaFingerprintVal = hex.EncodeToString(h.Sum(nil))
	})
	return schemaFingerprintVal
}

func setMetaValue(db *sql.DB, key, value string) error {
	_, err := db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

const metaKeyMigrationMessagesNormTS, metaKeyMigrationRoutinesNormTS, metaKeyMigrationBackfillReadAt, metaKeyMigrationRepairNonModelCacheHitRate, metaKeyMigrationRepairUnmeasuredCacheHitRate, metaKeyMigrationDedupeClientMsgID, metaKeyMigrationBackfillBotReadState = "migration_messages_norm_ts_v1", "migration_routine_runs_norm_ts_v1", "migration_backfill_bot_read_at_v1", "migration_repair_non_model_cache_hit_rate_v1", "migration_repair_unmeasured_zero_cache_hit_rate_v1", "migration_dedupe_client_msg_id_v1", "migration_backfill_bot_read_state_v1"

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
	if hasMetaMarker(db, metaKeyMigrationMessagesNormTS) || !tableHasAnyRow(db, "messages") {
		return nil
	}
	rows, err := db.Query(
		`
		SELECT id, created_at
		FROM messages
		WHERE LENGTH(created_at) != ? OR SUBSTR(created_at, 20, 1) != '.' OR SUBSTR(created_at, 30, 1) != 'Z'
	`,
		len(FixedWidthUTCFormat),
	)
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
		if norm := NormalizeTimestampUTC(r.createdAt); norm != r.createdAt {
			updates = append(updates, msgTSRow{id: r.id, createdAt: norm})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if _ = rows.Close(); len(updates) == 0 {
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
	if hasMetaMarker(db, metaKeyMigrationRoutinesNormTS) || !tableHasAnyRow(db, "routine_runs") {
		return nil
	}
	rows, err := db.Query(
		`
		SELECT id, started_at, finished_at
		FROM routine_runs
		WHERE LENGTH(started_at) != ? OR (finished_at != '' AND LENGTH(finished_at) != ?)
	`,
		len(FixedWidthUTCFormat), len(FixedWidthUTCFormat),
	)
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
		ns, nf := NormalizeTimestampUTC(r.startedAt), NormalizeTimestampUTC(r.finishedAt)
		if ns != r.startedAt || nf != r.finishedAt {
			updates = append(updates, tsRow{id: r.id, startedAt: ns, finishedAt: nf})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if _ = rows.Close(); len(updates) == 0 {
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
	if hasMetaMarker(db, metaKeyMigrationBackfillReadAt) || !tableHasAnyRow(db, "messages") && !tableHasAnyRow(db, "bot_task_events") {
		return nil
	}
	type userMsgRow struct {
		id                          int64
		sessionID, botID, createdAt string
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
		unreadUsers, sessionSet[r.sessionID] = append(unreadUsers, r), true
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
			var id int64
			var sid, bid, createdAt string
			if err := rRows.Scan(&id, &sid, &bid, &createdAt); err != nil {
				_ = rRows.Close()
				return err
			}
			if !sessionSet[sid] {
				continue
			}
			key := sid + "\x00" + bid
			repliesByKey[key] = append(repliesByKey[key], replyRow{id: id, createdAt: NormalizeTimestampUTC(createdAt)})
		}
		if err := rRows.Err(); err != nil {
			_ = rRows.Close()
			return err
		}
		_ = rRows.Close()
		for _, u := range unreadUsers {
			reps, earliest := repliesByKey[u.sessionID+"\x00"+u.botID], ""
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
		seq                     int64
		taskID, createdAt, role string
		hasBotRead              bool
		payloadMap              map[string]any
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
		var seq int64
		var taskID, payloadJSON, createdAt string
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
		taskEventsByID[taskID] = append(taskEventsByID[taskID], taskMsgEvent{seq: seq, taskID: taskID, createdAt: NormalizeTimestampUTC(createdAt), role: role, hasBotRead: strings.TrimSpace(existingRead) != "", payloadMap: payloadMap})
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
	if hasMetaMarker(db, metaKeyMigrationRepairNonModelCacheHitRate) || !tableHasAnyRow(db, "messages") {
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
	if hasMetaMarker(db, metaKeyMigrationRepairUnmeasuredCacheHitRate) || !tableHasAnyRow(db, "messages") {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE messages SET cache_hit_rate = -1 WHERE cache_hit_rate = 0 AND cache_read_tokens = 0 AND cache_write_tokens = 0 AND context_tokens = 0 AND first_step_context_tokens = 0`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationRepairUnmeasuredCacheHitRate); err != nil {
		return err
	}
	return tx.Commit()
}

func dedupeDuplicateClientMsgIDs(db *sql.DB) error {
	if !hasMetaMarker(db, metaKeyMigrationDedupeClientMsgID) {
		if tableHasAnyRow(db, "messages") {
			tx, err := db.Begin()
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()
			type dupKey struct{ botID, clientMsgID string }
			var keys []dupKey
			rows, err := tx.Query(`
				SELECT bot_id, client_msg_id
				FROM messages
				WHERE client_msg_id != ''
				GROUP BY bot_id, client_msg_id
				HAVING COUNT(*) > 1
			`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var k dupKey
				if err := rows.Scan(&k.botID, &k.clientMsgID); err != nil {
					_ = rows.Close()
					return err
				}
				keys = append(keys, k)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
			for _, k := range keys {
				type cand struct {
					id          int64
					msgUID      string
					createdAt   string
					botReadAt   string
					steered     int
					replyToJSON string
				}
				cRows, err := tx.Query(`
					SELECT id, msg_uid, created_at, bot_read_at, steered, reply_to_json
					FROM messages
					WHERE bot_id = ? AND client_msg_id = ?
					ORDER BY created_at ASC, msg_uid ASC, id ASC
				`, k.botID, k.clientMsgID)
				if err != nil {
					return err
				}
				var cands []cand
				for cRows.Next() {
					var c cand
					if err := cRows.Scan(&c.id, &c.msgUID, &c.createdAt, &c.botReadAt, &c.steered, &c.replyToJSON); err != nil {
						_ = cRows.Close()
						return err
					}
					cands = append(cands, c)
				}
				if err := cRows.Err(); err != nil {
					_ = cRows.Close()
					return err
				}
				_ = cRows.Close()
				if len(cands) <= 1 {
					continue
				}
				winner := cands[0]
				mergedReadAt := strings.TrimSpace(winner.botReadAt)
				mergedSteered := winner.steered
				mergedReplyTo := winner.replyToJSON
				for _, loser := range cands[1:] {
					if lr := strings.TrimSpace(loser.botReadAt); lr != "" && (mergedReadAt == "" || lr < mergedReadAt) {
						mergedReadAt = lr
					}
					if loser.steered != 0 {
						mergedSteered = 1
					}
					if mergedReplyTo == "" && loser.replyToJSON != "" {
						mergedReplyTo = loser.replyToJSON
					}
					if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, loser.id); err != nil {
						return err
					}
				}
				if mergedReadAt != strings.TrimSpace(winner.botReadAt) || mergedSteered != winner.steered || mergedReplyTo != winner.replyToJSON {
					if _, err := tx.Exec(`UPDATE messages SET bot_read_at = ?, steered = ?, reply_to_json = ? WHERE id = ?`, mergedReadAt, mergedSteered, mergedReplyTo, winner.id); err != nil {
						return err
					}
				}
			}
			if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationDedupeClientMsgID); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
		} else if err := setMetaMarker(db, metaKeyMigrationDedupeClientMsgID); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_client_msg_uniq ON messages(bot_id, client_msg_id) WHERE client_msg_id != ''`); err != nil {
		return err
	}
	return nil
}

type schemaColSpec struct{ name, ddl string }

var schemaMigrations = []struct {
	table   string
	cols    []schemaColSpec
	indexes []string
}{
	{table: "messages", cols: []schemaColSpec{{"media_json", "TEXT NOT NULL DEFAULT '[]'"}, {"stage_json", "TEXT NOT NULL DEFAULT ''"}, {"card_json", "TEXT NOT NULL DEFAULT ''"}, {"next_steps_json", "TEXT NOT NULL DEFAULT ''"}, {"generation_duration_ms", "INTEGER NOT NULL DEFAULT 0"}, {"client_msg_id", "TEXT NOT NULL DEFAULT ''"}, {"origin_host", "TEXT NOT NULL DEFAULT ''"}, {"steered", "INTEGER NOT NULL DEFAULT 0"}, {"bot_read_at", "TEXT NOT NULL DEFAULT ''"}, {"cold_reason", "TEXT NOT NULL DEFAULT ''"}, {"cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"context_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"first_step_context_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"cache_hit_rate", "REAL NOT NULL DEFAULT -1"}, {"rotation_json", "TEXT NOT NULL DEFAULT ''"}, {"reply_to_json", "TEXT NOT NULL DEFAULT ''"}, {"forwarded_from_json", "TEXT NOT NULL DEFAULT ''"}, {"model_fallback_json", "TEXT NOT NULL DEFAULT ''"}, {"notice_json", "TEXT NOT NULL DEFAULT ''"}, {"task_id", "TEXT NOT NULL DEFAULT ''"}, {"interrupted_reason", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "routine_runs", cols: []schemaColSpec{{"slot_key", "TEXT NOT NULL DEFAULT ''"}, {"harness", "TEXT NOT NULL DEFAULT ''"}, {"model_fallback_json", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "bot_tasks", cols: []schemaColSpec{{"workspace_id", "TEXT NOT NULL DEFAULT ''"}, {"isolation", "TEXT NOT NULL DEFAULT ''"}, {"worktree_branch", "TEXT NOT NULL DEFAULT ''"}, {"worktree_path", "TEXT NOT NULL DEFAULT ''"}, {"checkpoint_ref", "TEXT NOT NULL DEFAULT ''"}, {"base_ref", "TEXT NOT NULL DEFAULT ''"}, {"target_branch", "TEXT NOT NULL DEFAULT ''"}, {"land_to_main", "INTEGER NOT NULL DEFAULT 0"}, {"ripple_id", "TEXT NOT NULL DEFAULT ''"}, {"alias", "TEXT NOT NULL DEFAULT ''"}, {"role", "TEXT NOT NULL DEFAULT ''"}, {"group_name", "TEXT NOT NULL DEFAULT ''"}, {"last_read_seq", "INTEGER NOT NULL DEFAULT 0"}, {"forked_from", "TEXT NOT NULL DEFAULT ''"}, {"dispatch_seq", "INTEGER NOT NULL DEFAULT 0"}, {"reply_to_bot_id", "TEXT NOT NULL DEFAULT ''"}, {"reply_delivery", "TEXT NOT NULL DEFAULT ''"}, {"project_id", "TEXT NOT NULL DEFAULT ''"}, {"last_context_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_context_window_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_progress_at", "TEXT NOT NULL DEFAULT ''"}, {"current_action", "TEXT NOT NULL DEFAULT ''"}, {"stalled_at", "TEXT NOT NULL DEFAULT ''"}, {"stall_alert_card_id", "TEXT NOT NULL DEFAULT ''"}, {"recovery_state", "TEXT NOT NULL DEFAULT ''"}, {"recovery_summary", "TEXT NOT NULL DEFAULT ''"}, {"permission_clamp_json", "TEXT NOT NULL DEFAULT ''"}, {"status_reason_json", "TEXT NOT NULL DEFAULT ''"}, {"timeout_sec", "INTEGER NOT NULL DEFAULT 0"}, {"origin_host", "TEXT NOT NULL DEFAULT ''"}, {"updated_at", "TEXT NOT NULL DEFAULT ''"}, {"stall_meta_json", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "ripples", cols: []schemaColSpec{{"workdir", "TEXT NOT NULL DEFAULT ''"}, {"device_id", "TEXT NOT NULL DEFAULT ''"}, {"project_id", "TEXT NOT NULL DEFAULT ''"}, {"workspace_id", "TEXT NOT NULL DEFAULT ''"}, {"repo_root", "TEXT NOT NULL DEFAULT ''"}, {"target_branch", "TEXT NOT NULL DEFAULT ''"}, {"target_worktree_path", "TEXT NOT NULL DEFAULT ''"}, {"land_to_main", "INTEGER NOT NULL DEFAULT 0"}, {"setup_cmd", "TEXT NOT NULL DEFAULT ''"}, {"origin_host", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "ripple_posts", cols: []schemaColSpec{{"origin_host", "TEXT NOT NULL DEFAULT ''"}, {"post_uid", "TEXT NOT NULL DEFAULT ''"}}, indexes: []string{`CREATE UNIQUE INDEX IF NOT EXISTS idx_ripple_posts_uid ON ripple_posts(post_uid) WHERE post_uid != ''`}},
	{table: "sessions", cols: []schemaColSpec{{"last_cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_context_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_context_window_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_cache_touch_at", "TEXT NOT NULL DEFAULT ''"}, {"last_cache_ttl_sec", "INTEGER NOT NULL DEFAULT 0"}, {"provider", "TEXT NOT NULL DEFAULT ''"}, {"owner_host", "TEXT NOT NULL DEFAULT ''"}, {"parent_session_id", "TEXT NOT NULL DEFAULT ''"}, {"branch_from_msg_uid", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "cache_window_observations", cols: []schemaColSpec{{"bot_id", "TEXT NOT NULL DEFAULT ''"}, {"session_id", "TEXT NOT NULL DEFAULT ''"}, {"rotate_decision", "TEXT NOT NULL DEFAULT ''"}, {"source_key", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "context_rotations", cols: []schemaColSpec{{"ttl_source", "TEXT NOT NULL DEFAULT ''"}, {"warm_hit", "INTEGER NOT NULL DEFAULT -1"}, {"recalled_after", "INTEGER NOT NULL DEFAULT 0"}}},
	{table: "harness_bindings", cols: []schemaColSpec{{"last_provider", "TEXT NOT NULL DEFAULT ''"}, {"last_context_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_context_window_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"last_cache_ttl_sec", "INTEGER NOT NULL DEFAULT 0"}, {"host_id", "TEXT NOT NULL DEFAULT ''"}, {"injected_project_target", "TEXT NOT NULL DEFAULT ''"}, {"injected_project_digest", "TEXT NOT NULL DEFAULT ''"}, {"injected_projects_digest", "TEXT NOT NULL DEFAULT ''"}, {"focused_project_target", "TEXT NOT NULL DEFAULT ''"}, {"injected_agents_digest", "TEXT NOT NULL DEFAULT ''"}, {"injected_project_mem_digest", "TEXT NOT NULL DEFAULT ''"}, {"injected_platform_digest", "TEXT NOT NULL DEFAULT ''"}, {"last_cold_reason", "TEXT NOT NULL DEFAULT ''"}, {"last_compact_turn", "INTEGER NOT NULL DEFAULT 0"}, {"last_compact_at", "TEXT NOT NULL DEFAULT ''"}, {"last_compact_after_tokens", "INTEGER NOT NULL DEFAULT 0"}, {"compact_failures", "INTEGER NOT NULL DEFAULT 0"}, {"compact_low_gain", "INTEGER NOT NULL DEFAULT 0"}}},
	{table: "memory_docs", cols: []schemaColSpec{{"project_id", "TEXT NOT NULL DEFAULT ''"}, {"explicit", "INTEGER NOT NULL DEFAULT 0"}, {"evidence_count", "INTEGER NOT NULL DEFAULT 0"}, {"last_confirmed_at", "TEXT NOT NULL DEFAULT ''"}, {"meta_v", "INTEGER NOT NULL DEFAULT 0"}}},
	{table: "agent_deliveries", cols: []schemaColSpec{{"priority", "INTEGER NOT NULL DEFAULT 20"}, {"mode", "TEXT NOT NULL DEFAULT 'queue'"}}},
	{table: "deferred_wakeups", cols: []schemaColSpec{{"attempt_count", "INTEGER NOT NULL DEFAULT 0"}, {"lease_until", "TEXT NOT NULL DEFAULT ''"}, {"last_error", "TEXT NOT NULL DEFAULT ''"}, {"next_retry_at", "TEXT NOT NULL DEFAULT ''"}, {"origin_host", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "quota_alert_state", cols: []schemaColSpec{{"burn_fast_sent_at", "TEXT NOT NULL DEFAULT ''"}, {"reset_sent_at", "TEXT NOT NULL DEFAULT ''"}, {"last_observed_at", "TEXT NOT NULL DEFAULT ''"}}},
	{table: "turn_telemetry", cols: []schemaColSpec{
		{"harness", "TEXT NOT NULL DEFAULT ''"},
		{"provider", "TEXT NOT NULL DEFAULT ''"},
		{"model", "TEXT NOT NULL DEFAULT ''"},
		{"input_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"output_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"cache_read_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"cache_write_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"cache_write_1h_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"context_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"first_step_context_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"cache_hit_rate", "REAL NOT NULL DEFAULT -1"},
		{"passive_hit", "INTEGER NOT NULL DEFAULT -1"},
		{"idle_sec", "INTEGER NOT NULL DEFAULT -1"},
		{"effective_ttl_sec", "INTEGER NOT NULL DEFAULT 0"},
		{"rotate_decision", "TEXT NOT NULL DEFAULT ''"},
		{"cold_reason", "TEXT NOT NULL DEFAULT ''"},
		{"has_tools", "INTEGER NOT NULL DEFAULT 0"},
		{"duration_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"prompt_var_est_tokens", "INTEGER NOT NULL DEFAULT 0"},
		{"prompt_noisy", "INTEGER NOT NULL DEFAULT 0"},
		{"origin_host", "TEXT NOT NULL DEFAULT ''"},
	}},
	{table: "bot_read_state", cols: []schemaColSpec{
		{"last_read_at", "TEXT NOT NULL DEFAULT ''"},
		{"last_read_msg_id", "TEXT NOT NULL DEFAULT ''"},
		{"manual_unread", "INTEGER NOT NULL DEFAULT 0"},
		{"manual_unread_at", "TEXT NOT NULL DEFAULT ''"},
		{"updated_at", "TEXT NOT NULL DEFAULT ''"},
		{"origin_host", "TEXT NOT NULL DEFAULT ''"},
	}},
	{table: "ripples", cols: []schemaColSpec{
		{"base_ref", "TEXT NOT NULL DEFAULT ''"},
	}},
	{table: "bot_pinned_artifacts", cols: []schemaColSpec{
		{"title", "TEXT NOT NULL DEFAULT ''"},
		{"mime_type", "TEXT NOT NULL DEFAULT ''"},
		{"pinned_by", "TEXT NOT NULL DEFAULT 'user'"},
		{"pinned_at", "TEXT NOT NULL DEFAULT ''"},
		{"updated_at", "TEXT NOT NULL DEFAULT ''"},
		{"deleted", "INTEGER NOT NULL DEFAULT 0"},
		{"origin_host", "TEXT NOT NULL DEFAULT ''"},
	}},
	{table: "sync_conflicts", cols: []schemaColSpec{
		{"winner_host", "TEXT NOT NULL DEFAULT ''"},
		{"conflict_host", "TEXT NOT NULL DEFAULT ''"},
		{"resolved_by", "TEXT NOT NULL DEFAULT ''"},
	}},
}

// Phase 2: Additive column migrations across all tables in schemaMigrations.
// Index creation is intentionally deferred to Phase 3 (ensureSchemaIndexes) so
// every table has its final columns before any index is created.
func ensureSchemaMigrations(db *sql.DB) error {
	for _, m := range schemaMigrations {
		if len(m.cols) == 0 {
			continue
		}
		rows, err := db.Query(`PRAGMA table_info(` + m.table + `)`)
		if err != nil {
			return fmt.Errorf("migrate %s: %w", m.table, err)
		}
		existing := make(map[string]bool, 32)
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctyp string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
				_ = rows.Close()
				return fmt.Errorf("migrate %s: %w", m.table, err)
			}
			existing[name] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("migrate %s: %w", m.table, err)
		}
		_ = rows.Close()
		for _, col := range m.cols {
			if !existing[col.name] {
				if _, err := db.Exec(`ALTER TABLE ` + m.table + ` ADD COLUMN ` + col.name + ` ` + col.ddl); err != nil {
					return fmt.Errorf("migrate %s.%s: %w", m.table, col.name, err)
				}
			}
		}
	}
	return nil
}
func newSessionID() string { return formatTimedRandID("ses_") }
func (s *Store) newMessageUID() string {
	return formatTimedSeqID("msg_", s.seq.Add(1))
}
func roundCost(v float64) float64 { return math.Round(v*1e6) / 1e6 }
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
	if s = strings.TrimSpace(s); s == "" {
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
		if entries, err := os.ReadDir(s.legacyMessagesDir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") {
					continue
				}
				botID := strings.TrimSuffix(ent.Name(), ".jsonl")
				if msgs := readLegacyJSONL(filepath.Join(s.legacyMessagesDir, ent.Name()), botID); len(msgs) > 0 {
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
			id, createdAt := newSessionID(), nonEmpty(activeRec.CreatedAt, now)
			lastAt := nonEmpty(activeRec.LastActiveAt, createdAt)
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
				VALUES (?, ?, ?, '', '', 'active', '', ?, ?, ?, ?, '')
			`, id, botID, activeRec.SessionID, activeRec.TurnCount, roundCost(activeRec.TotalCostUSD), createdAt, lastAt); err != nil {
				return err
			}
			continue
		}
		segments, activeClaimed := splitLegacySegments(msgs), false
		for idx, seg := range segments {
			isLast, runtimeID := idx == len(segments)-1, seg.runtimeSessionID
			if runtimeID == "" && isLast && hasActive {
				runtimeID = activeRec.SessionID
			}
			hubID, status, lastErr, hasResetMarker := fmt.Sprintf("ses_legacy_%s_%d_%d", botID, time.Now().UTC().UnixMilli(), idx+1), "superseded", "", false
			for _, m := range seg.msgs {
				if m.Role == "system" && (strings.HasPrefix(m.Text, "Session reset") || strings.HasPrefix(m.Text, "Session 已重置")) { // i18n:allow-cjk
					hasResetMarker = true
				}
				if m.Role == "system" && m.From == "error" {
					lastErr = m.Text
				}
			}
			if isLast && hasActive && !hasResetMarker && (activeRec.SessionID == "" || runtimeID == "" || activeRec.SessionID == runtimeID) {
				status, activeClaimed = "active", true
			} else if hasResetMarker {
				status = "reset"
			} else if lastErr != "" {
				status = "error"
			}
			createdAt := seg.msgs[0].CreatedAt
			createdAt = cmp.Or(createdAt, now)
			lastAt := seg.msgs[len(seg.msgs)-1].CreatedAt
			lastAt = cmp.Or(lastAt, createdAt)
			endedAt, title, turn := zzPick(status != "active", lastAt, ""), "", 0
			var totalCost float64
			for i := range seg.msgs {
				m := &seg.msgs[i]
				if m.Role == "user" || (m.Role == "bot_in" && m.From != "" && !strings.HasPrefix(m.From, "bot:") || m.Role == "bot_in") {
					if m.Role == "user" || (m.Role == "bot_in" && m.To == "") {
						turn++
						if title == "" {
							title = CleanAutoTitle(m.Text, 120)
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
				mCreated, toolsJSON := nonEmpty(m.CreatedAt, createdAt), "[]"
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
			id, createdAt := newSessionID(), nonEmpty(activeRec.CreatedAt, now)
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
		out, cur, curRuntime = append(out, legacySegment{runtimeSessionID: curRuntime, msgs: cur}), nil, ""
	}
	for _, m := range msgs {
		msgRuntime, isReset := strings.TrimSpace(m.SessionID), m.Role == "system" && (strings.HasPrefix(m.Text, "Session reset") || strings.HasPrefix(m.Text, "Session 已重置")) // i18n:allow-cjk
		if isReset && msgRuntime == "" {
			if extracted := extractLegacyResetSessionID(m.Text); extracted != "" {
				msgRuntime = strings.TrimSpace(extracted)
			}
		}
		if msgRuntime != "" && curRuntime != "" && msgRuntime != curRuntime {
			if !isReset {
				flush()
			}
		}
		if cur = append(cur, m); msgRuntime != "" && curRuntime == "" {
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
		m.BotID, all = cmp.Or(m.BotID, botID), append(all, m)
	}
	return all
}
func nonEmpty(a, b string) string { return zzPick(strings.TrimSpace(a) != "", a, b) }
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

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}
func decodeJSONSlice[T any](raw string) []T {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []T
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}
func decodeJSONPtr[T any](raw string, valid func(*T) bool) *T {
	if raw = strings.TrimSpace(raw); raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var out T
	if json.Unmarshal([]byte(raw), &out) != nil || (valid != nil && !valid(&out)) {
		return nil
	}
	return &out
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
func scanSessionRow(scanner rowScanner) (SessionRecord, error) {
	var rec SessionRecord
	var hubID, runtimeID string
	if err := scanner.Scan(&hubID, &rec.BotID, &runtimeID, &rec.Harness, &rec.Provider, &rec.Model, &rec.Status, &rec.Title, &rec.LastError, &rec.HandoffNote, &rec.TurnCount, &rec.TotalCostUSD, &rec.LastInputTokens, &rec.LastCacheReadTokens, &rec.LastCacheWriteTokens, &rec.LastContextTokens, &rec.LastContextWindowTokens, &rec.LastCacheTouchAt, &rec.LastCacheTTLSec, &rec.OwnerHost, &rec.CreatedAt, &rec.LastActiveAt, &rec.EndedAt); err != nil {
		return SessionRecord{}, err
	}
	rec.ID, rec.RuntimeSessionID = hubID, runtimeID
	rec.SessionID = nonEmpty(runtimeID, hubID)
	return rec, nil
}
func toSummary(rec SessionRecord) SessionSummary {
	return SessionSummary{SessionID: rec.ID, RuntimeSessionID: rec.RuntimeSessionID, BotID: rec.BotID, Harness: rec.Harness, Provider: rec.Provider, Model: rec.Model, Status: rec.Status, Title: rec.Title, LastError: rec.LastError, HandoffNote: rec.HandoffNote, TurnCount: rec.TurnCount, TotalCostUSD: rec.TotalCostUSD, LastInputTokens: rec.LastInputTokens, LastCacheReadTokens: rec.LastCacheReadTokens, LastCacheWriteTokens: rec.LastCacheWriteTokens, LastContextTokens: rec.LastContextTokens, LastContextWindowTokens: rec.LastContextWindowTokens, LastCacheTouchAt: rec.LastCacheTouchAt, CreatedAt: rec.CreatedAt, LastActiveAt: rec.LastActiveAt, EndedAt: rec.EndedAt}
}
func scanMessageRow(scanner rowScanner) (ChatMessage, error) {
	var m ChatMessage
	var mediaJSON, stageJSON, cardJSON, nextStepsJSON, toolsJSON string
	var cacheHitRate float64
	var rotationJSON, replyToJSON, forwardedFromJSON, modelFallbackJSON, noticeJSON string
	var steeredInt int
	var coldReason string
	if err := scanner.Scan(&m.ID, &m.SessionID, &m.BotID, &m.Turn, &m.Role, &m.From, &m.To, &m.Text, &mediaJSON, &stageJSON, &cardJSON, &nextStepsJSON, &toolsJSON, &m.DurationMs, &m.GenerationDurationMs, &m.CostUSD, &m.InputTokens, &m.OutputTokens, &m.CacheReadTokens, &m.CacheWriteTokens, &m.ContextTokens, &m.FirstStepContextTokens, &cacheHitRate, &rotationJSON, &replyToJSON, &forwardedFromJSON, &modelFallbackJSON, &noticeJSON, &m.ClientMsgID, &m.OriginHost, &steeredInt, &m.BotReadAt, &coldReason, &m.TaskID, &m.InterruptedReason, &m.CreatedAt); err != nil {
		return ChatMessage{}, err
	}
	m.Steered = steeredInt != 0
	m.ColdReason = ColdReason(coldReason)
	m.InterruptedReason = strings.TrimSpace(m.InterruptedReason)
	m.Interrupted = m.InterruptedReason != ""
	m.Media = decodeMediaJSON(mediaJSON)
	m.Stage = decodeStageJSON(stageJSON)
	m.Card = decodeCardJSON(cardJSON)
	m.NextSteps = decodeNextStepsJSON(nextStepsJSON)
	if m.Tools = decodeToolsJSON(toolsJSON); cacheHitRate >= 0 {
		v := cacheHitRate
		m.CacheHitRate = &v
	}
	m.Rotation = decodeRotationJSON(rotationJSON)
	m.ReplyTo = decodeReplyToJSON(replyToJSON)
	m.ForwardedFrom = decodeForwardedFromJSON(forwardedFromJSON)
	m.ModelFallback = decodeModelFallbackJSON(modelFallbackJSON)
	m.Notice = decodeLocalizedNoticeJSON(noticeJSON)
	return m, nil
}
func encodeLocalizedNoticeJSON(n *LocalizedNotice) string {
	if n == nil || !n.HasContent() {
		return ""
	}
	b, err := json.Marshal(n)
	if err != nil {
		return ""
	}
	return string(b)
}
func decodeLocalizedNoticeJSON(raw string) *LocalizedNotice {
	return decodeJSONPtr(raw, func(n *LocalizedNotice) bool {
		return n.HasContent()
	})
}
func encodeModelFallbackJSON(f *ModelFallbackInfo) string {
	if f == nil || !f.HasContent() {
		return ""
	}
	b, err := json.Marshal(f)
	if err != nil {
		return ""
	}
	return string(b)
}
func decodeModelFallbackJSON(raw string) *ModelFallbackInfo {
	return decodeJSONPtr(raw, func(f *ModelFallbackInfo) bool {
		return f.HasContent()
	})
}
func decodeNextStepsJSON(raw string) *NextStepCard {
	return decodeJSONPtr(raw, func(c *NextStepCard) bool { return len(c.Options) > 0 })
}
func decodeReplyToJSON(raw string) *MessageReplyTo {
	return decodeJSONPtr(raw, func(r *MessageReplyTo) bool { return strings.TrimSpace(r.MessageID) != "" })
}
func decodeForwardedFromJSON(raw string) *MessageForwardedFrom {
	return decodeJSONPtr(raw, func(f *MessageForwardedFrom) bool {
		return strings.TrimSpace(f.BotID) != "" || strings.TrimSpace(f.MessageID) != ""
	})
}
func decodeRotationJSON(raw string) *ContextRotationRecord {
	return decodeJSONPtr[ContextRotationRecord](raw, nil)
}
func decodeMediaJSON(raw string) []MessageMedia {
	return decodeJSONSlice[MessageMedia](raw)
}
func decodeStageJSON(raw string) *StageRef {
	return decodeJSONPtr(raw, func(s *StageRef) bool { return strings.TrimSpace(s.Kind) != "" })
}
func decodeCardJSON(raw string) *ChatCard {
	return decodeJSONPtr(raw, func(c *ChatCard) bool { return strings.TrimSpace(c.Title) != "" })
}

type pooledStageJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var stageJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledStageJSONEncoder{}
		p.buf.Grow(512)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

func (s *Store) UpsertBotLatestStage(botID string, ref StageRef) error {
	if s == nil || s.db == nil || strings.TrimSpace(botID) == "" {
		return nil
	}
	p := stageJSONEncPool.Get().(*pooledStageJSONEncoder)
	p.buf.Reset()
	if err := p.enc.Encode(&ref); err != nil {
		if p.buf.Cap() <= 64<<10 {
			p.buf.Reset()
			stageJSONEncPool.Put(p)
		}
		return err
	}
	raw := p.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	stageJSON := string(raw)
	if p.buf.Cap() <= 64<<10 {
		p.buf.Reset()
		stageJSONEncPool.Put(p)
	}
	now := ref.CreatedAt
	if now == "" {
		now = formatFixedUTC(time.Now())
	}
	var err error
	if st := s.getLazyStmt(lazyStmtUpsertBotLatestStage); st != nil {
		_, err = st.Exec(botID, stageJSON, now)
	} else {
		_, err = s.db.Exec(
			`
			INSERT INTO bot_stage_latest(bot_id, stage_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(bot_id) DO UPDATE SET stage_json = excluded.stage_json, updated_at = excluded.updated_at
		`,
			botID, stageJSON, now,
		)
	}
	if err == nil {
		s.latestStageCache.bump()
	}
	return err
}
func (s *Store) GetBotLatestStage(botID string) (*StageRef, bool) {
	if s == nil || s.reader() == nil || strings.TrimSpace(botID) == "" {
		return nil, false
	}
	if cached, ver, hit := s.latestStageCache.get(botID); hit {
		if cached == nil {
			return nil, false
		}
		return cloneStageRef(cached), true
	} else {
		var raw string
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtGetBotLatestStage); st != nil {
			row = st.QueryRow(botID)
		} else {
			row = s.reader().QueryRow(`SELECT stage_json FROM bot_stage_latest WHERE bot_id = ? LIMIT 1`, botID)
		}
		if err := row.Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				s.latestStageCache.put(botID, ver, nil, 64)
			}
			return nil, false
		}
		ref := decodeStageJSON(raw)
		if ref == nil {
			s.latestStageCache.put(botID, ver, nil, 64)
			return nil, false
		}
		s.latestStageCache.put(botID, ver, cloneStageRef(ref), 64)
		return ref, true
	}
}
func (s *Store) DeleteBotLatestStage(botID string) error {
	if s == nil || s.db == nil || strings.TrimSpace(botID) == "" {
		return nil
	}
	var err error
	if st := s.getLazyStmt(lazyStmtDeleteBotLatestStage); st != nil {
		_, err = st.Exec(botID)
	} else {
		_, err = s.db.Exec(`DELETE FROM bot_stage_latest WHERE bot_id = ?`, botID)
	}
	if err == nil {
		s.latestStageCache.bump()
	}
	return err
}
func isValidMsgRowID(id string) (int64, bool) {
	if !strings.HasPrefix(id, "row_") {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "row_"), 10, 64)
	return n, err == nil
}
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
func lowerASCIIByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
func indexCaseInsensitiveASCII(haystack, needle string) int {
	nLen := len(needle)
	if nLen == 0 {
		return 0
	}
	hLen := len(haystack)
	if nLen > hLen {
		return -1
	}
	first := lowerASCIIByte(needle[0])
	limit := hLen - nLen
	for i := 0; i <= limit; i++ {
		if lowerASCIIByte(haystack[i]) != first {
			continue
		}
		matched := true
		for j := 1; j < nLen; j++ {
			if lowerASCIIByte(haystack[i+j]) != lowerASCIIByte(needle[j]) {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
func isCleanSingleSpacedASCII(s string) bool {
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return false
		}
		if c == ' ' {
			if prevSpace {
				return false
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			return false
		} else {
			prevSpace = false
		}
	}
	return true
}
func containsCaseInsensitive(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	if isASCIIString(needle) && isASCIIString(haystack) {
		return indexCaseInsensitiveASCII(haystack, needle) >= 0
	}
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}
func buildSnippetExcerpt(text, query string, maxRunes int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	clean := trimmed
	asciiClean := isCleanSingleSpacedASCII(trimmed)
	if !asciiClean {
		clean = strings.Join(strings.Fields(trimmed), " ")
	}
	if len(clean) <= maxRunes {
		return clean
	}
	if !asciiClean && utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	q := strings.TrimSpace(query)
	if q != "" {
		byteIdx := -1
		if asciiClean && isASCIIString(q) {
			byteIdx = indexCaseInsensitiveASCII(clean, q)
		} else {
			byteIdx = strings.Index(strings.ToLower(clean), strings.ToLower(q))
		}
		if byteIdx >= 0 {
			if asciiClean {
				half := maxRunes / 2
				start := byteIdx - half
				if start < 0 {
					start = 0
				}
				end := start + maxRunes
				if end > len(clean) {
					end = len(clean)
					if start = end - maxRunes; start < 0 {
						start = 0
					}
				}
				prefix, suffix := "", ""
				if start > 0 {
					prefix = "…"
				}
				if end < len(clean) {
					suffix = "…"
				}
				if prefix == "" && suffix == "" {
					return clean[start:end]
				}
				return prefix + clean[start:end] + suffix
			}
			runes := []rune(clean)
			runeIdx, half := utf8.RuneCountInString(clean[:byteIdx]), maxRunes/2
			start := runeIdx - half
			if start < 0 {
				start = 0
			}
			end := start + maxRunes
			if end > len(runes) {
				end = len(runes)
				if start = end - maxRunes; start < 0 {
					start = 0
				}
			}
			prefix, suffix := "", ""
			if start > 0 {
				prefix = "…"
			}
			if end < len(runes) {
				suffix = "…"
			}
			return prefix + string(runes[start:end]) + suffix
		}
	}
	if asciiClean {
		return clean[:maxRunes-1] + "…"
	}
	runes := []rune(clean)
	return string(runes[:maxRunes-1]) + "…"
}
func truncateMessageText(m *ChatMessage, maxChars int) {
	if maxChars <= 0 || len(m.Text) <= maxChars {
		return
	}
	s := m.Text
	runeCount := 0
	cutByte := -1
	for i := 0; i < len(s); {
		if runeCount == maxChars {
			cutByte = i
			break
		}
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
		}
		runeCount++
	}
	if cutByte < 0 {
		return
	}
	omitted := utf8.RuneCountInString(s[cutByte:])
	m.Text = s[:cutByte] + fmt.Sprintf("\n[...truncated %d chars, messageId=%s]", omitted, m.ID)
}
