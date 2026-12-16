//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework ScreenCaptureKit -framework CoreMedia -framework AudioToolbox -framework CoreGraphics -framework Foundation
#include <stdlib.h>
#include "audio_darwin.h"
*/
import "C"
import (
	"context"
	"fmt"
	"runtime/cgo"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

type darwinAudioSession struct {
	mu      sync.Mutex
	cbMu    sync.RWMutex
	ptr     unsafe.Pointer
	closed  atomic.Bool
	onFrame func(ptsUs uint64, pcm16le []byte)
	errCh   chan error
}

//export goAudioOnPCM
func goAudioOnPCM(handle C.uintptr_t, data unsafe.Pointer, length C.int, ptsUs C.int64_t) {
	if handle == 0 || data == nil || length <= 0 {
		return
	}
	h := cgo.Handle(handle)
	sess, ok := h.Value().(*darwinAudioSession)
	if !ok || sess == nil || sess.closed.Load() {
		return
	}
	buf := C.GoBytes(data, length)
	var pts uint64
	if ptsUs > 0 {
		pts = uint64(ptsUs)
	}
	sess.cbMu.RLock()
	defer sess.cbMu.RUnlock()
	if !sess.closed.Load() && sess.onFrame != nil {
		sess.onFrame(pts, buf)
	}
}

//export goAudioOnError
func goAudioOnError(handle C.uintptr_t, msg *C.char, errCode C.int) {
	if handle == 0 {
		return
	}
	h := cgo.Handle(handle)
	sess, ok := h.Value().(*darwinAudioSession)
	if !ok || sess == nil || sess.closed.Load() {
		return
	}
	text := "system audio capture stopped"
	if msg != nil {
		if s := strings.TrimSpace(C.GoString(msg)); s != "" {
			text = s
		}
	}
	err := fmt.Errorf("%w: %s (code %d)", ErrAudioUnavailable, text, int(errCode))
	select {
	case sess.errCh <- err:
	default:
	}
}

func (s *darwinAudioSession) stop() {
	s.closed.Store(true)
	s.cbMu.Lock()
	s.cbMu.Unlock()
	s.mu.Lock()
	p := s.ptr
	s.ptr = nil
	s.mu.Unlock()
	if p != nil {
		C.bh_audio_stop(p)
	}
}

func startNativeAudioCapture(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
	sess := &darwinAudioSession{
		onFrame: onFrame,
		errCh:   make(chan error, 1),
	}
	handle := cgo.NewHandle(sess)
	defer handle.Delete()

	var errPtr *C.char
	ptr := C.bh_audio_start(C.uintptr_t(handle), C.uint32_t(V2AudioSampleRate), C.int(V2AudioChannels), &errPtr)
	if ptr == nil {
		msg := "ScreenCaptureKit audio capture failed"
		if errPtr != nil {
			msg = C.GoString(errPtr)
			C.free(unsafe.Pointer(errPtr))
		}
		return fmt.Errorf("%w: %s", ErrAudioUnavailable, msg)
	}
	sess.mu.Lock()
	sess.ptr = ptr
	sess.mu.Unlock()
	defer sess.stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-sess.errCh:
		return err
	}
}
