package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.NormalizedAddress
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.encodeURIComponent
import ai.pebble.android.data.humanizeModelSlugUncached
import ai.pebble.android.data.normalizeAddress
import ai.pebble.android.data.splitModelRoutePrefix
import ai.pebble.android.data.stripLinkFragment
import ai.pebble.android.data.stripModelDateSuffix
import ai.pebble.android.data.stripParenthesizedThinkingLevel
import ai.pebble.android.ui.chat.ParsedChatError
import ai.pebble.android.ui.chat.WorkspaceLinkResolver
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.parseChatError
import ai.pebble.android.ui.chat.parseChatErrorUncached
import ai.pebble.android.ui.desktop.TERMINAL_CLEAR_JSON
import ai.pebble.android.ui.desktop.TerminalJsBridgeMessage
import ai.pebble.android.ui.desktop.TerminalWsMessage
import ai.pebble.android.ui.desktop.buildTerminalInputJson
import ai.pebble.android.ui.desktop.buildTerminalResizeJson
import ai.pebble.android.ui.desktop.parseTerminalJsBridgeMessage
import ai.pebble.android.ui.desktop.parseTerminalWsMessage
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.URLDecoder
import java.util.Locale

/**
 * Round-12 Android performance benchmarks and deterministic correctness/parity tests.
 *
 * Uses interleaved warmup + median-of-runs timing and logs quantified [R12-BENCH] numbers.
 * Assertions are strictly deterministic (parity & structural correctness) so CI never flakes
 * under CPU contention.
 */
class AndroidPerfRound12BenchmarkTest {

    private fun measureMedianPairNs(
        warmupRounds: Int = 2,
        measureRounds: Int = 5,
        legacy: () -> Long,
        optimized: () -> Long,
    ): Pair<Double, Double> {
        var sink = 0L
        repeat(warmupRounds) {
            sink += legacy()
            sink += optimized()
        }
        val legTimes = LongArray(measureRounds)
        val optTimes = LongArray(measureRounds)
        for (r in 0 until measureRounds) {
            if (r % 2 == 0) {
                val t0 = System.nanoTime()
                sink += legacy()
                val t1 = System.nanoTime()
                sink += optimized()
                val t2 = System.nanoTime()
                legTimes[r] = t1 - t0
                optTimes[r] = t2 - t1
            } else {
                val t0 = System.nanoTime()
                sink += optimized()
                val t1 = System.nanoTime()
                sink += legacy()
                val t2 = System.nanoTime()
                optTimes[r] = t1 - t0
                legTimes[r] = t2 - t1
            }
        }
        legTimes.sort()
        optTimes.sort()
        if (sink == Long.MIN_VALUE) println("unreachable")
        return legTimes[measureRounds / 2].toDouble() to optTimes[measureRounds / 2].toDouble()
    }

    private fun logBench(name: String, legacyNs: Double, optNs: Double) {
        val legMs = legacyNs / 1_000_000.0
        val optMs = optNs / 1_000_000.0
        val speedup = if (optNs > 0.0) legacyNs / optNs else 0.0
        println("[R12-BENCH] $name: legacy=${"%.2f".format(legMs)}ms opt=${"%.2f".format(optMs)}ms speedup=${"%.2f".format(speedup)}x")
    }

    // ---- 1. StageTerminalView zero-JSONObject WS & JS bridge codec ----

