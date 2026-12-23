package ai.pebble.android.data

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface
import java.util.ArrayDeque
import java.util.concurrent.Executors

private fun isLanHexChar(c: Char): Boolean = (c in '0'..'9') || (c in 'a'..'f') || (c in 'A'..'F')
private fun isLanRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'

internal fun cleanDiscoveredHostName(raw: String): String {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return ""
    var end = trimmed.length
    if (end >= 7 && trimmed.regionMatches(end - 7, ".local.", 0, 7, ignoreCase = true)) {
        end -= 7
    } else if (end >= 6 && trimmed.regionMatches(end - 6, ".local", 0, 6, ignoreCase = true)) {
        end -= 6
    }
    if (end >= 4 && trimmed[end - 1] == ')') {
        var dStart = end - 1
        while (dStart > 0 && trimmed[dStart - 1] in '0'..'9') dStart -= 1
        if (dStart < end - 1 && dStart > 0 && trimmed[dStart - 1] == '(') {
            var wsStart = dStart - 1
            while (wsStart > 0 && isLanRegexWs(trimmed[wsStart - 1])) wsStart -= 1
            if (wsStart < dStart - 1) {
                end = wsStart
            }
        }
    }
    var h1Start = end
    while (h1Start > 0 && isLanHexChar(trimmed[h1Start - 1])) h1Start -= 1
    val h1Len = end - h1Start
    if (h1Len in 6..16 && h1Start > 0 && trimmed[h1Start - 1] == '-') {
        var matchedCompound = false
        if (h1Start >= 6 && trimmed[h1Start - 6] == '-') {
            matchedCompound = isLanHexChar(trimmed[h1Start - 5]) &&
                isLanHexChar(trimmed[h1Start - 4]) &&
                isLanHexChar(trimmed[h1Start - 3]) &&
                isLanHexChar(trimmed[h1Start - 2])
        }
        if (matchedCompound) {
            end = h1Start - 6
        } else if (h1Len >= 8) {
            end = h1Start - 1
        }
    }
    while (end > 0) {
        val c = trimmed[end - 1]
        if (c == '-' || c == '_' || c == ' ') end -= 1 else break
    }
    var start = 0
    while (start < end && trimmed[start].isWhitespace()) start += 1
    if (start >= end) return trimmed
    return if (start == 0 && end == trimmed.length) trimmed else trimmed.substring(start, end)
}

internal fun isValidFullPeerId(raw: String): Boolean {
    var s = raw.trim()
    if (s.lowercase().startsWith("peer:")) s = s.substring(5)
    if (s.length != 64) return false
    var nonZero = false
    for (c in s) {
        when (c) {
            in '0'..'9' -> if (c != '0') nonZero = true
            in 'a'..'f', in 'A'..'F' -> nonZero = true
            else -> return false
        }
    }
    return nonZero
}

private fun isValidPebbleService(serviceType: String?, txtService: String?): Boolean {
    val st = serviceType?.trim()?.lowercase().orEmpty()
    if (st.isNotEmpty()) {
        if (st.contains("_pebble-remote") || st.contains("_pebble-desktop") || !st.contains("_pebble._tcp")) {
            return false
        }
    }
    val svc = txtService?.trim()?.lowercase().orEmpty()
    if (svc.isNotEmpty() && svc != "pebble") {
        return false
    }
    return true
}

private fun extractHostIp(addr: String): String {
    val s = addr.trim()
    if (s.startsWith("[")) {
        val end = s.indexOf(']')
        return if (end > 1) s.substring(1, end) else ""
    }
    val colon = s.lastIndexOf(':')
    return if (colon > 0) s.substring(0, colon) else s
}

