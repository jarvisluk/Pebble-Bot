package ai.pebble.android.data
import android.content.Context; import android.net.ConnectivityManager; import android.net.NetworkCapabilities; import ai.pebble.android.i18n.L; import kotlinx.coroutines.async; import kotlinx.coroutines.coroutineScope; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; private fun PebbleStore.applyRotatedAPIToken(newTok: String?) { if (newTok.isNullOrEmpty() || newTok == authToken) return; authToken = newTok; val id = activeServerId; if (id != null) { val list = servers.toMutableList(); val idx = list.indexOfFirst { it.id == id }; if (idx >= 0) { list[idx] = list[idx].copy(token = newTok); servers = list; persistServers() } }; if (baseURL.isNotEmpty()) { startStream(baseURL, newTok) } }; internal suspend fun PebbleStore.fetchTailcatImpl(peerId: String? = null): TailcatStatus {
    val res = api.call<TailcatStatus>(appendPeerIdParam("/api/tailcat", peerId))
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) tailcat = res
    return res
}
internal suspend fun PebbleStore.refreshTailcatImpl(peerId: String? = null) { if (baseURL.isBlank()) return; fetchTailcatImpl(peerId) }
internal suspend fun PebbleStore.revealTailcatTokenImpl(peerId: String? = null): String = api.call<TailcatStatus>(appendPeerIdParam("/api/tailcat?reveal=1", peerId)).apiToken.orEmpty()
internal suspend fun PebbleStore.setTailcatImpl(body: Map<String, Any?>, peerId: String? = null): TailcatStatus {
    val res = api.call<TailcatStatus>(appendPeerIdParam("/api/tailcat", peerId), method = "POST", body = body)
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        tailcat = res
        applyRotatedAPIToken(res.apiToken)
    }
    return res
}
internal suspend fun PebbleStore.fetchTailcatQRImpl(peerId: String? = null): ByteArray = api.rawBytes(appendPeerIdParam("/api/tailcat/qr.png", peerId))
internal suspend fun PebbleStore.fetchHostTailscaleImpl(peerId: String? = null): HostTailscaleStatus {
    val res = api.call<HostTailscaleStatus>(appendPeerIdParam("/api/tailscale", peerId))
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        hostTailscale = res
        saveHostTailscaleHint(res, activeServer)
    }
    return res
}
internal suspend fun PebbleStore.refreshHostTailscaleImpl(peerId: String? = null) { if (baseURL.isBlank()) return; fetchHostTailscaleImpl(peerId) }
internal suspend fun PebbleStore.setHostTailscaleImpl(body: Map<String, Any?>, peerId: String? = null): HostTailscaleStatus {
    val res = api.call<HostTailscaleStatus>(appendPeerIdParam("/api/tailscale", peerId), method = "POST", body = body)
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        hostTailscale = res
        saveHostTailscaleHint(res, activeServer)
        applyRotatedAPIToken(res.apiToken)
    }
    return res
}
internal suspend fun PebbleStore.fetchHostTailscaleQRImpl(peerId: String? = null): ByteArray = api.rawBytes(appendPeerIdParam("/api/tailscale/qr.png", peerId))
internal suspend fun PebbleStore.refreshMobileTailscaleImpl(includePeers: Boolean = false) {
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
            st = PebbleTunnel.tailscaleStatus(includePeers = false)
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
            prefs.edit().putBoolean("pebble.tsBound", true).putString("pebble.tsControlUrl", ctrl).apply()
            if (connState == ConnState.ERROR || (connState == ConnState.IDLE && activeServer != null)) {
                scope.launch { reconnect() }
            } else if (connState == ConnState.CONNECTED && hostTailscale == null) {
                scope.launch { runCatching { refreshHostTailscale() } }
            }
        }
    } finally {
        tsBinding = false
    }
}
internal suspend fun PebbleStore.logoutTailscaleImpl() {
    val wasUsingTailscale = isTailscale
    PebbleTunnel.tailscaleLogout()
    tsBound = false
    tsControlUrl = ""
    prefs.edit().putBoolean("pebble.tsBound", false).putString("pebble.tsControlUrl", "").apply()
    mobileTailscale = null
    if (wasUsingTailscale && activeServer != null) {
        scope.launch { reconnect() }
    }
}
internal suspend fun PebbleStore.refreshDesktopTargetsImpl(): List<DesktopTarget> { val d = api.call<TargetsResp>("/api/desktop/targets"); desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets.orEmpty()); d.machines?.let { desktopMachines = it }; d.activeTarget?.let { activeDesktopTarget = it }; syncTakeoverStateAndNotifications(d.takeovers.orEmpty(), notifyNew = false); return desktopTargets }; internal suspend fun PebbleStore.setActiveDesktopTargetImpl(target: String) { val res = api.call<ActiveTargetResp>("/api/desktop/target", method = "PUT", body = mapOf("target" to target)); res.activeTarget?.let { activeDesktopTarget = it } }; internal suspend fun PebbleStore.fetchDesktopStateImpl(target: String): DesktopState { val d = api.call<DesktopState>("/api/desktop/state?target=${encodeURIComponent(target)}"); syncTakeoverStateAndNotifications(d.takeovers.orEmpty(), notifyNew = false); return d }; internal suspend fun PebbleStore.fetchDesktopPermissionsImpl(target: String): DesktopPermissionsResp = api.call("/api/desktop/permissions?target=${encodeURIComponent(target)}")
internal suspend fun PebbleStore.requestDesktopPermissionImpl(target: String, permission: String, openSettings: Boolean = false, reset: Boolean = false): DesktopPermissionRequestResp =
    api.call("/api/desktop/permissions/request", method = "POST", body = buildMap { put("target", target); put("permission", permission); put("openSettings", openSettings); if (reset) put("reset", true) })
