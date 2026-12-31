package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

func TestUTF16LenAndSliceBoundaries(t *testing.T) {
	t.Parallel()
	samples := []string{
		"",
		"hello world",
		"你好世界",
		"🚀",
		"A中🚀B",
		"👨‍👩‍👧‍👦",
		"前缀\n中文🚀🎉后缀!",
	}
	for _, s := range samples {
		want := len(utf16.Encode([]rune(s)))
		if got := utf16Len(s); got != want {
			t.Fatalf("utf16Len(%q) = %d, want %d", s, got, want)
		}
		if got := utf16LenBytes([]byte(s)); got != want {
			t.Fatalf("utf16LenBytes(%q) = %d, want %d", s, got, want)
		}
	}

	// "A"(1) + "中"(1) + "🚀"(2) + "B"(1) = 5 UTF-16 code units.
	const mixed = "A中🚀B"
	cases := []struct {
		skip int
		want string
	}{
		{-1, "A中🚀B"},
		{0, "A中🚀B"},
		{1, "中🚀B"},
		{2, "🚀B"},
		{3, "B"}, // mid-surrogate advances cleanly past full emoji rune
		{4, "B"},
		{5, ""},
		{99, ""},
	}
	for _, tc := range cases {
		got := utf16SliceFrom(mixed, tc.skip)
		if !utf8.ValidString(got) {
			t.Fatalf("utf16SliceFrom(%q, %d) produced invalid UTF-8: %q", mixed, tc.skip, got)
		}
		if got != tc.want {
			t.Fatalf("utf16SliceFrom(%q, %d) = %q, want %q", mixed, tc.skip, got, tc.want)
		}
	}
}

