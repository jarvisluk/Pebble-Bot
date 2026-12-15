package ai.pebble.android.data

import ai.pebble.android.i18n.L
import ai.pebble.android.notify.BotActivityService
import androidx.compose.runtime.snapshots.Snapshot
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal const val EPHEMERAL_SERVER_ID = "__ephemeral__"

internal fun resolveActiveServer(
    ephemeralServer: ServerProfile?,
    servers: List<ServerProfile>,
    activeServerId: String?,
): ServerProfile? = ephemeralServer ?: servers.firstOrNull { it.id == activeServerId }

internal fun buildEphemeralProfile(
    label: String,
    address: String,
    token: String,
    fallbackLabel: String,
): ServerProfile {
    val norm = normalizeAddress(address)
    if (norm.cleanAddress.isEmpty()) throw HubException(L.t("enterValidAddr"))
    val tok = token.ifEmpty { norm.token }.trim()
    val lbl = label.trim()
    val def = if (norm.isTailcat || norm.isMesh) {
        fallbackLabel
    } else {
        norm.cleanAddress.replace(Regex("^https?://"), "")
    }
    return ServerProfile(
        id = EPHEMERAL_SERVER_ID,
        label = lbl.ifEmpty { def },
        address = norm.cleanAddress,
        token = tok,
    )
}

internal fun shouldRunBackgroundService(
    inForeground: Boolean,
    isConnected: Boolean,
    busyCount: Int,
): Boolean = !inForeground && isConnected && busyCount > 0

internal fun PebbleStore.syncBackgroundServiceImpl() {
    val busyNames = activeActivityBotNames()
    if (shouldRunBackgroundService(inForeground = inForeground, isConnected = isConnected, busyCount = busyNames.size)) {
        BotActivityService.start(appContext, busyNames)
    } else {
        BotActivityService.stop(appContext)
    }
}


internal suspend fun PebbleStore.connectProfileImpl(profile: ServerProfile) {
    connSeq += 1
    val seq = connSeq
    stream.stop()
    online = false
    usingStandby = false
    val targetScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
    if (targetScope != activeCacheScope) {
        cancelAllPersistJobs()
        bots = emptyList()
        msgs.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear()
        hydratedMessageBots.clear(); syncedMessageBots.clear(); messageEtags.clear()
        commandsCache.clear(); tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear()
        unread.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); routines.clear()
        tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear()
        ripples.clear(); ripplePosts.clear(); rippleEventSeq.clear()
        cloneActivity.clear()
        activeCacheScope = targetScope
        if (targetScope != null) {
            prehydrateCachedScope(targetScope)
        }
    }
    connState = ConnState.CONNECTING
    connError = ""
    serverInfo = null
    unsupportedCaps = emptySet()
    dismissedCompatProto = 0
    updateStatus = null
    updateChecking = false
    meshStatus = null
    cacheWindowProfiles = emptyList()
    activeCacheProbes = emptyList()
    lastCacheProbeEvent = null
    contextStats = null
    localEmbedStatus = null
    projects = emptyList()
    projectStatuses.clear()
    projectsLoading = false
    projectsBusy = emptySet()
    vaultStatus = null
    vaultItems = emptyList()
    vaultLoading = false

    try {
        connectEndpoint(profile, profile.address, profile.token, isStandby = false, seq = seq)
    } catch (err: Throwable) {
        if (seq != connSeq) return
        if ((err as? HubException)?.unauthorized == true) {
            handleConnectError(err)
            return
        }
        val candidates = mutableListOf<Pair<String, String>>()
        val sbAddr = profile.standbyAddress.orEmpty().trim()
        if (sbAddr.isNotEmpty()) candidates.add(sbAddr to profile.standbyToken.orEmpty())
        for (fb in profile.fallbackHosts.orEmpty()) {
            val addr = fb.address.trim()
            if (addr.isNotEmpty() && addr != sbAddr) {
                candidates.add(addr to fb.token.orEmpty())
            }
        }
        var lastErr = err
        for ((addr, tok) in candidates) {
            try {
                connectEndpoint(profile, addr, tok, isStandby = true, seq = seq)
                return
            } catch (e2: Throwable) {
                if (seq != connSeq) return
                lastErr = e2
                if ((e2 as? HubException)?.unauthorized == true) break
            }
        }
        handleConnectError(lastErr)
    }
}

