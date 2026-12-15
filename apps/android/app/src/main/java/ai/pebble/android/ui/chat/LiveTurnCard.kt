package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.LinearEasing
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
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnPlan
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.aggregateToolChips
import ai.pebble.android.data.formatClockTime
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatToolSummary
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.pebbleMoodFor
import ai.pebble.android.ui.theme.scaledIconDp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.sin

internal const val VAPORIZE_DURATION_MS = 600
internal const val VAPORIZE_SWAP_AT = 0.90f
internal const val VAPORIZE_BREATH_MS = 90L
internal const val SETTLE_REVEAL_MS = 440
internal const val SETTLE_STAGGER_MS = 85L
private val SettleEasing = CubicBezierEasing(0.22f, 1f, 0.36f, 1f)

internal data class DepartingInterimSnapshot(
    val key: String,
    val kind: String,
    val text: String,
    val plan: LiveTurnPlan?,
    val shimmer: String,
    val sessionId: String? = null,
    val turn: Int? = null,
    val startedAt: Long = 0L,
)

private data class DisplayedInterimState(
    val seq: Long,
    val kind: String,
    val text: String,
    val plan: LiveTurnPlan?,
)

private data class DustParticleSpec(
    val nx: Float,
    val ny: Float,
    val vx: Float,
    val vy: Float,
    val curlFreq: Float,
    val curlAmp: Float,
    val curlPhase: Float,
    val sizePx: Float,
    val delay: Float,
    val life: Float,
    val alpha0: Float,
    val isTextMote: Boolean,
)

private class SplitMix64(private var state: Long) {
    fun nextLong(): Long {
        state += -7046029254386353131L
        var z = state
        z = (z xor (z ushr 30)) * -4658895280553007687L
        z = (z xor (z ushr 27)) * -7723592293110705685L
        return z xor (z ushr 31)
    }

    fun nextUnit(): Float {
        val bits = (nextLong() ushr 40).toInt() and 0xFFFFFF
        return bits / 16777215f
    }
}

private fun buildBubbleDustParticles(seed: Long, count: Int = 200): List<DustParticleSpec> {
    val rng = SplitMix64(if (seed == 0L) 0x517cc1b727220a95L else seed)
    return List(count) { idx ->
        val lineSlot = (idx % 3).toFloat()
        val nx = 0.03f + rng.nextUnit() * 0.92f
        val ny = 0.18f + lineSlot * 0.25f + (rng.nextUnit() - 0.5f) * 0.14f
        val delay = (nx * 0.36f + (rng.nextUnit() - 0.5f) * 0.11f + ny * 0.04f).coerceIn(0f, 0.46f)
        val speed = 42f + rng.nextUnit() * 68f
        val angle = -0.30f - rng.nextUnit() * 0.70f
        DustParticleSpec(
            nx = nx,
            ny = ny,
            vx = (cos(angle.toDouble()) * speed + (rng.nextUnit() - 0.3f) * 16f).toFloat(),
            vy = (sin(angle.toDouble()) * speed - 8f - rng.nextUnit() * 22f).toFloat(),
            curlFreq = 2.2f + rng.nextUnit() * 4.0f,
            curlAmp = 3.5f + rng.nextUnit() * 8.0f,
            curlPhase = (rng.nextUnit() * PI * 2.0).toFloat(),
            sizePx = 3.2f + rng.nextUnit() * 2.6f,
            delay = delay,
            life = 0.45f + rng.nextUnit() * 0.24f,
            alpha0 = 0.68f + rng.nextUnit() * 0.26f,
            isTextMote = true,
        )
    }
}

