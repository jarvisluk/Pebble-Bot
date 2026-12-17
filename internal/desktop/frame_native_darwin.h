#ifndef PEBBLE_FRAME_NATIVE_DARWIN_H
#define PEBBLE_FRAME_NATIVE_DARWIN_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Captures a single display or window frame directly on GPU via ScreenCaptureKit
// SCScreenshotManager (macOS 14+) and encodes it to JPEG in memory with ImageIO,
// avoiding /usr/sbin/screencapture + /usr/bin/sips subprocess forks and disk I/O.
// Returns a malloc-allocated JPEG buffer (caller must free) or NULL on failure.
void *bh_native_capture_jpeg(
    uint32_t displayID,
    uint32_t windowID,
    int maxDim,
    int quality,
    int timeoutMs,
    int *outLen,
    int *outW,
    int *outH,
    int *outErrCode,
    char **outErrMsg
);

void bh_native_invalidate_content_cache(void);

#ifdef __cplusplus
}
#endif

#endif
