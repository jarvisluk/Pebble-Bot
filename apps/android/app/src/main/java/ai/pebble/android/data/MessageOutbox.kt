package ai.pebble.android.data

import androidx.compose.runtime.Immutable
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromStream
import kotlinx.serialization.json.encodeToStream
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.File
import kotlin.math.abs

internal const val LOCAL_MSG_ID_PREFIX = "local_"
internal const val OUTBOX_MEDIA_SCHEME = "pebble-outbox://"
internal const val PENDING_MEDIA_ID_PREFIX = "pending_"
internal const val LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS = 15_000L
internal const val LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS = 2_000L
internal const val LEGACY_FALLBACK_FORWARD_WINDOW_MS = 120_000L
private const val OUTBOX_SCHEMA_VERSION = 1
private const val MAX_OUTBOX_FILE_BYTES = 4L * 1024L * 1024L

internal fun isPendingOutboxMediaId(mediaId: String?): Boolean {
    val clean = mediaId?.trim().orEmpty()
    return clean.isEmpty() || clean.startsWith(PENDING_MEDIA_ID_PREFIX)
}

internal fun extractMediaIdFromPath(path: String): String? {
    val trimmed = path.trim()
    val prefix = "/api/media/"
    val idx = trimmed.indexOf(prefix)
    if (idx < 0) return null
    val tail = trimmed.substring(idx + prefix.length)
    val idPart = tail.substringBefore('?')
    val decoded = runCatching { java.net.URLDecoder.decode(idPart, "UTF-8") }.getOrDefault(idPart)
    val clean = decoded.trim()
    return clean.ifEmpty { null }
}

internal fun hasBlockingAttachmentLoad(attachments: List<PendingAttachment>): Boolean =
    attachments.any { it.uploading && it.media == null && it.uploadBytes == null }

internal fun sendableAttachments(attachments: List<PendingAttachment>): List<PendingAttachment> =
    attachments.filter { it.error == null && (it.media != null || (it.uploadBytes != null && it.uploadBytes.isNotEmpty())) }

internal fun localMessageIdFor(clientMsgId: String): String = "$LOCAL_MSG_ID_PREFIX$clientMsgId"

internal fun normalizedLocalClientMsgId(msg: ChatMessage): String? {
    val raw = msg.clientMsgId?.trim().orEmpty()
    if (raw.isNotEmpty()) return raw
    if (msg.id.startsWith(LOCAL_MSG_ID_PREFIX)) {
        val tail = msg.id.removePrefix(LOCAL_MSG_ID_PREFIX).trim()
        if (tail.isNotEmpty()) return tail
    }
    return null
}

internal fun mediaMatchesForFallback(local: List<MessageMedia>?, remote: List<MessageMedia>?): Boolean {
    val a = local.orEmpty()
    val b = remote.orEmpty()
    if (a.size != b.size) return false
    if (a.isEmpty()) return true
    val used = BooleanArray(b.size)
    for (lhs in a) {
        val lhsId = lhs.id.trim()
        val lhsName = lhs.name?.trim()?.lowercase().orEmpty()
        var matchedIdx = -1
        for (j in b.indices) {
            if (used[j]) continue
            val rhs = b[j]
            val rhsId = rhs.id.trim()
            if (lhsId.isNotEmpty() && rhsId.isNotEmpty() && lhsId == rhsId) {
                matchedIdx = j
                break
            }
            if (lhs.isImage == rhs.isImage) {
                val rhsName = rhs.name?.trim()?.lowercase().orEmpty()
                if (lhsName.isNotEmpty() && rhsName.isNotEmpty()) {
                    if (lhsName == rhsName) {
                        matchedIdx = j
                        break
                    }
                } else if (lhs.size != null && lhs.size == rhs.size) {
                    matchedIdx = j
                    break
                } else if (lhsName.isEmpty() && rhsName.isEmpty() && lhs.size == null && rhs.size == null) {
                    matchedIdx = j
                    break
                }
            }
        }
        if (matchedIdx < 0) return false
        used[matchedIdx] = true
    }
    return true
}

internal fun isLegacyFallbackMatch(local: ChatMessage, remote: ChatMessage): Boolean {
    if (isSyntheticLocalMessage(remote) || remote.role != "user") return false
    if (!remote.clientMsgId.isNullOrBlank()) return false
    if (!isSyntheticLocalMessage(local) || local.role != "user") return false

    val localBot = local.botId?.trim().orEmpty()
    val remoteBot = remote.botId?.trim().orEmpty()
    if (localBot.isNotEmpty() && remoteBot.isNotEmpty() && localBot != remoteBot) return false

    if (local.body.trim() != remote.body.trim()) return false
    val localReply = local.replyTo?.messageId?.trim().orEmpty()
    val remoteReply = remote.replyTo?.messageId?.trim().orEmpty()
    if (localReply != remoteReply) return false

    if (!mediaMatchesForFallback(local.media, remote.media)) return false

    val localMs = parseIsoInstant(local.createdAt)?.toEpochMilli()
    val remoteMs = parseIsoInstant(remote.createdAt)?.toEpochMilli()
    if (localMs != null && remoteMs != null) {
        val delta = remoteMs - localMs
        if (delta > LEGACY_FALLBACK_FORWARD_WINDOW_MS) return false
        val minDelta = if (local.sendStatus == MessageSendStatus.FAILED) {
            -LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS
        } else {
            -LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS
        }
        return delta >= minDelta
    }
    return local.sendStatus != MessageSendStatus.FAILED
}

internal fun findMatchingLocalPlaceholderIndex(
    existing: List<ChatMessage>,
    incoming: ChatMessage,
    serverSupportsClientMsgIDEcho: Boolean = false,
): Int {
    if (isSyntheticLocalMessage(incoming)) return -1
    val cid = incoming.clientMsgId?.trim().orEmpty()
    if (cid.isNotEmpty()) {
        val localId = localMessageIdFor(cid)
        return existing.indexOfFirst {
            it.id == localId || (isSyntheticLocalMessage(it) && normalizedLocalClientMsgId(it) == cid)
        }
    }
    if (incoming.id.isNotEmpty()) {
        val byServerId = existing.indexOfFirst { isSyntheticLocalMessage(it) && it.id == incoming.id }
        if (byServerId >= 0) return byServerId
    }
    if (serverSupportsClientMsgIDEcho || incoming.role != "user") return -1
    val sendingIdx = existing.indexOfFirst {
        isSyntheticLocalMessage(it) && it.sendStatus != MessageSendStatus.FAILED && isLegacyFallbackMatch(it, incoming)
    }
    if (sendingIdx >= 0) return sendingIdx
    return existing.indexOfFirst {
        isSyntheticLocalMessage(it) && it.sendStatus == MessageSendStatus.FAILED && isLegacyFallbackMatch(it, incoming)
    }
}

