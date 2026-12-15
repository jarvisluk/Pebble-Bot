package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAttachmentStoreLifecycleAndDedup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := NewStore(filepath.Join(dir, "hub.db"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer s.Close()
	now := time.Now().UTC()
	rec1 := AttachmentRecord{ID: "med_100_aaaa1111.png", BotID: "alpha", SHA256: "abcd1234", BlobHash: "blake2b_0001", Filename: "shot.png", Kind: "image", MimeType: "image/png", Size: 2048, Status: AttachmentStatusStaged, Meta: AttachmentMetadata{Width: 1920, Height: 1080, Summary: "1920x1080"}, CreatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339Nano), ExpiresAt: now.Add(-1 * time.Hour).Format(time.RFC3339Nano)}
	tbMustf(t, s.UpsertAttachment(rec1), "UpsertAttachment rec1: %v")
	got, ok, err := s.GetAttachment(rec1.ID)
	tbFailIf(t, err != nil || !ok, "GetAttachment: ok=%v err=%v", ok, err)
	tbFailIf(t, got.Meta.Width != 1920 || got.Meta.Height != 1080 || got.SHA256 != "abcd1234", "unexpected record: %+v", got)
	byHash, ok, err := s.GetAttachmentBySHA256("ABCD1234")
	tbLazyF(t, err != nil || !ok || byHash.ID != rec1.ID, "GetAttachmentBySHA256: ok=%v id=%q err=%v", func() []any { return []any{ok, byHash.ID, err} })
	expired, err := s.ListExpiredStagedAttachments(now, 10)
	tbFailIf(t, err != nil || len(expired) != 1 || expired[0].ID != rec1.ID, "ListExpiredStagedAttachments: len=%d err=%v", len(expired), err)
	tbMustf(t, s.CommitAttachments([]string{rec1.ID}, "sess_1", "msg_1"), "CommitAttachments: %v")
	expiredAfter, err := s.ListExpiredStagedAttachments(now, 10)
	tbFailIf(t, err != nil || len(expiredAfter) != 0, "expected 0 expired after commit, got %d err=%v", len(expiredAfter), err)
	list, err := s.ListBotAttachments("alpha", "sess_1", 10)
	tbFailIf(t, err != nil || len(list) != 1 || list[0].Status != AttachmentStatusCommitted, "ListBotAttachments: list=%+v err=%v", list, err)
	rec2 := AttachmentRecord{ID: "med_200_bbbb2222.png", BotID: "alpha", SHA256: "abcd1234", BlobHash: "blake2b_0001", Filename: "shot-copy.png", Kind: "image", MimeType: "image/png", Size: 2048, Status: AttachmentStatusStaged, Meta: AttachmentMetadata{MediaFileID: rec1.ID}, CreatedAt: now.Format(time.RFC3339Nano)}
	tbMustf(t, s.UpsertAttachment(rec2), "UpsertAttachment rec2: %v")
	refs, err := s.CountStorageMediaRefs(rec1.ID)
	tbFailIf(t, err != nil || refs != 2, "CountStorageMediaRefs = %d, err=%v, want 2", refs, err)
	tbMustf(t, s.DeleteAttachment(rec2.ID), "DeleteAttachment: %v")
	refsAfter, err := s.CountStorageMediaRefs(rec1.ID)
	tbFailIf(t, err != nil || refsAfter != 1, "CountStorageMediaRefs after delete = %d, err=%v, want 1", refsAfter, err)
}
