package ai.pebble.android.ui.chat
import androidx.compose.animation.animateColorAsState
import androidx.compose.runtime.Immutable
import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Icon; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalHapticFeedback; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.ui.desktop.PebbleMotion; import ai.pebble.android.ui.desktop.rememberPebbleReducedMotion; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.copyToClipboard; import kotlinx.coroutines.delay; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.contentOrNull
@Immutable data class ParsedChatError(val source: String?, val code: String?, val summary: String, val raw: String, val hasDetails: Boolean, val routineName: String? = null, val routineKind: String? = null, val taskKind: String? = null, val interruptedShutdown: Boolean = false)
private const val SUMMARY_MAX = 180
private const val CHAT_ERROR_CACHE_MAX = 128
private val chatErrorCache = object : LinkedHashMap<String, ParsedChatError>(CHAT_ERROR_CACHE_MAX, 0.75f, true) {
    override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ParsedChatError>?): Boolean = size > CHAT_ERROR_CACHE_MAX
}
internal fun clearChatErrorCache() { synchronized(chatErrorCache) { chatErrorCache.clear() } }
private val HTTP_PHRASE_SUFFIXES = arrayOf(
    "Bad Request",
    "Unauthorized",
    "Forbidden",
    "Not Found",
    "Too Many Requests",
    "Internal Server Error",
    "Bad Gateway",
    "Service Unavailable",
    "Gateway Timeout",
)
private val JSON_ERROR_KEYS = arrayOf("message", "detail", "error_description")
private fun isRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
private fun isRegexWordChar(c: Char): Boolean = c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '_'
private fun isHarnessChar(c: Char): Boolean = c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '_' || c == '.' || c == '-'
internal fun findInlineHttpCodeFast(s: String): String? {
    val n = s.length
    var i = 0
    while (i + 7 <= n) {
        val c = s[i]
        val isH = c == 'h' || c == 'H'
        val isS = c == 's' || c == 'S'
        if ((isH || isS) && (i == 0 || !isRegexWordChar(s[i - 1]))) {
            var p = -1
            if (isH && s.regionMatches(i, "HTTP", 0, 4, ignoreCase = true)) {
                p = i + 4
            } else if (isS && i + 9 <= n && s.regionMatches(i, "status", 0, 6, ignoreCase = true)) {
                p = i + 6
                val wsStart = p
                while (p < n && isRegexWs(s[p])) p += 1
                if (p > wsStart && p + 4 <= n && s.regionMatches(p, "code", 0, 4, ignoreCase = true)) {
                    p += 4
                } else {
                    p = wsStart
                }
            }
            if (p > 0) {
                while (p < n && isRegexWs(s[p])) p += 1
                if (p < n && s[p] == ':') {
                    p += 1
                    while (p < n && isRegexWs(s[p])) p += 1
                }
                if (p + 3 <= n) {
                    val d0 = s[p]
                    if ((d0 == '4' || d0 == '5') && s[p + 1] in '0'..'9' && s[p + 2] in '0'..'9') {
                        val end = p + 3
                        if (end == n || !isRegexWordChar(s[end])) {
                            return s.substring(p, end)
                        }
                    }
                }
            }
        }
        i += 1
    }
    return null
}
internal fun findPhraseHttpCodeFast(s: String): String? {
    val n = s.length
    var i = 0
    while (i + 13 <= n) {
        val d0 = s[i]
        if ((d0 == '4' || d0 == '5') && s[i + 1] in '0'..'9' && s[i + 2] in '0'..'9' &&
            (i == 0 || !isRegexWordChar(s[i - 1]))
        ) {
            var p = i + 3
            val wsStart = p
            while (p < n && isRegexWs(s[p])) p += 1
            if (p > wsStart && p < n) {
                for (phrase in HTTP_PHRASE_SUFFIXES) {
                    val pLen = phrase.length
                    if (p + pLen <= n && s.regionMatches(p, phrase, 0, pLen, ignoreCase = true)) {
                        val end = p + pLen
                        if (end == n || !isRegexWordChar(s[end])) {
                            return s.substring(i, i + 3)
                        }
                    }
                }
            }
        }
        i += 1
    }
    return null
}
private fun unescapeJsonFallbackFast(s: String): String {
    if (s.indexOf('\\') < 0) return s.trim()
    val n = s.length
    val sb = StringBuilder(n)
    var i = 0
    while (i < n) {
        val c = s[i]
        if (c == '\\' && i + 1 < n) {
            val next = s[i + 1]
            if (next == '"') {
                sb.append('"')
                i += 2
                continue
            } else if (next == 'n') {
                sb.append(' ')
                i += 2
                continue
            }
        }
        sb.append(c)
        i += 1
    }
    return sb.toString().trim()
}
private fun scanQuotedRoutineName(s: String, openQuote: Int): Pair<String, Int>? {
    val n = s.length
    if (openQuote >= n || s[openQuote] != '"') return null
    val contentStart = openQuote + 1
    var i = contentStart
    var hasEscape = false
    while (i < n) {
        val c = s[i]
        if (c == '\n') return null
        if (c == '"') {
            val rawName = if (!hasEscape) {
                s.substring(contentStart, i)
            } else {
                val sb = StringBuilder(i - contentStart)
                var p = contentStart
                while (p < i) {
                    val ch = s[p]
                    if (ch == '\\' && p + 1 < i) {
                        val esc = s[p + 1]
                        if (esc == '"' || esc == '\\') {
                            sb.append(esc)
                        } else {
                            sb.append('\\').append(esc)
                        }
                        p += 2
                        continue
                    }
                    sb.append(ch)
                    p += 1
                }
                sb.toString()
            }
            val trimmed = rawName.trim()
            if (trimmed.isEmpty()) return null
            return trimmed to (i + 1)
        }
        if (c == '\\') {
            hasEscape = true
            i += 1
            if (i >= n || s[i] == '\n') return null
        }
        i += 1
    }
    return null
}
private fun matchRoutinePrefix(s: String): Triple<String, String, Int>? {
    val n = s.length
    if (n < 18) return null
    val first = s[0]
    if (first == 'r' || first == 'R') {
        if (!s.regionMatches(0, "routine", 0, 7, ignoreCase = true)) return null
        var i = 7
        val ws1 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws1) return null
        val quoted = scanQuotedRoutineName(s, i) ?: return null
        i = quoted.second
        val ws2 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws2 || i + 6 > n || !s.regionMatches(i, "failed", 0, 6, ignoreCase = true)) return null
        i += 6
        while (i < n && isRegexWs(s[i])) i += 1
        if (i >= n || s[i] != ':') return null
        i += 1
        while (i < n && isRegexWs(s[i])) i += 1
        return Triple("failed", quoted.first, i)
    } else if (first == 'a' || first == 'A') {
        if (n < 34 || !s.regionMatches(0, "auto-healed", 0, 11, ignoreCase = true)) return null
        var i = 11
        val ws1 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws1 || i + 7 > n || !s.regionMatches(i, "routine", 0, 7, ignoreCase = true)) return null
        i += 7
        val ws2 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws2) return null
        val quoted = scanQuotedRoutineName(s, i) ?: return null
        i = quoted.second
        val ws3 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws3 || i + 5 > n || !s.regionMatches(i, "after", 0, 5, ignoreCase = true)) return null
        i += 5
        val ws4 = i
        while (i < n && isRegexWs(s[i])) i += 1
        if (i == ws4 || i + 5 > n || !s.regionMatches(i, "error", 0, 5, ignoreCase = true)) return null
        i += 5
        while (i < n && isRegexWs(s[i])) i += 1
        if (i >= n || s[i] != ':') return null
        i += 1
        while (i < n && isRegexWs(s[i])) i += 1
        return Triple("auto_healed", quoted.first, i)
    }
    return null
}
private fun matchEnExecPrefix(s: String): Pair<Int, Boolean>? {
    val n = s.length
    if (n < 17 || !s.regionMatches(0, "execution failed", 0, 16, ignoreCase = true)) return null
    var i = 16
    while (i < n && isRegexWs(s[i])) i += 1
    var hadCtx = false
    if (i < n && s[i] == '(') {
        val open = i
        var j = open + 1
        while (j < n && s[j] != ')' && s[j] != '\n') j += 1
        val innerLen = j - open - 1
        if (j < n && s[j] == ')' && innerLen in 1..120) {
            hadCtx = true
            i = j + 1
            while (i < n && isRegexWs(s[i])) i += 1
        } else {
            return null
        }
    }
    if (i >= n || s[i] != ':') return null
    i += 1
    while (i < n && isRegexWs(s[i])) i += 1
    return i to hadCtx
}
private fun matchZhExecPrefix(s: String): Pair<Int, Boolean>? {
    val n = s.length
    if (n < 5 || !s.startsWith("执行失败")) return null // i18n:allow-cjk
    var i = 4
    while (i < n && isRegexWs(s[i])) i += 1
    var hadCtx = false
    if (i < n && (s[i] == '\uFF08' || s[i] == '(')) {
        val open = i
        var j = open + 1
        while (j < n && s[j] != '\uFF09' && s[j] != ')' && s[j] != '\n') j += 1
        val innerLen = j - open - 1
        if (j < n && (s[j] == '\uFF09' || s[j] == ')') && innerLen in 1..120) {
            hadCtx = true
            i = j + 1
        } else {
            return null
        }
    }
    if (i >= n || (s[i] != '\uFF1A' && s[i] != ':')) return null
    i += 1
    while (i < n && isRegexWs(s[i])) i += 1
    return i to hadCtx
}
private fun matchHarnessPrefix(s: String): Pair<String, Int>? {
    val n = s.length
    var i = 0
    while (i < n && isHarnessChar(s[i])) i += 1
    if (i == 0) return null
    val srcEnd = i
    val ws1 = i
    while (i < n && isRegexWs(s[i])) i += 1
    if (i == ws1 || i + 6 > n || !s.regionMatches(i, "failed", 0, 6, ignoreCase = true)) return null
    i += 6
    val ws2 = i
    while (i < n && isRegexWs(s[i])) i += 1
    if (i == ws2 || i + 3 > n || !s.regionMatches(i, "for", 0, 3, ignoreCase = true)) return null
    i += 3
    val ws3 = i
    while (i < n && isRegexWs(s[i])) i += 1
    if (i == ws3 || i + 3 > n || !s.regionMatches(i, "bot", 0, 3, ignoreCase = true)) return null
    i += 3
    val ws4 = i
    while (i < n && isRegexWs(s[i])) i += 1
    if (i == ws4 || i >= n || s[i] != '"') return null
    i += 1
    val quoteStart = i
    while (i < n && s[i] != '"' && s[i] != '\n') i += 1
    if (i == quoteStart || i >= n || s[i] != '"') return null
    i += 1
    while (i < n && isRegexWs(s[i])) i += 1
    if (i >= n || s[i] != ':') return null
    i += 1
    while (i < n && isRegexWs(s[i])) i += 1
    return s.substring(0, srcEnd).lowercase() to i
}
private data class TrailingHttpMatch(val matchStart: Int, val code: String, val hadSubcode: Boolean)
private fun matchTrailingHttp(s: String): TrailingHttpMatch? {
    var end = s.length
    while (end > 0 && isRegexWs(s[end - 1])) end -= 1
    if (end < 10 || s[end - 1] != ')') return null
    val closeIdx = end - 1
    val openIdx = s.lastIndexOf('(', closeIdx - 1)
    if (openIdx < 0) return null
    for (k in openIdx + 1 until closeIdx) {
        val c = s[k]
        if (c == '\n' || c == ')') return null
    }
    var i = openIdx + 1
    if (i + 4 >= closeIdx || !s.regionMatches(i, "HTTP", 0, 4, ignoreCase = true)) return null
    i += 4
    val wsStart = i
    while (i < closeIdx && isRegexWs(s[i])) i += 1
    if (i == wsStart || i + 3 > closeIdx) return null
    val d0 = s[i]; val d1 = s[i + 1]; val d2 = s[i + 2]
    if (d0 !in '1'..'5' || d1 !in '0'..'9' || d2 !in '0'..'9') return null
    val code = "HTTP $d0$d1$d2"
    i += 3
    var hadSubcode = false
    if (i != closeIdx) {
        if (s[i] != ',') return null
        i += 1
        while (i < closeIdx && isRegexWs(s[i])) i += 1
        if (i >= closeIdx) return null
        var subEnd = closeIdx
        while (subEnd > i && s[subEnd - 1].isWhitespace()) subEnd -= 1
        hadSubcode = subEnd > i
    }
    var matchStart = openIdx
    while (matchStart > 0 && isRegexWs(s[matchStart - 1])) matchStart -= 1
    return TrailingHttpMatch(matchStart = matchStart, code = code, hadSubcode = hadSubcode)
}
private fun isGenericFirstLine(line: String): Boolean {
    val n = line.length
    if (n == 5 && line.regionMatches(0, "error", 0, 5, ignoreCase = true)) return true
    if (n == 6 && line.regionMatches(0, "error:", 0, 6, ignoreCase = true)) return true
    if (n == 14 && line.regionMatches(0, "command failed", 0, 14, ignoreCase = true)) return true
    if (n > 12 && line.regionMatches(0, "exit status ", 0, 12, ignoreCase = true)) {
        for (i in 12 until n) if (line[i] !in '0'..'9') return false
        return true
    }
    if (n > 25 && line.regionMatches(0, "process exited with code ", 0, 25, ignoreCase = true)) {
        for (i in 25 until n) if (line[i] !in '0'..'9') return false
        return true
    }
    return false
}
private fun extractJsonMessageFallbackFast(slice: String): String? {
    val n = slice.length
    var pos = 0
    while (pos < n) {
        val keyIdx = slice.indexOf("\"message\"", pos)
        if (keyIdx < 0) return null
        var i = keyIdx + 9
        while (i < n && isRegexWs(slice[i])) i += 1
        if (i < n && slice[i] == ':') {
            i += 1
            while (i < n && isRegexWs(slice[i])) i += 1
            if (i < n && slice[i] == '"') {
                val valStart = i + 1
                var j = valStart
                while (j < n) {
                    val c = slice[j]
                    if (c == '\\') { j += 2; continue }
                    if (c == '"') break
                    j += 1
                }
                if (j > valStart && j < n && slice[j] == '"') {
                    return slice.substring(valStart, j)
                }
            }
        }
        pos = keyIdx + 9
    }
    return null
}
private fun collapseWhitespaceFast(text: String): String {
    val len = text.length
    var start = 0
    var end = len
    while (start < end && text[start].isWhitespace()) start += 1
    while (end > start && text[end - 1].isWhitespace()) end -= 1
    if (start >= end) return ""
    var needsCollapse = false
    var prevWs = false
    for (i in start until end) {
        val ch = text[i]
        if (ch.isWhitespace()) {
            if (prevWs || ch != ' ') { needsCollapse = true; break }
            prevWs = true
        } else {
            prevWs = false
        }
    }
    if (!needsCollapse) return if (start == 0 && end == len) text else text.substring(start, end)
    val sb = StringBuilder(end - start)
    prevWs = false
    for (i in start until end) {
        val ch = text[i]
        if (ch.isWhitespace()) {
            if (!prevWs) sb.append(' ')
            prevWs = true
        } else {
            sb.append(ch)
            prevWs = false
        }
    }
    return sb.toString()
}
private fun hasHttp4xxOr5xxDigits(s: String): Boolean {
    val limit = s.length - 2
    var i = 0
    while (i < limit) {
        val ch = s[i]
        if ((ch == '4' || ch == '5') && s[i + 1] in '0'..'9' && s[i + 2] in '0'..'9') {
            return true
        }
        i += 1
    }
    return false
}
private fun extractJsonErrorMessage(text: String): String? {
    val start = text.indexOf('{')
    if (start < 0) return null
    val end = text.lastIndexOf('}')
    if (end <= start) return null
    val slice = text.substring(start, end + 1)
    val parsedObj = runCatching { HubJson.parseToJsonElement(slice) as? JsonObject }.getOrNull()
    if (parsedObj != null) {
        val errElem = parsedObj["error"]
        if (errElem is JsonObject) {
            val msg = (errElem["message"] as? JsonPrimitive)?.contentOrNull?.trim()
            if (!msg.isNullOrEmpty()) return msg
        }
        if (errElem is JsonPrimitive && errElem.isString) {
            val msg = errElem.content.trim()
            if (msg.isNotEmpty()) return msg
        }
        for (key in JSON_ERROR_KEYS) {
            val v = (parsedObj[key] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()
            if (!v.isNullOrEmpty()) return v
        }
    }
    val fallback = extractJsonMessageFallbackFast(slice)
    if (!fallback.isNullOrEmpty()) {
        val unescaped = unescapeJsonFallbackFast(fallback)
        if (unescaped.length >= 4) return unescaped
    }
    return null
}
private fun shortenSingleLine(text: String): Pair<String, Boolean> {
    val normalized = collapseWhitespaceFast(text)
    if (normalized.length <= SUMMARY_MAX) { return normalized to false }
    val wLen = (SUMMARY_MAX + 2).coerceAtMost(normalized.length)
    var i = 0
    while (i < wLen) {
        val ch = normalized[i]
        var punctEnd = -1
        if (ch == '\u3002' || ch == '\uFF1F' || ch == '\uFF01') {
            punctEnd = i + 1
        } else if ((ch == '?' || ch == '!') && i + 1 < wLen && isRegexWs(normalized[i + 1])) {
            punctEnd = i + 1
        } else if (ch == '.' && i + 1 < wLen && isRegexWs(normalized[i + 1])) {
            var j = i + 1
            while (j < wLen && isRegexWs(normalized[j])) j += 1
            if (j < wLen) {
                val nextCh = normalized[j]
                if (nextCh in 'A'..'Z' || nextCh in '\u4E00'..'\u9FFF') {
                    punctEnd = i + 1
                }
            }
        }
        if (punctEnd in 24..SUMMARY_MAX) {
            return normalized.substring(0, punctEnd).trim() to true
        }
        i += 1
    }
    val semiIdx = normalized.indexOf("; ")
    if (semiIdx in 32..SUMMARY_MAX) { return "${normalized.substring(0, semiIdx).trim()}…" to true }
    val spaceIdx = normalized.lastIndexOf(' ', SUMMARY_MAX)
    if (spaceIdx >= 120) { return "${normalized.substring(0, spaceIdx).trim()}…" to true }
    return "${normalized.substring(0, SUMMARY_MAX).trim()}…" to true
}
fun parseChatError(input: String): ParsedChatError {
    if (input.length <= 2048) {
        synchronized(chatErrorCache) { chatErrorCache[input]?.let { return it } }
        val computed = parseChatErrorUncached(input)
        synchronized(chatErrorCache) { chatErrorCache[input] = computed }
        return computed
    }
    return parseChatErrorUncached(input)
}
internal fun parseChatErrorUncached(input: String): ParsedChatError {
    val raw = input.trim()
    if (raw.isEmpty()) { return ParsedChatError(source = null, code = null, summary = "", raw = "", hasDetails = false) }
    var rest = raw
    var strippedContext = false
    var routineName: String? = null
    var routineKind: String? = null
    var taskKind: String? = null
    val rtMatch = matchRoutinePrefix(rest)
    if (rtMatch != null) {
        routineKind = rtMatch.first
        routineName = rtMatch.second
        rest = rest.substring(rtMatch.third).trim()
    } else if (rest.startsWith("task failed:", ignoreCase = true)) {
        taskKind = "failed"
        rest = rest.substring("task failed:".length).trim()
    } else if (rest.startsWith("task cancelled:", ignoreCase = true)) {
        taskKind = "cancelled"
        rest = rest.substring("task cancelled:".length).trim()
    }
    val enExec = matchEnExecPrefix(rest)
    if (enExec != null) {
        if (enExec.second) { strippedContext = true }
        rest = rest.substring(enExec.first).trim()
    } else {
        val zhExec = matchZhExecPrefix(rest)
        if (zhExec != null) {
            if (zhExec.second) { strippedContext = true }
            rest = rest.substring(zhExec.first).trim()
        }
    }
    var source: String? = null
    if (rest.indexOf('"') >= 0 && rest.indexOf(':') > 0) {
        val harnessMatch = matchHarnessPrefix(rest)
        if (harnessMatch != null) {
            source = harnessMatch.first
            rest = rest.substring(harnessMatch.second).trim()
        }
    }
    var code: String? = null
    var hadTrailingSubcode = false
    val trailingHttp = if (rest.endsWith(')') && rest.indexOf('(') >= 0) matchTrailingHttp(rest) else null
    if (trailingHttp != null) {
        code = trailingHttp.code
        if (trailingHttp.hadSubcode) { hadTrailingSubcode = true }
        val stripped = rest.substring(0, trailingHttp.matchStart).trim()
        if (stripped.isNotEmpty()) { rest = stripped }
    } else if (hasHttp4xxOr5xxDigits(rest)) {
        val inline = findInlineHttpCodeFast(rest) ?: findPhraseHttpCodeFast(rest)
        if (inline != null) { code = "HTTP $inline" }
    }
    var candidate = rest
    var transformed = false
    val jsonMsg = extractJsonErrorMessage(candidate)
    if (jsonMsg != null) { candidate = jsonMsg; transformed = true }
    if (candidate.indexOf('\n') < 0 && candidate.indexOf('\r') < 0) {
        val trimmed = candidate.trim()
        if (trimmed.isNotEmpty()) candidate = trimmed
    } else {
        var firstLine: String? = null
        var secondLine: String? = null
        var firstNonStackLine: String? = null
        var nonEmptyCount = 0
        val n = candidate.length
        var lineStart = 0
        var idx = 0
        while (idx <= n) {
            val isBreak = idx == n || candidate[idx] == '\n' || candidate[idx] == '\r'
            if (isBreak) {
                var ls = lineStart
                var le = idx
                while (ls < le && candidate[ls].isWhitespace()) ls += 1
                while (le > ls && candidate[le - 1].isWhitespace()) le -= 1
                if (ls < le) {
                    val line = candidate.substring(ls, le)
                    nonEmptyCount += 1
                    if (nonEmptyCount == 1) {
                        firstLine = line
                    } else {
                        if (nonEmptyCount == 2) secondLine = line
                        if (firstNonStackLine == null && !line.startsWith("at ")) {
                            firstNonStackLine = line
                            break
                        }
                    }
                }
                if (idx < n && candidate[idx] == '\r' && idx + 1 < n && candidate[idx + 1] == '\n') {
                    idx += 1
                }
                lineStart = idx + 1
            }
            idx += 1
        }
        if (nonEmptyCount > 1 && firstLine != null) {
            transformed = true
            candidate = if (isGenericFirstLine(firstLine)) {
                firstNonStackLine ?: secondLine ?: firstLine
            } else {
                firstLine
            }
        } else if (nonEmptyCount == 1 && firstLine != null) {
            candidate = firstLine
        }
    }
    val (shortened, truncated) = shortenSingleLine(candidate)
    if (truncated) { transformed = true }
    val summary = shortened.ifEmpty { raw }
    val interruptedShutdown = summary.equals("interrupted by hub shutdown", ignoreCase = true)
    val hasDetails = transformed || raw.indexOf('\n') >= 0 || strippedContext || hadTrailingSubcode
    return ParsedChatError(source = source, code = code, summary = summary, raw = raw, hasDetails = hasDetails, routineName = routineName, routineKind = routineKind, taskKind = taskKind, interruptedShutdown = interruptedShutdown)
}
internal fun formatChatErrorTitle(parsed: ParsedChatError, t: (String, Map<String, Any>) -> String, notice: ai.pebble.android.data.LocalizedNotice? = null): String {
    if (notice?.code == "routine_failed") {
        val name = notice.params?.get("name").orEmpty()
        if (name.isNotEmpty()) return t("chatErrorRoutineFailedTitle", mapOf("name" to name))
    }
    if (notice?.code == "task_failed" || parsed.taskKind == "failed") return t("chatErrorTaskFailedTitle", emptyMap())
    if (notice?.code == "task_cancelled" || parsed.taskKind == "cancelled") return t("chatErrorTaskCancelledTitle", emptyMap())
    val name = parsed.routineName
    if (!name.isNullOrEmpty()) {
        if (parsed.routineKind == "failed") return t("chatErrorRoutineFailedTitle", mapOf("name" to name))
        if (parsed.routineKind == "auto_healed") return t("chatErrorRoutineAutoHealedTitle", mapOf("name" to name))
    }
    return t("chatErrorTitle", emptyMap())
}
internal fun formatChatErrorPill(parsed: ParsedChatError, t: (String, Map<String, Any>) -> String, notice: ai.pebble.android.data.LocalizedNotice? = null): String {
    if (notice?.code == "execution_interrupted_shutdown" || parsed.interruptedShutdown) {
        return t("chatErrorInterruptedShutdown", emptyMap())
    }
    if (notice?.code == "routine_failed") {
        val name = notice.params?.get("name").orEmpty()
        if (name.isNotEmpty()) {
            val sum = parsed.summary.ifEmpty { notice.params?.get("detail").orEmpty() }
            return if (sum.isEmpty()) t("chatErrorRoutineFailedTitle", mapOf("name" to name)) else t("chatErrorRoutineFailed", mapOf("name" to name, "summary" to sum))
        }
    }
    if (notice?.code == "task_failed" || parsed.taskKind == "failed") {
        val reason = ai.pebble.android.data.formatTaskReasonCode(notice?.params?.get("reasonCode"), notice?.params, t)
            ?: ai.pebble.android.data.localizeTaskReasonText(parsed.summary, t)
        return if (reason.isEmpty()) t("chatErrorTaskFailedTitle", emptyMap()) else t("chatErrorTaskFailed", mapOf("summary" to reason))
    }
    if (notice?.code == "task_cancelled" || parsed.taskKind == "cancelled") {
        val reason = ai.pebble.android.data.formatTaskReasonCode(notice?.params?.get("reasonCode"), notice?.params, t)
            ?: ai.pebble.android.data.localizeTaskReasonText(parsed.summary, t)
        return if (reason.isEmpty()) t("chatErrorTaskCancelledTitle", emptyMap()) else t("chatErrorTaskCancelled", mapOf("summary" to reason))
    }
    val name = parsed.routineName
    if (!name.isNullOrEmpty()) {
        if (parsed.routineKind == "failed") {
            return if (parsed.summary.isEmpty()) t("chatErrorRoutineFailedTitle", mapOf("name" to name)) else t("chatErrorRoutineFailed", mapOf("name" to name, "summary" to parsed.summary))
        }
        if (parsed.routineKind == "auto_healed") {
            return if (parsed.summary.isEmpty()) t("chatErrorRoutineAutoHealedTitle", mapOf("name" to name)) else t("chatErrorRoutineAutoHealed", mapOf("name" to name, "summary" to parsed.summary))
        }
    }
    return ai.pebble.android.data.localizeTaskReasonText(parsed.summary, t).ifEmpty { t("chatErrorTitle", emptyMap()) }
}
internal fun localizeRoutineReceiptText(text: String, t: (String, Map<String, Any>) -> String): String {
    val trimmed = text.trim()
    if (trimmed.isEmpty() || (trimmed[0] != 'A' && trimmed[0] != 'a')) return text
    val parsed = parseChatError(trimmed)
    if (parsed.routineKind == "auto_healed" && !parsed.routineName.isNullOrEmpty()) {
        return formatChatErrorPill(parsed, t)
    }
    return text
}
@Composable fun ChatErrorCard(store: PebbleStore, text: String, modifier: Modifier = Modifier, notice: ai.pebble.android.data.LocalizedNotice? = null, inSidebar: Boolean = false, taskId: String? = null, onOpenTask: (() -> Unit)? = null) { val p = LocalPalette.current; val context = LocalContext.current; val parsed = remember(text) { parseChatError(text) }; var showDetail by remember(text) { mutableStateOf(false) }; var copied by remember(text) { mutableStateOf(false) }
    LaunchedEffect(copied) { if (copied) { delay(1500); copied = false } }
    LaunchedEffect(showDetail) { if (!showDetail) copied = false }; val meta = remember(parsed.source, parsed.code) { listOfNotNull(parsed.source, parsed.code).joinToString(" · ") }; val translate: (String, Map<String, Any>) -> String = { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }; val titleText = formatChatErrorTitle(parsed, translate, notice); val pillText = formatChatErrorPill(parsed, translate, notice)
    L1LightRow(
        onClick = { showDetail = true },
        onClickLabel = store.t("chatErrorShowDetails"),
        testTag = "chat.error.l1",
        modifier = modifier,
    ) {
        Icon(
            painter = painterResource(PebbleIcons.Warning),
            contentDescription = store.t("chatErrorShowDetails"),
            tint = p.pinkInk,
            modifier = Modifier.size(14.dp),
        )
        Text(
            text = pillText,
            color = p.text2,
            fontSize = PebbleFont.caption,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        val code = parsed.code
        if (!code.isNullOrEmpty()) {
            Text(
                text = code,
                color = p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                softWrap = false,
            )
        }
        Icon(
            painter = painterResource(PebbleIcons.ChevronRight),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(14.dp),
        )
    }
    if (showDetail) {
        AlertDialog(
            onDismissRequest = { showDetail = false },
            containerColor = p.card,
            titleContentColor = p.text,
            textContentColor = p.text2,
            title = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                    Box(modifier = Modifier .size(32.dp) .clip(CircleShape) .background(p.pink), contentAlignment = Alignment.Center) { Unit;
                        Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = null, tint = p.pinkInk, modifier = Modifier.size(16.dp))
                    }
                    Column(modifier = Modifier.weight(1f)) { Unit; Text(text = titleText, color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis); if (meta.isNotEmpty()) { Text(text = meta, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) } }
                }
            },
            text = { Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit; if (parsed.hasDetails) { SelectionContainer { Text(text = parsed.summary, color = p.text, fontSize = PebbleFont.body) } }; Box(modifier = Modifier .fillMaxWidth() .heightIn(max = 280.dp) .clip(RoundedCornerShape(12.dp)) .background(p.s1) .border(0.5.dp, p.s2, RoundedCornerShape(12.dp)) .verticalScroll(rememberScrollState()) .padding(horizontal = 12.dp, vertical = 10.dp)) { Unit; SelectionContainer { Text(text = parsed.raw, color = p.text2, fontFamily = MonoFont, fontSize = PebbleFont.caption) } } } },
            confirmButton = {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (onOpenTask != null && !taskId.isNullOrBlank()) {
                        TextButton(
                            onClick = { showDetail = false; onOpenTask() },
                        ) { Unit; Text(text = store.t("rtOpenTask"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) }
                    }
                    TextButton(onClick = { showDetail = false }) { Text(text = store.t("close"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) }
                }
            },
            dismissButton = {
                val haptic = LocalHapticFeedback.current
                val reducedMotion = rememberPebbleReducedMotion()
                val copyColor by animateColorAsState(
                    targetValue = if (copied) p.sageInk else p.text2,
                    animationSpec = PebbleMotion.fastTween(reducedMotion),
                    label = "chat_error_copy_color",
                )
                TextButton(
                    onClick = { haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove); copyToClipboard(context, parsed.raw); copied = true },
                ) { Unit; Text(text = if (copied) store.t("copied") else store.t("copy"), color = copyColor, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) }
            },
        )
    }
}
