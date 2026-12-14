//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>
#include <string.h>
#include "ax_darwin.h"

extern AXError _AXUIElementGetWindow(AXUIElementRef element, CGWindowID *out) __attribute__((weak_import));

static void bh_ax_set_err(char **err_out, NSString *msg) {
    if (!err_out || !msg) return;
    const char *utf8 = [msg UTF8String];
    if (utf8) {
        *err_out = strdup(utf8);
    }
}

static char *bh_ax_json_strdup(id obj, char **err_out) {
    NSError *err = nil;
    NSData *data = [NSJSONSerialization dataWithJSONObject:obj options:0 error:&err];
    if (!data) {
        bh_ax_set_err(err_out, err ? err.localizedDescription : @"json serialization failed");
        return NULL;
    }
    char *out = (char *)malloc(data.length + 1);
    if (!out) {
        bh_ax_set_err(err_out, @"out of memory");
        return NULL;
    }
    memcpy(out, data.bytes, data.length);
    out[data.length] = '\0';
    return out;
}

static NSString *bh_ax_copy_string_attr(AXUIElementRef el, CFStringRef attr) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(el, attr, &val) != kAXErrorSuccess || !val) {
        return nil;
    }
    NSString *res = nil;
    if (CFGetTypeID(val) == CFStringGetTypeID()) {
        res = [(__bridge NSString *)val copy];
    } else if (CFGetTypeID(val) == CFNumberGetTypeID()) {
        res = [(__bridge NSNumber *)val stringValue];
    } else if (CFGetTypeID(val) == CFBooleanGetTypeID()) {
        res = CFBooleanGetValue((CFBooleanRef)val) ? @"true" : @"false";
    }
    CFRelease(val);
    return res;
}

static BOOL bh_ax_copy_bool_attr(AXUIElementRef el, CFStringRef attr, BOOL fallback) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(el, attr, &val) != kAXErrorSuccess || !val) {
        return fallback;
    }
    BOOL res = fallback;
    if (CFGetTypeID(val) == CFBooleanGetTypeID()) {
        res = CFBooleanGetValue((CFBooleanRef)val) ? YES : NO;
    }
    CFRelease(val);
    return res;
}

static BOOL bh_ax_copy_frame(AXUIElementRef el, CGRect *rectOut) {
    CFTypeRef posVal = NULL, sizeVal = NULL;
    if (AXUIElementCopyAttributeValue(el, kAXPositionAttribute, &posVal) != kAXErrorSuccess || !posVal) {
        return NO;
    }
    if (AXUIElementCopyAttributeValue(el, kAXSizeAttribute, &sizeVal) != kAXErrorSuccess || !sizeVal) {
        CFRelease(posVal);
        return NO;
    }
    CGPoint pt = CGPointZero;
    CGSize sz = CGSizeZero;
    BOOL ok1 = (CFGetTypeID(posVal) == AXValueGetTypeID()) && AXValueGetValue((AXValueRef)posVal, kAXValueCGPointType, &pt);
    BOOL ok2 = (CFGetTypeID(sizeVal) == AXValueGetTypeID()) && AXValueGetValue((AXValueRef)sizeVal, kAXValueCGSizeType, &sz);
    CFRelease(posVal);
    CFRelease(sizeVal);
    if (!ok1 || !ok2) return NO;
    if (rectOut) *rectOut = CGRectMake(pt.x, pt.y, sz.width, sz.height);
    return YES;
}

static NSRunningApplication *bh_ax_find_app(NSString *query, int32_t pid) {
    NSArray<NSRunningApplication *> *apps = [[NSWorkspace sharedWorkspace] runningApplications];
    if (pid > 0) {
        for (NSRunningApplication *app in apps) {
            if (app.processIdentifier == pid) return app;
        }
        return nil;
    }
    if (!query || query.length == 0) {
        return [[NSWorkspace sharedWorkspace] frontmostApplication];
    }
    NSString *lower = [query lowercaseString];
    NSRunningApplication *partial = nil;
    for (NSRunningApplication *app in apps) {
        NSString *name = app.localizedName ?: @"";
        NSString *bid = app.bundleIdentifier ?: @"";
        if ([name.lowercaseString isEqualToString:lower] || [bid.lowercaseString isEqualToString:lower]) {
            return app;
        }
        if (!partial && ([name.lowercaseString containsString:lower] || [bid.lowercaseString containsString:lower])) {
            partial = app;
        }
    }
    return partial;
}

