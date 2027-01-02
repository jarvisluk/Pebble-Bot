package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testFakeStreamCtrl struct {
	keyframes, bitrate atomic.Int32
	onKey              func()
}

func (c *testFakeStreamCtrl) SetBitrate(kbps int) { c.bitrate.Store(int32(kbps)) }
func (c *testFakeStreamCtrl) ForceKeyframe() {
	c.keyframes.Add(1)
	if c.onKey != nil {
		c.onKey()
	}
}
func makeTestH264IDRChunk(tag byte, padBytes int) desktop.H264Chunk {
	sps, pps, idr := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}, []byte{0x68, 0xCE, 0x38, 0x80}, make([]byte, 4+padBytes)
	idr[0], idr[1], idr[2], idr[3] = 0x65, 0x88, 0x84, tag
	for i := 4; i < len(idr); i++ {
		idr[i] = byte(i ^ int(tag))
	}
	avcc := make([]byte, 4+len(idr))
	binary.BigEndian.PutUint32(avcc[:4], uint32(len(idr)))
	copy(avcc[4:], idr)
	var annexB []byte
	for _, nal := range [][]byte{sps, pps, idr} {
		annexB = append(annexB, 0x00, 0x00, 0x00, 0x01)
		annexB = append(annexB, nal...)
	}
	return desktop.H264Chunk{Data: annexB, Key: true, AVCCData: avcc, ParamSets: [][]byte{sps, pps}, PTSUs: uint64(time.Now().UnixMicro())}
}
func makeTestH264DeltaChunk(tag byte, padBytes int) desktop.H264Chunk {
	slice := make([]byte, 4+padBytes)
	slice[0], slice[1], slice[2], slice[3] = 0x41, 0x9A, tag, 0x11
	for i := 4; i < len(slice); i++ {
		slice[i] = byte((i + int(tag)) & 0xFF)
	}
	avcc := make([]byte, 4+len(slice))
	binary.BigEndian.PutUint32(avcc[:4], uint32(len(slice)))
	copy(avcc[4:], slice)
	annexB := append([]byte{0x00, 0x00, 0x00, 0x01}, slice...)
	return desktop.H264Chunk{Data: annexB, Key: false, AVCCData: avcc, PTSUs: uint64(time.Now().UnixMicro())}
}
func makeTestJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 3), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	tbMustf(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}), "encode test jpeg: %v")
	return buf.Bytes()
}
func readUntilConfigAndIDR(t *testing.T, ctx context.Context, conn *websocket.Conn) (ready V2VideoReadyMsg, cfgHdr V2FrameHeader, cfg V2CodecConfig, idrHdr V2FrameHeader) {
	t.Helper()
	var gotReady, gotCfg, gotIDR bool
	for !(gotReady && gotCfg && gotIDR) {
		typ, data, err := conn.Read(ctx)
		tbFailIf(t, err != nil, "readUntilConfigAndIDR failed (ready=%v cfg=%v idr=%v): %v", gotReady, gotCfg, gotIDR, err)
		if typ == websocket.MessageText {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &probe) == nil && probe.Type == "video_ready" {
				tbMustf(t, json.Unmarshal(data, &ready), "unmarshal video_ready: %v")
				gotReady = true
			}
			continue
		}
		h, payload, err := DecodeV2Frame(data)
		tbFailIf(t, err != nil, "DecodeV2Frame: %v", err)
		switch h.MsgType {
		case V2MsgCodecConfig:
			parsed, err := DecodeV2CodecConfig(payload)
			tbFailIf(t, err != nil, "DecodeV2CodecConfig: %v", err)
			cfgHdr = h
			cfg = parsed
			gotCfg = true
		case V2MsgVideoFrame:
			tbMustf(t, tbDrop1(ParseV2AVCCPayload(payload)), "ParseV2AVCCPayload: %v")
			if h.Flags&V2FlagKey != 0 {
				idrHdr, gotIDR = h, true
			}
		}
	}
	return ready, cfgHdr, cfg, idrHdr
}
func TestDesktopV2StaticScreenLateJoinAndReconnectUnder100ms(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-static-tok"},"bots":[{"id":"a","name":"A"}]}`)
	var starts atomic.Int32
	deltaTrigger, ctrl := make(chan byte, 4), &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(
		ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
	) error {
		starts.Add(1)
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake/sck"}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(makeTestH264IDRChunk(0xA1, 32)); err != nil {
			return err
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case tag := <-deltaTrigger:
				if err := onChunk(makeTestH264DeltaChunk(tag, 24)); err != nil {
					return err
				}
			}
		}
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264&preset=medium", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-static-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	tbFailIf(t, err != nil, "dial viewer 1: %v", err)
	defer c1.CloseNow()
	ready1, cfgHdr1, cfg1, idrHdr1 := readUntilConfigAndIDR(t, ctx, c1)
	if ready1.StreamEpoch != 1 || cfgHdr1.StreamEpoch != 1 || idrHdr1.StreamEpoch != 1 {
		t.Fatalf("unexpected viewer 1 epochs: ready=%d cfg=%d idr=%d", ready1.StreamEpoch, cfgHdr1.StreamEpoch, idrHdr1.StreamEpoch)
	}
	tbFailIf(t, cfgHdr1.Seq != 1 || idrHdr1.Seq != 2 || len(cfg1.ParamSets) != 2 || cfg1.CodecStr == "" || len(cfg1.Description) == 0, "unexpected viewer 1 config/idr: cfgHdr=%+v cfg=%+v idrHdr=%+v", cfgHdr1, cfg1, idrHdr1)
	t2 := time.Now()
	c2, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	tbFailIf(t, err != nil, "dial viewer 2: %v", err)
	defer c2.CloseNow()
	_, cfgHdr2, cfg2, idrHdr2 := readUntilConfigAndIDR(t, ctx, c2)
	if dur := time.Since(t2); dur >= 100*time.Millisecond {
		t.Fatalf("late-join viewer 2 took %v, want <100ms", dur)
	}
	tbFailIf(t, idrHdr2.Flags&V2FlagIdleHeartbeat == 0 || len(cfg2.ParamSets) != 2 || cfgHdr2.Width != 1920 || cfgHdr2.Height != 1080, "unexpected viewer 2 cached replay: cfgHdr=%+v idrHdr=%+v", cfgHdr2, idrHdr2)
	_ = c1.Close(websocket.StatusNormalClosure, "reconnect")
	t3 := time.Now()
	c3, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	tbFailIf(t, err != nil, "dial viewer 3: %v", err)
	defer c3.CloseNow()
	_, cfgHdr3, _, idrHdr3 := readUntilConfigAndIDR(t, ctx, c3)
	if dur := time.Since(t3); dur >= 100*time.Millisecond {
		t.Fatalf("reconnect viewer 3 took %v, want <100ms", dur)
	}
	tbFailIf(t, cfgHdr3.Seq >= idrHdr3.Seq, "viewer 3 seq not monotonic: cfg=%d idr=%d", cfgHdr3.Seq, idrHdr3.Seq)
	if got := starts.Load(); got != 1 {
		t.Fatalf("encoder starts = %d, want 1 (shared across all 3 viewers)", got)
	}
	deltaTrigger <- 0x55
	for name, conn := range map[string]*websocket.Conn{"viewer2": c2, "viewer3": c3} {
		typ, data, rerr := conn.Read(ctx)
		tbFailIf(t, rerr != nil || typ != websocket.MessageBinary, "%s failed to read live delta: typ=%v err=%v", name, typ, rerr)
		h, _, derr := DecodeV2Frame(data)
		tbFailIf(t, derr != nil, "%s decode delta: %v", name, derr)
		if h.MsgType != V2MsgVideoFrame || h.Flags&V2FlagKey != 0 || h.Seq <= idrHdr2.Seq {
			t.Fatalf("%s unexpected delta header: %+v (idrSeq=%d)", name, h, idrHdr2.Seq)
		}
	}
	pingBefore := time.Now().UnixMilli()
	tbMustf(t, c2.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","ts":1733180000123}`)), "write ping: %v")
	typ, data, err := c2.Read(ctx)
	tbFailIf(t, err != nil || typ != websocket.MessageText, "read pong: typ=%v err=%v", typ, err)
	var pong V2PongMsg
	if err := json.Unmarshal(data, &pong); err != nil || pong.Type != "pong" || pong.TS < pingBefore-1000 || pong.TS > time.Now().UnixMilli()+1000 {
		t.Fatalf("unexpected pong: %s", string(data))
	}
	tbMustf(t, c2.Write(ctx, websocket.MessageText, []byte(`{"type":"pause"}`)), "write pause: %v")
	time.Sleep(30 * time.Millisecond)
	tbMustf(t, c2.Write(ctx, websocket.MessageText, []byte(`{"type":"resume"}`)), "write resume: %v")
	readyResume, cfgResume, _, idrResume := readUntilConfigAndIDR(t, ctx, c2)
	if readyResume.StreamEpoch <= ready1.StreamEpoch || cfgResume.StreamEpoch != readyResume.StreamEpoch || idrResume.StreamEpoch != readyResume.StreamEpoch {
		t.Fatalf("resume must advance wire streamEpoch monotonically: prev=%d resumed ready=%d cfg=%d idr=%d", ready1.StreamEpoch, readyResume.StreamEpoch, cfgResume.StreamEpoch, idrResume.StreamEpoch)
	}
	tbMustf(t, c2.Write(ctx, websocket.MessageText, []byte(`{"type":"qos_feedback","rttMs":320,"decodeMs":18,"decodedFps":20,"droppedFrames":10,"queueDepth":5}`)), "write qos_feedback: %v")
	var gotQoS V2VideoQoSMsg
	qosDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(qosDeadline) {
		if typ, data := tbVal2(c2.Read(ctx))(t, "read video_qos: %v"); typ == websocket.MessageText {
			var q V2VideoQoSMsg
			if json.Unmarshal(data, &q) == nil && q.Type == "video_qos" {
				gotQoS = q
				break
			}
		}
	}
	if gotQoS.Type != "video_qos" || gotQoS.BitrateKbps <= 0 || gotQoS.BitrateKbps >= readyResume.BitrateKbps {
		t.Fatalf("expected stepped-down video_qos (<%d kbps), got %+v", readyResume.BitrateKbps, gotQoS)
	}
}
func TestDesktopV2SlowViewerIsolationAndDropToIDRMonotonicity(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-slow-tok"},"bots":[{"id":"a","name":"A"}]}`)
	frameSendCh, ctrl := make(chan desktop.H264Chunk, 64), &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(
		ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
	) error {
		if err := onMeta(desktop.H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake/sck"}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(makeTestH264IDRChunk(0x01, 256)); err != nil {
			return err
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case ch := <-frameSendCh:
				if err := onChunk(ch); err != nil {
					return err
				}
			}
		}
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264&preset=medium", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-slow-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	fastConn, _ := tbVal2(websocket.Dial(ctx, wsURL, dialOpts))(t, "dial fast viewer: %v")
	defer fastConn.CloseNow()
	fastConn.SetReadLimit(4 << 20)
	slowConn, _ := tbVal2(websocket.Dial(ctx, wsURL, dialOpts))(t, "dial slow viewer: %v")
	defer slowConn.CloseNow()
	slowConn.SetReadLimit(4 << 20)
	_, _, _, fastIDR1 := readUntilConfigAndIDR(t, ctx, fastConn)
	_, _, _, slowIDR1 := readUntilConfigAndIDR(t, ctx, slowConn)
	var (
		fastMu      sync.Mutex
		fastHeaders []V2FrameHeader
		fastErr     error
	)
	const deltaBurst = 20
	fastProgressCh := make(chan int, deltaBurst+4)
	fastDone := make(chan struct{})
	go func() {
		defer close(fastDone)
		for {
			typ, data, rerr := fastConn.Read(ctx)
			if rerr != nil {
				fastMu.Lock()
				fastErr = rerr
				fastMu.Unlock()
				return
			}
			if typ != websocket.MessageBinary {
				continue
			}
			h, _, derr := DecodeV2Frame(data)
			if derr != nil {
				fastMu.Lock()
				fastErr = derr
				fastMu.Unlock()
				return
			}
			fastMu.Lock()
			fastHeaders = append(fastHeaders, h)
			n := len(fastHeaders)
			fastMu.Unlock()
			select {
			case fastProgressCh <- n:
			default:
			}
			if n >= 22 {
				return
			}
		}
	}()
	for i := 0; i < deltaBurst; i++ {
		frameSendCh <- makeTestH264DeltaChunk(byte(i+2), 512*1024)
		want := i + 1
		stepTimer := time.NewTimer(3 * time.Second)
	waitFastStep:
		for {
			fastMu.Lock()
			n := len(fastHeaders)
			fastMu.Unlock()
			if n >= want {
				break waitFastStep
			}
			select {
			case n = <-fastProgressCh:
				if n >= want {
					break waitFastStep
				}
			case <-fastDone:
				break waitFastStep
			case <-stepTimer.C:
				break waitFastStep
			}
		}
		if !stepTimer.Stop() {
			select {
			case <-stepTimer.C:
			default:
			}
		}
	}
	fastMu.Lock()
	fastCountBeforeIDR2 := len(fastHeaders)
	fastMu.Unlock()
	tbFailIf(t, fastCountBeforeIDR2 < deltaBurst, "fast viewer was stalled by slow viewer: got %d/%d deltas", fastCountBeforeIDR2, deltaBurst)
	frameSendCh <- makeTestH264IDRChunk(0x99, 512)
	frameSendCh <- makeTestH264DeltaChunk(0xAA, 256)
	select {
	case <-fastDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fast viewer to finish reading")
	}
	fastMu.Lock()
	tbFailIf(t, fastErr != nil, "fast viewer read error: %v", fastErr)
	prevSeq := fastIDR1.Seq
	for idx, h := range fastHeaders {
		tbFailIf(t, h.Seq != prevSeq+1, "fast viewer frame[%d] seq=%d, want contiguous %d", idx, h.Seq, prevSeq+1)
		prevSeq = h.Seq
	}
	lastFastSeq := prevSeq
	fastMu.Unlock()
	var slowHeaders []V2FrameHeader
	prevSlowSeq, sawDiscontinuityIDR, slowDeadline := slowIDR1.Seq, false, time.Now().Add(6*time.Second)
	for time.Now().Before(slowDeadline) {
		rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
		typ, data, rerr := slowConn.Read(rctx)
		rcancel()
		tbFailIf(t, rerr != nil, "slow viewer read failed after %d frames: %v", len(slowHeaders), rerr)
		if typ != websocket.MessageBinary {
			continue
		}
		h, _ := tbVal2(DecodeV2Frame(data))(t, "slow viewer decode frame: %v")
		tbFailIf(t, h.Seq <= prevSlowSeq, "slow viewer non-monotonic seq: got %d after %d (hdr=%+v)", h.Seq, prevSlowSeq, h)
		if h.Seq > prevSlowSeq+1 {
			tbFailIf(t, h.Flags&V2FlagKey == 0, "slow viewer received delta after seq gap (%d -> %d) without intervening IDR: %+v", prevSlowSeq, h.Seq, h)
			tbFailIf(t, h.Flags&V2FlagDiscontinuity == 0, "slow viewer post-drop IDR missing V2FlagDiscontinuity: %+v", h)
			sawDiscontinuityIDR = true
		}
		prevSlowSeq, slowHeaders = h.Seq, append(slowHeaders, h)
		if h.Seq >= lastFastSeq {
			break
		}
	}
	tbFailIf(t, !sawDiscontinuityIDR, "expected slow viewer to skip stale deltas and receive post-drop IDR with V2FlagDiscontinuity; got %d headers (lastSeq=%d/%d)", len(slowHeaders), prevSlowSeq, lastFastSeq)
	kfDeadline := time.Now().Add(2 * time.Second)
	for ctrl.keyframes.Load() == 0 && time.Now().Before(kfDeadline) {
		time.Sleep(1 * time.Millisecond)
	}
	tbFailNowIf(t, ctrl.keyframes.Load() == 0, "expected slow viewer overflow to trigger rate-limited ForceKeyframe()")
}
func TestDesktopV2CaptureInterruptedEvictionAndErrorMapping(t *testing.T) {
	t.Parallel()
	t.Run(
		"capture_interrupted_evicts_and_rebuilds",
		func(t *testing.T) {
			t.Parallel()
			srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-int-tok"},"bots":[{"id":"a","name":"A"}]}`)
			var starts atomic.Int32
			injectErrCh := make(chan error, 1)
			fakeHub := desktop.NewStreamHub(func(
				ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
			) error {
				n := starts.Add(1)
				_ = onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 3000, Preset: preset, Codec: codec, Backend: "fake/sck"})
				if _ = onChunk(makeTestH264IDRChunk(byte(n), 32)); n == 1 {
					select {
					case err := <-injectErrCh:
						return err
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				<-ctx.Done()
				return ctx.Err()
			})
			defer fakeHub.Close()
			srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
			ts := httptest.NewServer(srv.srv.Handler)
			defer ts.Close()
			wsURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264&preset=medium", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-int-tok"}}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c1, _ := tbVal2(websocket.Dial(ctx, wsURL, dialOpts))(t, "dial sub 1: %v")
			defer c1.CloseNow()
			readUntilConfigAndIDR(t, ctx, c1)
			tErr := time.Now()
			injectErrCh <- desktop.ErrCaptureInterrupted
			typ, data, rerr := c1.Read(ctx)
			tbFailIf(t, rerr != nil || typ != websocket.MessageText, "expected error text message on capture_interrupted, got typ=%v err=%v", typ, rerr)
			var errMsg V2ErrorMsg
			tbMustf(t, json.Unmarshal(data, &errMsg), "unmarshal error msg: %v")
			tbFailIf(t, errMsg.Type != "error" || errMsg.Code != ErrCodeCaptureInterrupted || !errMsg.Retryable, "unexpected error msg: %+v", errMsg)
			if dur := time.Since(tErr); dur >= 500*time.Millisecond {
				t.Fatalf("eviction notification took %v, expected prompt eviction", dur)
			}
			evictDeadline := time.Now().Add(time.Second)
			for time.Now().Before(evictDeadline) && fakeHub.ActiveStreamCount() != 0 {
				time.Sleep(1 * time.Millisecond)
			}
			if got := fakeHub.ActiveStreamCount(); got != 0 {
				t.Fatalf("StreamHub.ActiveStreamCount() = %d after eviction, want 0", got)
			}
			c2, _ := tbVal2(websocket.Dial(ctx, wsURL, dialOpts))(t, "dial sub 2: %v")
			defer c2.CloseNow()
			readUntilConfigAndIDR(t, ctx, c2)
			if got := starts.Load(); got != 2 {
				t.Fatalf("encoder starts = %d, want 2 after clean rebuild", got)
			}
		},
	)
	t.Run("capture_stalled_and_screen_recording_denied", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, wantCode string
			retryable      bool
			makeHub        func() *desktop.StreamHub
		}{
			{
				name: "capture_stalled", wantCode: ErrCodeCaptureStalled, retryable: true,
				makeHub: func() *desktop.StreamHub {
					h := desktop.NewStreamHub(func(ctx context.Context, _, _ string, _ func(desktop.H264Meta) error, _ func(desktop.StreamControl), _ func(desktop.H264Chunk) error) error {
						<-ctx.Done()
						return ctx.Err()
					})
					h.SetFirstFrameTimeout(80 * time.Millisecond)
					return h
				},
			},
			{
				name: "screen_recording_denied", wantCode: ErrCodeScreenRecordingDenied, retryable: false,
				makeHub: func() *desktop.StreamHub {
					return desktop.NewStreamHub(func(context.Context, string, string, func(desktop.H264Meta) error, func(desktop.StreamControl), func(desktop.H264Chunk) error) error {
						return desktop.ErrScreenRecordingDenied
					})
				},
			},
		} {
			tc := tc
			t.Run(
				tc.name,
				func(t *testing.T) {
					t.Parallel()
					srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-err-tok"},"bots":[{"id":"a","name":"A"}]}`)
					h := tc.makeHub()
					defer h.Close()
					srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: h}
					ts := httptest.NewServer(srv.srv.Handler)
					defer ts.Close()
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					conn, _ := tbVal2(websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-err-tok"}}}))(t, "dial: %v")
					defer conn.CloseNow()
					typ, data, rerr := conn.Read(ctx)
					tbFailIf(t, rerr != nil || typ != websocket.MessageText, "read error msg: typ=%v err=%v", typ, rerr)
					var msg V2ErrorMsg
					tbMustf(t, json.Unmarshal(data, &msg), "unmarshal: %v")
					tbFailIf(t, msg.Code != tc.wantCode || msg.Retryable != tc.retryable, "got %+v, want code=%q retryable=%v", msg, tc.wantCode, tc.retryable)
				},
			)
		}
	})
	t.Run(
		"too_many_viewers_and_unsupported_slot",
		func(t *testing.T) {
			t.Parallel()
			srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-cap-tok"},"bots":[{"id":"a","name":"A"}]}`)
			srv.v2MaxViewers = 2
			fakeHub := desktop.NewStreamHub(func(
				ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, _ func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
			) error {
				_ = onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, Preset: preset, Codec: codec})
				_ = onChunk(makeTestH264IDRChunk(0x01, 16))
				<-ctx.Done()
				return ctx.Err()
			})
			defer fakeHub.Close()
			srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
			ts := httptest.NewServer(srv.srv.Handler)
			defer ts.Close()
			dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-cap-tok"}}}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			c1, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264", dialOpts)
			tbFailIf(t, err != nil, "dial 1: %v", err)
			defer c1.CloseNow()
			readUntilConfigAndIDR(t, ctx, c1)
			c2, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264", dialOpts)
			tbFailIf(t, err != nil, "dial 2: %v", err)
			defer c2.CloseNow()
			readUntilConfigAndIDR(t, ctx, c2)
			c3, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264", dialOpts)
			tbFailIf(t, err != nil, "dial 3: %v", err)
			defer c3.CloseNow()
			_, data, rerr := c3.Read(ctx)
			tbFailIf(t, rerr != nil, "read too_many_viewers: %v", rerr)
			var errMsg V2ErrorMsg
			if err := json.Unmarshal(data, &errMsg); err != nil || errMsg.Code != ErrCodeTooManyViewers {
				t.Fatalf("expected too_many_viewers, got %s", string(data))
			}
			for _, ep := range []string{"/api/desktop/v2/video/ws?target=virtual:bad!slot", "/api/desktop/v2/control/ws?target=virtual:bad!slot"} {
				cs, _, derr := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+ep, dialOpts)
				tbFailIf(t, derr != nil, "dial %s: %v", ep, derr)
				_, raw, rerr := cs.Read(ctx)
				_ = cs.CloseNow()
				tbFailIf(t, rerr != nil, "read %s error: %v", ep, rerr)
				var em V2ErrorMsg
				tbFailIf(t, json.Unmarshal(raw, &em) != nil || em.Code != ErrCodeUnsupportedSlot, "%s expected unsupported_slot, got %s", ep, string(raw))
			}
		},
	)
}
func TestDesktopV2ControlInputFloodCoalescingAcksAndRelease(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-ctrl-tok"},"desktop":{"mode":"native"},"bots":[{"id":"a","name":"A"}]}`)
	var (
		inMu       sync.Mutex
		recorded   []desktop.UnifiedInput
		blockGate    chan struct{}
		blockEntered chan struct{}
		injectMode atomic.Int32
		clipMu     sync.Mutex
		clipText   = "initial-clip"
	)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalX: -100, LogicalY: 50, LogicalWidth: 1000, LogicalHeight: 500, PixelWidth: 2000, PixelHeight: 1000}
		},
		permissions: func(context.Context, string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(ctx context.Context, _ string, ev desktop.UnifiedInput) error {
			inMu.Lock()
			gate, entered := blockGate, blockEntered
			blockEntered = nil
			inMu.Unlock()
			if entered != nil {
				close(entered)
			}
			if gate != nil {
				select {
				case <-gate:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			inMu.Lock()
			recorded = append(recorded, ev)
			inMu.Unlock()
			switch injectMode.Load() {
			case 1:
				return desktop.ErrAccessibilityDenied
			case 2:
				return desktop.ErrInputDisabled
			default:
				return nil
			}
		},
		clipboardGet: func(context.Context, string) (string, error) {
			clipMu.Lock()
			defer clipMu.Unlock()
			return clipText, nil
		},
		clipboardSet: func(_ context.Context, _ string, text string) error {
			clipMu.Lock()
			clipText = text
			clipMu.Unlock()
			return nil
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctrlURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/control/ws?target=local", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-ctrl-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	tHello := time.Now()
	conn, _, err := websocket.Dial(ctx, ctrlURL, dialOpts)
	tbFailIf(t, err != nil, "dial control ws: %v", err)
	defer conn.CloseNow()
	_, rawHello, err := conn.Read(ctx)
	tbFailIf(t, err != nil, "read hello: %v", err)
	if dur := time.Since(tHello); dur >= 200*time.Millisecond {
		t.Fatalf("hello took %v, want immediate delivery without waiting for video", dur)
	}
	var hello V2ControlHelloMsg
	tbMustf(t, json.Unmarshal(rawHello, &hello), "unmarshal hello: %v")
	tbFailIf(t, hello.Type != "hello" || hello.Target != "local" || !strings.HasPrefix(hello.CanonicalTarget, "host:") || hello.TargetState != "live" || !hello.InputEnabled || hello.DisplayMetrics.LogicalX != -100 || hello.DisplayMetrics.LogicalWidth != 1000 || hello.Permissions.Accessibility != "granted" || hello.Screen.Owner != desktop.OwnerIdle, "unexpected hello: %+v", hello)
	gate1 := make(chan struct{})
	entered1 := make(chan struct{})
	inMu.Lock()
	blockGate, blockEntered = gate1, entered1
	inMu.Unlock()
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":0,"event":{"kind":"move","nx":0.01,"ny":0.01}}`)), "write seed move: %v")
	select {
	case <-entered1:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for seed move to reach blockGate: %v", ctx.Err())
	}
	tFlood := time.Now()
	for i := 1; i <= 500; i++ {
		nx := float64(i) / 500.0
		msg := fmt.Sprintf(`{"type":"input","id":0,"event":{"kind":"move","nx":%.4f,"ny":0.5}}`, nx)
		tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(msg)), "write move %d: %v", i)
	}
	for _, raw := range []string{`{"type":"input","id":101,"event":{"kind":"click","nx":0.25,"ny":0.4,"button":"left"}}`, `{"type":"input","id":102,"event":{"kind":"keydown","key":"Meta","code":"MetaLeft"}}`, `{"type":"input","id":103,"event":{"kind":"down","nx":0.5,"ny":0.5,"button":"left"}}`} {
		tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(raw)), "write discrete: %v")
	}
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","ts":998877}`)), "write ping during flood: %v")
	if dur := time.Since(tFlood); dur >= 1500*time.Millisecond {
		t.Fatalf("500-move flood blocked WS writer/reader: %v", dur)
	}
	var pong V2PongMsg
	for pong.Type != "pong" {
		_, rawPong, err := conn.Read(ctx)
		tbFailIf(t, err != nil, "read pong while worker blocked: %v", err)
		var msg V2PongMsg
		if json.Unmarshal(rawPong, &msg) == nil && msg.Type == "pong" {
			pong = msg
			tbFailIf(t, pong.TS < tFlood.UnixMilli()-1000 || pong.TS > time.Now().UnixMilli()+1000, "expected immediate pong with host timestamp while input worker blocked, got %s", string(rawPong))
		}
	}
	inMu.Lock()
	blockGate = nil
	inMu.Unlock()
	close(gate1)
	acks := make(map[uint64]V2InputAckMsg)
	for len(acks) < 3 {
		_, data := tbVal2(conn.Read(ctx))(t, "read discrete acks: %v")
		var ack V2InputAckMsg
		if json.Unmarshal(data, &ack) == nil && ack.Type == "input_ack" {
			acks[ack.ID] = ack
		}
	}
	for _, id := range []uint64{101, 102, 103} {
		tbFailIf(t, !acks[id].OK, "expected ok=true ack for id=%d, got %+v", id, acks[id])
	}
	inMu.Lock()
	snap := append([]desktop.UnifiedInput(nil), recorded...)
	inMu.Unlock()
	moveCount := 0
	var clickEv *desktop.UnifiedInput
	for i := range snap {
		if snap[i].Kind == "move" {
			moveCount++
		}
		if snap[i].Kind == "click" {
			evCopy := snap[i]
			clickEv = &evCopy
		}
	}
	tbFailIf(t, moveCount > 10, "moves did not coalesce: executed %d moves for 501 sent", moveCount)
	tbFailIf(t, clickEv == nil || clickEv.X == nil || clickEv.Y == nil || *clickEv.X != 150 || *clickEv.Y != 250, "click nx/ny resolution failed: got %+v", clickEv)
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"blur"}`)), "write blur: %v")
	deadline := time.Now().Add(2 * time.Second)
	sawUpLeft, sawKeyupMeta := false, false
	for time.Now().Before(deadline) {
		inMu.Lock()
		for _, ev := range recorded {
			if ev.Kind == "up" && ev.Button == "left" {
				sawUpLeft = true
			}
			if ev.Kind == "keyup" && ev.Key == "Meta" {
				sawKeyupMeta = true
			}
		}
		inMu.Unlock()
		if sawUpLeft && sawKeyupMeta {
			break
		}
		time.Sleep(1 * time.Millisecond)
	}
	tbFailIf(t, !sawUpLeft || !sawKeyupMeta, "blur did not release held button/modifier: upLeft=%v keyupMeta=%v", sawUpLeft, sawKeyupMeta)
	readAckByID := func(id uint64, label string) V2InputAckMsg {
		t.Helper()
		for {
			_, raw, err := conn.Read(ctx)
			tbFailIf(t, err != nil, "read %s ack: %v", label, err)
			var a V2InputAckMsg
			if json.Unmarshal(raw, &a) == nil && a.Type == "input_ack" && a.ID == id {
				return a
			}
		}
	}
	injectMode.Store(1)
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":201,"event":{"kind":"key","key":"a"}}`))
	ackErr := readAckByID(201, "accessibility_denied")
	tbFailIf(t, ackErr.OK || ackErr.Code != ErrCodeAccessibilityDenied, "expected accessibility_denied ack, got %+v", ackErr)
	injectMode.Store(2)
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":202,"event":{"kind":"key","key":"b"}}`))
	ackErr = readAckByID(202, "input_disabled")
	tbFailIf(t, ackErr.OK || ackErr.Code != ErrCodeInputDisabled, "expected input_disabled ack, got %+v", ackErr)
	injectMode.Store(0)
	gate2 := make(chan struct{})
	inMu.Lock()
	blockGate = gate2
	inMu.Unlock()
	for i := 0; i < 80; i++ {
		raw := fmt.Sprintf(`{"type":"input","id":%d,"event":{"kind":"key","key":"x"}}`, 300+i)
		tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(raw)), "write overload key %d: %v", i)
	}
	sawOverloaded, ovDeadline := false, time.Now().Add(2*time.Second)
	for time.Now().Before(ovDeadline) && !sawOverloaded {
		_, data := tbVal2(conn.Read(ctx))(t, "read overload ack: %v")
		var a V2InputAckMsg
		if json.Unmarshal(data, &a) == nil && a.Type == "input_ack" && a.Code == ErrCodeInputOverloaded {
			sawOverloaded = true
		}
	}
	inMu.Lock()
	blockGate = nil
	inMu.Unlock()
	close(gate2)
	tbFailNowIf(t, !sawOverloaded, "expected input_overloaded ack when discrete queue overflows")
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"clipboard_set","id":501,"text":"hello-v2"}`))
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"clipboard_get","id":502}`))
	readClip := func(wantID uint64) V2ClipboardDataMsg {
		for {
			_, data, rerr := conn.Read(ctx)
			tbFailIf(t, rerr != nil, "read clipboard response %d: %v", wantID, rerr)
			var cm V2ClipboardDataMsg
			if json.Unmarshal(data, &cm) == nil && cm.Type == "clipboard_data" && cm.ID == wantID {
				return cm
			}
		}
	}
	if setResp := readClip(501); !setResp.OK {
		t.Fatalf("clipboard_set failed: %+v", setResp)
	}
	if getResp := readClip(502); !getResp.OK || getResp.Text != "hello-v2" {
		t.Fatalf("clipboard_get mismatch: %+v", getResp)
	}
	oversized, _ := json.Marshal(map[string]any{"type": "clipboard_set", "id": 503, "text": strings.Repeat("a", v2MaxClipboardBytes+1)})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, oversized), "write oversized clipboard_set: %v")
	if overResp := readClip(503); overResp.OK || overResp.Code != "clipboard_too_large" {
		t.Fatalf("expected clipboard_too_large for >256 KiB payload, got %+v", overResp)
	}
	if got := truncateUTF8Bytes("你好世界", 5); got != "你" {
		t.Fatalf("truncateUTF8Bytes split UTF-8 rune: got %q, want %q", got, "你")
	}
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":601,"event":{"kind":"keydown","key":"Shift","code":"ShiftLeft"}}`))
	for {
		_, data := tbVal2(conn.Read(ctx))(t, "read shift ack: %v")
		var a V2InputAckMsg
		if json.Unmarshal(data, &a) == nil && a.Type == "input_ack" && a.ID == 601 {
			break
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	relDeadline, sawKeyupShift := time.Now().Add(2*time.Second), false
	for time.Now().Before(relDeadline) {
		inMu.Lock()
		for _, ev := range recorded {
			if ev.Kind == "keyup" && ev.Key == "Shift" {
				sawKeyupShift = true
			}
		}
		inMu.Unlock()
		if sawKeyupShift {
			break
		}
		time.Sleep(1 * time.Millisecond)
	}
	tbFailNowIf(t, !sawKeyupShift, "disconnect did not release held Shift modifier")
}
func TestDesktopV2SecurityRollbackPeerAndNodeInvariants(t *testing.T) {
	t.Run("token_rotation_scoped_403_and_streamInputDisabled", func(t *testing.T) {
		t.Parallel()
		srv, h := newTestServer(t, `{"http":{"apiToken":"sec-tok-1"},"bots":[{"id":"a","name":"A"}]}`)
		fakeHub := desktop.NewStreamHub(func(
			ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, _ func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
		) error {
			_ = onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, Preset: preset, Codec: codec})
			_ = onChunk(makeTestH264IDRChunk(0x01, 16))
			<-ctx.Done()
			return ctx.Err()
		})
		defer fakeHub.Close()
		srv.v2LocalHooks = &desktopV2LocalHooks{
			streamHub: fakeHub,
			displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
				return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
			},
			permissions: func(context.Context, string) V2PermissionsState {
				return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
			},
		}
		for _, path := range []string{"/api/meta", "/api/bots"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer sec-tok-1")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
			}
			var info protocol.ServerInfo
			if path == "/api/meta" {
				tbMust(t, json.Unmarshal(rec.Body.Bytes(), &info))
			} else {
				var wrap struct {
					Server protocol.ServerInfo `json:"server"`
				}
				tbMust(t, json.Unmarshal(rec.Body.Bytes(), &wrap))
				info = wrap.Server
			}
			if info.HostID == "" || info.HostID != h.HostID() {
				t.Fatalf("%s ServerInfo.HostID = %q, want %q", path, info.HostID, h.HostID())
			}
			if !protocol.HasCapability(info.Capabilities, protocol.CapDesktopV2) || !protocol.HasCapability(info.Capabilities, protocol.CapDesktopV2RemoteVideo) {
				t.Fatalf("%s missing v2 capabilities: %v", path, info.Capabilities)
			}
		}
		scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "a"})
		defer h.RevokeScopedToken(scopedTok)
		for _, ep := range []string{"/api/desktop/v2/video/ws", "/api/desktop/v2/control/ws"} {
			rScoped := httptest.NewRequest(http.MethodGet, ep, nil)
			rScoped.Host = "127.0.0.1:3789"
			rScoped.Header.Set("Authorization", "Bearer "+scopedTok)
			recScoped := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(recScoped, rScoped)
			tbFailIf(t, recScoped.Code != http.StatusForbidden, "scoped token on %s = %d, want 403", ep, recScoped.Code)
			rUnauth := httptest.NewRequest(http.MethodGet, ep, nil)
			rUnauth.Host = "127.0.0.1:3789"
			recUnauth := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(recUnauth, rUnauth)
			tbFailIf(t, recUnauth.Code != http.StatusUnauthorized, "unauth on %s = %d, want 401", ep, recUnauth.Code)
			rCross := httptest.NewRequest(http.MethodGet, ep, nil)
			rCross.Host = "127.0.0.1:3789"
			rCross.Header.Set("Origin", "https://evil.example")
			rCross.Header.Set("Authorization", "Bearer sec-tok-1")
			recCross := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(recCross, rCross)
			tbFailIf(t, recCross.Code != http.StatusForbidden, "cross-origin on %s = %d, want 403", ep, recCross.Code)
		}
		ts := httptest.NewServer(srv.srv.Handler)
		defer ts.Close()
		dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer sec-tok-1"}}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tbMustf(t, srv.localDesk().SetStreamInput(ctx, false), "SetStreamInput(false): %v")
		cCtrl, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/control/ws?target=local", dialOpts)
		tbFailIf(t, err != nil, "dial control ws: %v", err)
		defer cCtrl.CloseNow()
		_, rawHello, err := cCtrl.Read(ctx)
		tbFailIf(t, err != nil, "read control hello: %v", err)
		var hello V2ControlHelloMsg
		tbFailIf(t, json.Unmarshal(rawHello, &hello) != nil || hello.InputEnabled, "expected inputEnabled=false in hello when streamInputDisabled, got %s", string(rawHello))
		_ = cCtrl.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":9,"event":{"kind":"click","nx":0.5,"ny":0.5}}`))
		_, rawAck := tbVal2(cCtrl.Read(ctx))(t, "read input_disabled ack: %v")
		var ack V2InputAckMsg
		tbFailIf(t, json.Unmarshal(rawAck, &ack) != nil || ack.ID != 9 || ack.OK || ack.Code != ErrCodeInputDisabled, "expected input_disabled ack, got %s", string(rawAck))
		cVid, _ := tbVal2(websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264", dialOpts))(t, "dial video ws: %v")
		defer cVid.CloseNow()
		readUntilConfigAndIDR(t, ctx, cVid)
		srv.notifyTokenChanged("sec-tok-2")
		for name, conn := range map[string]*websocket.Conn{"video": cVid, "control": cCtrl} {
			rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
			_, _, rerr := conn.Read(rctx)
			rcancel()
			tbFailIf(t, rerr == nil, "%s ws did not close after token rotation", name)
			if status := websocket.CloseStatus(rerr); status != websocket.StatusPolicyViolation {
				t.Fatalf("%s ws close status = %v (err=%v), want StatusPolicyViolation", name, status, rerr)
			}
		}
	})
	t.Run(
		"rollback_PEBBLE_DESKTOP_V2_0",
		func(t *testing.T) {
			t.Setenv("PEBBLE_DESKTOP_V2", "0")
			srv, _ := newTestServer(t, `{"http":{"apiToken":"rb-tok"},"bots":[{"id":"a","name":"A"}]}`)
			req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer rb-tok")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			tbFailIf(t, rec.Code != http.StatusOK, "GET /api/meta = %d", rec.Code)
			var info protocol.ServerInfo
			tbMust(t, json.Unmarshal(rec.Body.Bytes(), &info))
			for _, capName := range []string{protocol.CapDesktopV2, protocol.CapDesktopV2HEVC, protocol.CapDesktopV2RemoteVideo} {
				if protocol.HasCapability(info.Capabilities, capName) {
					t.Fatalf("PEBBLE_DESKTOP_V2=0 must not advertise %s; got %v", capName, info.Capabilities)
				}
			}
			for _, ep := range []string{"/api/desktop/v2/video/ws", "/api/desktop/v2/control/ws", "/api/peer/desktop/v2/video/ws", "/api/peer/desktop/v2/control/ws"} {
				r := httptest.NewRequest(http.MethodGet, ep, nil)
				r.Host = "127.0.0.1:3789"
				r.Header.Set("Authorization", "Bearer rb-tok")
				rr := httptest.NewRecorder()
				srv.srv.Handler.ServeHTTP(rr, r)
				if rr.Code != http.StatusNotImplemented || !strings.Contains(rr.Body.String(), protocol.ErrCodeCapabilityUnsupported) {
					t.Fatalf("GET %s with PEBBLE_DESKTOP_V2=0 = %d %s, want 501 capability_unsupported", ep, rr.Code, rr.Body.String())
				}
			}
		},
	)
	t.Run("peer_v2_splice_view_only_ceiling_and_legacy_still_fallback", func(t *testing.T) {
		t.Parallel()
		peerSrv, _ := newTestServer(
			t,
			`{
			"http": {"host": "127.0.0.1", "port": 0, "apiToken": "peer-secret"},
			"desktop": {"allowPeerView": true, "allowPeerControl": false},
			"bots": [{"id": "p", "name": "P"}]
		}`,
		)
		peerHub := desktop.NewStreamHub(func(
			ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, _ func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
		) error {
			_ = onMeta(desktop.H264Meta{Width: 1440, Height: 900, LogicalWidth: 1440, LogicalHeight: 900, FPS: 30, Preset: preset, Codec: codec, Backend: "peer/sck"})
			_ = onChunk(makeTestH264IDRChunk(0x42, 32))
			<-ctx.Done()
			return ctx.Err()
		})
		defer peerHub.Close()
		peerSrv.v2LocalHooks = &desktopV2LocalHooks{
			streamHub: peerHub,
			displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
				return desktop.DisplayMetrics{LogicalWidth: 1440, LogicalHeight: 900, PixelWidth: 2880, PixelHeight: 1800}
			},
			permissions: func(context.Context, string) V2PermissionsState {
				return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
			},
		}
		peerTS := httptest.NewServer(peerSrv.srv.Handler)
		defer peerTS.Close()
		legacyJPEG := makeTestJPEGBytes(t, 64, 48)
		legacyB64 := base64.StdEncoding.EncodeToString(legacyJPEG)
		legacyPeerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/peer/desktop/thumb" {
				writeJSON(w, http.StatusOK, map[string]any{"jpegBase64": legacyB64, "hash": "h-legacy-1", "powerState": "running", "logicalWidth": 1280, "logicalHeight": 960})
				return
			}
			http.NotFound(w, r)
		}))
		defer legacyPeerTS.Close()
		activeSrv, activeHub := newTestServer(t, fmt.Sprintf(
			`{
			"http": {"host": "127.0.0.1", "port": 0, "apiToken": "active-secret"},
			"bots": [{"id": "a", "name": "A"}],
			"sync": {
				"peers": [
					{"id": "standby-v2", "label": "Standby V2", "url": %q, "token": "peer-secret"},
					{"id": "standby-legacy", "label": "Standby Legacy", "url": %q, "token": "legacy-tok"}
				]
			}
		}`,
			peerTS.URL, legacyPeerTS.URL,
		))
		activeTS := httptest.NewServer(activeSrv.srv.Handler)
		defer activeTS.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer active-secret"}}}
		pVid, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(activeTS.URL, "http")+"/api/desktop/v2/video/ws?target=host:standby-v2&codec=h264", dialOpts)
		tbFailIf(t, err != nil, "dial peer v2 video ws: %v", err)
		defer pVid.CloseNow()
		_, cfgHdr, _, idrHdr := readUntilConfigAndIDR(t, ctx, pVid)
		tbFailIf(t, cfgHdr.Width != 1440 || cfgHdr.Height != 900 || idrHdr.Flags&V2FlagKey == 0, "unexpected spliced peer video frame: cfg=%+v idr=%+v", cfgHdr, idrHdr)
		pCtrl, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(activeTS.URL, "http")+"/api/desktop/v2/control/ws?target=host:standby-v2", dialOpts)
		tbFailIf(t, err != nil, "dial peer v2 control ws: %v", err)
		defer pCtrl.CloseNow()
		_, rawHello, err := pCtrl.Read(ctx)
		tbFailIf(t, err != nil, "read peer hello: %v", err)
		var peerHello V2ControlHelloMsg
		tbFailIf(t, json.Unmarshal(rawHello, &peerHello) != nil || peerHello.InputEnabled, "expected inputEnabled=false on view-only peer hello, got %s", string(rawHello))
		_ = pCtrl.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":55,"event":{"kind":"click","nx":0.5,"ny":0.5}}`))
		_, rawAck, err := pCtrl.Read(ctx)
		tbFailIf(t, err != nil, "read peer control ack: %v", err)
		var peerAck V2InputAckMsg
		tbFailIf(t, json.Unmarshal(rawAck, &peerAck) != nil || peerAck.ID != 55 || peerAck.OK || peerAck.Code != ErrCodePeerControlDisabled, "expected peer_control_disabled ack, got %s", string(rawAck))
		lVid, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(activeTS.URL, "http")+"/api/desktop/v2/video/ws?target=host:standby-legacy", dialOpts)
		tbFailIf(t, err != nil, "dial legacy peer video ws: %v", err)
		defer lVid.CloseNow()
		var gotLegacyStill bool
		for !gotLegacyStill {
			typ, data := tbVal2(lVid.Read(ctx))(t, "read legacy peer fallback frame: %v")
			if typ != websocket.MessageBinary {
				continue
			}
			h, payload := tbVal2(DecodeV2Frame(data))(t, "decode legacy peer StillJPEG: %v")
			tbFailIf(t, h.MsgType != V2MsgStillJPEG || h.Codec != V2CodecJPEG || h.Flags&V2FlagRemoteFallback == 0 || h.Width != 64 || h.Height != 48 || h.LogicalW != 1280 || h.LogicalH != 960 || !bytes.Equal(payload, legacyJPEG), "unexpected legacy peer StillJPEG header: %+v (payloadLen=%d)", h, len(payload))
			gotLegacyStill = true
		}
		nodeJPEG := makeTestJPEGBytes(t, 80, 60)
		nodeB64 := base64.StdEncoding.EncodeToString(nodeJPEG)
		nodeCtx, nodeCancel := context.WithCancel(ctx)
		defer nodeCancel()
		nodeReady := make(chan struct{})
		go func() {
			first := true
			for nodeCtx.Err() == nil {
				if first {
					first = false
					close(nodeReady)
				}
				cmd, perr := activeHub.Nodes().Poll(nodeCtx, node.PollRequest{ID: "exec-1", Name: "Exec Node 1", OS: "linux", Arch: "amd64", Permissions: []string{node.PermExec, node.PermDesktop}}, 2*time.Second)
				if perr != nil || cmd == nil {
					continue
				}
				if cmd.Action == "desktop_thumb" {
					out, _ := json.Marshal(map[string]any{"jpegBase64": nodeB64, "hash": "h-node-1", "powerState": "running", "logicalWidth": 1600, "logicalHeight": 1200})
					_ = activeHub.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "exec-1", OK: true, Output: string(out)})
				}
			}
		}()
		<-nodeReady
		regDeadline := time.Now().Add(time.Second)
		for time.Now().Before(regDeadline) {
			if n, ok := activeHub.Nodes().Get("exec-1"); ok && n.Connected {
				break
			}
			time.Sleep(1 * time.Millisecond)
		}
		nVid, _ := tbVal2(websocket.Dial(ctx, "ws"+strings.TrimPrefix(activeTS.URL, "http")+"/api/desktop/v2/video/ws?target=node:exec-1", dialOpts))(t, "dial node video ws: %v")
		defer nVid.CloseNow()
		var gotNodeStill bool
		for !gotNodeStill {
			typ, data := tbVal2(nVid.Read(ctx))(t, "read node StillJPEG: %v")
			if typ != websocket.MessageBinary {
				continue
			}
			h, payload := tbVal2(DecodeV2Frame(data))(t, "decode node StillJPEG: %v")
			tbFailIf(t, h.MsgType != V2MsgStillJPEG || h.Codec != V2CodecJPEG || h.Flags&V2FlagRemoteFallback == 0 || h.Width != 80 || h.Height != 60 || h.LogicalW != 1600 || h.LogicalH != 1200 || !bytes.Equal(payload, nodeJPEG), "unexpected node StillJPEG header: %+v", h)
			gotNodeStill = true
		}
		tbFailNowIf(t, !gotNodeStill, "expected StillJPEG frame from execution node")
		localJPEG := makeTestJPEGBytes(t, 96, 72)
		localB64 := base64.StdEncoding.EncodeToString(localJPEG)
		activeSrv.v2LocalHooks = &desktopV2LocalHooks{
			frame: func(context.Context, string, int, int) (*desktop.FrameResult, error) {
				return &desktop.FrameResult{JPEGBase64: localB64, ImageWidth: 96, ImageHeight: 72, LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1440, Backend: "fake-jpeg"}, nil
			},
		}
		jVid, _ := tbVal2(websocket.Dial(ctx, "ws"+strings.TrimPrefix(activeTS.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=jpeg&preset=medium", dialOpts))(t, "dial local jpeg video ws: %v")
		defer jVid.CloseNow()
		var gotLocalReady, gotLocalJPEG bool
		for !(gotLocalReady && gotLocalJPEG) {
			typ, data := tbVal2(jVid.Read(ctx))(t, "read local jpeg stream: %v")
			if typ == websocket.MessageText {
				var vr V2VideoReadyMsg
				if json.Unmarshal(data, &vr) == nil && vr.Type == "video_ready" && vr.Codec == "jpeg" {
					gotLocalReady = true
				}
				continue
			}
			h, payload := tbVal2(DecodeV2Frame(data))(t, "decode local StillJPEG: %v")
			tbFailIf(t, h.MsgType != V2MsgStillJPEG || h.Codec != V2CodecJPEG || h.Width != 96 || h.Height != 72 || h.LogicalW != 1920 || h.LogicalH != 1440 || !bytes.Equal(payload, localJPEG), "unexpected local StillJPEG frame: %+v", h)
			gotLocalJPEG = true
		}
		noViewPeer, _ := newTestServer(
			t,
			`{
			"http": {"host": "127.0.0.1", "port": 0, "apiToken": "nv-tok"},
			"desktop": {"allowPeerView": false, "allowPeerControl": false},
			"bots": [{"id": "p", "name": "P"}]
		}`,
		)
		for _, ep := range []string{"/api/peer/desktop/v2/video/ws", "/api/peer/desktop/v2/control/ws"} {
			req := httptest.NewRequest(http.MethodGet, ep, nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer nv-tok")
			rec := httptest.NewRecorder()
			noViewPeer.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), ErrCodePeerViewDisabled) {
				t.Fatalf("GET %s with allowPeerView=false = %d %s, want 403 peer_view_disabled", ep, rec.Code, rec.Body.String())
			}
		}
	})
}
func TestDesktopControlLeaseEnforcedInHTTPAndV2ControlWS(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"lease-tok"},"bots":[{"id":"a","name":"A"}]}`)
	srv.desktopCoord().SetControlLeaseTTL(350 * time.Millisecond)
	var (
		inMu     sync.Mutex
		recorded []desktop.UnifiedInput
	)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
		permissions: func(context.Context, string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
			inMu.Lock()
			recorded = append(recorded, ev)
			inMu.Unlock()
			return nil
		},
		clipboardSet: func(context.Context, string, string) error {
			return nil
		},
	}
	mux := srv.srv.Handler
	doJSON := func(method, path, body, headerClientID string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer lease-tok")
		if headerClientID != "" {
			r.Header.Set("X-Pebble-Client-Id", headerClientID)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	tbMustf(t, srv.localDesk().SetStreamInput(context.Background(), false), "SetStreamInput(false): %v")
	if _, err := srv.desktopCoord().ClaimControl("local", "client-a", "MacBook", false); err != nil {
		t.Fatalf("ClaimControl client-a: %v", err)
	}
	aliasTarget := "host:" + srv.selfHostID()
	stateRec := doJSON(http.MethodGet, "/api/desktop/state?target="+aliasTarget, "", "")
	if stateRec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/state?target=%s = %d: %s", aliasTarget, stateRec.Code, stateRec.Body.String())
	}
	var stateResp struct {
		Target string              `json:"target"`
		Screen desktop.ScreenState `json:"screen"`
	}
	tbMustf(t, json.Unmarshal(stateRec.Body.Bytes(), &stateResp), "unmarshal desktop state response: %v")
	tbFailIf(t, stateResp.Screen.Owner != desktop.OwnerHumanManual || stateResp.Screen.OwnerClientID != "client-a", "GET /api/desktop/state?target=%s screen = %+v, want owner=%s client-a", aliasTarget, stateResp.Screen, desktop.OwnerHumanManual)
	for name, tc := range map[string]struct {
		body, header string
	}{
		"header_other": {body: `{"target":"local","kind":"key","key":"a"}`, header: "client-b"}, "payload_other": {body: `{"target":"local","clientId":"client-b","kind":"key","key":"a"}`, header: ""}, "unidentified": {body: `{"target":"local","kind":"key","key":"a"}`, header: ""},
	} {
		if rec := doJSON(http.MethodPost, "/api/desktop/input", tc.body, tc.header); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"control_held"`) || !strings.Contains(rec.Body.String(), `"ownerClientId":"client-a"`) {
			t.Fatalf("%s: POST /api/desktop/input = %d %s, want 409 control_held", name, rec.Code, rec.Body.String())
		}
	}
	if focusRec := doJSON(http.MethodPost, "/api/desktop/focus", `{"target":"local","app":"Finder"}`, "client-b"); focusRec.Code != http.StatusConflict || !strings.Contains(focusRec.Body.String(), `"code":"control_held"`) {
		t.Fatalf("POST /api/desktop/focus by non-owner = %d %s, want 409 control_held", focusRec.Code, focusRec.Body.String())
	}
	for i := 0; i < 6; i++ {
		time.Sleep(70 * time.Millisecond)
		if rec := doJSON(http.MethodPost, "/api/desktop/input", `{"target":"local","kind":"key","key":"a"}`, "client-a"); rec.Code == http.StatusConflict {
			t.Fatalf("lease owner client-a refresh #%d got 409 control_held: %s", i, rec.Body.String())
		}
	}
	if st := srv.desktopCoord().ScreenState("local"); st.Owner != desktop.OwnerHumanManual || st.OwnerClientID != "client-a" {
		t.Fatalf("expected client-a lease kept alive via HTTP input heartbeat, got %+v", st)
	}
	tbMustf(t, srv.localDesk().SetStreamInput(context.Background(), true), "SetStreamInput(true): %v")
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	dialCtrl := func(headerClientID, query string) *websocket.Conn {
		t.Helper()
		hdr := http.Header{"Authorization": []string{"Bearer lease-tok"}}
		if headerClientID != "" {
			hdr.Set("X-Pebble-Client-Id", headerClientID)
		}
		u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local" + query
		c, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: hdr})
		tbFailIf(t, err != nil, "dial control ws (%s): %v", u, err)
		tbMustf(t, tbDrop2(c.Read(ctx)), "read hello: %v")
		return c
	}
	tbMustf(t, tbDrop1(srv.desktopCoord().ClaimControl("local", "client-a", "MacBook", true)), "re-claim client-a: %v")
	ownerConn := dialCtrl("client-a", "")
	defer ownerConn.CloseNow()
	otherConn := dialCtrl("client-b", "")
	defer otherConn.CloseNow()
	anonConn := dialCtrl("", "")
	defer anonConn.CloseNow()
	for name, c := range map[string]*websocket.Conn{"client-b": otherConn, "anon": anonConn} {
		tbMustf(t, c.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":11,"event":{"kind":"key","key":"x"}}`)), "%s write input: %v", name)
		var ack V2InputAckMsg
		var rawAck []byte
		for {
			var err error
			_, rawAck, err = c.Read(ctx)
			tbFailIf(t, err != nil, "%s read input_ack: %v", name, err)
			if json.Unmarshal(rawAck, &ack) == nil && ack.Type == "input_ack" {
				break
			}
		}
		tbFailIf(t, ack.ID != 11 || ack.OK || ack.Code != "control_held", "%s expected control_held ack, got %s", name, string(rawAck))
	}
	tbMustf(t, otherConn.Write(ctx, websocket.MessageText, []byte(`{"type":"clipboard_set","id":12,"text":"hijack"}`)), "client-b clipboard_set write: %v")
	var clipAck V2ClipboardDataMsg
	var rawClip []byte
	for {
		var err error
		_, rawClip, err = otherConn.Read(ctx)
		tbFailIf(t, err != nil, "client-b clipboard_set read: %v", err)
		if json.Unmarshal(rawClip, &clipAck) == nil && clipAck.ID == 12 {
			break
		}
	}
	tbFailIf(t, clipAck.OK || clipAck.Code != "control_held", "expected control_held on clipboard_set, got %s", string(rawClip))
	inMu.Lock()
	blockedCount := len(recorded)
	inMu.Unlock()
	tbFailIf(t, blockedCount != 0, "expected 0 injected events from non-owner clients, got %d", blockedCount)
	for i := 1; i <= 6; i++ {
		time.Sleep(70 * time.Millisecond)
		msg := fmt.Sprintf(`{"type":"input","id":%d,"event":{"kind":"key","key":"a"}}`, 20+i)
		tbMustf(t, ownerConn.Write(ctx, websocket.MessageText, []byte(msg)), "owner write #%d: %v", i)
		for {
			_, rawAck, err := ownerConn.Read(ctx)
			tbFailIf(t, err != nil, "owner read ack #%d: %v", i, err)
			var env struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(rawAck, &env) == nil && env.Type != "input_ack" {
				continue
			}
			var ack V2InputAckMsg
			tbFailIf(t, json.Unmarshal(rawAck, &ack) != nil || !ack.OK || ack.ID != uint64(20+i), "owner ack #%d failed: %s", i, string(rawAck))
			break
		}
	}
	if st := srv.desktopCoord().ScreenState("local"); st.Owner != desktop.OwnerHumanManual || st.OwnerClientID != "client-a" {
		t.Fatalf("expected client-a lease still active after WS input heartbeats, got %+v", st)
	}
	srv.desktopCoord().ReleaseControl("local", "client-a")
	tbMustf(t, otherConn.Write(ctx, websocket.MessageText, []byte(`{"type":"take_over_control"}`)), "client-b take_over_control write: %v")
	for {
		_, rawRole, err := otherConn.Read(ctx)
		tbFailIf(t, err != nil, "client-b control_role read: %v", err)
		var env struct {
			Type string `json:"type"`
			Role string `json:"role"`
		}
		if json.Unmarshal(rawRole, &env) == nil && env.Type == "control_role" {
			tbFailIf(t, env.Role != string(desktop.ControlRoleController), "expected client-b role=controller after takeover, got %s", string(rawRole))
			break
		}
	}
	tbMustf(t, otherConn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","id":31,"event":{"kind":"key","key":"z"}}`)), "client-b post-release write: %v")
	var postAck V2InputAckMsg
	for {
		_, rawAck, err := otherConn.Read(ctx)
		tbFailIf(t, err != nil, "client-b post-release read: %v", err)
		var env struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(rawAck, &env) == nil && env.Type != "input_ack" {
			continue
		}
		tbFailIf(t, json.Unmarshal(rawAck, &postAck) != nil || !postAck.OK || postAck.ID != 31, "expected client-b ok=true after release, got %s", string(rawAck))
		break
	}
}

type asyncHTTPDesktopHarness struct {
	started, release chan struct{}
}

func (a *asyncHTTPDesktopHarness) Kind() string                             { return "opencode" }
func (a *asyncHTTPDesktopHarness) Label() string                            { return "OpenCode" }
func (a *asyncHTTPDesktopHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (a *asyncHTTPDesktopHarness) Close()                                   {}
func (a *asyncHTTPDesktopHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case <-a.started:
	default:
		close(a.started)
	}
	select {
	case <-a.release:
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "async_1", Text: "async desktop done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func TestDesktopTaskHTTPAsyncRoute(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	ah, reg := &asyncHTTPDesktopHarness{started: make(chan struct{}), release: make(chan struct{})}, harness.NewRegistry()
	reg.Register(ah)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DesktopHarness: "opencode", DesktopModel: "anthropic/claude-haiku-4-5", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	start, req := time.Now(), httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","goal":"run background ui job","async":true}`))
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/desktop/task async=true = %d: %s", rec.Code, rec.Body.String())
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("async HTTP desktop_task blocked for %v", elapsed)
	}
	var resp struct {
		OK       bool   `json:"ok"`
		Async    bool   `json:"async"`
		TaskID   string `json:"taskId"`
		Status   string `json:"status"`
		Target   string `json:"target"`
		Mode     string `json:"mode"`
		Delivery string `json:"delivery"`
		Message  string `json:"message"`
	}
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &resp), "unmarshal async response: %v")
	tbFailIf(t, !resp.OK || !resp.Async || resp.TaskID == "" || resp.Status == "" || resp.Target != "local" || resp.Mode != "desktop" || resp.Delivery != state.TaskDeliveryWake || resp.Message == "", "unexpected async desktop_task response: %+v", resp)
	badReq := httptest.NewRequest(http.MethodPost, "/api/desktop/task", bytes.NewBufferString(`{"botId":"ops","nodeId":"local","goal":"bad delivery","async":true,"delivery":"invalid"}`))
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid delivery, got %d: %s", badRec.Code, badRec.Body.String())
	}
	select {
	case <-ah.started:
	case <-time.After(3 * time.Second):
		t.Fatal("async desktop worker did not start")
	}
	close(ah.release)
	if doneTask, err := h.WaitTask(context.Background(), resp.TaskID); err != nil || doneTask.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask(%s) = %+v err=%v", resp.TaskID, doneTask, err)
	}
}
func TestDesktopV2CellularTransportAndPriorityPong(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-cell-tok"},"bots":[{"id":"a","name":"A"}]}`)
	ctrl := &testFakeStreamCtrl{}
	fakeHub := desktop.NewStreamHub(func(
		ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, onReady func(desktop.StreamControl), onChunk func(desktop.H264Chunk) error,
	) error {
		if err := onMeta(desktop.H264Meta{Width: 1080, Height: 608, LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 15, BitrateKbps: 1200, Preset: preset, Codec: codec, Backend: "fake/nvenc"}); err != nil {
			return err
		}
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(makeTestH264IDRChunk(0xC1, 64)); err != nil {
			return err
		}
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		var seq byte
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				seq++
				if err := onChunk(makeTestH264DeltaChunk(seq, 48)); err != nil {
					return err
				}
			}
		}
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/video/ws?target=local&codec=h264&preset=auto&net=cellular&maxW=1280&maxH=1080", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-cell-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, dialOpts))(t, "dial cellular video ws: %v")
	defer conn.CloseNow()
	ready, _, _, _ := readUntilConfigAndIDR(t, ctx, conn)
	if ready.TransportClass != string(desktop.TransportCellular) {
		t.Fatalf("TransportClass = %q, want %q", ready.TransportClass, desktop.TransportCellular)
	}
	wantCellPreset, wantCellKbps, _, _ := desktop.InitialAutoProfile(desktop.TransportCellular, 1280)
	tbFailIf(t, ready.Preset != wantCellPreset, "cellular initial preset = %q, want %s", ready.Preset, wantCellPreset)
	tbFailIf(t, ready.BitrateKbps != wantCellKbps, "cellular initial bitrate = %d, want %d", ready.BitrateKbps, wantCellKbps)
	tPing := time.Now()
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","ts":12345678}`)), "write ping: %v")
	var gotPong bool
	for !gotPong {
		if typ, data := tbVal2(conn.Read(ctx))(t, "read while awaiting pong: %v"); typ == websocket.MessageText {
			var pong V2PongMsg
			if json.Unmarshal(data, &pong) == nil && pong.Type == "pong" && pong.TS >= tPing.UnixMilli()-1000 && pong.TS <= time.Now().UnixMilli()+1000 {
				gotPong = true
			}
		}
	}
	if dur := time.Since(tPing); dur > 500*time.Millisecond {
		t.Fatalf("priority pong latency = %v, want <500ms", dur)
	}
}
func TestDesktopV2ControlRealtimeClipboardWatchAndEchoSuppression(t *testing.T) {
	origPoll := v2ClipboardWatchIntervalPoll
	v2ClipboardWatchIntervalPoll = 25 * time.Millisecond
	t.Cleanup(func() { v2ClipboardWatchIntervalPoll = origPoll })
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-clip-watch-tok"},"bots":[{"id":"a","name":"A"}]}`)
	var (
		clipMu   sync.Mutex
		clipText = "seed-initial"
	)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
		permissions: func(context.Context, string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		clipboardGet: func(context.Context, string) (string, error) {
			clipMu.Lock()
			defer clipMu.Unlock()
			return clipText, nil
		},
		clipboardSet: func(_ context.Context, _ string, text string) error {
			clipMu.Lock()
			clipText = text
			clipMu.Unlock()
			return nil
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctrlURL, dialOpts := "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/desktop/v2/control/ws?target=local", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-clip-watch-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _ := tbVal2(websocket.Dial(ctx, ctrlURL, dialOpts))(t, "dial control ws: %v")
	defer conn.CloseNow()
	tbMustf(t, tbDrop2(conn.Read(ctx)), "read hello: %v")
	msgCh, readErrCh := make(chan V2ClipboardDataMsg, 8), make(chan error, 1)
	go func() {
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				readErrCh <- rerr
				return
			}
			var cm V2ClipboardDataMsg
			if json.Unmarshal(raw, &cm) == nil && cm.Type == "clipboard_data" {
				msgCh <- cm
			}
		}
	}()
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"clipboard_set","id":1,"text":"from-client"}`)), "write clipboard_set: %v")
	select {
	case ack := <-msgCh:
		tbFailIf(t, ack.ID != 1 || !ack.OK, "unexpected clipboard_set ack: %+v", ack)
	case rerr := <-readErrCh:
		t.Fatalf("read clipboard_set ack failed: %v", rerr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for clipboard_set ack")
	}
	select {
	case extra := <-msgCh:
		t.Fatalf("expected no echo push after client clipboard_set, got %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
	clipMu.Lock()
	clipText = "copied-on-remote-utf8-ok"
	clipMu.Unlock()
	select {
	case pushMsg := <-msgCh:
		tbFailIf(t, pushMsg.ID != 0 || !pushMsg.OK || pushMsg.Text != "copied-on-remote-utf8-ok", "unexpected proactive clipboard push: %+v", pushMsg)
	case rerr := <-readErrCh:
		t.Fatalf("expected proactive clipboard_data push from watcher: %v", rerr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for proactive clipboard push")
	}
}

func TestDesktopV2ControlPongEchoesSeqAndClientTS(t *testing.T) {
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-pong-echo-tok"},"bots":[{"id":"a","name":"A"}]}`)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
		permissions: func(context.Context, string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctrlURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-pong-echo-tok"}}}
	conn, _ := tbVal2(websocket.Dial(ctx, ctrlURL, dialOpts))(t, "dial control ws: %v")
	defer conn.CloseNow()
	tbMustf(t, tbDrop2(conn.Read(ctx)), "read hello: %v")

	const wantSeq uint64 = 7
	const wantClientTS int64 = 1734500000123
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","seq":7,"ts":1734500000123,"clientTs":1734500000123}`)), "write ping: %v")
	var gotPong V2PongMsg
	for {
		mt, raw, err := conn.Read(ctx)
		tbMustf(t, err, "read pong: %v")
		if mt != websocket.MessageText {
			continue
		}
		if json.Unmarshal(raw, &gotPong) == nil && gotPong.Type == "pong" {
			break
		}
	}
	tbFailIf(t, gotPong.Seq != wantSeq || gotPong.ClientTS != wantClientTS || gotPong.TS <= 0, "expected pong echoing seq=%d clientTs=%d, got %+v", wantSeq, wantClientTS, gotPong)

	// Self-control read-only control WS path must also echo seq & clientTs verbatim.
	selfURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local&selfControl=1"
	selfConn, _ := tbVal2(websocket.Dial(ctx, selfURL, dialOpts))(t, "dial self-control ws: %v")
	defer selfConn.CloseNow()
	tbMustf(t, tbDrop2(selfConn.Read(ctx)), "read self-control hello: %v")
	tbMustf(t, selfConn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","seq":9,"ts":1734500000456,"clientTs":1734500000456}`)), "write self-control ping: %v")
	var selfPong V2PongMsg
	for {
		mt, raw, err := selfConn.Read(ctx)
		tbMustf(t, err, "read self-control pong: %v")
		if mt != websocket.MessageText {
			continue
		}
		if json.Unmarshal(raw, &selfPong) == nil && selfPong.Type == "pong" {
			break
		}
	}
	tbFailIf(t, selfPong.Seq != 9 || selfPong.ClientTS != 1734500000456 || selfPong.TS <= 0, "expected self-control pong echoing seq=9 clientTs=1734500000456, got %+v", selfPong)
}
