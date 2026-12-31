package ai.pebble.android.ui.chat

import java.time.LocalTime
import java.util.Locale

internal const val PASTE_TO_ATTACHMENT_THRESHOLD = 4_000
internal const val COMPOSER_REVERT_MAX_CHARS = 24_000
internal const val PASTE_OVERFLOW_MIN_CHARS = 200
internal const val MAX_TEXT_PREVIEW_CHARS = 200_000
internal const val MAX_TEXT_ATTACHMENT_BYTES = 50 * 1024 * 1024
internal const val MENTION_SCAN_MAX_LOOKBACK = 256

private const val FORMAT_SCAN_MAX_CHARS = 16_000
private const val FORMAT_SCAN_MAX_LINES = 200
private const val SLUG_MAX_CHARS = 36

enum class PastedTextFormat(
    val extension: String,
    val mimeType: String,
    val badgeLabel: String,
) {
    MD(extension = "md", mimeType = "text/markdown", badgeLabel = "MD"),
    TXT(extension = "txt", mimeType = "text/plain", badgeLabel = "TXT"),
}

private val RE_YAML_KV = Regex("""^[A-Za-z0-9_.-]+\s*:\s*\S.*$""")
private val RE_FENCE_OPEN = Regex("""^\s{0,3}(`{3,}|~{3,})(.*)$""")
private val RE_FENCE_CLOSE = Regex("""^\s{0,3}(`{3,}|~{3,})\s*$""")
private val RE_ATX_HEADING = Regex("""^\s{0,3}#{1,6}\s+(.+?)\s*$""")
private val RE_TABLE_DELIM = Regex("""^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$""")
private val RE_MD_LINK_OR_IMG = Regex("""!?\[[^\]\n]{1,200}\]\((?:https?://|/|\.|#)[^)\s\n]+\)""")
private val RE_TASK_LIST = Regex("""^\s*[-*+]\s+\[[ xX]\]\s+\S""")
private val RE_LIST_ITEM = Regex("""^\s*(?:[-*+]|\d{1,3}[.)])\s+\S""")
private val RE_BLOCKQUOTE = Regex("""^\s*>\s+\S""")
private val RE_INLINE_BOLD = Regex("""\*\*[^*\n]{1,120}\*\*""")
private val RE_INLINE_CODE = Regex("""`[^`\n]{1,120}`""")
private val RE_LOG_LINE = Regex(
    """^\s*(?:\[?\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}|\[?\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\]?|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}|\[?(?:TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|SEVERE|CRITICAL|ERR|INF|WRN|DBG)\]?[\s:|\-])""",
)
private val RE_INLINE_LINK_STRIP = Regex("""!?\[([^\]]+)\]\([^)]+\)""")
private val RE_HTML_TAG_STRIP = Regex("""<[^>]+>""")
private val RE_SLUG_UNSAFE = Regex("""[/\\:*?"<>|\u0000-\u001F`~#(){}\[\],;!@$%^&+=]+""")
private val RE_WHITESPACE_OR_DASH = Regex("""[\s\-_]+""")
private val RE_TRAILING_ATX_HASHES = Regex("""\s+#+\s*$""")

private val MARKDOWN_EXTENSIONS = setOf("md", "markdown")
private val HTML_EXTENSIONS = setOf("html", "htm", "xhtml")
private val PREVIEWABLE_TEXT_EXTENSIONS = setOf(
    "txt", "md", "markdown", "log",
    "json", "jsonl", "ndjson", "yaml", "yml", "toml", "ini", "cfg", "conf",
    "csv", "tsv", "xml", "sql",
    "sh", "bash", "zsh", "fish",
    "py", "js", "mjs", "cjs", "ts", "tsx", "jsx",
    "kt", "kts", "java", "go", "rs", "c", "h", "cc", "cpp", "hpp", "swift", "rb", "php",
    "css", "scss", "less", "diff", "patch",
    "env", "properties", "gradle", "makefile", "dockerfile",
)
private val PREVIEWABLE_TEXT_APP_MIMES = setOf(
    "application/json",
    "application/xml",
    "application/javascript",
    "application/x-javascript",
    "application/yaml",
    "application/x-yaml",
    "application/toml",
    "application/sql",
    "application/x-sh",
    "application/x-shellscript",
)

