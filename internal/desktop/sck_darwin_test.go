//go:build darwin && cgo

package desktop

import (
	"context"
	"errors"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestSCKNullSafetyAndAvailability(t *testing.T) {
	if !nativeCaptureAvailable() {
		t.Fatal("expected nativeCaptureAvailable() == true on darwin/cgo")
	}
	// Verify CGo bridge handles NULL pointers cleanly without crashing.
	cgoSCKSetBitrate(nil, 4000)
	cgoSCKForceKeyframe(nil)
	cgoSCKStop(nil)
	goSCKOnConfig(0, nil, 0, nil, 0)
	goSCKOnFrame(0, nil, 0, 0, 0, 0)
	goSCKOnError(0, nil, 0)
}

func TestSCKSessionConcurrentControlAndStopSerialization(t *testing.T) {
	origStart := sckStartFn
	origBitrate := sckSetBitrateFn
	origKey := sckForceKeyframeFn
	origStop := sckStopFn
	defer func() {
		sckStartFn = origStart
		sckSetBitrateFn = origBitrate
		sckForceKeyframeFn = origKey
		sckStopFn = origStop
	}()

	type fakeNativeCtx struct {
		// Plain non-atomic field mutated on stop and read on bitrate/keyframe so
		// `go test -race` immediately flags any lock ordering bug / UAF race.
		freed     bool
		bitrate   int
		keyframes int
	}

	var stopCalls atomic.Int32
	var ctxObj *fakeNativeCtx

	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		ctxObj = &fakeNativeCtx{}
		return unsafe.Pointer(ctxObj), nil
	}
	sckSetBitrateFn = func(ptr unsafe.Pointer, kbps int) {
		fc := (*fakeNativeCtx)(ptr)
		if fc.freed {
			t.Errorf("SetBitrate invoked after native ctx freed (UAF)")
			return
		}
		fc.bitrate = kbps
	}
	sckForceKeyframeFn = func(ptr unsafe.Pointer) {
		fc := (*fakeNativeCtx)(ptr)
		if fc.freed {
			t.Errorf("ForceKeyframe invoked after native ctx freed (UAF)")
			return
		}
		fc.keyframes++
	}
	sckStopFn = func(ptr unsafe.Pointer) {
		stopCalls.Add(1)
		fc := (*fakeNativeCtx)(ptr)
		fc.freed = true
	}

	ctx, cancel := context.WithCancel(context.Background())
	readyCh := make(chan StreamControl, 1)
	doneCh := make(chan error, 1)

	go func() {
		doneCh <- startNativeVideoStream(ctx, 1280, 720, 30, 6000, "h264", func(ctrl StreamControl) {
			readyCh <- ctrl
		}, func(H264Chunk) error {
			return nil
		})
	}()

	var ctrl StreamControl
	select {
	case ctrl = <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onReady")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if j%2 == 0 {
					ctrl.SetBitrate(4000 + id*100 + j)
				} else {
					ctrl.ForceKeyframe()
				}
			}
		}(i)
	}

	time.Sleep(2 * time.Millisecond)
	cancel()
	wg.Wait()

	select {
	case err := <-doneCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startNativeVideoStream did not exit after cancel")
	}

	// Calls after stop must be safe no-ops and never touch freed native state.
	ctrl.SetBitrate(8000)
	ctrl.ForceKeyframe()

	if got := stopCalls.Load(); got != 1 {
		t.Fatalf("expected stopFn called exactly once, got %d", got)
	}
}

