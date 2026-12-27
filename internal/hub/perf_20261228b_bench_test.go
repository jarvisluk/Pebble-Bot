package hub

import (
	"bytes"
	"fmt"
	"testing"
)

func TestPerf20261228b_MaterializeAndCacheMissedSSE(t *testing.T) {
	type customPayload struct {
		Value string `json:"value"`
	}
	entries := []eventRingEntry{
		{evt: Event{Seq: 1, Type: "bot_status", BotID: "bot-a", Payload: map[string]any{"id": "bot-a", "status": "idle"}}},
		{evt: Event{Seq: 2, Type: "custom", BotID: "bot-a", Payload: customPayload{Value: "fallback"}}},
		{evt: Event{Seq: 3, Type: "bot_status", BotID: "bot-b", Payload: map[string]any{"id": "bot-b", "status": "running"}}},
	}
	preEncoded, err := EncodeSSEFrameWithEpoch("ep1", entries[2].evt)
	if err != nil {
		t.Fatalf("encode pre: %v", err)
	}
	entries[2].wire = preEncoded

	missed := materializeMissedSSE("ep1", entries)
	if len(missed) != len(entries) {
		t.Fatalf("got %d frames, want %d", len(missed), len(entries))
	}
	for i, m := range missed {
		want, err := EncodeSSEFrameWithEpoch("ep1", entries[i].evt)
		if err != nil {
			t.Fatalf("encode want %d: %v", i, err)
		}
		if !bytes.Equal(m.Wire, want) {
			t.Fatalf("frame %d mismatch:\n got: %q\nwant: %q", i, m.Wire, want)
		}
	}

	h := &Hub{
		hubEpoch:       "ep1",
		eventRingCap:   8,
		eventRing:      append([]eventRingEntry(nil), entries...),
		eventRingCount: len(entries),
		eventSeq:       3,
	}
	h.cacheMissedSSEWires(entries, missed)
	for i := range h.eventRing {
		if len(h.eventRing[i].wire) == 0 {
			t.Fatalf("ring entry %d wire was not cached", i)
		}
	}
}

func BenchmarkPerf20261228b_MaterializeAndCacheMissedSSE_Unencoded128(b *testing.B) {
	entries := make([]eventRingEntry, 128)
	for i := range entries {
		entries[i] = eventRingEntry{
			evt: Event{
				Seq:   uint64(i + 1),
				Type:  "bot_status",
				BotID: "bot-alpha",
				Payload: map[string]any{
					"id":     "bot-alpha",
					"status": "running",
					"detail": fmt.Sprintf("event-%d", i+1),
				},
			},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h := &Hub{
			hubEpoch:       "epbench",
			eventRingCap:   256,
			eventRing:      make([]eventRingEntry, len(entries)),
			eventRingCount: len(entries),
			eventSeq:       uint64(len(entries)),
		}
		copy(h.eventRing, entries)
		missed := materializeMissedSSE("epbench", entries)
		h.cacheMissedSSEWires(entries, missed)
	}
}
