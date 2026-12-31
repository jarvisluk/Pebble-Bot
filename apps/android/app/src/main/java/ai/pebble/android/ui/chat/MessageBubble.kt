package ai.pebble.android.ui.chat
import android.content.Intent; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.foundation.ExperimentalFoundationApi; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.combinedClickable; import androidx.compose.foundation.gestures.detectTapGestures; import androidx.compose.foundation.gestures.detectTransformGestures; import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.IntrinsicSize; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.defaultMinSize; import androidx.compose.foundation.layout.fillMaxHeight; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.width; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.layout.wrapContentHeight; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.InlineTextContent; import androidx.compose.foundation.text.appendInlineContent; import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton; import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableFloatStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.saveable.rememberSaveable; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.clipToBounds; import androidx.compose.ui.draw.drawBehind; import androidx.compose.ui.geometry.Offset; import androidx.compose.ui.graphics.Brush; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.graphics.asImageBitmap; import androidx.compose.ui.graphics.graphicsLayer; import androidx.compose.ui.hapticfeedback.HapticFeedbackType; import androidx.compose.ui.input.pointer.pointerInput; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.Role; import androidx.compose.ui.semantics.contentDescription; import androidx.compose.ui.semantics.role; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.semantics.stateDescription; import androidx.compose.ui.layout.ContentScale; import androidx.compose.ui.layout.Layout; import androidx.compose.ui.layout.layout; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag; import androidx.compose.ui.text.LinkAnnotation; import androidx.compose.ui.text.Placeholder; import androidx.compose.ui.text.PlaceholderVerticalAlign; import androidx.compose.ui.text.SpanStyle; import androidx.compose.ui.text.TextLinkStyles; import androidx.compose.ui.text.buildAnnotatedString; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextDecoration; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.text.withLink; import androidx.compose.ui.text.withStyle; import androidx.compose.ui.unit.Constraints; import androidx.compose.ui.unit.Dp; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import androidx.compose.ui.window.Dialog; import androidx.compose.ui.window.DialogProperties; import androidx.core.content.FileProvider; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.countToolCalls; import ai.pebble.android.data.formatClockTime; import ai.pebble.android.data.formatCompactTokens; import ai.pebble.android.data.formatDurationMs; import ai.pebble.android.data.formatTokenSpeed; import ai.pebble.android.data.formatPercent; import ai.pebble.android.data.formatToolSummary; import ai.pebble.android.data.normalizeToolLabel; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens
import android.graphics.BitmapFactory; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext; import java.io.File; import java.util.Locale; import androidx.compose.ui.res.painterResource; import ai.pebble.android.data.StageRef; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.copyToClipboard; import ai.pebble.android.ui.theme.scaledIconDp; internal val ChatThreadMaxWidth = 760.dp; internal val ChatBubbleMaxWidth = 540.dp; internal fun chatHorizontalPadding(compact: Boolean, inDesktopSidebar: Boolean) = if (inDesktopSidebar || compact) 12.dp else 24.dp
internal fun chatBubbleMaxWidthFraction(inSidebar: Boolean, compact: Boolean = false, isUser: Boolean = false): Float = when {
    inSidebar -> 0.86f
    compact -> if (isUser) 0.82f else 0.94f
    else -> 0.80f
}
internal const val BUBBLE_COLLAPSE_CHAR_THRESHOLD = 450
internal const val BUBBLE_COLLAPSE_NEWLINE_THRESHOLD = 12
internal val BUBBLE_COLLAPSED_MAX_HEIGHT = 240.dp

internal fun shouldCollapseBubbleText(text: String): Boolean {
    val len = text.length
    if (len == 0) return false
    if (len > BUBBLE_COLLAPSE_CHAR_THRESHOLD) return true
    var newlines = 0
    var i = 0
    while (i < len) {
        if (text[i] == '\n') {
            newlines += 1
            if (newlines >= BUBBLE_COLLAPSE_NEWLINE_THRESHOLD) return true
        }
        i += 1
    }
    return false
}

internal fun shouldCollapseMessage(role: String, text: String): Boolean =
    (role == "assistant" || role == "user") && shouldCollapseBubbleText(text)

@Composable
internal fun CollapsibleBubbleBody(
    expanded: Boolean,
    expandLabel: String,
    collapseLabel: String,
    onToggle: () -> Unit,
    fadeColor: Color = LocalPalette.current.card,
    toggleColor: Color = LocalPalette.current.text2,
    underlineColor: Color = toggleColor.copy(alpha = 0.45f),
    interactionEnabled: Boolean = true,
    onLongClick: (() -> Unit)? = null,
    content: @Composable () -> Unit,
) {
    val currentOnToggle by rememberUpdatedState(onToggle)
    val currentOnLongClick by rememberUpdatedState(onLongClick)
    val hasLongClick = interactionEnabled && onLongClick != null
    val bodyToggleModifier = if (interactionEnabled) {
        Modifier.pointerInput(hasLongClick) {
            detectTapGestures(
                onTap = { currentOnToggle() },
                onLongPress = if (hasLongClick) { { currentOnLongClick?.invoke() } } else null,
            )
        }
    } else {
        Modifier
    }
    if (!expanded) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(max = BUBBLE_COLLAPSED_MAX_HEIGHT)
                .clipToBounds(),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .wrapContentHeight(align = Alignment.Top, unbounded = true)
                    .testTag("chat.bubble.foldBody")
                    .then(bodyToggleModifier),
            ) {
                content()
            }
            val verticalFade = remember(fadeColor) {
                Brush.verticalGradient(
                    0f to fadeColor.copy(alpha = 0f),
                    0.55f to fadeColor.copy(alpha = 0.86f),
                    0.82f to fadeColor,
                    1f to fadeColor,
                )
            }
            val horizontalFade = remember(fadeColor) {
                Brush.horizontalGradient(
                    0f to fadeColor.copy(alpha = 0f),
                    0.36f to fadeColor.copy(alpha = 0.96f),
                    1f to fadeColor,
                )
            }
            Box(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .height(64.dp)
                    .background(verticalFade),
            )
            Box(
                contentAlignment = Alignment.BottomEnd,
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .then(if (interactionEnabled) Modifier.clickable(role = Role.Button, onClick = { currentOnToggle() }) else Modifier)
                    .testTag("chat.bubble.expandToggle")
                    .semantics {
                        stateDescription = "collapsed"
                    },
            ) {
                Box(
                    modifier = Modifier
                        .background(horizontalFade)
                        .padding(start = 28.dp, top = 2.dp),
                ) {
                    Text(
                        text = expandLabel,
                        color = toggleColor,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier
                            .padding(bottom = 1.dp)
                            .drawBehind {
                                val stroke = 1.dp.toPx()
                                val y = size.height - stroke / 2f
                                drawLine(
                                    color = underlineColor,
                                    start = Offset(0f, y),
                                    end = Offset(size.width, y),
                                    strokeWidth = stroke,
                                )
                            },
                    )
                }
            }
        }
    } else {
        Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("chat.bubble.foldBody")
                    .then(bodyToggleModifier),
            ) {
                content()
            }
            Box(
                contentAlignment = Alignment.CenterEnd,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Box(
                    contentAlignment = Alignment.CenterEnd,
                    modifier = Modifier
                        .layout { measurable, constraints ->
                            val placeable = measurable.measure(constraints)
                            val visualHeight = (placeable.height - 20.dp.roundToPx()).coerceAtLeast(24.dp.roundToPx())
                            layout(placeable.width, visualHeight) {
                                placeable.placeRelative(0, (visualHeight - placeable.height) / 2)
                            }
                        }
                        .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .then(if (interactionEnabled) Modifier.clickable(role = Role.Button, onClick = { currentOnToggle() }) else Modifier)
                        .padding(start = 12.dp)
                        .testTag("chat.bubble.expandToggle")
                        .semantics {
                            stateDescription = "expanded"
                        },
                ) {
                    Text(
                        text = collapseLabel,
                        color = toggleColor,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier
                            .padding(bottom = 1.dp)
                            .drawBehind {
                                val stroke = 1.dp.toPx()
                                val y = size.height - stroke / 2f
                                drawLine(
                                    color = underlineColor,
                                    start = Offset(0f, y),
                                    end = Offset(size.width, y),
                                    strokeWidth = stroke,
                                )
                            },
                    )
                }
            }
        }
    }
}

internal fun chatBubbleMaxWidthCap(inSidebar: Boolean): Dp = if (inSidebar) Dp.Unspecified else ChatBubbleMaxWidth
@Composable internal fun ChatBubbleRow(alignEnd: Boolean, maxWidthFraction: Float, modifier: Modifier = Modifier, maxBubbleWidth: Dp = Dp.Unspecified, lockWrappedWidth: Boolean = true, leadingAccessory: (@Composable () -> Unit)? = null, content: @Composable () -> Unit) {
    Layout(
        content = {
            content()
            if (leadingAccessory != null) { leadingAccessory() }
        },
        modifier = modifier.fillMaxWidth(),
    ) { measurables, constraints ->
        val measurable = measurables.firstOrNull() ?: return@Layout layout(constraints.maxWidth, 0) {}
        val maxRowW = constraints.maxWidth
        val fracCap = (maxRowW * maxWidthFraction).toInt().coerceAtLeast(1)
        val absCap = if (maxBubbleWidth != Dp.Unspecified) { maxBubbleWidth.roundToPx().coerceAtLeast(1) } else { fracCap }
        val cappedW = minOf(fracCap, absCap)
        val accMeasurable = measurables.getOrNull(1)
        if (accMeasurable == null) {
            val placeable = measurable.measure(constraints.copy(minWidth = 0, maxWidth = cappedW))
            layout(maxRowW, placeable.height) {
                val x = if (alignEnd) (maxRowW - placeable.width).coerceAtLeast(0) else 0
                placeable.placeRelative(x, 0)
            }
        } else {
            val accPlaceable = accMeasurable.measure(constraints.copy(minWidth = 0, maxWidth = maxRowW))
            val availW = (maxRowW - accPlaceable.width).coerceAtLeast(1)
            val bubblePlaceable = measurable.measure(constraints.copy(minWidth = 0, maxWidth = minOf(cappedW, availW)))
            val rowH = maxOf(accPlaceable.height, bubblePlaceable.height)
            layout(maxRowW, rowH) {
                if (alignEnd) {
                    val bubbleX = (maxRowW - bubblePlaceable.width).coerceAtLeast(accPlaceable.width)
                    val accX = (bubbleX - accPlaceable.width).coerceAtLeast(0)
                    accPlaceable.placeRelative(accX, (rowH - accPlaceable.height) / 2)
                    bubblePlaceable.placeRelative(bubbleX, (rowH - bubblePlaceable.height) / 2)
                } else {
                    accPlaceable.placeRelative(0, (rowH - accPlaceable.height) / 2)
                    bubblePlaceable.placeRelative(accPlaceable.width, (rowH - bubblePlaceable.height) / 2)
                }
            }
        }
    }
}
internal data class UserMessageMenuPolicy(
    val allowReply: Boolean,
    val allowForward: Boolean,
    val allowMultiSelect: Boolean = false,
    val allowSelectText: Boolean,
    val allowCopy: Boolean,
    val allowRetryFailed: Boolean,
    val allowDeleteFailed: Boolean,
    val allowSteerQueued: Boolean,
    val allowDeleteQueued: Boolean,
) {
    val hasAnyAction: Boolean
        get() = allowReply || allowForward || allowMultiSelect || allowSelectText || allowCopy ||
            allowRetryFailed || allowDeleteFailed || allowSteerQueued || allowDeleteQueued
}

