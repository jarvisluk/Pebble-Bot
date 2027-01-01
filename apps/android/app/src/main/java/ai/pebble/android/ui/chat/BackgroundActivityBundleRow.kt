package ai.pebble.android.ui.chat

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
private fun RowScope.BackgroundActivitySummaryBarContent(
    summary: BackgroundActivitySummaryView,
    expanded: Boolean,
) {
    val p = LocalPalette.current
    Icon(
        painter = painterResource(if (expanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
        contentDescription = null,
        tint = p.mute,
        modifier = Modifier.size(scaledIconDp(14.dp)),
    )
    if (summary.hasActiveRunning) {
        BreathingStatusDot(color = p.sageInk, animate = true)
    }
    Text(
        text = summary.title,
        color = if (expanded) p.text else p.text2,
        fontSize = PebbleFont.caption,
        fontWeight = if (expanded) FontWeight.SemiBold else FontWeight.Medium,
        maxLines = 1,
        softWrap = false,
    )
    if (summary.neutralParts.isNotEmpty()) {
        Text(
            text = "\u00b7 ${summary.neutralLine}",
            color = p.mute,
            fontSize = PebbleFont.caption,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
            style = androidx.compose.ui.text.TextStyle(fontFeatureSettings = "tnum"),
        )
    }
    val failedLabel = summary.failedLabel
    if (failedLabel != null) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            modifier = Modifier.testTag("chat.bgActivity.failedAlert"),
        ) {
            Text(
                text = "\u00b7",
                color = p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                softWrap = false,
            )
            Box(
                modifier = Modifier
                    .size(6.dp)
                    .clip(CircleShape)
                    .background(p.danger),
            )
            Text(
                text = failedLabel,
                color = p.danger,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                softWrap = false,
                style = androidx.compose.ui.text.TextStyle(fontFeatureSettings = "tnum"),
            )
        }
    }
}

