package desktop

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAudioFrameV2EncodeDecode(t *testing.T) {
	t.Parallel()
	pcm := []byte{0x01, 0x02, 0x03, 0x04, 0xfe, 0xff}
	wire := EncodeV2AudioFrame(1, 24000, 123456789, pcm)
	if len(wire) != V2AudioHeaderLen+len(pcm) {
		t.Fatalf("unexpected wire len: %d", len(wire))
	}
	if wire[0] != 0x02 || wire[1] != 0x01 || wire[2] != 1 || wire[3] != 0x00 {
		t.Fatalf("unexpected header prefix: %x", wire[:4])
	}
	frame, err := DecodeV2AudioFrame(wire)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if frame.Version != 0x02 || frame.Codec != 0x01 || frame.Channels != 1 || frame.SampleRate != 24000 || frame.PTSUs != 123456789 {
		t.Fatalf("unexpected decoded header: %+v", frame)
	}
	if !bytes.Equal(frame.PCM16LE, pcm) {
		t.Fatalf("pcm mismatch: got %x want %x", frame.PCM16LE, pcm)
	}
	if _, err := DecodeV2AudioFrame(wire[:8]); err == nil {
		t.Fatalf("expected truncated frame error")
	}
	badVer := append([]byte(nil), wire...)
	badVer[0] = 0x99
	if _, err := DecodeV2AudioFrame(badVer); err == nil {
		t.Fatalf("expected version error")
	}
	badCodec := append([]byte(nil), wire...)
	badCodec[1] = 0x99
	if _, err := DecodeV2AudioFrame(badCodec); err == nil {
		t.Fatalf("expected codec error")
	}
}

func TestAudioHubStartStopAndFanout(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 2)
	stopped := make(chan struct{}, 2)
	hub := NewAudioHub(func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		started <- struct{}{}
		defer func() { stopped <- struct{}{} }()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		var pts uint64 = 1000
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				onFrame(pts, []byte{0x10, 0x20, 0x30, 0x40})
				pts += 20000
			}
		}
	})
	defer hub.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	gotFrame := make(chan AudioFrameV2, 4)
	subCtx, subCancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		errCh <- hub.Subscribe(subCtx, func(raw []byte) error {
			f, err := DecodeV2AudioFrame(raw)
			if err != nil {
				return err
			}
			select {
			case gotFrame <- f:
			default:
			}
			return nil
		})
	}()

	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for audio capture start")
	}
	select {
	case f := <-gotFrame:
		if f.SampleRate != 24000 || f.Channels != 1 || len(f.PCM16LE) != 4 {
			t.Fatalf("unexpected audio frame: %+v", f)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for audio frame")
	}
	subCancel()
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("timed out waiting for audio capture stop after last subscriber left")
	}
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestAudioHubUnavailableErrorPropagation(t *testing.T) {
	t.Parallel()
	hub := NewAudioHub(func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		return ErrAudioUnavailable
	})
	defer hub.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := hub.Subscribe(ctx, func(raw []byte) error { return nil })
	if !errors.Is(err, ErrAudioUnavailable) {
		t.Fatalf("expected ErrAudioUnavailable, got %v", err)
	}
}

func TestResolveActiveDisplayAndSwitchDisplay(t *testing.T) {
	t.Parallel()
	displays := []DisplayInfo{
		{ID: "disp-1", Index: 0, Name: "Built-in", Width: 2880, Height: 1800, LogicalWidth: 1440, LogicalHeight: 900, LogicalX: 0, LogicalY: 0, Primary: true},
		{ID: "disp-2", Index: 1, Name: "External 4K", Width: 3840, Height: 2160, LogicalWidth: 1920, LogicalHeight: 1080, LogicalX: 1440, LogicalY: 0, Primary: false},
	}
	activeID, active, resolved := resolveActiveDisplay(displays, "disp-2")
	if activeID != "disp-2" || active == nil || active.ID != "disp-2" || !resolved[1].Active || resolved[0].Active {
		t.Fatalf("expected disp-2 active, got id=%q active=%+v list=%+v", activeID, active, resolved)
	}
	// By index string
	activeIdxID, activeIdx, resolvedIdx := resolveActiveDisplay(displays, "1")
	if activeIdxID != "disp-2" || activeIdx == nil || activeIdx.ID != "disp-2" || !resolvedIdx[1].Active {
		t.Fatalf("expected index 1 -> disp-2, got id=%q active=%+v", activeIdxID, activeIdx)
	}

	eng := NewEngine()
	eng.host = nil
	eng.listDisplaysFn = func(context.Context) []DisplayInfo {
		cp := make([]DisplayInfo, len(displays))
		copy(cp, displays)
		return cp
	}
	defer eng.Close()

	m1 := eng.DisplayMetrics(context.Background())
	if m1.ActiveDisplayID != "disp-1" || len(m1.Displays) != 2 || m1.LogicalWidth != 1440 {
		t.Fatalf("unexpected initial display metrics: %+v", m1)
	}
	m2, err := eng.SwitchDisplay(context.Background(), "disp-2")
	if err != nil {
		t.Fatalf("SwitchDisplay failed: %v", err)
	}
	if m2.ActiveDisplayID != "disp-2" || m2.LogicalWidth != 1920 || m2.LogicalX != 1440 || !m2.Displays[1].Active {
		t.Fatalf("unexpected switched display metrics: %+v", m2)
	}
	if _, err := eng.SwitchDisplay(context.Background(), "does-not-exist"); err == nil {
		t.Fatalf("expected error for unknown display id")
	}
}

