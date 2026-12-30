package state

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestListMessagesPagePaginationAndAroundWindow(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "page.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const totalVisible = 250
	visibleIDs := make([]string, 0, totalVisible)
	for i := 0; i < totalVisible; i++ {
		// Create deliberate timestamp ties every 20 messages to verify (created_at, id) ordering.
		ts := base.Add(time.Duration(i/2*2) * time.Second)
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		saved, err := st.AppendMessage(ChatMessage{
			BotID:     "alpha",
			SessionID: "ses_1",
			Role:      role,
			Text:      fmt.Sprintf("visible-%03d", i),
			CreatedAt: formatFixedUTC(ts),
		})
		if err != nil {
			t.Fatalf("AppendMessage visible %d: %v", i, err)
		}
		visibleIDs = append(visibleIDs, saved.ID)
		if i%10 == 0 {
			if _, err := st.AppendMessage(ChatMessage{
				BotID:     "alpha",
				SessionID: "ses_1",
				Role:      "internal",
				Text:      fmt.Sprintf("internal-%03d", i),
				CreatedAt: formatFixedUTC(ts.Add(500 * time.Millisecond)),
			}); err != nil {
				t.Fatalf("AppendMessage internal %d: %v", i, err)
			}
		}
	}

	// 1. Default latest page (limit=50).
	latest, err := st.ListMessagesPage("alpha", MessagePageOptions{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessagesPage latest: %v", err)
	}
	if len(latest.Messages) != 50 || !latest.HasMoreBefore || latest.HasMoreAfter {
		t.Fatalf("unexpected latest page: len=%d hasMoreBefore=%v hasMoreAfter=%v", len(latest.Messages), latest.HasMoreBefore, latest.HasMoreAfter)
	}
	if latest.OldestID != visibleIDs[200] || latest.NewestID != visibleIDs[249] {
		t.Fatalf("unexpected latest edges: oldest=%s newest=%s want=%s..%s", latest.OldestID, latest.NewestID, visibleIDs[200], visibleIDs[249])
	}

	// 2. Walk backward all the way to message #0 with BeforeID.
	collectedRev := make([][]ChatMessage, 0, 6)
	collectedRev = append(collectedRev, latest.Messages)
	cursor := latest.OldestID
	for {
		p, err := st.ListMessagesPage("alpha", MessagePageOptions{BeforeID: cursor, Limit: 50})
		if err != nil {
			t.Fatalf("ListMessagesPage before=%s: %v", cursor, err)
		}
		if p.AnchorFound == nil || !*p.AnchorFound {
			t.Fatalf("expected anchorFound=true for before=%s", cursor)
		}
		if !p.HasMoreAfter {
			t.Fatalf("expected hasMoreAfter=true for before=%s", cursor)
		}
		collectedRev = append(collectedRev, p.Messages)
		if !p.HasMoreBefore {
			break
		}
		cursor = p.OldestID
	}
	var allBack []string
	for i := len(collectedRev) - 1; i >= 0; i-- {
		for _, m := range collectedRev[i] {
			if m.Role == "internal" {
				t.Fatalf("internal message leaked into pagination: %+v", m)
			}
			allBack = append(allBack, m.ID)
		}
	}
	if len(allBack) != totalVisible {
		t.Fatalf("backward walk count = %d, want %d", len(allBack), totalVisible)
	}
	for i := range visibleIDs {
		if allBack[i] != visibleIDs[i] {
			t.Fatalf("backward walk mismatch at %d: got %s want %s", i, allBack[i], visibleIDs[i])
		}
	}

	// 3. Walk forward from message #0 with AfterID + Direction="after".
	var allFwd []string
	allFwd = append(allFwd, visibleIDs[0])
	fwdCursor := visibleIDs[0]
	for {
		p, err := st.ListMessagesPage("alpha", MessagePageOptions{AfterID: fwdCursor, Direction: "after", Limit: 60})
		if err != nil {
			t.Fatalf("ListMessagesPage after=%s: %v", fwdCursor, err)
		}
		if p.AnchorFound == nil || !*p.AnchorFound || !p.HasMoreBefore {
			t.Fatalf("unexpected forward page metadata: %+v", p)
		}
		for _, m := range p.Messages {
			allFwd = append(allFwd, m.ID)
		}
		if !p.HasMoreAfter {
			break
		}
		fwdCursor = p.NewestID
	}
	if len(allFwd) != totalVisible {
		t.Fatalf("forward walk count = %d, want %d", len(allFwd), totalVisible)
	}
	for i := range visibleIDs {
		if allFwd[i] != visibleIDs[i] {
			t.Fatalf("forward walk mismatch at %d: got %s want %s", i, allFwd[i], visibleIDs[i])
		}
	}

	// 4. AroundID middle window.
	aroundMid, err := st.ListMessagesPage("alpha", MessagePageOptions{AroundID: visibleIDs[120], Before: 15, After: 20})
	if err != nil {
		t.Fatalf("ListMessagesPage around mid: %v", err)
	}
	if aroundMid.AnchorFound == nil || !*aroundMid.AnchorFound {
		t.Fatalf("expected anchorFound=true")
	}
	if len(aroundMid.Messages) != 36 || !aroundMid.HasMoreBefore || !aroundMid.HasMoreAfter {
		t.Fatalf("unexpected aroundMid: len=%d before=%v after=%v", len(aroundMid.Messages), aroundMid.HasMoreBefore, aroundMid.HasMoreAfter)
	}
	if aroundMid.Messages[0].ID != visibleIDs[105] || aroundMid.Messages[15].ID != visibleIDs[120] || aroundMid.Messages[35].ID != visibleIDs[140] {
		t.Fatalf("unexpected aroundMid slice: first=%s anchor=%s last=%s", aroundMid.Messages[0].ID, aroundMid.Messages[15].ID, aroundMid.Messages[35].ID)
	}

	// 5. AroundID near start (no more before) & missing anchor.
	aroundStart, err := st.ListMessagesPage("alpha", MessagePageOptions{AroundID: visibleIDs[3], Before: 10, After: 10})
	if err != nil {
		t.Fatalf("ListMessagesPage around start: %v", err)
	}
	if aroundStart.HasMoreBefore || !aroundStart.HasMoreAfter || len(aroundStart.Messages) != 14 {
		t.Fatalf("unexpected aroundStart: len=%d before=%v after=%v", len(aroundStart.Messages), aroundStart.HasMoreBefore, aroundStart.HasMoreAfter)
	}
	missing, err := st.ListMessagesPage("alpha", MessagePageOptions{AroundID: "msg_does_not_exist"})
	if err != nil {
		t.Fatalf("ListMessagesPage missing anchor: %v", err)
	}
	if missing.AnchorFound == nil || *missing.AnchorFound || len(missing.Messages) != 0 {
		t.Fatalf("expected anchorFound=false and empty messages, got %+v", missing)
	}

	// 6. Verify query plan uses idx_messages_bot_created (zero full table scan).
	var planDetails []string
	qRows, err := st.DB().Query(`
		EXPLAIN QUERY PLAN
		SELECT msg_uid, created_at FROM messages
		WHERE bot_id = 'alpha' AND role != 'internal' AND (created_at, id) < ('2026-12-01T00:05:00.000000000Z', 100)
		ORDER BY created_at DESC, id DESC
		LIMIT 51
	`)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	for qRows.Next() {
		var id, parent, notused int
		var detail string
		if err := qRows.Scan(&id, &parent, &notused, &detail); err == nil {
			planDetails = append(planDetails, detail)
		}
	}
	_ = qRows.Close()
	planText := strings.Join(planDetails, " | ")
	if !strings.Contains(planText, "idx_messages_bot_created") {
		t.Fatalf("expected pagination query to use idx_messages_bot_created, got plan: %s", planText)
	}

	// 7. Concurrent pagination + writes under -race.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = st.AppendMessage(ChatMessage{
				BotID: "alpha", SessionID: "ses_1", Role: "assistant",
				Text: fmt.Sprintf("concurrent-%d", i),
			})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = st.ListMessagesPage("alpha", MessagePageOptions{BeforeID: visibleIDs[150], Limit: 25})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = st.ListMessagesPage("alpha", MessagePageOptions{AroundID: visibleIDs[120], Before: 10, After: 10})
		}
	}()
	wg.Wait()
}

