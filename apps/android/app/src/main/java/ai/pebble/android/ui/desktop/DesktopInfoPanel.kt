package ai.pebble.android.ui.desktop

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons

@Composable
internal fun DesktopInfoPanel(
    store: PebbleStore,
    sessionState: DesktopSessionState,
    activeTier: DesktopTransportTier,
    activeCodecLabel: String,
    hasFallbackBitmap: Boolean,
    fps: Int,
    bitrateKbps: Int,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val haptic = LocalHapticFeedback.current
    var expanded by remember { mutableStateOf(false) }

    val isLive = sessionState == DesktopSessionState.Streaming ||
        (sessionState == DesktopSessionState.DegradedPolling && hasFallbackBitmap)

    val dotColor = when {
        isLive -> p.sageInk
        sessionState == DesktopSessionState.Connecting ||
            sessionState == DesktopSessionState.WaitingFirstFrame ||
            sessionState == DesktopSessionState.Reconnecting ||
            sessionState == DesktopSessionState.DegradedPolling -> p.busy
        sessionState == DesktopSessionState.BlockedPermission ||
            sessionState == DesktopSessionState.Error -> p.danger
        else -> p.stageMute
    }

    val statusShort = when (sessionState) {
        DesktopSessionState.Streaming -> store.t("deskStatusConnected")
        DesktopSessionState.DegradedPolling -> if (hasFallbackBitmap) store.t("deskStatusCompat") else store.t("deskStatusConnecting")
        DesktopSessionState.Connecting -> store.t("deskStatusConnecting")
        DesktopSessionState.WaitingFirstFrame -> store.t("deskStatusWaiting")
        DesktopSessionState.Reconnecting -> store.t("deskStatusReconnecting")
        DesktopSessionState.Paused -> store.t("deskStatusPaused")
        DesktopSessionState.BlockedPermission -> store.t("deskStatusBlocked")
        DesktopSessionState.Error -> store.t("deskStatusError")
        DesktopSessionState.Disconnected -> store.t("deskStatusDisconnected")
    }

    val codecTag = activeCodecLabel.ifBlank { activeTier.displayCodec }
    val detailedStatus = if (isLive && codecTag.isNotBlank()) "$statusShort · $codecTag" else statusShort
    val fpsLabel = DesktopTelemetryFormat.fpsText(fps, live = isLive)
    val bitrateLabel = DesktopTelemetryFormat.bitrateText(bitrateKbps, live = isLive)
    val shape = RoundedCornerShape(if (expanded) 14.dp else 22.dp)
    val tabularStyle = TextStyle(fontFeatureSettings = "tnum")

    Box(
        modifier = modifier
            .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(role = Role.Button) {
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                expanded = !expanded
            }
            .semantics { contentDescription = store.t("deskInfoTitle") },
        contentAlignment = Alignment.TopStart,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 260.dp)
                .shadow(elevation = 6.dp, shape = shape)
                .clip(shape)
                .background(p.stagePill.copy(alpha = 0.90f))
                .border(width = 0.5.dp, color = p.stageText.copy(alpha = 0.10f), shape = shape),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 10.dp, vertical = 7.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(dotColor),
                )
                Text(
                    text = statusShort,
                    color = p.stageText,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (isLive) {
                    Text(
                        text = "·",
                        color = p.stageMute,
                        fontSize = PebbleFont.caption,
                    )
                    Text(
                        text = fpsLabel,
                        color = p.stageText,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        style = tabularStyle,
                        maxLines = 1,
                    )
                    Text(
                        text = "·",
                        color = p.stageMute,
                        fontSize = PebbleFont.caption,
                    )
                    Text(
                        text = bitrateLabel,
                        color = p.stageText,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        style = tabularStyle,
                        maxLines = 1,
                    )
                }
                Icon(
                    painter = painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = null,
                    tint = p.stageMute,
                    modifier = Modifier.size(14.dp),
                )
            }

            if (expanded) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 10.dp)
                        .height(0.5.dp)
                        .background(p.stageText.copy(alpha = 0.12f)),
                )
                Column(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    DesktopInfoRow(label = store.t("deskInfoStatus"), value = detailedStatus)
                    DesktopInfoRow(label = store.t("deskInfoFps"), value = fpsLabel)
                    DesktopInfoRow(label = store.t("deskInfoBitrate"), value = bitrateLabel)
                }
            }
        }
    }
}

@Composable
private fun DesktopInfoRow(
    label: String,
    value: String,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            text = label,
            color = p.stageMute,
            fontSize = PebbleFont.caption,
            maxLines = 1,
        )
        Spacer(modifier = Modifier.width(12.dp))
        Text(
            text = value,
            color = p.stageText,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            style = TextStyle(fontFeatureSettings = "tnum"),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
