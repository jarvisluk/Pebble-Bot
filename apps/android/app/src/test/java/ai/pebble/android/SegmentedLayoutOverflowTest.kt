package ai.pebble.android

import ai.pebble.android.i18n.L
import ai.pebble.android.ui.theme.PebbleSegmentedLayout
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class SegmentedLayoutOverflowTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    @Test
    fun shortOptionsStaySingleRowSegmentedOnPhone() {
        L.lang = "en"
        assertFalse(
            "Short 2-option en sub-tabs should stay segmented on 328dp card",
            PebbleSegmentedLayout.shouldUseFlowChips(
                labels = listOf(L.t("botsSubActive"), L.t("botsSubTrash")),
                maxWidthDp = 328f,
            ),
        )
        assertFalse(
            "Short 3-option en theme selector should stay segmented on 328dp card",
            PebbleSegmentedLayout.shouldUseFlowChips(
                labels = listOf(L.t("followSystem"), L.t("themeLight"), L.t("themeDark")),
                maxWidthDp = 328f,
            ),
        )
        L.lang = "zh-CN"
        assertFalse(
            "Short 3-option zh-CN theme selector should stay segmented on 328dp card",
            PebbleSegmentedLayout.shouldUseFlowChips(
                labels = listOf(L.t("followSystem"), L.t("themeLight"), L.t("themeDark")),
                maxWidthDp = 328f,
            ),
        )
    }

    @Test
    fun longMultiLanguageOptionsWrapToFlowChipsOnCompactPhone() {
        val phoneCardWidthDp = 300f
        val highRiskChecks = listOf(
            "de" to listOf("vaultFieldSshModeGen", "vaultFieldSshModeImport"),
            "fr" to listOf("vaultDotEnvSplit", "vaultDotEnvGroup"),
            "ru" to listOf("rtFailoverAuto", "rtFailoverPrimaryOnly"),
            "es" to listOf("voiceEngineSystem", "voiceEngineLocal", "voiceEngineCustomApi"),
            "fr" to listOf("voicePolishModeFollowBg", "voicePolishModeDedicated"),
            "de" to listOf("ctxSubPolicy", "ctxSubDiagnostics"),
            "ja" to listOf("memSubItems", "memSubProfile", "memSubEngine"),
            "ru" to listOf("projectModeLocal", "projectModeRemote", "projectModeEmpty"),
            "fr" to listOf("memEmbedModeOff", "memEmbedModeLocal", "memEmbedModeCustom"),
            "es" to listOf("rtFilterAll", "rtFilterEnabled", "rtFilterError", "rtFilterDisabled"),
        )
        for ((lang, keys) in highRiskChecks) {
            L.lang = lang
            val labels = keys.map { L.t(it) }
            assertTrue(
                "Expected flow-chip fallback for $lang $keys ($labels) at ${phoneCardWidthDp}dp",
                PebbleSegmentedLayout.shouldUseFlowChips(labels = labels, maxWidthDp = phoneCardWidthDp),
            )
        }
    }

    @Test
    fun wideTabletKeepsSingleRowSegmentedForModerateLabels() {
        val tabletWidthDp = 640f
        L.lang = "de"
        assertFalse(
            "Tablet width should keep 2-option German context sub-tabs single-row segmented",
            PebbleSegmentedLayout.shouldUseFlowChips(
                labels = listOf(L.t("ctxSubPolicy"), L.t("ctxSubDiagnostics")),
                maxWidthDp = tabletWidthDp,
            ),
        )
        L.lang = "ja"
        assertFalse(
            "Tablet width should keep 3-option Japanese memory sub-tabs single-row segmented",
            PebbleSegmentedLayout.shouldUseFlowChips(
                labels = listOf(L.t("memSubItems"), L.t("memSubProfile"), L.t("memSubEngine")),
                maxWidthDp = tabletWidthDp,
            ),
        )
    }

    @Test
    fun allRemainingSegmentedButtonsEnforceSingleLineNoWrapEllipsis() {
        val candidates = listOf(
            File("src/main/java/ai/pebble/android/ui"),
            File("app/src/main/java/ai/pebble/android/ui"),
        )
        val uiRoot = candidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate Android ui source root from ${File(".").absolutePath}")

        val violations = mutableListOf<String>()
        uiRoot.walkTopDown().filter { it.isFile && it.extension == "kt" }.forEach { file ->
            val lines = file.readLines()
            lines.forEachIndexed { idx, line ->
                if (line.contains("SegmentedButton(")) {
                    val window = lines.subList(idx, minOf(lines.size, idx + 18)).joinToString("\n")
                    val ok = window.contains("maxLines = 1") &&
                        window.contains("softWrap = false") &&
                        window.contains("TextOverflow.Ellipsis")
                    if (!ok) {
                        violations += "${file.name}:${idx + 1}"
                    }
                }
            }
        }
        assertTrue(
            "Found SegmentedButton without maxLines=1 + softWrap=false + TextOverflow.Ellipsis: $violations",
            violations.isEmpty(),
        )
    }
}
