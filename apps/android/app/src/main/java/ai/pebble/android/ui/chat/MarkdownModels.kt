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
    private val hrTagRegex = Regex("^<hr\\s*/?>$", RegexOption.IGNORE_CASE); private val detailsOpenRegex = Regex("^<details(\\s+open)?\\s*>", RegexOption.IGNORE_CASE); private val detailsCloseRegex = Regex("</details>", RegexOption.IGNORE_CASE); private val summaryRegex = Regex("<summary>([\\s\\S]*?)</summary>", RegexOption.IGNORE_CASE); private val unsafeBlockHtmlRegex = Regex("<(script|style|iframe|object|embed)\\b[^>]*>[\\s\\S]*?</\\1>|<\\/?(?:script|style|iframe|object|embed)\\b[^>]*>", RegexOption.IGNORE_CASE); private const val PARSE_CACHE_MAX = 256; private val parseCache = object : LinkedHashMap<String, List<MarkdownBlock>>(PARSE_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, List<MarkdownBlock>>?): Boolean = size > PARSE_CACHE_MAX }
    private data class StreamParseEntry(val prefix: String, val blocks: List<MarkdownBlock>, val lastChar: Char)
    private const val STREAM_CACHE_MAX = 16; private val streamCache = ArrayList<StreamParseEntry>(STREAM_CACHE_MAX)
    fun sanitizeHtml(src: String): String = if (!src.contains('<')) src else unsafeBlockHtmlRegex.replace(src, "")
    fun parse(src: String, useCache: Boolean = true): List<MarkdownBlock> { if (useCache) { synchronized(parseCache) { parseCache[src]?.let { return it } } }; val normalized = if (src.contains("\r\n")) src.replace("\r\n", "\n") else src; val cleaned = sanitizeHtml(normalized); if (!useCache) { return parseStreaming(cleaned) }; val parsed = parseUncached(cleaned, useCache = true); synchronized(parseCache) { parseCache[src] = parsed }; return parsed }
    private fun findSafeStreamingSplitOffset(cleaned: String, startOffset: Int): Int {
        val n = cleaned.length; var pos = startOffset; var safeSplit = startOffset; var fenceChar = '\u0000'; var fenceLen = 0; var mathCloseDelim: String? = null; var inDetails = false
        while (pos < n) {
            val nl = cleaned.indexOf('\n', pos); if (nl == -1) break
            var s = pos; var e = nl
            while (s < e && cleaned[s].isWhitespace()) s++
            while (e > s && cleaned[e - 1].isWhitespace()) e--
            val nextPos = nl + 1
            if (fenceLen > 0) {
                if (isFenceCloseRange(cleaned, s, e, fenceChar, fenceLen)) { fenceLen = 0 }
            } else if (mathCloseDelim != null) {
                if (endsWithRange(cleaned, s, e, mathCloseDelim)) { mathCloseDelim = null }
            } else if (inDetails) {
                if (s < e && hasCharInRange(cleaned, s, e, '<') && detailsCloseRegex.containsMatchIn(cleaned.substring(s, e))) { inDetails = false }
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
                    val trimmed = cleaned.substring(s, e)
                    if (detailsOpenRegex.find(trimmed) != null && !detailsCloseRegex.containsMatchIn(trimmed)) { inDetails = true }
                }
            }
            pos = nextPos
        }
        return safeSplit
    }
    private fun countLeadingChar(s: String, start: Int, end: Int, ch: Char): Int { var i = start; while (i < end && s[i] == ch) i++; return i - start }
    private fun isFenceCloseRange(s: String, start: Int, end: Int, ch: Char, minLen: Int): Boolean { if (end - start < minLen) return false; var i = start; while (i < end) { if (s[i] != ch) return false; i++ }; return true }
    private fun endsWithRange(s: String, start: Int, end: Int, suffix: String): Boolean { val len = suffix.length; if (end - start < len) return false; var i = 0; val base = end - len; while (i < len) { if (s[base + i] != suffix[i]) return false; i++ }; return true }
    private fun hasCharInRange(s: String, start: Int, end: Int, ch: Char): Boolean { var i = start; while (i < end) { if (s[i] == ch) return true; i++ }; return false }
    private fun parseStreaming(cleaned: String): List<MarkdownBlock> {
        var matchedIdx = -1; var matchedEntry: StreamParseEntry? = null; synchronized(streamCache) { var bestLen = -1; for (i in streamCache.indices) { val e = streamCache[i]; val pLen = e.prefix.length; if (pLen > bestLen && cleaned.length >= pLen && cleaned[pLen - 1] == e.lastChar && cleaned.startsWith(e.prefix)) { matchedIdx = i; matchedEntry = e; bestLen = pLen } } }
        val baseOffset = matchedEntry?.prefix?.length ?: 0; val baseBlocks = matchedEntry?.blocks ?: emptyList(); val nextSplit = findSafeStreamingSplitOffset(cleaned, baseOffset); val stableBlocks = if (nextSplit > baseOffset) { val delta = cleaned.substring(baseOffset, nextSplit); val deltaBlocks = parseUncached(delta, useCache = false); val combined = ArrayList<MarkdownBlock>(baseBlocks.size + deltaBlocks.size).apply { addAll(baseBlocks); addAll(deltaBlocks) }; val newPrefix = cleaned.substring(0, nextSplit); val newEntry = StreamParseEntry(newPrefix, combined, newPrefix[newPrefix.lastIndex]); synchronized(streamCache) { val prevPrefix = matchedEntry?.prefix; if (prevPrefix != null) { streamCache.removeAll { it.prefix == prevPrefix } } else if (streamCache.size >= STREAM_CACHE_MAX) { streamCache.removeAt(streamCache.lastIndex) }; streamCache.add(0, newEntry) }; combined } else { if (matchedIdx > 0 && matchedEntry != null) { synchronized(streamCache) { val curIdx = streamCache.indexOfFirst { it.prefix == matchedEntry!!.prefix }; if (curIdx > 0) { val hit = streamCache.removeAt(curIdx); streamCache.add(0, hit) } } }; baseBlocks }
        if (nextSplit >= cleaned.length) return stableBlocks; val tail = cleaned.substring(nextSplit); if (tail.isEmpty()) return stableBlocks; val tailBlocks = parseUncached(tail, useCache = false); if (stableBlocks.isEmpty()) return tailBlocks; return ArrayList<MarkdownBlock>(stableBlocks.size + tailBlocks.size).apply { addAll(stableBlocks); addAll(tailBlocks) }
    }
    private fun parseUncached(cleaned: String, useCache: Boolean): List<MarkdownBlock> {
        val out = ArrayList<MarkdownBlock>(8); val lines = cleaned.split('\n'); var i = 0; val para = ArrayList<String>(4); val list = ArrayList<MarkdownListItem>(4); fun flushPara() { if (para.isNotEmpty()) { out.add(MarkdownBlock.Para(if (para.size == 1) para[0] else para.joinToString("\n"))); para.clear() } }; fun flushList() { if (list.isNotEmpty()) { out.add(MarkdownBlock.ListBlock(list.toList())); list.clear() } }
        while (i < lines.size) {
            val line = lines[i]; val t = line.trim()
            if (t.isEmpty()) { flushPara(); flushList(); i += 1; continue }
            val c0 = t[0]
            if (c0 == '`' || c0 == '~') {
                val fence = matchFenceStart(t)
                if (fence != null) { flushPara(); flushList(); val body = ArrayList<String>(8); i += 1; while (i < lines.size) { val ct = lines[i].trim(); if (isFenceClose(ct, fence.first, fence.second)) { i += 1; break }; body.add(lines[i]); i += 1 }; out.add(MarkdownBlock.Code(fence.third, body.joinToString("\n"))); continue }
            }
            if ((c0 == '$' && t.length >= 2 && t[1] == '$') || (c0 == '\\' && t.length >= 2 && t[1] == '[')) {
                val closeDelim = if (c0 == '$') "$$" else "\\]"; flushPara(); flushList(); if (t.length > 4 && t.endsWith(closeDelim)) { val inner = t.substring(2, t.length - 2).trim(); out.add(MarkdownBlock.Math(inner)); i += 1; continue }; val exprLines = ArrayList<String>(4); val firstRest = t.substring(2).trim(); if (firstRest.isNotEmpty()) exprLines.add(firstRest); i += 1; while (i < lines.size) { val ct = lines[i].trim(); if (ct.endsWith(closeDelim)) { val tail = ct.substring(0, ct.length - 2).trim(); if (tail.isNotEmpty()) exprLines.add(tail); i += 1; break }; exprLines.add(lines[i]); i += 1 }; out.add(MarkdownBlock.Math(exprLines.joinToString("\n").trim())); continue
            }
            if (c0 == '<') {
                val dm = detailsOpenRegex.find(t)
                if (dm != null) {
                    var endIdx: Int? = null; for (k in i until lines.size) { if (lines[k].contains("</details>", ignoreCase = true)) { endIdx = k; break } }; if (endIdx != null) { flushPara(); flushList(); val isOpen = dm.value.contains("open", ignoreCase = true); val collected = ArrayList<String>(endIdx - i + 1); val afterOpen = t.substring(dm.range.last + 1); if (afterOpen.isNotEmpty()) collected.add(afterOpen); for (k in (i + 1)..endIdx) collected.add(lines[k]); var rawBlock = collected.joinToString("\n"); val closeMatches = detailsCloseRegex.findAll(rawBlock).toList(); if (closeMatches.isNotEmpty()) { rawBlock = rawBlock.substring(0, closeMatches.last().range.first) }; rawBlock = rawBlock.trim(); var summary = L.t("mdDetails"); var bodyText = rawBlock; val sm = summaryRegex.find(rawBlock); if (sm != null) { val inner = sm.groupValues[1].trim(); if (inner.isNotEmpty()) summary = inner; bodyText = (rawBlock.substring(0, sm.range.first) + rawBlock.substring(sm.range.last + 1)).trim() }; val innerBlocks = if (bodyText.isEmpty()) emptyList() else parse(bodyText, useCache = useCache); out.add(MarkdownBlock.Details(summary, isOpen, innerBlocks)); i = endIdx + 1; continue }
                }
            }
            if (c0 == '#') {
                val heading = parseHeadingLine(t)
                if (heading != null) { flushPara(); flushList(); out.add(heading); i += 1; continue }
            }
            if (isRuleLine(t, c0)) { flushPara(); flushList(); out.add(MarkdownBlock.Rule); i += 1; continue }
            if (t.indexOf('|') >= 0 && i + 1 < lines.size) { val aligns = parseTableAlignments(lines[i + 1]); if (aligns != null) { val headers = splitTableCells(line); if (headers.isNotEmpty()) { flushPara(); flushList(); val rows = ArrayList<List<String>>(4); i += 2; while (i < lines.size) { val rt = lines[i].trim(); if (rt.isEmpty() || rt.indexOf('|') < 0 || parseTableAlignments(lines[i]) != null) break; rows.add(splitTableCells(lines[i])); i += 1 }; out.add(MarkdownBlock.Table(headers, aligns, rows)); continue } } }
            if (c0 == '>') { flushPara(); flushList(); var baseLevel = 0; val qLines = ArrayList<String>(4); while (i < lines.size && lines[i].trim().startsWith(">")) { var lt = lines[i].trim(); var lvl = 0; while (lt.startsWith(">")) { lvl += 1; lt = lt.substring(1).trim() }; baseLevel = maxOf(baseLevel, lvl); qLines.add(lt); i += 1 }; out.add(MarkdownBlock.Quote(baseLevel, if (qLines.size == 1) qLines[0] else qLines.joinToString("\n"))); continue }
            if (c0 == '-' || c0 == '*' || c0 == '+' || (c0 in '0'..'9')) {
                val listItem = parseListLine(line)
                if (listItem != null) { flushPara(); list.add(listItem); i += 1; continue }
            }
            if (c0 == '[') {
                val fn = parseFootnoteDef(t)
                if (fn != null) { flushPara(); flushList(); out.add(MarkdownBlock.Footnote(fn.first, fn.second)); i += 1; continue }
            }
            if (c0 == '!') {
                val img = parseStandaloneImage(t)
                if (img != null) { flushPara(); flushList(); out.add(MarkdownBlock.ImageBlock(img.first, img.second)); i += 1; continue }
            }
            flushList(); para.add(line); i += 1
        }
        flushPara(); flushList(); return out
    }
    private fun parseHeadingLine(t: String): MarkdownBlock.Heading? {
        var hashes = 0
        val n = t.length
        while (hashes < n && hashes < 7 && t[hashes] == '#') hashes++
        if (hashes !in 1..6 || hashes >= n || !t[hashes].isWhitespace()) return null
        var pos = hashes
        while (pos < n && t[pos].isWhitespace()) pos++
        return MarkdownBlock.Heading(hashes, t.substring(pos))
    }
    private fun isRuleLine(t: String, c0: Char): Boolean {
        if (c0 == '-' || c0 == '*' || c0 == '_') {
            if (t.length < 3) return false
            var count = 0
            for (k in 0 until t.length) {
                val ch = t[k]
                if (ch == c0) count++ else if (!ch.isWhitespace()) return false
            }
            return count >= 3
        }
        if (c0 == '<') return hrTagRegex.matches(t)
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
    private fun matchFenceStart(t: String): Triple<Char, Int, String>? { val first = t.firstOrNull() ?: return null; if (first != '`' && first != '~') return null; var len = 0; for (c in t) { if (c == first) len += 1 else break }; if (len < 3) return null; return Triple(first, len, t.substring(len).trim()) }; private fun isFenceClose(t: String, ch: Char, minLen: Int): Boolean { if (t.length < minLen) return false; for (k in 0 until t.length) { if (t[k] != ch) return false }; return true }; private fun splitTableCells(line: String): List<String> { var s = line.trim(); if (s.startsWith("|")) s = s.substring(1); if (s.endsWith("|") && !s.endsWith("\\|")) s = s.substring(0, s.length - 1); val cells = ArrayList<String>(4); val cur = StringBuilder(); var i = 0; while (i < s.length) { if (s[i] == '\\' && i + 1 < s.length && s[i + 1] == '|') { cur.append('|'); i += 2; continue }; if (s[i] == '|') { cells.add(cur.toString().trim()); cur.setLength(0) } else { cur.append(s[i]) }; i += 1 }; cells.add(cur.toString().trim()); return cells }
    private fun parseTableAlignments(line: String): List<TableAlign>? {
        var hasPipe = false
        var hasDash = false
        for (k in 0 until line.length) {
            val ch = line[k]
            when (ch) {
                '|' -> hasPipe = true
                '-' -> hasDash = true
                ':', ' ', '\t', '\r' -> {}
                else -> return null
            }
        }
        if (!hasPipe || !hasDash) return null
        val t = line.trim(); val cells = splitTableCells(t); if (cells.isEmpty()) return null; val aligns = ArrayList<TableAlign>(cells.size)
        for (c in cells) {
            if (!isTableAlignCell(c)) return null
            aligns.add(
                when {
                    c[0] == ':' && c[c.length - 1] == ':' -> TableAlign.CENTER
                    c[c.length - 1] == ':' -> TableAlign.RIGHT
                    else -> TableAlign.LEFT
                }
            )
        }
        return aligns
    }
    private fun parseListLine(line: String): MarkdownListItem? {
        val n = line.length; var indentSpaces = 0; var idx = 0
        while (idx < n) {
            when (line[idx]) {
                ' ' -> indentSpaces += 1
                '\t' -> indentSpaces += 2
                else -> break
            }
            idx += 1
        }
        if (idx >= n) return null
        val c0 = line[idx]
        val indent = (indentSpaces / 2).coerceAtMost(4)
        val marker: String
        var bodyStart: Int
        if (c0 == '-' || c0 == '*' || c0 == '+') {
            if (idx + 1 >= n || !line[idx + 1].isWhitespace()) return null
            marker = "•"
            bodyStart = idx + 1
            while (bodyStart < n && line[bodyStart].isWhitespace()) bodyStart++
        } else if (c0 in '0'..'9') {
            var p = idx + 1
            while (p < n && line[p] in '0'..'9') p++
            if (p + 1 >= n || (line[p] != '.' && line[p] != ')') || !line[p + 1].isWhitespace()) return null
            marker = "${line.substring(idx, p)}."
            bodyStart = p + 1
            while (bodyStart < n && line[bodyStart].isWhitespace()) bodyStart++
        } else {
            return null
        }
        var task = false; var checked = false
        if (bodyStart + 3 < n && line[bodyStart] == '[' && line[bodyStart + 2] == ']' && line[bodyStart + 3].isWhitespace()) {
            val mark = line[bodyStart + 1]
            if (mark == 'x' || mark == 'X' || mark == ' ') {
                task = true
                checked = mark == 'x' || mark == 'X'
                bodyStart += 3
                while (bodyStart < n && line[bodyStart].isWhitespace()) bodyStart++
            }
        }
        return MarkdownListItem(marker, task, checked, indent, line.substring(bodyStart))
    }
    private fun parseFootnoteDef(t: String): Pair<String, String>? {
        val n = t.length
        if (n < 4 || t[0] != '[' || t[1] != '^') return null
        val closeIdx = t.indexOf(']', 2)
        if (closeIdx <= 2 || closeIdx + 1 >= n || t[closeIdx + 1] != ':') return null
        var pos = closeIdx + 2
        while (pos < n && t[pos].isWhitespace()) pos++
        return t.substring(2, closeIdx) to t.substring(pos)
    }
    private fun parseStandaloneImage(t: String): Pair<String, String>? { if (!t.startsWith("![") || !t.endsWith(")")) return null; val closeB = t.indexOf(']'); if (closeB < 2 || closeB + 1 >= t.length || t[closeB + 1] != '(') return null; val alt = t.substring(2, closeB).trim(); val rawTarget = t.substring(closeB + 2, t.length - 1).trim(); if (rawTarget.isEmpty()) return null; var wsIdx = 0; while (wsIdx < rawTarget.length && !rawTarget[wsIdx].isWhitespace()) wsIdx++; val url = if (wsIdx == rawTarget.length) rawTarget else rawTarget.substring(0, wsIdx); if (url.isEmpty()) return null; return alt to url }
}
