package diaglog

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreAppendQuerySanitizeAndPersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "debug-logs.jsonl")
	st := NewStore(logPath, 5)
	st.Append(Entry{Level: "info", Source: "ios", SourceID: "iphone-1", SourceName: "iPhone Air", Category: "desktop", Message: "ws opened with Bearer supersecret1234567890", Fields: map[string]string{"target": "node:luks-macbook-pro", "authorization": "Bearer abcdef123456", "api_token": "tok-secret"}})
	st.Append(Entry{Level: "warn", Source: "hub", SourceID: "predator", SourceName: "predator", Category: "desktop", Message: "rendezvous timed out", Fields: map[string]string{"nodeId": "luks-macbook-pro"}})
	st.Append(Entry{Level: "error", Source: "node", SourceID: "luks-macbook-pro", SourceName: "Luks-MacBook-Pro", Category: "desktop", Message: "video tunnel dial failed"})
	res := st.Query(QueryFilter{Limit: 10})
	tbLazyF(t, len(res.Entries) != 3, "got %d entries, want 3", func() []any { return []any{len(res.Entries)} })
	tbLazyF(t, strings.Contains(res.Entries[0].Message, "supersecret1234567890"), "bearer token leaked in message: %q", func() []any { return []any{res.Entries[0].Message} })
	tbFailIf(t, res.Entries[0].Fields["authorization"] != "[redacted]" || res.Entries[0].Fields["api_token"] != "[redacted]", "sensitive fields were not redacted: %+v", res.Entries[0].Fields)
	tbLazyF(t, len(res.Sources) != 3, "got %d sources, want 3", func() []any { return []any{len(res.Sources)} })
	if warnOnly := st.Query(QueryFilter{Level: "warn"}); len(warnOnly.Entries) != 2 {
		t.Fatalf("warn+ filter got %d entries, want 2", len(warnOnly.Entries))
	}
	if bySource := st.Query(QueryFilter{Source: "ios"}); len(bySource.Entries) != 1 || bySource.Entries[0].SourceID != "iphone-1" {
		t.Fatalf("source filter unexpected: %+v", bySource.Entries)
	}
	if byQuery := st.Query(QueryFilter{Query: "rendezvous"}); len(byQuery.Entries) != 1 || byQuery.Entries[0].Source != "hub" {
		t.Fatalf("query filter unexpected: %+v", byQuery.Entries)
	}
	reloaded := NewStore(logPath, 5)
	if res2 := reloaded.Query(QueryFilter{Limit: 10}); len(res2.Entries) != 3 || res2.LatestSeq != 3 {
		t.Fatalf("reload mismatch: len=%d latestSeq=%d", len(res2.Entries), res2.LatestSeq)
	}
	for i := 0; i < 6; i++ {
		reloaded.Append(Entry{Level: "info", Source: "hub", Category: "test", Message: "ring overflow entry"})
	}
	if res3 := reloaded.Query(QueryFilter{Limit: 20}); len(res3.Entries) != 5 {
		t.Fatalf("ring buffer cap violated: got %d, want 5", len(res3.Entries))
	}
	reloaded.Clear()
	if got := reloaded.Query(QueryFilter{}); len(got.Entries) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(got.Entries))
	}
}

func TestStoreQuerySinceTS(t *testing.T) {
	t.Parallel()
	st := NewStore("", 20)
	st.Append(Entry{TS: 1000, Level: "info", Source: "hub", Category: "test", Message: "m1"})
	st.Append(Entry{TS: 2000, Level: "info", Source: "hub", Category: "test", Message: "m2"})
	st.Append(Entry{TS: 3000, Level: "info", Source: "hub", Category: "test", Message: "m3"})
	// Out-of-order timestamp from a remote client with clock skew.
	st.Append(Entry{TS: 2500, Level: "info", Source: "ios", Category: "test", Message: "m4"})

	got := st.Query(QueryFilter{SinceTS: 2000, Limit: 10})
	if len(got.Entries) != 3 {
		t.Fatalf("SinceTS=2000 got %d entries, want 3: %+v", len(got.Entries), got.Entries)
	}
	if got.Entries[0].Message != "m2" || got.Entries[1].Message != "m3" || got.Entries[2].Message != "m4" {
		t.Fatalf("SinceTS=2000 unexpected entries: %+v", got.Entries)
	}

	got2 := st.Query(QueryFilter{SinceTS: 2500, Limit: 10})
	if len(got2.Entries) != 2 {
		t.Fatalf("SinceTS=2500 got %d entries, want 2: %+v", len(got2.Entries), got2.Entries)
	}
	if got2.Entries[0].Message != "m3" || got2.Entries[1].Message != "m4" {
		t.Fatalf("SinceTS=2500 unexpected entries: %+v", got2.Entries)
	}

	gotEmpty := st.Query(QueryFilter{SinceTS: 4000, Limit: 10})
	if len(gotEmpty.Entries) != 0 {
		t.Fatalf("SinceTS=4000 got %d entries, want 0", len(gotEmpty.Entries))
	}
}