private fun PebbleStore.handleConnectError(error: Throwable) {
    usingStandby = false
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

private suspend fun PebbleStore.connectEndpoint(
    profile: ServerProfile,
    rawAddress: String,
    rawToken: String,
    isStandby: Boolean,
    seq: Int,
) {
    val norm = normalizeAddress(rawAddress)
    var tok = rawToken.ifEmpty { norm.token }
    var url = norm.cleanAddress
    try {
        if (norm.isTailscale) {
            if (mobileTailscale?.state != "running") {
                val st = PebbleTunnel.tailscaleStart(appContext, controlUrl = tsControlUrl)
                mobileTailscale = st
                if (st.state == "needs_login" && !st.authUrl.isNullOrBlank()) {
                    onOpenExternalUrl?.invoke(st.authUrl)
                }
            }
            val r = PebbleTunnel.start(norm.cleanAddress, tok)
            if (seq != connSeq) return
            url = r.url
            if (tok.isEmpty() && r.token.isNotEmpty()) tok = r.token
        } else if (norm.isTailcat || norm.isMesh) {
            val r = PebbleTunnel.start(norm.cleanAddress, tok)
            if (seq != connSeq) return
            url = r.url
            if (tok.isEmpty() && r.token.isNotEmpty()) tok = r.token
        } else {
            PebbleTunnel.stop()
        }
        if (seq != connSeq) return

        if (!isStandby && (tok != profile.token || norm.cleanAddress != profile.address)) {
            if (profile.id == EPHEMERAL_SERVER_ID || ephemeralServer?.id == profile.id) {
                ephemeralServer = profile.copy(address = norm.cleanAddress, token = tok)
            } else {
                val list = servers.toMutableList()
                val idx = list.indexOfFirst { it.id == profile.id }
                if (idx >= 0) {
                    list[idx] = list[idx].copy(address = norm.cleanAddress, token = tok)
                    servers = list
                    persistServers()
                }
            }
        }
        isTailcat = norm.isTailcat || norm.isMesh
        isTailscale = norm.isTailscale
        baseURL = url
        authToken = tok

        val client = ApiClient(url, tok)
        val data = client.call<BotsResp>("/api/bots")
        if (seq != connSeq) return
        serverInfo = data.server
        unsupportedCaps = emptySet()
        val list = data.bots.orEmpty()
        val nextScope = if (isEphemeralSession || profile.id == EPHEMERAL_SERVER_ID) null else "profile:${profile.id}"
        val prevScope = activeCacheScope
        val sameScope = nextScope != null && nextScope == prevScope
        val switchingScope = prevScope != null && prevScope != nextScope
        val validIds = list.mapTo(HashSet(list.size)) { it.id }
        Snapshot.withMutableSnapshot {
            bots = list
            if (switchingScope) {
                pendingPinnedSync = null
                pinnedSyncJob?.cancel()
                pinnedSyncJob = null
                settings = null
                applyLocalBotListLayout(botListLayout.copy(pinnedIds = emptyList()), persist = false)
            } else {
                settings?.let { reconcilePinnedBotsFromSettings(it) }
            }
            if (!sameScope) {
                cancelAllPersistJobs()
                msgs.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear()
                hydratedMessageBots.clear(); messageEtags.clear()
            } else {
                msgs.keys.toList().filter { it !in validIds }.forEach { msgs.remove(it) }
                messageSyncSeq.keys.toList().filter { it !in validIds }.forEach { messageSyncSeq.remove(it) }
                loadingMessageBots = loadingMessageBots.filterTo(HashSet()) { it in validIds }
                last.keys.toList().filter { it !in validIds }.forEach { last.remove(it) }
                hydratedMessageBots.retainAll(validIds)
                messageEtags.keys.retainAll(validIds)
            }
            sseGen += 1
            syncedMessageBots.clear()
            tasksFetchedAtMs.clear()
            ripplesFetchedAtMs.clear()
            activeCacheScope = nextScope
            unread.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear(); routines.clear()
            tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear()
            ripples.clear(); ripplePosts.clear(); rippleEventSeq.clear()
            cloneActivity.clear()
            list.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }
            syncLiveTurnsFromBots(list)
            resetModelsCache()
        }
        hydrateChatCache(nextScope, list, seq)
        if (seq != connSeq) return
        persistBotSnapshotImmediate()
        Snapshot.withMutableSnapshot {
            usingStandby = isStandby
            connState = ConnState.CONNECTED
            connError = ""
        }
        ClientDiagnosticsLogger.attach(this)
        ClientDiagnosticsLogger.log(
            "info",
            "conn",
            "connected to hub",
            mapOf("standby" to isStandby.toString()),
        )
        syncBackgroundService()
        drainPendingNotificationInterrupts()

        val previewsIncluded = data.botPreviewsIncluded == true
        applyBotPreviews(list)
        activeChat?.takeIf { it in validIds }?.let { bid ->
            scope.launch {
                if (seq == connSeq) runCatching { loadMessages(bid, force = true) }
            }
        }
        for (b in list) {
            scope.launch {
                val (items, fetchedTasks, fetchedRipples) = coroutineScope {
                    val msgDef = if (!previewsIncluded && b.id != activeChat) {
                        async {
                            runCatching {
                                client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10")
                            }.getOrNull()?.messages
                        }
                    } else null
                    val taskDef = async {
                        runCatching {
                            client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50")
                        }.getOrNull()?.tasks
                    }
                    val rippleDef = async {
                        runCatching {
                            client.call<RipplesResp>("/api/bots/${encodeURIComponent(b.id)}/ripples?limit=20")
                        }.getOrNull()?.ripples
                    }
                    Triple(msgDef?.await(), taskDef.await(), rippleDef.await())
                }
                if (seq != connSeq) return@launch
                var persistMsgs: List<ChatMessage>? = null
                var needSnapshotPersist = false
                Snapshot.withMutableSnapshot {
                    if (items != null) {
                        if (items.size < 10 && b.id !in hydratedMessageBots) {
                            val hydrated = mergeCachedWithInMemory(items, msgs[b.id].orEmpty())
                            hydratedMessageBots.add(b.id)
                            if (msgs[b.id] != hydrated.messages) {
                                msgs[b.id] = hydrated.messages
                            }
                            persistMsgs = hydrated.messages
                        }
                        pickLastPreviewMessage(items)?.let { m ->
                            if (last[b.id] != m) {
                                last[b.id] = m
                                needSnapshotPersist = true
                            }
                        }
                    }
                    if (fetchedTasks != null) {
                        tasks[b.id] = fetchedTasks
                        fetchedTasks.forEach { hydrateTaskLiveState(it) }
                        cloneActivity.syncTasksForBot(b.id, fetchedTasks)
                    }
                    if (fetchedRipples != null) {
                        ripples[b.id] = fetchedRipples
                    }
                }
                persistMsgs?.let { persistBotCacheImmediate(b.id, it, "") }
                if (needSnapshotPersist) scheduleBotSnapshotPersist()
                if (fetchedTasks != null) syncBackgroundService()
            }
        }
        scope.launch {
            coroutineScope {
                val settingsDef = async { runCatching { client.call<SettingsData>("/api/settings") }.getOrNull() }
                val nodesDef = async { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes }
                val takeoversDef = async { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items }
                val targetsDef = async { runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull() }
                val questionsDef = async { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items }
                val secretsDef = async { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items }
                val approvalsDef = async { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items }

                val s = settingsDef.await()
                val n = nodesDef.await()
                val to = takeoversDef.await()
                val tg = targetsDef.await()
                val q = questionsDef.await()
                val sec = secretsDef.await()
                val apr = approvalsDef.await()
                if (seq == connSeq) {
                    Snapshot.withMutableSnapshot {
                        if (s != null) {
                            applySettingsFromServer(s)
                        }
                        if (n != null) nodes = n
                        if (to != null) takeovers = to
                        if (tg != null) {
                            desktopTargets = tg.targets.orEmpty()
                            tg.activeTarget?.let { activeDesktopTarget = it }
                        }
                        if (q != null) questions = q
                        if (sec != null) secrets = sec
                        if (apr != null) approvals = apr
                    }
                }
            }
        }
        scope.launch {
            coroutineScope {
                val tailcatDef = async { runCatching { client.call<TailcatStatus>("/api/tailcat") }.getOrNull() }
                val hostTsDef = async { runCatching { client.call<HostTailscaleStatus>("/api/tailscale") }.getOrNull() }
                val updateDef = async { runCatching { client.call<UpdateStatus>("/api/update") }.getOrNull() }
                val tc = tailcatDef.await()
                val hts = hostTsDef.await()
                val upd = updateDef.await()
                if (seq == connSeq) {
                    Snapshot.withMutableSnapshot {
                        if (tc != null) tailcat = tc
                        if (hts != null) hostTailscale = hts
                        if (upd != null) updateStatus = upd
                    }
                }
            }
        }
        scope.launch { if (seq == connSeq) refreshLANJoinRequests() }
        startStream(url, tok)
    } catch (err: Throwable) {
        if (seq == connSeq) {
            baseURL = url
            authToken = tok
            isTailcat = norm.isTailcat
            isTailscale = norm.isTailscale
        }
        throw err
    }
}

