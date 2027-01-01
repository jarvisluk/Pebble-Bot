package ai.pebble.android.ui.desktop

import android.content.Context
import android.view.KeyEvent as AndroidKeyEvent
import android.view.MotionEvent
import android.view.PointerIcon as AndroidPointerIcon
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.path
import androidx.compose.ui.input.pointer.PointerIcon
import androidx.compose.ui.input.pointer.PointerType
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.sin
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.R
import ai.pebble.android.data.PebbleStore
import androidx.annotation.StringRes
import androidx.compose.ui.res.stringResource
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlin.math.hypot
import kotlin.math.roundToInt

@Immutable
data class DesktopViewportState(val scale: Float = MIN_SCALE, val offsetX: Float = 0f, val offsetY: Float = 0f) {
    val isZoomed: Boolean
        get() = scale > 1.01f
    val isPanned: Boolean
        get() = kotlin.math.abs(offsetX) > 0.5f || kotlin.math.abs(offsetY) > 0.5f
    val isTransformed: Boolean
        get() = isZoomed || isPanned
    val zoomPercentText: String
        get() = "${(scale * 100f).roundToInt()}%"

    fun clamped(
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        bottomInsetPx: Float = 0f,
    ): DesktopViewportState {
        val s = scale.coerceIn(MIN_SCALE, MAX_SCALE)
        if (boxW <= 0f || boxH <= 0f) {
            return DesktopViewportState()
        }
        val (fittedW, fittedH) = fittedContentSize(boxW, boxH, imageW, imageH)
        val minVisX = minOf(boxW * 0.22f, 220f)
        val minVisY = minOf(boxH * 0.18f, 220f)
        val maxX = maxOf(0f, (fittedW * s + boxW) / 2f - minVisX)
        val maxDownY = maxOf(0f, (fittedH * s + boxH) / 2f - minVisY)
        val maxUpY = maxDownY + maxOf(0f, bottomInsetPx)
        return DesktopViewportState(
            scale = s,
            offsetX = offsetX.coerceIn(-maxX, maxX),
            offsetY = offsetY.coerceIn(-maxUpY, maxDownY),
        )
    }

    fun applyingZoom(
        factor: Float,
        anchorX: Float,
        anchorY: Float,
        panDx: Float,
        panDy: Float,
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        bottomInsetPx: Float = 0f,
    ): DesktopViewportState {
        if (!factor.isFinite() || factor <= 0f || boxW <= 0f || boxH <= 0f) {
            return clamped(boxW, boxH, imageW, imageH, bottomInsetPx)
        }
        val oldScale = maxOf(MIN_SCALE, scale)
        val nextScale = (oldScale * factor).coerceIn(MIN_SCALE, MAX_SCALE)
        val cx = boxW / 2f
        val cy = boxH / 2f
        val contentX = cx + (anchorX - cx - offsetX) / oldScale
        val contentY = cy + (anchorY - cy - offsetY) / oldScale
        val newAnchorX = anchorX + panDx
        val newAnchorY = anchorY + panDy
        val nextOffX = newAnchorX - cx - (contentX - cx) * nextScale
        val nextOffY = newAnchorY - cy - (contentY - cy) * nextScale
        return DesktopViewportState(nextScale, nextOffX, nextOffY).clamped(boxW, boxH, imageW, imageH, bottomInsetPx)
    }

    fun applyingPan(
        dx: Float,
        dy: Float,
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        bottomInsetPx: Float = 0f,
    ): DesktopViewportState {
        return DesktopViewportState(scale, offsetX + dx, offsetY + dy).clamped(boxW, boxH, imageW, imageH, bottomInsetPx)
    }

    fun snappedAfterGesture(
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        bottomInsetPx: Float = 0f,
    ): DesktopViewportState {
        val nextScale = if (scale < SNAP_THRESHOLD) MIN_SCALE else scale
        return DesktopViewportState(nextScale, offsetX, offsetY).clamped(boxW, boxH, imageW, imageH, bottomInsetPx)
    }

    fun viewportToContent(pos: Offset, boxW: Float, boxH: Float): Offset {
        if (!isTransformed || boxW <= 0f || boxH <= 0f) return pos
        val cx = boxW / 2f
        val cy = boxH / 2f
        return Offset(
            x = cx + (pos.x - cx - offsetX) / scale,
            y = cy + (pos.y - cy - offsetY) / scale,
        )
    }

    fun contentToViewport(pos: Offset, boxW: Float, boxH: Float): Offset {
        if (!isTransformed || boxW <= 0f || boxH <= 0f) return pos
        val cx = boxW / 2f
        val cy = boxH / 2f
        return Offset(
            x = cx + (pos.x - cx) * scale + offsetX,
            y = cy + (pos.y - cy) * scale + offsetY,
        )
    }

    fun ensuringVisible(
        screenPoint: Offset,
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        margin: Float? = null,
    ): DesktopViewportState {
        if (!isTransformed || boxW <= 0f || boxH <= 0f) return this
        val pad = margin ?: minOf(48f, minOf(boxW, boxH) * 0.12f)
        var dx = 0f
        var dy = 0f
        if (screenPoint.x < pad) {
            dx = pad - screenPoint.x
        } else if (screenPoint.x > boxW - pad) {
            dx = (boxW - pad) - screenPoint.x
        }
        if (screenPoint.y < pad) {
            dy = pad - screenPoint.y
        } else if (screenPoint.y > boxH - pad) {
            dy = (boxH - pad) - screenPoint.y
        }
        if (dx == 0f && dy == 0f) return this
        return applyingPan(dx, dy, boxW, boxH, imageW, imageH)
    }

    fun applyingEdgePan(
        screenPoint: Offset,
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        margin: Float? = null,
        maxStepPx: Float = 24f,
    ): DesktopViewportState {
        if (!isTransformed || boxW <= 0f || boxH <= 0f) return this
        val pad = margin ?: minOf(56f, minOf(boxW, boxH) * 0.12f)
        if (pad <= 0f) return this
        val step = maxStepPx.coerceAtLeast(1f)
        var dx = 0f
        var dy = 0f
        if (screenPoint.x < pad) {
            dx = ((pad - screenPoint.x) / pad).coerceIn(0f, 1f) * step
        } else if (screenPoint.x > boxW - pad) {
            dx = -((screenPoint.x - (boxW - pad)) / pad).coerceIn(0f, 1f) * step
        }
        if (screenPoint.y < pad) {
            dy = ((pad - screenPoint.y) / pad).coerceIn(0f, 1f) * step
        } else if (screenPoint.y > boxH - pad) {
            dy = -((screenPoint.y - (boxH - pad)) / pad).coerceIn(0f, 1f) * step
        }
        if (dx == 0f && dy == 0f) return this
        return applyingPan(dx, dy, boxW, boxH, imageW, imageH)
    }

    fun isActualSize(boxW: Float, boxH: Float, imageW: Float, imageH: Float): Boolean {
        if (!isZoomed) return false
        val target = actualSize(boxW, boxH, imageW, imageH)
        return target.isZoomed && abs(scale - target.scale) <= 0.02f
    }