private fun mergeLanPeer(existing: LANDiscoveredPeer, incoming: LANDiscoveredPeer): LANDiscoveredPeer {
    val bestPeerId = if (isValidFullPeerId(existing.peerId)) existing.peerId else incoming.peerId
    val bestTier = if (tierRank(incoming.priorityTier) < tierRank(existing.priorityTier)) incoming.priorityTier else existing.priorityTier
    val cleanIncoming = cleanDiscoveredHostName(incoming.name)
    val bestName = when {
        existing.name.isBlank() -> cleanIncoming
        cleanIncoming.isNotBlank() && cleanIncoming.length < existing.name.length -> cleanIncoming
        else -> existing.name
    }
    val mergedAddrs = if (existing.meshPort == 0 || incoming.meshPort == 0 || existing.meshPort == incoming.meshPort) {
        (existing.addrs + incoming.addrs).filter { it.isNotBlank() }.distinct()
    } else {
        existing.addrs
    }
    val bestPort = if (existing.meshPort > 0) existing.meshPort else incoming.meshPort
    val bestLink = if (mergedAddrs.isNotEmpty() && isValidFullPeerId(bestPeerId)) {
        "$CANONICAL_MESH_URL_PREFIX${bestPeerId.lowercase()}@${mergedAddrs.first()}"
    } else {
        existing.meshLink.ifBlank { incoming.meshLink }
    }
    return existing.copy(
        peerId = bestPeerId.lowercase(),
        meshId = existing.meshId.ifBlank { incoming.meshId },
        hostId = existing.hostId.ifBlank { incoming.hostId },
        name = bestName,
        priorityTier = bestTier,
        meshPort = bestPort,
        httpPort = if (existing.httpPort > 0) existing.httpPort else incoming.httpPort,
        version = existing.version.ifBlank { incoming.version },
        addrs = mergedAddrs,
        meshLink = bestLink,
    )
}

internal fun deduplicateLanPeers(peers: List<LANDiscoveredPeer>): List<LANDiscoveredPeer> {
    if (peers.isEmpty()) return emptyList()
    val out = mutableListOf<LANDiscoveredPeer>()
    val byPeerId = hashMapOf<String, Int>()
    val byAddr = hashMapOf<String, Int>()
    val byHostPort = hashMapOf<String, Int>()

    fun index(idx: Int) {
        val p = out[idx]
        val pid = p.peerId.lowercase()
        if (pid.isNotEmpty()) byPeerId[pid] = idx
        val hk = cleanDiscoveredHostName(p.name).lowercase()
        for (a in p.addrs) {
            if (a.isBlank()) continue
            byAddr[a] = idx
            if (hk.isNotEmpty() && p.meshPort > 0) {
                val ip = extractHostIp(a)
                if (ip.isNotEmpty()) byHostPort["$hk|$ip|${p.meshPort}"] = idx
            }
        }
    }

    for (peer in peers) {
        val pid = peer.peerId.trim().lowercase()
        if (!isValidFullPeerId(pid) || peer.addrs.isEmpty() || peer.meshPort <= 0) continue
        if (!startsWithMeshScheme(peer.meshLink)) continue
        var matchIdx = byPeerId[pid]
        if (matchIdx == null) {
            for (a in peer.addrs) {
                val idx = byAddr[a]
                if (idx != null) { matchIdx = idx; break }
            }
        }
        if (matchIdx == null) {
            val hk = cleanDiscoveredHostName(peer.name).lowercase()
            if (hk.isNotEmpty()) {
                for (a in peer.addrs) {
                    val ip = extractHostIp(a)
                    if (ip.isNotEmpty()) {
                        val idx = byHostPort["$hk|$ip|${peer.meshPort}"]
                        if (idx != null) { matchIdx = idx; break }
                    }
                }
            }
        }
        if (matchIdx != null) {
            out[matchIdx] = mergeLanPeer(out[matchIdx], peer)
            index(matchIdx)
        } else {
            val normalized = peer.copy(
                peerId = pid,
                name = cleanDiscoveredHostName(peer.name),
                addrs = peer.addrs.filter { it.isNotBlank() }.distinct(),
                meshLink = "$CANONICAL_MESH_URL_PREFIX$pid@${peer.addrs.first()}",
            )
            out.add(normalized)
            index(out.lastIndex)
        }
    }
    return out
}

internal fun resolvedDiscoveredHostName(txt: Map<String, String>, fallback: String): String {
    for (key in listOf("name", "hostname", "host")) {
        val v = txt[key]?.trim().orEmpty()
        if (v.isNotEmpty()) return cleanDiscoveredHostName(v)
    }
    return cleanDiscoveredHostName(fallback)
}

