package hub

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestArchW1_TypedEvent_JSONParity(t *testing.T) {
	special := "Hello \"world\" \\ path\nline2\r\t<tag attr=\"x\">&amp; 中文 🚀\u2028\u2029\xff"
	plan := &LiveTurnPlan{Done: 2, Total: 5, Current: "Run <tests> & \"verify\"\nnow"}
	segs := []LiveTurnSegment{
		{Seq: 1, Order: 1, Kind: "thought", Text: "Thinking… " + special, CreatedAt: 1770000000100},
		{Seq: 2, Order: 2, Kind: "prose", Text: "Result", CreatedAt: 1770000000200},
	}

	cases := []struct {
		name string
		evt  Event
	}{
		{
			name: "turn_chunk_full",
			evt: Event{
				Type:  "turn_chunk",
				BotID: "bot-alpha",
				Payload: liveTurnChunkPayload{
					BotID:          "bot-alpha",
					TurnID:         "trn_123",
					SessionID:      "sess_abc",
					Turn:           3,
					Chunk:          special,
					StartedAt:      1770000000000,
					AfterMessageID: "msg_99",
					SegmentSeq:     2,
					InterimOrder:   2,
					InterimKind:    "prose",
					InterimText:    special,
					Segments:       segs,
				},
			},
		},
		{
			name: "turn_chunk_minimal_omitempty",
			evt: Event{
				Type:  "turn_chunk",
				BotID: "bot-alpha",
				Payload: liveTurnChunkPayload{
					BotID:     "bot-alpha",
					TurnID:    "trn_1",
					SessionID: "sess_1",
					Turn:      1,
					Chunk:     "",
					StartedAt: 1770000000000,
				},
			},
		},
		{
			name: "turn_chunk_nil_ptr",
			evt:  Event{Type: "turn_chunk", BotID: "bot-alpha", Payload: (*liveTurnChunkPayload)(nil)},
		},
		{
			name: "task_chunk_full",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: taskChunkPayload{
					TaskID:    "tsk_01",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Chunk:     special,
					Seq:       7,
					CreatedAt: 1770000001000,
					StartedAt: 1770000000000,
					DeviceID:  "mac-mini",
				},
			},
		},
		{
			name: "task_chunk_empty_device",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: taskChunkPayload{
					TaskID:    "tsk_02",
					BotID:     "bot-alpha",
					Kind:      "worker",
					Chunk:     "ok",
					Seq:       1,
					CreatedAt: 100,
					StartedAt: 90,
				},
			},
		},
		{
			name: "task_tool_use_full",
			evt: Event{
				Type:  "task_tool_use",
				BotID: "bot-alpha",
				Payload: taskToolUsePayload{
					TaskID:    "tsk_01",
					BotID:     "bot-alpha",
					Kind:      "coding",
					Tool:      "bash",
					Seq:       8,
					CreatedAt: 1770000002000,
					StartedAt: 1770000000000,
					Tools:     []string{"read_file×2", special},
					ToolCount: 3,
					DeviceID:  "macbook-pro",
				},
			},
		},
		{
			name: "tool_use_minimal",
			evt: Event{
				Type:    "tool_use",
				BotID:   "bot-alpha",
				Payload: liveToolUseMinimalPayload{BotID: "bot-alpha", Tool: "read_file"},
			},
		},
		{
			name: "tool_use_detail",
			evt: Event{
				Type:  "tool_use",
				BotID: "bot-alpha",
				Payload: liveToolUseDetailPayload{
					BotID:          "bot-alpha",
					Tool:           "edit_file",
					TurnID:         "trn_1",
					SessionID:      "sess_1",
					Turn:           2,
					Seq:            5,
					CreatedAt:      1770000003000,
					Order:          4,
					StartedAt:      1770000000000,
					AfterMessageID: "msg_1",
					Tools:          []string{"grep", "edit_file"},
					ToolCount:      2,
					SegmentSeq:     2,
					InterimOrder:   2,
					InterimKind:    "thought",
					InterimText:    special,
					Segments:       segs,
					Plan:           plan,
				},
			},
		},
		{
			name: "turn_plan",
			evt: Event{
				Type:  "turn_plan",
				BotID: "bot-alpha",
				Payload: liveTurnPlanPayload{
					BotID:          "bot-alpha",
					TurnID:         "trn_1",
					SessionID:      "sess_1",
					Turn:           1,
					StartedAt:      1770000000000,
					AfterMessageID: "msg_1",
					Plan:           plan,
				},
			},
		},
		{
			name: "live_usage",
			evt: Event{
				Type:  "live_usage",
				BotID: "bot-alpha",
				Payload: liveUsagePayload{
					BotID:               "bot-alpha",
					TurnID:              "trn_1",
					SessionID:           "sess_1",
					Turn:                1,
					ContextTokens:       12345,
					ContextWindowTokens: 200000,
				},
			},
		},
		{
			name: "resync_required",
			evt: Event{
				Type:    SSEEventResyncRequired,
				Payload: ResyncRequiredPayload{Epoch: "ep_1", LatestSeq: 999, Reason: ResyncReasonRingEvicted},
			},
		},
		{
			name: "turn_steered_full",
			evt: Event{
				Type:  "turn_steered",
				BotID: "bot-alpha",
				Payload: TurnSteeredPayload{
					BotID:          "bot-alpha",
					TaskID:         "tsk_1",
					MessageID:      "msg_2",
					QueueItemID:    3,
					SessionID:      "sess_1",
					Turn:           4,
					TurnID:         "trn_4",
					AfterMessageID: "msg_1",
					StartedAt:      1770000000000,
					Text:           special,
				},
			},
		},
		{
			name: "turn_steered_minimal",
			evt: Event{
				Type:  "turn_steered",
				BotID: "bot-alpha",
				Payload: TurnSteeredPayload{
					BotID: "bot-alpha",
					Text:  "steer now",
				},
			},
		},
		{
			name: "bot_deleted_trashed",
			evt: Event{
				Type:    "bot_deleted",
				BotID:   "bot-alpha",
				Payload: BotDeletedPayload{ID: "bot-alpha", Trashed: true},
			},
		},
		{
			name: "bot_deleted_sync",
			evt: Event{
				Type:    "bot_deleted",
				BotID:   "bot-alpha",
				Payload: BotDeletedPayload{ID: "bot-alpha"},
			},
		},
		{
			name: "bot_trash_updated",
			evt: Event{
				Type:    "bot_trash_updated",
				BotID:   "bot-alpha",
				Payload: BotTrashUpdatedPayload{ID: "bot-alpha", Action: "restored"},
			},
		},
		{
			name: "projects_changed_with_id",
			evt: Event{
				Type:    "projects_changed",
				Payload: ProjectsChangedPayload{ProjectID: "prj_1", Action: "updated"},
			},
		},
		{
			name: "projects_changed_no_id",
			evt: Event{
				Type:    "projects_changed",
				Payload: ProjectsChangedPayload{Action: "synced"},
			},
		},
		{
			name: "settings_changed_section",
			evt: Event{
				Type:    "settings_changed",
				Payload: SettingsChangedPayload{Section: "mcp"},
			},
		},
		{
			name: "settings_changed_empty",
			evt: Event{
				Type:    "settings_changed",
				Payload: SettingsChangedPayload{},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1) Verify full SSE frame parity.
			suf, err := preMarshalEventSuffix(tc.evt)
			if err != nil {
				t.Fatalf("preMarshalEventSuffix: %v", err)
			}
			wire := buildSSEFrameFromSuffix("ep1", 42, tc.evt.Type, suf)
			idx := bytes.Index(wire, []byte("\ndata: "))
			if idx < 0 {
				t.Fatalf("missing data line: %q", string(wire))
			}
			gotJSON := bytes.TrimSuffix(wire[idx+len("\ndata: "):], []byte("\n\n"))

			wantEvt := tc.evt
			wantEvt.Seq = 42
			refJSON, err := json.Marshal(wantEvt)
			if err != nil {
				t.Fatalf("json.Marshal(Event): %v", err)
			}
			if !bytes.Equal(gotJSON, refJSON) {
				t.Fatalf("SSE JSON mismatch:\ngot: %s\nref: %s", gotJSON, refJSON)
			}

			// 2) Verify MarshalEventPayloadJSON parity (channel/sync_live path).
			gotPayload, err := MarshalEventPayloadJSON(tc.evt.Payload)
			if err != nil {
				t.Fatalf("MarshalEventPayloadJSON: %v", err)
			}
			refPayload, err := json.Marshal(tc.evt.Payload)
			if err != nil {
				t.Fatalf("json.Marshal(Payload): %v", err)
			}
			if !bytes.Equal(gotPayload, refPayload) {
				t.Fatalf("payload JSON mismatch:\ngot: %s\nref: %s", gotPayload, refPayload)
			}
		})
	}
}

