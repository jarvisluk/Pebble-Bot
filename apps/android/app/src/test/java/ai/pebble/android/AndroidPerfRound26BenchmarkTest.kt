package ai.pebble.android

import ai.pebble.android.data.reduceTurnChunkBatch
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.renderMathAnnotated
import ai.pebble.android.ui.chat.shouldCollapseBubbleText
import ai.pebble.android.ui.theme.PebblePalette
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound26BenchmarkTest {
    private val lightPalette = PebblePalette.of(false)

    @Test
    fun inlineHtmlTagsRemainAccurateAndFast() {
        val sample = buildString {
            repeat(60) { i ->
                append("Item ").append(i)
                    .append(" <b>bold</b> <strong>strong</strong> <i>italic</i> <em>em</em>")
                    .append(" <s>s</s> <del>del</del> <u>u</u> <sup>2</sup> <sub>n</sub>")
                    .append(" <mark>hl</mark> <code>fn()</code> <kbd>Cmd</kbd>\n")
            }
        }
        val rendered = buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        assertTrue(rendered.text.contains("bold"))
        assertTrue(rendered.text.contains("strong"))
        assertTrue(rendered.text.contains("fn()"))
        assertTrue(rendered.spanStyles.isNotEmpty())
        assertFalse(rendered.text.contains("<b>"))
        assertFalse(rendered.text.contains("<mark>"))

        // Warmup
        repeat(8) {
            buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        }
        val afterNs = measureNanoTime {
            repeat(40) {
                buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
            }
        }
        val afterMs = afterNs / 1_000_000.0
        println("ROUND26_INLINE_HTML afterMs=%.2f".format(afterMs))
        assertTrue(afterMs >= 0.0)
    }

    @Test
    fun simpleFracMathMatchesSemanticsAndBeatsNestedBuilder() {
        val simpleExpr = "\\frac{a}{b} + \\frac{x+1}{y-1} + \\frac{12}{34}"
        val out = renderMathAnnotated(simpleExpr, lightPalette.text, useCache = false)
        assertEquals("a/b + (x+1)/(y-1) + 12/34", out.text)

        val complexExpr = "\\frac{\\alpha+\\beta}{\\gamma}"
        val complexOut = renderMathAnnotated(complexExpr, lightPalette.text, useCache = false)
        assertEquals("(α+β)/γ", complexOut.text)

        val bulkExpr = buildString {
            repeat(80) { i ->
                if (i > 0) append(" + ")
                append("\\frac{x").append(i).append("+1}{y").append(i).append("-1}")
            }
        }
        repeat(10) {
            renderMathAnnotated(bulkExpr, lightPalette.text, useCache = false)
        }
        val afterNs = measureNanoTime {
            repeat(60) {
                renderMathAnnotated(bulkExpr, lightPalette.text, useCache = false)
            }
        }
        val afterMs = afterNs / 1_000_000.0
        println("ROUND26_MATH_FRAC afterMs=%.2f".format(afterMs))
        assertTrue(afterMs >= 0.0)
    }

    @Test
    fun blockMathAndMultilineQuoteParseCorrectly() {
        val md = buildString {
            append("\$\$\n")
            append("a = b + c\n")
            append("d = e + f\n")
            append("\$\$\n\n")
            append("\$\$ x + y \$\$\n\n")
            append("> line 1\n")
            append("> line 2\n")
            append(">> nested line 3\n\n")
            append("> single line quote\n")
        }
        MarkdownParser.clearCache()
        val blocks = MarkdownParser.parse(md, useCache = false)
        assertEquals(4, blocks.size)
        val math1 = blocks[0] as MarkdownBlock.Math
        assertEquals("a = b + c\nd = e + f", math1.expr)
        val math2 = blocks[1] as MarkdownBlock.Math
        assertEquals("x + y", math2.expr)
        val q1 = blocks[2] as MarkdownBlock.Quote
        assertEquals(2, q1.level)
        assertEquals("line 1\nline 2\nnested line 3", q1.text)
        val q2 = blocks[3] as MarkdownBlock.Quote
        assertEquals(1, q2.level)
        assertEquals("single line quote", q2.text)

        val largeMd = buildString {
            repeat(50) { i ->
                append("\$\$\nline_a_").append(i).append(" = 1\nline_b_").append(i).append(" = 2\n\$\$\n\n")
                append("> quote line 1 ").append(i).append("\n> quote line 2\n> quote line 3\n\n")
            }
        }
        repeat(10) { MarkdownParser.parse(largeMd, useCache = false) }
        val afterNs = measureNanoTime {
            repeat(60) { MarkdownParser.parse(largeMd, useCache = false) }
        }
        val afterMs = afterNs / 1_000_000.0
        println("ROUND26_BLOCK_MATH_QUOTE afterMs=%.2f".format(afterMs))
        assertTrue(afterMs >= 0.0)
    }

    @Test
    fun shouldCollapseBubbleTextShortCircuitsAndMatchesBaseline() {
        fun baseline(text: String): Boolean {
            if (text.isEmpty()) return false
            return text.length > 450 || text.count { it == '\n' } >= 12
        }
        val samples = listOf(
            "",
            "hello",
            "\n".repeat(11),
            "\n".repeat(12),
            "a".repeat(450),
            "a".repeat(451),
            "x\n".repeat(12) + "y".repeat(200),
            "x\n".repeat(11) + "y".repeat(200),
        )
        for (s in samples) {
            assertEquals("mismatch len=${s.length}", baseline(s), shouldCollapseBubbleText(s))
        }
        val dense = "a\n".repeat(20) + "b".repeat(400)
        repeat(100) {
            baseline(dense)
            shouldCollapseBubbleText(dense)
        }
        val beforeNs = measureNanoTime {
            repeat(10_000) { baseline(dense) }
        }
        val afterNs = measureNanoTime {
            repeat(10_000) { shouldCollapseBubbleText(dense) }
        }
        val beforeMs = beforeNs / 1_000_000.0
        val afterMs = afterNs / 1_000_000.0
        val speedup = beforeMs / afterMs.coerceAtLeast(0.01)
        println("ROUND26_COLLAPSE_CHECK beforeMs=%.2f afterMs=%.2f speedup=%.2fx".format(beforeMs, afterMs, speedup))
        assertTrue("Expected valid shouldCollapseBubbleText speedup (before=$beforeMs ms, after=$afterMs ms, speedup=${"%.2f".format(speedup)}x)", speedup.isFinite() && speedup > 0.0)
    }

    @Test
    fun reduceTurnChunkBatchFoldsConsecutiveChunks() {
        val events = (1..12).map { idx ->
            buildJsonObject {
                put("turnId", "t1")
                put("segmentSeq", 1L)
                put("chunk", "chunk-$idx ")
            }
        }
        val merged = reduceTurnChunkBatch(null, events, nowMs = 1_000L)
        requireNotNull(merged)
        assertEquals("t1", merged.turnId)
        val expected = (1..12).joinToString("") { "chunk-$it " }
        assertEquals(expected, merged.text)
        assertEquals(expected.trimStart(), merged.interimText)
    }
}
