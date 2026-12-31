package ai.pebble.android.voice

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.chat.ChatComposer
import ai.pebble.android.ui.settings.VoiceInputSettingsSection
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import android.content.SharedPreferences
import android.os.Build
import android.speech.RecognizerIntent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.assertIsNotFocused
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.filterToOne
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onChildren
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTouchInput
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class VoiceComposerRobolectricUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private class FakeEngine(
        override val kind: VoiceEngineMode,
        override val isAvailable: Boolean = true,
    ) : VoiceRecognitionEngine {
        var startCalls = 0
        var stopCalls = 0
        var cancelCalls = 0
        var listener: VoiceEngineListener? = null

        override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
            startCalls += 1
            this.listener = listener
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

    private fun newStore(): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref("en")
        }
    }

    private fun newVoiceSettingsStore(initial: VoiceSettings = VoiceSettings()): VoiceSettingsStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val prefs: SharedPreferences = ctx.getSharedPreferences("voice_robo_ui_test_${System.nanoTime()}", Context.MODE_PRIVATE)
        return VoiceSettingsStore(prefs).apply { save(initial) }
    }

    private fun mountComposer(
        store: PebbleStore,
        textFieldState: TextFieldState,
        controller: VoiceInputController,
    ) {
        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                Box(modifier = Modifier.fillMaxSize()) {
                    ChatComposer(
                        store = store,
                        botId = "bot-1",
                        bot = null,
                        botName = "Pebble",
                        pal = pal,
                        compact = true,
                        inDesktopSidebar = false,
                        textFieldState = textFieldState,
                        sending = false,
                        showStop = false,
                        slashQuery = null,
                        filteredCommands = emptyList(),
                        activeMentionRange = null,
                        mentions = emptyList(),
                        pendingAttachments = emptyList(),
                        onUpdateInput = { next -> textFieldState.edit { replace(0, length, next) } },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = {},
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        voiceControllerOverride = controller,
                    )
                }
            }
        }
    }

    @Test
    fun unfocusedLongPressStartsVoiceWithoutFocusingInput() {
        val store = newStore()
        val textFieldState = TextFieldState()
        val fakeEngine = FakeEngine(VoiceEngineMode.SYSTEM)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(unfocusedLongPressEnabled = true) },
            systemEngine = fakeEngine,
            localEngine = FakeEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> textFieldState.edit { replace(0, length, text) } },
        )

        mountComposer(store, textFieldState, controller)

        composeRule.onNodeWithTag("voice_composer_unfocused_overlay", useUnmergedTree = true).performTouchInput {
            down(center)
            advanceEventTime(450L)
            moveBy(Offset(0f, -1f))
            advanceEventTime(50L)
        }
        composeRule.mainClock.advanceTimeBy(500L)
        composeRule.waitForIdle()

        assertEquals(1, fakeEngine.startCalls)
        composeRule.onNodeWithTag("voice_recording_hud").assertIsDisplayed()
        composeRule.onNodeWithTag("voice_composer_input").assertIsNotFocused()

        composeRule.onNodeWithTag("voice_composer_unfocused_overlay", useUnmergedTree = true).performTouchInput {
            up()
        }
        composeRule.waitForIdle()
    }

    @Test
    fun focusedComposerLongPressDoesNotTriggerVoiceRecording() {
        val store = newStore()
        val textFieldState = TextFieldState("Draft text")
        val fakeEngine = FakeEngine(VoiceEngineMode.SYSTEM)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(unfocusedLongPressEnabled = true) },
            systemEngine = fakeEngine,
            localEngine = FakeEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> textFieldState.edit { replace(0, length, text) } },
        )

        mountComposer(store, textFieldState, controller)

        // Short tap focuses the text field and hides the unfocused overlay.
        composeRule.onNodeWithTag("voice_composer_unfocused_overlay", useUnmergedTree = true).performTouchInput {
            down(center)
            advanceEventTime(50L)
            up()
        }
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("voice_composer_input").assertIsFocused()

        // Long press while focused must NOT trigger voice recording.
        composeRule.onNodeWithTag("voice_composer_input").performTouchInput {
            down(center)
            advanceEventTime(450L)
            up()
        }
        composeRule.waitForIdle()

        assertEquals(0, fakeEngine.startCalls)
        assertTrue(controller.state.value is VoiceInputUiState.Idle)
        composeRule.onNodeWithTag("voice_recording_hud").assertDoesNotExist()
    }

    @Test
    fun micTapToToggleAndHoldSlideUpToCancelDoesNotInsertTranscript() {
        val store = newStore()
        val textFieldState = TextFieldState()
        val fakeEngine = FakeEngine(VoiceEngineMode.SYSTEM)
        val controller = VoiceInputController(
            settingsProvider = { VoiceSettings(engineMode = VoiceEngineMode.SYSTEM) },
            systemEngine = fakeEngine,
            localEngine = FakeEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> textFieldState.edit { replace(0, length, text) } },
        )

        mountComposer(store, textFieldState, controller)

        // Tap-to-toggle starts immediately on touch-down and promotes to LOCKED_TAP with explicit Done button.
        composeRule.onNodeWithTag("voice_composer_mic_button").performClick()
        composeRule.waitForIdle()
        assertEquals(1, fakeEngine.startCalls)
        composeRule.onNodeWithTag("voice_recording_hud").assertIsDisplayed()
        composeRule.onNodeWithTag("voice_recording_stop_button").assertIsDisplayed()

        composeRule.onNodeWithTag("voice_recording_stop_button").performClick()
        composeRule.waitForIdle()
        assertEquals(1, fakeEngine.stopCalls)
        controller.cancel()
        composeRule.waitForIdle()

        // Hold-to-talk starts immediately at t=0ms on touch-down, hides conflicting ×/✓ buttons while holding,
        // and commits cleanly on release without silently evaporating.
        val startsBeforeHold = fakeEngine.startCalls
        val stopsBeforeHold = fakeEngine.stopCalls
        composeRule.onNodeWithTag("voice_composer_mic_button").performTouchInput {
            down(center)
            advanceEventTime(250L)
        }
        composeRule.waitForIdle()
        assertEquals(startsBeforeHold + 1, fakeEngine.startCalls)
        composeRule.onNodeWithTag("voice_recording_hud").assertIsDisplayed()
        composeRule.onNodeWithTag("voice_recording_stop_button").assertDoesNotExist()
        composeRule.onNodeWithTag("voice_composer_mic_button").performTouchInput {
            up()
        }
        composeRule.waitForIdle()
        assertEquals(stopsBeforeHold + 1, fakeEngine.stopCalls)
        fakeEngine.listener?.onFinalText("short utterance works")
        composeRule.waitForIdle()
        assertEquals("short utterance works", textFieldState.text.toString())
        textFieldState.edit { replace(0, length, "") }

        // Hold + slide up to cancel must cleanly cancel and insert nothing.
        val cancelBefore = fakeEngine.cancelCalls
        composeRule.onNodeWithTag("voice_composer_mic_button").performTouchInput {
            down(center)
            advanceEventTime(450L)
            moveBy(Offset(0f, -250f))
            advanceEventTime(50L)
            up()
        }
        composeRule.waitForIdle()

        assertTrue("Expected cancel call after slide-up", fakeEngine.cancelCalls > cancelBefore)
        assertEquals(VoiceInputUiState.Idle, controller.state.value)
        assertEquals("", textFieldState.text.toString())
        composeRule.onNodeWithTag("voice_recording_hud").assertDoesNotExist()

        // Immediately following a slide-up cancel, a short tap must start recording on the first tap.
        val startsBeforeTap = fakeEngine.startCalls
        composeRule.onNodeWithTag("voice_composer_mic_button").performClick()
        composeRule.waitForIdle()
        assertEquals(startsBeforeTap + 1, fakeEngine.startCalls)
        composeRule.onNodeWithTag("voice_recording_hud").assertIsDisplayed()
        controller.cancel()
        composeRule.waitForIdle()
    }

    @Test
    fun systemSpeechEngine_buildRecognitionIntent_onlyPrefersOfflineWhenOnDevice() {
        val cloudIntent = SystemSpeechEngine.buildRecognitionIntent(
            language = VoiceLanguage.ZH,
            hotwords = listOf("Pebble", "Qwen3-ASR"),
            preferOffline = false,
            sdkInt = Build.VERSION_CODES.TIRAMISU,
        )
        assertTrue(cloudIntent.getBooleanExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, false))
        assertFalse(cloudIntent.hasExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE))
        assertFalse(cloudIntent.getBooleanExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, false))
        assertEquals("zh-CN", cloudIntent.getStringExtra(RecognizerIntent.EXTRA_LANGUAGE))
        assertEquals(
            arrayListOf("Pebble", "Qwen3-ASR"),
            cloudIntent.getStringArrayListExtra(RecognizerIntent.EXTRA_BIASING_STRINGS),
        )

        val onDeviceIntent = SystemSpeechEngine.buildRecognitionIntent(
            language = VoiceLanguage.EN,
            hotwords = listOf("Pebble"),
            preferOffline = true,
            sdkInt = Build.VERSION_CODES.TIRAMISU,
        )
        assertTrue(onDeviceIntent.getBooleanExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, false))
        assertTrue(onDeviceIntent.getBooleanExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, false))
        assertEquals("en-US", onDeviceIntent.getStringExtra(RecognizerIntent.EXTRA_LANGUAGE))
    }

    @Test
    fun settingsCustomVocabularyAddChipAndRemove() {
        val store = newStore()
        val voiceSettingsStore = newVoiceSettingsStore(VoiceSettings(customVocabularyRaw = ""))

        composeRule.setContent {
            PebbleTheme(dark = false) {
                Column(modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                    VoiceInputSettingsSection(
                        store = store,
                        voiceSettingsStoreOverride = voiceSettingsStore,
                    )
                }
            }
        }

        composeRule.onNodeWithTag("voice_settings_vocab_input").performScrollTo().performTextInput("PebbleBot")
        composeRule.onNodeWithTag("voice_settings_vocab_add").performScrollTo().performClick()
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("voice_settings_vocab_chip_PebbleBot").performScrollTo().assertIsDisplayed()
        assertTrue(voiceSettingsStore.current.customVocabularyTerms().contains("PebbleBot"))

        composeRule.onNodeWithTag("voice_settings_vocab_chip_PebbleBot", useUnmergedTree = true)
            .onChildren()
            .filterToOne(hasClickAction())
            .performClick()
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("voice_settings_vocab_chip_PebbleBot").assertDoesNotExist()
        assertFalse(voiceSettingsStore.current.customVocabularyTerms().contains("PebbleBot"))
    }

    @Test
    fun settingsVoicePolishSwitchFollowAndDedicatedModePersistsFields() {
        val store = newStore()
        val voiceSettingsStore = newVoiceSettingsStore(VoiceSettings(polishEnabled = true))

        composeRule.setContent {
            PebbleTheme(dark = false) {
                Column(modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                    VoiceInputSettingsSection(
                        store = store,
                        voiceSettingsStoreOverride = voiceSettingsStore,
                    )
                }
            }
        }

        composeRule.onNodeWithTag("voice_settings_polish_mode_follow").performScrollTo().assertIsSelected()
        composeRule.onNodeWithTag("voice_settings_polish_model_input").assertDoesNotExist()

        composeRule.onNodeWithTag("voice_settings_polish_mode_dedicated").performScrollTo().performClick()
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("voice_settings_polish_mode_dedicated").assertIsSelected()
        composeRule.onNodeWithTag("voice_settings_polish_model_input").performScrollTo().assertIsDisplayed()

        composeRule.onNodeWithTag("voice_settings_polish_mode_follow").performScrollTo().performClick()
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("voice_settings_polish_mode_follow").assertIsSelected()
        composeRule.onNodeWithTag("voice_settings_polish_model_input").assertDoesNotExist()
    }
}
