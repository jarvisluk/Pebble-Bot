//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#include <string.h>
#include "cursor_darwin.h"

static BOOL bh_cursor_matches(NSCursor *cur, NSCursor *ref) {
    if (!cur || !ref) return NO;
    if (cur == ref || [cur isEqual:ref]) return YES;
    NSImage *ci = cur.image;
    NSImage *ri = ref.image;
    if (!ci || !ri) return NO;
    NSPoint ch = cur.hotSpot;
    NSPoint rh = ref.hotSpot;
    if (fabs(ch.x - rh.x) > 0.5 || fabs(ch.y - rh.y) > 0.5) return NO;
    NSSize cs = ci.size;
    NSSize rs = ri.size;
    if (fabs(cs.width - rs.width) > 0.5 || fabs(cs.height - rs.height) > 0.5) return NO;
    NSData *ct = [ci TIFFRepresentation];
    NSData *rt = [ri TIFFRepresentation];
    if (!ct || !rt) return NO;
    return [ct isEqualToData:rt];
}

static const char *bh_classify_cursor(NSCursor *cur) {
    if (!cur) return "default";
    if (bh_cursor_matches(cur, [NSCursor arrowCursor])) return "default";
    if (bh_cursor_matches(cur, [NSCursor IBeamCursor])) return "text";
    if (bh_cursor_matches(cur, [NSCursor pointingHandCursor])) return "pointer";
    if (bh_cursor_matches(cur, [NSCursor openHandCursor])) return "grab";
    if (bh_cursor_matches(cur, [NSCursor closedHandCursor])) return "grabbing";
    if (bh_cursor_matches(cur, [NSCursor resizeLeftRightCursor]) ||
        bh_cursor_matches(cur, [NSCursor resizeLeftCursor]) ||
        bh_cursor_matches(cur, [NSCursor resizeRightCursor])) {
        return "ew-resize";
    }
    if (bh_cursor_matches(cur, [NSCursor resizeUpDownCursor]) ||
        bh_cursor_matches(cur, [NSCursor resizeUpCursor]) ||
        bh_cursor_matches(cur, [NSCursor resizeDownCursor])) {
        return "ns-resize";
    }
    if (bh_cursor_matches(cur, [NSCursor crosshairCursor])) return "crosshair";
    if (bh_cursor_matches(cur, [NSCursor operationNotAllowedCursor])) return "not-allowed";
    if (@available(macOS 15.0, *)) {
        if (bh_cursor_matches(cur, [NSCursor frameResizeCursorFromPosition:NSCursorFrameResizePositionTopLeft inDirections:NSCursorFrameResizeDirectionsAll]) ||
            bh_cursor_matches(cur, [NSCursor frameResizeCursorFromPosition:NSCursorFrameResizePositionBottomRight inDirections:NSCursorFrameResizeDirectionsAll])) {
            return "nwse-resize";
        }
        if (bh_cursor_matches(cur, [NSCursor frameResizeCursorFromPosition:NSCursorFrameResizePositionTopRight inDirections:NSCursorFrameResizeDirectionsAll]) ||
            bh_cursor_matches(cur, [NSCursor frameResizeCursorFromPosition:NSCursorFrameResizePositionBottomLeft inDirections:NSCursorFrameResizeDirectionsAll])) {
            return "nesw-resize";
        }
    }
    return "default";
}

int bh_cursor_current_shape(char *out_buf, size_t out_cap) {
    if (!out_buf || out_cap < 2) return -1;
    out_buf[0] = '\0';
    @autoreleasepool {
        NSCursor *cur = [NSCursor currentSystemCursor];
        if (!cur) {
            cur = [NSCursor currentCursor];
        }
        const char *shape = bh_classify_cursor(cur);
        strncpy(out_buf, shape, out_cap - 1);
        out_buf[out_cap - 1] = '\0';
        return 0;
    }
}
