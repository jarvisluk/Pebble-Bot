package ai.pebble.android.data

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import ai.pebble.android.i18n.L
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private fun PebbleStore.applyRotatedAPIToken(newTok: String?) {
    if (newTok.isNullOrEmpty() || newTok == authToken) return
    authToken = newTok
    val id = activeServerId
    if (id != null) {
        val list = servers.toMutableList()
        val idx = list.indexOfFirst { it.id == id }
        if (idx >= 0) {
            list[idx] = list[idx].copy(token = newTok)
            servers = list
            persistServers()
        }
    }
    if (baseURL.isNotEmpty()) {
        startStream(baseURL, newTok)
    }
}

internal suspend fun PebbleStore.refreshTailcatImpl() {
    if (baseURL.isBlank()) return
    tailcat = api.call("/api/tailcat")
}

internal suspend fun PebbleStore.revealTailcatTokenImpl(): String =
    api.call<TailcatStatus>("/api/tailcat?reveal=1").apiToken.orEmpty()

internal suspend fun PebbleStore.setTailcatImpl(body: Map<String, Any?>): TailcatStatus {
    val res = api.call<TailcatStatus>("/api/tailcat", method = "POST", body = body)
    tailcat = res
    applyRotatedAPIToken(res.apiToken)
    return res
}

internal suspend fun PebbleStore.fetchTailcatQRImpl(): ByteArray = api.rawBytes("/api/tailcat/qr.png")

internal suspend fun PebbleStore.refreshHostTailscaleImpl() {
    if (baseURL.isBlank()) return
    hostTailscale = api.call("/api/tailscale")
}

internal suspend fun PebbleStore.setHostTailscaleImpl(body: Map<String, Any?>): HostTailscaleStatus {
    val res = api.call<HostTailscaleStatus>("/api/tailscale", method = "POST", body = body)
    hostTailscale = res
    applyRotatedAPIToken(res.apiToken)
    return res
}

internal suspend fun PebbleStore.fetchHostTailscaleQRImpl(): ByteArray = api.rawBytes("/api/tailscale/qr.png")

internal suspend fun PebbleStore.refreshMobileTailscaleImpl(includePeers: Boolean = true) {
    val st = PebbleTunnel.tailscaleStatus(includePeers)
    mobileTailscale = st
    if (st.state == "running" && !tsBound) {
        tsBound = true
        prefs.edit().putBoolean("pebble.tsBound", true).apply()
    }
}

internal suspend fun PebbleStore.bindTailscaleImpl(authKey: String = "", controlUrl: String = "") {
    tsBinding = true
    try {
        val ctrl = controlUrl.trim()
        val key = authKey.trim()
        var st = PebbleTunnel.tailscaleStart(appContext, controlUrl = ctrl, authKey = key)
        mobileTailscale = st
        var openedAuth = ""
        val auth = st.authUrl
        if (st.state == "needs_login" && !auth.isNullOrBlank()) {
            openedAuth = auth
            onOpenExternalUrl?.invoke(openedAuth)
        }
        val deadline = System.currentTimeMillis() + 180_000L
        while ((st.state == "starting" || st.state == "needs_login") && System.currentTimeMillis() < deadline) {
            delay(1500)
            st = PebbleTunnel.tailscaleStatus(includePeers = true)
            mobileTailscale = st
            val nextAuth = st.authUrl
            if (st.state == "needs_login" && !nextAuth.isNullOrBlank() && nextAuth != openedAuth) {
                openedAuth = nextAuth
                onOpenExternalUrl?.invoke(openedAuth)
            }
        }
        if (st.state == "running") {
            tsBound = true
            tsControlUrl = ctrl
            prefs.edit()
                .putBoolean("pebble.tsBound", true)
                .putString("pebble.tsControlUrl", ctrl)
                .apply()
            if (st.peers.isNullOrEmpty()) {
                refreshMobileTailscale(includePeers = true)
            }
        }
    } finally {
        tsBinding = false
    }
}

internal suspend fun PebbleStore.logoutTailscaleImpl() {
    PebbleTunnel.tailscaleLogout()
    tsBound = false
    tsControlUrl = ""
    prefs.edit()
        .putBoolean("pebble.tsBound", false)
        .putString("pebble.tsControlUrl", "")
        .apply()
    mobileTailscale = null
}

