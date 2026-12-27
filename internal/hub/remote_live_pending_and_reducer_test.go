package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRemotePendingStoreGenericLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	var secStore remotePendingStore[PendingSecretRequest]
	changed := secStore.applyLocked("node-a", []PendingSecretRequest{
		{ID: "", BotID: "alpha", Label: "invalid"},
		{ID: "sec-1", BotID: "alpha", Label: "Token 1", CreatedAt: "2026-12-27T12:00:01Z"},
		{ID: "sec-2", BotID: "beta", Label: "Token 2", CreatedAt: "2026-12-27T12:00:02Z"},
	}, now, 30*time.Second, secretPendingSpec)
	if !changed {
		t.Fatal("expected initial applyLocked to report changed=true")
	}
	if secStore.applyLocked("node-a", []PendingSecretRequest{
		{ID: "sec-1", BotID: "alpha", Label: "Token 1", CreatedAt: "2026-12-27T12:00:01Z"},
		{ID: "sec-2", BotID: "beta", Label: "Token 2", CreatedAt: "2026-12-27T12:00:02Z"},
	}, now.Add(time.Second), 30*time.Second, secretPendingSpec) {
		t.Fatal("expected identical re-apply to report changed=false")
	}
	if origin, ok := secStore.lookupOriginLocked("sec-1", now.Add(2*time.Second), secretPendingSpec); !ok || origin != "node-a" {
		t.Fatalf("lookupOriginLocked(sec-1) = (%q, %v), want (node-a, true)", origin, ok)
	}
	mergedAlpha, added := secStore.mergeLocked([]PendingSecretRequest{{ID: "sec-local", BotID: "alpha", CreatedAt: "2026-12-27T12:00:00Z"}}, "alpha", now.Add(2*time.Second), secretPendingSpec)
	if !added || len(mergedAlpha) != 2 || mergedAlpha[1].ID != "sec-1" {
		t.Fatalf("unexpected filtered merge for alpha: added=%v items=%+v", added, mergedAlpha)
	}
	if !secStore.removeLocked("sec-1", secretPendingSpec) {
		t.Fatal("expected removeLocked(sec-1) to return true")
	}
	if _, ok := secStore.lookupOriginLocked("sec-1", now.Add(2*time.Second), secretPendingSpec); ok {
		t.Fatal("expected sec-1 to be removed")
	}
	reaped, reapChanged := secStore.reapExpiredLocked(now.Add(40 * time.Second))
	if reaped != 1 || !reapChanged || secStore.lenLocked() != 0 {
		t.Fatalf("expected 1 reaped origin, got reaped=%d changed=%v len=%d", reaped, reapChanged, secStore.lenLocked())
	}

	// Verify removeAll semantics for takeovers (removes by botID across origins).
	var tkStore remotePendingStore[desktop.TakeoverRequest]
	tkStore.applyLocked("node-a", []desktop.TakeoverRequest{
		{ID: "tk-1", BotID: "alpha", Target: "local", CreatedAt: "2026-12-27T12:00:01Z"},
		{ID: "tk-2", BotID: "alpha", Target: "slot-1", CreatedAt: "2026-12-27T12:00:02Z"},
	}, now, 30*time.Second, takeoverPendingSpec)
	if !tkStore.removeLocked("alpha", takeoverPendingSpec) || tkStore.lenLocked() != 0 {
		t.Fatalf("expected removeAll for botID alpha to clear both takeovers, len=%d", tkStore.lenLocked())
	}
}

