package ai.pebble.android.data

import android.content.SharedPreferences
import android.os.SystemClock
import java.util.WeakHashMap
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import ai.pebble.android.i18n.L; import ai.pebble.android.notify.BotActivityService; import androidx.compose.runtime.snapshots.Snapshot; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.async; import kotlinx.coroutines.coroutineScope; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.serialization.encodeToString; import okhttp3.HttpUrl.Companion.toHttpUrlOrNull; internal const val EPHEMERAL_SERVER_ID = "__ephemeral__"; private const val DIRECT_MESH_HINTS_KEY = "pebble.directMeshHints.v1"; private const val MESH_ENTRY_HINTS_KEY = "pebble.meshEntryHints.v1"; private const val LAN_ROUTE_WINNERS_KEY = "pebble.lanRouteWinners.v1"; private const val LAN_ROUTE_WINNER_TTL_MS = 24L * 3600L * 1000L; internal const val MESH_HINT_TTL_MS = 24L * 3600L * 1000L; internal const val MOBILE_DIRECT_TIMEOUT_MS = 1500; internal const val MOBILE_LAN_STAGGER_MS = 180L; internal const val MOBILE_LAN_PROBE_TIMEOUT_MS = 2500L; internal fun resolveActiveServer(ephemeralServer: ServerProfile?, servers: List<ServerProfile>, activeServerId: String?): ServerProfile? = ephemeralServer ?: servers.firstOrNull { it.id == activeServerId }

internal const val CANONICAL_MESH_URL_PREFIX = "pebble://mesh/"
internal const val LEGACY_MESH_URL_PREFIX = "mesh://"
internal const val LEGACY_TAILCAT_URL_PREFIX = "tailcat://"

internal fun startsWithMeshScheme(s: String): Boolean {
    val trimmed = s.trim()
    return (trimmed.length >= CANONICAL_MESH_URL_PREFIX.length &&
        trimmed.regionMatches(0, CANONICAL_MESH_URL_PREFIX, 0, CANONICAL_MESH_URL_PREFIX.length, ignoreCase = true)) ||
        (trimmed.length >= LEGACY_MESH_URL_PREFIX.length &&
            trimmed.regionMatches(0, LEGACY_MESH_URL_PREFIX, 0, LEGACY_MESH_URL_PREFIX.length, ignoreCase = true))
}

internal fun stripMeshSchemePrefix(s: String): String? {
    val trimmed = s.trim()
    return when {
        trimmed.length >= CANONICAL_MESH_URL_PREFIX.length &&
            trimmed.regionMatches(0, CANONICAL_MESH_URL_PREFIX, 0, CANONICAL_MESH_URL_PREFIX.length, ignoreCase = true) ->
            trimmed.substring(CANONICAL_MESH_URL_PREFIX.length)
        trimmed.length >= LEGACY_MESH_URL_PREFIX.length &&
            trimmed.regionMatches(0, LEGACY_MESH_URL_PREFIX, 0, LEGACY_MESH_URL_PREFIX.length, ignoreCase = true) ->
            trimmed.substring(LEGACY_MESH_URL_PREFIX.length)
        else -> null
    }
}

internal fun canonicalizeMeshUrl(s: String): String {
    val trimmed = s.trim()
    val rest = stripMeshSchemePrefix(trimmed) ?: return trimmed
    return CANONICAL_MESH_URL_PREFIX + rest
}

internal fun isLegacyMeshOrTailcatPrefix(s: String): Boolean {
    val trimmed = s.trim()
    return (trimmed.length >= LEGACY_MESH_URL_PREFIX.length &&
        trimmed.regionMatches(0, LEGACY_MESH_URL_PREFIX, 0, LEGACY_MESH_URL_PREFIX.length, ignoreCase = true)) ||
        (trimmed.length >= LEGACY_TAILCAT_URL_PREFIX.length &&
            trimmed.regionMatches(0, LEGACY_TAILCAT_URL_PREFIX, 0, LEGACY_TAILCAT_URL_PREFIX.length, ignoreCase = true))
}

internal fun hasRemoteMeshEndpoint(raw: String): Boolean {
    val lower = raw.trim().lowercase()
    if (lower.startsWith(LEGACY_TAILCAT_URL_PREFIX)) return true
    return lower.contains("tailcat=") || lower.contains("relay=") || lower.contains("ep=")
}

private fun extractMeshPeerIdFromUrl(raw: String): String? {
    val rest = stripMeshSchemePrefix(raw) ?: return null
    val endIdx = rest.indexOfAny(charArrayOf('@', '?', '#', '/')).let { if (it < 0) rest.length else it }
    val pid = rest.substring(0, endIdx).trim().lowercase()
    return pid.ifEmpty { null }
}

internal fun preferredUpgradedMeshAddress(
    currentAddress: String,
    meshEntryLinks: List<String>?,
    directMeshLink: String?,
): String? {
    val trimmed = currentAddress.trim()
    if (!isLegacyMeshOrTailcatPrefix(trimmed)) return null

    val candidates = ArrayList<String>()
    directMeshLink?.trim()?.takeIf { it.isNotEmpty() }?.let { candidates.add(it) }
    meshEntryLinks?.forEach { raw ->
        val c = raw.trim()
        if (c.isNotEmpty()) candidates.add(c)
    }

    if (trimmed.regionMatches(0, LEGACY_TAILCAT_URL_PREFIX, 0, LEGACY_TAILCAT_URL_PREFIX.length, ignoreCase = true)) {
        val lower = trimmed.lowercase()
        val legacyTailcatId = run {
            val idx = lower.indexOf("tailcat://connect/")
            if (idx < 0) "" else {
                val rest = trimmed.substring(idx + "tailcat://connect/".length)
                val end = rest.indexOfAny(charArrayOf('?', '#', '/')).let { if (it < 0) rest.length else it }
                rest.substring(0, end).lowercase()
            }
        }
        var firstRemote: String? = null
        for (raw in candidates) {
            if (!startsWithMeshScheme(raw) || !hasRemoteMeshEndpoint(raw)) continue
            val canonical = canonicalizeMeshUrl(raw)
            if (legacyTailcatId.isNotEmpty() && canonical.lowercase().contains(legacyTailcatId)) {
                return canonical
            }
            if (firstRemote == null) firstRemote = canonical
        }
        return firstRemote
    }

    // Legacy bare mesh://...
    val currentPeerId = extractMeshPeerIdFromUrl(trimmed)
    val currentHasRemote = hasRemoteMeshEndpoint(trimmed)
    var firstRemoteMatch: String? = null
    var firstRemoteAny: String? = null
    for (raw in candidates) {
        if (!startsWithMeshScheme(raw) || !hasRemoteMeshEndpoint(raw)) continue
        val canonical = canonicalizeMeshUrl(raw)
        if (currentPeerId != null && extractMeshPeerIdFromUrl(canonical) == currentPeerId) {
            if (firstRemoteMatch == null) firstRemoteMatch = canonical
        } else if (firstRemoteAny == null) {
            firstRemoteAny = canonical
        }
    }
    if (firstRemoteMatch != null) return firstRemoteMatch
    if (!currentHasRemote && firstRemoteAny != null) return firstRemoteAny
    return canonicalizeMeshUrl(trimmed)
}

internal data class TimedMeshEntryHints(val links: List<String>, val savedAtMs: Long)
internal data class TimedDirectMeshHint(val link: String, val savedAtMs: Long)

internal fun decodeTimedMeshEntryHintsMap(raw: String, nowMs: Long = System.currentTimeMillis(), ttlMs: Long = MESH_HINT_TTL_MS): Map<String, TimedMeshEntryHints> {
    val obj = runCatching { HubJson.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return emptyMap()
    val out = HashMap<String, TimedMeshEntryHints>(obj.size)
    for ((k, v) in obj) {
        when (v) {
            is JsonArray -> {
                val links = v.mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }
                if (links.isNotEmpty()) out[k] = TimedMeshEntryHints(links = links, savedAtMs = nowMs)
            }
            is JsonObject -> {
                val savedAt = v["savedAt"]?.jsonPrimitive?.longOrNull ?: nowMs
                if (ttlMs > 0L && (nowMs - savedAt) > ttlMs) continue
                val links = (v["links"] as? JsonArray)?.mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }.orEmpty()
                if (links.isNotEmpty()) out[k] = TimedMeshEntryHints(links = links, savedAtMs = savedAt)
            }
            else -> Unit
        }
    }
    return out
}

internal fun encodeTimedMeshEntryHintsMap(map: Map<String, TimedMeshEntryHints>): String {
    val jsonObj = JsonObject(
        map.mapValues { (_, v) ->
            JsonObject(
                mapOf(
                    "links" to JsonArray(v.links.map { JsonPrimitive(it) }),
                    "savedAt" to JsonPrimitive(v.savedAtMs),
                ),
            )
        },
    )
    return HubJson.encodeToString(JsonObject.serializer(), jsonObj)
}

