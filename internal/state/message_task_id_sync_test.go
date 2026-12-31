package state

import (
	"bot-hub/internal/eventlog"
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestMessageTaskIDSQLiteMigration(t *testing.T) {
	t.Parallel()

	t.Run("ensureMessagesSyncColumns_legacy_table", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "legacy_sync_cols.db")
		rawDB, err := sql.Open("sqlite", dbPath)
		tbMust(t, err)
		defer rawDB.Close()

		_, err = rawDB.Exec(`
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
  created_at TEXT NOT NULL
);`)
		tbMust(t, err)

		tbMust(t, ensureMessagesSyncColumns(rawDB))
		// Second call must be idempotent.
		tbMust(t, ensureMessagesSyncColumns(rawDB))

		cols := queryTableColumns(t, rawDB, "messages")
		tbFailIf(t, !cols["task_id"], "expected ensureMessagesSyncColumns to add task_id column")
	})

	t.Run("in_place_upgrade_without_task_id_column", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "legacy_no_task_id.db")
		rawDB, err := sql.Open("sqlite", dbPath)
		tbMust(t, err)

		legacyDDL := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO meta(key, value) VALUES ('schema_fingerprint_v1', 'stale-pre-task-id-fingerprint');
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
  created_at TEXT NOT NULL
);
INSERT INTO sessions(id, bot_id, status, title, created_at, last_active_at)
VALUES ('ses_legacy_1', 'alice', 'active', 'Legacy Chat', '2026-12-30T10:00:00.000000000Z', '2026-12-30T10:00:05.000000000Z');
INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, created_at)
VALUES ('msg_legacy_1', 'ses_legacy_1', 'alice', 1, 'user', 'user', '', 'legacy message before task_id', '2026-12-30T10:00:00.000000000Z');
`
		_, err = rawDB.Exec(legacyDDL)
		tbMust(t, err)
		tbMust(t, rawDB.Close())

		st, err := NewStore(dbPath)
		tbMust(t, err)

		cols := queryTableColumns(t, st.DB(), "messages")
		tbFailIf(t, !cols["task_id"], "expected upgraded messages table to have task_id column")

		legacyMsg, ok, err := st.GetMessageByUID("msg_legacy_1")
		tbFailIf(t, err != nil || !ok || legacyMsg.TaskID != "" || legacyMsg.Text != "legacy message before task_id", "legacy row corrupted after upgrade: ok=%v err=%v msg=%+v", ok, err, legacyMsg)

		saved, err := st.AppendMessage(ChatMessage{
			BotID:     "alice",
			SessionID: "ses_legacy_1",
			Turn:      2,
			Role:      "bot_out",
			From:      "bot:alice",
			To:        "bot:bob",
			Text:      "please audit release",
			TaskID:    "tsk_migrated_100",
		})
		tbMust(t, err)
		tbFailIf(t, saved.TaskID != "tsk_migrated_100", "AppendMessage lost TaskID: %+v", saved)

		byUID, ok, err := st.GetMessageByUID(saved.ID)
		tbFailIf(t, err != nil || !ok || byUID.TaskID != "tsk_migrated_100", "GetMessageByUID lost TaskID: ok=%v err=%v msg=%+v", ok, err, byUID)

		listed, err := st.ListMessages("alice", 10)
		tbFailIf(t, err != nil || len(listed) != 2 || listed[0].TaskID != "" || listed[1].TaskID != "tsk_migrated_100", "ListMessages mismatch: err=%v msgs=%+v", err, listed)

		page, err := st.ListMessagesPage("alice", MessagePageOptions{AroundID: saved.ID, Before: 5, After: 5})
		tbFailIf(t, err != nil || len(page.Messages) != 2 || page.Messages[1].TaskID != "tsk_migrated_100", "ListMessagesPage around lost TaskID: err=%v page=%+v", err, page)

		collab, err := st.ListCollabMessages("alice", "bob", 10)
		tbFailIf(t, err != nil || len(collab) != 1 || collab[0].TaskID != "tsk_migrated_100", "ListCollabMessages lost TaskID: err=%v collab=%+v", err, collab)

		exported, _, err := st.ExportMessagesSince(0, 10)
		tbFailIf(t, err != nil || len(exported) != 2 || exported[1].TaskID != "tsk_migrated_100", "ExportMessagesSince lost TaskID: err=%v exported=%+v", err, exported)

		tbMust(t, st.Close())

		// Reopen upgraded store and verify idempotency and persisted TaskID.
		reopened, err := NewStore(dbPath)
		tbMust(t, err)
		defer reopened.Close()

		gotAfterReopen, ok, err := reopened.GetMessageByUID(saved.ID)
		tbFailIf(t, err != nil || !ok || gotAfterReopen.TaskID != "tsk_migrated_100", "TaskID not persisted across reopen: ok=%v err=%v msg=%+v", ok, err, gotAfterReopen)
	})
}

// legacySyncMessageRow models an older node that does not know about TaskID
// and therefore drops "taskId" during JSON unmarshal/marshal.
type legacySyncMessageRow struct {
	RowID                  int64      `json:"rowId"`
	MsgUID                 string     `json:"msgUid"`
	SessionID              string     `json:"sessionId,omitempty"`
	BotID                  string     `json:"botId"`
	Turn                   int        `json:"turn,omitempty"`
	Role                   string     `json:"role"`
	Sender                 string     `json:"sender,omitempty"`
	Recipient              string     `json:"recipient,omitempty"`
	Text                   string     `json:"text"`
	MediaJSON              string     `json:"mediaJson,omitempty"`
	StageJSON              string     `json:"stageJson,omitempty"`
	CardJSON               string     `json:"cardJson,omitempty"`
	NextStepsJSON          string     `json:"nextStepsJson,omitempty"`
	ToolsJSON              string     `json:"toolsJson,omitempty"`
	DurationMs             int64      `json:"durationMs,omitempty"`
	GenerationDurationMs   int64      `json:"generationDurationMs,omitempty"`
	CostUSD                float64    `json:"costUsd,omitempty"`
	InputTokens            int        `json:"inputTokens,omitempty"`
	OutputTokens           int        `json:"outputTokens,omitempty"`
	CacheReadTokens        int        `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       int        `json:"cacheWriteTokens,omitempty"`
	ContextTokens          int        `json:"contextTokens,omitempty"`
	FirstStepContextTokens int        `json:"firstStepContextTokens,omitempty"`
	CacheHitRate           float64    `json:"cacheHitRate,omitempty"`
	RotationJSON           string     `json:"rotationJson,omitempty"`
	ReplyToJSON            string     `json:"replyToJson,omitempty"`
	ForwardedFromJSON      string     `json:"forwardedFromJson,omitempty"`
	ClientMsgID            string     `json:"clientMsgId,omitempty"`
	OriginHost             string     `json:"originHost,omitempty"`
	Steered                bool       `json:"steered,omitempty"`
	BotReadAt              string     `json:"botReadAt,omitempty"`
	ColdReason             ColdReason `json:"coldReason,omitempty"`
	CreatedAt              string     `json:"createdAt"`
}

