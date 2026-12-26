package ai.pebble.android.data

import androidx.compose.runtime.Immutable
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromStream
import kotlinx.serialization.json.encodeToStream
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.File

internal const val LOCAL_MSG_ID_PREFIX = "local_"
internal const val OUTBOX_MEDIA_SCHEME = "pebble-outbox://"
private const val OUTBOX_SCHEMA_VERSION = 1
private const val MAX_OUTBOX_FILE_BYTES = 4L * 1024L * 1024L

internal fun localMessageIdFor(clientMsgId: String): String = "$LOCAL_MSG_ID_PREFIX$clientMsgId"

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
    fun toMessageMedia(): MessageMedia {
        val resolvedUrl = localFileName?.takeIf { it.isNotBlank() }?.let { "$OUTBOX_MEDIA_SCHEME$it" }
            ?: url.ifBlank { "/api/media/$mediaId" }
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

@Immutable
@Serializable
data class OutboxBotEntry(
    val scope: String,
    val botId: String,
    val clientMsgId: String,
    val text: String,
    val mode: String? = null,
    val replyTo: MessageReplyTo? = null,
    val attachments: List<OutboxAttachment> = emptyList(),
    val createdAt: String,
    val status: MessageSendStatus = MessageSendStatus.SENDING,
    val error: String? = null,
) {
    val localMessageId: String get() = localMessageIdFor(clientMsgId)

    fun toChatMessage(): ChatMessage = ChatMessage(
        id = localMessageId,
        botId = botId,
        role = "user",
        text = text,
        media = attachments.takeIf { it.isNotEmpty() }?.map { it.toMessageMedia() },
        replyTo = replyTo,
        createdAt = createdAt,
        clientMsgId = clientMsgId,
        sendStatus = status,
        sendError = error,
    )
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
): BotOutboxReconcileResult {
    val remoteClientIds = HashSet<String>(queuedClientMsgIds.size + 8)
    for (q in queuedClientMsgIds) {
        if (q.isNotBlank()) remoteClientIds.add(q)
    }
    for (m in messages) {
        if (!isSyntheticLocalMessage(m)) {
            m.clientMsgId?.takeIf { it.isNotBlank() }?.let { remoteClientIds.add(it) }
        }
    }

    val remaining = ArrayList<OutboxBotEntry>(outboxEntries.size)
    val resolved = ArrayList<OutboxBotEntry>()
    val remainingByLocalId = HashMap<String, OutboxBotEntry>(outboxEntries.size)
    val remainingClientIds = HashSet<String>(outboxEntries.size)
    for (entry in outboxEntries) {
        if (entry.clientMsgId in remoteClientIds) {
            resolved.add(entry)
        } else {
            remaining.add(entry)
            remainingByLocalId[entry.localMessageId] = entry
            remainingClientIds.add(entry.clientMsgId)
        }
    }

    val out = ArrayList<ChatMessage>(messages.size + remaining.size)
    val placedClientIds = HashSet<String>(remaining.size)
    for (m in messages) {
        val cid = m.clientMsgId?.takeIf { it.isNotBlank() }
        if (isSyntheticLocalMessage(m) && cid != null) {
            if (cid in remoteClientIds) {
                continue
            }
            val latest = remainingByLocalId[m.id] ?: remaining.firstOrNull { it.clientMsgId == cid }
            if (latest != null) {
                if (placedClientIds.add(cid)) {
                    out.add(latest.toChatMessage())
                }
                continue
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
): TaskOutboxReconcileResult {
    if (outboxEntries.isEmpty()) {
        return TaskOutboxReconcileResult(emptyList(), emptyList())
    }
    val remoteIds = HashSet<String>(queuedClientMsgIds.size + 8)
    for (q in queuedClientMsgIds) {
        if (q.isNotBlank()) remoteIds.add(q)
    }
    remoteIds.addAll(extractTaskEventClientMsgIds(events))
    if (remoteIds.isEmpty()) {
        return TaskOutboxReconcileResult(outboxEntries, emptyList())
    }
    val remaining = ArrayList<OutboxTaskEntry>(outboxEntries.size)
    val resolved = ArrayList<OutboxTaskEntry>()
    for (entry in outboxEntries) {
        if (entry.clientMsgId in remoteIds) {
            resolved.add(entry)
        } else {
            remaining.add(entry)
        }
    }
    return TaskOutboxReconcileResult(remaining, resolved)
}

internal fun replaceOrInsertIncomingWithClientMsgId(
    existing: List<ChatMessage>,
    incoming: ChatMessage,
): Pair<List<ChatMessage>, Boolean> {
    val cid = incoming.clientMsgId?.takeIf { it.isNotBlank() }
    if (cid != null && !isSyntheticLocalMessage(incoming)) {
        val localId = localMessageIdFor(cid)
        val localIdx = existing.indexOfFirst {
            it.id == localId || (isSyntheticLocalMessage(it) && it.clientMsgId == cid)
        }
        if (localIdx >= 0) {
            val next = ArrayList<ChatMessage>(existing.size)
            for (i in existing.indices) {
                if (i == localIdx) {
                    next.add(incoming)
                } else {
                    val item = existing[i]
                    if (isSyntheticLocalMessage(item) && item.clientMsgId == cid) continue
                    next.add(item)
                }
            }
            return next to true
        }
    }
    return existing to false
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
        val durableBots = bots.filterNot { it.scope.startsWith("ephemeral") }
        val durableTasks = tasks.filterNot { it.scope.startsWith("ephemeral") }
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
