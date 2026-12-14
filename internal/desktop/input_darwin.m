//go:build darwin && cgo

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
