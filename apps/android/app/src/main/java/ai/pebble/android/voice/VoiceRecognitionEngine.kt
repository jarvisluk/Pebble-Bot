package ai.pebble.android.voice

object VoiceEngineErrorCode {
    const val PERMISSION_DENIED = "permission_denied"
    const val UNAVAILABLE = "unavailable"
    const val MODEL_NOT_INSTALLED = "model_not_installed"
    const val RUNTIME_UNAVAILABLE = "runtime_unavailable"
    const val NO_SPEECH = "no_speech"
    const val AUDIO_ERROR = "audio_error"
    const val UNKNOWN = "unknown"
}

interface VoiceEngineListener {
    fun onReady()
    fun onAudioLevel(level: Float)
    fun onPartialText(text: String)
    fun onFinalText(text: String)
    fun onError(code: String, message: String, recoverable: Boolean)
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
