package hub

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPerf20261229a_TaskEventPayloadParity(t *testing.T) {
	cases := []struct {
		name string
		evt  Event
	}{
		{
			name: "taskChunkWithDevice",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: taskChunkPayload{
					TaskID:    "tsk_01JXYZ9876543210",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Chunk:     "Building <pkg> & \"quotes\"\nline2\t\u2028\u2029",
					Seq:       42,
					CreatedAt: 1770000001234,
					StartedAt: 1770000000000,
					DeviceID:  "mac-mini",
				},
			},
		},
		{
			name: "taskChunkNoDevice",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: taskChunkPayload{
					TaskID:    "tsk_01JXYZ9876543210",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Chunk:     "plain chunk",
					Seq:       43,
					CreatedAt: 1770000001235,
					StartedAt: 1770000000000,
				},
			},
		},
		{
			name: "taskChunkPtr",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: &taskChunkPayload{
					TaskID:    "tsk_ptr",
					BotID:     "bot-alpha",
					Kind:      "worker",
					Chunk:     "ptr chunk",
					Seq:       1,
					CreatedAt: 100,
					StartedAt: 90,
				},
			},
		},
		{
			name: "taskChunkNilPtr",
			evt: Event{
				Type:    "task_chunk",
				BotID:   "bot-alpha",
				Payload: (*taskChunkPayload)(nil),
			},
		},
		{
			name: "taskToolUseWithDevice",
			evt: Event{
				Type:  "task_tool_use",
				BotID: "bot-alpha",
				Payload: taskToolUsePayload{
					TaskID:    "tsk_01JXYZ9876543210",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Tool:      "read_file",
					Seq:       44,
					CreatedAt: 1770000001236,
					StartedAt: 1770000000000,
					Tools:     []string{"read_file×2", "grep <a&b>"},
					ToolCount: 3,
					DeviceID:  "mac-mini",
				},
			},
		},
		{
			name: "taskToolUseNilTools",
			evt: Event{
				Type:  "task_tool_use",
				BotID: "bot-alpha",
				Payload: taskToolUsePayload{
					TaskID:    "tsk_01JXYZ9876543210",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Tool:      "bash",
					Seq:       45,
					CreatedAt: 1770000001237,
					StartedAt: 1770000000000,
					ToolCount: 1,
				},
			},
		},
		{
			name: "taskToolUseNilPtr",
			evt: Event{
				Type:    "task_tool_use",
				BotID:   "bot-alpha",
				Payload: (*taskToolUsePayload)(nil),
			},
		},
		{
			name: "smallMapFallbackParity",
			evt: Event{
				Type:  "bot_trash_updated",
				BotID: "bot-alpha",
				Payload: map[string]any{
					"z":      "last",
					"a":      "first",
					"m":      42,
					"flag":   true,
					"device": "mac-mini",
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			suf, err := preMarshalEventSuffix(tc.evt)
			if err != nil {
				t.Fatalf("preMarshalEventSuffix: %v", err)
			}
			wire := buildSSEFrameFromSuffix("ep1", 99, tc.evt.Type, suf)
			idx := bytes.Index(wire, []byte("\ndata: "))
			if idx < 0 {
				t.Fatalf("missing data line in wire: %q", string(wire))
			}
			gotJSON := bytes.TrimSuffix(wire[idx+len("\ndata: "):], []byte("\n\n"))

			wantEvt := tc.evt
			wantEvt.Seq = 99
			refJSON, err := json.Marshal(wantEvt)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if !bytes.Equal(gotJSON, refJSON) {
				t.Fatalf("mismatch:\ngot: %s\nref: %s", string(gotJSON), string(refJSON))
			}
		})
	}
}

