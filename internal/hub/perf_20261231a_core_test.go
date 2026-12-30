package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bot-hub/internal/config"
)

func setupPerf20261231aHub(tb testing.TB, botCount int) *Hub {
	tb.Helper()
	dir := tb.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	var buf bytes.Buffer
	buf.WriteString(`{"primaryBotId":"bot-00","bots":[`)
	for i := 0; i < botCount; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		priv := "false"
		if i == botCount-1 {
			priv = "true"
		}
		fmt.Fprintf(&buf, `{"id":"bot-%02d","name":"Bot %02d","workspace":"./workspaces/bot-%02d","harness":"agy","model":"gemini-4-neon-medium","privateSessions":%s}`, i, i, i, priv)
	}
	buf.WriteString(`]}`)
	if err := os.WriteFile(cfgPath, buf.Bytes(), 0o600); err != nil {
		tb.Fatal(err)
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		tb.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(dir, "messages"))
	if err != nil {
		tb.Fatal(err)
	}
	reg := harness.NewRegistry()
	h := New(cfg, store, msgStore, reg)
	baseNow := time.Date(2026, 12, 31, 0, 20, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return baseNow })
	tb.Cleanup(func() {
		h.Close()
		_ = store.Close()
	})
	return h
}

func seedPerf20261231aMessages(tb testing.TB, h *Hub, botID string) {
	tb.Helper()
	if _, err := h.store.AppendMessage(state.ChatMessage{
		ID:        botID + "-m1",
		BotID:     botID,
		Role:      "assistant",
		Text:      "benchmark token alpha beta gamma",
		CreatedAt: "2026-12-30T10:00:00.000000000Z",
	}); err != nil {
		tb.Fatal(err)
	}
}

func BenchmarkPerf20261231a_SearchMessages_Global(b *testing.B) {
	h := setupPerf20261231aHub(b, 12)
	seedPerf20261231aMessages(b, h, "bot-00")
	opts := state.HistorySearchOptions{
		Query: "benchmark",
		BotID: "*",
		Limit: 20,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := h.SearchMessages("bot-00", false, opts)
		if err != nil || res == nil {
			b.Fatalf("SearchMessages global failed: res=%v err=%v", res, err)
		}
	}
}

func BenchmarkPerf20261231a_SearchMessages_SingleBot(b *testing.B) {
	h := setupPerf20261231aHub(b, 12)
	seedPerf20261231aMessages(b, h, "bot-00")
	opts := state.HistorySearchOptions{
		Query: "benchmark",
		BotID: "bot-00",
		Limit: 20,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := h.SearchMessages("bot-00", false, opts)
		if err != nil || res == nil {
			b.Fatalf("SearchMessages single failed: res=%v err=%v", res, err)
		}
	}
}

func BenchmarkPerf20261231a_TotalUnreadBadgeCount(b *testing.B) {
	h := setupPerf20261231aHub(b, 12)
	// Warm unread summary cache for all bots.
	_ = h.TotalUnreadBadgeCount()
	// Add local pending items to exercise pending count path.
	h.approvalsMu.Lock()
	h.approvals["ap-1"] = &pendingApprovalEntry{item: PendingApproval{ID: "ap-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:01Z"}}
	h.approvals["ap-2"] = &pendingApprovalEntry{item: PendingApproval{ID: "ap-2", BotID: "bot-01", CreatedAt: "2026-12-30T10:00:02Z"}}
	h.approvalsMu.Unlock()
	h.questionsMu.Lock()
	h.questions["q-1"] = &pendingQuestionEntry{item: PendingQuestion{ID: "q-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:03Z"}}
	h.questionsMu.Unlock()
	h.secretsMu.Lock()
	h.secrets["s-1"] = &pendingSecretEntry{item: PendingSecretRequest{ID: "s-1", BotID: "bot-02", CreatedAt: "2026-12-30T10:00:04Z"}}
	h.secretsMu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		sink = h.TotalUnreadBadgeCount()
	}
	if sink < 4 {
		b.Fatalf("unexpected badge count: %d", sink)
	}
}

func BenchmarkPerf20261231a_TotalUnreadBadgeCount_WithRemote(b *testing.B) {
	h := setupPerf20261231aHub(b, 12)
	_ = h.TotalUnreadBadgeCount()
	h.approvalsMu.Lock()
	h.approvals["ap-1"] = &pendingApprovalEntry{item: PendingApproval{ID: "ap-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:01Z"}}
	h.approvalsMu.Unlock()
	h.ApplyRemoteApprovals("peer-host-b", []PendingApproval{
		{ID: "ap-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:01Z"}, // duplicate of local
		{ID: "ap-remote-1", BotID: "bot-03", CreatedAt: "2026-12-30T10:00:10Z"},
		{ID: "ap-remote-2", BotID: "bot-04", CreatedAt: "2026-12-30T10:00:11Z"},
	})
	h.ApplyRemoteQuestions("peer-host-b", []PendingQuestion{
		{ID: "q-remote-1", BotID: "bot-01", CreatedAt: "2026-12-30T10:00:12Z"},
	})
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		sink = h.TotalUnreadBadgeCount()
	}
	if sink < 4 {
		b.Fatalf("unexpected badge count: %d", sink)
	}
}

