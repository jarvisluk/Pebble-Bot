package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.ui.chat.CollabGroupStatus
import ai.pebble.android.ui.chat.resolveCollabGroupStatus
import ai.pebble.android.ui.chat.stripCollabWrapperHeader
import ai.pebble.android.ui.chat.summarizeCollabGroup
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale
import kotlin.system.measureNanoTime

class Perf20270101aAndroidBenchmarkTest {

    private val refImageRegex = Regex("!\\[([^\\]]*)\\]\\((?:<[^>\\n]+>|[^)\\s]+(?:\\s+\"[^\"]*\")?)\\)")
    private val refLinkRegex = Regex("\\[([^\\]]+)\\]\\((?:<[^>\\n]+>|[^)\\s]+(?:\\s+\"[^\"]*\")?)\\)")
    private val refFenceRegex = Regex("```[a-zA-Z0-9_+.-]*")
    private val refInlineRegex = Regex("[#>*`_~\\[\\]]")
    private val refWsRegex = Regex("\\s+")

    private fun referenceSummarizeCollabGroup(items: List<ChatMessage>, fallback: String): String {
        for (item in items) {
            val raw = item.text ?: continue
            val stripped = stripCollabWrapperHeader(raw)
            if (stripped.isEmpty()) continue
            var cleaned = refImageRegex.replace(stripped, "$1")
            cleaned = refLinkRegex.replace(cleaned, "$1")
            cleaned = refFenceRegex.replace(cleaned, " ")
            cleaned = refInlineRegex.replace(cleaned, "")
            cleaned = refWsRegex.replace(cleaned, " ").trim()
            if (cleaned.isNotEmpty()) return cleaned
        }
        return fallback
    }

    private fun collabMsg(id: String, text: String, role: String = "bot_in", taskId: String? = null) =
        ChatMessage(
            id = id,
            role = role,
            text = text,
            taskId = taskId,
            createdAt = "2027-01-01T00:00:00Z",
        )

    @Test
    fun summarizeCollabGroup_matchesReferenceRegexPipelineAcrossEdgeCases() {
        val cases = listOf(
            listOf(collabMsg("1", "[Message from bot:prism]\n## Check **CI** status\n> See [logs](https://ci.example.com/run/42) and `main.go`")),
            listOf(collabMsg("2", "[Async reply from bot:coder]\n   "), collabMsg("3", "[User-facing handoff from bot:coder]\n![chart](https://img.example.com/a.png \"fig 1\") ~~old~~ ```kt\nval ok = true\n```")),
            listOf(collabMsg("4", "![](https://img.example.com/empty-alt.png)   \t\r\n  [docs](<https://example.com/a b/c>)")),
            listOf(collabMsg("5", "![**bold_alt**](<https://example.com/img 1.png>) and [__link__](https://example.com/x \"title\")")),
            listOf(collabMsg("6", "Unclosed [bracket](no-close and empty [](https://example.com) and bang ! [not-img](https://example.com)")),
            listOf(collabMsg("7", "```c++\nint x = 1;\n```\n```python\nprint('hi')\n```")),
            listOf(collabMsg("8", "   ***   ___   ~~~   ###   ")),
            listOf(collabMsg("9", "Plain summary text without any markdown symbols at all.")),
            listOf(collabMsg("10", "[Message from bot:a]\n[Async reply from bot:b]\nNested *headers* with [ref](https://example.com/r)")),
            // Nested image-in-link cases (exact regex pass-order parity).
            listOf(collabMsg("11", "[![alt](img.png)](https://example.com)")),
            listOf(collabMsg("12", "[![](img.png)](https://example.com)")),
            listOf(collabMsg("13", "[a![b](c.png)](d)")),
            listOf(collabMsg("14", "prefix [![badge](<https://img.example.com/a b.svg> \"t\") tail](https://ci.example.com/1 \"link\") suffix")),
            listOf(collabMsg("15", "!![](u.png)[x](y.png)")),
            listOf(collabMsg("16", "[![a](1.png) ![b](2.png)](https://example.com) and [![c](3.png)](https://example.com/2)")),
        )
        for ((idx, items) in cases.withIndex()) {
            val expected = referenceSummarizeCollabGroup(items, fallback = "Bot collaboration")
            val actual = summarizeCollabGroup(items, fallback = "Bot collaboration")
            assertEquals("Parity mismatch on case $idx", expected, actual)
        }
    }

