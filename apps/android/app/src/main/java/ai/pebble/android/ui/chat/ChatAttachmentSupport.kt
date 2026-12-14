package ai.pebble.android.ui.chat

import android.app.Activity
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.content.ContextWrapper
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.OpenableColumns
import android.view.DragAndDropPermissions
import android.webkit.MimeTypeMap
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draganddrop.DragAndDropEvent
import androidx.compose.ui.draganddrop.DragAndDropTarget
import androidx.compose.ui.draganddrop.toAndroidDragEvent
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.ConcurrentHashMap
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.Locale
import java.util.UUID

internal data class PickedPayload(
    val name: String,
    val mime: String,
    val isImage: Boolean,
    val bytes: ByteArray,
)

private val imageFileExtensions = setOf(
    "png", "jpg", "jpeg", "gif", "webp", "bmp", "heic", "heif", "tif", "tiff",
)

private val webNativeImageMimes = setOf(
    "image/png", "image/jpeg", "image/gif", "image/webp",
)

internal fun isImageFileName(name: String): Boolean {
    val ext = name.substringAfterLast('.', "").lowercase(Locale.ROOT)
    return ext.isNotEmpty() && ext in imageFileExtensions
}

private fun extensionForMime(mime: String): String = when (mime.lowercase(Locale.ROOT)) {
    "image/png" -> "png"
    "image/gif" -> "gif"
    "image/webp" -> "webp"
    "image/jpeg", "image/jpg" -> "jpg"
    else -> MimeTypeMap.getSingleton().getExtensionFromMimeType(mime).orEmpty()
}

internal fun Context.findActivity(): Activity? {
    var cur: Context? = this
    while (cur is ContextWrapper) {
        if (cur is Activity) return cur
        cur = cur.baseContext
    }
    return cur as? Activity
}

internal fun readUriPayload(context: Context, uri: Uri, forceImage: Boolean): PickedPayload? {
    val resolver = context.contentResolver
    var name = ""
    if (uri.scheme != "file") {
        runCatching {
            resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
                if (c.moveToFirst()) {
                    val idx = c.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (idx >= 0) name = c.getString(idx).orEmpty()
                }
            }
        }
    }
    if (name.isBlank()) {
        name = uri.lastPathSegment?.substringAfterLast('/')?.trim().orEmpty()
    }
    var mime = resolver.getType(uri)?.takeIf { it.isNotBlank() }
    if (mime == null && name.contains('.')) {
        val ext = name.substringAfterLast('.').lowercase(Locale.ROOT)
        mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)
    }
    val resolvedMime = mime ?: if (forceImage) "image/jpeg" else "application/octet-stream"
    val isImg = forceImage || resolvedMime.startsWith("image/") || isImageFileName(name)
    if (name.isBlank()) {
        val ext = extensionForMime(resolvedMime).ifEmpty { if (isImg) "png" else "" }
        val suffix = if (ext.isNotEmpty()) ".$ext" else ""
        name = if (isImg) "photo_${System.currentTimeMillis()}$suffix" else "file_${System.currentTimeMillis()}$suffix"
    }
    var bytes = runCatching {
        if (uri.scheme == "file") {
            uri.path?.let { File(it).takeIf(File::isFile)?.readBytes() }
        } else {
            resolver.openInputStream(uri)?.use { it.readBytes() }
        }
    }.getOrNull() ?: return null

    var finalMime = resolvedMime
    var finalName = name
    if (isImg && finalMime.lowercase(Locale.ROOT) !in webNativeImageMimes) {
        val decoded = runCatching { BitmapFactory.decodeByteArray(bytes, 0, bytes.size) }.getOrNull()
        if (decoded != null) {
            val out = ByteArrayOutputStream()
            if (decoded.compress(Bitmap.CompressFormat.PNG, 100, out)) {
                bytes = out.toByteArray()
                finalMime = "image/png"
                val base = finalName.substringBeforeLast('.', finalName)
                finalName = "$base.png"
            }
            decoded.recycle()
        }
    }
    return PickedPayload(name = finalName, mime = finalMime, isImage = isImg, bytes = bytes)
}

internal fun hasClipboardAttachment(context: Context): Boolean {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return false
    val desc = cm.primaryClipDescription ?: return false
    for (i in 0 until desc.mimeTypeCount) {
        val mt = desc.getMimeType(i)
        if (mt.startsWith("image/") || mt == ClipDescription.MIMETYPE_TEXT_URILIST ||
            (mt != ClipDescription.MIMETYPE_TEXT_PLAIN && mt != ClipDescription.MIMETYPE_TEXT_HTML && mt != ClipDescription.MIMETYPE_TEXT_INTENT)
        ) {
            return true
        }
    }
    return false
}

