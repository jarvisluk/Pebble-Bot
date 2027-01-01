package ai.pebble.android.data
import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.async; import kotlinx.coroutines.awaitAll; import kotlinx.coroutines.coroutineScope; import kotlinx.coroutines.withContext; import kotlinx.serialization.ExperimentalSerializationApi; import kotlinx.serialization.Serializable; import kotlinx.serialization.json.decodeFromStream; import kotlinx.serialization.json.encodeToStream; import java.io.BufferedInputStream; import java.io.BufferedOutputStream; import java.io.File; import java.security.MessageDigest; import java.util.concurrent.ConcurrentHashMap; internal const val MAX_CACHED_CHAT_MESSAGES = 200; private const val MAX_CACHED_CHAT_FILE_BYTES = 10L * 1024L * 1024L; private const val BOT_SNAPSHOT_FILE_NAME = "_bots.json"; private const val MAX_CACHED_SCOPES = 24; private const val MAX_IN_MEMORY_FINGERPRINTS = 256; private const val MAX_IN_MEMORY_READ_CACHE = 32; private const val CACHE_IO_BUFFER_BYTES = 64 * 1024; private const val MAX_SHA256_CACHE_ENTRIES = 1024; private val HEX_CHARS = "0123456789abcdef".toCharArray(); private val sha256Cache = ConcurrentHashMap<String, String>()
@Serializable internal data class CachedBotHistory(val version: Int = 1, val scope: String, val botId: String, val etag: String = "", val updatedAt: Long = 0L, val messages: List<ChatMessage> = emptyList())
@Serializable internal data class CachedBotSnapshot(val version: Int = 1, val scope: String, val updatedAt: Long = 0L, val bots: List<BotStatus> = emptyList(), val last: Map<String, ChatMessage> = emptyMap())
internal fun sanitizeCachedBots(bots: List<BotStatus>): List<BotStatus> {
    var needsSanitize = false
    for (i in bots.indices) {
        val b = bots[i]
        if (b.busy != false || b.compacting || b.queued != 0 || b.liveTurn != null) {
            needsSanitize = true
            break
        }
    }
    if (!needsSanitize) return bots
    return bots.map {
        if (it.busy != false || it.compacting || it.queued != 0 || it.liveTurn != null) {
            it.copy(busy = false, compacting = false, queued = 0, liveTurn = null)
        } else {
            it
        }
    }
}
internal fun shouldShowConnectionGate(hasActiveServer: Boolean, connState: ConnState): Boolean = !hasActiveServer || connState == ConnState.UNAUTHORIZED
internal data class MergedMessagesResult(val messages: List<ChatMessage>, val hasConcurrentDurableChange: Boolean)
internal data class HydratedMessagesResult(val messages: List<ChatMessage>, val dirty: Boolean)
internal fun isSyntheticLocalMessage(msg: ChatMessage): Boolean {
    if (msg.sendStatus != null) return true
    if (msg.role == "system" && (msg.from == "command" || msg.from == "error")) { return true }; val id = msg.id; return id.startsWith("cmd_") ||
        id.startsWith("local-") || id.startsWith("local_") || id.startsWith("command_") || id.startsWith("error_")
}
internal fun prepareMessagesForCache(messages: List<ChatMessage>, limit: Int = MAX_CACHED_CHAT_MESSAGES): List<ChatMessage> {
    if (limit <= 0 || messages.isEmpty()) return emptyList()
    if (messages.size <= limit) {
        var allDurable = true
        for (i in 0 until messages.size) {
            val m = messages[i]
            if (m.id.isEmpty() || isSyntheticLocalMessage(m)) {
                allDurable = false
                break
            }
        }
        if (allDurable) return messages
    }
    val cap = minOf(messages.size, limit)
    val rev = ArrayList<ChatMessage>(cap)
    for (i in messages.size - 1 downTo 0) {
        val m = messages[i]
        if (m.id.isNotEmpty() && !isSyntheticLocalMessage(m)) {
            rev.add(m)
            if (rev.size >= limit) break
        }
    }
    rev.reverse()
    return rev
}
internal fun mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage): ChatMessage {
    val useBotId = incoming.botId.isNullOrEmpty() && !existing.botId.isNullOrEmpty()
    val useSessionId = incoming.sessionId.isNullOrEmpty() && !existing.sessionId.isNullOrEmpty()
    val useTurn = incoming.turn == null && existing.turn != null
    val useFrom = incoming.from.isNullOrEmpty() && !existing.from.isNullOrEmpty()
    val useTo = incoming.to.isNullOrEmpty() && !existing.to.isNullOrEmpty()
    val useText = incoming.text.isNullOrEmpty() && !existing.text.isNullOrEmpty()
    val useMedia = incoming.media.isNullOrEmpty() && !existing.media.isNullOrEmpty()
    val useStage = incoming.stage == null && existing.stage != null
    val useCard = incoming.card == null && existing.card != null
    val useNextSteps = incoming.nextSteps == null && existing.nextSteps != null
    val useReplyTo = incoming.replyTo == null && existing.replyTo != null
    val useForwardedFrom = incoming.forwardedFrom == null && existing.forwardedFrom != null
    val useModelFallback = incoming.modelFallback == null && existing.modelFallback != null
    val useInterrupted = incoming.interrupted == null && existing.interrupted != null
    val useInterruptedReason = incoming.interruptedReason.isNullOrEmpty() && !existing.interruptedReason.isNullOrEmpty()
    val useCreatedAt = incoming.createdAt.isNullOrEmpty() && !existing.createdAt.isNullOrEmpty()
    val useTools = incoming.tools.isNullOrEmpty() && !existing.tools.isNullOrEmpty()
    val useDurationMs = incoming.durationMs == null && existing.durationMs != null
    val useGenerationDurationMs = incoming.generationDurationMs == null && existing.generationDurationMs != null
    val useCostUsd = incoming.costUsd == null && existing.costUsd != null
    val useOutputTokens = incoming.outputTokens == null && existing.outputTokens != null
    val useContextTokens = incoming.contextTokens == null && existing.contextTokens != null
    val useCacheReadTokens = incoming.cacheReadTokens == null && existing.cacheReadTokens != null
    val useCacheWriteTokens = incoming.cacheWriteTokens == null && existing.cacheWriteTokens != null
    val useCacheHitRate = incoming.cacheHitRate == null && existing.cacheHitRate != null
    val useColdReason = incoming.coldReason.isNullOrEmpty() && !existing.coldReason.isNullOrEmpty()
    val useRotation = incoming.rotation == null && existing.rotation != null
    val useSteered = incoming.steered == null && existing.steered != null
    val useBotReadAt = incoming.botReadAt.isNullOrBlank() && !existing.botReadAt.isNullOrBlank()
    val useOriginHost = incoming.originHost.isNullOrEmpty() && !existing.originHost.isNullOrEmpty()
    val useClientMsgId = incoming.clientMsgId.isNullOrEmpty() && !existing.clientMsgId.isNullOrEmpty()
    if (!useBotId && !useSessionId && !useTurn && !useFrom && !useTo && !useText &&
        !useMedia && !useStage && !useCard && !useNextSteps && !useReplyTo && !useForwardedFrom && !useModelFallback && !useInterrupted && !useInterruptedReason && !useCreatedAt &&
        !useTools && !useDurationMs && !useGenerationDurationMs && !useCostUsd && !useOutputTokens &&
        !useContextTokens && !useCacheReadTokens && !useCacheWriteTokens && !useCacheHitRate &&
        !useColdReason && !useRotation && !useSteered && !useBotReadAt && !useOriginHost && !useClientMsgId
    ) {
        return incoming
    }
    return incoming.copy(
        botId = if (useBotId) existing.botId else incoming.botId,
        sessionId = if (useSessionId) existing.sessionId else incoming.sessionId,
        turn = if (useTurn) existing.turn else incoming.turn,
        from = if (useFrom) existing.from else incoming.from,
        to = if (useTo) existing.to else incoming.to,
        text = if (useText) existing.text else incoming.text,
        media = if (useMedia) existing.media else incoming.media,
        stage = if (useStage) existing.stage else incoming.stage,
        card = if (useCard) existing.card else incoming.card,
        nextSteps = if (useNextSteps) existing.nextSteps else incoming.nextSteps,
        replyTo = if (useReplyTo) existing.replyTo else incoming.replyTo,
        forwardedFrom = if (useForwardedFrom) existing.forwardedFrom else incoming.forwardedFrom,
        modelFallback = if (useModelFallback) existing.modelFallback else incoming.modelFallback,
        interrupted = if (useInterrupted) existing.interrupted else incoming.interrupted,
        interruptedReason = if (useInterruptedReason) existing.interruptedReason else incoming.interruptedReason,
        createdAt = if (useCreatedAt) existing.createdAt else incoming.createdAt,
        tools = if (useTools) existing.tools else incoming.tools,
        durationMs = if (useDurationMs) existing.durationMs else incoming.durationMs,
        generationDurationMs = if (useGenerationDurationMs) existing.generationDurationMs else incoming.generationDurationMs,
        costUsd = if (useCostUsd) existing.costUsd else incoming.costUsd,
        outputTokens = if (useOutputTokens) existing.outputTokens else incoming.outputTokens,
        contextTokens = if (useContextTokens) existing.contextTokens else incoming.contextTokens,
        cacheReadTokens = if (useCacheReadTokens) existing.cacheReadTokens else incoming.cacheReadTokens,
        cacheWriteTokens = if (useCacheWriteTokens) existing.cacheWriteTokens else incoming.cacheWriteTokens,
        cacheHitRate = if (useCacheHitRate) existing.cacheHitRate else incoming.cacheHitRate,
        coldReason = if (useColdReason) existing.coldReason else incoming.coldReason,
        rotation = if (useRotation) existing.rotation else incoming.rotation,
        steered = if (useSteered) existing.steered else incoming.steered,
        botReadAt = if (useBotReadAt) existing.botReadAt else incoming.botReadAt,
        originHost = if (useOriginHost) existing.originHost else incoming.originHost,
        clientMsgId = if (useClientMsgId) existing.clientMsgId else incoming.clientMsgId,
    )
}
internal fun insertMessageOrdered(list: MutableList<ChatMessage>, msg: ChatMessage) {
    if (list.isNotEmpty()) {
        val msgInst = parseIsoInstant(msg.createdAt)
        if (msgInst != null) {
            var firstAfter = -1
            for (i in list.size - 1 downTo 0) {
                val otherInst = parseIsoInstant(list[i].createdAt)
                if (otherInst != null) {
                    if (otherInst.isAfter(msgInst)) {
                        firstAfter = i
                    } else {
                        break
                    }
                }
            }
            if (firstAfter >= 0) {
                list.add(firstAfter, msg)
                return
            }
        }
    }
    list.add(msg)
}
internal fun deduplicateDurableMessagesByClientMsgId(messages: List<ChatMessage>): List<ChatMessage> {
    if (messages.size <= 1) return messages
    val seen = HashSet<String>()
    var hasDup = false
    for (m in messages) {
        if (isSyntheticLocalMessage(m)) continue
        val cid = m.clientMsgId?.trim().orEmpty()
        if (cid.isEmpty()) continue
        if (!seen.add(cid)) {
            hasDup = true
            break
        }
    }
    if (!hasDup) return messages
    val indexByCid = HashMap<String, Int>()
    val out = ArrayList<ChatMessage>(messages.size)
    for (m in messages) {
        if (!isSyntheticLocalMessage(m)) {
            val cid = m.clientMsgId?.trim().orEmpty()
            if (cid.isNotEmpty()) {
                val existingPos = indexByCid[cid]
                if (existingPos != null) {
                    val canon = out[existingPos]
                    val nextReadAt = if (canon.botReadAt.isNullOrBlank() && !m.botReadAt.isNullOrBlank()) m.botReadAt else canon.botReadAt
                    val nextSteered = if (canon.steered != true && m.steered == true) true else canon.steered
                    val nextReplyTo = canon.replyTo ?: m.replyTo
                    val nextForwardedFrom = canon.forwardedFrom ?: m.forwardedFrom
                    val nextModelFallback = canon.modelFallback ?: m.modelFallback
                    val nextInterrupted = if (canon.interrupted != true && m.interrupted == true) true else canon.interrupted
                    val nextInterruptedReason = canon.interruptedReason?.takeIf { it.isNotBlank() } ?: m.interruptedReason
                    if (nextReadAt != canon.botReadAt || nextSteered != canon.steered || nextReplyTo != canon.replyTo || nextForwardedFrom != canon.forwardedFrom || nextModelFallback != canon.modelFallback || nextInterrupted != canon.interrupted || nextInterruptedReason != canon.interruptedReason) {
                        out[existingPos] = canon.copy(botReadAt = nextReadAt, steered = nextSteered, replyTo = nextReplyTo, forwardedFrom = nextForwardedFrom, modelFallback = nextModelFallback, interrupted = nextInterrupted, interruptedReason = nextInterruptedReason)
                    }
                    continue
                }
                indexByCid[cid] = out.size
            }
        }
        out.add(m)
    }
    return out
}
internal fun mergeFetchedMessages(
    fetched: List<ChatMessage>,
    current: List<ChatMessage>,
    preFetchIds: Set<String>,
    updatedIds: Set<String> = emptySet(),
    protectedIds: Set<String> = emptySet(),
    protectedClientMsgIds: Set<String> = emptySet(),
    serverSupportsClientMsgIDEcho: Boolean = false,
): MergedMessagesResult {
    val dedupedFetched = deduplicateDurableMessagesByClientMsgId(fetched)
    if (current.isEmpty()) return MergedMessagesResult(dedupedFetched, hasConcurrentDurableChange = false)
    val fetchedIds = HashSet<String>(dedupedFetched.size)
    val fetchedClientIds = HashSet<String>()
    for (m in dedupedFetched) {
        if (m.id.isNotEmpty()) fetchedIds.add(m.id)
        if (!isSyntheticLocalMessage(m)) {
            m.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { fetchedClientIds.add(it) }
        }
    }
    val currentUpdatedById = if (updatedIds.isEmpty()) { emptyMap() } else { buildMap { for (m in current) { if (m.id in updatedIds) put(m.id, m) } } }
    var hasConcurrentDurableChange = false
    val result = ArrayList<ChatMessage>(dedupedFetched.size + 4)
    for (m in dedupedFetched) {
        val newer = currentUpdatedById[m.id]
        if (newer != null) {
            if (newer != m) hasConcurrentDurableChange = true
            result.add(newer)
        } else {
            result.add(m)
        }
    }
    val fallbackMatchedCurrent = if (serverSupportsClientMsgIDEcho) {
        emptySet()
    } else {
        findFallbackMatchedLocalIndices(
            candidates = current,
            serverMessages = result,
            preExistingServerIds = preFetchIds,
        )
    }
    for (i in current.indices) {
        val m = current[i]
        if (m.id.isEmpty() || m.id in fetchedIds) continue
        val isSynthetic = isSyntheticLocalMessage(m)
        val cid = normalizedLocalClientMsgId(m)
        if (cid != null && cid in fetchedClientIds) continue
        if (isSynthetic && i in fallbackMatchedCurrent) continue
        val isProtected = m.id in protectedIds || (cid != null && cid in protectedClientMsgIds)
        if (m.id !in preFetchIds || isSynthetic || isProtected) {
            insertMessageOrdered(result, m)
            if (!isSynthetic) {
                hasConcurrentDurableChange = true
                if (cid != null) fetchedClientIds.add(cid)
            }
        }
    }
    return MergedMessagesResult(result, hasConcurrentDurableChange)
}
internal data class BootstrapMessageFetchSnapshot(
    val botId: String,
    val preFetchIds: Set<String>,
    val fetchStartUpdateSeq: Int,
) {
    companion object {
        fun capture(botId: String, messages: List<ChatMessage>, updateSeq: Int): BootstrapMessageFetchSnapshot =
            BootstrapMessageFetchSnapshot(
                botId = botId,
                preFetchIds = messages.mapNotNull { it.id.takeIf(String::isNotEmpty) }.toHashSet(),
                fetchStartUpdateSeq = updateSeq,
            )
    }
}
internal data class BootstrapActiveMessagesMergeResult(
    val messages: List<ChatMessage>,
    val effectiveEtag: String,
    val hasConcurrentDurableChange: Boolean,
)
internal fun hasConcurrentDurableChangesSinceBootstrapStart(
    current: List<ChatMessage>,
    preFetchIds: Set<String>,
    updatedIds: Set<String> = emptySet(),
): Boolean {
    if (updatedIds.isNotEmpty()) return true
    for (m in current) {
        if (m.id.isEmpty() || isSyntheticLocalMessage(m)) continue
        if (m.id !in preFetchIds) return true
    }
    return false
}
internal fun resolveBootstrapActiveMessagesMerge(
    fetched: List<ChatMessage>,
    isDelta: Boolean,
    etag: String,
    current: List<ChatMessage>,
    preFetchIds: Set<String>,
    updatedIds: Set<String> = emptySet(),
    protectedIds: Set<String> = emptySet(),
    protectedClientMsgIds: Set<String> = emptySet(),
    serverSupportsClientMsgIDEcho: Boolean = false,
    combineDelta: (List<ChatMessage>, List<ChatMessage>) -> List<ChatMessage>,
): BootstrapActiveMessagesMergeResult {
    val base = if (isDelta) combineDelta(current, fetched) else fetched
    val mergedRes = mergeFetchedMessages(
        fetched = base,
        current = current,
        preFetchIds = preFetchIds,
        updatedIds = updatedIds,
        protectedIds = protectedIds,
        protectedClientMsgIds = protectedClientMsgIds,
        serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho,
    )
    var hasConcurrent = mergedRes.hasConcurrentDurableChange
    if (isDelta && !hasConcurrent && current.isNotEmpty()) {
        val deltaIds = HashSet<String>(fetched.size)
        for (m in fetched) {
            if (m.id.isNotEmpty()) deltaIds.add(m.id)
        }
        for (m in current) {
            if (m.id.isEmpty() || isSyntheticLocalMessage(m)) continue
            if (m.id !in preFetchIds && m.id !in deltaIds) {
                hasConcurrent = true
                break
            }
        }
    }
    return BootstrapActiveMessagesMergeResult(
        messages = mergedRes.messages,
        effectiveEtag = if (hasConcurrent) "" else etag,
        hasConcurrentDurableChange = hasConcurrent,
    )
}
internal fun mergeCachedWithInMemory(cached: List<ChatMessage>, inMemory: List<ChatMessage>): HydratedMessagesResult {
    if (inMemory.isEmpty()) { return HydratedMessagesResult(cached, dirty = false) }
    if (cached.isEmpty()) { val dirty = inMemory.any { !isSyntheticLocalMessage(it) }; return HydratedMessagesResult(inMemory, dirty = dirty) }
    val liveById = HashMap<String, ChatMessage>(inMemory.size)
    for (m in inMemory) { if (m.id.isNotEmpty()) liveById[m.id] = m }
    val cachedClientIds = HashSet<String>()
    for (m in cached) {
        if (!isSyntheticLocalMessage(m)) {
            m.clientMsgId?.takeIf { it.isNotBlank() }?.let { cachedClientIds.add(it) }
        }
    }
    var dirty = false
    val seen = HashSet<String>(cached.size + inMemory.size)
    val out = ArrayList<ChatMessage>(cached.size + inMemory.size)
    for (m in cached) {
        if (m.id.isNotEmpty()) seen.add(m.id)
        val live = liveById[m.id]
        if (live != null) {
            val merged = mergeMessageUpdate(m, live)
            if (merged != m && !isSyntheticLocalMessage(merged)) { dirty = true }
            out.add(merged)
        } else {
            out.add(m)
        }
    }
    val fallbackMatchedInMemory = findFallbackMatchedLocalIndices(
        candidates = inMemory,
        serverMessages = cached,
    )
    for (i in inMemory.indices) {
        val m = inMemory[i]
        if (m.id.isEmpty() || !seen.add(m.id)) continue
        val isSynthetic = isSyntheticLocalMessage(m)
        if (isSynthetic) {
            val cid = normalizedLocalClientMsgId(m)
            if (cid != null && cid in cachedClientIds) continue
            if (i in fallbackMatchedInMemory) continue
        }
        insertMessageOrdered(out, m)
        if (!isSynthetic) { dirty = true }
    }
    return HydratedMessagesResult(out, dirty = dirty)
}; internal fun sha256Hex(input: String): String { sha256Cache[input]?.let { return it }; val digest = MessageDigest.getInstance("SHA-256").digest(input.toByteArray(Charsets.UTF_8)); val chars = CharArray(digest.size * 2); for (i in digest.indices) { val v = digest[i].toInt() and 0xFF; chars[i * 2] = HEX_CHARS[v ushr 4]; chars[i * 2 + 1] = HEX_CHARS[v and 0x0F] }; val hex = String(chars); if (sha256Cache.size >= MAX_SHA256_CACHE_ENTRIES) { sha256Cache.clear() }; sha256Cache[input] = hex; return hex }
internal class ChatHistoryCache(
    private val baseDir: File,
    private val nowMs: () -> Long = System::currentTimeMillis,
) {
    private data class BotWriteKey(val scope: String, val botId: String)
    private data class BotWriteFingerprint(val etag: String, val messages: List<ChatMessage>)
    private data class SnapshotWriteFingerprint(val bots: List<BotStatus>, val last: Map<String, ChatMessage>)
    private data class CachedBotReadEntry(val length: Long, val lastModified: Long, val entry: CachedBotHistory)
    private val lastReadBot = ConcurrentHashMap<BotWriteKey, CachedBotReadEntry>()
    private val lastWrittenBot = ConcurrentHashMap<BotWriteKey, BotWriteFingerprint>()
    private fun recordBotRead(key: BotWriteKey, length: Long, lastModified: Long, entry: CachedBotHistory) {
        if (lastReadBot.size >= MAX_IN_MEMORY_READ_CACHE && !lastReadBot.containsKey(key)) {
            val victim = lastReadBot.keys.firstOrNull()
            if (victim != null) lastReadBot.remove(victim)
        }
        lastReadBot[key] = CachedBotReadEntry(length, lastModified, entry)
    }
    private val lastWrittenSnapshot = ConcurrentHashMap<String, SnapshotWriteFingerprint>()
    private val knownScopes = ConcurrentHashMap.newKeySet<String>()
    private fun recordBotFingerprint(key: BotWriteKey, fp: BotWriteFingerprint) {
        if (lastWrittenBot.size >= MAX_IN_MEMORY_FINGERPRINTS && !lastWrittenBot.containsKey(key)) {
            lastWrittenBot.keys.firstOrNull()?.let { lastWrittenBot.remove(it) }
        }
        lastWrittenBot[key] = fp
    }
    private fun scopeDir(scope: String): File = File(baseDir, sha256Hex(scope))
    private fun snapshotFile(scope: String): File = File(scopeDir(scope), BOT_SNAPSHOT_FILE_NAME)
    private fun botFile(scope: String, botId: String): File = File(scopeDir(scope), "${sha256Hex(botId)}.json")
    suspend fun readBotSnapshot(scope: String): CachedBotSnapshot? = withContext(Dispatchers.IO) { readBotSnapshotSync(scope) }
    @OptIn(ExperimentalSerializationApi::class)
    fun readBotSnapshotSync(scope: String): CachedBotSnapshot? {
        if (scope.isEmpty()) return null
        val file = snapshotFile(scope)
        if (!file.isFile) {
            lastWrittenSnapshot.remove(scope)
            return null
        }
        return runCatching {
            if (file.length() > MAX_CACHED_CHAT_FILE_BYTES) {
                file.delete()
                lastWrittenSnapshot.remove(scope)
                return@runCatching null
            }
            val snap = BufferedInputStream(file.inputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                HubJson.decodeFromStream<CachedBotSnapshot>(stream)
            }
            if (snap.version != 1 || snap.scope != scope) {
                file.delete()
                lastWrittenSnapshot.remove(scope)
                null
            } else {
                knownScopes.add(scope)
                lastWrittenSnapshot[scope] = SnapshotWriteFingerprint(snap.bots, snap.last)
                snap
            }
        }.getOrElse {
            runCatching { file.delete() }
            lastWrittenSnapshot.remove(scope)
            null
        }
    }
    @OptIn(ExperimentalSerializationApi::class)
    suspend fun writeBotSnapshot(scope: String, bots: List<BotStatus>, last: Map<String, ChatMessage>) = withContext(Dispatchers.IO) {
        if (scope.isEmpty()) return@withContext
        runCatching {
            val validIds = bots.mapTo(HashSet(bots.size)) { it.id }
            val cleanLast = LinkedHashMap<String, ChatMessage>(last.size)
            for ((k, v) in last) {
                if (k in validIds && !isSyntheticLocalMessage(v)) { cleanLast[k] = v }
            }
            val cleanBots = sanitizeCachedBots(bots)
            val fp = SnapshotWriteFingerprint(cleanBots, cleanLast)
            if (lastWrittenSnapshot[scope] == fp) return@runCatching
            val dir = scopeDir(scope)
            if (!dir.exists()) dir.mkdirs()
            val dest = snapshotFile(scope)
            val snap = CachedBotSnapshot(version = 1, scope = scope, updatedAt = nowMs(), bots = cleanBots, last = cleanLast)
            val tmp = File(dir, ".${dest.name}.${System.nanoTime()}.tmp")
            try {
                BufferedOutputStream(tmp.outputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                    HubJson.encodeToStream(snap, stream)
                }
                if (!tmp.renameTo(dest)) {
                    BufferedOutputStream(dest.outputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                        HubJson.encodeToStream(snap, stream)
                    }
                }
            } finally {
                if (tmp.exists()) tmp.delete()
            }
            lastWrittenSnapshot[scope] = fp
            if (knownScopes.add(scope)) {
                enforceScopeCap(dir.name)
            }
        }
    }
    suspend fun readBot(scope: String, botId: String): CachedBotHistory? = withContext(Dispatchers.IO) {
        readBotSync(scope, botId)
    }
    suspend fun readScope(scope: String, botIds: List<String>): Map<String, CachedBotHistory> = withContext(Dispatchers.IO) {
        if (scope.isEmpty() || botIds.isEmpty()) return@withContext emptyMap()
        if (botIds.size == 1) {
            val bid = botIds[0]
            val entry = readBotSync(scope, bid)
            return@withContext if (entry != null) mapOf(bid to entry) else emptyMap()
        }
        val pairs = coroutineScope {
            botIds.map { bid -> async { bid to readBotSync(scope, bid) } }.awaitAll()
        }
        val out = LinkedHashMap<String, CachedBotHistory>(pairs.size)
        for ((bid, entry) in pairs) {
            if (entry != null) out[bid] = entry
        }
        out
    }
    @OptIn(ExperimentalSerializationApi::class)
    internal fun readBotSync(scope: String, botId: String): CachedBotHistory? {
        if (scope.isEmpty() || botId.isEmpty()) return null
        val file = botFile(scope, botId)
        val key = BotWriteKey(scope, botId)
        if (!file.isFile) {
            lastWrittenBot.remove(key)
            lastReadBot.remove(key)
            return null
        }
        return runCatching {
            val fileLen = file.length()
            if (fileLen > MAX_CACHED_CHAT_FILE_BYTES) {
                file.delete()
                lastWrittenBot.remove(key)
                lastReadBot.remove(key)
                return@runCatching null
            }
            val fileMtime = file.lastModified()
            val cached = lastReadBot[key]
            if (cached != null && cached.length == fileLen && cached.lastModified == fileMtime) {
                return@runCatching cached.entry
            }
            val entry = BufferedInputStream(file.inputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                HubJson.decodeFromStream<CachedBotHistory>(stream)
            }
            if (entry.version != 1 || entry.scope != scope || entry.botId != botId) {
                file.delete()
                lastWrittenBot.remove(key)
                lastReadBot.remove(key)
                null
            } else {
                knownScopes.add(scope)
                recordBotFingerprint(key, BotWriteFingerprint(entry.etag, entry.messages))
                recordBotRead(key, fileLen, fileMtime, entry)
                entry
            }
        }.getOrElse {
            runCatching { file.delete() }
            lastWrittenBot.remove(key)
            lastReadBot.remove(key)
            null
        }
    }
    @OptIn(ExperimentalSerializationApi::class)
    suspend fun writeBot(scope: String, botId: String, messages: List<ChatMessage>, etag: String) = withContext(Dispatchers.IO) {
        if (scope.isEmpty() || botId.isEmpty()) return@withContext
        runCatching {
            val prepared = prepareMessagesForCache(messages)
            val key = BotWriteKey(scope, botId)
            val fp = BotWriteFingerprint(etag, prepared)
            if (lastWrittenBot[key] == fp) return@runCatching
            val dir = scopeDir(scope)
            if (!dir.exists()) dir.mkdirs()
            val dest = botFile(scope, botId)
            val entry = CachedBotHistory(version = 1, scope = scope, botId = botId, etag = etag, updatedAt = nowMs(), messages = prepared)
            val tmp = File(dir, ".${dest.name}.${System.nanoTime()}.tmp")
            try {
                BufferedOutputStream(tmp.outputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                    HubJson.encodeToStream(entry, stream)
                }
                if (!tmp.renameTo(dest)) {
                    BufferedOutputStream(dest.outputStream(), CACHE_IO_BUFFER_BYTES).use { stream ->
                        HubJson.encodeToStream(entry, stream)
                    }
                }
            } finally {
                if (tmp.exists()) tmp.delete()
            }
            recordBotFingerprint(key, fp)
            recordBotRead(key, dest.length(), dest.lastModified(), entry)
            if (knownScopes.add(scope)) {
                enforceScopeCap(dir.name)
            }
        }
    }
    suspend fun deleteBot(scope: String, botId: String) = withContext(Dispatchers.IO) {
        if (scope.isEmpty() || botId.isEmpty()) return@withContext
        val k = BotWriteKey(scope, botId); lastWrittenBot.remove(k); lastReadBot.remove(k)
        runCatching { botFile(scope, botId).delete() }
    }
    suspend fun pruneScope(scope: String, validBotIds: Set<String>) = withContext(Dispatchers.IO) {
        if (scope.isEmpty()) return@withContext
        lastWrittenBot.keys.removeIf { it.scope == scope && it.botId !in validBotIds }
        lastReadBot.keys.removeIf { it.scope == scope && it.botId !in validBotIds }
        runCatching {
            val dir = scopeDir(scope)
            val files = dir.listFiles() ?: return@runCatching
            val validNames = validBotIds.mapTo(HashSet(validBotIds.size + 1)) { "${sha256Hex(it)}.json" }
            validNames.add(BOT_SNAPSHOT_FILE_NAME)
            for (f in files) { if (f.name !in validNames) { f.delete() } }
        }
    }
    suspend fun removeScope(scope: String) = withContext(Dispatchers.IO) {
        if (scope.isEmpty()) return@withContext
        lastWrittenBot.keys.removeIf { it.scope == scope }
        lastReadBot.keys.removeIf { it.scope == scope }
        lastWrittenSnapshot.remove(scope)
        knownScopes.remove(scope)
        runCatching { scopeDir(scope).deleteRecursively() }
    }
    private fun enforceScopeCap(keepDirName: String) {
        val dirs = baseDir.listFiles()?.filter { it.isDirectory } ?: return
        if (dirs.size <= MAX_CACHED_SCOPES) return
        val sorted = dirs.sortedBy { it.lastModified() }
        var remaining = dirs.size
        for (dir in sorted) {
            if (remaining <= MAX_CACHED_SCOPES) break
            if (dir.name == keepDirName) continue
            runCatching { dir.deleteRecursively() }
            remaining -= 1
        }
    }
}