internal fun resolveUserMessageMenuPolicy(
    msg: ChatMessage,
    hasReply: Boolean,
    hasForward: Boolean,
    hasMultiSelect: Boolean = false,
    hasSelectText: Boolean,
    hasRetryFailed: Boolean,
    hasDeleteFailed: Boolean,
    hasSteerQueued: Boolean,
    hasDeleteQueued: Boolean,
): UserMessageMenuPolicy {
    val hasCopyableText = msg.body.isNotBlank()
    val hasValidQueueId = (msg.queueItemId ?: 0L) > 0L
    return when (msg.sendStatus) {
        ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED -> UserMessageMenuPolicy(
            allowReply = false,
            allowForward = false,
            allowMultiSelect = false,
            allowSelectText = false,
            allowCopy = false,
            allowRetryFailed = false,
            allowDeleteFailed = false,
            allowSteerQueued = hasValidQueueId && hasSteerQueued,
            allowDeleteQueued = hasValidQueueId && hasDeleteQueued,
        )
        ai.pebble.android.data.MessageSendStatus.FAILED -> UserMessageMenuPolicy(
            allowReply = false,
            allowForward = false,
            allowMultiSelect = false,
            allowSelectText = false,
            allowCopy = hasCopyableText,
            allowRetryFailed = hasRetryFailed,
            allowDeleteFailed = hasDeleteFailed,
            allowSteerQueued = false,
            allowDeleteQueued = false,
        )
        ai.pebble.android.data.MessageSendStatus.SENDING,
        ai.pebble.android.data.MessageSendStatus.ACCEPTED_DURABLE_PENDING -> UserMessageMenuPolicy(
            allowReply = false,
            allowForward = false,
            allowMultiSelect = false,
            allowSelectText = false,
            allowCopy = hasCopyableText,
            allowRetryFailed = false,
            allowDeleteFailed = false,
            allowSteerQueued = false,
            allowDeleteQueued = false,
        )
        null -> {
            val canForward = hasForward && msg.isForwardable
            val canMultiSelect = hasMultiSelect && msg.isForwardable
            val hasStandard = hasReply || canForward || canMultiSelect || hasSelectText
            UserMessageMenuPolicy(
                allowReply = hasReply,
                allowForward = canForward,
                allowMultiSelect = canMultiSelect,
                allowSelectText = hasSelectText && hasCopyableText,
                allowCopy = hasCopyableText && hasStandard,
                allowRetryFailed = false,
                allowDeleteFailed = false,
                allowSteerQueued = false,
                allowDeleteQueued = false,
            )
        }
    }
}

internal data class SubtaskMessageOrigin(
    val taskId: String,
    val stageRef: StageRef,
    val title: String,
    val durationText: String,
) {
    val subtitle: String
        get() = listOf(title, durationText).filter { it.isNotBlank() }.joinToString(" · ")
}

internal fun resolveSubtaskMessageOrigin(
    msg: ChatMessage,
    liveTask: ai.pebble.android.data.BotTask? = null,
): SubtaskMessageOrigin? {
    if (msg.role != "assistant") return null
    val ref = msg.stage ?: return null
    if (ref.resolvedKind != ai.pebble.android.data.StageKind.TASK) return null
    val tid = ref.taskId?.trim().orEmpty()
    if (tid.isEmpty()) return null
    if (liveTask?.isCrossBotCollab == true) return null
    val stageTitle = ref.title?.trim().orEmpty()
    val liveTitle = liveTask?.displayTitle?.trim().orEmpty()
    val title = stageTitle.ifEmpty { liveTitle }.ifEmpty { tid }
    val durMs = msg.durationMs?.takeIf { it > 0.0 } ?: liveTask?.durationMs
    val durText = formatDurationMs(durMs)
    return SubtaskMessageOrigin(
        taskId = tid,
        stageRef = ref,
        title = title,
        durationText = durText,
    )
}

