package ai.pebble.android

import ai.pebble.android.data.cleanDiscoveredHostName
import ai.pebble.android.data.formatByteSize
import ai.pebble.android.data.formatCostUsd
import ai.pebble.android.data.parseIpv4Packed
import ai.pebble.android.data.parseIpv6Bytes
import ai.pebble.android.data.plainPreviewFast
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.data.stripHttpSchemePrefix
import ai.pebble.android.data.stripLineBreaksFast
import ai.pebble.android.ui.bots.RoutineEditorInput
import ai.pebble.android.ui.bots.RoutineMode
import ai.pebble.android.ui.bots.RoutineSaveValidation
import ai.pebble.android.ui.bots.isValidBotId
import ai.pebble.android.ui.bots.isValidRoutineDailyAt
import ai.pebble.android.ui.bots.parseRoutineAsciiDigits
import ai.pebble.android.ui.bots.slugifyBotId
import ai.pebble.android.ui.bots.validateAndBuildRoutineBody
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.extractSafeAnchorHref
import ai.pebble.android.ui.chat.findClosingInlineTag
import ai.pebble.android.ui.chat.removeImageTokenFromDraft
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

/**
 * Round-13 Android performance benchmarks and deterministic correctness/parity tests.
 *
 * Uses interleaved warmup + median-of-runs timing and logs quantified [R13-BENCH] numbers.
 * Assertions are strictly deterministic (parity & structural correctness) so CI never flakes
 * under CPU contention.
 */
