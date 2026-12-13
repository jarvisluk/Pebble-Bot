package ai.pebble.android.ui.desktop

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlin.math.hypot
import kotlin.math.roundToInt

data class DesktopViewportState(
    val scale: Float = MIN_SCALE,
    val offsetX: Float = 0f,
    val offsetY: Float = 0f,
) {
    val isZoomed: Boolean
        get() = scale > 1.01f

    val zoomPercentText: String
        get() = "${(scale * 100f).roundToInt()}%"

    fun clamped(
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
    ): DesktopViewportState {
        val s = scale.coerceIn(MIN_SCALE, MAX_SCALE)
        if (s <= 1.001f || boxW <= 0f || boxH <= 0f) {
            return DesktopViewportState()
        }
        val (fittedW, fittedH) = fittedContentSize(boxW, boxH, imageW, imageH)
        val maxX = maxOf(0f, (fittedW * s - boxW) / 2f)
        val maxY = maxOf(0f, (fittedH * s - boxH) / 2f)
        return DesktopViewportState(
            scale = s,
            offsetX = offsetX.coerceIn(-maxX, maxX),
            offsetY = offsetY.coerceIn(-maxY, maxY),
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
    ): DesktopViewportState {
        if (!factor.isFinite() || factor <= 0f || boxW <= 0f || boxH <= 0f) {
            return clamped(boxW, boxH, imageW, imageH)
        }
        val oldScale = maxOf(MIN_SCALE, scale)
        val nextScale = (oldScale * factor).coerceIn(MIN_SCALE, MAX_SCALE)
        if (nextScale <= 1.001f) {
            return DesktopViewportState()
        }
        val cx = boxW / 2f
        val cy = boxH / 2f
        val contentX = cx + (anchorX - cx - offsetX) / oldScale
        val contentY = cy + (anchorY - cy - offsetY) / oldScale
        val newAnchorX = anchorX + panDx
        val newAnchorY = anchorY + panDy
        val nextOffX = newAnchorX - cx - (contentX - cx) * nextScale
        val nextOffY = newAnchorY - cy - (contentY - cy) * nextScale
        return DesktopViewportState(nextScale, nextOffX, nextOffY).clamped(boxW, boxH, imageW, imageH)
    }

    fun applyingPan(
        dx: Float,
        dy: Float,
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
    ): DesktopViewportState {
        if (!isZoomed) return DesktopViewportState()
        return DesktopViewportState(scale, offsetX + dx, offsetY + dy).clamped(boxW, boxH, imageW, imageH)
    }

    fun snappedAfterGesture(
        boxW: Float,
        boxH: Float,
        imageW: Float = 0f,
        imageH: Float = 0f,
    ): DesktopViewportState {
        if (scale < SNAP_THRESHOLD) return DesktopViewportState()
        return clamped(boxW, boxH, imageW, imageH)
    }

    fun viewportToContent(pos: Offset, boxW: Float, boxH: Float): Offset {
        if (!isZoomed || boxW <= 0f || boxH <= 0f) return pos
        val cx = boxW / 2f
        val cy = boxH / 2f
        return Offset(
            x = cx + (pos.x - cx - offsetX) / scale,
            y = cy + (pos.y - cy - offsetY) / scale,
        )
    }

    fun contentToViewport(pos: Offset, boxW: Float, boxH: Float): Offset {
        if (!isZoomed || boxW <= 0f || boxH <= 0f) return pos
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
        if (!isZoomed || boxW <= 0f || boxH <= 0f) return this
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
    }
}

data class DesktopLandscapeFullscreenState(
    val isFullscreen: Boolean = false,
    val autoEnteredByLandscape: Boolean = false,
    val dismissedLandscapeAuto: Boolean = false,
) {
    fun onLandscapeChanged(isCompactLandscapeDesktop: Boolean): DesktopLandscapeFullscreenState {
        if (isCompactLandscapeDesktop) {
            return if (!isFullscreen && !dismissedLandscapeAuto) {
                DesktopLandscapeFullscreenState(
                    isFullscreen = true,
                    autoEnteredByLandscape = true,
                    dismissedLandscapeAuto = false,
                )
            } else {
                this
            }
        }
        return if (isFullscreen && autoEnteredByLandscape) {
            DesktopLandscapeFullscreenState(
                isFullscreen = false,
                autoEnteredByLandscape = false,
                dismissedLandscapeAuto = false,
            )
        } else {
            copy(dismissedLandscapeAuto = false)
        }
    }

    fun onUserSetFullscreen(wantFullscreen: Boolean, inCompactLandscape: Boolean): DesktopLandscapeFullscreenState =
        if (wantFullscreen) {
            DesktopLandscapeFullscreenState(
                isFullscreen = true,
                autoEnteredByLandscape = false,
                dismissedLandscapeAuto = false,
            )
        } else {
            DesktopLandscapeFullscreenState(
                isFullscreen = false,
                autoEnteredByLandscape = false,
                dismissedLandscapeAuto = inCompactLandscape,
            )
        }

    fun reset(): DesktopLandscapeFullscreenState = DesktopLandscapeFullscreenState()
}

data class DesktopVirtualCursorState(
    val nx: Double = 0.5,
    val ny: Double = 0.5,
    val dragging: Boolean = false,
) {
    fun synced(nx: Double, ny: Double): DesktopVirtualCursorState = copy(
        nx = nx.coerceIn(0.0, 1.0),
        ny = ny.coerceIn(0.0, 1.0),
    )

    fun movedBy(
        dxPx: Float,
        dyPx: Float,
        boxW: Float,
        boxH: Float,
        viewportScale: Float,
        density: Float,
    ): DesktopVirtualCursorState {
        val w = maxOf(boxW.toDouble(), 120.0)
        val h = maxOf(boxH.toDouble(), 120.0)
        val speedDp = hypot(dxPx.toDouble(), dyPx.toDouble()) / maxOf(density.toDouble(), 1.0)
        val gain = when {
            speedDp < 3.0 -> 0.85
            speedDp < 14.0 -> 1.25
            else -> 1.85
        }
        val damping = maxOf(1.0, viewportScale.toDouble())
        return copy(
            nx = (nx + (dxPx.toDouble() * gain) / (w * damping)).coerceIn(0.0, 1.0),
            ny = (ny + (dyPx.toDouble() * gain) / (h * damping)).coerceIn(0.0, 1.0),
        )
    }

    fun screenOffset(
        boxW: Float,
        boxH: Float,
        meta: DesktopStreamMeta?,
        viewport: DesktopViewportState,
    ): Offset? {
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

data class DesktopStickyModifiers(
    val ctrl: Boolean = false,
    val alt: Boolean = false,
    val meta: Boolean = false,
    val shift: Boolean = false,
) {
    val hasAny: Boolean
        get() = ctrl || alt || meta || shift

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
    private val maxIntervalMs: Long = 320L,
    private val maxDistancePx: Float = 84f,
) {
    private var lastTimeMs: Long = -10_000L
    private var lastPos: Offset = Offset.Zero

    fun recordTap(pos: Offset, nowMs: Long): Int {
        val dt = nowMs - lastTimeMs
        val dist = hypot((pos.x - lastPos.x).toDouble(), (pos.y - lastPos.y).toDouble()).toFloat()
        if (dt in 0L..maxIntervalMs && dist <= maxDistancePx) {
            lastTimeMs = -10_000L
            return 2
        }
        lastTimeMs = nowMs
        lastPos = pos
        return 1
    }

    fun reset() {
        lastTimeMs = -10_000L
    }
}

data class DesktopTapRipple(
    val id: Long,
    val pos: Offset,
    val isRightClick: Boolean,
)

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
    ): DesktopSingleFingerMoveAction {
        if (longPressDragActive) {
            return if (readOnly) DesktopSingleFingerMoveAction.IGNORE else DesktopSingleFingerMoveAction.MOUSE_DRAG
        }
        if (isZoomed) {
            return DesktopSingleFingerMoveAction.VIEWPORT_PAN
        }
        return if (readOnly) DesktopSingleFingerMoveAction.IGNORE else DesktopSingleFingerMoveAction.MOUSE_DRAG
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
            val mbps = clamped / 1000.0
            return String.format(java.util.Locale.US, "%.1f Mbps", mbps)
        }
        return "$clamped kbps"
    }
}

