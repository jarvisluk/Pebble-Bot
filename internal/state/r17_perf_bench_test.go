package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openR17BenchStore(tb testing.TB) *Store {
	tb.Helper()
	dbPath := filepath.Join(tb.TempDir(), "r17_bench.db")
	st, err := NewStore(dbPath)
	if err != nil {
		tb.Fatalf("NewStore failed: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	return st
}

func TestR17PreparedStatementsCorrectness(t *testing.T) {
	t.Parallel()
	st := openR17BenchStore(t)

	// Attachments prepared CRUD + counts
	rec := AttachmentRecord{
		ID:         "att_r17_1",
		BotID:      "bot-1",
		SessionID:  "sess-1",
		BlobHash:   "blob_hash_1",
		SHA256:     "aabbccdd11223344",
		Filename:   "report.pdf",
		Kind:       "file",
		MimeType:   "application/pdf",
		Size:       1024,
		Status:     AttachmentStatusCommitted,
		OriginHost: "mac-mini",
		Meta:       AttachmentMetadata{MediaFileID: "media_r17_1"},
	}
	if err := st.UpsertAttachment(rec); err != nil {
		t.Fatalf("UpsertAttachment failed: %v", err)
	}
	gotBySHA, ok, err := st.GetAttachmentBySHA256(rec.SHA256)
	if err != nil || !ok || gotBySHA.ID != rec.ID {
		t.Fatalf("GetAttachmentBySHA256: got (%+v, %v, %v)", gotBySHA, ok, err)
	}
	list, err := st.ListBotAttachments("bot-1", "sess-1", 10)
	if err != nil || len(list) != 1 || list[0].ID != rec.ID {
		t.Fatalf("ListBotAttachments(session): got (%d, %v)", len(list), err)
	}
	listAll, err := st.ListBotAttachments("bot-1", "", 10)
	if err != nil || len(listAll) != 1 {
		t.Fatalf("ListBotAttachments(all): got (%d, %v)", len(listAll), err)
	}
	if err := st.UpdateAttachmentBlobHash(rec.ID, "blob_hash_2", "peer-2"); err != nil {
		t.Fatalf("UpdateAttachmentBlobHash failed: %v", err)
	}
	cntMedia, err := st.CountStorageMediaRefs("media_r17_1")
	if err != nil || cntMedia != 1 {
		t.Fatalf("CountStorageMediaRefs: got (%d, %v)", cntMedia, err)
	}
	cntBlob, err := st.CountBlobHashRefs("blob_hash_2")
	if err != nil || cntBlob != 1 {
		t.Fatalf("CountBlobHashRefs: got (%d, %v)", cntBlob, err)
	}
	if err := st.DeleteAttachment(rec.ID); err != nil {
		t.Fatalf("DeleteAttachment failed: %v", err)
	}

	// Scoped tokens prepared CRUD
	tok := BotScopedTokenRecord{BotID: "bot-1", Token: "tok_secret_r17"}
	if err := st.UpsertBotScopedToken(tok); err != nil {
		t.Fatalf("UpsertBotScopedToken failed: %v", err)
	}
	gotTok, ok, err := st.GetBotScopedToken("bot-1")
	if err != nil || !ok || gotTok.Token != tok.Token {
		t.Fatalf("GetBotScopedToken: got (%+v, %v, %v)", gotTok, ok, err)
	}
	if err := st.DeleteBotScopedToken("bot-1"); err != nil {
		t.Fatalf("DeleteBotScopedToken failed: %v", err)
	}

	// RecentContextMessages prepared queries
	for i := 0; i < 5; i++ {
		if _, err := st.AppendMessage(ChatMessage{
			BotID:     "bot-1",
			Role:      "user",
			Text:      fmt.Sprintf("hello %d", i),
			CreatedAt: formatFixedUTC(time.Now().UTC().Add(time.Duration(i) * time.Second)),
		}); err != nil {
			t.Fatalf("AppendMessage failed: %v", err)
		}
	}
	recent, err := st.RecentContextMessages("bot-1", 3)
	if err != nil || len(recent) != 3 {
		t.Fatalf("RecentContextMessages: got (%d, %v)", len(recent), err)
	}

	// Push device empty activity tokens fast path + prepared list
	if err := st.UpsertPushDevice(PushDevice{DeviceID: "dev-r17", Platform: "ios", Enabled: true}); err != nil {
		t.Fatalf("UpsertPushDevice failed: %v", err)
	}
	devs, err := st.ListPushDevices()
	if err != nil || len(devs) != 1 || devs[0].DeviceID != "dev-r17" {
		t.Fatalf("ListPushDevices: got (%d, %v)", len(devs), err)
	}
}

func BenchmarkR17UpsertAttachment_Before(b *testing.B) {
	st := openR17BenchStore(b)
	saved := st.stmtUpsertAttachment
	st.stmtUpsertAttachment = nil
	defer func() { st.stmtUpsertAttachment = saved }()
	rec := AttachmentRecord{
		ID: "att_bench", BotID: "bot-1", SessionID: "sess-1",
		SHA256: "deadbeef", Filename: "f.txt", Kind: "file",
		MimeType: "text/plain", Size: 64, Status: AttachmentStatusCommitted,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertAttachment(rec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR17UpsertAttachment_After(b *testing.B) {
	st := openR17BenchStore(b)
	rec := AttachmentRecord{
		ID: "att_bench", BotID: "bot-1", SessionID: "sess-1",
		SHA256: "deadbeef", Filename: "f.txt", Kind: "file",
		MimeType: "text/plain", Size: 64, Status: AttachmentStatusCommitted,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertAttachment(rec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR17GetAttachmentBySHA256_Before(b *testing.B) {
	st := openR17BenchStore(b)
	_ = st.UpsertAttachment(AttachmentRecord{
		ID: "att_sha", BotID: "bot-1", SHA256: "0123456789abcdef",
		Filename: "a.bin", Status: AttachmentStatusCommitted,
	})
	saved := st.stmtGetAttachmentBySHA256
	st.stmtGetAttachmentBySHA256 = nil
	defer func() { st.stmtGetAttachmentBySHA256 = saved }()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := st.GetAttachmentBySHA256("0123456789abcdef"); err != nil || !ok {
			b.Fatalf("unexpected: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR17GetAttachmentBySHA256_After(b *testing.B) {
	st := openR17BenchStore(b)
	_ = st.UpsertAttachment(AttachmentRecord{
		ID: "att_sha", BotID: "bot-1", SHA256: "0123456789abcdef",
		Filename: "a.bin", Status: AttachmentStatusCommitted,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := st.GetAttachmentBySHA256("0123456789abcdef"); err != nil || !ok {
			b.Fatalf("unexpected: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR17RecentContextMessages_Before(b *testing.B) {
	st := openR17BenchStore(b)
	for i := 0; i < 30; i++ {
		_, _ = st.AppendMessage(ChatMessage{
			BotID:     "bot-ctx",
			Role:      "user",
			Text:      fmt.Sprintf("context line %d", i),
			CreatedAt: formatFixedUTC(time.Now().UTC().Add(time.Duration(i) * time.Second)),
		})
	}
	saved := st.stmtRecentContextMessages
	st.stmtRecentContextMessages = nil
	defer func() { st.stmtRecentContextMessages = saved }()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if msgs, err := st.RecentContextMessages("bot-ctx", 12); err != nil || len(msgs) != 12 {
			b.Fatalf("unexpected: len=%d err=%v", len(msgs), err)
		}
	}
}

func BenchmarkR17RecentContextMessages_After(b *testing.B) {
	st := openR17BenchStore(b)
	for i := 0; i < 30; i++ {
		_, _ = st.AppendMessage(ChatMessage{
			BotID:     "bot-ctx",
			Role:      "user",
			Text:      fmt.Sprintf("context line %d", i),
			CreatedAt: formatFixedUTC(time.Now().UTC().Add(time.Duration(i) * time.Second)),
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if msgs, err := st.RecentContextMessages("bot-ctx", 12); err != nil || len(msgs) != 12 {
			b.Fatalf("unexpected: len=%d err=%v", len(msgs), err)
		}
	}
}