internal fun decodeTimedDirectMeshHintsMap(raw: String, nowMs: Long = System.currentTimeMillis(), ttlMs: Long = MESH_HINT_TTL_MS): Map<String, TimedDirectMeshHint> {
    val obj = runCatching { HubJson.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return emptyMap()
    val out = HashMap<String, TimedDirectMeshHint>(obj.size)
    for ((k, v) in obj) {
        when (v) {
            is JsonPrimitive -> {
                if (v.isString && v.content.isNotEmpty()) {
                    out[k] = TimedDirectMeshHint(link = v.content, savedAtMs = nowMs)
                }
            }
            is JsonObject -> {
                val savedAt = v["savedAt"]?.jsonPrimitive?.longOrNull ?: nowMs
                if (ttlMs > 0L && (nowMs - savedAt) > ttlMs) continue
                val link = v["link"]?.jsonPrimitive?.content.orEmpty()
                if (link.isNotEmpty()) out[k] = TimedDirectMeshHint(link = link, savedAtMs = savedAt)
            }
            else -> Unit
        }
    }
    return out
}

internal fun encodeTimedDirectMeshHintsMap(map: Map<String, TimedDirectMeshHint>): String {
    val jsonObj = JsonObject(
        map.mapValues { (_, v) ->
            JsonObject(
                mapOf(
                    "link" to JsonPrimitive(v.link),
                    "savedAt" to JsonPrimitive(v.savedAtMs),
                ),
            )
        },
    )
    return HubJson.encodeToString(JsonObject.serializer(), jsonObj)
}

internal class MeshHintsMemoryCache {
    private var entryHintsLoaded = false
    private var entryHints: Map<String, TimedMeshEntryHints> = emptyMap()
    private var directHintsLoaded = false
    private var directHints: Map<String, TimedDirectMeshHint> = emptyMap()
    private var lanWinnersLoaded = false
    private var lanWinners: Map<String, Pair<String, Long>> = emptyMap()

    fun getEntryHints(loader: () -> Map<String, TimedMeshEntryHints>): Map<String, TimedMeshEntryHints> {
        if (!entryHintsLoaded) {
            entryHints = loader()
            entryHintsLoaded = true
        }
        return entryHints
    }

    fun setEntryHints(map: Map<String, TimedMeshEntryHints>) {
        entryHints = map
        entryHintsLoaded = true
    }

    fun getDirectHints(loader: () -> Map<String, TimedDirectMeshHint>): Map<String, TimedDirectMeshHint> {
        if (!directHintsLoaded) {
            directHints = loader()
            directHintsLoaded = true
        }
        return directHints
    }

    fun setDirectHints(map: Map<String, TimedDirectMeshHint>) {
        directHints = map
        directHintsLoaded = true
    }

    fun getLanWinners(loader: () -> Map<String, Pair<String, Long>>): Map<String, Pair<String, Long>> {
        if (!lanWinnersLoaded) {
            lanWinners = loader()
            lanWinnersLoaded = true
        }
        return lanWinners
    }

    fun setLanWinners(map: Map<String, Pair<String, Long>>) {
        lanWinners = map
        lanWinnersLoaded = true
    }
}

private val MESH_HINTS_CACHE_LOCK = Any()
private val MESH_HINTS_CACHE = WeakHashMap<SharedPreferences, MeshHintsMemoryCache>()

private fun PebbleStore.meshHintsCache(): MeshHintsMemoryCache = synchronized(MESH_HINTS_CACHE_LOCK) {
    MESH_HINTS_CACHE.getOrPut(prefs) { MeshHintsMemoryCache() }
}

private fun PebbleStore.readMeshEntryHintsMap(nowMs: Long = System.currentTimeMillis()): Map<String, TimedMeshEntryHints> {
    if (isEphemeralSession) return emptyMap()
    val cache = meshHintsCache()
    return synchronized(cache) {
        val loaded = cache.getEntryHints {
            val raw = prefs.getString(MESH_ENTRY_HINTS_KEY, null) ?: return@getEntryHints emptyMap()
            decodeTimedMeshEntryHintsMap(raw, nowMs = nowMs)
        }
        val active = loaded.filterValues { (nowMs - it.savedAtMs) <= MESH_HINT_TTL_MS }
        if (active.size != loaded.size) {
            cache.setEntryHints(active)
            prefs.edit().putString(MESH_ENTRY_HINTS_KEY, encodeTimedMeshEntryHintsMap(active)).apply()
        }
        active
    }
}

private fun PebbleStore.meshEntryHints(profile: ServerProfile): List<String> {
    if (isEphemeralSession) return emptyList()
    val key = profileDirectHintKey(profile)
    if (key.isBlank()) return emptyList()
    val list = readMeshEntryHintsMap()[key]?.links ?: return emptyList()
    if (list.isEmpty()) return emptyList()
    var allMatch = true
    for (i in 0 until list.size) {
        if (!startsWithMeshScheme(list[i])) {
            allMatch = false
            break
        }
    }
    if (allMatch) return list
    return list.filter { startsWithMeshScheme(it) }
}

internal fun isCanonicalMeshUrl(s: String): Boolean {
    val trimmed = s.trim()
    return trimmed.length >= CANONICAL_MESH_URL_PREFIX.length &&
        trimmed.regionMatches(0, CANONICAL_MESH_URL_PREFIX, 0, CANONICAL_MESH_URL_PREFIX.length, ignoreCase = true)
}

internal fun legacyMeshFallbackCandidates(candidates: List<TunnelRaceCandidate>): List<TunnelRaceCandidate> {
    var changed = false
    val out = candidates.map { item ->
        if (!isCanonicalMeshUrl(item.link)) return@map item
        val rest = item.link.trim().substring(CANONICAL_MESH_URL_PREFIX.length)
        changed = true
        item.copy(link = LEGACY_MESH_URL_PREFIX + rest)
    }
    return if (changed) out else emptyList()
}

internal fun isNoValidTunnelCandidatesError(error: Throwable): Boolean =
    error.message.orEmpty().contains("no valid tunnel race candidates", ignoreCase = true)

internal fun PebbleStore.saveMeshEntryHints(links: List<String>?, fallbackDirect: String?, profile: ServerProfile, verifiedCanonicalMesh: Boolean = false) {
    if (isEphemeralSession) return
    val key = profileDirectHintKey(profile)
    if (key.isBlank()) return
    val cleaned = mutableListOf<String>()
    for (item in links.orEmpty()) {
        val s = item.trim()
        if (startsWithMeshScheme(s)) {
            val canon = canonicalizeMeshUrl(s)
            if (canon !in cleaned) {
                cleaned.add(canon)
                if (cleaned.size >= 8) break
            }
        }
    }
    if (cleaned.isEmpty()) {
        val direct = fallbackDirect.orEmpty().trim()
        if (startsWithMeshScheme(direct)) cleaned.add(canonicalizeMeshUrl(direct))
    }
    if (cleaned.isNotEmpty()) {
        val nowMs = System.currentTimeMillis()
        val cache = meshHintsCache()
        val encoded: String? = synchronized(cache) {
            val current = cache.getEntryHints {
                val raw = prefs.getString(MESH_ENTRY_HINTS_KEY, null) ?: return@getEntryHints emptyMap()
                decodeTimedMeshEntryHintsMap(raw, nowMs = nowMs)
            }
            val prev = current[key]
            if (prev != null && prev.links == cleaned && (nowMs - prev.savedAtMs) < 30_000L) {
                null
            } else {
                val next = if (current.size >= 16) HashMap<String, TimedMeshEntryHints>(4) else HashMap(current)
                next[key] = TimedMeshEntryHints(links = cleaned, savedAtMs = nowMs)
                cache.setEntryHints(next)
                encodeTimedMeshEntryHintsMap(next)
            }
        }
        if (encoded != null) {
            prefs.edit().putString(MESH_ENTRY_HINTS_KEY, encoded).apply()
        }
    }
    upgradeLegacyServerAddressIfNeeded(links, fallbackDirect, profile, verifiedCanonicalMesh = verifiedCanonicalMesh)
}

internal fun PebbleStore.upgradeLegacyServerAddressIfNeeded(
    meshEntryLinks: List<String>?,
    directMeshLink: String?,
    profile: ServerProfile,
    verifiedCanonicalMesh: Boolean = false,
) {
    if (isEphemeralSession) return
    if (!verifiedCanonicalMesh) return
    val upgraded = preferredUpgradedMeshAddress(
        currentAddress = profile.address,
        meshEntryLinks = meshEntryLinks,
        directMeshLink = directMeshLink,
    ) ?: return
    val oldHintKey = profileDirectHintKey(profile)
    val idx = servers.indexOfFirst { it.id == profile.id }
    if (idx < 0) return
    if (!isLegacyMeshOrTailcatPrefix(servers[idx].address)) return
    val updatedProfile = servers[idx].copy(address = upgraded)
    servers = servers.toMutableList().also { it[idx] = updatedProfile }
    persistServers()
    val newHintKey = profileDirectHintKey(updatedProfile)
    if (newHintKey.isNotBlank() && newHintKey != oldHintKey) {
        val nowMs = System.currentTimeMillis()
        val oldHints = readMeshEntryHintsMap(nowMs = nowMs)[oldHintKey]?.links
        if (!oldHints.isNullOrEmpty()) {
            val cache = meshHintsCache()
            val encoded: String? = synchronized(cache) {
                val current = cache.getEntryHints {
                    val raw = prefs.getString(MESH_ENTRY_HINTS_KEY, null) ?: return@getEntryHints emptyMap()
                    decodeTimedMeshEntryHintsMap(raw, nowMs = nowMs)
                }
                if (current[newHintKey] != null) null else {
                    val next = HashMap(current)
                    next[newHintKey] = TimedMeshEntryHints(links = oldHints, savedAtMs = nowMs)
                    cache.setEntryHints(next)
                    encodeTimedMeshEntryHintsMap(next)
                }
            }
            if (encoded != null) {
                prefs.edit().putString(MESH_ENTRY_HINTS_KEY, encoded).apply()
            }
        }
    }
}

private fun PebbleStore.clearMeshEntryHints(profile: ServerProfile) {
    if (isEphemeralSession) return
    val key = profileDirectHintKey(profile)
    if (key.isBlank()) return
    val nowMs = System.currentTimeMillis()
    val cache = meshHintsCache()
    val encoded: String = synchronized(cache) {
        val current = cache.getEntryHints {
            val raw = prefs.getString(MESH_ENTRY_HINTS_KEY, null) ?: return@getEntryHints emptyMap()
            decodeTimedMeshEntryHintsMap(raw, nowMs = nowMs)
        }
        if (!current.containsKey(key)) return
        val next = HashMap(current)
        next.remove(key)
        cache.setEntryHints(next)
        encodeTimedMeshEntryHintsMap(next)
    }
    prefs.edit().putString(MESH_ENTRY_HINTS_KEY, encoded).apply()
}

private fun PebbleStore.cachedLanRouteWinner(profile: ServerProfile): String? {
    if (isEphemeralSession) return null
    val key = profileDirectHintKey(profile)
    if (key.isBlank()) return null
    val cache = meshHintsCache()
    val now = System.currentTimeMillis()
    val entry = synchronized(cache) {
        cache.getLanWinners {
            val raw = prefs.getString(LAN_ROUTE_WINNERS_KEY, null) ?: return@getLanWinners emptyMap()
            runCatching {
                val decoded = HubJson.decodeFromString<Map<String, String>>(raw)
                decoded.mapNotNull { (k, v) ->
                    val sep = v.lastIndexOf('|')
                    if (sep <= 0) null else {
                        val addr = v.substring(0, sep)
                        val ts = v.substring(sep + 1).toLongOrNull() ?: return@mapNotNull null
                        k to (addr to ts)
                    }
                }.toMap()
            }.getOrDefault(emptyMap())
        }[key]
    } ?: return null
    if (now - entry.second > LAN_ROUTE_WINNER_TTL_MS) return null
    return entry.first.takeIf { isPrivateLANHTTPAddress(it) }
}

private fun PebbleStore.recordLanRouteWinner(profile: ServerProfile, cleanAddress: String) {
    if (isEphemeralSession || !isPrivateLANHTTPAddress(cleanAddress)) return
    val key = profileDirectHintKey(profile)
    if (key.isBlank()) return
    val cache = meshHintsCache()
    val now = System.currentTimeMillis()
    val encoded: String = synchronized(cache) {
        val current = cache.getLanWinners {
            val raw = prefs.getString(LAN_ROUTE_WINNERS_KEY, null) ?: return@getLanWinners emptyMap()
            runCatching {
                val decoded = HubJson.decodeFromString<Map<String, String>>(raw)
                decoded.mapNotNull { (k, v) ->
                    val sep = v.lastIndexOf('|')
                    if (sep <= 0) null else {
                        val addr = v.substring(0, sep)
                        val ts = v.substring(sep + 1).toLongOrNull() ?: return@mapNotNull null
                        k to (addr to ts)
                    }
                }.toMap()
            }.getOrDefault(emptyMap())
        }
        val prev = current[key]
        if (prev != null && prev.first == cleanAddress && now - prev.second < 60_000L) return
        val next = HashMap(current)
        if (next.size >= 32 && !next.containsKey(key)) {
            val oldest = next.entries.minByOrNull { it.value.second }?.key
            if (oldest != null) next.remove(oldest)
        }
        next[key] = cleanAddress to now
        cache.setLanWinners(next)
        val wire = next.mapValues { (_, v) -> "${v.first}|${v.second}" }
        HubJson.encodeToString<Map<String, String>>(wire)
    }
    prefs.edit().putString(LAN_ROUTE_WINNERS_KEY, encoded).apply()
}

private fun PebbleStore.buildRaceCandidates(profile: ServerProfile, fallbackCandidates: List<Pair<String, String>>, extraMeshLinks: List<String> = emptyList()): List<TunnelRaceCandidate> {
    val out = mutableListOf<TunnelRaceCandidate>()
    val seen = HashMap<String, Int>()
    fun addCandidate(rawAddr: String, token: String, isExplicitToken: Boolean) {
        val norm = normalizeAddress(rawAddr)
        if (norm.cleanAddress.isEmpty() || !(norm.isMesh || norm.isTailcat || norm.isTailscale)) return
        val trimmedTok = token.trim()
        val normTok = norm.token.trim()
        val effectiveTok = trimmedTok.ifEmpty { normTok.ifEmpty { profile.token } }
        val hasExplicit = isExplicitToken && (trimmedTok.isNotEmpty() || normTok.isNotEmpty())
        val existingIdx = seen[norm.cleanAddress]
        if (existingIdx != null) {
            if (hasExplicit && out[existingIdx].token != effectiveTok) {
                out[existingIdx] = out[existingIdx].copy(token = effectiveTok)
            }
            return
        }
        seen[norm.cleanAddress] = out.size
        out.add(TunnelRaceCandidate(link = norm.cleanAddress, token = effectiveTok))
    }
    for (link in extraMeshLinks) {
        addCandidate(link, profile.token, isExplicitToken = false)
    }
    for (link in meshEntryHints(profile)) {
        addCandidate(link, profile.token, isExplicitToken = false)
    }
    val primaryClean = normalizeAddress(profile.address).cleanAddress
    val hintKey = profileDirectHintKey(profile)
    (directMeshHint(primaryClean) ?: directMeshHint(hintKey))?.let { addCandidate(it, profile.token, isExplicitToken = false) }
    addCandidate(profile.address, profile.token, isExplicitToken = profile.token.isNotEmpty())
    for ((addr, tok) in fallbackCandidates) {
        val trimmed = tok.trim()
        addCandidate(addr, trimmed.ifEmpty { profile.token }, isExplicitToken = trimmed.isNotEmpty())
    }
    return out
}

private fun PebbleStore.readDirectMeshHintsMap(nowMs: Long = System.currentTimeMillis()): Map<String, TimedDirectMeshHint> {
    if (isEphemeralSession) return emptyMap()
    val cache = meshHintsCache()
    return synchronized(cache) {
        val loaded = cache.getDirectHints {
            val raw = prefs.getString(DIRECT_MESH_HINTS_KEY, null) ?: return@getDirectHints emptyMap()
            decodeTimedDirectMeshHintsMap(raw, nowMs = nowMs)
        }
        val active = loaded.filterValues { (nowMs - it.savedAtMs) <= MESH_HINT_TTL_MS }
        if (active.size != loaded.size) {
            cache.setDirectHints(active)
            prefs.edit().putString(DIRECT_MESH_HINTS_KEY, encodeTimedDirectMeshHintsMap(active)).apply()
        }
        active
    }
}

private fun PebbleStore.directMeshHint(address: String): String? {
    if (isEphemeralSession || address.isBlank()) return null
    val v = readDirectMeshHintsMap()[address]?.link ?: return null
    return v.takeIf { startsWithMeshScheme(it) }
}

private fun PebbleStore.saveDirectMeshHint(directLink: String?, key: String) {
    saveDirectMeshHintsBatch(directLink, key, null)
}

private fun PebbleStore.saveDirectMeshHintsBatch(directLink: String?, key1: String, key2: String?) {
    if (isEphemeralSession) return
    val k1 = key1.takeIf { it.isNotBlank() }
    val k2 = key2?.takeIf { it.isNotBlank() && it != k1 }
    if (k1 == null && k2 == null) return
    val clean = directLink.orEmpty().trim()
    if (!startsWithMeshScheme(clean)) return
    val nowMs = System.currentTimeMillis()
    val cache = meshHintsCache()
    val encoded: String = synchronized(cache) {
        val current = cache.getDirectHints {
            val raw = prefs.getString(DIRECT_MESH_HINTS_KEY, null) ?: return@getDirectHints emptyMap()
            decodeTimedDirectMeshHintsMap(raw, nowMs = nowMs)
        }
        val prev1 = k1?.let { current[it] }
        val prev2 = k2?.let { current[it] }
        val need1 = k1 != null && (prev1 == null || prev1.link != clean || (nowMs - prev1.savedAtMs) >= 30_000L)
        val need2 = k2 != null && (prev2 == null || prev2.link != clean || (nowMs - prev2.savedAtMs) >= 30_000L)
        if (!need1 && !need2) return
        val next = if (current.size >= 16) HashMap<String, TimedDirectMeshHint>(4) else HashMap(current)
        if (k1 != null) next[k1] = TimedDirectMeshHint(link = clean, savedAtMs = nowMs)
        if (k2 != null) next[k2] = TimedDirectMeshHint(link = clean, savedAtMs = nowMs)
        cache.setDirectHints(next)
        encodeTimedDirectMeshHintsMap(next)
    }
    prefs.edit().putString(DIRECT_MESH_HINTS_KEY, encoded).apply()
}

private fun PebbleStore.clearDirectMeshHint(key: String) {
    if (isEphemeralSession || key.isBlank()) return
    val nowMs = System.currentTimeMillis()
    val cache = meshHintsCache()
    val encoded: String = synchronized(cache) {
        val current = cache.getDirectHints {
            val raw = prefs.getString(DIRECT_MESH_HINTS_KEY, null) ?: return@getDirectHints emptyMap()
            decodeTimedDirectMeshHintsMap(raw, nowMs = nowMs)
        }
        if (!current.containsKey(key)) return
        val next = HashMap(current)
        next.remove(key)
        cache.setDirectHints(next)
        encodeTimedDirectMeshHintsMap(next)
    }
    prefs.edit().putString(DIRECT_MESH_HINTS_KEY, encoded).apply()
}

private fun profileDirectHintKey(profile: ServerProfile): String {
    val primary = normalizeAddress(profile.address).cleanAddress
    if (profile.id.isBlank() || primary.isBlank()) return ""
    return "profile:${profile.id}|$primary"
}

private fun PebbleStore.saveDirectMeshHintForProfile(directLink: String?, profile: ServerProfile, endpointAddress: String, isPrimaryOrStandby: Boolean) {
    saveDirectMeshHintsBatch(
        directLink = directLink,
        key1 = endpointAddress,
        key2 = if (isPrimaryOrStandby) profileDirectHintKey(profile) else null,
    )
}
internal fun is172PrivateIpv4Host(host: String): Boolean {
    if (!host.startsWith("172.")) return false
    val len = host.length
    val dot2 = host.indexOf('.', 4)
    if (dot2 <= 4 || dot2 - 4 > 3) return false
    var b1 = 0
    for (i in 4 until dot2) {
        val ch = host[i]
        if (ch !in '0'..'9') return false
        b1 = b1 * 10 + (ch - '0')
    }
    if (b1 !in 16..31) return false
    val dot3 = host.indexOf('.', dot2 + 1)
    if (dot3 <= dot2 + 1 || dot3 >= len - 1) return false
    return host.indexOf('.', dot3 + 1) < 0
}
internal fun isPrivateLANHTTPAddress(cleanAddress: String): Boolean {
    val u = cleanAddress.toHttpUrlOrNull() ?: return false
    if (!u.scheme.equals("http", ignoreCase = true)) return false
    val host = u.host
    if (host.endsWith(".local", ignoreCase = true) || host.startsWith("192.168.") || host.startsWith("10.")) return true
    return is172PrivateIpv4Host(host)
}
internal fun hasDualPathMeshLink(cleanAddress: String): Boolean {
    val rest = stripMeshSchemePrefix(cleanAddress) ?: return false
    if (rest.indexOf('@') < 0) return false
    return rest.indexOf("relay=", ignoreCase = true) >= 0 ||
        rest.indexOf("tailcat=", ignoreCase = true) >= 0
}
internal fun isPrivateLanOnlyMeshLink(cleanAddress: String): Boolean {
    val s = cleanAddress.trim()
    val rest = stripMeshSchemePrefix(s) ?: return false
    if (hasDualPathMeshLink(s)) return false
    val withoutFrag = rest.substringBefore('#')
    val qIdx = withoutFrag.indexOf('?')
    val head = if (qIdx >= 0) withoutFrag.substring(0, qIdx) else withoutFrag
    val atIdx = head.indexOf('@')
    val addrs = ArrayList<String>(4)
    if (atIdx > 0 && atIdx + 1 < head.length) {
        val primary = head.substring(atIdx + 1).trimEnd('/')
        if (primary.isNotEmpty()) addrs.add(primary)
    }
    if (qIdx >= 0 && qIdx + 1 < withoutFrag.length) {
        for (part in withoutFrag.substring(qIdx + 1).split('&')) {
            val eq = part.indexOf('=')
            if (eq <= 0) continue
            val k = part.substring(0, eq)
            if (k.equals("addr", ignoreCase = true)) {
                val raw = runCatching { java.net.URLDecoder.decode(part.substring(eq + 1), "UTF-8") }.getOrDefault(part.substring(eq + 1)).trim()
                if (raw.isNotEmpty()) addrs.add(raw)
            }
        }
    }
    return addrs.isNotEmpty() && addrs.all { isPrivateLanHost(it) }
}
private data class RacedEndpointWinner(
    val norm: NormalizedAddress,
    val url: String,
    val token: String,
    val isStandby: Boolean,
    val usesTunnel: Boolean,
    val data: BotsResp,
    val boot: BootstrapResp?,
    val messageFetchSnapshot: BootstrapMessageFetchSnapshot? = null,
)
private data class BootstrapFetchOutcome(
    val data: BotsResp,
    val boot: BootstrapResp?,
    val messageFetchSnapshot: BootstrapMessageFetchSnapshot?,
)
private fun appendDirectTimeout(meshLink: String, ms: Int): String =
    if (meshLink.contains('?')) "$meshLink&directTimeoutMs=$ms" else "$meshLink?directTimeoutMs=$ms"
internal fun stripHttpSchemePrefix(s: String): String = when {
    s.startsWith("https://") -> s.substring(8)
    s.startsWith("http://") -> s.substring(7)
    else -> s
}
internal fun buildEphemeralProfile(label: String, address: String, token: String, fallbackLabel: String): ServerProfile {
    val norm = normalizeAddress(address); if (norm.cleanAddress.isEmpty()) throw HubException(L.t("enterValidAddr")); val tok = token.ifEmpty { norm.token }.trim(); val lbl = label.trim()
    val def = if (norm.isTailcat || norm.isMesh) { fallbackLabel } else {
        stripHttpSchemePrefix(norm.cleanAddress)
    }
    return ServerProfile(id = EPHEMERAL_SERVER_ID, label = lbl.ifEmpty { def }, address = norm.cleanAddress, token = tok)
}
internal fun shouldRunBackgroundService(inForeground: Boolean, isConnected: Boolean, busyCount: Int): Boolean = !inForeground && isConnected && busyCount > 0
internal fun PebbleStore.syncBackgroundServiceImpl() { val busyNames = activeActivityBotNames(); if (shouldRunBackgroundService(inForeground = inForeground, isConnected = isConnected, busyCount = busyNames.size)) { BotActivityService.start(appContext, busyNames) } else { BotActivityService.stop(appContext) } }
internal suspend fun PebbleStore.cancelPendingConnectImpl() {
    connSeq += 1
    if (connState == ConnState.CONNECTING) {
        connState = ConnState.IDLE
        connError = ""
    }
    PebbleTunnel.stop()
}
internal suspend fun PebbleStore.connectUsingExistingTunnelImpl(
    profile: ServerProfile,
    tunnelUrl: String,
    matchedLink: String,
    token: String,
    inlineBootstrap: BootstrapResp? = null,
    onPhase: ((PairingPhase) -> Unit)? = null,
): Boolean {
    val connectStartedAtMs = SystemClock.elapsedRealtime()
    connSeq += 1
    val seq = connSeq
    stream.stop()
    online = false
    usingStandby = false
    bootstrapEtag = ""
    projectsEtag = ""
    val targetScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
    if (targetScope != activeCacheScope) { cancelAllPersistJobs(); bots = emptyList(); msgs.clear(); liveMessageIds.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear(); hydratedMessageBots.clear(); syncedMessageBots.clear(); messageEtags.clear(); commandsCache.clear(); tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear(); unread.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); routines.clear(); tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear(); ripples.clear(); ripplePosts.clear(); failedRipplePosts.clear(); rippleEventSeq.clear(); cloneActivity.clear(); activeCacheScope = targetScope; projectOutboxForActiveScope(); if (targetScope != null) { prehydrateCachedScope(targetScope) } }
    connState = ConnState.CONNECTING; connError = ""; serverInfo = null; unsupportedCaps = emptySet(); dismissedCompatProto = 0; updateStatus = null; updateChecking = false; meshStatus = null; cacheWindowProfiles = emptyList(); activeCacheProbes = emptyList(); lastCacheProbeEvent = null; contextStats = null; localEmbedStatus = null; projects = emptyList(); projectStatuses.clear(); projectsLoading = false; projectsBusy = emptySet(); vaultStatus = null; vaultItems = emptyList(); vaultLoading = false
    return try {
        onPhase?.invoke(PairingPhase.LOADING_WORKSPACE)
        val outcome = if (inlineBootstrap != null) {
            BootstrapFetchOutcome(
                data = BotsResp(
                    bots = inlineBootstrap.bots,
                    server = inlineBootstrap.server,
                    botPreviewsIncluded = inlineBootstrap.botPreviewsIncluded,
                ),
                boot = inlineBootstrap,
                messageFetchSnapshot = null,
            )
        } else {
            val client = ApiClient(tunnelUrl, token)
            fetchBootstrapOrBots(client, targetScope, fastTimeout = false)
        }
        val data = outcome.data
        val boot = outcome.boot
        if (seq != connSeq) return true
        val matchedNorm = normalizeAddress(matchedLink.ifEmpty { profile.address })
        val learnedDirect = boot?.directMeshLink.orEmpty().trim()
        if (learnedDirect.isNotEmpty()) {
            saveDirectMeshHintForProfile(learnedDirect, profile, matchedNorm.cleanAddress, true)
        }
        saveMeshEntryHints(boot?.meshEntryLinks, boot?.directMeshLink, profile)
        finishConnectedProfile(norm = matchedNorm, url = tunnelUrl, tok = token, isStandby = false, data = data, boot = boot, messageFetchSnapshot = outcome.messageFetchSnapshot, nextScope = targetScope, seq = seq, connectStartedAtMs = connectStartedAtMs)
        true
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        if ((e as? HubException)?.unauthorized == true) {
            if (seq == connSeq) handleConnectError(e)
            throw e
        }
        false
    }
}
internal object ConnectionBannerPolicy {
    const val EMPTY_CONTENT_DELAY_MS = 800L
    const val CACHED_CONTENT_DELAY_MS = 2_500L
    const val SILENT_RECONNECT_GRACE_MS = 2_500L
    const val MESH_SILENT_RECONNECT_GRACE_MS = 5_500L
    fun silentReconnectGraceMs(isMeshOrTailcat: Boolean): Long =
        if (isMeshOrTailcat) MESH_SILENT_RECONNECT_GRACE_MS else SILENT_RECONNECT_GRACE_MS
}
internal object ForegroundFailoverPolicy {
    const val SSE_CONSECUTIVE_FAILURE_THRESHOLD = 2
    const val FAILOVER_COOLDOWN_MS = 8_000L
    fun shouldTriggerFailover(
        consecutiveFailures: Int,
        inForeground: Boolean,
        hasActiveServer: Boolean,
        lastFailoverAtMs: Long,
        nowMs: Long,
    ): Boolean {
        if (!inForeground || !hasActiveServer) return false
        if (consecutiveFailures < SSE_CONSECUTIVE_FAILURE_THRESHOLD) return false
        if (lastFailoverAtMs > 0L && (nowMs - lastFailoverAtMs) < FAILOVER_COOLDOWN_MS) return false
        return true
    }
}
internal fun isRetryableTransientTunnelError(error: Throwable): Boolean {
    if (error is CancellationException) return false
    if ((error as? HubException)?.unauthorized == true) return false
    val msg = ((error as? HubException)?.message ?: error.message ?: "").lowercase()
    return msg.contains("tailcat dial udp") ||
        msg.contains("context deadline exceeded") ||
        msg.contains("host health probe timed out") ||
        msg.contains("connection reset by peer") ||
        msg.contains("broken pipe") ||
        msg.contains("unexpected eof")
}
internal fun extractUnauthorizedPeerShortId(error: Throwable): String? {
    val msg = ((error as? HubException)?.message ?: error.message ?: "").lowercase()
    if (!msg.contains("race health probe unauthorized status 401") &&
        !msg.contains("race health probe unauthorized status 403")
    ) {
        return null
    }
    val idx = msg.indexOf("from peer:")
    if (idx < 0) return null
    val rest = msg.substring(idx + "from peer:".length)
    val id = rest.takeWhile { it.isLetterOrDigit() }.trim()
    return id.ifEmpty { null }
}
internal fun isSiblingPeerUnauthorizedError(error: Throwable, primaryAddress: String): Boolean {
    if ((error as? HubException)?.unauthorized != true) return false
    val offending = extractUnauthorizedPeerShortId(error)?.lowercase() ?: return false
    val primary = extractMeshPeerIdFromUrl(primaryAddress)?.lowercase() ?: return false
    return !primary.startsWith(offending) && !offending.startsWith(primary)
}
internal suspend fun PebbleStore.connectProfileImpl(profile: ServerProfile, silent: Boolean = false, onPhase: ((PairingPhase) -> Unit)? = null, allowTransientRetry: Boolean = true) {
    val connectStartedAtMs = SystemClock.elapsedRealtime()
    val targetScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
    ClientDiagnosticsLogger.log(
        "info",
        "conn",
        "connect start: ${profile.label}",
        mapOf(
            "silent" to silent.toString(),
            "hasToken" to profile.token.isNotEmpty().toString(),
        ),
    )
    val keepConnectedDuringRace = silent && connState == ConnState.CONNECTED && bots.isNotEmpty() && targetScope == activeCacheScope
    connSeq += 1; val seq = connSeq; cancelAllMessageRetries(); stream.stop(); online = false; usingStandby = false; bootstrapEtag = ""; projectsEtag = ""
    if (targetScope != activeCacheScope) { cancelAllPersistJobs(); bots = emptyList(); msgs.clear(); liveMessageIds.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear(); hydratedMessageBots.clear(); syncedMessageBots.clear(); messageEtags.clear(); commandsCache.clear(); tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear(); unread.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); routines.clear(); tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear(); ripples.clear(); ripplePosts.clear(); failedRipplePosts.clear(); rippleEventSeq.clear(); cloneActivity.clear(); activeCacheScope = targetScope; projectOutboxForActiveScope(); if (targetScope != null) { prehydrateCachedScope(targetScope) } }
    val primaryNorm = normalizeAddress(profile.address)
    var silentGraceJob: kotlinx.coroutines.Job? = null
    if (keepConnectedDuringRace) {
        connError = ""
        val isMeshOrTunnel = isTailcat || isTailscale || primaryNorm.isMesh || primaryNorm.isTailcat || primaryNorm.isTailscale
        val graceMs = ConnectionBannerPolicy.silentReconnectGraceMs(isMeshOrTunnel)
        silentGraceJob = scope.launch {
            kotlinx.coroutines.delay(graceMs)
            if (connSeq == seq && connState == ConnState.CONNECTED && !online) {
                connState = ConnState.CONNECTING
            }
        }
    } else {
        connState = ConnState.CONNECTING; connError = ""; serverInfo = null; unsupportedCaps = emptySet(); dismissedCompatProto = 0; updateStatus = null; updateChecking = false; meshStatus = null; cacheWindowProfiles = emptyList(); activeCacheProbes = emptyList(); lastCacheProbeEvent = null; contextStats = null; localEmbedStatus = null; projects = emptyList(); projectStatuses.clear(); projectsLoading = false; projectsBusy = emptySet(); vaultStatus = null; vaultItems = emptyList(); vaultLoading = false
        onPhase?.invoke(PairingPhase.CONNECTING)
    }
    try {
    val candidates = mutableListOf<Pair<String, String>>(); val sbAddr = profile.standbyAddress.orEmpty().trim(); if (sbAddr.isNotEmpty()) candidates.add(sbAddr to profile.standbyToken.orEmpty()); for (fb in profile.fallbackHosts.orEmpty()) { val addr = fb.address.trim(); if (addr.isNotEmpty() && addr != sbAddr) { candidates.add(addr to fb.token.orEmpty()) } }
    val knownAddrsForLanMatch = buildList {
        add(profile.address)
        for ((addr, _) in candidates) add(addr)
        addAll(meshEntryHints(profile))
        directMeshHint(primaryNorm.cleanAddress)?.let { add(it) }
        directMeshHint(profileDirectHintKey(profile))?.let { add(it) }
    }
    val cachedLanPeers = LanDiscoveryBrowser.cachedPeersSnapshot(appContext)
    val cachedLanMeshLinks = LanDiscoveryBrowser.matchingLanMeshLinks(knownAddrsForLanMatch, cachedLanPeers)
    val cachedLanHttpUrls = LanDiscoveryBrowser.matchingLanHttpUrls(knownAddrsForLanMatch, cachedLanPeers)
    val cachedLanWinner = cachedLanRouteWinner(profile)
    val raceCandidates = buildRaceCandidates(profile, candidates, extraMeshLinks = cachedLanMeshLinks)
    val isTunnelPrimary = primaryNorm.isMesh || primaryNorm.isTailcat || primaryNorm.isTailscale
    var raceTriedDirectHint = false
    val mixedCandidates = mutableListOf<RaceCandidate<RacedEndpointWinner>>()
    val seenHttpClean = HashSet<String>()
    fun addHttpCandidate(idPrefix: String, rawAddr: String, rawTok: String, isStandby: Boolean, isCachedWinner: Boolean) {
        val fn = normalizeAddress(rawAddr)
        if (fn.cleanAddress.isEmpty() || fn.isMesh || fn.isTailcat || fn.isTailscale) return
        if (!seenHttpClean.add(fn.cleanAddress)) return
        val isLan = isPrivateLANHTTPAddress(fn.cleanAddress)
        mixedCandidates.add(
            RaceCandidate(
                id = "$idPrefix:${fn.cleanAddress}",
                isLanLocal = isLan,
                isCachedWinner = isCachedWinner && isLan,
                action = {
                    val tok = rawTok.ifEmpty { fn.token.ifEmpty { profile.token } }
                    val client = ApiClient(fn.cleanAddress, tok)
                    val (data, boot, msgSnapshot) = fetchBootstrapOrBots(client, targetScope, fastTimeout = !isLan, lanProbeTimeout = isLan)
                    RacedEndpointWinner(norm = fn, url = fn.cleanAddress, token = tok, isStandby = isStandby, usesTunnel = false, data = data, boot = boot, messageFetchSnapshot = msgSnapshot)
                },
            ),
        )
    }
    if (!cachedLanWinner.isNullOrEmpty()) {
        addHttpCandidate("cached", cachedLanWinner, profile.token, isStandby = cachedLanWinner != primaryNorm.cleanAddress, isCachedWinner = true)
    }
    if (!isTunnelPrimary) {
        addHttpCandidate("primary", primaryNorm.cleanAddress, profile.token, isStandby = false, isCachedWinner = false)
    }
    for ((idx, item) in candidates.withIndex()) {
        val (rawAddr, rawTok) = item
        addHttpCandidate("fallback:$idx", rawAddr, rawTok, isStandby = true, isCachedWinner = false)
    }
    for ((idx, lanUrl) in cachedLanHttpUrls.withIndex()) {
        addHttpCandidate("nsd:$idx", lanUrl, profile.token, isStandby = lanUrl != primaryNorm.cleanAddress, isCachedWinner = false)
    }
    if (raceCandidates.isNotEmpty()) {
        mixedCandidates.add(
            RaceCandidate(
                id = "tunnel-race",
                isLanLocal = false,
                isCachedWinner = false,
                action = {
                    val primaryPeerId = extractMeshPeerIdFromUrl(primaryNorm.cleanAddress).orEmpty()
                    val r = try {
                        PebbleTunnel.startRace(
                            candidates = raceCandidates,
                            defaultToken = profile.token,
                            directTimeoutMs = MOBILE_DIRECT_TIMEOUT_MS,
                            staggerMs = MOBILE_LAN_STAGGER_MS.toInt(),
                            directOnly = false,
                            onCellular = isOnPureCellular(appContext),
                            probePath = "/api/health",
                            primaryPeerId = primaryPeerId,
                        )
                    } catch (raceErr: Throwable) {
                        val legacyCandidates = legacyMeshFallbackCandidates(raceCandidates)
                        if (!isNoValidTunnelCandidatesError(raceErr) || legacyCandidates.isEmpty()) {
                            val isUnauth = (raceErr as? HubException)?.unauthorized == true
                            ClientDiagnosticsLogger.log(
                                if (isUnauth) "error" else "warn",
                                "conn",
                                "tunnel race failed: ${errText(raceErr, L.t("connFailed"))}",
                                mapOf("candidates" to raceCandidates.size.toString(), "unauthorized" to isUnauth.toString()),
                            )
                            throw raceErr
                        }
                        ClientDiagnosticsLogger.log("warn", "conn", "tunnel race retrying legacy mesh candidates", mapOf("count" to legacyCandidates.size.toString()))
                        PebbleTunnel.startRace(
                            candidates = legacyCandidates,
                            defaultToken = profile.token,
                            directTimeoutMs = MOBILE_DIRECT_TIMEOUT_MS,
                            staggerMs = MOBILE_LAN_STAGGER_MS.toInt(),
                            directOnly = false,
                            onCellular = isOnPureCellular(appContext),
                            probePath = "/api/health",
                            primaryPeerId = primaryPeerId,
                        )
                    }
                    val tok = r.token.ifEmpty { profile.token }
                    val client = ApiClient(r.url, tok)
                    val (data, boot, msgSnapshot) = fetchBootstrapOrBots(client, targetScope, fastTimeout = false)
                    val matchedNorm = normalizeAddress(r.matchedLink.ifEmpty { profile.address })
                    RacedEndpointWinner(norm = matchedNorm, url = r.url, token = tok, isStandby = !isTunnelPrimary, usesTunnel = true, data = data, boot = boot, messageFetchSnapshot = msgSnapshot)
                },
            ),
        )
    }
    if (mixedCandidates.size > 1) {
        try {
            val onCellular = isOnPureCellular(appContext)
            val hasNonLan = mixedCandidates.any { !it.isLanLocal && !it.isCachedWinner }
            val effectiveCandidates = if (onCellular && hasNonLan) mixedCandidates.filterNot { it.isLanLocal || it.isCachedWinner } else mixedCandidates
            val winner = EndpointRacer.race(
                effectiveCandidates,
                staggerMs = MOBILE_LAN_STAGGER_MS,
                // Never abort a multi-host race on a single candidate's 401: sibling LAN/mesh
                // peers can hold different per-host apiTokens, so other candidates must finish.
                shouldAbortImmediately = { false },
            )
            if (seq != connSeq) return
            if (!winner.usesTunnel) {
                scope.launch(kotlinx.coroutines.Dispatchers.IO) { runCatching { PebbleTunnel.stop() } }
                recordLanRouteWinner(profile, winner.norm.cleanAddress)
            }
            onPhase?.invoke(PairingPhase.LOADING_WORKSPACE)
            val learnedDirect = winner.boot?.directMeshLink.orEmpty().trim()
            if (learnedDirect.isNotEmpty()) {
                saveDirectMeshHintForProfile(learnedDirect, profile, winner.norm.cleanAddress, true)
            }
            saveMeshEntryHints(
                winner.boot?.meshEntryLinks,
                winner.boot?.directMeshLink,
                profile,
                verifiedCanonicalMesh = winner.usesTunnel && isCanonicalMeshUrl(winner.norm.cleanAddress),
            )
            finishConnectedProfile(norm = winner.norm, url = winner.url, tok = winner.token, isStandby = winner.isStandby, data = winner.data, boot = winner.boot, messageFetchSnapshot = winner.messageFetchSnapshot, nextScope = targetScope, seq = seq, connectStartedAtMs = connectStartedAtMs)
            return
        } catch (ce: CancellationException) {
            throw ce
        } catch (raceErr: Throwable) {
            if (seq != connSeq) return
            // Never wipe all cached directMeshHint / meshEntryHints on a single peer's 401
            // or a transient tunnel timeout — doing so collapses multi-candidate races to 1.
            if (isSiblingPeerUnauthorizedError(raceErr, primaryNorm.cleanAddress)) {
                ClientDiagnosticsLogger.log(
                    "warn",
                    "conn",
                    "ignoring sibling peer 401/403 so primary profile stays signed in: ${raceErr.message.orEmpty()}",
                )
                if (allowTransientRetry) {
                    runCatching { PebbleTunnel.stop() }
                    if (seq != connSeq) return
                    connectProfileImpl(profile, silent = silent, onPhase = onPhase, allowTransientRetry = false)
                    return
                }
                handleConnectError(HubException("connFailed", isKey = true))
                return
            }
            if (allowTransientRetry && isRetryableTransientTunnelError(raceErr)) {
                ClientDiagnosticsLogger.log(
                    "warn",
                    "conn",
                    "transient tunnel error, retrying silently with preserved mesh hints: ${raceErr.message.orEmpty()}",
                )
                runCatching { PebbleTunnel.stop() }
                if (seq != connSeq) return
                connectProfileImpl(profile, silent = silent, onPhase = onPhase, allowTransientRetry = false)
                return
            }
            handleConnectError(raceErr)
            return
        }
    } else if (isTunnelPrimary && (raceCandidates.size > 1 || hasDualPathMeshLink(primaryNorm.cleanAddress))) {
        if (tryConnectRace(profile, raceCandidates, directOnly = false, seq = seq, onPhase = onPhase)) return
        if (seq != connSeq) return
        raceTriedDirectHint = true
    }
    try { connectEndpoint(profile, profile.address, profile.token, isStandby = false, hasFallback = candidates.isNotEmpty(), skipDirectHint = raceTriedDirectHint, seq = seq, onPhase = onPhase) } catch (ce: CancellationException) {
        throw ce
    } catch (err: Throwable) {
        if (seq != connSeq) return
        if ((err as? HubException)?.unauthorized == true) { handleConnectError(err); return }
        if (!isTunnelPrimary && raceCandidates.size > 1) {
            if (tryConnectRace(profile, raceCandidates, directOnly = false, seq = seq, onPhase = onPhase)) return
            if (seq != connSeq) return
            raceTriedDirectHint = true
        }
        var lastErr = err
        for ((idx, item) in candidates.withIndex()) { val (addr, tok) = item; try { connectEndpoint(profile, addr, tok, isStandby = true, hasFallback = idx + 1 < candidates.size, skipDirectHint = raceTriedDirectHint, seq = seq, onPhase = onPhase); return } catch (ce: CancellationException) { throw ce } catch (e2: Throwable) { if (seq != connSeq) return; lastErr = e2 } }
        handleConnectError(lastErr)
    }
    } finally {
        silentGraceJob?.cancel()
    }
}
private suspend fun PebbleStore.tryConnectRace(profile: ServerProfile, candidates: List<TunnelRaceCandidate>, directOnly: Boolean, seq: Int, onPhase: ((PairingPhase) -> Unit)? = null): Boolean {
    if (candidates.isEmpty()) return false
    val connectStartedAtMs = SystemClock.elapsedRealtime()
    val nextScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
    return try {
        val primaryPeerId = extractMeshPeerIdFromUrl(normalizeAddress(profile.address).cleanAddress).orEmpty()
        val r = PebbleTunnel.startRace(
            candidates = candidates,
            defaultToken = profile.token,
            directTimeoutMs = MOBILE_DIRECT_TIMEOUT_MS,
            staggerMs = MOBILE_LAN_STAGGER_MS.toInt(),
            directOnly = directOnly,
            onCellular = isOnPureCellular(appContext),
            probePath = "/api/health",
            primaryPeerId = primaryPeerId,
        )
        if (seq != connSeq) return true
        onPhase?.invoke(PairingPhase.LOADING_WORKSPACE)
        val tok = r.token.ifEmpty { profile.token }
        val client = ApiClient(r.url, tok)
        val (data, boot, msgSnapshot) = fetchBootstrapOrBots(client, nextScope, fastTimeout = directOnly)
        if (seq != connSeq) return true
        val matchedNorm = normalizeAddress(r.matchedLink.ifEmpty { profile.address })
        val learnedDirect = boot?.directMeshLink.orEmpty().trim()
        if (learnedDirect.isNotEmpty()) {
            saveDirectMeshHintForProfile(learnedDirect, profile, matchedNorm.cleanAddress, true)
        }
        saveMeshEntryHints(boot?.meshEntryLinks, boot?.directMeshLink, profile)
        finishConnectedProfile(norm = matchedNorm, url = r.url, tok = tok, isStandby = false, data = data, boot = boot, messageFetchSnapshot = msgSnapshot, nextScope = nextScope, seq = seq, connectStartedAtMs = connectStartedAtMs)
        true
    } catch (ce: CancellationException) {
        throw ce
    } catch (t: Throwable) {
        ClientDiagnosticsLogger.log(
            "warn",
            "conn",
            "tryConnectRace failed: ${errText(t, L.t("connFailed"))}",
            mapOf("directOnly" to directOnly.toString(), "candidates" to candidates.size.toString()),
        )
        false
    }
}
private fun PebbleStore.handleConnectError(error: Throwable) {
    usingStandby = false
    val isUnauth = error is HubException && error.unauthorized
    val msg = if (isUnauth) error.message else errText(error, L.t("connFailed"))
    ClientDiagnosticsLogger.log(
        if (isUnauth) "error" else "warn",
        "conn",
        "connect failed: $msg",
        mapOf(
            "unauthorized" to isUnauth.toString(),
            "state" to if (isUnauth) "unauthorized" else "error",
        ),
    )
    if (error is HubException && error.unauthorized) {
        connState = ConnState.UNAUTHORIZED
        connError = error.message
        clearActiveNotificationsAndService()
    } else {
        connState = ConnState.ERROR
        connError = errText(error, L.t("connFailed"))
        syncBackgroundService()
    }
}
private fun PebbleStore.captureBootstrapMessageFetchSnapshot(activeBot: String?): BootstrapMessageFetchSnapshot? {
    val bid = activeBot?.takeIf { it.isNotBlank() } ?: return null
    return BootstrapMessageFetchSnapshot.capture(bid, msgs[bid].orEmpty(), messageUpdateSeq)
}
private suspend fun PebbleStore.fetchBootstrapOrBots(client: ApiClient, targetScope: String?, fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false): BootstrapFetchOutcome {
    val activeBot = activeChat?.takeIf { it.isNotBlank() }
    val sameCachedScope = targetScope != null && targetScope == activeCacheScope
    val etag = if (activeBot != null && sameCachedScope) messageEtags[activeBot].orEmpty() else ""
    val afterId = if (activeBot != null && sameCachedScope && etag.isNotEmpty() && activeBot in hydratedMessageBots) {
        msgs[activeBot].orEmpty().lastOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id.orEmpty()
    } else ""
    val msgSnapshot = captureBootstrapMessageFetchSnapshot(activeBot)
    return try {
        val res = client.fetchBootstrapConditional(activeBot = activeBot, messagesLimit = 200, activeBotEtag = etag, activeBotAfterId = afterId, ifNoneMatch = "", fastTimeout = fastTimeout, lanProbeTimeout = lanProbeTimeout) as ApiClient.BootstrapFetchResult.Modified
        if (res.etag.isNotEmpty()) bootstrapEtag = res.etag
        val boot = res.bootstrap
        BootstrapFetchOutcome(
            data = BotsResp(bots = boot.bots, server = boot.server, botPreviewsIncluded = boot.botPreviewsIncluded),
            boot = boot,
            messageFetchSnapshot = msgSnapshot,
        )
    } catch (e: HubException) {
        if (!e.isUnsupportedCapability) throw e
        bootstrapEtag = ""
        projectsEtag = ""
        BootstrapFetchOutcome(
            data = client.call<BotsResp>("/api/bots", fastTimeout = fastTimeout, lanProbeTimeout = lanProbeTimeout),
            boot = null,
            messageFetchSnapshot = null,
        )
    }
}
private fun PebbleStore.applyBootstrapSecondary(boot: BootstrapResp, validIds: Set<String>, seq: Int, messageFetchSnapshot: BootstrapMessageFetchSnapshot? = null): Boolean {
    if (seq != connSeq) return false
    var activeHandled = false
    val activeBot = boot.activeBotId?.takeIf { it.isNotBlank() && it == activeChat && it in validIds }
    var persistActivePair: Pair<String, Pair<List<ChatMessage>, String>>? = null
    Snapshot.withMutableSnapshot {
        boot.tasksByBot?.forEach { (bid, list) ->
            if (bid in validIds) {
                tasks[bid] = list
                list.forEach { t -> hydrateTaskLiveState(t); reconcileTaskOutbox(t.id, taskEvents[t.id].orEmpty(), t.queuedItems) }
                cloneActivity.syncTasksForBot(bid, list)
            }
        }
        boot.ripplesByBot?.forEach { (bid, list) ->
            if (bid in validIds) {
                ripples[bid] = list
            }
        }
        boot.settings?.let { applySettingsFromServer(it) }
        boot.nodes?.let { nodes = it }
        boot.takeovers?.let { takeovers = it }
        boot.desktopTargets?.let { tg ->
            desktopTargets = tg.targets.orEmpty()
            tg.activeTarget?.let { activeDesktopTarget = it }
        }
        boot.questions?.let { questions = it }
        boot.secrets?.let { secrets = it }
        boot.approvals?.let { approvals = it }
        boot.tailcat?.let { tailcat = it }
        boot.tailscale?.let { hostTailscale = it }
        boot.update?.let { updateStatus = it }
        boot.lanJoinRequests?.let { lanJoinRequests = it }
        if (activeBot != null) {
            val etag = boot.activeMessagesEtag.orEmpty()
            val cur = msgs[activeBot].orEmpty()
            val matchingSnapshot = messageFetchSnapshot?.takeIf { it.botId == activeBot }
            val preFetchIds = matchingSnapshot?.preFetchIds ?: emptySet()
            val updatedIds = matchingSnapshot?.let { collectUpdatedSince(cur, it.fetchStartUpdateSeq) } ?: emptySet()
            if (boot.activeMessagesNotModified == true) {
                val hasConcurrent = hasConcurrentDurableChangesSinceBootstrapStart(
                    current = cur,
                    preFetchIds = preFetchIds,
                    updatedIds = updatedIds,
                )
                hydratedMessageBots.add(activeBot)
                if (online) syncedMessageBots.add(activeBot)
                if (hasConcurrent) {
                    messageEtags.remove(activeBot)
                } else if (etag.isNotEmpty()) {
                    messageEtags[activeBot] = etag
                }
                if (messageSyncSeq[activeBot] == null) messageSyncSeq[activeBot] = 1
                activeHandled = true
            } else if (boot.activeMessages != null) {
                val mergeRes = resolveBootstrapActiveMessagesMerge(
                    fetched = boot.activeMessages,
                    isDelta = boot.activeMessagesDelta == true,
                    etag = etag,
                    current = cur,
                    preFetchIds = preFetchIds,
                    updatedIds = updatedIds,
                    combineDelta = { existing, delta -> combineDeltaMessages(existing, delta, limit = 200) },
                )
                val effectiveEtag = mergeRes.effectiveEtag
                val reconciledMsgs = reconcileAndApplyBotOutbox(activeBot, mergeRes.messages)
                if (effectiveEtag.isNotEmpty()) messageEtags[activeBot] = effectiveEtag else messageEtags.remove(activeBot)
                hydratedMessageBots.add(activeBot)
                if (online) syncedMessageBots.add(activeBot)
                liveMessageIds[activeBot]?.let { live -> val kept = reconciledMsgs.mapTo(HashSet()) { it.id }; live.retainAll(kept); if (live.isEmpty()) liveMessageIds.remove(activeBot) }
                if (msgs[activeBot] != reconciledMsgs) setBotMessagesDirect(activeBot, reconciledMsgs)
                val nextPreview = pickLastPreviewMessage(reconciledMsgs)
                if (nextPreview != null) {
                    if (last[activeBot] != nextPreview) last[activeBot] = nextPreview
                } else if (last[activeBot]?.id in preFetchIds) {
                    last.remove(activeBot)
                }
                messageSyncSeq[activeBot] = (messageSyncSeq[activeBot] ?: 0) + 1
                persistActivePair = activeBot to (reconciledMsgs to effectiveEtag)
                activeHandled = true
            }
        }
    }
    persistActivePair?.let { (bid, pair) -> persistBotCacheImmediate(bid, pair.first, pair.second) }
    val bgClient = api
    if (boot.settings == null) scope.launch { runCatching { bgClient.call<SettingsData>("/api/settings") }.getOrNull()?.let { s -> if (seq == connSeq) Snapshot.withMutableSnapshot { applySettingsFromServer(s) } } }
    if (boot.nodes == null) scope.launch { runCatching { bgClient.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes?.let { if (seq == connSeq) nodes = it } }
    if (boot.takeovers == null) scope.launch { runCatching { bgClient.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items?.let { if (seq == connSeq) takeovers = it } }
    if (boot.desktopTargets == null) scope.launch { runCatching { bgClient.call<TargetsResp>("/api/desktop/targets") }.getOrNull()?.let { tg -> if (seq == connSeq) { desktopTargets = tg.targets.orEmpty(); tg.activeTarget?.let { activeDesktopTarget = it } } } }
    if (boot.questions == null) scope.launch { runCatching { bgClient.call<QuestionsResp>("/api/questions") }.getOrNull()?.items?.let { if (seq == connSeq) questions = it } }
    if (boot.secrets == null) scope.launch { runCatching { bgClient.call<SecretsResp>("/api/secrets") }.getOrNull()?.items?.let { if (seq == connSeq) secrets = it } }
    if (boot.approvals == null) scope.launch { runCatching { bgClient.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items?.let { if (seq == connSeq) approvals = it } }
    if (boot.tailcat == null) scope.launch { runCatching { bgClient.call<TailcatStatus>("/api/tailcat") }.getOrNull()?.let { if (seq == connSeq) tailcat = it } }
    if (boot.tailscale == null) scope.launch { runCatching { bgClient.call<HostTailscaleStatus>("/api/tailscale") }.getOrNull()?.let { if (seq == connSeq) hostTailscale = it } }
    if (boot.update == null) scope.launch { runCatching { bgClient.call<UpdateStatus>("/api/update") }.getOrNull()?.let { if (seq == connSeq) updateStatus = it } }
    if (boot.lanJoinRequests == null) scope.launch { if (seq == connSeq) refreshLANJoinRequests() }
    syncBackgroundService()
    return activeHandled
}
private suspend fun PebbleStore.connectEndpoint(profile: ServerProfile, rawAddress: String, rawToken: String, isStandby: Boolean, hasFallback: Boolean = false, skipDirectHint: Boolean = false, seq: Int, onPhase: ((PairingPhase) -> Unit)? = null) {
    val connectStartedAtMs = SystemClock.elapsedRealtime()
    val norm = normalizeAddress(rawAddress); var tok = rawToken.ifEmpty { norm.token }; var url = norm.cleanAddress
    val nextScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
    try {
        var fetchedPair: BootstrapFetchOutcome? = null
        val profileHintKey = profileDirectHintKey(profile)
        val onPureCellular = isOnPureCellular(appContext)
        val cachedDirect = if (skipDirectHint) null else (directMeshHint(norm.cleanAddress) ?: if (!isStandby) directMeshHint(profileHintKey) else null)
        if (cachedDirect != null &&
            cachedDirect != norm.cleanAddress &&
            !(onPureCellular && isPrivateLanOnlyMeshLink(cachedDirect)) &&
            (norm.isTailcat || norm.isTailscale || norm.isMesh || isPrivateLANHTTPAddress(norm.cleanAddress))) {
            try {
                val fastLink = appendDirectTimeout(cachedDirect, MOBILE_DIRECT_TIMEOUT_MS)
                val r = PebbleTunnel.start(fastLink, tok)
                if (seq != connSeq) return
                onPhase?.invoke(PairingPhase.LOADING_WORKSPACE)
                val fastTok = if (tok.isEmpty() && r.token.isNotEmpty()) r.token else tok
                val fastClient = ApiClient(r.url, fastTok)
                fetchedPair = fetchBootstrapOrBots(fastClient, nextScope, fastTimeout = true)
                url = r.url
                tok = fastTok
            } catch (ce: CancellationException) {
                throw ce
            } catch (fastErr: Throwable) {
                if (seq != connSeq) return
                clearDirectMeshHint(norm.cleanAddress)
                if (!isStandby) clearDirectMeshHint(profileHintKey)
            }
        }
        if (fetchedPair == null) {
            if (norm.isTailscale) { if (mobileTailscale?.state != "running") { val st = PebbleTunnel.tailscaleStart(appContext, controlUrl = tsControlUrl); mobileTailscale = st; if (st.state == "needs_login" && !st.authUrl.isNullOrBlank()) { onOpenExternalUrl?.invoke(st.authUrl) } }; val r = PebbleTunnel.start(norm.cleanAddress, tok); if (seq != connSeq) return; url = r.url; if (tok.isEmpty() && r.token.isNotEmpty()) tok = r.token } else if (norm.isTailcat || norm.isMesh) { val r = PebbleTunnel.start(norm.cleanAddress, tok); if (seq != connSeq) return; url = r.url; if (tok.isEmpty() && r.token.isNotEmpty()) tok = r.token } else { scope.launch(kotlinx.coroutines.Dispatchers.IO) { runCatching { PebbleTunnel.stop() } } }
            if (seq != connSeq) return
            onPhase?.invoke(PairingPhase.LOADING_WORKSPACE)
            val client = ApiClient(url, tok)
            val useLanProbe = hasFallback && isPrivateLANHTTPAddress(norm.cleanAddress)
            fetchedPair = fetchBootstrapOrBots(client, nextScope, fastTimeout = false, lanProbeTimeout = useLanProbe)
        }
        if (seq != connSeq) return
        val (data, boot, msgSnapshot) = fetchedPair
        val learnedDirect = boot?.directMeshLink.orEmpty().trim()
        if (learnedDirect.isNotEmpty()) {
            val sbNorm = normalizeAddress(profile.standbyAddress.orEmpty()).cleanAddress
            saveDirectMeshHintForProfile(learnedDirect, profile, norm.cleanAddress, !isStandby || (sbNorm.isNotEmpty() && norm.cleanAddress == sbNorm))
        }
        saveMeshEntryHints(boot?.meshEntryLinks, boot?.directMeshLink, profile)
        if (!isStandby && (tok != profile.token || norm.cleanAddress != profile.address)) { if (profile.id == EPHEMERAL_SERVER_ID || ephemeralServer?.id == profile.id) { ephemeralServer = profile.copy(address = norm.cleanAddress, token = tok) } else { val list = servers.toMutableList(); val idx = list.indexOfFirst { it.id == profile.id }; if (idx >= 0) { list[idx] = list[idx].copy(address = norm.cleanAddress, token = tok); servers = list; persistServers() } } }
        finishConnectedProfile(norm = norm, url = url, tok = tok, isStandby = isStandby, data = data, boot = boot, messageFetchSnapshot = msgSnapshot, nextScope = nextScope, seq = seq, connectStartedAtMs = connectStartedAtMs)
    } catch (err: Throwable) { throw err }
}
private suspend fun PebbleStore.finishConnectedProfile(norm: NormalizedAddress, url: String, tok: String, isStandby: Boolean, data: BotsResp, boot: BootstrapResp?, messageFetchSnapshot: BootstrapMessageFetchSnapshot? = null, nextScope: String?, seq: Int, connectStartedAtMs: Long? = null) {
        isTailcat = norm.isTailcat || norm.isMesh; isTailscale = norm.isTailscale; baseURL = url; authToken = tok; val client = ApiClient(url, tok); serverInfo = data.server; unsupportedCaps = emptySet(); val list = data.bots.orEmpty(); val prevScope = activeCacheScope; val sameScope = nextScope != null && nextScope == prevScope; val switchingScope = prevScope != null && prevScope != nextScope; val validIds = list.mapTo(HashSet(list.size)) { it.id }
        Snapshot.withMutableSnapshot {
            bots = list
            if (switchingScope) { pendingPinnedSync = null; pinnedSyncJob?.cancel(); pinnedSyncJob = null; settings = null; applyLocalBotListLayout(botListLayout.copy(pinnedIds = emptyList()), persist = false) } else { settings?.let { reconcilePinnedBotsFromSettings(it) } }
            if (!sameScope) { cancelAllPersistJobs(); msgs.clear(); liveMessageIds.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear(); hydratedMessageBots.clear(); messageEtags.clear() } else { msgs.keys.toList().filter { it !in validIds }.forEach { msgs.remove(it) }; messageSyncSeq.keys.toList().filter { it !in validIds }.forEach { messageSyncSeq.remove(it) }; loadingMessageBots = loadingMessageBots.filterTo(HashSet()) { it in validIds }; last.keys.toList().filter { it !in validIds }.forEach { last.remove(it) }; hydratedMessageBots.retainAll(validIds); liveMessageIds.keys.retainAll(validIds); messageEtags.keys.retainAll(validIds) }
            sseGen += 1; syncedMessageBots.clear(); tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear(); activeCacheScope = nextScope; unread.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); routines.clear(); tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear(); ripples.clear(); ripplePosts.clear(); rippleEventSeq.clear(); wakeups.clear(); cloneActivity.clear()
            list.forEach { cloneActivity.setMainBusy(it.id, it.isBusy); resolveBotOutboxFromQueuedItems(it.id, it.queuedItems) }
            projectOutboxForActiveScope()
            syncLiveTurnsFromBots(list); resetModelsCache()
        }
        Snapshot.withMutableSnapshot { usingStandby = isStandby; connState = ConnState.CONNECTED; connError = "" }
        // Start live SSE and apply active chat messages immediately before diagnostics, notifications, or disk snapshot persist.
        val previewsIncluded = data.botPreviewsIncluded == true
        startStream(url, tok)
        if (boot != null) {
            val activeHandled = applyBootstrapSecondary(boot, validIds, seq, messageFetchSnapshot)
            if (!activeHandled) {
                activeChat?.takeIf { it in validIds }?.let { bid -> scope.launch { if (seq == connSeq) runCatching { loadMessagesWithRetry(bid, force = true) } } }
            }
        } else {
            activeChat?.takeIf { it in validIds }?.let { bid -> scope.launch { if (seq == connSeq) runCatching { loadMessagesWithRetry(bid, force = true) } } }
            for (b in list) {
                scope.launch {
                    val (items, fetchedTasks, fetchedRipples) = coroutineScope { val msgDef = if (!previewsIncluded && b.id != activeChat) { async { runCatching { client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10") }.getOrNull()?.messages } } else null; val taskDef = async { runCatching { client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50") }.getOrNull()?.tasks }; val rippleDef = async { runCatching { client.call<RipplesResp>("/api/bots/${encodeURIComponent(b.id)}/ripples?limit=20") }.getOrNull()?.ripples }; Triple(msgDef?.await(), taskDef.await(), rippleDef.await()) }
                    if (seq != connSeq) return@launch; var persistMsgs: List<ChatMessage>? = null; var needSnapshotPersist = false
                    Snapshot.withMutableSnapshot { if (items != null) { if (items.size < 10 && b.id !in hydratedMessageBots) { val hydrated = mergeCachedWithInMemory(items, msgs[b.id].orEmpty()); hydratedMessageBots.add(b.id); if (msgs[b.id] != hydrated.messages) { msgs[b.id] = hydrated.messages }; persistMsgs = hydrated.messages }; pickLastPreviewMessage(items)?.let { m -> if (last[b.id] != m) { last[b.id] = m; needSnapshotPersist = true } } }; if (fetchedTasks != null) { tasks[b.id] = fetchedTasks; fetchedTasks.forEach { hydrateTaskLiveState(it) }; cloneActivity.syncTasksForBot(b.id, fetchedTasks) }; if (fetchedRipples != null) { ripples[b.id] = fetchedRipples } }
                    persistMsgs?.let { persistBotCacheImmediate(b.id, it, "") }
                    if (needSnapshotPersist) scheduleBotSnapshotPersist(); if (fetchedTasks != null) syncBackgroundService()
                }
            }
            scope.launch {
                coroutineScope {
                    val settingsDef = async { runCatching { client.call<SettingsData>("/api/settings") }.getOrNull() }; val nodesDef = async { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes }; val takeoversDef = async { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items }; val targetsDef = async { runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull() }; val questionsDef = async { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items }; val secretsDef = async { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items }; val approvalsDef = async { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items }; val s = settingsDef.await(); val n = nodesDef.await(); val to = takeoversDef.await(); val tg = targetsDef.await(); val q = questionsDef.await(); val sec = secretsDef.await(); val apr = approvalsDef.await()
                    if (seq == connSeq) { Snapshot.withMutableSnapshot { if (s != null) { applySettingsFromServer(s) }; if (n != null) nodes = n; if (to != null) takeovers = to; if (tg != null) { desktopTargets = tg.targets.orEmpty(); tg.activeTarget?.let { activeDesktopTarget = it } }; if (q != null) questions = q; if (sec != null) secrets = sec; if (apr != null) approvals = apr } }
                }
            }
            scope.launch { coroutineScope { val tailcatDef = async { runCatching { client.call<TailcatStatus>("/api/tailcat") }.getOrNull() }; val hostTsDef = async { runCatching { client.call<HostTailscaleStatus>("/api/tailscale") }.getOrNull() }; val updateDef = async { runCatching { client.call<UpdateStatus>("/api/update") }.getOrNull() }; val tc = tailcatDef.await(); val hts = hostTsDef.await(); val upd = updateDef.await(); if (seq == connSeq) { Snapshot.withMutableSnapshot { if (tc != null) tailcat = tc; if (hts != null) hostTailscale = hts; if (upd != null) updateStatus = upd } } } }
            scope.launch { if (seq == connSeq) refreshLANJoinRequests() }
        }
        applyBotPreviews(list)
        scope.launch { hydrateChatCache(nextScope, list, seq) }; persistBotSnapshotImmediate()
        ClientDiagnosticsLogger.attach(this); ClientDiagnosticsLogger.log("info", "conn", "connected to hub", mapOf("standby" to isStandby.toString())); if (connectStartedAtMs != null) { val connectMs = (SystemClock.elapsedRealtime() - connectStartedAtMs).coerceAtLeast(0L); val transport = when { norm.isTailcat -> "tailcat"; norm.isTailscale -> "tailscale"; norm.isMesh -> "mesh"; else -> "direct" }; ClientDiagnosticsLogger.log(if (connectMs >= 1500L) "warn" else "info", "perf", "hub_connect_perf (${connectMs}ms)", mapOf("connectMs" to connectMs.toString(), "transport" to transport, "standby" to isStandby.toString())) }; ClientDiagnosticsLogger.recordColdStartIfNeeded("hub_connected"); syncBackgroundService(); drainPendingNotificationInterrupts()
        if (!isEphemeralSession && boot?.canUpgradeDeviceToken == true && !tok.startsWith("pbd_") && tok.isNotBlank()) {
            val activeId = activeServerId
            scope.launch {
                if (seq != connSeq || activeId.isNullOrBlank()) return@launch
                val resp = runCatching {
                    client.call<UpgradeDeviceTokenResp>(
                        "/api/auth/upgrade-device-token",
                        method = "POST",
                        body = mapOf("deviceName" to android.os.Build.MODEL.orEmpty().ifBlank { "Android" }, "platform" to "android"),
                    )
                }.getOrNull()
                val newTok = resp?.token?.trim().orEmpty()
                if (seq != connSeq || !newTok.startsWith("pbd_")) return@launch
                val listCopy = servers.toMutableList()
                val idx = listCopy.indexOfFirst { it.id == activeId }
                if (idx >= 0) {
                    listCopy[idx] = listCopy[idx].copy(token = newTok)
                    servers = listCopy
                    persistServers()
                }
                authToken = newTok
                if (baseURL == url) {
                    startStream(url, newTok)
                }
                ClientDiagnosticsLogger.log("info", "conn", "upgraded legacy apiToken to cluster deviceToken", mapOf("tokenId" to resp?.tokenId.orEmpty()))
            }
        }
}
internal suspend fun PebbleStore.resumeImpl() {
    val cur = activeServer ?: return; if (baseURL.isEmpty()) return
    if (resumeInFlight) { resumePending = true; return }
    resumeInFlight = true
    try {
        do {
            resumePending = false
            val activeCur = activeServer ?: break
            val url = baseURL; val tok = authToken; val seq = connSeq
            if (url.isEmpty()) break
            try {
                val client = ApiClient(url, tok)
                // Prioritize the active chat's lightweight delta fetch in parallel with full bootstrap so new messages
                // arriving while backgrounded never wait behind manifest/secondary hydration.
                activeChat?.takeIf { it.isNotBlank() }?.let { bid ->
                    scope.launch { if (seq == connSeq) runCatching { loadMessagesWithRetry(bid, force = true) } }
                }
                if (!online) {
                    sseGen += 1
                    startStream(url, tok)
                }
                val isLanHttp = isPrivateLANHTTPAddress(url)
                val cachedBootEtag = if (bots.isNotEmpty()) bootstrapEtag else ""
                val (d, boot, msgSnapshot) = if (cachedBootEtag.isNotEmpty()) {
                    val activeBot = activeChat?.takeIf { it.isNotBlank() }
                    val msgEtag = if (activeBot != null) messageEtags[activeBot].orEmpty() else ""
                    val afterId = if (activeBot != null && msgEtag.isNotEmpty() && activeBot in hydratedMessageBots) {
                        msgs[activeBot].orEmpty().lastOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id.orEmpty()
                    } else ""
                    val capturedSnapshot = captureBootstrapMessageFetchSnapshot(activeBot)
                    try {
                        when (val res = client.fetchBootstrapConditional(activeBot = activeBot, messagesLimit = 200, activeBotEtag = msgEtag, activeBotAfterId = afterId, ifNoneMatch = cachedBootEtag, fastTimeout = !isLanHttp, lanProbeTimeout = isLanHttp)) {
                            is ApiClient.BootstrapFetchResult.NotModified -> {
                                if (seq != connSeq) return
                                if (res.etag.isNotEmpty()) bootstrapEtag = res.etag
                                if (!online) { sseGen += 1; startStream(url, tok) }
                                continue
                            }
                            is ApiClient.BootstrapFetchResult.Modified -> {
                                if (res.etag.isNotEmpty()) bootstrapEtag = res.etag
                                val b = res.bootstrap
                                BootstrapFetchOutcome(
                                    data = BotsResp(bots = b.bots, server = b.server, botPreviewsIncluded = b.botPreviewsIncluded),
                                    boot = b,
                                    messageFetchSnapshot = capturedSnapshot,
                                )
                            }
                        }
                    } catch (e: HubException) {
                        if (!e.isUnsupportedCapability) throw e
                        bootstrapEtag = ""
                        projectsEtag = ""
                        BootstrapFetchOutcome(
                            data = client.call<BotsResp>("/api/bots", fastTimeout = true),
                            boot = null,
                            messageFetchSnapshot = null,
                        )
                    }
                } else {
                    fetchBootstrapOrBots(client, activeCacheScope, fastTimeout = true)
                }
                if (seq != connSeq) return
                val learnedDirect = boot?.directMeshLink.orEmpty().trim()
                if (learnedDirect.isNotEmpty()) {
                    val addr = normalizeAddress(if (usingStandby) activeCur.standbyAddress.orEmpty().ifBlank { activeCur.address } else activeCur.address).cleanAddress
                    saveDirectMeshHintForProfile(learnedDirect, activeCur, addr, true)
                }
                saveMeshEntryHints(boot?.meshEntryLinks, boot?.directMeshLink, activeCur)
                serverInfo = d.server; val botList = d.bots.orEmpty(); val previewsIncluded = d.botPreviewsIncluded == true; val validIds = botList.mapTo(HashSet(botList.size)) { it.id }; bots = botList; if (applyBotPreviews(botList)) scheduleBotSnapshotPersist()
                botList.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }
                syncLiveTurnsFromBots(botList); syncBackgroundService(); if (!inForeground) { for (bid in cloneActivity.activeBotIds()) { syncBotActivityNotification(bid, immediate = true) } }; if (!online) { sseGen += 1; invalidateSyncedMessages(); startStream(url, tok) }
                if (boot != null) {
                    val activeHandled = applyBootstrapSecondary(boot, validIds, seq, msgSnapshot)
                    if (!activeHandled) {
                        activeChat?.let { bid -> loadMessages(bid, force = true); if (seq != connSeq) return }
                    }
                } else {
                    activeChat?.let { bid -> scope.launch { if (seq == connSeq) runCatching { loadMessages(bid, force = true) } } }
                    for (b in botList) {
                        scope.launch {
                            runCatching { client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50") }
                                .getOrNull()?.tasks?.let { t -> if (seq == connSeq) { tasks[b.id] = t; t.forEach { hydrateTaskLiveState(it) }; cloneActivity.syncTasksForBot(b.id, t); syncBackgroundService() } }
                        }
                        if (!previewsIncluded && b.id != activeChat) {
                            scope.launch {
                                runCatching { client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10") }
                                    .getOrNull()?.messages?.let { pickLastPreviewMessage(it) }?.let { m -> if (seq == connSeq) last[b.id] = m }
                            }
                        }
                    }
                    scope.launch { runCatching { client.call<SettingsData>("/api/settings") }.getOrNull()?.let { s -> if (seq == connSeq) { Snapshot.withMutableSnapshot { applySettingsFromServer(s) } } } }
                    scope.launch { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items?.let { if (seq == connSeq) approvals = it } }
                    scope.launch { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items?.let { if (seq == connSeq) questions = it } }
                    scope.launch { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items?.let { if (seq == connSeq) secrets = it } }
                    scope.launch { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items?.let { if (seq == connSeq) takeovers = it } }
                    scope.launch { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes?.let { if (seq == connSeq) nodes = it } }
                    scope.launch { runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull()?.let { t -> if (seq == connSeq) { desktopTargets = t.targets.orEmpty(); t.activeTarget?.let { activeDesktopTarget = it } } } }
                }
            } catch (t: Throwable) {
                if (seq == connSeq) {
                    ClientDiagnosticsLogger.log("warn", "conn", "resume failed, triggering silent reconnect: ${errText(t, L.t("connFailed"))}")
                    connectProfile(activeCur, silent = true)
                }
                break
            }
        } while (resumePending && baseURL.isNotEmpty() && activeServer != null)
    } finally {
        resumeInFlight = false
        resumePending = false
    }
}
internal fun PebbleStore.requestResyncSnapshot(url: String, tok: String, seq: Int) { if (url.isEmpty() || seq != connSeq) return; sseGen += 1; invalidateSyncedMessages(clearEtags = true); scope.launch { if (seq == connSeq) { resyncSnapshotImpl(url, tok, seq) } } }
internal suspend fun PebbleStore.resyncSnapshotImpl(url: String, tok: String, seq: Int) { if (url.isEmpty() || seq != connSeq) return; if (resyncInFlight) { resyncPending = true; return }; resyncInFlight = true; try { do { resyncPending = false; if (url.isEmpty() || seq != connSeq) break; resyncSnapshotPass(url, tok, seq) } while (resyncPending && seq == connSeq && url.isNotEmpty()) } finally { resyncInFlight = false; resyncPending = false } }
private suspend fun PebbleStore.resyncSnapshotPass(url: String, tok: String, seq: Int) {
    val client = ApiClient(url, tok); val (d, boot, msgSnapshot) = runCatching { fetchBootstrapOrBots(client, activeCacheScope) }.getOrNull() ?: return; if (seq != connSeq) return
    activeServer?.let { cur ->
        val learnedDirect = boot?.directMeshLink.orEmpty().trim()
        if (learnedDirect.isNotEmpty()) {
            val addr = normalizeAddress(if (usingStandby) cur.standbyAddress.orEmpty().ifBlank { cur.address } else cur.address).cleanAddress
            saveDirectMeshHintForProfile(learnedDirect, cur, addr, true)
        }
        saveMeshEntryHints(boot?.meshEntryLinks, boot?.directMeshLink, cur)
    }
    serverInfo = d.server; val botList = d.bots.orEmpty(); val previewsIncluded = d.botPreviewsIncluded == true; val validIds = botList.mapTo(HashSet(botList.size)) { it.id }; bots = botList; if (applyBotPreviews(botList)) scheduleBotSnapshotPersist()
    botList.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }
    syncLiveTurnsFromBots(botList); syncBackgroundService(); if (!inForeground) { for (bid in cloneActivity.activeBotIds()) { syncBotActivityNotification(bid, immediate = true) } }; sseGen += 1; invalidateSyncedMessages()
    if (boot != null) {
        val activeHandled = applyBootstrapSecondary(boot, validIds, seq, msgSnapshot)
        if (!activeHandled) {
            activeChat?.let { bid -> runCatching { loadMessages(bid, force = true) }; if (seq != connSeq) return }
        }
    } else {
        activeChat?.let { bid -> runCatching { loadMessages(bid, force = true) }; if (seq != connSeq) return }
        for (b in botList) {
            scope.launch {
                runCatching { client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50") }
                    .getOrNull()?.tasks?.let { t -> if (seq == connSeq) { tasks[b.id] = t; t.forEach { hydrateTaskLiveState(it) }; cloneActivity.syncTasksForBot(b.id, t); syncBackgroundService() } }
            }
            scope.launch {
                runCatching { client.call<RipplesResp>("/api/bots/${encodeURIComponent(b.id)}/ripples?limit=20") }
                    .getOrNull()?.ripples?.let { r -> if (seq == connSeq) ripples[b.id] = r }
            }
            if (!previewsIncluded && b.id != activeChat) {
                scope.launch {
                    runCatching { client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10") }
                        .getOrNull()?.messages?.let { pickLastPreviewMessage(it) }?.let { m -> if (seq == connSeq) last[b.id] = m }
                }
            }
        }
        scope.launch { runCatching { client.call<SettingsData>("/api/settings") }.getOrNull()?.let { if (seq == connSeq) { applySettingsFromServer(it) } } }
        scope.launch { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items?.let { if (seq == connSeq) approvals = it } }
        scope.launch { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items?.let { if (seq == connSeq) questions = it } }
        scope.launch { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items?.let { if (seq == connSeq) secrets = it } }
        scope.launch { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items?.let { if (seq == connSeq) takeovers = it } }
        scope.launch { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes?.let { if (seq == connSeq) nodes = it } }
        scope.launch { runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull()?.let { t -> if (seq == connSeq) { desktopTargets = t.targets.orEmpty(); t.activeTarget?.let { activeDesktopTarget = it } } } }
        scope.launch { runCatching { client.call<UpdateStatus>("/api/update") }.getOrNull()?.let { if (seq == connSeq) updateStatus = it } }
    }
}
internal suspend fun PebbleStore.connectEphemeralServerImpl(label: String, address: String, token: String) { val target = buildEphemeralProfile(label = label, address = address, token = token, fallbackLabel = L.t("remoteHostDefault")); ephemeralServer = target; connectProfile(target) }
internal suspend fun PebbleStore.addAndConnectServerImpl(label: String, address: String, token: String, standbyAddress: String? = null, standbyToken: String? = null, ephemeral: Boolean = false, onPhase: ((PairingPhase) -> Unit)? = null) {
    if (ephemeral) { connectEphemeralServerImpl(label = label, address = address, token = token); return }
    val norm = normalizeAddress(address); if (norm.cleanAddress.isEmpty()) throw HubException(L.t("enterValidAddr")); val tok = token.ifEmpty { norm.token }.trim(); val lbl = label.trim(); val sbTokTrim = standbyToken.orEmpty().trim()
    val sbParts = standbyAddress.orEmpty().split(',', '\n').map { it.trim() }
        .filter { it.isNotEmpty() }
    val fallbacks = mutableListOf<FallbackHost>()
    for (part in sbParts) { val fn = normalizeAddress(part); if (fn.cleanAddress.isNotEmpty()) { val ft = sbTokTrim.ifEmpty { fn.token.ifEmpty { null } }; fallbacks.add(FallbackHost(label = null, address = fn.cleanAddress, token = ft)) } }
    val sbAddr = fallbacks.firstOrNull()?.address; val sbTok = fallbacks.firstOrNull()?.token; val list = servers.toMutableList(); val existingIdx = list.indexOfFirst { it.address == norm.cleanAddress }; val target: ServerProfile
    if (existingIdx >= 0) { val cur = list[existingIdx]; target = cur.copy(label = lbl.ifEmpty { cur.label }, token = tok.ifEmpty { cur.token }, standbyAddress = if (!sbAddr.isNullOrEmpty()) sbAddr else cur.standbyAddress, standbyToken = if (!sbTok.isNullOrEmpty()) sbTok else cur.standbyToken, fallbackHosts = if (fallbacks.isNotEmpty()) fallbacks else cur.fallbackHosts); list[existingIdx] = target } else {
        val def = if (norm.isTailcat || norm.isMesh) { L.t("remoteHostDefault") } else {
            stripHttpSchemePrefix(norm.cleanAddress)
        }
        target = ServerProfile(id = System.currentTimeMillis().toString(), label = lbl.ifEmpty { def }, address = norm.cleanAddress, token = tok, standbyAddress = if (!sbAddr.isNullOrEmpty()) sbAddr else null, standbyToken = sbTok, fallbackHosts = if (fallbacks.isEmpty()) null else fallbacks); list.add(0, target)
    }
    val switchingServer = activeServerId != target.id || ephemeralServer != null; ephemeralServer = null; servers = list; activeServerId = target.id; persistServers(); if (switchingServer) { clearActiveNotificationsAndService() }; connectProfile(target, onPhase = onPhase)
}
internal suspend fun PebbleStore.selectServerImpl(id: String) { val target = servers.firstOrNull { it.id == id } ?: return; val switchingServer = activeServerId != id || ephemeralServer != null; ephemeralServer = null; activeServerId = id; persistServers(); if (switchingServer) { ClientDiagnosticsLogger.log("info", "conn", "switching server to ${target.label}"); clearActiveNotificationsAndService() }; connectProfile(target) }
internal suspend fun PebbleStore.removeServerImpl(id: String) {
    val list = servers.filterNot { it.id == id }
    scope.launch { chatCache.removeScope("profile:$id") }
    removeOutboxForScope("profile:$id")
    val removingActive = activeServerId == id; servers = list; if (removingActive) activeServerId = list.firstOrNull()?.id; persistServers(); if (!removingActive) return; clearActiveNotificationsAndService(); val next = list.firstOrNull()
    if (next != null) { connectProfile(next) } else {
        connSeq += 1; sseGen += 1; cancelAllPersistJobs(); activeCacheScope = null; hydratedMessageBots.clear(); syncedMessageBots.clear(); messageEtags.clear(); bootstrapEtag = ""; projectsEtag = ""; commandsCache.clear(); tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear(); stream.stop(); PebbleTunnel.stop(); baseURL = ""; authToken = ""; bots = emptyList(); msgs.clear(); liveMessageIds.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); tasks.clear(); taskEvents.clear(); taskOutbox.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear(); failedRipplePosts.clear(); wakeups.clear(); cloneActivity.clear(); takeovers = emptyList(); questions = emptyList(); secrets = emptyList(); approvals = emptyList(); activeTakeoverIds.clear(); activeApprovalIds.clear(); serverInfo = null; unsupportedCaps = emptySet(); dismissedCompatProto = 0; updateStatus = null; updateChecking = false; cacheWindowProfiles = emptyList(); activeCacheProbes = emptyList(); lastCacheProbeEvent = null; contextStats = null; localEmbedStatus = null; projects = emptyList(); projectStatuses.clear(); projectsLoading = false; projectsBusy = emptySet(); vaultStatus = null; vaultItems = emptyList(); vaultLoading = false; pendingPinnedSync = null; pinnedSyncJob?.cancel(); pinnedSyncJob = null; settings = null; applyLocalBotListLayout(botListLayout.copy(pinnedIds = emptyList()), persist = false); connState = ConnState.IDLE; connError = ""; syncBackgroundService()
    }
}
internal suspend fun PebbleStore.reconnectImpl(silent: Boolean = false) {
    val profile = activeServer ?: return
    if (silent) {
        beginSilentReconnectGate()
        try {
            connectProfile(profile, silent = true)
        } finally {
            endSilentReconnectGate()
        }
    } else {
        connectProfile(profile, silent = false)
    }
}
