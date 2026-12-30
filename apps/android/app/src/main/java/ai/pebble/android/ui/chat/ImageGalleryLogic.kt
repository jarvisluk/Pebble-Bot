package ai.pebble.android.ui.chat

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PendingAttachment

enum class ImageGallerySourceKind {
    MESSAGE_MEDIA,
    MARKDOWN_INLINE,
    COMPOSER_STAGED,
}

data class ImageGalleryItem(
    val id: String,
    val sourceKind: ImageGallerySourceKind,
    val url: String? = null,
    val thumbUrl: String? = null,
    val localBytes: ByteArray? = null,
    val fileName: String,
    val mimeType: String? = null,
    val alt: String? = null,
    val requiresAuth: Boolean = false,
    val mediaId: String? = null,
    val messageId: String? = null,
    val canForward: Boolean = false,
) {
    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is ImageGalleryItem) return false
        return id == other.id && url == other.url && fileName == other.fileName && canForward == other.canForward
    }

    override fun hashCode(): Int {
        var r = id.hashCode()
        r = 31 * r + (url?.hashCode() ?: 0)
        r = 31 * r + fileName.hashCode()
        r = 31 * r + canForward.hashCode()
        return r
    }
}

data class ImageGalleryPresentation(
    val items: List<ImageGalleryItem>,
    val initialIndex: Int,
    val onForwardMessage: ((String) -> Unit)? = null,
)

data class ExtractedMarkdownImage(
    val url: String,
    val alt: String,
)

internal const val GALLERY_MIN_ZOOM = 1f
internal const val GALLERY_MAX_ZOOM = 5f
internal const val GALLERY_DOUBLE_TAP_ZOOM = 2.5f

internal fun isSafeMarkdownImageUrl(raw: String): Boolean {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return false
    val lower = trimmed.lowercase()
    if (lower.startsWith("http://") || lower.startsWith("https://")) return true
    if (trimmed.startsWith("/api/media/") && !trimmed.contains("..")) return true
    return false
}

internal fun deriveImageFileName(url: String?, name: String?, fallback: String = "image"): String {
    val cleanName = name?.trim().orEmpty()
    if (cleanName.isNotEmpty()) return cleanName
    val stripped = url?.substringBefore('?')?.substringBefore('#').orEmpty()
    val seg = stripped.substringAfterLast('/')
    if (seg.isNotEmpty() && seg != "media") {
        val decoded = runCatching { java.net.URLDecoder.decode(seg, "UTF-8") }.getOrDefault(seg)
        if (decoded.isNotBlank()) return decoded.trim()
    }
    return fallback
}

internal fun extractMarkdownImages(text: String): List<ExtractedMarkdownImage> {
    if (text.isEmpty() || !text.contains("![")) return emptyList()
    val out = ArrayList<ExtractedMarkdownImage>()
    val lines = text.split('\n')
    var inFence = false
    var fenceChar = '`'
    var fenceLen = 0

    for (rawLine in lines) {
        val line = rawLine.trimEnd('\r')
        val trimmed = line.trimStart(' ', '\t')
        if (!inFence) {
            if (trimmed.isNotEmpty() && (trimmed[0] == '`' || trimmed[0] == '~')) {
                val fc = trimmed[0]
                var count = 0
                while (count < trimmed.length && trimmed[count] == fc) count++
                if (count >= 3) {
                    inFence = true
                    fenceChar = fc
                    fenceLen = count
                    continue
                }
            }
        } else {
            var count = 0
            while (count < trimmed.length && trimmed[count] == fenceChar) count++
            if (count >= fenceLen && trimmed.substring(count).isBlank()) {
                inFence = false
            }
            continue
        }

        var i = 0
        val n = line.length
        while (i < n) {
            if (line[i] == '`') {
                var ticks = 0
                while (i + ticks < n && line[i + ticks] == '`') ticks++
                val marker = "`".repeat(ticks)
                val end = line.indexOf(marker, i + ticks)
                i = if (end != -1) end + ticks else i + ticks
                continue
            }
            if (line[i] == '!' && i + 1 < n && line[i + 1] == '[') {
                val closeB = line.indexOf(']', i + 2)
                if (closeB != -1 && closeB + 1 < n && line[closeB + 1] == '(') {
                    var depth = 0
                    var closeP = -1
                    var k = closeB + 1
                    while (k < n) {
                        if (line[k] == '\\' && k + 1 < n) {
                            k += 2
                            continue
                        }
                        if (line[k] == '(') depth++
                        else if (line[k] == ')') {
                            depth--
                            if (depth == 0) {
                                closeP = k
                                break
                            }
                        }
                        k++
                    }
                    if (closeP != -1) {
                        val alt = line.substring(i + 2, closeB).trim()
                        var rawTarget = line.substring(closeB + 2, closeP).trim()
                        val titleSpace = rawTarget.indexOf(" \"").takeIf { it >= 0 } ?: rawTarget.indexOf(" '")
                        if (titleSpace >= 0) {
                            rawTarget = rawTarget.substring(0, titleSpace).trim()
                        }
                        if (rawTarget.startsWith("<") && rawTarget.endsWith(">") && rawTarget.length >= 2) {
                            rawTarget = rawTarget.substring(1, rawTarget.length - 1).trim()
                        }
                        if (isSafeMarkdownImageUrl(rawTarget)) {
                            out.add(ExtractedMarkdownImage(url = rawTarget, alt = alt))
                        }
                        i = closeP + 1
                        continue
                    }
                }
            }
            i++
        }
    }
    return out
}

