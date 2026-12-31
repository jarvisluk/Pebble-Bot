package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"testing"
)

func openBenchLog20261231e(b *testing.B) (*Log, [][32]byte) {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatalf("generate key: %v", err)
	}
	l, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatalf("open log: %v", err)
	}
	b.Cleanup(func() { _ = l.Close() })

	ctx := context.Background()
	const total = 512
	inputs := make([]LocalEventInput, total)
	payload := []byte(`{"step":1,"status":"ok"}`)
	for i := 0; i < total; i++ {
		inputs[i] = LocalEventInput{
			StreamID: fmt.Sprintf("sys:s%d", i%8),
			Kind:     "sys.event",
			Payload:  payload,
		}
	}
	evs, err := l.AppendLocalBatch(ctx, inputs)
	if err != nil {
		b.Fatalf("seed batch: %v", err)
	}
	ids := make([][32]byte, len(evs))
	for i := range evs {
		ids[i] = evs[i].ID
	}
	return l, ids
}

func BenchmarkPerf20261231e_GetEventsBatch_Single(b *testing.B) {
	l, ids := openBenchLog20261231e(b)
	ctx := context.Background()
	one := ids[:1]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := l.GetEventsBatch(ctx, one)
		if err != nil || len(out) != 1 {
			b.Fatalf("GetEventsBatch(1): len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkPerf20261231e_GetEventsBatch_256(b *testing.B) {
	l, ids := openBenchLog20261231e(b)
	ctx := context.Background()
	chunk := ids[:256]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := l.GetEventsBatch(ctx, chunk)
		if err != nil || len(out) != 256 {
			b.Fatalf("GetEventsBatch(256): len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkPerf20261231e_GetEventsBatch_512(b *testing.B) {
	l, ids := openBenchLog20261231e(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := l.GetEventsBatch(ctx, ids)
		if err != nil || len(out) != len(ids) {
			b.Fatalf("GetEventsBatch(512): len=%d err=%v", len(out), err)
		}
	}
}

func TestPerf20261231e_GetEventsBatch_SizesAndOrder(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	l, err := Open(filepath.Join(t.TempDir(), "eventlog.db"), priv)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })

	ctx := context.Background()
	const total = 300
	inputs := make([]LocalEventInput, total)
	for i := 0; i < total; i++ {
		inputs[i] = LocalEventInput{
			StreamID: fmt.Sprintf("sys:s%d", i%4),
			Kind:     "sys.event",
			Payload:  []byte(fmt.Sprintf(`{"i":%d}`, i)),
		}
	}
	evs, err := l.AppendLocalBatch(ctx, inputs)
	if err != nil {
		t.Fatalf("seed batch: %v", err)
	}
	ids := make([][32]byte, len(evs))
	for i := range evs {
		ids[i] = evs[i].ID
	}

	// Empty
	if out, err := l.GetEventsBatch(ctx, nil); err != nil || len(out) != 0 {
		t.Fatalf("empty: len=%d err=%v", len(out), err)
	}
	// Single present
	if out, err := l.GetEventsBatch(ctx, ids[5:6]); err != nil || len(out) != 1 || out[0].ID != ids[5] {
		t.Fatalf("single present: out=%v err=%v", len(out), err)
	}
	// Single missing
	var missing [32]byte
	missing[0] = 0xff
	if out, err := l.GetEventsBatch(ctx, [][32]byte{missing}); err != nil || len(out) != 0 {
		t.Fatalf("single missing: len=%d err=%v", len(out), err)
	}
	// Exact 256 in reverse order
	rev256 := make([][32]byte, 256)
	for i := 0; i < 256; i++ {
		rev256[i] = ids[255-i]
	}
	out256, err := l.GetEventsBatch(ctx, rev256)
	if err != nil || len(out256) != 256 {
		t.Fatalf("256: len=%d err=%v", len(out256), err)
	}
	for i := range out256 {
		if out256[i].ID != rev256[i] {
			t.Fatalf("256 order mismatch at %d", i)
		}
	}
	// >256 (300) + missing ID
	withMissing := append(append([][32]byte{}, ids...), missing)
	outAll, err := l.GetEventsBatch(ctx, withMissing)
	if err != nil || len(outAll) != len(ids) {
		t.Fatalf("300+missing: len=%d err=%v", len(outAll), err)
	}
	for i := range ids {
		if outAll[i].ID != ids[i] {
			t.Fatalf("300 order mismatch at %d", i)
		}
	}
}
