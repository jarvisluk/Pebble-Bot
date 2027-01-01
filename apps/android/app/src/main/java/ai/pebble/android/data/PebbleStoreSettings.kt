package ai.pebble.android.data
import androidx.compose.runtime.Immutable
import kotlinx.coroutines.async; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.serialization.Serializable; import kotlinx.serialization.encodeToString; internal fun PebbleStore.applySettingsFromServer(s: SettingsData) { settings = s; localChatDetailPref?.let { local -> val serverAt = (s.resolvedUiMode?.globalUpdatedAt ?: s.uiMode?.updatedAt).orEmpty().trim(); if (ResolvedUIMode.isGlobalTimestampNewer(serverAt, local.baseGlobalUpdatedAt)) { clearLocalChatDetailImpl() } }; s.mesh?.let { meshStatus = it }; s.voicePrefs?.let { vp -> if (!isEphemeralSession) { val cur = ai.pebble.android.voice.VoiceSettingsStore.loadFromPrefs(prefs); var next = cur; vp.language?.trim()?.lowercase()?.takeIf { it.isNotEmpty() }?.let { raw -> next = next.copy(language = ai.pebble.android.voice.VoiceLanguage.fromStorage(raw)) }; vp.polishEnabled?.let { enabled -> next = next.copy(polishEnabled = enabled) }; vp.customVocabulary?.let { vocab -> val norm = ai.pebble.android.voice.parseCustomVocabularyTerms(vocab.joinToString("\n")); if (ai.pebble.android.voice.parseCustomVocabularyTerms(next.customVocabularyRaw) != norm) { next = next.copy(customVocabularyRaw = norm.joinToString("\n")) } }; if (next != cur) { ai.pebble.android.voice.VoiceSettingsStore.saveToPrefs(prefs, next) } } }; reconcilePinnedBotsFromSettings(s) }; internal fun PebbleStore.reconcilePinnedBotsFromSettings(s: SettingsData) { if (pinnedSyncJob != null || pendingPinnedSync != null) return; val migratedKey = "pebble.pinnedMigrated"; val ts = s.pinnedBotsUpdatedAt; if (!ts.isNullOrEmpty()) { if (!isEphemeralSession) { prefs.edit().putBoolean(migratedKey, true).apply() }; val serverPinned = s.pinnedBots ?: emptyList(); if (botListLayout.pinnedIds != serverPinned) { applyLocalBotListLayout(botListLayout.copy(pinnedIds = serverPinned)) }; return }; if (isEphemeralSession || bots.isEmpty()) return; if (prefs.getBoolean(migratedKey, false)) return; prefs.edit().putBoolean(migratedKey, true).apply(); val validSet = bots.mapTo(HashSet(bots.size)) { it.id }; val seed = botListLayout.pinnedIds.filter { it in validSet }; if (seed.isNotEmpty()) { syncPinnedBotsToServer(seed) } }
internal fun PebbleStore.syncPinnedBotsToServer(nextPinned: List<String>) { if (baseURL.isEmpty()) return; pendingPinnedSync = nextPinned; if (pinnedSyncJob != null) return; val seq = connSeq; val token = ++pinnedSyncRunToken; pinnedSyncJob = scope.launch { try { while (true) { val batch = pendingPinnedSync ?: break; pendingPinnedSync = null; if (seq != connSeq || baseURL.isEmpty()) break; val updated = runCatching { api.call<SettingsData>("/api/settings", method = "PATCH", body = mapOf("pinnedBots" to batch)) }.getOrNull(); if (updated != null && seq == connSeq && pendingPinnedSync == null) { settings = updated; updated.mesh?.let { meshStatus = it }; val serverPinned = updated.pinnedBots ?: batch; if (botListLayout.pinnedIds != serverPinned) { applyLocalBotListLayout(botListLayout.copy(pinnedIds = serverPinned)) } } } } finally { if (pinnedSyncRunToken == token) { pinnedSyncJob = null } } } }; internal suspend fun PebbleStore.loadSettingsImpl(fresh: Boolean = false): SettingsData { val s = api.call<SettingsData>(if (fresh) "/api/settings?fresh=1" else "/api/settings"); applySettingsFromServer(s); return s }
internal suspend fun PebbleStore.loadModelsImpl(harness: String, force: Boolean = false): List<String> { if (harness.isEmpty()) return emptyList(); val cached = models[harness]; if (!force && !cached.isNullOrEmpty()) return cached; if (force) { modelLoadJobs.remove(harness)?.cancel() } else { modelLoadJobs[harness]?.let { return it.await() } }; val job = scope.async { val resp = api.call<ModelsResp>("/api/models?harness=${encodeURIComponent(harness)}"); val names = resp.modelNames; if (!names.isNullOrEmpty()) { modelNames[harness] = names } else if (force) { modelNames.remove(harness) }; resp.models.orEmpty() }; modelLoadJobs[harness] = job; return try { val list = job.await(); if (list.isNotEmpty() || force || models[harness] == null) { models[harness] = list }; models[harness].orEmpty() } finally { if (modelLoadJobs[harness] === job) { modelLoadJobs.remove(harness) } } }; internal fun PebbleStore.resetModelsCacheImpl() { modelLoadJobs.values.forEach { it.cancel() }; modelLoadJobs.clear(); models.clear(); modelNames.clear(); modelsGeneration += 1 }
data class BotModelUpdatePatch(val botId: String, val harness: String, val model: String, val subagentHarness: String, val subagentModel: String)
internal suspend fun PebbleStore.saveModelsSettingsImpl(changed: Boolean, defaultHarness: String? = null, defaultPermissionMode: String? = null, coordinatorCanApprove: Boolean? = null, defaultModel: String? = null, defaultModelsPatch: Map<String, String>? = null, subagentHarness: String? = null, subagentModel: String? = null, sessionContext: Map<String, Any?>? = null, backgroundModel: Map<String, Any?>? = null, botUpdates: List<BotModelUpdatePatch>) {
    var needsSettingsReload = false; if (changed) { val body = mutableMapOf<String, Any?>(); if (defaultModel != null) { body["defaultModel"] = defaultModel }; if (!defaultHarness.isNullOrEmpty()) { body["defaultHarness"] = defaultHarness }; if (!defaultModelsPatch.isNullOrEmpty()) { body["defaultModelsPatch"] = defaultModelsPatch }; if (!defaultPermissionMode.isNullOrEmpty()) { val normalized = normalizePermissionMode(defaultPermissionMode); body["defaultPermissionMode"] = normalized.ifEmpty { defaultPermissionMode } }; if (coordinatorCanApprove != null) { body["coordinatorCanApprove"] = coordinatorCanApprove }; if (subagentHarness != null) { body["subagentHarness"] = subagentHarness }; if (subagentModel != null) { body["subagentModel"] = subagentModel }; if (sessionContext != null) { body["sessionContext"] = sessionContext }; if (backgroundModel != null) { body["backgroundModel"] = backgroundModel }; if (body.isNotEmpty()) { val updated: SettingsData = api.call("/api/settings", method = "PUT", body = body); if (updated.harnesses != null || updated.defaultHarness != null || updated.defaultModel != null || updated.defaultPermissionMode != null || updated.coordinatorCanApprove != null || updated.backgroundModel != null) { settings = updated } else { needsSettingsReload = true }; if (backgroundModel != null) { composerPredTrigger.clearTriggeredForReevaluation() } } }; for (u in botUpdates) { updateBot(u.botId, mapOf("harness" to u.harness, "model" to u.model, "subagentHarness" to u.subagentHarness, "subagentModel" to u.subagentModel)) }; if (needsSettingsReload) { loadSettings() }; if (botUpdates.isNotEmpty() || !defaultHarness.isNullOrEmpty() || defaultModel != null || !defaultModelsPatch.isNullOrEmpty() || !defaultPermissionMode.isNullOrEmpty() || coordinatorCanApprove != null) { refreshBots() }
}
internal suspend fun PebbleStore.saveSessionContextImpl(autoRotate: Boolean, recentMessages: Int, minRotateTokens: Int, seedMaxChars: Int, fallbackTtlSec: Int, showContextStats: Boolean = false, contextWindowTokens: Int = 0, autoCompactThresholdPct: Int = DEFAULT_AUTO_COMPACT_THRESHOLD_PCT) {
    val normalizedWindow = if (contextWindowTokens <= 0) { 0 } else { contextWindowTokens.coerceIn(MIN_CONTEXT_WINDOW_TOKENS, MAX_CONTEXT_WINDOW_TOKENS) }; settings = api.call("/api/settings", method = "PUT", body = mapOf("sessionContext" to mapOf("autoRotate" to autoRotate, "recentMessages" to recentMessages.coerceIn(0, 100), "minRotateTokens" to minRotateTokens.coerceAtLeast(0), "seedMaxChars" to seedMaxChars.coerceAtLeast(0), "fallbackTtlSec" to fallbackTtlSec.coerceAtLeast(0), "showContextStats" to showContextStats, "contextWindowTokens" to normalizedWindow, "autoCompactThresholdPct" to autoCompactThresholdPct.coerceIn(MIN_AUTO_COMPACT_THRESHOLD_PCT, MAX_AUTO_COMPACT_THRESHOLD_PCT))))
}
internal suspend fun PebbleStore.saveSessionContextPatchImpl(patch: Map<String, Any?>) {
    if (patch.isEmpty()) return
    applySettingsFromServer(api.call("/api/settings", method = "PUT", body = mapOf("sessionContext" to patch)))
}
internal val COMMON_IANA_TIMEZONES = listOf(
    "Asia/Shanghai",
    "Asia/Taipei",
    "Asia/Tokyo",
    "Asia/Seoul",
    "Asia/Singapore",
    "America/Los_Angeles",
    "America/New_York",
    "Europe/London",
    "Europe/Berlin",
    "UTC",
)

