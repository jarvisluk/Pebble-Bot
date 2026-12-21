package ai.pebble.android.data
import android.content.Context; import android.net.ConnectivityManager; import android.net.NetworkCapabilities; import android.net.Uri; import android.os.Build; import androidx.compose.runtime.Immutable; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.delay; import kotlinx.serialization.Serializable; import kotlinx.serialization.json.JsonElement; import kotlinx.serialization.json.decodeFromJsonElement; import java.security.SecureRandom; import java.time.Instant; import java.util.UUID
@Immutable @Serializable data class MeshInviteRecord(val id: String, val uri: String, val meshId: String = "", val meshSize: Int = 1, val qrUrl: String = "", val qrPath: String = "", val meshLink: String = "", val tailcatLink: String = "", val peerId: String = "", val inviterName: String = "", val createdAt: String = "", val expiresAt: String = "", val maxUses: Int = 1, val usedCount: Int = 0, val revoked: Boolean = false, val channels: List<String> = emptyList()) {
    val effectiveChannels: List<String>
        get() { if (channels.isNotEmpty()) return channels; val out = mutableListOf<String>(); if (uri.contains("&a=") || uri.contains("?a=")) out.add("lan"); if (uri.contains("&tc=") || uri.contains("?tc=")) out.add("tailcat"); if (uri.contains("&r=") || uri.contains("?r=")) out.add("relay"); return out }
    val remainingUses: Int
        get() = maxOf(0, maxUses - usedCount)
    val expiresAtEpochMs: Long?
        get() = parseIsoInstant(expiresAt)?.toEpochMilli()
}
@Serializable data class MeshInviteUsedEvent(val inviteId: String = "", val deviceName: String = "", val os: String = "", val role: String = "", val usedCount: Int = 0, val maxUses: Int = 1, val remainingUses: Int = 0, val exhausted: Boolean = false, val joinedAt: String = "")
@Serializable private data class MeshInvitesListResp(val invites: List<MeshInviteRecord> = emptyList())
@Immutable @Serializable data class LANJoinRequestView(val id: String, val peerId: String = "", val name: String = "", val os: String = "", val arch: String = "", val role: String = "", val priorityTier: String = "", val remoteAddr: String = "", val sasCode: String = "", val status: String = "pending", val source: String = "", val direction: String = "", val targetMeshId: String = "", val targetMeshName: String = "", val createdAt: String = "", val expiresAt: String = "")
@Immutable @Serializable data class LANJoinPending(val id: String, val sasCode: String, val inviterName: String? = null, val status: String = "pending", val targetLink: String? = null)
@Serializable data class MeshBootstrapPeer(val hostId: String = "", val peerId: String = "", val name: String = "", val priorityTier: String = "", val link: String = "", val online: Boolean = false)
@Serializable data class MeshJoinBootstrap(val meshId: String = "", val inviterPeerId: String = "", val inviterName: String = "", val meshLink: String = "", val fallbackLinks: List<String> = emptyList(), val token: String = "", val peers: List<MeshBootstrapPeer> = emptyList())
@Serializable private data class MeshInviteCreateResp(val ok: Boolean = false, val invite: MeshInviteRecord? = null)
@Serializable private data class MeshJoinResp(val ok: Boolean = false, val status: String = "", val requestId: String = "", val id: String = "", val sasCode: String = "", val pollNonce: String = "", val inviterName: String = "", val bootstrap: MeshJoinBootstrap? = null, val appBootstrap: JsonElement? = null)
@Serializable private data class LANJoinRequestsListResp(val requests: List<LANJoinRequestView> = emptyList())
@Serializable private data class LANJoinPollResp(val id: String = "", val status: String = "pending", val sasCode: String? = null, val bootstrap: MeshJoinBootstrap? = null, val appBootstrap: JsonElement? = null)
fun formatSasCode(raw: String): String {
    val digits = raw.filter { !it.isWhitespace() }
    return if (digits.length == 6) "${digits.substring(0, 3)} ${digits.substring(3)}" else raw
}
fun formatJoinPlatform(os: String, arch: String = ""): String {
    val rawOS = os.trim()
    val osLabel = when (rawOS.lowercase()) {
        "ios" -> "iOS"
        "darwin", "macos" -> "macOS"
        "android" -> "Android"
        "windows" -> "Windows"
        "linux" -> "Linux"
        else -> rawOS
    }
    val cleanArch = arch.trim()
    return when {
        osLabel.isNotEmpty() && cleanArch.isNotEmpty() -> "$osLabel · $cleanArch"
        osLabel.isNotEmpty() -> osLabel
        else -> cleanArch
    }
}
enum class PairingDirection { SAME_MESH, JOIN_TARGET, PULL_TARGET, CHOOSE }
fun resolvePairingDirection(localMeshID: String, localMeshSize: Int, targetMeshID: String, targetMeshSize: Int): PairingDirection {
    val localId = localMeshID.trim()
    val targetId = targetMeshID.trim()
    if (localId.isNotEmpty() && localId == targetId) return PairingDirection.SAME_MESH
    if (localMeshSize <= 1) return PairingDirection.JOIN_TARGET
    if (targetMeshSize <= 1) return PairingDirection.PULL_TARGET
    return PairingDirection.CHOOSE
}
data class MeshPairingContext(val meshId: String, val meshSize: Int, val meshName: String)
data class ParsedMeshInvite(val peerId: String, val enrollToken: String, val addrs: List<String>, val relay: String, val tailcat: String, val name: String, val meshId: String = "", val meshSize: Int = 1)
data class MobileLANJoinSession(val pending: LANJoinPending, val nonce: String, val tunnelUrl: String, val matchedLink: String = "", val groupLinks: List<String> = emptyList())
fun parseMeshInviteUri(raw: String): ParsedMeshInvite? {
    val clean = stripLineBreaksFast(raw); val lower = clean.lowercase()
    val isJoin = lower.startsWith("pebble://join") || lower.startsWith("bothub://join") || lower.startsWith("pebble-mesh://join")
    val isPair = lower.startsWith("pebble://pair") || lower.startsWith("pebble-remote://pair") || lower.startsWith("pebble-mesh://pair")
    if (!isJoin && !isPair) return null
    val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return null
    fun qp(vararg keys: String): String { for (k in keys) { val v = uri.getQueryParameter(k)?.trim().orEmpty(); if (v.isNotEmpty()) return v }; return "" }
    val rawPeer = qp("p", "peer")
    val enrollToken = qp("t", "token")
    val hostUrl = qp("host")
    val peerId = if (rawPeer.isNotEmpty()) rawPeer else if (isPair && hostUrl.isNotEmpty()) hostUrl else return null
    if (isPair && enrollToken.isEmpty() && qp("invite").isEmpty()) return null
    val addrs = (uri.getQueryParameters("a") + uri.getQueryParameters("addr")).flatMap { it.split(',') }
        .map { it.trim() }
        .filter { it.isNotEmpty() }
        .distinct()
        .ifEmpty { if (hostUrl.isNotEmpty()) listOf(hostUrl.removePrefix("http://").removePrefix("https://").trimEnd('/')) else emptyList() }
    val meshSize = qp("s", "size").toIntOrNull()?.takeIf { it > 0 } ?: 1
    return ParsedMeshInvite(peerId = peerId, enrollToken = enrollToken, addrs = addrs, relay = qp("r", "relay"), tailcat = qp("tc", "tailcat"), name = qp("n", "name"), meshId = qp("m", "mesh"), meshSize = meshSize)
}
internal fun isOnPureCellular(context: Context): Boolean = runCatching {
    val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return false
    val caps = cm.getNetworkCapabilities(cm.activeNetwork ?: return false) ?: return false
    caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) &&
        !caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) &&
        !caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) &&
        !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
}.getOrDefault(false)
internal fun isCgnatIpv4Host(host: String): Boolean {
    if (!host.startsWith("100.")) return false
    val dot2 = host.indexOf('.', 4)
    if (dot2 <= 4 || dot2 - 4 > 3) return false
    var b1 = 0
    for (i in 4 until dot2) {
        val ch = host[i]
        if (ch !in '0'..'9') return false
        b1 = b1 * 10 + (ch - '0')
    }
    if (b1 !in 64..127) return false
    val dot3 = host.indexOf('.', dot2 + 1)
    if (dot3 <= dot2 + 1 || dot3 >= host.length - 1) return false
    return host.indexOf('.', dot3 + 1) < 0
}
internal fun extractHostFromHostPort(rawAddr: String): String {
    val s = rawAddr.trim()
    if (s.isEmpty()) return ""
    if (s.startsWith("[")) {
        val close = s.indexOf(']')
        if (close > 1) return s.substring(1, close).substringBefore('%').lowercase()
    }
    val colonIdx = s.lastIndexOf(':')
    return if (colonIdx > 0 && s.indexOf(':') == colonIdx) s.substring(0, colonIdx).lowercase() else s.lowercase()
}
internal fun isPrivateLanHost(rawAddr: String): Boolean {
    val host = extractHostFromHostPort(rawAddr)
    if (host.isEmpty()) return false
    if (host == "localhost" || host.endsWith(".local")) return true
    if (host.startsWith("127.") || host.startsWith("10.") || host.startsWith("192.168.") || host.startsWith("169.254.")) return true
    if (is172PrivateIpv4Host(host) || isCgnatIpv4Host(host)) return true
    if (host == "::1" || host.startsWith("fe80:") || host.startsWith("fc") || host.startsWith("fd")) return true
    return false
}
internal fun orderInviteAddrs(addrs: List<String>, onPureCellular: Boolean, hasRemoteFallback: Boolean): List<String> {
    if (addrs.isEmpty()) return emptyList()
    val seen = HashSet<String>(addrs.size * 2)
    val privateAddrs = ArrayList<String>(addrs.size)
    val publicAddrs = ArrayList<String>(addrs.size)
    for (i in 0 until addrs.size) {
        val trimmed = addrs[i].trim()
        if (trimmed.isEmpty() || !seen.add(trimmed)) continue
        if (isPrivateLanHost(trimmed)) {
            privateAddrs.add(trimmed)
        } else {
            publicAddrs.add(trimmed)
        }
    }
    if (privateAddrs.isEmpty() && publicAddrs.isEmpty()) return emptyList()
    return if (onPureCellular) {
        if (publicAddrs.isNotEmpty() || hasRemoteFallback) {
            publicAddrs
        } else {
            privateAddrs
        }
    } else {
        if (publicAddrs.isEmpty()) {
            privateAddrs
        } else if (privateAddrs.isEmpty()) {
            publicAddrs
        } else {
            privateAddrs.addAll(publicAddrs)
            privateAddrs
        }
    }
}
internal fun buildInviteCandidateLinks(parsed: ParsedMeshInvite, onPureCellular: Boolean = false): List<String> {
    val hasRemoteFallback = parsed.relay.isNotEmpty() || parsed.tailcat.isNotEmpty()
    val orderedAddrs = orderInviteAddrs(parsed.addrs, onPureCellular = onPureCellular, hasRemoteFallback = hasRemoteFallback)
    val out = mutableListOf<String>()
    fun appendQuery(base: String): String {
        val params = mutableListOf<String>()
        if (parsed.relay.isNotEmpty()) params.add("relay=${encodeURIComponent(parsed.relay)}")
        if (parsed.tailcat.isNotEmpty()) params.add("tailcat=${encodeURIComponent(parsed.tailcat)}")
        return if (params.isEmpty()) base else "$base?${params.joinToString("&")}"
    }
    for (addr in orderedAddrs) {
        out.add(appendQuery("$CANONICAL_MESH_URL_PREFIX${parsed.peerId}@$addr"))
    }
    if (hasRemoteFallback) {
        out.add(appendQuery("$CANONICAL_MESH_URL_PREFIX${parsed.peerId}"))
    }
    if (parsed.tailcat.isNotEmpty()) {
        val tcLink = if (parsed.tailcat.lowercase().startsWith("tailcat://")) { parsed.tailcat } else {
            "tailcat://connect/${parsed.tailcat}?port=3789"
        }
        out.add(tcLink)
    }
    return out.distinct()
}
internal fun buildInviteRaceCandidates(parsed: ParsedMeshInvite, onPureCellular: Boolean = false): List<TunnelRaceCandidate> =
    buildInviteCandidateLinks(parsed, onPureCellular = onPureCellular).map { TunnelRaceCandidate(link = it, token = "") }
