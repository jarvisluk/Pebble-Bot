package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestPerf20270101eLiveSyncEventActiveCaching(t *testing.T) {
	t.Parallel()
	activeRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "b1", OriginHost: "h1", Busy: true})
	if err != nil {
		t.Fatal(err)
	}
	idleRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "b1", OriginHost: "h1", Busy: false})
	if err != nil {
		t.Fatal(err)
	}

	// Uncached bot_status event should be populated on first appendLiveSyncEvent.
	dst := appendLiveSyncEvent(nil, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: activeRaw})
	// Second uncached active event must coalesce in place and cache active/hasActive.
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: activeRaw})
	if len(dst) != 1 {
		t.Fatalf("expected 1 coalesced event, got %d", len(dst))
	}
	if !dst[0].hasActive || !dst[0].active {
		t.Fatalf("expected coalesced event to cache hasActive=true active=true, got hasActive=%v active=%v", dst[0].hasActive, dst[0].active)
	}

	// Transition active -> idle must preserve both and cache idle on the new entry.
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: idleRaw})
	if len(dst) != 2 {
		t.Fatalf("expected 2 events after active->idle transition, got %d", len(dst))
	}
	if !dst[1].hasActive || dst[1].active {
		t.Fatalf("expected idle event to cache hasActive=true active=false, got hasActive=%v active=%v", dst[1].hasActive, dst[1].active)
	}

	// Invalid JSON payload must not panic, must not coalesce, and must not set hasActive.
	dst = appendLiveSyncEvent(dst, liveSyncEvent{Type: "bot_status", BotID: "b1", Payload: json.RawMessage(`{invalid`)})
	if len(dst) != 3 {
		t.Fatalf("expected invalid payload to append without coalescing, got %d", len(dst))
	}
	if dst[2].hasActive {
		t.Fatalf("expected invalid payload to leave hasActive=false")
	}
}

func TestPerf20270101eSleepWithContext(t *testing.T) {
	t.Parallel()

	// Pre-canceled context returns false immediately.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepWithContext(canceledCtx, 5*time.Second) {
		t.Fatalf("expected pre-canceled context to return false")
	}

	// Non-positive duration on active context returns true immediately.
	if !sleepWithContext(context.Background(), 0) {
		t.Fatalf("expected zero duration to return true")
	}

	// Cancellation mid-wait stops timer and returns false promptly.
	ctx, cancel2 := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		done <- sleepWithContext(ctx, 10*time.Second)
	}()
	cancel2()
	select {
	case ok := <-done:
		if ok {
			t.Fatalf("expected canceled wait to return false")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("sleepWithContext did not return promptly after cancel")
	}

	// Short wait completes normally with true.
	if !sleepWithContext(context.Background(), 5*time.Millisecond) {
		t.Fatalf("expected completed wait to return true")
	}
}

