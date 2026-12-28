package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownBlockCache
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.fingerprintBlock
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261229aBenchmarkTest {

    @Test
    fun blockFingerprintIsStableAndSensitiveToChanges() {
        val code1 = MarkdownBlock.Code("kotlin", "val x = 1\n")
        val code2 = MarkdownBlock.Code("kotlin", "val x = 1\n")
        val code3 = MarkdownBlock.Code("kotlin", "val x = 2\n")
        val code4 = MarkdownBlock.Code("python", "val x = 1\n")

        assertEquals(fingerprintBlock(code1), fingerprintBlock(code2))
        assertNotEquals(fingerprintBlock(code1), fingerprintBlock(code3))
        assertNotEquals(fingerprintBlock(code1), fingerprintBlock(code4))

        val p1 = MarkdownBlock.Para("Hello **world**")
        val p2 = MarkdownBlock.Para("Hello **world**")
        val p3 = MarkdownBlock.Para("Hello world")
        assertEquals(fingerprintBlock(p1), fingerprintBlock(p2))
        assertNotEquals(fingerprintBlock(p1), fingerprintBlock(p3))

        val m1 = MarkdownBlock.Math("\\frac{a}{b} + c")
        val m2 = MarkdownBlock.Math("\\frac{a}{b} + c")
        assertEquals(fingerprintBlock(m1), fingerprintBlock(m2))
    }

    @Test
    fun incrementalStreamingHighlightMatchesFullHighlightTextAndSpans() {
        SyntaxHighlighter.clearCache()
        val pal = PebblePalette.of(dark = false)

        val kotlinLines = listOf(
            "package ai.pebble.test\n",
            "/* multi-line\n",
            " * comment block\n",
            " */\n",
            "data class Item(val id: Int, val name: String)\n",
            "fun render(items: List<Item>): Int {\n",
            "    var total = 0\n",
            "    for (item in items) {\n",
            "        total += item.id\n",
            "    }\n",
            "    return total\n",
            "}\n",
        )
        val sb = StringBuilder()
        for (line in kotlinLines) {
            sb.append(line)
            val snapshot = sb.toString()
            val inc = SyntaxHighlighter.highlightStreamingIncremental(snapshot, "kotlin", pal)
            val full = SyntaxHighlighter.highlight(snapshot, "kotlin", pal)
            assertEquals("Text mismatch at len=${snapshot.length}", full.text, inc.text)
            assertEquals("Span count mismatch at len=${snapshot.length}", full.spanStyles.size, inc.spanStyles.size)
        }

        // Verify fallback on non-prefix replacement
        val replaced = "val other = \"hello\"\n"
        val incReplaced = SyntaxHighlighter.highlightStreamingIncremental(replaced, "kotlin", pal)
        val fullReplaced = SyntaxHighlighter.highlight(replaced, "kotlin", pal)
        assertEquals(fullReplaced.text, incReplaced.text)
        assertEquals(fullReplaced.spanStyles.size, incReplaced.spanStyles.size)
    }

    @Test
    fun benchmarkStreamingCodeHighlightFullVsIncremental() {
        val pal = PebblePalette.of(dark = true)
        val lines = List(120) { idx ->
            "    val item$idx: String = computeValue(idx = $idx, flag = ${idx % 2 == 0}) // line $idx\n"
        }
        val header = "fun processBatch(): List<String> {\n"

        // Full re-highlight on every appended line (baseline)
        SyntaxHighlighter.clearCache()
        var sinkFull = 0
        val fullNs = measureNanoTime {
            val sb = StringBuilder(header)
            for (line in lines) {
                sb.append(line)
                sinkFull += SyntaxHighlighter.highlight(sb.toString(), "kotlin", pal).spanStyles.size
            }
        }

        // Incremental streaming highlight on every appended line (optimized)
        SyntaxHighlighter.clearCache()
        var sinkInc = 0
        val incNs = measureNanoTime {
            val sb = StringBuilder(header)
            for (line in lines) {
                sb.append(line)
                sinkInc += SyntaxHighlighter.highlightStreamingIncremental(sb.toString(), "kotlin", pal).spanStyles.size
            }
        }

        assertEquals(sinkFull, sinkInc)
        val fullMs = fullNs / 1_000_000.0
        val incMs = incNs / 1_000_000.0
        val speedup = if (incMs > 0.0) fullMs / incMs else 0.0
        println(
            "BENCH perf-20261229a streamingCodeHighlight (120 lines Kotlin): full=%.2fms incremental=%.2fms speedup=%.2fx (spans=%d)"
                .format(fullMs, incMs, speedup, sinkInc),
        )
        assertTrue("Incremental highlight should be faster than full (full=${fullMs}ms, inc=${incMs}ms)", incNs < fullNs)
    }

    @Test
    fun benchmarkMarkdownBlockCachePrewarmVsCold() {
        MarkdownParser.clearCache()
        MarkdownBlockCache.clearCache()
        SyntaxHighlighter.clearCache()
        val pal = PebblePalette.of(dark = false)

        val doc = buildString {
            repeat(8) { i ->
                append("## Section $i\n\n")
                append("Paragraph $i with **bold**, *italic*, `inlineCode()`, and [link](https://example.com/$i).\n\n")
                append("```kotlin\n")
                repeat(20) { j ->
                    append("val v${i}_$j: Int = compute($i, $j) // note\n")
                }
                append("```\n\n")
                append("$$\n\\frac{x_$i + y_$i}{\\sqrt{z_$i}}\n$$\n\n")
            }
        }

        val blocks = MarkdownParser.parse(doc, useCache = true)
        assertTrue(blocks.size >= 24)

        // Cold prewarm (simulates background worker warming all closed blocks once)
        val prewarmNs = measureNanoTime {
            val warmed = MarkdownBlockCache.prewarmBlocksSync(blocks, pal, pal.text)
            assertTrue(warmed > 0)
        }

        // Warm composition reads (simulates Compose main-thread frame reading cached blocks)
        val iters = 500
        var sink = 0
        val warmNs = measureNanoTime {
            repeat(iters) {
                for (b in blocks) {
                    when (b) {
                        is MarkdownBlock.Code -> sink += MarkdownBlockCache.getOrComputeCode(b.lang, b.body, pal).length
                        is MarkdownBlock.Math -> sink += MarkdownBlockCache.getOrSplitMathDisplay(b.expr).lines.size
                        else -> {}
                    }
                }
            }
        }

        val stats = MarkdownBlockCache.stats()
        assertTrue("Expected code cache hits > 0", stats.codeHits > 0L)
        assertTrue("Expected math cache hits > 0", stats.mathHits > 0L)
        assertTrue(sink > 0)
        println(
            "BENCH perf-20261229a blockCache (8 sections, %d blocks): prewarm=%.2fms warm(%d iters)=%.2fms perFrame=%.4fms codeHits=%d mathHits=%d"
                .format(
                    blocks.size,
                    prewarmNs / 1_000_000.0,
                    iters,
                    warmNs / 1_000_000.0,
                    (warmNs / 1_000_000.0) / iters,
                    stats.codeHits,
                    stats.mathHits,
                ),
        )
    }
}
