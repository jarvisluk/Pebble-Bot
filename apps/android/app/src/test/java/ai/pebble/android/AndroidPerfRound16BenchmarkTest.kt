package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MeshHintsMemoryCache
import ai.pebble.android.data.decodeTimedDirectMeshHintsMap
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.bytesToLowerHexFast
import ai.pebble.android.data.startsWithMeshScheme
import ai.pebble.android.ui.chat.filterSlashCommands
import ai.pebble.android.ui.chat.isSubBotBlocked
import ai.pebble.android.ui.chat.isSubBotRunning
import ai.pebble.android.ui.chat.resolveComposerThinkingLabel
import ai.pebble.android.ui.desktop.formatScreenshotTimestamp
import ai.pebble.android.ui.desktop.summarizeRippleMembers
import ai.pebble.android.ui.settings.formatMinutesSeconds
import ai.pebble.android.ui.theme.BotColors
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.colorFromHex
import ai.pebble.android.ui.theme.contrastText
import ai.pebble.android.ui.theme.mixHex
import ai.pebble.android.ui.theme.normalizeBotHex
import ai.pebble.android.ui.theme.parseRgbPacked
import androidx.compose.ui.graphics.Color
import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.text.SimpleDateFormat
import java.time.Instant
import java.time.ZoneOffset
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt
import kotlin.system.measureNanoTime

class AndroidPerfRound16BenchmarkTest {

    // ---- Legacy baselines for equivalence & before-vs-after benchmarks ----

    private fun legacyParseRgb(hex: String): Triple<Int, Int, Int> {
        var s = hex.trim().removePrefix("#")
        if (s.length == 3) s = "${s[0]}${s[0]}${s[1]}${s[1]}${s[2]}${s[2]}"
        val v = s.toLongOrNull(16) ?: 0L
        return Triple(((v shr 16) and 0xff).toInt(), ((v shr 8) and 0xff).toInt(), (v and 0xff).toInt())
    }

    private fun legacyMixHex(a: String, b: String, wa: Double): String {
        val (r1, g1, b1) = legacyParseRgb(a)
        val (r2, g2, b2) = legacyParseRgb(b)
        val w = wa.coerceIn(0.0, 1.0)
        val r = (r1 * w + r2 * (1 - w)).roundToInt()
        val g = (g1 * w + g2 * (1 - w)).roundToInt()
        val bl = (b1 * w + b2 * (1 - w)).roundToInt()
        return "#%02x%02x%02x".format(r, g, bl)
    }

    private fun legacyContrastText(hex: String): Color {
        val (r, g, b) = legacyParseRgb(hex)
        val lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255.0
        return if (lum > 0.62) colorFromHex("#171717") else colorFromHex("#ffffff")
    }

    private fun legacyNormalizeBotHex(raw: String?): String? {
        val s = raw?.trim()?.lowercase().orEmpty()
        if (s.length != 7 || s[0] != '#') return null
        for (i in 1..6) {
            val c = s[i]
            val ok = (c in '0'..'9') || (c in 'a'..'f')
            if (!ok) return null
        }
        return s
    }

    private fun legacyFilterSlashCommands(
        commands: List<SlashCommandItem>,
        slashQuery: String?,
    ): List<SlashCommandItem> {
        val q = slashQuery?.lowercase() ?: return emptyList()
        if (q.isEmpty()) return commands
        return commands.filter {
            it.name.lowercase().contains(q) || (it.description?.lowercase()?.contains(q) == true)
        }
    }

    private fun legacyResolveThinkingLabel(
        compactThinkingLevel: String?,
        modelOptions: Map<String, String>?,
        translate: (String) -> String,
    ): String? {
        if (compactThinkingLevel != null) return translate("thinkingLevel_$compactThinkingLevel")
        val raw = listOf("effort", "thought_level", "reasoning_effort", "thinking_level", "thinking")
            .firstNotNullOfOrNull { k -> modelOptions?.get(k)?.trim()?.takeIf { it.isNotEmpty() } }
            ?: return null
        val low = raw.lowercase()
        val known = setOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
        return if (low in known) translate("thinkingLevel_$low") else raw
    }

    private fun legacyIsReviewerRole(role: String?): Boolean =
        role?.trim()?.lowercase() in setOf("reviewer", "verifier")

