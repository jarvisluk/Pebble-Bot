// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleStageChromeLayout.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.BottomSheetDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableDoubleStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import java.util.Locale
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin

enum class PebbleStageEdgeSide {
    START,
    END,
}

/**
 * Resolves edge snap side when dragging the floating Pebble pill horizontally across the viewport.
 */
fun resolvePebbleEdgeSideByDrag(
    current: PebbleStageEdgeSide,
    translationXPx: Float,
    viewportWidthPx: Float,
): PebbleStageEdgeSide {
    val threshold = max(viewportWidthPx * 0.35f, 220f)
    return when (current) {
        PebbleStageEdgeSide.END -> if (translationXPx <= -threshold) PebbleStageEdgeSide.START else PebbleStageEdgeSide.END
        PebbleStageEdgeSide.START -> if (translationXPx >= threshold) PebbleStageEdgeSide.END else PebbleStageEdgeSide.START
    }
}

enum class PebbleStageStatusTone {
    CONNECTED,
    CONNECTING,
    ALERT,
    OFFLINE,
}

data class PebbleStageChromeColors(
    val surface: Color,
    val border: Color,
    val ink: Color,
    val accent: Color,
    val warn: Color = accent,
    val danger: Color = ink,
)

/**
 * Optional configuration for the mobile floating top control pill.
 * Displayed on all Android touch viewports (phones, foldables, and tablets) when provided,
 * hiding the desktop edge anchor.
 */
data class PebbleStageCompactTopPillConfig(
    val fpsText: String? = null,
    val fpsTextProvider: (() -> String?)? = null,
    val isKeyboardActive: Boolean = false,
    val autoFadeDelayMs: Long = 3_500L,
    val backLabel: String = "Back",
    val keyboardLabel: String = "Keyboard",
    val menuLabel: String = "Controls",
    val onBack: () -> Unit,
    val onToggleKeyboard: () -> Unit,
    val onOpenMenu: (() -> Unit)? = null,
) {
    /**
     * Resolves the FPS label text, preferring [fpsTextProvider] when supplied and falling back to [fpsText].
     */
    fun resolveFpsText(): String? = fpsTextProvider?.invoke() ?: fpsText
}

/**
 * Fixed baseline height for [PebbleStageDrawerTile] so tiles with and without subtitles stay aligned.
 */
val PebbleStageDrawerTileHeight: Dp = 76.dp

/**
 * Cross-platform legacy compact viewport breakpoint constants (kept for contract parity with Apple).
 */
val PebbleStageCompactWidthBreakpoint: Dp = 540.dp
val PebbleStageCompactHeightBreakpoint: Dp = 500.dp

/**
 * Resolved HUD chrome presentation flags for [PebbleStageChromeLayout].
 *
 * Mirrors Apple `PebbleStageChromePresentation` for touch platforms: all Android viewports
 * (phones, foldables, and tablets such as 1024dp × 768dp or 1280dp × 800dp) unify on the
 * floating top control pill (hiding the desktop edge anchor when provided) and the native
 * Material 3 [ModalBottomSheet] drawer.
 */
data class PebbleStageChromePresentation(
    val showCompactPill: Boolean,
    val useNativeCompactSheet: Boolean,
    val showEdgeAnchor: Boolean,
)

/**
 * Pure presentation resolver for Android touch viewports (phones, foldables, tablets).
 */
fun resolvePebbleStageChromePresentation(
    viewportWidthDp: Float,
    viewportHeightDp: Float,
    hasCompactTopPill: Boolean,
    isDrawerOpen: Boolean = false,
    isKeyboardOpen: Boolean = false,
): PebbleStageChromePresentation {
    @Suppress("UNUSED_VARIABLE")
    val ignoredSize = viewportWidthDp + viewportHeightDp
    val showCompactPill = hasCompactTopPill
    val useNativeCompactSheet = true
    val showEdgeAnchor = !isDrawerOpen && !isKeyboardOpen && !showCompactPill
    return PebbleStageChromePresentation(
        showCompactPill = showCompactPill,
        useNativeCompactSheet = useNativeCompactSheet,
        showEdgeAnchor = showEdgeAnchor,
    )
}

