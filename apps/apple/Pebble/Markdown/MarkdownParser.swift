import SwiftUI
import os
private final class ParsedBlocksBox {
    let blocks: [MarkdownText.Block]
    let segments: [MarkdownRenderSegment]
    init(_ blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment]? = nil) {
        self.blocks = blocks
        self.segments = segments ?? MarkdownText.groupRenderSegments(blocks)
    }
}
private let parsedCache: NSCache<NSString, ParsedBlocksBox> = { let c = NSCache<NSString, ParsedBlocksBox>(); c.countLimit = 1024; return c }()
private let detailsOpenPrefixBytes: [UInt8] = Array("<details".utf8)
private let detailsCloseTagBytes: [UInt8] = Array("</details>".utf8)
private let summaryOpenTagBytes: [UInt8] = Array("<summary>".utf8)
private let summaryCloseTagBytes: [UInt8] = Array("</summary>".utf8)
private let openAttrBytes: [UInt8] = Array("open".utf8)
@inline(__always) private func mdAsciiLower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }
@inline(__always) private func mdIsASCIIWS(_ b: UInt8) -> Bool { b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0C || b == 0x0B }
@inline(__always) private func mdContainsUTF8Byte(_ s: Substring, _ target: UInt8) -> Bool {
    let utf8 = s.utf8
    if let found = utf8.withContiguousStorageIfAvailable({ buf -> Bool in
        guard let base = buf.baseAddress, !buf.isEmpty else { return false }
        return memchr(base, Int32(target), buf.count) != nil
    }) {
        return found
    }
    return utf8.contains(target)
}
private func mdMatchDetailsOpen(_ s: Substring) -> (endIndex: String.Index, isOpen: Bool)? {
    let u = s.utf8
    guard u.count >= detailsOpenPrefixBytes.count + 1 else { return nil }
    var idx = u.startIndex
    for target in detailsOpenPrefixBytes {
        if mdAsciiLower(u[idx]) != target { return nil }
        idx = u.index(after: idx)
    }
    let end = u.endIndex
    var isOpen = false
    var wsCount = 0
    while idx < end && mdIsASCIIWS(u[idx]) { wsCount += 1; idx = u.index(after: idx) }
    if wsCount > 0 && idx < end && u[idx] != 0x3E /* > */ {
        var p = idx
        var matched = true
        for target in openAttrBytes {
            if p >= end || mdAsciiLower(u[p]) != target { matched = false; break }
            p = u.index(after: p)
        }
        guard matched else { return nil }
        isOpen = true
        idx = p
        while idx < end && mdIsASCIIWS(u[idx]) { idx = u.index(after: idx) }
    }
    guard idx < end && u[idx] == 0x3E /* > */ else { return nil }
    return (u.index(after: idx), isOpen)
}
private func mdFindTagCI(_ s: Substring, tagBytes: [UInt8], from start: String.Index? = nil) -> Range<String.Index>? {
    let u = s.utf8
    let m = tagBytes.count
    let begin = start ?? u.startIndex
    let end = u.endIndex
    guard m > 0 else { return nil }
    let first = tagBytes[0]
    var idx = begin
    while idx < end {
        if mdAsciiLower(u[idx]) == first {
            var p = u.index(after: idx)
            var k = 1
            while k < m && p < end && mdAsciiLower(u[p]) == tagBytes[k] {
                p = u.index(after: p)
                k += 1
            }
            if k == m { return idx..<p }
        }
        idx = u.index(after: idx)
    }
    return nil
}
private func mdHasDetailsClose(_ s: Substring) -> Bool {
    mdFindTagCI(s, tagBytes: detailsCloseTagBytes) != nil
}
private struct StreamParseEntry {
    let prefix: String
    let prefixUTF8Count: Int
    let prefixFirstByte: UInt8
    let prefixLastByte: UInt8
    let blocks: [MarkdownText.Block]
    let segments: [MarkdownRenderSegment]
    let hasCrLf: Bool
}
private final class StreamParseCacheBox: @unchecked Sendable {
    private let lock: UnsafeMutablePointer<os_unfair_lock_s> = {
        let p = UnsafeMutablePointer<os_unfair_lock_s>.allocate(capacity: 1)
        p.initialize(to: os_unfair_lock())
        return p
    }()
    deinit {
        lock.deinitialize(count: 1)
        lock.deallocate()
    }
    private var entries: [StreamParseEntry] = []
    private let limit = 16
    private var lastFullRaw: String = ""
    private var lastFullRawUTF8Count: Int = -1
    private var lastFullNormalized: String = ""
    private var lastFullUTF8Count: Int = -1
    private var lastFullBlocks: [MarkdownText.Block] = []
    private var lastFullSegments: [MarkdownRenderSegment] = []
    @inline(__always)
    private static func hasUTF8Prefix(_ s: String, prefix: String, prefixBytes: Int) -> Bool {
        if prefixBytes == 0 { return true }
        let fast: Bool? = s.utf8.withContiguousStorageIfAvailable { sBuf in
            prefix.utf8.withContiguousStorageIfAvailable { pBuf in
                guard let sBase = sBuf.baseAddress, let pBase = pBuf.baseAddress else { return false }
                return memcmp(sBase, pBase, prefixBytes) == 0
            }
        } ?? nil
        if let fast { return fast }
        return s.hasPrefix(prefix)
    }
    func matchExactFull(for s: String) -> (blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment])? {
        let n = s.utf8.count
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        if lastFullRawUTF8Count == n && lastFullRaw == s {
            return (lastFullBlocks, lastFullSegments)
        }
        if lastFullUTF8Count == n && lastFullNormalized == s {
            return (lastFullBlocks, lastFullSegments)
        }
        return nil
    }
    func storeExactFull(raw: String, normalized: String, blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment]) {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        lastFullRaw = raw
        lastFullRawUTF8Count = raw.utf8.count
        lastFullNormalized = normalized
        lastFullUTF8Count = normalized.utf8.count
        lastFullBlocks = blocks
        lastFullSegments = segments
    }
    func matchLongestPrefix(for normalized: String) -> (index: Int, prefix: String, prefixUTF8Count: Int, blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment], hasCrLf: Bool)? {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        var bestIdx = -1
        var bestLen = -1
        let normBytes = normalized.utf8.count
        let fastResult: Int? = normalized.utf8.withContiguousStorageIfAvailable { sBuf -> Int in
            guard let sBase = sBuf.baseAddress else { return -1 }
            let sFirst = normBytes > 0 ? sBase[0] : 0
            for i in 0..<entries.count {
                let entry = entries[i]
                let pBytes = entry.prefixUTF8Count
                guard pBytes > bestLen && normBytes >= pBytes else { continue }
                if pBytes > 0 && (sFirst != entry.prefixFirstByte || sBase[pBytes &- 1] != entry.prefixLastByte) {
                    continue
                }
                let matched: Bool
                if pBytes == 0 {
                    matched = true
                } else {
                    matched = entry.prefix.utf8.withContiguousStorageIfAvailable { pBuf -> Bool in
                        guard let pBase = pBuf.baseAddress else { return false }
                        return memcmp(sBase, pBase, pBytes) == 0
                    } ?? normalized.hasPrefix(entry.prefix)
                }
                if matched {
                    bestIdx = i
                    bestLen = pBytes
                }
            }
            return bestIdx
        }
        if fastResult == nil {
            for i in 0..<entries.count {
                let pBytes = entries[i].prefixUTF8Count
                if pBytes > bestLen && normBytes >= pBytes && Self.hasUTF8Prefix(normalized, prefix: entries[i].prefix, prefixBytes: pBytes) {
                    bestIdx = i
                    bestLen = pBytes
                }
            }
        }
        guard bestIdx >= 0 else { return nil }
        let hit = entries[bestIdx]
        return (bestIdx, hit.prefix, hit.prefixUTF8Count, hit.blocks, hit.segments, hit.hasCrLf)
    }
    func promote(index: Int) {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        guard index > 0 && index < entries.count else { return }
        let item = entries.remove(at: index)
        entries.insert(item, at: 0)
    }
    func store(prefix: String, blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment], hasCrLf: Bool, replacing matchedPrefix: String?) {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        if let matchedPrefix, let idx = entries.firstIndex(where: { $0.prefix == matchedPrefix }) {
            entries.remove(at: idx)
        } else if entries.count >= limit {
            entries.removeLast()
        }
        let pUTF8 = prefix.utf8
        let pFirst = pUTF8.first ?? 0
        let pLast = pUTF8.last ?? 0
        entries.insert(
            StreamParseEntry(
                prefix: prefix,
                prefixUTF8Count: pUTF8.count,
                prefixFirstByte: pFirst,
                prefixLastByte: pLast,
                blocks: blocks,
                segments: segments,
                hasCrLf: hasCrLf
            ),
            at: 0
        )
    }
    func clear() {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        entries.removeAll(keepingCapacity: false)
        lastFullRaw = ""
        lastFullRawUTF8Count = -1
        lastFullNormalized = ""
        lastFullUTF8Count = -1
        lastFullBlocks = []
        lastFullSegments = []
    }
}
private let streamParseCache = StreamParseCacheBox()
extension MarkdownText {
    static func clearCaches() {
        parsedCache.removeAllObjects()
        streamParseCache.clear()
        clearInlineCache()
        clearMathRenderCache()
    }
    @inline(__always)
    private static func containsUTF8Byte(_ s: String, _ target: UInt8) -> Bool {
        if let hit = s.utf8.withContiguousStorageIfAvailable({ buf -> Bool in
            guard let base = buf.baseAddress, buf.count > 0 else { return false }
            return memchr(base, Int32(target), buf.count) != nil
        }) {
            return hit
        }
        return s.utf8.contains(target)
    }
    @inline(__always)
    private static func containsUTF8ByteFrom(_ s: String, _ target: UInt8, from startOffset: Int) -> Bool {
        if let hit = s.utf8.withContiguousStorageIfAvailable({ buf -> Bool in
            guard let base = buf.baseAddress, startOffset < buf.count else { return false }
            return memchr(base.advanced(by: startOffset), Int32(target), buf.count - startOffset) != nil
        }) {
            return hit
        }
        let startIdx = s.utf8.index(s.utf8.startIndex, offsetBy: min(startOffset, s.utf8.count))
        return s.utf8[startIdx...].contains(target)
    }
    private static func fastNormalizeCRLF(_ src: String) -> (normalized: String, hasCrLf: Bool) {
        guard containsUTF8Byte(src, 0x0D) else { return (src, false) }
        let fast: (String, Bool)? = src.utf8.withContiguousStorageIfAvailable { buf -> (String, Bool) in
            let n = buf.count
            guard let base = buf.baseAddress, n >= 2 else { return (src, false) }
            var copyStart = -1
            var pos = 0
            while pos + 1 < n {
                guard let hit = memchr(base.advanced(by: pos), 0x0D, n - pos) else { break }
                let r = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                if r + 1 < n && base[r + 1] == 0x0A {
                    copyStart = r
                    break
                }
                pos = r &+ 1
            }
            guard copyStart >= 0 else { return (src, false) }
            var out = [UInt8]()
            out.reserveCapacity(n - 1)
            if copyStart > 0 {
                out.append(contentsOf: UnsafeBufferPointer(start: base, count: copyStart))
            }
            var i = copyStart &+ 1 // skip '\r'; keep '\n'
            while i < n {
                guard let hit = memchr(base.advanced(by: i), 0x0D, n - i) else {
                    out.append(contentsOf: UnsafeBufferPointer(start: base.advanced(by: i), count: n - i))
                    break
                }
                let r = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                if r + 1 < n && base[r + 1] == 0x0A {
                    if r > i { out.append(contentsOf: UnsafeBufferPointer(start: base.advanced(by: i), count: r - i)) }
                    i = r &+ 1 // skip '\r'; next iteration emits '\n'
                } else {
                    out.append(contentsOf: UnsafeBufferPointer(start: base.advanced(by: i), count: r - i + 1))
                    i = r &+ 1
                }
            }
            return (String(decoding: out, as: UTF8.self), true)
        }
        if let fast { return fast }
        return src.contains("\r\n") ? (src.replacingOccurrences(of: "\r\n", with: "\n"), true) : (src, false)
    }
    static func hasCachedBlocks(_ src: String) -> Bool { parsedCache.object(forKey: src as NSString) != nil }
    static func parse(_ src: String, useCache: Bool = true) -> [Block] {
        parseSegments(src, useCache: useCache).blocks
    }
    static func parseSegments(_ src: String, useCache: Bool = true) -> (blocks: [Block], segments: [MarkdownRenderSegment]) {
        let cacheKey: NSString? = useCache ? (src as NSString) : nil
        if let cacheKey, let cached = parsedCache.object(forKey: cacheKey) {
            return (cached.blocks, cached.segments)
        }
        if !useCache {
            if let exact = streamParseCache.matchExactFull(for: src) { return exact }
            if let hit = streamParseCache.matchLongestPrefix(for: src),
               !hit.hasCrLf,
               !containsUTF8ByteFrom(src, 0x0D, from: hit.prefixUTF8Count) {
                return parseStreamingWithMatch(raw: src, normalized: src, hasCrLf: false, hit: hit)
            }
            let (normalized, hasCrLf) = fastNormalizeCRLF(src)
            if hasCrLf, let exact = streamParseCache.matchExactFull(for: normalized) {
                streamParseCache.storeExactFull(raw: src, normalized: normalized, blocks: exact.blocks, segments: exact.segments)
                return exact
            }
            let hit = streamParseCache.matchLongestPrefix(for: normalized)
            return parseStreamingWithMatch(raw: src, normalized: normalized, hasCrLf: hasCrLf, hit: hit)
        }
        let normalized = fastNormalizeCRLF(src).normalized
        let out = parseNormalized(normalized, useCache: true)
        let segs = groupRenderSegments(out)
        if let cacheKey { parsedCache.setObject(ParsedBlocksBox(out, segments: segs), forKey: cacheKey) }
        return (out, segs)
    }
    private static func appendBlocksIncrementally(to segments: inout [MarkdownRenderSegment], blocks: [Block]) {
        guard !blocks.isEmpty else { return }
        var buf: [Block] = []
        if case let .prose(existing) = segments.last {
            buf = existing
            segments.removeLast()
        }
        for b in blocks {
            if isProseSelectableBlock(b) {
                buf.append(b)
            } else {
                if !buf.isEmpty {
                    segments.append(.prose(buf))
                    buf = []
                }
                segments.append(.widget(b))
            }
        }
        if !buf.isEmpty {
            segments.append(.prose(buf))
        }
    }
    @inline(__always)
    private static func isHorizontalSpace(_ ch: Character) -> Bool {
        ch == " " || ch == "\t" || (ch.isWhitespace && !ch.isNewline)
    }
    private static func trimHorizontalSpaces(_ s: Substring) -> Substring {
        var start = s.startIndex
        let end = s.endIndex
        let utf8 = s.utf8
        while start < end {
            let b = utf8[start]
            if b == 0x20 || b == 0x09 {
                start = utf8.index(after: start)
            } else if b >= 0x80, isHorizontalSpace(s[start]) {
                start = s.index(after: start)
            } else {
                break
            }
        }
        var stop = end
        while stop > start {
            let prev = utf8.index(before: stop)
            let b = utf8[prev]
            if b == 0x20 || b == 0x09 {
                stop = prev
            } else if b >= 0x80 {
                let chStart = s.index(before: stop)
                if isHorizontalSpace(s[chStart]) {
                    stop = chStart
                } else {
                    break
                }
            } else {
                break
            }
        }
        return s[start..<stop]
    }
    @inline(__always)
    private static func isTopLevelBulletStart(_ buf: UnsafeBufferPointer<UInt8>, at pos: Int, end nl: Int) -> Bool {
        guard pos + 1 < nl else { return false }
        let b0 = buf[pos]
        if (b0 == 0x2D || b0 == 0x2A || b0 == 0x2B) && (buf[pos + 1] == 0x20 || buf[pos + 1] == 0x09) {
            return true
        }
        if b0 >= 0x30 && b0 <= 0x39 {
            var k = pos + 1
            while k < nl && buf[k] >= 0x30 && buf[k] <= 0x39 && k - pos < 4 { k &+= 1 }
            if k + 1 < nl && (buf[k] == 0x2E || buf[k] == 0x29) && (buf[k + 1] == 0x20 || buf[k + 1] == 0x09) {
                return true
            }
        }
        return false
    }
    @inline(__always)
    private static func mdTrimHWSOffsets(_ buf: UnsafeBufferPointer<UInt8>, start: Int, end: Int) -> (Int, Int)? {
        var s = start
        var e = end
        while s < e {
            let b = buf[s]
            if b == 0x20 || b == 0x09 { s &+= 1 }
            else if b >= 0x80 { return nil }
            else { break }
        }
        while e > s {
            let b = buf[e &- 1]
            if b == 0x20 || b == 0x09 { e &-= 1 }
            else if b >= 0x80 { return nil }
            else { break }
        }
        return (s, e)
    }
    @inline(__always)
    private static func mdMatchFenceStartBytes(_ buf: UnsafeBufferPointer<UInt8>, start: Int, end: Int) -> (byte: UInt8, len: Int)? {
        guard start < end else { return nil }
        let b0 = buf[start]
        guard b0 == 0x60 || b0 == 0x7E else { return nil }
        var p = start
        while p < end && buf[p] == b0 { p &+= 1 }
        let len = p - start
        return len >= 3 ? (b0, len) : nil
    }
    @inline(__always)
    private static func mdIsFenceCloseBytes(_ buf: UnsafeBufferPointer<UInt8>, start: Int, end: Int, byte: UInt8, minLen: Int) -> Bool {
        let len = end - start
        guard len >= minLen else { return false }
        var p = start
        while p < end {
            if buf[p] != byte { return false }
            p &+= 1
        }
        return true
    }
    @inline(__always)
    private static func mdFindTagCIBytes(_ buf: UnsafeBufferPointer<UInt8>, start: Int, end: Int, tag: [UInt8]) -> Bool {
        let m = tag.count
        guard m > 0 && end - start >= m else { return false }
        let first = tag[0]
        var i = start
        let limit = end - m
        while i <= limit {
            if mdAsciiLower(buf[i]) == first {
                var k = 1
                while k < m && mdAsciiLower(buf[i &+ k]) == tag[k] { k &+= 1 }
                if k == m { return true }
            }
            i &+= 1
        }
        return false
    }
    @inline(__always)
    private static func mdMatchDetailsOpenBytes(_ buf: UnsafeBufferPointer<UInt8>, start: Int, end: Int) -> Bool {
        let prefixLen = detailsOpenPrefixBytes.count
        guard end - start >= prefixLen + 1 else { return false }
        var p = start
        for target in detailsOpenPrefixBytes {
            if mdAsciiLower(buf[p]) != target { return false }
            p &+= 1
        }
        var wsCount = 0
        while p < end && mdIsASCIIWS(buf[p]) { wsCount &+= 1; p &+= 1 }
        if wsCount > 0 && p < end && buf[p] != 0x3E /* > */ {
            for target in openAttrBytes {
                if p >= end || mdAsciiLower(buf[p]) != target { return false }
                p &+= 1
            }
            while p < end && mdIsASCIIWS(buf[p]) { p &+= 1 }
        }
        return p < end && buf[p] == 0x3E /* > */
    }
    internal static func findSafeStreamingSplitIndex(in normalized: String, from start: String.Index, startOffset knownStartOffset: Int? = nil) -> String.Index {
        let utf8 = normalized.utf8
        let startOffset = knownStartOffset ?? utf8.distance(from: utf8.startIndex, to: start)
        let fastOffset: Int? = utf8.withContiguousStorageIfAvailable { buf -> Int in
            guard let base = buf.baseAddress else { return startOffset }
            let total = buf.count
            var pos = startOffset
            var safeSplit = startOffset
            var fenceByte: UInt8 = 0
            var fenceLen = 0
            var inMath = false
            var inDetails = false
            var listItemRun = 0
            while pos < total {
                guard let hit = memchr(base.advanced(by: pos), 0x0A, total - pos) else { break }
                let nl = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)) - base
                let nextPos = nl + 1
                var ls = pos
                while ls < nl && (buf[ls] == 0x20 || buf[ls] == 0x09) { ls &+= 1 }
                if ls == nl {
                    listItemRun = 0
                    if fenceLen == 0 && !inMath && !inDetails {
                        safeSplit = nextPos
                    }
                    pos = nextPos
                    continue
                }
                if fenceLen == 0 && !inMath && !inDetails {
                    if ls == pos && isTopLevelBulletStart(buf, at: pos, end: nl) {
                        if listItemRun >= 6 {
                            safeSplit = pos
                            listItemRun = 1
                        } else {
                            listItemRun &+= 1
                        }
                    } else if ls == pos {
                        listItemRun = 0
                    }
                }
                let firstByte = buf[ls]
                if fenceLen == 0 && !inMath && !inDetails
                    && firstByte != 0x60 && firstByte != 0x7E && firstByte != 0x24 && firstByte != 0x3C
                    && (firstByte < 0x80 || (firstByte != 0xC2 && firstByte != 0xE1 && firstByte != 0xE2 && firstByte != 0xE3)) {
                    pos = nextPos
                    continue
                }
                if let (ts, te) = mdTrimHWSOffsets(buf, start: ls, end: nl) {
                    if ts == te {
                        if fenceLen == 0 && !inMath && !inDetails { safeSplit = nextPos }
                    } else if fenceLen > 0 {
                        if mdIsFenceCloseBytes(buf, start: ts, end: te, byte: fenceByte, minLen: fenceLen) {
                            fenceLen = 0
                            fenceByte = 0
                        }
                    } else if inMath {
                        if te - ts >= 2 && buf[te &- 2] == 0x24 && buf[te &- 1] == 0x24 { inMath = false }
                    } else if inDetails {
                        if mdFindTagCIBytes(buf, start: ts, end: te, tag: detailsCloseTagBytes) { inDetails = false }
                    } else {
                        let tb0 = buf[ts]
                        if (tb0 == 0x60 || tb0 == 0x7E), let fence = mdMatchFenceStartBytes(buf, start: ts, end: te) {
                            fenceByte = fence.byte
                            fenceLen = fence.len
                        } else if tb0 == 0x24 && te - ts >= 2 && buf[ts &+ 1] == 0x24 {
                            let isSingleLine = te - ts > 4 && buf[te &- 2] == 0x24 && buf[te &- 1] == 0x24
                            if !isSingleLine { inMath = true }
                        } else if tb0 == 0x3C {
                            if mdMatchDetailsOpenBytes(buf, start: ts, end: te)
                                && !mdFindTagCIBytes(buf, start: ts, end: te, tag: detailsCloseTagBytes) {
                                inDetails = true
                            }
                        }
                    }
                    pos = nextPos
                    continue
                }
                let lineStartIdx = utf8.index(utf8.startIndex, offsetBy: pos)
                let lineEndIdx = utf8.index(utf8.startIndex, offsetBy: nl)
                let trimmed = trimHorizontalSpaces(normalized[lineStartIdx..<lineEndIdx])
                if fenceLen > 0 {
                    let fenceChar: Character = fenceByte == 0x60 ? "`" : "~"
                    if isFenceClose(trimmed, char: fenceChar, minLen: fenceLen) {
                        fenceLen = 0
                        fenceByte = 0
                    }
                } else if inMath {
                    if trimmed.hasSuffix("$$") { inMath = false }
                } else if inDetails {
                    if mdHasDetailsClose(trimmed) { inDetails = false }
                } else if trimmed.isEmpty {
                    safeSplit = nextPos
                } else {
                    let first = trimmed.first
                    if first == "`" || first == "~", let fence = matchFenceStart(trimmed) {
                        fenceByte = fence.char == "`" ? 0x60 : 0x7E
                        fenceLen = fence.len
                    } else if trimmed.hasPrefix("$$") {
                        if !(trimmed.count > 4 && trimmed.hasSuffix("$$")) { inMath = true }
                    } else if first == "<" {
                        if mdMatchDetailsOpen(trimmed) != nil && !mdHasDetailsClose(trimmed) { inDetails = true }
                    }
                }
                pos = nextPos
            }
            return safeSplit
        }
        if let fastOffset {
            return utf8.index(utf8.startIndex, offsetBy: fastOffset)
        }
        var pos = start; var safeSplit = start; var fenceChar: Character = "\0"; var fenceLen = 0; var inMath = false; var inDetails = false; let end = utf8.endIndex
        while pos < end {
            var nl = pos
            while nl < end && utf8[nl] != 0x0A { nl = utf8.index(after: nl) }
            guard nl < end else { break }
            let trimmed = trimHorizontalSpaces(normalized[pos..<nl])
            let nextPos = utf8.index(after: nl)
            if fenceLen > 0 {
                if isFenceClose(trimmed, char: fenceChar, minLen: fenceLen) { fenceLen = 0 }
            } else if inMath {
                if trimmed.hasSuffix("$$") { inMath = false }
            } else if inDetails {
                if mdHasDetailsClose(trimmed) { inDetails = false }
            } else if trimmed.isEmpty {
                safeSplit = nextPos
            } else {
                let first = trimmed.first
                if first == "`" || first == "~", let fence = matchFenceStart(trimmed) {
                    fenceChar = fence.char; fenceLen = fence.len
                } else if trimmed.hasPrefix("$$") {
                    if !(trimmed.count > 4 && trimmed.hasSuffix("$$")) { inMath = true }
                } else if first == "<" {
                    if mdMatchDetailsOpen(trimmed) != nil && !mdHasDetailsClose(trimmed) { inDetails = true }
                }
            }
            pos = nextPos
        }
        return safeSplit
    }
    private static func parseStreamingWithMatch(
        raw: String,
        normalized: String,
        hasCrLf: Bool,
        hit: (index: Int, prefix: String, prefixUTF8Count: Int, blocks: [MarkdownText.Block], segments: [MarkdownRenderSegment], hasCrLf: Bool)?
    ) -> (blocks: [Block], segments: [MarkdownRenderSegment]) {
        let baseOffset = hit?.prefixUTF8Count ?? 0
        let baseIdx = hit.map { normalized.utf8.index(normalized.utf8.startIndex, offsetBy: $0.prefixUTF8Count) } ?? normalized.startIndex
        var stableBlocks = hit?.blocks ?? []
        var stableSegments = hit?.segments ?? []
        let nextSplit = findSafeStreamingSplitIndex(in: normalized, from: baseIdx, startOffset: baseOffset)
        if nextSplit > baseIdx {
            let delta = String(normalized[baseIdx..<nextSplit])
            let newStable = parseNormalized(delta, useCache: false)
            stableBlocks.reserveCapacity(stableBlocks.count + newStable.count)
            stableBlocks.append(contentsOf: newStable)
            appendBlocksIncrementally(to: &stableSegments, blocks: newStable)
            streamParseCache.store(
                prefix: String(normalized[..<nextSplit]),
                blocks: stableBlocks,
                segments: stableSegments,
                hasCrLf: hasCrLf || (hit?.hasCrLf == true),
                replacing: hit?.prefix
            )
        } else if let hit {
            streamParseCache.promote(index: hit.index)
        }
        if nextSplit == normalized.endIndex {
            streamParseCache.storeExactFull(raw: raw, normalized: normalized, blocks: stableBlocks, segments: stableSegments)
            return (stableBlocks, stableSegments)
        }
        let tail = String(normalized[nextSplit...])
        if tail.isEmpty {
            streamParseCache.storeExactFull(raw: raw, normalized: normalized, blocks: stableBlocks, segments: stableSegments)
            return (stableBlocks, stableSegments)
        }
        let tailBlocks = parseNormalized(tail, useCache: false)
        if stableBlocks.isEmpty {
            let tailSegments = groupRenderSegments(tailBlocks)
            streamParseCache.storeExactFull(raw: raw, normalized: normalized, blocks: tailBlocks, segments: tailSegments)
            return (tailBlocks, tailSegments)
        }
        var combinedBlocks = stableBlocks
        combinedBlocks.reserveCapacity(stableBlocks.count + tailBlocks.count)
        combinedBlocks.append(contentsOf: tailBlocks)
        var combinedSegments = stableSegments
        appendBlocksIncrementally(to: &combinedSegments, blocks: tailBlocks)
        streamParseCache.storeExactFull(raw: raw, normalized: normalized, blocks: combinedBlocks, segments: combinedSegments)
        return (combinedBlocks, combinedSegments)
    }
    private static func parseNormalized(_ normalized: String, useCache: Bool) -> [Block] {
        var out: [Block] = []
        out.reserveCapacity(max(4, normalized.utf8.count / 128))
        let lines = fastSplitLines(normalized)
        var i = 0
        var noDetailsClose = false
        var paraStart: String.Index? = nil
        var paraEnd: String.Index = normalized.startIndex
        var list: [ListItem] = []
        func flushPara() {
            if let start = paraStart {
                out.append(.para(String(normalized[start..<paraEnd])))
                paraStart = nil
            }
        }
        func flushList() {
            if !list.isEmpty {
                out.append(.list(items: list))
                list.removeAll(keepingCapacity: true)
            }
        }
        while i < lines.count {
            let line = lines[i]
            let t = trimHorizontalSpaces(line)
            if let firstByte = t.utf8.first {
                if (firstByte == 0x60 /* ` */ || firstByte == 0x7E /* ~ */), let fence = matchFenceStart(t) {
                    flushPara(); flushList()
                    var codeStart: String.Index? = nil
                    var codeEnd: String.Index = normalized.startIndex
                    i += 1
                    while i < lines.count {
                        let curLine = lines[i]
                        let ct = trimHorizontalSpaces(curLine)
                        if isFenceClose(ct, char: fence.char, minLen: fence.len) { i += 1; break }
                        if codeStart == nil { codeStart = curLine.startIndex }
                        codeEnd = curLine.endIndex
                        i += 1
                    }
                    out.append(.code(lang: fence.lang, body: codeStart.map { String(normalized[$0..<codeEnd]) } ?? ""))
                    continue
                }
                if firstByte == 0x24 /* $ */, t.hasPrefix("$$") {
                    flushPara(); flushList()
                    if t.count > 4, t.hasSuffix("$$") {
                        let inner = String(trimHorizontalSpaces(t.dropFirst(2).dropLast(2)))
                        out.append(.math(inner)); i += 1; continue
                    }
                    var exprLines: [Substring] = []
                    let firstRest = trimHorizontalSpaces(t.dropFirst(2))
                    if !firstRest.isEmpty { exprLines.append(firstRest) }
                    i += 1
                    while i < lines.count {
                        let ct = trimHorizontalSpaces(lines[i])
                        if ct.hasSuffix("$$") {
                            let tail = trimHorizontalSpaces(ct.dropLast(2))
                            if !tail.isEmpty { exprLines.append(tail) }
                            i += 1; break
                        }
                        exprLines.append(lines[i]); i += 1
                    }
                    out.append(.math(exprLines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)))
                    continue
                }
                if firstByte == 0x3C /* < */, !noDetailsClose {
                    if let openMatch = mdMatchDetailsOpen(t) {
                        var endLineIdx: Int? = nil
                        for k in i..<lines.count {
                            if mdHasDetailsClose(lines[k]) { endLineIdx = k; break }
                        }
                        if endLineIdx == nil {
                            noDetailsClose = true
                        } else if let endIdx = endLineIdx {
                            flushPara(); flushList()
                            let isOpen = openMatch.isOpen
                            var collected: [Substring] = []
                            let afterOpen = t[openMatch.endIndex...]
                            if !afterOpen.isEmpty { collected.append(afterOpen) }
                            if endIdx > i {
                                for k in (i + 1)...endIdx { collected.append(lines[k]) }
                            }
                            var rawBlock = collected.joined(separator: "\n")
                            if let closeRange = rawBlock.range(of: "</details>", options: [.caseInsensitive, .backwards]) {
                                rawBlock.removeSubrange(closeRange.lowerBound..<rawBlock.endIndex)
                            }
                            rawBlock = rawBlock.trimmingCharacters(in: .whitespacesAndNewlines)
                            var summary = L.t("mdDetails")
                            var bodyText = rawBlock
                            if let openSum = mdFindTagCI(rawBlock[...], tagBytes: summaryOpenTagBytes),
                               let closeSum = mdFindTagCI(rawBlock[...], tagBytes: summaryCloseTagBytes, from: openSum.upperBound) {
                                let inner = String(rawBlock[openSum.upperBound..<closeSum.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                                if !inner.isEmpty { summary = inner }
                                bodyText.removeSubrange(openSum.lowerBound..<closeSum.upperBound)
                                bodyText = bodyText.trimmingCharacters(in: .whitespacesAndNewlines)
                            }
                            let innerBlocks = bodyText.isEmpty ? [] : parse(bodyText, useCache: useCache)
                            out.append(.details(summary: summary, isOpen: isOpen, body: innerBlocks))
                            i = endIdx + 1; continue
                        }
                    }
                }
                if firstByte == 0x23 /* # */, let h = parseHeading(t) {
                    flushPara(); flushList()
                    out.append(.heading(level: h.level, text: h.text))
                    i += 1; continue
                }
                if (firstByte == 0x2D /* - */ || firstByte == 0x2A /* * */ || firstByte == 0x5F /* _ */), t.utf8.count >= 3, isHorizontalRule(t, targetByte: firstByte) {
                    flushPara(); flushList()
                    out.append(.rule)
                    i += 1; continue
                }
                if mdContainsUTF8Byte(t, 0x7C /* | */), i + 1 < lines.count, let aligns = parseTableAlignments(lines[i + 1]) {
                    let headers = splitTableCells(line)
                    if !headers.isEmpty {
                        flushPara(); flushList()
                        var rows: [[String]] = []
                        i += 2
                        while i < lines.count {
                            let rt = trimHorizontalSpaces(lines[i])
                            if rt.isEmpty || !mdContainsUTF8Byte(rt, 0x7C) || parseTableAlignments(lines[i]) != nil { break }
                            rows.append(splitTableCells(lines[i]))
                            i += 1
                        }
                        out.append(.table(headers: headers, aligns: aligns, rows: rows))
                        continue
                    }
                }
                if firstByte == 0x3E /* > */ {
                    flushPara(); flushList()
                    var baseLevel = 0
                    var qLines: [Substring] = []
                    while i < lines.count {
                        var lt = trimHorizontalSpaces(lines[i])
                        guard lt.utf8.first == 0x3E else { break }
                        var lvl = 0
                        while lt.utf8.first == 0x3E {
                            lvl += 1
                            lt = trimHorizontalSpaces(lt[lt.utf8.index(after: lt.utf8.startIndex)...])
                        }
                        baseLevel = max(baseLevel, lvl)
                        qLines.append(lt)
                        i += 1
                    }
                    out.append(.quote(level: baseLevel, text: qLines.joined(separator: "\n")))
                    continue
                }
                if (firstByte == 0x2D || firstByte == 0x2A || firstByte == 0x2B || (firstByte >= 0x30 && firstByte <= 0x39)), let item = parseListLine(line) {
                    flushPara()
                    list.append(item)
                    i += 1; continue
                }
                if firstByte == 0x5B /* [ */, let fnMatch = parseFootnoteDef(t) {
                    flushPara(); flushList()
                    out.append(.footnote(id: fnMatch.id, text: fnMatch.text))
                    i += 1; continue
                }
                if firstByte == 0x21 /* ! */, let img = parseStandaloneImage(t) {
                    flushPara(); flushList()
                    out.append(.image(alt: img.alt, url: img.url))
                    i += 1; continue
                }
                flushList()
                if paraStart == nil { paraStart = line.startIndex }
                paraEnd = line.endIndex
                i += 1
            } else {
                flushPara(); flushList(); i += 1
            }
        }
        flushPara(); flushList()
        return out
    }
    private static func parseHeading(_ t: Substring) -> (level: Int, text: String)? {
        let utf8 = t.utf8
        var idx = utf8.startIndex
        let end = utf8.endIndex
        var level = 0
        while idx < end, utf8[idx] == 0x23 /* # */ {
            level += 1
            idx = utf8.index(after: idx)
            if level > 6 { return nil }
        }
        guard level >= 1, idx < end else { return nil }
        var wsCount = 0
        while idx < end {
            let b = utf8[idx]
            if b == 0x20 || b == 0x09 {
                wsCount += 1
                idx = utf8.index(after: idx)
            } else if b >= 0x80, isHorizontalSpace(t[idx]) {
                wsCount += 1
                idx = t.index(after: idx)
            } else {
                break
            }
        }
        guard wsCount > 0 else { return nil }
        return (level, String(t[idx...]))
    }
    private static func isHorizontalRule(_ t: Substring, targetByte: UInt8) -> Bool {
        var count = 0
        let u = t.utf8
        var idx = u.startIndex
        let end = u.endIndex
        while idx < end {
            let b = u[idx]
            if b == targetByte {
                count += 1
                idx = u.index(after: idx)
            } else if b == 0x20 || b == 0x09 {
                idx = u.index(after: idx)
            } else if b >= 0x80, isHorizontalSpace(t[idx]) {
                idx = t.index(after: idx)
            } else {
                return false
            }
        }
        return count >= 3
    }
    private static func matchFenceStart(_ t: Substring) -> (char: Character, len: Int, lang: String)? {
        guard let first = t.first, first == "`" || first == "~" else { return nil }
        let targetByte: UInt8 = first == "`" ? 0x60 : 0x7E
        let utf8 = t.utf8
        var idx = utf8.startIndex
        let end = utf8.endIndex
        var len = 0
        while idx < end, utf8[idx] == targetByte {
            len += 1
            idx = utf8.index(after: idx)
        }
        guard len >= 3 else { return nil }
        let rest = String(trimHorizontalSpaces(t[idx...]))
        return (first, len, rest)
    }
    private static func isFenceClose(_ t: Substring, char: Character, minLen: Int) -> Bool {
        guard !t.isEmpty else { return false }
        let targetByte: UInt8 = char == "`" ? 0x60 : 0x7E
        var len = 0
        for b in t.utf8 {
            if b == targetByte { len += 1 } else { return false }
        }
        return len >= minLen
    }
    private static func stripTableOuterPipes(_ line: Substring) -> Substring {
        var s = trimHorizontalSpaces(line)
        let utf8 = s.utf8
        if !utf8.isEmpty, utf8[utf8.startIndex] == 0x7C /* | */ {
            s = s[utf8.index(after: utf8.startIndex)...]
        }
        let u2 = s.utf8
        if !u2.isEmpty {
            let last = u2.index(before: u2.endIndex)
            if u2[last] == 0x7C {
                let escaped = last > u2.startIndex && u2[u2.index(before: last)] == 0x5C /* \ */
                if !escaped { s = s[..<last] }
            }
        }
        return s
    }
    private static func splitTableCells(_ line: Substring) -> [String] {
        let s = stripTableOuterPipes(line)
        let utf8 = s.utf8
        var cells: [String] = []
        var cellStart = utf8.startIndex
        var idx = cellStart
        let end = utf8.endIndex
        var hasEscape = false
        func emitCell(upTo stop: String.Index) {
            if !hasEscape {
                cells.append(String(trimHorizontalSpaces(s[cellStart..<stop])))
            } else {
                var buf = ""
                var p = cellStart
                while p < stop {
                    if utf8[p] == 0x5C {
                        let next = utf8.index(after: p)
                        if next < stop, utf8[next] == 0x7C {
                            buf.append("|")
                            p = utf8.index(after: next)
                            continue
                        }
                    }
                    let chEnd = s.index(after: p)
                    buf.append(contentsOf: s[p..<chEnd])
                    p = chEnd
                }
                cells.append(String(trimHorizontalSpaces(buf[...])))
            }
        }
        while idx < end {
            let b = utf8[idx]
            if b == 0x5C {
                let next = utf8.index(after: idx)
                if next < end, utf8[next] == 0x7C {
                    hasEscape = true
                    idx = utf8.index(after: next)
                    continue
                }
            } else if b == 0x7C {
                emitCell(upTo: idx)
                idx = utf8.index(after: idx)
                cellStart = idx
                hasEscape = false
                continue
            }
            idx = utf8.index(after: idx)
        }
        emitCell(upTo: end)
        return cells
    }
    private static func parseTableAlignCell(_ c: Substring) -> TableAlign? {
        let utf8 = c.utf8
        guard utf8.count >= 3 else { return nil }
        var start = utf8.startIndex
        var end = utf8.endIndex
        let leadColon = utf8[start] == 0x3A /* : */
        if leadColon { start = utf8.index(after: start) }
        guard start < end else { return nil }
        let lastIdx = utf8.index(before: end)
        let trailColon = utf8[lastIdx] == 0x3A /* : */
        if trailColon { end = lastIdx }
        var dashes = 0
        var idx = start
        while idx < end {
            if utf8[idx] != 0x2D /* - */ { return nil }
            dashes += 1
            idx = utf8.index(after: idx)
        }
        guard dashes >= 3 else { return nil }
        if leadColon && trailColon { return .center }
        if trailColon { return .right }
        return .left
    }
    private static func parseTableAlignments(_ line: Substring) -> [TableAlign]? {
        let t = trimHorizontalSpaces(line)
        guard mdContainsUTF8Byte(t, 0x7C /* | */) else { return nil }
        let s = stripTableOuterPipes(t)
        let utf8 = s.utf8
        var aligns: [TableAlign] = []
        var cellStart = utf8.startIndex
        var idx = cellStart
        let end = utf8.endIndex
        while idx < end {
            let b = utf8[idx]
            if b == 0x5C {
                let next = utf8.index(after: idx)
                if next < end, utf8[next] == 0x7C { return nil }
            } else if b == 0x7C {
                guard let align = parseTableAlignCell(trimHorizontalSpaces(s[cellStart..<idx])) else { return nil }
                aligns.append(align)
                idx = utf8.index(after: idx)
                cellStart = idx
                continue
            }
            idx = utf8.index(after: idx)
        }
        guard let lastAlign = parseTableAlignCell(trimHorizontalSpaces(s[cellStart..<end])) else { return nil }
        aligns.append(lastAlign)
        return aligns.isEmpty ? nil : aligns
    }
    private static func parseListLine(_ line: Substring) -> ListItem? {
        let utf8 = line.utf8
        var indentSpaces = 0
        var idx = utf8.startIndex
        let end = utf8.endIndex
        while idx < end {
            let b = utf8[idx]
            if b == 0x20 { indentSpaces += 1 }
            else if b == 0x09 { indentSpaces += 2 }
            else { break }
            idx = utf8.index(after: idx)
        }
        guard idx < end else { return nil }
        let firstByte = utf8[idx]
        let indent = min(4, indentSpaces / 2)
        let marker: String
        if firstByte == 0x2D || firstByte == 0x2A || firstByte == 0x2B /* - * + */ {
            idx = utf8.index(after: idx)
            marker = "•"
        } else if firstByte >= 0x30 && firstByte <= 0x39 /* 0-9 */ {
            let digitsStart = idx
            while idx < end, utf8[idx] >= 0x30 && utf8[idx] <= 0x39 {
                idx = utf8.index(after: idx)
            }
            guard idx < end, utf8[idx] == 0x2E || utf8[idx] == 0x29 /* . ) */ else { return nil }
            let digitsEnd = idx
            idx = utf8.index(after: idx)
            marker = "\(line[digitsStart..<digitsEnd])."
        } else {
            return nil
        }
        var wsCount = 0
        while idx < end {
            let b = utf8[idx]
            if b == 0x20 || b == 0x09 {
                wsCount += 1
                idx = utf8.index(after: idx)
            } else if b >= 0x80, isHorizontalSpace(line[idx]) {
                wsCount += 1
                idx = line.index(after: idx)
            } else {
                break
            }
        }
        guard wsCount > 0 else { return nil }
        var bodyStart = idx
        var task = false
        var checked = false
        if bodyStart < end, utf8[bodyStart] == 0x5B /* [ */ {
            let i1 = utf8.index(after: bodyStart)
            if i1 < end {
                let markByte = utf8[i1]
                if markByte == 0x78 || markByte == 0x58 || markByte == 0x20 /* x X space */ {
                    let i2 = utf8.index(after: i1)
                    if i2 < end, utf8[i2] == 0x5D /* ] */ {
                        var i3 = utf8.index(after: i2)
                        var taskWs = 0
                        while i3 < end {
                            let b = utf8[i3]
                            if b == 0x20 || b == 0x09 {
                                taskWs += 1
                                i3 = utf8.index(after: i3)
                            } else if b >= 0x80, isHorizontalSpace(line[i3]) {
                                taskWs += 1
                                i3 = line.index(after: i3)
                            } else {
                                break
                            }
                        }
                        if taskWs > 0 {
                            task = true
                            checked = (markByte == 0x78 || markByte == 0x58)
                            bodyStart = i3
                        }
                    }
                }
            }
        }
        return ListItem(marker: marker, task: task, checked: checked, indent: indent, text: String(line[bodyStart...]))
    }
    private static func parseFootnoteDef(_ t: Substring) -> (id: String, text: String)? {
        let utf8 = t.utf8
        guard utf8.count >= 4 else { return nil }
        let i0 = utf8.startIndex
        let i1 = utf8.index(after: i0)
        guard utf8[i0] == 0x5B /* [ */, utf8[i1] == 0x5E /* ^ */ else { return nil }
        let idStart = utf8.index(after: i1)
        var idx = idStart
        let end = utf8.endIndex
        while idx < end, utf8[idx] != 0x5D /* ] */ {
            idx = utf8.index(after: idx)
        }
        guard idx > idStart, idx < end else { return nil }
        let afterClose = utf8.index(after: idx)
        guard afterClose < end, utf8[afterClose] == 0x3A /* : */ else { return nil }
        var textStart = utf8.index(after: afterClose)
        while textStart < end {
            let b = utf8[textStart]
            if b == 0x20 || b == 0x09 {
                textStart = utf8.index(after: textStart)
            } else if b >= 0x80, isHorizontalSpace(t[textStart]) {
                textStart = t.index(after: textStart)
            } else {
                break
            }
        }
        return (String(t[idStart..<idx]), String(t[textStart...]))
    }
    private static func parseStandaloneImage(_ t: Substring) -> (alt: String, url: String)? {
        guard t.hasPrefix("!["), t.hasSuffix(")"), let closeBracket = t.firstIndex(of: "]") else { return nil }
        let afterBracket = t.index(after: closeBracket)
        guard afterBracket < t.endIndex, t[afterBracket] == "(" else { return nil }
        let altStart = t.index(t.startIndex, offsetBy: 2)
        let alt = String(trimHorizontalSpaces(t[altStart..<closeBracket]))
        let urlStart = t.index(after: afterBracket)
        let urlEnd = t.index(before: t.endIndex)
        let rawTarget = trimHorizontalSpaces(t[urlStart..<urlEnd])
        let url: String
        if let ws = rawTarget.firstIndex(where: { isHorizontalSpace($0) }) {
            url = String(rawTarget[..<ws])
        } else {
            url = String(rawTarget)
        }
        guard !url.isEmpty else { return nil }
        return (alt, url)
    }
}
