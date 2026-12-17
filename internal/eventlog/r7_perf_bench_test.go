package eventlog

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"sort"
	"testing"
)

func makeR7BenchEvent(b *testing.B) (Event, ed25519.PrivateKey) {
	b.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte(`{"entityId":"msg_12345","text":"hello world from pebble eventlog"}`), 4)
	ev, err := SignEvent(priv, "msg:bot-alpha:ses_001", HLC{PhysicalMs: 1766000000000, Logical: 7}, "msg.created", payload)
	if err != nil {
		b.Fatal(err)
	}
	return ev, priv
}

func BenchmarkR7EventComputeID(b *testing.B) {
	ev, _ := makeR7BenchEvent(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, err := ev.ComputeID()
		if err != nil || id != ev.ID {
			b.Fatalf("compute id mismatch: %v", err)
		}
	}
}

func BenchmarkR7VerifyEvent(b *testing.B) {
	ev, _ := makeR7BenchEvent(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := VerifyEvent(ev); err != nil {
			b.Fatalf("verify failed: %v", err)
		}
	}
}

func makeR7BenchIDIndex(n int) (*idIndex, [][32]byte) {
	ids := make([][32]byte, n)
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint64(ids[i][0:8], uint64(i)*2654435761)
		binary.BigEndian.PutUint64(ids[i][8:16], uint64(i)^0x55aa55aa)
	}
	sort.Slice(ids, func(i, j int) bool {
		return bytes.Compare(ids[i][:], ids[j][:]) < 0
	})
	idx := &idIndex{}
	idx.load(ids)
	return idx, ids
}

func BenchmarkR7IDIndexContains(b *testing.B) {
	idx, ids := makeR7BenchIDIndex(10000)
	target := ids[len(ids)/2]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		found, ready := idx.contains(target)
		if !ready || !found {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkR7IDIndexFilterNew(b *testing.B) {
	idx, ids := makeR7BenchIDIndex(10000)
	batch := make([]Event, 64)
	for i := range batch {
		if i%2 == 0 {
			batch[i].ID = ids[i*100]
		} else {
			binary.BigEndian.PutUint64(batch[i].ID[0:8], uint64(999999+i))
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, ok := idx.filterNew(batch)
		if !ok || len(out) != 32 {
			b.Fatalf("unexpected filterNew len=%d ok=%v", len(out), ok)
		}
	}
}
