//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>
#include "clipboard_darwin.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

func NativeClipboardSupported() bool {
	return true
}

func NativeClipboardChangeCount() (int64, bool) {
	cc := int64(C.bh_clipboard_change_count())
	if cc < 0 {
		return 0, false
	}
	return cc, true
}

func NativeClipboardGetText(maxBytes int) (string, bool, error) {
	var buf *C.char
	var n C.size_t
	limit := C.size_t(0)
	if maxBytes > 0 {
		limit = C.size_t(maxBytes)
	}
	rc := C.bh_clipboard_get_text(limit, &buf, &n)
	if rc != 0 {
		return "", true, errors.New("native pasteboard read failed")
	}
	if buf == nil || n == 0 {
		return "", true, nil
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoStringN(buf, C.int(n)), true, nil
}

func NativeClipboardSetText(text string) (bool, error) {
	var ptr *C.char
	if len(text) > 0 {
		ptr = C.CString(text)
		defer C.free(unsafe.Pointer(ptr))
	}
	rc := C.bh_clipboard_set_text(ptr, C.size_t(len(text)))
	if rc != 0 {
		return true, errors.New("native pasteboard write failed")
	}
	return true, nil
}
