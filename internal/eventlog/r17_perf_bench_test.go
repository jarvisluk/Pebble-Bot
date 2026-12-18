package eventlog

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func r17BaselineWriteFramedCBOR(w io.Writer, v any) error {
	raw, err := cborEncMode.Marshal(v)
	if err != nil {
		return err
	}
	frameBuf := reconcileFrameBufPool.Get().(*bytes.Buffer)
	frameBuf.Reset()
	defer func() {
		if frameBuf.Cap() <= reconcileMaxPooledBufBytes {
			reconcileFrameBufPool.Put(frameBuf)
		}
	}()
	var hdr [4]byte
	frameBuf.Write(hdr[:])
	frameBuf.Write(raw)
	out := frameBuf.Bytes()
	binary.BigEndian.PutUint32(out[:4], uint32(len(raw)))
	_, err = w.Write(out)
	return err
}

func makeR17SampleReconcileMsg(eventCount int) reconcileMsg {
	events := make([]wireEvent, eventCount)
	for i := range events {
		var id, peer [32]byte
		binary.BigEndian.PutUint64(id[:8], uint64(i+1))
		binary.BigEndian.PutUint64(peer[:8], 0xdeadbeef)
		events[i] = wireEvent{
			ID:         id,
			StreamID:   "bot:alpha",
			HLCMs:      1734500000000 + int64(i),
			HLCSeq:     uint32(i),
			AuthorPeer: peer,
			Kind:       "msg.created",
			Payload:    []byte(`{"entityId":"msg_123","originHost":"mac-mini","data":"aGVsbG8gd29ybGQ="}`),
			Sig:        make([]byte, 64),
		}
	}
	return reconcileMsg{Events: events}
}

func TestR17WriteFramedCBORParity(t *testing.T) {
	msg := makeR17SampleReconcileMsg(16)
	var baseBuf, optBuf bytes.Buffer
	if err := r17BaselineWriteFramedCBOR(&baseBuf, &msg); err != nil {
		t.Fatal(err)
	}
	if err := writeFramedCBORWithCompress(&optBuf, &msg, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(baseBuf.Bytes(), optBuf.Bytes()) {
		t.Fatalf("framed CBOR output mismatch: base=%dB opt=%dB", baseBuf.Len(), optBuf.Len())
	}
	var decoded reconcileMsg
	if err := readFramedCBORWithCompress(bytes.NewReader(optBuf.Bytes()), &decoded, false); err != nil {
		t.Fatalf("readFramedCBORWithCompress failed: %v", err)
	}
	if len(decoded.Events) != len(msg.Events) {
		t.Fatalf("decoded event count mismatch: got %d want %d", len(decoded.Events), len(msg.Events))
	}
}

func BenchmarkR17WriteFramedCBOR_BaselineMarshal(b *testing.B) {
	msg := makeR17SampleReconcileMsg(64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := r17BaselineWriteFramedCBOR(io.Discard, &msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR17WriteFramedCBOR_OptimizedPooledEncoder(b *testing.B) {
	msg := makeR17SampleReconcileMsg(64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeFramedCBORWithCompress(io.Discard, &msg, false); err != nil {
			b.Fatal(err)
		}
	}
}
