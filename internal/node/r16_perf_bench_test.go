package node

import (
	"bot-hub/internal/desktop"
	"encoding/json"
	"reflect"
	"testing"
)

func TestR16ParityVideoClientMsgAndMarshals(t *testing.T) {
	cases := []string{
		`{"type":"ping","ts":1734567890123}`,
		`{"type":"qos_feedback","rttMs":14.25,"decodeMs":3.5,"decodedFps":59.94,"droppedFrames":2,"queueDepth":1}`,
		`{"type":"profile","preset":"balanced","maxWidth":1920,"maxHeight":1080}`,
		`{"type":"profile","preset":"custom_4k","maxWidth":3840,"maxHeight":2160,"extra":{"a":1}}`,
		`{"type":"keyframe"}`,
		`{}`,
	}
	for _, raw := range cases {
		var want videoClientMsg
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", raw, err)
		}
		got, err := parseVideoClientMsg([]byte(raw))
		if err != nil {
			t.Fatalf("parseVideoClientMsg(%s): %v", raw, err)
		}
		if got != want {
			t.Fatalf("parseVideoClientMsg(%s) = %+v, want %+v", raw, got, want)
		}
	}

	readyGot := marshalVideoReadyMsg(3, "hevc", "balanced", 60, 4500, "node/screencapturekit", "lan")
	readyWant, err := json.Marshal(map[string]any{
		"type":           "video_ready",
		"streamEpoch":    uint16(3),
		"codec":          "hevc",
		"preset":         "balanced",
		"fps":            60,
		"bitrateKbps":    4500,
		"backend":        "node/screencapturekit",
		"transportClass": "lan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(readyGot) != string(readyWant) {
		t.Fatalf("marshalVideoReadyMsg mismatch:\ngot:  %s\nwant: %s", readyGot, readyWant)
	}

	errGot := marshalVideoErrorMsg("screen_recording_denied", `permission "denied"`, false)
	errWant, err := json.Marshal(map[string]any{
		"type":      "error",
		"code":      "screen_recording_denied",
		"error":     `permission "denied"`,
		"retryable": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(errGot) != string(errWant) {
		t.Fatalf("marshalVideoErrorMsg mismatch:\ngot:  %s\nwant: %s", errGot, errWant)
	}
}

func TestR16ParityDesktopFastInputAndCommand(t *testing.T) {
	inputCases := []string{
		`{"slot":"main","event":{"kind":"move","nx":0.5125,"ny":0.7421,"pointerType":"mouse"}}`,
		`{"slot":"main","event":{"kind":"mouse_down","x":640,"y":360,"button":"left","buttons":1,"buttonsSet":true,"clickCount":1}}`,
		`{"event":{"kind":"scroll","dx":0,"dy":-12.5,"deltaX":0,"deltaY":-120,"scrollUnit":"pixel","relative":true}}`,
		`{"slot":"main","event":{"kind":"wheel","nx":0.5,"ny":0.5,"dx":3,"dy":0,"scrollUnit":"line"}}`,
		`{"slot":"main","event":{"kind":"wheel","nx":0.5,"ny":0.5,"dx":0,"dy":0,"scrollUnit":"pixel","phase":"ended","momentumPhase":"none"}}`,
		`{"slot":"main","event":{"kind":"wheel","nx":0.5,"ny":0.5,"dx":-4,"dy":16,"scrollUnit":"pixel","phase":"changed","momentumPhase":"began"}}`,
		`{"slot":"s1","event":{"kind":"key_down","key":"a","code":"KeyA","shift":true,"meta":true}}`,
		`{"slot":"s1","event":{"kind":"key_down","key":"a","modifiers":["shift","meta"]}}`,
		`{"slot":"main","event":{"kind":"click","x":640,"y":360,"app":"Google Chrome","windowId":"42","coordSpace":"screenshot_pixel","imageWidth":2560,"imageHeight":1600}}`,
		`{"slot":"main","event":{"kind":"click","x":120,"y":80,"app":"Safari","coordSpace":"window_logical"}}`,
		`{}`,
	}
	for _, raw := range inputCases {
		var want DesktopFastInputFrame
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", raw, err)
		}
		got, err := unmarshalDesktopFastInputFrame([]byte(raw))
		if err != nil {
			t.Fatalf("unmarshalDesktopFastInputFrame(%s): %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("unmarshalDesktopFastInputFrame(%s) = %+v, want %+v", raw, got, want)
		}
	}

	xVal, yVal := 640.5, 360.25
	roundTripFrames := []DesktopFastInputFrame{
		{
			Slot: "main",
			Event: desktop.UnifiedInput{
				Kind:        "click",
				X:           &xVal,
				Y:           &yVal,
				Button:      "left",
				ClickCount:  1,
				App:         "Google Chrome",
				WindowID:    "42",
				CoordSpace:  "screenshot_pixel",
				ImageWidth:  2560,
				ImageHeight: 1600,
			},
		},
		{
			Slot: "s1",
			Event: desktop.UnifiedInput{
				Kind:       "click",
				X:          &xVal,
				Y:          &yVal,
				App:        "Safari",
				CoordSpace: "window_logical",
			},
		},
		{
			Slot: "main",
			Event: desktop.UnifiedInput{
				Kind:          "wheel",
				X:             &xVal,
				Y:             &yVal,
				DX:            -4,
				DY:            16,
				ScrollUnit:    "pixel",
				Phase:         "changed",
				MomentumPhase: "began",
			},
		},
		{
			Slot: "main",
			Event: desktop.UnifiedInput{
				Kind:       "wheel",
				X:          &xVal,
				Y:          &yVal,
				DX:         3,
				DY:         0,
				ScrollUnit: "line",
			},
		},
	}
	for _, frame := range roundTripFrames {
		encoded, ok := appendDesktopFastInputFrameJSON(nil, frame)
		if !ok {
			t.Fatalf("appendDesktopFastInputFrameJSON(%+v) returned ok=false", frame)
		}
		got, err := unmarshalDesktopFastInputFrame(encoded)
		if err != nil {
			t.Fatalf("unmarshalDesktopFastInputFrame(%s): %v", encoded, err)
		}
		if !reflect.DeepEqual(got, frame) {
			t.Fatalf("fast input round-trip mismatch:\nencoded=%s\ngot  %+v\nwant %+v", encoded, got, frame)
		}
	}

	cmdCases := []string{
		`{"callId":"c-101","action":"exec","args":{"cmd":"ls -la","cwd":"/tmp"},"timeoutSec":30}`,
		`{"callId":"c-102","action":"desktop.screenshot"}`,
		`{"callId":"c-103","action":"fs.read","args":null,"timeoutSec":5}`,
		`{}`,
	}
	for _, raw := range cmdCases {
		var want Command
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", raw, err)
		}
		got, err := unmarshalCommand([]byte(raw))
		if err != nil {
			t.Fatalf("unmarshalCommand(%s): %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("unmarshalCommand(%s) = %+v, want %+v", raw, got, want)
		}
	}
}

func BenchmarkR16ParseVideoClientMsg(b *testing.B) {
	payload := []byte(`{"type":"qos_feedback","rttMs":14.25,"decodeMs":3.5,"decodedFps":59.94,"droppedFrames":2,"queueDepth":1,"preset":"balanced"}`)
	b.Run("Baseline_JSONUnmarshal", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var msg videoClientMsg
			_ = json.Unmarshal(payload, &msg)
		}
	})
	b.Run("Optimized_ZeroAlloc", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = parseVideoClientMsg(payload)
		}
	})
}

