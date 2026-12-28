package ai.pebble.android.ui.chat
import androidx.compose.foundation.background; import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Text; import androidx.compose.runtime.Composable; import androidx.compose.runtime.key; import androidx.compose.runtime.remember; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.text.AnnotatedString; import androidx.compose.ui.text.SpanStyle; import androidx.compose.ui.text.buildAnnotatedString; import androidx.compose.ui.text.font.FontFamily; import androidx.compose.ui.text.font.FontStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.BaselineShift; import androidx.compose.ui.text.withStyle; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleFont
private val latexSymbols = mapOf(
    "sum" to "∑", "prod" to "∏", "coprod" to "∐", "int" to "∫", "iint" to "∬", "oint" to "∮", "alpha" to "α", "beta" to "β", "gamma" to "γ", "delta" to "δ", "epsilon" to "ε", "varepsilon" to "ε", "zeta" to "ζ", "eta" to "η", "theta" to "θ", "vartheta" to "ϑ", "iota" to "ι", "kappa" to "κ", "lambda" to "λ", "mu" to "μ", "nu" to "ν", "xi" to "ξ", "pi" to "π", "varpi" to "ϖ", "rho" to "ρ", "varrho" to "ϱ", "sigma" to "σ", "varsigma" to "ς", "tau" to "τ", "upsilon" to "υ", "phi" to "φ", "varphi" to "φ", "chi" to "χ", "psi" to "ψ", "omega" to "ω", "Gamma" to "Γ", "Delta" to "Δ", "Theta" to "Θ", "Lambda" to "Λ", "Xi" to "Ξ", "Pi" to "Π", "Sigma" to "Σ", "Upsilon" to "Υ", "Phi" to "Φ", "Psi" to "Ψ", "Omega" to "Ω", "leq" to "≤", "le" to "≤", "geq" to "≥", "ge" to "≥", "neq" to "≠", "ne" to "≠", "approx" to "≈", "equiv" to "≡", "cong" to "≅", "sim" to "∼", "simeq" to "≃", "propto" to "∝", "ll" to "≪", "gg" to "≫", "prec" to "≺", "succ" to "≻", "times" to "×", "div" to "÷", "cdot" to "·", "pm" to "±", "mp" to "∓", "ast" to "∗", "star" to "⋆", "oplus" to "⊕", "otimes" to "⊗", "odot" to "⊙", "bullet" to "•", "infty" to "∞", "partial" to "∂", "nabla" to "∇", "forall" to "∀", "exists" to "∃", "nexists" to "∄", "in" to "∈", "notin" to "∉", "ni" to "∋", "subset" to "⊂", "subseteq" to "⊆", "supset" to "⊃", "supseteq" to "⊇", "nsubseteq" to "⊈", "cup" to "∪", "cap" to "∩", "setminus" to "∖", "empty" to "∅", "emptyset" to "∅", "varnothing" to "∅", "to" to "→", "rightarrow" to "→",
    "leftarrow" to "←", "leftrightarrow" to "↔", "Rightarrow" to "⇒", "Leftarrow" to "⇐", "Leftrightarrow" to "⇔", "mapsto" to "↦", "uparrow" to "↑", "downarrow" to "↓", "Uparrow" to "⇑", "Downarrow" to "⇓", "land" to "∧", "wedge" to "∧", "lor" to "∨", "vee" to "∨", "lnot" to "¬", "neg" to "¬", "therefore" to "∴", "because" to "∵", "implies" to "⟹", "iff" to "⟺", "dots" to "…", "ldots" to "…", "cdots" to "⋯", "vdots" to "⋮", "ddots" to "⋱", "angle" to "∠", "triangle" to "△", "perp" to "⊥", "parallel" to "∥", "mid" to "∣", "degree" to "°", "circ" to "∘", "prime" to "′", "aleph" to "ℵ", "hbar" to "ℏ", "ell" to "ℓ", "Re" to "ℜ", "Im" to "ℑ", "wp" to "℘", "top" to "⊤", "bot" to "⊥", "models" to "⊨", "vdash" to "⊢", "langle" to "⟨", "rangle" to "⟩", "lfloor" to "⌊", "rfloor" to "⌋", "lceil" to "⌈", "rceil" to "⌉", "quad" to "  ", "qquad" to "    ", "," to " ", ";" to " ", ":" to " ", "!" to "", "%" to "%", "$" to "$", "&" to "&", "#" to "#", "_" to "_", "{" to "{", "}" to "}"
)
private data class MathCacheKey(val colorValue: ULong, val baseSizeSp: Float, val displayMode: Boolean, val bgValue: ULong, val expr: String)
private val latexAccents = mapOf("hat" to "\u0302", "widehat" to "\u0302", "bar" to "\u0304", "overline" to "\u0304", "vec" to "\u20D7", "tilde" to "\u0303", "widetilde" to "\u0303", "dot" to "\u0307", "ddot" to "\u0308")
private val latexRomanFuncs = setOf("sin", "cos", "tan", "cot", "sec", "csc", "log", "ln", "exp", "lim", "max", "min", "sup", "inf", "arg", "det", "dim", "mod")
private val latexSizingCmds = setOf("left", "right", "big", "Big", "bigg", "Bigg")
private val latexTextCmds = setOf("text", "mathrm", "operatorname", "textrm", "mathbb", "mathcal")
private val latexBoldCmds = setOf("mathbf", "boldsymbol", "textbf")
private val MATH_BOLD_SPAN = SpanStyle(fontWeight = FontWeight.Bold)
private val MATH_SUP_SPAN = SpanStyle(baselineShift = BaselineShift(0.35f))
private val MATH_SUB_SPAN = SpanStyle(baselineShift = BaselineShift(-0.22f))
private val MATH_DEG_SPAN = SpanStyle(baselineShift = BaselineShift(0.3f))
private fun isLatexOpChar(ch: Char): Boolean = when (ch) {
    ' ', '+', '-', '*', '/', '=', '<', '>' -> true
    else -> false
}
private fun hasLatexOpChar(s: String): Boolean {
    if (s.length <= 1) return false
    for (i in 0 until s.length) {
        if (isLatexOpChar(s[i])) return true
    }
    return false
}
private const val MATH_CACHE_MAX = 256
private val mathAnnotatedCache = object : LinkedHashMap<MathCacheKey, AnnotatedString>(MATH_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<MathCacheKey, AnnotatedString>?): Boolean = size > MATH_CACHE_MAX }
private class LatexArgCursor {
    var value: String = ""
    var next: Int = 0
}
private fun readLatexArgInto(src: String, pos: Int, out: LatexArgCursor) {
    var p = pos
    val n = src.length
    while (p < n && (src[p] == ' ' || src[p] == '\t')) p += 1
    if (p >= n) {
        out.value = ""
        out.next = p
        return
    }
    if (src[p] != '{') {
        if (src[p] == '\\') {
            var end = p + 1
            while (end < n && (src[end] in 'A'..'Z' || src[end] in 'a'..'z')) {
                end += 1
            }
            if (end == p + 1 && end < n) end += 1
            out.value = src.substring(p, end)
            out.next = end
            return
        }
        out.value = src.substring(p, p + 1)
        out.next = p + 1
        return
    }
    var depth = 0
    val start = p + 1
    var i = p
    while (i < n) {
        if (src[i] == '\\' && i + 1 < n) { i += 2; continue }
        if (src[i] == '{') depth += 1
        else if (src[i] == '}') {
            depth -= 1
            if (depth == 0) {
                out.value = src.substring(start, i)
                out.next = i + 1
                return
            }
        }
        i += 1
    }
    out.value = src.substring(start)
    out.next = n
}
internal fun readLatexArg(src: String, pos: Int): Pair<String, Int> {
    val cur = LatexArgCursor()
    readLatexArgInto(src, pos, cur)
    return cur.value to cur.next
}
internal fun renderMathAnnotated(expr: String, baseColor: Color, baseSizeSp: Float = PebbleFont.body.value, displayMode: Boolean = false, bgColor: Color? = null, depth: Int = 0, useCache: Boolean = true): AnnotatedString {
    val baseBg = bgColor ?: Color.Unspecified
    if (expr.isEmpty()) return AnnotatedString("")
    if (depth > 8) { return AnnotatedString(expr, listOf(AnnotatedString.Range(SpanStyle(color = baseColor, background = baseBg), 0, expr.length))) }
    val cacheKey = if (useCache && depth == 0) MathCacheKey(baseColor.value, baseSizeSp, displayMode, bgColor?.value ?: 0UL, expr) else null
    if (cacheKey != null) { synchronized(mathAnnotatedCache) { mathAnnotatedCache[cacheKey]?.let { return it } } }
    val built = buildAnnotatedString {
        appendMathAnnotated(expr, baseColor, baseSizeSp, displayMode, bgColor, depth)
    }
    if (cacheKey != null) { synchronized(mathAnnotatedCache) { mathAnnotatedCache[cacheKey] = built } }
    return built
}
private fun AnnotatedString.Builder.appendMathAnnotated(
    expr: String,
    baseColor: Color,
    baseSizeSp: Float,
    displayMode: Boolean,
    bgColor: Color?,
    depth: Int,
) {
    if (expr.isEmpty()) return
    val baseBg = bgColor ?: Color.Unspecified
    if (depth > 8) {
        withStyle(SpanStyle(color = baseColor, background = baseBg)) { append(expr) }
        return
    }
    val opStyle = SpanStyle(fontFamily = FontFamily.Serif, fontSize = baseSizeSp.sp, color = baseColor, background = baseBg)
    val italicStyle = SpanStyle(fontFamily = FontFamily.Serif, fontSize = baseSizeSp.sp, fontWeight = FontWeight.Normal, fontStyle = FontStyle.Italic, color = baseColor, background = baseBg)
    val n = expr.length
    var i = 0
    var noCloseBracket = false
    val argCursor = LatexArgCursor()
    var fracSubItalic: SpanStyle? = null
    val buf = StringBuilder()
    fun flush() {
        if (buf.isEmpty()) return
        withStyle(italicStyle) { append(buf) }
        buf.setLength(0)
    }
    while (i < n) {
        val ch = expr[i]
        if (ch == '\\') {
            if (i + 1 < n) {
                val nextCh = expr[i + 1]
                if (nextCh == '\\') {
                    buf.append(if (displayMode) '\n' else ' ')
                    i += 2
                    continue
                }
                if (!(nextCh in 'a'..'z' || nextCh in 'A'..'Z')) {
                    when (nextCh) {
                        ',', ';', ':' -> buf.append(' ')
                        '!' -> Unit
                        else -> buf.append(nextCh)
                    }
                    i += 2
                    continue
                }
            }
            var end = i + 1
            while (end < n && (expr[end] in 'a'..'z' || expr[end] in 'A'..'Z')) end += 1
            val cmd = expr.substring(i + 1, end)
            i = end
            if (cmd in latexSizingCmds) continue
            if (cmd == "frac" || cmd == "dfrac" || cmd == "tfrac") {
                readLatexArgInto(expr, i, argCursor)
                val a1 = argCursor.value
                val next1 = argCursor.next
                readLatexArgInto(expr, next1, argCursor)
                val a2 = argCursor.value
                i = argCursor.next
                flush()
                val subSize = maxOf(11f, baseSizeSp * 0.85f)
                val simpleNum = a1.indexOf('\\') < 0 && a1.indexOf('^') < 0 && a1.indexOf('_') < 0 && a1.indexOf('{') < 0 && a1.indexOf('}') < 0 && a1.indexOf('\n') < 0
                val simpleDen = a2.indexOf('\\') < 0 && a2.indexOf('^') < 0 && a2.indexOf('_') < 0 && a2.indexOf('{') < 0 && a2.indexOf('}') < 0 && a2.indexOf('\n') < 0
                if (simpleNum && simpleDen) {
                    val subItalic = fracSubItalic ?: SpanStyle(fontFamily = FontFamily.Serif, fontSize = subSize.sp, fontWeight = FontWeight.Normal, fontStyle = FontStyle.Italic, color = baseColor, background = baseBg).also { fracSubItalic = it }
                    val numParen = hasLatexOpChar(a1)
                    val denParen = hasLatexOpChar(a2)
                    if (numParen) withStyle(opStyle) { append('(') }
                    if (a1.isNotEmpty()) withStyle(subItalic) { append(a1) }
                    if (numParen) withStyle(opStyle) { append(')') }
                    withStyle(opStyle) { append('/') }
                    if (denParen) withStyle(opStyle) { append('(') }
                    if (a2.isNotEmpty()) withStyle(subItalic) { append(a2) }
                    if (denParen) withStyle(opStyle) { append(')') }
                    continue
                }
                val numA = renderMathAnnotated(a1, baseColor, subSize, bgColor = bgColor, depth = depth + 1, useCache = false)
                val denA = renderMathAnnotated(a2, baseColor, subSize, bgColor = bgColor, depth = depth + 1, useCache = false)
                val numParen = hasLatexOpChar(numA.text)
                val denParen = hasLatexOpChar(denA.text)
                if (numParen) withStyle(opStyle) { append('(') }
                append(numA)
                if (numParen) withStyle(opStyle) { append(')') }
                withStyle(opStyle) { append('/') }
                if (denParen) withStyle(opStyle) { append('(') }
                append(denA)
                if (denParen) withStyle(opStyle) { append(')') }
                continue
            }
            if (cmd == "sqrt") {
                var deg: String? = null
                if (!noCloseBracket && i < n && expr[i] == '[') {
                    val closeIdx = expr.indexOf(']', i + 1)
                    if (closeIdx >= 0) {
                        deg = expr.substring(i + 1, closeIdx)
                        i = closeIdx + 1
                    } else {
                        noCloseBracket = true
                    }
                }
                readLatexArgInto(expr, i, argCursor)
                val arg = argCursor.value
                i = argCursor.next
                flush()
                if (deg != null) {
                    withStyle(MATH_DEG_SPAN) {
                        appendMathAnnotated(deg, baseColor, maxOf(10f, baseSizeSp * 0.7f), false, bgColor, depth + 1)
                    }
                }
                withStyle(opStyle) { append("√(") }
                appendMathAnnotated(arg, baseColor, baseSizeSp, false, bgColor, depth + 1)
                withStyle(opStyle) { append(')') }
                continue
            }
            if (cmd in latexTextCmds) {
                readLatexArgInto(expr, i, argCursor)
                val arg = argCursor.value
                i = argCursor.next
                flush()
                withStyle(opStyle) { append(arg) }
                continue
            }
            if (cmd in latexBoldCmds) {
                readLatexArgInto(expr, i, argCursor)
                val arg = argCursor.value
                i = argCursor.next
                flush()
                withStyle(MATH_BOLD_SPAN) {
                    appendMathAnnotated(arg, baseColor, baseSizeSp, false, bgColor, depth + 1)
                }
                continue
            }
            val accent = latexAccents[cmd]
            if (accent != null) {
                readLatexArgInto(expr, i, argCursor)
                val arg = argCursor.value
                i = argCursor.next
                flush()
                appendMathAnnotated(arg, baseColor, baseSizeSp, false, bgColor, depth + 1)
                withStyle(opStyle) { append(accent) }
                continue
            }
            if (cmd in latexRomanFuncs) {
                flush()
                withStyle(opStyle) { append(cmd) }
                continue
            }
            buf.append(latexSymbols[cmd] ?: cmd)
            continue
        }
        if (ch == '^' || ch == '_') {
            readLatexArgInto(expr, i + 1, argCursor)
            val arg = argCursor.value
            i = argCursor.next
            flush()
            val subSize = maxOf(10f, baseSizeSp * 0.72f)
            withStyle(if (ch == '^') MATH_SUP_SPAN else MATH_SUB_SPAN) {
                appendMathAnnotated(arg, baseColor, subSize, false, bgColor, depth + 1)
            }
            continue
        }
        if (ch == '{') {
            readLatexArgInto(expr, i, argCursor)
            val arg = argCursor.value
            i = argCursor.next
            flush()
            appendMathAnnotated(arg, baseColor, baseSizeSp, false, bgColor, depth + 1)
            continue
        }
        if (ch == '}') { i += 1; continue }
        if (ch == '\n') { buf.append(if (displayMode) '\n' else ' '); i += 1; continue }
        buf.append(ch)
        i += 1
    }
    flush()
}
internal sealed interface MathSeg {
    data class TextSeg(val s: String) : MathSeg
    data class FracSeg(val num: String, val den: String) : MathSeg
}
internal fun splitMathDisplayLines(expr: String): List<String> {
    val n = expr.length
    if (n == 0) return emptyList()
    val out = ArrayList<String>(2)
    var segStart = 0
    var i = 0
    while (i <= n) {
        val isLineBreak = i == n || expr[i] == '\n' || (expr[i] == '\\' && i + 1 < n && expr[i + 1] == '\\')
        if (isLineBreak) {
            var s = segStart
            var e = i
            while (s < e && expr[s].isWhitespace()) s += 1
            while (e > s && expr[e - 1].isWhitespace()) e -= 1
            if (s < e) {
                out.add(if (s == 0 && e == n) expr else expr.substring(s, e))
            }
            val step = if (i < n && expr[i] == '\\') 2 else 1
            segStart = i + step
            i += step
        } else {
            i += 1
        }
    }
    return out
}
@Composable internal fun MathBlockView(expr: String, color: Color) {
    val p = LocalPalette.current
    val lines = remember(expr) { splitMathDisplayLines(expr) }
    Box(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(12.dp)) .background(p.s1) .horizontalScroll(rememberScrollState()) .padding(horizontal = 14.dp, vertical = 10.dp), contentAlignment = Alignment.Center) { Unit;
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) { lines.forEachIndexed { lineIdx, line -> key(lineIdx) { val segs = remember(line) { splitTopLevelFracs(line) }; Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { segs.forEachIndexed { segIdx, seg -> key(segIdx) { when (seg) { is MathSeg.TextSeg -> { val rendered = remember(seg.s, color) { renderMathAnnotated(seg.s, color, PebbleFont.body.value, displayMode = true) }; Text(text = rendered) }; is MathSeg.FracSeg -> { val numRendered = remember(seg.num, color) { renderMathAnnotated(seg.num, color, PebbleFont.secondary.value) }; val denRendered = remember(seg.den, color) { renderMathAnnotated(seg.den, color, PebbleFont.secondary.value) }; Column(modifier = Modifier.width(IntrinsicSize.Max), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) { Text(text = numRendered, modifier = Modifier.padding(horizontal = 4.dp)); Box(modifier = Modifier .fillMaxWidth() .height(1.dp) .background(color.copy(alpha = 0.75f))); Text(text = denRendered, modifier = Modifier.padding(horizontal = 4.dp)) } } } } } } } } }
    }
}
internal fun splitTopLevelFracs(s: String): List<MathSeg> {
    val n = s.length
    if (n == 0) return emptyList()
    if (s.indexOf("frac") < 0) return listOf(MathSeg.TextSeg(s))
    val segs = ArrayList<MathSeg>(4)
    val argCursor = LatexArgCursor()
    var textStart = 0
    var i = 0
    while (i < n) {
        if (s[i] == '\\') {
            var end = i + 1
            while (end < n && (s[end] in 'a'..'z' || s[end] in 'A'..'Z')) end += 1
            val cmdLen = end - (i + 1)
            val isFrac = (cmdLen == 4 && s.regionMatches(i + 1, "frac", 0, 4)) ||
                (cmdLen == 5 && (s.regionMatches(i + 1, "dfrac", 0, 5) || s.regionMatches(i + 1, "tfrac", 0, 5)))
            if (isFrac) {
                if (i > textStart) { segs.add(MathSeg.TextSeg(s.substring(textStart, i))) }
                readLatexArgInto(s, end, argCursor)
                val num = argCursor.value
                val next1 = argCursor.next
                readLatexArgInto(s, next1, argCursor)
                val den = argCursor.value
                segs.add(MathSeg.FracSeg(num, den))
                i = argCursor.next
                textStart = i
                continue
            }
            i = end
            continue
        }
        i += 1
    }
    if (textStart < n) segs.add(MathSeg.TextSeg(if (textStart == 0) s else s.substring(textStart, n)))
    return segs
}
