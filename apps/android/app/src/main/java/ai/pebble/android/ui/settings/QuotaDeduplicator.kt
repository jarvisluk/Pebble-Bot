package ai.pebble.android.ui.settings

import ai.pebble.android.data.HarnessQuota
import ai.pebble.android.data.HarnessQuotasResp
import ai.pebble.android.data.QuotaBucket
import ai.pebble.android.data.QuotaCreditBalance
import ai.pebble.android.data.QuotaGroup
import ai.pebble.android.data.QuotaHistoryPoint
import ai.pebble.android.data.parseIsoInstant
import java.time.Instant
import java.util.Locale

internal data class QuotaMachineTarget(
    val peerId: String,
    val name: String,
    val offline: Boolean = false,
)

internal data class QuotaNodeInput(
    val machine: QuotaMachineTarget,
    val resp: HarnessQuotasResp?,
    val error: String? = null,
)

internal data class QuotaAccountIdentity(
    val dedupKey: String,
    val displayAccount: String,
    val isAttributed: Boolean,
    val hasAutomaticIdentity: Boolean,
    val unaliasedHostName: String?,
)

internal data class QuotaHostIssue(
    val peerId: String,
    val hostName: String,
    val harnessId: String,
    val harnessLabel: String,
    val status: String,
    val error: String?,
)

internal data class DeduplicatedQuotaCard(
    val dedupKey: String,
    val harnessId: String,
    val label: String,
    val plan: String?,
    val displayAccount: String,
    val unaliasedHostName: String?,
    val sourceHosts: List<QuotaMachineTarget>,
    val allOffline: Boolean = false,
    val offlineHostNames: List<String> = emptyList(),
    val groups: List<QuotaGroup>,
    val credits: QuotaCreditBalance?,
    val fetchedAt: String?,
    val partialIssues: List<QuotaHostIssue>,
)

internal sealed interface QuotaBottomIssue {
    val peerId: String
    val hostName: String
    val status: String
    val error: String?

    data class HostError(
        override val peerId: String,
        override val hostName: String,
        override val error: String,
    ) : QuotaBottomIssue {
        override val status: String = "error"
    }

    data class EngineIssue(
        override val peerId: String,
        override val hostName: String,
        val harnessId: String,
        val harnessLabel: String,
        val account: String?,
        override val status: String,
        override val error: String?,
    ) : QuotaBottomIssue
}

internal data class DeduplicatedQuotaView(
    val cards: List<DeduplicatedQuotaCard>,
    val bottomIssues: List<QuotaBottomIssue>,
    val aliasTargets: List<QuotaAlertAliasTarget>,
)

private const val QUOTA_RESET_ROLLOVER_TOLERANCE_SEC = 300L

private val canonicalHarnessRank = mapOf(
    "codex" to 0,
    "claude" to 1,
    "agy" to 2,
    "grok" to 3,
    "dsh" to 4,
)

internal fun looksLikeQuotaEmail(raw: String): Boolean {
    val s = raw.trim()
    if (s.isEmpty() || s.any { it.isWhitespace() }) return false
    val at = s.indexOf('@')
    if (at <= 0 || at != s.lastIndexOf('@')) return false
    val domain = s.substring(at + 1)
    val dot = domain.indexOf('.')
    return dot > 0 && dot < domain.length - 1
}

private fun stripQuotaHostPrefix(raw: String): String {
    val s = raw.trim()
    return if (s.lowercase(Locale.US).startsWith("host:")) s.substring(5).trim() else s
}

