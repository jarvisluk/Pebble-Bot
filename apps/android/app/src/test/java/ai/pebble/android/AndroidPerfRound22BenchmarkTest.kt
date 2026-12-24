package ai.pebble.android

import ai.pebble.android.ui.chat.StableMarkdownSplitter
import ai.pebble.android.ui.chat.splitStableMarkdownPrefix
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound22BenchmarkTest {

    @Test
    fun stableMarkdownSplitterMatchesFullRescanAndReusesPrefixInstance() {
        val splitter = StableMarkdownSplitter()
        val p1 = "First paragraph with **bold** text."
        val p2 = "```kotlin\nval a = 1\n\nval b = 2\n```"
        val p3 = "Final streaming tail"

        val s1 = "$p1\n\n$p2\n\n$p3"
        val r1 = splitter.split(s1)
        assertEquals(splitStableMarkdownPrefix(s1), r1.prefix to r1.tail)

        // Append inside active tail: must reuse exact same prefix String instance.
        val s2 = "$s1 more words"
        val r2 = splitter.split(s2)
        assertEquals(splitStableMarkdownPrefix(s2), r2.prefix to r2.tail)
        assertSame(r1.prefix, r2.prefix)

        // Starting an unclosed fence freezes the completed paragraph before it,
        // and appending inside the unclosed fence keeps that new prefix frozen.
        val s3 = "$s2\n\n```python\nline1\n\nline2"
        val r3 = splitter.split(s3)
        assertEquals(splitStableMarkdownPrefix(s3), r3.prefix to r3.tail)
        assertTrue(r3.prefix.contains("Final streaming tail more words"))

        val s3b = "$s3\n\nline3"
        val r3b = splitter.split(s3b)
        assertEquals(splitStableMarkdownPrefix(s3b), r3b.prefix to r3b.tail)
        assertSame(r3.prefix, r3b.prefix)

        // Closing the fence and starting a new paragraph advances the break cleanly.
        val s4 = "$s3b\n```\n\nNext paragraph"
        val r4 = splitter.split(s4)
        assertEquals(splitStableMarkdownPrefix(s4), r4.prefix to r4.tail)
        assertTrue(r4.prefix.length > r3.prefix.length)

        // Non-append rewrite must fall back safely without stale prefix.
        val rewritten = "Completely different start\n\nNew tail"
        val r5 = splitter.split(rewritten)
        assertEquals(splitStableMarkdownPrefix(rewritten), r5.prefix to r5.tail)
    }

    @Test
    fun benchmarkStableMarkdownSplitterVsFullRescanOn16KbStream() {
        val frozen = buildString {
            repeat(60) { idx ->
                append("Paragraph $idx: ")
                append("Streaming markdown content with `inline` code and **emphasis** across multiple sentences. ".repeat(3))
                append("\n\n")
            }
            append("```kotlin\n")
            repeat(12) { idx -> append("val item$idx = computeValue($idx)\n") }
            append("```\n\n")
        }
        val tailBase = "Active trailing paragraph growing token by token "
        val ticks = List(250) { i -> frozen + tailBase + "tok$i ".repeat(i % 20 + 1) }

        // Warmup
        val warmSplitter = StableMarkdownSplitter()
        for (t in ticks) {
            splitStableMarkdownPrefix(t)
            warmSplitter.split(t)
        }

        val rounds = 20
        var beforeSink = 0
        val beforeNs = measureNanoTime {
            repeat(rounds) {
                for (t in ticks) {
                    val (p, tail) = splitStableMarkdownPrefix(t)
                    beforeSink += p.length + tail.length
                }
            }
        }

        var afterSink = 0
        val afterNs = measureNanoTime {
            repeat(rounds) {
                val splitter = StableMarkdownSplitter()
                for (t in ticks) {
                    val s = splitter.split(t)
                    afterSink += s.prefix.length + s.tail.length
                }
            }
        }

        assertEquals(beforeSink, afterSink)
        println(
            "[R22 Bench] splitStableMarkdownPrefix (${frozen.length} chars x ${ticks.size * rounds} ticks): " +
                "BEFORE full-rescan=${beforeNs / 1_000_000.0}ms, " +
                "AFTER incremental=${afterNs / 1_000_000.0}ms " +
                "(speedup=${"%.2f".format(beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble())}x, sink=$afterSink)"
        )
    }
}