internal fun travelTimezonePairKey(from: String, to: String): String = "${from.trim()}->${to.trim()}"

internal fun travelTimezoneChange(
    defaultTimezone: String?,
    detectedTimezone: String?,
    dismissedPairs: Set<String> = emptySet(),
): Pair<String, String>? {
    val from = defaultTimezone?.trim().orEmpty()
    val to = detectedTimezone?.trim().orEmpty()
    if (from.isEmpty() || to.isEmpty() || from == to) return null
    if (travelTimezonePairKey(from, to) in dismissedPairs) return null
    return from to to
}

internal data class RoutineTimezoneImpact(val inheritCount: Int = 0, val pinnedFromCount: Int = 0)

internal fun computeRoutineTimezoneImpact(
    summary: RoutineTimezoneSummary?,
    from: String,
    to: String,
    deviceOffsetSec: Int,
): RoutineTimezoneImpact {
    if (summary == null) return RoutineTimezoneImpact()
    val inheritCount = summary.inheritCount.coerceAtLeast(0)
    val fromTrim = from.trim()
    val toTrim = to.trim()
    val fromOffset = summary.defaultTimezoneOffsetSec
    var pinnedFromCount = 0
    for (entry in summary.pinned) {
        val tz = entry.timezone.trim()
        if (tz.isEmpty() || entry.count <= 0) continue
        if (tz == fromTrim) {
            pinnedFromCount += entry.count
            continue
        }
        if (tz == toTrim) continue
        if (fromOffset != deviceOffsetSec && entry.utcOffsetSec == fromOffset) {
            pinnedFromCount += entry.count
        }
    }
    return RoutineTimezoneImpact(inheritCount = inheritCount, pinnedFromCount = pinnedFromCount)
}

internal suspend fun PebbleStore.setDefaultTimezoneImpl(
    tz: String,
    migrateFrom: String? = null,
    syncPinnedRoutines: String? = null,
): SettingsData {
    timezoneSwitching = true
    try {
        val body = mutableMapOf<String, Any?>("defaultTimezone" to tz.trim())
        val syncMode = syncPinnedRoutines?.trim().orEmpty()
        if (syncMode.isNotEmpty() && syncMode != "none") {
            body["syncPinnedRoutines"] = syncMode
            val from = migrateFrom?.trim().orEmpty()
            if (from.isNotEmpty()) {
                body["migrateFromTimezone"] = from
            }
        }
        val updated: SettingsData = api.call("/api/settings", method = "PUT", body = body)
        applySettingsFromServer(updated)
        if (syncMode.isNotEmpty() && syncMode != "none") {
            runCatching { fetchAllRoutines() }
        }
        return updated
    } finally {
        timezoneSwitching = false
    }
}

@kotlinx.serialization.Serializable
private data class ComposerPredictionClearResp(val ok: Boolean = false, val botId: String = "", val epoch: Long = 0L)

internal fun PebbleStore.dismissComposerPredictionImpl(botId: String) {
    val trimmed = botId.trim()
    if (trimmed.isEmpty()) return
    val curBot = botById(trimmed)
    val latestVisible = resolveLatestVisibleMessageForPrediction(msgs[trimmed], curBot?.lastMessage)
    composerPredTrigger.recordDismissed(
        botId = trimmed,
        prediction = curBot?.composerPrediction,
        bot = curBot,
        latestVisibleMessage = latestVisible,
    )
    bots = optimisticClearComposerPrediction(bots, trimmed, composerPredEpochs)
    scope.launch {
        runCatching {
            val resp = api.call<ComposerPredictionClearResp>(
                "/api/bots/${encodeURIComponent(trimmed)}/composer-prediction/clear",
                method = "POST",
            )
            if (resp.epoch > 0L) {
                recordComposerPredictionEpoch(trimmed, resp.epoch, composerPredEpochs)
            }
        }
    }
}

internal fun PebbleStore.onComposerPredictionChatDisposedImpl(owner: Any, botId: String) {
    composerPredTrigger.onChatDisposed(owner = owner, botId = botId)
}