internal suspend fun PebbleStore.refreshDesktopTargetsImpl(): List<DesktopTarget> {
    val d = api.call<TargetsResp>("/api/desktop/targets")
    desktopTargets = d.targets.orEmpty()
    d.activeTarget?.let { activeDesktopTarget = it }
    takeovers = d.takeovers.orEmpty()
    return desktopTargets
}

internal suspend fun PebbleStore.setActiveDesktopTargetImpl(target: String) {
    val res = api.call<ActiveTargetResp>("/api/desktop/target", method = "PUT", body = mapOf("target" to target))
    res.activeTarget?.let { activeDesktopTarget = it }
}

internal suspend fun PebbleStore.fetchDesktopStateImpl(target: String): DesktopState {
    val d = api.call<DesktopState>("/api/desktop/state?target=${encodeURIComponent(target)}")
    takeovers = d.takeovers.orEmpty()
    return d
}

internal suspend fun PebbleStore.fetchDesktopPermissionsImpl(target: String): DesktopPermissionsResp =
    api.call("/api/desktop/permissions?target=${encodeURIComponent(target)}")

internal suspend fun PebbleStore.requestDesktopPermissionImpl(
    target: String,
    permission: String,
    openSettings: Boolean = false,
    reset: Boolean = false,
): DesktopPermissionRequestResp =
    api.call(
        "/api/desktop/permissions/request",
        method = "POST",
        body = buildMap {
            put("target", target)
            put("permission", permission)
            put("openSettings", openSettings)
            if (reset) put("reset", true)
        },
    )

internal suspend fun PebbleStore.fetchDesktopFrameImpl(target: String): DesktopFrame =
    api.call("/api/desktop/frame?target=${encodeURIComponent(target)}&windowId=&maxDim=1280&quality=72", framePollTimeout = true)

private fun PebbleStore.wsBaseUrl(): String? {
    if (baseURL.isBlank()) return null
    return when {
        baseURL.startsWith("https://", ignoreCase = true) -> "wss://" + baseURL.substring(8)
        baseURL.startsWith("http://", ignoreCase = true) -> "ws://" + baseURL.substring(7)
        else -> null
    }
}

internal fun PebbleStore.makeDesktopWsUrlImpl(target: String, preset: String? = null, codec: String = "hevc"): String? {
    val wsBase = wsBaseUrl() ?: return null
    val resolvedCodec = codec.ifBlank { "hevc" }
    val presetPart = if (!preset.isNullOrBlank()) "&preset=${encodeURIComponent(preset)}" else ""
    return "$wsBase/api/desktop/stream/ws?target=${encodeURIComponent(target)}&codec=${encodeURIComponent(resolvedCodec)}$presetPart"
}

internal fun PebbleStore.isCellularNetworkImpl(): Boolean = runCatching {
    val cm = appContext.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
        ?: return@runCatching false
    val net = cm.activeNetwork ?: return@runCatching false
    val caps = cm.getNetworkCapabilities(net) ?: return@runCatching false
    if (caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) return@runCatching true
    if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) {
        return@runCatching false
    }
    cm.isActiveNetworkMetered
}.getOrDefault(false)

internal fun PebbleStore.makeDesktopV2VideoWsUrlImpl(
    target: String,
    codec: String = "auto",
    preset: String? = null,
    maxWidth: Int = 0,
    maxHeight: Int = 0,
    cellular: Boolean = false,
): String? {
    val wsBase = wsBaseUrl() ?: return null
    val resolvedCodec = codec.ifBlank { "auto" }
    val resolvedPreset = preset?.takeIf { it.isNotBlank() } ?: "auto"
    val sb = StringBuilder()
    sb.append(wsBase)
    sb.append("/api/desktop/v2/video/ws?target=").append(encodeURIComponent(target))
    sb.append("&codec=").append(encodeURIComponent(resolvedCodec))
    sb.append("&preset=").append(encodeURIComponent(resolvedPreset))
    if (maxWidth > 0) {
        sb.append("&maxW=").append(maxWidth)
    }
    if (maxHeight > 0) {
        sb.append("&maxH=").append(maxHeight)
    }
    if (cellular) {
        sb.append("&net=cellular")
    }
    return sb.toString()
}

