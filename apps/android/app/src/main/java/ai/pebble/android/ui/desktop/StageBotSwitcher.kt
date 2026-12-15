package ai.pebble.android.ui.desktop

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons

@Composable
internal fun StageBotDropdownMenu(
    store: PebbleStore,
    selectedBotId: String?,
    expanded: Boolean,
    onDismissRequest: () -> Unit,
    onSelectBot: (String) -> Unit,
) {
    val p = LocalPalette.current
    DropdownMenu(
        expanded = expanded,
        onDismissRequest = onDismissRequest,
        containerColor = p.card,
    ) {
        store.bots.forEachIndexed { idx, bot ->
            val selected = bot.id == selectedBotId
            DropdownMenuItem(
                leadingIcon = {
                    BotAvatar(
                        id = bot.id,
                        size = 22.dp,
                        index = idx,
                        avatar = bot.avatar,
                        color = bot.color,
                        busy = bot.isBusy,
                        interactive = false,
                    )
                },
                text = {
                    Text(
                        text = bot.displayName,
                        color = p.text,
                        fontSize = PebbleFont.body,
                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                trailingIcon = {
                    if (selected) {
                        Icon(
                            painter = painterResource(PebbleIcons.Check),
                            contentDescription = null,
                            tint = p.accent,
                            modifier = Modifier.size(16.dp),
                        )
                    }
                },
                onClick = {
                    onDismissRequest()
                    if (bot.id != selectedBotId) {
                        onSelectBot(bot.id)
                    }
                },
            )
        }
    }
}

@Composable
internal fun StageBotSwitcher(
    store: PebbleStore,
    selectedBotId: String?,
    onSelectBot: (String) -> Unit,
    modifier: Modifier = Modifier,
    avatarOnly: Boolean = false,
) {
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    val currentIndex = remember(selectedBotId, store.bots) {
        if (selectedBotId.isNullOrEmpty()) -1
        else store.bots.indexOfFirst { it.id == selectedBotId }
    }
    val currentBot = currentIndex.takeIf { it >= 0 }?.let { store.bots[it] }

    if (currentBot == null) {
        Text(
            text = store.t("stageOpenWorkspace"),
            color = p.text,
            fontSize = PebbleFont.cardTitle,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = modifier,
        )
        return
    }

    val switchLabel = store.t("deskSwitchBot")
    Box(modifier = modifier) {
        if (avatarOnly) {
            Row(
                modifier = Modifier
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(if (expanded) p.s1 else Color.Transparent)
                    .semantics { contentDescription = "$switchLabel: ${currentBot.displayName}" }
                    .clickable(role = Role.DropdownList) { expanded = true }
                    .padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                BotAvatar(
                    id = currentBot.id,
                    size = 22.dp,
                    index = currentIndex,
                    avatar = currentBot.avatar,
                    color = currentBot.color,
                    busy = currentBot.isBusy,
                    interactive = false,
                )
                Icon(
                    painter = painterResource(PebbleIcons.KeyboardArrowDown),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(14.dp),
                )
            }
        } else {
            Row(
                modifier = Modifier
                    .heightIn(min = 34.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(if (expanded) p.s1 else Color.Transparent)
                    .semantics { contentDescription = switchLabel }
                    .clickable(role = Role.DropdownList) { expanded = true }
                    .padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                BotAvatar(
                    id = currentBot.id,
                    size = 20.dp,
                    index = currentIndex,
                    avatar = currentBot.avatar,
                    color = currentBot.color,
                    busy = currentBot.isBusy,
                    interactive = false,
                )
                Text(
                    text = currentBot.displayName,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                Icon(
                    painter = painterResource(PebbleIcons.KeyboardArrowDown),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(16.dp),
                )
            }
        }
        StageBotDropdownMenu(
            store = store,
            selectedBotId = currentBot.id,
            expanded = expanded,
            onDismissRequest = { expanded = false },
            onSelectBot = onSelectBot,
        )
    }
}