// legacyChatMessage models an older node decoding EventLog msg.appended JSON
// without knowing the taskId field.
type legacyChatMessage struct {
	ID         string `json:"id"`
	BotID      string `json:"botId"`
	Role       string `json:"role"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Text       string `json:"text"`
	OriginHost string `json:"originHost,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

func stripTaskIDLikeOldNode(t *testing.T, rows []SyncMessageRow) []SyncMessageRow {
	t.Helper()
	raw, err := json.Marshal(rows)
	tbMust(t, err)
	var legacy []legacySyncMessageRow
	tbMust(t, json.Unmarshal(raw, &legacy))
	strippedRaw, err := json.Marshal(legacy)
	tbMust(t, err)
	var out []SyncMessageRow
	tbMust(t, json.Unmarshal(strippedRaw, &out))
	return out
}

func TestMessageTaskIDHeterogeneousNodeConvergence(t *testing.T) {
	t.Parallel()

	t.Run("syncer_delta_new_old_multi_round_convergence", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		storeNew, err := NewStore(filepath.Join(dir, "new", "hub.db"))
		tbMust(t, err)
		defer storeNew.Close()
		storeOld, err := NewStore(filepath.Join(dir, "old", "hub.db"))
		tbMust(t, err)
		defer storeOld.Close()
		storeNewPeer, err := NewStore(filepath.Join(dir, "new_peer", "hub.db"))
		tbMust(t, err)
		defer storeNewPeer.Close()

		t0 := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		msgNewOut, err := storeNew.AppendMessage(ChatMessage{
			ID:         "msg_new_out_1",
			BotID:      "alice",
			Role:       "bot_out",
			From:       "bot:alice",
			To:         "bot:bob",
			Text:       "check production latency",
			TaskID:     "tsk_collab_42",
			OriginHost: "host-new",
			CreatedAt:  formatFixedUTC(t0),
		})
		tbMust(t, err)
		msgNewIn, err := storeNew.AppendMessage(ChatMessage{
			ID:         "msg_new_in_1",
			BotID:      "alice",
			Role:       "bot_in",
			From:       "bot:bob",
			To:         "bot:alice",
			Text:       "latency is healthy (p99=18ms)",
			TaskID:     "tsk_collab_42",
			OriginHost: "host-new",
			CreatedAt:  formatFixedUTC(t0.Add(2 * time.Second)),
		})
		tbMust(t, err)
		msgOld, err := storeOld.AppendMessage(ChatMessage{
			ID:         "msg_old_user_1",
			BotID:      "alice",
			Role:       "user",
			From:       "user",
			Text:       "legacy node message without taskId",
			OriginHost: "host-old",
			CreatedAt:  formatFixedUTC(t0.Add(time.Second)),
		})
		tbMust(t, err)

		var cursorNewToOld, cursorOldToNew int64
		for round := 1; round <= 4; round++ {
			// New -> Old (Old drops unknown taskId on wire)
			outFromNew, nextNew, err := storeNew.ExportMessagesSinceExcludingOrigin(cursorNewToOld, 100, "host-old")
			tbMust(t, err)
			cursorNewToOld = nextNew
			oldViewRows := stripTaskIDLikeOldNode(t, outFromNew)
			impOnOld, err := storeOld.ImportMessagesDetailed(oldViewRows)
			tbMust(t, err)

			// Old -> New (Old never emits taskId)
			outFromOld, nextOld, err := storeOld.ExportMessagesSinceExcludingOrigin(cursorOldToNew, 100, "host-new")
			tbMust(t, err)
			cursorOldToNew = nextOld
			oldWireRows := stripTaskIDLikeOldNode(t, outFromOld)
			impOnNew, err := storeNew.ImportMessagesDetailed(oldWireRows)
			tbMust(t, err)

			if round == 1 {
				tbFailIf(t, len(outFromNew) != 2 || impOnOld.Affected != 2, "round 1 new->old expected 2 rows, got exported=%d affected=%d", len(outFromNew), impOnOld.Affected)
				tbFailIf(t, len(outFromOld) != 1 || impOnNew.Affected != 1, "round 1 old->new expected 1 row, got exported=%d affected=%d", len(outFromOld), impOnNew.Affected)
			} else {
				tbFailIf(t, len(outFromNew) != 0 || impOnOld.Affected != 0, "round %d new->old did not converge: exported=%d affected=%d", round, len(outFromNew), impOnOld.Affected)
				tbFailIf(t, len(outFromOld) != 0 || impOnNew.Affected != 0, "round %d old->new did not converge: exported=%d affected=%d", round, len(outFromOld), impOnNew.Affected)
			}
		}

		// Even if an old node re-pushes msg_new_out_1 / msg_new_in_1 with empty taskId
		// (e.g. after cursor reset), New node must keep its taskId and report 0 affected rows.
		allFromOld, _, err := storeOld.ExportMessagesSince(0, 100)
		tbMust(t, err)
		repushOldWire := stripTaskIDLikeOldNode(t, allFromOld)
		reimp, err := storeNew.ImportMessagesDetailed(repushOldWire)
		tbFailIf(t, err != nil || reimp.Affected != 0, "expected empty taskId from old peer to be no-op on new node, got affected=%d err=%v", reimp.Affected, err)

		for _, id := range []string{msgNewOut.ID, msgNewIn.ID} {
			got, ok, err := storeNew.GetMessageByUID(id)
			tbFailIf(t, err != nil || !ok || got.TaskID != "tsk_collab_42", "new node lost taskId for %s: ok=%v err=%v msg=%+v", id, ok, err, got)
		}
		gotOldOnNew, ok, err := storeNew.GetMessageByUID(msgOld.ID)
		tbFailIf(t, err != nil || !ok || gotOldOnNew.TaskID != "", "old message on new node mismatch: ok=%v err=%v msg=%+v", ok, err, gotOldOnNew)

		// Monotonic backfill: a second new node that first received rows via the old node (taskId="")
		// backfills taskId cleanly once when synced with storeNew, then converges to 0 affected.
		impViaOld, err := storeNewPeer.ImportMessagesDetailed(repushOldWire)
		tbFailIf(t, err != nil || impViaOld.Affected != 3, "newPeer initial import from old: affected=%d err=%v", impViaOld.Affected, err)
		allFromNew, _, err := storeNew.ExportMessagesSince(0, 100)
		tbMust(t, err)
		backfillRes, err := storeNewPeer.ImportMessagesDetailed(allFromNew)
		tbFailIf(t, err != nil || backfillRes.Affected != 2, "newPeer monotonic taskId backfill expected 2 updated rows, got affected=%d err=%v", backfillRes.Affected, err)
		backfillRes2, err := storeNewPeer.ImportMessagesDetailed(allFromNew)
		tbFailIf(t, err != nil || backfillRes2.Affected != 0, "newPeer second import after backfill must converge to 0, got affected=%d err=%v", backfillRes2.Affected, err)
		gotBackfilled, ok, err := storeNewPeer.GetMessageByUID(msgNewOut.ID)
		tbFailIf(t, err != nil || !ok || gotBackfilled.TaskID != "tsk_collab_42", "newPeer missing backfilled taskId: ok=%v err=%v msg=%+v", ok, err, gotBackfilled)
	})

	t.Run("eventlog_new_old_multi_round_convergence", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		dir := t.TempDir()
		storeNew, err := NewStore(filepath.Join(dir, "ev_new", "hub.db"))
		tbMust(t, err)
		defer storeNew.Close()
		storeOld, err := NewStore(filepath.Join(dir, "ev_old", "hub.db"))
		tbMust(t, err)
		defer storeOld.Close()

		bridgeNew, err := storeNew.OpenEventLog(WithEventLogOriginHost("host-new"))
		tbMust(t, err)
		defer bridgeNew.Close()
		bridgeOld, err := storeOld.OpenEventLog(WithEventLogOriginHost("host-old"))
		tbMust(t, err)
		defer bridgeOld.Close()

		t0 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		// New node records a cross-bot message WITH taskId.
		_, _, err = bridgeNew.AppendAndRecordMessage(ctx, ChatMessage{
			ID:         "msg_ev_new_1",
			BotID:      "alice",
			Role:       "bot_out",
			From:       "bot:alice",
			To:         "bot:bob",
			Text:       "run schema check",
			TaskID:     "tsk_ev_99",
			OriginHost: "host-new",
			CreatedAt:  formatFixedUTC(t0),
		})
		tbMust(t, err)

		// Old node records a legacy msg.appended event WITHOUT taskId in JSON payload.
		legacyMsg := legacyChatMessage{
			ID:         "msg_ev_old_1",
			BotID:      "alice",
			Role:       "user",
			From:       "user",
			Text:       "old peer eventlog message",
			OriginHost: "host-old",
			CreatedAt:  formatFixedUTC(t0.Add(time.Second)),
		}
		_, err = storeOld.AppendMessage(ChatMessage{
			ID:         legacyMsg.ID,
			BotID:      legacyMsg.BotID,
			Role:       legacyMsg.Role,
			From:       legacyMsg.From,
			Text:       legacyMsg.Text,
			OriginHost: legacyMsg.OriginHost,
			CreatedAt:  legacyMsg.CreatedAt,
		})
		tbMust(t, err)
		legacyJSON, err := json.Marshal(legacyMsg)
		tbMust(t, err)
		legacyPayload, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   legacyMsg.ID,
			OriginHost: legacyMsg.OriginHost,
			Data:       legacyJSON,
		})
		tbMust(t, err)
		_, err = bridgeOld.Log().AppendLocal(ctx, MessageStreamID("alice"), EventKindMsgAppended, legacyPayload)
		tbMust(t, err)

		reconcileOnce := func() (eventlog.ReconcileStats, eventlog.ReconcileStats) {
			cNew, cOld := net.Pipe()
			var (
				wg             sync.WaitGroup
				stNew, stOld   eventlog.ReconcileStats
				errNew, errOld error
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				defer cNew.Close()
				stNew, errNew = bridgeNew.Log().Reconcile(ctx, cNew, bridgeOld.Log().PeerID())
			}()
			go func() {
				defer wg.Done()
				defer cOld.Close()
				stOld, errOld = bridgeOld.Log().Reconcile(ctx, cOld, bridgeNew.Log().PeerID())
			}()
			wg.Wait()
			tbFailIf(t, errNew != nil || errOld != nil, "Reconcile failed: errNew=%v errOld=%v", errNew, errOld)
			return stNew, stOld
		}

		// Simulate Old node replaying msg.appended events by stripping unknown taskId field.
		replayAsOldNode := func(events []eventlog.Event) int {
			var rows []SyncMessageRow
			for _, ev := range events {
				if ev.Kind != EventKindMsgAppended {
					continue
				}
				ep, err := eventlog.DecodeEntityPayload(ev.Payload)
				tbMust(t, err)
				var lm legacyChatMessage
				tbMust(t, json.Unmarshal(ep.Data, &lm))
				rows = append(rows, chatMessageToSyncRow(ChatMessage{
					ID:         lm.ID,
					BotID:      lm.BotID,
					Role:       lm.Role,
					From:       lm.From,
					To:         lm.To,
					Text:       lm.Text,
					OriginHost: lm.OriginHost,
					CreatedAt:  lm.CreatedAt,
				}))
			}
			imp, err := storeOld.ImportMessagesDetailed(rows)
			tbMust(t, err)
			return imp.Affected
		}

		var hlcNew, hlcOld eventlog.HLC
		for round := 1; round <= 4; round++ {
			stNew, stOld := reconcileOnce()

			repNew, err := bridgeNew.ReplayMessages(ctx, "alice", hlcNew, 0)
			tbMust(t, err)
			if !repNew.LastHLC.IsZero() {
				hlcNew = repNew.LastHLC
			}

			evOld, err := bridgeOld.Log().QueryStream(ctx, MessageStreamID("alice"), hlcOld, 0)
			tbMust(t, err)
			impOld := replayAsOldNode(evOld)
			for _, ev := range evOld {
				if hlcOld.IsZero() || ev.HLC.Compare(hlcOld) > 0 {
					hlcOld = ev.HLC
				}
			}

			if round == 1 {
				tbFailIf(t, stNew.Sent != 1 || stNew.Received != 1 || stOld.Sent != 1 || stOld.Received != 1, "round 1 expected 1 event each way, got new=%+v old=%+v", stNew, stOld)
				tbFailIf(t, repNew.Imported != 1, "round 1 expected 1 imported message on new node, got %+v", repNew)
				tbFailIf(t, impOld != 1, "round 1 expected 1 imported message on old node, got %d", impOld)
			} else {
				tbFailIf(t, stNew.Sent != 0 || stNew.Received != 0 || stOld.Sent != 0 || stOld.Received != 0, "round %d did not converge to zero traffic: new=%+v old=%+v", round, stNew, stOld)
				tbFailIf(t, stNew.Rounds > 2 || stOld.Rounds > 2, "round %d expected O(1) reconcile rounds, got new=%+v old=%+v", round, stNew, stOld)
				tbFailIf(t, repNew.Imported != 0 || impOld != 0, "round %d expected 0 replay imports, got new=%d old=%d", round, repNew.Imported, impOld)
			}
		}

		// Verify final state on both nodes.
		gotNew, ok, err := storeNew.GetMessageByUID("msg_ev_new_1")
		tbFailIf(t, err != nil || !ok || gotNew.TaskID != "tsk_ev_99", "new node lost taskId after eventlog sync: ok=%v err=%v msg=%+v", ok, err, gotNew)
		gotOldOnNew, ok, err := storeNew.GetMessageByUID("msg_ev_old_1")
		tbFailIf(t, err != nil || !ok || gotOldOnNew.TaskID != "" || gotOldOnNew.Text != "old peer eventlog message", "old msg missing on new node: ok=%v err=%v msg=%+v", ok, err, gotOldOnNew)
		gotNewOnOld, ok, err := storeOld.GetMessageByUID("msg_ev_new_1")
		tbFailIf(t, err != nil || !ok || gotNewOnOld.Text != "run schema check" || gotNewOnOld.TaskID != "", "new msg missing on old node: ok=%v err=%v msg=%+v", ok, err, gotNewOnOld)
	})
}