/**
 * Unified Scheme B1 remote desktop HUD chrome shared across Pebble Android apps.
 *
 * Layout invariants (matching Apple PebbleStageChromeLayout on touch platforms):
 * - All Android touch viewports (phones, foldables, and tablets) display an optional auto-fading
 *   floating top pill ([‹] · [● FPS] · [Keyboard] · [⋯]) when `compactTopPill` is provided,
 *   clearing OS left/right back-gesture zones and hiding the desktop edge anchor.
 * - Fallback edge handle (only when `compactTopPill == null`): a 3dp × 46dp flush edge sliver
 *   hugging the docked edge (END or START) inside a generous 48dp × 104dp invisible touch/swipe target.
 * - Control Center Drawer: unified native Material 3 [ModalBottomSheet] across all Android phone
 *   and tablet viewports with standard back-button dismiss and drag gesture.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PebbleStageChromeLayout(
    isZoomed: Boolean,
    zoomScale: Float,
    onResetZoom: () -> Unit,
    isDrawerOpen: Boolean,
    onDrawerOpenChange: (Boolean) -> Unit,
    colors: PebbleStageChromeColors,
    modifier: Modifier = Modifier,
    edgeSide: PebbleStageEdgeSide = PebbleStageEdgeSide.END,
    statusTone: PebbleStageStatusTone = PebbleStageStatusTone.CONNECTED,
    healthProvider: (() -> PebbleDesktopHealthMetrics)? = null,
    onLowerQuality: (() -> Unit)? = null,
    onRefreshStream: (() -> Unit)? = null,
    compactTopPill: PebbleStageCompactTopPillConfig? = null,
    isKeyboardOpen: Boolean = false,
    onEdgeSideChange: ((PebbleStageEdgeSide) -> Unit)? = null,
    onLongPressPill: (() -> Unit)? = null,
    topBanner: @Composable BoxScope.() -> Unit = {},
    keyboardOverlay: @Composable BoxScope.() -> Unit = {},
    drawerContent: @Composable ColumnScope.(isCompact: Boolean) -> Unit,
) {
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        val presentation = resolvePebbleStageChromePresentation(
            viewportWidthDp = maxWidth.value,
            viewportHeightDp = maxHeight.value,
            hasCompactTopPill = compactTopPill != null,
            isDrawerOpen = isDrawerOpen,
            isKeyboardOpen = isKeyboardOpen,
        )
        val useNativeCompactSheet = presentation.useNativeCompactSheet
        val showCompactPill = presentation.showCompactPill
        val showEdgeAnchor = presentation.showEdgeAnchor
        val reducedMotion = rememberPebbleReducedMotion()
        val isEnd = edgeSide == PebbleStageEdgeSide.END
        val viewportWidthPx = constraints.maxWidth.toFloat()

        val sliverColor = when (statusTone) {
            PebbleStageStatusTone.ALERT -> colors.warn.copy(alpha = 0.78f)
            PebbleStageStatusTone.OFFLINE -> colors.danger.copy(alpha = 0.78f)
            PebbleStageStatusTone.CONNECTING -> colors.warn.copy(alpha = 0.56f)
            PebbleStageStatusTone.CONNECTED -> colors.ink.copy(alpha = 0.28f)
        }

        // 1. Contextual top banner (View-Only / Taken-Over / Connecting)
        Box(
            modifier = Modifier
                .align(Alignment.TopCenter)
                .statusBarsPadding()
                .padding(top = if (showCompactPill) 58.dp else 10.dp, start = 12.dp, end = 12.dp, bottom = 10.dp)
                .fillMaxWidth(),
            contentAlignment = Alignment.Center,
        ) {
            topBanner()
        }

        // 1b. Optional mobile floating top pill (clears left/right system back-gesture zones)
        if (showCompactPill && compactTopPill != null) {
            PebbleStageCompactTopPill(
                config = compactTopPill,
                statusTone = statusTone,
                colors = colors,
                isDrawerOpen = isDrawerOpen,
                onDefaultOpenMenu = { onDrawerOpenChange(true) },
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .statusBarsPadding()
                    .padding(top = 8.dp, start = 28.dp, end = 28.dp),
            )
        }

        // 2. Contextual Zoom-Reset pill (only when zoomed)
        AnimatedVisibility(
            visible = isZoomed,
            enter = fadeIn(PebbleMotion.viewTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier
                .align(if (isEnd) Alignment.TopStart else Alignment.TopEnd)
                .statusBarsPadding()
                .padding(top = if (showCompactPill) 58.dp else 10.dp, start = 12.dp, end = 12.dp, bottom = 10.dp),
        ) {
            Box(
                modifier = Modifier
                    .heightIn(min = 48.dp)
                    .clip(CircleShape)
                    .background(colors.surface)
                    .border(0.75.dp, colors.accent.copy(alpha = 0.6f), CircleShape)
                    .clickable(onClick = onResetZoom)
                    .padding(horizontal = 12.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = String.format(Locale.US, "%.1f×", zoomScale),
                    color = colors.accent,
                    fontSize = 12.sp, // nativecheck:allow
                    fontFamily = FontFamily.Monospace,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }

        // 3. Keyboard accessory overlay slot
        Box(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxSize(),
        ) {
            keyboardOverlay()
        }

        // 4. Resting edge anchor (hidden on Android touch viewports when top pill is present, or when drawer/keyboard is open)
        AnimatedVisibility(
            visible = showEdgeAnchor,
            enter = fadeIn(PebbleMotion.fastTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier.align(if (isEnd) Alignment.CenterEnd else Alignment.CenterStart),
        ) {
            if (healthProvider != null) {
                PebbleDesktopHealthDock(
                    edgeSide = edgeSide,
                    colors = colors,
                    metricsProvider = healthProvider,
                    onOpenControlCenter = { onDrawerOpenChange(true) },
                    onLowerQuality = onLowerQuality,
                    onRefreshStream = onRefreshStream,
                    viewportWidthPx = viewportWidthPx,
                    isZoomed = isZoomed,
                    onResetZoom = onResetZoom,
                    onEdgeSideChange = onEdgeSideChange,
                    onLongPressPill = onLongPressPill,
                )
            } else {
                val sliverShape = if (isEnd) {
                    RoundedCornerShape(topStart = 3.dp, bottomStart = 3.dp)
                } else {
                    RoundedCornerShape(topEnd = 3.dp, bottomEnd = 3.dp)
                }
                @OptIn(ExperimentalFoundationApi::class)
                Box(
                    modifier = Modifier
                        .width(48.dp)
                        .height(104.dp)
                        .combinedClickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            onClick = { onDrawerOpenChange(true) },
                            onDoubleClick = if (isZoomed) {
                                { onResetZoom() }
                            } else {
                                null
                            },
                            onLongClick = onLongPressPill,
                        )
                        .pointerInput(isEnd, viewportWidthPx) {
                            var dragAccum = 0f
                            detectHorizontalDragGestures(
                                onDragStart = { dragAccum = 0f },
                                onDragEnd = {
                                    val snapped = resolvePebbleEdgeSideByDrag(edgeSide, dragAccum, viewportWidthPx)
                                    if (snapped != edgeSide && onEdgeSideChange != null) {
                                        onEdgeSideChange(snapped)
                                    } else {
                                        val inward = if (isEnd) -dragAccum else dragAccum
                                        if (inward > 24f) {
                                            onDrawerOpenChange(true)
                                        }
                                    }
                                    dragAccum = 0f
                                },
                                onHorizontalDrag = { _, dragAmount ->
                                    dragAccum += dragAmount
                                },
                            )
                        },
                    contentAlignment = if (isEnd) Alignment.CenterEnd else Alignment.CenterStart,
                ) {
                    Box(
                        modifier = Modifier
                            .width(3.dp)
                            .height(46.dp)
                            .clip(sliverShape)
                            .background(sliverColor),
                    )
                }
            }
        }

        // 5. Scrim backdrop for wide/desktop side panel only (touch viewports use native ModalBottomSheet scrim)
        AnimatedVisibility(
            visible = isDrawerOpen && !useNativeCompactSheet,
            enter = fadeIn(PebbleMotion.fastTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier.fillMaxSize(),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.24f))
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = { onDrawerOpenChange(false) },
                    ),
            )
        }

        // 6. Control Center Drawer (Unified native Material 3 ModalBottomSheet across Android phone & tablet viewports)
        if (useNativeCompactSheet) {
            if (isDrawerOpen) {
                val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = false)
                ModalBottomSheet(
                    onDismissRequest = { onDrawerOpenChange(false) },
                    sheetState = sheetState,
                    shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp),
                    containerColor = colors.surface,
                    contentColor = colors.ink,
                    dragHandle = {
                        BottomSheetDefaults.DragHandle(color = colors.ink.copy(alpha = 0.28f))
                    },
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .navigationBarsPadding()
                            .verticalScroll(rememberScrollState())
                            .padding(horizontal = 14.dp)
                            .padding(bottom = 18.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        drawerContent(true)
                    }
                }
            }
        } else {
            AnimatedVisibility(
                visible = isDrawerOpen,
                enter = fadeIn(PebbleMotion.viewTween(reducedMotion)) +
                    slideInHorizontally(PebbleMotion.panelTween(reducedMotion)) { if (isEnd) it / 2 else -it / 2 },
                exit = fadeOut(PebbleMotion.fastTween(reducedMotion)) +
                    slideOutHorizontally(PebbleMotion.panelTween(reducedMotion)) { if (isEnd) it / 2 else -it / 2 },
                modifier = Modifier
                    .align(if (isEnd) Alignment.CenterEnd else Alignment.CenterStart)
                    .statusBarsPadding()
                    .navigationBarsPadding()
                    .padding(12.dp),
            ) {
                val panelShape = RoundedCornerShape(24.dp)
                androidx.compose.material3.Surface(
                    shape = panelShape,
                    color = colors.surface,
                    contentColor = colors.ink,
                    tonalElevation = 3.dp,
                    shadowElevation = 6.dp,
                    border = androidx.compose.foundation.BorderStroke(0.75.dp, colors.border),
                    modifier = Modifier
                        .width(312.dp)
                        .heightIn(max = maxHeight - 24.dp),
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .verticalScroll(rememberScrollState())
                            .padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        drawerContent(false)
                    }
                }
            }
        }
    }
}

/**
 * Lightweight auto-fading floating top control pill for Android touch viewports (phones, foldables, and tablets).
 * Layout: `[‹ Back] · [● FPS] · [Keyboard] · [⋯ Menu]`.
 */
