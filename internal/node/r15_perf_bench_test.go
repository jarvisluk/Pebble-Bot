package node

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestR15WSFastCodecsEquivalence(t *testing.T) {
	cmd := Command{
		CallID:     "call_12345",
		Action:     "exec",
		Args:       json.RawMessage(`{"command":"go test ./...","cwd":"/tmp"}`),
		TimeoutSec: 60,
	}
	wantCmd, err := json.Marshal(wsWireFrame{Type: FrameRPCCall, Payload: cmd})
	if err != nil {
		t.Fatal(err)
	}
	gotCmd, err := marshalWSFrame(FrameRPCCall, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotCmd, wantCmd) {
		t.Fatalf("Command marshal mismatch:\ngot:  %s\nwant: %s", gotCmd, wantCmd)
	}

	res := Result{
		CallID:   "call_12345",
		NodeID:   "mac-mini",
		OK:       true,
		Output:   "PASS\nok bot-hub/internal/node 1.23s\n",
		ExitCode: 0,
	}
	wantRes, err := json.Marshal(wsWireFrame{Type: FrameRPCResult, Payload: res})
	if err != nil {
		t.Fatal(err)
	}
	gotRes, err := marshalWSFrame(FrameRPCResult, res)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotRes, wantRes) {
		t.Fatalf("Result marshal mismatch:\ngot:  %s\nwant: %s", gotRes, wantRes)
	}

	// Verify fast Result unmarshal.
	resPayload, _ := json.Marshal(Result{
		CallID:     "call_999",
		NodeID:     "mac-mini",
		OK:         true,
		Output:     "all green",
		MimeType:   "text/plain",
		ExitCode:   0,
		SavedPath:  "/tmp/out.txt",
		DataBase64: "SGVsbG8=",
	})
	var wantDecRes Result
	_ = json.Unmarshal(resPayload, &wantDecRes)
	gotDecRes, err := unmarshalRPCResult(resPayload)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDecRes, wantDecRes) {
		t.Fatalf("Result unmarshal mismatch:\ngot:  %+v\nwant: %+v", gotDecRes, wantDecRes)
	}

	// Verify fast WSPingPayload unmarshal.
	active := 3
	batt := false
	probed := true
	warm := true
	pingPayload, _ := json.Marshal(WSPingPayload{
		Timestamp:       1766000000123,
		PriorityTier:    "primary",
		PriorityWeight:  100,
		ActiveTaskCount: &active,
		OnBattery:       &batt,
		HarnessesProbed: &probed,
		EmbeddingWarm:   &warm,
	})
	var wantPing WSPingPayload
	_ = json.Unmarshal(pingPayload, &wantPing)
	gotPing, err := unmarshalWSPingPayload(pingPayload)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotPing, wantPing) {
		t.Fatalf("WSPingPayload unmarshal mismatch:\ngot:  %+v\nwant: %+v", gotPing, wantPing)
	}
}

func BenchmarkR15_MarshalRPCResultFrame_Before(b *testing.B) {
	res := Result{
		CallID:     "call_12345678",
		NodeID:     "mac-mini-01",
		OK:         true,
		Output:     "ok bot-hub/internal/node 1.24s",
		MimeType:   "text/plain",
		DataBase64: "SGVsbG8gV29ybGQh",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := json.Marshal(wsWireFrame{Type: FrameRPCResult, Payload: res}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_MarshalRPCResultFrame_After(b *testing.B) {
	res := Result{
		CallID:     "call_12345678",
		NodeID:     "mac-mini-01",
		OK:         true,
		Output:     "ok bot-hub/internal/node 1.24s",
		MimeType:   "text/plain",
		DataBase64: "SGVsbG8gV29ybGQh",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := marshalWSFrame(FrameRPCResult, res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UnmarshalRPCResult_Before(b *testing.B) {
	raw := []byte(`{"callId":"call_12345678","nodeId":"mac-mini-01","ok":true,"output":"ok bot-hub/internal/node 1.24s","mimeType":"text/plain","dataBase64":"SGVsbG8gV29ybGQh"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var r Result
		if err := json.Unmarshal(raw, &r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UnmarshalRPCResult_After(b *testing.B) {
	raw := []byte(`{"callId":"call_12345678","nodeId":"mac-mini-01","ok":true,"output":"ok bot-hub/internal/node 1.24s","mimeType":"text/plain","dataBase64":"SGVsbG8gV29ybGQh"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := unmarshalRPCResult(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UnmarshalWSPing_Before(b *testing.B) {
	raw := []byte(`{"ts":1766000000123,"priorityTier":"primary","priorityWeight":100,"activeTaskCount":2,"onBattery":false,"harnessesProbed":true,"embeddingWarm":true}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var p WSPingPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UnmarshalWSPing_After(b *testing.B) {
	raw := []byte(`{"ts":1766000000123,"priorityTier":"primary","priorityWeight":100,"activeTaskCount":2,"onBattery":false,"harnessesProbed":true,"embeddingWarm":true}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := unmarshalWSPingPayload(raw); err != nil {
			b.Fatal(err)
		}
	}
}
