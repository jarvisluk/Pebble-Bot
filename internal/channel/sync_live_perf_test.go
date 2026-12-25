package channel

import (
	"bot-hub/internal/hub"
	"encoding/json"
	"testing"
)

func BenchmarkAppendLiveSyncEventBotStatusCoalesce(b *testing.B) {
	st := hub.RemoteBotLiveState{
		BotID:      "bot-1",
		OriginHost: "host-a",
		Busy:       true,
	}
	raw, err := json.Marshal(st)
	if err != nil {
		b.Fatal(err)
	}
	base := []liveSyncEvent{
		{Type: "turn_chunk", BotID: "bot-other", Payload: json.RawMessage(`{"text":"x"}`)},
		{Type: "bot_status", BotID: "bot-1", Payload: raw, hasActive: true, active: true},
	}
	next := liveSyncEvent{Type: "bot_status", BotID: "bot-1", Payload: raw, hasActive: true, active: true}

	dst := make([]liveSyncEvent, len(base))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(dst, base)
		dst = appendLiveSyncEvent(dst[:len(base)], next)
	}
}

func TestAppendLiveSyncEventBotStatusCoalesceCachedAndFallback(t *testing.T) {
	t.Parallel()
	activeRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "b1", OriginHost: "h1", Busy: true})
	if err != nil {
		t.Fatal(err)
	}
	idleRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "b1", OriginHost: "h1", Busy: false})
	if err != nil {
		t.Fatal(err)
	}

	// Cached fast path: same active state coalesces in place.
	dst := appendLiveSyncEvent(nil, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: activeRaw, hasActive: true, active: true})
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: activeRaw, hasActive: true, active: true})
	if len(dst) != 1 {
		t.Fatalf("expected cached same-active bot_status to coalesce to 1, got %d", len(dst))
	}

	// Cached fast path: active -> idle transition does NOT coalesce.
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: idleRaw, hasActive: true, active: false})
	if len(dst) != 2 {
		t.Fatalf("expected active->idle transition to preserve both events, got %d", len(dst))
	}

	// Fallback path (no hasActive): same idle state still coalesces via JSON unmarshal.
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: idleRaw})
	if len(dst) != 2 {
		t.Fatalf("expected fallback same-idle bot_status to coalesce, got %d", len(dst))
	}
}
