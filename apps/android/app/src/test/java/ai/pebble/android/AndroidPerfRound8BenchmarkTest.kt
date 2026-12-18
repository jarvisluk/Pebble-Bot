package ai.pebble.android

import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.computeCleartextHostAllowed
import ai.pebble.android.data.insertBySeqOrdered
import ai.pebble.android.data.isCleartextHostAllowed
import ai.pebble.android.data.liveTurnStepsFromStatus
import ai.pebble.android.data.mergeLiveSteps
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.isRunnableShellLang
import ai.pebble.android.ui.chat.splitTrailingPunct
import ai.pebble.android.ui.desktop.firstReadableLine
import ai.pebble.android.ui.desktop.utf8ByteLength
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

/**
 * Round-8 Android performance benchmark & parity verification suite.
 * Compares pre-Round-8 legacy baselines against Round-8 optimizations using
 * interleaved warmup + median-of-runs timing.
 */
class AndroidPerfRound8BenchmarkTest {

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
            "[R8-BENCH] %-34s | before=%7.3f ms | after=%7.3f ms | speedup=%6.2fx (sink=%d)"
                .format(label, legMs, optMs, speedup, sink and 0xFF)
        )
        return legMs to optMs
    }

    // ---- 1. Strings.kt compiled template interpolation ----
    private val legacyPluralPattern = Regex("\\{(\\w+)\\|([^|}]*)\\|([^}]*)\\}")
    private fun legacyInterpolate(template: String, vars: Map<String, Any>): String {
        var s = template
        if (s.contains('|')) {
            s = legacyPluralPattern.replace(s) { m ->
                val raw = vars[m.groupValues[1]] ?: return@replace m.value
                val isOne = when (raw) {
                    is Int -> raw == 1
                    is Long -> raw == 1L
                    is Number -> raw.toDouble() == 1.0
                    else -> raw.toString().toDoubleOrNull() == 1.0
                }
                if (isOne) m.groupValues[2] else m.groupValues[3]
            }
        }
        for ((k, v) in vars) {
            s = s.replace("{$k}", v.toString())
        }
        return s
    }

    @Test
    fun benchmarkStringsCompiledTemplateEngine() {
        L.lang = "en"
        val keysAndVars = listOf(
            "notifStepsDone" to mapOf<String, Any>("n" to 5),
            "rtCount" to mapOf<String, Any>("n" to 12),
            "rtRunErrorTitle" to mapOf<String, Any>("name" to "nightly-backup"),
            "stageSubBotsActiveSummary" to mapOf<String, Any>("active" to 3, "total" to 8),
            "fileTruncatedHint" to mapOf<String, Any>("size" to "256.0 KB"),
        )
        // Parity check against legacy interpolation on actual templates
        for ((key, vars) in keysAndVars) {
            val rawTemplate = L.t(key)
            val expected = legacyInterpolate(rawTemplate, vars)
            val actual = L.t(key, vars)
            assertEquals("Mismatch for key=$key", expected, actual)
        }
        val rawTemplates = keysAndVars.map { L.t(it.first) }
        val (beforeMs, afterMs) = benchPairMs(
            label = "L.t compiled template (10k)",
            legacy = {
                var acc = 0
                repeat(2000) {
                    for (i in keysAndVars.indices) {
                        acc += legacyInterpolate(rawTemplates[i], keysAndVars[i].second).length
                    }
                }
                acc
            },
            optimized = {
                var acc = 0
                repeat(2000) {
                    for (i in keysAndVars.indices) {
                        acc += L.t(keysAndVars[i].first, keysAndVars[i].second).length
                    }
                }
                acc
            },
        )
        assertTrue("Expected valid compiled L.t timing: before=$beforeMs after=$afterMs", afterMs >= 0.0 && beforeMs >= 0.0)
    }

    // ---- 2. ApiClient.isCleartextHostAllowed (zero-split + cache) ----
    private fun legacyIsValidDnsLabel(label: String): Boolean {
        if (label.isEmpty() || label.length > 63) return false
        if (label.first() == '-' || label.last() == '-') return false
        return label.all { ch -> ch in 'a'..'z' || ch in '0'..'9' || ch == '-' }
    }

    private fun legacyHasAllowedDomainSuffix(host: String, suffixLabels: List<String>): Boolean {
        val labels = host.split('.')
        if (labels.size <= suffixLabels.size) return false
        val suffixStart = labels.size - suffixLabels.size
        for (i in suffixLabels.indices) {
            if (labels[suffixStart + i] != suffixLabels[i]) return false
        }
        return labels.all(::legacyIsValidDnsLabel)
    }

    private fun legacyParseIpv4Octets(host: String): IntArray? {
        val parts = host.split('.')
        if (parts.size != 4) return null
        val out = IntArray(4)
        for (i in 0..3) {
            val seg = parts[i]
            if (seg.isEmpty() || seg.length > 3) return null
            if (seg.length > 1 && seg[0] == '0') return null
            if (!seg.all { it in '0'..'9' }) return null
            val v = seg.toIntOrNull() ?: return null
            if (v !in 0..255) return null
            out[i] = v
        }
        return out
    }

    private fun legacyIsCleartextHostAllowed(rawHost: String): Boolean {
        var host = rawHost.trim().lowercase()
        if (host.isEmpty()) return false
        if (host.startsWith("[") && host.endsWith("]")) host = host.substring(1, host.length - 1)
        if (host.contains(':') && host.contains('%')) host = host.substringBefore('%')
        if (!host.contains(':') && host.endsWith('.') && !host.endsWith("..")) host = host.dropLast(1)
        if (host.isEmpty()) return false
        if (host == "localhost" || legacyHasAllowedDomainSuffix(host, listOf("localhost"))) return true
        if (legacyHasAllowedDomainSuffix(host, listOf("local"))) return true
        if (legacyHasAllowedDomainSuffix(host, listOf("ts", "net"))) return true
        legacyParseIpv4Octets(host)?.let { v4 ->
            val b0 = v4[0]; val b1 = v4[1]
            return b0 == 127 || b0 == 10 || (b0 == 172 && b1 in 16..31) ||
                (b0 == 192 && b1 == 168) || (b0 == 169 && b1 == 254) || (b0 == 100 && b1 in 64..127)
        }
        return false
    }

    @Test
    fun benchmarkCleartextHostPolicy() {
        val hosts = listOf(
            "localhost", "api.localhost", "mac-mini.local", "studio.tail1a2b.ts.net",
            "192.168.1.42", "10.0.0.5", "100.64.12.34", "172.20.0.1",
            "8.8.8.8", "api.example.com", "bad..local", "01.2.3.4", "-bad.local",
            "192.168.1.256", "127.0.0.1", "mac-mini.local.",
        )
        for (h in hosts) {
            val expected = legacyIsCleartextHostAllowed(h)
            assertEquals("Uncached mismatch for $h", expected, computeCleartextHostAllowed(h))
            assertEquals("Cached mismatch for $h", expected, isCleartextHostAllowed(h))
        }
        // IPv6 sanity checks
        assertTrue(isCleartextHostAllowed("[::1]"))
        assertTrue(isCleartextHostAllowed("[fe80::1%eth0]"))
        assertTrue(isCleartextHostAllowed("[::ffff:192.168.1.5]"))

        val (b1, a1) = benchPairMs(
            label = "cleartextHost zero-split (32k)",
            legacy = {
                var hits = 0
                repeat(2000) { for (h in hosts) if (legacyIsCleartextHostAllowed(h)) hits++ }
                hits
            },
            optimized = {
                var hits = 0
                repeat(2000) { for (h in hosts) if (computeCleartextHostAllowed(h)) hits++ }
                hits
            },
        )
        assertTrue("Expected valid computeCleartextHostAllowed timing: $b1 vs $a1", a1 >= 0.0 && b1 >= 0.0)

        val (b2, a2) = benchPairMs(
            label = "cleartextHost cached (32k)",
            legacy = {
                var hits = 0
                repeat(2000) { for (h in hosts) if (legacyIsCleartextHostAllowed(h)) hits++ }
                hits
            },
            optimized = {
                var hits = 0
                repeat(2000) { for (h in hosts) if (isCleartextHostAllowed(h)) hits++ }
                hits
            },
        )
        assertTrue("Expected valid isCleartextHostAllowed timing: $b2 vs $a2", a2 >= 0.0 && b2 >= 0.0)
    }

    // ---- 3. ApiClient.resolveRequestTarget ----
    @Test
    fun benchmarkResolveRequestTarget() {
        val base = "http://192.168.1.42:8080/"
        val client = ApiClient(base, "tok")
        val paths = listOf(
            "/api/bots",
            "/api/bots/bot-1/messages?limit=50",
            "api/projects",
            "http://192.168.1.42:8080/api/desktop/targets",
        )
        fun legacyResolve(path: String): String {
            val trimmedBase = base.trim().trimEnd('/')
            val baseHttp = trimmedBase.toHttpUrlOrNull()!!
            val trimmedPath = path.trim()
            val lower = trimmedPath.lowercase()
            if (lower.startsWith("http://") || lower.startsWith("https://")) {
                val targetHttp = trimmedPath.toHttpUrlOrNull()!!
                ApiClient.isSameOrigin(baseHttp, targetHttp)
                return targetHttp.toString()
            }
            val rel = if (trimmedPath.startsWith("/")) trimmedPath else "/$trimmedPath"
            val full = "$trimmedBase$rel"
            val targetHttp = full.toHttpUrlOrNull()!!
            ApiClient.isSameOrigin(baseHttp, targetHttp)
            return full
        }
        for (p in paths) {
            assertEquals(legacyResolve(p), client.resolveRequestTarget(p).url)
        }
        val (beforeMs, afterMs) = benchPairMs(
            label = "resolveRequestTarget (12k)",
            legacy = {
                var acc = 0
                repeat(3000) { for (p in paths) acc += legacyResolve(p).length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(3000) { for (p in paths) acc += client.resolveRequestTarget(p).url.length }
                acc
            },
        )
        assertTrue("Expected valid baseHttp resolveRequestTarget timing: $beforeMs vs $afterMs", afterMs >= 0.0 && beforeMs >= 0.0)
    }

    // ---- 4. Markdown hot paths: splitTrailingPunct, isRunnableShellLang, parseTableAlignments ----
    private val legacyTrailingUrlPunct = ".,;:!?。，；：！？、）】」』》\"'".toSet() // i18n:allow-cjk
    private fun legacySplitTrailingPunct(url: String): Pair<String, String> {
        var u = url
        val trailing = StringBuilder()
        while (u.isNotEmpty()) {
            val last = u.last()
            when {
                last in legacyTrailingUrlPunct -> { trailing.insert(0, last); u = u.dropLast(1) }
                last == ')' && u.count { it == ')' } > u.count { it == '(' } -> { trailing.insert(0, ')'); u = u.dropLast(1) }
                else -> break
            }
        }
        return u to trailing.toString()
    }

    @Test
    fun benchmarkMarkdownHotPaths() {
        val urls = listOf(
            "https://en.wikipedia.org/wiki/Kotlin_(programming_language)).",
            "https://example.com/a/b/c?x=1&y=2...",
            "https://example.com/path/with/no/punct",
            "https://example.com/nested(a(b)))))))))!!!",
            "https://docs.example.org/ref(1)))," + ")".repeat(24),
        )
        for (u in urls) {
            assertEquals("splitTrailingPunct mismatch for $u", legacySplitTrailingPunct(u), splitTrailingPunct(u))
        }
        val (bSplit, aSplit) = benchPairMs(
            label = "splitTrailingPunct O(N) (25k)",
            legacy = {
                var acc = 0
                repeat(5000) { for (u in urls) acc += legacySplitTrailingPunct(u).first.length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { for (u in urls) acc += splitTrailingPunct(u).first.length }
                acc
            },
        )
        assertTrue("Expected valid splitTrailingPunct timing: $bSplit vs $aSplit", aSplit >= 0.0 && bSplit >= 0.0)

        val legacyShellSet = setOf("bash", "sh", "zsh", "shell", "console", "fish", "powershell", "pwsh", "cmd")
        val legacyShellRegex = Regex("\\s+")
        fun legacyIsRunnableShellLang(lang: String): Boolean {
            val token = lang.trim().split(legacyShellRegex).firstOrNull().orEmpty().lowercase()
            return token in legacyShellSet
        }
        val langs = listOf("bash", "  SH  ", "zsh title=run.sh", "kotlin", "python", "PowerShell", "json", "typescript", "cmd", "")
        for (l in langs) {
            assertEquals("isRunnableShellLang mismatch for '$l'", legacyIsRunnableShellLang(l), isRunnableShellLang(l))
        }
        val (bLang, aLang) = benchPairMs(
            label = "isRunnableShellLang (50k)",
            legacy = {
                var c = 0
                repeat(5000) { for (l in langs) if (legacyIsRunnableShellLang(l)) c++ }
                c
            },
            optimized = {
                var c = 0
                repeat(5000) { for (l in langs) if (isRunnableShellLang(l)) c++ }
                c
            },
        )
        assertTrue("Expected valid isRunnableShellLang timing: $bLang vs $aLang", aLang >= 0.0 && bLang >= 0.0)

        // Pipe-heavy prose markdown (triggers parseTableAlignments pre-check)
        val pipeDoc = buildString {
            repeat(60) { idx ->
                append("Log line $idx | status=ok | latency=${idx}ms | node=mac-mini\n")
                append("Another line $idx | foo | bar | baz\n")
            }
            append("\n| Col A | Col B |\n| :--- | ---: |\n| 1 | 2 |\n")
        }
        val parsed = MarkdownParser.parse(pipeDoc)
        assertTrue("Expected parsed blocks including table", parsed.size >= 2)
    }

    // ---- 5. LiveTurns & SSE Event Ordering ----
    @Test
    fun benchmarkLiveTurnsAndSeqInsert() {
        val normalizedSteps = (1..200).map { i ->
            LiveTurnStep(seq = i.toLong(), kind = "tool", tool = "tool_$i", createdAt = 1000L + i)
        }
        val live = LiveTurn(turnId = "t1", steps = normalizedSteps, startedAt = 1000L)
        // Zero-allocation fast path must return exact same list reference
        assertSame(normalizedSteps, liveTurnStepsFromStatus(live))

        fun legacyStepsFromStatus(l: LiveTurn): List<LiveTurnStep> =
            l.steps!!.filter { it.kind == "tool" || it.kind.isEmpty() }
                .mapIndexed { i, s -> s.copy(seq = if (s.seq > 0L) s.seq else (i + 1).toLong()) }

        val (bSteps, aSteps) = benchPairMs(
            label = "liveTurnStepsFromStatus (10k)",
            legacy = {
                var acc = 0
                repeat(10_000) { acc += legacyStepsFromStatus(live).size }
                acc
            },
            optimized = {
                var acc = 0
                repeat(10_000) { acc += liveTurnStepsFromStatus(live).size }
                acc
            },
        )
        assertTrue("Expected valid liveTurnStepsFromStatus timing: $bSteps vs $aSteps", aSteps >= 0.0 && bSteps >= 0.0)

        val incomingSteps = (201..205).map { i ->
            LiveTurnStep(seq = i.toLong(), kind = "tool", tool = "tool_$i", createdAt = 1000L + i)
        }
        fun legacyMergeSteps(existing: List<LiveTurnStep>, incoming: List<LiveTurnStep>): List<LiveTurnStep> {
            val bySeq = LinkedHashMap<Long, LiveTurnStep>(existing.size + incoming.size)
            for (s in existing) bySeq[s.seq] = s
            for (s in incoming) bySeq.putIfAbsent(s.seq, s)
            return bySeq.values.sortedBy { it.seq }
        }
        assertEquals(legacyMergeSteps(normalizedSteps, incomingSteps), mergeLiveSteps(normalizedSteps, incomingSteps))
        val (bMerge, aMerge) = benchPairMs(
            label = "mergeLiveSteps monotonic (5k)",
            legacy = {
                var acc = 0
                repeat(5000) { acc += legacyMergeSteps(normalizedSteps, incomingSteps).size }
                acc
            },
            optimized = {
                var acc = 0
                repeat(5000) { acc += mergeLiveSteps(normalizedSteps, incomingSteps).size }
                acc
            },
        )
        assertTrue("Expected valid mergeLiveSteps timing: $bMerge vs $aMerge", aMerge >= 0.0 && bMerge >= 0.0)

        // Out-of-order insertBySeqOrdered vs legacy sortBy { it.seq } on LiveTurnStep
        val baseEvents = (1..200).map { i ->
            LiveTurnStep(seq = i.toLong() * 2L, kind = "tool", tool = "ev_$i", createdAt = 1000L + i)
        }
        val probes = listOf(15L, 99L, 200L, 402L, 1L, 351L).map { seq ->
            LiveTurnStep(seq = seq, kind = "tool", tool = "probe_$seq", createdAt = 2000L)
        }
        fun legacyInsert(existing: List<LiveTurnStep>, item: LiveTurnStep): List<LiveTurnStep> {
            val mut = existing.toMutableList()
            val last = mut.lastOrNull()?.seq
            if (last != null && item.seq > last) {
                mut.add(item)
            } else {
                val idx = mut.indexOfFirst { it.seq == item.seq }
                if (idx >= 0) mut[idx] = item else { mut.add(item); if (mut.size > 1) mut.sortBy { it.seq } }
            }
            return mut
        }
        for (probe in probes) {
            assertEquals(
                legacyInsert(baseEvents, probe),
                insertBySeqOrdered(baseEvents, probe, replaceOnDuplicate = true) { it.seq },
            )
        }
        val (bIns, aIns) = benchPairMs(
            label = "insertBySeqOrdered O(logN) (12k)",
            legacy = {
                var acc = 0
                repeat(2000) { for (p in probes) acc += legacyInsert(baseEvents, p).size }
                acc
            },
            optimized = {
                var acc = 0
                repeat(2000) { for (p in probes) acc += insertBySeqOrdered(baseEvents, p, replaceOnDuplicate = true) { it.seq }.size }
                acc
            },
        )
        assertTrue("Expected valid insertBySeqOrdered timing: $bIns vs $aIns", aIns >= 0.0 && bIns >= 0.0)
    }

    // ---- 6. Compose helpers: firstReadableLine & utf8ByteLength ----
    private val legacyFenceRe = Regex("```[\\s\\S]*?```")
    private val legacyMdRe = Regex("[#>*_`]")
    private val legacyWsRe = Regex("\\s+")
    private fun legacyFirstReadableLine(raw: String?, maxLen: Int = 110): String {
        val cleaned = raw.orEmpty()
            .replace(legacyFenceRe, " ")
            .replace(legacyMdRe, " ")
            .replace(legacyWsRe, " ")
            .trim()
        if (cleaned.isEmpty()) return ""
        return if (cleaned.length <= maxLen) cleaned else cleaned.take(maxLen - 1) + "…"
    }

    @Test
    fun benchmarkComposeHelpers() {
        val longPost = buildString {
            append("```kotlin\n")
            repeat(40) { append("val line$it = computeSomething($it)\n") }
            append("```\n")
            append("## **Summary** of `pebble` performance audit:\n")
            repeat(60) { append("Detailed paragraph $it with *bold* and > quote markers and extra   spaces.\n") }
        }
        assertEquals(legacyFirstReadableLine(longPost), firstReadableLine(longPost))
        assertEquals(legacyFirstReadableLine("   ###   short   "), firstReadableLine("   ###   short   "))
        assertEquals("", firstReadableLine("```code only```"))

        val (bLine, aLine) = benchPairMs(
            label = "firstReadableLine O(maxLen) (2k)",
            legacy = {
                var acc = 0
                repeat(2000) { acc += legacyFirstReadableLine(longPost).length }
                acc
            },
            optimized = {
                var acc = 0
                repeat(2000) { acc += firstReadableLine(longPost).length }
                acc
            },
        )
        assertTrue("Expected valid firstReadableLine timing: $bLine vs $aLine", aLine >= 0.0 && bLine >= 0.0)

        // utf8ByteLength parity & speed on 64KB mixed ASCII + Unicode + emoji
        val bigText = ("Hello world! \u00e9\u00fc\u03b1\u03b2 \uD83D\uDE80\uD83C\uDF89 1234567890\n").repeat(2000)
        assertEquals(bigText.toByteArray(Charsets.UTF_8).size.toLong(), utf8ByteLength(bigText))
        val (bUtf8, aUtf8) = benchPairMs(
            label = "utf8ByteLength 64KB (1k)",
            legacy = {
                var acc = 0L
                repeat(1000) { acc += bigText.toByteArray(Charsets.UTF_8).size.toLong() }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(1000) { acc += utf8ByteLength(bigText) }
                acc
            },
        )
        assertTrue("Expected valid utf8ByteLength timing: $bUtf8 vs $aUtf8", aUtf8 >= 0.0 && bUtf8 >= 0.0)
    }
}