int bh_ax_is_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

char *bh_ax_list_apps_json(char **err_out) {
    @autoreleasepool {
        NSMutableArray *list = [NSMutableArray array];
        NSArray<NSRunningApplication *> *apps = [[NSWorkspace sharedWorkspace] runningApplications];
        for (NSRunningApplication *app in apps) {
            if (app.activationPolicy != NSApplicationActivationPolicyRegular) continue;
            NSMutableDictionary *d = [NSMutableDictionary dictionary];
            d[@"pid"] = @(app.processIdentifier);
            d[@"name"] = app.localizedName ?: @"";
            if (app.bundleIdentifier) d[@"bundleId"] = app.bundleIdentifier;
            if (app.active) d[@"active"] = @YES;
            [list addObject:d];
        }
        return bh_ax_json_strdup(list, err_out);
    }
}

char *bh_ax_list_windows_json(const char *app_name, char **err_out) {
    @autoreleasepool {
        NSString *filter = (app_name && app_name[0]) ? [[NSString stringWithUTF8String:app_name] lowercaseString] : nil;
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
        if (!list) {
            return bh_ax_json_strdup(@[], err_out);
        }
        NSArray *arr = (__bridge_transfer NSArray *)list;
        NSMutableArray *out = [NSMutableArray array];
        for (NSDictionary *info in arr) {
            NSNumber *layer = info[(id)kCGWindowLayer];
            if (!layer || [layer intValue] != 0) continue;
            NSString *owner = info[(id)kCGWindowOwnerName] ?: @"";
            if (filter && ![owner.lowercaseString containsString:filter]) continue;
            CGRect bounds = CGRectZero;
            NSDictionary *boundsDict = info[(id)kCGWindowBounds];
            if (boundsDict) {
                CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &bounds);
            }
            if (bounds.size.width < 10 || bounds.size.height < 10) continue;
            uint32_t wid = [info[(id)kCGWindowNumber] unsignedIntValue];
            int32_t pid = [info[(id)kCGWindowOwnerPID] intValue];
            NSString *title = info[(id)kCGWindowName] ?: @"";
            [out addObject:@{
                @"id": [NSString stringWithFormat:@"w-%u", wid],
                @"windowId": @(wid),
                @"pid": @(pid),
                @"app": owner,
                @"title": title,
                @"x": @(bounds.origin.x),
                @"y": @(bounds.origin.y),
                @"width": @(bounds.size.width),
                @"height": @(bounds.size.height),
            }];
        }
        return bh_ax_json_strdup(out, err_out);
    }
}

