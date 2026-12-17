package diaglog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestStoreAppendQuerySanitizeAndPersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "debug-logs.jsonl")
	st := NewStore(logPath, 5)
	defer st.Close()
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
	st.Flush()
	reloaded := NewStore(logPath, 5)
	defer reloaded.Close()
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

func TestStoreRingBufferWraparoundAndOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ring.jsonl")
	st := NewStore(logPath, 5)
	defer st.Close()

	// Append 12 entries one by one, then 6 entries via AppendBatch => 18 total.
	for i := 1; i <= 12; i++ {
		st.Append(Entry{
			TS:         int64(i * 100),
			Level:      "info",
			Source:     "hub",
			SourceID:   "h1",
			SourceName: "Hub1",
			Category:   "ring",
			Message:    fmt.Sprintf("msg-%d", i),
		})
	}
	batch := make([]Entry, 0, 6)
	for i := 13; i <= 18; i++ {
		lvl := "info"
		if i == 17 {
			lvl = "error"
		}
		batch = append(batch, Entry{
			TS:         int64(i * 100),
			Level:      lvl,
			Source:     "hub",
			SourceID:   "h1",
			SourceName: "Hub1",
			Category:   "ring",
			Message:    fmt.Sprintf("msg-%d", i),
		})
	}
	st.AppendBatch(batch)

	res := st.Query(QueryFilter{Limit: 20})
	if res.Total != 5 || res.LatestSeq != 18 || len(res.Entries) != 5 {
		t.Fatalf("unexpected ring result: total=%d latestSeq=%d len=%d", res.Total, res.LatestSeq, len(res.Entries))
	}
	for i, wantSeq := range []uint64{14, 15, 16, 17, 18} {
		got := res.Entries[i]
		if got.Seq != wantSeq || got.Message != fmt.Sprintf("msg-%d", wantSeq) {
			t.Fatalf("entry[%d] = (seq=%d msg=%q), want (seq=%d msg=msg-%d)", i, got.Seq, got.Message, wantSeq, wantSeq)
		}
	}
	if len(res.Sources) != 1 || res.Sources[0].Count != 5 || res.Sources[0].ErrorCount != 1 || res.Sources[0].LastTS != 1800 {
		t.Fatalf("unexpected sources summary: %+v", res.Sources)
	}

	since := st.Query(QueryFilter{SinceSeq: 16, Limit: 10})
	if len(since.Entries) != 2 || since.Entries[0].Seq != 17 || since.Entries[1].Seq != 18 {
		t.Fatalf("SinceSeq=16 unexpected: %+v", since.Entries)
	}

	limited := st.Query(QueryFilter{Limit: 2})
	if len(limited.Entries) != 2 || limited.Entries[0].Seq != 17 || limited.Entries[1].Seq != 18 {
		t.Fatalf("Limit=2 unexpected: %+v", limited.Entries)
	}

	st.Flush()
	reloaded := NewStore(logPath, 5)
	defer reloaded.Close()
	resReload := reloaded.Query(QueryFilter{Limit: 20})
	if resReload.Total != 5 || resReload.LatestSeq != 18 || len(resReload.Entries) != 5 {
		t.Fatalf("reloaded ring mismatch: total=%d latestSeq=%d len=%d", resReload.Total, resReload.LatestSeq, len(resReload.Entries))
	}
	for i, wantSeq := range []uint64{14, 15, 16, 17, 18} {
		if resReload.Entries[i].Seq != wantSeq {
			t.Fatalf("reloaded entry[%d].Seq = %d, want %d", i, resReload.Entries[i].Seq, wantSeq)
		}
	}
}

func TestStoreRotationAndIdempotentClose(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "rotate.jsonl")
	st := newStoreWithMaxBytes(logPath, 100, 1024)

	for i := 1; i <= 50; i++ {
		st.Append(Entry{
			TS:       int64(i * 10),
			Level:    "info",
			Source:   "hub",
			Category: "rotate",
			Message:  fmt.Sprintf("rotation payload entry number %03d with padding data", i),
		})
	}
	st.Flush()

	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("active log file missing after rotation: %v", err)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("rotated backup log file missing: %v", err)
	}

	// Verify both files contain strictly valid JSONL entries.
	for _, p := range []string{logPath, logPath + ".1"} {
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %s: %v", p, err)
		}
		sc := bufio.NewScanner(f)
		lines := 0
		for sc.Scan() {
			var e Entry
			if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
				f.Close()
				t.Fatalf("corrupted JSONL line in %s: %v (%q)", p, err, sc.Text())
			}
			lines++
		}
		f.Close()
		if lines == 0 {
			t.Fatalf("expected non-empty JSONL file %s", p)
		}
	}

	// Close must be idempotent.
	for i := 0; i < 3; i++ {
		if err := st.Close(); err != nil {
			t.Fatalf("Close #%d returned error: %v", i+1, err)
		}
	}
}

