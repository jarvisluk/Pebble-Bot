import Foundation
import SwiftUI

enum SyntaxHighlighter {
    static let maxHighlightBytes = 200 * 1024

    enum LangFamily: String {
        case python, go, js, swift, kotlin, rust, java, c, shell
        case json, yaml, toml, sql, css, html, dockerfile, makefile, diff, plain
    }

    static func inferLanguage(explicit: String?, path: String = "", name: String = "", kind: String = "") -> String {
        if let explicit = explicit?.trimmingCharacters(in: .whitespacesAndNewlines), !explicit.isEmpty {
            return explicit.lowercased()
        }
        let target = name.isEmpty ? (path as NSString).lastPathComponent : name
        let lower = target.lowercased()
        if lower == "dockerfile" || lower.hasPrefix("dockerfile.") { return "dockerfile" }
        if lower == "makefile" || lower == "gnumakefile" || lower.hasSuffix(".mk") { return "makefile" }
        let ext = (lower as NSString).pathExtension
        switch ext {
        case "py", "pyi", "pyw": return "python"
        case "go": return "go"
        case "ts", "mts", "cts": return "typescript"
        case "tsx": return "tsx"
        case "js", "mjs", "cjs": return "javascript"
        case "jsx": return "jsx"
        case "swift": return "swift"
        case "kt", "kts": return "kotlin"
        case "rs": return "rust"
        case "java": return "java"
        case "c", "h": return "c"
        case "cc", "cpp", "cxx", "hpp", "hh", "hxx": return "cpp"
        case "sh", "bash", "zsh", "fish", "ksh": return "bash"
        case "json", "jsonc", "jsonl": return "json"
        case "yaml", "yml": return "yaml"
        case "toml": return "toml"
        case "sql": return "sql"
        case "css", "scss", "sass", "less": return "css"
        case "html", "htm", "xhtml": return "html"
        case "xml", "plist", "storyboard", "xib": return "xml"
        case "svg": return "svg"
        case "diff", "patch": return "diff"
        case "md", "markdown", "mdx": return "markdown"
        case "csv": return "csv"
        case "tsv": return "tsv"
        default:
            if kind == "diff" { return "diff" }
            if kind == "html" { return "html" }
            if kind == "svg" { return "svg" }
            return ""
        }
    }

    static func inferPreviewKind(kind: String, path: String = "", name: String = "", mimeType: String = "") -> String {
        let k = kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !k.isEmpty && k != "text" { return k }
        let target = name.isEmpty ? (path as NSString).lastPathComponent : name
        let lower = target.lowercased()
        let mime = mimeType.lowercased()
        if lower == "dockerfile" || lower.hasPrefix("dockerfile.") || lower == "makefile" || lower == "gnumakefile" {
            return "code"
        }
        let ext = (lower as NSString).pathExtension
        switch ext {
        case "png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "heic", "heif", "avif":
            return "image"
        case "svg":
            return "svg"
        case "md", "markdown", "mdx":
            return "markdown"
        case "html", "htm", "xhtml":
            return "html"
        case "csv", "tsv":
            return "csv"
        case "diff", "patch":
            return "diff"
        case "pdf":
            return "pdf"
        case "mp3", "m4a", "wav", "aac", "ogg", "oga", "flac", "opus":
            return "audio"
        case "mp4", "m4v", "mov", "webm", "mkv", "avi":
            return "video"
        case "py", "pyi", "pyw", "go", "ts", "mts", "cts", "tsx", "js", "mjs", "cjs", "jsx",
             "swift", "kt", "kts", "rs", "java", "c", "h", "cc", "cpp", "cxx", "hpp", "hh", "hxx",
             "sh", "bash", "zsh", "fish", "json", "jsonc", "yaml", "yml", "toml", "sql",
             "css", "scss", "sass", "less", "xml", "plist", "mk", "rb", "php", "lua", "r":
            return "code"
        default:
            if mime.hasPrefix("image/svg") { return "svg" }
            if mime.hasPrefix("image/") { return "image" }
            if mime == "text/html" { return "html" }
            if mime == "text/csv" || mime == "text/tab-separated-values" { return "csv" }
            if mime == "application/pdf" { return "pdf" }
            if mime.hasPrefix("audio/") { return "audio" }
            if mime.hasPrefix("video/") { return "video" }
            return k.isEmpty ? "text" : k
        }
    }

