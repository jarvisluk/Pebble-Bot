package ai.pebble.android.data

val ALL_DEVICE_PERMISSIONS: List<String> = listOf("agent", "exec", "files", "desktop")

val DEVICE_MAX_PERM_OPTIONS: List<String> = listOf("", "ask", "plan")

val DEVICE_ROLE_TIERS: List<String> = listOf("primary", "standard", "on_demand", "client_only")

data class PeerGatesPatch(
    val priorityTier: String? = null,
    val permissions: List<String>? = null,
    val maxPermissionMode: String? = null,
    val allowPeerView: Boolean? = null,
    val allowPeerControl: Boolean? = null,
    val allowPeerIntranet: Boolean? = null,
) {
    fun toBodyMap(forThinNode: Boolean = false): Map<String, Any?> = buildMap {
        priorityTier?.let { put("priorityTier", it.trim()) }
        permissions?.let { put("permissions", it.map { p -> p.trim().lowercase() }.filter { p -> p.isNotEmpty() }.distinct()) }
        maxPermissionMode?.let { put("maxPermissionMode", normalizeDeviceMaxPermMode(it)) }
        if (!forThinNode) {
            allowPeerView?.let { put("allowPeerView", it) }
            allowPeerControl?.let { put("allowPeerControl", it) }
            allowPeerIntranet?.let { put("allowPeerIntranet", it) }
        }
    }
}

fun buildPeerGatesPath(peer: MeshPeerItem): String {
    if (peer.sourceKind == "node") {
        return "/api/nodes/${encodeURIComponent(peer.id)}"
    }
    val target = if (peer.isSelf) "local" else peer.id
    return "/api/cluster/hosts/${encodeURIComponent(target)}"
}

fun effectivePeerPermissions(peer: MeshPeerItem?): List<String> {
    if (peer == null || peer.permissions == null) {
        return ALL_DEVICE_PERMISSIONS
    }
    val seen = LinkedHashSet<String>()
    val out = ArrayList<String>(peer.permissions.size)
    for (raw in peer.permissions) {
        val clean = raw.trim().lowercase()
        if (clean.isNotEmpty() && seen.add(clean)) {
            out.add(clean)
        }
    }
    return out
}

fun normalizeDeviceMaxPermMode(raw: String?): String {
    return when (raw?.trim()?.lowercase().orEmpty()) {
        "ask" -> "ask"
        "plan" -> "plan"
        else -> ""
    }
}

fun resolvePeerRoleTier(peer: MeshPeerItem?): String {
    val tier = peer?.priorityTier?.trim()?.lowercase().orEmpty()
    if (tier == "primary" || tier == "standard" || tier == "on_demand" || tier == "client_only") {
        return tier
    }
    return when (peer?.scheduleMode?.trim()?.lowercase().orEmpty()) {
        "client_only" -> "client_only"
        "on_demand" -> "on_demand"
        else -> "standard"
    }
}

fun isPeerExecutableHost(peer: MeshPeerItem?): Boolean {
    if (peer == null || !peer.online) return false
    if (resolvePeerRoleTier(peer) == "client_only") return false
    return effectivePeerPermissions(peer).contains("agent")
}

fun countOnlineExecutableHosts(peers: List<MeshPeerItem>): Int {
    var count = 0
    for (p in peers) {
        if (isPeerExecutableHost(p)) count += 1
    }
    return count
}

fun wouldLeaveNoExecutableHost(
    peer: MeshPeerItem,
    patch: PeerGatesPatch,
    onlineExecutableHostCount: Int,
): Boolean {
    if (!isPeerExecutableHost(peer)) return false
    if (onlineExecutableHostCount > 1) return false
    val nextTier = patch.priorityTier?.trim()?.lowercase() ?: resolvePeerRoleTier(peer)
    if (nextTier == "client_only") return true
    if (patch.permissions != null) {
        val hasAgent = patch.permissions.any { it.trim().lowercase() == "agent" }
        if (!hasAgent) return true
    }
    return false
}

fun canEditPeerGates(peer: MeshPeerItem?): Boolean {
    if (peer == null) return false
    return peer.isSelf || peer.online
}

fun toggleDevicePermission(
    current: List<String>,
    perm: String,
    enabled: Boolean,
): List<String> {
    val next = current.map { it.trim().lowercase() }.filter { it.isNotEmpty() }.toMutableSet()
    val cleanPerm = perm.trim().lowercase()
    if (cleanPerm.isNotEmpty()) {
        if (enabled) next.add(cleanPerm) else next.remove(cleanPerm)
    }
    val ordered = ArrayList<String>(next.size)
    for (k in ALL_DEVICE_PERMISSIONS) {
        if (next.remove(k)) ordered.add(k)
    }
    ordered.addAll(next)
    return ordered
}

fun formatDeviceGateError(err: Throwable, t: (String) -> String): String {
    if (err is HubException) {
        val code = err.code.trim()
        if (code == "device_gate_admin_required" || code == "peer_proxy_forbidden" || err.status == 403) {
            return t("deviceGatesAdminOnlyHint")
        }
        if (code == "unsupported_remote_gate_update") {
            return t("deviceGateUnsupportedNode")
        }
        if (err.message.isNotBlank()) return err.message
    }
    return errText(err, t("saveFailed"))
}
