package ai.pebble.android.data

import androidx.compose.runtime.Immutable

const val MAX_MULTI_SELECT_MESSAGES = 50

@Immutable
data class ResolvedMergedForwardItem(
    val item: ForwardedMessageItem,
    val media: List<MessageMedia> = emptyList(),
)

@Immutable
data class ForwardedMessageParts(
    val isStructured: Boolean,
    val isMerged: Boolean = false,
    val mergedItems: List<ResolvedMergedForwardItem> = emptyList(),
    val forwardedText: String = "",
    val forwardedMedia: List<MessageMedia> = emptyList(),
    val commentText: String = "",
    val commentMedia: List<MessageMedia> = emptyList(),
)

fun resolveMergedItemSpeaker(
    item: ForwardedMessageItem,
    botName: String,
    youLabel: String,
): String {
    if (item.role?.equals("user", ignoreCase = true) == true) return youLabel
    val explicit = item.senderName?.trim().orEmpty()
    if (explicit.isNotEmpty() && !explicit.equals("user", ignoreCase = true)) return explicit
    return botName.ifBlank { "Bot" }
}

fun buildForwardPreviewSnippet(text: String?, maxLen: Int = 220): String {
    if (text.isNullOrEmpty()) return ""
    if (maxLen <= 0) {
        for (i in 0 until text.length) {
            if (!text[i].isWhitespace()) return "…"
        }
        return ""
    }
    val len = text.length
    val sb = StringBuilder(minOf(len, maxLen + 1))
    var i = 0
    var needLineSep = false
    while (i < len) {
        while (i < len && text[i].isWhitespace()) i++
        if (i >= len) break
        if (needLineSep) {
            if (sb.length >= maxLen) {
                sb.append('…')
                return sb.toString()
            }
            sb.append(' ')
        }
        var pendingWsStart = -1
        var pendingWsEnd = -1
        while (i < len) {
            val ch = text[i]
            if (ch == '\n' || ch == '\r') {
                i++
                break
            }
            if (ch.isWhitespace()) {
                if (pendingWsStart < 0) pendingWsStart = i
                pendingWsEnd = i + 1
            } else {
                if (pendingWsStart >= 0) {
                    val wsLen = pendingWsEnd - pendingWsStart
                    if (sb.length + wsLen > maxLen) {
                        val rem = maxLen - sb.length
                        sb.append(text, pendingWsStart, pendingWsStart + rem)
                        sb.append('…')
                        return sb.toString()
                    }
                    sb.append(text, pendingWsStart, pendingWsEnd)
                    pendingWsStart = -1
                    pendingWsEnd = -1
                }
                if (sb.length >= maxLen) {
                    sb.append('…')
                    return sb.toString()
                }
                sb.append(ch)
            }
            i++
        }
        needLineSep = true
    }
    return sb.toString()
}

fun buildPendingForward(
    sourceBotId: String,
    sourceBotName: String,
    msg: ChatMessage,
): PendingForward {
    val normalizedBotName = sourceBotName.trim().ifEmpty { sourceBotId.trim() }
    val role = msg.role.trim().ifEmpty { "assistant" }
    val senderName = if (role.equals("user", ignoreCase = true)) "user" else normalizedBotName
    return PendingForward(
        sourceBotId = sourceBotId.trim(),
        sourceBotName = normalizedBotName,
        messageId = msg.id,
        role = role,
        senderName = senderName,
        createdAt = msg.createdAt,
        text = msg.body.trim(),
        media = msg.media?.takeIf { it.isNotEmpty() }?.toList(),
    )
}

fun buildMergedPendingForward(
    sourceBotId: String,
    sourceBotName: String,
    messages: List<ChatMessage>,
    youLabel: String = "User",
    attachmentFallback: String = "[Attachment]",
): PendingForward {
    val cleanBotId = sourceBotId.trim()
    val normalizedBotName = sourceBotName.trim().ifEmpty { cleanBotId }
    val items = ArrayList<PendingForwardItem>(messages.size)
    val messageIds = ArrayList<String>(messages.size)
    val allMedia = ArrayList<MessageMedia>()
    val previewLines = ArrayList<String>(3)
    for (m in messages) {
        val role = m.role.trim().ifEmpty { "assistant" }
        val senderName = if (role.equals("user", ignoreCase = true)) "user" else normalizedBotName
        val trimmedText = m.body.trim()
        val clonedMedia = m.media?.takeIf { it.isNotEmpty() }?.toList()
        if (clonedMedia != null) allMedia.addAll(clonedMedia)
        messageIds.add(m.id)
        items.add(
            PendingForwardItem(
                messageId = m.id,
                role = role,
                senderName = senderName,
                createdAt = m.createdAt,
                text = trimmedText,
                media = clonedMedia,
            ),
        )
        if (previewLines.size < 3) {
            val speaker = if (role.equals("user", ignoreCase = true)) youLabel else normalizedBotName
            val snip = buildForwardPreviewSnippet(trimmedText, 80)
                .ifEmpty { if (clonedMedia != null) attachmentFallback else "" }
            if (snip.isNotEmpty()) previewLines.add("$speaker: $snip")
        }
    }
    return PendingForward(
        sourceBotId = cleanBotId,
        sourceBotName = normalizedBotName,
        messageId = items.firstOrNull()?.messageId.orEmpty(),
        messageIds = messageIds,
        role = "merged",
        senderName = normalizedBotName,
        createdAt = items.firstOrNull()?.createdAt,
        text = previewLines.joinToString("\n"),
        media = allMedia.takeIf { it.isNotEmpty() },
        merged = true,
        items = items,
    )
}

