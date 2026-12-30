import SwiftUI
import os
private struct InlineCacheKey: Hashable {
    let lang: String
    let isDark: Bool
    let mathSize: Int
    let colorTag: UInt8
    let colorDesc: String
    let src: String
    let cachedHash: Int

    init(lang: String, isDark: Bool, mathSize: Int, colorTag: UInt8, colorDesc: String, src: String) {
        self.lang = lang
        self.isDark = isDark
        self.mathSize = mathSize
        self.colorTag = colorTag
        self.colorDesc = colorDesc
        self.src = src
        var h = Hasher()
        h.combine(lang)
        h.combine(isDark)
        h.combine(mathSize)
        h.combine(colorTag)
        if colorTag == 0 { h.combine(colorDesc) }
        // O(1) bounded prefix/suffix UTF-8 sample hash; == still verifies full `src == other.src` for collision safety.
        let utf8 = src.utf8
        let n = utf8.count
        h.combine(n)
        let hashed = utf8.withContiguousStorageIfAvailable { buf -> Bool in
            if n <= 64 {
                h.combine(bytes: UnsafeRawBufferPointer(buf))
            } else {
                h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress, count: 32))
                h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress?.advanced(by: n - 32), count: 32))
            }
            return true
        } ?? false
        if !hashed {
            if n <= 64 {
                h.combine(src)
            } else {
                for b in utf8.prefix(32) { h.combine(b) }
                for b in utf8.suffix(32) { h.combine(b) }
            }
        }
        self.cachedHash = h.finalize()
    }

    func hash(into h: inout Hasher) { h.combine(cachedHash) }
    static func == (lhs: InlineCacheKey, rhs: InlineCacheKey) -> Bool {
        lhs.cachedHash == rhs.cachedHash
            && lhs.isDark == rhs.isDark
            && lhs.mathSize == rhs.mathSize
            && lhs.colorTag == rhs.colorTag
            && lhs.lang == rhs.lang
            && (lhs.colorTag != 0 || lhs.colorDesc == rhs.colorDesc)
            && lhs.src == rhs.src
    }
}
private final class InlineLRUCache: @unchecked Sendable {
    private struct Node {
        var key: InlineCacheKey
        var value: AttributedString
        var prev: Int
        var next: Int
    }
    private let lock: UnsafeMutablePointer<os_unfair_lock_s>
    private let limit: Int
    private var nodes: [Node] = []
    private var indexByKey: [InlineCacheKey: Int] = [:]
    private var head: Int = -1
    private var tail: Int = -1
    init(limit: Int) {
        let p = UnsafeMutablePointer<os_unfair_lock_s>.allocate(capacity: 1)
        p.initialize(to: os_unfair_lock())
        self.lock = p
        self.limit = max(1, limit)
        self.nodes.reserveCapacity(min(self.limit, 256))
        self.indexByKey.reserveCapacity(min(self.limit, 256))
    }
    deinit {
        lock.deinitialize(count: 1)
        lock.deallocate()
    }
    private func detach(_ idx: Int) {
        let p = nodes[idx].prev
        let n = nodes[idx].next
        if p != -1 { nodes[p].next = n } else { head = n }
        if n != -1 { nodes[n].prev = p } else { tail = p }
        nodes[idx].prev = -1
        nodes[idx].next = -1
    }
    private func pushFront(_ idx: Int) {
        nodes[idx].prev = -1
        nodes[idx].next = head
        if head != -1 { nodes[head].prev = idx } else { tail = idx }
        head = idx
    }
    func get(_ key: InlineCacheKey) -> AttributedString? {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        guard let idx = indexByKey[key] else { return nil }
        if idx != head {
            detach(idx)
            pushFront(idx)
        }
        return nodes[idx].value
    }
    func set(_ key: InlineCacheKey, value: AttributedString) {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        if let idx = indexByKey[key] {
            nodes[idx].value = value
            if idx != head {
                detach(idx)
                pushFront(idx)
            }
            return
        }
        if nodes.count < limit {
            let idx = nodes.count
            nodes.append(Node(key: key, value: value, prev: -1, next: -1))
            indexByKey[key] = idx
            pushFront(idx)
            return
        }
        let evictIdx = tail
        guard evictIdx != -1 else { return }
        indexByKey.removeValue(forKey: nodes[evictIdx].key)
        detach(evictIdx)
        nodes[evictIdx].key = key
        nodes[evictIdx].value = value
        indexByKey[key] = evictIdx
        pushFront(evictIdx)
    }
    func contains(_ key: InlineCacheKey) -> Bool {
        os_unfair_lock_lock(lock)
        let hit = indexByKey[key] != nil
        os_unfair_lock_unlock(lock)
        return hit
    }
    func clear() {
        os_unfair_lock_lock(lock)
        indexByKey.removeAll(keepingCapacity: true)
        nodes.removeAll(keepingCapacity: true)
        head = -1
        tail = -1
        os_unfair_lock_unlock(lock)
    }
}
private let inlineCache = InlineLRUCache(limit: 4096)
private let bareURLPrecedingChars: Set<Character> = Set("([:：，。、；！？（「『【《") // i18n:allow-cjk
private let bareURLTrailingPunct: Set<Character> = Set(".,;:!?。，；：！？、）】」』》\"'") // i18n:allow-cjk

private enum SafeInlineTagKind {
    case sup, sub, u, s, del, b, strong, i, em, code, kbd, mark
    var exhaustedBit: UInt16 {
        switch self {
        case .b: return 1 << 1
        case .strong: return 1 << 2
        case .i: return 1 << 3
        case .em: return 1 << 4
        case .s: return 1 << 5
        case .del: return 1 << 6
        case .u: return 1 << 7
        case .code: return 1 << 8
        case .kbd: return 1 << 9
        case .sup: return 1 << 10
        case .sub: return 1 << 11
        case .mark: return 1 << 12
        }
    }
    private static let tagSupBytes: [UInt8] = [115, 117, 112]
    private static let tagSubBytes: [UInt8] = [115, 117, 98]
    private static let tagUBytes: [UInt8] = [117]
    private static let tagSBytes: [UInt8] = [115]
    private static let tagDelBytes: [UInt8] = [100, 101, 108]
    private static let tagBBytes: [UInt8] = [98]
    static let tagStrongBytes: [UInt8] = [115, 116, 114, 111, 110, 103]
    private static let tagIBytes: [UInt8] = [105]
    private static let tagEmBytes: [UInt8] = [101, 109]
    static let tagCodeBytes: [UInt8] = [99, 111, 100, 101]
    private static let tagKbdBytes: [UInt8] = [107, 98, 100]
    static let tagMarkBytes: [UInt8] = [109, 97, 114, 107]
    static let tagAnchorBytes: [UInt8] = [97]
    var tagBytes: [UInt8] {
        switch self {
        case .sup: return Self.tagSupBytes
        case .sub: return Self.tagSubBytes
        case .u: return Self.tagUBytes
        case .s: return Self.tagSBytes
        case .del: return Self.tagDelBytes
        case .b: return Self.tagBBytes
        case .strong: return Self.tagStrongBytes
        case .i: return Self.tagIBytes
        case .em: return Self.tagEmBytes
        case .code: return Self.tagCodeBytes
        case .kbd: return Self.tagKbdBytes
        case .mark: return Self.tagMarkBytes
        }
    }
}

