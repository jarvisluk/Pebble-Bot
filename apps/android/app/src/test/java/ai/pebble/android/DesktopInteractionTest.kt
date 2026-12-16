package ai.pebble.android
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopDoubleTapTracker
import ai.pebble.android.ui.desktop.DesktopHardwareKeyMapper
import ai.pebble.android.ui.desktop.DesktopHeldInputState
import ai.pebble.android.ui.desktop.DesktopLandscapeFullscreenState
import ai.pebble.android.ui.desktop.DesktopMouseWheel
import ai.pebble.android.ui.desktop.DesktopPointerButtonTracker
import ai.pebble.android.ui.desktop.DesktopQuickShortcut
import ai.pebble.android.ui.desktop.DesktopSingleFingerGesture
import ai.pebble.android.ui.desktop.DesktopSingleFingerMoveAction
import ai.pebble.android.ui.desktop.DesktopStickyModifiers
import ai.pebble.android.ui.desktop.DesktopTelemetryFormat
import ai.pebble.android.ui.desktop.DesktopTwoFingerGesture
import ai.pebble.android.ui.desktop.DesktopTwoFingerGestureKind
import ai.pebble.android.ui.desktop.DesktopViewportState
import ai.pebble.android.ui.desktop.DesktopVirtualCursorState
import ai.pebble.android.ui.desktop.MappedDesktopPoint
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.desktop.resolveDesktopViewportCap
import android.view.KeyEvent as AndroidKeyEvent
import android.view.MotionEvent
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
    @Test fun viewportZoomPreservesAnchorAndRoundTripsCoordinates() { val boxW = 400f; val boxH = 800f; val anchor = Offset(120f, 260f); val zoomed = DesktopViewportState().applyingZoom(factor = 2.5f, anchorX = anchor.x, anchorY = anchor.y, panDx = 0f, panDy = 0f, boxW = boxW, boxH = boxH); assertTrue(zoomed.isZoomed); assertEquals(2.5f, zoomed.scale, 0.001f); val contentPt = zoomed.viewportToContent(anchor, boxW, boxH); assertEquals(anchor.x, contentPt.x, 0.5f); assertEquals(anchor.y, contentPt.y, 0.5f); val roundTrip = zoomed.contentToViewport(contentPt, boxW, boxH); assertEquals(anchor.x, roundTrip.x, 0.5f); assertEquals(anchor.y, roundTrip.y, 0.5f) }; @Test fun viewportClampsBoundsAndSnapsNearOne() { val clamped = DesktopViewportState(scale = 2f, offsetX = 999f, offsetY = -999f).clamped(400f, 600f); assertEquals(200f, clamped.offsetX, 0.01f); assertEquals(-300f, clamped.offsetY, 0.01f); val snapped = DesktopViewportState(scale = 1.02f, offsetX = 10f, offsetY = -10f).snappedAfterGesture(400f, 600f); assertFalse(snapped.isZoomed); assertEquals(1f, snapped.scale, 0.001f); assertEquals(0f, snapped.offsetX, 0.001f); assertEquals(0f, snapped.offsetY, 0.001f) }; @Test fun virtualCursorMovesAndClampsNormalizedRange() { val start = DesktopVirtualCursorState(nx = 0.5, ny = 0.5); val moved = start.movedBy(dxPx = 5000f, dyPx = -5000f, boxW = 400f, boxH = 600f, viewportScale = 1f, density = 2f); assertEquals(1.0, moved.nx, 0.0001); assertEquals(0.0, moved.ny, 0.0001) }
    @Test fun virtualCursorUsesFittedContentAspectRatioInPortraitAndNormalizesFrameRate() {
        val boxW = 1080f
        val boxH = 2200f
        val imgW = 1440f
        val imgH = 900f
        val (dw, dh) = DesktopViewportState.fittedContentSize(boxW, boxH, imgW, imgH)
        val diag = DesktopVirtualCursorState(nx = 0.5, ny = 0.5).movedBy(dxPx = 120f, dyPx = 120f, boxW = boxW, boxH = boxH, viewportScale = 1f, density = 3f, imageW = imgW, imageH = imgH, dtSec = 1.0 / 60.0)
        val screenDx = (diag.nx - 0.5) * dw
        val screenDy = (diag.ny - 0.5) * dh
        assertEquals(screenDx, screenDy, 0.01)
        var c120 = DesktopVirtualCursorState(nx = 0.2, ny = 0.2)
        repeat(2) { c120 = c120.movedBy(dxPx = 6f, dyPx = 0f, boxW = boxW, boxH = boxH, viewportScale = 1f, density = 3f, imageW = imgW, imageH = imgH, dtSec = 1.0 / 120.0) }
        val c60 = DesktopVirtualCursorState(nx = 0.2, ny = 0.2).movedBy(dxPx = 12f, dyPx = 0f, boxW = boxW, boxH = boxH, viewportScale = 1f, density = 3f, imageW = imgW, imageH = imgH, dtSec = 1.0 / 60.0)
        assertEquals(c60.nx, c120.nx, 0.0001)
    }
    @Test fun stickyModifiersExtractSingleCharShortcutDelta() { assertEquals("c" to "KeyC", DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "c")); assertEquals("a" to "KeyA", DesktopStickyModifiers.shortcutKeyFromTypedDelta("hi", "hiA")); assertEquals("5" to "Digit5", DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "5")); assertNull(DesktopStickyModifiers.shortcutKeyFromTypedDelta("", "ab")); assertNull(DesktopStickyModifiers.shortcutKeyFromTypedDelta("a", "")) }
    @Test fun doubleTapTrackerDetectsSingleDoubleAndTripleClick() {
        val tracker = DesktopDoubleTapTracker(maxIntervalMs = 320L, maxDistancePx = 40f)
        assertEquals(1, tracker.recordTap(Offset(100f, 100f), 1000L))
        assertTrue(tracker.isWithinTapDragWindow(Offset(110f, 105f), 1200L))
        assertEquals(2, tracker.recordTap(Offset(110f, 105f), 1200L))
        assertEquals(3, tracker.recordTap(Offset(112f, 106f), 1350L))
        assertEquals(1, tracker.recordTap(Offset(112f, 106f), 1400L))
        assertEquals(1, tracker.recordTap(Offset(300f, 300f), 1450L))
        assertEquals("click", DesktopSingleFingerGesture.tapEventKind(1))
        assertEquals("double_click", DesktopSingleFingerGesture.tapEventKind(2))
        assertEquals("click", DesktopSingleFingerGesture.tapEventKind(3))
    }
    @Test fun parseControlInputAckParsesEditableFlag() {
        val msg = parseControlTextMessage("""{"type":"input_ack","id":7,"ok":true,"editable":true}""")
        val ack = msg as? DesktopControlMessage.InputAck; assertNotNull(ack); assertEquals(true, ack?.editable)
        val msg2 = parseControlTextMessage("""{"type":"input_ack","id":8,"ok":true}""")
        val ack2 = msg2 as? DesktopControlMessage.InputAck; assertNotNull(ack2); assertNull(ack2?.editable)
    }
    @Test fun viewportClampsAgainstFittedImageContentWithoutBlackVoid() { val boxW = 912f; val boxH = 420f; val imgW = 1440f; val imgH = 900f; val partialZoom = DesktopViewportState(scale = 1.2f, offsetX = 200f, offsetY = 200f).clamped(boxW, boxH, imgW, imgH); assertEquals(0f, partialZoom.offsetX, 0.01f); assertEquals(42f, partialZoom.offsetY, 0.01f); val fullEdgeZoom = DesktopViewportState(scale = 2.0f, offsetX = 999f, offsetY = -999f).clamped(boxW, boxH, imgW, imgH); assertEquals(216f, fullEdgeZoom.offsetX, 0.01f); assertEquals(-210f, fullEdgeZoom.offsetY, 0.01f); val portraitFillZoom = DesktopViewportState(scale = 4.5f, offsetX = 999f, offsetY = 999f).clamped(420f, 912f, imgW, imgH); assertEquals(4.5f, portraitFillZoom.scale, 0.001f); assertEquals(735f, portraitFillZoom.offsetX, 0.1f); assertEquals(134.625f, portraitFillZoom.offsetY, 0.1f) }
    @Test fun landscapeAutoFullscreenRespectsManualOverrideAndDismiss() { val s0 = DesktopLandscapeFullscreenState(); val s1 = s0.onLandscapeChanged(true); assertTrue(s1.isFullscreen); assertTrue(s1.autoEnteredByLandscape); val s2 = s1.onLandscapeChanged(false); assertFalse(s2.isFullscreen); assertFalse(s2.autoEnteredByLandscape); val dismissed = s1.onUserSetFullscreen(false, inCompactLandscape = true); assertFalse(dismissed.isFullscreen); assertTrue(dismissed.dismissedLandscapeAuto); assertFalse(dismissed.onLandscapeChanged(true).isFullscreen); val afterPortrait = dismissed.onLandscapeChanged(false); assertFalse(afterPortrait.dismissedLandscapeAuto); assertTrue(afterPortrait.onLandscapeChanged(true).isFullscreen); val manual = s0.onUserSetFullscreen(true, inCompactLandscape = false); assertTrue(manual.onLandscapeChanged(true).onLandscapeChanged(false).isFullscreen) }; @Test fun compactViewportKeepsPhoneLandscapeSingleColumnAndTabletsWide() { assertTrue(isCompactViewport(412f, 915f)); assertFalse(isCompactViewport(915f, 412f)); assertFalse(isWideStageViewport(915f, 412f)); assertTrue(isCompactLandscapeViewport(915f, 412f)); assertFalse(isCompactLandscapeViewport(412f, 915f)); assertFalse(isCompactViewport(1280f, 676f)); assertTrue(isWideStageViewport(1280f, 676f)); assertFalse(isCompactLandscapeViewport(1280f, 676f)); assertFalse(isCompactViewport(834f, 1210f)); assertFalse(isCompactLandscapeViewport(834f, 1210f)) }
    @Test fun twoFingerGesturesDisambiguateScrollPinchAndRightClick() { assertEquals(DesktopTwoFingerGestureKind.PENDING, DesktopTwoFingerGesture.classify(4f, 5f)); assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(3f, 14f)); assertEquals(DesktopTwoFingerGestureKind.PINCH, DesktopTwoFingerGesture.classify(18f, 6f)); assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(14f, 30f)); assertTrue(DesktopTwoFingerGesture.isRightClickTap(180L)); assertTrue(DesktopTwoFingerGesture.isRightClickTap(400L)); assertFalse(DesktopTwoFingerGesture.isRightClickTap(450L)); val (dxUp, dyUp) = DesktopTwoFingerGesture.wheelDelta(panDxDp = -10f, panDyDp = -20f); assertTrue(dxUp > 0.0); assertTrue(dyUp > 0.0); val (_, dyClamped) = DesktopTwoFingerGesture.wheelDelta(panDxDp = 0f, panDyDp = -500f); assertEquals(120.0, dyClamped, 0.001) }
    @Test fun singleFingerMovePansWhenZoomedAndDragsAfterLongPress() { assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = true, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.MOUSE_DRAG, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = true)); assertEquals(DesktopSingleFingerMoveAction.MOUSE_DRAG, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = false, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.IGNORE, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = true, longPressDragActive = false)) }
    @Test fun viewportEnsuringVisiblePansZoomedCanvasTowardEdgeCursor() { val zoomed = DesktopViewportState(scale = 2f, offsetX = 0f, offsetY = 0f); val shifted = zoomed.ensuringVisible(Offset(390f, 300f), boxW = 400f, boxH = 600f, margin = 40f); assertTrue(shifted.offsetX < 0f); assertEquals(0f, shifted.offsetY, 0.01f) }; @Test fun telemetryFormatsFpsAndBitrate() { assertEquals("—", DesktopTelemetryFormat.fpsText(60, live = false)); assertEquals("60 fps", DesktopTelemetryFormat.fpsText(60, live = true)); assertEquals("—", DesktopTelemetryFormat.bitrateText(2400, live = false)); assertEquals("0 kbps", DesktopTelemetryFormat.bitrateText(0, live = true)); assertEquals("480 kbps", DesktopTelemetryFormat.bitrateText(480, live = true)); assertEquals("2.4 Mbps", DesktopTelemetryFormat.bitrateText(2400, live = true)) }
    @Test fun desktopViewportCapUnlocks4KForUltraOnWifiAndCellular() {
        assertEquals(3840 to 2160, resolveDesktopViewportCap(widthPixels = 1080, heightPixels = 2340, preset = "ultra", isCellular = true))
        assertEquals(3840 to 2160, resolveDesktopViewportCap(widthPixels = 1080, heightPixels = 2340, preset = "ultra", isCellular = false))
        assertEquals(3840 to 2160, resolveDesktopViewportCap(widthPixels = 3840, heightPixels = 2160, preset = "ULTRA", isCellular = true))
        assertEquals(4096 to 2160, resolveDesktopViewportCap(widthPixels = 4096, heightPixels = 2160, preset = "ultra", isCellular = false))
        assertEquals(1920 to 1080, resolveDesktopViewportCap(widthPixels = 3840, heightPixels = 2160, preset = "auto", isCellular = true))
        assertEquals(1920 to 1080, resolveDesktopViewportCap(widthPixels = 2560, heightPixels = 1440, preset = "high", isCellular = true))
        assertEquals(2560 to 1600, resolveDesktopViewportCap(widthPixels = 3840, heightPixels = 2160, preset = "auto", isCellular = false))
        assertEquals(2560 to 1440, resolveDesktopViewportCap(widthPixels = 2560, heightPixels = 1440, preset = "high", isCellular = false))
    }
    @Test fun directMoveSupportsTapDragAndDragLockWhenZoomed() {
        assertEquals(
            DesktopSingleFingerMoveAction.MOUSE_DRAG,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = false, tapDragArmed = true),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.MOUSE_DRAG,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = false, dragLocked = true),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.IGNORE,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = true, longPressDragActive = false, dragLocked = true),
        )
    }
    @Test fun pointerButtonTrackerHandlesPrimarySecondaryMiddleX1X2AndStylus() {
        val tracker = DesktopPointerButtonTracker()
        val leftDown = tracker.update(DesktopPointerButtonTracker.maskFromButtons(primary = true))
        assertEquals(listOf("left"), leftDown.pressed)
        assertTrue(leftDown.released.isEmpty())
        assertTrue(tracker.isAnyHeld)

        val chord = tracker.update(
            DesktopPointerButtonTracker.maskFromButtons(primary = true, back = true, forward = true),
        )
        assertEquals(listOf("x1", "x2"), chord.pressed)
        assertTrue(chord.released.isEmpty())

        val releasedLeft = tracker.update(DesktopPointerButtonTracker.maskFromButtons(back = true, forward = true))
        assertTrue(releasedLeft.pressed.isEmpty())
        assertEquals(listOf("left"), releasedLeft.released)

        val allReleased = tracker.releaseAll()
        assertEquals(listOf("x1", "x2"), allReleased)
        assertFalse(tracker.isAnyHeld)

        val stylusMask = DesktopPointerButtonTracker.maskFromMotionEventState(
            MotionEvent.BUTTON_STYLUS_PRIMARY or MotionEvent.BUTTON_STYLUS_SECONDARY or MotionEvent.BUTTON_BACK,
        )
        val stylusDown = tracker.update(stylusMask)
        assertEquals(listOf("right", "middle", "x1"), stylusDown.pressed)
    }
    @Test fun mouseWheelComputes2DScrollDeltasAndClamps() {
        val (dx, dy) = DesktopMouseWheel.wheelDelta(scrollDeltaX = -1.5f, scrollDeltaY = 2.0f)
        assertEquals(-72.0, dx, 0.001)
        assertEquals(96.0, dy, 0.001)
        val (dxClamp, dyClamp) = DesktopMouseWheel.wheelDelta(scrollDeltaX = 100f, scrollDeltaY = -100f)
        assertEquals(240.0, dxClamp, 0.001)
        assertEquals(-240.0, dyClamp, 0.001)
    }
    @Test fun heldInputStateReleasesAllButtonsAndKeysOnPauseOrBlur() {
        val held = DesktopHeldInputState()
        held.markButtonDown("left")
        held.markButtonDown("x1")
        held.markKeyDown("Control", "ControlLeft")
        held.markKeyDown("c", "KeyC")
        assertTrue(held.hasHeldInputs)

        val pt = MappedDesktopPoint(x = 640.0, y = 360.0, nx = 0.5, ny = 0.5)
        val events = held.releaseAll(pt)
        assertFalse(held.hasHeldInputs)
        assertEquals(4, events.size)
        assertEquals("up", events[0].kind)
        assertEquals("left", events[0].button)
        assertEquals(0.5, events[0].nx ?: 0.0, 0.001)
        assertEquals("up", events[1].kind)
        assertEquals("x1", events[1].button)
        assertEquals("keyup", events[2].kind)
        assertEquals("ControlLeft", events[2].code)
        assertEquals("keyup", events[3].kind)
        assertEquals("KeyC", events[3].code)
        assertTrue(held.releaseAll(pt).isEmpty())
    }
    @Test fun hardwareKeyMapperTranslatesStandardKeysAndIgnoresSystemKeys() {
        assertEquals("a" to "KeyA", DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_A, shiftPressed = false))
        assertEquals("A" to "KeyA", DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_A, shiftPressed = true))
        assertEquals("F5" to "F5", DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_F5))
        assertEquals("ArrowUp" to "ArrowUp", DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_DPAD_UP))
        assertEquals("Escape" to "Escape", DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_ESCAPE))
        assertNull(DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_BACK))
        assertNull(DesktopHardwareKeyMapper.mapAndroidKeyCode(AndroidKeyEvent.KEYCODE_VOLUME_UP))
    }
    @Test fun viewportActualSizeAndQuickShortcutsAreConsistent() {
        val actual = DesktopViewportState.actualSize(boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f)
        assertTrue(actual.isZoomed)
        assertEquals(2f, actual.scale, 0.01f)
        val macShortcuts = DesktopQuickShortcut.defaults(isRemoteMac = true)
        val winShortcuts = DesktopQuickShortcut.defaults(isRemoteMac = false)
        assertTrue(macShortcuts.any { it.id == "ctrl_alt_del" && it.modifiers.ctrl && it.modifiers.alt && it.code == "Delete" })
        assertTrue(macShortcuts.any { it.id == "launcher" && it.modifiers.meta && it.code == "Space" })
        assertTrue(winShortcuts.any { it.id == "copy" && it.modifiers.ctrl && !it.modifiers.meta })
    }
    @Test fun pendingMoveActionFlushesBeforeUpAndCoordlessEvents() {
        val upWithCoord = ai.pebble.android.ui.desktop.DesktopControlInputEvent(kind = "up", nx = 0.6, ny = 0.4, x = 600.0, y = 400.0, button = "left")
        val mouseUpWithCoord = ai.pebble.android.ui.desktop.DesktopControlInputEvent(kind = "mouse_up", nx = 0.6, ny = 0.4, button = "left")
        val keyDown = ai.pebble.android.ui.desktop.DesktopControlInputEvent(kind = "keydown", key = "a", code = "KeyA")
        val downWithCoord = ai.pebble.android.ui.desktop.DesktopControlInputEvent(kind = "down", nx = 0.2, ny = 0.3, button = "left")
        assertEquals(
            ai.pebble.android.ui.desktop.DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            ai.pebble.android.ui.desktop.DesktopControlClient.pendingMoveActionForDiscrete(upWithCoord),
        )
        assertEquals(
            ai.pebble.android.ui.desktop.DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            ai.pebble.android.ui.desktop.DesktopControlClient.pendingMoveActionForDiscrete(mouseUpWithCoord),
        )
        assertEquals(
            ai.pebble.android.ui.desktop.DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            ai.pebble.android.ui.desktop.DesktopControlClient.pendingMoveActionForDiscrete(keyDown),
        )
        assertEquals(
            ai.pebble.android.ui.desktop.DesktopControlClient.PendingMoveAction.DROP,
            ai.pebble.android.ui.desktop.DesktopControlClient.pendingMoveActionForDiscrete(downWithCoord),
        )
    }
}
