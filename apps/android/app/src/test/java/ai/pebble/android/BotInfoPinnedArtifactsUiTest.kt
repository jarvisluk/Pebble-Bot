package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PinnedArtifact
import ai.pebble.android.ui.bots.BotInfoSheet
import ai.pebble.android.ui.bots.PinnedArtifactsBlock
import ai.pebble.android.ui.bots.pinnedArtifactIconRes
import ai.pebble.android.ui.bots.shouldShowPinnedArtifactsSection
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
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
class BotInfoPinnedArtifactsUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun appContext(): Context = ApplicationProvider.getApplicationContext()

    private fun newStore(
        lang: String = "en",
        artifacts: List<PinnedArtifact> = emptyList(),
    ): PebbleStore = PebbleStore(appContext()).apply {
        updateLangPref(lang, persist = false)
        bots = listOf(
            BotStatus(
                id = "bot_alpha",
                name = "Alpha",
                workspace = "/tmp/alpha",
                harness = "opencode",
                model = "gpt-5",
            ),
        )
        if (artifacts.isNotEmpty()) {
            pinnedArtifacts["bot_alpha"] = artifacts
        }
    }

    private fun sampleArtifacts(): List<PinnedArtifact> = listOf(
        PinnedArtifact(
            botId = "bot_alpha",
            path = "artifacts/weekly-report.md",
            title = "Weekly Report",
            mimeType = "text/markdown",
            updatedAt = "2026-12-31T10:00:00Z",
        ),
        PinnedArtifact(
            botId = "bot_alpha",
            path = "artifacts/missing.pdf",
            title = "Archived Deck",
            mimeType = "application/pdf",
            updatedAt = "2026-12-30T10:00:00Z",
            missing = true,
        ),
    )

    @Test
    fun visibilityAndIconMappingHelpers() {
        assertFalse(shouldShowPinnedArtifactsSection(emptyList(), hideWhenEmpty = true))
        assertTrue(shouldShowPinnedArtifactsSection(emptyList(), hideWhenEmpty = false))
        assertTrue(shouldShowPinnedArtifactsSection(sampleArtifacts(), hideWhenEmpty = true))

        assertEquals(
            PebbleIcons.FormatListBulleted,
            pinnedArtifactIconRes(PinnedArtifact(path = "data/report.xlsx")),
        )
        assertEquals(
            PebbleIcons.Code,
            pinnedArtifactIconRes(PinnedArtifact(path = "preview/page.html")),
        )
        assertEquals(
            PebbleIcons.Image,
            pinnedArtifactIconRes(PinnedArtifact(path = "img/chart.png")),
        )
        assertEquals(
            PebbleIcons.Description,
            pinnedArtifactIconRes(PinnedArtifact(path = "notes/readme.md")),
        )
    }

    @Test
    fun botInfoCompactHidesPinnedArtifactsWhenEmpty() {
        val store = newStore(lang = "en", artifacts = emptyList())
        composeRule.setContent {
            PebbleTheme(dark = false) {
                BotInfoSheet(
                    store = store,
                    botId = "bot_alpha",
                    onClose = {},
                    onDeletedBot = {},
                )
            }
        }
        composeRule.onAllNodesWithTag("botInfoPinnedArtifactsCompact").assertCountEquals(0)
        composeRule.onAllNodesWithText(store.t("pinnedArtifacts")).assertCountEquals(0)
        composeRule.onAllNodesWithText(store.t("pinnedArtifactsEmpty")).assertCountEquals(0)
    }

    @Test
    @Config(sdk = [34], qualifiers = "w840dp-h900dp-xhdpi")
    fun botInfoWideHidesPinnedArtifactsWhenEmpty() {
        val store = newStore(lang = "zh-CN", artifacts = emptyList())
        composeRule.setContent {
            PebbleTheme(dark = false) {
                BotInfoSheet(
                    store = store,
                    botId = "bot_alpha",
                    onClose = {},
                    onDeletedBot = {},
                )
            }
        }
        composeRule.onAllNodesWithTag("botInfoPinnedArtifactsOverview").assertCountEquals(0)
        composeRule.onAllNodesWithText(store.t("pinnedArtifacts")).assertCountEquals(0)
        composeRule.onAllNodesWithText(store.t("pinnedArtifactsEmpty")).assertCountEquals(0)
    }

    @Test
    fun botInfoCompactShowsPinnedArtifactsAndOpensNonMissingItems() {
        val store = newStore(lang = "en", artifacts = sampleArtifacts())
        val opened = mutableListOf<Pair<String, String>>()
        composeRule.setContent {
            PebbleTheme(dark = true) {
                BotInfoSheet(
                    store = store,
                    botId = "bot_alpha",
                    onClose = {},
                    onDeletedBot = {},
                    onOpenFile = { path, title -> opened += path to title },
                )
            }
        }

        composeRule.onNodeWithTag("botInfoPinnedArtifactsCompact").assertIsDisplayed()
        composeRule.onNodeWithText(store.t("pinnedArtifacts")).assertIsDisplayed()
        composeRule.onNodeWithText("2").assertIsDisplayed()
        composeRule.onNodeWithText("Weekly Report").assertIsDisplayed()
        composeRule.onNodeWithText("Archived Deck").assertIsDisplayed()
        composeRule.onNodeWithText(store.t("artifactFileMissing")).assertIsDisplayed()

        // Missing item is disabled and must not fire onOpenFile.
        composeRule.onNodeWithTag("pinnedArtifact.row.artifacts/missing.pdf").performScrollTo().performClick()
        assertTrue(opened.isEmpty())

        // Present item opens directly with path + displayTitle.
        composeRule.onNodeWithTag("pinnedArtifact.row.artifacts/weekly-report.md").performScrollTo().performClick()
        assertEquals(listOf("artifacts/weekly-report.md" to "Weekly Report"), opened)
    }

    @Test
    @Config(sdk = [34], qualifiers = "w840dp-h900dp-xhdpi")
    fun botInfoWideOverviewShowsPinnedArtifactsLocalizedAndOpensItem() {
        val store = newStore(lang = "zh-CN", artifacts = sampleArtifacts())
        val opened = mutableListOf<Pair<String, String>>()
        composeRule.setContent {
            PebbleTheme(dark = true) {
                BotInfoSheet(
                    store = store,
                    botId = "bot_alpha",
                    onClose = {},
                    onDeletedBot = {},
                    onOpenFile = { path, title -> opened += path to title },
                )
            }
        }

        composeRule.onNodeWithTag("botInfoPinnedArtifactsOverview").performScrollTo().assertIsDisplayed()
        composeRule.onNodeWithText(store.t("pinnedArtifacts")).performScrollTo().assertIsDisplayed()
        composeRule.onNodeWithText("2").performScrollTo().assertIsDisplayed()
        composeRule.onNodeWithText("Weekly Report").performScrollTo().assertIsDisplayed()
        composeRule.onNodeWithText(store.t("artifactFileMissing")).performScrollTo().assertIsDisplayed()

        composeRule.onNodeWithTag("pinnedArtifact.row.artifacts/weekly-report.md").performScrollTo().performClick()
        assertEquals(listOf("artifacts/weekly-report.md" to "Weekly Report"), opened)
    }

    @Test
    fun pinnedArtifactsBlockSupportsUnpinAndPreservesDetailEmptyState() {
        val store = newStore(lang = "en", artifacts = sampleArtifacts())
        val unpinned = mutableListOf<String>()
        composeRule.setContent {
            PebbleTheme(dark = false) {
                PinnedArtifactsBlock(
                    store = store,
                    botId = "bot_alpha",
                    onOpenFile = { _, _ -> },
                    onError = {},
                    hideWhenEmpty = false,
                    showCount = true,
                    onUnpin = { art ->
                        unpinned += art.path
                        store.pinnedArtifacts["bot_alpha"] =
                            store.pinnedArtifacts["bot_alpha"].orEmpty().filterNot { it.path == art.path }
                    },
                )
            }
        }

        composeRule.onNodeWithTag("pinnedArtifact.unpin.artifacts/weekly-report.md").performClick()
        composeRule.waitForIdle()
        assertEquals(listOf("artifacts/weekly-report.md"), unpinned)
        composeRule.onAllNodesWithText("Weekly Report").assertCountEquals(0)
        composeRule.onNodeWithText("Archived Deck").assertIsDisplayed()

        // Removing last item when hideWhenEmpty = false falls back to empty placeholder (BotDetailScreen behavior).
        composeRule.onNodeWithTag("pinnedArtifact.unpin.artifacts/missing.pdf").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("pinnedArtifactsEmpty")).assertIsDisplayed()
    }
}