    companion object {
        const val MIN_SCALE = 1f
        const val MAX_SCALE = 6f
        const val SNAP_THRESHOLD = 1.03f

        fun fittedContentSize(boxW: Float, boxH: Float, imageW: Float, imageH: Float): Pair<Float, Float> {
            if (boxW <= 0f || boxH <= 0f) return 0f to 0f
            if (imageW <= 0f || imageH <= 0f) return boxW to boxH
            val fitScale = minOf(boxW / imageW, boxH / imageH)
            return (imageW * fitScale) to (imageH * fitScale)
        }

        fun actualSize(boxW: Float, boxH: Float, imageW: Float, imageH: Float): DesktopViewportState {
            if (boxW <= 0f || boxH <= 0f || imageW <= 0f || imageH <= 0f) return DesktopViewportState()
            val (fittedW, fittedH) = fittedContentSize(boxW, boxH, imageW, imageH)
            if (fittedW <= 0f || fittedH <= 0f) return DesktopViewportState()
            val targetScale = maxOf(imageW / fittedW, imageH / fittedH).coerceIn(MIN_SCALE, MAX_SCALE)
            return DesktopViewportState(scale = targetScale).clamped(boxW, boxH, imageW, imageH)
        }
    }
}

@Immutable
data class DesktopLandscapeFullscreenState(
    val isFullscreen: Boolean = false,
    val autoEnteredByLandscape: Boolean = false,
    val dismissedLandscapeAuto: Boolean = false,
) {
    fun onLandscapeChanged(isCompactLandscapeDesktop: Boolean): DesktopLandscapeFullscreenState {
        if (isCompactLandscapeDesktop) {
            return if (!isFullscreen && !dismissedLandscapeAuto) {
                DesktopLandscapeFullscreenState(isFullscreen = true, autoEnteredByLandscape = true, dismissedLandscapeAuto = false)
            } else {
                this
            }
        }
        return if (isFullscreen && autoEnteredByLandscape) {
            DesktopLandscapeFullscreenState(isFullscreen = false, autoEnteredByLandscape = false, dismissedLandscapeAuto = false)
        } else {
            copy(dismissedLandscapeAuto = false)
        }
    }

    fun onUserSetFullscreen(wantFullscreen: Boolean, inCompactLandscape: Boolean): DesktopLandscapeFullscreenState =
        if (wantFullscreen) {
            DesktopLandscapeFullscreenState(isFullscreen = true, autoEnteredByLandscape = false, dismissedLandscapeAuto = false)
        } else {
            DesktopLandscapeFullscreenState(isFullscreen = false, autoEnteredByLandscape = false, dismissedLandscapeAuto = inCompactLandscape)
        }

    fun reset(): DesktopLandscapeFullscreenState = DesktopLandscapeFullscreenState()
}

@Immutable
data class DesktopVirtualCursorState(val nx: Double = 0.5, val ny: Double = 0.5, val dragging: Boolean = false) {
    fun synced(nx: Double, ny: Double): DesktopVirtualCursorState =
        copy(nx = nx.coerceIn(0.0, 1.0), ny = ny.coerceIn(0.0, 1.0))

    fun movedBy(
        dxPx: Float,
        dyPx: Float,
        boxW: Float,
        boxH: Float,
        viewportScale: Float,
        density: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
        dtSec: Double? = null,
    ): DesktopVirtualCursorState {
        val (cwPx, chPx) = DesktopViewportState.fittedContentSize(boxW, boxH, imageW, imageH)
        val safeDensity = maxOf(density.toDouble(), 1.0)
        val wDp = maxOf(cwPx.toDouble() / safeDensity, 40.0)
        val hDp = maxOf(chPx.toDouble() / safeDensity, 40.0)
        val dxDp = dxPx.toDouble() / safeDensity
        val dyDp = dyPx.toDouble() / safeDensity
        val clampedDt = if (dtSec != null && dtSec.isFinite() && dtSec > 0.0) dtSec.coerceIn(0.004, 0.05) else (1.0 / 60.0)
        val velocity = hypot(dxDp, dyDp) / clampedDt
        val gain = when {
            velocity <= 80.0 -> 1.0
            velocity < 400.0 -> 1.0 + 0.6 * ((velocity - 80.0) / 320.0)
            else -> minOf(2.2, 1.6 + 0.6 * ((velocity - 400.0) / 400.0))
        }
        val damping = maxOf(1.0, if (viewportScale.isFinite()) viewportScale.toDouble() else 1.0)
        return copy(
            nx = (nx + (dxDp * gain) / (wDp * damping)).coerceIn(0.0, 1.0),
            ny = (ny + (dyDp * gain) / (hDp * damping)).coerceIn(0.0, 1.0),
        )
    }

    fun screenOffset(boxW: Float, boxH: Float, meta: DesktopStreamMeta?, viewport: DesktopViewportState): Offset? {
        val m = meta ?: return null
        if (boxW <= 0f || boxH <= 0f || m.imageWidth <= 0 || m.imageHeight <= 0) return null
        val fitScale = minOf(boxW / m.imageWidth.toFloat(), boxH / m.imageHeight.toFloat())
        val dw = m.imageWidth.toFloat() * fitScale
        val dh = m.imageHeight.toFloat() * fitScale
        val contentPt = Offset(
            x = (boxW - dw) / 2f + nx.toFloat() * dw,
            y = (boxH - dh) / 2f + ny.toFloat() * dh,
        )
        return viewport.contentToViewport(contentPt, boxW, boxH)
    }
}

@Immutable
data class DesktopStickyModifiers(
    val ctrl: Boolean = false,
    val alt: Boolean = false,
    val meta: Boolean = false,
    val shift: Boolean = false,
) {
    val hasAny: Boolean
        get() = ctrl || alt || meta || shift

    fun toggleCtrl(): DesktopStickyModifiers = copy(ctrl = !ctrl)
    fun toggleAlt(): DesktopStickyModifiers = copy(alt = !alt)
    fun toggleMeta(): DesktopStickyModifiers = copy(meta = !meta)
    fun toggleShift(): DesktopStickyModifiers = copy(shift = !shift)
    fun cleared(): DesktopStickyModifiers = DesktopStickyModifiers()

    companion object {
        fun shortcutKeyFromTypedDelta(oldText: String, newText: String): Pair<String, String>? {
            if (newText.length != oldText.length + 1 || !newText.startsWith(oldText)) return null
            val ch = newText.last().lowercaseChar()
            return when (ch) {
                in 'a'..'z' -> ch.toString() to "Key${ch.uppercaseChar()}"
                in '0'..'9' -> ch.toString() to "Digit$ch"
                else -> null
            }
        }
    }
}

class DesktopDoubleTapTracker(
    private val maxIntervalMs: Long = 350L,
    private val maxDistancePx: Float = 84f,
    private val maxClicks: Int = 3,
) {
    private var lastTimeMs: Long = -10_000L
    private var lastPos: Offset = Offset.Zero
    private var clickCount: Int = 0

    fun recordTap(pos: Offset, nowMs: Long): Int {
        val dt = nowMs - lastTimeMs
        val dist = hypot((pos.x - lastPos.x).toDouble(), (pos.y - lastPos.y).toDouble()).toFloat()
        if (dt in 0L..maxIntervalMs && dist <= maxDistancePx && clickCount in 1 until maxClicks) {
            clickCount += 1
            lastTimeMs = nowMs
            lastPos = pos
            if (clickCount >= maxClicks) {
                val result = clickCount
                clickCount = 0
                lastTimeMs = -10_000L
                return result
            }
            return clickCount
        }
        clickCount = 1
        lastTimeMs = nowMs
        lastPos = pos
        return 1
    }

    fun isWithinTapDragWindow(pos: Offset, nowMs: Long, windowMs: Long = TAP_DRAG_WINDOW_MS): Boolean {
        val dt = nowMs - lastTimeMs
        if (dt !in 0L..windowMs) return false
        val dist = hypot((pos.x - lastPos.x).toDouble(), (pos.y - lastPos.y).toDouble()).toFloat()
        return dist <= maxDistancePx
    }

    fun reset() {
        clickCount = 0
        lastTimeMs = -10_000L
    }

    companion object {
        const val TAP_DRAG_WINDOW_MS = 380L
    }
}

