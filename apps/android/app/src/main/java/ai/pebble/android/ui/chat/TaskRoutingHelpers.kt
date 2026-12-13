package ai.pebble.android.ui.chat

import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.TaskPlacementView
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebblePalette

internal data class TaskRoutingDisplay(
    val mode: String,
    val modeLabel: String,
    val isSplit: Boolean,
    val isRemote: Boolean,
    val agentHostLabel: String,
    val targetDeviceLabel: String,
    val summary: String,
    val badgeText: String,
    val reason: String,
)

internal fun taskPlacementModeKey(rawMode: String?): String = when (rawMode?.trim()?.lowercase()) {
    "local_same_peer" -> "taskRoutingLocalSamePeer"
    "remote_same_peer" -> "taskRoutingRemoteSamePeer"
    "split_git_sync" -> "taskRoutingSplitGitSync"
    "split_remote_shell" -> "taskRoutingSplitRemoteShell"
    "split_remote_tools" -> "taskRoutingSplitRemoteTools"
    else -> ""
}

private fun resolvePlacementDeviceLabel(
    explicitName: String?,
    deviceId: String?,
    nodes: List<NodeInfo>,
    t: (String, Map<String, Any>) -> String,
): String {
    val cleanName = explicitName?.trim().orEmpty()
    if (cleanName.isNotEmpty() && !cleanName.equals("local", ignoreCase = true)) {
        return cleanName
    }
    val cleanId = deviceId?.trim().orEmpty()
    if (cleanId.isEmpty() || cleanId.equals("local", ignoreCase = true)) {
        return t("taskDeviceLocal", emptyMap())
    }
    return taskDeviceLabel(cleanId, nodes) ?: cleanId
}

internal fun formatTaskRouting(
    placement: TaskPlacementView?,
    fallbackDeviceId: String?,
    nodes: List<NodeInfo>,
    t: (String, Map<String, Any>) -> String,
): TaskRoutingDisplay? {
    val p = placement ?: return null
    val mode = p.mode.trim().lowercase()
    if (mode.isEmpty()) return null

    val modeKey = taskPlacementModeKey(mode)
    val modeLabel = if (modeKey.isNotEmpty()) t(modeKey, emptyMap()) else mode
    val isSplit = mode.startsWith("split_")
    val isRemote = isSplit || mode == "remote_same_peer"

    val agentHostLabel = resolvePlacementDeviceLabel(p.agentHostName, p.agentHostId, nodes, t)
    val targetDeviceLabel = resolvePlacementDeviceLabel(
        explicitName = p.targetDeviceName,
        deviceId = p.targetDeviceId?.takeIf { it.isNotBlank() } ?: fallbackDeviceId,
        nodes = nodes,
        t = t,
    )

    val summary = when {
        isSplit -> t(
            "taskRoutingSplitSummary",
            mapOf("host" to agentHostLabel, "target" to targetDeviceLabel),
        )
        mode == "remote_same_peer" -> if (targetDeviceLabel.isNotEmpty()) {
            "$modeLabel · $targetDeviceLabel"
        } else {
            modeLabel
        }
        mode == "local_same_peer" -> {
            val localLabel = t("taskDeviceLocal", emptyMap())
            if (agentHostLabel.isNotEmpty() && agentHostLabel != localLabel) {
                "$modeLabel · $agentHostLabel"
            } else {
                modeLabel
            }
        }
        else -> modeLabel
    }

    return TaskRoutingDisplay(
        mode = mode,
        modeLabel = modeLabel,
        isSplit = isSplit,
        isRemote = isRemote,
        agentHostLabel = agentHostLabel,
        targetDeviceLabel = targetDeviceLabel,
        summary = summary,
        badgeText = modeLabel,
        reason = p.reason?.trim().orEmpty(),
    )
}

internal fun taskRoutingBadgeColors(routing: TaskRoutingDisplay, p: PebblePalette): Pair<Color, Color> =
    if (routing.isRemote) p.lilacInk to p.lilac else p.text2 to p.s1

@Composable
internal fun CompactRoutingBadge(
    routing: TaskRoutingDisplay,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val (fg, bg) = taskRoutingBadgeColors(routing, p)
    Surface(
        modifier = modifier,
        color = bg,
        shape = CircleShape,
    ) {
        Text(
            text = routing.badgeText,
            color = fg,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
        )
    }
}
