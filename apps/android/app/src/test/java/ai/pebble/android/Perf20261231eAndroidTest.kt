package ai.pebble.android

import ai.pebble.android.voice.VoiceEngineErrorCode
import ai.pebble.android.voice.VoiceEngineListener
import ai.pebble.android.voice.VoiceEngineMode
import ai.pebble.android.voice.VoiceInputController
import ai.pebble.android.voice.VoiceInputUiState
import ai.pebble.android.voice.VoiceLanguage
import ai.pebble.android.voice.VoiceRecognitionEngine
import ai.pebble.android.voice.VoiceSettings
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class Perf20261231eAndroidTest {

    private class FakeEngine(override val kind: VoiceEngineMode) : VoiceRecognitionEngine {
        var listener: VoiceEngineListener? = null
        override val isAvailable: Boolean = true
        override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
            this.listener = listener
        }
        override fun stop() {}
        override fun cancel() {}
        override fun release() {}
    }

    private fun resolveSource(relPath: String): File {
        val direct = File(relPath)
        if (direct.exists()) return direct
        val fromApp = File("app/$relPath")
        if (fromApp.exists()) return fromApp
        val fromRepo = File("apps/android/app/$relPath")
        if (fromRepo.exists()) return fromRepo
        error("Could not locate source file: $relPath (cwd=${File(".").absolutePath})")
    }

    @Test
    fun voiceController_audioLevelUpdates_emitZeroStateUpdates_andClampAndReset() = runTest {
        val system = FakeEngine(VoiceEngineMode.SYSTEM)
        val local = FakeEngine(VoiceEngineMode.LOCAL)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = false) },
            systemEngine = system,
            localEngine = local,
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
            coroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined),
        )

        var stateEmissions = 0
        var audioLevelEmissions = 0
        val stateJob = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
            controller.state.collect { stateEmissions++ }
        }
        val levelJob = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
            controller.audioLevel.collect { audioLevelEmissions++ }
        }

        // Initial collectors see Idle and 0f.
        assertEquals(1, stateEmissions)
        assertEquals(1, audioLevelEmissions)

        controller.start()
        assertEquals(2, stateEmissions)
        assertTrue(controller.state.value is VoiceInputUiState.Listening)

        val beforeLevelsStateEmissions = stateEmissions
        val beforeLevelsAudioEmissions = audioLevelEmissions
        for (i in 1..200) {
            val level = (i % 100) / 100f + 0.005f
            system.listener?.onAudioLevel(level)
        }
        assertEquals(
            "High-frequency audioLevel callbacks must not emit VoiceInputController.state updates",
            beforeLevelsStateEmissions,
            stateEmissions,
        )
        assertTrue(
            "audioLevel StateFlow should carry live mic RMS updates",
            audioLevelEmissions > beforeLevelsAudioEmissions,
        )
        assertEquals(0.005f, controller.audioLevel.value, 0.0001f)

        // Clamping invariants.
        system.listener?.onAudioLevel(-0.5f)
        assertEquals(0f, controller.audioLevel.value, 0.0001f)
        system.listener?.onAudioLevel(1.8f)
        assertEquals(1f, controller.audioLevel.value, 0.0001f)
        system.listener?.onAudioLevel(Float.NaN)
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        // Reset on stopAndCommit.
        system.listener?.onAudioLevel(0.75f)
        assertEquals(0.75f, controller.audioLevel.value, 0.0001f)
        controller.stopAndCommit()
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        // Reset on cancel.
        controller.start()
        system.listener?.onAudioLevel(0.55f)
        controller.cancel()
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        // Reset on onFinalText.
        controller.start()
        system.listener?.onAudioLevel(0.65f)
        system.listener?.onFinalText("hello world")
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        // Reset on onError.
        controller.start()
        system.listener?.onAudioLevel(0.85f)
        system.listener?.onError(VoiceEngineErrorCode.NO_SPEECH, "no speech", recoverable = false)
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        // Reset on release.
        controller.start()
        system.listener?.onAudioLevel(0.45f)
        controller.release()
        assertEquals(0f, controller.audioLevel.value, 0.0001f)

        stateJob.cancel()
        levelJob.cancel()
    }

    @Test
    fun voiceController_duplicatePartialText_emitsOnlyOnce() = runTest {
        val system = FakeEngine(VoiceEngineMode.SYSTEM)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM, polishEnabled = false) },
            systemEngine = system,
            localEngine = FakeEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { _, _ -> },
            coroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined),
        )

        var stateEmissions = 0
        val job = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
            controller.state.collect { stateEmissions++ }
        }

        controller.start()
        val afterStart = stateEmissions

        repeat(50) {
            system.listener?.onPartialText("same partial")
        }
        assertEquals(
            "50 identical onPartialText callbacks must only emit 1 state update",
            afterStart + 1,
            stateEmissions,
        )
        assertEquals("same partial", (controller.state.value as VoiceInputUiState.Listening).partialText)

        job.cancel()
    }

    @Test
    fun voiceRecordingHud_andChatComposer_isolateAudioLevelToLeafDrawLayer() {
        val hudSrc = resolveSource("src/main/java/ai/pebble/android/voice/VoiceRecordingHud.kt").readText()
        assertTrue(
            "VoiceRecordingHud must accept optional audioLevelFlow: StateFlow<Float>?",
            hudSrc.contains("audioLevelFlow: StateFlow<Float>? = null"),
        )
        assertTrue(
            "VoiceRecordingHud must isolate audioLevel collection inside AudioLevelBarsHost",
            hudSrc.contains("private fun AudioLevelBarsHost("),
        )
        assertTrue(
            "AudioLevelBars must read levelProvider inside graphicsLayer",
            hudSrc.contains("val clamped = levelProvider().coerceIn(0f, 1f)"),
        )
        assertTrue(
            "AudioLevelBars must defer bar color read to drawBehind",
            hudSrc.contains(".drawBehind {"),
        )

        val composerSrc = resolveSource("src/main/java/ai/pebble/android/ui/chat/ChatComposer.kt").readText()
        assertTrue(
            "ChatComposer must pass voiceController.audioLevel to VoiceRecordingHud",
            composerSrc.contains("audioLevelFlow = voiceController.audioLevel"),
        )
    }

    @Test
    fun actionCard_defersInteractiveStateAndBotLookupsPastTerminalEarlyReturns() {
        val src = resolveSource("src/main/java/ai/pebble/android/ui/chat/ActionCard.kt").readText()
        val terminalIdx = src.indexOf("if (isTerminal) {")
        assertTrue("Expected if (isTerminal) block in ActionCard.kt", terminalIdx > 0)

        val afterTerminal = src.substring(terminalIdx)
        val returnIdx = afterTerminal.indexOf("return\n    }")
        assertTrue("Expected early return at end of isTerminal block", returnIdx > 0)

        val activeBody = afterTerminal.substring(returnIdx)
        val beforeTerminal = src.substring(0, terminalIdx)

        assertTrue(
            "ActionCardView must not call rememberCoroutineScope() before terminal early returns",
            !beforeTerminal.substringAfter("fun ActionCardView(").contains("rememberCoroutineScope()"),
        )
        assertTrue(
            "ActionCardView must not call store.botIndexOf(botId) before terminal early returns",
            !beforeTerminal.substringAfter("fun ActionCardView(").contains("store.botIndexOf(botId)"),
        )
        assertTrue(
            "ActionCardView must not call store.botById(botId) before terminal early returns",
            !beforeTerminal.substringAfter("fun ActionCardView(").contains("store.botById(botId)"),
        )
        assertTrue(
            "ActionCardView must allocate interactive state and bot lookups after isTerminal early return",
            activeBody.contains("val scope = rememberCoroutineScope()") &&
                activeBody.contains("val botIdx = store.botIndexOf(botId).coerceAtLeast(0)") &&
                activeBody.contains("val botObj = store.botById(botId)") &&
                activeBody.contains("val pal = p.bot(botId, botIdx, botObj?.color)"),
        )
    }
}
