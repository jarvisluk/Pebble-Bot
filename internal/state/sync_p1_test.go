package state

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportMessagesExcludingOriginNoEchoAndPagination(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fixtures := []ChatMessage{
		{ID: "m1", BotID: "dev", Role: "user", Text: "from A #1", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:01Z"},
		{ID: "m2", BotID: "dev", Role: "user", Text: "from B #1", OriginHost: "host-b", CreatedAt: "2026-12-01T10:00:02Z"},
		{ID: "m3", BotID: "dev", Role: "user", Text: "from A #2", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:03Z"},
		{ID: "m4", BotID: "dev", Role: "user", Text: "from C #1", OriginHost: "host-c", CreatedAt: "2026-12-01T10:00:04Z"},
		{ID: "m5", BotID: "dev", Role: "user", Text: "from A #3", OriginHost: "host-a", CreatedAt: "2026-12-01T10:00:05Z"},
	}
	for _, m := range fixtures {
		if _, err := st.AppendMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	// Single batch excludes all host-a rows and advances cursor past trailing echo m5.
	rows, next, err := st.ExportMessagesSinceExcludingOrigin(0, 100, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if got := syncMsgIDsOf(rows); got != "m2,m4" {
		t.Fatalf("ExportMessagesSinceExcludingOrigin(host-a) = %q, want m2,m4", got)
	}
	var maxID int64
	if err := st.DB().QueryRow(`SELECT MAX(id) FROM messages`).Scan(&maxID); err != nil {
		t.Fatal(err)
	}
	if next != maxID {
		t.Fatalf("expected cursor to advance to maxID=%d past trailing echo, got %d", maxID, next)
	}

	// Paginated with limit=1 must return m2 then m4, and finish at maxID.
	var cursor int64
	var paged []string
	for round := 0; round < 10; round++ {
		batch, nc, err := st.ExportMessagesSinceExcludingOrigin(cursor, 1, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range batch {
			paged = append(paged, r.MsgUID)
		}
		if nc <= cursor {
			break
		}
		cursor = nc
		if len(batch) < 1 {
			break
		}
	}
	if strings.Join(paged, ",") != "m2,m4" || cursor != maxID {
		t.Fatalf("paginated excludeOrigin got ids=%v cursor=%d want [m2 m4] maxID=%d", paged, cursor, maxID)
	}
}

func TestLogicalSessionsSyncPreservesLocalRuntimeSessionID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hostA, err := NewStore(filepath.Join(dir, "a", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostA.Close()
	hostB, err := NewStore(filepath.Join(dir, "b", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostB.Close()

	s1, err := hostA.EnsureActiveSession("dev", "opencode", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.AppendMessage(ChatMessage{
		ID:         "m_s1_1",
		BotID:      "dev",
		SessionID:  s1.ID,
		Turn:       1,
		Role:       "user",
		From:       "web",
		Text:       "Investigate replication lag",
		OriginHost: "host-a",
		CreatedAt:  "2026-12-01T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := hostA.RecordTurnDetail(s1.ID, TurnRecordUpdate{
		RuntimeSessionID: "rt_hostA_secret_handle",
		Harness:          "opencode",
		Model:            "sonnet",
		PromptTitle:      "Investigate replication lag",
		CostUSD:          0.12,
		TouchAt:          "2026-12-01T10:05:00Z",
		IncrementTurn:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hostA.ArchiveSessionByID(s1.ID, "rotated", "", "Continue checking WAL checkpoints"); err != nil {
		t.Fatal(err)
	}

	exportedSessions, nextSessCur, err := hostA.ExportSessionsSince("", 100)
	if err != nil || len(exportedSessions) != 1 || nextSessCur == "" {
		t.Fatalf("ExportSessionsSince failed: len=%d cur=%q err=%v", len(exportedSessions), nextSessCur, err)
	}
	wireBytes, err := json.Marshal(exportedSessions[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wireBytes), "runtimeSessionId") || strings.Contains(string(wireBytes), "rt_hostA_secret_handle") {
		t.Fatalf("runtime_session_id leaked into sync payload: %s", string(wireBytes))
	}

	exportedMsgs, _, err := hostA.ExportMessagesSince(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := hostB.ImportSessions(exportedSessions); err != nil || n != 1 {
		t.Fatalf("ImportSessions(hostB): n=%d err=%v", n, err)
	}
	if n, err := hostB.ImportMessages(exportedMsgs); err != nil || n != 1 {
		t.Fatalf("ImportMessages(hostB): n=%d err=%v", n, err)
	}

	gotB, ok := hostB.GetSessionByID(s1.ID)
	if !ok {
		t.Fatalf("expected imported session %q on hostB", s1.ID)
	}
	if gotB.RuntimeSessionID != "" {
		t.Fatalf("imported session must have empty runtime_session_id, got %q", gotB.RuntimeSessionID)
	}
	if gotB.Title != "Investigate replication lag" || gotB.Status != "rotated" || gotB.HandoffNote != "Continue checking WAL checkpoints" || gotB.TurnCount != 1 {
		t.Fatalf("imported session metadata mismatch: %+v", gotB)
	}

	recalled, err := hostB.RecallSession(RecallOptions{BotID: "dev", SessionID: s1.ID})
	if err != nil || recalled.TotalCount != 1 || recalled.Session.Title != "Investigate replication lag" {
		t.Fatalf("RecallSession failed on imported session: %+v err=%v", recalled, err)
	}

	// Host B binds its own local runtime_session_id on a shared active session;
	// subsequent metadata upsert from Host A MUST preserve Host B's local runtime_session_id and harness.
	if _, err := hostB.DB().Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, title, handoff_note, turn_count, total_cost_usd, created_at, last_active_at, ended_at)
		VALUES ('ses_shared', 'dev', 'rt_hostB_local_claude', 'claude', 'opus', 'active', 'Local title', '', 2, 0.20, '2026-12-01T11:00:00Z', '2026-12-01T11:05:00Z', '')
	`); err != nil {
		t.Fatal(err)
	}
	updated, err := hostB.ImportSessions([]SyncSessionRow{
		{
			ID:           "ses_shared",
			BotID:        "dev",
			Title:        "Remote newer title",
			Status:       "active",
			HandoffNote:  "Remote note",
			CreatedAt:    "2026-12-01T11:00:00Z",
			LastActiveAt: "2026-12-01T11:10:00Z",
			TurnCount:    5,
			CostUSD:      0.55,
			Harness:      "opencode",
			Model:        "sonnet",
		},
	})
	if err != nil || updated != 1 {
		t.Fatalf("ImportSessions upsert: updated=%d err=%v", updated, err)
	}
	mergedB, ok := hostB.GetSessionByID("ses_shared")
	if !ok {
		t.Fatal("ses_shared missing after upsert")
	}
	if mergedB.RuntimeSessionID != "rt_hostB_local_claude" || mergedB.Harness != "claude" || mergedB.Model != "opus" {
		t.Fatalf("local runtime binding was overwritten by remote session sync: %+v", mergedB)
	}
	if mergedB.Title != "Remote newer title" || mergedB.HandoffNote != "Remote note" || mergedB.TurnCount != 5 || mergedB.TotalCostUSD != 0.55 {
		t.Fatalf("logical metadata failed to merge on upsert: %+v", mergedB)
	}

	// Archived session must not revert back to active.
	_, err = hostB.ImportSessions([]SyncSessionRow{
		{
			ID:           s1.ID,
			BotID:        "dev",
			Status:       "active",
			CreatedAt:    "2026-12-01T10:00:00Z",
			LastActiveAt: "2026-12-01T12:00:00Z",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stillArchived, _ := hostB.GetSessionByID(s1.ID)
	if stillArchived.Status != "rotated" {
		t.Fatalf("archived session reverted to %q", stillArchived.Status)
	}
}

func TestRecallAndHarnessBindingsChronologicalOrderWithImportedHistory(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("dev", "codex", "gpt-5.4")
	if err != nil {
		t.Fatal(err)
	}

	// Local messages inserted first with later timestamps (T3, T5).
	mT3, err := st.AppendMessage(ChatMessage{
		ID: "rec_t3", BotID: "dev", SessionID: sess.ID, Turn: 2, Role: "user", From: "web",
		Text: "needle T3 local", CreatedAt: "2026-12-01T10:00:03Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	mT5, err := st.AppendMessage(ChatMessage{
		ID: "rec_t5", BotID: "dev", SessionID: sess.ID, Turn: 3, Role: "user", From: "web",
		Text: "needle T5 local current", CreatedAt: "2026-12-01T10:00:05Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	seqBeforeImport, err := st.LatestSessionMessageSeq(sess.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Remote older messages imported later -> receive larger local AUTOINCREMENT ids!
	if _, err := st.ImportMessages([]SyncMessageRow{
		{MsgUID: "rec_t1", SessionID: sess.ID, BotID: "dev", Turn: 1, Role: "user", Sender: "web", Text: "needle T1 remote", CreatedAt: "2026-12-01T10:00:01Z"},
		{MsgUID: "rec_t2", SessionID: sess.ID, BotID: "dev", Turn: 1, Role: "agent_reply", Sender: "bot:dev", Text: "needle T2 remote", CreatedAt: "2026-12-01T10:00:02Z"},
		{MsgUID: "rec_t4", SessionID: sess.ID, BotID: "dev", Turn: 2, Role: "agent_reply", Sender: "bot:dev", Text: "needle T4 remote", CreatedAt: "2026-12-01T10:00:04Z"},
	}); err != nil {
		t.Fatal(err)
	}

	// RecallSession Tail=2 must return T4, T5 (NOT T2, T4!).
	tailRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Tail: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(tailRes.Messages); got != "rec_t4,rec_t5" {
		t.Fatalf("RecallSession(Tail=2) = %s, want rec_t4,rec_t5", got)
	}

	// RecallSession Offset=0, Limit=3 must return T1, T2, T3.
	pageRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Offset: 0, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(pageRes.Messages); got != "rec_t1,rec_t2,rec_t3" {
		t.Fatalf("RecallSession(Offset=0,Limit=3) = %s, want rec_t1,rec_t2,rec_t3", got)
	}

	// RecallSession Query="needle" must return all 5 in chronological order.
	qRes, err := st.RecallSession(RecallOptions{BotID: "dev", SessionID: sess.ID, Query: "needle", Tail: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(qRes.Messages); got != "rec_t1,rec_t2,rec_t3,rec_t4,rec_t5" {
		t.Fatalf("RecallSession(Query) = %s, want rec_t1,rec_t2,rec_t3,rec_t4,rec_t5", got)
	}

	// ListSessions search snippets must pick the newest 3 chronologically (T3, T4, T5).
	sessions, err := st.ListSessions(SessionListOptions{BotID: "dev", Query: "needle", IncludeActive: true})
	if err != nil || len(sessions) != 1 || len(sessions[0].Snippets) != 3 {
		t.Fatalf("unexpected ListSessions snippets: %+v err=%v", sessions, err)
	}
	snipIDs := []string{sessions[0].Snippets[0].MessageID, sessions[0].Snippets[1].MessageID, sessions[0].Snippets[2].MessageID}
	if strings.Join(snipIDs, ",") != "rec_t3,rec_t4,rec_t5" {
		t.Fatalf("sessionSnippets = %v, want [rec_t3 rec_t4 rec_t5]", snipIDs)
	}

	// RecentSessionContextMessagesBefore(mT5) with limit=2 must return T3, T4.
	recentBeforeT5, err := st.RecentSessionContextMessagesBefore(sess.ID, 2, mT5.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(recentBeforeT5); got != "rec_t3,rec_t4" {
		t.Fatalf("RecentSessionContextMessagesBefore(2, T5) = %s, want rec_t3,rec_t4", got)
	}

	// RecentSessionContextMessagesBefore(mT3) must include earlier imported T1, T2 and exclude later user mT5.
	recentBeforeT3, err := st.RecentSessionContextMessagesBefore(sess.ID, 10, mT3.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range recentBeforeT3 {
		if m.ID == mT5.ID || m.ID == mT3.ID {
			t.Fatalf("unexpected message %s in RecentSessionContextMessagesBefore(T3): %+v", m.ID, recentBeforeT3)
		}
	}
	if len(recentBeforeT3) < 2 || recentBeforeT3[0].ID != "rec_t1" || recentBeforeT3[1].ID != "rec_t2" {
		t.Fatalf("expected T1, T2 first in RecentSessionContextMessagesBefore(T3), got %s", msgIDsOf(recentBeforeT3))
	}

	// SessionContextMessagesAfterSeq(seqBeforeImport, mT5) must return newly imported rows chronologically.
	afterSeq, err := st.SessionContextMessagesAfterSeq(sess.ID, seqBeforeImport, mT5.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgIDsOf(afterSeq); got != "rec_t1,rec_t2,rec_t4" {
		t.Fatalf("SessionContextMessagesAfterSeq = %s, want rec_t1,rec_t2,rec_t4", got)
	}
}

func TestPortableMetaTombstonesAndReassignBotData(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	if err := st.RecordBotTombstone("retired", "host-a", t1); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordScheduleTombstone("assistant", "daily", "host-a", t1); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.LoadPortableMeta()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Bots["retired"].Deleted || loaded.Bots["retired"].UpdatedBy != "host-a" {
		t.Fatalf("missing bot tombstone: %+v", loaded.Bots["retired"])
	}
	if !loaded.Bots["assistant"].Schedules["daily"].Deleted {
		t.Fatalf("missing schedule tombstone: %+v", loaded.Bots["assistant"])
	}

	sess, _ := st.EnsureActiveSession("assistant", "claude", "sonnet")
	_, _ = st.AppendMessage(ChatMessage{ID: "m_move", BotID: "assistant", SessionID: sess.ID, Role: "user", Text: "hello"})
	_ = st.UpsertSyncFile(SyncFileRecord{Path: "workspaces/assistant/AGENTS.md", SHA256: "abc"})

	if err := st.ReassignBotData("assistant", "assistant-local"); err != nil {
		t.Fatal(err)
	}
	msgs, err := st.ListMessages("assistant-local", 10)
	if err != nil || len(msgs) != 1 || msgs[0].ID != "m_move" {
		t.Fatalf("expected message reassigned to assistant-local, got %+v err=%v", msgs, err)
	}
	if _, ok, _ := st.GetSyncFile("workspaces/assistant/AGENTS.md"); ok {
		t.Fatal("expected stale sync_files record cleared for renamed bot workspace")
	}
}
