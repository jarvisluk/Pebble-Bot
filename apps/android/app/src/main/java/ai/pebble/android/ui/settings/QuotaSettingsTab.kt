package ai.pebble.android.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.HarnessQuota
import ai.pebble.android.data.HarnessQuotasResp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.QuotaBucket
import ai.pebble.android.data.QuotaCreditBalance
import ai.pebble.android.data.loadHarnessQuotas
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.roundToInt

@Composable
fun QuotaSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var selectedPeerId by remember { mutableStateOf("") }
    var peerMenuExpanded by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(false) }
    var refreshing by remember { mutableStateOf(false) }
    var resp by remember { mutableStateOf<HarnessQuotasResp?>(null) }

    val selfId = store.serverInfo?.hostId.orEmpty()
    val onlineNodes = remember(store.nodes, selfId) {
        store.nodes.filter { it.connected == true || (selfId.isNotEmpty() && it.id == selfId) }
    }

    suspend fun load(fresh: Boolean) {
        if (!store.isConnected) return
        if (fresh) refreshing = true else loading = true
        onError("")
        try {
            resp = store.loadHarnessQuotas(fresh = fresh, peerId = selectedPeerId.ifEmpty { null })
        } catch (t: Throwable) {
            onError(t.message ?: t.toString())
        } finally {
            loading = false
            refreshing = false
        }
    }

    LaunchedEffect(selectedPeerId, store.isConnected) {
        if (store.isConnected) load(fresh = false)
    }

    val quotas = resp?.quotas.orEmpty()
    val liveQuotas = remember(quotas) { quotas.filter { it.installed && it.status == "ok" } }
    val otherInstalled = remember(quotas) { quotas.filter { it.installed && it.status != "ok" } }
    val notInstalledCount = remember(quotas) { quotas.count { !it.installed } }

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
                val updatedStr = remember(resp?.fetchedAt) { formatUpdatedTime(resp?.fetchedAt) }
                Text(
                    text = if (updatedStr.isNotEmpty()) store.t("quotaUpdatedAt", mapOf("time" to updatedStr)) else "",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontFamily = FontFamily.Monospace,
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    enabled = !loading && !refreshing,
                    onClick = { scope.launch { load(fresh = true) } },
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
            if (onlineNodes.size > 1) {
                val currentNodeName = onlineNodes.firstOrNull {
                    (selectedPeerId.isEmpty() && it.id == selfId) || it.id == selectedPeerId
                }?.let { it.name?.ifBlank { it.id } ?: it.id } ?: selectedPeerId
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = store.t("quotaDeviceLabel"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                    )
                    Box {
                        TextButton(onClick = { peerMenuExpanded = true }) {
                            Text(text = currentNodeName, color = p.accent, fontSize = PebbleFont.body)
                        }
                        DropdownMenu(expanded = peerMenuExpanded, onDismissRequest = { peerMenuExpanded = false }) {
                            onlineNodes.forEach { node ->
                                val tag = if (node.id == selfId) "" else node.id
                                DropdownMenuItem(
                                    text = { Text(node.name?.ifBlank { node.id } ?: node.id, fontSize = PebbleFont.body) },
                                    onClick = {
                                        selectedPeerId = tag
                                        peerMenuExpanded = false
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (loading && resp == null) {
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
    } else if (resp != null && liveQuotas.isEmpty() && otherInstalled.isEmpty()) {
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
    }

    if (liveQuotas.isNotEmpty()) {
        SectionHeader(store.t("quotaLiveSection"))
        liveQuotas.forEach { q ->
            SectionCard {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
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
                                fontSize = PebbleFont.cardTitle,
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
        }
    }

    if (otherInstalled.isNotEmpty()) {
        SectionHeader(store.t("quotaOtherSection"))
        SectionCard {
            otherInstalled.forEachIndexed { idx, q ->
                if (idx > 0) CardDivider()
                val (label, bg, fg) = when (q.status) {
                    "ok" -> Triple(store.t("quotaStatusReady"), p.sage, p.sageInk)
                    "needs_login" -> Triple(store.t("quotaStatusNeedsLogin"), p.s1, p.busyInk)
                    "api_key" -> Triple(store.t("quotaStatusApiKey"), p.s1, p.text2)
                    "error" -> Triple(store.t("quotaStatusError"), p.pink, p.pinkInk)
                    else -> Triple(store.t("quotaStatusUnsupported"), p.s1, p.text2)
                }
                Column(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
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

    if (notInstalledCount > 0) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = store.t("quotaNotInstalledCount", mapOf("count" to notInstalledCount)),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
            TextButton(onClick = { router.settingsTab = SettingsTab.MODELS }) {
                Text(store.t("quotaOpenModels"), color = p.accent, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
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

private fun formatUpdatedTime(iso: String?): String {
    if (iso.isNullOrBlank()) return ""
    return runCatching {
        val inst = Instant.parse(iso)
        QUOTA_CLOCK_FMT.format(inst.atZone(ZoneId.systemDefault()))
    }.getOrDefault("")
}

private fun formatResetTime(iso: String?, store: PebbleStore): String {
    if (iso.isNullOrBlank()) return ""
    return runCatching {
        val inst = Instant.parse(iso)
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
        val formatted = QUOTA_RESET_FMT.format(inst.atZone(ZoneId.systemDefault()))
        if (rel.isNotEmpty()) "$rel · $formatted" else formatted
    }.getOrDefault("")
}

private val QUOTA_CLOCK_FMT: DateTimeFormatter = DateTimeFormatter.ofPattern("HH:mm:ss")
private val QUOTA_RESET_FMT: DateTimeFormatter = DateTimeFormatter.ofPattern("MMM d HH:mm")