internal fun PebbleStore.makeDesktopV2ControlWsUrlImpl(target: String, clientId: String? = null): String? {
    val wsBase = wsBaseUrl() ?: return null
    val suffix = buildString {
        if (isCellularNetworkImpl()) append("&net=cellular")
        val cid = clientId?.trim().orEmpty()
        if (cid.isNotEmpty()) append("&clientId=").append(encodeURIComponent(cid))
    }
    return "$wsBase/api/desktop/v2/control/ws?target=${encodeURIComponent(target)}$suffix"
}

internal fun PebbleStore.makeDesktopGridWsUrlImpl(): String? {
    val wsBase = wsBaseUrl() ?: return null
    return "$wsBase/api/desktop/grid/ws"
}

internal suspend fun PebbleStore.fetchDesktopDirectoryImpl(): TargetsResp {
    val d = api.call<TargetsResp>("/api/desktop/targets")
    desktopTargets = d.targets.orEmpty()
    d.activeTarget?.let { activeDesktopTarget = it }
    takeovers = d.takeovers.orEmpty()
    return d
}

internal suspend fun PebbleStore.wakeDesktopTargetImpl(target: String) {
    api.rawText("/api/desktop/power", method = "POST", body = mapOf("target" to target, "action" to "wake"))
}

internal suspend fun PebbleStore.reportViewerFocusImpl(
    clientId: String,
    botId: String? = null,
    mode: String = "single",
    target: String? = null,
    targets: List<String>? = null,
    name: String? = null,
    clear: Boolean = false,
) {
    if (!isConnected) return
    val body = mutableMapOf<String, Any?>("clientId" to clientId)
    if (clear) {
        body["clear"] = true
    } else {
        body["mode"] = mode
        if (!botId.isNullOrBlank()) body["botId"] = botId
        if (!target.isNullOrBlank()) body["target"] = target
        if (!targets.isNullOrEmpty()) body["targets"] = targets
        if (!name.isNullOrBlank()) body["name"] = name
    }
    runCatching { api.rawText("/api/desktop/viewer", method = "POST", body = body) }
}

internal suspend fun PebbleStore.fetchClusterStatusImpl(): ClusterStatus {
    val st = api.call<ClusterStatus>("/api/cluster/status")
    clusterStatus = st
    st.mesh?.let { meshStatus = it }
    return st
}

internal suspend fun PebbleStore.refreshMeshStatusImpl(): MeshStatus? {
    if (baseURL.isEmpty()) return null
    return try {
        val st = api.getMeshStatus()
        meshStatus = st
        st
    } catch (err: HubException) {
        if (err.isUnsupportedCapability) {
            null
        } else {
            throw err
        }
    }
}

internal suspend fun PebbleStore.previewClusterJoinImpl(
    req: ClusterJoinPreviewRequest,
): ClusterJoinPreviewResponse = api.previewClusterJoin(req)

internal suspend fun PebbleStore.joinClusterImpl(
    req: ClusterJoinRequest,
): ClusterJoinResponse {
    val res = api.joinCluster(req)
    coroutineScope {
        val c = async { runCatching { fetchClusterStatus() } }
        val cf = async { runCatching { fetchSyncConflicts(diff = false) } }
        val b = async { runCatching { refreshBots() } }
        val pr = async { if (supports("projects")) runCatching { refreshProjects() } }
        c.await(); cf.await(); b.await(); pr.await()
    }
    return res
}

internal suspend fun PebbleStore.reorderClusterHostsImpl(hostIds: List<String>) {
    api.rawText("/api/cluster/hosts/reorder", method = "POST", body = mapOf("hostIds" to hostIds))
}

internal suspend fun PebbleStore.reorderMeshDevicesImpl(
    deviceOrder: List<String>,
    onDemandDevices: List<String>? = null,
): MeshDeviceScheduleResp {
    val resp = api.reorderMeshDevices(deviceOrder, onDemandDevices)
    runCatching { fetchClusterStatus() }
    return resp
}

internal suspend fun PebbleStore.setPeerScheduleModeImpl(
    peerId: String,
    scheduleMode: String,
): MeshDeviceScheduleResp {
    val resp = api.setPeerScheduleMode(peerId, scheduleMode)
    runCatching { fetchClusterStatus() }
    return resp
}