func TestLiveTurnProducerEmitsMonotonicUTF16Offsets(t *testing.T) {
	t.Parallel()
	m := &liveTurnMockHarness{}
	h := newLiveTurnTestHub(t, m)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-off", 1, h.now())

	// Segment 1: leading whitespace + CJK + astral emoji + trailing space + next chunk.
	// Calling liveAppendText back-to-back within the 8ms coalesce window also exercises
	// coalesced chunk offsets; reset liveLastFlush before segment 2's second chunk to
	// exercise an explicit non-coalesced follow-up flush as well.
	h.liveAppendText(lane, "  你好")
	h.liveAppendText(lane, "🚀 ")
	h.liveAppendText(lane, "world")

	snapMid := lane.liveTurnSnapshot()
	if snapMid == nil {
		t.Fatal("expected mid-turn liveTurnSnapshot")
	}
	// Text = "  你好🚀 world" -> UTF-16 len = 2 + 2 + 2 + 1 + 5 = 12
	// InterimText = "你好🚀 world" -> UTF-16 len = 2 + 2 + 1 + 5 = 10
	if snapMid.Text != "  你好🚀 world" {
		t.Fatalf("unexpected snapMid.Text=%q", snapMid.Text)
	}
	if snapMid.TextOffset == nil || *snapMid.TextOffset != 12 {
		t.Fatalf("expected snapMid.TextOffset=12, got %v", snapMid.TextOffset)
	}
	if snapMid.InterimText != "你好🚀 world" {
		t.Fatalf("unexpected snapMid.InterimText=%q", snapMid.InterimText)
	}
	if snapMid.InterimOffset == nil || *snapMid.InterimOffset != 10 {
		t.Fatalf("expected snapMid.InterimOffset=10, got %v", snapMid.InterimOffset)
	}

	// Tool step flushes segment 1's buffered chunk and seals segment 1; segment 2 starts with prepended newline.
	h.emitLiveToolStep(lane, "alpha", "read_file")
	forceLeadingFlush := func() {
		lane.liveMu.Lock()
		lane.liveLastFlush = time.Now().Add(-liveChunkFlushDelay * 2)
		lane.stopLiveTimerLocked()
		lane.liveMu.Unlock()
	}
	forceLeadingFlush()
	h.liveAppendText(lane, "完成👨‍👩‍👧‍👦")
	forceLeadingFlush()
	h.liveAppendText(lane, "！")

	snapEnd := lane.liveTurnSnapshot()
	h.endLiveTurn(lane)

	var chunks []liveTurnChunkPayload
	for {
		select {
		case evt := <-evCh:
			if evt.Type == "turn_chunk" {
				p, ok := evt.Payload.(liveTurnChunkPayload)
				if !ok {
					t.Fatalf("unexpected payload type %T", evt.Payload)
				}
				chunks = append(chunks, p)
			}
		default:
			goto drained
		}
	}
drained:
	if len(chunks) < 4 {
		t.Fatalf("expected at least 4 turn_chunk events, got %d: %+v", len(chunks), chunks)
	}
	// Verify every chunk has monotonic, contiguous UTF-16 TextOffset matching cumulative UTF-16 length.
	wantTextOff := 0
	for i, c := range chunks {
		if c.TextOffset == nil || *c.TextOffset != wantTextOff {
			t.Fatalf("chunk[%d] (%q) TextOffset=%v, want %d", i, c.Chunk, c.TextOffset, wantTextOff)
		}
		wantTextOff += utf16Len(c.Chunk)
	}
	if snapEnd.TextOffset == nil || *snapEnd.TextOffset != wantTextOff {
		t.Fatalf("snapEnd.TextOffset=%v, want %d", snapEnd.TextOffset, wantTextOff)
	}
	// Verify first chunk explicitly carries textOffset=0 (non-nil!) and interimOffset=2 (end offset of "你好").
	if chunks[0].TextOffset == nil || *chunks[0].TextOffset != 0 {
		t.Fatalf("chunk[0] TextOffset=%v, want 0", chunks[0].TextOffset)
	}
	if chunks[0].InterimOffset == nil || *chunks[0].InterimOffset != 2 {
		t.Fatalf("chunk[0] InterimOffset=%v, want 2", chunks[0].InterimOffset)
	}
	// Verify second chunk carries incremental prose start offset=2.
	if chunks[1].InterimText != "" || chunks[1].InterimOffset == nil || *chunks[1].InterimOffset != 2 {
		t.Fatalf("chunk[1] expected incremental InterimText=\"\" InterimOffset=2, got text=%q off=%v", chunks[1].InterimText, chunks[1].InterimOffset)
	}
	// Verify JSON serialization preserves explicit zero textOffset.
	raw0, err := json.Marshal(chunks[0])
	if err != nil {
		t.Fatalf("marshal chunk[0]: %v", err)
	}
	if !strings.Contains(string(raw0), `"textOffset":0`) || !strings.Contains(string(raw0), `"interimOffset":2`) {
		t.Fatalf("expected offsets serialized in JSON, got %s", string(raw0))
	}

	// Replay every emitted chunk TWICE onto a fresh LiveTurnStatus and verify zero duplication.
	replayed := &LiveTurnStatus{TurnID: snapEnd.TurnID, SessionID: snapEnd.SessionID, Turn: snapEnd.Turn, StartedAt: snapEnd.StartedAt}
	for pass := 0; pass < 2; pass++ {
		for _, c := range chunks {
			raw, err := json.Marshal(c)
			if err != nil {
				t.Fatalf("marshal chunk: %v", err)
			}
			var delta LiveTurnChunkDelta
			if err := json.Unmarshal(raw, &delta); err != nil {
				t.Fatalf("unmarshal delta: %v", err)
			}
			replayed.ApplyTurnChunkDelta(delta)
		}
	}
	if replayed.Text != snapEnd.Text {
		t.Fatalf("replayed Text mismatch:\ngot:  %q\nwant: %q", replayed.Text, snapEnd.Text)
	}
	if replayed.InterimText != snapEnd.InterimText {
		t.Fatalf("replayed InterimText mismatch:\ngot:  %q\nwant: %q", replayed.InterimText, snapEnd.InterimText)
	}
	if !intPtrEqual(replayed.TextOffset, snapEnd.TextOffset) || !intPtrEqual(replayed.InterimOffset, snapEnd.InterimOffset) {
		t.Fatalf("replayed offsets mismatch: got (%v,%v) want (%v,%v)", replayed.TextOffset, replayed.InterimOffset, snapEnd.TextOffset, snapEnd.InterimOffset)
	}

	// Also start from mid-turn snapshot and replay ALL chunks (simulating bootstrap + SSE replay overlap).
	fromSnap := snapMid.clone()
	for _, c := range chunks {
		raw, _ := json.Marshal(c)
		var delta LiveTurnChunkDelta
		_ = json.Unmarshal(raw, &delta)
		fromSnap.ApplyTurnChunkDelta(delta)
	}
	if fromSnap.Text != snapEnd.Text || fromSnap.InterimText != snapEnd.InterimText {
		t.Fatalf("snapshot+replay mismatch:\ngot:  text=%q interim=%q\nwant: text=%q interim=%q", fromSnap.Text, fromSnap.InterimText, snapEnd.Text, snapEnd.InterimText)
	}
}

