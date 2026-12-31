package ai.pebble.android.data

import ai.pebble.android.ui.chat.PastedTextFormat
import ai.pebble.android.ui.chat.detectPastedTextFormat
import org.junit.Assert.assertEquals
import org.junit.Test

class Perf20270101cAndroidBenchmarkTest {

    private val refT: (String, Map<String, Any>) -> String = { key, params ->
        if (params.isEmpty()) key else "$key:${params.entries.sortedBy { it.key }.joinToString(",") { "${it.key}=${it.value}" }}"
    }

    // Reference unoptimized implementations (pre-20270101c) for exact equivalence + benchmark baseline.
    private val refSessionReset = Regex("""^Session reset \(previous:\s*([^)]+)\)\.\s*Workspace (?:and|&) memory/ (?:are )?preserved\.?$""", RegexOption.IGNORE_CASE)
    private val refSessionCleared = Regex("""^Session cleared \(previous:\s*([^)]+)\)\.\s*No handoff carried forward\.?$""", RegexOption.IGNORE_CASE)
    private val refSessionErrArchived = Regex("""^Session error detected;\s*archived previous session \(([^)]+)\) and retrying in a new session\.?$""", RegexOption.IGNORE_CASE)
    private val refHarnessFrom = Regex("""^Switched harness from ([^\s]+) to ([^\s]+) \(continuing session ([^)]+)\)\.?$""", RegexOption.IGNORE_CASE)
    private val refHarnessTo = Regex("""^Switched harness to ([^\s]+) \(continuing session ([^)]+)\)\.?$""", RegexOption.IGNORE_CASE)
    private val refModeSwitched = Regex("""^Switched (.+) permission mode to ([^\s.]+)\.?$""", RegexOption.IGNORE_CASE)
    private val refApprovalSession = Regex("""^Always allowed for this session:\s*(.+)$""", RegexOption.IGNORE_CASE)
    private val refApprovalAllowed = Regex("""^Approved\s+([^:]+?)(?::\s*(.+))?$""", RegexOption.IGNORE_CASE)
    private val refApprovalRejected = Regex("""^Rejected\s+([^:(]+?)(?::\s*(.+?))?(?:\s*\(([^)]+)\))?$""", RegexOption.IGNORE_CASE)
    private val refBgOne = Regex("""^Background task "(.+)" completed\.\s*Open the task card to view full details\.?$""", RegexOption.IGNORE_CASE)
    private val refBgMany = Regex("""^(\d+) background tasks completed \((.+)\)\.\s*Open task details to view full output\.?$""", RegexOption.IGNORE_CASE)

    private val refFenceOpen = Regex("""^\s{0,3}(`{3,}|~{3,})(.*)$""")
    private val refFenceClose = Regex("""^\s{0,3}(`{3,}|~{3,})\s*$""")
    private val refAtxHeading = Regex("""^\s{0,3}#{1,6}\s+(.+?)\s*$""")
    private val refTaskList = Regex("""^\s*[-*+]\s+\[[ xX]\]\s+\S""")
    private val refListItem = Regex("""^\s*(?:[-*+]|\d{1,3}[.)])\s+\S""")
    private val refBlockquote = Regex("""^\s*>\s+\S""")

