//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include "cursor_darwin.h"
*/
import "C"

func NativeCursorShapeSupported() bool {
	return true
}

func NativeCursorShape() (string, bool) {
	var buf [32]C.char
	if C.bh_cursor_current_shape(&buf[0], C.size_t(len(buf))) != 0 {
		return "", false
	}
	shape := C.GoString(&buf[0])
	if shape == "" {
		return "default", true
	}
	return shape, true
}
