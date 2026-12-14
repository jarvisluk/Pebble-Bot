package ai.pebble.android.ui.desktop

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.displayCutoutPadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageTab
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.hypot

enum class DesktopInputMode {
    DIRECT_TOUCH,
    TRACKPAD,
}

data class MappedDesktopPoint(
    val x: Double,
    val y: Double,
    val nx: Double,
    val ny: Double,
)

internal fun mapDesktopCanvasPointFull(
    posX: Float,
    posY: Float,
    boxW: Float,
    boxH: Float,
    meta: DesktopStreamMeta?,
    clamp: Boolean = false,
): MappedDesktopPoint? {
    val m = meta ?: return null
    if (m.imageWidth <= 0 || m.imageHeight <= 0 || boxW <= 0f || boxH <= 0f) return null
    val scale = minOf(boxW / m.imageWidth.toFloat(), boxH / m.imageHeight.toFloat())
    val dw = m.imageWidth.toFloat() * scale
    val dh = m.imageHeight.toFloat() * scale
    var rx = (posX - (boxW - dw) / 2f) / dw
    var ry = (posY - (boxH - dh) / 2f) / dh
    if (rx !in 0f..1f || ry !in 0f..1f) {
        if (!clamp) return null
        rx = rx.coerceIn(0f, 1f)
        ry = ry.coerceIn(0f, 1f)
    }
    val nx = rx.toDouble().coerceIn(0.0, 1.0)
    val ny = ry.toDouble().coerceIn(0.0, 1.0)
    return MappedDesktopPoint(
        x = m.logicalX + nx * m.logicalWidth,
        y = m.logicalY + ny * m.logicalHeight,
        nx = nx,
        ny = ny,
    )
}

