package syncer

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func BenchmarkPerf20261229f_ReadBoundedBodyPooledFixedLength(b *testing.B) {
	payload := bytes.Repeat([]byte(`{"path":"workspaces/bot-0/notes/item.md","size":1024}`), 320) // ~16 KiB
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	var r bytes.Reader
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Reset(payload)
		data, pb, tooLarge, err := readBoundedBodyPooled(&r, int64(len(payload)), maxJSONResponseBytes)
		if err != nil || tooLarge || len(data) != len(payload) {
			b.Fatalf("unexpected result: len=%d tooLarge=%v err=%v", len(data), tooLarge, err)
		}
		putSyncerBodyBuf(pb)
	}
}

func TestPerf20261229f_ReadBoundedBodyPooledFixedLength(t *testing.T) {
	t.Run("exact fit pooled", func(t *testing.T) {
		want := bytes.Repeat([]byte("a"), 4096)
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), int64(len(want)), 8192)
		defer putSyncerBodyBuf(pb)
		if err != nil || tooLarge || !bytes.Equal(data, want) {
			t.Fatalf("got len=%d tooLarge=%v err=%v", len(data), tooLarge, err)
		}
	})

	t.Run("extra byte within max", func(t *testing.T) {
		want := []byte("hello world!")
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), 5, 100)
		defer putSyncerBodyBuf(pb)
		if err != nil || tooLarge || !bytes.Equal(data, want) {
			t.Fatalf("got %q tooLarge=%v err=%v", string(data), tooLarge, err)
		}
	})

	t.Run("extra byte exceeds max", func(t *testing.T) {
		want := []byte("123456")
		_, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), 5, 5)
		defer putSyncerBodyBuf(pb)
		if err != nil || !tooLarge {
			t.Fatalf("expected tooLarge, got tooLarge=%v err=%v", tooLarge, err)
		}
	})

	t.Run("short read returns unexpected EOF", func(t *testing.T) {
		want := []byte("abc")
		data, pb, tooLarge, err := readBoundedBodyPooled(bytes.NewReader(want), 10, 100)
		defer putSyncerBodyBuf(pb)
		if !errors.Is(err, io.ErrUnexpectedEOF) || tooLarge || !bytes.Equal(data, want) {
			t.Fatalf("got %q tooLarge=%v err=%v", string(data), tooLarge, err)
		}
	})
}
