import SwiftUI

private final class InlineAttrBox {
    let attr: AttributedString
    init(_ attr: AttributedString) { self.attr = attr }
}

private let inlineCache: NSCache<NSString, InlineAttrBox> = {
    let c = NSCache<NSString, InlineAttrBox>()
    c.countLimit = 4096
    return c
}()

private let rxSafeAnchor = MarkdownText.compileRegex("^<a\\s+[^>]*href\\s*=\\s*(?:\"([^\">]+)\"|'([^'>]+)')[^>]*>([\\s\\S]*?)</a>", options: [.caseInsensitive])
private let rxBrTag = MarkdownText.compileRegex("^<br\\s*/?>", options: [.caseInsensitive])
private let rxAutolink = MarkdownText.compileRegex("^<(https?://[^>\\s]+|mailto:[^>\\s]+|file://[^>\\s]+)>", options: [.caseInsensitive])
private let rxNumericOnly = MarkdownText.compileRegex("^\\d+(?:[.,]\\d+)?$")
private let safeInlineTags = Set(["sup", "sub", "u", "s", "del", "b", "strong", "i", "em", "code", "kbd", "mark"])
private let bareURLPrecedingChars: Set<Character> = Set("([:：，。、；！？（「『【《") // i18n:allow-cjk
private let inlineEscapableChars: Set<Character> = Set("\\`*_{}[]()#+-.!|>~$")
private let bareURLTrailingPunct: Set<Character> = Set(".,;:!?。，；：！？、）】」』》\"'") // i18n:allow-cjk

extension MarkdownText {
    static func hasCachedInline(_ src: String, palette: Palette, colorTag: UInt8 = 1, mathBaseSize: CGFloat = AppFont.body) -> Bool {
        let key = "\(L.lang)|\(palette.dark ? 1 : 0)|\(Int(mathBaseSize.rounded()))|\(colorTag)|\(src)" as NSString
        return inlineCache.object(forKey: key) != nil
    }

    private static func isWordChar(_ ch: Character?) -> Bool {
        guard let ch else { return false }
        return ch.isLetter || ch.isNumber || ch == "_"
    }

    private static func isASCIILetter(_ ch: Character) -> Bool {
        guard let v = ch.asciiValue else { return false }
        return (v >= 65 && v <= 90) || (v >= 97 && v <= 122)
    }

    private static func asciiLower(_ ch: Character) -> UInt8? {
        guard let v = ch.asciiValue else { return nil }
        if v >= 65 && v <= 90 { return v + 32 }
        return v
    }

    private static func findClosingHTMLTag(_ chars: [Character], from start: Int, tagBytes: [UInt8]) -> (closeStart: Int, closeEnd: Int)? {
        let n = chars.count
        let tagLen = tagBytes.count
        var j = start
        let limit = n - (tagLen + 3)
        while j <= limit {
            if chars[j] == "<", chars[j + 1] == "/", chars[j + 2 + tagLen] == ">" {
                var matched = true
                for k in 0..<tagLen {
                    if asciiLower(chars[j + 2 + k]) != tagBytes[k] {
                        matched = false
                        break
                    }
                }
                if matched {
                    return (j, j + tagLen + 3)
                }
            }
            j += 1
        }
        return nil
    }

    private static func matchSafeAnchor(_ src: String) -> (href: String, inner: String, length: Int)? {
        let ns = src as NSString
        guard let m = rxSafeAnchor.firstMatch(in: src, options: [.anchored], range: NSRange(location: 0, length: ns.length)),
              m.numberOfRanges >= 4 else {
            return nil
        }
        let href: String
        if m.range(at: 1).location != NSNotFound {
            href = ns.substring(with: m.range(at: 1)).trimmingCharacters(in: .whitespacesAndNewlines)
        } else if m.range(at: 2).location != NSNotFound {
            href = ns.substring(with: m.range(at: 2)).trimmingCharacters(in: .whitespacesAndNewlines)
        } else {
            return nil
        }
        let inner = ns.substring(with: m.range(at: 3))
        let full = ns.substring(with: m.range)
        return (href, inner, full.count)
    }

    private static func resolvedLinkURL(_ rawHref: String) -> URL? {
        switch WorkspaceLinkResolver.classifyHref(rawHref, allowMailto: true) {
        case .external:
            return WorkspaceLinkResolver.makeExternalURL(rawHref)
        case .file:
            return WorkspaceLinkResolver.makeInternalFileURL(rawHref)
        case .unsafe:
            return nil
        }
    }