internal fun galleryItemFromMedia(
    media: MessageMedia,
    messageId: String? = null,
    canForward: Boolean = false,
    index: Int = 0,
    fallbackName: String = "image",
): ImageGalleryItem {
    val cleanUrl = media.url.trim()
    val keyPart = media.id.ifBlank { index.toString() }
    val itemId = if (messageId != null) "media:$messageId:$keyPart" else "media:$keyPart"
    val requiresAuth = cleanUrl.startsWith("/")
    return ImageGalleryItem(
        id = itemId,
        sourceKind = ImageGallerySourceKind.MESSAGE_MEDIA,
        url = cleanUrl,
        thumbUrl = if (requiresAuth) media.thumbUrl(480) else null,
        localBytes = null,
        fileName = deriveImageFileName(cleanUrl, media.name, fallbackName),
        mimeType = media.mimeType,
        alt = media.alt ?: media.name,
        requiresAuth = requiresAuth,
        mediaId = media.id.ifBlank { null },
        messageId = messageId,
        canForward = canForward && messageId != null,
    )
}

internal fun buildChatImageGallery(
    messages: List<ChatMessage>,
    allowForward: Boolean,
    fallbackName: String = "image",
): List<ImageGalleryItem> {
    val out = ArrayList<ImageGalleryItem>()
    for (msg in messages) {
        val canForward = allowForward && msg.isForwardable
        val mediaList = msg.media
        if (!mediaList.isNullOrEmpty()) {
            mediaList.forEachIndexed { idx, m ->
                if (m.isImage && m.url.isNotBlank()) {
                    out.add(galleryItemFromMedia(m, messageId = msg.id, canForward = canForward, index = idx, fallbackName = fallbackName))
                }
            }
        }
        val body = msg.body
        if (body.contains("![")) {
            val mdImgs = extractMarkdownImages(body)
            mdImgs.forEachIndexed { idx, img ->
                val requiresAuth = img.url.startsWith("/")
                out.add(
                    ImageGalleryItem(
                        id = "md:${msg.id}:$idx",
                        sourceKind = ImageGallerySourceKind.MARKDOWN_INLINE,
                        url = img.url,
                        thumbUrl = if (requiresAuth) "${img.url}${if (img.url.contains("?")) "&" else "?"}thumb=480" else null,
                        localBytes = null,
                        fileName = deriveImageFileName(img.url, null, img.alt.ifEmpty { fallbackName }),
                        mimeType = null,
                        alt = img.alt.ifEmpty { null },
                        requiresAuth = requiresAuth,
                        mediaId = null,
                        messageId = msg.id,
                        canForward = canForward,
                    ),
                )
            }
        }
    }
    return out
}