internal fun PebbleStore.evaluateComposerPredictionTriggerImpl(
    owner: Any,
    botId: String,
    isChatVisible: Boolean,
    bot: BotStatus?,
    draftEmpty: Boolean,
    attachmentCount: Int,
    pendingForward: Boolean,
    running: Boolean,
    queuedCount: Int,
    voiceActive: Boolean,
    latestVisibleMessage: ChatMessage?,
) {
    val cleanBotId = botId.trim()
    val triggerSupported = CAP_COMPOSER_PREDICTION_TRIGGER !in unsupportedCaps
    val isActive = isChatVisible && inForeground && activeChat == cleanBotId
    val pendingInteraction = hasPendingComposerPredictionInteraction(
        botId = cleanBotId,
        sessionId = resolveComposerPredictionSessionId(bot, latestVisibleMessage),
        messages = msgs[cleanBotId],
        latestVisibleMessage = latestVisibleMessage,
        approvals = approvals,
        questions = questions,
        secrets = secrets,
        takeovers = takeovers,
    )
    val candidate = if (triggerSupported && baseURL.isNotEmpty()) {
        resolveComposerPredictionTriggerCandidate(
            isConnected = isConnected,
            isChatVisible = isChatVisible,
            inForeground = inForeground,
            settings = settings,
            bot = bot,
            draftEmpty = draftEmpty,
            attachmentCount = attachmentCount,
            pendingForward = pendingForward,
            running = running,
            queuedCount = queuedCount,
            voiceActive = voiceActive,
            latestVisibleMessage = latestVisibleMessage,
            hasPendingInteraction = pendingInteraction,
        )
    } else {
        null
    }
    val seqAtStart = connSeq
    composerPredTrigger.observeAndSchedule(
        owner = owner,
        botId = cleanBotId,
        isActive = isActive,
        draftEmpty = draftEmpty,
        candidate = candidate,
        scope = scope,
        canStillTrigger = { key ->
            seqAtStart == connSeq &&
                isConnected &&
                baseURL.isNotEmpty() &&
                inForeground &&
                activeChat == key.botId &&
                CAP_COMPOSER_PREDICTION_TRIGGER !in unsupportedCaps &&
                settings != null &&
                settings?.composerPredictionsEnabled != false &&
                getChatDraft(botDraftKey(key.botId)).isEmpty() &&
                getChatDraftAttachments(botDraftKey(key.botId)).isEmpty() &&
                getChatDraftPendingForward(botDraftKey(key.botId)) == null &&
                botById(key.botId)?.let { curBot ->
                    val curLatest = resolveLatestVisibleMessageForPrediction(msgs[key.botId], curBot.lastMessage)
                    !curBot.isBusy &&
                        !curBot.compacting &&
                        (curBot.queued ?: 0) <= 0 &&
                        !hasMatchingComposerPrediction(curBot, key) &&
                        !hasPendingComposerPredictionInteraction(
                            botId = key.botId,
                            sessionId = resolveComposerPredictionSessionId(curBot, curLatest),
                            messages = msgs[key.botId],
                            latestVisibleMessage = curLatest,
                            approvals = approvals,
                            questions = questions,
                            secrets = secrets,
                            takeovers = takeovers,
                        )
                } == true
        },
        executeTrigger = { key ->
            try {
                api.triggerComposerPrediction(
                    botId = key.botId,
                    sessionId = key.sessionId.ifEmpty { null },
                )
            } catch (ce: kotlinx.coroutines.CancellationException) {
                throw ce
            } catch (e: HubException) {
                if (seqAtStart == connSeq && e.isUnsupportedCapability) {
                    markUnsupported(CAP_COMPOSER_PREDICTION_TRIGGER)
                }
                null
            } catch (_: Throwable) {
                null
            }
        },
        onResponse = { key, resp ->
            if (seqAtStart != connSeq) return@observeAndSchedule
            val pred = resp.prediction ?: return@observeAndSchedule
            if (pred.text.trim().isEmpty()) return@observeAndSchedule
            val curBot = botById(key.botId) ?: return@observeAndSchedule
            val curLatest = resolveLatestVisibleMessageForPrediction(msgs[key.botId], curBot.lastMessage)
            val stillMatches = curLatest == null || (curLatest.role == "assistant" && curLatest.id == key.messageId)
            if (!stillMatches) return@observeAndSchedule
            val normalizedPred = if (pred.botId.isBlank()) pred.copy(botId = key.botId) else pred
            val nextBots = applyComposerPredictionEvent(bots, normalizedPred, composerPredEpochs)
            if (nextBots !== bots) {
                bots = nextBots
            }
        },
    )
}

