package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownBlockCache
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.clearInlineMarkdownCache
import ai.pebble.android.ui.chat.fingerprintBlock
import ai.pebble.android.ui.chat.fingerprintCode
import ai.pebble.android.ui.chat.markdownBlockCompositionKey
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261229eBenchmarkTest {

    @Test
    fun streamingTrailingBlockKeyIsStableAcrossTokenAppendsAndSensitiveToKindOrIndex() {
        val p1 = MarkdownBlock.Para("Hello")
        val p2 = MarkdownBlock.Para("Hello world, streaming more text...")
        val c1 = MarkdownBlock.Code("kotlin", "val x = 1")
        val c2 = MarkdownBlock.Code("kotlin", "val x = 1\nval y = 2\nfun foo() = x + y")

        // Streaming trailing block keeps the exact same Compose key as content grows.
        assertEquals(
            markdownBlockCompositionKey(p1, idx = 0, isStreamingBlock = true),
            markdownBlockCompositionKey(p2, idx = 0, isStreamingBlock = true),
        )
        assertEquals(
            markdownBlockCompositionKey(c1, idx = 2, isStreamingBlock = true),
            markdownBlockCompositionKey(c2, idx = 2, isStreamingBlock = true),
        )

        // Changing block kind or index produces a distinct key.
        assertNotEquals(
            markdownBlockCompositionKey(p1, idx = 2, isStreamingBlock = true),
            markdownBlockCompositionKey(c1, idx = 2, isStreamingBlock = true),
        )
        assertNotEquals(
            markdownBlockCompositionKey(c1, idx = 1, isStreamingBlock = true),
            markdownBlockCompositionKey(c1, idx = 2, isStreamingBlock = true),
        )

        // Closed blocks still use content-based fingerprints.
        assertEquals(
            fingerprintBlock(p1),
            markdownBlockCompositionKey(p1, idx = 0, isStreamingBlock = false),
        )
        assertNotEquals(
            markdownBlockCompositionKey(p1, idx = 0, isStreamingBlock = false),
            markdownBlockCompositionKey(p2, idx = 0, isStreamingBlock = false),
        )
        assertEquals(fingerprintBlock(c1), fingerprintCode("kotlin", "val x = 1"))
    }

    @Test
    fun benchmarkStreamingBlockKeyHashingVsStructural() {
        val lines = List(160) { i ->
            "    val item$i: String = computeValue(idx = $i, flag = ${i % 2 == 0}) // line $i\n"
        }
        val sb = StringBuilder("fun processBatch(): List<String> {\n")
        val blocks = ArrayList<MarkdownBlock.Code>(lines.size)
        for (line in lines) {
            sb.append(line)
            blocks.add(MarkdownBlock.Code("kotlin", sb.toString()))
        }

        // Before: fingerprintBlock() on every streaming drip frame (O(N^2) + destroys Compose slot)
        var oldKeyChanges = 0
        var lastOld: Any? = null
        var sinkOld = 0
        val oldNs = measureNanoTime {
            for (b in blocks) {
                val k = fingerprintBlock(b)
                if (k != lastOld) {
                    oldKeyChanges++
                    lastOld = k
                }
                sinkOld += k.hashCode()
            }
        }

        // After: markdownBlockCompositionKey() for active trailing streaming block (O(1) + stable slot)
        var newKeyChanges = 0
        var lastNew: Any? = null
        var sinkNew = 0
        val newNs = measureNanoTime {
            for (b in blocks) {
                val k = markdownBlockCompositionKey(b, idx = 0, isStreamingBlock = true)
                if (k != lastNew) {
                    newKeyChanges++
                    lastNew = k
                }
                sinkNew += k.hashCode()
            }
        }

        assertEquals(blocks.size, oldKeyChanges)
        assertEquals(1, newKeyChanges)
        assertTrue(sinkOld != 0 || sinkNew != 0)
        val oldMs = oldNs / 1_000_000.0
        val newMs = newNs / 1_000_000.0
        val speedup = if (newMs > 0.0) oldMs / newMs else 0.0
        println(
            "BENCH perf-20261229e streamingBlockKey (160 frames, growing code): old=%.3fms (keyChanges=%d) new=%.3fms (keyChanges=%d) speedup=%.1fx"
                .format(oldMs, oldKeyChanges, newMs, newKeyChanges, speedup),
        )
        assertTrue("Expected structural key to be faster than full FNV-1a fingerprint", newNs < oldNs)
    }

    @Test
    fun benchmarkPrewarmAndCodeCacheLookup() {
        MarkdownParser.clearCache()
        MarkdownBlockCache.clearCache()
        clearInlineMarkdownCache()
        SyntaxHighlighter.clearCache()
        val pal = PebblePalette.of(dark = false)

        val doc = buildString {
            repeat(12) { i ->
                append("## Section $i\n\n")
                append("Paragraph $i with **bold**, *italic*, `inlineCode()`, and [link](https://example.com/$i).\n\n")
                append("```kotlin\n")
                repeat(16) { j ->
                    append("val v${i}_$j: Int = compute($i, $j) // note\n")
                }
                append("```\n\n")
            }
        }
        val blocks = MarkdownParser.parse(doc, useCache = true)
        val prewarmNs = measureNanoTime {
            val warmed = MarkdownBlockCache.prewarmBlocksSync(blocks, pal, pal.text)
            assertTrue(warmed > 0)
        }

        val iters = 1000
        var sink = 0
        val lookupNs = measureNanoTime {
            repeat(iters) {
                for (b in blocks) {
                    if (b is MarkdownBlock.Code) {
                        sink += MarkdownBlockCache.getOrComputeCode(b.lang, b.body, pal).length
                    }
                }
            }
        }
        val stats = MarkdownBlockCache.stats()
        assertTrue(stats.codeHits > 0L)
        assertEquals(0L, stats.inlineHits)
        assertEquals(0L, stats.inlineMisses)
        assertTrue(sink > 0)
        println(
            "BENCH perf-20261229e prewarmAndCodeCache (12 sections, %d blocks): prewarm=%.2fms codeLookup(%d iters)=%.2fms codeHits=%d"
                .format(blocks.size, prewarmNs / 1_000_000.0, iters, lookupNs / 1_000_000.0, stats.codeHits),
        )
    }
}
