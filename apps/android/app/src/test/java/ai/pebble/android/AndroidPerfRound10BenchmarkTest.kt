package ai.pebble.android

import ai.pebble.android.data.CachedBotHistory
import ai.pebble.android.data.ChatHistoryCache
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.asStringList
import ai.pebble.android.ui.chat.MarkdownHrefKind
import ai.pebble.android.ui.chat.MathSeg
import ai.pebble.android.ui.chat.ParsedChatError
import ai.pebble.android.ui.chat.ResolvedWorkspaceLink
import ai.pebble.android.ui.chat.WorkspaceLinkResolver
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.parseChatError
import ai.pebble.android.ui.chat.readLatexArg
import ai.pebble.android.ui.chat.renderMathAnnotated
import ai.pebble.android.ui.chat.splitTopLevelFracs
import ai.pebble.android.ui.desktop.DesktopAudioProtocol
import ai.pebble.android.ui.desktop.GridServerEvent
import ai.pebble.android.ui.desktop.WS_GRID_FRAME_JPEG
import ai.pebble.android.ui.desktop.parseGridBinaryFrame
import ai.pebble.android.ui.desktop.parseGridTextMessage
import ai.pebble.android.ui.desktop.tryParseHotGridTextMessage
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.net.URLDecoder
import java.nio.file.Files
import kotlin.system.measureNanoTime

/**
 * Round-10 Android performance benchmark & parity verification suite.
 * Compares pre-Round-10 legacy baselines against Round-10 optimizations using
 * interleaved warmup + median-of-runs timing. Assertions verify deterministic
 * functional parity only (no flaky wall-clock speedup assertions in CI).
 */
class AndroidPerfRound10BenchmarkTest {

    private fun benchPairMs(
        label: String,
        warmupRuns: Int = 3,
        measuredRuns: Int = 7,
        legacy: () -> Any?,
        optimized: () -> Any?,
    ): Pair<Double, Double> {
        var sink = 0
        repeat(warmupRuns) {
            sink = sink xor legacy().hashCode()
            sink = sink xor optimized().hashCode()
        }
        val legNs = LongArray(measuredRuns)
        val optNs = LongArray(measuredRuns)
        for (i in 0 until measuredRuns) {
            if (i % 2 == 0) {
                legNs[i] = measureNanoTime { sink = sink xor legacy().hashCode() }
                optNs[i] = measureNanoTime { sink = sink xor optimized().hashCode() }
            } else {
                optNs[i] = measureNanoTime { sink = sink xor optimized().hashCode() }
                legNs[i] = measureNanoTime { sink = sink xor legacy().hashCode() }
            }
        }
        legNs.sort()
        optNs.sort()
        val legMs = legNs[measuredRuns / 2] / 1_000_000.0
        val optMs = optNs[measuredRuns / 2] / 1_000_000.0
        val speedup = if (optMs > 0.0) legMs / optMs else 0.0
        println(
            "[R10-BENCH] %-38s | before=%7.3f ms | after=%7.3f ms | speedup=%6.2fx (sink=%d)"
                .format(label, legMs, optMs, speedup, sink and 0xFF)
        )
        return legMs to optMs
    }

    // ---- 1. WorkspaceLinkResolver: zero-alloc classifyHref, parseLinkTarget, resolve ----
    private val legacyPercentRe = Regex("(?:%[0-9a-fA-F]{2})+")
    private val legacyMultiSlashRe = Regex("/{2,}")