func TestLiveTurnReducerOrderAndInterimOrderParity(t *testing.T) {
	t.Parallel()
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })
	startedMs := baseNow.UnixMilli()

	// Apply via direct LiveTurnStatus reducer.
	direct := &LiveTurnStatus{TurnID: "sess-ord:1:100", SessionID: "sess-ord", Turn: 1, StartedAt: startedMs, AfterMessageID: "msg-u1"}
	toolDelta := LiveToolUseDelta{
		BotID:          "alpha",
		Tool:           "read_file",
		TurnID:         "sess-ord:1:100",
		SessionID:      "sess-ord",
		Turn:           1,
		Seq:            1,
		Order:          2,
		CreatedAt:      startedMs + 10,
		StartedAt:      startedMs,
		AfterMessageID: "msg-u1",
		Tools:          []string{"read_file"},
		ToolCount:      1,
		SegmentSeq:     1,
		InterimOrder:   1,
		InterimKind:    "thought",
		InterimText:    "planning",
		Segments:       []LiveTurnSegment{{Seq: 1, Order: 1, Kind: "thought", Text: "planning", CreatedAt: startedMs}},
	}
	direct.ApplyToolUseDelta(toolDelta, startedMs+10)

	chunkDelta := LiveTurnChunkDelta{
		BotID:          "alpha",
		TurnID:         "sess-ord:1:100",
		SessionID:      "sess-ord",
		Turn:           1,
		Chunk:          "final answer",
		StartedAt:      startedMs,
		AfterMessageID: "msg-u1",
		SegmentSeq:     2,
		InterimOrder:   3,
		InterimKind:    "prose",
		InterimText:    "final answer",
	}
	direct.ApplyTurnChunkDelta(chunkDelta)

	planDelta := LiveTurnPlanDelta{
		BotID:          "alpha",
		TurnID:         "sess-ord:1:100",
		SessionID:      "sess-ord",
		Turn:           1,
		StartedAt:      startedMs,
		AfterMessageID: "msg-u1",
		Plan:           &LiveTurnPlan{Done: 2, Total: 3, Current: "Verify"},
	}
	direct.ApplyTurnPlanDelta(planDelta)

	// Apply the exact same payloads through ApplyRemoteLiveEvent.
	rawTool, _ := json.Marshal(toolDelta)
	rawChunk, _ := json.Marshal(chunkDelta)
	rawPlan, _ := json.Marshal(planDelta)
	h.ApplyRemoteLiveEvent("node-a", "tool_use", "alpha", rawTool)
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", rawChunk)
	h.ApplyRemoteLiveEvent("node-a", "turn_plan", "alpha", rawPlan)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].LiveTurn == nil {
		t.Fatalf("Status(alpha) failed: err=%v sts=%+v", err, sts)
	}
	got := sts[0].LiveTurn
	if got.InterimOrder != 3 || direct.InterimOrder != 3 {
		t.Fatalf("expected InterimOrder=3, got remote=%d direct=%d", got.InterimOrder, direct.InterimOrder)
	}
	if len(got.Steps) != 1 || got.Steps[0].Order != 2 || direct.Steps[0].Order != 2 {
		t.Fatalf("expected step Order=2, got remote=%+v direct=%+v", got.Steps, direct.Steps)
	}
	if len(got.Segments) != 1 || got.Segments[0].Order != 1 {
		t.Fatalf("expected segment Order=1, got %+v", got.Segments)
	}
	if got.Text != direct.Text || got.InterimText != direct.InterimText || got.AfterMessageID != "msg-u1" {
		t.Fatalf("parity mismatch: remote=%+v direct=%+v", got, direct)
	}

	// Verify MergeMonotonicFrom preserves Order and InterimOrder when incoming snapshot omits them.
	incoming := &LiveTurnStatus{
		TurnID:     "sess-ord:1:100",
		SessionID:  "sess-ord",
		Turn:       1,
		SegmentSeq: 2,
		Steps:      []LiveTurnStep{{Seq: 1, Kind: "tool", Tool: "read_file"}},
		Segments:   []LiveTurnSegment{{Seq: 1, Kind: "thought", Text: "planning"}},
	}
	incoming.MergeMonotonicFrom(direct)
	if incoming.InterimOrder != 3 || incoming.Steps[0].Order != 2 || incoming.Segments[0].Order != 1 || incoming.AfterMessageID != "msg-u1" {
		t.Fatalf("MergeMonotonicFrom lost order/anchor fields: %+v", incoming)
	}
}

func TestLiveTurnOver64KBSlidingTailAndUTF8Boundary(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-64k", 1, h.now())

	// Emit a tool step first so post-tool prose flows through finalizeTurnTexts as well.
	h.emitLiveToolStep(lane, "alpha", "read_file")

	// Stream > 80KB of multi-byte UTF-8 text plus a unique tail sentinel.
	block := strings.Repeat("中文流式测试块", 100) // ~2100 bytes each
	for i := 0; i < 42; i++ {
		h.liveAppendText(lane, block)
	}
	const tailSentinel = "TAIL_SENTINEL_END_999"
	h.liveAppendText(lane, tailSentinel)

	snap := lane.liveTurnSnapshot()
	if snap == nil {
		t.Fatal("expected non-nil liveTurnSnapshot")
	}
	if len(snap.Text) > liveTextMaxBytes || len(snap.InterimText) > liveProseMaxBytes {
		t.Fatalf("expected capped live buffers, got text=%d interim=%d", len(snap.Text), len(snap.InterimText))
	}
	if !utf8.ValidString(snap.Text) || !utf8.ValidString(snap.InterimText) {
		t.Fatal("expected valid UTF-8 after sliding tail truncation")
	}
	if !strings.HasSuffix(snap.Text, tailSentinel) {
		t.Fatalf("expected live Text tail to include %q, tail=%q", tailSentinel, snap.Text[max(0, len(snap.Text)-40):])
	}
	if !strings.HasSuffix(snap.InterimText, tailSentinel) {
		t.Fatalf("expected live InterimText tail to include %q, tail=%q", tailSentinel, snap.InterimText[max(0, len(snap.InterimText)-40):])
	}
	finalText, _ := snap.finalizeTurnTexts("")
	if len(finalText) <= liveTextMaxBytes || !strings.HasSuffix(finalText, tailSentinel) {
		t.Fatalf("expected finalizeTurnTexts to preserve full untruncated prose (>64KB), len=%d", len(finalText))
	}
	h.endLiveTurn(lane)
}