@Composable
private fun ElapsedTimerLabel(
    startedAt: Long,
    color: Color,
) {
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
        val elapsedText = formatDurationMs(elapsed.toDouble())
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
private fun SettleRevealBox(
    revealToken: Int,
    delayMs: Long,
    reducedMotion: Boolean,
    content: @Composable () -> Unit,
) {
    val density = LocalDensity.current
    val shiftPx = with(density) { 6.dp.toPx() }
    val progress = remember(revealToken) { Animatable(if (reducedMotion || revealToken <= 0) 1f else 0f) }

    LaunchedEffect(revealToken, reducedMotion) {
        if (reducedMotion || revealToken <= 0) {
            progress.snapTo(1f)
            return@LaunchedEffect
        }
        progress.snapTo(0f)
        if (delayMs > 0L) delay(delayMs)
        progress.animateTo(
            targetValue = 1f,
            animationSpec = tween(durationMillis = SETTLE_REVEAL_MS, easing = SettleEasing),
        )
    }

    Box(
        modifier = Modifier.graphicsLayer {
            val v = progress.value
            alpha = v
            translationY = (1f - v) * shiftPx
        },
    ) {
        content()
    }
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
            text = store.t(
                "planProgress",
                mapOf("done" to plan.done, "total" to plan.total),
            ),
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
private fun InterimBubbleBody(
    store: PebbleStore,
    kind: String,
    text: String,
    plan: LiveTurnPlan?,
    shimmer: String,
    inSidebar: Boolean,
    reducedMotion: Boolean,
    compact: Boolean = false,
    revealToken: Int = 0,
) {
    val p = LocalPalette.current
    val cleanText = text.trim()
    val isProse = kind == "prose" && cleanText.isNotEmpty()

    if (isProse) {
        val radius = if (inSidebar) 16.dp else 20.dp
        val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp
        val vPad = if (inSidebar) 9.dp else 10.dp
        val fill = if (inSidebar) p.s1 else p.card

        SettleRevealBox(revealToken = revealToken, delayMs = 0L, reducedMotion = reducedMotion) {
            Surface(
                color = fill,
                shape = RoundedCornerShape(radius),
            ) {
                Column(
                    modifier = Modifier.padding(horizontal = hPad, vertical = vPad),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (plan != null && plan.total > 0) {
                        InterimPlanRow(store = store, plan = plan)
                    }
                    MarkdownText(text = cleanText, useCache = false)
                    InterimShimmerFooter(text = shimmer, color = p.mute, reducedMotion = reducedMotion)
                }
            }
        }
    } else {
        val lines = remember(cleanText) {
            if (cleanText.isEmpty()) {
                emptyList()
            } else {
                cleanText.split('\n').map { it.trim() }.filter { it.isNotEmpty() }.take(3)
            }
        }
        val baseOffset = if (plan != null && plan.total > 0) 1 else 0
        Column(
            modifier = Modifier.padding(vertical = 2.dp),
            verticalArrangement = Arrangement.spacedBy(5.dp),
        ) {
            if (plan != null && plan.total > 0) {
                SettleRevealBox(revealToken = revealToken, delayMs = 0L, reducedMotion = reducedMotion) {
                    InterimPlanRow(store = store, plan = plan)
                }
            }
            lines.forEachIndexed { idx, line ->
                SettleRevealBox(
                    revealToken = revealToken,
                    delayMs = (idx + baseOffset) * SETTLE_STAGGER_MS,
                    reducedMotion = reducedMotion,
                ) {
                    Text(
                        text = line,
                        color = p.text2,
                        fontSize = PebbleFont.body,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            SettleRevealBox(
                revealToken = revealToken,
                delayMs = (lines.size + baseOffset) * SETTLE_STAGGER_MS,
                reducedMotion = reducedMotion,
            ) {
                InterimShimmerFooter(text = shimmer, color = p.mute, reducedMotion = reducedMotion)
            }
        }
    }
}

@Composable
private fun VaporizingInterimBubble(
    vaporizeToken: Int,
    reducedMotion: Boolean,
    onSwap: () -> Unit,
    onFinish: () -> Unit,
    content: @Composable () -> Unit,
) {
    val p = LocalPalette.current
    val progress = remember { Animatable(0f) }
    var active by remember { mutableStateOf(false) }
    var inBreath by remember { mutableStateOf(false) }
    var particles by remember { mutableStateOf<List<DustParticleSpec>>(emptyList()) }

    LaunchedEffect(vaporizeToken) {
        if (vaporizeToken <= 0) return@LaunchedEffect
        active = true
        inBreath = false
        progress.snapTo(0f)
        if (reducedMotion) {
            progress.animateTo(1f, animationSpec = tween(durationMillis = 160, easing = LinearEasing))
            onSwap()
            active = false
            progress.snapTo(0f)
            onFinish()
            return@LaunchedEffect
        }
        particles = buildBubbleDustParticles(vaporizeToken.toLong() * -7046029254386353131L)
        val swapJob = launch {
            delay((VAPORIZE_DURATION_MS * VAPORIZE_SWAP_AT).toLong())
            inBreath = true
            delay(VAPORIZE_BREATH_MS)
            inBreath = false
            onSwap()
        }
        progress.animateTo(1f, animationSpec = tween(durationMillis = VAPORIZE_DURATION_MS, easing = LinearEasing))
        swapJob.join()
        active = false
        inBreath = false
        progress.snapTo(0f)
        onFinish()
    }

    Box {
        Box(
            modifier = if (!active) {
                Modifier
            } else if (inBreath) {
                Modifier.graphicsLayer { alpha = 0f }
            } else if (reducedMotion) {
                Modifier.graphicsLayer { alpha = (1f - progress.value).coerceIn(0f, 1f) }
            } else {
                Modifier
                    .graphicsLayer {
                        compositingStrategy = CompositingStrategy.Offscreen
                        alpha = if (progress.value < 0.48f) 1f else 0f
                    }
                    .drawWithContent {
                        drawContent()
                        val pr = progress.value
                        if (pr < 0.48f) {
                            val front = ((pr / 0.44f) * 1.18f).coerceIn(0f, 1.18f)
                            val clearStop = (front - 0.20f).coerceIn(0f, 1f)
                            val solidStop = front.coerceIn(clearStop, 1f)
                            drawRect(
                                brush = Brush.horizontalGradient(
                                    colorStops = arrayOf(
                                        0f to Color.Transparent,
                                        clearStop to Color.Transparent,
                                        solidStop to Color.Black,
                                        1f to Color.Black,
                                    ),
                                ),
                                blendMode = BlendMode.DstIn,
                            )
                        }
                    }
            },
        ) {
            content()
        }

        if (active && !inBreath && !reducedMotion) {
            val textColor = p.dustMoteText
            Canvas(modifier = Modifier.matchParentSize()) {
                val pr = progress.value
                val w = size.width
                val h = size.height
                if (w <= 4f || h <= 4f) return@Canvas
                for (pt in particles) {
                    val local = (pr - pt.delay) / pt.life
                    if (local <= 0f || local >= 1f) continue
                    val ease = 1f - (1f - local).pow(2)
                    val swirl = sin((local * pt.curlFreq + pt.curlPhase).toDouble()).toFloat() * pt.curlAmp * local
                    val x = pt.nx * w + pt.vx * ease + swirl * 0.5f
                    val y = pt.ny * h + pt.vy * ease + swirl * 0.35f
                    val alpha = (pt.alpha0 * (1f - local * local)).coerceIn(0f, 1f)
                    val sz = pt.sizePx * (1f - local * 0.4f)
                    drawRect(
                        color = textColor.copy(alpha = alpha),
                        topLeft = Offset(x, y),
                        size = Size(sz, sz),
                    )
                }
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
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val reducedMotion = LocalReduceMotion.current
    val resolvedKey = expandKey.ifEmpty { "live_default" }
    val expanded = store.expandedReplyKeys[resolvedKey] == true

    var displayed by remember(resolvedKey) {
        mutableStateOf(
            DisplayedInterimState(
                seq = liveTurn.segmentSeq,
                kind = liveTurn.interimKind.orEmpty(),
                text = liveTurn.interimText.orEmpty().trim(),
                plan = liveTurn.plan,
            )
        )
    }
    var vaporizeToken by remember(resolvedKey) { mutableIntStateOf(0) }
    var revealToken by remember(resolvedKey) { mutableIntStateOf(1) }
    var isVaporizing by remember(resolvedKey) { mutableStateOf(false) }

    val incomingInterim = DisplayedInterimState(
        seq = liveTurn.segmentSeq,
        kind = liveTurn.interimKind.orEmpty(),
        text = liveTurn.interimText.orEmpty().trim(),
        plan = liveTurn.plan,
    )

    LaunchedEffect(incomingInterim) {
        if (isVaporizing) return@LaunchedEffect
        if (incomingInterim.seq > displayed.seq && displayed.text.isNotEmpty()) {
            isVaporizing = true
            vaporizeToken += 1
        } else if (incomingInterim != displayed) {
            displayed = incomingInterim
        }
    }

    val steps = liveTurn.steps.orEmpty()
    val toolChips = remember(steps, liveTurn.tools) {
        aggregateToolChips(steps, liveTurn.tools)
    }
    val semanticSummary = formatToolSummary(toolChips, store::t)
    val lastTool = liveTurn.lastTool.orEmpty()
    val pillLabel = when {
        semanticSummary.isNotEmpty() -> semanticSummary
        lastTool.isNotEmpty() -> store.t("callingTool", mapOf("tool" to lastTool))
        else -> store.t("processing")
    }
    val shimmerLabel = if (lastTool.isNotEmpty()) {
        store.t("callingTool", mapOf("tool" to lastTool))
    } else {
        store.t("thinking")
    }
    val mood = pebbleMoodFor(lastTool, displayed.kind.ifEmpty { liveTurn.interimKind.orEmpty() }, waiting)

    val drawerSegments: List<LiveTurnSegment> = remember(
        liveTurn.segments,
        liveTurn.interimText,
        liveTurn.interimKind,
        liveTurn.segmentSeq,
        liveTurn.startedAt,
    ) {
        val list = liveTurn.segments.orEmpty().toMutableList()
        val active = liveTurn.interimText.orEmpty().trim()
        val kind = liveTurn.interimKind.orEmpty()
        if (active.isNotEmpty() && kind.isNotEmpty() && list.lastOrNull()?.text != active) {
            list.add(
                LiveTurnSegment(
                    seq = maxOf(liveTurn.segmentSeq, (list.lastOrNull()?.seq ?: 0L) + 1L),
                    kind = kind,
                    text = active,
                    createdAt = liveTurn.startedAt,
                )
            )
        }
        list
    }

    val showInterim = displayed.text.isNotEmpty() || (displayed.plan?.total ?: 0) > 0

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
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val haptic = LocalHapticFeedback.current
            Row(
                modifier = Modifier
                    .heightIn(min = 36.dp)
                    .clickable {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        store.expandedReplyKeys[resolvedKey] = !expanded
                    }
                    .padding(vertical = 4.dp)
                    .testTag("chat.liveTurn.toggle"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Icon(
                    painter = painterResource(if (expanded) PebbleIcons.ExpandMore else PebbleIcons.ChevronRight),
                    contentDescription = store.t(if (expanded) "agentReplyCollapse" else "agentReplyExpand"),
                    tint = p.mute,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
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

            AnimatedVisibility(visible = expanded) {
                val text = liveTurn.text.orEmpty().trim()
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
                        if (toolChips.isNotEmpty()) {
                            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                toolChips.forEach { chip ->
                                    Text(
                                        text = chip,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        fontFamily = MonoFont,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                        if (drawerSegments.isNotEmpty()) {
                            Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                                drawerSegments.forEach { seg ->
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.Top,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        if (seg.createdAt > 0L) {
                                            val ts = formatClockTime(Instant.ofEpochMilli(seg.createdAt).toString())
                                            if (ts.isNotEmpty()) {
                                                Text(
                                                    text = ts,
                                                    color = p.mute,
                                                    fontSize = PebbleFont.caption,
                                                    fontFamily = MonoFont,
                                                )
                                            }
                                        }
                                        val tag = if (seg.kind == "thought") {
                                            store.t("worklogThoughtTag")
                                        } else {
                                            store.t("worklogProseTag")
                                        }
                                        Text(
                                            text = "$tag \u00b7 ${seg.text}",
                                            color = p.text2,
                                            fontSize = PebbleFont.caption,
                                            modifier = Modifier.weight(1f),
                                        )
                                    }
                                }
                            }
                        } else if (text.isNotEmpty()) {
                            MarkdownText(text = text, useCache = false)
                        } else if (toolChips.isEmpty()) {
                            Text(
                                text = store.t("processing"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
            }

            if (showInterim) {
                VaporizingInterimBubble(
                    vaporizeToken = vaporizeToken,
                    reducedMotion = reducedMotion,
                    onSwap = {
                        displayed = DisplayedInterimState(
                            seq = liveTurn.segmentSeq,
                            kind = liveTurn.interimKind.orEmpty(),
                            text = liveTurn.interimText.orEmpty().trim(),
                            plan = liveTurn.plan,
                        )
                        revealToken += 1
                    },
                    onFinish = {
                        isVaporizing = false
                        val latest = DisplayedInterimState(
                            seq = liveTurn.segmentSeq,
                            kind = liveTurn.interimKind.orEmpty(),
                            text = liveTurn.interimText.orEmpty().trim(),
                            plan = liveTurn.plan,
                        )
                        if (latest != displayed) {
                            displayed = latest
                        }
                    },
                ) {
                    InterimBubbleBody(
                        store = store,
                        kind = displayed.kind,
                        text = displayed.text,
                        plan = displayed.plan,
                        shimmer = shimmerLabel,
                        inSidebar = inSidebar,
                        reducedMotion = reducedMotion,
                        compact = compact,
                        revealToken = revealToken,
                    )
                }
            }
        }
    }
}

@Composable
internal fun DepartingInterimVapor(
    store: PebbleStore,
    snapshot: DepartingInterimSnapshot,
    inSidebar: Boolean,
    compact: Boolean = false,
    onSwap: () -> Unit,
    onDone: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val reducedMotion = LocalReduceMotion.current
    var token by remember(snapshot.key) { mutableIntStateOf(0) }
    LaunchedEffect(snapshot.key) {
        token = 1
    }

    ChatBubbleRow(
        alignEnd = false,
        maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = false),
        maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar),
        lockWrappedWidth = false,
        modifier = modifier,
    ) {
        VaporizingInterimBubble(
            vaporizeToken = token,
            reducedMotion = reducedMotion,
            onSwap = onSwap,
            onFinish = onDone,
        ) {
            InterimBubbleBody(
                store = store,
                kind = snapshot.kind,
                text = snapshot.text,
                plan = snapshot.plan,
                shimmer = snapshot.shimmer,
                inSidebar = inSidebar,
                reducedMotion = reducedMotion,
                compact = compact,
            )
        }
    }
}