func BenchmarkPerf20261229a_TaskChunk_Map(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "task_chunk",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"taskId":    "tsk_01JXYZ9876543210",
				"botId":     "bot-alpha",
				"kind":      "coding",
				"chunk":     "Building package internal/hub...",
				"seq":       int64(i + 1),
				"createdAt": int64(1770000001234),
				"startedAt": int64(1770000000000),
				"deviceId":  "mac-mini",
			},
		}
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkPerf20261229a_TaskChunk_Typed(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "task_chunk",
			BotID: "bot-alpha",
			Payload: taskChunkPayload{
				TaskID:    "tsk_01JXYZ9876543210",
				BotID:     "bot-alpha",
				Kind:      "coding",
				Chunk:     "Building package internal/hub...",
				Seq:       int64(i + 1),
				CreatedAt: 1770000001234,
				StartedAt: 1770000000000,
				DeviceID:  "mac-mini",
			},
		}
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkPerf20261229a_TaskToolUse_Map(b *testing.B) {
	tools := []string{"read_file×3", "grep", "edit_file"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "task_tool_use",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"taskId":    "tsk_01JXYZ9876543210",
				"botId":     "bot-alpha",
				"kind":      "coding",
				"tool":      "read_file",
				"seq":       int64(i + 1),
				"createdAt": int64(1770000001234),
				"startedAt": int64(1770000000000),
				"tools":     tools,
				"toolCount": 5,
				"deviceId":  "mac-mini",
			},
		}
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkPerf20261229a_TaskToolUse_Typed(b *testing.B) {
	tools := []string{"read_file×3", "grep", "edit_file"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "task_tool_use",
			BotID: "bot-alpha",
			Payload: taskToolUsePayload{
				TaskID:    "tsk_01JXYZ9876543210",
				BotID:     "bot-alpha",
				Kind:      "coding",
				Tool:      "read_file",
				Seq:       int64(i + 1),
				CreatedAt: 1770000001234,
				StartedAt: 1770000000000,
				Tools:     tools,
				ToolCount: 5,
				DeviceID:  "mac-mini",
			},
		}
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkPerf20261229a_BroadcastTaskChunk_Map(b *testing.B) {
	h := &Hub{
		hubEpoch:     "ep1234",
		sseSubs:      make(map[uint64]*sseSubscription),
		eventRingCap: 64,
	}
	sub := &sseSubscription{ch: make(chan SSEFrame, 256), dropCh: make(chan struct{})}
	h.sseSubs[1] = sub
	h.sseSubCount.Store(1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.broadcastInternal(Event{
			Type:  "task_chunk",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"taskId":    "tsk_01JXYZ9876543210",
				"botId":     "bot-alpha",
				"kind":      "coding",
				"chunk":     "Building package internal/hub...",
				"seq":       int64(i + 1),
				"createdAt": int64(1770000001234),
				"startedAt": int64(1770000000000),
				"deviceId":  "mac-mini",
			},
		}, true)
		select {
		case <-sub.ch:
		default:
			h.subsMu.Lock()
			if _, ok := h.sseSubs[1]; !ok {
				sub = &sseSubscription{ch: make(chan SSEFrame, 256), dropCh: make(chan struct{})}
				h.sseSubs[1] = sub
				h.sseSubCount.Store(1)
			}
			h.subsMu.Unlock()
		}
	}
}

func BenchmarkPerf20261229a_BroadcastTaskChunk_Typed(b *testing.B) {
	h := &Hub{
		hubEpoch:     "ep1234",
		sseSubs:      make(map[uint64]*sseSubscription),
		eventRingCap: 64,
	}
	sub := &sseSubscription{ch: make(chan SSEFrame, 256), dropCh: make(chan struct{})}
	h.sseSubs[1] = sub
	h.sseSubCount.Store(1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.broadcastInternal(Event{
			Type:  "task_chunk",
			BotID: "bot-alpha",
			Payload: taskChunkPayload{
				TaskID:    "tsk_01JXYZ9876543210",
				BotID:     "bot-alpha",
				Kind:      "coding",
				Chunk:     "Building package internal/hub...",
				Seq:       int64(i + 1),
				CreatedAt: 1770000001234,
				StartedAt: 1770000000000,
				DeviceID:  "mac-mini",
			},
		}, true)
		select {
		case <-sub.ch:
		default:
			h.subsMu.Lock()
			if _, ok := h.sseSubs[1]; !ok {
				sub = &sseSubscription{ch: make(chan SSEFrame, 256), dropCh: make(chan struct{})}
				h.sseSubs[1] = sub
				h.sseSubCount.Store(1)
			}
			h.subsMu.Unlock()
		}
	}
}

func BenchmarkPerf20261229a_LookupTaskRun_Parallel(b *testing.B) {
	h := &Hub{
		tasks: map[string]*taskRuntimeState{
			"tsk_1": {run: &activeTaskRun{}},
			"tsk_2": {run: &activeTaskRun{}},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if h.lookupTaskRun("tsk_1") == nil {
				b.Fatal("expected run")
			}
		}
	})
}
