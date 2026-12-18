// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleMediaCodecTuning.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import java.nio.ByteBuffer
import java.util.concurrent.ConcurrentHashMap

/**
 * Shared low-latency Android MediaCodec hardware decoder selection and tuning helpers.
 * Canonical source: pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleMediaCodecTuning.kt
 */
object PebbleMediaCodecTuning {
    private val hardwareDecoderCache = ConcurrentHashMap<String, String>()

    val supportsHardwareHevc: Boolean by lazy {
        runCatching {
            val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
            list.codecInfos.any { info ->
                !info.isEncoder && info.supportedTypes.any {
                    it.equals(MediaFormat.MIMETYPE_VIDEO_HEVC, ignoreCase = true)
                }
            }
        }.getOrDefault(false)
    }

    /**
     * Selects the preferred hardware-accelerated MediaCodec decoder name for the given MIME type,
     * falling back to the first available decoder if no dedicated hardware codec is reported.
     */
    fun selectHardwareDecoderName(mime: String): String? {
        hardwareDecoderCache[mime]?.let { return it.ifEmpty { null } }
        val resolved = runCatching {
            val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
            var fallback: String? = null
            for (info in list.codecInfos) {
                if (info.isEncoder) continue
                if (!info.supportedTypes.any { it.equals(mime, ignoreCase = true) }) continue
                val isHw = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    info.isHardwareAccelerated && !info.isSoftwareOnly
                } else {
                    val lower = info.name.lowercase()
                    !lower.startsWith("omx.google.") && !lower.startsWith("c2.android.")
                }
                if (isHw) return@runCatching info.name
                if (fallback == null) fallback = info.name
            }
            fallback
        }.getOrNull()
        hardwareDecoderCache[mime] = resolved ?: ""
        return resolved
    }

    /**
     * Computes a safe MediaFormat.KEY_MAX_INPUT_SIZE covering high-bitrate IDR keyframes
     * without triggering decoder reconfiguration stalls.
     */
    fun computeMaxInputSize(width: Int, height: Int, packetSize: Int = 0): Int {
        val safeW = maxOf(width, 16)
        val safeH = maxOf(height, 16)
        val pixels = safeW.toLong() * safeH.toLong()
        val baseline = (pixels * 3L / 4L).coerceIn(512L * 1024L, 8L * 1024L * 1024L).toInt()
        return maxOf(baseline, packetSize + (64 * 1024))
    }

    /**
     * Applies full real-time low-latency MediaFormat tuning (KEY_LOW_LATENCY, KEY_OPERATING_RATE,
     * KEY_PRIORITY=0, KEY_MAX_INPUT_SIZE, and CSD buffers) identically across Pebble and Pebble Desktop.
     */
    fun createLowLatencyVideoFormat(
        mime: String,
        width: Int,
        height: Int,
        csd0: ByteArray,
        csd1: ByteArray? = null,
        maxInputSize: Int = computeMaxInputSize(width, height),
    ): MediaFormat {
        val safeW = width.coerceAtLeast(16)
        val safeH = height.coerceAtLeast(16)
        return MediaFormat.createVideoFormat(mime, safeW, safeH).apply {
            setByteBuffer("csd-0", ByteBuffer.wrap(csd0))
            if (csd1 != null && csd1.isNotEmpty()) {
                setByteBuffer("csd-1", ByteBuffer.wrap(csd1))
            }
            setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, maxInputSize)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                setInteger(MediaFormat.KEY_PRIORITY, 0)
                setInteger(MediaFormat.KEY_OPERATING_RATE, Short.MAX_VALUE.toInt())
            }
        }
    }
}
