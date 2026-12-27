package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.groupTimelineOverlays
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228bBenchmarkTest {
    private fun medianMs(warmup: Int = 3, runs: Int = 7, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun lastIndexOfTagIgnoreCaseIntrinsicScan() {
        val body = "</DETAILS>" + "plain markdown paragraph with ordinary text and numbers 12345. ".repeat(2_000)
        var idx = -1
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(50) {
                idx = MarkdownParser.lastIndexOfTagIgnoreCase(body, "</details>", 0, body.length)
            }
        }
        assertEquals(0, idx)
        // Equivalence: boundary checks, last occurrence, and case-insensitivity.
        assertEquals(-1, MarkdownParser.lastIndexOfTagIgnoreCase(body, "</details>", 1, body.length))
        val multi = "a </details> b </DETAILS> c"
        assertEquals(multi.lastIndexOf("</DETAILS>"), MarkdownParser.lastIndexOfTagIgnoreCase(multi, "</details>", 0, multi.length))
        assertEquals(-1, MarkdownParser.lastIndexOfTagIgnoreCase("abc", "</details>", 0, 3))
        println("PERF_20261228B last_index_of_tag_126k_x50=%.2fms".format(ms))
    }

    @Test
    fun groupTimelineOverlaysEarlierThanWindowStaysFast() {
        val entries = List(500) { i ->
            val minute = i / 60
            val sec = i % 60
            val ts = "2026-12-28T12:%02d:%02dZ".format(minute, sec)
            TimelineEntry.Message(
                msg = ChatMessage(
                    id = "m$i",
                    role = if (i % 2 == 0) "user" else "assistant",
                    text = "message $i",
                    createdAt = ts,
                ),
            )
        }
        val tasks = List(100) { i ->
            BotTask(
                id = "t$i",
                botId = "b1",
                kind = "run",
                title = "task $i",
                createdAt = "2026-12-27T10:%02d:00Z".format(i % 60),
            )
        }
        var totalGrouped = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(20) {
                val plan = groupTimelineOverlays(
                    entries = entries,
                    tasks = tasks,
                    approvals = emptyList(),
                    questions = emptyList(),
                    secrets = emptyList(),
                )
                totalGrouped = plan.byRowIndex[0]?.size ?: 0
            }
        }
        assertEquals(100, totalGrouped)
        // Equivalence: mixed timestamps (before window, inside window, after window, invalid timestamp).
        val mixedTasks = listOf(
            BotTask(id = "before", botId = "b1", kind = "run", title = "b", createdAt = "2026-12-27T00:00:00Z"),
            BotTask(id = "mid", botId = "b1", kind = "run", title = "m", createdAt = "2026-12-28T12:00:05Z"),
            BotTask(id = "after", botId = "b1", kind = "run", title = "a", createdAt = "2026-12-28T15:00:00Z"),
            BotTask(id = "bad", botId = "b1", kind = "run", title = "x", createdAt = "not-a-timestamp"),
        )
        val mixedPlan = groupTimelineOverlays(
            entries = entries,
            tasks = mixedTasks,
            approvals = emptyList(),
            questions = emptyList(),
            secrets = emptyList(),
        )
        assertEquals(1, mixedPlan.byRowIndex[0]?.size)
        assertTrue((mixedPlan.byRowIndex[6]?.size ?: 0) == 1)
        assertEquals(2, mixedPlan.trailing.size)
        println("PERF_20261228B group_overlays_500x100_x20=%.2fms".format(ms))
    }
}
