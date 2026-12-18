package node

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

func TestR13WSFrameCodecParity(t *testing.T) {
	cases := []string{
		`{"type":"ping"}`,
		`{"type":"agent_event","payload":{"taskId":"t1","msg":"hello \"world\" {}"}}`,
		`  { "payload" : [1, 2, {"a":"b"}], "type" : "rpc_result", "extra": true }  `,
		`{"type":"custom\"escaped","payload":{"ok":true}}`,
		`{"type":"html<tag>&amp;","payload":{"x":1}}`,
		`{}`,
	}
	for _, tc := range cases {
		raw := []byte(tc)
		var want WSFrame
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("std unmarshal %q: %v", tc, err)
		}
		got, err := unmarshalWSFrame(raw)
		if err != nil {
			t.Fatalf("unmarshalWSFrame %q: %v", tc, err)
		}
		if got.Type != want.Type || !bytes.Equal(bytes.TrimSpace(got.Payload), bytes.TrimSpace(want.Payload)) {
			t.Fatalf("unmarshalWSFrame mismatch for %q: got=%+v want=%+v", tc, got, want)
		}
		mGot, err := marshalRawWSFrame(got)
		if err != nil {
			t.Fatalf("marshalRawWSFrame %q: %v", tc, err)
		}
		var roundTrip WSFrame
		if err := json.Unmarshal(mGot, &roundTrip); err != nil {
			t.Fatalf("roundtrip unmarshal %q -> %q: %v", tc, string(mGot), err)
		}
		if roundTrip.Type != want.Type {
			t.Fatalf("roundtrip type mismatch: got %q want %q", roundTrip.Type, want.Type)
		}
	}
	if _, err := unmarshalWSFrame([]byte(`{"type":123}`)); err == nil {
		t.Fatal("expected error for non-string type")
	}
	if _, err := marshalRawWSFrame(WSFrame{Type: "ping", Payload: json.RawMessage(`{invalid`)}); err == nil {
		t.Fatal("expected error for invalid raw payload")
	}
}

func TestR13ValidPermsAndIntersect(t *testing.T) {
	got := ValidPerms([]string{" agent ", "files", "bogus", "desktop", "exec", "files"})
	want := []string{PermFiles, PermExec, PermDesktop, PermAgent}
	if !slices.Equal(got, want) {
		t.Fatalf("ValidPerms got=%v want=%v", got, want)
	}
	if ValidPerms([]string{"bogus"}) != nil {
		t.Fatal("expected nil for empty valid perms")
	}
	if got := IntersectPermissionMode("Auto", "EDIT"); got != "ask" {
		t.Fatalf("IntersectPermissionMode got=%q want=ask", got)
	}
	if got := IntersectPermissionMode("PLAN", "auto"); got != "plan" {
		t.Fatalf("IntersectPermissionMode got=%q want=plan", got)
	}
	if got := IntersectPermissionMode("", "bogus"); got != "plan" {
		t.Fatalf("IntersectPermissionMode unknown ceiling got=%q want=plan", got)
	}
}

func BenchmarkR13ValidPerms(b *testing.B) {
	in := []string{" desktop ", "exec", "files", "unknown", "agent", "exec"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := ValidPerms(in)
		if len(out) != 4 {
			b.Fatalf("unexpected len %d", len(out))
		}
	}
}

func BenchmarkR13IntersectPermissionMode(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := IntersectPermissionMode("Auto", "Ask")
		if got != "ask" {
			b.Fatalf("unexpected %q", got)
		}
	}
}

func BenchmarkR13UnmarshalWSFrame(b *testing.B) {
	raw := []byte(`{"type":"agent_event","payload":{"taskId":"task_123456","type":"tool_use","toolName":"Read","toolInput":"{\"path\":\"/Users/zippy/project/main.go\"}","timestamp":1734500000}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		frame, err := unmarshalWSFrame(raw)
		if err != nil {
			b.Fatal(err)
		}
		if frame.Type != "agent_event" || len(frame.Payload) == 0 {
			b.Fatal("bad frame")
		}
	}
}

func BenchmarkR13MarshalRawWSFrame(b *testing.B) {
	frame := WSFrame{
		Type:    "agent_event",
		Payload: json.RawMessage(`{"taskId":"task_123456","type":"tool_use","toolName":"Read","toolInput":"{\"path\":\"/Users/zippy/project/main.go\"}"}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalRawWSFrame(frame)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}
