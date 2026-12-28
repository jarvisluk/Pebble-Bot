package node

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
)

func BenchmarkR28fMarshalWSFrameAgentEvent(b *testing.B) {
	evt := AgentEvent{
		TaskID:      "task-abc-123",
		DispatchSeq: 42,
		Type:        AgentEventChunk,
		Chunk:       "Streaming response chunk from remote node agent.",
		DurationMs:  128,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := marshalWSFrame(FrameAgentEvent, evt)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR28fMarshalWSFrameToPooledAgentEvent(b *testing.B) {
	evt := AgentEvent{
		TaskID:      "task-abc-123",
		DispatchSeq: 42,
		Type:        AgentEventChunk,
		Chunk:       "Streaming response chunk from remote node agent.",
		DurationMs:  128,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bp := wsFrameBufPool.Get().(*[]byte)
		raw, err := marshalWSFrameTo(*bp, FrameAgentEvent, evt)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
		if cap(raw) <= wsFrameBufMaxCap {
			*bp = raw[:0]
			wsFrameBufPool.Put(bp)
		}
	}
}

func BenchmarkR28fMarshalWSFramePing(b *testing.B) {
	active := 3
	onBatt := false
	p := WSPingPayload{
		Timestamp:       1797600000123,
		PriorityTier:    "standard",
		PriorityWeight:  100,
		ActiveTaskCount: &active,
		OnBattery:       &onBatt,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := marshalWSFrame(FramePing, p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR28fMarshalWSFrameToPooledPing(b *testing.B) {
	active := 3
	onBatt := false
	p := WSPingPayload{
		Timestamp:       1797600000123,
		PriorityTier:    "standard",
		PriorityWeight:  100,
		ActiveTaskCount: &active,
		OnBattery:       &onBatt,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bp := wsFrameBufPool.Get().(*[]byte)
		raw, err := marshalWSFrameTo(*bp, FramePing, p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
		if cap(raw) <= wsFrameBufMaxCap {
			*bp = raw[:0]
			wsFrameBufPool.Put(bp)
		}
	}
}

func BenchmarkR28fUnmarshalAgentEvent(b *testing.B) {
	raw := []byte(`{"taskId":"task-abc-123","dispatchSeq":42,"type":"chunk","chunk":"Streaming response chunk from remote node agent.","durationMs":128}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		evt, err := unmarshalAgentEvent(raw)
		if err != nil || evt.DispatchSeq != 42 || evt.DurationMs != 128 {
			b.Fatalf("unexpected: evt=%+v err=%v", evt, err)
		}
	}
}

func BenchmarkR28fUnmarshalAgentEventParallel(b *testing.B) {
	raw := []byte(`{"taskId":"task-abc-123","dispatchSeq":42,"type":"chunk","chunk":"Streaming response chunk from remote node agent.","durationMs":128}`)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			evt, err := unmarshalAgentEvent(raw)
			if err != nil || evt.DispatchSeq != 42 {
				b.Errorf("unexpected: evt=%+v err=%v", evt, err)
				return
			}
		}
	})
}

func TestR28fMarshalWSFrameToParity(t *testing.T) {
	active := 2
	onBatt := true
	ping := WSPingPayload{
		Timestamp:       1797600000999,
		PriorityTier:    "high",
		PriorityWeight:  250,
		ActiveTaskCount: &active,
		OnBattery:       &onBatt,
	}
	evt := AgentEvent{
		TaskID:      "task-parity-1",
		DispatchSeq: 7,
		Type:        AgentEventChunk,
		Chunk:       "hello world",
		DurationMs:  55,
	}

	// Pre-populate dirty bytes in pooled slice to verify [:0] reset.
	dirty := []byte("GARBAGE-PREFIX-SHOULD-NOT-LEAK-INTO-FRAME")

	for _, tc := range []struct {
		name      string
		frameType string
		payload   any
	}{
		{name: "ping", frameType: FramePing, payload: ping},
		{name: "ping_ptr", frameType: FramePing, payload: &ping},
		{name: "agent_event", frameType: FrameAgentEvent, payload: evt},
		{name: "agent_event_ptr", frameType: FrameAgentEvent, payload: &evt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := marshalWSFrameTo(dirty, tc.frameType, tc.payload)
			if err != nil {
				t.Fatalf("marshalWSFrameTo error: %v", err)
			}
			want, err := json.Marshal(wsWireFrame{Type: tc.frameType, Payload: tc.payload})
			if err != nil {
				t.Fatalf("json.Marshal error: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		})
	}
}

func TestR28fUnmarshalAgentEventIntEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantSeq int64
		wantDur int64
		wantErr bool
	}{
		{
			name:    "positive",
			raw:     `{"taskId":"t1","dispatchSeq":42,"type":"chunk","chunk":"ok","durationMs":128}`,
			wantSeq: 42,
			wantDur: 128,
		},
		{
			name:    "zero",
			raw:     `{"taskId":"t1","dispatchSeq":0,"type":"done","durationMs":0}`,
			wantSeq: 0,
			wantDur: 0,
		},
		{
			name:    "negative",
			raw:     `{"taskId":"t1","dispatchSeq":-3,"type":"error","durationMs":-1}`,
			wantSeq: -3,
			wantDur: -1,
		},
		{
			name:    "max_int64_fallback",
			raw:     `{"taskId":"t1","dispatchSeq":9223372036854775807,"type":"done","durationMs":9223372036854775807}`,
			wantSeq: math.MaxInt64,
			wantDur: math.MaxInt64,
		},
		{
			name:    "overflow_err",
			raw:     `{"taskId":"t1","dispatchSeq":9223372036854775808,"type":"done"}`,
			wantErr: true,
		},
		{
			name:    "float_err",
			raw:     `{"taskId":"t1","dispatchSeq":1.5,"type":"done"}`,
			wantErr: true,
		},
		{
			name:    "escaped_chunk_fallback",
			raw:     `{"taskId":"t1","dispatchSeq":5,"type":"chunk","chunk":"line1\nline2","durationMs":9}`,
			wantSeq: 5,
			wantDur: 9,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evt, err := unmarshalAgentEvent([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got evt=%+v", evt)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if evt.DispatchSeq != tc.wantSeq || evt.DurationMs != tc.wantDur {
				t.Fatalf("got seq=%d dur=%d, want seq=%d dur=%d", evt.DispatchSeq, evt.DurationMs, tc.wantSeq, tc.wantDur)
			}
		})
	}
}