fun formatSelectedMessagesForCopy(
    messages: List<ChatMessage>,
    botName: String,
    youLabel: String,
    attachmentFallback: String = "[Attachment]",
): String {
    val resolvedBot = botName.trim().ifEmpty { "Bot" }
    val blocks = ArrayList<String>(messages.size)
    for (m in messages) {
        val speaker = if (m.role.equals("user", ignoreCase = true)) youLabel else resolvedBot
        var body = m.body.trim()
        if (body.isEmpty() && !m.media.isNullOrEmpty()) {
            val names = m.media.mapNotNull { it.name?.trim()?.takeIf(String::isNotEmpty) }
            body = if (names.isNotEmpty()) "[${names.joinToString(", ")}]" else attachmentFallback
        }
        if (body.isEmpty()) continue
        blocks.add(if (body.contains('\n')) "$speaker:\n$body" else "$speaker: $body")
    }
    return blocks.joinToString("\n\n")
}

fun toggleMultiSelectItem(
    selectedIds: Set<String>,
    clickedId: String,
    maxCount: Int = MAX_MULTI_SELECT_MESSAGES,
): Pair<Set<String>, Boolean> {
    if (clickedId in selectedIds) {
        return (selectedIds - clickedId) to false
    }
    if (selectedIds.size >= maxCount) {
        return selectedIds to true
    }
    return (selectedIds + clickedId) to false
}

fun resolveForwardedMessageParts(msg: ChatMessage): ForwardedMessageParts {
    val fwd = msg.forwardedFrom
    if (fwd == null || (fwd.hasPayload != true && !fwd.isMerged)) {
        return ForwardedMessageParts(isStructured = false)
    }
    val forwardedText = fwd.text?.trim().orEmpty()
    val commentText = fwd.comment?.trim().orEmpty()
    val allMedia = msg.media.orEmpty()
    val merged = fwd.isMerged && !fwd.items.isNullOrEmpty()

    val mediaById = if (allMedia.isNotEmpty()) {
        val map = HashMap<String, MessageMedia>(allMedia.size * 2)
        for (m in allMedia) map[m.id] = m
        map
    } else {
        null
    }

    val fwdIdSet = HashSet<String>()
    fwd.mediaIds?.forEach { raw ->
        val id = raw.trim()
        if (id.isNotEmpty()) fwdIdSet.add(id)
    }

    val mergedItems = if (merged && !fwd.items.isNullOrEmpty()) {
        fwd.items.map { it ->
            val itemMedia = ArrayList<MessageMedia>()
            it.mediaIds?.forEach { raw ->
                val id = raw.trim()
                if (id.isNotEmpty()) {
                    fwdIdSet.add(id)
                    mediaById?.get(id)?.let { found -> itemMedia.add(found) }
                }
            }
            ResolvedMergedForwardItem(item = it, media = itemMedia)
        }
    } else {
        emptyList()
    }

    if (allMedia.isEmpty()) {
        return ForwardedMessageParts(
            isStructured = true,
            isMerged = merged,
            mergedItems = mergedItems,
            forwardedText = forwardedText,
            forwardedMedia = emptyList(),
            commentText = commentText,
            commentMedia = emptyList(),
        )
    }
    if (fwdIdSet.isEmpty()) {
        return ForwardedMessageParts(
            isStructured = true,
            isMerged = merged,
            mergedItems = mergedItems,
            forwardedText = forwardedText,
            forwardedMedia = emptyList(),
            commentText = commentText,
            commentMedia = allMedia,
        )
    }
    var forwardedMedia: ArrayList<MessageMedia>? = null
    var commentMedia: ArrayList<MessageMedia>? = null
    for (i in allMedia.indices) {
        val item = allMedia[i]
        if (item.id in fwdIdSet) {
            val dst = forwardedMedia ?: ArrayList<MessageMedia>(allMedia.size).also { forwardedMedia = it }
            dst.add(item)
        } else {
            val dst = commentMedia ?: ArrayList<MessageMedia>(allMedia.size).also { commentMedia = it }
            dst.add(item)
        }
    }
    return ForwardedMessageParts(
        isStructured = true,
        isMerged = merged,
        mergedItems = mergedItems,
        forwardedText = forwardedText,
        forwardedMedia = forwardedMedia ?: emptyList(),
        commentText = commentText,
        commentMedia = commentMedia ?: emptyList(),
    )
}