    static func family(for lang: String) -> LangFamily {
        let token = lang
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .split(whereSeparator: { $0.isWhitespace })
            .first
            .map(String.init) ?? ""
        switch token {
        case "py", "python", "python3", "pyi": return .python
        case "go", "golang": return .go
        case "js", "javascript", "jsx", "mjs", "cjs", "ts", "typescript", "tsx", "mts", "cts", "node": return .js
        case "swift": return .swift
        case "kt", "kotlin", "kts": return .kotlin
        case "rs", "rust": return .rust
        case "java": return .java
        case "c", "h", "cc", "cpp", "cxx", "c++", "hpp", "hh", "hxx", "objc", "obj-c": return .c
        case "sh", "bash", "zsh", "shell", "console", "fish", "ksh", "powershell", "pwsh": return .shell
        case "json", "jsonc", "jsonl": return .json
        case "yaml", "yml": return .yaml
        case "toml", "ini", "cfg", "conf": return .toml
        case "sql", "sqlite", "postgres", "postgresql", "mysql": return .sql
        case "css", "scss", "sass", "less": return .css
        case "html", "htm", "xhtml", "xml", "svg", "plist", "vue", "svelte": return .html
        case "dockerfile", "docker": return .dockerfile
        case "makefile", "make", "mk": return .makefile
        case "diff", "patch": return .diff
        default: return .plain
        }
    }

    static func highlight(_ source: String, language: String, palette p: Palette) -> AttributedString {
        guard !source.isEmpty else { return AttributedString("") }
        if source.utf8.count > maxHighlightBytes {
            return AttributedString(source)
        }
        let fam = family(for: language)
        if fam == .plain {
            return AttributedString(source)
        }
        var attr = AttributedString(source)
        attr.foregroundColor = p.text
        switch fam {
        case .diff:
            applyDiff(&attr, source: source, palette: p)
        case .html:
            applyHTML(&attr, source: source, palette: p)
        case .json:
            applyJSON(&attr, source: source, palette: p)
        case .yaml, .toml:
            applyConfig(&attr, source: source, family: fam, palette: p)
        case .dockerfile, .makefile:
            applyBuildFile(&attr, source: source, family: fam, palette: p)
        case .css:
            applyCSS(&attr, source: source, palette: p)
        default:
            applyCode(&attr, source: source, family: fam, palette: p)
        }
        return attr
    }

    static func highlightLine(_ line: String, language: String, palette p: Palette) -> AttributedString {
        highlight(line, language: language, palette: p)
    }

    private static func setColor(_ attr: inout AttributedString, in source: String, from: String.Index, to: String.Index, color: Color) {
        guard from < to,
              let aStart = AttributedString.Index(from, within: attr),
              let aEnd = AttributedString.Index(to, within: attr) else { return }
        attr[aStart..<aEnd].foregroundColor = color
    }

    private static func setBackground(_ attr: inout AttributedString, in source: String, from: String.Index, to: String.Index, color: Color) {
        guard from < to,
              let aStart = AttributedString.Index(from, within: attr),
              let aEnd = AttributedString.Index(to, within: attr) else { return }
        attr[aStart..<aEnd].backgroundColor = color
    }

