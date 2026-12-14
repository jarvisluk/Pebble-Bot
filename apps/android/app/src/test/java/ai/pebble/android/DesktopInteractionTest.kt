package ai.pebble.android

import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopDoubleTapTracker
import ai.pebble.android.ui.desktop.DesktopLandscapeFullscreenState
import ai.pebble.android.ui.desktop.DesktopSingleFingerGesture
import ai.pebble.android.ui.desktop.DesktopSingleFingerMoveAction
import ai.pebble.android.ui.desktop.DesktopStickyModifiers
import ai.pebble.android.ui.desktop.DesktopTelemetryFormat
import ai.pebble.android.ui.desktop.DesktopTwoFingerGesture
import ai.pebble.android.ui.desktop.DesktopTwoFingerGestureKind
import ai.pebble.android.ui.desktop.DesktopViewportState
import ai.pebble.android.ui.desktop.DesktopVirtualCursorState
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.nav.isCompactLandscapeViewport
import ai.pebble.android.ui.nav.isCompactViewport
import ai.pebble.android.ui.nav.isWideStageViewport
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

    @Test
    fun viewportClampsAgainstFittedImageContentWithoutBlackVoid() {
        val boxW = 912f
        val boxH = 420f
        val imgW = 1440f
        val imgH = 900f

        val partialZoom = DesktopViewportState(scale = 1.2f, offsetX = 200f, offsetY = 200f)
            .clamped(boxW, boxH, imgW, imgH)
        assertEquals(0f, partialZoom.offsetX, 0.01f)
        assertEquals(42f, partialZoom.offsetY, 0.01f)

        val fullEdgeZoom = DesktopViewportState(scale = 2.0f, offsetX = 999f, offsetY = -999f)
            .clamped(boxW, boxH, imgW, imgH)
        assertEquals(216f, fullEdgeZoom.offsetX, 0.01f)
        assertEquals(-210f, fullEdgeZoom.offsetY, 0.01f)

        val portraitFillZoom = DesktopViewportState(scale = 4.5f, offsetX = 999f, offsetY = 999f)
            .clamped(420f, 912f, imgW, imgH)
        assertEquals(4.5f, portraitFillZoom.scale, 0.001f)
        assertEquals(735f, portraitFillZoom.offsetX, 0.1f)
        assertEquals(134.625f, portraitFillZoom.offsetY, 0.1f)
    }

    @Test
    fun landscapeAutoFullscreenRespectsManualOverrideAndDismiss() {
        val s0 = DesktopLandscapeFullscreenState()
        val s1 = s0.onLandscapeChanged(true)
        assertTrue(s1.isFullscreen)
        assertTrue(s1.autoEnteredByLandscape)

        val s2 = s1.onLandscapeChanged(false)
        assertFalse(s2.isFullscreen)
        assertFalse(s2.autoEnteredByLandscape)

        val dismissed = s1.onUserSetFullscreen(false, inCompactLandscape = true)
        assertFalse(dismissed.isFullscreen)
        assertTrue(dismissed.dismissedLandscapeAuto)
        assertFalse(dismissed.onLandscapeChanged(true).isFullscreen)

        val afterPortrait = dismissed.onLandscapeChanged(false)
        assertFalse(afterPortrait.dismissedLandscapeAuto)
        assertTrue(afterPortrait.onLandscapeChanged(true).isFullscreen)

        val manual = s0.onUserSetFullscreen(true, inCompactLandscape = false)
        assertTrue(manual.onLandscapeChanged(true).onLandscapeChanged(false).isFullscreen)
    }

    @Test
    fun compactViewportKeepsPhoneLandscapeSingleColumnAndTabletsWide() {
        assertTrue(isCompactViewport(412f, 915f))
        assertTrue(isCompactViewport(915f, 412f))
        assertFalse(isWideStageViewport(915f, 412f))
        assertTrue(isCompactLandscapeViewport(915f, 412f))
        assertFalse(isCompactLandscapeViewport(412f, 915f))

        assertFalse(isCompactViewport(1280f, 676f))
        assertTrue(isWideStageViewport(1280f, 676f))
        assertFalse(isCompactLandscapeViewport(1280f, 676f))

        assertFalse(isCompactViewport(834f, 1210f))
        assertFalse(isCompactLandscapeViewport(834f, 1210f))
    }

    @Test
    fun twoFingerGesturesDisambiguateScrollPinchAndRightClick() {
        assertEquals(DesktopTwoFingerGestureKind.PENDING, DesktopTwoFingerGesture.classify(4f, 5f))
        assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(3f, 14f))
        assertEquals(DesktopTwoFingerGestureKind.PINCH, DesktopTwoFingerGesture.classify(18f, 6f))
        assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(14f, 30f))

        assertTrue(DesktopTwoFingerGesture.isRightClickTap(180L))
        assertTrue(DesktopTwoFingerGesture.isRightClickTap(400L))
        assertFalse(DesktopTwoFingerGesture.isRightClickTap(450L))

        val (dxUp, dyUp) = DesktopTwoFingerGesture.wheelDelta(panDxDp = -10f, panDyDp = -20f)
        assertTrue(dxUp > 0.0)
        assertTrue(dyUp > 0.0)
        val (_, dyClamped) = DesktopTwoFingerGesture.wheelDelta(panDxDp = 0f, panDyDp = -500f)
        assertEquals(120.0, dyClamped, 0.001)
    }

    @Test
    fun singleFingerMovePansWhenZoomedAndDragsAfterLongPress() {
        assertEquals(
            DesktopSingleFingerMoveAction.VIEWPORT_PAN,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = false),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.VIEWPORT_PAN,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = true, longPressDragActive = false),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.MOUSE_DRAG,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = true),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.MOUSE_DRAG,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = false, longPressDragActive = false),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.IGNORE,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = true, longPressDragActive = false),
        )
    }

    @Test
    fun viewportEnsuringVisiblePansZoomedCanvasTowardEdgeCursor() {
        val zoomed = DesktopViewportState(scale = 2f, offsetX = 0f, offsetY = 0f)
        val shifted = zoomed.ensuringVisible(Offset(390f, 300f), boxW = 400f, boxH = 600f, margin = 40f)
        assertTrue(shifted.offsetX < 0f)
        assertEquals(0f, shifted.offsetY, 0.01f)
    }

    @Test
    fun telemetryFormatsFpsAndBitrate() {
        assertEquals("—", DesktopTelemetryFormat.fpsText(60, live = false))
        assertEquals("60 fps", DesktopTelemetryFormat.fpsText(60, live = true))
        assertEquals("—", DesktopTelemetryFormat.bitrateText(2400, live = false))
        assertEquals("0 kbps", DesktopTelemetryFormat.bitrateText(0, live = true))
        assertEquals("480 kbps", DesktopTelemetryFormat.bitrateText(480, live = true))
        assertEquals("2.4 Mbps", DesktopTelemetryFormat.bitrateText(2400, live = true))
    }
}