internal suspend fun PebbleStore.resumeImpl() {
    val cur = activeServer ?: return
    if (baseURL.isEmpty()) return
    val url = baseURL
    val tok = authToken
    val seq = connSeq
    try {
        val client = ApiClient(url, tok)
        val d = client.call<BotsResp>("/api/bots")
        if (seq != connSeq) return
        serverInfo = d.server
        val botList = d.bots.orEmpty()
        val previewsIncluded = d.botPreviewsIncluded == true
        bots = botList
        if (applyBotPreviews(botList)) scheduleBotSnapshotPersist()
        botList.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }
        syncLiveTurnsFromBots(botList)
        syncBackgroundService()
        sseGen += 1
        invalidateSyncedMessages()
        startStream(url, tok)
        activeChat?.let { bid ->
            loadMessages(bid, force = true)
            if (seq != connSeq) return
        }
        for (b in botList) {
            scope.launch {
                runCatching { client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50") }
                    .getOrNull()?.tasks?.let { t ->
                        if (seq == connSeq) {
                            tasks[b.id] = t
                            t.forEach { hydrateTaskLiveState(it) }
                            cloneActivity.syncTasksForBot(b.id, t)
                            syncBackgroundService()
                        }
                    }
            }
            if (!previewsIncluded && b.id != activeChat) {
                scope.launch {
                    runCatching { client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10") }
                        .getOrNull()?.messages?.let { pickLastPreviewMessage(it) }?.let { m ->
                            if (seq == connSeq) last[b.id] = m
                        }
                }
            }
        }
        scope.launch {
            runCatching { client.call<SettingsData>("/api/settings") }.getOrNull()?.let { s ->
                if (seq == connSeq) {
                    Snapshot.withMutableSnapshot { applySettingsFromServer(s) }
                }
            }
        }
        scope.launch { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items?.let { if (seq == connSeq) approvals = it } }
        scope.launch { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items?.let { if (seq == connSeq) questions = it } }
        scope.launch { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items?.let { if (seq == connSeq) secrets = it } }
        scope.launch { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items?.let { if (seq == connSeq) takeovers = it } }
        scope.launch { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes?.let { if (seq == connSeq) nodes = it } }
        scope.launch {
            runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull()?.let { t ->
                if (seq == connSeq) {
                    desktopTargets = t.targets.orEmpty()
                    t.activeTarget?.let { activeDesktopTarget = it }
                }
            }
        }
    } catch (_: Throwable) {
        if (seq == connSeq) {
            connectProfile(cur)
        }
    }
}

internal fun PebbleStore.requestResyncSnapshot(url: String, tok: String, seq: Int) {
    if (url.isEmpty() || seq != connSeq) return
    sseGen += 1
    invalidateSyncedMessages()
    scope.launch {
        if (seq == connSeq) {
            resyncSnapshotImpl(url, tok, seq)
        }
    }
}

internal suspend fun PebbleStore.resyncSnapshotImpl(url: String, tok: String, seq: Int) {
    if (url.isEmpty() || seq != connSeq) return
    if (resyncInFlight) {
        resyncPending = true
        return
    }
    resyncInFlight = true
    try {
        do {
            resyncPending = false
            if (url.isEmpty() || seq != connSeq) break
            resyncSnapshotPass(url, tok, seq)
        } while (resyncPending && seq == connSeq && url.isNotEmpty())
    } finally {
        resyncInFlight = false
        resyncPending = false
    }
}

private suspend fun PebbleStore.resyncSnapshotPass(url: String, tok: String, seq: Int) {
    val client = ApiClient(url, tok)
    val d = runCatching { client.call<BotsResp>("/api/bots") }.getOrNull() ?: return
    if (seq != connSeq) return
    serverInfo = d.server
    val botList = d.bots.orEmpty()
    val previewsIncluded = d.botPreviewsIncluded == true
    bots = botList
    if (applyBotPreviews(botList)) scheduleBotSnapshotPersist()
    botList.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }
    syncLiveTurnsFromBots(botList)
    syncBackgroundService()
    sseGen += 1
    invalidateSyncedMessages()
    activeChat?.let { bid ->
        runCatching { loadMessages(bid, force = true) }
        if (seq != connSeq) return
    }
    for (b in botList) {
        scope.launch {
            runCatching { client.call<TasksResp>("/api/bots/${encodeURIComponent(b.id)}/tasks?limit=50") }
                .getOrNull()?.tasks?.let { t ->
                    if (seq == connSeq) {
                        tasks[b.id] = t
                        t.forEach { hydrateTaskLiveState(it) }
                        cloneActivity.syncTasksForBot(b.id, t)
                        syncBackgroundService()
                    }
                }
        }
        scope.launch {
            runCatching { client.call<RipplesResp>("/api/bots/${encodeURIComponent(b.id)}/ripples?limit=20") }
                .getOrNull()?.ripples?.let { r ->
                    if (seq == connSeq) ripples[b.id] = r
                }
        }
        if (!previewsIncluded && b.id != activeChat) {
            scope.launch {
                runCatching { client.call<MessagesResp>("/api/bots/${encodeURIComponent(b.id)}/messages?limit=10") }
                    .getOrNull()?.messages?.let { pickLastPreviewMessage(it) }?.let { m ->
                        if (seq == connSeq) last[b.id] = m
                    }
            }
        }
    }
    scope.launch {
        runCatching { client.call<SettingsData>("/api/settings") }.getOrNull()?.let {
            if (seq == connSeq) {
                applySettingsFromServer(it)
            }
        }
    }
    scope.launch { runCatching { client.call<ApprovalsResp>("/api/approvals") }.getOrNull()?.items?.let { if (seq == connSeq) approvals = it } }
    scope.launch { runCatching { client.call<QuestionsResp>("/api/questions") }.getOrNull()?.items?.let { if (seq == connSeq) questions = it } }
    scope.launch { runCatching { client.call<SecretsResp>("/api/secrets") }.getOrNull()?.items?.let { if (seq == connSeq) secrets = it } }
    scope.launch { runCatching { client.call<TakeoversResp>("/api/desktop/takeovers") }.getOrNull()?.items?.let { if (seq == connSeq) takeovers = it } }
    scope.launch { runCatching { client.call<NodesResp>("/api/nodes") }.getOrNull()?.nodes?.let { if (seq == connSeq) nodes = it } }
    scope.launch {
        runCatching { client.call<TargetsResp>("/api/desktop/targets") }.getOrNull()?.let { t ->
            if (seq == connSeq) {
                desktopTargets = t.targets.orEmpty()
                t.activeTarget?.let { activeDesktopTarget = it }
            }
        }
    }
    scope.launch { runCatching { client.call<UpdateStatus>("/api/update") }.getOrNull()?.let { if (seq == connSeq) updateStatus = it } }
}