    private fun refFormatNotice(fallbackText: String): String {
        val raw = fallbackText.trim()
        if (raw.isEmpty()) return ""
        when (raw) {
            "Stopped" -> return refT("noticeTurnStopped", emptyMap())
            "No response returned." -> return refT("noticeNoResponse", emptyMap())
            "No active session to reset." -> return refT("noticeSessionResetNone", emptyMap())
            "No active session to clear." -> return refT("noticeSessionClearedNone", emptyMap())
            "Execution failed: interrupted by hub shutdown", "interrupted by hub shutdown" -> return refT("noticeExecutionInterruptedShutdown", emptyMap())
        }
        refSessionReset.matchEntire(raw)?.let { return refT("noticeSessionReset", mapOf("sessionId" to it.groupValues[1].trim())) }
        refSessionCleared.matchEntire(raw)?.let { return refT("noticeSessionCleared", mapOf("sessionId" to it.groupValues[1].trim())) }
        refSessionErrArchived.matchEntire(raw)?.let { return refT("noticeSessionErrorArchived", mapOf("sessionId" to it.groupValues[1].trim())) }
        refHarnessFrom.matchEntire(raw)?.let { return refT("noticeHarnessSwitched", mapOf("from" to it.groupValues[1], "to" to it.groupValues[2], "sessionId" to it.groupValues[3].trim())) }
        refHarnessTo.matchEntire(raw)?.let { return refT("noticeHarnessSwitchedTo", mapOf("to" to it.groupValues[1], "sessionId" to it.groupValues[2].trim())) }
        refModeSwitched.matchEntire(raw)?.let { return refT("noticeModeSwitched", mapOf("name" to it.groupValues[1].trim(), "mode" to it.groupValues[2].trim())) }
        refApprovalSession.matchEntire(raw)?.let { return refT("noticeApprovalAllowedSession", mapOf("tool" to it.groupValues[1].trim())) }
        refApprovalAllowed.matchEntire(raw)?.let { m ->
            val sum = m.groupValues[2].trim()
            return if (sum.isEmpty()) refT("noticeApprovalAllowedOnce", mapOf("tool" to m.groupValues[1].trim()))
            else refT("noticeApprovalAllowedOnceSummary", mapOf("tool" to m.groupValues[1].trim(), "summary" to sum))
        }
        refApprovalRejected.matchEntire(raw)?.let { m ->
            val tool = m.groupValues[1].trim()
            val sum = m.groupValues[2].trim()
            val reason = m.groupValues[3].trim()
            if (reason.isNotEmpty()) return refT("noticeApprovalRejectedReason", mapOf("tool" to tool, "reason" to reason))
            if (sum.isNotEmpty()) return refT("noticeApprovalRejectedSummary", mapOf("tool" to tool, "summary" to sum))
            return refT("noticeApprovalRejected", mapOf("tool" to tool))
        }
        refBgOne.matchEntire(raw)?.let { return refT("noticeBackgroundTaskCompletedOne", mapOf("labels" to it.groupValues[1].trim())) }
        refBgMany.matchEntire(raw)?.let { return refT("noticeBackgroundTasksCompletedMany", mapOf("count" to it.groupValues[1], "labels" to it.groupValues[2].trim())) }
        return fallbackText
    }

    private fun refScanLineFeatures(lines: List<String>): Int {
        var inFence = false
        var fenceChar = '\u0000'
        var fenceLen = 0
        var count = 0
        for (line in lines) {
            if (inFence) {
                val close = refFenceClose.matchEntire(line)
                if (close != null && close.groupValues[1][0] == fenceChar && close.groupValues[1].length >= fenceLen) {
                    inFence = false
                    count += 1
                }
                continue
            }
            val open = refFenceOpen.matchEntire(line)
            if (open != null) {
                inFence = true
                fenceChar = open.groupValues[1][0]
                fenceLen = open.groupValues[1].length
                count += 1
                continue
            }
            if (refAtxHeading.matches(line)) count += 2
            if (refTaskList.containsMatchIn(line)) count += 4
            else if (refListItem.containsMatchIn(line)) count += 8
            if (refBlockquote.containsMatchIn(line)) count += 16
        }
        return count
    }