internal suspend fun PebbleStore.removeClusterHostImpl(hostId: String, confirmLocalAuth: Boolean) {
    api.rawText(
        "/api/cluster/hosts/remove",
        method = "POST",
        body = mapOf("hostId" to hostId, "confirmLocalAuth" to confirmLocalAuth),
    )
}

internal suspend fun PebbleStore.syncClusterNowImpl() {
    api.rawText("/api/sync/now", method = "POST", longTimeout = true)
}

internal suspend fun PebbleStore.fetchSyncConflictsImpl(diff: Boolean = true): List<SyncConflictDetail> {
    val q = if (diff) "?diff=1" else ""
    val items = api.call<SyncConflictsResp>("/api/sync/conflicts$q").items.orEmpty()
    syncConflicts = items
    return items
}

internal suspend fun PebbleStore.resolveSyncConflictImpl(id: String, action: String) {
    api.rawText(
        "/api/sync/conflicts/${encodeURIComponent(id)}/resolve",
        method = "POST",
        body = mapOf("action" to action),
    )
}

internal suspend fun PebbleStore.sendDesktopInputImpl(body: Map<String, Any?>) {
    api.rawText("/api/desktop/input", method = "POST", body = body)
}

internal suspend fun PebbleStore.resolveTakeoverImpl(id: String) {
    val r = api.call<TakeoversResp>(
        "/api/desktop/takeover/resolve",
        method = "POST",
        body = mapOf("id" to id, "note" to L.t("takeoverResolvedNote")),
    )
    takeovers = r.items.orEmpty()
}

internal suspend fun PebbleStore.replyQuestionImpl(id: String, answers: Map<String, Any?>, cancelled: Boolean) {
    val r = api.call<QuestionsResp>(
        "/api/questions/${encodeURIComponent(id)}/reply",
        method = "POST",
        body = mapOf("answers" to answers, "cancelled" to cancelled),
    )
    questions = r.items.orEmpty()
}

internal suspend fun PebbleStore.respondSecretImpl(
    id: String,
    action: String,
    value: String? = null,
    values: Map<String, String>? = null,
    provider: String? = null,
    itemId: String? = null,
    saveToVault: Boolean? = null,
) {
    val body = mutableMapOf<String, Any?>("action" to action)
    if (value != null) body["value"] = value
    if (values != null) body["values"] = values
    if (!provider.isNullOrEmpty()) body["provider"] = provider
    if (!itemId.isNullOrEmpty()) body["itemId"] = itemId
    if (saveToVault != null) body["saveToVault"] = saveToVault
    val r = api.call<SecretsResp>(
        "/api/secrets/${encodeURIComponent(id)}/respond",
        method = "POST",
        body = body,
    )
    secrets = r.items.orEmpty()
}

internal fun PebbleStore.harnessInfoImpl(id: String?): HarnessInfo? {
    if (id.isNullOrEmpty()) return null
    return settings?.harnesses?.firstOrNull { it.id == id }
}

internal fun supportsNativeSandboxFor(settings: SettingsData?, harnessId: String?): Boolean {
    val clean = harnessId?.trim().orEmpty()
    if (clean.isEmpty()) return false
    return settings?.harnesses?.firstOrNull { it.id == clean }?.supportsNativeSandbox == true
}

internal fun PebbleStore.supportsNativeSandboxImpl(harnessId: String?): Boolean =
    supportsNativeSandboxFor(settings, harnessId)

internal val CANONICAL_PERMISSION_MODES: List<String> = listOf("auto", "ask", "plan")

internal fun normalizePermissionMode(raw: String?): String {
    val cur = raw?.trim()?.lowercase().orEmpty()
    return if (cur == "edit") "ask" else cur
}

internal fun normalizeSupportedPermissionModes(rawModes: List<String>?): List<String> {
    if (rawModes.isNullOrEmpty()) return CANONICAL_PERMISSION_MODES
    val seen = LinkedHashSet<String>()
    for (raw in rawModes) {
        val m = normalizePermissionMode(raw)
        if (m.isNotEmpty()) seen.add(m)
    }
    return if (seen.isEmpty()) CANONICAL_PERMISSION_MODES else seen.toList()
}