func TestSCKSessionReentrantForceKeyframeNoDeadlock(t *testing.T) {
	origStart := sckStartFn
	origBitrate := sckSetBitrateFn
	origKey := sckForceKeyframeFn
	origStop := sckStopFn
	defer func() {
		sckStartFn = origStart
		sckSetBitrateFn = origBitrate
		sckForceKeyframeFn = origKey
		sckStopFn = origStop
	}()

	var (
		capturedHandle cgo.Handle
		frameEntered   = make(chan struct{})
		releaseFrame   = make(chan struct{})
		stopDone       = make(chan struct{})
		callbackDone   = make(chan struct{})
		dummy          int
	)

	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	sckSetBitrateFn = func(unsafe.Pointer, int) {}
	sckForceKeyframeFn = func(unsafe.Pointer) {}
	sckStopFn = func(unsafe.Pointer) {
		// Simulate bh_sck_stop draining sampleQueue/VTCompressionSession until the
		// in-flight callback goroutine finishes.
		<-callbackDone
		close(stopDone)
	}

	ctx, cancel := context.WithCancel(context.Background())
	readyCh := make(chan StreamControl, 1)
	streamDone := make(chan error, 1)

	var ctrlRef atomic.Value
	go func() {
		streamDone <- startNativeVideoStream(ctx, 1280, 720, 30, 6000, "hevc",
			func(ctrl StreamControl) {
				ctrlRef.Store(ctrl)
				readyCh <- ctrl
			},
			func(chunk H264Chunk) error {
				close(frameEntered)
				<-releaseFrame
				// Re-entrantly invoke control methods while teardown is waiting.
				if c, ok := ctrlRef.Load().(StreamControl); ok && c != nil {
					c.ForceKeyframe()
					c.SetBitrate(5000)
				}
				return nil
			},
		)
	}()

	select {
	case <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onReady")
	}

	// Simulate VT output callback running on a separate OS/dispatch thread.
	go func() {
		defer close(callbackDone)
		sess := capturedHandle.Value().(*sckSession)
		sess.deliverFrame([]byte{0x00, 0x00, 0x00, 0x01, 0x65}, true)
	}()

	<-frameEntered
	// Cancel stream while onChunk is active, then let onChunk call ForceKeyframe + SetBitrate.
	cancel()
	time.Sleep(15 * time.Millisecond)
	close(releaseFrame)

	select {
	case err := <-streamDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock detected during re-entrant callback teardown")
	}

	select {
	case <-stopDone:
	default:
		t.Fatal("expected stopFn to complete before startNativeVideoStream returned")
	}
}

