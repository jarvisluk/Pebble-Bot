package ai.pebble.android.ui.desktop

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentValues
import android.content.Context
import android.content.ContextWrapper
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import android.util.Base64
import android.view.PixelCopy
import android.view.View
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.core.content.FileProvider
import ai.pebble.android.ui.theme.copyToClipboard
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

private val SCREENSHOT_TS_FORMATTER: DateTimeFormatter = DateTimeFormatter.ofPattern("yyyyMMdd_HHmmss", Locale.US)

internal fun formatScreenshotTimestamp(
    instant: Instant = Instant.now(),
    zoneId: ZoneId = ZoneId.systemDefault(),
): String = SCREENSHOT_TS_FORMATTER.format(instant.atZone(zoneId))

data class LocalClipboardPayload(
    val mime: String,
    val text: String = "",
    val imageBase64: String = "",
    val fingerprint: String = "",
)

internal fun readLocalClipboardPayload(context: Context): LocalClipboardPayload? {
    val cm = context.getSystemService(ClipboardManager::class.java) ?: return null
    val clip = cm.primaryClip ?: return null
    if (clip.itemCount <= 0) return null
    val item = clip.getItemAt(0)
    val uri = item.uri
    if (uri != null) {
        val mime = context.contentResolver.getType(uri).orEmpty().lowercase()
        if (mime.startsWith("image/")) {
            val encoded = runCatching {
                context.contentResolver.openInputStream(uri)?.use { stream ->
                    val bmp = BitmapFactory.decodeStream(stream) ?: return@use null
                    val out = ByteArrayOutputStream()
                    bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
                    bmp.recycle()
                    Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP)
                }
            }.getOrNull()
            if (!encoded.isNullOrEmpty()) {
                return LocalClipboardPayload(
                    mime = "image/png",
                    imageBase64 = encoded,
                    fingerprint = "img:${encoded.length}:${encoded.hashCode()}",
                )
            }
        }
    }
    val text = item.coerceToText(context)?.toString().orEmpty()
    if (text.isEmpty()) return null
    return LocalClipboardPayload(
        mime = "text/plain",
        text = text,
        fingerprint = "txt:${text.length}:${text.hashCode()}",
    )
}

internal fun writeRemoteClipboardToLocal(
    context: Context,
    mime: String,
    text: String,
    imageBase64: String,
): Boolean {
    if (mime.equals("image/png", ignoreCase = true) && imageBase64.isNotBlank()) {
        val ok = runCatching {
            val raw = Base64.decode(imageBase64, Base64.DEFAULT)
            val dir = File(context.cacheDir, "pebble-files").apply { mkdirs() }
            val file = File(dir, "remote_clipboard.png")
            FileOutputStream(file).use { it.write(raw) }
            val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
            val cm = context.getSystemService(ClipboardManager::class.java) ?: return@runCatching false
            cm.setPrimaryClip(ClipData.newUri(context.contentResolver, "Pebble Clipboard", uri))
            true
        }.getOrDefault(false)
        if (ok) return true
    }
    if (text.isNotEmpty()) {
        copyToClipboard(context, text)
        return true
    }
    return false
}

private tailrec fun Context.findHostActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findHostActivity()
    else -> null
}

internal fun captureDesktopBitmap(
    hostView: View,
    streamCtrl: H264StreamController,
    fallbackBitmap: ImageBitmap?,
    onBitmap: (Bitmap?) -> Unit,
) {
    val surfaceBmp = streamCtrl.captureBitmap()
    if (surfaceBmp != null) {
        onBitmap(surfaceBmp)
        return
    }
    val fb = fallbackBitmap?.let { runCatching { it.asAndroidBitmap() }.getOrNull() }
    if (fb != null) {
        onBitmap(fb)
        return
    }
    val window = hostView.context.findHostActivity()?.window
    if (window != null && hostView.width > 0 && hostView.height > 0) {
        val bmp = Bitmap.createBitmap(hostView.width, hostView.height, Bitmap.Config.ARGB_8888)
        runCatching {
            PixelCopy.request(
                window,
                bmp,
                { result ->
                    if (result == PixelCopy.SUCCESS) {
                        onBitmap(bmp)
                    } else {
                        bmp.recycle()
                        onBitmap(null)
                    }
                },
                Handler(Looper.getMainLooper()),
            )
        }.onFailure {
            bmp.recycle()
            onBitmap(null)
        }
        return
    }
    onBitmap(null)
}

internal fun saveBitmapToPicturesPebble(context: Context, bitmap: Bitmap): Boolean = runCatching {
    val ts = formatScreenshotTimestamp()
    val fileName = "Pebble_$ts.png"
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
        val values = ContentValues().apply {
            put(MediaStore.Images.Media.DISPLAY_NAME, fileName)
            put(MediaStore.Images.Media.MIME_TYPE, "image/png")
            put(MediaStore.Images.Media.RELATIVE_PATH, "${Environment.DIRECTORY_PICTURES}/Pebble")
            put(MediaStore.Images.Media.IS_PENDING, 1)
        }
        val resolver = context.contentResolver
        val uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values) ?: return@runCatching false
        resolver.openOutputStream(uri)?.use { out ->
            if (!bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)) {
                return@runCatching false
            }
        } ?: return@runCatching false
        values.clear()
        values.put(MediaStore.Images.Media.IS_PENDING, 0)
        resolver.update(uri, values, null, null)
        true
    } else {
        @Suppress("DEPRECATION")
        val picturesDir = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_PICTURES), "Pebble")
        picturesDir.mkdirs()
        val outFile = File(picturesDir, fileName)
        FileOutputStream(outFile).use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }
}.getOrDefault(false)
