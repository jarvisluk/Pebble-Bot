package ai.pebble.android.ui.desktop
import androidx.compose.runtime.Immutable
import java.nio.ByteBuffer
object DesktopV2Protocol {
    const val VERSION: Int = DesktopV2WireCore.VERSION
    const val HEADER_SIZE: Int = DesktopV2WireCore.HEADER_SIZE
    const val MSG_TYPE_CODEC_CONFIG: Int = DesktopV2WireCore.MSG_TYPE_CODEC_CONFIG
    const val MSG_TYPE_VIDEO_FRAME: Int = DesktopV2WireCore.MSG_TYPE_VIDEO_FRAME
    const val MSG_TYPE_STILL_JPEG: Int = DesktopV2WireCore.MSG_TYPE_STILL_JPEG
    const val CODEC_H264: Int = DesktopV2WireCore.CODEC_H264
    const val CODEC_HEVC: Int = DesktopV2WireCore.CODEC_HEVC
    const val CODEC_JPEG: Int = DesktopV2WireCore.CODEC_JPEG
    const val FLAG_KEY: Int = DesktopV2WireCore.FLAG_KEY
    const val FLAG_CONFIG_CHANGED: Int = DesktopV2WireCore.FLAG_CONFIG_CHANGED
    const val FLAG_DISCONTINUITY: Int = DesktopV2WireCore.FLAG_DISCONTINUITY
    const val FLAG_REMOTE_FALLBACK: Int = DesktopV2WireCore.FLAG_REMOTE_FALLBACK
    const val FLAG_IDLE_HEARTBEAT: Int = DesktopV2WireCore.FLAG_IDLE_HEARTBEAT
    const val WS_CONNECT_TIMEOUT_MS: Long = 5_000L; const val FIRST_FRAME_WATCHDOG_MS: Long = 4_000L; const val PING_INTERVAL_MS: Long = 5_000L; const val PONG_TIMEOUT_MS: Long = 15_000L; val RECONNECT_BACKOFF_MS: LongArray = longArrayOf(500L, 1_000L, 2_000L, 4_000L, 8_000L); const val RECONNECT_JITTER_FRACTION: Double = 0.20; const val STREAMING_RESET_BACKOFF_MS: Long = 10_000L; const val FRAME_POLL_TIMEOUT_MS: Long = 10_000L; const val FRAME_POLL_MAX_CONSEC_ERRORS: Int = 2
    const val MAX_RECONNECTS_BEFORE_STEP_DOWN: Int = 3; const val MAX_TOTAL_RECONNECTS: Int = 5; const val MAX_CONSEC_DECODE_FAILS_STREAMING: Int = 3
    const val ERR_SCREEN_RECORDING_DENIED = DesktopV2WireCore.ERR_SCREEN_RECORDING_DENIED
    const val ERR_ACCESSIBILITY_DENIED = DesktopV2WireCore.ERR_ACCESSIBILITY_DENIED
    const val ERR_CAPTURE_STALLED = DesktopV2WireCore.ERR_CAPTURE_STALLED
    const val ERR_CAPTURE_INTERRUPTED = DesktopV2WireCore.ERR_CAPTURE_INTERRUPTED
    const val ERR_STREAM_TIMEOUT = DesktopV2WireCore.ERR_STREAM_TIMEOUT
    const val ERR_DECODER_FAILED = DesktopV2WireCore.ERR_DECODER_FAILED
    const val ERR_TARGET_OFFLINE = DesktopV2WireCore.ERR_TARGET_OFFLINE
    const val ERR_INPUT_DISABLED = DesktopV2WireCore.ERR_INPUT_DISABLED
    const val ERR_INPUT_OVERLOADED = DesktopV2WireCore.ERR_INPUT_OVERLOADED
    const val ERR_TOO_MANY_VIEWERS = DesktopV2WireCore.ERR_TOO_MANY_VIEWERS
    const val ERR_UNSUPPORTED_SLOT = DesktopV2WireCore.ERR_UNSUPPORTED_SLOT
    const val ERR_PEER_VIEW_DISABLED = DesktopV2WireCore.ERR_PEER_VIEW_DISABLED
    const val ERR_PEER_CONTROL_DISABLED = DesktopV2WireCore.ERR_PEER_CONTROL_DISABLED
    const val ERR_SELF_CONTROL_BLOCKED = DesktopV2WireCore.ERR_SELF_CONTROL_BLOCKED
    const val ERR_CONTROL_HELD = DesktopV2WireCore.ERR_CONTROL_HELD
    const val ERR_AUDIO_UNAVAILABLE = DesktopV2WireCore.ERR_AUDIO_UNAVAILABLE
    const val ERR_DISPLAY_ASLEEP = DesktopV2WireCore.ERR_DISPLAY_ASLEEP
    const val ERR_SCREEN_LOCKED = DesktopV2WireCore.ERR_SCREEN_LOCKED
    const val ERR_PERMISSION_DENIED = DesktopV2WireCore.ERR_PERMISSION_DENIED
    const val ERR_NO_DISPLAY = "no_display"
    const val ERR_FFMPEG_MISSING = "ffmpeg_missing"
    fun errorI18nKey(code: String): String? = when (code.trim().lowercase()) {
        ERR_FFMPEG_MISSING -> "deskFFmpegMissing"
        ERR_PERMISSION_DENIED -> "deskPermissionDenied"
        ERR_NO_DISPLAY -> "deskNoDisplay"
        else -> DesktopV2WireCore.errorI18nKey(code)
    }
    fun isTerminalSessionError(code: String): Boolean {
        val clean = code.trim().lowercase()
        if (clean == ERR_SCREEN_LOCKED || clean == ERR_DISPLAY_ASLEEP || clean == ERR_NO_DISPLAY) return true
        return DesktopV2WireCore.isTerminalSessionError(code)
    }
    fun codecLabel(codec: Int): String = DesktopV2WireCore.codecLabel(codec)
    fun resolveErrorMessage(code: String, rawError: String, translate: (String) -> String, ownerClientName: String = "", translateWithVars: ((String, Map<String, Any>) -> String)? = null): String { val normalized = code.trim().lowercase(); if (normalized == ERR_CONTROL_HELD) { val cleanOwner = ownerClientName.trim(); if (cleanOwner.isNotEmpty() && translateWithVars != null) { return translateWithVars("deskControlHeldBy", mapOf("name" to cleanOwner)) }; return translate("deskControlHeld") }; val key = errorI18nKey(code); if (key != null) return translate(key); return rawError.trim().ifEmpty { translate("connFailed") } }; fun computeReconnectDelayMs(backoffIndex: Int, jitterUnit: Double = (Math.random() * 2.0 - 1.0)): Long { val idx = backoffIndex.coerceIn(0, RECONNECT_BACKOFF_MS.lastIndex); val base = RECONNECT_BACKOFF_MS[idx]; val clampedJitter = jitterUnit.coerceIn(-1.0, 1.0); val factor = 1.0 + clampedJitter * RECONNECT_JITTER_FRACTION; return (base * factor).toLong().coerceAtLeast(100L) }
    fun parseHeader(raw: ByteArray, offset: Int = 0, totalLen: Int = raw.size - offset): DesktopV2FrameHeader? {
        val h = DesktopV2WireCore.parseHeader(raw, offset, totalLen, requirePositiveDimensions = false) ?: return null
        return DesktopV2FrameHeader(ver = h.version, msgType = h.msgType, codec = h.codec, flags = h.flags, streamEpoch = h.streamEpoch, reserved = h.reserved, ptsUs = h.ptsUs, seq = h.seq, payloadLen = h.payloadLen, width = h.width, height = h.height, logicalW = h.logicalW, logicalH = h.logicalH, logicalX = h.logicalX, logicalY = h.logicalY)
    }
    fun parseHeader(src: ByteBuffer, offset: Int = src.position(), totalLen: Int = src.remaining()): DesktopV2FrameHeader? {
        val h = DesktopV2WireCore.parseHeader(src, offset, totalLen, requirePositiveDimensions = false) ?: return null
        return DesktopV2FrameHeader(ver = h.version, msgType = h.msgType, codec = h.codec, flags = h.flags, streamEpoch = h.streamEpoch, reserved = h.reserved, ptsUs = h.ptsUs, seq = h.seq, payloadLen = h.payloadLen, width = h.width, height = h.height, logicalW = h.logicalW, logicalH = h.logicalH, logicalX = h.logicalX, logicalY = h.logicalY)
    }
    fun parseCodecConfig(raw: ByteArray, offset: Int = HEADER_SIZE, length: Int = raw.size - offset): DesktopV2CodecConfig? = DesktopV2WireCore.parseCodecConfig(raw, offset, length)
    fun parseCodecConfig(src: ByteBuffer, offset: Int = src.position() + HEADER_SIZE, length: Int = src.limit() - offset): DesktopV2CodecConfig? = DesktopV2WireCore.parseCodecConfig(src, offset, length)
    fun validateLengthPrefixedNalus(buf: ByteArray, offset: Int = 0, length: Int = buf.size - offset): Int = DesktopV2WireCore.validateLengthPrefixedNalus(buf, offset, length)
    fun convertLengthPrefixedToAnnexBInPlace(buf: ByteArray, offset: Int = 0, length: Int = buf.size - offset): Int = DesktopV2WireCore.convertLengthPrefixedToAnnexBInPlace(buf, offset, length)
    fun writeLengthPrefixedAsAnnexB(src: ByteArray, offset: Int, length: Int, dst: ByteBuffer): Int = DesktopV2WireCore.writeLengthPrefixedAsAnnexB(src, offset, length, dst)
    fun writeLengthPrefixedAsAnnexB(src: ByteBuffer, offset: Int, length: Int, dst: ByteBuffer): Int = DesktopV2WireCore.writeLengthPrefixedAsAnnexB(src, offset, length, dst)
    fun buildMediaCodecCsd(config: DesktopV2CodecConfig, isHevc: Boolean): Pair<ByteArray, ByteArray?>? = DesktopV2WireCore.buildMediaCodecCsd(config, isHevc)
    fun isNodeDesktopTarget(target: String): Boolean = target.trim().startsWith("node:", ignoreCase = true)
    fun buildFallbackLadder(supportsV2: Boolean, supportsV2Hevc: Boolean, supportsV1H264: Boolean, supportsV1Hevc: Boolean, isLocalTarget: Boolean, clientHwHevc: Boolean, supportsV2RemoteVideo: Boolean = false): List<DesktopTransportTier> { if (supportsV2) { if (!isLocalTarget && !supportsV2RemoteVideo) { return listOf(DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING) }; val list = ArrayList<DesktopTransportTier>(4); if (supportsV2Hevc && clientHwHevc) { list.add(DesktopTransportTier.V2_HEVC) }; list.add(DesktopTransportTier.V2_H264); list.add(DesktopTransportTier.V2_JPEG); list.add(DesktopTransportTier.DEGRADED_POLLING); return list }; if (!isLocalTarget || !supportsV1H264) { return listOf(DesktopTransportTier.DEGRADED_POLLING) }; val list = ArrayList<DesktopTransportTier>(3); if (supportsV1Hevc && clientHwHevc) { list.add(DesktopTransportTier.V1_HEVC) }; list.add(DesktopTransportTier.V1_H264); list.add(DesktopTransportTier.DEGRADED_POLLING); return list }
}
@Immutable data class DesktopV2FrameHeader(val ver: Int, val msgType: Int, val codec: Int, val flags: Int, val streamEpoch: Int, val reserved: Int, val ptsUs: Long, val seq: Long, val payloadLen: Long, val width: Int, val height: Int, val logicalW: Int, val logicalH: Int, val logicalX: Int, val logicalY: Int) {
    val isKey: Boolean get() = (flags and DesktopV2Protocol.FLAG_KEY) != 0; val isConfigChanged: Boolean get() = (flags and DesktopV2Protocol.FLAG_CONFIG_CHANGED) != 0; val isDiscontinuity: Boolean get() = (flags and DesktopV2Protocol.FLAG_DISCONTINUITY) != 0; val isRemoteFallback: Boolean get() = (flags and DesktopV2Protocol.FLAG_REMOTE_FALLBACK) != 0; val isIdleHeartbeat: Boolean get() = (flags and DesktopV2Protocol.FLAG_IDLE_HEARTBEAT) != 0; val isHevc: Boolean get() = codec == DesktopV2Protocol.CODEC_HEVC; fun toStreamMeta(preset: String = "", bitrateKbps: Int = 0): DesktopStreamMeta? { if (width <= 0 || height <= 0) return null; val lw = if (logicalW > 0) logicalW.toDouble() else width.toDouble(); val lh = if (logicalH > 0) logicalH.toDouble() else height.toDouble(); return DesktopStreamMeta(imageWidth = width.toDouble(), imageHeight = height.toDouble(), logicalX = logicalX.toDouble(), logicalY = logicalY.toDouble(), logicalWidth = lw, logicalHeight = lh, preset = preset, bitrateKbps = bitrateKbps) }
}
typealias DesktopV2ParamSet = DesktopV2WireCore.ParamSet
typealias DesktopV2CodecConfig = DesktopV2WireCore.CodecConfig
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
enum class DesktopTransportTier(val wireName: String, val codecParam: String, val isV2: Boolean, val displayCodec: String) {
    V2_HEVC("v2-hevc", "hevc", true, "HEVC"),
    V2_H264("v2-h264", "h264", true, "H.264"),
    V2_JPEG("v2-jpeg", "jpeg", true, "JPEG"),
    V1_HEVC("v1-hevc", "hevc", false, "HEVC"),
    V1_H264("v1-h264", "h264", false, "H.264"),
    DEGRADED_POLLING("degraded_polling", "frame", false, "JPEG"),
}
@Immutable data class DesktopSessionSnapshot(val state: DesktopSessionState, val tier: DesktopTransportTier, val attemptId: Long, val errorCode: String, val errorMessage: String, val reconnectDelayMs: Long, val backoffIndex: Int, val reconnectAttemptInTier: Int, val totalReconnectAttempts: Int, val hasRenderedFrame: Boolean)
class DesktopSessionFsm(initialTiers: List<DesktopTransportTier> = listOf( DesktopTransportTier.V2_HEVC, DesktopTransportTier.V2_H264, DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING ), private val jitterProvider: () -> Double = { Math.random() * 2.0 - 1.0 }) {
    private var tiers: List<DesktopTransportTier> = initialTiers.ifEmpty { listOf(DesktopTransportTier.DEGRADED_POLLING) }; private var tierIndex: Int = 0; private var state: DesktopSessionState = DesktopSessionState.Disconnected; private var attemptId: Long = 0L; private var latchedFailureAttemptId: Long = -1L; private var errorCode: String = ""; private var errorMessage: String = ""; private var reconnectDelayMs: Long = 0L; private var backoffIndex: Int = 0; private var reconnectAttemptInTier: Int = 0; private var totalReconnectAttempts: Int = 0; private var streamingSinceMs: Long = 0L; private var consecPollingErrors: Int = 0; private var consecStreamingDecodeFails: Int = 0; private var hasRenderedFrame: Boolean = false; val currentTier: DesktopTransportTier get() = tiers[tierIndex.coerceIn(0, tiers.lastIndex)]; val currentState: DesktopSessionState get() = state; val currentAttemptId: Long get() = attemptId
    fun snapshot(): DesktopSessionSnapshot = DesktopSessionSnapshot(state = state, tier = currentTier, attemptId = attemptId, errorCode = errorCode, errorMessage = errorMessage, reconnectDelayMs = reconnectDelayMs, backoffIndex = backoffIndex, reconnectAttemptInTier = reconnectAttemptInTier, totalReconnectAttempts = totalReconnectAttempts, hasRenderedFrame = hasRenderedFrame)
    fun resetLadder(nextTiers: List<DesktopTransportTier>, nowMs: Long = 0L): DesktopSessionSnapshot { tiers = nextTiers.ifEmpty { listOf(DesktopTransportTier.DEGRADED_POLLING) }; return open(nowMs) }
    fun open(nowMs: Long = 0L): DesktopSessionSnapshot { tierIndex = 0; attemptId += 1L; latchedFailureAttemptId = -1L; errorCode = ""; errorMessage = ""; reconnectDelayMs = 0L; backoffIndex = 0; reconnectAttemptInTier = 0; totalReconnectAttempts = 0; streamingSinceMs = 0L; consecPollingErrors = 0; consecStreamingDecodeFails = 0; hasRenderedFrame = false; state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) { DesktopSessionState.DegradedPolling } else { DesktopSessionState.Connecting }; return snapshot() }; fun disconnect(): DesktopSessionSnapshot { attemptId += 1L; latchedFailureAttemptId = -1L; state = DesktopSessionState.Disconnected; errorCode = ""; errorMessage = ""; reconnectDelayMs = 0L; streamingSinceMs = 0L; consecPollingErrors = 0; consecStreamingDecodeFails = 0; return snapshot() }
    fun pause(): DesktopSessionSnapshot { if (state == DesktopSessionState.Disconnected || state == DesktopSessionState.Paused) { return snapshot() }; attemptId += 1L; latchedFailureAttemptId = -1L; reconnectDelayMs = 0L; streamingSinceMs = 0L; state = DesktopSessionState.Paused; return snapshot() }; fun resume(nowMs: Long = 0L): DesktopSessionSnapshot { if (state != DesktopSessionState.Paused && state != DesktopSessionState.Disconnected) { return snapshot() }; attemptId += 1L; latchedFailureAttemptId = -1L; errorCode = ""; errorMessage = ""; reconnectDelayMs = 0L; consecPollingErrors = 0; consecStreamingDecodeFails = 0; state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) { DesktopSessionState.DegradedPolling } else { DesktopSessionState.Connecting }; return snapshot() }
    fun manualRetry(nowMs: Long = 0L): DesktopSessionSnapshot = open(nowMs)
    fun switchToCompatMode(nowMs: Long = 0L): DesktopSessionSnapshot { val idx = tiers.indexOf(DesktopTransportTier.DEGRADED_POLLING); if (idx >= 0) { tierIndex = idx } else { tiers = tiers + DesktopTransportTier.DEGRADED_POLLING; tierIndex = tiers.lastIndex }; attemptId += 1L; latchedFailureAttemptId = -1L; errorCode = ""; errorMessage = ""; reconnectDelayMs = 0L; consecPollingErrors = 0; consecStreamingDecodeFails = 0; state = DesktopSessionState.DegradedPolling; return snapshot() }; fun onWsOpen(eventAttemptId: Long): DesktopSessionSnapshot { if (eventAttemptId != attemptId) return snapshot(); if (state == DesktopSessionState.Connecting) { state = DesktopSessionState.WaitingFirstFrame }; return snapshot() }
    fun onFrameRendered(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot {
        if (state == DesktopSessionState.DegradedPolling) { hasRenderedFrame = true; consecPollingErrors = 0; errorCode = ""; errorMessage = ""; return snapshot() }; if (eventAttemptId != attemptId) return snapshot()
        when (state) {
            DesktopSessionState.Connecting,
            DesktopSessionState.WaitingFirstFrame,
            DesktopSessionState.Reconnecting,
            -> { state = DesktopSessionState.Streaming; hasRenderedFrame = true; reconnectAttemptInTier = 0; reconnectDelayMs = 0L; consecStreamingDecodeFails = 0; errorCode = ""; errorMessage = ""; streamingSinceMs = nowMs }
            DesktopSessionState.Streaming -> { consecStreamingDecodeFails = 0; maybeResetBackoffOnStableStream(nowMs) } else -> Unit
        }
        return snapshot()
    }
    fun onTickStreamingStable(nowMs: Long): DesktopSessionSnapshot { if (state == DesktopSessionState.Streaming) { maybeResetBackoffOnStableStream(nowMs) }; return snapshot() }; fun onPermissionDenied(eventAttemptId: Long = attemptId, code: String = DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED, message: String = ""): DesktopSessionSnapshot { if (eventAttemptId >= 0L && eventAttemptId != attemptId) return snapshot(); if (state == DesktopSessionState.Disconnected) return snapshot(); latchedFailureAttemptId = attemptId; attemptId += 1L; reconnectDelayMs = 0L; streamingSinceMs = 0L; state = DesktopSessionState.BlockedPermission; errorCode = code.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED }; errorMessage = message; return snapshot() }
    fun onConnectTimeout(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot = onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "connect timeout", nowMs)
    fun onFirstFrameTimeout(eventAttemptId: Long, nowMs: Long): DesktopSessionSnapshot = onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "first frame timeout", nowMs)
    fun onPreFirstFrameFailure(eventAttemptId: Long, code: String, message: String, nowMs: Long): DesktopSessionSnapshot { if (eventAttemptId != attemptId || latchedFailureAttemptId == eventAttemptId) return snapshot(); if (state == DesktopSessionState.Disconnected || state == DesktopSessionState.Paused) return snapshot(); latchedFailureAttemptId = eventAttemptId; if (DesktopV2WireCore.isPermissionDeniedError(code, message)) { return enterBlockedPermission(code.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED }, message) }; if (DesktopV2Protocol.isTerminalSessionError(code)) { return enterError(code, message) }; if (state == DesktopSessionState.Reconnecting) { return handleReconnectFailure(code, message) }; return stepDownOrError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message) }
    fun onStreamingDrop(eventAttemptId: Long, code: String, message: String, nowMs: Long): DesktopSessionSnapshot { if (eventAttemptId != attemptId || latchedFailureAttemptId == eventAttemptId) return snapshot(); if (state != DesktopSessionState.Streaming) { return onPreFirstFrameFailure(eventAttemptId, code, message, nowMs) }; latchedFailureAttemptId = eventAttemptId; if (DesktopV2WireCore.isPermissionDeniedError(code, message)) { return enterBlockedPermission(code.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED }, message) }; if (DesktopV2Protocol.isTerminalSessionError(code)) { return enterError(code, message) }; maybeResetBackoffOnStableStream(nowMs); streamingSinceMs = 0L; consecStreamingDecodeFails = 0; reconnectAttemptInTier = 0; val delayMs = DesktopV2Protocol.computeReconnectDelayMs(backoffIndex, jitterProvider()); backoffIndex = (backoffIndex + 1).coerceAtMost(DesktopV2Protocol.RECONNECT_BACKOFF_MS.lastIndex); attemptId += 1L; reconnectDelayMs = delayMs; errorCode = code; errorMessage = message; state = DesktopSessionState.Reconnecting; return snapshot() }
    fun onDecodeError(eventAttemptId: Long, message: String, nowMs: Long): DesktopSessionSnapshot {
        if (eventAttemptId != attemptId) return snapshot()
        return when (state) {
            DesktopSessionState.Connecting,
            DesktopSessionState.WaitingFirstFrame,
            -> onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs)
            DesktopSessionState.Reconnecting -> onPreFirstFrameFailure(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs); DesktopSessionState.Streaming -> { consecStreamingDecodeFails += 1; if (consecStreamingDecodeFails >= DesktopV2Protocol.MAX_CONSEC_DECODE_FAILS_STREAMING) { onStreamingDrop(eventAttemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, nowMs) } else { snapshot() } } else -> snapshot()
        }
    }
    fun onTargetState(stateStr: String, code: String = "", message: String = ""): DesktopSessionSnapshot {
        if (state == DesktopSessionState.Disconnected) return snapshot()
        return when (stateStr.trim().lowercase()) {
            "permission_denied" -> enterBlockedPermission(code.ifBlank { DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED }, message)
            "locked" -> enterError(code.ifBlank { DesktopV2Protocol.ERR_SCREEN_LOCKED }, message)
            "asleep" -> enterError(code.ifBlank { DesktopV2Protocol.ERR_DISPLAY_ASLEEP }, message)
            "frozen", "stopped" -> enterError(code.ifBlank { DesktopV2Protocol.ERR_TARGET_OFFLINE }, message)
            else -> snapshot()
        }
    }
    fun onPollingError(code: String, message: String): DesktopSessionSnapshot { if (state != DesktopSessionState.DegradedPolling) return snapshot(); if (code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED) { return enterBlockedPermission(code, message) }; if (DesktopV2Protocol.isTerminalSessionError(code)) { return enterError(code, message) }; consecPollingErrors += 1; if (consecPollingErrors >= DesktopV2Protocol.FRAME_POLL_MAX_CONSEC_ERRORS) { return enterError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message) }; return snapshot() }; private fun maybeResetBackoffOnStableStream(nowMs: Long) { if (streamingSinceMs > 0L && nowMs >= streamingSinceMs && nowMs - streamingSinceMs >= DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS) { backoffIndex = 0; totalReconnectAttempts = 0 } }
    private fun handleReconnectFailure(code: String, message: String): DesktopSessionSnapshot { reconnectAttemptInTier += 1; totalReconnectAttempts += 1; if (totalReconnectAttempts >= DesktopV2Protocol.MAX_TOTAL_RECONNECTS) { return enterError(code.ifBlank { DesktopV2Protocol.ERR_STREAM_TIMEOUT }, message) }; if (reconnectAttemptInTier >= DesktopV2Protocol.MAX_RECONNECTS_BEFORE_STEP_DOWN && tierIndex + 1 < tiers.size) { tierIndex += 1; reconnectAttemptInTier = 0; reconnectDelayMs = 0L; attemptId += 1L; errorCode = code; errorMessage = message; state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) { DesktopSessionState.DegradedPolling } else { DesktopSessionState.Connecting }; return snapshot() }; val delayMs = DesktopV2Protocol.computeReconnectDelayMs(backoffIndex, jitterProvider()); backoffIndex = (backoffIndex + 1).coerceAtMost(DesktopV2Protocol.RECONNECT_BACKOFF_MS.lastIndex); attemptId += 1L; reconnectDelayMs = delayMs; errorCode = code; errorMessage = message; state = DesktopSessionState.Reconnecting; return snapshot() }
    private fun stepDownOrError(code: String, message: String): DesktopSessionSnapshot { if (tierIndex + 1 < tiers.size) { tierIndex += 1; attemptId += 1L; reconnectAttemptInTier = 0; reconnectDelayMs = 0L; consecPollingErrors = 0; consecStreamingDecodeFails = 0; errorCode = ""; errorMessage = ""; state = if (currentTier == DesktopTransportTier.DEGRADED_POLLING) { DesktopSessionState.DegradedPolling } else { DesktopSessionState.Connecting }; return snapshot() }; return enterError(code, message) }; private fun enterBlockedPermission(code: String, message: String): DesktopSessionSnapshot { attemptId += 1L; reconnectDelayMs = 0L; streamingSinceMs = 0L; state = DesktopSessionState.BlockedPermission; errorCode = code; errorMessage = message; return snapshot() }; private fun enterError(code: String, message: String): DesktopSessionSnapshot { attemptId += 1L; reconnectDelayMs = 0L; streamingSinceMs = 0L; state = DesktopSessionState.Error; errorCode = code; errorMessage = message; return snapshot() }
}
