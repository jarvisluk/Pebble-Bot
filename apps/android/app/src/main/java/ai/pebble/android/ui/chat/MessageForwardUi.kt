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
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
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
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.ForwardedMessageParts
import ai.pebble.android.data.MessageForwardedFrom
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingForward
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.buildForwardPreviewSnippet
import ai.pebble.android.data.formatSelectedMessagesForCopy
import ai.pebble.android.data.formatStamp
import ai.pebble.android.data.resolveForwardedMessageParts
import ai.pebble.android.data.resolveMergedItemSpeaker
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.copyToClipboard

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
    val itemCount = forward.items?.size ?: forward.messageIds?.size ?: 1
    val titleText = if (forward.isMerged) {
        store.t("msgMergedForwardingFrom", mapOf("bot" to forward.sourceBotName, "count" to itemCount))
    } else {
        store.t("msgForwardingFrom", mapOf("bot" to forward.sourceBotName))
    }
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
                    text = titleText,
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
    sourceBotName: String = "",
    messages: List<ChatMessage>,
    merged: Boolean = false,
    onDismiss: () -> Unit,
    onSelectTarget: (BotStatus) -> Unit,
) {
    val p = LocalPalette.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val candidates by remember(store, sourceBotId) {
        derivedStateOf { store.orderedBots().filter { it.id != sourceBotId } }
    }
    val resolvedSourceName = sourceBotName.trim().ifEmpty { store.botById(sourceBotId)?.displayName ?: sourceBotId }

    val resetKey = remember(messages) { messages.joinToString(",") { it.id } }
    var query by remember(resetKey, sourceBotId) { mutableStateOf("") }

    val filtered = remember(candidates, query) {
        val q = query.trim()
        if (q.isEmpty()) candidates
        else candidates.filter { b -> matchesForwardTargetQuery(b, q) }
    }
    val preview = remember(messages, merged) {
        if (merged) "" else buildForwardPreviewSnippet(messages.firstOrNull()?.body)
    }
    val mergedLines = remember(messages, merged, resolvedSourceName, store.langRevision) {
        if (!merged) {
            emptyList()
        } else {
            val youLabel = store.t("msgSenderYou")
            val attFallback = store.t("msgForwardAttachmentOnly")
            val out = ArrayList<String>(3)
            for (m in messages) {
                if (out.size >= 3) break
                val speaker = if (m.role.equals("user", ignoreCase = true)) youLabel else resolvedSourceName
                val snip = buildForwardPreviewSnippet(m.body, 90)
                    .ifEmpty { if (!m.media.isNullOrEmpty()) attFallback else "" }
                if (snip.isNotEmpty()) out.add("$speaker: $snip")
            }
            out
        }
    }
    val attCount = remember(messages) { messages.sumOf { it.media?.size ?: 0 } }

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

            if (merged || preview.isNotEmpty() || attCount > 0) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.s1)
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                        .testTag("chat.forward.preview"),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    if (merged) {
                        Text(
                            text = store.t("msgMergedForwardTitle", mapOf("bot" to resolvedSourceName, "count" to messages.size)),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        for (line in mergedLines) {
                            Text(
                                text = line,
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    } else if (preview.isNotEmpty()) {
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

@Composable
internal fun MergedForwardCard(
    store: PebbleStore,
    forwardedFrom: MessageForwardedFrom,
    parts: ForwardedMessageParts,
    accentColor: Color,
    onOpen: (() -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val botLabel = resolveForwardedBotLabel(forwardedFrom, store)
    val onDark = p.dark
    val cardBg = if (onDark) Color.Black.copy(alpha = 0.22f) else Color.Black.copy(alpha = 0.06f)
    val barColor = if (onDark) Color.White.copy(alpha = 0.85f) else accentColor
    val titleColor = if (onDark) Color.White else p.text
    val subColor = if (onDark) Color.White.copy(alpha = 0.85f) else p.text2
    val youLabel = store.t("msgSenderYou")
    val attFallback = store.t("msgForwardAttachmentOnly")
    val previewLines = remember(parts.mergedItems, botLabel, store.langRevision) {
        parts.mergedItems.take(3).map { entry ->
            val speaker = resolveMergedItemSpeaker(entry.item, botLabel, youLabel)
            val snip = buildForwardPreviewSnippet(entry.item.text, 80)
                .ifEmpty { if (entry.media.isNotEmpty() || !entry.item.mediaIds.isNullOrEmpty()) attFallback else "" }
            "$speaker: $snip"
        }
    }
    val attCount = parts.forwardedMedia.size
    val clickMod = if (onOpen != null) {
        Modifier.clickable(
            role = Role.Button,
            onClickLabel = store.t("msgMergedForwardOpen"),
            onClick = onOpen,
        )
    } else {
        Modifier
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(cardBg)
            .then(clickMod)
            .padding(horizontal = 10.dp, vertical = 8.dp)
            .testTag("chat.message.mergedForwardCard"),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.ArrowForward),
                contentDescription = null,
                tint = titleColor,
                modifier = Modifier.size(13.dp),
            )
            Text(
                text = store.t("msgMergedForwardTitle", mapOf("bot" to botLabel, "count" to parts.mergedItems.size)),
                color = titleColor,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (previewLines.isNotEmpty()) {
            Row(
                modifier = Modifier.fillMaxWidth().height(IntrinsicSize.Min),
                horizontalArrangement = Arrangement.spacedBy(7.dp),
            ) {
                Box(
                    modifier = Modifier
                        .width(2.dp)
                        .fillMaxHeight()
                        .clip(RoundedCornerShape(2.dp))
                        .background(barColor),
                )
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    for (line in previewLines) {
                        Text(
                            text = line,
                            color = subColor,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth().padding(top = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (attCount > 0) {
                Text(
                    text = store.t("msgForwardAttachments", mapOf("count" to attCount)),
                    color = subColor,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Spacer(modifier = Modifier.weight(1f))
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = store.t("msgMergedForwardOpen"),
                    color = subColor,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                )
                Icon(
                    painter = painterResource(PebbleIcons.ChevronRight),
                    contentDescription = null,
                    tint = subColor,
                    modifier = Modifier.size(14.dp),
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun MergedForwardDetailSheet(
    store: PebbleStore,
    message: ChatMessage,
    onPreviewMedia: (MessageMedia) -> Unit,
    onOpenStageRef: ((StageRef) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val parts = remember(message) { resolveForwardedMessageParts(message) }
    val fwd = message.forwardedFrom ?: return
    val botLabel = resolveForwardedBotLabel(fwd, store)
    val youLabel = store.t("msgSenderYou")
    val attFallback = store.t("msgForwardAttachmentOnly")
    val copyText = remember(parts.mergedItems, botLabel, store.langRevision) {
        formatSelectedMessagesForCopy(
            messages = parts.mergedItems.map { entry ->
                ChatMessage(
                    id = entry.item.messageId.orEmpty(),
                    role = entry.item.role ?: "assistant",
                    text = entry.item.text.orEmpty(),
                    media = entry.media.takeIf { it.isNotEmpty() },
                    createdAt = entry.item.createdAt,
                )
            },
            botName = botLabel,
            youLabel = youLabel,
            attachmentFallback = attFallback,
        )
    }
    val openMediaInStage: ((MessageMedia) -> Unit)? = onOpenStageRef?.let { cb ->
        { m ->
            val displayName = m.name?.trim()?.takeIf { it.isNotEmpty() } ?: m.id
            cb(
                StageRef(
                    id = "media:${m.id}",
                    kind = "file",
                    title = displayName,
                    subtitle = m.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) },
                    path = displayName,
                    url = m.url,
                ),
            )
        }
    }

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
                .testTag("chat.mergedForward.sheet"),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = store.t("msgMergedForwardTitle", mapOf("bot" to botLabel, "count" to parts.mergedItems.size)),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (copyText.isNotEmpty()) {
                    TextButton(
                        onClick = {
                            copyToClipboard(context, copyText)
                            store.showToast(store.t("copied"))
                        },
                    ) {
                        Text(store.t("copy"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
                TextButton(onClick = onDismiss) {
                    Text(store.t("close"), color = p.text2, fontSize = PebbleFont.secondary)
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 460.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                for (entry in parts.mergedItems) {
                    val speaker = resolveMergedItemSpeaker(entry.item, botLabel, youLabel)
                    val stamp = formatStamp(entry.item.createdAt)
                    val (images, files) = partitionMessageMedia(entry.media)
                    val bodyText = entry.item.text?.trim().orEmpty()
                    val isUser = entry.item.role?.equals("user", ignoreCase = true) == true
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(12.dp))
                            .background(if (isUser) p.page else p.s1)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = speaker,
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.weight(1f),
                            )
                            if (stamp.isNotEmpty()) {
                                Text(
                                    text = stamp,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        }
                        if (bodyText.isNotEmpty()) {
                            MarkdownText(text = bodyText, selectable = true)
                        }
                        if (images.isNotEmpty()) {
                            UserImageThumbStrip(store = store, images = images, alignEnd = false, onPreviewMedia = onPreviewMedia)
                        }
                        if (files.isNotEmpty()) {
                            MediaGrid(store = store, media = files, hideImages = true, onUserBubble = false, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun ChatMultiSelectActionBar(
    store: PebbleStore,
    selectedCount: Int,
    canForward: Boolean,
    accentColor: Color,
    accentTextColor: Color,
    compact: Boolean,
    inDesktopSidebar: Boolean,
    onCancel: () -> Unit,
    onCopy: () -> Unit,
    onForward: () -> Unit,
    onHeightPxChanged: (Int) -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val hPad = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar)
    Box(
        modifier = modifier
            .fillMaxWidth()
            .onGloballyPositioned { coords -> onHeightPxChanged(coords.size.height) }
            .padding(horizontal = hPad, vertical = 10.dp),
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = p.card,
            shape = RoundedCornerShape(24.dp),
            shadowElevation = 4.dp,
            modifier = Modifier
                .widthIn(max = ChatThreadMaxWidth)
                .fillMaxWidth()
                .testTag("chat.multiselect.bar"),
        ) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 10.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                TextButton(
                    onClick = onCancel,
                    modifier = Modifier.testTag("chat.multiselect.cancel"),
                ) {
                    Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                }
                Text(
                    text = store.t("msgMultiSelectedCount", mapOf("count" to selectedCount)),
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).testTag("chat.multiselect.count"),
                )
                FilledTonalButton(
                    onClick = onCopy,
                    enabled = selectedCount > 0,
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = p.s1,
                        contentColor = p.text,
                    ),
                    modifier = Modifier.testTag("chat.multiselect.copy"),
                ) {
                    Text(store.t("copy"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                }
                Button(
                    onClick = onForward,
                    enabled = selectedCount > 0 && canForward,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = accentColor,
                        contentColor = accentTextColor,
                    ),
                    modifier = Modifier.testTag("chat.multiselect.forward"),
                ) {
                    Text(store.t("msgForward"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}
