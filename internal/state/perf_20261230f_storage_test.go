package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPerf20261230f_ImportMessagesClientMsgIDPrefetch(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

	// Seed existing rows in bot_a and bot_b.
	existing := []SyncMessageRow{
		{
			MsgUID:      "uid_a_1",
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        1,
			Role:        "user",
			Text:        "hello a1",
			ClientMsgID: "cid_shared_1",
			OriginHost:  "host-a",
			CreatedAt:   formatFixedUTC(base),
		},
		{
			MsgUID:      "uid_b_1",
			SessionID:   "sess_b",
			BotID:       "bot_b",
			Turn:        1,
			Role:        "user",
			Text:        "hello b1",
			ClientMsgID: "cid_shared_1",
			OriginHost:  "host-b",
			CreatedAt:   formatFixedUTC(base.Add(time.Second)),
		},
	}
	if _, err := st.ImportMessagesDetailed(existing); err != nil {
		t.Fatalf("seed import: %v", err)
	}

	// Import a batch with:
	// 1. Cross-node duplicate for (bot_a, cid_shared_1) with distinct msg_uid -> merges onto uid_a_1.
	// 2. Intra-batch duplicate for (bot_a, cid_new_batch) with distinct msg_uid -> merges onto first row.
	// 3. Same client_msg_id on bot_b -> must NOT collide with bot_a.
	readAt := formatFixedUTC(base.Add(5 * time.Second))
	batch := []SyncMessageRow{
		{
			MsgUID:      "uid_a_1_dup",
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        1,
			Role:        "user",
			Text:        "hello a1 dup",
			ClientMsgID: "cid_shared_1",
			OriginHost:  "host-b",
			Steered:     true,
			BotReadAt:   readAt,
			ReplyToJSON: `{"messageId":"m0"}`,
			CreatedAt:   formatFixedUTC(base.Add(2 * time.Second)),
		},
		{
			MsgUID:      "uid_a_new_1",
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        2,
			Role:        "user",
			Text:        "new batch first",
			ClientMsgID: "cid_new_batch",
			OriginHost:  "host-a",
			CreatedAt:   formatFixedUTC(base.Add(3 * time.Second)),
		},
		{
			MsgUID:      "uid_a_new_1_dup",
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        2,
			Role:        "user",
			Text:        "new batch dup",
			ClientMsgID: "cid_new_batch",
			OriginHost:  "host-b",
			Steered:     true,
			BotReadAt:   readAt,
			CreatedAt:   formatFixedUTC(base.Add(4 * time.Second)),
		},
		{
			MsgUID:      "uid_b_new_1",
			SessionID:   "sess_b",
			BotID:       "bot_b",
			Turn:        2,
			Role:        "user",
			Text:        "bot b same cid",
			ClientMsgID: "cid_new_batch",
			OriginHost:  "host-b",
			CreatedAt:   formatFixedUTC(base.Add(5 * time.Second)),
		},
	}

	res, err := st.ImportMessagesDetailed(batch)
	if err != nil {
		t.Fatalf("batch import: %v", err)
	}
	if len(res.Inserted) != 2 {
		t.Fatalf("expected 2 inserted rows, got %d (%+v)", len(res.Inserted), res.Inserted)
	}
	if len(res.Updated) != 2 {
		t.Fatalf("expected 2 updated rows (uid_a_1 and uid_a_new_1), got %d (%+v)", len(res.Updated), res.Updated)
	}

	mA1, ok, err := st.GetMessageByUID("uid_a_1")
	if err != nil || !ok {
		t.Fatalf("GetMessageByUID uid_a_1: ok=%v err=%v", ok, err)
	}
	if !mA1.Steered || mA1.BotReadAt != readAt || mA1.ReplyTo == nil || mA1.ReplyTo.MessageID != "m0" {
		t.Fatalf("expected monotonic merge on uid_a_1, got %+v", mA1)
	}

	mB1, ok, err := st.GetMessageByUID("uid_b_1")
	if err != nil || !ok {
		t.Fatalf("GetMessageByUID uid_b_1: ok=%v err=%v", ok, err)
	}
	if mB1.Steered || mB1.BotReadAt != "" {
		t.Fatalf("bot_b row must not be affected by bot_a merge: %+v", mB1)
	}

	mANew, ok, err := st.GetMessageByUID("uid_a_new_1")
	if err != nil || !ok {
		t.Fatalf("GetMessageByUID uid_a_new_1: ok=%v err=%v", ok, err)
	}
	if !mANew.Steered || mANew.BotReadAt != readAt {
		t.Fatalf("expected intra-batch merge on uid_a_new_1, got %+v", mANew)
	}

	// Verify >500 client_msg_ids chunk properly across the prefetch limit.
	const bigN = 560
	bigBatch := make([]SyncMessageRow, bigN)
	for i := 0; i < bigN; i++ {
		bigBatch[i] = SyncMessageRow{
			MsgUID:      fmt.Sprintf("uid_big_%04d", i),
			SessionID:   "sess_big",
			BotID:       "bot_big",
			Turn:        i + 1,
			Role:        "user",
			Text:        "big",
			ClientMsgID: fmt.Sprintf("cid_big_%04d", i),
			OriginHost:  "host-a",
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Millisecond)),
		}
	}
	if _, err := st.ImportMessagesDetailed(bigBatch); err != nil {
		t.Fatalf("bigBatch insert: %v", err)
	}
	dupBatch := make([]SyncMessageRow, 2)
	dupBatch[0] = SyncMessageRow{
		MsgUID:      "uid_big_0005_dup",
		SessionID:   "sess_big",
		BotID:       "bot_big",
		Turn:        6,
		Role:        "user",
		Text:        "dup 5",
		ClientMsgID: "cid_big_0005",
		OriginHost:  "host-b",
		Steered:     true,
		CreatedAt:   formatFixedUTC(base.Add(time.Minute)),
	}
	dupBatch[1] = SyncMessageRow{
		MsgUID:      "uid_big_0555_dup",
		SessionID:   "sess_big",
		BotID:       "bot_big",
		Turn:        556,
		Role:        "user",
		Text:        "dup 555",
		ClientMsgID: "cid_big_0555",
		OriginHost:  "host-b",
		Steered:     true,
		CreatedAt:   formatFixedUTC(base.Add(time.Minute)),
	}
	// Also test a 560-row batch of all duplicates hitting both chunks.
	allDup := make([]SyncMessageRow, bigN)
	for i := 0; i < bigN; i++ {
		allDup[i] = SyncMessageRow{
			MsgUID:      fmt.Sprintf("uid_big_dup_%04d", i),
			SessionID:   "sess_big",
			BotID:       "bot_big",
			Turn:        i + 1,
			Role:        "user",
			Text:        "dup",
			ClientMsgID: fmt.Sprintf("cid_big_%04d", i),
			OriginHost:  "host-b",
			Steered:     true,
			CreatedAt:   formatFixedUTC(base.Add(time.Minute)),
		}
	}
	if _, err := st.ImportMessagesDetailed(dupBatch); err != nil {
		t.Fatalf("dupBatch: %v", err)
	}
	if _, err := st.ImportMessagesDetailed(allDup); err != nil {
		t.Fatalf("allDup: %v", err)
	}
	var count int
	if err := st.reader().QueryRow(`SELECT COUNT(*) FROM messages WHERE bot_id = 'bot_big'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != bigN {
		t.Fatalf("expected %d rows for bot_big after duplicate imports, got %d", bigN, count)
	}

	// Verify EXPLAIN QUERY PLAN uses the partial unique index for prefetch.
	rows, err := st.reader().Query(`EXPLAIN QUERY PLAN SELECT client_msg_id, msg_uid FROM messages WHERE bot_id = ? AND client_msg_id IN (?, ?) AND client_msg_id != ''`, "bot_big", "cid_big_0001", "cid_big_0002")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var planLines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		planLines = append(planLines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(planLines, " | ")
	if !strings.Contains(plan, "idx_messages_client_msg") {
		t.Fatalf("expected query plan to use idx_messages_client_msg index, got: %s", plan)
	}
}

func BenchmarkImportMessagesWithClientMsgID_20261230f(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	const batchSize = 100
	seed := make([]SyncMessageRow, batchSize)
	for i := 0; i < batchSize; i++ {
		seed[i] = SyncMessageRow{
			MsgUID:      fmt.Sprintf("uid_seed_%04d", i),
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        i + 1,
			Role:        "user",
			Text:        "seed message",
			ClientMsgID: fmt.Sprintf("cid_seed_%04d", i),
			OriginHost:  "host-a",
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Millisecond)),
		}
	}
	if _, err := st.ImportMessagesDetailed(seed); err != nil {
		b.Fatal(err)
	}

	dup := make([]SyncMessageRow, batchSize)
	for i := 0; i < batchSize; i++ {
		dup[i] = SyncMessageRow{
			MsgUID:      fmt.Sprintf("uid_dup_%04d", i),
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        i + 1,
			Role:        "user",
			Text:        "dup message",
			ClientMsgID: fmt.Sprintf("cid_seed_%04d", i),
			OriginHost:  "host-b",
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Millisecond)),
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.ImportMessagesDetailed(dup); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkImportMessagesMixedNewAndExisting_20261230f(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	const batchSize = 64
	rows := make([]SyncMessageRow, batchSize)
	for i := 0; i < batchSize; i++ {
		rows[i] = SyncMessageRow{
			MsgUID:      fmt.Sprintf("uid_mix_%04d", i),
			SessionID:   "sess_a",
			BotID:       "bot_a",
			Turn:        i + 1,
			Role:        "user",
			Text:        "mixed message",
			ClientMsgID: fmt.Sprintf("cid_mix_%04d", i),
			OriginHost:  "host-a",
			CreatedAt:   formatFixedUTC(base.Add(time.Duration(i) * time.Millisecond)),
		}
	}
	if _, err := st.ImportMessagesDetailed(rows); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.ImportMessagesDetailed(rows); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendMessageClientMsgIDDedup_20261230f(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_a", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	msg := ChatMessage{
		SessionID:   sess.SessionID,
		BotID:       "bot_a",
		Turn:        1,
		Role:        "user",
		Text:        "dedup hit message",
		ClientMsgID: "cid_dedup_1",
		CreatedAt:   formatFixedUTC(time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)),
	}
	if _, err := st.AppendMessage(msg); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendMessage(msg); err != nil {
			b.Fatal(err)
		}
	}
}
