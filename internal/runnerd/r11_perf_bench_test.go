package runnerd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestR11FastStreamFrameDecodeEquivalence(t *testing.T) {
	cases := []Frame{
		{Kind: FrameText, RunID: "run-1", Seq: 1, Text: "hello world"},
		{Kind: FrameText, RunID: "run-2", Seq: 42, Text: "quote \"hi\" \\slash\n\t\r"},
		{Kind: FrameThought, RunID: "run-3", Seq: 99, Text: "thinking..."},
		{Kind: FrameToolUse, RunID: "run-4", Seq: 100, ToolName: "bash"},
		{Kind: FrameTextBreak, RunID: "run-5", Seq: 101},
		{Kind: FrameSteerConsumed, RunID: "run-6", Seq: 102},
		{Kind: FrameText, RunID: "run-7", Seq: 103, Text: "unicode \u003chtml\u003e & emoji 🚀"},
		{Kind: FrameErr, RunID: "run-8", Error: "boom", ErrorCode: "E_BOOM"},
	}
	for _, tc := range cases {
		var wire bytes.Buffer
		if err := encodeLengthPrefixedFrame(&wire, &tc); err != nil {
			t.Fatalf("encode %+v: %v", tc, err)
		}
		got, err := readFrame(bytes.NewReader(wire.Bytes()))
		if err != nil {
			t.Fatalf("readFrame %+v: %v", tc, err)
		}
		if got.Kind != tc.Kind || got.RunID != tc.RunID || got.Seq != tc.Seq || got.Text != tc.Text || got.ToolName != tc.ToolName || got.Error != tc.Error || got.ErrorCode != tc.ErrorCode {
			t.Fatalf("mismatch:\ngot:  %+v\nwant: %+v", got, tc)
		}
	}
	// Verify fallback on malformed JSON returns error rather than silently succeeding.
	bad := []byte(`{"kind":"text","seq":bad}`)
	var badWire bytes.Buffer
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(bad)))
	badWire.Write(hdr[:])
	badWire.Write(bad)
	if _, err := readFrame(bytes.NewReader(badWire.Bytes())); err == nil {
		t.Fatal("expected error on malformed JSON frame")
	}
	// Verify \uXXXX escape falls back to json.Unmarshal cleanly.
	uni := []byte(`{"kind":"text","runId":"r1","seq":7,"text":"a\u0020b"}`)
	var uniWire bytes.Buffer
	binary.BigEndian.PutUint32(hdr[:], uint32(len(uni)))
	uniWire.Write(hdr[:])
	uniWire.Write(uni)
	got, err := readFrame(bytes.NewReader(uniWire.Bytes()))
	if err != nil {
		t.Fatalf("readFrame unicode escape: %v", err)
	}
	var want Frame
	_ = json.Unmarshal(uni, &want)
	if got.Text != want.Text || got.Seq != want.Seq {
		t.Fatalf("unicode escape mismatch: got %+v want %+v", got, want)
	}
}

func BenchmarkR11ReadFrameText(b *testing.B) {
	var wire bytes.Buffer
	f := Frame{
		Kind:  FrameText,
		RunID: "run-0195c1e2-9a1b-7000-8000-000000000001",
		Seq:   42,
		Text:  "Here is a typical streamed assistant delta chunk with some code `fmt.Println(\"hi\")` and newline.\n",
	}
	if err := encodeLengthPrefixedFrame(&wire, &f); err != nil {
		b.Fatal(err)
	}
	raw := wire.Bytes()
	var r bytes.Reader
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Reset(raw)
		got, err := readFrame(&r)
		if err != nil || got.Seq != 42 {
			b.Fatalf("readFrame failed: %v %+v", err, got)
		}
	}
}

func BenchmarkR11ReadFrameThought(b *testing.B) {
	var wire bytes.Buffer
	f := Frame{
		Kind:  FrameThought,
		RunID: "run-0195c1e2-9a1b-7000-8000-000000000001",
		Seq:   108,
		Text:  "Checking the hot path allocation profile before applying the fast decoder.",
	}
	if err := encodeLengthPrefixedFrame(&wire, &f); err != nil {
		b.Fatal(err)
	}
	raw := wire.Bytes()
	var r bytes.Reader
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Reset(raw)
		got, err := readFrame(&r)
		if err != nil || got.Kind != FrameThought {
			b.Fatalf("readFrame failed: %v %+v", err, got)
		}
	}
}
