//go:build darwin && cgo

// GENERATED FROM pebble-kit/desktop/sck_darwin.go
// DO NOT EDIT DIRECTLY — edit pebble-kit/desktop/sck_darwin.go and run pebble-kit/scripts/sync-desktop.sh.

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics -framework CoreImage -framework ImageIO -framework Foundation
#include <stdlib.h>
#include "sck_darwin.h"
*/
import "C"
import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime/cgo"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

type sckSession struct {
	mu           sync.Mutex
	cbMu         sync.RWMutex
	ptr          unsafe.Pointer
	closed       atomic.Bool
	skipAnnexB   bool
	onChunk      func(H264Chunk) error
	errCh        chan error
	cfgMu        sync.RWMutex
	paramSets    [][]byte
	codecDesc    []byte
	setBitrateFn func(unsafe.Pointer, int)
	forceKeyframeFn,
	wakeFn,
	stopFn func(unsafe.Pointer)
	lastWakeNs atomic.Int64
}

var (
	sckStartFn                = cgoSCKStart
	sckStartDisplayFn         func(handle cgo.Handle, displayID uint32, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error)
	sckSetBitrateFn           = cgoSCKSetBitrate
	sckForceKeyframeFn        = cgoSCKForceKeyframe
	sckWakeFn                 = cgoSCKWake
	sckStopFn                 = cgoSCKStop
	sckPrewarmFn              = cgoSCKPrewarm
	captureActiveNativeJPEGFn = cgoSCKCaptureActiveJPEG
)

func cgoSCKStart(handle cgo.Handle, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
	return cgoSCKStartDisplay(handle, 0, w, h, fps, bitrateKbps, isHEVC)
}
func cgoSCKStartDisplay(handle cgo.Handle, displayID uint32, w, h, fps, bitrateKbps, isHEVC int) (unsafe.Pointer, error) {
	var errPtr *C.char
	ptr := C.bh_sck_start(C.uintptr_t(handle), C.uint32_t(displayID), C.int(w), C.int(h), C.int(fps), C.int(bitrateKbps), C.int(isHEVC), &errPtr)
	if ptr == nil {
		msg := "ScreenCaptureKit start failed"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		if IsScreenRecordingDeniedError(errors.New(msg)) {
			return nil, fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
		}
		return nil, errors.New(msg)
	}
	return ptr, nil
}
func cgoSCKSetBitrate(ptr unsafe.Pointer, kbps int) {
	C.bh_sck_set_bitrate(ptr, C.int(kbps))
}
func cgoSCKForceKeyframe(ptr unsafe.Pointer) {
	C.bh_sck_force_keyframe(ptr)
}
func cgoSCKWake(ptr unsafe.Pointer) {
	C.bh_sck_wake(ptr)
}
func cgoSCKStop(ptr unsafe.Pointer) {
	C.bh_sck_stop(ptr)
}
func cgoSCKPrewarm() {
	C.bh_sck_prewarm()
}
func prewarmNativeCapture() {
	if fn := sckPrewarmFn; fn != nil {
		fn()
	}
}
func PrewarmNativeCapture() {
	prewarmNativeCapture()
}
func HasCachedNativeDisplays() bool {
	return C.bh_sck_has_cached_displays() != 0
}
func cgoSCKCaptureActiveJPEG(maxDim, quality int) ([]byte, int, int, bool) {
	var outLen, outW, outH C.int
	ptr := C.bh_sck_capture_active_jpeg(C.int(maxDim), C.int(quality), &outLen, &outW, &outH)
	if ptr == nil || outLen <= 0 {
		if ptr != nil {
			C.free(ptr)
		}
		return nil, 0, 0, false
	}
	defer C.free(ptr)
	return C.GoBytes(ptr, outLen), int(outW), int(outH), true
}