    private fun legacySummarizeRippleMembers(members: List<BotTask>): IntArray {
        val workers = members.filterNot { legacyIsReviewerRole(it.role) }
        val reviews = members.filter { legacyIsReviewerRole(it.role) }
        val completedWorkers = workers.count { it.status == "completed" }
        val runningReviews = reviews.count { isSubBotRunning(it.status) }
        val blockedMembers = members.filter { isSubBotBlocked(it.status) }
        val landableMembers = members.filter {
            it.isolation == "worktree" &&
                !it.worktreePath.isNullOrBlank() &&
                (it.status == "completed" || it.status == "waiting" || it.status == "paused_quota")
        }
        val runningAny = members.count { isSubBotRunning(it.status) }
        return intArrayOf(
            workers.size,
            reviews.size,
            blockedMembers.size,
            landableMembers.size,
            completedWorkers,
            runningReviews,
            runningAny,
        )
    }

    private fun legacyBytesToHex(bytes: ByteArray): String =
        bytes.joinToString("") { "%02x".format(it) }

    private fun legacyFormatMinSec(totalSeconds: Int): String {
        val mins = totalSeconds / 60
        val secs = totalSeconds % 60
        return "%d:%02d".format(mins, secs)
    }

    private fun reportBench(name: String, iterations: Int, beforeNs: Long, afterNs: Long) {
        val beforeMs = beforeNs / 1_000_000.0
        val afterMs = afterNs / 1_000_000.0
        val speedup = if (afterNs > 0L) beforeNs.toDouble() / afterNs.toDouble() else 0.0
        println(
            String.format(
                Locale.US,
                "ROUND16_BENCH | %-34s | iters=%-7d | before=%8.3f ms | after=%8.3f ms | speedup=%6.2fx",
                name,
                iterations,
                beforeMs,
                afterMs,
                speedup,
            ),
        )
    }

    // ---- 1. Theme Palette & Color Math ----

    @Test
    fun themeColorMathAndPaletteCache_equivalenceAndBenchmark() {
        val testHexes = listOf(
            "#d9774b", "#e0a23a", "#7fa14a", "#7aaa98", "#5b8bb5", "#9a7bc0", "#c4605e",
            "#141416", "#171717", "#ffffff", "#000000", "#abc", "  #AbCdEf  ", "invalid", "",
        )
        val darkContrast = colorFromHex("#171717")
        val lightContrast = colorFromHex("#ffffff")
        for (hex in testHexes) {
            val (r, g, b) = legacyParseRgb(hex)
            val packed = parseRgbPacked(hex)
            assertEquals("parseRgbPacked mismatch for '$hex'", (r shl 16) or (g shl 8) or b, packed)
            assertEquals("normalizeBotHex mismatch for '$hex'", legacyNormalizeBotHex(hex), normalizeBotHex(hex))
            val ct = contrastText(hex)
            assertTrue("contrastText should return dark or light ink for '$hex'", ct == darkContrast || ct == lightContrast)
            for (w in listOf(0.0, 0.14, 0.22, 0.5, 0.85, 1.0)) {
                assertEquals("mixHex mismatch for '$hex' w=$w", legacyMixHex(hex, "#141416", w), mixHex(hex, "#141416", w))
            }
        }
        assertEquals(darkContrast, contrastText("#ffffff"))
        assertEquals(lightContrast, contrastText("#000000"))
        assertEquals(lightContrast, contrastText("#141416"))

        // Singleton palette caching
        assertSame(PebblePalette.of(true), PebblePalette.of(true))
        assertSame(PebblePalette.of(false), PebblePalette.of(false))

        // Cached BotAccent identity + OKLCH invariants for default & custom hexes
        val darkPal = PebblePalette.of(true)
        val lightPal = PebblePalette.of(false)
        for (idx in BotColors.indices) {
            val a1 = darkPal.bot("bot-$idx", idx, null)
            val a2 = darkPal.bot("bot-$idx", idx, null)
            assertSame("Default dark BotAccent should be cached singleton", a1, a2)
            assertEquals(a1.bubbleBg, a1.accent)
            assertEquals(lightContrast, a1.onAccent)
            assertEquals(lightContrast, a1.bubbleText)

            val l1 = lightPal.bot("bot-$idx", idx, null)
            val l2 = lightPal.bot("bot-$idx", idx, null)
            assertSame("Default light BotAccent should be cached singleton", l1, l2)
            assertEquals(l1.bubbleBg, l1.soft)
            assertEquals(darkContrast, l1.bubbleText)
        }
        val custom1 = darkPal.bot("bot-custom", 0, "#4F86F7")
        val custom2 = darkPal.bot("bot-custom", 0, " #4f86f7 ")
        assertSame("Custom BotAccent should hit cache", custom1, custom2)

        val iters = 30_000
        var sinkLegacy = 0
        var sinkFast = 0

        // Warmup
        repeat(2_000) { i ->
            val h = BotColors[i % BotColors.size]
            sinkLegacy += legacyMixHex(h, "#141416", 0.22).length
            sinkFast += mixHex(h, "#141416", 0.22).length
        }

        val beforeMixNs = measureNanoTime {
            repeat(iters) { i ->
                val h = BotColors[i % BotColors.size]
                sinkLegacy += legacyMixHex(h, "#141416", 0.22).length
                sinkLegacy += legacyContrastText(h).hashCode()
            }
        }
        val afterMixNs = measureNanoTime {
            repeat(iters) { i ->
                val h = BotColors[i % BotColors.size]
                sinkFast += mixHex(h, "#141416", 0.22).length
                sinkFast += contrastText(h).hashCode()
            }
        }
        assertTrue(sinkLegacy != 0 && sinkFast != 0)
        reportBench("Theme mixHex+contrastText", iters, beforeMixNs, afterMixNs)

        val botIters = 50_000
        var bLegacy = 0
        var bFast = 0
        val beforeBotNs = measureNanoTime {
            repeat(botIters) { i ->
                val h = BotColors[i % BotColors.size]
                val s1 = legacyMixHex(h, "#141416", 0.22)
                val s2 = legacyMixHex(h, "#141416", 0.50)
                val s3 = legacyMixHex(h, "#ffffff", 0.65)
                val s4 = legacyMixHex(h, "#171717", 0.22)
                bLegacy += colorFromHex(s1).hashCode() + colorFromHex(s2).hashCode() +
                    colorFromHex(s3).hashCode() + colorFromHex(s4).hashCode() + legacyContrastText(h).hashCode()
            }
        }
        val afterBotNs = measureNanoTime {
            repeat(botIters) { i ->
                val acc = darkPal.bot("bot-$i", i % BotColors.size, null)
                bFast += acc.soft.hashCode() + acc.onAccent.hashCode()
            }
        }
        assertTrue(bLegacy != 0 && bFast != 0)
        reportBench("PebblePalette.bot() lookup", botIters, beforeBotNs, afterBotNs)
    }