fun shouldConvertPastedText(pasted: String, existingDraftLength: Int = 0): Boolean {
    if (pasted.isEmpty()) return false
    if (pasted.length >= PASTE_TO_ATTACHMENT_THRESHOLD) return true
    val safeExisting = existingDraftLength.coerceAtLeast(0)
    return pasted.length >= PASTE_OVERFLOW_MIN_CHARS &&
        safeExisting + pasted.length >= PASTE_TO_ATTACHMENT_THRESHOLD
}

private data class FenceOpen(val char: Char, val length: Int, val hasLang: Boolean)

private fun parseFenceOpenFast(line: String): FenceOpen? {
    val n = line.length
    var i = 0
    while (i < n && i < 3 && line[i].isWhitespace()) i += 1
    if (i >= n) return null
    val ch = line[i]
    if (ch != '`' && ch != '~') return null
    var j = i
    while (j < n && line[j] == ch) j += 1
    val len = j - i
    if (len < 3) return null
    var infoStart = j
    var infoEnd = n
    while (infoStart < infoEnd && line[infoStart].isWhitespace()) infoStart += 1
    while (infoEnd > infoStart && line[infoEnd - 1].isWhitespace()) infoEnd -= 1
    var hasLang = false
    if (infoStart < infoEnd) {
        hasLang = true
        for (k in infoStart until infoEnd) {
            if (line[k] == '`') {
                hasLang = false
                break
            }
        }
    }
    return FenceOpen(char = ch, length = len, hasLang = hasLang)
}

private fun matchesFenceCloseFast(line: String, fenceChar: Char, fenceLen: Int): Boolean {
    val n = line.length
    var i = 0
    while (i < n && i < 3 && line[i].isWhitespace()) i += 1
    if (i >= n || line[i] != fenceChar) return false
    var j = i
    while (j < n && line[j] == fenceChar) j += 1
    if (j - i < fenceLen) return false
    while (j < n) {
        if (!line[j].isWhitespace()) return false
        j += 1
    }
    return true
}

private fun isAtxHeadingFast(line: String): Boolean {
    val n = line.length
    var i = 0
    while (i < n && i < 3 && line[i].isWhitespace()) i += 1
    if (i >= n || line[i] != '#') return false
    var j = i
    while (j < n && j - i < 6 && line[j] == '#') j += 1
    if (j >= n || !line[j].isWhitespace()) return false
    while (j < n && line[j].isWhitespace()) j += 1
    return j < n
}

private fun isBlockquoteFast(line: String): Boolean {
    val n = line.length
    var i = 0
    while (i < n && line[i].isWhitespace()) i += 1
    if (i >= n || line[i] != '>') return false
    var j = i + 1
    if (j >= n || !line[j].isWhitespace()) return false
    while (j < n && line[j].isWhitespace()) j += 1
    return j < n
}

private fun classifyListLineFast(line: String): Int {
    // Returns 0 = none, 1 = list item, 2 = task list item
    val n = line.length
    var i = 0
    while (i < n && line[i].isWhitespace()) i += 1
    if (i >= n) return 0
    val ch = line[i]
    val isBullet = ch == '-' || ch == '*' || ch == '+'
    var j = i
    if (isBullet) {
        j += 1
    } else if (ch in '0'..'9') {
        while (j < n && j - i < 3 && line[j] in '0'..'9') j += 1
        if (j == i || j >= n || (line[j] != '.' && line[j] != ')')) return 0
        j += 1
    } else {
        return 0
    }
    if (j >= n || !line[j].isWhitespace()) return 0
    while (j < n && line[j].isWhitespace()) j += 1
    if (j >= n) return 0
    if (isBullet && j + 3 < n && line[j] == '[' &&
        (line[j + 1] == ' ' || line[j + 1] == 'x' || line[j + 1] == 'X') &&
        line[j + 2] == ']' && line[j + 3].isWhitespace()
    ) {
        var k = j + 3
        while (k < n && line[k].isWhitespace()) k += 1
        if (k < n) return 2
    }
    return 1
}