func BenchmarkArchW1_TypedEvent_TurnChunk_Map(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Seq:   uint64(i + 1),
			Type:  "turn_chunk",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"botId":          "bot-alpha",
				"turnId":         "trn_01JXYZ",
				"sessionId":      "sess_01JXYZ",
				"turn":           3,
				"chunk":          "Streaming response delta token...",
				"startedAt":      int64(1770000000000),
				"afterMessageId": "msg_99",
			},
		}
		raw, err := json.Marshal(evt)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkArchW1_TypedEvent_TurnChunk_Typed(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "turn_chunk",
			BotID: "bot-alpha",
			Payload: liveTurnChunkPayload{
				BotID:          "bot-alpha",
				TurnID:         "trn_01JXYZ",
				SessionID:      "sess_01JXYZ",
				Turn:           3,
				Chunk:          "Streaming response delta token...",
				StartedAt:      1770000000000,
				AfterMessageID: "msg_99",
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

func BenchmarkArchW1_TypedEvent_TaskChunk_Map(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Seq:   uint64(i + 1),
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
		raw, err := json.Marshal(evt)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkArchW1_TypedEvent_TaskChunk_Typed(b *testing.B) {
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

func BenchmarkArchW1_TypedEvent_TurnSteered_Map(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Seq:   uint64(i + 1),
			Type:  "turn_steered",
			BotID: "bot-alpha",
			Payload: map[string]any{
				"botId":          "bot-alpha",
				"messageId":      "msg_1",
				"queueItemId":    int64(2),
				"sessionId":      "sess_1",
				"turn":           2,
				"turnId":         "trn_2",
				"afterMessageId": "msg_0",
				"startedAt":      int64(1770000000000),
				"text":           "focus on hot path",
			},
		}
		raw, err := json.Marshal(evt)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkArchW1_TypedEvent_TurnSteered_Typed(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		evt := Event{
			Type:  "turn_steered",
			BotID: "bot-alpha",
			Payload: TurnSteeredPayload{
				BotID:          "bot-alpha",
				MessageID:      "msg_1",
				QueueItemID:    2,
				SessionID:      "sess_1",
				Turn:           2,
				TurnID:         "trn_2",
				AfterMessageID: "msg_0",
				StartedAt:      1770000000000,
				Text:           "focus on hot path",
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

func BenchmarkArchW1_TypedEvent_MarshalPayload_Reflect(b *testing.B) {
	p := liveTurnChunkPayload{
		BotID:          "bot-alpha",
		TurnID:         "trn_01JXYZ",
		SessionID:      "sess_01JXYZ",
		Turn:           3,
		Chunk:          "Streaming response delta token...",
		StartedAt:      1770000000000,
		AfterMessageID: "msg_99",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := json.Marshal(p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkArchW1_TypedEvent_MarshalPayload_Typed(b *testing.B) {
	p := liveTurnChunkPayload{
		BotID:          "bot-alpha",
		TurnID:         "trn_01JXYZ",
		SessionID:      "sess_01JXYZ",
		Turn:           3,
		Chunk:          "Streaming response delta token...",
		StartedAt:      1770000000000,
		AfterMessageID: "msg_99",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := MarshalEventPayloadJSON(p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}
