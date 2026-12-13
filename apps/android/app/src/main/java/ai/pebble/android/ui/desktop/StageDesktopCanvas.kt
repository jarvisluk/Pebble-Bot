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
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageTab
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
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
    showText: Boolean,
    draft: String,
    isFullscreen: Boolean = false,
    streaming: Boolean = false,
    onToggleStreaming: () -> Unit = {},
    onToggleText: () -> Unit = {},
    onExitFullscreen: () -> Unit = {},
    onDraftChange: (String) -> Unit,
    onCloseText: () -> Unit,
    onSendText: () -> Unit,
    onSendControlMove: (DesktopControlInputEvent) -> Unit,
    onSendControlEvent: (DesktopControlInputEvent) -> Unit,
    onSendLegacyInput: (Map<String, Any?>) -> Unit,
    onSwitchBackLocal: () -> Unit,
    onResolveTakeover: (String) -> Unit,
    onWsOpen: (Long) -> Unit,
    onFrameRendered: (Long, Boolean, String) -> Unit,
    onMeta: (DesktopStreamMeta) -> Unit,
    onStreamStatus: (Boolean, Int) -> Unit,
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
    val stageBg = Color.Black
    val pillBg = p.stagePill
    val pillText = p.stageText
    val pillMute = p.stageMute

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(stageBg),
    ) {
        if (store.activeDesktopTarget.temporary) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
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

            fun mapPoint(pos: Offset, clamp: Boolean = false): MappedDesktopPoint? =
                mapDesktopCanvasPointFull(
                    posX = pos.x,
                    posY = pos.y,
                    boxW = currentBoxW,
                    boxH = currentBoxH,
                    meta = currentMeta,
                    clamp = clamp,
                )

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
                    streamCtrl.sendInput(map)
                } else {
                    val map = LinkedHashMap<String, Any?>()
                    map["kind"] = kind
                    map["x"] = pt.x
                    map["y"] = pt.y
                    if (button != null) map["button"] = button
                    currentOnSendLegacyInput(map)
                }
            }

            fun emitWheel(dxPx: Float, dyPx: Float) {
                if (currentControlConnected) {
                    currentOnSendControlEvent(
                        DesktopControlInputEvent(
                            kind = "wheel",
                            dx = (dxPx * 1.5).coerceIn(-120.0, 120.0),
                            dy = (dyPx * 1.5).coerceIn(-120.0, 120.0),
                        ),
                    )
                } else {
                    val deltaY = (dyPx / 12f).toInt().coerceIn(-10, 10)
                    val deltaX = (dxPx / 12f).toInt().coerceIn(-10, 10)
                    val body = mapOf("kind" to "scroll", "deltaX" to deltaX, "deltaY" to deltaY)
                    if (currentStreamConnected) {
                        streamCtrl.sendInput(body)
                    } else {
                        currentOnSendLegacyInput(body)
                    }
                }
            }

            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .pointerInput(target, inputMode) {
                        awaitEachGesture {
                            val down = awaitFirstDown(requireUnconsumed = false)
                            val downTime = System.currentTimeMillis()
                            val startPos = down.position
                            var isDragging = false
                            var lastMoveSent = 0L
                            var lastPos = startPos
                            var lastMappedPoint: MappedDesktopPoint? = null
                            var isScroll = false

                            try {
                                while (true) {
                                    val ev = awaitPointerEvent()
                                    val pressed = ev.changes.filter { it.pressed }
                                    if (pressed.isEmpty()) break

                                    if (pressed.size >= 2) {
                                        if (isDragging) {
                                            isDragging = false
                                            val releasePt = mapPoint(lastPos, clamp = true) ?: lastMappedPoint
                                            if (releasePt != null) {
                                                emitPointerDiscrete("up", releasePt, button = "left")
                                            }
                                        }
                                        isScroll = true
                                        val p0 = pressed[0]
                                        val dx = p0.position.x - p0.previousPosition.x
                                        val dy = p0.position.y - p0.previousPosition.y
                                        if (abs(dx) > 2f || abs(dy) > 2f) {
                                            emitWheel(dx, dy)
                                        }
                                    } else {
                                        val ch = pressed.first()
                                        lastPos = ch.position
                                        if (!isScroll && !isDragging && hypot(lastPos.x - startPos.x, lastPos.y - startPos.y) >= 14f) {
                                            mapPoint(startPos, clamp = false)?.let { pt ->
                                                isDragging = true
                                                lastMappedPoint = pt
                                                emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                            }
                                        } else if (isDragging) {
                                            val now = System.currentTimeMillis()
                                            if (now - lastMoveSent >= 16L) {
                                                lastMoveSent = now
                                                mapPoint(lastPos, clamp = true)?.let { pt ->
                                                    lastMappedPoint = pt
                                                    emitMove(pt)
                                                }
                                            }
                                        }
                                    }
                                }
                            } finally {
                                if (isDragging) {
                                    isDragging = false
                                    val releasePt = mapPoint(lastPos, clamp = true) ?: lastMappedPoint
                                    if (releasePt != null) {
                                        emitPointerDiscrete("up", releasePt, button = "left")
                                    }
                                }
                            }

                            if (!isScroll && lastMappedPoint == null) {
                                val isRightClick = System.currentTimeMillis() - downTime > 500L
                                val kind = if (isRightClick) "right_click" else "click"
                                val button = if (isRightClick) "right" else "left"
                                mapPoint(startPos, clamp = false)?.let { pt ->
                                    emitPointerDiscrete(kind, pt, button = button, clickCount = 1)
                                }
                            }
                        }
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
                                            Text(store.t("screenWake"), color = pillText, fontSize = PebbleFont.secondary)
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

                if (isFullscreen) {
                    Surface(
                        color = pillBg,
                        shape = RoundedCornerShape(16.dp),
                        shadowElevation = 6.dp,
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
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
                                        painter = painterResource(PebbleIcons.CloseFullscreen),
                                        contentDescription = store.t("deskExitFullscreen"),
                                        tint = stageBg,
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
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Surface(
                    color = pillBg,
                    shape = CircleShape,
                    modifier = Modifier
                        .size(40.dp)
                        .clip(CircleShape),
                ) {
                    IconButton(onClick = onCloseText) {
                        Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = pillText, modifier = Modifier.size(18.dp))
                    }
                }
                Surface(
                    color = pillBg,
                    shape = RoundedCornerShape(22.dp),
                    modifier = Modifier.weight(1f),
                ) {
                    Box(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) {
                        if (draft.isEmpty()) {
                            Text(store.t("typeDesktopPh"), color = pillMute, fontSize = PebbleFont.body, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        BasicTextField(
                            value = draft,
                            onValueChange = onDraftChange,
                            singleLine = true,
                            textStyle = TextStyle(color = pillText, fontSize = PebbleFont.body),
                            cursorBrush = SolidColor(pillText),
                            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                            keyboardActions = KeyboardActions(onSend = { onSendText() }),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
                Surface(
                    color = if (draft.isNotEmpty()) pillText else pillBg,
                    shape = CircleShape,
                    modifier = Modifier.size(40.dp),
                ) {
                    IconButton(onClick = onSendText, enabled = draft.isNotEmpty()) {
                        Icon(
                            painter = painterResource(PebbleIcons.ArrowUpward),
                            contentDescription = store.t("send"),
                            tint = if (draft.isNotEmpty()) stageBg else pillMute,
                            modifier = Modifier.size(18.dp),
                        )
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
