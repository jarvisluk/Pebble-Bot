package harness

import (
	"encoding/json"
	"testing"
)

func BenchmarkR13_ACPRPCMessageIsRequest(b *testing.B) {
	msg := rpcMessage{
		JSONRPC: "2.0",
		ID:      json.RawMessage(` 42 `),
		Method:  "session/request_permission",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !msg.isRequest() {
			b.Fatal("expected request")
		}
	}
}

func BenchmarkR13_MarshalACPRPCRequest(b *testing.B) {
	params := map[string]any{"sessionId": "sess_01", "modeId": "code"}
	b.Run("LegacyMap", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": i, "method": "session/set_mode", "params": params})
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
	b.Run("TypedStruct", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			raw, err := json.Marshal(buildACPRPCRequest(i, "session/set_mode", params))
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
}


func TestR13_ACPRPCWireParity(t *testing.T) {
	for _, tc := range []struct {
		msg  rpcMessage
		want bool
	}{
		{rpcMessage{ID: json.RawMessage(`1`), Method: "m"}, true},
		{rpcMessage{ID: json.RawMessage(` "req-1" `), Method: "m"}, true},
		{rpcMessage{ID: json.RawMessage(`null`), Method: "m"}, false},
		{rpcMessage{ID: json.RawMessage(`  null  `), Method: "m"}, false},
		{rpcMessage{ID: nil, Method: "m"}, false},
		{rpcMessage{ID: json.RawMessage(`1`), Method: ""}, false},
	} {
		if got := tc.msg.isRequest(); got != tc.want {
			t.Fatalf("isRequest(%+v) = %v, want %v", tc.msg, got, tc.want)
		}
	}

	reqRaw, err := json.Marshal(buildACPRPCRequest(7, "session/set_mode", map[string]any{"modeId": "code"}))
	if err != nil {
		t.Fatal(err)
	}
	var reqMap map[string]any
	if err := json.Unmarshal(reqRaw, &reqMap); err != nil {
		t.Fatal(err)
	}
	if reqMap["jsonrpc"] != "2.0" || reqMap["id"] != float64(7) || reqMap["method"] != "session/set_mode" {
		t.Fatalf("unexpected request JSON: %s", reqRaw)
	}
	if _, ok := reqMap["params"]; !ok {
		t.Fatalf("expected params in request JSON: %s", reqRaw)
	}

	noParamsRaw, err := json.Marshal(buildACPRPCRequest(8, "ping", nil))
	if err != nil {
		t.Fatal(err)
	}
	legacyNoParamsRaw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 8, "method": "ping", "params": nil})
	if err != nil {
		t.Fatal(err)
	}
	var noParamsMap, legacyNoParamsMap map[string]any
	if err := json.Unmarshal(noParamsRaw, &noParamsMap); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(legacyNoParamsRaw, &legacyNoParamsMap); err != nil {
		t.Fatal(err)
	}
	if len(noParamsMap) != len(legacyNoParamsMap) {
		t.Fatalf("key count mismatch: got %s, legacy %s", noParamsRaw, legacyNoParamsRaw)
	}
	if v, ok := noParamsMap["params"]; !ok || v != nil {
		t.Fatalf("expected params=null to match legacy map: %s", noParamsRaw)
	}

	errRaw, err := json.Marshal(rpcOutError{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`9`),
		Error:   rpcOutErrorBody{Code: -32601, Message: "method not found"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var errMap map[string]any
	if err := json.Unmarshal(errRaw, &errMap); err != nil {
		t.Fatal(err)
	}
	if errMap["jsonrpc"] != "2.0" || errMap["id"] != float64(9) {
		t.Fatalf("unexpected error JSON: %s", errRaw)
	}
}
