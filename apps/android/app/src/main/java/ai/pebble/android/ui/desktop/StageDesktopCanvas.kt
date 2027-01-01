package ai.pebble.android.ui.desktop

import android.content.res.Configuration
import android.view.MotionEvent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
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
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.displayCutoutPadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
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
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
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
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.isAltPressed
import androidx.compose.ui.input.key.isCtrlPressed
import androidx.compose.ui.input.key.isMetaPressed
import androidx.compose.ui.input.key.isShiftPressed
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.PointerType
import androidx.compose.ui.input.pointer.isBackPressed
import androidx.compose.ui.input.pointer.isForwardPressed
import androidx.compose.ui.input.pointer.isPrimaryPressed
import androidx.compose.ui.input.pointer.isSecondaryPressed
import androidx.compose.ui.input.pointer.isTertiaryPressed
import androidx.compose.ui.input.pointer.pointerHoverIcon
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalWindowInfo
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
import ai.pebble.android.R
import ai.pebble.android.data.DesktopTarget
import androidx.compose.ui.res.stringResource
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageTab
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PEBBLE_COLOR_HEX
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.colorFromHex
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.hypot

enum class DesktopInputMode {
    DIRECT_TOUCH,
    TRACKPAD,
}

data class MappedDesktopPoint(val x: Double, val y: Double, val nx: Double, val ny: Double)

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
    targetFps: Int = 0,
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
    streamFpsProvider: () -> Int = { 0 },
    streamBitrateKbpsProvider: () -> Int = { 0 },
    controlRttMsProvider: () -> Int? = { null },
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
    lifecyclePauseSeq: Int = 0,
    onToggleStreaming: () -> Unit = {},
    onToggleText: () -> Unit = {},
    onToggleInputMode: () -> Unit = {},
    onEnterFullscreen: () -> Unit = {},
    onExitFullscreen: () -> Unit = {},
    standalone: Boolean = false,
    allTargets: List<DesktopTarget> = emptyList(),
    onSelectTarget: (String) -> Unit = {},
    onSelectPreset: (String) -> Unit = {},
    onSelectFps: (Int) -> Unit = {},
    onOpenAllScreens: () -> Unit = {},
    onDraftChange: (String) -> Unit,
    onCloseText: () -> Unit,
    onSendText: () -> Unit,
    onSendKeyEvent: (key: String, code: String, modifiers: DesktopStickyModifiers) -> Unit = { _, _, _ -> },
    onPasteClipboard: () -> Unit = {},
    onTypeClipboard: () -> Unit = {},
    onPullClipboard: () -> Unit = {},
    onReleaseAllKeys: () -> Unit = {},
    onRefreshStream: () -> Unit = {},
    onReleaseAndBlur: (List<DesktopControlInputEvent>) -> Unit = {},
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
    displays: List<DesktopDisplayInfo> = emptyList(),
    activeDisplayId: String = "",
    virtualScreens: List<ai.pebble.android.data.DesktopMachineVirtualScreen> = emptyList(),
    isVirtualTarget: Boolean = false,
    activeVirtualSlot: String = "",
    basePhysicalTarget: String = target,
    cursorShape: String = "default",
    audioEnabled: Boolean = false,
    autoSyncClipboard: Boolean = true,
    gestureMode: DesktopGestureMode = DesktopGestureMode.LOCAL_ZOOM,
    relativeMouseMode: Boolean = false,
    keyRemapMode: DesktopKeyRemapMode = DesktopKeyRemapMode.AUTO,
    captureShortcuts: Boolean = true,
    viewOnly: Boolean = false,
    controlTakenOver: Boolean = false,
    showStatsHud: Boolean = false,
    showAccessoryBar: Boolean = false,
    curtainEnabled: Boolean = false,
    lockOnDisconnect: Boolean = false,
    onSwitchDisplay: (String) -> Unit = {},
    onSelectVirtualScreen: (ai.pebble.android.data.DesktopMachineVirtualScreen) -> Unit = {},
    onTakeOverControl: (() -> Unit)? = null,
    onToggleViewOnly: () -> Unit = {},
    onToggleStatsHud: () -> Unit = {},
    onToggleAccessoryBar: () -> Unit = {},
    onToggleAudio: () -> Unit = {},
    onToggleAutoSyncClipboard: () -> Unit = {},
    onToggleGestureMode: () -> Unit = {},
    onToggleRelativeMouse: () -> Unit = {},
    onCycleKeyRemapMode: () -> Unit = {},
    onToggleCaptureShortcuts: () -> Unit = {},
    onMatchScreenSize: (width: Int, height: Int, scale: Double) -> Unit = { _, _, _ -> },
    onToggleCurtain: () -> Unit = {},
    onToggleLockOnDisconnect: () -> Unit = {},
    onWakeUnlock: () -> Unit = {},
    onOpenFileTransfer: () -> Unit = {},
    onOpenLocalDesktopPrefs: (() -> Unit)? = null,
    onTakeScreenshot: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val reducedMotion = rememberPebbleReducedMotion()
    val stageBg = p.stage
    val pillBg = p.stagePill
    val pillText = p.stageText
    val pillMute = p.stageMute
    val haptic = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    val focusRequester = remember { FocusRequester() }
    val canvasFocusRequester = remember { FocusRequester() }
    val keyboardController = LocalSoftwareKeyboardController.current
    var viewport by remember(target) { mutableStateOf(DesktopViewportState()) }
    var isDrawerOpen by remember { mutableStateOf(false) }
    var virtualCursor by remember(target) { mutableStateOf(DesktopVirtualCursorState()) }
    var stickyMods by remember(target) { mutableStateOf(DesktopStickyModifiers()) }
    var dragLocked by remember(target) { mutableStateOf(false) }
    var tapRipple by remember { mutableStateOf<DesktopTapRipple?>(null) }
    var rippleSeq by remember { mutableLongStateOf(0L) }
    var loupePos by remember(target) { mutableStateOf<Offset?>(null) }
    var loupeDragging by remember(target) { mutableStateOf(false) }
    val heldInputs = remember(target) { DesktopHeldInputState() }
    val mouseButtonTracker = remember(target) { DesktopPointerButtonTracker() }
    var lastKnownPoint by remember(target) { mutableStateOf<MappedDesktopPoint?>(null) }
    val context = LocalContext.current
    val configuration = LocalConfiguration.current
    val density = LocalDensity.current
    val imeInsets = WindowInsets.ime
    val imeBottomPx by remember(imeInsets, density) { derivedStateOf { imeInsets.getBottom(density) } }
    val imeVisible by remember(imeInsets, density) { derivedStateOf { imeInsets.getBottom(density) > 0 } }
    val isWindowFocused = LocalWindowInfo.current.isWindowFocused
    var hiddenFieldFocused by remember { mutableStateOf(false) }
    var wasImeVisibleForDesktop by remember { mutableStateOf(false) }
    val shouldShowSoftKeyboardBar = DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
        isReadOnly = viewOnly,
        isWindowFocused = isWindowFocused,
        isImeVisible = imeVisible,
        isInputOwned = showText || hiddenFieldFocused,
    )
    val currentImeBottomPx by rememberUpdatedState(imeBottomPx)
    val currentShouldShowSoftKeyboardBar by rememberUpdatedState(shouldShowSoftKeyboardBar)
    val hoverPointerIcon = remember(cursorShape) { DesktopCursorIconMapper.composePointerIcon(context, cursorShape) }

    LaunchedEffect(showText, imeVisible, isWindowFocused) {
        when {
            !showText -> wasImeVisibleForDesktop = false
            !isWindowFocused -> {
                wasImeVisibleForDesktop = false
                onCloseText()
            }
            imeVisible -> wasImeVisibleForDesktop = true
            DesktopSoftKeyboardPolicy.shouldAutoDismissRequestedInput(
                isRequested = showText,
                wasImeVisible = wasImeVisibleForDesktop,
                isImeVisible = imeVisible,
            ) -> {
                wasImeVisibleForDesktop = false
                onCloseText()
            }
        }
    }

    LaunchedEffect(showText) {
        if (showText) {
            runCatching { focusRequester.requestFocus() }
            keyboardController?.show()
            val hasHardwareKeyboard =
                configuration.keyboard != Configuration.KEYBOARD_NOKEYS &&
                    configuration.hardKeyboardHidden == Configuration.HARDKEYBOARDHIDDEN_NO
            if (hasHardwareKeyboard) {
                delay(450L)
                if (showText && currentImeBottomPx <= 0) {
                    onCloseText()
                }
            }
        } else {
            hiddenFieldFocused = false
            wasImeVisibleForDesktop = false
            stickyMods = DesktopStickyModifiers()
            keyboardController?.hide()
            runCatching { canvasFocusRequester.requestFocus() }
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

    fun dispatchShortcut(keyName: String, codeName: String, shortcutMods: DesktopStickyModifiers) {
        val merged = DesktopStickyModifiers(
            ctrl = shortcutMods.ctrl || stickyMods.ctrl,
            alt = shortcutMods.alt || stickyMods.alt,
            meta = shortcutMods.meta || stickyMods.meta,
            shift = shortcutMods.shift || stickyMods.shift,
        )
        if (stickyMods.hasAny) {
            stickyMods = DesktopStickyModifiers()
        }
        onSendKeyEvent(keyName, codeName, merged)
    }

    Column(modifier = modifier.fillMaxSize().background(stageBg)) {
        val fullscreenCutoutModifier = if (isFullscreen) Modifier.displayCutoutPadding() else Modifier
        val isTemporaryTarget by remember(store) { derivedStateOf { store.activeDesktopTarget.temporary } }
        if (isTemporaryTarget) {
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
                    Text(store.t("switchBackLocal"), color = pillText, fontSize = PebbleFont.caption, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        if (activeTakeover != null) {
            val matchedTask = activeTakeover.taskId?.takeIf { it.isNotBlank() }?.let { tid ->
                activeTakeover.botId?.let { bid -> store.tasks[bid]?.firstOrNull { it.id == tid } }
                    ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == tid } }
            }
            val deviceName = StageStateOps.resolveTakeoverDeviceName(
                takeover = activeTakeover,
                task = matchedTask,
                desktopTargets = store.desktopTargets,
                nodes = store.nodes,
                selfDeviceName = store.effectiveSelfDeviceName,
            )
            val botLabel = activeTakeover.botName.orEmpty().trim()
            val titleText = listOfNotNull(
                store.t("takeoverTitle"),
                deviceName.takeIf { it.isNotEmpty() },
                botLabel.takeIf { it.isNotEmpty() },
            ).joinToString(" · ")
            val reasonText = activeTakeover.reason.orEmpty().trim()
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
                ai.pebble.android.ui.theme.TakeoverBannerContent(
                    takeoverId = activeTakeover.id,
                    titleText = titleText,
                    reasonText = reasonText,
                    expandLabel = store.t("expand"),
                    collapseLabel = store.t("collapse"),
                    iconTint = p.busy,
                    titleColor = pillText,
                    reasonColor = pillMute,
                    toggleColor = pillMute,
                    modifier = Modifier.weight(1f),
                )
                Button(
                    onClick = { onResolveTakeover(activeTakeover.id) },
                    colors = ButtonDefaults.buttonColors(containerColor = pillText, contentColor = stageBg),
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                ) {
                    Text(store.t("doneResumeAI"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        BoxWithConstraints(modifier = Modifier.weight(1f).fillMaxWidth()) {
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
            val currentOnReleaseAndBlur by rememberUpdatedState(onReleaseAndBlur)
            val currentViewport by rememberUpdatedState(viewport)
            val currentCursor by rememberUpdatedState(virtualCursor)
            val currentInputMode by rememberUpdatedState(inputMode)
            val currentDragLocked by rememberUpdatedState(dragLocked)
            val currentStickyMods by rememberUpdatedState(stickyMods)
            val currentGestureMode by rememberUpdatedState(gestureMode)
            val currentRelativeMouseMode by rememberUpdatedState(relativeMouseMode)
            val currentKeyRemapMode by rememberUpdatedState(keyRemapMode)
            val currentCaptureShortcuts by rememberUpdatedState(captureShortcuts)
            val currentViewOnly by rememberUpdatedState(viewOnly)
            val currentRemotePlatform by rememberUpdatedState(remotePlatform)
            val doubleTapTracker = remember(density.density) { DesktopDoubleTapTracker(maxDistancePx = 28f * density.density) }
            val mouseClickTracker = remember(density.density) { DesktopDoubleTapTracker(maxDistancePx = 12f * density.density) }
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

            fun emitMove(pt: MappedDesktopPoint, stylus: DesktopStylusMetadata = DesktopStylusMetadata()) {
                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return
                lastKnownPoint = pt
                if (currentControlConnected) {
                    currentOnSendControlMove(
                        DesktopControlInputEvent(
                            kind = "move",
                            nx = pt.nx,
                            ny = pt.ny,
                            x = pt.x,
                            y = pt.y,
                            pressure = stylus.pressure,
                            tiltX = stylus.tiltX,
                            tiltY = stylus.tiltY,
                            pointerType = stylus.pointerType,
                        ),
                    )
                } else if (currentStreamConnected) {
                    streamCtrl.sendInput(mapOf("kind" to "move", "x" to pt.x, "y" to pt.y))
                }
            }

            fun emitRelativeMove(dx: Double, dy: Double) {
                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return
                if (abs(dx) < 0.01 && abs(dy) < 0.01) return
                if (currentControlConnected) {
                    currentOnSendControlMove(
                        DesktopControlInputEvent(
                            kind = "move",
                            relative = true,
                            dx = dx,
                            dy = dy,
                        ),
                    )
                }
            }

            fun emitGesture(gestureName: String, scaleVal: Double? = null, pt: MappedDesktopPoint? = null) {
                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return
                if (currentControlConnected) {
                    currentOnSendControlEvent(
                        DesktopControlInputEvent(
                            kind = "gesture",
                            gesture = gestureName,
                            scale = scaleVal,
                            nx = pt?.nx,
                            ny = pt?.ny,
                            x = pt?.x,
                            y = pt?.y,
                        ),
                    )
                }
            }

            fun emitPointerDiscrete(
                kind: String,
                pt: MappedDesktopPoint,
                button: String? = null,
                clickCount: Int? = null,
                mods: DesktopStickyModifiers = DesktopStickyModifiers(),
                stylus: DesktopStylusMetadata = DesktopStylusMetadata(),
            ) {
                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return
                lastKnownPoint = pt
                if (kind == "down" && button != null) {
                    heldInputs.markButtonDown(button)
                } else if (kind == "up" && button != null) {
                    heldInputs.markButtonUp(button)
                }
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
                            shift = mods.shift,
                            ctrl = mods.ctrl,
                            alt = mods.alt,
                            meta = mods.meta,
                            pressure = stylus.pressure,
                            tiltX = stylus.tiltX,
                            tiltY = stylus.tiltY,
                            pointerType = stylus.pointerType,
                        ),
                    )
                } else if (currentStreamConnected) {
                    val map = LinkedHashMap<String, Any?>()
                    map["kind"] = kind
                    map["x"] = pt.x
                    map["y"] = pt.y
                    if (button != null) map["button"] = button
                    if (clickCount != null && clickCount > 0) map["clickCount"] = clickCount
                    if (mods.shift) map["shift"] = true
                    if (mods.ctrl) map["ctrl"] = true
                    if (mods.alt) map["alt"] = true
                    if (mods.meta) map["meta"] = true
                    streamCtrl.sendInput(map)
                } else {
                    val map = LinkedHashMap<String, Any?>()
                    map["kind"] = kind
                    map["x"] = pt.x
                    map["y"] = pt.y
                    if (button != null) map["button"] = button
                    if (clickCount != null && clickCount > 0) map["clickCount"] = clickCount
                    if (mods.shift) map["shift"] = true
                    if (mods.ctrl) map["ctrl"] = true
                    if (mods.alt) map["alt"] = true
                    if (mods.meta) map["meta"] = true
                    currentOnSendLegacyInput(map)
                }
            }

            fun emitWheelDeltas(
                wheelDx: Double,
                wheelDy: Double,
                anchor: MappedDesktopPoint?,
                scrollUnit: String = "pixel",
                phase: String? = null,
                momentumPhase: String? = null,
                shift: Boolean = false,
                ctrl: Boolean = false,
                alt: Boolean = false,
                meta: Boolean = false,
            ) {
                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return
                val isTerminalPhase = phase == "ended" || phase == "cancelled" || momentumPhase == "ended"
                if (abs(wheelDx) < 0.5 && abs(wheelDy) < 0.5 && !isTerminalPhase) return
                val effectiveShift = shift && !DesktopMouseWheel.shouldStripShift(scrollUnit, wheelDx, wheelDy)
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
                            scrollUnit = scrollUnit,
                            phase = phase,
                            momentumPhase = momentumPhase,
                            shift = effectiveShift,
                            ctrl = ctrl,
                            alt = alt,
                            meta = meta,
                        ),
                    )
                } else {
                    val body = LinkedHashMap<String, Any>().apply {
                        put("kind", "scroll")
                        put("dx", wheelDx)
                        put("dy", wheelDy)
                        put("scrollUnit", scrollUnit)
                        if (!phase.isNullOrEmpty()) put("phase", phase)
                        if (!momentumPhase.isNullOrEmpty()) put("momentumPhase", momentumPhase)
                        if (effectiveShift) put("shift", true)
                        if (ctrl) put("ctrl", true)
                        if (alt) put("alt", true)
                        if (meta) put("meta", true)
                    }
                    if (currentStreamConnected) {
                        streamCtrl.sendInput(body)
                    } else {
                        currentOnSendLegacyInput(body)
                    }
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
                emitWheelDeltas(wheelDx, wheelDy, anchor)
            }

            fun releaseAllHeldInputs() {
                mouseButtonTracker.releaseAll()
                val releaseEvents = heldInputs.releaseAll(lastKnownPoint)
                if (dragLocked) {
                    dragLocked = false
                }
                if (virtualCursor.dragging) {
                    virtualCursor = virtualCursor.copy(dragging = false)
                }
                if (stickyMods.hasAny) {
                    stickyMods = DesktopStickyModifiers()
                }
                if (releaseEvents.isNotEmpty() || currentControlConnected) {
                    currentOnReleaseAndBlur(releaseEvents)
                }
            }

            fun toggleDragLock() {
                if (dragLocked) {
                    dragLocked = false
                    virtualCursor = virtualCursor.copy(dragging = false)
                    val pt = mapNormalizedPoint(currentCursor.nx, currentCursor.ny) ?: lastKnownPoint
                    if (pt != null && heldInputs.isButtonHeld("left")) {
                        emitPointerDiscrete("up", pt, button = "left", clickCount = 1)
                    }
                } else {
                    val pt = mapNormalizedPoint(currentCursor.nx, currentCursor.ny) ?: lastKnownPoint
                    if (pt != null) {
                        dragLocked = true
                        virtualCursor = virtualCursor.copy(dragging = true)
                        emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                    }
                }
            }

            LaunchedEffect(lifecyclePauseSeq) {
                if (lifecyclePauseSeq > 0) {
                    releaseAllHeldInputs()
                }
            }

            LaunchedEffect(controlConnected) {
                if (!controlConnected && (heldInputs.hasHeldInputs || dragLocked || mouseButtonTracker.isAnyHeld)) {
                    releaseAllHeldInputs()
                }
            }

            LaunchedEffect(viewOnly) {
                if (viewOnly) {
                    releaseAllHeldInputs()
                }
            }

            DisposableEffect(target) {
                onDispose {
                    releaseAllHeldInputs()
                }
            }

            val dragThresholdPx = 10f * density.density
            val trackpadThresholdPx = 6f * density.density

            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clipToBounds()
                    .pointerHoverIcon(hoverPointerIcon)
                    .focusRequester(canvasFocusRequester)
                    .focusable()
                    .onPreviewKeyEvent { keyEv ->
                        if (showText || !DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) return@onPreviewKeyEvent false
                        val nativeEv = keyEv.nativeKeyEvent
                        val mapped = DesktopHardwareKeyMapper.mapAndroidKeyCode(
                            keyCode = nativeEv.keyCode,
                            shiftPressed = keyEv.isShiftPressed,
                            unicodeChar = nativeEv.unicodeChar,
                        ) ?: return@onPreviewKeyEvent false
                        val rawMods = DesktopStickyModifiers(
                            ctrl = keyEv.isCtrlPressed || currentStickyMods.ctrl,
                            alt = keyEv.isAltPressed || currentStickyMods.alt,
                            meta = keyEv.isMetaPressed || currentStickyMods.meta,
                            shift = keyEv.isShiftPressed || currentStickyMods.shift,
                        )
                        if (!currentCaptureShortcuts && DesktopHardwareKeyMapper.isShortcutChord(rawMods)) {
                            return@onPreviewKeyEvent false
                        }
                        val isRemoteMac = ai.pebble.android.data.containsIgnoreCaseAsciiFast(currentRemotePlatform, "darwin")
                        val (k, c, evMods) = DesktopHardwareKeyMapper.remapKeyAndModifiers(
                            key = mapped.first,
                            code = mapped.second,
                            modifiers = rawMods,
                            remapMode = currentKeyRemapMode,
                            isRemoteMac = isRemoteMac,
                        )
                        when (keyEv.type) {
                            KeyEventType.KeyDown -> {
                                heldInputs.markKeyDown(k, c)
                                if (currentControlConnected) {
                                    currentOnSendControlEvent(
                                        DesktopControlInputEvent(
                                            kind = "keydown",
                                            key = k,
                                            code = c,
                                            shift = evMods.shift,
                                            ctrl = evMods.ctrl,
                                            alt = evMods.alt,
                                            meta = evMods.meta,
                                        ),
                                    )
                                } else {
                                    onSendKeyEvent(k, c, evMods)
                                }
                                true
                            }
                            KeyEventType.KeyUp -> {
                                heldInputs.markKeyUp(k, c)
                                if (currentControlConnected) {
                                    currentOnSendControlEvent(
                                        DesktopControlInputEvent(
                                            kind = "keyup",
                                            key = k,
                                            code = c,
                                            shift = evMods.shift,
                                            ctrl = evMods.ctrl,
                                            alt = evMods.alt,
                                            meta = evMods.meta,
                                        ),
                                    )
                                }
                                true
                            }
                            else -> false
                        }
                    }
                    // External Mouse & Stylus handler: hover, all buttons (Left/Right/Middle/X1/X2), immediate drag, 2D wheel scroll, relative mouse, stylus pressure & tilt
                    .pointerInput(target) {
                        var lastMouseClickCount = 1
                        var lastMousePos: Offset? = null
                        awaitPointerEventScope {
                            while (true) {
                                val event = awaitPointerEvent()
                                val primaryChange = event.changes.firstOrNull() ?: continue
                                val pointerType = primaryChange.type
                                if (pointerType != PointerType.Mouse &&
                                    pointerType != PointerType.Stylus &&
                                    pointerType != PointerType.Eraser
                                ) {
                                    continue
                                }
                                val pos = primaryChange.position
                                if (currentViewport.isZoomed && !currentRelativeMouseMode && event.type == PointerEventType.Move) {
                                    val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                    val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                    val nextVp = currentViewport.applyingEdgePan(pos, currentBoxW, currentBoxH, iw, ih)
                                    if (nextVp != currentViewport) {
                                        viewport = nextVp
                                    }
                                }
                                if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                    lastMousePos = if (event.type == PointerEventType.Exit) null else pos
                                    continue
                                }
                                val pt = mapScreenPoint(pos, clamp = true)
                                val stylusMeta = DesktopStylusExtractor.fromMotionEvent(
                                    motionEvent = event.motionEvent,
                                    pointerIndex = 0,
                                    composePointerType = pointerType,
                                )

                                if (event.type == PointerEventType.Scroll) {
                                    val sd = primaryChange.scrollDelta
                                    val isTouchpad = event.motionEvent?.isFromSource(android.view.InputDevice.SOURCE_TOUCHPAD) == true
                                    val metaState = event.motionEvent?.metaState ?: 0
                                    val modShift = (metaState and android.view.KeyEvent.META_SHIFT_ON) != 0
                                    val modCtrl = (metaState and android.view.KeyEvent.META_CTRL_ON) != 0
                                    val modAlt = (metaState and android.view.KeyEvent.META_ALT_ON) != 0
                                    val modMeta = (metaState and android.view.KeyEvent.META_META_ON) != 0
                                    if (isTouchpad) {
                                        val (wheelDx, wheelDy) = DesktopMouseWheel.wheelDelta(sd.x, sd.y)
                                        emitWheelDeltas(
                                            wheelDx = wheelDx,
                                            wheelDy = wheelDy,
                                            anchor = pt,
                                            scrollUnit = "pixel",
                                            shift = modShift,
                                            ctrl = modCtrl,
                                            alt = modAlt,
                                            meta = modMeta,
                                        )
                                    } else {
                                        val (lineDx, lineDy) = DesktopMouseWheel.lineDelta(sd.x, sd.y)
                                        emitWheelDeltas(
                                            wheelDx = lineDx,
                                            wheelDy = lineDy,
                                            anchor = pt,
                                            scrollUnit = "line",
                                            shift = modShift,
                                            ctrl = modCtrl,
                                            alt = modAlt,
                                            meta = modMeta,
                                        )
                                    }
                                    primaryChange.consume()
                                    continue
                                }

                                val motionState = event.motionEvent?.buttonState ?: 0
                                val maskFromCompose = DesktopPointerButtonTracker.maskFromButtons(
                                    primary = event.buttons.isPrimaryPressed,
                                    secondary = event.buttons.isSecondaryPressed,
                                    tertiary = event.buttons.isTertiaryPressed,
                                    back = event.buttons.isBackPressed,
                                    forward = event.buttons.isForwardPressed,
                                )
                                val maskFromMotion = DesktopPointerButtonTracker.maskFromMotionEventState(motionState)
                                val nextMask = when {
                                    event.type == PointerEventType.Release && event.changes.none { it.pressed } -> 0
                                    maskFromMotion != 0 -> maskFromMotion
                                    maskFromCompose != 0 -> maskFromCompose
                                    primaryChange.pressed -> DesktopPointerButtonTracker.MASK_LEFT
                                    else -> 0
                                }

                                val transition = mouseButtonTracker.update(nextMask)
                                if (pt != null) {
                                    virtualCursor = currentCursor.synced(pt.nx, pt.ny).copy(dragging = mouseButtonTracker.isAnyHeld)
                                    val activeMods = currentStickyMods
                                    for (btn in transition.pressed) {
                                        runCatching { canvasFocusRequester.requestFocus() }
                                        val now = System.currentTimeMillis()
                                        val contentPos = currentViewport.viewportToContent(pos, currentBoxW, currentBoxH)
                                        val clicks = if (btn == "left") mouseClickTracker.recordTap(contentPos, now) else 1
                                        lastMouseClickCount = clicks
                                        if (activeMods.hasAny) {
                                            stickyMods = DesktopStickyModifiers()
                                        }
                                        emitPointerDiscrete("down", pt, button = btn, clickCount = clicks, mods = activeMods, stylus = stylusMeta)
                                    }
                                    if (event.type == PointerEventType.Move) {
                                        if (currentRelativeMouseMode && pointerType == PointerType.Mouse) {
                                            val prev = lastMousePos
                                            if (prev != null) {
                                                emitRelativeMove((pos.x - prev.x).toDouble(), (pos.y - prev.y).toDouble())
                                            }
                                        } else {
                                            emitMove(pt, stylus = stylusMeta)
                                        }
                                    }
                                    for (btn in transition.released) {
                                        val clicks = if (btn == "left") lastMouseClickCount else 1
                                        emitPointerDiscrete("up", pt, button = btn, clickCount = clicks, stylus = stylusMeta)
                                    }
                                }
                                lastMousePos = if (event.type == PointerEventType.Exit) null else pos
                                event.changes.forEach { it.consume() }
                            }
                        }
                    }
                    // Touch gesture handler: Direct Touch & Trackpad modes
                    .pointerInput(target) {
                        awaitEachGesture {
                            val down = awaitFirstDown(requireUnconsumed = false)
                            if (down.type == PointerType.Mouse ||
                                down.type == PointerType.Stylus ||
                                down.type == PointerType.Eraser
                            ) {
                                return@awaitEachGesture
                            }
                            val downTime = System.currentTimeMillis()
                            val startPos = down.position
                            var lastPos = startPos
                            var isViewportPanning = false
                            var isDirectDragging = false
                            var didDirectDrag = false
                            var isTrackpadMoving = false
                            var isTrackpadDragging = false
                            var didTrackpadDrag = false
                            var longPressArmed = false
                            var lastTrackpadMoveMs = 0L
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
                            var threeFingerActive = false
                            var threeFingerStartMid = Offset.Zero
                            var threeFingerStartTime = 0L
                            var threeFingerDispatched = false
                            var threeFingerMoved = false
                            var lastRemotePinchSentMs = 0L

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
                            val contentStartPos = currentViewport.viewportToContent(startPos, currentBoxW, currentBoxH)
                            val armDirectTapDrag = mode == DesktopInputMode.DIRECT_TOUCH &&
                                doubleTapTracker.isWithinTapDragWindow(contentStartPos, downTime)
                            val armTrackpadDrag = mode == DesktopInputMode.TRACKPAD &&
                                (downTime - lastTrackpadTapMs.longValue <= DesktopDoubleTapTracker.TAP_DRAG_WINDOW_MS)

                            var longPressJob: Job? = if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                null
                            } else {
                                scope.launch {
                                    delay(DesktopSingleFingerGesture.LONG_PRESS_DRAG_DELAY_MS)
                                    if (twoFingerActive || threeFingerActive || isViewportPanning || isDirectDragging || isTrackpadMoving || isTrackpadDragging) {
                                        return@launch
                                    }
                                    longPressArmed = true
                                    if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                        loupePos = startPos
                                        loupeDragging = false
                                    }
                                    haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                }
                            }

                            try {
                                while (true) {
                                    val ev = awaitPointerEvent()
                                    val pressed = ev.changes.filter { it.pressed }
                                    if (pressed.isEmpty()) break
                                    if (pressed.size >= 3) {
                                        longPressJob?.cancel()
                                        longPressJob = null
                                        longPressArmed = false
                                        loupePos = null
                                        loupeDragging = false
                                        twoFingerActive = true
                                        val cx = (pressed[0].position.x + pressed[1].position.x + pressed[2].position.x) / 3f
                                        val cy = (pressed[0].position.y + pressed[1].position.y + pressed[2].position.y) / 3f
                                        val mid3 = Offset(cx, cy)
                                        if (!threeFingerActive) {
                                            threeFingerActive = true
                                            threeFingerStartMid = mid3
                                            threeFingerStartTime = System.currentTimeMillis()
                                            threeFingerDispatched = false
                                            threeFingerMoved = false
                                        } else {
                                            val dxDp = (mid3.x - threeFingerStartMid.x) / maxOf(density.density, 1f)
                                            val dyDp = (mid3.y - threeFingerStartMid.y) / maxOf(density.density, 1f)
                                            if (hypot(dxDp.toDouble(), dyDp.toDouble()) > 22.0) {
                                                threeFingerMoved = true
                                            }
                                            if (!threeFingerDispatched && currentGestureMode == DesktopGestureMode.REMOTE_GESTURES) {
                                                val swipe = DesktopThreeFingerGesture.classifySwipe(dxDp, dyDp)
                                                if (swipe != null) {
                                                    threeFingerDispatched = true
                                                    threeFingerMoved = true
                                                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                    emitGesture(swipe)
                                                }
                                            }
                                        }
                                        pressed.forEach { it.consume() }
                                    } else if (pressed.size >= 2) {
                                        longPressJob?.cancel()
                                        longPressJob = null
                                        longPressArmed = false
                                        loupePos = null
                                        loupeDragging = false
                                        isViewportPanning = false
                                        if (isDirectDragging) {
                                            isDirectDragging = false
                                            val releasePt = mapScreenPoint(lastPos, clamp = true) ?: lastMappedPoint
                                            if (releasePt != null && !currentDragLocked) {
                                                emitPointerDiscrete("up", releasePt, button = "left")
                                            }
                                        }
                                        if (isTrackpadDragging) {
                                            isTrackpadDragging = false
                                            if (!currentDragLocked) {
                                                mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                                    emitPointerDiscrete("up", pt, button = "left")
                                                }
                                                virtualCursor = currentCursor.copy(dragging = false)
                                            }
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
                                                        if (currentGestureMode == DesktopGestureMode.REMOTE_GESTURES && DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                                            val now = System.currentTimeMillis()
                                                            if (now - lastRemotePinchSentMs >= 24L) {
                                                                lastRemotePinchSentMs = now
                                                                emitGesture("pinch", scaleVal = factor.toDouble(), pt = mapScreenPoint(mid, clamp = true))
                                                            }
                                                        } else {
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
                                                                bottomInsetPx = if (currentShouldShowSoftKeyboardBar) currentImeBottomPx.toFloat() else 0f,
                                                            )
                                                        }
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
                                                if (currentGestureMode == DesktopGestureMode.REMOTE_GESTURES && DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                                    val now = System.currentTimeMillis()
                                                    if (now - lastRemotePinchSentMs >= 24L) {
                                                        lastRemotePinchSentMs = now
                                                        emitGesture("pinch", scaleVal = factor.toDouble(), pt = mapScreenPoint(mid, clamp = true))
                                                    }
                                                } else {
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
                                                        bottomInsetPx = if (currentShouldShowSoftKeyboardBar) currentImeBottomPx.toFloat() else 0f,
                                                    )
                                                }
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
                                        pressed.forEach { it.consume() }
                                    } else if (!twoFingerActive) {
                                        val ch = pressed.first()
                                        val pos = ch.position
                                        val dx = pos.x - lastPos.x
                                        val dy = pos.y - lastPos.y
                                        lastPos = pos
                                        if (mode == DesktopInputMode.DIRECT_TOUCH || !DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                            if (isViewportPanning) {
                                                val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                viewport = currentViewport.applyingPan(
                                                    dx,
                                                    dy,
                                                    currentBoxW,
                                                    currentBoxH,
                                                    iw,
                                                    ih,
                                                    bottomInsetPx = if (currentShouldShowSoftKeyboardBar) currentImeBottomPx.toFloat() else 0f,
                                                )
                                                ch.consume()
                                            } else if (isDirectDragging) {
                                                loupePos = pos
                                                loupeDragging = true
                                                if (currentViewport.isTransformed) {
                                                    val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                    val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                    val nextVp = currentViewport.applyingEdgePan(pos, currentBoxW, currentBoxH, iw, ih)
                                                    if (nextVp != currentViewport) {
                                                        viewport = nextVp
                                                    }
                                                }
                                                mapScreenPoint(pos, clamp = true)?.let { pt ->
                                                    lastMappedPoint = pt
                                                    virtualCursor = currentCursor.synced(pt.nx, pt.ny).copy(dragging = true)
                                                    emitMove(pt)
                                                }
                                                ch.consume()
                                            } else if (hypot((pos.x - startPos.x).toDouble(), (pos.y - startPos.y).toDouble()).toFloat() >= dragThresholdPx) {
                                                longPressJob?.cancel()
                                                longPressJob = null
                                                val action = DesktopSingleFingerGesture.classifyDirectMove(
                                                    isZoomed = currentViewport.isZoomed,
                                                    readOnly = currentViewOnly,
                                                    longPressDragActive = longPressArmed,
                                                    tapDragArmed = armDirectTapDrag,
                                                    dragLocked = currentDragLocked,
                                                )
                                                longPressArmed = false
                                                when (action) {
                                                    DesktopSingleFingerMoveAction.VIEWPORT_PAN -> {
                                                        isViewportPanning = true
                                                        val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                        val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                        viewport = currentViewport.applyingPan(
                                                            dx,
                                                            dy,
                                                            currentBoxW,
                                                            currentBoxH,
                                                            iw,
                                                            ih,
                                                            bottomInsetPx = if (currentShouldShowSoftKeyboardBar) currentImeBottomPx.toFloat() else 0f,
                                                        )
                                                        ch.consume()
                                                    }
                                                    DesktopSingleFingerMoveAction.MOUSE_DRAG -> {
                                                        mapScreenPoint(startPos, clamp = false)?.let { startPt ->
                                                            isDirectDragging = true
                                                            didDirectDrag = true
                                                            loupePos = pos
                                                            loupeDragging = true
                                                            lastMappedPoint = startPt
                                                            if (!currentDragLocked) {
                                                                emitPointerDiscrete("down", startPt, button = "left", clickCount = 1)
                                                            }
                                                            mapScreenPoint(pos, clamp = true)?.let { curPt ->
                                                                lastMappedPoint = curPt
                                                                virtualCursor = currentCursor.synced(curPt.nx, curPt.ny).copy(dragging = true)
                                                                emitMove(curPt)
                                                            }
                                                        }
                                                        ch.consume()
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
                                                if (armTrackpadDrag || longPressArmed || currentDragLocked) {
                                                    longPressArmed = false
                                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                                        isTrackpadDragging = true
                                                        didTrackpadDrag = true
                                                        lastTrackpadMoveMs = System.currentTimeMillis()
                                                        if (!currentDragLocked) {
                                                            haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                            virtualCursor = currentCursor.copy(dragging = true)
                                                            emitPointerDiscrete("down", pt, button = "left", clickCount = 1)
                                                        }
                                                    }
                                                } else {
                                                    isTrackpadMoving = true
                                                    lastTrackpadMoveMs = downTime
                                                }
                                            }
                                            if (isTrackpadMoving || isTrackpadDragging) {
                                                val now = System.currentTimeMillis()
                                                val dtSec: Double? = if (lastTrackpadMoveMs > 0L) (now - lastTrackpadMoveMs).toDouble() / 1000.0 else null
                                                lastTrackpadMoveMs = now
                                                val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                                val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                                val nextCursor = currentCursor.movedBy(
                                                    dxPx = dx,
                                                    dyPx = dy,
                                                    boxW = currentBoxW,
                                                    boxH = currentBoxH,
                                                    viewportScale = currentViewport.scale,
                                                    density = density.density,
                                                    imageW = iw,
                                                    imageH = ih,
                                                    dtSec = dtSec,
                                                ).copy(dragging = isTrackpadDragging || currentDragLocked)
                                                virtualCursor = nextCursor
                                                if (currentViewport.isZoomed) {
                                                    nextCursor.screenOffset(currentBoxW, currentBoxH, currentMeta, currentViewport)?.let { cursorPt ->
                                                        val nextVp = currentViewport.ensuringVisible(cursorPt, currentBoxW, currentBoxH, iw, ih)
                                                        if (nextVp != currentViewport) {
                                                            viewport = nextVp
                                                        }
                                                    }
                                                }
                                                mapNormalizedPoint(nextCursor.nx, nextCursor.ny)?.let { pt ->
                                                    emitMove(pt)
                                                }
                                                ch.consume()
                                            }
                                        }
                                    }
                                }
                            } finally {
                                longPressJob?.cancel()
                                loupePos = null
                                loupeDragging = false
                                if (isTwoFingerScroll) {
                                    flushWheel(System.currentTimeMillis())
                                }
                                if (isDirectDragging) {
                                    isDirectDragging = false
                                    if (!currentDragLocked) {
                                        val releasePt = mapScreenPoint(lastPos, clamp = true) ?: lastMappedPoint
                                        if (releasePt != null) {
                                            emitPointerDiscrete("up", releasePt, button = "left")
                                        }
                                        virtualCursor = currentCursor.copy(dragging = false)
                                    }
                                }
                                if (isTrackpadDragging) {
                                    isTrackpadDragging = false
                                    if (!currentDragLocked) {
                                        mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                            emitPointerDiscrete("up", pt, button = "left")
                                        }
                                        virtualCursor = currentCursor.copy(dragging = false)
                                    }
                                }
                                if (isPinchPan && (currentGestureMode == DesktopGestureMode.LOCAL_ZOOM || currentViewOnly)) {
                                    val iw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                    val ih = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                    viewport = currentViewport.snappedAfterGesture(
                                        currentBoxW,
                                        currentBoxH,
                                        iw,
                                        ih,
                                        bottomInsetPx = if (currentShouldShowSoftKeyboardBar) currentImeBottomPx.toFloat() else 0f,
                                    )
                                }
                            }
                            if (threeFingerActive) {
                                if (!threeFingerDispatched && !threeFingerMoved &&
                                    (System.currentTimeMillis() - threeFingerStartTime) <= 450L
                                ) {
                                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                    isDrawerOpen = !isDrawerOpen
                                }
                            } else if (!DesktopInputPolicy.allowsOutgoingInput(currentViewOnly)) {
                                Unit
                            } else if (twoFingerActive) {
                                if (!isPinchPan && !isTwoFingerScroll &&
                                    DesktopTwoFingerGesture.isRightClickTap(System.currentTimeMillis() - twoFingerStartTime)
                                ) {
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
                            } else if (longPressArmed && !isViewportPanning && !didDirectDrag && !didTrackpadDrag && !isTrackpadMoving) {
                                // Stationary long-press + release -> right-click
                                val pt = if (mode == DesktopInputMode.TRACKPAD) {
                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)
                                } else {
                                    mapScreenPoint(startPos, clamp = false)
                                }
                                if (pt != null) {
                                    emitPointerDiscrete("right_click", pt, button = "right", clickCount = 1)
                                    val ripplePos = if (mode == DesktopInputMode.TRACKPAD) {
                                        currentCursor.screenOffset(currentBoxW, currentBoxH, currentMeta, currentViewport) ?: startPos
                                    } else {
                                        startPos
                                    }
                                    triggerRipple(ripplePos, isRightClick = true)
                                    if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                        virtualCursor = currentCursor.synced(pt.nx, pt.ny)
                                    }
                                }
                            } else if (!isViewportPanning && !didDirectDrag && !didTrackpadDrag && !isTrackpadMoving) {
                                val now = System.currentTimeMillis()
                                val activeMods = currentStickyMods
                                if (mode == DesktopInputMode.DIRECT_TOUCH) {
                                    val contentPos = currentViewport.viewportToContent(startPos, currentBoxW, currentBoxH)
                                    val clicks = doubleTapTracker.recordTap(contentPos, now)
                                    mapScreenPoint(startPos, clamp = false)?.let { pt ->
                                        if (activeMods.hasAny) {
                                            stickyMods = DesktopStickyModifiers()
                                        }
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        emitPointerDiscrete(
                                            kind = DesktopSingleFingerGesture.tapEventKind(clicks),
                                            pt = pt,
                                            button = "left",
                                            clickCount = clicks,
                                            mods = activeMods,
                                        )
                                        triggerRipple(startPos, isRightClick = false)
                                        virtualCursor = currentCursor.synced(pt.nx, pt.ny)
                                    }
                                } else {
                                    mapNormalizedPoint(currentCursor.nx, currentCursor.ny)?.let { pt ->
                                        val keyPos = Offset((currentCursor.nx * 1000.0).toFloat(), (currentCursor.ny * 1000.0).toFloat())
                                        val clicks = doubleTapTracker.recordTap(keyPos, now)
                                        lastTrackpadTapMs.longValue = now
                                        if (activeMods.hasAny) {
                                            stickyMods = DesktopStickyModifiers()
                                        }
                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        emitPointerDiscrete(
                                            kind = DesktopSingleFingerGesture.tapEventKind(clicks),
                                            pt = pt,
                                            button = "left",
                                            clickCount = clicks,
                                            mods = activeMods,
                                        )
                                        triggerRipple(startPos, isRightClick = false)
                                    }
                                }
                            }
                        }
                    },
            ) {
                val frameReady = sessionState == DesktopSessionState.Streaming ||
                    (sessionState == DesktopSessionState.DegradedPolling && fallbackBitmap != null) ||
                    sessionState == DesktopSessionState.Paused ||
                    (sessionState == DesktopSessionState.Reconnecting && (streamConnected || fallbackBitmap != null))
                val revealScaleState = animateFloatAsState(
                    targetValue = if (frameReady || reducedMotion) 1f else 0.975f,
                    animationSpec = PebbleMotion.sheetTween(reducedMotion),
                    label = "desktop_first_frame_scale",
                )
                val revealAlphaState = animateFloatAsState(
                    targetValue = if (frameReady) 1f else 0f,
                    animationSpec = PebbleMotion.sheetTween(reducedMotion),
                    label = "desktop_first_frame_alpha",
                )
                Box(
                    modifier = Modifier.fillMaxSize().graphicsLayer {
                        val revealScale = revealScaleState.value
                        scaleX = viewport.scale * revealScale
                        scaleY = viewport.scale * revealScale
                        translationX = viewport.offsetX
                        translationY = viewport.offsetY
                        alpha = revealAlphaState.value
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
                if ((inputMode == DesktopInputMode.TRACKPAD || dragLocked) &&
                    (sessionState == DesktopSessionState.Streaming || sessionState == DesktopSessionState.DegradedPolling)
                ) {
                    virtualCursor.screenOffset(boxW, boxH, streamMeta, viewport)?.let { cursorPos ->
                        DesktopVirtualCursorOverlay(pos = cursorPos, dragging = virtualCursor.dragging || dragLocked)
                    }
                }
                tapRipple?.let { ripple -> DesktopTapRippleOverlay(ripple = ripple) }
                loupePos?.let { lp -> DesktopPrecisionLoupeOverlay(pos = lp, dragging = loupeDragging) }
                if (showStatsHud) {
                    DesktopInfoPanel(
                        store = store,
                        sessionState = sessionState,
                        activeTier = activeTier,
                        activeCodecLabel = activeCodecLabel,
                        hasFallbackBitmap = fallbackBitmap != null,
                        fpsProvider = streamFpsProvider,
                        bitrateKbpsProvider = streamBitrateKbpsProvider,
                        rttMsProvider = controlRttMsProvider,
                        modifier = Modifier
                            .align(Alignment.TopStart)
                            .then(fullscreenCutoutModifier)
                            .padding(start = 10.dp, end = 10.dp, top = if (isFullscreen) 68.dp else 10.dp),
                    )
                }
                if (viewOnly) {
                    val viewOnlyLabel = if (controlTakenOver) {
                        stringResource(R.string.desk_view_only_taken_over)
                    } else {
                        stringResource(R.string.desk_view_only_badge)
                    }
                    val takeOverLabel = stringResource(R.string.desk_take_over_control)
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopEnd)
                            .then(fullscreenCutoutModifier)
                            .padding(start = 10.dp, end = 10.dp, top = if (isFullscreen) 68.dp else 10.dp)
                            .semantics { contentDescription = viewOnlyLabel },
                        contentAlignment = Alignment.TopEnd,
                    ) {
                        Surface(
                            color = pillBg.copy(alpha = 0.92f),
                            shape = CircleShape,
                            shadowElevation = 4.dp,
                        ) {
                            Row(
                                modifier = Modifier.padding(start = 10.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Visibility),
                                    contentDescription = null,
                                    tint = p.busy,
                                    modifier = Modifier.size(15.dp),
                                )
                                Text(
                                    text = viewOnlyLabel,
                                    color = pillText,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f, fill = false),
                                )
                                Button(
                                    onClick = { onTakeOverControl?.invoke() ?: onToggleViewOnly() },
                                    shape = CircleShape,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = p.accent,
                                        contentColor = p.onAccent,
                                    ),
                                ) {
                                    Text(
                                        text = takeOverLabel,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                        }
                    }
                }
                if (localHintText.isNotEmpty() &&
                    (sessionState == DesktopSessionState.Streaming || sessionState == DesktopSessionState.DegradedPolling)
                ) {
                    Surface(
                        color = pillBg.copy(alpha = 0.92f),
                        shape = CircleShape,
                        modifier = Modifier.align(Alignment.BottomCenter).padding(12.dp),
                    ) {
                        Text(
                            text = localHintText,
                            color = pillText,
                            fontSize = PebbleFont.secondary,
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                        )
                    }
                }
                val connectOverlayPhase: Pair<PebbleConnectPhase, String>? = when (sessionState) {
                    DesktopSessionState.Connecting -> PebbleConnectPhase.forSessionState(
                        isStreaming = false,
                        isWaitingFirstFrame = false,
                        isReconnecting = false,
                    ) to store.t("deskStateConnecting")
                    DesktopSessionState.WaitingFirstFrame -> PebbleConnectPhase.forSessionState(
                        isStreaming = false,
                        isWaitingFirstFrame = true,
                        isReconnecting = false,
                    ) to store.t("deskStateWaitingFrame")
                    DesktopSessionState.DegradedPolling -> if (fallbackBitmap == null) {
                        PebbleConnectPhase.Handshake to store.t("deskStateWaitingFrame")
                    } else {
                        null
                    }
                    else -> null
                }
                var lastConnectOverlay by remember { mutableStateOf(PebbleConnectPhase.Handshake to "") }
                if (connectOverlayPhase != null) {
                    lastConnectOverlay = connectOverlayPhase
                }
                androidx.compose.animation.AnimatedVisibility(
                    visible = connectOverlayPhase != null,
                    enter = fadeIn(PebbleMotion.viewTween(reducedMotion)),
                    exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
                    modifier = Modifier.align(Alignment.Center).padding(20.dp),
                ) {
                    val (phase, label) = connectOverlayPhase ?: lastConnectOverlay
                    PebbleConnectProgress(
                        phase = phase,
                        label = label,
                        accentColor = colorFromHex(PEBBLE_COLOR_HEX),
                        inkColor = p.stageText,
                        muteColor = p.stageMute,
                        readyColor = p.sageInk,
                    )
                }
                when (sessionState) {
                    DesktopSessionState.Connecting,
                    DesktopSessionState.WaitingFirstFrame,
                    DesktopSessionState.DegradedPolling,
                    -> Unit
                    DesktopSessionState.Reconnecting -> {
                        Surface(
                            color = pillBg,
                            shape = CircleShape,
                            modifier = Modifier.align(Alignment.BottomCenter).padding(12.dp),
                        ) {
                            Row(
                                modifier = Modifier.padding(start = 14.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                CircularProgressIndicator(color = pillText, strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                                Text(text = store.t("deskStateReconnecting"), color = pillText, fontSize = PebbleFont.secondary)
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
                                modifier = Modifier.widthIn(max = 380.dp).padding(24.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Warning),
                                    contentDescription = null,
                                    tint = p.busy,
                                    modifier = Modifier.size(44.dp),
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
                                modifier = Modifier.widthIn(max = 380.dp).padding(24.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                val isLocked = errorCode == DesktopV2Protocol.ERR_SCREEN_LOCKED
                                val isDisplayAsleep = errorCode == DesktopV2Protocol.ERR_DISPLAY_ASLEEP
                                val errIcon = when {
                                    isLocked -> PebbleIcons.VisibilityOff
                                    isDisplayAsleep -> PebbleIcons.Pause
                                    else -> PebbleIcons.Warning
                                }
                                Icon(
                                    painter = painterResource(errIcon),
                                    contentDescription = null,
                                    tint = if (isLocked || isDisplayAsleep) pillMute else p.danger,
                                    modifier = Modifier.size(44.dp),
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
                                    if (activeTier != DesktopTransportTier.DEGRADED_POLLING && !DesktopV2Protocol.isTerminalSessionError(errorCode)) {
                                        FilledTonalButton(onClick = onSwitchCompatMode) {
                                            Text(
                                                store.t("deskSwitchCompat"),
                                                fontSize = PebbleFont.secondary,
                                                fontWeight = FontWeight.SemiBold,
                                            )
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
                                IconButton(onClick = onDismissControlWarning) {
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
                                        Text(
                                            store.t("deskPermOpenSettings"),
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                    TextButton(
                                        onClick = onRetryControlPermission,
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) {
                                        Text(
                                            store.t("retry"),
                                            color = pillText,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                        )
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
                    var displayMenuOpen by remember { mutableStateOf(false) }
                    var showDiagnostics by remember { mutableStateOf(false) }
                    var exitArmed by remember { mutableStateOf(false) }
                    LaunchedEffect(exitArmed) {
                        if (exitArmed) {
                            kotlinx.coroutines.delay(3000L)
                            exitArmed = false
                        }
                    }
                    LaunchedEffect(isDrawerOpen) {
                        if (!isDrawerOpen) {
                            exitArmed = false
                        }
                    }
                    androidx.activity.compose.BackHandler(enabled = isFullscreen && isDrawerOpen) { isDrawerOpen = false }
                    var edgeSide by remember { mutableStateOf(PebbleStageEdgeSide.END) }
                    var topTargetMenuOpen by remember { mutableStateOf(false) }
                    val isNarrowBar = with(density) { boxW.toDp() } < 540.dp
                    val stageAccent = p.sageInk
                    val m3Colors = MaterialTheme.colorScheme
                    val chromeColors = PebbleStageChromeColors(
                        surface = m3Colors.surfaceContainerLow,
                        border = m3Colors.outlineVariant,
                        ink = m3Colors.onSurface,
                        accent = stageAccent,
                        warn = p.busy,
                        danger = m3Colors.error,
                    )
                    val physicalTargets = remember(allTargets) {
                        ai.pebble.android.data.DesktopTargetHelpers.filterPhysicalTargets(allTargets)
                    }
                    val activeVirtualScreens = remember(virtualScreens) {
                        ai.pebble.android.data.DesktopTargetHelpers.filterActiveVirtualScreens(virtualScreens)
                    }
                    val hasMultipleScreens = (displays.size + activeVirtualScreens.size) > 1 || isVirtualTarget
                    fun formatVirtualLabel(vs: ai.pebble.android.data.DesktopMachineVirtualScreen): String {
                        val slotName = (vs.slot?.takeIf { it.isNotBlank() } ?: vs.name?.takeIf { it.isNotBlank() } ?: vs.id).trim()
                        val isFrozen = vs.powerState.orEmpty().trim().lowercase() == "frozen"
                        return store.t(if (isFrozen) "deskVirtualScreenFrozen" else "deskVirtualScreenRunning", mapOf("name" to slotName))
                    }
                    val canSwitchTarget = physicalTargets.size > 1 || standalone
                    val currentTargetLabel = remember(basePhysicalTarget, physicalTargets) {
                        physicalTargets.firstOrNull { it.id == basePhysicalTarget }?.let { store.desktopTargetDisplayName(it) }
                            ?: if (basePhysicalTarget == "local") store.effectiveSelfDeviceName.ifEmpty { basePhysicalTarget } else basePhysicalTarget
                    }
                    val displayDropdown: @Composable () -> Unit = {
                        DropdownMenu(
                            expanded = displayMenuOpen,
                            onDismissRequest = { displayMenuOpen = false },
                            containerColor = p.card,
                        ) {
                            val primaryLabel = stringResource(R.string.desk_display_primary)
                            displays.forEach { disp ->
                                val title = buildString {
                                    append(disp.name.ifBlank { disp.id })
                                    if (disp.width > 0 && disp.height > 0) {
                                        append(" (${disp.width}×${disp.height})")
                                    }
                                    if (disp.primary && displays.size > 1) {
                                        append(" · ")
                                        append(primaryLabel)
                                    }
                                }
                                DropdownMenuItem(
                                    text = { Text(title, color = p.text, fontSize = PebbleFont.body) },
                                    trailingIcon = {
                                        if (!isVirtualTarget && (disp.id == activeDisplayId || (activeDisplayId.isEmpty() && disp.primary))) {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                tint = p.text,
                                                modifier = Modifier.size(16.dp),
                                            )
                                        }
                                    },
                                    onClick = {
                                        displayMenuOpen = false
                                        onSwitchDisplay(disp.id)
                                    },
                                )
                            }
                            if (activeVirtualScreens.isNotEmpty()) {
                                if (displays.isNotEmpty()) {
                                    HorizontalDivider(color = p.s2)
                                }
                                activeVirtualScreens.forEach { vs ->
                                    val selected = isVirtualTarget && (vs.id == target || (!vs.slot.isNullOrBlank() && vs.slot == activeVirtualSlot))
                                    DropdownMenuItem(
                                        text = { Text(formatVirtualLabel(vs), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (selected) {
                                                Icon(
                                                    painter = painterResource(PebbleIcons.Check),
                                                    contentDescription = null,
                                                    tint = p.text,
                                                    modifier = Modifier.size(16.dp),
                                                )
                                            }
                                        },
                                        onClick = {
                                            displayMenuOpen = false
                                            onSelectVirtualScreen(vs)
                                        },
                                    )
                                }
                            }
                        }
                    }
                    val settingsDropdown: @Composable () -> Unit = {
                        DropdownMenu(
                            expanded = settingsMenuOpen,
                            onDismissRequest = { settingsMenuOpen = false },
                            containerColor = p.card,
                        ) {
                                    if (activeTier == DesktopTransportTier.DEGRADED_POLLING && fallbackBitmap != null) {
                                        DropdownMenuItem(
                                            text = {
                                                Text(
                                                    store.t("deskFrameModeLabel", mapOf("fps" to "${streamFpsProvider()}")),
                                                    color = p.mute,
                                                    fontSize = PebbleFont.secondary,
                                                )
                                            },
                                            enabled = false,
                                            onClick = {},
                                        )
                                        HorizontalDivider(color = p.s2)
                                    } else if (sessionState == DesktopSessionState.Streaming) {
                                        val codecLabel = activeCodecLabel.ifEmpty { activeTier.displayCodec }
                                        DropdownMenuItem(
                                            text = {
                                                Text(
                                                    "$codecLabel · ${streamFpsProvider()} fps",
                                                    color = p.mute,
                                                    fontSize = PebbleFont.secondary,
                                                )
                                            },
                                            enabled = false,
                                            onClick = {},
                                        )
                                        HorizontalDivider(color = p.s2)
                                    }
                                    if (isNarrowBar) {
                                        DropdownMenuItem(
                                            text = { Text(store.t(if (streaming) "pause" else "resume"), color = p.text, fontSize = PebbleFont.body) },
                                            leadingIcon = {
                                                Icon(
                                                    painter = painterResource(if (streaming) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                                                    contentDescription = null,
                                                    tint = p.text2,
                                                    modifier = Modifier.size(18.dp),
                                                )
                                            },
                                            onClick = {
                                                settingsMenuOpen = false
                                                onToggleStreaming()
                                            },
                                        )
                                        if (hasMultipleScreens) {
                                            val primaryLabel = stringResource(R.string.desk_display_primary)
                                            displays.forEach { disp ->
                                                val title = buildString {
                                                    append(disp.name.ifBlank { disp.id })
                                                    if (disp.width > 0 && disp.height > 0) {
                                                        append(" (${disp.width}×${disp.height})")
                                                    }
                                                    if (disp.primary && displays.size > 1) {
                                                        append(" · ")
                                                        append(primaryLabel)
                                                    }
                                                }
                                                DropdownMenuItem(
                                                    text = { Text(title, color = p.text, fontSize = PebbleFont.body) },
                                                    leadingIcon = {
                                                        Icon(
                                                            painter = painterResource(PebbleIcons.DesktopWindows),
                                                            contentDescription = null,
                                                            tint = p.text2,
                                                            modifier = Modifier.size(18.dp),
                                                        )
                                                    },
                                                    trailingIcon = {
                                                        if (!isVirtualTarget && (disp.id == activeDisplayId || (activeDisplayId.isEmpty() && disp.primary))) {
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
                                                        onSwitchDisplay(disp.id)
                                                    },
                                                )
                                            }
                                            activeVirtualScreens.forEach { vs ->
                                                val selected = isVirtualTarget && (vs.id == target || (!vs.slot.isNullOrBlank() && vs.slot == activeVirtualSlot))
                                                DropdownMenuItem(
                                                    text = { Text(formatVirtualLabel(vs), color = p.text, fontSize = PebbleFont.body) },
                                                    leadingIcon = {
                                                        Icon(
                                                            painter = painterResource(PebbleIcons.Devices),
                                                            contentDescription = null,
                                                            tint = p.text2,
                                                            modifier = Modifier.size(18.dp),
                                                        )
                                                    },
                                                    trailingIcon = {
                                                        if (selected) {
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
                                                        onSelectVirtualScreen(vs)
                                                    },
                                                )
                                            }
                                        }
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
                                    HorizontalDivider(color = p.s2)
                                    val fpsOptions = listOf(
                                        0 to "${store.t("deskInfoFps")}: ${store.t("deskPresetAuto")}",
                                        15 to "15 fps",
                                        30 to "30 fps",
                                        60 to "60 fps",
                                        120 to "120 fps",
                                    )
                                    fpsOptions.forEach { (fpsVal, lbl) ->
                                        DropdownMenuItem(
                                            text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = {
                                                if (targetFps == fpsVal) {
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
                                                onSelectFps(fpsVal)
                                            },
                                        )
                                    }
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_view_only), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Visibility),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        trailingIcon = {
                                            if (viewOnly) {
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
                                            onToggleViewOnly()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_stats_hud), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (showStatsHud) {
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
                                            onToggleStatsHud()
                                        },
                                    )
                                    HorizontalDivider(color = p.s2)
                                    val menuIw = (currentMeta?.imageWidth ?: 0.0).toFloat()
                                    val menuIh = (currentMeta?.imageHeight ?: 0.0).toFloat()
                                    val isActualPixelMode = viewport.isActualSize(currentBoxW, currentBoxH, menuIw, menuIh)
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_zoom_fit), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (!viewport.isZoomed) {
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
                                            viewport = DesktopViewportState()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_zoom_actual), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (isActualPixelMode) {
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
                                            viewport = if (isActualPixelMode) {
                                                DesktopViewportState()
                                            } else {
                                                DesktopViewportState.actualSize(currentBoxW, currentBoxH, menuIw, menuIh)
                                            }
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_match_screen_size), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            val w = currentBoxW.toInt().coerceAtLeast(320)
                                            val h = currentBoxH.toInt().coerceAtLeast(240)
                                            onMatchScreenSize(w, h, density.density.toDouble())
                                        },
                                    )
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(store.t("deskSpaceLeft"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            emitGesture("space_left")
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("deskMissionControl"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            emitGesture("mission_control")
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("deskSpaceRight"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            emitGesture("space_right")
                                        },
                                    )
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                stringResource(
                                                    if (gestureMode == DesktopGestureMode.REMOTE_GESTURES) {
                                                        R.string.desk_gesture_mode_remote
                                                    } else {
                                                        R.string.desk_gesture_mode_local
                                                    },
                                                ),
                                                color = p.text,
                                                fontSize = PebbleFont.body,
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onToggleGestureMode()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_relative_mouse), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (relativeMouseMode) {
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
                                            onToggleRelativeMouse()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = {
                                            val remapRes = when (keyRemapMode) {
                                                DesktopKeyRemapMode.AUTO -> R.string.desk_key_remap_auto
                                                DesktopKeyRemapMode.SWAP_CMD_CTRL -> R.string.desk_key_remap_swap
                                                DesktopKeyRemapMode.RAW -> R.string.desk_key_remap_raw
                                            }
                                            Text(stringResource(remapRes), color = p.text, fontSize = PebbleFont.body)
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onCycleKeyRemapMode()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_capture_shortcuts), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (captureShortcuts) {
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
                                            onToggleCaptureShortcuts()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_drag_lock), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (dragLocked) {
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
                                            toggleDragLock()
                                        },
                                    )
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_clipboard_auto_sync), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (autoSyncClipboard) {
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
                                            onToggleAutoSyncClipboard()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("deskClipboardPush"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onPasteClipboard()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_type_clipboard), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Keyboard),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onTypeClipboard()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("deskClipboardPull"), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onPullClipboard()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_release_stuck_keys), color = p.text, fontSize = PebbleFont.body) },
                                        onClick = {
                                            settingsMenuOpen = false
                                            mouseButtonTracker.releaseAll()
                                            heldInputs.releaseAll(lastKnownPoint)
                                            dragLocked = false
                                            virtualCursor = virtualCursor.copy(dragging = false)
                                            stickyMods = DesktopStickyModifiers()
                                            onReleaseAllKeys()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_refresh_stream), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Refresh),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onRefreshStream()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_files_title), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.FolderShared),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onOpenFileTransfer()
                                        },
                                    )
                                    if (onOpenLocalDesktopPrefs != null) {
                                        HorizontalDivider(color = p.s2)
                                        DropdownMenuItem(
                                            text = { Text(store.t("localDesktopOpenPrefs"), color = p.accent, fontSize = PebbleFont.body) },
                                            leadingIcon = {
                                                Icon(
                                                    painter = painterResource(PebbleIcons.Tune),
                                                    contentDescription = null,
                                                    tint = p.accent,
                                                    modifier = Modifier.size(18.dp),
                                                )
                                            },
                                            onClick = {
                                                settingsMenuOpen = false
                                                onOpenLocalDesktopPrefs()
                                            },
                                        )
                                    }
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_screenshot), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Image),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onTakeScreenshot()
                                        },
                                    )
                                    HorizontalDivider(color = p.s2)
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_privacy_curtain), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (curtainEnabled) {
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
                                            onToggleCurtain()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_lock_on_disconnect), color = p.text, fontSize = PebbleFont.body) },
                                        trailingIcon = {
                                            if (lockOnDisconnect) {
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
                                            onToggleLockOnDisconnect()
                                        },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(stringResource(R.string.desk_wake_unlock), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = {
                                            Icon(
                                                painter = painterResource(PebbleIcons.VpnKey),
                                                contentDescription = null,
                                                tint = p.text2,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        },
                                        onClick = {
                                            settingsMenuOpen = false
                                            onWakeUnlock()
                                        },
                                    )
                                    if (physicalTargets.size > 1) {
                                        HorizontalDivider(color = p.s2)
                                        physicalTargets.forEach { tr ->
                                            val lbl = store.desktopTargetDisplayName(tr)
                                            DropdownMenuItem(
                                                text = { Text(lbl, color = p.text, fontSize = PebbleFont.body) },
                                                trailingIcon = {
                                                    if (basePhysicalTarget == tr.id) {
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
                        val statusTone = when (sessionState) {
                            DesktopSessionState.Error,
                            DesktopSessionState.BlockedPermission,
                            DesktopSessionState.Disconnected -> PebbleStageStatusTone.OFFLINE
                            DesktopSessionState.Connecting,
                            DesktopSessionState.WaitingFirstFrame,
                            DesktopSessionState.Reconnecting -> PebbleStageStatusTone.CONNECTING
                            DesktopSessionState.Streaming,
                            DesktopSessionState.Paused,
                            DesktopSessionState.DegradedPolling -> PebbleStageStatusTone.CONNECTED
                        }
                        PebbleStageChromeLayout(
                            isZoomed = viewport.isTransformed,
                            zoomScale = viewport.scale,
                            onResetZoom = { viewport = DesktopViewportState() },
                            isDrawerOpen = isDrawerOpen,
                            onDrawerOpenChange = { isDrawerOpen = it },
                            colors = chromeColors,
                            modifier = Modifier.then(fullscreenCutoutModifier),
                            edgeSide = edgeSide,
                            onEdgeSideChange = { edgeSide = it },
                            isKeyboardOpen = shouldShowSoftKeyboardBar,
                            onLongPressPill = { if (!showText) onToggleText() },
                            statusTone = statusTone,
                            healthProvider = {
                                val connState = when (sessionState) {
                                    DesktopSessionState.Streaming,
                                    DesktopSessionState.Paused -> "streaming"
                                    DesktopSessionState.DegradedPolling -> "degraded_polling"
                                    DesktopSessionState.Reconnecting -> "reconnecting"
                                    DesktopSessionState.Connecting,
                                    DesktopSessionState.WaitingFirstFrame -> "connecting"
                                    DesktopSessionState.Error,
                                    DesktopSessionState.BlockedPermission -> "error"
                                    DesktopSessionState.Disconnected -> "disconnected"
                                }
                                PebbleDesktopHealthMetrics(
                                    connectionState = connState,
                                    fps = streamFpsProvider().toDouble(),
                                    rttMs = (controlRttMsProvider() ?: 0).toDouble(),
                                    bitrateKbps = streamBitrateKbpsProvider().toDouble(),
                                    codecLabel = activeCodecLabel,
                                    isLowQuality = preset == "low",
                                )
                            },
                            onLowerQuality = {
                                onSelectPreset("low")
                                onSelectFps(30)
                            },
                            onRefreshStream = {
                                if (sessionState == DesktopSessionState.Streaming) {
                                    onRefreshStream()
                                } else {
                                    onRetryConnect()
                                }
                            },
                            compactTopPill = PebbleStageCompactTopPillConfig(
                                fpsText = if (sessionState == DesktopSessionState.Streaming || sessionState == DesktopSessionState.DegradedPolling) {
                                    "${streamFpsProvider()} fps"
                                } else {
                                    null
                                },
                                isKeyboardActive = shouldShowSoftKeyboardBar,
                                onBack = {
                                    if (isFullscreen) {
                                        onExitFullscreen()
                                    } else {
                                        isDrawerOpen = true
                                    }
                                },
                                onToggleKeyboard = { onToggleText() },
                                onOpenMenu = { isDrawerOpen = !isDrawerOpen },
                            ),
                            drawerContent = { _ ->
                                // Header: status + target switcher + close drawer
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.weight(1f),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Box(
                                            modifier = Modifier
                                                .size(8.dp)
                                                .clip(CircleShape)
                                                .background(if (sessionState == DesktopSessionState.Streaming) p.sageInk else p.busy),
                                        )
                                        Text(
                                            text = currentTargetLabel,
                                            color = MaterialTheme.colorScheme.onSurface,
                                            style = MaterialTheme.typography.titleMedium,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                        )
                                    }
                                    IconButton(
                                        onClick = { showDiagnostics = !showDiagnostics },
                                    ) {
                                        Text(
                                            text = "${streamFpsProvider()}f",
                                            color = if (showDiagnostics) stageAccent else MaterialTheme.colorScheme.onSurfaceVariant,
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                    IconButton(
                                        onClick = {
                                            if (sessionState == DesktopSessionState.Streaming) {
                                                onRefreshStream()
                                            } else {
                                                onRetryConnect()
                                            }
                                        },
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Refresh),
                                            contentDescription = store.t("refresh"),
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                    IconButton(
                                        onClick = { isDrawerOpen = false },
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Close),
                                            contentDescription = store.t("close"),
                                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }

                                if (showDiagnostics) {
                                    Surface(
                                        color = MaterialTheme.colorScheme.surfaceContainer,
                                        shape = RoundedCornerShape(12.dp),
                                        modifier = Modifier.fillMaxWidth(),
                                    ) {
                                        val rttText = controlRttMsProvider()?.let { "$it ms" } ?: "--"
                                        Text(
                                            text = "$activeCodecLabel · ${streamFpsProvider()} FPS · $rttText · ${streamBitrateKbpsProvider()} kbps",
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            style = MaterialTheme.typography.labelMedium,
                                            maxLines = 1,
                                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                                        )
                                    }
                                }

                                // Inline Target Selector (zero two-level DropdownMenu)
                                if (canSwitchTarget) {
                                    FlowRow(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        physicalTargets.forEach { tr ->
                                            FilterChip(
                                                selected = basePhysicalTarget == tr.id,
                                                onClick = { onSelectTarget(tr.id) },
                                                label = { Text(store.desktopTargetDisplayName(tr), maxLines = 1) },
                                            )
                                        }
                                        if (standalone) {
                                            FilterChip(
                                                selected = false,
                                                onClick = {
                                                    isDrawerOpen = false
                                                    onOpenAllScreens()
                                                },
                                                label = { Text(store.t("stageAllScreens"), maxLines = 1) },
                                            )
                                        }
                                    }
                                }

                                // 2x2 Quick Action Tiles (adaptive M3 colors)
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    PebbleStageDrawerTile(
                                        title = store.t(if (inputMode == DesktopInputMode.TRACKPAD) "deskInputTrackpad" else "deskInputDirectTouch"),
                                        active = inputMode == DesktopInputMode.TRACKPAD,
                                        colors = chromeColors,
                                        onClick = onToggleInputMode,
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.PanTool),
                                            contentDescription = null,
                                            tint = if (inputMode == DesktopInputMode.TRACKPAD) stageAccent else MaterialTheme.colorScheme.onSurface,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                    PebbleStageDrawerTile(
                                        title = store.t("aaInput"),
                                        active = shouldShowSoftKeyboardBar,
                                        colors = chromeColors,
                                        onClick = {
                                            onToggleText()
                                            isDrawerOpen = false
                                        },
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Keyboard),
                                            contentDescription = null,
                                            tint = if (shouldShowSoftKeyboardBar) stageAccent else MaterialTheme.colorScheme.onSurface,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }

                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    PebbleStageDrawerTile(
                                        title = stringResource(if (audioEnabled) R.string.desk_audio_mute else R.string.desk_audio_unmute),
                                        active = audioEnabled,
                                        colors = chromeColors,
                                        onClick = onToggleAudio,
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(
                                            imageVector = if (audioEnabled) DesktopAudioIcons.VolumeUp else DesktopAudioIcons.VolumeOff,
                                            contentDescription = null,
                                            tint = if (audioEnabled) stageAccent else MaterialTheme.colorScheme.onSurface,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                    PebbleStageDrawerTile(
                                        title = store.t(if (streaming) "pause" else "resume"),
                                        active = !streaming,
                                        colors = chromeColors,
                                        onClick = onToggleStreaming,
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(
                                            painter = painterResource(if (streaming) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                                            contentDescription = null,
                                            tint = if (!streaming) stageAccent else MaterialTheme.colorScheme.onSurface,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }

                                // Inline Unified Display Selector (Physical Displays + Same-Machine Active Virtual Screens)
                                if (hasMultipleScreens) {
                                    val primaryLabel = stringResource(R.string.desk_display_primary)
                                    FlowRow(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        displays.forEachIndexed { idx, disp ->
                                            val label = disp.name.ifBlank {
                                                if (displays.size > 1) "${store.t("deskPhysicalDisplay")} ${idx + 1}" else store.t("deskPhysicalDisplay")
                                            } + if (disp.primary && displays.size > 1) " ($primaryLabel)" else ""
                                            val selected = !isVirtualTarget && (disp.id == activeDisplayId || (activeDisplayId.isEmpty() && disp.primary))
                                            FilterChip(
                                                selected = selected,
                                                onClick = { onSwitchDisplay(disp.id) },
                                                label = { Text(label, maxLines = 1) },
                                            )
                                        }
                                        activeVirtualScreens.forEach { vs ->
                                            val selected = isVirtualTarget && (vs.id == target || (!vs.slot.isNullOrBlank() && vs.slot == activeVirtualSlot))
                                            FilterChip(
                                                selected = selected,
                                                onClick = { onSelectVirtualScreen(vs) },
                                                label = { Text(formatVirtualLabel(vs), maxLines = 1) },
                                            )
                                        }
                                    }
                                }

                                // Inline Key Remap Selector (zero DropdownMenu)
                                val remapOptions = DesktopKeyRemapMode.entries.map { mode ->
                                    val labelRes = when (mode) {
                                        DesktopKeyRemapMode.AUTO -> R.string.desk_key_remap_auto
                                        DesktopKeyRemapMode.SWAP_CMD_CTRL -> R.string.desk_key_remap_swap
                                        DesktopKeyRemapMode.RAW -> R.string.desk_key_remap_raw
                                    }
                                    mode to stringResource(labelRes)
                                }
                                ai.pebble.android.ui.theme.PebbleSegmentedSelector(
                                    options = remapOptions,
                                    selected = keyRemapMode,
                                    showCheckIcon = false,
                                    onSelect = { mode -> if (keyRemapMode != mode) onCycleKeyRemapMode() },
                                )

                                // Native M3 Switch Group (replaces nested settingsDropdown)
                                Surface(
                                    shape = RoundedCornerShape(16.dp),
                                    color = MaterialTheme.colorScheme.surfaceContainer,
                                    modifier = Modifier.fillMaxWidth(),
                                ) {
                                    Column(modifier = Modifier.fillMaxWidth()) {
                                        ListItem(
                                            headlineContent = { Text(stringResource(R.string.desk_capture_shortcuts)) },
                                            trailingContent = {
                                                Switch(
                                                    checked = captureShortcuts,
                                                    onCheckedChange = { onToggleCaptureShortcuts() },
                                                )
                                            },
                                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                                        )
                                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                                        ListItem(
                                            headlineContent = { Text(stringResource(R.string.desk_clipboard_auto_sync)) },
                                            trailingContent = {
                                                Switch(
                                                    checked = autoSyncClipboard,
                                                    onCheckedChange = { onToggleAutoSyncClipboard() },
                                                )
                                            },
                                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                                        )
                                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                                        ListItem(
                                            headlineContent = { Text(stringResource(R.string.desk_privacy_curtain)) },
                                            trailingContent = {
                                                Switch(
                                                    checked = curtainEnabled,
                                                    onCheckedChange = { onToggleCurtain() },
                                                )
                                            },
                                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                                        )
                                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                                        ListItem(
                                            headlineContent = { Text(stringResource(R.string.desk_lock_on_disconnect)) },
                                            trailingContent = {
                                                Switch(
                                                    checked = lockOnDisconnect,
                                                    onCheckedChange = { onToggleLockOnDisconnect() },
                                                )
                                            },
                                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                                        )
                                    }
                                }

                                // Quick Utility Actions (Files / Screenshot / Wake & Unlock)
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    FilledTonalButton(
                                        onClick = {
                                            isDrawerOpen = false
                                            onOpenFileTransfer()
                                        },
                                        modifier = Modifier
                                            .weight(1f)
                                            .heightIn(min = 48.dp),
                                    ) {
                                        Text(stringResource(R.string.desk_files_title), maxLines = 1)
                                    }
                                    FilledTonalButton(
                                        onClick = {
                                            isDrawerOpen = false
                                            onTakeScreenshot()
                                        },
                                        modifier = Modifier
                                            .weight(1f)
                                            .heightIn(min = 48.dp),
                                    ) {
                                        Text(stringResource(R.string.desk_screenshot), maxLines = 1)
                                    }
                                }

                                if (onOpenLocalDesktopPrefs != null) {
                                    OutlinedButton(
                                        onClick = {
                                            isDrawerOpen = false
                                            onOpenLocalDesktopPrefs()
                                        },
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .heightIn(min = 48.dp),
                                        shape = RoundedCornerShape(14.dp),
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Tune),
                                            contentDescription = null,
                                            modifier = Modifier.size(18.dp),
                                        )
                                        Spacer(Modifier.width(8.dp))
                                        Text(store.t("localDesktopOpenPrefs"), maxLines = 1)
                                    }
                                }

                                // Native M3 Destructive Exit / Close Button
                                Button(
                                    onClick = {
                                        if (exitArmed) {
                                            exitArmed = false
                                            isDrawerOpen = false
                                            onExitFullscreen()
                                        } else {
                                            exitArmed = true
                                        }
                                    },
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp),
                                    shape = RoundedCornerShape(14.dp),
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = if (exitArmed) {
                                            MaterialTheme.colorScheme.error
                                        } else {
                                            MaterialTheme.colorScheme.errorContainer
                                        },
                                        contentColor = if (exitArmed) {
                                            MaterialTheme.colorScheme.onError
                                        } else {
                                            MaterialTheme.colorScheme.onErrorContainer
                                        },
                                    ),
                                ) {
                                    Text(
                                        text = if (exitArmed) {
                                            store.t("confirm")
                                        } else {
                                            store.t(if (standalone) "closeDesktop" else "deskExitFullscreen")
                                        },
                                        style = MaterialTheme.typography.labelLarge,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                    )
                                }
                            },
                        )
                    } else {
                        Surface(
                            color = pillBg,
                            shape = if (isNarrowBar) CircleShape else RoundedCornerShape(16.dp),
                            shadowElevation = 6.dp,
                            modifier = Modifier
                                .align(if (isNarrowBar) Alignment.BottomCenter else Alignment.BottomEnd)
                                .padding(12.dp),
                        ) {
                            Row(
                                modifier = Modifier.padding(4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                if (viewport.isZoomed) {
                                    TextButton(
                                        onClick = { viewport = DesktopViewportState() },
                                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                    ) {
                                        Text(
                                            text = viewport.zoomPercentText,
                                            color = pillText,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                                if (!isNarrowBar && hasMultipleScreens) {
                                    Box {
                                        IconButton(onClick = { displayMenuOpen = true }) {
                                            Icon(
                                                painter = painterResource(PebbleIcons.DesktopWindows),
                                                contentDescription = stringResource(R.string.desk_displays),
                                                tint = pillMute,
                                                modifier = Modifier.size(18.dp),
                                            )
                                        }
                                        displayDropdown()
                                    }
                                }
                                IconButton(onClick = onToggleAudio) {
                                    Box(
                                        modifier = Modifier
                                            .size(34.dp)
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(if (audioEnabled) pillText else Color.Transparent),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            imageVector = if (audioEnabled) DesktopAudioIcons.VolumeUp else DesktopAudioIcons.VolumeOff,
                                            contentDescription = stringResource(
                                                if (audioEnabled) R.string.desk_audio_mute else R.string.desk_audio_unmute,
                                            ),
                                            tint = if (audioEnabled) stageBg else pillMute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                                if (!isNarrowBar) {
                                    IconButton(onClick = onToggleStreaming) {
                                        Icon(
                                            painter = painterResource(if (streaming) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                                            contentDescription = store.t(if (streaming) "pause" else "resume"),
                                            tint = pillMute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                                IconButton(onClick = onToggleInputMode) {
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
                                IconButton(onClick = onToggleText) {
                                    Box(
                                        modifier = Modifier
                                            .size(34.dp)
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(if (shouldShowSoftKeyboardBar) pillText else Color.Transparent),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Keyboard),
                                            contentDescription = store.t("aaInput"),
                                            tint = if (shouldShowSoftKeyboardBar) stageBg else pillMute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                }
                                Box {
                                    IconButton(onClick = { settingsMenuOpen = true }) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Tune),
                                            contentDescription = store.t("settings"),
                                            tint = pillMute,
                                            modifier = Modifier.size(18.dp),
                                        )
                                    }
                                    settingsDropdown()
                                }
                                IconButton(onClick = onEnterFullscreen) {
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
        if (!viewOnly && showText) {
            val sentinel = "\u200B"
            var hiddenField by remember {
                mutableStateOf(TextFieldValue(text = sentinel, selection = TextRange(sentinel.length)))
            }
            fun sendDirectText(committed: String) {
                if (committed.isEmpty()) return
                if (stickyMods.hasAny) {
                    val shortcut = DesktopStickyModifiers.shortcutKeyFromTypedDelta("", committed)
                    if (shortcut != null) {
                        dispatchKeyWithSticky(shortcut.first, shortcut.second)
                        return
                    }
                    stickyMods = DesktopStickyModifiers()
                }
                val chunk = StringBuilder()
                fun flushChunk() {
                    if (chunk.isNotEmpty()) {
                        val txt = chunk.toString()
                        chunk.setLength(0)
                        if (controlConnected) {
                            onSendControlEvent(DesktopControlInputEvent(kind = "text", text = txt))
                        } else if (streamConnected) {
                            streamCtrl.sendInput(mapOf("kind" to "text", "text" to txt))
                        } else {
                            onSendLegacyInput(mapOf("kind" to "text", "text" to txt))
                        }
                    }
                }
                for (ch in committed) {
                    when (ch) {
                        '\n', '\r' -> {
                            flushChunk()
                            dispatchKeyWithSticky("Return", "Enter")
                        }
                        '\t' -> {
                            flushChunk()
                            dispatchKeyWithSticky("Tab", "Tab")
                        }
                        else -> chunk.append(ch)
                    }
                }
                flushChunk()
            }
            // Zero-footprint direct-input IME bridge (always mounted while text input is requested
            // so requesting focus opens the system soft keyboard; visual accessory bar below strictly
            // follows actual WindowInsets.ime visibility).
            BasicTextField(
                value = hiddenField,
                onValueChange = { next ->
                    val raw = next.text
                    if (!raw.startsWith(sentinel)) {
                        dispatchKeyWithSticky("Backspace", "Backspace")
                        hiddenField = TextFieldValue(text = sentinel, selection = TextRange(sentinel.length))
                        return@BasicTextField
                    }
                    if (next.composition != null) {
                        hiddenField = next
                        return@BasicTextField
                    }
                    val committed = raw.removePrefix(sentinel)
                    if (committed.isNotEmpty()) {
                        sendDirectText(committed)
                    }
                    hiddenField = TextFieldValue(text = sentinel, selection = TextRange(sentinel.length))
                },
                singleLine = false,
                textStyle = TextStyle(color = Color.Transparent, fontSize = PebbleFont.caption),
                cursorBrush = SolidColor(Color.Transparent),
                keyboardOptions = KeyboardOptions(
                    autoCorrectEnabled = false,
                    imeAction = ImeAction.Default,
                ),
                keyboardActions = KeyboardActions(
                    onDone = { dispatchKeyWithSticky("Return", "Enter") },
                    onSend = { dispatchKeyWithSticky("Return", "Enter") },
                    onGo = { dispatchKeyWithSticky("Return", "Enter") },
                    onSearch = { dispatchKeyWithSticky("Return", "Enter") },
                ),
                modifier = Modifier
                    .size(1.dp)
                    .alpha(0f)
                    .focusRequester(focusRequester)
                    .onFocusChanged { focusState ->
                        val wasFocused = hiddenFieldFocused
                        hiddenFieldFocused = focusState.isFocused
                        if (wasFocused && !focusState.isFocused && !imeVisible && showText) {
                            onCloseText()
                        }
                    }
                    .onPreviewKeyEvent { ev ->
                        if (ev.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                        val action = resolveHiddenImePreviewKey(
                            key = ev.key,
                            isComposing = hiddenField.composition != null,
                            isSentinelOnly = hiddenField.text == sentinel,
                        ) ?: return@onPreviewKeyEvent false
                        dispatchKeyWithSticky(action.first, action.second)
                        true
                    },
            )
        }
        if (shouldShowSoftKeyboardBar) {
            Box(
                modifier = Modifier.fillMaxWidth().then(fullscreenCutoutModifier).padding(top = 6.dp, bottom = 8.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    IconButton(onClick = {
                        keyboardController?.hide()
                        onCloseText()
                    }) {
                        Box(
                            modifier = Modifier.size(36.dp).clip(CircleShape).background(pillBg),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                painterResource(PebbleIcons.Close),
                                contentDescription = store.t("close"),
                                tint = pillText,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                    Box(modifier = Modifier.weight(1f)) {
                        DesktopTouchShortcutBar(
                            store = store,
                            remotePlatform = remotePlatform,
                            modifiers = stickyMods,
                            dragLocked = dragLocked,
                            keyRemapMode = keyRemapMode,
                            onToggleDragLock = {
                                if (dragLocked) {
                                    dragLocked = false
                                    virtualCursor = virtualCursor.copy(dragging = false)
                                    lastKnownPoint?.let { pt ->
                                        if (heldInputs.isButtonHeld("left")) {
                                            heldInputs.markButtonUp("left")
                                            if (controlConnected) {
                                                onSendControlEvent(DesktopControlInputEvent(kind = "up", nx = pt.nx, ny = pt.ny, x = pt.x, y = pt.y, button = "left", clickCount = 1))
                                            } else if (streamConnected) {
                                                streamCtrl.sendInput(mapOf("kind" to "up", "x" to pt.x, "y" to pt.y, "button" to "left"))
                                            }
                                        }
                                    }
                                } else {
                                    val pt = lastKnownPoint ?: streamMeta?.let { m ->
                                        MappedDesktopPoint(
                                            x = m.logicalX + virtualCursor.nx * m.logicalWidth,
                                            y = m.logicalY + virtualCursor.ny * m.logicalHeight,
                                            nx = virtualCursor.nx,
                                            ny = virtualCursor.ny,
                                        )
                                    }
                                    if (pt != null) {
                                        dragLocked = true
                                        virtualCursor = virtualCursor.copy(dragging = true)
                                        heldInputs.markButtonDown("left")
                                        if (controlConnected) {
                                            onSendControlEvent(DesktopControlInputEvent(kind = "down", nx = pt.nx, ny = pt.ny, x = pt.x, y = pt.y, button = "left", clickCount = 1))
                                        } else if (streamConnected) {
                                            streamCtrl.sendInput(mapOf("kind" to "down", "x" to pt.x, "y" to pt.y, "button" to "left", "clickCount" to 1))
                                        }
                                    }
                                }
                            },
                            onModifiersChange = { stickyMods = it },
                            onSendKey = { k, c -> dispatchKeyWithSticky(k, c) },
                            onSendShortcut = { k, c, mods -> dispatchShortcut(k, c, mods) },
                            onPasteClipboard = onPasteClipboard,
                            onTypeClipboard = onTypeClipboard,
                            onPullClipboard = onPullClipboard,
                        )
                    }
                }
            }
        }
    }
}

internal object DesktopSoftKeyboardPolicy {
    fun shouldShowAccessoryBar(
        isReadOnly: Boolean,
        isWindowFocused: Boolean,
        isImeVisible: Boolean,
        isInputOwned: Boolean,
    ): Boolean = !isReadOnly && isWindowFocused && isImeVisible && isInputOwned

    fun shouldAutoDismissRequestedInput(
        isRequested: Boolean,
        wasImeVisible: Boolean,
        isImeVisible: Boolean,
    ): Boolean = isRequested && wasImeVisible && !isImeVisible
}

internal fun resolveHiddenImePreviewKey(
    key: Key,
    isComposing: Boolean,
    isSentinelOnly: Boolean,
): Pair<String, String>? {
    if (isComposing) return null
    return when (key) {
        Key.Enter, Key.NumPadEnter -> "Return" to "Enter"
        Key.Backspace -> if (isSentinelOnly) "Backspace" to "Backspace" else null
        Key.Tab -> "Tab" to "Tab"
        else -> null
    }
}

@Composable
internal fun StageExtensionPane(store: PebbleStore, tab: StageTab, inWideStage: Boolean, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    val kindName = when (tab.kind) {
        StageKind.BROWSER -> store.t("stageExtensionKind_browser")
        StageKind.ARTIFACT -> store.t("stageExtensionKind_artifact")
        StageKind.MCP_APP -> store.t("stageExtensionKind_mcp_app")
        else -> tab.rawKind
    }
    val sub = tab.subtitle ?: tab.url ?: tab.resourceUri ?: tab.path
    val body: @Composable () -> Unit = {
        Box(modifier = Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Column(
                modifier = Modifier.widthIn(max = 420.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Icon(
                    painter = painterResource(StageStateOps.iconFor(tab.kind)),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(44.dp),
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
    Box(modifier = modifier.fillMaxSize().background(p.page)) { body() }
}