internal fun findFallbackMatchedLocalIndices(
    candidates: List<ChatMessage>,
    serverMessages: List<ChatMessage>,
    preExistingServerIds: Set<String> = emptySet(),
    sameListServerOrder: Boolean = false,
): Set<Int> {
    if (candidates.isEmpty() || serverMessages.isEmpty()) return emptySet()
    val usedServer = HashSet<Int>()
    val matched = HashSet<Int>()
    for (matchFailed in booleanArrayOf(false, true)) {
        for (cIdx in candidates.indices) {
            if (cIdx in matched) continue
            val local = candidates[cIdx]
            if (!isSyntheticLocalMessage(local) || local.role != "user") continue
            if ((local.sendStatus == MessageSendStatus.FAILED) != matchFailed) continue
            val localMs = parseIsoInstant(local.createdAt)?.toEpochMilli()
            var chosenServerIdx = -1
            var bestAbsDelta = Long.MAX_VALUE
            for (sIdx in serverMessages.indices) {
                if (sIdx in usedServer) continue
                val remote = serverMessages[sIdx]
                if (!isLegacyFallbackMatch(local, remote)) continue
                if (matchFailed) {
                    if (remote.id.isNotEmpty() && remote.id in preExistingServerIds) continue
                    if (sameListServerOrder && sIdx < cIdx) {
                        val rMs = parseIsoInstant(remote.createdAt)?.toEpochMilli()
                        if (localMs != null && rMs != null && rMs < localMs) continue
                    }
                }
                val rMs = parseIsoInstant(remote.createdAt)?.toEpochMilli()
                val absDelta = if (localMs != null && rMs != null) abs(rMs - localMs) else Long.MAX_VALUE - 1L
                if (absDelta < bestAbsDelta) {
                    bestAbsDelta = absDelta
                    chosenServerIdx = sIdx
                }
            }
            if (chosenServerIdx >= 0) {
                usedServer.add(chosenServerIdx)
                matched.add(cIdx)
            }
        }
    }
    return matched
}

internal fun isAttachmentExpiredError(error: Throwable): Boolean =
    error is HubException && error.isAttachmentExpired

internal fun extractMissingMediaIds(error: Throwable): Set<String> {
    val hub = error as? HubException ?: return emptySet()
    if (!hub.isAttachmentExpired) return emptySet()
    return hub.missingMediaIds.mapNotNull { it.trim().takeIf(String::isNotEmpty) }.toSet()
}

internal fun isQueuedAppliedMode(appliedMode: String?): Boolean {
    val norm = appliedMode?.trim()?.lowercase().orEmpty()
    return norm == "queued" || norm == "queued_front"
}

internal data class SendResponseClassification(
    val isQueued: Boolean,
    val isInstantCommand: Boolean,
    val queueItemId: Long,
    val serverMsgId: String,
)

internal fun classifySendResponse(
    accepted: Boolean?,
    appliedMode: String?,
    queueItemId: Long?,
    messageId: String?,
): SendResponseClassification {
    val qid = if (queueItemId != null && queueItemId > 0L) queueItemId else 0L
    val sid = messageId?.trim().orEmpty()
    val isQueued = isQueuedAppliedMode(appliedMode) || qid > 0L
    val isInstantCommand = accepted != true && !isQueued && sid.isEmpty()
    return SendResponseClassification(
        isQueued = isQueued,
        isInstantCommand = isInstantCommand,
        queueItemId = qid,
        serverMsgId = sid,
    )
}

@Immutable
@Serializable
data class OutboxAttachment(
    val mediaId: String,
    val name: String,
    val mimeType: String = "application/octet-stream",
    val isImage: Boolean = false,
    val url: String = "",
    val size: Long? = null,
    val localFileName: String? = null,
) {
    fun toServerMessageMedia(): MessageMedia {
        val resolvedUrl = url.ifBlank { if (isPendingOutboxMediaId(mediaId)) "" else "/api/media/$mediaId" }
        return MessageMedia(
            id = mediaId,
            kind = if (isImage) "image" else "file",
            url = resolvedUrl,
            mimeType = mimeType,
            name = name,
            size = size,
        )
    }

    fun toMessageMedia(): MessageMedia {
        val resolvedUrl = url.ifBlank {
            localFileName?.takeIf { it.isNotBlank() }?.let { "$OUTBOX_MEDIA_SCHEME$it" }
                ?: "/api/media/$mediaId"
        }
        return MessageMedia(
            id = mediaId,
            kind = if (isImage) "image" else "file",
            url = resolvedUrl,
            mimeType = mimeType,
            name = name,
            size = size,
        )
    }
}

internal fun upgradeLocalMessageOnConfirm(
    local: ChatMessage,
    serverMsgId: String,
    entry: OutboxBotEntry,
): ChatMessage {
    val serverCommentMedia = entry.attachments.takeIf { it.isNotEmpty() }?.map { it.toServerMessageMedia() }
    val mergedMedia = if (entry.forward != null) {
        val fwdMedia = entry.forward.media.orEmpty()
        (fwdMedia + serverCommentMedia.orEmpty()).takeIf { it.isNotEmpty() }
    } else {
        serverCommentMedia
    }
    return local.copy(
        id = serverMsgId,
        media = mergedMedia ?: local.media,
        sendStatus = null,
        sendError = null,
    )
}

