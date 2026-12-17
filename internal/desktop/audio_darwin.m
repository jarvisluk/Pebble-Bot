//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <CoreMedia/CoreMedia.h>
#import <AudioToolbox/AudioToolbox.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <math.h>
#include "audio_darwin.h"

extern void goAudioOnPCM(uintptr_t handle, void *data, int len, int64_t ptsUs);
extern void goAudioOnError(uintptr_t handle, char *msg, int errCode);

static void bh_audio_set_err(char **errOut, NSString *msg) {
    if (!errOut) return;
    const char *utf8 = msg.UTF8String ?: "unknown ScreenCaptureKit audio error";
    *errOut = strdup(utf8);
}

static inline int16_t bh_float_to_pcm16(float sample) {
    if (sample > 1.0f) sample = 1.0f;
    if (sample < -1.0f) sample = -1.0f;
    return (int16_t)lrintf(sample * 32767.0f);
}

@interface BHAudioCapturer : NSObject <SCStreamOutput, SCStreamDelegate> {
@public
    atomic_bool _stopped;
    atomic_bool _tearingDown;
    atomic_int _activeCallbacks;
    atomic_uintptr_t _goHandle;
    uint32_t _targetSampleRate;
    int _targetChannels;
}
@property (nonatomic, strong) SCStream *stream;
@property (nonatomic, strong) dispatch_queue_t audioQueue;
@end