internal suspend fun PebbleStore.setDefaultRunningSendModeImpl(mode: String) { val norm = if (mode == "queue") "queue" else "steer"; settings = api.call("/api/settings", method = "PATCH", body = mapOf("defaultRunningSendMode" to norm)) }; internal suspend fun PebbleStore.setStrictHarnessIsolationImpl(enabled: Boolean) { settings = api.call("/api/settings", method = "PATCH", body = mapOf("strictHarnessIsolation" to enabled)) }; internal suspend fun PebbleStore.setComposerPredictionsEnabledImpl(enabled: Boolean) { settings = api.call("/api/settings", method = "PATCH", body = mapOf("composerPredictionsEnabled" to enabled)); composerPredTrigger.clearTriggeredForReevaluation(); if (!enabled && bots.any { it.composerPrediction != null }) { bots = bots.map { if (it.composerPrediction != null) it.copy(composerPrediction = null) else it } } }; internal suspend fun PebbleStore.setPrimaryBotImpl(botId: String) { val trimmed = botId.trim(); if (trimmed.isEmpty()) return; settings = api.call("/api/settings", method = "PATCH", body = mapOf("primaryBotId" to trimmed)); runCatching { refreshBots() } }; internal suspend fun PebbleStore.loadContextStatsImpl(botId: String? = null, days: Int = 30, limit: Int = 20): ContextStatsSummary { val params = mutableListOf("days=${days.coerceAtLeast(1)}", "limit=${limit.coerceAtLeast(1)}"); botId?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("botId=${encodeURIComponent(it)}") }; val resp = api.call<ContextStatsSummary>("/api/context-stats?${params.joinToString("&")}"); if (botId.isNullOrBlank()) { contextStats = resp }; return resp }
internal suspend fun PebbleStore.loadContextStatusImpl(botId: String): ContextStatusResponse { return api.call("/api/bots/${encodeURIComponent(botId.trim())}/context-status") }
internal suspend fun PebbleStore.loadCompactionBlocksImpl(botId: String, activeOnly: Boolean = true, limit: Int = 20): CompactionBlocksResponse { val params = listOf("activeOnly=$activeOnly", "limit=${limit.coerceAtLeast(1)}"); return api.call("/api/bots/${encodeURIComponent(botId.trim())}/compaction-blocks?${params.joinToString("&")}") }
internal suspend fun PebbleStore.loadContextReceiptsImpl(botId: String, limit: Int = 20): ContextReceiptsResponse { val clamped = limit.coerceIn(1, 50); return api.call("/api/bots/${encodeURIComponent(botId.trim())}/context-receipts?limit=$clamped") }
internal suspend fun PebbleStore.loadTaskContextReceiptImpl(taskId: String): ContextReceipt? { return api.call<ContextReceipt?>("/api/tasks/${encodeURIComponent(taskId.trim())}/context-receipt") }; internal fun PebbleStore.upsertCacheProbeJob(job: CacheProbeJob) { lastCacheProbeEvent = job; val list = activeCacheProbes.toMutableList(); val idx = list.indexOfFirst { it.profileKey == job.profileKey }; if (job.isTerminal) { if (idx >= 0) list.removeAt(idx) } else if (idx >= 0) { list[idx] = job } else { list.add(0, job) }; activeCacheProbes = list }
internal suspend fun PebbleStore.loadCacheWindowsImpl(): CacheWindowsResponse { val resp = api.call<CacheWindowsResponse>("/api/cache-windows"); cacheWindowProfiles = resp.profiles; activeCacheProbes = resp.activeProbes.filterNot { it.isTerminal }; return resp }; internal suspend fun PebbleStore.startCacheProbeImpl(harness: String, model: String, provider: String? = null, botId: String? = null): CacheProbeJob { val body = mutableMapOf<String, Any?>("harness" to harness.trim(), "model" to model.trim()); provider?.trim()?.takeIf { it.isNotEmpty() }?.let { body["provider"] = it }; botId?.trim()?.takeIf { it.isNotEmpty() }?.let { body["botId"] = it }; val job = api.call<CacheProbeJob>("/api/cache-windows/probe", method = "POST", body = body); upsertCacheProbeJob(job); return job }; internal suspend fun PebbleStore.cancelCacheProbeImpl(profileKey: String): Boolean { val resp = api.call<CacheProbeCancelResp>("/api/cache-windows/probe/cancel", method = "POST", body = mapOf("profileKey" to profileKey)); activeCacheProbes = activeCacheProbes.filterNot { it.profileKey == profileKey }; return resp.cancelled }; internal suspend fun PebbleStore.deleteCacheProfileImpl(profileKey: String): Boolean { val resp = api.call<CacheProfileDeleteResp>("/api/cache-windows/profile/delete", method = "POST", body = mapOf("profileKey" to profileKey)); cacheWindowProfiles = cacheWindowProfiles.filterNot { it.profileKey == profileKey }; return resp.deleted }
internal suspend fun PebbleStore.saveSharedUserMdImpl(content: String) { settings = api.call("/api/settings", method = "PUT", body = mapOf("sharedUserMd" to content)) }; internal suspend fun PebbleStore.loadPeerHarnessesImpl(peerId: String? = null, fresh: Boolean = false): PeerHarnessesResponse { val parts = buildList { if (!peerId.isNullOrBlank()) add("peerId=${encodeURIComponent(peerId)}"); if (fresh) add("fresh=1") }; val q = if (parts.isEmpty()) "" else "?" + parts.joinToString("&"); return api.call("/api/harnesses$q") }; internal suspend fun PebbleStore.startHarnessInstallImpl(harness: String, peerId: String? = null): SetupTaskStatus { val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""; return api.call("/api/harnesses/${encodeURIComponent(harness)}/install$q", method = "POST", body = emptyMap()) }; internal suspend fun PebbleStore.getHarnessInstallStatusImpl(harness: String, peerId: String? = null): SetupTaskStatus { val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""; return api.call("/api/harnesses/${encodeURIComponent(harness)}/install$q") }
internal suspend fun PebbleStore.startHarnessInstallAllImpl(harness: String): BatchHarnessInstallStatus = api.call("/api/harnesses/${encodeURIComponent(harness)}/install-all", method = "POST", body = emptyMap()); internal suspend fun PebbleStore.getHarnessInstallAllStatusImpl(harness: String): BatchHarnessInstallStatus = api.call("/api/harnesses/${encodeURIComponent(harness)}/install-all"); internal suspend fun PebbleStore.startHarnessLoginImpl(harness: String, peerId: String? = null): SetupTaskStatus { val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""; return api.call("/api/harnesses/${encodeURIComponent(harness)}/login$q", method = "POST", body = emptyMap()) }; internal suspend fun PebbleStore.getHarnessLoginStatusImpl(harness: String, peerId: String? = null): SetupTaskStatus { val q = if (!peerId.isNullOrBlank()) "?peerId=${encodeURIComponent(peerId)}" else ""; return api.call("/api/harnesses/${encodeURIComponent(harness)}/login$q") }; internal suspend fun PebbleStore.setDesktopWorkerImpl(harness: String, model: String) { settings = api.call("/api/settings", method = "PUT", body = mapOf("desktopHarness" to harness.trim(), "desktopModel" to model.trim())) }; internal suspend fun PebbleStore.setSubagentWorkerImpl(harness: String, model: String) { settings = api.call("/api/settings", method = "PUT", body = mapOf("subagentHarness" to harness.trim(), "subagentModel" to model.trim())) }; internal suspend fun PebbleStore.testBackgroundModelImpl(body: Map<String, Any?>): BackgroundModelTestResp = api.call("/api/settings/background-model/test", method = "POST", body = body)
internal suspend fun PebbleStore.updateDesktopSharingImpl(allowPeerView: Boolean? = null, allowPeerControl: Boolean? = null): SettingsData { val updated = api.updateDesktopSharing(allowPeerView, allowPeerControl); settings = updated; updated.mesh?.let { meshStatus = it }; runCatching { refreshDesktopTargets() }; return updated }; internal suspend fun PebbleStore.updateLocalNodePriorityImpl(priorityTier: String, priorityWeight: Int? = null): SettingsData { val updated = api.updateLocalNodePriority(priorityTier, priorityWeight); settings = updated; updated.mesh?.let { meshStatus = it }; runCatching { fetchClusterStatus() }; return updated }; internal suspend fun PebbleStore.refreshNodesImpl() { if (baseURL.isEmpty()) return; nodes = api.call<NodesResp>("/api/nodes").nodes.orEmpty() }; internal suspend fun PebbleStore.updateNodePriorityImpl(nodeId: String, priorityTier: String, priorityWeight: Int? = null): NodeInfo? { if (baseURL.isEmpty()) return null; val updated = api.patchNodePriority(nodeId, priorityTier, priorityWeight); val list = nodes.toMutableList(); val idx = list.indexOfFirst { it.id == nodeId || it.id == updated.id }; if (idx >= 0) { list[idx] = updated; nodes = list } else if (nodeId.equals("local", ignoreCase = true) || nodeId == effectiveSelfHostId) { runCatching { loadSettings() } }; runCatching { fetchClusterStatus() }; return if (idx >= 0) updated else null }
internal suspend fun PebbleStore.fetchNodeWorkspacesImpl(peerId: String? = null): NodeWorkspacesResponse =
    api.fetchNodeWorkspaces(peerId = peerId)
