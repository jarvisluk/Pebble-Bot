package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.ui.res.painterResource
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
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HarnessQuota
import ai.pebble.android.data.HarnessQuotasResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.QuotaBucket
import ai.pebble.android.data.QuotaCreditBalance
import ai.pebble.android.data.cachedHarnessQuotas
import ai.pebble.android.data.loadHarnessQuotas
import ai.pebble.android.data.saveCachedHarnessQuotas
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.roundToInt

private data class QuotaMachineTarget(
    val cacheKey: String,
    val peerId: String,
    val name: String,
    val isLocal: Boolean,
)

private data class QuotaMachineViewData(
    val machine: QuotaMachineTarget,
    val resp: HarnessQuotasResp?,
    val liveQuotas: List<HarnessQuota>,
    val issueQuotas: List<HarnessQuota>,
    val error: String?,
) {
    val hasContent: Boolean
        get() = liveQuotas.isNotEmpty() || issueQuotas.isNotEmpty() || !error.isNullOrBlank()
}

@Composable
fun QuotaSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var byNode by remember { mutableStateOf(store.cachedHarnessQuotas()) }
    var nodeErrors by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
    var expandedMap by remember { mutableStateOf<Map<String, Boolean>>(emptyMap()) }
    var loading by remember { mutableStateOf(false) }
    var refreshing by remember { mutableStateOf(false) }

    val selfId = store.serverInfo?.hostId.orEmpty()
    val machines = remember(store.nodes, selfId, byNode) {
        val localNode = if (selfId.isNotEmpty()) store.nodes.firstOrNull { it.id == selfId } else null
        val localKey = selfId.ifEmpty { "__local__" }
        val localName = localNode?.name?.ifBlank { null }
            ?: byNode[localKey]?.peerName?.ifBlank { null }
            ?: store.t("quotaThisDevice")
        val list = mutableListOf(
            QuotaMachineTarget(cacheKey = localKey, peerId = "", name = localName, isLocal = true),
        )
        store.nodes
            .filter { it.connected == true && (selfId.isEmpty() || it.id != selfId) }
            .sortedBy { (it.name?.ifBlank { null } ?: it.id).lowercase(Locale.US) }
            .forEach { node ->
                list.add(
                    QuotaMachineTarget(
                        cacheKey = node.id,
                        peerId = node.id,
                        name = node.name?.ifBlank { null } ?: node.id,
                        isLocal = false,
                    ),
                )
            }
        list
    }

    val nodesSig = remember(machines) { machines.joinToString(",") { it.cacheKey } }

    suspend fun loadAll(fresh: Boolean) {
        if (!store.isConnected) return
        val hasAnyCached = machines.any { byNode.containsKey(it.cacheKey) }
        if (fresh) refreshing = true else if (!hasAnyCached) loading = true
        onError("")
        try {
            val results = coroutineScope {
                machines.map { m ->
                    async {
                        m.cacheKey to runCatching {
                            store.loadHarnessQuotas(fresh = fresh, peerId = m.peerId.ifEmpty { null })
                        }
                    }
                }.awaitAll()
            }
            val nextMap = byNode.toMutableMap()
            val nextErrs = mutableMapOf<String, String>()
            results.forEach { (key, res) ->
                res.onSuccess { nextMap[key] = it }
                    .onFailure { nextErrs[key] = it.message ?: it.toString() }
            }
            byNode = nextMap
            nodeErrors = nextErrs
            store.saveCachedHarnessQuotas(nextMap)
        } finally {
            loading = false
            refreshing = false
        }
    }

    LaunchedEffect(nodesSig, store.isConnected) {
        if (store.isConnected) loadAll(fresh = false)
    }

    val machineViews = remember(machines, byNode, nodeErrors) {
        machines.map { m ->
            val r = byNode[m.cacheKey]
            val all = r?.quotas.orEmpty()
            val live = all.filter { it.installed && it.status == "ok" }
            val issues = all.filter { it.installed && (it.status == "needs_login" || it.status == "error") }
            QuotaMachineViewData(
                machine = m,
                resp = r,
                liveQuotas = live,
                issueQuotas = issues,
                error = nodeErrors[m.cacheKey],
            )
        }
    }

    val visibleMachines = remember(machineViews) {
        machineViews.filter { it.hasContent || it.resp == null }
    }
    val allLoadedEmpty = !loading && machineViews.isNotEmpty() && machineViews.all { it.resp != null && !it.hasContent }
    val latestUpdatedStr = remember(machines, byNode) {
        var bestInst: Instant? = null
        var bestRaw: String? = null
        machines.forEach { m ->
            val ts = byNode[m.cacheKey]?.fetchedAt
            if (!ts.isNullOrBlank()) {
                val inst = runCatching { Instant.parse(ts) }.getOrNull()
                if (inst != null && (bestInst == null || inst.isAfter(bestInst))) {
                    bestInst = inst
                    bestRaw = ts
                }
            }
        }
        formatUpdatedTime(bestRaw)
    }

    SectionCard {
        Column(
            modifier = Modifier.fillMaxWidth().padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(
                text = store.t("quotaIntro"),
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    text = if (latestUpdatedStr.isNotEmpty()) store.t("quotaUpdatedAt", mapOf("time" to latestUpdatedStr)) else "",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = FontFamily.Monospace,
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    enabled = !loading && !refreshing,
                    onClick = { scope.launch { loadAll(fresh = true) } },
                ) {
                    if (refreshing) {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                    }
                    Text(
                        text = store.t(if (refreshing) "quotaRefreshing" else "quotaRefresh"),
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }
    }

    if (loading && visibleMachines.all { it.resp == null }) {
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth().padding(20.dp),
                horizontalArrangement = Arrangement.Center,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                Spacer(Modifier.width(10.dp))
                Text(store.t("quotaLoading"), color = p.mute, fontSize = PebbleFont.body)
            }
        }
    } else if (allLoadedEmpty) {
        SectionCard {
            Column(
                modifier = Modifier.fillMaxWidth().padding(20.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(store.t("quotaEmpty"), color = p.mute, fontSize = PebbleFont.body)
                OutlinedButton(onClick = { router.settingsTab = SettingsTab.MODELS }) {
                    Text(store.t("quotaOpenModels"), fontSize = PebbleFont.caption)
                }
            }
        }
    } else {
        visibleMachines.forEach { mv ->
            if (mv.resp != null || !loading) {
                val expanded = expandedMap[mv.machine.cacheKey] ?: mv.machine.isLocal
                SectionCard {
                    Column(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clickable {
                                    expandedMap = expandedMap.toMutableMap().apply {
                                        put(mv.machine.cacheKey, !expanded)
                                    }
                                }
                                .padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                painter = painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(20.dp),
                            )
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                modifier = Modifier.weight(1f),
                            ) {
                                Text(
                                    text = mv.machine.name,
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (mv.machine.isLocal) {
                                    TagPill(text = store.t("quotaThisDevice"), bg = p.s1, fg = p.text2)
                                }
                            }
                            if (mv.liveQuotas.isNotEmpty()) {
                                TagPill(
                                    text = store.t("quotaLiveCount", mapOf("count" to mv.liveQuotas.size)),
                                    bg = p.sage,
                                    fg = p.sageInk,
                                )
                            }
                            if (mv.issueQuotas.isNotEmpty()) {
                                TagPill(
                                    text = store.t("quotaIssueCount", mapOf("count" to mv.issueQuotas.size)),
                                    bg = p.s1,
                                    fg = p.busyInk,
                                )
                            }
                            if (!mv.error.isNullOrBlank()) {
                                TagPill(text = store.t("quotaStatusError"), bg = p.pink, fg = p.pinkInk)
                            }
                        }

                        AnimatedVisibility(visible = expanded) {
                            Column(
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                CardDivider()
                                Column(
                                    modifier = Modifier.fillMaxWidth().padding(16.dp),
                                    verticalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    if (!mv.error.isNullOrBlank()) {
                                        Text(text = mv.error, color = p.danger, fontSize = PebbleFont.caption)
                                    }
                                    if (mv.resp == null && mv.error.isNullOrBlank()) {
                                        Row(
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                                            Text(store.t("quotaLoading"), color = p.mute, fontSize = PebbleFont.caption)
                                        }
                                    }

                                    mv.liveQuotas.forEachIndexed { engineIdx, q ->
                                        if (engineIdx > 0) CardDivider()
                                        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                            Row(
                                                modifier = Modifier.fillMaxWidth(),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.SpaceBetween,
                                            ) {
                                                Row(
                                                    verticalAlignment = Alignment.CenterVertically,
                                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                                    modifier = Modifier.weight(1f),
                                                ) {
                                                    Text(
                                                        text = q.label.ifBlank { q.harnessId },
                                                        color = p.text,
                                                        fontSize = PebbleFont.body,
                                                        fontWeight = FontWeight.SemiBold,
                                                    )
                                                    val plan = q.plan.orEmpty().trim()
                                                    if (plan.isNotEmpty()) {
                                                        TagPill(text = plan.uppercase(Locale.US), bg = p.s1, fg = p.text2)
                                                    }
                                                }
                                                TagPill(text = store.t("quotaStatusReady"), bg = p.sage, fg = p.sageInk)
                                            }

                                            val groups = q.groups.orEmpty()
                                            groups.forEachIndexed { idx, group ->
                                                if (idx > 0) CardDivider()
                                                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                                    if (groups.size > 1 || !group.description.isNullOrBlank()) {
                                                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                            Text(
                                                                text = group.name,
                                                                color = p.text,
                                                                fontSize = PebbleFont.body,
                                                                fontWeight = FontWeight.SemiBold,
                                                            )
                                                            if (!group.description.isNullOrBlank()) {
                                                                Text(
                                                                    text = group.description,
                                                                    color = p.mute,
                                                                    fontSize = PebbleFont.caption,
                                                                )
                                                            }
                                                        }
                                                    }
                                                    group.buckets.forEach { bucket ->
                                                        QuotaBucketRow(store = store, bucket = bucket)
                                                    }
                                                }
                                            }

                                            q.credits?.let { credits ->
                                                CardDivider()
                                                Row(
                                                    modifier = Modifier.fillMaxWidth(),
                                                    horizontalArrangement = Arrangement.SpaceBetween,
                                                    verticalAlignment = Alignment.CenterVertically,
                                                ) {
                                                    Text(store.t("quotaCreditsLabel"), color = p.text2, fontSize = PebbleFont.body)
                                                    Text(
                                                        text = formatCredits(credits, store),
                                                        color = p.text,
                                                        fontSize = PebbleFont.body,
                                                        fontWeight = FontWeight.SemiBold,
                                                        fontFamily = FontFamily.Monospace,
                                                    )
                                                }
                                            }
                                        }
                                    }

                                    if (mv.issueQuotas.isNotEmpty()) {
                                        if (mv.liveQuotas.isNotEmpty()) CardDivider()
                                        mv.issueQuotas.forEachIndexed { idx, q ->
                                            if (idx > 0) CardDivider()
                                            val (label, bg, fg) = when (q.status) {
                                                "needs_login" -> Triple(store.t("quotaStatusNeedsLogin"), p.s1, p.busyInk)
                                                "error" -> Triple(store.t("quotaStatusError"), p.pink, p.pinkInk)
                                                else -> Triple(store.t("quotaStatusUnsupported"), p.s1, p.text2)
                                            }
                                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                                Row(
                                                    modifier = Modifier.fillMaxWidth(),
                                                    verticalAlignment = Alignment.CenterVertically,
                                                    horizontalArrangement = Arrangement.SpaceBetween,
                                                ) {
                                                    Text(
                                                        text = q.label.ifBlank { q.harnessId },
                                                        color = p.text,
                                                        fontSize = PebbleFont.body,
                                                        fontWeight = FontWeight.Medium,
                                                        modifier = Modifier.weight(1f),
                                                    )
                                                    TagPill(text = label, bg = bg, fg = fg)
                                                }
                                                if (q.status == "error" && !q.error.isNullOrBlank()) {
                                                    Text(text = q.error, color = p.danger, fontSize = PebbleFont.caption)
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
        }
    }
}

@Composable
private fun QuotaBucketRow(store: PebbleStore, bucket: QuotaBucket) {
    val p = LocalPalette.current
    val rem = (bucket.remainingPercent ?: 0.0).roundToInt().coerceIn(0, 100)
    val valueColor = when {
        bucket.disabled -> p.mute
        rem <= 10 -> p.danger
        rem <= 30 -> p.busyInk
        else -> p.sageInk
    }
    val barColor = when {
        bucket.disabled -> p.s3
        rem <= 10 -> p.danger
        rem <= 30 -> p.busy
        else -> p.sageInk
    }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(text = bucket.label, color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f))
            Text(
                text = if (bucket.disabled) store.t("quotaDisabled") else store.t("quotaRemaining", mapOf("pct" to rem)),
                color = valueColor,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.SemiBold,
                fontFamily = FontFamily.Monospace,
            )
        }
        LinearProgressIndicator(
            progress = { if (bucket.disabled) 0f else rem / 100f },
            modifier = Modifier.fillMaxWidth().height(7.dp).clip(RoundedCornerShape(999.dp)),
            color = barColor,
            trackColor = p.s2,
        )
        val resetText = remember(bucket.resetAt) { formatResetTime(bucket.resetAt, store) }
        if (resetText.isNotEmpty()) {
            Text(
                text = store.t("quotaResetAt", mapOf("time" to resetText)),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
        }
    }
}

private fun formatCredits(c: QuotaCreditBalance, store: PebbleStore): String {
    if (c.unlimited) return store.t("quotaUnlimited")
    val cur = if (!c.currency.isNullOrBlank()) "${c.currency} " else ""
    if (c.used != null && c.limit != null) {
        return String.format(Locale.US, "%s%.2f / %.2f", cur, c.used, c.limit)
    }
    if (c.balance != null) {
        return String.format(Locale.US, "%s%.2f", cur, c.balance)
    }
    return c.displayValue?.ifBlank { "—" } ?: "—"
}

private val quotaUpdatedTimeFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("HH:mm:ss")
private val quotaResetTimeFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("MMM d HH:mm")

private fun formatUpdatedTime(iso: String?): String {
    if (iso.isNullOrBlank()) return ""
    return runCatching {
        val inst = ai.pebble.android.data.parseIsoInstant(iso) ?: return ""
        quotaUpdatedTimeFormatter.format(inst.atZone(ZoneId.systemDefault()))
    }.getOrDefault("")
}

private fun formatResetTime(iso: String?, store: PebbleStore): String {
    if (iso.isNullOrBlank()) return ""
    return runCatching {
        val inst = ai.pebble.android.data.parseIsoInstant(iso) ?: return ""
        val diff = Duration.between(Instant.now(), inst)
        val rel = if (!diff.isNegative && !diff.isZero) {
            val mins = diff.toMinutes()
            when {
                mins < 60 -> store.t("quotaRelMin", mapOf("m" to mins))
                mins < 1440 -> {
                    val h = mins / 60
                    val m = mins % 60
                    if (m > 0) store.t("quotaRelHourMin", mapOf("h" to h, "m" to m)) else store.t("quotaRelHour", mapOf("h" to h))
                }
                else -> {
                    val d = mins / 1440
                    val h = (mins % 1440) / 60
                    if (h > 0) store.t("quotaRelDayHour", mapOf("d" to d, "h" to h)) else store.t("quotaRelDay", mapOf("d" to d))
                }
            }
        } else {
            ""
        }
        val formatted = quotaResetTimeFormatter.format(inst.atZone(ZoneId.systemDefault()))
        if (rel.isNotEmpty()) "$rel · $formatted" else formatted
    }.getOrDefault("")
}
