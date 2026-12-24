package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.aggregateToolChips
import ai.pebble.android.data.formatToolChipLabel
import ai.pebble.android.data.sanitizeCachedBots
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.buildTimelineEntries
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound19BenchmarkTest {

    @Test
    fun benchmarkBuildTimelineEntriesWithManyAgentReplies() {
        val messages = ArrayList<ChatMessage>(600)
        for (i in 0 until 200) {
            messages.add(
                ChatMessage(
                    id = "ar_$i",
                    role = "agent_reply",
                    turn = i + 1,
                    sessionId = "s1",
                    text = "Tool step $i",
                    tools = listOf("read_file", "grep"),
                    createdAt = "2026-12-24T10:00:00Z",
                ),
            )
            // Follow with internal messages so forward scan has to walk through them
            repeat(2) { k ->
                messages.add(
                    ChatMessage(
                        id = "int_${i}_$k",
                        role = "internal",
                        turn = i + 1,
                        sessionId = "s1",
                        text = "internal",
                        createdAt = "2026-12-24T10:00:01Z",
                    ),
                )
            }
        }
        // Warmup
        repeat(50) { buildTimelineEntries(messages, showContextStats = false) }
        val iters = 300
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += buildTimelineEntries(messages, showContextStats = false).size
            }
        }
        println("[R19 Bench] buildTimelineEntries (600 msgs, 200 agent_reply x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkToolChipLabelAndAggregate() {
        val paths = listOf(
            "/Users/zippy/codespace/bot-hub/apps/android/app/src/main/java/ai/pebble/android/ui/chat/ChatMessageList.kt",
            "file /Users/zippy/codespace/bot-hub/internal/hub/server.go",
            "C:\\Users\\dev\\project\\src\\components\\Button.tsx ×3",
            "src/./foo/../bar/baz/qux.kt",
            "ls -la && echo done",
            "read_file",
            "/a/b/",
            "/",
            "///./..///",
        )
        val steps = (1..40).map { i ->
            LiveTurnStep(
                seq = i.toLong(),
                kind = "tool",
                tool = paths[i % paths.size],
                createdAt = 1_700_000_000_000L + i,
            )
        }
        // Verify basic output stability
        assertEquals("chat/ChatMessageList.kt", formatToolChipLabel(paths[0]))
        assertEquals("hub/server.go", formatToolChipLabel(paths[1]))
        assertEquals("components/Button.tsx ×3", formatToolChipLabel(paths[2]))
        assertEquals("baz/qux.kt", formatToolChipLabel(paths[3]))
        assertEquals("ls -la", formatToolChipLabel(paths[4]))
        assertEquals("read_file", formatToolChipLabel(paths[5]))
        assertEquals("a/b", formatToolChipLabel(paths[6]))
        assertEquals("/", formatToolChipLabel(paths[7]))

        repeat(2_000) {
            for (p in paths) formatToolChipLabel(p)
            aggregateToolChips(steps)
        }
        val iters = 50_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                for (p in paths) sink += formatToolChipLabel(p).length
                sink += aggregateToolChips(steps).size
            }
        }
        println("[R19 Bench] formatToolChipLabel + aggregateToolChips ($iters iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkSyntaxHighlightBlock() {
        val code = """
            package ai.pebble.android.data
            import kotlinx.coroutines.Dispatchers
            class ExampleService(private val repo: Repo) {
                suspend fun loadItems(count: Int, prefix: String): List<String> {
                    val out = ArrayList<String>(count)
                    for (i in 0 until count) {
                        val value = repo.fetchItem(i)
                        if (value != null && value.startsWith(prefix)) {
                            out.add(value)
                        }
                    }
                    return out
                }
            }
        """.trimIndent().repeat(4)
        val lightPalette = PebblePalette.of(false)
        repeat(200) { SyntaxHighlighter.highlight(code, "kotlin", lightPalette) }
        val iters = 3_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += SyntaxHighlighter.highlight(code, "kotlin", lightPalette).length
            }
        }
        println("[R19 Bench] SyntaxHighlighter.highlight (${code.length} chars x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkSanitizeCachedBotsIdle() {
        val bots = (1..50).map { i -> BotStatus(id = "bot_$i", name = "Bot $i", busy = false, compacting = false, queued = 0) }
        repeat(5_000) { sanitizeCachedBots(bots) }
        val iters = 100_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += sanitizeCachedBots(bots).size
            }
        }
        println("[R19 Bench] sanitizeCachedBots (50 idle bots x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkBuildInlineMarkdownNoCache() {
        val paragraph = "Here is a **bold** summary of the `PebbleStore` optimization covering *streaming*, " +
            "[documentation](https://example.com/docs), and ~~deprecated~~ paths across 120Hz updates. " +
            "All existing tests pass with zero visual changes and identical output formatting for every block."
        val lightPalette = PebblePalette.of(false)
        repeat(500) {
            buildInlineMarkdown(paragraph, lightPalette, Color.Black, useCache = false, alreadySanitized = true)
        }
        val iters = 15_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += buildInlineMarkdown(paragraph, lightPalette, Color.Black, useCache = false, alreadySanitized = true).length
            }
        }
        println("[R19 Bench] buildInlineMarkdown uncached ($iters iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }
}