// CaptureActiveNativeJPEG encodes a JPEG directly in memory from the active
// ScreenCaptureKit session's latest CVPixelBuffer, avoiding /usr/sbin/screencapture
// subprocess forks that flash macOS's menu bar screen-recording indicator.
func CaptureActiveNativeJPEG(maxDim, quality int) ([]byte, int, int, bool) {
	if fn := captureActiveNativeJPEGFn; fn != nil {
		return fn(maxDim, quality)
	}
	return nil, 0, 0, false
}
func parseSCKParamSetsBlob(blob []byte) [][]byte {
	if len(blob) < 1 {
		return nil
	}
	count := int(blob[0])
	if count <= 0 {
		return nil
	}
	out := make([][]byte, 0, count)
	off := 1
	for i := 0; i < count && off+2 <= len(blob); i++ {
		n := int(binary.BigEndian.Uint16(blob[off : off+2]))
		off += 2
		if n <= 0 || off+n > len(blob) {
			break
		}
		cp := make([]byte, n)
		copy(cp, blob[off:off+n])
		out = append(out, cp)
		off += n
	}
	return out
}

//export goSCKOnConfig
func goSCKOnConfig(handle C.uintptr_t, descPtr unsafe.Pointer, descLen C.int, psBlobPtr unsafe.Pointer, psBlobLen C.int) {
	if handle == 0 || psBlobPtr == nil || psBlobLen <= 0 {
		return
	}
	h := cgo.Handle(handle)
	sess, ok := h.Value().(*sckSession)
	if !ok || sess == nil || sess.closed.Load() {
		return
	}
	var desc []byte
	if descPtr != nil && descLen > 0 {
		desc = C.GoBytes(descPtr, descLen)
	}
	psBlob := C.GoBytes(psBlobPtr, psBlobLen)
	paramSets := parseSCKParamSetsBlob(psBlob)
	if len(paramSets) == 0 {
		return
	}
	sess.setConfig(desc, paramSets)
}

//export goSCKOnFrame
func goSCKOnFrame(handle C.uintptr_t, data unsafe.Pointer, length C.int, isKey C.int, ptsUs C.int64_t, idleHeartbeat C.int) {
	if handle == 0 || data == nil || length <= 0 {
		return
	}
	h := cgo.Handle(handle)
	sess, ok := h.Value().(*sckSession)
	if !ok || sess == nil || sess.closed.Load() {
		return
	}
	avccBuf := C.GoBytes(data, length)
	var pts uint64
	if ptsUs > 0 {
		pts = uint64(ptsUs)
	}
	sess.deliverAVCCFrame(avccBuf, isKey != 0, pts, idleHeartbeat != 0)
}

