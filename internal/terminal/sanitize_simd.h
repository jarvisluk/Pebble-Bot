//go:build cgo && !purego && (arm64 || amd64)

#ifndef PEBBLE_TERMINAL_SANITIZE_SIMD_H
#define PEBBLE_TERMINAL_SANITIZE_SIMD_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// Returns 1 if s[0..n) is already clean normalized terminal text, or 0 otherwise.
int pebble_terminal_is_clean_ansi(const uint8_t* s, size_t n);

// Single-pass streaming SIMD ANSI/control sanitizer writing directly into dst[0..n).
// Returns the output byte length (>= 0, <= n) on success, or -1 if an unclosed
// multi-line OSC/DCS/SOS/PM/APC sequence requires full-buffer fallback.
ptrdiff_t pebble_terminal_strip_ansi_single_pass(
    const uint8_t* src,
    size_t n,
    uint8_t* dst
);

#ifdef __cplusplus
}
#endif

#endif // PEBBLE_TERMINAL_SANITIZE_SIMD_H