@Immutable
@Serializable
data class LANDiscoveredPeer(
    val peerId: String,
    val meshId: String = "",
    val hostId: String = "",
    val name: String,
    val priorityTier: String = "standard",
    val meshPort: Int,
    val httpPort: Int = 0,
    val version: String = "",
    val addrs: List<String>,
    val meshLink: String,
) {
    val displayName: String
        get() = cleanDiscoveredHostName(name.ifBlank { peerId })

    val multiAddrMeshLink: String
        get() {
            val cleanAddrs = addrs.map { it.trim() }.filter { it.isNotEmpty() }
            if (cleanAddrs.isEmpty() || peerId.isEmpty()) return meshLink
            if (cleanAddrs.size == 1) return "$CANONICAL_MESH_URL_PREFIX$peerId@${cleanAddrs[0]}"
            val extras = cleanAddrs.drop(1).joinToString(",")
            return "$CANONICAL_MESH_URL_PREFIX$peerId@${cleanAddrs[0]}?a=${encodeURIComponent(extras)}"
        }
}

@Immutable
data class LANMeshGroup(
    val meshId: String,
    val primaryPeer: LANDiscoveredPeer,
    val peers: List<LANDiscoveredPeer>,
) {
    fun candidateMeshLinks(): List<String> {
        val out = mutableListOf<String>()
        val seen = HashSet<String>()
        fun add(link: String) {
            val trimmed = link.trim()
            if (trimmed.isNotEmpty() && seen.add(trimmed)) out.add(trimmed)
        }
        add(primaryPeer.multiAddrMeshLink)
        for (p in peers) {
            if (p.peerId != primaryPeer.peerId) add(p.multiAddrMeshLink)
        }
        return out
    }
}

@Serializable
private data class CachedLanDiscoveryPayload(
    val savedAtMs: Long,
    val peers: List<LANDiscoveredPeer>,
)