    // ---- 2. Slash Command Filter & Composer Thinking Label ----

    @Test
    fun slashCommandFilterAndThinkingLabel_equivalenceAndBenchmark() {
        val commands = List(60) { i ->
            SlashCommandItem(
                name = listOf("status", "compact", "context", "clear", "review", "swarm", "memory", "models", "help", "cost")[i % 10] + "_$i",
                description = "Execute workflow action number $i for Pebble workspace assistant",
                source = if (i % 3 == 0) "hub" else "skill",
            )
        }
        val queries = listOf(null, "", "sta", "WORKFLOW", "comp", "xyz_none", "pebble", "MEM")
        for (q in queries) {
            assertEquals("filterSlashCommands mismatch for '$q'", legacyFilterSlashCommands(commands, q), filterSlashCommands(commands, q))
        }

        val optionsList = listOf(
            null,
            emptyMap(),
            mapOf("effort" to "HIGH"),
            mapOf("reasoning_effort" to "medium"),
            mapOf("thinking" to "custom_budget_4k"),
        )
        val translate: (String) -> String = { key -> "tr:$key" }
        for (opt in optionsList) {
            assertEquals(
                legacyResolveThinkingLabel(null, opt, translate),
                resolveComposerThinkingLabel(null, opt, translate),
            )
            assertEquals(
                legacyResolveThinkingLabel("low", opt, translate),
                resolveComposerThinkingLabel("low", opt, translate),
            )
        }

        val iters = 20_000
        var cLegacy = 0
        var cFast = 0
        repeat(1_000) { i ->
            cLegacy += legacyFilterSlashCommands(commands, queries[i % queries.size]).size
            cFast += filterSlashCommands(commands, queries[i % queries.size]).size
        }
        val beforeSlashNs = measureNanoTime {
            repeat(iters) { i ->
                cLegacy += legacyFilterSlashCommands(commands, queries[i % queries.size]).size
            }
        }
        val afterSlashNs = measureNanoTime {
            repeat(iters) { i ->
                cFast += filterSlashCommands(commands, queries[i % queries.size]).size
            }
        }
        assertEquals(cLegacy, cFast)
        reportBench("ChatScreen filterSlashCommands", iters, beforeSlashNs, afterSlashNs)

        val thinkIters = 100_000
        var tLegacy = 0
        var tFast = 0
        val beforeThinkNs = measureNanoTime {
            repeat(thinkIters) { i ->
                tLegacy += legacyResolveThinkingLabel(null, optionsList[i % optionsList.size], translate)?.length ?: 0
            }
        }
        val afterThinkNs = measureNanoTime {
            repeat(thinkIters) { i ->
                tFast += resolveComposerThinkingLabel(null, optionsList[i % optionsList.size], translate)?.length ?: 0
            }
        }
        assertEquals(tLegacy, tFast)
        reportBench("ChatComposer thinkingLabel", thinkIters, beforeThinkNs, afterThinkNs)
    }