data class DesktopTapRipple(val id: Long, val pos: Offset, val isRightClick: Boolean)

enum class DesktopTwoFingerGestureKind {
    PENDING,
    PINCH,
    SCROLL,
}

object DesktopTwoFingerGesture {
    const val PINCH_THRESHOLD_DP = 14f
    const val SCROLL_THRESHOLD_DP = 10f
    const val RIGHT_CLICK_MAX_DURATION_MS = 400L
    const val WHEEL_SCALE_FACTOR = 1.8
    const val MAX_WHEEL_DELTA = 120.0

    fun classify(
        distChangeDp: Float,
        panTotalDp: Float,
        pinchThresholdDp: Float = PINCH_THRESHOLD_DP,
        scrollThresholdDp: Float = SCROLL_THRESHOLD_DP,
    ): DesktopTwoFingerGestureKind {
        if (distChangeDp >= pinchThresholdDp && distChangeDp > panTotalDp * 0.75f) {
            return DesktopTwoFingerGestureKind.PINCH
        }
        if (panTotalDp >= scrollThresholdDp) {
            return DesktopTwoFingerGestureKind.SCROLL
        }
        return DesktopTwoFingerGestureKind.PENDING
    }

    fun isRightClickTap(durationMs: Long): Boolean = durationMs in 0L..RIGHT_CLICK_MAX_DURATION_MS

    fun wheelDelta(
        panDxDp: Float,
        panDyDp: Float,
        scaleFactor: Double = WHEEL_SCALE_FACTOR,
        maxAbs: Double = MAX_WHEEL_DELTA,
    ): Pair<Double, Double> {
        val dx = (-panDxDp.toDouble() * scaleFactor).coerceIn(-maxAbs, maxAbs)
        val dy = (-panDyDp.toDouble() * scaleFactor).coerceIn(-maxAbs, maxAbs)
        return dx to dy
    }
}

object DesktopMouseWheel {
    const val PIXELS_PER_TICK = 48.0
    const val MAX_WHEEL_DELTA = 240.0
    const val LINES_PER_TICK = 3.0
    const val MAX_LINE_DELTA = 30.0

    fun wheelDelta(
        scrollDeltaX: Float,
        scrollDeltaY: Float,
        pixelsPerTick: Double = PIXELS_PER_TICK,
        maxAbs: Double = MAX_WHEEL_DELTA,
    ): Pair<Double, Double> {
        val dx = (scrollDeltaX.toDouble() * pixelsPerTick).coerceIn(-maxAbs, maxAbs)
        val dy = (scrollDeltaY.toDouble() * pixelsPerTick).coerceIn(-maxAbs, maxAbs)
        return dx to dy
    }

    /**
     * Converts Compose discrete mouse-wheel ticks (`PointerEventType.Scroll`) into
     * integer Web-direction line deltas (`+dx` right, `+dy` down) for `scrollUnit = "line"`.
     */
    fun lineDelta(
        scrollDeltaX: Float,
        scrollDeltaY: Float,
        linesPerTick: Double = LINES_PER_TICK,
        maxAbs: Double = MAX_LINE_DELTA,
    ): Pair<Double, Double> {
        fun convert(v: Float): Double {
            if (!v.isFinite() || v == 0f) return 0.0
            val raw = (v.toDouble() * linesPerTick).coerceIn(-maxAbs, maxAbs)
            val rounded = kotlin.math.round(raw)
            return if (rounded != 0.0) rounded else if (v > 0f) 1.0 else -1.0
        }
        return convert(scrollDeltaX) to convert(scrollDeltaY)
    }

    fun shouldStripShift(scrollUnit: String, dx: Double, dy: Double): Boolean =
        scrollUnit == "line" && dx != 0.0 && dy == 0.0
}

enum class DesktopSingleFingerMoveAction {
    VIEWPORT_PAN,
    MOUSE_DRAG,
    IGNORE,
}

object DesktopSingleFingerGesture {
    const val LONG_PRESS_DRAG_DELAY_MS = 400L

    fun classifyDirectMove(
        isZoomed: Boolean,
        readOnly: Boolean,
        longPressDragActive: Boolean,
        tapDragArmed: Boolean = false,
        dragLocked: Boolean = false,
    ): DesktopSingleFingerMoveAction {
        if (longPressDragActive || tapDragArmed || dragLocked) {
            return if (readOnly) DesktopSingleFingerMoveAction.IGNORE else DesktopSingleFingerMoveAction.MOUSE_DRAG
        }
        return DesktopSingleFingerMoveAction.VIEWPORT_PAN
    }

    fun tapEventKind(clickCount: Int): String = when {
        clickCount == 2 -> "double_click"
        else -> "click"
    }
}

data class DesktopPointerButtonTransition(
    val pressed: List<String>,
    val released: List<String>,
)

class DesktopPointerButtonTracker {
    var heldMask: Int = 0
        private set

    val isAnyHeld: Boolean
        get() = heldMask != 0

    val heldButtons: List<String>
        get() = ORDERED_BUTTONS.mapNotNull { (bit, name) -> if ((heldMask and bit) != 0) name else null }

    fun update(nextMask: Int): DesktopPointerButtonTransition {
        val prev = heldMask
        val newlyPressed = nextMask and prev.inv()
        val newlyReleased = prev and nextMask.inv()
        heldMask = nextMask
        val pressed = ORDERED_BUTTONS.mapNotNull { (bit, name) -> if ((newlyPressed and bit) != 0) name else null }
        val released = ORDERED_BUTTONS.mapNotNull { (bit, name) -> if ((newlyReleased and bit) != 0) name else null }
        return DesktopPointerButtonTransition(pressed = pressed, released = released)
    }

    fun releaseAll(): List<String> {
        val current = heldButtons
        heldMask = 0
        return current
    }

    companion object {
        const val MASK_LEFT = 1 shl 0
        const val MASK_RIGHT = 1 shl 1
        const val MASK_MIDDLE = 1 shl 2
        const val MASK_X1 = 1 shl 3
        const val MASK_X2 = 1 shl 4

        private val ORDERED_BUTTONS = listOf(
            MASK_LEFT to "left",
            MASK_RIGHT to "right",
            MASK_MIDDLE to "middle",
            MASK_X1 to "x1",
            MASK_X2 to "x2",
        )

        fun maskFromButtons(
            primary: Boolean = false,
            secondary: Boolean = false,
            tertiary: Boolean = false,
            back: Boolean = false,
            forward: Boolean = false,
            stylusPrimary: Boolean = false,
            stylusSecondary: Boolean = false,
        ): Int {
            var mask = 0
            if (primary) mask = mask or MASK_LEFT
            if (secondary || stylusPrimary) mask = mask or MASK_RIGHT
            if (tertiary || stylusSecondary) mask = mask or MASK_MIDDLE
            if (back) mask = mask or MASK_X1
            if (forward) mask = mask or MASK_X2
            return mask
        }

        fun maskFromMotionEventState(buttonState: Int): Int = maskFromButtons(
            primary = (buttonState and MotionEvent.BUTTON_PRIMARY) != 0,
            secondary = (buttonState and MotionEvent.BUTTON_SECONDARY) != 0,
            tertiary = (buttonState and MotionEvent.BUTTON_TERTIARY) != 0,
            back = (buttonState and MotionEvent.BUTTON_BACK) != 0,
            forward = (buttonState and MotionEvent.BUTTON_FORWARD) != 0,
            stylusPrimary = (buttonState and MotionEvent.BUTTON_STYLUS_PRIMARY) != 0,
            stylusSecondary = (buttonState and MotionEvent.BUTTON_STYLUS_SECONDARY) != 0,
        )
    }
}