func TestSCKSessionFrameErrorAndStartFailure(t *testing.T) {
	origStart := sckStartFn
	origStop := sckStopFn
	defer func() {
		sckStartFn = origStart
		sckStopFn = origStop
	}()

	// 1. Start failure must propagate error and not call stopFn.
	var stopCount atomic.Int32
	sckStartFn = func(cgo.Handle, int, int, int, int, int) (unsafe.Pointer, error) {
		return nil, errors.New("no capturable display found")
	}
	sckStopFn = func(unsafe.Pointer) {
		stopCount.Add(1)
	}
	if err := startNativeVideoStream(context.Background(), 640, 480, 30, 2000, "h264", nil, nil); err == nil {
		t.Fatal("expected start error")
	}
	if stopCount.Load() != 0 {
		t.Fatalf("expected 0 stop calls on start failure, got %d", stopCount.Load())
	}

	// 2. onChunk error stops stream cleanly and ignores subsequent deliverFrame calls.
	var (
		capturedHandle cgo.Handle
		dummy          int
		chunksSeen     atomic.Int32
		wantErr        = errors.New("downstream closed")
	)
	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	readyCh := make(chan struct{}, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- startNativeVideoStream(context.Background(), 640, 480, 30, 2000, "h264",
			func(StreamControl) { readyCh <- struct{}{} },
			func(chunk H264Chunk) error {
				chunksSeen.Add(1)
				return wantErr
			},
		)
	}()
	<-readyCh
	sess := capturedHandle.Value().(*sckSession)
	sess.deliverFrame([]byte{1, 2, 3}, true)

	select {
	case err := <-errCh:
		if !errors.Is(err, wantErr) {
			t.Fatalf("got err=%v, want %v", err, wantErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream exit on onChunk error")
	}
	// Late deliverFrame after stop must be ignored.
	sess.deliverFrame([]byte{4, 5, 6}, false)
	if chunksSeen.Load() != 1 || stopCount.Load() != 1 {
		t.Fatalf("unexpected counts: chunks=%d stops=%d", chunksSeen.Load(), stopCount.Load())
	}
}

func TestSCKSessionErrorEvictionAndConfigAVCCDelivery(t *testing.T) {
	origStart := sckStartFn
	origStop := sckStopFn
	defer func() {
		sckStartFn = origStart
		sckStopFn = origStop
	}()

	var (
		capturedHandle cgo.Handle
		dummy          int
		gotChunks      []H264Chunk
		mu             sync.Mutex
	)
	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	sckStopFn = func(unsafe.Pointer) {}

	readyCh := make(chan struct{}, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- startNativeVideoStream(
			context.Background(),
			1920, 1080, 30, 3000, "h264",
			func(StreamControl) { readyCh <- struct{}{} },
			func(c H264Chunk) error {
				mu.Lock()
				gotChunks = append(gotChunks, c)
				mu.Unlock()
				return nil
			},
		)
	}()

	select {
	case <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onReady")
	}

	sess := capturedHandle.Value().(*sckSession)
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	avcC, _, err := BuildAVCCConfig(sps, pps)
	if err != nil {
		t.Fatalf("BuildAVCCConfig: %v", err)
	}
	// Pack parameter sets blob: [count=2][u16 len][sps][u16 len][pps]
	psBlob := []byte{0x02, 0x00, byte(len(sps))}
	psBlob = append(psBlob, sps...)
	psBlob = append(psBlob, 0x00, byte(len(pps)))
	psBlob = append(psBlob, pps...)
	parsedPS := parseSCKParamSetsBlob(psBlob)
	if len(parsedPS) != 2 {
		t.Fatalf("parseSCKParamSetsBlob returned %d sets, want 2", len(parsedPS))
	}
	sess.setConfig(avcC, parsedPS)

	// Deliver raw 4-byte length-prefixed IDR NALU with idleHeartbeat=true.
	idrNAL := []byte{0x65, 0x88, 0x84, 0x21}
	avccFrame := []byte{0x00, 0x00, 0x00, byte(len(idrNAL))}
	avccFrame = append(avccFrame, idrNAL...)
	sess.deliverAVCCFrame(avccFrame, true, 1234567, true)

	// Inject SCStream interruption error via deliverError (mirrors goSCKOnError from didStopWithError:).
	t0 := time.Now()
	sess.deliverError("display stream stopped", -3808)

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrCaptureInterrupted) {
			t.Fatalf("expected ErrCaptureInterrupted, got %v", err)
		}
		if elapsed := time.Since(t0); elapsed > 200*time.Millisecond {
			t.Fatalf("SCStream error eviction took too long: %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SCStream error propagation")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotChunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(gotChunks))
	}
	c := gotChunks[0]
	if !c.Key || !c.IdleHeartbeat || c.PTSUs != 1234567 {
		t.Fatalf("unexpected chunk metadata: key=%v idle=%v pts=%d", c.Key, c.IdleHeartbeat, c.PTSUs)
	}
	if len(c.AVCCData) != len(avccFrame) || len(c.ParamSets) != 2 || len(c.CodecDesc) != len(avcC) {
		t.Fatalf("unexpected AVCC/config fields: avcc=%d ps=%d desc=%d", len(c.AVCCData), len(c.ParamSets), len(c.CodecDesc))
	}
	if len(c.Data) == 0 {
		t.Fatal("expected Annex-B Data populated alongside AVCCData")
	}

	// Verify SCStreamErrorUserDeclined (-3801) maps to ErrScreenRecordingDenied.
	if err := classifySCKError("user declined", -3801); !errors.Is(err, ErrScreenRecordingDenied) {
		t.Fatalf("expected ErrScreenRecordingDenied for -3801, got %v", err)
	}
}

func TestStartVideoStreamDoesNotEmitMetaBeforeCaptureInit(t *testing.T) {
	origStart := sckStartFn
	origSR := screenRecordingGrantedFn
	defer func() {
		sckStartFn = origStart
		screenRecordingGrantedFn = origSR
	}()
	screenRecordingGrantedFn = func() (bool, bool) { return true, true }
	sckStartFn = func(cgo.Handle, int, int, int, int, int) (unsafe.Pointer, error) {
		return nil, errors.New("The user declined TCCs for display capture")
	}

	eng := NewEngine()
	eng.host = nil
	var metaCalls atomic.Int32
	err := eng.StartVideoStream(
		context.Background(),
		"medium",
		"h264",
		func(H264Meta) error {
			metaCalls.Add(1)
			return nil
		},
		nil,
		nil,
	)
	if !errors.Is(err, ErrScreenRecordingDenied) {
		t.Fatalf("expected ErrScreenRecordingDenied, got %v", err)
	}
	if got := metaCalls.Load(); got != 0 {
		t.Fatalf("onMeta must not be called when bh_sck_start fails; got %d calls", got)
	}
}
