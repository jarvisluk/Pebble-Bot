package ai.pebble.android.ui.chat

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.media.MediaScannerConnection
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculateCentroid
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChanged
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.nio.ByteBuffer
import kotlin.math.abs
import kotlin.math.min
import kotlin.math.sqrt

private const val FULL_RES_MAX_TEXTURE_SIDE = 4096
private const val FULL_RES_MAX_PIXEL_AREA = 32_000_000L

private sealed interface GalleryPageState {
    data object Loading : GalleryPageState
    data class Loaded(val bitmap: ImageBitmap) : GalleryPageState
    data object Error : GalleryPageState
}

private data class GalleryFeedback(
    val message: String,
    val isError: Boolean = false,
)

private fun decodeFullResolutionImageBitmap(bytes: ByteArray): ImageBitmap? {
    if (bytes.isEmpty()) return null
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
        val decoded = runCatching {
            val source = ImageDecoder.createSource(ByteBuffer.wrap(bytes))
            ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
                decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
                val w = info.size.width.coerceAtLeast(1)
                val h = info.size.height.coerceAtLeast(1)
                var scale = 1.0
                val maxSide = maxOf(w, h)
                if (maxSide > FULL_RES_MAX_TEXTURE_SIDE) {
                    scale = min(scale, FULL_RES_MAX_TEXTURE_SIDE.toDouble() / maxSide.toDouble())
                }
                val area = w.toLong() * h.toLong()
                if (area > FULL_RES_MAX_PIXEL_AREA) {
                    scale = min(scale, sqrt(FULL_RES_MAX_PIXEL_AREA.toDouble() / area.toDouble()))
                }
                if (scale < 0.999) {
                    decoder.setTargetSize(
                        (w * scale).toInt().coerceAtLeast(1),
                        (h * scale).toInt().coerceAtLeast(1),
                    )
                }
            }.asImageBitmap()
        }.getOrNull()
        if (decoded != null) return decoded
    }
    return runCatching {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
        val w = bounds.outWidth.coerceAtLeast(1)
        val h = bounds.outHeight.coerceAtLeast(1)
        var sample = 1
        while (maxOf(w, h) / sample > FULL_RES_MAX_TEXTURE_SIDE || (w.toLong() / sample) * (h.toLong() / sample) > FULL_RES_MAX_PIXEL_AREA) {
            sample *= 2
        }
        val opts = BitmapFactory.Options().apply { inSampleSize = sample }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap()
    }.getOrNull()
}

private fun inferImageMimeType(fileName: String, mimeType: String?): String {
    val clean = mimeType?.substringBefore(';')?.trim()?.lowercase().orEmpty()
    if (clean.startsWith("image/")) return clean
    return when (fileName.substringAfterLast('.', "").lowercase()) {
        "jpg", "jpeg" -> "image/jpeg"
        "webp" -> "image/webp"
        "gif" -> "image/gif"
        "bmp" -> "image/bmp"
        "avif" -> "image/avif"
        "heic" -> "image/heic"
        "heif" -> "image/heif"
        else -> "image/png"
    }
}

private fun ensureImageExtension(fileName: String, mimeType: String): String {
    val trimmed = sanitizeTempFileName(fileName, "pebble_image")
    if (trimmed.contains('.')) return trimmed
    val ext = when (mimeType.lowercase()) {
        "image/jpeg" -> "jpg"
        "image/webp" -> "webp"
        "image/gif" -> "gif"
        "image/bmp" -> "bmp"
        "image/avif" -> "avif"
        "image/heic" -> "heic"
        "image/heif" -> "heif"
        else -> "png"
    }
    return "$trimmed.$ext"
}

internal fun saveImageBytesToGallery(
    context: Context,
    bytes: ByteArray,
    fileName: String,
    mimeType: String?,
): Boolean {
    if (bytes.isEmpty()) return false
    val resolvedMime = inferImageMimeType(fileName, mimeType)
    val resolvedName = ensureImageExtension(fileName, resolvedMime)
    return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.Images.Media.DISPLAY_NAME, resolvedName)
            put(MediaStore.Images.Media.MIME_TYPE, resolvedMime)
            put(MediaStore.Images.Media.RELATIVE_PATH, "${Environment.DIRECTORY_PICTURES}/Pebble")
            put(MediaStore.Images.Media.IS_PENDING, 1)
        }
        val uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values) ?: return false
        val wrote = runCatching {
            resolver.openOutputStream(uri)?.use { out ->
                out.write(bytes)
                out.flush()
                true
            } ?: false
        }.getOrDefault(false)
        if (!wrote) {
            runCatching { resolver.delete(uri, null, null) }
            return false
        }
        val doneValues = ContentValues().apply { put(MediaStore.Images.Media.IS_PENDING, 0) }
        runCatching { resolver.update(uri, doneValues, null, null) }
        true
    } else {
        runCatching {
            @Suppress("DEPRECATION")
            val dir = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_PICTURES), "Pebble")
            dir.mkdirs()
            val outFile = File(dir, resolvedName)
            FileOutputStream(outFile).use { it.write(bytes) }
            MediaScannerConnection.scanFile(context, arrayOf(outFile.absolutePath), arrayOf(resolvedMime), null)
            true
        }.getOrDefault(false)
    }
}