internal suspend fun PebbleStore.addNodeWorkspaceImpl(path: String, name: String? = null, peerId: String? = null): AddNodeWorkspaceResponse {
    val resp = api.addNodeWorkspace(path = path, name = name, peerId = peerId)
    runCatching { fetchClusterStatus() }
    return resp
}
internal suspend fun PebbleStore.removeNodeWorkspaceImpl(id: String, peerId: String? = null): RemoveNodeWorkspaceResponse {
    val resp = api.removeNodeWorkspace(id = id, peerId = peerId)
    runCatching { fetchClusterStatus() }
    return resp
}
internal suspend fun PebbleStore.updateNodeWorkspacePolicyImpl(
    restrictWorkspaces: Boolean,
    peerId: String? = null,
): NodeWorkspacesResponse {
    val resp = api.updateNodeWorkspacePolicy(restrictWorkspaces = restrictWorkspaces, peerId = peerId)
    runCatching { fetchClusterStatus() }
    return resp
}
private fun parseSemVerIntRange(s: String, start: Int, end: Int, allowNegative: Boolean): Long {
    if (start >= end) return Long.MIN_VALUE
    var i = start
    var neg = false
    val c0 = s[i]
    if (c0 == '-') {
        if (!allowNegative) return Long.MIN_VALUE
        neg = true
        i += 1
    } else if (c0 == '+') {
        i += 1
    }
    if (i >= end) return Long.MIN_VALUE
    var acc = 0L
    val limit = if (neg) 2147483648L else 2147483647L
    while (i < end) {
        val d = s[i] - '0'
        if (d !in 0..9) return Long.MIN_VALUE
        acc = acc * 10L + d
        if (acc > limit) return Long.MIN_VALUE
        i += 1
    }
    return if (neg) -acc else acc
}
private fun validateSemVerPreRange(s: String, start: Int, end: Int): Boolean {
    if (start >= end) return false
    var segStart = start
    var i = start
    while (i <= end) {
        if (i == end || s[i] == '.') {
            if (i == segStart) return false
            segStart = i + 1
        }
        i += 1
    }
    return true
}
private fun parseSemVerCoreAndPre(raw: String, out: IntArray): Boolean {
    var s = 0
    var e = raw.length
    while (s < e && raw[s].isWhitespace()) s += 1
    while (e > s && raw[e - 1].isWhitespace()) e -= 1
    if (s < e && (raw[s] == 'v' || raw[s] == 'V')) s += 1
    if (s >= e) return false
    for (k in s until e) {
        if (raw[k] == '+') {
            e = k
            break
        }
    }
    var dashIdx = -1
    for (k in s until e) {
        if (raw[k] == '-') {
            dashIdx = k
            break
        }
    }
    val coreEnd = if (dashIdx >= 0) dashIdx else e
    val preStart: Int
    val preEnd: Int
    if (dashIdx >= 0) {
        preStart = dashIdx + 1
        preEnd = e
        if (!validateSemVerPreRange(raw, preStart, preEnd)) return false
    } else {
        preStart = -1
        preEnd = -1
    }
    var d1 = -1
    var d2 = -1
    for (k in s until coreEnd) {
        if (raw[k] == '.') {
            if (d1 < 0) d1 = k
            else if (d2 < 0) d2 = k
            else return false
        }
    }
    if (d1 < 0 || d2 < 0) return false
    val maj = parseSemVerIntRange(raw, s, d1, allowNegative = false)
    val min = parseSemVerIntRange(raw, d1 + 1, d2, allowNegative = false)
    val pat = parseSemVerIntRange(raw, d2 + 1, coreEnd, allowNegative = false)
    if (maj < 0L || min < 0L || pat < 0L) return false
    out[0] = maj.toInt()
    out[1] = min.toInt()
    out[2] = pat.toInt()
    out[3] = preStart
    out[4] = preEnd
    return true
}
private fun compareLexRange(a: String, aStart: Int, aEnd: Int, b: String, bStart: Int, bEnd: Int): Int {
    val aLen = aEnd - aStart
    val bLen = bEnd - bStart
    val n = minOf(aLen, bLen)
    for (k in 0 until n) {
        val diff = a[aStart + k].code - b[bStart + k].code
        if (diff != 0) return diff
    }
    return aLen - bLen
}
internal fun isSemVerNewerImpl(candidate: String, current: String): Boolean {
    val aParts = IntArray(5)
    if (!parseSemVerCoreAndPre(candidate, aParts)) return false
    val bParts = IntArray(5)
    if (!parseSemVerCoreAndPre(current, bParts)) return false
    for (i in 0..2) {
        if (aParts[i] != bParts[i]) return aParts[i] > bParts[i]
    }
    var ap = aParts[3]
    val aEnd = aParts[4]
    var bp = bParts[3]
    val bEnd = bParts[4]
    val aHasPre = ap >= 0
    val bHasPre = bp >= 0
    if (!aHasPre && !bHasPre) return false
    if (aHasPre != bHasPre) return !aHasPre
    while (ap < aEnd && bp < bEnd) {
        var aSegEnd = ap
        while (aSegEnd < aEnd && candidate[aSegEnd] != '.') aSegEnd += 1
        var bSegEnd = bp
        while (bSegEnd < bEnd && current[bSegEnd] != '.') bSegEnd += 1
        val aLen = aSegEnd - ap
        val bLen = bSegEnd - bp
        if (aLen != bLen || !candidate.regionMatches(ap, current, bp, aLen)) {
            val an = parseSemVerIntRange(candidate, ap, aSegEnd, allowNegative = true)
            val bn = parseSemVerIntRange(current, bp, bSegEnd, allowNegative = true)
            val aIsNum = an != Long.MIN_VALUE
            val bIsNum = bn != Long.MIN_VALUE
            return when {
                aIsNum && bIsNum -> an > bn
                aIsNum -> false
                bIsNum -> true
                else -> compareLexRange(candidate, ap, aSegEnd, current, bp, bSegEnd) > 0
            }
        }
        ap = if (aSegEnd < aEnd) aSegEnd + 1 else aEnd
        bp = if (bSegEnd < bEnd) bSegEnd + 1 else bEnd
    }
    return ap < aEnd && bp >= bEnd
}
internal fun appendPeerIdParam(path: String, peerId: String?): String {
    val clean = peerId?.trim().orEmpty()
    if (clean.isEmpty()) return path
    val sep = if ('?' in path) '&' else '?'
    return "$path${sep}peerId=${encodeURIComponent(clean)}"
}

internal suspend fun PebbleStore.loadHostSettingsImpl(peerId: String? = null): HostSettingsResponse =
    api.call(appendPeerIdParam("/api/host/settings", peerId))

internal suspend fun PebbleStore.patchHostSettingsImpl(peerId: String? = null, patch: HostSettingsPatch): HostSettingsResponse {
    val res = api.call<HostSettingsResponse>(
        path = appendPeerIdParam("/api/host/settings", peerId),
        method = "PATCH",
        body = patch.toBodyMap(),
    )
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        runCatching { loadSettings() }
    }
    runCatching { fetchClusterStatus() }
    return res
}

internal suspend fun PebbleStore.fetchUpdateStatusImpl(peerId: String? = null): UpdateStatus {
    val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update", peerId))
    if (peerId.isNullOrBlank() || peerId == effectiveSelfHostId) {
        updateStatus = res
    }
    return res
}

internal suspend fun PebbleStore.refreshUpdateStatusImpl(peerId: String? = null) {
    if (baseURL.isEmpty() || !supports("update.check")) return
    try {
        fetchUpdateStatusImpl(peerId)
    } catch (err: HubException) {
        if (peerId.isNullOrBlank() && err.isUnsupportedCapability) markUnsupported("update.check")
    } catch (_: Throwable) {}
}

