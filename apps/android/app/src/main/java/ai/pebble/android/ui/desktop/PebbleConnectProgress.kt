// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleConnectProgress.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

package ai.pebble.android.ui.desktop

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import java.util.Locale
import java.util.UUID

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
 * A single timestamped milestone step recorded during a Remote Desktop connection attempt.
 */
data class PebbleConnectStep(
    val elapsedMs: Int,
    val label: String,
    val detail: String = "",
    val isWarning: Boolean = false,
    val id: String = UUID.randomUUID().toString(),
) {
    val formattedElapsed: String
        get() = if (elapsedMs < 1_000) {
            "+${elapsedMs.coerceAtLeast(0)}ms"
        } else {
            String.format(Locale.US, "+%.1fs", elapsedMs / 1000.0)
        }
}

/**
 * Live connection telemetry and milestone history displayed on the Remote Desktop progress overlay.
 */
data class PebbleConnectDiagnostics(
    val traceId: String = "",
    val target: String = "",
    val route: String = "",
    val tier: String = "",
    val substatus: String = "",
    val elapsedSec: Double = 0.0,
    val wsOpen: Boolean = false,
    val videoReady: Boolean = false,
    val codecConfigReady: Boolean = false,
    val binaryPackets: Int = 0,
    val keyFrames: Int = 0,
    val droppedNonKey: Int = 0,
    val formatDescNilDrops: Int = 0,
    val layerNilDrops: Int = 0,
    val keyframeRequestsSent: Int = 0,
    val lastServerStage: String = "",
    val stallHint: String = "",
    val steps: List<PebbleConnectStep> = emptyList(),
) {
    val isStalled: Boolean get() = elapsedSec >= 2.5

    val formattedElapsed: String
        get() = if (elapsedSec < 10.0) {
            String.format(Locale.US, "%.1fs", elapsedSec.coerceAtLeast(0.0))
        } else {
            "${Math.round(elapsedSec)}s"
        }

    val routeDisplay: String
        get() = when (val clean = route.trim().lowercase(Locale.US)) {
            "lan-direct", "lan" -> "LAN"
            "wan-direct", "wan" -> "WAN"
            "cellular" -> "Cellular"
            "tailscale" -> "Tailscale"
            "tailcat" -> "Mesh"
            "relay" -> "Relay"
            "local" -> "Local"
            "ws" -> "WS"
            else -> if (clean.isEmpty()) "WS" else clean.uppercase(Locale.US)
        }

    val tierDisplay: String
        get() = when (val clean = tier.trim().lowercase(Locale.US)) {
            "v2-hevc" -> "HEVC V2"
            "v2-h264" -> "H.264 V2"
            "v2-jpeg" -> "JPEG V2"
            "v1-hevc" -> "HEVC V1"
            "v1-h264" -> "H.264 V1"
            "degraded-polling" -> "Compat"
            else -> if (clean.isEmpty()) "Stream" else clean.uppercase(Locale.US)
        }

    val isStillJPEGTier: Boolean
        get() {
            val clean = tier.trim().lowercase()
            return clean == "v2-jpeg" || clean == "degraded-polling"
        }

    val streamSummaryText: String
        get() = if (isStillJPEGTier) {
            "JPEG · Pkts $binaryPackets"
        } else {
            "Cfg ${if (codecConfigReady) "OK" else "–"} · Pkts $binaryPackets · KF $keyFrames"
        }

    val compactMetadataLine: String
        get() {
            val elapsedShort = "${elapsedSec.toInt().coerceAtLeast(0)}s"
            val parts = listOf(routeDisplay, tierDisplay, elapsedShort).filter { it.isNotEmpty() }
            return if (substatus.isNotEmpty() && elapsedSec >= 0.8) {
                "${parts.joinToString(" · ")} · $substatus"
            } else {
                parts.joinToString(" · ")
            }
        }

    val diagnosticSummaryText: String
        get() {
            val lines = mutableListOf<String>()
            lines.add("Pebble Remote Desktop Connect Diagnostics")
            if (traceId.isNotEmpty()) lines.add("traceId: $traceId")
            if (target.isNotEmpty()) lines.add("target: $target")
            lines.add("route: $routeDisplay | tier: $tierDisplay | elapsed: $formattedElapsed")
            if (substatus.isNotEmpty()) lines.add("substatus: $substatus")
            if (lastServerStage.isNotEmpty()) lines.add("lastServerStage: $lastServerStage")
            lines.add("wsOpen=$wsOpen videoReady=$videoReady codecConfig=$codecConfigReady pkts=$binaryPackets kf=$keyFrames kfReq=$keyframeRequestsSent")
            lines.add("drops: nonKey=$droppedNonKey fmtNil=$formatDescNilDrops layerNil=$layerNilDrops")
            if (stallHint.isNotEmpty()) lines.add("hint: $stallHint")
            if (steps.isNotEmpty()) {
                lines.add("steps:")
                for (step in steps.takeLast(12)) {
                    val suffix = if (step.detail.isEmpty()) "" else " (${step.detail})"
                    lines.add("  ${step.formattedElapsed} ${step.label}$suffix")
                }
            }
            return lines.joinToString("\n")
        }
}

