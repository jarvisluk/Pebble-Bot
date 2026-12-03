package ai.pebble.android.ui.desktop

import java.nio.ByteBuffer

object DesktopV2Protocol {
    const val VERSION: Int = 0x02
    const val HEADER_SIZE: Int = 36

    const val MSG_TYPE_CODEC_CONFIG: Int = 0x01
    const val MSG_TYPE_VIDEO_FRAME: Int = 0x02
    const val MSG_TYPE_STILL_JPEG: Int = 0x03

    const val CODEC_H264: Int = 0x01
    const val CODEC_HEVC: Int = 0x02
    const val CODEC_JPEG: Int = 0x03

    const val FLAG_KEY: Int = 0x01
    const val FLAG_CONFIG_CHANGED: Int = 0x02
    const val FLAG_DISCONTINUITY: Int = 0x04
    const val FLAG_REMOTE_FALLBACK: Int = 0x08
    const val FLAG_IDLE_HEARTBEAT: Int = 0x10

    // Unified cross-platform timers & retry constants (docs/remote-desktop-v2.md §6.1)
    const val WS_CONNECT_TIMEOUT_MS: Long = 5_000L
    const val FIRST_FRAME_WATCHDOG_MS: Long = 4_000L
    const val PING_INTERVAL_MS: Long = 5_000L
    const val PONG_TIMEOUT_MS: Long = 15_000L
    val RECONNECT_BACKOFF_MS: LongArray = longArrayOf(500L, 1_000L, 2_000L, 4_000L, 8_000L)
    const val RECONNECT_JITTER_FRACTION: Double = 0.20
    const val STREAMING_RESET_BACKOFF_MS: Long = 10_000L
    const val FRAME_POLL_TIMEOUT_MS: Long = 10_000L
    const val FRAME_POLL_MAX_CONSEC_ERRORS: Int = 2
    const val MAX_RECONNECTS_BEFORE_STEP_DOWN: Int = 3
    const val MAX_TOTAL_RECONNECTS: Int = 5
    const val MAX_CONSEC_DECODE_FAILS_STREAMING: Int = 3

    // Canonical error codes (Table 4.4)
    const val ERR_SCREEN_RECORDING_DENIED = "screen_recording_denied"
    const val ERR_ACCESSIBILITY_DENIED = "accessibility_denied"
    const val ERR_CAPTURE_STALLED = "capture_stalled"
    const val ERR_CAPTURE_INTERRUPTED = "capture_interrupted"
    const val ERR_STREAM_TIMEOUT = "stream_timeout"
    const val ERR_DECODER_FAILED = "decoder_failed"
    const val ERR_TARGET_OFFLINE = "target_offline"
    const val ERR_INPUT_DISABLED = "input_disabled"
    const val ERR_INPUT_OVERLOADED = "input_overloaded"
    const val ERR_TOO_MANY_VIEWERS = "too_many_viewers"
    const val ERR_UNSUPPORTED_SLOT = "unsupported_slot"
    const val ERR_PEER_VIEW_DISABLED = "peer_view_disabled"
    const val ERR_PEER_CONTROL_DISABLED = "peer_control_disabled"

    private val ERROR_I18N_MAP: Map<String, String> = mapOf(
        ERR_SCREEN_RECORDING_DENIED to "deskScreenRecordingDenied",
        ERR_ACCESSIBILITY_DENIED to "deskAccessibilityDenied",
        ERR_CAPTURE_STALLED to "deskCaptureStalled",
        ERR_CAPTURE_INTERRUPTED to "deskCaptureInterrupted",
        ERR_STREAM_TIMEOUT to "deskStreamTimeout",
        ERR_DECODER_FAILED to "deskDecoderFailed",
        ERR_TARGET_OFFLINE to "deskTargetOffline",
        ERR_INPUT_DISABLED to "deskInputDisabled",
        ERR_INPUT_OVERLOADED to "deskInputOverloaded",
        ERR_TOO_MANY_VIEWERS to "deskTooManyViewers",
        ERR_UNSUPPORTED_SLOT to "deskUnsupportedSlot",
        ERR_PEER_VIEW_DISABLED to "deskPeerViewDisabled",
        ERR_PEER_CONTROL_DISABLED to "deskPeerControlDisabled",
    )

    private val TERMINAL_SESSION_CODES: Set<String> = setOf(
        ERR_TARGET_OFFLINE,
        ERR_TOO_MANY_VIEWERS,
        ERR_UNSUPPORTED_SLOT,
        ERR_PEER_VIEW_DISABLED,
    )

