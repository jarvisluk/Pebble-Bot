package ai.pebble.android.data

import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal fun PebbleStore.applySettingsFromServer(s: SettingsData) {
    settings = s
    s.mesh?.let { meshStatus = it }
    reconcilePinnedBotsFromSettings(s)
}

internal fun PebbleStore.reconcilePinnedBotsFromSettings(s: SettingsData) {
    if (pinnedSyncJob != null || pendingPinnedSync != null) return
    val migratedKey = "pebble.pinnedMigrated"
    val ts = s.pinnedBotsUpdatedAt
    if (!ts.isNullOrEmpty()) {
        if (!isEphemeralSession) {
            prefs.edit().putBoolean(migratedKey, true).apply()
        }
        val serverPinned = s.pinnedBots ?: emptyList()
        if (botListLayout.pinnedIds != serverPinned) {
            applyLocalBotListLayout(botListLayout.copy(pinnedIds = serverPinned))
        }
        return
    }
    if (isEphemeralSession || bots.isEmpty()) return
    if (prefs.getBoolean(migratedKey, false)) return
    prefs.edit().putBoolean(migratedKey, true).apply()
    val validSet = bots.mapTo(HashSet(bots.size)) { it.id }
    val seed = botListLayout.pinnedIds.filter { it in validSet }
    if (seed.isNotEmpty()) {
        syncPinnedBotsToServer(seed)
    }
}

internal fun PebbleStore.syncPinnedBotsToServer(nextPinned: List<String>) {
    if (baseURL.isEmpty()) return
    pendingPinnedSync = nextPinned
    if (pinnedSyncJob != null) return
    val seq = connSeq
    val token = ++pinnedSyncRunToken
    pinnedSyncJob = scope.launch {
        try {
            while (true) {
                val batch = pendingPinnedSync ?: break
                pendingPinnedSync = null
                if (seq != connSeq || baseURL.isEmpty()) break
                val updated = runCatching {
                    api.call<SettingsData>(
                        "/api/settings",
                        method = "PATCH",
                        body = mapOf("pinnedBots" to batch),
                    )
                }.getOrNull()
                if (updated != null && seq == connSeq && pendingPinnedSync == null) {
                    settings = updated
                    updated.mesh?.let { meshStatus = it }
                    val serverPinned = updated.pinnedBots ?: batch
                    if (botListLayout.pinnedIds != serverPinned) {
                        applyLocalBotListLayout(botListLayout.copy(pinnedIds = serverPinned))
                    }
                }
            }
        } finally {
            if (pinnedSyncRunToken == token) {
                pinnedSyncJob = null
            }
        }
    }
}

internal suspend fun PebbleStore.loadSettingsImpl(fresh: Boolean = false): SettingsData {
    val s = api.call<SettingsData>(if (fresh) "/api/settings?fresh=1" else "/api/settings")
    applySettingsFromServer(s)
    return s
}

internal suspend fun PebbleStore.loadModelsImpl(harness: String, force: Boolean = false): List<String> {
    if (harness.isEmpty()) return emptyList()
    val cached = models[harness]
    if (!force && !cached.isNullOrEmpty()) return cached
    if (force) {
        modelLoadJobs.remove(harness)?.cancel()
    } else {
        modelLoadJobs[harness]?.let { return it.await() }
    }
    val job = scope.async {
        val resp = api.call<ModelsResp>("/api/models?harness=${encodeURIComponent(harness)}")
        val names = resp.modelNames
        if (!names.isNullOrEmpty()) {
            modelNames[harness] = names
        } else if (force) {
            modelNames.remove(harness)
        }
        resp.models.orEmpty()
    }
    modelLoadJobs[harness] = job
    return try {
        val list = job.await()
        if (list.isNotEmpty() || force || models[harness] == null) {
            models[harness] = list
        }
        models[harness].orEmpty()
    } finally {
        if (modelLoadJobs[harness] === job) {
            modelLoadJobs.remove(harness)
        }
    }
}

internal fun PebbleStore.resetModelsCacheImpl() {
    modelLoadJobs.values.forEach { it.cancel() }
    modelLoadJobs.clear()
    models.clear()
    modelNames.clear()
    modelsGeneration += 1
}