fun detectPastedTextFormat(text: String): PastedTextFormat {
    if (text.isBlank()) return PastedTextFormat.TXT

    val sample = if (text.length > FORMAT_SCAN_MAX_CHARS) text.substring(0, FORMAT_SCAN_MAX_CHARS) else text
    val lines = ArrayList<String>(minOf(FORMAT_SCAN_MAX_LINES, 64))
    run {
        var start = 0
        var i = 0
        while (i < sample.length && lines.size < FORMAT_SCAN_MAX_LINES) {
            val ch = sample[i]
            if (ch == '\n' || ch == '\r') {
                lines.add(sample.substring(start, i))
                if (ch == '\r' && i + 1 < sample.length && sample[i + 1] == '\n') {
                    i += 1
                }
                start = i + 1
            }
            i += 1
        }
        if (lines.size < FORMAT_SCAN_MAX_LINES && start <= sample.length) {
            lines.add(sample.substring(start))
        }
    }

    var score = 0
    var scanStartIdx = 0

    // YAML frontmatter: --- at start, at least one key: value line, closing ---
    if (lines.size >= 3 && lines[0].trim() == "---") {
        var hasKv = false
        var closeIdx = -1
        val limit = minOf(lines.size, 32)
        for (idx in 1 until limit) {
            val trimmed = lines[idx].trim()
            if (trimmed == "---" || trimmed == "...") {
                closeIdx = idx
                break
            }
            if (trimmed.isNotEmpty() && RE_YAML_KV.matches(trimmed)) {
                hasKv = true
            }
        }
        if (hasKv && closeIdx > 1) {
            score += 3
            scanStartIdx = closeIdx + 1
        }
    }

    var inFence = false
    var fenceChar = '\u0000'
    var fenceLen = 0
    var openedFences = 0
    var closedFences = 0
    var hasFenceWithLang = false

    var atxHeadings = 0
    var hasTable = false
    var linkCount = 0
    var taskListLines = 0
    var listLines = 0
    var blockquoteLines = 0
    var inlineMatches = 0

    var nonEmptyLines = 0
    var logLikeLines = 0

    for (idx in scanStartIdx until lines.size) {
        val line = lines[idx]
        val trimmed = line.trim()
        if (trimmed.isNotEmpty()) {
            nonEmptyLines += 1
            if (RE_LOG_LINE.containsMatchIn(line)) {
                logLikeLines += 1
            }
        }

        if (inFence) {
            if (matchesFenceCloseFast(line, fenceChar, fenceLen)) {
                inFence = false
                closedFences += 1
            }
            continue
        }

        val openFence = parseFenceOpenFast(line)
        if (openFence != null) {
            inFence = true
            fenceChar = openFence.char
            fenceLen = openFence.length
            openedFences += 1
            if (openFence.hasLang) {
                hasFenceWithLang = true
            }
            continue
        }

        if (trimmed.isEmpty()) continue

        if (isAtxHeadingFast(line)) {
            atxHeadings += 1
        }

        if (!hasTable && idx + 1 < lines.size && line.contains('|') && lines[idx + 1].contains("---") && RE_TABLE_DELIM.matches(lines[idx + 1])) {
            hasTable = true
        }

        if (linkCount < 2 && line.contains("](")) {
            linkCount += RE_MD_LINK_OR_IMG.findAll(line).count()
        }

        val listKind = classifyListLineFast(line)
        if (listKind == 2) {
            taskListLines += 1
            listLines += 1
        } else if (listKind == 1) {
            listLines += 1
        }

        if (isBlockquoteFast(line)) {
            blockquoteLines += 1
        }

        if (inlineMatches < 2) {
            if (line.contains("**")) {
                inlineMatches += RE_INLINE_BOLD.findAll(line).count()
            }
            if (inlineMatches < 2 && line.contains('`')) {
                inlineMatches += RE_INLINE_CODE.findAll(line).count()
            }
        }
    }

    if (closedFences > 0 || hasFenceWithLang) {
        score += 3
    } else if (openedFences > 0) {
        score += 2
    }

    if (atxHeadings >= 2) {
        score += 3
    } else if (atxHeadings == 1) {
        score += 2
    }

    if (hasTable) {
        score += 3
    }

    if (linkCount >= 2) {
        score += 3
    } else if (linkCount == 1) {
        score += 2
    }

    if (taskListLines >= 1) {
        score += 2
    }

    if (listLines >= 3) {
        score += 1
    }

    if (inlineMatches >= 2) {
        score += 1
    }

    if (blockquoteLines >= 2 || (blockquoteLines == 1 && score > 0)) {
        score += 1
    }

    val trimmedStart = sample.trimStart()
    val lowerPrefix = trimmedStart.take(16).lowercase(Locale.ROOT)
    val looksJson = trimmedStart.startsWith("{") || trimmedStart.startsWith("[")
    val looksXmlOrHtml = lowerPrefix.startsWith("<?xml") ||
        lowerPrefix.startsWith("<html") ||
        lowerPrefix.startsWith("<!doctype")
    val looksLikeLogs = nonEmptyLines >= 3 && logLikeLines * 100 >= nonEmptyLines * 40

    if (looksJson || looksXmlOrHtml || looksLikeLogs) {
        return if (score >= 5) PastedTextFormat.MD else PastedTextFormat.TXT
    }
    return if (score >= 3) PastedTextFormat.MD else PastedTextFormat.TXT
}