    fun errorI18nKey(code: String): String? = ERROR_I18N_MAP[code.trim().lowercase()]

    fun isTerminalSessionError(code: String): Boolean = code.trim().lowercase() in TERMINAL_SESSION_CODES

    fun resolveErrorMessage(
        code: String,
        rawError: String,
        translate: (String) -> String,
    ): String {
        val key = errorI18nKey(code)
        if (key != null) return translate(key)
        return rawError.trim().ifEmpty { translate("connFailed") }
    }

    fun computeReconnectDelayMs(
        backoffIndex: Int,
        jitterUnit: Double = (Math.random() * 2.0 - 1.0),
    ): Long {
        val idx = backoffIndex.coerceIn(0, RECONNECT_BACKOFF_MS.lastIndex)
        val base = RECONNECT_BACKOFF_MS[idx]
        val clampedJitter = jitterUnit.coerceIn(-1.0, 1.0)
        val factor = 1.0 + clampedJitter * RECONNECT_JITTER_FRACTION
        return (base * factor).toLong().coerceAtLeast(100L)
    }

    /**
     * Parses the fixed 36-byte big-endian Remote Desktop v2 binary header and validates
     * `ver == 0x02`, valid `msgType`/`codec`, and exact `raw.size == 36 + payloadLen`.
     */
    fun parseHeader(raw: ByteArray, offset: Int = 0, totalLen: Int = raw.size - offset): DesktopV2FrameHeader? {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > raw.size) return null

        val ver = u8(raw, offset + 0)
        if (ver != VERSION) return null

        val msgType = u8(raw, offset + 1)
        if (msgType != MSG_TYPE_CODEC_CONFIG && msgType != MSG_TYPE_VIDEO_FRAME && msgType != MSG_TYPE_STILL_JPEG) {
            return null
        }

        val codec = u8(raw, offset + 2)
        if (codec != CODEC_H264 && codec != CODEC_HEVC && codec != CODEC_JPEG) {
            return null
        }
        if (msgType == MSG_TYPE_STILL_JPEG && codec != CODEC_JPEG) return null
        if ((msgType == MSG_TYPE_CODEC_CONFIG || msgType == MSG_TYPE_VIDEO_FRAME) && codec == CODEC_JPEG) return null

        val flags = u8(raw, offset + 3)
        val streamEpoch = u16be(raw, offset + 4)
        val reserved = u16be(raw, offset + 6)
        val ptsUs = u64be(raw, offset + 8)
        val seq = u32be(raw, offset + 16)
        val payloadLen = u32be(raw, offset + 20)
        if (totalLen.toLong() != HEADER_SIZE.toLong() + payloadLen) return null

        val width = u16be(raw, offset + 24)
        val height = u16be(raw, offset + 26)
        val logicalW = u16be(raw, offset + 28)
        val logicalH = u16be(raw, offset + 30)
        val logicalX = i16be(raw, offset + 32)
        val logicalY = i16be(raw, offset + 34)

