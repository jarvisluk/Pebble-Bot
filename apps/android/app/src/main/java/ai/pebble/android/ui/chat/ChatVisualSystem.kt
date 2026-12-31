package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.NextStepCard
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageKind
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

// 3-tier chat message spacing rhythm (cross-platform unified: 6 / 12 / 22 dp).
internal val CHAT_GAP_TIGHT: Dp = 6.dp
internal val CHAT_GAP_NORMAL: Dp = 12.dp
internal val CHAT_GAP_TURN: Dp = 22.dp

// 4-tier card geometry tokens.
internal val CHAT_L1_ROW_SHAPE = RoundedCornerShape(8.dp)
internal val CHAT_L3_RADIUS: Dp = 14.dp
internal val CHAT_L3_MAX_WIDTH: Dp = 460.dp
internal val CHAT_L3_BORDER_WIDTH: Dp = 1.dp
internal val CHAT_L3_SHAPE = RoundedCornerShape(CHAT_L3_RADIUS)

internal val CHAT_L4_RADIUS: Dp = 16.dp
internal val CHAT_L4_MAX_WIDTH: Dp = 480.dp
internal val CHAT_L4_BORDER_WIDTH: Dp = 1.dp
internal val CHAT_L4_SHAPE = RoundedCornerShape(CHAT_L4_RADIUS)

internal enum class ChatGapTier(val dp: Dp) {
    TIGHT(CHAT_GAP_TIGHT),
    NORMAL(CHAT_GAP_NORMAL),
    TURN(CHAT_GAP_TURN),
}

internal enum class ChatCardTier {
    L1_LIGHT_ROW,
    L2_PRIMARY_BUBBLE,
    L3_ACTIVE_CARD,
    L4_DECISION_CARD,
}

internal fun chatL3Surface(p: PebblePalette, warn: Boolean = false): Color =
    if (warn) {
        p.busy.copy(alpha = if (p.dark) 0.12f else 0.08f)
    } else {
        lerp(p.page, p.card, if (p.dark) 0.72f else 0.58f)
    }

internal fun chatL3Border(p: PebblePalette, warn: Boolean = false): Color =
    if (warn) {
        p.busy.copy(alpha = if (p.dark) 0.44f else 0.46f)
    } else {
        p.s2.copy(alpha = if (p.dark) 0.78f else 0.92f)
    }

internal fun chatL4Surface(p: PebblePalette): Color =
    if (p.dark) p.formCard else p.page

internal fun chatL4Border(p: PebblePalette, warn: Boolean = false): Color =
    if (warn) {
        p.busy.copy(alpha = if (p.dark) 0.52f else 0.56f)
    } else {
        p.s3.copy(alpha = if (p.dark) 0.85f else 0.95f)
    }

internal fun resolveSubBotTaskTier(
    status: String,
    stalled: Boolean = false,
    pendingSummary: Boolean = false,
): ChatCardTier {
    val norm = status.trim().lowercase()
    val terminal = (norm == "completed" || norm == "failed" || norm == "cancelled") && !stalled && !pendingSummary
    return if (terminal) ChatCardTier.L1_LIGHT_ROW else ChatCardTier.L3_ACTIVE_CARD
}

internal fun resolveRippleTier(active: Boolean): ChatCardTier =
    if (active) ChatCardTier.L3_ACTIVE_CARD else ChatCardTier.L1_LIGHT_ROW

internal fun resolveActionCardTier(card: ChatCard): ChatCardTier {
    if (card.kind == "secret_receipt") return ChatCardTier.L1_LIGHT_ROW
    val items = resolveActionCardItems(card)
    if (items.isNotEmpty()) return ChatCardTier.L4_DECISION_CARD
    val takeoverTerminal = card.code == "takeover_progress" &&
        resolveTakeoverProgressTerminalKey(card.status, card.resolvedActionId) != null
    val isTerminal = card.status == "confirmed" || card.status == "dismissed" || takeoverTerminal
    return if (isTerminal) ChatCardTier.L1_LIGHT_ROW else ChatCardTier.L4_DECISION_CARD
}

internal fun resolveNextStepCardTier(card: NextStepCard): ChatCardTier =
    if (card.selectedOptionId.isNotBlank()) ChatCardTier.L1_LIGHT_ROW else ChatCardTier.L3_ACTIVE_CARD