static inline BOOL bh_audio_enter_cb(BHAudioCapturer *cap, uintptr_t *outHandle) {
    if (!cap || atomic_load(&cap->_tearingDown)) return NO;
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

static inline void bh_audio_leave_cb(BHAudioCapturer *cap) {
    atomic_fetch_sub(&cap->_activeCallbacks, 1);
}

@implementation BHAudioCapturer

- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sampleBuffer ofType:(SCStreamOutputType)type {
    (void)stream;
    if (@available(macOS 13.0, *)) {
        if (type != SCStreamOutputTypeAudio || atomic_load(&_stopped) || !sampleBuffer) {
            return;
        }
        if (!CMSampleBufferDataIsReady(sampleBuffer)) {
            return;
        }
        uintptr_t handle = 0;
        if (!bh_audio_enter_cb(self, &handle)) {
            return;
        }
        CMFormatDescriptionRef fmt = CMSampleBufferGetFormatDescription(sampleBuffer);
        const AudioStreamBasicDescription *asbd = fmt ? CMAudioFormatDescriptionGetStreamBasicDescription(fmt) : NULL;
        if (!asbd || asbd->mSampleRate <= 0 || asbd->mChannelsPerFrame == 0) {
            bh_audio_leave_cb(self);
            return;
        }
        CMItemCount numFrames = CMSampleBufferGetNumSamples(sampleBuffer);
        if (numFrames <= 0) {
            bh_audio_leave_cb(self);
            return;
        }

        size_t ablSize = 0;
        CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(
            sampleBuffer, &ablSize, NULL, 0, NULL, NULL, 0, NULL
        );
        if (ablSize == 0) {
            bh_audio_leave_cb(self);
            return;
        }
        AudioBufferList *abl = (AudioBufferList *)malloc(ablSize);
        if (!abl) {
            bh_audio_leave_cb(self);
            return;
        }
        CMBlockBufferRef blockBuf = NULL;
        OSStatus status = CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(
            sampleBuffer,
            NULL,
            abl,
            ablSize,
            kCFAllocatorDefault,
            kCFAllocatorDefault,
            kCMSampleBufferFlag_AudioBufferList_Assure16ByteAlignment,
            &blockBuf
        );
        if (status != noErr) {
            free(abl);
            if (blockBuf) CFRelease(blockBuf);
            bh_audio_leave_cb(self);
            return;
        }

        BOOL isFloat = (asbd->mFormatFlags & kAudioFormatFlagIsFloat) != 0;
        BOOL isNonInterleaved = (asbd->mFormatFlags & kAudioFormatFlagIsNonInterleaved) != 0;
        UInt32 srcCh = asbd->mChannelsPerFrame;
        double srcRate = asbd->mSampleRate;
        double dstRate = (double)(_targetSampleRate > 0 ? _targetSampleRate : 24000);

        float *monoFloat = (float *)malloc((size_t)numFrames * sizeof(float));
        if (!monoFloat) {
            free(abl);
            if (blockBuf) CFRelease(blockBuf);
            bh_audio_leave_cb(self);
            return;
        }

        if (isFloat && asbd->mBitsPerChannel == 32) {
            if (isNonInterleaved) {
                UInt32 nBufs = abl->mNumberBuffers;
                if (nBufs == 0) {
                    free(monoFloat);
                    free(abl);
                    if (blockBuf) CFRelease(blockBuf);
                    bh_audio_leave_cb(self);
                    return;
                }
                for (CMItemCount i = 0; i < numFrames; i++) {
                    float sum = 0.0f;
                    UInt32 counted = 0;
                    for (UInt32 b = 0; b < nBufs; b++) {
                        const float *chData = (const float *)abl->mBuffers[b].mData;
                        size_t avail = abl->mBuffers[b].mDataByteSize / sizeof(float);
                        if (chData && (size_t)i < avail) {
                            sum += chData[i];
                            counted++;
                        }
                    }
                    monoFloat[i] = counted > 0 ? (sum / (float)counted) : 0.0f;
                }
            } else {
                const float *interleaved = (const float *)abl->mBuffers[0].mData;
                size_t availFrames = abl->mBuffers[0].mDataByteSize / (sizeof(float) * srcCh);
                CMItemCount frames = (CMItemCount)availFrames < numFrames ? (CMItemCount)availFrames : numFrames;
                for (CMItemCount i = 0; i < frames; i++) {
                    float sum = 0.0f;
                    for (UInt32 c = 0; c < srcCh; c++) {
                        sum += interleaved[(size_t)i * srcCh + c];
                    }
                    monoFloat[i] = sum / (float)srcCh;
                }
                for (CMItemCount i = frames; i < numFrames; i++) {
                    monoFloat[i] = 0.0f;
                }
            }
        } else if (!isFloat && asbd->mBitsPerChannel == 16) {
            const int16_t *interleaved = (const int16_t *)abl->mBuffers[0].mData;
            size_t availFrames = abl->mBuffers[0].mDataByteSize / (sizeof(int16_t) * srcCh);
            CMItemCount frames = (CMItemCount)availFrames < numFrames ? (CMItemCount)availFrames : numFrames;
            for (CMItemCount i = 0; i < frames; i++) {
                float sum = 0.0f;
                for (UInt32 c = 0; c < srcCh; c++) {
                    sum += (float)interleaved[(size_t)i * srcCh + c] / 32768.0f;
                }
                monoFloat[i] = sum / (float)srcCh;
            }
            for (CMItemCount i = frames; i < numFrames; i++) {
                monoFloat[i] = 0.0f;
            }
        } else {
            free(monoFloat);
            free(abl);
            if (blockBuf) CFRelease(blockBuf);
            bh_audio_leave_cb(self);
            return;
        }

        size_t outFrames = (size_t)llround((double)numFrames * (dstRate / srcRate));
        if (outFrames == 0) outFrames = 1;
        int16_t *outPCM = (int16_t *)malloc(outFrames * sizeof(int16_t));
        if (outPCM) {
            if (fabs(srcRate - dstRate) < 1.0) {
                size_t n = outFrames < (size_t)numFrames ? outFrames : (size_t)numFrames;
                for (size_t i = 0; i < n; i++) {
                    outPCM[i] = bh_float_to_pcm16(monoFloat[i]);
                }
                outFrames = n;
            } else {
                double ratio = srcRate / dstRate;
                for (size_t i = 0; i < outFrames; i++) {
                    double srcPos = (double)i * ratio;
                    size_t idx0 = (size_t)srcPos;
                    double frac = srcPos - (double)idx0;
                    if (idx0 >= (size_t)numFrames) idx0 = (size_t)numFrames - 1;
                    size_t idx1 = (idx0 + 1 < (size_t)numFrames) ? (idx0 + 1) : idx0;
                    float s = monoFloat[idx0] * (float)(1.0 - frac) + monoFloat[idx1] * (float)frac;
                    outPCM[i] = bh_float_to_pcm16(s);
                }
            }
            int64_t ptsUs = 0;
            CMTime pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer);
            if (CMTIME_IS_VALID(pts) && pts.timescale > 0) {
                double sec = CMTimeGetSeconds(pts);
                if (sec > 0.0) {
                    ptsUs = (int64_t)(sec * 1000000.0);
                }
            }
            if (!atomic_load(&_stopped)) {
                goAudioOnPCM(handle, (void *)outPCM, (int)(outFrames * sizeof(int16_t)), ptsUs);
            }
            free(outPCM);
        }

        free(monoFloat);
        free(abl);
        if (blockBuf) CFRelease(blockBuf);
        bh_audio_leave_cb(self);
    }
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    (void)stream;
    if (atomic_exchange(&_stopped, true)) return;
    uintptr_t handle = 0;
    if (!bh_audio_enter_cb(self, &handle)) return;
    int errCode = error ? (int)error.code : 0;
    NSString *msg = error ? error.localizedDescription : @"ScreenCaptureKit audio stream stopped";
    goAudioOnError(handle, (char *)(msg.UTF8String ?: "audio stream stopped"), errCode);
    bh_audio_leave_cb(self);
}