internal fun lookupQuotaAccountAlias(
    aliases: Map<String, String>,
    peerId: String,
    harnessId: String,
): String {
    if (aliases.isEmpty()) return ""
    val p = peerId.trim()
    val barePeer = stripQuotaHostPrefix(p)
    val hRaw = harnessId.trim()
    val hNorm = hRaw.lowercase(Locale.US)
    if (barePeer.isEmpty() || hNorm.isEmpty()) return ""
    aliases["$p:$hNorm"]?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    if (hRaw != hNorm) {
        aliases["$p:$hRaw"]?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    }
    if (barePeer != p) {
        aliases["$barePeer:$hNorm"]?.trim()?.takeIf { it.isNotEmpty() }?.let { return it }
    }
    val targetLower = "${barePeer.lowercase(Locale.US)}:$hNorm"
    for ((k, v) in aliases) {
        if (stripQuotaHostPrefix(k).lowercase(Locale.US) == targetLower) {
            val trimmed = v.trim()
            if (trimmed.isNotEmpty()) return trimmed
        }
    }
    return ""
}

internal fun looksLikeQuotaSecretToken(raw: String): Boolean {
    val s = raw.trim().lowercase(Locale.US)
    if (s.isEmpty()) return false
    return s.startsWith("sk-") ||
        s.startsWith("xai-") ||
        s.startsWith("pk-") ||
        s.startsWith("rk-") ||
        s.startsWith("ghp_") ||
        s.startsWith("gho_") ||
        s.startsWith("gsk_") ||
        s.startsWith("aiza") ||
        s.startsWith("bearer ")
}

internal fun resolveQuotaAccountIdentity(
    harnessId: String,
    peerId: String,
    hostName: String,
    rawAccount: String?,
    accountAliases: Map<String, String>,
): QuotaAccountIdentity {
    val h = harnessId.trim().lowercase(Locale.US)
    val p = peerId.trim()
    val pLower = p.lowercase(Locale.US)
    val cleanHost = hostName.trim().ifBlank { p }
    val rawTrimmed = rawAccount.orEmpty().trim()
    val acct = if (looksLikeQuotaSecretToken(rawTrimmed)) "" else rawTrimmed
    val alias = lookupQuotaAccountAlias(accountAliases, p, harnessId)

    when (h) {
        "agy", "codex" -> {
            if (acct.isNotEmpty()) {
                val norm = acct.lowercase(Locale.US)
                return QuotaAccountIdentity(
                    dedupKey = "$h|acct|$norm",
                    displayAccount = alias.ifEmpty { acct },
                    isAttributed = true,
                    hasAutomaticIdentity = true,
                    unaliasedHostName = null,
                )
            }
        }
        "grok" -> {
            if (acct.lowercase(Locale.US).startsWith("team:")) {
                val teamId = acct.substring(5).trim()
                if (teamId.isNotEmpty()) {
                    return QuotaAccountIdentity(
                        dedupKey = "$h|team:${teamId.lowercase(Locale.US)}",
                        displayAccount = alias.ifEmpty { acct },
                        isAttributed = true,
                        hasAutomaticIdentity = true,
                        unaliasedHostName = null,
                    )
                }
            }
        }
    }

    if (looksLikeQuotaEmail(acct)) {
        val norm = acct.lowercase(Locale.US)
        return QuotaAccountIdentity(
            dedupKey = "$h|acct|$norm",
            displayAccount = alias.ifEmpty { acct },
            isAttributed = true,
            hasAutomaticIdentity = true,
            unaliasedHostName = null,
        )
    }

    if (alias.isNotEmpty()) {
        return QuotaAccountIdentity(
            dedupKey = "$h|alias|${alias.lowercase(Locale.US)}",
            displayAccount = alias,
            isAttributed = true,
            hasAutomaticIdentity = false,
            unaliasedHostName = null,
        )
    }

    return QuotaAccountIdentity(
        dedupKey = "$h|host|$pLower",
        displayAccount = "",
        isAttributed = false,
        hasAutomaticIdentity = false,
        unaliasedHostName = cleanHost,
    )
}

private data class QuotaObservation(
    val machine: QuotaMachineTarget,
    val quota: HarnessQuota,
    val identity: QuotaAccountIdentity,
    val fetchedAtInstant: Instant?,
    val fetchedAtRaw: String?,
)

