// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleStageChromeLayout.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectVerticalDragGestures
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.Locale

enum class PebbleStageEdgeSide {
    START,
    END,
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
 * Unified Scheme B1 remote desktop HUD chrome shared across Pebble Android apps.
 *
 * Layout invariants (matching Apple PebbleStageChromeLayout):
 * - Zero persistent top bar and zero persistent bottom dock on the remote desktop stage.
 * - Idle handle: a 3dp × 46dp flush edge sliver hugging the docked edge (END or START)
 *   inside a generous 28dp × 104dp invisible touch/swipe target.
 * - Contextual on-stage overlays only: topBanner (View-Only / Taken-Over), Zoom-Reset pill
 *   (only when zoomed), and keyboardOverlay (only when keyboard accessory bar is active).
 * - Control Center Drawer: 296dp floating side panel on wide viewports (>= 540dp),
 *   or bottom sheet card with grabber handle on compact viewports (< 540dp).
 */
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
    topBanner: @Composable BoxScope.() -> Unit = {},
    keyboardOverlay: @Composable BoxScope.() -> Unit = {},
    drawerContent: @Composable ColumnScope.(isCompact: Boolean) -> Unit,
) {
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        val isCompact = maxWidth < 540.dp
        val reducedMotion = rememberPebbleReducedMotion()
        val isEnd = edgeSide == PebbleStageEdgeSide.END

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
                .padding(horizontal = 12.dp, vertical = 10.dp)
                .fillMaxWidth(),
            contentAlignment = Alignment.Center,
        ) {
            topBanner()
        }

        // 2. Contextual Zoom-Reset pill (only when zoomed)
        AnimatedVisibility(
            visible = isZoomed,
            enter = fadeIn(PebbleMotion.viewTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier
                .align(if (isEnd) Alignment.TopStart else Alignment.TopEnd)
                .statusBarsPadding()
                .padding(horizontal = 12.dp, vertical = 10.dp),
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

        // 4. Ultra-stealth 3dp flush edge sliver (hidden while drawer is open)
        AnimatedVisibility(
            visible = !isDrawerOpen,
            enter = fadeIn(PebbleMotion.fastTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier.align(if (isEnd) Alignment.CenterEnd else Alignment.CenterStart),
        ) {
            val sliverShape = if (isEnd) {
                RoundedCornerShape(topStart = 3.dp, bottomStart = 3.dp)
            } else {
                RoundedCornerShape(topEnd = 3.dp, bottomEnd = 3.dp)
            }
            Box(
                modifier = Modifier
                    .width(48.dp)
                    .height(104.dp)
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = { onDrawerOpenChange(true) },
                    )
                    .pointerInput(isEnd) {
                        var dragAccum = 0f
                        detectHorizontalDragGestures(
                            onDragStart = { dragAccum = 0f },
                            onHorizontalDrag = { _, dragAmount ->
                                dragAccum += dragAmount
                                val inward = if (isEnd) -dragAccum else dragAccum
                                if (inward > 24f) {
                                    dragAccum = 0f
                                    onDrawerOpenChange(true)
                                }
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

        // 5. Scrim backdrop when drawer is open
        AnimatedVisibility(
            visible = isDrawerOpen,
            enter = fadeIn(PebbleMotion.fastTween(reducedMotion)),
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)),
            modifier = Modifier.fillMaxSize(),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = if (isCompact) 0.38f else 0.24f))
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = { onDrawerOpenChange(false) },
                    ),
            )
        }

        // 6. Control Center Drawer (Wide: floating side panel; Compact: bottom sheet)
        if (isCompact) {
            AnimatedVisibility(
                visible = isDrawerOpen,
                enter = fadeIn(PebbleMotion.viewTween(reducedMotion)) +
                    slideInVertically(PebbleMotion.panelTween(reducedMotion)) { it / 2 },
                exit = fadeOut(PebbleMotion.fastTween(reducedMotion)) +
                    slideOutVertically(PebbleMotion.panelTween(reducedMotion)) { it / 2 },
                modifier = Modifier.align(Alignment.BottomCenter),
            ) {
                val sheetShape = RoundedCornerShape(topStart = 22.dp, topEnd = 22.dp)
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = maxHeight * 0.78f)
                        .clip(sheetShape)
                        .background(colors.surface)
                        .border(0.75.dp, colors.border, sheetShape)
                        .navigationBarsPadding()
                        .pointerInput(Unit) {
                            var dragY = 0f
                            detectVerticalDragGestures(
                                onDragStart = { dragY = 0f },
                                onVerticalDrag = { _, dy ->
                                    dragY += dy
                                    if (dragY > 56f) {
                                        dragY = 0f
                                        onDrawerOpenChange(false)
                                    }
                                },
                            )
                        },
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box(
                        modifier = Modifier
                            .padding(top = 10.dp, bottom = 6.dp)
                            .width(36.dp)
                            .height(4.dp)
                            .clip(CircleShape)
                            .background(colors.ink.copy(alpha = 0.28f)),
                    )
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .verticalScroll(rememberScrollState())
                            .padding(horizontal = 14.dp, vertical = 8.dp),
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
                val panelShape = RoundedCornerShape(18.dp)
                Column(
                    modifier = Modifier
                        .width(296.dp)
                        .heightIn(max = maxHeight - 24.dp)
                        .clip(panelShape)
                        .background(colors.surface)
                        .border(0.75.dp, colors.border, panelShape)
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
            .heightIn(min = 60.dp)
            .clip(tileShape)
            .background(bg)
            .border(0.75.dp, borderColor, tileShape)
            .clickable(onClick = onClick)
            .padding(10.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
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