@Composable
fun PebbleStageCompactTopPill(
    config: PebbleStageCompactTopPillConfig,
    colors: PebbleStageChromeColors,
    modifier: Modifier = Modifier,
    statusTone: PebbleStageStatusTone = PebbleStageStatusTone.CONNECTED,
    isDrawerOpen: Boolean = false,
    onDefaultOpenMenu: () -> Unit = {},
) {
    val reducedMotion = rememberPebbleReducedMotion()
    var isDimmed by remember { mutableStateOf(false) }
    var interactionTick by remember { mutableIntStateOf(0) }

    LaunchedEffect(interactionTick, isDrawerOpen, config.autoFadeDelayMs) {
        if (isDrawerOpen || config.autoFadeDelayMs <= 0L) {
            isDimmed = false
            return@LaunchedEffect
        }
        isDimmed = false
        delay(config.autoFadeDelayMs.coerceAtLeast(200L))
        if (!isDrawerOpen) {
            isDimmed = true
        }
    }

    val targetAlpha = when {
        !isDimmed || isDrawerOpen -> 1f
        statusTone == PebbleStageStatusTone.ALERT || statusTone == PebbleStageStatusTone.OFFLINE -> 0.85f
        else -> 0.45f
    }
    val pillAlphaState = animateFloatAsState(
        targetValue = targetAlpha,
        animationSpec = PebbleMotion.viewTween(reducedMotion),
        label = "pebbleCompactTopPillAlpha",
    )
    val dotColor = when (statusTone) {
        PebbleStageStatusTone.CONNECTED -> colors.accent
        PebbleStageStatusTone.CONNECTING, PebbleStageStatusTone.ALERT -> colors.warn
        PebbleStageStatusTone.OFFLINE -> colors.danger
    }

    fun bumpActivity() {
        isDimmed = false
        interactionTick += 1
    }

    Row(
        modifier = modifier
            .graphicsLayer { alpha = pillAlphaState.value }
            .clip(CircleShape)
            .background(colors.surface.copy(alpha = 0.86f))
            .border(0.75.dp, colors.border, CircleShape)
            .padding(horizontal = 6.dp, vertical = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        // Back / Exit
        Box(
            modifier = Modifier
                .size(48.dp)
                .clip(CircleShape)
                .clickable {
                    bumpActivity()
                    config.onBack()
                }
                .semantics {
                    contentDescription = config.backLabel
                    role = Role.Button
                },
            contentAlignment = Alignment.Center,
        ) {
            Canvas(modifier = Modifier.size(16.dp)) {
                val stroke = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round)
                val path = Path().apply {
                    moveTo(size.width * 0.65f, size.height * 0.20f)
                    lineTo(size.width * 0.30f, size.height * 0.50f)
                    lineTo(size.width * 0.65f, size.height * 0.80f)
                }
                drawPath(path, color = colors.ink, style = stroke)
            }
        }

        Box(
            modifier = Modifier
                .width(0.75.dp)
                .height(16.dp)
                .background(colors.ink.copy(alpha = 0.16f)),
        )

        // Status dot + optional FPS label
        Row(
            modifier = Modifier
                .heightIn(min = 48.dp)
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onClick = {
                        bumpActivity()
                        val customOpen = config.onOpenMenu
                        if (customOpen != null) customOpen() else onDefaultOpenMenu()
                    },
                )
                .padding(horizontal = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(7.dp)
                    .clip(CircleShape)
                    .background(dotColor),
            )
            PebbleStageCompactTopPillFpsLabel(
                fpsText = config.fpsText,
                fpsTextProvider = config.fpsTextProvider,
                color = colors.ink.copy(alpha = 0.92f),
            )
        }

        Box(
            modifier = Modifier
                .width(0.75.dp)
                .height(16.dp)
                .background(colors.ink.copy(alpha = 0.16f)),
        )

        // Keyboard toggle
        Box(
            modifier = Modifier
                .size(48.dp)
                .clip(CircleShape)
                .background(if (config.isKeyboardActive) colors.accent.copy(alpha = 0.22f) else Color.Transparent)
                .clickable {
                    bumpActivity()
                    config.onToggleKeyboard()
                }
                .semantics {
                    contentDescription = config.keyboardLabel
                    role = Role.Button
                },
            contentAlignment = Alignment.Center,
        ) {
            val iconColor = if (config.isKeyboardActive) colors.accent else colors.ink
            Canvas(modifier = Modifier.size(18.dp)) {
                val stroke = Stroke(width = 1.6.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round)
                drawRoundRect(
                    color = iconColor,
                    topLeft = Offset(size.width * 0.08f, size.height * 0.22f),
                    size = Size(size.width * 0.84f, size.height * 0.56f),
                    cornerRadius = CornerRadius(2.5.dp.toPx(), 2.5.dp.toPx()),
                    style = stroke,
                )
                val dotR = 1.dp.toPx()
                for (i in 0..2) {
                    val x = size.width * (0.30f + i * 0.20f)
                    drawCircle(color = iconColor, radius = dotR, center = Offset(x, size.height * 0.42f))
                }
                drawLine(
                    color = iconColor,
                    start = Offset(size.width * 0.30f, size.height * 0.61f),
                    end = Offset(size.width * 0.70f, size.height * 0.61f),
                    strokeWidth = 1.5.dp.toPx(),
                    cap = StrokeCap.Round,
                )
            }
        }

        Box(
            modifier = Modifier
                .width(0.75.dp)
                .height(16.dp)
                .background(colors.ink.copy(alpha = 0.16f)),
        )

        // Menu (⋯)
        Box(
            modifier = Modifier
                .size(48.dp)
                .clip(CircleShape)
                .clickable {
                    bumpActivity()
                    (config.onOpenMenu ?: onDefaultOpenMenu)()
                }
                .semantics {
                    contentDescription = config.menuLabel
                    role = Role.Button
                },
            contentAlignment = Alignment.Center,
        ) {
            Canvas(modifier = Modifier.size(16.dp)) {
                val r = 1.5.dp.toPx()
                drawCircle(color = colors.ink, radius = r, center = Offset(size.width * 0.20f, size.height * 0.50f))
                drawCircle(color = colors.ink, radius = r, center = Offset(size.width * 0.50f, size.height * 0.50f))
                drawCircle(color = colors.ink, radius = r, center = Offset(size.width * 0.80f, size.height * 0.50f))
            }
        }
    }
}

@Composable
private fun PebbleStageCompactTopPillFpsLabel(
    fpsText: String?,
    fpsTextProvider: (() -> String?)?,
    color: Color,
) {
    val resolvedFpsText = fpsTextProvider?.invoke() ?: fpsText
    if (!resolvedFpsText.isNullOrBlank()) {
        Text(
            text = resolvedFpsText,
            color = color,
            fontSize = 11.sp, // nativecheck:allow
            fontFamily = FontFamily.Monospace,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
        )
    }
}

