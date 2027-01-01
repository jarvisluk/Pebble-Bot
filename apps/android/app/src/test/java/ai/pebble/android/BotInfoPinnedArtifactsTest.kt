package ai.pebble.android

import ai.pebble.android.data.PinnedArtifact
import ai.pebble.android.data.StageKind
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.bots.pinnedArtifactIconRes
import ai.pebble.android.ui.bots.resolvePinnedArtifactSubtitle
import ai.pebble.android.ui.bots.shouldShowPinnedArtifactsSection
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.theme.PebbleIcons
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class BotInfoPinnedArtifactsTest {

    @Test
    fun hidesSectionOnlyWhenHideWhenEmptyAndListIsEmpty() {
        val sample = listOf(
            PinnedArtifact(
                botId = "bot_alpha",
                path = "artifacts/weekly-report.md",
                title = "Weekly Report",
                updatedAt = "2026-12-31T10:00:00Z",
            ),
        )
        assertFalse(shouldShowPinnedArtifactsSection(emptyList(), hideWhenEmpty = true))
        assertTrue(shouldShowPinnedArtifactsSection(emptyList(), hideWhenEmpty = false))
        assertTrue(shouldShowPinnedArtifactsSection(sample, hideWhenEmpty = true))
        assertTrue(shouldShowPinnedArtifactsSection(sample, hideWhenEmpty = false))
    }

    @Test
    fun mapsIconsByExtensionAndMimeType() {
        assertEquals(PebbleIcons.FormatListBulleted, pinnedArtifactIconRes(PinnedArtifact(path = "data/q4.xlsx")))
        assertEquals(PebbleIcons.FormatListBulleted, pinnedArtifactIconRes(PinnedArtifact(path = "data/q4.csv")))
        assertEquals(PebbleIcons.Code, pinnedArtifactIconRes(PinnedArtifact(path = "site/report.html")))
        assertEquals(PebbleIcons.Image, pinnedArtifactIconRes(PinnedArtifact(path = "img/diagram.png")))
        assertEquals(PebbleIcons.Image, pinnedArtifactIconRes(PinnedArtifact(path = "img/blob", mimeType = "image/webp")))
        assertEquals(PebbleIcons.Description, pinnedArtifactIconRes(PinnedArtifact(path = "docs/summary.md")))
    }

    @Test
    fun resolvesSubtitleForPresentAndMissingArtifacts() {
        val missingArt = PinnedArtifact(
            path = "artifacts/missing.pdf",
            title = "Archived Deck",
            updatedAt = "2026-12-30T10:00:00Z",
            missing = true,
        )
        assertEquals("File removed", resolvePinnedArtifactSubtitle(missingArt, "File removed"))

        val presentArt = PinnedArtifact(
            path = "artifacts/weekly-report.md",
            title = "Weekly Report",
            fileModTime = "2026-12-31T10:00:00Z",
            updatedAt = "2026-12-30T10:00:00Z",
            missing = false,
        )
        val subtitle = resolvePinnedArtifactSubtitle(presentArt, "File removed")
        assertTrue("expected non-empty timestamp subtitle", subtitle.isNotBlank())
        assertNotEquals("File removed", subtitle)
    }

    @Test
    fun stageFileTabUsesArtifactPathAndDisplayTitle() {
        val art = PinnedArtifact(
            botId = "bot_alpha",
            path = "artifacts/weekly-report.md",
            title = "Weekly Report",
        )
        val tab = StageStateOps.fileTab(path = art.path, title = art.displayTitle)
        assertEquals(StageKind.FILE, tab.kind)
        assertEquals("artifacts/weekly-report.md", tab.path)
        assertEquals("Weekly Report", tab.title)
    }

    @Test
    fun pinnedArtifactStringsExistAcrossSupportedLanguages() {
        val originalLang = L.lang
        try {
            val keys = listOf("pinnedArtifacts", "pinnedArtifactsEmpty", "unpinArtifact", "artifactFileMissing")
            for (lang in L.supportedLangs) {
                L.lang = lang
                for (key in keys) {
                    val value = L.t(key)
                    assertTrue("missing $key for $lang", value.isNotBlank() && value != key)
                }
            }
        } finally {
            L.lang = originalLang
        }
    }
}