func TestStoreClearCoordinatesWithDiskWriter(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "clear.jsonl")
	st := newStoreWithMaxBytes(logPath, 50, 512)
	defer st.Close()

	// Trigger rotation so both active and .1 exist.
	for i := 0; i < 30; i++ {
		st.Append(Entry{Level: "info", Source: "hub", Category: "test", Message: fmt.Sprintf("pre-clear-entry-%03d-padding-text", i)})
	}
	st.Flush()
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated .1 file before clear: %v", err)
	}

	// Queue more entries and immediately Clear without flushing first.
	for i := 0; i < 10; i++ {
		st.Append(Entry{Level: "info", Source: "hub", Category: "test", Message: fmt.Sprintf("unflushed-%d", i)})
	}
	st.Clear()

	if res := st.Query(QueryFilter{Limit: 50}); len(res.Entries) != 0 || res.Total != 0 {
		t.Fatalf("expected empty store after Clear, got len=%d total=%d", len(res.Entries), res.Total)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected active file removed after Clear, stat err=%v", err)
	}
	if _, err := os.Stat(logPath + ".1"); !os.IsNotExist(err) {
		t.Fatalf("expected .1 file removed after Clear, stat err=%v", err)
	}

	// Appending after Clear must reopen cleanly and persist only new entries.
	st.Append(Entry{Level: "warn", Source: "hub", Category: "test", Message: "post-clear-sentinel"})
	st.Flush()

	reloaded := NewStore(logPath, 50)
	defer reloaded.Close()
	res := reloaded.Query(QueryFilter{Limit: 50})
	if len(res.Entries) != 1 || res.Entries[0].Message != "post-clear-sentinel" {
		t.Fatalf("unexpected reloaded entries after Clear: %+v", res.Entries)
	}
}

func TestStoreQueueBoundedUnderFlood(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "flood.jsonl")
	const ringCap = 128
	st := NewStore(logPath, ringCap)

	const total = diskQueueCapacity + 2000
	for i := 1; i <= total; i++ {
		st.Append(Entry{
			Level:    "info",
			Source:   "hub",
			Category: "flood",
			Message:  fmt.Sprintf("flood-%d", i),
		})
	}

	// In-memory ring must retain the exact latest ringCap entries without loss.
	res := st.Query(QueryFilter{Limit: ringCap})
	if res.Total != ringCap || len(res.Entries) != ringCap {
		t.Fatalf("ring mismatch after flood: total=%d len=%d", res.Total, len(res.Entries))
	}
	if res.Entries[0].Seq != uint64(total-ringCap+1) || res.Entries[ringCap-1].Seq != uint64(total) {
		t.Fatalf("ring seq range unexpected: first=%d last=%d", res.Entries[0].Seq, res.Entries[ringCap-1].Seq)
	}

	st.Flush()
	if err := st.Close(); err != nil {
		t.Fatalf("Close after flood: %v", err)
	}
}

func TestStoreConcurrentAppendQueryClearFlushRotate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "concurrent.jsonl")
	st := newStoreWithMaxBytes(logPath, 200, 2048)

	var writersWG sync.WaitGroup
	var bgWG sync.WaitGroup
	stop := make(chan struct{})

	// 8 concurrent writers (Append + AppendBatch).
	for w := 0; w < 8; w++ {
		writersWG.Add(1)
		go func(id int) {
			defer writersWG.Done()
			for i := 0; i < 120; i++ {
				if i%10 == 0 {
					st.AppendBatch([]Entry{
						{Level: "info", Source: "hub", SourceID: fmt.Sprintf("w%d", id), Category: "stress", Message: fmt.Sprintf("batch-%d-%d-a", id, i)},
						{Level: "warn", Source: "node", SourceID: fmt.Sprintf("n%d", id), Category: "stress", Message: fmt.Sprintf("batch-%d-%d-b", id, i)},
					})
				} else {
					st.Append(Entry{
						Level:    "info",
						Source:   "hub",
						SourceID: fmt.Sprintf("w%d", id),
						Category: "stress",
						Message:  fmt.Sprintf("single-%d-%d payload", id, i),
						Fields:   map[string]string{"worker": fmt.Sprintf("%d", id), "iter": fmt.Sprintf("%d", i)},
					})
				}
			}
		}(w)
	}

	// 4 concurrent readers.
	for r := 0; r < 4; r++ {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = st.Query(QueryFilter{Limit: 50, Query: "payload"})
					_ = st.Query(QueryFilter{Level: "warn", Limit: 20})
					runtime.Gosched()
				}
			}
		}()
	}

	// 2 concurrent flushers.
	for fl := 0; fl < 2; fl++ {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
					st.Flush()
					runtime.Gosched()
				}
			}
		}()
	}

	// 1 concurrent clearer.
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		for i := 0; i < 5; i++ {
			st.Clear()
			runtime.Gosched()
		}
	}()

	writersWG.Wait()
	close(stop)
	bgWG.Wait()

	// Append a final sentinel after all concurrent activity stops, flush, close, and verify reload.
	sentinel := st.Append(Entry{Level: "error", Source: "hub", Category: "final", Message: "concurrent-final-sentinel"})
	st.Flush()
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reloaded := NewStore(logPath, 200)
	defer reloaded.Close()
	res := reloaded.Query(QueryFilter{Category: "final", Limit: 10})
	if len(res.Entries) == 0 || res.Entries[len(res.Entries)-1].Seq != sentinel.Seq {
		t.Fatalf("final sentinel missing after reload: got=%+v wantSeq=%d", res.Entries, sentinel.Seq)
	}
}

func TestStoreTruncateUTF8AndQueryUnicode(t *testing.T) {
	t.Parallel()
	// Multi-byte UTF-8 rune truncation must always produce valid UTF-8.
	s := "abc" + strings.Repeat("é", 10)
	got := truncateStr(s, 6) // "abc" (3) + 1x"é" (2) = 5 bytes; byte 6 would split the 2nd "é".
	if !utf8.ValidString(got) || len(got) > 6 {
		t.Fatalf("truncateStr produced invalid UTF-8 or over-limit: %q (len=%d)", got, len(got))
	}

	st := NewStore("", 10)
	st.Append(Entry{Level: "info", Source: "hub", Category: "i18n", Message: "Café connection ready"})
	res := st.Query(QueryFilter{Query: "CAFÉ", Limit: 10})
	if len(res.Entries) != 1 {
		t.Fatalf("unicode case-insensitive query got %d entries, want 1", len(res.Entries))
	}
}
