package execplane

import (
	"bytes"
	"io"
	"testing"
)

func TestR11FastMeshTurnFrameCBOREquivalence(t *testing.T) {
	cases := []meshTurnFrame{
		{Kind: meshTurnFrameChunk, TaskID: "t-1", DispatchSeq: 1, Text: "hello"},
		{Kind: meshTurnFrameToolUse, ReqID: "req-9", TaskID: "t-2", DispatchSeq: 123456, Text: "bash"},
		{Kind: meshTurnFrameCancel, TaskID: "t-3", DispatchSeq: -7},
		{Kind: meshTurnFrameStatus, Text: "running"},
		{Kind: meshTurnFrameStart, TaskID: "t-4", Start: &MeshTurnStartReq{TaskID: "t-4", Prompt: "hi"}},
	}
	for _, tc := range cases {
		var fastBuf bytes.Buffer
		if appendFastMeshTurnFrame(&fastBuf, &tc) {
			ref, err := meshTurnCBOREnc.Marshal(&tc)
			if err != nil {
				t.Fatalf("ref marshal: %v", err)
			}
			if !bytes.Equal(fastBuf.Bytes(), ref) {
				t.Fatalf("CBOR bytes differ for %+v:\nfast: %x\nref:  %x", tc, fastBuf.Bytes(), ref)
			}
		}
		var wire bytes.Buffer
		fw := &meshTurnFrameWriter{w: &wire}
		if err := fw.WriteFrame(tc); err != nil {
			t.Fatalf("WriteFrame: %v", err)
		}
		got, err := readMeshTurnFrame(bytes.NewReader(wire.Bytes()))
		if err != nil {
			t.Fatalf("readMeshTurnFrame: %v", err)
		}
		if got.Kind != tc.Kind || got.ReqID != tc.ReqID || got.TaskID != tc.TaskID || got.DispatchSeq != tc.DispatchSeq || got.Text != tc.Text {
			t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, tc)
		}
		if (got.Start == nil) != (tc.Start == nil) {
			t.Fatalf("Start presence mismatch")
		}
	}
}

func BenchmarkR11MeshTurnFrameWriteChunk(b *testing.B) {
	fw := &meshTurnFrameWriter{w: io.Discard}
	f := meshTurnFrame{
		Kind:        "chunk",
		TaskID:      "task-0195c1e2-9a1b-7000-8000-000000000001",
		DispatchSeq: 12,
		Text:        "Here is a streamed remote execution chunk with markdown and punctuation.\n",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fw.WriteFrame(f); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR11MeshTurnFrameReadChunk(b *testing.B) {
	var wire bytes.Buffer
	fw := &meshTurnFrameWriter{w: &wire}
	f := meshTurnFrame{
		Kind:        "chunk",
		TaskID:      "task-0195c1e2-9a1b-7000-8000-000000000001",
		DispatchSeq: 12,
		Text:        "Here is a streamed remote execution chunk with markdown and punctuation.\n",
	}
	if err := fw.WriteFrame(f); err != nil {
		b.Fatal(err)
	}
	raw := wire.Bytes()
	var r bytes.Reader
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Reset(raw)
		got, err := readMeshTurnFrame(&r)
		if err != nil || got.DispatchSeq != 12 {
			b.Fatalf("readMeshTurnFrame failed: %v %+v", err, got)
		}
	}
}
