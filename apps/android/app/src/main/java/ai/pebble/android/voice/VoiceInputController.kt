package ai.pebble.android.voice

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout

sealed interface VoiceInputUiState {
    data object Idle : VoiceInputUiState

    data class Listening(
        val engine: VoiceEngineMode,
        val partialText: String = "",
        val audioLevel: Float = 0f,
        val willCancel: Boolean = false,
        val usedFallback: Boolean = false,
        val fallbackNotice: String? = null,
        val recordingMode: VoiceRecordingMode = VoiceRecordingMode.HOLD_TO_TALK,
    ) : VoiceInputUiState

    data class Transcribing(
        val engine: VoiceEngineMode,
        val partialText: String = "",
        val usedFallback: Boolean = false,
    ) : VoiceInputUiState

    data class Polishing(
        val rawText: String,
    ) : VoiceInputUiState

    data class Error(
        val code: String,
        val message: String,
        val needsPermissionSettings: Boolean = false,
    ) : VoiceInputUiState
}

class VoiceInputController(
    private val settingsProvider: () -> VoiceSettings,
    private val systemEngine: VoiceRecognitionEngine,
    private val localEngine: VoiceRecognitionEngine,
    private val customApiEngine: VoiceRecognitionEngine? = null,
    private val hasAudioPermission: () -> Boolean,
    private val onRequestAudioPermission: () -> Unit,
    private val onCommitText: (text: String, autoSend: Boolean) -> Unit,
    private val onPolishReplacement: ((rawText: String, polishedText: String) -> Unit)? = null,
    private val fallbackNoticeText: () -> String = { "Local model unavailable; switched to system speech recognition." },
    private val customApiFallbackNoticeText: () -> String = { "Custom ASR unavailable; switched to system speech recognition." },
    private val permissionRequiredText: () -> String = { "Microphone permission is required for voice input." },
    private val noSpeechText: () -> String = { "No speech detected" },
    private val polishTranscript: (suspend (text: String, language: String, hotwords: List<String>) -> String)? = null,
    private val polishFallbackNoticeText: () -> String = { "Background polish unavailable; inserted original transcript." },
    private val onPolishFallback: ((String) -> Unit)? = null,
    private val hotwordsProvider: () -> List<String> = { emptyList() },
    private val coroutineScope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined),
    private val polishTimeoutMs: Long = DEFAULT_POLISH_TIMEOUT_MS,
    private val allowLegacyLocalEngine: Boolean = true,
) {
    private val _state = MutableStateFlow<VoiceInputUiState>(VoiceInputUiState.Idle)
    val state: StateFlow<VoiceInputUiState> = _state.asStateFlow()

    // High-frequency mic RMS updates (~10-20 Hz) are kept separate from _state so
    // ChatComposer and VoiceRecordingHud do not recompose on every audio frame.
    private val _audioLevel = MutableStateFlow(0f)
    val audioLevel: StateFlow<Float> = _audioLevel.asStateFlow()

    private val _isPolishingInBackground = MutableStateFlow(false)
    val isPolishingInBackground: StateFlow<Boolean> = _isPolishingInBackground.asStateFlow()

    private var activeEngine: VoiceRecognitionEngine? = null
    private var polishJob: Job? = null
    private var backgroundPolishJob: Job? = null
    private var backgroundPolishGeneration: Long = 0L
    private var usedFallbackInSession: Boolean = false
    private var sessionFallbackNotice: String? = null
    private var activeSessionId: Long = 0L
    private var pendingRecordingMode: VoiceRecordingMode = VoiceRecordingMode.LOCKED_TAP
    private var hasPrewarmed: Boolean = false

    val isBusy: Boolean
        get() = _state.value !is VoiceInputUiState.Idle && _state.value !is VoiceInputUiState.Error

    fun prewarmIfAuthorized() {
        if (hasPrewarmed || isBusy || !hasAudioPermission()) return
        hasPrewarmed = true
        systemEngine.prewarm()
    }

    fun start(
        skipPermissionRequest: Boolean = false,
        mode: VoiceRecordingMode = VoiceRecordingMode.LOCKED_TAP,
    ) {
        pendingRecordingMode = mode
        if (!hasAudioPermission()) {
            if (skipPermissionRequest) {
                _state.value = VoiceInputUiState.Error(
                    code = VoiceEngineErrorCode.PERMISSION_DENIED,
                    message = permissionRequiredText(),
                    needsPermissionSettings = true,
                )
            } else {
                onRequestAudioPermission()
            }
            return
        }

        val settings = settingsProvider()
        val effectiveMode = if (settings.engineMode == VoiceEngineMode.LOCAL && !allowLegacyLocalEngine) {
            VoiceEngineMode.SYSTEM
        } else {
            settings.engineMode
        }

        when (effectiveMode) {
            VoiceEngineMode.CUSTOM_API -> {
                if (customApiEngine != null) {
                    startEngine(
                        engine = customApiEngine,
                        language = settings.language,
                        recordingMode = mode,
                        allowFallbackToSystem = settings.autoFallbackToSystem,
                        isFallback = false,
                        fallbackTextProvider = customApiFallbackNoticeText,
                    )
                } else if (settings.autoFallbackToSystem) {
                    startEngine(
                        engine = systemEngine,
                        language = settings.language,
                        recordingMode = mode,
                        allowFallbackToSystem = false,
                        isFallback = true,
                        fallbackTextProvider = customApiFallbackNoticeText,
                    )
                } else {
                    _state.value = VoiceInputUiState.Error(
                        code = VoiceEngineErrorCode.UNAVAILABLE,
                        message = customApiFallbackNoticeText(),
                    )
                }
            }
            VoiceEngineMode.LOCAL -> {
                startEngine(
                    engine = localEngine,
                    language = settings.language,
                    recordingMode = mode,
                    allowFallbackToSystem = settings.autoFallbackToSystem,
                    isFallback = false,
                    fallbackTextProvider = fallbackNoticeText,
                )
            }
            VoiceEngineMode.SYSTEM -> {
                startEngine(
                    engine = systemEngine,
                    language = settings.language,
                    recordingMode = mode,
                    allowFallbackToSystem = false,
                    isFallback = false,
                    fallbackTextProvider = fallbackNoticeText,
                )
            }
        }
    }

    fun onPermissionResult(granted: Boolean, permanentlyDenied: Boolean = false) {
        if (granted) {
            start(skipPermissionRequest = true, mode = pendingRecordingMode)
        } else {
            _state.value = VoiceInputUiState.Error(
                code = VoiceEngineErrorCode.PERMISSION_DENIED,
                message = permissionRequiredText(),
                needsPermissionSettings = permanentlyDenied,
            )
        }
    }

    fun setRecordingMode(mode: VoiceRecordingMode) {
        val current = _state.value
        if (current is VoiceInputUiState.Listening && current.recordingMode != mode) {
            _state.value = current.copy(
                recordingMode = mode,
                willCancel = if (mode == VoiceRecordingMode.LOCKED_TAP) false else current.willCancel,
            )
        }
    }

    fun setWillCancel(willCancel: Boolean) {
        val current = _state.value
        if (current is VoiceInputUiState.Listening && current.willCancel != willCancel) {
            _state.value = current.copy(willCancel = willCancel)
        }
    }

    fun stopAndCommit() {
        val current = _state.value
        if (current is VoiceInputUiState.Listening) {
            if (current.willCancel) {
                cancel()
                return
            }
            _audioLevel.value = 0f
            _state.value = VoiceInputUiState.Transcribing(
                engine = current.engine,
                partialText = current.partialText,
                usedFallback = current.usedFallback,
            )
            activeEngine?.stop()
        }
    }

    fun cancelBackgroundPolish() {
        backgroundPolishGeneration += 1L
        backgroundPolishJob?.cancel()
        backgroundPolishJob = null
        _isPolishingInBackground.value = false
    }

    fun cancel() {
        activeSessionId += 1L
        polishJob?.cancel()
        polishJob = null
        cancelBackgroundPolish()
        val eng = activeEngine
        activeEngine = null
        eng?.cancel()
        usedFallbackInSession = false
        sessionFallbackNotice = null
        _audioLevel.value = 0f
        _state.value = VoiceInputUiState.Idle
    }

    fun dismissError() {
        if (_state.value is VoiceInputUiState.Error) {
            _state.value = VoiceInputUiState.Idle
        }
    }

    fun release() {
        activeSessionId += 1L
        polishJob?.cancel()
        polishJob = null
        cancelBackgroundPolish()
        activeEngine = null
        systemEngine.release()
        localEngine.release()
        customApiEngine?.release()
        _audioLevel.value = 0f
        _state.value = VoiceInputUiState.Idle
    }

    private fun startEngine(
        engine: VoiceRecognitionEngine,
        language: VoiceLanguage,
        recordingMode: VoiceRecordingMode,
        allowFallbackToSystem: Boolean,
        isFallback: Boolean,
        fallbackTextProvider: () -> String = fallbackNoticeText,
    ) {
        activeEngine?.cancel()
        activeEngine = engine
        usedFallbackInSession = isFallback
        sessionFallbackNotice = if (isFallback) fallbackTextProvider() else null

        val sessionId = ++activeSessionId
        _audioLevel.value = 0f
        _state.value = VoiceInputUiState.Listening(
            engine = engine.kind,
            partialText = "",
            audioLevel = 0f,
            willCancel = false,
            usedFallback = usedFallbackInSession,
            fallbackNotice = sessionFallbackNotice,
            recordingMode = recordingMode,
        )

        val hotwords = hotwordsProvider()
        engine.start(
            language = language,
            hotwords = hotwords,
            listener = object : VoiceEngineListener {
                override fun onReady() {
                    if (sessionId != activeSessionId) return
                    val cur = _state.value
                    if (cur is VoiceInputUiState.Listening) {
                        _state.value = cur.copy(engine = engine.kind)
                    }
                }

                override fun onAudioLevel(level: Float) {
                    if (sessionId != activeSessionId) return
                    if (_state.value is VoiceInputUiState.Listening) {
                        val clamped = if (level.isNaN()) 0f else level.coerceIn(0f, 1f)
                        if (clamped != _audioLevel.value) {
                            _audioLevel.value = clamped
                        }
                    }
                }

                override fun onPartialText(text: String) {
                    if (sessionId != activeSessionId) return
                    val cur = _state.value
                    if (cur is VoiceInputUiState.Listening && cur.partialText != text) {
                        _state.value = cur.copy(partialText = text)
                    } else if (cur is VoiceInputUiState.Transcribing && cur.partialText != text) {
                        _state.value = cur.copy(partialText = text)
                    }
                }

                override fun onFinalText(text: String) {
                    if (sessionId != activeSessionId) return
                    activeEngine = null
                    _audioLevel.value = 0f
                    val cleaned = text.trim()
                    if (cleaned.isEmpty()) {
                        _state.value = VoiceInputUiState.Error(
                            code = VoiceEngineErrorCode.NO_SPEECH,
                            message = noSpeechText(),
                        )
                        return
                    }
                    val currentSettings = settingsProvider()
                    val polisher = polishTranscript
                    if (currentSettings.polishEnabled && polisher != null) {
                        val replacementHandler = onPolishReplacement
                        if (!currentSettings.autoSendAfterDictate && replacementHandler != null) {
                            // Non-blocking fast path: commit raw text to composer immediately at 0ms,
                            // return to Idle so user can edit/send, and polish asynchronously in background.
                            _state.value = VoiceInputUiState.Idle
                            onCommitText(cleaned, false)
                            backgroundPolishJob?.cancel()
                            val polishGen = ++backgroundPolishGeneration
                            _isPolishingInBackground.value = true
                            backgroundPolishJob = coroutineScope.launch {
                                try {
                                    val polished = withTimeout(polishTimeoutMs) {
                                        polisher(cleaned, currentSettings.language.storageKey, hotwordsProvider())
                                    }.trim()
                                    if (polishGen != backgroundPolishGeneration) return@launch
                                    if (polished.isNotEmpty() && polished != cleaned) {
                                        replacementHandler(cleaned, polished)
                                    }
                                } catch (e: CancellationException) {
                                    throw e
                                } catch (_: Throwable) {
                                    if (polishGen != backgroundPolishGeneration) return@launch
                                    onPolishFallback?.invoke(polishFallbackNoticeText())
                                } finally {
                                    if (polishGen == backgroundPolishGeneration) {
                                        backgroundPolishJob = null
                                        _isPolishingInBackground.value = false
                                    }
                                }
                            }
                            return
                        }

                        // Blocking path (explicit autoSendAfterDictate or legacy callers without backfill).
                        _state.value = VoiceInputUiState.Polishing(rawText = cleaned)
                        polishJob?.cancel()
                        val effectiveTimeoutMs = if (currentSettings.autoSendAfterDictate) {
                            minOf(polishTimeoutMs, AUTO_SEND_POLISH_TIMEOUT_MS)
                        } else {
                            polishTimeoutMs
                        }
                        polishJob = coroutineScope.launch {
                            val finalText = try {
                                val polished = withTimeout(effectiveTimeoutMs) {
                                    polisher(cleaned, currentSettings.language.storageKey, hotwordsProvider())
                                }
                                polished.trim().ifEmpty { cleaned }
                            } catch (_: TimeoutCancellationException) {
                                if (sessionId != activeSessionId) return@launch
                                onPolishFallback?.invoke(polishFallbackNoticeText())
                                cleaned
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Throwable) {
                                if (sessionId != activeSessionId) return@launch
                                onPolishFallback?.invoke(polishFallbackNoticeText())
                                cleaned
                            }
                            if (sessionId != activeSessionId) return@launch
                            polishJob = null
                            _state.value = VoiceInputUiState.Idle
                            onCommitText(finalText, settingsProvider().autoSendAfterDictate)
                        }
                    } else {
                        _state.value = VoiceInputUiState.Idle
                        onCommitText(cleaned, currentSettings.autoSendAfterDictate)
                    }
                }

                override fun onError(code: String, message: String, recoverable: Boolean) {
                    if (sessionId != activeSessionId) return
                    if (allowFallbackToSystem && !isFallback && (engine.kind == VoiceEngineMode.LOCAL || engine.kind == VoiceEngineMode.CUSTOM_API) && recoverable) {
                        startEngine(
                            engine = systemEngine,
                            language = language,
                            recordingMode = recordingMode,
                            allowFallbackToSystem = false,
                            isFallback = true,
                            fallbackTextProvider = fallbackTextProvider,
                        )
                        return
                    }
                    activeEngine = null
                    _audioLevel.value = 0f
                    _state.value = VoiceInputUiState.Error(
                        code = code,
                        message = if (code == VoiceEngineErrorCode.NO_SPEECH) noSpeechText() else message,
                        needsPermissionSettings = code == VoiceEngineErrorCode.PERMISSION_DENIED,
                    )
                }
            },
        )
    }

    companion object {
        const val DEFAULT_POLISH_TIMEOUT_MS = 15_000L
        const val AUTO_SEND_POLISH_TIMEOUT_MS = 5_000L
    }
}
