package ai.pebble.android.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.util.concurrent.atomic.AtomicInteger

enum class PairingPhase {
    IDLE,
    SCAN_CAPTURED,
    CONNECTING,
    VERIFYING,
    LOADING_WORKSPACE,
}

fun pairingPhaseSubtitleKey(phase: PairingPhase): String = when (phase) {
    PairingPhase.IDLE -> ""
    PairingPhase.SCAN_CAPTURED -> "pairingPhasePreparing"
    PairingPhase.CONNECTING -> "pairingPhaseConnecting"
    PairingPhase.VERIFYING -> "pairingPhaseVerifying"
    PairingPhase.LOADING_WORKSPACE -> "pairingPhaseLoading"
}

data class RaceCandidate<T>(
    val id: String,
    val isLanLocal: Boolean,
    val isCachedWinner: Boolean = false,
    val action: suspend () -> T,
)

private sealed interface RaceOutcome<out T> {
    data class Success<T>(val id: String, val value: T) : RaceOutcome<T>
    data class Failure(val id: String, val error: Throwable, val abortImmediately: Boolean) : RaceOutcome<Nothing>
}

object EndpointRacer {
    const val DEFAULT_CACHED_HEAD_START_MS: Long = 25L
    const val DEFAULT_LAN_STAGGER_MS: Long = 60L
    const val DEFAULT_DIRECT_TIMEOUT_MS: Int = 500

    fun isAbortImmediatelyError(error: Throwable): Boolean {
        val hub = error as? HubException
        if (hub != null && (hub.unauthorized || hub.status == 401)) return true
        val msg = error.message.orEmpty().lowercase()
        return msg.contains("invalid_or_expired_invite")
    }

    suspend fun <T> race(
        candidates: List<RaceCandidate<T>>,
        staggerMs: Long = DEFAULT_LAN_STAGGER_MS,
        cachedHeadStartMs: Long = DEFAULT_CACHED_HEAD_START_MS,
        shouldAbortImmediately: (Throwable) -> Boolean = ::isAbortImmediatelyError,
    ): T {
        require(candidates.isNotEmpty()) { "No candidates to race" }
        if (candidates.size == 1) {
            return candidates[0].action()
        }

        val cachedCandidates = candidates.filter { it.isCachedWinner }
        val lanCandidates = candidates.filter { !it.isCachedWinner && it.isLanLocal }
        val remoteCandidates = candidates.filter { !it.isCachedWinner && !it.isLanLocal }
        val parentCtx = currentCoroutineContext()
        val workersJob = Job(parentCtx[Job])
        val workersScope = CoroutineScope(parentCtx + workersJob)
        val channel = Channel<RaceOutcome<T>>(Channel.UNLIMITED)

        val cachedDone = CompletableDeferred<Unit>()
        if (cachedCandidates.isEmpty()) cachedDone.complete(Unit)
        val remainingCached = AtomicInteger(cachedCandidates.size)

        val lanDone = CompletableDeferred<Unit>()
        if (lanCandidates.isEmpty()) lanDone.complete(Unit)
        val remainingLan = AtomicInteger(lanCandidates.size)

        fun launchCandidate(cand: RaceCandidate<T>, tier: Int) {
            workersScope.launch {
                try {
                    val result = cand.action()
                    channel.trySend(RaceOutcome.Success(cand.id, result))
                } catch (ce: CancellationException) {
                    throw ce
                } catch (t: Throwable) {
                    if (tier == 0 && remainingCached.decrementAndGet() == 0) {
                        cachedDone.complete(Unit)
                    } else if (tier == 1 && remainingLan.decrementAndGet() == 0) {
                        lanDone.complete(Unit)
                    }
                    channel.trySend(RaceOutcome.Failure(cand.id, t, shouldAbortImmediately(t)))
                }
            }
        }

        try {
            // Tier 0: last-known-good cached LAN winner starts at 0ms.
            for (cand in cachedCandidates) {
                launchCandidate(cand, tier = 0)
            }

            // Tier 1: parallel LAN direct / Bonjour peers start after brief cached head-start
            // (or immediately if Tier 0 is empty / fails early).
            if (lanCandidates.isNotEmpty()) {
                if (cachedCandidates.isEmpty() || cachedHeadStartMs <= 0L) {
                    for (cand in lanCandidates) {
                        launchCandidate(cand, tier = 1)
                    }
                } else {
                    workersScope.launch {
                        withTimeoutOrNull(cachedHeadStartMs) { cachedDone.await() }
                        for (cand in lanCandidates) {
                            launchCandidate(cand, tier = 1)
                        }
                    }
                }
            }

            // Tier 2: remote/relay fallbacks start after cached+LAN stagger (or immediately when earlier tiers fail).
            if (remoteCandidates.isNotEmpty()) {
                workersScope.launch {
                    if (cachedCandidates.isNotEmpty() && cachedHeadStartMs > 0L) {
                        withTimeoutOrNull(cachedHeadStartMs) { cachedDone.await() }
                    }
                    if ((lanCandidates.isNotEmpty() || cachedCandidates.isNotEmpty()) && staggerMs > 0L) {
                        if (lanCandidates.isNotEmpty()) {
                            withTimeoutOrNull(staggerMs) { lanDone.await() }
                        } else {
                            withTimeoutOrNull(staggerMs) { cachedDone.await() }
                        }
                    }
                    for (cand in remoteCandidates) {
                        launchCandidate(cand, tier = 2)
                    }
                }
            }

            var remaining = candidates.size
            var bestError: Throwable? = null
            while (remaining > 0) {
                when (val outcome = channel.receive()) {
                    is RaceOutcome.Success -> {
                        workersJob.cancel()
                        return outcome.value
                    }
                    is RaceOutcome.Failure -> {
                        if (outcome.abortImmediately) {
                            workersJob.cancel()
                            throw outcome.error
                        }
                        if (bestError == null || (outcome.error is HubException && bestError !is HubException)) {
                            bestError = outcome.error
                        }
                        remaining -= 1
                    }
                }
            }
            throw bestError ?: HubException("connFailed", isKey = true)
        } finally {
            workersJob.cancel()
            channel.close()
        }
    }
}