class DesktopHeldInputState {
    private val heldButtons = LinkedHashSet<String>()
    private val heldKeys = LinkedHashSet<Pair<String, String>>()

    val hasHeldInputs: Boolean
        get() = heldButtons.isNotEmpty() || heldKeys.isNotEmpty()

    fun markButtonDown(button: String) {
        heldButtons.add(button)
    }

    fun markButtonUp(button: String) {
        heldButtons.remove(button)
    }

    fun isButtonHeld(button: String): Boolean = button in heldButtons

    fun markKeyDown(key: String, code: String) {
        heldKeys.add(key to code)
    }

    fun markKeyUp(key: String, code: String) {
        heldKeys.remove(key to code)
    }

    fun releaseAll(lastPoint: MappedDesktopPoint?): List<DesktopControlInputEvent> {
        val events = ArrayList<DesktopControlInputEvent>(heldButtons.size + heldKeys.size)
        for (btn in heldButtons) {
            events.add(
                DesktopControlInputEvent(
                    kind = "up",
                    nx = lastPoint?.nx,
                    ny = lastPoint?.ny,
                    x = lastPoint?.x,
                    y = lastPoint?.y,
                    button = btn,
                    clickCount = 1,
                ),
            )
        }
        heldButtons.clear()
        for ((k, c) in heldKeys) {
            events.add(DesktopControlInputEvent(kind = "keyup", key = k, code = c))
        }
        heldKeys.clear()
        return events
    }
}

object DesktopHardwareKeyMapper {
    private val IGNORED_KEYCODES = setOf(
        AndroidKeyEvent.KEYCODE_BACK,
        AndroidKeyEvent.KEYCODE_HOME,
        AndroidKeyEvent.KEYCODE_APP_SWITCH,
        AndroidKeyEvent.KEYCODE_VOLUME_UP,
        AndroidKeyEvent.KEYCODE_VOLUME_DOWN,
        AndroidKeyEvent.KEYCODE_VOLUME_MUTE,
        AndroidKeyEvent.KEYCODE_POWER,
        AndroidKeyEvent.KEYCODE_UNKNOWN,
    )

    fun mapAndroidKeyCode(keyCode: Int, shiftPressed: Boolean = false, unicodeChar: Int = 0): Pair<String, String>? {
        if (keyCode in IGNORED_KEYCODES) return null
        if (keyCode in AndroidKeyEvent.KEYCODE_A..AndroidKeyEvent.KEYCODE_Z) {
            val upper = ('A'.code + (keyCode - AndroidKeyEvent.KEYCODE_A)).toChar()
            val key = if (shiftPressed) upper.toString() else upper.lowercaseChar().toString()
            return key to "Key$upper"
        }
        if (keyCode in AndroidKeyEvent.KEYCODE_0..AndroidKeyEvent.KEYCODE_9) {
            val digit = ('0'.code + (keyCode - AndroidKeyEvent.KEYCODE_0)).toChar()
            val shifted = when (digit) {
                '1' -> "!"
                '2' -> "@"
                '3' -> "#"
                '4' -> "$"
                '5' -> "%"
                '6' -> "^"
                '7' -> "&"
                '8' -> "*"
                '9' -> "("
                '0' -> ")"
                else -> digit.toString()
            }
            return (if (shiftPressed) shifted else digit.toString()) to "Digit$digit"
        }
        if (keyCode in AndroidKeyEvent.KEYCODE_F1..AndroidKeyEvent.KEYCODE_F12) {
            val fn = "F${keyCode - AndroidKeyEvent.KEYCODE_F1 + 1}"
            return fn to fn
        }
        return when (keyCode) {
            AndroidKeyEvent.KEYCODE_ENTER, AndroidKeyEvent.KEYCODE_NUMPAD_ENTER -> "Enter" to "Enter"
            AndroidKeyEvent.KEYCODE_ESCAPE -> "Escape" to "Escape"
            AndroidKeyEvent.KEYCODE_TAB -> "Tab" to "Tab"
            AndroidKeyEvent.KEYCODE_SPACE -> " " to "Space"
            AndroidKeyEvent.KEYCODE_DEL -> "Backspace" to "Backspace"
            AndroidKeyEvent.KEYCODE_FORWARD_DEL -> "Delete" to "Delete"
            AndroidKeyEvent.KEYCODE_INSERT -> "Insert" to "Insert"
            AndroidKeyEvent.KEYCODE_MOVE_HOME -> "Home" to "Home"
            AndroidKeyEvent.KEYCODE_MOVE_END -> "End" to "End"
            AndroidKeyEvent.KEYCODE_PAGE_UP -> "PageUp" to "PageUp"
            AndroidKeyEvent.KEYCODE_PAGE_DOWN -> "PageDown" to "PageDown"
            AndroidKeyEvent.KEYCODE_DPAD_LEFT -> "ArrowLeft" to "ArrowLeft"
            AndroidKeyEvent.KEYCODE_DPAD_UP -> "ArrowUp" to "ArrowUp"
            AndroidKeyEvent.KEYCODE_DPAD_DOWN -> "ArrowDown" to "ArrowDown"
            AndroidKeyEvent.KEYCODE_DPAD_RIGHT -> "ArrowRight" to "ArrowRight"
            AndroidKeyEvent.KEYCODE_SHIFT_LEFT -> "Shift" to "ShiftLeft"
            AndroidKeyEvent.KEYCODE_SHIFT_RIGHT -> "Shift" to "ShiftRight"
            AndroidKeyEvent.KEYCODE_CTRL_LEFT -> "Control" to "ControlLeft"
            AndroidKeyEvent.KEYCODE_CTRL_RIGHT -> "Control" to "ControlRight"
            AndroidKeyEvent.KEYCODE_ALT_LEFT -> "Alt" to "AltLeft"
            AndroidKeyEvent.KEYCODE_ALT_RIGHT -> "Alt" to "AltRight"
            AndroidKeyEvent.KEYCODE_META_LEFT -> "Meta" to "MetaLeft"
            AndroidKeyEvent.KEYCODE_META_RIGHT -> "Meta" to "MetaRight"
            AndroidKeyEvent.KEYCODE_CAPS_LOCK -> "CapsLock" to "CapsLock"
            AndroidKeyEvent.KEYCODE_MINUS -> (if (shiftPressed) "_" else "-") to "Minus"
            AndroidKeyEvent.KEYCODE_EQUALS -> (if (shiftPressed) "+" else "=") to "Equal"
            AndroidKeyEvent.KEYCODE_LEFT_BRACKET -> (if (shiftPressed) "{" else "[") to "BracketLeft"
            AndroidKeyEvent.KEYCODE_RIGHT_BRACKET -> (if (shiftPressed) "}" else "]") to "BracketRight"
            AndroidKeyEvent.KEYCODE_BACKSLASH -> (if (shiftPressed) "|" else "\\") to "Backslash"
            AndroidKeyEvent.KEYCODE_SEMICOLON -> (if (shiftPressed) ":" else ";") to "Semicolon"
            AndroidKeyEvent.KEYCODE_APOSTROPHE -> (if (shiftPressed) "\"" else "'") to "Quote"
            AndroidKeyEvent.KEYCODE_GRAVE -> (if (shiftPressed) "~" else "`") to "Backquote"
            AndroidKeyEvent.KEYCODE_COMMA -> (if (shiftPressed) "<" else ",") to "Comma"
            AndroidKeyEvent.KEYCODE_PERIOD -> (if (shiftPressed) ">" else ".") to "Period"
            AndroidKeyEvent.KEYCODE_SLASH -> (if (shiftPressed) "?" else "/") to "Slash"
            else -> {
                if (unicodeChar in 32..126) {
                    val ch = unicodeChar.toChar().toString()
                    ch to ch
                } else {
                    null
                }
            }
        }
    }

