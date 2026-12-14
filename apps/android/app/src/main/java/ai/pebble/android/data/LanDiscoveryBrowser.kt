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
import java.net.Inet4Address
import java.net.InetAddress
import java.util.concurrent.Executors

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
)

data class LANMeshGroup(
    val meshId: String,
    val primaryPeer: LANDiscoveredPeer,
    val peers: List<LANDiscoveredPeer>,
)

class LanDiscoveryBrowser(private val context: Context) {
    var groups by mutableStateOf<List<LANMeshGroup>>(emptyList())
        private set
    var scanning by mutableStateOf(false)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())
    private val resolverExec = Executors.newSingleThreadExecutor()
    private val nsdManager: NsdManager? =
        context.applicationContext.getSystemService(Context.NSD_SERVICE) as? NsdManager
    private var multicastLock: WifiManager.MulticastLock? = null
    private var discoveryListener: NsdManager.DiscoveryListener? = null
    private val discoveredByPeer = linkedMapOf<String, LANDiscoveredPeer>()
    private val seenServices = hashSetOf<String>()
    private var activeServiceCallbacks = mutableListOf<Any>()

    fun start() {
        stop()
        val nsd = nsdManager ?: return
        scanning = true
        discoveredByPeer.clear()
        seenServices.clear()
        groups = emptyList()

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
                synchronized(seenServices) {
                    if (!seenServices.add(key)) return
                }
                resolveServiceCompat(nsd, serviceInfo)
            }

            override fun onServiceLost(serviceInfo: NsdServiceInfo) {
                val key = "${serviceInfo.serviceName}.${serviceInfo.serviceType}"
                synchronized(seenServices) { seenServices.remove(key) }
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
        runCatching {
            nsd.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, listener)
        }.onFailure {
            scanning = false
        }
    }

    fun stop() {
        val nsd = nsdManager
        discoveryListener?.let { l ->
            runCatching { nsd?.stopServiceDiscovery(l) }
        }
        discoveryListener = null
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE && nsd != null) {
            for (cb in activeServiceCallbacks) {
                @Suppress("UNCHECKED_CAST")
                runCatching { nsd.unregisterServiceInfoCallback(cb as NsdManager.ServiceInfoCallback) }
            }
        }
        activeServiceCallbacks.clear()
        runCatching {
            if (multicastLock?.isHeld == true) multicastLock?.release()
        }
        multicastLock = null
        scanning = false
    }

    private fun resolveServiceCompat(nsd: NsdManager, info: NsdServiceInfo) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val cb = object : NsdManager.ServiceInfoCallback {
                override fun onServiceInfoCallbackRegistrationFailed(errorCode: Int) {}
                override fun onServiceUpdated(serviceInfo: NsdServiceInfo) {
                    ingestResolved(serviceInfo)
                }
                override fun onServiceLost() {}
                override fun onServiceInfoCallbackUnregistered() {}
            }
            activeServiceCallbacks.add(cb)
            runCatching {
                nsd.registerServiceInfoCallback(info, resolverExec, cb)
            }
        } else {
            @Suppress("DEPRECATION")
            nsd.resolveService(
                info,
                object : NsdManager.ResolveListener {
                    override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {}
                    override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                        ingestResolved(serviceInfo)
                    }
                },
            )
        }
    }

    private fun ingestResolved(info: NsdServiceInfo) {
        val attrs = info.attributes.orEmpty()
        fun txt(k: String): String = attrs[k]?.let { String(it, Charsets.UTF_8) }?.trim().orEmpty()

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
        val name = txt("name").ifEmpty { info.serviceName.orEmpty().ifEmpty { peerId.take(12) } }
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
            discoveredByPeer[peer.peerId] = peer
            groups = groupLanPeersByMesh(discoveredByPeer.values.toList())
        }
    }

    companion object {
        private const val SERVICE_TYPE = "_pebble._tcp."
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
        val sorted = list.sortedWith(
            compareBy<LANDiscoveredPeer>({ tierRank(it.priorityTier) }, { it.name.lowercase() }, { it.peerId }),
        )
        LANMeshGroup(
            meshId = meshId,
            primaryPeer = sorted.first(),
            peers = sorted,
        )
    }.sortedBy { it.primaryPeer.name.lowercase() }
}
