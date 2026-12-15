package ai.pebble.android.ui.chat

import android.content.Intent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.countToolCalls
import ai.pebble.android.data.formatClockTime
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatTokenSpeed
import ai.pebble.android.data.formatPercent
import ai.pebble.android.data.formatToolSummary
import ai.pebble.android.data.normalizeToolLabel
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import android.graphics.BitmapFactory
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.util.Locale
import androidx.compose.ui.res.painterResource
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.scaledIconDp

internal val ChatThreadMaxWidth = 760.dp
internal val ChatBubbleMaxWidth = 540.dp

internal fun chatHorizontalPadding(compact: Boolean, inDesktopSidebar: Boolean) =
    if (inDesktopSidebar || compact) 12.dp else 24.dp

internal fun chatBubbleMaxWidthFraction(
    inSidebar: Boolean,
    compact: Boolean = false,
    isUser: Boolean = false,
): Float = when {
    inSidebar -> 0.86f
    compact -> if (isUser) 0.82f else 0.94f
    else -> 0.80f
}

internal fun chatBubbleMaxWidthCap(inSidebar: Boolean): Dp =
    if (inSidebar) Dp.Unspecified else ChatBubbleMaxWidth

@Composable
internal fun ChatBubbleRow(
    alignEnd: Boolean,
    maxWidthFraction: Float,
    modifier: Modifier = Modifier,
    maxBubbleWidth: Dp = Dp.Unspecified,
    lockWrappedWidth: Boolean = true,
    content: @Composable () -> Unit,
) {
    Layout(
        content = content,
        modifier = modifier.fillMaxWidth(),
    ) { measurables, constraints ->
        val measurable = measurables.firstOrNull()
            ?: return@Layout layout(constraints.maxWidth, 0) {}
        val maxRowW = constraints.maxWidth
        val fracCap = (maxRowW * maxWidthFraction).toInt().coerceAtLeast(1)
        val absCap = if (maxBubbleWidth != Dp.Unspecified) {
            maxBubbleWidth.roundToPx().coerceAtLeast(1)
        } else {
            fracCap
        }
        val cappedW = minOf(fracCap, absCap)
        val placeable = measurable.measure(constraints.copy(minWidth = 0, maxWidth = cappedW))
        layout(maxRowW, placeable.height) {
            val x = if (alignEnd) (maxRowW - placeable.width).coerceAtLeast(0) else 0
            placeable.placeRelative(x, 0)
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun MessageBubble(
    store: PebbleStore,
    msg: ChatMessage,
    soft: Color,
    onPreviewMedia: (MessageMedia) -> Unit,
    modifier: Modifier = Modifier,
    showCollabHeader: Boolean = true,
    bubbleColor: Color? = null,
    botId: String = "",
    botName: String = "",
    accentColor: Color? = null,
    inSidebar: Boolean = false,
    compact: Boolean = false,
    suppressedTaskFooterIds: Set<String> = emptySet(),
    onOpenStageRef: ((StageRef) -> Unit)? = null,
    onReply: ((ChatMessage, String?) -> Unit)? = null,
    onSelectText: ((ChatMessage) -> Unit)? = null,
    onJumpToMessage: ((String) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val bubbleShape = if (inSidebar) RoundedCornerShape(16.dp) else PebbleDimens.bubbleShape
    val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp
    val vPad = if (inSidebar) 9.dp else 10.dp
    val maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = false)
    val userMaxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = true)
    val maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar)
    val resolvedBotName = botName.ifEmpty { store.bots.firstOrNull { it.id == botId }?.displayName ?: botId }
    val resolvedAccent = accentColor ?: p.accent
    val hasActionMenu = onReply != null || onSelectText != null
    val hasCopyableText = msg.body.isNotBlank()
    var menuOpen by remember(msg.id) { mutableStateOf(false) }

    when (msg.role) {
        "user" -> {
            val allMedia = msg.media.orEmpty()
            val userImages = allMedia.filter { it.isImage }
            val userFiles = allMedia.filterNot { it.isImage }
            val trimmedBody = msg.body.trim()
            val showBubble = trimmedBody.isNotEmpty() || userFiles.isNotEmpty() || msg.replyTo != null
            val botIdx = store.bots.indexOfFirst { it.id == botId }
            val botCustom = if (botIdx >= 0) store.bots[botIdx].color else null
            val linkColor = p.bot(botId, botIdx.coerceAtLeast(0), botCustom).collabInk

            Column(
                modifier = modifier.fillMaxWidth(),
                horizontalAlignment = Alignment.End,
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (userImages.isNotEmpty()) {
                    ChatBubbleRow(
                        alignEnd = true,
                        maxWidthFraction = userMaxWidthFraction,
                        maxBubbleWidth = maxBubbleWidth,
                        lockWrappedWidth = false,
                    ) {
                        UserImageThumbStrip(
                            store = store,
                            images = userImages,
                            alignEnd = true,
                            onPreviewMedia = onPreviewMedia,
                        )
                    }
                }
                if (showBubble) {
                    ChatBubbleRow(
                        alignEnd = true,
                        maxWidthFraction = userMaxWidthFraction,
                        maxBubbleWidth = maxBubbleWidth,
                    ) {
                        Box {
                            Surface(
                                color = if (inSidebar && p.dark) p.s2 else soft,
                                shape = bubbleShape,
                                modifier = if (hasActionMenu) {
                                    Modifier
                                        .clip(bubbleShape)
                                        .combinedClickable(
                                            onClick = {},
                                            onLongClick = {
                                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                menuOpen = true
                                            },
                                        )
                                } else {
                                    Modifier
                                },
                            ) {
                                Column(
                                    modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
                                    horizontalAlignment = Alignment.Start,
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    msg.replyTo?.let { reply ->
                                        MessageReplyReferenceCard(
                                            store = store,
                                            reply = reply,
                                            botName = resolvedBotName,
                                            accentColor = resolvedAccent,
                                            onUserBubble = true,
                                            onJump = onJumpToMessage,
                                        )
                                    }
                                    if (trimmedBody.isNotEmpty()) {
                                        val userBody: @Composable () -> Unit = {
                                            if (userImages.isNotEmpty()) {
                                                UserMessageInlineText(
                                                    store = store,
                                                    text = msg.body,
                                                    images = userImages,
                                                    linkColor = linkColor,
                                                    onPreviewMedia = onPreviewMedia,
                                                )
                                            } else {
                                                Text(
                                                    text = msg.body,
                                                    color = p.text,
                                                    fontSize = PebbleFont.body,
                                                    lineHeight = PebbleFont.body * 1.45f,
                                                )
                                            }
                                        }
                                        if (hasActionMenu) {
                                            userBody()
                                        } else {
                                            SelectionContainer { userBody() }
                                        }
                                    }
                                    if (userFiles.isNotEmpty()) {
                                        MediaGrid(
                                            store = store,
                                            media = userFiles,
                                            hideImages = true,
                                            onPreviewMedia = onPreviewMedia,
                                        )
                                    }
                                }
                            }
                            if (hasActionMenu) {
                                MessageActionMenu(
                                    expanded = menuOpen,
                                    onDismiss = { menuOpen = false },
                                    store = store,
                                    hasText = hasCopyableText,
                                    onReply = onReply?.let { cb -> { cb(msg, null) } },
                                    onCopy = {
                                        copyToClipboard(context, msg.body)
                                        store.showToast(store.t("copied"))
                                    },
                                    onSelectText = onSelectText?.let { cb -> { cb(msg) } },
                                )
                            }
                        }
                    }
                }
                val isRead = !msg.botReadAt.isNullOrBlank()
                val readLabelKey = when {
                    isRead -> "queueSteerRead"
                    msg.steered == true -> "queueSteerUnread"
                    else -> "msgBotUnread"
                }
                Row(
                    modifier = Modifier.padding(end = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(3.dp),
                ) {
                    if (isRead) {
                        Icon(
                            painter = painterResource(PebbleIcons.Check),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(12.dp),
                        )
                    }
                    Text(
                        text = store.t(readLabelKey),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
            }
        }
        "assistant" -> {
            val clock = formatClockTime(msg.createdAt)
            val toolCalls = countToolCalls(msg.tools)
            val dur = formatDurationMs(msg.durationMs)
            val tps = formatTokenSpeed(msg.outputTokens, msg.durationMs)
            val meta = buildList {
                if (clock.isNotEmpty()) add(clock)
                if (toolCalls > 0) add(store.t("msgToolCalls", mapOf("count" to toolCalls)))
                if (dur.isNotEmpty()) add(store.t("msgDuration", mapOf("dur" to dur)))
                if (tps.isNotEmpty()) add(store.t("msgTps", mapOf("tps" to tps)))
                if (store.showContextStatsInChatFor(botId)) {
                    addAll(formatReplyContextMeta(store, msg))
                }
                val cost = msg.costUsd ?: 0.0
                if (cost > 0.0) add(String.format(Locale.US, "$%.4f", cost))
            }

            ChatBubbleRow(
                alignEnd = false,
                maxWidthFraction = maxWidthFraction,
                maxBubbleWidth = maxBubbleWidth,
                modifier = modifier,
            ) {
                Box {
                    Surface(
                        modifier = Modifier
                            .testTag("chat.message.assistant")
                            .then(
                                if (hasActionMenu) {
                                    Modifier
                                        .clip(bubbleShape)
                                        .combinedClickable(
                                            onClick = {},
                                            onLongClick = {
                                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                menuOpen = true
                                            },
                                        )
                                } else {
                                    Modifier
                                },
                            ),
                        color = if (inSidebar) p.s1 else p.card,
                        shape = bubbleShape,
                    ) {
                        Column(
                            modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            val from = msg.from.orEmpty()
                            if (from.startsWith("routine:")) {
                                Text(
                                    text = store.t("routineReceiptFrom", mapOf("name" to from.removePrefix("routine:"))),
                                    color = p.accent,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                            msg.replyTo?.let { reply ->
                                MessageReplyReferenceCard(
                                    store = store,
                                    reply = reply,
                                    botName = resolvedBotName,
                                    accentColor = resolvedAccent,
                                    onUserBubble = false,
                                    onJump = onJumpToMessage,
                                )
                            }
                            if (msg.body.isNotEmpty()) {
                                androidx.compose.runtime.CompositionLocalProvider(
                                    LocalMarkdownMessageContext provides MarkdownMessageContext(
                                        role = msg.role,
                                        originHost = msg.originHost,
                                    ),
                                ) {
                                    MarkdownText(text = msg.body, selectable = !hasActionMenu)
                                }
                            }
                            MediaGrid(store = store, media = msg.media.orEmpty(), onPreviewMedia = onPreviewMedia)
                            if (meta.isNotEmpty()) {
                                Text(
                                    text = meta.joinToString(" · "),
                                    color = p.mute,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                            val taskStage = msg.stage?.takeIf {
                                it.resolvedKind == ai.pebble.android.data.StageKind.TASK &&
                                    !it.taskId.isNullOrBlank() &&
                                    it.taskId !in suppressedTaskFooterIds
                            }
                            if (taskStage != null) {
                                val tid = taskStage.taskId.orEmpty()
                                val targetBotId = msg.botId.orEmpty().ifEmpty { botId }
                                val liveTask = store.tasks[targetBotId].orEmpty().firstOrNull { it.id == tid }
                                val statusRaw = liveTask?.status ?: taskStage.subtitle.orEmpty().ifEmpty { "completed" }
                                val (fg, bg) = taskStatusColors(statusRaw, p)
                                val label = taskStage.title.orEmpty().ifEmpty { liveTask?.displayTitle ?: tid }
                                androidx.compose.material3.HorizontalDivider(color = p.s2, thickness = 0.5.dp)
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .clickable { onOpenStageRef?.invoke(taskStage) }
                                        .padding(vertical = 6.dp)
                                        .testTag("chat.message.taskFooter"),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.weight(1f),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        ai.pebble.android.ui.theme.BotAvatar(
                                            id = liveTask?.let(::subBotAvatarSeed) ?: "$targetBotId:$tid",
                                            size = 18.dp,
                                            color = parentBotColorHex(targetBotId, store.bots),
                                            busy = isSubBotRunning(statusRaw),
                                            subBot = true,
                                        )
                                        Text(
                                            text = label,
                                            color = p.text,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                        Surface(color = bg, shape = CircleShape) {
                                            Text(
                                                text = taskStatusText(statusRaw, store),
                                                color = fg,
                                                fontSize = PebbleFont.caption,
                                                fontWeight = FontWeight.SemiBold,
                                                maxLines = 1,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                                            )
                                        }
                                    }
                                    Text(
                                        text = "${store.t("stageOpenAction")} ›",
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                    )
                                }
                            }
                        }
                    }
                    if (hasActionMenu) {
                        MessageActionMenu(
                            expanded = menuOpen,
                            onDismiss = { menuOpen = false },
                            store = store,
                            hasText = hasCopyableText,
                            onReply = onReply?.let { cb -> { cb(msg, null) } },
                            onCopy = {
                                copyToClipboard(context, msg.body)
                                store.showToast(store.t("copied"))
                            },
                            onSelectText = onSelectText?.let { cb -> { cb(msg) } },
                        )
                    }
                }
            }
        }
        "agent_reply" -> {
            AgentReplyBubble(
                store = store,
                msg = msg,
                botId = botId,
                inSidebar = inSidebar,
                compact = compact,
                onPreviewMedia = onPreviewMedia,
                modifier = modifier.testTag("chat.message.agent_reply"),
            )
        }
        "bot_out", "bot_in" -> {
            val isOut = msg.role == "bot_out"
            val rawPeer = (if (isOut) msg.to else msg.from).orEmpty().removePrefix("bot:")
            val senderId = if (isOut) botId.ifEmpty { rawPeer } else rawPeer
            val senderIdx = store.bots.indexOfFirst { it.id == senderId }.coerceAtLeast(0)
            val senderBot = store.bots.getOrNull(senderIdx)
            val senderPal = p.bot(senderId, senderIdx, senderBot?.color)
            ChatBubbleRow(
                alignEnd = isOut,
                maxWidthFraction = maxWidthFraction,
                maxBubbleWidth = maxBubbleWidth,
                modifier = modifier,
            ) {
                Surface(
                    color = bubbleColor ?: senderPal.collabBg,
                    shape = bubbleShape,
                ) {
                    Column(
                        modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (showCollabHeader) {
                            val peerDisplay = store.bots.firstOrNull { it.id == rawPeer }?.displayName ?: rawPeer
                            val label = if (isOut) {
                                store.t("delegateTo", mapOf("peer" to peerDisplay))
                            } else {
                                store.t("fromPeer", mapOf("peer" to peerDisplay))
                            }
                            Text(
                                text = label,
                                color = senderPal.collabInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                        if (msg.body.isNotEmpty()) {
                            androidx.compose.runtime.CompositionLocalProvider(
                                LocalMarkdownMessageContext provides MarkdownMessageContext(
                                    role = msg.role,
                                    originHost = msg.originHost,
                                ),
                            ) {
                                MarkdownText(text = msg.body)
                            }
                        }
                        MediaGrid(store = store, media = msg.media.orEmpty(), onPreviewMedia = onPreviewMedia)
                    }
                }
            }
        }
        "stage" -> {
            val st = msg.stage
            if (st != null) {
                val targetBotId = msg.botId.orEmpty().ifEmpty { botId }
                val isSubBotRef = (st.resolvedKind == ai.pebble.android.data.StageKind.TASK && !st.taskId.isNullOrBlank()) ||
                    (st.resolvedKind == ai.pebble.android.data.StageKind.RIPPLE && !st.rippleId.isNullOrBlank())
                Row(
                    modifier = modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.Start,
                ) {
                    if (isSubBotRef) {
                        SubBotTimelineCard(
                            store = store,
                            botId = targetBotId,
                            stageRef = st,
                            inSidebar = inSidebar,
                            onOpenStageRef = onOpenStageRef,
                        )
                    } else {
                        StageJumpCard(
                            store = store,
                            ref = st,
                            inSidebar = inSidebar,
                            onOpen = { onOpenStageRef?.invoke(st) },
                        )
                    }
                }
            }
        }
        "card" -> {
            val card = msg.card
            if (card != null) {
                val targetBotId = msg.botId?.takeIf { it.isNotBlank() } ?: botId
                Row(
                    modifier = modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.Start,
                ) {
                    ActionCardView(
                        store = store,
                        card = card,
                        botId = targetBotId,
                        inSidebar = inSidebar,
                        modifier = Modifier.testTag("chat.message.card"),
                    )
                }
            }
        }
        "context_rotation" -> {
            if (!store.showContextStatsInChatFor(botId) && msg.rotation?.reason != "auto_compact") return
            ContextRotationDivider(
                store = store,
                msg = msg,
                modifier = modifier,
            )
        }
        else -> {
            if (msg.from == "command") {
                ChatBubbleRow(
                    alignEnd = false,
                    maxWidthFraction = maxWidthFraction,
                    maxBubbleWidth = maxBubbleWidth,
                    modifier = modifier,
                ) {
                    Surface(
                        color = if (inSidebar) p.s1 else p.card,
                        shape = bubbleShape,
                    ) {
                        SelectionContainer {
                            Text(
                                text = msg.body,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.body,
                                color = p.text,
                                modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
                            )
                        }
                    }
                }
            } else if (msg.from == "error") {
                val errStage = msg.stage
                val errTaskId = errStage?.taskId?.takeIf { it.isNotBlank() }
                ChatErrorCard(
                    store = store,
                    text = msg.body,
                    modifier = modifier,
                    inSidebar = inSidebar,
                    taskId = errTaskId,
                    onOpenTask = if (errStage != null && errTaskId != null && onOpenStageRef != null) {
                        { onOpenStageRef(errStage) }
                    } else null,
                )
            } else {
                SelectionContainer {
                    Text(
                        text = msg.body,
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        textAlign = TextAlign.Center,
                        modifier = modifier.fillMaxWidth(),
                    )
                }
            }
        }
    }
}

internal fun formatAgentReplyPillMeta(
    t: (String, Map<String, Any>) -> String,
    msg: ChatMessage,
    omitToolCount: Boolean = false,
): String {
    val parts = buildList {
        if (!omitToolCount) {
            val toolCalls = countToolCalls(msg.tools)
            if (toolCalls > 0) {
                add(t("msgToolCalls", mapOf("count" to toolCalls)))
            }
        }
        val durMs = msg.durationMs ?: 0.0
        if (durMs >= 1000.0) {
            val dur = formatDurationMs(durMs)
            if (dur.isNotEmpty()) add(dur)
        }
    }
    return parts.joinToString(" \u00b7 ")
}

@Composable
private fun AgentReplyBubble(
    store: PebbleStore,
    msg: ChatMessage,
    botId: String,
    inSidebar: Boolean,
    compact: Boolean = false,
    onPreviewMedia: (MessageMedia) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val expanded = store.expandedReplyKeys[msg.id] == true
    val msgTools = msg.tools.orEmpty().map { normalizeToolLabel(it) }.filter { it.isNotEmpty() }
    val semanticSummary = formatToolSummary(msgTools, store::t)
    val pillMeta = formatAgentReplyPillMeta(store::t, msg, omitToolCount = semanticSummary.isNotEmpty())

    ChatBubbleRow(
        alignEnd = false,
        maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = false),
        maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar),
        lockWrappedWidth = false,
        modifier = modifier,
    ) {
        Column(
            horizontalAlignment = Alignment.Start,
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val haptic = LocalHapticFeedback.current
            Row(
                modifier = Modifier
                    .heightIn(min = 36.dp)
                    .clickable {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        store.expandedReplyKeys[msg.id] = !expanded
                    }
                    .padding(vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Icon(
                    painter = painterResource(if (expanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                    contentDescription = store.t(if (expanded) "agentReplyCollapse" else "agentReplyExpand"),
                    tint = p.mute,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
                Text(
                    text = semanticSummary.ifEmpty { store.t("agentReplyLabel") },
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (pillMeta.isNotEmpty()) {
                    Text(
                        text = "\u00b7 $pillMeta",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }

            AnimatedVisibility(visible = expanded) {
                val clock = formatClockTime(msg.createdAt)
                val tps = formatTokenSpeed(msg.outputTokens, msg.durationMs)
                val footerMeta = buildList {
                    if (clock.isNotEmpty()) add(clock)
                    if (tps.isNotEmpty()) add(store.t("msgTps", mapOf("tps" to tps)))
                    if (store.showContextStatsInChatFor(botId)) {
                        addAll(formatReplyContextMeta(store, msg))
                    }
                    val cost = msg.costUsd ?: 0.0
                    if (cost > 0.0) add(String.format(Locale.US, "$%.4f", cost))
                }

                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(IntrinsicSize.Min)
                        .padding(start = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .width(2.dp)
                            .fillMaxHeight()
                            .background(p.s2),
                    )
                    Column(
                        modifier = Modifier
                            .weight(1f)
                            .padding(vertical = 2.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (msgTools.isNotEmpty()) {
                            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                msgTools.forEach { toolName ->
                                    Text(
                                        text = toolName,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                        if (msg.body.isNotEmpty()) {
                            androidx.compose.runtime.CompositionLocalProvider(
                                LocalMarkdownMessageContext provides MarkdownMessageContext(
                                    role = msg.role,
                                    originHost = msg.originHost,
                                ),
                            ) {
                                MarkdownText(text = msg.body)
                            }
                        }
                        MediaGrid(store = store, media = msg.media.orEmpty(), onPreviewMedia = onPreviewMedia)
                        if (footerMeta.isNotEmpty()) {
                            Text(
                                text = footerMeta.joinToString(" \u00b7 "),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
            }
        }
    }
}

internal fun formatReplyContextMeta(
    store: PebbleStore,
    msg: ChatMessage,
): List<String> = formatReplyContextMeta(store::t, msg)

internal fun formatReplyContextMeta(
    t: (String, Map<String, Any>) -> String,
    msg: ChatMessage,
): List<String> = buildList {
    val ctxTokens = msg.contextTokens ?: 0
    if (ctxTokens > 0) {
        add(t("msgCtxTokens", mapOf("tokens" to formatCompactTokens(ctxTokens))))
    }
    val hitRate = msg.cacheHitRate
    if (hitRate != null) {
        if (hitRate > 0.0) {
            add(t("msgCacheHit", mapOf("pct" to formatPercent(hitRate))))
        } else {
            add(t("msgCacheCold", emptyMap()))
        }
    }
}

private val inlineImageTokenRegex = Regex("""\[(?:Image|\u56fe\u7247)\s*#(\d+)]""", RegexOption.IGNORE_CASE)
private val multiSpaceTabRegex = Regex("[ \t]{2,}")

internal fun insertImageTokensIntoDraft(draft: String, startIndex: Int, count: Int): String =
    insertImageTokensAtCursor(draft, draft.length, draft.length, startIndex, count).first

internal fun insertImageTokensAtCursor(
    draft: String,
    selectionStart: Int,
    selectionEnd: Int,
    startIndex: Int,
    count: Int,
): Pair<String, Int> {
    if (count <= 0) return draft to selectionEnd.coerceIn(0, draft.length)
    val s = selectionStart.coerceIn(0, draft.length)
    val e = selectionEnd.coerceIn(s, draft.length)
    val before = draft.substring(0, s)
    val after = draft.substring(e)
    val tokens = (0 until count).joinToString(" ") { "[Image #${startIndex + it}]" }
    val lead = if (before.isNotEmpty() && !before.last().isWhitespace()) " " else ""
    val trail = if (after.isEmpty() || !after.first().isWhitespace()) " " else ""
    val inserted = "$lead$tokens$trail"
    val next = before + inserted + after
    val nextCursor = before.length + inserted.length
    return next to nextCursor
}

internal fun removeImageTokenFromDraft(draft: String, removedIndex: Int): String {
    if (draft.isEmpty() || removedIndex <= 0) return draft
    var out = inlineImageTokenRegex.replace(draft) { mr ->
        val num = mr.groupValues[1].toIntOrNull() ?: return@replace mr.value
        when {
            num == removedIndex -> ""
            num > removedIndex -> "[Image #${num - 1}]"
            else -> mr.value
        }
    }
    out = out.replace(multiSpaceTabRegex, " ")
    return if (out.isBlank()) "" else out
}

@Composable
internal fun UserImageThumbStrip(
    store: PebbleStore,
    images: List<MessageMedia>,
    alignEnd: Boolean,
    onPreviewMedia: (MessageMedia) -> Unit,
) {
    if (images.isEmpty()) return
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState()),
        horizontalArrangement = if (alignEnd) Arrangement.spacedBy(6.dp, Alignment.End) else Arrangement.spacedBy(6.dp, Alignment.Start),
    ) {
        images.forEachIndexed { idx, img ->
            Box(
                modifier = Modifier
                    .size(72.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .border(1.dp, p.s2, RoundedCornerShape(12.dp))
                    .clickable { onPreviewMedia(img) },
            ) {
                AuthMediaImage(
                    store = store,
                    path = img.thumbUrl(320),
                    modifier = Modifier.fillMaxSize(),
                )
                Box(
                    modifier = Modifier
                        .align(Alignment.BottomStart)
                        .padding(4.dp)
                        .clip(RoundedCornerShape(6.dp))
                        .background(Color.Black.copy(alpha = 0.64f))
                        .padding(horizontal = 5.dp, vertical = 1.dp),
                ) {
                    Text(
                        text = "#${idx + 1}",
                        color = Color.White,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }
}

@Composable
internal fun UserMessageInlineText(
    store: PebbleStore,
    text: String,
    images: List<MessageMedia>,
    linkColor: Color,
    onPreviewMedia: (MessageMedia) -> Unit,
) {
    val p = LocalPalette.current
    val linkStyles = remember(linkColor) {
        TextLinkStyles(
            style = SpanStyle(
                color = linkColor,
                fontWeight = FontWeight.Medium,
                textDecoration = TextDecoration.Underline,
            ),
        )
    }
    val annotated = remember(text, images, linkColor, store.resolvedLang, store.langRevision) {
        buildAnnotatedString {
            val referenced = mutableSetOf<Int>()
            var cursor = 0
            for (mr in inlineImageTokenRegex.findAll(text)) {
                val idx = mr.groupValues[1].toIntOrNull() ?: continue
                if (idx !in 1..images.size) continue
                if (mr.range.first > cursor) {
                    append(text.substring(cursor, mr.range.first))
                }
                val targetImg = images[idx - 1]
                val label = store.t("inlineImageRef", mapOf("n" to idx))
                withLink(
                    LinkAnnotation.Clickable(
                        tag = "img_$idx",
                        styles = linkStyles,
                        linkInteractionListener = { onPreviewMedia(targetImg) },
                    ),
                ) {
                    append(label)
                }
                referenced.add(idx)
                cursor = mr.range.last + 1
            }
            if (cursor < text.length) {
                append(text.substring(cursor))
            }
            val unreferenced = (1..images.size).filter { it !in referenced }
            if (unreferenced.isNotEmpty() && text.isNotBlank()) {
                if (!text.endsWith(" ") && !text.endsWith("\n")) {
                    append(" ")
                }
                unreferenced.forEachIndexed { pos, idx ->
                    if (pos > 0) append(" ")
                    val targetImg = images[idx - 1]
                    val label = store.t("inlineImageRef", mapOf("n" to idx))
                    withLink(
                        LinkAnnotation.Clickable(
                            tag = "img_$idx",
                            styles = linkStyles,
                            linkInteractionListener = { onPreviewMedia(targetImg) },
                        ),
                    ) {
                        append(label)
                    }
                }
            }
        }
    }
    Text(
        text = annotated,
        color = p.text,
        fontSize = PebbleFont.body,
        lineHeight = PebbleFont.body * 1.45f,
    )
}

@Composable
internal fun MediaGrid(
    store: PebbleStore,
    media: List<MessageMedia>,
    onPreviewMedia: (MessageMedia) -> Unit,
    hideImages: Boolean = false,
) {
    if (media.isEmpty()) return
    val images = if (hideImages) emptyList() else media.filter { it.isImage }
    val files = media.filterNot { it.isImage }

    if (images.isNotEmpty()) {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            images.chunked(2).forEach { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEach { img ->
                        val imgDesc = img.name?.takeIf { it.isNotBlank() } ?: store.t("imageAltFallback")
                        AuthMediaImage(
                            store = store,
                            path = img.thumbUrl(480),
                            modifier = Modifier
                                .then(
                                    if (images.size == 1) Modifier.widthIn(max = 280.dp)
                                    else Modifier.weight(1f)
                                )
                                .height(180.dp)
                                .clip(RoundedCornerShape(12.dp))
                                .semantics {
                                    contentDescription = imgDesc
                                    role = Role.Button
                                }
                                .clickable { onPreviewMedia(img) },
                        )
                    }
                }
            }
        }
    }

    if (files.isNotEmpty()) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            files.forEach { file ->
                FileAttachmentRow(store = store, file = file)
            }
        }
    }
}

private val authMediaCache = android.util.LruCache<String, ImageBitmap>(48)

@Composable
fun AuthMediaImage(
    store: PebbleStore,
    path: String,
    modifier: Modifier = Modifier,
    contentScale: ContentScale = ContentScale.Crop,
) {
    val p = LocalPalette.current
    val cacheKey = "${store.activeServer?.id.orEmpty()}|$path"
    var bitmap by remember(cacheKey) { mutableStateOf(authMediaCache.get(cacheKey)) }
    var failed by remember(cacheKey) { mutableStateOf(false) }

    LaunchedEffect(cacheKey) {
        if (bitmap != null) return@LaunchedEffect
        failed = false
        val decoded = withContext(Dispatchers.IO) {
            runCatching {
                val bytes = store.fetchMediaBytes(path)
                val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
                val maxSide = maxOf(bounds.outWidth, bounds.outHeight).coerceAtLeast(1)
                var sample = 1
                while (maxSide / (sample * 2) >= 1600) sample *= 2
                val opts = BitmapFactory.Options().apply { inSampleSize = sample }
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap()
            }.getOrNull()
        }
        if (decoded != null) {
            authMediaCache.put(cacheKey, decoded)
            bitmap = decoded
        } else {
            failed = true
        }
    }

    val loaded = bitmap
    if (loaded != null) {
        Image(
            bitmap = loaded,
            contentDescription = null,
            contentScale = contentScale,
            modifier = modifier,
        )
    } else {
        Box(
            modifier = modifier.background(p.s1),
            contentAlignment = Alignment.Center,
        ) {
            if (failed) {
                Icon(
                    painter = painterResource(PebbleIcons.Image),
                    contentDescription = null,
                    tint = p.mute,
                    modifier = Modifier.size(22.dp),
                )
            } else {
                CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.mute)
            }
        }
    }
}

@Composable
private fun FileAttachmentRow(
    store: PebbleStore,
    file: MessageMedia,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var loading by remember { mutableStateOf(false) }
    var errMsg by remember { mutableStateOf("") }

    val displayName = file.name?.trim()?.takeIf { it.isNotEmpty() } ?: file.id
    val sizeLabel = remember(file.size) {
        val bytes = file.size ?: 0L
        when {
            bytes <= 0L -> ""
            bytes < 1024L -> "$bytes B"
            bytes < 1024L * 1024L -> String.format(Locale.US, "%.1f KB", bytes / 1024.0)
            else -> String.format(Locale.US, "%.1f MB", bytes / (1024.0 * 1024.0))
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(12.dp))
                .background(p.s1)
                .clickable(enabled = !loading) {
                    loading = true
                    errMsg = ""
                    scope.launch {
                        try {
                            val data = store.fetchMediaBytes(file.url)
                            val uri = withContext(Dispatchers.IO) {
                                val rootDir = File(context.cacheDir, "pebble-files")
                                val dir = File(rootDir, ai.pebble.android.data.sanitizeTempFileName(file.id, "media")).apply { mkdirs() }
                                val safeName = ai.pebble.android.data.sanitizeTempFileName(
                                    displayName,
                                    ai.pebble.android.data.sanitizeTempFileName(file.id, "file"),
                                )
                                val dst = File(dir, safeName)
                                dst.writeBytes(data)
                                FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst)
                            }
                            val share = Intent(Intent.ACTION_SEND).apply {
                                type = file.mimeType ?: "*/*"
                                putExtra(Intent.EXTRA_STREAM, uri)
                                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                            }
                            context.startActivity(Intent.createChooser(share, displayName))
                        } catch (_: Throwable) {
                            errMsg = store.t("downloadFailed")
                        } finally {
                            loading = false
                        }
                    }
                }
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Icon(painterResource(PebbleIcons.Description), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp))
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Text(
                    text = displayName,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (sizeLabel.isNotEmpty()) {
                    Text(sizeLabel, color = p.mute, fontSize = PebbleFont.caption)
                }
            }
            if (loading) {
                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.mute)
            } else {
                Icon(painterResource(PebbleIcons.ArrowCircleDown), contentDescription = null, tint = p.mute, modifier = Modifier.size(20.dp))
            }
        }
        if (errMsg.isNotEmpty()) {
            Text(errMsg, color = p.danger, fontSize = PebbleFont.caption)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MediaPreviewDialog(
    store: PebbleStore,
    media: MessageMedia,
    onDismiss: () -> Unit,
) {
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false),
    ) {
        Scaffold(
            containerColor = Color.Black,
            topBar = {
                TopAppBar(
                    colors = TopAppBarDefaults.topAppBarColors(
                        containerColor = Color.Black.copy(alpha = 0.7f),
                        titleContentColor = Color.White,
                    ),
                    title = {
                        Text(
                            text = media.name ?: store.t("imageAltFallback"),
                            fontSize = PebbleFont.body,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    },
                    navigationIcon = {
                        IconButton(onClick = onDismiss) {
                            Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = Color.White)
                        }
                    },
                )
            },
        ) { inner ->
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(inner)
                    .background(Color.Black)
                    .pointerInput(Unit) {
                        detectTransformGestures { _, pan, zoom, _ ->
                            val nextScale = (scale * zoom).coerceIn(1f, 5f)
                            scale = nextScale
                            offset = if (nextScale > 1f) offset + pan else Offset.Zero
                        }
                    },
                contentAlignment = Alignment.Center,
            ) {
                AuthMediaImage(
                    store = store,
                    path = media.url,
                    contentScale = ContentScale.Fit,
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(12.dp)
                        .graphicsLayer(
                            scaleX = scale,
                            scaleY = scale,
                            translationX = offset.x,
                            translationY = offset.y,
                        ),
                )
            }
        }
    }
}