@Immutable
@Serializable
data class OutboxBotEntry(
    val scope: String,
    val botId: String,
    val clientMsgId: String,
    val text: String,
    val mode: String? = null,
    val replyTo: MessageReplyTo? = null,
    val forward: PendingForward? = null,
    val attachments: List<OutboxAttachment> = emptyList(),
    val createdAt: String,
    val status: MessageSendStatus = MessageSendStatus.SENDING,
    val error: String? = null,
    val queueItemId: Long? = null,
    val serverMsgId: String? = null,
    val appliedMode: String? = null,
    val seenInServerQueue: Boolean = false,
) {
    val localMessageId: String get() = localMessageIdFor(clientMsgId)

    fun toChatMessage(): ChatMessage {
        val commentMedia = attachments.takeIf { it.isNotEmpty() }?.map { it.toMessageMedia() }
        val fwd = forward
        val resolvedText: String
        val resolvedMedia: List<MessageMedia>?
        val resolvedForwardedFrom: MessageForwardedFrom?
        val resolvedReplyTo: MessageReplyTo?
        if (fwd != null) {
            val fwdText = fwd.text.trim()
            val commentText = text.trim()
            resolvedText = when {
                commentText.isNotEmpty() && fwdText.isNotEmpty() -> "$commentText\n\n$fwdText"
                commentText.isNotEmpty() -> commentText
                else -> fwdText
            }
            if (fwd.isMerged && !fwd.items.isNullOrEmpty()) {
                val allFwdMedia = ArrayList<MessageMedia>()
                val seenMedia = HashSet<String>()
                val projectedItems = fwd.items.map { it ->
                    val itemMediaIds = ArrayList<String>()
                    it.media.orEmpty().forEach { m ->
                        if (m.id.isNotBlank()) {
                            itemMediaIds.add(m.id)
                            if (seenMedia.add(m.id)) allFwdMedia.add(m)
                        }
                    }
                    ForwardedMessageItem(
                        messageId = it.messageId,
                        role = it.role,
                        senderName = it.senderName,
                        createdAt = it.createdAt,
                        text = it.text.trim(),
                        mediaIds = itemMediaIds.takeIf { ids -> ids.isNotEmpty() },
                    )
                }
                resolvedMedia = (allFwdMedia + commentMedia.orEmpty()).takeIf { it.isNotEmpty() }
                resolvedForwardedFrom = MessageForwardedFrom(
                    botId = fwd.sourceBotId,
                    botName = fwd.sourceBotName,
                    messageId = fwd.messageId.ifBlank { projectedItems.firstOrNull()?.messageId.orEmpty() },
                    role = "merged",
                    senderName = fwd.sourceBotName,
                    createdAt = fwd.createdAt ?: projectedItems.firstOrNull()?.createdAt,
                    text = fwdText,
                    mediaIds = allFwdMedia.mapNotNull { it.id.takeIf(String::isNotBlank) },
                    comment = commentText,
                    hasPayload = true,
                    merged = true,
                    items = projectedItems,
                )
            } else {
                val fwdMedia = fwd.media.orEmpty()
                resolvedMedia = (fwdMedia + commentMedia.orEmpty()).takeIf { it.isNotEmpty() }
                resolvedForwardedFrom = MessageForwardedFrom(
                    botId = fwd.sourceBotId,
                    botName = fwd.sourceBotName,
                    messageId = fwd.messageId,
                    role = fwd.role,
                    senderName = fwd.senderName,
                    createdAt = fwd.createdAt,
                    text = fwdText,
                    mediaIds = fwdMedia.mapNotNull { it.id.takeIf(String::isNotBlank) },
                    comment = commentText,
                    hasPayload = true,
                )
            }
            resolvedReplyTo = null
        } else {
            resolvedText = text
            resolvedMedia = commentMedia
            resolvedForwardedFrom = null
            resolvedReplyTo = replyTo
        }
        return ChatMessage(
            id = if (status.isAccepted && !serverMsgId.isNullOrBlank()) serverMsgId else localMessageId,
            botId = botId,
            role = "user",
            text = resolvedText,
            media = resolvedMedia,
            replyTo = resolvedReplyTo,
            forwardedFrom = resolvedForwardedFrom,
            createdAt = createdAt,
            steered = if (status == MessageSendStatus.ACCEPTED_QUEUED) null else if (mode == "steer") true else null,
            clientMsgId = clientMsgId,
            sendStatus = status,
            sendError = if (status.isAccepted) null else error,
            appliedMode = appliedMode,
            queueItemId = if (status == MessageSendStatus.ACCEPTED_QUEUED) queueItemId else null,
        )
    }
}

@Immutable
@Serializable
data class OutboxTaskEntry(
    val scope: String,
    val botId: String,
    val taskId: String,
    val clientMsgId: String,
    val text: String,
    val mode: String? = null,
    val attachments: List<OutboxAttachment> = emptyList(),
    val createdAt: String,
    val status: MessageSendStatus = MessageSendStatus.SENDING,
    val error: String? = null,
    val queueItemId: Long? = null,
    val appliedMode: String? = null,
    val seenInServerQueue: Boolean = false,
) {
    val localMessageId: String get() = localMessageIdFor(clientMsgId)
}

@Immutable
data class FailedRipplePost(
    val id: String,
    val rippleId: String,
    val body: String,
    val error: String,
    val retrying: Boolean = false,
)

@Serializable
internal data class PersistedOutboxSnapshot(
    val version: Int = OUTBOX_SCHEMA_VERSION,
    val bots: List<OutboxBotEntry> = emptyList(),
    val tasks: List<OutboxTaskEntry> = emptyList(),
)

internal data class BotOutboxReconcileResult(
    val messages: List<ChatMessage>,
    val remainingOutbox: List<OutboxBotEntry>,
    val resolvedEntries: List<OutboxBotEntry>,
)

