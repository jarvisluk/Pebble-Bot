package ai.pebble.android.data
import kotlinx.coroutines.async; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import java.time.Instant
internal fun PebbleStore.applyBotPreviews(list: List<BotStatus>): Boolean { var changed = false; for (b in list) { val m = b.lastMessage ?: continue; val cur = last[b.id]; if (cur == m) continue; val curTs = cur?.createdAt.orEmpty(); val mTs = m.createdAt.orEmpty(); val existingIsNewer = curTs.isNotEmpty() && mTs.isNotEmpty() && curTs > mTs; if (!existingIsNewer) { last[b.id] = m; changed = true } }; return changed }
internal suspend fun PebbleStore.refreshBotsImpl() { if (baseURL.isEmpty()) return; val seq = connSeq; val d = api.call<BotsResp>("/api/bots"); if (seq != connSeq) return; serverInfo = d.server; val list = reconcileBotsAgainstTerminalReplies(reconcileBotsComposerPredictions(d.bots.orEmpty(), composerPredEpochs), msgs); list.forEach { resolveBotOutboxFromQueuedItems(it.id, it.queuedItems) }; if (bots != list) bots = list; syncUnreadFromBots(list); applyBotPreviews(list); list.forEach { cloneActivity.setMainBusy(it.id, it.isBusy) }; syncLiveTurnsFromBots(list); scheduleBotSnapshotPersist(); scope.launch { if (seq == connSeq) { runCatching { loadSettings() } } }; list.forEach { b -> scope.launch { runCatching { fetchBotTasks(b.id, limit = 30) }; runCatching { fetchBotRipples(b.id, limit = 20) } } } }
internal fun isSameTurnSession(a: ChatMessage, b: ChatMessage): Boolean { val aTurn = a.turn ?: return false; val bTurn = b.turn ?: return false; if (aTurn <= 0 || aTurn != bTurn) return false; val aSid = a.sessionId?.trim().orEmpty(); val bSid = b.sessionId?.trim().orEmpty(); return aSid.isNotEmpty() && aSid == bSid }
internal fun hasSameAttemptAssistant(messages: List<ChatMessage>, target: ChatMessage, beforeIndex: Int = messages.lastIndex): Boolean { if (messages.isEmpty()) return false; val start = beforeIndex.coerceAtMost(messages.lastIndex); for (i in start downTo 0) { val other = messages[i]; if (other.id.isNotEmpty() && other.id == target.id) continue; if (other.role == "user" || other.role == "system" || other.role == "context_rotation") { break }; if (other.role == "assistant" && isSameTurnSession(other, target)) { return true } }; return false }
internal fun shouldSuppressAgentReplyPreview(incoming: ChatMessage, currentLast: ChatMessage?, history: List<ChatMessage>): Boolean = incoming.role == "agent_reply" || incoming.role == "internal"
internal fun pickLastPreviewMessage(messages: List<ChatMessage>): ChatMessage? { for (i in messages.lastIndex downTo 0) { val m = messages[i]; if (m.role == "context_rotation" || m.role == "system" || m.role == "agent_reply" || m.role == "internal") continue; return m }; return null }
internal fun PebbleStore.cancelPersistJob(botId: String) { persistCacheJobs.remove(botId)?.cancel() }
internal fun PebbleStore.cancelAllPersistJobs() { persistCacheJobs.values.forEach { it.cancel() }; persistCacheJobs.clear(); persistBotSnapshotJob?.cancel(); persistBotSnapshotJob = null }
internal fun PebbleStore.persistBotSnapshotImmediate() { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty()) return; persistBotSnapshotJob?.cancel(); persistBotSnapshotJob = null; val snapshotBots = bots; val snapshotLast = last.toMap(); scope.launch { chatCache.writeBotSnapshot(scopeKey, snapshotBots, snapshotLast) } }
internal fun PebbleStore.scheduleBotSnapshotPersist() { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty()) return; persistBotSnapshotJob?.cancel(); persistBotSnapshotJob = scope.launch { delay(400L); if (isEphemeralSession || activeCacheScope != scopeKey) return@launch; persistBotSnapshotJob = null; chatCache.writeBotSnapshot(scopeKey, bots, last.toMap()) } }
internal fun PebbleStore.prehydrateBotFromCacheSync(botId: String) { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty() || botId.isEmpty() || botId in hydratedMessageBots || botId in syncedMessageBots) return; val entry = chatCache.readBotSync(scopeKey, botId); val inMem = msgs[botId].orEmpty(); val hydrated = if (entry != null) mergeCachedWithInMemory(entry.messages, inMem) else HydratedMessagesResult(inMem, dirty = false); val withOutbox = reconcileAndApplyBotOutbox(botId, hydrated.messages); if (entry != null) { hydratedMessageBots.add(botId); if (!hydrated.dirty && entry.etag.isNotEmpty()) { messageEtags[botId] = entry.etag } else { messageEtags.remove(botId) } }; if (msgs[botId] != withOutbox) { setBotMessagesDirect(botId, withOutbox) }; if (last[botId] == null) { pickLastPreviewMessage(withOutbox)?.let { last[botId] = it } }; if (entry != null && hydrated.dirty) { persistBotCacheImmediate(botId, hydrated.messages, "") } }
internal fun PebbleStore.flushPendingCachePersists() { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty()) return; if (persistBotSnapshotJob != null) { persistBotSnapshotJob?.cancel(); persistBotSnapshotJob = null; val snapshotBots = bots; val snapshotLast = last.toMap(); scope.launch { chatCache.writeBotSnapshot(scopeKey, snapshotBots, snapshotLast) } }; val dirtyIds = persistCacheJobs.keys.toList(); for (bid in dirtyIds) { persistCacheJobs.remove(bid)?.cancel(); if (bid !in hydratedMessageBots) continue; val latest = msgs[bid] ?: continue; val etag = messageEtags[bid].orEmpty(); scope.launch { chatCache.writeBot(scopeKey, bid, latest, etag) } } }
internal fun PebbleStore.prehydrateCachedScope(scopeKey: String) { if (isEphemeralSession || scopeKey.isEmpty()) return; activeCacheScope = scopeKey; val seq = connSeq; scope.launch { val snap = chatCache.readBotSnapshot(scopeKey) ?: return@launch; if (seq != connSeq || activeCacheScope != scopeKey) return@launch; val cachedBots = sanitizeCachedBots(snap.bots); if (bots.isEmpty()) { bots = cachedBots; last.clear(); last.putAll(snap.last) }; hydrateChatCache(scopeKey, cachedBots, seq) } }
internal fun PebbleStore.invalidateSyncedMessages(clearEtags: Boolean = false) { syncedMessageBots.clear(); if (clearEtags) { messageEtags.clear(); bootstrapEtag = "" }; tasksFetchedAtMs.clear(); ripplesFetchedAtMs.clear() }
internal fun PebbleStore.markMessageUpdated(msgId: String) { if (msgId.isEmpty()) return; messageUpdateSeq += 1; messageUpdatedVer[msgId] = messageUpdateSeq; if (messageUpdatedVer.size > 2000) { val cutoff = messageUpdateSeq - 1500; messageUpdatedVer.entries.removeAll { it.value <= cutoff } } }
internal fun PebbleStore.collectUpdatedSince(items: List<ChatMessage>, sinceVer: Int): Set<String> { if (messageUpdateSeq <= sinceVer || items.isEmpty()) return emptySet(); val out = HashSet<String>(); for (m in items) { if (m.id.isNotEmpty() && (messageUpdatedVer[m.id] ?: 0) > sinceVer) { out.add(m.id) } }; return out }
internal fun PebbleStore.persistBotCacheImmediate(botId: String, messages: List<ChatMessage>, etag: String) { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty() || botId.isEmpty()) return; cancelPersistJob(botId); scope.launch { chatCache.writeBot(scopeKey, botId, messages, etag) } }
internal fun PebbleStore.scheduleBotCachePersist(botId: String) { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty() || botId.isEmpty() || botId !in hydratedMessageBots) return; cancelPersistJob(botId); persistCacheJobs[botId] = scope.launch { delay(300L); if (isEphemeralSession || activeCacheScope != scopeKey || botId !in hydratedMessageBots) return@launch; val latest = msgs[botId] ?: return@launch; persistCacheJobs.remove(botId); val etag = messageEtags[botId].orEmpty(); chatCache.writeBot(scopeKey, botId, latest, etag) } }
internal suspend fun PebbleStore.hydrateChatCache(scopeKey: String?, botList: List<BotStatus>, seq: Int) { if (isEphemeralSession || scopeKey.isNullOrEmpty()) return; val botIds = botList.map { it.id }; val entries = chatCache.readScope(scopeKey, botIds); if (seq != connSeq || activeCacheScope != scopeKey) return; for (b in botList) { if (b.id in hydratedMessageBots) continue; val entry = entries[b.id]; val inMem = msgs[b.id].orEmpty(); if (entry == null) { val withOutbox = reconcileAndApplyBotOutbox(b.id, inMem); if (msgs[b.id] != withOutbox) { setBotMessagesDirect(b.id, withOutbox) }; continue }; val hydrated = mergeCachedWithInMemory(entry.messages, inMem); val withOutbox = reconcileAndApplyBotOutbox(b.id, hydrated.messages); hydratedMessageBots.add(b.id); if (!hydrated.dirty && entry.etag.isNotEmpty()) { messageEtags[b.id] = entry.etag } else { messageEtags.remove(b.id) }; if (msgs[b.id] != withOutbox) { setBotMessagesDirect(b.id, withOutbox) }; if (last[b.id] == null) { pickLastPreviewMessage(withOutbox)?.let { last[b.id] = it } }; if (hydrated.dirty) { persistBotCacheImmediate(b.id, hydrated.messages, "") } }; val validIds = botIds.toHashSet(); scope.launch { chatCache.pruneScope(scopeKey, validIds) } }
internal suspend fun PebbleStore.ensureBotHydratedFromCache(botId: String) { val scopeKey = activeCacheScope; if (isEphemeralSession || scopeKey.isNullOrEmpty() || botId.isEmpty()) return; if (botId in hydratedMessageBots || botId in syncedMessageBots) return; val entry = chatCache.readBot(scopeKey, botId); if (activeCacheScope != scopeKey || botId in hydratedMessageBots || botId in syncedMessageBots) return; val inMem = msgs[botId].orEmpty(); if (entry == null) { val withOutbox = reconcileAndApplyBotOutbox(botId, inMem); if (msgs[botId] != withOutbox) { setBotMessagesDirect(botId, withOutbox) }; return }; val hydrated = mergeCachedWithInMemory(entry.messages, inMem); val withOutbox = reconcileAndApplyBotOutbox(botId, hydrated.messages); hydratedMessageBots.add(botId); if (!hydrated.dirty && entry.etag.isNotEmpty()) { messageEtags[botId] = entry.etag } else { messageEtags.remove(botId) }; if (msgs[botId] != withOutbox) { setBotMessagesDirect(botId, withOutbox) }; if (last[botId] == null) { pickLastPreviewMessage(withOutbox)?.let { last[botId] = it } }; if (hydrated.dirty) { persistBotCacheImmediate(botId, hydrated.messages, "") } }
internal fun combineDeltaMessages(existing: List<ChatMessage>, delta: List<ChatMessage>, limit: Int = 200): List<ChatMessage> {
    if (delta.isEmpty()) return existing
    val deltaClientIds = HashSet<String>()
    var hasLegacyDeltaUser = false
    for (m in delta) {
        if (!isSyntheticLocalMessage(m)) {
            val cid = m.clientMsgId?.trim().orEmpty()
            if (cid.isNotEmpty()) deltaClientIds.add(cid)
            else if (m.role == "user") hasLegacyDeltaUser = true
        }
    }
    val fallbackMatchedExisting = if (hasLegacyDeltaUser) {
        findFallbackMatchedLocalIndices(candidates = existing, serverMessages = delta)
    } else {
        emptySet()
    }
    val seen = HashSet<String>(existing.size + delta.size)
    val out = ArrayList<ChatMessage>(existing.size + delta.size)
    for (i in existing.indices) {
        val m = existing[i]
        if (isSyntheticLocalMessage(m)) {
            val cid = normalizedLocalClientMsgId(m)
            if ((cid != null && cid in deltaClientIds) || i in fallbackMatchedExisting) continue
        }
        if (m.id.isNotEmpty()) seen.add(m.id)
        out.add(m)
    }
    for (m in delta) {
        if (m.id.isNotEmpty() && !seen.add(m.id)) continue
        out.add(m)
    }
    return if (out.size > limit) out.subList(out.size - limit, out.size).toList() else out
}
internal object MessageLoadRetryPolicy {
    const val MAX_RETRIES = 3
    val DELAYS_MS = longArrayOf(250L, 750L, 2_000L)
    fun delayMs(attempt: Int): Long? = if (attempt in 0 until MAX_RETRIES && attempt < DELAYS_MS.size) DELAYS_MS[attempt] else null
}
internal object EventStreamReconnectPolicy {
    const val INITIAL_DELAY_MS = 250L
    const val BACKOFF_MULTIPLIER = 1.8
    const val MAX_DELAY_MS = 12_000L
    fun nextDelayMs(currentMs: Long): Long =
        kotlin.math.min((currentMs.coerceAtLeast(INITIAL_DELAY_MS) * BACKOFF_MULTIPLIER).toLong(), MAX_DELAY_MS)
}
internal fun PebbleStore.cancelMessageRetry(botId: String) {
    messageRetryJobs.remove(botId)?.cancel()
}
internal fun PebbleStore.cancelAllMessageRetries() {
    messageRetryJobs.values.forEach { it.cancel() }
    messageRetryJobs.clear()
}
internal suspend fun PebbleStore.loadMessagesWithRetryImpl(botId: String, force: Boolean = false) {
    if (botId.isBlank()) return
    val connSeqAtStart = connSeq
    val scopeAtStart = activeCacheScope
    var attempt = 0
    while (true) {
        if (connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || baseURL.isEmpty() || (!isConnected && !force)) return
        if (attempt > 0 && !force && online && botId in syncedMessageBots && botId in hydratedMessageBots) return
        try {
            loadMessagesImpl(botId, force = force || attempt > 0)
            return
        } catch (ce: kotlinx.coroutines.CancellationException) {
            throw ce
        } catch (err: Throwable) {
            if ((err as? HubException)?.unauthorized == true) return
            if (connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || baseURL.isEmpty() || (!isConnected && !force)) return
            val delayMs = MessageLoadRetryPolicy.delayMs(attempt) ?: return
            attempt += 1
            delay(delayMs)
        }
    }
}
internal suspend fun PebbleStore.loadMessagesImpl(botId: String, force: Boolean = false, resetDetachedWindow: Boolean = false) {
    ensureBotHydratedFromCache(botId); if (baseURL.isEmpty() || (!isConnected && !force)) return; val existingWindow = messageWindows[botId]; if (!resetDetachedWindow && existingWindow?.hasMoreAfter == true) { return }; if (!force && online && botId in syncedMessageBots && botId in hydratedMessageBots) { return }; val seq = (messageLoadSeq[botId] ?: 0) + 1
    messageLoadSeq[botId] = seq
    val connSeqAtStart = connSeq; val scopeAtStart = activeCacheScope; val windowGenAtStart = messageWindowGen[botId] ?: 0; val sseOnlineAtStart = online; val sseGenAtStart = sseGen; val sentEtag = if (resetDetachedWindow) "" else messageEtags[botId].orEmpty(); val sentAfterId = if (!resetDetachedWindow && sentEtag.isNotEmpty() && botId in hydratedMessageBots) msgs[botId].orEmpty().lastOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id.orEmpty() else ""; val fetchStartUpdateSeq = messageUpdateSeq; val preFetchIds = msgs[botId].orEmpty().mapNotNull { it.id.takeIf(String::isNotEmpty) }.toHashSet(); if (botId !in loadingMessageBots) { loadingMessageBots = loadingMessageBots + botId }
    val res = try { api.fetchMessages(botId = botId, limit = 200, etag = sentEtag, afterId = sentAfterId) } finally { if (messageLoadSeq[botId] == seq && connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && botId in loadingMessageBots) { loadingMessageBots = loadingMessageBots - botId } }
    if (messageLoadSeq[botId] != seq || connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || (messageWindowGen[botId] ?: 0) != windowGenAtStart) return
    when (res) {
        is ApiClient.MessagesFetchResult.NotModified -> {
            hydratedMessageBots.add(botId)
            if (sseOnlineAtStart && online && sseGen == sseGenAtStart) { syncedMessageBots.add(botId) }
            val reconciled = reconcileAndApplyBotOutbox(botId, msgs[botId].orEmpty())
            if (msgs[botId] != reconciled) { setBotMessagesDirect(botId, reconciled) }
            reconcileLiveTurnWithDurableMessages(botId, reconciled)
            if (last[botId] == null) { msgs[botId]?.let { pickLastPreviewMessage(it) }?.let { last[botId] = it } }
            if (messageSyncSeq[botId] == null) { messageSyncSeq[botId] = 1 }
        }
        is ApiClient.MessagesFetchResult.Modified -> {
            val cur = msgs[botId].orEmpty()
            val curWin = messageWindows[botId]
            val updatedIds = collectUpdatedSince(cur, fetchStartUpdateSeq)
            val baseFetched = if (res.delta) combineDeltaMessages(cur, res.messages, limit = maxOf(200, cur.size + res.messages.size)) else res.messages
            val (protServerIds, protClientIds) = acceptedPendingIds(botId)
            val mergedRes = if (resetDetachedWindow) {
                MergedMessagesResult(deduplicateDurableMessagesByClientMsgId(baseFetched), hasConcurrentDurableChange = false)
            } else {
                mergeFetchedMessages(fetched = baseFetched, current = cur, preFetchIds = preFetchIds, updatedIds = updatedIds, protectedIds = protServerIds, protectedClientMsgIds = protClientIds, serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho)
            }
            val (withOlderPrefix, keptOlderPrefix) = if (!res.delta && !resetDetachedWindow) preserveLoadedOlderPrefix(existing = cur, latestWindow = mergedRes.messages, wasDetachedFromLatest = curWin?.hasMoreAfter == true) else (mergedRes.messages to false)
            val reconciledMsgs = reconcileAndApplyBotOutbox(botId, withOlderPrefix)
            val effectiveEtag = if (mergedRes.hasConcurrentDurableChange) "" else res.etag
            if (effectiveEtag.isNotEmpty()) { messageEtags[botId] = effectiveEtag } else { messageEtags.remove(botId) }
            hydratedMessageBots.add(botId)
            if (sseOnlineAtStart && online && sseGen == sseGenAtStart) { syncedMessageBots.add(botId) }
            liveMessageIds[botId]?.let { live -> val kept = reconciledMsgs.mapTo(HashSet()) { it.id }; live.retainAll(kept); if (live.isEmpty()) liveMessageIds.remove(botId) }
            val nextHasMoreBefore = if (keptOlderPrefix || res.delta) (curWin?.hasMoreBefore ?: res.hasMoreBefore) else res.hasMoreBefore
            messageWindows[botId] = MessageWindowState(hasMoreBefore = nextHasMoreBefore, hasMoreAfter = false, loadingOlder = false, loadingNewer = false, loadingAround = false)
            detachedNewCount.remove(botId)
            if (msgs[botId] != reconciledMsgs) {
                val curLivePre = liveTurns[botId]
                if (curLivePre != null && hasDurableReplyForLiveTurn(reconciledMsgs, curLivePre)) {
                    val durableAssistant = findDurableAssistantForLiveTurn(reconciledMsgs, curLivePre)
                    carryOverLiveProseExpandedState(expandedBubbleIds, botId, curLivePre, durableAssistant, clearLiveKeys = true)
                }
                setBotMessagesDirect(botId, reconciledMsgs)
            }
            reconcileLiveTurnWithDurableMessages(botId, reconciledMsgs)
            val nextPreview = pickLastPreviewMessage(reconciledMsgs)
            if (nextPreview != null) {
                if (last[botId] != nextPreview) { last[botId] = nextPreview }
            } else if (last[botId]?.id in preFetchIds) {
                last.remove(botId)
            }
            messageSyncSeq[botId] = (messageSyncSeq[botId] ?: 0) + 1
            persistBotCacheImmediate(botId, reconciledMsgs, effectiveEtag)
        }
    }
}
internal suspend fun PebbleStore.loadCollabMessagesImpl(botId: String, peerId: String, limit: Int = 200): List<ChatMessage> { if (baseURL.isEmpty()) return emptyList(); return api.call<MessagesResp>("/api/bots/${encodeURIComponent(botId)}/collab/${encodeURIComponent(peerId)}?limit=$limit").messages.orEmpty() }
internal suspend fun PebbleStore.fetchMediaBytesImpl(path: String): ByteArray {
    if (path.startsWith(OUTBOX_MEDIA_SCHEME)) {
        val localName = path.removePrefix(OUTBOX_MEDIA_SCHEME)
        val cached = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) { outboxStore.readAttachmentBytes(localName) }
        if (cached != null) return cached
        throw java.io.IOException("Cached attachment unavailable")
    }
    val client = api; val target = client.resolveRequestTarget(path, requireSameOrigin = true); val key = target.url; synchronized(mediaCache) { mediaCache[key]?.let { return it } }
    loadOutboxAttachmentBytesByMediaPath(path)?.let { localBytes ->
        putMediaCacheBytes(key, localBytes)
        return localBytes
    }
    val bytes = client.rawBytes(target.url, requireSameOrigin = true); putMediaCacheBytes(key, bytes); return bytes
}
private const val BOT_COMMANDS_CACHE_TTL_MS = 15_000L; private const val BOT_SUBRESOURCE_COALESCE_TTL_MS = 2_500L
internal suspend fun PebbleStore.fetchCommandsImpl(botId: String, force: Boolean = false): List<SlashCommandItem> { if (botId.isBlank() || baseURL.isEmpty()) return emptyList(); val now = android.os.SystemClock.elapsedRealtime(); if (!force) { commandsCache[botId]?.let { (cachedAt, cachedList) -> if (now - cachedAt < BOT_COMMANDS_CACHE_TTL_MS) { return cachedList } }; commandLoadJobs[botId]?.let { inflight -> if (inflight.isActive) return inflight.await() } }; val job = scope.async { val list = api.call<CommandsResp>("/api/bots/${encodeURIComponent(botId)}/commands").commands.orEmpty(); commandsCache[botId] = android.os.SystemClock.elapsedRealtime() to list; list }; commandLoadJobs[botId] = job; return try { job.await() } finally { if (commandLoadJobs[botId] === job) { commandLoadJobs.remove(botId) } } }
internal suspend fun PebbleStore.fetchMentionsImpl(botId: String, query: String): List<MentionCandidate> = api.call<MentionsResp>("/api/bots/${encodeURIComponent(botId)}/mentions?q=${encodeURIComponent(query)}").items.orEmpty()
internal fun historySearchPath(botId: String, query: String, limit: Int = 50, maxChars: Int = 160): String =
    "/api/bots/${encodeURIComponent(botId)}/history?query=${encodeURIComponent(query)}&limit=$limit&maxChars=$maxChars"
