package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
)

func makeBenchV2Frame(msgType, flags uint8, seq uint32, payload []byte) []byte {
	codec := v2wire.CodecH264
	if msgType == V2MsgStillJPEG {
		codec = v2wire.CodecJPEG
	}
	b, err := v2wire.EncodeFrame(v2wire.FrameHeader{
		Version:     v2wire.WireVersion,
		MsgType:     msgType,
		Codec:       codec,
		Flags:       flags,
		StreamEpoch: 1,
		PTSUs:       uint64(seq) * 16_000,
		Seq:         seq,
		Width:       1920,
		Height:      1080,
	}, payload)
	if err != nil {
		panic(err)
	}
	return b
}

func TestPB2CMeshStreamVideoQueueCtrlFIFOAndRuntimeDepth(t *testing.T) {
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()

	const total = 80
	for i := 0; i < total; i++ {
		msg := []byte(`{"type":"ping","seq":` + string(rune('0'+(i%10))) + `}`)
		q.Enqueue(meshVideoStreamMsgJSON, msg)
	}
	frames, bytesQueued, dropped := q.RuntimeDepth()
	if frames != total || bytesQueued <= 0 || dropped != 0 {
		t.Fatalf("unexpected RuntimeDepth before pop: frames=%d bytes=%d dropped=%d", frames, bytesQueued, dropped)
	}

	for i := 0; i < total; i++ {
		f, ok, done, err := q.Pop()
		if !ok || done || err != nil || f.typ != websocket.MessageText {
			t.Fatalf("pop %d failed: ok=%v done=%v err=%v typ=%v", i, ok, done, err, f.typ)
		}
	}
	frames, bytesQueued, _ = q.RuntimeDepth()
	if frames != 0 || bytesQueued != 0 {
		t.Fatalf("expected drained queue RuntimeDepth=0, got frames=%d bytes=%d", frames, bytesQueued)
	}
}

func TestPB2CMeshStreamVideoQueueConfigAndStillOverwrite(t *testing.T) {
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()

	cfg1 := makeBenchV2Frame(V2MsgCodecConfig, 0, 1, []byte("cfg-1"))
	cfg2 := makeBenchV2Frame(V2MsgCodecConfig, 0, 2, []byte("cfg-2"))
	still1 := makeBenchV2Frame(V2MsgStillJPEG, 0, 3, []byte("still-1"))
	still2 := makeBenchV2Frame(V2MsgStillJPEG, 0, 4, []byte("still-2"))

	q.Enqueue(meshVideoStreamMsgBinary, cfg1)
	q.Enqueue(meshVideoStreamMsgBinary, cfg2)
	q.Enqueue(meshVideoStreamMsgBinary, still1)
	q.Enqueue(meshVideoStreamMsgBinary, still2)

	frames, _, _ := q.RuntimeDepth()
	if frames != 2 {
		t.Fatalf("expected 2 coalesced frames (cfg+still), got %d", frames)
	}
	f1, ok1, _, _ := q.Pop()
	f2, ok2, _, _ := q.Pop()
	if !ok1 || !bytes.Equal(f1.data, cfg2) {
		t.Fatalf("expected latest cfg frame, got ok=%v", ok1)
	}
	if !ok2 || !bytes.Equal(f2.data, still2) {
		t.Fatalf("expected latest still frame, got ok=%v", ok2)
	}
}

func TestPB2CMeshStreamWriterWriteJSONByteExact(t *testing.T) {
	var raw bytes.Buffer
	mw := newMeshStreamWriter(&raw, time.Second)
	msg := V2PongMsg{Type: "pong", TS: 1700000000000, Seq: 42, ClientTS: 1699999999990}
	if err := mw.writeJSON(msg); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	want, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	kind, got, err := readMeshVideoFrameRaw(&raw, nil, 0)
	if err != nil {
		t.Fatalf("readMeshVideoFrameRaw: %v", err)
	}
	if kind != meshVideoStreamMsgJSON {
		t.Fatalf("expected JSON frame kind, got 0x%02x", kind)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("writeJSON payload mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestPB2CHandleSyncDeltaPostTelemetryOnInvalidJSON(t *testing.T) {
	srv, _ := newTestServer(t, `{"http":{"apiToken":"sync-tok"},"bots":[{"id":"alpha","name":"Alpha"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/sync/delta", bytes.NewReader([]byte(`{invalid`)))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer sync-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid delta JSON, got %d: %s", rec.Code, rec.Body.String())
	}
	logs := srv.diagLogs().Query(diaglog.QueryFilter{Category: "sync", Level: "warn", Limit: 10})
	found := false
	for _, e := range logs.Entries {
		if e.Message == "delta_post_decode_error" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected delta_post_decode_error diaglog entry, got %+v", logs.Entries)
	}
}

func BenchmarkPB2CMeshStreamVideoQueue_CtrlBurst(b *testing.B) {
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()
	ctrl := []byte(`{"type":"video_qos","streamEpoch":1,"preset":"medium","fps":60,"bitrateKbps":4000}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 64; j++ {
			q.Enqueue(meshVideoStreamMsgJSON, ctrl)
		}
		for j := 0; j < 64; j++ {
			_, _, _, _ = q.Pop()
		}
	}
}

func BenchmarkPB2CMeshStreamVideoQueue_ConfigStill(b *testing.B) {
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()
	cfg := makeBenchV2Frame(V2MsgCodecConfig, 0, 1, []byte("sps-pps-bytes-payload"))
	still := makeBenchV2Frame(V2MsgStillJPEG, 0, 2, []byte("jpeg-still-payload"))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q.Enqueue(meshVideoStreamMsgBinary, cfg)
		q.Enqueue(meshVideoStreamMsgBinary, still)
		_, _, _, _ = q.Pop()
		_, _, _, _ = q.Pop()
	}
}

func BenchmarkPB2CWriteMeshVideoFrameRawBuf_Ramp(b *testing.B) {
	sizes := []int{1024, 4096, 8192, 16384, 24576, 32768, 49152}
	payloads := make([][]byte, len(sizes))
	for i, sz := range sizes {
		payloads[i] = make([]byte, sz)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var scratch []byte
		for _, p := range payloads {
			if err := writeMeshVideoFrameRawBuf(io.Discard, nil, 0, meshVideoStreamMsgBinary, p, &scratch); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkPB2CMeshStreamWriter_WriteJSON(b *testing.B) {
	mw := newMeshStreamWriter(io.Discard, 0)
	msg := V2PongMsg{Type: "pong", TS: 1700000000000, Seq: 99, ClientTS: 1699999999990}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := mw.writeJSON(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPB2CHandleSyncDeltaPost(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "sync-tok"},
		Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)
	delta := state.SyncDelta{
		RoutineRuns: []state.RoutineRun{{
			ID:         "run-1",
			RoutineID:  "rt-1",
			BotID:      "alpha",
			Trigger:    "cron",
			Status:     "ok",
			Delivery:   "chat",
			Output:     "bench run",
			StartedAt:  "2027-01-01T00:00:00Z",
			FinishedAt: "2027-01-01T00:00:01Z",
		}},
	}
	body, err := json.Marshal(delta)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/sync/delta", bytes.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer sync-tok")
		rec := httptest.NewRecorder()
		srv.handleSyncDeltaPost(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}
