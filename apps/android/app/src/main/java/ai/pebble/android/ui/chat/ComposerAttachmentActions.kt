package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.botDraftKey
import ai.pebble.android.data.errText
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.getChatDraftAttachments
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.data.setChatDraftAttachments
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Point
import android.graphics.Rect
import android.graphics.RectF
import android.net.Uri
import android.view.DragEvent
import android.view.View
import androidx.compose.ui.draganddrop.DragAndDropEvent
import androidx.compose.ui.draganddrop.toAndroidDragEvent
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.io.File
import java.util.Locale
import java.util.UUID

internal const val COMPOSER_IMAGE_DRAG_MIME = "application/x-pebble-composer-attachment"
internal const val MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES = 25 * 1024 * 1024
private const val MAX_COMPOSER_CLIP_CACHE_FILES = 8
private val composerDragJson = Json { ignoreUnknownKeys = true }

@Serializable
internal data class ComposerImageDragPayload(
    val attachmentId: String,
    val sourceDraftKey: String,
    val sourceBotId: String = "",
    val name: String = "image.png",
    val mimeType: String = "image/png",
) {
    fun encode(): String = composerDragJson.encodeToString(this)

    fun canDropOnBot(targetBotId: String): Boolean {
        val trimmed = targetBotId.trim()
        if (trimmed.isEmpty()) return false
        if (sourceBotId.isNotEmpty() && sourceBotId == trimmed) return false
        val targetDraftKey = botDraftKey(trimmed)
        if (targetDraftKey.isEmpty() || targetDraftKey == sourceDraftKey) return false
        return true
    }

    companion object {
        fun decode(raw: String?): ComposerImageDragPayload? {
            if (raw.isNullOrBlank()) return null
            return runCatching { composerDragJson.decodeFromString<ComposerImageDragPayload>(raw) }
                .getOrNull()
                ?.takeIf { it.attachmentId.isNotBlank() && it.sourceDraftKey.isNotBlank() }
        }
    }
}

internal enum class ComposerImageShortcutAction {
    COPY,
    CUT,
}

internal data class ComposerImageShortcutResult(
    val action: ComposerImageShortcutAction,
    val attachmentId: String,
)

internal fun resolveComposerImageShortcut(
    selectedImageAttachmentId: String?,
    validImageAttachmentIds: List<String>,
    isInputFocused: Boolean,
    hasSelectedInputText: Boolean,
    isPrimaryModifierPressed: Boolean,
    isAltPressed: Boolean,
    isShiftPressed: Boolean,
    keyLower: String,
): ComposerImageShortcutResult? {
    val selectedId = selectedImageAttachmentId?.takeIf { it.isNotEmpty() } ?: return null
    if (selectedId !in validImageAttachmentIds) return null
    if (!isPrimaryModifierPressed || isAltPressed || isShiftPressed) return null
    if (isInputFocused || hasSelectedInputText) return null
    return when (keyLower) {
        "c" -> ComposerImageShortcutResult(ComposerImageShortcutAction.COPY, selectedId)
        "x" -> ComposerImageShortcutResult(ComposerImageShortcutAction.CUT, selectedId)
        else -> null
    }
}

internal data class SniffedImageFormat(
    val mimeType: String,
    val extension: String,
)

internal fun sniffImageFormat(bytes: ByteArray?): SniffedImageFormat? {
    if (bytes == null || bytes.size < 4) return null
    // PNG: 89 50 4E 47 0D 0A 1A 0A
    if (bytes.size >= 8 &&
        bytes[0] == 0x89.toByte() &&
        bytes[1] == 0x50.toByte() &&
        bytes[2] == 0x4E.toByte() &&
        bytes[3] == 0x47.toByte() &&
        bytes[4] == 0x0D.toByte() &&
        bytes[5] == 0x0A.toByte() &&
        bytes[6] == 0x1A.toByte() &&
        bytes[7] == 0x0A.toByte()
    ) {
        return SniffedImageFormat("image/png", "png")
    }
    // JPEG: FF D8 FF
    if (bytes[0] == 0xFF.toByte() && bytes[1] == 0xD8.toByte() && bytes[2] == 0xFF.toByte()) {
        return SniffedImageFormat("image/jpeg", "jpg")
    }
    // GIF: GIF87a / GIF89a
    if (bytes.size >= 6 &&
        bytes[0] == 'G'.code.toByte() &&
        bytes[1] == 'I'.code.toByte() &&
        bytes[2] == 'F'.code.toByte() &&
        bytes[3] == '8'.code.toByte() &&
        (bytes[4] == '7'.code.toByte() || bytes[4] == '9'.code.toByte()) &&
        bytes[5] == 'a'.code.toByte()
    ) {
        return SniffedImageFormat("image/gif", "gif")
    }
    // WebP: RIFF....WEBP
    if (bytes.size >= 12 &&
        bytes[0] == 'R'.code.toByte() &&
        bytes[1] == 'I'.code.toByte() &&
        bytes[2] == 'F'.code.toByte() &&
        bytes[3] == 'F'.code.toByte() &&
        bytes[8] == 'W'.code.toByte() &&
        bytes[9] == 'E'.code.toByte() &&
        bytes[10] == 'B'.code.toByte() &&
        bytes[11] == 'P'.code.toByte()
    ) {
        return SniffedImageFormat("image/webp", "webp")
    }
    // BMP: BM
    if (bytes[0] == 'B'.code.toByte() && bytes[1] == 'M'.code.toByte()) {
        return SniffedImageFormat("image/bmp", "bmp")
    }
    return null
}