internal fun supportedPermissionModesFor(settings: SettingsData?, harnessId: String?): List<String> {
    if (harnessId.isNullOrEmpty()) return CANONICAL_PERMISSION_MODES
    val info = settings?.harnesses?.firstOrNull { it.id == harnessId } ?: return CANONICAL_PERMISSION_MODES
    return info.supportedModes
}

internal fun clampPermissionModeFor(raw: String?, settings: SettingsData?, harnessId: String?): String {
    val modes = supportedPermissionModesFor(settings, harnessId)
    val cur = normalizePermissionMode(raw)
    if (cur.isNotEmpty() && cur in modes) return cur
    return if ("auto" in modes) "auto" else modes.firstOrNull() ?: "auto"
}

internal fun PebbleStore.supportedPermissionModesImpl(harnessId: String?): List<String> =
    supportedPermissionModesFor(settings, harnessId)

internal fun PebbleStore.clampPermissionModeImpl(raw: String?, harnessId: String?): String =
    clampPermissionModeFor(raw, settings, harnessId)

internal fun PebbleStore.permissionModeLabelImpl(raw: String?): String? {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.isEmpty()) return null
    val mode = normalizePermissionMode(trimmed)
    val key = "permMode_$mode"
    val localized = t(key)
    return if (localized == key) trimmed else localized
}

internal suspend fun PebbleStore.replyApprovalImpl(id: String, decision: String, optionId: String? = null, reason: String? = null) {
    val body = mutableMapOf<String, Any?>("decision" to decision)
    if (!optionId.isNullOrEmpty()) body["optionId"] = optionId
    if (!reason.isNullOrEmpty()) body["reason"] = reason
    val r = api.call<ApprovalsResp>(
        "/api/approvals/${encodeURIComponent(id)}/reply",
        method = "POST",
        body = body,
    )
    approvals = r.items.orEmpty()
}

internal suspend fun PebbleStore.respondCardImpl(
    cardId: String,
    actionId: String,
    selectedOption: String? = null,
    values: Map<String, Any?>? = null,
) {
    val body = mutableMapOf<String, Any?>("actionId" to actionId)
    if (!selectedOption.isNullOrEmpty()) body["selectedOption"] = selectedOption
    if (!values.isNullOrEmpty()) body["values"] = values
    val r = api.call<CardRespondResp>(
        "/api/cards/${encodeURIComponent(cardId)}/respond",
        method = "POST",
        body = body,
    )
    val updated = r.message
    val bid = updated?.botId
    if (updated != null && !bid.isNullOrEmpty()) {
        updateIncoming(bid, updated)
    }
    runCatching { refreshBots() }
    runCatching { loadSettings() }
}

internal suspend fun PebbleStore.listWorkspaceFilesImpl(
    botId: String,
    path: String = "",
    showHidden: Boolean = false,
): WorkspaceListResult = api.listWorkspaceFiles(botId, path, showHidden)

internal suspend fun PebbleStore.readWorkspaceFileImpl(botId: String, path: String): WorkspaceFileContent =
    api.readWorkspaceFile(botId, path)

internal suspend fun PebbleStore.workspaceFileImageURLImpl(botId: String, path: String): String {
    val tk = api.issueWorkspaceFileTicket(botId, path)
    return api.workspaceFileRawUrl(botId, path, tk.ticket, download = false)
}

internal suspend fun PebbleStore.downloadWorkspaceFileToTempImpl(botId: String, path: String, fileName: String): java.io.File =
    api.downloadWorkspaceFileToTemp(appContext.cacheDir, botId, path, fileName)

internal fun PebbleStore.insertIntoChatImpl(text: String, botId: String? = null) {
    val nextSeq = (pendingChatInsert?.seq ?: 0) + 1
    pendingChatInsert = PendingChatInsert(seq = nextSeq, text = text, botId = botId)
}

internal fun PebbleStore.consumePendingChatInsertImpl(seq: Int) {
    if (pendingChatInsert?.seq == seq) {
        pendingChatInsert = null
    }
}

internal fun PebbleStore.consumePendingStageOpenImpl() {
    pendingStageOpen = null
}
