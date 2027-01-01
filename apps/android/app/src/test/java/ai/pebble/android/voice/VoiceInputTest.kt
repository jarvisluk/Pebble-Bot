package ai.pebble.android.voice

import ai.pebble.android.data.VoiceASRConfig
import ai.pebble.android.data.VoicePolishModelConfig
import ai.pebble.android.data.VoicePolishResult
import ai.pebble.android.data.VoiceTranscribeResult
import android.content.SharedPreferences
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

private class FakeVoiceEngine(
    override val kind: VoiceEngineMode,
    override val isAvailable: Boolean = true,
) : VoiceRecognitionEngine {
    var startCalls: Int = 0
    var stopCalls: Int = 0
    var cancelCalls: Int = 0
    var lastLanguage: VoiceLanguage? = null
    var lastHotwords: List<String> = emptyList()
    var listener: VoiceEngineListener? = null
    var failOnStart: Triple<String, String, Boolean>? = null

    override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
        startCalls += 1
        lastLanguage = language
        lastHotwords = hotwords
        this.listener = listener
        failOnStart?.let { (code, msg, recoverable) ->
            listener.onError(code, msg, recoverable)
        }
    }

    override fun stop() {
        stopCalls += 1
    }

    override fun cancel() {
        cancelCalls += 1
    }

    override fun release() {
        cancelCalls += 1
    }
}

private class InMemorySharedPreferences : SharedPreferences {
    private val map = linkedMapOf<String, Any?>()

    override fun getAll(): MutableMap<String, *> = map.toMutableMap()
    override fun getString(key: String?, defValue: String?): String? = (map[key] as? String) ?: defValue
    @Suppress("UNCHECKED_CAST")
    override fun getStringSet(key: String?, defValues: MutableSet<String>?): MutableSet<String>? =
        (map[key] as? MutableSet<String>) ?: defValues
    override fun getInt(key: String?, defValue: Int): Int = (map[key] as? Int) ?: defValue
    override fun getLong(key: String?, defValue: Long): Long = (map[key] as? Long) ?: defValue
    override fun getFloat(key: String?, defValue: Float): Float = (map[key] as? Float) ?: defValue
    override fun getBoolean(key: String?, defValue: Boolean): Boolean = (map[key] as? Boolean) ?: defValue
    override fun contains(key: String?): Boolean = map.containsKey(key)
    override fun edit(): SharedPreferences.Editor = EditorImpl()
    override fun registerOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) = Unit
    override fun unregisterOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) = Unit

    private inner class EditorImpl : SharedPreferences.Editor {
        private val pending = linkedMapOf<String, Any?>()
        private var clearAll = false

        override fun putString(key: String?, value: String?): SharedPreferences.Editor = apply { if (key != null) pending[key] = value }
        override fun putStringSet(key: String?, values: MutableSet<String>?): SharedPreferences.Editor = apply { if (key != null) pending[key] = values }
        override fun putInt(key: String?, value: Int): SharedPreferences.Editor = apply { if (key != null) pending[key] = value }
        override fun putLong(key: String?, value: Long): SharedPreferences.Editor = apply { if (key != null) pending[key] = value }
        override fun putFloat(key: String?, value: Float): SharedPreferences.Editor = apply { if (key != null) pending[key] = value }
        override fun putBoolean(key: String?, value: Boolean): SharedPreferences.Editor = apply { if (key != null) pending[key] = value }
        override fun remove(key: String?): SharedPreferences.Editor = apply { if (key != null) pending[key] = null }
        override fun clear(): SharedPreferences.Editor = apply { clearAll = true }

        override fun commit(): Boolean {
            apply()
            return true
        }

        override fun apply() {
            if (clearAll) map.clear()
            for ((k, v) in pending) {
                if (v == null) map.remove(k) else map[k] = v
            }
        }
    }
}

class VoiceInputTest {