internal fun resolveTimelineEntryTier(
    entry: TimelineEntry,
    botTasks: List<BotTask> = emptyList(),
    botRipples: List<Ripple> = emptyList(),
): ChatCardTier = when (entry) {
    is TimelineEntry.Collab -> ChatCardTier.L1_LIGHT_ROW
    is TimelineEntry.Message -> {
        val m = entry.msg
        when (m.role) {
            "user", "assistant" -> ChatCardTier.L2_PRIMARY_BUBBLE
            "agent_reply" -> ChatCardTier.L1_LIGHT_ROW
            "card" -> m.card?.let(::resolveActionCardTier) ?: ChatCardTier.L1_LIGHT_ROW
            "bot_out", "bot_in" -> m.card?.let(::resolveActionCardTier) ?: ChatCardTier.L2_PRIMARY_BUBBLE
            "stage" -> {
                val st = m.stage
                when {
                    st == null -> ChatCardTier.L1_LIGHT_ROW
                    st.resolvedKind == StageKind.TASK && !st.taskId.isNullOrBlank() -> {
                        val live = botTasks.firstOrNull { it.id == st.taskId }
                        if (live != null) {
                            resolveSubBotTaskTier(
                                status = live.status,
                                stalled = live.isStalled,
                                pendingSummary = live.isPendingSummary,
                            )
                        } else {
                            resolveSubBotTaskTier(st.subtitle.orEmpty().ifEmpty { "completed" })
                        }
                    }
                    st.resolvedKind == StageKind.RIPPLE && !st.rippleId.isNullOrBlank() -> {
                        val live = botRipples.firstOrNull { it.id == st.rippleId }
                        resolveRippleTier(active = live?.isActive ?: true)
                    }
                    else -> ChatCardTier.L3_ACTIVE_CARD
                }
            }
            "context_rotation" -> ChatCardTier.L1_LIGHT_ROW
            else -> if (m.from == "command") ChatCardTier.L2_PRIMARY_BUBBLE else ChatCardTier.L1_LIGHT_ROW
        }
    }
}

private enum class SpacingSide { USER, BOT, NEUTRAL }

private fun spacingSideOf(entry: TimelineEntry): SpacingSide = when (entry) {
    is TimelineEntry.Collab -> SpacingSide.BOT
    is TimelineEntry.Message -> when (entry.msg.role) {
        "user", "bot_out" -> SpacingSide.USER
        "assistant", "agent_reply", "bot_in", "stage", "card" -> SpacingSide.BOT
        else -> if (entry.msg.from == "command") SpacingSide.BOT else SpacingSide.NEUTRAL
    }
}

private fun entryTurnNumber(entry: TimelineEntry): Int = when (entry) {
    is TimelineEntry.Message -> entry.msg.turn ?: 0
    is TimelineEntry.Collab -> entry.items.firstOrNull()?.turn ?: 0
}

private fun entrySessionId(entry: TimelineEntry): String = when (entry) {
    is TimelineEntry.Message -> entry.msg.sessionId?.trim().orEmpty()
    is TimelineEntry.Collab -> entry.items.firstOrNull()?.sessionId?.trim().orEmpty()
}

internal fun resolveTimelineGapTier(
    prev: TimelineEntry,
    cur: TimelineEntry,
    prevTier: ChatCardTier,
    curTier: ChatCardTier,
): ChatGapTier {
    if (cur.showStamp) return ChatGapTier.TURN
    val prevSide = spacingSideOf(prev)
    val curSide = spacingSideOf(cur)
    if (cur.switchedSide || (prevSide != SpacingSide.NEUTRAL && curSide != SpacingSide.NEUTRAL && prevSide != curSide)) {
        return ChatGapTier.TURN
    }
    if (prevSide == SpacingSide.NEUTRAL || curSide == SpacingSide.NEUTRAL) {
        val isRotation = (prev as? TimelineEntry.Message)?.msg?.role == "context_rotation" ||
            (cur as? TimelineEntry.Message)?.msg?.role == "context_rotation"
        return if (isRotation) ChatGapTier.TURN else ChatGapTier.NORMAL
    }
    if (prevSide == SpacingSide.USER && curSide == SpacingSide.USER) {
        return ChatGapTier.TIGHT
    }

    // Both entries are on the BOT side.
    if (prevTier == ChatCardTier.L2_PRIMARY_BUBBLE) {
        if (cur is TimelineEntry.Collab) return ChatGapTier.TURN
        val prevSession = entrySessionId(prev)
        val curSession = entrySessionId(cur)
        if (prevSession.isNotEmpty() && curSession.isNotEmpty() && prevSession != curSession) {
            return ChatGapTier.TURN
        }
        val prevTurn = entryTurnNumber(prev)
        val curTurn = entryTurnNumber(cur)
        if (prevTurn > 0 && curTurn > 0 && prevTurn != curTurn) {
            return ChatGapTier.TURN
        }
        if ((cur as? TimelineEntry.Message)?.msg?.role == "agent_reply") {
            return ChatGapTier.TURN
        }
    }

    if (prevTier == ChatCardTier.L1_LIGHT_ROW && curTier == ChatCardTier.L1_LIGHT_ROW) {
        return ChatGapTier.TIGHT
    }
    if (prevTier == ChatCardTier.L3_ACTIVE_CARD && curTier == ChatCardTier.L3_ACTIVE_CARD) {
        return ChatGapTier.TIGHT
    }
    if (prev is TimelineEntry.Collab && curTier == ChatCardTier.L3_ACTIVE_CARD) {
        return ChatGapTier.TIGHT
    }
    if (prevTier == ChatCardTier.L2_PRIMARY_BUBBLE && curTier == ChatCardTier.L2_PRIMARY_BUBBLE) {
        return ChatGapTier.TIGHT
    }
    return ChatGapTier.NORMAL
}

