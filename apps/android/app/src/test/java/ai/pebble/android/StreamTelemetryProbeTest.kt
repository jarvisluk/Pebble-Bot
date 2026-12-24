package ai.pebble.android

import ai.pebble.android.data.StreamTelemetryProbe
import ai.pebble.android.ui.nav.DeepLinkAction
import ai.pebble.android.ui.nav.isDebugLoopbackRegressionConnect
import ai.pebble.android.ui.nav.stripRegressionQueryParam
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class StreamTelemetryProbeTest {
    @Before
    fun setUp() {
        StreamTelemetryProbe.reset()
    }

    @After
    fun tearDown() {
        StreamTelemetryProbe.reset()
    }

    @Test
    fun disabledByDefaultAndZeroOverhead() {
        assertFalse(StreamTelemetryProbe.isEnabled)
        StreamTelemetryProbe.recordFrame(frameDeltaMs = 16.67, liveChars = 10, liveCharGain = 2)
        StreamTelemetryProbe.recordHandoff(liveChars = 10, duplicate = true)
        StreamTelemetryProbe.recordAnchor(anchorId = "m1", anchorTopPx = 100, anchorDriftPx = 2)
        StreamTelemetryProbe.recordError("boom")
        assertTrue(StreamTelemetryProbe.snapshot().isEmpty())
        assertEquals("", StreamTelemetryProbe.exportJsonl())
    }

    @Test
    fun recordsAllKindsAndExportsValidStreamLabV1Jsonl() {
        StreamTelemetryProbe.configure(
            enabled = true,
            scenario = "stream-long",
            runId = "run-42",
            clearBuffer = true,
        )
        StreamTelemetryProbe.recordFrame(
            frameDeltaMs = 16.67,
            liveChars = 24,
            liveCharGain = 4,
            liveBubbleHeightPx = 120,
            longTaskMs = 0.0,
        )
        StreamTelemetryProbe.recordHandoff(
            liveChars = 24,
            liveBubbleHeightPx = 120,
            duplicate = false,
            blankAfterLive = true,
        )
        StreamTelemetryProbe.recordAnchor(
            anchorId = "msg-1",
            anchorTopPx = 300,
            anchorDriftPx = -3,
        )
        StreamTelemetryProbe.recordError(
            message = "line1\n\"quoted\"\\path",
            meta = mapOf("code" to "E_TEST"),
        )

        val events = StreamTelemetryProbe.snapshot()
        assertEquals(4, events.size)
        assertEquals(listOf("frame", "handoff", "anchor", "error"), events.map { it.kind })

        val lines = StreamTelemetryProbe.exportJsonl().trimEnd('\n').split('\n')
        assertEquals(4, lines.size)
        for (line in lines) {
            assertTrue(line.contains("\"schema\":\"pebble.streamlab.v1\""))
            assertTrue(line.contains("\"platform\":\"android\""))
            assertTrue(line.contains("\"scenario\":\"stream-long\""))
            assertTrue(line.contains("\"runId\":\"run-42\""))
        }
        assertTrue(lines[0].contains("\"frameDeltaMs\":16.67"))
        assertTrue(lines[0].contains("\"liveChars\":24"))
        assertTrue(lines[0].contains("\"liveCharGain\":4"))
        assertTrue(lines[1].contains("\"blankAfterLive\":true"))
        assertTrue(lines[2].contains("\"anchorDriftPx\":-3"))
        assertTrue(lines[3].contains("\"message\":\"line1\\n\\\"quoted\\\"\\\\path\""))
    }

    @Test
    fun ringBufferEvictsOldestEntries() {
        StreamTelemetryProbe.configure(enabled = true, maxBufferSize = 3, clearBuffer = true)
        repeat(5) { idx ->
            StreamTelemetryProbe.recordFrame(frameDeltaMs = (idx + 1).toDouble(), liveChars = idx)
        }
        val events = StreamTelemetryProbe.snapshot()
        assertEquals(3, events.size)
        assertEquals(listOf(2, 3, 4), events.map { it.liveChars })
    }

    @Test
    fun debugLoopbackRegressionBypassStrictlyGuarded() {
        val valid127 = DeepLinkAction.Connect(
            link = "http://127.0.0.1:18999/?regression=1",
            token = "tok",
            botId = "b1",
            ephemeral = true,
        )
        val validLocalhost = valid127.copy(link = "http://localhost:18999/?regression=true")
        val validIpv6 = valid127.copy(link = "http://[::1]:18999/?regression=1")

        // Release builds must NEVER bypass confirmation dialog.
        assertFalse(isDebugLoopbackRegressionConnect(valid127, isDebug = false))
        assertFalse(isDebugLoopbackRegressionConnect(validLocalhost, isDebug = false))
        assertFalse(isDebugLoopbackRegressionConnect(validIpv6, isDebug = false))

        // Debug builds allow ONLY ephemeral + loopback + explicit regression=1/true.
        assertTrue(isDebugLoopbackRegressionConnect(valid127, isDebug = true))
        assertTrue(isDebugLoopbackRegressionConnect(validLocalhost, isDebug = true))
        assertTrue(isDebugLoopbackRegressionConnect(validIpv6, isDebug = true))

        // Missing ephemeral flag
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(ephemeral = false), isDebug = true))
        // Missing regression param
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "http://127.0.0.1:18999/"), isDebug = true))
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "http://127.0.0.1:18999/?regression=0"), isDebug = true))
        // Non-loopback hosts
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "http://192.168.1.10:18999/?regression=1"), isDebug = true))
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "https://hub.example.com/?regression=1"), isDebug = true))
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "http://127.0.0.1.evil.com/?regression=1"), isDebug = true))
        // Embedded credentials rejected
        assertFalse(isDebugLoopbackRegressionConnect(valid127.copy(link = "http://user:pass@127.0.0.1:18999/?regression=1"), isDebug = true))
    }

    @Test
    fun stripRegressionQueryParamRemovesOnlyRegression() {
        assertEquals(
            "http://127.0.0.1:18999/",
            stripRegressionQueryParam("http://127.0.0.1:18999/?regression=1"),
        )
        assertEquals(
            "http://127.0.0.1:18999/api?foo=bar",
            stripRegressionQueryParam("http://127.0.0.1:18999/api?foo=bar&regression=1"),
        )
    }
}