    fun remapKeyAndModifiers(
        key: String,
        code: String,
        modifiers: DesktopStickyModifiers,
        remapMode: DesktopKeyRemapMode,
        isRemoteMac: Boolean,
    ): Triple<String, String, DesktopStickyModifiers> {
        val shouldSwap = when (remapMode) {
            DesktopKeyRemapMode.RAW -> false
            DesktopKeyRemapMode.SWAP_CMD_CTRL -> true
            DesktopKeyRemapMode.AUTO -> isRemoteMac
        }
        if (!shouldSwap) return Triple(key, code, modifiers)
        val swappedMods = modifiers.copy(ctrl = modifiers.meta, meta = modifiers.ctrl)
        val (nextKey, nextCode) = when (code) {
            "ControlLeft" -> "Meta" to "MetaLeft"
            "ControlRight" -> "Meta" to "MetaRight"
            "MetaLeft" -> "Control" to "ControlLeft"
            "MetaRight" -> "Control" to "ControlRight"
            else -> when (key) {
                "Control" -> "Meta" to code
                "Meta" -> "Control" to code
                else -> key to code
            }
        }
        return Triple(nextKey, nextCode, swappedMods)
    }

    fun shouldSwapCmdCtrl(remapMode: DesktopKeyRemapMode, remotePlatform: String): Boolean = when (remapMode) {
        DesktopKeyRemapMode.RAW -> false
        DesktopKeyRemapMode.SWAP_CMD_CTRL -> true
        DesktopKeyRemapMode.AUTO -> ai.pebble.android.data.containsIgnoreCaseAsciiFast(remotePlatform, "darwin")
    }

    fun remapForSwapCmdCtrl(
        key: String,
        code: String,
        modifiers: DesktopStickyModifiers,
        swapCmdCtrl: Boolean,
    ): Triple<String, String, DesktopStickyModifiers> = remapKeyAndModifiers(
        key = key,
        code = code,
        modifiers = modifiers,
        remapMode = if (swapCmdCtrl) DesktopKeyRemapMode.SWAP_CMD_CTRL else DesktopKeyRemapMode.RAW,
        isRemoteMac = false,
    )

    fun isShortcutChord(modifiers: DesktopStickyModifiers): Boolean =
        modifiers.ctrl || modifiers.alt || modifiers.meta
}

object DesktopInputPolicy {
    fun allowsOutgoingInput(viewOnly: Boolean): Boolean = !viewOnly

    fun allowsAutoClipboardPush(viewOnly: Boolean, autoSyncClipboard: Boolean): Boolean =
        !viewOnly && autoSyncClipboard
}

enum class DesktopGestureMode(val wireName: String) {
    LOCAL_ZOOM("local_zoom"),
    REMOTE_GESTURES("remote_gestures"),
}

enum class DesktopKeyRemapMode(val wireName: String) {
    AUTO("auto"),
    SWAP_CMD_CTRL("swap"),
    RAW("raw");

    fun next(): DesktopKeyRemapMode = when (this) {
        AUTO -> SWAP_CMD_CTRL
        SWAP_CMD_CTRL -> RAW
        RAW -> AUTO
    }

    companion object {
        fun fromWireName(raw: String?): DesktopKeyRemapMode = when (raw?.trim()?.lowercase()) {
            "swap" -> SWAP_CMD_CTRL
            "raw" -> RAW
            else -> AUTO
        }
    }
}

object DesktopThreeFingerGesture {
    const val SWIPE_THRESHOLD_DP = 44f

    fun classifySwipe(dxDp: Float, dyDp: Float, thresholdDp: Float = SWIPE_THRESHOLD_DP): String? {
        val absX = abs(dxDp)
        val absY = abs(dyDp)
        if (absX < thresholdDp && absY < thresholdDp) return null
        return if (absX >= absY) {
            if (dxDp > 0f) "swipe_right" else "swipe_left"
        } else {
            if (dyDp < 0f) "mission_control" else "app_expose"
        }
    }
}

object DesktopCursorIconMapper {
    fun androidPointerIconType(shape: String): Int = when (shape.trim().lowercase()) {
        "pointer", "hand", "pointing_hand" -> AndroidPointerIcon.TYPE_HAND
        "text", "ibeam", "i-beam", "vertical-text" -> AndroidPointerIcon.TYPE_TEXT
        "grab", "openhand", "open_hand" -> AndroidPointerIcon.TYPE_GRAB
        "grabbing", "closedhand", "closed_hand", "move", "all-scroll" -> AndroidPointerIcon.TYPE_GRABBING
        "ew-resize", "col-resize", "resize_ew", "e-resize", "w-resize" -> AndroidPointerIcon.TYPE_HORIZONTAL_DOUBLE_ARROW
        "ns-resize", "row-resize", "resize_ns", "n-resize", "s-resize" -> AndroidPointerIcon.TYPE_VERTICAL_DOUBLE_ARROW
        "crosshair" -> AndroidPointerIcon.TYPE_CROSSHAIR
        "not-allowed", "no-drop", "forbidden" -> AndroidPointerIcon.TYPE_NO_DROP
        "wait", "progress" -> AndroidPointerIcon.TYPE_WAIT
        "none", "hidden", "blank" -> AndroidPointerIcon.TYPE_NULL
        else -> AndroidPointerIcon.TYPE_ARROW
    }

    fun composePointerIcon(context: Context, shape: String): PointerIcon =
        PointerIcon(AndroidPointerIcon.getSystemIcon(context, androidPointerIconType(shape)))
}

data class DesktopStylusMetadata(
    val pressure: Double? = null,
    val tiltX: Double? = null,
    val tiltY: Double? = null,
    val pointerType: String? = null,
)

object DesktopStylusExtractor {
    fun fromValues(
        pointerType: String?,
        pressure: Float?,
        tiltRad: Float?,
        orientationRad: Float?,
    ): DesktopStylusMetadata {
        val normType = pointerType?.trim()?.lowercase()?.takeIf { it.isNotEmpty() }
        if (normType != "pen" && normType != "eraser") {
            return DesktopStylusMetadata(pointerType = normType)
        }
        val cleanPressure = pressure?.takeIf { it.isFinite() }?.toDouble()?.coerceIn(0.0, 1.0)
        val cleanTilt = tiltRad?.takeIf { it.isFinite() }?.toDouble()?.coerceIn(0.0, Math.PI / 2.0)
        val cleanOrient = orientationRad?.takeIf { it.isFinite() }?.toDouble() ?: 0.0
        val tiltX = cleanTilt?.let { (sin(it) * sin(cleanOrient)).coerceIn(-1.0, 1.0) }
        val tiltY = cleanTilt?.let { (sin(it) * -cos(cleanOrient)).coerceIn(-1.0, 1.0) }
        return DesktopStylusMetadata(
            pressure = cleanPressure,
            tiltX = tiltX,
            tiltY = tiltY,
            pointerType = normType,
        )
    }