internal suspend fun PebbleStore.fetchDesktopFrameImpl(target: String, maxDim: Int = 1280, quality: Int = 72): DesktopFrame = api.call("/api/desktop/frame?target=${encodeURIComponent(target)}&windowId=&maxDim=$maxDim&quality=$quality", framePollTimeout = true)
private fun PebbleStore.wsBaseUrl(): String? {
    if (baseURL.isBlank()) return null
    return when {
        baseURL.startsWith("https://", ignoreCase = true) -> "wss://" + baseURL.substring(8)
        baseURL.startsWith("http://", ignoreCase = true) -> "ws://" + baseURL.substring(7)
        else -> null
    }
}
internal fun PebbleStore.makeDesktopWsUrlImpl(target: String, preset: String? = null, codec: String = "hevc"): String? { val wsBase = wsBaseUrl() ?: return null; val resolvedCodec = codec.ifBlank { "hevc" }; val presetPart = if (!preset.isNullOrBlank()) "&preset=${encodeURIComponent(preset)}" else ""; return "$wsBase/api/desktop/stream/ws?target=${encodeURIComponent(target)}&codec=${encodeURIComponent(resolvedCodec)}$presetPart" }; internal fun PebbleStore.isCellularNetworkImpl(): Boolean = runCatching { val cm = appContext.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return@runCatching false; val net = cm.activeNetwork ?: return@runCatching false; val caps = cm.getNetworkCapabilities(net) ?: return@runCatching false; if (caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) return@runCatching true; if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) { return@runCatching false }; cm.isActiveNetworkMetered }.getOrDefault(false)
internal fun PebbleStore.makeDesktopV2VideoWsUrlImpl(target: String, codec: String = "auto", preset: String? = null, maxWidth: Int = 0, maxHeight: Int = 0, cellular: Boolean = false, fps: Int = 0): String? { val wsBase = wsBaseUrl() ?: return null; val resolvedCodec = codec.ifBlank { "auto" }; val resolvedPreset = preset?.takeIf { it.isNotBlank() } ?: "auto"; val sb = StringBuilder(); sb.append(wsBase); sb.append("/api/desktop/v2/video/ws?target=").append(encodeURIComponent(target)); sb.append("&codec=").append(encodeURIComponent(resolvedCodec)); sb.append("&preset=").append(encodeURIComponent(resolvedPreset)); if (maxWidth > 0) { sb.append("&maxW=").append(maxWidth) }; if (maxHeight > 0) { sb.append("&maxH=").append(maxHeight) }; if (fps > 0) { sb.append("&fps=").append(fps.coerceIn(5, 120)) }; if (cellular) { sb.append("&net=cellular") }; return sb.toString() }; internal fun PebbleStore.makeDesktopV2ControlWsUrlImpl(target: String, clientId: String? = null): String? { val wsBase = wsBaseUrl() ?: return null; val suffix = buildString { if (isCellularNetworkImpl()) append("&net=cellular"); val cid = clientId?.trim().orEmpty(); if (cid.isNotEmpty()) append("&clientId=").append(encodeURIComponent(cid)) }; return "$wsBase/api/desktop/v2/control/ws?target=${encodeURIComponent(target)}$suffix" }; internal fun PebbleStore.makeDesktopGridWsUrlImpl(): String? { val wsBase = wsBaseUrl() ?: return null; return "$wsBase/api/desktop/grid/ws" }
internal suspend fun PebbleStore.fetchDesktopDirectoryImpl(): TargetsResp { val d = api.call<TargetsResp>("/api/desktop/targets"); desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets.orEmpty()); d.machines?.let { desktopMachines = it }; d.activeTarget?.let { activeDesktopTarget = it }; syncTakeoverStateAndNotifications(d.takeovers.orEmpty(), notifyNew = false); return d }; internal suspend fun PebbleStore.wakeDesktopTargetImpl(target: String) { api.rawText("/api/desktop/power", method = "POST", body = mapOf("target" to target, "action" to "wake")) }; internal suspend fun PebbleStore.reportViewerFocusImpl(clientId: String, botId: String? = null, mode: String = "single", target: String? = null, targets: List<String>? = null, name: String? = null, clear: Boolean = false) { if (!isConnected) return; val body = mutableMapOf<String, Any?>("clientId" to clientId); if (clear) { body["clear"] = true } else { body["mode"] = mode; if (!botId.isNullOrBlank()) body["botId"] = botId; if (!target.isNullOrBlank()) body["target"] = target; if (!targets.isNullOrEmpty()) body["targets"] = targets; if (!name.isNullOrBlank()) body["name"] = name }; runCatching { api.rawText("/api/desktop/viewer", method = "POST", body = body) } }; internal suspend fun PebbleStore.fetchClusterStatusImpl(): ClusterStatus { val st = api.call<ClusterStatus>("/api/cluster/status"); clusterStatus = st; st.mesh?.let { meshStatus = it }; return st }
internal suspend fun PebbleStore.refreshMeshStatusImpl(): MeshStatus? { if (baseURL.isEmpty()) return null; return try { val st = api.getMeshStatus(); meshStatus = st; st } catch (err: HubException) { if (err.isUnsupportedCapability) { null } else { throw err } } }; internal suspend fun PebbleStore.previewClusterJoinImpl(req: ClusterJoinPreviewRequest): ClusterJoinPreviewResponse = api.previewClusterJoin(req); internal suspend fun PebbleStore.joinClusterImpl(req: ClusterJoinRequest): ClusterJoinResponse { val res = api.joinCluster(req); coroutineScope { val c = async { runCatching { fetchClusterStatus() } }; val cf = async { runCatching { fetchSyncConflicts(diff = false) } }; val b = async { runCatching { refreshBots() } }; val pr = async { if (supports("projects")) runCatching { refreshProjects() } }; c.await(); cf.await(); b.await(); pr.await() }; return res }; internal suspend fun PebbleStore.reorderClusterHostsImpl(hostIds: List<String>) { api.rawText("/api/cluster/hosts/reorder", method = "POST", body = mapOf("hostIds" to hostIds)) }; internal suspend fun PebbleStore.reorderMeshDevicesImpl(deviceOrder: List<String>, onDemandDevices: List<String>? = null): MeshDeviceScheduleResp { val resp = api.reorderMeshDevices(deviceOrder, onDemandDevices); runCatching { fetchClusterStatus() }; return resp }
internal suspend fun PebbleStore.setPeerScheduleModeImpl(peerId: String, scheduleMode: String): MeshDeviceScheduleResp { val resp = api.setPeerScheduleMode(peerId, scheduleMode); runCatching { fetchClusterStatus() }; return resp }
internal suspend fun PebbleStore.updatePeerGatesImpl(peer: MeshPeerItem, patch: PeerGatesPatch) {
    api.updatePeerGates(peer, patch)
    runCatching { fetchClusterStatus() }
    if (peer.isSelf) {
        runCatching { loadSettings() }
        runCatching { refreshDesktopTargets() }
    }
}
internal suspend fun PebbleStore.removeClusterHostImpl(hostId: String, confirmLocalAuth: Boolean, ownerAuthHeaders: Map<String, String> = emptyMap()) { api.removeClusterHost(hostId, confirmLocalAuth = confirmLocalAuth, ownerAuthHeaders = ownerAuthHeaders) }; internal suspend fun PebbleStore.syncClusterNowImpl() { api.rawText("/api/sync/now", method = "POST", longTimeout = true) }; internal suspend fun PebbleStore.fetchSyncConflictsImpl(diff: Boolean = true): List<SyncConflictDetail> { val q = if (diff) "?diff=1" else ""; val items = api.call<SyncConflictsResp>("/api/sync/conflicts$q").items.orEmpty(); syncConflicts = items; return items }; internal suspend fun PebbleStore.resolveSyncConflictImpl(id: String, action: String) { api.rawText("/api/sync/conflicts/${encodeURIComponent(id)}/resolve", method = "POST", body = mapOf("action" to action)) }; internal suspend fun PebbleStore.sendDesktopInputImpl(body: Map<String, Any?>) { api.rawText("/api/desktop/input", method = "POST", body = body) }; internal suspend fun PebbleStore.resolveTakeoverImpl(id: String) { val prev = takeovers; syncTakeoverStateAndNotifications(prev.filterNot { it.id == id }, notifyNew = false); try { val r = api.call<TakeoversResp>("/api/desktop/takeover/resolve", method = "POST", body = mapOf("id" to id, "note" to L.t("takeoverResolvedNote"))); syncTakeoverStateAndNotifications(r.items.orEmpty(), notifyNew = false) } catch (e: Throwable) { syncTakeoverStateAndNotifications(prev, notifyNew = false); throw e } }
internal suspend fun PebbleStore.cancelTakeoverImpl(id: String) { val prev = takeovers; syncTakeoverStateAndNotifications(prev.filterNot { it.id == id }, notifyNew = false); try { val r = api.call<TakeoversResp>("/api/desktop/takeover/resolve", method = "POST", body = mapOf("id" to id, "cancelled" to true, "action" to "dismiss")); syncTakeoverStateAndNotifications(r.items.orEmpty(), notifyNew = false) } catch (e: Throwable) { syncTakeoverStateAndNotifications(prev, notifyNew = false); throw e } }
internal suspend fun PebbleStore.replyQuestionImpl(id: String, answers: Map<String, Any?>, cancelled: Boolean) { val prev = questions; questions = prev.filterNot { it.id == id }; try { val r = api.call<QuestionsResp>("/api/questions/${encodeURIComponent(id)}/reply", method = "POST", body = mapOf("answers" to answers, "cancelled" to cancelled)); questions = r.items.orEmpty() } catch (e: Throwable) { questions = prev; throw e } }; internal suspend fun PebbleStore.respondSecretImpl(id: String, action: String, value: String? = null, values: Map<String, String>? = null, provider: String? = null, itemId: String? = null, saveToVault: Boolean? = null, vaultConflictAction: String? = null, vaultConflictTargetId: String? = null) { val optimistic = action == "decline" || action == "takeover"; val prev = secrets; if (optimistic) { secrets = prev.filterNot { it.id == id } }; val body = mutableMapOf<String, Any?>("action" to action); if (value != null) body["value"] = value; if (values != null) body["values"] = values; if (!provider.isNullOrEmpty()) body["provider"] = provider; if (!itemId.isNullOrEmpty()) body["itemId"] = itemId; if (saveToVault != null) body["saveToVault"] = saveToVault; if (!vaultConflictAction.isNullOrBlank()) body["vaultConflictAction"] = vaultConflictAction; if (!vaultConflictTargetId.isNullOrBlank()) body["vaultConflictTargetId"] = vaultConflictTargetId; try { val r = api.call<SecretsResp>("/api/secrets/${encodeURIComponent(id)}/respond", method = "POST", body = body); secrets = r.items.orEmpty() } catch (e: Throwable) { if (optimistic) { secrets = prev }; throw e } }; internal fun PebbleStore.harnessInfoImpl(id: String?): HarnessInfo? { if (id.isNullOrEmpty()) return null; return settings?.harnesses?.firstOrNull { it.id == id } }; internal fun supportsNativeSandboxFor(settings: SettingsData?, harnessId: String?): Boolean { val clean = harnessId?.trim().orEmpty(); if (clean.isEmpty()) return false; return settings?.harnesses?.firstOrNull { it.id == clean }?.supportsNativeSandbox == true }
internal fun PebbleStore.supportsNativeSandboxImpl(harnessId: String?): Boolean = supportsNativeSandboxFor(settings, harnessId); internal val CANONICAL_PERMISSION_MODES: List<String> = listOf("auto", "ask", "plan"); internal fun normalizePermissionMode(raw: String?): String { val cur = raw?.trim()?.lowercase().orEmpty(); return if (cur == "edit") "ask" else cur }; internal fun normalizeSupportedPermissionModes(rawModes: List<String>?): List<String> { if (rawModes.isNullOrEmpty()) return CANONICAL_PERMISSION_MODES; val seen = LinkedHashSet<String>(); for (raw in rawModes) { val m = normalizePermissionMode(raw); if (m.isNotEmpty()) seen.add(m) }; return if (seen.isEmpty()) CANONICAL_PERMISSION_MODES else seen.toList() }; internal fun supportedPermissionModesFor(settings: SettingsData?, harnessId: String?): List<String> { if (harnessId.isNullOrEmpty()) return CANONICAL_PERMISSION_MODES; val info = settings?.harnesses?.firstOrNull { it.id == harnessId } ?: return CANONICAL_PERMISSION_MODES; return info.supportedModes }; internal fun clampPermissionModeFor(raw: String?, settings: SettingsData?, harnessId: String?): String { val modes = supportedPermissionModesFor(settings, harnessId); val cur = normalizePermissionMode(raw); if (cur.isNotEmpty() && cur in modes) return cur; return if ("auto" in modes) "auto" else modes.firstOrNull() ?: "auto" }
internal fun resolveExplicitBotPermissionModeFor(bot: BotStatus?): String {
    if (bot == null || bot.permissionModeInherited) return ""
    return normalizePermissionMode(bot.permissionMode)
}
internal fun resolveGlobalPermissionModeFor(
    settings: SettingsData?,
    harnessId: String? = null,
    fallbackMode: String? = null,
): String {
    val raw = settings?.defaultPermissionMode?.trim()?.takeIf { it.isNotEmpty() }
        ?: fallbackMode?.trim()?.takeIf { it.isNotEmpty() }
        ?: "auto"
    return clampPermissionModeFor(raw, settings, harnessId)
}
internal fun clampBotPermissionModeSelectionFor(
    raw: String?,
    settings: SettingsData?,
    harnessId: String?,
): String {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.isEmpty()) return ""
    return clampPermissionModeFor(trimmed, settings, harnessId)
}
internal fun resolveEffectiveBotPermissionModeFor(
    bot: BotStatus?,
    settings: SettingsData?,
    harnessId: String? = resolveEffectiveBotHarness(bot, settings),
): String {
    if (bot != null) {
        if (bot.permissionModeInherited) {
            return resolveGlobalPermissionModeFor(settings, harnessId, bot.permissionMode)
        }
        val explicit = normalizePermissionMode(bot.permissionMode)
        if (explicit.isNotEmpty()) {
            return clampPermissionModeFor(explicit, settings, harnessId)
        }
    }
    return resolveGlobalPermissionModeFor(settings, harnessId)
}
internal fun PebbleStore.supportedPermissionModesImpl(harnessId: String?): List<String> = supportedPermissionModesFor(settings, harnessId); internal fun PebbleStore.clampPermissionModeImpl(raw: String?, harnessId: String?): String = clampPermissionModeFor(raw, settings, harnessId); internal fun PebbleStore.resolveExplicitBotPermissionModeImpl(bot: BotStatus?): String = resolveExplicitBotPermissionModeFor(bot); internal fun PebbleStore.resolveGlobalPermissionModeImpl(harnessId: String? = null, fallbackMode: String? = null): String = resolveGlobalPermissionModeFor(settings, harnessId, fallbackMode); internal fun PebbleStore.clampBotPermissionModeSelectionImpl(raw: String?, harnessId: String?): String = clampBotPermissionModeSelectionFor(raw, settings, harnessId); internal fun PebbleStore.resolveEffectiveBotPermissionModeImpl(bot: BotStatus?, harnessId: String? = resolveEffectiveBotHarness(bot, settings)): String = resolveEffectiveBotPermissionModeFor(bot, settings, harnessId); internal fun PebbleStore.permissionModeLabelImpl(raw: String?): String? { val trimmed = raw?.trim().orEmpty(); if (trimmed.isEmpty()) return null; val mode = normalizePermissionMode(trimmed); val key = "permMode_$mode"; val localized = t(key); return if (localized == key) trimmed else localized }; internal suspend fun PebbleStore.replyApprovalImpl(id: String, decision: String, optionId: String? = null, reason: String? = null) { val prev = approvals; approvals = prev.filterNot { it.id == id }; val body = mutableMapOf<String, Any?>("decision" to decision); if (!optionId.isNullOrEmpty()) body["optionId"] = optionId; if (!reason.isNullOrEmpty()) body["reason"] = reason; try { val r = api.call<ApprovalsResp>("/api/approvals/${encodeURIComponent(id)}/reply", method = "POST", body = body); approvals = r.items.orEmpty() } catch (e: Throwable) { approvals = prev; throw e } }
internal suspend fun PebbleStore.respondCardImpl(cardId: String, actionId: String, selectedOption: String? = null, values: Map<String, Any?>? = null, itemId: String? = null) { val body = mutableMapOf<String, Any?>("actionId" to actionId); if (!itemId.isNullOrEmpty()) body["itemId"] = itemId; if (!selectedOption.isNullOrEmpty()) body["selectedOption"] = selectedOption; if (!values.isNullOrEmpty()) body["values"] = values; val r = api.call<CardRespondResp>("/api/cards/${encodeURIComponent(cardId)}/respond", method = "POST", body = body); val updated = r.message; val bid = updated?.botId; if (updated != null && !bid.isNullOrEmpty()) { updateIncoming(bid, updated) }; val hasHints = r.mutatedBots != null || r.mutatedSettings != null; if (!hasHints || r.mutatedBots == true) { scope.launch { runCatching { refreshBots() } } }; if (!hasHints || r.mutatedSettings == true) { scope.launch { runCatching { loadSettings() } } } }
internal suspend fun PebbleStore.selectNextStepImpl(botId: String, messageId: String, optionId: String): Boolean { val body = mapOf<String, Any?>("optionId" to optionId, "source" to "mobile"); val r = api.call<NextStepSelectResp>("/api/messages/${encodeURIComponent(messageId)}/next-step", method = "POST", body = body); val updated = r.message; val bid = updated?.botId?.takeIf { it.isNotBlank() } ?: botId; if (updated != null && bid.isNotEmpty()) { updateIncoming(bid, updated) }; return r.wokeBot || updated != null }
internal suspend fun PebbleStore.listWorkspaceFilesImpl(botId: String, path: String = "", showHidden: Boolean = false): WorkspaceListResult = api.listWorkspaceFiles(botId, path, showHidden); internal suspend fun PebbleStore.readWorkspaceFileImpl(botId: String, path: String, maxBytes: Int? = null): WorkspaceFileContent = api.readWorkspaceFile(botId, path, maxBytes); internal suspend fun PebbleStore.readMediaPreviewImpl(mediaUrl: String, name: String? = null, full: Boolean = false): WorkspaceFileContent = api.readMediaPreview(mediaUrl, name, full); internal suspend fun PebbleStore.fetchPinnedArtifactsImpl(botId: String): List<PinnedArtifact> { val items = api.listPinnedArtifacts(botId); pinnedArtifacts[botId] = items; return items }; internal suspend fun PebbleStore.pinArtifactImpl(botId: String, path: String? = null, mediaId: String? = null, filename: String? = null, title: String? = null): PinnedArtifact { val saved = api.pinArtifact(botId, path = path, mediaId = mediaId, filename = filename, title = title); val cur = pinnedArtifacts[botId].orEmpty().filterNot { it.path == saved.path }; pinnedArtifacts[botId] = listOf(saved) + cur; return saved }; internal suspend fun PebbleStore.unpinArtifactImpl(botId: String, path: String) { api.unpinArtifact(botId, path); pinnedArtifacts[botId] = pinnedArtifacts[botId].orEmpty().filterNot { it.path == path } }; internal suspend fun PebbleStore.workspaceFileImageURLImpl(botId: String, path: String): String { val tk = api.issueWorkspaceFileTicket(botId, path); return api.workspaceFileRawUrl(botId, path, tk.ticket, download = false) }; internal suspend fun PebbleStore.workspaceFileRawURLImpl(botId: String, path: String, download: Boolean = false): String { val tk = api.issueWorkspaceFileTicket(botId, path); return api.workspaceFileRawUrl(botId, path, tk.ticket, download = download) }; internal suspend fun PebbleStore.downloadWorkspaceFileToTempImpl(botId: String, path: String, fileName: String): java.io.File = api.downloadWorkspaceFileToTemp(appContext.cacheDir, botId, path, fileName)
internal fun PebbleStore.insertIntoChatImpl(text: String, botId: String? = null) { val nextSeq = (pendingChatInsert?.seq ?: 0) + 1; pendingChatInsert = PendingChatInsert(seq = nextSeq, text = text, botId = botId) }; internal fun PebbleStore.consumePendingChatInsertImpl(seq: Int) { if (pendingChatInsert?.seq == seq) { pendingChatInsert = null } }; internal fun PebbleStore.consumePendingStageOpenImpl() { pendingStageOpen = null }