internal suspend fun PebbleStore.saveModelsSettingsImpl(
    changed: Boolean,
    defaultHarness: String? = null,
    defaultPermissionMode: String? = null,
    defaultModel: String? = null,
    defaultModelsPatch: Map<String, String>? = null,
    sessionContext: Map<String, Any?>? = null,
    backgroundModel: Map<String, Any?>? = null,
    botUpdates: List<Triple<String, String, String>>,
) {
    var needsSettingsReload = false
    if (changed) {
        val body = mutableMapOf<String, Any?>()
        if (defaultModel != null) {
            body["defaultModel"] = defaultModel
        }
        if (!defaultHarness.isNullOrEmpty()) {
            body["defaultHarness"] = defaultHarness
        }
        if (!defaultModelsPatch.isNullOrEmpty()) {
            body["defaultModelsPatch"] = defaultModelsPatch
        }
        if (!defaultPermissionMode.isNullOrEmpty()) {
            val normalized = normalizePermissionMode(defaultPermissionMode)
            body["defaultPermissionMode"] = normalized.ifEmpty { defaultPermissionMode }
        }
        if (sessionContext != null) {
            body["sessionContext"] = sessionContext
        }
        if (backgroundModel != null) {
            body["backgroundModel"] = backgroundModel
        }
        if (body.isNotEmpty()) {
            val updated: SettingsData = api.call("/api/settings", method = "PUT", body = body)
            if (updated.harnesses != null || updated.defaultHarness != null || updated.defaultModel != null || updated.defaultPermissionMode != null || updated.backgroundModel != null) {
                settings = updated
            } else {
                needsSettingsReload = true
            }
        }
    }
    for ((bid, h, m) in botUpdates) {
        updateBot(bid, mapOf("harness" to h, "model" to m))
    }
    if (needsSettingsReload) {
        loadSettings()
    }
    if (botUpdates.isNotEmpty() || defaultModel != null || !defaultModelsPatch.isNullOrEmpty()) {
        refreshBots()
    }
}

internal suspend fun PebbleStore.saveSessionContextImpl(
    autoRotate: Boolean,
    warmBloatRotate: Boolean = false,
    recentMessages: Int,
    minRotateTokens: Int,
    seedMaxChars: Int,
    fallbackTtlSec: Int,
    showContextStats: Boolean = false,
    contextWindowTokens: Int = 0,
    autoCompact: Boolean = false,
    autoCompactThresholdPct: Int = DEFAULT_AUTO_COMPACT_THRESHOLD_PCT,
    autoCompactHarnesses: List<String> = listOf("agy"),
) {
    val normalizedWindow = if (contextWindowTokens <= 0) {
        0
    } else {
        contextWindowTokens.coerceIn(MIN_CONTEXT_WINDOW_TOKENS, MAX_CONTEXT_WINDOW_TOKENS)
    }
    settings = api.call(
        "/api/settings",
        method = "PUT",
        body = mapOf(
            "sessionContext" to mapOf(
                "autoRotate" to autoRotate,
                "warmBloatRotate" to warmBloatRotate,
                "recentMessages" to recentMessages.coerceIn(0, 100),
                "minRotateTokens" to minRotateTokens.coerceAtLeast(0),
                "seedMaxChars" to seedMaxChars.coerceAtLeast(0),
                "fallbackTtlSec" to fallbackTtlSec.coerceAtLeast(0),
                "showContextStats" to showContextStats,
                "contextWindowTokens" to normalizedWindow,
                "autoCompact" to autoCompact,
                "autoCompactThresholdPct" to autoCompactThresholdPct.coerceIn(MIN_AUTO_COMPACT_THRESHOLD_PCT, MAX_AUTO_COMPACT_THRESHOLD_PCT),
                "autoCompactHarnesses" to autoCompactHarnesses,
            ),
        ),
    )
}

internal suspend fun PebbleStore.setDefaultRunningSendModeImpl(mode: String) {
    val norm = if (mode == "queue") "queue" else "steer"
    settings = api.call(
        "/api/settings",
        method = "PATCH",
        body = mapOf("defaultRunningSendMode" to norm),
    )
}