    static func buildInlineAttributed(
        _ src: String,
        palette: Palette,
        baseColor: Color,
        mathBaseSize: CGFloat = AppFont.body,
        depth: Int = 0,
        colorTag: UInt8 = 0,
        useCache: Bool = true
    ) -> AttributedString {
        var result = AttributedString()
        if src.isEmpty { return result }
        if depth > 8 {
            var plain = AttributedString(src)
            plain.foregroundColor = baseColor
            return plain
        }
        let cacheKey: NSString?
        if useCache && depth == 0 {
            if colorTag != 0 {
                cacheKey = "\(L.lang)|\(palette.dark ? 1 : 0)|\(Int(mathBaseSize.rounded()))|\(colorTag)|\(src)" as NSString
            } else {
                cacheKey = "\(L.lang)|\(palette.dark ? 1 : 0)|\(Int(mathBaseSize.rounded()))|\(baseColor.description)|\(src)" as NSString
            }
        } else {
            cacheKey = nil
        }
        if let cacheKey, let cached = inlineCache.object(forKey: cacheKey) {
            return cached.attr
        }

        let chars = Array(src)
        let n = chars.count
        var i = 0
        var plainBuf = ""

        func flushPlain() {
            if !plainBuf.isEmpty {
                var a = AttributedString(plainBuf)
                a.foregroundColor = baseColor
                result.append(a)
                plainBuf = ""
            }
        }

        func appendStyled(_ sub: String, bold: Bool = false, italic: Bool = false, strike: Bool = false, underline: Bool = false) {
            var inner = buildInlineAttributed(sub, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
            for run in inner.runs {
                if bold {
                    inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.stronglyEmphasized)
                }
                if italic {
                    inner[run.range].inlinePresentationIntent = (inner[run.range].inlinePresentationIntent ?? []).union(.emphasized)
                }
                if strike {
                    inner[run.range].strikethroughStyle = .single
                    inner[run.range].foregroundColor = palette.text2
                }
                if underline {
                    inner[run.range].underlineStyle = .single
                }
            }
            result.append(inner)
        }

        while i < n {
            let ch = chars[i]

            if ch == "\\", i + 1 < n, inlineEscapableChars.contains(chars[i + 1]) {
                plainBuf.append(chars[i + 1])
                i += 2
                continue
            }

            if ch == "`" {
                var ticks = 0
                while i + ticks < n, chars[i + ticks] == "`" { ticks += 1 }
                if let end = findCharRun(chars, from: i + ticks, char: "`", count: ticks) {
                    flushPlain()
                    var content = String(chars[(i + ticks)..<end])
                    if ticks >= 2, content.hasPrefix(" "), content.hasSuffix(" "), !content.trimmingCharacters(in: .whitespaces).isEmpty {
                        content = String(content.dropFirst().dropLast())
                    }
                    var codeAttr = AttributedString(content)
                    codeAttr.font = AppFont.font(.secondary, design: .monospaced)
                    codeAttr.inlinePresentationIntent = .code
                    codeAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06)
                    codeAttr.foregroundColor = baseColor
                    result.append(codeAttr)
                    i = end + ticks
                    continue
                }
            }

            if ch == "<", i + 1 < n, isASCIILetter(chars[i + 1]) {
                let searchLimit = min(n, i + 512)
                var gtIdx: Int? = nil
                var j = i + 2
                while j < searchLimit {
                    if chars[j] == ">" {
                        gtIdx = j
                        break
                    }
                    j += 1
                }
                if let gtIdx {
                    let openSlice = String(chars[i...gtIdx])
                    if firstRange(rxBrTag, in: openSlice, anchored: true) != nil {
                        plainBuf.append("\n")
                        i = gtIdx + 1
                        continue
                    }
                    if firstRange(rxAutolink, in: openSlice, anchored: true) != nil {
                        let urlStr = String(openSlice.dropFirst().dropLast())
                        if let url = resolvedLinkURL(urlStr) {
                            flushPlain()
                            var linkAttr = AttributedString(urlStr)
                            linkAttr.link = url
                            linkAttr.foregroundColor = palette.accent
                            linkAttr.underlineStyle = .single
                            result.append(linkAttr)
                            i = gtIdx + 1
                            continue
                        }
                    }
                    var tagEnd = i + 1
                    while tagEnd < gtIdx, isASCIILetter(chars[tagEnd]) {
                        tagEnd += 1
                    }
                    let tagName = String(chars[(i + 1)..<tagEnd]).lowercased()
                    if tagName == "a", tagEnd < gtIdx, chars[tagEnd].isWhitespace,
                       let (_, closeEnd) = findClosingHTMLTag(chars, from: gtIdx + 1, tagBytes: [97]) {
                        let candidate = String(chars[i..<closeEnd])
                        if let anchor = matchSafeAnchor(candidate) {
                            flushPlain()
                            if let url = resolvedLinkURL(anchor.href) {
                                var linkAttr = buildInlineAttributed(anchor.inner, palette: palette, baseColor: palette.accent, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: 3, useCache: useCache)
                                for run in linkAttr.runs {
                                    linkAttr[run.range].link = url
                                    linkAttr[run.range].foregroundColor = palette.accent
                                    linkAttr[run.range].underlineStyle = .single
                                }
                                result.append(linkAttr)
                            } else {
                                result.append(buildInlineAttributed(anchor.inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache))
                            }
                            i += anchor.length
                            continue
                        }
                    } else if tagEnd == gtIdx, safeInlineTags.contains(tagName),
                              let (closeStart, closeEnd) = findClosingHTMLTag(chars, from: gtIdx + 1, tagBytes: Array(tagName.utf8)) {
                        let inner = String(chars[(gtIdx + 1)..<closeStart])
                        flushPlain()
                        switch tagName {
                        case "code", "kbd":
                            var tagAttr = AttributedString(inner)
                            tagAttr.font = AppFont.font(.secondary, design: .monospaced)
                            tagAttr.inlinePresentationIntent = .code
                            tagAttr.backgroundColor = palette.text.opacity(palette.dark ? 0.08 : 0.06)
                            tagAttr.foregroundColor = baseColor
                            result.append(tagAttr)
                        case "sup", "sub":
                            var scriptAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
                            let scale = max(1.0, mathBaseSize / AppFont.body)
                            for run in scriptAttr.runs {
                                scriptAttr[run.range].font = AppFont.font(.caption)
                                scriptAttr[run.range].baselineOffset = (tagName == "sup" ? 5 : -3) * scale
                            }
                            result.append(scriptAttr)
                        case "mark":
                            var markAttr = buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache)
                            for run in markAttr.runs {
                                markAttr[run.range].backgroundColor = palette.s2
                            }
                            result.append(markAttr)
                        case "b", "strong":
                            appendStyled(inner, bold: true)
                        case "i", "em":
                            appendStyled(inner, italic: true)
                        case "s", "del":
                            appendStyled(inner, strike: true)
                        case "u":
                            appendStyled(inner, underline: true)
                        default:
                            result.append(buildInlineAttributed(inner, palette: palette, baseColor: baseColor, mathBaseSize: mathBaseSize, depth: depth + 1, colorTag: colorTag, useCache: useCache))
                        }
                        i = closeEnd
                        continue
                    }
                }
            }