private fun effectiveFetchedAt(q: HarnessQuota, resp: HarnessQuotasResp?): Pair<String?, Instant?> {
    val qRaw = q.fetchedAt?.trim()?.ifBlank { null }
    if (qRaw != null) {
        val inst = parseIsoInstant(qRaw)
        if (inst != null) return qRaw to inst
    }
    val rRaw = resp?.fetchedAt?.trim()?.ifBlank { null }
    if (rRaw != null) {
        val inst = parseIsoInstant(rRaw)
        if (inst != null) return rRaw to inst
    }
    return (qRaw ?: rRaw) to null
}

private fun allBucketsSynthetic(q: HarnessQuota): Boolean {
    val buckets = q.groups.orEmpty().flatMap { it.buckets }
    return buckets.isNotEmpty() && buckets.all { it.syntheticReset }
}

private fun anyBucketSynthetic(q: HarnessQuota): Boolean {
    val buckets = q.groups.orEmpty().flatMap { it.buckets }
    return buckets.any { it.syntheticReset }
}

private fun compareObservationPriority(a: QuotaObservation, b: QuotaObservation): Int {
    // Positive result means `a` has higher priority than `b`.
    if (a.machine.offline != b.machine.offline) return if (!a.machine.offline) 1 else -1

    val aOk = a.quota.status == "ok"
    val bOk = b.quota.status == "ok"
    if (aOk != bOk) return if (aOk) 1 else -1

    val aAllSyn = allBucketsSynthetic(a.quota)
    val bAllSyn = allBucketsSynthetic(b.quota)
    if (aAllSyn != bAllSyn) return if (!aAllSyn) 1 else -1

    val aAnySyn = anyBucketSynthetic(a.quota)
    val bAnySyn = anyBucketSynthetic(b.quota)
    if (aAnySyn != bAnySyn) return if (!aAnySyn) 1 else -1

    val aTime = a.fetchedAtInstant ?: Instant.MIN
    val bTime = b.fetchedAtInstant ?: Instant.MIN
    val timeCmp = aTime.compareTo(bTime)
    if (timeCmp != 0) return timeCmp

    val aHasData = !a.quota.groups.isNullOrEmpty() || a.quota.credits != null
    val bHasData = !b.quota.groups.isNullOrEmpty() || b.quota.credits != null
    if (aHasData != bHasData) return if (aHasData) 1 else -1

    return b.machine.peerId.lowercase(Locale.US).compareTo(a.machine.peerId.lowercase(Locale.US))
}

private fun compareBucketCandidatePriority(
    obsA: QuotaObservation,
    bucketA: QuotaBucket,
    obsB: QuotaObservation,
    bucketB: QuotaBucket,
): Int {
    // Positive result means `A` has higher priority than `B`.
    if (bucketA.syntheticReset != bucketB.syntheticReset) {
        return if (!bucketA.syntheticReset) 1 else -1
    }
    val timeA = obsA.fetchedAtInstant ?: Instant.MIN
    val timeB = obsB.fetchedAtInstant ?: Instant.MIN
    val timeCmp = timeA.compareTo(timeB)
    if (timeCmp != 0) return timeCmp

    val resetA = !bucketA.resetAt.isNullOrBlank()
    val resetB = !bucketB.resetAt.isNullOrBlank()
    if (resetA != resetB) return if (resetA) 1 else -1

    val hasRemA = bucketA.remainingPercent != null
    val hasRemB = bucketB.remainingPercent != null
    if (hasRemA != hasRemB) return if (hasRemA) 1 else -1

    return obsB.machine.peerId.lowercase(Locale.US).compareTo(obsA.machine.peerId.lowercase(Locale.US))
}