internal suspend fun PebbleStore.setPrimaryBotImpl(botId: String) {
    val trimmed = botId.trim()
    if (trimmed.isEmpty()) return
    settings = api.call(
        "/api/settings",
        method = "PATCH",
        body = mapOf("primaryBotId" to trimmed),
    )
    runCatching { refreshBots() }
}

internal suspend fun PebbleStore.loadContextStatsImpl(
    botId: String? = null,
    days: Int = 30,
    limit: Int = 20,
): ContextStatsSummary {
    val params = mutableListOf(
        "days=${days.coerceAtLeast(1)}",
        "limit=${limit.coerceAtLeast(1)}",
    )
    botId?.trim()?.takeIf { it.isNotEmpty() }?.let {
        params.add("botId=${encodeURIComponent(it)}")
    }
    val resp = api.call<ContextStatsSummary>("/api/context-stats?${params.joinToString("&")}")
    if (botId.isNullOrBlank()) {
        contextStats = resp
    }
    return resp
}

internal fun PebbleStore.upsertCacheProbeJob(job: CacheProbeJob) {
    lastCacheProbeEvent = job
    val list = activeCacheProbes.toMutableList()
    val idx = list.indexOfFirst { it.profileKey == job.profileKey }
    if (job.isTerminal) {
        if (idx >= 0) list.removeAt(idx)
    } else if (idx >= 0) {
        list[idx] = job
    } else {
        list.add(0, job)
    }
    activeCacheProbes = list
}

internal suspend fun PebbleStore.loadCacheWindowsImpl(): CacheWindowsResponse {
    val resp = api.call<CacheWindowsResponse>("/api/cache-windows")
    cacheWindowProfiles = resp.profiles
    activeCacheProbes = resp.activeProbes.filterNot { it.isTerminal }
    return resp
}

internal suspend fun PebbleStore.startCacheProbeImpl(
    harness: String,
    model: String,
    provider: String? = null,
    botId: String? = null,
): CacheProbeJob {
    val body = mutableMapOf<String, Any?>(
        "harness" to harness.trim(),
        "model" to model.trim(),
    )
    provider?.trim()?.takeIf { it.isNotEmpty() }?.let { body["provider"] = it }
    botId?.trim()?.takeIf { it.isNotEmpty() }?.let { body["botId"] = it }
    val job = api.call<CacheProbeJob>("/api/cache-windows/probe", method = "POST", body = body)
    upsertCacheProbeJob(job)
    return job
}

internal suspend fun PebbleStore.cancelCacheProbeImpl(profileKey: String): Boolean {
    val resp = api.call<CacheProbeCancelResp>(
        "/api/cache-windows/probe/cancel",
        method = "POST",
        body = mapOf("profileKey" to profileKey),
    )
    activeCacheProbes = activeCacheProbes.filterNot { it.profileKey == profileKey }
    return resp.cancelled
}

internal suspend fun PebbleStore.deleteCacheProfileImpl(profileKey: String): Boolean {
    val resp = api.call<CacheProfileDeleteResp>(
        "/api/cache-windows/profile/delete",
        method = "POST",
        body = mapOf("profileKey" to profileKey),
    )
    cacheWindowProfiles = cacheWindowProfiles.filterNot { it.profileKey == profileKey }
    return resp.deleted
}

internal suspend fun PebbleStore.saveSharedUserMdImpl(content: String) {
    settings = api.call("/api/settings", method = "PUT", body = mapOf("sharedUserMd" to content))
}

internal suspend fun PebbleStore.loadPeerHarnessesImpl(
    peerId: String? = null,
    fresh: Boolean = false,
): PeerHarnessesResponse {
    val parts = buildList {
        if (!peerId.isNullOrBlank()) add("peerId=${encodeURIComponent(peerId)}")
        if (fresh) add("fresh=1")
    }
    val q = if (parts.isEmpty()) "" else "?" + parts.joinToString("&")
    return api.call("/api/harnesses$q")
}

internal suspend fun PebbleStore.startHarnessInstallImpl(
    harness: String,
    peerId: String? = null,
): SetupTaskStatus {
    val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""
    return api.call("/api/harnesses/${encodeURIComponent(harness)}/install$q", method = "POST", body = emptyMap())
}

