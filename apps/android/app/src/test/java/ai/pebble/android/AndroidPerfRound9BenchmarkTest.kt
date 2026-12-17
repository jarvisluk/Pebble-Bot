package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.classifyToolName
import ai.pebble.android.data.classifyToolNameUncached
import ai.pebble.android.data.formatCompactModelName
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.formatStamp
import ai.pebble.android.data.humanizeModelSlug
import ai.pebble.android.data.humanizeModelSlugUncached
import ai.pebble.android.data.normalizeToolLabel
import ai.pebble.android.data.parseIsoInstantFast
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopV2CodecConfig
import ai.pebble.android.ui.desktop.DesktopV2ParamSet
import ai.pebble.android.ui.desktop.DesktopV2Protocol
import ai.pebble.android.ui.desktop.extractV1ParameterSets
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.desktop.tryParseHotControlMessage
import ai.pebble.android.ui.theme.clampBotTagInput
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import kotlin.system.measureNanoTime

/**
 * Round-9 Android performance benchmark & parity verification suite.
 * Compares pre-Round-9 legacy baselines against Round-9 optimizations using
 * interleaved warmup + median-of-runs timing. Assertions verify deterministic
 * functional parity only (no flaky wall-clock speedup assertions in CI).
 */
class AndroidPerfRound9BenchmarkTest {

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
            "[R9-BENCH] %-38s | before=%7.3f ms | after=%7.3f ms | speedup=%6.2fx (sink=%d)"
                .format(label, legMs, optMs, speedup, sink and 0xFF)
        )
        return legMs to optMs
    }

    // ---- 1. StoreFormatters: Fast ASCII ISO-8601 parseIsoInstantFast ----
    @Test
    fun benchmarkIsoInstantFastParser() {
        val samples = listOf(
            "1970-01-01T00:00:00Z",
            "2024-02-29T23:59:59.999999999Z",
            "2026-12-17T14:11:44Z",
            "2026-12-17T14:11:44.5Z",
            "2026-12-17T14:11:44.123Z",
            "2026-12-17T14:11:44.123456Z",
            "2026-12-17T23:11:44+09:00",
            "2026-12-17T06:11:44.042-08:00",
            "2000-02-29T12:00:00Z",
        )
        for (iso in samples) {
            val expected = Instant.parse(iso)
            val actual = parseIsoInstantFast(iso)
            assertEquals("ISO mismatch for $iso", expected, actual)
        }
        // Invalid dates must return null so fallback/rejection behaves cleanly
        assertNull(parseIsoInstantFast("2025-02-29T00:00:00Z"))
        assertNull(parseIsoInstantFast("2026-13-01T00:00:00Z"))
        assertNull(parseIsoInstantFast("not-a-timestamp"))
        assertNull(parseIsoInstantFast("2026-12-17T14:11:44.Z"))

        benchPairMs(
            label = "parseIsoInstantFast (36k)",
            legacy = {
                var acc = 0L
                repeat(4000) {
                    for (s in samples) acc += Instant.parse(s).epochSecond
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(4000) {
                    for (s in samples) acc += parseIsoInstantFast(s)!!.epochSecond
                }
                acc
            },
        )
    }

    // ---- 2. StoreFormatters: humanizeModelSlug LRU + zero-regex formatCompactModelName + zero-key formatStamp ----
    private val legacyModelDateRegex = Regex("-\\d{8}$")
    private fun legacyFormatCompactModelName(rawModel: String, fallback: String): String {
        val trimmed = rawModel.trim()
        if (trimmed.isEmpty()) return fallback
        val slashIdx = trimmed.lastIndexOf('/')
        val withoutProvider = if (slashIdx >= 0) {
            trimmed.substring(slashIdx + 1).trim().ifEmpty { trimmed }
        } else {
            trimmed
        }
        val stripped = withoutProvider.replace(legacyModelDateRegex, "").trim()
        return stripped.ifEmpty { fallback }
    }

    @Test
    fun benchmarkStoreFormattersModelAndTime() {
        val models = listOf(
            "anthropic/claude-sonnet-4-5-20250929",
            "openai/gpt-5-codex",
            "google/gemini-2-5-pro",
            "deepseek/deepseek-r1-70b",
            "claude-opus-4-20250514",
            "openai/o3-mini",
            "glm-4-5@128k",
            "qwen3-32b",
        )
        for (m in models) {
            assertEquals(legacyFormatCompactModelName(m, "auto"), formatCompactModelName(m, "auto"))
            assertEquals(humanizeModelSlugUncached(m), humanizeModelSlug(m))
        }
        benchPairMs(
            label = "formatCompactModelName (40k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (m in models) acc += legacyFormatCompactModelName(m, "auto").length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (m in models) acc += formatCompactModelName(m, "auto").length }
                acc
            },
        )
        benchPairMs(
            label = "humanizeModelSlug cached (40k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (m in models) acc += humanizeModelSlugUncached(m).length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (m in models) acc += humanizeModelSlug(m).length }
                acc
            },
        )
        // Verify formatStamp / formatShortTime cache invalidation across language flips
        val ts = "2026-12-17T14:11:44Z"
        L.lang = "en"
        val enStamp = formatStamp(ts)
        val enShort = formatShortTime(ts)
        assertTrue(enStamp.isNotEmpty())
        assertTrue(enShort.isNotEmpty())
        L.lang = "zh"
        val zhStamp = formatStamp(ts)
        assertTrue(zhStamp.isNotEmpty())
        L.lang = "en"
        assertEquals(enStamp, formatStamp(ts))
    }

    // ---- 3. ToolSummary: zero-regex normalizeToolLabel + cached classifyToolName ----
    private val legacyToolWsRe = Regex("\\s+")
    private fun legacyNormalizeToolLabel(raw: String): String =
        raw.trim().replace(legacyToolWsRe, " ")

    @Test
    fun benchmarkToolSummary() {
        val labels = listOf(
            "read_file",
            "bash",
            "grep_search",
            "  multi_replace_file_content  ",
            "mcp__github__search_code",
            "web\t\n  fetch",
            "run_in_terminal",
            "custom:tool-name",
            "   ",
            "",
        )
        for (l in labels) {
            assertEquals("normalizeToolLabel mismatch for '$l'", legacyNormalizeToolLabel(l), normalizeToolLabel(l))
            assertEquals("classifyToolName mismatch for '$l'", classifyToolNameUncached(l), classifyToolName(l))
        }
        benchPairMs(
            label = "normalizeToolLabel zero-re (50k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (l in labels) acc += legacyNormalizeToolLabel(l).length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (l in labels) acc += normalizeToolLabel(l).length }
                acc
            },
        )
        benchPairMs(
            label = "classifyToolName cached (50k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (l in labels) acc += classifyToolNameUncached(l).ordinal }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (l in labels) acc += classifyToolName(l).ordinal }
                acc
            },
        )
    }

    // ---- 4. MarkdownParser: zero-split parseUncached & fast splitTableCells ----
    @Test
    fun benchmarkMarkdownParserZeroSplit() {
        val codeLines = (1..120).joinToString("\n") { idx ->
            "    val item$idx = computeMetric(input = $idx, factor = 2.5)"
        }
        val tableRows = (1..25).joinToString("\n") { idx ->
            "| Subsystem $idx | ${idx * 12} ms | ${idx * 2} ms | 6.0x |"
        }
        val doc = buildString {
            appendLine("# Round-9 Performance Report")
            appendLine()
            appendLine("This paragraph spans multiple lines to verify")
            appendLine("that contiguous paragraph slicing preserves newlines")
            appendLine("without per-line string allocations.")
            appendLine()
            appendLine("```kotlin")
            appendLine(codeLines)
            appendLine("```")
            appendLine()
            appendLine("| Target | Before | After | Speedup |")
            appendLine("| :--- | ---: | ---: | :---: |")
            appendLine(tableRows)
            appendLine()
            appendLine("> Nested quote line 1")
            appendLine(">> Nested quote line 2")
            appendLine()
            appendLine("- First bullet item")
            appendLine("- Second bullet item")
            appendLine()
            appendLine("---")
            appendLine()
            appendLine("[^1]: Footnote reference")
        }

        val blocks = MarkdownParser.parse(doc, useCache = false)
        assertTrue("Expected at least 8 blocks, got ${blocks.size}", blocks.size >= 8)
        assertEquals(MarkdownBlock.Heading(1, "Round-9 Performance Report"), blocks[0])
        val para = blocks[1] as MarkdownBlock.Para
        assertTrue(para.text.contains("multiple lines") && para.text.contains("\n"))
        val code = blocks[2] as MarkdownBlock.Code
        assertEquals("kotlin", code.lang)
        assertEquals(codeLines, code.body)
        val table = blocks[3] as MarkdownBlock.Table
        assertEquals(listOf("Target", "Before", "After", "Speedup"), table.headers)
        assertEquals(25, table.rows.size)
        assertEquals(listOf("Subsystem 1", "12 ms", "2 ms", "6.0x"), table.rows.first())

        // Verify escaped pipe table cells still parse accurately
        val escapedTable = "| Col A | Col B |\n| --- | --- |\n| a\\|b | c |"
        val escBlocks = MarkdownParser.parse(escapedTable, useCache = false)
        val escTbl = escBlocks.first() as MarkdownBlock.Table
        assertEquals(listOf("a|b", "c"), escTbl.rows.first())

        // Verify unclosed code block with trailing newline
        val unclosed = "```sh\necho hi\n"
        val unclosedCode = MarkdownParser.parse(unclosed, useCache = false).first() as MarkdownBlock.Code
        assertEquals("echo hi\n", unclosedCode.body)

        // Benchmark against legacy split('\n') + trim + joinToString code-block/table baseline
        fun legacyParseCodeAndTableScan(s: String): Int {
            val lines = s.split('\n')
            var acc = 0
            var i = 0
            while (i < lines.size) {
                val t = lines[i].trim()
                if (t.startsWith("```")) {
                    val body = ArrayList<String>(8)
                    i++
                    while (i < lines.size && lines[i].trim() != "```") {
                        body.add(lines[i]); i++
                    }
                    acc += body.joinToString("\n").length
                    i++
                } else if (t.contains('|')) {
                    val cur = StringBuilder()
                    val cells = ArrayList<String>(4)
                    var trimmed = t
                    if (trimmed.startsWith("|")) trimmed = trimmed.substring(1)
                    if (trimmed.endsWith("|")) trimmed = trimmed.substring(0, trimmed.length - 1)
                    for (ch in trimmed) {
                        if (ch == '|') { cells.add(cur.toString().trim()); cur.setLength(0) } else cur.append(ch)
                    }
                    cells.add(cur.toString().trim())
                    acc += cells.size
                    i++
                } else {
                    acc += t.length
                    i++
                }
            }
            return acc
        }

        benchPairMs(
            label = "MarkdownParser.parseUncached (1k)",
            legacy = {
                var acc = 0
                repeat(1000) { acc += legacyParseCodeAndTableScan(doc) }
                acc
            },
            optimized = {
                var acc = 0
                repeat(1000) { acc += MarkdownParser.parse(doc, useCache = false).size }
                acc
            },
        )
    }

    // ---- 5. DesktopControlClient: Fast-path control frame parsing ----
    private fun legacyParseControlHot(text: String): DesktopControlMessage? = runCatching {
        val obj = HubJson.parseToJsonElement(text).jsonObject
        when (obj["type"]?.asDisplayString()?.lowercase()) {
            "input_ack" -> DesktopControlMessage.InputAck(
                id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L,
                ok = obj["ok"]?.jsonPrimitive?.booleanOrNull ?: false,
                code = obj["code"]?.asDisplayString().orEmpty(),
                error = obj["error"]?.asDisplayString().orEmpty(),
                ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
                editable = obj["editable"]?.jsonPrimitive?.booleanOrNull,
            )
            "pong" -> DesktopControlMessage.Pong(ts = obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L)
            "cursor_shape" -> {
                val shape = obj["shape"]?.asDisplayString()
                    ?: obj["cursor"]?.asDisplayString()
                    ?: "default"
                DesktopControlMessage.CursorShape(shape = shape.trim().lowercase().ifEmpty { "default" })
            }
            else -> null
        }
    }.getOrNull()

    @Test
    fun benchmarkDesktopControlHotParser() {
        val frames = listOf(
            """{"type":"input_ack","id":421,"ok":true,"editable":false}""",
            """{"type":"input_ack","id":422,"ok":false,"code":"control_held","error":"busy","ownerClientName":"MacBook"}""",
            """{"type":"pong","ts":1765980704123}""",
            """{"type":"cursor_shape","shape":"pointer"}""",
            """{"type":"cursor_shape","cursor":"IBeam"}""",
        )
        for (f in frames) {
            val expected = legacyParseControlHot(f)
            val fast = tryParseHotControlMessage(f)
            val full = parseControlTextMessage(f)
            assertNotNull("Fast parser should handle $f", fast)
            assertEquals("Fast parser mismatch for $f", expected, fast)
            assertEquals("Full parser mismatch for $f", expected, full)
        }
        // Escaped strings must safely fall back to HubJson and still parse identically
        val escapedAck = """{"type":"input_ack","id":9,"ok":false,"error":"line1\nline2"}"""
        assertNull(tryParseHotControlMessage(escapedAck))
        assertEquals(legacyParseControlHot(escapedAck), parseControlTextMessage(escapedAck))

        // Non-hot frames (hello) must return null from fast path and parse via fallback
        val hello = """{"type":"hello","target":"local","platform":"darwin","inputEnabled":true}"""
        assertNull(tryParseHotControlMessage(hello))
        assertTrue(parseControlTextMessage(hello) is DesktopControlMessage.Hello)

        benchPairMs(
            label = "parseControlTextMessage hot (25k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (f in frames) acc += legacyParseControlHot(f).hashCode() }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (f in frames) acc += parseControlTextMessage(f).hashCode() }
                acc
            },
        )
    }

    // ---- 6. DesktopV2Protocol.buildMediaCodecCsd & V1 zero-copy extractV1ParameterSets ----
    @Test
    fun benchmarkDesktopVideoHotPaths() {
        // Build realistic 64KB V1 H.264 frame with 1-byte header prefix
        val raw = ByteArray(1 + 65536)
        raw[0] = 0x02 // V1 H.264 keyframe tag
        // SPS NALU (type 7) at offset 1
        raw[1] = 0; raw[2] = 0; raw[3] = 0; raw[4] = 1; raw[5] = 0x67; raw[6] = 0x42; raw[7] = 0x00; raw[8] = 0x1E
        // PPS NALU (type 8) at offset 9
        raw[9] = 0; raw[10] = 0; raw[11] = 0; raw[12] = 1; raw[13] = 0x68; raw[14] = 0xCE.toByte()
        // IDR NALU (type 5) at offset 15
        raw[15] = 0; raw[16] = 0; raw[17] = 0; raw[18] = 1; raw[19] = 0x65
        for (i in 20 until raw.size) raw[i] = ((i * 31) and 0x7F).toByte()

        val legacyPayload = raw.copyOfRange(1, raw.size)
        val expectedPs = extractV1ParameterSets(legacyPayload, isHevc = false)
        val zeroCopyPs = extractV1ParameterSets(raw, isHevc = false, offset = 1, length = raw.size - 1)
        assertEquals(expectedPs.naluCount, zeroCopyPs.naluCount)
        assertArrayEquals(expectedPs.sps, zeroCopyPs.sps)
        assertArrayEquals(expectedPs.pps, zeroCopyPs.pps)

        benchPairMs(
            label = "V1 frame extract zero-copy (2k)",
            legacy = {
                var acc = 0
                repeat(2000) {
                    val copy = raw.copyOfRange(1, raw.size)
                    acc += extractV1ParameterSets(copy, isHevc = false).naluCount
                }
                acc
            },
            optimized = {
                var acc = 0
                repeat(2000) {
                    acc += extractV1ParameterSets(raw, isHevc = false, offset = 1, length = raw.size - 1).naluCount
                }
                acc
            },
        )

        // Verify buildMediaCodecCsd for both H.264 and HEVC
        val h264Cfg = DesktopV2CodecConfig(
            codecStr = "avc1",
            description = ByteArray(0),
            paramSets = listOf(
                DesktopV2ParamSet(7, byteArrayOf(0x67, 0x42, 0x00, 0x1E)),
                DesktopV2ParamSet(8, byteArrayOf(0x68, 0xCE.toByte())),
            ),
        )
        val h264Csd = DesktopV2Protocol.buildMediaCodecCsd(h264Cfg, isHevc = false)
        assertNotNull(h264Csd)
        assertArrayEquals(byteArrayOf(0, 0, 0, 1, 0x67, 0x42, 0x00, 0x1E), h264Csd!!.first)
        assertArrayEquals(byteArrayOf(0, 0, 0, 1, 0x68, 0xCE.toByte()), h264Csd.second)

        val hevcCfg = DesktopV2CodecConfig(
            codecStr = "hvc1",
            description = ByteArray(0),
            paramSets = listOf(
                DesktopV2ParamSet(34, byteArrayOf(0x44, 0x01)),
                DesktopV2ParamSet(32, byteArrayOf(0x40, 0x01)),
                DesktopV2ParamSet(33, byteArrayOf(0x42, 0x01)),
            ),
        )
        val hevcCsd = DesktopV2Protocol.buildMediaCodecCsd(hevcCfg, isHevc = true)
        assertNotNull(hevcCsd)
        assertNull(hevcCsd!!.second)
        assertArrayEquals(
            byteArrayOf(0, 0, 0, 1, 0x40, 0x01, 0, 0, 0, 1, 0x42, 0x01, 0, 0, 0, 1, 0x44, 0x01),
            hevcCsd.first,
        )
    }

    // ---- 7. Components: clampBotTagInput zero-regex fast path ----
    private fun legacyClampBotTagInput(raw: String): String {
        val single = raw.replace(Regex("[\\r\\n\\t]+"), " ")
        return if (single.length <= 16) single else single.take(16)
    }

    @Test
    fun benchmarkClampBotTagInput() {
        val inputs = listOf(
            "research",
            "prod-ops",
            "a\nb\tc",
            "very-long-tag-name-exceeding-limit",
            "foo\r\n\tbar\nbaz\tqux123456",
            "",
        )
        for (s in inputs) {
            assertEquals("clampBotTagInput mismatch for '$s'", legacyClampBotTagInput(s), clampBotTagInput(s))
        }
        benchPairMs(
            label = "clampBotTagInput zero-re (60k)",
            legacy = {
                var acc = 0
                repeat(10000) { for (s in inputs) acc += legacyClampBotTagInput(s).length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(10000) { for (s in inputs) acc += clampBotTagInput(s).length }
                acc
            },
        )
    }
}
