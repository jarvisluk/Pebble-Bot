package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.blur
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.runtime.key
import ai.pebble.android.R
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.QuotaBucket
import ai.pebble.android.data.QuotaCreditBalance
import ai.pebble.android.data.QuotaHistoryPoint
import ai.pebble.android.data.cachedHarnessQuotas
import ai.pebble.android.data.loadHarnessQuotas
import ai.pebble.android.data.quotaHideAccounts
import ai.pebble.android.data.saveCachedHarnessQuotas
import ai.pebble.android.data.saveQuotaHideAccounts
import ai.pebble.android.ui.bots.localizedResourceContext
import ai.pebble.android.ui.desktop.PebbleMotion
import ai.pebble.android.ui.desktop.rememberPebbleReducedMotion
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.random.Random

private val quotaMaskAlphabet = "abcdefghjkmnpqrstuvwxyz23456789".toCharArray()

private fun scrambleQuotaAccount(raw: String, salt: Long): String {
    var state = salt xor -7046029254386353131L
    for (ch in raw) {
        state = (state xor ch.code.toLong()) * 1099511628211L
    }
    val sb = StringBuilder(raw.length)
    for (ch in raw) {
        if (ch == '@' || ch == '.' || ch.isWhitespace()) {
            sb.append(ch)
            continue
        }
        state = state * 6364136223846793005L + 1442695040888963407L
        val lower = ch.lowercaseChar()
        var idx = (((state ushr 33) and 0x7FFFFFFFL) % quotaMaskAlphabet.size.toLong()).toInt()
        if (quotaMaskAlphabet[idx] == lower) {
            idx = (idx + 1) % quotaMaskAlphabet.size
        }
        sb.append(quotaMaskAlphabet[idx])
    }
    return sb.toString()
}

internal data class QuotaChartPt(val x: Float, val y: Float)

internal data class QuotaCycleCurve(
    val cycleStart: Instant,
    val cycleEnd: Instant,
    val elapsedSec: Double,
    val elapsedFrac: Double,
    val remainingCycleSec: Double,
    val points: List<QuotaChartPt>,
)

private const val QUOTA_RESET_JUMP_PCT = 1.5
private const val QUOTA_FUTURE_CLOCK_SKEW_SEC = 300L

internal fun computeQuotaCycleCurve(
    history: List<QuotaHistoryPoint>?,
    rem: Double,
    resetAt: Instant?,
    windowSec: Double,
    now: Instant,
): QuotaCycleCurve {
    data class ParsedPt(val dt: Instant, val pct: Double)

    val parsed = mutableListOf<ParsedPt>()
    var outOfOrder = false
    history.orEmpty().forEach { h ->
        val dt = ai.pebble.android.data.parseIsoInstant(h.ts) ?: return@forEach
        if (h.remainingPercent.isNaN()) return@forEach
        val pct = h.remainingPercent.coerceIn(0.0, 100.0)
        if (parsed.isNotEmpty() && dt.isBefore(parsed.last().dt)) {
            outOfOrder = true
        }
        parsed.add(ParsedPt(dt, pct))
    }
    if (outOfOrder) {
        parsed.sortBy { it.dt }
    }

    var clean = emptyList<ParsedPt>()
    if (parsed.isNotEmpty()) {
        var cutIdx = 0
        var minSinceCut = parsed[0].pct
        for (i in 1 until parsed.size) {
            val cur = parsed[i].pct
            val prev = parsed[i - 1].pct
            if (cur - prev >= QUOTA_RESET_JUMP_PCT || cur - minSinceCut >= QUOTA_RESET_JUMP_PCT) {
                cutIdx = i
                minSinceCut = cur
            } else if (cur < minSinceCut) {
                minSinceCut = cur
            }
        }
        val sliced = parsed.subList(cutIdx, parsed.size)
        val minHist = sliced.minOf { it.pct }
        val lastHist = sliced.last().pct
        if (rem - lastHist < QUOTA_RESET_JUMP_PCT && rem - minHist < QUOTA_RESET_JUMP_PCT) {
            clean = sliced.toList()
        }
    }

    val winSecLong = windowSec.toLong()
    val cycleEnd: Instant = if (resetAt != null) {
        resetAt
    } else {
        val minAllowed = now.minusSeconds(winSecLong)
        val maxAllowed = now.plusSeconds(QUOTA_FUTURE_CLOCK_SKEW_SEC)
        clean = clean.filter { !it.dt.isBefore(minAllowed) && !it.dt.isAfter(maxAllowed) }
        if (rem >= 99.9) {
            now.plusSeconds(winSecLong)
        } else if (clean.isNotEmpty() && clean.first().dt.isBefore(now)) {
            val midStart = now.minusSeconds((windowSec * 0.5).toLong())
            val earliest = if (clean.first().dt.isBefore(midStart)) clean.first().dt else midStart
            val inferredStart = if (earliest.isBefore(minAllowed)) minAllowed else earliest
            inferredStart.plusSeconds(winSecLong)
        } else {
            now.plusSeconds((windowSec * 0.5).toLong())
        }
    }
    val cycleStart = cycleEnd.minusSeconds(winSecLong)
    val elapsedSec = (Duration.between(cycleStart, now).toMillis().toDouble() / 1000.0)
        .coerceIn(windowSec * 0.02, windowSec)
    val elapsedFrac = (elapsedSec / windowSec).coerceIn(0.02, 1.0)
    val remainingCycleSec = max(0.0, Duration.between(now, cycleEnd).toMillis().toDouble() / 1000.0)

    val maxSampleInst = now.plusSeconds(QUOTA_FUTURE_CLOCK_SKEW_SEC)
    val pts = mutableListOf(QuotaChartPt(0f, 100f))
    clean.forEach { h ->
        if (h.dt.isBefore(cycleStart) || h.dt.isAfter(maxSampleInst)) return@forEach
        val rawFx = (Duration.between(cycleStart, h.dt).toMillis().toDouble() / 1000.0) / windowSec
        if (rawFx < 0.0) return@forEach
        val fx = rawFx.coerceIn(0.005, elapsedFrac).toFloat()
        val prev = pts.last()
        val fy = min(prev.y.toDouble(), max(rem, h.pct)).toFloat()
        if (fx - prev.x >= 0.005f || abs(fy - prev.y) >= 0.5f) {
            pts.add(QuotaChartPt(fx, fy))
        }
    }
    val last = pts.last()
    if (pts.size == 1 || abs(elapsedFrac.toFloat() - last.x) > 0.005f || abs(rem.toFloat() - last.y) > 0.2f) {
        pts.add(QuotaChartPt(elapsedFrac.toFloat(), rem.toFloat()))
    } else {
        pts[pts.lastIndex] = QuotaChartPt(elapsedFrac.toFloat(), rem.toFloat())
    }

    return QuotaCycleCurve(
        cycleStart = cycleStart,
        cycleEnd = cycleEnd,
        elapsedSec = elapsedSec,
        elapsedFrac = elapsedFrac,
        remainingCycleSec = remainingCycleSec,
        points = pts,
    )
}

