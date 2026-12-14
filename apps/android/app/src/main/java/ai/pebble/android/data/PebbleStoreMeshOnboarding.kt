package ai.pebble.android.data

import android.net.Uri
import android.os.Build
import kotlinx.serialization.Serializable
import java.security.SecureRandom
import java.util.UUID

@Serializable
data class MeshInviteRecord(
    val id: String,
    val uri: String,
    val qrPath: String = "",
    val peerId: String = "",
    val inviterName: String = "",
    val createdAt: String = "",
    val expiresAt: String = "",
    val maxUses: Int = 1,
    val usedCount: Int = 0,
    val revoked: Boolean = false,
)

@Serializable
data class LANJoinRequestView(
    val id: String,
    val peerId: String = "",
    val name: String = "",
    val os: String = "",
    val role: String = "",
    val priorityTier: String = "",
    val remoteAddr: String = "",
    val sasCode: String = "",
    val status: String = "pending",
    val createdAt: String = "",
    val expiresAt: String = "",
)

@Serializable
data class LANJoinPending(
    val id: String,
    val sasCode: String,
    val inviterName: String? = null,
    val status: String = "pending",
    val targetLink: String? = null,
)

@Serializable
data class MeshJoinBootstrap(
    val meshId: String = "",
    val inviterPeerId: String = "",
    val inviterName: String = "",
    val meshLink: String = "",
    val fallbackLinks: List<String> = emptyList(),
    val token: String = "",
)

@Serializable
private data class MeshInviteCreateResp(
    val ok: Boolean = false,
    val invite: MeshInviteRecord? = null,
)

@Serializable
private data class MeshJoinResp(
    val ok: Boolean = false,
    val bootstrap: MeshJoinBootstrap? = null,
)

@Serializable
private data class LANJoinRequestsListResp(
    val requests: List<LANJoinRequestView> = emptyList(),
)

@Serializable
private data class LANJoinPollResp(
    val id: String = "",
    val status: String = "pending",
    val sasCode: String? = null,
    val bootstrap: MeshJoinBootstrap? = null,
)

data class ParsedMeshInvite(
    val peerId: String,
    val enrollToken: String,
    val addrs: List<String>,
    val relay: String,
    val tailcat: String,
    val name: String,
)

data class MobileLANJoinSession(
    val pending: LANJoinPending,
    val nonce: String,
    val tunnelUrl: String,
)

fun parseMeshInviteUri(raw: String): ParsedMeshInvite? {
    val clean = raw.trim().replace(Regex("[\\r\\n]+"), "")
    val lower = clean.lowercase()
    if (!lower.startsWith("pebble://join") && !lower.startsWith("bothub://join")) return null
    val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return null
    val peerId = uri.getQueryParameter("peer")?.trim().orEmpty()
    val enrollToken = uri.getQueryParameter("token")?.trim().orEmpty()
    if (peerId.isEmpty() || enrollToken.isEmpty()) return null
    val addrs = uri.getQueryParameters("addr")
        .flatMap { it.split(',') }
        .map { it.trim() }
        .filter { it.isNotEmpty() }
    return ParsedMeshInvite(
        peerId = peerId,
        enrollToken = enrollToken,
        addrs = addrs,
        relay = uri.getQueryParameter("relay")?.trim().orEmpty(),
        tailcat = uri.getQueryParameter("tc")?.trim().orEmpty(),
        name = uri.getQueryParameter("name")?.trim().orEmpty(),
    )
}

