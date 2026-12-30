//go:build cgo && !purego && (arm64 || amd64)

#include "sanitize_simd.h"

#include <cstddef>
#include <cstdint>
#include <cstring>

#if defined(__ARM_NEON) || defined(__ARM_NEON__)
#include <arm_neon.h>
#endif

#if defined(__x86_64__) || defined(_M_X64)
#include <immintrin.h>
#endif

namespace pebble::terminal {
namespace {

inline size_t utf8_rune_len_go_compat(const uint8_t* p, size_t rem) noexcept {
    if (rem == 0) return 0;
    const uint8_t b0 = p[0];
    if (b0 < 0x80) return 1;
    if (b0 < 0xC2 || b0 > 0xF4) return 1;
    if (b0 < 0xE0) {
        if (rem < 2 || (p[1] & 0xC0) != 0x80) return 1;
        return 2;
    }
    if (b0 < 0xF0) {
        if (rem < 3 || (p[1] & 0xC0) != 0x80 || (p[2] & 0xC0) != 0x80) return 1;
        if (b0 == 0xE0 && p[1] < 0xA0) return 1;
        if (b0 == 0xED && p[1] >= 0xA0) return 1;
        return 3;
    }
    if (rem < 4 || (p[1] & 0xC0) != 0x80 || (p[2] & 0xC0) != 0x80 || (p[3] & 0xC0) != 0x80) return 1;
    if (b0 == 0xF0 && p[1] < 0x90) return 1;
    if (b0 == 0xF4 && p[1] >= 0x90) return 1;
    return 4;
}

inline size_t utf8_last_rune_len_go_compat(const uint8_t* buf, size_t len) noexcept {
    if (len == 0) return 0;
    if (buf[len - 1] < 0x80) return 1;
    const size_t lim = len > 4 ? (len - 4) : 0;
    size_t start = len - 1;
    while (start > lim && (buf[start] & 0xC0) == 0x80) {
        --start;
    }
    const size_t sz = utf8_rune_len_go_compat(buf + start, len - start);
    if (start + sz != len) {
        return 1;
    }
    return sz;
}

inline bool is_clean_scalar_range(
    const uint8_t* s,
    size_t start,
    size_t end,
    int& consecutiveBlank,
    bool& lineHasContent
) noexcept {
    for (size_t i = start; i < end; ++i) {
        const uint8_t c = s[i];
        if (c == '\n') {
            if (!lineHasContent) {
                ++consecutiveBlank;
                if (consecutiveBlank >= 2) {
                    return false;
                }
            } else {
                if (i > 0 && (s[i - 1] == ' ' || s[i - 1] == '\t')) {
                    return false;
                }
                consecutiveBlank = 0;
            }
            lineHasContent = false;
            continue;
        }
        if ((c < 0x20 && c != '\t') || c == 0x7F) {
            return false;
        }
        if (c != ' ' && c != '\t') {
            lineHasContent = true;
        }
    }
    return true;
}

#if defined(__ARM_NEON) || defined(__ARM_NEON__)

// Converts a 16-byte comparison mask (0xFF or 0x00 per lane) into a 64-bit nibble
// bitmask (4 bits per byte: lane k occupies bits [4*k .. 4*k+3]).
inline uint64_t neon_mask_nibbles(uint8x16_t mask) noexcept {
    const uint8x8_t narrowed = vshrn_n_u16(vreinterpretq_u16_u8(mask), 4);
    return vget_lane_u64(vreinterpret_u64_u8(narrowed), 0);
}

bool is_clean_ansi_neon(const uint8_t* s, size_t n) noexcept {
    int consecutiveBlank = 0;
    bool lineHasContent = false;
    size_t i = 0;

    const uint8x16_t v20 = vdupq_n_u8(0x20);
    const uint8x16_t v7F = vdupq_n_u8(0x7F);
    const uint8x16_t vNL = vdupq_n_u8('\n');
    const uint8x16_t vTab = vdupq_n_u8('\t');

    for (; i + 16 <= n; i += 16) {
        const uint8x16_t v = vld1q_u8(s + i);
        const uint8x16_t special = vorrq_u8(vcltq_u8(v, v20), vceqq_u8(v, v7F));
        if (vmaxvq_u8(special) == 0) {
            if (!lineHasContent && vmaxvq_u8(vcgtq_u8(v, v20)) != 0) {
                lineHasContent = true;
            }
            continue;
        }
        const uint8x16_t eqNL = vceqq_u8(v, vNL);
        const uint8x16_t eqTab = vceqq_u8(v, vTab);
        const uint8x16_t illegal = vbicq_u8(special, vorrq_u8(eqNL, eqTab));
        if (vmaxvq_u8(illegal) != 0) {
            return false;
        }
        // Only '\n' and/or '\t' exist in this 16B block!
        const uint64_t nlBits = neon_mask_nibbles(eqNL);
        if (nlBits == 0) {
            // Only '\t' in this 16B block (no '\n').
            if (!lineHasContent) {
                // Any byte > 0x20 (7F was already excluded)?
                if (vmaxvq_u8(vcgtq_u8(v, v20)) != 0) {
                    lineHasContent = true;
                }
            }
            continue;
        }
        // Compute 64-bit nibble mask of content bytes (bytes > 0x20; 0x7F already excluded).
        const uint64_t contentBits = neon_mask_nibbles(vcgtq_u8(v, v20));
        uint64_t remNL = nlBits;
        size_t prevStart = 0;
        while (remNL != 0) {
            const size_t nlLane = static_cast<size_t>(__builtin_ctzll(remNL) >> 2);
            // Check if any content byte existed in [prevStart, nlLane).
            if (!lineHasContent && nlLane > prevStart) {
                const uint64_t spanMask = ((nlLane == 16) ? ~0ULL : ((1ULL << (nlLane * 4)) - 1ULL)) &
                                          ~((prevStart == 0) ? 0ULL : ((1ULL << (prevStart * 4)) - 1ULL));
                if ((contentBits & spanMask) != 0) {
                    lineHasContent = true;
                }
            }
            if (!lineHasContent) {
                ++consecutiveBlank;
                if (consecutiveBlank >= 2) {
                    return false;
                }
            } else {
                const size_t absNL = i + nlLane;
                if (absNL > 0 && (s[absNL - 1] == ' ' || s[absNL - 1] == '\t')) {
                    return false;
                }
                consecutiveBlank = 0;
            }
            lineHasContent = false;
            prevStart = nlLane + 1;
            // Clear the 4-bit nibble for nlLane.
            remNL &= ~(0xFULL << (nlLane * 4));
        }
        if (prevStart < 16) {
            const uint64_t tailMask = ~((1ULL << (prevStart * 4)) - 1ULL);
            if ((contentBits & tailMask) != 0) {
                lineHasContent = true;
            }
        }
    }
    if (i < n) {
        if (!is_clean_scalar_range(s, i, n, consecutiveBlank, lineHasContent)) {
            return false;
        }
    }
    return lineHasContent;
}

#elif defined(__x86_64__) || defined(_M_X64)

__attribute__((target("avx2")))
bool is_clean_ansi_avx2(const uint8_t* s, size_t n) noexcept {
    int consecutiveBlank = 0;
    bool lineHasContent = false;
    size_t i = 0;

    const __m256i signFlip = _mm256_set1_epi8(static_cast<char>(0x80));
    const __m256i thresh20 = _mm256_set1_epi8(static_cast<char>(0x20 ^ 0x80));
    const __m256i v20 = _mm256_set1_epi8(0x20);
    const __m256i v7F = _mm256_set1_epi8(0x7F);
    const __m256i vNL = _mm256_set1_epi8('\n');
    const __m256i vTab = _mm256_set1_epi8('\t');

    for (; i + 32 <= n; i += 32) {
        const __m256i v = _mm256_loadu_si256(reinterpret_cast<const __m256i*>(s + i));
        const __m256i vu = _mm256_xor_si256(v, signFlip);
        const __m256i lt20 = _mm256_cmpgt_epi8(thresh20, vu);
        const __m256i eq7F = _mm256_cmpeq_epi8(v, v7F);
        const __m256i special = _mm256_or_si256(lt20, eq7F);
        if (_mm256_testz_si256(special, special)) {
            if (!lineHasContent) {
                const __m256i eqSpace = _mm256_cmpeq_epi8(v, v20);
                if (static_cast<uint32_t>(_mm256_movemask_epi8(eqSpace)) != 0xFFFFFFFFu) {
                    lineHasContent = true;
                }
            }
            continue;
        }
        const __m256i eqNL = _mm256_cmpeq_epi8(v, vNL);
        const __m256i eqTab = _mm256_cmpeq_epi8(v, vTab);
        const __m256i illegal = _mm256_andnot_si256(_mm256_or_si256(eqNL, eqTab), special);
        if (!_mm256_testz_si256(illegal, illegal)) {
            return false;
        }
        uint32_t nlMask = static_cast<uint32_t>(_mm256_movemask_epi8(eqNL));
        const uint32_t wsOrCtrlMask = static_cast<uint32_t>(
            _mm256_movemask_epi8(_mm256_or_si256(special, _mm256_cmpeq_epi8(v, v20)))
        );
        const uint32_t contentMask = ~wsOrCtrlMask;
        if (nlMask == 0) {
            if (!lineHasContent && contentMask != 0) {
                lineHasContent = true;
            }
            continue;
        }
        size_t prevStart = 0;
        while (nlMask != 0) {
            const size_t nlLane = static_cast<size_t>(__builtin_ctz(nlMask));
            if (!lineHasContent && nlLane > prevStart) {
                const uint32_t span = ((1u << nlLane) - 1u) & ~((1u << prevStart) - 1u);
                if ((contentMask & span) != 0) {
                    lineHasContent = true;
                }
            }
            if (!lineHasContent) {
                ++consecutiveBlank;
                if (consecutiveBlank >= 2) return false;
            } else {
                const size_t absNL = i + nlLane;
                if (absNL > 0 && (s[absNL - 1] == ' ' || s[absNL - 1] == '\t')) return false;
                consecutiveBlank = 0;
            }
            lineHasContent = false;
            prevStart = nlLane + 1;
            nlMask &= (nlMask - 1u);
        }
        if (prevStart < 32) {
            const uint32_t tail = ~((1u << prevStart) - 1u);
            if ((contentMask & tail) != 0) {
                lineHasContent = true;
            }
        }
    }
    if (i < n) {
        if (!is_clean_scalar_range(s, i, n, consecutiveBlank, lineHasContent)) {
            return false;
        }
    }
    return lineHasContent;
}

inline bool cpu_has_avx2() noexcept {
    static const bool supported = __builtin_cpu_supports("avx2");
    return supported;
}

#endif

constexpr uint8_t kLineFlagHasCR = 1u << 0;
constexpr uint8_t kLineFlagHasBS = 1u << 1;
constexpr uint8_t kLineFlagHadESC = 1u << 2;

inline void finalize_line_in_place(
    uint8_t* dst,
    size_t sepSavedPos,
    size_t lineStart,
    size_t& dstPos,
    uint8_t lineFlags,
    bool& wroteAny,
    size_t& pendingNewlines
) noexcept {
    size_t len = dstPos - lineStart;
    uint8_t* b = dst + lineStart;

    if ((lineFlags & kLineFlagHasCR) != 0 && len > 0) {
        if (b[len - 1] == '\r') {
            --len;
        }
        size_t end = len;
        size_t keptStart = 0;
        size_t keptLen = 0;
        bool hasRemainingCR = false;
        for (size_t k = 0; k < len; ++k) {
            if (b[k] == '\r') {
                hasRemainingCR = true;
                break;
            }
        }
        if (hasRemainingCR) {
            while (end > 0) {
                ssize_t cr = -1;
                for (ssize_t k = static_cast<ssize_t>(end) - 1; k >= 0; --k) {
                    if (b[k] == '\r') {
                        cr = k;
                        break;
                    }
                }
                const size_t candStart = static_cast<size_t>(cr + 1);
                const size_t candLen = end - candStart;
                if (candLen > 0) {
                    keptStart = candStart;
                    keptLen = candLen;
                    break;
                }
                if (cr < 0) break;
                end = static_cast<size_t>(cr);
            }
            if (keptStart > 0 && keptLen > 0) {
                std::memmove(b, b + keptStart, keptLen);
            }
            len = keptLen;
        }
    }

    if ((lineFlags & kLineFlagHasBS) != 0 && len > 0) {
        if ((lineFlags & kLineFlagHadESC) != 0) {
            size_t bw = 0;
            for (size_t k = 0; k < len;) {
                if (b[k] == '\b' || b[k] == 0x7F) {
                    if (bw > 0) {
                        --bw;
                        while (bw > 0 && (b[bw] & 0xC0) == 0x80) {
                            --bw;
                        }
                    }
                    ++k;
                    continue;
                }
                const size_t sz = utf8_rune_len_go_compat(b + k, len - k);
                if (bw != k) {
                    std::memmove(b + bw, b + k, sz);
                }
                bw += sz;
                k += sz;
            }
            len = bw;
        } else {
            size_t bw = 0;
            for (size_t k = 0; k < len; ++k) {
                const uint8_t c = b[k];
                if (c == '\b' || c == 0x7F) {
                    if (bw > 0) {
                        bw -= utf8_last_rune_len_go_compat(b, bw);
                    }
                    continue;
                }
                b[bw++] = c;
            }
            len = bw;
        }
    }

    while (len > 0 && (b[len - 1] == ' ' || b[len - 1] == '\t')) {
        --len;
    }

    if (len == 0) {
        // Rewind tentative newline separator written before this empty line.
        dstPos = sepSavedPos;
        if (wroteAny) {
            ++pendingNewlines;
        }
        return;
    }

    dstPos = lineStart + len;
    pendingNewlines = 0;
    wroteAny = true;
}

} // namespace
} // namespace pebble::terminal

