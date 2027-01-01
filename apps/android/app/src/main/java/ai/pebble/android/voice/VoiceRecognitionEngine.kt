package ai.pebble.android.voice

import ai.pebble.android.data.HubException
import java.io.File
import java.io.IOException
import java.net.SocketTimeoutException
import java.util.Locale
import java.util.UUID
import kotlin.math.roundToInt

object VoiceEngineErrorCode {
    const val PERMISSION_DENIED = "permission_denied"
    const val UNAVAILABLE = "unavailable"
    const val HOST_OFFLINE = "voice_asr_host_offline"
    const val TIMEOUT = "voice_asr_timeout"
    const val NETWORK = "network"
    const val AUDIO_TOO_LARGE = "voice_asr_audio_too_large"
    const val MODEL_NOT_INSTALLED = "model_not_installed"
    const val RUNTIME_UNAVAILABLE = "runtime_unavailable"
    const val NO_SPEECH = "no_speech"
    const val AUDIO_ERROR = "audio_error"
    const val UNKNOWN = "unknown"
}

fun classifyVoiceASRError(t: Throwable): String {
    if (t is HubException) {
        val code = t.code.trim().lowercase(Locale.ROOT)
        if (code == "voice_asr_host_offline" || t.status == 503) return VoiceEngineErrorCode.HOST_OFFLINE
        if (code == "voice_asr_timeout" || t.status == 408 || t.status == 504) return VoiceEngineErrorCode.TIMEOUT
        if (code == "voice_asr_audio_too_large" || t.status == 413) return VoiceEngineErrorCode.AUDIO_TOO_LARGE
        if (code == "voice_asr_audio_empty") return VoiceEngineErrorCode.NO_SPEECH
        if (code == "voice_asr_not_configured") return VoiceEngineErrorCode.UNAVAILABLE
        if (t.status == 502 || t.isTunnelTransient) return VoiceEngineErrorCode.NETWORK
    }
    if (t is SocketTimeoutException) return VoiceEngineErrorCode.TIMEOUT
    if (t is IOException) return VoiceEngineErrorCode.NETWORK
    val lower = t.message.orEmpty().lowercase(Locale.ROOT)
    return when {
        lower.contains("voice_asr_host_offline") || lower.contains("host is offline") -> VoiceEngineErrorCode.HOST_OFFLINE
        lower.contains("timed out") || lower.contains("timeout") -> VoiceEngineErrorCode.TIMEOUT
        lower.contains("network") || lower.contains("connect") || lower.contains("offline") -> VoiceEngineErrorCode.NETWORK
        else -> VoiceEngineErrorCode.UNAVAILABLE
    }
}

fun isOfflineOrTimeoutVoiceErrorCode(code: String): Boolean =
    code == VoiceEngineErrorCode.HOST_OFFLINE ||
        code == VoiceEngineErrorCode.TIMEOUT ||
        code == VoiceEngineErrorCode.NETWORK ||
        code == VoiceEngineErrorCode.UNAVAILABLE

fun voiceErrorI18nKey(code: String): String = when (code) {
    VoiceEngineErrorCode.PERMISSION_DENIED -> "voicePermissionRequired"
    VoiceEngineErrorCode.HOST_OFFLINE -> "voiceErrHostOffline"
    VoiceEngineErrorCode.TIMEOUT -> "voiceErrTimeout"
    VoiceEngineErrorCode.NETWORK -> "voiceErrNetwork"
    VoiceEngineErrorCode.AUDIO_TOO_LARGE -> "voiceErrAudioTooLarge"
    VoiceEngineErrorCode.NO_SPEECH -> "voiceNoSpeechDetected"
    else -> "voiceErrGeneric"
}

fun formatVoiceDuration(durationSec: Double): String {
    val rounded = if (durationSec.isFinite()) durationSec.roundToInt().coerceAtLeast(1) else 1
    if (rounded < 60) return "${rounded}s"
    val mins = rounded / 60
    val secs = rounded % 60
    return String.format(Locale.US, "%d:%02d", mins, secs)
}

data class PendingVoiceRecording(
    val id: String,
    val file: File?,
    val inMemoryWavBytes: ByteArray? = null,
    val durationSec: Double,
    val engineMode: VoiceEngineMode,
    val language: VoiceLanguage,
    val hotwords: List<String>,
    val createdAtMs: Long = System.currentTimeMillis(),
) {
    fun readWavBytes(): ByteArray? =
        file?.takeIf { it.isFile }?.let { runCatching { it.readBytes() }.getOrNull() }
            ?: inMemoryWavBytes
}

/**
 * Stores temporary WAV recordings from failed voice transcriptions so users can
 * retry or switch engines without re-speaking, while cleaning up promptly on
 * success, discard, or 24h expiry.
 */
class PendingVoiceRecordingStore(cacheRootDir: File) {
    private val dir = File(cacheRootDir, "pebble-voice-pending")

    init {
        purgeExpired()
    }

    fun save(
        wavBytes: ByteArray,
        durationSec: Double,
        engineMode: VoiceEngineMode,
        language: VoiceLanguage,
        hotwords: List<String>,
    ): PendingVoiceRecording? {
        if (wavBytes.isEmpty()) return null
        return runCatching {
            if (!dir.exists()) dir.mkdirs()
            val id = UUID.randomUUID().toString()
            val outFile = File(dir, "pending_$id.wav")
            outFile.writeBytes(wavBytes)
            PendingVoiceRecording(
                id = id,
                file = outFile,
                inMemoryWavBytes = null,
                durationSec = durationSec.coerceAtLeast(0.5),
                engineMode = engineMode,
                language = language,
                hotwords = hotwords,
            )
        }.getOrNull()
    }

    fun delete(recording: PendingVoiceRecording?) {
        val f = recording?.file ?: return
        runCatching {
            if (f.exists()) f.delete()
        }
    }

    fun purgeExpired(nowMs: Long = System.currentTimeMillis()) {
        runCatching {
            val files = dir.listFiles() ?: return
            for (f in files) {
                if (f.isFile && f.extension.equals("wav", ignoreCase = true)) {
                    if (nowMs - f.lastModified() > MAX_RETENTION_MS) {
                        f.delete()
                    }
                }
            }
        }
    }

    companion object {
        const val MAX_RETENTION_MS = 24L * 60L * 60L * 1000L
    }
}

interface VoiceEngineListener {
    fun onReady()
    fun onAudioLevel(level: Float)
    fun onPartialText(text: String)
    fun onFinalText(text: String)
    fun onError(code: String, message: String, recoverable: Boolean)
    fun onErrorWithAudio(
        code: String,
        message: String,
        recoverable: Boolean,
        capturedWavBytes: ByteArray?,
        durationSec: Double,
    ) {
        onError(code, message, recoverable)
    }
}

interface VoiceRecognitionEngine {
    val kind: VoiceEngineMode
    val isAvailable: Boolean
    fun prewarm() = Unit
    fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String> = emptyList())
    fun stop()
    fun cancel()
    fun release()
}
