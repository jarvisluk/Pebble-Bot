package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR10_GuardMiddleware_OriginAndAuth(b *testing.B) {
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", APIToken: "r10-secret-token-value-123456"})
	noop := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := srv.guard(noop)

	req := httptest.NewRequest(http.MethodGet, "/api/bots/bot-01/messages?limit=50", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Origin", "http://127.0.0.1:3789")
	req.Header.Set("Authorization", "Bearer r10-secret-token-value-123456")
	req.Header.Set(protocol.HeaderProtocol, "2")
	req.Header.Set(protocol.HeaderClient, "web")
	req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("guard returned %d: %s", rec.Code, rec.Body.String())
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("guard returned %d", w.Code)
		}
	}
}

func BenchmarkR10_WriteJSON(b *testing.B) {
	type sampleResp struct {
		OK      bool     `json:"ok"`
		BotID   string   `json:"botId"`
		Count   int      `json:"count"`
		Tags    []string `json:"tags"`
		Version string   `json:"version"`
	}
	payload := sampleResp{
		OK:      true,
		BotID:   "bot-alpha",
		Count:   42,
		Tags:    []string{"fast", "reliable", "channel"},
		Version: protocol.AppVersion,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		writeJSON(w, http.StatusOK, payload)
	}
}

func BenchmarkR10_GzipRequestBody(b *testing.B) {
	rawPayload := bytes.Repeat([]byte(`{"text":"hello pebble performance round 10","ok":true}`), 32)
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(rawPayload)
	_ = gzw.Close()
	compressed := gzBuf.Bytes()

	noop := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		w.WriteHeader(http.StatusOK)
	})
	h := withGzip(noop)

	b.ReportAllocs()
	b.SetBytes(int64(len(rawPayload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/bots/b1/message", bytes.NewReader(compressed))
		req.Header.Set("Content-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkR10_CleanAPIPath_AlreadyClean(b *testing.B) {
	paths := []string{
		"/api/bots/bot-01/messages",
		"/api/status",
		"/api/bootstrap",
		"/api/nodes/ws",
		"/api/update/self-bundle",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := paths[i%len(paths)]
		if got := cleanAPIPath(p); got != p {
			b.Fatalf("got %q want %q", got, p)
		}
	}
}

func BenchmarkR10_ParseV2AVCCPayload(b *testing.B) {
	nalus := [][]byte{
		bytes.Repeat([]byte{0x67}, 32),
		bytes.Repeat([]byte{0x68}, 16),
		bytes.Repeat([]byte{0x65}, 4096),
		bytes.Repeat([]byte{0x41}, 1024),
	}
	payload, err := EncodeV2AVCCPayload(nalus)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := ParseV2AVCCPayload(payload)
		if err != nil || len(got) != len(nalus) {
			b.Fatalf("ParseV2AVCCPayload failed: err=%v len=%d", err, len(got))
		}
	}
}

func BenchmarkR10_EncodeVideoPacketV2(b *testing.B) {
	nalus := [][]byte{bytes.Repeat([]byte{0x41}, 32<<10)}
	avcc, err := EncodeV2AVCCPayload(nalus)
	if err != nil {
		b.Fatal(err)
	}
	pkt := desktop.VideoPacketV2{
		Kind:     desktop.PacketVideoFrame,
		MsgType:  V2MsgVideoFrame,
		Codec:    V2CodecH264,
		Flags:    V2FlagKey,
		PTSUs:    123456789,
		Seq:      1,
		Width:    1920,
		Height:   1080,
		LogicalW: 1920,
		LogicalH: 1080,
		Payload:  avcc,
	}
	meta := desktop.H264Meta{Width: 1920, Height: 1080}
	b.ReportAllocs()
	b.SetBytes(int64(len(avcc) + V2FrameHeaderLen))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt.Seq = uint32(i + 1)
		wire, err := encodeVideoPacketV2ToWire(pkt, 1, meta)
		if err != nil || len(wire) != len(avcc)+V2FrameHeaderLen {
			b.Fatalf("encode failed: err=%v len=%d", err, len(wire))
		}
	}
}

func BenchmarkR10_EncodeVideoPacketV2Into(b *testing.B) {
	avcc, err := EncodeV2AVCCPayload([][]byte{make([]byte, 32*1024)})
	if err != nil {
		b.Fatal(err)
	}
	pkt := desktop.VideoPacketV2{
		Kind:     desktop.PacketVideoFrame,
		MsgType:  V2MsgVideoFrame,
		Codec:    V2CodecH264,
		Flags:    V2FlagKey,
		PTSUs:    123456789,
		Seq:      1,
		Width:    1920,
		Height:   1080,
		LogicalW: 1920,
		LogicalH: 1080,
		Payload:  avcc,
	}
	meta := desktop.H264Meta{Width: 1920, Height: 1080}
	var wireBuf []byte
	b.ReportAllocs()
	b.SetBytes(int64(len(avcc) + V2FrameHeaderLen))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt.Seq = uint32(i + 1)
		wire, err := encodeVideoPacketV2ToWireInto(wireBuf, pkt, 1, meta)
		if err != nil || len(wire) != len(avcc)+V2FrameHeaderLen {
			b.Fatalf("encode failed: err=%v len=%d", err, len(wire))
		}
		wireBuf = wire
	}
}

type r10DiscardResponseWriter struct {
	hdr http.Header
}

func (w *r10DiscardResponseWriter) Header() http.Header         { return w.hdr }
func (w *r10DiscardResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *r10DiscardResponseWriter) WriteHeader(int)             {}

func BenchmarkR10_SSEWriteBurst(b *testing.B) {
	frame := []byte("id: 100\nevent: delta\ndata: {\"botId\":\"b1\",\"text\":\"hello\"}\n\n")
	w := &r10DiscardResponseWriter{hdr: make(http.Header)}
	rc := http.NewResponseController(w)
	g := &sseDeadlineGuard{rc: rc}
	// Warm up once so unsupported SetWriteDeadline is memoized before timing.
	if err := writeSSEBytes(w, g, frame); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(frame) * 64))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 64; j++ {
			if err := writeSSEBytes(w, g, frame); err != nil {
				b.Fatal(err)
			}
		}
	}
}
