// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleStageChromeLayout.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.Locale

data class PebbleStageChromeColors(
    val surface: Color,
    val border: Color,
    val ink: Color,
    val accent: Color,
)

/**
 * Unified fullscreen remote desktop HUD chrome shared across Pebble Android apps.
 *
 * Layout invariants (matching Apple PebbleStageChromeLayout):
 * - Top floating 3-slot bar: 48dp leading circular button, centered status/target pill,
 *   trailing Zoom-Reset pill when zoomed or 48dp circular Hide/Show Controls toggle.
 * - Bottom floating pill: ALWAYS centered horizontally with 48dp Material 3 touch targets.
 */
@Composable
fun PebbleStageChromeLayout(
    isZoomed: Boolean,
    zoomScale: Float,
    onResetZoom: () -> Unit,
    isControlsCollapsed: Boolean,
    onToggleControlsCollapsed: () -> Unit,
    colors: PebbleStageChromeColors,
    modifier: Modifier = Modifier,
    hideBottomBar: Boolean = false,
    collapseIcon: @Composable (collapsed: Boolean) -> Unit,
    topLeading: @Composable (isCompact: Boolean) -> Unit,
    topCenter: @Composable (isCompact: Boolean) -> Unit,
    topBanner: @Composable BoxScope.() -> Unit = {},
    keyboardOverlay: @Composable BoxScope.() -> Unit = {},
    bottomControls: @Composable RowScope.(isCompact: Boolean) -> Unit,
) {
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        val isCompact = maxWidth < 540.dp
        val reducedMotion = rememberPebbleReducedMotion()

        // Top 3-slot bar
        Column(
            modifier = Modifier
                .align(Alignment.TopCenter)
                .statusBarsPadding()
                .padding(horizontal = 12.dp, vertical = 10.dp)
                .fillMaxWidth(),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                topLeading(isCompact)

                Box(
                    modifier = Modifier
                        .weight(1f, fill = false)
                        .padding(horizontal = 8.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    topCenter(isCompact)
                }

                if (isZoomed) {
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
                } else {
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(colors.surface)
                            .border(0.75.dp, colors.border, CircleShape)
                            .clickable(onClick = onToggleControlsCollapsed),
                        contentAlignment = Alignment.Center,
                    ) {
                        collapseIcon(isControlsCollapsed)
                    }
                }
            }

            Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                topBanner()
            }
        }

        // Keyboard / secondary overlay slot (native Compose AnimatedVisibility)
        AnimatedVisibility(
            visible = !isControlsCollapsed,
            enter = fadeIn(PebbleMotion.viewTween(reducedMotion)) +
                slideInVertically(PebbleMotion.panelTween(reducedMotion)) { it / 3 },
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)) +
                slideOutVertically(PebbleMotion.panelTween(reducedMotion)) { it / 3 },
            modifier = Modifier.fillMaxSize(),
        ) {
            Box(modifier = Modifier.fillMaxSize()) {
                keyboardOverlay()
            }
        }

        // Bottom centered Material 3 floating pill (48dp touch targets)
        AnimatedVisibility(
            visible = !isControlsCollapsed && !hideBottomBar,
            enter = fadeIn(PebbleMotion.viewTween(reducedMotion)) +
                slideInVertically(PebbleMotion.panelTween(reducedMotion)) { it / 2 },
            exit = fadeOut(PebbleMotion.fastTween(reducedMotion)) +
                slideOutVertically(PebbleMotion.panelTween(reducedMotion)) { it / 2 },
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .navigationBarsPadding()
                .padding(horizontal = 14.dp, vertical = 12.dp),
        ) {
            Row(
                modifier = Modifier
                    .animateContentSize(animationSpec = PebbleMotion.panelTween(reducedMotion))
                    .clip(CircleShape)
                    .background(colors.surface)
                    .border(0.75.dp, colors.border, CircleShape)
                    .padding(horizontal = 6.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                bottomControls(isCompact)
            }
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