        return DesktopV2FrameHeader(
            ver = ver,
            msgType = msgType,
            codec = codec,
            flags = flags,
            streamEpoch = streamEpoch,
            reserved = reserved,
            ptsUs = ptsUs,
            seq = seq,
            payloadLen = payloadLen,
            width = width,
            height = height,
            logicalW = logicalW,
            logicalH = logicalH,
            logicalX = logicalX,
            logicalY = logicalY,
        )
    }

    /**
     * Parses a `msgType == 0x01` (`CodecConfig`) binary payload (`codecStr` + `avcC`/`hvcC` + raw `paramSets`).
     */
    fun parseCodecConfig(raw: ByteArray, offset: Int = HEADER_SIZE, length: Int = raw.size - offset): DesktopV2CodecConfig? {
        if (offset < 0 || length < 4 || offset + length > raw.size) return null
        val end = offset + length
        var pos = offset

        val codecStrLen = u8(raw, pos)
        pos += 1
        if (pos + codecStrLen > end) return null
        val codecStr = String(raw, pos, codecStrLen, Charsets.UTF_8)
        pos += codecStrLen

        if (pos + 2 > end) return null
        val descLen = u16be(raw, pos)
        pos += 2
        if (pos + descLen > end) return null
        val description = if (descLen > 0) raw.copyOfRange(pos, pos + descLen) else ByteArray(0)
        pos += descLen

        if (pos + 1 > end) return null
        val psCount = u8(raw, pos)
        pos += 1

        val paramSets = ArrayList<DesktopV2ParamSet>(psCount)
        for (i in 0 until psCount) {
            if (pos + 3 > end) return null
            val nalType = u8(raw, pos)
            val nalLen = u16be(raw, pos + 1)
            pos += 3
            if (nalLen == 0 || pos + nalLen > end) return null
            val nalData = raw.copyOfRange(pos, pos + nalLen)
            pos += nalLen
            paramSets.add(DesktopV2ParamSet(nalType = nalType, data = nalData))
        }

        if (pos != end) return null
        return DesktopV2CodecConfig(
            codecStr = codecStr,
            description = description,
            paramSets = paramSets,
        )
    }

    /**
     * Validates a 4-byte big-endian length-prefixed AVCC/HVCC access unit in O(N_nalus).
     * Returns NALU count (> 0) if valid, or -1 if malformed/empty.
     */
    fun validateLengthPrefixedNalus(buf: ByteArray, offset: Int = 0, length: Int = buf.size - offset): Int {
        if (offset < 0 || length <= 4 || offset + length > buf.size) return -1
        val end = offset + length
        var pos = offset
        var count = 0
        while (pos < end) {
            if (pos + 4 > end) return -1
            val nalLen = u32be(buf, pos)
            if (nalLen <= 0L || pos.toLong() + 4L + nalLen > end.toLong()) return -1
            pos += 4 + nalLen.toInt()
            count += 1
        }
        return if (count > 0 && pos == end) count else -1
    }

    /**
     * Converts a 4-byte big-endian length-prefixed AVCC/HVCC buffer to Annex-B (`0x00 0x00 0x00 0x01`)
     * **in-place** in O(N_nalus) with zero extra payload allocation.
     * Validates framing first so malformed buffers are never partially mutated.
     * Returns the number of NALUs converted, or -1 if malformed.
     */
    fun convertLengthPrefixedToAnnexBInPlace(
        buf: ByteArray,
        offset: Int = 0,
        length: Int = buf.size - offset,
    ): Int {
        val count = validateLengthPrefixedNalus(buf, offset, length)
        if (count <= 0) return -1
        val end = offset + length
        var pos = offset
        while (pos < end) {
            val nalLen = u32be(buf, pos).toInt()
            buf[pos] = 0x00
            buf[pos + 1] = 0x00
            buf[pos + 2] = 0x00
            buf[pos + 3] = 0x01
            pos += 4 + nalLen
        }
        return count
    }

    /**
     * Copies a 4-byte big-endian length-prefixed AVCC/HVCC access unit directly into a
     * `MediaCodec` input `ByteBuffer`, replacing each 4-byte length prefix with `0x00 0x00 0x00 0x01`
     * with zero intermediate payload allocation.
     * Returns total bytes written (`length`), or -1 if malformed or buffer capacity is insufficient.
     */
    fun writeLengthPrefixedAsAnnexB(
        src: ByteArray,
        offset: Int,
        length: Int,
        dst: ByteBuffer,
    ): Int {
        if (length <= 4 || dst.remaining() < length) return -1
        val count = validateLengthPrefixedNalus(src, offset, length)
        if (count <= 0) return -1
        val end = offset + length
        var pos = offset
        while (pos < end) {
            val nalLen = u32be(src, pos).toInt()
            dst.put(0x00.toByte())
            dst.put(0x00.toByte())
            dst.put(0x00.toByte())
            dst.put(0x01.toByte())
            dst.put(src, pos + 4, nalLen)
            pos += 4 + nalLen
        }
        return length
    }

    /**
     * Builds Android `MediaCodec` `csd-0` (and optional `csd-1` for H.264) byte arrays with
     * Annex-B 4-byte start codes from a parsed `CodecConfig`.
     */
    fun buildMediaCodecCsd(config: DesktopV2CodecConfig, isHevc: Boolean): Pair<ByteArray, ByteArray?>? {
        val startCode = byteArrayOf(0x00, 0x00, 0x00, 0x01)
        if (isHevc) {
            val vps = config.paramSets.filter { it.nalType == 32 }
            val sps = config.paramSets.filter { it.nalType == 33 }
            val pps = config.paramSets.filter { it.nalType == 34 }
            if (vps.isEmpty() || sps.isEmpty() || pps.isEmpty()) return null
            val ordered = vps + sps + pps
            val total = ordered.sumOf { 4 + it.data.size }
            val csd0 = ByteArray(total)
            var pos = 0
            for (ps in ordered) {
                System.arraycopy(startCode, 0, csd0, pos, 4)
                pos += 4
                System.arraycopy(ps.data, 0, csd0, pos, ps.data.size)
                pos += ps.data.size
            }
            return csd0 to null
        } else {
            val sps = config.paramSets.filter { it.nalType == 7 }
            val pps = config.paramSets.filter { it.nalType == 8 }
            if (sps.isEmpty() || pps.isEmpty()) return null
            val csd0 = ByteArray(sps.sumOf { 4 + it.data.size })
            var pos = 0
            for (ps in sps) {
                System.arraycopy(startCode, 0, csd0, pos, 4)
                pos += 4
                System.arraycopy(ps.data, 0, csd0, pos, ps.data.size)
                pos += ps.data.size
            }
            val csd1 = ByteArray(pps.sumOf { 4 + it.data.size })
            pos = 0
            for (ps in pps) {
                System.arraycopy(startCode, 0, csd1, pos, 4)
                pos += 4
                System.arraycopy(ps.data, 0, csd1, pos, ps.data.size)
                pos += ps.data.size
            }
            return csd0 to csd1
        }
    }

    /**
     * Builds the ordered transport fallback ladder matching docs/remote-desktop-v2.md §6.1.
     */
    fun buildFallbackLadder(
        supportsV2: Boolean,
        supportsV2Hevc: Boolean,
        supportsV1H264: Boolean,
        supportsV1Hevc: Boolean,
        isLocalTarget: Boolean,
        clientHwHevc: Boolean,
    ): List<DesktopTransportTier> {
        if (supportsV2) {
            if (!isLocalTarget) {
                return listOf(DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING)
            }
            val list = ArrayList<DesktopTransportTier>(4)
            if (supportsV2Hevc && clientHwHevc) {
                list.add(DesktopTransportTier.V2_HEVC)
            }
            list.add(DesktopTransportTier.V2_H264)
            list.add(DesktopTransportTier.V2_JPEG)
            list.add(DesktopTransportTier.DEGRADED_POLLING)
            return list
        }

        // Legacy v1 compatibility ladder
        if (!isLocalTarget || !supportsV1H264) {
            return listOf(DesktopTransportTier.DEGRADED_POLLING)
        }
        val list = ArrayList<DesktopTransportTier>(3)
        if (supportsV1Hevc && clientHwHevc) {
            list.add(DesktopTransportTier.V1_HEVC)
        }
        list.add(DesktopTransportTier.V1_H264)
        list.add(DesktopTransportTier.DEGRADED_POLLING)
        return list
    }

    private fun u8(buf: ByteArray, idx: Int): Int = buf[idx].toInt() and 0xFF

    private fun u16be(buf: ByteArray, idx: Int): Int =
        ((buf[idx].toInt() and 0xFF) shl 8) or (buf[idx + 1].toInt() and 0xFF)

    private fun i16be(buf: ByteArray, idx: Int): Int =
        (((buf[idx].toInt() and 0xFF) shl 8) or (buf[idx + 1].toInt() and 0xFF)).toShort().toInt()

    private fun u32be(buf: ByteArray, idx: Int): Long =
        ((buf[idx].toLong() and 0xFFL) shl 24) or
            ((buf[idx + 1].toLong() and 0xFFL) shl 16) or
            ((buf[idx + 2].toLong() and 0xFFL) shl 8) or
            (buf[idx + 3].toLong() and 0xFFL)

    private fun u64be(buf: ByteArray, idx: Int): Long =
        ((buf[idx].toLong() and 0xFFL) shl 56) or
            ((buf[idx + 1].toLong() and 0xFFL) shl 48) or
            ((buf[idx + 2].toLong() and 0xFFL) shl 40) or
            ((buf[idx + 3].toLong() and 0xFFL) shl 32) or
            ((buf[idx + 4].toLong() and 0xFFL) shl 24) or
            ((buf[idx + 5].toLong() and 0xFFL) shl 16) or
            ((buf[idx + 6].toLong() and 0xFFL) shl 8) or
            (buf[idx + 7].toLong() and 0xFFL)
}