    fun fromMotionEvent(
        motionEvent: MotionEvent?,
        pointerIndex: Int = 0,
        composePointerType: PointerType,
    ): DesktopStylusMetadata {
        val typeStr = when (composePointerType) {
            PointerType.Stylus -> "pen"
            PointerType.Eraser -> "eraser"
            PointerType.Mouse -> "mouse"
            PointerType.Touch -> "touch"
            else -> null
        }
        if (motionEvent == null || pointerIndex !in 0 until motionEvent.pointerCount) {
            return DesktopStylusMetadata(pointerType = typeStr)
        }
        return fromValues(
            pointerType = typeStr,
            pressure = motionEvent.getPressure(pointerIndex),
            tiltRad = motionEvent.getAxisValue(MotionEvent.AXIS_TILT, pointerIndex),
            orientationRad = motionEvent.getOrientation(pointerIndex),
        )
    }
}

internal object DesktopAudioIcons {
    val VolumeUp: ImageVector by lazy {
        ImageVector.Builder(
            name = "VolumeUp",
            defaultWidth = 24.dp,
            defaultHeight = 24.dp,
            viewportWidth = 24f,
            viewportHeight = 24f,
        ).apply {
            path(fill = SolidColor(androidx.compose.ui.graphics.Color.Black)) {
                moveTo(3f, 9f)
                verticalLineToRelative(6f)
                horizontalLineToRelative(4f)
                lineToRelative(5f, 5f)
                verticalLineTo(4f)
                lineTo(7f, 9f)
                horizontalLineTo(3f)
                close()
                moveTo(16.5f, 12f)
                curveToRelative(0f, -1.77f, -1.02f, -3.29f, -2.5f, -4.03f)
                verticalLineToRelative(8.05f)
                curveToRelative(1.48f, -0.73f, 2.5f, -2.25f, 2.5f, -4.02f)
                close()
                moveTo(14f, 3.23f)
                verticalLineToRelative(2.06f)
                curveToRelative(2.89f, 0.86f, 5f, 3.54f, 5f, 6.71f)
                reflectiveCurveToRelative(-2.11f, 5.85f, -5f, 6.71f)
                verticalLineToRelative(2.06f)
                curveToRelative(4.01f, -0.91f, 7f, -4.49f, 7f, -8.77f)
                reflectiveCurveToRelative(-2.99f, -7.86f, -7f, -8.77f)
                close()
            }
        }.build()
    }

    val VolumeOff: ImageVector by lazy {
        ImageVector.Builder(
            name = "VolumeOff",
            defaultWidth = 24.dp,
            defaultHeight = 24.dp,
            viewportWidth = 24f,
            viewportHeight = 24f,
        ).apply {
            path(fill = SolidColor(androidx.compose.ui.graphics.Color.Black)) {
                moveTo(16.5f, 12f)
                curveToRelative(0f, -1.77f, -1.02f, -3.29f, -2.5f, -4.03f)
                verticalLineToRelative(2.21f)
                lineToRelative(2.45f, 2.45f)
                curveToRelative(0.03f, -0.2f, 0.05f, -0.41f, 0.05f, -0.63f)
                close()
                moveTo(19f, 12f)
                curveToRelative(0f, 0.94f, -0.2f, 1.82f, -0.54f, 2.64f)
                lineToRelative(1.51f, 1.51f)
                curveTo(20.63f, 14.91f, 21f, 13.5f, 21f, 12f)
                curveToRelative(0f, -4.28f, -2.99f, -7.86f, -7f, -8.77f)
                verticalLineToRelative(2.06f)
                curveToRelative(2.89f, 0.86f, 5f, 3.54f, 5f, 6.71f)
                close()
                moveTo(4.27f, 3f)
                lineTo(3f, 4.27f)
                lineTo(7.73f, 9f)
                horizontalLineTo(3f)
                verticalLineToRelative(6f)
                horizontalLineToRelative(4f)
                lineToRelative(5f, 5f)
                verticalLineToRelative(-6.73f)
                lineToRelative(4.25f, 4.25f)
                curveToRelative(-0.67f, 0.52f, -1.42f, 0.93f, -2.25f, 1.18f)
                verticalLineToRelative(2.06f)
                curveToRelative(1.38f, -0.31f, 2.63f, -0.95f, 3.69f, -1.81f)
                lineTo(19.73f, 21f)
                lineTo(21f, 19.73f)
                lineToRelative(-9f, -9f)
                lineTo(4.27f, 3f)
                close()
                moveTo(12f, 4f)
                lineTo(9.91f, 6.09f)
                lineTo(12f, 8.18f)
                verticalLineTo(4f)
                close()
            }
        }.build()
    }
}

