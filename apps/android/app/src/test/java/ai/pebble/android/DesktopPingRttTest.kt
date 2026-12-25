package ai.pebble.android

import ai.pebble.android.ui.desktop.DesktopControlJsonCore
import ai.pebble.android.ui.desktop.DesktopPingRttTracker
import ai.pebble.android.ui.desktop.DesktopV2WireCore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DesktopPingRttTest {

    @Test
    fun trackerComputesTrueLocalRttAndIgnoresSkewedHostClock() {
        val tracker = DesktopPingRttTracker()
        assertNull(tracker.rttMs)

        // Skewed host-only pong without any pending ping must stay null (never 0 ms)
        assertNull(
            tracker.handlePong(
                raw = """{"type":"pong","ts":1734500060000}""",
                nowMonoMs = 1_000L,
                wallMs = 1734500000000L,
            ),
        )
        assertNull(tracker.rttMs)

        val p1 = tracker.nextPing(nowMonoMs = 2_000L, wallMs = 1734500000000L)
        assertEquals(1L, p1.seq)
        assertTrue(p1.payload.contains("\"seq\":1"))
        assertTrue(p1.payload.contains("\"clientTs\":1734500000000"))

        val r1 = tracker.handlePong(
            raw = """{"type":"pong","seq":1,"ts":1734500099999,"clientTs":1734500000000}""",
            nowMonoMs = 2_024L,
            wallMs = 1734500000024L,
        )
        assertEquals(24, r1)
        assertEquals(24, tracker.rttMs)

        // Echoed clientTs without seq computes same-source local delta even with skewed host ts
        val r2 = tracker.handlePong(
            raw = """{"type":"pong","ts":1734500999999,"clientTs":1734500005000}""",
            nowMonoMs = 7_041L,
            wallMs = 1734500005041L,
        )
        assertEquals(41, r2)
        assertEquals(41, tracker.rttMs)

        // Legacy server without seq/clientTs falls back to FIFO monotonic ping
        tracker.nextPing(nowMonoMs = 8_000L, wallMs = 1734500010000L)
        val r3 = tracker.handlePong(
            raw = """{"type":"pong","ts":1734500999999}""",
            nowMonoMs = 8_057L,
            wallMs = 1734500010057L,
        )
        assertEquals(57, r3)
        assertEquals(57, tracker.rttMs)

        tracker.reset()
        assertNull(tracker.rttMs)
    }

    @Test
    fun parsePongFastSeparatesClientTsFromServerTs() {
        val parsed = DesktopV2WireCore.parsePongFast(
            """{"type":"pong","ts":1734500099999,"seq":5,"clientTs":1734500000111}""",
        )
        assertEquals(5L, parsed?.seq)
        assertEquals(1734500000111L, parsed?.clientTs)
        assertEquals(1734500099999L, parsed?.serverTs)

        assertEquals(
            32,
            DesktopControlJsonCore.computePongRttMs(
                clientTsMs = 1734500000100L,
                nowMs = 1734500000132L,
            ),
        )
        assertNull(
            DesktopControlJsonCore.computePongRttMs(
                clientTsMs = null,
                nowMs = 1734500000132L,
            ),
        )
    }
}
