//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ImageIO/ImageIO.h>
#import <os/lock.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>
#include "frame_native_darwin.h"

static os_unfair_lock gContentCacheLock = OS_UNFAIR_LOCK_INIT;
static SCShareableContent *gCachedContent API_AVAILABLE(macos(12.3)) = nil;
static CFAbsoluteTime gCachedContentAt = 0;
static const CFAbsoluteTime kContentCacheTTL = 2.0;

void bh_native_invalidate_content_cache(void) {
    if (@available(macOS 12.3, *)) {
        os_unfair_lock_lock(&gContentCacheLock);
        gCachedContent = nil;
        gCachedContentAt = 0;
        os_unfair_lock_unlock(&gContentCacheLock);
    }
}

static char *dup_nsstring(NSString *s) {
    if (!s || s.length == 0) return NULL;
    const char *utf8 = [s UTF8String];
    if (!utf8) return NULL;
    size_t n = strlen(utf8);
    char *copy = (char *)malloc(n + 1);
    if (!copy) return NULL;
    memcpy(copy, utf8, n + 1);
    return copy;
}

static SCShareableContent *fetch_shareable_content(BOOL forceRefresh, int timeoutMs, int *outErrCode, char **outErrMsg) API_AVAILABLE(macos(12.3)) {
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    if (!forceRefresh) {
        os_unfair_lock_lock(&gContentCacheLock);
        SCShareableContent *hit = gCachedContent;
        CFAbsoluteTime age = now - gCachedContentAt;
        os_unfair_lock_unlock(&gContentCacheLock);
        if (hit && age >= 0 && age < kContentCacheTTL) {
            return hit;
        }
    }

    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    __block SCShareableContent *result = nil;
    __block NSError *capErr = nil;

    [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                               onScreenWindowsOnly:YES
                                                 completionHandler:^(SCShareableContent *content, NSError *error) {
        result = content;
        capErr = error;
        dispatch_semaphore_signal(sem);
    }];

    int64_t waitNs = (int64_t)(timeoutMs > 0 ? timeoutMs : 1500) * NSEC_PER_MSEC;
    if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, waitNs)) != 0) {
        if (outErrCode) *outErrCode = -1;
        if (outErrMsg) *outErrMsg = dup_nsstring(@"shareable content lookup timed out");
        return nil;
    }
    if (capErr || !result) {
        if (outErrCode) *outErrCode = capErr ? (int)capErr.code : -1;
        if (outErrMsg) *outErrMsg = dup_nsstring(capErr ? capErr.localizedDescription : @"shareable content unavailable");
        return nil;
    }

    os_unfair_lock_lock(&gContentCacheLock);
    gCachedContent = result;
    gCachedContentAt = CFAbsoluteTimeGetCurrent();
    os_unfair_lock_unlock(&gContentCacheLock);
    return result;
}

