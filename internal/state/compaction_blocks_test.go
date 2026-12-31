package state

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompactionBlockCRUD(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	t1 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	created, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:       "coder",
		SessionID:   "ses_001",
		Topic:       "OAuth token refresh pipeline",
		Summary:     "Implemented token refresh retry with jitter and added unit tests.",
		KeyFiles:    []string{"internal/auth/oauth.go", "internal/auth/oauth_test.go"},
		OpenTasks:   []string{"Add metrics counter for refresh failures"},
		FromMsgID:   "msg_1",
		ToMsgID:     "msg_12",
		MsgCount:    12,
		TokenBefore: 84000,
		TokenAfter:  12500,
		CreatedAt:   t1.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock: %v", err)
	}
	if !strings.HasPrefix(created.ID, "cmp_") || len(created.ID) != 12 {
		t.Fatalf("expected auto-generated cmp_<8-hex> id, got %q", created.ID)
	}
	if created.Tier != 1 {
		t.Fatalf("expected default tier=1, got %d", created.Tier)
	}

	got, ok := store.GetCompactionBlock(created.ID)
	if !ok {
		t.Fatalf("GetCompactionBlock(%q) not found", created.ID)
	}
	if got.Topic != created.Topic || got.Summary != created.Summary || got.MsgCount != 12 || got.TokenBefore != 84000 || got.TokenAfter != 12500 {
		t.Fatalf("unexpected GetCompactionBlock result: %+v", got)
	}
	if len(got.KeyFiles) != 2 || got.KeyFiles[0] != "internal/auth/oauth.go" {
		t.Fatalf("unexpected KeyFiles: %+v", got.KeyFiles)
	}
	if len(got.OpenTasks) != 1 || got.OpenTasks[0] != "Add metrics counter for refresh failures" {
		t.Fatalf("unexpected OpenTasks: %+v", got.OpenTasks)
	}

	if _, ok := store.GetCompactionBlock("cmp_nonexistent"); ok {
		t.Fatalf("expected missing block to return ok=false")
	}

	second, err := store.CreateCompactionBlock(CompactionBlock{
		ID:        "cmp_custom02",
		BotID:     "coder",
		SessionID: "ses_002",
		Tier:      1,
		Topic:     "SQLite WAL tuning",
		Summary:   "Adjusted busy_timeout and cache_size pragmas.",
		CreatedAt: t1.Add(5 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock second: %v", err)
	}
	_, err = store.CreateCompactionBlock(CompactionBlock{
		BotID:     "other-bot",
		SessionID: "ses_other",
		Topic:     "Other bot work",
		Summary:   "Unrelated summary",
		CreatedAt: t1.Add(10 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock other: %v", err)
	}

	listed, err := store.ListCompactionBlocks("coder", false, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocks: %v", err)
	}
	if len(listed) != 2 || listed[0].ID != second.ID || listed[1].ID != created.ID {
		t.Fatalf("expected newest-first order for coder, got %+v", listed)
	}

	limited, err := store.ListCompactionBlocks("coder", false, 1)
	if err != nil {
		t.Fatalf("ListCompactionBlocks limit=1: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != second.ID {
		t.Fatalf("expected 1 newest block, got %+v", limited)
	}
}

func TestCompactionBlockSupersedeT1ToT2(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)
	c1, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_a", Tier: 1, Topic: "Phase 1 schema", Summary: "Created tables",
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create c1: %v", err)
	}
	c2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_b", Tier: 1, Topic: "Phase 2 API", Summary: "Added endpoints",
		CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create c2: %v", err)
	}
	parent, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_b", Tier: 2, Topic: "Full feature milestone",
		Summary:       "Distilled schema + API work into a single milestone block.",
		ChildBlockIDs: []string{c1.ID, c2.ID},
		CreatedAt:     base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := store.SupersedeCompactionBlocks([]string{c1.ID, c2.ID}, parent.ID); err != nil {
		t.Fatalf("SupersedeCompactionBlocks: %v", err)
	}

	active, err := store.ListCompactionBlocks("dev", true, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocks activeOnly: %v", err)
	}
	if len(active) != 1 || active[0].ID != parent.ID || active[0].Tier != 2 {
		t.Fatalf("expected only T2 parent active, got %+v", active)
	}

	all, err := store.ListCompactionBlocks("dev", false, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocks all: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 total blocks, got %d", len(all))
	}

	gotC1, ok := store.GetCompactionBlock(c1.ID)
	if !ok || gotC1.SupersededBy != parent.ID {
		t.Fatalf("expected c1.SupersededBy=%q, got %+v (ok=%v)", parent.ID, gotC1, ok)
	}
}

func TestCompactionBlockSearchFTSAndIsolation(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	zhFull := "\u8eab\u4efd\u8ba4\u8bc1\u4e0e\u4ee4\u724c\u5237\u65b0"
	zhShort := "\u8ba4\u8bc1"
	zhLong := "\u8eab\u4efd\u8ba4\u8bc1"

	base := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	b1, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "dev",
		SessionID: "ses_1",
		Topic:     "Kubernetes ingress & TLS",
		Summary:   "Fixed cert-manager webhook timeout and 100%_verified rollout with \"strict-mode\".",
		KeyFiles:  []string{"deploy/k8s/ingress-v2.yaml"},
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b1: %v", err)
	}
	b2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "dev",
		SessionID: "ses_2",
		Topic:     zhFull,
		Summary:   "Completed " + zhFull + " gateway middleware.",
		KeyFiles:  []string{"internal/gateway/auth_handler.go"},
		CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b2: %v", err)
	}
	b3, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "private-bot",
		SessionID: "ses_priv",
		Topic:     "Kubernetes secret rotation",
		Summary:   "Rotated Kubernetes credentials for private cluster.",
		CreatedAt: base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b3: %v", err)
	}

	// English FTS5 search scoped to dev
	hits, err := store.SearchCompactionBlocks("dev", nil, "kubernetes", 10)
	if err != nil {
		t.Fatalf("SearchCompactionBlocks english: %v", err)
	}
	if len(hits) != 1 || hits[0].BlockID != b1.ID {
		t.Fatalf("expected only b1 for dev kubernetes search, got %+v", hits)
	}

	// Wildcard search with excludedBotIDs isolation
	wildHits, err := store.SearchCompactionBlocks("*", []string{"private-bot"}, "kubernetes", 10)
	if err != nil {
		t.Fatalf("SearchCompactionBlocks wildcard excluded: %v", err)
	}
	if len(wildHits) != 1 || wildHits[0].BlockID != b1.ID {
		t.Fatalf("expected private-bot excluded, got %+v", wildHits)
	}

	// Wildcard without exclusion finds both newest first
	allHits, err := store.SearchCompactionBlocks("*", nil, "kubernetes", 10)
	if err != nil {
		t.Fatalf("SearchCompactionBlocks wildcard all: %v", err)
	}
	if len(allHits) != 2 || allHits[0].BlockID != b3.ID || allHits[1].BlockID != b1.ID {
		t.Fatalf("expected [b3, b1], got %+v", allHits)
	}

	// Special characters & quotes & path matching
	for _, q := range []string{`"strict-mode"`, `100%_verified`, `deploy/k8s/ingress-v2.yaml`} {
		spHits, err := store.SearchCompactionBlocks("dev", nil, q, 10)
		if err != nil {
			t.Fatalf("SearchCompactionBlocks special %q: %v", q, err)
		}
		if len(spHits) != 1 || spHits[0].BlockID != b1.ID {
			t.Fatalf("expected b1 for query %q, got %+v", q, spHits)
		}
	}

	// Chinese trigram FTS (4 runes) and short LIKE fallback (2 runes)
	for _, q := range []string{zhLong, zhShort} {
		zhHits, err := store.SearchCompactionBlocks("dev", nil, q, 10)
		if err != nil {
			t.Fatalf("SearchCompactionBlocks CJK %q: %v", q, err)
		}
		if len(zhHits) != 1 || zhHits[0].BlockID != b2.ID {
			t.Fatalf("expected b2 for CJK query %q, got %+v", q, zhHits)
		}
	}

	// Empty query returns empty slice without error
	emptyHits, err := store.SearchCompactionBlocks("dev", nil, "   ", 10)
	if err != nil || len(emptyHits) != 0 {
		t.Fatalf("expected empty result for blank query, got %+v err=%v", emptyHits, err)
	}
}

