package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HarnessCacheEval
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.data.formatPercent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import java.util.Locale

private val evalWindowChoices = listOf(
    7 to "harnessEvalDays7",
    30 to "harnessEvalDays30",
    90 to "harnessEvalDays90",
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HarnessEvalCard(
    store: PebbleStore,
    harnesses: List<HarnessInfo>,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var selectedDays by remember { mutableIntStateOf(30) }
    var loading by remember { mutableStateOf(false) }

    val stats = store.contextStats
    val evals = stats?.harnessEvaluations.orEmpty()
    val displayDays = (stats?.days ?: selectedDays).coerceAtLeast(1)
    val platTokens = stats?.platformPromptEstTokens ?: 0
    val platChars = stats?.platformPromptChars ?: 0

    val harnessLabels = remember(harnesses) {
        buildMap {
            harnesses.forEach { h ->
                put(h.id.trim().lowercase(Locale.US), h.title.ifEmpty { h.id })
            }
        }
    }

    fun selectWindow(days: Int) {
        if (days == selectedDays && stats?.days == days) return
        selectedDays = days
        if (!store.isConnected) return
        loading = true
        scope.launch {
            try {
                store.loadContextStats(days = days)
            } catch (e: Throwable) {
                onError(errText(e, store.t("opFailed")))
            } finally {
                loading = false
            }
        }
    }

    SectionHeader(title = store.t("harnessEvalTitle"))

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = store.t("harnessEvalDesc", mapOf("days" to displayDays)),
                    fontSize = PebbleFont.caption,
                    color = p.mute,
                    lineHeight = PebbleFont.caption * 1.4f,
                )
                if (platTokens > 0) {
                    Text(
                        text = store.t(
                            "harnessEvalPlatformBase",
                            mapOf(
                                "tokens" to formatCompactTokens(platTokens),
                                "chars" to "$platChars",
                            ),
                        ),
                        fontSize = PebbleFont.caption,
                        color = p.text2,
                        lineHeight = PebbleFont.caption * 1.35f,
                    )
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                evalWindowChoices.forEach { (days, key) ->
                    val selected = selectedDays == days
                    FilterChip(
                        selected = selected,
                        onClick = { selectWindow(days) },
                        enabled = !loading || !selected,
                        label = {
                            Text(
                                text = store.t(key),
                                fontSize = PebbleFont.caption,
                            )
                        },
                        colors = FilterChipDefaults.filterChipColors(
                            selectedContainerColor = p.accent,
                            selectedLabelColor = p.onAccent,
                            containerColor = p.s1,
                            labelColor = p.text2,
                        ),
                        border = null,
                    )
                }
            }

            if (evals.isEmpty()) {
                Text(
                    text = if (loading && stats == null) store.t("loading") else store.t("harnessEvalEmpty"),
                    fontSize = PebbleFont.secondary,
                    color = p.mute,
                )
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    evals.forEach { ev ->
                        val label = harnessLabels[ev.harness.lowercase(Locale.US)] ?: ev.harness
                        HarnessEvalRow(store = store, ev = ev, label = label)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HarnessEvalRow(
    store: PebbleStore,
    ev: HarnessCacheEval,
    label: String,
) {
    val p = LocalPalette.current

    val badgePair: Triple<Color, Color, String> = when (ev.overallHealth) {
        "good" -> Triple(p.sage, p.sageInk, "harnessEvalHealthGood")
        "warn" -> Triple(p.card, p.busyInk, "harnessEvalHealthWarn")
        "critical" -> Triple(p.pink, p.pinkInk, "harnessEvalHealthCritical")
        else -> Triple(p.card, p.mute, "harnessEvalHealthNoData")
    }
    val startupPair: Pair<Color, String> = when (ev.startupHealth) {
        "good" -> p.sageInk to "harnessEvalStartupGood"
        "heavy" -> p.busyInk to "harnessEvalStartupHeavy"
        "critical" -> p.danger to "harnessEvalStartupCritical"
        else -> p.mute to "harnessEvalHealthNoData"
    }
    val cachePair: Pair<Color, String> = when (ev.cacheHealth) {
        "good" -> p.sageInk to "harnessEvalCacheGood"
        "low" -> p.busyInk to "harnessEvalCacheLow"
        "critical" -> p.danger to "harnessEvalCacheCritical"
        else -> p.mute to "harnessEvalHealthNoData"
    }

    val hasStartup = ev.firstTurnCount > 0 && ev.avgFirstTurnTokens > 0
    val hasWarm = ev.warmTurnCount > 0
    val hasPassive = ev.passiveEvalCount > 0
    val effectiveRate: Double? = when {
        hasWarm -> ev.avgCacheHitRate
        hasPassive -> ev.passiveHitRate
        else -> null
    }
    val clampedFraction = effectiveRate?.coerceIn(0.0, 1.0)?.toFloat()
    val showHeavyHint = ev.startupHealth == "heavy" || ev.startupHealth == "critical"
    val showLowCacheHint = ev.cacheHealth == "low" || ev.cacheHealth == "critical"

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                modifier = Modifier.weight(1f),
            ) {
                Text(
                    text = label,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    color = p.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (!label.equals(ev.harness, ignoreCase = true)) {
                    Text(
                        text = ev.harness,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                        color = p.mute,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            TagPill(
                text = store.t(badgePair.third),
                bg = badgePair.first,
                fg = badgePair.second,
            )
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(
                modifier = Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(10.dp))
                    .background(p.card)
                    .padding(horizontal = 10.dp, vertical = 9.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("harnessEvalStartupLabel"),
                        fontSize = PebbleFont.caption,
                        color = p.mute,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = store.t(startupPair.second),
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                        color = startupPair.first,
                        maxLines = 1,
                    )
                }
                Text(
                    text = if (hasStartup) formatCompactTokens(ev.avgFirstTurnTokens) else "\u2014",
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.Bold,
                    fontFamily = MonoFont,
                    color = p.text,
                    maxLines = 1,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    if (ev.firstTurnCount > 0) {
                        Text(
                            text = store.t("harnessEvalColdTurns", mapOf("n" to ev.firstTurnCount)),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                    if (ev.p90FirstTurnTokens > 0 && ev.p90FirstTurnTokens != ev.avgFirstTurnTokens) {
                        Text(
                            text = store.t(
                                "harnessEvalP90",
                                mapOf("tokens" to formatCompactTokens(ev.p90FirstTurnTokens)),
                            ),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                    if (ev.estBasePromptTokens > 0) {
                        Text(
                            text = store.t(
                                "harnessEvalBase",
                                mapOf("tokens" to formatCompactTokens(ev.estBasePromptTokens)),
                            ),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                }
            }

            Column(
                modifier = Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(10.dp))
                    .background(p.card)
                    .padding(horizontal = 10.dp, vertical = 9.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = store.t("harnessEvalCacheLabel"),
                        fontSize = PebbleFont.caption,
                        color = p.mute,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = store.t(cachePair.second),
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                        color = cachePair.first,
                        maxLines = 1,
                    )
                }
                Text(
                    text = effectiveRate?.let { formatPercent(it) } ?: "\u2014",
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.Bold,
                    fontFamily = MonoFont,
                    color = p.text,
                    maxLines = 1,
                )
                if (clampedFraction != null) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(4.dp)
                            .clip(RoundedCornerShape(999.dp))
                            .background(p.s2),
                    ) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth(clampedFraction.coerceAtLeast(0.03f))
                                .height(4.dp)
                                .clip(RoundedCornerShape(999.dp))
                                .background(cachePair.first),
                        )
                    }
                }
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    if (hasWarm) {
                        Text(
                            text = store.t("harnessEvalWarmTurns", mapOf("n" to ev.warmTurnCount)),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                    if (hasPassive) {
                        Text(
                            text = store.t(
                                "harnessEvalPassiveObs",
                                mapOf(
                                    "n" to ev.passiveEvalCount,
                                    "rate" to formatPercent(ev.passiveHitRate),
                                ),
                            ),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                    if (ev.totalCacheReadTokens > 0 || ev.totalCacheWriteTokens > 0) {
                        Text(
                            text = store.t(
                                "harnessEvalReadWrite",
                                mapOf(
                                    "read" to formatCompactTokens(ev.totalCacheReadTokens.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()),
                                    "write" to formatCompactTokens(ev.totalCacheWriteTokens.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()),
                                ),
                            ),
                            fontSize = PebbleFont.caption,
                            color = p.mute,
                        )
                    }
                }
            }
        }

        if (showHeavyHint || showLowCacheHint) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                if (showHeavyHint) {
                    Text(
                        text = store.t("harnessEvalHintHeavy"),
                        fontSize = PebbleFont.caption,
                        color = p.text2,
                        lineHeight = PebbleFont.caption * 1.4f,
                    )
                }
                if (showLowCacheHint) {
                    Text(
                        text = store.t("harnessEvalHintLowCache"),
                        fontSize = PebbleFont.caption,
                        color = p.text2,
                        lineHeight = PebbleFont.caption * 1.4f,
                    )
                }
            }
        }
    }
}
