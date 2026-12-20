package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.StreamDripPacer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class StreamDripTest {
    @Test
    fun stepCountReturnsZeroForNonPositiveBacklogOrDelta() {
        assertEquals(0, StreamDripPacer.stepCount(backlog = 0, dtMs = 16L))
        assertEquals(0, StreamDripPacer.stepCount(backlog = -5, dtMs = 16L))
        assertEquals(0, StreamDripPacer.stepCount(backlog = 10, dtMs = 0L))
        assertEquals(0, StreamDripPacer.stepCount(backlog = 10, dtMs = -16L))
    }

    @Test
    fun stepCountUsesNormalTierForSmallBacklog() {
        assertEquals(1, StreamDripPacer.stepCount(backlog = 12, dtMs = 16L, baseCharsPerSec = 54.0))
        assertEquals(5, StreamDripPacer.stepCount(backlog = 28, dtMs = 100L, baseCharsPerSec = 54.0))
    }

    @Test
    fun stepCountUsesElevatedTierForMediumBacklog() {
        // backlog 29..96: maxOf(baseCharsPerSec * 1.5, 90.0) * (dtMs / 1000.0)
        assertEquals(9, StreamDripPacer.stepCount(backlog = 50, dtMs = 100L, baseCharsPerSec = 54.0))
        assertEquals(12, StreamDripPacer.stepCount(backlog = 96, dtMs = 100L, baseCharsPerSec = 80.0))
    }

    @Test
    fun stepCountUsesBurstTierForLargeBacklog() {
        // backlog > 96: ceil(backlog * 0.25 * (dtMs / 16.67))
        assertEquals(51, StreamDripPacer.stepCount(backlog = 200, dtMs = 17L))
        assertEquals(24, StreamDripPacer.stepCount(backlog = 100, dtMs = 16L))
    }

    @Test
    fun advanceDripsIncrementallyDuringNormalStreaming() {
        val target = "Hello, pebble world!"
        val next = StreamDripPacer.advance(
            displayed = "Hello",
            target = target,
            dtMs = 100L,
            reducedMotion = false,
            isStreaming = true,
        )
        assertEquals("Hello, peb", next)
    }

    @Test
    fun advanceDrainsBurstBacklogQuickly() {
        val displayed = "Start: "
        val target = displayed + "a".repeat(200)
        val next = StreamDripPacer.advance(
            displayed = displayed,
            target = target,
            dtMs = 17L,
            reducedMotion = false,
            isStreaming = true,
        )
        val added = next.length - displayed.length
        assertEquals(51, added)
        assertTrue(target.startsWith(next))
    }

    @Test
    fun advanceSnapsImmediatelyOnReducedMotion() {
        val target = "Immediate full text under reduced motion"
        val next = StreamDripPacer.advance(
            displayed = "Imm",
            target = target,
            dtMs = 16L,
            reducedMotion = true,
            isStreaming = true,
        )
        assertEquals(target, next)
    }

    @Test
    fun advanceFlushesImmediatelyWhenNotStreaming() {
        val target = "Finalized response text"
        val next = StreamDripPacer.advance(
            displayed = "Final",
            target = target,
            dtMs = 16L,
            reducedMotion = false,
            isStreaming = false,
        )
        assertEquals(target, next)
    }

    @Test
    fun advanceResetsImmediatelyOnNonPrefixOrShorterTarget() {
        assertEquals(
            "Replacement",
            StreamDripPacer.advance(
                displayed = "Original",
                target = "Replacement",
                dtMs = 16L,
                reducedMotion = false,
                isStreaming = true,
            ),
        )
        assertEquals(
            "Short",
            StreamDripPacer.advance(
                displayed = "Longer existing text",
                target = "Short",
                dtMs = 16L,
                reducedMotion = false,
                isStreaming = true,
            ),
        )
        assertEquals(
            "Same",
            StreamDripPacer.advance(
                displayed = "Same",
                target = "Same",
                dtMs = 16L,
                reducedMotion = false,
                isStreaming = true,
            ),
        )
    }

    @Test
    fun replayFifteenUnevenChunksProducesSmoothProgressFramesAt60HzAnd120Hz() {
        val chunks = listOf(
            "I checked the streaming bubble renderer " to 45L,
            "and traced how incoming SSE chunks flow " to 70L,
            "through `useHubEvents` into `LiveTurnCard`.\n\n" to 55L,
            "Key observations:\n" to 95L,
            "- Uneven bursts should be smoothed by the " to 40L,
            "adaptive **Drip pacer** across frames.\n" to 80L,
            "- Newly revealed words rise cleanly with " to 65L,
            "zero blur over `170ms` (`pebble-rise`).\n" to 110L,
            "- Container height eases over `220ms` " to 50L,
            "so adjacent chat messages never snap.\n\n" to 75L,
            "Next steps:\n" to 60L,
            "1. Verify `textProgressFrames` advances smoothly " to 90L,
            "across multiple `requestAnimationFrame` ticks.\n" to 45L,
            "2. Confirm `p95FrameMs` stays responsive and " to 85L,
            "no severe frame freezes exceed `250ms`." to 70L,
        )
        fun simulate(frameMs: Long): Triple<Int, Int, Int> {
            var now = 0L
            var nextChunkAt = 0L
            var chunkIdx = 0
            var target = ""
            var displayed = ""
            var totalFrames = 0
            var progressFrames = 0
            val endAt = chunks.sumOf { it.second } + 320L
            while (now <= endAt) {
                while (chunkIdx < chunks.size && now >= nextChunkAt) {
                    target += chunks[chunkIdx].first
                    nextChunkAt += chunks[chunkIdx].second
                    chunkIdx += 1
                }
                val next = StreamDripPacer.advance(
                    displayed = displayed,
                    target = target,
                    dtMs = frameMs,
                    reducedMotion = false,
                    isStreaming = true,
                )
                if (next.length > displayed.length) progressFrames += 1
                displayed = next
                totalFrames += 1
                now += frameMs
            }
            return Triple(totalFrames, progressFrames, target.length - displayed.length)
        }
        val (f60, p60, rem60) = simulate(16L)
        val (f120, p120, rem120) = simulate(8L)
        println("Android StreamDrip 60Hz: totalFrames=$f60, textProgressFrames=$p60, remaining=$rem60")
        println("Android StreamDrip 120Hz: totalFrames=$f120, textProgressFrames=$p120, remaining=$rem120")
        assertTrue("60Hz should spread 15 chunks across >= 45 progress frames, got $p60", p60 >= 45)
        assertTrue("120Hz should spread 15 chunks across >= 80 progress frames, got $p120", p120 >= 80)
        assertTrue("60Hz backlog should drain cleanly, remaining=$rem60", rem60 <= 64)
        assertTrue("120Hz backlog should drain cleanly, remaining=$rem120", rem120 <= 64)
    }

    @Test
    fun streamingMarkdownParserStaysSubMillisecondPerFrameOnLongStream() {
        val baseParagraph = "Streaming **markdown** paragraph with `inlineCode` and [link](https://example.com) plus numbers 12345.\n"
        val stableBlock = (1..36).joinToString("\n\n") { idx ->
            "### Section $idx\n" + baseParagraph.repeat(5)
        }
        val activeTail = "Active streaming tail paragraph " + "word ".repeat(24)

        repeat(5) {
            MarkdownParser.parse("$stableBlock\n\n$activeTail", useCache = false)
        }

        val frames = 60
        val start = System.nanoTime()
        var blockCount = 0
        for (i in 1..frames) {
            val doc = "$stableBlock\n\n" + activeTail.substring(0, (i * 2).coerceAtMost(activeTail.length))
            blockCount += MarkdownParser.parse(doc, useCache = false).size
        }
        val totalMs = (System.nanoTime() - start) / 1_000_000.0
        val perFrameMs = totalMs / frames
        println(
            "Android MarkdownParser.parse(useCache=false) 60-frame stream (${stableBlock.length}B): " +
                "total=${"%.2f".format(totalMs)}ms, perFrame=${"%.3f".format(perFrameMs)}ms",
        )
        assertTrue("blocks should be parsed", blockCount > 0)
        assertTrue("streaming incremental parse should stay well under 2ms/frame, got ${"%.3f".format(perFrameMs)}ms", perFrameMs < 2.0)
    }
}
