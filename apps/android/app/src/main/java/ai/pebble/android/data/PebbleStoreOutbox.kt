package ai.pebble.android.data

import ai.pebble.android.i18n.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant
import java.util.UUID

internal fun PebbleStore.currentOutboxScope(): String {
    if (isEphemeralSession) return "ephemeral:${baseURL.trim().ifEmpty { "default" }}"
    activeCacheScope?.takeIf { it.isNotBlank() }?.let { return it }
    activeServerId?.takeIf { it.isNotBlank() }?.let { return "profile:$it" }
    return "ephemeral:${baseURL.trim().ifEmpty { "default" }}"
}

internal fun PebbleStore.loadOutboxOnStartup() {
    scope.launch {
        val snap = withContext(Dispatchers.IO) {
            outboxStore.loadAndDowngradeStaleSending(defaultError = L.t("msgSendFailed"))
        }
        val existingBotKeys = outboxBotEntries.mapTo(HashSet()) { "${it.scope}|${it.botId}|${it.clientMsgId}" }
        for (entry in snap.bots) {
            val k = "${entry.scope}|${entry.botId}|${entry.clientMsgId}"
            if (existingBotKeys.add(k)) {
                outboxBotEntries.add(entry)
            }
        }
        val existingTaskKeys = outboxTaskEntries.mapTo(HashSet()) { "${it.scope}|${it.taskId}|${it.clientMsgId}" }
        for (entry in snap.tasks) {
            val k = "${entry.scope}|${entry.taskId}|${entry.clientMsgId}"
            if (existingTaskKeys.add(k)) {
                outboxTaskEntries.add(entry)
            }
        }
        projectOutboxForActiveScope()
    }
}

internal fun PebbleStore.persistOutboxAsync() {
    val botsSnap = outboxBotEntries.toList()
    val tasksSnap = outboxTaskEntries.toList()
    scope.launch(Dispatchers.IO) {
        outboxStore.saveSnapshot(botsSnap, tasksSnap)
    }
}

internal fun PebbleStore.putMediaCacheBytes(key: String, bytes: ByteArray) {
    if (key.isEmpty() || bytes.isEmpty()) return
    val maxEntries = 64
    val maxBytes = 32L * 1024L * 1024L
    synchronized(mediaCache) {
        mediaCache.remove(key)?.let { mediaCacheBytes -= it.size }
        while (mediaCache.isNotEmpty() && (mediaCache.size >= maxEntries || mediaCacheBytes + bytes.size > maxBytes)) {
            val it = mediaCache.entries.iterator()
            val eldest = it.next()
            mediaCacheBytes -= eldest.value.size
            it.remove()
        }
        mediaCache[key] = bytes
        mediaCacheBytes += bytes.size
    }
}

internal fun PebbleStore.seedMediaCacheForOutbox(media: MessageMedia, bytes: ByteArray) {
    if (bytes.isEmpty()) return
    val client = api
    val paths = listOf(media.url, media.thumbUrl(320), media.thumbUrl(480))
    for (p in paths) {
        if (p.isBlank() || p.startsWith(OUTBOX_MEDIA_SCHEME)) continue
        val resolved = runCatching { client.resolveRequestTarget(p, requireSameOrigin = true).url }.getOrNull() ?: continue
        putMediaCacheBytes(resolved, bytes)
    }
}

internal suspend fun PebbleStore.loadOutboxAttachmentBytesByMediaPath(path: String): ByteArray? {
    val mediaId = extractMediaIdFromPath(path) ?: return null
    val localName = outboxBotEntries.firstNotNullOfOrNull { entry ->
        entry.attachments.firstOrNull { it.mediaId == mediaId }?.localFileName
    } ?: outboxTaskEntries.firstNotNullOfOrNull { entry ->
        entry.attachments.firstOrNull { it.mediaId == mediaId }?.localFileName
    } ?: return null
    return withContext(Dispatchers.IO) { outboxStore.readAttachmentBytes(localName) }
}

internal fun PebbleStore.cleanupOutboxAttachmentsAsync(attachments: List<OutboxAttachment>) {
    if (attachments.isEmpty()) return
    val copy = attachments.toList()
    for (att in copy) {
        inFlightAttachmentUploads.remove(att.mediaId)
    }
    scope.launch(Dispatchers.IO) {
        outboxStore.cleanupAttachmentFiles(copy)
    }
}

internal fun PebbleStore.projectTaskOutboxForActiveScope() {
    val scopeKey = currentOutboxScope()
    val grouped = LinkedHashMap<String, MutableList<OutboxTaskEntry>>()
    for (entry in outboxTaskEntries) {
        if (entry.scope == scopeKey) {
            grouped.getOrPut(entry.taskId) { ArrayList() }.add(entry)
        }
    }
    val staleKeys = taskOutbox.keys.filter { it !in grouped }
    for (k in staleKeys) taskOutbox.remove(k)
    for ((tid, list) in grouped) {
        if (taskOutbox[tid] != list) {
            taskOutbox[tid] = list
        }
    }
}

internal fun PebbleStore.projectBotOutboxForActiveScope() {
    val scopeKey = currentOutboxScope()
    val grouped = LinkedHashMap<String, MutableList<OutboxBotEntry>>()
    for (entry in outboxBotEntries) {
        if (entry.scope == scopeKey) {
            grouped.getOrPut(entry.botId) { ArrayList() }.add(entry)
        }
    }
    val staleKeys = botOutbox.keys.filter { it !in grouped }
    for (k in staleKeys) botOutbox.remove(k)
    for ((bid, list) in grouped) {
        if (botOutbox[bid] != list) {
            botOutbox[bid] = list
        }
    }
}