internal fun reconcileBotMessagesWithOutbox(
    messages: List<ChatMessage>,
    outboxEntries: List<OutboxBotEntry>,
    queuedClientMsgIds: Set<String> = emptySet(),
    serverSupportsClientMsgIDEcho: Boolean = false,
): BotOutboxReconcileResult {
    val remoteClientIds = HashSet<String>(queuedClientMsgIds.size + 8)
    for (q in queuedClientMsgIds) {
        if (q.isNotBlank()) remoteClientIds.add(q)
    }
    val durableMsgIds = HashSet<String>(messages.size)
    val legacyServerUsers = ArrayList<ChatMessage>()
    for (m in messages) {
        if (!isSyntheticLocalMessage(m)) {
            if (m.id.isNotEmpty()) durableMsgIds.add(m.id)
            val cid = m.clientMsgId?.trim().orEmpty()
            if (cid.isNotEmpty()) {
                remoteClientIds.add(cid)
            } else if (m.role == "user") {
                legacyServerUsers.add(m)
            }
        }
    }

    val unmatchedOutbox = ArrayList<Pair<Int, OutboxBotEntry>>()
    for (i in outboxEntries.indices) {
        val entry = outboxEntries[i]
        val matchedServerId = !entry.serverMsgId.isNullOrBlank() && entry.serverMsgId in durableMsgIds
        if (entry.clientMsgId !in remoteClientIds && !matchedServerId) {
            unmatchedOutbox.add(i to entry)
        } else {
            remoteClientIds.add(entry.clientMsgId)
        }
    }
    val fallbackMatchedOutboxIdx = HashSet<Int>()
    if (!serverSupportsClientMsgIDEcho && legacyServerUsers.isNotEmpty() && unmatchedOutbox.isNotEmpty()) {
        val matchedLocalPos = findFallbackMatchedLocalIndices(
            candidates = unmatchedOutbox.map { it.second.toChatMessage() },
            serverMessages = legacyServerUsers,
        )
        for (pos in matchedLocalPos) {
            val (origIdx, entry) = unmatchedOutbox[pos]
            fallbackMatchedOutboxIdx.add(origIdx)
            remoteClientIds.add(entry.clientMsgId)
        }
    }

    val remaining = ArrayList<OutboxBotEntry>(outboxEntries.size)
    val resolved = ArrayList<OutboxBotEntry>()
    val remainingByLocalId = HashMap<String, OutboxBotEntry>(outboxEntries.size)
    for (i in outboxEntries.indices) {
        val entry = outboxEntries[i]
        if (entry.clientMsgId in remoteClientIds || i in fallbackMatchedOutboxIdx) {
            resolved.add(entry)
        } else {
            remaining.add(entry)
            remainingByLocalId[entry.localMessageId] = entry
        }
    }

    val fallbackMatchedInMessages = if (serverSupportsClientMsgIDEcho || legacyServerUsers.isEmpty()) {
        emptySet()
    } else {
        findFallbackMatchedLocalIndices(
            candidates = messages,
            serverMessages = messages,
            sameListServerOrder = true,
        )
    }

    val out = ArrayList<ChatMessage>(messages.size + remaining.size)
    val placedClientIds = HashSet<String>(remaining.size)
    for (i in messages.indices) {
        val m = messages[i]
        if (isSyntheticLocalMessage(m)) {
            val cid = normalizedLocalClientMsgId(m)
            if ((cid != null && cid in remoteClientIds) || i in fallbackMatchedInMessages) {
                continue
            }
            if (cid != null) {
                val latest = remainingByLocalId[m.id] ?: remaining.firstOrNull { it.clientMsgId == cid }
                if (latest != null) {
                    if (placedClientIds.add(cid)) {
                        out.add(latest.toChatMessage())
                    }
                    continue
                }
                if (m.sendStatus != null) {
                    continue
                }
            }
        }
        out.add(m)
    }
    for (entry in remaining) {
        if (placedClientIds.add(entry.clientMsgId)) {
            insertMessageOrdered(out, entry.toChatMessage())
        }
    }
    return BotOutboxReconcileResult(
        messages = out,
        remainingOutbox = remaining,
        resolvedEntries = resolved,
    )
}

internal fun filterUnpersistedQueuedItems(
    queuedItems: List<QueuedItem>,
    durableMessages: List<ChatMessage>,
): List<QueuedItem> {
    if (queuedItems.isEmpty() || durableMessages.isEmpty()) return queuedItems
    val persistedClientIds = HashSet<String>()
    for (m in durableMessages) {
        if (isSyntheticLocalMessage(m)) continue
        m.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { persistedClientIds.add(it) }
    }
    if (persistedClientIds.isEmpty()) return queuedItems
    return queuedItems.filterNot { q ->
        val cid = q.clientMsgId?.trim().orEmpty()
        cid.isNotEmpty() && cid in persistedClientIds
    }
}

internal fun filterUnpersistedTaskQueuedItems(
    queuedItems: List<QueuedItem>,
    events: List<BotTaskEvent>,
): List<QueuedItem> {
    if (queuedItems.isEmpty() || events.isEmpty()) return queuedItems
    val persistedClientIds = extractTaskEventClientMsgIds(events)
    if (persistedClientIds.isEmpty()) return queuedItems
    return queuedItems.filterNot { q ->
        val cid = q.clientMsgId?.trim().orEmpty()
        cid.isNotEmpty() && cid in persistedClientIds
    }
}

internal data class BotQueueSyncResult(
    val updatedOutbox: List<OutboxBotEntry>,
    val retiredEntries: List<OutboxBotEntry>,
    val changed: Boolean,
)

internal fun syncBotOutboxWithServerQueue(
    outboxEntries: List<OutboxBotEntry>,
    queuedItems: List<QueuedItem>,
): BotQueueSyncResult {
    if (outboxEntries.isEmpty()) return BotQueueSyncResult(emptyList(), emptyList(), false)
    val queueClientIds = HashSet<String>(queuedItems.size * 2)
    val queueItemIds = HashSet<Long>(queuedItems.size * 2)
    val queueTextByCid = HashMap<String, String>(queuedItems.size * 2)
    val queueTextById = HashMap<Long, String>(queuedItems.size * 2)
    val queueModeByCid = HashMap<String, String>(queuedItems.size * 2)
    val queueModeById = HashMap<Long, String>(queuedItems.size * 2)
    for (q in queuedItems) {
        if (!q.isUserItem) continue
        val cid = q.clientMsgId?.trim().orEmpty()
        if (cid.isNotEmpty()) {
            queueClientIds.add(cid)
            if (q.text.isNotEmpty()) queueTextByCid[cid] = q.text
            if (q.mode.isNotBlank()) queueModeByCid[cid] = q.mode
        }
        if (q.id > 0L) {
            queueItemIds.add(q.id)
            if (q.text.isNotEmpty()) queueTextById[q.id] = q.text
            if (q.mode.isNotBlank()) queueModeById[q.id] = q.mode
        }
    }
    val kept = ArrayList<OutboxBotEntry>(outboxEntries.size)
    val retired = ArrayList<OutboxBotEntry>()
    var changed = false
    for (entry in outboxEntries) {
        val qid = entry.queueItemId
        val inQueueByCid = entry.clientMsgId in queueClientIds
        val inQueueById = qid != null && qid > 0L && qid in queueItemIds
        val inServerQueue = inQueueByCid || inQueueById
        if (entry.status == MessageSendStatus.SENDING) {
            if (inServerQueue && !entry.seenInServerQueue) {
                kept.add(entry.copy(seenInServerQueue = true))
                changed = true
            } else {
                kept.add(entry)
            }
            continue
        }
        if (entry.status != MessageSendStatus.ACCEPTED_QUEUED) {
            kept.add(entry)
            continue
        }
        if (inServerQueue) {
            val serverText = queueTextByCid[entry.clientMsgId] ?: qid?.let { queueTextById[it] }
            val serverMode = queueModeByCid[entry.clientMsgId] ?: qid?.let { queueModeById[it] }
            val resolvedMode = when (serverMode?.trim()?.lowercase()) {
                "queued_front" -> "queued_front"
                "queue", "queued" -> "queued"
                else -> entry.appliedMode
            }
            val nextEntry = entry.copy(
                seenInServerQueue = true,
                text = serverText ?: entry.text,
                appliedMode = resolvedMode,
            )
            if (nextEntry != entry) changed = true
            kept.add(nextEntry)
        } else if (entry.seenInServerQueue) {
            retired.add(entry)
            changed = true
        } else {
            kept.add(entry)
        }
    }
    return BotQueueSyncResult(
        updatedOutbox = if (changed) kept else outboxEntries,
        retiredEntries = retired,
        changed = changed,
    )
}