func TestCompactionBlockLookupBySessionIDs(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC)
	oldBlk, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 1, Topic: "Old topic", CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create oldBlk: %v", err)
	}
	newBlk, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 2, Topic: "Active distilled topic", CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create newBlk: %v", err)
	}
	if err := store.SupersedeCompactionBlocks([]string{oldBlk.ID}, newBlk.ID); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	otherBlk, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_2", Tier: 1, Topic: "Session 2 topic", CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create otherBlk: %v", err)
	}

	meta := store.LookupBlocksBySessionIDs([]string{"ses_1", "ses_2", "ses_missing", "ses_1"})
	if len(meta) != 2 {
		t.Fatalf("expected 2 session matches, got %+v", meta)
	}
	if meta["ses_1"].ID != newBlk.ID || meta["ses_1"].Topic != "Active distilled topic" || meta["ses_1"].Tier != 2 {
		t.Fatalf("expected active newBlk for ses_1, got %+v", meta["ses_1"])
	}
	if meta["ses_2"].ID != otherBlk.ID || meta["ses_2"].Topic != "Session 2 topic" {
		t.Fatalf("expected otherBlk for ses_2, got %+v", meta["ses_2"])
	}
}

func TestCompactionBlockGetMessagesT1AndT2(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	longBody := strings.Repeat("untruncated-payload-", 150) // 3000 chars

	appendMsg := func(sid, uid, role, text string, step int) ChatMessage {
		t.Helper()
		m, err := store.AppendMessage(ChatMessage{
			ID:        uid,
			BotID:     "coder",
			SessionID: sid,
			Turn:      step,
			Role:      role,
			From:      role,
			Text:      text,
			CreatedAt: base.Add(time.Duration(step) * time.Second).Format(time.RFC3339Nano),
		})
		if err != nil {
			t.Fatalf("AppendMessage %s: %v", uid, err)
		}
		return m
	}

	// Session 1: 5 messages + 1 internal marker, T1 block covers m1_2..m1_4
	appendMsg("ses_1", "m1_1", "user", "before range", 1)
	m12 := appendMsg("ses_1", "m1_2", "user", "start of t1a", 2)
	appendMsg("ses_1", "m1_int", "internal", "internal noise", 3)
	appendMsg("ses_1", "m1_3", "assistant", longBody, 4)
	m14 := appendMsg("ses_1", "m1_4", "user", "end of t1a", 5)
	appendMsg("ses_1", "m1_5", "assistant", "after range", 6)

	// Session 2: 2 messages, T1 block covers full session
	appendMsg("ses_2", "m2_1", "user", "start of t1b", 10)
	appendMsg("ses_2", "m2_2", "assistant", "end of t1b", 11)

	t1a, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "coder", SessionID: "ses_1", Tier: 1, Topic: "Part A",
		FromMsgID: m12.ID, ToMsgID: m14.ID, MsgCount: 3,
	})
	if err != nil {
		t.Fatalf("create t1a: %v", err)
	}
	t1b, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "coder", SessionID: "ses_2", Tier: 1, Topic: "Part B",
		MsgCount: 2,
	})
	if err != nil {
		t.Fatalf("create t1b: %v", err)
	}
	t2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "coder", SessionID: "ses_2", Tier: 2, Topic: "Combined A+B",
		ChildBlockIDs: []string{t1a.ID, t1b.ID}, MsgCount: 5,
	})
	if err != nil {
		t.Fatalf("create t2: %v", err)
	}

	// T1 range retrieval + untruncated verification
	blk, msgs, total, err := store.GetCompactionBlockMessages(t1a.ID, 0, 10)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages t1a: %v", err)
	}
	if blk.ID != t1a.ID || total != 3 || len(msgs) != 3 {
		t.Fatalf("expected 3 messages for t1a, got total=%d len=%d", total, len(msgs))
	}
	if msgs[0].ID != "m1_2" || msgs[1].ID != "m1_3" || msgs[2].ID != "m1_4" {
		t.Fatalf("unexpected message order: %+v", msgs)
	}
	if msgs[1].Text != longBody {
		t.Fatalf("expected untruncated 3000-char body, got len=%d", len(msgs[1].Text))
	}

	// T2 combined retrieval with pagination
	_, page1, totalT2, err := store.GetCompactionBlockMessages(t2.ID, 0, 3)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages t2 page1: %v", err)
	}
	if totalT2 != 5 || len(page1) != 3 || page1[0].ID != "m1_2" || page1[2].ID != "m1_4" {
		t.Fatalf("unexpected t2 page1: total=%d msgs=%+v", totalT2, page1)
	}
	_, page2, totalT2b, err := store.GetCompactionBlockMessages(t2.ID, 3, 10)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages t2 page2: %v", err)
	}
	if totalT2b != 5 || len(page2) != 2 || page2[0].ID != "m2_1" || page2[1].ID != "m2_2" {
		t.Fatalf("unexpected t2 page2: total=%d msgs=%+v", totalT2b, page2)
	}

	// Missing block returns sql.ErrNoRows
	if _, _, _, err := store.GetCompactionBlockMessages("cmp_missing", 0, 10); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing block, got %v", err)
	}
}

