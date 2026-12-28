import SwiftUI
import os
private let latexSymbols: [Substring: String] = [
    "sum": "∑", "prod": "∏", "coprod": "∐", "int": "∫", "iint": "∬", "oint": "∮", "alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε", "zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ", "lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "pi": "π", "varpi": "ϖ", "rho": "ρ", "varrho": "ϱ", "sigma": "σ", "varsigma": "ς", "tau": "τ", "upsilon": "υ", "phi": "φ", "varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω", "Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π", "Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω", "leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠", "approx": "≈", "equiv": "≡", "cong": "≅", "sim": "∼", "simeq": "≃", "propto": "∝", "ll": "≪", "gg": "≫", "prec": "≺", "succ": "≻", "times": "×", "div": "÷", "cdot": "·", "pm": "±", "mp": "∓", "ast": "∗", "star": "⋆", "oplus": "⊕", "otimes": "⊗",
    "odot": "⊙", "bullet": "•", "infty": "∞", "partial": "∂", "nabla": "∇", "forall": "∀", "exists": "∃", "nexists": "∄", "in": "∈", "notin": "∉", "ni": "∋", "subset": "⊂", "subseteq": "⊆", "supset": "⊃", "supseteq": "⊇", "nsubseteq": "⊈", "cup": "∪", "cap": "∩", "setminus": "∖", "empty": "∅", "emptyset": "∅", "varnothing": "∅", "to": "→", "rightarrow": "→", "leftarrow": "←", "leftrightarrow": "↔", "Rightarrow": "⇒", "Leftarrow": "⇐", "Leftrightarrow": "⇔", "mapsto": "↦", "uparrow": "↑", "downarrow": "↓", "Uparrow": "⇑", "Downarrow": "⇓", "land": "∧", "wedge": "∧", "lor": "∨", "vee": "∨", "lnot": "¬", "neg": "¬", "therefore": "∴", "because": "∵", "implies": "⟹", "iff": "⟺", "dots": "…", "ldots": "…", "cdots": "⋯", "vdots": "⋮", "ddots": "⋱", "angle": "∠", "triangle": "△", "perp": "⊥", "parallel": "∥", "mid": "∣", "degree": "°", "circ": "∘", "prime": "′", "aleph": "ℵ", "hbar": "ℏ", "ell": "ℓ", "Re": "ℜ", "Im": "ℑ", "wp": "℘", "top": "⊤",
    "bot": "⊥", "models": "⊨", "vdash": "⊢", "langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋", "lceil": "⌈", "rceil": "⌉", "quad": "  ", "qquad": "    ", ",": " ", ";": " ", ":": " ", "!": "", "%": "%", "$": "$", "&": "&", "#": "#", "_": "_", "{": "{", "}": "}"
]
private let latexAccents: [Substring: String] = ["hat": "\u{0302}", "widehat": "\u{0302}", "bar": "\u{0304}", "overline": "\u{0304}", "vec": "\u{20D7}", "tilde": "\u{0303}", "widetilde": "\u{0303}", "dot": "\u{0307}", "ddot": "\u{0308}"]
private let latexSizingCmds: Set<Substring> = ["left", "right", "big", "Big", "bigg", "Bigg"]
private let latexRomanCmds: Set<Substring> = ["text", "mathrm", "operatorname", "textrm", "mathbb", "mathcal"]
private let latexBoldCmds: Set<Substring> = ["mathbf", "boldsymbol", "textbf"]
private let latexFunctionCmds: Set<Substring> = ["sin", "cos", "tan", "cot", "sec", "csc", "log", "ln", "exp", "lim", "max", "min", "sup", "inf", "arg", "det", "dim", "mod"]
@inline(__always) private func hasMathWrapOp(_ s: String) -> Bool {
    for b in s.utf8 {
        switch b {
        case 0x20, 0x2B, 0x2D, 0x2A, 0x2F, 0x3D, 0x3C, 0x3E: return true
        default: break
        }
    }
    return false
}
@inline(__always) private func needsMathParens(_ attr: AttributedString) -> Bool {
    var count = 0
    var hasOp = false
    for ch in attr.characters {
        count &+= 1
        if !hasOp {
            switch ch {
            case " ", "+", "-", "*", "/", "=", "<", ">": hasOp = true
            default: break
            }
        }
        if count > 1 && hasOp { return true }
    }
    return false
}
private struct MathRenderCacheKey: Hashable {
    let expr: String
    let sizeKey: Int
    let displayMode: Bool
    let colorTag: UInt8
    let color: Color
    let cachedHash: Int
    init(expr: String, sizeKey: Int, displayMode: Bool, colorTag: UInt8, color: Color) {
        self.expr = expr
        self.sizeKey = sizeKey
        self.displayMode = displayMode
        self.colorTag = colorTag
        self.color = color
        var h = Hasher()
        h.combine(sizeKey)
        h.combine(displayMode)
        h.combine(colorTag)
        if colorTag == 0 {
            h.combine(color)
        }
        let utf8 = expr.utf8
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
                h.combine(expr)
            } else {
                for b in utf8.prefix(32) { h.combine(b) }
                for b in utf8.suffix(32) { h.combine(b) }
            }
        }
        self.cachedHash = h.finalize()
    }
    func hash(into h: inout Hasher) { h.combine(cachedHash) }
    static func == (lhs: MathRenderCacheKey, rhs: MathRenderCacheKey) -> Bool {
        lhs.cachedHash == rhs.cachedHash
            && lhs.sizeKey == rhs.sizeKey
            && lhs.displayMode == rhs.displayMode
            && lhs.colorTag == rhs.colorTag
            && (lhs.colorTag != 0 || lhs.color == rhs.color)
            && lhs.expr == rhs.expr
    }
}
private final class MathRenderLRUCache: @unchecked Sendable {
    private struct Node {
        var key: MathRenderCacheKey
        var value: AttributedString
        var prev: Int
        var next: Int
    }
    private let lock: UnsafeMutablePointer<os_unfair_lock_s>
    private let limit: Int
    private var nodes: [Node] = []
    private var indexByKey: [MathRenderCacheKey: Int] = [:]
    private var head: Int = -1
    private var tail: Int = -1
    init(limit: Int) {
        let p = UnsafeMutablePointer<os_unfair_lock_s>.allocate(capacity: 1)
        p.initialize(to: os_unfair_lock())
        self.lock = p
        self.limit = max(1, limit)
        self.nodes.reserveCapacity(self.limit)
        self.indexByKey.reserveCapacity(self.limit)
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
    func get(_ key: MathRenderCacheKey) -> AttributedString? {
        os_unfair_lock_lock(lock)
        defer { os_unfair_lock_unlock(lock) }
        guard let idx = indexByKey[key] else { return nil }
        if idx != head {
            detach(idx)
            pushFront(idx)
        }
        return nodes[idx].value
    }
    func set(_ key: MathRenderCacheKey, value: AttributedString) {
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
        // Evict LRU tail in-place with zero heap node allocation.
        let evictIdx = tail
        guard evictIdx != -1 else { return }
        indexByKey.removeValue(forKey: nodes[evictIdx].key)
        detach(evictIdx)
        nodes[evictIdx].key = key
        nodes[evictIdx].value = value
        indexByKey[key] = evictIdx
        pushFront(evictIdx)
    }
    func contains(_ key: MathRenderCacheKey) -> Bool {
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
private let mathRenderCache = MathRenderLRUCache(limit: 1024)
internal func clearMathRenderCache() {
    mathRenderCache.clear()
}
internal func hasCachedMathRender(_ expr: String, baseColor: Color, baseSize: CGFloat = AppFont.body, displayMode: Bool = false, colorTag: UInt8 = 0) -> Bool {
    let key = MathRenderCacheKey(expr: expr, sizeKey: Int((baseSize * 10).rounded()), displayMode: displayMode, colorTag: colorTag, color: baseColor)
    return mathRenderCache.contains(key)
}
internal func resetMathRenderCacheForTesting() {
    clearMathRenderCache()
}
@inline(__always) private func isASCIILetterByte(_ b: UInt8) -> Bool {
    (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A)
}
extension MarkdownText {
    static func readLatexArg(_ s: String, from pos: String.Index) -> (arg: String, next: String.Index) {
        let r = readLatexArgSlice(s[...], from: pos)
        return (String(r.arg), r.next)
    }
    static func readLatexArgSlice(_ s: Substring, from pos: String.Index) -> (arg: Substring, next: String.Index) {
        let u = s.utf8
        let end = u.endIndex
        var p = pos
        while p < end, u[p] == 0x20 || u[p] == 0x09 { p = u.index(after: p) }
        guard p < end else { return (s[end..<end], p) }
        let b = u[p]
        if b != 0x7B /* { */ {
            if b == 0x5C /* \ */ {
                var e = u.index(after: p)
                while e < end, isASCIILetterByte(u[e]) { e = u.index(after: e) }
                if e == u.index(after: p), e < end {
                    e = s.index(after: e)
                }
                return (s[p..<e], e)
            }
            let next = s.index(after: p)
            return (s[p..<next], next)
        }
        var depth = 0
        let contentStart = u.index(after: p)
        var i = p
        while i < end {
            let cur = u[i]
            if cur == 0x5C /* \ */ {
                let afterSlash = u.index(after: i)
                if afterSlash < end {
                    i = s.index(after: afterSlash)
                    continue
                }
                break
            }
            if cur == 0x7B /* { */ {
                depth += 1
            } else if cur == 0x7D /* } */ {
                depth -= 1
                if depth == 0 {
                    return (s[contentStart..<i], u.index(after: i))
                }
            }
            i = u.index(after: i)
        }
        return (s[contentStart..<end], end)
    }
    private static func wrapSimpleIfNeeded(_ s: String) -> String { let t = s.trimmingCharacters(in: .whitespaces); if t.isEmpty { return "" }; if t.count <= 1 || !hasMathWrapOp(t) { return t }; return "(\(t))" }
    static func renderMathAttributed(_ expr: String, baseColor: Color, baseSize: CGFloat = AppFont.body, displayMode: Bool = false, depth: Int = 0, colorTag: UInt8 = 0) -> AttributedString {
        if expr.isEmpty { return AttributedString() }
        if depth > 8 { var a = AttributedString(expr); a.foregroundColor = baseColor; return a }
        if depth == 0 && expr.utf8.count <= 2048 {
            let cacheKey = MathRenderCacheKey(expr: expr, sizeKey: Int((baseSize * 10).rounded()), displayMode: displayMode, colorTag: colorTag, color: baseColor)
            if let hit = mathRenderCache.get(cacheKey) {
                return hit
            }
            let result = renderMathAttributedUncached(expr, baseColor: baseColor, baseSize: baseSize, displayMode: displayMode, depth: depth)
            mathRenderCache.set(cacheKey, value: result)
            return result
        }
        return renderMathAttributedUncached(expr, baseColor: baseColor, baseSize: baseSize, displayMode: displayMode, depth: depth)
    }
    static func renderMathAttributedUncached(_ expr: String, baseColor: Color, baseSize: CGFloat = AppFont.body, displayMode: Bool = false, depth: Int = 0, extraOffset: CGFloat = 0, forceBold: Bool = false) -> AttributedString {
        renderMathAttributedSlice(expr[...], baseColor: baseColor, baseSize: baseSize, displayMode: displayMode, depth: depth, extraOffset: extraOffset, forceBold: forceBold)
    }
    private static func renderMathAttributedSlice(_ expr: Substring, baseColor: Color, baseSize: CGFloat, displayMode: Bool, depth: Int, extraOffset: CGFloat, forceBold: Bool) -> AttributedString {
        var result = AttributedString()
        if expr.isEmpty { return result }
        if depth > 8 {
            var a = AttributedString(expr)
            a.foregroundColor = baseColor
            if extraOffset != 0 { a.baselineOffset = extraOffset }
            if forceBold { a.inlinePresentationIntent = .stronglyEmphasized }
            return a
        }
        let u = expr.utf8
        let byteCount = u.count
        let end = u.endIndex
        var i = u.startIndex
        var buf = ""
        if byteCount > 15 { buf.reserveCapacity(byteCount) }
        let serifFont = Font.system(size: baseSize, design: .serif)
        let italicSerifFont = serifFont.italic()
        @inline(__always)
        func applyInheritedAttrs(_ a: inout AttributedString) {
            if extraOffset != 0 { a.baselineOffset = extraOffset }
            if forceBold { a.inlinePresentationIntent = .stronglyEmphasized }
        }
        @inline(__always)
        func makeStyledParen(_ s: String) -> AttributedString {
            var a = AttributedString(s)
            a.font = serifFont
            a.foregroundColor = baseColor
            applyInheritedAttrs(&a)
            return a
        }
        func flushBuf(size: CGFloat = baseSize, bold: Bool = false, italic: Bool = true, offset: CGFloat = 0) {
            guard !buf.isEmpty else { return }
            var a = AttributedString(buf)
            let effOffset = offset != 0 ? offset : extraOffset
            if size == baseSize && !bold && offset == 0 {
                a.font = italic ? italicSerifFont : serifFont
            } else {
                var font = Font.system(size: size, weight: bold ? .bold : .regular, design: .serif)
                if italic { font = font.italic() }
                a.font = font
            }
            a.foregroundColor = baseColor
            if effOffset != 0 { a.baselineOffset = effOffset }
            if forceBold { a.inlinePresentationIntent = .stronglyEmphasized }
            result.append(a)
            buf.removeAll(keepingCapacity: true)
        }
        var plainStart: String.Index? = nil
        @inline(__always)
        func flushPlain(upTo stop: String.Index) {
            if let ps = plainStart {
                if ps < stop { buf.append(contentsOf: expr[ps..<stop]) }
                plainStart = nil
            }
        }
        while i < end {
            let b = u[i]
            if b == 0x5C /* \ */ {
                flushPlain(upTo: i)
                let nextIdx = u.index(after: i)
                if nextIdx < end {
                    let nb = u[nextIdx]
                    if nb == 0x5C /* \\ */ {
                        buf.append(displayMode ? "\n" : " ")
                        i = u.index(after: nextIdx)
                        continue
                    }
                    if !isASCIILetterByte(nb) {
                        let afterSym = expr.index(after: nextIdx)
                        let sym = expr[nextIdx..<afterSym]
                        if let mapped = latexSymbols[sym] {
                            buf.append(mapped)
                        } else {
                            buf.append(contentsOf: sym)
                        }
                        i = afterSym
                        continue
                    }
                }
                var cmdEnd = nextIdx
                while cmdEnd < end, isASCIILetterByte(u[cmdEnd]) { cmdEnd = u.index(after: cmdEnd) }
                let cmdSlice = expr[nextIdx..<cmdEnd]
                i = cmdEnd
                if cmdSlice == "frac" || cmdSlice == "dfrac" || cmdSlice == "tfrac" {
                    let r1 = readLatexArgSlice(expr, from: i)
                    let r2 = readLatexArgSlice(expr, from: r1.next)
                    i = r2.next
                    flushBuf()
                    let subSize = max(11, baseSize * 0.85)
                    let numAttr = renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: subSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: forceBold)
                    let denAttr = renderMathAttributedSlice(r2.arg, baseColor: baseColor, baseSize: subSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: forceBold)
                    let needNumParen = needsMathParens(numAttr)
                    let needDenParen = needsMathParens(denAttr)
                    if needNumParen { result.append(makeStyledParen("(")) }
                    result.append(numAttr)
                    if needNumParen { result.append(makeStyledParen(")")) }
                    result.append(makeStyledParen("/"))
                    if needDenParen { result.append(makeStyledParen("(")) }
                    result.append(denAttr)
                    if needDenParen { result.append(makeStyledParen(")")) }
                    continue
                }
                if cmdSlice == "sqrt" {
                    var deg: Substring? = nil
                    if i < end, u[i] == 0x5B /* [ */ {
                        var closeB = u.index(after: i)
                        while closeB < end && u[closeB] != 0x5D /* ] */ { closeB = u.index(after: closeB) }
                        if closeB < end {
                            deg = expr[u.index(after: i)..<closeB]
                            i = u.index(after: closeB)
                        }
                    }
                    let r1 = readLatexArgSlice(expr, from: i)
                    i = r1.next
                    flushBuf()
                    if let deg {
                        result.append(renderMathAttributedSlice(deg, baseColor: baseColor, baseSize: max(10, baseSize * 0.7), displayMode: false, depth: depth + 1, extraOffset: 4, forceBold: forceBold))
                    }
                    result.append(makeStyledParen("√("))
                    result.append(renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: baseSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: forceBold))
                    result.append(makeStyledParen(")"))
                    continue
                }
                if latexSizingCmds.contains(cmdSlice) { continue }
                if latexRomanCmds.contains(cmdSlice) {
                    let r1 = readLatexArgSlice(expr, from: i)
                    i = r1.next
                    flushBuf()
                    var rm = AttributedString(r1.arg)
                    rm.font = serifFont
                    rm.foregroundColor = baseColor
                    applyInheritedAttrs(&rm)
                    result.append(rm)
                    continue
                }
                if latexBoldCmds.contains(cmdSlice) {
                    let r1 = readLatexArgSlice(expr, from: i)
                    i = r1.next
                    flushBuf()
                    result.append(renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: baseSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: true))
                    continue
                }
                if let accent = latexAccents[cmdSlice] {
                    let r1 = readLatexArgSlice(expr, from: i)
                    i = r1.next
                    flushBuf()
                    var inner = renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: baseSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: forceBold)
                    var accAttr = AttributedString(accent)
                    applyInheritedAttrs(&accAttr)
                    inner.append(accAttr)
                    result.append(inner)
                    continue
                }
                if latexFunctionCmds.contains(cmdSlice) {
                    flushBuf()
                    var fnAttr = AttributedString(cmdSlice)
                    fnAttr.font = serifFont
                    fnAttr.foregroundColor = baseColor
                    applyInheritedAttrs(&fnAttr)
                    result.append(fnAttr)
                    continue
                }
                if let mapped = latexSymbols[cmdSlice] {
                    buf.append(mapped)
                } else {
                    buf.append(contentsOf: cmdSlice)
                }
                continue
            }
            if b == 0x5E /* ^ */ || b == 0x5F /* _ */ {
                flushPlain(upTo: i)
                let r1 = readLatexArgSlice(expr, from: u.index(after: i))
                i = r1.next
                flushBuf()
                let subSize = max(10, baseSize * 0.72)
                let offset: CGFloat = b == 0x5E ? 5 : -3
                result.append(renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: subSize, displayMode: false, depth: depth + 1, extraOffset: offset, forceBold: forceBold))
                continue
            }
            if b == 0x7B /* { */ {
                flushPlain(upTo: i)
                let r1 = readLatexArgSlice(expr, from: i)
                i = r1.next
                flushBuf()
                result.append(renderMathAttributedSlice(r1.arg, baseColor: baseColor, baseSize: baseSize, displayMode: false, depth: depth + 1, extraOffset: extraOffset, forceBold: forceBold))
                continue
            }
            if b == 0x7D /* } */ {
                flushPlain(upTo: i)
                i = u.index(after: i)
                continue
            }
            if b == 0x0A /* \n */ {
                flushPlain(upTo: i)
                buf.append(displayMode ? "\n" : " ")
                i = u.index(after: i)
                continue
            }
            if plainStart == nil { plainStart = i }
            i = u.index(after: i)
        }
        flushPlain(upTo: end)
        flushBuf()
        return result
    }
}
internal enum MathSeg: Equatable { case text(String); case frac(num: String, den: String) }
struct MathBlockView: View, Equatable {
    @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; var expr: String; var color: Color; var colorTag: UInt8 = 0
    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.colorTag == rhs.colorTag
            && lhs.expr == rhs.expr
            && (lhs.colorTag != 0 || lhs.color == rhs.color)
    }
    var body: some View {
        let lines = splitTopLevelLines(expr); let displaySize = AppFont.scaledPointSize(.body, for: dynamicTypeSize); let fracSize = AppFont.scaledPointSize(.secondary, for: dynamicTypeSize)
        ScrollView(.horizontal, showsIndicators: false) {
            VStack(alignment: .center, spacing: 6) {
                ForEach(lines.indices, id: \.self) { lineIdx in
                    let segs = Self.splitTopLevelFracs(lines[lineIdx])
                    HStack(alignment: .center, spacing: 3) {
                        ForEach(segs.indices, id: \.self) { segIdx in
                            let seg = segs[segIdx]
                            switch seg {
                            case let .text(sub): Text(MarkdownText.renderMathAttributed(sub, baseColor: color, baseSize: displaySize, displayMode: true, colorTag: colorTag))
                            case let .frac(num, den):
                                VStack(spacing: 2) {
                                    Text(MarkdownText.renderMathAttributed(num, baseColor: color, baseSize: fracSize, colorTag: colorTag)).padding(.horizontal, 4)
                                    Rectangle().fill(color.opacity(0.75)).frame(height: 1)
                                    Text(MarkdownText.renderMathAttributed(den, baseColor: color, baseSize: fracSize, colorTag: colorTag)).padding(.horizontal, 4)
                                }.fixedSize(horizontal: true, vertical: false)
                            }
                        }
                    }
                }
            }.padding(.horizontal, 14).padding(.vertical, 10).hubCollapsibleWidgetTap(inScrollView: true)
        }.frame(maxWidth: .infinity, alignment: .center).background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
    private func splitTopLevelLines(_ s: String) -> [String] {
        var out: [String] = []
        let utf8 = s.utf8
        let end = utf8.endIndex
        var segStart = utf8.startIndex
        var idx = segStart
        func flush(_ stop: String.Index) {
            var a = segStart
            var b = stop
            while a < b && (utf8[a] == 0x20 || utf8[a] == 0x09) { a = utf8.index(after: a) }
            while b > a && (utf8[utf8.index(before: b)] == 0x20 || utf8[utf8.index(before: b)] == 0x09) { b = utf8.index(before: b) }
            if a < b { out.append(String(s[a..<b])) }
        }
        while idx < end {
            let byte = utf8[idx]
            if byte == 0x0A {
                flush(idx)
                idx = utf8.index(after: idx)
                segStart = idx
            } else if byte == 0x5C {
                let next = utf8.index(after: idx)
                if next < end && utf8[next] == 0x5C {
                    flush(idx)
                    idx = utf8.index(after: next)
                    segStart = idx
                } else {
                    idx = next
                }
            } else {
                idx = utf8.index(after: idx)
            }
        }
        flush(end)
        return out
    }
    internal static func splitTopLevelFracs(_ s: String) -> [MathSeg] {
        guard s.utf8.contains(0x5C /* \ */) else { return s.isEmpty ? [] : [.text(s)] }
        let u = s.utf8
        let end = u.endIndex
        var segs: [MathSeg] = []
        var textStart = u.startIndex
        var i = textStart
        var braceDepth = 0
        while i < end {
            let b = u[i]
            if b == 0x7B /* { */ {
                braceDepth &+= 1
                i = u.index(after: i)
                continue
            }
            if b == 0x7D /* } */ {
                if braceDepth > 0 { braceDepth &-= 1 }
                i = u.index(after: i)
                continue
            }
            if b == 0x5C /* \ */ {
                let cmdStart = u.index(after: i)
                if cmdStart < end && !isASCIILetterByte(u[cmdStart]) {
                    i = s.index(after: cmdStart)
                    continue
                }
                var cmdEnd = cmdStart
                var len = 0
                while cmdEnd < end, isASCIILetterByte(u[cmdEnd]) {
                    cmdEnd = u.index(after: cmdEnd)
                    len += 1
                }
                if braceDepth == 0 && (len == 4 || len == 5) {
                    let cmd = s[cmdStart..<cmdEnd]
                    if cmd == "frac" || cmd == "dfrac" || cmd == "tfrac" {
                        if textStart < i { segs.append(.text(String(s[textStart..<i]))) }
                        let r1 = MarkdownText.readLatexArgSlice(s[...], from: cmdEnd)
                        let r2 = MarkdownText.readLatexArgSlice(s[...], from: r1.next)
                        segs.append(.frac(num: String(r1.arg), den: String(r2.arg)))
                        i = r2.next
                        textStart = i
                        continue
                    }
                }
                i = cmdEnd
                continue
            }
            i = u.index(after: i)
        }
        if textStart < end { segs.append(.text(String(s[textStart..<end]))) }
        return segs
    }
}