private fun writeImageCacheFile(
    context: Context,
    bytes: ByteArray,
    fileId: String,
    fileName: String,
    mimeType: String?,
): android.net.Uri {
    val resolvedMime = inferImageMimeType(fileName, mimeType)
    val resolvedName = ensureImageExtension(fileName, resolvedMime)
    val rootDir = File(context.cacheDir, "pebble-files")
    val dir = File(rootDir, sanitizeTempFileName(fileId, "gallery")).apply { mkdirs() }
    val dst = File(dir, resolvedName)
    dst.writeBytes(bytes)
    return FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst)
}

private fun shareImageBytes(
    context: Context,
    bytes: ByteArray,
    fileId: String,
    fileName: String,
    mimeType: String?,
): Boolean = runCatching {
    val resolvedMime = inferImageMimeType(fileName, mimeType)
    val uri = writeImageCacheFile(context, bytes, fileId, fileName, resolvedMime)
    val intent = Intent(Intent.ACTION_SEND).apply {
        type = resolvedMime
        putExtra(Intent.EXTRA_STREAM, uri)
        clipData = ClipData.newRawUri(fileName, uri)
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }
    context.startActivity(Intent.createChooser(intent, fileName))
    true
}.getOrDefault(false)

private fun copyImageBytesToClipboard(
    context: Context,
    bytes: ByteArray,
    fileId: String,
    fileName: String,
    mimeType: String?,
): Boolean = runCatching {
    val resolvedMime = inferImageMimeType(fileName, mimeType)
    val uri = writeImageCacheFile(context, bytes, fileId, fileName, resolvedMime)
    val cm = context.getSystemService(ClipboardManager::class.java) ?: return@runCatching false
    cm.setPrimaryClip(ClipData.newUri(context.contentResolver, fileName, uri))
    true
}.getOrDefault(false)