            if ch == "!", i + 1 < n, chars[i + 1] == "[" {
                if let closeB = findSingleChar(chars, from: i + 2, target: "]"),
                   closeB + 1 < n, chars[closeB + 1] == "(",
                   let closeP = findMatchingParen(chars, openIdx: closeB + 1) {
                    let alt = String(chars[(i + 2)..<closeB]).trimmingCharacters(in: .whitespaces)
                    let rawTarget = String(chars[(closeB + 2)..<closeP]).trimmingCharacters(in: .whitespaces)
                    let urlStr = rawTarget.components(separatedBy: .whitespaces).first ?? ""
                    flushPlain()
                    let label = alt.isEmpty ? L.t("mdImageFallback") : L.t("mdImageFallbackAlt", ["alt": alt])
                    var imgAttr = AttributedString(label)
                    if let url = URL(string: urlStr), urlStr.lowercased().hasPrefix("http://") || urlStr.lowercased().hasPrefix("https://") {
                        imgAttr.link = url
                        imgAttr.foregroundColor = palette.accent
                        imgAttr.underlineStyle = .single
                    } else {
                        imgAttr.foregroundColor = palette.text2
                        imgAttr.backgroundColor = palette.s1
                    }
                    result.append(imgAttr)
                    i = closeP + 1
                    continue
                }
            }