internal fun mapDesktopCanvasPoint(
    posX: Float,
    posY: Float,
    boxW: Float,
    boxH: Float,
    meta: DesktopStreamMeta?,
    clamp: Boolean = false,
): Pair<Double, Double>? {
    val pt = mapDesktopCanvasPointFull(posX, posY, boxW, boxH, meta, clamp) ?: return null
    return pt.x to pt.y
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun StageDesktopCanvas(
    store: PebbleStore,
    target: String,
    preset: String,
    sessionState: DesktopSessionState,
    activeTier: DesktopTransportTier,
    attemptId: Long,
    videoActive: Boolean,
    reconnectGen: Int = 0,
    wsUrl: String,
    wsStreamKey: String,
    desktopStream: DesktopStreamHub,
    fallbackBitmap: ImageBitmap?,
    streamMeta: DesktopStreamMeta?,
    streamConnected: Boolean,
    streamFps: Int = 0,
    streamBitrateKbps: Int = 0,
    activeCodecLabel: String = "",
    controlConnected: Boolean,
    controlWarningCode: String,
    controlWarningMessage: String,
    controlHolderName: String = "",
    accessibilityDenied: Boolean,
    streamCtrl: H264StreamController,
    errorCode: String,
    errorMessage: String,
    activeTakeover: TakeoverRequest?,
    inputMode: DesktopInputMode = DesktopInputMode.DIRECT_TOUCH,
    remotePlatform: String = "",
    localHintText: String = "",
    showText: Boolean,
    draft: String,
    isFullscreen: Boolean = false,
    isCompact: Boolean = false,
    streaming: Boolean = false,
    onToggleStreaming: () -> Unit = {},
    onToggleText: () -> Unit = {},
    onToggleInputMode: () -> Unit = {},
    onEnterFullscreen: () -> Unit = {},
    onExitFullscreen: () -> Unit = {},
    standalone: Boolean = false,
    allTargets: List<DesktopTarget> = emptyList(),
    onSelectTarget: (String) -> Unit = {},
    onSelectPreset: (String) -> Unit = {},
    onOpenAllScreens: () -> Unit = {},
    onDraftChange: (String) -> Unit,
    onCloseText: () -> Unit,
    onSendText: () -> Unit,
    onSendKeyEvent: (key: String, code: String, modifiers: DesktopStickyModifiers) -> Unit = { _, _, _ -> },
    onPasteClipboard: () -> Unit = {},
    onSendControlMove: (DesktopControlInputEvent) -> Unit,
    onSendControlEvent: (DesktopControlInputEvent) -> Unit,
    onSendLegacyInput: (Map<String, Any?>) -> Unit,
    onSwitchBackLocal: () -> Unit,
    onResolveTakeover: (String) -> Unit,
    onWsOpen: (Long) -> Unit,
    onFrameRendered: (Long, Boolean, String) -> Unit,
    onMeta: (DesktopStreamMeta) -> Unit,
    onStreamStatus: (Boolean, Int, Int) -> Unit,
    onStreamError: (Long, String, String, Boolean) -> Unit,
    onDecodeError: (Long, String) -> Unit,
    onRetryConnect: () -> Unit,
    onResumeStream: () -> Unit,
    onSwitchCompatMode: () -> Unit,
    onWakeTarget: () -> Unit,
    onOpenPermissionSettings: (String) -> Unit,
    onDismissControlWarning: () -> Unit,
    onRetryControlPermission: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val stageBg = p.stage
    val pillBg = p.stagePill
    val pillText = p.stageText
    val pillMute = p.stageMute
    val haptic = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    val focusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current

    var viewport by remember(target) { mutableStateOf(DesktopViewportState()) }
    var virtualCursor by remember(target) { mutableStateOf(DesktopVirtualCursorState()) }
    var stickyMods by remember(target) { mutableStateOf(DesktopStickyModifiers()) }
    var tapRipple by remember { mutableStateOf<DesktopTapRipple?>(null) }
    var rippleSeq by remember { mutableLongStateOf(0L) }

    LaunchedEffect(showText) {
        if (showText) {
            runCatching { focusRequester.requestFocus() }
            keyboardController?.show()
        } else {
            stickyMods = DesktopStickyModifiers()
            keyboardController?.hide()
        }
    }

    fun triggerRipple(pos: Offset, isRightClick: Boolean) {
        val nextId = rippleSeq + 1L
        rippleSeq = nextId
        tapRipple = DesktopTapRipple(id = nextId, pos = pos, isRightClick = isRightClick)
        scope.launch {
            delay(320L)
            if (tapRipple?.id == nextId) {
                tapRipple = null
            }
        }
    }

    fun dispatchKeyWithSticky(keyName: String, codeName: String) {
        val mods = stickyMods
        if (mods.hasAny) {
            stickyMods = DesktopStickyModifiers()
        }
        onSendKeyEvent(keyName, codeName, mods)
    }

    fun dispatchCombo(keyName: String, codeName: String, ctrl: Boolean, meta: Boolean) {
        val mods = DesktopStickyModifiers(
            ctrl = ctrl || stickyMods.ctrl,
            alt = stickyMods.alt,
            meta = meta || stickyMods.meta,
            shift = stickyMods.shift,
        )
        if (stickyMods.hasAny) {
            stickyMods = DesktopStickyModifiers()
        }
        onSendKeyEvent(keyName, codeName, mods)
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(stageBg),
    ) {
        val fullscreenCutoutModifier = if (isFullscreen) Modifier.displayCutoutPadding() else Modifier
        if (store.activeDesktopTarget.temporary) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .then(fullscreenCutoutModifier)
                    .padding(horizontal = 12.dp, vertical = 4.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .background(pillBg)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = store.t("tempDesktopBanner", mapOf("name" to (store.activeDesktopTarget.name ?: store.activeDesktopTarget.target))),
                    color = pillText,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    onClick = onSwitchBackLocal,
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                ) {
                    Text(store.t("switchBackLocal"), color = pillText, fontSize = PebbleFont.caption)
                }
            }
        }

        if (activeTakeover != null) {
            var takeoverExpanded by remember(activeTakeover.id) { mutableStateOf(false) }
            val botLabel = activeTakeover.botName.orEmpty().trim()
            val titleText = if (botLabel.isEmpty()) store.t("takeoverTitle") else "${store.t("takeoverTitle")} · $botLabel"
            val reasonText = activeTakeover.reason.orEmpty().trim()
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .then(fullscreenCutoutModifier)
                    .padding(horizontal = 12.dp, vertical = 4.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .background(pillBg)
                    .padding(horizontal = 12.dp, vertical = 4.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(8.dp))
                            .clickable(enabled = reasonText.isNotEmpty()) { takeoverExpanded = !takeoverExpanded }
                            .padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(painterResource(PebbleIcons.PanTool), contentDescription = null, tint = p.busy, modifier = Modifier.size(16.dp))
                        Text(
                            text = titleText,
                            color = pillText,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (!takeoverExpanded && reasonText.isNotEmpty()) {
                            Text(
                                text = "·",
                                color = pillMute,
                                fontSize = PebbleFont.secondary,
                            )
                            Text(
                                text = reasonText,
                                color = pillMute,
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                        if (reasonText.isNotEmpty()) {
                            Icon(
                                painter = painterResource(if (takeoverExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                contentDescription = null,
                                tint = pillMute,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                    Button(
                        onClick = { onResolveTakeover(activeTakeover.id) },
                        colors = ButtonDefaults.buttonColors(containerColor = pillText, contentColor = stageBg),
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(store.t("doneResumeAI"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                    }
                }
                if (takeoverExpanded && reasonText.isNotEmpty()) {
                    Text(
                        text = reasonText,
                        color = pillText,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(start = 22.dp, bottom = 6.dp),
                    )
                }
            }
        }

        BoxWithConstraints(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth(),
        ) {
            val density = LocalDensity.current
            val boxW = with(density) { maxWidth.toPx() }
            val boxH = with(density) { maxHeight.toPx() }
            val currentBoxW by rememberUpdatedState(boxW)
            val currentBoxH by rememberUpdatedState(boxH)
            val currentMeta by rememberUpdatedState(streamMeta)
            val currentStreamConnected by rememberUpdatedState(streamConnected)
            val currentControlConnected by rememberUpdatedState(controlConnected)
            val currentOnSendControlMove by rememberUpdatedState(onSendControlMove)
            val currentOnSendControlEvent by rememberUpdatedState(onSendControlEvent)
            val currentOnSendLegacyInput by rememberUpdatedState(onSendLegacyInput)
            val currentViewport by rememberUpdatedState(viewport)
            val currentCursor by rememberUpdatedState(virtualCursor)
            val currentInputMode by rememberUpdatedState(inputMode)
            val doubleTapTracker = remember(density.density) {
                DesktopDoubleTapTracker(maxDistancePx = 28f * density.density)
            }
            val lastTrackpadTapMs = remember { mutableLongStateOf(-10_000L) }
            var lastBoxSize by remember { mutableStateOf(0f to 0f) }

            LaunchedEffect(boxW, boxH) {
                if (boxW <= 0f || boxH <= 0f) return@LaunchedEffect
                val (prevW, prevH) = lastBoxSize
                lastBoxSize = boxW to boxH
                if (prevW > 0f && prevH > 0f) {
                    val wasLandscape = prevW > prevH
                    val nowLandscape = boxW > boxH
                    if (wasLandscape != nowLandscape) {
                        viewport = DesktopViewportState()
                    } else if (viewport.isZoomed) {
                        val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                        val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                        viewport = viewport.clamped(boxW, boxH, iw, ih)
                    }
                }
            }

            fun mapScreenPoint(pos: Offset, clamp: Boolean = false): MappedDesktopPoint? {
                val contentPos = currentViewport.viewportToContent(pos, currentBoxW, currentBoxH)
                return mapDesktopCanvasPointFull(
                    posX = contentPos.x,
                    posY = contentPos.y,
                    boxW = currentBoxW,
                    boxH = currentBoxH,
                    meta = currentMeta,
                    clamp = clamp,
                )
            }

            fun mapNormalizedPoint(nx: Double, ny: Double): MappedDesktopPoint? {
                val m = currentMeta ?: return null
                if (m.logicalWidth <= 0.0 || m.logicalHeight <= 0.0) return null
                val cx = nx.coerceIn(0.0, 1.0)
                val cy = ny.coerceIn(0.0, 1.0)
                return MappedDesktopPoint(
                    x = m.logicalX + cx * m.logicalWidth,
                    y = m.logicalY + cy * m.logicalHeight,
                    nx = cx,
                    ny = cy,
                )
            }

            fun emitMove(pt: MappedDesktopPoint) {
                if (currentControlConnected) {
                    currentOnSendControlMove(
                        DesktopControlInputEvent(
                            kind = "move",
                            nx = pt.nx,
                            ny = pt.ny,
                            x = pt.x,
                            y = pt.y,
                        ),
                    )
                } else if (currentStreamConnected) {
                    streamCtrl.sendInput(mapOf("kind" to "move", "x" to pt.x, "y" to pt.y))
                }
            }

            fun emitPointerDiscrete(kind: String, pt: MappedDesktopPoint, button: String? = null, clickCount: Int? = null) {
                if (currentControlConnected) {
                    currentOnSendControlEvent(
                        DesktopControlInputEvent(
                            kind = kind,
                            nx = pt.nx,
                            ny = pt.ny,
                            x = pt.x,
                            y = pt.y,
                            button = button,
                            clickCount = clickCount,
                        ),
                    )
                } else if (currentStreamConnected) {
                    val map = LinkedHashMap<String, Any?>()
                    map["kind"] = kind
                    map["x"] = pt.x
                    map["y"] = pt.y
                    if (button != null) map["button"] = button
                    if (clickCount != null && clickCount > 0) map["clickCount"] = clickCount
                    streamCtrl.sendInput(map)
                } else {
                    val map = LinkedHashMap<String, Any?>()
                    map["kind"] = kind
                    map["x"] = pt.x
                    map["y"] = pt.y
                    if (button != null) map["button"] = button
                    if (clickCount != null && clickCount > 0) map["clickCount"] = clickCount
                    currentOnSendLegacyInput(map)
                }
            }

            fun emitWheel(dxPx: Float, dyPx: Float, anchorScreenPos: Offset?) {
                val anchor = if (currentInputMode == DesktopInputMode.TRACKPAD) {
                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)
                } else {
                    anchorScreenPos?.let { mapScreenPoint(it, clamp = true) }
                }
                val dxDp = dxPx / maxOf(density.density, 1f)
                val dyDp = dyPx / maxOf(density.density, 1f)
                val (wheelDx, wheelDy) = DesktopTwoFingerGesture.wheelDelta(dxDp, dyDp)
                if (abs(wheelDx) < 0.5 && abs(wheelDy) < 0.5) return
                if (currentControlConnected) {
                    currentOnSendControlEvent(
                        DesktopControlInputEvent(
                            kind = "wheel",
                            nx = anchor?.nx,
                            ny = anchor?.ny,
                            x = anchor?.x,
                            y = anchor?.y,
                            dx = wheelDx,
                            dy = wheelDy,
                        ),
                    )
                } else {
                    val deltaY = (dyDp / 12f).toInt().coerceIn(-10, 10)
                    val deltaX = (dxDp / 12f).toInt().coerceIn(-10, 10)
                    val body = mapOf("kind" to "scroll", "deltaX" to deltaX, "deltaY" to deltaY)
                    if (currentStreamConnected) {
                        streamCtrl.sendInput(body)
                    } else {
                        currentOnSendLegacyInput(body)
                    }
                }
            }

            val dragThresholdPx = 10f * density.density
            val trackpadThresholdPx = 6f * density.density

            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clipToBounds()
                    .pointerInput(target) {
                        awaitEachGesture {
                            val down = awaitFirstDown(requireUnconsumed = false)
                            val downTime = System.currentTimeMillis()
                            val startPos = down.position
                            var lastPos = startPos
                            var isViewportPanning = false
                            var isDirectDragging = false
                            var didDirectDrag = false
                            var isTrackpadMoving = false
                            var isTrackpadDragging = false
                            var didTrackpadDrag = false
                            var lastMoveSent = 0L
                            var lastMappedPoint: MappedDesktopPoint? = null

                            var twoFingerActive = false
                            var twoFingerStartTime = 0L
                            var twoFingerStartMid = Offset.Zero
                            var twoFingerStartDist = 0f
                            var twoFingerLastMid = Offset.Zero
                            var twoFingerLastDist = 0f
                            var isPinchPan = false
                            var isTwoFingerScroll = false
                            var pendingWheelDxPx = 0f
                            var pendingWheelDyPx = 0f
                            var lastWheelSentMs = 0L
                            var lastWheelAnchor: Offset? = null

                            fun flushWheel(nowMs: Long) {
                                val dxPx = pendingWheelDxPx
                                val dyPx = pendingWheelDyPx
                                val anchor = lastWheelAnchor
                                pendingWheelDxPx = 0f
                                pendingWheelDyPx = 0f
                                lastWheelAnchor = null
                                if (abs(dxPx) > 0.5f || abs(dyPx) > 0.5f) {
                                    lastWheelSentMs = nowMs
                                    emitWheel(dxPx, dyPx, anchor)
                                }
                            }

                            val mode = currentInputMode
                            val armTrackpadDrag = mode == DesktopInputMode.TRACKPAD &&
                                (downTime - lastTrackpadTapMs.longValue <= 320L)

                            var longPressJob: Job? = scope.launch {
                                delay(DesktopSingleFingerGesture.LONG_PRESS_DRAG_DELAY_MS)
                                if (twoFingerActive || isViewportPanning || isDirectDragging || isTrackpadMoving || isTrackpadDragging) {
                                    return@launch
                                }
                                if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                    mapScreenPoint(startPos, clamp = false)?.let { pt ->
                                        isDirectDragging = true
                                        didDirectDrag = true
                                        lastMappedPoint = pt
                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                        emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                        triggerRipple(startPos, isRightClick = false)
                                        virtualCursor = currentCursor.synced(pt.nx, pt.ny)
                                    }
                                } else {
                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                        isTrackpadDragging = true
                                        didTrackpadDrag = true
                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                        virtualCursor = currentCursor.copy(dragging = true)
                                        emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                    }
                                }
                            }

                            try {
                                while (true) {
                                    val ev = awaitPointerEvent()
                                    val pressed = ev.changes.filter { it.pressed }
                                    if (pressed.isEmpty()) break

                                    if (pressed.size >= 2) {
                                        longPressJob?.cancel()
                                        longPressJob = null
                                        isViewportPanning = false
                                        if (isDirectDragging) {
                                            isDirectDragging = false
                                            val releasePt = mapScreenPoint(lastPos, clamp = true) ?: lastMappedPoint
                                            if (releasePt != null) {
                                                emitPointerDiscrete("up", releasePt, button = "left")
                                            }
                                        }
                                        if (isTrackpadDragging) {
                                            isTrackpadDragging = false
                                            mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                                emitPointerDiscrete("up", pt, button = "left")
                                            }
                                            virtualCursor = currentCursor.copy(dragging = false)
                                        }
                                        val p0 = pressed[0].position
                                        val p1 = pressed[1].position
                                        val mid = Offset((p0.x + p1.x) / 2f, (p0.y + p1.y) / 2f)
                                        val dist = maxOf(1f, hypot((p1.x - p0.x).toDouble(), (p1.y - p0.y).toDouble()).toFloat())

                                        if (!twoFingerActive) {
                                            twoFingerActive = true
                                            twoFingerStartTime = System.currentTimeMillis()
                                            twoFingerStartMid = mid
                                            twoFingerStartDist = dist
                                            twoFingerLastMid = mid
                                            twoFingerLastDist = dist
                                        } else {
                                            val panDx = mid.x - twoFingerLastMid.x
                                            val panDy = mid.y - twoFingerLastMid.y
                                            if (!isPinchPan && !isTwoFingerScroll) {
                                                val distChangeDp = abs(dist - twoFingerStartDist) / maxOf(density.density, 1f)
                                                val totalPanDp = hypot(
                                                    (mid.x - twoFingerStartMid.x).toDouble(),
                                                    (mid.y - twoFingerStartMid.y).toDouble(),
                                                ).toFloat() / maxOf(density.density, 1f)
                                                when (DesktopTwoFingerGesture.classify(distChangeDp, totalPanDp)) {
                                                    DesktopTwoFingerGestureKind.PINCH -> {
                                                        isPinchPan = true
                                                        val factor = dist / maxOf(1f, twoFingerLastDist)
                                                        val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                        val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                        viewport = currentViewport.applyingZoom(
                                                            factor = factor,
                                                            anchorX = twoFingerLastMid.x,
                                                            anchorY = twoFingerLastMid.y,
                                                            panDx = panDx,
                                                            panDy = panDy,
                                                            boxW = currentBoxW,
                                                            boxH = currentBoxH,
                                                            imageW = iw,
                                                            imageH = ih,
                                                        )
                                                    }
                                                    DesktopTwoFingerGestureKind.SCROLL -> {
                                                        isTwoFingerScroll = true
                                                        pendingWheelDxPx += panDx
                                                        pendingWheelDyPx += panDy
                                                        lastWheelAnchor = mid
                                                        val now = System.currentTimeMillis()
                                                        if (now - lastWheelSentMs >= 24L) {
                                                            flushWheel(now)
                                                        }
                                                    }
                                                    DesktopTwoFingerGestureKind.PENDING -> Unit
                                                }
                                            } else if (isPinchPan) {
                                                val factor = dist / maxOf(1f, twoFingerLastDist)
                                                val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                viewport = currentViewport.applyingZoom(
                                                    factor = factor,
                                                    anchorX = twoFingerLastMid.x,
                                                    anchorY = twoFingerLastMid.y,
                                                    panDx = panDx,
                                                    panDy = panDy,
                                                    boxW = currentBoxW,
                                                    boxH = currentBoxH,
                                                    imageW = iw,
                                                    imageH = ih,
                                                )
                                            } else if (isTwoFingerScroll) {
                                                pendingWheelDxPx += panDx
                                                pendingWheelDyPx += panDy
                                                lastWheelAnchor = mid
                                                val now = System.currentTimeMillis()
                                                if (now - lastWheelSentMs >= 24L) {
                                                    flushWheel(now)
                                                }
                                            }
                                            twoFingerLastMid = mid
                                            twoFingerLastDist = dist
                                        }
                                    } else if (!twoFingerActive) {
                                        val ch = pressed.first()
                                        val pos = ch.position
                                        val dx = pos.x - lastPos.x
                                        val dy = pos.y - lastPos.y
                                        lastPos = pos

                                        if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                            if (isViewportPanning) {
                                                val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                viewport = currentViewport.applyingPan(dx, dy, currentBoxW, currentBoxH, iw, ih)
                                            } else if (isDirectDragging) {
                                                val now = System.currentTimeMillis()
                                                if (now - lastMoveSent >= 16L) {
                                                    lastMoveSent = now
                                                    mapScreenPoint(pos, clamp = true)?.let { pt ->
                                                        lastMappedPoint = pt
                                                        emitMove(pt)
                                                    }
                                                }
                                            } else if (hypot((pos.x - startPos.x).toDouble(), (pos.y - startPos.y).toDouble()).toFloat() >= dragThresholdPx) {
                                                longPressJob?.cancel()
                                                longPressJob = null
                                                when (
                                                    DesktopSingleFingerGesture.classifyDirectMove(
                                                        isZoomed = currentViewport.isZoomed,
                                                        readOnly = false,
                                                        longPressDragActive = false,
                                                    )
                                                ) {
                                                    DesktopSingleFingerMoveAction.VIEWPORT_PAN -> {
                                                        isViewportPanning = true
                                                        val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                        val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                        viewport = currentViewport.applyingPan(dx, dy, currentBoxW, currentBoxH, iw, ih)
                                                    }
                                                    DesktopSingleFingerMoveAction.MOUSE_DRAG -> {
                                                        mapScreenPoint(startPos, clamp = false)?.let { pt ->
                                                            isDirectDragging = true
                                                            didDirectDrag = true
                                                            lastMappedPoint = pt
                                                            emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                                        }
                                                    }
                                                    DesktopSingleFingerMoveAction.IGNORE -> Unit
                                                }
                                            }
                                        } else {
                                            if (!isTrackpadMoving && !isTrackpadDragging &&
                                                hypot((pos.x - startPos.x).toDouble(), (pos.y - startPos.y).toDouble()).toFloat() >= trackpadThresholdPx
                                            ) {
                                                longPressJob?.cancel()
                                                longPressJob = null
                                                if (armTrackpadDrag) {
                                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                                        isTrackpadDragging = true
                                                        didTrackpadDrag = true
                                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                        virtualCursor = currentCursor.copy(dragging = true)
                                                        emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                                    }
                                                } else {
                                                    isTrackpadMoving = true
                                                }
                                            }
                                            if (isTrackpadMoving || isTrackpadDragging) {
                                                val nextCursor = currentCursor.movedBy(
                                                    dxPx = dx,
                                                    dyPx = dy,
                                                    boxW = currentBoxW,
                                                    boxH = currentBoxH,
                                                    viewportScale = currentViewport.scale,
                                                    density = density.density,
                                                ).copy(dragging = isTrackpadDragging)
                                                virtualCursor = nextCursor
                                                if (currentViewport.isZoomed) {
                                                    nextCursor.screenOffset(currentBoxW, currentBoxH, currentMeta, currentViewport)?.let { cursorPt ->
                                                        val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                        val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                        val nextVp = currentViewport.ensuringVisible(cursorPt, currentBoxW, currentBoxH, iw, ih)
                                                        if (nextVp != currentViewport) {
                                                            viewport = nextVp
                                                        }
                                                    }
                                                }
                                                val now = System.currentTimeMillis()
                                                if (now - lastMoveSent >= 16L) {
                                                    lastMoveSent = now
                                                    mapNormalizedPoint(nextCursor.nx, nextCursor.ny)?.let { pt ->
                                                        emitMove(pt)
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                            } finally {
                                longPressJob?.cancel()
                                if (isTwoFingerScroll) {
                                    flushWheel(System.currentTimeMillis())
                                }
                                if (isDirectDragging) {
                                    isDirectDragging = false
                                    val releasePt = mapScreenPoint(lastPos, clamp = true) ?: lastMappedPoint
                                    if (releasePt != null) {
                                        emitPointerDiscrete("up", releasePt, button = "left")
                                    }
                                }
                                if (isTrackpadDragging) {
                                    isTrackpadDragging = false
                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                        emitPointerDiscrete("up", pt, button = "left")
                                    }
                                    virtualCursor = currentCursor.copy(dragging = false)
                                }
                                if (isPinchPan) {
                                    val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                    val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                    viewport = currentViewport.snappedAfterGesture(currentBoxW, currentBoxH, iw, ih)
                                }
                            }

                            if (twoFingerActive) {
                                if (!isPinchPan && !isTwoFingerScroll && DesktopTwoFingerGesture.isRightClickTap(System.currentTimeMillis() - twoFingerStartTime)) {
                                    val pt = if (mode == DesktopInputMode.TRACKPAD) {
                                        mapNormalizedPoint(currentCursor.nx, currentCursor.ny)
                                    } else {
                                        mapScreenPoint(twoFingerStartMid, clamp = false)
                                    }
                                    if (pt != null) {
                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                        emitPointerDiscrete("right_click", pt, button = "right", clickCount = 1)
                                        triggerRipple(twoFingerStartMid, isRightClick = true)
                                    }
                                }
                            } else if (!isViewportPanning && !didDirectDrag && !didTrackpadDrag && !isTrackpadMoving) {
                                val now = System.currentTimeMillis()
                                if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                    val contentPos = currentViewport.viewportToContent(startPos, currentBoxW, currentBoxH)
                                    val clicks = doubleTapTracker.recordTap(contentPos, now)
                                    mapScreenPoint(startPos, clamp = false)?.let { pt ->
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        emitPointerDiscrete(
                                            kind = if (clicks >= 2) "double_click" else "click",
                                            pt = pt,
                                            button = "left",
                                            clickCount = clicks,
                                        )
                                        triggerRipple(startPos, isRightClick = false)
                                        virtualCursor = currentCursor.synced(pt.nx, pt.ny)
                                    }
                                } else {
                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                        val keyPos = Offset((currentCursor.nx * 1000.0).toFloat(), (currentCursor.ny * 1000.0).toFloat())
                                        val clicks = doubleTapTracker.recordTap(keyPos, now)
                                        lastTrackpadTapMs.longValue = now
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        emitPointerDiscrete(
                                            kind = if (clicks >= 2) "double_click" else "click",
                                            pt = pt,
                                            button = "left",
                                            clickCount = clicks,
                                        )
                                        triggerRipple(startPos, isRightClick = false)
                                    }
                                }
                            }
                        }
                    },
            ) {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .graphicsLayer {
                            scaleX = viewport.scale
                            scaleY = viewport.scale
                            translationX = viewport.offsetX
                            translationY = viewport.offsetY
                        },
                ) {
                    if (activeTier == DesktopTransportTier.DEGRADED_POLLING) {
                        fallbackBitmap?.let { bmp ->
                            Image(
                                bitmap = bmp,
                                contentDescription = null,
                                contentScale = ContentScale.Fit,
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                    } else if (wsUrl.isNotEmpty()) {
                        key(target) {
                            H264SurfaceView(
                                url = wsUrl,
                                token = store.authToken,
                                streamKey = wsStreamKey,
                                preset = preset,
                                isV2 = activeTier.isV2,
                                attemptId = attemptId,
                                active = videoActive,
                                reconnectGen = reconnectGen,
                                owner = DesktopStreamOwner.STAGE,
                                streamHub = desktopStream,
                                controller = streamCtrl,
                                onWsOpen = onWsOpen,
                                onFrameRendered = onFrameRendered,
                                onMeta = onMeta,
                                onStatus = onStreamStatus,
                                onStreamError = onStreamError,
                                onDecodeError = onDecodeError,
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                    }
                }

                if (inputMode == DesktopInputMode.TRACKPAD &&
                    (sessionState == DesktopSessionState.Streaming || sessionState == DesktopSessionState.DegradedPolling)
                ) {
                    virtualCursor.screenOffset(boxW, boxH, streamMeta, viewport)?.let { cursorPos ->
                        DesktopVirtualCursorOverlay(
                            pos = cursorPos,
                            dragging = virtualCursor.dragging,
                        )
                    }
                }

                tapRipple?.let { ripple ->
                    DesktopTapRippleOverlay(ripple = ripple)
                }

                DesktopInfoPanel(
                    store = store,
                    sessionState = sessionState,
                    activeTier = activeTier,
                    activeCodecLabel = activeCodecLabel,
                    hasFallbackBitmap = fallbackBitmap != null,
                    fps = streamFps,
                    bitrateKbps = streamBitrateKbps,
                    modifier = Modifier
                        .align(Alignment.TopStart)
                        .then(fullscreenCutoutModifier)
                        .padding(10.dp),
                )

                if (localHintText.isNotEmpty() &&
                    (sessionState == DesktopSessionState.Streaming || sessionState == DesktopSessionState.DegradedPolling)
                ) {
                    Surface(
                        color = pillBg.copy(alpha = 0.92f),
                        shape = CircleShape,
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .padding(12.dp),
                    ) {
                        Text(
                            text = localHintText,
                            color = pillText,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                        )
                    }
                }

                when (sessionState) {
                    DesktopSessionState.Connecting -> {
                        Column(
                            modifier = Modifier
                                .align(Alignment.Center)
                                .padding(20.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            CircularProgressIndicator(color = pillText, strokeWidth = 2.dp)
                            Text(
                                text = store.t("deskStateConnecting"),
                                color = pillMute,
                                fontSize = PebbleFont.body,
                                textAlign = TextAlign.Center,
                            )
                        }
                    }
                    DesktopSessionState.WaitingFirstFrame -> {
                        Column(
                            modifier = Modifier
                                .align(Alignment.Center)
                                .padding(20.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            CircularProgressIndicator(color = pillText, strokeWidth = 2.dp)
                            Text(
                                text = store.t("deskStateWaitingFrame"),
                                color = pillMute,
                                fontSize = PebbleFont.body,
                                textAlign = TextAlign.Center,
                            )
                        }
                    }
                    DesktopSessionState.DegradedPolling -> {
                        if (fallbackBitmap == null) {
                            Column(
                                modifier = Modifier
                                    .align(Alignment.Center)
                                    .padding(20.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                CircularProgressIndicator(color = pillText, strokeWidth = 2.dp)
                                Text(
                                    text = store.t("deskStateWaitingFrame"),
                                    color = pillMute,
                                    fontSize = PebbleFont.body,
                                    textAlign = TextAlign.Center,
                                )
                            }
                        }
                    }
                    DesktopSessionState.Reconnecting -> {
                        Surface(
                            color = pillBg,
                            shape = CircleShape,
                            modifier = Modifier
                                .align(Alignment.BottomCenter)
                                .padding(12.dp),
                        ) {
                            Row(
                                modifier = Modifier.padding(start = 14.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                CircularProgressIndicator(
                                    color = pillText,
                                    strokeWidth = 2.dp,
                                    modifier = Modifier.size(16.dp),
                                )
                                Text(
                                    text = store.t("deskStateReconnecting"),
                                    color = pillText,
                                    fontSize = PebbleFont.secondary,
                                )
                                TextButton(
                                    onClick = onRetryConnect,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                                ) {
                                    Text(
                                        text = store.t("retry"),
                                        color = pillText,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                        }
                    }
                    DesktopSessionState.Paused -> {
                        Box(
                            modifier = Modifier
                                .fillMaxSize()
                                .background(Color.Black.copy(alpha = 0.56f))
                                .pointerInput(Unit) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            awaitPointerEvent().changes.forEach { it.consume() }
                                        }
                                    }
                                },
                            contentAlignment = Alignment.Center,
                        ) {
                            Column(
                                modifier = Modifier.padding(24.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Text(
                                    text = store.t("deskStatePaused"),
                                    color = pillText,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    textAlign = TextAlign.Center,
                                )
                                Button(
                                    onClick = onResumeStream,
                                    colors = ButtonDefaults.buttonColors(containerColor = pillText, contentColor = stageBg),
                                ) {
                                    Text(store.t("resume"), fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                                }
                            }
                        }
                    }
                    DesktopSessionState.BlockedPermission -> {
                        Box(
                            modifier = Modifier
                                .fillMaxSize()
                                .background(Color.Black.copy(alpha = 0.80f))
                                .pointerInput(Unit) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            awaitPointerEvent().changes.forEach { it.consume() }
                                        }
                                    }
                                },
                            contentAlignment = Alignment.Center,
                        ) {
                            Column(
                                modifier = Modifier
                                    .widthIn(max = 380.dp)
                                    .padding(24.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Warning),
                                    contentDescription = null,
                                    tint = p.busy,
                                    modifier = Modifier.size(30.dp),
                                )
                                Text(
                                    text = DesktopV2Protocol.resolveErrorMessage(
                                        errorCode.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED },
                                        errorMessage,
                                        store::t,
                                    ),
                                    color = pillText,
                                    fontSize = PebbleFont.body,
                                    textAlign = TextAlign.Center,
                                )
                                Text(
                                    text = store.t("deskRestartToApplyPerm"),
                                    color = pillMute,
                                    fontSize = PebbleFont.secondary,
                                    textAlign = TextAlign.Center,
                                )
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Button(
                                        onClick = { onOpenPermissionSettings("screen_recording") },
                                        colors = ButtonDefaults.buttonColors(containerColor = pillText, contentColor = stageBg),
                                    ) {
                                        Text(
                                            store.t("deskPermOpenSettings"),
                                            fontSize = PebbleFont.secondary,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                    FilledTonalButton(onClick = onRetryConnect) {
                                        Text(store.t("retry"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                    }
                                }
                                TextButton(onClick = onSwitchCompatMode) {
                                    Text(store.t("deskSwitchCompat"), color = pillMute, fontSize = PebbleFont.caption)
                                }
                            }
                        }
                    }
                    DesktopSessionState.Error -> {
                        Box(
                            modifier = Modifier
                                .fillMaxSize()
                                .background(Color.Black.copy(alpha = 0.80f))
                                .pointerInput(Unit) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            awaitPointerEvent().changes.forEach { it.consume() }
                                        }
                                    }
                                },
                            contentAlignment = Alignment.Center,
                        ) {
                            Column(
                                modifier = Modifier
                                    .widthIn(max = 380.dp)
                                    .padding(24.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Warning),
                                    contentDescription = null,
                                    tint = p.danger,
                                    modifier = Modifier.size(30.dp),
                                )
                                Text(
                                    text = DesktopV2Protocol.resolveErrorMessage(errorCode, errorMessage, store::t),
                                    color = pillText,
                                    fontSize = PebbleFont.body,
                                    textAlign = TextAlign.Center,
                                )
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Button(
                                        onClick = onRetryConnect,
                                        colors = ButtonDefaults.buttonColors(containerColor = pillText, contentColor = stageBg),
                                    ) {
                                        Text(store.t("retry"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                    }
                                    if (activeTier != DesktopTransportTier.DEGRADED_POLLING) {
                                        FilledTonalButton(onClick = onSwitchCompatMode) {
                                            Text(store.t("deskSwitchCompat"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                                        }
                                    }
                                    if (errorCode == DesktopV2Protocol.ERR_TARGET_OFFLINE) {
                                        OutlinedButton(onClick = onWakeTarget) {
                                            Text(store.t("stageScreenWake"), color = pillText, fontSize = PebbleFont.secondary)
                                        }
                                    }
                                }
                            }
                        }
                    }
                    DesktopSessionState.Streaming,
                    DesktopSessionState.Disconnected,
                    -> Unit
                }

                val effectiveWarnCode = if (accessibilityDenied) DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED else controlWarningCode
                val showControlWarning = (effectiveWarnCode.isNotEmpty() || controlWarningMessage.isNotBlank()) &&
                    sessionState != DesktopSessionState.BlockedPermission &&
                    sessionState != DesktopSessionState.Error
                if (showControlWarning) {
                    val bottomPad = if (sessionState == DesktopSessionState.Reconnecting) 60.dp else 12.dp
                    Surface(
                        color = pillBg,
                        shape = RoundedCornerShape(14.dp),
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .padding(start = 12.dp, end = 12.dp, bottom = bottomPad)
                            .widthIn(max = 520.dp),
                    ) {
                        Column(
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Warning),
                                    contentDescription = null,
                                    tint = p.busy,
                                    modifier = Modifier.size(18.dp),
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = DesktopV2Protocol.resolveErrorMessage(
                                            code = effectiveWarnCode,
                                            rawError = controlWarningMessage,
                                            translate = store::t,
                                            ownerClientName = controlHolderName,
                                            translateWithVars = store::t,
                                        ),
                                        color = pillText,
                                        fontSize = PebbleFont.secondary,
                                    )
                                    if (accessibilityDenied) {
                                        Text(
                                            text = store.t("deskRestartToApplyPerm"),
                                            color = pillMute,
                                            fontSize = PebbleFont.caption,
                                        )
                                    }
                                }
                                IconButton(
                                    onClick = onDismissControlWarning,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Close),
                                        contentDescription = store.t("dismiss"),
                                        tint = pillMute,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                            if (accessibilityDenied) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    FilledTonalButton(
                                        onClick = { onOpenPermissionSettings("accessibility") },
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("deskPermOpenSettings"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                    }
                                    TextButton(
                                        onClick = onRetryControlPermission,
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(store.t("retry"), color = pillText, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                    }
                                    if (activeTier != DesktopTransportTier.DEGRADED_POLLING) {
                                        TextButton(
                                            onClick = onSwitchCompatMode,
                                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                        ) {
                                            Text(store.t("deskSwitchCompat"), color = pillMute, fontSize = PebbleFont.caption)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                run {
                    var settingsMenuOpen by remember { mutableStateOf(false) }
                    Surface(
                        color = pillBg,
                        shape = RoundedCornerShape(16.dp),
                        shadowElevation = 6.dp,
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
                            .then(if (isFullscreen) Modifier.displayCutoutPadding() else Modifier)
                            .padding(12.dp),
                    ) {
                        Row(
                            modifier = Modifier.padding(4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            IconButton(
                                onClick = onToggleStreaming,
                            ) {
                                Icon(
                                    painter = painterResource(if (streaming) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                                    contentDescription = store.t(if (streaming) "pause" else "resume"),
                                    tint = pillMute,
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                            IconButton(
                                onClick = onToggleInputMode,
                            ) {
                                Box(
                                    modifier = Modifier
                                        .size(34.dp)
                                        .clip(RoundedCornerShape(10.dp))
                                        .background(if (inputMode == DesktopInputMode.TRACKPAD) pillText else Color.Transparent),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.PanTool),
                                        contentDescription = store.t(
                                            if (inputMode == DesktopInputMode.TRACKPAD) "deskInputTrackpad" else "deskInputDirectTouch",
                                        ),
                                        tint = if (inputMode == DesktopInputMode.TRACKPAD) stageBg else pillMute,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                            IconButton(
                                onClick = onToggleText,
                            ) {
                                Box(
                                    modifier = Modifier
                                        .size(34.dp)
                                        .clip(RoundedCornerShape(10.dp))
                                        .background(if (showText) pillText else Color.Transparent),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Keyboard),
                                        contentDescription = store.t("aaInput"),
                                        tint = if (showText) stageBg else pillMute,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                            Box {
                                IconButton(
                                    onClick = { settingsMenuOpen = true },
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Tune),
                                        contentDescription = store.t("settings"),
                                        tint = pillMute,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                                DropdownMenu(
                                    expanded = settingsMenuOpen,
                                    onDismissRequest = { settingsMenuOpen = false },
                                    containerColor = p.card,
                                ) {
                                    if (activeTier == DesktopTransportTier.DEGRADED_POLLING && fallbackBitmap != null) {
                                        DropdownMenuItem(
                                            text = { Text(store.t("deskFrameModeLabel", mapOf("fps" to "$streamFps")), color = p.mute, fontSize = PebbleFont.secondary) },
                                            enabled = false,
                                            onClick = {},
                                        )
                                        HorizontalDivider(color = p.s2)
                                    } else if (sessionState == DesktopSessionState.Streaming) {
                                        val codecLabel = activeCodecLabel.ifEmpty { activeTier.displayCodec }
                                        DropdownMenuItem(
                                            text = { Text("$codecLabel · $streamFps fps", color = p.mute, fontSize = PebbleFont.secondary) },
                                            enabled = false,
                                            onClick = {},
                                        )
                                        HorizontalDivider(color = p.s2)
                                    }
                                    val presets = listOf(
                                        "auto" to store.t("deskPresetAuto"),
                                        "ultra" to store.t("deskPresetUltra"),
                                        "high" to store.t("deskPresetHigh"),
                                        "medium" to store.t("deskPresetMedium"),
                                        "low" to store.t("deskPresetLow"),
                                    )
                                    presets.forEach { (id, lbl) ->
                                        DropdownMenuItem(
                                            text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (preset == id) {
                                                    Icon(
                                                        painter = painterResource(PebbleIcons.Check),
                                                        contentDescription = null,
                                                        tint = p.text,
                                                        modifier = Modifier.size(16.dp),
                                                    )
                                                }
                                            },
                                            onClick = {
                                                settingsMenuOpen = false
                                                onSelectPreset(id)
                                            },
                                        )
                                    }
                                    if (allTargets.size > 1) {
                                        HorizontalDivider(color = p.s2)
                                        allTargets.forEach { tr ->
                                            val lbl = tr.name?.trim().orEmpty().ifEmpty {
                                                if (tr.id == "local") store.t("localDesktopName") else tr.id
                                            }
                                            DropdownMenuItem(
                                                text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                                trailingIcon = {
                                                    if (target == tr.id) {
                                                        Icon(
                                                            painter = painterResource(PebbleIcons.Check),
                                                            contentDescription = null,
                                                            tint = p.text,
                                                            modifier = Modifier.size(16.dp),
                                                        )
                                                    }
                                                },
                                                onClick = {
                                                    settingsMenuOpen = false
                                                    onSelectTarget(tr.id)
                                                },
                                            )
                                        }
                                        if (standalone) {
                                            HorizontalDivider(color = p.s2)
                                            DropdownMenuItem(
                                                text = { Text(store.t("stageAllScreens"), color = p.text, fontSize = PebbleFont.body) },
                                                leadingIcon = {
                                                    Icon(
                                                        painter = painterResource(PebbleIcons.Devices),
                                                        contentDescription = null,
                                                        tint = p.text2,
                                                        modifier = Modifier.size(18.dp),
                                                    )
                                                },
                                                onClick = {
                                                    settingsMenuOpen = false
                                                    onOpenAllScreens()
                                                },
                                            )
                                        }
                                    }
                                }
                            }
                            if (isFullscreen) {
                                IconButton(
                                    onClick = onExitFullscreen,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(34.dp)
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(pillText),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            painter = painterResource(if (standalone) PebbleIcons.Close else PebbleIcons.CloseFullscreen),
                                            contentDescription = store.t(if (standalone) "closeDesktop" else "deskExitFullscreen"),
                                            tint = stageBg,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                            } else {
                                IconButton(
                                    onClick = onEnterFullscreen,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.OpenInFull),
                                        contentDescription = store.t("fullscreen"),
                                        tint = pillMute,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        if (showText) {
            val sentinel = "\u200B"
            val fieldValue = remember(draft) {
                val combined = sentinel + draft
                TextFieldValue(text = combined, selection = TextRange(combined.length))
            }
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .then(fullscreenCutoutModifier)
                    .padding(top = 6.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                DesktopTouchShortcutBar(
                    store = store,
                    remotePlatform = remotePlatform,
                    modifiers = stickyMods,
                    onModifiersChange = { stickyMods = it },
                    onSendKey = { k, c -> dispatchKeyWithSticky(k, c) },
                    onSendCombo = { k, c, ctrl, meta -> dispatchCombo(k, c, ctrl, meta) },
                    onPasteClipboard = onPasteClipboard,
                )

                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    IconButton(onClick = onCloseText) {
                        Box(
                            modifier = Modifier
                                .size(40.dp)
                                .clip(CircleShape)
                                .background(pillBg),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                painterResource(PebbleIcons.Close),
                                contentDescription = store.t("close"),
                                tint = pillText,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                    }
                    Surface(
                        color = pillBg,
                        shape = RoundedCornerShape(22.dp),
                        modifier = Modifier.weight(1f),
                    ) {
                        Box(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) {
                            if (draft.isEmpty()) {
                                Text(
                                    store.t("typeDesktopPh"),
                                    color = pillMute,
                                    fontSize = PebbleFont.body,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            BasicTextField(
                                value = fieldValue,
                                onValueChange = { next ->
                                    val raw = next.text
                                    if (!raw.startsWith(sentinel)) {
                                        if (draft.isEmpty()) {
                                            dispatchKeyWithSticky("Backspace", "Backspace")
                                        }
                                        val cleaned = raw.replace(sentinel, "")
                                        if (cleaned != draft) {
                                            onDraftChange(cleaned)
                                        }
                                        return@BasicTextField
                                    }
                                    val cleaned = raw.removePrefix(sentinel)
                                    if (stickyMods.hasAny) {
                                        val shortcut = DesktopStickyModifiers.shortcutKeyFromTypedDelta(draft, cleaned)
                                        if (shortcut != null) {
                                            dispatchKeyWithSticky(shortcut.first, shortcut.second)
                                            return@BasicTextField
                                        }
                                    }
                                    onDraftChange(cleaned)
                                },
                                singleLine = true,
                                textStyle = TextStyle(color = pillText, fontSize = PebbleFont.body),
                                cursorBrush = SolidColor(pillText),
                                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                                keyboardActions = KeyboardActions(
                                    onSend = {
                                        if (draft.isEmpty()) {
                                            dispatchKeyWithSticky("Return", "Enter")
                                        } else {
                                            onSendText()
                                        }
                                    },
                                ),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .focusRequester(focusRequester)
                                    .onPreviewKeyEvent { ev ->
                                        if (ev.type == KeyEventType.KeyDown && ev.key == Key.Backspace && draft.isEmpty()) {
                                            dispatchKeyWithSticky("Backspace", "Backspace")
                                            true
                                        } else {
                                            false
                                        }
                                    },
                            )
                        }
                    }
                    IconButton(
                        onClick = {
                            if (draft.isEmpty()) {
                                dispatchKeyWithSticky("Return", "Enter")
                            } else {
                                onSendText()
                            }
                        },
                    ) {
                        Box(
                            modifier = Modifier
                                .size(40.dp)
                                .clip(CircleShape)
                                .background(if (draft.isNotEmpty()) pillText else pillBg),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowUpward),
                                contentDescription = store.t(if (draft.isEmpty()) "keyEnter" else "send"),
                                tint = if (draft.isNotEmpty()) stageBg else pillText,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun StageExtensionPane(
    store: PebbleStore,
    tab: StageTab,
    inWideStage: Boolean,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val kindName = when (tab.kind) {
        StageKind.BROWSER -> store.t("stageExtensionKind_browser")
        StageKind.ARTIFACT -> store.t("stageExtensionKind_artifact")
        StageKind.MCP_APP -> store.t("stageExtensionKind_mcp_app")
        else -> tab.rawKind
    }
    val sub = tab.subtitle ?: tab.url ?: tab.resourceUri ?: tab.path

    val body: @Composable () -> Unit = {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(24.dp),
            contentAlignment = Alignment.Center,
        ) {
            Column(
                modifier = Modifier.widthIn(max = 420.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Icon(
                    painter = painterResource(StageStateOps.iconFor(tab.kind)),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(36.dp),
                )
                Text(
                    text = tab.title,
                    color = p.text,
                    fontSize = PebbleFont.title,
                    fontWeight = FontWeight.Bold,
                    textAlign = TextAlign.Center,
                )
                if (!sub.isNullOrBlank()) {
                    Text(
                        text = sub,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        textAlign = TextAlign.Center,
                        maxLines = 2,
                        overflow = TextOverflow.MiddleEllipsis,
                    )
                }
                Text(
                    text = store.t("stagePlaceholderDesc", mapOf("kind" to kindName)),
                    color = p.text2,
                    fontSize = PebbleFont.secondary,
                    textAlign = TextAlign.Center,
                )
            }
        }
    }

    Box(
        modifier = modifier
            .fillMaxSize()
            .background(if (inWideStage) p.card else p.page),
    ) {
        body()
    }
}