    // ---- 3. StageRippleView Single-Pass Member Aggregation ----

    @Test
    fun stageRippleSummarizeMembers_equivalenceAndBenchmark() {
        val statuses = listOf("running", "completed", "waiting", "blocked", "paused_quota", "failed", "pending")
        val roles = listOf("worker", "Reviewer", "  verifier  ", "specialist", null, "reviewer")
        val members = List(40) { i ->
            BotTask(
                id = "task-$i",
                botId = "bot-1",
                kind = "agent",
                status = statuses[i % statuses.size],
                role = roles[i % roles.size],
                isolation = if (i % 2 == 0) "worktree" else "shared",
                worktreePath = if (i % 2 == 0) "/tmp/wt-$i" else null,
            )
        }

        val expected = legacySummarizeRippleMembers(members)
        val actual = summarizeRippleMembers(members)
        assertEquals(expected[0], actual.workers.size)
        assertEquals(expected[1], actual.reviews.size)
        assertEquals(expected[2], actual.blockedMembers.size)
        assertEquals(expected[3], actual.landableMembers.size)
        assertEquals(expected[4], actual.completedWorkersCount)
        assertEquals(expected[5], actual.runningReviewsCount)
        assertEquals(expected[6], actual.runningAnyCount)

        // Empty list fast path
        val empty = summarizeRippleMembers(emptyList())
        assertEquals(0, empty.workers.size)
        assertEquals(0, empty.runningAnyCount)

        val iters = 30_000
        var sLegacy = 0
        var sFast = 0
        repeat(2_000) {
            sLegacy += legacySummarizeRippleMembers(members)[0]
            sFast += summarizeRippleMembers(members).workers.size
        }
        val beforeNs = measureNanoTime {
            repeat(iters) {
                val r = legacySummarizeRippleMembers(members)
                sLegacy += r[0] + r[1] + r[2] + r[3] + r[4] + r[5] + r[6]
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                val r = summarizeRippleMembers(members)
                sFast += r.workers.size + r.reviews.size + r.blockedMembers.size +
                    r.landableMembers.size + r.completedWorkersCount + r.runningReviewsCount + r.runningAnyCount
            }
        }
        assertEquals(sLegacy, sFast)
        reportBench("StageRipple summarizeMembers", iters, beforeNs, afterNs)
    }

    // ---- 4. Mesh Hints Write-Through Cache & Scheme Check ----

