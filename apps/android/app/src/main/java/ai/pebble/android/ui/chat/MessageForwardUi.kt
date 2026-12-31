package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageForwardedFrom
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingForward
import ai.pebble.android.data.buildForwardPreviewSnippet
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons

internal fun matchesForwardTargetQuery(bot: BotStatus, query: String): Boolean {
    if (query.isEmpty()) return true
    return bot.displayName.contains(query, ignoreCase = true) ||
        bot.id.contains(query, ignoreCase = true) ||
        bot.tag?.contains(query, ignoreCase = true) == true ||
        bot.description?.contains(query, ignoreCase = true) == true
}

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
    fgColor: Color? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val botName = resolveForwardedBotLabel(forwardedFrom, store)
    val fg = fgColor ?: if (onUserBubble) p.text2 else p.mute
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

@Composable
internal fun ComposerForwardPreviewBar(
    store: PebbleStore,
    forward: PendingForward,
    accentColor: Color,
    onCancel: () -> Unit,
) {
    val p = LocalPalette.current
    val snippet = remember(forward.text, store.langRevision) {
        buildForwardPreviewSnippet(forward.text, 180).ifEmpty { store.t("msgForwardAttachmentOnly") }
    }
    val attCount = forward.media?.size ?: 0
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = 10.dp, end = 4.dp, top = 8.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(p.s1)
            .padding(start = 10.dp, end = 2.dp, top = 4.dp, bottom = 4.dp)
            .height(IntrinsicSize.Min)
            .testTag("chat.composer.forwardPreview"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .width(2.5.dp)
                .fillMaxHeight()
                .padding(vertical = 4.dp)
                .clip(RoundedCornerShape(2.dp))
                .background(accentColor),
        )
        Column(
            modifier = Modifier
                .weight(1f)
                .padding(vertical = 2.dp),
            verticalArrangement = Arrangement.spacedBy(1.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.ArrowForward),
                    contentDescription = null,
                    tint = accentColor,
                    modifier = Modifier.size(13.dp),
                )
                Text(
                    text = store.t("msgForwardingFrom", mapOf("bot" to forward.sourceBotName)),
                    color = accentColor,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (attCount > 0) {
                    Text(
                        text = "· ${store.t("msgForwardAttachments", mapOf("count" to attCount))}",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Text(
                text = snippet,
                color = p.text2,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        IconButton(onClick = onCancel) {
            Icon(
                painter = painterResource(PebbleIcons.Close),
                contentDescription = store.t("msgForwardCancel"),
                tint = p.mute,
                modifier = Modifier.size(18.dp),
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun MessageForwardSheet(
    store: PebbleStore,
    sourceBotId: String,
    message: ChatMessage,
    onDismiss: () -> Unit,
    onSelectTarget: (BotStatus) -> Unit,
) {
    val p = LocalPalette.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val candidates by remember(store, sourceBotId) {
        derivedStateOf { store.orderedBots().filter { it.id != sourceBotId } }
    }

    var query by remember(message.id, sourceBotId) { mutableStateOf("") }

    val filtered = remember(candidates, query) {
        val q = query.trim()
        if (q.isEmpty()) candidates
        else candidates.filter { b -> matchesForwardTargetQuery(b, q) }
    }
    val preview = remember(message.body) { buildForwardPreviewSnippet(message.body) }
    val attCount = message.media?.size ?: 0

    ModalBottomSheet(
        onDismissRequest = onDismiss,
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
                    text = store.t("msgForwardTargetLabel"),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                )
                Spacer(modifier = Modifier.weight(1f))
                TextButton(onClick = onDismiss) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            }

            if (preview.isNotEmpty() || attCount > 0) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.s1)
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                        .testTag("chat.forward.preview"),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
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
                            .heightIn(max = 320.dp)
                            .clip(RoundedCornerShape(12.dp))
                            .background(p.s1)
                            .verticalScroll(rememberScrollState())
                            .padding(4.dp),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        for (b in filtered) {
                            val idx = store.botIndexOf(b.id)
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .clickable(role = Role.Button) {
                                        onSelectTarget(b)
                                    }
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
                                        BotTagBadge(tag = tag, onSelected = false)
                                    }
                                }
                                Icon(
                                    painter = painterResource(PebbleIcons.ChevronRight),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