private val EXT_TO_COMPOSER_IMAGE_MIME = mapOf(
    "png" to "image/png",
    "jpg" to "image/jpeg",
    "jpeg" to "image/jpeg",
    "webp" to "image/webp",
    "gif" to "image/gif",
    "bmp" to "image/bmp",
    "avif" to "image/avif",
    "heic" to "image/heic",
    "heif" to "image/heif",
    "svg" to "image/svg+xml",
)

internal fun normalizeComposerImageMime(
    rawMime: String?,
    fileName: String?,
    bytes: ByteArray? = null,
): String {
    sniffImageFormat(bytes)?.let { return it.mimeType }
    val clean = rawMime?.substringBefore(';')?.trim()?.lowercase(Locale.ROOT).orEmpty()
    if (clean == "image/jpg") return "image/jpeg"
    if (clean.startsWith("image/")) return clean
    val ext = fileName.orEmpty().substringBefore('?').substringBefore('#').substringAfterLast('.', "").lowercase(Locale.ROOT)
    EXT_TO_COMPOSER_IMAGE_MIME[ext]?.let { return it }
    return "image/png"
}

internal fun ensureComposerImageFileName(rawName: String?, mimeType: String): String {
    val sanitized = sanitizeTempFileName(rawName.orEmpty(), "pebble_image")
    val ext = when (mimeType.lowercase(Locale.ROOT)) {
        "image/jpeg", "image/jpg" -> "jpg"
        "image/webp" -> "webp"
        "image/gif" -> "gif"
        "image/bmp" -> "bmp"
        "image/avif" -> "avif"
        "image/heic" -> "heic"
        "image/heif" -> "heif"
        "image/svg+xml" -> "svg"
        else -> "png"
    }
    val dot = sanitized.lastIndexOf('.')
    if (dot > 0 && dot < sanitized.length - 1) {
        val currentExt = sanitized.substring(dot + 1).lowercase(Locale.ROOT)
        if (currentExt == ext || (ext == "jpg" && currentExt == "jpeg")) {
            return sanitized
        }
        return "${sanitized.substring(0, dot)}.$ext"
    }
    return "$sanitized.$ext"
}

internal fun hasTransferableImageContent(att: PendingAttachment): Boolean {
    if (!att.isImage) return false
    if (att.uploadBytes?.isNotEmpty() == true) return true
    if (att.previewBytes?.isNotEmpty() == true) return true
    return !att.media?.url.isNullOrBlank()
}

internal fun resolveLocalComposerImageBytes(att: PendingAttachment): ByteArray? {
    att.uploadBytes?.takeIf { it.isNotEmpty() }?.let { return it }
    att.previewBytes?.takeIf { it.isNotEmpty() }?.let { return it }
    return null
}

internal data class PreparedComposerClipImage(
    val uri: Uri,
    val fileName: String,
    val mimeType: String,
)

