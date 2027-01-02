package channel

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopStreamWSAuthAndUpgrade(t *testing.T) {
	t.Setenv("BOT_HOST_BIN", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	srv, _ := newTestServer(t, `{"http":{"apiToken":"ws-secret"},"bots":[{"id":"a","name":"A"}]}`)
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, _ func(desktop.StreamControl), _ func(desktop.H264Chunk) error) error {
		_ = onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake-v1-upgrade"})
		<-ctx.Done()
		return ctx.Err()
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/stream/ws?target=local&preset=auto"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	tbFailNowIf(t, err == nil, "expected unauthenticated WS dial to fail")
	if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
	previewURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/stream/ws?target=local&preset=preview"
	conn2, resp2, err := websocket.Dial(ctx, previewURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-secret"}}})
	tbFailIf(t, err != nil, "authenticated preview WS dial failed (resp=%v): %v", resp2, err)
	_ = conn2.Close(websocket.StatusNormalClosure, "test done")
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-secret"}}})
	tbFailIf(t, err != nil, "authenticated WS dial failed (resp=%v): %v", resp, err)
	_ = conn.Close(websocket.StatusNormalClosure, "test done")
}
func TestResolveWSProfileUpdate(t *testing.T) {
	t.Parallel()
	cur, maxP, reconf := resolveWSProfileUpdate("preview", "preview", "auto")
	tbFailIf(t, cur != "high" || maxP != "ultra" || !reconf, "preview->auto got (%q, %q, %v), want (high, ultra, true)", cur, maxP, reconf)
	cur, maxP, reconf = resolveWSProfileUpdate("high", "high", "auto")
	tbFailIf(t, cur != "high" || maxP != "ultra" || reconf, "high->auto got (%q, %q, %v), want (high, ultra, false)", cur, maxP, reconf)
	cur, maxP, reconf = resolveWSProfileUpdate("high", "ultra", "preview")
	tbFailIf(t, cur != "preview" || maxP != "preview" || !reconf, "high->preview got (%q, %q, %v), want (preview, preview, true)", cur, maxP, reconf)
}
func TestV1FrameQueueZeroReorderingAndDropToIDR(t *testing.T) {
	t.Parallel()
	q := newV1FrameQueue()
	defer q.Close()
	if dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{1}, Key: true}); dropped || needKey {
		t.Fatalf("initial IDR got dropped=%v needKey=%v", dropped, needKey)
	}
	for i := byte(2); i <= 5; i++ {
		if dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{i}, Key: false}); dropped || needKey {
			t.Fatalf("delta %d got dropped=%v needKey=%v", i, dropped, needKey)
		}
	}
	dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{6}, Key: false})
	tbFailIf(t, !dropped || !needKey, "overflow delta got dropped=%v needKey=%v, want (true, true)", dropped, needKey)
	dropped, needKey = q.Push(desktop.H264Chunk{Data: []byte{7}, Key: false})
	tbFailIf(t, !dropped || needKey, "post-overflow delta got dropped=%v needKey=%v, want (true, false)", dropped, needKey)
	c, ok := q.Pop()
	tbFailIf(t, !ok || !c.Key || c.Data[0] != 1, "first pop = (%+v, %v), want key=1", c, ok)
	if c2, ok2 := q.Pop(); ok2 {
		t.Fatalf("expected stale deltas cleared before next IDR, got %+v", c2)
	}
	q.Push(desktop.H264Chunk{Data: []byte{10}, Key: true})
	q.Push(desktop.H264Chunk{Data: []byte{11}, Key: false})
	first, ok1 := q.Pop()
	if second, ok2 := q.Pop(); !ok1 || !ok2 || !first.Key || first.Data[0] != 10 || second.Key || second.Data[0] != 11 {
		t.Fatalf("unexpected pop order: first=(%+v,%v) second=(%+v,%v)", first, ok1, second, ok2)
	}
}
func TestV1FrameQueuePopZeroesTailSlot(t *testing.T) {
	t.Parallel()
	q := newV1FrameQueue()
	defer q.Close()
	d1 := make([]byte, 16)
	d2 := make([]byte, 16)
	d3 := make([]byte, 16)
	d1[0], d2[0], d3[0] = 1, 2, 3
	q.Push(desktop.H264Chunk{Data: d1})
	q.Push(desktop.H264Chunk{Data: d2})
	q.Push(desktop.H264Chunk{Data: d3})

	got, ok := q.Pop()
	tbFailIf(t, !ok || len(got.Data) == 0 || got.Data[0] != 1, "first pop = (%+v, %v), want delta 1", got, ok)
	q.mu.Lock()
	if len(q.deltas) != 2 {
		q.mu.Unlock()
		t.Fatalf("len(q.deltas) = %d, want 2", len(q.deltas))
	}
	backing := q.deltas[:cap(q.deltas)]
	tailData := backing[2].Data
	q.mu.Unlock()
	if tailData != nil {
		t.Fatalf("expected shifted tail slot Data to be nil after Pop, got len=%d", len(tailData))
	}

	got, ok = q.Pop()
	tbFailIf(t, !ok || len(got.Data) == 0 || got.Data[0] != 2, "second pop = (%+v, %v), want delta 2", got, ok)
	got, ok = q.Pop()
	tbFailIf(t, !ok || len(got.Data) == 0 || got.Data[0] != 3, "third pop = (%+v, %v), want delta 3", got, ok)
	q.mu.Lock()
	backing = q.deltas[:cap(q.deltas)]
	for i := 0; i < 3; i++ {
		if backing[i].Data != nil {
			q.mu.Unlock()
			t.Fatalf("expected backing slot %d Data to be nil after draining, got len=%d", i, len(backing[i].Data))
		}
	}
	q.mu.Unlock()
}
func TestDesktopStreamWSV1HardeningConservativeAutoAndInputErrors(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"ws-v1-sec"},"bots":[{"id":"a","name":"A"}]}`)
	var starts atomic.Int32
	var startPreset atomic.Value
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error) error {
		starts.Add(1)
		startPreset.Store(preset)
		if err := onMeta(desktop.H264Meta{Width: 1600, Height: 900, LogicalWidth: 1600, LogicalHeight: 900, FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake-v1"}); err != nil {
			return err
		}
		if err := onChunk(desktop.H264Chunk{Data: []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80, 0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84}, Key: true}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{
		streamHub: fakeHub,
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
			if ev.Kind == "click" {
				return desktop.ErrAccessibilityDenied
			}
			return nil
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/stream/ws?target=local&preset=auto"
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-v1-sec"}}}))(t, "dial v1 ws: %v")
	defer conn.CloseNow()
	var gotMeta map[string]any
	var gotBinary bool
	for !gotBinary || gotMeta == nil {
		if typ, data := tbVal2(conn.Read(ctx))(t, "read initial v1 frame: %v"); typ == websocket.MessageText {
			var m map[string]any
			if json.Unmarshal(data, &m) == nil && m["type"] == "meta" {
				gotMeta = m
			}
		} else if typ == websocket.MessageBinary {
			gotBinary = true
		}
	}
	wantPreset, wantInitKbps, _, wantCeilKbps := desktop.InitialAutoProfile(desktop.TransportLAN, 0)
	if got, _ := gotMeta["preset"].(string); got != wantPreset {
		t.Fatalf("v1 auto initial preset = %q, want %q", got, wantPreset)
	}
	if kbps, _ := gotMeta["bitrateKbps"].(float64); kbps < float64(wantInitKbps) || kbps > float64(wantCeilKbps) {
		t.Fatalf("v1 auto initial bitrateKbps = %v, want [%d, %d]", kbps, wantInitKbps, wantCeilKbps)
	}
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"congestion"}`)), "write congestion: %v")
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":7,"event":{"kind":"click","x":100,"y":100}}`)), "write click input: %v")
	deadline := time.Now().Add(2 * time.Second)
	var ack V2InputAckMsg
	for time.Now().Before(deadline) {
		if typ, data := tbVal2(conn.Read(ctx))(t, "read input_ack: %v"); typ == websocket.MessageText {
			var m V2InputAckMsg
			if json.Unmarshal(data, &m) == nil && m.Type == "input_ack" {
				ack = m
				break
			}
		}
	}
	tbFailIf(t, ack.Type != "input_ack" || ack.ID != 7 || ack.OK || ack.Code != ErrCodeAccessibilityDenied, "unexpected v1 input_ack: %+v", ack)
	if got := starts.Load(); got != 1 {
		t.Fatalf("encoder starts = %d, want 1 (single congestion with nil streamCtrl must not restart encoder)", got)
	}
}