func TestApplyTurnChunkDeltaOffsetIdempotencyOverlapAndLegacy(t *testing.T) {
	t.Parallel()
	// Start from snapshot containing "你好🚀" (UTF-16 len = 4).
	lt := &LiveTurnStatus{
		TurnID:        "sess-1:1:100",
		SessionID:     "sess-1",
		Turn:          1,
		Text:          "你好🚀",
		TextOffset:    intPtr(4),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimText:   "你好🚀",
		InterimOffset: intPtr(4),
	}

	// 1. Exact duplicate frame (0..4) -> ignored.
	lt.ApplyTurnChunkDelta(LiveTurnChunkDelta{
		TurnID:        lt.TurnID,
		Chunk:         "你好🚀",
		TextOffset:    intPtr(0),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimText:   "你好🚀",
		InterimOffset: intPtr(4),
	})
	if lt.Text != "你好🚀" || lt.InterimText != "你好🚀" {
		t.Fatalf("duplicate frame mutated state: text=%q interim=%q", lt.Text, lt.InterimText)
	}

	// 2. Partial overlap across emoji boundary: offset=2, chunk="🚀世界👨‍👩‍👧‍👦" (2 + 2 + 11 = 15 units, covers [2, 17)).
	// Uncovered suffix after 4-2=2 UTF-16 units ("🚀") is "世界👨‍👩‍👧‍👦".
	lt.ApplyTurnChunkDelta(LiveTurnChunkDelta{
		TurnID:        lt.TurnID,
		Chunk:         "🚀世界👨‍👩‍👧‍👦",
		TextOffset:    intPtr(2),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimOffset: intPtr(2),
	})
	wantText := "你好🚀世界👨‍👩‍👧‍👦"
	if lt.Text != wantText || lt.InterimText != wantText {
		t.Fatalf("partial overlap mismatch:\ngot:  text=%q interim=%q\nwant: %q", lt.Text, lt.InterimText, wantText)
	}
	if lt.TextOffset == nil || *lt.TextOffset != 17 || lt.InterimOffset == nil || *lt.InterimOffset != 17 {
		t.Fatalf("expected offsets=17, got text=%v interim=%v", lt.TextOffset, lt.InterimOffset)
	}

	// 3. Replaying an earlier full InterimText prefix (chunk 1) must NOT truncate InterimText.
	lt.ApplyTurnChunkDelta(LiveTurnChunkDelta{
		TurnID:        lt.TurnID,
		Chunk:         "你好",
		TextOffset:    intPtr(0),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimText:   "你好",
		InterimOffset: intPtr(2),
	})
	if lt.Text != wantText || lt.InterimText != wantText {
		t.Fatalf("replayed prefix truncated state: text=%q interim=%q", lt.Text, lt.InterimText)
	}

	// 4. Gap frame (offset=20 > current 17) appends cleanly and advances offset to 20+1=21.
	lt.ApplyTurnChunkDelta(LiveTurnChunkDelta{
		TurnID:        lt.TurnID,
		Chunk:         "!",
		TextOffset:    intPtr(20),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimOffset: intPtr(20),
	})
	if lt.Text != wantText+"!" || lt.TextOffset == nil || *lt.TextOffset != 21 {
		t.Fatalf("gap frame mismatch: text=%q offset=%v", lt.Text, lt.TextOffset)
	}

	// 5. Legacy nil-offset delta remains backward compatible.
	legacy := &LiveTurnStatus{TurnID: "legacy:1:100", SegmentSeq: 1, InterimKind: "prose", Text: "Hi ", InterimText: "Hi "}
	legacy.ApplyTurnChunkDelta(LiveTurnChunkDelta{
		TurnID:      "legacy:1:100",
		Chunk:       "世界",
		SegmentSeq:  1,
		InterimKind: "prose",
	})
	if legacy.Text != "Hi 世界" || legacy.InterimText != "Hi 世界" {
		t.Fatalf("legacy nil-offset append failed: text=%q interim=%q", legacy.Text, legacy.InterimText)
	}
}