    private fun legacyParseTerminalWsViaJsonTree(text: String): TerminalWsMessage? {
        val obj = runCatching { HubJson.parseToJsonElement(text) as? JsonObject }.getOrNull() ?: return null
        return when ((obj["type"] as? JsonPrimitive)?.contentOrNull) {
            "output" -> {
                val d = (obj["data"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                if (d.isNotEmpty()) TerminalWsMessage.Output(d) else null
            }
            "exit" -> TerminalWsMessage.Exit((obj["exitCode"] as? JsonPrimitive)?.intOrNull ?: 0)
            else -> null
        }
    }

    private fun legacyParseTerminalJsBridgeViaJsonTree(raw: String): TerminalJsBridgeMessage? {
        val obj = runCatching { HubJson.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
        return when ((obj["type"] as? JsonPrimitive)?.contentOrNull) {
            "ready" -> TerminalJsBridgeMessage.Ready(
                cols = (obj["cols"] as? JsonPrimitive)?.intOrNull ?: 80,
                rows = (obj["rows"] as? JsonPrimitive)?.intOrNull ?: 24,
            )
            "input" -> {
                val d = (obj["data"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                if (d.isNotEmpty()) TerminalJsBridgeMessage.Input(d) else null
            }
            "resize" -> TerminalJsBridgeMessage.Resize(
                cols = (obj["cols"] as? JsonPrimitive)?.intOrNull ?: 0,
                rows = (obj["rows"] as? JsonPrimitive)?.intOrNull ?: 0,
            )
            "pasteRequest" -> TerminalJsBridgeMessage.PasteRequest
            "copy" -> {
                val d = (obj["data"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                if (d.isNotEmpty()) TerminalJsBridgeMessage.Copy(d) else null
            }
            else -> null
        }
    }

    @Test
    fun benchmarkTerminalWsAndBridgeCodec() {
        val b64Chunk = "G1szMm1PSxtbMG0gYnVpbGRpbmcgcGVibGxlLWFuZHJvaWQgcmVsZWFzZSBhcnRpZmFjdHMgLi4uCg==".repeat(12)
        val wsFrames = listOf(
            """{"type":"output","data":"$b64Chunk"}""",
            """{"type":"output","data":"SGVsbG8gd29ybGQK","seq":42,"meta":{"cols":120}}""",
            """{"type":"exit","exitCode":0}""",
            """{"type":"exit","exitCode":137}""",
            """{"type":"exit","exitCode":-1}""",
            """{"type":"output","data":""}""",
            """{"type":"ping","ts":123456}""",
            """not valid json""",
        )
        for (frame in wsFrames) {
            assertEquals("WS parity for $frame", legacyParseTerminalWsViaJsonTree(frame), parseTerminalWsMessage(frame))
        }

        val bridgeMsgs = listOf(
            """{"type":"ready","cols":120,"rows":40}""",
            """{"type":"ready"}""",
            """{"type":"input","data":"ls -la\r"}""",
            """{"type":"input","data":"\u001b[A"}""",
            """{"type":"input","data":"echo \"hi \\\\ there\"\n"}""",
            """{"type":"resize","cols":96,"rows":32}""",
            """{"type":"pasteRequest"}""",
            """{"type":"copy","data":"copied line 1\ncopied line 2"}""",
            """{"type":"unknown","extra":[1,2,3]}""",
        )
        for (raw in bridgeMsgs) {
            assertEquals("Bridge parity for $raw", legacyParseTerminalJsBridgeViaJsonTree(raw), parseTerminalJsBridgeMessage(raw))
        }

        // Verify outgoing JSON builders produce valid JSON matching expected structure.
        val inputJson = buildTerminalInputJson("echo \"hello\"\r\n\u001b[0m")
        val inputObj = HubJson.parseToJsonElement(inputJson).jsonObject
        assertEquals("input", inputObj["type"]?.asDisplayString())
        assertEquals("echo \"hello\"\r\n\u001b[0m", inputObj["data"]?.asDisplayString())

        val resizeJson = buildTerminalResizeJson(132, 43)
        val resizeObj = HubJson.parseToJsonElement(resizeJson).jsonObject
        assertEquals("resize", resizeObj["type"]?.asDisplayString())
        assertEquals("132", resizeObj["cols"]?.asDisplayString())
        assertEquals("43", resizeObj["rows"]?.asDisplayString())

        val clearObj = HubJson.parseToJsonElement(TERMINAL_CLEAR_JSON).jsonObject
        assertEquals("clear", clearObj["type"]?.asDisplayString())
        assertNull(parseTerminalWsMessage("{broken"))

        val iterations = 4_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (f in wsFrames) {
                        when (val m = legacyParseTerminalWsViaJsonTree(f)) {
                            is TerminalWsMessage.Output -> acc += m.data.length
                            is TerminalWsMessage.Exit -> acc += m.exitCode
                            is TerminalWsMessage.Disconnected -> acc += m.reason.length
                            null -> Unit
                        }
                    }
                    for (b in bridgeMsgs) {
                        when (val m = legacyParseTerminalJsBridgeViaJsonTree(b)) {
                            is TerminalJsBridgeMessage.Input -> acc += m.data.length
                            is TerminalJsBridgeMessage.Copy -> acc += m.data.length
                            is TerminalJsBridgeMessage.Ready -> acc += m.cols + m.rows
                            is TerminalJsBridgeMessage.Resize -> acc += m.cols + m.rows
                            TerminalJsBridgeMessage.PasteRequest -> acc += 1
                            null -> Unit
                        }
                    }
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (f in wsFrames) {
                        when (val m = parseTerminalWsMessage(f)) {
                            is TerminalWsMessage.Output -> acc += m.data.length
                            is TerminalWsMessage.Exit -> acc += m.exitCode
                            is TerminalWsMessage.Disconnected -> acc += m.reason.length
                            null -> Unit
                        }
                    }
                    for (b in bridgeMsgs) {
                        when (val m = parseTerminalJsBridgeMessage(b)) {
                            is TerminalJsBridgeMessage.Input -> acc += m.data.length
                            is TerminalJsBridgeMessage.Copy -> acc += m.data.length
                            is TerminalJsBridgeMessage.Ready -> acc += m.cols + m.rows
                            is TerminalJsBridgeMessage.Resize -> acc += m.cols + m.rows
                            TerminalJsBridgeMessage.PasteRequest -> acc += 1
                            null -> Unit
                        }
                    }
                }
                acc
            },
        )
        logBench("StageTerminalView.parseWsAndBridge", legNs, optNs)
    }

    // ---- 2. ChatErrorCard zero-regex parseChatError + LRU cache ----

    private val legacyEnExecPrefixRe = Regex("""^execution failed(?:\s*(\([^)\n]{1,120}\)))?\s*:\s*""", RegexOption.IGNORE_CASE)
    private val legacyZhExecPrefixRe = Regex("""^执行失败(?:\s*([（(][^）)\n]{1,120}[）)]))?[：:]\s*""") // i18n:allow-cjk
    private val legacyHarnessPrefixRe = Regex("""^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*""", RegexOption.IGNORE_CASE)
    private val legacyTrailingHttpRe = Regex("""\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$""", RegexOption.IGNORE_CASE)
    private val legacyInlineHttpRe = Regex("""\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b""", RegexOption.IGNORE_CASE)
    private val legacyPhraseHttpRe = Regex("""\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b""", RegexOption.IGNORE_CASE)
    private val legacyGenericFirstLineRe = Regex("""^(?:exit status \d+|process exited with code \d+|command failed|error:?)$""", RegexOption.IGNORE_CASE)
    private val legacySentenceEndRe = Regex("(?:\\?\\s+|!\\s+|\\.\\s+(?=[A-Z\\u4E00-\\u9FFF])|[。？！])") // i18n:allow-cjk
    private val legacyJsonMessageFallbackRe = Regex(""""message"\s*:\s*"((?:[^"\\]|\\.)+)"""")

    private fun legacyParseChatError(input: String): ParsedChatError {
        val raw = input.trim()
        if (raw.isEmpty()) return ParsedChatError(null, null, "", "", false)
        var rest = raw
        var strippedContext = false
        val enExec = legacyEnExecPrefixRe.find(rest)
        if (enExec != null) {
            if (enExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) strippedContext = true
            rest = rest.substring(enExec.range.last + 1).trim()
        } else {
            val zhExec = legacyZhExecPrefixRe.find(rest)
            if (zhExec != null) {
                if (zhExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) strippedContext = true
                rest = rest.substring(zhExec.range.last + 1).trim()
            }
        }
        var source: String? = null
        val harnessMatch = legacyHarnessPrefixRe.find(rest)
        if (harnessMatch != null) {
            source = harnessMatch.groupValues[1].lowercase()
            rest = rest.substring(harnessMatch.range.last + 1).trim()
        }
        var code: String? = null
        var hadTrailingSubcode = false
        val trailingHttp = legacyTrailingHttpRe.find(rest)
        if (trailingHttp != null) {
            code = trailingHttp.groupValues[1].trim().replace(Regex("\\s+"), " ").uppercase()
            if (trailingHttp.groupValues.getOrNull(2).orEmpty().trim().isNotEmpty()) hadTrailingSubcode = true
            val stripped = rest.substring(0, trailingHttp.range.first).trim()
            if (stripped.isNotEmpty()) rest = stripped
        } else {
            val inline = legacyInlineHttpRe.find(rest) ?: legacyPhraseHttpRe.find(rest)
            if (inline != null) code = "HTTP ${inline.groupValues[1]}"
        }
        var candidate = rest
        var transformed = false
        val sIdx = candidate.indexOf('{')
        val eIdx = candidate.lastIndexOf('}')
        if (sIdx >= 0 && eIdx > sIdx) {
            val slice = candidate.substring(sIdx, eIdx + 1)
            var found: String? = null
            val parsedObj = runCatching { HubJson.parseToJsonElement(slice) as? JsonObject }.getOrNull()
            if (parsedObj != null) {
                val errElem = parsedObj["error"]
                if (errElem is JsonObject) {
                    val m = (errElem["message"] as? JsonPrimitive)?.contentOrNull?.trim()
                    if (!m.isNullOrEmpty()) found = m
                } else if (errElem is JsonPrimitive && errElem.isString) {
                    val m = errElem.content.trim()
                    if (m.isNotEmpty()) found = m
                }
                if (found == null) {
                    for (k in arrayOf("message", "detail", "error_description")) {
                        val v = (parsedObj[k] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()
                        if (!v.isNullOrEmpty()) { found = v; break }
                    }
                }
            }
            if (found == null) {
                val fb = legacyJsonMessageFallbackRe.find(slice)?.groupValues?.getOrNull(1)
                if (!fb.isNullOrEmpty()) {
                    val u = fb.replace("\\\"", "\"").replace("\\n", " ").trim()
                    if (u.length >= 4) found = u
                }
            }
            if (found != null) { candidate = found; transformed = true }
        }
        val lines = candidate.lines().map { it.trim() }.filter { it.isNotEmpty() }
        if (lines.size > 1) {
            transformed = true
            candidate = if (legacyGenericFirstLineRe.matches(lines[0])) {
                lines.drop(1).firstOrNull { !it.startsWith("at ") } ?: lines[1]
            } else {
                lines[0]
            }
        } else if (lines.size == 1) {
            candidate = lines[0]
        }
        val normalized = candidate.replace(Regex("\\s+"), " ").trim()
        val (shortened, truncated) = if (normalized.length <= 180) {
            normalized to false
        } else {
            val w = normalized.substring(0, (182).coerceAtMost(normalized.length))
            var res: Pair<String, Boolean>? = null
            for (m in legacySentenceEndRe.findAll(w)) {
                val pe = m.range.first + m.value.trimEnd().length
                if (pe in 24..180) { res = normalized.substring(0, pe).trim() to true; break }
            }
            res ?: run {
                val semi = normalized.indexOf("; ")
                if (semi in 32..180) "${normalized.substring(0, semi).trim()}…" to true
                else {
                    val sp = normalized.lastIndexOf(' ', 180)
                    if (sp >= 120) "${normalized.substring(0, sp).trim()}…" to true
                    else "${normalized.substring(0, 180).trim()}…" to true
                }
            }
        }
        if (truncated) transformed = true
        val summary = shortened.ifEmpty { raw }
        val hasDetails = transformed || raw.contains('\n') || strippedContext || hadTrailingSubcode
        return ParsedChatError(source, code, summary, raw, hasDetails)
    }

    @Test
    fun benchmarkParseChatError() {
        val samples = listOf(
            """Execution failed (step 3): claude failed for bot "alpha": Upstream overloaded (HTTP 529, overloaded_error)""",
            """执行失败（工具调用）：codex failed for bot "beta": Rate limit exceeded (HTTP 429)""", // i18n:allow-cjk
            """gemini failed for bot "gamma": {"error":{"message":"Quota exceeded for model gemini-2.5-pro."}}""",
            """Execution failed: exit status 1\n    at Runner.exec (runner.js:42)\nPermission denied while writing /tmp/out.txt""",
            """Execution failed: The remote upstream gateway timed out after 30 seconds while streaming the response. Please retry your request in a few moments or inspect the gateway diagnostics log for more details about the connection reset.""",
            """Server returned 502 Bad Gateway while proxying request to worker node""",
            """Malformed json payload {"message": "Connection reset by peer\nretry later" broken}""",
            """Plain short error message""",
        )
        for (s in samples) {
            val expected = legacyParseChatError(s)
            val actual = parseChatErrorUncached(s)
            assertEquals("parseChatError parity for $s", expected, actual)
            assertEquals("parseChatError cached parity for $s", expected, parseChatError(s))
        }
        // Verify LRU cache returns the exact same instance on repeat calls.
        assertSame(parseChatError(samples[0]), parseChatError(samples[0]))

        val iterations = 3_000
        val (legNs, optUncachedNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += legacyParseChatError(s).summary.length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += parseChatErrorUncached(s).summary.length
                }
                acc
            },
        )
        logBench("parseChatError (uncached)", legNs, optUncachedNs)

        val (_, optCachedNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += legacyParseChatError(s).summary.length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += parseChatError(s).summary.length
                }
                acc
            },
        )
        logBench("parseChatError (cached)", legNs, optCachedNs)
    }

    // ---- 3. StoreFormatters zero-regex stripParenthesizedThinkingLevel & humanizeModelSlug ----

    private val legacyParenThinkingRegex = Regex("\\s*\\((?:off|minimal|low|medium|high|xhigh|extra|max)\\)\\s*$", RegexOption.IGNORE_CASE)
    private val legacySizeTokenRegex = Regex("^\\d+(?:\\.\\d+)?[bkmt]$", RegexOption.IGNORE_CASE)
    private val legacyVersionPrefixTokenRegex = Regex("^[vmrk]\\d+(?:\\.\\d+)*$", RegexOption.IGNORE_CASE)
    private val legacyShortIntTokenRegex = Regex("^\\d{1,2}$")
    private val legacyBrandTokens = mapOf("gpt" to "GPT", "oss" to "OSS", "glm" to "GLM", "deepseek" to "DeepSeek", "minimax" to "MiniMax", "chatgpt" to "ChatGPT", "openai" to "OpenAI", "ai" to "AI", "it" to "IT", "vl" to "VL", "o1" to "o1", "o3" to "o3", "o4" to "o4", "xhigh" to "Extra")

    private fun legacyStripParenthesizedThinkingLevel(label: String): String {
        val s = label.trim()
        val stripped = s.replace(legacyParenThinkingRegex, "").trim()
        return stripped.ifEmpty { s }
    }

    private fun legacyHumanizeModelSlug(rawModel: String?): String {
        val (_, tail) = splitModelRoutePrefix(rawModel)
        if (tail.isEmpty()) return ""
        var core = stripModelDateSuffix(tail).trim()
        var ctxSuffix = ""
        val atIdx = core.indexOf('@')
        if (atIdx > 0 && atIdx < core.length - 1) {
            ctxSuffix = core.substring(atIdx + 1).trim()
            core = core.substring(0, atIdx).trim()
        }
        val rawTokens = core.split('-', '_').filter { it.isNotEmpty() }
        if (rawTokens.isEmpty()) return tail
        fun formatToken(tok: String): String {
            val low = tok.lowercase(Locale.ROOT)
            legacyBrandTokens[low]?.let { return it }
            if (legacySizeTokenRegex.matches(tok)) return tok.uppercase(Locale.ROOT)
            if (legacyVersionPrefixTokenRegex.matches(tok)) return tok.substring(0, 1).uppercase(Locale.ROOT) + tok.substring(1)
            if (tok.any { it.isUpperCase() }) return tok
            return tok.substring(0, 1).uppercase(Locale.ROOT) + tok.substring(1)
        }
        val sb = StringBuilder()
        var prevLow = ""
        var i = 0
        while (i < rawTokens.size) {
            var tok = rawTokens[i]
            val low = tok.lowercase(Locale.ROOT)
            if (legacyShortIntTokenRegex.matches(tok) && i + 1 < rawTokens.size && legacyShortIntTokenRegex.matches(rawTokens[i + 1]) && prevLow != "gpt" && prevLow != "glm") {
                tok = "$tok.${rawTokens[i + 1]}"
                i += 1
            }
            val formatted = formatToken(tok)
            if (sb.isEmpty()) {
                sb.append(formatted)
            } else if ((prevLow == "gpt" && (tok.first().isDigit() || low == "oss")) || (prevLow == "glm" && tok.first().isDigit()) || ((prevLow == "o1" || prevLow == "o3" || prevLow == "o4") && (low == "mini" || low == "pro"))) {
                sb.append('-').append(formatted)
            } else {
                sb.append(' ').append(formatted)
            }
            prevLow = low
            i += 1
        }
        if (ctxSuffix.isNotEmpty()) sb.append(" (").append(ctxSuffix.uppercase(Locale.ROOT)).append(')')
        return sb.toString().ifEmpty { tail }
    }

    @Test
    fun benchmarkModelSlugAndThinkingLevel() {
        val labels = listOf(
            "Claude Sonnet 4.5 (high)",
            "GPT-5.2 (xhigh)",
            "Gemini 2.5 Pro (MEDIUM)",
            "DeepSeek R1 (off)",
            "Llama 3.3 70B",
            "Model (custom)",
            "(high)",
        )
        for (l in labels) {
            assertEquals("Thinking level parity for $l", legacyStripParenthesizedThinkingLevel(l), stripParenthesizedThinkingLevel(l))
        }

        val slugs = listOf(
            "anthropic/claude-sonnet-4-5-20250929@1m",
            "openai/gpt-5-2-codex",
            "openai/gpt-oss-120b",
            "openai/o3-mini",
            "google/gemini-2-5-pro-preview",
            "deepseek/deepseek-r1-v3.2-671b",
            "zhipu/glm-4-5-air",
            "minimax/minimax-m2.5",
            "qwen-2-5-vl-72b-instruct",
        )
        for (s in slugs) {
            assertEquals("Humanize parity for $s", legacyHumanizeModelSlug(s), humanizeModelSlugUncached(s))
        }

        val iterations = 8_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (l in labels) acc += legacyStripParenthesizedThinkingLevel(l).length
                    for (s in slugs) acc += legacyHumanizeModelSlug(s).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (l in labels) acc += stripParenthesizedThinkingLevel(l).length
                    for (s in slugs) acc += humanizeModelSlugUncached(s).length
                }
                acc
            },
        )
        logBench("StoreFormatters.humanizeAndStripThinking", legNs, optNs)
    }

    // ---- 4. WorkspaceLinkResolver zero-regex safePercentDecode ----

    private val legacyPercentEncodedRegex = Regex("(?:%[0-9a-fA-F]{2})+")
    private fun legacySafePercentDecode(s: String): String {
        if (s.indexOf('%') < 0) return s
        return legacyPercentEncodedRegex.replace(s) { m -> runCatching { URLDecoder.decode(m.value, "UTF-8") }.getOrDefault(m.value) }
    }

    @Test
    fun benchmarkSafePercentDecode() {
        val paths = listOf(
            "docs/readme.md",
            "notes/My%20Project%20Plan%20(2026).md",
            "reports/%E4%B8%AD%E6%96%87%E6%96%87%E6%A1%A3_%E6%B5%8B%E8%AF%95.pdf",
            "assets/c++%20guide%20%231%20100%25%20done.txt",
            "weird/literal%ZZ%2bad%20ok.md",
            "emoji/%F0%9F%9A%80_launch.md",
        )
        for (p in paths) {
            assertEquals("Percent decode parity for $p", legacySafePercentDecode(p), WorkspaceLinkResolver.safePercentDecode(p))
        }

        val iterations = 25_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (p in paths) acc += legacySafePercentDecode(p).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (p in paths) acc += WorkspaceLinkResolver.safePercentDecode(p).length
                }
                acc
            },
        )
        logBench("WorkspaceLinkResolver.safePercentDecode", legNs, optNs)
    }

    // ---- 5. ApiClient zero-allocation non-ASCII encodeURIComponent + zero-regex normalizeAddress ----

    private val legacyHexUpper = "0123456789ABCDEF"
    private fun legacyEncodeURIComponent(s: String): String {
        val sb = StringBuilder(s.length + 16)
        var i = 0
        while (i < s.length) {
            val ch = s[i]
            val ok = ch in 'A'..'Z' || ch in 'a'..'z' || ch in '0'..'9' || ch == '-' || ch == '_' || ch == '.' || ch == '!' || ch == '~' || ch == '*' || ch == '\'' || ch == '(' || ch == ')'
            if (ok) {
                sb.append(ch); i += 1
            } else {
                val cp = Character.codePointAt(s, i)
                val cc = Character.charCount(cp)
                val bytes = s.substring(i, i + cc).toByteArray(Charsets.UTF_8)
                for (raw in bytes) {
                    val b = raw.toInt() and 0xFF
                    sb.append('%').append(legacyHexUpper[b ushr 4]).append(legacyHexUpper[b and 0x0F])
                }
                i += cc
            }
        }
        return sb.toString()
    }

    private val legacyLineBreakRe = Regex("[\\r\\n]+")
    private val legacyHttpProtoRe = Regex("^https?://", RegexOption.IGNORE_CASE)
    private fun legacyNormalizeAddress(raw: String): NormalizedAddress {
        val trimmed = raw.trim().replace(legacyLineBreakRe, "")
        val lowerRaw = trimmed.lowercase()
        if (lowerRaw.startsWith("pebble://join") || lowerRaw.startsWith("bothub://join")) {
            return NormalizedAddress(trimmed, "", false, false, false, true)
        }
        var base = trimmed; var token = ""
        val hashIdx = trimmed.indexOf('#')
        if (hashIdx >= 0) {
            base = trimmed.substring(0, hashIdx)
            val frag = trimmed.substring(hashIdx + 1)
            for (part in frag.split('&')) {
                val eq = part.indexOf('=')
                val kRaw = if (eq >= 0) part.substring(0, eq) else part
                val vRaw = if (eq >= 0) part.substring(eq + 1) else ""
                val k = runCatching { URLDecoder.decode(kRaw, "UTF-8") }.getOrDefault(kRaw)
                if (k == "token") {
                    token = runCatching { URLDecoder.decode(vRaw.replace("+", "%20"), "UTF-8") }.getOrDefault(vRaw).trim()
                    break
                }
            }
        }
        val s = base.trim(); val lower = s.lowercase()
        if (lower.startsWith("mesh://")) return NormalizedAddress(s, token, false, false, true)
        if (lower.startsWith("tailcat://")) return NormalizedAddress(s, token, true, false)
        if (lower.startsWith("tailscale://")) return NormalizedAddress(s, token, false, true)
        if (s.isEmpty()) return NormalizedAddress("", token, false, false)
        var withProto = if (legacyHttpProtoRe.containsMatchIn(s)) s else "http://$s"
        withProto = withProto.trimEnd('/')
        return NormalizedAddress(withProto, token, false, false)
    }

    @Test
    fun benchmarkApiClientEncodeAndNormalizeAddress() {
        val uriInputs = listOf(
            "docs/报告/2026年总结 🚀.md",
            "café/résumé/über_naïve.txt",
            "bots/前端助手/任务列表?filter=all&sort=desc",
            "plain_ascii_path-123.kt",
        )
        for (u in uriInputs) {
            assertEquals("encodeURIComponent parity for $u", legacyEncodeURIComponent(u), encodeURIComponent(u))
        }

        val addrs = listOf(
            "https://hub.example.com:8443/#token=abc123def456",
            "192.168.1.42:8080/#foo=bar&token=my%20tok+en",
            "mesh://peer-01.local#token=tok_mesh_99",
            "tailscale://mac-mini.ts.net#token=ts_key",
            "pebble://join?code=XYZ\n",
            "  https://clean.host.dev/  ",
        )
        for (a in addrs) {
            assertEquals("normalizeAddress parity for $a", legacyNormalizeAddress(a), normalizeAddress(a))
        }
        assertEquals("https://hub.example.com:8443/", stripLinkFragment("https://hub.example.com:8443/#token=secret"))

        val iterations = 15_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (u in uriInputs) acc += legacyEncodeURIComponent(u).length
                    for (a in addrs) acc += legacyNormalizeAddress(a).cleanAddress.length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (u in uriInputs) acc += encodeURIComponent(u).length
                    for (a in addrs) acc += normalizeAddress(a).cleanAddress.length
                }
                acc
            },
        )
        logBench("ApiClient.encodeURI+normalizeAddress", legNs, optNs)
    }

    // ---- 6. MarkdownInline zero-regex HTML/autolink/footnote scanners ----

    @Test
    fun verifyAndBenchmarkMarkdownInlineZeroRegexTags() {
        val palette = PebblePalette.of(dark = false)
        val rich = "Line one<br/>Line two<br> with <b>bold</b>, <code>inline_fn()</code>, <sup>2</sup>, <mark>hi</mark>, <https://pebble.ai/docs>, and ref[^1] plus footnote def[^2]: ignored"
        val rendered = buildInlineMarkdown(rich, palette, Color.Black, useCache = false)
        assertTrue("Expected newline from <br/>", rendered.text.contains("Line one\nLine two\n"))
        assertTrue("Expected bold text", rendered.text.contains("bold"))
        assertTrue("Expected code text", rendered.text.contains("inline_fn()"))
        assertTrue("Expected autolink text", rendered.text.contains("https://pebble.ai/docs"))
        assertTrue("Expected footnote ref [1]", rendered.text.contains("[1]"))
        assertTrue("Expected footnote definition [^2]: untouched", rendered.text.contains("[^2]:"))

        val legacyBrRegex = Regex("<br\\s*/?>", RegexOption.IGNORE_CASE)
        val legacySafeTagRegex = Regex("<(sup|sub|u|s|del|b|strong|i|em|code|kbd|mark)>([\\s\\S]*?)</\\1>", RegexOption.IGNORE_CASE)
        val legacyAutoLinkRegex = Regex("<(https?://[^>\\s]+|mailto:[^>\\s]+|file://[^>\\s]+)>", RegexOption.IGNORE_CASE)
        val legacyFootnoteRegex = Regex("\\[\\^([^\\]]+)](?!:)")

        val iterations = 3_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (m in legacyBrRegex.findAll(rich)) acc += m.value.length
                    for (m in legacySafeTagRegex.findAll(rich)) acc += m.groupValues[2].length
                    for (m in legacyAutoLinkRegex.findAll(rich)) acc += m.groupValues[1].length
                    for (m in legacyFootnoteRegex.findAll(rich)) acc += m.groupValues[1].length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    acc += buildInlineMarkdown(rich, palette, Color.Black, useCache = false).length
                }
                acc
            },
        )
        logBench("MarkdownInline (4 legacy regexes vs full optimized buildInlineMarkdown)", legNs, optNs)
    }
}
