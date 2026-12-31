import SwiftUI
struct ParsedChatError: Equatable {
    var source: String?; var code: String?; var summary: String; var raw: String; var hasDetails: Bool; var routineName: String? = nil; var routineKind: String? = nil; var taskKind: String? = nil; var interruptedShutdown: Bool = false
}
private final class ParsedChatErrorBox {
    let value: ParsedChatError
    init(_ value: ParsedChatError) { self.value = value }
}
private let parsedChatErrorCache: NSCache<NSString, ParsedChatErrorBox> = {
    let c = NSCache<NSString, ParsedChatErrorBox>()
    c.countLimit = 512
    return c
}()
func clearChatErrorCache() { parsedChatErrorCache.removeAllObjects() }
private enum ChatErrorParser {
    static let summaryMax = 180

    @inline(__always)
    private static func asciiLower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }

    @inline(__always)
    private static func isASCIIWordByte(_ b: UInt8) -> Bool {
        (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A) || b == 0x5F
    }

    @inline(__always)
    private static func isHarnessIdentByte(_ b: UInt8) -> Bool {
        (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A) || b == 0x5F || b == 0x2E || b == 0x2D
    }

    @inline(__always)
    private static func isASCIIWS(_ b: UInt8) -> Bool {
        b == 0x20 || (b >= 0x09 && b <= 0x0D)
    }

    @inline(__always)
    private static func skipWS(_ s: String, from start: String.Index) -> String.Index {
        let u = s.utf8
        let end = u.endIndex
        var idx = start
        while idx < end {
            let b = u[idx]
            if b < 0x80 {
                if isASCIIWS(b) { idx = u.index(after: idx) } else { break }
            } else if s[idx].isWhitespace {
                idx = s.index(after: idx)
            } else {
                break
            }
        }
        return idx
    }

    @inline(__always)
    private static func matchASCIIWordCI(_ u: String.UTF8View, at start: String.Index, lowerBytes: [UInt8]) -> String.Index? {
        let end = u.endIndex
        var idx = start
        for target in lowerBytes {
            guard idx < end, asciiLower(u[idx]) == target else { return nil }
            idx = u.index(after: idx)
        }
        return idx
    }

    private static let failedBytes: [UInt8] = Array("failed".utf8)
    private static let forBytes: [UInt8] = Array("for".utf8)
    private static let botBytes: [UInt8] = Array("bot".utf8)
    private static let httpBytes: [UInt8] = Array("http".utf8)
    private static let statusBytes: [UInt8] = Array("status".utf8)
    private static let codeBytes: [UInt8] = Array("code".utf8)
    private static let jsonMsgKeyBytes: [UInt8] = Array("\"message\"".utf8)
    private static let httpErrorPhrases: [[UInt8]] = [
        Array("bad request".utf8),
        Array("unauthorized".utf8),
        Array("forbidden".utf8),
        Array("not found".utf8),
        Array("too many requests".utf8),
        Array("internal server error".utf8),
        Array("bad gateway".utf8),
        Array("service unavailable".utf8),
        Array("gateway timeout".utf8)
    ]

    // Matches ^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s* (case-insensitive)
    static func matchHarnessPrefix(in s: String) -> (source: String, restStart: String.Index)? {
        let u = s.utf8
        let end = u.endIndex
        var idx = u.startIndex
        let srcStart = idx
        while idx < end && isHarnessIdentByte(u[idx]) { idx = u.index(after: idx) }
        guard idx > srcStart else { return nil }
        let srcEnd = idx
        let afterWs1 = skipWS(s, from: idx)
        guard afterWs1 > idx, let afterFailed = matchASCIIWordCI(u, at: afterWs1, lowerBytes: failedBytes) else { return nil }
        let afterWs2 = skipWS(s, from: afterFailed)
        guard afterWs2 > afterFailed, let afterFor = matchASCIIWordCI(u, at: afterWs2, lowerBytes: forBytes) else { return nil }
        let afterWs3 = skipWS(s, from: afterFor)
        guard afterWs3 > afterFor, let afterBot = matchASCIIWordCI(u, at: afterWs3, lowerBytes: botBytes) else { return nil }
        let afterWs4 = skipWS(s, from: afterBot)
        guard afterWs4 > afterBot, afterWs4 < end, u[afterWs4] == 0x22 /* " */ else { return nil }
        var q = u.index(after: afterWs4)
        let botNameStart = q
        while q < end && u[q] != 0x22 && u[q] != 0x0A { q = u.index(after: q) }
        guard q > botNameStart, q < end, u[q] == 0x22 else { return nil }
        let afterQuote = u.index(after: q)
        let colonIdx = skipWS(s, from: afterQuote)
        guard colonIdx < end, u[colonIdx] == 0x3A /* : */ else { return nil }
        let restStart = skipWS(s, from: u.index(after: colonIdx))
        return (String(s[srcStart..<srcEnd]).lowercased(), restStart)
    }

    // Matches \s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$ (case-insensitive)
    static func matchTrailingHTTP(in s: String) -> (httpPart: String, subcode: String?, matchStart: String.Index)? {
        let u = s.utf8
        let start = u.startIndex
        var end = u.endIndex
        while end > start {
            let prev = u.index(before: end)
            let b = u[prev]
            if b < 0x80 {
                if isASCIIWS(b) { end = prev } else { break }
            } else {
                let chStart = s.index(before: end)
                if s[chStart].isWhitespace { end = chStart } else { break }
            }
        }
        guard end > start else { return nil }
        let closeIdx = u.index(before: end)
        guard u[closeIdx] == 0x29 /* ) */ else { return nil }
        var openIdx = closeIdx
        var foundOpen = false
        while openIdx > start {
            openIdx = u.index(before: openIdx)
            let b = u[openIdx]
            if b == 0x28 /* ( */ { foundOpen = true; break }
            if b == 0x0A || b == 0x29 { return nil }
        }
        guard foundOpen else { return nil }
        let innerStart = u.index(after: openIdx)
        guard let afterHTTP = matchASCIIWordCI(u, at: innerStart, lowerBytes: httpBytes) else { return nil }
        let afterWs = skipWS(s, from: afterHTTP)
        guard afterWs > afterHTTP else { return nil }
        let d0 = afterWs
        guard d0 < closeIdx, u[d0] >= 0x31 && u[d0] <= 0x35 else { return nil }
        let d1 = u.index(after: d0)
        guard d1 < closeIdx, u[d1] >= 0x30 && u[d1] <= 0x39 else { return nil }
        let d2 = u.index(after: d1)
        guard d2 < closeIdx, u[d2] >= 0x30 && u[d2] <= 0x39 else { return nil }
        let httpEnd = u.index(after: d2)
        var subcode: String? = nil
        if httpEnd != closeIdx {
            guard u[httpEnd] == 0x2C /* , */ else { return nil }
            let subStart = skipWS(s, from: u.index(after: httpEnd))
            guard subStart < closeIdx else { return nil }
            subcode = String(s[subStart..<closeIdx])
        }
        var matchStart = openIdx
        while matchStart > start {
            let prev = u.index(before: matchStart)
            let b = u[prev]
            if b < 0x80 {
                if isASCIIWS(b) { matchStart = prev } else { break }
            } else {
                let chStart = s.index(before: matchStart)
                if s[chStart].isWhitespace { matchStart = chStart } else { break }
            }
        }
        return (String(s[innerStart..<httpEnd]), subcode, matchStart)
    }

    // Matches \b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b (case-insensitive)
    static func matchInlineHTTP(in s: String) -> String? {
        let u = s.utf8
        let end = u.endIndex
        var idx = u.startIndex
        var prevIsWord = false
        while idx < end {
            let b = u[idx]
            let lower = asciiLower(b)
            if !prevIsWord && (lower == 0x68 /* h */ || lower == 0x73 /* s */) {
                var afterKeyword: String.Index? = nil
                if lower == 0x68, let p = matchASCIIWordCI(u, at: idx, lowerBytes: httpBytes) {
                    afterKeyword = p
                } else if lower == 0x73, let p = matchASCIIWordCI(u, at: idx, lowerBytes: statusBytes) {
                    let wsAfterStatus = skipWS(s, from: p)
                    if wsAfterStatus > p, let pCode = matchASCIIWordCI(u, at: wsAfterStatus, lowerBytes: codeBytes) {
                        afterKeyword = pCode
                    } else {
                        afterKeyword = p
                    }
                }
                if let kwEnd = afterKeyword {
                    var p = skipWS(s, from: kwEnd)
                    if p < end && u[p] == 0x3A /* : */ {
                        p = skipWS(s, from: u.index(after: p))
                    }
                    if p < end && (u[p] == 0x34 || u[p] == 0x35) {
                        let d1 = u.index(after: p)
                        if d1 < end && u[d1] >= 0x30 && u[d1] <= 0x39 {
                            let d2 = u.index(after: d1)
                            if d2 < end && u[d2] >= 0x30 && u[d2] <= 0x39 {
                                let afterDigits = u.index(after: d2)
                                if afterDigits == end || !isASCIIWordByte(u[afterDigits]) {
                                    return String(s[p..<afterDigits])
                                }
                            }
                        }
                    }
                }
            }
            prevIsWord = isASCIIWordByte(b)
            idx = u.index(after: idx)
        }
        return nil
    }

    // Matches \b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b (CI)
    static func matchPhraseHTTP(in s: String) -> String? {
        let u = s.utf8
        let end = u.endIndex
        var idx = u.startIndex
        var prevIsWord = false
        while idx < end {
            let b = u[idx]
            if !prevIsWord && (b == 0x34 || b == 0x35) {
                let d1 = u.index(after: idx)
                if d1 < end && u[d1] >= 0x30 && u[d1] <= 0x39 {
                    let d2 = u.index(after: d1)
                    if d2 < end && u[d2] >= 0x30 && u[d2] <= 0x39 {
                        let afterDigits = u.index(after: d2)
                        let afterWs = skipWS(s, from: afterDigits)
                        if afterWs > afterDigits && afterWs < end {
                            for phrase in httpErrorPhrases {
                                if let pEnd = matchASCIIWordCI(u, at: afterWs, lowerBytes: phrase) {
                                    if pEnd == end || !isASCIIWordByte(u[pEnd]) {
                                        return String(s[idx..<afterDigits])
                                    }
                                }
                            }
                        }
                    }
                }
            }
            prevIsWord = isASCIIWordByte(b)
            idx = u.index(after: idx)
        }
        return nil
    }

    // Matches "message"\s*:\s*"((?:[^"\\]|\\.)+)"
    static func matchJsonMessageFallback(in s: String) -> String? {
        let u = s.utf8
        let end = u.endIndex
        var idx = u.startIndex
        while idx < end {
            if u[idx] == 0x22 /* " */ {
                var p = idx
                var k = 0
                while k < jsonMsgKeyBytes.count && p < end && u[p] == jsonMsgKeyBytes[k] {
                    p = u.index(after: p)
                    k += 1
                }
                if k == jsonMsgKeyBytes.count {
                    p = skipWS(s, from: p)
                    if p < end && u[p] == 0x3A /* : */ {
                        p = skipWS(s, from: u.index(after: p))
                        if p < end && u[p] == 0x22 /* " */ {
                            let valStart = u.index(after: p)
                            var q = valStart
                            var ok = true
                            while q < end {
                                let qb = u[q]
                                if qb == 0x22 /* " */ {
                                    if q > valStart {
                                        return String(s[valStart..<q])
                                    }
                                    ok = false
                                    break
                                }
                                if qb == 0x5C /* \ */ {
                                    let next = u.index(after: q)
                                    if next >= end || u[next] == 0x0A { ok = false; break }
                                    q = s.index(after: next)
                                    continue
                                }
                                q = u.index(after: q)
                            }
                            if ok && q == end { /* unclosed */ }
                        }
                    }
                }
            }
            idx = u.index(after: idx)
        }
        return nil
    }

    @inline(__always)
    private static func isSentenceNextStarter(_ sc: UnicodeScalar) -> Bool {
        let v = sc.value
        return (v >= 0x41 && v <= 0x5A) || (v >= 0x4E00 && v <= 0x9FFF)
    }

    @inline(__always)
    private static func hasASCIIPrefixCI(_ s: String, _ lowerBytes: [UInt8]) -> String.Index? {
        let u = s.utf8
        guard u.count >= lowerBytes.count else { return nil }
        var idx = u.startIndex
        for target in lowerBytes {
            if asciiLower(u[idx]) != target { return nil }
            idx = u.index(after: idx)
        }
        return idx
    }

    private static let enExecBytes: [UInt8] = Array("execution failed".utf8)
    private static let routineBytes: [UInt8] = Array("routine".utf8)
    private static let autoHealedBytes: [UInt8] = Array("auto-healed".utf8)
    private static let afterBytes: [UInt8] = Array("after".utf8)
    private static let exitStatusBytes: [UInt8] = Array("exit status ".utf8)
    private static let processExitedBytes: [UInt8] = Array("process exited with code ".utf8)
    private static let commandFailedBytes: [UInt8] = Array("command failed".utf8)
    private static let errorBytes: [UInt8] = Array("error".utf8)

    private static func scanQuotedRoutineName(_ s: String, from openQuote: String.Index) -> (name: String, afterQuote: String.Index)? {
        let u = s.utf8
        let end = u.endIndex
        guard openQuote < end, u[openQuote] == 0x22 /* " */ else { return nil }
        let contentStart = u.index(after: openQuote)
        var q = contentStart
        var hasEscape = false
        while q < end {
            let b = u[q]
            if b == 0x0A { return nil }
            if b == 0x22 /* " */ {
                let rawName: String
                if !hasEscape {
                    rawName = String(s[contentStart..<q])
                } else {
                    var bytes: [UInt8] = []
                    bytes.reserveCapacity(u.distance(from: contentStart, to: q))
                    var p = contentStart
                    while p < q {
                        let c = u[p]
                        if c == 0x5C /* \ */ {
                            let next = u.index(after: p)
                            if next < q {
                                let esc = u[next]
                                if esc == 0x22 || esc == 0x5C {
                                    bytes.append(esc)
                                } else {
                                    bytes.append(0x5C)
                                    bytes.append(esc)
                                }
                                p = u.index(after: next)
                                continue
                            }
                        }
                        bytes.append(c)
                        p = u.index(after: p)
                    }
                    rawName = String(decoding: bytes, as: UTF8.self)
                }
                let trimmed = rawName.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !trimmed.isEmpty else { return nil }
                return (trimmed, u.index(after: q))
            }
            if b == 0x5C /* \ */ {
                hasEscape = true
                q = u.index(after: q)
                guard q < end, u[q] != 0x0A else { return nil }
            }
            q = u.index(after: q)
        }
        return nil
    }

    static func stripRoutinePrefix(_ text: String) -> (kind: String, name: String, rest: String)? {
        let u = text.utf8
        let end = u.endIndex
        guard let first = u.first else { return nil }
        let lowerFirst = asciiLower(first)
        if lowerFirst == 0x72 /* r */ {
            guard let afterRoutine = matchASCIIWordCI(u, at: u.startIndex, lowerBytes: routineBytes) else { return nil }
            let quoteIdx = skipWS(text, from: afterRoutine)
            guard quoteIdx > afterRoutine, let quoted = scanQuotedRoutineName(text, from: quoteIdx) else { return nil }
            let afterWs1 = skipWS(text, from: quoted.afterQuote)
            guard afterWs1 > quoted.afterQuote, let afterFailed = matchASCIIWordCI(u, at: afterWs1, lowerBytes: failedBytes) else { return nil }
            let colonIdx = skipWS(text, from: afterFailed)
            guard colonIdx < end, u[colonIdx] == 0x3A /* : */ else { return nil }
            let restStart = skipWS(text, from: u.index(after: colonIdx))
            return ("failed", quoted.name, String(text[restStart...]).trimmingCharacters(in: .whitespacesAndNewlines))
        } else if lowerFirst == 0x61 /* a */ {
            guard let afterHealed = matchASCIIWordCI(u, at: u.startIndex, lowerBytes: autoHealedBytes) else { return nil }
            let ws1 = skipWS(text, from: afterHealed)
            guard ws1 > afterHealed, let afterRoutine = matchASCIIWordCI(u, at: ws1, lowerBytes: routineBytes) else { return nil }
            let quoteIdx = skipWS(text, from: afterRoutine)
            guard quoteIdx > afterRoutine, let quoted = scanQuotedRoutineName(text, from: quoteIdx) else { return nil }
            let ws2 = skipWS(text, from: quoted.afterQuote)
            guard ws2 > quoted.afterQuote, let afterAfter = matchASCIIWordCI(u, at: ws2, lowerBytes: afterBytes) else { return nil }
            let ws3 = skipWS(text, from: afterAfter)
            guard ws3 > afterAfter, let afterError = matchASCIIWordCI(u, at: ws3, lowerBytes: errorBytes) else { return nil }
            let colonIdx = skipWS(text, from: afterError)
            guard colonIdx < end, u[colonIdx] == 0x3A /* : */ else { return nil }
            let restStart = skipWS(text, from: u.index(after: colonIdx))
            return ("auto_healed", quoted.name, String(text[restStart...]).trimmingCharacters(in: .whitespacesAndNewlines))
        }
        return nil
    }

    static func stripEnExecPrefix(_ text: String) -> (rest: String, hasContext: Bool)? {
        guard var idx = hasASCIIPrefixCI(text, enExecBytes) else { return nil }
        let end = text.endIndex
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        var hasContext = false
        if idx < end, text[idx] == "(" {
            var p = text.index(after: idx)
            var count = 0
            while p < end && count <= 120 {
                let ch = text[p]
                if ch == "\n" { return nil }
                if ch == ")" {
                    if count == 0 { return nil }
                    hasContext = true
                    idx = text.index(after: p)
                    break
                }
                count += 1
                p = text.index(after: p)
            }
            if !hasContext { return nil }
            while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        }
        guard idx < end, text[idx] == ":" else { return nil }
        idx = text.index(after: idx)
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        return (String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines), hasContext)
    }

    static func stripZhExecPrefix(_ text: String) -> (rest: String, hasContext: Bool)? {
        let prefix = "执行失败" // i18n:allow-cjk
        guard text.hasPrefix(prefix) else { return nil }
        var idx = text.index(text.startIndex, offsetBy: prefix.count)
        let end = text.endIndex
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        var hasContext = false
        if idx < end, text[idx] == "(" || text[idx] == "（" { // i18n:allow-cjk
            var p = text.index(after: idx)
            var count = 0
            while p < end && count <= 120 {
                let ch = text[p]
                if ch == "\n" { return nil }
                if ch == ")" || ch == "）" { // i18n:allow-cjk
                    if count == 0 { return nil }
                    hasContext = true
                    idx = text.index(after: p)
                    break
                }
                count += 1
                p = text.index(after: p)
            }
            if !hasContext { return nil }
            while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        }
        guard idx < end, text[idx] == ":" || text[idx] == "：" else { return nil } // i18n:allow-cjk
        idx = text.index(after: idx)
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        return (String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines), hasContext)
    }

    static func isGenericFirstLine(_ line: String) -> Bool {
        let u = line.utf8
        let n = u.count
        if n == 0 || n > 40 { return false }
        if let idx = hasASCIIPrefixCI(line, exitStatusBytes) {
            return idx < u.endIndex && isAllASCIIDigits(u, from: idx)
        }
        if let idx = hasASCIIPrefixCI(line, processExitedBytes) {
            return idx < u.endIndex && isAllASCIIDigits(u, from: idx)
        }
        if let idx = hasASCIIPrefixCI(line, commandFailedBytes), idx == u.endIndex {
            return true
        }
        if let idx = hasASCIIPrefixCI(line, errorBytes) {
            if idx == u.endIndex { return true }
            let next = u.index(after: idx)
            return u[idx] == 0x3A && next == u.endIndex
        }
        return false
    }

    @inline(__always)
    private static func isAllASCIIDigits(_ u: String.UTF8View, from start: String.Index) -> Bool {
        var idx = start
        while idx < u.endIndex {
            let b = u[idx]
            if b < 0x30 || b > 0x39 { return false }
            idx = u.index(after: idx)
        }
        return true
    }

    static func collapseWhitespace(_ text: String) -> String {
        guard !text.isEmpty else { return "" }
        let u = text.utf8
        var needsWork = false
        var hasNonASCII = false
        var prevSpace = true
        for b in u {
            if b >= 0x80 { hasNonASCII = true; needsWork = true; break }
            if b == 0x20 {
                if prevSpace { needsWork = true; break }
                prevSpace = true
            } else if b <= 0x20 {
                needsWork = true; break
            } else {
                prevSpace = false
            }
        }
        if !needsWork && !prevSpace { return text }
        if !hasNonASCII {
            var buf: [UInt8] = []
            buf.reserveCapacity(u.count)
            var pendingSpace = false
            var asciiOnly = true
            for b in u {
                if b >= 0x80 { asciiOnly = false; break }
                if b == 0x20 || (b >= 0x09 && b <= 0x0D) {
                    if !buf.isEmpty { pendingSpace = true }
                } else {
                    if pendingSpace {
                        buf.append(0x20)
                        pendingSpace = false
                    }
                    buf.append(b)
                }
            }
            if asciiOnly {
                return String(decoding: buf, as: UTF8.self)
            }
        }
        var out = ""
        out.reserveCapacity(u.count)
        var pendingSpace = false
        for sc in text.unicodeScalars {
            if sc.properties.isWhitespace {
                if !out.isEmpty { pendingSpace = true }
            } else {
                if pendingSpace {
                    out.append(" ")
                    pendingSpace = false
                }
                out.unicodeScalars.append(sc)
            }
        }
        return out
    }

    private enum FastJsonErrorScanResult {
        case matched(String)
        case noMessage
        case fallback
    }

    @inline(__always)
    private static func skipJsonWS(_ u: String.UTF8View, _ idx: inout String.Index, _ end: String.Index) {
        while idx < end {
            let b = u[idx]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D {
                idx = u.index(after: idx)
            } else {
                break
            }
        }
    }

    private static func scanJsonString(_ text: String, _ u: String.UTF8View, _ idx: inout String.Index, _ end: String.Index) -> String? {
        guard idx < end && u[idx] == 0x22 /* " */ else { return nil }
        idx = u.index(after: idx)
        let contentStart = idx
        var hasEscape = false
        while idx < end {
            let b = u[idx]
            if b == 0x22 /* " */ {
                let contentEnd = idx
                idx = u.index(after: idx)
                if !hasEscape {
                    return String(text[contentStart..<contentEnd])
                }
                var bytes: [UInt8] = []
                bytes.reserveCapacity(u.distance(from: contentStart, to: contentEnd))
                var p = contentStart
                while p < contentEnd {
                    let c = u[p]
                    if c == 0x5C /* \ */ {
                        p = u.index(after: p)
                        guard p < contentEnd else { return nil }
                        let esc = u[p]
                        switch esc {
                        case 0x22: bytes.append(0x22)
                        case 0x5C: bytes.append(0x5C)
                        case 0x2F: bytes.append(0x2F)
                        case 0x62: bytes.append(0x08)
                        case 0x66: bytes.append(0x0C)
                        case 0x6E: bytes.append(0x0A)
                        case 0x72: bytes.append(0x0D)
                        case 0x74: bytes.append(0x09)
                        default: return nil // \uXXXX or unknown escape -> fallback
                        }
                        p = u.index(after: p)
                    } else {
                        bytes.append(c)
                        p = u.index(after: p)
                    }
                }
                return String(decoding: bytes, as: UTF8.self)
            } else if b == 0x5C /* \ */ {
                hasEscape = true
                idx = u.index(after: idx)
                guard idx < end else { return nil }
                idx = u.index(after: idx)
            } else if b < 0x20 {
                return nil
            } else {
                idx = u.index(after: idx)
            }
        }
        return nil
    }

    private static func skipJsonValue(_ u: String.UTF8View, _ idx: inout String.Index, _ end: String.Index) -> Bool {
        skipJsonWS(u, &idx, end)
        guard idx < end else { return false }
        let b = u[idx]
        if b == 0x22 /* " */ {
            idx = u.index(after: idx)
            while idx < end {
                let c = u[idx]
                if c == 0x22 { idx = u.index(after: idx); return true }
                if c == 0x5C {
                    idx = u.index(after: idx)
                    guard idx < end else { return false }
                } else if c < 0x20 {
                    return false
                }
                idx = u.index(after: idx)
            }
            return false
        } else if b == 0x7B /* { */ || b == 0x5B /* [ */ {
            var depth = 0
            while idx < end {
                let c = u[idx]
                if c == 0x22 {
                    idx = u.index(after: idx)
                    while idx < end {
                        let sc = u[idx]
                        if sc == 0x22 { idx = u.index(after: idx); break }
                        if sc == 0x5C {
                            idx = u.index(after: idx)
                            guard idx < end else { return false }
                        } else if sc < 0x20 {
                            return false
                        }
                        idx = u.index(after: idx)
                    }
                    continue
                } else if c == 0x7B || c == 0x5B {
                    depth += 1
                } else if c == 0x7D || c == 0x5D {
                    depth -= 1
                    if depth == 0 { idx = u.index(after: idx); return true }
                }
                idx = u.index(after: idx)
            }
            return false
        } else {
            let start = idx
            while idx < end {
                let c = u[idx]
                if c == 0x2C || c == 0x7D || c == 0x5D || c == 0x20 || c == 0x09 || c == 0x0A || c == 0x0D {
                    break
                }
                idx = u.index(after: idx)
            }
            return idx > start
        }
    }

    private static func fastExtractJsonErrorMessage(_ text: String, start: String.Index, end: String.Index) -> FastJsonErrorScanResult {
        let u = text.utf8
        let afterEnd = u.index(after: end)
        var idx = u.index(after: start)
        skipJsonWS(u, &idx, afterEnd)
        if idx < afterEnd && u[idx] == 0x7D /* } */ {
            idx = u.index(after: idx)
            return idx == afterEnd ? .noMessage : .fallback
        }

        var nestedErrorMsg: String? = nil
        var topError: String? = nil
        var topMessage: String? = nil
        var topDetail: String? = nil
        var topErrorDesc: String? = nil

        while idx < afterEnd {
            skipJsonWS(u, &idx, afterEnd)
            guard let key = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
            skipJsonWS(u, &idx, afterEnd)
            guard idx < afterEnd && u[idx] == 0x3A /* : */ else { return .fallback }
            idx = u.index(after: idx)
            skipJsonWS(u, &idx, afterEnd)
            guard idx < afterEnd else { return .fallback }

            if key == "error" {
                let vb = u[idx]
                if vb == 0x7B /* { */ {
                    idx = u.index(after: idx)
                    skipJsonWS(u, &idx, afterEnd)
                    if idx < afterEnd && u[idx] == 0x7D {
                        idx = u.index(after: idx)
                    } else {
                        while idx < afterEnd {
                            skipJsonWS(u, &idx, afterEnd)
                            guard let subKey = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                            skipJsonWS(u, &idx, afterEnd)
                            guard idx < afterEnd && u[idx] == 0x3A else { return .fallback }
                            idx = u.index(after: idx)
                            skipJsonWS(u, &idx, afterEnd)
                            guard idx < afterEnd else { return .fallback }
                            if subKey == "message" && u[idx] == 0x22 {
                                guard let s = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                                nestedErrorMsg = s
                            } else {
                                guard skipJsonValue(u, &idx, afterEnd) else { return .fallback }
                            }
                            skipJsonWS(u, &idx, afterEnd)
                            guard idx < afterEnd else { return .fallback }
                            if u[idx] == 0x2C /* , */ {
                                idx = u.index(after: idx)
                                continue
                            } else if u[idx] == 0x7D /* } */ {
                                idx = u.index(after: idx)
                                break
                            } else {
                                return .fallback
                            }
                        }
                    }
                } else if vb == 0x22 /* " */ {
                    guard let s = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                    topError = s
                } else {
                    guard skipJsonValue(u, &idx, afterEnd) else { return .fallback }
                }
            } else if key == "message" && u[idx] == 0x22 {
                guard let s = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                topMessage = s
            } else if key == "detail" && u[idx] == 0x22 {
                guard let s = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                topDetail = s
            } else if key == "error_description" && u[idx] == 0x22 {
                guard let s = scanJsonString(text, u, &idx, afterEnd) else { return .fallback }
                topErrorDesc = s
            } else {
                guard skipJsonValue(u, &idx, afterEnd) else { return .fallback }
            }

            skipJsonWS(u, &idx, afterEnd)
            guard idx < afterEnd else { return .fallback }
            if u[idx] == 0x2C /* , */ {
                idx = u.index(after: idx)
                continue
            } else if u[idx] == 0x7D /* } */ {
                idx = u.index(after: idx)
                break
            } else {
                return .fallback
            }
        }
        guard idx == afterEnd else { return .fallback }

        for candidate in [nestedErrorMsg, topError, topMessage, topDetail, topErrorDesc] {
            if let raw = candidate {
                let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                if !clean.isEmpty { return .matched(clean) }
            }
        }
        return .noMessage
    }

    static func extractJsonErrorMessage(_ text: String) -> String? {
        let u = text.utf8
        guard let start = u.firstIndex(of: 0x7B),
              let end = u.lastIndex(of: 0x7D),
              end > start else { return nil }
        switch fastExtractJsonErrorMessage(text, start: start, end: end) {
        case .matched(let clean):
            return clean
        case .noMessage:
            break
        case .fallback:
            let slice = String(text[start...end])
            if let data = slice.data(using: .utf8), let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
                if let errDict = obj["error"] as? [String: Any], let msg = errDict["message"] as? String {
                    let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !clean.isEmpty { return clean }
                }
                for key in ["error", "message", "detail", "error_description"] {
                    if let msg = obj[key] as? String {
                        let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
                        if !clean.isEmpty { return clean }
                    }
                }
            }
            if let rawMsg = matchJsonMessageFallback(in: slice) {
                let unescaped = rawMsg.replacingOccurrences(of: "\\\"", with: "\"").replacingOccurrences(of: "\\n", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
                if unescaped.count >= 4 { return unescaped }
            }
            return nil
        }
        let slice = String(text[start...end])
        if let rawMsg = matchJsonMessageFallback(in: slice) {
            let unescaped = rawMsg.replacingOccurrences(of: "\\\"", with: "\"").replacingOccurrences(of: "\\n", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
            if unescaped.count >= 4 { return unescaped }
        }
        return nil
    }
    static func shortenSingleLine(_ text: String) -> (summary: String, truncated: Bool) {
        let normalized = collapseWhitespace(text)
        guard normalized.count > summaryMax else { return (normalized, false) }
        let windowLen = min(normalized.count, summaryMax + 2)
        let windowEndIdx = normalized.index(normalized.startIndex, offsetBy: windowLen)
        var idx = normalized.startIndex
        var charPos = 0
        while idx < windowEndIdx {
            let ch = normalized[idx]
            let nextIdx = normalized.index(after: idx)
            let punctEnd = charPos + 1
            if punctEnd >= 24 && punctEnd <= summaryMax {
                var matched = false
                if ch == "。" || ch == "？" || ch == "！" { // i18n:allow-cjk
                    matched = true
                } else if ch == "?" || ch == "!" {
                    if nextIdx < windowEndIdx && normalized[nextIdx].isWhitespace {
                        matched = true
                    }
                } else if ch == "." {
                    if nextIdx < windowEndIdx && normalized[nextIdx].isWhitespace {
                        var afterWs = nextIdx
                        while afterWs < windowEndIdx && normalized[afterWs].isWhitespace {
                            afterWs = normalized.index(after: afterWs)
                        }
                        if afterWs < windowEndIdx,
                           let firstScalar = normalized[afterWs].unicodeScalars.first,
                           isSentenceNextStarter(firstScalar) {
                            matched = true
                        }
                    }
                }
                if matched {
                    return (String(normalized[..<nextIdx]).trimmingCharacters(in: .whitespaces), true)
                }
            }
            idx = nextIdx
            charPos += 1
        }
        if let semiRange = normalized.range(of: "; ") {
            let semiPos = normalized.distance(from: normalized.startIndex, to: semiRange.lowerBound)
            if semiPos >= 32 && semiPos <= summaryMax {
                return ("\(String(normalized[..<semiRange.lowerBound]).trimmingCharacters(in: .whitespaces))…", true)
            }
        }
        let maxIdx = normalized.index(normalized.startIndex, offsetBy: summaryMax)
        let prefix = normalized[..<maxIdx]
        if let spaceIdx = prefix.lastIndex(of: " ") {
            let spacePos = normalized.distance(from: normalized.startIndex, to: spaceIdx)
            if spacePos >= 120 {
                return ("\(String(normalized[..<spaceIdx]).trimmingCharacters(in: .whitespaces))…", true)
            }
        }
        return ("\(String(prefix).trimmingCharacters(in: .whitespaces))…", true)
    }
}
func parseChatErrorUncached(_ input: String) -> ParsedChatError {
    let raw = input.trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty { return ParsedChatError(source: nil, code: nil, summary: "", raw: "", hasDetails: false) }
    var rest = raw
    var strippedContext = false
    var routineName: String? = nil
    var routineKind: String? = nil
    var taskKind: String? = nil
    if let rt = ChatErrorParser.stripRoutinePrefix(rest) {
        routineKind = rt.kind
        routineName = rt.name
        rest = rt.rest
    } else if rest.lowercased().hasPrefix("task failed:") {
        taskKind = "failed"
        rest = String(rest.dropFirst("task failed:".count)).trimmingCharacters(in: .whitespacesAndNewlines)
    } else if rest.lowercased().hasPrefix("task cancelled:") {
        taskKind = "cancelled"
        rest = String(rest.dropFirst("task cancelled:".count)).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    if let en = ChatErrorParser.stripEnExecPrefix(rest) {
        strippedContext = en.hasContext
        rest = en.rest
    } else if let zh = ChatErrorParser.stripZhExecPrefix(rest) {
        strippedContext = zh.hasContext
        rest = zh.rest
    }
    var source: String? = nil
    if rest.utf8.contains(0x22 /* " */),
       let hp = ChatErrorParser.matchHarnessPrefix(in: rest) {
        source = hp.source
        rest = String(rest[hp.restStart...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var code: String? = nil
    var hadTrailingSubcode = false
    if rest.utf8.last == 0x29 /* ) */,
       let th = ChatErrorParser.matchTrailingHTTP(in: rest) {
        code = ChatErrorParser.collapseWhitespace(th.httpPart).uppercased()
        if let sub = th.subcode?.trimmingCharacters(in: .whitespacesAndNewlines), !sub.isEmpty { hadTrailingSubcode = true }
        let stripped = String(rest[..<th.matchStart]).trimmingCharacters(in: .whitespacesAndNewlines)
        if !stripped.isEmpty { rest = stripped }
    } else if let status = ChatErrorParser.matchInlineHTTP(in: rest) ?? ChatErrorParser.matchPhraseHTTP(in: rest) {
        code = "HTTP \(status)"
    }
    var candidate = rest
    var transformed = false
    if candidate.utf8.contains(0x7B /* { */), let jsonMsg = ChatErrorParser.extractJsonErrorMessage(candidate) {
        candidate = jsonMsg
        transformed = true
    }
    var firstNonEmpty: String? = nil
    var secondNonEmpty: String? = nil
    var nonStackAfterFirst: String? = nil
    var lineCount = 0
    for rawLine in candidate.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline) {
        let trimmed = rawLine.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { continue }
        lineCount += 1
        if firstNonEmpty == nil {
            firstNonEmpty = trimmed
        } else {
            if secondNonEmpty == nil { secondNonEmpty = trimmed }
            if nonStackAfterFirst == nil && !trimmed.hasPrefix("at ") { nonStackAfterFirst = trimmed }
            if nonStackAfterFirst != nil { break }
        }
    }
    if lineCount > 1, let first = firstNonEmpty {
        transformed = true
        if ChatErrorParser.isGenericFirstLine(first) {
            candidate = nonStackAfterFirst ?? secondNonEmpty ?? first
        } else {
            candidate = first
        }
    } else if let only = firstNonEmpty {
        candidate = only
    }
    let shortened = ChatErrorParser.shortenSingleLine(candidate)
    if shortened.truncated { transformed = true }
    let summary = shortened.summary.isEmpty ? raw : shortened.summary
    let interruptedShutdown = summary.lowercased() == "interrupted by hub shutdown"
    let hasDetails = transformed || raw.utf8.contains(0x0A) || strippedContext || hadTrailingSubcode
    return ParsedChatError(source: source, code: code, summary: summary, raw: raw, hasDetails: hasDetails, routineName: routineName, routineKind: routineKind, taskKind: taskKind, interruptedShutdown: interruptedShutdown)
}
func formatChatErrorTitle(_ parsed: ParsedChatError, notice: LocalizedNotice? = nil, t: (String, [String: String]) -> String) -> String {
    if notice?.code == "routine_failed", let name = notice?.params?["name"], !name.isEmpty {
        return t("chatErrorRoutineFailedTitle", ["name": name])
    }
    if notice?.code == "task_failed" || parsed.taskKind == "failed" {
        return t("chatErrorTaskFailedTitle", [:])
    }
    if notice?.code == "task_cancelled" || parsed.taskKind == "cancelled" {
        return t("chatErrorTaskCancelledTitle", [:])
    }
    if let name = parsed.routineName, !name.isEmpty {
        if parsed.routineKind == "failed" { return t("chatErrorRoutineFailedTitle", ["name": name]) }
        if parsed.routineKind == "auto_healed" { return t("chatErrorRoutineAutoHealedTitle", ["name": name]) }
    }
    return t("chatErrorTitle", [:])
}
func formatChatErrorPill(_ parsed: ParsedChatError, notice: LocalizedNotice? = nil, t: (String, [String: String]) -> String) -> String {
    if notice?.code == "execution_interrupted_shutdown" || parsed.interruptedShutdown {
        return t("chatErrorInterruptedShutdown", [:])
    }
    if notice?.code == "routine_failed", let name = notice?.params?["name"], !name.isEmpty {
        let sum = parsed.summary.isEmpty ? (notice?.params?["detail"] ?? "") : parsed.summary
        return sum.isEmpty
            ? t("chatErrorRoutineFailedTitle", ["name": name])
            : t("chatErrorRoutineFailed", ["name": name, "summary": sum])
    }
    if notice?.code == "task_failed" || parsed.taskKind == "failed" {
        let reason = formatTaskReasonCode(notice?.params?["reasonCode"], params: notice?.params, t: t)
            ?? localizeTaskReasonText(parsed.summary, t: t)
        return reason.isEmpty ? t("chatErrorTaskFailedTitle", [:]) : t("chatErrorTaskFailed", ["summary": reason])
    }
    if notice?.code == "task_cancelled" || parsed.taskKind == "cancelled" {
        let reason = formatTaskReasonCode(notice?.params?["reasonCode"], params: notice?.params, t: t)
            ?? localizeTaskReasonText(parsed.summary, t: t)
        return reason.isEmpty ? t("chatErrorTaskCancelledTitle", [:]) : t("chatErrorTaskCancelled", ["summary": reason])
    }
    if let name = parsed.routineName, !name.isEmpty {
        if parsed.routineKind == "failed" {
            return parsed.summary.isEmpty
                ? t("chatErrorRoutineFailedTitle", ["name": name])
                : t("chatErrorRoutineFailed", ["name": name, "summary": parsed.summary])
        }
        if parsed.routineKind == "auto_healed" {
            return parsed.summary.isEmpty
                ? t("chatErrorRoutineAutoHealedTitle", ["name": name])
                : t("chatErrorRoutineAutoHealed", ["name": name, "summary": parsed.summary])
        }
    }
    let localized = localizeTaskReasonText(parsed.summary, t: t)
    return localized.isEmpty ? t("chatErrorTitle", [:]) : localized
}
func localizeRoutineReceiptText(_ text: String, t: (String, [String: String]) -> String) -> String {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard let first = trimmed.utf8.first, first == 0x41 || first == 0x61 else { return text }
    let parsed = parseChatError(trimmed)
    if parsed.routineKind == "auto_healed", let name = parsed.routineName, !name.isEmpty {
        return formatChatErrorPill(parsed, t: t)
    }
    return text
}
func parseChatError(_ input: String) -> ParsedChatError {
    let key: NSString? = input.utf8.count <= 8192 ? (input as NSString) : nil
    if let key, let cached = parsedChatErrorCache.object(forKey: key) { return cached.value }
    let parsed = parseChatErrorUncached(input)
    if let key { parsedChatErrorCache.setObject(ParsedChatErrorBox(parsed), forKey: key) }
    return parsed
}
struct ChatErrorCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var text: String; var notice: LocalizedNotice? = nil; var inSidebar: Bool = false; var taskId: String? = nil; var onOpenTask: (() -> Void)? = nil
    @State private var showDetail = false
    @State private var copied = false
    @State private var copyFeedbackSeq = 0
    @State private var formContentHeight: CGFloat = 0
    @State private var headerHeight: CGFloat = 52
    private var parsed: ParsedChatError { parseChatError(text) }; private func estimatedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat { let rawLines = info.raw.split(separator: "\n", omittingEmptySubsequences: false).reduce(0) { acc, line in acc + max(1, Int(ceil(Double(max(1, line.count)) / 54.0))) }; var bodyHeight = CGFloat(max(1, rawLines)) * 16 + 22; if info.hasDetails || !meta.isEmpty { var metaSection: CGFloat = 22; if !meta.isEmpty { metaSection += 26 }; if info.hasDetails { let sumLines = max(1, Int(ceil(Double(max(1, info.summary.count)) / 42.0))); metaSection += CGFloat(sumLines) * 19 + 8 }; bodyHeight += metaSection + 22 }; if onOpenTask != nil && !(taskId ?? "").isEmpty { bodyHeight += 64 }; return min(max(headerHeight + 8 + bodyHeight + 14, 106), 460) }; private func resolvedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat { if formContentHeight > 0 { return min(max(headerHeight + formContentHeight, 106), 460) }; return estimatedPopoverHeight(info: info, meta: meta) }
    var body: some View {
        let info = parsed
        let meta = [info.source, info.code].compactMap { $0 }.joined(separator: " · ")
        let translate: (String, [String: String]) -> String = { key, vars in vars.isEmpty ? hub.t(key) : hub.t(key, vars) }
        let titleText = formatChatErrorTitle(info, notice: notice, t: translate)
        let pillText = formatChatErrorPill(info, notice: notice, t: translate)
        let popoverHeight = resolvedPopoverHeight(info: info, meta: meta)
        Button { showDetail = true } label: {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.pinkInk)
                Text(pillText).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail)
                if let code = info.code, !code.isEmpty { Text(code).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).fixedSize(horizontal: true, vertical: false).layoutPriority(1) }
                Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute)
            }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: 34).background(p.card, in: Capsule()).hubCompactPillHitTarget()
        }.buttonStyle(PressStyle()).sensoryFeedback(.success, trigger: copyFeedbackSeq).accessibilityLabel(pillText).accessibilityHint(hub.t("chatErrorShowDetails"))
        .popover(isPresented: $showDetail) {
            HubSheetScaffold(
                title: titleText,
                closeTitle: hub.t("close"),
                onClose: { showDetail = false },
                actionTitle: copied ? hub.t("copied") : hub.t("copy"),
                onAction: {
                    copyToClipboard(info.raw)
                    copyFeedbackSeq += 1
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                },
                onHeaderHeightChange: { height in headerHeight = height }
            ) {
                Form {
                    if info.hasDetails || !meta.isEmpty {
                        Section {
                            if !meta.isEmpty { Label { Text(meta).font(AppFont.font(.secondary)).foregroundStyle(p.mute) } icon: { Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.pinkInk) } }
                            if info.hasDetails { Text(info.summary).font(AppFont.font(.body)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                        }
                    }
                    Section { Text(info.raw).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                    if let onOpenTask, !(taskId ?? "").isEmpty {
                        Section {
                            Button {
                                showDetail = false
                                onOpenTask()
                            } label: { Label(hub.t("rtOpenTask"), systemImage: "arrow.up.right.square").frame(maxWidth: .infinity) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                            .controlSize(platformControlSize)
                        }
                    }
                }.hubForm(compactBottom: true) { height in formContentHeight = height }
            }.frame(minWidth: compact ? nil : 320, idealWidth: compact ? nil : 420, maxWidth: compact ? nil : 460, minHeight: compact ? nil : popoverHeight, idealHeight: compact ? nil : popoverHeight, maxHeight: compact ? nil : 460).hubCompactFitDetents(compact, height: popoverHeight + 24).environment(\.palette, p).environment(\.colorScheme, p.dark ? .dark : .light).environment(\.hubCompact, compact)
        }.frame(maxWidth: 440, alignment: .center).frame(maxWidth: .infinity, alignment: .center).padding(.vertical, inSidebar ? 4 : 6).onChange(of: showDetail) { _, open in
            if !open { copied = false; formContentHeight = 0 }
        }
    }
}
