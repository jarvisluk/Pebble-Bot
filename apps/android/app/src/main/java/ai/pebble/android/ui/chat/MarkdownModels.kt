package ai.pebble.android.ui.chat
import androidx.compose.runtime.Immutable; import androidx.compose.ui.Alignment; import androidx.compose.ui.text.style.TextAlign; import ai.pebble.android.i18n.L
enum class TableAlign {
    LEFT, CENTER, RIGHT;
    fun textAlign(): TextAlign = when (this) { LEFT -> TextAlign.Start; CENTER -> TextAlign.Center; RIGHT -> TextAlign.End }
    fun boxAlign(): Alignment = when (this) { LEFT -> Alignment.CenterStart; CENTER -> Alignment.Center; RIGHT -> Alignment.CenterEnd }
}
@Immutable data class MarkdownListItem(val marker: String, val task: Boolean, val checked: Boolean, val indent: Int, val text: String)
@Immutable sealed interface MarkdownBlock {
    @Immutable data class Code(val lang: String, val body: String) : MarkdownBlock
    @Immutable data class Math(val expr: String) : MarkdownBlock
    @Immutable data class Details(val summary: String, val isOpen: Boolean, val body: List<MarkdownBlock>) : MarkdownBlock
    @Immutable data class Heading(val level: Int, val text: String) : MarkdownBlock
    @Immutable data object Rule : MarkdownBlock
    @Immutable data class Quote(val level: Int, val text: String) : MarkdownBlock
    @Immutable data class Table(val headers: List<String>, val aligns: List<TableAlign>, val rows: List<List<String>>) : MarkdownBlock
    @Immutable data class ListBlock(val items: List<MarkdownListItem>) : MarkdownBlock
    @Immutable data class Footnote(val id: String, val text: String) : MarkdownBlock
    @Immutable data class ImageBlock(val alt: String, val url: String) : MarkdownBlock
    @Immutable data class Para(val text: String) : MarkdownBlock
}
object MarkdownParser {
    private const val PARSE_CACHE_MAX = 256; private val parseCache = object : LinkedHashMap<String, List<MarkdownBlock>>(PARSE_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, List<MarkdownBlock>>?): Boolean = size > PARSE_CACHE_MAX }
    fun clearCache() {
        synchronized(parseCache) { parseCache.clear() }
        synchronized(streamCache) { lastStreamFullRaw = ""; lastStreamFullBlocks = emptyList() }
    }
    private fun isMdRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
    internal fun matchDetailsOpenEnd(s: String, start: Int, end: Int): Int {
        if (end - start < 9 || !s.regionMatches(start, "<details", 0, 8, ignoreCase = true)) return -1
        var p = start + 8
        val ws1Start = p
        while (p < end && isMdRegexWs(s[p])) p += 1
        if (p > ws1Start && p + 4 <= end && s.regionMatches(p, "open", 0, 4, ignoreCase = true)) {
            p += 4
            while (p < end && isMdRegexWs(s[p])) p += 1
        }
        return if (p < end && s[p] == '>') p + 1 else -1
    }
    internal fun hasDetailsOpenAttr(s: String, start: Int, openEnd: Int): Boolean {
        for (k in start + 8 until openEnd - 1) {
            val c = s[k]
            if (c == 'o' || c == 'O') return true
        }
        return false
    }
    internal fun indexOfTagIgnoreCase(s: String, needle: String, start: Int, end: Int): Int {
        val nLen = needle.length
        if (end - start < nLen) return -1
        val limit = end - nLen
        val c0 = needle[0]
        var i = s.indexOf(c0, start)
        while (i >= 0 && i <= limit) {
            if (s.regionMatches(i, needle, 0, nLen, ignoreCase = true)) return i
            i = s.indexOf(c0, i + 1)
        }
        return -1
    }
    internal fun lastIndexOfTagIgnoreCase(s: String, needle: String, start: Int, end: Int): Int {
        val nLen = needle.length
        if (end - start < nLen) return -1
        val c0 = needle[0]
        var i = s.lastIndexOf(c0, end - nLen)
        while (i >= start) {
            if (s.regionMatches(i, needle, 0, nLen, ignoreCase = true)) return i
            i = s.lastIndexOf(c0, i - 1)
        }
        return -1
    }
    private data class StreamParseEntry(
        val prefix: String,
        val blocks: List<MarkdownBlock>,
        val lastChar: Char,
        val firstChar: Char,
        val hasCrLf: Boolean,
        val hasUnsafeTag: Boolean,
    )
    private const val STREAM_CACHE_MAX = 16; private val streamCache = ArrayList<StreamParseEntry>(STREAM_CACHE_MAX)
    private var lastStreamFullRaw: String = ""
    private var lastStreamFullBlocks: List<MarkdownBlock> = emptyList()
    private fun isWordChar(ch: Char): Boolean = (ch in 'a'..'z') || (ch in 'A'..'Z') || (ch in '0'..'9') || ch == '_'
    private fun matchUnsafeTagLen(src: String, p: Int, n: Int): Int {
        if (p + 5 > n) return 0
        val c0 = src[p]
        val tagLen = when (if (c0 in 'A'..'Z') (c0.code + 32).toChar() else c0) {
            's' -> when {
                p + 6 <= n && src.regionMatches(p, "script", 0, 6, ignoreCase = true) -> 6
                src.regionMatches(p, "style", 0, 5, ignoreCase = true) -> 5
                else -> 0
            }
            'i' -> if (p + 6 <= n && src.regionMatches(p, "iframe", 0, 6, ignoreCase = true)) 6 else 0
            'o' -> if (p + 6 <= n && src.regionMatches(p, "object", 0, 6, ignoreCase = true)) 6 else 0
            'e' -> if (src.regionMatches(p, "embed", 0, 5, ignoreCase = true)) 5 else 0
            else -> 0
        }
        if (tagLen == 0) return 0
        val after = p + tagLen
        return if (after >= n || !isWordChar(src[after])) tagLen else 0
    }
    private fun unsafeTagBit(src: String, p: Int, tagLen: Int): Int = when (tagLen) {
        5 -> when (if (src[p] in 'A'..'Z') (src[p].code + 32).toChar() else src[p]) {
            's' -> 1 shl 1 // style
            'e' -> 1 shl 4 // embed
            else -> 0
        }
        6 -> when (if (src[p] in 'A'..'Z') (src[p].code + 32).toChar() else src[p]) {
            's' -> 1 shl 0 // script
            'i' -> 1 shl 2 // iframe
            'o' -> 1 shl 3 // object
            else -> 0
        }
        else -> 0
    }
    fun sanitizeHtml(src: String): String {
        val n = src.length
        var i = src.indexOf('<')
        if (i < 0) return src
        var sb: StringBuilder? = null
        var lastCopied = 0
        var unclosedUnsafeMask = 0
        while (i >= 0 && i < n) {
            var p = i + 1
            val isClosing = p < n && src[p] == '/'
            if (isClosing) p += 1
            val tagLen = matchUnsafeTagLen(src, p, n)
            if (tagLen > 0) {
                val gt = src.indexOf('>', p + tagLen)
                if (gt < 0) break
                var stripEnd = gt + 1
                if (!isClosing) {
                    val tagBit = unsafeTagBit(src, p, tagLen)
                    if (tagBit == 0 || (unclosedUnsafeMask and tagBit) == 0) {
                        var foundClose = false
                        var search = gt + 1
                        while (search < n) {
                            val closeLt = src.indexOf("</", search)
                            if (closeLt < 0) break
                            val closeNameStart = closeLt + 2
                            val closeGt = closeNameStart + tagLen
                            if (closeGt < n && src[closeGt] == '>' &&
                                src.regionMatches(closeNameStart, src, p, tagLen, ignoreCase = true)
                            ) {
                                stripEnd = closeGt + 1
                                foundClose = true
                                break
                            }
                            search = closeLt + 2
                        }
                        if (!foundClose && tagBit != 0) {
                            unclosedUnsafeMask = unclosedUnsafeMask or tagBit
                        }
                    }
                }
                val out = sb ?: StringBuilder(n).also { sb = it }
                if (i > lastCopied) out.append(src, lastCopied, i)
                lastCopied = stripEnd
                i = if (stripEnd < n) src.indexOf('<', stripEnd) else -1
                continue
            }
            i = src.indexOf('<', i + 1)
        }
        val out = sb ?: return src
        if (lastCopied < n) out.append(src, lastCopied, n)
        return out.toString()
    }
    private fun hasUnsafeTagFrom(src: String, from: Int): Boolean {
        val n = src.length
        var i = src.indexOf('<', from)
        while (i >= 0 && i < n) {
            var p = i + 1
            if (p < n && src[p] == '/') p += 1
            val tagLen = matchUnsafeTagLen(src, p, n)
            if (tagLen > 0) return src.indexOf('>', p + tagLen) >= 0
            i = src.indexOf('<', i + 1)
        }
        return false
    }
    private fun hasCrLfFrom(s: String, from: Int): Boolean {
        val last = s.length - 1
        var i = s.indexOf('\r', from)
        while (i >= 0 && i < last) {
            if (s[i + 1] == '\n') return true
            i = s.indexOf('\r', i + 1)
        }
        return false
    }
    fun parse(src: String, useCache: Boolean = true): List<MarkdownBlock> {
        if (useCache) {
            synchronized(parseCache) { parseCache[src]?.let { return it } }
            val normalized = if (src.contains("\r\n")) src.replace("\r\n", "\n") else src
            val cleaned = sanitizeHtml(normalized)
            val parsed = parseUncached(cleaned, useCache = true)
            synchronized(parseCache) { parseCache[src] = parsed }
            return parsed
        }
        // Streaming fast path: exact match returns cached blocks in O(1); longest clean prefix match
        // across streamCache skips full-doc CRLF/HTML scans even when multiple streams interleave.
        var fastMatchIdx = -1
        var fastMatch: StreamParseEntry? = null
        if (src.isNotEmpty()) {
            val c0 = src[0]
            synchronized(streamCache) {
                if (src.length == lastStreamFullRaw.length && src == lastStreamFullRaw) {
                    return lastStreamFullBlocks
                }
                var bestLen = -1
                for (i in streamCache.indices) {
                    val e = streamCache[i]
                    val pLen = e.prefix.length
                    if (pLen > bestLen && !e.hasCrLf && !e.hasUnsafeTag &&
                        src.length >= pLen &&
                        e.firstChar == c0 &&
                        src[pLen - 1] == e.lastChar &&
                        src.startsWith(e.prefix)
                    ) {
                        fastMatchIdx = i
                        fastMatch = e
                        bestLen = pLen
                    }
                }
            }
        }
        val matched = fastMatch
        if (matched != null) {
            val baseOffset = matched.prefix.length
            if (!hasCrLfFrom(src, baseOffset) && !hasUnsafeTagFrom(src, baseOffset)) {
                val res = parseStreamingWithMatch(src, fastMatchIdx, matched)
                synchronized(streamCache) { lastStreamFullRaw = src; lastStreamFullBlocks = res }
                return res
            }
        }
        val normalized = if (src.contains("\r\n")) src.replace("\r\n", "\n") else src
        val cleaned = sanitizeHtml(normalized)
        val res = parseStreaming(cleaned, hasCrLf = normalized !== src, hasUnsafeTag = cleaned !== normalized)
        synchronized(streamCache) { lastStreamFullRaw = src; lastStreamFullBlocks = res }
        return res
    }
    private fun findSafeStreamingSplitOffset(cleaned: String, startOffset: Int): Int {
        val n = cleaned.length; var pos = startOffset; var safeSplit = startOffset; var fenceChar = '\u0000'; var fenceLen = 0; var mathCloseDelim: String? = null; var inDetails = false; var detailsCloseIdx = -1
        while (pos < n) {
            val nl = cleaned.indexOf('\n', pos); if (nl == -1) break
            var s = pos; var e = nl
            while (s < e && cleaned[s] <= ' ') s++
            while (e > s && cleaned[e - 1] <= ' ') e--
            val nextPos = nl + 1
            if (fenceLen > 0) {
                if (isFenceCloseRange(cleaned, s, e, fenceChar, fenceLen)) { fenceLen = 0 }
            } else if (mathCloseDelim != null) {
                if (endsWithRange(cleaned, s, e, mathCloseDelim)) { mathCloseDelim = null }
            } else if (inDetails) {
                if (detailsCloseIdx < nextPos) { inDetails = false; detailsCloseIdx = -1 }
            } else if (s == e) {
                safeSplit = nextPos
            } else {
                val c0 = cleaned[s]
                if (c0 == '`' || c0 == '~') {
                    val fLen = countLeadingChar(cleaned, s, e, c0)
                    if (fLen >= 3) { fenceChar = c0; fenceLen = fLen }
                } else if ((c0 == '$' && s + 1 < e && cleaned[s + 1] == '$') || (c0 == '\\' && s + 1 < e && cleaned[s + 1] == '[')) {
                    val closeDelim = if (c0 == '$') "$$" else "\\]"
                    if (!(e - s > 4 && endsWithRange(cleaned, s, e, closeDelim))) { mathCloseDelim = closeDelim }
                } else if (c0 == '<') {
                    val openEnd = matchDetailsOpenEnd(cleaned, s, e)
                    if (openEnd >= 0) {
                        val closeIdx = indexOfTagIgnoreCase(cleaned, "</details>", openEnd, n)
                        if (closeIdx < 0) return safeSplit
                        if (closeIdx >= nextPos) { inDetails = true; detailsCloseIdx = closeIdx }
                    }
                }
            }
            pos = nextPos
        }
        return safeSplit
    }
    private fun countLeadingChar(s: String, start: Int, end: Int, ch: Char): Int { var i = start; while (i < end && s[i] == ch) i++; return i - start }
    private fun isFenceCloseRange(s: String, start: Int, end: Int, ch: Char, minLen: Int): Boolean { if (end - start < minLen) return false; var i = start; while (i < end) { if (s[i] != ch) return false; i++ }; return true }
    private fun endsWithRange(s: String, start: Int, end: Int, suffix: String): Boolean { val len = suffix.length; if (end - start < len) return false; var i = 0; val base = end - len; while (i < len) { if (s[base + i] != suffix[i]) return false; i++ }; return true }
    private fun parseStreaming(cleaned: String, hasCrLf: Boolean = false, hasUnsafeTag: Boolean = false): List<MarkdownBlock> {
        var matchedIdx = -1
        var matchedEntry: StreamParseEntry? = null
        if (cleaned.isNotEmpty()) {
            val c0 = cleaned[0]
            synchronized(streamCache) {
                var bestLen = -1
                for (i in streamCache.indices) {
                    val e = streamCache[i]
                    val pLen = e.prefix.length
                    if (pLen > bestLen && cleaned.length >= pLen && e.firstChar == c0 && cleaned[pLen - 1] == e.lastChar && cleaned.startsWith(e.prefix)) {
                        matchedIdx = i
                        matchedEntry = e
                        bestLen = pLen
                    }
                }
            }
        }
        return parseStreamingWithMatch(cleaned, matchedIdx, matchedEntry, hasCrLf, hasUnsafeTag)
    }
    private fun parseStreamingWithMatch(
        cleaned: String,
        matchedIdx: Int,
        matchedEntry: StreamParseEntry?,
        hasCrLf: Boolean = false,
        hasUnsafeTag: Boolean = false,
    ): List<MarkdownBlock> {
        val baseOffset = matchedEntry?.prefix?.length ?: 0
        val baseBlocks = matchedEntry?.blocks ?: emptyList()
        val nextSplit = findSafeStreamingSplitOffset(cleaned, baseOffset)
        val stableBlocks = if (nextSplit > baseOffset) {
            val delta = cleaned.substring(baseOffset, nextSplit)
            val deltaBlocks = parseUncached(delta, useCache = false)
            val combined = ArrayList<MarkdownBlock>(baseBlocks.size + deltaBlocks.size).apply {
                addAll(baseBlocks)
                addAll(deltaBlocks)
            }
            val newPrefix = cleaned.substring(0, nextSplit)
            val newEntry = StreamParseEntry(
                prefix = newPrefix,
                blocks = combined,
                lastChar = newPrefix[newPrefix.lastIndex],
                firstChar = newPrefix[0],
                hasCrLf = hasCrLf || (matchedEntry?.hasCrLf == true),
                hasUnsafeTag = hasUnsafeTag || (matchedEntry?.hasUnsafeTag == true),
            )
            synchronized(streamCache) {
                val prevPrefix = matchedEntry?.prefix
                if (prevPrefix != null) {
                    streamCache.removeAll { it.prefix == prevPrefix }
                } else if (streamCache.size >= STREAM_CACHE_MAX) {
                    streamCache.removeAt(streamCache.lastIndex)
                }
                streamCache.add(0, newEntry)
            }
            combined
        } else {
            if (matchedIdx > 0 && matchedEntry != null) {
                synchronized(streamCache) {
                    val curIdx = streamCache.indexOfFirst { it.prefix == matchedEntry.prefix }
                    if (curIdx > 0) {
                        val hit = streamCache.removeAt(curIdx)
                        streamCache.add(0, hit)
                    }
                }
            }
            baseBlocks
        }
        if (nextSplit >= cleaned.length) return stableBlocks
        val tail = cleaned.substring(nextSplit)
        if (tail.isEmpty()) return stableBlocks
        val tailBlocks = parseUncached(tail, useCache = false)
        if (stableBlocks.isEmpty()) return tailBlocks
        return ArrayList<MarkdownBlock>(stableBlocks.size + tailBlocks.size).apply {
            addAll(stableBlocks)
            addAll(tailBlocks)
        }
    }
    private fun parseUncached(cleaned: String, useCache: Boolean): List<MarkdownBlock> {
        val n = cleaned.length
        if (n == 0) return emptyList()
        val out = ArrayList<MarkdownBlock>(8)
        var paraStart = -1
        var paraEnd = -1
        val list = ArrayList<MarkdownListItem>(4)
        fun flushPara() {
            if (paraStart >= 0) {
                out.add(MarkdownBlock.Para(cleaned.substring(paraStart, paraEnd)))
                paraStart = -1
                paraEnd = -1
            }
        }
        fun flushList() {
            if (list.isNotEmpty()) {
                out.add(MarkdownBlock.ListBlock(list.toList()))
                list.clear()
            }
        }
        fun trimStartIdx(s: Int, e: Int): Int {
            var p = s
            while (p < e && cleaned[p] <= ' ') p++
            return p
        }
        fun trimEndIdx(s: Int, e: Int): Int {
            var p = e
            while (p > s && cleaned[p - 1] <= ' ') p--
            return p
        }
        fun isFenceCloseRange(ts: Int, te: Int, ch: Char, minLen: Int): Boolean {
            if (te - ts < minLen) return false
            for (k in ts until te) { if (cleaned[k] != ch) return false }
            return true
        }
        fun nextLineEnd(start: Int): Int {
            val nl = cleaned.indexOf('\n', start)
            return if (nl < 0) n else nl
        }
        var pos = 0
        var noDetailsClose = false
        var nextPipeIdx = -2
        while (pos < n) {
            val lineEnd = nextLineEnd(pos)
            val nextPos = if (lineEnd < n) lineEnd + 1 else n
            val ts = trimStartIdx(pos, lineEnd)
            val te = trimEndIdx(ts, lineEnd)
            if (ts == te) {
                flushPara(); flushList(); pos = nextPos; continue
            }
            val c0 = cleaned[ts]
            if (c0 == '`' || c0 == '~') {
                val fence = matchFenceStartRange(cleaned, ts, te)
                if (fence != null) {
                    flushPara(); flushList()
                    val bodyStart = nextPos
                    var bodyEnd = bodyStart
                    var hasBodyLine = false
                    var closed = false
                    var cur = nextPos
                    while (cur < n) {
                        val ce = nextLineEnd(cur)
                        val cNext = if (ce < n) ce + 1 else n
                        val cts = trimStartIdx(cur, ce)
                        val cte = trimEndIdx(cts, ce)
                        if (isFenceCloseRange(cts, cte, fence.first, fence.second)) {
                            cur = cNext
                            closed = true
                            break
                        }
                        bodyEnd = ce
                        hasBodyLine = true
                        cur = cNext
                    }
                    if (!closed && hasBodyLine && cleaned[n - 1] == '\n') {
                        bodyEnd = n
                    }
                    val codeBody = if (hasBodyLine) cleaned.substring(bodyStart, bodyEnd) else ""
                    out.add(MarkdownBlock.Code(fence.third, codeBody))
                    pos = cur
                    continue
                }
            }
            if ((c0 == '$' && te - ts >= 2 && cleaned[ts + 1] == '$') || (c0 == '\\' && te - ts >= 2 && cleaned[ts + 1] == '[')) {
                val closeDelim = if (c0 == '$') "$$" else "\\]"
                flushPara(); flushList()
                if (te - ts > 4 && endsWithRange(cleaned, ts, te, closeDelim)) {
                    val innerS = trimStartIdx(ts + 2, te - 2)
                    val innerE = trimEndIdx(innerS, te - 2)
                    out.add(MarkdownBlock.Math(if (innerS < innerE) cleaned.substring(innerS, innerE) else ""))
                    pos = nextPos
                    continue
                }
                val exprBuf = StringBuilder()
                val firstS = trimStartIdx(ts + 2, te)
                val firstE = trimEndIdx(firstS, te)
                if (firstS < firstE) exprBuf.append(cleaned, firstS, firstE)
                var cur = nextPos
                while (cur < n) {
                    val ce = nextLineEnd(cur)
                    val cNext = if (ce < n) ce + 1 else n
                    val cts = trimStartIdx(cur, ce)
                    val cte = trimEndIdx(cts, ce)
                    if (endsWithRange(cleaned, cts, cte, closeDelim)) {
                        val tailS = trimStartIdx(cts, cte - 2)
                        val tailE = trimEndIdx(tailS, cte - 2)
                        if (tailS < tailE) {
                            if (exprBuf.isNotEmpty()) exprBuf.append('\n')
                            exprBuf.append(cleaned, tailS, tailE)
                        }
                        cur = cNext
                        break
                    }
                    if (exprBuf.isNotEmpty()) exprBuf.append('\n')
                    exprBuf.append(cleaned, cur, ce)
                    cur = cNext
                }
                out.add(MarkdownBlock.Math(exprBuf.toString().trim()))
                pos = cur
                continue
            }
            if (c0 == '<' && !noDetailsClose) {
                val openEnd = matchDetailsOpenEnd(cleaned, ts, te)
                if (openEnd >= 0) {
                    val closeIdx = indexOfTagIgnoreCase(cleaned, "</details>", openEnd, n)
                    if (closeIdx < 0) {
                        noDetailsClose = true
                    } else {
                        val closeLineEnd = nextLineEnd(closeIdx)
                        val closeNextPos = if (closeLineEnd < n) closeLineEnd + 1 else n
                        flushPara(); flushList()
                        val isOpen = hasDetailsOpenAttr(cleaned, ts, openEnd)
                        val afterOpen = if (openEnd < te) cleaned.substring(openEnd, te) else ""
                        var rawBlock = if (closeLineEnd == lineEnd) {
                            afterOpen
                        } else if (afterOpen.isNotEmpty()) {
                            afterOpen + "\n" + cleaned.substring(nextPos, closeLineEnd)
                        } else {
                            cleaned.substring(nextPos, closeLineEnd)
                        }
                        val lastClose = lastIndexOfTagIgnoreCase(rawBlock, "</details>", 0, rawBlock.length)
                        if (lastClose >= 0) { rawBlock = rawBlock.substring(0, lastClose) }
                        rawBlock = rawBlock.trim()
                        var summary = L.t("mdDetails")
                        var bodyText = rawBlock
                        val sumOpen = indexOfTagIgnoreCase(rawBlock, "<summary>", 0, rawBlock.length)
                        if (sumOpen >= 0) {
                            val sumClose = indexOfTagIgnoreCase(rawBlock, "</summary>", sumOpen + 9, rawBlock.length)
                            if (sumClose >= 0) {
                                val inner = rawBlock.substring(sumOpen + 9, sumClose).trim()
                                if (inner.isNotEmpty()) summary = inner
                                bodyText = (rawBlock.substring(0, sumOpen) + rawBlock.substring(sumClose + 10)).trim()
                            }
                        }
                        val innerBlocks = if (bodyText.isEmpty()) emptyList() else if (useCache) parse(bodyText, useCache = true) else parseUncached(bodyText, useCache = false)
                        out.add(MarkdownBlock.Details(summary, isOpen, innerBlocks))
                        pos = closeNextPos
                        continue
                    }
                }
            }
            if (c0 == '#') {
                val heading = parseHeadingRange(cleaned, ts, te)
                if (heading != null) { flushPara(); flushList(); out.add(heading); pos = nextPos; continue }
            }
            if (c0 == '-' || c0 == '*' || c0 == '_' || c0 == '<') {
                if (isRuleRange(cleaned, ts, te, c0)) { flushPara(); flushList(); out.add(MarkdownBlock.Rule); pos = nextPos; continue }
            }
            val hasPipeInLine = if (nextPos < n) {
                if (nextPipeIdx != -1 && nextPipeIdx < ts) {
                    nextPipeIdx = cleaned.indexOf('|', ts)
                }
                nextPipeIdx in ts until te
            } else {
                false
            }
            if (hasPipeInLine) {
                val alignEnd = nextLineEnd(nextPos)
                val alignNext = if (alignEnd < n) alignEnd + 1 else n
                val aligns = parseTableAlignmentsRange(cleaned, nextPos, alignEnd)
                if (aligns != null) {
                    val headers = splitTableCellsRange(cleaned, pos, lineEnd)
                    if (headers.isNotEmpty()) {
                        flushPara(); flushList()
                        val rows = ArrayList<List<String>>(4)
                        var cur = alignNext
                        while (cur < n) {
                            val re = nextLineEnd(cur)
                            val rNext = if (re < n) re + 1 else n
                            val rts = trimStartIdx(cur, re)
                            val rte = trimEndIdx(rts, re)
                            if (rts == rte) break
                            if (nextPipeIdx != -1 && nextPipeIdx < rts) {
                                nextPipeIdx = cleaned.indexOf('|', rts)
                            }
                            if (nextPipeIdx < 0 || nextPipeIdx >= rte) break
                            if (parseTableAlignmentsRange(cleaned, cur, re) != null) break
                            rows.add(splitTableCellsRange(cleaned, cur, re))
                            cur = rNext
                        }
                        out.add(MarkdownBlock.Table(headers, aligns, rows))
                        pos = cur
                        continue
                    }
                }
            }
            if (c0 == '>') {
                flushPara(); flushList()
                var baseLevel = 0
                var firstLine: String? = null
                var qBuf: StringBuilder? = null
                var cur = pos
                while (cur < n) {
                    val qe = nextLineEnd(cur)
                    val qNext = if (qe < n) qe + 1 else n
                    val qts = trimStartIdx(cur, qe)
                    val qte = trimEndIdx(qts, qe)
                    if (qts >= qte || cleaned[qts] != '>') break
                    var lvl = 0
                    var pIdx = qts
                    while (pIdx < qte && cleaned[pIdx] == '>') {
                        lvl += 1
                        pIdx += 1
                        while (pIdx < qte && cleaned[pIdx] <= ' ') pIdx += 1
                    }
                    baseLevel = maxOf(baseLevel, lvl)
                    if (firstLine == null) {
                        firstLine = cleaned.substring(pIdx, qte)
                    } else {
                        val buf = qBuf ?: StringBuilder(firstLine.length + (qte - pIdx) + 16).also {
                            it.append(firstLine)
                            qBuf = it
                        }
                        buf.append('\n')
                        buf.append(cleaned, pIdx, qte)
                    }
                    cur = qNext
                }
                val qText = qBuf?.toString() ?: firstLine.orEmpty()
                out.add(MarkdownBlock.Quote(baseLevel, qText))
                pos = cur
                continue
            }
            if (c0 == '-' || c0 == '*' || c0 == '+' || (c0 in '0'..'9')) {
                val listItem = parseListLineRange(cleaned, pos, lineEnd)
                if (listItem != null) { flushPara(); list.add(listItem); pos = nextPos; continue }
            }
            if (c0 == '[') {
                val fn = parseFootnoteDefRange(cleaned, ts, te)
                if (fn != null) { flushPara(); flushList(); out.add(MarkdownBlock.Footnote(fn.first, fn.second)); pos = nextPos; continue }
            }
            if (c0 == '!') {
                val img = parseStandaloneImageRange(cleaned, ts, te)
                if (img != null) { flushPara(); flushList(); out.add(MarkdownBlock.ImageBlock(img.first, img.second)); pos = nextPos; continue }
            }
            flushList()
            if (paraStart < 0) paraStart = pos
            paraEnd = lineEnd
            pos = nextPos
        }
        flushPara(); flushList(); return out
    }
    private fun parseHeadingRange(s: String, start: Int, end: Int): MarkdownBlock.Heading? {
        var p = start
        val maxHashEnd = minOf(end, start + 7)
        while (p < maxHashEnd && s[p] == '#') p++
        val hashes = p - start
        if (hashes !in 1..6 || p >= end || !s[p].isWhitespace()) return null
        while (p < end && s[p].isWhitespace()) p++
        return MarkdownBlock.Heading(hashes, s.substring(p, end))
    }
    private fun isRuleRange(s: String, start: Int, end: Int, c0: Char): Boolean {
        if (c0 == '-' || c0 == '*' || c0 == '_') {
            if (end - start < 3) return false
            var count = 0
            for (k in start until end) {
                val ch = s[k]
                if (ch == c0) count++ else if (!ch.isWhitespace()) return false
            }
            return count >= 3
        }
        if (c0 == '<') {
            if (end - start < 4 || s[end - 1] != '>') return false
            if (!s.regionMatches(start, "<hr", 0, 3, ignoreCase = true)) return false
            var p = start + 3
            while (p < end - 1 && s[p].isWhitespace()) p++
            if (p < end - 1 && s[p] == '/') p++
            return p == end - 1
        }
        return false
    }
    private fun isTableAlignCell(c: String): Boolean {
        val n = c.length
        if (n < 3) return false
        val start = if (c[0] == ':') 1 else 0
        val end = if (c[n - 1] == ':') n - 1 else n
        if (end - start < 3) return false
        for (k in start until end) { if (c[k] != '-') return false }
        return true
    }
    private fun matchFenceStartRange(s: String, start: Int, end: Int): Triple<Char, Int, String>? {
        if (start >= end) return null
        val first = s[start]
        if (first != '`' && first != '~') return null
        var p = start
        while (p < end && s[p] == first) p += 1
        val len = p - start
        if (len < 3) return null
        var ls = p
        var le = end
        while (ls < le && s[ls] <= ' ') ls++
        while (le > ls && s[le - 1] <= ' ') le--
        return Triple(first, len, if (ls < le) s.substring(ls, le) else "")
    }
    private fun splitTableCellsRange(line: String, rangeStart: Int, rangeEnd: Int): List<String> {
        var start = rangeStart
        while (start < rangeEnd && line[start] <= ' ') start++
        var end = rangeEnd
        while (end > start && line[end - 1] <= ' ') end--
        if (start < end && line[start] == '|') start++
        if (end > start && line[end - 1] == '|' && !(end - 2 >= start && line[end - 2] == '\\')) end--
        val cells = ArrayList<String>(4)
        var hasEscapedPipe = false
        for (k in start until end - 1) {
            if (line[k] == '\\' && line[k + 1] == '|') { hasEscapedPipe = true; break }
        }
        if (!hasEscapedPipe) {
            var segStart = start
            var i = start
            while (i < end) {
                if (line[i] == '|') {
                    var cs = segStart; var ce = i
                    while (cs < ce && line[cs] <= ' ') cs++
                    while (ce > cs && line[ce - 1] <= ' ') ce--
                    cells.add(line.substring(cs, ce))
                    segStart = i + 1
                }
                i++
            }
            var cs = segStart; var ce = end
            while (cs < ce && line[cs] <= ' ') cs++
            while (ce > cs && line[ce - 1] <= ' ') ce--
            cells.add(line.substring(cs, ce))
            return cells
        }
        val cur = StringBuilder(minOf(end - start, 64))
        fun addTrimmedCell() {
            var cs = 0
            var ce = cur.length
            while (cs < ce && cur[cs] <= ' ') cs++
            while (ce > cs && cur[ce - 1] <= ' ') ce--
            cells.add(if (cs < ce) cur.substring(cs, ce) else "")
            cur.setLength(0)
        }
        var i = start
        while (i < end) {
            if (line[i] == '\\' && i + 1 < end && line[i + 1] == '|') { cur.append('|'); i += 2; continue }
            if (line[i] == '|') { addTrimmedCell() } else { cur.append(line[i]) }
            i += 1
        }
        addTrimmedCell()
        return cells
    }
    internal fun parseTableAlignments(line: String): List<TableAlign>? = parseTableAlignmentsRange(line, 0, line.length)
    private fun parseTableAlignmentsRange(line: String, rangeStart: Int, rangeEnd: Int): List<TableAlign>? {
        var hasPipe = false
        var hasDash = false
        for (k in rangeStart until rangeEnd) {
            when (line[k]) {
                '|' -> hasPipe = true
                '-' -> hasDash = true
                ':', ' ', '\t', '\r' -> {}
                else -> return null
            }
        }
        if (!hasPipe || !hasDash) return null
        var start = rangeStart
        while (start < rangeEnd && line[start] <= ' ') start++
        var end = rangeEnd
        while (end > start && line[end - 1] <= ' ') end--
        if (start < end && line[start] == '|') start++
        if (end > start && line[end - 1] == '|') end--
        val aligns = ArrayList<TableAlign>(4)
        var segStart = start
        var i = start
        while (i <= end) {
            if (i == end || line[i] == '|') {
                var cs = segStart
                var ce = i
                while (cs < ce && line[cs] <= ' ') cs++
                while (ce > cs && line[ce - 1] <= ' ') ce--
                val cLen = ce - cs
                if (cLen < 3) return null
                val leftColon = line[cs] == ':'
                val rightColon = line[ce - 1] == ':'
                val dStart = if (leftColon) cs + 1 else cs
                val dEnd = if (rightColon) ce - 1 else ce
                if (dEnd - dStart < 3) return null
                for (k in dStart until dEnd) {
                    if (line[k] != '-') return null
                }
                aligns.add(
                    when {
                        leftColon && rightColon -> TableAlign.CENTER
                        rightColon -> TableAlign.RIGHT
                        else -> TableAlign.LEFT
                    },
                )
                segStart = i + 1
            }
            i++
        }
        return if (aligns.isEmpty()) null else aligns
    }
    private fun parseListLineRange(line: String, start: Int, end: Int): MarkdownListItem? {
        var indentSpaces = 0; var idx = start
        while (idx < end) {
            when (line[idx]) {
                ' ' -> indentSpaces += 1
                '\t' -> indentSpaces += 2
                else -> break
            }
            idx += 1
        }
        if (idx >= end) return null
        val c0 = line[idx]
        val indent = (indentSpaces / 2).coerceAtMost(4)
        val marker: String
        var bodyStart: Int
        if (c0 == '-' || c0 == '*' || c0 == '+') {
            if (idx + 1 >= end || !line[idx + 1].isWhitespace()) return null
            marker = "•"
            bodyStart = idx + 1
            while (bodyStart < end && line[bodyStart].isWhitespace()) bodyStart++
        } else if (c0 in '0'..'9') {
            var p = idx + 1
            while (p < end && line[p] in '0'..'9') p++
            if (p + 1 >= end || (line[p] != '.' && line[p] != ')') || !line[p + 1].isWhitespace()) return null
            marker = "${line.substring(idx, p)}."
            bodyStart = p + 1
            while (bodyStart < end && line[bodyStart].isWhitespace()) bodyStart++
        } else {
            return null
        }
        var task = false; var checked = false
        if (bodyStart + 3 < end && line[bodyStart] == '[' && line[bodyStart + 2] == ']' && line[bodyStart + 3].isWhitespace()) {
            val mark = line[bodyStart + 1]
            if (mark == 'x' || mark == 'X' || mark == ' ') {
                task = true
                checked = mark == 'x' || mark == 'X'
                bodyStart += 3
                while (bodyStart < end && line[bodyStart].isWhitespace()) bodyStart++
            }
        }
        return MarkdownListItem(marker, task, checked, indent, line.substring(bodyStart, end))
    }
    private fun parseFootnoteDefRange(s: String, start: Int, end: Int): Pair<String, String>? {
        if (end - start < 4 || s[start] != '[' || s[start + 1] != '^') return null
        var closeIdx = -1
        for (k in (start + 2) until end) {
            if (s[k] == ']') { closeIdx = k; break }
        }
        if (closeIdx <= start + 2 || closeIdx + 1 >= end || s[closeIdx + 1] != ':') return null
        var pos = closeIdx + 2
        while (pos < end && s[pos].isWhitespace()) pos++
        return s.substring(start + 2, closeIdx) to s.substring(pos, end)
    }
    private fun parseStandaloneImageRange(s: String, start: Int, end: Int): Pair<String, String>? {
        if (end - start < 5 || s[start] != '!' || s[start + 1] != '[' || s[end - 1] != ')') return null
        var closeB = -1
        for (k in (start + 2) until end) {
            if (s[k] == ']') { closeB = k; break }
        }
        if (closeB < start + 2 || closeB + 1 >= end || s[closeB + 1] != '(') return null
        var altS = start + 2; var altE = closeB
        while (altS < altE && s[altS] <= ' ') altS++
        while (altE > altS && s[altE - 1] <= ' ') altE--
        var urlS = closeB + 2; var urlE = end - 1
        while (urlS < urlE && s[urlS] <= ' ') urlS++
        while (urlE > urlS && s[urlE - 1] <= ' ') urlE--
        if (urlS >= urlE) return null
        var wsIdx = urlS
        while (wsIdx < urlE && !s[wsIdx].isWhitespace()) wsIdx++
        if (wsIdx == urlS) return null
        return s.substring(altS, altE) to s.substring(urlS, wsIdx)
    }
}