func TestStartLiveTurnAutoAfterMessageIDAndOverride(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	saved := h.appendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "user",
		From:  "web",
		Text:  "anchor me",
	})
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-anchor", 1, h.now())
	snap := lane.liveTurnSnapshot()
	if snap == nil || snap.AfterMessageID != saved.ID {
		t.Fatalf("expected startLiveTurn AfterMessageID=%q, got %+v", saved.ID, snap)
	}
	h.SetLiveTurnAfterMessageID(lane, "msg_override_1")
	snap2 := lane.liveTurnSnapshot()
	if snap2 == nil || snap2.AfterMessageID != "msg_override_1" {
		t.Fatalf("expected overridden AfterMessageID=msg_override_1, got %+v", snap2)
	}
	h.endLiveTurn(lane)
}

func TestTurnPipelineSetsLiveTurnAfterMessageIDFromUserMsg(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{emitted: make(chan struct{}), release: make(chan struct{})}
	h := newLiveTurnTestHub(t, m)
	userMsg := h.appendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "user",
		From:  "web",
		Text:  "trigger turn",
	})
	laterMsg := h.appendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "system",
		From:  "system",
		Text:  "later system note",
	})
	if laterMsg.ID == userMsg.ID {
		t.Fatalf("expected distinct message IDs, got %q", userMsg.ID)
	}
	lane := h.lanes["alpha"]
	done := make(chan error, 1)
	go func() {
		_, err := h.executeTurn(context.Background(), lane, lane.bot, "trigger turn", nil, SendOptions{Source: "web"}, userMsg.ID, "", 1, turnRecoveryMeta{})
		done <- err
	}()
	select {
	case <-m.emitted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for mock harness emission")
	}
	snap := lane.liveTurnSnapshot()
	if snap == nil || snap.AfterMessageID != userMsg.ID {
		close(m.release)
		<-done
		t.Fatalf("expected executeTurn liveTurn AfterMessageID=%q (not later %q), got %+v", userMsg.ID, laterMsg.ID, snap)
	}
	close(m.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("executeTurn returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for executeTurn to finish")
	}
}

func TestEmitLiveUsageLightweightAndCrossNode(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	now := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)
	var clockNanos atomic.Int64
	clockNanos.Store(now.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })

	sess, err := h.store.EnsureActiveSession("alpha", "mock-live", "m1")
	if err != nil {
		t.Fatal(err)
	}
	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, sess.ID, 1, now)
	defer h.endLiveTurn(lane)

	sub, ch, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	// 1st update: emits lightweight live_usage + backward-compat bot_status.
	h.emitLiveUsage(lane, sess.ID, 12000, 200000)
	evts1 := drainEvents(ch, 80*time.Millisecond)
	var gotUsage1, gotStatus1 int
	for _, ev := range evts1 {
		if ev.Type == "live_usage" {
			gotUsage1++
		} else if ev.Type == "bot_status" {
			gotStatus1++
		}
	}
	if gotUsage1 != 1 || gotStatus1 != 1 {
		t.Fatalf("1st emitLiveUsage: got live_usage=%d bot_status=%d, want 1 and 1", gotUsage1, gotStatus1)
	}

	// 2nd update 600ms later: emits ONLY lightweight live_usage (no heavy bot_status broadcast).
	clockNanos.Store(now.Add(600 * time.Millisecond).UnixNano())
	h.emitLiveUsage(lane, sess.ID, 24000, 200000)
	evts2 := drainEvents(ch, 80*time.Millisecond)
	var gotUsage2, gotStatus2 int
	for _, ev := range evts2 {
		if ev.Type == "live_usage" {
			gotUsage2++
		} else if ev.Type == "bot_status" {
			gotStatus2++
		}
	}
	if gotUsage2 != 1 || gotStatus2 != 0 {
		t.Fatalf("2nd emitLiveUsage (+600ms): got live_usage=%d bot_status=%d, want 1 and 0", gotUsage2, gotStatus2)
	}

	if !IsCrossNodeLiveEvent("live_usage") {
		t.Fatal("expected live_usage to be classified as cross-node live event")
	}
}

