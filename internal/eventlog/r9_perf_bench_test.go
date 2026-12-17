package eventlog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func makeR9BenchReconcileMsg(b *testing.B, count int) reconcileMsg {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte(`{"entityId":"msg_99","text":"pebble reconcile payload for benchmark"}`), 3)
	evs := make([]wireEvent, count)
	for i := 0; i < count; i++ {
		ev, err := SignEvent(priv, "msg:bot-alpha:ses_001", HLC{PhysicalMs: 1766000000000 + int64(i), Logical: uint32(i)}, "msg.created", payload)
		if err != nil {
			b.Fatal(err)
		}
		evs[i] = toWireEvent(ev)
	}
	return reconcileMsg{Events: evs}
}

func BenchmarkR9ReconcileFrameRoundTripUncompressed(b *testing.B) {
	msg := makeR9BenchReconcileMsg(b, 64)
	var wire bytes.Buffer
	wire.Grow(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wire.Reset()
		if err := writeFramedCBORWithCompress(&wire, msg, false); err != nil {
			b.Fatal(err)
		}
		var out reconcileMsg
		if err := readFramedCBORWithCompress(&wire, &out, false); err != nil {
			b.Fatal(err)
		}
		if len(out.Events) != 64 {
			b.Fatalf("expected 64 events, got %d", len(out.Events))
		}
	}
}

func BenchmarkR9ReconcileFrameRoundTripCompressed(b *testing.B) {
	msg := makeR9BenchReconcileMsg(b, 64)
	var wire bytes.Buffer
	wire.Grow(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wire.Reset()
		if err := writeFramedCBORWithCompress(&wire, msg, true); err != nil {
			b.Fatal(err)
		}
		var out reconcileMsg
		if err := readFramedCBORWithCompress(&wire, &out, true); err != nil {
			b.Fatal(err)
		}
		if len(out.Events) != 64 {
			b.Fatalf("expected 64 events, got %d", len(out.Events))
		}
	}
}
