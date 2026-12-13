package ai.pebble.android

import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopDoubleTapTracker
import ai.pebble.android.ui.desktop.DesktopStickyModifiers
import ai.pebble.android.ui.desktop.DesktopViewportState
import ai.pebble.android.ui.desktop.DesktopVirtualCursorState
import ai.pebble.android.ui.desktop.parseControlTextMessage
import androidx.compose.ui.geometry.Offset
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DesktopInteractionTest {
    @Test
    fun viewportZoomPreservesAnchorAndRoundTripsCoordinates() {
        val boxW = 400f
        val boxH = 800f
        val anchor = Offset(120f, 260f)
        val zoomed = DesktopViewportState().applyingZoom(
            factor = 2.5f,
            anchorX = anchor.x,
            anchorY = anchor.y,
            panDx = 0f,
            panDy = 0f,
            boxW = boxW,
            boxH = boxH,
        )
        assertTrue(zoomed.isZoomed)
        assertEquals(2.5f, zoomed.scale, 0.001f)

        val contentPt = zoomed.viewportToContent(anchor, boxW, boxH)
        assertEquals(anchor.x, contentPt.x, 0.5f)
        assertEquals(anchor.y, contentPt.y, 0.5f)

        val roundTrip = zoomed.contentToViewport(contentPt, boxW, boxH)
        assertEquals(anchor.x, roundTrip.x, 0.5f)
        assertEquals(anchor.y, roundTrip.y, 0.5f)
    }

    @Test
    fun viewportClampsBoundsAndSnapsNearOne() {
        val clamped = DesktopViewportState(scale = 2f, offsetX = 999f, offsetY = -999f).clamped(400f, 600f)
        assertEquals(200f, clamped.offsetX, 0.01f)
        assertEquals(-300f, clamped.offsetY, 0.01f)

        val snapped = DesktopViewportState(scale = 1.02f, offsetX = 10f, offsetY = -10f).snappedAfterGesture(400f, 600f)
        assertFalse(snapped.isZoomed)
        assertEquals(1f, snapped.scale, 0.001f)
        assertEquals(0f, snapped.offsetX, 0.001f)
        assertEquals(0f, snapped.offsetY, 0.001f)
    }

    @Test
    fun virtualCursorMovesAndClampsNormalizedRange() {
        val start = DesktopVirtualCursorState(nx = 0.5, ny = 0.5)
        val moved = start.movedBy(dxPx = 5000f, dyPx = -5000f, boxW = 400f, boxH = 600f, viewportScale = 1f, density = 2f)
        assertEquals(1.0, moved.nx, 0.0001)
        assertEquals(0.0, moved.ny, 0.0001)
    }

    @Test
    fun stickyModifiersExtractSingleCharShortcutDelta() {
        assertEquals("c" to "KeyC", DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "c"))
        assertEquals("a" to "KeyA", DesktopStickyModifiers.shortcutKeyFromTypedDelta("hi", "hiA"))
        assertEquals("5" to "Digit5", DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "5"))
        assertNull(DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "ab"))
        assertNull(DesktopStickyModifiers.shortcutKeyFromTypedDelta("a", ""))
    }

    @Test
    fun doubleTapTrackerDetectsQuickCloseTap() {
        val tracker = DesktopDoubleTapTracker(maxIntervalMs = 320L, maxDistancePx = 40f)
        assertEquals(1, tracker.recordTap(Offset(100f, 100f), 1000L))
        assertEquals(2, tracker.recordTap(Offset(110f, 105f), 1200L))
        assertEquals(1, tracker.recordTap(Offset(110f, 105f), 1250L))
        assertEquals(1, tracker.recordTap(Offset(300f, 300f), 1300L))
    }

    @Test
    fun parseControlInputAckParsesEditableFlag() {
        val msg = parseControlTextMessage("""{"type":"input_ack","id":7,"ok":true,"editable":true}""")
        val ack = msg as? DesktopControlMessage.InputAck
        assertNotNull(ack)
        assertEquals(true, ack?.editable)

        val msg2 = parseControlTextMessage("""{"type":"input_ack","id":8,"ok":true}""")
        val ack2 = msg2 as? DesktopControlMessage.InputAck
        assertNotNull(ack2)
        assertNull(ack2?.editable)
    }
}
