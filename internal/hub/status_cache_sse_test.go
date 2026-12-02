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
	"unsafe"
)

type statusCacheMockHarness struct {
	kind string
}

func (m *statusCacheMockHarness) Kind() string                                 { return m.kind }
func (m *statusCacheMockHarness) Label() string                                { return m.kind }
func (m *statusCacheMockHarness) Models(_ context.Context) ([]string, error)   { return []string{"m1"}, nil }
func (m *statusCacheMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	sessID := opts.SessionID
	if sessID == "" {
		sessID = "rt-" + opts.Bot.ID
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: sessID,
		Provider:  "mock",
		Model:     opts.Bot.Model,
		Text:      "ack: " + opts.Prompt,
		Usage: harness.Usage{
			CostUSD:     0.01,
			InputTokens: 100,
		},
	}, nil
}
func (m *statusCacheMockHarness) Close() {}

func newStatusCacheTestHub(t *testing.T) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	wsA := filepath.Join(tmp, "workspaces", "alpha")
	wsB := filepath.Join(tmp, "workspaces", "beta")
	if err := os.MkdirAll(wsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsB, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&statusCacheMockHarness{kind: "mock-a"})
	reg.Register(&statusCacheMockHarness{kind: "mock-b"})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: wsA, Harness: "mock-a", Model: "m1"},
			{ID: "beta", Name: "Beta", Workspace: wsB, Harness: "mock-a", Model: "m1"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	return h, store
}

