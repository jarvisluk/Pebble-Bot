package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func openR21EventLog(tb testing.TB) *Log {
	tb.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		tb.Fatalf("ed25519.GenerateKey: %v", err)
	}
	l, err := Open(filepath.Join(tb.TempDir(), "eventlog.db"), priv)
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	tb.Cleanup(func() { _ = l.Close() })
	return l
}

func seedR21Entities(tb testing.TB, l *Log, count int) string {
	tb.Helper()
	ctx := context.Background()
	var targetID string
	inputs := make([]LocalEventInput, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("bot-%03d", i)
		if i == count/2 {
			targetID = id
		}
		payload, err := EncodeEntityPayload(EntityPayload{
			EntityID:   id,
			OriginHost: "host-a",
			Data:       []byte(fmt.Sprintf(`{"id":"%s","name":"Bot %d","enabled":true}`, id, i)),
		})
		if err != nil {
			tb.Fatalf("EncodeEntityPayload: %v", err)
		}
		inputs = append(inputs, LocalEventInput{
			StreamID: "entities",
			Kind:     "bot.upsert",
			Payload:  payload,
		})
	}
	if _, err := l.AppendLocalBatch(ctx, inputs); err != nil {
		tb.Fatalf("AppendLocalBatch: %v", err)
	}
	return targetID
}

func BenchmarkR21_GetEntity(b *testing.B) {
	l := openR21EventLog(b)
	targetID := seedR21Entities(b, l, 64)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, ok, err := l.GetEntity(ctx, "bot", targetID)
		if err != nil || !ok || st.EntityID != targetID {
			b.Fatalf("GetEntity(%s): ok=%v err=%v", targetID, ok, err)
		}
	}
}

func BenchmarkR21_ListEntities(b *testing.B) {
	l := openR21EventLog(b)
	seedR21Entities(b, l, 64)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := l.ListEntities(ctx, "bot", false)
		if err != nil || len(list) != 64 {
			b.Fatalf("ListEntities: len=%d err=%v", len(list), err)
		}
	}
}

func TestR21_EntityCache_InvalidationAndCopySafety(t *testing.T) {
	l := openR21EventLog(t)
	ctx := context.Background()
	targetID := seedR21Entities(t, l, 8)

	st1, ok, err := l.GetEntity(ctx, "bot", targetID)
	if err != nil || !ok {
		t.Fatalf("GetEntity initial: ok=%v err=%v", ok, err)
	}
	origFirst := st1.Data[0]
	st1.Data[0] = 'X'

	st2, ok, err := l.GetEntity(ctx, "bot", targetID)
	if err != nil || !ok {
		t.Fatalf("GetEntity second: ok=%v err=%v", ok, err)
	}
	if st2.Data[0] != origFirst {
		t.Fatalf("cached EntityState.Data mutated by caller: got %q want %q", st2.Data[0], origFirst)
	}

	list1, err := l.ListEntities(ctx, "bot", false)
	if err != nil || len(list1) != 8 {
		t.Fatalf("ListEntities initial: len=%d err=%v", len(list1), err)
	}
	list1[0].Data[0] = 'Z'
	list2, err := l.ListEntities(ctx, "bot", false)
	if err != nil || len(list2) != 8 {
		t.Fatalf("ListEntities second: len=%d err=%v", len(list2), err)
	}
	if list2[0].Data[0] == 'Z' {
		t.Fatalf("cached ListEntities mutated by caller")
	}

	delPayload, err := EncodeEntityPayload(EntityPayload{
		EntityID:   targetID,
		OriginHost: "host-a",
		Deleted:    true,
	})
	if err != nil {
		t.Fatalf("EncodeEntityPayload delete: %v", err)
	}
	if _, err := l.AppendLocal(ctx, "entities", "bot.delete", delPayload); err != nil {
		t.Fatalf("AppendLocal delete: %v", err)
	}
	st3, ok, err := l.GetEntity(ctx, "bot", targetID)
	if err != nil || !ok || !st3.Deleted {
		t.Fatalf("expected deleted entity after AppendLocal, got ok=%v deleted=%v err=%v", ok, st3.Deleted, err)
	}
	liveList, err := l.ListEntities(ctx, "bot", false)
	if err != nil || len(liveList) != 7 {
		t.Fatalf("expected 7 live entities after delete, got len=%d err=%v", len(liveList), err)
	}
	allList, err := l.ListEntities(ctx, "bot", true)
	if err != nil || len(allList) != 8 {
		t.Fatalf("expected 8 total entities with includeDeleted=true, got len=%d err=%v", len(allList), err)
	}

	if err := l.RebuildProjections(ctx); err != nil {
		t.Fatalf("RebuildProjections: %v", err)
	}
	liveAfterRebuild, err := l.ListEntities(ctx, "bot", false)
	if err != nil || len(liveAfterRebuild) != 7 {
		t.Fatalf("expected 7 live entities after rebuild, got len=%d err=%v", len(liveAfterRebuild), err)
	}
}

func TestR21_EntityCache_ConcurrentRace(t *testing.T) {
	l := openR21EventLog(t)
	ctx := context.Background()
	targetID := seedR21Entities(t, l, 12)

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if id == 0 && i%5 == 0 {
					payload, _ := EncodeEntityPayload(EntityPayload{
						EntityID:   targetID,
						OriginHost: "host-a",
						Data:       []byte(fmt.Sprintf(`{"id":"%s","rev":%d}`, targetID, i)),
					})
					_, _ = l.AppendLocal(ctx, "entities", "bot.upsert", payload)
				} else {
					_, _, _ = l.GetEntity(ctx, "bot", targetID)
					_, _ = l.ListEntities(ctx, "bot", false)
				}
			}
		}(g)
	}
	wg.Wait()
}