static void *encode_cgimage_jpeg(CGImageRef cgImg, int quality, int *outLen, int *outW, int *outH) {
    if (!cgImg) return NULL;
    int imgW = (int)CGImageGetWidth(cgImg);
    int imgH = (int)CGImageGetHeight(cgImg);
    CFMutableDataRef data = CFDataCreateMutable(kCFAllocatorDefault, 0);
    if (!data) return NULL;

    CGImageDestinationRef dest = CGImageDestinationCreateWithData(data, CFSTR("public.jpeg"), 1, NULL);
    if (!dest) {
        CFRelease(data);
        return NULL;
    }

    double q = (quality > 0 && quality <= 100) ? ((double)quality / 100.0) : 0.75;
    NSDictionary *props = @{
        (__bridge NSString *)kCGImageDestinationLossyCompressionQuality: @(q)
    };
    CGImageDestinationAddImage(dest, cgImg, (__bridge CFDictionaryRef)props);
    BOOL ok = CGImageDestinationFinalize(dest);
    CFRelease(dest);
    if (!ok) {
        CFRelease(data);
        return NULL;
    }

    CFIndex n = CFDataGetLength(data);
    if (n <= 0) {
        CFRelease(data);
        return NULL;
    }
    void *buf = malloc((size_t)n);
    if (!buf) {
        CFRelease(data);
        return NULL;
    }
    memcpy(buf, CFDataGetBytePtr(data), (size_t)n);
    CFRelease(data);
    if (outLen) *outLen = (int)n;
    if (outW) *outW = imgW;
    if (outH) *outH = imgH;
    return buf;
}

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
) {
    if (outLen) *outLen = 0;
    if (outW) *outW = 0;
    if (outH) *outH = 0;
    if (outErrCode) *outErrCode = 0;
    if (outErrMsg) *outErrMsg = NULL;

    if (@available(macOS 14.0, *)) {
        @autoreleasepool {
            int budgetMs = timeoutMs > 0 ? timeoutMs : 1800;
            SCShareableContent *content = fetch_shareable_content(NO, budgetMs, outErrCode, outErrMsg);
            if (!content) {
                return NULL;
            }

            SCContentFilter *filter = nil;
            double srcW = 0;
            double srcH = 0;

            if (windowID > 0) {
                SCWindow *targetWin = nil;
                for (SCWindow *w in content.windows) {
                    if (w.windowID == windowID) {
                        targetWin = w;
                        break;
                    }
                }
                if (!targetWin) {
                    content = fetch_shareable_content(YES, budgetMs, outErrCode, outErrMsg);
                    if (content) {
                        for (SCWindow *w in content.windows) {
                            if (w.windowID == windowID) {
                                targetWin = w;
                                break;
                            }
                        }
                    }
                }
                if (!targetWin) {
                    if (outErrMsg && !*outErrMsg) *outErrMsg = dup_nsstring(@"window not found");
                    return NULL;
                }
                filter = [[SCContentFilter alloc] initWithDesktopIndependentWindow:targetWin];
                srcW = targetWin.frame.size.width;
                srcH = targetWin.frame.size.height;
                if (srcW <= 0 || srcH <= 0) {
                    srcW = 1440;
                    srcH = 900;
                }
            } else {
                uint32_t wantedID = displayID != 0 ? displayID : (uint32_t)CGMainDisplayID();
                SCDisplay *targetDisplay = nil;
                for (SCDisplay *d in content.displays) {
                    if (d.displayID == wantedID) {
                        targetDisplay = d;
                        break;
                    }
                }
                if (!targetDisplay) {
                    content = fetch_shareable_content(YES, budgetMs, outErrCode, outErrMsg);
                    if (content) {
                        for (SCDisplay *d in content.displays) {
                            if (d.displayID == wantedID) {
                                targetDisplay = d;
                                break;
                            }
                        }
                        if (!targetDisplay && content.displays.count > 0) {
                            targetDisplay = content.displays.firstObject;
                        }
                    }
                }
                if (!targetDisplay) {
                    if (outErrMsg && !*outErrMsg) *outErrMsg = dup_nsstring(@"display not found");
                    return NULL;
                }
                filter = [[SCContentFilter alloc] initWithDisplay:targetDisplay excludingWindows:@[]];

                CGDisplayModeRef mode = CGDisplayCopyDisplayMode(targetDisplay.displayID);
                if (mode) {
                    srcW = (double)CGDisplayModeGetPixelWidth(mode);
                    srcH = (double)CGDisplayModeGetPixelHeight(mode);
                    CGDisplayModeRelease(mode);
                }
                if (srcW <= 0 || srcH <= 0) {
                    srcW = (double)targetDisplay.width;
                    srcH = (double)targetDisplay.height;
                }
            }

            int targetW = (int)llround(srcW);
            int targetH = (int)llround(srcH);
            if (maxDim > 0 && targetW > 0 && targetH > 0) {
                double longest = fmax(srcW, srcH);
                if (longest > (double)maxDim) {
                    double scale = (double)maxDim / longest;
                    targetW = (int)llround(srcW * scale);
                    targetH = (int)llround(srcH * scale);
                }
            }
            if (targetW < 2) targetW = 2;
            if (targetH < 2) targetH = 2;

            SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
            cfg.width = (size_t)targetW;
            cfg.height = (size_t)targetH;
            cfg.scalesToFit = YES;
            cfg.showsCursor = YES;

            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            __block CGImageRef captured = NULL;
            __block NSError *capErr = nil;

            [SCScreenshotManager captureImageWithFilter:filter
                                          configuration:cfg
                                      completionHandler:^(CGImageRef sampleImage, NSError *error) {
                if (sampleImage) {
                    captured = CGImageRetain(sampleImage);
                }
                capErr = error;
                dispatch_semaphore_signal(sem);
            }];

            int64_t waitNs = (int64_t)budgetMs * NSEC_PER_MSEC;
            if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, waitNs)) != 0) {
                if (outErrCode) *outErrCode = -2;
                if (outErrMsg) *outErrMsg = dup_nsstring(@"native screenshot timed out");
                return NULL;
            }
            if (capErr || !captured) {
                bh_native_invalidate_content_cache();
                if (outErrCode) *outErrCode = capErr ? (int)capErr.code : -1;
                if (outErrMsg) *outErrMsg = dup_nsstring(capErr ? capErr.localizedDescription : @"native screenshot failed");
                if (captured) CGImageRelease(captured);
                return NULL;
            }

            void *jpegBuf = encode_cgimage_jpeg(captured, quality, outLen, outW, outH);
            CGImageRelease(captured);
            if (!jpegBuf) {
                if (outErrMsg) *outErrMsg = dup_nsstring(@"jpeg encode failed");
                return NULL;
            }
            return jpegBuf;
        }
    }
    return NULL;
}
