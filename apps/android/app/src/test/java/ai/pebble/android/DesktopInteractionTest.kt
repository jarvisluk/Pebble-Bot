package ai.pebble.android
import ai.pebble.android.ui.desktop.DesktopAudioProtocol
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopCursorIconMapper
import ai.pebble.android.ui.desktop.DesktopDoubleTapTracker
import ai.pebble.android.ui.desktop.DesktopGestureMode
import ai.pebble.android.ui.desktop.DesktopHardwareKeyMapper
import ai.pebble.android.ui.desktop.DesktopHeldInputState
import ai.pebble.android.ui.desktop.DesktopInputPolicy
import ai.pebble.android.ui.desktop.DesktopKeyRemapMode
import ai.pebble.android.ui.desktop.DesktopLandscapeFullscreenState
import ai.pebble.android.ui.desktop.DesktopMouseWheel
import ai.pebble.android.ui.desktop.DesktopPointerButtonTracker
import ai.pebble.android.ui.desktop.DesktopQuickShortcut
import ai.pebble.android.ui.desktop.DesktopSingleFingerGesture
import ai.pebble.android.ui.desktop.DesktopSingleFingerMoveAction
import ai.pebble.android.ui.desktop.DesktopStickyModifiers
import ai.pebble.android.ui.desktop.DesktopStylusExtractor
import ai.pebble.android.ui.desktop.DesktopTelemetryFormat
import ai.pebble.android.ui.desktop.DesktopThreeFingerGesture
import ai.pebble.android.ui.desktop.DesktopTwoFingerGesture
import ai.pebble.android.ui.desktop.DesktopTwoFingerGestureKind
import ai.pebble.android.ui.desktop.DesktopViewportState
import ai.pebble.android.ui.desktop.DesktopVirtualCursorState
import ai.pebble.android.ui.desktop.MappedDesktopPoint
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.desktop.parseRemoteDesktopFilesJson
import ai.pebble.android.ui.desktop.resolveDesktopViewportCap
import android.view.KeyEvent as AndroidKeyEvent
import android.view.MotionEvent
import android.view.PointerIcon as AndroidPointerIcon
import ai.pebble.android.ui.nav.isCompactLandscapeViewport
import ai.pebble.android.ui.nav.isCompactViewport
import ai.pebble.android.ui.nav.isWideStageViewport
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.key.Key
import ai.pebble.android.ui.desktop.resolveHiddenImePreviewKey
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
class DesktopInteractionTest {
    @Test fun viewportZoomPreservesAnchorAndRoundTripsCoordinates() { val boxW = 400f; val boxH = 800f; val anchor = Offset(120f, 260f); val zoomed = DesktopViewportState().applyingZoom(factor = 2.5f, anchorX = anchor.x, anchorY = anchor.y, panDx = 0f, panDy = 0f, boxW = boxW, boxH = boxH); assertTrue(zoomed.isZoomed); assertEquals(2.5f, zoomed.scale, 0.001f); val contentPt = zoomed.viewportToContent(anchor, boxW, boxH); assertEquals(anchor.x, contentPt.x, 0.5f); assertEquals(anchor.y, contentPt.y, 0.5f); val roundTrip = zoomed.contentToViewport(contentPt, boxW, boxH); assertEquals(anchor.x, roundTrip.x, 0.5f); assertEquals(anchor.y, roundTrip.y, 0.5f) }; @Test fun viewportClampsBoundsAndSnapsNearOne() { val clamped = DesktopViewportState(scale = 2f, offsetX = 999f, offsetY = -999f).clamped(400f, 600f); assertEquals(512f, clamped.offsetX, 0.5f); assertEquals(-792f, clamped.offsetY, 0.5f); val snapped = DesktopViewportState(scale = 1.02f, offsetX = 10f, offsetY = -10f).snappedAfterGesture(400f, 600f); assertFalse(snapped.isZoomed); assertTrue(snapped.isPanned); assertEquals(1f, snapped.scale, 0.001f); assertEquals(10f, snapped.offsetX, 0.001f); assertEquals(-10f, snapped.offsetY, 0.001f) }; @Test fun virtualCursorMovesAndClampsNormalizedRange() { val start = DesktopVirtualCursorState(nx = 0.5, ny = 0.5); val moved = start.movedBy(dxPx = 5000f, dyPx = -5000f, boxW = 400f, boxH = 600f, viewportScale = 1f, density = 2f); assertEquals(1.0, moved.nx, 0.0001); assertEquals(0.0, moved.ny, 0.0001) }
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
    @Test fun viewportClampsAgainstFittedImageContentWithoutBlackVoid() { val boxW = 912f; val boxH = 420f; val imgW = 1440f; val imgH = 900f; val oneX = DesktopViewportState(scale = 1.0f, offsetX = 999f, offsetY = -999f).clamped(boxW, boxH, imgW, imgH, bottomInsetPx = 280f); assertTrue(oneX.isPanned); assertTrue(oneX.isTransformed); assertTrue(oneX.offsetX > 500f); assertTrue(oneX.offsetY < -600f); val partialZoom = DesktopViewportState(scale = 1.2f, offsetX = 200f, offsetY = 200f).clamped(boxW, boxH, imgW, imgH); assertEquals(200f, partialZoom.offsetX, 0.01f); assertEquals(200f, partialZoom.offsetY, 0.01f); val fullEdgeZoom = DesktopViewportState(scale = 2.0f, offsetX = 9999f, offsetY = -9999f).clamped(boxW, boxH, imgW, imgH); assertEquals(927.36f, fullEdgeZoom.offsetX, 0.5f); assertEquals(-554.4f, fullEdgeZoom.offsetY, 0.5f); val portraitFillZoom = DesktopViewportState(scale = 4.5f, offsetX = 9999f, offsetY = 9999f).clamped(420f, 912f, imgW, imgH); assertEquals(4.5f, portraitFillZoom.scale, 0.001f); assertTrue(portraitFillZoom.offsetX > 1000f); assertTrue(portraitFillZoom.offsetY > 800f) }
    @Test fun landscapeAutoFullscreenRespectsManualOverrideAndDismiss() { val s0 = DesktopLandscapeFullscreenState(); val s1 = s0.onLandscapeChanged(true); assertTrue(s1.isFullscreen); assertTrue(s1.autoEnteredByLandscape); val s2 = s1.onLandscapeChanged(false); assertFalse(s2.isFullscreen); assertFalse(s2.autoEnteredByLandscape); val dismissed = s1.onUserSetFullscreen(false, inCompactLandscape = true); assertFalse(dismissed.isFullscreen); assertTrue(dismissed.dismissedLandscapeAuto); assertFalse(dismissed.onLandscapeChanged(true).isFullscreen); val afterPortrait = dismissed.onLandscapeChanged(false); assertFalse(afterPortrait.dismissedLandscapeAuto); assertTrue(afterPortrait.onLandscapeChanged(true).isFullscreen); val manual = s0.onUserSetFullscreen(true, inCompactLandscape = false); assertTrue(manual.onLandscapeChanged(true).onLandscapeChanged(false).isFullscreen) }; @Test fun compactViewportKeepsPhoneLandscapeSingleColumnAndTabletsWide() { assertTrue(isCompactViewport(412f, 915f)); assertFalse(isCompactViewport(915f, 412f)); assertFalse(isWideStageViewport(915f, 412f)); assertTrue(isCompactLandscapeViewport(915f, 412f)); assertFalse(isCompactLandscapeViewport(412f, 915f)); assertFalse(isCompactViewport(1280f, 676f)); assertTrue(isWideStageViewport(1280f, 676f)); assertFalse(isCompactLandscapeViewport(1280f, 676f)); assertFalse(isCompactViewport(834f, 1210f)); assertFalse(isCompactLandscapeViewport(834f, 1210f)) }
    @Test fun twoFingerGesturesDisambiguateScrollPinchAndRightClick() { assertEquals(DesktopTwoFingerGestureKind.PENDING, DesktopTwoFingerGesture.classify(4f, 5f)); assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(3f, 14f)); assertEquals(DesktopTwoFingerGestureKind.PINCH, DesktopTwoFingerGesture.classify(18f, 6f)); assertEquals(DesktopTwoFingerGestureKind.SCROLL, DesktopTwoFingerGesture.classify(14f, 30f)); assertTrue(DesktopTwoFingerGesture.isRightClickTap(180L)); assertTrue(DesktopTwoFingerGesture.isRightClickTap(400L)); assertFalse(DesktopTwoFingerGesture.isRightClickTap(450L)); val (dxUp, dyUp) = DesktopTwoFingerGesture.wheelDelta(panDxDp = -10f, panDyDp = -20f); assertTrue(dxUp > 0.0); assertTrue(dyUp > 0.0); val (_, dyClamped) = DesktopTwoFingerGesture.wheelDelta(panDxDp = 0f, panDyDp = -500f); assertEquals(120.0, dyClamped, 0.001) }
    @Test fun singleFingerMovePansWhenZoomedAndDragsAfterLongPress() { assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = true, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.MOUSE_DRAG, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = false, longPressDragActive = true)); assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = false, longPressDragActive = false)); assertEquals(DesktopSingleFingerMoveAction.VIEWPORT_PAN, DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = true, longPressDragActive = false)) }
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

    @Test fun cursorIconMapperMapsAllRemoteCursorShapes() {
        assertEquals(AndroidPointerIcon.TYPE_ARROW, DesktopCursorIconMapper.androidPointerIconType("default"))
        assertEquals(AndroidPointerIcon.TYPE_HAND, DesktopCursorIconMapper.androidPointerIconType("pointer"))
        assertEquals(AndroidPointerIcon.TYPE_TEXT, DesktopCursorIconMapper.androidPointerIconType("text"))
        assertEquals(AndroidPointerIcon.TYPE_TEXT, DesktopCursorIconMapper.androidPointerIconType("i-beam"))
        assertEquals(AndroidPointerIcon.TYPE_GRAB, DesktopCursorIconMapper.androidPointerIconType("grab"))
        assertEquals(AndroidPointerIcon.TYPE_GRABBING, DesktopCursorIconMapper.androidPointerIconType("grabbing"))
        assertEquals(AndroidPointerIcon.TYPE_HORIZONTAL_DOUBLE_ARROW, DesktopCursorIconMapper.androidPointerIconType("ew-resize"))
        assertEquals(AndroidPointerIcon.TYPE_VERTICAL_DOUBLE_ARROW, DesktopCursorIconMapper.androidPointerIconType("ns-resize"))
        assertEquals(AndroidPointerIcon.TYPE_CROSSHAIR, DesktopCursorIconMapper.androidPointerIconType("crosshair"))
        assertEquals(AndroidPointerIcon.TYPE_NO_DROP, DesktopCursorIconMapper.androidPointerIconType("not-allowed"))
        assertEquals(AndroidPointerIcon.TYPE_WAIT, DesktopCursorIconMapper.androidPointerIconType("wait"))
        assertEquals(AndroidPointerIcon.TYPE_NULL, DesktopCursorIconMapper.androidPointerIconType("none"))
        assertEquals(AndroidPointerIcon.TYPE_ARROW, DesktopCursorIconMapper.androidPointerIconType("unknown_shape"))
    }

    @Test fun audioProtocolDecodes24kHzMonoPcmHeaderAndRejectsMalformedFrames() {
        // 16-byte header: ver=2, codec=1, ch=1, 0, sampleRate=24000 (0x00005DC0), ptsUs=1_000_000 (0x00000000000F4240)
        val pcmPayload = ByteArray(960) // 20ms @ 24kHz mono 16-bit
        val frame = ByteArray(DesktopAudioProtocol.HEADER_SIZE + pcmPayload.size)
        frame[0] = 2
        frame[1] = 1
        frame[2] = 1
        frame[3] = 0
        frame[4] = 0x00; frame[5] = 0x00; frame[6] = 0x5D; frame[7] = 0xC0.toByte()
        frame[13] = 0x0F; frame[14] = 0x42; frame[15] = 0x40
        val hdr = DesktopAudioProtocol.parseHeader(frame)
        assertNotNull(hdr)
        hdr!!
        assertEquals(2, hdr.ver)
        assertEquals(1, hdr.codec)
        assertEquals(1, hdr.channels)
        assertEquals(24_000, hdr.sampleRate)
        assertEquals(1_000_000L, hdr.ptsUs)
        assertEquals(16, hdr.payloadOffset)
        assertEquals(960, hdr.payloadLength)

        assertNull(DesktopAudioProtocol.parseHeader(ByteArray(15)))
        assertNull(DesktopAudioProtocol.parseHeader(frame.copyOf().apply { this[0] = 1 }))
        assertNull(DesktopAudioProtocol.parseHeader(frame.copyOf().apply { this[1] = 2 }))
        assertNull(DesktopAudioProtocol.parseHeader(frame.copyOf().apply { this[2] = 0 }))
        assertNull(DesktopAudioProtocol.parseHeader(frame.copyOf(17))) // odd PCM byte count
        assertEquals(
            "wss://hub.example.com/api/desktop/v2/audio/ws?target=local",
            DesktopAudioProtocol.makeAudioWsUrl("https://hub.example.com/", "local"),
        )
    }

    @Test fun keyRemapModesHandleAutoSwapAndRawForMacAndNonMac() {
        val ctrlOnly = DesktopStickyModifiers(ctrl = true)
        val (kAutoMac, cAutoMac, mAutoMac) = DesktopHardwareKeyMapper.remapKeyAndModifiers(
            key = "c",
            code = "KeyC",
            modifiers = ctrlOnly,
            remapMode = DesktopKeyRemapMode.AUTO,
            isRemoteMac = true,
        )
        assertEquals("c", kAutoMac)
        assertEquals("KeyC", cAutoMac)
        assertTrue(mAutoMac.meta)
        assertFalse(mAutoMac.ctrl)

        val (_, _, mAutoWin) = DesktopHardwareKeyMapper.remapKeyAndModifiers(
            key = "c",
            code = "KeyC",
            modifiers = ctrlOnly,
            remapMode = DesktopKeyRemapMode.AUTO,
            isRemoteMac = false,
        )
        assertTrue(mAutoWin.ctrl)
        assertFalse(mAutoWin.meta)

        val (kSwapMod, cSwapMod, mSwapMod) = DesktopHardwareKeyMapper.remapKeyAndModifiers(
            key = "Control",
            code = "ControlLeft",
            modifiers = ctrlOnly,
            remapMode = DesktopKeyRemapMode.SWAP_CMD_CTRL,
            isRemoteMac = false,
        )
        assertEquals("Meta", kSwapMod)
        assertEquals("MetaLeft", cSwapMod)
        assertTrue(mSwapMod.meta)
        assertFalse(mSwapMod.ctrl)

        val (_, _, mRawMac) = DesktopHardwareKeyMapper.remapKeyAndModifiers(
            key = "c",
            code = "KeyC",
            modifiers = ctrlOnly,
            remapMode = DesktopKeyRemapMode.RAW,
            isRemoteMac = true,
        )
        assertTrue(mRawMac.ctrl)
        assertFalse(mRawMac.meta)

        val swappedMacShortcuts = DesktopQuickShortcut.defaults(isRemoteMac = true, remapMode = DesktopKeyRemapMode.SWAP_CMD_CTRL)
        assertTrue(swappedMacShortcuts.any { it.id == "copy" && it.modifiers.ctrl && !it.modifiers.meta })
        assertEquals(DesktopKeyRemapMode.SWAP_CMD_CTRL, DesktopKeyRemapMode.AUTO.next())
        assertEquals(DesktopKeyRemapMode.RAW, DesktopKeyRemapMode.SWAP_CMD_CTRL.next())
        assertEquals(DesktopKeyRemapMode.AUTO, DesktopKeyRemapMode.RAW.next())
    }

    @Test fun threeFingerGestureClassifiesDirectionalSwipes() {
        assertNull(DesktopThreeFingerGesture.classifySwipe(20f, 10f))
        assertEquals("swipe_right", DesktopThreeFingerGesture.classifySwipe(60f, 12f))
        assertEquals("swipe_left", DesktopThreeFingerGesture.classifySwipe(-55f, -10f))
        assertEquals("mission_control", DesktopThreeFingerGesture.classifySwipe(8f, -50f))
        assertEquals("app_expose", DesktopThreeFingerGesture.classifySwipe(-10f, 52f))
        assertEquals("remote_gestures", DesktopGestureMode.REMOTE_GESTURES.wireName)
    }

    @Test fun stylusExtractorComputesPressureAndTiltForPenAndEraserOnly() {
        val pen = DesktopStylusExtractor.fromValues(
            pointerType = "pen",
            pressure = 0.75f,
            tiltRad = (Math.PI / 6.0).toFloat(), // 30 deg -> sin = 0.5
            orientationRad = (Math.PI / 2.0).toFloat(), // pointing right -> sin=1, cos=0
        )
        assertEquals("pen", pen.pointerType)
        assertEquals(0.75, pen.pressure ?: 0.0, 0.001)
        assertEquals(0.5, pen.tiltX ?: 0.0, 0.01)
        assertEquals(0.0, pen.tiltY ?: 0.0, 0.01)

        val eraser = DesktopStylusExtractor.fromValues(
            pointerType = "eraser",
            pressure = 1.4f, // clamped to 1.0
            tiltRad = 0f,
            orientationRad = 0f,
        )
        assertEquals("eraser", eraser.pointerType)
        assertEquals(1.0, eraser.pressure ?: 0.0, 0.001)
        assertEquals(0.0, eraser.tiltX ?: 0.0, 0.001)
        assertEquals(0.0, eraser.tiltY ?: 0.0, 0.001)

        val mouse = DesktopStylusExtractor.fromValues("mouse", pressure = 1.0f, tiltRad = 0.5f, orientationRad = 0.2f)
        assertEquals("mouse", mouse.pointerType)
        assertNull(mouse.pressure)
        assertNull(mouse.tiltX)
        assertNull(mouse.tiltY)
    }

    @Test fun remoteDesktopFilesJsonParsesFilesAndItemsLists() {
        val files = parseRemoteDesktopFilesJson("""{"files":[{"name":"report.pdf","size":2048},{"name":"notes.txt","size":128}]}""")
        assertEquals(2, files.size)
        assertEquals("report.pdf", files[0].name)
        assertEquals(2048L, files[0].size)
        val items = parseRemoteDesktopFilesJson("""[{"name":"photo.png","size":4096}]""")
        assertEquals(1, items.size)
        assertEquals("photo.png", items[0].name)
    }

    @Test fun viewOnlyPolicySuppressesOutgoingInputsAndAutoClipboardPush() {
        assertTrue(DesktopInputPolicy.allowsOutgoingInput(viewOnly = false))
        assertFalse(DesktopInputPolicy.allowsOutgoingInput(viewOnly = true))
        assertTrue(DesktopInputPolicy.allowsAutoClipboardPush(viewOnly = false, autoSyncClipboard = true))
        assertFalse(DesktopInputPolicy.allowsAutoClipboardPush(viewOnly = true, autoSyncClipboard = true))
        assertFalse(DesktopInputPolicy.allowsAutoClipboardPush(viewOnly = false, autoSyncClipboard = false))
        assertEquals(
            DesktopSingleFingerMoveAction.VIEWPORT_PAN,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = true, readOnly = true, longPressDragActive = false),
        )
        assertEquals(
            DesktopSingleFingerMoveAction.VIEWPORT_PAN,
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed = false, readOnly = true, longPressDragActive = false),
        )
    }

    @Test fun swapCmdCtrlAutoEnablesForDarwinAndRemapsModifiersCleanly() {
        assertTrue(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "darwin"))
        assertTrue(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "Darwin"))
        assertFalse(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "windows"))
        assertFalse(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "linux"))
        assertTrue(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.SWAP_CMD_CTRL, "linux"))
        assertFalse(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.RAW, "darwin"))

        val (k1, c1, m1) = DesktopHardwareKeyMapper.remapForSwapCmdCtrl(
            key = "Control",
            code = "ControlLeft",
            modifiers = DesktopStickyModifiers(ctrl = true, shift = true),
            swapCmdCtrl = true,
        )
        assertEquals("Meta", k1)
        assertEquals("MetaLeft", c1)
        assertTrue(m1.meta)
        assertFalse(m1.ctrl)
        assertTrue(m1.shift)

        val (k2, c2, m2) = DesktopHardwareKeyMapper.remapForSwapCmdCtrl(
            key = "Meta",
            code = "MetaRight",
            modifiers = DesktopStickyModifiers(meta = true),
            swapCmdCtrl = true,
        )
        assertEquals("Control", k2)
        assertEquals("ControlRight", c2)
        assertTrue(m2.ctrl)
        assertFalse(m2.meta)

        val (k3, c3, m3) = DesktopHardwareKeyMapper.remapForSwapCmdCtrl(
            key = "Control",
            code = "ControlLeft",
            modifiers = DesktopStickyModifiers(ctrl = true),
            swapCmdCtrl = false,
        )
        assertEquals("Control", k3)
        assertEquals("ControlLeft", c3)
        assertTrue(m3.ctrl)
        assertFalse(m3.meta)
    }

    @Test fun stickyModifierTogglesAndClearStateWorkDeterministically() {
        var mods = DesktopStickyModifiers()
        assertFalse(mods.hasAny)
        mods = mods.toggleCtrl()
        assertTrue(mods.ctrl)
        assertTrue(mods.hasAny)
        mods = mods.toggleAlt().toggleMeta().toggleShift()
        assertTrue(mods.ctrl && mods.alt && mods.meta && mods.shift)
        mods = mods.toggleCtrl()
        assertFalse(mods.ctrl)
        assertTrue(mods.hasAny)
        mods = mods.cleared()
        assertFalse(mods.hasAny)
        assertFalse(mods.ctrl || mods.alt || mods.meta || mods.shift)
    }

    @Test fun viewportActualSizeDetectionAndEdgePanningWorkWhenZoomed() {
        val actual = DesktopViewportState.actualSize(boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f)
        assertTrue(actual.isActualSize(boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f))
        assertFalse(DesktopViewportState().isActualSize(boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f))

        val pannedRight = actual.applyingEdgePan(Offset(955f, 270f), boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f, margin = 48f, maxStepPx = 20f)
        assertTrue(pannedRight.offsetX < 0f)
        assertEquals(0f, pannedRight.offsetY, 0.01f)

        val pannedTopLeft = actual.applyingEdgePan(Offset(4f, 4f), boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f, margin = 48f, maxStepPx = 20f)
        assertTrue(pannedTopLeft.offsetX > 0f)
        assertTrue(pannedTopLeft.offsetY > 0f)

        val centerNoOp = actual.applyingEdgePan(Offset(480f, 270f), boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f, margin = 48f, maxStepPx = 20f)
        assertEquals(actual, centerNoOp)

        val unzoomedNoOp = DesktopViewportState().applyingEdgePan(Offset(2f, 2f), boxW = 960f, boxH = 540f, imageW = 1920f, imageH = 1080f)
        assertEquals(DesktopViewportState(), unzoomedNoOp)
    }

    @Test fun telemetryFormatsRttCleanly() {
        assertEquals("—", DesktopTelemetryFormat.rttText(24, live = false))
        assertEquals("—", DesktopTelemetryFormat.rttText(null, live = true))
        assertEquals("—", DesktopTelemetryFormat.rttText(-1, live = true))
        assertEquals("0 ms", DesktopTelemetryFormat.rttText(0, live = true))
        assertEquals("38 ms", DesktopTelemetryFormat.rttText(38, live = true))
    }

    @Test fun hiddenImePreviewKeyRespectsCompositionGuard() {
        // When IME composition is active, Enter, NumPadEnter, Tab, and Backspace must pass through.
        assertNull(resolveHiddenImePreviewKey(Key.Enter, isComposing = true, isSentinelOnly = true))
        assertNull(resolveHiddenImePreviewKey(Key.NumPadEnter, isComposing = true, isSentinelOnly = true))
        assertNull(resolveHiddenImePreviewKey(Key.Tab, isComposing = true, isSentinelOnly = true))
        assertNull(resolveHiddenImePreviewKey(Key.Backspace, isComposing = true, isSentinelOnly = true))

        assertNull(resolveHiddenImePreviewKey(Key.Enter, isComposing = true, isSentinelOnly = false))
        assertNull(resolveHiddenImePreviewKey(Key.NumPadEnter, isComposing = true, isSentinelOnly = false))
        assertNull(resolveHiddenImePreviewKey(Key.Tab, isComposing = true, isSentinelOnly = false))
        assertNull(resolveHiddenImePreviewKey(Key.Backspace, isComposing = true, isSentinelOnly = false))

        // When not composing, Enter/NumPadEnter/Tab forward directly; Backspace only when sentinel-only.
        assertEquals("Return" to "Enter", resolveHiddenImePreviewKey(Key.Enter, isComposing = false, isSentinelOnly = true))
        assertEquals("Return" to "Enter", resolveHiddenImePreviewKey(Key.Enter, isComposing = false, isSentinelOnly = false))
        assertEquals("Return" to "Enter", resolveHiddenImePreviewKey(Key.NumPadEnter, isComposing = false, isSentinelOnly = true))
        assertEquals("Tab" to "Tab", resolveHiddenImePreviewKey(Key.Tab, isComposing = false, isSentinelOnly = true))
        assertEquals("Tab" to "Tab", resolveHiddenImePreviewKey(Key.Tab, isComposing = false, isSentinelOnly = false))
        assertEquals("Backspace" to "Backspace", resolveHiddenImePreviewKey(Key.Backspace, isComposing = false, isSentinelOnly = true))
        assertNull(resolveHiddenImePreviewKey(Key.Backspace, isComposing = false, isSentinelOnly = false))
        assertNull(resolveHiddenImePreviewKey(Key.A, isComposing = false, isSentinelOnly = true))
    }

    @Test fun mouseWheelLineDeltaAndControlJsonSerializeScrollUnitAndPhases() {
        val (lineDx, lineDy) = DesktopMouseWheel.lineDelta(scrollDeltaX = -1.0f, scrollDeltaY = 2.0f)
        assertEquals(-3.0, lineDx, 0.001)
        assertEquals(6.0, lineDy, 0.001)

        val (tinyDx, tinyDy) = DesktopMouseWheel.lineDelta(scrollDeltaX = 0.05f, scrollDeltaY = 0f)
        assertEquals(1.0, tinyDx, 0.001)
        assertEquals(0.0, tinyDy, 0.001)

        assertTrue(DesktopMouseWheel.shouldStripShift("line", dx = 3.0, dy = 0.0))
        assertFalse(DesktopMouseWheel.shouldStripShift("line", dx = 0.0, dy = 3.0))
        assertFalse(DesktopMouseWheel.shouldStripShift("pixel", dx = 3.0, dy = 0.0))

        val lineEv = ai.pebble.android.ui.desktop.DesktopControlInputEvent(
            kind = "wheel",
            nx = 0.5,
            ny = 0.5,
            dx = 3.0,
            dy = 0.0,
            scrollUnit = "line",
        )
        val lineJson = ai.pebble.android.ui.desktop.buildControlInputJson(11L, lineEv)
        assertTrue(lineJson.contains(""""scrollUnit":"line""""))
        assertEquals("line", lineEv.toMap()["scrollUnit"])

        val phaseEv = ai.pebble.android.ui.desktop.DesktopControlInputEvent(
            kind = "wheel",
            nx = 0.5,
            ny = 0.5,
            dx = 0.0,
            dy = 0.0,
            scrollUnit = "pixel",
            phase = "ended",
            momentumPhase = "none",
        )
        val phaseJson = ai.pebble.android.ui.desktop.buildControlInputJson(12L, phaseEv)
        assertTrue(phaseJson.contains(""""scrollUnit":"pixel""""))
        assertTrue(phaseJson.contains(""""phase":"ended""""))
        assertTrue(phaseJson.contains(""""momentumPhase":"none""""))
        assertEquals("ended", phaseEv.toMap()["phase"])
        assertEquals("none", phaseEv.toMap()["momentumPhase"])
    }
}