/**
 * Localizable labels for [PebbleConnectProgress] diagnostic card and action buttons.
 */
data class PebbleConnectProgressLabels(
    val details: String = "Details",
    val route: String = "Route",
    val tier: String = "Tier",
    val stream: String = "Stream",
    val elapsed: String = "Elapsed",
    val retry: String = "Retry",
    val compat: String = "Compat",
    val copyLog: String = "Copy Log",
    val copied: String = "Copied",
)

/**
 * Unified 3-node continuous Remote Desktop connection progress bar for dark `--stage` canvases,
 * with optional expandable diagnostic card matching Apple `PebbleConnectProgressView`.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PebbleConnectProgress(
    phase: PebbleConnectPhase,
    label: String,
    modifier: Modifier = Modifier,
    accentColor: Color = Color(red = 0.353f, green = 0.557f, blue = 0.784f),
    inkColor: Color = Color(red = 0.953f, green = 0.945f, blue = 0.933f),
    muteColor: Color = Color(red = 0.651f, green = 0.627f, blue = 0.604f),
    readyColor: Color = Color(red = 0.188f, green = 0.820f, blue = 0.345f),
    diagnostics: PebbleConnectDiagnostics? = null,
    onRetry: (() -> Unit)? = null,
    onCompatMode: (() -> Unit)? = null,
    onCopyDiagnostics: (() -> Unit)? = null,
    labels: PebbleConnectProgressLabels = PebbleConnectProgressLabels(),
) {
    val reduced = rememberPebbleReducedMotion()
    var userToggledDetails by remember(diagnostics?.traceId) { mutableStateOf<Boolean?>(null) }
    var copiedFeedback by remember(diagnostics?.traceId) { mutableStateOf(false) }

    LaunchedEffect(copiedFeedback) {
        if (copiedFeedback) {
            delay(1_500L)
            copiedFeedback = false
        }
    }

    val isDetailsExpanded = diagnostics?.let { userToggledDetails ?: it.isStalled } ?: false

    val animatedProgressState = animateFloatAsState(
        targetValue = phase.progress,
        animationSpec = PebbleMotion.sheetTween(reduced),
        label = "pebble_connect_progress",
    )
    val fillColorState = animateColorAsState(
        targetValue = if (phase == PebbleConnectPhase.Ready) readyColor else accentColor,
        animationSpec = PebbleMotion.viewTween(reduced),
        label = "pebble_connect_color",
    )

    val sheenProgressState = if (!reduced && phase != PebbleConnectPhase.Ready) {
        val transition = rememberInfiniteTransition(label = "pebble_connect_sheen")
        transition.animateFloat(
            initialValue = -0.35f,
            targetValue = 1.35f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1150, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "pebble_connect_sheen_x",
        )
    } else {
        null
    }

    val trackMaxWidth = when {
        diagnostics == null -> 240.dp
        isDetailsExpanded -> 360.dp
        else -> 260.dp
    }

    Column(
        modifier = modifier.widthIn(max = trackMaxWidth).fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(10.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(8.dp),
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
                val animatedProgress = animatedProgressState.value
                val fillColor = fillColorState.value
                val sheenProgress = sheenProgressState?.value ?: -1f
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

            if (diagnostics != null) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = diagnostics.compactMetadataLine,
                        color = muteColor,
                        fontSize = 10.sp, // nativecheck:allow
                        fontFamily = FontFamily.Monospace,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(Modifier.width(6.dp))
                    Box(
                        modifier = Modifier
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(8.dp))
                            .clickable { userToggledDetails = !isDetailsExpanded }
                            .padding(horizontal = 8.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = if (isDetailsExpanded) "${labels.details} ▲" else "${labels.details} ▼",
                            color = muteColor,
                            fontSize = 10.sp, // nativecheck:allow
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }
        }

        AnimatedVisibility(
            visible = diagnostics != null && isDetailsExpanded,
            enter = fadeIn(PebbleMotion.viewTween(reduced)),
            exit = fadeOut(PebbleMotion.fastTween(reduced)),
        ) {
            diagnostics?.let { diag ->
                PebbleConnectDiagnosticCard(
                    diag = diag,
                    fallbackLabel = label,
                    accentColor = accentColor,
                    inkColor = inkColor,
                    muteColor = muteColor,
                    labels = labels,
                    copiedFeedback = copiedFeedback,
                    onRetry = onRetry,
                    onCompatMode = onCompatMode,
                    onCopyDiagnostics = onCopyDiagnostics?.let { cb ->
                        {
                            cb()
                            copiedFeedback = true
                        }
                    },
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PebbleConnectDiagnosticCard(
    diag: PebbleConnectDiagnostics,
    fallbackLabel: String,
    accentColor: Color,
    inkColor: Color,
    muteColor: Color,
    labels: PebbleConnectProgressLabels,
    copiedFeedback: Boolean,
    onRetry: (() -> Unit)?,
    onCompatMode: (() -> Unit)?,
    onCopyDiagnostics: (() -> Unit)?,
) {
    val cardShape = RoundedCornerShape(14.dp)
    Column(
        modifier = Modifier
            .widthIn(max = 360.dp)
            .fillMaxWidth()
            .clip(cardShape)
            .background(Color.Black.copy(alpha = 0.55f))
            .border(0.75.dp, inkColor.copy(alpha = 0.14f), cardShape)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = diag.substatus.ifEmpty { fallbackLabel },
                color = inkColor,
                fontSize = 12.sp, // nativecheck:allow
                fontWeight = FontWeight.SemiBold,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (diag.traceId.isNotEmpty()) {
                Spacer(Modifier.width(6.dp))
                Text(
                    text = diag.traceId,
                    color = muteColor,
                    fontSize = 10.sp, // nativecheck:allow
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                )
            }
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            PebbleTelemetryChip(title = labels.route, value = diag.routeDisplay, inkColor = inkColor, muteColor = muteColor)
            PebbleTelemetryChip(title = labels.tier, value = diag.tierDisplay, inkColor = inkColor, muteColor = muteColor)
            PebbleTelemetryChip(
                title = labels.stream,
                value = diag.streamSummaryText,
                inkColor = inkColor,
                muteColor = muteColor,
            )
            PebbleTelemetryChip(title = labels.elapsed, value = diag.formattedElapsed, inkColor = inkColor, muteColor = muteColor)
        }

        val recentSteps = diag.steps.takeLast(5)
        if (recentSteps.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                recentSteps.forEach { step ->
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalAlignment = Alignment.Top,
                    ) {
                        Text(
                            text = step.formattedElapsed,
                            color = muteColor,
                            fontSize = 10.sp, // nativecheck:allow
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.width(48.dp),
                        )
                        Text(
                            text = step.label,
                            color = if (step.isWarning) accentColor else inkColor,
                            fontSize = 10.sp, // nativecheck:allow
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (step.detail.isNotEmpty()) {
                            Text(
                                text = step.detail,
                                color = muteColor,
                                fontSize = 10.sp, // nativecheck:allow
                                fontFamily = FontFamily.Monospace,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            }
        }

        if (diag.stallHint.isNotEmpty()) {
            Text(
                text = diag.stallHint,
                color = muteColor,
                fontSize = 10.sp, // nativecheck:allow
            )
        }

        if (onRetry != null || onCompatMode != null || onCopyDiagnostics != null) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                onRetry?.let { cb ->
                    Button(
                        onClick = cb,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = inkColor,
                            contentColor = Color.Black,
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(labels.retry, fontSize = 12.sp, fontWeight = FontWeight.SemiBold) // nativecheck:allow
                    }
                }
                onCompatMode?.let { cb ->
                    OutlinedButton(
                        onClick = cb,
                        border = ButtonDefaults.outlinedButtonBorder(enabled = true).copy(
                            brush = SolidColor(inkColor.copy(alpha = 0.28f)),
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(labels.compat, color = inkColor, fontSize = 12.sp) // nativecheck:allow
                    }
                }
                onCopyDiagnostics?.let { cb ->
                    OutlinedButton(
                        onClick = cb,
                        border = ButtonDefaults.outlinedButtonBorder(enabled = true).copy(
                            brush = SolidColor(inkColor.copy(alpha = 0.28f)),
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(
                            if (copiedFeedback) labels.copied else labels.copyLog,
                            color = inkColor,
                            fontSize = 12.sp, // nativecheck:allow
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun PebbleTelemetryChip(
    title: String,
    value: String,
    inkColor: Color,
    muteColor: Color,
) {
    Row(
        modifier = Modifier
            .clip(RoundedCornerShape(6.dp))
            .background(inkColor.copy(alpha = 0.08f))
            .padding(horizontal = 7.dp, vertical = 3.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = title,
            color = muteColor,
            fontSize = 10.sp, // nativecheck:allow
        )
        Text(
            text = value,
            color = inkColor,
            fontSize = 10.sp, // nativecheck:allow
            fontWeight = FontWeight.SemiBold,
            fontFamily = FontFamily.Monospace,
        )
    }
}