data class DesktopQuickShortcut(
    val id: String,
    val labelKey: String?,
    @StringRes val labelRes: Int = 0,
    val badge: String,
    val key: String,
    val code: String,
    val modifiers: DesktopStickyModifiers,
) {
    companion object {
        fun defaults(
            isRemoteMac: Boolean,
            remapMode: DesktopKeyRemapMode = DesktopKeyRemapMode.AUTO,
        ): List<DesktopQuickShortcut> {
            val useMeta = when (remapMode) {
                DesktopKeyRemapMode.AUTO -> isRemoteMac
                DesktopKeyRemapMode.SWAP_CMD_CTRL -> !isRemoteMac
                DesktopKeyRemapMode.RAW -> isRemoteMac
            }
            return listOf(
                DesktopQuickShortcut(
                    id = "copy",
                    labelKey = "copy",
                    badge = if (useMeta) "⌘C" else "Ctrl+C",
                    key = "c",
                    code = "KeyC",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "paste",
                    labelKey = "pasteClipboard",
                    badge = if (useMeta) "⌘V" else "Ctrl+V",
                    key = "v",
                    code = "KeyV",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "cut",
                    labelKey = null,
                    labelRes = R.string.desk_shortcut_cut,
                    badge = if (useMeta) "⌘X" else "Ctrl+X",
                    key = "x",
                    code = "KeyX",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "select_all",
                    labelKey = null,
                    labelRes = R.string.desk_shortcut_select_all,
                    badge = if (useMeta) "⌘A" else "Ctrl+A",
                    key = "a",
                    code = "KeyA",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "undo",
                    labelKey = null,
                    labelRes = R.string.desk_shortcut_undo,
                    badge = if (useMeta) "⌘Z" else "Ctrl+Z",
                    key = "z",
                    code = "KeyZ",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "redo",
                    labelKey = null,
                    labelRes = R.string.desk_shortcut_redo,
                    badge = if (useMeta) "⇧⌘Z" else "Ctrl+Y",
                    key = if (useMeta) "z" else "y",
                    code = if (useMeta) "KeyZ" else "KeyY",
                    modifiers = DesktopStickyModifiers(ctrl = !useMeta, meta = useMeta, shift = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "launcher",
                    labelKey = "deskRemoteLauncher",
                    badge = if (useMeta) "⌘Space" else "Win",
                    key = if (useMeta) " " else "Meta",
                    code = if (useMeta) "Space" else "MetaLeft",
                    modifiers = DesktopStickyModifiers(meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "switch_window",
                    labelKey = "deskSwitchWindow",
                    badge = if (useMeta) "⌘Tab" else "Alt+Tab",
                    key = "Tab",
                    code = "Tab",
                    modifiers = DesktopStickyModifiers(alt = !useMeta, meta = useMeta),
                ),
                DesktopQuickShortcut(
                    id = "ctrl_alt_del",
                    labelKey = null,
                    labelRes = R.string.desk_quick_shortcuts,
                    badge = "Ctrl+Alt+Del",
                    key = "Delete",
                    code = "Delete",
                    modifiers = DesktopStickyModifiers(ctrl = true, alt = true),
                ),
            )
        }
    }
}

object DesktopTelemetryFormat {
    fun fpsText(fps: Int, live: Boolean): String {
        if (!live) return "—"
        return "${maxOf(0, fps)} fps"
    }

    fun bitrateText(kbps: Int, live: Boolean): String {
        if (!live) return "—"
        val clamped = maxOf(0, kbps)
        if (clamped >= 1000) {
            return ai.pebble.android.data.formatTenths(clamped / 1000.0, suffix = " Mbps")
        }
        return "$clamped kbps"
    }

    fun rttText(rttMs: Int?, live: Boolean): String {
        if (!live || rttMs == null || rttMs < 0) return "—"
        return "$rttMs ms"
    }
}

@Composable
internal fun DesktopVirtualCursorOverlay(pos: Offset, dragging: Boolean, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    val fill = p.stageText
    val stroke = p.stage
    val accent = p.accent
    val arrow = remember { Path() }
    Canvas(modifier = modifier.fillMaxSize()) {
        if (dragging) {
            drawCircle(color = accent.copy(alpha = 0.34f), radius = 16.dp.toPx(), center = pos)
        }
        val tipX = pos.x
        val tipY = pos.y
        val s = 1.dp.toPx()
        arrow.rewind()
        arrow.moveTo(tipX, tipY)
        arrow.lineTo(tipX, tipY + 18f * s)
        arrow.lineTo(tipX + 4.8f * s, tipY + 14f * s)
        arrow.lineTo(tipX + 8.6f * s, tipY + 21f * s)
        arrow.lineTo(tipX + 11.4f * s, tipY + 19.4f * s)
        arrow.lineTo(tipX + 7.6f * s, tipY + 12.6f * s)
        arrow.lineTo(tipX + 13.5f * s, tipY + 12.6f * s)
        arrow.close()
        drawPath(
            path = arrow,
            color = stroke.copy(alpha = 0.92f),
            style = Stroke(width = 2.6f * s, cap = StrokeCap.Round, join = StrokeJoin.Round),
        )
        drawPath(path = arrow, color = fill)
    }
}

@Composable
internal fun DesktopTapRippleOverlay(ripple: DesktopTapRipple, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    var started by remember(ripple.id) { mutableStateOf(false) }
    LaunchedEffect(ripple.id) { started = true }
    val progress by animateFloatAsState(
        targetValue = if (started) 1f else 0f,
        animationSpec = tween(durationMillis = 280),
        label = "tapRipple",
    )
    val ringColor = if (ripple.isRightClick) p.busy else p.stageText
    Canvas(modifier = modifier.fillMaxSize()) {
        val radius = 7.dp.toPx() + 15.dp.toPx() * progress
        val alpha = (1f - progress).coerceIn(0f, 1f)
        drawCircle(color = ringColor.copy(alpha = 0.18f * alpha), radius = radius, center = ripple.pos)
        drawCircle(
            color = ringColor.copy(alpha = 0.9f * alpha),
            radius = radius,
            center = ripple.pos,
            style = Stroke(width = if (ripple.isRightClick) 2.5.dp.toPx() else 2.dp.toPx()),
        )
    }
}

@Composable
internal fun DesktopPrecisionLoupeOverlay(
    pos: Offset,
    dragging: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Canvas(modifier = modifier.fillMaxSize()) {
        val radius = 34.dp.toPx()
        val lift = 72.dp.toPx()
        val pad = radius + 8.dp.toPx()
        val cx = pos.x.coerceIn(pad, (size.width - pad).coerceAtLeast(pad))
        val cy = (pos.y - lift).let { candidate ->
            if (candidate >= pad) candidate else (pos.y + lift).coerceAtMost((size.height - pad).coerceAtLeast(pad))
        }
        val center = Offset(cx, cy)
        val ringColor = if (dragging) p.accent else p.stageText
        // Precision target dot at exact finger point
        drawCircle(color = ringColor.copy(alpha = 0.25f), radius = 10.dp.toPx(), center = pos)
        drawCircle(color = ringColor, radius = 3.dp.toPx(), center = pos)
        // Connecting stem from loupe to target point
        drawLine(
            color = ringColor.copy(alpha = 0.65f),
            start = Offset(cx, cy + if (cy < pos.y) radius else -radius),
            end = pos,
            strokeWidth = 1.5.dp.toPx(),
        )
        // Loupe body
        drawCircle(color = p.stagePill.copy(alpha = 0.92f), radius = radius, center = center)
        drawCircle(
            color = ringColor,
            radius = radius,
            center = center,
            style = Stroke(width = 2.5.dp.toPx()),
        )
        // Crisp inner crosshair reticle
        val cross = 12.dp.toPx()
        val gap = 4.dp.toPx()
        val strokeW = 1.6.dp.toPx()
        drawLine(p.stageText, Offset(cx - cross, cy), Offset(cx - gap, cy), strokeWidth = strokeW)
        drawLine(p.stageText, Offset(cx + gap, cy), Offset(cx + cross, cy), strokeWidth = strokeW)
        drawLine(p.stageText, Offset(cx, cy - cross), Offset(cx, cy - gap), strokeWidth = strokeW)
        drawLine(p.stageText, Offset(cx, cy + gap), Offset(cx, cy + cross), strokeWidth = strokeW)
        drawCircle(color = ringColor, radius = 2.dp.toPx(), center = center)
    }
}

@Composable
internal fun DesktopTouchShortcutBar(
    store: PebbleStore,
    remotePlatform: String,
    modifiers: DesktopStickyModifiers,
    dragLocked: Boolean = false,
    keyRemapMode: DesktopKeyRemapMode = DesktopKeyRemapMode.AUTO,
    onToggleDragLock: () -> Unit = {},
    onModifiersChange: (DesktopStickyModifiers) -> Unit,
    onSendKey: (key: String, code: String) -> Unit,
    onSendShortcut: (key: String, code: String, mods: DesktopStickyModifiers) -> Unit,
    onPasteClipboard: () -> Unit,
    onTypeClipboard: () -> Unit = {},
    onPullClipboard: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val isRemoteMac = ai.pebble.android.data.containsIgnoreCaseAsciiFast(remotePlatform, "darwin")
    var showFnRow by remember { mutableStateOf(false) }
    var quickMenuOpen by remember { mutableStateOf(false) }
    val shortcuts = remember(isRemoteMac, keyRemapMode) { DesktopQuickShortcut.defaults(isRemoteMac, keyRemapMode) }
    val fnKeys = remember { (1..12).map { "F$it" } }

    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        if (showFnRow) {
            LazyRow(
                modifier = Modifier.fillMaxWidth(),
                contentPadding = PaddingValues(horizontal = 12.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                items(fnKeys, key = { it }, contentType = { "fn_key" }) { fn ->
                    DesktopActionChip(label = fn, contentDesc = fn) {
                        onSendKey(fn, fn)
                    }
                }
            }
        }
        LazyRow(
            modifier = Modifier.fillMaxWidth(),
            contentPadding = PaddingValues(horizontal = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            item {
                DesktopModifierChip(
                    label = if (isRemoteMac) "⌃" else "Ctrl",
                    contentDesc = "Control",
                    selected = modifiers.ctrl,
                    onClick = { onModifiersChange(modifiers.copy(ctrl = !modifiers.ctrl)) },
                )
            }
            item {
                DesktopModifierChip(
                    label = if (isRemoteMac) "⌥" else "Alt",
                    contentDesc = if (isRemoteMac) "Option" else "Alt",
                    selected = modifiers.alt,
                    onClick = { onModifiersChange(modifiers.copy(alt = !modifiers.alt)) },
                )
            }
            item {
                DesktopModifierChip(
                    label = if (isRemoteMac) "⌘" else "Win",
                    contentDesc = if (isRemoteMac) "Command" else "Meta",
                    selected = modifiers.meta,
                    onClick = { onModifiersChange(modifiers.copy(meta = !modifiers.meta)) },
                )
            }
            item {
                DesktopModifierChip(
                    label = "⇧",
                    contentDesc = "Shift",
                    selected = modifiers.shift,
                    onClick = { onModifiersChange(modifiers.copy(shift = !modifiers.shift)) },
                )
            }
            item {
                DesktopModifierChip(
                    label = "Fn",
                    contentDesc = "Function keys",
                    selected = showFnRow,
                    onClick = { showFnRow = !showFnRow },
                )
            }
            item {
                val dragLockLabel = stringResource(R.string.desk_drag_lock)
                DesktopModifierChip(
                    label = dragLockLabel,
                    contentDesc = dragLockLabel,
                    selected = dragLocked,
                    onClick = onToggleDragLock,
                )
            }
            item { DesktopActionChip("Esc", "Escape") { onSendKey("Escape", "Escape") } }
            item { DesktopActionChip("Tab", "Tab") { onSendKey("Tab", "Tab") } }
            item { DesktopActionChip("←", "Arrow Left") { onSendKey("ArrowLeft", "ArrowLeft") } }
            item { DesktopActionChip("↑", "Arrow Up") { onSendKey("ArrowUp", "ArrowUp") } }
            item { DesktopActionChip("↓", "Arrow Down") { onSendKey("ArrowDown", "ArrowDown") } }
            item { DesktopActionChip("→", "Arrow Right") { onSendKey("ArrowRight", "ArrowRight") } }
            item { DesktopActionChip("Del", "Delete") { onSendKey("Delete", "Delete") } }
            item { DesktopActionChip("Home", "Home") { onSendKey("Home", "Home") } }
            item { DesktopActionChip("End", "End") { onSendKey("End", "End") } }
            item { DesktopActionChip("PgUp", "Page Up") { onSendKey("PageUp", "PageUp") } }
            item { DesktopActionChip("PgDn", "Page Down") { onSendKey("PageDown", "PageDown") } }
            item {
                Box {
                    AssistChip(
                        onClick = { quickMenuOpen = true },
                        label = {
                            Text(
                                text = stringResource(R.string.desk_quick_shortcuts),
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                            )
                        },
                        colors = AssistChipDefaults.assistChipColors(
                            containerColor = p.stagePill,
                            labelColor = p.stageText,
                        ),
                        border = BorderStroke(1.dp, p.stageMute.copy(alpha = 0.25f)),
                    )
                    DropdownMenu(
                        expanded = quickMenuOpen,
                        onDismissRequest = { quickMenuOpen = false },
                        containerColor = p.card,
                    ) {
                        shortcuts.forEach { sc ->
                            val localizedName = if (sc.labelKey != null) store.t(sc.labelKey) else stringResource(sc.labelRes)
                            val title = if (sc.id == "ctrl_alt_del") sc.badge else "$localizedName (${sc.badge})"
                            DropdownMenuItem(
                                text = { Text(title, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    quickMenuOpen = false
                                    onSendShortcut(sc.key, sc.code, sc.modifiers)
                                },
                            )
                        }
                        HorizontalDivider(color = p.s2)
                        DropdownMenuItem(
                            text = { Text(store.t("deskClipboardPush"), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                quickMenuOpen = false
                                onPasteClipboard()
                            },
                        )
                        DropdownMenuItem(
                            text = { Text(stringResource(R.string.desk_type_clipboard), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                quickMenuOpen = false
                                onTypeClipboard()
                            },
                        )
                        DropdownMenuItem(
                            text = { Text(store.t("deskClipboardPull"), color = p.text, fontSize = PebbleFont.body) },
                            onClick = {
                                quickMenuOpen = false
                                onPullClipboard()
                            },
                        )
                    }
                }
            }
            item {
                AssistChip(
                    onClick = onTypeClipboard,
                    label = {
                        Text(
                            text = stringResource(R.string.desk_type_clipboard),
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    },
                    leadingIcon = {
                        Icon(
                            painter = painterResource(PebbleIcons.Keyboard),
                            contentDescription = null,
                            tint = p.stageText,
                        )
                    },
                    colors = AssistChipDefaults.assistChipColors(
                        containerColor = p.stagePill,
                        labelColor = p.stageText,
                    ),
                    border = BorderStroke(1.dp, p.stageMute.copy(alpha = 0.25f)),
                )
            }
            item {
                AssistChip(
                    onClick = onPasteClipboard,
                    label = {
                        Text(
                            text = store.t("pasteClipboard"),
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    },
                    leadingIcon = {
                        Icon(
                            painter = painterResource(PebbleIcons.ContentPaste),
                            contentDescription = null,
                            tint = p.stageText,
                        )
                    },
                    colors = AssistChipDefaults.assistChipColors(
                        containerColor = p.stagePill,
                        labelColor = p.stageText,
                    ),
                    border = BorderStroke(1.dp, p.stageMute.copy(alpha = 0.25f)),
                )
            }
        }
    }
}

@Composable
private fun DesktopModifierChip(
    label: String,
    contentDesc: String,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    FilterChip(
        selected = selected,
        onClick = onClick,
        label = {
            Text(
                text = label,
                fontSize = PebbleFont.caption,
                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
            )
        },
        modifier = Modifier.semantics { contentDescription = contentDesc },
        colors = FilterChipDefaults.filterChipColors(
            containerColor = p.stagePill,
            labelColor = p.stageText,
            selectedContainerColor = p.stageText,
            selectedLabelColor = p.stage,
        ),
        border = FilterChipDefaults.filterChipBorder(
            enabled = true,
            selected = selected,
            borderColor = p.stageMute.copy(alpha = 0.25f),
            selectedBorderColor = p.stageText,
        ),
    )
}

@Composable
private fun DesktopActionChip(
    label: String,
    contentDesc: String,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    AssistChip(
        onClick = onClick,
        label = {
            Text(
                text = label,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
            )
        },
        modifier = Modifier.semantics { contentDescription = contentDesc },
        colors = AssistChipDefaults.assistChipColors(
            containerColor = p.stagePill,
            labelColor = p.stageText,
        ),
        border = BorderStroke(1.dp, p.stageMute.copy(alpha = 0.25f)),
    )
}