func TestRemoteLiveOver64KBUTF8BoundaryAndInterimLimit(t *testing.T) {
	t.Parallel()
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	now := *initialNow

	// Seed a live turn on remote host via incremental multi-byte UTF-8 turn_chunk deltas (>64KB).
	block := strings.Repeat("中文跨机流式边界测试", 70) // 2100 bytes per chunk (3-byte UTF-8 runes)
	for i := 0; i < 36; i++ {
		raw, err := json.Marshal(map[string]any{
			"botId":        "alpha",
			"turnId":       "turn_utf8",
			"sessionId":    "sess_utf8",
			"turn":         1,
			"startedAt":    now.UnixMilli(),
			"segmentSeq":   1,
			"interimKind":  "prose",
			"interimOrder": 1,
			"chunk":        block,
		})
		if err != nil {
			t.Fatal(err)
		}
		h.ApplyRemoteLiveEvent("peer-a", "turn_chunk", "alpha", raw)
	}
	const tailSentinel = "远程尾部哨兵_END"
	tailRaw, _ := json.Marshal(map[string]any{
		"botId":        "alpha",
		"turnId":       "turn_utf8",
		"sessionId":    "sess_utf8",
		"turn":         1,
		"startedAt":    now.UnixMilli(),
		"segmentSeq":   1,
		"interimKind":  "prose",
		"interimOrder": 1,
		"chunk":        tailSentinel,
	})
	h.ApplyRemoteLiveEvent("peer-a", "turn_chunk", "alpha", tailRaw)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].LiveTurn == nil {
		t.Fatalf("expected remote bot live turn snapshot, err=%v sts=%+v", err, sts)
	}
	lt := sts[0].LiveTurn
	if len(lt.Text) > liveTextMaxBytes || len(lt.InterimText) > liveProseMaxBytes {
		t.Fatalf("expected capped remote buffers, got text=%d interim=%d", len(lt.Text), len(lt.InterimText))
	}
	if len(lt.InterimText) <= liveInterimMaxBytes {
		t.Fatalf("expected remote InterimText limit aligned to liveProseMaxBytes (64KB), got len=%d", len(lt.InterimText))
	}
	if !utf8.ValidString(lt.Text) || !utf8.ValidString(lt.InterimText) {
		t.Fatal("expected valid UTF-8 in remote Text and InterimText after >64KB sliding truncation")
	}
	if !strings.HasSuffix(lt.Text, tailSentinel) || !strings.HasSuffix(lt.InterimText, tailSentinel) {
		t.Fatalf("expected remote sliding tail to preserve %q", tailSentinel)
	}

	// Single oversized (>64KB) multi-byte chunk path + task entry sliding tail path.
	huge := strings.Repeat("汉字", (liveTextMaxBytes/2)+500) + tailSentinel
	hugeRaw, _ := json.Marshal(map[string]any{
		"botId":       "alpha",
		"turnId":      "turn_utf8",
		"sessionId":   "sess_utf8",
		"turn":        1,
		"startedAt":   now.UnixMilli(),
		"segmentSeq":  1,
		"interimKind": "prose",
		"chunk":       huge,
	})
	h.ApplyRemoteLiveEvent("peer-a", "turn_chunk", "alpha", hugeRaw)
	stsHuge, err := h.Status("alpha")
	if err != nil || len(stsHuge) != 1 || stsHuge[0].LiveTurn == nil {
		t.Fatalf("expected remote bot live turn snapshot after oversized chunk, err=%v", err)
	}
	ltHuge := stsHuge[0].LiveTurn
	if !utf8.ValidString(ltHuge.Text) || !utf8.ValidString(ltHuge.InterimText) {
		t.Fatal("expected valid UTF-8 after single oversized multi-byte remote chunk")
	}
	if !strings.HasSuffix(ltHuge.Text, tailSentinel) || !strings.HasSuffix(ltHuge.InterimText, tailSentinel) {
		t.Fatal("expected tail sentinel preserved after single oversized multi-byte chunk")
	}

	taskEntry := &remoteLiveTaskEntry{}
	for i := 0; i < 36; i++ {
		taskEntry.appendLiveText(block)
	}
	taskEntry.appendLiveText(tailSentinel)
	taskText := string(taskEntry.liveTextBuf)
	if len(taskText) > liveTextMaxBytes || !utf8.ValidString(taskText) || !strings.HasSuffix(taskText, tailSentinel) {
		t.Fatalf("expected valid UTF-8 capped task liveText with tail, len=%d valid=%v", len(taskText), utf8.ValidString(taskText))
	}
	taskEntry.appendLiveText(huge)
	taskTextHuge := string(taskEntry.liveTextBuf)
	if len(taskTextHuge) > liveTextMaxBytes || !utf8.ValidString(taskTextHuge) || !strings.HasSuffix(taskTextHuge, tailSentinel) {
		t.Fatalf("expected valid UTF-8 capped task liveText after oversized chunk, len=%d valid=%v", len(taskTextHuge), utf8.ValidString(taskTextHuge))
	}
}