@end

static void bh_audio_teardown(BHAudioCapturer *cap) {
    if (!cap) return;
    atomic_store(&cap->_stopped, true);
    atomic_store(&cap->_tearingDown, true);
    if (@available(macOS 13.0, *)) {
        SCStream *stream = cap.stream;
        if (stream) {
            NSError *rmErr = nil;
            [stream removeStreamOutput:cap type:SCStreamOutputTypeAudio error:&rmErr];
            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            [stream stopCaptureWithCompletionHandler:^(NSError * _Nullable error) {
                (void)error;
                dispatch_semaphore_signal(sem);
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC));
            cap.stream = nil;
        }
    }
    for (int i = 0; i < 1000 && atomic_load(&cap->_activeCallbacks) > 0; i++) {
        usleep(1000);
    }
    atomic_store(&cap->_goHandle, 0);
}

void *bh_audio_start(uintptr_t handle, uint32_t sampleRate, int channels, char **errOut) {
    if (@available(macOS 13.0, *)) {
        if (!CGPreflightScreenCaptureAccess()) {
            bh_audio_set_err(errOut, @"screen_recording_denied: macOS Screen Recording permission is required for system audio capture");
            return NULL;
        }
        __block SCShareableContent *content = nil;
        __block NSError *scErr = nil;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);
        [SCShareableContent getShareableContentExcludingDesktopWindows:NO
                                                  onScreenWindowsOnly:YES
                                                    completionHandler:^(SCShareableContent *shareableContent, NSError *error) {
            content = shareableContent;
            scErr = error;
            dispatch_semaphore_signal(sem);
        }];
        if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC)) != 0) {
            bh_audio_set_err(errOut, @"timed out listing ScreenCaptureKit displays for audio");
            return NULL;
        }
        if (scErr || !content || content.displays.count == 0) {
            bh_audio_set_err(errOut, scErr ? scErr.localizedDescription : @"no display available for audio capture");
            return NULL;
        }
        SCDisplay *targetDisplay = content.displays.firstObject;
        CGDirectDisplayID mainID = CGMainDisplayID();
        for (SCDisplay *d in content.displays) {
            if (d.displayID == mainID) {
                targetDisplay = d;
                break;
            }
        }
        BHAudioCapturer *cap = [[BHAudioCapturer alloc] init];
        atomic_init(&cap->_goHandle, handle);
        atomic_init(&cap->_stopped, false);
        atomic_init(&cap->_tearingDown, false);
        atomic_init(&cap->_activeCallbacks, 0);
        cap->_targetSampleRate = sampleRate > 0 ? sampleRate : 24000;
        cap->_targetChannels = channels > 0 ? channels : 1;
        cap.audioQueue = dispatch_queue_create("bothub.sck.audio", DISPATCH_QUEUE_SERIAL);

        SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:targetDisplay excludingWindows:@[]];
        SCStreamConfiguration *cfg = [[SCStreamConfiguration alloc] init];
        cfg.width = 2;
        cfg.height = 2;
        cfg.minimumFrameInterval = CMTimeMake(1, 1);
        cfg.capturesAudio = YES;
        cfg.excludesCurrentProcessAudio = YES;
        cfg.sampleRate = (NSInteger)cap->_targetSampleRate;
        cfg.channelCount = (NSInteger)cap->_targetChannels;

        NSError *addErr = nil;
        SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:cfg delegate:cap];
        if (![stream addStreamOutput:cap type:SCStreamOutputTypeAudio sampleHandlerQueue:cap.audioQueue error:&addErr]) {
            bh_audio_teardown(cap);
            bh_audio_set_err(errOut, addErr ? addErr.localizedDescription : @"SCStream addStreamOutput(audio) failed");
            return NULL;
        }
        cap.stream = stream;

        __block NSError *startErr = nil;
        dispatch_semaphore_t startSem = dispatch_semaphore_create(0);
        [stream startCaptureWithCompletionHandler:^(NSError *error) {
            startErr = error;
            dispatch_semaphore_signal(startSem);
        }];
        if (dispatch_semaphore_wait(startSem, dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC)) != 0 || startErr != nil) {
            bh_audio_teardown(cap);
            bh_audio_set_err(errOut, startErr ? startErr.localizedDescription : @"SCStream audio startCapture timeout");
            return NULL;
        }
        return (void *)CFBridgingRetain(cap);
    } else {
        bh_audio_set_err(errOut, @"macOS 13.0+ is required for ScreenCaptureKit audio");
        return NULL;
    }
}

void bh_audio_stop(void *ctx) {
    if (!ctx) return;
    @autoreleasepool {
        BHAudioCapturer *cap = (BHAudioCapturer *)CFBridgingRelease(ctx);
        bh_audio_teardown(cap);
    }
}