func TestPerf20270101eMarshalPortablePartialEquivalence(t *testing.T) {
	t.Parallel()
	defaultHarness := "codex"
	settingsBundle := config.PortableBundle{
		Version:        1,
		SettingsOnly:   true,
		ContentHash:    "sha256:test-settings-eq-1",
		UpdatedAt:      "2027-01-01T00:00:00Z",
		SourceHost:     "host-a",
		DefaultHarness: &defaultHarness,
	}
	wantSettings, err := json.Marshal(settingsBundle)
	if err != nil {
		t.Fatal(err)
	}
	gotSettings1, err := marshalPortablePartialBundle("settings", settingsBundle)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSettings1, wantSettings) {
		t.Fatalf("settings mismatch:\ngot:  %s\nwant: %s", gotSettings1, wantSettings)
	}
	// Cache hit must return identical bytes.
	gotSettings2, err := marshalPortablePartialBundle("settings", settingsBundle)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSettings2, wantSettings) {
		t.Fatalf("settings cache hit mismatch")
	}

	// Changed UpdatedAt with same ContentHash must re-encode and match json.Marshal.
	settingsBundle.UpdatedAt = "2027-01-01T00:01:00Z"
	wantSettingsUpdated, err := json.Marshal(settingsBundle)
	if err != nil {
		t.Fatal(err)
	}
	gotSettingsUpdated, err := marshalPortablePartialBundle("settings", settingsBundle)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSettingsUpdated, wantSettingsUpdated) {
		t.Fatalf("updated settings mismatch:\ngot:  %s\nwant: %s", gotSettingsUpdated, wantSettingsUpdated)
	}

	// Concurrent safety across distinct bot bundles and settings.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				b := config.PortableBundle{
					Version:     1,
					ContentHash: fmt.Sprintf("sha256:bot-eq-%d-%d", id, j%4),
					UpdatedAt:   "2027-01-01T00:00:00Z",
					SourceHost:  "host-a",
					Bots: []config.PortableBotConfig{
						{ID: fmt.Sprintf("bot-%d", id), Name: "Bench Bot"},
					},
				}
				want, merr := json.Marshal(b)
				if merr != nil {
					t.Errorf("json.Marshal failed: %v", merr)
					return
				}
				got, merr := marshalPortablePartialBundle("bots", b)
				if merr != nil {
					t.Errorf("marshalPortablePartialBundle failed: %v", merr)
					return
				}
				if !bytes.Equal(got, want) {
					t.Errorf("bot bundle mismatch for id=%d j=%d", id, j)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

// Baseline unmarshal-every-time coalesce matching pre-optimization behavior.
func appendLiveSyncEventBaselineNoCache(dst []liveSyncEvent, ev liveSyncEvent) []liveSyncEvent {
	if ev.Type == "bot_status" && ev.BotID != "" {
		var nextState hub.RemoteBotLiveState
		if json.Unmarshal(ev.Payload, &nextState) == nil {
			nextActive := nextState.IsActive()
			for i := len(dst) - 1; i >= 0; i-- {
				if dst[i].BotID != ev.BotID {
					continue
				}
				if dst[i].Type == "bot_status" {
					var prev hub.RemoteBotLiveState
					if json.Unmarshal(dst[i].Payload, &prev) == nil && prev.IsActive() == nextActive {
						dst[i] = ev
						return dst
					}
				}
				break
			}
		}
	}
	return append(dst, ev)
}

func BenchmarkPerf20270101eAppendLiveSyncEvent_BeforeNoCache(b *testing.B) {
	activeRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "bot-1", OriginHost: "host-a", Busy: true})
	if err != nil {
		b.Fatal(err)
	}
	idleRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "bot-1", OriginHost: "host-a", Busy: false})
	if err != nil {
		b.Fatal(err)
	}
	evActive := liveSyncEvent{Type: "bot_status", BotID: "bot-1", Payload: activeRaw}
	evIdle := liveSyncEvent{Type: "bot_status", BotID: "bot-1", Payload: idleRaw}
	dst := []liveSyncEvent{
		{Type: "turn_chunk", BotID: "bot-other", Payload: json.RawMessage(`{"text":"x"}`)},
		evActive,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			dst = appendLiveSyncEventBaselineNoCache(dst, evActive)
		} else {
			dst = appendLiveSyncEventBaselineNoCache(dst, evIdle)
		}
		if len(dst) > 2 {
			dst = dst[:2]
		}
	}
}

func BenchmarkPerf20270101eAppendLiveSyncEvent_AfterCached(b *testing.B) {
	activeRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "bot-1", OriginHost: "host-a", Busy: true})
	if err != nil {
		b.Fatal(err)
	}
	idleRaw, err := json.Marshal(hub.RemoteBotLiveState{BotID: "bot-1", OriginHost: "host-a", Busy: false})
	if err != nil {
		b.Fatal(err)
	}
	evActive := liveSyncEvent{Type: "bot_status", BotID: "bot-1", Payload: activeRaw, hasActive: true, active: true}
	evIdle := liveSyncEvent{Type: "bot_status", BotID: "bot-1", Payload: idleRaw, hasActive: true, active: false}
	dst := []liveSyncEvent{
		{Type: "turn_chunk", BotID: "bot-other", Payload: json.RawMessage(`{"text":"x"}`)},
		evActive,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			dst = appendLiveSyncEvent(dst, evActive)
		} else {
			dst = appendLiveSyncEvent(dst, evIdle)
		}
		if len(dst) > 2 {
			dst = dst[:2]
		}
	}
}

func BenchmarkPerf20270101eSleepBackoffCanceled_BeforeTimeAfter(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func BenchmarkPerf20270101eSleepBackoffCanceled_AfterSleepWithCtx(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = sleepWithContext(ctx, 250*time.Millisecond)
	}
}

func BenchmarkPerf20270101eMarshalPortablePartial_BeforeJSONMarshal(b *testing.B) {
	defaultHarness := "codex"
	bundle := config.PortableBundle{
		Version:        1,
		SettingsOnly:   true,
		ContentHash:    "sha256:settings-bench-hash",
		UpdatedAt:      "2027-01-01T00:00:00Z",
		SourceHost:     "host-a",
		DefaultHarness: &defaultHarness,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := json.Marshal(bundle)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20270101eMarshalPortablePartial_AfterCacheHit(b *testing.B) {
	defaultHarness := "codex"
	bundle := config.PortableBundle{
		Version:        1,
		SettingsOnly:   true,
		ContentHash:    "sha256:settings-bench-hash",
		UpdatedAt:      "2027-01-01T00:00:00Z",
		SourceHost:     "host-a",
		DefaultHarness: &defaultHarness,
	}
	if _, err := marshalPortablePartialBundle("settings", bundle); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := marshalPortablePartialBundle("settings", bundle)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}
