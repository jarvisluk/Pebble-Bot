package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.markdownPrewarmTrigger
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261229fBenchmarkTest {

    @Test
    fun streamingPrewarmTriggerStaysStableWhileTrailingBlockGrows() {
        val intro = MarkdownBlock.Para("Intro paragraph.")
        val mid = MarkdownBlock.Heading(2, "Details")
        val tail1 = MarkdownBlock.Code("kotlin", "val a = 1")
        val tail2 = MarkdownBlock.Code("kotlin", "val a = 1\nval b = 2\nprintln(a + b)")

        assertNull(markdownPrewarmTrigger(listOf(tail1), isStreaming = true, closedCount = 0))
        assertNull(markdownPrewarmTrigger(emptyList(), isStreaming = false, closedCount = 0))

        val frame1 = listOf(intro, mid, tail1)
        val frame2 = listOf(intro, mid, tail2)
        val trigger1 = markdownPrewarmTrigger(frame1, isStreaming = true, closedCount = 2)
        val trigger2 = markdownPrewarmTrigger(frame2, isStreaming = true, closedCount = 2)
        assertEquals(trigger1, trigger2)

        // Adding another closed block updates the trigger.
        val frame3 = listOf(intro, mid, MarkdownBlock.Code("kotlin", "val a = 1"), MarkdownBlock.Para("next"))
        val trigger3 = markdownPrewarmTrigger(frame3, isStreaming = true, closedCount = 3)
        assertNotEquals(trigger2, trigger3)

        // Changing the first closed block updates the trigger.
        val frame4 = listOf(MarkdownBlock.Para("Edited intro."), mid, tail2)
        val trigger4 = markdownPrewarmTrigger(frame4, isStreaming = true, closedCount = 2)
        assertNotEquals(trigger2, trigger4)

        // Non-streaming mode tracks full block list.
        val nonStream1 = markdownPrewarmTrigger(frame1, isStreaming = false, closedCount = frame1.size)
        val nonStream2 = markdownPrewarmTrigger(frame2, isStreaming = false, closedCount = frame2.size)
        assertNotEquals(nonStream1, nonStream2)
    }

    @Test
    fun benchmarkPrewarmTriggerChurnAcrossStreamingFrames() {
        val closed = List(10) { i ->
            MarkdownBlock.Para("Closed paragraph $i with **bold** and `code($i)`.")
        }
        val frames = List(120) { i ->
            val growing = MarkdownBlock.Code("kotlin", "fun step$i() = ${"x + ".repeat(i % 20)}1")
            closed + growing
        }

        var oldLaunches = 0
        var lastOldRef: Any? = null
        for (frame in frames) {
            if (frame !== lastOldRef) {
                oldLaunches++
                lastOldRef = frame
            }
        }

        var newLaunches = 0
        var lastNewKey: Any? = null
        val newNs = measureNanoTime {
            for (frame in frames) {
                val k = markdownPrewarmTrigger(frame, isStreaming = true, closedCount = frame.size - 1)
                if (k != lastNewKey) {
                    newLaunches++
                    lastNewKey = k
                }
            }
        }

        assertEquals(frames.size, oldLaunches)
        assertEquals(1, newLaunches)
        println(
            "BENCH perf-20261229f prewarmTrigger (120 streaming frames, 10 closed blocks): oldLaunches=%d newLaunches=%d newTime=%.3fms"
                .format(oldLaunches, newLaunches, newNs / 1_000_000.0),
        )
    }

    @Test
    fun interleavedMultiStreamParseMatchesFullParseAndReusesCache() {
        MarkdownParser.clearCache()
        val baseA = buildString {
            repeat(18) { i ->
                append("## Stream A Section $i\n\n")
                append("Alpha paragraph $i with **emphasis**, `fnA($i)`, and [ref](https://example.com/a/$i).\n\n")
            }
        }
        val baseB = buildString {
            repeat(18) { i ->
                append("## Stream B Section $i\n\n")
                append("Beta paragraph $i with *italic*, `fnB($i)`, and [ref](https://example.com/b/$i).\n\n")
            }
        }

        // Seed both stream prefixes in streamCache; stream B will sit at index 0, stream A at index 1.
        MarkdownParser.parse(baseA + "seed A", useCache = false)
        MarkdownParser.parse(baseB + "seed B", useCache = false)

        val steps = 80
        var sink = 0
        val elapsedNs = measureNanoTime {
            for (i in 0 until steps) {
                val docA = "$baseA\nStreaming token batch A $i in progress"
                val docB = "$baseB\nStreaming token batch B $i in progress"
                val blocksA = MarkdownParser.parse(docA, useCache = false)
                val blocksB = MarkdownParser.parse(docB, useCache = false)
                if (i == steps - 1) {
                    assertEquals(MarkdownParser.parse(docA, useCache = true), blocksA)
                    assertEquals(MarkdownParser.parse(docB, useCache = true), blocksB)
                }
                sink += blocksA.size + blocksB.size
            }
        }

        assertTrue(sink > 0)
        println(
            "BENCH perf-20261229f interleavedStreamParse (2 streams x %d steps, ~3KB each): elapsed=%.2fms"
                .format(steps, elapsedNs / 1_000_000.0),
        )
    }
}