    private fun legacyClassifyHref(rawUrl: String, allowMailto: Boolean = true): MarkdownHrefKind {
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

    private fun legacyNormalizePath(rel: String): String? {
        val noPct = legacyPercentRe.replace(rel) { m -> runCatching { URLDecoder.decode(m.value, "UTF-8") }.getOrDefault(m.value) }
        val slashes = noPct.replace('\\', '/').replace(legacyMultiSlashRe, "/")
        val out = mutableListOf<String>()
        for (part in slashes.split('/')) {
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

    @Test
    fun benchmarkWorkspaceLinkResolver() {
        val hrefs = listOf(
            "https://pebble.ai/docs/guide",
            "HTTP://example.com/a?b=1",
            "mailto:ops@pebble.ai",
            "file:///Users/dev/workspaces/bot-1/src/Main.kt",
            "src/ui/chat/MarkdownInline.kt",
            "./docs/architecture/README.md#overview",
            "javascript:alert(1)",
            "#anchor-only",
            "//cdn.example.com/script.js",
            "bad\u0007path.txt",
            "   ",
        )
        for (h in hrefs) {
            assertEquals("classifyHref mismatch for '$h'", legacyClassifyHref(h), WorkspaceLinkResolver.classifyHref(h))
        }
        assertEquals(
            "src/Main.kt",
            WorkspaceLinkResolver.parseLinkTarget("src/Main.kt \"Main source\""),
        )
        assertEquals(
            "file:///Users/dev/my file.md",
            WorkspaceLinkResolver.parseLinkTarget("file:///Users/dev/my file.md 'Notes'"),
        )
        val relPaths = listOf(
            "apps/android/app/src/main/java/ai/pebble/android/ui/chat/MarkdownInline.kt",
            "docs/perf/round-10/report.md",
            "src/a/../b/./c.kt",
            "src//nested\\file%20name.txt",
        )
        for (p in relPaths) {
            val expected = legacyNormalizePath(p)
            val resolved = WorkspaceLinkResolver.resolve(p, "bot-1", "/Users/dev/workspaces/bot-1")
            assertEquals("resolve mismatch for '$p'", ResolvedWorkspaceLink.File(expected!!), resolved)
        }

        benchPairMs(
            label = "WorkspaceLinkResolver.classify (55k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (h in hrefs) acc += legacyClassifyHref(h).ordinal }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (h in hrefs) acc += WorkspaceLinkResolver.classifyHref(h).ordinal }
                acc
            },
        )

        benchPairMs(
            label = "WorkspaceLinkResolver.resolve (20k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (p in relPaths) acc += (legacyNormalizePath(p)?.length ?: 0) }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) {
                    for (p in relPaths) {
                        val r = WorkspaceLinkResolver.resolve(p, "bot-1", "/Users/dev/workspaces/bot-1")
                        acc += (r as? ResolvedWorkspaceLink.File)?.relPath?.length ?: 0
                    }
                }
                acc
            },
        )
    }

    // ---- 2. MarkdownInline: zero-boxing char checks + fast `<` rejection ----
    private val legacySafeTagRe = Regex("<(sup|sub|u|s|del|b|strong|i|em|code|kbd|mark)>([\\s\\S]*?)</\\1>", RegexOption.IGNORE_CASE)
    private val legacySafeAnchorRe = Regex("<a\\s+[^>]*href\\s*=\\s*(?:\"([^\">]+)\"|'([^'>]+)')[^>]*>([\\s\\S]*?)</a>", RegexOption.IGNORE_CASE)
    private val legacyBrTagRe = Regex("<br\\s*/?>", RegexOption.IGNORE_CASE)
    private val legacyAutoLinkRe = Regex("<(https?://[^>\\s]+|mailto:[^>\\s]+|file://[^>\\s]+)>", RegexOption.IGNORE_CASE)