func BenchmarkR16MarshalVideoReadyMsg(b *testing.B) {
	b.Run("Baseline_MapJSONMarshal", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = json.Marshal(map[string]any{
				"type":           "video_ready",
				"streamEpoch":    uint16(3),
				"codec":          "hevc",
				"preset":         "balanced",
				"fps":            60,
				"bitrateKbps":    4500,
				"backend":        "node/screencapturekit",
				"transportClass": "lan",
			})
		}
	})
	b.Run("Optimized_DirectMarshal", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = marshalVideoReadyMsg(3, "hevc", "balanced", 60, 4500, "node/screencapturekit", "lan")
		}
	})
}

func BenchmarkR16UnmarshalDesktopFastInput(b *testing.B) {
	payload := []byte(`{"slot":"main","event":{"kind":"move","nx":0.5125,"ny":0.7421,"pointerType":"mouse"}}`)
	b.Run("Baseline_JSONUnmarshal", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var req DesktopFastInputFrame
			_ = json.Unmarshal(payload, &req)
		}
	})
	b.Run("Optimized_ZeroReflection", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = unmarshalDesktopFastInputFrame(payload)
		}
	})
}

func BenchmarkR16UnmarshalCommand(b *testing.B) {
	payload := []byte(`{"callId":"c-101","action":"exec","args":{"cmd":"ls -la","cwd":"/tmp"},"timeoutSec":30}`)
	b.Run("Baseline_JSONUnmarshal", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var cmd Command
			_ = json.Unmarshal(payload, &cmd)
		}
	})
	b.Run("Optimized_ZeroReflection", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = unmarshalCommand(payload)
		}
	})
}