    @Test
    fun modelCatalog_gatesByRamAndStorage() {
        val midRange8Gb = DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 8.0, freeStorageGb = 1.5, isArm64 = true)
        assertEquals(
            VoiceModelAvailability.Available,
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.SENSE_VOICE_SMALL_INT8, midRange8Gb),
        )
        assertTrue(
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.QWEN3_ASR_06B_Q4, midRange8Gb)
                is VoiceModelAvailability.UnsupportedRam,
        )

        val lowDisk = DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 0.5, isArm64 = true)
        assertTrue(
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.SENSE_VOICE_SMALL_INT8, lowDisk)
                is VoiceModelAvailability.LowDisk,
        )
        assertTrue(
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.QWEN3_ASR_06B_Q4, lowDisk)
                is VoiceModelAvailability.LowDisk,
        )

        val flagship16Gb = DeviceVoiceCapabilities(apiLevel = 35, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true)
        assertEquals(
            VoiceModelAvailability.Available,
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.SENSE_VOICE_SMALL_INT8, flagship16Gb),
        )
        assertEquals(
            VoiceModelAvailability.Available,
            VoiceModelCatalog.evaluateAvailability(VoiceModelCatalog.QWEN3_ASR_06B_Q4, flagship16Gb),
        )
    }

    @Test
    fun voiceSettings_persistsRoundTripInSharedPreferences() {
        val prefs = InMemorySharedPreferences()
        val store = VoiceSettingsStore(prefs)
        assertEquals(VoiceEngineMode.SYSTEM, store.current.engineMode)
        assertEquals(VoiceLanguage.AUTO, store.current.language)
        assertTrue(store.current.autoFallbackToSystem)
        assertTrue(store.current.unfocusedLongPressEnabled)
        assertFalse(store.current.autoSendAfterDictate)
        assertFalse(store.current.polishEnabled)
        assertEquals("", store.current.customVocabularyRaw)

        val updated = VoiceSettings(
            engineMode = VoiceEngineMode.LOCAL,
            selectedLocalModelId = VoiceModelCatalog.QWEN3_ASR_06B_ID,
            language = VoiceLanguage.ZH,
            autoFallbackToSystem = false,
            unfocusedLongPressEnabled = false,
            autoSendAfterDictate = true,
            polishEnabled = true,
            customVocabularyRaw = "Pebble Hub, CoreML\nQwen3-ASR",
        )
        store.save(updated)

        val reloaded = VoiceSettingsStore(prefs)
        assertEquals(updated, reloaded.current)
        assertEquals(listOf("Pebble Hub", "CoreML", "Qwen3-ASR"), reloaded.current.customVocabularyTerms())
    }

    @Test
    fun parseCustomVocabularyTerms_splitsTrimsDedupsTruncatesAndCaps() {
        val longTerm = "A".repeat(120)
        val raw = "  Pebble Hub , CoreML，Qwen3-ASR、VoicePolishModel;pebble hub；\r\n\n   \n$longTerm,COREML"
        val parsed = parseCustomVocabularyTerms(raw)
        assertEquals(
            listOf(
                "Pebble Hub",
                "CoreML",
                "Qwen3-ASR",
                "VoicePolishModel",
                "A".repeat(MAX_CUSTOM_VOCABULARY_TERM_LENGTH),
            ),
            parsed,
        )

        val manyRaw = (1..80).joinToString("\n") { "Term$it" }
        val capped = parseCustomVocabularyTerms(manyRaw)
        assertEquals(MAX_CUSTOM_VOCABULARY_TERMS, capped.size)
        assertEquals("Term1", capped.first())
        assertEquals("Term64", capped.last())
    }

    @Test
    fun mergeVoiceHotwords_placesCustomFirstDedupsAndCaps() {
        val custom = listOf("Pebble Hub", "Qwen3-ASR", "  CoreML  ", "")
        val contextual = listOf("pebble hub", "AlphaBot", "coreml", "BetaBot")
        val merged = mergeVoiceHotwords(custom = custom, contextual = contextual)
        assertEquals(listOf("Pebble Hub", "Qwen3-ASR", "CoreML", "AlphaBot", "BetaBot"), merged)

        val capped = mergeVoiceHotwords(
            custom = (1..50).map { "Custom$it" },
            contextual = (1..30).map { "Ctx$it" },
        )
        assertEquals(MAX_CUSTOM_VOCABULARY_TERMS, capped.size)
        assertEquals("Custom1", capped.first())
        assertEquals("Custom50", capped[49])
        assertEquals("Ctx1", capped[50])
        assertEquals("Ctx14", capped.last())
    }

    @Test
    fun controller_forwardsMergedHotwordsToPolishCallback() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        var receivedHotwords: List<String>? = null
        var committedText: String? = null
        val settings = VoiceSettings(
            engineMode = VoiceEngineMode.SYSTEM,
            polishEnabled = true,
            customVocabularyRaw = "Pebble Hub, Qwen3-ASR\nCoreML",
        )

        val controller = VoiceInputController(
            settingsProvider = { settings },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committedText = text },
            polishTranscript = { text, _, hotwords ->
                receivedHotwords = hotwords
                "polished:$text"
            },
            hotwordsProvider = {
                mergeVoiceHotwords(
                    custom = settings.customVocabularyTerms(),
                    contextual = listOf("qwen3-asr", "PebbleBot"),
                )
            },
        )

        controller.start()
        system.listener?.onFinalText("hello pebble")

        assertEquals(listOf("Pebble Hub", "Qwen3-ASR", "CoreML", "PebbleBot"), system.lastHotwords)
        assertEquals(listOf("Pebble Hub", "Qwen3-ASR", "CoreML", "PebbleBot"), receivedHotwords)
        assertEquals("polished:hello pebble", committedText)
    }

    @Test
    fun controller_systemEngineHappyPathAndCommit() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        var committedText: String? = null
        var committedAutoSend = false

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, autoSendAfterDictate = true) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, autoSend ->
                committedText = text
                committedAutoSend = autoSend
            },
        )

        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        controller.start()
        val listening = controller.state.value as VoiceInputUiState.Listening
        assertEquals(VoiceEngineMode.SYSTEM, listening.engine)

        system.listener?.onAudioLevel(0.6f)
        system.listener?.onPartialText("hello peb")
        val updated = controller.state.value as VoiceInputUiState.Listening
        assertEquals(0.6f, controller.audioLevel.value, 0.001f)
        assertEquals("hello peb", updated.partialText)

        controller.stopAndCommit()
        assertTrue(controller.state.value is VoiceInputUiState.Transcribing)
        assertEquals(1, system.stopCalls)

        system.listener?.onFinalText("hello pebble")
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("hello pebble", committedText)
        assertTrue(committedAutoSend)
    }

    @Test
    fun controller_localErrorAutoFallsBackToSystemWhenEnabled() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL).apply {
            failOnStart = Triple(VoiceEngineErrorCode.MODEL_NOT_INSTALLED, "Not downloaded", true)
        }

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.LOCAL, autoFallbackToSystem = true) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
        )

        controller.start()
        assertEquals(1, local.startCalls)
        assertEquals(1, system.startCalls)
        val state = controller.state.value as VoiceInputUiState.Listening
        assertEquals(VoiceEngineMode.SYSTEM, state.engine)
        assertTrue(state.usedFallback)
        assertNotNull(state.fallbackNotice)
    }

    @Test
    fun controller_localErrorSurfacesWhenFallbackDisabled() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL).apply {
            failOnStart = Triple(VoiceEngineErrorCode.MODEL_NOT_INSTALLED, "Model missing", true)
        }

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.LOCAL, autoFallbackToSystem = false) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
        )

        controller.start()
        assertEquals(1, local.startCalls)
        assertEquals(0, system.startCalls)
        val err = controller.state.value as VoiceInputUiState.Error
        assertEquals(VoiceEngineErrorCode.MODEL_NOT_INSTALLED, err.code)
        assertEquals("Model missing", err.message)
    }

    @Test
    fun controller_cancelAndSlideToCancelDoNotCommit() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        var committed = false

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> committed = true },
        )

        controller.start()
        controller.setWillCancel(true)
        assertTrue((controller.state.value as VoiceInputUiState.Listening).willCancel)

        controller.stopAndCommit()
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals(1, system.cancelCalls)
        assertFalse(committed)
    }

    @Test
    fun controller_requestsPermissionWhenMissing() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        var permissionRequested = 0

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { false },
            onRequestAudioPermission = { permissionRequested += 1 },
            onCommitText = { _, _ -> },
        )

        controller.start()
        assertEquals(1, permissionRequested)
        assertEquals(0, system.startCalls)
        assertEquals(VoiceInputUiState.Idle, controller.state.value)

        controller.onPermissionResult(granted = false, permanentlyDenied = true)
        val err = controller.state.value as VoiceInputUiState.Error
        assertEquals(VoiceEngineErrorCode.PERMISSION_DENIED, err.code)
        assertTrue(err.needsPermissionSettings)
    }

    @Test
    fun controller_polishEnabledTransitionsThroughPolishingAndCommitsPolishedText() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        var committedText: String? = null
        var committedAutoSend = false
        var receivedLanguage: String? = null
        val gate = CompletableDeferred<String>()

        val controller = VoiceInputController(
            settingsProvider = {
                VoiceSettings(
                    engineMode = VoiceEngineMode.SYSTEM,
                    language = VoiceLanguage.ZH,
                    autoSendAfterDictate = true,
                    polishEnabled = true,
                )
            },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, autoSend ->
                committedText = text
                committedAutoSend = autoSend
            },
            polishTranscript = { _, lang, _ ->
                receivedLanguage = lang
                gate.await()
            },
        )

        controller.start()
        system.listener?.onFinalText("嗯 那个 帮我看看")

        val polishing = controller.state.value as VoiceInputUiState.Polishing
        assertEquals("嗯 那个 帮我看看", polishing.rawText)
        assertEquals("zh", receivedLanguage)
        assertEquals(null, committedText)

        gate.complete("帮我看看。")
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("帮我看看。", committedText)
        assertTrue(committedAutoSend)
    }

    @Test
    fun controller_polishErrorFallsBackToRawTranscriptWithNotice() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        var committedText: String? = null
        var fallbackNotice: String? = null

        val controller = VoiceInputController(
            settingsProvider = {
                VoiceSettings(
                    engineMode = VoiceEngineMode.SYSTEM,
                    polishEnabled = true,
                )
            },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committedText = text },
            polishTranscript = { _, _, _ -> throw RuntimeException("network error") },
            polishFallbackNoticeText = { "Fallback notice" },
            onPolishFallback = { fallbackNotice = it },
        )

        controller.start()
        system.listener?.onFinalText("hello raw transcript")

        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("hello raw transcript", committedText)
        assertEquals("Fallback notice", fallbackNotice)
    }

    @Test
    fun controller_midPolishCancelAndReleaseDropLateResult() {
        // Cancel race
        val cancelSystem = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val cancelGate = CompletableDeferred<String>()
        var cancelCommitted: String? = null

        val cancelController = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true) },
            systemEngine = cancelSystem,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> cancelCommitted = text },
            polishTranscript = { _, _, _ -> cancelGate.await() },
        )

        cancelController.start()
        cancelSystem.listener?.onFinalText("raw before cancel")
        assertTrue(cancelController.state.value is VoiceInputUiState.Polishing)

        cancelController.cancel()
        assertEquals(VoiceInputUiState.Idle, cancelController.state.value)

        cancelGate.complete("late polished result")
        assertEquals(VoiceInputUiState.Idle, cancelController.state.value)
        assertNull(cancelCommitted)

        // Release race
        val releaseSystem = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val releaseGate = CompletableDeferred<String>()
        var releaseCommitted: String? = null

        val releaseController = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true) },
            systemEngine = releaseSystem,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> releaseCommitted = text },
            polishTranscript = { _, _, _ -> releaseGate.await() },
        )

        releaseController.start()
        releaseSystem.listener?.onFinalText("raw before release")
        assertTrue(releaseController.state.value is VoiceInputUiState.Polishing)

        releaseController.release()
        assertEquals(VoiceInputUiState.Idle, releaseController.state.value)

        releaseGate.complete("late polished result after release")
        assertEquals(VoiceInputUiState.Idle, releaseController.state.value)
        assertNull(releaseCommitted)
    }

    @Test
    fun controller_midPolishNewStartDropsLateSessionOneResult() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val session1Gate = CompletableDeferred<String>()
        val committed = mutableListOf<String>()

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true) },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committed.add(text) },
            polishTranscript = { text, _, _ ->
                if (text == "session 1 raw") session1Gate.await() else "session 2 polished"
            },
        )

        // Start session 1 and enter Polishing
        controller.start()
        val session1Listener = system.listener
        session1Listener?.onFinalText("session 1 raw")
        assertTrue(controller.state.value is VoiceInputUiState.Polishing)

        // Start session 2 while session 1 polish is still in flight
        controller.start()
        val session2Listener = system.listener
        assertTrue(controller.state.value is VoiceInputUiState.Listening)

        // Complete session 1 late; must be dropped and not corrupt session 2
        session1Gate.complete("session 1 stale polished")
        assertTrue(controller.state.value is VoiceInputUiState.Listening)
        assertTrue(committed.isEmpty())

        // Session 2 completes normally
        session2Listener?.onFinalText("session 2 raw")
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals(listOf("session 2 polished"), committed)
    }

    @Test
    fun controller_polishTimeoutTriggersFallbackAndCommitsRaw() = runTest {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val neverCompletes = CompletableDeferred<String>()
        var committedText: String? = null
        var fallbackNotice: String? = null

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true) },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committedText = text },
            polishTranscript = { _, _, _ -> neverCompletes.await() },
            polishFallbackNoticeText = { "Polish timed out" },
            onPolishFallback = { fallbackNotice = it },
            coroutineScope = this,
            polishTimeoutMs = 50L,
        )

        controller.start()
        system.listener?.onFinalText("raw transcript on timeout")
        assertTrue(controller.state.value is VoiceInputUiState.Polishing)

        testScheduler.advanceTimeBy(60L)
        testScheduler.runCurrent()

        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("raw transcript on timeout", committedText)
        assertEquals("Polish timed out", fallbackNotice)
    }

    @Test
    fun controller_blankPolishResultFallsBackToRawTranscript() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        var committedText: String? = null
        var fallbackNotice: String? = null

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true) },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committedText = text },
            polishTranscript = { _, _, _ -> "   " },
            onPolishFallback = { fallbackNotice = it },
        )

        controller.start()
        system.listener?.onFinalText("keep this raw text")

        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("keep this raw text", committedText)
        assertNull(fallbackNotice)
    }

    @Test
    fun controller_noInfiniteFallbackLoopWhenSystemAlsoFailsRecoverable() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM).apply {
            failOnStart = Triple(VoiceEngineErrorCode.UNAVAILABLE, "System unavailable", true)
        }
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL).apply {
            failOnStart = Triple(VoiceEngineErrorCode.MODEL_NOT_INSTALLED, "Local missing", true)
        }

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.LOCAL, autoFallbackToSystem = true) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
        )

        controller.start()
        assertEquals(1, local.startCalls)
        assertEquals(1, system.startCalls)
        val err = controller.state.value as VoiceInputUiState.Error
        assertEquals(VoiceEngineErrorCode.UNAVAILABLE, err.code)
        assertEquals("System unavailable", err.message)
    }

    @Test
    fun controller_clampsOutOfRangeAudioLevel() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM) },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
        )

        controller.start()
        system.listener?.onAudioLevel(-0.5f)
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        system.listener?.onAudioLevel(1.8f)
        assertEquals(1f, controller.audioLevel.value, 0.0001f)

        system.listener?.onAudioLevel(Float.NaN)
        assertEquals(0f, controller.audioLevel.value, 0.0001f)
    }

    @Test
    fun goldenContract_decodesVoicePolishConfigsAndResults() {
        val jsonFile = File(findRepoRoot(), "testdata/voice/voice_polish_golden.json")
        assertTrue("Expected golden file at ${jsonFile.absolutePath}", jsonFile.isFile)

        val json = Json { ignoreUnknownKeys = true }
        val root = json.parseToJsonElement(jsonFile.readText()).jsonObject

        val configs = root["configs"]!!.jsonObject
        assertEquals(5, configs.size)
        for ((key, elem) in configs) {
            val decoded = json.decodeFromJsonElement<VoicePolishModelConfig>(elem)
            assertTrue("Config '$key' should have non-empty provider", decoded.provider.isNotBlank())
        }
        val envRefConfig = json.decodeFromJsonElement<VoicePolishModelConfig>(configs["dedicated_envref"]!!)
        assertEquals("openai", envRefConfig.provider)
        assertEquals("gpt-4o-mini", envRefConfig.model)
        assertEquals("${'$'}{VOICE_POLISH_KEY}", envRefConfig.apiKeyEnvRef)
        assertTrue(envRefConfig.configured)
        assertTrue(envRefConfig.hasApiKey)

        val inheritedConfig = json.decodeFromJsonElement<VoicePolishModelConfig>(configs["inherited"]!!)
        assertTrue(inheritedConfig.inheritsBackground)
        assertFalse(inheritedConfig.configured)

        val results = root["polishResults"]!!.jsonObject
        assertEquals(2, results.size)
        val changed = json.decodeFromJsonElement<VoicePolishResult>(results["changed"]!!)
        assertTrue(changed.changed)
        assertEquals("openai", changed.provider)
        assertEquals("qwen-turbo", changed.model)
        assertEquals(240L, changed.durationMs)
        assertEquals("帮我看看 Pebble Hub 的 VoicePolishModel 配置。", changed.text)

        val unchanged = json.decodeFromJsonElement<VoicePolishResult>(results["unchanged"]!!)
        assertFalse(unchanged.changed)
        assertEquals("harness", unchanged.provider)
        assertEquals("claude", unchanged.harness)
        assertEquals("haiku", unchanged.model)
        assertEquals(185L, unchanged.durationMs)
        assertEquals(unchanged.rawText, unchanged.text)
    }

    @Test
    fun wavFixtureSource_computesExpectedRmsLevels() {
        val audioDir = File(findRepoRoot(), "testdata/voice/audio")
        val silenceFile = File(audioDir, "silence_500ms.wav")
        val toneFile = File(audioDir, "tone_500ms.wav")
        val noisyFile = File(audioDir, "noisy_500ms.wav")

        assertTrue("Missing ${silenceFile.absolutePath}", silenceFile.isFile)
        assertTrue("Missing ${toneFile.absolutePath}", toneFile.isFile)
        assertTrue("Missing ${noisyFile.absolutePath}", noisyFile.isFile)

        WavPcmFixtureSource(silenceFile).use { src ->
            assertEquals(1, src.channels)
            assertEquals(16, src.bitsPerSample)
            assertTrue(src.sampleRate > 0)
        }

        val silenceRms = WavPcmFixtureSource.computeRmsLevel(silenceFile)
        val toneRms = WavPcmFixtureSource.computeRmsLevel(toneFile)
        val noisyRms = WavPcmFixtureSource.computeRmsLevel(noisyFile)

        assertEquals(0f, silenceRms, 0.0001f)
        assertTrue("Expected tone RMS > 0.2f but got $toneRms", toneRms > 0.2f)
        assertTrue("Expected noisy RMS in (0f, 1f) but got $noisyRms", noisyRms > 0f && noisyRms < 1f)
    }

    @Test
    fun customApiEngine_encodesWavAndTranscribesFromPcmSource() = runTest {
        val prefs = InMemorySharedPreferences()
        val settingsStore = VoiceSettingsStore(prefs)
        settingsStore.update { it.copy(engineMode = VoiceEngineMode.CUSTOM_API, language = VoiceLanguage.ZH) }
        assertEquals(VoiceEngineMode.CUSTOM_API, VoiceSettingsStore(prefs).current.engineMode)

        val pcm = ByteArray(6400) // 200 ms of 16 kHz mono 16-bit PCM
        val wav = encodePcm16ToWav(pcm, 16_000)
        assertEquals(44 + pcm.size, wav.size)
        assertEquals("RIFF", String(wav, 0, 4, Charsets.US_ASCII))
        assertEquals("WAVE", String(wav, 8, 4, Charsets.US_ASCII))

        val tmpWav = File.createTempFile("pebble-asr-test", ".wav")
        try {
            tmpWav.writeBytes(wav)
            WavPcmFixtureSource(tmpWav).use { parsed ->
                assertEquals(16_000, parsed.sampleRate)
                assertEquals(1, parsed.channels)
                assertEquals(16, parsed.bitsPerSample)
            }
        } finally {
            tmpWav.delete()
        }

        val audioFile = File(findRepoRoot(), "testdata/voice/audio/tone_500ms.wav")
        var capturedWavSize = 0
        var capturedLang = ""
        var capturedHotwords: List<String> = emptyList()
        val committed = CompletableDeferred<String>()

        val customEngine = CustomApiSpeechEngine(
            isConfiguredProvider = { true },
            transcribeHandler = { wavBytes, _, _, language, hotwords ->
                capturedWavSize = wavBytes.size
                capturedLang = language
                capturedHotwords = hotwords
                "custom api transcript"
            },
            pcmSourceFactory = { WavPcmFixtureSource(audioFile) },
            scope = this,
        )
        val sysEngine = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        val ctrl = VoiceInputController(
            settingsProvider = { settingsStore.current },
            systemEngine = sysEngine,
            localEngine = localEngine,
            customApiEngine = customEngine,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> committed.complete(text) },
            hotwordsProvider = { listOf("Pebble Hub", "SenseVoice") },
            coroutineScope = this,
        )

        ctrl.start()
        assertEquals("custom api transcript", committed.await())
        assertTrue("Expected WAV bytes > 44, got $capturedWavSize", capturedWavSize > 44 + 3200)
        assertEquals("zh", capturedLang)
        assertEquals(listOf("Pebble Hub", "SenseVoice"), capturedHotwords)
        assertEquals(0, sysEngine.startCalls)
    }

    @Test
    fun customApiEngine_unconfiguredFallsBackToSystemWhenAutoFallbackEnabled() {
        val prefs = InMemorySharedPreferences()
        val settingsStore = VoiceSettingsStore(prefs)
        settingsStore.update {
            it.copy(
                engineMode = VoiceEngineMode.CUSTOM_API,
                autoFallbackToSystem = true,
            )
        }
        val sysEngine = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        val unconfiguredCustom = FakeVoiceEngine(VoiceEngineMode.CUSTOM_API).apply {
            failOnStart = Triple(VoiceEngineErrorCode.UNAVAILABLE, "not configured", true)
        }
        val ctrl = VoiceInputController(
            settingsProvider = { settingsStore.current },
            systemEngine = sysEngine,
            localEngine = localEngine,
            customApiEngine = unconfiguredCustom,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
            customApiFallbackNoticeText = { "custom-fallback-notice" },
        )

        ctrl.start()
        assertEquals(1, unconfiguredCustom.startCalls)
        assertEquals(1, sysEngine.startCalls)
        val state = ctrl.state.value as VoiceInputUiState.Listening
        assertEquals(VoiceEngineMode.SYSTEM, state.engine)
        assertTrue(state.usedFallback)
        assertEquals("custom-fallback-notice", state.fallbackNotice)
    }

    @Test
    fun voiceAsrModels_deserializeRedactedSettingsAndResult() {
        val json = Json { ignoreUnknownKeys = true }
        val cfg = json.decodeFromString<VoiceASRConfig>(
            """{"baseUrl":"http://127.0.0.1:8000/v1","model":"large-v3","hasApiKey":false,"configured":true,"effectiveLabel":"127.0.0.1:8000 · large-v3"}""",
        )
        assertTrue(cfg.configured)
        assertFalse(cfg.hasApiKey)
        assertEquals("large-v3", cfg.model)

        val res = json.decodeFromString<VoiceTranscribeResult>(
            """{"text":"hello pebble","model":"large-v3","language":"en","durationMs":180}""",
        )
        assertEquals("hello pebble", res.text)
        assertEquals(180L, res.durationMs)
    }

    @Test
    fun holdGestureStateMachine_zeroDelayTouchDownAndUnambiguousRelease() {
        val gm = VoiceHoldGestureStateMachine(cancelThresholdPx = 120f, tapSlopPx = 40f)
        assertFalse(gm.isPressingOrHolding)

        // 1. Quick tap: touch-down starts capture immediately at 0ms; quick release promotes to TapLocked
        val tapStart = gm.onPressDown(canStartHold = true)
        assertTrue(tapStart is VoiceHoldGestureStateMachine.Action.PressStarted)
        assertEquals(VoiceHoldGestureStateMachine.Action.None, gm.onDragDelta(5f, -10f))
        assertEquals(VoiceHoldGestureStateMachine.Action.TapLocked, gm.onRelease())
        assertFalse(gm.isPressingOrHolding)

        // 2. Tap while already recording stops cleanly
        assertEquals(VoiceHoldGestureStateMachine.Action.None, gm.onPressDown(canStartHold = false))
        assertEquals(VoiceHoldGestureStateMachine.Action.TapStop, gm.onRelease())

        // 3. Hold >= 200ms commits on release
        val holdStart = gm.onPressDown(canStartHold = true) as VoiceHoldGestureStateMachine.Action.PressStarted
        assertEquals(
            VoiceHoldGestureStateMachine.Action.PromotedToHold(isCancelPending = false),
            gm.onHoldTimerFired(holdStart.pressId, canPromoteToHold = true),
        )
        assertTrue(gm.isHolding)
        assertEquals(
            VoiceHoldGestureStateMachine.Action.HoldEnded(shouldCancel = false),
            gm.onRelease(),
        )

        // 4. Fast slide-up before 200ms enters cancel pending and cancels on release
        gm.onPressDown(canStartHold = true)
        assertEquals(
            VoiceHoldGestureStateMachine.Action.CancelPendingChanged(true),
            gm.onDragDelta(0f, -150f),
        )
        assertEquals(
            VoiceHoldGestureStateMachine.Action.HoldEnded(shouldCancel = true),
            gm.onRelease(),
        )

        // 5. Slide-up + pull back commits cleanly
        val pullStart = gm.onPressDown(canStartHold = true) as VoiceHoldGestureStateMachine.Action.PressStarted
        gm.onHoldTimerFired(pullStart.pressId, canPromoteToHold = true)
        assertEquals(VoiceHoldGestureStateMachine.Action.CancelPendingChanged(true), gm.onDragDelta(0f, -160f))
        assertEquals(VoiceHoldGestureStateMachine.Action.CancelPendingChanged(false), gm.onDragDelta(0f, 120f))
        assertEquals(VoiceHoldGestureStateMachine.Action.HoldEnded(shouldCancel = false), gm.onRelease())
    }

    @Test
    fun controller_nonBlockingPolishCommitsRawImmediatelyAndBackfillsSafely() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val polishGate = CompletableDeferred<String>()
        var draft = "Intro"
        var anchor: VoiceDraftPolishAnchor? = null

        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = true, autoSendAfterDictate = false) },
            systemEngine = system,
            localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ ->
                val insertStart = draft.length + 1
                draft = "$draft $text"
                anchor = VoiceDraftPolishAnchor(insertStart, text)
            },
            onPolishReplacement = { raw, polished ->
                val a = anchor
                if (a != null && a.rawText == raw) {
                    VoiceDraftPolishAnchor.applyReplacement(draft, a, polished)?.let { draft = it }
                }
            },
            polishTranscript = { _, _, _ -> polishGate.await() },
        )

        controller.start(mode = VoiceRecordingMode.HOLD_TO_TALK)
        system.listener?.onFinalText("um check logs")

        // Raw text lands immediately and controller is already Idle (never blocks editing/sending)
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("Intro um check logs", draft)
        assertTrue(controller.isPolishingInBackground.value)

        // Backfill replaces exact raw span seamlessly when polish finishes
        polishGate.complete("check logs.")
        assertEquals("Intro check logs.", draft)
        assertFalse(controller.isPolishingInBackground.value)

        // Anchor must NOT overwrite user manual edits
        val manualAnchor = VoiceDraftPolishAnchor(6, "um check logs")
        assertNull(VoiceDraftPolishAnchor.applyReplacement("Intro um check server logs", manualAnchor, "check logs."))
        assertNull(VoiceDraftPolishAnchor.applyReplacement("", manualAnchor, "check logs."))
    }

    @Test
    fun controller_productionMigratesLegacyLocalModeToSystemSilently() {
        val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
        val local = FakeVoiceEngine(VoiceEngineMode.LOCAL)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.LOCAL, autoFallbackToSystem = false) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
            allowLegacyLocalEngine = false,
        )

        controller.start()
        assertEquals(0, local.startCalls)
        assertEquals(1, system.startCalls)
        val listening = controller.state.value as VoiceInputUiState.Listening
        assertEquals(VoiceEngineMode.SYSTEM, listening.engine)
        assertFalse(listening.usedFallback)
        assertNull(listening.fallbackNotice)
    }

    @Test
    fun vadChunkerAndCustomApiEngine_streamProgressiveSegmentsBeforeStop() = runTest {
        val chunker = VoicePcmVadChunker(
            minSpeechSamples = 3_200,
            silenceFlushSamples = 1_600,
            minFinalBytes = 1_600,
            speechRmsThreshold = 0.02,
        )
        val speechSamples = ShortArray(1_600) { 8_000 }
        val silenceSamples = ShortArray(1_600) { 0 }
        val speechBytes = ByteArray(3_200)
        val silenceBytes = ByteArray(3_200)
        for (i in speechSamples.indices) {
            val s = speechSamples[i].toInt()
            speechBytes[i * 2] = (s and 0xFF).toByte()
            speechBytes[i * 2 + 1] = ((s shr 8) and 0xFF).toByte()
        }

        assertNull(chunker.append(speechSamples, 1_600, speechBytes))
        assertNull(chunker.append(speechSamples, 1_600, speechBytes))
        val emitted = chunker.append(silenceSamples, 1_600, silenceBytes)
        assertNotNull(emitted)
        assertEquals(9_600, emitted!!.size)

        // End-to-end streaming test via CustomApiSpeechEngine with multi-segment PcmAudioSource
        val frames = listOf(speechSamples, speechSamples, silenceSamples, speechSamples)
        var callIndex = 0
        val streamedPartials = mutableListOf<String>()
        val finalResult = CompletableDeferred<String>()

        val engine = CustomApiSpeechEngine(
            isConfiguredProvider = { true },
            transcribeHandler = { _, _, _, _, _ ->
                callIndex += 1
                if (callIndex == 1) "first part" else "second part"
            },
            pcmSourceFactory = {
                object : PcmAudioSource {
                    var idx = 0
                    override fun read(buffer: ShortArray): Int {
                        if (idx >= frames.size) return -1
                        val f = frames[idx++]
                        f.copyInto(buffer, 0, 0, f.size)
                        return f.size
                    }
                    override fun close() = Unit
                }
            },
            scope = this,
            tailFlushMs = 0L,
            vadChunker = VoicePcmVadChunker(
                minSpeechSamples = 3_200,
                silenceFlushSamples = 1_600,
                minFinalBytes = 1_600,
                speechRmsThreshold = 0.02,
            ),
        )

        engine.start(
            language = VoiceLanguage.EN,
            listener = object : VoiceEngineListener {
                override fun onReady() = Unit
                override fun onAudioLevel(level: Float) = Unit
                override fun onPartialText(text: String) {
                    streamedPartials.add(text)
                }
                override fun onFinalText(text: String) {
                    finalResult.complete(text)
                }
                override fun onError(code: String, message: String, recoverable: Boolean) {
                    finalResult.completeExceptionally(AssertionError("$code: $message"))
                }
            },
        )

        assertEquals("first part second part", finalResult.await())
        assertTrue("Expected streamed partial 'first part' before finalization, got $streamedPartials", streamedPartials.contains("first part"))
    }

    @Test
    fun batch2_2_offlineAutoFallbackTranscribesPreservedWavAndDeletesTempFile() = runTest {
        val tempDir = java.nio.file.Files.createTempDirectory("pebble-voice-test-fb").toFile()
        try {
            val store = PendingVoiceRecordingStore(tempDir)
            val custom = FakeVoiceEngine(VoiceEngineMode.CUSTOM_API)
            val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
            var committed = ""
            var notice = ""
            var fileExistedDuringFallback = false
            var seenFile: File? = null

            val controller = VoiceInputController(
                settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.CUSTOM_API, autoFallbackToSystem = true) },
                systemEngine = system,
                localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
                customApiEngine = custom,
                hasAudioPermission = { true },
                onRequestAudioPermission = {},
                onCommitText = { text, _ -> committed = text },
                hostOfflineFallbackNoticeText = { "Primary ASR host offline — using system speech recognition" },
                coroutineScope = this,
                pendingStore = store,
                systemFileTranscriber = { wavFile, _, _ ->
                    fileExistedDuringFallback = wavFile.isFile
                    seenFile = wavFile
                    "recovered via android system speech"
                },
                onFallbackNotice = { notice = it },
            )

            controller.start()
            val fakeWav = encodePcm16ToWav(ByteArray(32_000) { 1 }, 16_000)
            custom.listener?.onErrorWithAudio(
                code = VoiceEngineErrorCode.HOST_OFFLINE,
                message = "host offline",
                recoverable = false,
                capturedWavBytes = fakeWav,
                durationSec = 1.0,
            )
            testScheduler.advanceUntilIdle()

            assertEquals("recovered via android system speech", committed)
            assertTrue(fileExistedDuringFallback)
            assertEquals("Primary ASR host offline — using system speech recognition", notice)
            assertNull(controller.pendingRecording.value)
            assertEquals(VoiceInputUiState.Idle, controller.state.value)
            assertFalse("Temp WAV file must be deleted after auto-fallback success", seenFile?.exists() == true)
        } finally {
            tempDir.deleteRecursively()
        }
    }

    @Test
    fun batch2_2_preservedAudioRetrySwitchAndDiscardLifecycle() = runTest {
        val tempDir = java.nio.file.Files.createTempDirectory("pebble-voice-test-retry").toFile()
        try {
            val store = PendingVoiceRecordingStore(tempDir)
            val custom = FakeVoiceEngine(VoiceEngineMode.CUSTOM_API)
            val system = FakeVoiceEngine(VoiceEngineMode.SYSTEM)
            val committed = mutableListOf<String>()
            var activeMode = VoiceEngineMode.CUSTOM_API

            val controller = VoiceInputController(
                settingsProvider = { VoiceSettings(engineMode = activeMode, autoFallbackToSystem = false) },
                systemEngine = system,
                localEngine = FakeVoiceEngine(VoiceEngineMode.LOCAL),
                customApiEngine = custom,
                hasAudioPermission = { true },
                onRequestAudioPermission = {},
                onCommitText = { text, _ -> committed.add(text) },
                coroutineScope = this,
                pendingStore = store,
                retryCustomApiTranscribe = { wav, _, _, _, _ ->
                    if (wav.size > 44) "retried via backup mesh host" else ""
                },
                systemFileTranscriber = { wavFile, _, _ ->
                    if (wavFile.isFile) "switched to system engine" else null
                },
                errorMessageResolver = { code, _ -> voiceErrorI18nKey(code) },
                onEngineModeChanged = { activeMode = it },
            )

            // 1. Timeout error retains WAV file on disk and enables Retry.
            controller.start()
            val fakeWav = encodePcm16ToWav(ByteArray(32_000) { 2 }, 16_000)
            custom.listener?.onErrorWithAudio(
                code = VoiceEngineErrorCode.TIMEOUT,
                message = "raw timeout",
                recoverable = false,
                capturedWavBytes = fakeWav,
                durationSec = 2.0,
            )
            testScheduler.advanceUntilIdle()
            val err1 = controller.state.value as VoiceInputUiState.Error
            assertEquals("voiceErrTimeout", err1.message)
            assertTrue(err1.hasPendingAudio && err1.canSwitchEngine)
            val pending1 = controller.pendingRecording.value
            assertTrue(pending1?.file?.isFile == true)

            // Retry succeeds and deletes temp WAV.
            controller.retryPendingRecording()
            testScheduler.advanceUntilIdle()
            assertEquals(listOf("retried via backup mesh host"), committed)
            assertNull(controller.pendingRecording.value)
            assertFalse(pending1?.file?.exists() == true)

            // 2. Host offline -> switch engine to SYSTEM transcribes saved WAV and deletes temp WAV.
            controller.start()
            custom.listener?.onErrorWithAudio(
                code = VoiceEngineErrorCode.HOST_OFFLINE,
                message = "offline",
                recoverable = false,
                capturedWavBytes = fakeWav,
                durationSec = 1.5,
            )
            testScheduler.advanceUntilIdle()
            val pending2 = controller.pendingRecording.value
            assertTrue(pending2?.file?.isFile == true)

            controller.switchEngineAndRetryPending()
            testScheduler.advanceUntilIdle()
            assertEquals(VoiceEngineMode.SYSTEM, activeMode)
            assertEquals("switched to system engine", committed.last())
            assertNull(controller.pendingRecording.value)
            assertFalse(pending2?.file?.exists() == true)

            // 3. Discard deletes temp WAV immediately.
            activeMode = VoiceEngineMode.CUSTOM_API
            controller.start()
            custom.listener?.onErrorWithAudio(
                code = VoiceEngineErrorCode.NETWORK,
                message = "net err",
                recoverable = false,
                capturedWavBytes = fakeWav,
                durationSec = 1.0,
            )
            testScheduler.advanceUntilIdle()
            val pending3 = controller.pendingRecording.value
            assertTrue(pending3?.file?.isFile == true)
            controller.discardPendingRecording()
            assertEquals(VoiceInputUiState.Idle, controller.state.value)
            assertNull(controller.pendingRecording.value)
            assertFalse(pending3?.file?.exists() == true)
        } finally {
            tempDir.deleteRecursively()
        }
    }

    private fun findRepoRoot(): File {
        var dir: File? = File(System.getProperty("user.dir") ?: ".").absoluteFile
        while (dir != null) {
            if (File(dir, "testdata/voice/voice_polish_golden.json").isFile) {
                return dir
            }
            dir = dir.parentFile
        }
        error("Could not locate repo root containing testdata/voice/voice_polish_golden.json from user.dir=${System.getProperty("user.dir")}")
    }
}
