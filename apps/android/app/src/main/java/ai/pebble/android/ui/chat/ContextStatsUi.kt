package ai.pebble.android.ui.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.ContextFillLevel
import ai.pebble.android.data.ContextFillState
import ai.pebble.android.data.ContextRotationRecord
import ai.pebble.android.data.ContextThermalInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.effectiveNewContextTokens
import ai.pebble.android.data.effectiveSavedTokens
import ai.pebble.android.data.formatCacheDurationSec
import ai.pebble.android.data.formatCacheTargetLabel
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.data.formatPercent
import ai.pebble.android.data.localizedRotationReason
import ai.pebble.android.ui.theme.ContextThermalPill
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.TagPill
import java.util.Locale

fun formatContextFillText(fill: ContextFillState): String =
    "${formatCompactTokens(fill.usedTokens)} / ${formatCompactTokens(fill.windowTokens)} \u00b7 ${fill.pct}%"

internal fun contextFillBarColor(level: ContextFillLevel, p: PebblePalette): Color = when (level) {
    ContextFillLevel.HIGH -> p.danger
    ContextFillLevel.WARN -> p.busy
    ContextFillLevel.NORMAL -> p.text2
}

internal fun contextFillInkColor(level: ContextFillLevel, p: PebblePalette): Color = when (level) {
    ContextFillLevel.HIGH -> p.pinkInk
    ContextFillLevel.WARN -> p.busyInk
    ContextFillLevel.NORMAL -> p.text2
}

internal fun contextFillPillBg(level: ContextFillLevel, p: PebblePalette): Color = when (level) {
    ContextFillLevel.HIGH -> p.pink
    ContextFillLevel.WARN -> p.busy.copy(alpha = if (p.dark) 0.20f else 0.14f)
    ContextFillLevel.NORMAL -> p.s1
}

@Composable
fun ContextFillBar(
    fill: ContextFillState,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    LinearProgressIndicator(
        progress = { fill.fillRatio },
        modifier = modifier
            .fillMaxWidth()
            .height(4.dp)
            .clip(CircleShape),
        color = contextFillBarColor(fill.level, p),
        trackColor = p.s2,
        strokeCap = StrokeCap.Round,
        gapSize = 0.dp,
        drawStopIndicator = {},
    )
}

@Composable
fun ContextFillPill(
    fill: ContextFillState,
    thermalHot: Boolean? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val bg = contextFillPillBg(fill.level, p)
    val fg = contextFillInkColor(fill.level, p)
    Surface(
        modifier = modifier,
        color = bg,
        shape = CircleShape,
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 7.dp, vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp),
        ) {
            if (thermalHot != null) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(if (thermalHot) p.sageInk else p.mute),
                )
            }
            Text(
                text = formatContextFillText(fill),
                color = fg,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
                fontFamily = MonoFont,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
fun ContextUsageDetailBlock(
    store: PebbleStore,
    fill: ContextFillState,
    thermal: ContextThermalInfo?,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val valueColor = when (fill.level) {
        ContextFillLevel.NORMAL -> p.text
        else -> contextFillInkColor(fill.level, p)
    }
    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = store.t("ctxUsageLabel"),
                color = p.text2,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = formatContextFillText(fill),
                color = valueColor,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
                fontFamily = MonoFont,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        ContextFillBar(fill = fill)
        if (thermal != null) {
            val ttlLabel = formatCacheDurationSec(thermal.ttlSec)
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (ttlLabel.isNotEmpty()) {
                    Text(
                        text = store.t("ctxWaterlineTtl", mapOf("ttl" to ttlLabel)),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.weight(1f),
                    )
                } else {
                    Spacer(Modifier.weight(1f))
                }
                StatusIndicator(
                    text = store.t(if (thermal.isHot) "ctxThermalHot" else "ctxThermalCold"),
                    color = if (thermal.isHot) p.sageInk else p.mute,
                )
            }
        }
    }
}

internal data class RotationSummary(
    val headline: String,
    val deltaText: String,
    val savedTokens: Int,
    val isAutoCompact: Boolean,
)

