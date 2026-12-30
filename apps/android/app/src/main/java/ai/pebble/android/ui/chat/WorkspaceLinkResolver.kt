package ai.pebble.android.ui.chat
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.compositionLocalOf
enum class MarkdownHrefKind {
    EXTERNAL,
    FILE,
    UNSAFE,
}
@Immutable sealed class ResolvedWorkspaceLink {
    @Immutable data class File(val relPath: String) : ResolvedWorkspaceLink()
    @Immutable data class Files(val relPath: String) : ResolvedWorkspaceLink()
    @Immutable data class UnmappedFile(val path: String) : ResolvedWorkspaceLink()
}
@Immutable data class MarkdownMessageContext(val role: String? = null, val originHost: String? = null)
val LocalMarkdownFileLinkHandler = compositionLocalOf<((String) -> Unit)?> { null }; val LocalMarkdownMessageContext = compositionLocalOf { MarkdownMessageContext() }; val LocalMarkdownLoopbackLinkHandler = compositionLocalOf<((String, MarkdownMessageContext) -> Unit)?> { null }; val LocalMarkdownImagePreviewHandler = compositionLocalOf<((String, String) -> Unit)?> { null }; val LocalMarkdownMediaStore = compositionLocalOf<ai.pebble.android.data.PebbleStore?> { null }
internal fun makeMarkdownImagePreviewUri(url: String, alt: String): String {
    val encUrl = java.net.URLEncoder.encode(url, "UTF-8")
    val encAlt = java.net.URLEncoder.encode(alt, "UTF-8")
    return "pebble-md-img://open?url=$encUrl&alt=$encAlt"
}
internal fun extractMarkdownImagePreviewUri(uri: String): Pair<String, String>? {
    if (!uri.startsWith("pebble-md-img://")) return null
    val query = uri.substringAfter('?', "")
    if (query.isEmpty()) return null
    var imgUrl = ""
    var imgAlt = ""
    for (part in query.split('&')) {
        val eq = part.indexOf('=')
        if (eq <= 0) continue
        val k = part.substring(0, eq)
        val v = runCatching { java.net.URLDecoder.decode(part.substring(eq + 1), "UTF-8") }.getOrDefault(part.substring(eq + 1))
        if (k == "url") imgUrl = v else if (k == "alt") imgAlt = v
    }
    return if (imgUrl.isNotEmpty()) imgUrl to imgAlt else null
}
object WorkspaceLinkResolver {
    private fun hexNibble(c: Char): Int = when (c) {
        in '0'..'9' -> c - '0'
        in 'a'..'f' -> c - 'a' + 10
        in 'A'..'F' -> c - 'A' + 10
        else -> -1
    }
    fun classifyHref(rawUrl: String, allowMailto: Boolean = true): MarkdownHrefKind {
        var start = 0
        var end = rawUrl.length
        while (start < end && rawUrl[start].isWhitespace()) start += 1
        while (end > start && rawUrl[end - 1].isWhitespace()) end -= 1
        val len = end - start
        if (len == 0) return MarkdownHrefKind.UNSAFE
        val c0 = rawUrl[start]
        if (c0 == 'h' || c0 == 'H') {
            if (len >= 7 && (rawUrl.regionMatches(start, "http://", 0, 7, ignoreCase = true) ||
                    (len >= 8 && rawUrl.regionMatches(start, "https://", 0, 8, ignoreCase = true)))
            ) {
                return MarkdownHrefKind.EXTERNAL
            }
        } else if (allowMailto && (c0 == 'm' || c0 == 'M')) {
            if (len >= 7 && rawUrl.regionMatches(start, "mailto:", 0, 7, ignoreCase = true)) {
                return MarkdownHrefKind.EXTERNAL
            }
        } else if (c0 == 'f' || c0 == 'F') {
            if (len >= 7 && rawUrl.regionMatches(start, "file://", 0, 7, ignoreCase = true)) {
                return MarkdownHrefKind.FILE
            }
        } else if (c0 == '#' || (c0 == '/' && len >= 2 && rawUrl[start + 1] == '/')) {
            return MarkdownHrefKind.UNSAFE
        }
        var seenDelim = false
        var i = start
        while (i < end) {
            val ch = rawUrl[i]
            if (ch.code < 0x20) return MarkdownHrefKind.UNSAFE
            if (!seenDelim) {
                if (ch == '/' || ch == '?' || ch == '#') {
                    seenDelim = true
                } else if (ch == ':') {
                    return MarkdownHrefKind.UNSAFE
                }
            }
            i += 1
        }
        return MarkdownHrefKind.FILE
    }
    fun parseLinkTarget(rawInsideParens: String): String {
        val trimmed = rawInsideParens.trim()
        if (trimmed.isEmpty()) return ""
        if (trimmed[0] == '<') {
            val endAngle = trimmed.indexOf('>')
            if (endAngle > 1) return trimmed.substring(1, endAngle).trim()
        }
        val withoutTitle = stripOptionalTitle(trimmed)
        if (withoutTitle.length >= 7 && withoutTitle.regionMatches(0, "file://", 0, 7, ignoreCase = true)) {
            return withoutTitle
        }
        var wsIdx = -1
        for (i in 0 until withoutTitle.length) {
            if (withoutTitle[i].isWhitespace()) { wsIdx = i; break }
        }
        return if (wsIdx == -1) withoutTitle else withoutTitle.substring(0, wsIdx)
    }
    fun resolve(rawHref: String, botId: String?, botWorkspace: String?, currentFilePath: String? = null): ResolvedWorkspaceLink? {
        val trimmed = rawHref.trim()
        if (trimmed.isEmpty() || classifyHref(trimmed, allowMailto = true) != MarkdownHrefKind.FILE) { return null }
        val isFileUrl = trimmed.length >= 7 && trimmed.regionMatches(0, "file://", 0, 7, ignoreCase = true)
        if (!isFileUrl) {
            val rawPath = safePercentDecode(stripQueryAndHash(trimmed))
            val isExplicitDir = rawPath.endsWith("/") || rawPath == "." || rawPath == "./"
            val baseDir = currentFilePath?.let { cur -> val slash = cur.lastIndexOf('/'); if (slash >= 0) cur.substring(0, slash) else "" }.orEmpty()
            val joined = if (rawPath.startsWith("/") || baseDir.isEmpty()) { rawPath.trimStart('/') } else { "$baseDir/$rawPath" }
            val cleanRel = normalizePathSegments(normalizeSlashes(joined)) ?: return ResolvedWorkspaceLink.UnmappedFile(rawPath)
            return if (cleanRel.isEmpty() || isExplicitDir) { ResolvedWorkspaceLink.Files(cleanRel) } else { ResolvedWorkspaceLink.File(cleanRel) }
        }
        val decoded = extractFileUrlPath(trimmed)
        val isExplicitDir = decoded.endsWith("/")
        val cleanAbs = trimTrailingSlash(decoded)
        val wsNorm = botWorkspace?.trim()?.takeIf { it.isNotEmpty() }
            ?.let { trimTrailingSlash(normalizeSlashes(it)) }
            .orEmpty()
        val cleanBotId = botId?.trim().orEmpty()
        var mappedRel: String? = null
        if (wsNorm.isNotEmpty()) {
            if (cleanAbs == wsNorm) {
                mappedRel = ""
            } else if (cleanAbs.length > wsNorm.length && cleanAbs[wsNorm.length] == '/' && cleanAbs.startsWith(wsNorm)) {
                mappedRel = cleanAbs.substring(wsNorm.length + 1)
            } else {
                val wsParent = parentDirOf(wsNorm)
                val sharedRoot = if (wsParent.isNotEmpty()) "$wsParent/_shared" else ""
                if (sharedRoot.isNotEmpty()) {
                    if (cleanAbs == sharedRoot) {
                        mappedRel = "_shared"
                    } else if (cleanAbs.length > sharedRoot.length && cleanAbs[sharedRoot.length] == '/' && cleanAbs.startsWith(sharedRoot)) {
                        mappedRel = "_shared/${cleanAbs.substring(sharedRoot.length + 1)}"
                    }
                }
            }
        }
        if (mappedRel == null) {
            val sharedMarker = "/workspaces/_shared/"
            val sharedIdx = cleanAbs.indexOf(sharedMarker)
            if (sharedIdx != -1) {
                mappedRel = "_shared/${cleanAbs.substring(sharedIdx + sharedMarker.length)}"
            } else if (cleanAbs.endsWith("/workspaces/_shared")) {
                mappedRel = "_shared"
            } else if (cleanBotId.isNotEmpty()) {
                val botMarker = "/workspaces/$cleanBotId/"
                val botIdx = cleanAbs.indexOf(botMarker)
                if (botIdx != -1) {
                    mappedRel = cleanAbs.substring(botIdx + botMarker.length)
                } else if (cleanAbs.endsWith("/workspaces/$cleanBotId")) {
                    mappedRel = ""
                }
            }
        }
        val mapped = mappedRel ?: return ResolvedWorkspaceLink.UnmappedFile(decoded)
        val cleanRel = normalizePathSegments(mapped) ?: return ResolvedWorkspaceLink.UnmappedFile(decoded)
        return if (isExplicitDir || cleanRel.isEmpty() || cleanRel == "_shared") { ResolvedWorkspaceLink.Files(cleanRel) } else { ResolvedWorkspaceLink.File(cleanRel) }
    }
    private fun stripOptionalTitle(s: String): String {
        val len = s.length
        if (len >= 3) {
            val last = s[len - 1]
            if (last == '"' || last == '\'') {
                val openIdx = s.lastIndexOf(last, len - 2)
                if (openIdx > 0 && s[openIdx - 1].isWhitespace()) {
                    return s.substring(0, openIdx - 1).trim()
                }
            }
        }
        return s
    }
    private fun stripQueryAndHash(s: String): String {
        var end = s.length
        for (i in 0 until end) {
            val ch = s[i]
            if (ch == '#' || ch == '?') { end = i; break }
        }
        return if (end == s.length) s else s.substring(0, end)
    }
    internal fun safePercentDecode(s: String): String {
        val firstPct = s.indexOf('%')
        if (firstPct < 0) return s
        val len = s.length
        var sb: StringBuilder? = null
        var copyFrom = 0
        var i = firstPct
        while (i < len) {
            if (s[i] == '%' && i + 2 < len) {
                val hi0 = hexNibble(s[i + 1])
                val lo0 = hexNibble(s[i + 2])
                if (hi0 >= 0 && lo0 >= 0) {
                    var runEnd = i + 3
                    var count = 1
                    while (runEnd + 2 < len && s[runEnd] == '%' && hexNibble(s[runEnd + 1]) >= 0 && hexNibble(s[runEnd + 2]) >= 0) {
                        runEnd += 3
                        count += 1
                    }
                    val out = sb ?: StringBuilder(len).also { sb = it }
                    if (i > copyFrom) out.append(s, copyFrom, i)
                    if (count == 1 && ((hi0 shl 4) or lo0) < 0x80) {
                        out.append(((hi0 shl 4) or lo0).toChar())
                    } else {
                        val bytes = ByteArray(count)
                        var bi = 0
                        var p = i
                        while (bi < count) {
                            bytes[bi] = ((hexNibble(s[p + 1]) shl 4) or hexNibble(s[p + 2])).toByte()
                            bi += 1
                            p += 3
                        }
                        out.append(String(bytes, Charsets.UTF_8))
                    }
                    i = runEnd
                    copyFrom = runEnd
                    continue
                }
            }
            i += 1
        }
        val out = sb ?: return s
        if (copyFrom < len) out.append(s, copyFrom, len)
        return out.toString()
    }
    private fun normalizeSlashes(p: String): String {
        val len = p.length
        var needsWork = false
        var prevSlash = false
        for (i in 0 until len) {
            val ch = p[i]
            if (ch == '\\') { needsWork = true; break }
            if (ch == '/') {
                if (prevSlash) { needsWork = true; break }
                prevSlash = true
            } else {
                prevSlash = false
            }
        }
        if (!needsWork) return p
        val sb = StringBuilder(len)
        prevSlash = false
        for (i in 0 until len) {
            val ch = if (p[i] == '\\') '/' else p[i]
            if (ch == '/') {
                if (!prevSlash) sb.append('/')
                prevSlash = true
            } else {
                sb.append(ch)
                prevSlash = false
            }
        }
        return sb.toString()
    }
    private fun extractFileUrlPath(rawHref: String): String {
        var rest = rawHref.trim()
        if (rest.length >= 7 && rest.regionMatches(0, "file://", 0, 7, ignoreCase = true)) { rest = rest.substring(7) }
        if (rest.length >= 10 && rest.regionMatches(0, "localhost/", 0, 10, ignoreCase = true)) { rest = rest.substring(9) }
        rest = stripQueryAndHash(rest)
        rest = safePercentDecode(rest)
        rest = normalizeSlashes(rest)
        if (rest.length >= 4 && rest[0] == '/' && rest[1].isLetter() && rest[2] == ':' && rest[3] == '/') { rest = rest.substring(1) }
        return rest
    }
    private fun trimTrailingSlash(p: String): String { if (p.length <= 1) return p; return p.trimEnd('/').ifEmpty { "/" } }
    private fun parentDirOf(p: String): String { val clean = trimTrailingSlash(p); val idx = clean.lastIndexOf('/'); return if (idx <= 0) "" else clean.substring(0, idx) }
    private fun normalizePathSegments(rel: String): String? {
        val len = rel.length
        if (len == 0) return ""
        // Fast check: no leading/trailing slash, no "//", and no "." or ".." segment
        var isClean = rel[0] != '/' && rel[len - 1] != '/'
        if (isClean) {
            var segStart = 0
            var i = 0
            while (i <= len) {
                if (i == len || rel[i] == '/') {
                    val segLen = i - segStart
                    if (segLen == 0 || (segLen == 1 && rel[segStart] == '.') || (segLen == 2 && rel[segStart] == '.' && rel[segStart + 1] == '.')) {
                        isClean = false
                        break
                    }
                    segStart = i + 1
                }
                i += 1
            }
        }
        if (isClean) return rel
        val out = ArrayList<String>(8)
        var segStart = 0
        var i = 0
        while (i <= len) {
            if (i == len || rel[i] == '/') {
                val segLen = i - segStart
                if (segLen > 0) {
                    if (segLen == 1 && rel[segStart] == '.') {
                        // skip "."
                    } else if (segLen == 2 && rel[segStart] == '.' && rel[segStart + 1] == '.') {
                        if (out.isEmpty()) return null
                        out.removeAt(out.lastIndex)
                    } else {
                        out.add(rel.substring(segStart, i))
                    }
                }
                segStart = i + 1
            }
            i += 1
        }
        return out.joinToString("/")
    }
}