    @Test
    fun meshHintsCacheAndSchemeCheck_equivalenceAndBenchmark() {
        assertTrue(startsWithMeshScheme("mesh://peer1@10.0.0.1:3789"))
        assertTrue(startsWithMeshScheme("MESH://peer1"))
        assertFalse(startsWithMeshScheme("https://example.com"))
        assertFalse(startsWithMeshScheme("mesh:/"))
        assertFalse(startsWithMeshScheme(""))

        val sampleDirect = mapOf(
            "mesh://peer1" to "mesh://peer1@192.168.1.10:3789",
            "profile:srv-1|mesh://peer1" to "mesh://peer1@192.168.1.10:3789",
            "mesh://peer2" to "mesh://peer2@10.0.0.22:3789",
        )
        val rawDirectJson = HubJson.encodeToString(sampleDirect)
        val cache = MeshHintsMemoryCache()
        var decodeCalls = 0
        repeat(10) {
            val map = cache.getDirectHints {
                decodeCalls++
                decodeTimedDirectMeshHintsMap(rawDirectJson)
            }
            assertEquals("mesh://peer1@192.168.1.10:3789", map["mesh://peer1"]?.link)
        }
        assertEquals("MeshHintsMemoryCache should decode JSON only once", 1, decodeCalls)

        val iters = 10_000
        var hLegacy = 0
        var hFast = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                val m = HubJson.decodeFromString<Map<String, String>>(rawDirectJson)
                val v = m["mesh://peer1"]
                if (v != null && v.lowercase().startsWith("mesh://")) hLegacy += v.length
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                val m = cache.getDirectHints { decodeTimedDirectMeshHintsMap(rawDirectJson) }
                val v = m["mesh://peer1"]?.link
                if (v != null && startsWithMeshScheme(v)) hFast += v.length
            }
        }
        assertEquals(hLegacy, hFast)
        reportBench("MeshHints cache vs JSON decode", iters, beforeNs, afterNs)
    }

    // ---- 5. Zero-Formatter Helpers (Screenshot TS, Hex Nonce, Countdown) ----

    @Test
    fun zeroFormatterHelpers_equivalenceAndBenchmark() {
        // Screenshot timestamp
        val fixedInstant = Instant.parse("2026-04-12T08:05:09Z")
        val legacyFmt = SimpleDateFormat("yyyyMMdd_HHmmss", Locale.US).apply {
            timeZone = java.util.TimeZone.getTimeZone("UTC")
        }
        assertEquals(
            legacyFmt.format(Date.from(fixedInstant)),
            formatScreenshotTimestamp(fixedInstant, ZoneOffset.UTC),
        )

        // Hex nonce encoding
        val sampleBytes = ByteArray(16) { i -> ((i * 37) and 0xFF).toByte() }
        assertEquals(legacyBytesToHex(sampleBytes), bytesToLowerHexFast(sampleBytes))

        // Countdown mm:ss
        for (sec in listOf(0, 5, 9, 10, 59, 60, 65, 119, 120, 3661)) {
            assertEquals(legacyFormatMinSec(sec), formatMinutesSeconds(sec))
        }

        // Benchmark: bytesToLowerHexFast vs legacy joinToString("%02x".format)
        val hexIters = 20_000
        var hexLegacy = 0
        var hexFast = 0
        repeat(1_000) {
            hexLegacy += legacyBytesToHex(sampleBytes).length
            hexFast += bytesToLowerHexFast(sampleBytes).length
        }
        val beforeHexNs = measureNanoTime {
            repeat(hexIters) { hexLegacy += legacyBytesToHex(sampleBytes).length }
        }
        val afterHexNs = measureNanoTime {
            repeat(hexIters) { hexFast += bytesToLowerHexFast(sampleBytes).length }
        }
        assertEquals(hexLegacy, hexFast)
        reportBench("Mesh bytesToLowerHexFast", hexIters, beforeHexNs, afterHexNs)

        // Benchmark: formatMinutesSeconds vs "%d:%02d".format
        val cdIters = 50_000
        var cdLegacy = 0
        var cdFast = 0
        val beforeCdNs = measureNanoTime {
            repeat(cdIters) { i -> cdLegacy += legacyFormatMinSec(i % 600).length }
        }
        val afterCdNs = measureNanoTime {
            repeat(cdIters) { i -> cdFast += formatMinutesSeconds(i % 600).length }
        }
        assertEquals(cdLegacy, cdFast)
        reportBench("Network formatMinutesSeconds", cdIters, beforeCdNs, afterCdNs)

        // Benchmark: formatScreenshotTimestamp vs SimpleDateFormat allocation
        val tsIters = 10_000
        var tsLegacy = 0
        var tsFast = 0
        val beforeTsNs = measureNanoTime {
            repeat(tsIters) {
                tsLegacy += SimpleDateFormat("yyyyMMdd_HHmmss", Locale.US).format(Date.from(fixedInstant)).length
            }
        }
        val afterTsNs = measureNanoTime {
            repeat(tsIters) {
                tsFast += formatScreenshotTimestamp(fixedInstant, ZoneOffset.UTC).length
            }
        }
        assertEquals(tsLegacy, tsFast)
        assertNotNull(formatScreenshotTimestamp())
        assertNull(normalizeBotHex("#zzzzzz"))
        reportBench("Desktop formatScreenshotTs", tsIters, beforeTsNs, afterTsNs)
    }
}
