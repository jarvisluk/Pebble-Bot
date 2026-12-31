package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun StageJumpCard(
    store: PebbleStore,
    ref: StageRef,
    inSidebar: Boolean = false,
    onOpen: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val kind = ref.resolvedKind
    val titleText = ref.title?.trim().orEmpty().ifEmpty {
        when (kind) {
            StageKind.FILES -> store.t("stageFilesTab")
            StageKind.DESKTOP -> store.t("stageDesktopTab")
            StageKind.DESKTOP_GRID -> store.t("stageAllScreens")
            StageKind.TASK -> store.t("stageTaskTab")
            StageKind.RIPPLE -> store.t("stageRippleTab")
            StageKind.TERMINAL -> store.t("stageTerminalTab")
            StageKind.BROWSER -> store.t("stageBrowserTab")
            else -> StageStateOps.basename(ref.path).ifEmpty { ref.kind }
        }
    }
    val subtitleText = ref.subtitle?.trim().orEmpty().ifEmpty {
        ref.path?.takeIf { it.isNotBlank() }
            ?: ref.url?.takeIf { it.isNotBlank() }
            ?: ref.resourceUri?.takeIf { it.isNotBlank() }
            ?: ref.rippleId?.takeIf { it.isNotBlank() }
            ?: ref.terminalId?.takeIf { it.isNotBlank() }
            ?: ref.taskId?.takeIf { it.isNotBlank() }
            ?: ref.target?.takeIf { it.isNotBlank() && it != "local" }
            ?: store.t("stageCardSubmitted")
    }
    Box(modifier = modifier) {
        L3ActiveCardShell(
            modifier = Modifier.testTag("chat.stageJump.l3"),
        ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clip(CHAT_L3_SHAPE)
                .clickable(role = Role.Button, onClickLabel = store.t("stageOpenAction"), onClick = onOpen)
                .padding(horizontal = 12.dp, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(scaledIconDp(28.dp, maxScale = 1.35f))
                    .clip(RoundedCornerShape(8.dp))
                    .background(p.s1),
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    painter = painterResource(StageStateOps.iconFor(kind)),
                    contentDescription = null,
                    tint = p.text2,
                    modifier = Modifier.size(scaledIconDp(15.dp)),
                )
            }
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(1.dp),
            ) {
                Text(
                    text = titleText,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = subtitleText,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.MiddleEllipsis,
                )
            }
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = store.t("stageOpenAction"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    softWrap = false,
                )
                Icon(
                    painter = painterResource(PebbleIcons.ChevronRight),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
            }
        }
        }
    }
}
