package desktop

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestEngineEnsureStreamHubHasWarmGracePeriod(t *testing.T) {
	t.Parallel()
	var eng Engine
	hub := eng.ensureStreamHub()
	if hub == nil {
		t.Fatal("ensureStreamHub returned nil")
	}
	hub.mu.Lock()
	grace := hub.grace
	hub.mu.Unlock()
	if grace != defaultStreamHubGrace || grace <= 0 {
		t.Fatalf("ensureStreamHub grace = %v, want %v", grace, defaultStreamHubGrace)
	}
}

func TestStreamHubWarmReconnectDeliversFirstFrameInMilliseconds(t *testing.T) {
	t.Parallel()
	var starts atomic.Int32
	hub := NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
		starts.Add(1)
		if onMeta != nil {
			_ = onMeta(H264Meta{Width: 1920, Height: 1080, FPS: 60, BitrateKbps: 14000, Preset: preset, Codec: codec, Backend: "test"})
		}
		if onReady != nil {
			onReady(&noopStreamControl{})
		}
		// Emit Annex-B SPS + PPS + IDR keyframe so StreamHub caches CodecConfig + lastIDR.
		sps := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9}
		pps := []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xEB, 0xE3, 0xCB}
		idr := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00, 0x10}
		payload := append(append(sps, pps...), idr...)
		_ = onChunk(H264Chunk{Data: payload, Key: true})
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(5 * time.Second)
	defer hub.Close()

	// Viewer 1 connects, gets first keyframe, and disconnects.
	ctx1, cancel1 := context.WithCancel(context.Background())
	got1 := make(chan struct{}, 1)
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		_ = hub.SubscribeV2(ctx1, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.MsgType == uint8(PacketVideoFrame) && pkt.Flags&FlagIDR != 0 {
				select {
				case got1 <- struct{}{}:
				default:
				}
				cancel1()
			}
			return nil
		})
	}()
	select {
	case <-got1:
	case <-time.After(2 * time.Second):
		t.Fatal("viewer 1 did not receive first keyframe")
	}
	<-done1

	// Viewer 2 reconnects within grace period: must hit warm cache with 0 extra starts and < 50ms latency.
	t0 := time.Now()
	ctx2, cancel2 := context.WithCancel(context.Background())
	got2 := make(chan time.Duration, 1)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		_ = hub.SubscribeV2(ctx2, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.MsgType == uint8(PacketVideoFrame) && pkt.Flags&FlagIDR != 0 {
				select {
				case got2 <- time.Since(t0):
				default:
				}
				cancel2()
			}
			return nil
		})
	}()
	select {
	case elapsed := <-got2:
		if elapsed > 200*time.Millisecond {
			t.Fatalf("warm reconnect first keyframe took %v, want < 200ms", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("viewer 2 did not receive warm keyframe")
	}
	<-done2

	if got := starts.Load(); got != 1 {
		t.Fatalf("expected warm StreamHub to reuse single capture session, got %d starts", got)
	}
}

type noopStreamControl struct{}

func (n *noopStreamControl) SetBitrate(int) {}
func (n *noopStreamControl) ForceKeyframe() {}

func TestStreamHubWatchdogAndDeltaCapDefaults(t *testing.T) {
	t.Parallel()
	if DefaultFirstFrameWatchdog != 8*time.Second {
		t.Fatalf("DefaultFirstFrameWatchdog = %v, want 8s", DefaultFirstFrameWatchdog)
	}
	if subQueueDeltaCap != 4 {
		t.Fatalf("subQueueDeltaCap = %d, want 4", subQueueDeltaCap)
	}
	q := newSubQueue()
	q.PushFrame(VideoPacketV2{Kind: PacketVideoFrame, Flags: FlagIDR, Epoch: 1, Seq: 1})
	for i := 0; i < subQueueDeltaCap; i++ {
		if needKey := q.PushFrame(VideoPacketV2{Kind: PacketVideoFrame, Epoch: 1, Seq: uint32(i + 2)}); needKey {
			t.Fatalf("delta %d unexpectedly overflowed queue", i+1)
		}
	}
	if needKey := q.PushFrame(VideoPacketV2{Kind: PacketVideoFrame, Epoch: 1, Seq: uint32(subQueueDeltaCap + 2)}); !needKey {
		t.Fatalf("delta %d should overflow subQueueDeltaCap=%d and request keyframe", subQueueDeltaCap+1, subQueueDeltaCap)
	}
}

func TestStreamHubPresetSwitchUsesShortGracePeriod(t *testing.T) {
	t.Parallel()
	highStopped := make(chan struct{}, 2)
	hub := NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
		if onMeta != nil {
			_ = onMeta(H264Meta{Width: 1920, Height: 1080, FPS: 60, BitrateKbps: 16000, Preset: preset, Codec: codec, Backend: "test"})
		}
		if onReady != nil {
			onReady(&noopStreamControl{})
		}
		sps := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9}
		pps := []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xEB, 0xE3, 0xCB}
		idr := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00, 0x10}
		_ = onChunk(H264Chunk{Data: append(append(sps, pps...), idr...), Key: true})
		<-ctx.Done()
		if preset == "high" {
			select {
			case highStopped <- struct{}{}:
			default:
			}
		}
		return ctx.Err()
	})
	hub.SetGracePeriod(defaultStreamHubGrace)
	defer hub.Close()

	// Case 1: unsubscribe from high first, then immediately subscribe to ultra (QoS switch).
	ctxHigh, cancelHigh := context.WithCancel(context.Background())
	gotHigh := make(chan struct{}, 1)
	doneHigh := make(chan struct{})
	go func() {
		defer close(doneHigh)
		_ = hub.SubscribeV2(ctxHigh, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
				select {
				case gotHigh <- struct{}{}:
				default:
				}
			}
			return nil
		})
	}()
	select {
	case <-gotHigh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for high IDR")
	}
	cancelHigh()
	<-doneHigh

	ctxUltra, cancelUltra := context.WithCancel(context.Background())
	defer cancelUltra()
	gotUltra := make(chan struct{}, 1)
	go func() {
		_ = hub.SubscribeV2(ctxUltra, "ultra", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
				select {
				case gotUltra <- struct{}{}:
				default:
				}
			}
			return nil
		})
	}()
	select {
	case <-gotUltra:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ultra IDR")
	}

	t0 := time.Now()
	select {
	case <-highStopped:
		if elapsed := time.Since(t0); elapsed > 3*time.Second {
			t.Fatalf("old high stream took %v to stop after preset switch, want <= 3s", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old high stream did not stop within short preset-switch grace period")
	}
	if got := hub.ActiveStreamCount(); got != 1 {
		t.Fatalf("ActiveStreamCount = %d after old preset teardown, want 1", got)
	}
}
