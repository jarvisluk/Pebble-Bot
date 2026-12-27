package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.extractSafeAnchorHref
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228aBenchmarkTest {
    private fun medianMs(warmup: Int = 2, runs: Int = 5, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun findMatchingParenRepeatedUnclosedStaysLinear() {
        val palette = PebblePalette.of(dark = false)
        // Each "[a]((x) " has an unclosed outer '(' AND a ')' so naive sawClose=true skips noCloseParenBefore.
        val input = "[a]((x) ".repeat(1_500) + "end"
        var outLen = 0
        val ms = medianMs(warmup = 1, runs = 5) {
            outLen = buildInlineMarkdown(input, palette, Color.Black, useCache = false).text.length
        }
        assertEquals(input.length, outLen)
        // Equivalence: later valid link after unclosed paren still renders as link.
        val mixed = "[a]((x) [b](https://example.com)"
        val mixedOut = buildInlineMarkdown(mixed, palette, Color.Black, useCache = false)
        assertTrue(mixedOut.getLinkAnnotations(0, mixedOut.length).isNotEmpty())
        assertTrue(mixedOut.text.contains("b"))
        // Equivalence: nested parens in valid link still match.
        val nested = "[wiki](https://en.wikipedia.org/wiki/Foo_(bar))"
        val nestedOut = buildInlineMarkdown(nested, palette, Color.Black, useCache = false)
        assertEquals(1, nestedOut.getLinkAnnotations(0, nestedOut.length).size)
        println("PERF_20261228A inline_unclosed_paren_1500=%.2fms".format(ms))
    }

    @Test
    fun extractSafeAnchorHrefBoundedAtGt() {
        // Tag with href=" that has no closing quote before '>', followed by a huge tail without quotes.
        val tag = "<a href=\"" + "x ".repeat(150) + ">"
        val input = tag + "plain text ".repeat(15_000)
        val gtIdx = tag.length - 1
        var res: String? = "init"
        val ms = medianMs(warmup = 2, runs = 5) {
            repeat(500) {
                res = extractSafeAnchorHref(input, 0, gtIdx)
            }
        }
        assertNull(res)
        // Equivalence: valid href before gtIdx still extracts cleanly.
        val valid = "<a class=\"x\" href=\"https://example.com/a\">ok</a>"
        assertEquals("https://example.com/a", extractSafeAnchorHref(valid, 0, valid.indexOf('>')))
        println("PERF_20261228A anchor_href_unclosed_x500=%.2fms".format(ms))
    }

    @Test
    fun indexOfTagIgnoreCaseIntrinsicScan() {
        val body = "plain markdown paragraph with ordinary text and numbers 12345. ".repeat(2_000) + "</DETAILS>"
        var idx = -1
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(50) {
                idx = MarkdownParser.indexOfTagIgnoreCase(body, "</details>", 0, body.length)
            }
        }
        assertEquals(body.length - 10, idx)
        // Equivalence: boundary checks and case-insensitivity.
        assertEquals(-1, MarkdownParser.indexOfTagIgnoreCase(body, "</details>", 0, body.length - 1))
        assertEquals(4, MarkdownParser.indexOfTagIgnoreCase("abc <Summary>x</SUMMARY>", "<summary>", 0, 24))
        assertEquals(-1, MarkdownParser.indexOfTagIgnoreCase("abc", "<summary>", 0, 3))
        println("PERF_20261228A index_of_tag_126k_x50=%.2fms".format(ms))
    }
}