func TestCompactionBlockOpenRangeNotCachedStale(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "open_range.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	appendMsg := func(sid, uid, role, text string, step int) ChatMessage {
		t.Helper()
		m, err := store.AppendMessage(ChatMessage{
			ID:        uid,
			BotID:     "coder",
			SessionID: sid,
			Turn:      step,
			Role:      role,
			From:      role,
			Text:      text,
			CreatedAt: base.Add(time.Duration(step) * time.Second).Format(time.RFC3339Nano),
		})
		if err != nil {
			t.Fatalf("AppendMessage %s: %v", uid, err)
		}
		return m
	}

	// Open-range T1 block (ToMsgID == ""): starts with 2 messages
	mOpen1 := appendMsg("ses_open", "mo_1", "user", "initial message 1", 1)
	appendMsg("ses_open", "mo_2", "assistant", "initial message 2", 2)

	openBlock, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "coder",
		SessionID: "ses_open",
		Tier:      1,
		Topic:     "Active deferred checkpoint",
		FromMsgID: mOpen1.ID,
		ToMsgID:   "",
		MsgCount:  2,
	})
	if err != nil {
		t.Fatalf("create openBlock: %v", err)
	}

	// First read sees 2 messages and must NOT populate msgCache
	_, msgs, total, err := store.GetCompactionBlockMessages(openBlock.ID, 0, 20)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages(openBlock) #1: %v", err)
	}
	if total != 2 || len(msgs) != 2 {
		t.Fatalf("expected 2 messages on first read, got total=%d len=%d", total, len(msgs))
	}
	if _, hit := store.compactionCache.getMessages(openBlock.ID); hit {
		t.Fatalf("open-range block %s should not be cached in msgCache", openBlock.ID)
	}

	// Append a new message to the same session -> next read MUST see 3 messages
	mOpen3 := appendMsg("ses_open", "mo_3", "user", "appended message 3", 3)
	_, msgs, total, err = store.GetCompactionBlockMessages(openBlock.ID, 0, 20)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages(openBlock) #2: %v", err)
	}
	if total != 3 || len(msgs) != 3 || msgs[2].ID != mOpen3.ID {
		t.Fatalf("expected 3 messages ending with %s, got total=%d len=%d msgs=%+v", mOpen3.ID, total, len(msgs), msgs)
	}
	if _, hit := store.compactionCache.getMessages(openBlock.ID); hit {
		t.Fatalf("open-range block %s should still not be cached in msgCache", openBlock.ID)
	}

	// Closed T1 block (ToMsgID != "") MUST hit and populate msgCache
	mClosed1 := appendMsg("ses_closed", "mc_1", "user", "closed msg 1", 10)
	mClosed2 := appendMsg("ses_closed", "mc_2", "assistant", "closed msg 2", 11)
	closedBlock, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "coder",
		SessionID: "ses_closed",
		Tier:      1,
		Topic:     "Closed checkpoint",
		FromMsgID: mClosed1.ID,
		ToMsgID:   mClosed2.ID,
		MsgCount:  2,
	})
	if err != nil {
		t.Fatalf("create closedBlock: %v", err)
	}

	_, closedMsgs, closedTotal, err := store.GetCompactionBlockMessages(closedBlock.ID, 0, 20)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages(closedBlock) #1: %v", err)
	}
	if closedTotal != 2 || len(closedMsgs) != 2 {
		t.Fatalf("expected 2 messages for closedBlock, got total=%d len=%d", closedTotal, len(closedMsgs))
	}
	if cached, hit := store.compactionCache.getMessages(closedBlock.ID); !hit || len(cached) != 2 {
		t.Fatalf("expected closed block %s to be cached with 2 msgs, got hit=%v len=%d", closedBlock.ID, hit, len(cached))
	}
	// Second read from cache returns identical result
	_, closedMsgs2, closedTotal2, err := store.GetCompactionBlockMessages(closedBlock.ID, 0, 20)
	if err != nil || closedTotal2 != 2 || len(closedMsgs2) != 2 || closedMsgs2[1].ID != mClosed2.ID {
		t.Fatalf("expected cached read of closedBlock to return 2 msgs, got total=%d len=%d err=%v", closedTotal2, len(closedMsgs2), err)
	}

	// T2 block containing an open-range leaf child must NOT be cached
	openT2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:         "coder",
		SessionID:     "ses_open",
		Tier:          2,
		Topic:         "T2 with open leaf",
		ChildBlockIDs: []string{closedBlock.ID, openBlock.ID},
		MsgCount:      5,
	})
	if err != nil {
		t.Fatalf("create openT2: %v", err)
	}

	_, t2Msgs, t2Total, err := store.GetCompactionBlockMessages(openT2.ID, 0, 20)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages(openT2) #1: %v", err)
	}
	if t2Total != 5 || len(t2Msgs) != 5 {
		t.Fatalf("expected 5 messages for openT2, got total=%d len=%d", t2Total, len(t2Msgs))
	}
	if _, hit := store.compactionCache.getMessages(openT2.ID); hit {
		t.Fatalf("T2 block %s with open leaf child should not be cached", openT2.ID)
	}

	mOpen4 := appendMsg("ses_open", "mo_4", "assistant", "appended message 4", 4)
	_, t2Msgs, t2Total, err = store.GetCompactionBlockMessages(openT2.ID, 0, 20)
	if err != nil {
		t.Fatalf("GetCompactionBlockMessages(openT2) #2: %v", err)
	}
	if t2Total != 6 || len(t2Msgs) != 6 {
		t.Fatalf("expected 6 messages for openT2 after append, got total=%d len=%d", t2Total, len(t2Msgs))
	}
	foundNew := false
	for _, m := range t2Msgs {
		if m.ID == mOpen4.ID {
			foundNew = true
			break
		}
	}
	if !foundNew {
		t.Fatalf("expected newly appended message %s in openT2 results", mOpen4.ID)
	}

	// T2 block with all closed leaf children MUST be cached
	closedT2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:         "coder",
		SessionID:     "ses_closed",
		Tier:          2,
		Topic:         "T2 with closed leaves",
		ChildBlockIDs: []string{closedBlock.ID},
		MsgCount:      2,
	})
	if err != nil {
		t.Fatalf("create closedT2: %v", err)
	}
	_, ct2Msgs, ct2Total, err := store.GetCompactionBlockMessages(closedT2.ID, 0, 20)
	if err != nil || ct2Total != 2 || len(ct2Msgs) != 2 {
		t.Fatalf("GetCompactionBlockMessages(closedT2): total=%d len=%d err=%v", ct2Total, len(ct2Msgs), err)
	}
	if cached, hit := store.compactionCache.getMessages(closedT2.ID); !hit || len(cached) != 2 {
		t.Fatalf("expected closed T2 block %s to be cached with 2 msgs, got hit=%v len=%d", closedT2.ID, hit, len(cached))
	}
}

