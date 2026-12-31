package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardAction
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.NextStepCard
import ai.pebble.android.data.NextStepOption
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PendingQuestion
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.QuestionField
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.width
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w900dp-h1200dp-xxhdpi")
class ChatVisualSystemUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun newStore(lang: String = "en"): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref(lang)
            bots = listOf(BotStatus(id = "forge", name = "Forge"))
        }
    }

    @Test
    fun subBotTaskDemotesFromL3ToL1AndRespectsMaxWidthOnTablet() {
        val store = newStore("en")
        var taskState by mutableStateOf(
            BotTask(
                id = "tsk_ci",
                botId = "forge",
                kind = "worker",
                title = "CI auto-repair monitor",
                harness = "agy",
                status = "running",
                durationMs = 42_000.0,
            ),
        )
        var openedRef: StageRef? = null

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(modifier = Modifier.width(760.dp)) {
                        SubBotTimelineCard(
                            store = store,
                            botId = "forge",
                            task = taskState,
                            onOpenStageRef = { openedRef = it },
                        )
                    }
                }
            }
        }

        // Running -> L3 active light card capped at 460dp.
        composeRule.onNodeWithTag("chat.task.l3").assertIsDisplayed()
        composeRule.onAllNodesWithTag("chat.task.l1").assertCountEquals(0)
        val l3Width = composeRule.onNodeWithTag("chat.task.l3").getUnclippedBoundsInRoot().width
        assertTrue("Expected L3 task card width <= 460dp on tablet, got $l3Width", l3Width <= 461.dp)

        // Transition to completed -> smoothly demotes to L1 borderless light row.
        composeRule.runOnIdle {
            taskState = taskState.copy(status = "completed", durationMs = 195_000.0)
        }
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("chat.task.l1").assertIsDisplayed()
        composeRule.onAllNodesWithTag("chat.task.l3").assertCountEquals(0)
        composeRule.onNodeWithTag("chat.task.l1").performClick()
        assertEquals("tsk_ci", openedRef?.taskId)
    }

    @Test
    fun rippleDemotesFromL3ToL1WhenCompleted() {
        val store = newStore("en")
        val ref = StageRef(id = "ripple:rip_1", kind = "ripple", rippleId = "rip_1", title = "Fix 3 clients")
        store.ripples["forge"] = listOf(Ripple(id = "rip_1", botId = "forge", title = "Fix 3 clients", status = "active"))

        composeRule.setContent {
            PebbleTheme(dark = false) {
                Box(modifier = Modifier.width(760.dp)) {
                    SubBotTimelineCard(
                        store = store,
                        botId = "forge",
                        stageRef = ref,
                    )
                }
            }
        }

        composeRule.onNodeWithTag("chat.ripple.l3").assertIsDisplayed()
        composeRule.onAllNodesWithTag("chat.ripple.l1").assertCountEquals(0)

        composeRule.runOnIdle {
            store.ripples["forge"] = listOf(Ripple(id = "rip_1", botId = "forge", title = "Fix 3 clients", status = "completed"))
        }
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("chat.ripple.l1").assertIsDisplayed()
        composeRule.onAllNodesWithTag("chat.ripple.l3").assertCountEquals(0)
    }

    @Test
    fun actionCardAndNextStepDemoteToL1AndVaultAutoReuseRendersL1() {
        val store = newStore("en")
        var card by mutableStateOf(
            ChatCard(
                id = "card_tf",
                kind = "confirm",
                badge = "Approval",
                title = "Merge main and push TestFlight?",
                description = "All 3 clients are green.",
                status = "pending",
                actions = listOf(
                    ChatCardAction(id = "ok", label = "Push", style = "primary", kind = "confirm"),
                    ChatCardAction(id = "cancel", label = "Later", style = "secondary", kind = "dismiss"),
                ),
            ),
        )
        var nextStep by mutableStateOf(
            NextStepCard(
                title = "Next steps",
                options = listOf(
                    NextStepOption(id = "stage", label = "Open Stage terminal", style = "primary"),
                    NextStepOption(id = "notes", label = "Draft release notes"),
                ),
            ),
        )
        val vaultAutoCard = ChatCard(
            id = "card_vault",
            kind = "secret_receipt",
            code = "vault_auto_reused",
            title = "GitHub",
            resultSummary = "GitHub",
            status = "confirmed",
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("forge", 0, null)
                Column(modifier = Modifier.width(760.dp)) {
                    ActionCardView(store = store, card = card, botId = "forge")
                    ActionCardView(store = store, card = vaultAutoCard, botId = "forge")
                    NextStepCardView(
                        store = store,
                        botId = "forge",
                        messageId = "m1",
                        card = nextStep,
                        pal = pal,
                        hasLaterTurn = false,
                        isBotBusy = false,
                    )
                }
            }
        }

        // Active ActionCard -> L4 (<= 480dp), Active NextStep -> L3 (<= 460dp), Vault reuse -> L1.
        composeRule.onNodeWithTag("chat.card.l4").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.nextSteps.l3").assertIsDisplayed()
        composeRule.onAllNodesWithTag("chat.card.l1").assertCountEquals(1)
        val l4Width = composeRule.onNodeWithTag("chat.card.l4").getUnclippedBoundsInRoot().width
        val l3Width = composeRule.onNodeWithTag("chat.nextSteps.l3").getUnclippedBoundsInRoot().width
        assertTrue("Expected L4 ActionCard width <= 480dp, got $l4Width", l4Width <= 481.dp)
        assertTrue("Expected L3 NextStepCard width <= 460dp, got $l3Width", l3Width <= 461.dp)

        // Resolve both -> both collapse to L1 light rows.
        composeRule.runOnIdle {
            card = card.copy(status = "confirmed", resolvedLabel = "Pushed")
            nextStep = nextStep.copy(selectedOptionId = "stage", selectedLabel = "Open Stage terminal")
        }
        composeRule.waitForIdle()

        composeRule.onAllNodesWithTag("chat.card.l4").assertCountEquals(0)
        composeRule.onAllNodesWithTag("chat.card.l1").assertCountEquals(2)
        composeRule.onAllNodesWithTag("chat.nextSteps.l3").assertCountEquals(0)
        composeRule.onNodeWithTag("chat.nextSteps.l1").assertIsDisplayed()
    }

    @Test
    fun blockingL4CardsAndStageJumpAdaptToWideTabletAndNarrowPhoneInBothThemes() {
        val store = newStore("zh-CN")
        val approval = PendingApproval(
            id = "ap_1",
            botId = "forge",
            toolName = "git push origin main",
            kind = "shell",
            title = "Push to main",
            summary = "git push origin main",
        )
        val question = PendingQuestion(
            id = "q_1",
            botId = "forge",
            title = "Select release channel",
            fields = listOf(QuestionField(key = "ch", title = "Channel", type = "text")),
        )
        val secret = PendingSecretRequest(
            id = "sec_1",
            botId = "forge",
            label = "Apple App-Specific Password",
            reason = "Upload build to TestFlight",
        )
        val stageRef = StageRef(id = "term:1", kind = "terminal", title = "Stage terminal", subtitle = "mac-mini")

        var isDark by mutableStateOf(true)
        var viewportWidth by mutableStateOf(760.dp)

        composeRule.setContent {
            PebbleTheme(dark = isDark) {
                val pal = LocalPalette.current.bot("forge", 0, null)
                Column(modifier = Modifier.width(viewportWidth)) {
                    ApprovalCardView(store = store, approval = approval, pal = pal)
                    QuestionCardView(store = store, question = question, pal = pal)
                    SecretRequestCardView(store = store, request = secret)
                    StageJumpCard(store = store, ref = stageRef, onOpen = {})
                }
            }
        }

        // Wide dark mode: L4 cards cap at 480dp, L3 StageJump caps at 460dp.
        assertTrue(composeRule.onNodeWithTag("chat.approval.l4").getUnclippedBoundsInRoot().width <= 481.dp)
        assertTrue(composeRule.onNodeWithTag("chat.question.l4").getUnclippedBoundsInRoot().width <= 481.dp)
        assertTrue(composeRule.onNodeWithTag("chat.secret.l4").getUnclippedBoundsInRoot().width <= 481.dp)
        assertTrue(composeRule.onNodeWithTag("chat.stageJump.l3").getUnclippedBoundsInRoot().width <= 461.dp)

        // Narrow phone light mode (366dp content area): none overflow container width.
        composeRule.runOnIdle {
            isDark = false
            viewportWidth = 366.dp
        }
        composeRule.waitForIdle()

        assertTrue(composeRule.onNodeWithTag("chat.approval.l4").getUnclippedBoundsInRoot().width <= 367.dp)
        assertTrue(composeRule.onNodeWithTag("chat.question.l4").getUnclippedBoundsInRoot().width <= 367.dp)
        assertTrue(composeRule.onNodeWithTag("chat.secret.l4").getUnclippedBoundsInRoot().width <= 367.dp)
        assertTrue(composeRule.onNodeWithTag("chat.stageJump.l3").getUnclippedBoundsInRoot().width <= 367.dp)
    }

    @Test
    fun agentReplyAndErrorRenderAsBorderlessL1AndPreserveInteractions() {
        val store = newStore("en")
        val agentMsg = ChatMessage(
            id = "ar_1",
            role = "agent_reply",
            tools = listOf("rg", "git", "pebble"),
            text = "Checked all 3 clients.",
            durationMs = 1800.0,
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("forge", 0, null)
                Column(modifier = Modifier.fillMaxWidth()) {
                    MessageBubble(
                        store = store,
                        msg = agentMsg,
                        soft = pal.bubbleBg,
                        onPreviewMedia = {},
                        botId = "forge",
                        botName = "Forge",
                    )
                    ChatErrorCard(store = store, text = "HTTP 502 Bad Gateway")
                }
            }
        }

        composeRule.onNodeWithTag("chat.agentReply.l1").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.agentReply.l1").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText("Checked all 3 clients.", substring = true).assertIsDisplayed()

        composeRule.onNodeWithTag("chat.error.l1").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.error.l1").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("chatErrorTitle")).assertIsDisplayed()
    }
}