fun buildPastedTextFileName(
    text: String,
    format: PastedTextFormat,
    existingNames: Collection<String> = emptyList(),
    now: LocalTime = LocalTime.now(),
): String {
    val slug = if (format == PastedTextFormat.MD) extractMarkdownHeadingSlug(text) else null
    val base = if (slug != null && slug.length >= 2) {
        slug
    } else {
        val stamp = String.format(Locale.ROOT, "%02d%02d%02d", now.hour, now.minute, now.second)
        if (format == PastedTextFormat.MD) "pasted-note-$stamp" else "pasted-text-$stamp"
    }

    val ext = format.extension
    val existingLower = existingNames.mapTo(HashSet(existingNames.size)) { it.trim().lowercase(Locale.ROOT) }
    val primary = "$base.$ext"
    if (primary.lowercase(Locale.ROOT) !in existingLower) return primary

    var suffix = 2
    while (true) {
        val candidate = "$base-$suffix.$ext"
        if (candidate.lowercase(Locale.ROOT) !in existingLower) return candidate
        suffix += 1
    }
}

private fun extractMarkdownHeadingSlug(text: String): String? {
    val lines = text.lineSequence().take(60).toList()
    var startIdx = 0
    if (lines.size >= 3 && lines[0].trim() == "---") {
        val limit = minOf(lines.size, 32)
        for (i in 1 until limit) {
            val t = lines[i].trim()
            if (t == "---" || t == "...") {
                startIdx = i + 1
                break
            }
        }
    }

    var nonEmptySeen = 0
    for (i in startIdx until lines.size) {
        val raw = lines[i].trim()
        if (raw.isEmpty()) continue
        nonEmptySeen += 1
        if (nonEmptySeen > 10) break
        val match = RE_ATX_HEADING.matchEntire(raw) ?: continue
        var heading = match.groupValues[1].trim()
        // Strip optional closing ATX hashes (e.g. "## Title ##")
        heading = RE_TRAILING_ATX_HASHES.replace(heading, "").trim()
        // Strip inline markdown links/images, tags, emphasis, and backticks
        heading = RE_INLINE_LINK_STRIP.replace(heading, "$1")
        heading = RE_HTML_TAG_STRIP.replace(heading, " ")
        heading = heading.replace("**", "").replace("__", "").replace("~~", "").replace("*", "").replace("`", "")
        // Sanitize filesystem-unsafe characters and collapse whitespace into hyphens
        heading = RE_SLUG_UNSAFE.replace(heading, " ")
        heading = RE_WHITESPACE_OR_DASH.replace(heading.trim(), "-")
        heading = heading.trim('-', '.')
        if (heading.length > SLUG_MAX_CHARS) {
            var cut = SLUG_MAX_CHARS
            if (cut > 0 && Character.isHighSurrogate(heading[cut - 1])) {
                cut -= 1
            }
            heading = heading.substring(0, cut).trimEnd('-', '.')
        }
        if (heading.length >= 2) return heading
    }
    return null
}

fun countTextLines(text: String): Int {
    if (text.isEmpty()) return 0
    var lines = 1
    var i = 0
    while (i < text.length) {
        val ch = text[i]
        if (ch == '\r') {
            lines += 1
            if (i + 1 < text.length && text[i + 1] == '\n') {
                i += 1
            }
        } else if (ch == '\n') {
            lines += 1
        }
        i += 1
    }
    return lines
}

