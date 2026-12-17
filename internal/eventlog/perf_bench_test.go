package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"math"
	"path/filepath"
	"testing"
)

func TestCanonicalBytesMatchesCBORLibrary(t *testing.T) {
	var author [32]byte
	for i := range author {
		author[i] = byte(i * 7)
	}
	cases := []Event{
		{StreamID: "s", HLC: HLC{PhysicalMs: 0, Logical: 0}, AuthorPeer: author, Kind: "k", Payload: nil},
		{StreamID: "project:alpha", HLC: HLC{PhysicalMs: 23, Logical: 23}, AuthorPeer: author, Kind: "project.updated", Payload: []byte{}},
		{StreamID: "project:beta", HLC: HLC{PhysicalMs: 24, Logical: 24}, AuthorPeer: author, Kind: "project.updated", Payload: bytes.Repeat([]byte("x"), 24)},
		{StreamID: "project:gamma", HLC: HLC{PhysicalMs: 256, Logical: 256}, AuthorPeer: author, Kind: "msg.created", Payload: bytes.Repeat([]byte("y"), 300)},
		{StreamID: "project:delta", HLC: HLC{PhysicalMs: 65536, Logical: 65536}, AuthorPeer: author, Kind: "bot.updated", Payload: bytes.Repeat([]byte("z"), 70000)},
		{StreamID: "project:neg1", HLC: HLC{PhysicalMs: -1, Logical: math.MaxUint32}, AuthorPeer: author, Kind: "task.updated", Payload: []byte("neg")},
		{StreamID: "project:neg24", HLC: HLC{PhysicalMs: -24, Logical: 1}, AuthorPeer: author, Kind: "task.updated", Payload: []byte("neg24")},
		{StreamID: "project:neg25", HLC: HLC{PhysicalMs: -25, Logical: 2}, AuthorPeer: author, Kind: "task.updated", Payload: []byte("neg25")},
		{StreamID: "project:min64", HLC: HLC{PhysicalMs: math.MinInt64, Logical: 3}, AuthorPeer: author, Kind: "task.updated", Payload: []byte("min")},
		{StreamID: "project:max64", HLC: HLC{PhysicalMs: math.MaxInt64, Logical: 4}, AuthorPeer: author, Kind: "task.updated", Payload: []byte("max")},
	}
	for i, ev := range cases {
		got, err := ev.CanonicalBytes()
		if err != nil {
			t.Fatalf("case %d CanonicalBytes: %v", i, err)
		}
		payload := ev.Payload
		if payload == nil {
			payload = []byte{}
		}
		want, err := cborEncMode.Marshal(canonicalEventBody{
			StreamID:   ev.StreamID,
			HLCMs:      ev.HLC.PhysicalMs,
			HLCSeq:     ev.HLC.Logical,
			AuthorPeer: ev.AuthorPeer,
			Kind:       ev.Kind,
			Payload:    payload,
		})
		if err != nil {
			t.Fatalf("case %d cborEncMode.Marshal: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("case %d mismatch:\n got=%x\nwant=%x", i, got, want)
		}
	}
}

func BenchmarkEventCanonicalBytes(b *testing.B) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	ev, err := SignEvent(priv, "project:bench", HLC{PhysicalMs: 1700000000000, Logical: 7}, "project.updated", []byte(`{"entityId":"bench","data":"hello world"}`))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := ev.CanonicalBytes()
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkRebuildProjections_500(b *testing.B) {
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	log, err := Open(filepath.Join(b.TempDir(), "events.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer log.Close()

	inputs := make([]LocalEventInput, 500)
	for i := range inputs {
		ent := fmt.Sprintf("ent-%02d", i%50)
		payload, _ := EncodeEntityPayload(EntityPayload{
			EntityID:   ent,
			OriginHost: "host-a",
			RootCommit: "0123456789abcdef0123456789abcdef01234567",
			Data:       []byte(fmt.Sprintf(`{"v":%d}`, i)),
		})
		inputs[i] = LocalEventInput{
			StreamID: "project:" + ent,
			Kind:     "project.updated",
			Payload:  payload,
		}
	}
	if _, err := log.AppendLocalBatch(ctx, inputs); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := log.RebuildProjections(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendBatch_200Projected(b *testing.B) {
	ctx := context.Background()
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	srcLog, err := Open(filepath.Join(b.TempDir(), "src.db"), privA)
	if err != nil {
		b.Fatal(err)
	}
	defer srcLog.Close()

	inputs := make([]LocalEventInput, 200)
	for i := range inputs {
		ent := fmt.Sprintf("bot-%02d", i%25)
		payload, _ := EncodeEntityPayload(EntityPayload{
			EntityID:   ent,
			OriginHost: "host-a",
			Data:       []byte(fmt.Sprintf(`{"step":%d}`, i)),
		})
		inputs[i] = LocalEventInput{
			StreamID: "bot:" + ent,
			Kind:     "bot.updated",
			Payload:  payload,
		}
	}
	events, err := srcLog.AppendLocalBatch(ctx, inputs)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		dstLog, err := Open(filepath.Join(b.TempDir(), fmt.Sprintf("dst-%d.db", i)), privB)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		n, err := dstLog.AppendBatch(ctx, events)
		b.StopTimer()
		_ = dstLog.Close()
		if err != nil || n != len(events) {
			b.Fatalf("AppendBatch: n=%d err=%v", n, err)
		}
	}
}

func BenchmarkAppendDuplicate(b *testing.B) {
	ctx := context.Background()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	log, err := Open(filepath.Join(b.TempDir(), "dup.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer log.Close()

	ev, err := log.AppendLocal(ctx, "msg:chat1", "msg.created", []byte(`{"id":"m1","text":"hi"}`))
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		inserted, err := log.Append(ctx, ev)
		if err != nil || inserted {
			b.Fatalf("Append dup: inserted=%v err=%v", inserted, err)
		}
	}
}

func BenchmarkReadFramedCBORCompressed(b *testing.B) {
	ids := make([][32]byte, 64)
	for i := range ids {
		ids[i][0] = byte(i)
		ids[i][31] = byte(i * 3)
	}
	msg := reconcileMsg{
		WantIDs: ids,
	}
	var wire bytes.Buffer
	if err := writeFramedCBORWithCompress(&wire, msg, true); err != nil {
		b.Fatal(err)
	}
	raw := wire.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var dst reconcileMsg
		if err := readFramedCBORWithCompress(bytes.NewReader(raw), &dst, true); err != nil {
			b.Fatal(err)
		}
	}
}