extern "C" int pebble_terminal_is_clean_ansi(const uint8_t* s, size_t n) {
    using namespace pebble::terminal;
    if (n == 0) return 1;
    if (!s) return 0;
    if (s[0] == '\n' || s[n - 1] == '\n' || s[n - 1] == ' ' || s[n - 1] == '\t') {
        return 0;
    }
#if defined(__ARM_NEON) || defined(__ARM_NEON__)
    return is_clean_ansi_neon(s, n) ? 1 : 0;
#elif defined(__x86_64__) || defined(_M_X64)
    if (cpu_has_avx2()) {
        return is_clean_ansi_avx2(s, n) ? 1 : 0;
    }
    int consecutiveBlank = 0;
    bool lineHasContent = false;
    if (!is_clean_scalar_range(s, 0, n, consecutiveBlank, lineHasContent)) {
        return 0;
    }
    return lineHasContent ? 1 : 0;
#else
    int consecutiveBlank = 0;
    bool lineHasContent = false;
    if (!is_clean_scalar_range(s, 0, n, consecutiveBlank, lineHasContent)) {
        return 0;
    }
    return lineHasContent ? 1 : 0;
#endif
}

extern "C" ptrdiff_t pebble_terminal_strip_ansi_single_pass(
    const uint8_t* src,
    size_t n,
    uint8_t* dst
) {
    using namespace pebble::terminal;
    if (n == 0) return 0;
    if (!src || !dst) return -1;

    size_t dstPos = 0;
    bool wroteAny = false;
    size_t pendingNewlines = 0;

    // Begin first line.
    size_t sepSavedPos = 0;
    size_t lineStart = 0;
    uint8_t lineFlags = 0;

#if defined(__ARM_NEON) || defined(__ARM_NEON__)
    const uint8x16_t v20 = vdupq_n_u8(0x20);
    const uint8x16_t v7F = vdupq_n_u8(0x7F);
#elif defined(__x86_64__) || defined(_M_X64)
    const __m128i signFlip = _mm_set1_epi8(static_cast<char>(0x80));
    const __m128i thresh20 = _mm_set1_epi8(static_cast<char>(0x20 ^ 0x80));
    const __m128i v7F = _mm_set1_epi8(0x7F);
#endif

    size_t i = 0;
    while (i < n) {
#if defined(__ARM_NEON) || defined(__ARM_NEON__)
        // Fused SIMD direct copy: copies 16 clean printable/UTF-8 bytes directly from src to dst!
        while (i + 16 <= n) {
            const uint8x16_t v = vld1q_u8(src + i);
            const uint8x16_t special = vorrq_u8(vcltq_u8(v, v20), vceqq_u8(v, v7F));
            if (vmaxvq_u8(special) != 0) {
                // Copy any leading clean bytes in this 16B vector right up to the first special lane!
                const uint64_t spBits = neon_mask_nibbles(special);
                const size_t firstSpecial = static_cast<size_t>(__builtin_ctzll(spBits) >> 2);
                if (firstSpecial > 0) {
                    vst1q_u8(dst + dstPos, v); // safe because dst has capacity n+16
                    dstPos += firstSpecial;
                    i += firstSpecial;
                }
                break;
            }
            vst1q_u8(dst + dstPos, v);
            dstPos += 16;
            i += 16;
        }
        if (i >= n) break;
#elif defined(__x86_64__) || defined(_M_X64)
        while (i + 16 <= n) {
            const __m128i v = _mm_loadu_si128(reinterpret_cast<const __m128i*>(src + i));
            const __m128i vu = _mm_xor_si128(v, signFlip);
            const __m128i special = _mm_or_si128(_mm_cmpgt_epi8(thresh20, vu), _mm_cmpeq_epi8(v, v7F));
            const int spMask = _mm_movemask_epi8(special);
            if (spMask != 0) {
                const size_t firstSpecial = static_cast<size_t>(__builtin_ctz(static_cast<unsigned int>(spMask)));
                if (firstSpecial > 0) {
                    _mm_storeu_si128(reinterpret_cast<__m128i*>(dst + dstPos), v);
                    dstPos += firstSpecial;
                    i += firstSpecial;
                }
                break;
            }
            _mm_storeu_si128(reinterpret_cast<__m128i*>(dst + dstPos), v);
            dstPos += 16;
            i += 16;
        }
        if (i >= n) break;
#endif

        const uint8_t c = src[i];
        if (c >= 0x20 && c != 0x7F) {
            dst[dstPos++] = c;
            ++i;
            continue;
        }

        if (c == '\n') {
            finalize_line_in_place(dst, sepSavedPos, lineStart, dstPos, lineFlags, wroteAny, pendingNewlines);
            ++i;
            // Tentatively emit newline separator for the upcoming line (rewound if upcoming line is empty).
            sepSavedPos = dstPos;
            if (wroteAny && i <= n) {
                if (pendingNewlines >= 1) {
                    dst[dstPos++] = '\n';
                    dst[dstPos++] = '\n';
                } else {
                    dst[dstPos++] = '\n';
                }
            }
            lineStart = dstPos;
            lineFlags = 0;
            continue;
        }

        if (c == '\r') {
            // Fast path for CRLF: skip trailing '\r' right before '\n' or EOF with zero CR flag!
            if (i + 1 >= n || src[i + 1] == '\n') {
                ++i;
                continue;
            }
            dst[dstPos++] = '\r';
            lineFlags |= kLineFlagHasCR;
            ++i;
            continue;
        }

        if (c == 0x1B) {
            lineFlags |= kLineFlagHadESC;
            if (i + 1 >= n || src[i + 1] == '\n') {
                // Lone ESC at end of line or buffer is stripped.
                ++i;
                continue;
            }
            const uint8_t nextByte = src[i + 1];
            if (nextByte == '[') {
                // CSI: \x1b\[[0-9;?]*[ -/]*[@-~] (must not cross '\n')
                size_t j = i + 2;
                while (j < n && ((src[j] >= '0' && src[j] <= '9') || src[j] == ';' || src[j] == '?')) {
                    ++j;
                }
                while (j < n && src[j] >= ' ' && src[j] <= '/') {
                    ++j;
                }
                if (j < n && src[j] >= '@' && src[j] <= '~') {
                    i = j + 1;
                } else {
                    ++i; // unrecognized ESC stripped
                }
                continue;
            }
            if (nextByte == ']') {
                // OSC: \x1b\][^\x07\x1b\n]*(?:\x07|\x1b\\)
                size_t j = i + 2;
                while (j < n && src[j] != 0x07 && src[j] != 0x1B && src[j] != '\n') {
                    ++j;
                }
                if (j >= n || src[j] == '\n') {
                    // Unclosed OSC crosses line boundary -> trigger full-buffer fallback.
                    return -1;
                }
                if (src[j] == 0x07) {
                    i = j + 1;
                    continue;
                }
                if (src[j] == 0x1B) {
                    if (j + 1 >= n || src[j + 1] == '\n') {
                        // ESC right at line end inside OSC: single-line slice had line[j]==ESC && j+1==lineLen -> unrecognized ESC!
                        ++i;
                        continue;
                    }
                    if (src[j + 1] == '\\') {
                        i = j + 2;
                        continue;
                    }
                    ++i;
                    continue;
                }
            }
            if (nextByte == 'P' || nextByte == 'X' || nextByte == '^' || nextByte == '_') {
                // DCS/SOS/PM/APC terminated by ST (ESC backslash) within same line
                size_t j = i + 2;
                while (j < n && src[j] != 0x1B && src[j] != '\n') {
                    ++j;
                }
                if (j >= n || src[j] == '\n') {
                    return -1;
                }
                if (j + 1 < n && src[j + 1] == '\\') {
                    i = j + 2;
                    continue;
                }
                ++i;
                continue;
            }
            if (nextByte == '(' || nextByte == ')' || nextByte == '#') {
                if (i + 2 < n && src[i + 2] != '\n') {
                    const uint8_t c2 = src[i + 2];
                    if ((c2 >= '0' && c2 <= '9') || (c2 >= 'A' && c2 <= 'Z') || (c2 >= 'a' && c2 <= 'z')) {
                        i += 3;
                        continue;
                    }
                }
                ++i;
                continue;
            }
            if ((nextByte >= '@' && nextByte <= 'Z') || nextByte == '\\' || nextByte == '-' || nextByte == '_') {
                i += 2;
                continue;
            }
            ++i;
            continue;
        }

        if (c == '\t') {
            dst[dstPos++] = '\t';
            ++i;
            continue;
        }

        if (c == '\b' || c == 0x7F) {
            dst[dstPos++] = c;
            lineFlags |= kLineFlagHasBS;
            ++i;
            continue;
        }

        // All other control chars (< 0x20) are stripped in 0 cycles.
        ++i;
    }

    // Finalize trailing line (after last '\n' or single-line input).
    finalize_line_in_place(dst, sepSavedPos, lineStart, dstPos, lineFlags, wroteAny, pendingNewlines);
    return static_cast<ptrdiff_t>(dstPos);
}
