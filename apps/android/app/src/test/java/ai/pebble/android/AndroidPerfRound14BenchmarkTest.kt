package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.DiagLogEntry
import ai.pebble.android.data.LocalEmbedModelInfo
import ai.pebble.android.data.ToolSummaryCategory
import ai.pebble.android.data.classifyToolNameUncached
import ai.pebble.android.data.formatFixed2
import ai.pebble.android.data.insertMessageOrdered
import ai.pebble.android.data.isSemVerNewerImpl
import ai.pebble.android.data.isSyntheticLocalMessage
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.data.prepareMessagesForCache
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.TableAlign
import ai.pebble.android.ui.chat.findInlineHttpCodeFast
import ai.pebble.android.ui.chat.findPhraseHttpCodeFast
import ai.pebble.android.ui.chat.parseChatErrorUncached
import ai.pebble.android.ui.chat.splitMathDisplayLines
import ai.pebble.android.ui.desktop.DesktopTelemetryFormat
import ai.pebble.android.ui.settings.filterLocalDiagEntries
import ai.pebble.android.ui.settings.formatDiagTime
import ai.pebble.android.ui.settings.formatLocalEmbedModelSpecs
import ai.pebble.android.ui.settings.formatLocalEmbedProgress
import ai.pebble.android.ui.settings.parseCustomAcpArgs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Test
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * Round-14 Android performance benchmarks and deterministic correctness/parity tests.
 *
 * Uses interleaved warmup + median-of-runs timing and logs quantified [R14-BENCH] numbers.
 * Assertions are strictly deterministic (parity & structural correctness) so CI never flakes
 * under CPU contention.
 */
