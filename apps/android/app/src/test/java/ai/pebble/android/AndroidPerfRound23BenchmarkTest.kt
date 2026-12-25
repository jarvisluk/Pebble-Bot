package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PendingQuestion
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.formatToolSummary
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.groupTimelineOverlays
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import kotlin.system.measureNanoTime

class AndroidPerfRound23BenchmarkTest {

    private val baseInstant = Instant.parse("2026-12-25T00:00:00Z")

    private fun buildEntries(count: Int): List<TimelineEntry> = List(count) { idx ->
        val ts = baseInstant.plusSeconds(idx * 30L).toString()
        TimelineEntry.Message(
            msg = ChatMessage(
                id = "m$idx",
                role = if (idx % 2 == 0) "user" else "assistant",
                text = "Message $idx",
                createdAt = ts,
            )
        )
    }

    private fun buildTranslator(): (String, Map<String, Any>) -> String = { key, params ->
        val count = params["count"]
        if (count != null) "$key:$count" else key
    }

    @Test
    fun groupTimelineOverlaysPreservesPlacementAndOrder() {
        val entries = buildEntries(20)
        val emptyPlan = groupTimelineOverlays(entries, emptyList(), emptyList(), emptyList(), emptyList())
        assertTrue(emptyPlan.byRowIndex.isEmpty())
        assertTrue(emptyPlan.trailing.isEmpty())

        val tasks = listOf(
            BotTask(id = "t1", botId = "b1", kind = "task", createdAt = baseInstant.plusSeconds(100).toString()),
            BotTask(id = "t2", botId = "b1", kind = "task", createdAt = baseInstant.plusSeconds(9999).toString()),
        )
        val approvals = listOf(
            PendingApproval(id = "a1", botId = "b1", toolName = "bash", createdAt = baseInstant.plusSeconds(95).toString()),
        )
        val questions = listOf(
            PendingQuestion(id = "q1", botId = "b1", createdAt = baseInstant.plusSeconds(98).toString()),
        )
        val secrets = listOf(
            PendingSecretRequest(id = "s1", botId = "b1", label = "API key", createdAt = baseInstant.plusSeconds(9990).toString()),
        )

        val plan = groupTimelineOverlays(entries, tasks, approvals, questions, secrets)
        // entries[3] = 90s, entries[4] = 120s -> slot 4
        assertEquals(listOf("apr_a1", "q_q1", "live_task_t1"), plan.byRowIndex[4]?.map { it.key })
        assertEquals(listOf("sec_s1", "live_task_t2"), plan.trailing.map { it.key })
    }

    @Test
    fun formatToolSummaryPreservesCountsAndCategories() {
        val t = buildTranslator()
        val chips = listOf("read_file ×3", "edit_file ×2", "run_command ×4", "grep_search ×1", "custom_tool ×2")
        val summary = formatToolSummary(chips, t)
        assertEquals(
            "ToolSummaryRead:3toolSummaryListSep" +
                "toolSummaryEdit:2toolSummaryListSep" +
                "toolSummaryRun:4toolSummaryListSep" +
                "toolSummarySearchOnetoolSummaryListSep" +
                "toolSummaryOther:2",
            summary,
        )
    }

    @Test
    fun benchmarkGroupTimelineOverlaysAndFormatToolSummary() {
        val entries = buildEntries(200)
        val tasks = List(4) { i ->
            BotTask(id = "t$i", botId = "b1", kind = "task", createdAt = baseInstant.plusSeconds(i * 1200L + 15L).toString())
        }
        val approvals = List(4) { i ->
            PendingApproval(id = "a$i", botId = "b1", toolName = "bash", createdAt = baseInstant.plusSeconds(i * 1200L + 20L).toString())
        }
        val questions = List(4) { i ->
            PendingQuestion(id = "q$i", botId = "b1", createdAt = baseInstant.plusSeconds(i * 1200L + 25L).toString())
        }
        val secrets = List(4) { i ->
            PendingSecretRequest(id = "s$i", botId = "b1", label = "API key", createdAt = baseInstant.plusSeconds(6000L + i * 10L).toString())
        }
        val chips = listOf(
            "read_file ×12",
            "view_file ×5",
            "edit_file ×3",
            "run_command ×7",
            "grep_search ×4",
            "custom_mcp__foo ×2",
            " read_file × 2 ",
        )
        val t = buildTranslator()

        // Warmup
        repeat(200) {
            groupTimelineOverlays(entries, emptyList(), emptyList(), emptyList(), emptyList())
            groupTimelineOverlays(entries, tasks, approvals, questions, secrets)
            formatToolSummary(chips, t)
        }

        val emptyIters = 100_000
        var emptySink = 0
        val emptyNs = measureNanoTime {
            repeat(emptyIters) {
                val p = groupTimelineOverlays(entries, emptyList(), emptyList(), emptyList(), emptyList())
                emptySink += p.trailing.size + p.byRowIndex.size
            }
        }

        val nonEmptyIters = 5_000
        var nonEmptySink = 0
        val nonEmptyNs = measureNanoTime {
            repeat(nonEmptyIters) {
                val p = groupTimelineOverlays(entries, tasks, approvals, questions, secrets)
                nonEmptySink += p.trailing.size + p.byRowIndex.size
            }
        }

        val summaryIters = 50_000
        var summarySink = 0
        val summaryNs = measureNanoTime {
            repeat(summaryIters) {
                summarySink += formatToolSummary(chips, t).length
            }
        }

        assertEquals(0, emptySink)
        assertTrue(nonEmptySink > 0)
        assertTrue(summarySink > 0)
        println(
            "[R23 Bench] groupTimelineOverlays(empty x$emptyIters)=${"%.3f".format(emptyNs / 1_000_000.0)}ms, " +
                "groupTimelineOverlays(16 overlays x 200 entries x$nonEmptyIters)=${"%.3f".format(nonEmptyNs / 1_000_000.0)}ms, " +
                "formatToolSummary(7 chips x$summaryIters)=${"%.3f".format(summaryNs / 1_000_000.0)}ms " +
                "(sinks=$emptySink/$nonEmptySink/$summarySink)"
        )
    }
}