internal fun prepareComposerImageCacheUri(
    context: Context,
    bytes: ByteArray,
    attachmentId: String,
    fileName: String?,
    mimeType: String?,
): PreparedComposerClipImage? {
    if (bytes.isEmpty() || bytes.size > MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES) return null
    val resolvedMime = normalizeComposerImageMime(mimeType, fileName, bytes)
    val resolvedName = ensureComposerImageFileName(fileName, resolvedMime)
    return runCatching {
        val rootDir = File(context.cacheDir, "pebble-files/composer-clip").apply { mkdirs() }
        pruneOldClipCacheFiles(rootDir, maxEntries = MAX_COMPOSER_CLIP_CACHE_FILES)
        val safeId = sanitizeTempFileName(attachmentId, UUID.randomUUID().toString())
        val itemDir = File(rootDir, "${System.currentTimeMillis()}_$safeId").apply { mkdirs() }
        val dst = File(itemDir, resolvedName)
        dst.writeBytes(bytes)
        val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst)
        PreparedComposerClipImage(uri = uri, fileName = resolvedName, mimeType = resolvedMime)
    }.getOrNull()
}

private fun pruneOldClipCacheFiles(rootDir: File, maxEntries: Int) {
    val children = rootDir.listFiles() ?: return
    if (children.size < maxEntries) return
    children.sortedBy { it.lastModified() }
        .take((children.size - maxEntries + 1).coerceAtLeast(0))
        .forEach { runCatching { it.deleteRecursively() } }
}

internal fun writeImageUriToClipboard(
    context: Context,
    uri: Uri,
    label: String,
    mimeType: String? = null,
): Boolean = runCatching {
    val cm = context.getSystemService(ClipboardManager::class.java) ?: return@runCatching false
    val clip = if (!mimeType.isNullOrBlank()) {
        ClipData(
            ClipDescription(label, arrayOf(mimeType, ClipDescription.MIMETYPE_TEXT_URILIST)),
            ClipData.Item(uri),
        )
    } else {
        ClipData.newUri(context.contentResolver, label, uri)
    }
    cm.setPrimaryClip(clip)
    true
}.getOrDefault(false)

internal suspend fun resolveComposerImageBytes(
    store: PebbleStore,
    att: PendingAttachment,
    bytesFetcher: (suspend (String) -> ByteArray)? = null,
): ByteArray? {
    if (!att.isImage) return null
    resolveLocalComposerImageBytes(att)?.let { bytes ->
        return bytes.takeIf { it.size <= MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES }
    }
    val remoteUrl = att.media?.url?.trim().orEmpty()
    if (remoteUrl.isEmpty()) return null
    val fetched = runCatching {
        withContext(Dispatchers.IO) {
            if (bytesFetcher != null) bytesFetcher(remoteUrl) else store.fetchMediaBytes(remoteUrl)
        }
    }.getOrNull() ?: return null
    return fetched.takeIf { it.isNotEmpty() && it.size <= MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES }
}

internal suspend fun copyPendingImageAttachmentToClipboard(
    context: Context,
    store: PebbleStore,
    att: PendingAttachment,
    bytesFetcher: (suspend (String) -> ByteArray)? = null,
): Boolean {
    if (!att.isImage) return false
    val bytes = resolveComposerImageBytes(store, att, bytesFetcher) ?: return false
    val prepared = withContext(Dispatchers.IO) {
        prepareComposerImageCacheUri(
            context = context,
            bytes = bytes,
            attachmentId = att.id,
            fileName = att.name,
            mimeType = att.mimeType.ifBlank { att.media?.mimeType },
        )
    } ?: return false
    return writeImageUriToClipboard(
        context = context,
        uri = prepared.uri,
        label = prepared.fileName,
        mimeType = prepared.mimeType,
    )
}

internal suspend fun cutPendingImageAttachmentToClipboard(
    context: Context,
    store: PebbleStore,
    att: PendingAttachment,
    onRemove: (String) -> Unit,
    bytesFetcher: (suspend (String) -> ByteArray)? = null,
): Boolean {
    val copied = copyPendingImageAttachmentToClipboard(
        context = context,
        store = store,
        att = att,
        bytesFetcher = bytesFetcher,
    )
    if (!copied) return false
    onRemove(att.id)
    return true
}

internal data class ComposerImageTransferPlan(
    val sourceImageIndex: Int,
    val targetImageIndex: Int,
    val updatedSourceDraft: String,
    val updatedTargetDraft: String,
)

