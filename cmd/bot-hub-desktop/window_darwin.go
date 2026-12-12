//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>

static void configureMacWindowNative(void *ptr) {
	if (ptr == NULL) {
		return;
	}
	if ([NSThread isMainThread]) {
		NSWindow *win = (__bridge NSWindow *)ptr;
		if ([win isKindOfClass:[NSWindow class]]) {
			[win setMovableByWindowBackground:NO];
			[win setOpaque:YES];
		}
		return;
	}
	// Retain across the async boundary and release on the main queue so the
	// NSWindow cannot be deallocated before the block runs (and any final
	// deallocation still happens on the main AppKit thread).
	CFTypeRef retained = CFRetain((CFTypeRef)ptr);
	dispatch_async(dispatch_get_main_queue(), ^{
		NSWindow *win = (__bridge NSWindow *)retained;
		if ([win isKindOfClass:[NSWindow class]]) {
			[win setMovableByWindowBackground:NO];
			[win setOpaque:YES];
		}
		CFRelease(retained);
	});
}
*/
import "C"
import "unsafe"

func configureMacWindow(ptr unsafe.Pointer) {
	if ptr != nil {
		C.configureMacWindowNative(ptr)
	}
}
