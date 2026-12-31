package ai.pebble.android.ui.chat
import androidx.compose.foundation.background; import androidx.compose.foundation.gestures.detectTapGestures; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.layout.wrapContentHeight; import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.lazy.rememberLazyListState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable; import androidx.compose.runtime.CompositionLocalProvider; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.clipToBounds; import androidx.compose.ui.graphics.Brush; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.input.pointer.pointerInput; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalHapticFeedback; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.formatClockTime; import ai.pebble.android.data.formatDurationMs; import ai.pebble.android.data.formatStamp; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.copyToClipboard; import ai.pebble.android.ui.theme.scaledIconDp; import kotlinx.coroutines.delay
internal fun cleanCollabDisplayText(raw: String): String {
    val stripped = stripCollabWrapperHeader(raw)
    return stripped.ifEmpty { raw.trim() }
}
private fun isLongCollabBody(text: String): Boolean {
    if (text.length > 260) return true; var lines = 0
    for (ch in text) {
        if (ch == '\n') {
            lines++
            if (lines >= 6) return true
        }
    }
    return false
}
@Composable fun CollabSheetView(store: PebbleStore, botId: String, peerId: String, onClose: () -> Unit, onOpenMediaInStage: ((MessageMedia) -> Unit)? = null) {
    val p = LocalPalette.current; val surface = if (p.dark) p.card else p.page; var history by remember { mutableStateOf<List<ChatMessage>>(emptyList()) }; var loading by remember { mutableStateOf(false) }; var previewMedia by remember { mutableStateOf<MessageMedia?>(null) }; var expandedIds by remember { mutableStateOf<Set<String>>(emptySet()) }; val botIdx = store.botIndexOf(botId).coerceAtLeast(0); val peerIdx = store.botIndexOf(peerId).coerceAtLeast(0); val botObj = store.botById(botId); val peerObj = store.botById(peerId); val botName = botObj?.displayName ?: botId; val peerName = peerObj?.displayName ?: peerId; val botPal = p.bot(botId, botIdx, botObj?.color); val peerPal = p.bot(peerId, peerIdx, peerObj?.color); LaunchedEffect(botId, peerId) { loading = true; history = runCatching { store.loadCollabMessages(botId, peerId) }.getOrDefault(emptyList()); loading = false }
    val items = remember(history, store.msgs[botId], botId, peerId) {
        val peerTag = "bot:$peerId"; val map = linkedMapOf<String, ChatMessage>()
        history.forEach { map[it.id] = it }
        store.msgs[botId].orEmpty().filter { (it.role == "bot_out" || it.role == "bot_in") && (it.from == peerTag || it.to == peerTag) }
            .forEach { map[it.id] = it }
        map.values.sortedBy { it.createdAt.orEmpty() }
    }
    val listState = rememberLazyListState(); LaunchedEffect(items.size) { if (items.size > 2) { listState.scrollToItem(items.lastIndex) } }
    var imageGallery by remember(botId, peerId) { mutableStateOf<ImageGalleryPresentation?>(null) }
    fun openCollabImageGallery(media: MessageMedia) {
        val fallback = store.t("imageAltFallback")
        val gallery = buildChatImageGallery(items, allowForward = false, fallbackName = fallback)
        val idx = findGalleryIndexByMedia(gallery, media)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = null)
        } else {
            imageGallery = ImageGalleryPresentation(
                items = listOf(galleryItemFromMedia(media, fallbackName = fallback)),
                initialIndex = 0,
                onForwardMessage = null,
            )
        }
    }
    fun openCollabMarkdownImage(rawUrl: String, alt: String) {
        val fallback = store.t("imageAltFallback")
        val gallery = buildChatImageGallery(items, allowForward = false, fallbackName = fallback)
        val idx = findGalleryIndexByUrl(gallery, rawUrl)
        if (idx >= 0) {
            imageGallery = ImageGalleryPresentation(items = gallery, initialIndex = idx, onForwardMessage = null)
        } else {
            val requiresAuth = rawUrl.startsWith("/")
            imageGallery = ImageGalleryPresentation(
                items = listOf(
                    ImageGalleryItem(
                        id = "md:collab:$rawUrl",
                        sourceKind = ImageGallerySourceKind.MARKDOWN_INLINE,
                        url = rawUrl,
                        thumbUrl = if (requiresAuth) "$rawUrl${if (rawUrl.contains("?")) "&" else "?"}thumb=480" else null,
                        fileName = deriveImageFileName(rawUrl, null, alt.ifEmpty { fallback }),
                        alt = alt.ifEmpty { null },
                        requiresAuth = requiresAuth,
                        canForward = false,
                    ),
                ),
                initialIndex = 0,
                onForwardMessage = null,
            )
        }
    }
    imageGallery?.let { pres ->
        ImageGalleryDialog(store = store, presentation = pres, onDismiss = { imageGallery = null })
    }
    previewMedia?.let { media ->
        if (media.isImage) {
            LaunchedEffect(media) {
                openCollabImageGallery(media)
                previewMedia = null
            }
        } else {
            TextAttachmentPreviewSheet(
                store = store,
                source = TextAttachmentPreviewSource.Sent(media),
                onDismiss = { previewMedia = null },
            )
        }
    }
    val currentOpenCollabMarkdownImage by rememberUpdatedState(::openCollabMarkdownImage)
    val collabMdImageHandler: (String, String) -> Unit = remember(botId, peerId) { { rawUrl, alt -> currentOpenCollabMarkdownImage(rawUrl, alt) } }
    CompositionLocalProvider(LocalMarkdownImagePreviewHandler provides collabMdImageHandler, LocalMarkdownMediaStore provides store) {
    Column(modifier = Modifier .fillMaxWidth() .background(surface)) { Unit;
        Row(modifier = Modifier .fillMaxWidth() .padding(start = 16.dp, end = 6.dp, top = 2.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
            BotAvatar(id = peerId, size = 20.dp, index = peerIdx, avatar = peerObj?.avatar, color = peerObj?.color)
            Column(modifier = Modifier.weight(1f)) { Text(text = "$botName ↔ $peerName", color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis) }
            if (items.isNotEmpty()) { Text(text = store.t("collabCount", mapOf("count" to items.size.toString())), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1) }
            IconButton(onClick = onClose) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text2) }
        }
        HorizontalDivider(thickness = 0.5.dp, color = p.s2)
        Box(modifier = Modifier .fillMaxWidth() .weight(1f, fill = false) .heightIn(min = 180.dp, max = 560.dp)) { Unit;
            when {
                loading && items.isEmpty() -> { CircularProgressIndicator(color = p.accent, modifier = Modifier .align(Alignment.Center) .padding(vertical = 36.dp)) }
                items.isEmpty() -> { Text(text = store.t("collabEmpty"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier .align(Alignment.Center) .padding(vertical = 36.dp)) }
                else -> {
                    LazyColumn(state = listState, modifier = Modifier.fillMaxWidth(), contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) { Unit;
                        itemsIndexed(items, key = { _, m -> m.id }) { idx, m ->
                            val stamp = remember(items, idx) {
                                val cur = m.createdAt
                                if (cur.isNullOrBlank()) null
                                else if (idx == 0) formatStamp(cur).ifBlank { null }
                                else {
                                    val prev = items[idx - 1].createdAt; val t1 = parseIsoInstant(prev)?.toEpochMilli(); val t2 = parseIsoInstant(cur)?.toEpochMilli()
                                    if (t1 != null && t2 != null && (t2 - t1) <= 300_000L) null
                                    else formatStamp(cur).ifBlank { null }
                                }
                            }
                            val isOut = m.role == "bot_out"; CollabEntryItem(store = store, msg = m, stamp = stamp, isOut = isOut, senderId = if (isOut) botId else peerId, senderIdx = if (isOut) botIdx else peerIdx, senderObj = if (isOut) botObj else peerObj, senderName = if (isOut) botName else peerName, targetName = if (isOut) peerName else botName, accentInk = if (isOut) botPal.collabInk else peerPal.collabInk, surface = surface, expanded = expandedIds.contains(m.id), onToggleExpand = { expandedIds = if (expandedIds.contains(m.id)) { expandedIds - m.id } else { expandedIds + m.id } }, onPreviewMedia = { previewMedia = it }, onOpenMediaInStage = onOpenMediaInStage)
                        }
                    }
                }
            }
        }
    }
    }
}
@Composable internal fun CollabEntryItem(
    store: PebbleStore,
    msg: ChatMessage,
    stamp: String?,
    isOut: Boolean,
    senderId: String,
    senderIdx: Int,
    senderObj: ai.pebble.android.data.BotStatus?,
    senderName: String,
    targetName: String,
    accentInk: Color,
    surface: Color,
    expanded: Boolean,
    onToggleExpand: () -> Unit,
    onPreviewMedia: (MessageMedia) -> Unit,
    onOpenMediaInStage: ((MessageMedia) -> Unit)? = null,
    flat: Boolean = false,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    var copied by remember(msg.id) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1400)
            copied = false
        }
    }
    val displayText = remember(msg.id, msg.body) { cleanCollabDisplayText(msg.body) }
    val collapsible = remember(displayText) { isLongCollabBody(displayText) }
    val clamped = collapsible && !expanded
    val cardBg = if (p.dark) p.s1 else p.card
    val fadeColor = if (flat || !isOut) surface else cardBg
    val metaText = remember(msg.createdAt, msg.durationMs, msg.costUsd) {
        listOfNotNull(
            formatClockTime(msg.createdAt).ifBlank { null },
            formatDurationMs(msg.durationMs).ifBlank { null },
            msg.costUsd?.takeIf { it > 0 }?.let { ai.pebble.android.data.formatCostUsd(it) },
        ).joinToString(" · ")
    }
    val currentOnToggle by rememberUpdatedState(onToggleExpand)
    val bodyToggleModifier = if (collapsible) {
        Modifier
            .testTag("collab.entry.foldBody")
            .pointerInput(msg.id) {
                detectTapGestures(onTap = { currentOnToggle() })
            }
    } else {
        Modifier
    }
    val hasCopyButton = displayText.isNotEmpty()
    val entryContent: @Composable () -> Unit = {
        if (displayText.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .then(if (clamped) Modifier.height(148.dp).clipToBounds() else Modifier),
            ) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .then(if (clamped) Modifier.wrapContentHeight(align = Alignment.Top, unbounded = true) else Modifier)
                        .then(bodyToggleModifier),
                ) {
                    MarkdownText(text = displayText, selectable = !clamped)
                }
                if (clamped) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .fillMaxWidth()
                            .height(48.dp)
                            .background(Brush.verticalGradient(colors = listOf(fadeColor.copy(alpha = 0f), fadeColor))),
                    )
                }
            }
        }
        if (!msg.media.isNullOrEmpty()) {
            MediaGrid(
                store = store,
                media = msg.media,
                onPreviewMedia = onPreviewMedia,
                onOpenMediaInStage = onOpenMediaInStage,
            )
        }
        if (collapsible) {
            TextButton(
                onClick = onToggleExpand,
                modifier = Modifier.testTag("collab.entry.expandToggle"),
                contentPadding = PaddingValues(horizontal = 4.dp, vertical = 0.dp),
            ) {
                Text(
                    text = store.t(if (expanded) "collabShowLess" else "collabShowMore"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                )
                Spacer(modifier = Modifier.width(2.dp))
                Icon(
                    painter = painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                    contentDescription = null,
                    tint = p.text2,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .then(
                if (flat) {
                    Modifier.padding(
                        top = if (hasCopyButton) 2.dp else 10.dp,
                        bottom = 12.dp,
                    )
                } else {
                    Modifier
                },
            ),
        verticalArrangement = Arrangement.spacedBy(if (flat) 2.dp else 6.dp),
    ) {
        if (stamp != null) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .then(if (flat) Modifier.padding(horizontal = 12.dp, vertical = 2.dp) else Modifier),
                contentAlignment = Alignment.Center,
            ) {
                Text(text = stamp, color = p.mute, fontSize = PebbleFont.caption)
            }
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .then(
                    if (flat) {
                        Modifier.padding(
                            start = 12.dp,
                            end = if (hasCopyButton) 0.dp else 12.dp,
                        )
                    } else {
                        Modifier
                    },
                ),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(
                modifier = Modifier.weight(1f),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                BotAvatar(
                    id = senderId,
                    size = 16.dp,
                    index = senderIdx,
                    avatar = senderObj?.avatar,
                    color = senderObj?.color,
                )
                Text(
                    text = senderName,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                Text(
                    text = "→ $targetName",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (metaText.isNotEmpty()) {
                Text(
                    text = metaText,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            if (hasCopyButton) {
                IconButton(
                    onClick = {
                        copyToClipboard(context, displayText)
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        copied = true
                    },
                ) {
                    Icon(
                        painter = painterResource(if (copied) PebbleIcons.Check else PebbleIcons.ContentPaste),
                        contentDescription = store.t(if (copied) "copied" else "copy"),
                        tint = if (copied) p.sageInk else p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                }
            }
        }
        if (flat) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp)
                    .testTag("collab.entry.flatBody"),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                entryContent()
            }
        } else {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(IntrinsicSize.Min),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Box(
                    modifier = Modifier
                        .width(2.5.dp)
                        .fillMaxHeight()
                        .padding(vertical = 2.dp)
                        .clip(CircleShape)
                        .background(accentInk.copy(alpha = 0.85f))
                        .testTag("collab.entry.rail"),
                )
                Column(
                    modifier = Modifier
                        .weight(1f)
                        .then(
                            if (isOut) {
                                Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(cardBg)
                                    .padding(horizontal = 12.dp, vertical = 10.dp)
                            } else {
                                Modifier.padding(vertical = 2.dp)
                            },
                        ),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    entryContent()
                }
            }
        }
    }
}
