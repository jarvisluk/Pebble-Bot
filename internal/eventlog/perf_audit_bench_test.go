package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"testing"
)

func openAuditBenchLog(b *testing.B, count int, streamID string) (*Log, []Event) {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("generate key: %v", err)
	}
	dir := b.TempDir()
	l, err := Open(filepath.Join(dir, "audit_bench.db"), priv)
	if err != nil {
		b.Fatalf("open log: %v", err)
	}
	b.Cleanup(func() { _ = l.Close() })

	ctx := context.Background()
	events := make([]Event, 0, count)
	const chunk = 1000
	for start := 0; start < count; start += chunk {
		end := start + chunk
		if end > count {
			end = count
		}
		items := make([]LocalEventInput, 0, end-start)
		for i := start; i < end; i++ {
			items = append(items, LocalEventInput{
				StreamID: streamID,
				Kind:     "bench.msg",
				Payload:  []byte(fmt.Sprintf(`{"seq":%d}`, i)),
			})
		}
		batch, err := l.AppendLocalBatch(ctx, items)
		if err != nil {
			b.Fatalf("append batch %d..%d: %v", start, end, err)
		}
		events = append(events, batch...)
	}
	return l, events
}

func BenchmarkAudit_QueryStreamAfterCursor_20kTail(b *testing.B) {
	l, events := openAuditBenchLog(b, 20000, "chat:room-audit")
	cursor := events[len(events)-21].Cursor()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := l.QueryStreamAfterCursor(ctx, "chat:room-audit", cursor, 20)
		if err != nil {
			b.Fatal(err)
		}
		if len(got) != 20 {
			b.Fatalf("got %d events, want 20", len(got))
		}
	}
}

func BenchmarkAudit_QueryAllAfterHLC_20kTail(b *testing.B) {
	l, events := openAuditBenchLog(b, 20000, "chat:room-audit")
	afterHLC := events[len(events)-21].HLC
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := l.QueryAll(ctx, afterHLC, 20)
		if err != nil {
			b.Fatal(err)
		}
		if len(got) != 20 {
			b.Fatalf("got %d events, want 20", len(got))
		}
	}
}

func BenchmarkAudit_ComputeRangeFingerprint_SubRange50k(b *testing.B) {
	l, _ := openAuditBenchLog(b, 50000, "chat:fp-audit")
	ctx := context.Background()
	ids, err := l.ListEventIDs(ctx)
	if err != nil {
		b.Fatal(err)
	}
	lower := append([]byte(nil), ids[len(ids)/4][:]...)
	upper := append([]byte(nil), ids[(len(ids)*3)/4][:]...)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fp, err := l.ComputeRangeFingerprint(ctx, lower, upper)
		if err != nil {
			b.Fatal(err)
		}
		if fp.Count == 0 {
			b.Fatal("unexpected zero count")
		}
	}
}

func BenchmarkAudit_ReconcileSplitRange_50k(b *testing.B) {
	l, _ := openAuditBenchLog(b, 50000, "chat:split-audit")
	ctx := context.Background()
	rootFP, err := l.ComputeRangeFingerprint(ctx, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	// Flip 1 bit of the remote fingerprint to force a Negentropy range split.
	remoteFP := rootFP
	remoteFP.Fingerprint16[0] ^= 0xff
	inMsg := reconcileMsg{
		Ranges: []RangeFingerprint{{Count: remoteFP.Count, Fingerprint16: remoteFP.Fingerprint16}},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess := &reconcileSession{
			log:           l,
			threshold:     DefaultRangeThreshold,
			splitFactor:   DefaultSplitFactor,
			batchSize:     DefaultEventBatchSize,
			queuedOrSent:  make(map[[32]byte]struct{}),
			requestedWant: make(map[[32]byte]struct{}),
		}
		out, _, err := sess.processIncoming(ctx, inMsg)
		if err != nil {
			b.Fatal(err)
		}
		if len(out.Ranges) != DefaultSplitFactor {
			b.Fatalf("got %d split ranges, want %d", len(out.Ranges), DefaultSplitFactor)
		}
	}
}

func BenchmarkAudit_GetEntity_Projected(b *testing.B) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("generate key: %v", err)
	}
	dir := b.TempDir()
	l, err := Open(filepath.Join(dir, "audit_entity.db"), priv)
	if err != nil {
		b.Fatalf("open log: %v", err)
	}
	defer l.Close()

	ctx := context.Background()
	items := make([]LocalEventInput, 0, 500)
	for i := 0; i < 500; i++ {
		raw, err := EncodeEntityPayload(EntityPayload{
			EntityID:   fmt.Sprintf("bot-%03d", i),
			OriginHost: "mac-mini",
			Data:       []byte(fmt.Sprintf(`{"id":"bot-%03d","name":"Bot %d"}`, i, i)),
		})
		if err != nil {
			b.Fatal(err)
		}
		items = append(items, LocalEventInput{
			StreamID: fmt.Sprintf("bot:bot-%03d", i),
			Kind:     "bot.updated",
			Payload:  raw,
		})
	}
	if _, err := l.AppendLocalBatch(ctx, items); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, ok, err := l.GetEntity(ctx, EntityTypeBot, "bot-250")
		if err != nil || !ok || st.EntityID != "bot-250" {
			b.Fatalf("GetEntity failed: ok=%v err=%v", ok, err)
		}
	}
}
