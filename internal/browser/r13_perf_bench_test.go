package browser

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestR13CDPCodecParity(t *testing.T) {
	cases := []string{
		`{"id":42,"result":{"ok":true,"nested":{"s":"a\"b}c"}}}`,
		`{"method":"Network.requestWillBeSent","params":{"url":"https://example.com"}}`,
		`{"id":7,"error":{"code":-32000,"message":"boom"}}`,
		`  { "params": [1,2,3], "method": "Page.loadEventFired" }  `,
		`{"method":"Escaped\"Method","params":{}}`,
	}
	for _, tc := range cases {
		raw := []byte(tc)
		var want cdpMessage
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("std unmarshal %q: %v", tc, err)
		}
		got, err := unmarshalCDPMessage(raw)
		if err != nil {
			t.Fatalf("unmarshalCDPMessage %q: %v", tc, err)
		}
		if got.ID != want.ID || got.Method != want.Method ||
			!bytes.Equal(bytes.TrimSpace(got.Result), bytes.TrimSpace(want.Result)) ||
			!bytes.Equal(bytes.TrimSpace(got.Params), bytes.TrimSpace(want.Params)) ||
			(got.Error == nil) != (want.Error == nil) {
			t.Fatalf("cdp mismatch for %q: got=%+v want=%+v", tc, got, want)
		}
		if got.Error != nil && (got.Error.Code != want.Error.Code || got.Error.Message != want.Error.Message) {
			t.Fatalf("cdp error mismatch: got=%+v want=%+v", got.Error, want.Error)
		}
	}
	reqBytes, err := marshalCDPRequest(99, "Accessibility.getFullAXTree", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(reqBytes) != `{"id":99,"method":"Accessibility.getFullAXTree"}` {
		t.Fatalf("unexpected marshaled request: %s", string(reqBytes))
	}
	if _, err := unmarshalCDPMessage([]byte(`{"id":"bad"}`)); err == nil {
		t.Fatal("expected error for non-integer id")
	}
}

func BenchmarkR13UnmarshalCDPResponse(b *testing.B) {
	raw := []byte(`{"id":42,"result":{"root":{"nodeId":1,"backendNodeId":2,"nodeType":9,"nodeName":"#document","localName":"","nodeValue":""}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, err := unmarshalCDPMessage(raw)
		if err != nil {
			b.Fatal(err)
		}
		if msg.ID != 42 || len(msg.Result) == 0 {
			b.Fatal("bad cdp response")
		}
	}
}

func BenchmarkR13UnmarshalCDPEvent(b *testing.B) {
	raw := []byte(`{"method":"Network.requestWillBeSent","params":{"requestId":"1000.1","loaderId":"ABCD","documentURL":"https://example.com/","request":{"url":"https://example.com/api","method":"GET"}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, err := unmarshalCDPMessage(raw)
		if err != nil {
			b.Fatal(err)
		}
		if msg.Method != "Network.requestWillBeSent" || len(msg.Params) == 0 {
			b.Fatal("bad cdp event")
		}
	}
}

func BenchmarkR13MarshalCDPRequestNoParams(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalCDPRequest(42, "Accessibility.getFullAXTree", nil)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR13MarshalCDPRequestWithParams(b *testing.B) {
	params := map[string]any{"type": "mousePressed", "x": 640, "y": 360, "button": "left", "clickCount": 1}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalCDPRequest(42, "Input.dispatchMouseEvent", params)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}