internal fun computeTimelineGapTiers(
    entries: List<TimelineEntry>,
    botTasks: List<BotTask> = emptyList(),
    botRipples: List<Ripple> = emptyList(),
): List<ChatGapTier> {
    if (entries.isEmpty()) return emptyList()
    val tiers = Array(entries.size) { idx -> resolveTimelineEntryTier(entries[idx], botTasks, botRipples) }
    return List(entries.size) { idx ->
        if (idx == 0) {
            ChatGapTier.TIGHT
        } else {
            resolveTimelineGapTier(
                prev = entries[idx - 1],
                cur = entries[idx],
                prevTier = tiers[idx - 1],
                curTier = tiers[idx],
            )
        }
    }
}

internal fun resolveOverlayExtraTopDp(
    prevEntry: TimelineEntry?,
    prevOverlay: TimelineAnchoredOverlay?,
    curOverlay: TimelineAnchoredOverlay,
    botTasks: List<BotTask> = emptyList(),
    botRipples: List<Ripple> = emptyList(),
): Dp {
    val curTier = when (curOverlay) {
        is TimelineAnchoredOverlay.Task -> resolveSubBotTaskTier(
            status = curOverlay.task.status,
            stalled = curOverlay.task.isStalled,
            pendingSummary = curOverlay.task.isPendingSummary,
        )
        is TimelineAnchoredOverlay.Approval,
        is TimelineAnchoredOverlay.Question,
        is TimelineAnchoredOverlay.Secret -> ChatCardTier.L4_DECISION_CARD
    }
    if (prevOverlay != null) {
        val prevTier = when (prevOverlay) {
            is TimelineAnchoredOverlay.Task -> resolveSubBotTaskTier(
                status = prevOverlay.task.status,
                stalled = prevOverlay.task.isStalled,
                pendingSummary = prevOverlay.task.isPendingSummary,
            )
            is TimelineAnchoredOverlay.Approval,
            is TimelineAnchoredOverlay.Question,
            is TimelineAnchoredOverlay.Secret -> ChatCardTier.L4_DECISION_CARD
        }
        val gap = if (prevTier == curTier && (curTier == ChatCardTier.L3_ACTIVE_CARD || curTier == ChatCardTier.L1_LIGHT_ROW)) {
            ChatGapTier.TIGHT
        } else {
            ChatGapTier.NORMAL
        }
        return (gap.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
    }
    if (prevEntry == null) return 0.dp
    val prevSide = spacingSideOf(prevEntry)
    val gap = when {
        prevSide == SpacingSide.USER -> ChatGapTier.TURN
        prevEntry is TimelineEntry.Collab && curTier == ChatCardTier.L3_ACTIVE_CARD -> ChatGapTier.TIGHT
        else -> {
            val prevTier = resolveTimelineEntryTier(prevEntry, botTasks, botRipples)
            if (prevTier == ChatCardTier.L3_ACTIVE_CARD && curTier == ChatCardTier.L3_ACTIVE_CARD) {
                ChatGapTier.TIGHT
            } else {
                ChatGapTier.NORMAL
            }
        }
    }
    return (gap.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
}

internal fun resolveSegmentExtraTopDp(
    prev: BackgroundActivitySegment?,
    cur: BackgroundActivitySegment,
    botTasks: List<BotTask> = emptyList(),
    botRipples: List<Ripple> = emptyList(),
): Dp {
    if (prev == null) return 0.dp
    if (cur is BackgroundActivitySegment.Single && cur.element is ChatStreamElement.Entry && prev is BackgroundActivitySegment.Single && prev.element is ChatStreamElement.Entry) {
        val gap = resolveTimelineGapTier(
            prev = prev.element.entry,
            cur = cur.element.entry,
            prevTier = resolveTimelineEntryTier(prev.element.entry, botTasks, botRipples),
            curTier = resolveTimelineEntryTier(cur.element.entry, botTasks, botRipples),
        )
        return (gap.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
    }
    if (cur is BackgroundActivitySegment.Single && cur.element is ChatStreamElement.Overlay) {
        val prevEntry = (prev as? BackgroundActivitySegment.Single)?.element?.let { (it as? ChatStreamElement.Entry)?.entry }
        val prevOverlay = (prev as? BackgroundActivitySegment.Single)?.element?.let { (it as? ChatStreamElement.Overlay)?.overlay }
        if (prev is BackgroundActivitySegment.Bundle) {
            return (ChatGapTier.NORMAL.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
        }
        return resolveOverlayExtraTopDp(
            prevEntry = prevEntry,
            prevOverlay = prevOverlay,
            curOverlay = cur.element.overlay,
            botTasks = botTasks,
            botRipples = botRipples,
        )
    }
    val curFirstEntry = when (cur) {
        is BackgroundActivitySegment.Single -> (cur.element as? ChatStreamElement.Entry)?.entry
        is BackgroundActivitySegment.Bundle -> (cur.bundle.items.firstOrNull()?.element as? ChatStreamElement.Entry)?.entry
    }
    if (curFirstEntry?.showStamp == true) {
        return (ChatGapTier.TURN.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
    }
    val prevSide = when (prev) {
        is BackgroundActivitySegment.Bundle -> SpacingSide.BOT
        is BackgroundActivitySegment.Single -> when (val el = prev.element) {
            is ChatStreamElement.Entry -> spacingSideOf(el.entry)
            is ChatStreamElement.Overlay -> SpacingSide.BOT
        }
    }
    val curSide = when (cur) {
        is BackgroundActivitySegment.Bundle -> SpacingSide.BOT
        is BackgroundActivitySegment.Single -> when (val el = cur.element) {
            is ChatStreamElement.Entry -> spacingSideOf(el.entry)
            is ChatStreamElement.Overlay -> SpacingSide.BOT
        }
    }
    if (prevSide != SpacingSide.NEUTRAL && curSide != SpacingSide.NEUTRAL && prevSide != curSide) {
        return (ChatGapTier.TURN.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
    }
    val prevTier = when (prev) {
        is BackgroundActivitySegment.Bundle -> ChatCardTier.L1_LIGHT_ROW
        is BackgroundActivitySegment.Single -> when (val el = prev.element) {
            is ChatStreamElement.Entry -> resolveTimelineEntryTier(el.entry, botTasks, botRipples)
            is ChatStreamElement.Overlay -> when (val ov = el.overlay) {
                is TimelineAnchoredOverlay.Task -> resolveSubBotTaskTier(ov.task.status, ov.task.isStalled, ov.task.isPendingSummary)
                else -> ChatCardTier.L4_DECISION_CARD
            }
        }
    }
    val curTier = when (cur) {
        is BackgroundActivitySegment.Bundle -> ChatCardTier.L1_LIGHT_ROW
        is BackgroundActivitySegment.Single -> when (val el = cur.element) {
            is ChatStreamElement.Entry -> resolveTimelineEntryTier(el.entry, botTasks, botRipples)
            is ChatStreamElement.Overlay -> when (val ov = el.overlay) {
                is TimelineAnchoredOverlay.Task -> resolveSubBotTaskTier(ov.task.status, ov.task.isStalled, ov.task.isPendingSummary)
                else -> ChatCardTier.L4_DECISION_CARD
            }
        }
    }
    val gap = when {
        prevTier == ChatCardTier.L2_PRIMARY_BUBBLE && cur is BackgroundActivitySegment.Bundle -> ChatGapTier.NORMAL
        prevTier == ChatCardTier.L1_LIGHT_ROW && curTier == ChatCardTier.L1_LIGHT_ROW -> ChatGapTier.TIGHT
        prevTier == ChatCardTier.L3_ACTIVE_CARD && curTier == ChatCardTier.L3_ACTIVE_CARD -> ChatGapTier.TIGHT
        else -> ChatGapTier.NORMAL
    }
    return (gap.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
}

@Composable
internal fun BreathingStatusDot(
    color: Color,
    animate: Boolean = true,
    modifier: Modifier = Modifier,
) {
    val reduceMotion = LocalReduceMotion.current
    val pulseState = if (animate && !reduceMotion) {
        val transition = rememberInfiniteTransition(label = "l3_breathing_dot")
        transition.animateFloat(
            initialValue = 0f,
            targetValue = 1f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1050, easing = FastOutSlowInEasing),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "l3_breathing_dot_progress",
        )
    } else {
        null
    }
    Canvas(modifier = modifier.size(12.dp)) {
        val pulseProgress = pulseState?.value ?: 0f
        val coreRadius = 3.25.dp.toPx()
        if (animate) {
            val haloRadius = (4.8f + pulseProgress * 1.4f).dp.toPx().coerceAtMost(size.minDimension / 2f)
            val haloAlpha = 0.24f - pulseProgress * 0.14f
            drawCircle(color = color.copy(alpha = haloAlpha), radius = haloRadius)
        }
        drawCircle(
            color = color.copy(alpha = if (animate && pulseState != null) 1f - pulseProgress * 0.2f else 1f),
            radius = coreRadius,
        )
    }
}

@Composable
internal fun L1LightRow(
    onClick: (() -> Unit)? = null,
    onClickLabel: String? = null,
    testTag: String? = null,
    modifier: Modifier = Modifier,
    content: @Composable RowScope.() -> Unit,
) {
    val taggedModifier = if (testTag != null) Modifier.testTag(testTag) else Modifier
    if (onClick != null) {
        Box(
            modifier = modifier
                .fillMaxWidth()
                .layout { measurable, constraints ->
                    val placeable = measurable.measure(constraints)
                    val visualHeight = (placeable.height - 16.dp.roundToPx()).coerceAtLeast(30.dp.roundToPx())
                    layout(placeable.width, visualHeight) {
                        placeable.placeRelative(0, (visualHeight - placeable.height) / 2)
                    }
                },
            contentAlignment = Alignment.CenterStart,
        ) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .defaultMinSize(minHeight = 48.dp)
                    .clip(CHAT_L1_ROW_SHAPE)
                    .clickable(role = Role.Button, onClickLabel = onClickLabel, onClick = onClick)
                    .padding(horizontal = 4.dp, vertical = 5.dp)
                    .then(taggedModifier),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
                content = content,
            )
        }
    } else {
        Box(modifier = modifier.fillMaxWidth()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 4.dp, vertical = 4.dp)
                    .then(taggedModifier),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
                content = content,
            )
        }
    }
}

@Composable
internal fun L3ActiveCardShell(
    warn: Boolean = false,
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    val p = LocalPalette.current
    Surface(
        color = chatL3Surface(p, warn = warn),
        shape = CHAT_L3_SHAPE,
        border = BorderStroke(CHAT_L3_BORDER_WIDTH, chatL3Border(p, warn = warn)),
        modifier = modifier
            .widthIn(max = CHAT_L3_MAX_WIDTH)
            .fillMaxWidth(),
        content = content,
    )
}

@Composable
internal fun L4DecisionCardShell(
    warn: Boolean = false,
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    val p = LocalPalette.current
    Surface(
        color = chatL4Surface(p),
        shape = CHAT_L4_SHAPE,
        shadowElevation = if (p.dark) 3.dp else 2.dp,
        border = BorderStroke(CHAT_L4_BORDER_WIDTH, chatL4Border(p, warn = warn)),
        modifier = modifier
            .widthIn(max = CHAT_L4_MAX_WIDTH)
            .fillMaxWidth(),
        content = content,
    )
}

@Composable
internal fun L4EyebrowRow(
    dotColor: Color,
    text: String,
    textColor: Color,
    modifier: Modifier = Modifier,
    trailing: (@Composable () -> Unit)? = null,
) {
    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Box(
            modifier = Modifier
                .size(6.5.dp)
                .clip(CircleShape)
                .background(dotColor),
        )
        Text(
            text = text,
            color = textColor,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        trailing?.invoke()
    }
}