internal fun mergeQuotaHistoryPoints(
    candidates: List<Pair<QuotaBucket, Instant?>>,
    winningResetAt: Instant?,
): List<QuotaHistoryPoint>? {
    data class TimedPoint(val inst: Instant, val rawTs: String, val rem: Double)

    val collected = mutableListOf<TimedPoint>()
    for ((bucket, _) in candidates) {
        if (bucket.syntheticReset) continue
        if (winningResetAt != null) {
            val bReset = bucket.resetAt?.let { parseIsoInstant(it) }
            if (bReset != null && bReset.isBefore(winningResetAt.minusSeconds(QUOTA_RESET_ROLLOVER_TOLERANCE_SEC))) {
                continue
            }
        }
        for (pt in bucket.history.orEmpty()) {
            val ts = pt.ts.trim()
            val inst = parseIsoInstant(ts) ?: continue
            if (pt.remainingPercent.isNaN()) continue
            val pct = pt.remainingPercent.coerceIn(0.0, 100.0)
            collected.add(TimedPoint(inst = inst, rawTs = ts, rem = pct))
        }
    }
    if (collected.isEmpty()) return null

    collected.sortWith(compareBy<TimedPoint> { it.inst }.thenBy { it.rem })

    val merged = ArrayList<QuotaHistoryPoint>(collected.size)
    var lastEpochSec = Long.MIN_VALUE
    for (pt in collected) {
        val sec = pt.inst.epochSecond
        if (sec == lastEpochSec && merged.isNotEmpty()) {
            val prev = merged[merged.lastIndex]
            if (pt.rem < prev.remainingPercent) {
                merged[merged.lastIndex] = QuotaHistoryPoint(ts = pt.rawTs, remainingPercent = pt.rem)
            }
        } else {
            merged.add(QuotaHistoryPoint(ts = pt.rawTs, remainingPercent = pt.rem))
            lastEpochSec = sec
        }
    }
    return merged
}

private fun groupMatchKey(g: QuotaGroup): String =
    (g.id?.trim()?.ifBlank { null } ?: g.name.trim()).lowercase(Locale.US)

private fun bucketMatchKey(b: QuotaBucket): String =
    (b.id.trim().ifBlank { b.label.trim() }).lowercase(Locale.US)

private fun mergeGroupsAcrossObservations(
    primary: QuotaObservation,
    observations: List<QuotaObservation>,
): List<QuotaGroup> {
    val ordered = listOf(primary) + observations.filter { it !== primary }
    val groupOrder = LinkedHashMap<String, QuotaGroup>()
    val bucketOrderByGroup = LinkedHashMap<String, LinkedHashSet<String>>()
    val bucketCandidates = LinkedHashMap<Pair<String, String>, MutableList<Pair<QuotaObservation, QuotaBucket>>>()

    for (obs in ordered) {
        for (g in obs.quota.groups.orEmpty()) {
            val gKey = groupMatchKey(g)
            val existing = groupOrder[gKey]
            if (existing == null) {
                groupOrder[gKey] = g
            } else if (existing.description.isNullOrBlank() && !g.description.isNullOrBlank()) {
                groupOrder[gKey] = existing.copy(description = g.description)
            }
            val bSet = bucketOrderByGroup.getOrPut(gKey) { LinkedHashSet() }
            for (b in g.buckets) {
                val bKey = bucketMatchKey(b)
                bSet.add(bKey)
                bucketCandidates.getOrPut(gKey to bKey) { mutableListOf() }.add(obs to b)
            }
        }
    }

    return groupOrder.map { (gKey, baseGroup) ->
        val bKeys = bucketOrderByGroup[gKey].orEmpty()
        val mergedBuckets = bKeys.mapNotNull { bKey ->
            val candidates = bucketCandidates[gKey to bKey].orEmpty()
            if (candidates.isEmpty()) return@mapNotNull null
            var best = candidates.first()
            for (i in 1 until candidates.size) {
                val cand = candidates[i]
                if (compareBucketCandidatePriority(cand.first, cand.second, best.first, best.second) > 0) {
                    best = cand
                }
            }
            val winningBucket = best.second
            val winningResetAt = winningBucket.resetAt?.let { parseIsoInstant(it) }
            val mergedHistory = mergeQuotaHistoryPoints(
                candidates = candidates.map { (obs, b) -> b to obs.fetchedAtInstant },
                winningResetAt = winningResetAt,
            )
            winningBucket.copy(history = mergedHistory)
        }
        baseGroup.copy(buckets = mergedBuckets)
    }
}