internal suspend fun PebbleStore.checkForUpdatesImpl(peerId: String? = null): UpdateStatus? {
    if (baseURL.isEmpty()) return null
    val isSelf = peerId.isNullOrBlank() || peerId == effectiveSelfHostId
    if (isSelf) updateChecking = true
    return try {
        val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update/check", peerId), method = "POST", body = emptyMap<String, Any?>())
        if (isSelf) updateStatus = res
        res
    } catch (err: HubException) {
        if (isSelf && err.isUnsupportedCapability) markUnsupported("update.check")
        null
    } catch (_: Throwable) {
        null
    } finally {
        if (isSelf) updateChecking = false
    }
}

internal suspend fun PebbleStore.saveUpdateConfigImpl(
    autoCheck: Boolean? = null,
    autoApply: Boolean? = null,
    autoFollowPeers: Boolean? = null,
    interval: String? = null,
    channel: String? = null,
    proxy: String? = null,
    peerId: String? = null,
): UpdateStatus? {
    if (baseURL.isEmpty()) return null
    val body = mutableMapOf<String, Any?>()
    if (autoCheck != null) body["autoCheck"] = autoCheck
    if (autoApply != null) body["autoApply"] = autoApply
    if (autoFollowPeers != null) body["autoFollowPeers"] = autoFollowPeers
    if (interval != null) body["interval"] = interval
    if (channel != null) body["channel"] = channel
    if (proxy != null) body["proxy"] = proxy
    if (body.isEmpty()) return null
    val isSelf = peerId.isNullOrBlank() || peerId == effectiveSelfHostId
    return try {
        val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update/config", peerId), method = "PATCH", body = body)
        if (isSelf) updateStatus = res
        res
    } catch (err: HubException) {
        if (isSelf && err.isUnsupportedCapability) markUnsupported("update.check")
        null
    } catch (_: Throwable) {
        null
    }
}

internal suspend fun PebbleStore.applyUpdateImpl(fromPeer: String? = null, mode: String? = null, peerId: String? = null): UpdateStatus? {
    if (baseURL.isEmpty()) return null
    val body = mutableMapOf<String, Any?>()
    if (!fromPeer.isNullOrBlank()) body["fromPeer"] = fromPeer
    if (!mode.isNullOrBlank()) body["mode"] = mode
    val isSelf = peerId.isNullOrBlank() || peerId == effectiveSelfHostId
    return try {
        val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update/apply", peerId), method = "POST", body = body)
        if (isSelf) updateStatus = res
        res
    } catch (err: HubException) {
        if (isSelf && err.code != "self_update_unsupported" && err.isUnsupportedCapability) {
            markUnsupported("update.apply")
            return null
        }
        val cur = if (isSelf) updateStatus else null
        val errSt = cur?.copy(state = "error", error = err.message, errorCode = err.code.ifBlank { "apply_failed" })
            ?: UpdateStatus(state = "error", error = err.message, errorCode = err.code.ifBlank { "apply_failed" })
        if (isSelf) updateStatus = errSt
        errSt
    } catch (_: Throwable) {
        null
    }
}

internal suspend fun PebbleStore.restartUpdateNowImpl(peerId: String? = null): UpdateStatus? {
    if (baseURL.isEmpty()) return null
    val isSelf = peerId.isNullOrBlank() || peerId == effectiveSelfHostId
    return try {
        val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update/restart-now", peerId), method = "POST", body = emptyMap<String, Any?>())
        if (isSelf) updateStatus = res
        res
    } catch (_: Throwable) {
        null
    }
}

internal suspend fun PebbleStore.cancelUpdateImpl(peerId: String? = null): UpdateStatus? {
    if (baseURL.isEmpty()) return null
    val isSelf = peerId.isNullOrBlank() || peerId == effectiveSelfHostId
    return try {
        val res = api.call<UpdateStatus>(appendPeerIdParam("/api/update/cancel", peerId), method = "POST", body = emptyMap<String, Any?>())
        if (isSelf) updateStatus = res
        res
    } catch (_: Throwable) {
        null
    }
}

sealed class ClientApkUpdateState {
    data object Idle : ClientApkUpdateState()
    data class Downloading(val version: String, val progress: Int, val source: String = "") : ClientApkUpdateState()
    data class ReadyToInstall(val version: String, val apkFile: java.io.File, val source: String = "") : ClientApkUpdateState()
    data class PermissionRequired(val version: String, val settingsIntent: android.content.Intent, val apkFile: java.io.File) : ClientApkUpdateState()
    data class Error(val version: String, val message: String) : ClientApkUpdateState()
}

internal fun PebbleStore.downloadClientApkUpdateImpl(
    context: android.content.Context,
    version: String,
    httpsFallbackUrl: String? = null,
    expectedSha256: String? = null,
) {
    val cleanVer = ApkSelfUpdater.normalizeVersion(version)
    if (cleanVer.isEmpty()) return
    val current = clientApkUpdateState
    if (current is ClientApkUpdateState.Downloading && current.version == cleanVer) return
    val hostBase = baseURL
    val authToken = api.token
    val appContext = context.applicationContext
    clientApkUpdateJob?.cancel()
    clientApkUpdateState = ClientApkUpdateState.Downloading(version = cleanVer, progress = 0, source = if (hostBase.isNotEmpty()) "mesh" else "https")
    clientApkUpdateJob = scope.launch {
        val result = ApkSelfUpdater.downloadAndVerifyFromMeshOrHttps(
            context = appContext,
            hostBaseUrl = hostBase,
            authToken = authToken,
            version = cleanVer,
            httpsFallbackUrl = httpsFallbackUrl,
            expectedSha256 = expectedSha256,
            onProgress = { pct ->
                val cur = clientApkUpdateState
                if (cur is ClientApkUpdateState.Downloading && cur.version == cleanVer) {
                    clientApkUpdateState = cur.copy(progress = pct)
                }
            },
        )
        clientApkUpdateState = when (result) {
            is ApkUpdateResult.ReadyToInstall -> ClientApkUpdateState.ReadyToInstall(
                version = result.version.ifEmpty { cleanVer },
                apkFile = result.apkFile,
                source = result.source,
            )
            is ApkUpdateResult.PermissionRequired -> ClientApkUpdateState.PermissionRequired(
                version = cleanVer,
                settingsIntent = result.settingsIntent,
                apkFile = result.apkFile,
            )
            is ApkUpdateResult.Error -> ClientApkUpdateState.Error(
                version = cleanVer,
                message = result.message,
            )
        }
        clientApkUpdateJob = null
    }
}

internal fun PebbleStore.maybeAutoDownloadClientApkUpdateImpl(context: android.content.Context) {
    if (!isConnected) return
    if (updateStatus?.config?.autoFollowPeers != true) return
    if (clientApkUpdateState !is ClientApkUpdateState.Idle) return
    val ver = latestClientUpdateVersion
    if (ver.isEmpty()) return
    downloadClientApkUpdateImpl(context = context, version = ver)
}

internal fun PebbleStore.refreshClientApkInstallPermissionImpl(context: android.content.Context) {
    val st = clientApkUpdateState
    if (st is ClientApkUpdateState.PermissionRequired && ApkSelfUpdater.canRequestPackageInstalls(context)) {
        clientApkUpdateState = ClientApkUpdateState.ReadyToInstall(version = st.version, apkFile = st.apkFile)
    }
}

