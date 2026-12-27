package ai.pebble.android.voice

import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import java.util.Locale

class SystemSpeechEngine(
    context: Context,
) : VoiceRecognitionEngine {
    private val appContext = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private var recognizer: SpeechRecognizer? = null
    private var activeListener: VoiceEngineListener? = null
    private var lastPartialText: String = ""
    private var stoppedManually: Boolean = false

    private data class CreatedRecognizer(
        val recognizer: SpeechRecognizer,
        val isOnDevice: Boolean,
    )

    override val kind: VoiceEngineMode = VoiceEngineMode.SYSTEM

    override val isAvailable: Boolean
        get() = runCatching {
            (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                SpeechRecognizer.isOnDeviceRecognitionAvailable(appContext)) ||
                SpeechRecognizer.isRecognitionAvailable(appContext)
        }.getOrDefault(false)

    val isOnDeviceAvailable: Boolean
        get() = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            runCatching { SpeechRecognizer.isOnDeviceRecognitionAvailable(appContext) }.getOrDefault(false)

    override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
        runOnMain {
            destroyRecognizerLocked()
            activeListener = listener
            lastPartialText = ""
            stoppedManually = false

            val created = createBestRecognizer()
            if (created == null) {
                listener.onError(
                    code = VoiceEngineErrorCode.UNAVAILABLE,
                    message = "System speech recognition is not available on this device.",
                    recoverable = false,
                )
                return@runOnMain
            }
            val sr = created.recognizer
            recognizer = sr
            sr.setRecognitionListener(object : RecognitionListener {
                override fun onReadyForSpeech(params: Bundle?) {
                    activeListener?.onReady()
                }

                override fun onBeginningOfSpeech() = Unit

                override fun onRmsChanged(rmsdB: Float) {
                    // Android RMS typically ranges from -2 dB (silence) to ~10 dB (loud speech).
                    val normalized = ((rmsdB + 2f) / 12f).coerceIn(0f, 1f)
                    activeListener?.onAudioLevel(normalized)
                }

                override fun onBufferReceived(buffer: ByteArray?) = Unit

                override fun onEndOfSpeech() = Unit

                override fun onError(error: Int) {
                    val l = activeListener ?: return
                    activeListener = null
                    when (error) {
                        SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS ->
                            l.onError(VoiceEngineErrorCode.PERMISSION_DENIED, "Microphone permission denied.", recoverable = false)
                        SpeechRecognizer.ERROR_NO_MATCH,
                        SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> {
                            if (lastPartialText.isNotBlank() && stoppedManually) {
                                l.onFinalText(lastPartialText.trim())
                            } else {
                                l.onError(VoiceEngineErrorCode.NO_SPEECH, "No speech detected.", recoverable = false)
                            }
                        }
                        SpeechRecognizer.ERROR_AUDIO ->
                            l.onError(VoiceEngineErrorCode.AUDIO_ERROR, "Audio recording error.", recoverable = false)
                        SpeechRecognizer.ERROR_CLIENT -> {
                            if (stoppedManually && lastPartialText.isNotBlank()) {
                                l.onFinalText(lastPartialText.trim())
                            } else {
                                l.onError(VoiceEngineErrorCode.UNKNOWN, "Recognition cancelled or client error.", recoverable = false)
                            }
                        }
                        else ->
                            l.onError(VoiceEngineErrorCode.UNKNOWN, "Speech recognition error ($error).", recoverable = false)
                    }
                    destroyRecognizerLocked()
                }

                override fun onResults(results: Bundle?) {
                    val l = activeListener ?: return
                    activeListener = null
                    val matches = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                    val best = matches?.firstOrNull()?.trim().orEmpty()
                        .ifEmpty { lastPartialText.trim() }
                    if (best.isEmpty()) {
                        l.onError(VoiceEngineErrorCode.NO_SPEECH, "No speech detected.", recoverable = false)
                    } else {
                        l.onFinalText(best)
                    }
                    destroyRecognizerLocked()
                }

                override fun onPartialResults(partialResults: Bundle?) {
                    val matches = partialResults?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                    val partial = matches?.firstOrNull()?.trim().orEmpty()
                    if (partial.isNotEmpty()) {
                        lastPartialText = partial
                        activeListener?.onPartialText(partial)
                    }
                }

                override fun onEvent(eventType: Int, params: Bundle?) = Unit
            })

            val intent = buildRecognitionIntent(
                language = language,
                hotwords = hotwords,
                preferOffline = created.isOnDevice,
            )
            runCatching {
                sr.startListening(intent)
            }.onFailure { err ->
                activeListener = null
                destroyRecognizerLocked()
                listener.onError(
                    code = VoiceEngineErrorCode.UNAVAILABLE,
                    message = err.message ?: "Failed to start system speech recognizer.",
                    recoverable = false,
                )
            }
        }
    }

    override fun stop() {
        runOnMain {
            stoppedManually = true
            runCatching { recognizer?.stopListening() }
        }
    }

    override fun cancel() {
        runOnMain {
            activeListener = null
            lastPartialText = ""
            stoppedManually = false
            runCatching { recognizer?.cancel() }
            destroyRecognizerLocked()
        }
    }

    override fun release() {
        runOnMain {
            activeListener = null
            destroyRecognizerLocked()
        }
    }

    private fun createBestRecognizer(): CreatedRecognizer? {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val onDeviceOk = runCatching {
                SpeechRecognizer.isOnDeviceRecognitionAvailable(appContext)
            }.getOrDefault(false)
            if (onDeviceOk) {
                val sr = runCatching {
                    SpeechRecognizer.createOnDeviceSpeechRecognizer(appContext)
                }.getOrNull()
                if (sr != null) return CreatedRecognizer(sr, isOnDevice = true)
            }
        }
        return if (runCatching { SpeechRecognizer.isRecognitionAvailable(appContext) }.getOrDefault(false)) {
            runCatching { SpeechRecognizer.createSpeechRecognizer(appContext) }.getOrNull()
                ?.let { CreatedRecognizer(it, isOnDevice = false) }
        } else {
            null
        }
    }

    companion object {
        internal fun buildRecognitionIntent(
            language: VoiceLanguage,
            hotwords: List<String>,
            preferOffline: Boolean,
            sdkInt: Int = Build.VERSION.SDK_INT,
        ): Intent {
            val langTag = language.bcp47Tag ?: Locale.getDefault().toLanguageTag()
            return Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
                putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1)
                putExtra(RecognizerIntent.EXTRA_LANGUAGE, langTag)
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_PREFERENCE, langTag)
                // Only prefer offline when backed by an on-device recognizer; forcing
                // EXTRA_PREFER_OFFLINE on the default/cloud fallback path can stall streaming
                // partial results until stopListening() is called.
                if (preferOffline) {
                    putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true)
                }
                if (hotwords.isNotEmpty() && sdkInt >= Build.VERSION_CODES.TIRAMISU) {
                    putStringArrayListExtra(RecognizerIntent.EXTRA_BIASING_STRINGS, ArrayList(hotwords))
                }
            }
        }
    }

    private fun destroyRecognizerLocked() {
        val sr = recognizer
        recognizer = null
        if (sr != null) {
            runCatching { sr.destroy() }
        }
    }

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }
}
