package ai.pebble.android.data

import androidx.compose.runtime.Immutable

@Immutable
data class ForwardedMessageParts(
    val isStructured: Boolean,
    val forwardedText: String = "",
    val forwardedMedia: List<MessageMedia> = emptyList(),
    val commentText: String = "",
    val commentMedia: List<MessageMedia> = emptyList(),
)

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

fun resolveForwardedMessageParts(msg: ChatMessage): ForwardedMessageParts {
    val fwd = msg.forwardedFrom
    if (fwd == null || fwd.hasPayload != true) {
        return ForwardedMessageParts(isStructured = false)
    }
    val forwardedText = fwd.text?.trim().orEmpty()
    val commentText = fwd.comment?.trim().orEmpty()
    val allMedia = msg.media
    if (allMedia.isNullOrEmpty()) {
        return ForwardedMessageParts(
            isStructured = true,
            forwardedText = forwardedText,
            forwardedMedia = emptyList(),
            commentText = commentText,
            commentMedia = emptyList(),
        )
    }
    val rawMediaIds = fwd.mediaIds
    if (rawMediaIds.isNullOrEmpty()) {
        return ForwardedMessageParts(
            isStructured = true,
            forwardedText = forwardedText,
            forwardedMedia = emptyList(),
            commentText = commentText,
            commentMedia = allMedia,
        )
    }
    val singleMediaId = if (rawMediaIds.size == 1) rawMediaIds[0].trim().takeIf(String::isNotEmpty) else null
    val fwdIdSet = if (rawMediaIds.size > 1) {
        val set = HashSet<String>(rawMediaIds.size * 2)
        for (i in rawMediaIds.indices) {
            val id = rawMediaIds[i].trim()
            if (id.isNotEmpty()) set.add(id)
        }
        set
    } else {
        null
    }
    if (singleMediaId == null && fwdIdSet.isNullOrEmpty()) {
        return ForwardedMessageParts(
            isStructured = true,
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
        val isFwd = if (singleMediaId != null) item.id == singleMediaId else item.id in fwdIdSet!!
        if (isFwd) {
            val dst = forwardedMedia ?: ArrayList<MessageMedia>(allMedia.size).also { forwardedMedia = it }
            dst.add(item)
        } else {
            val dst = commentMedia ?: ArrayList<MessageMedia>(allMedia.size).also { commentMedia = it }
            dst.add(item)
        }
    }
    return ForwardedMessageParts(
        isStructured = true,
        forwardedText = forwardedText,
        forwardedMedia = forwardedMedia ?: emptyList(),
        commentText = commentText,
        commentMedia = commentMedia ?: emptyList(),
    )
}
