//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework ScreenCaptureKit -framework CoreGraphics -framework ImageIO -framework Foundation
#include <stdlib.h>
#include "frame_native_darwin.h"
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

var nativeOneShotCaptureJPEGFn = cgoNativeCaptureJPEG

func cgoNativeCaptureJPEG(displayID, windowID uint32, maxDim, quality, timeoutMs int) ([]byte, int, int, error) {
	var outLen, outW, outH, outErrCode C.int
	var outErrMsg *C.char
	ptr := C.bh_native_capture_jpeg(
		C.uint32_t(displayID),
		C.uint32_t(windowID),
		C.int(maxDim),
		C.int(quality),
		C.int(timeoutMs),
		&outLen,
		&outW,
		&outH,
		&outErrCode,
		&outErrMsg,
	)
	if outErrMsg != nil {
		defer C.free(unsafe.Pointer(outErrMsg))
	}
	if ptr == nil || outLen <= 0 {
		if ptr != nil {
			C.free(ptr)
		}
		msg := ""
		if outErrMsg != nil {
			msg = strings.TrimSpace(C.GoString(outErrMsg))
		}
		code := int(outErrCode)
		if code == -3801 || (msg != "" && IsScreenRecordingDeniedError(errors.New(msg))) {
			return nil, 0, 0, fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
		}
		if msg == "" {
			return nil, 0, 0, errors.New("native screenshot unavailable")
		}
		return nil, 0, 0, errors.New(msg)
	}
	defer C.free(ptr)
	return C.GoBytes(ptr, outLen), int(outW), int(outH), nil
}

// captureNativeMacFrame captures a single frame in-memory via ScreenCaptureKit
// (active CVPixelBuffer fast path first, then zero-fork SCScreenshotManager +
// ImageIO JPEG) without spawning /usr/sbin/screencapture or /usr/bin/sips.
func captureNativeMacFrame(ctx context.Context, extraEnv []string, activeDisplayID uint32, windowID string, maxDim, quality int) (*FrameResult, bool, error) {
	if granted, supported := screenRecordingGrantedFn(); supported && !granted {
		return nil, true, ErrScreenRecordingDenied
	}
	zzSet(maxDim <= 0, &maxDim, 1440)
	zzSet(quality <= 0, &quality, 75)

	var bounds displayBounds
	if _, _, b, ok := mainDisplayMetricsWithEnv(ctx, extraEnv); ok && b.Width > 0 && b.Height > 0 {
		bounds = b
	} else {
		bounds = fallbackBounds(ctx)
	}

	widStr := strings.TrimPrefix(strings.TrimSpace(windowID), "w-")
	var winID uint32
	if widStr != "" {
		if n, err := strconv.ParseUint(widStr, 10, 32); err == nil && n > 0 {
			winID = uint32(n)
		} else {
			// Non-numeric window ID: let fallback handle it.
			return nil, false, nil
		}
	}

	vDisplayID := virtualDisplayIDFromEnv(extraEnv)
	targetDisplayID := vDisplayID
	if targetDisplayID == 0 {
		targetDisplayID = activeDisplayID
	}

	// Fast path 1: active SCK stream already holds a live GPU CVPixelBuffer.
	if winID == 0 && targetDisplayID == 0 {
		if data, imgW, imgH, ok := CaptureActiveNativeJPEG(maxDim, quality); ok && len(data) > 0 {
			if imgW <= 0 || imgH <= 0 {
				if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(data)); decErr == nil {
					imgW, imgH = cfg.Width, cfg.Height
				}
			}
			return &FrameResult{
				JPEGBase64:    base64.StdEncoding.EncodeToString(data),
				ImageWidth:    imgW,
				ImageHeight:   imgH,
				LogicalX:      bounds.X,
				LogicalY:      bounds.Y,
				LogicalWidth:  bounds.Width,
				LogicalHeight: bounds.Height,
				Backend:       "sck-active-jpeg",
				Timestamp:     time.Now().UnixMilli(),
			}, true, nil
		}
	}

	// Fast path 2: zero-fork SCScreenshotManager + GPU scale + ImageIO JPEG.
	timeoutMs := 1800
	if dl, ok := ctx.Deadline(); ok {
		if rem := int(time.Until(dl) / time.Millisecond); rem > 0 && rem < timeoutMs {
			timeoutMs = rem
		}
	}
	fn := nativeOneShotCaptureJPEGFn
	if fn == nil {
		return nil, false, nil
	}
	data, imgW, imgH, err := fn(targetDisplayID, winID, maxDim, quality, timeoutMs)
	if err != nil {
		if IsScreenRecordingDeniedError(err) {
			return nil, true, err
		}
		return nil, false, err
	}
	if len(data) == 0 {
		return nil, false, nil
	}
	if imgW <= 0 || imgH <= 0 {
		if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(data)); decErr == nil {
			imgW, imgH = cfg.Width, cfg.Height
		}
	}
	return &FrameResult{
		JPEGBase64:    base64.StdEncoding.EncodeToString(data),
		ImageWidth:    imgW,
		ImageHeight:   imgH,
		LogicalX:      bounds.X,
		LogicalY:      bounds.Y,
		LogicalWidth:  bounds.Width,
		LogicalHeight: bounds.Height,
		Backend:       "sck-screenshot-jpeg",
		Timestamp:     time.Now().UnixMilli(),
	}, true, nil
}
