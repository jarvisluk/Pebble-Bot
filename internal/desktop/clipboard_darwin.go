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
	if rc := C.bh_clipboard_get_text(limit, &buf, &n); rc != 0 {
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
	if rc := C.bh_clipboard_set_text(ptr, C.size_t(len(text))); rc != 0 {
		return true, errors.New("native pasteboard write failed")
	}
	return true, nil
}
func NativeClipboardGetPNG(maxBytes int) ([]byte, bool, error) {
	var buf *C.uchar
	var n C.size_t
	limit := C.size_t(0)
	if maxBytes > 0 {
		limit = C.size_t(maxBytes)
	}
	rc := C.bh_clipboard_get_png(limit, &buf, &n)
	if rc == -2 {
		return nil, true, errors.New("clipboard image exceeds size limit")
	}
	if rc != 0 {
		return nil, true, errors.New("native pasteboard image read failed")
	}
	if buf == nil || n == 0 {
		return nil, true, nil
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoBytes(unsafe.Pointer(buf), C.int(n)), true, nil
}
func NativeClipboardSetPNG(pngData []byte) (bool, error) {
	if len(pngData) == 0 {
		return true, errors.New("empty png clipboard payload")
	}
	ptr := (*C.uchar)(unsafe.Pointer(&pngData[0]))
	if rc := C.bh_clipboard_set_png(ptr, C.size_t(len(pngData))); rc != 0 {
		return true, errors.New("native pasteboard image write failed")
	}
	return true, nil
}
