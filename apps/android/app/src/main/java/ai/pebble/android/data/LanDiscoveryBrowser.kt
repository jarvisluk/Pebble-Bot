package ai.pebble.android.data

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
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

private val PEER_ID_TAIL_COMPOUND = Regex("-[0-9a-fA-F]{4}-[0-9a-fA-F]{6,16}$")
private val PEER_ID_TAIL_SINGLE = Regex("-[0-9a-fA-F]{8,16}$")

internal fun cleanDiscoveredHostName(raw: String): String {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return ""
    var s = trimmed
    val lower = s.lowercase()
    s = when {
        lower.endsWith(".local.") -> s.dropLast(7)
        lower.endsWith(".local") -> s.dropLast(6)
        else -> s
    }
    s = when {
        PEER_ID_TAIL_COMPOUND.containsMatchIn(s) -> s.replace(PEER_ID_TAIL_COMPOUND, "")
        PEER_ID_TAIL_SINGLE.containsMatchIn(s) -> s.replace(PEER_ID_TAIL_SINGLE, "")
        else -> s
    }
    s = s.trimEnd('-', '_', ' ').trimStart()
    return s.ifEmpty { trimmed }
}

internal fun resolvedDiscoveredHostName(txt: Map<String, String>, fallback: String): String {
    for (key in listOf("name", "hostname", "host")) {
        val v = txt[key]?.trim().orEmpty()
        if (v.isNotEmpty()) return cleanDiscoveredHostName(v)
    }
    return cleanDiscoveredHostName(fallback)
}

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
            if (cleanAddrs.size == 1) return "mesh://$peerId@${cleanAddrs[0]}"
            val extras = cleanAddrs.drop(1).joinToString(",")
            return "mesh://$peerId@${cleanAddrs[0]}?a=${encodeURIComponent(extras)}"
        }
}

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
    private var multicastLock: WifiManager.MulticastLock? = null
    private var discoveryListener: NsdManager.DiscoveryListener? = null
    private val discoveredByPeer = linkedMapOf<String, LANDiscoveredPeer>()
    private val livePeerIds = hashSetOf<String>()
    private val serviceKeyToPeer = hashMapOf<String, String>()
    private val seenServices = hashSetOf<String>()
    private val activeServiceCallbacks = mutableListOf<Any>()
    private val legacyResolveLock = Any()
    private val legacyResolveQueue = ArrayDeque<NsdServiceInfo>()
    private var legacyResolveBusy = false
    private var pruneRunnable: Runnable? = null

    fun start() {
        stop()
        val nsd = nsdManager ?: return
        scanning = true
        discoveredByPeer.clear()
        livePeerIds.clear()
        serviceKeyToPeer.clear()
        seenServices.clear()
        groups = emptyList()

        // 0ms instant hydration from last-known LAN peers cache.
        hydrateFromCache()

        runCatching {
            val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            val lock = wifi?.createMulticastLock("pebble-lan-discovery")
            lock?.setReferenceCounted(false)
            lock?.acquire()
            multicastLock = lock
        }
        val listener = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(regType: String) {}
            override fun onServiceFound(serviceInfo: NsdServiceInfo) {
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
        synchronized(legacyResolveLock) {
            legacyResolveQueue.clear()
            legacyResolveBusy = false
        }
        runCatching { if (multicastLock?.isHeld == true) multicastLock?.release() }
        multicastLock = null
        scanning = false
    }

    private fun hydrateFromCache() {
        val raw = cachePrefs.getString(CACHE_KEY, null) ?: return
        val payload = runCatching { HubJson.decodeFromString<CachedLanDiscoveryPayload>(raw) }.getOrNull() ?: return
        if (System.currentTimeMillis() - payload.savedAtMs > CACHE_TTL_MS) return
        val localIPs = localInterfaceIPAddresses()
        var loaded = false
        for (peer in payload.peers) {
            val key = peer.peerId.lowercase()
            if (key.isEmpty() || peer.addrs.isEmpty()) continue
            if (isLocalSelfPeerAddrs(peer.addrs, localIPs)) continue
            discoveredByPeer[key] = peer.copy(name = cleanDiscoveredHostName(peer.name))
            loaded = true
        }
        if (loaded) {
            groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
        }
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
        @Suppress("DEPRECATION")
        runCatching {
            nsd.resolveService(
                info,
                object : NsdManager.ResolveListener {
                    override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {
                        drainNextLegacyResolve(nsd)
                    }
                    override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                        ingestResolved(serviceInfo, serviceKey)
                        drainNextLegacyResolve(nsd)
                    }
                },
            )
        }.onFailure { drainNextLegacyResolve(nsd) }
    }

    private fun drainNextLegacyResolve(nsd: NsdManager) {
        val next = synchronized(legacyResolveLock) {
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
        val peerId = txt("peer").lowercase()
        if (peerId.isEmpty()) return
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
            meshLink = "mesh://$peerId@${addrs.first()}",
        )
        mainHandler.post {
            serviceKeyToPeer[serviceKey] = peer.peerId
            livePeerIds.add(peer.peerId)
            discoveredByPeer[peer.peerId] = peer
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
    }
}

private fun isPrivateLanIPv4(ip: String): Boolean {
    val parts = ip.split('.').mapNotNull { it.toIntOrNull() }
    if (parts.size != 4) return false
    if (parts[0] == 10) return true
    if (parts[0] == 172 && parts[1] in 16..31) return true
    if (parts[0] == 192 && parts[1] == 168) return true
    return false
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
    if (peers.isEmpty()) return emptyList()
    val grouped = linkedMapOf<String, MutableList<LANDiscoveredPeer>>()
    for (p in peers) {
        val key = p.meshId.ifEmpty { "peer:${p.peerId}" }
        grouped.getOrPut(key) { mutableListOf() }.add(p)
    }
    return grouped.entries.map { (meshId, list) ->
        val sorted = list.sortedWith(compareBy<LANDiscoveredPeer>({ tierRank(it.priorityTier) }, { it.displayName.lowercase() }, { it.peerId }))
        LANMeshGroup(meshId = meshId, primaryPeer = sorted.first(), peers = sorted)
    }.sortedBy { it.primaryPeer.displayName.lowercase() }
}