private fun buildInviteCandidateLinks(parsed: ParsedMeshInvite): List<String> {
    val out = mutableListOf<String>()
    fun appendQuery(base: String): String {
        val params = mutableListOf<String>()
        if (parsed.relay.isNotEmpty()) params.add("relay=${encodeURIComponent(parsed.relay)}")
        if (parsed.tailcat.isNotEmpty()) params.add("tc=${encodeURIComponent(parsed.tailcat)}")
        return if (params.isEmpty()) base else "$base?${params.joinToString("&")}"
    }
    for (addr in parsed.addrs) {
        out.add(appendQuery("mesh://${parsed.peerId}@$addr"))
    }
    if (parsed.relay.isNotEmpty()) {
        out.add("mesh://${parsed.peerId}?relay=${encodeURIComponent(parsed.relay)}")
    }
    if (parsed.tailcat.isNotEmpty()) {
        val tcLink = if (parsed.tailcat.lowercase().startsWith("tailcat://")) parsed.tailcat else "tailcat://${parsed.tailcat}"
        out.add(tcLink)
    }
    return out.distinct()
}

private fun randomHexNonce(byteCount: Int = 16): String {
    val bytes = ByteArray(byteCount)
    SecureRandom().nextBytes(bytes)
    return bytes.joinToString("") { "%02x".format(it) }
}

private fun PebbleStore.mobileClientPeerId(): String {
    val existing = prefs.getString("pebble.mobilePeerId", null).orEmpty().trim()
    if (existing.isNotEmpty()) return existing
    val created = "and-${UUID.randomUUID().toString().lowercase().replace("-", "").take(20)}"
    prefs.edit().putString("pebble.mobilePeerId", created).apply()
    return created
}

private fun mobileClientDeviceName(): String {
    val model = Build.MODEL.orEmpty().trim()
    val manufacturer = Build.MANUFACTURER.orEmpty().trim()
    if (model.isEmpty()) return "Android"
    if (manufacturer.isNotEmpty() && !model.startsWith(manufacturer, ignoreCase = true)) {
        return "${manufacturer.replaceFirstChar { it.uppercase() }} $model"
    }
    return model
}

suspend fun PebbleStore.createMeshInvite(): MeshInviteRecord {
    val resp = api.call<MeshInviteCreateResp>("/api/mesh/invites", method = "POST", body = emptyMap<String, Any?>())
    return resp.invite ?: throw HubException(t("opFailed"))
}

suspend fun PebbleStore.fetchMeshInviteQR(invite: MeshInviteRecord): ByteArray? {
    val path = invite.qrPath.ifEmpty { "/api/mesh/invites/${encodeURIComponent(invite.id)}/qr.png" }
    return runCatching { api.rawBytes(path) }.getOrNull()
}

suspend fun PebbleStore.refreshLANJoinRequests() {
    val resp = runCatching { api.call<LANJoinRequestsListResp>("/api/mesh/join-requests") }.getOrNull()
    if (resp != null) {
        lanJoinRequests = resp.requests
    }
}

suspend fun PebbleStore.approveLANJoinRequest(req: LANJoinRequestView) {
    runCatching {
        api.call<OkResp>("/api/mesh/join-requests/${encodeURIComponent(req.id)}/approve", method = "POST", body = emptyMap<String, Any?>())
    }.onSuccess {
        lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
        showToast(t("lanApproveDone", mapOf("name" to req.name.ifEmpty { "Device" })))
    }.onFailure {
        showToast(errText(it, t("opFailed")))
    }
}

suspend fun PebbleStore.rejectLANJoinRequest(req: LANJoinRequestView) {
    runCatching {
        api.call<OkResp>("/api/mesh/join-requests/${encodeURIComponent(req.id)}/reject", method = "POST", body = emptyMap<String, Any?>())
    }.onSuccess {
        lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
        showToast(t("lanRejectDone", mapOf("name" to req.name.ifEmpty { "Device" })))
    }.onFailure {
        showToast(errText(it, t("opFailed")))
    }
}