func TestBotStatusCacheInvalidationAccuracy(t *testing.T) {
	t.Parallel()
	h, store := newStatusCacheTestHub(t)

	// 1. Cold read populates both botStats cache and negative-cached latestStages.
	sts, err := h.Status("")
	if err != nil || len(sts) != 2 {
		t.Fatalf("initial Status: len=%d err=%v", len(sts), err)
	}
	if sts[0].Session != nil || sts[0].ArchivedSessions != 0 || sts[0].LatestStage != nil {
		t.Fatalf("unexpected initial alpha status: %+v", sts[0])
	}
	h.botStatsMu.RLock()
	_, alphaCached := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	if !alphaCached {
		t.Fatal("expected alpha stats to be cached after Status()")
	}
	h.stageMu.RLock()
	stageVal, stageNegCached := h.latestStages["alpha"]
	h.stageMu.RUnlock()
	if !stageNegCached || stageVal != nil {
		t.Fatalf("expected alpha nil stage to be negative-cached, got ok=%v val=%v", stageNegCached, stageVal)
	}

	// 2. Send turns -> TurnCount and TotalCostUSD reflect immediately with zero staleness.
	if _, err := h.Send(context.Background(), "alpha", "hello one", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("send 1: %v", err)
	}
	st1, err := h.Status("alpha")
	if err != nil || len(st1) != 1 || st1[0].Session == nil || st1[0].Session.TurnCount != 1 {
		t.Fatalf("expected TurnCount=1 after send 1, got %+v err=%v", st1, err)
	}
	if st1[0].Session.Title != "hello one" {
		t.Fatalf("expected session title 'hello one', got %q", st1[0].Session.Title)
	}

	if _, err := h.Send(context.Background(), "alpha", "hello two", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("send 2: %v", err)
	}
	st2, err := h.Status("alpha")
	if err != nil || st2[0].Session == nil || st2[0].Session.TurnCount != 2 {
		t.Fatalf("expected TurnCount=2 after send 2, got %+v err=%v", st2, err)
	}

	// 3. OpenBotStage overrides negative-cached nil stage immediately.
	if _, err := h.OpenBotStage("alpha", StageOpenPayload{
		Kind:  "browser",
		Title: "Stage",
		URL:   "https://example.com",
	}); err != nil {
		t.Fatalf("OpenBotStage: %v", err)
	}
	stStage, err := h.Status("alpha")
	if err != nil || stStage[0].LatestStage == nil || stStage[0].LatestStage.URL != "https://example.com" {
		t.Fatalf("expected updated LatestStage after OpenBotStage, got %+v err=%v", stStage, err)
	}

	// 4. ResetSession -> Session becomes nil and ArchivedSessions becomes 1.
	if _, existed, err := h.ResetSession("alpha"); err != nil || !existed {
		t.Fatalf("ResetSession: existed=%v err=%v", existed, err)
	}
	stReset, err := h.Status("alpha")
	if err != nil || stReset[0].Session != nil || stReset[0].ArchivedSessions != 1 {
		t.Fatalf("expected nil session and archivedSessions=1 after Reset, got %+v err=%v", stReset, err)
	}

	// 5. Send + RotateSession -> ArchivedSessions becomes 2.
	if _, err := h.Send(context.Background(), "alpha", "before rotate", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("send 3: %v", err)
	}
	rot, err := h.RotateSession("alpha", "handoff summary", false)
	if err != nil || !rot.Rotated {
		t.Fatalf("RotateSession: rot=%+v err=%v", rot, err)
	}
	stRot, err := h.Status("alpha")
	if err != nil || stRot[0].Session != nil || stRot[0].ArchivedSessions != 2 {
		t.Fatalf("expected nil session and archivedSessions=2 after Rotate, got %+v err=%v", stRot, err)
	}

	// 6. Routine upsert + RecordRoutineRun invalidates bot cache entry cleanly.
	_, err = h.UpsertRoutine("alpha", config.ScheduleConfig{
		ID:           "r1",
		Name:         "Daily check",
		EveryMinutes: 60,
		Prompt:       "ping",
	})
	if err != nil {
		t.Fatalf("UpsertRoutine: %v", err)
	}
	h.botStatsMu.RLock()
	_, stillCachedAfterRoutine := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	if stillCachedAfterRoutine {
		t.Fatal("expected alpha botStats cache to be invalidated after UpsertRoutine")
	}
	_, _ = h.Status("alpha")
	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID:       "alpha",
		RoutineID:   "r1",
		RoutineName: "Daily check",
		Status:      "ok",
	}); err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}
	h.botStatsMu.RLock()
	_, stillCachedAfterRun := h.botStats["alpha"]
	h.botStatsMu.RUnlock()
	if stillCachedAfterRun {
		t.Fatal("expected alpha botStats cache to be invalidated after RecordRoutineRun")
	}

	// 7. CreateBot -> UpdateBot harness switch -> DeleteBot cleans up cache & stages.
	created, err := h.CreateBot(CreateBotRequest{
		ID:      "gamma",
		Name:    "Gamma",
		Harness: "mock-a",
		Model:   "m1",
	})
	if err != nil || created.ID != "gamma" {
		t.Fatalf("CreateBot: %+v err=%v", created, err)
	}
	if _, err := h.Send(context.Background(), "gamma", "gamma turn", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("gamma send: %v", err)
	}
	nextH := "mock-b"
	updSt, err := h.UpdateBot("gamma", BotUpdate{Harness: &nextH})
	if err != nil || updSt.Harness != "mock-b" || updSt.Session == nil || updSt.Session.Harness != "mock-b" || updSt.ArchivedSessions != 0 {
		t.Fatalf("expected harness switch to keep logical session active on mock-b, got %+v err=%v", updSt, err)
	}
	if err := h.DeleteBot("gamma"); err != nil {
		t.Fatalf("DeleteBot: %v", err)
	}
	h.botStatsMu.RLock()
	_, gammaCached := h.botStats["gamma"]
	h.botStatsMu.RUnlock()
	if gammaCached {
		t.Fatal("expected deleted bot gamma to be removed from botStats cache")
	}

	// 8. Concurrent Status polls while Send/Reset/InvalidateBotStatusCache mutate beta (race & no stale cache fill).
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
	if err != nil || len(finalBeta) != 1 {
		t.Fatalf("final beta status: %+v err=%v", finalBeta, err)
	}
	wantArchived := store.ArchivedCount("beta")
	_, wantHasActive := store.Get("beta")
	if finalBeta[0].ArchivedSessions != wantArchived || (finalBeta[0].Session != nil) != wantHasActive {
		t.Fatalf("final beta cache diverged from SQLite: got archived=%d hasSession=%v, want archived=%d hasSession=%v",
			finalBeta[0].ArchivedSessions, finalBeta[0].Session != nil, wantArchived, wantHasActive)
	}
}

