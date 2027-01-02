package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const rebuildSelectSQL = `
		SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload
		FROM events
		WHERE kind LIKE 'bot.%'
		   OR kind LIKE 'project.%'
		   OR kind LIKE 'msg.%'
		   OR kind LIKE 'task.%'
		   OR kind LIKE 'compaction_block.%'
		ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
	`

func seedRebuildMixedEvents(tb testing.TB, ctx context.Context, l *Log, priv ed25519.PrivateKey, nonProjectedCount, projectedCount int) {
	tb.Helper()
	baseMs := time.UnixMilli(1700000000000).UTC().UnixMilli()
	batch := make([]Event, 0, nonProjectedCount+projectedCount)
	for i := 0; i < nonProjectedCount; i++ {
		ev, err := SignEvent(
			priv,
			"durable:lease",
			HLC{PhysicalMs: baseMs + int64(i), Logical: 0},
			"durable.lease",
			[]byte(`{"holder":"node-a","ttl_ms":30000}`),
		)
		if err != nil {
			tb.Fatalf("SignEvent durable.lease %d: %v", i, err)
		}
		batch = append(batch, ev)
	}
	for i := 0; i < projectedCount; i++ {
		ep := EntityPayload{
			EntityID:   fmt.Sprintf("msg-%04d", i),
			OriginHost: "desktop-a",
			Data:       []byte(`{"text":"hello rebuild benchmark"}`),
		}
		raw, err := EncodeEntityPayload(ep)
		if err != nil {
			tb.Fatalf("EncodeEntityPayload %d: %v", i, err)
		}
		ev, err := SignEvent(
			priv,
			"msg:alpha",
			HLC{PhysicalMs: baseMs + int64(nonProjectedCount+i), Logical: 0},
			"msg.appended",
			raw,
		)
		if err != nil {
			tb.Fatalf("SignEvent msg.appended %d: %v", i, err)
		}
		batch = append(batch, ev)
	}
	if _, err := l.AppendBatch(ctx, batch); err != nil {
		tb.Fatalf("AppendBatch: %v", err)
	}
}

func explainRebuildQueryPlan(tb testing.TB, ctx context.Context, l *Log) string {
	tb.Helper()
	rows, err := l.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+rebuildSelectSQL)
	if err != nil {
		tb.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			tb.Fatalf("scan plan row: %v", err)
		}
		lines = append(lines, fmt.Sprintf("%d|%d|%d|%s", id, parent, notused, detail))
	}
	if err := rows.Err(); err != nil {
		tb.Fatalf("plan rows err: %v", err)
	}
	return strings.Join(lines, "\n")
}

func TestRebuildQueryPlanUsesPartialIndex(t *testing.T) {
	ctx := context.Background()
	priv := newTestKey(t)
	l := openTestLog(t, priv)
	seedRebuildMixedEvents(t, ctx, l, priv, 5000, 200)

	plan := explainRebuildQueryPlan(t, ctx, l)
	t.Logf("EXPLAIN QUERY PLAN:\n%s", plan)
	if !strings.Contains(plan, "idx_events_projected_hlc") {
		t.Fatalf("expected Rebuild query plan to use partial index idx_events_projected_hlc, got:\n%s", plan)
	}
}

func BenchmarkRebuildWithNonProjectedEvents(b *testing.B) {
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("GenerateKey: %v", err)
	}
	dir := b.TempDir()
	l, err := Open(filepath.Join(dir, "eventlog.db"), priv)
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer func() { _ = l.Close() }()

	seedRebuildMixedEvents(b, ctx, l, priv, 5000, 200)
	plan := explainRebuildQueryPlan(b, ctx, l)
	b.Logf("EXPLAIN QUERY PLAN:\n%s", plan)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := l.RebuildProjections(ctx); err != nil {
			b.Fatalf("RebuildProjections: %v", err)
		}
	}
}