internal data class TaskQueueSyncResult(
    val updatedOutbox: List<OutboxTaskEntry>,
    val retiredEntries: List<OutboxTaskEntry>,
    val changed: Boolean,
)

internal fun syncTaskOutboxWithServerQueue(
    outboxEntries: List<OutboxTaskEntry>,
    queuedItems: List<QueuedItem>,
): TaskQueueSyncResult {
    if (outboxEntries.isEmpty()) return TaskQueueSyncResult(emptyList(), emptyList(), false)
    val queueClientIds = HashSet<String>(queuedItems.size * 2)
    val queueItemIds = HashSet<Long>(queuedItems.size * 2)
    val queueTextByCid = HashMap<String, String>(queuedItems.size * 2)
    val queueTextById = HashMap<Long, String>(queuedItems.size * 2)
    val queueModeByCid = HashMap<String, String>(queuedItems.size * 2)
    val queueModeById = HashMap<Long, String>(queuedItems.size * 2)
    for (q in queuedItems) {
        if (!q.isUserItem) continue
        val cid = q.clientMsgId?.trim().orEmpty()
        if (cid.isNotEmpty()) {
            queueClientIds.add(cid)
            if (q.text.isNotEmpty()) queueTextByCid[cid] = q.text
            if (q.mode.isNotBlank()) queueModeByCid[cid] = q.mode
        }
        if (q.id > 0L) {
            queueItemIds.add(q.id)
            if (q.text.isNotEmpty()) queueTextById[q.id] = q.text
            if (q.mode.isNotBlank()) queueModeById[q.id] = q.mode
        }
    }
    val kept = ArrayList<OutboxTaskEntry>(outboxEntries.size)
    val retired = ArrayList<OutboxTaskEntry>()
    var changed = false
    for (entry in outboxEntries) {
        val qid = entry.queueItemId
        val inQueueByCid = entry.clientMsgId in queueClientIds
        val inQueueById = qid != null && qid > 0L && qid in queueItemIds
        val inServerQueue = inQueueByCid || inQueueById
        if (entry.status == MessageSendStatus.SENDING) {
            if (inServerQueue && !entry.seenInServerQueue) {
                kept.add(entry.copy(seenInServerQueue = true))
                changed = true
            } else {
                kept.add(entry)
            }
            continue
        }
        if (entry.status != MessageSendStatus.ACCEPTED_QUEUED) {
            kept.add(entry)
            continue
        }
        if (inServerQueue) {
            val serverText = queueTextByCid[entry.clientMsgId] ?: qid?.let { queueTextById[it] }
            val serverMode = queueModeByCid[entry.clientMsgId] ?: qid?.let { queueModeById[it] }
            val resolvedMode = when (serverMode?.trim()?.lowercase()) {
                "queued_front" -> "queued_front"
                "queue", "queued" -> "queued"
                else -> entry.appliedMode
            }
            val nextEntry = entry.copy(
                seenInServerQueue = true,
                text = serverText ?: entry.text,
                appliedMode = resolvedMode,
            )
            if (nextEntry != entry) changed = true
            kept.add(nextEntry)
        } else if (entry.seenInServerQueue) {
            retired.add(entry)
            changed = true
        } else {
            kept.add(entry)
        }
    }
    return TaskQueueSyncResult(
        updatedOutbox = if (changed) kept else outboxEntries,
        retiredEntries = retired,
        changed = changed,
    )
}

internal fun updateBotOutboxTextByQueueId(
    entries: List<OutboxBotEntry>,
    scope: String,
    botId: String,
    itemId: Long,
    clientMsgId: String? = null,
    newText: String,
): List<OutboxBotEntry> {
    if (entries.isEmpty() || botId.isBlank()) return entries
    val cid = clientMsgId?.trim().orEmpty()
    var changed = false
    val out = entries.map { e ->
        val matches = e.scope == scope && e.botId == botId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches && e.text != newText) {
            changed = true
            e.copy(text = newText)
        } else {
            e
        }
    }
    return if (changed) out else entries
}

internal fun updateTaskOutboxTextByQueueId(
    entries: List<OutboxTaskEntry>,
    scope: String,
    taskId: String,
    itemId: Long,
    clientMsgId: String? = null,
    newText: String,
): List<OutboxTaskEntry> {
    if (entries.isEmpty() || taskId.isBlank()) return entries
    val cid = clientMsgId?.trim().orEmpty()
    var changed = false
    val out = entries.map { e ->
        val matches = e.scope == scope && e.taskId == taskId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches && e.text != newText) {
            changed = true
            e.copy(text = newText)
        } else {
            e
        }
    }
    return if (changed) out else entries
}

