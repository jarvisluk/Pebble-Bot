import SwiftUI
private final class InlineAttrBox {
    let attr: AttributedString
    init(_ attr: AttributedString) { self.attr = attr }
}
private final class InlineCacheKey: NSObject {
    let lang: String
    let isDark: Bool
    let mathSize: Int
    let colorTag: UInt8
    let colorDesc: String
    let src: String
    private let cachedHash: Int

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
        // O(1) bounded prefix/suffix UTF-8 sample hash (matches NSString.hash O(1) cost without bridging/copying);
        // isEqual still verifies full `src == other.src` for collision safety.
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

    override var hash: Int { cachedHash }
    override func isEqual(_ object: Any?) -> Bool {
        guard let other = object as? InlineCacheKey else { return false }
        if self === other { return true }
        return cachedHash == other.cachedHash
            && isDark == other.isDark
            && mathSize == other.mathSize
            && colorTag == other.colorTag
            && lang == other.lang
            && (colorTag != 0 || colorDesc == other.colorDesc)
            && src == other.src
    }
}
private let inlineCache: NSCache<InlineCacheKey, InlineAttrBox> = { let c = NSCache<InlineCacheKey, InlineAttrBox>(); c.countLimit = 4096; return c }()
private let safeInlineTags = Set(["sup", "sub", "u", "s", "del", "b", "strong", "i", "em", "code", "kbd", "mark"])
private let bareURLPrecedingChars: Set<Character> = Set("([:：，。、；！？（「『【《") // i18n:allow-cjk
private let inlineEscapableChars: Set<Character> = Set("\\`*_{}[]()#+-.!|>~$")
private let bareURLTrailingPunct: Set<Character> = Set(".,;:!?。，；：！？、）】」』》\"'") // i18n:allow-cjk
extension MarkdownText {
    static func hasCachedInline(_ src: String, palette: Palette, colorTag: UInt8 = 1, mathBaseSize: CGFloat = AppFont.body) -> Bool {
        let key = InlineCacheKey(lang: L.lang, isDark: palette.dark, mathSize: Int(mathBaseSize.rounded()), colorTag: colorTag, colorDesc: "", src: src)
        return inlineCache.object(forKey: key) != nil
    }
    private static func isWordChar(_ ch: Character?) -> Bool { guard let ch else { return false }; return ch.isLetter || ch.isNumber || ch == "_" }
    private static func isASCIILetter(_ ch: Character) -> Bool { guard let v = ch.asciiValue else { return false }; return (v >= 65 && v <= 90) || (v >= 97 && v <= 122) }
    private static func asciiLower(_ ch: Character) -> UInt8? { guard let v = ch.asciiValue else { return nil }; if v >= 65 && v <= 90 { return v + 32 }; return v }
    private static func isBrTag(_ chars: [Character], start: Int, gtIdx: Int) -> Bool {
        guard gtIdx >= start + 3 else { return false }
        guard asciiLower(chars[start + 1]) == 98 /* b */, asciiLower(chars[start + 2]) == 114 /* r */ else { return false }
        var p = start + 3
        while p < gtIdx && chars[p].isWhitespace { p += 1 }
        if p < gtIdx && chars[p] == "/" { p += 1 }
        return p == gtIdx
    }
    private static func matchASCIIPrefixLower(_ chars: [Character], from start: Int, limit: Int, bytes: [UInt8]) -> Bool {
        guard start + bytes.count <= limit else { return false }
        for k in 0..<bytes.count {
            if asciiLower(chars[start + k]) != bytes[k] { return false }
        }
        return true
    }
    private static func extractAutolink(_ chars: [Character], start: Int, gtIdx: Int) -> String? {
        let s = start + 1
        guard s < gtIdx else { return nil }
        let matchedPrefix =
            matchASCIIPrefixLower(chars, from: s, limit: gtIdx, bytes: [104, 116, 116, 112, 115, 58, 47, 47]) || // https://
            matchASCIIPrefixLower(chars, from: s, limit: gtIdx, bytes: [104, 116, 116, 112, 58, 47, 47]) || // http://
            matchASCIIPrefixLower(chars, from: s, limit: gtIdx, bytes: [109, 97, 105, 108, 116, 111, 58]) || // mailto:
            matchASCIIPrefixLower(chars, from: s, limit: gtIdx, bytes: [102, 105, 108, 101, 58, 47, 47]) // file://
        guard matchedPrefix else { return nil }
        var p = s
        while p < gtIdx {
            if chars[p].isWhitespace { return nil }
            p += 1
        }
        return String(chars[s..<gtIdx])
    }
    private static func isNumericOnly(_ chars: [Character], start: Int, end: Int) -> Bool {
        guard start < end else { return false }
        var p = start
        var digitsBefore = 0
        while p < end, let v = chars[p].asciiValue, v >= 48 && v <= 57 {
            digitsBefore += 1
            p += 1
        }
        guard digitsBefore > 0 else { return false }
        if p == end { return true }
        if chars[p] == "." || chars[p] == "," {
            p += 1
            var digitsAfter = 0
            while p < end, let v = chars[p].asciiValue, v >= 48 && v <= 57 {
                digitsAfter += 1
                p += 1
            }
            return digitsAfter > 0 && p == end
        }
        return false
    }
    private static func findClosingHTMLTag(_ chars: [Character], from start: Int, tagBytes: [UInt8]) -> (closeStart: Int, closeEnd: Int)? { let n = chars.count; let tagLen = tagBytes.count; var j = start; let limit = n - (tagLen + 3); while j <= limit { if chars[j] == "<", chars[j + 1] == "/", chars[j + 2 + tagLen] == ">" { var matched = true; for k in 0..<tagLen { if asciiLower(chars[j + 2 + k]) != tagBytes[k] { matched = false; break } }; if matched { return (j, j + tagLen + 3) } }; j += 1 }; return nil }
    private static let hrefAttrBytes: [UInt8] = [104, 114, 101, 102] // "href"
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
        let chars = Array(src)
        let n = chars.count
        guard n >= 11, chars[0] == "<", asciiLower(chars[1]) == 97, chars[2].isWhitespace else { return nil }
        var gtIdx: Int? = nil
        var j = 3
        while j < n { if chars[j] == ">" { gtIdx = j; break }; j += 1 }
        guard let gt = gtIdx,
              let href = extractSafeAnchorHref(in: chars, from: 3, gtIdx: gt),
              let (closeStart, closeEnd) = findClosingHTMLTag(chars, from: gt + 1, tagBytes: [97]) else { return nil }
        return (href, String(chars[(gt + 1)..<closeStart]), closeEnd)
    }
    private static func resolvedLinkURL(_ rawHref: String) -> URL? { switch WorkspaceLinkResolver.classifyHref(rawHref, allowMailto: true) { case .external: return WorkspaceLinkResolver.makeExternalURL(rawHref); case .file: return WorkspaceLinkResolver.makeInternalFileURL(rawHref); case .unsafe: return nil } }
    private static func hasNoInlineSyntax(_ src: String) -> Bool {
        func scan(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
            let n = buf.count
            var i = 0
            while i < n {
                let b = buf[i]
                switch b {
                case 92, 96, 60, 33, 91, 36, 42, 95, 126:
                    return false
                case 104:
                    if i + 7 < n && buf[i + 1] == 116 && buf[i + 2] == 116 && buf[i + 3] == 112 {
                        if (buf[i + 4] == 58 && buf[i + 5] == 47 && buf[i + 6] == 47) ||
                           (buf[i + 4] == 115 && buf[i + 5] == 58 && buf[i + 6] == 47 && buf[i + 7] == 47) {
                            return false
                        }
                    }
                default:
                    break
                }
                i += 1
            }
            return true
        }
        if let res = src.utf8.withContiguousStorageIfAvailable(scan) { return res }
        return Array(src.utf8).withUnsafeBufferPointer(scan)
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
        if let cacheKey, let cached = inlineCache.object(forKey: cacheKey) { return cached.attr }
        if hasNoInlineSyntax(src) {
            var plain = AttributedString(src)
            plain.foregroundColor = baseColor
            if let cacheKey { inlineCache.setObject(InlineAttrBox(plain), forKey: cacheKey) }
            return plain
        }
        let chars = Array(src); let n = chars.count; var i = 0; var plainBuf = ""; var plainRunStart = -1
        // Bitmask of delimiter kinds already proven to have no closing match in the remainder of `chars`:
        // bit 0: ***, bit 1: ___, bit 2: **, bit 3: __, bit 4: ~~, bit 5: *, bit 6: _, bit 7: single `
        var exhaustedDelims: UInt8 = 0
        // Index up to which no closing ']' exists on the current line (avoids O(N^2) rescan on unclosed '[' runs).
        var noCloseBracketBefore = -1
        func commitPlainRun(upTo limit: Int) {
            if plainRunStart >= 0 {
                if limit > plainRunStart {
                    plainBuf.append(contentsOf: chars[plainRunStart..<limit])
                }
                plainRunStart = -1
            }
        }
        func flushPlain(upTo limit: Int? = nil) {
            if let limit { commitPlainRun(upTo: limit) } else { commitPlainRun(upTo: i) }
            if !plainBuf.isEmpty { var a = AttributedString(plainBuf); a.foregroundColor = baseColor; result.append(a); plainBuf.removeAll(keepingCapacity: true) }
        }
        func appendStyled(_ sub: String, bold: Bool = false, italic: Bool = false, strike: Bool = false, underline: Bool = false) { var inner = buildInlineAttributed(sub, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache); for run in inner.runs { if bold { inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.stronglyEmphasized) }; if italic { inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.emphasized) }; if strike { inner[run.range].strikethroughStyle = .single; inner[run.range].foregroundColor = palette.text2 }; if underline { inner[run.range].underlineStyle = .single } }; result.append(inner) }
        while i < n {
            let ch = chars[i]
            if ch == "\\", i + 1 < n, inlineEscapableChars.contains(chars[i + 1]) { commitPlainRun(upTo: i); plainBuf.append(chars[i + 1]); i += 2; continue }
            if ch == "`" { var ticks = 0; while i + ticks < n, chars[i + ticks] == "`" { ticks += 1 }; if ticks == 1 && (exhaustedDelims & 128) != 0 { if plainRunStart < 0 { plainRunStart = i }; i += 1; continue }; if let end = findCharRun(chars, from: i + ticks, char: "`", count: ticks) { flushPlain(); var content = String(chars[(i + ticks)..<end]); if ticks >= 2, content.hasPrefix(" "), content.hasSuffix(" "), !content.trimmingCharacters(in: .whitespaces).isEmpty { content = String(content.dropFirst().dropLast()) }; var codeAttr = AttributedString(content); codeAttr.font = AppFont.font(.secondary, design: .monospaced); codeAttr.inlinePresentationIntent = .code; codeAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06); codeAttr.foregroundColor = baseColor; result.append(codeAttr); i = end + ticks; continue } else if ticks == 1 { exhaustedDelims |= 128 } }
            if ch == "<", i + 1 < n, isASCIILetter(chars[i + 1]) {
                let searchLimit = min(n, i + 512); var gtIdx: Int? = nil
                var j = i + 2
                while j < searchLimit { if chars[j] == ">" { gtIdx = j; break }; j += 1 }
                if let gtIdx {
                    if isBrTag(chars, start: i, gtIdx: gtIdx) { commitPlainRun(upTo: i); plainBuf.append("\n"); i = gtIdx + 1; continue }
                    if let urlStr = extractAutolink(chars, start: i, gtIdx: gtIdx), let url = resolvedLinkURL(urlStr) { flushPlain(); var linkAttr = AttributedString(urlStr); linkAttr.link = url; linkAttr.foregroundColor = palette.accent; linkAttr.underlineStyle = .single; result.append(linkAttr); i = gtIdx + 1; continue }
                    var tagEnd = i + 1
                    while tagEnd < gtIdx, isASCIILetter(chars[tagEnd]) { tagEnd += 1 }
                    let tagName = String(chars[(i + 1)..<tagEnd]).lowercased()
                    if tagName == "a", tagEnd < gtIdx, chars[tagEnd].isWhitespace,
                       let (closeStart, closeEnd) = findClosingHTMLTag(chars, from: gtIdx + 1, tagBytes: [97]),
                       let anchorHref = extractSafeAnchorHref(in: chars, from: tagEnd + 1, gtIdx: gtIdx) { let anchorInner = String(chars[(gtIdx + 1)..<closeStart]); flushPlain(); if let url = resolvedLinkURL(anchorHref) { var linkAttr = buildInlineAttributed(anchorInner, palette: palette, baseColor: palette.accent, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: 3, useCache: useCache); for run in linkAttr.runs { linkAttr[run.range].link = url; linkAttr[run.range].foregroundColor = palette.accent; linkAttr[run.range].underlineStyle = .single }; result.append(linkAttr) } else { result.append(buildInlineAttributed(anchorInner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)) }; i = closeEnd; continue } else if tagEnd == gtIdx, safeInlineTags.contains(tagName),
                              let (closeStart, closeEnd) = findClosingHTMLTag(chars, from: gtIdx + 1, tagBytes: Array(tagName.utf8)) {
                        let inner = String(chars[(gtIdx + 1)..<closeStart])
                        flushPlain()
                        switch tagName {
                        case "code", "kbd":
                            var tagAttr = AttributedString(inner); tagAttr.font = AppFont.font(.secondary, design: .monospaced); tagAttr.inlinePresentationIntent = .code; tagAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06); tagAttr.foregroundColor = baseColor
                            result.append(tagAttr)
                        case "sup", "sub":
                            var scriptAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache); let scale = max(1.0, mathBaseSize / AppFont.body)
                            for run in scriptAttr.runs { scriptAttr[run.range].font = AppFont.font(.caption); scriptAttr[run.range].baselineOffset = (tagName == "sup" ? 5 : -3) * scale }
                            result.append(scriptAttr)
                        case "mark":
                            var markAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
                            for run in markAttr.runs { markAttr[run.range].backgroundColor = palette.s2 }
                            result.append(markAttr)
                        case "b", "strong": appendStyled(inner, bold: true)
                        case "i", "em": appendStyled(inner, italic: true)
                        case "s", "del": appendStyled(inner, strike: true)
                        case "u": appendStyled(inner, underline: true)
                        default: result.append(buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache))
                        }
                        i = closeEnd; continue
                    }
                }
            }
            if ch == "!", i + 1 < n, chars[i + 1] == "[" {
                if i + 2 >= noCloseBracketBefore {
                    let scan = findSingleCharWithLineStop(chars, from: i + 2, target: "]")
                    if let closeB = scan.found {
                        if closeB + 1 < n, chars[closeB + 1] == "(",
                           let closeP = findMatchingParen(chars, openIdx: closeB + 1) { var altStart = i + 2; var altEnd = closeB; while altStart < altEnd && chars[altStart].isWhitespace { altStart += 1 }; while altEnd > altStart && chars[altEnd - 1].isWhitespace { altEnd -= 1 }; let alt = altStart < altEnd ? String(chars[altStart..<altEnd]) : ""; var urlStart = closeB + 2; while urlStart < closeP && chars[urlStart].isWhitespace { urlStart += 1 }; var urlEnd = urlStart; while urlEnd < closeP && !chars[urlEnd].isWhitespace { urlEnd += 1 }; let urlStr = urlStart < urlEnd ? String(chars[urlStart..<urlEnd]) : ""; flushPlain(); let label = alt.isEmpty ? L.t("mdImageFallback") : L.t("mdImageFallbackAlt", ["alt": alt]); var imgAttr = AttributedString(label); if let url = URL(string: urlStr), WorkspaceLinkResolver.classifyHref(urlStr, allowMailto: false) == .external { imgAttr.link = url; imgAttr.foregroundColor = palette.accent; imgAttr.underlineStyle = .single } else { imgAttr.foregroundColor = palette.text2; imgAttr.backgroundColor = palette.s1 }; result.append(imgAttr); i = closeP + 1; continue }
                    } else {
                        noCloseBracketBefore = scan.stoppedAt
                    }
                }
            }
            if ch == "[", i + 1 < n, chars[i + 1] == "^" { let searchLimit = min(n, i + 128); var closeIdx: Int? = nil; var j = i + 2; while j < searchLimit { if chars[j] == "\n" { break }; if chars[j] == "]" { if j > i + 2 && !(j + 1 < n && chars[j + 1] == ":") { closeIdx = j }; break }; j += 1 }; if let closeIdx { let id = String(chars[(i + 2)..<closeIdx]); flushPlain(); var fnAttr = AttributedString("[\(id)]"); let fnScale = max(1.0, mathBaseSize / AppFont.body); fnAttr.font = AppFont.font(.caption, weight: .semibold); fnAttr.foregroundColor = palette.text2; fnAttr.baselineOffset = 4 * fnScale; result.append(fnAttr); i = closeIdx + 1; continue } }
            if ch == "[" {
                if i + 1 >= noCloseBracketBefore {
                    let scan = findSingleCharWithLineStop(chars, from: i + 1, target: "]")
                    if let closeB = scan.found {
                        if closeB + 1 < n, chars[closeB + 1] == "(",
                           let closeP = findMatchingParen(chars, openIdx: closeB + 1) { let label = String(chars[(i + 1)..<closeB]); let rawTarget = String(chars[(closeB + 2)..<closeP]); let urlStr = WorkspaceLinkResolver.parseLinkTarget(rawTarget); if let url = resolvedLinkURL(urlStr) { flushPlain(); var linkAttr = buildInlineAttributed(label, palette: palette, baseColor: palette.accent, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: 3, useCache: useCache); for run in linkAttr.runs { linkAttr[run.range].link = url; linkAttr[run.range].foregroundColor = palette.accent; linkAttr[run.range].underlineStyle = .single }; result.append(linkAttr); i = closeP + 1; continue } }
                    } else {
                        noCloseBracketBefore = scan.stoppedAt
                    }
                }
            }
            if ch == "$", (i == 0 || chars[i - 1] != "$"), i + 1 < n, chars[i + 1] != "$", !chars[i + 1].isWhitespace { var end: Int? = nil; var j = i + 1; while j < n { if chars[j] == "\\", j + 1 < n { j += 2; continue }; if chars[j] == "\n" { break }; if chars[j] == "$" { if j > i + 1, !chars[j - 1].isWhitespace, !(j + 1 < n && chars[j + 1].isNumber) { end = j }; break }; j += 1 }; if let end, !isNumericOnly(chars, start: i + 1, end: end) { let expr = String(chars[(i + 1)..<end]); flushPlain(); var padL = AttributedString(" "); padL.backgroundColor = palette.s1; result.append(padL); var mathAttr = renderMathAttributed(expr, baseColor: baseColor, baseSize: mathBaseSize); for run in mathAttr.runs { mathAttr[run.range].backgroundColor = palette.s1 }; result.append(mathAttr); var padR = AttributedString(" "); padR.backgroundColor = palette.s1; result.append(padR); i = end + 1; continue } }
            if i + 2 < n, ((chars[i] == "*" && chars[i + 1] == "*" && chars[i + 2] == "*") || (chars[i] == "_" && chars[i + 1] == "_" && chars[i + 2] == "_")),
               i + 3 < n, !chars[i + 3].isWhitespace { let delim = chars[i]; let isUnder = delim == "_"; let bit: UInt8 = isUnder ? 2 : 1; if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil)) { if let end = findClosingDelim(chars, from: i + 3, delim: delim, count: 3, checkWord: isUnder) { flushPlain(); appendStyled(String(chars[(i + 3)..<end]), bold: true, italic: true); i = end + 3; continue } else { exhaustedDelims |= bit } } }
            if i + 1 < n, ((chars[i] == "*" && chars[i + 1] == "*") || (chars[i] == "_" && chars[i + 1] == "_")),
               i + 2 < n, !chars[i + 2].isWhitespace { let delim = chars[i]; let isUnder = delim == "_"; let bit: UInt8 = isUnder ? 8 : 4; if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil)) { if let end = findClosingDelim(chars, from: i + 2, delim: delim, count: 2, checkWord: isUnder) { flushPlain(); appendStyled(String(chars[(i + 2)..<end]), bold: true); i = end + 2; continue } else { exhaustedDelims |= bit } } }
            if i + 1 < n, chars[i] == "~", chars[i + 1] == "~", i + 2 < n, !chars[i + 2].isWhitespace { if (exhaustedDelims & 16) == 0 { if let end = findClosingDelim(chars, from: i + 2, delim: "~", count: 2, checkWord: false) { flushPlain(); appendStyled(String(chars[(i + 2)..<end]), strike: true); i = end + 2; continue } else { exhaustedDelims |= 16 } } }
            if (ch == "*" || ch == "_"), i + 1 < n, !chars[i + 1].isWhitespace, chars[i + 1] != ch { let isUnder = ch == "_"; let bit: UInt8 = isUnder ? 64 : 32; if (exhaustedDelims & bit) == 0 && (!isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil)) { if let end = findClosingDelim(chars, from: i + 1, delim: ch, count: 1, checkWord: isUnder) { flushPlain(); appendStyled(String(chars[(i + 1)..<end]), italic: true); i = end + 1; continue } else { exhaustedDelims |= bit } } }
            if ch == "h",
               i + 7 < n,
               chars[i + 1] == "t",
               chars[i + 2] == "t",
               chars[i + 3] == "p",
               ((chars[i + 4] == ":" && chars[i + 5] == "/" && chars[i + 6] == "/") || (chars[i + 4] == "s" && chars[i + 5] == ":" && chars[i + 6] == "/" && chars[i + 7] == "/")),
               (i == 0 || chars[i - 1].isWhitespace || bareURLPrecedingChars.contains(chars[i - 1])) { var end = i; while end < n, !chars[end].isWhitespace, chars[end] != "<" { end += 1 }; let rawUrl = String(chars[i..<end]); let (cleanUrl, trailing) = splitTrailingPunct(rawUrl); if cleanUrl.count > 8, let url = WorkspaceLinkResolver.makeExternalURL(cleanUrl) { flushPlain(); var linkAttr = AttributedString(cleanUrl); linkAttr.link = url; linkAttr.foregroundColor = palette.accent; linkAttr.underlineStyle = .single; result.append(linkAttr); plainBuf.append(trailing); i = end; continue } }
            if plainRunStart < 0 { plainRunStart = i }
            i += 1
        }
        flushPlain(upTo: n)
        if let cacheKey { inlineCache.setObject(InlineAttrBox(result), forKey: cacheKey) }
        return result
    }
    private static func findCharRun(_ chars: [Character], from: Int, char: Character, count: Int) -> Int? { var i = from; while i <= chars.count - count { var ok = true; for k in 0..<count { if chars[i + k] != char { ok = false; break } }; if ok { return i }; i += 1 }; return nil }
    private static func findSingleCharWithLineStop(_ chars: [Character], from: Int, target: Character) -> (found: Int?, stoppedAt: Int) {
        var i = from
        let n = chars.count
        while i < n {
            if chars[i] == "\\", i + 1 < n { i += 2; continue }
            if chars[i] == "\n" { return (nil, i + 1) }
            if chars[i] == target { return (i, i) }
            i += 1
        }
        return (nil, n)
    }
    private static func findMatchingParen(_ chars: [Character], openIdx: Int) -> Int? {
        var depth = 0
        var i = openIdx
        while i < chars.count {
            if chars[i] == "\\", i + 1 < chars.count { i += 2; continue }
            if chars[i] == "\n" { return nil }
            if chars[i] == "(" { depth += 1 }
            else if chars[i] == ")" { depth -= 1; if depth == 0 { return i } }
            i += 1
        }
        return nil
    }
    private static func findClosingDelim(_ chars: [Character], from: Int, delim: Character, count: Int, checkWord: Bool) -> Int? { var i = from; while i <= chars.count - count { if chars[i] == "\\", i + 1 < chars.count { i += 2; continue }; if chars[i] == "`" { var ticks = 0; while i + ticks < chars.count, chars[i + ticks] == "`" { ticks += 1 }; if let end = findCharRun(chars, from: i + ticks, char: "`", count: ticks) { i = end + ticks; continue } }; var ok = true; for k in 0..<count { if chars[i + k] != delim { ok = false; break } }; if ok { let prev: Character? = i > 0 ? chars[i - 1] : nil; if let prev, !prev.isWhitespace { let next: Character? = (i + count < chars.count) ? chars[i + count] : nil; if !checkWord || !isWordChar(next) { return i } } }; i += 1 }; return nil }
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