func BenchmarkPerf20261231a_BotReadSSEEncode(b *testing.B) {
	evt := Event{
		Type:  "bot_read",
		BotID: "bot-00",
		Payload: BotReadPayload{
			BotID:            "bot-00",
			LastReadAt:       "2026-12-30T10:00:00.000000000Z",
			LastReadMsgID:    "bot-00-m1",
			FirstUnreadMsgID: "bot-00-m2",
			UnreadCount:      3,
			ManualUnread:     false,
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func TestPerf20261231a_SearchMessagesSemantics(t *testing.T) {
	h := setupPerf20261231aHub(t, 4) // bot-03 is privateSessions=true
	seedPerf20261231aMessages(t, h, "bot-00")
	seedPerf20261231aMessages(t, h, "bot-03")

	// Missing bot returns empty hits without error.
	res, err := h.SearchMessages("bot-00", false, state.HistorySearchOptions{Query: "benchmark", BotID: "nope"})
	if err != nil || len(res.Hits) != 0 {
		t.Fatalf("missing bot: res=%+v err=%v", res, err)
	}
	// Private bot accessed by another caller returns ErrForbidden.
	if _, err := h.SearchMessages("bot-00", false, state.HistorySearchOptions{Query: "benchmark", BotID: "bot-03"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for private bot, got %v", err)
	}
	// Private bot accessed by restricted device returns ErrForbidden.
	if _, err := h.SearchMessages("", true, state.HistorySearchOptions{Query: "benchmark", BotID: "bot-03"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for restricted device, got %v", err)
	}
	// Single-bot search for own bot works.
	res, err = h.SearchMessages("bot-00", false, state.HistorySearchOptions{Query: "benchmark", BotID: "bot-00"})
	if err != nil || len(res.Hits) != 1 || res.Hits[0].BotID != "bot-00" {
		t.Fatalf("single bot search: res=%+v err=%v", res, err)
	}
	// Global search from bot-00 excludes private bot-03.
	res, err = h.SearchMessages("bot-00", false, state.HistorySearchOptions{Query: "benchmark", BotID: "*"})
	if err != nil || len(res.Hits) != 1 || res.Hits[0].BotID != "bot-00" {
		t.Fatalf("global search exclusion: res=%+v err=%v", res, err)
	}
}

func TestPerf20261231a_TotalUnreadBadgeCountDedup(t *testing.T) {
	h := setupPerf20261231aHub(t, 4)
	h.approvalsMu.Lock()
	h.approvals["ap-1"] = &pendingApprovalEntry{item: PendingApproval{ID: "ap-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:01Z"}}
	h.approvalsMu.Unlock()
	h.ApplyRemoteApprovals("peer-b", []PendingApproval{
		{ID: "ap-1", BotID: "bot-00", CreatedAt: "2026-12-30T10:00:01Z"},       // dup of local
		{ID: "ap-rem-1", BotID: "bot-01", CreatedAt: "2026-12-30T10:00:02Z"},   // unique
	})
	h.ApplyRemoteApprovals("peer-c", []PendingApproval{
		{ID: "ap-rem-1", BotID: "bot-01", CreatedAt: "2026-12-30T10:00:02Z"}, // dup across peers
		{ID: "ap-rem-2", BotID: "bot-02", CreatedAt: "2026-12-30T10:00:03Z"}, // unique
	})
	want := len(h.ListTakeovers()) + len(h.ListApprovals("")) + len(h.ListQuestions("")) + len(h.ListSecrets(""))
	if got := h.TotalUnreadBadgeCount(); got != want {
		t.Fatalf("TotalUnreadBadgeCount=%d want=%d", got, want)
	}
}

func TestPerf20261231a_BotReadPayloadSSEParity(t *testing.T) {
	cases := []BotReadPayload{
		{BotID: "bot-00", UnreadCount: 0},
		{
			BotID:            "bot-00",
			LastReadAt:       "2026-12-30T10:00:00.000000000Z",
			LastReadMsgID:    "m\"1",
			FirstUnreadMsgID: "m<2>&3",
			UnreadCount:      5,
			ManualUnread:     true,
		},
	}
	for _, p := range cases {
		evt := Event{Type: "bot_read", BotID: p.BotID, Payload: p}
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			t.Fatalf("preMarshalEventSuffixPooled: %v", err)
		}
		wire := buildSSEFrameFromSuffix("ep1", 9, evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		idx := bytes.Index(wire, []byte("\ndata: "))
		if idx < 0 {
			t.Fatalf("missing data line: %q", string(wire))
		}
		got := bytes.TrimSuffix(wire[idx+len("\ndata: "):], []byte("\n\n"))
		wantEvt := evt
		wantEvt.Seq = 9
		want, err := json.Marshal(wantEvt)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("SSE mismatch:\ngot:  %s\nwant: %s", string(got), string(want))
		}
	}
}