static NSMutableDictionary *bh_ax_walk_node(AXUIElementRef el, NSArray<NSNumber *> *path, int depth, int maxDepth, int *visited, int maxNodes) {
    if (!el || depth > maxDepth || *visited >= maxNodes) {
        return nil;
    }
    (*visited)++;

    NSMutableDictionary *node = [NSMutableDictionary dictionary];
    node[@"path"] = path;

    NSString *role = bh_ax_copy_string_attr(el, kAXRoleAttribute) ?: @"AXUnknown";
    node[@"role"] = role;
    NSString *subrole = bh_ax_copy_string_attr(el, kAXSubroleAttribute);
    if (subrole.length > 0) node[@"subrole"] = subrole;

    NSString *title = bh_ax_copy_string_attr(el, kAXTitleAttribute);
    if (title.length > 0) node[@"title"] = title;

    NSString *desc = bh_ax_copy_string_attr(el, kAXDescriptionAttribute);
    if (desc.length == 0) desc = bh_ax_copy_string_attr(el, kAXHelpAttribute);
    if (desc.length > 0) node[@"description"] = desc;

    NSString *val = bh_ax_copy_string_attr(el, kAXValueAttribute);
    if (val.length > 0) {
        if (val.length > 256) val = [val substringToIndex:256];
        node[@"value"] = val;
    }

    node[@"enabled"] = @(bh_ax_copy_bool_attr(el, kAXEnabledAttribute, YES));
    if (bh_ax_copy_bool_attr(el, kAXFocusedAttribute, NO)) {
        node[@"focused"] = @YES;
    }

    CFArrayRef actionsRef = NULL;
    if (AXUIElementCopyActionNames(el, &actionsRef) == kAXErrorSuccess && actionsRef) {
        NSArray *actions = (__bridge_transfer NSArray *)actionsRef;
        if (actions.count > 0) node[@"actions"] = actions;
    }

    CGRect frame = CGRectZero;
    if (bh_ax_copy_frame(el, &frame)) {
        node[@"x"] = @(frame.origin.x);
        node[@"y"] = @(frame.origin.y);
        node[@"width"] = @(frame.size.width);
        node[@"height"] = @(frame.size.height);
    }

    if (depth < maxDepth && *visited < maxNodes) {
        CFTypeRef childrenRef = NULL;
        if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &childrenRef) == kAXErrorSuccess && childrenRef) {
            if (CFGetTypeID(childrenRef) == CFArrayGetTypeID()) {
                CFArrayRef arr = (CFArrayRef)childrenRef;
                CFIndex count = CFArrayGetCount(arr);
                NSMutableArray *childrenOut = [NSMutableArray array];
                for (CFIndex i = 0; i < count && *visited < maxNodes; i++) {
                    AXUIElementRef child = (AXUIElementRef)CFArrayGetValueAtIndex(arr, i);
                    NSArray<NSNumber *> *childPath = [path arrayByAddingObject:@((int)i)];
                    NSMutableDictionary *childDict = bh_ax_walk_node(child, childPath, depth + 1, maxDepth, visited, maxNodes);
                    if (childDict) {
                        [childrenOut addObject:childDict];
                    }
                }
                if (childrenOut.count > 0) {
                    node[@"children"] = childrenOut;
                }
            }
            CFRelease(childrenRef);
        }
    }
    return node;
}

char *bh_ax_snapshot_json(const char *app_name, int32_t pid, uint32_t window_id, int max_depth, int max_nodes, char **err_out) {
    @autoreleasepool {
        if (!AXIsProcessTrusted()) {
            bh_ax_set_err(err_out, @"accessibility_denied: grant Accessibility permission to Pebble in System Settings -> Privacy & Security -> Accessibility");
            return NULL;
        }
        NSString *query = (app_name && app_name[0]) ? [NSString stringWithUTF8String:app_name] : nil;
        NSRunningApplication *app = bh_ax_find_app(query, pid);
        if (!app) {
            bh_ax_set_err(err_out, query ? [NSString stringWithFormat:@"application %@ not found", query] : @"no active application found");
            return NULL;
        }
        int32_t resolvedPID = app.processIdentifier;
        NSString *resolvedName = app.localizedName ?: (query ?: @"");

        AXUIElementRef appEl = AXUIElementCreateApplication(resolvedPID);
        if (!appEl) {
            bh_ax_set_err(err_out, @"failed to create AXUIElement for application");
            return NULL;
        }
        AXUIElementSetMessagingTimeout(appEl, 2.0f);

        // Pick a specific window if window_id was requested or use focused/first window.
        AXUIElementRef targetEl = appEl;
        BOOL releaseTarget = NO;
        uint32_t resolvedWID = window_id;
        NSArray<NSNumber *> *rootPath = @[];

        CFTypeRef windowsRef = NULL;
        if (AXUIElementCopyAttributeValue(appEl, kAXWindowsAttribute, &windowsRef) == kAXErrorSuccess && windowsRef) {
            if (CFGetTypeID(windowsRef) == CFArrayGetTypeID()) {
                CFArrayRef winArr = (CFArrayRef)windowsRef;
                CFIndex wCount = CFArrayGetCount(winArr);
                for (CFIndex i = 0; i < wCount; i++) {
                    AXUIElementRef w = (AXUIElementRef)CFArrayGetValueAtIndex(winArr, i);
                    CGWindowID wid = 0;
                    if (_AXUIElementGetWindow != NULL) {
                        _AXUIElementGetWindow(w, &wid);
                    }
                    if (window_id > 0) {
                        if (wid == window_id) {
                            targetEl = (AXUIElementRef)CFRetain(w);
                            releaseTarget = YES;
                            resolvedWID = wid;
                            // Encode window index as negative marker -1 - i? No: walk from appEl's kAXWindowsAttribute!
                            // To keep path traversal uniform from appEl, prefix with -1 - i when rooted at a window.
                            rootPath = @[@(-(int)i - 1)];
                            break;
                        }
                    } else if (i == 0) {
                        targetEl = (AXUIElementRef)CFRetain(w);
                        releaseTarget = YES;
                        resolvedWID = wid;
                        rootPath = @[@(-1)];
                        break;
                    }
                }
            }
            CFRelease(windowsRef);
        }

        if (max_depth <= 0) max_depth = 10;
        if (max_nodes <= 0) max_nodes = 400;
        int visited = 0;
        NSMutableDictionary *tree = bh_ax_walk_node(targetEl, rootPath, 0, max_depth, &visited, max_nodes);

        if (releaseTarget) CFRelease(targetEl);
        CFRelease(appEl);

        if (!tree) {
            bh_ax_set_err(err_out, @"failed to read accessibility tree");
            return NULL;
        }
        NSDictionary *envelope = @{
            @"app": resolvedName,
            @"pid": @(resolvedPID),
            @"windowId": @(resolvedWID),
            @"root": tree,
        };
        return bh_ax_json_strdup(envelope, err_out);
    }
}

