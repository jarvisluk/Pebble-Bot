package eventlog

import (
	"crypto/sha256"
	"encoding/binary"
	"testing"
)

func BenchmarkR14_HLC_EncodeSortableHex(b *testing.B) {
	h := HLC{PhysicalMs: 1734567890123, Logical: 42}
	for i := range h.Peer {
		h.Peer[i] = byte(i * 7)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := h.EncodeSortableHex()
		if len(s) != HLCEncodedSize*2 {
			b.Fatal("bad len")
		}
	}
}

func BenchmarkR14_HLC_DecodeHLCHex(b *testing.B) {
	h := HLC{PhysicalMs: 1734567890123, Logical: 42}
	for i := range h.Peer {
		h.Peer[i] = byte(i * 7)
	}
	hexStr := h.EncodeSortableHex()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := DecodeHLCHex(hexStr)
		if err != nil || got != h {
			b.Fatal("decode mismatch")
		}
	}
}

func BenchmarkR14_HLC_String(b *testing.B) {
	h := HLC{PhysicalMs: 1734567890123, Logical: 42}
	for i := range h.Peer {
		h.Peer[i] = byte(i * 7)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s := h.String(); len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR14_IDIndex_AddBatch(b *testing.B) {
	base := make([][32]byte, 2048)
	var raw [8]byte
	for i := range base {
		binary.LittleEndian.PutUint64(raw[:], uint64(i))
		base[i] = sha256.Sum256(raw[:])
	}
	batch := make([][32]byte, 64)
	for i := range batch {
		binary.LittleEndian.PutUint64(raw[:], uint64(10000+i))
		batch[i] = sha256.Sum256(raw[:])
	}
	var idx idIndex
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		idx.load(base)
		b.StartTimer()
		idx.addBatch(batch)
	}
}