class LanDiscoveryBrowser(private val context: Context) {
    var groups by mutableStateOf<List<LANMeshGroup>>(emptyList())
        private set
    var scanning by mutableStateOf(false)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())
    private val resolverExec = Executors.newFixedThreadPool(4)
    private val nsdManager: NsdManager? =
        context.applicationContext.getSystemService(Context.NSD_SERVICE) as? NsdManager
    private val cachePrefs = context.applicationContext.getSharedPreferences(CACHE_PREFS, Context.MODE_PRIVATE)
    private val multicastLock = LanMulticastLockHelper(context, "pebble-lan-discovery")
    private var discoveryListener: NsdManager.DiscoveryListener? = null
    private val discoveredByPeer = linkedMapOf<String, LANDiscoveredPeer>()
    private val livePeerIds = hashSetOf<String>()
    private val serviceKeyToPeer = hashMapOf<String, String>()
    private val seenServices = hashSetOf<String>()
    private val activeServiceCallbacks = mutableListOf<Any>()
    private val legacyResolveLock = Any()
    private val legacyResolveQueue = ArrayDeque<NsdServiceInfo>()
    private var legacyResolveBusy = false
    private var legacyResolveSeq = 0
    private var legacyResolveTimeoutRunnable: Runnable? = null
    private var pruneRunnable: Runnable? = null

    fun start() {
        stop()
        val nsd = nsdManager ?: return
        scanning = true
        discoveredByPeer.clear()
        livePeerIds.clear()
        serviceKeyToPeer.clear()
        seenServices.clear()

        // 0ms instant hydration from last-known LAN peers cache before clearing visible groups.
        val hadHydrated = hydrateFromCache()
        if (!hadHydrated) {
            groups = emptyList()
        }

        multicastLock.acquire()
        val listener = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(regType: String) {}
            override fun onServiceFound(serviceInfo: NsdServiceInfo) {
                if (!isValidPebbleService(serviceInfo.serviceType, null)) return
                val key = "${serviceInfo.serviceName}.${serviceInfo.serviceType}"
                synchronized(seenServices) { if (!seenServices.add(key)) return }
                resolveServiceCompat(nsd, serviceInfo, key)
            }
            override fun onServiceLost(serviceInfo: NsdServiceInfo) {
                val key = "${serviceInfo.serviceName}.${serviceInfo.serviceType}"
                synchronized(seenServices) { seenServices.remove(key) }
                mainHandler.post {
                    val pid = serviceKeyToPeer.remove(key) ?: return@post
                    if (!serviceKeyToPeer.values.contains(pid)) {
                        livePeerIds.remove(pid)
                        discoveredByPeer.remove(pid)
                        groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
                    }
                }
            }
            override fun onDiscoveryStopped(serviceType: String) {
                mainHandler.post { scanning = false }
            }
            override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
                mainHandler.post { scanning = false }
                runCatching { nsd.stopServiceDiscovery(this) }
            }
            override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) {
                mainHandler.post { scanning = false }
            }
        }
        discoveryListener = listener
        runCatching { nsd.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, listener) }
            .onFailure { scanning = false }

        val pruner = Runnable { pruneUnconfirmedCachedPeers() }
        pruneRunnable = pruner
        mainHandler.postDelayed(pruner, CACHE_PRUNE_DELAY_MS)
    }

    fun stop() {
        pruneRunnable?.let { mainHandler.removeCallbacks(it) }
        pruneRunnable = null
        val nsd = nsdManager
        discoveryListener?.let { l -> runCatching { nsd?.stopServiceDiscovery(l) } }
        discoveryListener = null
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE && nsd != null) {
            for (cb in activeServiceCallbacks) {
                @Suppress("UNCHECKED_CAST")
                runCatching { nsd.unregisterServiceInfoCallback(cb as NsdManager.ServiceInfoCallback) }
            }
        }
        activeServiceCallbacks.clear()
        legacyResolveTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        legacyResolveTimeoutRunnable = null
        synchronized(legacyResolveLock) {
            legacyResolveQueue.clear()
            legacyResolveBusy = false
            legacyResolveSeq += 1
        }
        multicastLock.release()
        scanning = false
    }

    private fun hydrateFromCache(): Boolean {
        val raw = cachePrefs.getString(CACHE_KEY, null) ?: return false
        val payload = runCatching { HubJson.decodeFromString<CachedLanDiscoveryPayload>(raw) }.getOrNull() ?: return false
        if (System.currentTimeMillis() - payload.savedAtMs > CACHE_TTL_MS) return false
        val localIPs = localInterfaceIPAddresses()
        var loaded = false
        for (peer in payload.peers) {
            val key = peer.peerId.lowercase()
            if (!isValidFullPeerId(key) || peer.addrs.isEmpty() || peer.meshPort <= 0) continue
            if (!startsWithMeshScheme(peer.meshLink)) continue
            if (isLocalSelfPeerAddrs(peer.addrs, localIPs)) continue
            discoveredByPeer[key] = peer.copy(peerId = key, name = cleanDiscoveredHostName(peer.name))
            loaded = true
        }
        if (loaded) {
            groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
        }
        return loaded
    }

    private fun persistCache() {
        val livePeers = livePeerIds.mapNotNull { discoveredByPeer[it] }
        if (livePeers.isEmpty()) return
        val payload = CachedLanDiscoveryPayload(savedAtMs = System.currentTimeMillis(), peers = livePeers)
        runCatching {
            cachePrefs.edit().putString(CACHE_KEY, HubJson.encodeToString(payload)).apply()
        }
    }

    private fun pruneUnconfirmedCachedPeers() {
        val stale = discoveredByPeer.keys.filter { it !in livePeerIds }
        if (stale.isEmpty()) return
        for (k in stale) discoveredByPeer.remove(k)
        groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
    }

    private fun resolveServiceCompat(nsd: NsdManager, info: NsdServiceInfo, serviceKey: String) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val cb = object : NsdManager.ServiceInfoCallback {
                override fun onServiceInfoCallbackRegistrationFailed(errorCode: Int) {}
                override fun onServiceUpdated(serviceInfo: NsdServiceInfo) {
                    ingestResolved(serviceInfo, serviceKey)
                }
                override fun onServiceLost() {}
                override fun onServiceInfoCallbackUnregistered() {}
            }
            activeServiceCallbacks.add(cb)
            runCatching { nsd.registerServiceInfoCallback(info, resolverExec, cb) }
        } else {
            enqueueLegacyResolve(nsd, info, serviceKey)
        }
    }

    private fun enqueueLegacyResolve(nsd: NsdManager, info: NsdServiceInfo, serviceKey: String) {
        synchronized(legacyResolveLock) {
            if (legacyResolveBusy) {
                legacyResolveQueue.addLast(info)
                return
            }
            legacyResolveBusy = true
        }
        runLegacyResolve(nsd, info, serviceKey)
    }

    private fun runLegacyResolve(nsd: NsdManager, info: NsdServiceInfo, serviceKey: String) {
        val mySeq = synchronized(legacyResolveLock) {
            legacyResolveSeq += 1
            legacyResolveSeq
        }
        legacyResolveTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        val timeout = Runnable {
            val stale = synchronized(legacyResolveLock) { legacyResolveSeq != mySeq }
            if (!stale) drainNextLegacyResolve(nsd, expectedSeq = mySeq)
        }
        legacyResolveTimeoutRunnable = timeout
        mainHandler.postDelayed(timeout, LEGACY_RESOLVE_TIMEOUT_MS)
        @Suppress("DEPRECATION")
        runCatching {
            nsd.resolveService(
                info,
                object : NsdManager.ResolveListener {
                    override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {
                        drainNextLegacyResolve(nsd, expectedSeq = mySeq)
                    }
                    override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                        ingestResolved(serviceInfo, serviceKey)
                        drainNextLegacyResolve(nsd, expectedSeq = mySeq)
                    }
                },
            )
        }.onFailure { drainNextLegacyResolve(nsd, expectedSeq = mySeq) }
    }

    private fun drainNextLegacyResolve(nsd: NsdManager, expectedSeq: Int = -1) {
        val next = synchronized(legacyResolveLock) {
            if (expectedSeq >= 0 && legacyResolveSeq != expectedSeq) return
            legacyResolveTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
            legacyResolveTimeoutRunnable = null
            if (legacyResolveQueue.isEmpty()) {
                legacyResolveBusy = false
                null
            } else {
                legacyResolveQueue.removeFirst()
            }
        }
        if (next != null) {
            val nextKey = "${next.serviceName}.${next.serviceType}"
            runLegacyResolve(nsd, next, nextKey)
        }
    }

    private fun ingestResolved(info: NsdServiceInfo, serviceKey: String) {
        val attrs = info.attributes.orEmpty()
        val txtMap = LinkedHashMap<String, String>(attrs.size)
        for ((k, v) in attrs) {
            val str = v?.let { String(it, Charsets.UTF_8) }?.trim().orEmpty()
            if (str.isNotEmpty()) txtMap[k.lowercase()] = str
        }
        fun txt(k: String): String = txtMap[k].orEmpty()
        if (!isValidPebbleService(info.serviceType, txt("service"))) return
        val peerId = txt("peer").lowercase()
        if (!isValidFullPeerId(peerId)) return
        val meshPort = txt("mport").toIntOrNull()?.takeIf { it > 0 } ?: info.port
        if (meshPort <= 0) return
        val hosts = mutableListOf<InetAddress>()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            hosts.addAll(info.hostAddresses)
        } else {
            @Suppress("DEPRECATION")
            info.host?.let { hosts.add(it) }
        }
        val ipv4s = hosts
            .filterIsInstance<Inet4Address>()
            .mapNotNull { it.hostAddress?.takeIf { ip -> isPrivateLanIPv4(ip) } }
            .distinct()
        if (ipv4s.isEmpty()) return
        val addrs = ipv4s.map { "$it:$meshPort" }
        if (isLocalSelfPeerAddrs(addrs)) return
        val name = resolvedDiscoveredHostName(txtMap, info.serviceName.orEmpty().ifEmpty { peerId.take(12) })
        val peer = LANDiscoveredPeer(
            peerId = peerId,
            meshId = txt("mesh"),
            hostId = txt("host"),
            name = name,
            priorityTier = txt("tier").ifEmpty { "standard" },
            meshPort = meshPort,
            httpPort = txt("hport").toIntOrNull() ?: 0,
            version = txt("ver"),
            addrs = addrs,
            meshLink = "$CANONICAL_MESH_URL_PREFIX$peerId@${addrs.first()}",
        )
        mainHandler.post {
            serviceKeyToPeer[serviceKey] = peer.peerId
            livePeerIds.add(peer.peerId)
            val existing = discoveredByPeer[peer.peerId]
            discoveredByPeer[peer.peerId] = if (existing != null) mergeLanPeer(existing, peer) else peer
            persistCache()
            groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
        }
    }

    companion object {
        private const val SERVICE_TYPE = "_pebble._tcp."
        private const val CACHE_PREFS = "pebble_lan_discovery"
        private const val CACHE_KEY = "pebble.lanDiscovery.cache.v1"
        private const val CACHE_TTL_MS = 24L * 3600L * 1000L
        private const val CACHE_PRUNE_DELAY_MS = 3500L
        private const val LEGACY_RESOLVE_TIMEOUT_MS = 2500L

        /**
         * 0ms cold-start snapshot of recently discovered LAN peers persisted by LanDiscoveryBrowser.
         */
        fun cachedPeersSnapshot(context: Context, maxAgeMs: Long = CACHE_TTL_MS): List<LANDiscoveredPeer> {
            val prefs = runCatching {
                context.applicationContext.getSharedPreferences(CACHE_PREFS, Context.MODE_PRIVATE)
            }.getOrNull() ?: return emptyList()
            val raw = prefs.getString(CACHE_KEY, null) ?: return emptyList()
            val payload = runCatching { HubJson.decodeFromString<CachedLanDiscoveryPayload>(raw) }.getOrNull() ?: return emptyList()
            if (System.currentTimeMillis() - payload.savedAtMs > maxAgeMs) return emptyList()
            val localIPs = localInterfaceIPAddresses()
            return deduplicateLanPeers(
                payload.peers.filter { peer ->
                    val pid = peer.peerId.trim().lowercase()
                    isValidFullPeerId(pid) &&
                        peer.addrs.isNotEmpty() &&
                        peer.meshPort > 0 &&
                        startsWithMeshScheme(peer.meshLink) &&
                        !isLocalSelfPeerAddrs(peer.addrs, localIPs)
                },
            )
        }

        private fun extractKnownPeerIds(profileAddresses: List<String>): Set<String> {
            val known = HashSet<String>()
            for (raw in profileAddresses) {
                val trimmed = raw.trim()
                val rest = stripMeshSchemePrefix(trimmed) ?: continue
                val endIdx = rest.indexOfAny(charArrayOf('@', '?', '#', '/')).let { if (it < 0) rest.length else it }
                val pid = rest.substring(0, endIdx).trim().lowercase()
                if (pid.isNotEmpty()) known.add(pid)
            }
            return known
        }

        private fun matchingCachedPeers(
            profileAddresses: List<String>,
            cachedPeers: List<LANDiscoveredPeer>,
        ): List<LANDiscoveredPeer> {
            if (cachedPeers.isEmpty()) return emptyList()
            val knownPeerIds = extractKnownPeerIds(profileAddresses)
            if (knownPeerIds.isEmpty()) return emptyList()
            val matchedMeshIds = HashSet<String>()
            for (peer in cachedPeers) {
                if (peer.peerId.lowercase() in knownPeerIds && peer.meshId.isNotBlank()) {
                    matchedMeshIds.add(peer.meshId)
                }
            }
            return cachedPeers.filter { peer ->
                peer.peerId.lowercase() in knownPeerIds ||
                    (peer.meshId.isNotBlank() && peer.meshId in matchedMeshIds)
            }
        }

        /**
         * Returns candidate LAN direct HTTP URLs (`http://<ip>:<httpPort>`) from cached NSD peers
         * that belong to the same PeerID or MeshID as the profile's known addresses.
         */
        fun matchingLanHttpUrls(
            profileAddresses: List<String>,
            cachedPeers: List<LANDiscoveredPeer>,
        ): List<String> {
            val matched = matchingCachedPeers(profileAddresses, cachedPeers)
            if (matched.isEmpty()) return emptyList()
            val urls = mutableListOf<String>()
            val seen = HashSet<String>()
            for (peer in matched) {
                if (peer.httpPort <= 0) continue
                for (addr in peer.addrs) {
                    val host = extractHostIp(addr)
                    if (host.isEmpty()) continue
                    val url = "http://$host:${peer.httpPort}"
                    if (seen.add(url)) urls.add(url)
                }
            }
            return urls
        }

        /**
         * Returns candidate LAN `mesh://` multi-addr links from cached NSD peers matching
         * the profile's PeerID or MeshID.
         */
        fun matchingLanMeshLinks(
            profileAddresses: List<String>,
            cachedPeers: List<LANDiscoveredPeer>,
        ): List<String> {
            val matched = matchingCachedPeers(profileAddresses, cachedPeers)
            if (matched.isEmpty()) return emptyList()
            val links = mutableListOf<String>()
            val seen = HashSet<String>()
            for (peer in matched) {
                val link = peer.multiAddrMeshLink.trim()
                if (startsWithMeshScheme(link) && seen.add(link)) links.add(link)
            }
            return links
        }
    }
}