class AndroidPerfRound13BenchmarkTest {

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
        println("[R13-BENCH] $name: legacy=${"%.2f".format(legMs)}ms opt=${"%.2f".format(optMs)}ms speedup=${"%.2f".format(speedup)}x")
    }

    // ---- 1. StoreFormatters single-pass zero-regex plainPreview ----

    private val legacyPreviewCodeRegex = Regex("```[\\s\\S]*?```")
    private val legacyPreviewLinkRegex = Regex("\\[([^\\]]+)\\]\\((?:<[^>\\n]+>|[^)\\s]+(?:\\s+\"[^\"]*\")?)\\)")
    private val legacyPreviewMdRegex = Regex("[#>*`_\\[\\]]")
    private val legacyPreviewWsRegex = Regex("\\s+")

    private fun legacyPlainPreview(s: String, codeTag: String): String {
        if (s.isEmpty()) return ""
        var out = if (s.contains("```")) s.replace(legacyPreviewCodeRegex, codeTag) else s
        if (out.contains("](")) out = out.replace(legacyPreviewLinkRegex, "$1")
        return out.replace(legacyPreviewMdRegex, "").replace(legacyPreviewWsRegex, " ").trim()
    }

    @Test
    fun plainPreviewZeroRegexParityAndBenchmark() {
        val codeTag = "[Code]"
        val samples = listOf(
            "Check [Pebble Docs](https://pebble.ai/docs \"Main Docs\") and ```kotlin\nval x = 1\n``` now!",
            "## Summary\n> See [Release Notes](<https://example.com/a b/c>) & **bold** _italic_ `inline`",
            "Multiple ```js\nconsole.log(1)\n``` blocks and ```py\nprint(2)\n``` with [link1](https://a.test) and [link2](https://b.test \"t\")",
            "Unclosed ```fence and [broken](url without end and [ok](https://ok.test)",
            "   \n\t  ### Heading\n\n* item 1\n* item 2  ",
            "",
        )
        for (s in samples) {
            assertEquals("Mismatch for: $s", legacyPlainPreview(s, codeTag), plainPreviewFast(s, codeTag))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(4_000) {
                    for (s in samples) acc += legacyPlainPreview(s, codeTag).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(4_000) {
                    for (s in samples) acc += plainPreviewFast(s, codeTag).length
                }
                acc
            },
        )
        logBench("plainPreview_zero_regex_24k", legNs, optNs)
    }

    // ---- 2. Zero-Formatter formatCostUsd & formatByteSize ----

    private fun legacyFormatCostUsd(cost: Double): String = String.format(Locale.US, "$%.4f", cost)
    private fun legacyFormatByteSize(bytes: Long): String {
        if (bytes <= 0L) return ""
        if (bytes < 1024L) return "$bytes B"
        val kb = bytes / 1024.0
        if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
        val mb = kb / 1024.0
        if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
        return String.format(Locale.US, "%.1f GB", mb / 1024.0)
    }

    @Test
    fun formatCostAndByteSizeParityAndBenchmark() {
        val costs = doubleArrayOf(0.0, 0.0001, 0.0042, 0.01234, 0.12346, 1.5, 12.99996, 1234.5678, -0.0025)
        for (c in costs) {
            assertEquals("Cost mismatch for $c", legacyFormatCostUsd(c), formatCostUsd(c))
        }
        val sizes = longArrayOf(0L, 1L, 512L, 1023L, 1024L, 1536L, 524_288L, 1_048_576L, 2_621_440L, 1_073_741_824L, 3_758_096_384L)
        for (sz in sizes) {
            assertEquals("Size mismatch for $sz", legacyFormatByteSize(sz), formatByteSize(sz, includeGb = true))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(15_000) {
                    for (c in costs) acc += legacyFormatCostUsd(c).length
                    for (sz in sizes) acc += legacyFormatByteSize(sz).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(15_000) {
                    for (c in costs) acc += formatCostUsd(c).length
                    for (sz in sizes) acc += formatByteSize(sz, includeGb = true).length
                }
                acc
            },
        )
        logBench("formatCostUsd_and_formatByteSize_300k", legNs, optNs)
    }

    // ---- 3. MarkdownModels <details>/<summary> & MarkdownInline <a href> zero-regex ----

    private val legacyDetailsOpenRegex = Regex("^<details(\\s+open)?\\s*>", RegexOption.IGNORE_CASE)
    private val legacyDetailsCloseRegex = Regex("</details>", RegexOption.IGNORE_CASE)
    private val legacySummaryRegex = Regex("<summary>([\\s\\S]*?)</summary>", RegexOption.IGNORE_CASE)
    private val legacyAnchorRegex = Regex("<a\\s+[^>]*href\\s*=\\s*(?:\"([^\">]+)\"|'([^'>]+)')[^>]*>([\\s\\S]*?)</a>", RegexOption.IGNORE_CASE)

    private fun legacyExtractDetails(src: String): Pair<Boolean, String>? {
        val dm = legacyDetailsOpenRegex.find(src.trim()) ?: return null
        val isOpen = dm.value.contains("open", ignoreCase = true)
        var rawBlock = src.trim().substring(dm.range.last + 1)
        val closes = legacyDetailsCloseRegex.findAll(rawBlock).toList()
        if (closes.isNotEmpty()) rawBlock = rawBlock.substring(0, closes.last().range.first)
        rawBlock = rawBlock.trim()
        val sm = legacySummaryRegex.find(rawBlock)
        val summary = sm?.groupValues?.get(1)?.trim().orEmpty()
        return isOpen to summary
    }

    @Test
    fun markdownDetailsAndAnchorZeroRegexParityAndBenchmark() {
        val detailsDoc = """
            <details open>
            <summary>Build Logs</summary>
            Compiled 42 files cleanly with <a href="https://pebble.ai/report" target="_blank">full report</a>.
            </details>

            <DETAILS>
            <SUMMARY>Diagnostics</SUMMARY>
            See <a class="link" href='https://example.com/trace'>trace output</a>.
            </DETAILS>
        """.trimIndent()

        val blocks = MarkdownParser.parse(detailsDoc, useCache = false)
        assertEquals(2, blocks.size)
        val d0 = blocks[0] as MarkdownBlock.Details
        assertTrue(d0.isOpen)
        assertEquals("Build Logs", d0.summary)
        assertEquals(1, d0.body.size)
        val d1 = blocks[1] as MarkdownBlock.Details
        assertFalse(d1.isOpen)
        assertEquals("Diagnostics", d1.summary)
        assertEquals(1, d1.body.size)

        // Verify inline anchor parsing produces identical annotated text & link annotations
        val pal = PebblePalette.of(dark = false)
        val anchorSample = """See <a href="https://pebble.ai/docs">Docs</a> and <a class="x" href='https://example.org/a'>Example</a> and <a href="javascript:alert(1)">Unsafe</a>."""
        val rendered = buildInlineMarkdown(anchorSample, pal, Color.Black, useCache = false)
        assertEquals("See Docs and Example and Unsafe.", rendered.text)

        val detailsSample = "<details open>\n<summary>Build Logs</summary>\nBody line\n</details>"
        val legacyDet = legacyExtractDetails(detailsSample)
        assertEquals(true to "Build Logs", legacyDet)

        fun optExtractDetails(src: String): Pair<Boolean, String>? {
            var s = 0
            var e = src.length
            while (s < e && src[s].isWhitespace()) s++
            while (e > s && src[e - 1].isWhitespace()) e--
            val openEnd = MarkdownParser.matchDetailsOpenEnd(src, s, e)
            if (openEnd < 0) return null
            val isOpen = MarkdownParser.hasDetailsOpenAttr(src, s, openEnd)
            val closeIdx = MarkdownParser.lastIndexOfTagIgnoreCase(src, "</details>", openEnd, e)
            val bodyEnd = if (closeIdx >= 0) closeIdx else e
            val sumOpen = MarkdownParser.indexOfTagIgnoreCase(src, "<summary>", openEnd, bodyEnd)
            val sumClose = if (sumOpen >= 0) MarkdownParser.indexOfTagIgnoreCase(src, "</summary>", sumOpen + 9, bodyEnd) else -1
            val summary = if (sumOpen >= 0 && sumClose >= 0) src.substring(sumOpen + 9, sumClose).trim() else ""
            return isOpen to summary
        }
        assertEquals(legacyDet, optExtractDetails(detailsSample))

        fun optScanAnchors(src: String): Int {
            var total = 0
            var pos = src.indexOf("<a", ignoreCase = true)
            while (pos >= 0) {
                val gt = src.indexOf('>', pos + 2)
                if (gt < 0) break
                val href = extractSafeAnchorHref(src, pos, gt)
                if (href != null) {
                    val closeLt = findClosingInlineTag(src, gt + 1, src.length, "a")
                    if (closeLt >= 0) {
                        total += (closeLt - (gt + 1)) + href.length
                        pos = src.indexOf("<a", closeLt + 4, ignoreCase = true)
                        continue
                    }
                }
                pos = src.indexOf("<a", pos + 2, ignoreCase = true)
            }
            return total
        }
        var legAnchorTotal = 0
        for (m in legacyAnchorRegex.findAll(anchorSample)) {
            val href = (m.groupValues[1].ifEmpty { m.groupValues[2] }).trim()
            legAnchorTotal += m.groupValues[3].length + href.length
        }
        assertEquals(legAnchorTotal, optScanAnchors(anchorSample))

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(20_000) {
                    acc += legacyExtractDetails(detailsSample)?.second?.length ?: 0
                    for (m in legacyAnchorRegex.findAll(anchorSample)) {
                        val href = (m.groupValues[1].ifEmpty { m.groupValues[2] }).trim()
                        acc += m.groupValues[3].length + href.length
                    }
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(20_000) {
                    acc += optExtractDetails(detailsSample)?.second?.length ?: 0
                    acc += optScanAnchors(anchorSample)
                }
                acc
            },
        )
        logBench("markdown_details_and_anchor_zero_regex_20k", legNs, optNs)
    }

    // ---- 4. MessageBubble zero-regex removeImageTokenFromDraft ----

    private val legacyInlineImageTokenRegex = Regex("""\[(?:Image|\u56fe\u7247)\s*#(\d+)]""", RegexOption.IGNORE_CASE)
    private val legacyMultiSpaceTabRegex = Regex("[ \t]{2,}")

    private fun legacyRemoveImageTokenFromDraft(draft: String, removedIndex: Int): String {
        if (draft.isEmpty() || removedIndex <= 0) return draft
        var out = legacyInlineImageTokenRegex.replace(draft) { mr ->
            val num = mr.groupValues[1].toIntOrNull() ?: return@replace mr.value
            when {
                num == removedIndex -> ""
                num > removedIndex -> "[Image #${num - 1}]"
                else -> mr.value
            }
        }
        out = out.replace(legacyMultiSpaceTabRegex, " ")
        return if (out.isBlank()) "" else out
    }

    @Test
    fun removeImageTokenZeroRegexParityAndBenchmark() {
        val cases = listOf(
            "Compare [Image #1] and [Image #2] with [Image #3] please" to 2,
            "Check [\u56fe\u7247 #1]   [image#2]\t\t[IMAGE  #3]" to 1,
            "[Image #1]" to 1,
            "No tokens here\twith single tab and   triple space" to 1,
            "Keep [Image #1] and [not a token #x] and [Image #999999999999]" to 2,
            "" to 1,
        )
        for ((draft, idx) in cases) {
            assertEquals("Mismatch for '$draft' idx=$idx", legacyRemoveImageTokenFromDraft(draft, idx), removeImageTokenFromDraft(draft, idx))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(10_000) {
                    for ((d, i) in cases) acc += legacyRemoveImageTokenFromDraft(d, i).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(10_000) {
                    for ((d, i) in cases) acc += removeImageTokenFromDraft(d, i).length
                }
                acc
            },
        )
        logBench("removeImageTokenFromDraft_zero_regex_60k", legNs, optNs)
    }

    // ---- 5. LanDiscoveryBrowser zero-regex cleanDiscoveredHostName ----

    private val legacyPeerIdCompound = Regex("-[0-9a-fA-F]{4}-[0-9a-fA-F]{6,16}$")
    private val legacyPeerIdSingle = Regex("-[0-9a-fA-F]{8,16}$")
    private val legacyBonjourCollision = Regex("\\s+\\(\\d+\\)$")

    private fun legacyCleanDiscoveredHostName(raw: String): String {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return ""
        var s = trimmed
        val lower = s.lowercase()
        s = when {
            lower.endsWith(".local.") -> s.dropLast(7)
            lower.endsWith(".local") -> s.dropLast(6)
            else -> s
        }
        s = s.replace(legacyBonjourCollision, "")
        s = when {
            legacyPeerIdCompound.containsMatchIn(s) -> s.replace(legacyPeerIdCompound, "")
            legacyPeerIdSingle.containsMatchIn(s) -> s.replace(legacyPeerIdSingle, "")
            else -> s
        }
        s = s.trimEnd('-', '_', ' ').trimStart()
        return s.ifEmpty { trimmed }
    }

    @Test
    fun cleanDiscoveredHostNameZeroRegexParityAndBenchmark() {
        val samples = listOf(
            "Mac-Mini-a1b2-deadbeef01.local.",
            "MacBook-Pro-0123456789ab (2).local",
            "Studio-Host_  (12).LOCAL.",
            "dev-server-1234-abcdef123456",
            "plain-host",
            "  -deadbeef1234  ",
            "",
        )
        for (s in samples) {
            assertEquals("Mismatch for '$s'", legacyCleanDiscoveredHostName(s), cleanDiscoveredHostName(s))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += legacyCleanDiscoveredHostName(s).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += cleanDiscoveredHostName(s).length
                }
                acc
            },
        )
        logBench("cleanDiscoveredHostName_zero_regex_105k", legNs, optNs)
    }

    // ---- 6. ApiClient zero-split parseIpv6Bytes & zero-regex sanitizeTempFileName ----

    private val legacySafeFilenameRe = Regex("[^a-zA-Z0-9._-]")

    private fun legacyParseIpv6Bytes(raw: String): ByteArray? {
        if (!raw.contains(':')) return null
        val doubleColonIdx = raw.indexOf("::")
        if (doubleColonIdx >= 0 && raw.indexOf("::", doubleColonIdx + 2) >= 0) return null
        fun parseGroups(segment: String): List<Int>? {
            if (segment.isEmpty()) return emptyList()
            val parts = segment.split(':')
            val groups = ArrayList<Int>(parts.size + 1)
            for (i in parts.indices) {
                val part = parts[i]
                if (part.contains('.')) {
                    if (i != parts.lastIndex) return null
                    val v4 = parseIpv4Packed(part)
                    if (v4 < 0L) return null
                    val b0 = ((v4 ushr 24) and 0xFFL).toInt()
                    val b1 = ((v4 ushr 16) and 0xFFL).toInt()
                    val b2 = ((v4 ushr 8) and 0xFFL).toInt()
                    val b3 = (v4 and 0xFFL).toInt()
                    groups.add((b0 shl 8) or b1)
                    groups.add((b2 shl 8) or b3)
                } else {
                    if (part.isEmpty() || part.length > 4) return null
                    val value = part.toIntOrNull(16) ?: return null
                    if (value !in 0..0xFFFF) return null
                    groups.add(value)
                }
            }
            return groups
        }
        val fullGroups: List<Int> = if (doubleColonIdx >= 0) {
            val left = parseGroups(raw.substring(0, doubleColonIdx)) ?: return null
            val right = parseGroups(raw.substring(doubleColonIdx + 2)) ?: return null
            val missing = 8 - (left.size + right.size)
            if (missing <= 0) return null
            ArrayList<Int>(8).apply { addAll(left); repeat(missing) { add(0) }; addAll(right) }
        } else {
            val all = parseGroups(raw) ?: return null
            if (all.size != 8) return null
            all
        }
        val out = ByteArray(16)
        for (i in 0..7) {
            val g = fullGroups[i]
            out[i * 2] = ((g ushr 8) and 0xFF).toByte()
            out[i * 2 + 1] = (g and 0xFF).toByte()
        }
        return out
    }

    @Test
    fun parseIpv6BytesAndSanitizeTempFileNameParityAndBenchmark() {
        val ipv6Samples = listOf(
            "::1",
            "fe80::1",
            "fd00:1234:5678::abcd",
            "2001:0db8:85a3:0000:0000:8a2e:0370:7334",
            "::ffff:192.168.1.42",
            "fc00::10.0.0.1",
            "2001::1::2",
            "gggg::1",
            "1:2:3:4:5:6:7:8:9",
            "127.0.0.1",
            "fe80::1:",
        )
        for (ip in ipv6Samples) {
            val expected = legacyParseIpv6Bytes(ip)
            val actual = parseIpv6Bytes(ip)
            if (expected == null) {
                assertNull("Expected null for $ip", actual)
            } else {
                assertArrayEquals("Mismatch for $ip", expected, actual)
            }
        }
        assertEquals("report_2026_.pdf", sanitizeTempFileName("..", "dir/report (2026).pdf".replace('(', '_').replace(')', '_').replace(" ", "")))
        assertEquals("bad_name_1_.txt", sanitizeTempFileName("", "bad name#1!.txt"))
        assertEquals("file", sanitizeTempFileName("...", "..."))
        assertEquals("example.com:8080", stripHttpSchemePrefix("https://example.com:8080"))
        assertEquals("localhost:3000", stripHttpSchemePrefix("http://localhost:3000"))
        assertEquals("mesh://abc@1.2.3.4", stripLineBreaksFast("  mesh://abc\r\n@1.2.3.4\n  "))

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(15_000) {
                    for (ip in ipv6Samples) acc += (legacyParseIpv6Bytes(ip)?.size ?: 0)
                    acc += "bad name#1!.txt".replace(legacySafeFilenameRe, "_").length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(15_000) {
                    for (ip in ipv6Samples) acc += (parseIpv6Bytes(ip)?.size ?: 0)
                    acc += sanitizeTempFileName("", "bad name#1!.txt").length
                }
                acc
            },
        )
        logBench("parseIpv6Bytes_and_sanitizeTempFileName_180k", legNs, optNs)
    }

    // ---- 7. RoutineEditorSheet & CreateBotSheet zero-regex validators/slugifiers ----

    private val legacyBotSlugNonAlnum = Regex("[^a-z0-9_-]+")
    private val legacyBotSlugEdgeDash = Regex("^-+|-+$")
    private val legacyBotIdValid = Regex("^[a-zA-Z0-9][a-zA-Z0-9_-]*$")

    private fun legacySlugifyBotId(s: String): String =
        s.lowercase().replace(legacyBotSlugNonAlnum, "-").replace(legacyBotSlugEdgeDash, "")

    @Test
    fun routineAndBotSlugZeroRegexParityAndBenchmark() {
        val slugSamples = listOf(
            "My Coding Assistant!",
            "---Leading & Trailing---",
            "bot_v2-alpha 99",
            "   !!!   ",
            "ReleaseBot2026",
            "a---b___c",
        )
        for (s in slugSamples) {
            assertEquals("Slug mismatch for '$s'", legacySlugifyBotId(s), slugifyBotId(s))
        }
        val idSamples = listOf("bot-1", "A_b_C", "-invalid", "", "ok123", "bad space", "bad.dot")
        for (id in idSamples) {
            assertEquals("ID mismatch for '$id'", legacyBotIdValid.matches(id), isValidBotId(id))
        }
        val dailySamples = listOf("09:00", "23:59", "9:00", "09:0", "ab:cd", "09-00", "")
        for (d in dailySamples) {
            assertEquals("Daily mismatch for '$d'", Regex("^\\d{2}:\\d{2}$").matches(d), isValidRoutineDailyAt(d))
        }
        val timeoutSamples = listOf("30", "1", "300", "0", "-5", "abc", "12s", "")
        for (t in timeoutSamples) {
            val expected = if (Regex("^\\d+$").matches(t)) t.toIntOrNull() else null
            assertEquals("Timeout mismatch for '$t'", expected, parseRoutineAsciiDigits(t))
        }
        val validRes = validateAndBuildRoutineBody(
            RoutineEditorInput(
                name = "Morning Digest",
                mode = RoutineMode.DAILY,
                every = "60",
                daily = "08:30",
                cron = "",
                runAt = "",
                timezone = "Asia/Tokyo",
                watchCommand = "git status",
                watchTimeoutSec = "45",
                webhookTrigger = false,
                secret = "",
                clearSecret = false,
                webhookUrl = "",
                delivery = "receipt",
                permMode = "auto",
                prompt = "Summarize overnight commits",
                enabled = true,
            ),
        )
        assertTrue(validRes is RoutineSaveValidation.Valid)

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(10_000) {
                    for (s in slugSamples) acc += legacySlugifyBotId(s).length
                    for (id in idSamples) if (legacyBotIdValid.matches(id)) acc += 1
                    // Legacy compiled Regex fresh per validation call in RoutineEditorSheet
                    for (d in dailySamples) if (Regex("^\\d{2}:\\d{2}$").matches(d)) acc += 1
                    for (t in timeoutSamples) if (Regex("^\\d+$").matches(t)) acc += 1
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(10_000) {
                    for (s in slugSamples) acc += slugifyBotId(s).length
                    for (id in idSamples) if (isValidBotId(id)) acc += 1
                    for (d in dailySamples) if (isValidRoutineDailyAt(d)) acc += 1
                    for (t in timeoutSamples) if (parseRoutineAsciiDigits(t) != null) acc += 1
                }
                acc
            },
        )
        logBench("routine_and_botSlug_zero_regex_280k", legNs, optNs)
    }
}
