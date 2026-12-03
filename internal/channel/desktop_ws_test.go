package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
)

func TestDesktopStreamWSAuthAndUpgrade(t *testing.T) {
	// Prevent the desktop engine from discovering and spawning a real host
	// bot-host binary during unit tests.
	t.Setenv("BOT_HOST_BIN", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	srv, _ := newTestServer(t, `{"http":{"apiToken":"ws-secret"},"bots":[{"id":"a","name":"A"}]}`)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/stream/ws?target=local&preset=auto"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Unauthenticated upgrade must be rejected with 401.
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	if err == nil {
		t.Fatal("expected unauthenticated WS dial to fail")
	}
	if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// Authenticated upgrade with explicit preview preset must also succeed.
	previewURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/stream/ws?target=local&preset=preview"
	conn2, resp2, err := websocket.Dial(ctx, previewURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-secret"}},
	})
	if err != nil {
		t.Fatalf("authenticated preview WS dial failed (resp=%v): %v", resp2, err)
	}
	_ = conn2.Close(websocket.StatusNormalClosure, "test done")

	// Authenticated upgrade must succeed.
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-secret"}},
	})
	if err != nil {
		t.Fatalf("authenticated WS dial failed (resp=%v): %v", resp, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "test done")
}

func TestResolveWSProfileUpdate(t *testing.T) {
	t.Parallel()
	// Promoting a preview stream to auto should start conservatively at medium (not 16 Mbps high).
	cur, maxP, reconf := resolveWSProfileUpdate("preview", "preview", "auto")
	if cur != "medium" || maxP != "high" || !reconf {
		t.Fatalf("preview->auto got (%q, %q, %v), want (medium, high, true)", cur, maxP, reconf)
	}

	// Already on high -> auto keeps current preset without forcing an encoder restart.
	cur, maxP, reconf = resolveWSProfileUpdate("high", "high", "auto")
	if cur != "high" || maxP != "high" || reconf {
		t.Fatalf("high->auto got (%q, %q, %v), want (high, high, false)", cur, maxP, reconf)
	}

	// Demoting from high back to preview should reconfigure to preview.
	cur, maxP, reconf = resolveWSProfileUpdate("high", "ultra", "preview")
	if cur != "preview" || maxP != "preview" || !reconf {
		t.Fatalf("high->preview got (%q, %q, %v), want (preview, preview, true)", cur, maxP, reconf)
	}
}

func TestV1FrameQueueZeroReorderingAndDropToIDR(t *testing.T) {
	t.Parallel()
	q := newV1FrameQueue()
	defer q.Close()

	// Push an IDR followed by 4 deltas (fills delta queue to capacity).
	if dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{1}, Key: true}); dropped || needKey {
		t.Fatalf("initial IDR got dropped=%v needKey=%v", dropped, needKey)
	}
	for i := byte(2); i <= 5; i++ {
		if dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{i}, Key: false}); dropped || needKey {
			t.Fatalf("delta %d got dropped=%v needKey=%v", i, dropped, needKey)
		}
	}

	// 5th delta overflows -> stale deltas dropped, needKeyframe=true, subsequent deltas dropped until next IDR.
	dropped, needKey := q.Push(desktop.H264Chunk{Data: []byte{6}, Key: false})
	if !dropped || !needKey {
		t.Fatalf("overflow delta got dropped=%v needKey=%v, want (true, true)", dropped, needKey)
	}
	dropped, needKey = q.Push(desktop.H264Chunk{Data: []byte{7}, Key: false})
	if !dropped || needKey {
		t.Fatalf("post-overflow delta got dropped=%v needKey=%v, want (true, false)", dropped, needKey)
	}

	// First pop still delivers the unconsumed IDR (never reordered behind deltas), then nothing until next IDR.
	c, ok := q.Pop()
	if !ok || !c.Key || c.Data[0] != 1 {
		t.Fatalf("first pop = (%+v, %v), want key=1", c, ok)
	}
	if c2, ok2 := q.Pop(); ok2 {
		t.Fatalf("expected stale deltas cleared before next IDR, got %+v", c2)
	}

	// New IDR followed by fresh delta must pop in strict [IDR, delta] order.
	q.Push(desktop.H264Chunk{Data: []byte{10}, Key: true})
	q.Push(desktop.H264Chunk{Data: []byte{11}, Key: false})
	first, ok1 := q.Pop()
	second, ok2 := q.Pop()
	if !ok1 || !ok2 || !first.Key || first.Data[0] != 10 || second.Key || second.Data[0] != 11 {
		t.Fatalf("unexpected pop order: first=(%+v,%v) second=(%+v,%v)", first, ok1, second, ok2)
	}
}

func TestDesktopStreamWSV1HardeningConservativeAutoAndInputErrors(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"ws-v1-sec"},"bots":[{"id":"a","name":"A"}]}`)

	var starts atomic.Int32
	var startPreset atomic.Value
	fakeHub := desktop.NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		starts.Add(1)
		startPreset.Store(preset)
		// Deliberately leave streamCtrl == nil (like ffmpeg path) to verify single jitter never kills encoder.
		if err := onMeta(desktop.H264Meta{
			Width: 1600, Height: 900, LogicalWidth: 1600, LogicalHeight: 900,
			FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake-v1",
		}); err != nil {
			return err
		}
		if err := onChunk(desktop.H264Chunk{
			Data: []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80, 0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84},
			Key:  true,
		}); err != nil {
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
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer ws-v1-sec"}},
	})
	if err != nil {
		t.Fatalf("dial v1 ws: %v", err)
	}
	defer conn.CloseNow()

	// 1. First text frame is meta with conservative preset "medium" (NOT "high" 16 Mbps).
	var gotMeta map[string]any
	var gotBinary bool
	for !gotBinary || gotMeta == nil {
		typ, data, rerr := conn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read initial v1 frame: %v", rerr)
		}
		if typ == websocket.MessageText {
			var m map[string]any
			if json.Unmarshal(data, &m) == nil && m["type"] == "meta" {
				gotMeta = m
			}
		} else if typ == websocket.MessageBinary {
			gotBinary = true
		}
	}
	if got, _ := gotMeta["preset"].(string); got != "medium" {
		t.Fatalf("v1 auto initial preset = %q, want medium", got)
	}
	if kbps, _ := gotMeta["bitrateKbps"].(float64); kbps > 4000 {
		t.Fatalf("v1 auto initial bitrateKbps = %v, want <= 4000 (conservative start)", kbps)
	}

	// 2. Single congestion notification with streamCtrl == nil must NOT kill/restart the encoder.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"congestion"}`)); err != nil {
		t.Fatalf("write congestion: %v", err)
	}

	// 3. Input error (ErrAccessibilityDenied) must be surfaced back as input_ack without tearing down the WS.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":7,"event":{"kind":"click","x":100,"y":100}}`)); err != nil {
		t.Fatalf("write click input: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var ack V2InputAckMsg
	for time.Now().Before(deadline) {
		typ, data, rerr := conn.Read(ctx)
		if rerr != nil {
			t.Fatalf("read input_ack: %v", rerr)
		}
		if typ == websocket.MessageText {
			var m V2InputAckMsg
			if json.Unmarshal(data, &m) == nil && m.Type == "input_ack" {
				ack = m
				break
			}
		}
	}
	if ack.Type != "input_ack" || ack.ID != 7 || ack.OK || ack.Code != ErrCodeAccessibilityDenied {
		t.Fatalf("unexpected v1 input_ack: %+v", ack)
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("encoder starts = %d, want 1 (single congestion with nil streamCtrl must not restart encoder)", got)
	}
}
