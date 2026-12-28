package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedMultiLeafCompactionDB(b *testing.B) (*Store, CompactionBlock) {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		st.Close()
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(msg_uid, bot_id, session_id, role, text, created_at)
		VALUES (?, 'alpha', ?, 'user', 'hello compaction multi leaf', ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		st.Close()
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const sessions = 6
	const perSession = 600
	var childIDs []string
	for sIdx := 0; sIdx < sessions; sIdx++ {
		sid := fmt.Sprintf("sess_ml_%02d", sIdx)
		var fromID, toID string
		for i := 0; i < perSession; i++ {
			uid := fmt.Sprintf("m_%02d_%04d", sIdx, i)
			ts := formatFixedUTC(base.Add(time.Duration(sIdx*1000+i) * time.Second))
			if i == 300 {
				fromID = uid
			}
			if i == 319 {
				toID = uid
			}
			if _, err := stmt.Exec(uid, sid, ts); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				st.Close()
				b.Fatal(err)
			}
		}
		cid := fmt.Sprintf("cb_leaf_%02d", sIdx)
		childIDs = append(childIDs, cid)
		if _, err := tx.Exec(`
			INSERT INTO compaction_blocks(id, bot_id, session_id, tier, topic, summary, from_msg_id, to_msg_id, msg_count, created_at)
			VALUES (?, 'alpha', ?, 1, 't', 's', ?, ?, 20, ?)
		`, cid, sid, fromID, toID, formatFixedUTC(base)); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			st.Close()
			b.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		st.Close()
		b.Fatal(err)
	}
	parent := CompactionBlock{
		ID:            "cb_parent_ml",
		BotID:         "alpha",
		Tier:          2,
		ChildBlockIDs: childIDs,
		MsgCount:      sessions * 20,
	}
	return st, parent
}

func seedMessageStoreBench(b *testing.B, total int) *MessageStore {
	b.Helper()
	ms, err := NewMessageStore(filepath.Join(b.TempDir(), "messages"))
	if err != nil {
		b.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < total; i++ {
		msg := ChatMessage{
			ID:          fmt.Sprintf("msg_%05d", i),
			BotID:       "alpha",
			Role:        "user",
			From:        "human",
			To:          "bot:alpha",
			ClientMsgID: fmt.Sprintf("cmid-%05d", i),
			Text:        strings.Repeat("payload text for jsonl benchmark ", 4),
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Second)),
		}
		if i%50 == 0 {
			msg.Role = "bot_in"
			msg.From = "bot:beta"
			msg.To = "bot:alpha"
		}
		if _, err := ms.Append(msg); err != nil {
			b.Fatal(err)
		}
	}
	return ms
}

func BenchmarkStorageOpt20261228d_CompactionBlockMultiLeafCold(b *testing.B) {
	st, parent := seedMultiLeafCompactionDB(b)
	defer st.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, err := st.loadCompactionBlockMessagesCold(parent)
		if err != nil || len(msgs) != 120 {
			b.Fatalf("loadCompactionBlockMessagesCold: len=%d err=%v", len(msgs), err)
		}
	}
}

func BenchmarkStorageOpt20261228d_MessageStoreFindByClientMsgID(b *testing.B) {
	ms := seedMessageStoreBench(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, ok := ms.FindByClientMsgID("alpha", "cmid-00490")
		if !ok || id != "msg_00490" {
			b.Fatalf("FindByClientMsgID: id=%q ok=%v", id, ok)
		}
	}
}

func BenchmarkStorageOpt20261228d_MessageStoreListCollab(b *testing.B) {
	ms := seedMessageStoreBench(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, err := ms.ListCollab("alpha", "beta", 20)
		if err != nil || len(msgs) != 10 {
			b.Fatalf("ListCollab: len=%d err=%v", len(msgs), err)
		}
	}
}

func BenchmarkStorageOpt20261228d_MessageStoreListTail(b *testing.B) {
	ms := seedMessageStoreBench(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msgs, err := ms.List("alpha", 20)
		if err != nil || len(msgs) != 20 {
			b.Fatalf("List: len=%d err=%v", len(msgs), err)
		}
	}
}