@Composable
fun ImageGalleryDialog(
    store: PebbleStore,
    presentation: ImageGalleryPresentation,
    onDismiss: () -> Unit,
) {
    val items = presentation.items
    if (items.isEmpty()) {
        LaunchedEffect(Unit) { onDismiss() }
        return
    }
    val p = LocalPalette.current
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val safeInitial = presentation.initialIndex.coerceIn(0, items.lastIndex)
    val pagerState = rememberPagerState(initialPage = safeInitial, pageCount = { items.size })

    var chromeVisible by remember { mutableStateOf(true) }
    var currentZoom by remember { mutableFloatStateOf(GALLERY_MIN_ZOOM) }
    var dismissDragY by remember { mutableFloatStateOf(0f) }
    var busyAction by remember { mutableStateOf(false) }
    var feedback by remember { mutableStateOf<GalleryFeedback?>(null) }
    var feedbackSeq by remember { mutableIntStateOf(0) }
    var pendingSaveAfterPermission by remember { mutableStateOf(false) }

    val pageStates = remember { mutableStateMapOf<String, GalleryPageState>() }
    val rawBytesMap = remember { mutableStateMapOf<String, ByteArray>() }
    val retryMap = remember { mutableStateMapOf<String, Int>() }
    val inFlightBytes = remember { HashMap<String, Deferred<ByteArray>>() }
    val inFlightPages = remember { HashSet<String>() }

    fun showFeedback(msg: String, isError: Boolean = false) {
        feedback = GalleryFeedback(msg, isError)
        feedbackSeq += 1
    }

    LaunchedEffect(feedbackSeq) {
        if (feedback != null) {
            delay(1900L)
            feedback = null
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            inFlightBytes.values.forEach { it.cancel() }
            inFlightBytes.clear()
            inFlightPages.clear()
            pageStates.clear()
            rawBytesMap.clear()
        }
    }

    suspend fun fetchItemBytes(item: ImageGalleryItem): ByteArray {
        rawBytesMap[item.id]?.let { return it }
        item.localBytes?.takeIf { it.isNotEmpty() }?.let {
            rawBytesMap[item.id] = it
            return it
        }
        val existing = inFlightBytes[item.id]
        if (existing != null && existing.isActive) {
            return existing.await()
        }
        val rawUrl = item.url?.trim().orEmpty()
        if (rawUrl.isEmpty()) error("missing_url")
        val deferred = scope.async(Dispatchers.IO) {
            if (item.requiresAuth) {
                store.fetchMediaBytes(rawUrl)
            } else {
                val req = Request.Builder().url(rawUrl).get().build()
                SharedHttp.apiClient.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) error("HTTP ${resp.code}")
                    resp.body?.bytes() ?: error("empty_body")
                }
            }
        }
        inFlightBytes[item.id] = deferred
        return try {
            val bytes = deferred.await()
            rawBytesMap[item.id] = bytes
            bytes
        } finally {
            if (inFlightBytes[item.id] === deferred) {
                inFlightBytes.remove(item.id)
            }
        }
    }

    suspend fun loadPage(item: ImageGalleryItem) {
        val currentState = pageStates[item.id]
        if (currentState is GalleryPageState.Loaded) return
        if (!inFlightPages.add(item.id)) return
        pageStates[item.id] = GalleryPageState.Loading
        try {
            val bmp = runCatching {
                val bytes = fetchItemBytes(item)
                withContext(Dispatchers.IO) { decodeFullResolutionImageBitmap(bytes) }
            }.getOrNull()
            pageStates[item.id] = if (bmp != null) GalleryPageState.Loaded(bmp) else GalleryPageState.Error
        } finally {
            inFlightPages.remove(item.id)
        }
    }

    val currentItem = items[pagerState.currentPage.coerceIn(0, items.lastIndex)]

    LaunchedEffect(pagerState.currentPage, items.size) {
        currentZoom = GALLERY_MIN_ZOOM
        dismissDragY = 0f
        val idx = pagerState.currentPage
        collectEvictableGalleryIds(items, idx, pageStates.keys, GALLERY_BITMAP_KEEP_RADIUS).forEach { evictId ->
            if (evictId !in inFlightPages) {
                pageStates.remove(evictId)
            }
        }
        collectEvictableGalleryIds(items, idx, rawBytesMap.keys, GALLERY_BYTES_KEEP_RADIUS).forEach { evictId ->
            if (evictId !in inFlightBytes && evictId !in inFlightPages) {
                rawBytesMap.remove(evictId)
            }
        }
        listOf(idx - 1, idx + 1).filter { it in items.indices }.forEach { neighborIdx ->
            val neighbor = items[neighborIdx]
            if (pageStates[neighbor.id] == null && neighbor.id !in inFlightPages) {
                launch { loadPage(neighbor) }
            }
        }
    }

    fun executeSave(item: ImageGalleryItem) {
        if (busyAction) return
        busyAction = true
        scope.launch {
            try {
                val bytes = fetchItemBytes(item)
                val ok = withContext(Dispatchers.IO) {
                    saveImageBytesToGallery(context, bytes, item.fileName, item.mimeType)
                }
                if (ok) {
                    showFeedback(store.t("imgPreviewSavedPhotos"))
                } else {
                    showFeedback(store.t("imgPreviewSaveFailed"), isError = true)
                }
            } catch (_: Throwable) {
                showFeedback(store.t("imgPreviewSaveFailed"), isError = true)
            } finally {
                busyAction = false
            }
        }
    }

    val legacyWritePermissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        val shouldRun = pendingSaveAfterPermission
        pendingSaveAfterPermission = false
        if (!shouldRun) return@rememberLauncherForActivityResult
        if (granted) {
            executeSave(currentItem)
        } else {
            showFeedback(store.t("imgPreviewPhotoDenied"), isError = true)
        }
    }

    fun triggerSave() {
        if (busyAction) return
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) {
            val granted = ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.WRITE_EXTERNAL_STORAGE,
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) {
                pendingSaveAfterPermission = true
                legacyWritePermissionLauncher.launch(Manifest.permission.WRITE_EXTERNAL_STORAGE)
                return
            }
        }
        executeSave(currentItem)
    }

    fun triggerShare() {
        if (busyAction) return
        busyAction = true
        scope.launch {
            try {
                val bytes = fetchItemBytes(currentItem)
                val ok = withContext(Dispatchers.IO) {
                    shareImageBytes(context, bytes, currentItem.mediaId ?: currentItem.id, currentItem.fileName, currentItem.mimeType)
                }
                if (!ok) showFeedback(store.t("imgPreviewShareFailed"), isError = true)
            } catch (_: Throwable) {
                showFeedback(store.t("imgPreviewShareFailed"), isError = true)
            } finally {
                busyAction = false
            }
        }
    }

    fun triggerCopy() {
        if (busyAction) return
        busyAction = true
        scope.launch {
            try {
                val bytes = fetchItemBytes(currentItem)
                val ok = withContext(Dispatchers.IO) {
                    copyImageBytesToClipboard(context, bytes, currentItem.mediaId ?: currentItem.id, currentItem.fileName, currentItem.mimeType)
                }
                if (ok) {
                    showFeedback(store.t("imgPreviewCopied"))
                } else {
                    showFeedback(store.t("imgPreviewCopyFailed"), isError = true)
                }
            } catch (_: Throwable) {
                showFeedback(store.t("imgPreviewCopyFailed"), isError = true)
            } finally {
                busyAction = false
            }
        }
    }

    val dismissThresholdPx = remember(density) { with(density) { 120.dp.toPx() } }
    val topChromeBrush = remember {
        Brush.verticalGradient(listOf(Color.Black.copy(alpha = 0.72f), Color.Transparent))
    }
    val bottomChromeBrush = remember {
        Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(alpha = 0.78f)))
    }
    val backdropAlpha = if (dismissDragY > 0f) (1f - dismissDragY / (dismissThresholdPx * 3f)).coerceIn(0.25f, 1f) else 1f
    val dismissScale = if (dismissDragY > 0f) (1f - dismissDragY / (dismissThresholdPx * 11f)).coerceIn(0.86f, 1f) else 1f

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(
            usePlatformDefaultWidth = false,
            decorFitsSystemWindows = false,
        ),
    ) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color.Black.copy(alpha = backdropAlpha))
                .semantics { contentDescription = store.t("imgPreviewTitle") },
        ) {
            HorizontalPager(
                state = pagerState,
                userScrollEnabled = currentZoom <= 1.02f && dismissDragY <= 1f,
                modifier = Modifier
                    .fillMaxSize()
                    .graphicsLayer {
                        scaleX = dismissScale
                        scaleY = dismissScale
                        translationY = dismissDragY
                    },
            ) { pageIdx ->
                val item = items[pageIdx]
                val retryEpoch = retryMap[item.id] ?: 0
                LaunchedEffect(item.id, retryEpoch) {
                    loadPage(item)
                }
                val pageState = pageStates[item.id] ?: GalleryPageState.Loading
                val isCurrentPage = pageIdx == pagerState.currentPage
                GalleryZoomablePage(
                    store = store,
                    item = item,
                    state = pageState,
                    isCurrentPage = isCurrentPage,
                    dismissThresholdPx = dismissThresholdPx,
                    onZoomChanged = { z -> if (isCurrentPage) currentZoom = z },
                    onToggleChrome = { chromeVisible = !chromeVisible },
                    onDismissDrag = { dy -> dismissDragY = dy },
                    onDismissCommit = onDismiss,
                    onRetry = {
                        pageStates[item.id] = GalleryPageState.Loading
                        retryMap[item.id] = retryEpoch + 1
                    },
                )
            }

            AnimatedVisibility(
                visible = chromeVisible,
                enter = fadeIn(),
                exit = fadeOut(),
                modifier = Modifier.align(Alignment.TopCenter),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(topChromeBrush)
                        .statusBarsPadding()
                        .padding(horizontal = 8.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    IconButton(onClick = onDismiss) {
                        Icon(
                            painter = painterResource(PebbleIcons.Close),
                            contentDescription = store.t("close"),
                            tint = Color.White,
                        )
                    }
                    if (items.size > 1) {
                        Text(
                            text = store.t(
                                "imgPreviewCounter",
                                mapOf("current" to (pagerState.currentPage + 1).toString(), "total" to items.size.toString()),
                            ),
                            color = Color.White,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier
                                .clip(RoundedCornerShape(999.dp))
                                .background(Color.White.copy(alpha = 0.16f))
                                .padding(horizontal = 10.dp, vertical = 4.dp),
                        )
                    }
                    Text(
                        text = currentItem.fileName,
                        color = p.stageMute,
                        fontSize = PebbleFont.secondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                }
            }

            feedback?.let { fb ->
                Box(
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .navigationBarsPadding()
                        .padding(bottom = 84.dp, start = 20.dp, end = 20.dp)
                        .clip(RoundedCornerShape(999.dp))
                        .background(if (fb.isError) p.danger.copy(alpha = 0.92f) else p.stagePill)
                        .padding(horizontal = 16.dp, vertical = 10.dp),
                ) {
                    Text(
                        text = fb.message,
                        color = Color.White,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            AnimatedVisibility(
                visible = chromeVisible,
                enter = fadeIn(),
                exit = fadeOut(),
                modifier = Modifier.align(Alignment.BottomCenter),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(bottomChromeBrush)
                        .navigationBarsPadding()
                        .padding(horizontal = 20.dp, vertical = 12.dp),
                    horizontalArrangement = Arrangement.SpaceEvenly,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    GalleryActionIconButton(
                        iconRes = PebbleIcons.ArrowCircleDown,
                        label = store.t("save"),
                        enabled = !busyAction,
                        onClick = ::triggerSave,
                    )
                    if (currentItem.canForward && currentItem.messageId != null && presentation.onForwardMessage != null) {
                        val msgId = currentItem.messageId
                        GalleryActionIconButton(
                            iconRes = PebbleIcons.ArrowForward,
                            label = store.t("msgForward"),
                            enabled = !busyAction,
                            onClick = {
                                onDismiss()
                                presentation.onForwardMessage.invoke(msgId)
                            },
                        )
                    }
                    GalleryActionIconButton(
                        iconRes = PebbleIcons.IosShare,
                        label = store.t("imgPreviewShare"),
                        enabled = !busyAction,
                        onClick = ::triggerShare,
                    )
                    GalleryActionIconButton(
                        iconRes = PebbleIcons.ContentPaste,
                        label = store.t("imgPreviewCopy"),
                        enabled = !busyAction,
                        onClick = ::triggerCopy,
                    )
                }
            }
        }
    }
}

@Composable
private fun GalleryActionIconButton(
    iconRes: Int,
    label: String,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    IconButton(
        onClick = onClick,
        enabled = enabled,
    ) {
        Box(
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .background(Color.White.copy(alpha = if (enabled) 0.16f else 0.08f)),
            contentAlignment = Alignment.Center,
        ) {
            Icon(
                painter = painterResource(iconRes),
                contentDescription = label,
                tint = if (enabled) Color.White else Color.White.copy(alpha = 0.4f),
                modifier = Modifier.size(20.dp),
            )
        }
    }
}

@Composable
private fun GalleryZoomablePage(
    store: PebbleStore,
    item: ImageGalleryItem,
    state: GalleryPageState,
    isCurrentPage: Boolean,
    dismissThresholdPx: Float,
    onZoomChanged: (Float) -> Unit,
    onToggleChrome: () -> Unit,
    onDismissDrag: (Float) -> Unit,
    onDismissCommit: () -> Unit,
    onRetry: () -> Unit,
) {
    val p = LocalPalette.current
    var scale by remember(item.id) { mutableFloatStateOf(GALLERY_MIN_ZOOM) }
    var offset by remember(item.id) { mutableStateOf(Offset.Zero) }
    var viewportSize by remember { mutableStateOf(IntSize.Zero) }

    LaunchedEffect(isCurrentPage) {
        if (!isCurrentPage && scale != GALLERY_MIN_ZOOM) {
            scale = GALLERY_MIN_ZOOM
            offset = Offset.Zero
        }
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .onSizeChanged { viewportSize = it }
            .pointerInput(item.id) {
                detectTapGestures(
                    onTap = { onToggleChrome() },
                    onDoubleTap = { tapOffset ->
                        if (state !is GalleryPageState.Loaded) return@detectTapGestures
                        if (scale > GALLERY_MIN_ZOOM + 0.05f) {
                            scale = GALLERY_MIN_ZOOM
                            offset = Offset.Zero
                            onZoomChanged(GALLERY_MIN_ZOOM)
                        } else {
                            val nextScale = GALLERY_DOUBLE_TAP_ZOOM
                            val vw = viewportSize.width.toFloat().coerceAtLeast(1f)
                            val vh = viewportSize.height.toFloat().coerceAtLeast(1f)
                            val cx = tapOffset.x - vw / 2f
                            val cy = tapOffset.y - vh / 2f
                            val (clampedX, clampedY) = clampGalleryPanOffset(
                                x = cx - cx * nextScale,
                                y = cy - cy * nextScale,
                                scale = nextScale,
                                viewportW = vw,
                                viewportH = vh,
                                contentW = vw,
                                contentH = vh,
                            )
                            scale = nextScale
                            offset = Offset(clampedX, clampedY)
                            onZoomChanged(nextScale)
                        }
                    },
                )
            }
            .pointerInput(item.id, state is GalleryPageState.Loaded) {
                if (state !is GalleryPageState.Loaded) return@pointerInput
                awaitEachGesture {
                    awaitFirstDown(requireUnconsumed = false)
                    var dragMode = 0 // 0=undecided, 1=pan/zoom, 2=dismiss
                    var totalDragY = 0f
                    do {
                        val event = awaitPointerEvent()
                        val pressed = event.changes.count { it.pressed }
                        if (pressed >= 2) {
                            dragMode = 1
                            val zoomChange = event.calculateZoom()
                            val panChange = event.calculatePan()
                            val nextScale = clampGalleryZoomScale(scale * zoomChange)
                            val vw = viewportSize.width.toFloat().coerceAtLeast(1f)
                            val vh = viewportSize.height.toFloat().coerceAtLeast(1f)
                            val centroid = event.calculateCentroid(useCurrent = false)
                            val rawX = offset.x + panChange.x
                            val rawY = offset.y + panChange.y
                            val (cx, cy) = clampGalleryPanOffset(rawX, rawY, nextScale, vw, vh, vw, vh)
                            scale = nextScale
                            offset = if (nextScale > GALLERY_MIN_ZOOM) Offset(cx, cy) else Offset.Zero
                            onZoomChanged(nextScale)
                            if (centroid != Offset.Unspecified) {
                                event.changes.forEach { if (it.positionChanged()) it.consume() }
                            }
                        } else if (pressed == 1) {
                            val panChange = event.calculatePan()
                            if (scale > GALLERY_MIN_ZOOM + 0.02f) {
                                dragMode = 1
                                val vw = viewportSize.width.toFloat().coerceAtLeast(1f)
                                val vh = viewportSize.height.toFloat().coerceAtLeast(1f)
                                val (cx, cy) = clampGalleryPanOffset(
                                    offset.x + panChange.x,
                                    offset.y + panChange.y,
                                    scale,
                                    vw,
                                    vh,
                                    vw,
                                    vh,
                                )
                                offset = Offset(cx, cy)
                                event.changes.forEach { if (it.positionChanged()) it.consume() }
                            } else {
                                if (dragMode == 0 && (abs(panChange.x) > 4f || abs(panChange.y) > 4f)) {
                                    if (panChange.y > 0f && abs(panChange.y) > abs(panChange.x) * 1.25f) {
                                        dragMode = 2
                                    }
                                }
                                if (dragMode == 2) {
                                    totalDragY = (totalDragY + panChange.y).coerceAtLeast(0f)
                                    onDismissDrag(totalDragY)
                                    event.changes.forEach { if (it.positionChanged()) it.consume() }
                                }
                            }
                        }
                    } while (event.changes.any { it.pressed })

                    if (dragMode == 2) {
                        if (totalDragY > dismissThresholdPx) {
                            onDismissCommit()
                        } else {
                            onDismissDrag(0f)
                        }
                    }
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        when (state) {
            is GalleryPageState.Loaded -> {
                Image(
                    bitmap = state.bitmap,
                    contentDescription = item.alt ?: item.fileName,
                    contentScale = ContentScale.Fit,
                    modifier = Modifier
                        .fillMaxSize()
                        .graphicsLayer {
                            scaleX = scale
                            scaleY = scale
                            translationX = offset.x
                            translationY = offset.y
                        },
                )
            }
            GalleryPageState.Loading -> {
                CircularProgressIndicator(
                    color = Color.White,
                    strokeWidth = 2.5.dp,
                    modifier = Modifier.size(30.dp),
                )
            }
            GalleryPageState.Error -> {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    modifier = Modifier.padding(24.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Image),
                        contentDescription = null,
                        tint = p.stageMute,
                        modifier = Modifier.size(36.dp),
                    )
                    Text(
                        text = store.t("imgPreviewLoadFailed"),
                        color = p.stageText,
                        fontSize = PebbleFont.body,
                    )
                    Spacer(modifier = Modifier.size(2.dp))
                    Button(
                        onClick = onRetry,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = Color.White,
                            contentColor = Color.Black,
                        ),
                    ) {
                        Text(
                            text = store.t("imgPreviewRetry"),
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
        }
    }
}