private fun isPrivateLanIPv4(ip: String): Boolean {
    val packed = parseIpv4Packed(ip)
    if (packed < 0L) return false
    val b0 = ((packed ushr 24) and 0xFFL).toInt()
    val b1 = ((packed ushr 16) and 0xFFL).toInt()
    return b0 == 10 || (b0 == 172 && b1 in 16..31) || (b0 == 192 && b1 == 168)
}

private fun localInterfaceIPAddresses(): Set<String> {
    val ips = hashSetOf("127.0.0.1", "::1", "localhost")
    runCatching {
        val ifaces = NetworkInterface.getNetworkInterfaces() ?: return@runCatching
        while (ifaces.hasMoreElements()) {
            val iface = ifaces.nextElement()
            val addrs = iface.inetAddresses
            while (addrs.hasMoreElements()) {
                val addr = addrs.nextElement()
                if (addr.isAnyLocalAddress || addr.isMulticastAddress) continue
                val raw = addr.hostAddress?.substringBefore('%')?.trim()?.lowercase().orEmpty()
                if (raw.isNotEmpty() && raw != "0.0.0.0" && raw != "::") {
                    ips.add(raw)
                }
            }
        }
    }
    return ips
}

internal fun isLocalSelfPeerAddrs(addrs: List<String>, localIPs: Set<String> = localInterfaceIPAddresses()): Boolean {
    return addrs.any { entry ->
        val raw = entry.trim()
        val host = when {
            raw.startsWith("[") -> raw.substringAfter("[").substringBefore("]")
            raw.count { it == ':' } == 1 -> raw.substringBefore(":")
            else -> raw
        }.substringBefore('%').trim().lowercase()
        host.isNotEmpty() && (host in localIPs || host.startsWith("127.") || host == "::1" || host == "localhost")
    }
}

private fun tierRank(tier: String): Int = when (tier.lowercase()) {
    "primary" -> 0
    "standard" -> 1
    "on_demand" -> 2
    else -> 3
}

internal fun groupLanPeersByMesh(peers: List<LANDiscoveredPeer>): List<LANMeshGroup> {
    val deduped = deduplicateLanPeers(peers)
    if (deduped.isEmpty()) return emptyList()
    val grouped = linkedMapOf<String, MutableList<LANDiscoveredPeer>>()
    for (p in deduped) {
        val key = p.meshId.ifEmpty { "peer:${p.peerId}" }
        grouped.getOrPut(key) { mutableListOf() }.add(p)
    }
    return grouped.entries.map { (meshId, list) ->
        val sorted = list.sortedWith(compareBy<LANDiscoveredPeer>({ tierRank(it.priorityTier) }, { it.displayName.lowercase() }, { it.peerId }))
        LANMeshGroup(meshId = meshId, primaryPeer = sorted.first(), peers = sorted)
    }.sortedBy { it.primaryPeer.displayName.lowercase() }
}
