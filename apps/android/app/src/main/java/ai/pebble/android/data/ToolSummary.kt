package ai.pebble.android.data
import java.util.Locale
internal enum class ToolSummaryCategory {
    READ,
    EDIT,
    RUN,
    SEARCH,
    OTHER,
}
private val SUMMARY_READ_TOOLS = setOf("read", "read_file", "view_file", "view_file_outline", "view_code_item", "cat", "ls", "list_dir", "list_directory", "read_memory", "recall_session", "recall_memory", "node_file", "read_terminal", "command_status", "get_file", "fetch", "web_fetch", "read_resource"); private val SUMMARY_EDIT_TOOLS = setOf("edit", "edit_file", "write", "write_file", "write_to_file", "multi_edit", "replace_file_content", "multi_replace_file_content", "notebook_edit", "file_change", "apply_patch", "save_memory", "patch", "create_file", "delete_file"); private val SUMMARY_RUN_TOOLS = setOf("run_command", "bash", "shell", "shell_command", "exec", "exec_command", "terminal", "node_exec", "run_in_terminal", "send_command_input", "command"); private val SUMMARY_SEARCH_TOOLS = setOf("grep", "grep_search", "search", "search_web", "web_search", "search_history", "find", "find_by_name", "glob", "ripgrep", "rg", "fd", "list_resources")
private const val TOOL_CATEGORY_CACHE_MAX = 256
private val toolCategoryCache = object : LinkedHashMap<String, ToolSummaryCategory>(TOOL_CATEGORY_CACHE_MAX, 0.75f, true) {
    override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ToolSummaryCategory>?): Boolean = size > TOOL_CATEGORY_CACHE_MAX
}
internal fun classifyToolName(raw: String): ToolSummaryCategory {
    if (raw.isEmpty()) return ToolSummaryCategory.OTHER
    synchronized(toolCategoryCache) { toolCategoryCache[raw]?.let { return it } }
    val cat = classifyToolNameUncached(raw)
    synchronized(toolCategoryCache) { toolCategoryCache[raw] = cat }
    return cat
}
internal fun classifyToolNameUncached(raw: String): ToolSummaryCategory {
    val n = raw.length
    var start = 0
    var end = n
    while (start < end && raw[start].isWhitespace()) start += 1
    while (end > start && raw[end - 1].isWhitespace()) end -= 1
    if (start >= end) return ToolSummaryCategory.OTHER
    for (i in end - 1 downTo start) {
        if (raw[i] == '\u00d7') {
            end = i
            while (end > start && raw[end - 1].isWhitespace()) end -= 1
            break
        }
    }
    if (start >= end) return ToolSummaryCategory.OTHER
    for (i in end - 2 downTo start) {
        if (raw[i] == '_' && raw[i + 1] == '_') {
            start = i + 2
            break
        }
    }
    for (i in end - 1 downTo start) {
        val c = raw[i]
        if (c == '/' || c == ':' || c == '.') {
            start = i + 1
            break
        }
    }
    if (start >= end) return ToolSummaryCategory.OTHER
    var needsTransform = false
    for (i in start until end) {
        val c = raw[i]
        if (c in 'A'..'Z' || c == '-' || c == ' ' || c.code > 127) {
            needsTransform = true
            break
        }
    }
    val s = if (!needsTransform) {
        if (start == 0 && end == n) raw else raw.substring(start, end)
    } else {
        val len = end - start
        val chars = CharArray(len)
        var nonAscii = false
        for (i in 0 until len) {
            val c = raw[start + i]
            if (c.code > 127) {
                nonAscii = true
                break
            }
            chars[i] = when {
                c in 'A'..'Z' -> (c.code + 32).toChar()
                c == '-' || c == ' ' -> '_'
                else -> c
            }
        }
        if (nonAscii) {
            raw.substring(start, end).lowercase(Locale.ROOT).replace('-', '_').replace(' ', '_')
        } else {
            String(chars)
        }
    }
    return when {
        s in SUMMARY_READ_TOOLS -> ToolSummaryCategory.READ
        s in SUMMARY_EDIT_TOOLS -> ToolSummaryCategory.EDIT
        s in SUMMARY_RUN_TOOLS -> ToolSummaryCategory.RUN
        s in SUMMARY_SEARCH_TOOLS -> ToolSummaryCategory.SEARCH
        s.contains("read") || s.contains("view_file") || s.contains("list_dir") -> ToolSummaryCategory.READ
        s.contains("edit") || s.contains("write") || s.contains("patch") -> ToolSummaryCategory.EDIT
        s.contains("bash") || s.contains("shell") || s.contains("exec") || s.contains("command") -> ToolSummaryCategory.RUN
        s.contains("grep") || s.contains("search") || s.contains("glob") || s.contains("find") -> ToolSummaryCategory.SEARCH
        else -> ToolSummaryCategory.OTHER
    }
}
private fun isRegexAsciiWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
internal fun normalizeToolLabel(raw: String): String {
    val n = raw.length
    if (n == 0) return ""
    var start = 0
    while (start < n && raw[start] <= ' ') start++
    if (start == n) return ""
    var end = n
    while (end > start && raw[end - 1] <= ' ') end--
    var needsCollapse = false
    var prevSpace = false
    for (i in start until end) {
        val c = raw[i]
        if (c == ' ') {
            if (prevSpace) { needsCollapse = true; break }
            prevSpace = true
        } else if (isRegexAsciiWs(c)) {
            needsCollapse = true
            break
        } else {
            prevSpace = false
        }
    }
    if (!needsCollapse) {
        return if (start == 0 && end == n) raw else raw.substring(start, end)
    }
    val sb = StringBuilder(end - start)
    var inWs = false
    for (i in start until end) {
        val c = raw[i]
        if (isRegexAsciiWs(c)) {
            if (!inWs) {
                sb.append(' ')
                inWs = true
            }
        } else {
            sb.append(c)
            inWs = false
        }
    }
    return sb.toString()
}
private const val MAX_TOOL_CHIP_PATH_CHARS = 36
private fun isShellCommandToolLabel(s: String): Boolean {
    for (i in 0 until s.length) {
        when (s[i]) {
            ' ', '\t', '\n', '\r', '|', ';', '&', '>', '<', '$', '\'', '"', '`' -> return true
        }
    }
    return false
}
private fun extractPrimaryCommand(cmd: String): String {
    var quote = '\u0000'
    var cut = -1
    var i = 0
    while (i < cmd.length) {
        val c = cmd[i]
        if (quote == '\'') {
            if (c == '\'') quote = '\u0000'
            i += 1
            continue
        }
        if (quote == '"') {
            if (c == '\\' && i + 1 < cmd.length) {
                i += 2
                continue
            }
            if (c == '"') quote = '\u0000'
            i += 1
            continue
        }
        if (c == '\'' || c == '"') {
            quote = c
            i += 1
            continue
        }
        if (c == '|' || c == ';' || c == '&') {
            cut = i
            break
        }
        if (c == '>') {
            cut = if (i > 1 && cmd[i - 1] == '2' && cmd[i - 2] <= ' ') i - 1 else i
            break
        }
        i += 1
    }
    if (cut > 0) {
        val head = cmd.substring(0, cut).trim()
        if (head.isNotEmpty()) return head
    }
    return cmd
}
private const val TOOL_CHIP_LABEL_CACHE_MAX = 256
private val toolChipLabelCache = object : LinkedHashMap<String, String>(TOOL_CHIP_LABEL_CACHE_MAX, 0.75f, true) {
    override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, String>?): Boolean = size > TOOL_CHIP_LABEL_CACHE_MAX
}
internal fun formatToolChipLabel(raw: String): String {
    if (raw.isEmpty()) return ""
    synchronized(toolChipLabelCache) { toolChipLabelCache[raw]?.let { return it } }
    val formatted = formatToolChipLabelUncached(raw)
    synchronized(toolChipLabelCache) { toolChipLabelCache[raw] = formatted }
    return formatted
}
private fun formatToolChipLabelUncached(raw: String): String {
    val normalized = normalizeToolLabel(raw)
    if (normalized.isEmpty()) return ""
    var body = normalized
    var suffix = ""
    val mulIdx = normalized.lastIndexOf('\u00d7')
    if (mulIdx > 0) {
        val tail = normalized.substring(mulIdx + 1).trim()
        val parsed = tail.toIntOrNull()
        if (parsed != null && parsed > 0 && parsed.toString() == tail) {
            body = normalized.substring(0, mulIdx).trim()
            suffix = " \u00d7$parsed"
        }
    }
    var treatedAsFile = false
    if (body.length > 5 && body.substring(0, 5).equals("file ", ignoreCase = true)) {
        val stripped = body.substring(5).trim()
        val dotIdx = stripped.lastIndexOf('.')
        val hasExt = dotIdx > 0 && (stripped.length - dotIdx - 1) in 1..12
        if (stripped.isNotEmpty() && (stripped.contains('/') || stripped.contains('\\') || stripped.startsWith('.') || stripped.startsWith('~') || hasExt)) {
            body = stripped
            treatedAsFile = true
        }
    }
    if (!treatedAsFile && isShellCommandToolLabel(body)) {
        return extractPrimaryCommand(body) + suffix
    }
    if (body.contains('/') || body.contains('\\')) {
        var end = body.length
        var lastStart = -1
        var lastEnd = -1
        var prevStart = -1
        var prevEnd = -1
        var pos = end - 1
        while (pos >= 0) {
            val c = body[pos]
            if (c == '/' || c == '\\') {
                val segStart = pos + 1
                if (segStart < end) {
                    val len = end - segStart
                    val isDot = (len == 1 && body[segStart] == '.') || (len == 2 && body[segStart] == '.' && body[segStart + 1] == '.')
                    if (!isDot) {
                        if (lastStart < 0) {
                            lastStart = segStart
                            lastEnd = end
                        } else {
                            prevStart = segStart
                            prevEnd = end
                            break
                        }
                    }
                }
                end = pos
            }
            pos -= 1
        }
        if (prevStart < 0 && end > 0) {
            val isDot = (end == 1 && body[0] == '.') || (end == 2 && body[0] == '.' && body[1] == '.')
            if (!isDot) {
                if (lastStart < 0) {
                    lastStart = 0
                    lastEnd = end
                } else {
                    prevStart = 0
                    prevEnd = end
                }
            }
        }
        if (lastStart >= 0) {
            val fileLen = lastEnd - lastStart
            body = if (prevStart >= 0) {
                val prevLen = prevEnd - prevStart
                if (prevLen + 1 + fileLen <= MAX_TOOL_CHIP_PATH_CHARS) {
                    buildString(prevLen + 1 + fileLen) {
                        append(body, prevStart, prevEnd)
                        append('/')
                        append(body, lastStart, lastEnd)
                    }
                } else {
                    body.substring(lastStart, lastEnd)
                }
            } else {
                body.substring(lastStart, lastEnd)
            }
        }
    }
    return body + suffix
}
internal fun aggregateToolChips(steps: List<LiveTurnStep>, fallbackTools: List<String>? = null): List<String> {
    if (steps.isNotEmpty()) {
        val counts = LinkedHashMap<String, Int>(steps.size)
        for (i in steps.indices) {
            val name = normalizeToolLabel(steps[i].tool)
            if (name.isEmpty()) continue
            counts[name] = (counts[name] ?: 0) + 1
        }
        if (counts.isEmpty()) return emptyList()
        val out = ArrayList<String>(counts.size)
        for ((name, n) in counts) {
            out.add(if (n > 1) "$name \u00d7$n" else name)
        }
        return out
    }
    val fallback = fallbackTools ?: return emptyList()
    if (fallback.isEmpty()) return emptyList()
    val out = ArrayList<String>(fallback.size)
    for (i in fallback.indices) {
        val name = normalizeToolLabel(fallback[i])
        if (name.isNotEmpty()) out.add(name)
    }
    return out
}
internal fun formatToolSummary(tools: List<String>?, t: (String, Map<String, Any>) -> String): String {
    if (tools.isNullOrEmpty()) return ""
    var readCount = 0; var editCount = 0; var runCount = 0; var searchCount = 0; var otherCount = 0
    for (i in tools.indices) {
        val raw = tools[i]
        val len = raw.length
        var start = 0
        while (start < len && raw[start].isWhitespace()) start += 1
        var end = len
        while (end > start && raw[end - 1].isWhitespace()) end -= 1
        if (start >= end) continue
        var idx = -1
        for (j in end - 1 downTo start) {
            if (raw[j] == '\u00d7') {
                idx = j
                break
            }
        }
        val name: String
        val count: Int
        if (idx >= 0) {
            var nameEnd = idx
            while (nameEnd > start && raw[nameEnd - 1].isWhitespace()) nameEnd -= 1
            if (nameEnd <= start) continue
            name = raw.substring(start, nameEnd)
            var numStart = idx + 1
            while (numStart < end && raw[numStart].isWhitespace()) numStart += 1
            var parsed = 0
            var validNum = numStart < end
            if (validNum) {
                for (k in numStart until end) {
                    val ch = raw[k]
                    if (ch !in '0'..'9') {
                        validNum = false
                        break
                    }
                    val digit = ch - '0'
                    if (parsed > (Int.MAX_VALUE - digit) / 10) {
                        validNum = false
                        break
                    }
                    parsed = parsed * 10 + digit
                }
            }
            count = if (validNum && parsed > 0) parsed else 1
        } else {
            name = if (start == 0 && end == len) raw else raw.substring(start, end)
            count = 1
        }
        when (classifyToolName(name)) {
            ToolSummaryCategory.READ -> readCount += count
            ToolSummaryCategory.EDIT -> editCount += count
            ToolSummaryCategory.RUN -> runCount += count
            ToolSummaryCategory.SEARCH -> searchCount += count
            ToolSummaryCategory.OTHER -> otherCount += count
        }
    }
    val parts = ArrayList<String>(5)
    if (readCount > 0) parts.add(if (readCount == 1) t("toolSummaryReadOne", emptyMap()) else t("toolSummaryRead", mapOf("count" to readCount)))
    if (editCount > 0) parts.add(if (editCount == 1) t("toolSummaryEditOne", emptyMap()) else t("toolSummaryEdit", mapOf("count" to editCount)))
    if (runCount > 0) parts.add(if (runCount == 1) t("toolSummaryRunOne", emptyMap()) else t("toolSummaryRun", mapOf("count" to runCount)))
    if (searchCount > 0) parts.add(if (searchCount == 1) t("toolSummarySearchOne", emptyMap()) else t("toolSummarySearch", mapOf("count" to searchCount)))
    if (otherCount > 0) parts.add(if (otherCount == 1) t("toolSummaryOtherOne", emptyMap()) else t("toolSummaryOther", mapOf("count" to otherCount)))
    if (parts.isEmpty()) return ""
    val joined = if (parts.size == 1) parts[0] else parts.joinToString(t("toolSummaryListSep", emptyMap()))
    return joined.replaceFirstChar { ch -> if (ch.isLowerCase()) ch.titlecase(Locale.ROOT) else ch.toString() }
}
