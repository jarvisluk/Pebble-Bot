package ai.pebble.android.ui.chat

import ai.pebble.android.data.ChatDetailVisibility
import ai.pebble.android.data.LiveTimelineItem
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnPlan
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StreamTelemetryProbe
import ai.pebble.android.data.aggregateToolChips
import ai.pebble.android.data.buildLiveTurnStaticTimeline
import ai.pebble.android.data.filterLiveTimelineItems
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatToolChipLabel
import ai.pebble.android.data.formatToolSummary
import ai.pebble.android.data.liveProseBubbleExpandKey
import ai.pebble.android.data.resolveLiveTurnTimeline
import ai.pebble.android.data.visibleLiveTimelineItems
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleMoodFor
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import kotlinx.coroutines.flow.first
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import kotlin.math.ceil
import kotlinx.coroutines.delay

@Composable
private fun ElapsedTimerLabel(startedAt: Long, color: Color) {
    if (startedAt <= 0L) return
    var nowMs by remember(startedAt) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(startedAt) {
        while (true) {
            delay(1000L)
            nowMs = System.currentTimeMillis()
        }
    }
    val elapsed = (nowMs - startedAt).coerceAtLeast(0L)
    if (elapsed >= 1000L) {
        val elapsedSec = elapsed / 1000L
        val elapsedText = remember(elapsedSec) { formatDurationMs((elapsedSec * 1000L).toDouble()) }
        if (elapsedText.isNotEmpty()) {
            Text(
                text = "\u00b7 $elapsedText",
                color = color,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                softWrap = false,
            )
        }
    }
}

@Composable
private fun LivePulseDot(color: Color, reducedMotion: Boolean) {
    val alphaState = if (reducedMotion) {
        null
    } else {
        val transition = rememberInfiniteTransition(label = "live_dot")
        transition.animateFloat(
            initialValue = 1f,
            targetValue = 0.35f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 750),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "live_dot_alpha",
        )
    }
    Canvas(modifier = Modifier.size(7.dp)) {
        drawCircle(color = color.copy(alpha = alphaState?.value ?: 1f), radius = size.minDimension / 2f)
    }
}

private const val MAX_FOOTER_TOOL_CHARS = 48

internal fun compactToolLabel(raw: String, maxLen: Int = MAX_FOOTER_TOOL_CHARS): String {
    val len = raw.length
    var start = 0
    while (start < len && raw[start].isWhitespace()) start += 1
    var end = len
    while (end > start && raw[end - 1].isWhitespace()) end -= 1
    if (start >= end) return ""
    val trimmedLen = end - start
    var needsCollapse = false
    var prevSpace = false
    for (i in start until end) {
        val c = raw[i]
        if (c.isWhitespace()) {
            if (c != ' ' || prevSpace) {
                needsCollapse = true
                break
            }
            prevSpace = true
        } else {
            prevSpace = false
        }
    }
    if (!needsCollapse) {
        if (trimmedLen <= maxLen) {
            return if (start == 0 && end == len) raw else raw.substring(start, end)
        }
        val cutEnd = (start + maxLen - 1).coerceAtMost(end)
        var e = cutEnd
        while (e > start && raw[e - 1].isWhitespace()) e -= 1
        return raw.substring(start, e) + "\u2026"
    }
    val sb = StringBuilder(minOf(trimmedLen, maxLen))
    prevSpace = false
    for (i in start until end) {
        val c = raw[i]
        if (c.isWhitespace()) {
            if (!prevSpace) {
                if (sb.length >= maxLen) {
                    var e = maxLen - 1
                    while (e > 0 && sb[e - 1] == ' ') e -= 1
                    sb.setLength(e)
                    sb.append('\u2026')
                    return sb.toString()
                }
                sb.append(' ')
                prevSpace = true
            }
        } else {
            if (sb.length >= maxLen) {
                var e = maxLen - 1
                while (e > 0 && sb[e - 1] == ' ') e -= 1
                sb.setLength(e)
                sb.append('\u2026')
                return sb.toString()
            }
            sb.append(c)
            prevSpace = false
        }
    }
    return sb.toString()
}