internal suspend fun PebbleStore.searchHistoryImpl(botId: String, query: String): List<HistoryHit> { if (baseURL.isEmpty() || query.isBlank()) return emptyList(); return api.call<HistorySearchResp>(historySearchPath(botId, query.trim())).hits.orEmpty() }
internal suspend fun PebbleStore.uploadAttachmentImpl(botId: String, bytes: ByteArray, filename: String, mimeType: String, onProgress: ((Int) -> Unit)? = null): InboundAttachmentResponse {
    return try {
        api.uploadAttachmentSmart(botId, bytes, filename, mimeType, onProgress)
    } catch (e: Throwable) {
        if (e is kotlinx.coroutines.CancellationException) throw e
        if (isRetryableUploadError(e) && activeServer != null && !isEphemeralSession) {
            if (runSilentReconnectOnce(e as? HubException)) {
                return api.uploadAttachmentSmart(botId, bytes, filename, mimeType, onProgress)
            }
        }
        throw e
    }
}
internal suspend fun PebbleStore.deleteStagedAttachmentImpl(botId: String, attachmentId: String) = api.deleteStagedAttachment(botId, attachmentId)
internal suspend fun PebbleStore.sendMessageRawImpl(botId: String, text: String, mediaIds: List<String> = emptyList(), mode: String? = null, replyTo: MessageReplyTo? = null, clientMsgId: String? = null): TextResp {
    waitForSilentReconnectIfNeeded()
    if (!isConnected || baseURL.isEmpty()) { throw HubException(t(if (connState == ConnState.CONNECTING) "connectingHost" else "connFailed")) }
    val effectiveClientMsgId = clientMsgId?.trim()?.takeIf { it.isNotEmpty() } ?: "cmsg_${java.util.UUID.randomUUID().toString().lowercase()}"
    val body = mutableMapOf<String, Any?>("message" to text, "source" to "mobile", "async" to true, "clientMsgId" to effectiveClientMsgId)
    if (mediaIds.isNotEmpty()) body["mediaIds"] = mediaIds
    if (!mode.isNullOrBlank()) body["mode"] = mode
    if (replyTo != null && replyTo.messageId.isNotBlank()) { body["replyTo"] = replyTo.toBodyMap() }
    val path = "/api/bots/${encodeURIComponent(botId)}/message"
    return api.call<TextResp>(path, method = "POST", body = body, sendTimeout = true)
}
internal suspend fun PebbleStore.sendMessageImpl(botId: String, text: String, mediaIds: List<String> = emptyList(), mode: String? = null, replyTo: MessageReplyTo? = null, clientMsgId: String? = null): String? {
    val d = sendMessageRawImpl(botId = botId, text = text, mediaIds = mediaIds, mode = mode, replyTo = replyTo, clientMsgId = clientMsgId)
    val trimmed = text.trim()
    if ((trimmed in listOf("/bots", "/status", "/reset", "/clear", "/mode", "/project") || trimmed.startsWith("/mode ") || trimmed.startsWith("/project ")) && !d.text.isNullOrEmpty()) { pushIncoming(botId, ChatMessage(id = "cmd_${System.currentTimeMillis()}", botId = botId, role = "system", from = "command", text = d.text, notice = d.notice, createdAt = Instant.now().toString())) }
    if (trimmed == "/reset" || trimmed == "/clear" || trimmed.startsWith("/mode ") || trimmed.startsWith("/project ")) refreshBots(); return d.appliedMode
}
internal suspend fun PebbleStore.forwardMessageImpl(
    sourceBotId: String,
    messageId: String,
    targetBotId: String,
    note: String? = null,
    mediaIds: List<String> = emptyList(),
    mode: String? = null,
    clientMsgId: String? = null,
): ForwardMessageResp {
    waitForSilentReconnectIfNeeded()
    if (!isConnected || baseURL.isEmpty()) { throw HubException(t(if (connState == ConnState.CONNECTING) "connectingHost" else "connFailed")) }
    val effectiveClientMsgId = clientMsgId?.trim()?.takeIf { it.isNotEmpty() } ?: "cmsg_${java.util.UUID.randomUUID().toString().lowercase()}"
    val body = mutableMapOf<String, Any?>(
        "targetBotId" to targetBotId,
        "source" to "mobile",
        "async" to true,
        "clientMsgId" to effectiveClientMsgId,
    )
    val cleanNote = note?.trim().orEmpty()
    if (cleanNote.isNotEmpty()) body["note"] = cleanNote
    if (mediaIds.isNotEmpty()) body["mediaIds"] = mediaIds
    if (!mode.isNullOrBlank()) body["mode"] = mode
    val path = "/api/bots/${encodeURIComponent(sourceBotId)}/messages/${encodeURIComponent(messageId)}/forward"
    return api.call<ForwardMessageResp>(path, method = "POST", body = body, sendTimeout = true)
}
internal suspend fun PebbleStore.forwardMessagesImpl(
    sourceBotId: String,
    messageIds: List<String>,
    targetBotId: String,
    note: String? = null,
    mediaIds: List<String> = emptyList(),
    mode: String? = null,
    clientMsgId: String? = null,
): ForwardMessageResp {
    waitForSilentReconnectIfNeeded()
    if (!isConnected || baseURL.isEmpty()) { throw HubException(t(if (connState == ConnState.CONNECTING) "connectingHost" else "connFailed")) }
    val effectiveClientMsgId = clientMsgId?.trim()?.takeIf { it.isNotEmpty() } ?: "cmsg_${java.util.UUID.randomUUID().toString().lowercase()}"
    val body = mutableMapOf<String, Any?>(
        "messageIds" to messageIds,
        "targetBotId" to targetBotId,
        "source" to "mobile",
        "async" to true,
        "clientMsgId" to effectiveClientMsgId,
    )
    val cleanNote = note?.trim().orEmpty()
    if (cleanNote.isNotEmpty()) body["note"] = cleanNote
    if (mediaIds.isNotEmpty()) body["mediaIds"] = mediaIds
    if (!mode.isNullOrBlank()) body["mode"] = mode
    val path = "/api/bots/${encodeURIComponent(sourceBotId)}/messages/forward"
    return api.call<ForwardMessageResp>(path, method = "POST", body = body, sendTimeout = true)
}
internal suspend fun PebbleStore.deleteBotQueueItemImpl(botId: String, itemId: Long) {
    val deletedCid = botById(botId)?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    api.rawText("/api/bots/${encodeURIComponent(botId)}/queue/$itemId", method = "DELETE")
    retireBotOutboxByQueueId(botId, itemId, deletedCid)
    val idx = botIndexOf(botId)
    if (idx >= 0) {
        val curBot = bots[idx]
        val curQ = curBot.queuedItems
        if (!curQ.isNullOrEmpty() && curQ.any { it.id == itemId }) {
            val nextQ = curQ.filterNot { it.id == itemId }
            val list = bots.toMutableList()
            list[idx] = curBot.copy(queuedItems = nextQ, queued = nextQ.size)
            bots = list
        }
    }
}
internal suspend fun PebbleStore.updateBotQueueItemImpl(botId: String, itemId: Long, text: String) {
    val editedCid = botById(botId)?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    api.rawText("/api/bots/${encodeURIComponent(botId)}/queue/$itemId", method = "PATCH", body = mapOf("text" to text))
    updateBotOutboxTextByQueueId(botId, itemId, editedCid, text)
    val idx = botIndexOf(botId)
    if (idx >= 0) {
        val curBot = bots[idx]
        val curQ = curBot.queuedItems
        if (!curQ.isNullOrEmpty() && curQ.any { it.id == itemId }) {
            val nextQ = curQ.map { if (it.id == itemId) it.copy(text = text) else it }
            val list = bots.toMutableList()
            list[idx] = curBot.copy(queuedItems = nextQ)
            bots = list
        }
    }
}
internal suspend fun PebbleStore.steerBotQueueItemImpl(botId: String, itemId: Long): String? {
    val steeredCid = botById(botId)?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    val resp = api.call<TextResp>("/api/bots/${encodeURIComponent(botId)}/queue/$itemId/steer", method = "POST")
    if (resp.appliedMode?.trim()?.lowercase() == "queued_front") {
        updateBotOutboxAppliedModeByQueueId(botId, itemId, steeredCid, "queued_front")
    }
    return resp.appliedMode
}
internal suspend fun PebbleStore.resumeBotQueueImpl(botId: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/queue/resume", method = "POST") }
internal suspend fun PebbleStore.loadWakeupsImpl(targetKind: String, targetId: String, status: String = "pending"): List<DeferredWakeup> {
    val list = api.listWakeups(targetKind = targetKind, targetId = targetId, status = status)
    applyWakeupsUpdate(targetKind, targetId, list)
    return list
}
internal suspend fun PebbleStore.createWakeupImpl(
    targetKind: String,
    targetId: String,
    waitTargets: List<WakeupWaitTarget> = emptyList(),
    waitMode: String = "all",
    fireAt: String? = null,
    timeoutAt: String? = null,
    prompt: String,
    passSummary: Boolean = true,
): DeferredWakeup {
    val body = buildMap<String, Any?> {
        put("targetKind", targetKind)
        put("targetId", targetId)
        put("prompt", prompt)
        put("passSummary", passSummary)
        if (waitTargets.isNotEmpty()) {
            put("waitTargets", waitTargets.map { t ->
                buildMap<String, Any?> {
                    put("kind", t.kind)
                    put("id", t.id)
                    if (t.label.isNotBlank()) put("label", t.label)
                    if (t.botId.isNotBlank()) put("botId", t.botId)
                }
            })
            put("waitMode", waitMode.ifBlank { "all" })
        }
        if (!fireAt.isNullOrBlank()) put("fireAt", fireAt)
        if (!timeoutAt.isNullOrBlank()) put("timeoutAt", timeoutAt)
    }
    val created = api.createWakeup(body)
    val cur = pendingWakeupsFor(targetKind, targetId)
    if (cur.none { it.id == created.id }) {
        applyWakeupsUpdate(targetKind, targetId, cur + created)
    }
    return created
}
internal suspend fun PebbleStore.fireWakeupNowImpl(id: String, targetKind: String? = null, targetId: String? = null): DeferredWakeup {
    val updated = api.fireWakeupNow(id)
    val kind = targetKind?.takeIf { it.isNotBlank() } ?: updated.targetKind
    val tid = targetId?.takeIf { it.isNotBlank() } ?: updated.targetId
    if (kind.isNotBlank() && tid.isNotBlank()) {
        applyWakeupsUpdate(kind, tid, pendingWakeupsFor(kind, tid).filterNot { it.id == id })
    }
    return updated
}
internal suspend fun PebbleStore.cancelWakeupImpl(id: String, targetKind: String? = null, targetId: String? = null) {
    api.cancelWakeup(id)
    if (!targetKind.isNullOrBlank() && !targetId.isNullOrBlank()) {
        applyWakeupsUpdate(targetKind, targetId, pendingWakeupsFor(targetKind, targetId).filterNot { it.id == id })
    } else {
        for (k in wakeups.keys.toList()) {
            val cur = wakeups[k] ?: continue
            if (cur.any { it.id == id }) {
                val parts = k.split(":", limit = 2)
                if (parts.size == 2) {
                    applyWakeupsUpdate(parts[0], parts[1], cur.filterNot { it.id == id })
                }
            }
        }
    }
}
internal suspend fun PebbleStore.interruptBotImpl(botId: String): Boolean = api.call<InterruptResp>("/api/bots/${encodeURIComponent(botId)}/interrupt", method = "POST").interrupted == true
internal suspend fun PebbleStore.resetBotImpl(botId: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/reset", method = "POST"); messageWindows.remove(botId); detachedNewCount.remove(botId); refreshBots() }
internal suspend fun PebbleStore.rotateBotImpl(botId: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/rotate", method = "POST", body = mapOf("handoffNote" to "", "defer" to false)); refreshBots() }
internal suspend fun PebbleStore.botDetailImpl(botId: String): BotStatus = api.call("/api/bots/${encodeURIComponent(botId)}")
internal suspend fun PebbleStore.createBotImpl(body: Map<String, Any?>): BotStatus { val st = api.call<BotStatus>("/api/bots", method = "POST", body = body); if (botIndexOf(st.id) < 0) bots = bots + st; scheduleBotSnapshotPersist(); return st }
internal suspend fun PebbleStore.createBotImpl(req: CreateBotRequest): BotStatus { val st = api.createBot(req); if (botIndexOf(st.id) < 0) bots = bots + st; scheduleBotSnapshotPersist(); return st }
internal suspend fun PebbleStore.updateBotImpl(botId: String, body: Map<String, Any?>): BotStatus { val st = api.call<BotStatus>("/api/bots/${encodeURIComponent(botId)}", method = "PATCH", body = body); resolveBotOutboxFromQueuedItems(st.id, st.queuedItems); val idx = botIndexOf(st.id); if (idx >= 0) { val list = bots.toMutableList(); list[idx] = st; bots = list }; scheduleBotSnapshotPersist(); return st }
internal suspend fun PebbleStore.updateBotImpl(botId: String, update: BotUpdate): BotStatus = updateBotImpl(botId, update.toBodyMap()); internal suspend fun PebbleStore.updateBotAllowedProjectsImpl(botId: String, allowedProjects: List<String>): BotStatus = updateBotImpl(botId, BotUpdate(allowedProjects = allowedProjects))
fun applyBotSessionContextPatch(payload: MutableMap<String, Any?>, existing: SessionContextConfig?, recentMessagesInput: String) {
    val trimmed = recentMessagesInput.trim()
    val hasOtherOverrides = existing != null && (
        existing.autoRotate != null ||
            !existing.harnessAutoRotate.isNullOrEmpty() ||
            existing.minRotateTokens != null ||
            existing.seedMaxChars != null ||
            existing.fallbackTtlSec != null ||
            !existing.harnessDefaultTtlSec.isNullOrEmpty() ||
            existing.showContextStats != null ||
            existing.contextWindowTokens != null ||
            existing.autoCompactThresholdPct != null
        )
    fun copyOtherOverrides(dst: MutableMap<String, Any?>, src: SessionContextConfig?) {
        if (src == null) return
        src.autoRotate?.let { dst["autoRotate"] = it }
        src.harnessAutoRotate?.takeIf { it.isNotEmpty() }?.let { dst["harnessAutoRotate"] = it }
        src.minRotateTokens?.let { dst["minRotateTokens"] = it }
        src.seedMaxChars?.let { dst["seedMaxChars"] = it }
        src.fallbackTtlSec?.let { dst["fallbackTtlSec"] = it }
        src.harnessDefaultTtlSec?.takeIf { it.isNotEmpty() }?.let { dst["harnessDefaultTtlSec"] = it }
        src.showContextStats?.let { dst["showContextStats"] = it }
        src.contextWindowTokens?.let { dst["contextWindowTokens"] = it }
        src.autoCompactThresholdPct?.let { dst["autoCompactThresholdPct"] = it }
    }
    if (trimmed.isEmpty()) { if (existing?.recentMessages != null) { if (hasOtherOverrides) { val kept = mutableMapOf<String, Any?>(); copyOtherOverrides(kept, existing); payload["sessionContext"] = kept } else { payload["clearSessionContext"] = true } }; return }
    val parsed = trimmed.toIntOrNull()?.coerceIn(0, 100) ?: return; val next = mutableMapOf<String, Any?>("recentMessages" to parsed); copyOtherOverrides(next, existing)
    payload["sessionContext"] = next
}
internal suspend fun PebbleStore.deleteBotImpl(botId: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}", method = "DELETE"); removeBotState(botId); runCatching { loadTrashedBotsImpl() } }
internal suspend fun PebbleStore.loadTrashedBotsImpl(): List<TrashedBotSummary> { val resp = api.call<TrashedBotsResp>("/api/bots/trash"); trashedBots = resp.bots; return resp.bots }
internal suspend fun PebbleStore.restoreTrashedBotImpl(botId: String): BotStatus { val st = api.call<BotStatus>("/api/bots/trash/${encodeURIComponent(botId)}/restore", method = "POST"); val idx = botIndexOf(st.id); bots = if (idx >= 0) { bots.toMutableList().also { it[idx] = st } } else { bots + st }; trashedBots = trashedBots.filterNot { it.id == botId }; scheduleBotSnapshotPersist(); return st }
internal suspend fun PebbleStore.purgeTrashedBotImpl(botId: String) { api.rawText("/api/bots/trash/${encodeURIComponent(botId)}", method = "DELETE"); trashedBots = trashedBots.filterNot { it.id == botId } }
internal val PebbleStore.totalRoutineErrors: Int
    get() = bots.sumOf { it.routineErrorCount }
internal fun PebbleStore.syncBotRoutineErrorCount(botId: String) { val idx = botIndexOf(botId); if (idx < 0) return; val items = routines[botId].orEmpty(); val count = items.count { rt -> rt.enabled != false && rt.isErrorActive }; if (bots[idx].routineErrorCount != count) { bots = bots.toMutableList().also { it[idx] = it[idx].copy(routineErrorCount = count) } } }
internal suspend fun PebbleStore.fetchRoutinesImpl(botId: String): List<RoutineItem> { val list = api.call<RoutinesResp>("/api/bots/${encodeURIComponent(botId)}/routines").routines.orEmpty().map { item -> if (item.botId.isNullOrBlank()) item.copy(botId = botId) else item }; routines[botId] = list; syncBotRoutineErrorCount(botId); return list }
internal suspend fun PebbleStore.fetchAllRoutinesImpl(): List<RoutineItem> { return try { val list = api.call<RoutinesResp>("/api/routines").routines.orEmpty(); val grouped = LinkedHashMap<String, MutableList<RoutineItem>>(); for (b in bots) { grouped[b.id] = mutableListOf() }; for (item in list) { val bid = item.botId?.trim().orEmpty(); if (bid.isEmpty()) continue; grouped.getOrPut(bid) { mutableListOf() }.add(item) }; for ((bid, items) in grouped) { routines[bid] = items; syncBotRoutineErrorCount(bid) }; list } catch (e: HubException) { if (!e.isUnsupportedCapability) throw e; val all = mutableListOf<RoutineItem>(); for (b in bots) { runCatching { fetchRoutines(b.id) }.onSuccess { all.addAll(it) } }; all } }
internal suspend fun PebbleStore.createRoutineImpl(botId: String, body: Map<String, Any?>) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines", method = "POST", body = body); fetchRoutines(botId) }
internal suspend fun PebbleStore.updateRoutineImpl(botId: String, rid: String, body: Map<String, Any?>) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rid)}", method = "PATCH", body = body); fetchRoutines(botId) }
internal suspend fun PebbleStore.deleteRoutineImpl(botId: String, rid: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rid)}", method = "DELETE"); fetchRoutines(botId) }
internal suspend fun PebbleStore.runRoutineImpl(botId: String, rid: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rid)}/run?async=1", method = "POST"); fetchRoutines(botId) }
internal suspend fun PebbleStore.ackRoutineErrorImpl(botId: String, rid: String, clear: Boolean = false) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(rid)}/ack-error", method = "POST", body = if (clear) mapOf("clear" to true) else emptyMap<String, Any?>()); fetchRoutines(botId) }
internal suspend fun PebbleStore.ackAllRoutineErrorsImpl(botId: String) { api.rawText("/api/bots/${encodeURIComponent(botId)}/routines/ack-errors", method = "POST", body = emptyMap<String, Any?>()); fetchRoutines(botId) }
internal suspend fun PebbleStore.fetchRoutineRunsImpl(botId: String, rid: String, limit: Int = 6): List<RoutineRun> =
    api.call<RunsResp>("/api/bots/${encodeURIComponent(botId)}/routine-runs?routineId=${encodeURIComponent(rid)}&limit=$limit").runs.orEmpty()
