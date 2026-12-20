package ai.pebble.android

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
        assertEquals(25, StreamDripPacer.stepCount(backlog = 100, dtMs = 16L))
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
}