internal fun planComposerImageMoveToBot(
    sourceBotId: String,
    sourceDraftKey: String,
    targetBotId: String,
    attachmentId: String,
    sourceItems: List<PendingAttachment>,
    targetItems: List<PendingAttachment>,
    sourceDraftText: String,
    targetDraftText: String,
): ComposerImageTransferPlan? {
    val payload = ComposerImageDragPayload(
        attachmentId = attachmentId,
        sourceDraftKey = sourceDraftKey,
        sourceBotId = sourceBotId,
    )
    if (!payload.canDropOnBot(targetBotId)) return null
    val sourceItem = sourceItems.firstOrNull { it.id == attachmentId } ?: return null
    if (!hasTransferableImageContent(sourceItem)) return null

    var sourceImgIdx = 0
    for (item in sourceItems) {
        if (!item.isImage) continue
        sourceImgIdx += 1
        if (item.id == attachmentId) break
    }
    if (sourceImgIdx <= 0) return null

    val targetImgIdx = targetItems.count { it.isImage } + 1
    val updatedSourceDraft = removeImageTokenFromDraft(sourceDraftText, sourceImgIdx)
    val (updatedTargetDraft, _) = insertImageTokensAtCursor(
        draft = targetDraftText,
        selectionStart = targetDraftText.length,
        selectionEnd = targetDraftText.length,
        startIndex = targetImgIdx,
        count = 1,
    )
    return ComposerImageTransferPlan(
        sourceImageIndex = sourceImgIdx,
        targetImageIndex = targetImgIdx,
        updatedSourceDraft = updatedSourceDraft,
        updatedTargetDraft = updatedTargetDraft,
    )
}

internal fun isComposerImageDragEvent(androidEvent: DragEvent): Boolean {
    if (androidEvent.localState is ComposerImageDragPayload) return true
    return androidEvent.clipDescription?.hasMimeType(COMPOSER_IMAGE_DRAG_MIME) == true
}

internal fun isComposerImageDragEvent(event: DragAndDropEvent): Boolean =
    isComposerImageDragEvent(event.toAndroidDragEvent())

internal fun extractComposerImageDragPayload(androidEvent: DragEvent): ComposerImageDragPayload? {
    (androidEvent.localState as? ComposerImageDragPayload)?.let { return it }
    val desc = androidEvent.clipDescription
    if (desc == null || !desc.hasMimeType(COMPOSER_IMAGE_DRAG_MIME)) return null
    val clip = androidEvent.clipData ?: return null
    for (i in 0 until clip.itemCount) {
        val text = clip.getItemAt(i).text?.toString()
        ComposerImageDragPayload.decode(text)?.let { return it }
    }
    return null
}

internal fun extractComposerImageDragPayload(event: DragAndDropEvent): ComposerImageDragPayload? =
    extractComposerImageDragPayload(event.toAndroidDragEvent())

private class ComposerThumbnailDragShadowBuilder(
    view: View,
    private val bitmap: Bitmap?,
    private val shadowSizePx: Int,
) : View.DragShadowBuilder(view) {
    override fun onProvideShadowMetrics(outShadowSize: Point, outShadowTouchPoint: Point) {
        val size = shadowSizePx.coerceAtLeast(1)
        outShadowSize.set(size, size)
        outShadowTouchPoint.set(size / 2, size / 2)
    }

    override fun onDrawShadow(canvas: Canvas) {
        val bmp = bitmap
        if (bmp != null && !bmp.isRecycled) {
            val dst = RectF(0f, 0f, shadowSizePx.toFloat(), shadowSizePx.toFloat())
            val src = Rect(0, 0, bmp.width, bmp.height)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG)
            canvas.drawBitmap(bmp, src, dst, paint)
        } else {
            super.onDrawShadow(canvas)
        }
    }
}

