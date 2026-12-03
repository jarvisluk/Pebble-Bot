//go:build darwin && cgo

#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreFoundation/CoreFoundation.h>
#include "input_darwin.h"

int bh_input_accessibility_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

int bh_input_mouse(int action, double x, double y, int button, int clickCount, uint64_t flags) {
    CGMouseButton cgBtn = kCGMouseButtonLeft;
    if (button == BH_BTN_RIGHT) {
        cgBtn = kCGMouseButtonRight;
    } else if (button == BH_BTN_MIDDLE) {
        cgBtn = kCGMouseButtonCenter;
    }

    CGEventType evType = kCGEventMouseMoved;
    switch (action) {
    case BH_MOUSE_MOVE:
        evType = kCGEventMouseMoved;
        break;
    case BH_MOUSE_DOWN:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseDown;
        } else if (button == BH_BTN_MIDDLE) {
            evType = kCGEventOtherMouseDown;
        } else {
            evType = kCGEventLeftMouseDown;
        }
        break;
    case BH_MOUSE_UP:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseUp;
        } else if (button == BH_BTN_MIDDLE) {
            evType = kCGEventOtherMouseUp;
        } else {
            evType = kCGEventLeftMouseUp;
        }
        break;
    case BH_MOUSE_DRAG:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseDragged;
        } else if (button == BH_BTN_MIDDLE) {
            evType = kCGEventOtherMouseDragged;
        } else {
            evType = kCGEventLeftMouseDragged;
        }
        break;
    default:
        return -1;
    }

    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef ev = CGEventCreateMouseEvent(src, evType, CGPointMake(x, y), cgBtn);
    if (!ev) {
        if (src) CFRelease(src);
        return -1;
    }
    if (clickCount > 0 && (action == BH_MOUSE_DOWN || action == BH_MOUSE_UP)) {
        CGEventSetIntegerValueField(ev, kCGMouseEventClickState, (int64_t)clickCount);
    }
    if (flags != 0) {
        CGEventSetFlags(ev, (CGEventFlags)flags);
    }
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    if (src) CFRelease(src);
    return 0;
}

int bh_input_scroll(int32_t dx, int32_t dy, uint64_t flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef ev = CGEventCreateScrollWheelEvent2(src, kCGScrollEventUnitPixel, 2, dy, dx, 0);
    if (!ev) {
        if (src) CFRelease(src);
        return -1;
    }
    if (flags != 0) {
        CGEventSetFlags(ev, (CGEventFlags)flags);
    }
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    if (src) CFRelease(src);
    return 0;
}

int bh_input_key(uint16_t keyCode, int keyDown, uint64_t flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef ev = CGEventCreateKeyboardEvent(src, (CGKeyCode)keyCode, keyDown != 0);
    if (!ev) {
        if (src) CFRelease(src);
        return -1;
    }
    CGEventSetFlags(ev, (CGEventFlags)flags);
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    if (src) CFRelease(src);
    return 0;
}

int bh_input_unicode(const uint16_t *units, int count) {
    if (!units || count <= 0) {
        return 0;
    }
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, 0, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, 0, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        if (src) CFRelease(src);
        return -1;
    }
    CGEventKeyboardSetUnicodeString(down, (UniCharCount)count, (const UniChar *)units);
    CGEventKeyboardSetUnicodeString(up, (UniCharCount)count, (const UniChar *)units);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
    return 0;
}
