package ai.pebble.android

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.RoutineItem
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.bots.ROUTINE_PRESETS
import ai.pebble.android.ui.bots.RoutineEditorSheet
import ai.pebble.android.ui.bots.RoutineMode
import ai.pebble.android.ui.bots.RoutineSaveValidation
import ai.pebble.android.ui.bots.applyRoutinePreset
import ai.pebble.android.ui.bots.initialRoutineEditorInput
import ai.pebble.android.ui.bots.resolveRoutinePresetStripTitle
import ai.pebble.android.ui.bots.resolveRoutinePresets
import ai.pebble.android.ui.bots.validateAndBuildRoutineBody
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class RoutinePresetsUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun appContext(): Context = ApplicationProvider.getApplicationContext()

    private fun newStore(lang: String = "en"): PebbleStore =
        PebbleStore(appContext()).apply {
            updateLangPref(lang, persist = false)
        }

    @Test
    fun builtInPresetsMatchExpectedIdsAndCronSchedules() {
        assertEquals(
            listOf(
                "daily_branch_cleanup" to "0 21 * * *",
                "cross_bot_reconcile" to "30 12,20 * * *",
                "fleet_health_sentinel" to "0 */2 * * *",
                "morning_briefing" to "30 8 * * 1-5",
            ),
            ROUTINE_PRESETS.map { it.id to it.cron },
        )
    }

    @Test
    fun resolvesLocalizedPresetsAcrossAllSupportedLanguages() {
        val ctx = appContext()
        val enTitle = resolveRoutinePresetStripTitle(ctx, "en")
        val enPresets = resolveRoutinePresets(ctx, "en")
        assertEquals("Start from a template", enTitle)
        assertEquals(4, enPresets.size)
        assertEquals("Daily Branch & Worktree Cleanup", enPresets[0].name)
        assertEquals("Scan unmerged branches and dirty worktrees for cleanup", enPresets[0].description)
        assertTrue(enPresets[0].prompt.contains("Reply NO_REPLY if everything is clean"))
        assertEquals("Cross-Bot Approved Task Reconcile", enPresets[1].name)
        assertEquals("Fleet Health Sentinel", enPresets[2].name)
        assertEquals("Morning Schedule & Mail Brief", enPresets[3].name)
        assertEquals("Summarize today's calendar, key emails, and top todos", enPresets[3].description)

        val zhTitle = resolveRoutinePresetStripTitle(ctx, "zh-CN")
        val zhPresets = resolveRoutinePresets(ctx, "zh-CN")
        assertEquals("从推荐模板开始", zhTitle)
        assertEquals("每日未合入分支与工作区收口", zhPresets[0].name)
        assertEquals("扫描未合入分支与脏工作区，提醒收口清理", zhPresets[0].description)
        assertEquals("跨 Bot 已拍板未开工对账", zhPresets[1].name)
        assertEquals("全队健康哨兵", zhPresets[2].name)
        assertEquals("晨间日程与邮件简报", zhPresets[3].name)

        val zhTwTitle = resolveRoutinePresetStripTitle(ctx, "zh-TW")
        val zhTwPresets = resolveRoutinePresets(ctx, "zh-TW")
        assertNotEquals(zhTitle, zhTwTitle)
        assertNotEquals(zhPresets[0].name, zhTwPresets[0].name)

        for (lang in L.supportedLangs) {
            val stripTitle = resolveRoutinePresetStripTitle(ctx, lang)
            assertTrue("strip title blank for $lang", stripTitle.isNotBlank())
            val resolved = resolveRoutinePresets(ctx, lang)
            assertEquals(4, resolved.size)
            for (item in resolved) {
                assertTrue("name blank for $lang/${item.id}", item.name.isNotBlank())
                assertTrue("desc blank for $lang/${item.id}", item.description.isNotBlank())
                assertTrue("prompt blank for $lang/${item.id}", item.prompt.isNotBlank())
            }
            if (lang != "en") {
                assertNotEquals("strip title fell back to English for $lang", enTitle, stripTitle)
                assertNotEquals("preset name fell back to English for $lang", enPresets[0].name, resolved[0].name)
            }
        }
    }

    @Test
    fun applyRoutinePresetMapsToCronAndProducesValidBody() {
        val presets = resolveRoutinePresets(appContext(), "en")
        val base = initialRoutineEditorInput(null).copy(mode = RoutineMode.WEBHOOK, webhookTrigger = true)
        for (preset in presets) {
            val applied = applyRoutinePreset(base, preset)
            assertEquals(preset.name, applied.name)
            assertEquals(RoutineMode.CRON, applied.mode)
            assertEquals(preset.cron, applied.cron)
            assertEquals(preset.prompt, applied.prompt)
            assertFalse(applied.webhookTrigger)

            val res = validateAndBuildRoutineBody(applied)
            assertTrue("expected valid body for ${preset.id}, got $res", res is RoutineSaveValidation.Valid)
            val body = (res as RoutineSaveValidation.Valid).body
            assertEquals(preset.name, body["name"])
            assertEquals(0, body["everyMinutes"])
            assertEquals("", body["dailyAt"])
            assertEquals(preset.cron, body["cron"])
            assertEquals("", body["runAt"])
            assertEquals(preset.prompt, body["prompt"])
            assertEquals(false, body["webhookTrigger"])
        }
    }

    @Test
    fun createModeShowsTemplateStripAndPrefillsFieldsOnSelect() {
        val store = newStore("en")
        composeRule.setContent {
            PebbleTheme(dark = false) {
                RoutineEditorSheet(
                    store = store,
                    botId = "alpha",
                    routine = null,
                    onDismiss = {},
                )
            }
        }

        composeRule.onNodeWithTag("routine_preset_strip").assertIsDisplayed()
        composeRule.onNodeWithText("Start from a template").assertIsDisplayed()
        for (preset in ROUTINE_PRESETS) {
            composeRule.onNodeWithTag("routine_preset_${preset.id}").assertIsNotSelected()
        }

        composeRule.onNodeWithTag("routine_preset_daily_branch_cleanup").performClick()
        composeRule.onNodeWithTag("routine_preset_daily_branch_cleanup").assertIsSelected()
        composeRule.onNodeWithTag("routine_preset_morning_briefing").assertIsNotSelected()
        assertTrue(composeRule.onAllNodesWithText("0 21 * * *").fetchSemanticsNodes().size >= 2)
        assertTrue(
            composeRule.onAllNodesWithText("Daily Branch & Worktree Cleanup").fetchSemanticsNodes().size >= 2,
        )

        composeRule.onNodeWithTag("routine_preset_morning_briefing").performScrollTo().performClick()
        composeRule.onNodeWithTag("routine_preset_morning_briefing").assertIsSelected()
        composeRule.onNodeWithTag("routine_preset_daily_branch_cleanup").assertIsNotSelected()
        assertTrue(composeRule.onAllNodesWithText("30 8 * * 1-5").fetchSemanticsNodes().size >= 2)
        assertTrue(
            composeRule.onAllNodesWithText("Morning Schedule & Mail Brief").fetchSemanticsNodes().size >= 2,
        )
    }

    @Test
    fun createModeRendersChineseTemplatesWhenLangIsZhCN() {
        val store = newStore("zh-CN")
        composeRule.setContent {
            PebbleTheme(dark = true) {
                RoutineEditorSheet(
                    store = store,
                    botId = "alpha",
                    routine = null,
                    onDismiss = {},
                )
            }
        }

        composeRule.onNodeWithText("从推荐模板开始").assertIsDisplayed()
        composeRule.onNodeWithTag("routine_preset_fleet_health_sentinel").performScrollTo().performClick()
        composeRule.onNodeWithTag("routine_preset_fleet_health_sentinel").assertIsSelected()
        assertTrue(composeRule.onAllNodesWithText("0 */2 * * *").fetchSemanticsNodes().size >= 2)
        assertTrue(composeRule.onAllNodesWithText("全队健康哨兵").fetchSemanticsNodes().size >= 2)
    }

    @Test
    fun editModeHidesTemplateStrip() {
        val store = newStore("en")
        val existing = RoutineItem(
            id = "rt-existing",
            name = "Existing Routine",
            cron = "0 9 * * *",
            prompt = "Check status",
            enabled = true,
        )
        composeRule.setContent {
            PebbleTheme(dark = false) {
                RoutineEditorSheet(
                    store = store,
                    botId = "alpha",
                    routine = existing,
                    onDismiss = {},
                )
            }
        }

        composeRule.onNodeWithTag("routine_preset_strip").assertDoesNotExist()
    }
}
