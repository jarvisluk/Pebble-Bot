package ai.pebble.android.ui.chat
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.AlertDialog; import androidx.compose.material3.Icon; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalHapticFeedback; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.ui.desktop.PebbleMotion; import ai.pebble.android.ui.desktop.rememberPebbleReducedMotion; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.copyToClipboard; import kotlinx.coroutines.delay; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.contentOrNull
data class ParsedChatError(val source: String?, val code: String?, val summary: String, val raw: String, val hasDetails: Boolean)
private const val SUMMARY_MAX = 180
private val enExecPrefixRe = Regex(
    """^execution failed(?:\s*(\([^)\n]{1,120}\)))?\s*:\s*""",
    RegexOption.IGNORE_CASE,
)
private val zhExecPrefixRe = Regex("""^执行失败(?:\s*([（(][^）)\n]{1,120}[）)]))?[：:]\s*""") // i18n:allow-cjk
private val harnessPrefixRe = Regex(
    """^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*""",
    RegexOption.IGNORE_CASE,
)
private val trailingHttpRe = Regex(
    """\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$""",
    RegexOption.IGNORE_CASE,
)
private val inlineHttpRe = Regex(
    """\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b""",
    RegexOption.IGNORE_CASE,
)
private val phraseHttpRe = Regex(
    """\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b""",
    RegexOption.IGNORE_CASE,
)
private val genericFirstLineRe = Regex(
    """^(?:exit status \d+|process exited with code \d+|command failed|error:?)$""",
    RegexOption.IGNORE_CASE,
)
private val sentenceEndRe = Regex("(?:\\?\\s+|!\\s+|\\.\\s+(?=[A-Z\\u4E00-\\u9FFF])|[。？！])") // i18n:allow-cjk
private val jsonMessageFallbackRe = Regex(""""message"\s*:\s*"((?:[^"\\]|\\.)+)"""")
private val JSON_ERROR_KEYS = arrayOf("message", "detail", "error_description")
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
    val fallback = jsonMessageFallbackRe.find(slice)?.groupValues?.getOrNull(1)
    if (!fallback.isNullOrEmpty()) {
        val unescaped = fallback.replace("\\\"", "\"").replace("\\n", " ").trim()
        if (unescaped.length >= 4) return unescaped
    }
    return null
}
private fun shortenSingleLine(text: String): Pair<String, Boolean> {
    val normalized = collapseWhitespaceFast(text)
    if (normalized.length <= SUMMARY_MAX) { return normalized to false }
    val windowText = normalized.substring(0, (SUMMARY_MAX + 2).coerceAtMost(normalized.length))
    for (m in sentenceEndRe.findAll(windowText)) {
        val punctEnd = m.range.first + m.value.trimEnd().length
        if (punctEnd in 24..SUMMARY_MAX) { return normalized.substring(0, punctEnd).trim() to true }
    }
    val semiIdx = normalized.indexOf("; ")
    if (semiIdx in 32..SUMMARY_MAX) { return "${normalized.substring(0, semiIdx).trim()}…" to true }
    val spaceIdx = normalized.lastIndexOf(' ', SUMMARY_MAX)
    if (spaceIdx >= 120) { return "${normalized.substring(0, spaceIdx).trim()}…" to true }
    return "${normalized.substring(0, SUMMARY_MAX).trim()}…" to true
}
fun parseChatError(input: String): ParsedChatError {
    val raw = input.trim()
    if (raw.isEmpty()) { return ParsedChatError(source = null, code = null, summary = "", raw = "", hasDetails = false) }
    var rest = raw
    var strippedContext = false
    if (rest.length >= 17 && rest.regionMatches(0, "execution failed", 0, 16, ignoreCase = true)) {
        val enExec = enExecPrefixRe.find(rest)
        if (enExec != null) {
            if (enExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) { strippedContext = true }
            rest = rest.substring(enExec.range.last + 1).trim()
        }
    } else if (rest.length >= 5 && rest.startsWith("执行失败")) { // i18n:allow-cjk
        val zhExec = zhExecPrefixRe.find(rest)
        if (zhExec != null) {
            if (zhExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) { strippedContext = true }
            rest = rest.substring(zhExec.range.last + 1).trim()
        }
    }
    var source: String? = null
    if (rest.indexOf('"') >= 0 && rest.indexOf(':') > 0) {
        val harnessMatch = harnessPrefixRe.find(rest)
        if (harnessMatch != null) {
            source = harnessMatch.groupValues[1].lowercase()
            rest = rest.substring(harnessMatch.range.last + 1).trim()
        }
    }
    var code: String? = null
    var hadTrailingSubcode = false
    val trailingHttp = if (rest.endsWith(')') && rest.indexOf('(') >= 0) trailingHttpRe.find(rest) else null
    if (trailingHttp != null) {
        code = collapseWhitespaceFast(trailingHttp.groupValues[1]).uppercase()
        if (trailingHttp.groupValues.getOrNull(2).orEmpty().trim().isNotEmpty()) { hadTrailingSubcode = true }
        val stripped = rest.substring(0, trailingHttp.range.first).trim()
        if (stripped.isNotEmpty()) { rest = stripped }
    } else if (hasHttp4xxOr5xxDigits(rest)) {
        val inline = inlineHttpRe.find(rest) ?: phraseHttpRe.find(rest)
        if (inline != null) { code = "HTTP ${inline.groupValues[1]}" }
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
            candidate = if (genericFirstLineRe.matches(firstLine)) {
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
    val hasDetails = transformed || raw.indexOf('\n') >= 0 || strippedContext || hadTrailingSubcode
    return ParsedChatError(source = source, code = code, summary = summary, raw = raw, hasDetails = hasDetails)
}
@Composable fun ChatErrorCard(store: PebbleStore, text: String, modifier: Modifier = Modifier, inSidebar: Boolean = false, taskId: String? = null, onOpenTask: (() -> Unit)? = null) { val p = LocalPalette.current; val context = LocalContext.current; val parsed = remember(text) { parseChatError(text) }; var showDetail by remember(text) { mutableStateOf(false) }; var copied by remember(text) { mutableStateOf(false) }
    LaunchedEffect(copied) { if (copied) { delay(1500); copied = false } }
    LaunchedEffect(showDetail) { if (!showDetail) copied = false }; val meta = remember(parsed.source, parsed.code) { listOfNotNull(parsed.source, parsed.code).joinToString(" · ") }; val pillText = parsed.summary.ifEmpty { store.t("chatErrorTitle") }
    Box(modifier = modifier .fillMaxWidth() .padding(vertical = if (inSidebar) 4.dp else 6.dp), contentAlignment = Alignment.Center) { Unit;
        Surface(
            color = p.card,
            shape = CircleShape,
            modifier = Modifier.widthIn(max = 440.dp).clip(CircleShape)
                .clickable { showDetail = true },
        ) { Unit;
            Row(modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Unit;
                Icon(painter = painterResource(PebbleIcons.Warning), contentDescription = store.t("chatErrorShowDetails"), tint = p.pinkInk, modifier = Modifier.size(13.dp)); Text(text = pillText, color = p.text2, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); val code = parsed.code; if (!code.isNullOrEmpty()) { Text(text = code, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1) }; Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(14.dp))
            }
        }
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
                    Column(modifier = Modifier.weight(1f)) { Unit; Text(text = store.t("chatErrorTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis); if (meta.isNotEmpty()) { Text(text = meta, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) } }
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
