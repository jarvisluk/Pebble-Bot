//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "virtual_darwin.h"
extern AXError _AXUIElementGetWindow(AXUIElementRef element, CGWindowID *identifier) __attribute__((weak_import));
@interface BHCGVirtualDisplayMode : NSObject
@property (readonly, nonatomic) unsigned int width;
@property (readonly, nonatomic) unsigned int height;
@property (readonly, nonatomic) double refreshRate;
- (instancetype)initWithWidth:(unsigned int)width height:(unsigned int)height refreshRate:(double)refreshRate;
@end
@interface BHCGVirtualDisplaySettings : NSObject
@property (retain, nonatomic) NSArray *modes;
@property (nonatomic) unsigned int hiDPI;
@end
@interface BHCGVirtualDisplayDescriptor : NSObject
@property (retain, nonatomic) dispatch_queue_t queue;
@property (retain, nonatomic) dispatch_queue_t dispatchQueue;
@property (retain, nonatomic) NSString *name;
@property (nonatomic) unsigned int maxPixelsWide;
@property (nonatomic) unsigned int maxPixelsHigh;
@property (nonatomic) CGSize sizeInMillimeters;
@property (nonatomic) unsigned int serialNum;
@property (nonatomic) unsigned int productID;
@property (nonatomic) unsigned int vendorID;
@property (nonatomic) CGPoint redPrimary;
@property (nonatomic) CGPoint greenPrimary;
@property (nonatomic) CGPoint bluePrimary;
@property (nonatomic) CGPoint whitePoint;
@property (copy, nonatomic) void (^terminationHandler)(id, id);
@end
@interface BHCGVirtualDisplay : NSObject
@property (readonly, nonatomic) CGDirectDisplayID displayID;
- (instancetype)initWithDescriptor:(id)descriptor;
- (BOOL)applySettings:(id)settings;
@end
static void bh_vd_set_err(char **errOut, NSString *msg) {
    if (!errOut) return;
    const char *utf8 = msg ? msg.UTF8String : "unknown virtual display error";
    *errOut = strdup(utf8 ? utf8 : "unknown virtual display error");
}
static void bh_copy_cstr(char *dst, size_t dstSize, NSString *src) {
    if (!dst || dstSize == 0) return;
    dst[0] = '\0';
    if (!src) return;
    const char *utf8 = src.UTF8String;
    if (!utf8) return;
    strncpy(dst, utf8, dstSize - 1);
    dst[dstSize - 1] = '\0';
}
int bh_vdisplay_supported(void) {
    @autoreleasepool {
        if (!NSClassFromString(@"CGVirtualDisplay")) return 0;
        if (!NSClassFromString(@"CGVirtualDisplayDescriptor")) return 0;
        if (!NSClassFromString(@"CGVirtualDisplaySettings")) return 0;
        if (!NSClassFromString(@"CGVirtualDisplayMode")) return 0;
        return 1;
    }
}
void *bh_vdisplay_create(const char *name, int width, int height, int hiDPI, uint32_t *outDisplayID, char **errOut) {
    @autoreleasepool {
        Class displayCls = NSClassFromString(@"CGVirtualDisplay");
        Class descCls = NSClassFromString(@"CGVirtualDisplayDescriptor");
        Class settingsCls = NSClassFromString(@"CGVirtualDisplaySettings");
        Class modeCls = NSClassFromString(@"CGVirtualDisplayMode");
        if (!displayCls || !descCls || !settingsCls || !modeCls) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay private API is unavailable on this macOS version");
            return NULL;
        }
        if (width < 640) width = 1440;
        if (height < 480) height = 900;
        unsigned int scale = hiDPI ? 2u : 1u;
        NSString *displayName = (name && name[0] != '\0')
            ? [NSString stringWithUTF8String:name]
            : @"Pebble Virtual Display";
        BHCGVirtualDisplayDescriptor *desc = [[descCls alloc] init];
        dispatch_queue_t q = dispatch_queue_create("ai.pebble.virtual-display", DISPATCH_QUEUE_SERIAL);
        if ([desc respondsToSelector:@selector(setDispatchQueue:)]) {
            desc.dispatchQueue = q;
        } else if ([desc respondsToSelector:@selector(setQueue:)]) {
            desc.queue = q;
        }
        desc.name = displayName;
        desc.maxPixelsWide = (unsigned int)width * scale;
        desc.maxPixelsHigh = (unsigned int)height * scale;
        desc.sizeInMillimeters = CGSizeMake((double)width * 0.25, (double)height * 0.25);
        desc.productID = 0x1234;
        desc.vendorID = 0x3456;
        desc.serialNum = (unsigned int)arc4random();
        if ([desc respondsToSelector:@selector(setRedPrimary:)]) {
            desc.redPrimary = CGPointMake(0.6400, 0.3300);
            desc.greenPrimary = CGPointMake(0.3000, 0.6000);
            desc.bluePrimary = CGPointMake(0.1500, 0.0600);
            desc.whitePoint = CGPointMake(0.3127, 0.3290);
        }
        BHCGVirtualDisplay *display = [(BHCGVirtualDisplay *)[displayCls alloc] initWithDescriptor:desc];
        if (!display) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay initWithDescriptor returned nil");
            return NULL;
        }
        BHCGVirtualDisplayMode *mode = [(BHCGVirtualDisplayMode *)[modeCls alloc]
            initWithWidth:(unsigned int)width
                   height:(unsigned int)height
              refreshRate:60.0];
        BHCGVirtualDisplaySettings *settings = [[settingsCls alloc] init];
        settings.hiDPI = hiDPI ? 1u : 0u;
        settings.modes = mode ? @[mode] : @[];
        if (![display applySettings:settings]) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay applySettings failed");
            return NULL;
        }
        CGDirectDisplayID did = display.displayID;
        if (did == kCGNullDirectDisplay) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay returned null displayID");
            return NULL;
        }
        for (int i = 0; i < 30; i++) {
            CGRect b = CGDisplayBounds(did);
            if (b.size.width > 0 && b.size.height > 0) {
                break;
            }
            usleep(50000);
        }
        if (outDisplayID) {
            *outDisplayID = (uint32_t)did;
        }
        return (void *)CFBridgingRetain(display);
    }
}
int bh_vdisplay_resize(void *handle, int width, int height, int hiDPI, char **errOut) {
    if (!handle) {
        bh_vd_set_err(errOut, @"virtual display handle is nil");
        return 0;
    }
    @autoreleasepool {
        Class settingsCls = NSClassFromString(@"CGVirtualDisplaySettings");
        Class modeCls = NSClassFromString(@"CGVirtualDisplayMode");
        if (!settingsCls || !modeCls) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay private API is unavailable");
            return 0;
        }
        if (width < 640) width = 640;
        if (height < 480) height = 480;
        if (width > 7680) width = 7680;
        if (height > 4320) height = 4320;
        BHCGVirtualDisplay *display = (__bridge BHCGVirtualDisplay *)handle;
        BHCGVirtualDisplayMode *mode = [(BHCGVirtualDisplayMode *)[modeCls alloc]
            initWithWidth:(unsigned int)width
                   height:(unsigned int)height
              refreshRate:60.0];
        BHCGVirtualDisplaySettings *settings = [[settingsCls alloc] init];
        settings.hiDPI = hiDPI ? 1u : 0u;
        settings.modes = mode ? @[mode] : @[];
        if (![display applySettings:settings]) {
            bh_vd_set_err(errOut, @"CGVirtualDisplay applySettings resize failed");
            return 0;
        }
        return 1;
    }
}
void bh_vdisplay_destroy(void *handle) {
    if (!handle) return;
    @autoreleasepool {
        id obj = (id)CFBridgingRelease(handle);
        (void)obj;
    }
}
int bh_vdisplay_bounds(uint32_t displayID, double *x, double *y, double *w, double *h, int *pw, int *ph) {
    if (displayID == 0) return 0;
    CGDirectDisplayID did = (CGDirectDisplayID)displayID;
    CGRect r = CGDisplayBounds(did);
    size_t pixW = CGDisplayPixelsWide(did);
    size_t pixH = CGDisplayPixelsHigh(did);
    if (r.size.width <= 0 || r.size.height <= 0 || pixW == 0 || pixH == 0) {
        return 0;
    }
    if (x) *x = (double)r.origin.x;
    if (y) *y = (double)r.origin.y;
    if (w) *w = (double)r.size.width;
    if (h) *h = (double)r.size.height;
    if (pw) *pw = (int)pixW;
    if (ph) *ph = (int)pixH;
    return 1;
}
int bh_vdisplay_has_windows(uint32_t displayID) {
    if (displayID == 0) return 0;
    @autoreleasepool {
        CGRect dBounds = CGDisplayBounds((CGDirectDisplayID)displayID);
        if (dBounds.size.width <= 0 || dBounds.size.height <= 0) {
            return 0;
        }
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (!list) return 0;
        int found = 0;
        NSArray *windows = (__bridge NSArray *)list;
        for (NSDictionary *info in windows) {
            NSNumber *layer = info[(id)kCGWindowLayer];
            if (layer && layer.intValue != 0) continue;
            NSDictionary *boundsDict = info[(id)kCGWindowBounds];
            CGRect wb = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &wb)) {
                continue;
            }
            if (wb.size.width < 10 || wb.size.height < 10) continue;
            CGPoint center = CGPointMake(CGRectGetMidX(wb), CGRectGetMidY(wb));
            if (CGRectContainsPoint(dBounds, center)) {
                found = 1;
                break;
            }
        }
        CFRelease(list);
        return found;
    }
}
static BOOL bh_ax_get_point(AXUIElementRef elem, CFStringRef attr, CGPoint *outPt) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, attr, &val) != kAXErrorSuccess || !val) {
        return NO;
    }
    BOOL ok = (CFGetTypeID(val) == AXValueGetTypeID()) &&
              AXValueGetValue((AXValueRef)val, kAXValueCGPointType, outPt);
    CFRelease(val);
    return ok;
}
static BOOL bh_ax_get_size(AXUIElementRef elem, CFStringRef attr, CGSize *outSz) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, attr, &val) != kAXErrorSuccess || !val) {
        return NO;
    }
    BOOL ok = (CFGetTypeID(val) == AXValueGetTypeID()) &&
              AXValueGetValue((AXValueRef)val, kAXValueCGSizeType, outSz);
    CFRelease(val);
    return ok;
}
static AXError bh_ax_set_point(AXUIElementRef elem, CFStringRef attr, CGPoint pt) {
    AXValueRef val = AXValueCreate(kAXValueCGPointType, &pt);
    if (!val) return kAXErrorFailure;
    AXError err = AXUIElementSetAttributeValue(elem, attr, val);
    CFRelease(val);
    return err;
}
static AXError bh_ax_set_size(AXUIElementRef elem, CFStringRef attr, CGSize sz) {
    AXValueRef val = AXValueCreate(kAXValueCGSizeType, &sz);
    if (!val) return kAXErrorFailure;
    AXError err = AXUIElementSetAttributeValue(elem, attr, val);
    CFRelease(val);
    return err;
}
static uint32_t bh_ax_window_id(AXUIElementRef elem) {
    if (_AXUIElementGetWindow != NULL) {
        CGWindowID wid = 0;
        if (_AXUIElementGetWindow(elem, &wid) == kAXErrorSuccess) {
            return (uint32_t)wid;
        }
    }
    return 0;
}
static NSString *bh_ax_string_attr(AXUIElementRef elem, CFStringRef attr) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, attr, &val) != kAXErrorSuccess || !val) {
        return nil;
    }
    NSString *res = nil;
    if (CFGetTypeID(val) == CFStringGetTypeID()) {
        res = [(__bridge NSString *)val copy];
    }
    CFRelease(val);
    return res;
}
static pid_t bh_find_pid_for_app_or_window(NSString *appName, uint32_t targetWindowID, NSString **outResolvedAppName) {
    if (targetWindowID > 0) {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
        if (list) {
            NSArray *windows = (__bridge NSArray *)list;
            for (NSDictionary *info in windows) {
                NSNumber *num = info[(id)kCGWindowNumber];
                if (num && num.unsignedIntValue == targetWindowID) {
                    NSNumber *pidNum = info[(id)kCGWindowOwnerPID];
                    NSString *owner = info[(id)kCGWindowOwnerName];
                    if (outResolvedAppName && owner) *outResolvedAppName = [owner copy];
                    pid_t found = pidNum ? (pid_t)pidNum.intValue : 0;
                    CFRelease(list);
                    return found;
                }
            }
            CFRelease(list);
        }
    }
    if (appName.length == 0) return 0;
    NSString *needle = appName.lowercaseString;
    NSArray<NSRunningApplication *> *apps = [NSWorkspace sharedWorkspace].runningApplications;
    for (NSRunningApplication *app in apps) {
        if (app.terminated) continue;
        NSString *loc = app.localizedName.lowercaseString;
        NSString *bid = app.bundleIdentifier.lowercaseString;
        NSString *exe = app.executableURL.lastPathComponent.lowercaseString;
        if ((loc && [loc isEqualToString:needle]) ||
            (bid && [bid isEqualToString:needle]) ||
            (exe && [exe isEqualToString:needle])) {
            if (outResolvedAppName) *outResolvedAppName = app.localizedName ?: appName;
            return app.processIdentifier;
        }
    }
    for (NSRunningApplication *app in apps) {
        if (app.terminated) continue;
        NSString *loc = app.localizedName.lowercaseString;
        NSString *bid = app.bundleIdentifier.lowercaseString;
        if ((loc && [loc containsString:needle]) ||
            (bid && [bid containsString:needle])) {
            if (outResolvedAppName) *outResolvedAppName = app.localizedName ?: appName;
            return app.processIdentifier;
        }
    }
    return 0;
}
static AXUIElementRef bh_select_ax_window(AXUIElementRef appElem, uint32_t targetWindowID) {
    CFTypeRef windowsVal = NULL;
    if (AXUIElementCopyAttributeValue(appElem, kAXWindowsAttribute, &windowsVal) != kAXErrorSuccess || !windowsVal) {
        return NULL;
    }
    if (CFGetTypeID(windowsVal) != CFArrayGetTypeID()) {
        CFRelease(windowsVal);
        return NULL;
    }
    CFArrayRef arr = (CFArrayRef)windowsVal;
    CFIndex count = CFArrayGetCount(arr);
    AXUIElementRef chosen = NULL;
    if (targetWindowID > 0) {
        for (CFIndex i = 0; i < count; i++) {
            AXUIElementRef w = (AXUIElementRef)CFArrayGetValueAtIndex(arr, i);
            if (bh_ax_window_id(w) == targetWindowID) {
                chosen = (AXUIElementRef)CFRetain(w);
                break;
            }
        }
    }
    if (!chosen) {
        for (CFIndex i = 0; i < count; i++) {
            AXUIElementRef w = (AXUIElementRef)CFArrayGetValueAtIndex(arr, i);
            NSString *subrole = bh_ax_string_attr(w, kAXSubroleAttribute);
            CGSize sz = CGSizeZero;
            if (bh_ax_get_size(w, kAXSizeAttribute, &sz) && sz.width >= 50 && sz.height >= 50) {
                if ([subrole isEqualToString:(NSString *)kAXStandardWindowSubrole]) {
                    chosen = (AXUIElementRef)CFRetain(w);
                    break;
                }
            }
        }
    }
    if (!chosen && count > 0) {
        AXUIElementRef first = (AXUIElementRef)CFArrayGetValueAtIndex(arr, 0);
        chosen = (AXUIElementRef)CFRetain(first);
    }
    CFRelease(windowsVal);
    return chosen;
}
int bh_window_borrow_to_display(
    const char *appName,
    uint32_t targetWindowID,
    uint32_t displayID,
    BHBorrowedWindow *outInfo,
    char **errOut
) {
    @autoreleasepool {
        if (!AXIsProcessTrusted()) {
            bh_vd_set_err(errOut, @"accessibility_denied: macOS Accessibility permission is required to move windows");
            return 0;
        }
        CGRect dBounds = CGDisplayBounds((CGDirectDisplayID)displayID);
        if (dBounds.size.width <= 0 || dBounds.size.height <= 0) {
            bh_vd_set_err(errOut, @"virtual display is not active");
            return 0;
        }
        NSString *nsApp = (appName && appName[0] != '\0') ? [NSString stringWithUTF8String:appName] : @"";
        NSString *resolvedApp = nsApp;
        pid_t pid = bh_find_pid_for_app_or_window(nsApp, targetWindowID, &resolvedApp);
        if (pid <= 0) {
            bh_vd_set_err(errOut, [NSString stringWithFormat:@"application %@ is not running", nsApp.length > 0 ? nsApp : @"(unknown)"]);
            return 0;
        }
        AXUIElementRef appElem = AXUIElementCreateApplication(pid);
        if (!appElem) {
            bh_vd_set_err(errOut, @"failed to create AXUIElement for target application");
            return 0;
        }
        AXUIElementRef winElem = bh_select_ax_window(appElem, targetWindowID);
        if (!winElem) {
            CFRelease(appElem);
            bh_vd_set_err(errOut, [NSString stringWithFormat:@"no movable window found for %@", resolvedApp ?: nsApp]);
            return 0;
        }
        CGPoint origPos = CGPointZero;
        CGSize origSz = CGSizeZero;
        if (!bh_ax_get_point(winElem, kAXPositionAttribute, &origPos) ||
            !bh_ax_get_size(winElem, kAXSizeAttribute, &origSz)) {
            CFRelease(winElem);
            CFRelease(appElem);
            bh_vd_set_err(errOut, @"failed to read window position or size via Accessibility API");
            return 0;
        }
        double margin = 24.0;
        double maxW = fmax(200.0, dBounds.size.width - margin * 2.0);
        double maxH = fmax(200.0, dBounds.size.height - margin * 2.0);
        CGSize targetSz = origSz;
        BOOL needResize = NO;
        if (targetSz.width > maxW) {
            targetSz.width = maxW;
            needResize = YES;
        }
        if (targetSz.height > maxH) {
            targetSz.height = maxH;
            needResize = YES;
        }
        CGPoint targetPos = CGPointMake(
            dBounds.origin.x + floor((dBounds.size.width - targetSz.width) / 2.0),
            dBounds.origin.y + floor((dBounds.size.height - targetSz.height) / 2.0)
        );
        AXError posErr = bh_ax_set_point(winElem, kAXPositionAttribute, targetPos);
        if (needResize) {
            bh_ax_set_size(winElem, kAXSizeAttribute, targetSz);
        }
        if (posErr == kAXErrorSuccess) {
            bh_ax_set_point(winElem, kAXPositionAttribute, targetPos);
        } else {
            posErr = bh_ax_set_point(winElem, kAXPositionAttribute, targetPos);
        }
        if (posErr != kAXErrorSuccess) {
            CFRelease(winElem);
            CFRelease(appElem);
            bh_vd_set_err(errOut, [NSString stringWithFormat:@"AXUIElementSetAttributeValue(position) failed: %d", (int)posErr]);
            return 0;
        }
        CGPoint actualPos = targetPos;
        CGSize actualSz = targetSz;
        bh_ax_get_point(winElem, kAXPositionAttribute, &actualPos);
        bh_ax_get_size(winElem, kAXSizeAttribute, &actualSz);
        uint32_t actualWID = bh_ax_window_id(winElem);
        if (actualWID == 0) actualWID = targetWindowID;
        NSString *title = bh_ax_string_attr(winElem, kAXTitleAttribute);
        if (outInfo) {
            memset(outInfo, 0, sizeof(*outInfo));
            outInfo->pid = (int32_t)pid;
            outInfo->window_id = actualWID;
            bh_copy_cstr(outInfo->app_name, sizeof(outInfo->app_name), resolvedApp ?: nsApp);
            bh_copy_cstr(outInfo->title, sizeof(outInfo->title), title);
            outInfo->orig_x = origPos.x;
            outInfo->orig_y = origPos.y;
            outInfo->orig_w = origSz.width;
            outInfo->orig_h = origSz.height;
            outInfo->new_x = actualPos.x;
            outInfo->new_y = actualPos.y;
            outInfo->new_w = actualSz.width;
            outInfo->new_h = actualSz.height;
        }
        CFRelease(winElem);
        CFRelease(appElem);
        return 1;
    }
}
int bh_window_restore(
    int32_t pid,
    uint32_t windowID,
    double origX,
    double origY,
    double origW,
    double origH,
    char **errOut
) {
    @autoreleasepool {
        if (!AXIsProcessTrusted()) {
            bh_vd_set_err(errOut, @"accessibility_denied: macOS Accessibility permission is required to restore windows");
            return 0;
        }
        if (pid <= 0) {
            bh_vd_set_err(errOut, @"invalid pid for window restore");
            return 0;
        }
        AXUIElementRef appElem = AXUIElementCreateApplication((pid_t)pid);
        if (!appElem) {
            bh_vd_set_err(errOut, @"failed to create AXUIElement for target application");
            return 0;
        }
        AXUIElementRef winElem = bh_select_ax_window(appElem, windowID);
        if (!winElem) {
            CFRelease(appElem);
            return 1;
        }
        CGPoint pos = CGPointMake(origX, origY);
        CGSize sz = CGSizeMake(origW, origH);
        AXError posErr = bh_ax_set_point(winElem, kAXPositionAttribute, pos);
        if (origW > 0 && origH > 0) {
            bh_ax_set_size(winElem, kAXSizeAttribute, sz);
        }
        bh_ax_set_point(winElem, kAXPositionAttribute, pos);
        CFRelease(winElem);
        CFRelease(appElem);
        if (posErr != kAXErrorSuccess) {
            bh_vd_set_err(errOut, [NSString stringWithFormat:@"failed to restore window position: %d", (int)posErr]);
            return 0;
        }
        return 1;
    }
}