internal fun updateBotOutboxAppliedModeByQueueId(
    entries: List<OutboxBotEntry>,
    scope: String,
    botId: String,
    itemId: Long,
    clientMsgId: String? = null,
    appliedMode: String,
): List<OutboxBotEntry> {
    if (entries.isEmpty() || botId.isBlank()) return entries
    val cid = clientMsgId?.trim().orEmpty()
    var changed = false
    val out = entries.map { e ->
        val matches = e.scope == scope && e.botId == botId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches && e.appliedMode != appliedMode) {
            changed = true
            e.copy(appliedMode = appliedMode)
        } else {
            e
        }
    }
    return if (changed) out else entries
}

internal fun updateTaskOutboxAppliedModeByQueueId(
    entries: List<OutboxTaskEntry>,
    scope: String,
    taskId: String,
    itemId: Long,
    clientMsgId: String? = null,
    appliedMode: String,
): List<OutboxTaskEntry> {
    if (entries.isEmpty() || taskId.isBlank()) return entries
    val cid = clientMsgId?.trim().orEmpty()
    var changed = false
    val out = entries.map { e ->
        val matches = e.scope == scope && e.taskId == taskId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches && e.appliedMode != appliedMode) {
            changed = true
            e.copy(appliedMode = appliedMode)
        } else {
            e
        }
    }
    return if (changed) out else entries
}

internal fun retireBotOutboxEntriesByQueueId(
    entries: List<OutboxBotEntry>,
    scope: String,
    botId: String,
    itemId: Long,
    clientMsgId: String? = null,
): Pair<List<OutboxBotEntry>, List<OutboxBotEntry>> {
    if (entries.isEmpty() || botId.isBlank()) return entries to emptyList()
    val cid = clientMsgId?.trim().orEmpty()
    val kept = ArrayList<OutboxBotEntry>(entries.size)
    val removed = ArrayList<OutboxBotEntry>()
    for (e in entries) {
        val matches = e.scope == scope && e.botId == botId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches) removed.add(e) else kept.add(e)
    }
    return (if (removed.isEmpty()) entries else kept) to removed
}

internal fun retireTaskOutboxEntriesByQueueId(
    entries: List<OutboxTaskEntry>,
    scope: String,
    taskId: String,
    itemId: Long,
    clientMsgId: String? = null,
): Pair<List<OutboxTaskEntry>, List<OutboxTaskEntry>> {
    if (entries.isEmpty() || taskId.isBlank()) return entries to emptyList()
    val cid = clientMsgId?.trim().orEmpty()
    val kept = ArrayList<OutboxTaskEntry>(entries.size)
    val removed = ArrayList<OutboxTaskEntry>()
    for (e in entries) {
        val matches = e.scope == scope && e.taskId == taskId &&
            ((itemId > 0L && e.queueItemId == itemId) || (cid.isNotEmpty() && e.clientMsgId == cid))
        if (matches) removed.add(e) else kept.add(e)
    }
    return (if (removed.isEmpty()) entries else kept) to removed
}

internal fun projectBotMessages(
    durable: List<ChatMessage>,
    queuedItems: List<QueuedItem>,
    outboxEntries: List<OutboxBotEntry>,
    serverSupportsClientMsgIDEcho: Boolean = false,
): List<ChatMessage> {
    if (outboxEntries.isEmpty()) return durable
    val durableCheck = reconcileBotMessagesWithOutbox(
        messages = durable,
        outboxEntries = outboxEntries,
        queuedClientMsgIds = emptySet(),
        serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho,
    )
    val activeOutbox = durableCheck.remainingOutbox
    if (activeOutbox.isEmpty()) return durable

    val trayClientIds = HashSet<String>()
    val trayQueueIds = HashSet<Long>()
    for (q in queuedItems) {
        if (!q.isUserItem) continue
        q.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { trayClientIds.add(it) }
        if (q.id > 0L) trayQueueIds.add(q.id)
    }
    val visibleOutbox = activeOutbox.filter { entry ->
        if (entry.clientMsgId in trayClientIds) return@filter false
        val qid = entry.queueItemId
        if (qid != null && qid > 0L && qid in trayQueueIds) return@filter false
        if (entry.status == MessageSendStatus.ACCEPTED_QUEUED && entry.seenInServerQueue) return@filter false
        true
    }
    if (visibleOutbox.isEmpty()) return durable

    val projected = ArrayList<ChatMessage>(durable.size + visibleOutbox.size)
    projected.addAll(durable)
    for (entry in visibleOutbox) {
        insertMessageOrdered(projected, entry.toChatMessage())
    }
    return projected
}

internal fun projectTaskOutboxEntries(
    events: List<BotTaskEvent>,
    queuedItems: List<QueuedItem>,
    outboxEntries: List<OutboxTaskEntry>,
    serverSupportsClientMsgIDEcho: Boolean = false,
): List<OutboxTaskEntry> {
    if (outboxEntries.isEmpty()) return emptyList()
    val durableCheck = reconcileTaskOutboxWithEvents(
        outboxEntries = outboxEntries,
        events = events,
        queuedClientMsgIds = emptySet(),
        serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho,
    )
    val activeOutbox = durableCheck.remainingOutbox
    if (activeOutbox.isEmpty()) return emptyList()

    val trayClientIds = HashSet<String>()
    val trayQueueIds = HashSet<Long>()
    for (q in queuedItems) {
        if (!q.isUserItem) continue
        q.clientMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { trayClientIds.add(it) }
        if (q.id > 0L) trayQueueIds.add(q.id)
    }
    return activeOutbox.filter { entry ->
        if (entry.clientMsgId in trayClientIds) return@filter false
        val qid = entry.queueItemId
        if (qid != null && qid > 0L && qid in trayQueueIds) return@filter false
        if (entry.status == MessageSendStatus.ACCEPTED_QUEUED && entry.seenInServerQueue) return@filter false
        true
    }
}

internal fun extractTaskEventClientMsgIds(events: List<BotTaskEvent>): Set<String> {
    if (events.isEmpty()) return emptySet()
    val ids = HashSet<String>()
    for (ev in events) {
        if (ev.eventType != "message") continue
        val cid = (ev.payload as? JsonObject)?.get("clientMsgId")?.asDisplayString()?.trim().orEmpty()
        if (cid.isNotEmpty()) ids.add(cid)
    }
    return ids
}

