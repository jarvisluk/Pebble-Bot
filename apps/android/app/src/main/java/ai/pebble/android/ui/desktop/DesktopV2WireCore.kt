// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/DesktopV2WireCore.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

import java.nio.ByteBuffer
import java.nio.ByteOrder

/**
 * Canonical Pebble Desktop V2 binary wire protocol core (36-byte big-endian header) matching
 * `pebble-kit/desktop/v2/wire.go`.
 *
 * Designed for zero-allocation hot-path streaming on Android (both `bot-hub` and
 * `pebble-remote-desktop`) with no third-party dependencies (pure Kotlin + `java.nio.ByteBuffer`).
 *
 * Header layout (36 bytes, big-endian):
 *   [0]     Version      (0x02)
 *   [1]     MsgType      (0x01=CodecConfig, 0x02=VideoFrame, 0x03=StillJPEG)
 *   [2]     Codec        (0x01=H264, 0x02=HEVC, 0x03=JPEG)
 *   [3]     Flags        (bit0=Key, bit1=ConfigChanged, bit2=Discontinuity, bit3=RemoteFallback, bit4=IdleHeartbeat)
 *   [4:6]   StreamEpoch  (uint16)
 *   [6:8]   Reserved     (uint16)
 *   [8:16]  PTSUs        (uint64)
 *   [16:20] Seq          (uint32)
 *   [20:24] PayloadLen   (uint32)
 *   [24:26] Width        (uint16)
 *   [26:28] Height       (uint16)
 *   [28:30] LogicalW     (uint16)
 *   [30:32] LogicalH     (uint16)
 *   [32:34] LogicalX     (int16, signed)
 *   [34:36] LogicalY     (int16, signed)
 */
object DesktopV2WireCore {
    const val WIRE_VERSION: Int = 0x02
    const val VERSION: Int = WIRE_VERSION
    const val HEADER_SIZE: Int = 36

    const val MSG_CODEC_CONFIG: Int = 0x01
    const val MSG_VIDEO_FRAME: Int = 0x02
    const val MSG_STILL_JPEG: Int = 0x03

    const val MSG_TYPE_CODEC_CONFIG: Int = MSG_CODEC_CONFIG
    const val MSG_TYPE_VIDEO_FRAME: Int = MSG_VIDEO_FRAME
    const val MSG_TYPE_STILL_JPEG: Int = MSG_STILL_JPEG

    const val CODEC_H264: Int = 0x01
    const val CODEC_HEVC: Int = 0x02
    const val CODEC_JPEG: Int = 0x03

    const val FLAG_KEY: Int = 0x01
    const val FLAG_CONFIG_CHANGED: Int = 0x02
    const val FLAG_DISCONTINUITY: Int = 0x04
    const val FLAG_REMOTE_FALLBACK: Int = 0x08
    const val FLAG_IDLE_HEARTBEAT: Int = 0x10

    // Canonical V2 error codes matching pebble-kit/desktop/v2/wire.go.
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
    const val ERR_SELF_CONTROL_BLOCKED = "self_control_blocked"
    const val ERR_CONTROL_HELD = "control_held"
    const val ERR_AUDIO_UNAVAILABLE = "audio_unavailable"
    const val ERR_FFMPEG_MISSING = "ffmpeg_missing"
    const val ERR_DISPLAY_ASLEEP = "display_asleep"
    const val ERR_SCREEN_LOCKED = "screen_locked"
    const val ERR_PERMISSION_DENIED = "permission_denied"
    const val ERR_UNAUTHORIZED = "unauthorized"
    const val ERR_FORBIDDEN = "forbidden"
    const val ERR_FATAL_ERROR = "fatal_error"
    const val ERR_POLICY_VIOLATION = "policy_violation"

    const val WS_CLOSE_POLICY_VIOLATION: Int = 1008