internal fun readClipboardUris(context: Context): List<Uri> {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return emptyList()
    val clip = cm.primaryClip ?: return emptyList()
    val uris = mutableListOf<Uri>()
    for (i in 0 until clip.itemCount) {
        clip.getItemAt(i).uri?.let { uris.add(it) }
    }
    return uris
}

internal fun insertTextAtCursor(state: TextFieldState, snippet: String) {
    if (snippet.isEmpty()) return
    val cur = state.text.toString()
    val sel = state.selection
    val start = sel.min.coerceIn(0, cur.length)
    val end = sel.max.coerceIn(start, cur.length)
    val before = cur.substring(0, start)
    val after = cur.substring(end)
    val lead = if (before.isNotEmpty() && !before.last().isWhitespace() && !snippet.first().isWhitespace()) " " else ""
    val next = before + lead + snippet + after
    val nextCursor = (before.length + lead.length + snippet.length).coerceIn(0, next.length)
    state.edit {
        replace(0, length, next)
        selection = TextRange(nextCursor)
    }
}

internal fun insertImageTokensIntoState(state: TextFieldState, startIndex: Int, count: Int) {
    if (count <= 0) return
    val cur = state.text.toString()
    val sel = state.selection
    val (next, cursor) = insertImageTokensAtCursor(cur, sel.min, sel.max, startIndex, count)
    state.edit {
        replace(0, length, next)
        selection = TextRange(cursor.coerceIn(0, length))
    }
}

private val activeAttachmentUploadJobs = ConcurrentHashMap<String, Job>()

internal fun launchPendingAttachmentUpload(
    scope: CoroutineScope,
    store: PebbleStore,
    botId: String,
    localId: String,
    bytes: ByteArray,
    name: String,
    mime: String,
    pendingAttachments: MutableList<PendingAttachment>,
) {
    activeAttachmentUploadJobs.remove(localId)?.cancel()
    val job = scope.launch {
        try {
            val res = store.uploadAttachment(botId, bytes, name, mime) { pct ->
                scope.launch {
                    val idx = pendingAttachments.indexOfFirst { it.id == localId }
                    if (idx >= 0) {
                        pendingAttachments[idx] = pendingAttachments[idx].copy(progress = pct)
                    }
                }
            }
            val idx = pendingAttachments.indexOfFirst { it.id == localId }
            if (idx >= 0) {
                pendingAttachments[idx] = pendingAttachments[idx].copy(
                    media = res.media,
                    uploading = false,
                    progress = 100,
                    error = null,
                )
            }
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Throwable) {
            val idx = pendingAttachments.indexOfFirst { it.id == localId }
            if (idx >= 0) {
                pendingAttachments[idx] = pendingAttachments[idx].copy(
                    uploading = false,
                    progress = null,
                    error = errText(e, store.t("uploadFailed")),
                )
            }
        } finally {
            activeAttachmentUploadJobs.remove(localId)
        }
    }
    activeAttachmentUploadJobs[localId] = job
}

internal fun retryPendingAttachmentUpload(
    scope: CoroutineScope,
    store: PebbleStore,
    botId: String,
    localId: String,
    pendingAttachments: MutableList<PendingAttachment>,
) {
    val idx = pendingAttachments.indexOfFirst { it.id == localId }
    if (idx < 0) return
    val target = pendingAttachments[idx]
    val bytes = target.uploadBytes ?: return
    pendingAttachments[idx] = target.copy(uploading = true, progress = 0, error = null)
    launchPendingAttachmentUpload(
        scope = scope,
        store = store,
        botId = botId,
        localId = localId,
        bytes = bytes,
        name = target.name,
        mime = target.mimeType,
        pendingAttachments = pendingAttachments,
    )
}

internal fun cancelAndCleanupPendingAttachment(
    scope: CoroutineScope,
    store: PebbleStore,
    botId: String,
    att: PendingAttachment?,
) {
    if (att == null) return
    activeAttachmentUploadJobs.remove(att.id)?.cancel()
    val mediaId = att.media?.id
    if (!mediaId.isNullOrEmpty() && botId.isNotEmpty()) {
        scope.launch {
            store.deleteStagedAttachment(botId, mediaId)
        }
    }
}

