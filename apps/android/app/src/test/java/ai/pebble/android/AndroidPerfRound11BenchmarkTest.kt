package ai.pebble.android

import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.ParsedLoopbackLink
import ai.pebble.android.data.RipplePost
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.mergeRipplePostsBySeq
import ai.pebble.android.data.mergeTaskEventsBySeq
import ai.pebble.android.data.parseLoopbackHttpLink
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.highlightRanges
import ai.pebble.android.ui.desktop.V1ParamSets
import ai.pebble.android.ui.desktop.buildDesktopInputEnvelopeJson
import ai.pebble.android.ui.desktop.buildDesktopProfileJson
import ai.pebble.android.ui.desktop.buildDesktopQosFeedbackJson
import ai.pebble.android.ui.desktop.extractV1ParameterSets
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.URI

/**
 * Round-11 Android performance benchmarks and deterministic correctness/parity tests.
 *
 * Uses interleaved warmup + median-of-runs timing and logs quantified [R11-BENCH] numbers.
 * Assertions are strictly deterministic (parity & structural correctness) so CI never flakes
 * under CPU contention.
 */
class AndroidPerfRound11BenchmarkTest {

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
        println("[R11-BENCH] $name: legacy=${"%.2f".format(legMs)}ms opt=${"%.2f".format(optMs)}ms speedup=${"%.2f".format(speedup)}x")
    }

    // ---- 1. JsonElement?.asDisplayString() ----

    private fun legacyAsDisplayString(elem: JsonElement?): String? {
        val p = elem as? JsonPrimitive ?: return null
        if (p is JsonNull) return null
        p.booleanOrNull?.let { return if (it) "true" else "false" }
        p.intOrNull?.let { return it.toString() }
        p.doubleOrNull?.let { d -> return if (d % 1.0 == 0.0) d.toLong().toString() else d.toString() }
        return p.contentOrNull
    }

    @Test
    fun benchmarkAsDisplayString() {
        val samples: List<JsonElement?> = listOf(
            JsonPrimitive("bot_alpha_01"),
            JsonPrimitive("assistant"),
            JsonPrimitive("tool_use"),
            JsonPrimitive("2026-12-17T17:30:00.123Z"),
            JsonPrimitive("run_command"),
            JsonPrimitive("status"),
            JsonPrimitive(true),
            JsonPrimitive(false),
            JsonPrimitive(42),
            JsonPrimitive(1733180000000L),
            JsonPrimitive(2.0),
            JsonPrimitive(3.14),
            JsonNull,
            null,
            JsonObject(emptyMap()),
        )
        for (s in samples) {
            assertEquals("Parity mismatch for $s", legacyAsDisplayString(s), s.asDisplayString())
        }
        val iterations = 15_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += legacyAsDisplayString(s)?.length ?: 0
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (s in samples) acc += s.asDisplayString()?.length ?: 0
                }
                acc
            },
        )
        logBench("asDisplayString", legNs, optNs)
    }

    // ---- 2. parseLoopbackHttpLink() ----

    private fun legacyParseLoopbackHttpLink(rawHref: String): ParsedLoopbackLink? {
        val trimmed = rawHref.trim()
        if (trimmed.isEmpty()) return null
        val httpPrefix = "http" + "://"
        if (!trimmed.lowercase().startsWith(httpPrefix)) return null
        val uri = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val rawHost = uri.host?.trim()?.lowercase().orEmpty()
        val cleanHost = rawHost.removeSurrounding("[", "]")
        val isLoopback = cleanHost == "localhost" ||
            cleanHost == "127.0.0.1" ||
            cleanHost == "::1" ||
            cleanHost == "0.0.0.0"
        if (!isLoopback) return null
        val port = if (uri.port > 0) uri.port else 80
        if (port !in 1..65535) return null
        val rawPath = uri.rawPath?.takeIf { it.isNotEmpty() } ?: "/"
        val normalizedPath = buildString {
            if (!rawPath.startsWith("/")) append("/")
            append(rawPath)
            uri.rawQuery?.takeIf { it.isNotEmpty() }?.let { append("?").append(it) }
            uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { append("#").append(it) }
        }
        return ParsedLoopbackLink(port = port, path = normalizedPath, url = trimmed)
    }

    @Test
    fun benchmarkParseLoopbackHttpLink() {
        val urls = listOf(
            "http://localhost:3000/dashboard?tab=metrics#top",
            "HTTP://LOCALHOST:5173",
            "http://127.0.0.1:8080/api/v1/health",
            "http://[::1]:9000/preview?x=1",
            "http://0.0.0.0:4000/",
            "http://localhost",
            "http://localhost:3000/?",
            "http://localhost:3000/#",
            "http://localhost:3000?a=1",
            "http://example.com/docs/getting-started",
            "http://github.com/jarvisluk/pebble-bot",
            "https://localhost:3000/secure",
            "http://localhost:99999/badport",
            "http://localhost:3000/has space",
            "http://user@localhost:8080/auth",
            "mailto:test@example.com",
            "",
        )
        for (u in urls) {
            assertEquals("Loopback parity mismatch for '$u'", legacyParseLoopbackHttpLink(u), parseLoopbackHttpLink(u))
        }
        assertNull(parseLoopbackHttpLink("http://example.com/foo"))
        val iterations = 8_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (u in urls) acc += legacyParseLoopbackHttpLink(u)?.port ?: 0
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (u in urls) acc += parseLoopbackHttpLink(u)?.port ?: 0
                }
                acc
            },
        )
        logBench("parseLoopbackHttpLink", legNs, optNs)
    }

    // ---- 3. extractV1ParameterSets (Boyer-Moore-Horspool 3-byte stride Annex-B scan) ----

    private fun legacyExtractV1ParameterSets(data: ByteArray, isHevc: Boolean, offset: Int = 0, length: Int = data.size - offset): V1ParamSets {
        var vps: ByteArray? = null
        var sps: ByteArray? = null
        var pps: ByteArray? = null
        var naluCount = 0
        val end = minOf(data.size, offset + maxOf(0, length))
        var i = maxOf(0, offset)
        var start = -1
        fun recordRange(s: Int, e: Int) {
            if (s !in offset until e) return
            naluCount += 1
            val b0 = data[s].toInt()
            if (isHevc) {
                when ((b0 ushr 1) and 0x3F) {
                    32 -> vps = data.copyOfRange(s, e)
                    33 -> sps = data.copyOfRange(s, e)
                    34 -> pps = data.copyOfRange(s, e)
                }
            } else {
                when (b0 and 0x1F) {
                    7 -> sps = data.copyOfRange(s, e)
                    8 -> pps = data.copyOfRange(s, e)
                }
            }
        }
        while (i < end) {
            if (data[i] == 0.toByte() && i + 2 < end && data[i + 1] == 0.toByte()) {
                val scLen = when {
                    data[i + 2] == 1.toByte() -> 3
                    i + 3 < end && data[i + 2] == 0.toByte() && data[i + 3] == 1.toByte() -> 4
                    else -> 0
                }
                if (scLen > 0) {
                    recordRange(start, i)
                    i += scLen
                    start = i
                    continue
                }
            }
            i += 1
        }
        recordRange(start, end)
        return V1ParamSets(vps = vps, sps = sps, pps = pps, naluCount = naluCount)
    }

    private fun buildSyntheticAnnexBFrame(payloadBytes: Int, isHevc: Boolean): ByteArray {
        val out = ArrayList<Byte>(payloadBytes + 128)
        // Prefix byte (simulating V1 binary frame header at offset 0)
        out.add(0x02)
        // 4-byte start code + SPS (or VPS+SPS)
        if (isHevc) {
            out.addAll(listOf(0, 0, 0, 1, (32 shl 1).toByte(), 0x01, 0x0C, 0x01))
            out.addAll(listOf(0, 0, 1, (33 shl 1).toByte(), 0x01, 0x42, 0x01, 0x01))
            out.addAll(listOf(0, 0, 0, 0, 1, (34 shl 1).toByte(), 0x01, 0xC1.toByte()))
            out.addAll(listOf(0, 0, 0, 1, (19 shl 1).toByte(), 0x01))
        } else {
            out.addAll(listOf(0, 0, 0, 1, 0x67, 0x64, 0x00, 0x28, 0xAC.toByte()))
            out.addAll(listOf(0, 0, 1, 0x68, 0xEE.toByte(), 0x3C, 0x80.toByte()))
            out.addAll(listOf(0, 0, 0, 0, 1, 0x65, 0x88.toByte(), 0x84.toByte()))
        }
        // Deterministic pseudo-random compressed slice payload without accidental 00 00 01
        var x = 0x12345678
        repeat(payloadBytes) {
            x = x * 1664525 + 1013904223
            var b = (x ushr 24) and 0xFF
            if (b <= 1) b = (b + 3)
            out.add(b.toByte())
        }
        return out.toByteArray()
    }

    @Test
    fun benchmarkExtractV1ParameterSetsAnnexBScan() {
        val h264Frame = buildSyntheticAnnexBFrame(128 * 1024, isHevc = false)
        val hevcFrame = buildSyntheticAnnexBFrame(128 * 1024, isHevc = true)

        val legH264 = legacyExtractV1ParameterSets(h264Frame, isHevc = false, offset = 1, length = h264Frame.size - 1)
        val optH264 = extractV1ParameterSets(h264Frame, isHevc = false, offset = 1, length = h264Frame.size - 1)
        assertEquals(legH264.naluCount, optH264.naluCount)
        assertArrayEquals(legH264.sps, optH264.sps)
        assertArrayEquals(legH264.pps, optH264.pps)

        val legHevc = legacyExtractV1ParameterSets(hevcFrame, isHevc = true, offset = 1, length = hevcFrame.size - 1)
        val optHevc = extractV1ParameterSets(hevcFrame, isHevc = true, offset = 1, length = hevcFrame.size - 1)
        assertEquals(legHevc.naluCount, optHevc.naluCount)
        assertArrayEquals(legHevc.vps, optHevc.vps)
        assertArrayEquals(legHevc.sps, optHevc.sps)
        assertArrayEquals(legHevc.pps, optHevc.pps)

        val runs = 400
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(runs) {
                    acc += legacyExtractV1ParameterSets(h264Frame, isHevc = false, offset = 1, length = h264Frame.size - 1).naluCount
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(runs) {
                    acc += extractV1ParameterSets(h264Frame, isHevc = false, offset = 1, length = h264Frame.size - 1).naluCount
                }
                acc
            },
        )
        logBench("extractV1ParameterSets_128KB", legNs, optNs)
    }

    // ---- 4. DesktopStreamHub zero-JSONObject serialization ----

    @Test
    fun verifyDesktopStreamJsonBuilders() {
        val qos = buildDesktopQosFeedbackJson(rttMs = 14.5, decodeMs = 3.2, decodedFps = 60, droppedFrames = 1, queueDepth = 2)
        val qosObj = HubJson.parseToJsonElement(qos).jsonObject
        assertEquals("qos_feedback", qosObj["type"]?.asDisplayString())
        assertEquals("14.5", qosObj["rttMs"]?.asDisplayString())
        assertEquals("3.2", qosObj["decodeMs"]?.asDisplayString())
        assertEquals("60", qosObj["decodedFps"]?.asDisplayString())
        assertEquals("1", qosObj["droppedFrames"]?.asDisplayString())
        assertEquals("2", qosObj["queueDepth"]?.asDisplayString())

        val prof = buildDesktopProfileJson("ultra", 3840, 2160)
        val profObj = HubJson.parseToJsonElement(prof).jsonObject
        assertEquals("profile", profObj["type"]?.asDisplayString())
        assertEquals("ultra", profObj["preset"]?.asDisplayString())
        assertEquals("3840", profObj["maxWidth"]?.asDisplayString())
        assertEquals("2160", profObj["maxHeight"]?.asDisplayString())

        val env = buildDesktopInputEnvelopeJson("""{"kind":"click","x":0.5,"y":0.5}""")
        val envObj = HubJson.parseToJsonElement(env).jsonObject
        assertEquals("input", envObj["type"]?.asDisplayString())
        assertEquals("click", envObj["event"]?.jsonObject?.get("kind")?.asDisplayString())
    }

    // ---- 5. MarkdownParser.sanitizeHtml() fast-path & range-based block parsing ----

    private val legacyUnsafeBlockHtmlRegex = Regex(
        "<(script|style|iframe|object|embed)\\b[^>]*>[\\s\\S]*?</\\1>|<\\/?(?:script|style|iframe|object|embed)\\b[^>]*>",
        RegexOption.IGNORE_CASE,
    )

    private fun legacySanitizeHtml(src: String): String =
        if (!src.contains('<')) src else legacyUnsafeBlockHtmlRegex.replace(src, "")

    @Test
    fun benchmarkMarkdownSanitizeHtmlAndBlockParse() {
        val cleanDocWithAngleBrackets = buildString {
            appendLine("# Generic Types & Performance Audit")
            appendLine()
            appendLine("Compare `Map<String, List<BotStatus>>` vs `ArrayList<Pair<Int, String>>` where `a < b` and `x <= y`.")
            appendLine("See <https://pebble.ai/docs> for details.")
            appendLine()
            appendLine("<hr/>")
            appendLine()
            appendLine("| Component | Complexity | Allocation |")
            appendLine("| :--- | :---: | ---: |")
            repeat(15) { i ->
                appendLine("| Parser_$i | O(N) | Zero-copy<T> |")
            }
            appendLine()
            repeat(15) { i ->
                appendLine("- [x] Verified `List<Item_$i>` fast path with `<T>`")
            }
            appendLine()
            appendLine("[^1]: Footnote with `Result<Unit>` reference")
            appendLine("![diagram](https://pebble.ai/img/arch.png)")
        }

        // Verify parity on both clean and dirty HTML inputs
        assertSame(cleanDocWithAngleBrackets, MarkdownParser.sanitizeHtml(cleanDocWithAngleBrackets))
        assertEquals(legacySanitizeHtml(cleanDocWithAngleBrackets), MarkdownParser.sanitizeHtml(cleanDocWithAngleBrackets))

        val dirtyInputs = listOf(
            "Hello <script>alert(1)</script> world",
            "Before <STYLE type='text/css'>body{color:red}</STYLE> after",
            "Embed <iframe src='x'></iframe> and <embed src='y'> end",
            "Safe <scripting>tag</scripting> and <List<String>>",
        )
        for (d in dirtyInputs) {
            assertEquals("sanitizeHtml parity mismatch for $d", legacySanitizeHtml(d), MarkdownParser.sanitizeHtml(d))
        }

        val blocks = MarkdownParser.parse(cleanDocWithAngleBrackets, useCache = false)
        assertTrue(blocks.any { it is MarkdownBlock.Heading })
        assertTrue(blocks.any { it is MarkdownBlock.Rule })
        assertTrue(blocks.any { it is MarkdownBlock.Table })
        assertTrue(blocks.any { it is MarkdownBlock.ListBlock })
        assertTrue(blocks.any { it is MarkdownBlock.Footnote })
        assertTrue(blocks.any { it is MarkdownBlock.ImageBlock })

        val iterations = 4_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    acc += legacySanitizeHtml(cleanDocWithAngleBrackets).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    acc += MarkdownParser.sanitizeHtml(cleanDocWithAngleBrackets).length
                }
                acc
            },
        )
        logBench("MarkdownParser.sanitizeHtml_cleanAngleBrackets", legNs, optNs)
    }

    // ---- 6. mergeTaskEventsBySeq & mergeRipplePostsBySeq monotonic fast-path ----

    private fun legacyMergeTaskEvents(existing: List<BotTaskEvent>, incoming: List<BotTaskEvent>): List<BotTaskEvent> {
        val bySeq = LinkedHashMap<Long, BotTaskEvent>()
        for (ev in existing) bySeq[ev.seq] = ev
        for (ev in incoming) bySeq[ev.seq] = ev
        return bySeq.values.sortedBy { it.seq }
    }

    private fun legacyMergeRipplePosts(existing: List<RipplePost>, incoming: List<RipplePost>): List<RipplePost> {
        val merged = existing.toMutableList()
        val seen = existing.map { it.seq }.toHashSet()
        for (p in incoming) {
            if (seen.add(p.seq)) merged.add(p)
        }
        merged.sortBy { it.seq }
        return merged
    }

    @Test
    fun benchmarkMonotonicEventAndRippleMerges() {
        val existingEvents = List(500) { i ->
            BotTaskEvent(seq = (i + 1).toLong(), taskId = "task_1", botId = "bot_1", eventType = "tool_use", createdAt = "2026-12-17T00:00:00Z")
        }
        val incomingEvents = List(20) { i ->
            BotTaskEvent(seq = (501 + i).toLong(), taskId = "task_1", botId = "bot_1", eventType = "tool_use", createdAt = "2026-12-17T00:01:00Z")
        }
        val overlappingEvents = listOf(
            BotTaskEvent(seq = 499L, taskId = "task_1", botId = "bot_1", eventType = "message", createdAt = "2026-12-17T00:01:00Z"),
            BotTaskEvent(seq = 505L, taskId = "task_1", botId = "bot_1", eventType = "tool_use", createdAt = "2026-12-17T00:01:00Z"),
            BotTaskEvent(seq = 502L, taskId = "task_1", botId = "bot_1", eventType = "tool_use", createdAt = "2026-12-17T00:01:00Z"),
        )
        assertEquals(legacyMergeTaskEvents(existingEvents, incomingEvents), mergeTaskEventsBySeq(existingEvents, incomingEvents))
        assertEquals(legacyMergeTaskEvents(existingEvents, overlappingEvents), mergeTaskEventsBySeq(existingEvents, overlappingEvents))

        val existingPosts = List(400) { i ->
            RipplePost(seq = (i + 1).toLong(), rippleId = "rip_1", body = "post $i")
        }
        val incomingPosts = List(15) { i ->
            RipplePost(seq = (401 + i).toLong(), rippleId = "rip_1", body = "new $i")
        }
        val dupPosts = listOf(
            RipplePost(seq = 400L, rippleId = "rip_1", body = "dup"),
            RipplePost(seq = 402L, rippleId = "rip_1", body = "ooo"),
        )
        assertEquals(legacyMergeRipplePosts(existingPosts, incomingPosts), mergeRipplePostsBySeq(existingPosts, incomingPosts))
        assertEquals(legacyMergeRipplePosts(existingPosts, dupPosts), mergeRipplePostsBySeq(existingPosts, dupPosts))

        val iterations = 2_000
        val (legEvNs, optEvNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) { acc += legacyMergeTaskEvents(existingEvents, incomingEvents).size }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) { acc += mergeTaskEventsBySeq(existingEvents, incomingEvents).size }
                acc
            },
        )
        logBench("mergeTaskEventsBySeq_monotonic500+20", legEvNs, optEvNs)

        val (legRpNs, optRpNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) { acc += legacyMergeRipplePosts(existingPosts, incomingPosts).size }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) { acc += mergeRipplePostsBySeq(existingPosts, incomingPosts).size }
                acc
            },
        )
        logBench("mergeRipplePostsBySeq_monotonic400+15", legRpNs, optRpNs)
    }

    // ---- 7. highlightRanges() ASCII case-insensitive fast scanner ----

    private fun legacyHighlightRanges(text: String, query: String): List<IntRange> {
        val q = query.trim()
        if (q.isEmpty() || text.isEmpty()) return emptyList()
        val out = mutableListOf<IntRange>()
        var pos = 0
        while (pos <= text.length - q.length) {
            val idx = text.indexOf(q, startIndex = pos, ignoreCase = true)
            if (idx < 0) break
            out.add(idx until idx + q.length)
            pos = idx + q.length
        }
        return out
    }

    @Test
    fun benchmarkHighlightRangesAsciiFastPath() {
        val haystack = buildString {
            repeat(60) { i ->
                append("PebbleBot turn $i executed run_command and updated DesktopStreamHub with status=OK. ")
            }
        }
        val queries = listOf("desktopstreamhub", "PEBBLEBOT", "run_command", "nonexistent_token", "status=ok")
        for (q in queries) {
            assertEquals("Parity mismatch for query '$q'", legacyHighlightRanges(haystack, q), highlightRanges(haystack, q))
        }
        // Unicode fallback parity
        val unicodeHay = "Café résumé café"
        assertEquals(legacyHighlightRanges(unicodeHay, "CAFÉ"), highlightRanges(unicodeHay, "CAFÉ"))

        val iterations = 2_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iterations) {
                    for (q in queries) acc += legacyHighlightRanges(haystack, q).size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iterations) {
                    for (q in queries) acc += highlightRanges(haystack, q).size
                }
                acc
            },
        )
        logBench("highlightRanges_asciiFastPath", legNs, optNs)
    }
}
