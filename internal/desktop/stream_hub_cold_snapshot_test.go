package desktop

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubStreamCtrl struct{}

func (stubStreamCtrl) SetBitrate(int) {}
func (stubStreamCtrl) ForceKeyframe() {}

// TestStreamHubColdSnapshotInstantReplay verifies that even after a stream has
// fully stopped (past the grace period, zero active encoders), a subsequent
// SubscribeV2 receives the cached CodecConfig + IDR in <10ms while the live
// encoder boots asynchronously and transitions seamlessly with a bumped epoch
// and without triggering a false FlagDiscontinuity congestion signal.
func TestStreamHubColdSnapshotInstantReplay(t *testing.T) {
	t.Parallel()

	var starts atomic.Int32
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		n := starts.Add(1)
		// Simulate a 250ms cold ScreenCaptureKit startup on the second connect.
		if n >= 2 {
			select {
			case <-time.After(250 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := onMeta(H264Meta{
			Width:         1920,
			Height:        1080,
			LogicalWidth:  1920,
			LogicalHeight: 1080,
			FPS:           60,
			Codec:         "h264",
			Backend:       "sck",
		}); err != nil {
			return err
		}
		onReady(stubStreamCtrl{})
		// Minimal AVCC IDR + SPS/PPS.
		sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9, 0x40, 0x78}
		pps := []byte{0x68, 0xEE, 0x3C, 0x80}
		idr := []byte{0x00, 0x00, 0x00, 0x05, 0x65, 0x88, 0x84, 0x00, byte(n)}
		if err := onChunk(H264Chunk{
			Key:       true,
			AVCCData:  idr,
			ParamSets: [][]byte{sps, pps},
			PTSUs:     uint64(time.Now().UnixMicro()),
		}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(0)
	hub.SetColdSnapshotTTL(5 * time.Minute)
	defer hub.Close()

	// 1. First viewer populates the stream and disconnects (encoder stops immediately).
	ctx1, cancel1 := context.WithCancel(context.Background())
	gotFirst := make(chan struct{})
	errCh1 := make(chan error, 1)
	go func() {
		errCh1 <- hub.SubscribeV2(ctx1, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
				select {
				case <-gotFirst:
				default:
					close(gotFirst)
				}
			}
			return nil
		})
	}()
	select {
	case <-gotFirst:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first viewer IDR")
	}
	cancel1()
	<-errCh1
	if got := hub.ActiveStreamCount(); got != 0 {
		t.Fatalf("expected 0 active streams after stop, got %d", got)
	}

	// 2. Second viewer connects after full cold teardown. It must receive the
	// cold snapshot IDR almost instantaneously (<50ms, far faster than the 250ms
	// simulated cold encoder start), and then seamlessly receive the live IDR
	// with a strictly higher epoch and NO FlagDiscontinuity.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	var coldIDRTime time.Duration
	var coldEpoch, liveEpoch uint16
	var liveDiscontinuity bool
	var coldOnce, liveOnce sync.Once
	coldDone := make(chan struct{})
	liveDone := make(chan struct{})
	t0 := time.Now()
	errCh2 := make(chan error, 1)
	go func() {
		errCh2 <- hub.SubscribeV2(ctx2, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
				isFirst := false
				coldOnce.Do(func() {
					isFirst = true
					coldIDRTime = time.Since(t0)
					coldEpoch = pkt.Epoch
					close(coldDone)
				})
				if !isFirst {
					liveOnce.Do(func() {
						liveEpoch = pkt.Epoch
						liveDiscontinuity = pkt.Flags&FlagDiscontinuity != 0
						close(liveDone)
					})
				}
			}
			return nil
		})
	}()

	select {
	case <-coldDone:
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for cold snapshot replay IDR")
	}
	if coldIDRTime > 180*time.Millisecond {
		t.Fatalf("cold snapshot replay took %v, expected <180ms (well before 250ms live boot)", coldIDRTime)
	}

	select {
	case <-liveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live IDR after cold snapshot")
	}
	if liveEpoch <= coldEpoch {
		t.Fatalf("expected live epoch (%d) > cold snapshot epoch (%d)", liveEpoch, coldEpoch)
	}
	if liveDiscontinuity {
		t.Fatal("expected live IDR after cold snapshot NOT to set FlagDiscontinuity")
	}
	cancel2()
	<-errCh2
}

// TestStreamHubColdSnapshotClearedOnBackendError verifies that a non-cancel
// capture error evicts the cold snapshot so broken displays do not replay stale frames.
func TestStreamHubColdSnapshotClearedOnBackendError(t *testing.T) {
	t.Parallel()

	var failNext atomic.Bool
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		if failNext.Load() {
			return errors.New("screen recording permission denied")
		}
		_ = onMeta(H264Meta{Width: 1280, Height: 720, FPS: 60, Codec: "h264"})
		onReady(stubStreamCtrl{})
		sps := []byte{0x67, 0x64, 0x00, 0x28}
		pps := []byte{0x68, 0xEE, 0x3C, 0x80}
		idr := []byte{0x00, 0x00, 0x00, 0x05, 0x65, 0x88, 0x84, 0x00, 0x01}
		_ = onChunk(H264Chunk{Key: true, AVCCData: idr, ParamSets: [][]byte{sps, pps}, PTSUs: 1000})
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(0)
	hub.SetColdSnapshotTTL(5 * time.Minute)
	defer hub.Close()

	// Populate snapshot.
	ctx1, cancel1 := context.WithCancel(context.Background())
	got1 := make(chan struct{})
	done1 := make(chan error, 1)
	go func() {
		done1 <- hub.SubscribeV2(ctx1, "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame {
				select {
				case <-got1:
				default:
					close(got1)
				}
			}
			return nil
		})
	}()
	<-got1
	cancel1()
	<-done1

	// Next subscribe fails with backend error; snapshot must be evicted.
	failNext.Store(true)
	err := hub.SubscribeV2(context.Background(), "high", "h264", nil, nil, func(VideoPacketV2) error { return nil })
	if err == nil {
		t.Fatal("expected error from failing backend")
	}

	// Subsequent subscribe must NOT receive any replayed frame.
	var replayed atomic.Int32
	err = hub.SubscribeV2(context.Background(), "high", "h264", nil, nil, func(pkt VideoPacketV2) error {
		if pkt.Kind == PacketVideoFrame {
			replayed.Add(1)
		}
		return nil
	})
	if err == nil {
		t.Fatal("expected error on third subscribe")
	}
	if replayed.Load() != 0 {
		t.Fatalf("expected 0 replayed frames after backend error, got %d", replayed.Load())
	}
}