fun formatCompactCharCount(count: Int): String {
    val safe = count.coerceAtLeast(0)
    return when {
        safe < 1_000 -> safe.toString()
        safe < 100_000 -> {
            val k = safe / 1_000.0
            val formatted = String.format(Locale.ROOT, "%.1f", k)
            val clean = if (formatted.endsWith(".0")) formatted.dropLast(2) else formatted
            "${clean}K"
        }
        safe < 1_000_000 -> "${Math.round(safe / 1_000.0)}K"
        else -> {
            val m = safe / 1_000_000.0
            val formatted = String.format(Locale.ROOT, "%.1f", m)
            val clean = if (formatted.endsWith(".0")) formatted.dropLast(2) else formatted
            "${clean}M"
        }
    }
}

fun isMarkdownAttachment(name: String?, mimeType: String?): Boolean {
    val mimeBase = mimeType?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (mimeBase == "text/markdown" || mimeBase == "text/x-markdown") return true
    val ext = name?.substringAfterLast('.', "")?.trim()?.lowercase(Locale.ROOT).orEmpty()
    return ext in MARKDOWN_EXTENSIONS
}

fun isPreviewableTextAttachment(
    name: String?,
    mimeType: String?,
    isImage: Boolean = false,
    isHtml: Boolean = false,
): Boolean {
    if (isImage || isHtml) return false
    val mimeBase = mimeType?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (mimeBase == "text/html" || mimeBase == "application/xhtml+xml" || mimeBase == "image/svg+xml") {
        return false
    }
    val ext = name?.substringAfterLast('.', "")?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (ext in HTML_EXTENSIONS || ext == "svg") return false
    if (ext.isNotEmpty() && ext in PREVIEWABLE_TEXT_EXTENSIONS) return true
    if (mimeBase.startsWith("text/")) return true
    return mimeBase in PREVIEWABLE_TEXT_APP_MIMES
}

fun attachmentFormatBadge(name: String?, mimeType: String?): String {
    if (isMarkdownAttachment(name, mimeType)) return PastedTextFormat.MD.badgeLabel
    val ext = name?.substringAfterLast('.', "")?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (ext == "txt" || ext.isEmpty()) return PastedTextFormat.TXT.badgeLabel
    return if (ext.length <= 4) ext.uppercase(Locale.ROOT) else PastedTextFormat.TXT.badgeLabel
}

fun projectedRevertedDraftLength(pastedText: String, currentDraftLength: Int = 0): Int {
    val safeDraft = currentDraftLength.coerceAtLeast(0)
    if (pastedText.isEmpty()) return safeDraft
    val sep = if (safeDraft > 0) 2 else 0
    return safeDraft + sep + pastedText.length
}

fun canRevertPastedTextToDraft(pastedText: String, currentDraftLength: Int = 0): Boolean {
    if (pastedText.isEmpty()) return false
    return projectedRevertedDraftLength(pastedText, currentDraftLength) <= COMPOSER_REVERT_MAX_CHARS
}

fun mergeRevertedTextIntoDraft(currentDraft: String, revertedText: String): String {
    if (currentDraft.isEmpty()) return revertedText
    if (revertedText.isEmpty()) return currentDraft
    return when {
        currentDraft.endsWith("\n\n") -> currentDraft + revertedText
        currentDraft.endsWith("\n") -> "$currentDraft\n$revertedText"
        else -> "$currentDraft\n\n$revertedText"
    }
}

internal fun findActiveMentionRange(
    text: CharSequence,
    maxLookback: Int = MENTION_SCAN_MAX_LOOKBACK,
): Pair<IntRange, String>? {
    val len = text.length
    if (len == 0) return null
    val floor = (len - maxLookback).coerceAtLeast(0)
    var idx = len - 1
    while (idx >= floor) {
        val ch = text[idx]
        if (ch.isWhitespace()) return null
        if (ch == '@') {
            if (idx > 0 && !text[idx - 1].isWhitespace()) return null
            val query = text.subSequence(idx + 1, len).toString()
            return (idx..len) to query
        }
        idx -= 1
    }
    return null
}

internal fun extractSlashQueryBounded(text: CharSequence, dismissedForText: String?): String? {
    val len = text.length
    if (len == 0 || text[0] != '/' || len > 128) return null
    if (dismissedForText != null && dismissedForText.length == len && text.contentEquals(dismissedForText)) {
        return null
    }
    for (i in 1 until len) {
        if (text[i].isWhitespace()) return null
    }
    return text.subSequence(1, len).toString()
}