@Composable
private fun InterimShimmerFooter(text: String, color: Color, reducedMotion: Boolean) {
    val alphaState = if (reducedMotion) {
        null
    } else {
        val transition = rememberInfiniteTransition(label = "interim_shimmer")
        transition.animateFloat(
            initialValue = 0.95f,
            targetValue = 0.42f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1050),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "interim_shimmer_alpha",
        )
    }
    Text(
        text = text,
        color = color,
        fontSize = PebbleFont.caption,
        maxLines = 1,
        overflow = TextOverflow.Ellipsis,
        modifier = Modifier.graphicsLayer { alpha = alphaState?.value ?: 0.82f },
    )
}

@Composable
private fun InterimPlanRow(store: PebbleStore, plan: LiveTurnPlan) {
    val p = LocalPalette.current
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Icon(
            painter = painterResource(PebbleIcons.FormatListBulleted),
            contentDescription = null,
            tint = p.mute,
            modifier = Modifier.size(13.dp),
        )
        Text(
            text = store.t("planProgress", mapOf("done" to plan.done, "total" to plan.total)),
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            softWrap = false,
        )
        val cur = plan.current?.trim().orEmpty()
        if (cur.isNotEmpty()) {
            Text(
                text = "\u00b7 $cur",
                color = p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun ThoughtTimelineBlock(store: PebbleStore, text: String, expanded: Boolean) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .height(IntrinsicSize.Min)
            .padding(start = 4.dp)
            .testTag("chat.liveTurn.thought"),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            modifier = Modifier
                .width(2.dp)
                .fillMaxHeight()
                .background(p.s2, RoundedCornerShape(1.dp)),
        )
        Column(
            modifier = Modifier
                .weight(1f)
                .padding(vertical = 1.dp),
            verticalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            Text(
                text = store.t("worklogThoughtTag"),
                color = p.mute,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                softWrap = false,
            )
            Text(
                text = text,
                color = p.text2,
                fontSize = PebbleFont.secondary,
                maxLines = if (expanded) Int.MAX_VALUE else 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
internal fun ToolChipInspectDialog(store: PebbleStore, fullChip: String, onDismiss: () -> Unit) {
    val p = LocalPalette.current
    val context = LocalContext.current
    AlertDialog(
        onDismissRequest = onDismiss,
        text = {
            SelectionContainer {
                Text(
                    text = fullChip,
                    color = p.text,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                    modifier = Modifier
                        .heightIn(max = 260.dp)
                        .verticalScroll(rememberScrollState()),
                )
            }
        },
        confirmButton = {
            TextButton(onClick = {
                copyToClipboard(context, fullChip)
                store.showToast(store.t("copied"))
                onDismiss()
            }) {
                Text(store.t("copy"))
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(store.t("cancel"))
            }
        },
    )
}

@Composable
internal fun ToolChipPill(chip: String, maxWidthDp: Int, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val p = LocalPalette.current
    val displayLabel = remember(chip) { formatToolChipLabel(chip) }
    Surface(
        color = p.s1,
        shape = RoundedCornerShape(8.dp),
        onClick = onClick,
        modifier = modifier.widthIn(max = maxWidthDp.dp),
    ) {
        Text(
            text = displayLabel,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontFamily = MonoFont,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ToolBurstRow(store: PebbleStore, chips: List<String>, expanded: Boolean, compact: Boolean) {
    val p = LocalPalette.current
    var inspectingChip by remember { mutableStateOf<String?>(null) }
    val chipCap = if (compact) 2 else 3
    val overflow = if (!expanded && chips.size > chipCap) chips.size - chipCap else 0
    val shownChips = remember(chips, chipCap, overflow) { if (overflow > 0) chips.take(chipCap) else chips }
    if (expanded) {
        FlowRow(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("chat.liveTurn.toolBurst"),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(5.dp),
        ) {
            shownChips.forEachIndexed { idx, chip ->
                key(idx, chip) {
                    ToolChipPill(
                        chip = chip,
                        maxWidthDp = if (compact) 220 else 260,
                        onClick = { inspectingChip = chip },
                    )
                }
            }
        }
    } else {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .testTag("chat.liveTurn.toolBurst"),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            shownChips.forEachIndexed { idx, chip ->
                key(idx, chip) {
                    ToolChipPill(
                        chip = chip,
                        maxWidthDp = if (compact) 150 else 180,
                        onClick = { inspectingChip = chip },
                        modifier = Modifier.weight(1f, fill = false),
                    )
                }
            }
            if (overflow > 0) {
                Surface(
                    color = p.s1,
                    shape = RoundedCornerShape(8.dp),
                ) {
                    Text(
                        text = "+$overflow",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                        maxLines = 1,
                        softWrap = false,
                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 4.dp),
                    )
                }
            }
        }
    }
    inspectingChip?.let { fullChip ->
        ToolChipInspectDialog(
            store = store,
            fullChip = fullChip,
            onDismiss = { inspectingChip = null },
        )
    }
}

internal object StreamDripPacer {
    fun snapToCodePointBoundary(text: String, index: Int): Int {
        val clamped = index.coerceIn(0, text.length)
        if (clamped > 0 && clamped < text.length &&
            Character.isHighSurrogate(text[clamped - 1]) &&
            Character.isLowSurrogate(text[clamped])
        ) {
            return (clamped + 1).coerceAtMost(text.length)
        }
        return clamped
    }

    fun stepCount(backlog: Int, dtMs: Long, baseCharsPerSec: Double = 54.0): Int {
        if (backlog <= 0 || dtMs <= 0L) return 0
        return when {
            backlog > 96 -> maxOf(1, ceil(backlog * 0.25 * (dtMs / 16.67)).toInt())
            backlog > 28 -> maxOf(1, ceil(maxOf(baseCharsPerSec * 1.5, 90.0) * (dtMs / 1000.0)).toInt())
            else -> maxOf(1, (baseCharsPerSec * (dtMs / 1000.0)).toInt())
        }
    }

    fun advance(
        displayed: String,
        target: String,
        dtMs: Long,
        reducedMotion: Boolean,
        isStreaming: Boolean,
    ): String {
        if (!isStreaming || reducedMotion || target.length < displayed.length || !target.startsWith(displayed)) {
            return target
        }
        if (displayed.length == target.length) return target
        val step = stepCount(backlog = target.length - displayed.length, dtMs = dtMs)
        if (step <= 0) return displayed
        val nextLen = snapToCodePointBoundary(target, (displayed.length + step).coerceAtMost(target.length))
        return if (nextLen == target.length) target else target.take(nextLen)
    }
}

@Composable
private fun LiveProseTailDot(color: Color) {
    val dotTransition = rememberInfiniteTransition(label = "pebble_rise_dot")
    val dotAlphaState = dotTransition.animateFloat(
        initialValue = 0.32f,
        targetValue = 0.92f,
        animationSpec = infiniteRepeatable(
            animation = tween(durationMillis = 1200),
            repeatMode = RepeatMode.Reverse,
        ),
        label = "pebble_rise_dot_alpha",
    )
    Canvas(
        modifier = Modifier
            .size(6.dp)
            .testTag("chat.liveTurn.prose.streamingDot"),
    ) {
        drawCircle(
            color = color.copy(alpha = dotAlphaState.value),
            radius = size.minDimension / 2f,
        )
    }
}

private fun isLikelyAppend(candidate: String, previous: String): Boolean {
    val prevLen = previous.length
    val candLen = candidate.length
    if (candLen < prevLen) return false
    if (prevLen == 0) return true
    if (candLen == prevLen) return candidate.startsWith(previous)
    if (candidate[0] != previous[0] ||
        candidate[prevLen - 1] != previous[prevLen - 1] ||
        candidate[prevLen ushr 1] != previous[prevLen ushr 1]
    ) {
        return false
    }
    return true
}

internal data class StableMarkdownSplit(
    val prefix: String = "",
    val tail: String = "",
    val breakIndex: Int = -1,
)

internal class StableMarkdownSplitter {
    private var lastText: String = ""
    private var lastSplit: StableMarkdownSplit = StableMarkdownSplit()

    fun split(text: String): StableMarkdownSplit {
        if (text === lastText) return lastSplit
        val len = text.length
        if (len < 4) {
            val res = StableMarkdownSplit(prefix = "", tail = text, breakIndex = -1)
            lastText = text
            lastSplit = res
            return res
        }
        val prev = lastSplit
        val prevBreak = prev.breakIndex
        val prevPrefix = prev.prefix
        // Fast path: if the previous frozen prefix is unchanged (common streaming append),
        // inFence is guaranteed false at prevBreak + 2, so we only scan the active tail.
        val canResume = prevBreak > 0 &&
            prevPrefix.isNotEmpty() &&
            prevBreak + 2 < len &&
            text[prevBreak] == '\n' &&
            text[prevBreak + 1] == '\n' &&
            text.regionMatches(0, prevPrefix, 0, prevPrefix.length)

        var lastSafeBreak = if (canResume) prevBreak else -1
        var i = if (canResume) prevBreak + 2 else 0
        var inFence = false
        var fenceChar = '\u0000'
        var fenceLen = 0
        while (i < len) {
            var j = i
            var spaces = 0
            while (j < len && spaces < 3 && text[j] == ' ') {
                j++
                spaces++
            }
            if (j < len && (text[j] == '`' || text[j] == '~')) {
                val ch = text[j]
                var k = j
                while (k < len && text[k] == ch) k++
                val count = k - j
                if (!inFence && count >= 3) {
                    inFence = true
                    fenceChar = ch
                    fenceLen = count
                } else if (inFence && ch == fenceChar && count >= fenceLen) {
                    var m = k
                    while (m < len && (text[m] == ' ' || text[m] == '\t' || text[m] == '\r')) m++
                    if (m >= len || text[m] == '\n') {
                        inFence = false
                        fenceChar = '\u0000'
                        fenceLen = 0
                    }
                }
            }
            val nl = text.indexOf('\n', i)
            if (nl < 0) break
            if (!inFence && nl + 1 < len && text[nl + 1] == '\n') {
                lastSafeBreak = nl
            }
            i = nl + 1
        }
        val res = if (lastSafeBreak <= 0 || lastSafeBreak + 2 >= len) {
            StableMarkdownSplit(prefix = "", tail = text, breakIndex = -1)
        } else if (canResume && lastSafeBreak == prevBreak) {
            val tail = text.substring(lastSafeBreak + 2)
            if (tail.isBlank()) {
                StableMarkdownSplit(prefix = "", tail = text, breakIndex = -1)
            } else {
                // Reuse exact previous prefix String instance when no new paragraph break appeared.
                StableMarkdownSplit(prefix = prevPrefix, tail = tail, breakIndex = lastSafeBreak)
            }
        } else {
            val prefix = text.substring(0, lastSafeBreak)
            val tail = text.substring(lastSafeBreak + 2)
            if (prefix.isBlank() || tail.isBlank()) {
                StableMarkdownSplit(prefix = "", tail = text, breakIndex = -1)
            } else {
                StableMarkdownSplit(prefix = prefix, tail = tail, breakIndex = lastSafeBreak)
            }
        }
        lastText = text
        lastSplit = res
        return res
    }
}

internal fun splitStableMarkdownPrefix(text: String): Pair<String, String> {
    val len = text.length
    if (len < 4) return "" to text
    var lastSafeBreak = -1
    var inFence = false
    var fenceChar = '\u0000'
    var fenceLen = 0
    var i = 0
    while (i < len) {
        var j = i
        var spaces = 0
        while (j < len && spaces < 3 && text[j] == ' ') {
            j++
            spaces++
        }
        if (j < len && (text[j] == '`' || text[j] == '~')) {
            val ch = text[j]
            var k = j
            while (k < len && text[k] == ch) k++
            val count = k - j
            if (!inFence && count >= 3) {
                inFence = true
                fenceChar = ch
                fenceLen = count
            } else if (inFence && ch == fenceChar && count >= fenceLen) {
                var m = k
                while (m < len && (text[m] == ' ' || text[m] == '\t' || text[m] == '\r')) m++
                if (m >= len || text[m] == '\n') {
                    inFence = false
                    fenceChar = '\u0000'
                    fenceLen = 0
                }
            }
        }
        val nl = text.indexOf('\n', i)
        if (nl < 0) break
        if (!inFence && nl + 1 < len && text[nl + 1] == '\n') {
            lastSafeBreak = nl
        }
        i = nl + 1
    }
    if (lastSafeBreak <= 0) return "" to text
    val tailStart = lastSafeBreak + 2
    if (tailStart >= len) return "" to text
    val prefix = text.substring(0, lastSafeBreak)
    val tail = text.substring(tailStart)
    if (prefix.isBlank() || tail.isBlank()) return "" to text
    return prefix to tail
}

@Composable
private fun ProseTimelineBubble(
    text: String,
    isStreaming: Boolean,
    inSidebar: Boolean,
    compact: Boolean,
    expandLabel: String,
    collapseLabel: String,
    isExpanded: Boolean,
    onToggleExpanded: () -> Unit,
) {
    val p = LocalPalette.current
    val reducedMotion = LocalReduceMotion.current
    val density = LocalDensity.current
    val riseOffsetPx = remember(density) { with(density) { 2.5.dp.toPx() } }
    val latestText by rememberUpdatedState(text)
    var displayedText by remember { mutableStateOf(if (isStreaming && !reducedMotion) "" else text) }
    val riseProgress = remember { Animatable(if (reducedMotion || !isStreaming) 1f else 0f) }

    LaunchedEffect(isStreaming, reducedMotion) {
        if (reducedMotion || !isStreaming) {
            riseProgress.snapTo(1f)
        } else if (riseProgress.value < 1f) {
            riseProgress.animateTo(
                targetValue = 1f,
                animationSpec = tween(durationMillis = 170, easing = FastOutSlowInEasing),
            )
        }
    }

    LaunchedEffect(isStreaming, reducedMotion) {
        if (!isStreaming || reducedMotion) {
            displayedText = latestText
            return@LaunchedEffect
        }
        var lastTarget = latestText
        var displayedLen = displayedText.length
        if (lastTarget.length < displayedLen || !lastTarget.startsWith(displayedText)) {
            displayedText = lastTarget
            displayedLen = lastTarget.length
        }
        var lastFrameNanos = withFrameNanos { it }
        while (true) {
            val currentTarget = latestText
            if (currentTarget !== lastTarget) {
                val isAppend = isLikelyAppend(currentTarget, lastTarget)
                lastTarget = currentTarget
                if (!isAppend || currentTarget.length < displayedLen) {
                    displayedText = currentTarget
                    displayedLen = currentTarget.length
                    continue
                }
            }
            if (displayedLen >= lastTarget.length) {
                // Sleep with zero Choreographer wakeups until the next SSE chunk updates latestText.
                val nextTarget = snapshotFlow { latestText }.first { it !== lastTarget }
                val isAppend = isLikelyAppend(nextTarget, lastTarget)
                lastTarget = nextTarget
                if (!isAppend || nextTarget.length < displayedLen) {
                    displayedText = nextTarget
                    displayedLen = nextTarget.length
                    continue
                }
                lastFrameNanos = withFrameNanos { it }
            }
            val frameNanos = withFrameNanos { it }
            val dtMs = ((frameNanos - lastFrameNanos) / 1_000_000L).coerceIn(1L, 100L)
            lastFrameNanos = frameNanos
            val target = latestText
            if (target !== lastTarget) {
                val isAppend = isLikelyAppend(target, lastTarget)
                lastTarget = target
                if (!isAppend || target.length < displayedLen) {
                    displayedText = target
                    displayedLen = target.length
                    continue
                }
            }
            if (displayedLen >= target.length) continue
            val step = StreamDripPacer.stepCount(backlog = target.length - displayedLen, dtMs = dtMs)
            if (step <= 0) continue
            val nextLen = StreamDripPacer.snapToCodePointBoundary(target, (displayedLen + step).coerceAtMost(target.length))
            if (nextLen > displayedLen) {
                val charGain = nextLen - displayedLen
                displayedLen = nextLen
                displayedText = if (nextLen == target.length) target else target.substring(0, nextLen)
                if (StreamTelemetryProbe.isEnabled) {
                    StreamTelemetryProbe.recordFrame(
                        frameDeltaMs = dtMs.toDouble(),
                        liveChars = displayedLen,
                        liveCharGain = charGain,
                    )
                }
            }
        }
    }

    val renderText = if (isStreaming && !reducedMotion) displayedText else text
    if (renderText.isBlank()) return

    val isCollapsible = remember(renderText) { shouldCollapseMessage("assistant", renderText) }
    val collapsed = isCollapsible && !isExpanded
    val splitter = remember { StableMarkdownSplitter() }

    val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp
    val vPad = if (inSidebar) 9.dp else 10.dp
    Surface(
        color = p.card,
        shape = RoundedCornerShape(20.dp),
        modifier = Modifier
            .then(
                if (collapsed || reducedMotion) {
                    Modifier
                } else {
                    Modifier.animateContentSize(
                        animationSpec = tween(durationMillis = 220, easing = FastOutSlowInEasing),
                    )
                },
            )
            .graphicsLayer {
                if (reducedMotion) {
                    translationY = 0f
                    alpha = 1f
                } else {
                    translationY = (1f - riseProgress.value) * riseOffsetPx
                    alpha = riseProgress.value
                }
            }
            .testTag("chat.liveTurn.prose"),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val renderBody: @Composable () -> Unit = {
                val selectable = !collapsed
                if (isStreaming) {
                    val split = remember(renderText, splitter) {
                        splitter.split(renderText)
                    }
                    if (split.prefix.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            MarkdownText(text = split.prefix, useCache = true, selectable = selectable, isStreaming = false)
                            MarkdownText(text = split.tail, useCache = false, selectable = selectable, isStreaming = true)
                        }
                    } else {
                        MarkdownText(text = renderText, useCache = false, selectable = selectable, isStreaming = true)
                    }
                } else {
                    MarkdownText(text = renderText, useCache = true, selectable = selectable)
                }
            }
            if (isCollapsible) {
                CollapsibleBubbleBody(
                    expanded = isExpanded,
                    expandLabel = expandLabel,
                    collapseLabel = collapseLabel,
                    onToggle = onToggleExpanded,
                ) {
                    renderBody()
                }
            } else {
                renderBody()
            }
            if (isStreaming && !reducedMotion) {
                LiveProseTailDot(color = p.mute)
            }
        }
    }
}

@Composable
internal fun LiveTurnCard(
    store: PebbleStore,
    liveTurn: LiveTurn,
    inSidebar: Boolean,
    compact: Boolean = false,
    expandKey: String = liveTurn.turnId,
    botId: String = "",
    avatarIndex: Int = -1,
    avatar: String? = null,
    avatarColor: String? = null,
    subBot: Boolean = false,
    waiting: Boolean = false,
    showThinking: Boolean = ChatDetailVisibility.showThinking(store.resolvedUIMode),
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val reducedMotion = LocalReduceMotion.current
    val haptic = LocalHapticFeedback.current
    val staticTimeline = remember(
        liveTurn.turnId,
        liveTurn.segments,
        liveTurn.steps,
        liveTurn.tools,
        liveTurn.segmentSeq,
        liveTurn.interimKind,
        liveTurn.interimOrder,
        liveTurn.startedAt,
    ) {
        buildLiveTurnStaticTimeline(liveTurn)
    }
    val rawTimeline = remember(staticTimeline, liveTurn.interimText, liveTurn.text) {
        resolveLiveTurnTimeline(staticTimeline, liveTurn.interimText, liveTurn.text)
    }
    val displayTimeline = remember(rawTimeline, showThinking) {
        filterLiveTimelineItems(rawTimeline, showThinking = showThinking)
    }
    val resolvedExpandKey = expandKey.ifEmpty { liveTurn.turnId.ifEmpty { "live_$botId" } }
    val expanded = store.expandedReplyKeys[resolvedExpandKey] == true
    val canToggle = displayTimeline.isNotEmpty()
    val visibleTimeline = remember(displayTimeline, expanded) { visibleLiveTimelineItems(displayTimeline, expanded) }
    val steps = liveTurn.steps.orEmpty()
    val toolChips = remember(steps, liveTurn.tools) { aggregateToolChips(steps, liveTurn.tools) }
    val semanticSummary = remember(toolChips, store.langRevision) { formatToolSummary(toolChips, store::t) }
    val lastTool = liveTurn.lastTool.orEmpty()
    val compactLastTool = remember(lastTool) { if (lastTool.isNotEmpty()) compactToolLabel(lastTool) else "" }
    val activeKind = liveTurn.interimKind.orEmpty()
    val retry = liveTurn.retry?.takeIf { it.attempt > 0 }
    val pillLabel = remember(retry, semanticSummary, compactLastTool, showThinking, activeKind, store.langRevision) {
        when {
            retry != null -> {
                val reason = retry.reason?.trim().orEmpty()
                if (reason.isNotEmpty()) {
                    store.t("retryingWithReason", mapOf("attempt" to retry.attempt, "reason" to reason))
                } else {
                    store.t("retrying", mapOf("attempt" to retry.attempt))
                }
            }
            semanticSummary.isNotEmpty() -> semanticSummary
            compactLastTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to compactLastTool))
            showThinking && activeKind == "thought" -> store.t("thinking")
            else -> store.t("processing")
        }
    }
    val lastTimelineItem = visibleTimeline.lastOrNull()
    val lastTimelineItemKind = (lastTimelineItem as? LiveTimelineItem.Segment)?.kind
    val shimmerLabel = remember(showThinking, lastTimelineItemKind, compactLastTool, store.langRevision) {
        when {
            showThinking && lastTimelineItemKind == "thought" -> store.t("thinking")
            compactLastTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to compactLastTool))
            else -> store.t(if (showThinking) "thinking" else "processing")
        }
    }
    val mood = remember(lastTool, activeKind, waiting) { pebbleMoodFor(lastTool, activeKind, waiting) }
    val plan = liveTurn.plan?.takeIf { it.total > 0 }

    ChatBubbleRow(
        alignEnd = false,
        maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = false),
        maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar),
        lockWrappedWidth = false,
        modifier = modifier,
    ) {
        Column(
            modifier = Modifier.testTag("chat.liveTurn.card"),
            horizontalAlignment = Alignment.Start,
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val headerModifier = if (canToggle) {
                Modifier
                    .heightIn(min = 48.dp)
                    .clickable {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        store.expandedReplyKeys[resolvedExpandKey] = !expanded
                    }
                    .padding(vertical = 2.dp)
                    .testTag("chat.liveTurn.header")
            } else {
                Modifier
                    .padding(vertical = 2.dp)
                    .testTag("chat.liveTurn.header")
            }
            Row(
                modifier = headerModifier,
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (canToggle) {
                    val toggleDesc = remember(expanded, store.langRevision) {
                        store.t(if (expanded) "agentReplyCollapse" else "agentReplyExpand")
                    }
                    Icon(
                        painter = painterResource(if (expanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                        contentDescription = toggleDesc,
                        tint = p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                }
                if (botId.isNotEmpty()) {
                    BotAvatar(
                        id = botId,
                        size = 20.dp,
                        index = avatarIndex,
                        avatar = avatar,
                        color = avatarColor,
                        busy = subBot,
                        showBusyDot = false,
                        subBot = subBot,
                        mood = mood,
                    )
                } else {
                    LivePulseDot(color = p.busy, reducedMotion = reducedMotion)
                }
                Text(
                    text = pillLabel,
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                ElapsedTimerLabel(startedAt = liveTurn.startedAt, color = p.mute)
            }

            if (plan != null) {
                InterimPlanRow(store = store, plan = plan)
            }

            val expandLabel = remember(store.langRevision) { store.t("expand") }
            val collapseLabel = remember(store.langRevision) { store.t("collapse") }
            visibleTimeline.forEach { item ->
                key(resolvedExpandKey, item.id) {
                    when (item) {
                        is LiveTimelineItem.Segment -> {
                            if (item.kind == "thought") {
                                if (showThinking) {
                                    ThoughtTimelineBlock(store = store, text = item.text, expanded = expanded)
                                }
                            } else {
                                val proseExpandKey = remember(resolvedExpandKey, item.id) {
                                    liveProseBubbleExpandKey(resolvedExpandKey, item.id)
                                }
                                val isProseExpanded = store.expandedBubbleIds[proseExpandKey] == true
                                val toggleProseExpanded: () -> Unit = remember(store.expandedBubbleIds, proseExpandKey) {
                                    {
                                        if (store.expandedBubbleIds[proseExpandKey] == true) {
                                            store.expandedBubbleIds.remove(proseExpandKey)
                                        } else {
                                            store.expandedBubbleIds[proseExpandKey] = true
                                        }
                                    }
                                }
                                ProseTimelineBubble(
                                    text = item.text,
                                    isStreaming = item.isActive,
                                    inSidebar = inSidebar,
                                    compact = compact,
                                    expandLabel = expandLabel,
                                    collapseLabel = collapseLabel,
                                    isExpanded = isProseExpanded,
                                    onToggleExpanded = toggleProseExpanded,
                                )
                            }
                        }
                        is LiveTimelineItem.ToolBurst -> {
                            ToolBurstRow(store = store, chips = item.chips, expanded = expanded, compact = compact)
                        }
                    }
                }
            }

            val tailHasActiveProse = (lastTimelineItem as? LiveTimelineItem.Segment)
                ?.let { it.kind != "thought" && it.isActive } == true
            if ((visibleTimeline.isNotEmpty() || plan != null) && !tailHasActiveProse) {
                InterimShimmerFooter(
                    text = shimmerLabel,
                    color = p.mute,
                    reducedMotion = reducedMotion,
                )
            }
        }
    }
}