static AXUIElementRef bh_ax_resolve_path(int32_t pid, const int32_t *path, int path_len, char **err_out) {
    if (!AXIsProcessTrusted()) {
        bh_ax_set_err(err_out, @"accessibility_denied: Accessibility permission not granted");
        return NULL;
    }
    AXUIElementRef cur = AXUIElementCreateApplication(pid);
    if (!cur) {
        bh_ax_set_err(err_out, @"failed to create AXUIElement for pid");
        return NULL;
    }
    AXUIElementSetMessagingTimeout(cur, 2.0f);

    for (int i = 0; i < path_len; i++) {
        int32_t idx = path[i];
        CFStringRef attr = kAXChildrenAttribute;
        if (idx < 0) {
            attr = kAXWindowsAttribute;
            idx = -idx - 1;
        }
        CFTypeRef arrRef = NULL;
        AXError axErr = AXUIElementCopyAttributeValue(cur, attr, &arrRef);
        CFRelease(cur);
        cur = NULL;
        if (axErr != kAXErrorSuccess || !arrRef || CFGetTypeID(arrRef) != CFArrayGetTypeID()) {
            if (arrRef) CFRelease(arrRef);
            bh_ax_set_err(err_out, @"element path is stale; run 'pebble gui snapshot' again");
            return NULL;
        }
        CFArrayRef arr = (CFArrayRef)arrRef;
        if (idx < 0 || idx >= CFArrayGetCount(arr)) {
            CFRelease(arrRef);
            bh_ax_set_err(err_out, @"element index out of bounds; run 'pebble gui snapshot' again");
            return NULL;
        }
        cur = (AXUIElementRef)CFRetain(CFArrayGetValueAtIndex(arr, idx));
        CFRelease(arrRef);
    }
    return cur;
}

int bh_ax_perform_action(int32_t pid, const int32_t *path, int path_len, const char *action_name, char **err_out) {
    @autoreleasepool {
        AXUIElementRef el = bh_ax_resolve_path(pid, path, path_len, err_out);
        if (!el) return 0;
        NSString *act = (action_name && action_name[0]) ? [NSString stringWithUTF8String:action_name] : @"AXPress";
        AXError err = AXUIElementPerformAction(el, (__bridge CFStringRef)act);
        CFRelease(el);
        if (err != kAXErrorSuccess) {
            bh_ax_set_err(err_out, [NSString stringWithFormat:@"AXUIElementPerformAction(%@) failed with code %d", act, (int)err]);
            return 0;
        }
        return 1;
    }
}

int bh_ax_set_value(int32_t pid, const int32_t *path, int path_len, const char *value, char **err_out) {
    @autoreleasepool {
        AXUIElementRef el = bh_ax_resolve_path(pid, path, path_len, err_out);
        if (!el) return 0;
        NSString *val = value ? [NSString stringWithUTF8String:value] : @"";
        AXError err = AXUIElementSetAttributeValue(el, kAXValueAttribute, (__bridge CFStringRef)val);
        CFRelease(el);
        if (err != kAXErrorSuccess) {
            bh_ax_set_err(err_out, [NSString stringWithFormat:@"AXUIElementSetAttributeValue(AXValue) failed with code %d", (int)err]);
            return 0;
        }
        return 1;
    }
}