    private static func applyDiff(_ attr: inout AttributedString, source: String, palette p: Palette) {
        var idx = source.startIndex
        let end = source.endIndex
        while idx < end {
            let lineEnd = source[idx...].firstIndex(of: "\n") ?? end
            if idx < lineEnd {
                let first = source[idx]
                let line = source[idx..<lineEnd]
                if line.hasPrefix("@@") {
                    setColor(&attr, in: source, from: idx, to: lineEnd, color: p.synFunc)
                    setBackground(&attr, in: source, from: idx, to: lineEnd, color: p.diffHunkBg)
                } else if line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") || line.hasPrefix("index ") {
                    setColor(&attr, in: source, from: idx, to: lineEnd, color: p.synComment)
                } else if first == "+" {
                    setColor(&attr, in: source, from: idx, to: lineEnd, color: p.synString)
                    setBackground(&attr, in: source, from: idx, to: lineEnd, color: p.diffAddBg)
                } else if first == "-" {
                    setColor(&attr, in: source, from: idx, to: lineEnd, color: p.pinkInk)
                    setBackground(&attr, in: source, from: idx, to: lineEnd, color: p.diffDelBg)
                }
            }
            if lineEnd == end { break }
            idx = source.index(after: lineEnd)
        }
    }

    private static func applyHTML(_ attr: inout AttributedString, source: String, palette p: Palette) {
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            if source[i...].hasPrefix("<!--") {
                let close = source[source.index(i, offsetBy: 4)...].range(of: "-->")?.upperBound ?? end
                setColor(&attr, in: source, from: i, to: close, color: p.synComment)
                i = close
                continue
            }
            if source[i] == "<" {
                let tagStart = i
                var j = source.index(after: i)
                if j < end && (source[j] == "/" || source[j] == "!" || source[j] == "?") {
                    j = source.index(after: j)
                }
                let nameStart = j
                while j < end && (source[j].isLetter || source[j].isNumber || source[j] == "-" || source[j] == "_" || source[j] == ":") {
                    j = source.index(after: j)
                }
                if nameStart < j {
                    setColor(&attr, in: source, from: tagStart, to: j, color: p.synKeyword)
                }
                while j < end && source[j] != ">" {
                    if source[j] == "\"" || source[j] == "'" {
                        let q = source[j]
                        let strStart = j
                        j = source.index(after: j)
                        while j < end && source[j] != q {
                            j = source.index(after: j)
                        }
                        if j < end { j = source.index(after: j) }
                        setColor(&attr, in: source, from: strStart, to: j, color: p.synString)
                    } else if source[j].isLetter || source[j] == "_" || source[j] == "@" || source[j] == ":" {
                        let attrStart = j
                        while j < end && (source[j].isLetter || source[j].isNumber || source[j] == "-" || source[j] == "_" || source[j] == ":" || source[j] == "." || source[j] == "@") {
                            j = source.index(after: j)
                        }
                        setColor(&attr, in: source, from: attrStart, to: j, color: p.synAttr)
                    } else {
                        j = source.index(after: j)
                    }
                }
                if j < end {
                    let closeStart = j
                    j = source.index(after: j)
                    setColor(&attr, in: source, from: closeStart, to: j, color: p.synKeyword)
                }
                i = j
                continue
            }
            i = source.index(after: i)
        }
    }

    private static func applyJSON(_ attr: inout AttributedString, source: String, palette p: Palette) {
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            let c = source[i]
            if c == "\"" {
                let s = i
                i = scanString(source, from: i, quote: "\"", allowEscape: true)
                var k = i
                while k < end && (source[k] == " " || source[k] == "\t") { k = source.index(after: k) }
                let isKey = k < end && source[k] == ":"
                setColor(&attr, in: source, from: s, to: i, color: isKey ? p.synFunc : p.synString)
            } else if c == "/" && source[i...].hasPrefix("//") {
                let lineEnd = source[i...].firstIndex(of: "\n") ?? end
                setColor(&attr, in: source, from: i, to: lineEnd, color: p.synComment)
                i = lineEnd
            } else if c.isNumber || (c == "-" && source.index(after: i) < end && source[source.index(after: i)].isNumber) {
                let s = i
                i = scanNumber(source, from: i)
                setColor(&attr, in: source, from: s, to: i, color: p.synNumber)
            } else if c.isLetter {
                let s = i
                while i < end && source[i].isLetter { i = source.index(after: i) }
                let word = source[s..<i]
                if word == "true" || word == "false" || word == "null" {
                    setColor(&attr, in: source, from: s, to: i, color: p.synKeyword)
                }
            } else {
                i = source.index(after: i)
            }
        }
    }

    private static func applyConfig(_ attr: inout AttributedString, source: String, family: LangFamily, palette p: Palette) {
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            let lineEnd = source[i...].firstIndex(of: "\n") ?? end
            var cursor = i
            while cursor < lineEnd && (source[cursor] == " " || source[cursor] == "\t") {
                cursor = source.index(after: cursor)
            }
            if cursor < lineEnd {
                if source[cursor] == "#" {
                    setColor(&attr, in: source, from: cursor, to: lineEnd, color: p.synComment)
                } else if family == .toml && source[cursor] == "[" {
                    let close = source[cursor..<lineEnd].firstIndex(of: "]").map { source.index(after: $0) } ?? lineEnd
                    setColor(&attr, in: source, from: cursor, to: close, color: p.synType)
                } else {
                    if family == .yaml && source[cursor] == "-" {
                        let next = source.index(after: cursor)
                        if next < lineEnd && source[next] == " " {
                            cursor = source.index(after: next)
                        }
                    }
                    let keyStart = cursor
                    let sepChar: Character = (family == .toml) ? "=" : ":"
                    var foundSep: String.Index?
                    var scan = cursor
                    while scan < lineEnd {
                        let ch = source[scan]
                        if ch == "\"" || ch == "'" { break }
                        if ch == sepChar {
                            foundSep = scan
                            break
                        }
                        if ch == "#" { break }
                        scan = source.index(after: scan)
                    }
                    if let sep = foundSep {
                        setColor(&attr, in: source, from: keyStart, to: sep, color: p.synFunc)
                        let valStart = source.index(after: sep)
                        applyConfigValue(&attr, source: source, from: valStart, to: lineEnd, palette: p)
                    } else {
                        applyConfigValue(&attr, source: source, from: cursor, to: lineEnd, palette: p)
                    }
                }
            }
            if lineEnd == end { break }
            i = source.index(after: lineEnd)
        }
    }

    private static func applyConfigValue(_ attr: inout AttributedString, source: String, from: String.Index, to: String.Index, palette p: Palette) {
        var i = from
        while i < to {
            let c = source[i]
            if c == "#" {
                setColor(&attr, in: source, from: i, to: to, color: p.synComment)
                return
            } else if c == "\"" || c == "'" {
                let s = i
                i = scanString(source, from: i, quote: c, allowEscape: c == "\"")
                if i > to { i = to }
                setColor(&attr, in: source, from: s, to: i, color: p.synString)
            } else if c.isNumber {
                let s = i
                i = scanNumber(source, from: i)
                if i > to { i = to }
                setColor(&attr, in: source, from: s, to: i, color: p.synNumber)
            } else if c.isLetter {
                let s = i
                while i < to && (source[i].isLetter || source[i].isNumber || source[i] == "_") {
                    i = source.index(after: i)
                }
                let word = source[s..<i].lowercased()
                if word == "true" || word == "false" || word == "null" || word == "none" || word == "yes" || word == "no" {
                    setColor(&attr, in: source, from: s, to: i, color: p.synKeyword)
                }
            } else {
                i = source.index(after: i)
            }
        }
    }

    private static func applyBuildFile(_ attr: inout AttributedString, source: String, family: LangFamily, palette p: Palette) {
        let dockerKeywords: Set<String> = [
            "FROM", "AS", "RUN", "CMD", "LABEL", "EXPOSE", "ENV", "ADD", "COPY",
            "ENTRYPOINT", "VOLUME", "USER", "WORKDIR", "ARG", "ONBUILD", "STOPSIGNAL", "HEALTHCHECK", "SHELL"
        ]
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            let lineEnd = source[i...].firstIndex(of: "\n") ?? end
            var cursor = i
            while cursor < lineEnd && (source[cursor] == " " || source[cursor] == "\t") {
                cursor = source.index(after: cursor)
            }
            if cursor < lineEnd {
                if source[cursor] == "#" {
                    setColor(&attr, in: source, from: cursor, to: lineEnd, color: p.synComment)
                } else if family == .dockerfile {
                    let s = cursor
                    var k = cursor
                    while k < lineEnd && source[k].isLetter { k = source.index(after: k) }
                    if dockerKeywords.contains(source[s..<k].uppercased()) {
                        setColor(&attr, in: source, from: s, to: k, color: p.synKeyword)
                    }
                    applyConfigValue(&attr, source: source, from: k, to: lineEnd, palette: p)
                } else {
                    if let colon = source[cursor..<lineEnd].firstIndex(of: ":") {
                        setColor(&attr, in: source, from: cursor, to: colon, color: p.synFunc)
                    }
                }
            }
            if lineEnd == end { break }
            i = source.index(after: lineEnd)
        }
    }

    private static func applyCSS(_ attr: inout AttributedString, source: String, palette p: Palette) {
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            let c = source[i]
            if c == "/" && source[i...].hasPrefix("/*") {
                let close = source[source.index(i, offsetBy: 2)...].range(of: "*/")?.upperBound ?? end
                setColor(&attr, in: source, from: i, to: close, color: p.synComment)
                i = close
            } else if c == "\"" || c == "'" {
                let s = i
                i = scanString(source, from: i, quote: c, allowEscape: true)
                setColor(&attr, in: source, from: s, to: i, color: p.synString)
            } else if c == "#" {
                let s = i
                i = source.index(after: i)
                while i < end && source[i].isHexDigit { i = source.index(after: i) }
                if source.distance(from: s, to: i) >= 4 {
                    setColor(&attr, in: source, from: s, to: i, color: p.synNumber)
                }
            } else if c == "@" {
                let s = i
                i = source.index(after: i)
                while i < end && (source[i].isLetter || source[i] == "-") { i = source.index(after: i) }
                setColor(&attr, in: source, from: s, to: i, color: p.synKeyword)
            } else if c.isNumber {
                let s = i
                i = scanNumber(source, from: i)
                while i < end && (source[i].isLetter || source[i] == "%") { i = source.index(after: i) }
                setColor(&attr, in: source, from: s, to: i, color: p.synNumber)
            } else if c.isLetter || c == "-" {
                let s = i
                while i < end && (source[i].isLetter || source[i].isNumber || source[i] == "-" || source[i] == "_") {
                    i = source.index(after: i)
                }
                var k = i
                while k < end && source[k] == " " { k = source.index(after: k) }
                if k < end && source[k] == ":" {
                    setColor(&attr, in: source, from: s, to: i, color: p.synFunc)
                }
            } else {
                i = source.index(after: i)
            }
        }
    }

    private static func applyCode(_ attr: inout AttributedString, source: String, family: LangFamily, palette p: Palette) {
        let keywords = keywordSet(for: family)
        let usesHashComment = (family == .python || family == .shell)
        let usesSlashComment = (family != .python && family != .sql)
        let usesDashComment = (family == .sql)
        let usesBacktickString = (family == .js || family == .go || family == .sql)
        var i = source.startIndex
        let end = source.endIndex
        while i < end {
            let c = source[i]
            if usesSlashComment && c == "/" {
                if source[i...].hasPrefix("//") {
                    let lineEnd = source[i...].firstIndex(of: "\n") ?? end
                    setColor(&attr, in: source, from: i, to: lineEnd, color: p.synComment)
                    i = lineEnd
                    continue
                }
                if source[i...].hasPrefix("/*") {
                    let close = source[source.index(i, offsetBy: 2)...].range(of: "*/")?.upperBound ?? end
                    setColor(&attr, in: source, from: i, to: close, color: p.synComment)
                    i = close
                    continue
                }
            }
            if usesHashComment && c == "#" {
                let lineEnd = source[i...].firstIndex(of: "\n") ?? end
                setColor(&attr, in: source, from: i, to: lineEnd, color: p.synComment)
                i = lineEnd
                continue
            }
            if usesDashComment && c == "-" && source[i...].hasPrefix("--") {
                let lineEnd = source[i...].firstIndex(of: "\n") ?? end
                setColor(&attr, in: source, from: i, to: lineEnd, color: p.synComment)
                i = lineEnd
                continue
            }
            if family == .python && (source[i...].hasPrefix("\"\"\"") || source[i...].hasPrefix("'''")) {
                let delim = String(source[i..<source.index(i, offsetBy: 3)])
                let s = i
                let bodyStart = source.index(i, offsetBy: 3)
                let close = source[bodyStart...].range(of: delim)?.upperBound ?? end
                setColor(&attr, in: source, from: s, to: close, color: p.synString)
                i = close
                continue
            }
            if c == "\"" || c == "'" || (usesBacktickString && c == "`") {
                let s = i
                i = scanString(source, from: i, quote: c, allowEscape: c != "`")
                setColor(&attr, in: source, from: s, to: i, color: p.synString)
                continue
            }
            if c == "@" && (family == .swift || family == .python || family == .kotlin || family == .java || family == .js) {
                let s = i
                i = source.index(after: i)
                while i < end && (source[i].isLetter || source[i].isNumber || source[i] == "_") {
                    i = source.index(after: i)
                }
                if source.distance(from: s, to: i) > 1 {
                    setColor(&attr, in: source, from: s, to: i, color: p.synAttr)
                    continue
                }
                continue
            }
            if c == "$" && family == .shell {
                let s = i
                i = source.index(after: i)
                if i < end && source[i] == "{" {
                    let close = source[i...].firstIndex(of: "}").map { source.index(after: $0) } ?? end
                    setColor(&attr, in: source, from: s, to: close, color: p.synAttr)
                    i = close
                } else {
                    while i < end && (source[i].isLetter || source[i].isNumber || source[i] == "_") {
                        i = source.index(after: i)
                    }
                    if source.distance(from: s, to: i) > 1 {
                        setColor(&attr, in: source, from: s, to: i, color: p.synAttr)
                    }
                }
                continue
            }
            if c.isNumber {
                let prevIsIdent = i > source.startIndex && {
                    let prev = source[source.index(before: i)]
                    return prev.isLetter || prev == "_"
                }()
                let s = i
                i = scanNumber(source, from: i)
                if !prevIsIdent {
                    setColor(&attr, in: source, from: s, to: i, color: p.synNumber)
                }
                continue
            }
            if c.isLetter || c == "_" {
                let s = i
                while i < end && (source[i].isLetter || source[i].isNumber || source[i] == "_") {
                    i = source.index(after: i)
                }
                let word = String(source[s..<i])
                let lookup = (family == .sql) ? word.uppercased() : word
                if keywords.contains(lookup) {
                    setColor(&attr, in: source, from: s, to: i, color: p.synKeyword)
                } else if i < end && source[i] == "(" {
                    setColor(&attr, in: source, from: s, to: i, color: p.synFunc)
                } else if let first = word.first, first.isUppercase, family != .sql, family != .shell {
                    setColor(&attr, in: source, from: s, to: i, color: p.synType)
                }
                continue
            }
            i = source.index(after: i)
        }
    }

    private static func scanString(_ source: String, from start: String.Index, quote: Character, allowEscape: Bool) -> String.Index {
        let end = source.endIndex
        var i = source.index(after: start)
        while i < end {
            let ch = source[i]
            if allowEscape && ch == "\\" {
                let next = source.index(after: i)
                i = next < end ? source.index(after: next) : end
                continue
            }
            if ch == quote {
                return source.index(after: i)
            }
            if ch == "\n" && quote != "`" {
                return i
            }
            i = source.index(after: i)
        }
        return end
    }

    private static func scanNumber(_ source: String, from start: String.Index) -> String.Index {
        let end = source.endIndex
        var i = start
        if source[i] == "-" { i = source.index(after: i) }
        if i < end && source[i] == "0" {
            let next = source.index(after: i)
            if next < end && (source[next] == "x" || source[next] == "X" || source[next] == "b" || source[next] == "B" || source[next] == "o" || source[next] == "O") {
                i = source.index(after: next)
                while i < end && (source[i].isHexDigit || source[i] == "_") { i = source.index(after: i) }
                return i
            }
        }
        while i < end && (source[i].isNumber || source[i] == "." || source[i] == "_") {
            i = source.index(after: i)
        }
        if i < end && (source[i] == "e" || source[i] == "E") {
            i = source.index(after: i)
            if i < end && (source[i] == "+" || source[i] == "-") { i = source.index(after: i) }
            while i < end && source[i].isNumber { i = source.index(after: i) }
        }
        return i
    }

    private static func keywordSet(for family: LangFamily) -> Set<String> {
        switch family {
        case .python:
            return ["def", "class", "return", "import", "from", "as", "if", "elif", "else", "for", "while", "try", "except", "finally", "with", "yield", "lambda", "pass", "break", "continue", "in", "is", "not", "and", "or", "True", "False", "None", "async", "await", "raise", "global", "nonlocal", "assert", "del"]
        case .go:
            return ["package", "import", "func", "var", "const", "type", "struct", "interface", "map", "chan", "go", "defer", "select", "case", "default", "if", "else", "for", "range", "switch", "return", "break", "continue", "fallthrough", "true", "false", "nil", "iota"]
        case .js:
            return ["import", "export", "from", "default", "function", "const", "let", "var", "return", "if", "else", "for", "while", "do", "switch", "case", "break", "continue", "try", "catch", "finally", "throw", "new", "class", "extends", "implements", "interface", "type", "enum", "async", "await", "yield", "typeof", "instanceof", "in", "of", "true", "false", "null", "undefined", "this", "super", "as", "readonly", "public", "private", "protected", "static"]
        case .swift:
            return ["import", "struct", "class", "enum", "protocol", "extension", "func", "var", "let", "return", "if", "else", "guard", "switch", "case", "default", "for", "in", "while", "repeat", "do", "try", "catch", "throw", "throws", "rethrows", "async", "await", "actor", "some", "any", "where", "as", "is", "true", "false", "nil", "self", "Self", "super", "private", "fileprivate", "internal", "public", "open", "static", "mutating", "override", "final", "weak", "unowned", "defer", "init", "deinit", "typealias"]
        case .kotlin:
            return ["package", "import", "fun", "val", "var", "class", "object", "interface", "data", "sealed", "enum", "override", "open", "abstract", "private", "protected", "internal", "public", "if", "else", "when", "for", "while", "do", "return", "break", "continue", "try", "catch", "finally", "throw", "in", "is", "as", "null", "true", "false", "this", "super", "suspend", "companion", "init"]
        case .rust:
            return ["fn", "let", "mut", "const", "static", "struct", "enum", "trait", "impl", "pub", "use", "mod", "crate", "super", "self", "Self", "if", "else", "match", "for", "in", "while", "loop", "break", "continue", "return", "async", "await", "move", "ref", "where", "as", "unsafe", "true", "false", "type", "extern", "dyn"]
        case .java:
            return ["package", "import", "public", "private", "protected", "class", "interface", "enum", "extends", "implements", "static", "final", "abstract", "void", "return", "if", "else", "switch", "case", "default", "for", "while", "do", "break", "continue", "try", "catch", "finally", "throw", "throws", "new", "this", "super", "null", "true", "false", "boolean", "int", "long", "double", "float", "byte", "short", "char", "var", "record", "sealed"]
        case .c:
            return ["include", "define", "ifdef", "ifndef", "endif", "if", "else", "switch", "case", "default", "for", "while", "do", "break", "continue", "return", "struct", "union", "enum", "typedef", "static", "extern", "const", "volatile", "inline", "void", "char", "short", "int", "long", "float", "double", "signed", "unsigned", "bool", "true", "false", "NULL", "nullptr", "class", "template", "typename", "namespace", "using", "auto", "public", "private", "protected", "virtual", "override", "new", "delete", "sizeof"]
        case .shell:
            return ["if", "then", "else", "elif", "fi", "for", "in", "do", "done", "while", "until", "case", "esac", "function", "return", "exit", "export", "local", "readonly", "set", "unset", "source", "echo", "printf", "cd", "pwd", "ls", "mkdir", "rm", "cp", "mv", "grep", "sed", "awk", "curl", "true", "false"]
        case .sql:
            return ["SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE", "CREATE", "TABLE", "ALTER", "DROP", "INDEX", "VIEW", "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "FULL", "ON", "AS", "AND", "OR", "NOT", "NULL", "IS", "IN", "EXISTS", "BETWEEN", "LIKE", "ORDER", "BY", "GROUP", "HAVING", "LIMIT", "OFFSET", "DISTINCT", "UNION", "ALL", "CASE", "WHEN", "THEN", "ELSE", "END", "ASC", "DESC", "PRIMARY", "KEY", "FOREIGN", "REFERENCES", "DEFAULT", "CONSTRAINT", "BEGIN", "COMMIT", "ROLLBACK"]
        default:
            return []
        }
    }

    static func prettyPrintJSON(_ text: String) -> String? {
        guard let data = text.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed]),
              let formatted = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]),
              let result = String(data: formatted, encoding: .utf8) else {
            return nil
        }
        return result
    }

    static func parseCSV(_ text: String, delimiter: Character) -> [[String]] {
        var rows: [[String]] = []
        var row: [String] = []
        var field = ""
        var inQuotes = false
        let chars = Array(text)
        var i = 0
        while i < chars.count {
            let c = chars[i]
            if inQuotes {
                if c == "\"" {
                    if i + 1 < chars.count && chars[i + 1] == "\"" {
                        field.append("\"")
                        i += 2
                        continue
                    } else {
                        inQuotes = false
                    }
                } else {
                    field.append(c)
                }
            } else {
                if c == "\"" && field.isEmpty {
                    inQuotes = true
                } else if c == delimiter {
                    row.append(field)
                    field = ""
                } else if c == "\r" {
                    if i + 1 < chars.count && chars[i + 1] == "\n" { i += 1 }
                    row.append(field)
                    field = ""
                    if !row.allSatisfy({ $0.isEmpty }) || !rows.isEmpty {
                        rows.append(row)
                    }
                    row = []
                } else if c == "\n" {
                    row.append(field)
                    field = ""
                    if !row.allSatisfy({ $0.isEmpty }) || !rows.isEmpty {
                        rows.append(row)
                    }
                    row = []
                } else {
                    field.append(c)
                }
            }
            i += 1
        }
        if !field.isEmpty || !row.isEmpty {
            row.append(field)
            rows.append(row)
        }
        return rows
    }

    static func wrapSVGInHTML(_ svg: String, dark: Bool) -> String {
        let a = dark ? "#262628" : "#f0f0f2"
        let b = dark ? "#1c1c1e" : "#ffffff"
        return """
        <!doctype html>
        <html>
        <head>
        <meta name="viewport" content="width=device-width,initial-scale=1">
        <style>
        html,body{margin:0;padding:16px;min-height:100vh;box-sizing:border-box;display:flex;align-items:center;justify-content:center;
        background-color:\(b);
        background-image:linear-gradient(45deg,\(a) 25%,transparent 25%),linear-gradient(-45deg,\(a) 25%,transparent 25%),linear-gradient(45deg,transparent 75%,\(a) 75%),linear-gradient(-45deg,transparent 75%,\(a) 75%);
        background-size:20px 20px;background-position:0 0,0 10px,10px -10px,-10px 0;}
        svg{max-width:100%;max-height:85vh;height:auto;}
        </style>
        </head>
        <body>\(svg)</body>
        </html>
        """
    }
}