private const val QUOTA_CACHE_PREF_KEY = "pebble.quotaCache.v1"
private const val QUOTA_HIDE_ACCOUNTS_PREF_KEY = "pebble.quotaHideAccounts.v1"
private var quotaMemoryCache: Map<String, HarnessQuotasResp>? = null

fun PebbleStore.quotaHideAccounts(): Boolean {
    if (isEphemeralSession) return false
    return prefs.getBoolean(QUOTA_HIDE_ACCOUNTS_PREF_KEY, false)
}

fun PebbleStore.saveQuotaHideAccounts(hidden: Boolean) {
    if (isEphemeralSession) return
    prefs.edit().putBoolean(QUOTA_HIDE_ACCOUNTS_PREF_KEY, hidden).apply()
}

fun PebbleStore.cachedHarnessQuotas(): Map<String, HarnessQuotasResp> {
    quotaMemoryCache?.let { return it }
    if (!isEphemeralSession) {
        val raw = prefs.getString(QUOTA_CACHE_PREF_KEY, null)
        if (!raw.isNullOrBlank()) {
            val decoded = runCatching { HubJson.decodeFromString<Map<String, HarnessQuotasResp>>(raw) }.getOrNull()
            if (decoded != null) {
                quotaMemoryCache = decoded
                return decoded
            }
        }
    }
    quotaMemoryCache = emptyMap()
    return emptyMap()
}

fun PebbleStore.saveCachedHarnessQuotas(map: Map<String, HarnessQuotasResp>) {
    quotaMemoryCache = map
    if (isEphemeralSession) return
    val encoded = runCatching { HubJson.encodeToString(map) }.getOrNull()
    if (encoded != null) {
        prefs.edit().putString(QUOTA_CACHE_PREF_KEY, encoded).apply()
    }
}

suspend fun PebbleStore.loadHarnessQuotas(fresh: Boolean = false, peerId: String? = null): HarnessQuotasResp {
    val params = mutableListOf<String>()
    if (fresh) params.add("fresh=1")
    if (!peerId.isNullOrBlank()) params.add("peerId=${encodeURIComponent(peerId)}")
    val suffix = if (params.isEmpty()) "" else "?${params.joinToString("&")}"
    return api.call("/api/harnesses/quota$suffix")
}

suspend fun PebbleStore.saveCustomHarnesses(list: List<CustomHarnessConfig>): Result<Unit> = try {
    val updated: SettingsData = api.call(
        "/api/settings",
        method = "PUT",
        body = mapOf("customHarnesses" to list.map { it.toBodyMap() }),
    )
    applySettingsFromServer(updated)
    resetModelsCache()
    runCatching { loadSettings(fresh = true) }
    Result.success(Unit)
} catch (e: kotlinx.coroutines.CancellationException) {
    throw e
} catch (e: Throwable) {
    Result.failure(e)
}

internal val UI_MODE_ALL_CATEGORIES = listOf(
    "chat",
    "aiSafety",
    "usageCost",
    "memoryEngine",
    "devicesNet",
    "toolsRoutines",
    "devDiag",
)

internal const val LOCAL_CHAT_DETAIL_PREF_KEY = "pebble.chatDetail.local.v1"

internal fun loadLocalChatDetailPrefFromPrefs(prefs: android.content.SharedPreferences): LocalChatDetailPref? {
    val raw = prefs.getString(LOCAL_CHAT_DETAIL_PREF_KEY, null)?.takeIf { it.isNotBlank() } ?: return null
    val parsed = runCatching { HubJson.decodeFromString<LocalChatDetailPref>(raw) }.getOrNull() ?: return null
    return if (parsed.chatDetail in ResolvedUIMode.ALL_CHAT_DETAIL_LEVELS) parsed else null
}

internal fun PebbleStore.setLocalChatDetailImpl(level: String, flags: Map<String, Boolean>? = null) {
    if (level !in ResolvedUIMode.ALL_CHAT_DETAIL_LEVELS) return
    val baseAt = (settings?.resolvedUiMode?.globalUpdatedAt ?: settings?.uiMode?.updatedAt).orEmpty().trim()
    val pref = LocalChatDetailPref(chatDetail = level, chatFlags = flags, baseGlobalUpdatedAt = baseAt)
    localChatDetailPref = pref
    if (!isEphemeralSession) {
        runCatching { prefs.edit().putString(LOCAL_CHAT_DETAIL_PREF_KEY, HubJson.encodeToString(pref)).apply() }
    }
}

internal fun PebbleStore.clearLocalChatDetailImpl() {
    localChatDetailPref = null
    if (!isEphemeralSession) {
        runCatching { prefs.edit().remove(LOCAL_CHAT_DETAIL_PREF_KEY).apply() }
    }
}

internal val PebbleStore.resolvedUIModeImpl: ResolvedUIMode
    get() {
        val u = settings?.uiMode
        val srv = settings?.resolvedUiMode
        val serverUpdatedAt = (srv?.globalUpdatedAt ?: u?.updatedAt).orEmpty().trim()
        val base: ResolvedUIMode = if (u == null && srv != null && srv.chatFlags.isNotEmpty()) {
            srv.copy(globalUpdatedAt = serverUpdatedAt.ifEmpty { null }, isLocalOverride = false)
        } else {
            val cats = LinkedHashMap<String, Boolean>(UI_MODE_ALL_CATEGORIES.size)
            UI_MODE_ALL_CATEGORIES.forEach { cats[it] = false }
            var mode = "focus"
            var chatDetail = "compact"
            val chatFlags = LinkedHashMap<String, Boolean>(ResolvedUIMode.presetChatFlags(chatDetail))
            var legacy = false
            val validDetail: (String?) -> Boolean = { it in ResolvedUIMode.ALL_CHAT_DETAIL_LEVELS }
            if (u != null && (u.mode == "focus" || u.mode == "developer")) {
                mode = u.mode
                legacy = u.legacyAutoDetected
                if (mode == "developer") {
                    UI_MODE_ALL_CATEGORIES.forEach { cats[it] = true }
                    chatDetail = "detailed"
                    chatFlags.clear()
                    chatFlags.putAll(ResolvedUIMode.presetChatFlags(chatDetail))
                }
                u.categories?.forEach { (k, v) ->
                    if (k in cats) cats[k] = v
                }
            }
            if (u != null) {
                if (validDetail(u.chatDetail)) {
                    chatDetail = u.chatDetail!!
                    chatFlags.clear()
                    chatFlags.putAll(ResolvedUIMode.presetChatFlags(chatDetail))
                } else if (u.chatFlags.isNullOrEmpty()) {
                    u.categories?.get("usageCost")?.let { v ->
                        chatFlags["usageMetrics"] = v
                        chatFlags["contextCache"] = v
                    }
                    u.categories?.get("chat")?.let { v ->
                        chatFlags["devChips"] = v
                    }
                }
                u.chatFlags?.forEach { (k, v) -> if (k in chatFlags) chatFlags[k] = v }
            }
            cats["usageCost"] = (chatFlags["usageMetrics"] == true) || (chatFlags["contextCache"] == true)
            cats["chat"] = chatFlags["devChips"] == true
            val preset = ResolvedUIMode.presetChatFlags(chatDetail)
            val chatCustom = preset.any { (k, v) -> chatFlags[k] != v }
            val showDev = mode == "developer" || cats["devDiag"] == true
            ResolvedUIMode(
                mode = mode,
                showDeveloperSettings = showDev,
                chatDetail = chatDetail,
                chatFlags = chatFlags,
                chatCustom = chatCustom,
                categories = cats,
                isOverridden = false,
                legacyAutoDetected = legacy,
                globalUpdatedAt = serverUpdatedAt.ifEmpty { null },
                isLocalOverride = false,
            )
        }
        return base.applyingLocalOverride(localChatDetailPref)
    }