func TestSubscribeSSESincePreEncodedReuseAndRingWrap(t *testing.T) {
	t.Parallel()
	h, _ := newStatusCacheTestHub(t)

	// 1. Events broadcast before any SSE subscriber connects are lazily encoded once on first replay
	// and shared by pointer across subsequent replay subscribers.
	h.BroadcastEvent("ping", "alpha", map[string]any{"n": 1})
	h.BroadcastEvent("ping", "alpha", map[string]any{"n": 2})

	sub1, ch1, missed1 := h.SubscribeSSESince(0, true)
	defer h.Unsubscribe(sub1)
	if len(missed1) != 2 {
		t.Fatalf("expected 2 missed SSE frames, got %d", len(missed1))
	}

	sub2, ch2, missed2 := h.SubscribeSSESince(0, true)
	defer h.Unsubscribe(sub2)
	if len(missed2) != 2 {
		t.Fatalf("expected 2 missed SSE frames for sub2, got %d", len(missed2))
	}
	for i := range missed1 {
		if len(missed1[i].Wire) == 0 || len(missed2[i].Wire) == 0 {
			t.Fatalf("empty wire frame at index %d", i)
		}
		if unsafe.SliceData(missed1[i].Wire) != unsafe.SliceData(missed2[i].Wire) {
			t.Fatalf("expected replay frame %d to share identical backing []byte across subscribers", i)
		}
		wireStr := string(missed1[i].Wire)
		wantPrefix := fmt.Sprintf("id: %s:%d\nevent: ping\ndata: ", h.Epoch(), missed1[i].Seq)
		if !strings.HasPrefix(wireStr, wantPrefix) || !strings.HasSuffix(wireStr, "\n\n") {
			t.Fatalf("unexpected SSE wire format: got %q, want prefix %q", wireStr, wantPrefix)
		}
		jsonLine := strings.TrimSuffix(strings.SplitN(wireStr, "data: ", 2)[1], "\n\n")
		var decoded Event
		if err := json.Unmarshal([]byte(jsonLine), &decoded); err != nil {
			t.Fatalf("invalid JSON in wire frame: %v (%q)", err, jsonLine)
		}
		if decoded.Seq != missed1[i].Seq || decoded.Type != "ping" || decoded.BotID != "alpha" {
			t.Fatalf("unexpected decoded SSE event: %+v", decoded)
		}
	}

	// 2. Live broadcast with active SSE subscribers encodes once and shares the same []byte pointer.
	h.BroadcastEvent("live_evt", "beta", map[string]any{"ok": true})
	f1 := <-ch1
	f2 := <-ch2
	if f1.Seq != 3 || f2.Seq != 3 {
		t.Fatalf("unexpected live seqs: %d, %d", f1.Seq, f2.Seq)
	}
	if unsafe.SliceData(f1.Wire) != unsafe.SliceData(f2.Wire) {
		t.Fatal("expected live broadcast frame to share identical backing []byte across subscribers")
	}

	// 3. Circular ring wrap-around preserves exact ascending Seq ordering for both SubscribeSince and SubscribeSSESince.
	h.subsMu.Lock()
	h.eventRingCap = 4
	h.eventRing = nil
	h.eventRingHead = 0
	h.eventRingCount = 0
	h.eventSeq = 0
	h.subsMu.Unlock()

	for i := 1; i <= 10; i++ {
		h.BroadcastEvent("wrap", "alpha", map[string]any{"i": i})
	}
	subWrap, _, missedWrap := h.SubscribeSSESince(6, true)
	defer h.Unsubscribe(subWrap)
	if len(missedWrap) != 4 {
		t.Fatalf("expected 4 wrapped replay frames, got %d", len(missedWrap))
	}
	for idx, wantSeq := range []uint64{7, 8, 9, 10} {
		if missedWrap[idx].Seq != wantSeq {
			t.Fatalf("missedWrap[%d].Seq = %d, want %d", idx, missedWrap[idx].Seq, wantSeq)
		}
	}

	subRaw, _, missedRaw := h.SubscribeSince(8, true)
	defer h.Unsubscribe(subRaw)
	if len(missedRaw) != 2 || missedRaw[0].Seq != 9 || missedRaw[1].Seq != 10 {
		t.Fatalf("unexpected wrapped raw SubscribeSince replay: %+v", missedRaw)
	}

	subNone, _, missedNone := h.SubscribeSSESince(10, true)
	defer h.Unsubscribe(subNone)
	if len(missedNone) != 0 {
		t.Fatalf("expected 0 frames when since == latest seq, got %d", len(missedNone))
	}
}

