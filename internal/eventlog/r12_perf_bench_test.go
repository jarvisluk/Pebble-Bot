package eventlog

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
	"testing"
)

func setupR12EventLog(b *testing.B, count int) (*Log, [32]byte, StreamCursor) {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	dir := b.TempDir()
	l, err := Open(filepath.Join(dir, "events.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = l.Close() })
	items := make([]LocalEventInput, count)
	for i := range items {
		items[i] = LocalEventInput{
			StreamID: "chat:bot-alpha",
			Kind:     "msg.created",
			Payload:  []byte(`{"id":"m1","text":"hello world event payload"}`),
		}
	}
	evs, err := l.AppendLocalBatch(context.Background(), items)
	if err != nil {
		b.Fatal(err)
	}
	mid := evs[len(evs)/2]
	return l, mid.ID, mid.Cursor()
}

func BenchmarkR12_LogGetEvent(b *testing.B) {
	l, targetID, _ := setupR12EventLog(b, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev, ok, err := l.GetEvent(ctx, targetID)
		if err != nil || !ok || ev.ID != targetID {
			b.Fatal("get failed")
		}
	}
}

func BenchmarkR12_LogQueryStream(b *testing.B) {
	l, _, _ := setupR12EventLog(b, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		evs, err := l.QueryStream(ctx, "chat:bot-alpha", HLC{}, 64)
		if err != nil || len(evs) != 64 {
			b.Fatalf("query failed: len=%d err=%v", len(evs), err)
		}
	}
}

func BenchmarkR12_LogQueryStreamAfterCursor(b *testing.B) {
	l, _, cur := setupR12EventLog(b, 200)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		evs, err := l.QueryStreamAfterCursor(ctx, "chat:bot-alpha", cur, 64)
		if err != nil || len(evs) != 64 {
			b.Fatalf("cursor query failed: len=%d err=%v", len(evs), err)
		}
	}
}
