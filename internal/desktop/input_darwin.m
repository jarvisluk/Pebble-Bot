//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreFoundation/CoreFoundation.h>
#include "input_darwin.h"
int bh_input_accessibility_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}
static int bh_ax_cfstring_equals(CFTypeRef ref, CFStringRef target) {
    if (!ref || !target || CFGetTypeID(ref) != CFStringGetTypeID()) {
        return 0;
    }
    return CFStringCompare((CFStringRef)ref, target, 0) == kCFCompareEqualTo ? 1 : 0;
}
int bh_input_focused_editable(void) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    AXUIElementRef systemWide = AXUIElementCreateSystemWide();
    if (!systemWide) {
        return -1;
    }
    AXUIElementSetMessagingTimeout(systemWide, 0.12f);
    CFTypeRef focusedRef = NULL;
    AXError err = AXUIElementCopyAttributeValue(systemWide, kAXFocusedUIElementAttribute, &focusedRef);
    CFRelease(systemWide);
    if (err != kAXErrorSuccess || !focusedRef) {
        if (focusedRef) CFRelease(focusedRef);
        return 0;
    }
    if (CFGetTypeID(focusedRef) != AXUIElementGetTypeID()) {
        CFRelease(focusedRef);
        return 0;
    }
    AXUIElementRef focused = (AXUIElementRef)focusedRef;
    AXUIElementSetMessagingTimeout(focused, 0.12f);
    int editable = 0;
    CFTypeRef roleRef = NULL;
    if (AXUIElementCopyAttributeValue(focused, kAXRoleAttribute, &roleRef) == kAXErrorSuccess && roleRef) {
        if (bh_ax_cfstring_equals(roleRef, kAXTextFieldRole) ||
            bh_ax_cfstring_equals(roleRef, kAXTextAreaRole) ||
            bh_ax_cfstring_equals(roleRef, kAXComboBoxRole) ||
            bh_ax_cfstring_equals(roleRef, CFSTR("AXSearchField")) ||
            bh_ax_cfstring_equals(roleRef, CFSTR("AXSecureTextField"))) {
            editable = 1;
        }
    }
    if (!editable) {
        CFTypeRef subroleRef = NULL;
        if (AXUIElementCopyAttributeValue(focused, kAXSubroleAttribute, &subroleRef) == kAXErrorSuccess && subroleRef) {
            if (bh_ax_cfstring_equals(subroleRef, CFSTR("AXSearchField")) ||
                bh_ax_cfstring_equals(subroleRef, CFSTR("AXSecureTextField"))) {
                editable = 1;
            }
            CFRelease(subroleRef);
        }
    }
    if (!editable) {
        CFTypeRef ancestorRef = NULL;
        if (AXUIElementCopyAttributeValue(focused, CFSTR("AXEditableAncestor"), &ancestorRef) == kAXErrorSuccess && ancestorRef) {
            editable = 1;
            CFRelease(ancestorRef);
        }
    }
    if (!editable) {
        Boolean rangeSettable = false;
        Boolean valSettable = false;
        if (AXUIElementIsAttributeSettable(focused, kAXSelectedTextRangeAttribute, &rangeSettable) == kAXErrorSuccess &&
            rangeSettable &&
            AXUIElementIsAttributeSettable(focused, kAXValueAttribute, &valSettable) == kAXErrorSuccess &&
            valSettable) {
            editable = 1;
        }
    }
    if (roleRef) CFRelease(roleRef);
    CFRelease(focusedRef);
    return editable;
}
int bh_input_mouse(int action, double x, double y, int button, int clickCount, int64_t eventNumber, int64_t deltaX, int64_t deltaY, uint64_t flags) {
    return bh_input_mouse_stylus(action, x, y, button, clickCount, eventNumber, deltaX, deltaY, flags, 0.0, 0.0, 0.0, BH_POINTER_MOUSE);
}
int bh_input_mouse_stylus(int action, double x, double y, int button, int clickCount, int64_t eventNumber, int64_t deltaX, int64_t deltaY, uint64_t flags, double pressure, double tiltX, double tiltY, int pointerType) {
    CGMouseButton cgBtn = kCGMouseButtonLeft;
    if (button == BH_BTN_RIGHT) {
        cgBtn = kCGMouseButtonRight;
    } else if (button == BH_BTN_MIDDLE) {
        cgBtn = kCGMouseButtonCenter;
    } else if (button >= BH_BTN_BACK) {
        cgBtn = (CGMouseButton)button;
    }
    CGEventType evType = kCGEventMouseMoved;
    switch (action) {
    case BH_MOUSE_MOVE:
        evType = kCGEventMouseMoved;
        break;
    case BH_MOUSE_DOWN:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseDown;
        } else if (button >= BH_BTN_MIDDLE) {
            evType = kCGEventOtherMouseDown;
        } else {
            evType = kCGEventLeftMouseDown;
        }
        break;
    case BH_MOUSE_UP:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseUp;
        } else if (button >= BH_BTN_MIDDLE) {
            evType = kCGEventOtherMouseUp;
        } else {
            evType = kCGEventLeftMouseUp;
        }
        break;
    case BH_MOUSE_DRAG:
        if (button == BH_BTN_RIGHT) {
            evType = kCGEventRightMouseDragged;
        } else if (button >= BH_BTN_MIDDLE) {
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
    if (button >= BH_BTN_MIDDLE && action != BH_MOUSE_MOVE) {
        CGEventSetIntegerValueField(ev, kCGMouseEventButtonNumber, (int64_t)button);
    }
    if (clickCount > 0 && (action == BH_MOUSE_DOWN || action == BH_MOUSE_UP || action == BH_MOUSE_DRAG)) {
        CGEventSetIntegerValueField(ev, kCGMouseEventClickState, (int64_t)clickCount);
    }
    if (eventNumber > 0 && (action == BH_MOUSE_DOWN || action == BH_MOUSE_DRAG || action == BH_MOUSE_UP)) {
        CGEventSetIntegerValueField(ev, kCGMouseEventNumber, eventNumber);
    }
    if ((action == BH_MOUSE_MOVE || action == BH_MOUSE_DRAG) && (deltaX != 0 || deltaY != 0)) {
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaX, deltaX);
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaY, deltaY);
    }
    if (pointerType == BH_POINTER_PEN || pointerType == BH_POINTER_ERASER) {
        double p = pressure;
        if (p < 0.0) p = 0.0;
        if (p > 1.0) p = 1.0;
        double tx = tiltX;
        if (tx < -1.0) tx = -1.0;
        if (tx > 1.0) tx = 1.0;
        double ty = tiltY;
        if (ty < -1.0) ty = -1.0;
        if (ty > 1.0) ty = 1.0;
        CGEventSetIntegerValueField(ev, kCGMouseEventSubtype, kCGEventMouseSubtypeTabletPoint);
        CGEventSetDoubleValueField(ev, kCGTabletEventPointPressure, p);
        CGEventSetDoubleValueField(ev, kCGTabletEventTiltX, tx);
        CGEventSetDoubleValueField(ev, kCGTabletEventTiltY, ty);
        CGEventSetIntegerValueField(ev, kCGTabletProximityEventPointerType, pointerType == BH_POINTER_ERASER ? 3 : 1);
    }
    if (flags != 0) {
        CGEventSetFlags(ev, (CGEventFlags)flags);
    }
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    if (src) CFRelease(src);
    return 0;
}
int bh_input_scroll(int32_t dx, int32_t dy, int unit, uint64_t flags) {
    CGScrollEventUnit cgUnit = (unit == BH_SCROLL_UNIT_LINE) ? kCGScrollEventUnitLine : kCGScrollEventUnitPixel;
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef ev = CGEventCreateScrollWheelEvent2(src, cgUnit, 2, dy, dx, 0);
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
int bh_input_flags_changed(uint16_t keyCode, uint64_t flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef ev = CGEventCreateKeyboardEvent(src, (CGKeyCode)keyCode, true);
    if (!ev) {
        if (src) CFRelease(src);
        return -1;
    }
    CGEventSetType(ev, kCGEventFlagsChanged);
    CGEventSetFlags(ev, (CGEventFlags)flags);
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    if (src) CFRelease(src);
    return 0;
}
int bh_input_media_key(int mediaKeyType, int keyDown, uint64_t flags) {
    @autoreleasepool {
        NSInteger data1 = ((NSInteger)mediaKeyType << 16) | ((keyDown ? 0x0A : 0x0B) << 8);
        NSEvent *nsEv = [NSEvent otherEventWithType:NSEventTypeSystemDefined
                                           location:NSZeroPoint
                                      modifierFlags:(NSEventModifierFlags)flags
                                          timestamp:0
                                       windowNumber:0
                                            context:nil
                                            subtype:8
                                              data1:data1
                                              data2:-1];
        if (!nsEv) {
            return -1;
        }
        CGEventRef cgEv = [nsEv CGEvent];
        if (!cgEv) {
            return -1;
        }
        CGEventPost(kCGHIDEventTap, cgEv);
        return 0;
    }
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
    CGEventSetFlags(down, 0);
    CGEventSetFlags(up, 0);
    CGEventKeyboardSetUnicodeString(down, (UniCharCount)count, (const UniChar *)units);
    CGEventKeyboardSetUnicodeString(up, (UniCharCount)count, (const UniChar *)units);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
    return 0;
}
