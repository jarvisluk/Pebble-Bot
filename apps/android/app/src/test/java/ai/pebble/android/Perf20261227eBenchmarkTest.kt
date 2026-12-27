package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261227eBenchmarkTest {
    private fun medianMs(warmup: Int = 2, runs: Int = 5, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun sanitizeHtmlUnclosedUnsafeTagWithoutGtStaysLinear() {
        val input = "<script ".repeat(4_000) + "safe"
        var out = ""
        val ms = medianMs {
            out = MarkdownParser.sanitizeHtml(input)
        }
        // Without any '>', no unsafe HTML tag can be closed/stripped; output is identical to input.
        assertEquals(input, out)
        // Equivalence: existing behavior preserved when a later '>' exists vs no '>'
        val mixed = "<script src=x<style>bad()</style>ok"
        assertEquals("bad()ok", MarkdownParser.sanitizeHtml(mixed))
        val unclosedPrefix = "hello <script src=x no gt here"
        assertEquals(unclosedPrefix, MarkdownParser.sanitizeHtml(unclosedPrefix))
        println("PERF_20261227E sanitize_unclosed_no_gt_4k=%.2fms".format(ms))
    }

    @Test
    fun inlineMarkdownUnclosedBacktickRunsStayLinear() {
        val palette = PebblePalette.of(dark = false)
        // Case A: single long unclosed backtick run (triggers findCharRun for N, N-1, ..., 1)
        val longBackticks = "`".repeat(2_500) + " plain"
        val msLong = medianMs(warmup = 1, runs = 3) {
            buildInlineMarkdown(longBackticks, palette, Color.Black, useCache = false)
        }
        // Case B: unclosed backticks inside an unclosed '*' emphasis scan (findClosingDelim)
        val starBackticks = "* " + "`".repeat(2_500) + " plain"
        val msStar = medianMs(warmup = 1, runs = 3) {
            buildInlineMarkdown(starBackticks, palette, Color.Black, useCache = false)
        }
        // Case C: escalating unclosed backtick runs of length 3..120 (not cached in 1/2-bit mask)
        val escalating = buildString {
            for (k in 3..120) {
                repeat(k) { append('`') }
                append(' ')
            }
            append("end")
        }
        val msEsc = medianMs(warmup = 1, runs = 3) {
            buildInlineMarkdown(escalating, palette, Color.Black, useCache = false)
        }
        // Equivalence checks: properly matched backtick spans still render cleanly
        val matched = buildInlineMarkdown("`code` and ``a `b` c`` and ```x```", palette, Color.Black, useCache = false)
        assertTrue(matched.text.contains("code"))
        assertTrue(matched.text.contains("a `b` c"))
        assertTrue(matched.text.contains("x"))
        val partialNested = buildInlineMarkdown("```` foo `` bar", palette, Color.Black, useCache = false)
        assertTrue(partialNested.text.contains("foo"))
        assertTrue(partialNested.text.contains("bar"))
        val matchedStarWithCode = buildInlineMarkdown("*hello `x` world*", palette, Color.Black, useCache = false)
        assertTrue(matchedStarWithCode.text.contains("hello"))
        assertTrue(matchedStarWithCode.text.contains("x"))
        assertTrue(matchedStarWithCode.text.contains("world"))
        println("PERF_20261227E inline_long_backticks_2500=%.2fms star_backticks_2500=%.2fms escalating_3_120=%.2fms".format(msLong, msStar, msEsc))
    }

    @Test
    fun syntaxHighlighterFindMatchRangesAsciiFastPath() {
        val line = "    val result = computeValue(alpha, beta, gamma) // ComputeValue helper\n"
        val code = line.repeat(2_000) // ~148 KB
        var count = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(10) {
                count = SyntaxHighlighter.findMatchRanges(code, "ComputeValue").size
            }
        }
        assertEquals(4_000, count)
        // Equivalence checks: non-overlapping, case-insensitive, maxMatches, Unicode
        assertEquals(listOf(0..1, 2..3), SyntaxHighlighter.findMatchRanges("aaaa", "AA"))
        assertEquals(listOf(0..1), SyntaxHighlighter.findMatchRanges("aaaa", "AA", maxMatches = 1))
        assertEquals(listOf(1..3), SyntaxHighlighter.findMatchRanges("xAbCy", "abc"))
        assertEquals(listOf(0..1), SyntaxHighlighter.findMatchRanges("Äötest", "äÖ"))
        assertEquals(emptyList<IntRange>(), SyntaxHighlighter.findMatchRanges("abc", ""))
        assertEquals(emptyList<IntRange>(), SyntaxHighlighter.findMatchRanges("a", "abc"))
        println("PERF_20261227E syntax_find_matches_148k_x10=%.2fms".format(ms))
    }
}