internal val PebbleStore.visibleSettingsTabsImpl: Set<String>
    get() = setOf(
        "local",
        "chat",
        "voice",
        "models",
        "memory",
        "bots",
        "projects",
        "routines",
        "vault",
        "devices",
        "diagnostics",
    )

internal suspend fun PebbleStore.saveUIModeImpl(next: UIModeConfig): SettingsData {
    val updated: SettingsData = api.call(
        "/api/settings",
        method = "PATCH",
        body = mapOf("uiMode" to next.toBodyMap()),
    )
    applySettingsFromServer(updated)
    clearLocalChatDetailImpl()
    return updated
}

internal suspend fun PebbleStore.saveSettingsImpl(patch: Map<String, Any?>): SettingsData {
    val updated: SettingsData = api.call(
        "/api/settings",
        method = "PATCH",
        body = patch,
    )
    applySettingsFromServer(updated)
    return updated
}

internal suspend fun PebbleStore.testVoicePolishModelImpl(override: Map<String, Any?>? = null): BackgroundModelTestResp =
    api.call(
        "/api/settings/voice-polish-model/test",
        method = "POST",
        body = override ?: emptyMap<String, Any?>(),
    )

internal suspend fun PebbleStore.polishVoiceTranscriptImpl(
    text: String,
    language: String,
    hotwords: List<String>,
): VoicePolishResult =
    api.call(
        "/api/voice/polish",
        method = "POST",
        body = mapOf(
            "text" to text,
            "language" to language,
            "hotwords" to hotwords,
        ),
    )

internal suspend fun PebbleStore.testVoiceASRImpl(override: Map<String, Any?>? = null, peerId: String? = null): VoiceASRTestResp =
    api.call(
        appendPeerIdParam("/api/settings/voice-asr/test", peerId),
        method = "POST",
        body = override ?: emptyMap<String, Any?>(),
    )

internal suspend fun PebbleStore.fetchLocalASRStatusImpl(peerId: String? = null): LocalASRStatus =
    api.call(appendPeerIdParam("/api/voice/local-asr", peerId))

internal suspend fun PebbleStore.installLocalASRImpl(
    modelId: String,
    mirrorUrl: String = "",
    activate: Boolean = true,
    peerId: String? = null,
): LocalASRStatus {
    val body = mutableMapOf<String, Any?>("modelId" to modelId, "activate" to activate)
    val mirror = mirrorUrl.trim()
    if (mirror.isNotEmpty()) body["mirrorUrl"] = mirror
    return api.call(appendPeerIdParam("/api/voice/local-asr/install", peerId), method = "POST", body = body)
}

internal suspend fun PebbleStore.cancelLocalASRInstallImpl(peerId: String? = null): LocalASRActionResp =
    api.call(appendPeerIdParam("/api/voice/local-asr/cancel", peerId), method = "POST", body = emptyMap())

internal suspend fun PebbleStore.uninstallLocalASRImpl(
    modelId: String,
    removeRuntime: Boolean = false,
    peerId: String? = null,
): LocalASRStatus =
    api.call(
        appendPeerIdParam("/api/voice/local-asr/uninstall", peerId),
        method = "POST",
        body = mapOf("modelId" to modelId, "removeRuntime" to removeRuntime),
    )

internal suspend fun PebbleStore.stopLocalASRServerImpl(peerId: String? = null): LocalASRActionResp =
    api.call(appendPeerIdParam("/api/voice/local-asr/stop", peerId), method = "POST", body = emptyMap())

internal suspend fun PebbleStore.transcribeVoiceAudioImpl(
    bytes: ByteArray,
    filename: String = "dictation.wav",
    mimeType: String = "audio/wav",
    language: String = "auto",
    hotwords: List<String> = emptyList(),
): VoiceTranscribeResult =
    api.transcribeVoice(
        bytes = bytes,
        filename = filename,
        mimeType = mimeType,
        language = language,
        hotwords = hotwords,
    )

@Immutable
@Serializable
data class ContextReceipt(
    val id: Long = 0,
    val ownerKind: String = "",
    val ownerId: String = "",
    val botId: String = "",
    val sessionId: String? = null,
    val turn: Int = 0,
    val harness: String = "",
    val prefixHash: String? = null,
    val warmCacheHit: Int = 0,
    val coldReason: String? = null,
    val receiptJson: String = "",
    val createdAt: String = "",
)

@Immutable
@Serializable
data class CompactionBlock(
    val id: String = "",
    val botId: String = "",
    val sessionId: String = "",
    val tier: Int = 1,
    val topic: String = "",
    val goal: String? = null,
    val summary: String = "",
    val confirmedDecisions: List<String>? = null,
    val keyFiles: List<String>? = null,
    val activeErrors: List<String>? = null,
    val openTasks: List<String>? = null,
    val fromMsgId: String? = null,
    val toMsgId: String? = null,
    val msgCount: Int = 0,
    val tokenBefore: Int = 0,
    val tokenAfter: Int = 0,
    val childBlockIds: List<String>? = null,
    val supersededBy: String? = null,
    val createdAt: String = "",
)

@Immutable
@Serializable
data class ContextStatusResponse(
    val botId: String = "",
    val sessionId: String = "",
    val harness: String = "",
    val compactionMode: String = "",
    val contextTokens: Int = 0,
    val estimatedGrowthTokens: Int = 0,
    val contextWindowTokens: Int = 0,
    val softThresholdTokens: Int = 0,
    val hardThresholdTokens: Int = 0,
    val gateState: String = "",
    val activeBlocks: List<CompactionBlock> = emptyList(),
    val lastReceipt: ContextReceipt? = null,
    val queueHeld: Boolean = false,
)

@Immutable
@Serializable
data class ExpandedMessageIndex(
    val index: Int = 0,
    val messageId: String = "",
    val role: String = "",
    val createdAt: String = "",
    val startLine: Int = 0,
    val endLine: Int = 0,
)

@Immutable
@Serializable
data class ExpandCompactedBlockResponse(
    val block: CompactionBlock? = null,
    val mode: String = "",
    val filePath: String? = null,
    val totalMessages: Int = 0,
    val returnedMessages: Int = 0,
    val lineIndex: List<ExpandedMessageIndex>? = null,
    val truncated: Boolean = false,
)

@Immutable
@Serializable
data class CompactionBlocksResponse(
    val blocks: List<CompactionBlock> = emptyList(),
)

@Immutable
@Serializable
data class ContextReceiptsResponse(
    val receipts: List<ContextReceipt> = emptyList(),
)