internal fun PebbleStore.hydrateTaskLiveState(task: BotTask) { if (task.status == "running") { val lt = task.liveText.orEmpty(); if (lt.isNotEmpty() && lt.length >= (taskStreamText[task.id]?.length ?: 0)) { taskStreamText[task.id] = lt } } }
internal fun upsertBotTaskOrdered(current: List<BotTask>, task: BotTask): List<BotTask> {
    fun taskEpochMs(t: BotTask): Long = parseIsoInstant(t.createdAt)?.toEpochMilli() ?: Long.MIN_VALUE
    fun comesBefore(a: BotTask, b: BotTask): Boolean {
        val aMs = taskEpochMs(a)
        val bMs = taskEpochMs(b)
        if (aMs != bMs) return aMs > bMs
        return a.id > b.id
    }
    val idx = current.indexOfFirst { it.id == task.id }
    val merged = if (idx >= 0 && task.placement == null && current[idx].placement != null) {
        task.copy(placement = current[idx].placement)
    } else {
        task
    }
    if (idx >= 0 && current[idx] == merged) return current
    val list = ArrayList<BotTask>(current.size + if (idx >= 0) 0 else 1).apply { addAll(current) }
    if (idx >= 0) {
        if (taskEpochMs(current[idx]) == taskEpochMs(merged)) {
            list[idx] = merged
            return list
        }
        list.removeAt(idx)
    }
    var insertAt = list.size
    for (i in list.indices) {
        if (comesBefore(merged, list[i])) {
            insertAt = i
            break
        }
    }
    list.add(insertAt, merged)
    return list
}
internal fun PebbleStore.upsertBotTaskImpl(task: BotTask) {
    syncTaskOutboxFromServerQueue(task.id, task.queuedItems)
    val current = tasks[task.botId].orEmpty()
    val updated = upsertBotTaskOrdered(current, task)
    if (updated === current) {
        hydrateTaskLiveState(task)
        return
    }
    val merged = updated.firstOrNull { it.id == task.id } ?: task
    tasks[task.botId] = updated
    hydrateTaskLiveState(merged)
    cloneActivity.onTaskUpserted(merged)
}
internal suspend fun PebbleStore.fetchBotTasksImpl(botId: String, kind: String? = null, status: String? = null, limit: Int = 50): List<BotTask> {
    val isUnfiltered = kind.isNullOrBlank() && status.isNullOrBlank()
    if (isUnfiltered && limit == 50) { val now = android.os.SystemClock.elapsedRealtime(); val lastAt = tasksFetchedAtMs[botId] ?: 0L; val existing = tasks[botId]; if (existing != null && now - lastAt < BOT_SUBRESOURCE_COALESCE_TTL_MS) { return existing }; taskLoadJobs[botId]?.let { inflight -> if (inflight.isActive) return inflight.await() }; val seq = (taskLoadSeq[botId] ?: 0) + 1; taskLoadSeq[botId] = seq; val job = scope.async { val list = api.call<TasksResp>("/api/bots/${encodeURIComponent(botId)}/tasks?limit=$limit").tasks.orEmpty(); if (taskLoadSeq[botId] == seq) { tasksFetchedAtMs[botId] = android.os.SystemClock.elapsedRealtime(); list.forEach { syncTaskOutboxFromServerQueue(it.id, it.queuedItems) }; tasks[botId] = list; list.forEach { hydrateTaskLiveState(it) }; cloneActivity.syncTasksForBot(botId, list); syncBackgroundService() }; list }; taskLoadJobs[botId] = job; return try { job.await() } finally { if (taskLoadJobs[botId] === job) { taskLoadJobs.remove(botId) } } }
    val params = mutableListOf("limit=$limit"); if (!kind.isNullOrBlank()) params.add("kind=${encodeURIComponent(kind)}"); if (!status.isNullOrBlank()) params.add("status=${encodeURIComponent(status)}"); return api.call<TasksResp>("/api/bots/${encodeURIComponent(botId)}/tasks?${params.joinToString("&")}").tasks.orEmpty()
}
internal suspend fun PebbleStore.spawnBotTaskImpl(botId: String, title: String? = null, prompt: String, kind: String = "worker", deviceId: String = "local", harness: String? = null, model: String? = null, permissionMode: String? = null, workdir: String? = null, delivery: String = "receipt"): BotTask { val body = mutableMapOf<String, Any?>("prompt" to prompt, "kind" to kind.ifBlank { "worker" }, "deviceId" to deviceId.ifBlank { "local" }, "delivery" to delivery.ifBlank { "receipt" }); title?.trim()?.takeIf { it.isNotEmpty() }?.let { body["title"] = it }; harness?.trim()?.takeIf { it.isNotEmpty() }?.let { body["harness"] = it }; model?.trim()?.takeIf { it.isNotEmpty() }?.let { body["model"] = it }; permissionMode?.trim()?.takeIf { it.isNotEmpty() }?.let { body["permissionMode"] = it }; workdir?.trim()?.takeIf { it.isNotEmpty() }?.let { body["workdir"] = it }; val created = api.call<BotTask>("/api/bots/${encodeURIComponent(botId)}/tasks", method = "POST", body = body); upsertBotTask(created); return created }
internal fun mergeTaskEventsBySeq(existing: List<BotTaskEvent>, incoming: List<BotTaskEvent>): List<BotTaskEvent> {
    if (incoming.isEmpty()) return existing
    if (existing.isEmpty()) {
        var monotonic = true
        for (i in 1 until incoming.size) {
            if (incoming[i].seq <= incoming[i - 1].seq) { monotonic = false; break }
        }
        if (monotonic) return incoming
    } else {
        var prevSeq = existing[existing.lastIndex].seq
        var monotonicTail = true
        for (i in 0 until incoming.size) {
            val s = incoming[i].seq
            if (s <= prevSeq) { monotonicTail = false; break }
            prevSeq = s
        }
        if (monotonicTail) {
            return ArrayList<BotTaskEvent>(existing.size + incoming.size).apply {
                addAll(existing)
                addAll(incoming)
            }
        }
    }
    val bySeq = LinkedHashMap<Long, BotTaskEvent>(existing.size + incoming.size)
    for (ev in existing) { bySeq[ev.seq] = ev }
    for (ev in incoming) { bySeq[ev.seq] = ev }
    return bySeq.values.sortedBy { it.seq }
}
internal fun mergeRipplePostsBySeq(existing: List<RipplePost>, incoming: List<RipplePost>): List<RipplePost> {
    if (incoming.isEmpty()) return existing
    if (existing.isEmpty()) {
        var monotonic = true
        for (i in 1 until incoming.size) {
            if (incoming[i].seq <= incoming[i - 1].seq) { monotonic = false; break }
        }
        if (monotonic) return incoming
    } else {
        var prevSeq = existing[existing.lastIndex].seq
        var monotonicTail = true
        for (i in 0 until incoming.size) {
            val s = incoming[i].seq
            if (s <= prevSeq) { monotonicTail = false; break }
            prevSeq = s
        }
        if (monotonicTail) {
            return ArrayList<RipplePost>(existing.size + incoming.size).apply {
                addAll(existing)
                addAll(incoming)
            }
        }
    }
    val merged = ArrayList<RipplePost>(existing.size + incoming.size).apply { addAll(existing) }
    val seen = HashSet<Long>(maxOf(16, (existing.size + incoming.size) * 2))
    for (p in existing) { seen.add(p.seq) }
    for (p in incoming) { if (seen.add(p.seq)) merged.add(p) }
    merged.sortBy { it.seq }
    return merged
}
internal suspend fun PebbleStore.fetchTaskEventsImpl(taskId: String, afterSeq: Long = 0L, limit: Int = 200): List<BotTaskEvent> {
    val qs = buildString { append("?limit=").append(limit); if (afterSeq > 0L) append("&afterSeq=").append(afterSeq); append("&excludeChunks=1") }
    val incoming = api.call<TaskEventsResp>("/api/tasks/${encodeURIComponent(taskId)}/events$qs").events.orEmpty(); val maxIncomingSeq = incoming.maxOfOrNull { it.seq } ?: 0L
    if (afterSeq <= 0L) { val trailingSse = taskEvents[taskId].orEmpty().filter { ev -> ev.eventType == "tool_use" && ev.seq > maxIncomingSeq }; val merged = if (trailingSse.isEmpty()) { incoming } else { (incoming + trailingSse).sortedBy { it.seq } }; taskEvents[taskId] = merged; if (maxIncomingSeq > 0L) taskFetchedSeq[taskId] = maxIncomingSeq; reconcileTaskOutbox(taskId, merged); return merged }
    if (incoming.isNotEmpty()) { val next = mergeTaskEventsBySeq(taskEvents[taskId].orEmpty(), incoming); taskEvents[taskId] = next; if (maxIncomingSeq > (taskFetchedSeq[taskId] ?: 0L)) { taskFetchedSeq[taskId] = maxIncomingSeq }; reconcileTaskOutbox(taskId, next) }
    return taskEvents[taskId].orEmpty()
}
internal suspend fun PebbleStore.sendToTaskImpl(taskId: String, message: String, mediaIds: List<String> = emptyList(), mode: String? = null, clientMsgId: String? = null): BotTask {
    if (!isConnected || baseURL.isEmpty()) { throw HubException(t(if (connState == ConnState.CONNECTING) "connectingHost" else "connFailed")) }
    val body = mutableMapOf<String, Any?>("message" to message)
    if (mediaIds.isNotEmpty()) { body["mediaIds"] = mediaIds }
    if (!mode.isNullOrBlank()) { body["mode"] = mode }
    if (!clientMsgId.isNullOrBlank()) { body["clientMsgId"] = clientMsgId }
    val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/send", method = "POST", body = body, sendTimeout = true)
    upsertBotTask(updated)
    return updated
}
internal suspend fun PebbleStore.deleteTaskQueueItemImpl(taskId: String, itemId: Long): BotTask {
    val deletedCid = tasks.values.asSequence().flatten().firstOrNull { it.id == taskId }?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/queue/$itemId", method = "DELETE")
    retireTaskOutboxByQueueId(taskId, itemId, deletedCid)
    upsertBotTask(updated)
    return updated
}
internal suspend fun PebbleStore.updateTaskQueueItemImpl(taskId: String, itemId: Long, text: String): BotTask {
    val existingCid = tasks.values.asSequence().flatten().firstOrNull { it.id == taskId }?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    val res = api.call<TaskQueueUpdateResp>("/api/tasks/${encodeURIComponent(taskId)}/queue/$itemId", method = "PATCH", body = mapOf("text" to text))
    val resolvedCid = existingCid ?: res.task.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    updateTaskOutboxTextByQueueId(taskId, itemId, resolvedCid, text)
    upsertBotTask(res.task)
    return res.task
}
internal suspend fun PebbleStore.steerTaskQueueItemImpl(taskId: String, itemId: Long): BotTask {
    val existingCid = tasks.values.asSequence().flatten().firstOrNull { it.id == taskId }?.queuedItems?.firstOrNull { it.id == itemId }?.clientMsgId
    val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/queue/$itemId/steer", method = "POST")
    if (updated.appliedMode?.trim()?.lowercase() == "queued_front") {
        updateTaskOutboxAppliedModeByQueueId(taskId, itemId, existingCid, "queued_front")
    }
    upsertBotTask(updated)
    return updated
}
internal suspend fun PebbleStore.resumeTaskQueueImpl(taskId: String): BotTask { val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/queue/resume", method = "POST"); upsertBotTask(updated); return updated }
internal suspend fun PebbleStore.updateTaskImpl(taskId: String, patch: Map<String, Any?>): BotTask { val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}", method = "PATCH", body = patch); upsertBotTask(updated); return updated }
internal suspend fun PebbleStore.cancelTaskImpl(taskId: String): BotTask { val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/cancel", method = "POST"); upsertBotTask(updated); taskTools.remove(taskId); return updated }
internal suspend fun PebbleStore.keepWaitingTaskImpl(taskId: String): BotTask { val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/keep-waiting", method = "POST"); upsertBotTask(updated); return updated }
internal suspend fun PebbleStore.redispatchTaskImpl(taskId: String): BotTask { val spawned = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/redispatch", method = "POST"); upsertBotTask(spawned); return spawned }
internal suspend fun PebbleStore.resumeInterruptedTaskImpl(taskId: String): BotTask { val updated = api.call<BotTask>("/api/tasks/${encodeURIComponent(taskId)}/resume", method = "POST"); upsertBotTask(updated); return updated }
internal suspend fun PebbleStore.fetchTaskDiffImpl(taskId: String): TaskDiffResult { return api.call("/api/tasks/${encodeURIComponent(taskId)}/diff") }
internal suspend fun PebbleStore.rollbackTaskImpl(taskId: String, removeWorktree: Boolean = false): TaskRollbackResult { return api.call("/api/tasks/${encodeURIComponent(taskId)}/rollback", method = "POST", body = mapOf("removeWorktree" to removeWorktree)) }
internal suspend fun PebbleStore.landTaskImpl(taskId: String, removeWorktree: Boolean = false): TaskLandResult { return api.call("/api/tasks/${encodeURIComponent(taskId)}/land", method = "POST", body = mapOf("removeWorktree" to removeWorktree)) }
internal fun PebbleStore.upsertRippleImpl(ripple: Ripple) {
    val current = ripples[ripple.botId].orEmpty()
    val idx = current.indexOfFirst { it.id == ripple.id }
    if (idx >= 0 && current[idx] == ripple) return
    val list = ArrayList<Ripple>(current.size + if (idx >= 0) 0 else 1).apply { addAll(current) }
    if (idx >= 0) { list[idx] = ripple } else { list.add(0, ripple) }
    ripples[ripple.botId] = list
}
internal suspend fun PebbleStore.fetchBotRipplesImpl(botId: String, status: String? = null, limit: Int = 30): List<Ripple> {
    val isUnfiltered = status.isNullOrBlank()
    if (isUnfiltered && limit == 30) { val now = android.os.SystemClock.elapsedRealtime(); val lastAt = ripplesFetchedAtMs[botId] ?: 0L; val existing = ripples[botId]; if (existing != null && now - lastAt < BOT_SUBRESOURCE_COALESCE_TTL_MS) { return existing }; rippleLoadJobs[botId]?.let { inflight -> if (inflight.isActive) return inflight.await() }; val seq = (rippleLoadSeq[botId] ?: 0) + 1; rippleLoadSeq[botId] = seq; val job = scope.async { val list = api.call<RipplesResp>("/api/bots/${encodeURIComponent(botId)}/ripples?limit=$limit").ripples.orEmpty(); if (rippleLoadSeq[botId] == seq) { ripplesFetchedAtMs[botId] = android.os.SystemClock.elapsedRealtime(); ripples[botId] = list }; list }; rippleLoadJobs[botId] = job; return try { job.await() } finally { if (rippleLoadJobs[botId] === job) { rippleLoadJobs.remove(botId) } } }
    val params = mutableListOf("limit=$limit"); if (!status.isNullOrBlank()) params.add("status=${encodeURIComponent(status)}"); return api.call<RipplesResp>("/api/bots/${encodeURIComponent(botId)}/ripples?${params.joinToString("&")}").ripples.orEmpty()
}
internal suspend fun PebbleStore.fetchRippleImpl(rippleId: String): Ripple { val r = api.call<Ripple>("/api/ripples/${encodeURIComponent(rippleId)}"); upsertRipple(r); return r }
internal suspend fun PebbleStore.updateRippleImpl(rippleId: String, title: String? = null, status: String? = null, cleanupWorktrees: Boolean? = null): Ripple { val body = mutableMapOf<String, Any?>(); if (title != null) body["title"] = title; if (status != null) body["status"] = status; if (cleanupWorktrees != null) body["cleanupWorktrees"] = cleanupWorktrees; val updated = api.call<Ripple>("/api/ripples/${encodeURIComponent(rippleId)}", method = "PATCH", body = body); upsertRipple(updated); return updated }
internal suspend fun PebbleStore.addRippleMembersImpl(rippleId: String, body: Map<String, Any?>): List<BotTask> { val members = api.call<RippleMembersResp>("/api/ripples/${encodeURIComponent(rippleId)}/members", method = "POST", body = body).members.orEmpty(); members.forEach { upsertBotTask(it) }; return members }
internal suspend fun PebbleStore.fetchRipplePostsImpl(rippleId: String, afterSeq: Long = 0L, limit: Int = 300): List<RipplePost> { val qs = buildString { append("?limit=").append(limit); if (afterSeq > 0L) append("&afterSeq=").append(afterSeq) }; val incoming = api.call<RipplePostsResp>("/api/ripples/${encodeURIComponent(rippleId)}/posts$qs").posts.orEmpty(); if (afterSeq <= 0L) { ripplePosts[rippleId] = incoming; return incoming }; if (incoming.isNotEmpty()) { ripplePosts[rippleId] = mergeRipplePostsBySeq(ripplePosts[rippleId].orEmpty(), incoming) }; return ripplePosts[rippleId].orEmpty() }
internal suspend fun PebbleStore.postRippleBoardImpl(rippleId: String, body: String, authorKind: String = "user", authorAlias: String = "user"): RipplePost { val post = api.call<RipplePost>("/api/ripples/${encodeURIComponent(rippleId)}/posts", method = "POST", body = mapOf("authorKind" to authorKind, "authorAlias" to authorAlias, "body" to body), sendTimeout = true); val existing = ripplePosts[rippleId].orEmpty(); val merged = mergeRipplePostsBySeq(existing, listOf(post)); if (merged !== existing) { ripplePosts[rippleId] = merged }; return post }
internal suspend fun PebbleStore.switchRippleMemberModelImpl(rippleId: String, alias: String, harness: String? = null, model: String? = null, reason: String? = null): BotTask { val body = mutableMapOf<String, Any?>(); harness?.trim()?.takeIf { it.isNotEmpty() }?.let { body["harness"] = it }; model?.trim()?.takeIf { it.isNotEmpty() }?.let { body["model"] = it }; reason?.trim()?.takeIf { it.isNotEmpty() }?.let { body["reason"] = it }; val updated = api.call<BotTask>("/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/model", method = "POST", body = body); upsertBotTask(updated); return updated }
internal suspend fun PebbleStore.landRippleMemberImpl(rippleId: String, alias: String, removeWorktree: Boolean = false): TaskLandResult { return api.call("/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/land", method = "POST", body = mapOf("removeWorktree" to removeWorktree)) }
internal suspend fun PebbleStore.retireRippleMemberImpl(rippleId: String, alias: String, force: Boolean = false): BotTask { val updated = api.call<BotTask>("/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/retire", method = "POST", body = mapOf("force" to force)); upsertBotTask(updated); return updated }
