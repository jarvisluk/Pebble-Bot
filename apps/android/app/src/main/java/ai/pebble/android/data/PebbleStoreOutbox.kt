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

internal fun PebbleStore.projectOutboxForActiveScope() {
    projectTaskOutboxForActiveScope()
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
    val matching = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    val queuedClientIds = botById(botId)?.queuedItems.orEmpty()
        .mapNotNullTo(HashSet()) { it.clientMsgId?.takeIf(String::isNotBlank) }
    val hasLocalPlaceholder = candidateMessages.any { isSyntheticLocalMessage(it) }
    if (matching.isEmpty() && queuedClientIds.isEmpty() && !hasLocalPlaceholder) return candidateMessages
    val res = reconcileBotMessagesWithOutbox(
        messages = candidateMessages,
        outboxEntries = matching,
        queuedClientMsgIds = queuedClientIds,
    )
    if (res.resolvedEntries.isNotEmpty()) {
        val resolvedIds = res.resolvedEntries.mapTo(HashSet()) { it.clientMsgId }
        outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId && it.clientMsgId in resolvedIds }
        for (r in res.resolvedEntries) {
            cleanupOutboxAttachmentsAsync(r.attachments)
        }
        persistOutboxAsync()
    }
    return res.messages
}

internal fun PebbleStore.resolveBotOutboxForIncomingMessage(
    botId: String,
    msg: ChatMessage,
    matchedClientMsgId: String? = null,
) {
    if (botId.isBlank() || isSyntheticLocalMessage(msg)) return
    val cids = HashSet<String>()
    msg.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { cids.add(it) }
    matchedClientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { cids.add(it) }
    if (cids.isEmpty() && msg.role == "user") {
        val scopeKey = currentOutboxScope()
        val matching = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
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
        persistOutboxAsync()
    }
    if (removeLocalPlaceholder) {
        removeLocalBotMessage(botId, cid)
    }
}

internal fun PebbleStore.resolveBotOutboxFromQueuedItems(botId: String, queuedItems: List<QueuedItem>?) {
    if (botId.isBlank() || queuedItems.isNullOrEmpty()) return
    for (item in queuedItems) {
        val cid = item.clientMsgId?.trim().orEmpty()
        if (cid.isNotEmpty()) {
            resolveBotOutboxByClientMsgId(botId, cid, removeLocalPlaceholder = true)
        }
    }
}

internal fun PebbleStore.removeBotOutboxForBot(botId: String) {
    if (botId.isBlank()) return
    val scopeKey = currentOutboxScope()
    val removed = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId }
    if (removed.isNotEmpty()) {
        outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId }
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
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
    persistOutboxAsync()
}

internal fun PebbleStore.upsertLocalBotMessage(botId: String, localMsg: ChatMessage) {
    val cur = msgs[botId].orEmpty()
    val idx = cur.indexOfFirst {
        it.id == localMsg.id ||
            (isSyntheticLocalMessage(it) && !localMsg.clientMsgId.isNullOrBlank() && it.clientMsgId == localMsg.clientMsgId)
    }
    val next = if (idx >= 0) {
        ArrayList<ChatMessage>(cur.size).apply {
            addAll(cur)
            this[idx] = localMsg
        }
    } else {
        ArrayList<ChatMessage>(cur.size + 1).apply {
            addAll(cur)
            insertMessageOrdered(this, localMsg)
        }
    }
    setBotMessagesDirect(botId, next)
}

internal fun PebbleStore.removeLocalBotMessage(botId: String, clientMsgId: String) {
    val cur = msgs[botId] ?: return
    val localId = localMessageIdFor(clientMsgId)
    val next = cur.filterNot {
        it.id == localId || (isSyntheticLocalMessage(it) && it.clientMsgId == clientMsgId)
    }
    if (next.size != cur.size) {
        setBotMessagesDirect(botId, next)
    }
}