internal fun PebbleStore.acceptedPendingIds(botId: String): Pair<Set<String>, Set<String>> {
    val scopeKey = currentOutboxScope()
    val serverIds = HashSet<String>()
    val clientIds = HashSet<String>()
    for (entry in outboxBotEntries) {
        if (entry.scope == scopeKey && entry.botId == botId && entry.status.isAccepted) {
            clientIds.add(entry.clientMsgId)
            entry.serverMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { serverIds.add(it) }
        }
    }
    return serverIds to clientIds
}

internal fun PebbleStore.retireBotOutboxByQueueId(botId: String, itemId: Long, clientMsgId: String? = null) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val (kept, removed) = retireBotOutboxEntriesByQueueId(outboxBotEntries, scopeKey, botId, itemId, clientMsgId)
    if (removed.isNotEmpty()) {
        outboxBotEntries.clear()
        outboxBotEntries.addAll(kept)
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.retireTaskOutboxByQueueId(taskId: String, itemId: Long, clientMsgId: String? = null) {
    if (taskId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val (kept, removed) = retireTaskOutboxEntriesByQueueId(outboxTaskEntries, scopeKey, taskId, itemId, clientMsgId)
    if (removed.isNotEmpty()) {
        outboxTaskEntries.clear()
        outboxTaskEntries.addAll(kept)
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.updateBotOutboxTextByQueueId(botId: String, itemId: Long, clientMsgId: String? = null, newText: String) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val updated = updateBotOutboxTextByQueueId(outboxBotEntries, scopeKey, botId, itemId, clientMsgId, newText)
    if (updated !== outboxBotEntries) {
        outboxBotEntries.clear()
        outboxBotEntries.addAll(updated)
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.updateTaskOutboxTextByQueueId(taskId: String, itemId: Long, clientMsgId: String? = null, newText: String) {
    if (taskId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val updated = updateTaskOutboxTextByQueueId(outboxTaskEntries, scopeKey, taskId, itemId, clientMsgId, newText)
    if (updated !== outboxTaskEntries) {
        outboxTaskEntries.clear()
        outboxTaskEntries.addAll(updated)
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.updateBotOutboxAppliedModeByQueueId(botId: String, itemId: Long, clientMsgId: String? = null, appliedMode: String) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val updated = updateBotOutboxAppliedModeByQueueId(outboxBotEntries, scopeKey, botId, itemId, clientMsgId, appliedMode)
    if (updated !== outboxBotEntries) {
        outboxBotEntries.clear()
        outboxBotEntries.addAll(updated)
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.updateTaskOutboxAppliedModeByQueueId(taskId: String, itemId: Long, clientMsgId: String? = null, appliedMode: String) {
    if (taskId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val updated = updateTaskOutboxAppliedModeByQueueId(outboxTaskEntries, scopeKey, taskId, itemId, clientMsgId, appliedMode)
    if (updated !== outboxTaskEntries) {
        outboxTaskEntries.clear()
        outboxTaskEntries.addAll(updated)
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.projectOutboxForActiveScope() {
    projectTaskOutboxForActiveScope()
    projectBotOutboxForActiveScope()
    val scopeKey = currentOutboxScope()
    val botIds = outboxBotEntries.asSequence()
        .filter { it.scope == scopeKey }
        .map { it.botId }
        .distinct()
        .toList()
    for (bid in botIds) {
        val current = msgs[bid].orEmpty()
        val reconciled = reconcileAndApplyBotOutbox(bid, current)
        if (msgs[bid] != reconciled) {
            setBotMessagesDirect(bid, reconciled)
        }
    }
}

internal fun PebbleStore.reconcileAndApplyBotOutbox(
    botId: String,
    candidateMessages: List<ChatMessage>,
): List<ChatMessage> {
    val scopeKey = currentOutboxScope()
    val durableOnly = candidateMessages.filterNot { isSyntheticLocalMessage(it) }
    val matching = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    if (matching.isEmpty()) return durableOnly
    val res = reconcileBotMessagesWithOutbox(
        messages = durableOnly,
        outboxEntries = matching,
        queuedClientMsgIds = emptySet(),
        serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho,
    )
    if (res.resolvedEntries.isNotEmpty()) {
        val resolvedIds = res.resolvedEntries.mapTo(HashSet()) { it.clientMsgId }
        outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId && it.clientMsgId in resolvedIds }
        for (r in res.resolvedEntries) {
            cleanupOutboxAttachmentsAsync(r.attachments)
        }
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
    return durableOnly
}

internal fun PebbleStore.resolveBotOutboxForIncomingMessage(
    botId: String,
    msg: ChatMessage,
    matchedClientMsgId: String? = null,
) {
    if (botId.isBlank() || isSyntheticLocalMessage(msg)) return
    val scopeKey = currentOutboxScope()
    val cids = HashSet<String>()
    msg.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { cids.add(it) }
    matchedClientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { cids.add(it) }
    val matching = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    if (msg.id.isNotEmpty()) {
        for (entry in matching) {
            if (entry.serverMsgId == msg.id) cids.add(entry.clientMsgId)
        }
    }
    if (cids.isEmpty() && !serverSupportsClientMsgIDEcho && msg.role == "user") {
        val fallback = matching.firstOrNull { it.status != MessageSendStatus.FAILED && isLegacyFallbackMatch(it.toChatMessage(), msg) }
            ?: matching.firstOrNull { it.status == MessageSendStatus.FAILED && isLegacyFallbackMatch(it.toChatMessage(), msg) }
        if (fallback != null) cids.add(fallback.clientMsgId)
    }
    for (cid in cids) {
        resolveBotOutboxByClientMsgId(botId, cid, removeLocalPlaceholder = false)
    }
}

internal fun PebbleStore.resolveBotOutboxByClientMsgId(
    botId: String,
    clientMsgId: String,
    removeLocalPlaceholder: Boolean = false,
) {
    val cid = clientMsgId.trim()
    if (botId.isBlank() || cid.isEmpty()) return
    val scopeKey = currentOutboxScope()
    val removed = ArrayList<OutboxBotEntry>()
    val it = outboxBotEntries.iterator()
    while (it.hasNext()) {
        val e = it.next()
        if (e.scope == scopeKey && e.botId == botId && e.clientMsgId == cid) {
            removed.add(e)
            it.remove()
        }
    }
    if (removed.isNotEmpty()) {
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
    if (removeLocalPlaceholder) {
        removeLocalBotMessage(botId, cid)
    }
}

internal fun PebbleStore.resolveBotOutboxFromQueuedItems(botId: String, queuedItems: List<QueuedItem>?) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val matching = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    if (matching.isEmpty()) return
    val res = syncBotOutboxWithServerQueue(matching, queuedItems.orEmpty())
    if (!res.changed) return
    val updatedByCid = res.updatedOutbox.associateBy { it.clientMsgId }
    val retiredIds = res.retiredEntries.mapTo(HashSet()) { it.clientMsgId }
    val nextAll = ArrayList<OutboxBotEntry>(outboxBotEntries.size)
    for (e in outboxBotEntries) {
        if (e.scope == scopeKey && e.botId == botId) {
            if (e.clientMsgId in retiredIds) continue
            nextAll.add(updatedByCid[e.clientMsgId] ?: e)
        } else {
            nextAll.add(e)
        }
    }
    outboxBotEntries.clear()
    outboxBotEntries.addAll(nextAll)
    res.retiredEntries.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
    projectBotOutboxForActiveScope()
    if (res.retiredEntries.isNotEmpty()) {
        persistOutboxAsync()
    }
}

internal fun PebbleStore.syncTaskOutboxFromServerQueue(taskId: String, queuedItems: List<QueuedItem>?) {
    if (taskId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val matching = outboxTaskEntries.filter { it.scope == scopeKey && it.taskId == taskId }
    if (matching.isEmpty()) return
    val res = syncTaskOutboxWithServerQueue(matching, queuedItems.orEmpty())
    if (!res.changed) return
    val updatedByCid = res.updatedOutbox.associateBy { it.clientMsgId }
    val retiredIds = res.retiredEntries.mapTo(HashSet()) { it.clientMsgId }
    val nextAll = ArrayList<OutboxTaskEntry>(outboxTaskEntries.size)
    for (e in outboxTaskEntries) {
        if (e.scope == scopeKey && e.taskId == taskId) {
            if (e.clientMsgId in retiredIds) continue
            nextAll.add(updatedByCid[e.clientMsgId] ?: e)
        } else {
            nextAll.add(e)
        }
    }
    outboxTaskEntries.clear()
    outboxTaskEntries.addAll(nextAll)
    res.retiredEntries.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
    projectTaskOutboxForActiveScope()
    if (res.retiredEntries.isNotEmpty()) {
        persistOutboxAsync()
    }
}

internal fun PebbleStore.removeBotOutboxForBot(botId: String) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val removed = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    if (removed.isNotEmpty()) {
        outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId }
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectBotOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.removeOutboxForScope(scopeKey: String) {
    if (scopeKey.isBlank()) return
    val removedBots = outboxBotEntries.filter { it.scope == scopeKey }
    val removedTasks = outboxTaskEntries.filter { it.scope == scopeKey }
    if (removedBots.isEmpty() && removedTasks.isEmpty()) {
        scope.launch(Dispatchers.IO) {
            outboxStore.removeScope(scopeKey, emptyList(), emptyList())
        }
        return
    }
    outboxBotEntries.removeAll { it.scope == scopeKey }
    outboxTaskEntries.removeAll { it.scope == scopeKey }
    removedBots.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
    removedTasks.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
    projectTaskOutboxForActiveScope()
    projectBotOutboxForActiveScope()
    persistOutboxAsync()
}

internal fun PebbleStore.upsertLocalBotMessage(botId: String, localMsg: ChatMessage) {
    // Pure projection: msgs[botId] stores durable messages only; update botOutbox state map instead.
    projectBotOutboxForActiveScope()
}

internal fun PebbleStore.removeLocalBotMessage(botId: String, clientMsgId: String) {
    projectBotOutboxForActiveScope()
}

internal fun PebbleStore.submitChatMessageImpl(
    botId: String,
    text: String,
    attachments: List<PendingAttachment> = emptyList(),
    mode: String? = null,
    replyTo: MessageReplyTo? = null,
    pendingForward: PendingForward? = null,
): String? {
    val trimmed = text.trim()
    val sendable = sendableAttachments(attachments)
    if (trimmed.isEmpty() && sendable.isEmpty() && pendingForward == null) return null

    val clientMsgId = UUID.randomUUID().toString()
    val scopeKey = currentOutboxScope()
    val createdAt = Instant.now().toString()
    val initialOutboxAtts = sendable.mapIndexed { idx, att ->
        val readyMedia = att.media
        val mediaId = readyMedia?.id ?: "${PENDING_MEDIA_ID_PREFIX}${clientMsgId}_$idx"
        val url = readyMedia?.url?.takeIf { it.isNotBlank() } ?: "/api/media/$mediaId"
        if (readyMedia == null) {
            inFlightAttachmentUploads.remove(att.id)?.let { deferred ->
                inFlightAttachmentUploads[mediaId] = deferred
            }
        }
        val outAtt = OutboxAttachment(
            mediaId = mediaId,
            name = att.name,
            mimeType = att.mimeType,
            isImage = att.isImage,
            url = url,
            size = att.uploadBytes?.size?.toLong() ?: readyMedia?.size,
            localFileName = null,
        )
        val raw = att.uploadBytes ?: att.previewBytes
        if (raw != null && raw.isNotEmpty()) {
            seedMediaCacheForOutbox(outAtt.toMessageMedia(), raw)
        }
        outAtt
    }
    val entry = OutboxBotEntry(
        scope = scopeKey,
        botId = botId,
        clientMsgId = clientMsgId,
        text = trimmed,
        mode = mode,
        replyTo = if (pendingForward != null) null else replyTo,
        forward = pendingForward,
        attachments = initialOutboxAtts,
        createdAt = createdAt,
        status = MessageSendStatus.SENDING,
        error = null,
    )
    outboxBotEntries.add(entry)
    upsertLocalBotMessage(botId, entry.toChatMessage())

    val bytePayloads = sendable.mapIndexed { idx, att ->
        Triple(idx, att.name, att.uploadBytes ?: att.previewBytes)
    }
    scope.launch {
        if (bytePayloads.any { it.third != null }) {
            val stagedNames = withContext(Dispatchers.IO) {
                bytePayloads.map { (idx, name, bytes) ->
                    if (bytes != null && bytes.isNotEmpty()) {
                        outboxStore.stageAttachmentFile(clientMsgId, idx, name, bytes)
                    } else null
                }
            }
            val eIdx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            if (eIdx >= 0) {
                val curEntry = outboxBotEntries[eIdx]
                val updatedAtts = curEntry.attachments.mapIndexed { i, att ->
                    val localName = stagedNames.getOrNull(i)
                    if (localName != null) att.copy(localFileName = localName) else att
                }
                val updatedEntry = curEntry.copy(attachments = updatedAtts)
                outboxBotEntries[eIdx] = updatedEntry
            }
        }
        persistOutboxAsync()
        executeBotOutboxSend(scopeKey, botId, clientMsgId)
    }
    return clientMsgId
}

internal fun PebbleStore.retryFailedMessageImpl(botId: String, clientMsgId: String) {
    val scopeKey = currentOutboxScope()
    scope.launch {
        executeBotOutboxSend(scopeKey, botId, clientMsgId)
    }
}

internal fun PebbleStore.deleteFailedMessageImpl(botId: String, clientMsgId: String) {
    resolveBotOutboxByClientMsgId(botId, clientMsgId, removeLocalPlaceholder = true)
}

internal suspend fun PebbleStore.uploadPendingOutboxAttachments(
    botId: String,
    attachments: List<OutboxAttachment>,
    onProgress: ((List<OutboxAttachment>) -> Unit)? = null,
): List<OutboxAttachment> {
    if (attachments.none { isPendingOutboxMediaId(it.mediaId) }) return attachments
    val next = attachments.toMutableList()
    var anyUpdated = false
    for (i in next.indices) {
        val att = next[i]
        if (!isPendingOutboxMediaId(att.mediaId)) continue
        try {
            val inFlight = inFlightAttachmentUploads.remove(att.mediaId)
            val res: InboundAttachmentResponse
            val localBytes = withContext(Dispatchers.IO) {
                outboxStore.readAttachmentBytes(att.localFileName)
            }
            if (inFlight != null) {
                res = inFlight.await()
            } else {
                val bytes = localBytes ?: throw java.io.IOException("Attachment unavailable: ${att.name}")
                res = uploadAttachment(botId, bytes, att.name, att.mimeType)
            }
            if (localBytes != null && localBytes.isNotEmpty()) {
                seedMediaCacheForOutbox(res.media, localBytes)
            }
            next[i] = att.copy(
                mediaId = res.media.id,
                name = res.media.name?.takeIf { it.isNotBlank() } ?: att.name,
                mimeType = res.media.mimeType?.takeIf { it.isNotBlank() } ?: att.mimeType,
                isImage = res.media.isImage || att.isImage,
                url = res.media.url.ifBlank { "/api/media/${res.media.id}" },
                size = res.media.size ?: att.size,
            )
            anyUpdated = true
        } catch (err: Throwable) {
            if (anyUpdated) {
                onProgress?.invoke(next.toList())
            }
            throw err
        }
    }
    val finalList = next.toList()
    if (anyUpdated) {
        onProgress?.invoke(finalList)
    }
    return finalList
}

internal suspend fun PebbleStore.reuploadExpiredAttachments(
    botId: String,
    attachments: List<OutboxAttachment>,
    error: Throwable,
): List<OutboxAttachment> {
    val missingIds = extractMissingMediaIds(error)
    val reuploadAll = missingIds.isEmpty()
    val updated = ArrayList<OutboxAttachment>(attachments.size)
    for (att in attachments) {
        if (!reuploadAll && att.mediaId !in missingIds) {
            updated.add(att)
            continue
        }
        val bytes = withContext(Dispatchers.IO) {
            outboxStore.readAttachmentBytes(att.localFileName)
        } ?: throw error
        val res = uploadAttachment(botId, bytes, att.name, att.mimeType)
        seedMediaCacheForOutbox(res.media, bytes)
        updated.add(
            att.copy(
                mediaId = res.media.id,
                url = res.media.url,
            ),
        )
    }
    return updated
}

private suspend fun PebbleStore.executeBotOutboxSend(
    scopeKey: String,
    botId: String,
    clientMsgId: String,
) {
    val flightKey = "bot:$scopeKey:$clientMsgId"
    if (!inFlightOutboxClientIds.add(flightKey)) return
    try {
        val startIdx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        if (startIdx < 0) return
        var entry = outboxBotEntries[startIdx].copy(status = MessageSendStatus.SENDING, error = null)
        outboxBotEntries[startIdx] = entry
        if (currentOutboxScope() == scopeKey) {
            upsertLocalBotMessage(botId, entry.toChatMessage())
        }
        persistOutboxAsync()

        if (entry.attachments.any { isPendingOutboxMediaId(it.mediaId) }) {
            val uploadedAtts = uploadPendingOutboxAttachments(botId, entry.attachments) { partial ->
                val idx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
                if (idx >= 0) {
                    val refreshed = outboxBotEntries[idx].copy(attachments = partial)
                    outboxBotEntries[idx] = refreshed
                    entry = refreshed
                    if (currentOutboxScope() == scopeKey) {
                        upsertLocalBotMessage(botId, refreshed.toChatMessage())
                    }
                    persistOutboxAsync()
                }
            }
            val idxAfterUpload = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            if (idxAfterUpload < 0) return
            entry = outboxBotEntries[idxAfterUpload].copy(attachments = uploadedAtts)
            outboxBotEntries[idxAfterUpload] = entry
        }

        suspend fun dispatch(mediaIds: List<String>): TextResp {
            val fwd = entry.forward
            if (fwd != null) {
                val fwdResp = if (fwd.isMerged || !fwd.messageIds.isNullOrEmpty()) {
                    val ids = fwd.messageIds?.takeIf { it.isNotEmpty() } ?: listOf(fwd.messageId)
                    forwardMessagesImpl(
                        sourceBotId = fwd.sourceBotId,
                        messageIds = ids,
                        targetBotId = botId,
                        note = entry.text.takeIf { it.isNotBlank() },
                        mediaIds = mediaIds,
                        mode = entry.mode,
                        clientMsgId = entry.clientMsgId,
                    )
                } else {
                    forwardMessageImpl(
                        sourceBotId = fwd.sourceBotId,
                        messageId = fwd.messageId,
                        targetBotId = botId,
                        note = entry.text.takeIf { it.isNotBlank() },
                        mediaIds = mediaIds,
                        mode = entry.mode,
                        clientMsgId = entry.clientMsgId,
                    )
                }
                return TextResp(
                    accepted = fwdResp.accepted,
                    messageId = fwdResp.messageId,
                    clientMsgId = fwdResp.clientMsgId,
                    appliedMode = fwdResp.appliedMode,
                    queueItemId = fwdResp.queueItemId,
                    deduplicated = fwdResp.deduplicated,
                )
            }
            return sendMessageRawImpl(
                botId = botId,
                text = entry.text,
                mediaIds = mediaIds,
                mode = entry.mode,
                replyTo = entry.replyTo,
                clientMsgId = entry.clientMsgId,
            )
        }

        val resp: TextResp = try {
            dispatch(entry.attachments.map { it.mediaId })
        } catch (expiredErr: Throwable) {
            if (!isAttachmentExpiredError(expiredErr) || entry.attachments.isEmpty()) {
                throw expiredErr
            }
            val refreshedAtts = reuploadExpiredAttachments(botId, entry.attachments, expiredErr)
            val idxAfterReupload = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            if (idxAfterReupload < 0) return
            entry = outboxBotEntries[idxAfterReupload].copy(attachments = refreshedAtts)
            outboxBotEntries[idxAfterReupload] = entry
            if (currentOutboxScope() == scopeKey) {
                upsertLocalBotMessage(botId, entry.toChatMessage())
            }
            persistOutboxAsync()
            dispatch(refreshedAtts.map { it.mediaId })
        }

        // Send succeeded! Monotonic durable-only retirement.
        val trimmed = entry.text.trim()
        val rawCls = classifySendResponse(
            accepted = resp.accepted,
            appliedMode = resp.appliedMode,
            queueItemId = resp.queueItemId,
            messageId = resp.messageId,
        )
        val cls = if (entry.forward != null) rawCls.copy(isInstantCommand = false) else rawCls

        if (cls.isInstantCommand) {
            if ((trimmed in listOf("/bots", "/status", "/reset", "/clear", "/mode", "/project") ||
                    trimmed.startsWith("/mode ") ||
                    trimmed.startsWith("/project ")) &&
                !resp.text.isNullOrEmpty()
            ) {
                pushIncoming(
                    botId,
                    ChatMessage(
                        id = "cmd_${System.currentTimeMillis()}",
                        botId = botId,
                        role = "system",
                        from = "command",
                        text = resp.text,
                        notice = resp.notice,
                        createdAt = Instant.now().toString(),
                    ),
                )
            }
            if (trimmed == "/reset" || trimmed == "/clear" || trimmed.startsWith("/mode ") || trimmed.startsWith("/project ")) {
                runCatching { refreshBots() }
            }
            val removed = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
            projectBotOutboxForActiveScope()
            persistOutboxAsync()
            return
        }

        // Check if durable message already arrived via SSE.
        val cur = msgs[botId].orEmpty()
        val localSnapshot = entry.toChatMessage()
        val alreadyHasRemote = currentOutboxScope() == scopeKey && cur.any { m ->
            !isSyntheticLocalMessage(m) && (
                (cls.serverMsgId.isNotEmpty() && m.id == cls.serverMsgId) ||
                    m.clientMsgId == clientMsgId ||
                    (!serverSupportsClientMsgIDEcho && isLegacyFallbackMatch(localSnapshot, m))
                )
        }
        if (alreadyHasRemote) {
            val removed = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
            removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
            projectBotOutboxForActiveScope()
            persistOutboxAsync()
            return
        }

        val curIdx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        val respAppliedMode = resp.appliedMode?.trim()?.takeIf { it.isNotEmpty() }
        if (cls.isQueued) {
            if (curIdx >= 0) {
                outboxBotEntries[curIdx] = outboxBotEntries[curIdx].copy(
                    status = MessageSendStatus.ACCEPTED_QUEUED,
                    queueItemId = if (cls.queueItemId > 0L) cls.queueItemId else outboxBotEntries[curIdx].queueItemId,
                    appliedMode = respAppliedMode ?: "queued",
                    error = null,
                )
            }
            if (currentOutboxScope() == scopeKey) {
                botById(botId)?.let { curBot ->
                    resolveBotOutboxFromQueuedItems(botId, curBot.queuedItems)
                }
            }
            projectBotOutboxForActiveScope()
            persistOutboxAsync()
            return
        }

        if (curIdx >= 0) {
            outboxBotEntries[curIdx] = outboxBotEntries[curIdx].copy(
                status = MessageSendStatus.ACCEPTED_DURABLE_PENDING,
                serverMsgId = cls.serverMsgId.ifEmpty { outboxBotEntries[curIdx].serverMsgId },
                appliedMode = respAppliedMode,
                error = null,
            )
        }
        projectBotOutboxForActiveScope()
        persistOutboxAsync()

        if (currentOutboxScope() == scopeKey) {
            if (resp.deduplicated == true) {
                scope.launch { runCatching { loadMessages(botId, force = true) } }
            }
            // Safety reconcile in case SSE message event was missed while reconnecting.
            scope.launch {
                delay(1500L)
                if (currentOutboxScope() != scopeKey || !isConnected) return@launch
                val stillPending = outboxBotEntries.any {
                    it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId
                }
                if (stillPending) {
                    runCatching { loadMessages(botId, force = true) }
                }
            }
        }
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val failIdx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        if (failIdx >= 0 && !outboxBotEntries[failIdx].status.isAccepted) {
            val errMsg = errText(e, t("msgSendFailed"))
            val failedEntry = outboxBotEntries[failIdx].copy(
                status = MessageSendStatus.FAILED,
                error = errMsg,
            )
            outboxBotEntries[failIdx] = failedEntry
            if (currentOutboxScope() == scopeKey) {
                projectBotOutboxForActiveScope()
            }
            persistOutboxAsync()
        }
    } finally {
        inFlightOutboxClientIds.remove(flightKey)
    }
}

// --- Sub-Bot Task Outbox ---

internal fun PebbleStore.resolveTaskOutboxByClientMsgId(taskId: String, clientMsgId: String) {
    val cid = clientMsgId.trim()
    if (taskId.isBlank() || cid.isEmpty()) return
    val scopeKey = currentOutboxScope()
    val removed = ArrayList<OutboxTaskEntry>()
    val it = outboxTaskEntries.iterator()
    while (it.hasNext()) {
        val e = it.next()
        if (e.scope == scopeKey && e.taskId == taskId && e.clientMsgId == cid) {
            removed.add(e)
            it.remove()
        }
    }
    if (removed.isNotEmpty()) {
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.reconcileTaskOutbox(taskId: String, events: List<BotTaskEvent>, queuedItems: List<QueuedItem>? = null) {
    if (taskId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val entries = outboxTaskEntries.filter { it.scope == scopeKey && it.taskId == taskId }
    if (entries.isEmpty()) return
    // Durable-only retirement: queuedItems never retire task outbox entries.
    val res = reconcileTaskOutboxWithEvents(
        outboxEntries = entries,
        events = events,
        queuedClientMsgIds = emptySet(),
        serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho,
    )
    if (res.resolvedEntries.isNotEmpty()) {
        val resolvedIds = res.resolvedEntries.mapTo(HashSet()) { it.clientMsgId }
        outboxTaskEntries.removeAll { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId in resolvedIds }
        res.resolvedEntries.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    }
}

internal fun PebbleStore.submitTaskMessageImpl(
    botId: String,
    taskId: String,
    text: String,
    attachments: List<PendingAttachment> = emptyList(),
    mode: String? = null,
): String? {
    val trimmed = text.trim()
    val sendable = sendableAttachments(attachments)
    if ((trimmed.isEmpty() && sendable.isEmpty()) || taskId.isBlank()) return null

    val clientMsgId = UUID.randomUUID().toString()
    val scopeKey = currentOutboxScope()
    val createdAt = Instant.now().toString()
    val initialOutboxAtts = sendable.mapIndexed { idx, att ->
        val readyMedia = att.media
        val mediaId = readyMedia?.id ?: "${PENDING_MEDIA_ID_PREFIX}${clientMsgId}_$idx"
        val url = readyMedia?.url?.takeIf { it.isNotBlank() } ?: "/api/media/$mediaId"
        if (readyMedia == null) {
            inFlightAttachmentUploads.remove(att.id)?.let { deferred ->
                inFlightAttachmentUploads[mediaId] = deferred
            }
        }
        val outAtt = OutboxAttachment(
            mediaId = mediaId,
            name = att.name,
            mimeType = att.mimeType,
            isImage = att.isImage,
            url = url,
            size = att.uploadBytes?.size?.toLong() ?: readyMedia?.size,
            localFileName = null,
        )
        val raw = att.uploadBytes ?: att.previewBytes
        if (raw != null && raw.isNotEmpty()) {
            seedMediaCacheForOutbox(outAtt.toMessageMedia(), raw)
        }
        outAtt
    }
    val entry = OutboxTaskEntry(
        scope = scopeKey,
        botId = botId,
        taskId = taskId,
        clientMsgId = clientMsgId,
        text = trimmed,
        mode = mode,
        attachments = initialOutboxAtts,
        createdAt = createdAt,
        status = MessageSendStatus.SENDING,
        error = null,
    )
    outboxTaskEntries.add(entry)
    projectTaskOutboxForActiveScope()

    val bytePayloads = sendable.mapIndexed { idx, att ->
        Triple(idx, att.name, att.uploadBytes ?: att.previewBytes)
    }
    scope.launch {
        if (bytePayloads.any { it.third != null }) {
            val stagedNames = withContext(Dispatchers.IO) {
                bytePayloads.map { (idx, name, bytes) ->
                    if (bytes != null && bytes.isNotEmpty()) {
                        outboxStore.stageAttachmentFile(clientMsgId, idx, name, bytes)
                    } else null
                }
            }
            val eIdx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
            if (eIdx >= 0) {
                val curEntry = outboxTaskEntries[eIdx]
                val updatedAtts = curEntry.attachments.mapIndexed { i, att ->
                    val localName = stagedNames.getOrNull(i)
                    if (localName != null) att.copy(localFileName = localName) else att
                }
                outboxTaskEntries[eIdx] = curEntry.copy(attachments = updatedAtts)
            }
        }
        persistOutboxAsync()
        executeTaskOutboxSend(scopeKey, taskId, clientMsgId)
    }
    return clientMsgId
}

internal fun PebbleStore.retryFailedTaskMessageImpl(taskId: String, clientMsgId: String) {
    val scopeKey = currentOutboxScope()
    scope.launch {
        executeTaskOutboxSend(scopeKey, taskId, clientMsgId)
    }
}

internal fun PebbleStore.deleteFailedTaskMessageImpl(taskId: String, clientMsgId: String) {
    resolveTaskOutboxByClientMsgId(taskId, clientMsgId)
}

private suspend fun PebbleStore.executeTaskOutboxSend(
    scopeKey: String,
    taskId: String,
    clientMsgId: String,
) {
    val flightKey = "task:$scopeKey:$clientMsgId"
    if (!inFlightOutboxClientIds.add(flightKey)) return
    try {
        val startIdx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        if (startIdx < 0) return
        var entry = outboxTaskEntries[startIdx].copy(status = MessageSendStatus.SENDING, error = null)
        outboxTaskEntries[startIdx] = entry
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()

        if (entry.attachments.any { isPendingOutboxMediaId(it.mediaId) } && entry.botId.isNotBlank()) {
            val uploadedAtts = uploadPendingOutboxAttachments(entry.botId, entry.attachments) { partial ->
                val idx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
                if (idx >= 0) {
                    val refreshed = outboxTaskEntries[idx].copy(attachments = partial)
                    outboxTaskEntries[idx] = refreshed
                    entry = refreshed
                    projectTaskOutboxForActiveScope()
                    persistOutboxAsync()
                }
            }
            val idxAfterUpload = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
            if (idxAfterUpload < 0) return
            entry = outboxTaskEntries[idxAfterUpload].copy(attachments = uploadedAtts)
            outboxTaskEntries[idxAfterUpload] = entry
        }

        val updatedTask: BotTask = try {
            sendToTaskImpl(
                taskId = taskId,
                message = entry.text,
                mediaIds = entry.attachments.map { it.mediaId },
                mode = entry.mode,
                clientMsgId = entry.clientMsgId,
            )
        } catch (expiredErr: Throwable) {
            if (!isAttachmentExpiredError(expiredErr) || entry.attachments.isEmpty() || entry.botId.isBlank()) {
                throw expiredErr
            }
            val refreshedAtts = reuploadExpiredAttachments(entry.botId, entry.attachments, expiredErr)
            val idxAfterReupload = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
            if (idxAfterReupload < 0) return
            entry = outboxTaskEntries[idxAfterReupload].copy(attachments = refreshedAtts)
            outboxTaskEntries[idxAfterReupload] = entry
            projectTaskOutboxForActiveScope()
            persistOutboxAsync()
            sendToTaskImpl(
                taskId = taskId,
                message = entry.text,
                mediaIds = refreshedAtts.map { it.mediaId },
                mode = entry.mode,
                clientMsgId = entry.clientMsgId,
            )
        }

        val cls = classifySendResponse(
            accepted = true,
            appliedMode = updatedTask.appliedMode,
            queueItemId = updatedTask.queueItemId,
            messageId = null,
        )
        val curIdx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        val taskAppliedMode = updatedTask.appliedMode?.trim()?.takeIf { it.isNotEmpty() }
        if (cls.isQueued) {
            if (curIdx >= 0) {
                outboxTaskEntries[curIdx] = outboxTaskEntries[curIdx].copy(
                    status = MessageSendStatus.ACCEPTED_QUEUED,
                    queueItemId = if (cls.queueItemId > 0L) cls.queueItemId else outboxTaskEntries[curIdx].queueItemId,
                    appliedMode = taskAppliedMode ?: "queued",
                    error = null,
                )
            }
            if (currentOutboxScope() == scopeKey) {
                syncTaskOutboxFromServerQueue(taskId, updatedTask.queuedItems)
            }
            projectTaskOutboxForActiveScope()
            persistOutboxAsync()
            return
        }
        if (curIdx >= 0) {
            outboxTaskEntries[curIdx] = outboxTaskEntries[curIdx].copy(
                status = MessageSendStatus.ACCEPTED_DURABLE_PENDING,
                appliedMode = taskAppliedMode,
                error = null,
            )
        }
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
        val lastSeq = taskFetchedSeq[taskId] ?: 0L
        runCatching { fetchTaskEvents(taskId, afterSeq = lastSeq) }
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val failIdx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        if (failIdx >= 0 && !outboxTaskEntries[failIdx].status.isAccepted) {
            val errMsg = errText(e, t("taskSendFailed"))
            outboxTaskEntries[failIdx] = outboxTaskEntries[failIdx].copy(
                status = MessageSendStatus.FAILED,
                error = errMsg,
            )
            projectTaskOutboxForActiveScope()
            persistOutboxAsync()
        }
    } finally {
        inFlightOutboxClientIds.remove(flightKey)
    }
}

// --- Ripple Board Failed Post Handling ---

internal fun PebbleStore.submitRipplePostImpl(
    rippleId: String,
    body: String,
    onSuccess: (() -> Unit)? = null,
) {
    val trimmed = body.trim()
    if (rippleId.isBlank() || trimmed.isEmpty()) return
    scope.launch {
        try {
            postRippleBoardImpl(rippleId, trimmed)
            onSuccess?.invoke()
            val lastSeq = ripplePosts[rippleId]?.lastOrNull()?.seq ?: 0L
            runCatching { fetchRipplePosts(rippleId, afterSeq = lastSeq, limit = 200) }
            runCatching { fetchRipple(rippleId) }
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            val errMsg = errText(e, t("msgSendFailed"))
            val cur = failedRipplePosts[rippleId].orEmpty()
            failedRipplePosts[rippleId] = cur + FailedRipplePost(
                id = UUID.randomUUID().toString(),
                rippleId = rippleId,
                body = trimmed,
                error = errMsg,
                retrying = false,
            )
        }
    }
}

internal fun PebbleStore.retryFailedRipplePostImpl(
    rippleId: String,
    failedId: String,
    onSuccess: (() -> Unit)? = null,
) {
    val list = failedRipplePosts[rippleId].orEmpty()
    val target = list.firstOrNull { it.id == failedId } ?: return
    if (target.retrying) return
    failedRipplePosts[rippleId] = list.map { if (it.id == failedId) it.copy(retrying = true) else it }
    scope.launch {
        try {
            postRippleBoardImpl(rippleId, target.body)
            val after = failedRipplePosts[rippleId].orEmpty().filterNot { it.id == failedId }
            if (after.isEmpty()) failedRipplePosts.remove(rippleId) else failedRipplePosts[rippleId] = after
            onSuccess?.invoke()
            val lastSeq = ripplePosts[rippleId]?.lastOrNull()?.seq ?: 0L
            runCatching { fetchRipplePosts(rippleId, afterSeq = lastSeq, limit = 200) }
            runCatching { fetchRipple(rippleId) }
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            val errMsg = errText(e, t("msgSendFailed"))
            val after = failedRipplePosts[rippleId].orEmpty().map {
                if (it.id == failedId) it.copy(retrying = false, error = errMsg) else it
            }
            if (after.isEmpty()) failedRipplePosts.remove(rippleId) else failedRipplePosts[rippleId] = after
        }
    }
}

internal fun PebbleStore.deleteFailedRipplePostImpl(rippleId: String, failedId: String) {
    val cur = failedRipplePosts[rippleId] ?: return
    val next = cur.filterNot { it.id == failedId }
    if (next.isEmpty()) failedRipplePosts.remove(rippleId) else failedRipplePosts[rippleId] = next
}
