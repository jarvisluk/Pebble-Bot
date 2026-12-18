// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleConnectProgress.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

enum class PebbleConnectPhase(val progress: Float, val percentText: String) {
    Handshake(0.34f, "34%"),
    Decoding(0.78f, "78%"),
    Ready(1.0f, "100%");

    companion object {
        /**
         * Canonical phase mapping for Remote Desktop session state.
         * Reconnecting ALWAYS maps to [Handshake] (34%), never [Decoding] (78%).
         */
        fun forSessionState(
            isStreaming: Boolean,
            isWaitingFirstFrame: Boolean,
            isReconnecting: Boolean,
        ): PebbleConnectPhase = when {
            isStreaming -> Ready
            isWaitingFirstFrame && !isReconnecting -> Decoding
            else -> Handshake
        }
    }
}

/**
 * Unified 3-node continuous Remote Desktop connection progress bar for dark `--stage` canvases.
 */
@Composable
fun PebbleConnectProgress(
    phase: PebbleConnectPhase,
    label: String,
    modifier: Modifier = Modifier,
    accentColor: Color = Color(red = 0.353f, green = 0.557f, blue = 0.784f),
    inkColor: Color = Color(red = 0.953f, green = 0.945f, blue = 0.933f),
    muteColor: Color = Color(red = 0.651f, green = 0.627f, blue = 0.604f),
    readyColor: Color = Color(red = 0.188f, green = 0.820f, blue = 0.345f),
) {
    val reduced = rememberPebbleReducedMotion()
    val animatedProgress by animateFloatAsState(
        targetValue = phase.progress,
        animationSpec = PebbleMotion.sheetTween(reduced),
        label = "pebble_connect_progress",
    )
    val fillColor by animateColorAsState(
        targetValue = if (phase == PebbleConnectPhase.Ready) readyColor else accentColor,
        animationSpec = PebbleMotion.viewTween(reduced),
        label = "pebble_connect_color",
    )

    val sheenProgress = if (!reduced && phase != PebbleConnectPhase.Ready) {
        val transition = rememberInfiniteTransition(label = "pebble_connect_sheen")
        transition.animateFloat(
            initialValue = -0.35f,
            targetValue = 1.35f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1150, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "pebble_connect_sheen_x",
        ).value
    } else {
        -1f
    }

    Column(
        modifier = modifier.widthIn(max = 240.dp).fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(8.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Canvas(
            modifier = Modifier
                .fillMaxWidth()
                .height(16.dp),
        ) {
            val cy = size.height / 2f
            val trackH = 4.dp.toPx()
            val radius = CornerRadius(trackH / 2f, trackH / 2f)
            val nodeR = 4.dp.toPx()
            val strokeW = 1.75.dp.toPx()

            // Base track
            drawRoundRect(
                color = inkColor.copy(alpha = 0.14f),
                topLeft = Offset(0f, cy - trackH / 2f),
                size = Size(size.width, trackH),
                cornerRadius = radius,
            )

            // Active fill
            val fillW = (size.width * animatedProgress).coerceAtLeast(12.dp.toPx())
            drawRoundRect(
                color = fillColor,
                topLeft = Offset(0f, cy - trackH / 2f),
                size = Size(fillW, trackH),
                cornerRadius = radius,
            )

            // Subtle advancing sheen
            if (sheenProgress >= -0.35f && phase != PebbleConnectPhase.Ready) {
                val sheenW = (fillW * 0.42f).coerceAtLeast(24.dp.toPx())
                val startX = (sheenProgress * fillW - sheenW / 2f).coerceIn(0f, (fillW - 1f).coerceAtLeast(0f))
                val endX = (startX + sheenW).coerceAtMost(fillW)
                if (endX > startX + 2f) {
                    drawRoundRect(
                        brush = Brush.horizontalGradient(
                            colors = listOf(Color.Transparent, Color.White.copy(alpha = 0.42f), Color.Transparent),
                            startX = startX,
                            endX = endX,
                        ),
                        topLeft = Offset(startX, cy - trackH / 2f),
                        size = Size(endX - startX, trackH),
                        cornerRadius = radius,
                    )
                }
            }

            // 3 milestone nodes
            val positions = listOf(nodeR, size.width / 2f, size.width - nodeR)
            positions.forEachIndexed { idx, cx ->
                val isDone = idx < phase.ordinal || phase == PebbleConnectPhase.Ready
                val isActive = idx == phase.ordinal && phase != PebbleConnectPhase.Ready
                val r = if (isActive) nodeR * 1.2f else nodeR
                val bg = when {
                    isDone -> readyColor
                    isActive -> accentColor
                    else -> Color(red = 0.169f, green = 0.161f, blue = 0.153f)
                }
                val border = when {
                    isDone -> readyColor
                    isActive -> inkColor
                    else -> inkColor.copy(alpha = 0.26f)
                }
                drawCircle(color = bg, radius = r, center = Offset(cx, cy))
                drawCircle(color = border, radius = r, center = Offset(cx, cy), style = Stroke(width = strokeW))
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = label,
                color = inkColor,
                fontSize = 12.sp, // nativecheck:allow
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = phase.percentText,
                color = muteColor,
                fontSize = 11.sp, // nativecheck:allow
                fontFamily = FontFamily.Monospace,
            )
        }
    }
}
