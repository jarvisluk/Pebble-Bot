package ai.pebble.android.ui.chat

import androidx.compose.runtime.compositionLocalOf
import java.net.URLDecoder

enum class MarkdownHrefKind {
    EXTERNAL,
    FILE,
    UNSAFE,
}

sealed class ResolvedWorkspaceLink {
    data class File(val relPath: String) : ResolvedWorkspaceLink()
    data class Files(val relPath: String) : ResolvedWorkspaceLink()
    data class UnmappedFile(val path: String) : ResolvedWorkspaceLink()
}

data class MarkdownMessageContext(
    val role: String? = null,
    val originHost: String? = null,
)

val LocalMarkdownFileLinkHandler = compositionLocalOf<((String) -> Unit)?> { null }
val LocalMarkdownMessageContext = compositionLocalOf { MarkdownMessageContext() }
val LocalMarkdownLoopbackLinkHandler = compositionLocalOf<((String, MarkdownMessageContext) -> Unit)?> { null }

object WorkspaceLinkResolver {
    private val percentEncodedRegex = Regex("(?:%[0-9a-fA-F]{2})+")
    private val multiSlashRegex = Regex("/{2,}")
    fun classifyHref(rawUrl: String, allowMailto: Boolean = true): MarkdownHrefKind {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty()) return MarkdownHrefKind.UNSAFE
        val lower = trimmed.lowercase()
        if (lower.startsWith("http://") || lower.startsWith("https://")) return MarkdownHrefKind.EXTERNAL
        if (allowMailto && lower.startsWith("mailto:")) return MarkdownHrefKind.EXTERNAL
        if (lower.startsWith("file://")) return MarkdownHrefKind.FILE
        if (trimmed.startsWith("#") || trimmed.startsWith("//")) return MarkdownHrefKind.UNSAFE
        if (trimmed.any { it.code < 0x20 }) return MarkdownHrefKind.UNSAFE
        val firstDelim = trimmed.indexOfAny(charArrayOf('/', '?', '#'))
        val head = if (firstDelim == -1) trimmed else trimmed.substring(0, firstDelim)
        if (head.contains(':')) return MarkdownHrefKind.UNSAFE
        return MarkdownHrefKind.FILE
    }

    fun parseLinkTarget(rawInsideParens: String): String {
        val trimmed = rawInsideParens.trim()
        if (trimmed.isEmpty()) return ""
        if (trimmed.startsWith("<")) {
            val endAngle = trimmed.indexOf('>')
            if (endAngle > 1) return trimmed.substring(1, endAngle).trim()
        }
        val withoutTitle = stripOptionalTitle(trimmed)
        if (withoutTitle.lowercase().startsWith("file://")) {
            return withoutTitle
        }
        val wsIdx = withoutTitle.indexOfFirst { it.isWhitespace() }
        return if (wsIdx == -1) withoutTitle else withoutTitle.substring(0, wsIdx)
    }

    fun resolve(
        rawHref: String,
        botId: String?,
        botWorkspace: String?,
        currentFilePath: String? = null,
    ): ResolvedWorkspaceLink? {
        val trimmed = rawHref.trim()
        if (trimmed.isEmpty() || classifyHref(trimmed, allowMailto = true) != MarkdownHrefKind.FILE) {
            return null
        }

        val isFileUrl = trimmed.lowercase().startsWith("file://")
        if (!isFileUrl) {
            val rawPath = safePercentDecode(stripQueryAndHash(trimmed))
            val isExplicitDir = rawPath.endsWith("/") || rawPath == "." || rawPath == "./"
            val baseDir = currentFilePath?.let { cur ->
                val slash = cur.lastIndexOf('/')
                if (slash >= 0) cur.substring(0, slash) else ""
            }.orEmpty()
            val joined = if (rawPath.startsWith("/") || baseDir.isEmpty()) {
                rawPath.trimStart('/')
            } else {
                "$baseDir/$rawPath"
            }
            val cleanRel = normalizePathSegments(normalizeSlashes(joined))
                ?: return ResolvedWorkspaceLink.UnmappedFile(rawPath)
            return if (cleanRel.isEmpty() || isExplicitDir) {
                ResolvedWorkspaceLink.Files(cleanRel)
            } else {
                ResolvedWorkspaceLink.File(cleanRel)
            }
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
            } else if (cleanAbs.startsWith("$wsNorm/")) {
                mappedRel = cleanAbs.substring(wsNorm.length + 1)
            } else {
                val wsParent = parentDirOf(wsNorm)
                val sharedRoot = if (wsParent.isNotEmpty()) "$wsParent/_shared" else ""
                if (sharedRoot.isNotEmpty()) {
                    if (cleanAbs == sharedRoot) {
                        mappedRel = "_shared"
                    } else if (cleanAbs.startsWith("$sharedRoot/")) {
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
        val cleanRel = normalizePathSegments(mapped)
            ?: return ResolvedWorkspaceLink.UnmappedFile(decoded)
        return if (isExplicitDir || cleanRel.isEmpty() || cleanRel == "_shared") {
            ResolvedWorkspaceLink.Files(cleanRel)
        } else {
            ResolvedWorkspaceLink.File(cleanRel)
        }
    }

    private fun stripOptionalTitle(s: String): String {
        for (quote in listOf('"', '\'')) {
            if (s.endsWith(quote) && s.length >= 3) {
                val withoutLast = s.dropLast(1)
                val openIdx = withoutLast.lastIndexOf(quote)
                if (openIdx > 0 && s[openIdx - 1].isWhitespace()) {
                    return s.substring(0, openIdx - 1).trim()
                }
            }
        }
        return s
    }

    private fun stripQueryAndHash(s: String): String {
        val noHash = s.substringBefore('#')
        return noHash.substringBefore('?')
    }

    private fun safePercentDecode(s: String): String {
        return percentEncodedRegex.replace(s) { m ->
            runCatching { URLDecoder.decode(m.value, "UTF-8") }.getOrDefault(m.value)
        }
    }

    private fun normalizeSlashes(p: String): String {
        return p.replace('\\', '/').replace(multiSlashRegex, "/")
    }

    private fun extractFileUrlPath(rawHref: String): String {
        var rest = rawHref.trim()
        if (rest.lowercase().startsWith("file://")) {
            rest = rest.substring(7)
        }
        if (rest.lowercase().startsWith("localhost/")) {
            rest = rest.substring(9)
        }
        rest = stripQueryAndHash(rest)
        rest = safePercentDecode(rest)
        rest = normalizeSlashes(rest)
        if (rest.length >= 4 && rest[0] == '/' && rest[1].isLetter() && rest[2] == ':' && rest[3] == '/') {
            rest = rest.substring(1)
        }
        return rest
    }

    private fun trimTrailingSlash(p: String): String {
        if (p.length <= 1) return p
        return p.trimEnd('/').ifEmpty { "/" }
    }

    private fun parentDirOf(p: String): String {
        val clean = trimTrailingSlash(p)
        val idx = clean.lastIndexOf('/')
        return if (idx <= 0) "" else clean.substring(0, idx)
    }

    private fun normalizePathSegments(rel: String): String? {
        val out = mutableListOf<String>()
        for (part in rel.split('/')) {
            if (part.isEmpty() || part == ".") continue
            if (part == "..") {
                if (out.isEmpty()) return null
                out.removeAt(out.lastIndex)
                continue
            }
            out.add(part)
        }
        return out.joinToString("/")
    }
}