    @Test
    fun benchmarkMarkdownInlineFastPaths() {
        val sample = "Compare `List<String>` where `a < b && b < c`, check **bold** and *italic* with \\*escaped\\* chars, " +
            "link [docs](https://pebble.ai/docs \"Docs\"), bare https://example.com/a(1)., " +
            "inline HTML <b>strong</b><br/> and autolink <https://pebble.ai>, plus generic Map<Int, List<Pair<String, Int>>> " +
            "and inequality 0 < x < 100 and 1 < y < 200."

        val rendered = buildInlineMarkdown(sample, PebblePalette.of(dark = false), Color.Black, useCache = false)
        assertTrue(rendered.text.contains("List<String>"))
        assertTrue(rendered.text.contains("bold"))
        assertTrue(rendered.text.contains("italic"))
        assertTrue(rendered.text.contains("*escaped*"))
        assertTrue(rendered.text.contains("strong\n"))
        assertTrue(rendered.text.contains("https://pebble.ai"))

        // Measure `<` regex rejection cost directly on realistic code/inequality text with `<`
        val angleHeavy = "Given Map<String, List<Int>> where x < y && a < b && count < limit && idx < size && val < max"
        val anglePositions = angleHeavy.indices.filter { angleHeavy[it] == '<' }

        benchPairMs(
            label = "MarkdownInline `<` reject (50k)",
            legacy = {
                var hits = 0
                repeat(5000) {
                    for (pos in anglePositions) {
                        if (legacyBrTagRe.matchAt(angleHeavy, pos) != null) hits++
                        if (legacySafeAnchorRe.matchAt(angleHeavy, pos) != null) hits++
                        if (legacySafeTagRe.matchAt(angleHeavy, pos) != null) hits++
                        if (legacyAutoLinkRe.matchAt(angleHeavy, pos) != null) hits++
                    }
                }
                hits
            },
            optimized = {
                var hits = 0
                val end = angleHeavy.length
                repeat(5000) {
                    for (pos in anglePositions) {
                        if (pos + 2 < end) {
                            val c1 = angleHeavy[pos + 1]
                            val c1Lower = if (c1 in 'A'..'Z') (c1.code + 32).toChar() else c1
                            if (c1Lower in 'a'..'z') {
                                val gtIdx = angleHeavy.indexOf('>', pos + 2)
                                if (gtIdx in 0 until end) {
                                    if (c1Lower == 'b' && (angleHeavy[pos + 2] == 'r' || angleHeavy[pos + 2] == 'R')) {
                                        if (legacyBrTagRe.matchAt(angleHeavy, pos) != null) hits++
                                    }
                                    if (c1Lower == 'a' && angleHeavy[pos + 2].isWhitespace()) {
                                        if (legacySafeAnchorRe.matchAt(angleHeavy, pos) != null) hits++
                                    }
                                    if (c1Lower == 's' || c1Lower == 'u' || c1Lower == 'd' || c1Lower == 'b' ||
                                        c1Lower == 'i' || c1Lower == 'e' || c1Lower == 'c' || c1Lower == 'k' || c1Lower == 'm'
                                    ) {
                                        if (legacySafeTagRe.matchAt(angleHeavy, pos) != null) hits++
                                    }
                                    if ((c1Lower == 'h' || c1Lower == 'm' || c1Lower == 'f') && gtIdx - pos >= 8) {
                                        if (legacyAutoLinkRe.matchAt(angleHeavy, pos) != null) hits++
                                    }
                                }
                            }
                        }
                    }
                }
                hits
            },
        )
    }

    // ---- 3. MarkdownMath: single-builder appendMathAnnotated & zero-alloc splitTopLevelFracs ----
    private fun legacySplitTopLevelFracs(s: String): List<MathSeg> {
        val segs = mutableListOf<MathSeg>()
        val cur = StringBuilder()
        var i = 0
        while (i < s.length) {
            if (s[i] == '\\') {
                var end = i + 1
                while (end < s.length && (s[end] in 'a'..'z' || s[end] in 'A'..'Z')) end += 1
                val cmd = s.substring(i + 1, end)
                if (cmd == "frac" || cmd == "dfrac" || cmd == "tfrac") {
                    if (cur.isNotEmpty()) { segs.add(MathSeg.TextSeg(cur.toString())); cur.clear() }
                    val (num, next1) = readLatexArg(s, end)
                    val (den, next2) = readLatexArg(s, next1)
                    segs.add(MathSeg.FracSeg(num, den))
                    i = next2
                    continue
                }
            }
            cur.append(s[i])
            i += 1
        }
        if (cur.isNotEmpty()) segs.add(MathSeg.TextSeg(cur.toString()))
        return segs
    }

    @Test
    fun benchmarkMarkdownMath() {
        val exprs = listOf(
            "\\sum_{i=1}^{n} \\alpha_i x_i^2 + \\beta_i \\sqrt[3]{y_i + 1}",
            "\\mathbf{\\hat{v}}_k = \\frac{\\alpha + \\beta}{\\gamma - \\delta} \\cdot \\sin(\\theta_k)",
            "\\int_0^\\infty e^{-x^2}\\,dx = \\frac{\\sqrt{\\pi}}{2}",
            "\\forall x \\in \\mathbb{R},\\; x^2 \\geq 0",
        )
        for (e in exprs) {
            val segsExpected = legacySplitTopLevelFracs(e)
            val segsActual = splitTopLevelFracs(e)
            assertEquals("splitTopLevelFracs mismatch for $e", segsExpected, segsActual)
            val ann = renderMathAnnotated(e, Color.Black, useCache = false)
            assertTrue("Rendered math should not be empty", ann.text.isNotEmpty())
        }
        // Verify specific rendered symbols
        val sumAnn = renderMathAnnotated("\\sum_{i=1}^{n} x_i^2\\,dx", Color.Black, useCache = false)
        assertEquals("∑i=1n xi2 dx", sumAnn.text)

        benchPairMs(
            label = "splitTopLevelFracs zero-alloc (40k)",
            legacy = {
                var acc = 0
                repeat(10000) { for (e in exprs) acc += legacySplitTopLevelFracs(e).size }
                acc
            },
            optimized = {
                var acc = 0
                repeat(10000) { for (e in exprs) acc += splitTopLevelFracs(e).size }
                acc
            },
        )
    }