internal fun startComposerImageSystemDrag(
    view: View,
    context: Context,
    att: PendingAttachment,
    sourceDraftKey: String,
    sourceBotId: String,
    thumbnailBitmap: Bitmap? = null,
): Boolean {
    if (sourceDraftKey.isBlank() || !hasTransferableImageContent(att)) return false
    val rawBytes = resolveLocalComposerImageBytes(att)
    val resolvedMime = normalizeComposerImageMime(att.mimeType.ifBlank { att.media?.mimeType }, att.name, rawBytes)
    val resolvedName = ensureComposerImageFileName(att.name, resolvedMime)
    val payload = ComposerImageDragPayload(
        attachmentId = att.id,
        sourceDraftKey = sourceDraftKey,
        sourceBotId = sourceBotId,
        name = resolvedName,
        mimeType = resolvedMime,
    )
    val prepared = rawBytes?.let { bytes ->
        prepareComposerImageCacheUri(
            context = context,
            bytes = bytes,
            attachmentId = att.id,
            fileName = resolvedName,
            mimeType = resolvedMime,
        )
    }
    val clipData: ClipData
    val flags: Int
    if (prepared != null) {
        clipData = ClipData(
            ClipDescription(
                prepared.fileName,
                arrayOf(prepared.mimeType, ClipDescription.MIMETYPE_TEXT_URILIST, COMPOSER_IMAGE_DRAG_MIME),
            ),
            ClipData.Item(prepared.uri),
        ).apply {
            addItem(ClipData.Item(payload.encode()))
        }
        flags = View.DRAG_FLAG_GLOBAL or View.DRAG_FLAG_GLOBAL_URI_READ
    } else {
        clipData = ClipData(
            ClipDescription(resolvedName, arrayOf(COMPOSER_IMAGE_DRAG_MIME)),
            ClipData.Item(payload.encode()),
        )
        flags = 0
    }
    val shadowPx = (56f * view.resources.displayMetrics.density).toInt().coerceAtLeast(48)
    val shadowBuilder = ComposerThumbnailDragShadowBuilder(view, thumbnailBitmap, shadowPx)
    return runCatching {
        view.startDragAndDrop(clipData, shadowBuilder, payload, flags)
    }.getOrDefault(false)
}

internal fun PebbleStore.moveComposerImageAttachment(
    payload: ComposerImageDragPayload,
    targetBotId: String,
    uploadOverride: (suspend (String, ByteArray, String, String, (Int) -> Unit) -> ai.pebble.android.data.InboundAttachmentResponse)? = null,
    deleteStagedOverride: (suspend (String, String) -> Unit)? = null,
    fetchMediaOverride: (suspend (String) -> ByteArray)? = null,
): Boolean {
    val trimmedTarget = targetBotId.trim()
    if (!payload.canDropOnBot(trimmedTarget)) return false
    val targetBot = botById(trimmedTarget) ?: return false
    val sourceAttachments = getChatDraftAttachments(payload.sourceDraftKey)
    val sourceAtt = sourceAttachments.firstOrNull { it.id == payload.attachmentId } ?: return false
    if (!hasTransferableImageContent(sourceAtt)) return false

    val localBytes = resolveLocalComposerImageBytes(sourceAtt)
    if (localBytes != null) {
        return commitComposerImageMove(
            payload = payload,
            targetBotId = targetBot.id,
            targetBotName = targetBot.displayName,
            rawBytes = localBytes,
            uploadOverride = uploadOverride,
            deleteStagedOverride = deleteStagedOverride,
        )
    }

    val remoteUrl = sourceAtt.media?.url?.trim().orEmpty()
    if (remoteUrl.isEmpty()) return false
    scope.launch {
        val fetched = runCatching {
            withContext(Dispatchers.IO) {
                if (fetchMediaOverride != null) fetchMediaOverride(remoteUrl) else fetchMediaBytes(remoteUrl)
            }
        }.getOrNull()
        if (fetched != null && fetched.isNotEmpty() && fetched.size <= MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES) {
            commitComposerImageMove(
                payload = payload,
                targetBotId = targetBot.id,
                targetBotName = targetBot.displayName,
                rawBytes = fetched,
                uploadOverride = uploadOverride,
                deleteStagedOverride = deleteStagedOverride,
            )
        }
    }
    return true
}