int bh_ax_focus_element(int32_t pid, const int32_t *path, int path_len, char **err_out) {
    @autoreleasepool {
        AXUIElementRef el = bh_ax_resolve_path(pid, path, path_len, err_out);
        if (!el) return 0;
        AXError err = AXUIElementSetAttributeValue(el, kAXFocusedAttribute, kCFBooleanTrue);
        CFRelease(el);
        if (err != kAXErrorSuccess) {
            bh_ax_set_err(err_out, [NSString stringWithFormat:@"AXUIElementSetAttributeValue(AXFocused) failed with code %d", (int)err]);
            return 0;
        }
        return 1;
    }
}

int bh_ax_click_point(double x, double y, int click_count, char **err_out) {
    if (click_count <= 0) click_count = 1;
    CGPoint pt = CGPointMake(x, y);
    CGEventRef move = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (!move) {
        bh_ax_set_err(err_out, @"failed to create mouse move CGEvent");
        return 0;
    }
    CGEventPost(kCGHIDEventTap, move);
    CFRelease(move);

    for (int i = 1; i <= click_count; i++) {
        CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, pt, kCGMouseButtonLeft);
        CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, pt, kCGMouseButtonLeft);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            bh_ax_set_err(err_out, @"failed to create mouse click CGEvent");
            return 0;
        }
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, i);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, i);
        CGEventPost(kCGHIDEventTap, down);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(down);
        CFRelease(up);
    }
    return 1;
}

int bh_ax_type_text(const char *utf8_text, char **err_out) {
    @autoreleasepool {
        if (!utf8_text || !utf8_text[0]) return 1;
        NSString *str = [NSString stringWithUTF8String:utf8_text];
        if (!str) {
            bh_ax_set_err(err_out, @"invalid UTF-8 text");
            return 0;
        }
        NSUInteger len = str.length;
        for (NSUInteger i = 0; i < len; i++) {
            UniChar ch = [str characterAtIndex:i];
            CGEventRef down = CGEventCreateKeyboardEvent(NULL, 0, true);
            CGEventRef up = CGEventCreateKeyboardEvent(NULL, 0, false);
            if (!down || !up) {
                if (down) CFRelease(down);
                if (up) CFRelease(up);
                bh_ax_set_err(err_out, @"failed to create keyboard CGEvent");
                return 0;
            }
            CGEventKeyboardSetUnicodeString(down, 1, &ch);
            CGEventKeyboardSetUnicodeString(up, 1, &ch);
            CGEventPost(kCGHIDEventTap, down);
            CGEventPost(kCGHIDEventTap, up);
            CFRelease(down);
            CFRelease(up);
        }
        return 1;
    }
}

int bh_ax_press_key(uint16_t keycode, uint64_t flags, char **err_out) {
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        bh_ax_set_err(err_out, @"failed to create key press CGEvent");
        return 0;
    }
    if (flags != 0) {
        CGEventSetFlags(down, (CGEventFlags)flags);
        CGEventSetFlags(up, (CGEventFlags)flags);
    }
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    return 1;
}

int bh_ax_scroll_point(double x, double y, int32_t dx, int32_t dy, char **err_out) {
    CGPoint pt = CGPointMake(x, y);
    CGEventRef move = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (move) {
        CGEventPost(kCGHIDEventTap, move);
        CFRelease(move);
    }
    CGEventRef scroll = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 2, -dy, -dx);
    if (!scroll) {
        bh_ax_set_err(err_out, @"failed to create scroll CGEvent");
        return 0;
    }
    CGEventPost(kCGHIDEventTap, scroll);
    CFRelease(scroll);
    return 1;
}

int bh_ax_close_app(const char *app_name, char **err_out) {
    @autoreleasepool {
        NSString *query = (app_name && app_name[0]) ? [NSString stringWithUTF8String:app_name] : nil;
        NSRunningApplication *app = bh_ax_find_app(query, 0);
        if (!app) {
            return 1; // Already closed.
        }
        if (![app terminate]) {
            bh_ax_set_err(err_out, [NSString stringWithFormat:@"failed to terminate application %@", query ?: @""]);
            return 0;
        }
        return 1;
    }
}