func TestStreamHubRestartAllTriggersCleanReSubscribe(t *testing.T) {
	t.Parallel()
	var starts atomic.Int32
	startedCh := make(chan int32, 4)
	hub := NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
		n := starts.Add(1)
		startedCh <- n
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	subDone := make(chan error, 1)
	go func() {
		subDone <- hub.Subscribe(ctx, "balanced", "h264", func(H264Meta) error { return nil }, nil, func(H264Chunk) error { return nil })
	}()

	select {
	case <-startedCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for stream start")
	}
	hub.RestartAll()
	select {
	case err := <-subDone:
		if err != nil {
			t.Fatalf("expected nil error on RestartAll for clean epoch switch, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for subscriber exit after RestartAll")
	}
}

func TestEngineResizeDisplayAndCurtainAutoRestore(t *testing.T) {
	var mu sync.Mutex
	var curtainCalls []bool
	var lockCalled atomic.Int32

	eng := NewEngine()
	eng.host = nil
	eng.displayMetricsFn = func(context.Context) DisplayMetrics {
		return DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080}
	}
	eng.curtainSetFn = func(displayID uint32, enabled bool, savedBrightness *float32) error {
		mu.Lock()
		curtainCalls = append(curtainCalls, enabled)
		mu.Unlock()
		return nil
	}
	eng.lockScreenFn = func(ctx context.Context) error {
		lockCalled.Add(1)
		return nil
	}

	// ResizeDisplay on physical display updates stream profile bounds without error.
	m, resized, err := eng.ResizeDisplay(context.Background(), 1280, 720, 2.0)
	if err != nil {
		t.Fatalf("ResizeDisplay failed: %v", err)
	}
	if resized {
		t.Fatalf("expected physical ResizeDisplay resized=false")
	}
	if m.LogicalWidth != 1920 {
		t.Fatalf("unexpected metrics: %+v", m)
	}
	bw, bh, bs := eng.StreamProfileBounds()
	if bw != 1280 || bh != 720 || bs != 2.0 {
		t.Fatalf("unexpected stream profile bounds: %dx%d scale=%v", bw, bh, bs)
	}
	if _, _, err := eng.ResizeDisplay(context.Background(), 0, 720, 0); err != nil {
		t.Fatalf("ResizeDisplay clamp failed: %v", err)
	}
	cw, ch, cs := eng.StreamProfileBounds()
	if cw != 640 || ch != 720 || cs != 1.0 {
		t.Fatalf("expected clamped bounds 640x720 scale=1.0, got %dx%d scale=%v", cw, ch, cs)
	}

	// Curtain enable + auto-restore on Close.
	if eng.CurtainActive() {
		t.Fatalf("expected curtain initially inactive")
	}
	if err := eng.SetCurtain(context.Background(), true); err != nil {
		t.Fatalf("SetCurtain(true) failed: %v", err)
	}
	if !eng.CurtainActive() {
		t.Fatalf("expected curtain active")
	}
	if err := eng.LockScreen(context.Background()); err != nil || lockCalled.Load() != 1 {
		t.Fatalf("LockScreen failed: err=%v calls=%d", err, lockCalled.Load())
	}
	if err := eng.WakeDisplay(context.Background()); err != nil {
		t.Fatalf("WakeDisplay failed: err=%v", err)
	}

	eng.Close()
	if eng.CurtainActive() {
		t.Fatalf("expected curtain auto-restored on Close()")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(curtainCalls) != 2 || !curtainCalls[0] || curtainCalls[1] {
		t.Fatalf("expected curtain calls [true, false], got %+v", curtainCalls)
	}
}
