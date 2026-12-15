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
	tbFailNowIf(t, !nativeCaptureAvailable(), "expected nativeCaptureAvailable() == true on darwin/cgo")
	cgoSCKSetBitrate(nil, 4000)
	cgoSCKForceKeyframe(nil)
	cgoSCKStop(nil)
	goSCKOnConfig(0, nil, 0, nil, 0)
	goSCKOnFrame(0, nil, 0, 0, 0, 0)
	goSCKOnError(0, nil, 0)
}
func TestSCKSessionConcurrentControlAndStopSerialization(t *testing.T) {
	origStart, origBitrate, origKey, origStop := sckStartFn, sckSetBitrateFn, sckForceKeyframeFn, sckStopFn
	defer func() {
		sckStartFn, sckSetBitrateFn, sckForceKeyframeFn, sckStopFn = origStart, origBitrate, origKey, origStop
	}()
	type fakeNativeCtx struct {
		freed              bool
		bitrate, keyframes int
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
	readyCh, doneCh := make(chan StreamControl, 1), make(chan error, 1)
	go func() {
		doneCh <- startNativeVideoStream(ctx, 1280, 720, 30, 6000, "h264", func(ctrl StreamControl) { readyCh <- ctrl }, func(H264Chunk) error { return nil })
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
		tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("startNativeVideoStream did not exit after cancel")
	}
	ctrl.SetBitrate(8000)
	ctrl.ForceKeyframe()
	tbGotEq(t, stopCalls.Load(), 1, "expected stopFn called exactly once, got %d")
}
func TestSCKSessionReentrantForceKeyframeNoDeadlock(t *testing.T) {
	origStart, origBitrate, origKey, origStop := sckStartFn, sckSetBitrateFn, sckForceKeyframeFn, sckStopFn
	defer func() {
		sckStartFn, sckSetBitrateFn, sckForceKeyframeFn, sckStopFn = origStart, origBitrate, origKey, origStop
	}()
	var capturedHandle cgo.Handle
	var frameEntered, releaseFrame, stopDone, callbackDone = make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var dummy int
	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	sckSetBitrateFn = func(unsafe.Pointer, int) {}
	sckForceKeyframeFn = func(unsafe.Pointer) {}
	sckStopFn = func(unsafe.Pointer) {
		<-callbackDone
		close(stopDone)
	}
	ctx, cancel := context.WithCancel(context.Background())
	readyCh, streamDone := make(chan StreamControl, 1), make(chan error, 1)
	var ctrlRef atomic.Value
	go func() {
		streamDone <- startNativeVideoStream(ctx, 1280, 720, 30, 6000, "hevc", func(ctrl StreamControl) {
			ctrlRef.Store(ctrl)
			readyCh <- ctrl
		},
			func(chunk H264Chunk) error {
				close(frameEntered)
				<-releaseFrame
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
	go func() {
		defer close(callbackDone)
		sess := capturedHandle.Value().(*sckSession)
		sess.deliverFrame([]byte{0x00, 0x00, 0x00, 0x01, 0x65}, true)
	}()
	<-frameEntered
	cancel()
	time.Sleep(15 * time.Millisecond)
	close(releaseFrame)
	select {
	case err := <-streamDone:
		tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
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
	origStart, origStop := sckStartFn, sckStopFn
	defer func() { sckStartFn, sckStopFn = origStart, origStop }()
	var stopCount atomic.Int32
	sckStartFn = func(cgo.Handle, int, int, int, int, int) (unsafe.Pointer, error) {
		return nil, errors.New("no capturable display found")
	}
	sckStopFn = func(unsafe.Pointer) { stopCount.Add(1) }
	tbFailNowIf(t, startNativeVideoStream(context.Background(), 640, 480, 30, 2000, "h264", nil, nil) == nil, "expected start error")
	tbLazyF(t, stopCount.Load() != 0, "expected 0 stop calls on start failure, got %d", func() []any { return []any{stopCount.Load()} })
	var capturedHandle cgo.Handle
	var dummy int
	var chunksSeen atomic.Int32
	var wantErr = errors.New("downstream closed")
	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	readyCh, errCh := make(chan struct{}, 1), make(chan error, 1)
	go func() {
		errCh <- startNativeVideoStream(context.Background(), 640, 480, 30, 2000, "h264", func(StreamControl) { readyCh <- struct{}{} }, func(chunk H264Chunk) error {
			chunksSeen.Add(1)
			return wantErr
		})
	}()
	<-readyCh
	sess := capturedHandle.Value().(*sckSession)
	sess.deliverFrame([]byte{1, 2, 3}, true)
	select {
	case err := <-errCh:
		tbFailIf(t, !errors.Is(err, wantErr), "got err=%v, want %v", err, wantErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stream exit on onChunk error")
	}
	sess.deliverFrame([]byte{4, 5, 6}, false)
	tbLazyF(t, chunksSeen.Load() != 1 || stopCount.Load() != 1, "unexpected counts: chunks=%d stops=%d", func() []any { return []any{chunksSeen.Load(), stopCount.Load()} })
}
func TestSCKSessionErrorEvictionAndConfigAVCCDelivery(t *testing.T) {
	origStart, origStop := sckStartFn, sckStopFn
	defer func() { sckStartFn, sckStopFn = origStart, origStop }()
	var capturedHandle cgo.Handle
	var dummy int
	var gotChunks []H264Chunk
	var mu sync.Mutex
	sckStartFn = func(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
		capturedHandle = handle
		return unsafe.Pointer(&dummy), nil
	}
	sckStopFn = func(unsafe.Pointer) {}
	readyCh, errCh := make(chan struct{}, 1), make(chan error, 1)
	go func() {
		errCh <- startNativeVideoStream(context.Background(), 1920, 1080, 30, 3000, "h264", func(StreamControl) { readyCh <- struct{}{} }, func(c H264Chunk) error {
			mu.Lock()
			gotChunks = append(gotChunks, c)
			mu.Unlock()
			return nil
		})
	}()
	select {
	case <-readyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onReady")
	}
	sess, sps, pps := capturedHandle.Value().(*sckSession), []byte{0x67, 0x64, 0x00, 0x28, 0xAC}, []byte{0x68, 0xCE, 0x38, 0x80}
	avcC, _, err := BuildAVCCConfig(sps, pps)
	tbFailIf(t, err != nil, "BuildAVCCConfig: %v", err)
	psBlob := []byte{0x02, 0x00, byte(len(sps))}
	psBlob = append(psBlob, sps...)
	psBlob = append(psBlob, 0x00, byte(len(pps)))
	psBlob = append(psBlob, pps...)
	parsedPS := parseSCKParamSetsBlob(psBlob)
	tbFailIf(t, len(parsedPS) != 2, "parseSCKParamSetsBlob returned %d sets, want 2", len(parsedPS))
	sess.setConfig(avcC, parsedPS)
	idrNAL := []byte{0x65, 0x88, 0x84, 0x21}
	avccFrame := []byte{0x00, 0x00, 0x00, byte(len(idrNAL))}
	avccFrame = append(avccFrame, idrNAL...)
	sess.deliverAVCCFrame(avccFrame, true, 1234567, true)
	t0 := time.Now()
	sess.deliverError("display stream stopped", -3808)
	select {
	case err := <-errCh:
		tbFailIf(t, !errors.Is(err, ErrCaptureInterrupted), "expected ErrCaptureInterrupted, got %v", err)
		tbDurLe(t, time.Since(t0), 200*time.Millisecond, "SCStream error eviction took too long: %v")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SCStream error propagation")
	}
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(gotChunks) != 1, "expected 1 chunk, got %d", len(gotChunks))
	c := gotChunks[0]
	tbFailIf(t, !c.Key || !c.IdleHeartbeat || c.PTSUs != 1234567, "unexpected chunk metadata: key=%v idle=%v pts=%d", c.Key, c.IdleHeartbeat, c.PTSUs)
	tbLazyF(t, len(c.AVCCData) != len(avccFrame) || len(c.ParamSets) != 2 || len(c.CodecDesc) != len(avcC), "unexpected AVCC/config fields: avcc=%d ps=%d desc=%d", func() []any { return []any{len(c.AVCCData), len(c.ParamSets), len(c.CodecDesc)} })
	tbFailNowIf(t, len(c.Data) == 0, "expected Annex-B Data populated alongside AVCCData")
	if err := classifySCKError("user declined", -3801); !errors.Is(err, ErrScreenRecordingDenied) {
		t.Fatalf("expected ErrScreenRecordingDenied for -3801, got %v", err)
	}
}
func TestStartVideoStreamDoesNotEmitMetaBeforeCaptureInit(t *testing.T) {
	origStart, origSR := sckStartFn, screenRecordingGrantedFn
	defer func() { sckStartFn, screenRecordingGrantedFn = origStart, origSR }()
	screenRecordingGrantedFn = func() (bool, bool) { return true, true }
	sckStartFn = func(cgo.Handle, int, int, int, int, int) (unsafe.Pointer, error) {
		return nil, errors.New("The user declined TCCs for display capture")
	}
	eng := NewEngine()
	eng.host = nil
	var metaCalls atomic.Int32
	err := eng.StartVideoStream(context.Background(), "medium", "h264", func(H264Meta) error {
		metaCalls.Add(1)
		return nil
	},
		nil, nil,
	)
	tbFailIf(t, !errors.Is(err, ErrScreenRecordingDenied), "expected ErrScreenRecordingDenied, got %v", err)
	tbGotEq(t, metaCalls.Load(), 0, "onMeta must not be called when bh_sck_start fails; got %d calls")
}