internal suspend fun PebbleStore.getHarnessInstallStatusImpl(
    harness: String,
    peerId: String? = null,
): SetupTaskStatus {
    val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""
    return api.call("/api/harnesses/${encodeURIComponent(harness)}/install$q")
}

internal suspend fun PebbleStore.startHarnessInstallAllImpl(harness: String): BatchHarnessInstallStatus =
    api.call("/api/harnesses/${encodeURIComponent(harness)}/install-all", method = "POST", body = emptyMap())

internal suspend fun PebbleStore.getHarnessInstallAllStatusImpl(harness: String): BatchHarnessInstallStatus =
    api.call("/api/harnesses/${encodeURIComponent(harness)}/install-all")

internal suspend fun PebbleStore.startHarnessLoginImpl(
    harness: String,
    peerId: String? = null,
): SetupTaskStatus {
    val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""
    return api.call("/api/harnesses/${encodeURIComponent(harness)}/login$q", method = "POST", body = emptyMap())
}

internal suspend fun PebbleStore.getHarnessLoginStatusImpl(
    harness: String,
    peerId: String? = null,
): SetupTaskStatus {
    val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""
    return api.call("/api/harnesses/${encodeURIComponent(harness)}/login$q")
}

internal suspend fun PebbleStore.setDesktopWorkerImpl(harness: String, model: String) {
    settings = api.call(
        "/api/settings",
        method = "PUT",
        body = mapOf(
            "desktopHarness" to harness.trim(),
            "desktopModel" to model.trim(),
        ),
    )
}

internal suspend fun PebbleStore.testBackgroundModelImpl(body: Map<String, Any?>): BackgroundModelTestResp =
    api.call("/api/settings/background-model/test", method = "POST", body = body)

internal suspend fun PebbleStore.updateDesktopSharingImpl(
    allowPeerView: Boolean? = null,
    allowPeerControl: Boolean? = null,
): SettingsData {
    val updated = api.updateDesktopSharing(allowPeerView, allowPeerControl)
    settings = updated
    updated.mesh?.let { meshStatus = it }
    runCatching { refreshDesktopTargets() }
    return updated
}

internal suspend fun PebbleStore.updateLocalNodePriorityImpl(
    priorityTier: String,
    priorityWeight: Int? = null,
): SettingsData {
    val updated = api.updateLocalNodePriority(priorityTier, priorityWeight)
    settings = updated
    updated.mesh?.let { meshStatus = it }
    runCatching { fetchClusterStatus() }
    return updated
}

internal suspend fun PebbleStore.refreshNodesImpl() {
    if (baseURL.isEmpty()) return
    nodes = api.call<NodesResp>("/api/nodes").nodes.orEmpty()
}

internal suspend fun PebbleStore.updateNodePriorityImpl(
    nodeId: String,
    priorityTier: String,
    priorityWeight: Int? = null,
): NodeInfo? {
    if (baseURL.isEmpty()) return null
    val updated = api.patchNodePriority(nodeId, priorityTier, priorityWeight)
    val list = nodes.toMutableList()
    val idx = list.indexOfFirst { it.id == nodeId || it.id == updated.id }
    if (idx >= 0) {
        list[idx] = updated
        nodes = list
    } else if (nodeId.equals("local", ignoreCase = true) || nodeId == effectiveSelfHostId) {
        runCatching { loadSettings() }
    }
    runCatching { fetchClusterStatus() }
    return if (idx >= 0) updated else null
}

