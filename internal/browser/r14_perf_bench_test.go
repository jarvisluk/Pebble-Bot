package browser

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestR14MarshalCDPRequestMapParamsParity(t *testing.T) {
	cases := []struct {
		name   string
		method string
		params any
	}{
		{
			name:   "mouse_event",
			method: "Input.dispatchMouseEvent",
			params: map[string]any{
				"type":       "mousePressed",
				"x":          120.5,
				"y":          340.0,
				"button":     "left",
				"clickCount": 1,
				"modifiers":  int64(4),
				"shift":      true,
				"extra":      nil,
			},
		},
		{
			name:   "escaped_string",
			method: "Page.navigate",
			params: map[string]any{
				"url": "https://example.com/?a=1&b=<tag>\"q\"\n\u2028",
			},
		},
		{
			name:   "empty_map",
			method: "Page.enable",
			params: map[string]any{},
		},
		{
			name:   "nested_fallback",
			method: "Runtime.callFunctionOn",
			params: map[string]any{
				"objectId":  "obj-1",
				"arguments": []map[string]any{{"value": 1}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := marshalCDPRequest(42, tc.method, tc.params)
			if err != nil {
				t.Fatalf("marshalCDPRequest error: %v", err)
			}
			want, err := json.Marshal(cdpRequest{ID: 42, Method: tc.method, Params: tc.params})
			if err != nil {
				t.Fatalf("json.Marshal error: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("wire mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		})
	}
}

func BenchmarkR14MarshalCDPRequestMapParams(b *testing.B) {
	params := map[string]any{
		"type":       "mousePressed",
		"x":          120.5,
		"y":          340.0,
		"button":     "left",
		"clickCount": 1,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalCDPRequest(42, "Input.dispatchMouseEvent", params)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14UnmarshalCDPMessageEvent(b *testing.B) {
	raw := []byte(`{"method":"Page.frameNavigated","params":{"frame":{"id":"F1","url":"https://example.com"}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, err := unmarshalCDPMessage(raw)
		if err != nil || msg.Method != "Page.frameNavigated" {
			b.Fatal(err)
		}
	}
}