    @Test
    fun localizedNoticeEquivalenceAndBenchmark() {
        val samples = listOf(
            "",
            "Stopped",
            "No response returned.",
            "Normal assistant message about build status and deployment metrics.",
            "Session reset (previous: sess-123). Workspace and memory/ are preserved.",
            "session cleared (previous: abc-99). no handoff carried forward.",
            "Session error detected; archived previous session (old-1) and retrying in a new session.",
            "Switched harness from claude to codex (continuing session s-42).",
            "Switched harness to gemini (continuing session s-7).",
            "Switched Coder permission mode to auto.",
            "Always allowed for this session: Bash",
            "Approved Bash: git status",
            "Approved Read",
            "Rejected Bash: rm -rf (unsafe)",
            "Background task \"sync\" completed. Open the task card to view full details.",
            "3 background tasks completed (a, b, c). Open task details to view full output.",
            "Regular status update: 42 tests passed across 5 packages.",
            "Another ordinary message with no special notice prefix whatsoever.",
            "Pending check on remote worker node completed successfully.",
            "Completed compilation with zero warnings and zero errors.",
        )

        // Exact equivalence check
        for (s in samples) {
            assertEquals("mismatch for: $s", refFormatNotice(s), formatLocalizedNotice(null, s, refT))
        }

        // Warmup
        var sink = 0
        repeat(500) {
            for (s in samples) {
                sink += refFormatNotice(s).length
                sink += formatLocalizedNotice(null, s, refT).length
            }
        }

        val iters = 15_000
        val t0 = System.nanoTime()
        for (i in 0 until iters) {
            for (s in samples) {
                sink += refFormatNotice(s).length
            }
        }
        val refMs = (System.nanoTime() - t0) / 1_000_000.0

        val t1 = System.nanoTime()
        for (i in 0 until iters) {
            for (s in samples) {
                sink += formatLocalizedNotice(null, s, refT).length
            }
        }
        val optMs = (System.nanoTime() - t1) / 1_000_000.0
        val speedup = if (optMs > 0.0) refMs / optMs else 0.0
        println("BENCH LocalizedNotice: ref_ms=%.2f opt_ms=%.2f speedup=%.2fx sink=%d".format(refMs, optMs, speedup, sink))
    }

    @Test
    fun pastedTextFormatEquivalenceAndBenchmark() {
        val plainLog = buildString {
            for (i in 1..160) {
                append("2027-01-01 08:30:")
                append(String.format("%02d", i % 60))
                append(" INFO worker=")
                append(i % 8)
                append(" processed event batch without errors duration_ms=")
                append(12 + (i % 7))
                append('\n')
            }
        }
        val markdownDoc = buildString {
            append("# Release Notes\n\n")
            append("- [x] Verified cross-platform builds\n")
            append("- [ ] Run canary soak\n\n")
            append("> Note: zero regressions observed.\n\n")
            append("```kotlin\nfun greet() = \"hello\"\n```\n\n")
            append("| Metric | Value |\n| --- | --- |\n| p99 | 12ms |\n")
        }
        val fenceOnly = "~~~\nline one\nline two\n~~~\n"
        val indentedText = "    just some indented plain text\n    another line\n    no markdown here\n"

        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(plainLog))
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(markdownDoc))
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(fenceOnly))
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(indentedText))

        val lines = plainLog.lines().filter { it.isNotEmpty() }
        // Warmup
        var sink = 0
        repeat(200) {
            sink += refScanLineFeatures(lines)
            sink += if (detectPastedTextFormat(plainLog) == PastedTextFormat.TXT) 1 else 0
        }

        val iters = 2_000
        val t0 = System.nanoTime()
        for (i in 0 until iters) {
            sink += refScanLineFeatures(lines)
        }
        val refMs = (System.nanoTime() - t0) / 1_000_000.0

        val t1 = System.nanoTime()
        for (i in 0 until iters) {
            sink += if (detectPastedTextFormat(plainLog) == PastedTextFormat.TXT) 1 else 0
        }
        val optMs = (System.nanoTime() - t1) / 1_000_000.0
        val speedup = if (optMs > 0.0) refMs / optMs else 0.0
        println("BENCH PastedTextFormat(160L log): ref_ms=%.2f opt_ms=%.2f speedup=%.2fx sink=%d".format(refMs, optMs, speedup, sink))
    }
}