private data class QuotaBucketAnalytics(
    val rem: Double,
    val used: Double,
    val elapsedFrac: Double,
    val cycleStart: Instant,
    val windowSec: Double,
    val willExhaustEarly: Boolean,
    val depleteFrac: Double,
    val depleteEtaText: String,
    val apiProjectedUsd: Double,
    val points: List<QuotaChartPt>,
)

private data class QuotaChartSample(
    val frac: Float,
    val valuePct: Double,
    val uniformPct: Double,
    val isProjected: Boolean,
    val instant: Instant,
)

private fun sampleQuotaAnalytics(a: QuotaBucketAnalytics, rawFrac: Float): QuotaChartSample {
    val f = rawFrac.coerceIn(0f, 1f)
    val fd = f.toDouble()
    val uniformPct = ((1.0 - fd) * 100.0).coerceIn(0.0, 100.0)
    val instant = a.cycleStart.plusSeconds((fd * a.windowSec).toLong())
    if (fd <= a.elapsedFrac + 0.0001) {
        val pts = a.points
        var value = a.rem
        if (pts.isNotEmpty()) {
            val first = pts.first()
            val last = pts.last()
            if (f <= first.x) {
                value = first.y.toDouble()
            } else if (f >= last.x) {
                value = last.y.toDouble()
            } else {
                for (i in 1 until pts.size) {
                    val prev = pts[i - 1]
                    val cur = pts[i]
                    if (f <= cur.x) {
                        val span = cur.x - prev.x
                        val t = if (span > 0.00001f) (f - prev.x) / span else 0f
                        value = (prev.y + (cur.y - prev.y) * t).toDouble()
                        break
                    }
                }
            }
        }
        return QuotaChartSample(f, value.coerceIn(0.0, 100.0), uniformPct, false, instant)
    }
    val last = a.points.lastOrNull() ?: QuotaChartPt(a.elapsedFrac.toFloat(), a.rem.toFloat())
    val projEndX = a.depleteFrac.toFloat()
    val projEndY = if (a.willExhaustEarly) {
        0.0
    } else {
        max(0.0, 100.0 - a.used / max(0.02, a.elapsedFrac))
    }
    val value = when {
        a.willExhaustEarly && f >= projEndX -> 0.0
        projEndX > last.x + 0.0001f -> {
            val t = ((f - last.x) / (projEndX - last.x)).coerceIn(0f, 1f).toDouble()
            last.y + (projEndY - last.y) * t
        }
        else -> last.y.toDouble()
    }
    return QuotaChartSample(f, value.coerceIn(0.0, 100.0), uniformPct, true, instant)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun QuotaSettingsTab(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
) {
    QuotaBucketsSection(store = store, router = router, onError = onError)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun QuotaBucketsSection(
    store: PebbleStore,
    router: PebbleRouter,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val resCtx = remember(context, store.resolvedLang) {
        localizedResourceContext(context, store.resolvedLang)
    }
    val reducedMotion = rememberPebbleReducedMotion()
    val scope = rememberCoroutineScope()
    var byNode by remember { mutableStateOf(store.cachedHarnessQuotas()) }
    var nodeErrors by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
    var alertsAliases by remember { mutableStateOf<Map<String, String>?>(null) }
    var issuesExpanded by remember { mutableStateOf(false) }
    var hideAccounts by remember { mutableStateOf(store.quotaHideAccounts()) }
    var maskSalt by remember { mutableStateOf(Random.nextLong().let { if (it == 0L) 1L else it }) }
    var loading by remember { mutableStateOf(false) }
    var refreshing by remember { mutableStateOf(false) }

    val selfId = store.effectiveSelfHostId
    fun resolveMachines(): List<QuotaMachineTarget> {
        val byPeer = LinkedHashMap<String, QuotaMachineTarget>()
        fun appendTarget(rawId: String, rawName: String?, offline: Boolean) {
            val id = rawId.trim()
            if (id.isEmpty()) return
            val key = id.lowercase(Locale.US)
            val existing = byPeer[key]
            if (existing != null) {
                if (existing.offline && !offline) {
                    byPeer[key] = existing.copy(offline = false)
                }
                return
            }
            val cleanName = rawName?.trim()?.ifBlank { null }
                ?: byNode[id]?.peerName?.trim()?.ifBlank { null }
                ?: id
            byPeer[key] = QuotaMachineTarget(peerId = id, name = cleanName, offline = offline)
        }
        // Pass 1: online machines first.
        store.clusterStatus?.peers.orEmpty()
            .filter { it.online && it.isClientDevice != true && it.scheduleMode != "client_only" && it.id.isNotBlank() }
            .forEach { peer -> appendTarget(peer.id, peer.name, offline = false) }
        store.clusterStatus?.hosts.orEmpty()
            .filter { it.online && it.priorityTier != "client_only" && it.hostId.isNotBlank() }
            .forEach { host -> appendTarget(host.hostId, host.name, offline = false) }
        store.nodes
            .filter { it.connected == true && it.id.isNotBlank() }
            .forEach { node -> appendTarget(node.id, node.name, offline = false) }
        if (selfId.isNotEmpty() && !byPeer.containsKey(selfId.lowercase(Locale.US))) {
            val selfName = store.clusterStatus?.hosts.orEmpty()
                .firstOrNull { it.hostId.equals(selfId, ignoreCase = true) }?.name?.ifBlank { null }
                ?: store.clusterStatus?.peers.orEmpty()
                    .firstOrNull { it.id.equals(selfId, ignoreCase = true) }?.name?.ifBlank { null }
                ?: store.effectiveSelfDeviceName.ifBlank { null }
                ?: byNode[selfId]?.peerName?.ifBlank { null }
                ?: selfId
            appendTarget(selfId, selfName, offline = false)
        }
        // Pass 2: offline hosts/peers so accounts bound to offline hosts remain visible (greyed out).
        store.clusterStatus?.peers.orEmpty()
            .filter { !it.online && it.isClientDevice != true && it.scheduleMode != "client_only" && it.id.isNotBlank() }
            .forEach { peer -> appendTarget(peer.id, peer.name, offline = true) }
        store.clusterStatus?.hosts.orEmpty()
            .filter { !it.online && it.priorityTier != "client_only" && it.hostId.isNotBlank() }
            .forEach { host -> appendTarget(host.hostId, host.name, offline = true) }
        store.nodes
            .filter { it.connected != true && it.id.isNotBlank() }
            .forEach { node -> appendTarget(node.id, node.name, offline = true) }
        return byPeer.values.sortedBy { it.name.lowercase(Locale.US) }
    }

    val machines = remember(store.nodes, store.clusterStatus, store.settings?.node, selfId, byNode) {
        resolveMachines()
    }

    val nodesSig = remember(machines) { machines.joinToString(",") { "${it.peerId}:${if (it.offline) "0" else "1"}" } }

    suspend fun loadAll(fresh: Boolean) {
        if (!store.isConnected) return
        if (fresh || store.clusterStatus == null) {
            runCatching { store.fetchClusterStatus() }
        }
        val allTargets = resolveMachines()
        val targets = allTargets.filter { !it.offline }
        val hasAnyCached = allTargets.any { byNode.containsKey(it.peerId) }
        if (fresh) refreshing = true else if (!hasAnyCached) loading = true
        onError("")
        try {
            val results = coroutineScope {
                targets.map { m ->
                    async {
                        m.peerId to runCatching {
                            store.loadHarnessQuotas(fresh = fresh, peerId = m.peerId)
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

    val effectiveAliases = remember(alertsAliases, machines, byNode) {
        alertsAliases ?: buildMap {
            machines.forEach { m ->
                byNode[m.peerId]?.accountAliases?.forEach { (k, v) ->
                    if (v.isNotBlank()) put(k, v)
                }
            }
        }
    }

    val dedupView = remember(machines, byNode, nodeErrors, effectiveAliases) {
        deduplicateQuotas(
            nodes = machines.map { m ->
                QuotaNodeInput(
                    machine = m,
                    resp = byNode[m.peerId],
                    error = if (m.offline) null else nodeErrors[m.peerId],
                )
            },
            accountAliases = effectiveAliases,
        )
    }

    val onlineMachines = remember(machines) { machines.filter { !it.offline } }
    val hasAnyResp = remember(machines, byNode, nodeErrors) {
        machines.any { byNode[it.peerId] != null || (!it.offline && !nodeErrors[it.peerId].isNullOrBlank()) }
    }
    val allLoadedEmpty = !loading &&
        machines.isNotEmpty() &&
        onlineMachines.all { byNode[it.peerId] != null || !nodeErrors[it.peerId].isNullOrBlank() } &&
        dedupView.cards.isEmpty() &&
        dedupView.bottomIssues.isEmpty()

    val latestUpdatedStr = remember(machines, byNode) {
        var bestInst: Instant? = null
        var bestRaw: String? = null
        machines.forEach { m ->
            val ts = byNode[m.peerId]?.fetchedAt
            if (!ts.isNullOrBlank()) {
                val inst = ai.pebble.android.data.parseIsoInstant(ts)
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
            verticalArrangement = Arrangement.spacedBy(8.dp),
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
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (latestUpdatedStr.isNotEmpty()) {
                        Text(
                            text = store.t("quotaUpdatedAt", mapOf("time" to latestUpdatedStr)),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            fontFamily = FontFamily.Monospace,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    Text(
                        text = store.t("quotaChartToggleHint"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
                Spacer(Modifier.width(8.dp))
                IconButton(
                    onClick = {
                        val next = !hideAccounts
                        if (next) {
                            maskSalt = Random.nextLong().let { if (it == 0L) 1L else it }
                        }
                        hideAccounts = next
                        store.saveQuotaHideAccounts(next)
                    },
                ) {
                    Icon(
                        painter = painterResource(if (hideAccounts) PebbleIcons.Visibility else PebbleIcons.VisibilityOff),
                        contentDescription = store.t(if (hideAccounts) "quotaShowAccounts" else "quotaHideAccounts"),
                        tint = p.text2,
                    )
                }
                OutlinedButton(
                    enabled = !loading && !refreshing,
                    onClick = { scope.launch { loadAll(fresh = true) } },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                ) {
                    if (refreshing) {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                        Spacer(Modifier.width(6.dp))
                    }
                    Text(
                        text = store.t(if (refreshing) "quotaRefreshing" else "quotaRefresh"),
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        }
    }

    QuotaAlertsCard(
        store = store,
        aliasTargets = dedupView.aliasTargets,
        onOpenNotifications = { router.requestSelectSettingsTab(SettingsTab.CHAT) },
        onAliasesChanged = { alertsAliases = it },
    )

    if (loading && !hasAnyResp) {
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
                OutlinedButton(
                    onClick = {
                        router.openDeviceHost("__self__", DevicesHostSubTab.NODE)
                    },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                ) {
                    Text(store.t("quotaOpenModels"), fontSize = PebbleFont.caption, maxLines = 1, softWrap = false)
                }
            }
        }
    } else {
        dedupView.cards.forEach { card ->
            key(card.dedupKey) {
                SectionCard {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .alpha(if (card.allOffline) 0.62f else 1f)
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = card.label,
                                        color = p.text,
                                        fontSize = PebbleFont.cardTitle,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    val plan = card.plan.orEmpty().trim()
                                    if (plan.isNotEmpty()) {
                                        Text(
                                            text = plan.uppercase(Locale.US),
                                            color = p.mute,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            softWrap = false,
                                        )
                                    }
                                }
                                if (card.displayAccount.isNotEmpty()) {
                                    QuotaAccountText(
                                        raw = card.displayAccount,
                                        hidden = hideAccounts,
                                        salt = maskSalt,
                                        hiddenLabel = store.t("quotaAccountHidden"),
                                        color = p.mute,
                                    )
                                }
                                if (!card.unaliasedHostName.isNullOrBlank()) {
                                    Text(
                                        text = resCtx.getString(R.string.quota_source_host, card.unaliasedHostName),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            Spacer(Modifier.width(8.dp))
                            Column(
                                horizontalAlignment = Alignment.End,
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                if (card.allOffline) {
                                    SemanticStatusLabel(
                                        text = store.t("quotaHostOffline", mapOf("host" to card.offlineHostNames.joinToString(", "))),
                                        color = p.mute,
                                    )
                                } else {
                                    SemanticStatusLabel(text = store.t("quotaStatusReady"), color = p.sageInk)
                                }
                                if (card.sourceHosts.size > 1) {
                                    Text(
                                        text = resCtx.getString(R.string.quota_shared_hosts, card.sourceHosts.size),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        softWrap = false,
                                    )
                                }
                            }
                        }

                        card.groups.forEachIndexed { gIdx, group ->
                            if (gIdx > 0) CardDivider()
                            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                if (card.groups.size > 1 || !group.description.isNullOrBlank()) {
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
                                group.buckets.forEachIndexed { bIdx, bucket ->
                                    key(group.id ?: group.name, bucket.id.ifBlank { "${bucket.label}-$bIdx" }) {
                                        QuotaBucketRow(
                                            store = store,
                                            bucket = bucket,
                                            harnessId = card.harnessId,
                                            plan = card.plan,
                                            groupName = group.name,
                                            reducedMotion = reducedMotion,
                                        )
                                    }
                                }
                            }
                        }

                        card.credits?.let { credits ->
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

                        if (card.partialIssues.isNotEmpty()) {
                            CardDivider()
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                card.partialIssues.forEach { issue ->
                                    val isRelogin = issue.status == "needs_login"
                                    val dotColor = if (isRelogin) p.busyInk else p.danger
                                    val summary = if (isRelogin) {
                                        resCtx.getString(R.string.quota_partial_issue_relogin, issue.hostName)
                                    } else {
                                        resCtx.getString(R.string.quota_partial_issue_error, issue.hostName)
                                    }
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.Top,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Box(
                                            modifier = Modifier
                                                .padding(top = 5.dp)
                                                .size(6.dp)
                                                .clip(CircleShape)
                                                .background(dotColor),
                                        )
                                        Column(
                                            modifier = Modifier.weight(1f),
                                            verticalArrangement = Arrangement.spacedBy(2.dp),
                                        ) {
                                            Text(
                                                text = summary,
                                                color = dotColor,
                                                fontSize = PebbleFont.caption,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (!issue.error.isNullOrBlank() && !isRelogin) {
                                                Text(
                                                    text = issue.error,
                                                    color = p.mute,
                                                    fontSize = PebbleFont.caption,
                                                    maxLines = 2,
                                                    overflow = TextOverflow.Ellipsis,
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

        if (dedupView.bottomIssues.isNotEmpty()) {
            val allNeedsLogin = dedupView.bottomIssues.all {
                it is QuotaBottomIssue.EngineIssue && it.status == "needs_login"
            }
            val summaryText = if (allNeedsLogin) {
                val hostCount = dedupView.bottomIssues.map { it.peerId.lowercase(Locale.US) }.distinct().size
                if (hostCount == 1) {
                    resCtx.getString(R.string.quota_issues_relogin_one)
                } else {
                    resCtx.getString(R.string.quota_issues_relogin_many, hostCount)
                }
            } else {
                val issueCount = dedupView.bottomIssues.size
                if (issueCount == 1) {
                    resCtx.getString(R.string.quota_issues_summary_one)
                } else {
                    resCtx.getString(R.string.quota_issues_summary_many, issueCount)
                }
            }
            val summaryDotColor = if (allNeedsLogin) p.busyInk else p.danger

            SectionCard {
                Column(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clickable { issuesExpanded = !issuesExpanded }
                            .padding(horizontal = 16.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(
                            painter = painterResource(if (issuesExpanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(18.dp),
                        )
                        Box(
                            modifier = Modifier
                                .size(6.dp)
                                .clip(CircleShape)
                                .background(summaryDotColor),
                        )
                        Text(
                            text = summaryText,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = resCtx.getString(
                                if (issuesExpanded) R.string.quota_issues_collapse else R.string.quota_issues_expand,
                            ),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }

                    AnimatedVisibility(
                        visible = issuesExpanded,
                        enter = expandVertically(animationSpec = PebbleMotion.panelTween(reducedMotion)) + fadeIn(PebbleMotion.fastTween(reducedMotion)),
                        exit = shrinkVertically(animationSpec = PebbleMotion.panelTween(reducedMotion)) + fadeOut(PebbleMotion.fastTween(reducedMotion)),
                    ) {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            CardDivider()
                            Column(
                                modifier = Modifier.fillMaxWidth().padding(16.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                dedupView.bottomIssues.forEachIndexed { idx, issue ->
                                    if (idx > 0) CardDivider()
                                    val (statusLabel, statusColor) = when (issue.status) {
                                        "needs_login" -> store.t("quotaStatusNeedsLogin") to p.busyInk
                                        "error" -> store.t("quotaStatusError") to p.danger
                                        else -> store.t("quotaStatusUnsupported") to p.mute
                                    }
                                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                        Row(
                                            modifier = Modifier.fillMaxWidth(),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.SpaceBetween,
                                        ) {
                                            Column(
                                                modifier = Modifier.weight(1f),
                                                verticalArrangement = Arrangement.spacedBy(2.dp),
                                            ) {
                                                val title = when (issue) {
                                                    is QuotaBottomIssue.HostError -> issue.hostName
                                                    is QuotaBottomIssue.EngineIssue -> "${issue.hostName} · ${issue.harnessLabel}"
                                                }
                                                Text(
                                                    text = title,
                                                    color = p.text,
                                                    fontSize = PebbleFont.body,
                                                    fontWeight = FontWeight.Medium,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (issue is QuotaBottomIssue.EngineIssue && !issue.account.isNullOrBlank()) {
                                                    QuotaAccountText(
                                                        raw = issue.account,
                                                        hidden = hideAccounts,
                                                        salt = maskSalt,
                                                        hiddenLabel = store.t("quotaAccountHidden"),
                                                        color = p.mute,
                                                    )
                                                }
                                            }
                                            Spacer(Modifier.width(8.dp))
                                            SemanticStatusLabel(text = statusLabel, color = statusColor)
                                        }
                                        if (!issue.error.isNullOrBlank()) {
                                            Text(
                                                text = issue.error!!,
                                                color = if (issue.status == "error") p.danger else p.mute,
                                                fontSize = PebbleFont.caption,
                                                maxLines = 3,
                                                overflow = TextOverflow.Ellipsis,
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
}

@Composable
private fun QuotaAccountText(
    raw: String,
    hidden: Boolean,
    salt: Long,
    hiddenLabel: String,
    color: Color,
) {
    val display = remember(raw, hidden, salt) {
        if (hidden) scrambleQuotaAccount(raw, salt) else raw
    }
    Text(
        text = display,
        color = color,
        fontSize = PebbleFont.caption,
        fontFamily = FontFamily.Monospace,
        maxLines = 1,
        overflow = TextOverflow.Ellipsis,
        modifier = if (hidden) {
            Modifier
                .blur(4.5.dp)
                .alpha(0.78f)
                .semantics { contentDescription = hiddenLabel }
        } else {
            Modifier
        },
    )
}

@Composable
private fun SemanticStatusLabel(text: String, color: Color) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Box(
            modifier = Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(color),
        )
        Text(
            text = text,
            color = color,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            softWrap = false,
        )
    }
}

@Composable
private fun QuotaBucketRow(
    store: PebbleStore,
    bucket: QuotaBucket,
    harnessId: String,
    plan: String?,
    groupName: String,
    reducedMotion: Boolean,
) {
    val p = LocalPalette.current
    val rem = (bucket.remainingPercent ?: 0.0).roundToInt().coerceIn(0, 100)
    val valueColor = when {
        bucket.disabled -> p.mute
        rem <= 10 -> p.quotaLowInk
        rem <= 30 -> p.quotaWarnInk
        else -> p.quotaOkInk
    }
    val barColor = when {
        bucket.disabled -> p.s3
        rem <= 10 -> p.quotaLow
        rem <= 30 -> p.quotaWarn
        else -> p.quotaOk
    }
    val analytics = remember(bucket, harnessId, plan, groupName) {
        computeBucketAnalytics(bucket, harnessId, plan, groupName, store)
    }
    var chartOpen by remember { mutableStateOf(false) }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = 2.dp),
        verticalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .then(
                    if (analytics != null) {
                        Modifier
                            .heightIn(min = 48.dp)
                            .clickable { chartOpen = !chartOpen }
                    } else {
                        Modifier
                    }
                ),
            verticalArrangement = Arrangement.spacedBy(5.dp),
        ) {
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
                    maxLines = 1,
                    softWrap = false,
                )
                if (analytics != null) {
                    Spacer(Modifier.width(4.dp))
                    Icon(
                        painter = painterResource(PebbleIcons.ChevronRight),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier
                            .size(14.dp)
                            .rotate(if (chartOpen) 90f else 0f),
                    )
                }
            }
            LinearProgressIndicator(
                progress = { if (bucket.disabled) 0f else rem / 100f },
                modifier = Modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(999.dp)),
                color = barColor,
                trackColor = p.s2,
            )
            val resetText = remember(bucket.resetAt) { formatResetTime(bucket.resetAt, store) }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = if (resetText.isNotEmpty()) store.t("quotaResetAt", mapOf("time" to resetText)) else "",
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    modifier = Modifier.weight(1f),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (analytics != null) {
                    Spacer(Modifier.width(8.dp))
                    Text(
                        text = "${analytics.depleteEtaText} · ${store.t("quotaApiEstimate", mapOf("amount" to formatUsd(analytics.apiProjectedUsd)))}",
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontFamily = FontFamily.Monospace,
                        maxLines = 1,
                    )
                }
            }
        }

        if (analytics != null) {
            AnimatedVisibility(
                visible = chartOpen,
                enter = expandVertically(animationSpec = PebbleMotion.panelTween(reducedMotion)) + fadeIn(PebbleMotion.fastTween(reducedMotion)),
                exit = shrinkVertically(animationSpec = PebbleMotion.panelTween(reducedMotion)) + fadeOut(PebbleMotion.fastTween(reducedMotion)),
            ) {
                QuotaBurnChart(store = store, analytics = analytics, lineColor = barColor, inkColor = valueColor)
            }
        }
    }
}

@Composable
private fun QuotaBurnChart(
    store: PebbleStore,
    analytics: QuotaBucketAnalytics,
    lineColor: Color,
    inkColor: Color,
) {
    val p = LocalPalette.current
    val density = LocalDensity.current
    val padLDp = 36.dp
    val padRDp = 8.dp
    val padTDp = 8.dp
    val padBDp = 8.dp
    val padLPx = with(density) { padLDp.toPx() }
    val padRPx = with(density) { padRDp.toPx() }
    val padTPx = with(density) { padTDp.toPx() }
    val padBPx = with(density) { padBDp.toPx() }
    var hoverFrac by remember { mutableStateOf<Float?>(null) }
    val sample = hoverFrac?.let { sampleQuotaAnalytics(analytics, it) }

    Column(
        modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(modifier = Modifier.width(12.dp).height(2.dp).background(lineColor))
                    Text(store.t("quotaChartActual"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                }
                Row(
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Canvas(modifier = Modifier.width(12.dp).height(4.dp)) {
                        drawLine(
                            color = p.mute,
                            start = Offset(0f, size.height / 2f),
                            end = Offset(size.width, size.height / 2f),
                            strokeWidth = 3f,
                            pathEffect = PathEffect.dashPathEffect(floatArrayOf(6f, 4f), 0f),
                        )
                    }
                    Text(store.t("quotaChartUniform"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 1)
                }
            }
            Spacer(Modifier.width(8.dp))
            if (sample != null) {
                val pctInt = sample.valuePct.roundToInt()
                val paceInt = sample.uniformPct.roundToInt()
                val timeStr = remember(sample.instant) {
                    quotaResetTimeFormatter.format(sample.instant.atZone(ZoneId.systemDefault()))
                }
                val valText = if (sample.isProjected) {
                    store.t("quotaChartEstPct", mapOf("pct" to pctInt))
                } else {
                    "$pctInt%"
                }
                Text(
                    text = "$timeStr · $valText · ${store.t("quotaChartPacePct", mapOf("pct" to paceInt))}",
                    color = if (sample.isProjected && analytics.willExhaustEarly) p.quotaWarnInk else inkColor,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            } else {
                Text(
                    text = store.t("quotaChartHoverHint"),
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }

        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(136.dp)
                .pointerInput(analytics) {
                    awaitPointerEventScope {
                        while (true) {
                            val event = awaitPointerEvent()
                            val change = event.changes.firstOrNull()
                            val plotW = (size.width - padLPx - padRPx).coerceAtLeast(1f)
                            when (event.type) {
                                PointerEventType.Enter,
                                PointerEventType.Move,
                                PointerEventType.Press -> {
                                    if (change != null) {
                                        hoverFrac = ((change.position.x - padLPx) / plotW).coerceIn(0f, 1f)
                                    }
                                }
                                PointerEventType.Exit,
                                PointerEventType.Release -> {
                                    hoverFrac = null
                                }
                                else -> Unit
                            }
                        }
                    }
                },
        ) {
            Canvas(modifier = Modifier.fillMaxSize()) {
                val plotW = (size.width - padLPx - padRPx).coerceAtLeast(1f)
                val plotH = (size.height - padTPx - padBPx).coerceAtLeast(1f)

                fun ptX(f: Float): Float = padLPx + f.coerceIn(0f, 1f) * plotW
                fun ptY(pct: Float): Float = padTPx + (1f - pct.coerceIn(0f, 100f) / 100f) * plotH

                val gridDash = PathEffect.dashPathEffect(floatArrayOf(4f, 6f), 0f)
                drawLine(color = p.s2, start = Offset(padLPx, ptY(100f)), end = Offset(size.width - padRPx, ptY(100f)), strokeWidth = 1.5f, pathEffect = gridDash)
                drawLine(color = p.s2, start = Offset(padLPx, ptY(50f)), end = Offset(size.width - padRPx, ptY(50f)), strokeWidth = 1.5f, pathEffect = gridDash)
                drawLine(color = p.s2, start = Offset(padLPx, ptY(0f)), end = Offset(size.width - padRPx, ptY(0f)), strokeWidth = 1.5f)
                drawLine(
                    color = p.s3.copy(alpha = 0.65f),
                    start = Offset(ptX(analytics.elapsedFrac.toFloat()), ptY(100f)),
                    end = Offset(ptX(analytics.elapsedFrac.toFloat()), ptY(0f)),
                    strokeWidth = 1.5f,
                    pathEffect = PathEffect.dashPathEffect(floatArrayOf(4f, 6f), 0f),
                )

                drawLine(
                    color = p.mute.copy(alpha = 0.75f),
                    start = Offset(ptX(0f), ptY(100f)),
                    end = Offset(ptX(1f), ptY(0f)),
                    strokeWidth = 2.2f,
                    pathEffect = PathEffect.dashPathEffect(floatArrayOf(10f, 7f), 0f),
                )

                val pts = analytics.points
                if (pts.isNotEmpty()) {
                    val linePath = Path().apply {
                        moveTo(ptX(pts.first().x), ptY(pts.first().y))
                        pts.drop(1).forEach { pt -> lineTo(ptX(pt.x), ptY(pt.y)) }
                    }
                    val last = pts.last()
                    val areaPath = Path().apply {
                        addPath(linePath)
                        lineTo(ptX(last.x), ptY(0f))
                        lineTo(ptX(0f), ptY(0f))
                        close()
                    }
                    drawPath(path = areaPath, color = lineColor.copy(alpha = 0.14f))
                    drawPath(
                        path = linePath,
                        color = lineColor,
                        style = Stroke(width = 4f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )

                    if (analytics.rem > 0.5 && analytics.elapsedFrac < 0.99) {
                        val projEndX = ptX(analytics.depleteFrac.toFloat())
                        val projEndY = if (analytics.willExhaustEarly) {
                            ptY(0f)
                        } else {
                            ptY(max(0.0, 100.0 - analytics.used / max(0.02, analytics.elapsedFrac)).toFloat())
                        }
                        val projColor = if (analytics.willExhaustEarly) p.quotaWarn else lineColor
                        drawLine(
                            color = projColor.copy(alpha = 0.85f),
                            start = Offset(ptX(last.x), ptY(last.y)),
                            end = Offset(projEndX, projEndY),
                            strokeWidth = 2.8f,
                            pathEffect = PathEffect.dashPathEffect(floatArrayOf(7f, 7f), 0f),
                        )
                        if (analytics.willExhaustEarly) {
                            drawCircle(color = p.quotaWarn, radius = 6f, center = Offset(projEndX, projEndY))
                        }
                    }
                    drawCircle(color = lineColor, radius = 7f, center = Offset(ptX(last.x), ptY(last.y)))
                }

                if (sample != null) {
                    val sx = ptX(sample.frac)
                    val sy = ptY(sample.valuePct.toFloat())
                    val uy = ptY(sample.uniformPct.toFloat())
                    drawLine(
                        color = p.text2.copy(alpha = 0.5f),
                        start = Offset(sx, padTPx),
                        end = Offset(sx, size.height - padBPx),
                        strokeWidth = 2f,
                        pathEffect = PathEffect.dashPathEffect(floatArrayOf(6f, 4f), 0f),
                    )
                    drawCircle(color = p.mute, radius = 5f, center = Offset(sx, uy))
                    val ringColor = if (sample.isProjected && analytics.willExhaustEarly) p.quotaWarn else lineColor
                    drawCircle(color = ringColor.copy(alpha = 0.24f), radius = 12f, center = Offset(sx, sy))
                    drawCircle(color = ringColor, radius = 7.2f, center = Offset(sx, sy))
                }
            }

            Column(
                modifier = Modifier
                    .width(padLDp - 6.dp)
                    .fillMaxHeight(),
                verticalArrangement = Arrangement.SpaceBetween,
                horizontalAlignment = Alignment.End,
            ) {
                Text("100%", color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
                Text("50%", color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
                Text("0%", color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
            }
        }

        val nowLabelFrac = analytics.elapsedFrac.toFloat().coerceIn(0.12f, 0.88f)
        Box(
            modifier = Modifier.fillMaxWidth().padding(start = padLDp, end = padRDp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(store.t("quotaChartStart"), color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
                Text(store.t("quotaChartReset"), color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
            }
            Row(modifier = Modifier.fillMaxWidth()) {
                Spacer(modifier = Modifier.weight(nowLabelFrac))
                Text(store.t("quotaChartNow"), color = p.mute, fontSize = PebbleFont.caption, fontFamily = FontFamily.Monospace)
                Spacer(modifier = Modifier.weight((1f - nowLabelFrac).coerceAtLeast(0.01f)))
            }
        }
    }
}

private fun computeBucketAnalytics(
    b: QuotaBucket,
    harnessId: String,
    plan: String?,
    groupName: String,
    store: PebbleStore,
): QuotaBucketAnalytics? {
    val rawRem = b.remainingPercent ?: return null
    if (b.disabled) return null
    val rem = rawRem.coerceIn(0.0, 100.0)
    val used = (100.0 - rem).coerceIn(0.0, 100.0)
    val winMins = inferWindowMinutes(b)
    val windowSec = winMins * 60.0
    val now = Instant.now()
    val curve = computeQuotaCycleCurve(
        history = b.history,
        rem = rem,
        resetAt = b.resetAt?.let { ai.pebble.android.data.parseIsoInstant(it) },
        windowSec = windowSec,
        now = now,
    )
    val cycleStart = curve.cycleStart
    val elapsedSec = curve.elapsedSec
    val elapsedFrac = curve.elapsedFrac
    val remainingCycleSec = curve.remainingCycleSec
    val pts = curve.points

    var willExhaustEarly = false
    var depleteFrac = 1.0
    var depleteEtaText = store.t("quotaChartAmple")

    if (rem <= 0.5) {
        willExhaustEarly = true
        depleteFrac = elapsedFrac
        depleteEtaText = store.t("quotaChartDepleted")
    } else if (used >= 1.0) {
        val projDepleteSec = (rem / used) * elapsedSec
        val totalBurnFrac = elapsedFrac + projDepleteSec / windowSec
        if (projDepleteSec < remainingCycleSec) {
            willExhaustEarly = true
            depleteFrac = totalBurnFrac.coerceIn(elapsedFrac, 1.0)
            depleteEtaText = store.t("quotaChartDepleteIn", mapOf("time" to formatDurationMinutes(projDepleteSec / 60.0, store)))
        } else {
            depleteFrac = 1.0
            depleteEtaText = store.t("quotaChartLastsCycle")
        }
    }

    val refUsd = estimateWindowApiRefUsd(harnessId, plan, groupName, winMins)
    val apiUsedUsd = refUsd * (used / 100.0)
    val apiProjectedUsd = if (used >= 1.0 && elapsedFrac >= 0.02) {
        min(refUsd * 4.0, apiUsedUsd / elapsedFrac)
    } else {
        apiUsedUsd
    }

    return QuotaBucketAnalytics(
        rem = rem,
        used = used,
        elapsedFrac = elapsedFrac,
        cycleStart = cycleStart,
        windowSec = windowSec,
        willExhaustEarly = willExhaustEarly,
        depleteFrac = depleteFrac,
        depleteEtaText = depleteEtaText,
        apiProjectedUsd = apiProjectedUsd,
        points = pts,
    )
}

private fun inferWindowMinutes(b: QuotaBucket): Int {
    val wm = b.windowMinutes
    if (wm != null && wm > 0) return wm
    val w = b.window.orEmpty().lowercase(Locale.US).trim()
    val l = b.label.lowercase(Locale.US)
    if (w == "5h" || w == "5_hour" || l.contains("5-hour") || l.contains("five hour")) return 300
    if (w == "weekly" || w == "7d" || l.contains("weekly") || l.contains("7-day")) return 10080
    if (w == "monthly" || w == "30d" || l.contains("monthly")) return 43200
    if (w == "daily" || w == "24h" || l.contains("daily")) return 1440
    return 10080
}

private fun estimateWindowApiRefUsd(harnessId: String, plan: String?, groupName: String, windowMinutes: Int): Double {
    val hid = harnessId.lowercase(Locale.US)
    val pl = plan.orEmpty().lowercase(Locale.US)
    val gn = groupName.lowercase(Locale.US)
    if (hid == "codex") {
        val monthly = when {
            pl.contains("pro") -> 300.0
            pl.contains("free") -> 15.0
            else -> 60.0
        }
        return when {
            windowMinutes >= 40000 -> monthly
            windowMinutes >= 9000 -> monthly * 0.25
            else -> max(3.0, monthly * 0.06)
        }
    }
    if (hid == "agy") {
        val isClaudeOrGpt = gn.contains("claude") || gn.contains("gpt")
        return if (windowMinutes >= 9000) {
            if (isClaudeOrGpt) 80.0 else 60.0
        } else {
            if (isClaudeOrGpt) 20.0 else 15.0
        }
    }
    if (hid == "claude") {
        return if (windowMinutes >= 9000) 75.0 else 18.0
    }
    return when {
        windowMinutes >= 40000 -> 100.0
        windowMinutes >= 9000 -> 50.0
        else -> 12.0
    }
}

private fun formatUsd(v: Double): String {
    return if (v >= 10.0) {
        String.format(Locale.US, "$%.0f", v)
    } else {
        String.format(Locale.US, "$%.1f", v)
    }
}

private fun formatDurationMinutes(rawMins: Double, store: PebbleStore): String {
    val mins = max(1L, rawMins.roundToInt().toLong())
    return when {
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
}

private fun formatCredits(c: QuotaCreditBalance, store: PebbleStore): String {
    if (c.unlimited) return store.t("quotaUnlimited")
    val cur = if (!c.currency.isNullOrBlank()) "${c.currency} " else ""
    if (c.used != null && c.limit != null) {
        return "$cur${ai.pebble.android.data.formatFixed2(c.used)} / ${ai.pebble.android.data.formatFixed2(c.limit)}"
    }
    if (c.balance != null) {
        return "$cur${ai.pebble.android.data.formatFixed2(c.balance)}"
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
            formatDurationMinutes(diff.toMinutes().toDouble(), store)
        } else {
            ""
        }
        val formatted = quotaResetTimeFormatter.format(inst.atZone(ZoneId.systemDefault()))
        if (rel.isNotEmpty()) "$rel · $formatted" else formatted
    }.getOrDefault("")
}