internal fun formatRotationSummary(
    t: (String) -> String,
    rec: ContextRotationRecord?,
    fallbackBody: String = "",
): RotationSummary {
    if (rec == null) {
        return RotationSummary(
            headline = fallbackBody.ifBlank { t("ctxRotCleanStart") },
            deltaText = "",
            savedTokens = 0,
            isAutoCompact = false,
        )
    }
    val isAutoCompact = rec.reason.trim().lowercase(Locale.US) == "auto_compact"
    val nextTok = if (isAutoCompact) {
        rec.actualFirstTurnContextTokens
    } else {
        rec.effectiveNewContextTokens()
    }
    val saved = rec.effectiveSavedTokens()
    val isEstimated = !isAutoCompact && rec.actualFirstTurnContextTokens <= 0 && rec.estSeedTokens > 0
    val prefix = t(if (isAutoCompact) "ctxRotAutoCompacted" else "ctxRotCleanStart")
    val nextStr = if (nextTok > 0) {
        (if (isEstimated) "~" else "") + formatCompactTokens(nextTok)
    } else {
        ""
    }
    val delta = when {
        rec.prevContextTokens > 0 && nextStr.isNotEmpty() ->
            "${formatCompactTokens(rec.prevContextTokens)} \u2192 $nextStr"
        rec.prevContextTokens > 0 -> formatCompactTokens(rec.prevContextTokens)
        nextStr.isNotEmpty() -> nextStr
        else -> ""
    }
    val headline = if (delta.isNotEmpty()) "$prefix \u00b7 $delta" else prefix
    return RotationSummary(
        headline = headline,
        deltaText = delta,
        savedTokens = saved,
        isAutoCompact = isAutoCompact,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ContextRotationDivider(
    store: PebbleStore,
    msg: ChatMessage,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    var expanded by remember(msg.id) { mutableStateOf(false) }
    val rec = msg.rotation
    val summary = remember(rec, msg.body, store.langRevision) {
        formatRotationSummary(store::t, rec, msg.body)
    }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(vertical = 4.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            HorizontalDivider(
                modifier = Modifier.weight(1f),
                thickness = 0.5.dp,
                color = p.s2,
            )
            Surface(
                color = p.s1,
                shape = CircleShape,
                modifier = Modifier
                    .clip(CircleShape)
                    .clickable(enabled = rec != null || msg.body.isNotBlank()) { expanded = !expanded },
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Text(
                        text = summary.headline,
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.widthIn(max = 220.dp),
                    )
                    if (summary.savedTokens > 0) {
                        Surface(
                            color = p.sage,
                            shape = CircleShape,
                        ) {
                            Text(
                                text = "-${formatCompactTokens(summary.savedTokens)}",
                                color = p.sageInk,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp),
                            )
                        }
                    }
                    if (rec != null || msg.body.isNotBlank()) {
                        Icon(
                            painter = painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(14.dp),
                        )
                    }
                }
            }
            HorizontalDivider(
                modifier = Modifier.weight(1f),
                thickness = 0.5.dp,
                color = p.s2,
            )
        }

        AnimatedVisibility(visible = expanded && (rec != null || msg.body.isNotBlank())) {
            Surface(
                color = p.card,
                shape = PebbleDimens.rowShape,
                modifier = Modifier
                    .fillMaxWidth()
                    .widthIn(max = 560.dp),
            ) {
                Column(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (rec != null) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                            itemVerticalAlignment = Alignment.CenterVertically,
                        ) {
                            TagPill(
                                text = localizedRotationReason(store::t, rec.reason),
                                bg = p.s1,
                                fg = p.text2,
                            )
                            if (summary.savedTokens > 0) {
                                TagPill(
                                    text = "-${formatCompactTokens(summary.savedTokens)}",
                                    bg = p.sage,
                                    fg = p.sageInk,
                                )
                            }
                        }

                        if (summary.deltaText.isNotEmpty()) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = store.t("ctxRotContextLabel"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    text = summary.deltaText,
                                    color = p.text,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                    fontWeight = FontWeight.Medium,
                                )
                            }
                        }

                        val target = formatCacheTargetLabel(rec.provider, rec.model)
                        if (target != "\u2014") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = store.t("statModel"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    text = target,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }

                        if (!summary.isAutoCompact) {
                            val detailItems = buildList {
                                val idle = formatCacheDurationSec(rec.idleSec)
                                val ttl = formatCacheDurationSec(rec.effectiveTtlSec)
                                if (idle.isNotEmpty() || ttl.isNotEmpty()) {
                                    add(
                                        store.t(
                                            "ctxRotIdleVsTtl",
                                            mapOf(
                                                "idle" to idle.ifEmpty { "0s" },
                                                "ttl" to ttl.ifEmpty { "\u2014" },
                                            ),
                                        ),
                                    )
                                }
                                if (rec.hitProb > 0.0 || rec.idleSec > 0) {
                                    add(
                                        store.t(
                                            "ctxRotHitProb",
                                            mapOf("pct" to formatPercent(rec.hitProb)),
                                        ),
                                    )
                                }
                                if (rec.seedMessages > 0 || rec.seedChars > 0) {
                                    add(
                                        store.t(
                                            "ctxRotSeedSummary",
                                            mapOf(
                                                "msgs" to rec.seedMessages,
                                                "chars" to formatCompactTokens(rec.seedChars),
                                            ),
                                        ),
                                    )
                                }
                                if (rec.memorySnapshotChars > 0) {
                                    add(
                                        store.t(
                                            "ctxRotMemoryChars",
                                            mapOf("chars" to formatCompactTokens(rec.memorySnapshotChars)),
                                        ),
                                    )
                                }
                            }

                            if (detailItems.isNotEmpty()) {
                                Text(
                                    text = detailItems.joinToString(" \u00b7 "),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        }
                    } else if (msg.body.isNotBlank()) {
                        Text(
                            text = msg.body,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
            }
        }
    }
}
