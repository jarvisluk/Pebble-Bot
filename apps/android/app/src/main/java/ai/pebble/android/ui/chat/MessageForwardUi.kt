package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageForwardedFrom
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.launch

internal fun resolveForwardedBotLabel(fwd: MessageForwardedFrom, store: PebbleStore): String {
    val live = store.botById(fwd.botId)?.displayName?.trim().orEmpty()
    if (live.isNotEmpty()) return live
    val explicit = fwd.botName?.trim().orEmpty()
    if (explicit.isNotEmpty()) return explicit
    return fwd.botId
}

@Composable
internal fun MessageForwardedTag(
    store: PebbleStore,
    forwardedFrom: MessageForwardedFrom,
    onUserBubble: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val botName = resolveForwardedBotLabel(forwardedFrom, store)
    val fg = if (onUserBubble) p.text2 else p.mute
    Row(
        modifier = modifier.testTag("chat.message.forwardedTag"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Icon(
            painter = painterResource(PebbleIcons.ArrowForward),
            contentDescription = null,
            tint = fg,
            modifier = Modifier.size(13.dp),
        )
        Text(
            text = store.t("msgForwardedFrom", mapOf("bot" to botName)),
            color = fg,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun MessageForwardSheet(
    store: PebbleStore,
    sourceBotId: String,
    message: ChatMessage,
    onDismiss: () -> Unit,
    onForwarded: (targetBotId: String, targetBotName: String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val candidates = remember(store.bots, sourceBotId) { store.bots.filter { it.id != sourceBotId } }

    var query by remember(message.id, sourceBotId) { mutableStateOf("") }
    var selectedBotId by remember(message.id, sourceBotId, candidates) {
        mutableStateOf(if (candidates.size == 1) candidates[0].id else "")
    }
    var note by remember(message.id, sourceBotId) { mutableStateOf("") }
    var submitting by remember(message.id, sourceBotId) { mutableStateOf(false) }
    var errorText by remember(message.id, sourceBotId) { mutableStateOf("") }

    val filtered = remember(candidates, query) {
        val q = query.trim().lowercase()
        if (q.isEmpty()) candidates
        else candidates.filter { b ->
            "${b.displayName} ${b.id} ${b.tag.orEmpty()} ${b.description.orEmpty()}".lowercase().contains(q)
        }
    }
    val selectedBot = candidates.firstOrNull { it.id == selectedBotId }
    val preview = remember(message.body) {
        val single = message.body.lineSequence().map { it.trim() }.filter { it.isNotEmpty() }.joinToString(" ")
        if (single.length > 220) single.take(220) + "…" else single
    }
    val attCount = message.media?.size ?: 0

    ModalBottomSheet(
        onDismissRequest = { if (!submitting) onDismiss() },
        sheetState = sheetState,
        containerColor = p.card,
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 16.dp)
                .padding(bottom = 24.dp)
                .testTag("chat.forward.sheet"),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = store.t("msgForwardTitle"),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                )
                Spacer(modifier = Modifier.weight(1f))
                TextButton(
                    onClick = { if (!submitting) onDismiss() },
                    enabled = !submitting,
                ) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Button(
                    onClick = {
                        val target = selectedBot ?: return@Button
                        if (submitting) return@Button
                        submitting = true
                        errorText = ""
                        scope.launch {
                            try {
                                store.forwardMessage(
                                    sourceBotId = sourceBotId,
                                    messageId = message.id,
                                    targetBotId = target.id,
                                    note = note.trim().takeIf { it.isNotEmpty() },
                                )
                                submitting = false
                                onForwarded(target.id, target.displayName)
                            } catch (e: Throwable) {
                                submitting = false
                                errorText = store.t(
                                    "msgForwardFailed",
                                    mapOf("err" to errText(e, store.t("opFailed"))),
                                )
                            }
                        }
                    },
                    enabled = selectedBot != null && !submitting,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = p.accent,
                        contentColor = p.onAccent,
                    ),
                    modifier = Modifier.testTag("chat.forward.confirmBtn"),
                ) {
                    if (submitting) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(16.dp),
                            strokeWidth = 2.dp,
                            color = p.onAccent,
                        )
                    } else {
                        Text(
                            text = store.t("msgForwardConfirm"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(12.dp))
                    .background(p.s1)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    text = store.t("msgForwardPreviewLabel"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                )
                if (preview.isNotEmpty()) {
                    Text(
                        text = preview,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        lineHeight = PebbleFont.secondary * 1.4f,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (attCount > 0) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Description),
                            contentDescription = null,
                            tint = p.text2,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            text = store.t("msgForwardAttachments", mapOf("count" to attCount)),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }

            if (candidates.isEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.s1)
                        .padding(14.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = store.t("msgForwardNoTargets"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                    )
                }
            } else {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    placeholder = { Text(store.t("msgForwardSearchPh"), color = p.mute, fontSize = PebbleFont.secondary) },
                    leadingIcon = {
                        Icon(
                            painter = painterResource(PebbleIcons.Search),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                    },
                    singleLine = true,
                    enabled = !submitting,
                    shape = RoundedCornerShape(12.dp),
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedContainerColor = p.s1,
                        unfocusedContainerColor = p.s1,
                        focusedBorderColor = p.accent,
                        unfocusedBorderColor = p.s2,
                        focusedTextColor = p.text,
                        unfocusedTextColor = p.text,
                    ),
                    modifier = Modifier.fillMaxWidth().testTag("chat.forward.search"),
                )

                if (filtered.isEmpty()) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(12.dp))
                            .background(p.s1)
                            .padding(14.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = store.t("msgForwardNoMatches"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                } else {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(max = 220.dp)
                            .clip(RoundedCornerShape(12.dp))
                            .background(p.s1)
                            .verticalScroll(rememberScrollState())
                            .padding(4.dp),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        for (b in filtered) {
                            val isSelected = b.id == selectedBotId
                            val idx = store.botIndexOf(b.id)
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (isSelected) p.sel else p.s1)
                                    .clickable(enabled = !submitting, role = Role.RadioButton) {
                                        selectedBotId = b.id
                                    }
                                    .semantics { selected = isSelected }
                                    .padding(horizontal = 10.dp, vertical = 8.dp)
                                    .testTag("chat.forward.target.${b.id}"),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                BotAvatar(
                                    id = b.id,
                                    size = 28.dp,
                                    index = idx,
                                    avatar = b.avatar,
                                    color = b.color,
                                )
                                Row(
                                    modifier = Modifier.weight(1f),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Text(
                                        text = b.displayName,
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    val tag = b.tag?.trim().orEmpty()
                                    if (tag.isNotEmpty()) {
                                        BotTagBadge(tag = tag, onSelected = isSelected)
                                    }
                                }
                                if (isSelected) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Check),
                                        contentDescription = null,
                                        tint = p.accent,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                        }
                    }
                }
            }

            OutlinedTextField(
                value = note,
                onValueChange = { note = it },
                label = { Text(store.t("msgForwardNoteLabel"), fontSize = PebbleFont.caption) },
                placeholder = { Text(store.t("msgForwardNotePh"), color = p.mute, fontSize = PebbleFont.secondary) },
                minLines = 2,
                maxLines = 4,
                enabled = !submitting,
                shape = RoundedCornerShape(12.dp),
                colors = OutlinedTextFieldDefaults.colors(
                    focusedContainerColor = p.s1,
                    unfocusedContainerColor = p.s1,
                    focusedBorderColor = p.accent,
                    unfocusedBorderColor = p.s2,
                    focusedTextColor = p.text,
                    unfocusedTextColor = p.text,
                ),
                modifier = Modifier.fillMaxWidth().testTag("chat.forward.note"),
            )

            if (errorText.isNotEmpty()) {
                Text(
                    text = errorText,
                    color = p.danger,
                    fontSize = PebbleFont.caption,
                )
            }
        }
    }
}