internal data class TaskOutboxReconcileResult(
    val remainingOutbox: List<OutboxTaskEntry>,
    val resolvedEntries: List<OutboxTaskEntry>,
)

internal fun reconcileTaskOutboxWithEvents(
    outboxEntries: List<OutboxTaskEntry>,
    events: List<BotTaskEvent>,
    queuedClientMsgIds: Set<String> = emptySet(),
    serverSupportsClientMsgIDEcho: Boolean = false,
): TaskOutboxReconcileResult {
    if (outboxEntries.isEmpty()) {
        return TaskOutboxReconcileResult(emptyList(), emptyList())
    }
    val remoteIds = HashSet<String>(queuedClientMsgIds.size + 8)
    for (q in queuedClientMsgIds) {
        if (q.isNotBlank()) remoteIds.add(q)
    }
    remoteIds.addAll(extractTaskEventClientMsgIds(events))
    data class LegacyTaskUserEvent(val text: String, val mediaCount: Int, val createdAt: String?)
    val legacyUserEvents = ArrayList<LegacyTaskUserEvent>()
    if (!serverSupportsClientMsgIDEcho) {
        for (ev in events) {
            if (ev.eventType != "message") continue
            val obj = ev.payload as? JsonObject ?: continue
            val cid = obj["clientMsgId"]?.asDisplayString()?.trim().orEmpty()
            if (cid.isNotEmpty()) continue
            val role = obj["role"]?.asDisplayString()?.trim().orEmpty()
            if (role != "user") continue
            val text = obj["text"]?.asDisplayString()?.trim().orEmpty()
            val mediaCount = (obj["media"] as? JsonArray)?.size ?: 0
            legacyUserEvents.add(LegacyTaskUserEvent(text, mediaCount, ev.createdAt))
        }
    }
    if (remoteIds.isEmpty() && legacyUserEvents.isEmpty()) {
        return TaskOutboxReconcileResult(outboxEntries, emptyList())
    }
    val usedLegacy = HashSet<Int>()
    val remaining = ArrayList<OutboxTaskEntry>(outboxEntries.size)
    val resolved = ArrayList<OutboxTaskEntry>()
    for (entry in outboxEntries) {
        if (entry.clientMsgId in remoteIds) {
            resolved.add(entry)
            continue
        }
        if (serverSupportsClientMsgIDEcho) {
            remaining.add(entry)
            continue
        }
        val entryText = entry.text.trim()
        val entryMediaCount = entry.attachments.size
        val localMs = parseIsoInstant(entry.createdAt)?.toEpochMilli()
        val minDelta = if (entry.status == MessageSendStatus.FAILED) {
            -LEGACY_FALLBACK_BACKWARD_SKEW_FAILED_MS
        } else {
            -LEGACY_FALLBACK_BACKWARD_SKEW_SENDING_MS
        }
        var matchedLegacyIdx = -1
        for (j in legacyUserEvents.indices) {
            if (j in usedLegacy) continue
            val ev = legacyUserEvents[j]
            if (ev.text != entryText || ev.mediaCount != entryMediaCount) continue
            val remoteMs = parseIsoInstant(ev.createdAt)?.toEpochMilli()
            val timeOk = if (localMs != null && remoteMs != null) {
                val delta = remoteMs - localMs
                delta in minDelta..LEGACY_FALLBACK_FORWARD_WINDOW_MS
            } else {
                entry.status != MessageSendStatus.FAILED
            }
            if (timeOk) {
                matchedLegacyIdx = j
                break
            }
        }
        if (matchedLegacyIdx >= 0) {
            usedLegacy.add(matchedLegacyIdx)
            resolved.add(entry)
        } else {
            remaining.add(entry)
        }
    }
    return TaskOutboxReconcileResult(remaining, resolved)
}

internal data class IncomingLocalReconcileResult(
    val messages: List<ChatMessage>,
    val replaced: Boolean,
    val matchedClientMsgId: String? = null,
)

internal fun reconcileIncomingMessageWithLocal(
    existing: List<ChatMessage>,
    incoming: ChatMessage,
    serverSupportsClientMsgIDEcho: Boolean = false,
): IncomingLocalReconcileResult {
    if (isSyntheticLocalMessage(incoming)) {
        return IncomingLocalReconcileResult(existing, replaced = false, matchedClientMsgId = null)
    }
    val localIdx = findMatchingLocalPlaceholderIndex(existing, incoming, serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho)
    if (localIdx < 0) {
        return IncomingLocalReconcileResult(existing, replaced = false, matchedClientMsgId = incoming.clientMsgId?.takeIf { it.isNotBlank() })
    }
    val matchedCid = normalizedLocalClientMsgId(existing[localIdx]) ?: incoming.clientMsgId?.takeIf { it.isNotBlank() }
    val next = ArrayList<ChatMessage>(existing.size)
    for (i in existing.indices) {
        if (i == localIdx) {
            next.add(incoming)
        } else {
            val item = existing[i]
            if (matchedCid != null && isSyntheticLocalMessage(item) && normalizedLocalClientMsgId(item) == matchedCid) continue
            next.add(item)
        }
    }
    return IncomingLocalReconcileResult(next, replaced = true, matchedClientMsgId = matchedCid)
}

internal fun replaceOrInsertIncomingWithClientMsgId(
    existing: List<ChatMessage>,
    incoming: ChatMessage,
): Pair<List<ChatMessage>, Boolean> {
    val res = reconcileIncomingMessageWithLocal(existing, incoming)
    return res.messages to res.replaced
}

