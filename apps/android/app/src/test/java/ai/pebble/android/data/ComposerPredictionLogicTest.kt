package ai.pebble.android.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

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
}