func TestCompactionBlockColdStartHydration(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "cold_start.db")

	store1, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore(1): %v", err)
	}

	base := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	m1, err := store1.AppendMessage(ChatMessage{
		ID: "cm_1", BotID: "coder", SessionID: "ses_cold_1", Turn: 1, Role: "user", From: "user",
		Text: "Cold start user message", CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("AppendMessage 1: %v", err)
	}
	m2, err := store1.AppendMessage(ChatMessage{
		ID: "cm_2", BotID: "coder", SessionID: "ses_cold_1", Turn: 2, Role: "assistant", From: "bot:coder",
		Text: "Cold start assistant reply", CreatedAt: base.Add(time.Second).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("AppendMessage 2: %v", err)
	}

	b1, err := store1.CreateCompactionBlock(CompactionBlock{
		BotID: "coder", SessionID: "ses_cold_1", Tier: 1,
		Topic: "Auth pipeline migration", Summary: "Migrated OAuth2 token refresh and PKCE verifier.",
		KeyFiles: []string{"internal/auth/pkce.go"}, FromMsgID: m1.ID, ToMsgID: m2.ID, MsgCount: 2,
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b1: %v", err)
	}
	b2, err := store1.CreateCompactionBlock(CompactionBlock{
		BotID: "coder", SessionID: "ses_cold_1", Tier: 2,
		Topic: "Auth milestone distilled", Summary: "Distilled OAuth2 and PKCE milestone for production.",
		ChildBlockIDs: []string{b1.ID}, MsgCount: 2,
		CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b2: %v", err)
	}
	if err := store1.SupersedeCompactionBlocks([]string{b1.ID}, b2.ID); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	b3, err := store1.CreateCompactionBlock(CompactionBlock{
		BotID: "private", SessionID: "ses_cold_priv", Tier: 1,
		Topic: "Private PKCE secrets", Summary: "Rotated private OAuth2 credentials.",
		CreatedAt: base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b3: %v", err)
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("Close store1: %v", err)
	}

	// Open a brand new Store pointing at the same SQLite DB file (cold cache)
	store2, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore(2): %v", err)
	}
	defer store2.Close()

	// Verify durable FTS5 table was populated on write
	var ftsCount int
	if err := store2.ReadDB().QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts WHERE compaction_blocks_fts MATCH '"pkce"'`).Scan(&ftsCount); err != nil {
		t.Fatalf("query compaction_blocks_fts: %v", err)
	}
	if ftsCount != 3 {
		t.Fatalf("expected 3 durable FTS5 rows for pkce, got %d", ftsCount)
	}

	// Verify GetCompactionBlock hydrates from disk
	gotB1, ok := store2.GetCompactionBlock(b1.ID)
	if !ok || gotB1.SupersededBy != b2.ID || len(gotB1.KeyFiles) != 1 || gotB1.KeyFiles[0] != "internal/auth/pkce.go" {
		t.Fatalf("cold GetCompactionBlock(b1) mismatch: ok=%v got=%+v", ok, gotB1)
	}

	// Verify ListCompactionBlocks activeOnly vs all
	active, err := store2.ListCompactionBlocks("coder", true, 10)
	if err != nil || len(active) != 1 || active[0].ID != b2.ID {
		t.Fatalf("cold ListCompactionBlocks active mismatch: len=%d err=%v got=%+v", len(active), err, active)
	}
	all, err := store2.ListCompactionBlocks("coder", false, 10)
	if err != nil || len(all) != 2 || all[0].ID != b2.ID || all[1].ID != b1.ID {
		t.Fatalf("cold ListCompactionBlocks all mismatch: len=%d err=%v got=%+v", len(all), err, all)
	}

	// Verify LookupBlocksBySessionIDs prefers active T2 block
	meta := store2.LookupBlocksBySessionIDs([]string{"ses_cold_1", "ses_cold_priv"})
	if len(meta) != 2 || meta["ses_cold_1"].ID != b2.ID || meta["ses_cold_priv"].ID != b3.ID {
		t.Fatalf("cold LookupBlocksBySessionIDs mismatch: %+v", meta)
	}

	// Verify multi-term AND search + excludedBotIDs
	hits, err := store2.SearchCompactionBlocks("*", []string{"private"}, "oauth2 pkce", 10)
	if err != nil || len(hits) != 2 || hits[0].BlockID != b2.ID || hits[1].BlockID != b1.ID {
		t.Fatalf("cold multi-term search mismatch: err=%v hits=%+v", err, hits)
	}

	// Verify GetCompactionBlockMessages on cold store + warm repeat
	for pass := 0; pass < 2; pass++ {
		blk, msgs, total, err := store2.GetCompactionBlockMessages(b2.ID, 0, 10)
		if err != nil || blk.ID != b2.ID || total != 2 || len(msgs) != 2 || msgs[0].ID != "cm_1" || msgs[1].ID != "cm_2" {
			t.Fatalf("pass %d GetCompactionBlockMessages mismatch: total=%d err=%v msgs=%+v", pass, total, err, msgs)
		}
	}
}

func TestCompactionBlockConcurrentAccess(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "concurrent.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		gid := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				blk, err := store.CreateCompactionBlock(CompactionBlock{
					BotID:     "coder",
					SessionID: fmt.Sprintf("ses_g%d_%d", gid, i),
					Tier:      1,
					Topic:     fmt.Sprintf("Concurrent topic %d-%d", gid, i),
					Summary:   "Testing concurrent cache consistency under race detector.",
				})
				if err != nil {
					t.Errorf("CreateCompactionBlock: %v", err)
					return
				}
				if _, ok := store.GetCompactionBlock(blk.ID); !ok {
					t.Errorf("GetCompactionBlock(%s) not found", blk.ID)
				}
				if _, err := store.ListCompactionBlocks("coder", true, 5); err != nil {
					t.Errorf("ListCompactionBlocks: %v", err)
				}
				if _, err := store.SearchCompactionBlocks("coder", nil, "concurrent race", 5); err != nil {
					t.Errorf("SearchCompactionBlocks: %v", err)
				}
				_ = store.LookupBlocksBySessionIDs([]string{blk.SessionID})
			}
		}()
	}
	wg.Wait()
}

func BenchmarkCreateCompactionBlock(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.CreateCompactionBlock(CompactionBlock{
			BotID:       "coder",
			SessionID:   fmt.Sprintf("ses_%d", i),
			Tier:        1,
			Topic:       "Benchmark compaction block topic",
			Summary:     "Distilled context summary covering authentication middleware, caching, and database migrations.",
			KeyFiles:    []string{"internal/state/compaction_blocks.go", "internal/config/config.go"},
			OpenTasks:   []string{"Verify latency budgets"},
			MsgCount:    24,
			TokenBefore: 90000,
			TokenAfter:  14000,
		}); err != nil {
			b.Fatalf("CreateCompactionBlock: %v", err)
		}
	}
}

func BenchmarkListCompactionBlocks(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	for i := 0; i < 200; i++ {
		if _, err := store.CreateCompactionBlock(CompactionBlock{
			BotID:     "coder",
			SessionID: fmt.Sprintf("ses_%d", i),
			Tier:      1,
			Topic:     fmt.Sprintf("Topic %d", i),
			Summary:   "Benchmark summary content for listing performance.",
		}); err != nil {
			b.Fatalf("seed: %v", err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		blocks, err := store.ListCompactionBlocks("coder", true, 20)
		if err != nil || len(blocks) != 20 {
			b.Fatalf("ListCompactionBlocks: len=%d err=%v", len(blocks), err)
		}
	}
}

func BenchmarkSearchCompactionBlocks(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	for i := 0; i < 200; i++ {
		topic := fmt.Sprintf("General task %d", i)
		summary := "Routine maintenance and refactoring work."
		if i%20 == 0 {
			topic = fmt.Sprintf("Kubernetes ingress migration %d", i)
			summary = "Updated cert-manager TLS issuers and ingress annotations."
		}
		if _, err := store.CreateCompactionBlock(CompactionBlock{
			BotID:     "coder",
			SessionID: fmt.Sprintf("ses_%d", i),
			Tier:      1,
			Topic:     topic,
			Summary:   summary,
			KeyFiles:  []string{"deploy/k8s/ingress.yaml"},
		}); err != nil {
			b.Fatalf("seed: %v", err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := store.SearchCompactionBlocks("coder", nil, "kubernetes", 10)
		if err != nil || len(hits) == 0 {
			b.Fatalf("SearchCompactionBlocks: len=%d err=%v", len(hits), err)
		}
	}
}

func BenchmarkLookupBlocksBySessionIDs(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	sids := make([]string, 0, 20)
	for i := 0; i < 200; i++ {
		sid := fmt.Sprintf("ses_%d", i)
		if i < 20 {
			sids = append(sids, sid)
		}
		if _, err := store.CreateCompactionBlock(CompactionBlock{
			BotID:     "coder",
			SessionID: sid,
			Tier:      1,
			Topic:     fmt.Sprintf("Session %d summary", i),
		}); err != nil {
			b.Fatalf("seed: %v", err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := store.LookupBlocksBySessionIDs(sids)
		if len(got) != 20 {
			b.Fatalf("expected 20 matches, got %d", len(got))
		}
	}
}

func BenchmarkGetCompactionBlockMessages(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	var firstID, lastID string
	for i := 0; i < 50; i++ {
		m, err := store.AppendMessage(ChatMessage{
			BotID:     "coder",
			SessionID: "ses_bench",
			Turn:      i + 1,
			Role:      "assistant",
			From:      "bot:coder",
			Text:      fmt.Sprintf("Message payload %d with detailed technical context.", i),
			CreatedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		})
		if err != nil {
			b.Fatalf("AppendMessage: %v", err)
		}
		if i == 0 {
			firstID = m.ID
		}
		lastID = m.ID
	}
	blk, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:     "coder",
		SessionID: "ses_bench",
		Tier:      1,
		Topic:     "Bench messages block",
		FromMsgID: firstID,
		ToMsgID:   lastID,
		MsgCount:  50,
	})
	if err != nil {
		b.Fatalf("CreateCompactionBlock: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, msgs, total, err := store.GetCompactionBlockMessages(blk.ID, 0, 50)
		if err != nil || total != 50 || len(msgs) != 50 {
			b.Fatalf("GetCompactionBlockMessages: total=%d len=%d err=%v", total, len(msgs), err)
		}
	}
}

func TestListCompactionBlocksSince(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Minute)
	t2 := base.Add(2 * time.Minute)
	t3 := base.Add(3 * time.Minute)
	t4 := base.Add(4 * time.Minute)

	// Insert out of chronological order to verify ASC sorting.
	b3, err := store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_since_3", BotID: "alpha", SessionID: "s3", Topic: "Third", CreatedAt: t3.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b3: %v", err)
	}
	b1, err := store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_since_1", BotID: "alpha", SessionID: "s1", Topic: "First", CreatedAt: t1.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b1: %v", err)
	}
	_, err = store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_since_other", BotID: "beta", SessionID: "sb", Topic: "OtherBot", CreatedAt: t2.Add(30 * time.Second).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	b4, err := store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_since_4", BotID: "alpha", SessionID: "s4", Topic: "Fourth", CreatedAt: t4.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b4: %v", err)
	}
	b2, err := store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_since_2", BotID: "alpha", SessionID: "s2", Topic: "Second", CreatedAt: t2.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b2: %v", err)
	}

	all, err := store.ListCompactionBlocksSince("alpha", "", 0)
	if err != nil {
		t.Fatalf("ListCompactionBlocksSince(all): %v", err)
	}
	if len(all) != 4 || all[0].ID != b1.ID || all[1].ID != b2.ID || all[2].ID != b3.ID || all[3].ID != b4.ID {
		t.Fatalf("expected [b1 b2 b3 b4] in ASC order, got %+v", all)
	}

	page1, err := store.ListCompactionBlocksSince("alpha", b1.CreatedAt, 2)
	if err != nil {
		t.Fatalf("ListCompactionBlocksSince(page1): %v", err)
	}
	if len(page1) != 2 || page1[0].ID != b2.ID || page1[1].ID != b3.ID {
		t.Fatalf("expected [b2 b3] after b1 with limit 2, got %+v", page1)
	}

	page2, err := store.ListCompactionBlocksSince("alpha", page1[len(page1)-1].CreatedAt, 2)
	if err != nil {
		t.Fatalf("ListCompactionBlocksSince(page2): %v", err)
	}
	if len(page2) != 1 || page2[0].ID != b4.ID {
		t.Fatalf("expected [b4] after b3, got %+v", page2)
	}

	empty, err := store.ListCompactionBlocksSince("alpha", b4.CreatedAt, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocksSince(empty): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected 0 blocks after b4, got %+v", empty)
	}

	// Non-fixed RFC3339 sinceUTC should normalize cleanly and match strictly >.
	fromRFC3339, err := store.ListCompactionBlocksSince("alpha", t2.Format(time.RFC3339), 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocksSince(RFC3339): %v", err)
	}
	if len(fromRFC3339) != 2 || fromRFC3339[0].ID != b3.ID || fromRFC3339[1].ID != b4.ID {
		t.Fatalf("expected [b3 b4] after t2 RFC3339, got %+v", fromRFC3339)
	}
}

func TestDistillCompactionBlocksAtomicSuccess(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "distill_success.db")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	b1, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 1, Topic: "Step 1", Summary: "First step",
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b1: %v", err)
	}
	b2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_2", Tier: 1, Topic: "Step 2", Summary: "Second step",
		CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b2: %v", err)
	}

	t2, err := store.DistillCompactionBlocks(CompactionBlock{
		BotID:         "dev",
		SessionID:     "ses_2",
		Tier:          2,
		Topic:         "Distilled milestone",
		Summary:       "Combined step 1 and step 2.",
		ChildBlockIDs: []string{b1.ID, b2.ID},
		CreatedAt:     base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	}, []string{b1.ID, b2.ID, "", b1.ID})
	if err != nil {
		t.Fatalf("DistillCompactionBlocks: %v", err)
	}
	if t2.ID == "" || t2.Tier != 2 {
		t.Fatalf("unexpected distilled parent: %+v", t2)
	}

	// Verify in-memory cache state.
	active, err := store.ListCompactionBlocks("dev", true, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocks active: %v", err)
	}
	if len(active) != 1 || active[0].ID != t2.ID {
		t.Fatalf("expected only %s active in cache, got %+v", t2.ID, active)
	}
	for _, id := range []string{b1.ID, b2.ID} {
		got, ok := store.GetCompactionBlock(id)
		if !ok || got.SupersededBy != t2.ID {
			t.Fatalf("cache: expected %s.SupersededBy=%q, got %+v (ok=%v)", id, t2.ID, got, ok)
		}
	}

	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	// Verify on fresh DB reopen.
	reopened, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore reopen: %v", err)
	}
	defer reopened.Close()

	activeReopened, err := reopened.ListCompactionBlocks("dev", true, 10)
	if err != nil {
		t.Fatalf("reopened ListCompactionBlocks active: %v", err)
	}
	if len(activeReopened) != 1 || activeReopened[0].ID != t2.ID {
		t.Fatalf("expected only %s active after reopen, got %+v", t2.ID, activeReopened)
	}
	for _, id := range []string{b1.ID, b2.ID} {
		got, ok := reopened.GetCompactionBlock(id)
		if !ok || got.SupersededBy != t2.ID {
			t.Fatalf("reopened: expected %s.SupersededBy=%q, got %+v (ok=%v)", id, t2.ID, got, ok)
		}
	}
}

func TestDistillCompactionBlocksRollbackLeavesChildrenActive(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "distill_rollback.db")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	base := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	dup, err := store.CreateCompactionBlock(CompactionBlock{
		ID: "cmp_existing_pk", BotID: "dev", SessionID: "ses_0", Tier: 1, Topic: "Existing", Summary: "Already exists",
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create dup: %v", err)
	}
	b1, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 1, Topic: "Child 1", Summary: "First child",
		CreatedAt: base.Add(time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b1: %v", err)
	}
	b2, err := store.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_2", Tier: 1, Topic: "Child 2", Summary: "Second child",
		CreatedAt: base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("create b2: %v", err)
	}

	_, err = store.DistillCompactionBlocks(CompactionBlock{
		ID:            dup.ID,
		BotID:         "dev",
		SessionID:     "ses_2",
		Tier:          2,
		Topic:         "Conflicting T2",
		Summary:       "Should fail on duplicate primary key.",
		ChildBlockIDs: []string{b1.ID, b2.ID},
		CreatedAt:     base.Add(3 * time.Minute).Format(time.RFC3339Nano),
	}, []string{b1.ID, b2.ID})
	if err == nil {
		t.Fatalf("expected error from duplicate primary key insert, got nil")
	}

	// Verify zero partial T2 block and both children remain active in cache.
	allCache, err := store.ListCompactionBlocks("dev", false, 10)
	if err != nil {
		t.Fatalf("ListCompactionBlocks all: %v", err)
	}
	if len(allCache) != 3 {
		t.Fatalf("expected exactly 3 blocks (no partial T2) in cache, got %d: %+v", len(allCache), allCache)
	}
	for _, b := range allCache {
		if b.Tier == 2 {
			t.Fatalf("unexpected T2 block in cache after rollback: %+v", b)
		}
	}
	for _, id := range []string{b1.ID, b2.ID} {
		got, ok := store.GetCompactionBlock(id)
		if !ok || got.SupersededBy != "" {
			t.Fatalf("cache: expected %s to remain active (SupersededBy==\"\"), got %+v (ok=%v)", id, got, ok)
		}
	}

	// Verify directly in SQLite as well.
	var t2Count int
	if err := store.ReadDB().QueryRow(`SELECT COUNT(*) FROM compaction_blocks WHERE tier = 2`).Scan(&t2Count); err != nil {
		t.Fatalf("query t2 count: %v", err)
	}
	if t2Count != 0 {
		t.Fatalf("expected 0 T2 rows in sqlite after rollback, got %d", t2Count)
	}
	for _, id := range []string{b1.ID, b2.ID} {
		var supersededBy string
		if err := store.ReadDB().QueryRow(`SELECT superseded_by FROM compaction_blocks WHERE id = ?`, id).Scan(&supersededBy); err != nil {
			t.Fatalf("query superseded_by for %s: %v", id, err)
		}
		if supersededBy != "" {
			t.Fatalf("sqlite: expected %s.superseded_by==\"\", got %q", id, supersededBy)
		}
	}
}

func TestCommitTurnOutcomeFinalizesCompactionBlockBoundaryAndCache(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	sess, err := store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	userMsg, err := store.AppendMessage(ChatMessage{
		BotID: "coder", SessionID: sess.ID, Turn: 1, Role: "user", From: "web", Text: "fix compaction boundary",
	})
	if err != nil {
		t.Fatalf("AppendMessage user: %v", err)
	}
	blk, err := store.CreateCompactionBlock(CompactionBlock{
		BotID:       "coder",
		SessionID:   sess.ID,
		Tier:        1,
		Topic:       "Boundary",
		Summary:     "Mid-turn block",
		FromMsgID:   userMsg.ID,
		ToMsgID:     userMsg.ID,
		MsgCount:    1,
		TokenBefore: 0,
		TokenAfter:  200,
	})
	if err != nil {
		t.Fatalf("CreateCompactionBlock: %v", err)
	}
	// Prime immutable message cache before commit to ensure CommitTurnOutcome evicts stale cached messages.
	_, preMsgs, preTotal, err := store.GetCompactionBlockMessages(blk.ID, 0, 10)
	if err != nil || preTotal != 1 || len(preMsgs) != 1 {
		t.Fatalf("pre-commit GetCompactionBlockMessages: total=%d len=%d err=%v", preTotal, len(preMsgs), err)
	}

	commitRes, err := store.CommitTurnOutcome(TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		TurnUpdate: &TurnRecordUpdate{
			Harness:       "claude",
			Model:         "claude-sonnet-4-6",
			ContextTokens: 128000,
			IncrementTurn: true,
		},
		AppendMessages: []ChatMessage{{
			BotID: "coder", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "bot:coder",
			Text: "Final assistant answer persisted at commit.",
		}},
		FinalizeCompactionBlockID:     blk.ID,
		FinalizeCompactionTokenBefore: 128000,
		ArchiveAfterTurn:              true,
		ArchiveStatus:                 "compacted",
	})
	if err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}
	if commitRes.UpdatedCompactionBlock == nil {
		t.Fatalf("expected UpdatedCompactionBlock in TurnOutcomeResult")
	}
	got, ok := store.GetCompactionBlock(blk.ID)
	if !ok {
		t.Fatalf("GetCompactionBlock not found")
	}
	if got.TokenBefore != 128000 || got.MsgCount != 2 || got.ToMsgID != commitRes.AppendedMessages[0].ID {
		t.Fatalf("unexpected finalized block: %+v (assistant msg=%q)", got, commitRes.AppendedMessages[0].ID)
	}
	_, postMsgs, postTotal, err := store.GetCompactionBlockMessages(blk.ID, 0, 10)
	if err != nil || postTotal != 2 || len(postMsgs) != 2 || postMsgs[1].Text != "Final assistant answer persisted at commit." {
		t.Fatalf("post-commit GetCompactionBlockMessages failed to include final reply: total=%d msgs=%+v err=%v", postTotal, postMsgs, err)
	}
}