@Composable
internal fun DesktopVirtualCursorOverlay(
    pos: Offset,
    dragging: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val fill = p.stageText
    val stroke = p.stage
    val accent = p.accent
    Canvas(modifier = modifier.fillMaxSize()) {
        if (dragging) {
            drawCircle(
                color = accent.copy(alpha = 0.34f),
                radius = 16.dp.toPx(),
                center = pos,
            )
        }
        val tipX = pos.x
        val tipY = pos.y
        val s = 1.dp.toPx()
        val arrow = Path().apply {
            moveTo(tipX, tipY)
            lineTo(tipX, tipY + 18f * s)
            lineTo(tipX + 4.8f * s, tipY + 14f * s)
            lineTo(tipX + 8.6f * s, tipY + 21f * s)
            lineTo(tipX + 11.4f * s, tipY + 19.4f * s)
            lineTo(tipX + 7.6f * s, tipY + 12.6f * s)
            lineTo(tipX + 13.5f * s, tipY + 12.6f * s)
            close()
        }
        drawPath(
            path = arrow,
            color = stroke.copy(alpha = 0.92f),
            style = Stroke(width = 2.6f * s, cap = StrokeCap.Round, join = StrokeJoin.Round),
        )
        drawPath(path = arrow, color = fill)
    }
}

