package node

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"bot-hub/internal/desktop"
)

func TestR14MarshalWSFrameParity(t *testing.T) {
	x, y := 640.5, 360.25
	active := 2
	onBat := true
	cases := []struct {
		name      string
		frameType string
		payload   any
	}{
		{
			name:      "nil_payload",
			frameType: FramePing,
			payload:   nil,
		},
		{
			name:      "ping_payload",
			frameType: FramePing,
			payload: WSPingPayload{
				Timestamp:       1730000000123,
				PriorityTier:    "desktop",
				PriorityWeight:  10,
				ActiveTaskCount: &active,
				OnBattery:       &onBat,
			},
		},
		{
			name:      "agent_event_chunk_with_escapes",
			frameType: FrameAgentEvent,
			payload: AgentEvent{
				TaskID:      "task-1",
				DispatchSeq: 42,
				Type:        AgentEventChunk,
				Chunk:       "hello <world> & \"quotes\"\n\tline\u2028sep\u2029end",
				Tools:       []string{"read_file", "run_checks"},
				DurationMs:  123,
			},
		},
		{
			name:      "desktop_fast_input",
			frameType: FrameDesktopInput,
			payload: DesktopFastInputFrame{
				Slot: "primary",
				Event: desktop.UnifiedInput{
					Kind:       "move",
					X:          &x,
					Y:          &y,
					Buttons:    1,
					ButtonsSet: true,
					Modifiers:  []string{"Shift", "Meta"},
					Shift:      true,
					Text:       "a<b>&c",
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := marshalWSFrame(tc.frameType, tc.payload)
			if err != nil {
				t.Fatalf("marshalWSFrame error: %v", err)
			}
			want, err := json.Marshal(wsWireFrame{Type: tc.frameType, Payload: tc.payload})
			if err != nil {
				t.Fatalf("json.Marshal error: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("wire mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		})
	}
}

func TestR14UnmarshalAgentEventParity(t *testing.T) {
	inputs := []string{
		`{"taskId":"t1","dispatchSeq":7,"type":"chunk","chunk":"hello world"}`,
		`{"taskId":"t2","type":"tool_use","toolName":"read_file","status":"running"}`,
		`{"taskId":"t3","type":"done","text":"escaped\n\"quote\"","durationMs":450}`,
		`{"taskId":"t4","type":"done","tools":["a","b"],"checkpointRef":"ref-1"}`,
		`{"taskId":"t5","type":"error","error":"boom"}`,
	}
	for _, raw := range inputs {
		got, err := unmarshalAgentEvent([]byte(raw))
		if err != nil {
			t.Fatalf("unmarshalAgentEvent(%s) error: %v", raw, err)
		}
		var want AgentEvent
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s) error: %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mismatch for %s:\ngot:  %+v\nwant: %+v", raw, got, want)
		}
	}
}

func TestR14IsCriticalOutboundFrameParity(t *testing.T) {
	cases := []struct {
		frame WSFrame
		want  bool
	}{
		{WSFrame{Type: FrameAgentApprovalReq}, true},
		{WSFrame{Type: FrameAgentQuestionReq}, true},
		{WSFrame{Type: FramePing}, false},
		{WSFrame{Type: FrameAgentEvent, Payload: json.RawMessage(`{"taskId":"t1","type":"chunk","chunk":"abc"}`)}, false},
		{WSFrame{Type: FrameAgentEvent, Payload: json.RawMessage(`{"taskId":"t1","type":"done","text":"ok"}`)}, true},
		{WSFrame{Type: FrameAgentEvent, Payload: json.RawMessage(`{"taskId":"t1","type":"error","error":"fail"}`)}, true},
		{WSFrame{Type: FrameAgentEvent, Payload: json.RawMessage(`{"taskId":"t1","type":"d\u006fne"}`)}, true},
	}
	for _, tc := range cases {
		if got := isCriticalOutboundFrame(tc.frame); got != tc.want {
			t.Fatalf("isCriticalOutboundFrame(%s, %s) = %v, want %v", tc.frame.Type, tc.frame.Payload, got, tc.want)
		}
	}
}

func TestR14VideoControlMsgParity(t *testing.T) {
	raw := []byte(`{"type":"qos_feedback","ts":1730000000123,"preset":"balanced","maxWidth":1920,"maxHeight":1080,"rttMs":24.5,"decodeMs":4.2,"decodedFps":59.8,"droppedFrames":2,"queueDepth":1}`)
	got, err := parseVideoClientMsg(raw)
	if err != nil {
		t.Fatalf("parseVideoClientMsg error: %v", err)
	}
	var want videoClientMsg
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("json.Unmarshal error: %v", err)
	}
	if got != want {
		t.Fatalf("mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	pongGot := marshalVideoPongMsg(1730000000123)
	pongWant, _ := json.Marshal(map[string]any{"type": "pong", "ts": int64(1730000000123)})
	if !bytes.Equal(pongGot, pongWant) {
		t.Fatalf("pong mismatch:\ngot:  %s\nwant: %s", pongGot, pongWant)
	}

	qosGot := marshalVideoQoSMsg(3, "balanced", 60, 4500)
	qosWant, _ := json.Marshal(map[string]any{"type": "video_qos", "streamEpoch": uint16(3), "preset": "balanced", "fps": 60, "bitrateKbps": 4500})
	if !bytes.Equal(qosGot, qosWant) {
		t.Fatalf("qos mismatch:\ngot:  %s\nwant: %s", qosGot, qosWant)
	}
}

func BenchmarkR14MarshalWSFrameAgentEventChunk(b *testing.B) {
	evt := AgentEvent{
		TaskID:      "task-9f8e7d6c",
		DispatchSeq: 42,
		Type:        AgentEventChunk,
		Chunk:       "The quick brown fox jumps over the lazy dog.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalWSFrame(FrameAgentEvent, evt)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14MarshalWSFramePing(b *testing.B) {
	p := WSPingPayload{Timestamp: 1730000000123}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalWSFrame(FramePing, p)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14MarshalWSFrameDesktopInput(b *testing.B) {
	x, y := 640.5, 360.25
	frame := DesktopFastInputFrame{
		Slot: "primary",
		Event: desktop.UnifiedInput{
			Kind:       "move",
			X:          &x,
			Y:          &y,
			Buttons:    1,
			ButtonsSet: true,
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalWSFrame(FrameDesktopInput, frame)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14UnmarshalAgentEventChunk(b *testing.B) {
	raw := []byte(`{"taskId":"task-9f8e7d6c","dispatchSeq":42,"type":"chunk","chunk":"The quick brown fox jumps over the lazy dog."}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		evt, err := unmarshalAgentEvent(raw)
		if err != nil || evt.Type != AgentEventChunk {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14HandleAgentEventParallel(b *testing.B) {
	r := NewRegistry(nil)
	r.mu.Lock()
	r.agentTasks["task-1"] = &agentTaskEntry{
		nodeID:      "node-1",
		dispatchSeq: 7,
		running:     true,
		cb: AgentTaskCallbacks{
			OnEvent: func(AgentEvent) {},
		},
	}
	r.mu.Unlock()
	evt := AgentEvent{
		TaskID:      "task-1",
		DispatchSeq: 7,
		Type:        AgentEventChunk,
		Chunk:       "token",
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r.handleAgentEvent("node-1", evt)
		}
	})
}

func BenchmarkR14IsCriticalOutboundFrame(b *testing.B) {
	chunkFrame := WSFrame{
		Type:    FrameAgentEvent,
		Payload: json.RawMessage(`{"taskId":"task-9f8e7d6c","dispatchSeq":42,"type":"chunk","chunk":"streaming token payload"}`),
	}
	doneFrame := WSFrame{
		Type:    FrameAgentEvent,
		Payload: json.RawMessage(`{"taskId":"task-9f8e7d6c","dispatchSeq":42,"type":"done","text":"completed"}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if isCriticalOutboundFrame(chunkFrame) {
			b.Fatal("chunk should not be critical")
		}
		if !isCriticalOutboundFrame(doneFrame) {
			b.Fatal("done should be critical")
		}
	}
}

func BenchmarkR14VideoControlMsgDecode(b *testing.B) {
	rawQoS := []byte(`{"type":"qos_feedback","rttMs":24.5,"decodeMs":4.2,"decodedFps":59.8,"droppedFrames":0,"queueDepth":1}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, err := parseVideoClientMsg(rawQoS)
		if err != nil || msg.Type != "qos_feedback" {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14VideoControlMsgEncode(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p1 := marshalVideoPongMsg(1730000000123)
		if len(p1) == 0 {
			b.Fatal("empty pong")
		}
		p2 := marshalVideoQoSMsg(3, "balanced", 60, 4500)
		if len(p2) == 0 {
			b.Fatal("empty qos")
		}
	}
}
