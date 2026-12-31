package hub

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestR12_PreMarshalEventSuffixParity(t *testing.T) {
	cases := []struct {
		name string
		evt  Event
	}{
		{
			name: "liveTurnChunk",
			evt: Event{
				Type:  "turn_chunk",
				BotID: "bot-alpha",
				Payload: liveTurnChunkPayload{
					BotID:        "bot-alpha",
					TurnID:       "turn_1",
					SessionID:    "sess_1",
					Turn:         7,
					Chunk:         "Hello <world> & \"quotes\"\nline2\t\u2028\u2029",
					TextOffset:    intPtr(0),
					StartedAt:     1770000000000,
					SegmentSeq:    4,
					InterimOrder:  9,
					InterimKind:   "prose",
					InterimOffset: intPtr(12),
				},
			},
		},
		{
			name: "liveTurnChunkZeroOffsets",
			evt: Event{
				Type:  "turn_chunk",
				BotID: "bot-alpha",
				Payload: liveTurnChunkPayload{
					BotID:         "bot-alpha",
					TurnID:        "turn_1",
					SessionID:     "sess_1",
					Turn:          7,
					Chunk:         "中文🚀",
					TextOffset:    intPtr(0),
					StartedAt:     1770000000000,
					SegmentSeq:    1,
					InterimKind:   "prose",
					InterimText:   "中文🚀",
					InterimOffset: intPtr(0),
				},
			},
		},
		{
			name: "liveToolUseDetail",
			evt: Event{
				Type:  "tool_use",
				BotID: "bot-alpha",
				Payload: liveToolUseDetailPayload{
					BotID:        "bot-alpha",
					Tool:         "read_file",
					TurnID:       "turn_1",
					SessionID:    "sess_1",
					Turn:         7,
					Seq:          12,
					CreatedAt:    1770000001234,
					Order:        14,
					StartedAt:    1770000000000,
					Tools:        []string{"read_file×3", "grep <a&b>"},
					ToolCount:    5,
					SegmentSeq:   4,
					InterimOrder: 9,
					InterimKind:  "thought",
					InterimText:  "Inspecting <target>",
					Plan:         &LiveTurnPlan{Done: 2, Total: 5, Current: "Run <tests>"},
				},
			},
		},
		{
			name: "taskChunkMap",
			evt: Event{
				Type:  "task_chunk",
				BotID: "bot-alpha",
				Payload: map[string]any{
					"taskId":    "tsk_123",
					"botId":     "bot-alpha",
					"kind":      "coding",
					"chunk":     "chunk <text> & \"more\"\n",
					"seq":       int64(42),
					"createdAt": int64(1770000001234),
					"isError":   false,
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
			// Extract JSON from "id: ...\nevent: ...\ndata: <JSON>\n\n"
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