    @Test
    fun summarizeCollabGroup_benchmarkVsReferenceRegex() {
        val body = buildString {
            append("[Message from bot:coder]\n")
            repeat(6) { i ->
                append("## Section $i: **Review** `module_$i.kt` and [PR #$i](https://github.com/org/repo/pull/$i \"pr title $i\")\n")
                append("> Status: ~~pending~~ ![badge $i](<https://ci.example.com/badge $i.svg>)\n")
                append("```kotlin\nval result$i = compute($i)\n```\n")
                append("Details line $i with plain text, underscores_here, and   extra   whitespace.\n")
            }
        }
        val items = listOf(collabMsg("bench_1", body))
        val expected = referenceSummarizeCollabGroup(items, "Fallback")
        assertEquals(expected, summarizeCollabGroup(items, "Fallback"))

        // Warmup
        repeat(200) {
            referenceSummarizeCollabGroup(items, "Fallback")
            summarizeCollabGroup(items, "Fallback")
        }

        val iters = 3_000
        var sinkRef = 0
        val refNs = measureNanoTime {
            repeat(iters) {
                sinkRef += referenceSummarizeCollabGroup(items, "Fallback").length
            }
        }
        var sinkOpt = 0
        val optNs = measureNanoTime {
            repeat(iters) {
                sinkOpt += summarizeCollabGroup(items, "Fallback").length
            }
        }
        assertEquals(sinkRef, sinkOpt)
        val refMs = refNs / 1_000_000.0
        val optMs = optNs / 1_000_000.0
        val speedup = if (optMs > 0.0) refMs / optMs else 0.0
        println(
            String.format(
                Locale.US,
                "PERF_20270101A_COLLAB_SUMMARY iters=%d ref_ms=%.2f opt_ms=%.2f speedup=%.2fx",
                iters,
                refMs,
                optMs,
                speedup,
            ),
        )
        assertTrue(optMs >= 0.0)
    }

    @Test
    fun resolveCollabGroupStatus_fastPathsPreserveSemantics() {
        val noTaskItems = listOf(collabMsg("m1", "Task completed cleanly", role = "bot_in", taskId = "t1"))
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(
                items = noTaskItems,
                activeBotId = "prism",
                peerId = "coder",
                activeTasks = emptyList(),
                peerTasks = emptyList(),
            ),
        )

        val errItems = listOf(collabMsg("m2", "Error: build failed", role = "bot_in", taskId = "t2"))
        assertEquals(
            CollabGroupStatus.FAILED,
            resolveCollabGroupStatus(
                items = errItems,
                activeBotId = "prism",
                peerId = "coder",
                activeTasks = emptyList(),
                peerTasks = emptyList(),
            ),
        )

        val runningTask = BotTask(
            id = "t3",
            botId = "prism",
            kind = "task",
            title = "Build",
            status = "running",
            createdAt = "2027-01-01T00:00:01Z",
        )
        val singleTaskItems = listOf(collabMsg("m3", "Working on it", role = "bot_out", taskId = "t3"))
        assertEquals(
            CollabGroupStatus.RUNNING,
            resolveCollabGroupStatus(
                items = singleTaskItems,
                activeBotId = "prism",
                peerId = "coder",
                activeTasks = listOf(runningTask),
                peerTasks = emptyList(),
            ),
        )

        val doneTask = runningTask.copy(status = "completed")
        val failedTask = runningTask.copy(id = "t4", status = "failed")
        val multiTaskItems = listOf(
            collabMsg("m4a", "First", role = "bot_out", taskId = "t4"),
            collabMsg("m4b", "Second", role = "bot_in", taskId = "t3"),
        )
        assertEquals(
            CollabGroupStatus.COMPLETED,
            resolveCollabGroupStatus(
                items = multiTaskItems,
                activeBotId = "prism",
                peerId = "coder",
                activeTasks = listOf(failedTask, doneTask),
                peerTasks = emptyList(),
            ),
        )
    }
}
