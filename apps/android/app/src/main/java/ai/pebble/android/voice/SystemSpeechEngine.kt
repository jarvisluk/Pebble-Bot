package ai.pebble.android.voice

import android.content.Context
import android.content.Intent
import android.media.AudioFormat
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.util.Locale

class SystemSpeechEngine(
    context: Context,
    private val tailFlushMs: Long = DEFAULT_TAIL_FLUSH_MS,
    private val finalizeTimeoutMs: Long = DEFAULT_FINALIZE_TIMEOUT_MS,
) : VoiceRecognitionEngine {
    private val appContext = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private var recognizer: SpeechRecognizer? = null
    private var recognizerIsOnDevice: Boolean = false
    private var isListeningActive: Boolean = false
    private var isReadyForSpeech: Boolean = false
    private var pendingStopAfterReady: Boolean = false
    private var activeListener: VoiceEngineListener? = null
    private var lastPartialText: String = ""
    private var stoppedManually: Boolean = false
    private var sessionToken: Long = 0L

    private var tailFlushRunnable: Runnable? = null
    private var finalizeWatchdogRunnable: Runnable? = null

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

    /**
     * Pre-binds an idle [SpeechRecognizer] instance on the main thread so the first
     * touch-down dictation skips Android RecognitionService IPC bind latency.
     */
    /**
     * Attempts to transcribe a saved 16 kHz mono PCM16 WAV file using Android 13+
     * [RecognizerIntent.EXTRA_AUDIO_SOURCE]. Returns null cleanly on Android < 13 or
     * when the device's RecognitionService does not support file-backed audio input.
     */
    suspend fun transcribeAudioFile(
        wavFile: File,
        language: VoiceLanguage,
        hotwords: List<String>,
        timeoutMs: Long = 20_000L,
    ): String? {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return null
        if (!wavFile.isFile || wavFile.length() <= 44L) return null

        val pcmTempFile = runCatching {
            val wavBytes = wavFile.readBytes()
            if (wavBytes.size <= 44) return null
            val tmp = File(appContext.cacheDir, "pebble-sys-asr-${System.nanoTime()}.pcm")
            tmp.outputStream().use { out ->
                out.write(wavBytes, 44, wavBytes.size - 44)
            }
            tmp
        }.getOrNull() ?: return null

        val result = CompletableDeferred<String?>()
        var pfd: ParcelFileDescriptor? = null
        var fileRecognizer: SpeechRecognizer? = null

        try {
            pfd = ParcelFileDescriptor.open(pcmTempFile, ParcelFileDescriptor.MODE_READ_ONLY)
            val audioPfd = pfd
            runOnMain {
                val created = createBestRecognizer()
                if (created == null) {
                    result.complete(null)
                    return@runOnMain
                }
                fileRecognizer = created.recognizer
                created.recognizer.setRecognitionListener(object : RecognitionListener {
                    private var latestPartial = ""
                    override fun onReadyForSpeech(params: Bundle?) = Unit
                    override fun onBeginningOfSpeech() = Unit
                    override fun onRmsChanged(rmsdB: Float) = Unit
                    override fun onBufferReceived(buffer: ByteArray?) = Unit
                    override fun onEndOfSpeech() = Unit
                    override fun onPartialResults(partialResults: Bundle?) {
                        val p = partialResults?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                            ?.firstOrNull()?.trim().orEmpty()
                        if (p.isNotEmpty()) latestPartial = p
                    }
                    override fun onResults(results: Bundle?) {
                        val best = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                            ?.firstOrNull()?.trim().orEmpty()
                            .ifEmpty { latestPartial }
                        result.complete(best.ifBlank { null })
                    }
                    override fun onError(error: Int) {
                        result.complete(latestPartial.ifBlank { null })
                    }
                    override fun onEvent(eventType: Int, params: Bundle?) = Unit
                })
                val intent = buildRecognitionIntent(
                    language = language,
                    hotwords = hotwords,
                    preferOffline = created.isOnDevice,
                ).apply {
                    putExtra(RecognizerIntent.EXTRA_AUDIO_SOURCE, audioPfd)
                    putExtra(RecognizerIntent.EXTRA_AUDIO_SOURCE_CHANNEL_COUNT, 1)
                    putExtra(RecognizerIntent.EXTRA_AUDIO_SOURCE_ENCODING, AudioFormat.ENCODING_PCM_16BIT)
                    putExtra(RecognizerIntent.EXTRA_AUDIO_SOURCE_SAMPLING_RATE, 16_000)
                }
                runCatching {
                    created.recognizer.startListening(intent)
                }.onFailure {
                    result.complete(null)
                }
            }
            return withTimeoutOrNull(timeoutMs) { result.await() }
        } catch (_: Throwable) {
            return null
        } finally {
            runOnMain {
                runCatching { fileRecognizer?.cancel() }
                runCatching { fileRecognizer?.destroy() }
            }
            runCatching { pfd?.close() }
            runCatching { pcmTempFile.delete() }
        }
    }

    override fun prewarm() {
        runOnMain {
            if (isListeningActive || recognizer != null) return@runOnMain
            val created = createBestRecognizer() ?: return@runOnMain
            recognizer = created.recognizer
            recognizerIsOnDevice = created.isOnDevice
        }
    }

    override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
        runOnMain {
            cancelPendingTimersLocked()
            if (isListeningActive) {
                runCatching { recognizer?.cancel() }
                destroyRecognizerLocked()
            }
            sessionToken += 1L
            val token = sessionToken
            activeListener = listener
            lastPartialText = ""
            stoppedManually = false
            isReadyForSpeech = false
            pendingStopAfterReady = false

            val sr: SpeechRecognizer
            val isOnDevice: Boolean
            val warm = recognizer
            if (warm != null) {
                sr = warm
                isOnDevice = recognizerIsOnDevice
            } else {
                val created = createBestRecognizer()
                if (created == null) {
                    activeListener = null
                    listener.onError(
                        code = VoiceEngineErrorCode.UNAVAILABLE,
                        message = "System speech recognition is not available on this device.",
                        recoverable = false,
                    )
                    return@runOnMain
                }
                sr = created.recognizer
                isOnDevice = created.isOnDevice
                recognizer = sr
                recognizerIsOnDevice = isOnDevice
            }

            isListeningActive = true
            sr.setRecognitionListener(object : RecognitionListener {
                override fun onReadyForSpeech(params: Bundle?) {
                    if (token != sessionToken) return
                    isReadyForSpeech = true
                    activeListener?.onReady()
                    if (pendingStopAfterReady) {
                        pendingStopAfterReady = false
                        scheduleTailStopLocked(token)
                    }
                }

                override fun onBeginningOfSpeech() = Unit

                override fun onRmsChanged(rmsdB: Float) {
                    if (token != sessionToken) return
                    // Android RMS typically ranges from -2 dB (silence) to ~10 dB (loud speech).
                    val normalized = ((rmsdB + 2f) / 12f).coerceIn(0f, 1f)
                    activeListener?.onAudioLevel(normalized)
                }

                override fun onBufferReceived(buffer: ByteArray?) = Unit

                override fun onEndOfSpeech() = Unit

                override fun onError(error: Int) {
                    if (token != sessionToken) return
                    cancelPendingTimersLocked()
                    isListeningActive = false
                    isReadyForSpeech = false
                    pendingStopAfterReady = false
                    val l = activeListener ?: return
                    activeListener = null
                    when (error) {
                        SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS ->
                            l.onError(VoiceEngineErrorCode.PERMISSION_DENIED, "Microphone permission denied.", recoverable = false)
                        SpeechRecognizer.ERROR_NO_MATCH,
                        SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> {
                            if (lastPartialText.isNotBlank()) {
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
                    if (token != sessionToken) return
                    cancelPendingTimersLocked()
                    isListeningActive = false
                    isReadyForSpeech = false
                    pendingStopAfterReady = false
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
                    // Destroy completed recognizer and asynchronously pre-warm a fresh one for the next turn.
                    destroyRecognizerLocked()
                    mainHandler.post { prewarm() }
                }

                override fun onPartialResults(partialResults: Bundle?) {
                    if (token != sessionToken) return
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
                preferOffline = isOnDevice,
            )
            runCatching {
                sr.startListening(intent)
            }.onFailure { err ->
                isListeningActive = false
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
            if (!isListeningActive) return@runOnMain
            stoppedManually = true
            val token = sessionToken
            if (!isReadyForSpeech) {
                // User released very quickly during cold start: wait briefly for onReadyForSpeech
                // so Android's recognizer finishes opening the mic and captures the utterance.
                pendingStopAfterReady = true
                scheduleFinalizeWatchdogLocked(token, delayMs = finalizeTimeoutMs + 600L)
            } else {
                scheduleTailStopLocked(token)
            }
        }
    }

    override fun cancel() {
        runOnMain {
            sessionToken += 1L
            cancelPendingTimersLocked()
            activeListener = null
            lastPartialText = ""
            stoppedManually = false
            isListeningActive = false
            isReadyForSpeech = false
            pendingStopAfterReady = false
            runCatching { recognizer?.cancel() }
            destroyRecognizerLocked()
        }
    }

    override fun release() {
        runOnMain {
            sessionToken += 1L
            cancelPendingTimersLocked()
            activeListener = null
            isListeningActive = false
            isReadyForSpeech = false
            pendingStopAfterReady = false
            destroyRecognizerLocked()
        }
    }

    private fun scheduleTailStopLocked(token: Long) {
        tailFlushRunnable?.let { mainHandler.removeCallbacks(it) }
        val r = Runnable {
            tailFlushRunnable = null
            if (token != sessionToken || !isListeningActive) return@Runnable
            runCatching { recognizer?.stopListening() }
            scheduleFinalizeWatchdogLocked(token, delayMs = finalizeTimeoutMs)
        }
        tailFlushRunnable = r
        if (tailFlushMs > 0L) {
            mainHandler.postDelayed(r, tailFlushMs)
        } else {
            r.run()
        }
    }

    private fun scheduleFinalizeWatchdogLocked(token: Long, delayMs: Long) {
        finalizeWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
        val w = Runnable {
            finalizeWatchdogRunnable = null
            if (token != sessionToken || !isListeningActive) return@Runnable
            isListeningActive = false
            val l = activeListener ?: return@Runnable
            activeListener = null
            val partial = lastPartialText.trim()
            destroyRecognizerLocked()
            if (partial.isNotEmpty()) {
                l.onFinalText(partial)
            } else {
                l.onError(VoiceEngineErrorCode.NO_SPEECH, "No speech detected.", recoverable = false)
            }
        }
        finalizeWatchdogRunnable = w
        mainHandler.postDelayed(w, delayMs.coerceAtLeast(200L))
    }

    private fun cancelPendingTimersLocked() {
        tailFlushRunnable?.let { mainHandler.removeCallbacks(it) }
        tailFlushRunnable = null
        finalizeWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
        finalizeWatchdogRunnable = null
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
        const val DEFAULT_TAIL_FLUSH_MS = 200L
        const val DEFAULT_FINALIZE_TIMEOUT_MS = 2_500L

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
                putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_MINIMUM_LENGTH_MILLIS, 1500L)
                putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_COMPLETE_SILENCE_LENGTH_MILLIS, 1500L)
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
        recognizerIsOnDevice = false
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
