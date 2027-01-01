package ai.pebble.android.data

import ai.pebble.android.ui.chat.COMPOSER_GHOST_MAX_LINES
import ai.pebble.android.ui.chat.COMPOSER_INPUT_BOTTOM_PAD_DP
import ai.pebble.android.ui.chat.COMPOSER_INPUT_END_PAD_DP
import ai.pebble.android.ui.chat.COMPOSER_INPUT_GHOST_END_PAD_DP
import ai.pebble.android.ui.chat.COMPOSER_INPUT_MAX_LINES
import ai.pebble.android.ui.chat.COMPOSER_INPUT_MIN_HEIGHT_DP
import ai.pebble.android.ui.chat.COMPOSER_INPUT_START_PAD_DP
import ai.pebble.android.ui.chat.COMPOSER_INPUT_TOP_PAD_DP
import ai.pebble.android.ui.chat.COMPOSER_TEXT_LINE_HEIGHT_MULTIPLIER
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class ComposerPredictionLogicTest {
    @Test
    fun resolveActiveComposerPredictionRespectsGuardsAndMatchingIds() {
        val bot = BotStatus(
            id = "alpha",
            name = "Alpha",
            busy = false,
            queued = 0,
            session = SessionRecord(id = "ses_1", sessionId = "ses_1"),
            composerPrediction = ComposerPrediction(
                botId = "alpha",
                sessionId = "ses_1",
                messageId = "msg_2",
                text = "先部署 staging 验证",
                epoch = 5L,
            ),
        )
        val asst = ChatMessage(id = "msg_2", botId = "alpha", sessionId = "ses_1", role = "assistant", text = "Deploy staging or prod?")

        assertEquals(
            "先部署 staging 验证",
            resolveActiveComposerPrediction(
                enabled = true,
                bot = bot,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
            ),
        )

        // Disabled toggle hides immediately.
        assertEquals(
            "",
            resolveActiveComposerPrediction(
                enabled = false,
                bot = bot,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
            ),
        )

        // Any typing, attachment, voice, or running state hides immediately.
        assertEquals("", resolveActiveComposerPrediction(true, bot, "a", 0, false, 0, false, asst))
        assertEquals("", resolveActiveComposerPrediction(true, bot, "", 1, false, 0, false, asst))
        assertEquals("", resolveActiveComposerPrediction(true, bot, "", 0, false, 0, true, asst))
        assertEquals("", resolveActiveComposerPrediction(true, bot, "", 0, true, 0, false, asst))

        // Stale sessionId or messageId or non-assistant latest message hides immediately.
        assertEquals(
            "",
            resolveActiveComposerPrediction(
                true,
                bot.copy(session = SessionRecord(id = "ses_2", sessionId = "ses_2")),
                "",
                0,
                false,
                0,
                false,
                asst,
            ),
        )
        assertEquals(
            "",
            resolveActiveComposerPrediction(
                true,
                bot,
                "",
                0,
                false,
                0,
                false,
                ChatMessage(id = "msg_3", botId = "alpha", sessionId = "ses_1", role = "user", text = "next"),
            ),
        )
    }

    @Test
    fun applyEventEnforcesEpochAndMessageClearsStalePrediction() {
        val initial = listOf(BotStatus(id = "alpha", name = "Alpha"))
        val withPred = applyComposerPredictionEvent(
            initial,
            ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "msg_2", text = "继续推进", epoch = 5L),
        )
        assertEquals("继续推进", withPred[0].composerPrediction?.text)

        // Lower epoch is ignored.
        val stale = applyComposerPredictionEvent(
            withPred,
            ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "msg_1", text = "旧预测", epoch = 4L),
        )
        assertEquals("继续推进", stale[0].composerPrediction?.text)

        // Empty text clears.
        val cleared = applyComposerPredictionEvent(
            withPred,
            ComposerPrediction(botId = "alpha", text = "", epoch = 6L),
        )
        assertNull(cleared[0].composerPrediction)

        // Matching assistant keeps; new user message clears.
        val kept = clearStaleComposerPredictionOnMessage(
            withPred,
            ChatMessage(id = "msg_2", botId = "alpha", role = "assistant", text = "ok"),
        )
        assertEquals("继续推进", kept[0].composerPrediction?.text)

        val dropped = clearStaleComposerPredictionOnMessage(
            withPred,
            ChatMessage(id = "msg_3", botId = "alpha", role = "user", text = "hi"),
        )
        assertNull(dropped[0].composerPrediction)
    }

    @Test
    fun missingBackgroundModelHintAndOptimisticDismissEpochGuard() {
        assertFalse(isBackgroundModelConfigured(null))
        assertFalse(isBackgroundModelConfigured(BackgroundModelConfig(provider = "harness", configured = false, effectiveLabel = "")))
        assertTrue(isBackgroundModelConfigured(BackgroundModelConfig(provider = "openai", configured = true)))

        val bot = BotStatus(id = "alpha", name = "Alpha", busy = false, queued = 0)
        val asst = ChatMessage(id = "m1", botId = "alpha", role = "assistant", text = "Done")
        val unconfigured = SettingsData(
            backgroundModel = BackgroundModelConfig(provider = "harness", configured = false),
            composerPredictionsEnabled = true,
        )
        assertTrue(
            shouldShowComposerPredictionBgModelHint(
                allowComposerPrediction = true,
                settings = unconfigured,
                bot = bot,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                pendingForward = false,
                latestVisibleMessage = asst,
                dismissed = false,
            ),
        )
        assertFalse(
            shouldShowComposerPredictionBgModelHint(
                allowComposerPrediction = true,
                settings = unconfigured,
                bot = bot,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                pendingForward = false,
                latestVisibleMessage = asst,
                dismissed = true,
            ),
        )

        val epochs = mutableMapOf<String, Long>()
        val pred = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m1", text = "Deploy now", epoch = 500L)
        val withPred = applyComposerPredictionEvent(listOf(bot), pred, epochs)
        val dismissed = optimisticClearComposerPrediction(withPred, "alpha", epochs)
        assertNull(dismissed[0].composerPrediction)

        // Stale bot_status with older epoch 500 cannot resurrect after optimistic clear (epoch 501).
        val reconciled = reconcileBotComposerPrediction(bot.copy(composerPrediction = pred), epochs)
        assertNull(reconciled.composerPrediction)

        // Server clear tombstone at epoch 505 applies and blocks late 502.
        val serverCleared = applyComposerPredictionEvent(dismissed, ComposerPrediction(botId = "alpha", text = "", epoch = 505L), epochs)
        assertNull(serverCleared[0].composerPrediction)
        val staleAfter = applyComposerPredictionEvent(serverCleared, pred.copy(epoch = 502L), epochs)
        assertNull(staleAfter[0].composerPrediction)

        // Fresh prediction at epoch 510 applies cleanly.
        val fresh = applyComposerPredictionEvent(serverCleared, pred.copy(text = "Fresh next step", epoch = 510L), epochs)
        assertEquals("Fresh next step", fresh[0].composerPrediction?.text)
    }

    @Test
    fun resolveLatestVisibleMessageForPredictionSkipsInternalAndPrefersNewerLastMessage() {
        val oldAsst = ChatMessage(
            id = "m1",
            botId = "alpha",
            sessionId = "ses_1",
            role = "assistant",
            text = "Done",
            createdAt = "2026-12-31T10:00:00Z",
        )
        val internal = ChatMessage(
            id = "m2",
            botId = "alpha",
            sessionId = "ses_1",
            role = "internal",
            text = "wakeup",
            createdAt = "2026-12-31T10:01:00Z",
        )
        val newerUser = ChatMessage(
            id = "m3",
            botId = "alpha",
            sessionId = "ses_1",
            role = "user",
            text = "Next",
            createdAt = "2026-12-31T10:05:00Z",
        )

        assertEquals(oldAsst, resolveLatestVisibleMessageForPrediction(listOf(oldAsst, internal), null))
        assertEquals(oldAsst, resolveLatestVisibleMessageForPrediction(emptyList(), oldAsst))
        assertNull(resolveLatestVisibleMessageForPrediction(emptyList(), internal))
        assertEquals(newerUser, resolveLatestVisibleMessageForPrediction(listOf(oldAsst, internal), newerUser))
    }

    @Test
    fun resolveTriggerCandidateEnforcesAllGuards() {
        val enabledSettings = SettingsData(composerPredictionsEnabled = true)
        val disabledSettings = SettingsData(composerPredictionsEnabled = false)
        val bot = BotStatus(
            id = "alpha",
            name = "Alpha",
            busy = false,
            queued = 0,
            session = SessionRecord(id = "ses_1", sessionId = "ses_1"),
        )
        val asst = ChatMessage(
            id = "msg_10",
            botId = "alpha",
            sessionId = "ses_1",
            role = "assistant",
            text = "Want me to run the test suite?",
        )

        val ok = resolveComposerPredictionTriggerCandidate(
            isConnected = true,
            isChatVisible = true,
            inForeground = true,
            settings = enabledSettings,
            bot = bot,
            draftEmpty = true,
            attachmentCount = 0,
            pendingForward = false,
            running = false,
            queuedCount = 0,
            voiceActive = false,
            latestVisibleMessage = asst,
        )
        assertEquals(ComposerPredictionTriggerKey("alpha", "ses_1", "msg_10"), ok)

        // Foreground, visibility, connection, and toggle guards.
        assertNull(resolveComposerPredictionTriggerCandidate(false, true, true, enabledSettings, bot, true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, false, true, enabledSettings, bot, true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, false, enabledSettings, bot, true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, null, bot, true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, disabledSettings, bot, true, 0, false, false, 0, false, asst))

        // Composer input / turn state guards.
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, false, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 1, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, true, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, false, true, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot.copy(busy = true), true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot.copy(compacting = true), true, 0, false, false, 0, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, false, false, 1, false, asst))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, false, false, 0, true, asst))

        // Non-assistant, NO_REPLY, mismatched session (after reset), or already matching prediction.
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, false, false, 0, false, asst.copy(role = "user")))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot, true, 0, false, false, 0, false, asst.copy(text = "NO_REPLY")))
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, bot.copy(session = SessionRecord(id = "ses_2")), true, 0, false, false, 0, false, asst))

        val botWithMatchingPred = bot.copy(
            composerPrediction = ComposerPrediction(
                botId = "alpha",
                sessionId = "ses_1",
                messageId = "msg_10",
                text = "Run it now",
                epoch = 100L,
            ),
        )
        assertNull(resolveComposerPredictionTriggerCandidate(true, true, true, enabledSettings, botWithMatchingPred, true, 0, false, false, 0, false, asst))
    }

    @Test
    fun triggerControllerDebouncesFastBotSwitchAndCancelsPreviousPendingRequest() = runTest {
        val controller = ComposerPredictionTriggerController(
            debounceMs = COMPOSER_PREDICTION_DEBOUNCE_MS,
            nowMs = { testScheduler.currentTime },
        )
        val owner = Any()
        val triggered = mutableListOf<ComposerPredictionTriggerKey>()
        val keyA = ComposerPredictionTriggerKey("botA", "sesA", "mA1")
        val keyB = ComposerPredictionTriggerKey("botB", "sesB", "mB1")
        val keyC = ComposerPredictionTriggerKey("botC", "sesC", "mC1")

        controller.observeAndSchedule(
            owner = owner,
            botId = "botA",
            isActive = true,
            draftEmpty = true,
            candidate = keyA,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(150L)
        runCurrent()
        assertTrue(triggered.isEmpty())

        // Fast switch to botB cancels botA's pending trigger.
        controller.observeAndSchedule(
            owner = owner,
            botId = "botB",
            isActive = true,
            draftEmpty = true,
            candidate = keyB,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(150L)
        runCurrent()
        assertTrue(triggered.isEmpty())

        // Fast switch to botC cancels botB's pending trigger.
        controller.observeAndSchedule(
            owner = owner,
            botId = "botC",
            isActive = true,
            draftEmpty = true,
            candidate = keyC,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(349L)
        runCurrent()
        assertTrue(triggered.isEmpty())

        advanceTimeBy(1L)
        runCurrent()
        assertEquals(listOf(keyC), triggered)
    }

    @Test
    fun triggerControllerDeduplicatesSameMessageAndRespectsDismissAndLiveReply() = runTest {
        val controller = ComposerPredictionTriggerController(
            debounceMs = COMPOSER_PREDICTION_DEBOUNCE_MS,
            nowMs = { testScheduler.currentTime },
        )
        val owner = Any()
        val triggered = mutableListOf<ComposerPredictionTriggerKey>()
        val hydrated = mutableListOf<ComposerPrediction>()
        val key1 = ComposerPredictionTriggerKey("alpha", "ses_1", "m1")
        val key2 = ComposerPredictionTriggerKey("alpha", "ses_1", "m2")
        val key3 = ComposerPredictionTriggerKey("alpha", "ses_1", "m3")

        // 1. Initial entry: 350ms debounce, server returns cached prediction -> hydrated immediately.
        val cachedPred = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m1", text = "Proceed", epoch = 10L)
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key1,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k ->
                triggered.add(k)
                ComposerPredictionTriggerResp(status = "cached", prediction = cachedPred)
            },
            onResponse = { _, resp -> resp.prediction?.let { hydrated.add(it) } },
        )
        advanceTimeBy(350L)
        runCurrent()
        assertEquals(listOf(key1), triggered)
        assertEquals(listOf(cachedPred), hydrated)

        // 2. Background & return to foreground on same unchanged message -> deduplicated, 0 new calls.
        controller.onForegroundLost()
        advanceTimeBy(1_000L)
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key1,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(500L)
        runCurrent()
        assertEquals(listOf(key1), triggered)

        // 3. While already actively viewing this bot (>= 350ms), new assistant reply m2 arrives -> immediate trigger (0ms).
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key2,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        runCurrent()
        assertEquals(listOf(key1, key2), triggered)

        // 4. Manual dismiss on m2: even after switching away & returning or clearing triggered cache, m2 must NOT re-trigger.
        val bot = BotStatus(id = "alpha", session = SessionRecord(id = "ses_1"))
        val msg2 = ChatMessage(id = "m2", botId = "alpha", sessionId = "ses_1", role = "assistant", text = "All done")
        controller.recordDismissed(
            botId = "alpha",
            prediction = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m2", text = "Deploy"),
            bot = bot,
            latestVisibleMessage = msg2,
        )
        controller.clearTriggeredForReevaluation()
        controller.onChatDisposed(owner, "alpha")
        advanceTimeBy(500L)
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key2,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(500L)
        runCurrent()
        assertEquals(listOf(key1, key2), triggered)

        // 5. Newer assistant reply m3 arrives while staying on the bot -> triggers immediately.
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key3,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { k -> triggered.add(k); ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        runCurrent()
        assertEquals(listOf(key1, key2, key3), triggered)
    }

    @Test
    fun triggerControllerCancelsOnForegroundLossTypingAndGuardsDismissDuringInFlight() = runTest {
        val controller = ComposerPredictionTriggerController(
            debounceMs = COMPOSER_PREDICTION_DEBOUNCE_MS,
            nowMs = { testScheduler.currentTime },
        )
        val owner = Any()
        val key1 = ComposerPredictionTriggerKey("alpha", "ses_1", "m1")
        var callCount = 0

        // Backgrounding before 350ms cancels trigger and does NOT poison dedup.
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key1,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { callCount += 1; ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(200L)
        controller.onForegroundLost()
        advanceTimeBy(500L)
        runCurrent()
        assertEquals(0, callCount)

        // Typing before 350ms also cancels trigger.
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key1,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { callCount += 1; ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(150L)
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = false,
            candidate = null,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { callCount += 1; ComposerPredictionTriggerResp(status = "triggered") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(500L)
        runCurrent()
        assertEquals(0, callCount)

        // Dismiss while HTTP trigger is in-flight prevents stale cached prediction hydration.
        val deferred = CompletableDeferred<ComposerPredictionTriggerResp>()
        var appliedCount = 0
        controller.observeAndSchedule(
            owner = owner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key1,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = {
                callCount += 1
                deferred.await()
            },
            onResponse = { _, _ -> appliedCount += 1 },
        )
        advanceTimeBy(350L)
        runCurrent()
        assertEquals(1, callCount)

        controller.recordDismissed(
            botId = "alpha",
            prediction = null,
            bot = BotStatus(id = "alpha", session = SessionRecord(id = "ses_1")),
            latestVisibleMessage = ChatMessage(id = "m1", botId = "alpha", sessionId = "ses_1", role = "assistant", text = "Hi"),
        )
        deferred.complete(
            ComposerPredictionTriggerResp(
                status = "cached",
                prediction = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m1", text = "Late", epoch = 20L),
            ),
        )
        runCurrent()
        assertEquals(0, appliedCount)
        assertTrue(controller.isDismissed(key1))
    }

    @Test
    fun triggerControllerRetriesTransientSkipAndIsolatesOwners() = runTest {
        val controller = ComposerPredictionTriggerController(
            debounceMs = COMPOSER_PREDICTION_DEBOUNCE_MS,
            nowMs = { testScheduler.currentTime },
        )
        val mainOwner = Any()
        val sidebarOwner = Any()
        val key = ComposerPredictionTriggerKey("alpha", "ses_1", "m1")
        var calls = 0

        // Sidebar becomes active while occluded main owner reports inactive -> sidebar trigger still fires.
        controller.observeAndSchedule(
            owner = sidebarOwner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = {
                calls += 1
                if (calls == 1) ComposerPredictionTriggerResp(status = "skipped", reason = "busy")
                else ComposerPredictionTriggerResp(status = "triggered")
            },
            onResponse = { _, _ -> },
        )
        controller.observeAndSchedule(
            owner = mainOwner,
            botId = "alpha",
            isActive = false,
            draftEmpty = true,
            candidate = null,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = { error("inactive owner should not trigger") },
            onResponse = { _, _ -> },
        )
        advanceTimeBy(350L)
        runCurrent()
        assertEquals(1, calls)
        assertFalse(controller.isTriggered(key))

        // Because first response was transient skip ("busy"), next eligible observation retries and succeeds.
        controller.observeAndSchedule(
            owner = sidebarOwner,
            botId = "alpha",
            isActive = true,
            draftEmpty = true,
            candidate = key,
            scope = this,
            canStillTrigger = { true },
            executeTrigger = {
                calls += 1
                ComposerPredictionTriggerResp(status = "triggered")
            },
            onResponse = { _, _ -> },
        )
        runCurrent()
        assertEquals(2, calls)
        assertTrue(controller.isTriggered(key))
    }

    @Test
    fun triggerResponseJsonDecodesCachedAndSkippedPayloads() {
        val cachedJson = """{"status":"cached","reason":"cache_hit","prediction":{"botId":"alpha","sessionId":"ses_1","messageId":"m1","text":"Deploy staging","epoch":42,"createdAt":"2026-12-31T10:00:00Z"}}"""
        val cached = HubJson.decodeFromString<ComposerPredictionTriggerResp>(cachedJson)
        assertEquals("cached", cached.status)
        assertEquals("cache_hit", cached.reason)
        assertNotNull(cached.prediction)
        assertEquals("Deploy staging", cached.prediction?.text)
        assertEquals(42L, cached.prediction?.epoch)
        assertFalse(isTransientComposerPredictionSkip(cached))

        val skippedBusyJson = """{"status":"skipped","reason":"busy"}"""
        val skippedBusy = HubJson.decodeFromString<ComposerPredictionTriggerResp>(skippedBusyJson)
        assertEquals("skipped", skippedBusy.status)
        assertNull(skippedBusy.prediction)
        assertTrue(isTransientComposerPredictionSkip(skippedBusy))
        assertTrue(isTransientComposerPredictionSkip(ComposerPredictionTriggerResp(status = "skipped", reason = "peer_unreachable")))

        val skippedDismissedJson = """{"status":"skipped","reason":"dismissed"}"""
        val skippedDismissed = HubJson.decodeFromString<ComposerPredictionTriggerResp>(skippedDismissedJson)
        assertFalse(isTransientComposerPredictionSkip(skippedDismissed))
        assertFalse(isTransientComposerPredictionSkip(ComposerPredictionTriggerResp(status = "skipped", reason = "active_background_tasks")))
        assertFalse(isTransientComposerPredictionSkip(ComposerPredictionTriggerResp(status = "skipped", reason = "pending_interaction")))
        assertFalse(isTransientComposerPredictionSkip(ComposerPredictionTriggerResp(status = "skipped", reason = "transitional_reply")))
    }

    @Test
    fun silenceFirstPendingInteractionSuppressionAndClearForBots() {
        val pred = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m1", text = "Go with option A", epoch = 10L)
        val alpha = BotStatus(id = "alpha", name = "Alpha", busy = false, queued = 0, session = SessionRecord(id = "ses_1"), composerPrediction = pred)
        val beta = BotStatus(id = "beta", name = "Beta", composerPrediction = ComposerPrediction(botId = "beta", text = "Keep beta", epoch = 2L))
        val asst = ChatMessage(id = "m1", botId = "alpha", sessionId = "ses_1", role = "assistant", text = "Pick A or B?")
        val asstWithNextSteps = asst.copy(
            nextSteps = NextStepCard(title = "Next", options = listOf(NextStepOption(id = "a", label = "A", prompt = "Go A"))),
        )
        val pendingCard = ChatMessage(
            id = "c1",
            botId = "alpha",
            sessionId = "ses_1",
            role = "card",
            text = "Confirm",
            card = ChatCard(id = "c1", title = "Confirm", status = "pending", actions = listOf(ChatCardAction(id = "ok", label = "OK"))),
        )
        val userMsg = ChatMessage(id = "u1", botId = "alpha", sessionId = "ses_1", role = "user", text = "go")

        assertTrue(
            hasPendingComposerPredictionInteraction(
                botId = "alpha",
                sessionId = "ses_1",
                messages = listOf(userMsg, pendingCard, asst),
                latestVisibleMessage = asst,
                approvals = emptyList(),
                questions = emptyList(),
                secrets = emptyList(),
                takeovers = emptyList(),
            ),
        )
        assertTrue(
            hasPendingComposerPredictionInteraction(
                botId = "alpha",
                sessionId = "ses_1",
                messages = listOf(asst),
                latestVisibleMessage = asst,
                approvals = listOf(PendingApproval(id = "ap1", botId = "alpha", toolName = "bash")),
                questions = emptyList(),
                secrets = emptyList(),
                takeovers = emptyList(),
            ),
        )
        assertFalse(
            hasPendingComposerPredictionInteraction(
                botId = "alpha",
                sessionId = "ses_1",
                messages = listOf(pendingCard, userMsg, asst),
                latestVisibleMessage = asst,
                approvals = emptyList(),
                questions = emptyList(),
                secrets = emptyList(),
                takeovers = emptyList(),
            ),
        )

        assertEquals(
            "",
            resolveActiveComposerPrediction(
                enabled = true,
                bot = alpha,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asstWithNextSteps,
            ),
        )
        assertEquals(
            "",
            resolveActiveComposerPrediction(
                enabled = true,
                bot = alpha,
                draft = "",
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
                hasPendingInteraction = true,
            ),
        )
        assertNull(
            resolveComposerPredictionTriggerCandidate(
                isConnected = true,
                isChatVisible = true,
                inForeground = true,
                settings = SettingsData(composerPredictionsEnabled = true),
                bot = alpha.copy(composerPrediction = null),
                draftEmpty = true,
                attachmentCount = 0,
                pendingForward = false,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
                hasPendingInteraction = true,
            ),
        )

        val cleared = clearComposerPredictionForBots(listOf(alpha, beta), listOf("alpha"))
        assertNull(cleared[0].composerPrediction)
        assertEquals("Keep beta", cleared[1].composerPrediction?.text)
    }

    @Test
    fun composerGhostLayoutConstantsMatchInputTypographyAndAllowMultilineExpansion() {
        assertEquals(4, COMPOSER_GHOST_MAX_LINES)
        assertTrue(COMPOSER_GHOST_MAX_LINES in 3..COMPOSER_INPUT_MAX_LINES)
        assertEquals(48, COMPOSER_INPUT_MIN_HEIGHT_DP)
        assertEquals(12, COMPOSER_INPUT_TOP_PAD_DP)
        assertEquals(6, COMPOSER_INPUT_BOTTOM_PAD_DP)
        assertEquals(14, COMPOSER_INPUT_START_PAD_DP)
        assertEquals(14, COMPOSER_INPUT_END_PAD_DP)
        assertTrue(COMPOSER_INPUT_GHOST_END_PAD_DP in 1..COMPOSER_INPUT_END_PAD_DP)
        assertEquals(1.45f, COMPOSER_TEXT_LINE_HEIGHT_MULTIPLIER, 0.0001f)
    }

    @Test
    fun imeCompositionSuppressesGhostPredictionHintAndKeyInterception() {
        val pred = ComposerPrediction(botId = "alpha", sessionId = "ses_1", messageId = "m1", text = "继续推进", epoch = 10L)
        val alpha = BotStatus(id = "alpha", name = "Alpha", busy = false, queued = 0, session = SessionRecord(id = "ses_1"), composerPrediction = pred)
        val asst = ChatMessage(id = "m1", botId = "alpha", sessionId = "ses_1", role = "assistant", text = "Done.")

        assertEquals(
            "",
            resolveActiveComposerPrediction(
                enabled = true,
                bot = alpha,
                draft = "",
                isComposing = true,
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
            ),
        )
        assertEquals(
            "继续推进",
            resolveActiveComposerPrediction(
                enabled = true,
                bot = alpha,
                draft = "",
                isComposing = false,
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                latestVisibleMessage = asst,
            ),
        )
        assertFalse(
            shouldShowComposerPredictionBgModelHint(
                allowComposerPrediction = true,
                settings = SettingsData(composerPredictionsEnabled = true, backgroundModel = BackgroundModelConfig(configured = false)),
                bot = alpha.copy(composerPrediction = null),
                draft = "",
                isComposing = true,
                attachmentCount = 0,
                running = false,
                queuedCount = 0,
                voiceActive = false,
                pendingForward = false,
                latestVisibleMessage = asst,
                dismissed = false,
            ),
        )

        // Hardware keyboard Tab/Escape/Enter must yield to active IME composition.
        assertFalse(
            shouldAcceptComposerPredictionOnTab(
                isComposing = true,
                shiftPressed = false,
                ctrlPressed = false,
                metaPressed = false,
                autocompleteOpen = false,
                draftEmpty = true,
                ghostPrediction = "继续推进",
            ),
        )
        assertTrue(
            shouldAcceptComposerPredictionOnTab(
                isComposing = false,
                shiftPressed = false,
                ctrlPressed = false,
                metaPressed = false,
                autocompleteOpen = false,
                draftEmpty = true,
                ghostPrediction = "继续推进",
            ),
        )
        assertFalse(
            shouldDismissComposerPredictionOnEscape(
                isComposing = true,
                autocompleteOpen = false,
                hasPendingForwardOrReply = false,
                draftEmpty = true,
                ghostPrediction = "继续推进",
            ),
        )
        assertTrue(
            shouldDismissComposerPredictionOnEscape(
                isComposing = false,
                autocompleteOpen = false,
                hasPendingForwardOrReply = false,
                draftEmpty = true,
                ghostPrediction = "继续推进",
            ),
        )
        assertFalse(shouldHandleComposerEnterKey(isComposing = true, shiftPressed = false, autocompleteOpen = false))
        assertTrue(shouldHandleComposerEnterKey(isComposing = false, shiftPressed = false, autocompleteOpen = false))
    }
}