internal fun isSemVerNewerImpl(candidate: String, current: String): Boolean {
    fun parse(raw: String): Triple<IntArray, List<String>, Boolean>? {
        var s = raw.trim()
        if (s.startsWith("v", ignoreCase = true)) s = s.substring(1)
        if (s.isEmpty()) return null
        val plusIdx = s.indexOf('+')
        if (plusIdx >= 0) s = s.substring(0, plusIdx)
        val dashIdx = s.indexOf('-')
        val core: String
        val pre: List<String>
        if (dashIdx >= 0) {
            core = s.substring(0, dashIdx)
            val p = s.substring(dashIdx + 1)
            if (p.isEmpty()) return null
            pre = p.split('.')
            if (pre.any { it.isEmpty() }) return null
        } else {
            core = s
            pre = emptyList()
        }
        val nums = core.split('.')
        if (nums.size != 3) return null
        val maj = nums[0].toIntOrNull() ?: return null
        val min = nums[1].toIntOrNull() ?: return null
        val pat = nums[2].toIntOrNull() ?: return null
        if (maj < 0 || min < 0 || pat < 0) return null
        return Triple(intArrayOf(maj, min, pat), pre, true)
    }
    val a = parse(candidate) ?: return false
    val b = parse(current) ?: return false
    for (i in 0..2) {
        if (a.first[i] != b.first[i]) return a.first[i] > b.first[i]
    }
    val ap = a.second
    val bp = b.second
    if (ap.isEmpty() && bp.isEmpty()) return false
    if (ap.isEmpty() != bp.isEmpty()) return ap.isEmpty()
    val limit = minOf(ap.size, bp.size)
    for (i in 0 until limit) {
        val ai = ap[i]
        val bi = bp[i]
        if (ai == bi) continue
        val an = ai.toIntOrNull()
        val bn = bi.toIntOrNull()
        return when {
            an != null && bn != null -> an > bn
            an != null -> false
            bn != null -> true
            else -> ai > bi
        }
    }
    return ap.size > bp.size
}

internal suspend fun PebbleStore.refreshUpdateStatusImpl() {
    if (baseURL.isEmpty() || !supports("update.check")) return
    try {
        updateStatus = api.call<UpdateStatus>("/api/update")
    } catch (err: HubException) {
        if (err.isUnsupportedCapability) markUnsupported("update.check")
    } catch (_: Throwable) {}
}

internal suspend fun PebbleStore.checkForUpdatesImpl() {
    if (baseURL.isEmpty()) return
    updateChecking = true
    try {
        updateStatus = api.call<UpdateStatus>("/api/update/check", method = "POST", body = emptyMap<String, Any?>())
    } catch (err: HubException) {
        if (err.isUnsupportedCapability) markUnsupported("update.check")
    } catch (_: Throwable) {
    } finally {
        updateChecking = false
    }
}

internal suspend fun PebbleStore.saveUpdateConfigImpl(
    autoCheck: Boolean? = null,
    autoFollowPeers: Boolean? = null,
    interval: String? = null,
    channel: String? = null,
) {
    if (baseURL.isEmpty()) return
    val body = mutableMapOf<String, Any?>()
    if (autoCheck != null) body["autoCheck"] = autoCheck
    if (autoFollowPeers != null) body["autoFollowPeers"] = autoFollowPeers
    if (interval != null) body["interval"] = interval
    if (channel != null) body["channel"] = channel
    if (body.isEmpty()) return
    try {
        updateStatus = api.call<UpdateStatus>("/api/update/config", method = "PATCH", body = body)
    } catch (err: HubException) {
        if (err.isUnsupportedCapability) markUnsupported("update.check")
    } catch (_: Throwable) {}
}

internal suspend fun PebbleStore.applyUpdateImpl(fromPeer: String? = null) {
    if (baseURL.isEmpty()) return
    val body = mutableMapOf<String, Any?>()
    if (!fromPeer.isNullOrBlank()) body["fromPeer"] = fromPeer
    try {
        updateStatus = api.call<UpdateStatus>("/api/update/apply", method = "POST", body = body)
    } catch (err: HubException) {
        if (err.code != "self_update_unsupported" && err.isUnsupportedCapability) {
            markUnsupported("update.apply")
            return
        }
        val cur = updateStatus
        if (cur != null) {
            updateStatus = cur.copy(
                state = "error",
                error = err.message,
                errorCode = err.code.ifBlank { "apply_failed" },
            )
        }
    } catch (_: Throwable) {}
}

internal suspend fun PebbleStore.cancelUpdateImpl() {
    if (baseURL.isEmpty()) return
    try {
        updateStatus = api.call<UpdateStatus>("/api/update/cancel", method = "POST", body = emptyMap<String, Any?>())
    } catch (_: Throwable) {}
}
