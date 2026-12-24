package ai.pebble.android

import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.recentToolsForTurn
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound21BenchmarkTest {

    @Test
    fun benchmarkSyntaxHighlightBlockCacheHit() {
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
        """.trimIndent().repeat(16)
        val palette = PebblePalette.of(false)
        repeat(200) { SyntaxHighlighter.highlight(code, "kotlin", palette) }
        val iters = 20_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += SyntaxHighlighter.highlight(code, "kotlin", palette).length
            }
        }
        println("[R21 Bench] SyntaxHighlighter.highlight cache hit (${code.length} chars x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkSyntaxHighlightLineCacheHit() {
        val line = "    val result = repo.fetchItem(index)?.takeIf { it.startsWith(prefix) } ?: return emptyList()"
        val palette = PebblePalette.of(true)
        repeat(1_000) { SyntaxHighlighter.highlightLine(line, "kotlin", palette) }
        val iters = 100_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += SyntaxHighlighter.highlightLine(line, "kotlin", palette).length
            }
        }
        println("[R21 Bench] SyntaxHighlighter.highlightLine cache hit (${line.length} chars x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkRecentToolsForTurnSorted200Steps() {
        val toolsPool = listOf("read_file", "grep_search", "edit_file", "run_command_with_very_long_name_exceeding_32_chars", "git_status", "build_app")
        val steps = (1..200).map { i ->
            LiveTurnStep(
                seq = i.toLong(),
                kind = "tool",
                tool = toolsPool[i % toolsPool.size],
                createdAt = 1_700_000_000_000L + i * 100L,
            )
        }
        val turn = LiveTurn(
            turnId = "t1",
            steps = steps,
            lastTool = "git_diff",
        )
        val expected = listOf(
            "read_file",
            "grep_search",
            "edit_file",
            "git_diff",
            "bash",
        )
        assertEquals(expected, recentToolsForTurn(turn, "bash"))
        assertEquals(
            listOf("git_status", "build_app", "read_file", "grep_search", "edit_file"),
            recentToolsForTurn(LiveTurn(turnId = "t2", steps = steps, lastTool = null), null),
        )
        // Unsorted fallback correctness check
        val unsorted = LiveTurn(
            turnId = "t3",
            steps = listOf(
                LiveTurnStep(seq = 3, kind = "tool", tool = "c"),
                LiveTurnStep(seq = 1, kind = "tool", tool = "a"),
                LiveTurnStep(seq = 2, kind = "tool", tool = "b"),
                LiveTurnStep(seq = 2, kind = "tool", tool = "b"),
            ),
            lastTool = "d",
        )
        assertEquals(listOf("a", "b", "c", "d"), recentToolsForTurn(unsorted, null))

        repeat(2_000) { recentToolsForTurn(turn, "bash") }
        val iters = 50_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += recentToolsForTurn(turn, "bash").size
            }
        }
        println("[R21 Bench] recentToolsForTurn (200 sorted steps x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }
}
