package ai.pebble.android

import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.renderMathAnnotated
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261227cBenchmarkTest {
    private fun medianMs(warmup: Int = 1, runs: Int = 3, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun inlineUnclosedLinkParensStayLinear() {
        val pal = PebblePalette.of(false)
        val input = "[a](b ".repeat(2_000) + "tail"
        var outLen = 0
        val ms = medianMs {
            outLen = buildInlineMarkdown(input, pal, pal.text, useCache = false, alreadySanitized = true).text.length
        }
        assertEquals(input.length, outLen)
        // Equivalence: valid link after newline still links; nested valid link on same line with ')' still links
        val mixed = "[bad](open\n[ok](https://example.com) done"
        val mixedOut = buildInlineMarkdown(mixed, pal, pal.text, useCache = false, alreadySanitized = true)
        assertTrue(mixedOut.getLinkAnnotations(0, mixedOut.length).isNotEmpty())
        val nested = "[bad]((x) [ok](https://example.com)"
        val nestedOut = buildInlineMarkdown(nested, pal, pal.text, useCache = false, alreadySanitized = true)
        assertTrue(nestedOut.getLinkAnnotations(0, nestedOut.length).isNotEmpty())
        println("PERF_20261227C inline_unclosed_link_paren_2k=%.2fms".format(ms))
    }

    @Test
    fun inlineUnclosedImageParensStayLinear() {
        val pal = PebblePalette.of(false)
        val input = "![alt](url ".repeat(2_000) + "tail"
        var outLen = 0
        val ms = medianMs {
            outLen = buildInlineMarkdown(input, pal, pal.text, useCache = false, alreadySanitized = true).text.length
        }
        assertEquals(input.length, outLen)
        val mixed = "![bad](open\n![ok](https://example.com/a.png)"
        val mixedOut = buildInlineMarkdown(mixed, pal, pal.text, useCache = false, alreadySanitized = true)
        assertTrue(mixedOut.getLinkAnnotations(0, mixedOut.length).isNotEmpty())
        println("PERF_20261227C inline_unclosed_image_paren_2k=%.2fms".format(ms))
    }

    @Test
    fun mathUnclosedSqrtBracketStaysLinear() {
        val pal = PebblePalette.of(false)
        val input = "\\sqrt[n{x} ".repeat(2_000)
        var outLen = 0
        val ms = medianMs {
            outLen = renderMathAnnotated(input, pal.text, useCache = false).text.length
        }
        assertTrue(outLen > 0)
        // Equivalence: closed \sqrt[3]{8} still renders degree and radical
        val closed = renderMathAnnotated("\\sqrt[3]{8}", pal.text, useCache = false)
        assertTrue(closed.text.contains("3"))
        assertTrue(closed.text.contains("√(8)"))
        println("PERF_20261227C math_unclosed_sqrt_bracket_2k=%.2fms".format(ms))
    }
}