func TestHubEpochUniquenessAndSSECursorParsing(t *testing.T) {
	t.Parallel()
	h1, _ := newStatusCacheTestHub(t)
	h2, _ := newStatusCacheTestHub(t)

	if h1.Epoch() == "" || h2.Epoch() == "" {
		t.Fatalf("expected non-empty hub epochs, got %q and %q", h1.Epoch(), h2.Epoch())
	}
	if h1.Epoch() == h2.Epoch() {
		t.Fatalf("expected distinct epochs for independent hubs, both got %q", h1.Epoch())
	}

	validCases := []struct {
		raw      string
		epoch    string
		seq      uint64
		hasEpoch bool
	}{
		{raw: "0", seq: 0, hasEpoch: false},
		{raw: "42", seq: 42, hasEpoch: false},
		{raw: "  99  ", seq: 99, hasEpoch: false},
		{raw: "ep1:0", epoch: "ep1", seq: 0, hasEpoch: true},
		{raw: "a1b2c3d4:500", epoch: "a1b2c3d4", seq: 500, hasEpoch: true},
	}
	for _, tc := range validCases {
		got, err := ParseSSECursor(tc.raw)
		if err != nil {
			t.Fatalf("ParseSSECursor(%q) unexpected error: %v", tc.raw, err)
		}
		if got.Epoch != tc.epoch || got.Seq != tc.seq || got.HasEpoch != tc.hasEpoch {
			t.Fatalf("ParseSSECursor(%q) = %+v, want epoch=%q seq=%d hasEpoch=%v", tc.raw, got, tc.epoch, tc.seq, tc.hasEpoch)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"abc",
		"-1",
		":5",
		"ep:",
		"ep:abc",
		"ep:1:2",
		"bad epoch:5",
		"bad\nepoch:5",
		strings.Repeat("x", 129) + ":1",
	}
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
	if evType != SSEEventResyncRequired {
		t.Fatalf("expected event %q, got %q (wire=%q)", SSEEventResyncRequired, evType, string(wire))
	}
	var env struct {
		Type    string                `json:"type"`
		Payload ResyncRequiredPayload `json:"payload"`
	}
	if err := json.Unmarshal([]byte(dataLine), &env); err != nil {
		t.Fatalf("unmarshal resync frame %q: %v", dataLine, err)
	}
	if env.Type != SSEEventResyncRequired {
		t.Fatalf("envelope type = %q, want %q", env.Type, SSEEventResyncRequired)
	}
	return id, env.Payload
}

func TestSubscribeSSEWithResumeGapAndEpochDetection(t *testing.T) {
	t.Parallel()
	h, _ := newStatusCacheTestHub(t)
	epoch := h.Epoch()

	// 1. Fresh connect before any events must not emit resync_required.
	subFresh, chFresh, resFresh := h.SubscribeSSEWithResume("")
	defer h.Unsubscribe(subFresh)
	if resFresh.NeedsResync || len(resFresh.Missed) != 0 || resFresh.Epoch != epoch || resFresh.LatestSeq != 0 {
		t.Fatalf("unexpected fresh resume result: %+v", resFresh)
	}

	// Reconnect on epoch:0 when eventSeq == 0 is caught up without resync.
	subZero, _, resZero := h.SubscribeSSEWithResume(FormatSSEEventID(epoch, 0))
	defer h.Unsubscribe(subZero)
	if resZero.NeedsResync || len(resZero.Missed) != 0 {
		t.Fatalf("expected caught-up epoch:0 resume, got %+v", resZero)
	}

	// Emit 4 events and verify live delivery on fresh subscriber.
	for i := 1; i <= 4; i++ {
		h.BroadcastEvent("ping", "alpha", map[string]any{"i": i})
	}
	if f := <-chFresh; f.Seq != 1 || !strings.HasPrefix(string(f.Wire), fmt.Sprintf("id: %s:1\n", epoch)) {
		t.Fatalf("unexpected live frame on fresh sub: seq=%d wire=%q", f.Seq, string(f.Wire))
	}

	// 2. Normal reconnect within ring using both <epoch>:<seq> and legacy <seq>.
	for _, cursor := range []string{FormatSSEEventID(epoch, 2), "2"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		if res.NeedsResync {
			t.Fatalf("cursor %q unexpectedly triggered resync: %+v", cursor, res)
		}
		if len(res.Missed) != 2 || res.Missed[0].Seq != 3 || res.Missed[1].Seq != 4 {
			t.Fatalf("cursor %q missed = %+v, want seqs [3,4]", cursor, res.Missed)
		}
	}

	// 3. Mismatched epoch triggers resync_required(epoch_mismatch) even when seq is in range,
	//    and still streams subsequent live events.
	subMismatch, chMismatch, resMismatch := h.SubscribeSSEWithResume("deadbeef00000000:2")
	defer h.Unsubscribe(subMismatch)
	if !resMismatch.NeedsResync || resMismatch.ResyncReason != ResyncReasonEpochMismatch || len(resMismatch.Missed) != 0 {
		t.Fatalf("expected epoch_mismatch resync without missed frames, got %+v", resMismatch)
	}
	gotID, gotPayload := decodeResyncFrame(t, resMismatch.ResyncFrame.Wire)
	if gotID != FormatSSEEventID(epoch, 4) || gotPayload.Epoch != epoch || gotPayload.LatestSeq != 4 || gotPayload.Reason != ResyncReasonEpochMismatch {
		t.Fatalf("unexpected epoch_mismatch frame: id=%q payload=%+v", gotID, gotPayload)
	}
	h.BroadcastEvent("live_after_mismatch", "alpha", map[string]any{"ok": true})
	if f := <-chMismatch; f.Seq != 5 {
		t.Fatalf("expected live seq 5 after epoch_mismatch resync, got %d", f.Seq)
	}

	// 4. Legacy numeric cursor > current eventSeq (hub restart) triggers epoch_mismatch.
	subFuture, _, resFuture := h.SubscribeSSEWithResume("500")
	defer h.Unsubscribe(subFuture)
	if !resFuture.NeedsResync || resFuture.ResyncReason != ResyncReasonEpochMismatch || len(resFuture.Missed) != 0 {
		t.Fatalf("expected epoch_mismatch for legacy cursor > latestSeq, got %+v", resFuture)
	}
	_, futurePayload := decodeResyncFrame(t, resFuture.ResyncFrame.Wire)
	if futurePayload.LatestSeq != 5 || futurePayload.Reason != ResyncReasonEpochMismatch {
		t.Fatalf("unexpected legacy restart payload: %+v", futurePayload)
	}

	// 5. Malformed non-empty cursor triggers epoch_mismatch rather than silently ignoring.
	subBad, _, resBad := h.SubscribeSSEWithResume("unparseable-foreign-id")
	defer h.Unsubscribe(subBad)
	if !resBad.NeedsResync || resBad.ResyncReason != ResyncReasonEpochMismatch {
		t.Fatalf("expected epoch_mismatch for malformed cursor, got %+v", resBad)
	}

	// 6. Ring eviction detection (ring cap 4, broadcast 10 -> ring holds [7,8,9,10]).
	h.subsMu.Lock()
	h.eventRingCap = 4
	h.eventRing = nil
	h.eventRingHead = 0
	h.eventRingCount = 0
	h.eventSeq = 0
	h.subsMu.Unlock()

	for i := 1; i <= 10; i++ {
		h.BroadcastEvent("wrap", "alpha", map[string]any{"i": i})
	}

	// Exact boundary since == oldestSeq - 1 (6) replays [7,8,9,10] without resync.
	for _, cursor := range []string{FormatSSEEventID(epoch, 6), "6"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		if res.NeedsResync || len(res.Missed) != 4 || res.Missed[0].Seq != 7 || res.Missed[3].Seq != 10 {
			t.Fatalf("cursor %q expected exact replay [7..10] without resync, got needsResync=%v len=%d", cursor, res.NeedsResync, len(res.Missed))
		}
	}

	// Evicted cursors (5, 0) trigger ring_evicted and still stream live seq 11 afterward.
	for _, cursor := range []string{FormatSSEEventID(epoch, 5), "5", FormatSSEEventID(epoch, 0), "0"} {
		sub, _, res := h.SubscribeSSEWithResume(cursor)
		h.Unsubscribe(sub)
		if !res.NeedsResync || res.ResyncReason != ResyncReasonRingEvicted || len(res.Missed) != 0 {
			t.Fatalf("cursor %q expected ring_evicted resync, got %+v", cursor, res)
		}
		evID, evPayload := decodeResyncFrame(t, res.ResyncFrame.Wire)
		if evID != FormatSSEEventID(epoch, 10) || evPayload.Epoch != epoch || evPayload.LatestSeq != 10 || evPayload.Reason != ResyncReasonRingEvicted {
			t.Fatalf("cursor %q unexpected resync frame: id=%q payload=%+v", cursor, evID, evPayload)
		}
	}
	subEvictLive, chEvictLive, resEvictLive := h.SubscribeSSEWithResume(FormatSSEEventID(epoch, 5))
	defer h.Unsubscribe(subEvictLive)
	if !resEvictLive.NeedsResync || resEvictLive.ResyncReason != ResyncReasonRingEvicted {
		t.Fatalf("expected ring_evicted before live broadcast, got %+v", resEvictLive)
	}
	h.BroadcastEvent("after_evict", "alpha", map[string]any{"i": 11})
	if f := <-chEvictLive; f.Seq != 11 {
		t.Fatalf("expected live seq 11 after ring_evicted, got %d", f.Seq)
	}
}