private val MESH_SECURE_RANDOM = SecureRandom()
private val MESH_HEX_DIGITS = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f')
internal fun bytesToLowerHexFast(bytes: ByteArray): String {
    val out = CharArray(bytes.size * 2)
    for (i in bytes.indices) {
        val v = bytes[i].toInt() and 0xFF
        out[i * 2] = MESH_HEX_DIGITS[v ushr 4]
        out[i * 2 + 1] = MESH_HEX_DIGITS[v and 0x0F]
    }
    return String(out)
}
private fun randomHexNonce(byteCount: Int = 16): String { val bytes = ByteArray(byteCount); MESH_SECURE_RANDOM.nextBytes(bytes); return bytesToLowerHexFast(bytes) }; private fun PebbleStore.mobileClientPeerId(): String { val existing = prefs.getString("pebble.mobilePeerId", null).orEmpty().trim(); if (existing.isNotEmpty()) return existing; val created = "and-${UUID.randomUUID().toString().lowercase().replace("-", "").take(20)}"; prefs.edit().putString("pebble.mobilePeerId", created).apply(); return created }; private fun mobileClientDeviceName(): String { val model = Build.MODEL.orEmpty().trim(); val manufacturer = Build.MANUFACTURER.orEmpty().trim(); if (model.isEmpty()) return "Android"; if (manufacturer.isNotEmpty() && !model.startsWith(manufacturer, ignoreCase = true)) { return "${manufacturer.replaceFirstChar { it.uppercase() }} $model" }; return model }; suspend fun PebbleStore.listMeshInvites(): List<MeshInviteRecord> { val resp = runCatching { api.call<MeshInvitesListResp>("/api/mesh/invites") }.getOrNull(); return resp?.invites.orEmpty() }
suspend fun PebbleStore.ensureActiveMeshInvite(requireTailcat: Boolean = false, forceNew: Boolean = false): MeshInviteRecord { if (!forceNew) { val nowMs = System.currentTimeMillis(); val existing = listMeshInvites(); val reusable = existing.firstOrNull { inv -> if (inv.revoked || inv.remainingUses <= 0) return@firstOrNull false; val expMs = inv.expiresAtEpochMs; if (expMs != null && expMs - nowMs < 30_000L) return@firstOrNull false; if (requireTailcat && !inv.effectiveChannels.contains("tailcat")) return@firstOrNull false; true }; if (reusable != null) return reusable }; return createMeshInvite() }; suspend fun PebbleStore.createMeshInvite(ttlSeconds: Int = 120, maxUses: Int = 1, pullEnroll: Boolean = false): MeshInviteRecord { val body = buildMap<String, Any?> { put("ttlSeconds", ttlSeconds); put("maxUses", maxUses); if (pullEnroll) put("pullEnroll", true) }; return api.call<MeshInviteRecord>("/api/mesh/invites", method = "POST", body = body) }; fun PebbleStore.currentMeshPairingContext(): MeshPairingContext { if (connState != ConnState.CONNECTED || activeServer == null) return MeshPairingContext("", 0, ""); val mid = settings?.onboarding?.meshId?.trim().orEmpty(); val peerItems = clusterStatus?.peers.orEmpty(); val nonClientPeers = peerItems.count { it.isClientDevice != true }; val hostNodeCount = maxOf(nonClientPeers, (clusterStatus?.hosts?.size ?: 0) + (clusterStatus?.nodes?.size ?: 0)); val clientCount = maxOf(peerItems.count { it.isClientDevice == true }, clusterStatus?.mobileClients?.size ?: 0); val connectedMeshCount = (meshStatus?.connectedPeers?.size ?: 0) + 1; val size = maxOf(1, maxOf(hostNodeCount + clientCount, connectedMeshCount)); val name = listOfNotNull(settings?.onboarding?.deviceName, settings?.node?.name, clusterStatus?.hosts?.firstOrNull { it.isSelf }?.name, activeServer?.label).map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: "Pebble"; return MeshPairingContext(meshId = mid, meshSize = size, meshName = name) }; suspend fun PebbleStore.fetchMeshInviteQR(invite: MeshInviteRecord): ByteArray? { val path = invite.qrUrl.ifEmpty { invite.qrPath.ifEmpty { "/api/mesh/invites/${encodeURIComponent(invite.id)}/qr.png" } }; return runCatching { api.rawBytes(path) }.getOrNull() }; suspend fun PebbleStore.refreshLANJoinRequests() { val resp = runCatching { api.call<LANJoinRequestsListResp>("/api/mesh/join-requests") }.getOrNull(); if (resp != null) { lanJoinRequests = resp.requests } }
fun formatJoinCountdown(remainingSeconds: Int): String {
    val clamped = maxOf(0, remainingSeconds)
    return if (clamped >= 60) {
        "${clamped / 60}:${(clamped % 60).toString().padStart(2, '0')}"
    } else {
        "${clamped}s"
    }
}
fun isStaleJoinRequestError(err: Throwable): Boolean {
    if (err is HubException) {
        if (err.status == 404 || err.status == 409) return true
        if (err.code == "join_request_not_found" || err.code == "join_request_expired" || err.code == "join_request_already_resolved") return true
    }
    val lower = err.message.orEmpty().lowercase()
    return lower.contains("join request not found") || lower.contains("join request already")
}
fun PebbleStore.expireLANJoinRequest(req: LANJoinRequestView) {
    if (lanJoinRequests.none { it.id == req.id }) return
    lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
    showToast(t("lanApproveExpired"))
}
fun PebbleStore.ownerAuthErrorText(err: Throwable, fallback: String): String {
    if (err is HubException) {
        when (err.code) {
            "owner_auth_cancelled" -> return t("ownerAuthCancelled")
            "owner_auth_failed" -> return t("ownerAuthFailed")
            "owner_auth_unavailable" -> return t("ownerAuthUnavailable")
        }
    }
    return errText(err, fallback)
}
suspend fun PebbleStore.approveLANJoinRequest(req: LANJoinRequestView): String? {
    return runCatching {
        api.call<OkResp>("/api/mesh/join-requests/${encodeURIComponent(req.id)}/approve", method = "POST", body = emptyMap<String, Any?>())
    }.fold(
        onSuccess = {
            lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
            if (req.direction == "pull") {
                val targetMesh = req.targetMeshName.trim().ifEmpty { "Pebble" }
                showToast(t("lanApprovePullDone", mapOf("mesh" to targetMesh)))
            } else {
                showToast(t("lanApproveDone", mapOf("name" to req.name.ifEmpty { "Device" })))
            }
            null
        },
        onFailure = { err ->
            if (isStaleJoinRequestError(err)) {
                lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
                showToast(t("lanApproveExpired"))
                return@fold null
            }
            val msg = ownerAuthErrorText(err, t("opFailed"))
            showToast(msg)
            msg
        },
    )
}
suspend fun PebbleStore.rejectLANJoinRequest(req: LANJoinRequestView) {
    runCatching {
        api.call<OkResp>("/api/mesh/join-requests/${encodeURIComponent(req.id)}/reject", method = "POST", body = emptyMap<String, Any?>())
    }.onSuccess {
        lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
        showToast(t("lanRejectDone", mapOf("name" to req.name.ifEmpty { "Device" })))
    }.onFailure { err ->
        if (isStaleJoinRequestError(err)) {
            lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id }
            showToast(t("lanApproveExpired"))
        } else {
            showToast(errText(err, t("opFailed")))
        }
    }
}
suspend fun PebbleStore.leaveMeshNetwork(): MeshLeaveResponse {
    val res = api.leaveMeshNetwork()
    res.mesh?.let { meshStatus = it }
    clusterStatus = null
    nodes = emptyList()
    lanJoinRequests = emptyList()
    val sid = activeServerId
    if (!sid.isNullOrBlank()) {
        removeServer(sid)
    }
    return res
}
suspend fun PebbleStore.joinMeshViaInvite(rawInvite: String, label: String = "", onPhase: ((PairingPhase) -> Unit)? = null, onPending: ((LANJoinPending) -> Unit)? = null) {
    val parsed = parseMeshInviteUri(rawInvite) ?: throw HubException(t("invalidQr"))
    val onCellular = isOnPureCellular(appContext)
    val raceCandidates = buildInviteRaceCandidates(parsed, onPureCellular = onCellular)
    if (raceCandidates.isEmpty()) throw HubException(t("connFailed"))
    val body = mapOf<String, Any?>("enrollToken" to parsed.enrollToken, "name" to mobileClientDeviceName(), "os" to "android", "role" to "client_only", "priorityTier" to "client_only", "includeBootstrap" to true)
    onPhase?.invoke(PairingPhase.CONNECTING)
    val tun = try {
        PebbleTunnel.startRace(
            candidates = raceCandidates,
            defaultToken = "",
            directTimeoutMs = EndpointRacer.DEFAULT_DIRECT_TIMEOUT_MS,
            staggerMs = EndpointRacer.DEFAULT_LAN_STAGGER_MS.toInt(),
            directOnly = false,
        )
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val msg = e.message.orEmpty().lowercase()
        if ((e is HubException && e.status == 401) || msg.contains("invalid_or_expired_invite")) {
            throw HubException(t("meshInviteInvalidOrExpired"))
        }
        throw e
    }
    onPhase?.invoke(PairingPhase.VERIFYING)
    val joinClient = ApiClient(tun.url, "")
    val resp = try {
        joinClient.call<MeshJoinResp>("/api/mesh/join", method = "POST", body = body)
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val msg = e.message.orEmpty().lowercase()
        if ((e is HubException && e.status == 401) || msg.contains("invalid_or_expired_invite")) {
            throw HubException(t("meshInviteInvalidOrExpired"))
        }
        throw e
    }
    var resolvedBs = resp.bootstrap
    var resolvedAppBootstrap = resp.appBootstrap
    if (resolvedBs == null && resp.status == "pending") {
        val reqId = resp.requestId.ifEmpty { resp.id }.trim()
        val pollNonce = resp.pollNonce.trim()
        if (reqId.isEmpty() || pollNonce.isEmpty()) throw HubException(t("connFailed"))
        val pendingHost = resp.inviterName.ifEmpty { parsed.name.ifEmpty { "Pebble" } }
        onPending?.invoke(LANJoinPending(id = reqId, sasCode = resp.sasCode, inviterName = pendingHost, status = "pending", targetLink = tun.matchedLink.ifEmpty { raceCandidates.first().link }))
        val deadlineMs = System.currentTimeMillis() + 120_000L
        while (System.currentTimeMillis() < deadlineMs) {
            val pollStartedMs = System.currentTimeMillis()
            val pollResp = joinClient.call<LANJoinPollResp>(
                "/api/mesh/join-requests/${encodeURIComponent(reqId)}?wait=1",
                headers = mapOf("X-Pebble-Join-Nonce" to pollNonce),
            )
            if (pollResp.status == "approved" && pollResp.bootstrap != null) {
                resolvedBs = pollResp.bootstrap
                resolvedAppBootstrap = pollResp.appBootstrap ?: resolvedAppBootstrap
                break
            }
            if (pollResp.status == "rejected" || pollResp.status == "expired") {
                throw HubException(t("meshInviteInvalidOrExpired"))
            }
            if (System.currentTimeMillis() - pollStartedMs < 500L) {
                delay(500L)
            }
        }
    }
    val rawBs = resolvedBs ?: throw HubException(t("connFailed"))
    val matchedLink = tun.matchedLink.ifEmpty { raceCandidates.first().link }
    val usedTailcatFallback = matchedLink.lowercase().startsWith("tailcat://")
    val primaryAddr: String
    val bs: MeshJoinBootstrap
    if (usedTailcatFallback) {
        primaryAddr = matchedLink
        val fb = if (rawBs.meshLink.isNotEmpty() && !rawBs.fallbackLinks.contains(rawBs.meshLink)) {
            listOf(rawBs.meshLink) + rawBs.fallbackLinks
        } else {
            rawBs.fallbackLinks
        }
        bs = rawBs.copy(fallbackLinks = fb)
    } else {
        primaryAddr = rawBs.meshLink.ifEmpty { matchedLink }
        bs = rawBs
    }
    val inlineBootstrap = resolvedAppBootstrap?.let { runCatching { HubJson.decodeFromJsonElement<BootstrapResp>(it) }.getOrNull() }
    val hostLabel = label.trim().ifEmpty { bs.inviterName.ifEmpty { parsed.name.ifEmpty { "Pebble" } } }
    saveJoinedBootstrapServer(
        label = hostLabel,
        primaryAddress = primaryAddr,
        token = bs.token,
        bootstrap = bs,
        existingTunnelUrl = tun.url,
        matchedLink = matchedLink,
        inlineBootstrap = inlineBootstrap,
        onPhase = onPhase,
    )
}
suspend fun PebbleStore.pullHostIntoCurrentMesh(
    parsed: ParsedMeshInvite,
    onPhase: ((PairingPhase) -> Unit)? = null,
    onPending: ((LANJoinPending) -> Unit)? = null,
) {
    val onCellular = isOnPureCellular(appContext)
    val raceCandidates = buildInviteRaceCandidates(parsed, onPureCellular = onCellular)
    if (raceCandidates.isEmpty()) throw HubException(t("connFailed"))
    onPhase?.invoke(PairingPhase.CONNECTING)
    val invite = createMeshInvite(ttlSeconds = 120, maxUses = 1, pullEnroll = true)
    val ctx = currentMeshPairingContext()
    val resolvedMeshId = invite.meshId.trim().ifEmpty { ctx.meshId }
    val resolvedMeshName = ctx.meshName.ifEmpty { "Pebble" }
    val body = mapOf<String, Any?>(
        "enrollToken" to parsed.enrollToken,
        "name" to mobileClientDeviceName(),
        "os" to "android",
        "role" to "client_only",
        "priorityTier" to "client_only",
        "direction" to "pull",
        "targetMeshId" to resolvedMeshId,
        "targetMeshName" to resolvedMeshName,
        "targetInviteUri" to invite.uri,
    )
    val activeAddr = activeServer?.address.orEmpty()
    val needsTunnelRestore = startsWithMeshScheme(activeAddr) || activeAddr.lowercase().startsWith("tailcat://")
    try {
        val tun = try {
            PebbleTunnel.startRace(
                candidates = raceCandidates,
                defaultToken = "",
                directTimeoutMs = EndpointRacer.DEFAULT_DIRECT_TIMEOUT_MS,
                staggerMs = EndpointRacer.DEFAULT_LAN_STAGGER_MS.toInt(),
                directOnly = false,
            )
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            val msg = e.message.orEmpty().lowercase()
            if ((e is HubException && e.status == 401) || msg.contains("invalid_or_expired_invite")) {
                throw HubException(t("meshInviteInvalidOrExpired"))
            }
            throw e
        }
        onPhase?.invoke(PairingPhase.VERIFYING)
        val joinClient = ApiClient(tun.url, "")
        val resp = try {
            joinClient.call<MeshJoinResp>("/api/mesh/join", method = "POST", body = body)
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            val msg = e.message.orEmpty().lowercase()
            if ((e is HubException && e.status == 401) || msg.contains("invalid_or_expired_invite")) {
                throw HubException(t("meshInviteInvalidOrExpired"))
            }
            throw e
        }
        var approved = resp.status == "approved" || (resp.ok && resp.status != "pending")
        if (!approved && resp.status == "pending") {
            val reqId = resp.requestId.ifEmpty { resp.id }.trim()
            val pollNonce = resp.pollNonce.trim()
            if (reqId.isEmpty() || pollNonce.isEmpty()) throw HubException(t("connFailed"))
            val pendingHost = resp.inviterName.ifEmpty { parsed.name.ifEmpty { "Pebble" } }
            onPending?.invoke(
                LANJoinPending(
                    id = reqId,
                    sasCode = resp.sasCode,
                    inviterName = pendingHost,
                    status = "pending",
                    targetLink = tun.matchedLink.ifEmpty { raceCandidates.first().link },
                )
            )
            val deadlineMs = System.currentTimeMillis() + 120_000L
            while (System.currentTimeMillis() < deadlineMs) {
                val pollStartedMs = System.currentTimeMillis()
                val pollResp = joinClient.call<LANJoinPollResp>(
                    "/api/mesh/join-requests/${encodeURIComponent(reqId)}?wait=1",
                    headers = mapOf("X-Pebble-Join-Nonce" to pollNonce),
                )
                if (pollResp.status == "approved") {
                    approved = true
                    break
                }
                if (pollResp.status == "rejected" || pollResp.status == "expired") {
                    throw HubException(t("meshInviteInvalidOrExpired"))
                }
                if (System.currentTimeMillis() - pollStartedMs < 500L) {
                    delay(500L)
                }
            }
        }
        if (!approved) throw HubException(t("connFailed"))
        val targetName = parsed.name.ifEmpty { "Pebble" }
        showToast(t("meshPullDone", mapOf("name" to targetName)))
        if (!needsTunnelRestore) {
            runCatching { refreshClusterStatus() }
        }
    } finally {
        if (needsTunnelRestore) {
            runCatching { reconnect() }
        }
    }
}
suspend fun PebbleStore.requestMobileLANJoin(group: LANMeshGroup): MobileLANJoinSession {
    val links = group.candidateMeshLinks()
    val raceCandidates = links.map { TunnelRaceCandidate(link = it, token = "") }
    if (raceCandidates.isEmpty()) throw HubException(t("connFailed"))
    val tun = PebbleTunnel.startRace(
        candidates = raceCandidates,
        defaultToken = "",
        directTimeoutMs = 800,
        staggerMs = 100,
        directOnly = true,
    )
    val matchedLink = tun.matchedLink.ifEmpty { links.first() }
    val joinClient = ApiClient(tun.url, "")
    val nonce = randomHexNonce(16)
    val body = mapOf<String, Any?>("name" to mobileClientDeviceName(), "os" to "android", "role" to "client_only", "priorityTier" to "client_only", "nonce" to nonce)
    val pending = joinClient.call<LANJoinPending>("/api/mesh/join-requests", method = "POST", body = body).copy(targetLink = matchedLink)
    return MobileLANJoinSession(pending = pending, nonce = nonce, tunnelUrl = tun.url, matchedLink = matchedLink, groupLinks = links)
}
suspend fun PebbleStore.requestMobileLANJoin(peer: LANDiscoveredPeer): MobileLANJoinSession =
    requestMobileLANJoin(LANMeshGroup(meshId = peer.meshId.ifEmpty { "peer:${peer.peerId}" }, primaryPeer = peer, peers = listOf(peer)))