    // ---- 4. ChatErrorCard: guarded parseChatError ----
    private val legEnExecRe = Regex("""^execution failed(?:\s*(\([^)\n]{1,120}\)))?\s*:\s*""", RegexOption.IGNORE_CASE)
    private val legZhExecRe = Regex("""^执行失败(?:\s*([（(][^）)\n]{1,120}[）)]))?[：:]\s*""") // i18n:allow-cjk
    private val legHarnessRe = Regex("""^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*""", RegexOption.IGNORE_CASE)
    private val legTrailingHttpRe = Regex("""\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$""", RegexOption.IGNORE_CASE)
    private val legInlineHttpRe = Regex("""\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b""", RegexOption.IGNORE_CASE)
    private val legPhraseHttpRe = Regex("""\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b""", RegexOption.IGNORE_CASE)
    private val legGenericLineRe = Regex("""^(?:exit status \d+|process exited with code \d+|command failed|error:?)$""", RegexOption.IGNORE_CASE)
    private val legSentenceEndRe = Regex("(?:\\?\\s+|!\\s+|\\.\\s+(?=[A-Z\\u4E00-\\u9FFF])|[。？！])") // i18n:allow-cjk
    private val legJsonFallbackRe = Regex(""""message"\s*:\s*"((?:[^"\\]|\\.)+)"""")
    private val legWsRe = Regex("""\s+""")

    private fun legacyParseChatError(input: String): ParsedChatError {
        val raw = input.trim()
        if (raw.isEmpty()) return ParsedChatError(null, null, "", "", false)
        var rest = raw
        var strippedContext = false
        val enExec = legEnExecRe.find(rest)
        if (enExec != null) {
            if (enExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) strippedContext = true
            rest = rest.substring(enExec.range.last + 1).trim()
        } else {
            val zhExec = legZhExecRe.find(rest)
            if (zhExec != null) {
                if (zhExec.groupValues.getOrNull(1).orEmpty().isNotEmpty()) strippedContext = true
                rest = rest.substring(zhExec.range.last + 1).trim()
            }
        }
        var source: String? = null
        val hm = legHarnessRe.find(rest)
        if (hm != null) {
            source = hm.groupValues[1].lowercase()
            rest = rest.substring(hm.range.last + 1).trim()
        }
        var code: String? = null
        var hadTrailingSubcode = false
        val th = legTrailingHttpRe.find(rest)
        if (th != null) {
            code = legWsRe.replace(th.groupValues[1], " ").uppercase()
            if (th.groupValues.getOrNull(2).orEmpty().trim().isNotEmpty()) hadTrailingSubcode = true
            val stripped = rest.substring(0, th.range.first).trim()
            if (stripped.isNotEmpty()) rest = stripped
        } else {
            val inline = legInlineHttpRe.find(rest) ?: legPhraseHttpRe.find(rest)
            if (inline != null) code = "HTTP ${inline.groupValues[1]}"
        }
        var candidate = rest
        var transformed = false
        val start = candidate.indexOf('{')
        val end = candidate.lastIndexOf('}')
        val jsonMsg = if (start >= 0 && end > start) {
            val slice = candidate.substring(start, end + 1)
            val obj = runCatching { HubJson.parseToJsonElement(slice) as? JsonObject }.getOrNull()
            var found: String? = null
            if (obj != null) {
                val e = obj["error"]
                if (e is JsonObject) found = (e["message"] as? JsonPrimitive)?.contentOrNull?.trim()?.takeIf { it.isNotEmpty() }
                if (found == null && e is JsonPrimitive && e.isString) found = e.content.trim().takeIf { it.isNotEmpty() }
                if (found == null) {
                    for (k in listOf("message", "detail", "error_description")) {
                        val v = (obj[k] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()
                        if (!v.isNullOrEmpty()) { found = v; break }
                    }
                }
            }
            if (found == null) {
                val fb = legJsonFallbackRe.find(slice)?.groupValues?.getOrNull(1)
                if (!fb.isNullOrEmpty()) {
                    val u = fb.replace("\\\"", "\"").replace("\\n", " ").trim()
                    if (u.length >= 4) found = u
                }
            }
            found
        } else null
        if (jsonMsg != null) { candidate = jsonMsg; transformed = true }
        val lines = candidate.lines().map { it.trim() }.filter { it.isNotEmpty() }
        if (lines.size > 1) {
            transformed = true
            candidate = if (legGenericLineRe.matches(lines[0])) {
                lines.drop(1).firstOrNull { !it.startsWith("at ") } ?: lines[1]
            } else lines[0]
        } else if (lines.size == 1) {
            candidate = lines[0]
        }
        val normalized = legWsRe.replace(candidate, " ").trim()
        val (shortened, truncated) = if (normalized.length <= 180) {
            normalized to false
        } else {
            val win = normalized.substring(0, (182).coerceAtMost(normalized.length))
            var res: Pair<String, Boolean>? = null
            for (m in legSentenceEndRe.findAll(win)) {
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
        val errors = listOf(
            "Connection timed out while waiting for response",
            "Execution failed (claude-code): codex failed for bot \"planner\": rate limit exceeded (HTTP 429, rate_limit)",
            "执行失败（代理超时）：上游服务返回 502 Bad Gateway", // i18n:allow-cjk
            "API returned status code: 503\n{\"error\":{\"message\":\"Model overloaded, please retry shortly\"}}",
            "exit status 1\n  at Runner.exec(Runner.kt:42)\n  at Main.run(Main.kt:12)\nPermission denied opening /etc/shadow",
            "Simple error   with\t\textra   whitespace",
            "A".repeat(40) + ". " + "B".repeat(170),
        )
        for (e in errors) {
            assertEquals("parseChatError mismatch for '$e'", legacyParseChatError(e), parseChatError(e))
        }

        benchPairMs(
            label = "parseChatError guarded (28k)",
            legacy = {
                var acc = 0
                repeat(4000) { for (e in errors) acc += legacyParseChatError(e).summary.length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(4000) { for (e in errors) acc += parseChatError(e).summary.length }
                acc
            },
        )
    }

    // ---- 5. DesktopAudioProtocol: zero-copy ByteString header parsing ----
    @Test
    fun benchmarkDesktopAudioZeroCopy() {
        // 20ms stereo 48kHz PCM16 frame = 16-byte header + 3840 bytes payload
        val raw = ByteArray(16 + 3840)
        raw[0] = DesktopAudioProtocol.VERSION.toByte()
        raw[1] = DesktopAudioProtocol.CODEC_PCM16.toByte()
        raw[2] = 2 // stereo
        // 48000 = 0x0000BB80
        raw[4] = 0x00; raw[5] = 0x00; raw[6] = 0xBB.toByte(); raw[7] = 0x80.toByte()
        // ptsUs = 1_234_567_890L
        val pts = 1_234_567_890L
        for (b in 0..7) raw[8 + b] = ((pts ushr ((7 - b) * 8)) and 0xFFL).toByte()
        val bs: ByteString = raw.toByteString()

        val expected = DesktopAudioProtocol.parseHeader(raw)
        val actual = DesktopAudioProtocol.parseHeader(bs)
        assertNotNull(expected)
        assertEquals(expected, actual)

        benchPairMs(
            label = "DesktopAudio ByteString 0-copy (100k)",
            legacy = {
                var acc = 0L
                repeat(100_000) {
                    val copy = bs.toByteArray()
                    val h = DesktopAudioProtocol.parseHeader(copy)!!
                    acc += h.payloadLength + copy[h.payloadOffset].toLong()
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(100_000) {
                    val h = DesktopAudioProtocol.parseHeader(bs)!!
                    val buf = bs.asByteBuffer()
                    buf.position(h.payloadOffset)
                    acc += h.payloadLength + buf.get().toLong()
                }
                acc
            },
        )
    }

    // ---- 6. DesktopGridClient: fast-path text frames & ByteString pre-validation ----
    private fun legacyParseGridText(text: String): GridServerEvent? = runCatching {
        val obj = HubJson.parseToJsonElement(text).jsonObject
        when (obj["type"]?.asDisplayString()?.lowercase()) {
            "subscribed" -> {
                val targets = obj["targets"]?.asStringList() ?: return null
                val version = obj["version"]?.asDisplayString()?.toLongOrNull() ?: 0L
                val maxDim = obj["maxDim"]?.asDisplayString()?.toIntOrNull() ?: 0
                val maxFps = obj["maxFps"]?.asDisplayString()?.toDoubleOrNull() ?: 0.0
                GridServerEvent.Subscribed(targets = targets, version = version, maxDim = maxDim, maxFps = maxFps)
            }
            "target_state" -> {
                val target = obj["target"]?.asDisplayString()?.takeIf { it.isNotEmpty() } ?: return null
                val state = obj["state"]?.asDisplayString()?.takeIf { it.isNotEmpty() } ?: return null
                val idx = obj["idx"]?.asDisplayString()?.toIntOrNull()
                GridServerEvent.TargetState(target = target, state = state, idx = idx)
            }
            "pong" -> GridServerEvent.Pong(ts = obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L)
            else -> null
        }
    }.getOrNull()

    @Test
    fun benchmarkDesktopGridHotPaths() {
        val hotFrames = listOf(
            """{"type":"pong","ts":1765980704123}""",
            """{"type":"target_state","target":"mac-mini","state":"live","idx":0}""",
            """{"type":"target_state","target":"linux-box","state":"offline","idx":2}""",
        )
        for (f in hotFrames) {
            val expected = legacyParseGridText(f)
            val fast = tryParseHotGridTextMessage(f)
            val full = parseGridTextMessage(f)
            assertNotNull("Hot parser should handle $f", fast)
            assertEquals(expected, fast)
            assertEquals(expected, full)
        }
        // Fallback for subscribed & escaped payloads
        val subscribed = """{"type":"subscribed","targets":["mac-mini","linux-box"],"version":3,"maxDim":480,"maxFps":2.0}"""
        assertNull(tryParseHotGridTextMessage(subscribed))
        assertEquals(legacyParseGridText(subscribed), parseGridTextMessage(subscribed))

        // Binary frame ByteString pre-validation parity
        val targets = listOf("mac-mini", "linux-box")
        val validBytes = ByteArray(7 + 8192).apply {
            this[0] = WS_GRID_FRAME_JPEG
            this[1] = 1
            this[5] = 42
            this[6] = 1
        }
        val validBs = validBytes.toByteString()
        assertEquals(parseGridBinaryFrame(validBytes, targets), parseGridBinaryFrame(validBs, targets))
        val invalidBs = ByteArray(7 + 8192).apply { this[0] = 0x7F }.toByteString()
        assertNull(parseGridBinaryFrame(invalidBs, targets))

        benchPairMs(
            label = "parseGridTextMessage hot (30k)",
            legacy = {
                var acc = 0
                repeat(10_000) { for (f in hotFrames) acc += legacyParseGridText(f).hashCode() }
                acc
            },
            optimized = {
                var acc = 0
                repeat(10_000) { for (f in hotFrames) acc += parseGridTextMessage(f).hashCode() }
                acc
            },
        )
    }

    // ---- 7. ChatHistoryCache: streaming JSON read/write vs full String buffering ----
    @Test
    fun benchmarkChatHistoryCacheStreaming() {
        runBlocking {
        val tempDir = Files.createTempDirectory("pebble-r10-cache").toFile()
        try {
            val messages = (1..150).map { i ->
                ChatMessage(
                    id = "msg_$i",
                    role = if (i % 2 == 0) "assistant" else "user",
                    text = "Message #$i: " + "benchmark payload text for cache streaming verification ".repeat(6),
                    createdAt = "2026-12-17T14:11:${(i % 60).toString().padStart(2, '0')}Z",
                )
            }
            val cache = ChatHistoryCache(tempDir)
            cache.writeBot("scope-1", "bot-1", messages, "etag-v1")
            val readBack = cache.readBot("scope-1", "bot-1")
            assertNotNull(readBack)
            assertEquals(150, readBack!!.messages.size)
            assertEquals(messages.first().text, readBack.messages.first().text)
            assertEquals(messages.last().id, readBack.messages.last().id)

            val legacyFile = File(tempDir, "legacy.json")
            val entry = CachedBotHistory(version = 1, scope = "scope-1", botId = "bot-1", etag = "etag-v1", updatedAt = 1L, messages = messages)
            legacyFile.writeText(HubJson.encodeToString(entry), Charsets.UTF_8)

            benchPairMs(
                label = "ChatHistoryCache read 150 msgs (40x)",
                warmupRuns = 2,
                measuredRuns = 5,
                legacy = {
                    var acc = 0
                    repeat(40) {
                        val raw = legacyFile.readText(Charsets.UTF_8)
                        acc += HubJson.decodeFromString<CachedBotHistory>(raw).messages.size
                    }
                    acc
                },
                optimized = {
                    var acc = 0
                    repeat(40) {
                        acc += (cache.readBotSync("scope-1", "bot-1")?.messages?.size ?: 0)
                    }
                    acc
                },
            )
        } finally {
            tempDir.deleteRecursively()
        }
        }
    }
}
