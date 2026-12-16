package ai.pebble.android.ui.bots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.pebbleFieldColors

@Composable
internal fun BotTechDetailsCard(
    store: PebbleStore,
    botId: String,
    active: BotStatus?,
    editPrivate: Boolean,
    onEditPrivateChange: (Boolean) -> Unit,
    editRecentMessages: String,
    onEditRecentMessagesChange: (String) -> Unit,
    recentMessagesPlaceholder: String,
    initiallyExpanded: Boolean = false,
) {
    val p = LocalPalette.current
    var advancedOpen by remember(botId, initiallyExpanded) { mutableStateOf(initiallyExpanded) }

    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable { advancedOpen = !advancedOpen }
                    .padding(horizontal = 4.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(store.t("botSecAdvanced"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f))
                Icon(painterResource(if (advancedOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
            }
            AnimatedVisibility(visible = advancedOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    val archivedText = store.t("archivedCount", mapOf("n" to (active?.archivedSessions ?: 0))) +
                        if (active?.privateSessions == true) store.t("privateTag") else ""
                    DetailRow(store.t("statArchived"), archivedText)
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(store.t("privateSessions"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        PebbleSwitch(checked = editPrivate, onCheckedChange = onEditPrivateChange)
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(store.t("botRecentMessagesLabel"), color = p.text2, fontSize = PebbleFont.secondary)
                        OutlinedTextField(
                            value = editRecentMessages,
                            onValueChange = { next -> onEditRecentMessagesChange(next.filter { it.isDigit() }.take(3)) },
                            placeholder = { Text(text = recentMessagesPlaceholder, fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                            trailingIcon = if (editRecentMessages.isNotEmpty()) {
                                {
                                    IconButton(onClick = { onEditRecentMessagesChange("") }) {
                                        Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("clear"), tint = p.mute, modifier = Modifier.size(16.dp))
                                    }
                                }
                            } else {
                                null
                            },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Text(text = store.t("botRecentMessagesHint"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                }
            }
        }
    }
}