internal suspend fun PebbleStore.connectEphemeralServerImpl(
    label: String,
    address: String,
    token: String,
) {
    val target = buildEphemeralProfile(
        label = label,
        address = address,
        token = token,
        fallbackLabel = L.t("remoteHostDefault"),
    )
    ephemeralServer = target
    connectProfile(target)
}

internal suspend fun PebbleStore.addAndConnectServerImpl(
    label: String,
    address: String,
    token: String,
    standbyAddress: String? = null,
    standbyToken: String? = null,
    ephemeral: Boolean = false,
) {
    if (ephemeral) {
        connectEphemeralServerImpl(label = label, address = address, token = token)
        return
    }
    val norm = normalizeAddress(address)
    if (norm.cleanAddress.isEmpty()) throw HubException(L.t("enterValidAddr"))
    val tok = token.ifEmpty { norm.token }.trim()
    val lbl = label.trim()
    val sbTokTrim = standbyToken.orEmpty().trim()
    val sbParts = standbyAddress.orEmpty()
        .split(',', '\n')
        .map { it.trim() }
        .filter { it.isNotEmpty() }
    val fallbacks = mutableListOf<FallbackHost>()
    for (part in sbParts) {
        val fn = normalizeAddress(part)
        if (fn.cleanAddress.isNotEmpty()) {
            val ft = sbTokTrim.ifEmpty { fn.token.ifEmpty { null } }
            fallbacks.add(FallbackHost(label = null, address = fn.cleanAddress, token = ft))
        }
    }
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
        val def = if (norm.isTailcat || norm.isMesh) {
            L.t("remoteHostDefault")
        } else {
            norm.cleanAddress.replace(Regex("^https?://"), "")
        }
        target = ServerProfile(
            id = System.currentTimeMillis().toString(),
            label = lbl.ifEmpty { def },
            address = norm.cleanAddress,
            token = tok,
            standbyAddress = if (!sbAddr.isNullOrEmpty()) sbAddr else null,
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
    if (switchingServer) {
        clearActiveNotificationsAndService()
    }
    connectProfile(target)
}

internal suspend fun PebbleStore.selectServerImpl(id: String) {
    val target = servers.firstOrNull { it.id == id } ?: return
    val switchingServer = activeServerId != id || ephemeralServer != null
    ephemeralServer = null
    activeServerId = id
    persistServers()
    if (switchingServer) {
        clearActiveNotificationsAndService()
    }
    connectProfile(target)
}

internal suspend fun PebbleStore.removeServerImpl(id: String) {
    val list = servers.filterNot { it.id == id }
    scope.launch { chatCache.removeScope("profile:$id") }
    val removingActive = activeServerId == id
    servers = list
    if (removingActive) activeServerId = list.firstOrNull()?.id
    persistServers()
    if (!removingActive) return
    clearActiveNotificationsAndService()
    val next = list.firstOrNull()
    if (next != null) {
        connectProfile(next)
    } else {
        connSeq += 1
        sseGen += 1
        cancelAllPersistJobs()
        activeCacheScope = null
        hydratedMessageBots.clear()
        syncedMessageBots.clear()
        messageEtags.clear()
        commandsCache.clear()
        tasksFetchedAtMs.clear()
        ripplesFetchedAtMs.clear()
        stream.stop()
        PebbleTunnel.stop()
        baseURL = ""; authToken = ""
        bots = emptyList(); msgs.clear(); messageSyncSeq.clear(); loadingMessageBots = emptySet(); last.clear(); tools.clear(); liveTurns.clear(); expandedReplyKeys.clear()
        tasks.clear(); taskEvents.clear(); taskFetchedSeq.clear(); taskTools.clear(); taskToolSeq.clear(); taskStreamText.clear()
        cloneActivity.clear()
        takeovers = emptyList(); questions = emptyList(); secrets = emptyList(); approvals = emptyList()
        activeTakeoverIds.clear(); activeApprovalIds.clear()
        serverInfo = null; unsupportedCaps = emptySet(); dismissedCompatProto = 0
        updateStatus = null; updateChecking = false
        cacheWindowProfiles = emptyList(); activeCacheProbes = emptyList(); lastCacheProbeEvent = null; contextStats = null; localEmbedStatus = null
        projects = emptyList(); projectStatuses.clear(); projectsLoading = false; projectsBusy = emptySet()
        vaultStatus = null; vaultItems = emptyList(); vaultLoading = false
        pendingPinnedSync = null; pinnedSyncJob?.cancel(); pinnedSyncJob = null
        settings = null
        applyLocalBotListLayout(botListLayout.copy(pinnedIds = emptyList()), persist = false)
        connState = ConnState.IDLE
        connError = ""
        syncBackgroundService()
    }
}

internal suspend fun PebbleStore.reconnectImpl() {
    activeServer?.let { connectProfile(it) }
}
