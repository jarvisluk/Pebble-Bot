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
    val singleLine = (text ?: "")
        .lineSequence()
        .map { it.trim() }
        .filter { it.isNotEmpty() }
        .joinToString(" ")
    return if (singleLine.length > maxLen) singleLine.take(maxLen) + "…" else singleLine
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
    val fwdIdSet = fwd.mediaIds.orEmpty().mapNotNullTo(HashSet()) { it.trim().takeIf(String::isNotEmpty) }
    val forwardedMedia = ArrayList<MessageMedia>()
    val commentMedia = ArrayList<MessageMedia>()
    for (item in msg.media.orEmpty()) {
        if (item.id in fwdIdSet) {
            forwardedMedia.add(item)
        } else {
            commentMedia.add(item)
        }
    }
    return ForwardedMessageParts(
        isStructured = true,
        forwardedText = forwardedText,
        forwardedMedia = forwardedMedia,
        commentText = commentText,
        commentMedia = commentMedia,
    )
}