@Composable
internal fun DesktopTapRippleOverlay(
    ripple: DesktopTapRipple,
    modifier: Modifier = Modifier,
) {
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
        val radius = (7.dp.toPx() + 15.dp.toPx() * progress)
        val alpha = (1f - progress).coerceIn(0f, 1f)
        drawCircle(
            color = ringColor.copy(alpha = 0.18f * alpha),
            radius = radius,
            center = ripple.pos,
        )
        drawCircle(
            color = ringColor.copy(alpha = 0.9f * alpha),
            radius = radius,
            center = ripple.pos,
            style = Stroke(width = if (ripple.isRightClick) 2.5.dp.toPx() else 2.dp.toPx()),
        )
    }
}

@Composable
internal fun DesktopTouchShortcutBar(
    store: PebbleStore,
    remotePlatform: String,
    modifiers: DesktopStickyModifiers,
    onModifiersChange: (DesktopStickyModifiers) -> Unit,
    onSendKey: (key: String, code: String) -> Unit,
    onSendCombo: (key: String, code: String, ctrl: Boolean, meta: Boolean) -> Unit,
    onPasteClipboard: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val isRemoteMac = remotePlatform.lowercase().contains("darwin")

    LazyRow(
        modifier = modifier.fillMaxWidth(),
        contentPadding = PaddingValues(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        item {
            ShortcutChip(
                label = if (isRemoteMac) "⌃" else "Ctrl",
                contentDesc = "Control",
                active = modifiers.ctrl,
                onClick = { onModifiersChange(modifiers.copy(ctrl = !modifiers.ctrl)) },
            )
        }
        item {
            ShortcutChip(
                label = if (isRemoteMac) "⌥" else "Alt",
                contentDesc = if (isRemoteMac) "Option" else "Alt",
                active = modifiers.alt,
                onClick = { onModifiersChange(modifiers.copy(alt = !modifiers.alt)) },
            )
        }
        item {
            ShortcutChip(
                label = if (isRemoteMac) "⌘" else "Win",
                contentDesc = if (isRemoteMac) "Command" else "Meta",
                active = modifiers.meta,
                onClick = { onModifiersChange(modifiers.copy(meta = !modifiers.meta)) },
            )
        }
        item {
            ShortcutChip(
                label = "⇧",
                contentDesc = "Shift",
                active = modifiers.shift,
                onClick = { onModifiersChange(modifiers.copy(shift = !modifiers.shift)) },
            )
        }
        item { ShortcutChip("Esc", "Escape", false) { onSendKey("Escape", "Escape") } }
        item { ShortcutChip("Tab", "Tab", false) { onSendKey("Tab", "Tab") } }
        item { ShortcutChip("←", "Arrow Left", false) { onSendKey("ArrowLeft", "ArrowLeft") } }
        item { ShortcutChip("↑", "Arrow Up", false) { onSendKey("ArrowUp", "ArrowUp") } }
        item { ShortcutChip("↓", "Arrow Down", false) { onSendKey("ArrowDown", "ArrowDown") } }
        item { ShortcutChip("→", "Arrow Right", false) { onSendKey("ArrowRight", "ArrowRight") } }
        item { ShortcutChip("Del", "Delete", false) { onSendKey("Delete", "Delete") } }
        item { ShortcutChip("Home", "Home", false) { onSendKey("Home", "Home") } }
        item { ShortcutChip("End", "End", false) { onSendKey("End", "End") } }
        item {
            Box(
                modifier = Modifier
                    .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
                    .clickable(role = Role.Button, onClick = onPasteClipboard)
                    .semantics { contentDescription = store.t("pasteClipboard") },
                contentAlignment = Alignment.Center,
            ) {
                Row(
                    modifier = Modifier
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.stagePill)
                        .padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.ContentPaste),
                        contentDescription = null,
                        tint = p.stageText,
                        modifier = Modifier.size(14.dp),
                    )
                    Text(
                        text = store.t("pasteClipboard"),
                        color = p.stageText,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }
        }
        item {
            ShortcutChip(if (isRemoteMac) "⌘C" else "Ctrl+C", store.t("copy"), false) {
                onSendCombo("c", "KeyC", !isRemoteMac, isRemoteMac)
            }
        }
        item {
            ShortcutChip(if (isRemoteMac) "⌘V" else "Ctrl+V", store.t("pasteClipboard"), false) {
                onSendCombo("v", "KeyV", !isRemoteMac, isRemoteMac)
            }
        }
        item {
            ShortcutChip(if (isRemoteMac) "⌘Z" else "Ctrl+Z", "Undo", false) {
                onSendCombo("z", "KeyZ", !isRemoteMac, isRemoteMac)
            }
        }
    }
}

@Composable
private fun ShortcutChip(
    label: String,
    contentDesc: String,
    active: Boolean,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    Box(
        modifier = Modifier
            .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { contentDescription = contentDesc },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .clip(RoundedCornerShape(10.dp))
                .background(if (active) p.stageText else p.stagePill)
                .padding(horizontal = 10.dp, vertical = 8.dp),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                text = label,
                color = if (active) p.stage else p.stageText,
                fontSize = PebbleFont.caption,
                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
            )
        }
    }
}