@Composable
fun PebbleStageDrawerTile(
    title: String,
    active: Boolean,
    colors: PebbleStageChromeColors,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    icon: @Composable () -> Unit,
) {
    val tileShape = RoundedCornerShape(12.dp)
    val bg = if (active) colors.accent.copy(alpha = 0.18f) else colors.ink.copy(alpha = 0.06f)
    val borderColor = if (active) colors.accent.copy(alpha = 0.45f) else colors.ink.copy(alpha = 0.10f)

    Column(
        modifier = modifier
            .height(PebbleStageDrawerTileHeight)
            .clip(tileShape)
            .background(bg)
            .border(0.75.dp, borderColor, tileShape)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            icon()
            if (active) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(colors.accent),
                )
            }
        }
        Text(
            text = title,
            color = colors.ink,
            fontSize = 12.sp, // nativecheck:allow
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (!subtitle.isNullOrBlank()) {
            Text(
                text = subtitle,
                color = colors.ink.copy(alpha = 0.62f),
                fontSize = 11.sp, // nativecheck:allow
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
fun PebbleStageDrawerRow(
    title: String,
    colors: PebbleStageChromeColors,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    value: String? = null,
    active: Boolean = false,
    destructive: Boolean = false,
    icon: @Composable () -> Unit,
) {
    val rowShape = RoundedCornerShape(10.dp)
    val dangerColor = colors.danger
    val bg = when {
        destructive -> dangerColor.copy(alpha = 0.12f)
        active -> colors.accent.copy(alpha = 0.14f)
        else -> colors.ink.copy(alpha = 0.05f)
    }
    val borderColor = when {
        destructive -> dangerColor.copy(alpha = 0.28f)
        else -> colors.ink.copy(alpha = 0.08f)
    }

    Row(
        modifier = modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(rowShape)
            .background(bg)
            .border(0.75.dp, borderColor, rowShape)
            .clickable(onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        icon()
        Text(
            text = title,
            color = if (destructive) dangerColor else colors.ink,
            fontSize = 13.sp, // nativecheck:allow
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        if (!value.isNullOrBlank()) {
            Text(
                text = value,
                color = if (active) colors.accent else colors.ink.copy(alpha = 0.62f),
                fontSize = 12.sp, // nativecheck:allow
                fontWeight = FontWeight.Medium,
                maxLines = 1,
            )
        }
    }
}

@Composable
fun PebbleStageCircleButton(
    onClick: () -> Unit,
    colors: PebbleStageChromeColors,
    modifier: Modifier = Modifier,
    content: @Composable BoxScope.() -> Unit,
) {
    Box(
        modifier = modifier
            .size(48.dp)
            .clip(CircleShape)
            .background(colors.surface)
            .border(0.75.dp, colors.border, CircleShape)
            .clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
        content = content,
    )
}

@Composable
fun PebbleStageBarIconButton(
    active: Boolean,
    accentColor: Color,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    content: @Composable BoxScope.() -> Unit,
) {
    Box(
        modifier = modifier
            .size(48.dp)
            .clip(CircleShape)
            .clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(38.dp)
                .clip(CircleShape)
                .background(if (active) accentColor.copy(alpha = 0.22f) else Color.Transparent),
            contentAlignment = Alignment.Center,
            content = content,
        )
    }
}

// ── Native Connection Health Core & Pebble Dock (Parity with sdk/web/desktopHealthCore.ts) ──

enum class DesktopHealthTier {
    HEALTHY,
    JITTER,
    LAG,
    RECONNECTING,
}

enum class DesktopHealthMood {
    IDLE,
    THINK,
    WAIT,
    READ,
}

data class DesktopHealthInput(
    val connectionState: String,
    val fps: Double,
    val rttMs: Double,
    val deltaDrops: Int = 0,
    val stallGapMs: Double = 0.0,
    val isIdleFrame: Boolean = false,
)

data class DesktopHealthEval(
    val tier: DesktopHealthTier,
    val bars: Int,
    val mood: DesktopHealthMood,
    val outline: Boolean,
    val waitDot: Boolean,
    val autoPop: Boolean,
)

data class DesktopHealthSample(
    val tsMs: Long,
    val fps: Double,
    val rttMs: Double,
    val droppedFrames: Int,
    val bitrateKbps: Double,
)

data class DesktopHealthSummary(
    val avgFps: Int,
    val peakRttMs: Int,
    val totalDrops: Int,
)

data class PebbleDesktopHealthMetrics(
    val connectionState: String,
    val fps: Double = 0.0,
    val rttMs: Double = 0.0,
    val bitrateKbps: Double = 0.0,
    val totalDroppedFrames: Int = 0,
    val stallGapMs: Double = 0.0,
    val codecLabel: String = "",
    val isIdleFrame: Boolean = false,
    val isLowQuality: Boolean = false,
)

fun evaluateDesktopHealth(input: DesktopHealthInput): DesktopHealthEval {
    val st = input.connectionState.trim().lowercase(Locale.US)
    val isLive = st == "live" || st == "connected" || st == "streaming" || st == "http" || st == "degraded_polling" || st == "degradedpolling"

    if (!isLive) {
        val isReconnecting = st == "reconnecting"
        return DesktopHealthEval(
            tier = DesktopHealthTier.RECONNECTING,
            bars = 0,
            mood = DesktopHealthMood.READ,
            outline = true,
            waitDot = false,
            autoPop = isReconnecting,
        )
    }

    val fps = if (input.fps.isFinite()) max(0.0, input.fps) else 0.0
    val rttMs = if (input.rttMs.isFinite()) max(0.0, input.rttMs) else 0.0
    val deltaDrops = max(0, input.deltaDrops)
    val stallGapMs = if (input.stallGapMs.isFinite()) max(0.0, input.stallGapMs) else 0.0

    if ((!input.isIdleFrame && fps > 0.0 && fps < 22.0) || rttMs >= 180.0 || deltaDrops >= 3 || stallGapMs >= 300.0) {
        return DesktopHealthEval(
            tier = DesktopHealthTier.LAG,
            bars = 1,
            mood = DesktopHealthMood.WAIT,
            outline = false,
            waitDot = true,
            autoPop = true,
        )
    }

    if ((!input.isIdleFrame && fps > 0.0 && fps < 45.0) || rttMs >= 80.0 || deltaDrops >= 1) {
        return DesktopHealthEval(
            tier = DesktopHealthTier.JITTER,
            bars = 2,
            mood = DesktopHealthMood.THINK,
            outline = false,
            waitDot = false,
            autoPop = false,
        )
    }

    return DesktopHealthEval(
        tier = DesktopHealthTier.HEALTHY,
        bars = 3,
        mood = DesktopHealthMood.IDLE,
        outline = false,
        waitDot = false,
        autoPop = false,
    )
}

fun appendHealthSample(
    samples: List<DesktopHealthSample>,
    next: DesktopHealthSample,
    maxLen: Int = 30,
): List<DesktopHealthSample> {
    val limit = max(1, maxLen)
    val trimmed = if (samples.size >= limit) samples.takeLast(limit - 1) else samples
    return trimmed + next
}

fun summarizeHealthSamples(samples: List<DesktopHealthSample>): DesktopHealthSummary {
    if (samples.isEmpty()) return DesktopHealthSummary(0, 0, 0)
    var fpsSum = 0.0
    var fpsCount = 0
    var peakRtt = 0.0
    var totalDrops = 0
    for (s in samples) {
        if (s.fps > 0.0) {
            fpsSum += s.fps
            fpsCount += 1
        }
        if (s.rttMs > peakRtt) peakRtt = s.rttMs
        if (s.droppedFrames > 0) totalDrops += s.droppedFrames
    }
    val avgFps = if (fpsCount > 0) (fpsSum / fpsCount).roundToInt() else 0
    return DesktopHealthSummary(avgFps, peakRtt.roundToInt(), totalDrops)
}

private data class PebbleHealthCorner(
    val ax: Double,
    val ay: Double,
    val vx: Double,
    val vy: Double,
    val bx: Double,
    val by: Double,
)

private data class PebbleHealthEyeRect(
    val x: Double,
    val y: Double,
    val width: Double,
    val height: Double,
    val rx: Double,
    val cx: Double,
    val cy: Double,
    val lean: Double,
)

private data class PebbleHealthFrame(
    val corners: List<PebbleHealthCorner>,
    val bodyRotDeg: Double,
    val eyes: List<PebbleHealthEyeRect>,
)

private fun healthClamp(v: Double, lo: Double, hi: Double) = max(lo, min(hi, v))
private fun healthLerp(a: Double, b: Double, t: Double) = a + (b - a) * t
private fun healthSmoothstep(t: Double): Double {
    val x = healthClamp(t, 0.0, 1.0)
    return x * x * (3.0 - 2.0 * x)
}

private fun computePebbleHealthFrame(t: Double, mood: DesktopHealthMood): PebbleHealthFrame {
    val baseOutline = listOf(
        -33.5 to 34.2,
        -34.8 to -32.6,
        33.8 to -34.0,
        34.6 to 32.8,
    )
    val baseCorner = 0.41
    val baseTiltDeg = -8.2
    val baseSide = 1.0

    var tx = 0.0
    var ty = 0.0
    var rot = 0.0
    var sx = 1.0
    var sy = 1.0
    var lx = 0.0
    var ly = 0.0
    var eyeL = 1.0
    var eyeR = 1.0
    var eyeLDy = 0.0
    var eyeRDy = 0.0
    var eyeLeanExtra = 0.0
    var deformKind = 0
    var deformA = 0.0
    var deformB = 0.0

    when (mood) {
        DesktopHealthMood.IDLE -> Unit
        DesktopHealthMood.THINK -> {
            val ph = t * 1.15
            val sway = sin(ph)
            val lift = sin(ph * 0.7 + 0.8)
            tx = sway * 1.1
            ty = -0.9 + lift * 1.4
            rot = baseSide * (5.2 + sway * 3.2)
            sx = 1.0 - 0.035 * lift
            sy = 1.0 + 0.035 * lift
            lx = baseSide * (6.2 + sway * 1.6)
            ly = -6.0 + sin(ph * 1.3) * 0.8
            eyeL = 0.82
            eyeR = 0.94
            eyeLDy = -1.1
            eyeRDy = 0.7
            eyeLeanExtra = baseSide * -4.0
            deformKind = 1
            deformA = ph
            deformB = lift
        }
        DesktopHealthMood.READ -> {
            val lineDur = 1.35
            val u = (t % lineDur) / lineDur
            val lineIdx = floor(t / lineDur).toInt() % 3
            val scanX: Double
            val returnPulse: Double
            if (u < 0.76) {
                val p = u / 0.76
                scanX = healthLerp(-8.2, 8.2, p + 0.06 * sin(p * PI * 2.0))
                returnPulse = 0.0
            } else {
                val p = healthSmoothstep((u - 0.76) / 0.24)
                scanX = healthLerp(8.2, -8.2, p)
                returnPulse = sin(p * PI)
            }
            val eyeS = (1.0 - 0.55 * returnPulse) * 0.92
            tx = scanX * 0.14
            ty = 1.0 - returnPulse * 0.8
            rot = scanX * 0.36
            sx = 1.025
            sy = 0.975
            lx = scanX
            ly = -0.2 + lineIdx * 2.0
            eyeL = eyeS
            eyeR = eyeS
            eyeLeanExtra = scanX * 0.45
            deformKind = 2
        }
        DesktopHealthMood.WAIT -> {
            val cyc = 2.3
            val u = (t % cyc) / cyc
            var hop = 0.0
            var crouch = 0.0
            var tilt = 0.0
            var eyeOpen = 1.12
            if (u < 0.08) {
                crouch = sin((u / 0.08) * PI * 0.5)
            } else if (u < 0.24) {
                hop = sin(((u - 0.08) / 0.16) * PI)
            } else if (u < 0.38) {
                hop = sin(((u - 0.24) / 0.14) * PI) * 0.72
            } else if (u < 0.86) {
                val p = (u - 0.38) / 0.48
                val env = healthSmoothstep(p / 0.18) * (1.0 - healthSmoothstep((p - 0.82) / 0.18))
                tilt = baseSide * 9.0 * env
                eyeOpen = 1.16 + 0.04 * env
            }
            tx = tilt * 0.1
            ty = crouch * 1.8 - hop * 3.8
            rot = tilt + hop * baseSide * 3.2
            sx = 1.0 + crouch * 0.065 - hop * 0.045
            sy = 1.0 - crouch * 0.065 + hop * 0.045
            ly = -1.6 - hop * 1.5
            eyeL = eyeOpen
            eyeR = eyeOpen
            eyeLDy = -tilt * 0.08
            eyeRDy = tilt * 0.08
            eyeLeanExtra = -tilt * 0.3
            deformKind = 6
            deformA = tilt
        }
    }

    val verts = baseOutline.map { (x, y) ->
        var px = x * sx
        var py = y * sy
        when (deformKind) {
            1 -> {
                val top = healthClamp(-py / 45.0, 0.0, 1.0)
                px += sin(deformA + py * 0.05) * 1.3
                py -= top * (1.4 + 0.9 * deformB)
            }
            2 -> {
                val bot = healthClamp(py / 45.0, 0.0, 1.0)
                px *= 1.0 + 0.025 * bot
                py += bot * 1.0
            }
            6 -> {
                val top = healthClamp(-py / 45.0, 0.0, 1.0)
                px += deformA * 0.14 * top
            }
        }
        (50.0 + tx + px) to (50.0 + ty + py)
    }

    val n = verts.size
    val corners = List(n) { i ->
        val v = verts[i]
        val prev = verts[(i - 1 + n) % n]
        val next = verts[(i + 1) % n]
        PebbleHealthCorner(
            ax = v.first + (prev.first - v.first) * baseCorner,
            ay = v.second + (prev.second - v.second) * baseCorner,
            vx = v.first,
            vy = v.second,
            bx = v.first + (next.first - v.first) * baseCorner,
            by = v.second + (next.second - v.second) * baseCorner,
        )
    }

    val blinkPeriod = 4.2
    val bp = (t % blinkPeriod) / blinkPeriod
    val blink = if (mood != DesktopHealthMood.IDLE && t > 0.0 && bp > 0.965) {
        max(0.12, abs(cos(((bp - 0.965) / 0.035) * PI)))
    } else {
        1.0
    }

    val w = 5.0
    val baseH = 9.5
    val hL = baseH * healthClamp(blink * eyeL, 0.12, 1.25)
    val hR = baseH * healthClamp(blink * eyeR, 0.12, 1.25)
    val gap = 19.0
    val lean = -baseSide * 14.0 + eyeLeanExtra
    val ex = 50.0 + tx + lx
    val ey = 47.0 + ty + ly

    fun mkEye(cx: Double, cy: Double, h: Double) = PebbleHealthEyeRect(
        x = cx - w,
        y = cy - h,
        width = w * 2.0,
        height = h * 2.0,
        rx = min(w, h),
        cx = cx,
        cy = cy,
        lean = lean,
    )

    return PebbleHealthFrame(
        corners = corners,
        bodyRotDeg = baseTiltDeg + rot,
        eyes = listOf(
            mkEye(ex - gap / 2.0, ey + eyeLDy, hL),
            mkEye(ex + gap / 2.0, ey + eyeRDy, hR),
        ),
    )
}

@Composable
private fun PebbleHealthMascotCanvas(
    mood: DesktopHealthMood,
    fillColor: Color,
    eyeInk: Color,
    surfaceColor: Color,
    warnColor: Color,
    outline: Boolean,
    waitDot: Boolean,
    size: Dp,
    reducedMotion: Boolean,
) {
    var animSeconds by remember { mutableDoubleStateOf(0.0) }
    val bodyPath = remember { Path() }
    val dashEffect = remember { PathEffect.dashPathEffect(floatArrayOf(6f, 4f), 0f) }

    LaunchedEffect(mood, reducedMotion) {
        if (mood == DesktopHealthMood.IDLE || reducedMotion) {
            animSeconds = 0.0
            return@LaunchedEffect
        }
        var startNanos = 0L
        var lastTickNanos = 0L
        val minFrameIntervalNanos = 41_666_666L // Cap mascot animation to 24fps (matching Apple)
        while (true) {
            withFrameNanos { frameNanos ->
                if (startNanos == 0L) {
                    startNanos = frameNanos
                    lastTickNanos = frameNanos
                    animSeconds = 0.0
                } else if (frameNanos - lastTickNanos >= minFrameIntervalNanos) {
                    lastTickNanos = frameNanos
                    animSeconds = ((frameNanos - startNanos) / 1_000_000_000.0) % 600.0
                }
            }
        }
    }

    Box(modifier = Modifier.size(size)) {
        Canvas(modifier = Modifier.fillMaxSize()) {
            val frame = computePebbleHealthFrame(animSeconds, mood)
            val sx = this.size.width / 100f
            val sy = this.size.height / 100f
            val center = Offset(this.size.width * 0.5f, this.size.height * 0.5f)

            bodyPath.rewind()
            frame.corners.forEachIndexed { idx, c ->
                val ax = (c.ax * sx).toFloat()
                val ay = (c.ay * sy).toFloat()
                val vx = (c.vx * sx).toFloat()
                val vy = (c.vy * sy).toFloat()
                val bx = (c.bx * sx).toFloat()
                val by = (c.by * sy).toFloat()
                if (idx == 0) bodyPath.moveTo(ax, ay) else bodyPath.lineTo(ax, ay)
                bodyPath.quadraticTo(vx, vy, bx, by)
            }
            bodyPath.close()

            rotate(degrees = frame.bodyRotDeg.toFloat(), pivot = center) {
                if (outline) {
                    drawPath(path = bodyPath, color = fillColor.copy(alpha = 0.14f))
                    drawPath(
                        path = bodyPath,
                        color = fillColor.copy(alpha = 0.86f),
                        style = Stroke(
                            width = max(2.2f, this.size.minDimension * 0.08f),
                            cap = StrokeCap.Round,
                            pathEffect = dashEffect,
                        ),
                    )
                } else {
                    drawPath(path = bodyPath, color = fillColor)
                }

                val eyeColor = if (outline) eyeInk.copy(alpha = 0.84f) else Color.Black.copy(alpha = 0.84f)
                frame.eyes.forEach { eye ->
                    val eCenter = Offset((eye.cx * sx).toFloat(), (eye.cy * sy).toFloat())
                    rotate(degrees = eye.lean.toFloat(), pivot = eCenter) {
                        drawRoundRect(
                            color = eyeColor,
                            topLeft = Offset((eye.x * sx).toFloat(), (eye.y * sy).toFloat()),
                            size = Size((eye.width * sx).toFloat(), (eye.height * sy).toFloat()),
                            cornerRadius = CornerRadius(
                                (eye.rx * min(sx, sy)).toFloat(),
                                (eye.rx * min(sx, sy)).toFloat(),
                            ),
                        )
                    }
                }
            }
        }

        if (waitDot) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .size(6.dp)
                    .clip(CircleShape)
                    .background(warnColor)
                    .border(1.dp, surfaceColor, CircleShape),
            )
        }
    }
}

@Composable
fun PebbleDesktopHealthDock(
    edgeSide: PebbleStageEdgeSide,
    colors: PebbleStageChromeColors,
    metricsProvider: () -> PebbleDesktopHealthMetrics,
    onOpenControlCenter: () -> Unit,
    modifier: Modifier = Modifier,
    onLowerQuality: (() -> Unit)? = null,
    onRefreshStream: (() -> Unit)? = null,
    viewportWidthPx: Float = 1080f,
    isZoomed: Boolean = false,
    onResetZoom: (() -> Unit)? = null,
    onEdgeSideChange: ((PebbleStageEdgeSide) -> Unit)? = null,
    onLongPressPill: (() -> Unit)? = null,
) {
    val reducedMotion = rememberPebbleReducedMotion()
    val isEnd = edgeSide == PebbleStageEdgeSide.END

    var metrics by remember { mutableStateOf(PebbleDesktopHealthMetrics(connectionState = "connecting")) }
    var healthEval by remember {
        mutableStateOf(
            DesktopHealthEval(
                tier = DesktopHealthTier.RECONNECTING,
                bars = 0,
                mood = DesktopHealthMood.READ,
                outline = true,
                waitDot = false,
                autoPop = false,
            ),
        )
    }
    var samples by remember { mutableStateOf<List<DesktopHealthSample>>(emptyList()) }
    var isPopoverOpen by remember { mutableStateOf(false) }
    var dismissedTier by remember { mutableStateOf<DesktopHealthTier?>(null) }

    // Non-state rolling buffer so 1Hz telemetry polling causes zero Compose recompositions
    // while the stream is healthy and the diagnostics popover is closed.
    val sampleBuffer = remember { ArrayDeque<DesktopHealthSample>(30) }
    val latestMetricsBox = remember { arrayOf(PebbleDesktopHealthMetrics(connectionState = "connecting")) }
    val lastTotalDropsBox = remember { arrayOf<Int?>(null) }

    LaunchedEffect(isPopoverOpen) {
        if (isPopoverOpen) {
            metrics = latestMetricsBox[0]
            samples = sampleBuffer.toList()
        }
    }

    LaunchedEffect(Unit) {
        while (true) {
            // Wait for an active UI frame so polling automatically pauses when backgrounded.
            withFrameNanos { }

            val next = metricsProvider()
            val deltaDrops = lastTotalDropsBox[0]?.let { max(0, next.totalDroppedFrames - it) } ?: 0
            lastTotalDropsBox[0] = next.totalDroppedFrames

            val evaluated = evaluateDesktopHealth(
                DesktopHealthInput(
                    connectionState = next.connectionState,
                    fps = next.fps,
                    rttMs = next.rttMs,
                    deltaDrops = deltaDrops,
                    stallGapMs = next.stallGapMs,
                    isIdleFrame = next.isIdleFrame,
                ),
            )
            latestMetricsBox[0] = next
            if (sampleBuffer.size >= 30) {
                sampleBuffer.removeFirst()
            }
            sampleBuffer.addLast(
                DesktopHealthSample(
                    tsMs = System.currentTimeMillis(),
                    fps = next.fps,
                    rttMs = next.rttMs,
                    droppedFrames = deltaDrops,
                    bitrateKbps = next.bitrateKbps,
                ),
            )

            val evalChanged = evaluated != healthEval
            if (evalChanged) {
                healthEval = evaluated
            }
            if (!evaluated.autoPop && dismissedTier != null) {
                dismissedTier = null
            }
            val wantsLiveMetrics = isPopoverOpen || (evaluated.autoPop && dismissedTier != evaluated.tier) || evalChanged
            if (wantsLiveMetrics) {
                metrics = next
                if (isPopoverOpen) {
                    samples = sampleBuffer.toList()
                }
            }
            delay(1000L)
        }
    }

    val tierColor = when (healthEval.tier) {
        DesktopHealthTier.HEALTHY -> colors.accent
        DesktopHealthTier.JITTER -> colors.warn
        DesktopHealthTier.LAG -> colors.danger
        DesktopHealthTier.RECONNECTING -> colors.warn
    }

    val statusTitle = when (healthEval.tier) {
        DesktopHealthTier.HEALTHY -> "Smooth"
        DesktopHealthTier.JITTER -> "Slight jitter"
        DesktopHealthTier.LAG -> "Connection lag"
        DesktopHealthTier.RECONNECTING -> "Reconnecting"
    }

    val compactMetrics = buildString {
        append(if (metrics.fps > 0.0) "${metrics.fps.roundToInt()} fps" else "-- fps")
        append(" · ")
        append(if (metrics.rttMs > 0.0) "${metrics.rttMs.roundToInt()} ms" else "-- ms")
    }

    val shouldShowAutoCapsule = healthEval.autoPop && dismissedTier != healthEval.tier && !isPopoverOpen

    Row(
        modifier = modifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (isEnd) {
            if (isPopoverOpen) {
                PebbleHealthDiagnosticsCard(
                    metrics = metrics,
                    healthEval = healthEval,
                    samples = samples,
                    colors = colors,
                    tierColor = tierColor,
                    statusTitle = statusTitle,
                    reducedMotion = reducedMotion,
                    onClose = { isPopoverOpen = false },
                    onLowerQuality = onLowerQuality,
                    onRefreshStream = onRefreshStream,
                    onOpenControlCenter = {
                        isPopoverOpen = false
                        onOpenControlCenter()
                    },
                )
            } else if (shouldShowAutoCapsule) {
                PebbleHealthAlertCapsule(
                    healthEval = healthEval,
                    colors = colors,
                    tierColor = tierColor,
                    statusTitle = statusTitle,
                    compactMetrics = compactMetrics,
                    reducedMotion = reducedMotion,
                    onPrimaryAction = {
                        if (healthEval.tier == DesktopHealthTier.RECONNECTING && onRefreshStream != null) {
                            onRefreshStream()
                        } else {
                            isPopoverOpen = true
                        }
                    },
                    onDismiss = { dismissedTier = healthEval.tier },
                )
            }
            PebbleHealthEdgeAnchor(
                isEnd = true,
                edgeSide = edgeSide,
                viewportWidthPx = viewportWidthPx,
                isZoomed = isZoomed,
                healthEval = healthEval,
                colors = colors,
                tierColor = tierColor,
                description = "$statusTitle, $compactMetrics",
                reducedMotion = reducedMotion,
                onTap = {
                    isPopoverOpen = false
                    onOpenControlCenter()
                },
                onDoubleTap = if (isZoomed && onResetZoom != null) {
                    { onResetZoom() }
                } else {
                    null
                },
                onLongPress = if (onLongPressPill != null) {
                    {
                        isPopoverOpen = false
                        onLongPressPill()
                    }
                } else {
                    null
                },
                onEdgeSideChange = onEdgeSideChange,
                onSwipeInward = {
                    isPopoverOpen = false
                    onOpenControlCenter()
                },
            )
        } else {
            PebbleHealthEdgeAnchor(
                isEnd = false,
                edgeSide = edgeSide,
                viewportWidthPx = viewportWidthPx,
                isZoomed = isZoomed,
                healthEval = healthEval,
                colors = colors,
                tierColor = tierColor,
                description = "$statusTitle, $compactMetrics",
                reducedMotion = reducedMotion,
                onTap = {
                    isPopoverOpen = false
                    onOpenControlCenter()
                },
                onDoubleTap = if (isZoomed && onResetZoom != null) {
                    { onResetZoom() }
                } else {
                    null
                },
                onLongPress = if (onLongPressPill != null) {
                    {
                        isPopoverOpen = false
                        onLongPressPill()
                    }
                } else {
                    null
                },
                onEdgeSideChange = onEdgeSideChange,
                onSwipeInward = {
                    isPopoverOpen = false
                    onOpenControlCenter()
                },
            )
            if (isPopoverOpen) {
                PebbleHealthDiagnosticsCard(
                    metrics = metrics,
                    healthEval = healthEval,
                    samples = samples,
                    colors = colors,
                    tierColor = tierColor,
                    statusTitle = statusTitle,
                    reducedMotion = reducedMotion,
                    onClose = { isPopoverOpen = false },
                    onLowerQuality = onLowerQuality,
                    onRefreshStream = onRefreshStream,
                    onOpenControlCenter = {
                        isPopoverOpen = false
                        onOpenControlCenter()
                    },
                )
            } else if (shouldShowAutoCapsule) {
                PebbleHealthAlertCapsule(
                    healthEval = healthEval,
                    colors = colors,
                    tierColor = tierColor,
                    statusTitle = statusTitle,
                    compactMetrics = compactMetrics,
                    reducedMotion = reducedMotion,
                    onPrimaryAction = {
                        if (healthEval.tier == DesktopHealthTier.RECONNECTING && onRefreshStream != null) {
                            onRefreshStream()
                        } else {
                            isPopoverOpen = true
                        }
                    },
                    onDismiss = { dismissedTier = healthEval.tier },
                )
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun PebbleHealthEdgeAnchor(
    isEnd: Boolean,
    edgeSide: PebbleStageEdgeSide,
    viewportWidthPx: Float,
    isZoomed: Boolean,
    healthEval: DesktopHealthEval,
    colors: PebbleStageChromeColors,
    tierColor: Color,
    description: String,
    reducedMotion: Boolean,
    onTap: () -> Unit,
    onDoubleTap: (() -> Unit)?,
    onLongPress: (() -> Unit)?,
    onEdgeSideChange: ((PebbleStageEdgeSide) -> Unit)?,
    onSwipeInward: () -> Unit,
) {
    val barHeights = listOf(12.dp, 10.dp, 8.dp)
    val barShape = if (isEnd) {
        RoundedCornerShape(topStart = 2.dp, bottomStart = 2.dp)
    } else {
        RoundedCornerShape(topEnd = 2.dp, bottomEnd = 2.dp)
    }

    Box(
        modifier = Modifier
            .width(48.dp)
            .height(96.dp)
            .semantics {
                contentDescription = description
                role = Role.Button
            }
            .combinedClickable(
                interactionSource = remember { MutableInteractionSource() },
                indication = null,
                onClick = onTap,
                onDoubleClick = onDoubleTap,
                onLongClick = onLongPress,
            )
            .pointerInput(isEnd, viewportWidthPx) {
                var dragAccum = 0f
                detectHorizontalDragGestures(
                    onDragStart = { dragAccum = 0f },
                    onDragEnd = {
                        val snapped = resolvePebbleEdgeSideByDrag(edgeSide, dragAccum, viewportWidthPx)
                        if (snapped != edgeSide && onEdgeSideChange != null) {
                            onEdgeSideChange(snapped)
                        } else {
                            val inward = if (isEnd) -dragAccum else dragAccum
                            if (inward > 24f) {
                                onSwipeInward()
                            }
                        }
                        dragAccum = 0f
                    },
                    onHorizontalDrag = { _, dragAmount ->
                        dragAccum += dragAmount
                    },
                )
            },
        contentAlignment = if (isEnd) Alignment.CenterEnd else Alignment.CenterStart,
    ) {
        Column(
            horizontalAlignment = if (isEnd) Alignment.End else Alignment.Start,
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Box(modifier = Modifier.padding(end = if (isEnd) 2.dp else 0.dp, start = if (isEnd) 0.dp else 2.dp)) {
                PebbleHealthMascotCanvas(
                    mood = healthEval.mood,
                    fillColor = if (healthEval.tier == DesktopHealthTier.HEALTHY) colors.accent else tierColor,
                    eyeInk = colors.ink,
                    surfaceColor = colors.surface,
                    warnColor = colors.warn,
                    outline = healthEval.outline,
                    waitDot = healthEval.waitDot,
                    size = 22.dp,
                    reducedMotion = reducedMotion,
                )
            }
            Column(
                horizontalAlignment = if (isEnd) Alignment.End else Alignment.Start,
                verticalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                barHeights.forEachIndexed { idx, h ->
                    val active = idx < healthEval.bars
                    Box(
                        modifier = Modifier
                            .width(3.dp)
                            .height(h)
                            .clip(barShape)
                            .background(if (active) tierColor else colors.ink.copy(alpha = 0.18f)),
                    )
                }
            }
        }
    }
}

@Composable
private fun PebbleHealthAlertCapsule(
    healthEval: DesktopHealthEval,
    colors: PebbleStageChromeColors,
    tierColor: Color,
    statusTitle: String,
    compactMetrics: String,
    reducedMotion: Boolean,
    onPrimaryAction: () -> Unit,
    onDismiss: () -> Unit,
) {
    Row(
        modifier = Modifier
            .heightIn(min = 48.dp)
            .clip(CircleShape)
            .background(colors.surface)
            .padding(start = 12.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        PebbleHealthMascotCanvas(
            mood = healthEval.mood,
            fillColor = tierColor,
            eyeInk = colors.ink,
            surfaceColor = colors.surface,
            warnColor = colors.warn,
            outline = healthEval.outline,
            waitDot = healthEval.waitDot,
            size = 20.dp,
            reducedMotion = reducedMotion,
        )
        Column(verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Text(
                text = statusTitle,
                color = colors.ink,
                fontSize = 12.sp, // nativecheck:allow
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
            )
            Text(
                text = compactMetrics,
                color = colors.ink.copy(alpha = 0.68f),
                fontSize = 11.sp, // nativecheck:allow
                fontFamily = FontFamily.Monospace,
                maxLines = 1,
            )
        }
        Box(
            modifier = Modifier
                .heightIn(min = 48.dp)
                .clip(CircleShape)
                .clickable(onClick = onPrimaryAction)
                .padding(horizontal = 8.dp),
            contentAlignment = Alignment.Center,
        ) {
            Box(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(if (healthEval.tier == DesktopHealthTier.RECONNECTING) tierColor else colors.ink.copy(alpha = 0.12f))
                    .padding(horizontal = 10.dp, vertical = 5.dp),
            ) {
                Text(
                    text = if (healthEval.tier == DesktopHealthTier.RECONNECTING) "Retry" else "Inspect",
                    color = if (healthEval.tier == DesktopHealthTier.RECONNECTING) colors.surface else colors.ink,
                    fontSize = 11.sp, // nativecheck:allow
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
        Box(
            modifier = Modifier
                .size(48.dp)
                .clip(CircleShape)
                .semantics {
                    contentDescription = "Dismiss alert"
                    role = Role.Button
                }
                .clickable(onClick = onDismiss),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                text = "×",
                color = colors.ink.copy(alpha = 0.68f),
                fontSize = 16.sp, // nativecheck:allow
                fontWeight = FontWeight.Medium,
            )
        }
    }
}

@Composable
private fun PebbleHealthDiagnosticsCard(
    metrics: PebbleDesktopHealthMetrics,
    healthEval: DesktopHealthEval,
    samples: List<DesktopHealthSample>,
    colors: PebbleStageChromeColors,
    tierColor: Color,
    statusTitle: String,
    reducedMotion: Boolean,
    onClose: () -> Unit,
    onLowerQuality: (() -> Unit)?,
    onRefreshStream: (() -> Unit)?,
    onOpenControlCenter: () -> Unit,
) {
    val summary = summarizeHealthSamples(samples)
    val bitrateText = when {
        metrics.bitrateKbps >= 1000.0 -> String.format(Locale.US, "%.1fM", metrics.bitrateKbps / 1000.0)
        metrics.bitrateKbps > 0.0 -> "${metrics.bitrateKbps.roundToInt()}k"
        else -> "--"
    }
    val causeText = when (healthEval.tier) {
        DesktopHealthTier.RECONNECTING -> "Stream interrupted — trying to restore the session."
        DesktopHealthTier.LAG -> when {
            metrics.rttMs >= 180.0 -> "High network latency (${metrics.rttMs.roundToInt()} ms)."
            metrics.fps > 0.0 && metrics.fps < 22.0 -> "Frame rate dropped to ${metrics.fps.roundToInt()} fps."
            else -> "Recent packet loss or frame stalls detected."
        }
        DesktopHealthTier.JITTER -> if (metrics.rttMs >= 80.0) {
            "Network latency fluctuating around ${metrics.rttMs.roundToInt()} ms."
        } else {
            "Minor frame pacing variance detected."
        }
        DesktopHealthTier.HEALTHY -> {
            val prefix = if (metrics.codecLabel.isNotBlank()) "${metrics.codecLabel} · " else ""
            "${prefix}Connection is steady with low latency."
        }
    }

    val cardShape = RoundedCornerShape(16.dp)
    Column(
        modifier = Modifier
            .widthIn(min = 248.dp, max = 276.dp)
            .clip(cardShape)
            .background(colors.surface)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            PebbleHealthMascotCanvas(
                mood = healthEval.mood,
                fillColor = if (healthEval.tier == DesktopHealthTier.HEALTHY) colors.accent else tierColor,
                eyeInk = colors.ink,
                surfaceColor = colors.surface,
                warnColor = colors.warn,
                outline = healthEval.outline,
                waitDot = healthEval.waitDot,
                size = 22.dp,
                reducedMotion = reducedMotion,
            )
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = statusTitle,
                    color = colors.ink,
                    fontSize = 14.sp, // nativecheck:allow
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = metrics.codecLabel.ifBlank { "Live telemetry" },
                    color = colors.ink.copy(alpha = 0.58f),
                    fontSize = 11.sp, // nativecheck:allow
                    maxLines = 1,
                )
            }
            Box(
                modifier = Modifier
                    .size(48.dp)
                    .clip(CircleShape)
                    .semantics {
                        contentDescription = "Close diagnostics"
                        role = Role.Button
                    }
                    .clickable(onClick = onClose),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = "×",
                    color = colors.ink.copy(alpha = 0.68f),
                    fontSize = 18.sp, // nativecheck:allow
                    fontWeight = FontWeight.Medium,
                )
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            PebbleHealthMetricCol(
                label = "FPS",
                value = if (metrics.fps > 0.0) "${metrics.fps.roundToInt()}" else "--",
                valueColor = tierColor,
                inkColor = colors.ink,
            )
            PebbleHealthMetricCol(
                label = "Latency",
                value = if (metrics.rttMs > 0.0) "${metrics.rttMs.roundToInt()}ms" else "--",
                valueColor = colors.ink,
                inkColor = colors.ink,
            )
            PebbleHealthMetricCol(
                label = "Bitrate",
                value = bitrateText,
                valueColor = colors.ink,
                inkColor = colors.ink,
            )
            PebbleHealthMetricCol(
                label = "30s Drops",
                value = "${summary.totalDrops}",
                valueColor = if (summary.totalDrops > 0) colors.warn else colors.ink,
                inkColor = colors.ink,
            )
        }

        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    text = "30s FPS trend",
                    color = colors.ink.copy(alpha = 0.55f),
                    fontSize = 10.sp, // nativecheck:allow
                )
                Text(
                    text = "Avg ${summary.avgFps} fps · Peak ${summary.peakRttMs} ms",
                    color = colors.ink.copy(alpha = 0.55f),
                    fontSize = 10.sp, // nativecheck:allow
                    fontFamily = FontFamily.Monospace,
                )
            }
            val linePath = remember { Path() }
            val fillPath = remember { Path() }
            Canvas(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(36.dp),
            ) {
                if (samples.size < 2) {
                    drawLine(
                        color = colors.ink.copy(alpha = 0.18f),
                        start = Offset(0f, size.height * 0.5f),
                        end = Offset(size.width, size.height * 0.5f),
                        strokeWidth = 2f,
                    )
                    return@Canvas
                }
                val maxFps = max(60.0, samples.maxOf { it.fps })
                val stepX = size.width / (samples.size - 1).coerceAtLeast(1)
                linePath.rewind()
                fillPath.rewind()
                samples.forEachIndexed { idx, s ->
                    val x = idx * stepX
                    val ratio = healthClamp(s.fps / maxFps, 0.0, 1.0)
                    val y = size.height - (ratio * (size.height - 4f)).toFloat() - 2f
                    if (idx == 0) {
                        linePath.moveTo(x, y)
                        fillPath.moveTo(x, size.height)
                        fillPath.lineTo(x, y)
                    } else {
                        linePath.lineTo(x, y)
                        fillPath.lineTo(x, y)
                    }
                }
                fillPath.lineTo(size.width, size.height)
                fillPath.close()
                drawPath(fillPath, color = tierColor.copy(alpha = 0.16f))
                drawPath(
                    linePath,
                    color = tierColor,
                    style = Stroke(width = 3f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                )
            }
        }

        Text(
            text = causeText,
            color = colors.ink.copy(alpha = 0.76f),
            fontSize = 12.sp, // nativecheck:allow
        )

        if ((!metrics.isLowQuality && onLowerQuality != null) || onRefreshStream != null) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (!metrics.isLowQuality && onLowerQuality != null) {
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .background(colors.ink.copy(alpha = 0.10f))
                            .clickable(onClick = onLowerQuality),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = "Lower quality",
                            color = colors.ink,
                            fontSize = 12.sp, // nativecheck:allow
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
                if (onRefreshStream != null) {
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(10.dp))
                            .background(tierColor)
                            .clickable(onClick = onRefreshStream),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = if (healthEval.tier == DesktopHealthTier.RECONNECTING) "Reconnect" else "Refresh",
                            color = colors.surface,
                            fontSize = 12.sp, // nativecheck:allow
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
        }

        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .clickable(onClick = onOpenControlCenter)
                .padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = "Open Control Center",
                color = colors.accent,
                fontSize = 12.sp, // nativecheck:allow
                fontWeight = FontWeight.Medium,
            )
            Text(
                text = "→",
                color = colors.accent,
                fontSize = 13.sp, // nativecheck:allow
                fontWeight = FontWeight.SemiBold,
            )
        }
    }
}

@Composable
private fun PebbleHealthMetricCol(
    label: String,
    value: String,
    valueColor: Color,
    inkColor: Color,
) {
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(
            text = label,
            color = inkColor.copy(alpha = 0.55f),
            fontSize = 10.sp, // nativecheck:allow
            maxLines = 1,
        )
        Text(
            text = value,
            color = valueColor,
            fontSize = 13.sp, // nativecheck:allow
            fontFamily = FontFamily.Monospace,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
        )
    }
}