extension MarkdownText {
    static func clearInlineCache() {
        inlineCache.clear()
    }
    static func hasCachedInline(_ src: String, palette: Palette, colorTag: UInt8 = 1, mathBaseSize: CGFloat = AppFont.body) -> Bool {
        let key = InlineCacheKey(lang: L.lang, isDark: palette.dark, mathSize: Int(mathBaseSize.rounded()), colorTag: colorTag, colorDesc: "", src: src)
        return inlineCache.contains(key)
    }
    @inline(__always) private static func isASCIILetterByte(_ b: UInt8) -> Bool { (b >= 65 && b <= 90) || (b >= 97 && b <= 122) }
    @inline(__always) private static func asciiLowerByte(_ b: UInt8) -> UInt8 { (b >= 65 && b <= 90) ? (b &+ 32) : b }
    @inline(__always) private static func isASCIIWSByte(_ b: UInt8) -> Bool { b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C }
    @inline(__always) private static func isASCIIWordByte(_ b: UInt8) -> Bool {
        (b >= 65 && b <= 90) || (b >= 97 && b <= 122) || (b >= 48 && b <= 57) || b == 95
    }
    @inline(__always) private static func isInlineEscapableASCII(_ b: UInt8) -> Bool {
        // \`*_{}[]()#+-.!|>~$
        switch b {
        case 92, 96, 42, 95, 123, 125, 91, 93, 40, 41, 35, 43, 45, 46, 33, 124, 62, 126, 36:
            return true
        default:
            return false
        }
    }
    @inline(__always) private static func isWhitespaceAt(_ src: String, _ u: String.UTF8View, _ idx: String.Index) -> Bool {
        let b = u[idx]
        if b < 0x80 { return isASCIIWSByte(b) }
        return src[idx].isWhitespace
    }
    @inline(__always) private static func isWhitespaceBefore(_ src: String, _ u: String.UTF8View, _ idx: String.Index) -> Bool {
        guard idx > u.startIndex else { return false }
        let prev = u.index(before: idx)
        let b = u[prev]
        if b < 0x80 { return isASCIIWSByte(b) }
        return src[src.index(before: idx)].isWhitespace
    }
    @inline(__always) private static func isWordCharAt(_ src: String, _ u: String.UTF8View, _ idx: String.Index) -> Bool {
        guard idx < u.endIndex else { return false }
        let b = u[idx]
        if b < 0x80 { return isASCIIWordByte(b) }
        let ch = src[idx]
        return ch.isLetter || ch.isNumber
    }
    @inline(__always) private static func isWordCharBefore(_ src: String, _ u: String.UTF8View, _ idx: String.Index) -> Bool {
        guard idx > u.startIndex else { return false }
        let prev = u.index(before: idx)
        let b = u[prev]
        if b < 0x80 { return isASCIIWordByte(b) }
        let ch = src[src.index(before: idx)]
        return ch.isLetter || ch.isNumber
    }
    @inline(__always) private static func isNumberAt(_ src: String, _ u: String.UTF8View, _ idx: String.Index) -> Bool {
        guard idx < u.endIndex else { return false }
        let b = u[idx]
        if b < 0x80 { return b >= 48 && b <= 57 }
        return src[idx].isNumber
    }
    @inline(__always) private static func isBareURLPreceding(_ src: String, _ u: String.UTF8View, before idx: String.Index) -> Bool {
        if idx == u.startIndex { return true }
        let prev = u.index(before: idx)
        let b = u[prev]
        if b < 0x80 {
            return isASCIIWSByte(b) || b == 0x28 /* ( */ || b == 0x5B /* [ */ || b == 0x3A /* : */
        }
        let ch = src[src.index(before: idx)]
        return ch.isWhitespace || bareURLPrecedingChars.contains(ch)
    }
    @inline(__always) private static func asciiLower(_ ch: Character) -> UInt8? { guard let v = ch.asciiValue else { return nil }; if v >= 65 && v <= 90 { return v + 32 }; return v }
    private static func isBrTagUTF8(_ src: String, _ u: String.UTF8View, start: String.Index, gtIdx: String.Index) -> Bool {
        let i1 = u.index(after: start)
        guard i1 < gtIdx, asciiLowerByte(u[i1]) == 98 /* b */ else { return false }
        let i2 = u.index(after: i1)
        guard i2 < gtIdx, asciiLowerByte(u[i2]) == 114 /* r */ else { return false }
        var p = u.index(after: i2)
        while p < gtIdx {
            let b = u[p]
            if b < 0x80 {
                if isASCIIWSByte(b) { p = u.index(after: p); continue }
                break
            } else if src[p].isWhitespace {
                p = src.index(after: p); continue
            } else {
                break
            }
        }
        if p < gtIdx && u[p] == 0x2F /* / */ { p = u.index(after: p) }
        return p == gtIdx
    }
    private static func matchASCIIPrefixLowerUTF8(_ u: String.UTF8View, from start: String.Index, limit: String.Index, bytes: [UInt8]) -> Bool {
        var p = start
        for target in bytes {
            guard p < limit, asciiLowerByte(u[p]) == target else { return false }
            p = u.index(after: p)
        }
        return true
    }
    private static let httpsPrefixBytes: [UInt8] = [104, 116, 116, 112, 115, 58, 47, 47]
    private static let httpPrefixBytes: [UInt8] = [104, 116, 116, 112, 58, 47, 47]
    private static let mailtoPrefixBytes: [UInt8] = [109, 97, 105, 108, 116, 111, 58]
    private static let filePrefixBytes: [UInt8] = [102, 105, 108, 101, 58, 47, 47]
    private static func extractAutolinkUTF8(_ src: String, _ u: String.UTF8View, start: String.Index, gtIdx: String.Index) -> String? {
        let s = u.index(after: start)
        guard s < gtIdx else { return nil }
        let matchedPrefix =
            matchASCIIPrefixLowerUTF8(u, from: s, limit: gtIdx, bytes: httpsPrefixBytes) ||
            matchASCIIPrefixLowerUTF8(u, from: s, limit: gtIdx, bytes: httpPrefixBytes) ||
            matchASCIIPrefixLowerUTF8(u, from: s, limit: gtIdx, bytes: mailtoPrefixBytes) ||
            matchASCIIPrefixLowerUTF8(u, from: s, limit: gtIdx, bytes: filePrefixBytes)
        guard matchedPrefix else { return nil }
        var p = s
        while p < gtIdx {
            let b = u[p]
            if b < 0x80 {
                if isASCIIWSByte(b) { return nil }
                p = u.index(after: p)
            } else {
                if src[p].isWhitespace { return nil }
                p = src.index(after: p)
            }
        }
        return String(src[s..<gtIdx])
    }
    private static func classifySafeInlineTagUTF8(_ u: String.UTF8View, start: String.Index, end: String.Index) -> SafeInlineTagKind? {
        let len = u.distance(from: start, to: end)
        switch len {
        case 1:
            switch asciiLowerByte(u[start]) {
            case 98: return .b
            case 105: return .i
            case 115: return .s
            case 117: return .u
            default: return nil
            }
        case 2:
            if asciiLowerByte(u[start]) == 101 && asciiLowerByte(u[u.index(after: start)]) == 109 { return .em }
            return nil
        case 3:
            let b0 = asciiLowerByte(u[start])
            let i1 = u.index(after: start)
            let b1 = asciiLowerByte(u[i1])
            let b2 = asciiLowerByte(u[u.index(after: i1)])
            if b0 == 115 && b1 == 117 {
                if b2 == 112 { return .sup }
                if b2 == 98 { return .sub }
            } else if b0 == 100 && b1 == 101 && b2 == 108 {
                return .del
            } else if b0 == 107 && b1 == 98 && b2 == 100 {
                return .kbd
            }
            return nil
        case 4:
            if matchASCIIPrefixLowerUTF8(u, from: start, limit: end, bytes: SafeInlineTagKind.tagCodeBytes) { return .code }
            if matchASCIIPrefixLowerUTF8(u, from: start, limit: end, bytes: SafeInlineTagKind.tagMarkBytes) { return .mark }
            return nil
        case 6:
            if matchASCIIPrefixLowerUTF8(u, from: start, limit: end, bytes: SafeInlineTagKind.tagStrongBytes) { return .strong }
            return nil
        default:
            return nil
        }
    }
    private static func isNumericOnlyUTF8(_ u: String.UTF8View, start: String.Index, end: String.Index) -> Bool {
        guard start < end else { return false }
        var p = start
        var digitsBefore = 0
        while p < end {
            let b = u[p]
            if b >= 48 && b <= 57 { digitsBefore += 1; p = u.index(after: p) } else { break }
        }
        guard digitsBefore > 0 else { return false }
        if p == end { return true }
        let sep = u[p]
        if sep == 0x2E /* . */ || sep == 0x2C /* , */ {
            p = u.index(after: p)
            var digitsAfter = 0
            while p < end {
                let b = u[p]
                if b >= 48 && b <= 57 { digitsAfter += 1; p = u.index(after: p) } else { break }
            }
            return digitsAfter > 0 && p == end
        }
        return false
    }
    private static func findClosingHTMLTagUTF8(_ u: String.UTF8View, from start: String.Index, tagBytes: [UInt8]) -> (closeStart: String.Index, closeEnd: String.Index)? {
        let tagLen = tagBytes.count
        if tagLen > 0, let fast: (Int, Int)? = u.withContiguousStorageIfAvailable({ buf -> (Int, Int)? in
            guard let base = buf.baseAddress else { return nil }
            let n = buf.count
            var pos = u.distance(from: u.startIndex, to: start)
            while pos < n {
                guard let hit = memchr(base.advanced(by: pos), 0x3C /* < */, n - pos) else { return nil }
                let idx = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                let afterLt = idx &+ 1
                if afterLt < n && base[afterLt] == 0x2F /* / */ {
                    let p = afterLt &+ 1
                    let closeGt = p &+ tagLen
                    if closeGt < n && base[closeGt] == 0x3E /* > */ {
                        var matched = true
                        for k in 0..<tagLen {
                            if asciiLowerByte(base[p &+ k]) != tagBytes[k] { matched = false; break }
                        }
                        if matched {
                            return (idx, closeGt &+ 1)
                        }
                    }
                }
                pos = afterLt
            }
            return nil
        }) {
            if let (cs, ce) = fast {
                return (u.index(u.startIndex, offsetBy: cs), u.index(u.startIndex, offsetBy: ce))
            }
            return nil
        }
        let end = u.endIndex
        var j = start
        while j < end {
            if u[j] == 0x3C /* < */ {
                let slash = u.index(after: j)
                if slash < end && u[slash] == 0x2F /* / */ {
                    var p = u.index(after: slash)
                    var k = 0
                    var matched = true
                    while k < tagLen {
                        if p >= end || asciiLowerByte(u[p]) != tagBytes[k] { matched = false; break }
                        p = u.index(after: p)
                        k += 1
                    }
                    if matched && p < end && u[p] == 0x3E /* > */ {
                        return (j, u.index(after: p))
                    }
                }
            }
            j = u.index(after: j)
        }
        return nil
    }
    private static func extractSafeAnchorHrefUTF8(_ src: String, _ u: String.UTF8View, from start: String.Index, gtIdx: String.Index) -> String? {
        var p = start
        while p < gtIdx {
            if asciiLowerByte(u[p]) == 104 /* h */ {
                let p1 = u.index(after: p)
                if p1 < gtIdx && asciiLowerByte(u[p1]) == 114 /* r */ {
                    let p2 = u.index(after: p1)
                    if p2 < gtIdx && asciiLowerByte(u[p2]) == 101 /* e */ {
                        let p3 = u.index(after: p2)
                        if p3 < gtIdx && asciiLowerByte(u[p3]) == 102 /* f */ {
                            var q = u.index(after: p3)
                            while q < gtIdx && isWhitespaceAt(src, u, q) { q = u[q] < 0x80 ? u.index(after: q) : src.index(after: q) }
                            if q < gtIdx && u[q] == 0x3D /* = */ {
                                q = u.index(after: q)
                                while q < gtIdx && isWhitespaceAt(src, u, q) { q = u[q] < 0x80 ? u.index(after: q) : src.index(after: q) }
                                if q < gtIdx && (u[q] == 0x22 /* " */ || u[q] == 0x27 /* ' */) {
                                    let quote = u[q]
                                    let valStart = u.index(after: q)
                                    var valEnd = valStart
                                    while valEnd < gtIdx && u[valEnd] != quote { valEnd = u.index(after: valEnd) }
                                    if valEnd < gtIdx && valEnd > valStart {
                                        var s = valStart
                                        var e = valEnd
                                        while s < e && isWhitespaceAt(src, u, s) { s = u[s] < 0x80 ? u.index(after: s) : src.index(after: s) }
                                        while e > s && isWhitespaceBefore(src, u, e) {
                                            let prev = u.index(before: e)
                                            e = u[prev] < 0x80 ? prev : src.index(before: e)
                                        }
                                        return s < e ? String(src[s..<e]) : ""
                                    }
                                }
                            }
                        }
                    }
                }
            }
            p = u.index(after: p)
        }
        return nil
    }
    static func extractSafeAnchorHref(in chars: [Character], from start: Int, gtIdx: Int) -> String? {
        var p = start
        while p + 5 < gtIdx {
            if asciiLower(chars[p]) == 104, // h
               asciiLower(chars[p + 1]) == 114, // r
               asciiLower(chars[p + 2]) == 101, // e
               asciiLower(chars[p + 3]) == 102 { // f
                var q = p + 4
                while q < gtIdx && chars[q].isWhitespace { q += 1 }
                if q < gtIdx && chars[q] == "=" {
                    q += 1
                    while q < gtIdx && chars[q].isWhitespace { q += 1 }
                    if q < gtIdx && (chars[q] == "\"" || chars[q] == "'") {
                        let quote = chars[q]
                        let valStart = q + 1
                        var valEnd = valStart
                        while valEnd < gtIdx && chars[valEnd] != quote { valEnd += 1 }
                        if valEnd < gtIdx && valEnd > valStart {
                            var s = valStart
                            var e = valEnd
                            while s < e && chars[s].isWhitespace { s += 1 }
                            while e > s && chars[e - 1].isWhitespace { e -= 1 }
                            return s < e ? String(chars[s..<e]) : ""
                        }
                    }
                }
            }
            p += 1
        }
        return nil
    }
    static func matchSafeAnchor(_ src: String) -> (href: String, inner: String, length: Int)? {
        let u = src.utf8
        let end = u.endIndex
        guard u.count >= 11 else { return nil }
        let i0 = u.startIndex
        guard u[i0] == 0x3C /* < */ else { return nil }
        let i1 = u.index(after: i0)
        guard asciiLowerByte(u[i1]) == 97 /* a */ else { return nil }
        let i2 = u.index(after: i1)
        guard isWhitespaceAt(src, u, i2) else { return nil }
        let afterWs = u[i2] < 0x80 ? u.index(after: i2) : src.index(after: i2)
        var gtIdx: String.Index? = nil
        var j = afterWs
        while j < end {
            if u[j] == 0x3E /* > */ { gtIdx = j; break }
            j = u.index(after: j)
        }
        guard let gt = gtIdx,
              let href = extractSafeAnchorHrefUTF8(src, u, from: afterWs, gtIdx: gt),
              let (closeStart, closeEnd) = findClosingHTMLTagUTF8(u, from: u.index(after: gt), tagBytes: SafeInlineTagKind.tagAnchorBytes) else { return nil }
        return (href, String(src[u.index(after: gt)..<closeStart]), src.distance(from: src.startIndex, to: closeEnd))
    }
    private static func resolvedLinkURL(_ rawHref: String) -> URL? { switch WorkspaceLinkResolver.classifyHref(rawHref, allowMailto: true) { case .external: return WorkspaceLinkResolver.makeExternalURL(rawHref); case .file: return WorkspaceLinkResolver.makeInternalFileURL(rawHref); case .unsafe: return nil } }
    private static let inlineSyntaxLUT: [UInt8] = {
        var t = [UInt8](repeating: 0, count: 256)
        for b: UInt8 in [92, 96, 60, 33, 91, 36, 42, 95, 126] { t[Int(b)] = 1 } // \ ` < ! [ $ * _ ~
        t[104] = 2 // 'h'
        return t
    }()
    private static func hasNoInlineSyntax(_ src: String) -> Bool {
        inlineSyntaxLUT.withUnsafeBufferPointer { lut in
            guard let lutBase = lut.baseAddress else { return true }
            func scan(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
                let n = buf.count
                guard let base = buf.baseAddress, n > 0 else { return true }
                var i = 0
                while i < n {
                    let tag = lutBase[Int(base[i])]
                    if tag != 0 {
                        if tag == 1 { return false }
                        if i + 7 < n && base[i + 1] == 116 && base[i + 2] == 116 && base[i + 3] == 112 {
                            if (base[i + 4] == 58 && base[i + 5] == 47 && base[i + 6] == 47) ||
                               (base[i + 4] == 115 && base[i + 5] == 58 && base[i + 6] == 47 && base[i + 7] == 47) {
                                return false
                            }
                        }
                    }
                    i &+= 1
                }
                return true
            }
            if let res = src.utf8.withContiguousStorageIfAvailable(scan) { return res }
            return Array(src.utf8).withUnsafeBufferPointer(scan)
        }
    }
    static func buildInlineAttributed(_ src: String, palette: Palette, baseColor: Color, mathBaseSize: CGFloat = AppFont.body, depth: Int = 0, colorTag: UInt8 = 0, useCache: Bool = true) -> AttributedString {
        var result = AttributedString()
        if src.isEmpty { return result }
        if depth > 8 { var plain = AttributedString(src); plain.foregroundColor = baseColor; return plain }
        let cacheKey: InlineCacheKey?
        if useCache && depth == 0 {
            cacheKey = InlineCacheKey(
                lang: L.lang,
                isDark: palette.dark,
                mathSize: Int(mathBaseSize.rounded()),
                colorTag: colorTag,
                colorDesc: colorTag == 0 ? baseColor.description : "",
                src: src
            )
        } else {
            cacheKey = nil
        }
        if let cacheKey, let cached = inlineCache.get(cacheKey) {
            return cached
        }
        if hasNoInlineSyntax(src) {
            var plain = AttributedString(src)
            plain.foregroundColor = baseColor
            if let cacheKey {
                inlineCache.set(cacheKey, value: plain)
            }
            return plain
        }
        let u = src.utf8
        let end = u.endIndex
        var i = u.startIndex
        var plainBuf = ""
        var plainRunStart: String.Index? = nil
        // Bitmask of delimiter kinds already proven to have no closing match in the remainder of `src`:
        // bit 0: ***, bit 1: ___, bit 2: **, bit 3: __, bit 4: ~~, bit 5: *, bit 6: _
        var exhaustedDelims: UInt8 = 0
        // Minimum backtick run length already proven to have no closing run of >= that length in the remainder of `src`.
        var minExhaustedBackticks: Int = Int.max
        // Bitmask of safe HTML inline tags already proven to have no closing match in the remainder of `src`.
        var exhaustedHtmlTags: UInt16 = 0
        // Index up to which no closing ']' exists on the current line (avoids O(N^2) rescan on unclosed '[' runs).
        var noCloseBracketBefore: String.Index? = nil
        // Index up to which no closing '>' exists in the remainder of `src` (avoids O(N*512) rescan on unclosed '<' runs).
        var noCloseAngleBefore: String.Index? = nil
        // Index up to which no closing ')' exists on the current line (avoids O(N^2) rescan on unmatched '(' runs).
        var noCloseParenBefore: String.Index? = nil
        // Lazily computed per-line '(' -> ')' match map when a line contains ')' yet has unmatched '(' opens.
        var lineParenCacheRange: Range<String.Index>? = nil
        var lineParenMatches: [String.Index: String.Index] = [:]
        @inline(__always)
        func resolveMatchingParen(openIdx: String.Index) -> String.Index? {
            if let range = lineParenCacheRange, range.contains(openIdx) {
                return lineParenMatches[openIdx]
            }
            if let stop = noCloseParenBefore, openIdx < stop {
                return nil
            }
            let parenScan = findMatchingParenWithCloseTrackUTF8(src, u, openIdx: openIdx)
            if let found = parenScan.found {
                return found
            }
            if let stop = parenScan.noCloseParenBefore {
                noCloseParenBefore = stop
            } else {
                let built = buildLineParenMatchMapUTF8(src, u, from: openIdx)
                lineParenCacheRange = openIdx..<built.lineEnd
                lineParenMatches = built.matches
            }
            return nil
        }
        @inline(__always)
        func commitPlainRun(upTo limit: String.Index) {
            if let start = plainRunStart {
                if limit > start {
                    plainBuf.append(contentsOf: src[start..<limit])
                }
                plainRunStart = nil
            }
        }
        @inline(__always)
        func flushPlain(upTo limit: String.Index? = nil) {
            let stop = limit ?? i
            if plainBuf.isEmpty {
                if let start = plainRunStart {
                    plainRunStart = nil
                    if stop > start {
                        var a = AttributedString(src[start..<stop])
                        a.foregroundColor = baseColor
                        result.append(a)
                    }
                }
                return
            }
            commitPlainRun(upTo: stop)
            var a = AttributedString(plainBuf)
            a.foregroundColor = baseColor
            result.append(a)
            plainBuf.removeAll(keepingCapacity: true)
        }
        func appendStyled(_ sub: String, bold: Bool = false, italic: Bool = false, strike: Bool = false, underline: Bool = false) {
            if hasNoInlineSyntax(sub) {
                var a = AttributedString(sub)
                a.foregroundColor = strike ? palette.text2 : baseColor
                if bold || italic {
                    var intent: InlinePresentationIntent = []
                    if bold { intent.insert(.stronglyEmphasized) }
                    if italic { intent.insert(.emphasized) }
                    a.inlinePresentationIntent = intent
                }
                if strike { a.strikethroughStyle = .single }
                if underline { a.underlineStyle = .single }
                result.append(a)
                return
            }
            var inner = buildInlineAttributed(sub, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
            for run in inner.runs {
                if bold { inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.stronglyEmphasized) }
                if italic { inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.emphasized) }
                if strike { inner[run.range].strikethroughStyle = .single; inner[run.range].foregroundColor = palette.text2 }
                if underline { inner[run.range].underlineStyle = .single }
            }
            result.append(inner)
        }
        while i < end {
            let b = u[i]
            if b >= 0x80 {
                if plainRunStart == nil { plainRunStart = i }
                i = u.index(after: i)
                while i < end && u[i] >= 0x80 { i = u.index(after: i) }
                continue
            }
            if b == 0x5C /* \ */ {
                let next = u.index(after: i)
                if next < end && isInlineEscapableASCII(u[next]) {
                    commitPlainRun(upTo: i)
                    let afterEsc = u.index(after: next)
                    plainBuf.append(contentsOf: src[next..<afterEsc])
                    i = afterEsc
                    continue
                }
            }
            if b == 0x60 /* ` */ {
                var ticks = 0
                var tIdx = i
                while tIdx < end && u[tIdx] == 0x60 { ticks += 1; tIdx = u.index(after: tIdx) }
                if ticks >= minExhaustedBackticks {
                    if plainRunStart == nil { plainRunStart = i }
                    i = tIdx
                    continue
                }
                if let closeIdx = findByteRunUTF8(u, from: tIdx, byte: 0x60, count: ticks) {
                    flushPlain()
                    var content = String(src[tIdx..<closeIdx])
                    if ticks >= 2, content.hasPrefix(" "), content.hasSuffix(" "), !content.trimmingCharacters(in: .whitespaces).isEmpty {
                        content = String(content.dropFirst().dropLast())
                    }
                    var codeAttr = AttributedString(content)
                    codeAttr.font = AppFont.font(.secondary, design: .monospaced)
                    codeAttr.inlinePresentationIntent = .code
                    codeAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06)
                    codeAttr.foregroundColor = baseColor
                    result.append(codeAttr)
                    i = u.index(closeIdx, offsetBy: ticks)
                    continue
                } else if ticks < minExhaustedBackticks {
                    minExhaustedBackticks = ticks
                }
            }
            if b == 0x3C /* < */ {
                let i1 = u.index(after: i)
                if i1 < end && isASCIILetterByte(u[i1]) && (noCloseAngleBefore == nil || i1 >= noCloseAngleBefore!) {
                    var gtIdx: String.Index? = nil
                    var j = u.index(after: i1)
                    var steps = 0
                    while j < end && steps < 512 {
                        if u[j] == 0x3E /* > */ { gtIdx = j; break }
                        j = u.index(after: j)
                        steps += 1
                    }
                    if gtIdx == nil && j == end {
                        noCloseAngleBefore = end
                    }
                    if let gtIdx {
                        if isBrTagUTF8(src, u, start: i, gtIdx: gtIdx) {
                            commitPlainRun(upTo: i)
                            plainBuf.append("\n")
                            i = u.index(after: gtIdx)
                            continue
                        }
                        if let urlStr = extractAutolinkUTF8(src, u, start: i, gtIdx: gtIdx), let url = resolvedLinkURL(urlStr) {
                            flushPlain()
                            var linkAttr = AttributedString(urlStr)
                            linkAttr.link = url
                            linkAttr.foregroundColor = palette.accent
                            linkAttr.underlineStyle = .single
                            result.append(linkAttr)
                            i = u.index(after: gtIdx)
                            continue
                        }
                        var tagEnd = i1
                        while tagEnd < gtIdx && isASCIILetterByte(u[tagEnd]) { tagEnd = u.index(after: tagEnd) }
                        if u.distance(from: i1, to: tagEnd) == 1 && asciiLowerByte(u[i1]) == 97 /* a */,
                           tagEnd < gtIdx, isWhitespaceAt(src, u, tagEnd),
                           (exhaustedHtmlTags & 1) == 0 {
                            if let (closeStart, closeEnd) = findClosingHTMLTagUTF8(u, from: u.index(after: gtIdx), tagBytes: SafeInlineTagKind.tagAnchorBytes) {
                                if let anchorHref = extractSafeAnchorHrefUTF8(src, u, from: u[tagEnd] < 0x80 ? u.index(after: tagEnd) : src.index(after: tagEnd), gtIdx: gtIdx) {
                                    let anchorInner = String(src[u.index(after: gtIdx)..<closeStart])
                                    flushPlain()
                                    if let url = resolvedLinkURL(anchorHref) {
                                        var linkAttr = buildInlineAttributed(anchorInner, palette: palette, baseColor: palette.accent, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: 3, useCache: useCache)
                                        for run in linkAttr.runs {
                                            linkAttr[run.range].link = url
                                            linkAttr[run.range].foregroundColor = palette.accent
                                            linkAttr[run.range].underlineStyle = .single
                                        }
                                        result.append(linkAttr)
                                    } else {
                                        result.append(buildInlineAttributed(anchorInner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache))
                                    }
                                    i = closeEnd
                                    continue
                                }
                            } else {
                                exhaustedHtmlTags |= 1
                            }
                        } else if tagEnd == gtIdx,
                                  let tagKind = classifySafeInlineTagUTF8(u, start: i1, end: tagEnd),
                                  (exhaustedHtmlTags & tagKind.exhaustedBit) == 0 {
                            if let (closeStart, closeEnd) = findClosingHTMLTagUTF8(u, from: u.index(after: gtIdx), tagBytes: tagKind.tagBytes) {
                                let inner = String(src[u.index(after: gtIdx)..<closeStart])
                                flushPlain()
                                switch tagKind {
                                case .code, .kbd:
                                    var tagAttr = AttributedString(inner)
                                    tagAttr.font = AppFont.font(.secondary, design: .monospaced)
                                    tagAttr.inlinePresentationIntent = .code
                                    tagAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06)
                                    tagAttr.foregroundColor = baseColor
                                    result.append(tagAttr)
                                case .sup, .sub:
                                    var scriptAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
                                    let scale = max(1.0, mathBaseSize / AppFont.body)
                                    let offset: CGFloat = (tagKind == .sup ? 5 : -3) * scale
                                    for run in scriptAttr.runs {
                                        scriptAttr[run.range].font = AppFont.font(.caption)
                                        scriptAttr[run.range].baselineOffset = offset
                                    }
                                    result.append(scriptAttr)
                                case .mark:
                                    var markAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
                                    for run in markAttr.runs { markAttr[run.range].backgroundColor = palette.s2 }
                                    result.append(markAttr)
                                case .b, .strong: appendStyled(inner, bold: true)
                                case .i, .em: appendStyled(inner, italic: true)
                                case .s, .del: appendStyled(inner, strike: true)
                                case .u: appendStyled(inner, underline: true)
                                }
                                i = closeEnd
                                continue
                            } else {
                                exhaustedHtmlTags |= tagKind.exhaustedBit
                            }
                        }
                    }
                }
            }
            if b == 0x21 /* ! */ {
                let i1 = u.index(after: i)
                if i1 < end && u[i1] == 0x5B /* [ */ {
                    let afterBracket = u.index(after: i1)
                    if noCloseBracketBefore == nil || afterBracket >= noCloseBracketBefore! {
                        let scan = findSingleByteWithLineStopUTF8(src, u, from: afterBracket, target: 0x5D /* ] */)
                        if let closeB = scan.found {
                            let afterCloseB = u.index(after: closeB)
                            if afterCloseB < end && u[afterCloseB] == 0x28 /* ( */ {
                                if let closeP = resolveMatchingParen(openIdx: afterCloseB) {
                                    var altStart = afterBracket
                                    var altEnd = closeB
                                    while altStart < altEnd && isWhitespaceAt(src, u, altStart) { altStart = u[altStart] < 0x80 ? u.index(after: altStart) : src.index(after: altStart) }
                                    while altEnd > altStart && isWhitespaceBefore(src, u, altEnd) {
                                        let prev = u.index(before: altEnd)
                                        altEnd = u[prev] < 0x80 ? prev : src.index(before: altEnd)
                                    }
                                    let alt = altStart < altEnd ? String(src[altStart..<altEnd]) : ""
                                    var urlStart = u.index(after: afterCloseB)
                                    while urlStart < closeP && isWhitespaceAt(src, u, urlStart) { urlStart = u[urlStart] < 0x80 ? u.index(after: urlStart) : src.index(after: urlStart) }
                                    var urlEnd = urlStart
                                    while urlEnd < closeP && !isWhitespaceAt(src, u, urlEnd) { urlEnd = u[urlEnd] < 0x80 ? u.index(after: urlEnd) : src.index(after: urlEnd) }
                                    let urlStr = urlStart < urlEnd ? String(src[urlStart..<urlEnd]) : ""
                                    flushPlain()
                                    let label = alt.isEmpty ? L.t("mdImageFallback") : L.t("mdImageFallbackAlt", ["alt": alt])
                                    var imgAttr = AttributedString(label)
                                    if ImageGalleryBuilder.isSafeMarkdownImageURL(urlStr), let previewLink = makeMarkdownImagePreviewLink(url: urlStr, alt: alt) {
                                        imgAttr.link = previewLink
                                        imgAttr.foregroundColor = palette.accent
                                        imgAttr.underlineStyle = .single
                                    } else if let url = URL(string: urlStr), WorkspaceLinkResolver.classifyHref(urlStr, allowMailto: false) == .external {
                                        imgAttr.link = url
                                        imgAttr.foregroundColor = palette.accent
                                        imgAttr.underlineStyle = .single
                                    } else {
                                        imgAttr.foregroundColor = palette.text2
                                        imgAttr.backgroundColor = palette.s1
                                    }
                                    result.append(imgAttr)
                                    i = u.index(after: closeP)
                                    continue
                                }
                            }
                        } else {
                            noCloseBracketBefore = scan.stoppedAt
                        }
                    }
                }
            }
            if b == 0x5B /* [ */ {
                let i1 = u.index(after: i)
                if i1 < end && u[i1] == 0x5E /* ^ */ {
                    let idStart = u.index(after: i1)
                    var closeIdx: String.Index? = nil
                    var j = idStart
                    var steps = 0
                    while j < end && steps < 126 {
                        let jb = u[j]
                        if jb == 0x0A /* \n */ { break }
                        if jb == 0x5D /* ] */ {
                            let afterClose = u.index(after: j)
                            if j > idStart && !(afterClose < end && u[afterClose] == 0x3A /* : */) { closeIdx = j }
                            break
                        }
                        j = u.index(after: j)
                        steps += 1
                    }
                    if let closeIdx {
                        let id = String(src[idStart..<closeIdx])
                        flushPlain()
                        var fnAttr = AttributedString("[\(id)]")
                        let fnScale = max(1.0, mathBaseSize / AppFont.body)
                        fnAttr.font = AppFont.font(.caption, weight: .semibold)
                        fnAttr.foregroundColor = palette.text2
                        fnAttr.baselineOffset = 4 * fnScale
                        result.append(fnAttr)
                        i = u.index(after: closeIdx)
                        continue
                    }
                }
                if noCloseBracketBefore == nil || i1 >= noCloseBracketBefore! {
                    let scan = findSingleByteWithLineStopUTF8(src, u, from: i1, target: 0x5D /* ] */)
                    if let closeB = scan.found {
                        let afterCloseB = u.index(after: closeB)
                        if afterCloseB < end && u[afterCloseB] == 0x28 /* ( */ {
                            if let closeP = resolveMatchingParen(openIdx: afterCloseB) {
                                let label = String(src[i1..<closeB])
                                let rawTarget = String(src[u.index(after: afterCloseB)..<closeP])
                                let urlStr = WorkspaceLinkResolver.parseLinkTarget(rawTarget)
                                if let url = resolvedLinkURL(urlStr) {
                                    flushPlain()
                                    var linkAttr = buildInlineAttributed(label, palette: palette, baseColor: palette.accent, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: 3, useCache: useCache)
                                    for run in linkAttr.runs {
                                        linkAttr[run.range].link = url
                                        linkAttr[run.range].foregroundColor = palette.accent
                                        linkAttr[run.range].underlineStyle = .single
                                    }
                                    result.append(linkAttr)
                                    i = u.index(after: closeP)
                                    continue
                                }
                            }
                        }
                    } else {
                        noCloseBracketBefore = scan.stoppedAt
                    }
                }
            }
            if b == 0x24 /* $ */ {
                let prevIsDollar = i > u.startIndex && u[u.index(before: i)] == 0x24
                let i1 = u.index(after: i)
                if !prevIsDollar && i1 < end && u[i1] != 0x24 && !isWhitespaceAt(src, u, i1) {
                    var mathEnd: String.Index? = nil
                    var j = i1
                    while j < end {
                        let jb = u[j]
                        if jb == 0x5C /* \ */ {
                            let afterSlash = u.index(after: j)
                            if afterSlash < end {
                                j = u[afterSlash] < 0x80 ? u.index(after: afterSlash) : src.index(after: afterSlash)
                                continue
                            }
                        }
                        if jb == 0x0A /* \n */ { break }
                        if jb == 0x24 /* $ */ {
                            let afterEnd = u.index(after: j)
                            if j > i1 && !isWhitespaceBefore(src, u, j) && !isNumberAt(src, u, afterEnd) {
                                mathEnd = j
                            }
                            break
                        }
                        j = u.index(after: j)
                    }
                    if let mathEnd, !isNumericOnlyUTF8(u, start: i1, end: mathEnd) {
                        let expr = String(src[i1..<mathEnd])
                        flushPlain()
                        var padL = AttributedString(" ")
                        padL.backgroundColor = palette.s1
                        result.append(padL)
                        var mathAttr = renderMathAttributed(expr, baseColor: baseColor, baseSize: mathBaseSize, colorTag: colorTag)
                        for run in mathAttr.runs { mathAttr[run.range].backgroundColor = palette.s1 }
                        result.append(mathAttr)
                        var padR = AttributedString(" ")
                        padR.backgroundColor = palette.s1
                        result.append(padR)
                        i = u.index(after: mathEnd)
                        continue
                    }
                }
            }
            if b == 0x2A /* * */ || b == 0x5F /* _ */ {
                let isUnder = (b == 0x5F)
                let i1 = u.index(after: i)
                let i2 = i1 < end ? u.index(after: i1) : end
                let i3 = i2 < end ? u.index(after: i2) : end
                if i2 < end && u[i1] == b && u[i2] == b && i3 < end && !isWhitespaceAt(src, u, i3) {
                    let bit: UInt8 = isUnder ? 2 : 1
                    if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordCharBefore(src, u, i)) {
                        if let closeIdx = findClosingDelimUTF8(src, u, from: i3, delimByte: b, count: 3, checkWord: isUnder) {
                            flushPlain()
                            appendStyled(String(src[i3..<closeIdx]), bold: true, italic: true)
                            i = u.index(closeIdx, offsetBy: 3)
                            continue
                        } else {
                            exhaustedDelims |= bit
                        }
                    }
                }
                if i1 < end && u[i1] == b && i2 < end && !isWhitespaceAt(src, u, i2) {
                    let bit: UInt8 = isUnder ? 8 : 4
                    if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordCharBefore(src, u, i)) {
                        if let closeIdx = findClosingDelimUTF8(src, u, from: i2, delimByte: b, count: 2, checkWord: isUnder) {
                            flushPlain()
                            appendStyled(String(src[i2..<closeIdx]), bold: true)
                            i = u.index(closeIdx, offsetBy: 2)
                            continue
                        } else {
                            exhaustedDelims |= bit
                        }
                    }
                }
                if i1 < end && !isWhitespaceAt(src, u, i1) && u[i1] != b {
                    let bit: UInt8 = isUnder ? 64 : 32
                    if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordCharBefore(src, u, i)) {
                        if let closeIdx = findClosingDelimUTF8(src, u, from: i1, delimByte: b, count: 1, checkWord: isUnder) {
                            flushPlain()
                            appendStyled(String(src[i1..<closeIdx]), italic: true)
                            i = u.index(after: closeIdx)
                            continue
                        } else {
                            exhaustedDelims |= bit
                        }
                    }
                }
            }
            if b == 0x7E /* ~ */ {
                let i1 = u.index(after: i)
                if i1 < end && u[i1] == 0x7E {
                    let i2 = u.index(after: i1)
                    if i2 < end && !isWhitespaceAt(src, u, i2) && (exhaustedDelims & 16) == 0 {
                        if let closeIdx = findClosingDelimUTF8(src, u, from: i2, delimByte: 0x7E, count: 2, checkWord: false) {
                            flushPlain()
                            appendStyled(String(src[i2..<closeIdx]), strike: true)
                            i = u.index(closeIdx, offsetBy: 2)
                            continue
                        } else {
                            exhaustedDelims |= 16
                        }
                    }
                }
            }
            if b == 0x68 /* h */ {
                if hasHTTPPrefixUTF8(u, from: i),
                   isBareURLPreceding(src, u, before: i) {
                    var urlEnd = i
                    while urlEnd < end && u[urlEnd] != 0x3C /* < */ && !isWhitespaceAt(src, u, urlEnd) {
                        urlEnd = u[urlEnd] < 0x80 ? u.index(after: urlEnd) : src.index(after: urlEnd)
                    }
                    let rawUrl = String(src[i..<urlEnd])
                    let (cleanUrl, trailing) = splitTrailingPunct(rawUrl)
                    if cleanUrl.count > 8, let url = WorkspaceLinkResolver.makeExternalURL(cleanUrl) {
                        flushPlain()
                        var linkAttr = AttributedString(cleanUrl)
                        linkAttr.link = url
                        linkAttr.foregroundColor = palette.accent
                        linkAttr.underlineStyle = .single
                        result.append(linkAttr)
                        plainBuf.append(trailing)
                        i = urlEnd
                        continue
                    }
                }
            }
            if plainRunStart == nil { plainRunStart = i }
            i = u.index(after: i)
        }
        flushPlain(upTo: end)
        if let cacheKey {
            inlineCache.set(cacheKey, value: result)
        }
        return result
    }
    private static func hasHTTPPrefixUTF8(_ u: String.UTF8View, from start: String.Index) -> Bool {
        let end = u.endIndex
        var p = u.index(after: start) // caller already verified u[start] == 0x68 ('h')
        guard p < end, u[p] == 0x74 /* t */ else { return false }
        p = u.index(after: p)
        guard p < end, u[p] == 0x74 /* t */ else { return false }
        p = u.index(after: p)
        guard p < end, u[p] == 0x70 /* p */ else { return false }
        p = u.index(after: p)
        guard p < end else { return false }
        if u[p] == 0x73 /* s */ {
            p = u.index(after: p)
            guard p < end else { return false }
        }
        guard u[p] == 0x3A /* : */ else { return false }
        p = u.index(after: p)
        guard p < end, u[p] == 0x2F /* / */ else { return false }
        p = u.index(after: p)
        return p < end && u[p] == 0x2F /* / */
    }
    private static func findByteRunUTF8(_ u: String.UTF8View, from start: String.Index, byte: UInt8, count: Int) -> String.Index? {
        let end = u.endIndex
        guard start < end else { return nil }
        let startOffset = u.distance(from: u.startIndex, to: start)
        let fastOffset: Int?? = u.withContiguousStorageIfAvailable { buf -> Int? in
            guard let base = buf.baseAddress else { return nil }
            let total = buf.count
            var pos = startOffset
            while pos < total {
                guard let hit = memchr(base.advanced(by: pos), Int32(byte), total - pos) else { return nil }
                let idx = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                if count == 1 { return idx }
                var p = idx + 1
                var k = 1
                while k < count && p < total && buf[p] == byte {
                    p &+= 1
                    k &+= 1
                }
                if k == count { return idx }
                pos = idx + 1
            }
            return nil
        }
        if let found = fastOffset {
            return found.map { u.index(u.startIndex, offsetBy: $0) }
        }
        var i = start
        while i < end {
            if u[i] == byte {
                if count == 1 { return i }
                var p = u.index(after: i)
                var k = 1
                while k < count && p < end && u[p] == byte {
                    p = u.index(after: p)
                    k += 1
                }
                if k == count { return i }
            }
            i = u.index(after: i)
        }
        return nil
    }
    private static func findSingleByteWithLineStopUTF8(_ src: String, _ u: String.UTF8View, from start: String.Index, target: UInt8) -> (found: String.Index?, stoppedAt: String.Index) {
        let startOffset = u.distance(from: u.startIndex, to: start)
        let fast: (found: Int?, stoppedAt: Int)? = u.withContiguousStorageIfAvailable { buf -> (found: Int?, stoppedAt: Int) in
            guard let base = buf.baseAddress else { return (nil, buf.count) }
            let n = buf.count
            var i = startOffset
            while i < n {
                let b = base[i]
                if b == 0x5C /* \ */ {
                    let next = i &+ 1
                    if next < n {
                        if base[next] < 0x80 {
                            i = next &+ 1
                        } else {
                            let sIdx = u.index(u.startIndex, offsetBy: next)
                            i = u.distance(from: u.startIndex, to: src.index(after: sIdx))
                        }
                        continue
                    }
                }
                if b == 0x0A /* \n */ { return (nil, i &+ 1) }
                if b == target { return (i, i) }
                i &+= 1
            }
            return (nil, n)
        }
        if let fast {
            return (fast.found.map { u.index(u.startIndex, offsetBy: $0) }, u.index(u.startIndex, offsetBy: fast.stoppedAt))
        }
        let end = u.endIndex
        var i = start
        while i < end {
            let b = u[i]
            if b == 0x5C /* \ */ {
                let next = u.index(after: i)
                if next < end {
                    i = u[next] < 0x80 ? u.index(after: next) : src.index(after: next)
                    continue
                }
            }
            if b == 0x0A /* \n */ { return (nil, u.index(after: i)) }
            if b == target { return (i, i) }
            i = u.index(after: i)
        }
        return (nil, end)
    }
    private static func findMatchingParenWithCloseTrackUTF8(_ src: String, _ u: String.UTF8View, openIdx: String.Index) -> (found: String.Index?, noCloseParenBefore: String.Index?) {
        let startOffset = u.distance(from: u.startIndex, to: openIdx)
        let fast: (found: Int?, noCloseBefore: Int?)? = u.withContiguousStorageIfAvailable { buf -> (found: Int?, noCloseBefore: Int?) in
            guard let base = buf.baseAddress else { return (nil, nil) }
            let n = buf.count
            var depth = 0
            var sawClose = false
            var i = startOffset
            while i < n {
                let b = base[i]
                if b == 0x5C /* \ */ {
                    let next = i &+ 1
                    if next < n {
                        if base[next] < 0x80 {
                            i = next &+ 1
                        } else {
                            let sIdx = u.index(u.startIndex, offsetBy: next)
                            i = u.distance(from: u.startIndex, to: src.index(after: sIdx))
                        }
                        continue
                    }
                }
                if b == 0x0A /* \n */ { return (nil, sawClose ? nil : (i &+ 1)) }
                if b == 0x28 /* ( */ { depth &+= 1 }
                else if b == 0x29 /* ) */ { sawClose = true; depth &-= 1; if depth == 0 { return (i, nil) } }
                i &+= 1
            }
            return (nil, sawClose ? nil : n)
        }
        if let fast {
            return (
                fast.found.map { u.index(u.startIndex, offsetBy: $0) },
                fast.noCloseBefore.map { u.index(u.startIndex, offsetBy: $0) }
            )
        }
        let end = u.endIndex
        var depth = 0
        var sawClose = false
        var i = openIdx
        while i < end {
            let b = u[i]
            if b == 0x5C /* \ */ {
                let next = u.index(after: i)
                if next < end {
                    i = u[next] < 0x80 ? u.index(after: next) : src.index(after: next)
                    continue
                }
            }
            if b == 0x0A /* \n */ { return (nil, sawClose ? nil : u.index(after: i)) }
            if b == 0x28 /* ( */ { depth += 1 }
            else if b == 0x29 /* ) */ { sawClose = true; depth -= 1; if depth == 0 { return (i, nil) } }
            i = u.index(after: i)
        }
        return (nil, sawClose ? nil : end)
    }
    private static func buildLineParenMatchMapUTF8(_ src: String, _ u: String.UTF8View, from start: String.Index) -> (lineEnd: String.Index, matches: [String.Index: String.Index]) {
        let end = u.endIndex
        var matches: [String.Index: String.Index] = [:]
        var stack: [String.Index] = []
        var i = start
        while i < end {
            let b = u[i]
            if b == 0x5C /* \ */ {
                let next = u.index(after: i)
                if next < end {
                    i = u[next] < 0x80 ? u.index(after: next) : src.index(after: next)
                    continue
                }
            }
            if b == 0x0A /* \n */ {
                return (u.index(after: i), matches)
            }
            if b == 0x28 /* ( */ {
                stack.append(i)
            } else if b == 0x29 /* ) */ {
                if let open = stack.popLast() {
                    matches[open] = i
                }
            }
            i = u.index(after: i)
        }
        return (end, matches)
    }
    private static func findClosingDelimUTF8(_ src: String, _ u: String.UTF8View, from start: String.Index, delimByte: UInt8, count: Int, checkWord: Bool) -> String.Index? {
        let startOffset = u.distance(from: u.startIndex, to: start)
        let fast: Int?? = u.withContiguousStorageIfAvailable { buf -> Int? in
            guard let base = buf.baseAddress else { return nil }
            let n = buf.count
            var minExhaustedTicks = Int.max
            var i = startOffset
            while i < n {
                let b = base[i]
                if b == 0x5C /* \ */ {
                    let next = i &+ 1
                    if next < n {
                        if base[next] < 0x80 {
                            i = next &+ 1
                        } else {
                            let sIdx = u.index(u.startIndex, offsetBy: next)
                            i = u.distance(from: u.startIndex, to: src.index(after: sIdx))
                        }
                        continue
                    }
                }
                if b == 0x60 /* ` */ {
                    var ticks = 0
                    var tIdx = i
                    while tIdx < n && base[tIdx] == 0x60 { ticks &+= 1; tIdx &+= 1 }
                    if ticks < minExhaustedTicks {
                        var pos = tIdx
                        var foundClose: Int? = nil
                        while pos < n {
                            guard let hit = memchr(base.advanced(by: pos), 0x60, n - pos) else { break }
                            let idx = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                            if ticks == 1 { foundClose = idx; break }
                            var p = idx &+ 1
                            var k = 1
                            while k < ticks && p < n && base[p] == 0x60 { p &+= 1; k &+= 1 }
                            if k == ticks { foundClose = idx; break }
                            pos = idx &+ 1
                        }
                        if let closeIdx = foundClose {
                            i = closeIdx &+ ticks
                            continue
                        } else {
                            minExhaustedTicks = ticks
                        }
                    }
                }
                if b == delimByte {
                    var p = i &+ 1
                    var k = 1
                    while k < count && p < n && base[p] == delimByte {
                        p &+= 1
                        k &+= 1
                    }
                    if k == count && i > 0 {
                        let prevOK: Bool
                        let pb = base[i &- 1]
                        if pb < 0x80 {
                            prevOK = !isASCIIWSByte(pb)
                        } else {
                            let sIdx = u.index(u.startIndex, offsetBy: i)
                            prevOK = !src[src.index(before: sIdx)].isWhitespace
                        }
                        if prevOK {
                            if !checkWord || p >= n { return i }
                            let nb = base[p]
                            if nb < 0x80 {
                                if !isASCIIWordByte(nb) { return i }
                            } else {
                                let pIdx = u.index(u.startIndex, offsetBy: p)
                                let ch = src[pIdx]
                                if !(ch.isLetter || ch.isNumber) { return i }
                            }
                        }
                    }
                }
                i &+= 1
            }
            return nil
        }
        if let fast {
            return fast.map { u.index(u.startIndex, offsetBy: $0) }
        }
        let end = u.endIndex
        var minExhaustedTicks = Int.max
        var i = start
        while i < end {
            let b = u[i]
            if b == 0x5C /* \ */ {
                let next = u.index(after: i)
                if next < end {
                    i = u[next] < 0x80 ? u.index(after: next) : src.index(after: next)
                    continue
                }
            }
            if b == 0x60 /* ` */ {
                var ticks = 0
                var tIdx = i
                while tIdx < end && u[tIdx] == 0x60 { ticks += 1; tIdx = u.index(after: tIdx) }
                if ticks < minExhaustedTicks {
                    if let closeIdx = findByteRunUTF8(u, from: tIdx, byte: 0x60, count: ticks) {
                        i = u.index(closeIdx, offsetBy: ticks)
                        continue
                    } else {
                        minExhaustedTicks = ticks
                    }
                }
            }
            if b == delimByte {
                var p = u.index(after: i)
                var k = 1
                while k < count && p < end && u[p] == delimByte {
                    p = u.index(after: p)
                    k += 1
                }
                if k == count {
                    if i > u.startIndex && !isWhitespaceBefore(src, u, i) {
                        if !checkWord || !isWordCharAt(src, u, p) {
                            return i
                        }
                    }
                }
            }
            i = u.index(after: i)
        }
        return nil
    }
    static func splitTrailingPunct(_ url: String) -> (String, String) {
        let utf8 = url.utf8
        var cutIdx = utf8.endIndex
        let start = utf8.startIndex
        var parenBalanceComputed = false
        var opens = 0
        var closes = 0
        while cutIdx > start {
            let prevByteIdx = utf8.index(before: cutIdx)
            let b = utf8[prevByteIdx]
            if b < 0x80 {
                switch b {
                case 0x2E, 0x2C, 0x3B, 0x3A, 0x21, 0x3F, 0x22, 0x27: // . , ; : ! ? " '
                    cutIdx = prevByteIdx
                    continue
                case 0x29: // )
                    if !parenBalanceComputed {
                        parenBalanceComputed = true
                        var p = start
                        while p < cutIdx {
                            let c = utf8[p]
                            if c == 0x28 { opens &+= 1 }
                            else if c == 0x29 { closes &+= 1 }
                            p = utf8.index(after: p)
                        }
                    }
                    if closes > opens {
                        closes -= 1
                        cutIdx = prevByteIdx
                        continue
                    }
                    break
                default:
                    break
                }
                break
            } else {
                let prevCharIdx = url.index(before: cutIdx)
                if bareURLTrailingPunct.contains(url[prevCharIdx]) {
                    cutIdx = prevCharIdx
                    continue
                }
                break
            }
        }
        if cutIdx == utf8.endIndex { return (url, "") }
        return (String(url[..<cutIdx]), String(url[cutIdx...]))
    }
}
