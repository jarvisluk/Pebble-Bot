// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleMediaCodecTuning.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

import android.media.MediaCodec
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.view.Surface
import java.nio.ByteBuffer
import java.util.concurrent.ConcurrentHashMap

/**
 * Shared low-latency Android MediaCodec hardware decoder selection and tuning helpers.
 * Canonical source: pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleMediaCodecTuning.kt
 */
object PebbleMediaCodecTuning {
    private val hardwareDecoderCache = ConcurrentHashMap<String, String>()

    /**
     * Vendor low-latency MediaFormat keys tried in Stage 1 of [configureLowLatencyDecoder].
     * Unsupported keys are cleanly stripped in Stage 2 fallback.
     */
    val VENDOR_LOW_LATENCY_KEYS: Array<String> = arrayOf(
        "vendor.qti-ext-dec-low-latency.enable",
        "vendor.qti-ext-dec-picture-order.enable",
        "vendor.low-latency.enable",
        "vdec-lowlatency",
    )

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
     * Creates a preferred hardware [MediaCodec] decoder for [mime], falling back to
     * [MediaCodec.createDecoderByType] if codec creation by name fails.
     */
    fun createPreferredDecoder(mime: String): MediaCodec {
        val hwName = selectHardwareDecoderName(mime)
        return if (hwName != null) {
            runCatching { MediaCodec.createByCodecName(hwName) }
                .getOrElse { MediaCodec.createDecoderByType(mime) }
        } else {
            MediaCodec.createDecoderByType(mime)
        }
    }

    /**
     * Computes a safe MediaFormat.KEY_MAX_INPUT_SIZE covering high-bitrate IDR keyframes
     * without triggering decoder reconfiguration stalls.
     */
    fun computeMaxInputSize(width: Int, height: Int, packetSize: Int = 0): Int {
        val safeW = maxOf(width, 16).toLong()
        val safeH = maxOf(height, 16).toLong()
        val pixelEstimate = safeW * safeH
        val packetEstimate = maxOf(packetSize, 0).toLong() * 2L
        val floorBytes = 1024L * 1024L
        val capBytes = 16L * 1024L * 1024L
        val requested = maxOf(pixelEstimate, packetEstimate, floorBytes)
        return minOf(maxOf(requested, packetSize.toLong() + 64L * 1024L), capBytes).toInt()
    }

    /**
     * Applies base real-time low-latency MediaFormat tuning (KEY_LOW_LATENCY, KEY_PRIORITY=0,
     * KEY_MAX_INPUT_SIZE, and CSD buffers) identically across Pebble and Pebble Desktop.
     * Pair with [configureLowLatencyDecoder] for 3-stage vendor low-latency + KEY_OPERATING_RATE fallback.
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
            }
        }
    }

    /**
     * Configures [codec] for real-time low-latency decoding with a 3-stage fallback:
     * 1. Vendor low-latency keys (`vendor.qti-ext-dec-low-latency.enable`, etc.) + `KEY_OPERATING_RATE`.
     * 2. Standard `KEY_OPERATING_RATE` (vendor keys removed).
     * 3. Baseline low-latency format (`KEY_OPERATING_RATE` removed).
     *
     * Returns `true` if Stage 1 vendor low-latency keys were accepted by the decoder.
     */
    fun configureLowLatencyDecoder(
        codec: MediaCodec,
        format: MediaFormat,
        surface: Surface,
        targetFps: Int = 60,
    ): Boolean {
        val safeFps = maxOf(60, targetFps)
        format.setInteger(MediaFormat.KEY_FRAME_RATE, safeFps)
        return try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                format.setInteger(MediaFormat.KEY_OPERATING_RATE, safeFps)
            }
            for (k in VENDOR_LOW_LATENCY_KEYS) {
                format.setInteger(k, 1)
            }
            codec.configure(format, surface, null, 0)
            true
        } catch (_: Exception) {
            removeFormatKeys(format, VENDOR_LOW_LATENCY_KEYS)
            try {
                codec.configure(format, surface, null, 0)
                false
            } catch (_: Exception) {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                    removeFormatKey(format, MediaFormat.KEY_OPERATING_RATE)
                }
                codec.configure(format, surface, null, 0)
                false
            }
        }
    }

    /**
     * Extracts exact visible output dimensions from a MediaCodec output format,
     * honoring crop-rect (`crop-left`/`crop-right`/`crop-top`/`crop-bottom`) when present.
     */
    fun extractOutputDimensions(outFormat: MediaFormat): Pair<Int, Int> {
        val outW = runCatching {
            if (outFormat.containsKey("crop-right") && outFormat.containsKey("crop-left")) {
                outFormat.getInteger("crop-right") - outFormat.getInteger("crop-left") + 1
            } else {
                outFormat.getInteger(MediaFormat.KEY_WIDTH)
            }
        }.getOrDefault(0)
        val outH = runCatching {
            if (outFormat.containsKey("crop-bottom") && outFormat.containsKey("crop-top")) {
                outFormat.getInteger("crop-bottom") - outFormat.getInteger("crop-top") + 1
            } else {
                outFormat.getInteger(MediaFormat.KEY_HEIGHT)
            }
        }.getOrDefault(0)
        return outW to outH
    }

    private fun removeFormatKeys(format: MediaFormat, keys: Array<String>) {
        for (k in keys) {
            removeFormatKey(format, k)
        }
    }

    private fun removeFormatKey(format: MediaFormat, key: String) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            format.removeKey(key)
        } else {
            runCatching { format.setString(key, null) }
        }
    }
}