class AndroidPerfRound14BenchmarkTest {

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
        println("[R14-BENCH] $name: legacy=${"%.2f".format(legMs)}ms opt=${"%.2f".format(optMs)}ms speedup=${"%.2f".format(speedup)}x")
    }

    // ---- 1. ChatErrorCard zero-regex HTTP 4xx/5xx inline & phrase extraction ----

    private val legacyInlineHttpRe = Regex(
        """\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b""",
        RegexOption.IGNORE_CASE,
    )
    private val legacyPhraseHttpRe = Regex(
        """\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b""",
        RegexOption.IGNORE_CASE,
    )

    private fun legacyExtractHttpCode(s: String): String? =
        (legacyInlineHttpRe.find(s) ?: legacyPhraseHttpRe.find(s))?.groupValues?.get(1)

    @Test
    fun chatErrorHttpZeroRegexParityAndBenchmark() {
        val samples = listOf(
            "Upstream returned HTTP 502 while calling backend",
            "Request failed with status: 429 rate limited",
            "API error: status code 503 temporarily unavailable",
            "Server responded 504 Gateway Timeout after 30s",
            "401 Unauthorized: invalid bearer token",
            "Received 404 Not Found from /v1/models",
            "500 Internal Server Error on worker node",
            "Not an error: myHTTP 500 or status 4000 or 404NotFound",
            "Retryable timeout after 4500ms without status",
            "execution failed (claude): HTTP: 403 Forbidden {\"error\":{\"message\":\"Access denied\\nCheck token\"}}",
        )
        for (s in samples) {
            val expected = legacyExtractHttpCode(s)
            val actual = findInlineHttpCodeFast(s) ?: findPhraseHttpCodeFast(s)
            assertEquals("HTTP code mismatch for: $s", expected, actual)
        }
        val parsedFallback = parseChatErrorUncached(
            "API error {\"message\": \"Quota \\\"exceeded\\\"\\nPlease retry\", broken}",
        )
        assertEquals("Quota \"exceeded\" Please retry", parsedFallback.summary)

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += legacyExtractHttpCode(s)?.length ?: 0
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += (findInlineHttpCodeFast(s) ?: findPhraseHttpCodeFast(s))?.length ?: 0
                }
                acc
            },
        )
        logBench("chatErrorHttp_zero_regex_150k", legNs, optNs)
    }

    // ---- 2. ChatHistoryCache backward O(limit) prepareMessagesForCache ----

    private fun legacyPrepareMessagesForCache(messages: List<ChatMessage>, limit: Int = 200): List<ChatMessage> {
        val durable = messages.filter { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }
        return if (durable.size <= limit) durable else durable.takeLast(limit)
    }

    @Test
    fun prepareMessagesForCacheParityAndBenchmark() {
        val largeHistory = List(2_000) { i ->
            when {
                i % 17 == 0 -> ChatMessage(id = "local_$i", role = "system", from = "command", text = "cmd $i")
                i % 31 == 0 -> ChatMessage(id = "", role = "assistant", text = "ephemeral")
                else -> ChatMessage(id = "msg_$i", role = if (i % 2 == 0) "user" else "assistant", text = "body $i")
            }
        }
        assertEquals(
            legacyPrepareMessagesForCache(largeHistory, 200),
            prepareMessagesForCache(largeHistory, 200),
        )
        val smallAllDurable = List(120) { i ->
            ChatMessage(id = "m_$i", role = "user", text = "hi $i")
        }
        assertSame(smallAllDurable, prepareMessagesForCache(smallAllDurable, 200))

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(5_000) { acc += legacyPrepareMessagesForCache(largeHistory, 200).size }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(5_000) { acc += prepareMessagesForCache(largeHistory, 200).size }
                acc
            },
        )
        logBench("prepareMessagesForCache_2k_to_200_x5k", legNs, optNs)
    }

    // ---- 3. ChatHistoryCache tail-first insertMessageOrdered ----

    private fun legacyInsertMessageOrdered(list: MutableList<ChatMessage>, msg: ChatMessage) {
        val sid = msg.sessionId
        if (msg.role == "context_rotation" && !sid.isNullOrEmpty() && (msg.turn ?: 0) == 0) {
            val insertAt = list.indexOfFirst { it.sessionId == sid && it.role != "context_rotation" }
            if (insertAt >= 0) {
                list.add(insertAt, msg)
                return
            }
        }
        if (isSyntheticLocalMessage(msg)) {
            val msgInst = parseIsoInstant(msg.createdAt)
            if (msgInst != null) {
                val insertAt = list.indexOfFirst { other ->
                    val otherInst = parseIsoInstant(other.createdAt)
                    otherInst != null && otherInst.isAfter(msgInst)
                }
                if (insertAt >= 0) {
                    list.add(insertAt, msg)
                    return
                }
            }
        }
        list.add(msg)
    }

    @Test
    fun insertMessageOrderedTailScanParityAndBenchmark() {
        val base = List(400) { i ->
            val min = i / 60
            val sec = i % 60
            ChatMessage(
                id = "msg_$i",
                role = if (i % 2 == 0) "user" else "assistant",
                text = "t$i",
                createdAt = "2026-12-17T10:${min.toString().padStart(2, '0')}:${sec.toString().padStart(2, '0')}Z",
            )
        }
        val synthetics = listOf(
            ChatMessage(id = "local_tail", role = "system", from = "command", text = "tail", createdAt = "2026-12-17T10:09:00Z"),
            ChatMessage(id = "local_near_end", role = "system", from = "error", text = "near", createdAt = "2026-12-17T10:06:35Z"),
            ChatMessage(id = "local_mid", role = "system", from = "command", text = "mid", createdAt = "2026-12-17T10:03:20Z"),
            ChatMessage(id = "local_start", role = "system", from = "command", text = "start", createdAt = "2026-12-17T09:59:59Z"),
        )
        val legOut = base.toMutableList()
        val optOut = base.toMutableList()
        for (s in synthetics) {
            legacyInsertMessageOrdered(legOut, s)
            insertMessageOrdered(optOut, s)
        }
        assertEquals(legOut, optOut)

        val recentSynthetics = listOf(
            ChatMessage(id = "local_1", role = "system", from = "command", createdAt = "2026-12-17T10:06:38Z"),
            ChatMessage(id = "local_2", role = "system", from = "error", createdAt = "2026-12-17T10:07:01Z"),
            ChatMessage(id = "local_3", role = "system", from = "command", createdAt = "2026-12-17T10:07:15Z"),
        )
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(400) {
                    val m = ArrayList(base)
                    for (s in recentSynthetics) legacyInsertMessageOrdered(m, s)
                    acc += m.size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(400) {
                    val m = ArrayList(base)
                    for (s in recentSynthetics) insertMessageOrdered(m, s)
                    acc += m.size
                }
                acc
            },
        )
        logBench("insertMessageOrdered_400msg_x400", legNs, optNs)
    }

    // ---- 4. MarkdownParser zero-regex sanitizeHtml ----

    private val legacyUnsafeHtmlRegex = Regex(
        "<(script|style|iframe|object|embed)\\b[^>]*>[\\s\\S]*?</\\1>|<\\/?(?:script|style|iframe|object|embed)\\b[^>]*>",
        RegexOption.IGNORE_CASE,
    )

    @Test
    fun markdownSanitizeHtmlZeroRegexParityAndBenchmark() {
        val samples = listOf(
            "Hello <script type=\"text/javascript\">alert(1)</script> world!",
            "Before <STYLE>body { color: red; }</style> middle <iframe src=\"x\"></iframe> after",
            "Unclosed <script src=\"evil.js\"> trailing text </script> and <embed src=\"a\"/> done",
            "Safe <div><span>hello</span></div> and <scripting>kept</scripting>",
            "Nested <OBJECT data=\"x\">inner</object> + stray </iframe > + stray </iframe>",
            "Plain markdown with **bold** and `a < b && c > d` and no unsafe tags",
        )
        for (s in samples) {
            assertEquals("sanitizeHtml mismatch for: $s", legacyUnsafeHtmlRegex.replace(s, ""), MarkdownParser.sanitizeHtml(s))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += legacyUnsafeHtmlRegex.replace(s, "").length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(15_000) {
                    for (s in samples) acc += MarkdownParser.sanitizeHtml(s).length
                }
                acc
            },
        )
        logBench("markdownSanitizeHtml_zero_regex_90k", legNs, optNs)
    }

    // ---- 5. MarkdownParser zero-allocation parseTableAlignments ----

    private fun legacyParseTableAlignments(line: String): List<TableAlign>? {
        val trimmed = line.trim().removePrefix("|").removeSuffix("|")
        if (!line.contains('|') || !line.contains('-')) return null
        val cells = trimmed.split('|').map { it.trim() }
        if (cells.isEmpty()) return null
        val out = ArrayList<TableAlign>(cells.size)
        for (c in cells) {
            if (c.length < 3) return null
            val left = c.startsWith(':')
            val right = c.endsWith(':')
            val body = c.substring(if (left) 1 else 0, if (right) c.length - 1 else c.length)
            if (body.length < 3 || body.any { it != '-' }) return null
            out.add(
                when {
                    left && right -> TableAlign.CENTER
                    right -> TableAlign.RIGHT
                    else -> TableAlign.LEFT
                },
            )
        }
        return out
    }

    @Test
    fun markdownTableAlignmentsZeroAllocParityAndBenchmark() {
        val lines = listOf(
            "| :--- | :---: | ---: | ----- |",
            "--- | :---: | ---: | :--- | ---",
            "|---|---|---|",
            "  |  :-----  |  -----:  |  :---:  |  ",
            "| -- | --- |",
            "| :--- | not-align |",
            "just a normal sentence without table",
        )
        for (line in lines) {
            assertEquals("TableAlign mismatch for: $line", legacyParseTableAlignments(line), MarkdownParser.parseTableAlignments(line))
        }
        assertNull(MarkdownParser.parseTableAlignments("| -- | --- |"))

        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(40_000) {
                    for (l in lines) acc += legacyParseTableAlignments(l)?.size ?: 0
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(40_000) {
                    for (l in lines) acc += MarkdownParser.parseTableAlignments(l)?.size ?: 0
                }
                acc
            },
        )
        logBench("parseTableAlignments_zero_alloc_280k", legNs, optNs)
    }

    // ---- 6. MarkdownMath single-pass splitMathDisplayLines ----

    private fun legacySplitMathDisplayLines(expr: String): List<String> =
        expr.replace("\\\\", "\n").split('\n').map { it.trim() }.filter { it.isNotEmpty() }

    @Test
    fun mathDisplayLinesSinglePassParityAndBenchmark() {
        val samples = listOf(
            "a^2 + b^2 = c^2",
            "x = \\frac{-b \\pm \\sqrt{b^2 - 4ac}}{2a} \\\\ y = mx + b \\\\   \\\\ z = 0",
            "  \\sum_{i=1}^{n} i = \\frac{n(n+1)}{2} \n\n  \\prod_{k=1}^{n} k = n!  ",
            "\\\\ \\\\ \n   ",
            "",
        )
        for (s in samples) {
            assertEquals("Math lines mismatch for: $s", legacySplitMathDisplayLines(s), splitMathDisplayLines(s))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(30_000) {
                    for (s in samples) acc += legacySplitMathDisplayLines(s).size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(30_000) {
                    for (s in samples) acc += splitMathDisplayLines(s).size
                }
                acc
            },
        )
        logBench("splitMathDisplayLines_single_pass_150k", legNs, optNs)
    }

    // ---- 7. PebbleStoreSettings zero-allocation isSemVerNewerImpl ----

    private fun legacyIsSemVerNewer(candidate: String, current: String): Boolean {
        fun parse(raw: String): Pair<IntArray, List<String>>? {
            var s = raw.trim()
            if (s.startsWith("v", ignoreCase = true)) s = s.substring(1)
            if (s.isEmpty()) return null
            val plusIdx = s.indexOf('+')
            if (plusIdx >= 0) s = s.substring(0, plusIdx)
            val dashIdx = s.indexOf('-')
            val core: String
            val pre: List<String>
            if (dashIdx >= 0) {
                core = s.substring(0, dashIdx)
                val p = s.substring(dashIdx + 1)
                if (p.isEmpty()) return null
                pre = p.split('.')
                if (pre.any { it.isEmpty() }) return null
            } else {
                core = s
                pre = emptyList()
            }
            val nums = core.split('.')
            if (nums.size != 3) return null
            val maj = nums[0].toIntOrNull() ?: return null
            val min = nums[1].toIntOrNull() ?: return null
            val pat = nums[2].toIntOrNull() ?: return null
            if (maj < 0 || min < 0 || pat < 0) return null
            return intArrayOf(maj, min, pat) to pre
        }
        val a = parse(candidate) ?: return false
        val b = parse(current) ?: return false
        for (i in 0..2) {
            if (a.first[i] != b.first[i]) return a.first[i] > b.first[i]
        }
        val ap = a.second
        val bp = b.second
        if (ap.isEmpty() && bp.isEmpty()) return false
        if (ap.isEmpty() != bp.isEmpty()) return ap.isEmpty()
        val limit = minOf(ap.size, bp.size)
        for (i in 0 until limit) {
            val ai = ap[i]
            val bi = bp[i]
            if (ai == bi) continue
            val an = ai.toIntOrNull()
            val bn = bi.toIntOrNull()
            return when {
                an != null && bn != null -> an > bn
                an != null -> false
                bn != null -> true
                else -> ai > bi
            }
        }
        return ap.size > bp.size
    }

    @Test
    fun semVerNewerZeroAllocParityAndBenchmark() {
        val pairs = listOf(
            "v1.2.4" to "v1.2.3",
            "1.2.3" to "1.2.3",
            "1.2.3" to "1.2.3-rc.1",
            "1.2.3-rc.2" to "1.2.3-rc.1",
            "1.2.3-rc.10" to "1.2.3-rc.2",
            "1.2.3-alpha.beta" to "1.2.3-alpha.1",
            "1.2.3-alpha.1.1" to "1.2.3-alpha.1",
            "v2.0.0+build.42" to "v1.9.9+build.99",
            "1.2.3-" to "1.2.2",
            "1.2.3-alpha..1" to "1.2.2",
            "invalid" to "1.0.0",
            "1.2.3.4" to "1.2.3",
        )
        for ((cand, cur) in pairs) {
            assertEquals("SemVer mismatch for $cand vs $cur", legacyIsSemVerNewer(cand, cur), isSemVerNewerImpl(cand, cur))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(20_000) {
                    for ((cand, cur) in pairs) if (legacyIsSemVerNewer(cand, cur)) acc += 1
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(20_000) {
                    for ((cand, cur) in pairs) if (isSemVerNewerImpl(cand, cur)) acc += 1
                }
                acc
            },
        )
        logBench("isSemVerNewer_zero_alloc_240k", legNs, optNs)
    }

    // ---- 8. ToolSummary single-pass classifyToolNameUncached ----

    private val legacyRead = setOf("read", "read_file", "view_file", "view_file_outline", "view_code_item", "cat", "ls", "list_dir", "list_directory", "read_memory", "recall_session", "recall_memory", "node_file", "read_terminal", "command_status", "get_file", "fetch", "web_fetch", "read_resource")
    private val legacyEdit = setOf("edit", "edit_file", "write", "write_file", "write_to_file", "multi_edit", "replace_file_content", "multi_replace_file_content", "notebook_edit", "file_change", "apply_patch", "save_memory", "patch", "create_file", "delete_file")
    private val legacyRun = setOf("run_command", "bash", "shell", "shell_command", "exec", "exec_command", "terminal", "node_exec", "run_in_terminal", "send_command_input", "command")
    private val legacySearch = setOf("grep", "grep_search", "search", "search_web", "web_search", "search_history", "find", "find_by_name", "glob", "ripgrep", "rg", "fd", "list_resources")

    private fun legacyClassifyToolName(raw: String): ToolSummaryCategory {
        var s = raw.trim().lowercase(Locale.ROOT)
        val mulIdx = s.lastIndexOf('\u00d7')
        if (mulIdx >= 0) s = s.substring(0, mulIdx).trim()
        val dunderIdx = s.lastIndexOf("__")
        if (dunderIdx >= 0) s = s.substring(dunderIdx + 2)
        val sepIdx = maxOf(s.lastIndexOf('/'), s.lastIndexOf(':'), s.lastIndexOf('.'))
        if (sepIdx >= 0) s = s.substring(sepIdx + 1)
        s = s.replace('-', '_').replace(' ', '_')
        if (s.isEmpty()) return ToolSummaryCategory.OTHER
        return when {
            s in legacyRead -> ToolSummaryCategory.READ
            s in legacyEdit -> ToolSummaryCategory.EDIT
            s in legacyRun -> ToolSummaryCategory.RUN
            s in legacySearch -> ToolSummaryCategory.SEARCH
            s.contains("read") || s.contains("view_file") || s.contains("list_dir") -> ToolSummaryCategory.READ
            s.contains("edit") || s.contains("write") || s.contains("patch") -> ToolSummaryCategory.EDIT
            s.contains("bash") || s.contains("shell") || s.contains("exec") || s.contains("command") -> ToolSummaryCategory.RUN
            s.contains("grep") || s.contains("search") || s.contains("glob") || s.contains("find") -> ToolSummaryCategory.SEARCH
            else -> ToolSummaryCategory.OTHER
        }
    }

    @Test
    fun classifyToolNameSinglePassParityAndBenchmark() {
        val names = listOf(
            "read_file",
            "bash",
            "mcp__github__search-code ×3",
            "  default_api:write_to_file  ",
            "tools/run-command ×12",
            "custom.Apply Patch",
            "unknown_tool_xyz",
            "   ",
        )
        for (name in names) {
            assertEquals("Tool category mismatch for: $name", legacyClassifyToolName(name), classifyToolNameUncached(name))
        }
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(40_000) {
                    for (name in names) acc += legacyClassifyToolName(name).ordinal
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(40_000) {
                    for (name in names) acc += classifyToolNameUncached(name).ordinal
                }
                acc
            },
        )
        logBench("classifyToolNameUncached_320k", legNs, optNs)
    }

    // ---- 9. Zero-Formatter UI helpers + Diagnostics + CustomAcpArgs ----

    private val legacyAcpWsRe = Regex("\\s+")
    private val legacyDiagFmt = object : ThreadLocal<SimpleDateFormat>() {
        override fun initialValue(): SimpleDateFormat = SimpleDateFormat("HH:mm:ss.SSS", Locale.US)
    }

    @Test
    fun zeroFormatterAndDiagnosticsParityAndBenchmark() {
        // Bitrate parity
        val bitrates = intArrayOf(0, 450, 999, 1000, 1050, 2460, 12_850)
        for (kbps in bitrates) {
            val expected = if (kbps >= 1000) String.format(Locale.US, "%.1f Mbps", kbps / 1000.0) else "$kbps kbps"
            assertEquals(expected, DesktopTelemetryFormat.bitrateText(kbps, live = true))
        }
        assertEquals("—", DesktopTelemetryFormat.bitrateText(2500, live = false))

        // formatFixed2 parity
        val amounts = doubleArrayOf(0.0, 0.005, 1.2, 12.345, 99.999, -4.5, 1234.56)
        for (v in amounts) {
            assertEquals(String.format(Locale.US, "%.2f", v), formatFixed2(v))
        }

        // MemoryMaintenanceCard parity
        val model = LocalEmbedModelInfo(id = "m", name = "m", sizeBytes = 1_610_612_736L, dims = 768, contextLen = 8192)
        assertEquals("~1.5 GB · 768d · 8K", formatLocalEmbedModelSpecs(model))
        assertEquals("5.0 / 10.0 MB (50%)", formatLocalEmbedProgress(5L * 1024 * 1024, 10L * 1024 * 1024))
        assertEquals("256 / 512 KB (50%)", formatLocalEmbedProgress(256L * 1024, 512L * 1024))

        // formatDiagTime parity
        val timestamps = longArrayOf(1_734_500_000_000L, 1_734_503_661_007L, 1_734_555_555_999L)
        for (ts in timestamps) {
            assertEquals(legacyDiagFmt.get()!!.format(Date(ts)), formatDiagTime(ts))
        }

        // filterLocalDiagEntries parity
        val logs = List(2_000) { i ->
            DiagLogEntry(seq = i.toLong(), ts = 1_734_500_000_000L + i * 100L, source = if (i % 2 == 0) "android" else "peer", level = if (i % 5 == 0) "error" else "info", category = "sse", message = "event $i ok")
        }
        val legacyFiltered = logs.filter { it.source.equals("android", ignoreCase = true) && it.message.contains("event", ignoreCase = true) }.takeLast(250)
        assertEquals(legacyFiltered, filterLocalDiagEntries(logs, "android", "all", "event", limit = 250))

        // parseCustomAcpArgs parity
        val argSamples = listOf("--stdio --model gpt-5", "  -a\t--foo\nbar  ", "single", "   ")
        for (a in argSamples) {
            assertEquals(a.trim().split(legacyAcpWsRe).filter { it.isNotEmpty() }, parseCustomAcpArgs(a))
        }

        // Benchmark: formatFixed2 + bitrateText vs String.format
        val (legFmtNs, optFmtNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(20_000) {
                    for (v in amounts) acc += String.format(Locale.US, "%.2f", v).length
                    for (k in bitrates) acc += (if (k >= 1000) String.format(Locale.US, "%.1f Mbps", k / 1000.0) else "$k kbps").length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(20_000) {
                    for (v in amounts) acc += formatFixed2(v).length
                    for (k in bitrates) acc += DesktopTelemetryFormat.bitrateText(k, live = true).length
                }
                acc
            },
        )
        logBench("zeroFormatter_fixed2_bitrate_280k", legFmtNs, optFmtNs)

        // Benchmark: formatDiagTime + filterLocalDiagEntries
        val (legDiagNs, optDiagNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(200) {
                    val res = logs.filter { it.source.equals("android", ignoreCase = true) && it.message.contains("event", ignoreCase = true) }.takeLast(250)
                    for (e in res) acc += legacyDiagFmt.get()!!.format(Date(e.ts)).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(200) {
                    val res = filterLocalDiagEntries(logs, "android", "all", "event", limit = 250)
                    for (e in res) acc += formatDiagTime(e.ts).length
                }
                acc
            },
        )
        logBench("diagnostics_filter_and_time_200x", legDiagNs, optDiagNs)

        // Benchmark: parseCustomAcpArgs zero-regex
        val (legArgNs, optArgNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(40_000) {
                    for (a in argSamples) acc += a.trim().split(legacyAcpWsRe).filter { it.isNotEmpty() }.size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(40_000) {
                    for (a in argSamples) acc += parseCustomAcpArgs(a).size
                }
                acc
            },
        )
        logBench("parseCustomAcpArgs_zero_regex_160k", legArgNs, optArgNs)
    }
}