internal class MessageOutboxStore(
    private val storageFile: File,
    private val attachmentsDir: File,
) {
    private val ioLock = Any()

    @OptIn(ExperimentalSerializationApi::class)
    fun loadAndDowngradeStaleSending(defaultError: String = ""): PersistedOutboxSnapshot = synchronized(ioLock) {
        if (!storageFile.isFile) {
            pruneOrphanAttachmentsLocked(emptySet())
            return PersistedOutboxSnapshot()
        }
        val raw = runCatching {
            if (storageFile.length() > MAX_OUTBOX_FILE_BYTES) {
                storageFile.delete()
                return@runCatching null
            }
            BufferedInputStream(storageFile.inputStream()).use { stream ->
                HubJson.decodeFromStream<PersistedOutboxSnapshot>(stream)
            }
        }.getOrElse {
            runCatching { storageFile.delete() }
            null
        } ?: run {
            pruneOrphanAttachmentsLocked(emptySet())
            return PersistedOutboxSnapshot()
        }

        if (raw.version != OUTBOX_SCHEMA_VERSION) {
            runCatching { storageFile.delete() }
            pruneOrphanAttachmentsLocked(emptySet())
            return PersistedOutboxSnapshot()
        }

        val fallbackErr = defaultError.trim().ifEmpty { null }
        var changed = false
        val downgradedBots = raw.bots.map { entry ->
            if (entry.status == MessageSendStatus.SENDING) {
                changed = true
                entry.copy(
                    status = MessageSendStatus.FAILED,
                    error = entry.error?.takeIf { it.isNotBlank() } ?: fallbackErr,
                )
            } else {
                entry
            }
        }
        val downgradedTasks = raw.tasks.map { entry ->
            if (entry.status == MessageSendStatus.SENDING) {
                changed = true
                entry.copy(
                    status = MessageSendStatus.FAILED,
                    error = entry.error?.takeIf { it.isNotBlank() } ?: fallbackErr,
                )
            } else {
                entry
            }
        }
        val snapshot = PersistedOutboxSnapshot(
            version = OUTBOX_SCHEMA_VERSION,
            bots = downgradedBots,
            tasks = downgradedTasks,
        )
        if (changed) {
            writeSnapshotLocked(snapshot)
        }
        val referenced = HashSet<String>()
        downgradedBots.forEach { e -> e.attachments.forEach { a -> a.localFileName?.let { referenced.add(it) } } }
        downgradedTasks.forEach { e -> e.attachments.forEach { a -> a.localFileName?.let { referenced.add(it) } } }
        pruneOrphanAttachmentsLocked(referenced)
        snapshot
    }

    fun saveSnapshot(bots: List<OutboxBotEntry>, tasks: List<OutboxTaskEntry>) = synchronized(ioLock) {
        // Persist only sending/failed entries so cold reload never turns already-accepted
        // (ACCEPTED_QUEUED / ACCEPTED_DURABLE_PENDING) entries into bogus failed retries.
        val durableBots = bots.filter { !it.scope.startsWith("ephemeral") && !it.status.isAccepted }
        val durableTasks = tasks.filter { !it.scope.startsWith("ephemeral") && !it.status.isAccepted }
        writeSnapshotLocked(
            PersistedOutboxSnapshot(
                version = OUTBOX_SCHEMA_VERSION,
                bots = durableBots,
                tasks = durableTasks,
            ),
        )
    }

    fun stageAttachmentFile(clientMsgId: String, index: Int, name: String, bytes: ByteArray): String? = synchronized(ioLock) {
        if (bytes.isEmpty()) return null
        runCatching {
            if (!attachmentsDir.exists()) attachmentsDir.mkdirs()
            val safeId = sanitizeTempFileName(clientMsgId, "msg")
            val safeName = sanitizeTempFileName(name, "attachment_$index")
            val fileName = "${safeId}_${index}_$safeName"
            val dest = File(attachmentsDir, fileName)
            val tmp = File(attachmentsDir, ".$fileName.${System.nanoTime()}.tmp")
            try {
                tmp.writeBytes(bytes)
                if (!tmp.renameTo(dest)) {
                    dest.writeBytes(bytes)
                }
            } finally {
                if (tmp.exists()) tmp.delete()
            }
            fileName
        }.getOrNull()
    }

    fun readAttachmentBytes(localFileName: String?): ByteArray? = synchronized(ioLock) {
        val safe = localFileName?.trim().orEmpty()
        if (safe.isEmpty() || safe.contains('/') || safe.contains('\\') || safe == "." || safe == "..") {
            return null
        }
        val file = File(attachmentsDir, safe)
        if (!file.isFile) return null
        runCatching { file.readBytes() }.getOrNull()
    }

    fun cleanupAttachmentFiles(attachments: List<OutboxAttachment>) = synchronized(ioLock) {
        for (att in attachments) {
            val safe = att.localFileName?.trim().orEmpty()
            if (safe.isEmpty() || safe.contains('/') || safe.contains('\\') || safe == "." || safe == "..") continue
            runCatching { File(attachmentsDir, safe).delete() }
        }
    }

    fun removeScope(scope: String, allBots: List<OutboxBotEntry>, allTasks: List<OutboxTaskEntry>): Pair<List<OutboxBotEntry>, List<OutboxTaskEntry>> = synchronized(ioLock) {
        val removedBots = allBots.filter { it.scope == scope }
        val removedTasks = allTasks.filter { it.scope == scope }
        removedBots.forEach { cleanupAttachmentFiles(it.attachments) }
        removedTasks.forEach { cleanupAttachmentFiles(it.attachments) }
        val nextBots = allBots.filterNot { it.scope == scope }
        val nextTasks = allTasks.filterNot { it.scope == scope }
        saveSnapshot(nextBots, nextTasks)
        nextBots to nextTasks
    }

    @OptIn(ExperimentalSerializationApi::class)
    private fun writeSnapshotLocked(snapshot: PersistedOutboxSnapshot) {
        runCatching {
            if (snapshot.bots.isEmpty() && snapshot.tasks.isEmpty()) {
                if (storageFile.exists()) storageFile.delete()
                return
            }
            storageFile.parentFile?.let { parent -> if (!parent.exists()) parent.mkdirs() }
            val tmp = File(storageFile.parentFile, ".${storageFile.name}.${System.nanoTime()}.tmp")
            try {
                BufferedOutputStream(tmp.outputStream()).use { stream ->
                    HubJson.encodeToStream(snapshot, stream)
                }
                if (!tmp.renameTo(storageFile)) {
                    BufferedOutputStream(storageFile.outputStream()).use { stream ->
                        HubJson.encodeToStream(snapshot, stream)
                    }
                }
            } finally {
                if (tmp.exists()) tmp.delete()
            }
        }
    }

    private fun pruneOrphanAttachmentsLocked(referencedFileNames: Set<String>) {
        val files = attachmentsDir.listFiles() ?: return
        for (f in files) {
            if (!f.isFile) continue
            if (f.name !in referencedFileNames) {
                runCatching { f.delete() }
            }
        }
    }
}