internal fun PebbleStore.submitChatMessageImpl(
    botId: String,
    text: String,
    attachments: List<PendingAttachment> = emptyList(),
    mode: String? = null,
    replyTo: MessageReplyTo? = null,
): String? {
    val trimmed = text.trim()
    val sendable = sendableAttachments(attachments)
    if (trimmed.isEmpty() && sendable.isEmpty()) return null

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
        replyTo = replyTo,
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

        val resp: TextResp = try {
            sendMessageRawImpl(
                botId = botId,
                text = entry.text,
                mediaIds = entry.attachments.map { it.mediaId },
                mode = entry.mode,
                replyTo = entry.replyTo,
                clientMsgId = entry.clientMsgId,
            )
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
            sendMessageRawImpl(
                botId = botId,
                text = entry.text,
                mediaIds = refreshedAtts.map { it.mediaId },
                mode = entry.mode,
                replyTo = entry.replyTo,
                clientMsgId = entry.clientMsgId,
            )
        }

        // Send succeeded!
        val trimmed = entry.text.trim()
        val isQueued = isQueuedAppliedMode(resp.appliedMode)
        val isInstantCommand = resp.accepted != true

        if (isInstantCommand) {
            if ((trimmed in listOf("/bots", "/status", "/reset", "/mode", "/project") ||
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
                        createdAt = Instant.now().toString(),
                    ),
                )
            }
            if (trimmed == "/reset" || trimmed.startsWith("/mode ") || trimmed.startsWith("/project ")) {
                runCatching { refreshBots() }
            }
        }

        // Remove entry from durable outbox & clean up cached attachment copies
        val removed = outboxBotEntries.filter { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        outboxBotEntries.removeAll { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        persistOutboxAsync()

        if (currentOutboxScope() == scopeKey) {
            if (isQueued || isInstantCommand) {
                removeLocalBotMessage(botId, clientMsgId)
            } else {
                val cur = msgs[botId].orEmpty()
                val serverMsgId = resp.messageId?.trim().orEmpty()
                val localSnapshot = entry.toChatMessage()
                val alreadyHasRemote = cur.any { m ->
                    !isSyntheticLocalMessage(m) && (
                        (serverMsgId.isNotEmpty() && m.id == serverMsgId) ||
                            m.clientMsgId == clientMsgId ||
                            isLegacyFallbackMatch(localSnapshot, m)
                        )
                }
                if (alreadyHasRemote) {
                    removeLocalBotMessage(botId, clientMsgId)
                } else if (serverMsgId.isNotEmpty()) {
                    val localId = localMessageIdFor(clientMsgId)
                    val localIdx = cur.indexOfFirst { it.id == localId || (isSyntheticLocalMessage(it) && normalizedLocalClientMsgId(it) == clientMsgId) }
                    if (localIdx >= 0) {
                        val updatedLocal = upgradeLocalMessageOnConfirm(cur[localIdx], serverMsgId, entry)
                        val next = ArrayList<ChatMessage>(cur.size).apply {
                            addAll(cur)
                            this[localIdx] = updatedLocal
                        }
                        setBotMessagesDirect(botId, next)
                        messageEtags.remove(botId)
                        scheduleBotCachePersist(botId)
                    }
                    if (resp.deduplicated == true) {
                        scope.launch { runCatching { loadMessages(botId, force = true) } }
                    }
                } else {
                    // Ultra-legacy backend returned accepted:true without messageId:
                    // schedule a safety refresh if SSE does not replace the placeholder shortly.
                    val localId = localMessageIdFor(clientMsgId)
                    scope.launch {
                        delay(1500L)
                        if (currentOutboxScope() != scopeKey || !isConnected) return@launch
                        val stillLocal = msgs[botId].orEmpty().any {
                            it.id == localId || (isSyntheticLocalMessage(it) && normalizedLocalClientMsgId(it) == clientMsgId)
                        }
                        if (stillLocal) {
                            runCatching { loadMessages(botId, force = true) }
                        }
                    }
                }
            }
        }
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val failIdx = outboxBotEntries.indexOfFirst { it.scope == scopeKey && it.botId == botId && it.clientMsgId == clientMsgId }
        if (failIdx >= 0) {
            val errMsg = errText(e, t("msgSendFailed"))
            val failedEntry = outboxBotEntries[failIdx].copy(
                status = MessageSendStatus.FAILED,
                error = errMsg,
            )
            outboxBotEntries[failIdx] = failedEntry
            if (currentOutboxScope() == scopeKey) {
                upsertLocalBotMessage(botId, failedEntry.toChatMessage())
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
    val queuedIds = queuedItems.orEmpty().mapNotNullTo(HashSet()) { it.clientMsgId?.takeIf(String::isNotBlank) }
    val res = reconcileTaskOutboxWithEvents(entries, events, queuedIds)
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

        if (!isQueuedAppliedMode(updatedTask.appliedMode)) {
            val lastSeq = taskFetchedSeq[taskId] ?: 0L
            runCatching { fetchTaskEvents(taskId, afterSeq = lastSeq) }
        }
        val removed = outboxTaskEntries.filter { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        outboxTaskEntries.removeAll { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        removed.forEach { cleanupOutboxAttachmentsAsync(it.attachments) }
        projectTaskOutboxForActiveScope()
        persistOutboxAsync()
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: Throwable) {
        val failIdx = outboxTaskEntries.indexOfFirst { it.scope == scopeKey && it.taskId == taskId && it.clientMsgId == clientMsgId }
        if (failIdx >= 0) {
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
