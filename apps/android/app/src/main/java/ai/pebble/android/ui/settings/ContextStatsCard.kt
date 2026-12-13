package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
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
import ai.pebble.android.data.ContextRotationRecord
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.effectiveNewContextTokens
import ai.pebble.android.data.effectiveSavedTokens
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatCacheDurationSec
import ai.pebble.android.data.formatCacheTargetLabel
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.data.formatPercent
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.localizedContextDiagnostic
import ai.pebble.android.data.localizedRotationReason
import ai.pebble.android.data.localizedTtlSource
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch

@Composable
internal fun ContextStatsCard(
    store: PebbleStore,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var refreshing by remember { mutableStateOf(false) }
    var localErr by remember { mutableStateOf("") }

    fun refresh(showGlobalError: Boolean = false) {
        if (refreshing || !store.isConnected) return
        refreshing = true
        localErr = ""
        if (showGlobalError) onError("")
        scope.launch {
            try {
                store.loadContextStats()
            } catch (e: Throwable) {
                val msg = errText(e, store.t("opFailed"))
                localErr = msg
                if (showGlobalError) onError(msg)
            } finally {
                refreshing = false
            }
        }
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            refresh(showGlobalError = false)
        }
    }

    val stats = store.contextStats

    SectionHeader(
        title = store.t("ctxStatsTitle"),
        trailing = {
            TextButton(
                onClick = { refresh(showGlobalError = true) },
                enabled = !refreshing && store.isConnected,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
            ) {
                LoadingContent(loading = refreshing, color = p.accent) {
                    Text(store.t("refresh"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        },
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (localErr.isNotEmpty() && stats == null) {
                StatusTextBanner(text = localErr, error = true)
            } else if (stats == null && refreshing) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 16.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(20.dp),
                        strokeWidth = 2.dp,
                        color = p.accent,
                    )
                }
            } else {
                val days = (stats?.days ?: 30).coerceAtLeast(1)
                val cacheEval = stats?.cacheEvalCount ?: 0
                val cacheHit = stats?.cacheHitCount ?: 0
                val hitRateVal = if (cacheEval > 0) formatPercent(stats?.totalCacheHitRate ?: 0.0) else "\u2014"
                val hitRateSub = if (cacheEval > 0) {
                    store.t("ctxStatsHitsOfEvals", mapOf("hits" to cacheHit, "total" to cacheEval))
                } else {
                    store.t("ctxStatsDaysWindow", mapOf("days" to days))
                }

                val rotCount = stats?.rotationCount ?: 0
                val completedRot = stats?.completedRotationCount ?: 0
                val rotSub = if (rotCount > 0 && completedRot != rotCount) {
                    store.t("ctxStatsCompletedCount", mapOf("n" to completedRot))
                } else {
                    store.t("ctxStatsDaysWindow", mapOf("days" to days))
                }

                val avgFirst = stats?.avgFirstTurnContextTokens ?: 0
                val avgFirstVal = if (avgFirst > 0) formatCompactTokens(avgFirst) else "\u2014"

                val savedTok = stats?.totalSavedTokens ?: 0
                val savedVal = when {
                    savedTok > 0 -> formatCompactTokens(savedTok)
                    savedTok < 0 -> "-${formatCompactTokens(-savedTok)}"
                    else -> "0"
                }

                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ContextStatKpiTile(
                            label = store.t("ctxStatsCacheHitRate"),
                            value = hitRateVal,
                            sub = hitRateSub,
                            modifier = Modifier.weight(1f),
                        )
                        ContextStatKpiTile(
                            label = store.t("ctxStatsRotations"),
                            value = "$rotCount",
                            sub = rotSub,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ContextStatKpiTile(
                            label = store.t("ctxStatsAvgFirstTurn"),
                            value = avgFirstVal,
                            sub = store.t("ctxStatsAvgFirstTurnSub"),
                            modifier = Modifier.weight(1f),
                        )
                        ContextStatKpiTile(
                            label = store.t("ctxStatsSavedTokens"),
                            value = savedVal,
                            sub = store.t("ctxStatsDaysWindow", mapOf("days" to days)),
                            valueColor = if (savedTok > 0) p.sageInk else p.text,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    val warmActions = stats?.warmActionCount ?: 0
                    val warmLate = stats?.warmTooLateCount ?: 0
                    val warmVal = if (warmActions > 0) formatPercent(stats?.warmHitRate ?: 0.0) else "\u2014"
                    val warmSub = if (warmLate > 0) "$warmLate ${store.t("ctxRotWarmLate")}" else store.t("ctxStatsDaysWindow", mapOf("days" to days))
                    val missedCold = stats?.missedColdTurns ?: 0
                    val missedVal = if (stats == null) "\u2014" else if (missedCold > 0) "$missedCold (${formatCompactTokens(stats.missedColdTokens)})" else "0"
                    val premature = stats?.prematureRotationCount ?: 0
                    val recallVal = if (rotCount > 0) formatPercent(stats?.postRotationRecallRate ?: 0.0) else "\u2014"
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ContextStatKpiTile(
                            label = store.t("ctxStatsKpiWarmHit"),
                            value = warmVal,
                            sub = warmSub,
                            valueColor = if (warmLate > 0) p.busyInk else p.text,
                            modifier = Modifier.weight(1f),
                        )
                        ContextStatKpiTile(
                            label = store.t("ctxStatsKpiMissedCold"),
                            value = missedVal,
                            sub = store.t("ctxStatsDaysWindow", mapOf("days" to days)),
                            valueColor = if (missedCold >= 2) p.busyInk else p.text,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ContextStatKpiTile(
                            label = store.t("ctxStatsKpiPremature"),
                            value = if (stats == null) "\u2014" else "$premature",
                            sub = store.t("ctxStatsDaysWindow", mapOf("days" to days)),
                            valueColor = if (premature > 0) p.busyInk else p.text,
                            modifier = Modifier.weight(1f),
                        )
                        ContextStatKpiTile(
                            label = store.t("ctxStatsKpiPostRecall"),
                            value = recallVal,
                            sub = store.t("ctxStatsDaysWindow", mapOf("days" to days)),
                            modifier = Modifier.weight(1f),
                        )
                    }
                }

                val diags = stats?.diagnostics.orEmpty()
                if (diags.isNotEmpty()) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        diags.forEach { diag ->
                            val bg = when (diag.severity) {
                                "warn" -> p.busy.copy(alpha = if (p.dark) 0.22f else 0.14f)
                                "ok" -> p.sage
                                else -> p.s1
                            }
                            val fg = when (diag.severity) {
                                "warn" -> p.busyInk
                                "ok" -> p.sageInk
                                else -> p.text2
                            }
                            Text(
                                text = localizedContextDiagnostic(store::t, diag),
                                color = fg,
                                fontSize = PebbleFont.caption,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .background(bg)
                                    .padding(horizontal = 10.dp, vertical = 8.dp),
                            )
                        }
                    }
                }

                CardDivider()

                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        text = store.t("ctxStatsRecentTitle"),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                    val recent = stats?.recentRotations.orEmpty()
                    if (recent.isEmpty()) {
                        Text(
                            text = store.t("ctxStatsRecentEmpty"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                        )
                    } else {
                        recent.forEachIndexed { idx, rec ->
                            if (idx > 0) CardDivider()
                            ContextRotationRow(store = store, rec = rec)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ContextStatKpiTile(
    label: String,
    value: String,
    sub: String,
    modifier: Modifier = Modifier,
    valueColor: Color? = null,
) {
    val p = LocalPalette.current
    Column(
        modifier = modifier
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.caption,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = value,
            color = valueColor ?: p.text,
            fontSize = PebbleFont.title,
            fontWeight = FontWeight.Bold,
            fontFamily = MonoFont,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = sub,
            color = p.mute,
            fontSize = PebbleFont.caption,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ContextRotationRow(
    store: PebbleStore,
    rec: ContextRotationRecord,
) {
    val p = LocalPalette.current
    val botLabel = rec.botId.ifBlank { "\u2014" }
    val reasonLabel = localizedRotationReason(store::t, rec.reason)
    val timeLabel = formatShortTime(rec.createdAt)
    val nextTok = rec.effectiveNewContextTokens()
    val isEstimated = rec.actualFirstTurnContextTokens <= 0 && rec.estSeedTokens > 0
    val deltaText = when {
        rec.prevContextTokens > 0 && nextTok > 0 -> {
            val nextPrefix = if (isEstimated) "~" else ""
            "${formatCompactTokens(rec.prevContextTokens)} \u2192 $nextPrefix${formatCompactTokens(nextTok)}"
        }
        rec.prevContextTokens > 0 -> formatCompactTokens(rec.prevContextTokens)
        nextTok > 0 -> formatCompactTokens(nextTok)
        else -> "\u2014"
    }
    val saved = rec.effectiveSavedTokens()

    val isAutoCompact = rec.reason.trim().equals("auto_compact", ignoreCase = true)
    val metaParts = if (isAutoCompact) {
        emptyList()
    } else {
        buildList {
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
    }

    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            FlowRow(
                modifier = Modifier.weight(1f),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = botLabel,
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.SemiBold,
                    fontFamily = MonoFont,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                TagPill(text = reasonLabel, bg = p.s1, fg = p.text2)
                if (rec.warmHit == true) {
                    TagPill(text = store.t("ctxRotWarmHit"), bg = p.sage, fg = p.sageInk)
                } else if (rec.warmHit == false) {
                    TagPill(
                        text = store.t("ctxRotWarmLate"),
                        bg = p.busy.copy(alpha = if (p.dark) 0.22f else 0.14f),
                        fg = p.busyInk,
                    )
                }
                if (rec.recalledAfter) {
                    TagPill(text = store.t("ctxRotRecalled"), bg = p.s1, fg = p.text2)
                }
                localizedTtlSource(store::t, rec.ttlSource)?.let { src ->
                    TagPill(text = src, bg = p.s1, fg = p.mute)
                }
            }
            if (timeLabel.isNotEmpty()) {
                Text(
                    text = timeLabel,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                )
            }
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = deltaText,
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
                fontFamily = MonoFont,
            )
            if (saved > 0) {
                TagPill(
                    text = "-${formatCompactTokens(saved)}",
                    bg = p.sage,
                    fg = p.sageInk,
                )
            }
            val target = formatCacheTargetLabel(rec.provider, rec.model)
            if (target != "\u2014") {
                Text(
                    text = target,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }

        if (metaParts.isNotEmpty()) {
            Text(
                text = metaParts.joinToString(" \u00b7 "),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
        }
    }
}
