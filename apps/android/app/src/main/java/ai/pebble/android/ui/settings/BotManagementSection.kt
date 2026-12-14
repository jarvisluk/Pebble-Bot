package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.TrashedBotSummary
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import kotlinx.coroutines.launch

@Composable
internal fun PrimaryBotAndTrashSections(store: PebbleStore) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var primaryMenuOpen by remember { mutableStateOf(false) }
    var trashLoading by remember { mutableStateOf(false) }
    var trashBusyId by remember { mutableStateOf<String?>(null) }
    var pendingPurge by remember { mutableStateOf<TrashedBotSummary?>(null) }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            trashLoading = true
            runCatching { store.loadTrashedBots() }
            trashLoading = false
        }
    }

    if (store.bots.isNotEmpty()) {
        val currentPrimaryId = store.settings?.primaryBotId
            ?: store.bots.firstOrNull { it.isPrimary }?.id
            ?: store.bots.first().id
        val currentPrimaryName = store.bots.firstOrNull { it.id == currentPrimaryId }?.displayName ?: currentPrimaryId

        SectionHeader(store.t("primaryBotLabel"))
        SectionCard {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 14.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = store.t("primaryBotLabel"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    modifier = Modifier.weight(1f),
                )
                Box {
                    TextButton(onClick = { primaryMenuOpen = true }) {
                        Text(
                            text = currentPrimaryName,
                            color = p.accent,
                            fontSize = PebbleFont.body,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    DropdownMenu(
                        expanded = primaryMenuOpen,
                        onDismissRequest = { primaryMenuOpen = false },
                    ) {
                        store.bots.forEach { bot ->
                            DropdownMenuItem(
                                text = {
                                    Text(
                                        text = bot.displayName,
                                        color = if (bot.id == currentPrimaryId) p.accent else p.text,
                                        fontSize = PebbleFont.body,
                                    )
                                },
                                onClick = {
                                    primaryMenuOpen = false
                                    if (bot.id != currentPrimaryId) {
                                        scope.launch {
                                            runCatching { store.setPrimaryBot(bot.id) }
                                        }
                                    }
                                },
                            )
                        }
                    }
                }
            }
        }
        SectionFooter(store.t("primaryBotDesc"))
    }

    SectionHeader(store.t("botTrashSection"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (trashLoading && store.trashedBots.isEmpty()) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                    Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                }
            } else if (store.trashedBots.isEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("botTrashEmpty"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("botTrashSubtitle"), color = p.mute, fontSize = PebbleFont.caption)
                }
            } else {
                store.trashedBots.forEachIndexed { idx, item ->
                    if (idx > 0) CardDivider()
                    val remText = if (item.remainingSec >= 86400L) {
                        val days = maxOf(1L, (item.remainingSec + 86399L) / 86400L)
                        store.t("botTrashDaysLeft", mapOf("days" to days.toString()))
                    } else {
                        val hours = maxOf(1L, (item.remainingSec + 3599L) / 3600L)
                        store.t("botTrashHoursLeft", mapOf("hours" to hours.toString()))
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        BotAvatar(id = item.id, size = 28.dp, avatar = item.avatar, color = item.color)
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = item.name,
                                color = p.text,
                                fontSize = PebbleFont.body,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = "${item.id} · $remText",
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        TextButton(
                            enabled = trashBusyId != item.id,
                            onClick = {
                                trashBusyId = item.id
                                scope.launch {
                                    runCatching { store.restoreTrashedBot(item.id) }
                                    trashBusyId = null
                                }
                            },
                        ) {
                            Text(store.t("botTrashRestore"), fontSize = PebbleFont.secondary)
                        }
                        TextButton(
                            enabled = trashBusyId != item.id,
                            onClick = { pendingPurge = item },
                        ) {
                            Text(store.t("botTrashPurge"), color = p.danger, fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }
        }
    }
    if (store.trashedBots.isNotEmpty()) {
        SectionFooter(store.t("botTrashSubtitle"))
    }

    pendingPurge?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingPurge = null },
            title = { Text(store.t("botTrashPurgeTitle", mapOf("name" to target.name))) },
            text = { Text(store.t("botTrashPurgeDesc")) },
            confirmButton = {
                TextButton(
                    onClick = {
                        pendingPurge = null
                        trashBusyId = target.id
                        scope.launch {
                            runCatching { store.purgeTrashedBot(target.id) }
                            trashBusyId = null
                        }
                    },
                ) {
                    Text(store.t("botTrashPurge"), color = p.danger)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingPurge = null }) {
                    Text(store.t("cancel"))
                }
            },
        )
    }
}
