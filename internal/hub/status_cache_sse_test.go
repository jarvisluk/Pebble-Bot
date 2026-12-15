package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

type statusCacheMockHarness struct {
	kind string
}

func (m *statusCacheMockHarness) Kind() string  { return m.kind }
func (m *statusCacheMockHarness) Label() string { return m.kind }
func (m *statusCacheMockHarness) Models(_ context.Context) ([]string, error) {
	return []string{"m1"}, nil
}
func (m *statusCacheMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	sessID := opts.SessionID
	tbIf(sessID == "", func() { sessID = "rt-" + opts.Bot.ID })
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sessID, Provider: "mock", Model: opts.Bot.Model, Text: "ack: " + opts.Prompt, Usage: harness.Usage{CostUSD: 0.01, InputTokens: 100}}, nil
}
func (m *statusCacheMockHarness) Close() {}
func newStatusCacheTestHub(t *testing.T) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	wsA, wsB := filepath.Join(tmp, "workspaces", "alpha"), filepath.Join(tmp, "workspaces", "beta")
	tbMust(t, os.MkdirAll(wsA, 0o755))
	tbMust(t, os.MkdirAll(wsB, 0o755))
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t), harness.NewRegistry()
	reg.Register(&statusCacheMockHarness{kind: "mock-a"})
	reg.Register(&statusCacheMockHarness{kind: "mock-b"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: wsA, Harness: "mock-a", Model: "m1"}, {ID: "beta", Name: "Beta", Workspace: wsB, Harness: "mock-a", Model: "m1"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	return h, store
}
func TestBotStatusCacheInvalidationAccuracy(t *testing.T) {
	t.Parallel()
	h, store := newStatusCacheTestHub(t)
	sts, err := h.Status("")
	tbFailIf(t, err != nil || len(sts) != 2, "initial Status: len=%d err=%v", len(sts), err)
	tbFailIf(t, sts[0].Session != nil || sts[0].ArchivedSessions != 0 || sts[0].LatestStage != nil, "unexpected initial alpha status: %+v", sts[0])
	h.botStatsMu.RLock()
	_, alphaCached := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	tbFailNowIf(t, !alphaCached, "expected alpha stats to be cached after Status()")
	h.stageMu.RLock()
	stageVal, stageNegCached := h.latestStages["alpha"]
	h.stageMu.RUnlock()
	tbFailIf(t, !stageNegCached || stageVal != nil, "expected alpha nil stage to be negative-cached, got ok=%v val=%v", stageNegCached, stageVal)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "alpha", "hello one", SendOptions{Source: "web"})), "send 1: %v")
	st1, err := h.Status("alpha")
	tbFailIf(t, err != nil || len(st1) != 1 || st1[0].Session == nil || st1[0].Session.TurnCount != 1, "expected TurnCount=1 after send 1, got %+v err=%v", st1, err)
	tbFailIf(t, st1[0].Session.Title != "hello one", "expected session title 'hello one', got %q", st1[0].Session.Title)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "alpha", "hello two", SendOptions{Source: "web"})), "send 2: %v")
	st2, err := h.Status("alpha")
	tbFailIf(t, err != nil || st2[0].Session == nil || st2[0].Session.TurnCount != 2, "expected TurnCount=2 after send 2, got %+v err=%v", st2, err)
	tbMustf(t, tbDrop1(h.OpenBotStage("alpha", StageOpenPayload{Kind: "browser", Title: "Stage", URL: "https://example.com"})), "OpenBotStage: %v")
	stStage, err := h.Status("alpha")
	tbFailIf(t, err != nil || stStage[0].LatestStage == nil || stStage[0].LatestStage.URL != "https://example.com", "expected updated LatestStage after OpenBotStage, got %+v err=%v", stStage, err)
	if _, existed, err := h.ResetSession("alpha"); err != nil || !existed {
		t.Fatalf("ResetSession: existed=%v err=%v", existed, err)
	}
	stReset, err := h.Status("alpha")
	tbFailIf(t, err != nil || stReset[0].Session != nil || stReset[0].ArchivedSessions != 1, "expected nil session and archivedSessions=1 after Reset, got %+v err=%v", stReset, err)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "alpha", "before rotate", SendOptions{Source: "web"})), "send 3: %v")
	rot, err := h.RotateSession("alpha", "handoff summary", false)
	tbFailIf(t, err != nil || !rot.Rotated, "RotateSession: rot=%+v err=%v", rot, err)
	stRot, err := h.Status("alpha")
	tbFailIf(t, err != nil || stRot[0].Session != nil || stRot[0].ArchivedSessions != 2, "expected nil session and archivedSessions=2 after Rotate, got %+v err=%v", stRot, err)
	_, err = h.UpsertRoutine("alpha", config.ScheduleConfig{ID: "r1", Name: "Daily check", EveryMinutes: 60, Prompt: "ping"})
	tbFailIf(t, err != nil, "UpsertRoutine: %v", err)
	h.botStatsMu.RLock()
	_, stillCachedAfterRoutine := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	tbFailNowIf(t, stillCachedAfterRoutine, "expected alpha botStats cache to be invalidated after UpsertRoutine")
	_, _ = h.Status("alpha")
	tbMustf(t, tbDrop1(h.RecordRoutineRun(state.RoutineRun{BotID: "alpha", RoutineID: "r1", RoutineName: "Daily check", Status: "ok"})), "RecordRoutineRun: %v")
	h.botStatsMu.RLock()
	_, stillCachedAfterRun := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	tbFailNowIf(t, stillCachedAfterRun, "expected alpha botStats cache to be invalidated after RecordRoutineRun")
	created, err := h.CreateBot(CreateBotRequest{ID: "gamma", Name: "Gamma", Harness: "mock-a", Model: "m1"})
	tbFailIf(t, err != nil || created.ID != "gamma", "CreateBot: %+v err=%v", created, err)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "gamma", "gamma turn", SendOptions{Source: "web"})), "gamma send: %v")
	nextH := "mock-b"
	updSt, err := h.UpdateBot("gamma", BotUpdate{Harness: &nextH})
	tbFailIf(t, err != nil || updSt.Harness != "mock-b" || updSt.Session == nil || updSt.Session.Harness != "mock-b" || updSt.ArchivedSessions != 0, "expected harness switch to keep logical session active on mock-b, got %+v err=%v", updSt, err)
	tbMustf(t, h.DeleteBot("gamma"), "DeleteBot: %v")
	h.botStatsMu.RLock()
	_, gammaCached := h.botStats["gamma"]
	h.botStatsMu.RUnlock()
	tbFailNowIf(t, gammaCached, "expected deleted bot gamma to be removed from botStats cache")
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				_, _ = h.Status("")
			}
		}()
	}
	for i := range 6 {
		if _, err := h.Send(context.Background(), "beta", fmt.Sprintf("concurrent %d", i), SendOptions{Source: "web"}); err != nil {
			t.Fatalf("concurrent send %d: %v", i, err)
		}
		if i%2 == 1 {
			if _, _, err := h.ResetSession("beta"); err != nil {
				t.Fatalf("concurrent reset %d: %v", i, err)
			}
		}
	}
	wg.Wait()
	finalBeta, err := h.Status("beta")
	tbFailIf(t, err != nil || len(finalBeta) != 1, "final beta status: %+v err=%v", finalBeta, err)
	wantArchived := store.ArchivedCount("beta")
	if _, wantHasActive := store.Get("beta"); finalBeta[0].ArchivedSessions != wantArchived || (finalBeta[0].Session != nil) != wantHasActive {
		t.Fatalf("final beta cache diverged from SQLite: got archived=%d hasSession=%v, want archived=%d hasSession=%v", finalBeta[0].ArchivedSessions, finalBeta[0].Session != nil, wantArchived, wantHasActive)
	}
}
func TestSubscribeSSESincePreEncodedReuseAndRingWrap(t *testing.T) {
	t.Parallel()
	h, _ := newStatusCacheTestHub(t)
	h.BroadcastEvent("ping", "alpha", map[string]any{"n": 1})
	h.BroadcastEvent("ping", "alpha", map[string]any{"n": 2})
	sub1, ch1, missed1 := h.SubscribeSSESince(0, true)
	defer h.Unsubscribe(sub1)
	tbFailIf(t, len(missed1) != 2, "expected 2 missed SSE frames, got %d", len(missed1))
	sub2, ch2, missed2 := h.SubscribeSSESince(0, true)
	defer h.Unsubscribe(sub2)
	tbFailIf(t, len(missed2) != 2, "expected 2 missed SSE frames for sub2, got %d", len(missed2))
	for i := range missed1 {
		tbFailIf(t, len(missed1[i].Wire) == 0 || len(missed2[i].Wire) == 0, "empty wire frame at index %d", i)
		tbFailIf(t, unsafe.SliceData(missed1[i].Wire) != unsafe.SliceData(missed2[i].Wire), "expected replay frame %d to share identical backing []byte across subscribers", i)
		wireStr, wantPrefix := string(missed1[i].Wire), fmt.Sprintf("id: %s:%d\nevent: ping\ndata: ", h.Epoch(), missed1[i].Seq)
		tbFailIf(t, !strings.HasPrefix(wireStr, wantPrefix) || !strings.HasSuffix(wireStr, "\n\n"), "unexpected SSE wire format: got %q, want prefix %q", wireStr, wantPrefix)
		jsonLine := strings.TrimSuffix(strings.SplitN(wireStr, "data: ", 2)[1], "\n\n")
		var decoded Event
		if err := json.Unmarshal([]byte(jsonLine), &decoded); err != nil {
			t.Fatalf("invalid JSON in wire frame: %v (%q)", err, jsonLine)
		}
		tbFailIf(t, decoded.Seq != missed1[i].Seq || decoded.Type != "ping" || decoded.BotID != "alpha", "unexpected decoded SSE event: %+v", decoded)
	}
	h.BroadcastEvent("live_evt", "beta", map[string]any{"ok": true})
	f1, f2 := <-ch1, <-ch2
	tbLazyF(t, f1.Seq != 3 || f2.Seq != 3, "unexpected live seqs: %d, %d", func() []any { return []any{f1.Seq, f2.Seq} })
	tbFailNowIf(t, unsafe.SliceData(f1.Wire) != unsafe.SliceData(f2.Wire), "expected live broadcast frame to share identical backing []byte across subscribers")
	h.subsMu.Lock()
	h.eventRingCap, h.eventRing, h.eventRingHead, h.eventRingCount, h.eventSeq = 4, nil, 0, 0, 0
	h.subsMu.Unlock()
	for i := 1; i <= 10; i++ {
		h.BroadcastEvent("wrap", "alpha", map[string]any{"i": i})
	}
	subWrap, _, missedWrap := h.SubscribeSSESince(6, true)
	defer h.Unsubscribe(subWrap)
	tbFailIf(t, len(missedWrap) != 4, "expected 4 wrapped replay frames, got %d", len(missedWrap))
	for idx, wantSeq := range []uint64{7, 8, 9, 10} {
		tbFailIf(t, missedWrap[idx].Seq != wantSeq, "missedWrap[%d].Seq = %d, want %d", idx, missedWrap[idx].Seq, wantSeq)
	}
	subRaw, _, missedRaw := h.SubscribeSince(8, true)
	defer h.Unsubscribe(subRaw)
	tbFailIf(t, len(missedRaw) != 2 || missedRaw[0].Seq != 9 || missedRaw[1].Seq != 10, "unexpected wrapped raw SubscribeSince replay: %+v", missedRaw)
	subNone, _, missedNone := h.SubscribeSSESince(10, true)
	defer h.Unsubscribe(subNone)
	tbFailIf(t, len(missedNone) != 0, "expected 0 frames when since == latest seq, got %d", len(missedNone))
}
func TestHubEpochUniquenessAndSSECursorParsing(t *testing.T) {
	t.Parallel()
	h1, _ := newStatusCacheTestHub(t)
	h2, _ := newStatusCacheTestHub(t)
	tbLazyF(t, h1.Epoch() == "" || h2.Epoch() == "", "expected non-empty hub epochs, got %q and %q", func() []any { return []any{h1.Epoch(), h2.Epoch()} })
	tbLazyF(t, h1.Epoch() == h2.Epoch(), "expected distinct epochs for independent hubs, both got %q", func() []any { return []any{h1.Epoch()} })
	validCases := []struct {
		raw, epoch string
		seq        uint64
		hasEpoch   bool
	}{{raw: "0", seq: 0, hasEpoch: false}, {raw: "42", seq: 42, hasEpoch: false}, {raw: "  99  ", seq: 99, hasEpoch: false}, {raw: "ep1:0", epoch: "ep1", seq: 0, hasEpoch: true}, {raw: "a1b2c3d4:500", epoch: "a1b2c3d4", seq: 500, hasEpoch: true}}
	for _, tc := range validCases {
		got, err := ParseSSECursor(tc.raw)
		tbLazyF(t, err != nil, "ParseSSECursor(%q) unexpected error: %v", func() []any { return []any{tc.raw, err} })
		tbFailIf(t, got.Epoch != tc.epoch || got.Seq != tc.seq || got.HasEpoch != tc.hasEpoch, "ParseSSECursor(%q) = %+v, want epoch=%q seq=%d hasEpoch=%v", tc.raw, got, tc.epoch, tc.seq, tc.hasEpoch)
	}
	invalidCases := []string{"", "   ", "abc", "-1", ":5", "ep:", "ep:abc", "ep:1:2", "bad epoch:5", "bad\nepoch:5", strings.Repeat("x", 129) + ":1"}
	for _, raw := range invalidCases {
		if got, err := ParseSSECursor(raw); err == nil {
			t.Fatalf("ParseSSECursor(%q) succeeded with %+v, want error", raw, got)
		}
	}
}
func decodeResyncFrame(t *testing.T, wire []byte) (string, ResyncRequiredPayload) {
	t.Helper()
	var id, evType, dataLine string
	for _, line := range strings.Split(string(wire), "\n") {
		switch {
		case strings.HasPrefix(line, "id: "):
			id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			evType = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			dataLine = strings.TrimPrefix(line, "data: ")
		}
	}
	tbFailIf(t, evType != SSEEventResyncRequired, "expected event %q, got %q (wire=%q)", SSEEventResyncRequired, evType, string(wire))
	var env struct {
		Type    string                `json:"type"`
		Payload ResyncRequiredPayload `json:"payload"`
	}
	tbMustf(t, json.Unmarshal([]byte(dataLine), &env), "unmarshal resync frame %q: %v", dataLine)
	tbFailIf(t, env.Type != SSEEventResyncRequired, "envelope type = %q, want %q", env.Type, SSEEventResyncRequired)
	return id, env.Payload
}
func TestSubscribeSSEWithResumeGapAndEpochDetection(t *testing.T) {
	t.Parallel()
	h, _ := newStatusCacheTestHub(t)
	epoch := h.Epoch()
	subFresh, chFresh, resFresh := h.SubscribeSSEWithResume("")
	defer h.Unsubscribe(subFresh)
	tbFailIf(t, resFresh.NeedsResync || len(resFresh.Missed) != 0 || resFresh.Epoch != epoch || resFresh.LatestSeq != 0, "unexpected fresh resume result: %+v", resFresh)
	subZero, _, resZero := h.SubscribeSSEWithResume(FormatSSEEventID(epoch, 0))
	defer h.Unsubscribe(subZero)
	tbFailIf(t, resZero.NeedsResync || len(resZero.Missed) != 0, "expected caught-up epoch:0 resume, got %+v", resZero)
	for i := 1; i <= 4; i++ {
		h.BroadcastEvent("ping", "alpha", map[string]any{"i": i})
	}
	if f := <-chFresh; f.Seq != 1 || !strings.HasPrefix(string(f.Wire), fmt.Sprintf("id: %s:1\n", epoch)) {
		t.Fatalf("unexpected live frame on fresh sub: seq=%d wire=%q", f.Seq, string(f.Wire))
	}
	for _, cursor := range []string{FormatSSEEventID(epoch, 2), "2"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		tbFailIf(t, res.NeedsResync, "cursor %q unexpectedly triggered resync: %+v", cursor, res)
		tbLazyF(t, len(res.Missed) != 2 || res.Missed[0].Seq != 3 || res.Missed[1].Seq != 4, "cursor %q missed = %+v, want seqs [3,4]", func() []any { return []any{cursor, res.Missed} })
	}
	subMismatch, chMismatch, resMismatch := h.SubscribeSSEWithResume("deadbeef00000000:2")
	defer h.Unsubscribe(subMismatch)
	tbFailIf(t, !resMismatch.NeedsResync || resMismatch.ResyncReason != ResyncReasonEpochMismatch || len(resMismatch.Missed) != 0, "expected epoch_mismatch resync without missed frames, got %+v", resMismatch)
	gotID, gotPayload := decodeResyncFrame(t, resMismatch.ResyncFrame.Wire)
	tbFailIf(t, gotID != FormatSSEEventID(epoch, 4) || gotPayload.Epoch != epoch || gotPayload.LatestSeq != 4 || gotPayload.Reason != ResyncReasonEpochMismatch, "unexpected epoch_mismatch frame: id=%q payload=%+v", gotID, gotPayload)
	h.BroadcastEvent("live_after_mismatch", "alpha", map[string]any{"ok": true})
	if f := <-chMismatch; f.Seq != 5 {
		t.Fatalf("expected live seq 5 after epoch_mismatch resync, got %d", f.Seq)
	}
	subFuture, _, resFuture := h.SubscribeSSEWithResume("500")
	defer h.Unsubscribe(subFuture)
	tbFailIf(t, !resFuture.NeedsResync || resFuture.ResyncReason != ResyncReasonEpochMismatch || len(resFuture.Missed) != 0, "expected epoch_mismatch for legacy cursor > latestSeq, got %+v", resFuture)
	_, futurePayload := decodeResyncFrame(t, resFuture.ResyncFrame.Wire)
	tbFailIf(t, futurePayload.LatestSeq != 5 || futurePayload.Reason != ResyncReasonEpochMismatch, "unexpected legacy restart payload: %+v", futurePayload)
	subBad, _, resBad := h.SubscribeSSEWithResume("unparseable-foreign-id")
	defer h.Unsubscribe(subBad)
	tbFailIf(t, !resBad.NeedsResync || resBad.ResyncReason != ResyncReasonEpochMismatch, "expected epoch_mismatch for malformed cursor, got %+v", resBad)
	h.subsMu.Lock()
	h.eventRingCap, h.eventRing, h.eventRingHead, h.eventRingCount, h.eventSeq = 4, nil, 0, 0, 0
	h.subsMu.Unlock()
	for i := 1; i <= 10; i++ {
		h.BroadcastEvent("wrap", "alpha", map[string]any{"i": i})
	}
	for _, cursor := range []string{FormatSSEEventID(epoch, 6), "6"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		tbLazyF(t, res.NeedsResync || len(res.Missed) != 4 || res.Missed[0].Seq != 7 || res.Missed[3].Seq != 10, "cursor %q expected exact replay [7..10] without resync, got needsResync=%v len=%d", func() []any { return []any{cursor, res.NeedsResync, len(res.Missed)} })
	}
	for _, cursor := range []string{FormatSSEEventID(epoch, 5), "5", FormatSSEEventID(epoch, 0), "0"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		tbFailIf(t, !res.NeedsResync || res.ResyncReason != ResyncReasonRingEvicted || len(res.Missed) != 0, "cursor %q expected ring_evicted resync, got %+v", cursor, res)
		evID, evPayload := decodeResyncFrame(t, res.ResyncFrame.Wire)
		tbFailIf(t, evID != FormatSSEEventID(epoch, 10) || evPayload.Epoch != epoch || evPayload.LatestSeq != 10 || evPayload.Reason != ResyncReasonRingEvicted, "cursor %q unexpected resync frame: id=%q payload=%+v", cursor, evID, evPayload)
	}
	subEvictLive, chEvictLive, resEvictLive := h.SubscribeSSEWithResume(FormatSSEEventID(epoch, 5))
	defer h.Unsubscribe(subEvictLive)
	tbFailIf(t, !resEvictLive.NeedsResync || resEvictLive.ResyncReason != ResyncReasonRingEvicted, "expected ring_evicted before live broadcast, got %+v", resEvictLive)
	h.BroadcastEvent("after_evict", "alpha", map[string]any{"i": 11})
	if f := <-chEvictLive; f.Seq != 11 {
		t.Fatalf("expected live seq 11 after ring_evicted, got %d", f.Seq)
	}
}
func TestSubscribeSSEWithResumeSlowConsumerEvictsAndClosesDropped(t *testing.T) {
	t.Parallel()
	h, _ := newStatusCacheTestHub(t)
	h.subsMu.Lock()
	h.sseSubCap = 4
	h.subsMu.Unlock()
	subID, ch, res := h.SubscribeSSEWithResume("")
	tbFailNowIf(t, res.Dropped == nil, "expected non-nil Dropped channel")
	for i := 1; i <= 5; i++ {
		h.BroadcastEvent("flood", "alpha", map[string]any{"i": i})
	}
	select {
	case <-res.Dropped:
	case <-time.After(time.Second):
		t.Fatal("expected Dropped channel to close when subscriber buffer overflowed")
	}
	h.subsMu.Lock()
	_, stillRegistered := h.sseSubs[subID]
	h.subsMu.Unlock()
	tbFailNowIf(t, stillRegistered, "expected evicted subscriber to be removed from sseSubs")
	drained := 0
	for range ch {
		drained++
	}
	tbFailIf(t, drained != 4, "expected 4 buffered frames before close, got %d", drained)
	h.Unsubscribe(subID)
	wire := h.ResyncFrameNow(ResyncReasonSlowConsumer)
	tbFailNowIf(t, len(wire) == 0, "expected non-empty ResyncFrameNow output")
	gotID, payload := decodeResyncFrame(t, wire)
	tbFailIf(t, gotID != FormatSSEEventID(h.Epoch(), 5) || payload.LatestSeq != 5 || payload.Reason != ResyncReasonSlowConsumer, "unexpected slow_consumer resync frame: id=%q payload=%+v", gotID, payload)
}
