package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	perf20270102dTotalMsgs  = 10000
	perf20270102dMediaEvery = 50 // 2% with media (200 rows)
)

func seedPerf20270102dMediaStore(tb testing.TB, totalMsgs, mediaEvery int) *Store {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	base := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	tx, err := st.db.Begin()
	if err != nil {
		_ = st.Close()
		tb.Fatal(err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO messages(
			msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, origin_host, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		_ = st.Close()
		tb.Fatal(err)
	}
	for i := 0; i < totalMsgs; i++ {
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		mediaJSON := "[]"
		originHost := ""
		if i%mediaEvery == 0 {
			id := fmt.Sprintf("med_%04d", i)
			mediaJSON = fmt.Sprintf(`[{"id":"%s","url":"/api/media/%s","blobHash":"bh_%04d"}]`, id, id, i)
			originHost = "host_a"
		} else if i%1000 == 1 {
			// Include empty string rows to verify media_json != '' equivalence.
			mediaJSON = ""
		}
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		uid := fmt.Sprintf("msg_%05d", i)
		text := fmt.Sprintf("text payload %d %s", i, strings.Repeat("x", 96))
		if _, err := stmt.Exec(uid, "sess_0", "bot_0", i/2+1, role, role, "user", text, mediaJSON, originHost, ts); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			_ = st.Close()
			tb.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		_ = st.Close()
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	return st
}

func explainPlanString(tb testing.TB, st *Store, query string, args ...any) string {
	tb.Helper()
	rows, err := st.reader().Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		tb.Fatalf("EXPLAIN QUERY PLAN failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			tb.Fatal(err)
		}
		parts = append(parts, detail)
	}
	return strings.Join(parts, " | ")
}

func TestMediaPartialIndexEquivalence(t *testing.T) {
	st := seedPerf20270102dMediaStore(t, perf20270102dTotalMsgs, perf20270102dMediaEvery)

	// 1. CountStorageMediaRefs exact hit & miss
	got, err := st.CountStorageMediaRefs("med_0050")
	if err != nil {
		t.Fatalf("CountStorageMediaRefs hit: %v", err)
	}
	if got != 1 {
		t.Fatalf("CountStorageMediaRefs(med_0050) = %d, want 1", got)
	}
	gotMiss, err := st.CountStorageMediaRefs("med_missing")
	if err != nil {
		t.Fatalf("CountStorageMediaRefs miss: %v", err)
	}
	if gotMiss != 0 {
		t.Fatalf("CountStorageMediaRefs(med_missing) = %d, want 0", gotMiss)
	}

	// 2. FindMediaBlobHash via fallback index
	bh, host := st.FindMediaBlobHash("med_0150")
	if bh != "bh_0150" || host != "host_a" {
		t.Fatalf("FindMediaBlobHash(med_0150) = (%q, %q), want (bh_0150, host_a)", bh, host)
	}
	if bhMiss, hostMiss := st.FindMediaBlobHash("med_missing"); bhMiss != "" || hostMiss != "" {
		t.Fatalf("FindMediaBlobHash(med_missing) = (%q, %q), want empty", bhMiss, hostMiss)
	}

	// 3. Direct fallback SQL (mirrors FindMediaBlobHash overflow path)
	var mediaJSON, originHost string
	err = st.reader().QueryRow(
		`SELECT media_json, origin_host FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?) ORDER BY created_at DESC, id DESC LIMIT 16`,
		`%/api/media/med_0250%`, `%"id":"med_0250"%`,
	).Scan(&mediaJSON, &originHost)
	if err != nil {
		t.Fatalf("fallback SQL hit: %v", err)
	}
	if originHost != "host_a" || !strings.Contains(mediaJSON, "bh_0250") {
		t.Fatalf("unexpected fallback SQL result: host=%q json=%q", originHost, mediaJSON)
	}

	// 4. Verify syncFromDB loaded all expected entries
	idx := getMediaBlobFallbackIndex(st)
	idx.mu.Lock()
	entryCount := len(idx.entries)
	idx.mu.Unlock()
	if entryCount != perf20270102dTotalMsgs/perf20270102dMediaEvery {
		t.Fatalf("syncFromDB entries = %d, want %d", entryCount, perf20270102dTotalMsgs/perf20270102dMediaEvery)
	}
}

func TestMediaPartialIndexEQP(t *testing.T) {
	st := seedPerf20270102dMediaStore(t, perf20270102dTotalMsgs, perf20270102dMediaEvery)

	cases := []struct {
		name      string
		query     string
		args      []any
		wantIndex string
	}{
		{
			name:      "CountStorageMediaRefs",
			query:     `SELECT COUNT(*) FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?)`,
			args:      []any{`%/api/media/med_0050%`, `%"id":"med_0050"%`},
			wantIndex: "idx_messages_has_media_",
		},
		{
			name:      "mediaBlobFallbackIndex.syncFromDB",
			query:     `SELECT rowid, media_json, origin_host FROM messages WHERE rowid > ? AND media_json != '[]' AND media_json != '' ORDER BY rowid ASC`,
			args:      []any{0},
			wantIndex: "idx_messages_has_media_id",
		},
		{
			name:      "FindMediaBlobHash.fallback",
			query:     `SELECT media_json, origin_host FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?) ORDER BY created_at DESC, id DESC LIMIT 16`,
			args:      []any{`%/api/media/med_0050%`, `%"id":"med_0050"%`},
			wantIndex: "idx_messages_has_media_created",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlanString(t, st, tc.query, tc.args...)
			t.Logf("%s EQP: %s", tc.name, plan)
			if !strings.Contains(plan, tc.wantIndex) {
				t.Fatalf("%s expected plan to use %s, got: %s", tc.name, tc.wantIndex, plan)
			}
			if strings.Contains(plan, "SCAN messages") && !strings.Contains(plan, "USING INDEX") {
				t.Fatalf("%s unexpectedly performed full table scan: %s", tc.name, plan)
			}
		})
	}
}

func BenchmarkCountStorageMediaRefs_10k(b *testing.B) {
	st := seedPerf20270102dMediaStore(b, perf20270102dTotalMsgs, perf20270102dMediaEvery)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.CountStorageMediaRefs("med_missing"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMediaBlobFallbackSync_10k(b *testing.B) {
	st := seedPerf20270102dMediaStore(b, perf20270102dTotalMsgs, perf20270102dMediaEvery)
	idx := getMediaBlobFallbackIndex(st)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx.mu.Lock()
		idx.indexedMaxRowID = 0
		clear(idx.entries)
		idx.overflowed = false
		idx.mu.Unlock()
		if _, ok := idx.syncFromDB(st); !ok {
			b.Fatal("syncFromDB failed")
		}
	}
}

func BenchmarkFindMediaBlobHashFallback_10k(b *testing.B) {
	st := seedPerf20270102dMediaStore(b, perf20270102dTotalMsgs, perf20270102dMediaEvery)
	urlPattern := `%/api/media/med_missing%`
	idPattern := `%"id":"med_missing"%`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := st.reader().Query(
			`SELECT media_json, origin_host FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?) ORDER BY created_at DESC, id DESC LIMIT 16`,
			urlPattern, idPattern,
		)
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
		}
		_ = rows.Close()
	}
}
