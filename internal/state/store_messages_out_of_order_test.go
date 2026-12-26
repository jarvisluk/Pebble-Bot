package state

import (
	"path/filepath"
	"testing"
)

func TestAppendMessageOutOfOrderCreatedAtBumpsRewriteVersion(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "sessions.json")
	s, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer s.Close()

	// Normal monotonic appends must keep rewriteVer unchanged.
	if _, err := s.AppendMessage(ChatMessage{
		BotID:     "alpha",
		Role:      "user",
		From:      "user",
		Text:      "m1",
		CreatedAt: "2026-12-26T10:00:00.000000000Z",
	}); err != nil {
		t.Fatalf("append m1: %v", err)
	}
	_, ver1, rw1 := s.BotMessageVersions("alpha")

	if _, err := s.AppendMessage(ChatMessage{
		BotID:     "alpha",
		Role:      "assistant",
		From:      "bot:alpha",
		Text:      "m2",
		CreatedAt: "2026-12-26T10:01:00.000000000Z",
	}); err != nil {
		t.Fatalf("append m2: %v", err)
	}
	_, ver2, rw2 := s.BotMessageVersions("alpha")
	if ver2 <= ver1 {
		t.Fatalf("expected ver to advance on append: ver1=%d ver2=%d", ver1, ver2)
	}
	if rw2 != rw1 {
		t.Fatalf("expected rewriteVer unchanged on monotonic append: rw1=%d rw2=%d", rw1, rw2)
	}

	// Out-of-order insert (created_at earlier than latest) must bump rewriteVer.
	if _, err := s.AppendMessage(ChatMessage{
		BotID:     "alpha",
		Role:      "stage",
		From:      "stage",
		Text:      "backfilled",
		CreatedAt: "2026-12-26T10:00:30.000000000Z",
	}); err != nil {
		t.Fatalf("append backfilled: %v", err)
	}
	_, ver3, rw3 := s.BotMessageVersions("alpha")
	if ver3 <= ver2 {
		t.Fatalf("expected ver to advance on out-of-order insert: ver2=%d ver3=%d", ver2, ver3)
	}
	if rw3 <= rw2 {
		t.Fatalf("expected rewriteVer to bump on out-of-order insert: rw2=%d rw3=%d", rw2, rw3)
	}

	// Cold-start restart check: reopen store so in-memory max timestamp cache is empty,
	// then insert an out-of-order message and confirm rewriteVer still bumps.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s2, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reopen NewStore: %v", err)
	}
	defer s2.Close()

	_, _, rwColdBefore := s2.BotMessageVersions("alpha")
	if _, err := s2.AppendMessage(ChatMessage{
		BotID:     "alpha",
		Role:      "stage",
		From:      "stage",
		Text:      "cold backfilled",
		CreatedAt: "2026-12-26T10:00:15.000000000Z",
	}); err != nil {
		t.Fatalf("append cold backfilled: %v", err)
	}
	_, _, rwColdAfter := s2.BotMessageVersions("alpha")
	if rwColdAfter <= rwColdBefore {
		t.Fatalf("expected rewriteVer to bump after cold restart out-of-order insert: before=%d after=%d", rwColdBefore, rwColdAfter)
	}
}
