package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.ui.chat.orderMessagesForDisplay
import ai.pebble.android.ui.chat.readLatexArg
import ai.pebble.android.ui.chat.renderMathAnnotated
import ai.pebble.android.ui.chat.splitTopLevelFracs
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228fBenchmarkTest {
    private val darkPalette = PebblePalette.of(dark = true)

    private fun medianMs(warmup: Int = 3, runs: Int = 7, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun syntaxHighlighterYamlConfigValues() {
        val yaml = buildString {
            repeat(120) { i ->
                append("key_").append(i).append(": ")
                when (i % 6) {
                    0 -> append("true")
                    1 -> append("false")
                    2 -> append("null")
                    3 -> append("plain_value_").append(i)
                    4 -> append("yes # comment")
                    else -> append("42")
                }
                append('\n')
            }
        }
        var sink = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(40) {
                SyntaxHighlighter.clearCache()
                val res = SyntaxHighlighter.highlight(yaml, "yaml", darkPalette)
                sink += res.spanStyles.size
            }
        }
        assertTrue(sink > 0)
        // Verify keyword highlighting correctness (including '~', yes, no, true, false, null).
        val check = SyntaxHighlighter.highlight("a: true\nb: false\nc: null\nd: ~\ne: yes\nf: no\ng: other\n", "yaml", darkPalette)
        assertTrue(check.spanStyles.size >= 6)
        println("PERF_20261228F yaml_highlight_x40=%.2fms (sink=%d)".format(ms, sink))
    }

    @Test
    fun mathAnnotatedAndSplitFracs() {
        val expr = buildString {
            repeat(40) { i ->
                if (i > 0) append(" + ")
                append("\\frac{a_").append(i).append("^{2} + \\text{x}}{b_").append(i).append(" + \\sqrt[3]{c}}")
                append(" + \\frac{p}{q}")
                append(" + \\hat{v}_").append(i)
            }
        }
        var sink = 0
        val msRender = medianMs(warmup = 3, runs = 7) {
            repeat(20) {
                val res = renderMathAnnotated(expr, darkPalette.text, useCache = false)
                sink += res.spanStyles.size
            }
        }
        var segSink = 0
        val msSplit = medianMs(warmup = 3, runs = 7) {
            repeat(200) {
                val segs = splitTopLevelFracs(expr)
                segSink += segs.size
            }
        }
        assertTrue(sink > 0)
        assertTrue(segSink > 0)
        // Verify readLatexArg handles backslash commands and braces correctly.
        assertEquals("\\alpha" to 6, readLatexArg("\\alpha+b", 0))
        assertEquals("a+b" to 5, readLatexArg("{a+b}c", 0))
        assertEquals("x" to 1, readLatexArg("xy", 0))
        assertEquals("\\Gamma" to 6, readLatexArg("\\Gamma_0", 0))
        println("PERF_20261228F math_render_x20=%.2fms math_split_fracs_x200=%.2fms".format(msRender, msSplit))
    }

    @Test
    fun orderMessagesForDisplayWithShiftedAgentReplies() {
        val messages = ArrayList<ChatMessage>(600)
        for (i in 0 until 200) {
            val turn = i + 1
            messages.add(ChatMessage(id = "u_$i", role = "user", turn = turn, sessionId = "s1", text = "Q$i"))
            messages.add(ChatMessage(id = "a_$i", role = "assistant", turn = turn, sessionId = "s1", text = "A$i"))
        }
        for (i in 0 until 200) {
            val turn = i + 1
            messages.add(ChatMessage(id = "r_$i", role = "agent_reply", turn = turn, sessionId = "s1", text = "R$i", tools = listOf("read_file")))
        }
        val interleaved = listOf(
            ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1),
            ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1),
            ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 1),
            ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2),
            ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2),
            ChatMessage(id = "r2", role = "agent_reply", sessionId = "s1", turn = 2),
        )
        assertEquals(listOf("u1", "r1", "a1", "u2", "r2", "a2"), orderMessagesForDisplay(interleaved).map { it.id })

        val shifted = listOf(
            ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1),
            ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1),
            ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2),
            ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 1),
        )
        assertEquals(listOf("u1", "r1", "a1", "u2"), orderMessagesForDisplay(shifted).map { it.id })

        var sink = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(50) {
                sink += orderMessagesForDisplay(messages).size
            }
        }
        assertTrue(sink > 0)
        println("PERF_20261228F order_messages_shifted_x50=%.2fms (sink=%d)".format(ms, sink))
    }
}