internal fun deduplicateQuotas(
    nodes: List<QuotaNodeInput>,
    accountAliases: Map<String, String> = emptyMap(),
): DeduplicatedQuotaView {
    val okByKey = LinkedHashMap<String, MutableList<QuotaObservation>>()
    val issueObservations = mutableListOf<QuotaObservation>()
    val aliasTargetMap = LinkedHashMap<String, QuotaAlertAliasTarget>()
    val bottomIssues = mutableListOf<QuotaBottomIssue>()

    for (node in nodes) {
        val err = if (node.machine.offline) "" else node.error?.trim().orEmpty()
        if (err.isNotEmpty()) {
            bottomIssues.add(
                QuotaBottomIssue.HostError(
                    peerId = node.machine.peerId,
                    hostName = node.machine.name.ifBlank { node.machine.peerId },
                    error = err,
                ),
            )
        }
        val quotas = node.resp?.quotas.orEmpty()
        for (q in quotas) {
            if (!q.installed) continue
            val status = q.status.trim()
            if (status != "ok" && status != "needs_login" && status != "error") continue
            val identity = resolveQuotaAccountIdentity(
                harnessId = q.harnessId,
                peerId = node.machine.peerId,
                hostName = node.machine.name,
                rawAccount = q.account,
                accountAliases = accountAliases,
            )
            val (fetchedRaw, fetchedInst) = effectiveFetchedAt(q, node.resp)
            val obs = QuotaObservation(
                machine = node.machine,
                quota = q,
                identity = identity,
                fetchedAtInstant = fetchedInst,
                fetchedAtRaw = fetchedRaw,
            )
            if (status == "ok") {
                okByKey.getOrPut(identity.dedupKey) { mutableListOf() }.add(obs)
                if (!identity.hasAutomaticIdentity) {
                    val normHarness = q.harnessId.trim().lowercase(Locale.US)
                    val targetKey = "${node.machine.peerId}:$normHarness"
                    if (!aliasTargetMap.containsKey(targetKey)) {
                        val hostLabel = node.machine.name.ifBlank { node.machine.peerId }
                        val engineLabel = q.label.ifBlank { q.harnessId }
                        aliasTargetMap[targetKey] = QuotaAlertAliasTarget(
                            key = targetKey,
                            label = "$hostLabel · $engineLabel",
                        )
                    }
                }
            } else if (!node.machine.offline) {
                issueObservations.add(obs)
            }
        }
    }

    val partialIssuesByCard = HashMap<String, MutableList<QuotaHostIssue>>()
    for (issueObs in issueObservations) {
        val hostName = issueObs.machine.name.ifBlank { issueObs.machine.peerId }
        val harnessLabel = issueObs.quota.label.ifBlank { issueObs.quota.harnessId }
        val errMsg = issueObs.quota.error?.trim()?.ifBlank { null }
        if (issueObs.identity.isAttributed && okByKey.containsKey(issueObs.identity.dedupKey)) {
            partialIssuesByCard.getOrPut(issueObs.identity.dedupKey) { mutableListOf() }.add(
                QuotaHostIssue(
                    peerId = issueObs.machine.peerId,
                    hostName = hostName,
                    harnessId = issueObs.quota.harnessId,
                    harnessLabel = harnessLabel,
                    status = issueObs.quota.status,
                    error = errMsg,
                ),
            )
        } else {
            bottomIssues.add(
                QuotaBottomIssue.EngineIssue(
                    peerId = issueObs.machine.peerId,
                    hostName = hostName,
                    harnessId = issueObs.quota.harnessId,
                    harnessLabel = harnessLabel,
                    account = issueObs.identity.displayAccount.ifBlank { null },
                    status = issueObs.quota.status,
                    error = errMsg,
                ),
            )
        }
    }

    val cards = okByKey.map { (dedupKey, obsList) ->
        var primary = obsList.first()
        for (i in 1 until obsList.size) {
            if (compareObservationPriority(obsList[i], primary) > 0) {
                primary = obsList[i]
            }
        }
        val mergedGroups = mergeGroupsAcrossObservations(primary, obsList)
        val mergedCredits = primary.quota.credits
            ?: obsList
                .sortedWith { a, b -> compareObservationPriority(b, a) }
                .firstNotNullOfOrNull { it.quota.credits }
        val mergedPlan = primary.quota.plan?.trim()?.ifBlank { null }
            ?: obsList
                .sortedWith { a, b -> compareObservationPriority(b, a) }
                .firstNotNullOfOrNull { it.quota.plan?.trim()?.ifBlank { null } }
        val mergedLabel = primary.quota.label.trim().ifBlank {
            obsList.firstNotNullOfOrNull { it.quota.label.trim().ifBlank { null } }
                ?: primary.quota.harnessId
        }
        val sourceHosts = obsList
            .map { it.machine }
            .distinctBy { it.peerId.lowercase(Locale.US) }
            .sortedBy { it.name.lowercase(Locale.US) }
        val offlineHostNames = sourceHosts.filter { it.offline }.map { it.name.ifBlank { it.peerId } }
        val allOffline = sourceHosts.isNotEmpty() && sourceHosts.all { it.offline }
        val partialIssues = partialIssuesByCard[dedupKey]
            .orEmpty()
            .distinctBy { "${it.peerId.lowercase(Locale.US)}:${it.harnessId.lowercase(Locale.US)}" }
            .sortedBy { it.hostName.lowercase(Locale.US) }
        val displayAccount = primary.identity.displayAccount.ifBlank {
            obsList.firstNotNullOfOrNull { it.identity.displayAccount.ifBlank { null } }.orEmpty()
        }
        val unaliasedHost = if (!primary.identity.isAttributed && sourceHosts.size == 1) {
            primary.identity.unaliasedHostName ?: sourceHosts.first().name
        } else {
            null
        }
        DeduplicatedQuotaCard(
            dedupKey = dedupKey,
            harnessId = primary.quota.harnessId,
            label = mergedLabel,
            plan = mergedPlan,
            displayAccount = displayAccount,
            unaliasedHostName = unaliasedHost,
            sourceHosts = sourceHosts,
            allOffline = allOffline,
            offlineHostNames = offlineHostNames,
            groups = mergedGroups,
            credits = mergedCredits,
            fetchedAt = primary.fetchedAtRaw,
            partialIssues = partialIssues,
        )
    }.sortedWith(
        compareBy<DeduplicatedQuotaCard>(
            { canonicalHarnessRank[it.harnessId.lowercase(Locale.US)] ?: Int.MAX_VALUE },
            { it.label.lowercase(Locale.US) },
            { it.displayAccount.isEmpty() },
            { it.displayAccount.lowercase(Locale.US) },
            { it.unaliasedHostName.orEmpty().lowercase(Locale.US) },
            { it.dedupKey },
        ),
    )

    val sortedBottomIssues = bottomIssues.sortedWith(
        compareBy<QuotaBottomIssue>(
            { it.hostName.lowercase(Locale.US) },
            { if (it is QuotaBottomIssue.HostError) 0 else 1 },
            { (it as? QuotaBottomIssue.EngineIssue)?.harnessLabel?.lowercase(Locale.US).orEmpty() },
        ),
    )

    val sortedAliasTargets = aliasTargetMap.values.sortedBy { it.label.lowercase(Locale.US) }

    return DeduplicatedQuotaView(
        cards = cards,
        bottomIssues = sortedBottomIssues,
        aliasTargets = sortedAliasTargets,
    )
}
