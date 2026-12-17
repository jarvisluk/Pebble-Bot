//go:build darwin && cgo

// GENERATED FROM pebble-kit/desktop/sck_darwin.m
// DO NOT EDIT DIRECTLY — edit pebble-kit/desktop/sck_darwin.m and run pebble-kit/scripts/sync-desktop.sh.

#import <Foundation/Foundation.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreImage/CoreImage.h>
#import <ImageIO/ImageIO.h>
#include <os/lock.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "sck_darwin.h"
extern void goSCKOnConfig(uintptr_t handle, void *descPtr, int descLen, void *psBlobPtr, int psBlobLen);
extern void goSCKOnFrame(uintptr_t handle, void *data, int len, int isKey, int64_t ptsUs, int idleHeartbeat);
extern void goSCKOnError(uintptr_t handle, char *msg, int errCode);
static const void *kBHSampleQueueKey = &kBHSampleQueueKey;

static os_unfair_lock gBHDisplayCacheLock = OS_UNFAIR_LOCK_INIT;
static NSArray<SCDisplay *> *gBHCachedDisplays = nil;
static double gBHCachedDisplaysAt = 0.0;
static BOOL gBHDisplayReconfigRegistered = NO;
static atomic_bool gBHPrewarmInFlight = ATOMIC_VAR_INIT(false);
static const double kBHDisplayCacheTTLSec = 600.0;

@class BHScreenCapturer;
static os_unfair_lock gBHActiveCapturerLock = OS_UNFAIR_LOCK_INIT;
static __weak BHScreenCapturer *gBHActiveCapturer = nil;

static void bh_invalidate_display_cache(void) {
    os_unfair_lock_lock(&gBHDisplayCacheLock);
    gBHCachedDisplays = nil;
    gBHCachedDisplaysAt = 0.0;
    os_unfair_lock_unlock(&gBHDisplayCacheLock);
}

static void bh_display_reconfig_cb(CGDirectDisplayID display, CGDisplayChangeSummaryFlags flags, void *userInfo) {
    (void)display;
    (void)userInfo;
    if (flags & (kCGDisplayAddFlag | kCGDisplayRemoveFlag | kCGDisplayEnabledFlag | kCGDisplayDisabledFlag | kCGDisplayDesktopShapeChangedFlag)) {
        bh_invalidate_display_cache();
    }
}

static NSArray<SCDisplay *> *bh_cached_displays_copy(double nowSec) {
    os_unfair_lock_lock(&gBHDisplayCacheLock);
    if (!gBHDisplayReconfigRegistered) {
        gBHDisplayReconfigRegistered = YES;
        CGDisplayRegisterReconfigurationCallback(bh_display_reconfig_cb, NULL);
    }
    NSArray<SCDisplay *> *res = nil;
    if (gBHCachedDisplays.count > 0 && gBHCachedDisplaysAt > 0.0 && (nowSec - gBHCachedDisplaysAt) < kBHDisplayCacheTTLSec) {
        res = gBHCachedDisplays;
    }
    os_unfair_lock_unlock(&gBHDisplayCacheLock);
    return res;
}

