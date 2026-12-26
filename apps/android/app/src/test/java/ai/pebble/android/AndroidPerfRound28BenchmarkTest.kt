package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.buildLiveTurnStaticTimeline
import ai.pebble.android.data.formatToolChipLabel
import ai.pebble.android.data.resolveLiveTurnTimeline
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildTimelineEntries
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound28BenchmarkTest {

    @Test
    fun streamingMarkdownWithAngleBracketsInTail() {
        val prefix = buildString {
            repeat(60) { i ->
                append("## Section ").append(i).append("\n\n")
                append("This is a paragraph with some normal prose, `inline_code_").append(i)
                append("`, and **bold text** for streaming benchmark.\n\n")
            }
        }
        val chunks = (1..80).map { i ->
            prefix + "Final tail check: if (a < b && c > $i) { val x: List<String> = emptyList() } token_$i"
        }

        MarkdownParser.clearCache()
        val first = MarkdownParser.parse(chunks[0], useCache = false)
        assertTrue(first.isNotEmpty())

        repeat(4) {
            for (c in chunks) MarkdownParser.parse(c, useCache = false)
        }

        val ns = measureNanoTime {
            repeat(4) {
                for (c in chunks) MarkdownParser.parse(c, useCache = false)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND28_STREAM_MD_ANGLE_BRACKETS ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun markdownBlockParseManyParagraphsNoTables() {
        val doc = buildString {
            repeat(120) { i ->
                append("Paragraph ").append(i)
                append(" contains plain words and punctuation without any markdown table pipes at all.\n")
                append("Second line of paragraph ").append(i).append(" continues the thought.\n\n")
            }
        }
        MarkdownParser.clearCache()
        val blocks = MarkdownParser.parse(doc, useCache = false)
        assertEquals(120, blocks.size)

        repeat(8) {
            MarkdownParser.clearCache()
            MarkdownParser.parse(doc, useCache = false)
        }
        val ns = measureNanoTime {
            repeat(40) {
                MarkdownParser.clearCache()
                MarkdownParser.parse(doc, useCache = false)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND28_MD_PARAS_NO_TABLES ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun toolChipLabelFormattingRepeatedCalls() {
        val labels = listOf(
            "file /Users/dev/project/apps/android/app/src/main/java/ai/pebble/android/ui/chat/LiveTurnCard.kt ×4",
            "run_command cd /tmp && go test ./... 2>&1 | tail -n 20",
            "  grep_search   MarkdownParser  /Users/dev/project/apps/android/app/src/main/java  ×2  ",
            "/Users/dev/project/internal/hub/server.go",
            "read_file /Users/dev/very/long/directory/name/that/exceeds/limits/file.kt",
        )
        assertEquals("chat/LiveTurnCard.kt ×4", formatToolChipLabel(labels[0]))
        assertEquals("run_command cd /tmp", formatToolChipLabel(labels[1]))

        repeat(100) {
            for (l in labels) formatToolChipLabel(l)
        }
        val ns = measureNanoTime {
            repeat(50_000) {
                for (l in labels) formatToolChipLabel(l)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND28_TOOL_CHIP_LABEL ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun buildTimelineEntries500MessagesNoAgentReply() {
        val messages = (0 until 500).map { i ->
            ChatMessage(
                id = "m_$i",
                role = if (i % 2 == 0) "user" else "assistant",
                text = "Message content number $i",
                createdAt = "2026-12-27T00:%02d:%02dZ".format((i / 60) % 60, i % 60),
                turn = i / 2 + 1,
                sessionId = "s1",
            )
        }
        val entries = buildTimelineEntries(messages, showContextStats = false)
        assertEquals(500, entries.size)

        repeat(10) { buildTimelineEntries(messages, showContextStats = false) }
        val ns = measureNanoTime {
            repeat(200) { buildTimelineEntries(messages, showContextStats = false) }
        }
        val ms = ns / 1_000_000.0
        println("ROUND28_TIMELINE_500_MSGS ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun resolveLiveTurnTimelineBenchmark() {
        val steps = (1..20).map { i ->
            LiveTurnStep(seq = i.toLong(), kind = "tool", tool = "read_file /repo/file_$i.kt", createdAt = 1000L + i, order = i.toLong())
        }
        val live = LiveTurn(
            turnId = "t1",
            steps = steps,
            segments = emptyList(),
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "",
            startedAt = 1000L,
        )
        val staticTimeline = buildLiveTurnStaticTimeline(live)
        assertTrue(staticTimeline.items.isNotEmpty())

        repeat(1000) {
            resolveLiveTurnTimeline(staticTimeline, "", "fallback streaming text")
        }
        val ns = measureNanoTime {
            repeat(200_000) {
                resolveLiveTurnTimeline(staticTimeline, "", "fallback streaming text")
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND28_RESOLVE_LIVE_TIMELINE ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }
}