data class DesktopV2FrameHeader(
    val ver: Int,
    val msgType: Int,
    val codec: Int,
    val flags: Int,
    val streamEpoch: Int,
    val reserved: Int,
    val ptsUs: Long,
    val seq: Long,
    val payloadLen: Long,
    val width: Int,
    val height: Int,
    val logicalW: Int,
    val logicalH: Int,
    val logicalX: Int,
    val logicalY: Int,
) {
    val isKey: Boolean get() = (flags and DesktopV2Protocol.FLAG_KEY) != 0
    val isConfigChanged: Boolean get() = (flags and DesktopV2Protocol.FLAG_CONFIG_CHANGED) != 0
    val isDiscontinuity: Boolean get() = (flags and DesktopV2Protocol.FLAG_DISCONTINUITY) != 0
    val isRemoteFallback: Boolean get() = (flags and DesktopV2Protocol.FLAG_REMOTE_FALLBACK) != 0
    val isIdleHeartbeat: Boolean get() = (flags and DesktopV2Protocol.FLAG_IDLE_HEARTBEAT) != 0
    val isHevc: Boolean get() = codec == DesktopV2Protocol.CODEC_HEVC

    fun toStreamMeta(preset: String = "", bitrateKbps: Int = 0): DesktopStreamMeta? {
        if (width <= 0 || height <= 0) return null
        val lw = if (logicalW > 0) logicalW.toDouble() else width.toDouble()
        val lh = if (logicalH > 0) logicalH.toDouble() else height.toDouble()
        return DesktopStreamMeta(
            imageWidth = width.toDouble(),
            imageHeight = height.toDouble(),
            logicalX = logicalX.toDouble(),
            logicalY = logicalY.toDouble(),
            logicalWidth = lw,
            logicalHeight = lh,
            preset = preset,
            bitrateKbps = bitrateKbps,
        )
    }
}