//export goSCKOnError
func goSCKOnError(handle C.uintptr_t, msg *C.char, errCode C.int) {
	if handle == 0 {
		return
	}
	h := cgo.Handle(handle)
	sess, ok := h.Value().(*sckSession)
	if !ok || sess == nil || sess.closed.Load() {
		return
	}
	text := "ScreenCaptureKit stream interrupted"
	if msg != nil {
		if s := strings.TrimSpace(C.GoString(msg)); s != "" {
			text = s
		}
	}
	sess.deliverError(text, int(errCode))
}
func (s *sckSession) setConfig(desc []byte, paramSets [][]byte) {
	s.cfgMu.Lock()
	s.codecDesc = desc
	s.paramSets = paramSets
	s.cfgMu.Unlock()
}
func (s *sckSession) snapshotConfig() (desc []byte, paramSets [][]byte) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if len(s.codecDesc) > 0 {
		desc = s.codecDesc
	}
	if len(s.paramSets) > 0 {
		paramSets = make([][]byte, len(s.paramSets))
		copy(paramSets, s.paramSets)
	}
	return desc, paramSets
}
func (s *sckSession) deliverError(msg string, errCode int) {
	s.cbMu.RLock()
	defer s.cbMu.RUnlock()
	if s.closed.Load() {
		return
	}
	err := classifySCKError(msg, errCode)
	select {
	case s.errCh <- err:
	default:
	}
}
func classifySCKError(msg string, errCode int) error {
	if lower := strings.ToLower(strings.TrimSpace(msg)); errCode == -3801 ||
		strings.Contains(lower, "screen_recording_denied") ||
		strings.Contains(lower, "declined") ||
		strings.Contains(lower, "permission") ||
		strings.Contains(lower, "tcc") {
		return fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
	}
	if errCode != 0 {
		return fmt.Errorf("%w: %s (code %d)", ErrCaptureInterrupted, msg, errCode)
	}
	return fmt.Errorf("%w: %s", ErrCaptureInterrupted, msg)
}
func (s *sckSession) deliverFrame(buf []byte, isKey bool) {
	s.cbMu.RLock()
	defer s.cbMu.RUnlock()
	if s.closed.Load() || s.onChunk == nil {
		return
	}
	if err := s.onChunk(H264Chunk{Data: buf, Key: isKey}); err != nil {
		select {
		case s.errCh <- err:
		default:
		}
	}
}
func (s *sckSession) deliverAVCCFrame(avccBuf []byte, isKey bool, ptsUs uint64, idleHeartbeat bool) {
	s.cbMu.RLock()
	defer s.cbMu.RUnlock()
	if s.closed.Load() || s.onChunk == nil {
		return
	}
	var desc []byte
	var paramSets [][]byte
	if isKey {
		desc, paramSets = s.snapshotConfig()
	}
	var annexB []byte
	if !s.skipAnnexB {
		annexB = avccToAnnexB(avccBuf, paramSets)
	}
	chunk := H264Chunk{Data: annexB, Key: isKey, AVCCData: avccBuf, ParamSets: paramSets, CodecDesc: desc, PTSUs: ptsUs, IdleHeartbeat: idleHeartbeat}
	if err := s.onChunk(chunk); err != nil {
		select {
		case s.errCh <- err:
		default:
		}
	}
}
func (s *sckSession) SetBitrate(kbps int) {
	if kbps <= 0 || s.closed.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() || s.ptr == nil {
		return
	}
	fn := s.setBitrateFn
	if fn == nil {
		fn = cgoSCKSetBitrate
	}
	fn(s.ptr, kbps)
}
func (s *sckSession) ForceKeyframe() {
	if s.closed.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() || s.ptr == nil {
		return
	}
	fn := s.forceKeyframeFn
	if fn == nil {
		fn = cgoSCKForceKeyframe
	}
	fn(s.ptr)
}
func (s *sckSession) WakeCapture() {
	if s.closed.Load() {
		return
	}
	nowNs := time.Now().UnixNano()
	prevNs := s.lastWakeNs.Load()
	if prevNs > 0 && nowNs-prevNs < int64(16*time.Millisecond) {
		return
	}
	if !s.lastWakeNs.CompareAndSwap(prevNs, nowNs) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() || s.ptr == nil {
		return
	}
	fn := s.wakeFn
	if fn == nil {
		fn = cgoSCKWake
	}
	fn(s.ptr)
}
func (s *sckSession) stop() {
	s.closed.Store(true)
	s.cbMu.Lock()
	s.cbMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ptr
	if s.ptr = nil; p != nil {
		fn := s.stopFn
		if fn == nil {
			fn = cgoSCKStop
		}
		fn(p)
	}
}
func nativeCaptureAvailable() bool {
	return true
}
func startNativeVideoStream(
	ctx context.Context,
	w, h, fps, bitrateKbps int,
	codec string,
	onReady func(StreamControl),
	onChunk func(H264Chunk) error,
) error {
	sess := &sckSession{onChunk: onChunk, errCh: make(chan error, 1), skipAnnexB: lazyAnnexBFromContext(ctx), setBitrateFn: sckSetBitrateFn, forceKeyframeFn: sckForceKeyframeFn, wakeFn: sckWakeFn, stopFn: sckStopFn}
	handle := cgo.NewHandle(sess)
	defer handle.Delete()
	isHEVC := 0
	if codec == "hevc" {
		isHEVC = 1
	}
	var (
		ptr unsafe.Pointer
		err error
	)
	if did := nativeDisplayIDFromContext(ctx); did != 0 {
		if sckStartDisplayFn != nil {
			ptr, err = sckStartDisplayFn(handle, did, w, h, fps, bitrateKbps, isHEVC)
		} else {
			ptr, err = cgoSCKStartDisplay(handle, did, w, h, fps, bitrateKbps, isHEVC)
		}
	} else {
		ptr, err = sckStartFn(handle, w, h, fps, bitrateKbps, isHEVC)
	}
	if err != nil {
		return err
	}
	sess.mu.Lock()
	sess.ptr = ptr
	sess.mu.Unlock()
	defer sess.stop()
	if onReady != nil {
		onReady(sess)
	}
	var retErr error
	select {
	case <-ctx.Done():
		retErr = ctx.Err()
	case err := <-sess.errCh:
		retErr = err
	}
	sess.stop()
	return retErr
}