suspend fun PebbleStore.joinMeshViaInvite(rawInvite: String, label: String = "") {
    val parsed = parseMeshInviteUri(rawInvite) ?: throw HubException(t("invalidQr"))
    val candidates = buildInviteCandidateLinks(parsed)
    if (candidates.isEmpty()) throw HubException(t("connFailed"))

    val body = mapOf<String, Any?>(
        "enrollToken" to parsed.enrollToken,
        "peerId" to mobileClientPeerId(),
        "name" to mobileClientDeviceName(),
        "os" to "android",
        "role" to "client_only",
        "priorityTier" to "client_only",
    )

    var lastErr: Throwable = HubException(t("connFailed"))
    for (cand in candidates) {
        try {
            val tun = PebbleTunnel.start(cand, "")
            val joinClient = ApiClient(tun.url, "")
            val resp = joinClient.call<MeshJoinResp>("/api/mesh/join", method = "POST", body = body)
            val bs = resp.bootstrap ?: throw HubException(t("connFailed"))
            val primaryAddr = bs.meshLink.ifEmpty { cand }
            val hostLabel = label.trim().ifEmpty {
                bs.inviterName.ifEmpty { parsed.name.ifEmpty { "Pebble" } }
            }
            saveJoinedBootstrapServer(
                label = hostLabel,
                primaryAddress = primaryAddr,
                token = bs.token,
                bootstrap = bs,
            )
            return
        } catch (e: Throwable) {
            lastErr = e
        }
    }
    throw lastErr
}

suspend fun PebbleStore.requestMobileLANJoin(peer: LANDiscoveredPeer): MobileLANJoinSession {
    val tun = PebbleTunnel.start(peer.meshLink, "")
    val joinClient = ApiClient(tun.url, "")
    val nonce = randomHexNonce(16)
    val body = mapOf<String, Any?>(
        "peerId" to mobileClientPeerId(),
        "name" to mobileClientDeviceName(),
        "os" to "android",
        "role" to "client_only",
        "priorityTier" to "client_only",
        "nonce" to nonce,
    )
    val pending = joinClient.call<LANJoinPending>("/api/mesh/join-requests", method = "POST", body = body)
        .copy(targetLink = peer.meshLink)
    return MobileLANJoinSession(pending = pending, nonce = nonce, tunnelUrl = tun.url)
}

suspend fun PebbleStore.pollMobileLANJoin(session: MobileLANJoinSession, label: String = ""): String {
    val joinClient = ApiClient(session.tunnelUrl, "")
    val resp = joinClient.call<LANJoinPollResp>(
        "/api/mesh/join-requests/${encodeURIComponent(session.pending.id)}?nonce=${encodeURIComponent(session.nonce)}",
    )
    if (resp.status == "approved" && resp.bootstrap != null) {
        val bs = resp.bootstrap
        val primaryAddr = bs.meshLink.ifEmpty { session.pending.targetLink.orEmpty() }
        val hostLabel = label.trim().ifEmpty {
            bs.inviterName.ifEmpty { session.pending.inviterName.orEmpty().ifEmpty { "Pebble" } }
        }
        saveJoinedBootstrapServer(
            label = hostLabel,
            primaryAddress = primaryAddr,
            token = bs.token,
            bootstrap = bs,
        )
    }
    return resp.status
}

private suspend fun PebbleStore.saveJoinedBootstrapServer(
    label: String,
    primaryAddress: String,
    token: String,
    bootstrap: MeshJoinBootstrap,
) {
    val fallbacks = bootstrap.fallbackLinks
        .map { it.trim() }
        .filter { it.isNotEmpty() && it != primaryAddress }
        .distinct()
        .map { FallbackHost(address = it, token = token.ifEmpty { null }) }
    addAndConnectServer(
        label = label,
        address = primaryAddress,
        token = token,
        standbyAddress = null,
        standbyToken = null,
    )
    if (fallbacks.isNotEmpty()) {
        val activeId = activeServerId
        val list = servers.toMutableList()
        val idx = list.indexOfFirst { it.id == activeId }
        if (idx >= 0) {
            list[idx] = list[idx].copy(fallbackHosts = fallbacks)
            servers = list
            persistServers()
        }
    }
}