    private val ANNEX_B_START_CODE = byteArrayOf(0x00, 0x00, 0x00, 0x01)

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
        ERR_SELF_CONTROL_BLOCKED to "deskSelfControlBlocked",
        ERR_CONTROL_HELD to "deskControlHeld",
        ERR_AUDIO_UNAVAILABLE to "deskAudioUnavailable",
        ERR_FFMPEG_MISSING to "deskFFmpegMissing",
        ERR_DISPLAY_ASLEEP to "deskDisplayAsleep",
        ERR_SCREEN_LOCKED to "deskScreenLocked",
    )

    private val TERMINAL_SESSION_CODES: Set<String> = setOf(
        ERR_TARGET_OFFLINE,
        ERR_TOO_MANY_VIEWERS,
        ERR_UNSUPPORTED_SLOT,
        ERR_PEER_VIEW_DISABLED,
        ERR_SELF_CONTROL_BLOCKED,
        ERR_FFMPEG_MISSING,
        ERR_PERMISSION_DENIED,
        ERR_UNAUTHORIZED,
        ERR_FORBIDDEN,
        ERR_FATAL_ERROR,
        ERR_POLICY_VIOLATION,
        "http_401",
        "http_403",
    )

    private val FATAL_ERROR_CODES: Set<String> = TERMINAL_SESSION_CODES + setOf(
        ERR_SCREEN_RECORDING_DENIED,
    )

    private val FATAL_REASON_MARKERS: Array<String> = arrayOf(
        ERR_SCREEN_RECORDING_DENIED,
        ERR_PERMISSION_DENIED,
        ERR_UNSUPPORTED_SLOT,
        ERR_UNAUTHORIZED,
        ERR_FORBIDDEN,
        ERR_FATAL_ERROR,
        ERR_TARGET_OFFLINE,
        ERR_TOO_MANY_VIEWERS,
        ERR_PEER_VIEW_DISABLED,
        ERR_SELF_CONTROL_BLOCKED,
        ERR_FFMPEG_MISSING,
        "ffmpeg is required",
        "declined tccs",
        "screen recording permission",
        "http 401",
        "http 403",
        "status 401",
        "status 403",
        "401 unauthorized",
        "403 forbidden",
        "invalid token",
        "authentication required",
    )

    data class ParsedVideoError(
        val code: String,
        val message: String,
        val isFatal: Boolean,
        val isPermissionDenied: Boolean,
    )

    data class FrameHeader(
        val version: Int = WIRE_VERSION,
        val msgType: Int,
        val codec: Int,
        val flags: Int = 0,
        val streamEpoch: Int = 0,
        val reserved: Int = 0,
        val ptsUs: Long = 0L,
        val seq: Long = 0L,
        val payloadLen: Long = 0L,
        val width: Int,
        val height: Int,
        val logicalW: Int = width,
        val logicalH: Int = height,
        val logicalX: Int = 0,
        val logicalY: Int = 0,
    ) {
        val ver: Int get() = version
        val isKey: Boolean get() = (flags and FLAG_KEY) != 0
        val isConfigChanged: Boolean get() = (flags and FLAG_CONFIG_CHANGED) != 0
        val isDiscontinuity: Boolean get() = (flags and FLAG_DISCONTINUITY) != 0
        val isRemoteFallback: Boolean get() = (flags and FLAG_REMOTE_FALLBACK) != 0
        val isIdleHeartbeat: Boolean get() = (flags and FLAG_IDLE_HEARTBEAT) != 0
        val isHevc: Boolean get() = codec == CODEC_HEVC
        val codecName: String get() = codecLabel(codec)
    }

    /**
     * Reusable mutable V2 frame header for zero-allocation 60fps+ parsing via [parseHeaderInto].
     */
    class MutableFrameHeader {
        var version: Int = WIRE_VERSION
        var msgType: Int = 0
        var codec: Int = 0
        var flags: Int = 0
        var streamEpoch: Int = 0
        var reserved: Int = 0
        var ptsUs: Long = 0L
        var seq: Long = 0L
        var payloadLen: Long = 0L
        var width: Int = 0
        var height: Int = 0
        var logicalW: Int = 0
        var logicalH: Int = 0
        var logicalX: Int = 0
        var logicalY: Int = 0

        val isKey: Boolean get() = (flags and FLAG_KEY) != 0
        val isConfigChanged: Boolean get() = (flags and FLAG_CONFIG_CHANGED) != 0
        val isDiscontinuity: Boolean get() = (flags and FLAG_DISCONTINUITY) != 0
        val isRemoteFallback: Boolean get() = (flags and FLAG_REMOTE_FALLBACK) != 0
        val isIdleHeartbeat: Boolean get() = (flags and FLAG_IDLE_HEARTBEAT) != 0
        val isHevc: Boolean get() = codec == CODEC_HEVC
        val codecName: String get() = codecLabel(codec)
    }

    data class ParamSet(
        val nalType: Int,
        val data: ByteArray,
    ) {
        override fun equals(other: Any?): Boolean {
            if (this === other) return true
            if (other !is ParamSet) return false
            return nalType == other.nalType && data.contentEquals(other.data)
        }

        override fun hashCode(): Int = 31 * nalType + data.contentHashCode()
    }

    data class CodecConfig(
        val codecStr: String,
        val description: ByteArray,
        val paramSets: List<ParamSet>,
    ) {
        val vps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 32 }?.data
        val sps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 7 || it.nalType == 33 }?.data
        val pps: ByteArray? get() = paramSets.firstOrNull { it.nalType == 8 || it.nalType == 34 }?.data

        override fun equals(other: Any?): Boolean {
            if (this === other) return true
            if (other !is CodecConfig) return false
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

    fun errorI18nKey(code: String): String? =
        ERROR_I18N_MAP[code] ?: ERROR_I18N_MAP[code.trim().lowercase()]

    fun isTerminalSessionError(code: String): Boolean =
        code in TERMINAL_SESSION_CODES || code.trim().lowercase() in TERMINAL_SESSION_CODES

    fun isFatalErrorCode(code: String): Boolean {
        val clean = code.trim().lowercase()
        return clean.isNotEmpty() && clean in FATAL_ERROR_CODES
    }

    fun isPermissionDeniedError(code: String, message: String = ""): Boolean {
        val cleanCode = code.trim().lowercase()
        if (cleanCode == ERR_SCREEN_RECORDING_DENIED || cleanCode == ERR_PERMISSION_DENIED) return true
        val lowerMsg = message.trim().lowercase()
        return lowerMsg.contains(ERR_SCREEN_RECORDING_DENIED) ||
            lowerMsg.contains(ERR_PERMISSION_DENIED) ||
            lowerMsg.contains("declined tccs") ||
            lowerMsg.contains("screen recording permission")
    }

    fun isHttp401ErrorMessage(message: String?): Boolean {
        val m = message?.trim()?.lowercase() ?: return false
        if (m.isEmpty()) return false
        return m.contains("http 401") ||
            m.contains("http_401") ||
            m.contains("status 401") ||
            m.contains("code=401") ||
            m.contains("(401)") ||
            (m.contains("unauthorized") && m.contains("401"))
    }

    fun isFatalCodeOrMessage(code: String, message: String = ""): Boolean {
        if (isFatalErrorCode(code)) return true
        val lowerMsg = message.trim().lowercase()
        if (lowerMsg.isNotEmpty()) {
            for (marker in FATAL_REASON_MARKERS) {
                if (lowerMsg.contains(marker)) return true
            }
        }
        return false
    }

    // Canonical V2 connect_stage names emitted by DesktopV2 servers.
    const val STAGE_MESH_RESOLVING = "mesh_resolving"
    const val STAGE_MESH_DIALING = "mesh_dialing"
    const val STAGE_MESH_STREAM_HANDSHAKE = "mesh_stream_handshake"
    const val STAGE_MESH_FALLBACK_DATAGRAM = "mesh_fallback_datagram"
    const val STAGE_MESH_FALLBACK_WS = "mesh_fallback_ws"
    const val STAGE_CAPTURE_STARTING = "capture_starting"
    const val STAGE_FIRST_FRAME_PROXIED = "first_frame_proxied"
    const val STAGE_STALL_WARNING = "stall_warning"
    const val STAGE_FATAL_ERROR = ERR_FATAL_ERROR

    /**
     * Structured payload parsed from any `connect_stage` JSON frame (both non-fatal progress,
     * `stall_warning`, and `fatal_error`).
     */
    data class ParsedConnectStage(
        val stage: String,
        val traceId: String = "",
        val detail: String = "",
        val transport: String = "",
        val route: String = "",
        val peerAddr: String = "",
        val elapsedMs: Long = 0L,
        val attempt: Int = 0,
        val warning: String = "",
        val errorCode: String = "",
        val errorMessage: String = "",
        val permissionRequired: Boolean = false,
    ) {
        val isFatal: Boolean get() = stage == STAGE_FATAL_ERROR
        val isStallWarning: Boolean get() = stage == STAGE_STALL_WARNING
        val isDecodingPhase: Boolean
            get() = stage == STAGE_CAPTURE_STARTING || stage == STAGE_FIRST_FRAME_PROXIED
    }

    /**
     * Returns a stable i18n message key for a canonical Desktop V2 error code so UI layers
     * can localize errors instead of displaying hardcoded English fallback text.
     */
    fun errorMessageKey(code: String): String = when (code.trim().lowercase()) {
        ERR_SCREEN_RECORDING_DENIED -> "desktop_err_screen_recording_denied"
        ERR_PERMISSION_DENIED -> "desktop_err_permission_denied"
        ERR_UNSUPPORTED_SLOT -> "desktop_err_unsupported_slot"
        ERR_UNAUTHORIZED, "http_401" -> "desktop_err_unauthorized"
        ERR_FORBIDDEN, "http_403" -> "desktop_err_forbidden"
        ERR_TARGET_OFFLINE -> "desktop_err_target_offline"
        ERR_TOO_MANY_VIEWERS -> "desktop_err_too_many_viewers"
        ERR_PEER_VIEW_DISABLED -> "desktop_err_peer_view_disabled"
        ERR_SELF_CONTROL_BLOCKED -> "desktop_err_self_control_blocked"
        ERR_FFMPEG_MISSING -> "desktop_err_ffmpeg_missing"
        ERR_DISPLAY_ASLEEP -> "desktop_err_display_asleep"
        ERR_SCREEN_LOCKED -> "desktop_err_screen_locked"
        ERR_FATAL_ERROR -> "desktop_err_fatal"
        ERR_POLICY_VIOLATION -> "desktop_err_policy_violation"
        else -> "desktop_err_generic"
    }

    fun humanReadableError(rawMessage: String, code: String): String {
        val trimmedMsg = rawMessage.trim()
        val cleanCode = code.trim().lowercase()
        if (trimmedMsg.isNotEmpty() && !trimmedMsg.equals(cleanCode, ignoreCase = true)) {
            return trimmedMsg
        }
        return when (cleanCode) {
            ERR_SCREEN_RECORDING_DENIED -> "Screen Recording permission required on host."
            ERR_PERMISSION_DENIED -> "Permission denied by the remote host."
            ERR_UNSUPPORTED_SLOT -> "Requested desktop display slot is not supported by the remote host."
            ERR_UNAUTHORIZED, "http_401" -> "Authentication failed or pairing expired. Please re-pair with the remote host."
            ERR_FORBIDDEN, "http_403" -> "Access forbidden by the remote host."
            ERR_TARGET_OFFLINE -> "Target desktop is offline."
            ERR_TOO_MANY_VIEWERS -> "Too many active viewers connected to the remote host."
            ERR_PEER_VIEW_DISABLED -> "Remote desktop viewing is disabled on this host."
            ERR_SELF_CONTROL_BLOCKED -> "Cannot connect a host to itself."
            ERR_FFMPEG_MISSING -> "FFmpeg is required on this host to enable video streaming."
            ERR_DISPLAY_ASLEEP -> "Host display is asleep."
            ERR_SCREEN_LOCKED -> "Host screen is locked."
            ERR_FATAL_ERROR -> "Remote desktop stream failed with a fatal error."
            ERR_POLICY_VIOLATION -> "Connection rejected by remote host (policy violation)."
            else -> trimmedMsg.ifEmpty { cleanCode.ifEmpty { "Desktop stream error" } }
        }
    }

    /**
     * Canonical parser for ANY `connect_stage` JSON frame (progress, `stall_warning`, or `fatal_error`).
     * Returns null when the message is not a valid `connect_stage` frame.
     */
    fun parseConnectStageFast(raw: String): ParsedConnectStage? {
        if (!raw.contains("\"connect_stage\"")) return null
        val type = parseAsciiStringFieldFast(raw, "\"type\"") ?: return null
        if (!type.equals("connect_stage", ignoreCase = true)) return null
        val stage = parseAsciiStringFieldFast(raw, "\"stage\"")?.trim()?.lowercase().orEmpty()
        if (stage.isEmpty()) return null
        val rawCode = (parseAsciiStringFieldFast(raw, "\"errorCode\"")
            ?: parseAsciiStringFieldFast(raw, "\"code\"")).orEmpty().trim().lowercase()
        val rawErr = (parseJsonStringFieldFast(raw, "\"error\"")
            ?: parseJsonStringFieldFast(raw, "\"message\"")
            ?: parseJsonStringFieldFast(raw, "\"detail\"")).orEmpty().trim()
        val permDenied = parseBooleanFieldFast(raw, "\"permissionRequired\"") == true ||
            (stage == STAGE_FATAL_ERROR && isPermissionDeniedError(rawCode, rawErr))
        return ParsedConnectStage(
            stage = stage,
            traceId = parseJsonStringFieldFast(raw, "\"traceId\"").orEmpty().trim(),
            detail = parseJsonStringFieldFast(raw, "\"detail\"").orEmpty().trim(),
            transport = parseJsonStringFieldFast(raw, "\"transport\"").orEmpty().trim(),
            route = parseJsonStringFieldFast(raw, "\"route\"").orEmpty().trim(),
            peerAddr = parseJsonStringFieldFast(raw, "\"peerAddr\"").orEmpty().trim(),
            elapsedMs = parseLongFieldFast(raw, "\"elapsedMs\"") ?: 0L,
            attempt = (parseLongFieldFast(raw, "\"attempt\"") ?: 0L).toInt(),
            warning = parseJsonStringFieldFast(raw, "\"warning\"").orEmpty().trim(),
            errorCode = rawCode,
            errorMessage = rawErr,
            permissionRequired = permDenied,
        )
    }

    private fun parseLongFieldFast(raw: String, key: String): Long? {
        val idx = raw.indexOf(key)
        if (idx < 0) return null
        var pos = idx + key.length
        val n = raw.length
        while (pos < n && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == ':')) pos++
        val start = pos
        if (pos < n && raw[pos] == '-') pos++
        while (pos < n && raw[pos] in '0'..'9') pos++
        if (pos == start || (pos == start + 1 && raw[start] == '-')) return null
        return raw.substring(start, pos).toLongOrNull()
    }

    /**
     * Canonical classifier for `connect_stage` JSON frames carrying `stage == "fatal_error"`.
     */
    fun parseConnectStageFatalFast(raw: String): ParsedVideoError? {
        val ev = parseConnectStageFast(raw) ?: return null
        if (!ev.isFatal) return null
        val effectiveCode = when {
            ev.errorCode.isNotEmpty() -> ev.errorCode
            ev.permissionRequired -> ERR_SCREEN_RECORDING_DENIED
            else -> ERR_FATAL_ERROR
        }
        return ParsedVideoError(
            code = effectiveCode,
            message = humanReadableError(ev.errorMessage, effectiveCode),
            isFatal = true,
            isPermissionDenied = ev.permissionRequired,
        )
    }

    private fun parseJsonStringFieldFast(raw: String, key: String): String? {
        parseAsciiStringFieldFast(raw, key)?.let { return it }
        val idx = raw.indexOf(key)
        if (idx < 0) return null
        var pos = idx + key.length
        val n = raw.length
        while (pos < n && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == ':')) pos++
        if (pos >= n || raw[pos] != '"') return null
        pos++
        val sb = StringBuilder()
        while (pos < n) {
            val c = raw[pos++]
            if (c == '"') return sb.toString()
            if (c == '\\' && pos < n) {
                when (val esc = raw[pos++]) {
                    '"', '\\', '/' -> sb.append(esc)
                    'n' -> sb.append('\n')
                    'r' -> sb.append('\r')
                    't' -> sb.append('\t')
                    else -> sb.append(esc)
                }
            } else {
                sb.append(c)
            }
        }
        return null
    }

    /**
     * Canonical classifier for WebSocket close events (e.g. code 1008 Policy Violation or fatal reason).
     * Returns null when the close is transient and normal reconnect/close handling should apply.
     */
    fun classifySocketClose(
        code: Int,
        reason: String,
        existingErrorMessage: String = "",
    ): ParsedVideoError? {
        val trimmed = reason.trim()
        val lower = trimmed.lowercase()
        val existingTrimmed = existingErrorMessage.trim()
        val isPolicyViolation = code == WS_CLOSE_POLICY_VIOLATION
        val reasonFatal = isFatalCodeOrMessage(lower, trimmed)
        val existingFatal = existingTrimmed.isNotEmpty() && isFatalCodeOrMessage("", existingTrimmed)
        if (!isPolicyViolation && !reasonFatal && !existingFatal) return null

        val permDenied = isPermissionDeniedError(lower, trimmed) || isPermissionDeniedError("", existingTrimmed)
        val effectiveCode = when {
            permDenied && (lower.contains(ERR_SCREEN_RECORDING_DENIED) || existingTrimmed.lowercase().contains(ERR_SCREEN_RECORDING_DENIED)) ->
                ERR_SCREEN_RECORDING_DENIED
            permDenied -> ERR_PERMISSION_DENIED
            lower.isNotEmpty() -> lower
            isPolicyViolation -> ERR_POLICY_VIOLATION
            else -> ERR_FATAL_ERROR
        }
        val msg = when {
            permDenied -> humanReadableError(existingTrimmed.ifEmpty { trimmed }, effectiveCode)
            existingTrimmed.isNotEmpty() -> existingTrimmed
            trimmed.isNotEmpty() -> trimmed
            isPolicyViolation -> "Connection rejected by remote host ($code)"
            else -> humanReadableError(trimmed, effectiveCode)
        }
        return ParsedVideoError(
            code = effectiveCode,
            message = msg,
            isFatal = true,
            isPermissionDenied = permDenied,
        )
    }

    private fun extractJsonBoolean(raw: String, key: String): Boolean? {
        val needle = "\"$key\""
        var idx = raw.indexOf(needle)
        while (idx >= 0) {
            var p = idx + needle.length
            val n = raw.length
            while (p < n && (raw[p] == ' ' || raw[p] == '\t' || raw[p] == '\r' || raw[p] == '\n')) p++
            if (p < n && raw[p] == ':') {
                p++
                while (p < n && (raw[p] == ' ' || raw[p] == '\t' || raw[p] == '\r' || raw[p] == '\n')) p++
                if (raw.startsWith("true", p)) return true
                if (raw.startsWith("false", p)) return false
                return null
            }
            idx = raw.indexOf(needle, idx + needle.length)
        }
        return null
    }

    fun codecLabel(codec: Int): String = when (codec) {
        CODEC_H264 -> "H.264"
        CODEC_HEVC -> "HEVC"
        CODEC_JPEG -> "JPEG"
        else -> "UNKNOWN"
    }

    fun codecName(codec: Int): String = when (codec) {
        CODEC_H264 -> "h264"
        CODEC_HEVC -> "hevc"
        CODEC_JPEG -> "jpeg"
        else -> ""
    }

    fun codecFromName(name: String): Int {
        when (name) {
            "h264", "H264", "avc", "h.264" -> return CODEC_H264
            "hevc", "HEVC", "h265", "H265", "h.265" -> return CODEC_HEVC
            "jpeg", "JPEG", "jpg", "mjpeg" -> return CODEC_JPEG
        }
        return when (name.trim().lowercase()) {
            "h264", "avc", "h.264" -> CODEC_H264
            "hevc", "h265", "h.265" -> CODEC_HEVC
            "jpeg", "jpg", "mjpeg" -> CODEC_JPEG
            else -> 0
        }
    }

    /**
     * Zero-allocation header parser populating [out] in place from a read-only [ByteBuffer].
     * Returns `true` when the header is valid, or `false` on malformed packets.
     */
    fun parseHeaderInto(
        src: ByteBuffer,
        out: MutableFrameHeader,
        offset: Int = src.position(),
        totalLen: Int = src.remaining(),
        requirePositiveDimensions: Boolean = true,
    ): Boolean {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > src.limit()) return false
        val version = u8(src, offset)
        if (version != WIRE_VERSION) return false
        val msgType = u8(src, offset + 1)
        if (msgType != MSG_CODEC_CONFIG && msgType != MSG_VIDEO_FRAME && msgType != MSG_STILL_JPEG) {
            return false
        }
        val codec = u8(src, offset + 2)
        if (codec != CODEC_H264 && codec != CODEC_HEVC && codec != CODEC_JPEG) return false
        if (msgType == MSG_STILL_JPEG && codec != CODEC_JPEG) return false
        if ((msgType == MSG_CODEC_CONFIG || msgType == MSG_VIDEO_FRAME) && codec == CODEC_JPEG) return false
        val payloadLen = u32be(src, offset + 20)
        if (totalLen.toLong() != HEADER_SIZE.toLong() + payloadLen) return false
        val width = u16be(src, offset + 24)
        val height = u16be(src, offset + 26)
        if (requirePositiveDimensions && (width <= 0 || height <= 0)) return false

        out.version = version
        out.msgType = msgType
        out.codec = codec
        out.flags = u8(src, offset + 3)
        out.streamEpoch = u16be(src, offset + 4)
        out.reserved = u16be(src, offset + 6)
        out.ptsUs = u64be(src, offset + 8)
        out.seq = u32be(src, offset + 16)
        out.payloadLen = payloadLen
        out.width = width
        out.height = height
        out.logicalW = u16be(src, offset + 28)
        out.logicalH = u16be(src, offset + 30)
        out.logicalX = i16be(src, offset + 32)
        out.logicalY = i16be(src, offset + 34)
        return true
    }

    /**
     * Zero-allocation header parser populating [out] in place from a [ByteArray].
     */
    fun parseHeaderInto(
        raw: ByteArray,
        out: MutableFrameHeader,
        offset: Int = 0,
        totalLen: Int = raw.size - offset,
        requirePositiveDimensions: Boolean = true,
    ): Boolean {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > raw.size) return false
        val version = u8(raw, offset)
        if (version != WIRE_VERSION) return false
        val msgType = u8(raw, offset + 1)
        if (msgType != MSG_CODEC_CONFIG && msgType != MSG_VIDEO_FRAME && msgType != MSG_STILL_JPEG) {
            return false
        }
        val codec = u8(raw, offset + 2)
        if (codec != CODEC_H264 && codec != CODEC_HEVC && codec != CODEC_JPEG) return false
        if (msgType == MSG_STILL_JPEG && codec != CODEC_JPEG) return false
        if ((msgType == MSG_CODEC_CONFIG || msgType == MSG_VIDEO_FRAME) && codec == CODEC_JPEG) return false
        val payloadLen = u32be(raw, offset + 20)
        if (totalLen.toLong() != HEADER_SIZE.toLong() + payloadLen) return false
        val width = u16be(raw, offset + 24)
        val height = u16be(raw, offset + 26)
        if (requirePositiveDimensions && (width <= 0 || height <= 0)) return false

        out.version = version
        out.msgType = msgType
        out.codec = codec
        out.flags = u8(raw, offset + 3)
        out.streamEpoch = u16be(raw, offset + 4)
        out.reserved = u16be(raw, offset + 6)
        out.ptsUs = u64be(raw, offset + 8)
        out.seq = u32be(raw, offset + 16)
        out.payloadLen = payloadLen
        out.width = width
        out.height = height
        out.logicalW = u16be(raw, offset + 28)
        out.logicalH = u16be(raw, offset + 30)
        out.logicalX = i16be(raw, offset + 32)
        out.logicalY = i16be(raw, offset + 34)
        return true
    }

    /**
     * Zero-copy header parser for read-only [ByteBuffer] views (e.g. `okio.ByteString.asByteBuffer()`),
     * avoiding a full-frame `ByteArray` copy on every 60fps video frame.
     */
    fun parseHeader(
        src: ByteBuffer,
        offset: Int = src.position(),
        totalLen: Int = src.remaining(),
        requirePositiveDimensions: Boolean = true,
    ): FrameHeader? {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > src.limit()) return null

        val version = u8(src, offset + 0)
        if (version != WIRE_VERSION) return null

        val msgType = u8(src, offset + 1)
        if (msgType != MSG_CODEC_CONFIG && msgType != MSG_VIDEO_FRAME && msgType != MSG_STILL_JPEG) {
            return null
        }

        val codec = u8(src, offset + 2)
        if (codec != CODEC_H264 && codec != CODEC_HEVC && codec != CODEC_JPEG) {
            return null
        }

        if (msgType == MSG_STILL_JPEG && codec != CODEC_JPEG) return null
        if ((msgType == MSG_CODEC_CONFIG || msgType == MSG_VIDEO_FRAME) && codec == CODEC_JPEG) return null

        val payloadLen = u32be(src, offset + 20)
        if (totalLen.toLong() != HEADER_SIZE.toLong() + payloadLen) return null

        val width = u16be(src, offset + 24)
        val height = u16be(src, offset + 26)
        if (requirePositiveDimensions && (width <= 0 || height <= 0)) return null

        val flags = u8(src, offset + 3)
        val streamEpoch = u16be(src, offset + 4)
        val reserved = u16be(src, offset + 6)
        val ptsUs = u64be(src, offset + 8)
        val seq = u32be(src, offset + 16)
        val logicalW = u16be(src, offset + 28)
        val logicalH = u16be(src, offset + 30)
        val logicalX = i16be(src, offset + 32)
        val logicalY = i16be(src, offset + 34)

        return FrameHeader(
            version = version,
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
     * Parses and validates a 36-byte big-endian V2 frame header from a [ByteArray].
     */
    fun parseHeader(
        raw: ByteArray,
        offset: Int = 0,
        totalLen: Int = raw.size - offset,
        requirePositiveDimensions: Boolean = true,
    ): FrameHeader? {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > raw.size) return null

        val version = u8(raw, offset + 0)
        if (version != WIRE_VERSION) return null

        val msgType = u8(raw, offset + 1)
        if (msgType != MSG_CODEC_CONFIG && msgType != MSG_VIDEO_FRAME && msgType != MSG_STILL_JPEG) {
            return null
        }

        val codec = u8(raw, offset + 2)
        if (codec != CODEC_H264 && codec != CODEC_HEVC && codec != CODEC_JPEG) {
            return null
        }

        if (msgType == MSG_STILL_JPEG && codec != CODEC_JPEG) return null
        if ((msgType == MSG_CODEC_CONFIG || msgType == MSG_VIDEO_FRAME) && codec == CODEC_JPEG) return null

        val payloadLen = u32be(raw, offset + 20)
        if (totalLen.toLong() != HEADER_SIZE.toLong() + payloadLen) return null

        val width = u16be(raw, offset + 24)
        val height = u16be(raw, offset + 26)
        if (requirePositiveDimensions && (width <= 0 || height <= 0)) return null

        val flags = u8(raw, offset + 3)
        val streamEpoch = u16be(raw, offset + 4)
        val reserved = u16be(raw, offset + 6)
        val ptsUs = u64be(raw, offset + 8)
        val seq = u32be(raw, offset + 16)
        val logicalW = u16be(raw, offset + 28)
        val logicalH = u16be(raw, offset + 30)
        val logicalX = i16be(raw, offset + 32)
        val logicalY = i16be(raw, offset + 34)

        return FrameHeader(
            version = version,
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
     * Zero-allocation header encoder writing 36 bytes into `dst` starting at `offset`.
     */
    fun encodeHeader(
        header: FrameHeader,
        dst: ByteArray,
        offset: Int = 0,
        payloadLenOverride: Long = header.payloadLen,
    ): Boolean {
        if (offset < 0 || offset + HEADER_SIZE > dst.size) return false
        dst[offset + 0] = (header.version and 0xFF).toByte()
        dst[offset + 1] = (header.msgType and 0xFF).toByte()
        dst[offset + 2] = (header.codec and 0xFF).toByte()
        dst[offset + 3] = (header.flags and 0xFF).toByte()
        putU16be(dst, offset + 4, header.streamEpoch)
        putU16be(dst, offset + 6, header.reserved)
        putU64be(dst, offset + 8, header.ptsUs)
        putU32be(dst, offset + 16, header.seq)
        putU32be(dst, offset + 20, payloadLenOverride)
        putU16be(dst, offset + 24, header.width)
        putU16be(dst, offset + 26, header.height)
        putU16be(dst, offset + 28, header.logicalW)
        putU16be(dst, offset + 30, header.logicalH)
        putU16be(dst, offset + 32, header.logicalX and 0xFFFF)
        putU16be(dst, offset + 34, header.logicalY and 0xFFFF)
        return true
    }

    /**
     * Zero-allocation full-frame encoder writing header + payload into a caller-provided buffer.
     * Returns total bytes written, or -1 if `dst` is too small.
     */
    fun encodeFrameInto(
        header: FrameHeader,
        payload: ByteArray,
        dst: ByteArray,
        dstOffset: Int = 0,
    ): Int {
        val total = HEADER_SIZE + payload.size
        if (dstOffset < 0 || dstOffset + total > dst.size) return -1
        if (!encodeHeader(header, dst, dstOffset, payload.size.toLong())) return -1
        if (payload.isNotEmpty()) {
            System.arraycopy(payload, 0, dst, dstOffset + HEADER_SIZE, payload.size)
        }
        return total
    }

    /**
     * Encodes a 36-byte big-endian Desktop V2 frame header + payload.
     */
    fun encodeFrame(header: FrameHeader, payload: ByteArray): ByteArray {
        val out = ByteArray(HEADER_SIZE + payload.size)
        encodeFrameInto(header, payload, out, 0)
        return out
    }

    /**
     * Parses a V2 CodecConfig payload:
     *   [codecStrLen:u8][codecStr:utf8][descLen:u16be][description:bytes][psCount:u8]
     *   repeated psCount times: [nalType:u8][nalLen:u16be][nalData:bytes]
     */
    fun parseCodecConfig(
        raw: ByteArray,
        offset: Int = HEADER_SIZE,
        length: Int = raw.size - offset,
    ): CodecConfig? {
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

        val paramSets = ArrayList<ParamSet>(psCount)
        for (i in 0 until psCount) {
            if (pos + 3 > end) return null
            val nalType = u8(raw, pos)
            val nalLen = u16be(raw, pos + 1)
            pos += 3
            if (nalLen == 0 || pos + nalLen > end) return null
            val nalData = raw.copyOfRange(pos, pos + nalLen)
            pos += nalLen
            paramSets.add(ParamSet(nalType = nalType, data = nalData))
        }
        if (pos != end) return null

        return CodecConfig(
            codecStr = codecStr,
            description = description,
            paramSets = paramSets,
        )
    }

    /**
     * Zero-copy-input overload for parsing a V2 CodecConfig payload directly from a [ByteBuffer].
     */
    fun parseCodecConfig(
        src: ByteBuffer,
        offset: Int = src.position() + HEADER_SIZE,
        length: Int = src.limit() - offset,
    ): CodecConfig? {
        if (offset < 0 || length < 4 || offset + length > src.limit()) return null
        val end = offset + length
        var pos = offset

        val codecStrLen = u8(src, pos)
        pos += 1
        if (pos + codecStrLen > end) return null
        val codecStrBytes = ByteArray(codecStrLen)
        copyFromBuffer(src, pos, codecStrBytes, 0, codecStrLen)
        val codecStr = String(codecStrBytes, Charsets.UTF_8)
        pos += codecStrLen

        if (pos + 2 > end) return null
        val descLen = u16be(src, pos)
        pos += 2
        if (pos + descLen > end) return null
        val description = if (descLen > 0) {
            ByteArray(descLen).also { copyFromBuffer(src, pos, it, 0, descLen) }
        } else {
            ByteArray(0)
        }
        pos += descLen

        if (pos + 1 > end) return null
        val psCount = u8(src, pos)
        pos += 1

        val paramSets = ArrayList<ParamSet>(psCount)
        for (i in 0 until psCount) {
            if (pos + 3 > end) return null
            val nalType = u8(src, pos)
            val nalLen = u16be(src, pos + 1)
            pos += 3
            if (nalLen == 0 || pos + nalLen > end) return null
            val nalData = ByteArray(nalLen)
            copyFromBuffer(src, pos, nalData, 0, nalLen)
            pos += nalLen
            paramSets.add(ParamSet(nalType = nalType, data = nalData))
        }
        if (pos != end) return null

        return CodecConfig(
            codecStr = codecStr,
            description = description,
            paramSets = paramSets,
        )
    }

    /**
     * Builds Android MediaCodec `csd-0` (and optional `csd-1` for H.264) in Annex-B format using
     * a two-pass zero-intermediate-list allocation strategy (R10 perf fast-path).
     * - HEVC: VPS (32) + SPS (33) + PPS (34) concatenated into `csd-0`.
     * - H.264: SPS (7) in `csd-0`, PPS (8) in `csd-1`.
     */
    fun buildMediaCodecCsd(
        config: CodecConfig,
        isHevc: Boolean,
    ): Pair<ByteArray, ByteArray?>? {
        val paramSets = config.paramSets
        if (isHevc) {
            var vpsCount = 0
            var spsCount = 0
            var ppsCount = 0
            var total = 0
            for (i in paramSets.indices) {
                val ps = paramSets[i]
                when (ps.nalType) {
                    32 -> {
                        vpsCount++
                        total += 4 + ps.data.size
                    }
                    33 -> {
                        spsCount++
                        total += 4 + ps.data.size
                    }
                    34 -> {
                        ppsCount++
                        total += 4 + ps.data.size
                    }
                }
            }
            if (vpsCount == 0 || spsCount == 0 || ppsCount == 0) return null
            val csd0 = ByteArray(total)
            var pos = 0
            fun writeType(targetType: Int) {
                for (i in paramSets.indices) {
                    val ps = paramSets[i]
                    if (ps.nalType == targetType) {
                        System.arraycopy(ANNEX_B_START_CODE, 0, csd0, pos, 4)
                        pos += 4
                        System.arraycopy(ps.data, 0, csd0, pos, ps.data.size)
                        pos += ps.data.size
                    }
                }
            }
            writeType(32)
            writeType(33)
            writeType(34)
            return csd0 to null
        } else {
            var spsTotal = 0
            var ppsTotal = 0
            for (i in paramSets.indices) {
                val ps = paramSets[i]
                when (ps.nalType) {
                    7 -> spsTotal += 4 + ps.data.size
                    8 -> ppsTotal += 4 + ps.data.size
                }
            }
            if (spsTotal == 0 || ppsTotal == 0) return null
            val csd0 = ByteArray(spsTotal)
            val csd1 = ByteArray(ppsTotal)
            var pos0 = 0
            var pos1 = 0
            for (i in paramSets.indices) {
                val ps = paramSets[i]
                if (ps.nalType == 7) {
                    System.arraycopy(ANNEX_B_START_CODE, 0, csd0, pos0, 4)
                    pos0 += 4
                    System.arraycopy(ps.data, 0, csd0, pos0, ps.data.size)
                    pos0 += ps.data.size
                } else if (ps.nalType == 8) {
                    System.arraycopy(ANNEX_B_START_CODE, 0, csd1, pos1, 4)
                    pos1 += 4
                    System.arraycopy(ps.data, 0, csd1, pos1, ps.data.size)
                    pos1 += ps.data.size
                }
            }
            return csd0 to csd1
        }
    }

    /**
     * Validates that `buf[offset ..< offset+length]` is a well-formed sequence of 4-byte
     * big-endian length-prefixed AVCC/HVCC NALUs. Returns NALU count, or -1 if malformed.
     */
    fun validateLengthPrefixedNalus(
        buf: ByteArray,
        offset: Int = 0,
        length: Int = buf.size - offset,
    ): Int {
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
     * Converts 4-byte length-prefixed AVCC/HVCC NALUs into Annex-B (`00 00 00 01`) in place.
     * Returns NALU count, or -1 if malformed (leaving `buf` unmodified on failure).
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
     * Zero-copy overload converting 4-byte length-prefixed AVCC/HVCC NALUs directly from a
     * read-only [ByteBuffer] (e.g. `okio.ByteString.asByteBuffer()`) into `dst` without an
     * intermediate `ByteArray` copy. Returns total bytes written, or -1 on error (rolling back `dst.position`).
     */
    fun writeLengthPrefixedAsAnnexB(
        src: ByteBuffer,
        offset: Int,
        length: Int,
        dst: ByteBuffer,
    ): Int {
        if (offset < 0 || length <= 4 || offset + length > src.limit() || dst.remaining() < length) {
            return -1
        }
        if (src.hasArray()) {
            return writeLengthPrefixedAsAnnexB(src.array(), src.arrayOffset() + offset, length, dst)
        }
        val startPos = dst.position()
        val end = offset + length
        var pos = offset
        var count = 0
        val dup = src.duplicate()
        val dstBigEndian = dst.order() == ByteOrder.BIG_ENDIAN
        while (pos < end) {
            if (pos + 4 > end) {
                dst.position(startPos)
                return -1
            }
            val nalLen = u32be(src, pos)
            if (nalLen <= 0L || pos.toLong() + 4L + nalLen > end.toLong()) {
                dst.position(startPos)
                return -1
            }
            val lenInt = nalLen.toInt()
            putAnnexBStartCode(dst, dstBigEndian)
            dup.limit(pos + 4 + lenInt)
            dup.position(pos + 4)
            dst.put(dup)
            pos += 4 + lenInt
            count += 1
        }
        if (count <= 0 || pos != end) {
            dst.position(startPos)
            return -1
        }
        return length
    }

    /**
     * Converts 4-byte length-prefixed AVCC/HVCC NALUs into Annex-B (`00 00 00 01`) directly into `dst`.
     * Returns total bytes written, or -1 if malformed or destination buffer is too small.
     */
    fun writeLengthPrefixedAsAnnexB(
        src: ByteArray,
        offset: Int,
        length: Int,
        dst: ByteBuffer,
    ): Int {
        if (offset < 0 || length <= 4 || offset + length > src.size || dst.remaining() < length) {
            return -1
        }
        val startPos = dst.position()
        val end = offset + length
        var pos = offset
        var count = 0
        val dstBigEndian = dst.order() == ByteOrder.BIG_ENDIAN
        while (pos < end) {
            if (pos + 4 > end) {
                dst.position(startPos)
                return -1
            }
            val nalLen = u32be(src, pos)
            if (nalLen <= 0L || pos.toLong() + 4L + nalLen > end.toLong()) {
                dst.position(startPos)
                return -1
            }
            val lenInt = nalLen.toInt()
            putAnnexBStartCode(dst, dstBigEndian)
            dst.put(src, pos + 4, lenInt)
            pos += 4 + lenInt
            count += 1
        }
        if (count <= 0 || pos != end) {
            dst.position(startPos)
            return -1
        }
        return length
    }

    data class VideoTelemetryFast(
        val codec: String?,
        val fps: Int?,
        val bitrateKbps: Int?,
        val preset: String? = null,
    )

    data class MetaTelemetryFast(
        val width: Int?,
        val height: Int?,
        val fps: Int?,
        val bitrateKbps: Int?,
    )

    data class TargetStateFast(
        val state: String,
        val code: String,
        val error: String,
    )

    data class ErrorEventFast(
        val code: String,
        val error: String,
        val permissionRequired: Boolean,
    )

    data class AudioFormatFast(
        val sampleRate: Int,
        val channels: Int,
    )

    /**
     * Zero-copy raw byte check for periodic identical MSG_CODEC_CONFIG packets on
     * read-only [ByteBuffer] views (e.g. `okio.ByteString.asByteBuffer()`), allowing
     * callers to skip [parseCodecConfig] and CSD rebuilds.
     */
    fun matchesRawCodecConfig(
        frame: ByteBuffer,
        payloadLen: Int,
        lastPayload: ByteBuffer?,
        headerSize: Int = HEADER_SIZE,
    ): Boolean {
        if (lastPayload == null || payloadLen <= 0 || lastPayload.remaining() != payloadLen) {
            return false
        }
        val frameBase = frame.position() + headerSize
        if (frameBase < 0 || frameBase + payloadLen > frame.limit()) {
            return false
        }
        val lastBase = lastPayload.position()
        var i = 0
        while (i + 8 <= payloadLen) {
            if (frame.getLong(frameBase + i) != lastPayload.getLong(lastBase + i)) return false
            i += 8
        }
        while (i < payloadLen) {
            if (frame.get(frameBase + i) != lastPayload.get(lastBase + i)) return false
            i++
        }
        return true
    }

    /**
     * Zero-copy raw byte check comparing a [ByteBuffer] frame's codec-config payload
     * against a previously captured [ByteArray] payload.
     */
    fun matchesRawCodecConfig(
        frame: ByteBuffer,
        payloadLen: Int,
        lastPayload: ByteArray?,
        headerSize: Int = HEADER_SIZE,
    ): Boolean {
        if (lastPayload == null || payloadLen <= 0 || lastPayload.size != payloadLen) {
            return false
        }
        val frameBase = frame.position() + headerSize
        if (frameBase < 0 || frameBase + payloadLen > frame.limit()) {
            return false
        }
        for (i in 0 until payloadLen) {
            if (frame.get(frameBase + i) != lastPayload[i]) return false
        }
        return true
    }

    /**
     * Zero-allocation raw byte check comparing a [ByteArray] frame's codec-config payload
     * against a previously captured [ByteArray] payload.
     */
    fun matchesRawCodecConfig(
        frame: ByteArray,
        payloadLen: Int,
        lastPayload: ByteArray?,
        headerSize: Int = HEADER_SIZE,
    ): Boolean {
        if (lastPayload == null || payloadLen <= 0 || lastPayload.size != payloadLen) {
            return false
        }
        if (headerSize < 0 || headerSize + payloadLen > frame.size) {
            return false
        }
        for (i in 0 until payloadLen) {
            if (frame[headerSize + i] != lastPayload[i]) return false
        }
        return true
    }

    private fun parseIntFieldFast(raw: String, key: String): Int? {
        val idx = raw.indexOf(key)
        if (idx < 0) return null
        var pos = idx + key.length
        val n = raw.length
        while (pos < n && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == ':')) pos++
        if (pos >= n || raw[pos] !in '0'..'9') return null
        var value = 0
        while (pos < n && raw[pos] in '0'..'9') {
            value = value * 10 + (raw[pos] - '0')
            pos++
        }
        return value
    }

    private fun parseAsciiStringFieldFast(raw: String, key: String): String? {
        val idx = raw.indexOf(key)
        if (idx < 0) return null
        var pos = idx + key.length
        val n = raw.length
        while (pos < n && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == ':')) pos++
        if (pos >= n || raw[pos] != '"') return null
        val start = pos + 1
        val end = raw.indexOf('"', start)
        if (end < 0) return null
        for (i in start until end) {
            if (raw[i] == '\\') return null
        }
        return raw.substring(start, end)
    }

    private fun parseBooleanFieldFast(raw: String, key: String): Boolean? {
        val idx = raw.indexOf(key)
        if (idx < 0) return null
        var pos = idx + key.length
        val n = raw.length
        while (pos < n && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == ':')) pos++
        if (pos + 4 <= n && raw.regionMatches(pos, "true", 0, 4)) return true
        if (pos + 5 <= n && raw.regionMatches(pos, "false", 0, 5)) return false
        return null
    }

    /**
     * Single-pass fast extractor for the `"type"` field of incoming V2 WebSocket JSON
     * control/video text messages, allowing callers to dispatch directly without running
     * 5-6 redundant full-string `.contains(...)` scans per message.
     */
    fun parseMessageTypeFast(raw: String): String? =
        parseAsciiStringFieldFast(raw, "\"type\"")

    data class PongFast(
        val seq: Long?,
        val clientTs: Long?,
        val serverTs: Long?,
    )

    /**
     * Zero-DOM fast parser for periodic `{"type":"pong","ts":...,"seq":...,"clientTs":...}`
     * messages on the control/video WebSocket, keeping echoed `clientTs` strictly separate from
     * host wall-clock `ts` so clients never subtract host time from local time.
     */
    fun parsePongFast(raw: String): PongFast? {
        if (!raw.contains("\"pong\"")) return null
        val typeIdx = raw.indexOf("\"type\"")
        if (typeIdx < 0) return null
        var i = typeIdx + 6
        val n = raw.length
        while (i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == ':')) i++
        if (i + 6 > n || !raw.regionMatches(i, "\"pong\"", 0, 6)) return null
        val seq = parseLongFieldFast(raw, "\"seq\"")?.takeIf { it > 0L }
        val clientTs = parseLongFieldFast(raw, "\"clientTs\"")?.takeIf { it > 0L }
        val serverTs = parseLongFieldFast(raw, "\"ts\"")?.takeIf { it > 0L }
        return PongFast(seq = seq, clientTs = clientTs, serverTs = serverTs)
    }

    /**
     * Zero-DOM fast parser for periodic `{"type":"pong","ts":1734500000000,"clientTs":...}` messages
     * on the control/video WebSocket, avoiding JSON DOM/tree allocation.
     * Prefers echoed `clientTs` when present, falling back to `ts` only for legacy servers.
     * Returns `null` if the message is not a simple pong or has no positive timestamp.
     */
    fun parsePongTsFast(raw: String): Long? {
        val parsed = parsePongFast(raw) ?: return null
        return parsed.clientTs ?: parsed.serverTs
    }

    /**
     * Zero-DOM fast parser for periodic `video_qos` and `video_ready` text messages on the
     * video/control WebSocket, avoiding JSON DOM/tree allocation.
     */
    fun parseVideoTelemetryFast(raw: String): VideoTelemetryFast? {
        if (!raw.contains("\"video_qos\"") && !raw.contains("\"video_ready\"")) return null
        val type = parseAsciiStringFieldFast(raw, "\"type\"") ?: return null
        if (!type.equals("video_qos", ignoreCase = true) && !type.equals("video_ready", ignoreCase = true)) {
            return null
        }
        val codec = parseAsciiStringFieldFast(raw, "\"codec\"")?.uppercase()?.ifBlank { null }
        val fps = parseIntFieldFast(raw, "\"fps\"")
        val bitrate = parseIntFieldFast(raw, "\"bitrateKbps\"")
        val preset = parseAsciiStringFieldFast(raw, "\"preset\"")?.ifBlank { null }
        return VideoTelemetryFast(codec = codec, fps = fps, bitrateKbps = bitrate, preset = preset)
    }

    /**
     * Zero-DOM fast parser for periodic `meta` and `display_metrics` text messages on the
     * video/control WebSocket, avoiding JSON DOM/tree allocation.
     */
    fun parseMetaTelemetryFast(raw: String): MetaTelemetryFast? {
        if (!raw.contains("\"meta\"") && !raw.contains("\"display_metrics\"")) return null
        val type = parseAsciiStringFieldFast(raw, "\"type\"") ?: return null
        if (!type.equals("meta", ignoreCase = true) && !type.equals("display_metrics", ignoreCase = true)) {
            return null
        }
        val width = parseIntFieldFast(raw, "\"imageWidth\"") ?: parseIntFieldFast(raw, "\"pixelWidth\"")
        val height = parseIntFieldFast(raw, "\"imageHeight\"") ?: parseIntFieldFast(raw, "\"pixelHeight\"")
        val fps = parseIntFieldFast(raw, "\"fps\"")
        val bitrate = parseIntFieldFast(raw, "\"bitrateKbps\"")
        return MetaTelemetryFast(width = width, height = height, fps = fps, bitrateKbps = bitrate)
    }

    /**
     * Zero-DOM fast parser for `target_state` WebSocket messages, avoiding
     * JSON DOM/tree allocation on common ASCII payloads.
     */
    fun parseTargetStateFast(raw: String): TargetStateFast? {
        if (!raw.contains("\"target_state\"")) return null
        val type = parseAsciiStringFieldFast(raw, "\"type\"") ?: return null
        if (!type.equals("target_state", ignoreCase = true)) return null
        val state = parseAsciiStringFieldFast(raw, "\"state\"")?.lowercase().orEmpty()
        val code = parseAsciiStringFieldFast(raw, "\"code\"")?.lowercase().orEmpty()
        val error = if (raw.contains("\"error\":")) {
            parseAsciiStringFieldFast(raw, "\"error\":") ?: return null
        } else {
            ""
        }
        return TargetStateFast(state = state, code = code, error = error)
    }

    /**
     * Zero-DOM fast parser for `error` WebSocket messages, avoiding
     * JSON DOM/tree allocation on common ASCII payloads.
     */
    fun parseErrorEventFast(raw: String): ErrorEventFast? {
        if (!raw.contains("\"error\"")) return null
        val type = parseAsciiStringFieldFast(raw, "\"type\"") ?: return null
        if (!type.equals("error", ignoreCase = true)) return null
        val code = parseAsciiStringFieldFast(raw, "\"code\"")?.lowercase().orEmpty()
        val error = if (raw.contains("\"error\":")) {
            parseAsciiStringFieldFast(raw, "\"error\":") ?: return null
        } else {
            ""
        }
        val permReq = parseBooleanFieldFast(raw, "\"permissionRequired\"") == true
        return ErrorEventFast(code = code, error = error, permissionRequired = permReq)
    }

    /**
     * Zero-DOM fast parser for audio WebSocket format messages (`sampleRate`/`sample_rate`, `channels`).
     */
    fun parseAudioFormatFast(raw: String): AudioFormatFast? {
        val rate = parseIntFieldFast(raw, "\"sampleRate\"") ?: parseIntFieldFast(raw, "\"sample_rate\"") ?: return null
        if (rate <= 0) return null
        val channels = parseIntFieldFast(raw, "\"channels\"") ?: 2
        return AudioFormatFast(sampleRate = rate, channels = channels)
    }

    /**
     * Fast JSON encoder for simple ASCII key taps / hotkeys, bypassing
     * serializer reflection overhead. Returns `null` if [key] requires JSON escaping.
     */
    fun encodeKeyTapFast(
        key: String,
        shift: Boolean = false,
        ctrl: Boolean = false,
        alt: Boolean = false,
        meta: Boolean = false,
    ): String? {
        if (key.isEmpty()) return null
        for (i in key.indices) {
            val c = key[i]
            if (c < ' ' || c == '"' || c == '\\' || c > '~') return null
        }
        if (!shift && !ctrl && !alt && !meta) {
            return """{"type":"key_tap","key":"$key"}"""
        }
        val sb = StringBuilder(64 + key.length)
        sb.append("""{"type":"hotkey","key":"""").append(key).append("""","modifiers":[""")
        var first = true
        if (shift) { sb.append("\"shift\""); first = false }
        if (ctrl) { if (!first) sb.append(','); sb.append("\"ctrl\""); first = false }
        if (alt) { if (!first) sb.append(','); sb.append("\"alt\""); first = false }
        if (meta) { if (!first) sb.append(','); sb.append("\"meta\"") }
        sb.append(']')
        if (shift) sb.append(""","shift":true""")
        if (ctrl) sb.append(""","ctrl":true""")
        if (alt) sb.append(""","alt":true""")
        if (meta) sb.append(""","meta":true""")
        sb.append('}')
        return sb.toString()
    }

    /**
     * Fast JSON encoder for `{"type":"text_input","text":"..."}` avoiding
     * serializer reflection overhead.
     */
    fun encodeTextInputFast(text: String): String {
        var needsEscape = false
        for (i in text.indices) {
            val c = text[i]
            if (c < ' ' || c == '"' || c == '\\') {
                needsEscape = true
                break
            }
        }
        if (!needsEscape) {
            return """{"type":"text_input","text":"$text"}"""
        }
        val sb = StringBuilder(text.length + 32)
        sb.append("""{"type":"text_input","text":"""")
        for (i in text.indices) {
            when (val c = text[i]) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\b' -> sb.append("\\b")
                '\u000C' -> sb.append("\\f")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                else -> if (c < ' ') {
                    sb.append("\\u00")
                    val hi = (c.code ushr 4) and 0xF
                    val lo = c.code and 0xF
                    sb.append(if (hi < 10) ('0' + hi) else ('a' + (hi - 10)))
                    sb.append(if (lo < 10) ('0' + lo) else ('a' + (lo - 10)))
                } else {
                    sb.append(c)
                }
            }
        }
        sb.append("\"}")
        return sb.toString()
    }

    private fun putAnnexBStartCode(dst: ByteBuffer, bigEndian: Boolean) {
        dst.putInt(if (bigEndian) 0x00000001 else 0x01000000)
    }

    private fun copyFromBuffer(src: ByteBuffer, srcOffset: Int, dst: ByteArray, dstOffset: Int, len: Int) {
        val dup = src.duplicate()
        dup.position(srcOffset)
        dup.get(dst, dstOffset, len)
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

    private fun u8(buf: ByteBuffer, idx: Int): Int = buf.get(idx).toInt() and 0xFF

    private fun u16be(buf: ByteBuffer, idx: Int): Int =
        ((buf.get(idx).toInt() and 0xFF) shl 8) or (buf.get(idx + 1).toInt() and 0xFF)

    private fun i16be(buf: ByteBuffer, idx: Int): Int =
        (((buf.get(idx).toInt() and 0xFF) shl 8) or (buf.get(idx + 1).toInt() and 0xFF)).toShort().toInt()

    private fun u32be(buf: ByteBuffer, idx: Int): Long =
        ((buf.get(idx).toLong() and 0xFFL) shl 24) or
            ((buf.get(idx + 1).toLong() and 0xFFL) shl 16) or
            ((buf.get(idx + 2).toLong() and 0xFFL) shl 8) or
            (buf.get(idx + 3).toLong() and 0xFFL)

    private fun u64be(buf: ByteBuffer, idx: Int): Long =
        ((buf.get(idx).toLong() and 0xFFL) shl 56) or
            ((buf.get(idx + 1).toLong() and 0xFFL) shl 48) or
            ((buf.get(idx + 2).toLong() and 0xFFL) shl 40) or
            ((buf.get(idx + 3).toLong() and 0xFFL) shl 32) or
            ((buf.get(idx + 4).toLong() and 0xFFL) shl 24) or
            ((buf.get(idx + 5).toLong() and 0xFFL) shl 16) or
            ((buf.get(idx + 6).toLong() and 0xFFL) shl 8) or
            (buf.get(idx + 7).toLong() and 0xFFL)

    private fun putU16be(buf: ByteArray, idx: Int, value: Int) {
        buf[idx] = ((value ushr 8) and 0xFF).toByte()
        buf[idx + 1] = (value and 0xFF).toByte()
    }

    private fun putU32be(buf: ByteArray, idx: Int, value: Long) {
        buf[idx] = ((value ushr 24) and 0xFFL).toByte()
        buf[idx + 1] = ((value ushr 16) and 0xFFL).toByte()
        buf[idx + 2] = ((value ushr 8) and 0xFFL).toByte()
        buf[idx + 3] = (value and 0xFFL).toByte()
    }

    private fun putU64be(buf: ByteArray, idx: Int, value: Long) {
        buf[idx] = ((value ushr 56) and 0xFFL).toByte()
        buf[idx + 1] = ((value ushr 48) and 0xFFL).toByte()
        buf[idx + 2] = ((value ushr 40) and 0xFFL).toByte()
        buf[idx + 3] = ((value ushr 32) and 0xFFL).toByte()
        buf[idx + 4] = ((value ushr 24) and 0xFFL).toByte()
        buf[idx + 5] = ((value ushr 16) and 0xFFL).toByte()
        buf[idx + 6] = ((value ushr 8) and 0xFFL).toByte()
        buf[idx + 7] = (value and 0xFFL).toByte()
    }
}