private fun PebbleStore.commitComposerImageMove(
    payload: ComposerImageDragPayload,
    targetBotId: String,
    targetBotName: String,
    rawBytes: ByteArray,
    uploadOverride: (suspend (String, ByteArray, String, String, (Int) -> Unit) -> ai.pebble.android.data.InboundAttachmentResponse)?,
    deleteStagedOverride: (suspend (String, String) -> Unit)?,
): Boolean {
    if (rawBytes.isEmpty() || rawBytes.size > MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES) return false
    val sourceAttachments = getChatDraftAttachments(payload.sourceDraftKey)
    val sourceAtt = sourceAttachments.firstOrNull { it.id == payload.attachmentId } ?: return false
    val targetDraftKey = botDraftKey(targetBotId)
    val targetAttachments = getChatDraftAttachments(targetDraftKey)

    val plan = planComposerImageMoveToBot(
        sourceBotId = payload.sourceBotId,
        sourceDraftKey = payload.sourceDraftKey,
        targetBotId = targetBotId,
        attachmentId = payload.attachmentId,
        sourceItems = sourceAttachments,
        targetItems = targetAttachments,
        sourceDraftText = getChatDraft(payload.sourceDraftKey),
        targetDraftText = getChatDraft(targetDraftKey),
    ) ?: return false

    // 1. Remove from source draft and clean up bot-scoped staged upload if present.
    cancelPendingAttachmentUploadJobs(this, sourceAtt.id)
    val oldMediaId = sourceAtt.media?.id
    if (!oldMediaId.isNullOrEmpty() && payload.sourceBotId.isNotEmpty()) {
        scope.launch {
            if (deleteStagedOverride != null) {
                runCatching { deleteStagedOverride(payload.sourceBotId, oldMediaId) }
            } else {
                deleteStagedAttachment(payload.sourceBotId, oldMediaId)
            }
        }
    }
    val nextSourceAttachments = sourceAttachments.filterNot { it.id == sourceAtt.id }
    setChatDraftAttachments(payload.sourceDraftKey, nextSourceAttachments, notifyExternal = true)
    setChatDraft(payload.sourceDraftKey, plan.updatedSourceDraft, notifyExternal = true)

    // 2. Append to target bot draft and start target-bot-scoped upload.
    val newLocalId = UUID.randomUUID().toString()
    val resolvedMime = normalizeComposerImageMime(sourceAtt.mimeType.ifBlank { sourceAtt.media?.mimeType }, sourceAtt.name, rawBytes)
    val movedAtt = PendingAttachment(
        id = newLocalId,
        name = sourceAtt.name,
        isImage = true,
        mimeType = resolvedMime,
        media = null,
        previewBytes = sourceAtt.previewBytes ?: rawBytes,
        uploadBytes = rawBytes,
        uploading = true,
        progress = 0,
        error = null,
    )
    val nextTargetAttachments = targetAttachments + movedAtt
    setChatDraftAttachments(targetDraftKey, nextTargetAttachments, notifyExternal = true)
    setChatDraft(targetDraftKey, plan.updatedTargetDraft, notifyExternal = true)

    launchDraftAttachmentUpload(
        store = this,
        botId = targetBotId,
        draftKey = targetDraftKey,
        localId = newLocalId,
        bytes = rawBytes,
        name = movedAtt.name,
        mime = resolvedMime,
        uploadOverride = uploadOverride,
    )
    showToast(t("composerImageMovedToBot", mapOf("name" to targetBotName)))
    return true
}

internal fun launchDraftAttachmentUpload(
    store: PebbleStore,
    botId: String,
    draftKey: String,
    localId: String,
    bytes: ByteArray,
    name: String,
    mime: String,
    uploadOverride: (suspend (String, ByteArray, String, String, (Int) -> Unit) -> ai.pebble.android.data.InboundAttachmentResponse)? = null,
) {
    cancelPendingAttachmentUploadJobs(store, localId)
    val deferred = store.scope.async {
        val progressCb: (Int) -> Unit = { pct ->
            store.scope.launch {
                val cur = store.getChatDraftAttachments(draftKey)
                val idx = cur.indexOfFirst { it.id == localId }
                if (idx >= 0) {
                    val updated = cur.toMutableList()
                    updated[idx] = updated[idx].copy(progress = pct)
                    store.setChatDraftAttachments(draftKey, updated, notifyExternal = true)
                }
            }
        }
        if (uploadOverride != null) {
            uploadOverride(botId, bytes, name, mime, progressCb)
        } else {
            store.uploadAttachment(botId, bytes, name, mime, progressCb)
        }
    }
    store.inFlightAttachmentUploads[localId] = deferred
    store.scope.launch {
        try {
            val res = deferred.await()
            store.inFlightAttachmentUploads.remove(localId, deferred)
            val cur = store.getChatDraftAttachments(draftKey)
            val idx = cur.indexOfFirst { it.id == localId }
            if (idx >= 0) {
                val updated = cur.toMutableList()
                updated[idx] = updated[idx].copy(media = res.media, uploading = false, progress = 100, error = null)
                store.setChatDraftAttachments(draftKey, updated, notifyExternal = true)
            }
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            store.inFlightAttachmentUploads.remove(localId, deferred)
            val cur = store.getChatDraftAttachments(draftKey)
            val idx = cur.indexOfFirst { it.id == localId }
            if (idx >= 0) {
                val updated = cur.toMutableList()
                updated[idx] = updated[idx].copy(
                    uploading = false,
                    progress = null,
                    error = errText(e, store.t("uploadFailed")),
                )
                store.setChatDraftAttachments(draftKey, updated, notifyExternal = true)
            }
        }
    }
}
