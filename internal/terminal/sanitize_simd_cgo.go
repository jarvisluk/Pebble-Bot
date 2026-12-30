//go:build cgo && !purego && (arm64 || amd64)

package terminal

/*
#cgo CXXFLAGS: -std=c++20 -O3
#include "sanitize_simd.h"
*/
import "C"
import "unsafe"

// simdCrossoverBytes amortizes the ~45ns CGO call cost so tiny terminal lines
// pay zero FFI overhead while multi-KB PTY/log buffers unlock hardware SIMD.
const simdCrossoverBytes = 512

func isAlreadyCleanANSI(s string) bool {
	if len(s) < simdCrossoverBytes {
		return isAlreadyCleanANSIGo(s)
	}
	n := len(s)
	if s[0] == '\n' || s[n-1] == '\n' || s[n-1] == ' ' || s[n-1] == '\t' {
		return false
	}
	ptr := (*C.uint8_t)(unsafe.Pointer(unsafe.StringData(s)))
	return C.pebble_terminal_is_clean_ansi(ptr, C.size_t(n)) != 0
}

func stripANSISinglePass(raw string) (string, bool) {
	if len(raw) < simdCrossoverBytes {
		return stripANSISinglePassGo(raw)
	}
	n := len(raw)
	//Note: allocate n+16 bytes so 16-byte SIMD stores near the end of dst never overrun capacity
	// even if pendingNewlines temporarily writes "\n\n" after a 1-byte empty line!
	buf := make([]byte, n+16)
	outLen := C.pebble_terminal_strip_ansi_single_pass(
		(*C.uint8_t)(unsafe.Pointer(unsafe.StringData(raw))),
		C.size_t(n),
		(*C.uint8_t)(unsafe.Pointer(&buf[0])),
	)
	if outLen < 0 {
		return "", false
	}
	if outLen == 0 {
		return "", true
	}
	return unsafe.String(&buf[0], int(outLen)), true
}