func TestRemoteLiveTurnChunkOffsetDedupAndSlidingTail(t *testing.T) {
	t.Parallel()
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	startedMs := initialNow.UnixMilli()

	// Apply >64KB of CJK+emoji chunks via ApplyRemoteLiveEvent with monotonic offsets.
	block := strings.Repeat("中文🚀", 350) // 350 * 10 = 3500 bytes, 350 * 4 = 1400 UTF-16 units
	blockUnits := utf16Len(block)
	offset := 0
	var lastRaw json.RawMessage
	for i := 0; i < 24; i++ {
		off := offset
		delta := LiveTurnChunkDelta{
			BotID:         "alpha",
			TurnID:        "sess-64k-off:1:100",
			SessionID:     "sess-64k-off",
			Turn:          1,
			Chunk:         block,
			TextOffset:    &off,
			StartedAt:     startedMs,
			SegmentSeq:    1,
			InterimKind:   "prose",
			InterimOffset: &off,
		}
		raw, _ := json.Marshal(delta)
		h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", raw)
		offset += blockUnits
		lastRaw = raw
	}
	tailOff := offset
	tailChunk := "TAIL_UNIQUE_🚀"
	tailDelta := LiveTurnChunkDelta{
		BotID:         "alpha",
		TurnID:        "sess-64k-off:1:100",
		SessionID:     "sess-64k-off",
		Turn:          1,
		Chunk:         tailChunk,
		TextOffset:    &tailOff,
		StartedAt:     startedMs,
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimOffset: &tailOff,
	}
	tailRaw, _ := json.Marshal(tailDelta)
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", tailRaw)

	// Replay the last block AND the tail frame after 64KB sliding truncation: must be ignored!
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", lastRaw)
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", tailRaw)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].LiveTurn == nil {
		t.Fatalf("Status(alpha) failed: err=%v sts=%+v", err, sts)
	}
	got := sts[0].LiveTurn
	wantEndOffset := offset + utf16Len(tailChunk)
	if got.TextOffset == nil || *got.TextOffset != wantEndOffset {
		t.Fatalf("expected TextOffset=%d after >64KB dedup, got %v", wantEndOffset, got.TextOffset)
	}
	if strings.Count(got.Text, tailChunk) != 1 || strings.Count(got.InterimText, tailChunk) != 1 {
		t.Fatalf("expected tail sentinel exactly once after duplicate replay, textCount=%d interimCount=%d", strings.Count(got.Text, tailChunk), strings.Count(got.InterimText, tailChunk))
	}

	// Verify MergeMonotonicFrom preserves higher TextOffset/InterimOffset even when lengths match.
	older := &LiveTurnStatus{
		TurnID:        got.TurnID,
		SessionID:     got.SessionID,
		Turn:          1,
		Text:          got.Text,
		TextOffset:    intPtr(wantEndOffset - 10),
		SegmentSeq:    1,
		InterimKind:   "prose",
		InterimText:   got.InterimText,
		InterimOffset: intPtr(wantEndOffset - 10),
	}
	older.MergeMonotonicFrom(got)
	if older.TextOffset == nil || *older.TextOffset != wantEndOffset || older.InterimOffset == nil || *older.InterimOffset != wantEndOffset {
		t.Fatalf("MergeMonotonicFrom did not preserve higher offsets: text=%v interim=%v want=%d", older.TextOffset, older.InterimOffset, wantEndOffset)
	}
}
