package state

import (
	"bot-hub/internal/eventlog"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestModelFallbackSQLiteMigrationAndPersistence(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "legacy_no_model_fallback.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)

	legacyDDL := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO meta(key, value) VALUES ('schema_fingerprint_v1', 'stale-pre-model-fallback');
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
  media_json TEXT NOT NULL DEFAULT '[]',
  stage_json TEXT NOT NULL DEFAULT '',
  card_json TEXT NOT NULL DEFAULT '',
  next_steps_json TEXT NOT NULL DEFAULT '',
  tools_json TEXT NOT NULL DEFAULT '[]',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  generation_duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  context_tokens INTEGER NOT NULL DEFAULT 0,
  first_step_context_tokens INTEGER NOT NULL DEFAULT 0,
  cache_hit_rate REAL NOT NULL DEFAULT -1,
  rotation_json TEXT NOT NULL DEFAULT '',
  reply_to_json TEXT NOT NULL DEFAULT '',
  forwarded_from_json TEXT NOT NULL DEFAULT '',
  client_msg_id TEXT NOT NULL DEFAULT '',
  origin_host TEXT NOT NULL DEFAULT '',
  steered INTEGER NOT NULL DEFAULT 0,
  bot_read_at TEXT NOT NULL DEFAULT '',
  cold_reason TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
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
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  injected_at TEXT NOT NULL DEFAULT '',
  slot_key TEXT NOT NULL DEFAULT ''
);
INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, created_at)
VALUES ('msg_old_1', 'ses_1', 'ops', 1, 'assistant', 'routine:Legacy', '', 'Legacy output', '2026-12-30T10:00:00.000000000Z');
`
	_, err = rawDB.Exec(legacyDDL)
	tbMust(t, err)
	tbMust(t, rawDB.Close())

	st, err := NewStore(dbPath)
	tbMust(t, err)
	defer st.Close()

	msgCols := queryTableColumns(t, st.DB(), "messages")
	tbFailIf(t, !msgCols["model_fallback_json"], "expected model_fallback_json on upgraded messages table")
	runCols := queryTableColumns(t, st.DB(), "routine_runs")
	tbFailIf(t, !runCols["model_fallback_json"], "expected model_fallback_json on upgraded routine_runs table")

	// Legacy message remains intact with nil ModelFallback.
	oldMsg, ok, err := st.GetMessageByUID("msg_old_1")
	tbFailIf(t, err != nil || !ok || oldMsg.ModelFallback != nil || oldMsg.Text != "Legacy output", "legacy row corrupted: ok=%v err=%v msg=%+v", ok, err, oldMsg)

	fb := &ModelFallbackInfo{
		FromHarness:     "pi",
		FromModel:       "magpie/auto/deepseek-v4.1-flash:high",
		FromDisplayName: "DeepSeek V4.1 Flash",
		ToHarness:       "claude",
		ToModel:         "claude-sonnet-4-6",
		ToDisplayName:   "Claude Sonnet 4.6",
		Tier:            "global_default",
		RoutineName:     "Morning Patrol",
	}

	saved, err := st.AppendMessage(ChatMessage{
		BotID:         "ops",
		SessionID:     "ses_1",
		Turn:          2,
		Role:          "assistant",
		From:          "routine:Morning Patrol",
		Text:          "All checks green.",
		ModelFallback: fb,
	})
	tbMust(t, err)
	tbFailIf(t, saved.ModelFallback == nil || saved.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash" || saved.ModelFallback.ToDisplayName != "Claude Sonnet 4.6", "AppendMessage lost ModelFallback: %+v", saved)

	byUID, ok, err := st.GetMessageByUID(saved.ID)
	tbFailIf(t, err != nil || !ok || byUID.ModelFallback == nil || byUID.ModelFallback.ToModel != "claude-sonnet-4-6", "GetMessageByUID lost ModelFallback: %+v", byUID)

	page, err := st.ListMessagesPage("ops", MessagePageOptions{AroundID: saved.ID, Before: 5, After: 5})
	tbFailIf(t, err != nil || len(page.Messages) != 2 || page.Messages[1].ModelFallback == nil || page.Messages[1].ModelFallback.FromModel != fb.FromModel, "ListMessagesPage lost ModelFallback: %+v", page.Messages)

	savedRun, err := st.RecordRoutineRun(RoutineRun{
		ID:            "tsk_fb_1",
		BotID:         "ops",
		RoutineID:     "morning",
		RoutineName:   "Morning Patrol",
		Trigger:       "schedule",
		Status:        "ok",
		Delivery:      "receipt",
		Harness:       "claude",
		Model:         "claude-sonnet-4-6",
		ModelFallback: fb,
		Output:        "All checks green.",
	})
	tbMust(t, err)
	tbFailIf(t, savedRun.ModelFallback == nil || savedRun.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash", "RecordRoutineRun lost ModelFallback: %+v", savedRun)

	runs, err := st.ListRoutineRuns("ops", "morning", 5)
	tbFailIf(t, err != nil || len(runs) != 1 || runs[0].ModelFallback == nil || runs[0].ModelFallback.ToDisplayName != "Claude Sonnet 4.6", "ListRoutineRuns lost ModelFallback: %+v", runs)

	// JSONL fallback MessageStore roundtrip preserves ModelFallback cleanly.
	jsonlStore, err := NewMessageStore(t.TempDir())
	tbMust(t, err)
	_, err = jsonlStore.Append(saved)
	tbMust(t, err)
	listedJSONL, err := jsonlStore.List("ops", 10)
	tbMust(t, err)
	tbFailIf(t, len(listedJSONL) != 1 || listedJSONL[0].ModelFallback == nil || listedJSONL[0].ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash", "JSONL MessageStore lost ModelFallback: %+v", listedJSONL)
}

// TestModelFallbackHeterogeneousDualNodeConvergence verifies 3+ rounds of sync
// between a new node (emitting ModelFallbackJSON) and a legacy node (whose rows
// omit ModelFallbackJSON), ensuring lossless metadata upgrade and zero churn
// from round 2 onward.
func TestModelFallbackHeterogeneousDualNodeConvergence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dirNew := t.TempDir()
	dirOld := t.TempDir()
	storeNew, err := NewStore(filepath.Join(dirNew, "new.db"))
	tbMust(t, err)
	defer storeNew.Close()
	storeOld, err := NewStore(filepath.Join(dirOld, "old.db"))
	tbMust(t, err)
	defer storeOld.Close()

	_, privNew, err := ed25519.GenerateKey(nil)
	tbMust(t, err)
	logNew, err := eventlog.Open(filepath.Join(dirNew, "eventlog.db"), privNew)
	tbMust(t, err)
	defer logNew.Close()
	bridgeNew := NewEventLogBridge(storeNew, logNew, "host-new")

	_, privOld, err := ed25519.GenerateKey(nil)
	tbMust(t, err)
	logOld, err := eventlog.Open(filepath.Join(dirOld, "eventlog.db"), privOld)
	tbMust(t, err)
	defer logOld.Close()
	bridgeOld := NewEventLogBridge(storeOld, logOld, "host-old")

	fb := &ModelFallbackInfo{
		FromHarness:     "pi",
		FromModel:       "magpie/auto/deepseek-v4.1-flash:high",
		FromDisplayName: "DeepSeek V4.1 Flash",
		ToHarness:       "claude",
		ToModel:         "claude-sonnet-4-6",
		ToDisplayName:   "Claude Sonnet 4.6",
		Tier:            "global_default",
		RoutineName:     "Hourly Check",
	}

	// New node writes message & routine run with structured ModelFallback.
	newMsg, evNew, err := bridgeNew.AppendAndRecordMessage(ctx, ChatMessage{
		ID:            "msg_new_fb_1",
		BotID:         "ops",
		Role:          "assistant",
		From:          "routine:Hourly Check",
		Text:          "Healthy.",
		ModelFallback: fb,
		OriginHost:    "host-new",
	})
	tbMust(t, err)
	_, err = storeNew.RecordRoutineRun(RoutineRun{
		ID:            "tsk_new_fb_1",
		BotID:         "ops",
		RoutineID:     "hourly",
		RoutineName:   "Hourly Check",
		Status:        "ok",
		Harness:       "claude",
		Model:         "claude-sonnet-4-6",
		ModelFallback: fb,
		Output:        "Healthy.",
	})
	tbMust(t, err)

	// Legacy node writes an older message without ModelFallback (simulated as stripped JSON).
	_, err = storeOld.AppendMessage(ChatMessage{
		ID:         "msg_old_legacy_1",
		BotID:      "ops",
		Role:       "assistant",
		From:       "routine:Legacy Check",
		Text:       "Legacy ok.",
		OriginHost: "host-old",
	})
	tbMust(t, err)

	// Simulate legacy node also holding a stale copy of msg_new_fb_1 WITHOUT modelFallbackJson,
	// then receiving full SyncMessageRow from new node; plus multi-round cursor sync.
	var legacyCursorNewToOld, legacyCursorOldToNew int64
	var runCursorNewToOld string

	for round := 1; round <= 4; round++ {
		// 1. Export from New -> Old (simulating legacy wire JSON decode/encode)
		rowsNewToOld, nextNewToOld, err := storeNew.ExportMessagesSinceExcludingOrigin(legacyCursorNewToOld, 100, "host-old")
		tbMust(t, err)
		legacyCursorNewToOld = nextNewToOld
		rawWire, err := json.Marshal(rowsNewToOld)
		tbMust(t, err)
		var decodedNewToOld []SyncMessageRow
		tbMust(t, json.Unmarshal(rawWire, &decodedNewToOld))
		impNewToOld, err := storeOld.ImportMessagesDetailed(decodedNewToOld)
		tbMust(t, err)

		// 2. Export routine runs New -> Old
		runsNewToOld, nextRunCur, err := storeNew.ExportRoutineRunsSince(runCursorNewToOld, 100)
		tbMust(t, err)
		runCursorNewToOld = nextRunCur
		impRuns, err := storeOld.ImportRoutineRuns(runsNewToOld)
		tbMust(t, err)

		// 3. Export from Old -> New (simulate old node stripping modelFallbackJson on wire)
		rowsOldToNew, nextOldToNew, err := storeOld.ExportMessagesSinceExcludingOrigin(legacyCursorOldToNew, 100, "host-new")
		tbMust(t, err)
		legacyCursorOldToNew = nextOldToNew
		for i := range rowsOldToNew {
			rowsOldToNew[i].ModelFallbackJSON = ""
		}
		impOldToNew, err := storeNew.ImportMessagesDetailed(rowsOldToNew)
		tbMust(t, err)

		// 4. EventLog replay idempotency on Old
		repRes, err := bridgeOld.ReplayMessageEvents([]eventlog.Event{evNew})
		tbMust(t, err)

		if round == 1 {
			tbFailIf(t, impNewToOld.Affected != 1 || impRuns != 1 || impOldToNew.Affected != 1,
				"round 1 expected 1 msg each way & 1 run, got new->old=%d runs=%d old->new=%d", impNewToOld.Affected, impRuns, impOldToNew.Affected)
			tbFailIf(t, repRes.Imported != 0, "round 1 eventlog replay after cursor import should be 0 (idempotent), got %d", repRes.Imported)
		} else {
			tbFailIf(t, len(rowsNewToOld) != 0 || len(runsNewToOld) != 0 || len(rowsOldToNew) != 0 || impNewToOld.Affected != 0 || impRuns != 0 || impOldToNew.Affected != 0 || repRes.Imported != 0,
				"round %d must converge with zero churn, got rowsN2O=%d runsN2O=%d rowsO2N=%d impN2O=%d impRuns=%d impO2N=%d rep=%d",
				round, len(rowsNewToOld), len(runsNewToOld), len(rowsOldToNew), impNewToOld.Affected, impRuns, impOldToNew.Affected, repRes.Imported)
		}
	}

	// Verify both nodes converged with intact ModelFallback metadata (legacy sync never erased it).
	gotOnOld, ok, err := storeOld.GetMessageByUID(newMsg.ID)
	tbFailIf(t, err != nil || !ok || gotOnOld.ModelFallback == nil || gotOnOld.ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash" || gotOnOld.ModelFallback.ToDisplayName != "Claude Sonnet 4.6",
		"old node missing synced ModelFallback: %+v", gotOnOld)
	gotOnNew, ok, err := storeNew.GetMessageByUID(newMsg.ID)
	tbFailIf(t, err != nil || !ok || gotOnNew.ModelFallback == nil || gotOnNew.ModelFallback.ToModel != "claude-sonnet-4-6",
		"new node lost ModelFallback after legacy roundtrip: %+v", gotOnNew)
	runsOnOld, err := storeOld.ListRoutineRuns("ops", "hourly", 5)
	tbFailIf(t, err != nil || len(runsOnOld) != 1 || runsOnOld[0].ModelFallback == nil || runsOnOld[0].ModelFallback.FromDisplayName != "DeepSeek V4.1 Flash",
		"old node missing synced RoutineRun.ModelFallback: %+v", runsOnOld)
}