func TestBotReadStateMergeAndLegacyUpgrade(t *testing.T) {
	t.Parallel()

	// Part 1: Legacy DB upgrade initializes read baseline so old messages do not explode unread badges.
	dbPath := filepath.Join(t.TempDir(), "legacy_read.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	legacySQL := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO meta(key, value) VALUES ('schema_fingerprint_v1', 'stale-pre-read-state');
CREATE TABLE sessions (
  id TEXT PRIMARY KEY, bot_id TEXT NOT NULL, runtime_session_id TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'active',
  title TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '', handoff_note TEXT NOT NULL DEFAULT '',
  turn_count INTEGER NOT NULL DEFAULT 0, total_cost_usd REAL NOT NULL DEFAULT 0,
  last_input_tokens INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
  last_active_at TEXT NOT NULL, ended_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT, msg_uid TEXT NOT NULL UNIQUE, session_id TEXT NOT NULL DEFAULT '',
  bot_id TEXT NOT NULL, turn INTEGER NOT NULL DEFAULT 0, role TEXT NOT NULL,
  sender TEXT NOT NULL DEFAULT '', recipient TEXT NOT NULL DEFAULT '', text TEXT NOT NULL,
  tools_json TEXT NOT NULL DEFAULT '[]', duration_ms INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL
);
INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, text, created_at) VALUES
  ('msg_hist_1', 'ses_1', 'bot_a', 1, 'user', 'hi', '2026-12-20T10:00:00.000000000Z'),
  ('msg_hist_2', 'ses_1', 'bot_a', 1, 'assistant', 'hello legacy', '2026-12-20T10:01:00.000000000Z'),
  ('msg_hist_3', 'ses_1', 'bot_a', 1, 'internal', 'hidden wakeup', '2026-12-20T10:02:00.000000000Z');
`
	if _, err := rawDB.Exec(legacySQL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	_ = rawDB.Close()

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore upgrade: %v", err)
	}
	defer st.Close()

	sum, err := st.GetBotUnreadSummary("bot_a")
	if err != nil {
		t.Fatalf("GetBotUnreadSummary: %v", err)
	}
	if sum.UnreadCount != 0 || sum.LastReadMsgID != "msg_hist_2" || sum.FirstUnreadMsgID != "" {
		t.Fatalf("expected legacy baseline initialized to msg_hist_2 with 0 unread, got %+v", sum)
	}

	// Append user + internal + 2 assistant messages; only the 2 assistant messages count as unread.
	_, err = st.AppendMessage(ChatMessage{BotID: "bot_a", Role: "user", Text: "follow up", CreatedAt: "2026-12-20T10:05:00.000000000Z"})
	if err != nil {
		t.Fatalf("append user: %v", err)
	}
	_, err = st.AppendMessage(ChatMessage{BotID: "bot_a", Role: "internal", Text: "internal ping", CreatedAt: "2026-12-20T10:05:30.000000000Z"})
	if err != nil {
		t.Fatalf("append internal: %v", err)
	}
	a1, err := st.AppendMessage(ChatMessage{BotID: "bot_a", Role: "assistant", Text: "reply 1", CreatedAt: "2026-12-20T10:06:00.000000000Z"})
	if err != nil {
		t.Fatalf("append a1: %v", err)
	}
	a2, err := st.AppendMessage(ChatMessage{BotID: "bot_a", Role: "assistant", Text: "reply 2", CreatedAt: "2026-12-20T10:07:00.000000000Z"})
	if err != nil {
		t.Fatalf("append a2: %v", err)
	}

	sum, err = st.GetBotUnreadSummary("bot_a")
	if err != nil {
		t.Fatalf("GetBotUnreadSummary after replies: %v", err)
	}
	if sum.UnreadCount != 2 || sum.FirstUnreadMsgID != a1.ID {
		t.Fatalf("expected unreadCount=2 firstUnread=%s, got %+v", a1.ID, sum)
	}

	// Mark read through a1 -> 1 unread left (a2).
	if _, _, err := st.MarkBotRead("bot_a", a1.ID, "", "host-a"); err != nil {
		t.Fatalf("MarkBotRead a1: %v", err)
	}
	sum, err = st.GetBotUnreadSummary("bot_a")
	if err != nil {
		t.Fatalf("GetBotUnreadSummary after a1: %v", err)
	}
	if sum.UnreadCount != 1 || sum.FirstUnreadMsgID != a2.ID || sum.LastReadMsgID != a1.ID {
		t.Fatalf("expected 1 unread (%s), got %+v", a2.ID, sum)
	}

	// Mark read with empty coords resolves latest visible message (a2) -> 0 unread.
	rsLatest, _, err := st.MarkBotRead("bot_a", "", "", "host-a")
	if err != nil {
		t.Fatalf("MarkBotRead latest: %v", err)
	}
	if rsLatest.LastReadMsgID != a2.ID {
		t.Fatalf("expected server-resolved lastReadMsgId=%s, got %+v", a2.ID, rsLatest)
	}
	sum, _ = st.GetBotUnreadSummary("bot_a")
	if sum.UnreadCount != 0 || sum.FirstUnreadMsgID != "" {
		t.Fatalf("expected 0 unread after marking latest, got %+v", sum)
	}

	// Part 2: Monotonic max-merge & manual unread LWW commutativity.
	evReadEarly := BotReadState{
		BotID:         "bot_crdt",
		LastReadAt:    "2026-12-30T10:00:00.000000000Z",
		LastReadMsgID: "msg_1",
		UpdatedAt:     "2026-12-30T10:00:01.000000000Z",
		OriginHost:    "host-1",
	}
	evReadLate := BotReadState{
		BotID:         "bot_crdt",
		LastReadAt:    "2026-12-30T10:05:00.000000000Z",
		LastReadMsgID: "msg_5",
		UpdatedAt:     "2026-12-30T10:05:01.000000000Z",
		OriginHost:    "host-2",
	}
	evManualUnread := BotReadState{
		BotID:          "bot_crdt",
		LastReadAt:     "2026-12-30T10:00:00.000000000Z",
		LastReadMsgID:  "msg_1",
		ManualUnread:   true,
		ManualUnreadAt: "2026-12-30T10:06:00.000000000Z",
		UpdatedAt:      "2026-12-30T10:00:01.000000000Z",
		OriginHost:     "host-1",
	}

	st1, err := NewStore(filepath.Join(t.TempDir(), "crdt1.db"))
	if err != nil {
		t.Fatalf("NewStore crdt1: %v", err)
	}
	defer st1.Close()
	st2, err := NewStore(filepath.Join(t.TempDir(), "crdt2.db"))
	if err != nil {
		t.Fatalf("NewStore crdt2: %v", err)
	}
	defer st2.Close()

	// Apply in opposite orders.
	for _, ev := range []BotReadState{evReadLate, evReadEarly, evManualUnread} {
		if _, _, err := st1.MergeBotReadState(ev); err != nil {
			t.Fatalf("st1 merge: %v", err)
		}
	}
	for _, ev := range []BotReadState{evManualUnread, evReadEarly, evReadLate} {
		if _, _, err := st2.MergeBotReadState(ev); err != nil {
			t.Fatalf("st2 merge: %v", err)
		}
	}
	g1, _, _ := st1.GetBotReadState("bot_crdt")
	g2, _, _ := st2.GetBotReadState("bot_crdt")
	if g1.LastReadAt != g2.LastReadAt || g1.LastReadMsgID != g2.LastReadMsgID || g1.ManualUnread != g2.ManualUnread || g1.UpdatedAt != g2.UpdatedAt || g1.ManualUnreadAt != g2.ManualUnreadAt {
		t.Fatalf("CRDT merge diverged:\ng1=%+v\ng2=%+v", g1, g2)
	}
	if g1.LastReadMsgID != "msg_5" || !g1.ManualUnread {
		t.Fatalf("expected lastReadMsgId=msg_5 (monotonic) and manualUnread=true (LWW), got %+v", g1)
	}

	// Clearing with a newer read clears manualUnread without regressing cursor.
	evClear := BotReadState{
		BotID:         "bot_crdt",
		LastReadAt:    "2026-12-30T10:05:00.000000000Z",
		LastReadMsgID: "msg_5",
		UpdatedAt:     "2026-12-30T10:07:00.000000000Z",
		OriginHost:    "host-2",
	}
	cleared, changed, err := st1.MergeBotReadState(evClear)
	if err != nil || !changed || cleared.ManualUnread {
		t.Fatalf("expected newer read to clear manualUnread: state=%+v changed=%v err=%v", cleared, changed, err)
	}

	// Concurrent MarkBotRead / MarkBotManualUnread / GetBotUnreadSummary under -race.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _, _ = st.MarkBotRead("bot_a", "", "", "host-a")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _, _ = st.MarkBotManualUnread("bot_a", "host-b")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = st.GetBotUnreadSummary("bot_a")
		}
	}()
	wg.Wait()
}

func TestSearchHistoryAllowedBotsAndInternalExclusion(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	msgs := []ChatMessage{
		{BotID: "alpha", Role: "assistant", Text: "部署 pipeline completed v1", CreatedAt: formatFixedUTC(base)},
		{BotID: "alpha", Role: "internal", Text: "部署 secret internal prompt", CreatedAt: formatFixedUTC(base.Add(time.Minute))},
		{BotID: "beta", Role: "user", Text: "please trigger 部署 pipeline v2", CreatedAt: formatFixedUTC(base.Add(2 * time.Minute))},
		{BotID: "trashed_bot", Role: "assistant", Text: "部署 pipeline from deleted bot", CreatedAt: formatFixedUTC(base.Add(3 * time.Minute))},
		{BotID: "private_bot", Role: "assistant", Text: "部署 pipeline private secret", CreatedAt: formatFixedUTC(base.Add(4 * time.Minute))},
	}
	for _, m := range msgs {
		if _, err := st.AppendMessage(m); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
	}

	checkSearch := func(label string) {
		t.Helper()
		// 2-char CJK query filtered by AllowedBotIDs (alpha + beta only).
		res, err := st.SearchHistory(HistorySearchOptions{
			Query:         "部署",
			BotID:         "*",
			AllowedBotIDs: []string{"alpha", "beta"},
			Limit:         1,
			MaxChars:      140,
		})
		if err != nil {
			t.Fatalf("%s search page 1: %v", label, err)
		}
		if res.Total != 2 || res.Returned != 1 || !res.HasMore || res.NextBefore == "" {
			t.Fatalf("%s unexpected page 1: %+v", label, res)
		}
		if res.Hits[0].BotID != "beta" || res.Hits[0].Role == "internal" {
			t.Fatalf("%s unexpected hit 1: %+v", label, res.Hits[0])
		}
		// Page 2 using NextBefore cursor.
		res2, err := st.SearchHistory(HistorySearchOptions{
			Query:         "部署",
			BotID:         "*",
			AllowedBotIDs: []string{"alpha", "beta"},
			Before:        res.NextBefore,
			Limit:         10,
			MaxChars:      140,
		})
		if err != nil {
			t.Fatalf("%s search page 2: %v", label, err)
		}
		if res2.Returned != 1 || res2.HasMore || res2.Hits[0].BotID != "alpha" || res2.Hits[0].Role == "internal" {
			t.Fatalf("%s unexpected page 2: %+v", label, res2)
		}
	}

	// Test in-memory trigram index path.
	checkSearch("in-memory")

	// Force SQL/FTS5 fallback path by simulating index overflow.
	st.histIdxMu.Lock()
	st.histIdx = nil
	st.histIdxOverflow = true
	st.histIdxMu.Unlock()
	checkSearch("sql-fallback")
}