            if ch == "[", i + 1 < n, chars[i + 1] == "^" {
                let searchLimit = min(n, i + 128)
                var closeIdx: Int? = nil
                var j = i + 2
                while j < searchLimit {
                    if chars[j] == "\n" { break }
                    if chars[j] == "]" {
                        if j > i + 2 && !(j + 1 < n && chars[j + 1] == ":") {
                            closeIdx = j
                        }
                        break
                    }
                    j += 1
                }
                if let closeIdx {
                    let id = String(chars[(i + 2)..<closeIdx])
                    flushPlain()
                    var fnAttr = AttributedString("[\(id)]")
                    let fnScale = max(1.0, mathBaseSize / AppFont.body)
                    fnAttr.font = AppFont.font(.caption, weight: .semibold)
                    fnAttr.foregroundColor = palette.text2
                    fnAttr.baselineOffset = 4 * fnScale
                    result.append(fnAttr)
                    i = closeIdx + 1
                    continue
                }
            }

            if ch == "[" {
                if let closeB = findSingleChar(chars, from: i + 1, target: "]"),
                   closeB + 1 < n, chars[closeB + 1] == "(",
                   let closeP = findMatchingParen(chars, openIdx: closeB + 1) {
                    let label = String(chars[(i + 1)..<closeB])
                    let rawTarget = String(chars[(closeB + 2)..<closeP])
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
                        i = closeP + 1
                        continue
                    }
                }
            }

            if ch == "$", (i == 0 || chars[i - 1] != "$"), i + 1 < n, chars[i + 1] != "$", !chars[i + 1].isWhitespace {
                var end: Int? = nil
                var j = i + 1
                while j < n {
                    if chars[j] == "\\", j + 1 < n { j += 2; continue }
                    if chars[j] == "\n" { break }
                    if chars[j] == "$" {
                        if j > i + 1, !chars[j - 1].isWhitespace, !(j + 1 < n && chars[j + 1].isNumber) {
                            end = j
                        }
                        break
                    }
                    j += 1
                }
                if let end {
                    let expr = String(chars[(i + 1)..<end])
                    if !hasMatch(rxNumericOnly, in: expr) {
                        flushPlain()
                        var padL = AttributedString(" ")
                        padL.backgroundColor = palette.s1
                        result.append(padL)
                        var mathAttr = renderMathAttributed(expr, baseColor: baseColor, baseSize: mathBaseSize)
                        for run in mathAttr.runs {
                            mathAttr[run.range].backgroundColor = palette.s1
                        }
                        result.append(mathAttr)
                        var padR = AttributedString(" ")
                        padR.backgroundColor = palette.s1
                        result.append(padR)
                        i = end + 1
                        continue
                    }
                }
            }

            if i + 2 < n, ((chars[i] == "*" && chars[i + 1] == "*" && chars[i + 2] == "*") ||
                           (chars[i] == "_" && chars[i + 1] == "_" && chars[i + 2] == "_")),
               i + 3 < n, !chars[i + 3].isWhitespace {
                let delim = chars[i]
                let isUnder = delim == "_"
                if !isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil) {
                    if let end = findClosingDelim(chars, from: i + 3, delim: delim, count: 3, checkWord: isUnder) {
                        flushPlain()
                        appendStyled(String(chars[(i + 3)..<end]), bold: true, italic: true)
                        i = end + 3
                        continue
                    }
                }
            }

            if i + 1 < n, ((chars[i] == "*" && chars[i + 1] == "*") || (chars[i] == "_" && chars[i + 1] == "_")),
               i + 2 < n, !chars[i + 2].isWhitespace {
                let delim = chars[i]
                let isUnder = delim == "_"
                if !isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil) {
                    if let end = findClosingDelim(chars, from: i + 2, delim: delim, count: 2, checkWord: isUnder) {
                        flushPlain()
                        appendStyled(String(chars[(i + 2)..<end]), bold: true)
                        i = end + 2
                        continue
                    }
                }
            }

            if i + 1 < n, chars[i] == "~", chars[i + 1] == "~", i + 2 < n, !chars[i + 2].isWhitespace {
                if let end = findClosingDelim(chars, from: i + 2, delim: "~", count: 2, checkWord: false) {
                    flushPlain()
                    appendStyled(String(chars[(i + 2)..<end]), strike: true)
                    i = end + 2
                    continue
                }
            }

            if (ch == "*" || ch == "_"), i + 1 < n, !chars[i + 1].isWhitespace, chars[i + 1] != ch {
                let isUnder = ch == "_"
                if !isUnder || !isWordChar(i > 0 ? chars[i - 1] : nil) {
                    if let end = findClosingDelim(chars, from: i + 1, delim: ch, count: 1, checkWord: isUnder) {
                        flushPlain()
                        appendStyled(String(chars[(i + 1)..<end]), italic: true)
                        i = end + 1
                        continue
                    }
                }
            }

            if ch == "h",
               i + 7 < n,
               chars[i + 1] == "t",
               chars[i + 2] == "t",
               chars[i + 3] == "p",
               ((chars[i + 4] == ":" && chars[i + 5] == "/" && chars[i + 6] == "/")
                   || (chars[i + 4] == "s" && chars[i + 5] == ":" && chars[i + 6] == "/" && chars[i + 7] == "/")),
               (i == 0 || chars[i - 1].isWhitespace || bareURLPrecedingChars.contains(chars[i - 1])) {
                var end = i
                while end < n, !chars[end].isWhitespace, chars[end] != "<" {
                    end += 1
                }
                let rawUrl = String(chars[i..<end])
                let (cleanUrl, trailing) = splitTrailingPunct(rawUrl)
                if cleanUrl.count > 8, let url = WorkspaceLinkResolver.makeExternalURL(cleanUrl) {
                    flushPlain()
                    var linkAttr = AttributedString(cleanUrl)
                    linkAttr.link = url
                    linkAttr.foregroundColor = palette.accent
                    linkAttr.underlineStyle = .single
                    result.append(linkAttr)
                    plainBuf.append(trailing)
                    i = end
                    continue
                }
            }

            plainBuf.append(ch)
            i += 1
        }

        flushPlain()
        if let cacheKey {
            inlineCache.setObject(InlineAttrBox(result), forKey: cacheKey)
        }
        return result
    }

    private static func findCharRun(_ chars: [Character], from: Int, char: Character, count: Int) -> Int? {
        var i = from
        while i <= chars.count - count {
            var ok = true
            for k in 0..<count {
                if chars[i + k] != char { ok = false; break }
            }
            if ok { return i }
            i += 1
        }
        return nil
    }

    private static func findSingleChar(_ chars: [Character], from: Int, target: Character) -> Int? {
        var i = from
        while i < chars.count {
            if chars[i] == "\\", i + 1 < chars.count { i += 2; continue }
            if chars[i] == "\n" { return nil }
            if chars[i] == target { return i }
            i += 1
        }
        return nil
    }

    private static func findMatchingParen(_ chars: [Character], openIdx: Int) -> Int? {
        var depth = 0
        var i = openIdx
        while i < chars.count {
            if chars[i] == "\\", i + 1 < chars.count { i += 2; continue }
            if chars[i] == "\n" { return nil }
            if chars[i] == "(" { depth += 1 }
            else if chars[i] == ")" {
                depth -= 1
                if depth == 0 { return i }
            }
            i += 1
        }
        return nil
    }

    private static func findClosingDelim(_ chars: [Character], from: Int, delim: Character, count: Int, checkWord: Bool) -> Int? {
        var i = from
        while i <= chars.count - count {
            if chars[i] == "\\", i + 1 < chars.count { i += 2; continue }
            if chars[i] == "`" {
                var ticks = 0
                while i + ticks < chars.count, chars[i + ticks] == "`" { ticks += 1 }
                if let end = findCharRun(chars, from: i + ticks, char: "`", count: ticks) {
                    i = end + ticks
                    continue
                }
            }
            var ok = true
            for k in 0..<count {
                if chars[i + k] != delim { ok = false; break }
            }
            if ok {
                let prev: Character? = i > 0 ? chars[i - 1] : nil
                if let prev, !prev.isWhitespace {
                    let next: Character? = (i + count < chars.count) ? chars[i + count] : nil
                    if !checkWord || !isWordChar(next) {
                        return i
                    }
                }
            }
            i += 1
        }
        return nil
    }

    private static func splitTrailingPunct(_ url: String) -> (String, String) {
        var u = url
        var trailing = ""
        while let last = u.last {
            if bareURLTrailingPunct.contains(last) {
                trailing = String(last) + trailing
                u.removeLast()
            } else if last == ")" {
                let opens = u.filter { $0 == "(" }.count
                let closes = u.filter { $0 == ")" }.count
                if closes > opens {
                    trailing = ")" + trailing
                    u.removeLast()
                } else {
                    break
                }
            } else {
                break
            }
        }
        return (u, trailing)
    }
}
