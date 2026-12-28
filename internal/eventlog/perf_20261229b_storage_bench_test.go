package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"testing"
)

func openBenchLog20261229b(b *testing.B) *Log {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("generate key: %v", err)
	}
	l, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatalf("open log: %v", err)
	}
	b.Cleanup(func() { _ = l.Close() })
	return l
}

func BenchmarkPerf20261229b_AppendLocal_NonEntity(b *testing.B) {
	l := openBenchLog20261229b(b)
	ctx := context.Background()
	payload := []byte(`{"step":1,"status":"ok","msg":"heartbeat"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := l.AppendLocal(ctx, "sys:hb", "sys.heartbeat", payload); err != nil {
			b.Fatalf("append local: %v", err)
		}
	}
}

func BenchmarkPerf20261229b_GetEntity_AfterNonEntityAppend(b *testing.B) {
	l := openBenchLog20261229b(b)
	ctx := context.Background()
	ep, err := EncodeEntityPayload(EntityPayload{
		EntityID:   "bot-1",
		OriginHost: "mac",
		Data:       []byte(`{"name":"helper"}`),
	})
	if err != nil {
		b.Fatalf("encode entity: %v", err)
	}
	if _, err := l.AppendLocal(ctx, "bot:bot-1", "bot.updated", ep); err != nil {
		b.Fatalf("append entity: %v", err)
	}
	// Warm entity cache.
	if _, ok, err := l.GetEntity(ctx, EntityTypeBot, "bot-1"); err != nil || !ok {
		b.Fatalf("warm entity: ok=%v err=%v", ok, err)
	}
	hb := []byte(`{"step":1}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := l.AppendLocal(ctx, "sys:hb", "sys.heartbeat", hb); err != nil {
			b.Fatalf("append hb: %v", err)
		}
		if _, ok, err := l.GetEntity(ctx, EntityTypeBot, "bot-1"); err != nil || !ok {
			b.Fatalf("get entity: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20261229b_RebuildProjections_Mixed2k(b *testing.B) {
	l := openBenchLog20261229b(b)
	ctx := context.Background()
	const total = 2000
	batch := make([]LocalEventInput, 0, total)
	nonEntityPayload := []byte(`{"blob":"` + string(make([]byte, 128)) + `"}`)
	for i := 0; i < total; i++ {
		if i%10 == 0 {
			ep, err := EncodeEntityPayload(EntityPayload{
				EntityID:   fmt.Sprintf("task-%d", i%50),
				OriginHost: "mac",
				Data:       []byte(`{"title":"work item","state":"running"}`),
			})
			if err != nil {
				b.Fatalf("encode: %v", err)
			}
			batch = append(batch, LocalEventInput{
				StreamID: fmt.Sprintf("task:task-%d", i%50),
				Kind:     "task.updated",
				Payload:  ep,
			})
		} else {
			batch = append(batch, LocalEventInput{
				StreamID: "durable:run-1",
				Kind:     "durable.step",
				Payload:  nonEntityPayload,
			})
		}
	}
	if _, err := l.AppendLocalBatch(ctx, batch); err != nil {
		b.Fatalf("seed batch: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := l.RebuildProjections(ctx); err != nil {
			b.Fatalf("rebuild projections: %v", err)
		}
	}
}

func BenchmarkPerf20261229b_GetEvent_Parallel(b *testing.B) {
	l := openBenchLog20261229b(b)
	ctx := context.Background()
	ev, err := l.AppendLocal(ctx, "sys:test", "sys.ping", []byte(`{"ok":true}`))
	if err != nil {
		b.Fatalf("seed event: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, ok, err := l.GetEvent(ctx, ev.ID); err != nil || !ok {
				b.Fatalf("get event: ok=%v err=%v", ok, err)
			}
		}
	})
}