func TestStoreTokenMetricsNotRedactedAndSecretsStillRedacted(t *testing.T) {
	t.Parallel()
	st := NewStore("", 20)

	metricFields := map[string]string{
		"inputTokens":               "1200",
		"outputTokens":              "340",
		"cacheReadTokens":           "800",
		"cacheWriteTokens":          "200",
		"cacheWrite1hTokens":        "150",
		"contextTokens":             "4096",
		"firstStepInputTokens":      "1100",
		"firstStepCacheReadTokens":  "750",
		"firstStepCacheWriteTokens": "180",
		"estSeedTokens":             "600",
		"prompt_tokens":             "900",
		"completion_tokens":         "250",
	}
	st.Append(Entry{Level: "info", Source: "hub", Category: "turn_perf", Message: "turn metrics", Fields: metricFields})

	secretFields := map[string]string{
		"token":         "tok-1",
		"api_token":     "tok-2",
		"auth_token":    "tok-3",
		"access_token":  "tok-4",
		"refresh_token": "tok-5",
		"bearer":        "tok-6",
		"secret":        "sec-1",
		"password":      "pw-1",
		"passwd":        "pw-2",
		"authorization": "Bearer xyz123456789",
		"cookie":        "sid=abc",
		"apikey":        "ak-1",
		"api_key":       "ak-2",
		"private":       "priv-1",
		"session_token": "sess-1",
		"csrf_token":    "csrf-1",
		"auth_tokens":   "tok-list-1",
		"access_tokens": "tok-list-2",
		"api_tokens":    "tok-list-3",
	}
	st.Append(Entry{Level: "info", Source: "hub", Category: "auth", Message: "secret fields", Fields: secretFields})

	res := st.Query(QueryFilter{Limit: 10})
	if len(res.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(res.Entries))
	}

	gotMetrics := res.Entries[0].Fields
	for k, want := range metricFields {
		if got := gotMetrics[k]; got != want {
			t.Errorf("metric field %q = %q, want %q", k, got, want)
		}
	}

	gotSecrets := res.Entries[1].Fields
	for k := range secretFields {
		if got := gotSecrets[k]; got != "[redacted]" {
			t.Errorf("secret field %q = %q, want [redacted]", k, got)
		}
	}
}

func TestStoreMaxFieldsPerEntry32(t *testing.T) {
	t.Parallel()
	st := NewStore("", 20)

	fields32 := make(map[string]string, 32)
	for i := 0; i < 30; i++ {
		fields32[fmt.Sprintf("f%02d", i)] = fmt.Sprintf("v%02d", i)
	}
	fields32["totalMs"] = "1234"
	fields32["ttftMs"] = "210"
	st.Append(Entry{Level: "info", Source: "hub", Category: "turn_perf", Message: "exact 32 fields", Fields: fields32})

	fields40 := make(map[string]string, 40)
	for i := 0; i < 40; i++ {
		fields40[fmt.Sprintf("k%02d", i)] = fmt.Sprintf("v%02d", i)
	}
	st.Append(Entry{Level: "info", Source: "hub", Category: "turn_perf", Message: "overflow 40 fields", Fields: fields40})

	res := st.Query(QueryFilter{Limit: 10})
	if len(res.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(res.Entries))
	}
	if len(res.Entries[0].Fields) != 32 {
		t.Fatalf("32-field entry got %d fields, want 32", len(res.Entries[0].Fields))
	}
	if res.Entries[0].Fields["totalMs"] != "1234" || res.Entries[0].Fields["ttftMs"] != "210" {
		t.Fatalf("late keys dropped in 32-field entry: totalMs=%q ttftMs=%q", res.Entries[0].Fields["totalMs"], res.Entries[0].Fields["ttftMs"])
	}
	if len(res.Entries[1].Fields) != 32 {
		t.Fatalf("40-field entry got %d fields, want truncated to 32", len(res.Entries[1].Fields))
	}
}
