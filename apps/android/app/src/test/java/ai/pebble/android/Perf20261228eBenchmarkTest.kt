package ai.pebble.android

import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.clearInlineMarkdownCache
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228eBenchmarkTest {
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
    fun inlineMarkdownRepeatedOpenBracketsBeforeSingleClose() {
        val text = buildString {
            repeat(600) { i ->
                append("[item_").append(i).append(" ")
            }
            append("tail]")
        }
        clearInlineMarkdownCache()
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(15) {
                val res = buildInlineMarkdown(text, darkPalette, darkPalette.text, useCache = false)
                len = res.length
            }
        }
        assertEquals(text.length, len)

        // Ensure valid markdown links and images still render properly.
        val valid = buildInlineMarkdown("see [docs](https://example.com) and ![img](https://example.com/a.png)", darkPalette, darkPalette.text, useCache = false)
        assertTrue(valid.text.contains("docs"))
        assertTrue(valid.text.contains("img"))
        println("PERF_20261228E inline_md_repeated_brackets_x15=%.2fms".format(ms))
    }

    @Test
    fun inlineMarkdownRepeatedOpenAnglesBeforeDistantClose() {
        val text = buildString {
            repeat(400) { i ->
                append("<tag_").append(i).append(" ")
            }
            append("distant plain text ".repeat(120))
            append(">")
        }
        clearInlineMarkdownCache()
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(15) {
                val res = buildInlineMarkdown(text, darkPalette, darkPalette.text, useCache = false)
                len = res.length
            }
        }
        assertEquals(text.length, len)

        // Ensure valid inline tags and autolinks still render correctly.
        val valid = buildInlineMarkdown("hi <b>bold</b> <https://example.com>", darkPalette, darkPalette.text, useCache = false)
        assertTrue(valid.text.contains("bold"))
        assertTrue(valid.text.contains("https://example.com"))
        println("PERF_20261228E inline_md_distant_gt_x15=%.2fms".format(ms))
    }

    @Test
    fun inlineMarkdownRepeatedInlineMathBeforeNewlineAndDistantClose() {
        val text = buildString {
            repeat(400) { i ->
                append("\\(x_").append(i).append(" ")
            }
            append("\n")
            append("plain text line after newline ".repeat(200))
            append("\\)")
        }
        clearInlineMarkdownCache()
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(15) {
                val res = buildInlineMarkdown(text, darkPalette, darkPalette.text, useCache = false)
                len = res.length
            }
        }
        assertTrue(len > 5000)

        // Ensure valid single-line inline math still renders correctly.
        val valid = buildInlineMarkdown("Euler: \\(e^{i\\pi}+1=0\\) done", darkPalette, darkPalette.text, useCache = false)
        assertTrue(valid.text.contains("π"))
        println("PERF_20261228E inline_md_math_across_nl_x15=%.2fms".format(ms))
    }
}