data class DesktopV2ParamSet(
    val nalType: Int,
    val data: ByteArray,
) {
    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is DesktopV2ParamSet) return false
        return nalType == other.nalType && data.contentEquals(other.data)
    }

    override fun hashCode(): Int = 31 * nalType + data.contentHashCode()
}

data class DesktopV2CodecConfig(
    val codecStr: String,
    val description: ByteArray,
    val paramSets: List<DesktopV2ParamSet>,
) {
    val vps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 32 }?.data
    val sps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 7 || it.nalType == 33 }?.data
    val pps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 8 || it.nalType == 34 }?.data

    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is DesktopV2CodecConfig) return false
        return codecStr == other.codecStr &&
            description.contentEquals(other.description) &&
            paramSets == other.paramSets
    }

    override fun hashCode(): Int {
        var r = codecStr.hashCode()
        r = 31 * r + description.contentHashCode()
        r = 31 * r + paramSets.hashCode()
        return r
    }
}

enum class DesktopSessionState(val wireName: String) {
    Disconnected("disconnected"),
    Connecting("connecting"),
    WaitingFirstFrame("waiting_first_frame"),
    Streaming("streaming"),
    Reconnecting("reconnecting"),
    DegradedPolling("degraded_polling"),
    Paused("paused"),
    BlockedPermission("blocked_permission"),
    Error("error"),
}

enum class DesktopTransportTier(
    val wireName: String,
    val codecParam: String,
    val isV2: Boolean,
    val displayCodec: String,
) {
    V2_HEVC("v2-hevc", "hevc", true, "HEVC"),
    V2_H264("v2-h264", "h264", true, "H.264"),
    V2_JPEG("v2-jpeg", "jpeg", true, "JPEG"),
    V1_HEVC("v1-hevc", "hevc", false, "HEVC"),
    V1_H264("v1-h264", "h264", false, "H.264"),
    DEGRADED_POLLING("degraded_polling", "frame", false, "JPEG"),
}

data class DesktopSessionSnapshot(
    val state: DesktopSessionState,
    val tier: DesktopTransportTier,
    val attemptId: Long,
    val errorCode: String,
    val errorMessage: String,
    val reconnectDelayMs: Long,
    val backoffIndex: Int,
    val reconnectAttemptInTier: Int,
    val totalReconnectAttempts: Int,
    val hasRenderedFrame: Boolean,
)

/**
 * Deterministic 9-state Remote Desktop session FSM matching docs/remote-desktop-v2.md §6.1.
 * Uses a monotonic `attemptId` and single-fire failure latch per attempt so stale or duplicate
 * callbacks can never skip fallback tiers or cause infinite spinners.
 */