suspend fun PebbleStore.pollMobileLANJoin(session: MobileLANJoinSession, label: String = ""): String {
    val joinClient = ApiClient(session.tunnelUrl, "")
    val resp = joinClient.call<LANJoinPollResp>("/api/mesh/join-requests/${encodeURIComponent(session.pending.id)}?wait=1", headers = mapOf("X-Pebble-Join-Nonce" to session.nonce))
    if (resp.status == "approved" && resp.bootstrap != null) {
        val bs = resp.bootstrap
        val primaryAddr = bs.meshLink.ifEmpty { session.pending.targetLink.orEmpty().ifEmpty { session.matchedLink } }
        val rawHostLabel = label.trim().ifEmpty { bs.inviterName.ifEmpty { session.pending.inviterName.orEmpty().ifEmpty { "Pebble" } } }
        val hostLabel = cleanDiscoveredHostName(rawHostLabel)
        val reuseMatch = session.matchedLink.ifEmpty { session.pending.targetLink.orEmpty().ifEmpty { primaryAddr } }
        saveJoinedBootstrapServer(
            label = hostLabel,
            primaryAddress = primaryAddr,
            token = bs.token,
            bootstrap = bs,
            extraFallbackLinks = session.groupLinks,
            existingTunnelUrl = session.tunnelUrl,
            matchedLink = reuseMatch,
        )
    }
    return resp.status
}
private suspend fun PebbleStore.saveJoinedBootstrapServer(
    label: String,
    primaryAddress: String,
    token: String,
    bootstrap: MeshJoinBootstrap,
    extraFallbackLinks: List<String> = emptyList(),
    existingTunnelUrl: String? = null,
    matchedLink: String = primaryAddress,
    inlineBootstrap: BootstrapResp? = null,
    onPhase: ((PairingPhase) -> Unit)? = null,
) {
    val norm = normalizeAddress(primaryAddress)
    if (norm.cleanAddress.isEmpty()) throw HubException(t("enterValidAddr"))
    val tok = token.ifEmpty { norm.token }.trim()
    val lbl = cleanDiscoveredHostName(label.trim())
    val allCandidateLinks = (listOf(norm.cleanAddress) + bootstrap.fallbackLinks + bootstrap.peers.map { it.link } + extraFallbackLinks)
        .map { it.trim() }
        .filter { it.isNotEmpty() }
        .distinct()
    val fallbacks = allCandidateLinks
        .filter { it != norm.cleanAddress }
        .map { FallbackHost(address = it, token = tok.ifEmpty { null }) }
    val sbAddr = fallbacks.firstOrNull()?.address
    val sbTok = fallbacks.firstOrNull()?.token
    val list = servers.toMutableList()
    val existingIdx = list.indexOfFirst { it.address == norm.cleanAddress }
    val target: ServerProfile
    if (existingIdx >= 0) {
        val cur = list[existingIdx]
        target = cur.copy(
            label = lbl.ifEmpty { cur.label },
            token = tok.ifEmpty { cur.token },
            standbyAddress = if (!sbAddr.isNullOrEmpty()) sbAddr else cur.standbyAddress,
            standbyToken = if (!sbTok.isNullOrEmpty()) sbTok else cur.standbyToken,
            fallbackHosts = if (fallbacks.isNotEmpty()) fallbacks else cur.fallbackHosts,
        )
        list[existingIdx] = target
    } else {
        val def = if (norm.isTailcat || norm.isMesh) t("remoteHostDefault") else stripHttpSchemePrefix(norm.cleanAddress)
        target = ServerProfile(
            id = System.currentTimeMillis().toString(),
            label = lbl.ifEmpty { def },
            address = norm.cleanAddress,
            token = tok,
            standbyAddress = sbAddr,
            standbyToken = sbTok,
            fallbackHosts = if (fallbacks.isEmpty()) null else fallbacks,
        )
        list.add(0, target)
    }
    val switchingServer = activeServerId != target.id || ephemeralServer != null
    ephemeralServer = null
    servers = list
    activeServerId = target.id
    persistServers()
    val meshLinks = allCandidateLinks.filter { startsWithMeshScheme(it) }
    if (meshLinks.isNotEmpty()) {
        saveMeshEntryHints(meshLinks, norm.cleanAddress, target)
    }
    if (switchingServer) clearActiveNotificationsAndService()
    if (!existingTunnelUrl.isNullOrBlank()) {
        val reused = connectUsingExistingTunnelImpl(
            profile = target,
            tunnelUrl = existingTunnelUrl,
            matchedLink = matchedLink,
            token = tok,
            inlineBootstrap = inlineBootstrap,
            onPhase = onPhase,
        )
        if (reused) return
    }
    connectProfile(target, onPhase = onPhase)
}