func TestStorageOpt20261228d_CompactionBlockMultiLeafCold(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t1 := formatFixedUTC(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC))
	t2 := formatFixedUTC(time.Date(2026, 12, 10, 10, 0, 1, 0, time.UTC))
	t3 := formatFixedUTC(time.Date(2026, 12, 10, 10, 0, 2, 0, time.UTC))
	t4 := formatFixedUTC(time.Date(2026, 12, 10, 10, 0, 3, 0, time.UTC))
	insert := func(uid, sid, role, text, ts string) {
		t.Helper()
		if _, err := st.DB().Exec(`
			INSERT INTO messages(msg_uid, bot_id, session_id, role, text, created_at)
			VALUES (?, 'alpha', ?, ?, ?, ?)
		`, uid, sid, role, text, ts); err != nil {
			t.Fatal(err)
		}
	}
	insert("s1_m1", "s1", "user", "a", t1)
	insert("s1_m2", "s1", "assistant", "b", t3)
	insert("s1_m3", "s1", "internal", "skip", t2)
	insert("s2_m1", "s2", "user", "c", t2)
	insert("s2_m2", "s2", "assistant", "d", t4)
	// Anchor belonging to wrong session must be ignored.
	insert("other_m", "s_other", "user", "wrong", t1)

	for _, c := range []struct {
		id, sid, from, to string
	}{
		{"leaf1", "s1", "s1_m1", "s1_m2"},
		{"leaf2", "s2", "s2_m1", "s2_m2"},
		{"leaf3", "s1", "other_m", "s1_m1"},
	} {
		if _, err := st.DB().Exec(`
			INSERT INTO compaction_blocks(id, bot_id, session_id, tier, topic, summary, from_msg_id, to_msg_id, msg_count, created_at)
			VALUES (?, 'alpha', ?, 1, 't', 's', ?, ?, 2, ?)
		`, c.id, c.sid, c.from, c.to, t1); err != nil {
			t.Fatal(err)
		}
	}

	msgs, err := st.loadCompactionBlockMessagesCold(CompactionBlock{
		ID:            "parent",
		BotID:         "alpha",
		Tier:          2,
		ChildBlockIDs: []string{"leaf1", "leaf2", "leaf3"},
		MsgCount:      4,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"s1_m1", "s2_m1", "s1_m2", "s2_m2"}
	if len(msgs) != len(want) {
		t.Fatalf("got %d messages (%+v), want %v", len(msgs), msgs, want)
	}
	for i, id := range want {
		if msgs[i].ID != id {
			t.Fatalf("msgs[%d].ID = %q, want %q", i, msgs[i].ID, id)
		}
	}
}

func TestStorageOpt20261228d_MessageStorePrefilterAndTail(t *testing.T) {
	ms, err := NewMessageStore(filepath.Join(t.TempDir(), "messages"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		msg := ChatMessage{
			ID:          fmt.Sprintf("m_%d", i),
			BotID:       "alpha",
			Role:        "user",
			From:        "human",
			To:          "bot:alpha",
			ClientMsgID: fmt.Sprintf("cid-%d", i),
			Text:        fmt.Sprintf("text %d", i),
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Second)),
		}
		if i == 2 {
			msg.Role = "internal"
		}
		if i == 3 || i == 7 {
			msg.Role = "bot_in"
			msg.From = "bot:beta"
		}
		if i == 8 {
			msg.ClientMsgID = `cid-<special>&"quote"`
		}
		if _, err := ms.Append(msg); err != nil {
			t.Fatal(err)
		}
	}

	if id, ok := ms.FindByClientMsgID("alpha", "cid-6"); !ok || id != "m_6" {
		t.Fatalf("FindByClientMsgID normal: got (%q, %v)", id, ok)
	}
	if id, ok := ms.FindByClientMsgID("alpha", `cid-<special>&"quote"`); !ok || id != "m_8" {
		t.Fatalf("FindByClientMsgID special chars: got (%q, %v)", id, ok)
	}
	if _, ok := ms.FindByClientMsgID("alpha", "missing"); ok {
		t.Fatalf("expected missing client msg id")
	}

	collab, err := ms.ListCollab("alpha", "beta", 1)
	if err != nil || len(collab) != 1 || collab[0].ID != "m_7" {
		t.Fatalf("ListCollab: got (%+v, %v)", collab, err)
	}

	tail, err := ms.List("alpha", 3)
	if err != nil || len(tail) != 3 || tail[0].ID != "m_7" || tail[1].ID != "m_8" || tail[2].ID != "m_9" {
		t.Fatalf("List tail: got (%+v, %v)", tail, err)
	}

	all, err := ms.List("alpha", 0)
	if err != nil || len(all) != 9 {
		t.Fatalf("List all (excluding internal): got len=%d err=%v", len(all), err)
	}
}
