package diaglog

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreAppendQuerySanitizeAndPersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "debug-logs.jsonl")
	st := NewStore(logPath, 5)

	st.Append(Entry{
		Level:      "info",
		Source:     "ios",
		SourceID:   "iphone-1",
		SourceName: "iPhone Air",
		Category:   "desktop",
		Message:    "ws opened with Bearer supersecret1234567890",
		Fields: map[string]string{
			"target":        "node:luks-macbook-pro",
			"authorization": "Bearer abcdef123456",
			"api_token":     "tok-secret",
		},
	})
	st.Append(Entry{
		Level:      "warn",
		Source:     "hub",
		SourceID:   "predator",
		SourceName: "predator",
		Category:   "desktop",
		Message:    "rendezvous timed out",
		Fields: map[string]string{
			"nodeId": "luks-macbook-pro",
		},
	})
	st.Append(Entry{
		Level:      "error",
		Source:     "node",
		SourceID:   "luks-macbook-pro",
		SourceName: "Luks-MacBook-Pro",
		Category:   "desktop",
		Message:    "video tunnel dial failed",
	})

	res := st.Query(QueryFilter{Limit: 10})
	if len(res.Entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(res.Entries))
	}
	if strings.Contains(res.Entries[0].Message, "supersecret1234567890") {
		t.Fatalf("bearer token leaked in message: %q", res.Entries[0].Message)
	}
	if res.Entries[0].Fields["authorization"] != "[redacted]" || res.Entries[0].Fields["api_token"] != "[redacted]" {
		t.Fatalf("sensitive fields were not redacted: %+v", res.Entries[0].Fields)
	}
	if len(res.Sources) != 3 {
		t.Fatalf("got %d sources, want 3", len(res.Sources))
	}

	warnOnly := st.Query(QueryFilter{Level: "warn"})
	if len(warnOnly.Entries) != 2 {
		t.Fatalf("warn+ filter got %d entries, want 2", len(warnOnly.Entries))
	}

	bySource := st.Query(QueryFilter{Source: "ios"})
	if len(bySource.Entries) != 1 || bySource.Entries[0].SourceID != "iphone-1" {
		t.Fatalf("source filter unexpected: %+v", bySource.Entries)
	}

	byQuery := st.Query(QueryFilter{Query: "rendezvous"})
	if len(byQuery.Entries) != 1 || byQuery.Entries[0].Source != "hub" {
		t.Fatalf("query filter unexpected: %+v", byQuery.Entries)
	}

	reloaded := NewStore(logPath, 5)
	res2 := reloaded.Query(QueryFilter{Limit: 10})
	if len(res2.Entries) != 3 || res2.LatestSeq != 3 {
		t.Fatalf("reload mismatch: len=%d latestSeq=%d", len(res2.Entries), res2.LatestSeq)
	}

	for i := 0; i < 6; i++ {
		reloaded.Append(Entry{
			Level:    "info",
			Source:   "hub",
			Category: "test",
			Message:  "ring overflow entry",
		})
	}
	res3 := reloaded.Query(QueryFilter{Limit: 20})
	if len(res3.Entries) != 5 {
		t.Fatalf("ring buffer cap violated: got %d, want 5", len(res3.Entries))
	}

	reloaded.Clear()
	if got := reloaded.Query(QueryFilter{}); len(got.Entries) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(got.Entries))
	}
}
