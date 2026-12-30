package ai.pebble.android.ui.chat
import ai.pebble.android.i18n.L; import ai.pebble.android.ui.theme.PebbleFont; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.text.AnnotatedString; import androidx.compose.ui.text.LinkAnnotation; import androidx.compose.ui.text.SpanStyle; import androidx.compose.ui.text.TextLinkStyles; import androidx.compose.ui.text.buildAnnotatedString; import androidx.compose.ui.text.font.FontStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.BaselineShift; import androidx.compose.ui.text.style.TextDecoration; import androidx.compose.ui.text.withLink; import androidx.compose.ui.text.withStyle; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebblePalette
private fun isInlineRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
internal fun extractSafeAnchorHref(s: String, start: Int, gtIdx: Int): String? {
    var p = start + 2
    if (p >= gtIdx || !isInlineRegexWs(s[p])) return null
    while (p < gtIdx && isInlineRegexWs(s[p])) p += 1
    while (p + 4 < gtIdx) {
        if (s.regionMatches(p, "href", 0, 4, ignoreCase = true)) {
            var q = p + 4
            while (q < gtIdx && isInlineRegexWs(s[q])) q += 1
            if (q < gtIdx && s[q] == '=') {
                q += 1
                while (q < gtIdx && isInlineRegexWs(s[q])) q += 1
                if (q < gtIdx && (s[q] == '"' || s[q] == '\'')) {
                    val quote = s[q]
                    val valStart = q + 1
                    var valEnd = valStart
                    while (valEnd < gtIdx && s[valEnd] != quote) valEnd += 1
                    if (valEnd > valStart && valEnd < gtIdx) {
                        return s.substring(valStart, valEnd).trim()
                    }
                }
            }
        }
        p += 1
    }
    return null
}
private fun matchSafeInlineTagName(s: String, start: Int, end: Int): String? = when (end - start) {
    1 -> when {
        s.regionMatches(start, "b", 0, 1, ignoreCase = true) -> "b"
        s.regionMatches(start, "i", 0, 1, ignoreCase = true) -> "i"
        s.regionMatches(start, "s", 0, 1, ignoreCase = true) -> "s"
        s.regionMatches(start, "u", 0, 1, ignoreCase = true) -> "u"
        else -> null
    }
    2 -> if (s.regionMatches(start, "em", 0, 2, ignoreCase = true)) "em" else null
    3 -> when {
        s.regionMatches(start, "sup", 0, 3, ignoreCase = true) -> "sup"
        s.regionMatches(start, "sub", 0, 3, ignoreCase = true) -> "sub"
        s.regionMatches(start, "del", 0, 3, ignoreCase = true) -> "del"
        s.regionMatches(start, "kbd", 0, 3, ignoreCase = true) -> "kbd"
        else -> null
    }
    4 -> when {
        s.regionMatches(start, "code", 0, 4, ignoreCase = true) -> "code"
        s.regionMatches(start, "mark", 0, 4, ignoreCase = true) -> "mark"
        else -> null
    }
    6 -> if (s.regionMatches(start, "strong", 0, 6, ignoreCase = true)) "strong" else null
    else -> null
}
internal fun findClosingInlineTag(s: String, from: Int, end: Int, tag: String): Int {
    val tLen = tag.length
    val closeLen = tLen + 3
    var pos = from
    while (pos + closeLen <= end) {
        val lt = s.indexOf("</", pos)
        if (lt < 0 || lt + closeLen > end) return -1
        if (s[lt + 2 + tLen] == '>' && s.regionMatches(lt + 2, tag, 0, tLen, ignoreCase = true)) {
            return lt
        }
        pos = lt + 2
    }
    return -1
}
private fun matchBrTagEnd(s: String, i: Int, gtIdx: Int): Boolean {
    var k = i + 3
    while (k < gtIdx && isInlineRegexWs(s[k])) k += 1
    if (k < gtIdx && s[k] == '/') k += 1
    return k == gtIdx
}
private fun isAutoLinkRange(s: String, start: Int, end: Int): Boolean {
    val len = end - start
    val schemeLen = when {
        len > 8 && s.regionMatches(start, "https://", 0, 8, ignoreCase = true) -> 8
        len > 7 && s.regionMatches(start, "http://", 0, 7, ignoreCase = true) -> 7
        len > 7 && s.regionMatches(start, "mailto:", 0, 7, ignoreCase = true) -> 7
        len > 7 && s.regionMatches(start, "file://", 0, 7, ignoreCase = true) -> 7
        else -> return false
    }
    var k = start + schemeLen
    while (k < end) {
        val c = s[k]
        if (c == '>' || isInlineRegexWs(c)) return false
        k += 1
    }
    return true
}
private fun isBareUrlPrecedingChar(ch: Char): Boolean = when (ch) {
    '(', '[', ':', '：', '，', '。', '、', '；', '！', '？', '（', '「', '『', '【', '《' -> true // i18n:allow-cjk
    else -> false
}
private fun isEscapableChar(ch: Char): Boolean = when (ch) {
    '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '|', '>', '~', '$' -> true
    else -> false
}
private fun isTrailingUrlPunct(ch: Char): Boolean = when (ch) {
    '.', ',', ';', ':', '!', '?', '。', '，', '；', '：', '！', '？', '、', '）', '】', '」', '』', '》', '"', '\'' -> true // i18n:allow-cjk
    else -> false
}
private data class InlineCacheKey(val lang: String, val dark: Boolean, val colorValue: ULong, val src: String)
private const val INLINE_CACHE_MAX = 512; private val inlineMarkdownCache = object : LinkedHashMap<InlineCacheKey, AnnotatedString>(INLINE_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<InlineCacheKey, AnnotatedString>?): Boolean = size > INLINE_CACHE_MAX }
internal fun clearInlineMarkdownCache() { synchronized(inlineMarkdownCache) { inlineMarkdownCache.clear() } }
private val BOLD_SPAN = SpanStyle(fontWeight = FontWeight.Bold)
private val ITALIC_SPAN = SpanStyle(fontStyle = FontStyle.Italic)
private val BOLD_ITALIC_SPAN = SpanStyle(fontWeight = FontWeight.Bold, fontStyle = FontStyle.Italic)
private val UNDERLINE_SPAN = SpanStyle(textDecoration = TextDecoration.Underline)
private val SUP_SPAN = SpanStyle(fontSize = PebbleFont.caption, baselineShift = BaselineShift(0.35f))
private val SUB_SPAN = SpanStyle(fontSize = PebbleFont.caption, baselineShift = BaselineShift(-0.22f))
private fun isWordChar(ch: Char): Boolean = ch.isLetterOrDigit() || ch == '_'
internal fun hasInlineMarkdownTrigger(src: String): Boolean {
    val n = src.length
    var i = 0
    while (i < n) {
        when (src[i]) {
            '\\', '`', '<', '[', '$', '*', '_', '~' -> return true
            ':' -> if (i >= 4 && i + 2 < n && src[i + 1] == '/' && src[i + 2] == '/') return true
        }
        i += 1
    }
    return false
}
private fun isPureNumber(src: String, start: Int, end: Int): Boolean {
    if (start >= end) return false
    var i = start
    if (src[i] !in '0'..'9') return false
    while (i < end && src[i] in '0'..'9') i += 1
    if (i == end) return true
    val sep = src[i]
    if (sep != '.' && sep != ',') return false
    i += 1
    if (i >= end) return false
    while (i < end) {
        if (src[i] !in '0'..'9') return false
        i += 1
    }
    return true
}
private fun firstNonWhitespaceToken(src: String, start: Int, end: Int): String {
    var s = start
    while (s < end && src[s].isWhitespace()) s += 1
    var e = s
    while (e < end && !src[e].isWhitespace()) e += 1
    return if (s < e) src.substring(s, e) else ""
}
private fun findCharRun(src: String, from: Int, limit: Int, ch: Char, count: Int): Int {
    val maxStart = limit - count
    if (from > maxStart) return -1
    if (count == 1) {
        val idx = src.indexOf(ch, from)
        return if (idx >= 0 && idx <= maxStart) idx else -1
    }
    var i = src.indexOf(ch, from)
    while (i >= 0 && i <= maxStart) {
        var ok = true
        for (k in 1 until count) { if (src[i + k] != ch) { ok = false; break } }
        if (ok) return i
        i = src.indexOf(ch, i + 1)
    }
    return -1
}
private fun findSingleCharOrLineStop(src: String, from: Int, limit: Int, target: Char): Int {
    var i = from
    while (i < limit) {
        val c = src[i]
        if (c == '\\' && i + 1 < limit) { i += 2; continue }
        if (c == '\n') return -(i + 2)
        if (c == target) return i
        i += 1
    }
    return -(limit + 1)
}
private fun findMatchingParen(src: String, openIdx: Int, limit: Int): Int {
    var depth = 0
    var i = openIdx
    var sawClose = false
    while (i < limit) {
        val c = src[i]
        if (c == '\\' && i + 1 < limit) { i += 2; continue }
        if (c == '\n') return if (sawClose) -1 else -(i + 2)
        if (c == '(') {
            depth += 1
        } else if (c == ')') {
            sawClose = true
            depth -= 1
            if (depth == 0) return i
        }
        i += 1
    }
    return if (sawClose) -1 else -(limit + 1)
}
private fun computeUnmatchedParens(src: String, start: Int, stopExclusive: Int): java.util.BitSet {
    val len = stopExclusive - start
    val unmatched = java.util.BitSet(len)
    var stack = IntArray(minOf(len, 256))
    var sp = 0
    var i = start
    while (i < stopExclusive) {
        val c = src[i]
        if (c == '\\' && i + 1 < stopExclusive) { i += 2; continue }
        if (c == '(') {
            if (sp == stack.size) stack = stack.copyOf(stack.size * 2)
            stack[sp++] = i
        } else if (c == ')') {
            if (sp > 0) sp -= 1
        }
        i += 1
    }
    for (k in 0 until sp) {
        unmatched.set(stack[k] - start)
    }
    return unmatched
}
private fun findClosingDelim(src: String, from: Int, limit: Int, delim: Char, count: Int, checkWord: Boolean): Int {
    var i = from
    val maxStart = limit - count
    var minMissingTickRun = Int.MAX_VALUE
    while (i <= maxStart) {
        val c = src[i]
        if (c == '\\' && i + 1 < limit) { i += 2; continue }
        if (c == '`') {
            var ticks = 1
            while (i + ticks < limit && src[i + ticks] == '`') ticks += 1
            if (ticks < minMissingTickRun) {
                val end = findCharRun(src, i + ticks, limit, '`', ticks)
                if (end >= 0) { i = end + ticks; continue }
                minMissingTickRun = ticks
            }
        }
        if (c == delim) {
            var ok = true
            for (k in 1 until count) { if (src[i + k] != delim) { ok = false; break } }
            if (ok && i > 0 && !src[i - 1].isWhitespace()) {
                if (!checkWord || i + count >= limit || !isWordChar(src[i + count])) return i
            }
        }
        i += 1
    }
    return -1
}
internal fun trailingUrlEnd(url: String, start: Int, fullEnd: Int): Int {
    var end = fullEnd
    var parenBalance = Int.MIN_VALUE
    while (end > start) {
        val last = url[end - 1]
        if (isTrailingUrlPunct(last)) {
            end -= 1
        } else if (last == ')') {
            if (parenBalance == Int.MIN_VALUE) {
                var bal = 0
                for (k in start until end) {
                    val c = url[k]
                    if (c == ')') bal += 1 else if (c == '(') bal -= 1
                }
                parenBalance = bal
            }
            if (parenBalance > 0) {
                end -= 1
                parenBalance -= 1
            } else {
                break
            }
        } else {
            break
        }
    }
    return end
}
internal fun splitTrailingPunct(url: String): Pair<String, String> {
    val end = trailingUrlEnd(url, 0, url.length)
    if (end == url.length) return url to ""
    return url.substring(0, end) to url.substring(end)
}
internal fun isSafeUrl(url: String): Boolean { return WorkspaceLinkResolver.classifyHref(url, allowMailto = true) != MarkdownHrefKind.UNSAFE }
internal fun buildInlineMarkdown(
    src: String,
    p: PebblePalette,
    baseColor: Color,
    depth: Int = 0,
    useCache: Boolean = true,
    alreadySanitized: Boolean = false,
): AnnotatedString {
    if (src.isEmpty()) return AnnotatedString("")
    val cacheKey = if (useCache && depth == 0) InlineCacheKey(L.lang, p.dark, baseColor.value, src) else null
    if (cacheKey != null) { synchronized(inlineMarkdownCache) { inlineMarkdownCache[cacheKey]?.let { return it } } }
    if (!hasInlineMarkdownTrigger(src)) {
        val fast = AnnotatedString(src, listOf(AnnotatedString.Range(SpanStyle(color = baseColor), 0, src.length)))
        if (cacheKey != null) { synchronized(inlineMarkdownCache) { inlineMarkdownCache[cacheKey] = fast } }
        return fast
    }
    val cleaned = if (depth == 0 && !alreadySanitized) MarkdownParser.sanitizeHtml(src) else src
    if (cleaned.isEmpty()) return AnnotatedString("")
    if (depth > 8) { return AnnotatedString(cleaned, listOf(AnnotatedString.Range(SpanStyle(color = baseColor), 0, cleaned.length))) }
    val built = buildAnnotatedString {
        appendInlineMarkdown(cleaned, 0, cleaned.length, p, baseColor, depth)
    }
    if (cacheKey != null) { synchronized(inlineMarkdownCache) { inlineMarkdownCache[cacheKey] = built } }
    return built
}
private const val UNCLOSED_STAR3 = 1 shl 0
private const val UNCLOSED_UNDER3 = 1 shl 1
private const val UNCLOSED_STAR2 = 1 shl 2
private const val UNCLOSED_UNDER2 = 1 shl 3
private const val UNCLOSED_TILDE2 = 1 shl 4
private const val UNCLOSED_STAR1 = 1 shl 5
private const val UNCLOSED_UNDER1 = 1 shl 6
private const val UNCLOSED_TICK1 = 1 shl 7
private const val UNCLOSED_TICK2 = 1 shl 8
private const val UNCLOSED_INLINE_MATH = 1 shl 9
private fun AnnotatedString.Builder.appendInlineMarkdown(
    cleaned: String,
    start: Int,
    end: Int,
    p: PebblePalette,
    baseColor: Color,
    depth: Int,
    sharedBaseSpan: SpanStyle? = null,
) {
    if (start >= end) return
    val baseSpan = sharedBaseSpan ?: SpanStyle(color = baseColor)
    if (depth > 8) {
        withStyle(baseSpan) { append(cleaned, start, end) }
        return
    }
    var i = start
    val plainBuf = StringBuilder(minOf(end - start, 256))
    var unclosedMask = 0
    var unclosedHtmlMask = 0
    var minMissingTickRun = Int.MAX_VALUE
    var noCloseBracketBefore = -1
    var cachedCloseBracketFrom = -1
    var cachedCloseBracketIdx = -1
    var noCloseParenBefore = -1
    var noCloseDollarBefore = -1
    var noCloseInlineMathBefore = -1
    var noGtFrom = -1
    var cachedGtFrom = -1
    var cachedGtIdx = -1
    var unmatchedParenBase = -1
    var unmatchedParenLimit = -1
    var unmatchedParens: java.util.BitSet? = null
    fun findCloseBracket(afterB: Int): Int {
        if (afterB in cachedCloseBracketFrom..cachedCloseBracketIdx) {
            return cachedCloseBracketIdx
        }
        val closeB = findSingleCharOrLineStop(cleaned, afterB, end, ']')
        if (closeB >= 0) {
            cachedCloseBracketFrom = afterB
            cachedCloseBracketIdx = closeB
        } else {
            noCloseBracketBefore = -(closeB + 1)
        }
        return closeB
    }
    fun matchParen(openP: Int): Int {
        val cache = unmatchedParens
        if (cache != null && openP in unmatchedParenBase until unmatchedParenLimit && cache.get(openP - unmatchedParenBase)) {
            return -1
        }
        val closeP = findMatchingParen(cleaned, openP, end)
        if (closeP == -1) {
            val nlIdx = cleaned.indexOf('\n', openP)
            val stop = if (nlIdx in 0 until end) nlIdx else end
            if (stop - openP >= 32) {
                unmatchedParenBase = openP
                unmatchedParenLimit = stop
                unmatchedParens = computeUnmatchedParens(cleaned, openP, stop)
            }
        } else if (closeP < -1) {
            noCloseParenBefore = -(closeP + 1)
        }
        return closeP
    }
    val codeBg = p.text.copy(alpha = if (p.dark) 0.08f else 0.06f)
    var cachedMathPadSpan: SpanStyle? = null
    fun mathPadSpan(): SpanStyle = cachedMathPadSpan ?: SpanStyle(background = p.s1).also { cachedMathPadSpan = it }
    var cachedCodeSpan: SpanStyle? = null
    fun codeSpan(): SpanStyle = cachedCodeSpan ?: SpanStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary, background = codeBg, color = baseColor).also { cachedCodeSpan = it }
    var cachedLinkStyles: TextLinkStyles? = null
    fun linkStyles(): TextLinkStyles = cachedLinkStyles ?: TextLinkStyles(style = SpanStyle(color = p.accent, textDecoration = TextDecoration.Underline)).also { cachedLinkStyles = it }
    var cachedMediumLinkStyles: TextLinkStyles? = null
    fun mediumLinkStyles(): TextLinkStyles = cachedMediumLinkStyles ?: TextLinkStyles(style = SpanStyle(color = p.accent, textDecoration = TextDecoration.Underline, fontWeight = FontWeight.Medium)).also { cachedMediumLinkStyles = it }
    var cachedStrikeSpan: SpanStyle? = null
    fun strikeSpan(): SpanStyle = cachedStrikeSpan ?: SpanStyle(textDecoration = TextDecoration.LineThrough, color = p.text2).also { cachedStrikeSpan = it }
    var cachedMarkSpan: SpanStyle? = null
    fun markSpan(): SpanStyle = cachedMarkSpan ?: SpanStyle(background = p.s2).also { cachedMarkSpan = it }
    var cachedFootnoteSpan: SpanStyle? = null
    fun footnoteSpan(): SpanStyle = cachedFootnoteSpan ?: SpanStyle(fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, color = p.text2, baselineShift = BaselineShift(0.35f)).also { cachedFootnoteSpan = it }
    fun flushPlain() {
        if (plainBuf.isNotEmpty()) {
            withStyle(baseSpan) { append(plainBuf) }
            plainBuf.setLength(0)
        }
    }
    fun appendStyledRange(subStart: Int, subEnd: Int, style: SpanStyle) {
        val childColor = style.color.takeIf { it != Color.Unspecified } ?: baseColor
        withStyle(style) { appendInlineMarkdown(cleaned, subStart, subEnd, p, childColor, depth + 1, if (childColor == baseColor) baseSpan else null) }
    }
    while (i < end) {
        val ch = cleaned[i]
        if (ch == '\\' && i + 1 < end && cleaned[i + 1] == '(') {
            if ((unclosedMask and UNCLOSED_INLINE_MATH) == 0 && (noCloseInlineMathBefore < 0 || i >= noCloseInlineMathBefore)) {
                val closeIdx = cleaned.indexOf("\\)", i + 2)
                if (closeIdx < 0 || closeIdx >= end) {
                    unclosedMask = unclosedMask or UNCLOSED_INLINE_MATH
                } else if (closeIdx >= i + 3) {
                    val nlIdx = cleaned.indexOf('\n', i + 2)
                    if (nlIdx in 0 until closeIdx) {
                        noCloseInlineMathBefore = nlIdx + 1
                    } else {
                        flushPlain()
                        val expr = cleaned.substring(i + 2, closeIdx)
                        withStyle(mathPadSpan()) { append(" ") }
                        append(renderMathAnnotated(expr, baseColor, PebbleFont.body.value, bgColor = p.s1))
                        withStyle(mathPadSpan()) { append(" ") }
                        i = closeIdx + 2
                        continue
                    }
                }
            }
        }
        if (ch == '\\' && i + 1 < end && isEscapableChar(cleaned[i + 1])) { plainBuf.append(cleaned[i + 1]); i += 2; continue }
        if (ch == '`') {
            var ticks = 1
            while (i + ticks < end && cleaned[i + ticks] == '`') ticks += 1
            val tickBit = when (ticks) { 1 -> UNCLOSED_TICK1; 2 -> UNCLOSED_TICK2; else -> 0 }
            val knownMissing = (tickBit != 0 && (unclosedMask and tickBit) != 0) || ticks >= minMissingTickRun
            val closeEnd = if (knownMissing) -1 else findCharRun(cleaned, i + ticks, end, '`', ticks)
            if (closeEnd >= 0) {
                flushPlain()
                var cs = i + ticks
                var ce = closeEnd
                if (ticks >= 2 && ce - cs >= 2 && cleaned[cs] == ' ' && cleaned[ce - 1] == ' ') {
                    var allBlank = true
                    for (k in cs until ce) { if (!cleaned[k].isWhitespace()) { allBlank = false; break } }
                    if (!allBlank) { cs += 1; ce -= 1 }
                }
                withStyle(codeSpan()) {
                    append('\u2009')
                    append(cleaned, cs, ce)
                    append('\u2009')
                }
                i = closeEnd + ticks
                continue
            } else {
                if (tickBit != 0) unclosedMask = unclosedMask or tickBit
                if (ticks < minMissingTickRun) minMissingTickRun = ticks
            }
        }
        if (ch == '<' && i + 2 < end) {
            val c1 = cleaned[i + 1]
            val c1Lower = if (c1 in 'A'..'Z') (c1.code + 32).toChar() else c1
            if (c1Lower in 'a'..'z') {
                val gtLimit = minOf(end, i + 514)
                val gtIdx = if (noGtFrom >= 0 && i + 2 >= noGtFrom) {
                    -1
                } else {
                    val rawGt = if (i + 2 in cachedGtFrom..cachedGtIdx) {
                        cachedGtIdx
                    } else {
                        cleaned.indexOf('>', i + 2).also {
                            if (it < 0) {
                                noGtFrom = i + 2
                            } else {
                                cachedGtFrom = i + 2
                                cachedGtIdx = it
                            }
                        }
                    }
                    if (rawGt in 0 until gtLimit) rawGt else -1
                }
                if (gtIdx in 0 until end) {
                    if (c1Lower == 'b' && (cleaned[i + 2] == 'r' || cleaned[i + 2] == 'R')) {
                        if (matchBrTagEnd(cleaned, i, gtIdx)) { plainBuf.append('\n'); i = gtIdx + 1; continue }
                    }
                    if (c1Lower == 'a' && isInlineRegexWs(cleaned[i + 2])) {
                        val aBit = 1 shl 0
                        if ((unclosedHtmlMask and aBit) == 0) {
                            val href = extractSafeAnchorHref(cleaned, i, gtIdx)
                            if (href != null) {
                                val closeLt = findClosingInlineTag(cleaned, gtIdx + 1, end, "a")
                                if (closeLt >= 0) {
                                    flushPlain()
                                    if (isSafeUrl(href)) {
                                        withLink(LinkAnnotation.Url(url = href, styles = mediumLinkStyles())) {
                                            appendInlineMarkdown(cleaned, gtIdx + 1, closeLt, p, p.accent, depth + 1)
                                        }
                                    } else {
                                        appendInlineMarkdown(cleaned, gtIdx + 1, closeLt, p, baseColor, depth + 1)
                                    }
                                    i = closeLt + 4
                                    continue
                                } else {
                                    unclosedHtmlMask = unclosedHtmlMask or aBit
                                }
                            }
                        }
                    }
                    if (c1Lower == 's' || c1Lower == 'u' || c1Lower == 'd' || c1Lower == 'b' || c1Lower == 'i' || c1Lower == 'e' || c1Lower == 'c' || c1Lower == 'k' || c1Lower == 'm') {
                        val tag = matchSafeInlineTagName(cleaned, i + 1, gtIdx)
                        if (tag != null) {
                            val tagBit = when (tag) {
                                "b" -> 1 shl 1
                                "strong" -> 1 shl 2
                                "i" -> 1 shl 3
                                "em" -> 1 shl 4
                                "s" -> 1 shl 5
                                "del" -> 1 shl 6
                                "u" -> 1 shl 7
                                "code" -> 1 shl 8
                                "kbd" -> 1 shl 9
                                "sup" -> 1 shl 10
                                "sub" -> 1 shl 11
                                "mark" -> 1 shl 12
                                else -> 0
                            }
                            if (tagBit == 0 || (unclosedHtmlMask and tagBit) == 0) {
                                val closeLt = findClosingInlineTag(cleaned, gtIdx + 1, end, tag)
                                if (closeLt >= 0) {
                                    val innerStart = gtIdx + 1
                                    flushPlain()
                                    when (tag) {
                                        "code", "kbd" -> withStyle(codeSpan()) { append('\u2009'); append(cleaned, innerStart, closeLt); append('\u2009') }
                                        "sup" -> appendStyledRange(innerStart, closeLt, SUP_SPAN)
                                        "sub" -> appendStyledRange(innerStart, closeLt, SUB_SPAN)
                                        "mark" -> appendStyledRange(innerStart, closeLt, markSpan())
                                        "b", "strong" -> appendStyledRange(innerStart, closeLt, BOLD_SPAN)
                                        "i", "em" -> appendStyledRange(innerStart, closeLt, ITALIC_SPAN)
                                        "s", "del" -> appendStyledRange(innerStart, closeLt, strikeSpan())
                                        "u" -> appendStyledRange(innerStart, closeLt, UNDERLINE_SPAN)
                                    }
                                    i = closeLt + tag.length + 3
                                    continue
                                } else if (tagBit != 0) {
                                    unclosedHtmlMask = unclosedHtmlMask or tagBit
                                }
                            }
                        }
                    }
                    if ((c1Lower == 'h' || c1Lower == 'm' || c1Lower == 'f') && gtIdx - i >= 8) {
                        if (isAutoLinkRange(cleaned, i + 1, gtIdx)) {
                            val urlStr = cleaned.substring(i + 1, gtIdx)
                            flushPlain()
                            withLink(LinkAnnotation.Url(url = urlStr, styles = linkStyles())) { append(urlStr) }
                            i = gtIdx + 1
                            continue
                        }
                    }
                }
            }
        }
        if (ch == '!' && i + 1 < end && cleaned[i + 1] == '[') {
            val afterB = i + 2
            if (noCloseBracketBefore < 0 || afterB >= noCloseBracketBefore) {
                val closeB = findCloseBracket(afterB)
                if (closeB >= 0) {
                    val openP = closeB + 1
                    if (openP < end && cleaned[openP] == '(' && (noCloseParenBefore < 0 || openP >= noCloseParenBefore)) {
                        val closeP = matchParen(openP)
                        if (closeP >= 0) {
                            val alt = cleaned.substring(afterB, closeB).trim()
                            val urlStr = firstNonWhitespaceToken(cleaned, closeB + 2, closeP)
                            flushPlain()
                            val label = if (alt.isEmpty()) L.t("mdImageFallback") else L.t("mdImageFallbackAlt", mapOf("alt" to alt))
                            if (isSafeMarkdownImageUrl(urlStr)) {
                                withLink(LinkAnnotation.Url(url = makeMarkdownImagePreviewUri(urlStr, alt), styles = linkStyles())) { append(label) }
                            } else {
                                withStyle(SpanStyle(color = p.text2, background = p.s1)) { append(label) }
                            }
                            i = closeP + 1
                            continue
                        }
                    }
                }
            }
        }
        if (ch == '[' && i + 1 < end && cleaned[i + 1] == '^') {
            val idStart = i + 2
            val idLimit = minOf(end, idStart + 126)
            var closeB = -1
            var j = idStart
            while (j < idLimit) {
                val jc = cleaned[j]
                if (jc == '\n') break
                if (jc == ']') { closeB = j; break }
                j += 1
            }
            if (closeB > idStart && closeB < end && (closeB + 1 >= cleaned.length || cleaned[closeB + 1] != ':')) {
                flushPlain()
                withStyle(footnoteSpan()) {
                    append('[')
                    append(cleaned, idStart, closeB)
                    append(']')
                }
                i = closeB + 1
                continue
            }
        }
        if (ch == '[') {
            val afterB = i + 1
            if (noCloseBracketBefore < 0 || afterB >= noCloseBracketBefore) {
                val closeB = findCloseBracket(afterB)
                if (closeB >= 0) {
                    val openP = closeB + 1
                    if (openP < end && cleaned[openP] == '(' && (noCloseParenBefore < 0 || openP >= noCloseParenBefore)) {
                        val closeP = matchParen(openP)
                        if (closeP >= 0) {
                            val urlStr = WorkspaceLinkResolver.parseLinkTarget(cleaned.substring(closeB + 2, closeP))
                            if (isSafeUrl(urlStr)) {
                                flushPlain()
                                withLink(LinkAnnotation.Url(url = urlStr, styles = mediumLinkStyles())) {
                                    appendInlineMarkdown(cleaned, afterB, closeB, p, p.accent, depth + 1)
                                }
                                i = closeP + 1
                                continue
                            }
                        }
                    }
                }
            }
        }
        if (ch == '$' && (i == start || cleaned[i - 1] != '$') && i + 1 < end && cleaned[i + 1] != '$' && !cleaned[i + 1].isWhitespace() && (noCloseDollarBefore < 0 || i >= noCloseDollarBefore)) {
            var closeDollar = -1
            var sawDollar = false
            var j = i + 1
            while (j < end) {
                if (cleaned[j] == '\\' && j + 1 < end) { j += 2; continue }
                if (cleaned[j] == '\n') break
                if (cleaned[j] == '$') {
                    sawDollar = true
                    if (j > i + 1 && !cleaned[j - 1].isWhitespace() && !(j + 1 < end && cleaned[j + 1].isDigit())) { closeDollar = j }
                    break
                }
                j += 1
            }
            if (!sawDollar) {
                noCloseDollarBefore = j + 1
            } else if (closeDollar >= 0 && !isPureNumber(cleaned, i + 1, closeDollar)) {
                flushPlain()
                val expr = cleaned.substring(i + 1, closeDollar)
                withStyle(mathPadSpan()) { append(" ") }
                append(renderMathAnnotated(expr, baseColor, PebbleFont.body.value, bgColor = p.s1))
                withStyle(mathPadSpan()) { append(" ") }
                i = closeDollar + 1
                continue
            }
        }
        if (i + 3 < end && ((ch == '*' && cleaned[i + 1] == '*' && cleaned[i + 2] == '*') || (ch == '_' && cleaned[i + 1] == '_' && cleaned[i + 2] == '_')) && !cleaned[i + 3].isWhitespace()) {
            val isUnder = ch == '_'
            val bit = if (isUnder) UNCLOSED_UNDER3 else UNCLOSED_STAR3
            if ((unclosedMask and bit) == 0 && (!isUnder || i <= start || !isWordChar(cleaned[i - 1]))) {
                val closeEnd = findClosingDelim(cleaned, i + 3, end, ch, 3, isUnder)
                if (closeEnd >= 0) {
                    flushPlain()
                    appendStyledRange(i + 3, closeEnd, BOLD_ITALIC_SPAN)
                    i = closeEnd + 3
                    continue
                } else {
                    unclosedMask = unclosedMask or bit
                }
            }
        }
        if (i + 2 < end && ((ch == '*' && cleaned[i + 1] == '*') || (ch == '_' && cleaned[i + 1] == '_')) && !cleaned[i + 2].isWhitespace()) {
            val isUnder = ch == '_'
            val bit = if (isUnder) UNCLOSED_UNDER2 else UNCLOSED_STAR2
            if ((unclosedMask and bit) == 0 && (!isUnder || i <= start || !isWordChar(cleaned[i - 1]))) {
                val closeEnd = findClosingDelim(cleaned, i + 2, end, ch, 2, isUnder)
                if (closeEnd >= 0) {
                    flushPlain()
                    appendStyledRange(i + 2, closeEnd, BOLD_SPAN)
                    i = closeEnd + 2
                    continue
                } else {
                    unclosedMask = unclosedMask or bit
                }
            }
        }
        if (i + 2 < end && ch == '~' && cleaned[i + 1] == '~' && !cleaned[i + 2].isWhitespace()) {
            if ((unclosedMask and UNCLOSED_TILDE2) == 0) {
                val closeEnd = findClosingDelim(cleaned, i + 2, end, '~', 2, false)
                if (closeEnd >= 0) {
                    flushPlain()
                    appendStyledRange(i + 2, closeEnd, strikeSpan())
                    i = closeEnd + 2
                    continue
                } else {
                    unclosedMask = unclosedMask or UNCLOSED_TILDE2
                }
            }
        }
        if ((ch == '*' || ch == '_') && i + 1 < end && !cleaned[i + 1].isWhitespace() && cleaned[i + 1] != ch) {
            val isUnder = ch == '_'
            val bit = if (isUnder) UNCLOSED_UNDER1 else UNCLOSED_STAR1
            if ((unclosedMask and bit) == 0 && (!isUnder || i <= start || !isWordChar(cleaned[i - 1]))) {
                val closeEnd = findClosingDelim(cleaned, i + 1, end, ch, 1, isUnder)
                if (closeEnd >= 0) {
                    flushPlain()
                    appendStyledRange(i + 1, closeEnd, ITALIC_SPAN)
                    i = closeEnd + 1
                    continue
                } else {
                    unclosedMask = unclosedMask or bit
                }
            }
        }
        if (ch == 'h' && i + 7 < end && (i == start || cleaned[i - 1].isWhitespace() || isBareUrlPrecedingChar(cleaned[i - 1])) && (cleaned.startsWith("https://", i) || cleaned.startsWith("http://", i))) {
            var urlEnd = i + if (cleaned[i + 4] == 's') 8 else 7
            while (urlEnd < end && !cleaned[urlEnd].isWhitespace() && cleaned[urlEnd] != '<') urlEnd += 1
            if (urlEnd > i + 7) {
                val cleanEnd = trailingUrlEnd(cleaned, i, urlEnd)
                if (cleanEnd - i > 8) {
                    val cleanUrl = cleaned.substring(i, cleanEnd)
                    flushPlain()
                    withLink(LinkAnnotation.Url(url = cleanUrl, styles = linkStyles())) { append(cleanUrl) }
                    if (cleanEnd < urlEnd) plainBuf.append(cleaned, cleanEnd, urlEnd)
                    i = urlEnd
                    continue
                }
            }
        }
        plainBuf.append(ch)
        i += 1
    }
    flushPlain()
}