@kotlinx.serialization.Serializable
data class ProfileRouteWinner(
    val endpoint: String,
    val isStandby: Boolean = false,
    val isTunnel: Boolean = false,
    val savedAtMs: Long = System.currentTimeMillis(),
)

@kotlinx.serialization.Serializable
data class ProfileRouteHintRecord(
    val profileId: String,
    val winner: ProfileRouteWinner? = null,
    val directMeshLink: String? = null,
    val meshEntryLinks: List<String> = emptyList(),
    val tailscaleLink: String? = null,
    val demotedPeers: Map<String, Long> = emptyMap(),
    val updatedAtMs: Long = System.currentTimeMillis(),
)

internal class ProfileRouteHintsStore(
    private val prefs: android.content.SharedPreferences,
    private val prefsKey: String = DEFAULTS_KEY_V2,
    private val ttlMs: Long = DEFAULT_TTL_MS,
    private val maxProfiles: Int = DEFAULT_MAX_PROFILES,
) {
    companion object {
        const val DEFAULTS_KEY_V2 = "pebble.routeHints.v2"
        const val LEGACY_WINNERS_KEY_V1 = "pebble.lanRouteWinners.v1"
        const val LEGACY_DIRECT_MESH_HINTS_KEY_V1 = "pebble.directMeshHints.v1"
        const val LEGACY_MESH_ENTRY_HINTS_KEY_V1 = "pebble.meshEntryHints.v1"
        const val DEFAULT_TTL_MS = 24L * 3600L * 1000L
        const val DEFAULT_MAX_PROFILES = 16
        const val DEFAULT_MAX_MESH_LINKS = 8
        const val DEFAULT_DEMOTE_COOLDOWN_MS = 120_000L

        private val STORE_LOCK = Any()
        private val STORES = java.util.WeakHashMap<android.content.SharedPreferences, ProfileRouteHintsStore>()

        fun forPrefs(prefs: android.content.SharedPreferences): ProfileRouteHintsStore = synchronized(STORE_LOCK) {
            STORES.getOrPut(prefs) { ProfileRouteHintsStore(prefs) }
        }

        internal fun extractPeerId(rawLink: String): String? {
            val lower = rawLink.trim().lowercase()
            val prefix = when {
                lower.startsWith("pebble://mesh/") -> "pebble://mesh/"
                lower.startsWith("mesh://") -> "mesh://"
                else -> return null
            }
            val rest = lower.substring(prefix.length)
            val end = rest.indexOfAny(charArrayOf('@', '?', '#', '/')).let { if (it < 0) rest.length else it }
            return rest.substring(0, end).takeIf { it.isNotEmpty() }
        }

        internal fun isMeshLink(raw: String): Boolean {
            val lower = raw.trim().lowercase()
            return lower.startsWith("pebble://mesh/") || lower.startsWith("mesh://")
        }

        internal fun peerMatches(candidatePeer: String, target: String): Boolean {
            val a = candidatePeer.trim().lowercase()
            val b = target.trim().lowercase()
            if (a.isEmpty() || b.isEmpty()) return false
            return a == b || a.startsWith(b) || b.startsWith(a)
        }
    }

    private val lock = Any()
    private var loaded = false
    private val records = HashMap<String, ProfileRouteHintRecord>()

    private fun ensureLoadedLocked() {
        if (loaded) return
        loaded = true
        val raw = prefs.getString(prefsKey, null) ?: return
        val decoded = runCatching { HubJson.decodeFromString<Map<String, ProfileRouteHintRecord>>(raw) }.getOrNull() ?: return
        records.clear()
        records.putAll(decoded)
    }

    private fun persistLocked() {
        if (records.isEmpty()) {
            prefs.edit().remove(prefsKey).apply()
            return
        }
        if (records.size > maxProfiles) {
            val toDrop = records.entries.sortedByDescending { it.value.updatedAtMs }.drop(maxProfiles).map { it.key }
            for (k in toDrop) records.remove(k)
        }
        val encoded = runCatching { HubJson.encodeToString(kotlinx.serialization.builtins.MapSerializer(kotlinx.serialization.serializer<String>(), ProfileRouteHintRecord.serializer()), records) }.getOrNull() ?: return
        prefs.edit().putString(prefsKey, encoded).apply()
    }

    private fun migrateLegacyLocked(profileId: String, legacyHintKey: String, legacyDirectKey: String, nowMs: Long): ProfileRouteHintRecord? {
        if (legacyHintKey.isEmpty() && legacyDirectKey.isEmpty()) return null
        var winner: ProfileRouteWinner? = null
        var directLink: String? = null
        var meshLinks: List<String> = emptyList()
        var latestSavedAt = 0L

        if (legacyHintKey.isNotEmpty()) {
            val rawWinners = prefs.getString(LEGACY_WINNERS_KEY_V1, null)
            if (rawWinners != null) {
                val map = runCatching { HubJson.decodeFromString<Map<String, String>>(rawWinners) }.getOrNull()
                val v = map?.get(legacyHintKey)
                if (v != null) {
                    val sep = v.lastIndexOf('|')
                    if (sep > 0) {
                        val addr = v.substring(0, sep)
                        val ts = v.substring(sep + 1).toLongOrNull() ?: 0L
                        if (addr.isNotEmpty() && (ttlMs <= 0L || (nowMs - ts) <= ttlMs)) {
                            winner = ProfileRouteWinner(endpoint = addr, isStandby = false, isTunnel = false, savedAtMs = ts)
                            latestSavedAt = maxOf(latestSavedAt, ts)
                        }
                    }
                }
            }
        }

        val rawDirect = prefs.getString(LEGACY_DIRECT_MESH_HINTS_KEY_V1, null)
        if (rawDirect != null) {
            val decoded = decodeTimedDirectMeshHintsMap(rawDirect, nowMs = nowMs, ttlMs = ttlMs)
            for (k in listOf(legacyDirectKey, legacyHintKey)) {
                if (k.isNotEmpty() && directLink == null) {
                    val entry = decoded[k]
                    if (entry != null && isMeshLink(entry.link)) {
                        directLink = canonicalizeMeshUrl(entry.link)
                        latestSavedAt = maxOf(latestSavedAt, entry.savedAtMs)
                    }
                }
            }
        }

        if (legacyHintKey.isNotEmpty()) {
            val rawMesh = prefs.getString(LEGACY_MESH_ENTRY_HINTS_KEY_V1, null)
            if (rawMesh != null) {
                val decoded = decodeTimedMeshEntryHintsMap(rawMesh, nowMs = nowMs, ttlMs = ttlMs)
                val entry = decoded[legacyHintKey]
                if (entry != null && entry.links.isNotEmpty()) {
                    meshLinks = entry.links.filter { isMeshLink(it) }.map { canonicalizeMeshUrl(it) }.take(DEFAULT_MAX_MESH_LINKS)
                    latestSavedAt = maxOf(latestSavedAt, entry.savedAtMs)
                }
            }
        }

        if (winner == null && directLink == null && meshLinks.isEmpty()) return null
        val rec = ProfileRouteHintRecord(
            profileId = profileId,
            winner = winner,
            directMeshLink = directLink,
            meshEntryLinks = meshLinks,
            demotedPeers = emptyMap(),
            updatedAtMs = if (latestSavedAt > 0L) latestSavedAt else nowMs,
        )
        records[profileId] = rec
        persistLocked()
        return rec
    }

    fun load(
        profileId: String,
        legacyHintKey: String = "",
        legacyDirectKey: String = "",
        nowMs: Long = System.currentTimeMillis(),
    ): ProfileRouteHintRecord? {
        val pid = profileId.trim()
        if (pid.isEmpty()) return null
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: migrateLegacyLocked(pid, legacyHintKey, legacyDirectKey, nowMs) ?: return null
            if (ttlMs > 0L && (nowMs - cur.updatedAtMs) > ttlMs) {
                records.remove(pid)
                persistLocked()
                return null
            }
            val prunedDemoted = cur.demotedPeers.filterValues { it > nowMs }
            if (prunedDemoted.size != cur.demotedPeers.size) {
                val updated = cur.copy(demotedPeers = prunedDemoted)
                records[pid] = updated
                persistLocked()
                return updated
            }
            return cur
        }
    }

    fun recordWinner(
        profileId: String,
        endpoint: String,
        isStandby: Boolean,
        isTunnel: Boolean,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val pid = profileId.trim()
        val ep = endpoint.trim()
        if (pid.isEmpty() || ep.isEmpty()) return
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: ProfileRouteHintRecord(profileId = pid, updatedAtMs = nowMs)
            val prev = cur.winner
            if (prev != null && prev.endpoint == ep && prev.isStandby == isStandby && prev.isTunnel == isTunnel && (nowMs - prev.savedAtMs) < 30_000L) {
                return
            }
            val nextDemoted = cur.demotedPeers.toMutableMap()
            val winPeer = extractPeerId(ep)
            if (winPeer != null) {
                nextDemoted.keys.removeAll { peerMatches(it, winPeer) }
            }
            records[pid] = cur.copy(
                winner = ProfileRouteWinner(endpoint = ep, isStandby = isStandby, isTunnel = isTunnel, savedAtMs = nowMs),
                demotedPeers = nextDemoted,
                updatedAtMs = nowMs,
            )
            persistLocked()
        }
    }

    fun invalidateWinner(profileId: String, nowMs: Long = System.currentTimeMillis()) {
        val pid = profileId.trim()
        if (pid.isEmpty()) return
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: return
            if (cur.winner == null) return
            records[pid] = cur.copy(winner = null, updatedAtMs = nowMs)
            persistLocked()
        }
    }

    fun saveMeshHints(
        profileId: String,
        links: List<String>?,
        directMeshLink: String?,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val pid = profileId.trim()
        if (pid.isEmpty()) return
        val cleanedLinks = mutableListOf<String>()
        for (raw in links.orEmpty()) {
            val s = raw.trim()
            if (isMeshLink(s)) {
                val c = canonicalizeMeshUrl(s)
                if (c !in cleanedLinks) {
                    cleanedLinks.add(c)
                    if (cleanedLinks.size >= DEFAULT_MAX_MESH_LINKS) break
                }
            }
        }
        val cleanedDirect = directMeshLink?.trim()?.takeIf { isMeshLink(it) }?.let { canonicalizeMeshUrl(it) }
        if (cleanedLinks.isEmpty() && cleanedDirect == null) return
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: ProfileRouteHintRecord(profileId = pid, updatedAtMs = nowMs)
            val nextLinks = when {
                cleanedLinks.isNotEmpty() -> cleanedLinks
                cur.meshEntryLinks.isNotEmpty() -> cur.meshEntryLinks
                cleanedDirect != null -> listOf(cleanedDirect)
                else -> emptyList()
            }
            val nextDirect = cleanedDirect ?: cur.directMeshLink
            if (cur.meshEntryLinks == nextLinks && cur.directMeshLink == nextDirect && (nowMs - cur.updatedAtMs) < 30_000L) {
                return
            }
            records[pid] = cur.copy(meshEntryLinks = nextLinks, directMeshLink = nextDirect, updatedAtMs = nowMs)
            persistLocked()
        }
    }

    fun saveTailscaleLink(
        profileId: String,
        link: String?,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val pid = profileId.trim()
        if (pid.isEmpty()) return
        val cleaned = link?.trim()?.takeIf { it.isNotEmpty() && it.lowercase().startsWith("tailscale://") }
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: ProfileRouteHintRecord(profileId = pid, updatedAtMs = nowMs)
            if (cur.tailscaleLink == cleaned && (nowMs - cur.updatedAtMs) < 30_000L) {
                return
            }
            records[pid] = cur.copy(tailscaleLink = cleaned, updatedAtMs = nowMs)
            persistLocked()
        }
    }

    fun promoteMeshLink(profileId: String, matchedLink: String, nowMs: Long = System.currentTimeMillis()) {
        val pid = profileId.trim()
        val raw = matchedLink.trim()
        if (pid.isEmpty() || !isMeshLink(raw)) return
        val clean = canonicalizeMeshUrl(raw)
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: ProfileRouteHintRecord(profileId = pid, updatedAtMs = nowMs)
            val nextLinks = mutableListOf(clean)
            for (l in cur.meshEntryLinks) {
                if (l != clean && nextLinks.size < DEFAULT_MAX_MESH_LINKS) nextLinks.add(l)
            }
            val nextDemoted = cur.demotedPeers.toMutableMap()
            val matchedPeer = extractPeerId(clean)
            if (matchedPeer != null) {
                nextDemoted.keys.removeAll { peerMatches(it, matchedPeer) }
            }
            if (cur.meshEntryLinks == nextLinks && cur.demotedPeers == nextDemoted && (nowMs - cur.updatedAtMs) < 30_000L) {
                return
            }
            records[pid] = cur.copy(meshEntryLinks = nextLinks, demotedPeers = nextDemoted, updatedAtMs = nowMs)
            persistLocked()
        }
    }

    fun demotePeer(
        profileId: String,
        peerId: String,
        cooldownMs: Long = DEFAULT_DEMOTE_COOLDOWN_MS,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val pid = profileId.trim()
        val targetPeer = peerId.trim().lowercase()
        if (pid.isEmpty() || targetPeer.isEmpty()) return
        synchronized(lock) {
            ensureLoadedLocked()
            val cur = records[pid] ?: ProfileRouteHintRecord(profileId = pid, updatedAtMs = nowMs)
            val nextDemoted = cur.demotedPeers.toMutableMap()
            nextDemoted[targetPeer] = nowMs + maxOf(1_000L, cooldownMs)
            val nextWinner = cur.winner?.takeUnless { w ->
                extractPeerId(w.endpoint)?.let { peerMatches(it, targetPeer) } == true
            }
            val nextLinks = if (cur.meshEntryLinks.size > 1) {
                val kept = mutableListOf<String>()
                val demoted = mutableListOf<String>()
                for (l in cur.meshEntryLinks) {
                    val lp = extractPeerId(l)
                    if (lp != null && peerMatches(lp, targetPeer)) demoted.add(l) else kept.add(l)
                }
                if (demoted.isNotEmpty() && kept.isNotEmpty()) kept + demoted else cur.meshEntryLinks
            } else {
                cur.meshEntryLinks
            }
            records[pid] = cur.copy(winner = nextWinner, meshEntryLinks = nextLinks, demotedPeers = nextDemoted, updatedAtMs = nowMs)
            persistLocked()
        }
    }

    fun orderedMeshLinks(
        profileId: String,
        legacyHintKey: String = "",
        legacyDirectKey: String = "",
        nowMs: Long = System.currentTimeMillis(),
    ): List<String> {
        val rec = load(profileId, legacyHintKey, legacyDirectKey, nowMs) ?: return emptyList()
        val active = mutableListOf<String>()
        val demoted = mutableListOf<String>()
        val seen = HashSet<String>()
        fun add(raw: String?) {
            val s = raw?.trim()?.takeIf { it.isNotEmpty() && isMeshLink(it) } ?: return
            if (!seen.add(s)) return
            val lp = extractPeerId(s)
            val isDemoted = lp != null && rec.demotedPeers.any { (k, until) -> until > nowMs && peerMatches(lp, k) }
            if (isDemoted) demoted.add(s) else active.add(s)
        }
        for (l in rec.meshEntryLinks) add(l)
        add(rec.directMeshLink)
        return active + demoted
    }

    fun clearAll() {
        synchronized(lock) {
            loaded = true
            records.clear()
            prefs.edit().remove(prefsKey).apply()
        }
    }
}