internal fun buildStagedImageGallery(
    attachments: List<PendingAttachment>,
    fallbackName: String = "image",
): List<ImageGalleryItem> {
    val out = ArrayList<ImageGalleryItem>()
    for (att in attachments) {
        val isImg = att.isImage || (att.media?.isImage == true)
        if (!isImg) continue
        val bytes = att.uploadBytes ?: att.previewBytes
        val url = att.media?.url?.trim()?.takeIf { it.isNotEmpty() }
        if (bytes == null && url == null) continue
        out.add(
            ImageGalleryItem(
                id = "staged:${att.id}",
                sourceKind = ImageGallerySourceKind.COMPOSER_STAGED,
                url = url,
                thumbUrl = null,
                localBytes = bytes,
                fileName = deriveImageFileName(url, att.name, fallbackName),
                mimeType = att.mimeType,
                alt = att.name,
                requiresAuth = url?.startsWith("/") == true,
                mediaId = att.media?.id,
                messageId = null,
                canForward = false,
            ),
        )
    }
    return out
}

internal fun buildTaskImageGallery(
    entries: List<Triple<String, String, List<MessageMedia>>>,
    fallbackName: String = "image",
): List<ImageGalleryItem> {
    val out = ArrayList<ImageGalleryItem>()
    for ((entryId, text, mediaList) in entries) {
        mediaList.forEachIndexed { idx, m ->
            if (m.isImage && m.url.isNotBlank()) {
                out.add(galleryItemFromMedia(m, messageId = entryId, canForward = false, index = idx, fallbackName = fallbackName))
            }
        }
        if (text.contains("![")) {
            val mdImgs = extractMarkdownImages(text)
            mdImgs.forEachIndexed { idx, img ->
                val requiresAuth = img.url.startsWith("/")
                out.add(
                    ImageGalleryItem(
                        id = "md:$entryId:$idx",
                        sourceKind = ImageGallerySourceKind.MARKDOWN_INLINE,
                        url = img.url,
                        thumbUrl = if (requiresAuth) "${img.url}${if (img.url.contains("?")) "&" else "?"}thumb=480" else null,
                        localBytes = null,
                        fileName = deriveImageFileName(img.url, null, img.alt.ifEmpty { fallbackName }),
                        mimeType = null,
                        alt = img.alt.ifEmpty { null },
                        requiresAuth = requiresAuth,
                        mediaId = null,
                        messageId = entryId,
                        canForward = false,
                    ),
                )
            }
        }
    }
    return out
}

internal fun findGalleryIndexByMedia(
    items: List<ImageGalleryItem>,
    media: MessageMedia,
    messageId: String? = null,
): Int {
    if (items.isEmpty()) return -1
    if (messageId != null && media.id.isNotBlank()) {
        val exact = items.indexOfFirst { it.messageId == messageId && it.mediaId == media.id }
        if (exact >= 0) return exact
    }
    if (media.id.isNotBlank()) {
        val byId = items.indexOfFirst { it.mediaId == media.id }
        if (byId >= 0) return byId
    }
    if (messageId != null && media.url.isNotBlank()) {
        val byMsgUrl = items.indexOfFirst { it.messageId == messageId && it.url == media.url }
        if (byMsgUrl >= 0) return byMsgUrl
    }
    if (media.url.isNotBlank()) {
        val byUrl = items.indexOfFirst { it.url == media.url }
        if (byUrl >= 0) return byUrl
    }
    return -1
}

internal fun findGalleryIndexByUrl(
    items: List<ImageGalleryItem>,
    url: String,
    messageId: String? = null,
): Int {
    if (items.isEmpty() || url.isBlank()) return -1
    if (messageId != null) {
        val exact = items.indexOfFirst { it.messageId == messageId && it.url == url }
        if (exact >= 0) return exact
    }
    return items.indexOfFirst { it.url == url }
}

internal fun clampGalleryZoomScale(scale: Float, min: Float = GALLERY_MIN_ZOOM, max: Float = GALLERY_MAX_ZOOM): Float {
    if (!scale.isFinite()) return min
    return scale.coerceIn(min, max)
}

internal fun clampGalleryPanOffset(
    x: Float,
    y: Float,
    scale: Float,
    viewportW: Float,
    viewportH: Float,
    contentW: Float,
    contentH: Float,
): Pair<Float, Float> {
    if (scale <= 1f || viewportW <= 0f || viewportH <= 0f || contentW <= 0f || contentH <= 0f) {
        return 0f to 0f
    }
    val maxX = ((contentW * scale - viewportW) / 2f).coerceAtLeast(0f)
    val maxY = ((contentH * scale - viewportH) / 2f).coerceAtLeast(0f)
    return x.coerceIn(-maxX, maxX) to y.coerceIn(-maxY, maxY)
}