@Composable
internal fun BackgroundActivityBundleRow(
    store: PebbleStore,
    botId: String,
    botName: String,
    pal: BotAccent,
    bundle: BackgroundActivityBundle,
    expanded: Boolean,
    inSidebar: Boolean,
    compact: Boolean,
    isBotBusy: Boolean,
    supportsSteer: Boolean,
    lastCollabEntryIdByPeer: Map<String, String>,
    expandedCollabIds: MutableMap<String, Boolean>,
    expandedBubbleIds: MutableMap<String, Boolean>,
    highlightEntryId: String?,
    highlightAlpha: () -> Float,
    onToggleExpand: () -> Unit,
    onPreviewMedia: (MessageMedia) -> Unit,
    onOpenCollabMediaInStage: (MessageMedia) -> Unit,
    onOpenStageRef: (StageRef) -> Unit,
    onOpenDesktop: ((String, String?) -> Unit)? = null,
    onReplyMessage: ((ChatMessage, String?) -> Unit)? = null,
    onForwardMessage: ((ChatMessage) -> Unit)? = null,
    onStartMultiSelect: ((ChatMessage) -> Unit)? = null,
    onOpenMergedForward: ((ChatMessage) -> Unit)? = null,
    multiSelectMode: Boolean = false,
    selectedMessageIds: Set<String> = emptySet(),
    onToggleSelectMessage: ((ChatMessage) -> Unit)? = null,
    onSelectTextMessage: ((ChatMessage) -> Unit)? = null,
    onJumpToMessage: ((String) -> Unit)? = null,
    onRetryFailedMessage: ((ChatMessage) -> Unit)? = null,
    onDeleteFailedMessage: ((ChatMessage) -> Unit)? = null,
    onSteerQueuedMessage: ((ChatMessage) -> Unit)? = null,
    onDeleteQueuedMessage: ((ChatMessage) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val reduceMotion = LocalReduceMotion.current
    val haptic = LocalHapticFeedback.current
    val summary = remember(bundle.counts, store.langRevision) {
        buildBackgroundActivitySummaryParts(bundle.counts) { key, vars ->
            if (vars.isEmpty()) store.t(key) else store.t(key, vars)
        }
    }
    val toggleHint = store.t(if (expanded) "chatBgActivityCollapseHint" else "chatBgActivityExpandHint")
    val a11yDescription = "${summary.plainText} \u00b7 $toggleHint"
    val cardShape = CHAT_L3_SHAPE
    val expandedBg = if (inSidebar) p.s1 else p.card
    val dividerColor = if (summary.hasFailed) {
        p.danger.copy(alpha = if (p.dark) 0.36f else 0.30f)
    } else {
        p.s2.copy(alpha = if (p.dark) 0.65f else 0.80f)
    }
    val highlightColor = p.sel
    fun Modifier.childFlash(entryId: String): Modifier =
        if (entryId != highlightEntryId) {
            this
        } else {
            drawBehind {
                val a = highlightAlpha()
                if (a > 0f) {
                    drawRoundRect(
                        color = highlightColor.copy(alpha = a),
                        cornerRadius = CornerRadius(10.dp.toPx()),
                    )
                }
            }
        }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .then(
                if (expanded) {
                    Modifier
                        .clip(cardShape)
                        .background(expandedBg)
                        .border(CHAT_L3_BORDER_WIDTH, dividerColor, cardShape)
                        .testTag("chat.bgActivity.expandedContainer")
                } else {
                    Modifier
                },
            )
            .animateContentSize(
                animationSpec = if (reduceMotion) snap() else tween(durationMillis = 180, easing = FastOutSlowInEasing),
            )
            .testTag("chat.bgActivity.row"),
        horizontalAlignment = Alignment.Start,
    ) {
        if (!expanded) {
            L1LightRow(
                onClick = {
                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                    onToggleExpand()
                },
                onClickLabel = toggleHint,
                testTag = "chat.bgActivity.toggle",
                modifier = Modifier.semantics { contentDescription = a11yDescription },
            ) {
                BackgroundActivitySummaryBarContent(summary = summary, expanded = false)
            }
        } else {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clickable(role = Role.Button, onClickLabel = toggleHint) {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        onToggleExpand()
                    }
                    .padding(horizontal = 12.dp, vertical = 10.dp)
                    .semantics { contentDescription = a11yDescription }
                    .testTag("chat.bgActivity.toggle"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                BackgroundActivitySummaryBarContent(summary = summary, expanded = true)
            }
            HorizontalDivider(
                modifier = Modifier.padding(horizontal = 12.dp),
                thickness = 0.5.dp,
                color = dividerColor,
            )
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 10.dp, vertical = 8.dp)
                    .testTag("chat.bgActivity.body"),
                verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT),
            ) {
                bundle.items.forEach { item ->
                    when (val el = item.element) {
                        is ChatStreamElement.Overlay -> {
                            val ov = el.overlay
                            if (ov is TimelineAnchoredOverlay.Task) {
                                Box(
                                    modifier = Modifier.fillMaxWidth(),
                                    contentAlignment = Alignment.CenterStart,
                                ) {
                                    SubBotTimelineCard(
                                        store = store,
                                        botId = botId,
                                        task = ov.task,
                                        inSidebar = true,
                                        onOpenStageRef = onOpenStageRef,
                                        onOpenDesktop = onOpenDesktop,
                                    )
                                }
                            }
                        }
                        is ChatStreamElement.Entry -> {
                            when (val entry = el.entry) {
                                is TimelineEntry.Collab -> {
                                    Box(modifier = Modifier.fillMaxWidth().childFlash(entry.id)) {
                                        CollabFoldRow(
                                            store = store,
                                            botId = botId,
                                            botName = botName,
                                            entry = entry,
                                            isLastGroupForPeer = lastCollabEntryIdByPeer[entry.peerId] == entry.id,
                                            expanded = expandedCollabIds[entry.id] == true,
                                            onToggleExpand = {
                                                if (expandedCollabIds[entry.id] == true) {
                                                    expandedCollabIds.remove(entry.id)
                                                } else {
                                                    expandedCollabIds[entry.id] = true
                                                }
                                            },
                                            onPreviewMedia = onPreviewMedia,
                                            onOpenMediaInStage = onOpenCollabMediaInStage,
                                        )
                                    }
                                }
                                is TimelineEntry.Message -> {
                                    val msgId = entry.msg.id
                                    val expandKey = entry.id
                                    val toggleBodyExpanded: () -> Unit = remember(expandedBubbleIds, expandKey) {
                                        {
                                            if (expandedBubbleIds[expandKey] == true) {
                                                expandedBubbleIds.remove(expandKey)
                                            } else {
                                                expandedBubbleIds[expandKey] = true
                                            }
                                        }
                                    }
                                    Box(modifier = Modifier.fillMaxWidth().childFlash(entry.id)) {
                                        MessageBubble(
                                            store = store,
                                            msg = entry.msg,
                                            soft = pal.bubbleBg,
                                            bubbleText = pal.bubbleText,
                                            onPreviewMedia = onPreviewMedia,
                                            botId = botId,
                                            botName = botName,
                                            accentColor = pal.collabInk,
                                            checkAccentColor = pal.accent,
                                            checkOnAccentColor = pal.onAccent,
                                            inSidebar = true,
                                            compact = compact,
                                            hasLaterTurn = true,
                                            isBotBusy = isBotBusy,
                                            supportsSteer = supportsSteer,
                                            userStatus = null,
                                            showUserStatus = true,
                                            onOpenStageRef = onOpenStageRef,
                                            onOpenDesktop = onOpenDesktop,
                                            onReply = onReplyMessage,
                                            onForward = onForwardMessage,
                                            onStartMultiSelect = onStartMultiSelect,
                                            onOpenMergedForward = onOpenMergedForward,
                                            multiSelectMode = multiSelectMode,
                                            isSelected = multiSelectMode && msgId in selectedMessageIds,
                                            onToggleSelect = onToggleSelectMessage,
                                            onSelectText = onSelectTextMessage,
                                            onJumpToMessage = onJumpToMessage,
                                            onRetryFailed = onRetryFailedMessage,
                                            onDeleteFailed = onDeleteFailedMessage,
                                            onSteerQueued = onSteerQueuedMessage,
                                            onDeleteQueued = onDeleteQueuedMessage,
                                            collabInk = pal.collabInk,
                                            isBodyExpanded = expandedBubbleIds[expandKey] == true,
                                            onToggleBodyExpanded = toggleBodyExpanded,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