class DesktopSessionFsm(
    initialTiers: List<DesktopTransportTier> = listOf(
        DesktopTransportTier.V2_HEVC,
        DesktopTransportTier.V2_H264,
        DesktopTransportTier.V2_JPEG,
        DesktopTransportTier.DEGRADED_POLLING,
    ),
    private val jitterProvider: () -> Double = { Math.random() * 2.0 - 1.0 },
) {
    private var tiers: List<DesktopTransportTier> = initialTiers.ifEmpty { listOf(DesktopTransportTier.DEGRADED_POLLING) }
    private var tierIndex: Int = 0
    private var state: DesktopSessionState = DesktopSessionState.Disconnected
    private var attemptId: Long = 0L
    private var latchedFailureAttemptId: Long = -1L
    private var errorCode: String = ""
    private var errorMessage: String = ""
    private var reconnectDelayMs: Long = 0L
    private var backoffIndex: Int = 0
    private var reconnectAttemptInTier: Int = 0
    private var totalReconnectAttempts: Int = 0
    private var streamingSinceMs: Long = 0L
    private var consecPollingErrors: Int = 0
    private var consecStreamingDecodeFails: Int = 0
    private var hasRenderedFrame: Boolean = false

    val currentTier: DesktopTransportTier get() = tiers[tierIndex.coerceIn(0, tiers.lastIndex)]
    val currentState: DesktopSessionState get() = state
    val currentAttemptId: Long get() = attemptId

    fun snapshot(): DesktopSessionSnapshot = DesktopSessionSnapshot(
        state = state,
        tier = currentTier,
        attemptId = attemptId,
        errorCode = errorCode,
        errorMessage = errorMessage,
        reconnectDelayMs = reconnectDelayMs,
        backoffIndex = backoffIndex,
        reconnectAttemptInTier = reconnectAttemptInTier,
        totalReconnectAttempts = totalReconnectAttempts,
        hasRenderedFrame = hasRenderedFrame,
    )

    fun resetLadder(nextTiers: List<DesktopTransportTier>, nowMs: Long = 0L): DesktopSessionSnapshot {
        tiers = nextTiers.ifEmpty { listOf(DesktopTransportTier.DEGRADED_POLLING) }
        return open(nowMs)
    }

    fun open(nowMs: Long = 0L): DesktopSessionSnapshot {
        tierIndex = 0
        attemptId += 1L
        latchedFailureAttemptId = -1L
        errorCode = ""
        errorMessage = ""
        reconnectDelayMs = 0L
        backoffIndex = 0
        reconnectAttemptInTier = 0
        totalReconnectAttempts = 0
        streamingSinceMs = 0L
        consecPollingErrors = 0
        consecStreamingDecodeFails = 0
        hasRenderedFrame = false
        state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) {
            DesktopSessionState.DegradedPolling
        } else {
            DesktopSessionState.Connecting
        }
        return snapshot()
    }

    fun disconnect(): DesktopSessionSnapshot {
        attemptId += 1L
        latchedFailureAttemptId = -1L
        state = DesktopSessionState.Disconnected
        errorCode = ""
        errorMessage = ""
        reconnectDelayMs = 0L
        streamingSinceMs = 0L
        consecPollingErrors = 0
        consecStreamingDecodeFails = 0
        return snapshot()
    }

    fun pause(): DesktopSessionSnapshot {
        if (state == DesktopSessionState.Disconnected || state == DesktopSessionState.Paused) {
            return snapshot()
        }
        attemptId += 1L
        latchedFailureAttemptId = -1L
        reconnectDelayMs = 0L
        streamingSinceMs = 0L
        state = DesktopSessionState.Paused
        return snapshot()
    }

    fun resume(nowMs: Long = 0L): DesktopSessionSnapshot {
        if (state != DesktopSessionState.Paused && state != DesktopSessionState.Disconnected) {
            return snapshot()
        }
        attemptId += 1L
        latchedFailureAttemptId = -1L
        errorCode = ""
        errorMessage = ""
        reconnectDelayMs = 0L
        consecPollingErrors = 0
        consecStreamingDecodeFails = 0
        state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) {
            DesktopSessionState.DegradedPolling
        } else {
            DesktopSessionState.Connecting
        }
        return snapshot()
    }

    fun manualRetry(nowMs: Long = 0L): DesktopSessionSnapshot = open(nowMs)

    fun switchToCompatMode(nowMs: Long = 0L): DesktopSessionSnapshot {
        val idx = tiers.indexOf(DesktopTransportTier.DEGRADED_POLLING)
        if (idx >= 0) {
            tierIndex = idx
        } else {
            tiers = tiers + DesktopTransportTier.DEGRADED_POLLING
            tierIndex = tiers.lastIndex
        }
        attemptId += 1L
        latchedFailureAttemptId = -1L
        errorCode = ""
        errorMessage = ""
        reconnectDelayMs = 0L
        consecPollingErrors = 0
        consecStreamingDecodeFails = 0
        state = DesktopSessionState.DegradedPolling
        return snapshot()
    }

    fun onWsOpen(eventAttemptId: Long): DesktopSessionSnapshot {
        if (eventAttemptId != attemptId) return snapshot()
        if (state == DesktopSessionState.Connecting) {
            state = DesktopSessionState.WaitingFirstFrame
        }
        return snapshot()
    }

    fun onFrameRendered(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot {
        if (state == DesktopSessionState.DegradedPolling) {
            hasRenderedFrame = true
            consecPollingErrors = 0
            errorCode = ""
            errorMessage = ""
            return snapshot()
        }
        if (eventAttemptId != attemptId) return snapshot()
        when (state) {
            DesktopSessionState.Connecting,
            DesktopSessionState.WaitingFirstFrame,
            DesktopSessionState.Reconnecting,
            -> {
                state = DesktopSessionState.Streaming
                hasRenderedFrame = true
                reconnectAttemptInTier = 0
                reconnectDelayMs = 0L
                consecStreamingDecodeFails = 0
                errorCode = ""
                errorMessage = ""
                streamingSinceMs = nowMs
            }
            DesktopSessionState.Streaming -> {
                consecStreamingDecodeFails = 0
                maybeResetBackoffOnStableStream(nowMs)
            }
            else -> Unit
        }
        return snapshot()
    }

    fun onTickStreamingStable(nowMs: Long): DesktopSessionSnapshot {
        if (state == DesktopSessionState.Streaming) {
            maybeResetBackoffOnStableStream(nowMs)
        }
        return snapshot()
    }

    fun onPermissionDenied(
        eventAttemptId: Long = attemptId,
        code: String = DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED,
        message: String = "",
    ): DesktopSessionSnapshot {
        if (eventAttemptId >= 0L && eventAttemptId != attemptId) return snapshot()
        if (state == DesktopSessionState.Disconnected) return snapshot()
        latchedFailureAttemptId = attemptId
        attemptId += 1L
        reconnectDelayMs = 0L
        streamingSinceMs = 0L
        state = DesktopSessionState.BlockedPermission
        errorCode = code.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED }
        errorMessage = message
        return snapshot()
    }

    fun onConnectTimeout(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot =
        onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "connect timeout", nowMs)

    fun onFirstFrameTimeout(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot =
        onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "first frame timeout", nowMs)

    fun onPreFirstFrameFailure(
        eventAttemptId: Long,
        code: String,
        message: String,
        nowMs: Long,
    ): DesktopSessionSnapshot {
        if (eventAttemptId != attemptId || latchedFailureAttemptId == eventAttemptId) return snapshot()
        if (state == DesktopSessionState.Disconnected || state == DesktopSessionState.Paused) return snapshot()
        latchedFailureAttemptId = eventAttemptId

        if (code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED) {
            return enterBlockedPermission(code, message)
        }
        if (DesktopV2Protocol.isTerminalSessionError(code)) {
            return enterError(code, message)
        }
        if (state == DesktopSessionState.Reconnecting) {
            return handleReconnectFailure(code, message)
        }
        return stepDownOrError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message)
    }

    fun onStreamingDrop(
        eventAttemptId: Long,
        code: String,
        message: String,
        nowMs: Long,
    ): DesktopSessionSnapshot {
        if (eventAttemptId != attemptId || latchedFailureAttemptId == eventAttemptId) return snapshot()
        if (state != DesktopSessionState.Streaming) {
            return onPreFirstFrameFailure(eventAttemptId, code, message, nowMs)
        }
        latchedFailureAttemptId = eventAttemptId

        if (code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED) {
            return enterBlockedPermission(code, message)
        }
        if (DesktopV2Protocol.isTerminalSessionError(code)) {
            return enterError(code, message)
        }

        maybeResetBackoffOnStableStream(nowMs)
        streamingSinceMs = 0L
        consecStreamingDecodeFails = 0
        reconnectAttemptInTier = 0
        val delayMs = DesktopV2Protocol.computeReconnectDelayMs(backoffIndex, jitterProvider())
        backoffIndex = (backoffIndex + 1).coerceAtMost(DesktopV2Protocol.RECONNECT_BACKOFF_MS.lastIndex)
        attemptId += 1L
        reconnectDelayMs = delayMs
        errorCode = code
        errorMessage = message
        state = DesktopSessionState.Reconnecting
        return snapshot()
    }

    fun onDecodeError(eventAttemptId: Long, message: String, nowMs: Long): DesktopSessionSnapshot {
        if (eventAttemptId != attemptId) return snapshot()
        return when (state) {
            DesktopSessionState.Connecting,
            DesktopSessionState.WaitingFirstFrame,
            -> onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs)
            DesktopSessionState.Reconnecting ->
                onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs)
            DesktopSessionState.Streaming -> {
                consecStreamingDecodeFails += 1
                if (consecStreamingDecodeFails >= DesktopV2Protocol.MAX_CONSEC_DECODE_FAILS_STREAMING) {
                    onStreamingDrop(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs)
                } else {
                    snapshot()
                }
            }
            else -> snapshot()
        }
    }

    fun onPollingError(code: String, message: String): DesktopSessionSnapshot {
        if (state != DesktopSessionState.DegradedPolling) return snapshot()
        if (code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED) {
            return enterBlockedPermission(code, message)
        }
        if (DesktopV2Protocol.isTerminalSessionError(code)) {
            return enterError(code, message)
        }
        consecPollingErrors += 1
        if (consecPollingErrors >= DesktopV2Protocol.FRAME_POLL_MAX_CONSEC_ERRORS) {
            return enterError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message)
        }
        return snapshot()
    }

    private fun maybeResetBackoffOnStableStream(nowMs: Long) {
        if (streamingSinceMs > 0L && nowMs >= streamingSinceMs &&
            nowMs - streamingSinceMs >= DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS
        ) {
            backoffIndex = 0
            totalReconnectAttempts = 0
        }
    }

    private fun handleReconnectFailure(code: String, message: String): DesktopSessionSnapshot {
        reconnectAttemptInTier += 1
        totalReconnectAttempts += 1
        if (totalReconnectAttempts >= DesktopV2Protocol.MAX_TOTAL_RECONNECTS) {
            return enterError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message)
        }
        if (reconnectAttemptInTier >= DesktopV2Protocol.MAX_RECONNECTS_BEFORE_STEP_DOWN && tierIndex + 1 < tiers.size) {
            tierIndex += 1
            reconnectAttemptInTier = 0
            reconnectDelayMs = 0L
            attemptId += 1L
            errorCode = code
            errorMessage = message
            state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) {
                DesktopSessionState.DegradedPolling
            } else {
                DesktopSessionState.Connecting
            }
            return snapshot()
        }
        val delayMs = DesktopV2Protocol.computeReconnectDelayMs(backoffIndex, jitterProvider())
        backoffIndex = (backoffIndex + 1).coerceAtMost(DesktopV2Protocol.RECONNECT_BACKOFF_MS.lastIndex)
        attemptId += 1L
        reconnectDelayMs = delayMs
        errorCode = code
        errorMessage = message
        state = DesktopSessionState.Reconnecting
        return snapshot()
    }

    private fun stepDownOrError(code: String, message: String): DesktopSessionSnapshot {
        if (tierIndex + 1 < tiers.size) {
            tierIndex += 1
            attemptId += 1L
            reconnectAttemptInTier = 0
            reconnectDelayMs = 0L
            consecPollingErrors = 0
            consecStreamingDecodeFails = 0
            errorCode = ""
            errorMessage = ""
            state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) {
                DesktopSessionState.DegradedPolling
            } else {
                DesktopSessionState.Connecting
            }
            return snapshot()
        }
        return enterError(code, message)
    }

    private fun enterBlockedPermission(code: String, message: String): DesktopSessionSnapshot {
        attemptId += 1L
        reconnectDelayMs = 0L
        streamingSinceMs = 0L
        state = DesktopSessionState.BlockedPermission
        errorCode = code
        errorMessage = message
        return snapshot()
    }

    private fun enterError(code: String, message: String): DesktopSessionSnapshot {
        attemptId += 1L
        reconnectDelayMs = 0L
        streamingSinceMs = 0L
        state = DesktopSessionState.Error
        errorCode = code
        errorMessage = message
        return snapshot()
    }
}