@Composable
private fun MultiSelectCheckCircle(
    selected: Boolean,
    accentColor: Color,
    onAccentColor: Color,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Box(
        contentAlignment = Alignment.Center,
        modifier = modifier
            .size(22.dp)
            .clip(CircleShape)
            .background(if (selected) accentColor else p.page)
            .border(1.5.dp, if (selected) accentColor else p.s3, CircleShape),
    ) {
        if (selected) {
            Icon(
                painter = painterResource(PebbleIcons.Check),
                contentDescription = null,
                tint = onAccentColor,
                modifier = Modifier.size(13.dp),
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class) @Composable
fun MessageBubble(store: PebbleStore, msg: ChatMessage, soft: Color, onPreviewMedia: (MessageMedia) -> Unit, modifier: Modifier = Modifier, showCollabHeader: Boolean = true, bubbleColor: Color? = null, bubbleText: Color? = null, botId: String = "", botName: String = "", accentColor: Color? = null, checkAccentColor: Color? = null, checkOnAccentColor: Color? = null, inSidebar: Boolean = false, compact: Boolean = false, hasLaterTurn: Boolean = false, isBotBusy: Boolean = false, supportsSteer: Boolean = false, inferredRead: Boolean = false, userStatus: UserMessageDeliveryStatus? = null, showUserStatus: Boolean = true, onOpenStageRef: ((StageRef) -> Unit)? = null, onOpenDesktop: ((String, String?) -> Unit)? = null, onReply: ((ChatMessage, String?) -> Unit)? = null, onForward: ((ChatMessage) -> Unit)? = null, onStartMultiSelect: ((ChatMessage) -> Unit)? = null, onOpenMergedForward: ((ChatMessage) -> Unit)? = null, multiSelectMode: Boolean = false, isSelected: Boolean = false, onToggleSelect: ((ChatMessage) -> Unit)? = null, onSelectText: ((ChatMessage) -> Unit)? = null, onJumpToMessage: ((String) -> Unit)? = null, onRetryFailed: ((ChatMessage) -> Unit)? = null, onDeleteFailed: ((ChatMessage) -> Unit)? = null, onSteerQueued: ((ChatMessage) -> Unit)? = null, onDeleteQueued: ((ChatMessage) -> Unit)? = null, collabInk: Color? = null, isBodyExpanded: Boolean? = null, onToggleBodyExpanded: (() -> Unit)? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val haptic = LocalHapticFeedback.current; val bubbleShape = PebbleDimens.bubbleShape; val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp; val vPad = if (inSidebar) 9.dp else 10.dp; val maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = false); val userMaxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = true); val maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar); val resolvedBotName = botName.ifEmpty { store.botById(botId)?.displayName ?: botId }; val resolvedAccent = accentColor ?: p.accent; val resolvedCheckAccent = checkAccentColor ?: resolvedAccent; val resolvedCheckOnAccent = checkOnAccentColor ?: p.onAccent; val canForward = onForward != null && msg.isForwardable; val canStartMultiSelect = onStartMultiSelect != null && msg.isForwardable; val hasActionMenu = onReply != null || canForward || canStartMultiSelect || onSelectText != null; val hasCopyableText = msg.body.isNotBlank(); var menuOpen by remember(msg.id) { mutableStateOf(false) }
    @Composable
    fun WrapSelectable(content: @Composable () -> Unit) {
        if (multiSelectMode && msg.isForwardable) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .background(if (isSelected) p.sel else Color.Transparent),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    MultiSelectCheckCircle(
                        selected = isSelected,
                        accentColor = resolvedCheckAccent,
                        onAccentColor = resolvedCheckOnAccent,
                        modifier = Modifier
                            .padding(top = 9.dp)
                            .testTag("chat.select.check.${msg.id}"),
                    )
                    Box(modifier = Modifier.weight(1f)) {
                        content()
                    }
                }
                Box(
                    modifier = Modifier
                        .matchParentSize()
                        .toggleable(
                            value = isSelected,
                            role = Role.Checkbox,
                            onValueChange = { onToggleSelect?.invoke(msg) },
                        )
                        .semantics {
                            contentDescription = store.t("msgMultiSelectToggle")
                        }
                        .testTag("chat.select.row.${msg.id}"),
                )
            }
        } else {
            content()
        }
    }
    when (msg.role) {
        "user" -> {
            val allMedia = msg.media.orEmpty()
            val fwdParts = remember(msg.forwardedFrom, allMedia) { ai.pebble.android.data.resolveForwardedMessageParts(msg).takeIf { it.isStructured } }
            val isMergedFwd = fwdParts?.isMerged == true
            val (userImages, userFiles) = remember(allMedia, fwdParts) { if (fwdParts == null) partitionMessageMedia(allMedia) else emptyList<MessageMedia>() to emptyList() }
            val (fwdImages, fwdFiles) = remember(fwdParts, isMergedFwd) { if (fwdParts != null && !isMergedFwd) partitionMessageMedia(fwdParts.forwardedMedia) else emptyList<MessageMedia>() to emptyList() }
            val (commentImages, commentFiles) = remember(fwdParts) { if (fwdParts != null) partitionMessageMedia(fwdParts.commentMedia) else emptyList<MessageMedia>() to emptyList() }
            val hasFwdText = fwdParts != null && !isMergedFwd && fwdParts.forwardedText.isNotEmpty()
            val hasCommentText = fwdParts != null && fwdParts.commentText.isNotEmpty()
            val hasStructuredComment = fwdParts != null && (hasCommentText || fwdParts.commentMedia.isNotEmpty())
            val trimmedBody = remember(msg.body) { msg.body.trim() }
            val showBubble = if (isMergedFwd) {
                true
            } else if (fwdParts != null) {
                hasStructuredComment || hasFwdText || fwdFiles.isNotEmpty() || msg.replyTo != null
            } else {
                trimmedBody.isNotEmpty() || userFiles.isNotEmpty() || msg.replyTo != null
            }
            val topImages = if (isMergedFwd) {
                commentImages
            } else if (fwdParts != null) {
                if (hasStructuredComment) commentImages else fwdImages
            } else {
                userImages
            }
            val linkColor = collabInk ?: run { val botIdx = store.botIndexOf(botId); val botCustom = store.bots.getOrNull(botIdx)?.color; p.bot(botId, botIdx.coerceAtLeast(0), botCustom).collabInk }
            val isSending = msg.sendStatus == ai.pebble.android.data.MessageSendStatus.SENDING
            val isFailed = msg.sendStatus == ai.pebble.android.data.MessageSendStatus.FAILED
            val isQueuedOutbox = msg.sendStatus == ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED
            val menuPolicy = resolveUserMessageMenuPolicy(
                msg = msg,
                hasReply = onReply != null,
                hasForward = onForward != null,
                hasMultiSelect = onStartMultiSelect != null,
                hasSelectText = onSelectText != null,
                hasRetryFailed = onRetryFailed != null,
                hasDeleteFailed = onDeleteFailed != null,
                hasSteerQueued = onSteerQueued != null,
                hasDeleteQueued = onDeleteQueued != null,
            )
            val userActionMenuEnabled = !multiSelectMode && menuPolicy.hasAnyAction
            val steerQueuedLabel = if (isBotBusy && !supportsSteer) store.t("sendSteerQueuedFront") else store.t("queueSteerNow")
            val failedRetryLeading: (@Composable () -> Unit)? = if (isFailed && onRetryFailed != null) {
                {
                    IconButton(
                        onClick = { onRetryFailed(msg) },
                        modifier = Modifier.testTag("chat.message.failedRetryIcon"),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Warning),
                            contentDescription = store.t("msgRetrySend"),
                            tint = p.danger,
                            modifier = Modifier.size(20.dp),
                        )
                    }
                }
            } else {
                null
            }
            WrapSelectable {
            Column(modifier = modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (!showBubble) {
                    msg.forwardedFrom?.let { fwd ->
                        MessageForwardedTag(store = store, forwardedFrom = fwd, onUserBubble = true, modifier = Modifier.padding(end = 4.dp))
                    }
                }
                if (topImages.isNotEmpty()) {
                    ChatBubbleRow(alignEnd = true, maxWidthFraction = userMaxWidthFraction, maxBubbleWidth = maxBubbleWidth, lockWrappedWidth = false, leadingAccessory = if (!showBubble) failedRetryLeading else null) {
                        Box(
                            modifier = if (!showBubble && userActionMenuEnabled) {
                                Modifier.combinedClickable(
                                    onClick = {},
                                    onLongClick = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menuOpen = true },
                                )
                            } else {
                                Modifier
                            },
                        ) {
                            UserImageThumbStrip(store = store, images = topImages, alignEnd = true, onPreviewMedia = onPreviewMedia, modifier = Modifier.graphicsLayer { alpha = if (isSending) 0.78f else 1f })
                            if (!showBubble && userActionMenuEnabled) {
                                MessageActionMenu(
                                    expanded = menuOpen,
                                    onDismiss = { menuOpen = false },
                                    store = store,
                                    hasText = hasCopyableText,
                                    onReply = if (menuPolicy.allowReply) onReply?.let { cb -> { cb(msg, null) } } else null,
                                    onForward = if (menuPolicy.allowForward) onForward?.let { cb -> { cb(msg) } } else null,
                                    onStartMultiSelect = if (menuPolicy.allowMultiSelect) onStartMultiSelect?.let { cb -> { cb(msg) } } else null,
                                    onCopy = if (menuPolicy.allowCopy) ({ copyToClipboard(context, msg.body); store.showToast(store.t("copied")) }) else null,
                                    onSelectText = if (menuPolicy.allowSelectText) onSelectText?.let { cb -> { cb(msg) } } else null,
                                    onRetryFailed = if (menuPolicy.allowRetryFailed) onRetryFailed?.let { cb -> { cb(msg) } } else null,
                                    onDeleteFailed = if (menuPolicy.allowDeleteFailed) onDeleteFailed?.let { cb -> { cb(msg) } } else null,
                                    onSteerQueued = if (menuPolicy.allowSteerQueued) onSteerQueued?.let { cb -> { cb(msg) } } else null,
                                    steerQueuedLabel = steerQueuedLabel,
                                    onDeleteQueued = if (menuPolicy.allowDeleteQueued) onDeleteQueued?.let { cb -> { cb(msg) } } else null,
                                )
                            }
                        }
                    }
                }
                if (showBubble) {
                    val resolvedUserText = bubbleText ?: if (p.dark) Color.White else p.text
                    val userLinkColor = if (p.dark) resolvedUserText else linkColor
                    val userToggleColor = if (p.dark) resolvedUserText else resolvedUserText.copy(alpha = 0.76f)
                    val userUnderlineColor = resolvedUserText.copy(alpha = if (p.dark) 0.58f else 0.42f)
                    val openMediaInStage: ((MessageMedia) -> Unit)? = onOpenStageRef?.let { cb ->
                        { m ->
                            val displayName = m.name?.trim()?.takeIf { it.isNotEmpty() } ?: m.id
                            cb(StageRef(id = "media:${m.id}", kind = "file", title = displayName, subtitle = m.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }, path = displayName, url = m.url))
                        }
                    }
                    val renderCollapsibleUserText: @Composable (String, List<MessageMedia>) -> Unit = { bodyText, inlineImages ->
                        val isCollapsible = remember(msg.role, bodyText) { shouldCollapseMessage(msg.role, bodyText) }
                        val userBody: @Composable () -> Unit = {
                            if (inlineImages.isNotEmpty()) {
                                UserMessageInlineText(store = store, text = bodyText, images = inlineImages, linkColor = userLinkColor, textColor = resolvedUserText, onPreviewMedia = onPreviewMedia)
                            } else {
                                Text(text = bodyText, color = resolvedUserText, fontSize = PebbleFont.body, lineHeight = PebbleFont.body * 1.45f)
                            }
                        }
                        if (!isCollapsible) {
                            if (userActionMenuEnabled || multiSelectMode) { userBody() } else { SelectionContainer { userBody() } }
                        } else {
                            val expandKey = if (!msg.clientMsgId.isNullOrBlank()) msg.clientMsgId else msg.id
                            var localExpanded by rememberSaveable(expandKey) { mutableStateOf(false) }
                            val expanded = isBodyExpanded ?: localExpanded
                            val toggleExpanded: () -> Unit = remember(onToggleBodyExpanded, expandKey) {
                                { if (onToggleBodyExpanded != null) onToggleBodyExpanded() else localExpanded = !localExpanded }
                            }
                            CollapsibleBubbleBody(
                                expanded = expanded,
                                expandLabel = store.t("expand"),
                                collapseLabel = store.t("collapse"),
                                fadeColor = soft,
                                toggleColor = userToggleColor,
                                underlineColor = userUnderlineColor,
                                interactionEnabled = !multiSelectMode,
                                onToggle = toggleExpanded,
                                onLongClick = if (userActionMenuEnabled) {
                                    {
                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                        menuOpen = true
                                    }
                                } else {
                                    null
                                },
                            ) {
                                if (!userActionMenuEnabled && !multiSelectMode && expanded) {
                                    SelectionContainer { userBody() }
                                } else {
                                    userBody()
                                }
                            }
                        }
                    }
                    ChatBubbleRow(alignEnd = true, maxWidthFraction = userMaxWidthFraction, maxBubbleWidth = maxBubbleWidth, leadingAccessory = failedRetryLeading) {
                        Box {
                            Surface(
                                color = if (isQueuedOutbox) soft.copy(alpha = 0.72f) else soft,
                                shape = bubbleShape,
                                modifier = Modifier.testTag("chat.message.user")
                                    .then(if (isQueuedOutbox) Modifier.dashedBorder(color = linkColor.copy(alpha = 0.60f), cornerRadius = PebbleDimens.bubbleRadius) else Modifier)
                                    .graphicsLayer { alpha = if (isSending) 0.78f else 1f }
                                    .then(
                                        if (userActionMenuEnabled) {
                                            Modifier.clip(bubbleShape).combinedClickable(
                                                onClick = {},
                                                onLongClick = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menuOpen = true },
                                            )
                                        } else { Modifier }
                                    ),
                            ) {
                                Column(modifier = Modifier.padding(horizontal = hPad, vertical = vPad), horizontalAlignment = Alignment.Start, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    if (isMergedFwd && fwdParts != null && msg.forwardedFrom != null) {
                                        MergedForwardCard(
                                            store = store,
                                            forwardedFrom = msg.forwardedFrom,
                                            parts = fwdParts,
                                            accentColor = resolvedAccent,
                                            onOpen = if (!multiSelectMode && onOpenMergedForward != null) ({ onOpenMergedForward(msg) }) else null,
                                        )
                                        if (hasCommentText) {
                                            Box(modifier = Modifier.testTag("chat.message.forwardedComment")) {
                                                renderCollapsibleUserText(fwdParts.commentText, commentImages)
                                            }
                                        }
                                        if (commentFiles.isNotEmpty()) {
                                            MediaGrid(store = store, media = commentFiles, hideImages = true, onUserBubble = true, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                                        }
                                    } else if (fwdParts != null && hasStructuredComment) {
                                        val onDarkUserBubble = p.dark
                                        val cardBg = if (onDarkUserBubble) Color.Black.copy(alpha = 0.22f) else Color.Black.copy(alpha = 0.06f)
                                        val cardBarColor = if (onDarkUserBubble) Color.White.copy(alpha = 0.85f) else resolvedAccent
                                        val cardHeaderColor = if (onDarkUserBubble) Color.White else resolvedAccent
                                        val cardTextColor = if (onDarkUserBubble) Color.White.copy(alpha = 0.88f) else p.text2
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .clip(RoundedCornerShape(10.dp))
                                                .background(cardBg)
                                                .padding(horizontal = 8.dp, vertical = 6.dp)
                                                .height(IntrinsicSize.Min)
                                                .testTag("chat.message.forwardedCard"),
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        ) {
                                            Box(
                                                modifier = Modifier
                                                    .width(2.5.dp)
                                                    .fillMaxHeight()
                                                    .clip(RoundedCornerShape(2.dp))
                                                    .background(cardBarColor),
                                            )
                                            Column(
                                                modifier = Modifier.weight(1f),
                                                verticalArrangement = Arrangement.spacedBy(4.dp),
                                            ) {
                                                msg.forwardedFrom?.let { fwd ->
                                                    MessageForwardedTag(
                                                        store = store,
                                                        forwardedFrom = fwd,
                                                        onUserBubble = true,
                                                        fgColor = cardHeaderColor,
                                                    )
                                                }
                                                if (hasFwdText) {
                                                    Text(
                                                        text = fwdParts.forwardedText,
                                                        color = cardTextColor,
                                                        fontSize = PebbleFont.secondary,
                                                        lineHeight = PebbleFont.secondary * 1.45f,
                                                    )
                                                }
                                                if (fwdImages.isNotEmpty()) {
                                                    UserImageThumbStrip(store = store, images = fwdImages, alignEnd = false, onPreviewMedia = onPreviewMedia)
                                                }
                                                if (fwdFiles.isNotEmpty()) {
                                                    MediaGrid(store = store, media = fwdFiles, hideImages = true, onUserBubble = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                                                }
                                            }
                                        }
                                        if (hasCommentText) {
                                            Box(modifier = Modifier.testTag("chat.message.forwardedComment")) {
                                                renderCollapsibleUserText(fwdParts.commentText, commentImages)
                                            }
                                        }
                                        if (commentFiles.isNotEmpty()) {
                                            MediaGrid(store = store, media = commentFiles, hideImages = true, onUserBubble = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                                        }
                                    } else if (fwdParts != null) {
                                        msg.forwardedFrom?.let { fwd -> MessageForwardedTag(store = store, forwardedFrom = fwd, onUserBubble = true) }
                                        msg.replyTo?.let { reply -> MessageReplyReferenceCard(store = store, reply = reply, botName = resolvedBotName, accentColor = resolvedAccent, onUserBubble = true, onJump = onJumpToMessage) }
                                        if (hasFwdText) {
                                            renderCollapsibleUserText(fwdParts.forwardedText, emptyList())
                                        }
                                        if (fwdFiles.isNotEmpty()) {
                                            MediaGrid(store = store, media = fwdFiles, hideImages = true, onUserBubble = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                                        }
                                    } else {
                                        msg.forwardedFrom?.let { fwd -> MessageForwardedTag(store = store, forwardedFrom = fwd, onUserBubble = true) }
                                        msg.replyTo?.let { reply -> MessageReplyReferenceCard(store = store, reply = reply, botName = resolvedBotName, accentColor = resolvedAccent, onUserBubble = true, onJump = onJumpToMessage) }
                                        if (trimmedBody.isNotEmpty()) {
                                            renderCollapsibleUserText(msg.body, userImages)
                                        }
                                        if (userFiles.isNotEmpty()) {
                                            MediaGrid(store = store, media = userFiles, hideImages = true, onUserBubble = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = openMediaInStage)
                                        }
                                    }
                                }
                            }
                            if (userActionMenuEnabled) {
                                MessageActionMenu(
                                    expanded = menuOpen,
                                    onDismiss = { menuOpen = false },
                                    store = store,
                                    hasText = hasCopyableText,
                                    onReply = if (menuPolicy.allowReply) onReply?.let { cb -> { cb(msg, null) } } else null,
                                    onForward = if (menuPolicy.allowForward) onForward?.let { cb -> { cb(msg) } } else null,
                                    onStartMultiSelect = if (menuPolicy.allowMultiSelect) onStartMultiSelect?.let { cb -> { cb(msg) } } else null,
                                    onCopy = if (menuPolicy.allowCopy) ({ copyToClipboard(context, msg.body); store.showToast(store.t("copied")) }) else null,
                                    onSelectText = if (menuPolicy.allowSelectText) onSelectText?.let { cb -> { cb(msg) } } else null,
                                    onRetryFailed = if (menuPolicy.allowRetryFailed) onRetryFailed?.let { cb -> { cb(msg) } } else null,
                                    onDeleteFailed = if (menuPolicy.allowDeleteFailed) onDeleteFailed?.let { cb -> { cb(msg) } } else null,
                                    onSteerQueued = if (menuPolicy.allowSteerQueued) onSteerQueued?.let { cb -> { cb(msg) } } else null,
                                    steerQueuedLabel = steerQueuedLabel,
                                    onDeleteQueued = if (menuPolicy.allowDeleteQueued) onDeleteQueued?.let { cb -> { cb(msg) } } else null,
                                )
                            }
                        }
                    }
                }
                if (msg.sendStatus == ai.pebble.android.data.MessageSendStatus.FAILED || showUserStatus) {
                    when (msg.sendStatus) {
                        ai.pebble.android.data.MessageSendStatus.SENDING -> {
                            Row(modifier = Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                CircularProgressIndicator(modifier = Modifier.size(11.dp), strokeWidth = 1.5.dp, color = p.mute)
                                Text(text = store.t("msgSending"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, modifier = Modifier.testTag("chat.message.sendingStatus"))
                            }
                        }
                        ai.pebble.android.data.MessageSendStatus.FAILED -> {
                            val errDetail = msg.sendError?.trim().orEmpty().takeIf { it.isNotEmpty() && it != store.t("msgSendFailed") }
                            TextButton(
                                onClick = { onRetryFailed?.invoke(msg) },
                                contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp),
                                colors = androidx.compose.material3.ButtonDefaults.textButtonColors(contentColor = p.danger),
                                modifier = Modifier.testTag("chat.message.failedStatus"),
                            ) {
                                Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                    Text(
                                        text = store.t("msgSendFailedTapRetry"),
                                        color = p.danger,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    if (errDetail != null) {
                                        Text(
                                            text = errDetail,
                                            color = p.danger.copy(alpha = 0.85f),
                                            fontSize = PebbleFont.caption,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            textAlign = TextAlign.End,
                                        )
                                    }
                                }
                            }
                        }
                        ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED -> {
                            val queuedKey = if (msg.appliedMode == "queued_front") "msgStatusQueuedFront" else "queueItemQueued"
                            Row(modifier = Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                Box(modifier = Modifier.size(6.dp).background(p.busy, CircleShape))
                                Text(text = store.t(queuedKey), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, modifier = Modifier.testTag("chat.message.queuedStatus"))
                            }
                        }
                        ai.pebble.android.data.MessageSendStatus.ACCEPTED_DURABLE_PENDING -> {
                            Row(modifier = Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                                Text(text = store.t("msgStatusDelivered"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, modifier = Modifier.testTag("chat.message.deliveredStatus"))
                            }
                        }
                        null -> {
                            val resolvedStatus = userStatus
                                ?: if (inferredRead) UserMessageDeliveryStatus.REPLIED else UserMessageDeliveryStatus.DELIVERED
                            Row(modifier = Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                when (resolvedStatus) {
                                    UserMessageDeliveryStatus.REPLIED -> {
                                        Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = p.mute, modifier = Modifier.size(12.dp))
                                        Text(text = store.t("msgStatusReplied"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                                    }
                                    UserMessageDeliveryStatus.PROCESSING -> {
                                        Text(text = store.t("msgStatusProcessing"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                                    }
                                    UserMessageDeliveryStatus.DELIVERED -> {
                                        Text(text = store.t("msgStatusDelivered"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                                    }
                                }
                            }
                        }
                    }
                }
            }
            }
        }
        "assistant" -> {
            val allMedia = msg.media.orEmpty()
            val (assistantImages, assistantFiles) = remember(allMedia) { partitionMessageMedia(allMedia) }
            val hasImages = assistantImages.isNotEmpty()
            val isRoutine = msg.from.orEmpty().startsWith("routine:")
            val displayBody = remember(msg.body, isRoutine, store.langRevision) {
                if (isRoutine && msg.body.isNotEmpty()) {
                    localizeRoutineReceiptText(msg.body) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
                } else {
                    msg.body
                }
            }
            val targetBotId = msg.botId.orEmpty().ifEmpty { botId }
            val subtaskLiveTask = remember(store.tasks[targetBotId], msg.stage?.taskId) {
                val tid = msg.stage?.taskId?.trim().orEmpty()
                if (tid.isEmpty() || msg.stage?.resolvedKind != ai.pebble.android.data.StageKind.TASK) null
                else store.tasks[targetBotId]?.firstOrNull { it.id == tid }
            }
            val subtaskOrigin = remember(msg, subtaskLiveTask) { resolveSubtaskMessageOrigin(msg, subtaskLiveTask) }
            val onViewSubsession: (() -> Unit)? = subtaskOrigin?.let { origin ->
                onOpenStageRef?.let { cb -> { cb(origin.stageRef) } }
            }
            val assistantHasActionMenu = !multiSelectMode && (hasActionMenu || onViewSubsession != null)
            val showUsageMetrics = store.resolvedUIMode.chatFlag("usageMetrics")
            val showCtxStats = ai.pebble.android.data.ChatDetailVisibility.showContextCache(store.resolvedUIMode)
            val showDevChips = ai.pebble.android.data.ChatDetailVisibility.showRotationDebugTelemetry(store.resolvedUIMode)
            val meta = remember(msg.createdAt, msg.tools, msg.durationMs, msg.generationDurationMs, msg.outputTokens, msg.contextTokens, msg.cacheHitRate, msg.coldReason, msg.costUsd, showUsageMetrics, showCtxStats, showDevChips, store.langRevision) { val clock = formatClockTime(msg.createdAt); val toolCalls = if (showUsageMetrics) countToolCalls(msg.tools) else 0; val dur = if (showUsageMetrics) formatDurationMs(msg.durationMs) else ""; val tps = if (showUsageMetrics) formatTokenSpeed(msg.outputTokens, msg.durationMs, msg.generationDurationMs) else ""; buildList { if (clock.isNotEmpty()) add(clock); if (toolCalls > 0) add(store.t("msgToolCalls", mapOf("count" to toolCalls))); if (dur.isNotEmpty()) add(store.t("msgDuration", mapOf("dur" to dur))); if (tps.isNotEmpty()) add(store.t("msgTps", mapOf("tps" to tps))); if (showCtxStats) { addAll(formatReplyContextMeta(store, msg)) }; val cost = if (showUsageMetrics) (msg.costUsd ?: 0.0) else 0.0; if (cost > 0.0) add(ai.pebble.android.data.formatCostUsd(cost)) } }
            val metaText = remember(meta) { if (meta.isEmpty()) "" else meta.joinToString(" · ") }
            val modelFallbackHint = remember(msg.modelFallback, store.settings?.harnesses, store.modelsGeneration, store.langRevision) {
                ai.pebble.android.data.formatModelFallbackNotice(
                    msg.modelFallback,
                    harnesses = store.settings?.harnesses.orEmpty(),
                    models = store.models,
                    modelNames = store.modelNames,
                ) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
            }
            val interruptedHint = remember(msg.interrupted, msg.interruptedReason, store.langRevision) {
                val reason = msg.interruptedReason?.trim().orEmpty()
                if (msg.interrupted != true && reason.isEmpty()) ""
                else when (reason) {
                    "host_offline" -> store.t("msgStreamInterruptedHostOffline")
                    "hub_restart" -> store.t("msgStreamInterruptedRestart")
                    else -> store.t("msgStreamInterrupted")
                }
            }
            val showBubble = isRoutine || msg.forwardedFrom != null || msg.replyTo != null || displayBody.isNotBlank() || assistantFiles.isNotEmpty() || (!hasImages && (metaText.isNotEmpty() || modelFallbackHint.isNotEmpty() || interruptedHint.isNotEmpty() || subtaskOrigin != null))
            WrapSelectable {
            Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (showBubble) {
            ChatBubbleRow(alignEnd = false, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth) {
                Box {
                    Surface(
                        modifier = Modifier.testTag("chat.message.assistant").then(
                                if (assistantHasActionMenu) {
                                    Modifier.clip(bubbleShape).combinedClickable(
                                            onClick = {},
                                            onLongClick = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menuOpen = true },
                                        )
                                } else { Modifier },
                            ),
                        color = p.card,
                        shape = bubbleShape,
                    ) {
                        Column(modifier = Modifier.padding(horizontal = hPad, vertical = vPad), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            val from = msg.from.orEmpty(); if (from.startsWith("routine:")) { Text(text = store.t("routineReceiptFrom", mapOf("name" to from.removePrefix("routine:"))), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
                            msg.forwardedFrom?.let { fwd -> MessageForwardedTag(store = store, forwardedFrom = fwd, onUserBubble = false) }
                            msg.replyTo?.let { reply -> MessageReplyReferenceCard(store = store, reply = reply, botName = resolvedBotName, accentColor = resolvedAccent, onUserBubble = false, onJump = onJumpToMessage) }
                            if (displayBody.isNotEmpty()) {
                                val isCollapsible = remember(msg.role, displayBody) { shouldCollapseMessage(msg.role, displayBody) }
                                val msgCtx = remember(msg.role, msg.originHost) {
                                    MarkdownMessageContext(role = msg.role, originHost = msg.originHost)
                                }
                                if (!isCollapsible) {
                                    androidx.compose.runtime.CompositionLocalProvider(
                                        LocalMarkdownMessageContext provides msgCtx,
                                    ) {
                                        MarkdownText(text = displayBody, selectable = !assistantHasActionMenu && !multiSelectMode)
                                    }
                                } else {
                                    var localExpanded by rememberSaveable(msg.id) { mutableStateOf(false) }
                                    val expanded = isBodyExpanded ?: localExpanded
                                    val toggleExpanded: () -> Unit = remember(onToggleBodyExpanded, msg.id) {
                                        { if (onToggleBodyExpanded != null) onToggleBodyExpanded() else localExpanded = !localExpanded }
                                    }
                                    CollapsibleBubbleBody(
                                        expanded = expanded,
                                        expandLabel = store.t("expand"),
                                        collapseLabel = store.t("collapse"),
                                        interactionEnabled = !multiSelectMode,
                                        onToggle = toggleExpanded,
                                        onLongClick = if (assistantHasActionMenu) {
                                            {
                                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                menuOpen = true
                                            }
                                        } else {
                                            null
                                        },
                                    ) {
                                        androidx.compose.runtime.CompositionLocalProvider(
                                            LocalMarkdownMessageContext provides msgCtx,
                                        ) {
                                            MarkdownText(text = displayBody, selectable = !assistantHasActionMenu && !multiSelectMode && expanded)
                                        }
                                    }
                                }
                            }
                            if (assistantFiles.isNotEmpty()) { MediaGrid(store = store, media = assistantFiles, hideImages = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenStageRef?.let { cb -> { m -> val displayName = m.name?.trim()?.takeIf { it.isNotEmpty() } ?: m.id; cb(StageRef(id = "media:${m.id}", kind = "file", title = displayName, subtitle = m.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }, path = displayName, url = m.url)) } }) }
                            if (!hasImages && interruptedHint.isNotEmpty()) {
                                Text(
                                    text = interruptedHint,
                                    color = p.busyInk,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    lineHeight = PebbleFont.caption * 1.4f,
                                    modifier = Modifier.testTag("chat.message.interrupted"),
                                )
                            }
                            if (!hasImages && modelFallbackHint.isNotEmpty()) {
                                Text(
                                    text = modelFallbackHint,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    lineHeight = PebbleFont.caption * 1.4f,
                                    modifier = Modifier.testTag("chat.message.modelFallback"),
                                )
                            }
                            if (!hasImages && (metaText.isNotEmpty() || subtaskOrigin != null)) {
                                AssistantMetaFooter(
                                    metaText = metaText,
                                    hasSubtaskCue = subtaskOrigin != null,
                                    subtaskDescription = store.t("msgFromSubtask"),
                                )
                            }
                        }
                    }
                    if (assistantHasActionMenu) {
                        MessageActionMenu(
                            expanded = menuOpen,
                            onDismiss = { menuOpen = false },
                            store = store,
                            hasText = hasCopyableText,
                            onReply = onReply?.let { cb -> { cb(msg, null) } },
                            onForward = if (canForward) onForward?.let { cb -> { cb(msg) } } else null,
                            onStartMultiSelect = if (canStartMultiSelect) onStartMultiSelect?.let { cb -> { cb(msg) } } else null,
                            onCopy = if (hasCopyableText) ({ copyToClipboard(context, msg.body); store.showToast(store.t("copied")) }) else null,
                            onSelectText = onSelectText?.let { cb -> { cb(msg) } },
                            onViewSubsession = onViewSubsession,
                            viewSubsessionSubtitle = subtaskOrigin?.subtitle,
                        )
                    }
                }
            }
            }
            if (hasImages) {
                ChatBubbleRow(alignEnd = false, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth, lockWrappedWidth = false) {
                    Box(
                        modifier = if (!showBubble && assistantHasActionMenu) {
                            Modifier.combinedClickable(
                                onClick = {},
                                onLongClick = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menuOpen = true },
                            )
                        } else {
                            Modifier
                        },
                    ) {
                        MediaGrid(store = store, media = assistantImages, onPreviewMedia = onPreviewMedia, standalone = true)
                        if (!showBubble && assistantHasActionMenu) {
                            MessageActionMenu(
                                expanded = menuOpen,
                                onDismiss = { menuOpen = false },
                                store = store,
                                hasText = hasCopyableText,
                                onReply = onReply?.let { cb -> { cb(msg, null) } },
                                onForward = if (canForward) onForward?.let { cb -> { cb(msg) } } else null,
                                onStartMultiSelect = if (canStartMultiSelect) onStartMultiSelect?.let { cb -> { cb(msg) } } else null,
                                onCopy = if (hasCopyableText) ({ copyToClipboard(context, msg.body); store.showToast(store.t("copied")) }) else null,
                                onSelectText = onSelectText?.let { cb -> { cb(msg) } },
                                onViewSubsession = onViewSubsession,
                                viewSubsessionSubtitle = subtaskOrigin?.subtitle,
                            )
                        }
                    }
                }
                if (modelFallbackHint.isNotEmpty()) {
                    Text(
                        text = modelFallbackHint,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        lineHeight = PebbleFont.caption * 1.4f,
                        modifier = Modifier.padding(start = 4.dp).testTag("chat.message.modelFallback"),
                    )
                }
                if (metaText.isNotEmpty() || subtaskOrigin != null) {
                    AssistantMetaFooter(
                        metaText = metaText,
                        hasSubtaskCue = subtaskOrigin != null,
                        subtaskDescription = store.t("msgFromSubtask"),
                        modifier = Modifier.padding(start = 4.dp),
                    )
                }
            }
            val nextSteps = msg.nextSteps
            if (nextSteps != null) {
                val targetBotId = msg.botId.orEmpty().ifEmpty { botId }
                val botIdx = store.botIndexOf(targetBotId).coerceAtLeast(0)
                val botObj = store.bots.getOrNull(botIdx)
                val botPal = p.bot(targetBotId, botIdx, botObj?.color)
                ChatBubbleRow(alignEnd = false, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth, lockWrappedWidth = false) {
                    NextStepCardView(
                        store = store,
                        botId = targetBotId,
                        messageId = msg.id,
                        card = nextSteps,
                        pal = botPal,
                        hasLaterTurn = hasLaterTurn,
                        isBotBusy = isBotBusy,
                        inSidebar = inSidebar,
                        modifier = Modifier.testTag("chat.message.nextSteps"),
                    )
                }
            }
            }
            }
        }
        "agent_reply" -> {
            val hasTools = msg.tools.orEmpty().any { it.isNotBlank() }
            val hasText = msg.body.isNotBlank()
            if (store.resolvedUIMode.chatFlag("tools")) {
                AgentReplyBubble(store = store, msg = msg, botId = botId, inSidebar = inSidebar, compact = compact, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenStageRef?.let { cb -> { m -> val displayName = m.name?.trim()?.takeIf { it.isNotEmpty() } ?: m.id; cb(StageRef(id = "media:${m.id}", kind = "file", title = displayName, subtitle = m.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }, path = displayName, url = m.url)) } }, modifier = modifier.testTag("chat.message.agent_reply"))
            } else if (!hasTools && hasText) {
                val clock = remember(msg.createdAt) { formatClockTime(msg.createdAt) }
                val msgCtx = remember(msg.role, msg.originHost) { MarkdownMessageContext(role = msg.role, originHost = msg.originHost) }
                ChatBubbleRow(alignEnd = false, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth, modifier = modifier) {
                    Surface(
                        modifier = Modifier.testTag("chat.message.agent_reply"),
                        color = p.card,
                        shape = bubbleShape,
                    ) {
                        Column(modifier = Modifier.padding(horizontal = hPad, vertical = vPad), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            androidx.compose.runtime.CompositionLocalProvider(LocalMarkdownMessageContext provides msgCtx) {
                                MarkdownText(text = msg.body, selectable = !hasActionMenu)
                            }
                            if (clock.isNotEmpty()) {
                                Text(text = clock, color = p.mute, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
            }
        }
        "bot_out", "bot_in" -> {
            val card = msg.card
            if (card != null) {
                val targetBotId = msg.botId?.takeIf { it.isNotBlank() } ?: botId
                Row(modifier = modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Start) { ActionCardView(store = store, card = card, botId = targetBotId, inSidebar = inSidebar, messageOriginHost = msg.originHost, onOpenDesktop = onOpenDesktop, modifier = Modifier.testTag("chat.message.card")) }
                return
            }
            val isOut = msg.role == "bot_out"; val rawPeer = (if (isOut) msg.to else msg.from).orEmpty().removePrefix("bot:"); val senderId = if (isOut) botId.ifEmpty { rawPeer } else rawPeer; val senderIdx = store.botIndexOf(senderId).coerceAtLeast(0); val senderBot = store.bots.getOrNull(senderIdx); val senderPal = p.bot(senderId, senderIdx, senderBot?.color)
            val allPeerMedia = msg.media.orEmpty()
            val (peerImages, peerFiles) = remember(allPeerMedia) { partitionMessageMedia(allPeerMedia) }
            val showPeerBubble = showCollabHeader || msg.body.isNotBlank() || peerFiles.isNotEmpty()
            Column(modifier = modifier.fillMaxWidth(), horizontalAlignment = if (isOut) Alignment.End else Alignment.Start, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (showPeerBubble) {
                    ChatBubbleRow(alignEnd = isOut, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth) { Surface(color = bubbleColor ?: senderPal.collabBg, shape = bubbleShape) { Column(modifier = Modifier.padding(horizontal = hPad, vertical = vPad), verticalArrangement = Arrangement.spacedBy(6.dp)) { if (showCollabHeader) { val peerDisplay = store.botById(rawPeer)?.displayName ?: rawPeer; val label = if (isOut) { store.t("delegateTo", mapOf("peer" to peerDisplay)) } else { store.t("fromPeer", mapOf("peer" to peerDisplay)) }; Text(text = label, color = senderPal.collabInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }; if (msg.body.isNotEmpty()) { androidx.compose.runtime.CompositionLocalProvider(LocalMarkdownMessageContext provides MarkdownMessageContext(role = msg.role, originHost = msg.originHost)) { MarkdownText(text = msg.body) } }; if (peerFiles.isNotEmpty()) { MediaGrid(store = store, media = peerFiles, hideImages = true, botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenStageRef?.let { cb -> { m -> val displayName = m.name?.trim()?.takeIf { it.isNotEmpty() } ?: m.id; cb(StageRef(id = "media:${m.id}", kind = "file", title = displayName, subtitle = m.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }, path = displayName, url = m.url)) } }) } } } }
                }
                if (peerImages.isNotEmpty()) {
                    ChatBubbleRow(alignEnd = isOut, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth, lockWrappedWidth = false) {
                        MediaGrid(store = store, media = peerImages, onPreviewMedia = onPreviewMedia, standalone = true)
                    }
                }
            }
        }
        "stage" -> {
            val st = msg.stage
            if (st != null) {
                val targetBotId = msg.botId.orEmpty().ifEmpty { botId }
                val isCrossBotStage = st.resolvedKind == ai.pebble.android.data.StageKind.TASK &&
                    !st.taskId.isNullOrBlank() &&
                    store.tasks[targetBotId]?.firstOrNull { it.id == st.taskId }?.isCrossBotCollab == true
                val isSubBotRef = (st.resolvedKind == ai.pebble.android.data.StageKind.TASK && !st.taskId.isNullOrBlank()) ||
                    (st.resolvedKind == ai.pebble.android.data.StageKind.RIPPLE && !st.rippleId.isNullOrBlank())
                if (isCrossBotStage || (isSubBotRef && !store.resolvedUIMode.chatFlag("subagents"))) return
                Row(modifier = modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Start) { if (isSubBotRef) { SubBotTimelineCard(store = store, botId = targetBotId, stageRef = st, inSidebar = inSidebar, onOpenStageRef = onOpenStageRef, onOpenDesktop = onOpenDesktop) } else { StageJumpCard(store = store, ref = st, inSidebar = inSidebar, onOpen = { onOpenStageRef?.invoke(st) }) } }
            }
        }
        "card" -> { val card = msg.card; if (card != null) { val targetBotId = msg.botId?.takeIf { it.isNotBlank() } ?: botId; Row(modifier = modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Start) { ActionCardView(store = store, card = card, botId = targetBotId, inSidebar = inSidebar, messageOriginHost = msg.originHost, onOpenDesktop = onOpenDesktop, modifier = Modifier.testTag("chat.message.card")) } } }
        "context_rotation" -> { ContextRotationDivider(store = store, msg = msg, botId = botId, modifier = modifier) } else -> {
            if (msg.from == "command") {
                val displayCmd = remember(msg.notice, msg.body, store.langRevision) {
                    ai.pebble.android.data.formatLocalizedNotice(msg.notice, msg.body) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
                }
                ChatBubbleRow(alignEnd = false, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth, modifier = modifier) { Surface(color = p.card, shape = bubbleShape) { SelectionContainer { Text(text = displayCmd, fontFamily = MonoFont, fontSize = PebbleFont.body, color = p.text, modifier = Modifier.padding(horizontal = hPad, vertical = vPad)) } } }
            } else if (msg.from == "error") {
                val errStage = msg.stage; val errTaskId = errStage?.taskId?.takeIf { it.isNotBlank() }
                ChatErrorCard(
                    store = store,
                    text = msg.body,
                    notice = msg.notice,
                    modifier = modifier,
                    inSidebar = inSidebar,
                    taskId = errTaskId,
                    onOpenTask = if (errStage != null && errTaskId != null && onOpenStageRef != null) { { onOpenStageRef(errStage) } } else null,
                )
            } else {
                val sysFallback = remember(msg.modelFallback, store.settings?.harnesses, store.modelsGeneration, store.langRevision) {
                    ai.pebble.android.data.formatModelFallbackNotice(
                        msg.modelFallback,
                        harnesses = store.settings?.harnesses.orEmpty(),
                        models = store.models,
                        modelNames = store.modelNames,
                        includeRoutineName = true,
                    ) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
                }
                val displaySys = remember(sysFallback, msg.notice, msg.body, store.langRevision) {
                    sysFallback.ifEmpty {
                        ai.pebble.android.data.formatLocalizedNotice(msg.notice, msg.body) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
                    }
                }
                SelectionContainer {
                    Text(
                        text = displaySys,
                        color = p.mute,
                        fontSize = if (sysFallback.isNotEmpty()) PebbleFont.caption else PebbleFont.secondary,
                        lineHeight = (if (sysFallback.isNotEmpty()) PebbleFont.caption else PebbleFont.secondary) * 1.4f,
                        textAlign = TextAlign.Center,
                        modifier = modifier.fillMaxWidth().then(if (sysFallback.isNotEmpty()) Modifier.testTag("chat.message.modelFallback") else Modifier),
                    )
                }
            }
        }
    }
}
@Composable
private fun AssistantMetaFooter(
    metaText: String,
    hasSubtaskCue: Boolean,
    subtaskDescription: String,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    if (!hasSubtaskCue) {
        if (metaText.isNotEmpty()) {
            Text(
                text = metaText,
                color = p.mute,
                fontSize = PebbleFont.caption,
                modifier = modifier,
            )
        }
        return
    }
    if (metaText.isEmpty()) {
        Icon(
            painter = painterResource(PebbleIcons.GitBranch),
            contentDescription = subtaskDescription,
            tint = p.mute.copy(alpha = 0.82f),
            modifier = modifier
                .size(scaledIconDp(12.dp))
                .testTag("chat.message.subtaskCue"),
        )
        return
    }
    val density = LocalDensity.current
    val iconSizeSp = with(density) { scaledIconDp(12.dp).toSp() }
    val inlineId = "subtaskCue"
    val annotated = remember(metaText) {
        buildAnnotatedString {
            append(metaText)
            append('\u00A0')
            appendInlineContent(inlineId, "[subtask]")
        }
    }
    val inlineContent = remember(iconSizeSp, subtaskDescription, p.mute) {
        mapOf(
            inlineId to InlineTextContent(
                Placeholder(
                    width = iconSizeSp,
                    height = iconSizeSp,
                    placeholderVerticalAlign = PlaceholderVerticalAlign.TextCenter,
                ),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.GitBranch),
                    contentDescription = subtaskDescription,
                    tint = p.mute.copy(alpha = 0.82f),
                    modifier = Modifier
                        .fillMaxSize()
                        .testTag("chat.message.subtaskCue"),
                )
            },
        )
    }
    Text(
        text = annotated,
        inlineContent = inlineContent,
        color = p.mute,
        fontSize = PebbleFont.caption,
        modifier = modifier,
    )
}
internal fun formatAgentReplyPillMeta(t: (String, Map<String, Any>) -> String, msg: ChatMessage, omitToolCount: Boolean = false): String { val parts = buildList { if (!omitToolCount) { val toolCalls = countToolCalls(msg.tools); if (toolCalls > 0) { add(t("msgToolCalls", mapOf("count" to toolCalls))) } }; val durMs = msg.durationMs ?: 0.0; if (durMs >= 1000.0) { val dur = formatDurationMs(durMs); if (dur.isNotEmpty()) add(dur) } }; return parts.joinToString(" \u00b7 ") }
@OptIn(ExperimentalLayoutApi::class)
@Composable private fun AgentReplyBubble(store: PebbleStore, msg: ChatMessage, botId: String, inSidebar: Boolean, compact: Boolean = false, onPreviewMedia: (MessageMedia) -> Unit, onOpenMediaInStage: ((MessageMedia) -> Unit)? = null, modifier: Modifier = Modifier) {
    val p = LocalPalette.current; val expanded = store.expandedReplyKeys[msg.id] == true; val msgTools = remember(msg.tools) { msg.tools.orEmpty().map { normalizeToolLabel(it) }.filter { it.isNotEmpty() } }; val semanticSummary = remember(msgTools, store.langRevision) { formatToolSummary(msgTools, store::t) }; val pillMeta = remember(msg.tools, msg.durationMs, semanticSummary, store.langRevision) { formatAgentReplyPillMeta(store::t, msg, omitToolCount = semanticSummary.isNotEmpty()) }
    val haptic = LocalHapticFeedback.current
    val toggleLabel = store.t(if (expanded) "agentReplyCollapse" else "agentReplyExpand")
    val headerTitle = semanticSummary.ifEmpty { store.t("agentReplyLabel") }
    val headerLine = remember(headerTitle, pillMeta, p.text2, p.mute) {
        buildAnnotatedString {
            withStyle(SpanStyle(color = p.text2, fontWeight = FontWeight.Medium)) {
                append(headerTitle)
            }
            if (pillMeta.isNotEmpty()) {
                withStyle(SpanStyle(color = p.mute)) {
                    append(" \u00b7 ")
                    append(pillMeta)
                }
            }
        }
    }
    Column(
        modifier = modifier.fillMaxWidth(),
        horizontalAlignment = Alignment.Start,
        verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT),
    ) {
        L1LightRow(
            onClick = {
                haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                store.expandedReplyKeys[msg.id] = !expanded
            },
            onClickLabel = toggleLabel,
            testTag = "chat.agentReply.l1",
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Code),
                contentDescription = null,
                tint = p.mute,
                modifier = Modifier.size(scaledIconDp(14.dp)),
            )
            Text(
                text = headerLine,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Icon(
                painter = painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                contentDescription = toggleLabel,
                tint = p.mute,
                modifier = Modifier.size(scaledIconDp(14.dp)),
            )
        }
        AnimatedVisibility(visible = expanded) {
            val showUsageMetrics = store.resolvedUIMode.chatFlag("usageMetrics")
            val showCtxStats = ai.pebble.android.data.ChatDetailVisibility.showContextCache(store.resolvedUIMode)
            val showDevChips = ai.pebble.android.data.ChatDetailVisibility.showRotationDebugTelemetry(store.resolvedUIMode)
            val footerMeta = remember(msg.createdAt, msg.outputTokens, msg.durationMs, msg.generationDurationMs, msg.contextTokens, msg.cacheHitRate, msg.coldReason, msg.costUsd, showUsageMetrics, showCtxStats, showDevChips, store.langRevision) {
                val clock = formatClockTime(msg.createdAt); val tps = if (showUsageMetrics) formatTokenSpeed(msg.outputTokens, msg.durationMs, msg.generationDurationMs) else ""
                buildList { if (clock.isNotEmpty()) add(clock); if (tps.isNotEmpty()) add(store.t("msgTps", mapOf("tps" to tps))); if (showCtxStats) { addAll(formatReplyContextMeta(store, msg)) }; val cost = if (showUsageMetrics) (msg.costUsd ?: 0.0) else 0.0; if (cost > 0.0) add(ai.pebble.android.data.formatCostUsd(cost)) }
            }
            val panelShape = RoundedCornerShape(12.dp)
            Surface(
                color = chatL3Surface(p),
                shape = panelShape,
                border = androidx.compose.foundation.BorderStroke(CHAT_L3_BORDER_WIDTH, chatL3Border(p)),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 9.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (msgTools.isNotEmpty()) {
                        var inspectingTool by remember { mutableStateOf<String?>(null) }
                        androidx.compose.foundation.layout.FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            msgTools.forEach { toolName ->
                                ToolChipPill(
                                    chip = toolName,
                                    maxWidthDp = if (compact) 220 else 260,
                                    onClick = { inspectingTool = toolName },
                                )
                            }
                        }
                        inspectingTool?.let { fullTool ->
                            ToolChipInspectDialog(
                                store = store,
                                fullChip = fullTool,
                                onDismiss = { inspectingTool = null },
                            )
                        }
                    }
                    if (msg.body.isNotEmpty()) { androidx.compose.runtime.CompositionLocalProvider(LocalMarkdownMessageContext provides MarkdownMessageContext(role = msg.role, originHost = msg.originHost)) { MarkdownText(text = msg.body) } }
                    MediaGrid(store = store, media = msg.media.orEmpty(), botId = msg.botId.orEmpty().ifEmpty { botId }, onPreviewMedia = onPreviewMedia, onOpenMediaInStage = onOpenMediaInStage)
                    if (footerMeta.isNotEmpty()) { Text(text = footerMeta.joinToString(" \u00b7 "), color = p.mute, fontSize = PebbleFont.caption) }
                }
            }
        }
    }
}
internal fun localizedColdReason(t: (String, Map<String, Any>) -> String, raw: String?): String {
    val key = when (raw?.trim()?.lowercase()) {
        "new_session" -> "msgColdReason_new_session"
        "implicit_cache_miss" -> "msgColdReason_implicit_cache_miss"
        "provider_ttl_expired" -> "msgColdReason_provider_ttl_expired"
        "cross_host_superseded" -> "msgColdReason_cross_host_superseded"
        "harness_switched" -> "msgColdReason_harness_switched"
        "model_switched" -> "msgColdReason_model_switched"
        "auto_rotated" -> "msgColdReason_auto_rotated"
        "auto_compacted" -> "msgColdReason_auto_compacted"
        "resume_failed_fallback" -> "msgColdReason_resume_failed_fallback"
        "pool_env_digest_changed" -> "msgColdReason_pool_env_digest_changed"
        "proc_idle_reaped" -> "msgColdReason_proc_idle_reaped"
        "missing_runtime_session" -> "msgColdReason_missing_runtime_session"
        "context_overflow_reset" -> "msgColdReason_context_overflow_reset"
        else -> null
    } ?: return ""
    val label = t(key, emptyMap()).trim()
    return if (label.isNotEmpty() && label != key) label else ""
}
internal fun formatReplyContextMeta(store: PebbleStore, msg: ChatMessage): List<String> = formatReplyContextMeta(store::t, msg, includeColdReason = store.resolvedUIMode.chatFlag("devChips"))
internal fun formatReplyContextMeta(t: (String, Map<String, Any>) -> String, msg: ChatMessage, includeColdReason: Boolean = true): List<String> = buildList { val ctxTokens = msg.contextTokens ?: 0; if (ctxTokens > 0) { add(t("msgCtxTokens", mapOf("tokens" to formatCompactTokens(ctxTokens)))) }; val hitRate = msg.cacheHitRate; if (hitRate != null) { if (hitRate > 0.0) { add(t("msgCacheHit", mapOf("pct" to formatPercent(hitRate)))) } else { val coldLabel = t("msgCacheCold", emptyMap()); val reasonLabel = if (includeColdReason) localizedColdReason(t, msg.coldReason) else ""; add(if (reasonLabel.isNotEmpty()) "$coldLabel \u00b7 $reasonLabel" else coldLabel) } } }
private fun matchInlineImageTokenAt(s: String, start: Int): Long {
    val n = s.length
    if (start >= n || s[start] != '[') return -1L
    var p = when {
        start + 6 < n && s.regionMatches(start + 1, "image", 0, 5, ignoreCase = true) -> start + 6
        start + 3 < n && s[start + 1] == '\u56fe' && s[start + 2] == '\u7247' -> start + 3
        else -> return -1L
    }
    while (p < n && (s[p] == ' ' || s[p] == '\t' || s[p] == '\n' || s[p] == '\r' || s[p] == '\u000B' || s[p] == '\u000C')) p += 1
    if (p >= n || s[p] != '#') return -1L
    p += 1
    val dStart = p
    var num = 0L
    while (p < n) {
        val c = s[p]
        if (c !in '0'..'9') break
        num = num * 10L + (c.code - '0'.code)
        if (num > Int.MAX_VALUE.toLong()) return -1L
        p += 1
    }
    if (p == dStart || p >= n || s[p] != ']') return -1L
    return ((p + 1).toLong() shl 32) or (num and 0xFFFFFFFFL)
}
internal fun insertImageTokensIntoDraft(draft: String, startIndex: Int, count: Int): String = insertImageTokensAtCursor(draft, draft.length, draft.length, startIndex, count).first
internal fun insertImageTokensAtCursor(draft: String, selectionStart: Int, selectionEnd: Int, startIndex: Int, count: Int): Pair<String, Int> { if (count <= 0) return draft to selectionEnd.coerceIn(0, draft.length); val s = selectionStart.coerceIn(0, draft.length); val e = selectionEnd.coerceIn(s, draft.length); val before = draft.substring(0, s); val after = draft.substring(e); val tokens = (0 until count).joinToString(" ") { "[Image #${startIndex + it}]" }; val lead = if (before.isNotEmpty() && !before.last().isWhitespace()) " " else ""; val trail = if (after.isEmpty() || !after.first().isWhitespace()) " " else ""; val inserted = "$lead$tokens$trail"; val next = before + inserted + after; val nextCursor = before.length + inserted.length; return next to nextCursor }
internal fun removeImageTokenFromDraft(draft: String, removedIndex: Int): String {
    if (draft.isEmpty() || removedIndex <= 0) return draft
    val n = draft.length
    val sb = StringBuilder(n)
    var i = 0
    var spaceTabRun = 0
    var singleSpaceTabChar = ' '
    fun flushSpaceTabRun() {
        if (spaceTabRun == 1) {
            sb.append(singleSpaceTabChar)
        } else if (spaceTabRun >= 2) {
            sb.append(' ')
        }
        spaceTabRun = 0
    }
    fun appendChar(c: Char) {
        if (c == ' ' || c == '\t') {
            if (spaceTabRun == 0) singleSpaceTabChar = c
            spaceTabRun += 1
        } else {
            flushSpaceTabRun()
            sb.append(c)
        }
    }
    while (i < n) {
        val c = draft[i]
        if (c == '[') {
            val packed = matchInlineImageTokenAt(draft, i)
            if (packed >= 0L) {
                val tokEnd = (packed ushr 32).toInt()
                val num = (packed and 0xFFFFFFFFL).toInt()
                when {
                    num == removedIndex -> {}
                    num > removedIndex -> {
                        flushSpaceTabRun()
                        sb.append("[Image #").append(num - 1).append(']')
                    }
                    else -> {
                        flushSpaceTabRun()
                        sb.append(draft, i, tokEnd)
                    }
                }
                i = tokEnd
                continue
            }
        }
        appendChar(c)
        i += 1
    }
    flushSpaceTabRun()
    if (sb.isEmpty()) return ""
    var allBlank = true
    for (k in 0 until sb.length) {
        if (!sb[k].isWhitespace()) { allBlank = false; break }
    }
    return if (allBlank) "" else sb.toString()
}
@Composable internal fun UserImageThumbStrip(store: PebbleStore, images: List<MessageMedia>, alignEnd: Boolean, onPreviewMedia: (MessageMedia) -> Unit, modifier: Modifier = Modifier) {
    if (images.isEmpty()) return; val p = LocalPalette.current
    Row(modifier = modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = if (alignEnd) Arrangement.spacedBy(6.dp, Alignment.End) else Arrangement.spacedBy(6.dp, Alignment.Start)) {
        images.forEachIndexed { idx, img -> Box(
                modifier = Modifier.size(72.dp).clip(RoundedCornerShape(12.dp)).border(1.dp, p.s2, RoundedCornerShape(12.dp))
                    .clickable { onPreviewMedia(img) },
            ) { AuthMediaImage(store = store, path = img.thumbUrl(320), modifier = Modifier.fillMaxSize()); Box(modifier = Modifier .align(Alignment.BottomStart) .padding(4.dp) .clip(RoundedCornerShape(6.dp)) .background(Color.Black.copy(alpha = 0.64f)) .padding(horizontal = 5.dp, vertical = 1.dp)) { Text(text = "#${idx + 1}", color = Color.White, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } }
        }
    }
}
@Composable internal fun UserMessageInlineText(store: PebbleStore, text: String, images: List<MessageMedia>, linkColor: Color, onPreviewMedia: (MessageMedia) -> Unit, textColor: Color? = null) {
    val p = LocalPalette.current; val resolvedTextColor = textColor ?: p.text; val linkStyles = remember(linkColor) { TextLinkStyles(style = SpanStyle(color = linkColor, fontWeight = FontWeight.Medium, textDecoration = TextDecoration.Underline)) }
    val annotated = remember(text, images, linkColor, store.resolvedLang, store.langRevision) {
        buildAnnotatedString {
            val referenced = mutableSetOf<Int>(); var cursor = 0
            var scan = text.indexOf('[')
            while (scan >= 0) {
                val packed = matchInlineImageTokenAt(text, scan)
                if (packed >= 0L) {
                    val tokEnd = (packed ushr 32).toInt()
                    val idx = (packed and 0xFFFFFFFFL).toInt()
                    if (idx in 1..images.size) {
                        if (scan > cursor) { append(text, cursor, scan) }
                        val targetImg = images[idx - 1]
                        val label = store.t("inlineImageRef", mapOf("n" to idx))
                        withLink(LinkAnnotation.Clickable(tag = "img_$idx", styles = linkStyles, linkInteractionListener = { onPreviewMedia(targetImg) })) { append(label) }
                        referenced.add(idx)
                        cursor = tokEnd
                    }
                    scan = text.indexOf('[', tokEnd)
                } else {
                    scan = text.indexOf('[', scan + 1)
                }
            }
            if (cursor < text.length) { append(text, cursor, text.length) }; val unreferenced = (1..images.size).filter { it !in referenced }
            if (unreferenced.isNotEmpty() && text.isNotBlank()) { if (!text.endsWith(" ") && !text.endsWith("\n")) { append(" ") }; unreferenced.forEachIndexed { pos, idx -> if (pos > 0) append(" "); val targetImg = images[idx - 1]; val label = store.t("inlineImageRef", mapOf("n" to idx)); withLink(LinkAnnotation.Clickable(tag = "img_$idx", styles = linkStyles, linkInteractionListener = { onPreviewMedia(targetImg) })) { append(label) } } }
        }
    }
    Text(text = annotated, color = resolvedTextColor, fontSize = PebbleFont.body, lineHeight = PebbleFont.body * 1.45f)
}
internal fun partitionMessageMedia(media: List<MessageMedia>?): Pair<List<MessageMedia>, List<MessageMedia>> {
    if (media.isNullOrEmpty()) return emptyList<MessageMedia>() to emptyList()
    val imgs = mutableListOf<MessageMedia>()
    val files = mutableListOf<MessageMedia>()
    for (m in media) { if (m.isImage) imgs.add(m) else files.add(m) }
    return imgs to files
}
@Composable internal fun MediaGrid(store: PebbleStore, media: List<MessageMedia>, onPreviewMedia: (MessageMedia) -> Unit, hideImages: Boolean = false, standalone: Boolean = false, onUserBubble: Boolean = false, botId: String = "", onOpenMediaInStage: ((MessageMedia) -> Unit)? = null) {
    if (media.isEmpty()) return; val p = LocalPalette.current; val images = remember(media, hideImages) { if (hideImages) emptyList() else media.filter { it.isImage } }; val files = remember(media) { media.filterNot { it.isImage } }
    if (images.isNotEmpty()) {
        if (standalone && images.size == 1) {
            val img = images.first()
            val imgDesc = img.name?.takeIf { it.isNotBlank() } ?: store.t("imageAltFallback")
            val cardShape = RoundedCornerShape(14.dp)
            AuthMediaImage(
                store = store,
                path = img.thumbUrl(640),
                contentScale = ContentScale.Fit,
                modifier = Modifier.widthIn(max = 480.dp).heightIn(max = 360.dp).clip(cardShape).border(1.dp, p.s2, cardShape)
                    .semantics { contentDescription = imgDesc; role = Role.Button }
                    .clickable { onPreviewMedia(img) },
            )
        } else {
            val cardShape = RoundedCornerShape(12.dp)
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                images.chunked(2).forEach { row ->
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        row.forEach { img -> val imgDesc = img.name?.takeIf { it.isNotBlank() } ?: store.t("imageAltFallback")
                            AuthMediaImage(
                                store = store,
                                path = img.thumbUrl(480),
                                modifier = Modifier.then(if (images.size == 1) Modifier.widthIn(max = 280.dp) else Modifier.weight(1f)).height(if (standalone) 160.dp else 180.dp).clip(cardShape)
                                    .then(if (standalone) Modifier.border(1.dp, p.s2, cardShape) else Modifier)
                                    .semantics { contentDescription = imgDesc; role = Role.Button }
                                    .clickable { onPreviewMedia(img) },
                            )
                        }
                    }
                }
            }
        }
    }
    if (files.isNotEmpty()) { Column(verticalArrangement = Arrangement.spacedBy(6.dp)) { files.forEach { file -> FileAttachmentRow(store = store, file = file, botId = botId, onUserBubble = onUserBubble, onOpenInStage = onOpenMediaInStage, onPreviewText = onPreviewMedia) } } }
}
private const val AUTH_MEDIA_CACHE_MAX_KB = 24 * 1024
private val authMediaCache = object : android.util.LruCache<String, ImageBitmap>(AUTH_MEDIA_CACHE_MAX_KB) {
    override fun sizeOf(key: String, value: ImageBitmap): Int =
        ((value.width.toLong() * value.height.toLong() * 4L) / 1024L).coerceAtLeast(1L).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
}
internal fun clearAuthMediaCache() { authMediaCache.evictAll() }
@Composable fun AuthMediaImage(store: PebbleStore, path: String, modifier: Modifier = Modifier, contentScale: ContentScale = ContentScale.Crop) {
    val p = LocalPalette.current; val cacheKey = "${store.activeServer?.id.orEmpty()}|$path"; var bitmap by remember(cacheKey) { mutableStateOf(authMediaCache.get(cacheKey)) }; var failed by remember(cacheKey) { mutableStateOf(false) }
    LaunchedEffect(cacheKey) { if (bitmap != null) return@LaunchedEffect; failed = false; val decoded = withContext(Dispatchers.IO) { runCatching { val bytes = store.fetchMediaBytes(path); val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }; BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds); val maxSide = maxOf(bounds.outWidth, bounds.outHeight).coerceAtLeast(1); var sample = 1; while (maxSide / (sample * 2) >= 1600) sample *= 2; val opts = BitmapFactory.Options().apply { inSampleSize = sample }; BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap() }.getOrNull() }; if (decoded != null) { authMediaCache.put(cacheKey, decoded); bitmap = decoded } else { failed = true } }
    val loaded = bitmap
    if (loaded != null) { Image(bitmap = loaded, contentDescription = null, contentScale = contentScale, modifier = modifier) } else { Box(modifier = modifier.background(p.s1), contentAlignment = Alignment.Center) { if (failed) { Icon(painter = painterResource(PebbleIcons.Image), contentDescription = null, tint = p.mute, modifier = Modifier.size(22.dp)) } else { CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp, color = p.mute) } } }
}
@Composable private fun FileAttachmentRow(store: PebbleStore, file: MessageMedia, botId: String = "", onUserBubble: Boolean = false, onOpenInStage: ((MessageMedia) -> Unit)? = null, onPreviewText: ((MessageMedia) -> Unit)? = null) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); var loading by remember { mutableStateOf(false) }; var errMsg by remember { mutableStateOf("") }; val displayName = file.name?.trim()?.takeIf { it.isNotEmpty() } ?: file.id
    val opensInStage = (file.isHtmlAttachment || file.isXlsxAttachment) && onOpenInStage != null
    val opensImagePreview = !opensInStage && file.isImage && onPreviewText != null
    val opensTextPreview = !opensInStage && !opensImagePreview && file.isPreviewableTextAttachment && onPreviewText != null
    val sizeLabel = remember(file.size) { ai.pebble.android.data.formatByteSize(file.size ?: 0L, includeGb = false) }
    val onDarkUserBubble = onUserBubble && p.dark
    val rowBg = if (onDarkUserBubble) Color.Black.copy(alpha = 0.22f) else if (onUserBubble) Color.Black.copy(alpha = 0.06f) else p.s1
    val titleFg = if (onDarkUserBubble) Color.White else p.text
    val subFg = if (onDarkUserBubble) Color.White.copy(alpha = 0.80f) else p.mute
    val iconFg = if (onDarkUserBubble) Color.White.copy(alpha = 0.88f) else p.text2
    val workspacePath = file.workspacePath?.trim().orEmpty()
    val isPending = file.id.trim().isEmpty() || file.id.startsWith("pending_") || !file.url.trim().startsWith("/api/media/")
    val canPin = botId.isNotEmpty() && !isPending && (workspacePath.isNotEmpty() || file.id.isNotBlank())
    val pinnedEntry = if (canPin) {
        val list = store.pinnedArtifacts[botId].orEmpty()
        if (workspacePath.isNotEmpty()) list.firstOrNull { it.path == workspacePath }
        else list.firstOrNull { it.path == "artifacts/$displayName" }
    } else null
    val isPinned = pinnedEntry != null
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Row(
                modifier = Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(12.dp)).background(rowBg)
                    .clickable(
                        enabled = !loading,
                        onClickLabel = when {
                            opensImagePreview -> store.t("imgPreviewTitle")
                            opensTextPreview -> store.t("attachmentPreview")
                            else -> null
                        },
                    ) {
                        if (opensInStage) {
                            onOpenInStage?.invoke(file)
                            return@clickable
                        }
                        if (opensImagePreview || opensTextPreview) {
                            onPreviewText?.invoke(file)
                            return@clickable
                        }
                        loading = true
                        errMsg = ""
                        scope.launch {
                            try {
                                val data = store.fetchMediaBytes(file.url)
                                val uri = withContext(Dispatchers.IO) { val rootDir = File(context.cacheDir, "pebble-files"); val dir = File(rootDir, ai.pebble.android.data.sanitizeTempFileName(file.id, "media")).apply { mkdirs() }; val safeName = ai.pebble.android.data.sanitizeTempFileName(displayName, ai.pebble.android.data.sanitizeTempFileName(file.id, "file")); val dst = File(dir, safeName); dst.writeBytes(data); FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst) }
                                val share = Intent(Intent.ACTION_SEND).apply {
                                    type = file.mimeType ?: "*/*"
                                    putExtra(Intent.EXTRA_STREAM, uri)
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                }
                                context.startActivity(Intent.createChooser(share, displayName))
                            } catch (_: Throwable) { errMsg = store.t("downloadFailed") } finally { loading = false }
                        }
                    }
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Icon(
                    painterResource(
                        when {
                            file.isXlsxAttachment -> PebbleIcons.FormatListBulleted
                            opensInStage -> PebbleIcons.Code
                            opensImagePreview -> PebbleIcons.Image
                            else -> PebbleIcons.Description
                        },
                    ),
                    contentDescription = null,
                    tint = iconFg,
                    modifier = Modifier.size(18.dp),
                )
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                    Text(text = displayName, color = titleFg, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (sizeLabel.isNotEmpty()) { Text(sizeLabel, color = subFg, fontSize = PebbleFont.caption) }
                }
                if (loading) {
                    CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = subFg)
                } else {
                    Icon(painterResource(when { opensInStage -> PebbleIcons.ArrowOutward; opensImagePreview || opensTextPreview -> PebbleIcons.Visibility; else -> PebbleIcons.ArrowCircleDown }), contentDescription = null, tint = subFg, modifier = Modifier.size(20.dp))
                }
            }
            if (canPin) {
                IconButton(
                    onClick = {
                        scope.launch {
                            runCatching {
                                if (pinnedEntry != null) {
                                    store.unpinArtifact(botId, pinnedEntry.path)
                                    store.showToast(store.t("artifactUnpinned"))
                                } else {
                                    store.pinArtifact(
                                        botId = botId,
                                        path = workspacePath.takeIf { it.isNotEmpty() },
                                        mediaId = if (workspacePath.isEmpty()) file.id else null,
                                        filename = displayName,
                                        title = displayName,
                                    )
                                    store.showToast(store.t("artifactPinned"))
                                }
                            }.onFailure { errMsg = ai.pebble.android.data.errText(it, store.t("opFailed")) }
                        }
                    },
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.PushPin),
                        contentDescription = store.t(if (isPinned) "unpinArtifact" else "pinToWorkspace"),
                        tint = if (isPinned) (if (onDarkUserBubble) Color.White else p.accent) else subFg,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
        }
        if (errMsg.isNotEmpty()) { Text(errMsg, color = p.danger, fontSize = PebbleFont.caption) }
    }
}