static void bh_store_cached_displays(NSArray<SCDisplay *> *displays, double nowSec) {
    if (displays.count == 0) return;
    os_unfair_lock_lock(&gBHDisplayCacheLock);
    gBHCachedDisplays = [displays copy];
    gBHCachedDisplaysAt = nowSec;
    os_unfair_lock_unlock(&gBHDisplayCacheLock);
}
static void bh_set_err(char **errOut, NSString *msg) {
    if (!errOut) return;
    const char *utf8 = msg.UTF8String ?: "unknown ScreenCaptureKit error";
    *errOut = strdup(utf8);
}
static inline double bh_host_now_sec(void) {
    CMTime t = CMClockGetTime(CMClockGetHostTimeClock());
    if (!CMTIME_IS_VALID(t)) {
        return 0.0;
    }
    return CMTimeGetSeconds(t);
}
@interface BHScreenCapturer : NSObject <SCStreamOutput, SCStreamDelegate> {
@public
    atomic_bool _forceKey;
    atomic_bool _stopped;
    atomic_bool _tearingDown;
    atomic_int _activeCallbacks;
    atomic_int _vtErrors;
    atomic_uintptr_t _goHandle;
    CVPixelBufferRef _lastPixelBuffer;
    CMTime _lastPTS;
    double _lastEncodeSec;
    double _lastWakeSec;
    uint64_t _frameGen;
    uint64_t _refineGen;
    dispatch_source_t _refineTimer;
    BOOL _deferredForceKeyScheduled;
    BOOL _receivedAnyFrame;
    int _encodeErrors;
}
@property (nonatomic, strong) SCStream *stream;
@property (nonatomic, strong) SCContentFilter *contentFilter;
@property (nonatomic, strong) SCStreamConfiguration *streamConfig;
@property (nonatomic, assign) VTCompressionSessionRef vtSession;
@property (nonatomic, strong) dispatch_queue_t sampleQueue;
@property (nonatomic, assign) int targetWidth;
@property (nonatomic, assign) int targetHeight;
@property (nonatomic, assign) int fps;
@property (nonatomic, assign) int isHEVC;
@property (nonatomic, strong) NSData *lastConfigBlob;
- (void)encodePixelBuffer:(CVPixelBufferRef)pixelBuffer pts:(CMTime)pts forceKey:(BOOL)forceKey idleHeartbeat:(BOOL)idleHeartbeat;
@end
static void bh_set_last_pixel_buffer(BHScreenCapturer *cap, CVPixelBufferRef pb, BOOL retainNew) {
    if (!cap) return;
    CVPixelBufferRef oldPB = NULL;
    os_unfair_lock_lock(&gBHActiveCapturerLock);
    if (cap->_lastPixelBuffer != pb) {
        oldPB = cap->_lastPixelBuffer;
        if (pb) {
            cap->_lastPixelBuffer = retainNew ? CVPixelBufferRetain(pb) : pb;
        } else {
            cap->_lastPixelBuffer = NULL;
        }
    } else if (!retainNew && pb) {
        // Caller transferred ownership of the same buffer pointer; balance the extra retain.
        oldPB = pb;
    }
    os_unfair_lock_unlock(&gBHActiveCapturerLock);
    if (oldPB) {
        CVPixelBufferRelease(oldPB);
    }
}
static CVPixelBufferRef bh_copy_active_pixel_buffer(void) {
    CVPixelBufferRef pb = NULL;
    os_unfair_lock_lock(&gBHActiveCapturerLock);
    BHScreenCapturer *cap = gBHActiveCapturer;
    if (cap && !atomic_load(&cap->_stopped) && cap->_lastPixelBuffer) {
        pb = CVPixelBufferRetain(cap->_lastPixelBuffer);
    }
    os_unfair_lock_unlock(&gBHActiveCapturerLock);
    return pb;
}
static inline BOOL bh_enter_cb(BHScreenCapturer *cap, uintptr_t *outHandle) {
    if (!cap || atomic_load(&cap->_tearingDown)) {
        return NO;
    }
    atomic_fetch_add(&cap->_activeCallbacks, 1);
    if (atomic_load(&cap->_tearingDown)) {
        atomic_fetch_sub(&cap->_activeCallbacks, 1);
        return NO;
    }
    uintptr_t h = atomic_load(&cap->_goHandle);
    if (h == 0) {
        atomic_fetch_sub(&cap->_activeCallbacks, 1);
        return NO;
    }
    *outHandle = h;
    return YES;
}
static inline void bh_leave_cb(BHScreenCapturer *cap) {
    atomic_fetch_sub(&cap->_activeCallbacks, 1);
}
static void bh_emit_error(BHScreenCapturer *cap, NSString *msg, int errCode) {
    if (!cap) return;
    if (atomic_exchange(&cap->_stopped, true)) {
        return;
    }
    uintptr_t h = 0;
    if (!bh_enter_cb(cap, &h)) {
        return;
    }
    const char *utf8 = msg ? msg.UTF8String : "ScreenCaptureKit capture error";
    if (!utf8) utf8 = "ScreenCaptureKit capture error";
    goSCKOnError(h, (char *)utf8, errCode);
    bh_leave_cb(cap);
}
static void bh_maybe_emit_config(BHScreenCapturer *cap, uintptr_t handle, CMFormatDescriptionRef fmt) {
    if (!cap || !fmt) return;
    NSMutableData *psBlob = [[NSMutableData alloc] initWithCapacity:128];
    uint8_t countByte = 0;
    [psBlob appendBytes:&countByte length:1];
    size_t paramCount = 0;
    uint8_t emitted = 0;
    if (cap.isHEVC) {
        if (CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, 0, NULL, NULL, &paramCount, NULL) == noErr) {
            for (size_t i = 0; i < paramCount && emitted < 16; i++) {
                const uint8_t *ps = NULL;
                size_t psSize = 0;
                if (CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(fmt, i, &ps, &psSize, NULL, NULL) == noErr && ps && psSize > 0 && psSize <= 0xFFFF) {
                    uint16_t beLen = CFSwapInt16HostToBig((uint16_t)psSize);
                    [psBlob appendBytes:&beLen length:2];
                    [psBlob appendBytes:ps length:psSize];
                    emitted++;
                }
            }
        }
    } else {
        if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, 0, NULL, NULL, &paramCount, NULL) == noErr) {
            for (size_t i = 0; i < paramCount && emitted < 16; i++) {
                const uint8_t *ps = NULL;
                size_t psSize = 0;
                if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, i, &ps, &psSize, NULL, NULL) == noErr && ps && psSize > 0 && psSize <= 0xFFFF) {
                    uint16_t beLen = CFSwapInt16HostToBig((uint16_t)psSize);
                    [psBlob appendBytes:&beLen length:2];
                    [psBlob appendBytes:ps length:psSize];
                    emitted++;
                }
            }
        }
    }
    if (emitted == 0) {
        return;
    }
    ((uint8_t *)psBlob.mutableBytes)[0] = emitted;
    NSData *descData = nil;
    CFDictionaryRef atoms = (CFDictionaryRef)CMFormatDescriptionGetExtension(
        fmt,
        kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms
    );
    if (atoms && CFGetTypeID(atoms) == CFDictionaryGetTypeID()) {
        CFStringRef atomKey = cap.isHEVC ? CFSTR("hvcC") : CFSTR("avcC");
        CFDataRef atomVal = (CFDataRef)CFDictionaryGetValue(atoms, atomKey);
        if (atomVal && CFGetTypeID(atomVal) == CFDataGetTypeID() && CFDataGetLength(atomVal) > 0) {
            descData = [NSData dataWithBytes:CFDataGetBytePtr(atomVal) length:(NSUInteger)CFDataGetLength(atomVal)];
        }
    }
    NSMutableData *fingerprint = [[NSMutableData alloc] initWithCapacity:4 + descData.length + psBlob.length];
    uint32_t dLen = (uint32_t)descData.length;
    [fingerprint appendBytes:&dLen length:4];
    if (descData.length > 0) {
        [fingerprint appendData:descData];
    }
    [fingerprint appendData:psBlob];
    if (cap.lastConfigBlob && [cap.lastConfigBlob isEqualToData:fingerprint]) {
        return;
    }
    cap.lastConfigBlob = fingerprint;
    void *descPtr = descData.length > 0 ? (void *)descData.bytes : NULL;
    int descLen = (int)descData.length;
    goSCKOnConfig(handle, descPtr, descLen, (void *)psBlob.mutableBytes, (int)psBlob.length);
}
static void bh_vt_output_callback(
    void *outputCallbackRefCon,
    void *sourceFrameRefCon,
    OSStatus status,
    VTEncodeInfoFlags infoFlags,
    CMSampleBufferRef sampleBuffer
) {
    (void)infoFlags;
    @autoreleasepool {
    BHScreenCapturer *cap = (__bridge BHScreenCapturer *)outputCallbackRefCon;
    if (!cap || atomic_load(&cap->_stopped)) {
        return;
    }
    if (status != noErr) {
        int errs = atomic_fetch_add(&cap->_vtErrors, 1) + 1;
        if (errs >= 3) {
            NSString *msg = [NSString stringWithFormat:@"VideoToolbox output callback failed: %d", (int)status];
            bh_emit_error(cap, msg, (int)status);
        }
        return;
    }
    atomic_store(&cap->_vtErrors, 0);
    if (!sampleBuffer || !CMSampleBufferDataIsReady(sampleBuffer)) {
        return;
    }
    uintptr_t handle = 0;
    if (!bh_enter_cb(cap, &handle)) {
        return;
    }
    BOOL isKey = YES;
    CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuffer, false);
    if (attachments && CFArrayGetCount(attachments) > 0) {
        CFDictionaryRef dict = (CFDictionaryRef)CFArrayGetValueAtIndex(attachments, 0);
        if (dict && CFDictionaryContainsKey(dict, kCMSampleAttachmentKey_NotSync)) {
            CFBooleanRef notSync = (CFBooleanRef)CFDictionaryGetValue(dict, kCMSampleAttachmentKey_NotSync);
            if (notSync && CFBooleanGetValue(notSync)) {
                isKey = NO;
            }
        }
    }
    if (isKey || !cap.lastConfigBlob) {
        CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sampleBuffer);
        if (fmt) {
            bh_maybe_emit_config(cap, handle, fmt);
        }
    }
    CMBlockBufferRef dataBuffer = CMSampleBufferGetDataBuffer(sampleBuffer);
    if (!dataBuffer) {
        bh_leave_cb(cap);
        return;
    }
    size_t totalLength = CMBlockBufferGetDataLength(dataBuffer);
    if (totalLength == 0) {
        bh_leave_cb(cap);
        return;
    }
    const uint8_t *avccBytes = NULL;
    NSMutableData *copiedData = nil;
    if (CMBlockBufferIsRangeContiguous(dataBuffer, 0, totalLength)) {
        char *ptr = NULL;
        size_t lenAtOffset = 0;
        if (CMBlockBufferGetDataPointer(dataBuffer, 0, &lenAtOffset, &totalLength, &ptr) == kCMBlockBufferNoErr &&
            ptr != NULL && lenAtOffset >= totalLength) {
            avccBytes = (const uint8_t *)ptr;
        }
    }
    if (!avccBytes) {
        copiedData = [NSMutableData dataWithLength:totalLength];
        if (!copiedData || CMBlockBufferCopyDataBytes(dataBuffer, 0, totalLength, copiedData.mutableBytes) != kCMBlockBufferNoErr) {
            bh_leave_cb(cap);
            return;
        }
        avccBytes = (const uint8_t *)copiedData.bytes;
    }
    int64_t ptsUs = 0;
    CMTime pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer);
    if (CMTIME_IS_VALID(pts) && pts.timescale > 0) {
        double sec = CMTimeGetSeconds(pts);
        if (sec > 0.0) {
            ptsUs = (int64_t)(sec * 1000000.0);
        }
    }
    if (ptsUs <= 0) {
        double nowSec = bh_host_now_sec();
        if (nowSec > 0.0) {
            ptsUs = (int64_t)(nowSec * 1000000.0);
        }
    }
    int idleHeartbeat = (sourceFrameRefCon != NULL) ? 1 : 0;
    if (!atomic_load(&cap->_stopped)) {
        goSCKOnFrame(handle, (void *)avccBytes, (int)totalLength, isKey ? 1 : 0, ptsUs, idleHeartbeat);
    }
    bh_leave_cb(cap);
    }
}
static CVPixelBufferRef bh_pixel_buffer_from_cgimage(CGImageRef img, int width, int height) {
    if (!img || width <= 0 || height <= 0) return NULL;
    NSDictionary *attrs = @{
        (__bridge NSString *)kCVPixelBufferCGImageCompatibilityKey: @YES,
        (__bridge NSString *)kCVPixelBufferCGBitmapContextCompatibilityKey: @YES,
        (__bridge NSString *)kCVPixelBufferIOSurfacePropertiesKey: @{}
    };
    CVPixelBufferRef pb = NULL;
    CVReturn cr = CVPixelBufferCreate(
        kCFAllocatorDefault,
        (size_t)width,
        (size_t)height,
        kCVPixelFormatType_32BGRA,
        (__bridge CFDictionaryRef)attrs,
        &pb
    );
    if (cr != kCVReturnSuccess || !pb) {
        return NULL;
    }
    CVPixelBufferLockBaseAddress(pb, 0);
    void *base = CVPixelBufferGetBaseAddress(pb);
    size_t bytesPerRow = CVPixelBufferGetBytesPerRow(pb);
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    CGContextRef cg = CGBitmapContextCreate(
        base,
        (size_t)width,
        (size_t)height,
        8,
        bytesPerRow,
        cs,
        kCGBitmapByteOrder32Little | kCGImageAlphaPremultipliedFirst
    );
    BOOL ok = NO;
    if (cg) {
        CGContextSetInterpolationQuality(cg, kCGInterpolationMedium);
        CGContextDrawImage(cg, CGRectMake(0, 0, (CGFloat)width, (CGFloat)height), img);
        CGContextRelease(cg);
        ok = YES;
    }
    if (cs) {
        CGColorSpaceRelease(cs);
    }
    CVPixelBufferUnlockBaseAddress(pb, 0);
    if (!ok) {
        CVPixelBufferRelease(pb);
        return NULL;
    }
    return pb;
}
@implementation BHScreenCapturer
- (void)encodePixelBuffer:(CVPixelBufferRef)pixelBuffer pts:(CMTime)pts forceKey:(BOOL)forceKey idleHeartbeat:(BOOL)idleHeartbeat {
    if (atomic_load(&_stopped) || !_vtSession || !pixelBuffer) {
        return;
    }
    @autoreleasepool {
    if (atomic_exchange(&_forceKey, false)) {
        forceKey = YES;
    }
    if (!CMTIME_IS_VALID(pts)) {
        double nowSec = bh_host_now_sec();
        pts = CMTimeMakeWithSeconds(nowSec > 0 ? nowSec : 0.001, 1000000);
    }
    if (CMTIME_IS_VALID(_lastPTS) && CMTimeCompare(pts, _lastPTS) <= 0) {
        pts = CMTimeAdd(_lastPTS, CMTimeMake(1, 1000));
    }
    CMTime dur = CMTimeMake(1, _fps > 0 ? _fps : 30);
    NSDictionary *frameProps = nil;
    if (forceKey) {
        frameProps = @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES};
    }
    void *frameRefCon = idleHeartbeat ? (void *)(uintptr_t)1 : NULL;
    OSStatus status = VTCompressionSessionEncodeFrame(
        _vtSession,
        pixelBuffer,
        pts,
        dur,
        (__bridge CFDictionaryRef)frameProps,
        frameRefCon,
        NULL
    );
    if (status != noErr) {
        if (forceKey) {
            atomic_store(&_forceKey, true);
        }
        _encodeErrors++;
        if (_encodeErrors >= 3) {
            NSString *msg = [NSString stringWithFormat:@"VTCompressionSessionEncodeFrame failed: %d", (int)status];
            bh_emit_error(self, msg, (int)status);
        }
        return;
    }
    _encodeErrors = 0;
    _lastPTS = pts;
    _lastEncodeSec = bh_host_now_sec();
    }
}
- (void)scheduleSharpnessRefine:(uint64_t)gen {
    if (atomic_load(&_stopped) || !_sampleQueue) {
        return;
    }
    _refineGen = gen;
    if (!_refineTimer) {
        dispatch_source_t timer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, _sampleQueue);
        if (!timer) {
            return;
        }
        __weak BHScreenCapturer *weakSelf = self;
        dispatch_source_set_event_handler(timer, ^{
            BHScreenCapturer *strongSelf = weakSelf;
            if (!strongSelf || atomic_load(&strongSelf->_stopped) || !strongSelf.vtSession) {
                return;
            }
            if (strongSelf->_frameGen != strongSelf->_refineGen || !strongSelf->_lastPixelBuffer) {
                return;
            }
            [strongSelf encodePixelBuffer:strongSelf->_lastPixelBuffer pts:kCMTimeInvalid forceKey:NO idleHeartbeat:YES];
        });
        _refineTimer = timer;
        dispatch_source_set_timer(timer, dispatch_time(DISPATCH_TIME_NOW, 180 * NSEC_PER_MSEC), DISPATCH_TIME_FOREVER, 10 * NSEC_PER_MSEC);
        dispatch_resume(timer);
        return;
    }
    dispatch_source_set_timer(_refineTimer, dispatch_time(DISPATCH_TIME_NOW, 180 * NSEC_PER_MSEC), DISPATCH_TIME_FOREVER, 10 * NSEC_PER_MSEC);
}
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sampleBuffer ofType:(SCStreamOutputType)type {
    (void)stream;
    if (type != SCStreamOutputTypeScreen || atomic_load(&_stopped) || !_vtSession) {
        return;
    }
    CVImageBufferRef imageBuffer = CMSampleBufferGetImageBuffer(sampleBuffer);
    if (!imageBuffer) {
        return;
    }
    CVPixelBufferRef pb = (CVPixelBufferRef)imageBuffer;
    bh_set_last_pixel_buffer(self, pb, YES);
    _receivedAnyFrame = YES;
    _frameGen++;
    uint64_t gen = _frameGen;
    CMTime pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer);
    [self encodePixelBuffer:pb pts:pts forceKey:NO idleHeartbeat:NO];
    [self scheduleSharpnessRefine:gen];
}
- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    (void)stream;
    int errCode = error ? (int)error.code : 0;
    NSString *msg = error ? error.localizedDescription : @"ScreenCaptureKit stream stopped";
    bh_emit_error(self, msg, errCode);
}
@end
static void bh_apply_vt_bitrate(VTCompressionSessionRef session, int bitrateKbps) {
    if (!session || bitrateKbps <= 0) return;
    int64_t avgBps = (int64_t)bitrateKbps * 1000;
    CFNumberRef avgNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt64Type, &avgBps);
    if (avgNum) {
        VTSessionSetProperty(session, kVTCompressionPropertyKey_AverageBitRate, avgNum);
        CFRelease(avgNum);
    }
    int64_t peakBytesPerWindow;
    double windowSec;
    if (bitrateKbps <= 12000) {
        windowSec = 0.5;
        peakBytesPerWindow = (avgBps * 27) / 320;
        if (peakBytesPerWindow < 49152) {
            peakBytesPerWindow = 49152;
        }
    } else {
        windowSec = 0.5;
        peakBytesPerWindow = (avgBps * 5) / 64;
        if (peakBytesPerWindow < 65536) {
            peakBytesPerWindow = 65536;
        }
    }
    CFNumberRef limitBytes = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt64Type, &peakBytesPerWindow);
    CFNumberRef limitSec = CFNumberCreate(kCFAllocatorDefault, kCFNumberDoubleType, &windowSec);
    if (limitBytes && limitSec) {
        const void *vals[2] = {limitBytes, limitSec};
        CFArrayRef limits = CFArrayCreate(kCFAllocatorDefault, vals, 2, &kCFTypeArrayCallBacks);
        if (limits) {
            VTSessionSetProperty(session, kVTCompressionPropertyKey_DataRateLimits, limits);
            CFRelease(limits);
        }
    }
    if (limitBytes) CFRelease(limitBytes);
    if (limitSec) CFRelease(limitSec);
}
static BOOL bh_is_tcc_denied_error(NSError *err) {
    if (!err) return NO;
    if ((int)err.code == -3801) return YES;
    NSString *desc = err.localizedDescription.lowercaseString ?: @"";
    return [desc containsString:@"declined"] ||
           [desc containsString:@"permission"] ||
           [desc containsString:@"tcc"] ||
           [desc containsString:@"screen_recording_denied"];
}
static void bh_sck_teardown(BHScreenCapturer *cap) {
    if (!cap) return;
    atomic_store(&cap->_stopped, true);
    atomic_store(&cap->_tearingDown, true);
    os_unfair_lock_lock(&gBHActiveCapturerLock);
    if (gBHActiveCapturer == cap) {
        gBHActiveCapturer = nil;
    }
    os_unfair_lock_unlock(&gBHActiveCapturerLock);
    if (@available(macOS 12.3, *)) {
        SCStream *stream = cap.stream;
        if (stream) {
            NSError *rmErr = nil;
            [stream removeStreamOutput:cap type:SCStreamOutputTypeScreen error:&rmErr];
            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            [stream stopCaptureWithCompletionHandler:^(NSError * _Nullable error) {
                (void)error;
                dispatch_semaphore_signal(sem);
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 2000 * NSEC_PER_MSEC));
            cap.stream = nil;
        }
    }
    if (cap.sampleQueue) {
        void (^cancelTimer)(void) = ^{
            if (cap->_refineTimer) {
                dispatch_source_cancel(cap->_refineTimer);
                cap->_refineTimer = nil;
            }
        };
        if (dispatch_get_specific(kBHSampleQueueKey) != (__bridge void *)cap) {
            dispatch_sync(cap.sampleQueue, cancelTimer);
        } else {
            cancelTimer();
        }
    }
    if (cap.vtSession) {
        VTCompressionSessionCompleteFrames(cap.vtSession, kCMTimeInvalid);
        VTCompressionSessionInvalidate(cap.vtSession);
        CFRelease(cap.vtSession);
        cap.vtSession = NULL;
    }
    for (int i = 0; i < 2000 && atomic_load(&cap->_activeCallbacks) > 0; i++) {
        usleep(1000);
    }
    bh_set_last_pixel_buffer(cap, NULL, NO);
    cap.contentFilter = nil;
    cap.streamConfig = nil;
    cap.lastConfigBlob = nil;
    atomic_store(&cap->_goHandle, 0);
}
void *bh_sck_start(uintptr_t handle, uint32_t displayID, int width, int height, int fps, int bitrateKbps, int isHEVC, char **errOut) {
    if (!CGPreflightScreenCaptureAccess()) {
        bh_invalidate_display_cache();
        bh_set_err(errOut, @"screen_recording_denied: macOS Screen Recording permission is denied");
        return NULL;
    }
    if (@available(macOS 12.3, *)) {
        // Use cached SCDisplay list when fresh (30s TTL, invalidated on display
        // reconfig) to skip the 50-150ms WindowServer enumeration IPC; otherwise
        // kick off enumeration immediately so it overlaps VTCompressionSession setup.
        double nowSec = bh_host_now_sec();
        NSArray<SCDisplay *> *cachedDisplays = bh_cached_displays_copy(nowSec);
        __block SCShareableContent *content = nil;
        __block NSError *scErr = nil;
        dispatch_semaphore_t sem = nil;
        if (!cachedDisplays) {
            sem = dispatch_semaphore_create(0);
            [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                      onScreenWindowsOnly:YES
                                                        completionHandler:^(SCShareableContent *shareableContent, NSError *error) {
                content = shareableContent;
                scErr = error;
                dispatch_semaphore_signal(sem);
            }];
        }
        BHScreenCapturer *cap = [[BHScreenCapturer alloc] init];
        atomic_init(&cap->_goHandle, handle);
        atomic_init(&cap->_forceKey, true);
        atomic_init(&cap->_stopped, false);
        atomic_init(&cap->_tearingDown, false);
        atomic_init(&cap->_activeCallbacks, 0);
        atomic_init(&cap->_vtErrors, 0);
        cap->_lastPixelBuffer = NULL;
        cap->_lastPTS = kCMTimeInvalid;
        cap->_lastEncodeSec = 0.0;
        cap->_lastWakeSec = 0.0;
        cap->_frameGen = 0;
        cap->_refineGen = 0;
        cap->_refineTimer = nil;
        cap->_deferredForceKeyScheduled = NO;
        cap->_receivedAnyFrame = NO;
        cap->_encodeErrors = 0;
        cap.targetWidth = width;
        cap.targetHeight = height;
        cap.fps = fps > 0 ? fps : 60;
        cap.isHEVC = isHEVC ? 1 : 0;
        cap.sampleQueue = dispatch_queue_create("bothub.sck.sample", DISPATCH_QUEUE_SERIAL);
        dispatch_queue_set_specific(cap.sampleQueue, kBHSampleQueueKey, (__bridge void *)cap, NULL);
        CMVideoCodecType codecType = isHEVC ? kCMVideoCodecType_HEVC : kCMVideoCodecType_H264;
        NSDictionary *encSpec = @{
            (__bridge NSString *)kVTVideoEncoderSpecification_EnableHardwareAcceleratedVideoEncoder: @YES,
            (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl: @YES,
        };
        VTCompressionSessionRef vt = NULL;
        OSStatus vtStatus = VTCompressionSessionCreate(
            kCFAllocatorDefault,
            width,
            height,
            codecType,
            (__bridge CFDictionaryRef)encSpec,
            NULL,
            NULL,
            bh_vt_output_callback,
            (__bridge void *)cap,
            &vt
        );
        if (vtStatus != noErr || !vt) {
            vtStatus = VTCompressionSessionCreate(
                kCFAllocatorDefault,
                width,
                height,
                codecType,
                NULL,
                NULL,
                NULL,
                bh_vt_output_callback,
                (__bridge void *)cap,
                &vt
            );
        }
        if (vtStatus != noErr || !vt) {
            bh_set_err(errOut, [NSString stringWithFormat:@"VTCompressionSessionCreate failed: %d", (int)vtStatus]);
            return NULL;
        }
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_AllowOpenGOP, kCFBooleanFalse);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_PrioritizeEncodingSpeedOverQuality, kCFBooleanTrue);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_ColorPrimaries, kCVImageBufferColorPrimaries_ITU_R_709_2);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_TransferFunction, kCVImageBufferTransferFunction_ITU_R_709_2);
        VTSessionSetProperty(vt, kVTCompressionPropertyKey_YCbCrMatrix, kCVImageBufferYCbCrMatrix_ITU_R_709_2);
        int maxDelay = 0;
        CFNumberRef maxDelayNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &maxDelay);
        if (maxDelayNum) {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_MaxFrameDelayCount, maxDelayNum);
            CFRelease(maxDelayNum);
        }
        if (@available(macOS 12.0, *)) {
            int maxQP = 38;
            CFNumberRef maxQPNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &maxQP);
            if (maxQPNum) {
                VTSessionSetProperty(vt, kVTCompressionPropertyKey_MaxAllowedFrameQP, maxQPNum);
                CFRelease(maxQPNum);
            }
        }
        double expectedFps = (double)cap.fps;
        CFNumberRef fpsNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberDoubleType, &expectedFps);
        if (fpsNum) {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_ExpectedFrameRate, fpsNum);
            CFRelease(fpsNum);
        }
        if (isHEVC) {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_HEVC_Main_AutoLevel);
        } else {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_High_AutoLevel);
        }
        int gopFrames = cap.fps * 8;
        CFNumberRef gopNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberIntType, &gopFrames);
        if (gopNum) {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_MaxKeyFrameInterval, gopNum);
            CFRelease(gopNum);
        }
        double maxKeyDurSec = 8.0;
        CFNumberRef maxDurNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberDoubleType, &maxKeyDurSec);
        if (maxDurNum) {
            VTSessionSetProperty(vt, kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, maxDurNum);
            CFRelease(maxDurNum);
        }
        bh_apply_vt_bitrate(vt, bitrateKbps);
        VTCompressionSessionPrepareToEncodeFrames(vt);
        cap.vtSession = vt;

        NSArray<SCDisplay *> *displays = cachedDisplays;
        BOOL usedCachedDisplays = (displays != nil);
        if (!displays) {
            dispatch_time_t waitRes = dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC));
            if (waitRes != 0) {
                bh_sck_teardown(cap);
                bh_set_err(errOut, @"timed out listing ScreenCaptureKit displays");
                return NULL;
            }
            if (scErr || !content || content.displays.count == 0) {
                bh_sck_teardown(cap);
                if (!CGPreflightScreenCaptureAccess() || bh_is_tcc_denied_error(scErr)) {
                    bh_set_err(errOut, scErr ? [NSString stringWithFormat:@"screen_recording_denied: %@", scErr.localizedDescription] : @"screen_recording_denied: macOS Screen Recording permission is denied");
                } else {
                    bh_set_err(errOut, scErr ? scErr.localizedDescription : @"no capturable display found");
                }
                return NULL;
            }
            displays = content.displays;
            bh_store_cached_displays(displays, bh_host_now_sec());
        }
        CGDirectDisplayID wantedID = displayID != 0 ? (CGDirectDisplayID)displayID : CGMainDisplayID();
        SCDisplay *targetDisplay = displays.firstObject;
        for (SCDisplay *d in displays) {
            if (d.displayID == wantedID) {
                targetDisplay = d;
                break;
            }
        }
        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:targetDisplay excludingWindows:@[]];
        SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
        cfg.width = (size_t)width;
        cfg.height = (size_t)height;
        cfg.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
        cfg.colorSpaceName = kCGColorSpaceSRGB;
        cfg.colorMatrix = kCGDisplayStreamYCbCrMatrix_ITU_R_709_2;
        cfg.minimumFrameInterval = CMTimeMake(1, cap.fps);
        cfg.showsCursor = YES;
        cfg.queueDepth = 2;
        if (@available(macOS 13.0, *)) {
            cfg.capturesAudio = NO;
        }
        cap.contentFilter = filter;
        cap.streamConfig = cfg;
        NSError *addErr = nil;
        SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:cfg delegate:cap];
        if (![stream addStreamOutput:cap type:SCStreamOutputTypeScreen sampleHandlerQueue:cap.sampleQueue error:&addErr]) {
            bh_invalidate_display_cache();
            bh_sck_teardown(cap);
            bh_set_err(errOut, addErr ? addErr.localizedDescription : @"SCStream addStreamOutput failed");
            return NULL;
        }
        cap.stream = stream;
        __weak BHScreenCapturer *weakCap = cap;
        // On macOS 14+, fire a zero-copy GPU IOSurface screenshot seed in parallel
        // with startCapture so static displays produce their first IDR without
        // waiting for a ScreenCaptureKit damage event or CPU CGBitmapContext redraw.
        if (@available(macOS 14.0, *)) {
            SCContentFilter *seedFilter = filter;
            SCStreamConfiguration *seedCfg = cfg;
            [SCScreenshotManager captureSampleBufferWithFilter:seedFilter
                                                 configuration:seedCfg
                                             completionHandler:^(CMSampleBufferRef _Nullable sampleBuffer, NSError * _Nullable error) {
                (void)error;
                BHScreenCapturer *strongCap = weakCap;
                if (!strongCap || atomic_load(&strongCap->_stopped)) {
                    return;
                }
                CVPixelBufferRef pb = sampleBuffer ? CMSampleBufferGetImageBuffer(sampleBuffer) : NULL;
                if (pb) {
                    CVPixelBufferRetain(pb);
                    dispatch_async(strongCap.sampleQueue, ^{
                        if (!atomic_load(&strongCap->_stopped) && !strongCap->_receivedAnyFrame && strongCap.vtSession) {
                            bh_set_last_pixel_buffer(strongCap, pb, NO);
                            strongCap->_receivedAnyFrame = YES;
                            [strongCap encodePixelBuffer:pb pts:kCMTimeInvalid forceKey:YES idleHeartbeat:YES];
                        } else {
                            CVPixelBufferRelease(pb);
                        }
                    });
                    return;
                }
                // Fallback to CGImage path if IOSurface sampleBuffer was unavailable.
                [SCScreenshotManager captureImageWithFilter:seedFilter
                                              configuration:seedCfg
                                          completionHandler:^(CGImageRef _Nullable sampleImage, NSError * _Nullable imgErr) {
                    (void)imgErr;
                    if (!sampleImage) return;
                    CGImageRetain(sampleImage);
                    dispatch_async(strongCap.sampleQueue, ^{
                        if (!atomic_load(&strongCap->_stopped) && !strongCap->_receivedAnyFrame && strongCap.vtSession) {
                            CVPixelBufferRef fallbackPB = bh_pixel_buffer_from_cgimage(sampleImage, strongCap.targetWidth, strongCap.targetHeight);
                            if (fallbackPB) {
                                bh_set_last_pixel_buffer(strongCap, fallbackPB, NO);
                                strongCap->_receivedAnyFrame = YES;
                                [strongCap encodePixelBuffer:fallbackPB pts:kCMTimeInvalid forceKey:YES idleHeartbeat:YES];
                            }
                        }
                        CGImageRelease(sampleImage);
                    });
                }];
            }];
        }
        __block NSError *startErr = nil;
        dispatch_semaphore_t startSem = dispatch_semaphore_create(0);
        [stream startCaptureWithCompletionHandler:^(NSError *error) {
            startErr = error;
            dispatch_semaphore_signal(startSem);
        }];
        dispatch_time_t startWait = dispatch_semaphore_wait(startSem, dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC));
        if (startWait != 0 || startErr != nil) {
            BOOL tccDenied = !CGPreflightScreenCaptureAccess() || bh_is_tcc_denied_error(startErr);
            if (usedCachedDisplays) {
                bh_invalidate_display_cache();
                if (!tccDenied) {
                    bh_sck_teardown(cap);
                    return bh_sck_start(handle, displayID, width, height, fps, bitrateKbps, isHEVC, errOut);
                }
            }
            bh_sck_teardown(cap);
            if (tccDenied) {
                bh_set_err(errOut, startErr ? [NSString stringWithFormat:@"screen_recording_denied: %@", startErr.localizedDescription] : @"screen_recording_denied: macOS Screen Recording permission is denied");
            } else {
                bh_set_err(errOut, startErr ? startErr.localizedDescription : @"SCStream startCapture timeout");
            }
            return NULL;
        }
        if (@available(macOS 14.0, *)) {
            // Zero-copy seed already dispatched in parallel above.
        } else {
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 16 * NSEC_PER_MSEC), cap.sampleQueue, ^{
                BHScreenCapturer *strongCap = weakCap;
                if (!strongCap || atomic_load(&strongCap->_stopped) || strongCap->_receivedAnyFrame) {
                    return;
                }
                SCStream *s = strongCap.stream;
                SCStreamConfiguration *c = strongCap.streamConfig;
                if (s && c) {
                    [s updateConfiguration:c completionHandler:^(NSError * _Nullable error) {
                        (void)error;
                    }];
                }
            });
        }
        os_unfair_lock_lock(&gBHActiveCapturerLock);
        gBHActiveCapturer = cap;
        os_unfair_lock_unlock(&gBHActiveCapturerLock);
        return (void *)CFBridgingRetain(cap);
    } else {
        bh_set_err(errOut, @"macOS 12.3+ is required for ScreenCaptureKit");
        return NULL;
    }
}
void bh_sck_set_bitrate(void *ctx, int bitrateKbps) {
    if (!ctx || bitrateKbps <= 0) return;
    BHScreenCapturer *cap = (__bridge BHScreenCapturer *)ctx;
    if (atomic_load(&cap->_stopped)) return;
    dispatch_queue_t q = cap.sampleQueue;
    if (!q) return;
    BHScreenCapturer *strongCap = cap;
    dispatch_async(q, ^{
        if (atomic_load(&strongCap->_stopped) || !strongCap.vtSession) {
            return;
        }
        bh_apply_vt_bitrate(strongCap.vtSession, bitrateKbps);
    });
}
void bh_sck_force_keyframe(void *ctx) {
    if (!ctx) return;
    BHScreenCapturer *cap = (__bridge BHScreenCapturer *)ctx;
    if (atomic_load(&cap->_stopped)) return;
    atomic_store(&cap->_forceKey, true);
    dispatch_queue_t q = cap.sampleQueue;
    if (!q) return;
    BHScreenCapturer *strongCap = cap;
    dispatch_async(q, ^{
        if (atomic_load(&strongCap->_stopped) || !strongCap.vtSession) {
            return;
        }
        if (strongCap->_lastPixelBuffer != NULL) {
            double now = bh_host_now_sec();
            if (strongCap->_lastEncodeSec == 0.0 || (now - strongCap->_lastEncodeSec) >= 0.016) {
                [strongCap encodePixelBuffer:strongCap->_lastPixelBuffer pts:kCMTimeInvalid forceKey:YES idleHeartbeat:YES];
            } else if (!strongCap->_deferredForceKeyScheduled) {
                strongCap->_deferredForceKeyScheduled = YES;
                __weak BHScreenCapturer *weakCap = strongCap;
                dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 20 * NSEC_PER_MSEC), q, ^{
                    BHScreenCapturer *c = weakCap;
                    if (!c) return;
                    c->_deferredForceKeyScheduled = NO;
                    if (atomic_load(&c->_stopped) || !c.vtSession || !c->_lastPixelBuffer) {
                        return;
                    }
                    if (!atomic_load(&c->_forceKey)) {
                        return;
                    }
                    [c encodePixelBuffer:c->_lastPixelBuffer pts:kCMTimeInvalid forceKey:YES idleHeartbeat:YES];
                });
            }
        }
    });
}
void bh_sck_wake(void *ctx) {
    if (!ctx) return;
    BHScreenCapturer *cap = (__bridge BHScreenCapturer *)ctx;
    if (atomic_load(&cap->_stopped)) return;
    dispatch_queue_t q = cap.sampleQueue;
    if (!q) return;
    BHScreenCapturer *strongCap = cap;
    dispatch_async(q, ^{
        @autoreleasepool {
            if (atomic_load(&strongCap->_stopped) || !strongCap.vtSession || !strongCap->_lastPixelBuffer) {
                return;
            }
            double now = bh_host_now_sec();
            double frameInterval = strongCap.fps > 0 ? (1.0 / (double)strongCap.fps) : (1.0 / 60.0);
            if (frameInterval > 0.016) {
                frameInterval = 0.016;
            }
            if (strongCap->_lastEncodeSec > 0.0 && (now - strongCap->_lastEncodeSec) < frameInterval) {
                return;
            }
            if (strongCap->_lastWakeSec > 0.0 && (now - strongCap->_lastWakeSec) < frameInterval) {
                return;
            }
            strongCap->_lastWakeSec = now;
            [strongCap encodePixelBuffer:strongCap->_lastPixelBuffer pts:kCMTimeInvalid forceKey:NO idleHeartbeat:NO];
        }
    });
}
void bh_sck_stop(void *ctx) {
    if (!ctx) return;
    BHScreenCapturer *cap = (BHScreenCapturer *)CFBridgingRelease(ctx);
    bh_sck_teardown(cap);
}
int bh_sck_has_cached_displays(void) {
    if (@available(macOS 12.3, *)) {
        NSArray<SCDisplay *> *cached = bh_cached_displays_copy(bh_host_now_sec());
        return cached.count > 0 ? 1 : 0;
    }
    return 0;
}
static void bh_prewarm_vt_codec(CMVideoCodecType codecType) {
    NSDictionary *encSpec = @{
        (__bridge NSString *)kVTVideoEncoderSpecification_EnableHardwareAcceleratedVideoEncoder: @YES,
        (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl: @YES,
    };
    VTCompressionSessionRef vt = NULL;
    OSStatus st = VTCompressionSessionCreate(
        kCFAllocatorDefault,
        640,
        360,
        codecType,
        (__bridge CFDictionaryRef)encSpec,
        NULL,
        NULL,
        NULL,
        NULL,
        &vt
    );
    if (st != noErr || !vt) {
        return;
    }
    VTSessionSetProperty(vt, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
    VTSessionSetProperty(vt, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
    VTCompressionSessionPrepareToEncodeFrames(vt);
    VTCompressionSessionInvalidate(vt);
    CFRelease(vt);
}
void bh_sck_prewarm(void) {
    if (@available(macOS 12.3, *)) {
        if (!CGPreflightScreenCaptureAccess()) {
            return;
        }
        bool expected = false;
        if (!atomic_compare_exchange_strong(&gBHPrewarmInFlight, &expected, true)) {
            return;
        }
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
            @autoreleasepool {
                double nowSec = bh_host_now_sec();
                if (!bh_cached_displays_copy(nowSec)) {
                    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
                    [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                              onScreenWindowsOnly:YES
                                                                completionHandler:^(SCShareableContent *shareableContent, NSError *error) {
                        if (!error && shareableContent && shareableContent.displays.count > 0) {
                            bh_store_cached_displays(shareableContent.displays, bh_host_now_sec());
                        }
                        dispatch_semaphore_signal(sem);
                    }];
                    bh_prewarm_vt_codec(kCMVideoCodecType_HEVC);
                    bh_prewarm_vt_codec(kCMVideoCodecType_H264);
                    dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 2000 * NSEC_PER_MSEC));
                } else {
                    bh_prewarm_vt_codec(kCMVideoCodecType_HEVC);
                    bh_prewarm_vt_codec(kCMVideoCodecType_H264);
                }
            }
            atomic_store(&gBHPrewarmInFlight, false);
        });
    }
}
void *bh_sck_capture_active_jpeg(int maxDim, int quality, int *outLen, int *outW, int *outH) {
    if (outLen) *outLen = 0;
    if (outW) *outW = 0;
    if (outH) *outH = 0;
    CVPixelBufferRef pb = bh_copy_active_pixel_buffer();
    if (!pb) {
        return NULL;
    }
    @autoreleasepool {
        CIImage *ci = [CIImage imageWithCVPixelBuffer:pb];
        if (!ci) {
            CVPixelBufferRelease(pb);
            return NULL;
        }
        CGRect extent = ci.extent;
        if (extent.size.width <= 0 || extent.size.height <= 0) {
            CVPixelBufferRelease(pb);
            return NULL;
        }
        if (maxDim > 0) {
            CGFloat longest = fmax(extent.size.width, extent.size.height);
            if (longest > (CGFloat)maxDim) {
                CGFloat scale = (CGFloat)maxDim / longest;
                ci = [ci imageByApplyingTransform:CGAffineTransformMakeScale(scale, scale)];
                extent = ci.extent;
            }
        }
        static CIContext *sSharedCIContext = nil;
        static dispatch_once_t onceToken;
        dispatch_once(&onceToken, ^{
            sSharedCIContext = [CIContext contextWithOptions:@{kCIContextUseSoftwareRenderer: @NO}];
        });
        CGImageRef cgImg = [sSharedCIContext createCGImage:ci fromRect:extent];
        CVPixelBufferRelease(pb);
        if (!cgImg) {
            return NULL;
        }
        int imgW = (int)CGImageGetWidth(cgImg);
        int imgH = (int)CGImageGetHeight(cgImg);
        CFMutableDataRef data = CFDataCreateMutable(kCFAllocatorDefault, 0);
        if (!data) {
            CGImageRelease(cgImg);
            return NULL;
        }
        CGImageDestinationRef dest = CGImageDestinationCreateWithData(data, CFSTR("public.jpeg"), 1, NULL);
        if (!dest) {
            CFRelease(data);
            CGImageRelease(cgImg);
            return NULL;
        }
        double q = (quality > 0 && quality <= 100) ? ((double)quality / 100.0) : 0.75;
        NSDictionary *props = @{(__bridge NSString *)kCGImageDestinationLossyCompressionQuality: @(q)};
        CGImageDestinationAddImage(dest, cgImg, (__bridge CFDictionaryRef)props);
        BOOL finalized = CGImageDestinationFinalize(dest);
        CFRelease(dest);
        CGImageRelease(cgImg);
        if (!finalized) {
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
}
