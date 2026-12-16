//go:build darwin && cgo

#import <CoreGraphics/CoreGraphics.h>
#include <dlfcn.h>
#include "curtain_darwin.h"

typedef int (*BHDisplayServicesGetBrightnessFn)(CGDirectDisplayID display, float *brightness);
typedef int (*BHDisplayServicesSetBrightnessFn)(CGDirectDisplayID display, float brightness);

static BHDisplayServicesGetBrightnessFn gGetBrightness = NULL;
static BHDisplayServicesSetBrightnessFn gSetBrightness = NULL;
static int gDisplayServicesResolved = 0;

static void bh_resolve_display_services(void) {
    if (gDisplayServicesResolved) return;
    gDisplayServicesResolved = 1;
    void *handle = dlopen("/System/Library/PrivateFrameworks/DisplayServices.framework/DisplayServices", RTLD_LAZY);
    if (!handle) return;
    gGetBrightness = (BHDisplayServicesGetBrightnessFn)dlsym(handle, "DisplayServicesGetBrightness");
    gSetBrightness = (BHDisplayServicesSetBrightnessFn)dlsym(handle, "DisplayServicesSetBrightness");
}

int bh_curtain_set(uint32_t displayID, int enabled, float *savedBrightness) {
    bh_resolve_display_services();
    CGDirectDisplayID did = (displayID != 0) ? (CGDirectDisplayID)displayID : CGMainDisplayID();

    if (enabled) {
        if (gGetBrightness && gSetBrightness) {
            float cur = 0.5f;
            if (gGetBrightness(did, &cur) == 0) {
                if (savedBrightness) {
                    *savedBrightness = cur > 0.05f ? cur : 0.5f;
                }
                if (gSetBrightness(did, 0.0f) == 0) {
                    return 0;
                }
            }
        }
        // Fallback: zero gamma transfer table to blank physical output while capture remains active.
        CGError err = CGSetDisplayTransferByFormula(
            did,
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f,
            0.0f, 0.0f, 1.0f
        );
        return (err == kCGErrorSuccess) ? 0 : -1;
    }

    // Restore brightness and color sync gamma settings.
    if (gSetBrightness && savedBrightness && *savedBrightness > 0.0f) {
        (void)gSetBrightness(did, *savedBrightness);
    }
    CGDisplayRestoreColorSyncSettings();
    return 0;
}