internal fun enqueueAttachmentUris(
    scope: CoroutineScope,
    context: Context,
    store: PebbleStore,
    botId: String,
    uris: List<Uri>,
    forceImage: Boolean,
    pendingAttachments: MutableList<PendingAttachment>,
    textFieldState: TextFieldState,
    dropPermissions: DragAndDropPermissions? = null,
) {
    if (botId.isEmpty() || uris.isEmpty()) {
        runCatching { dropPermissions?.release() }
        return
    }
    scope.launch {
        val payloads = try {
            withContext(Dispatchers.IO) {
                uris.mapNotNull { uri -> readUriPayload(context, uri, forceImage) }
            }
        } finally {
            runCatching { dropPermissions?.release() }
        }
        if (payloads.isEmpty()) return@launch
        val startImgIdx = pendingAttachments.count { it.isImage } + 1
        var imgCount = 0
        val entries = mutableListOf<Pair<String, PickedPayload>>()
        for (info in payloads) {
            val localId = UUID.randomUUID().toString()
            pendingAttachments.add(
                PendingAttachment(
                    id = localId,
                    name = info.name,
                    isImage = info.isImage,
                    mimeType = info.mime,
                    previewBytes = if (info.isImage) info.bytes else null,
                    uploadBytes = info.bytes,
                    uploading = true,
                    progress = 0,
                ),
            )
            if (info.isImage) imgCount += 1
            entries.add(localId to info)
        }
        if (imgCount > 0) {
            insertImageTokensIntoState(textFieldState, startImgIdx, imgCount)
        }
        for ((localId, info) in entries) {
            launchPendingAttachmentUpload(
                scope = scope,
                store = store,
                botId = botId,
                localId = localId,
                bytes = info.bytes,
                name = info.name,
                mime = info.mime,
                pendingAttachments = pendingAttachments,
            )
        }
    }
}

@Composable
internal fun rememberChatDropTarget(
    key: Any,
    activity: Activity?,
    onTargetedChange: (Boolean) -> Unit,
    onDropUris: (List<Uri>, DragAndDropPermissions?) -> Unit,
    onDropText: (String) -> Unit,
): DragAndDropTarget {
    val latestActivity by rememberUpdatedState(activity)
    val latestOnTargeted by rememberUpdatedState(onTargetedChange)
    val latestOnDropUris by rememberUpdatedState(onDropUris)
    val latestOnDropText by rememberUpdatedState(onDropText)
    return remember(key) {
        object : DragAndDropTarget {
            override fun onEntered(event: DragAndDropEvent) {
                latestOnTargeted(true)
            }

            override fun onExited(event: DragAndDropEvent) {
                latestOnTargeted(false)
            }

            override fun onEnded(event: DragAndDropEvent) {
                latestOnTargeted(false)
            }

            override fun onDrop(event: DragAndDropEvent): Boolean {
                latestOnTargeted(false)
                val androidEvent = event.toAndroidDragEvent()
                val clip = androidEvent.clipData ?: return false
                val uris = mutableListOf<Uri>()
                val texts = mutableListOf<String>()
                for (i in 0 until clip.itemCount) {
                    val item = clip.getItemAt(i)
                    val uri = item.uri
                    if (uri != null) {
                        uris.add(uri)
                    } else {
                        val txt = item.text?.toString()?.trim().orEmpty()
                        if (txt.isNotEmpty()) texts.add(txt)
                    }
                }
                if (uris.isNotEmpty()) {
                    val permissions = latestActivity?.let { act ->
                        runCatching { act.requestDragAndDropPermissions(androidEvent) }.getOrNull()
                    }
                    latestOnDropUris(uris, permissions)
                    return true
                }
                if (texts.isNotEmpty()) {
                    latestOnDropText(texts.joinToString("\n"))
                    return true
                }
                return false
            }
        }
    }
}

@Composable
internal fun BoxScope.ChatDropOverlay(
    visible: Boolean,
    hint: String,
    accent: Color,
) {
    if (!visible) return
    val p = LocalPalette.current
    Box(
        modifier = Modifier
            .matchParentSize()
            .background(p.page.copy(alpha = 0.72f)),
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = p.card,
            shape = RoundedCornerShape(14.dp),
            modifier = Modifier.border(1.dp, accent, RoundedCornerShape(14.dp)),
        ) {
            Text(
                text = hint,
                color = p.text,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.padding(horizontal = 18.dp, vertical = 12.dp),
            )
        }
    }
}
