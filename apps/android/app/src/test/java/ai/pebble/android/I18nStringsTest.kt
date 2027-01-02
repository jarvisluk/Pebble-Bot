package ai.pebble.android

import ai.pebble.android.i18n.L
import ai.pebble.android.notify.NotificationHelper
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class I18nStringsTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    @Test
    fun supportsAllNineLocales() {
        assertEquals(listOf("en", "zh-CN", "zh-TW", "ja", "ko", "ru", "es", "fr", "de"), L.supportedLangs)
        for (loc in L.supportedLangs) {
            L.lang = loc
            val settings = L.t("settings")
            assertTrue("settings should be non-empty for $loc", settings.isNotBlank())
            assertNotEquals("settings key should resolve for $loc", "settings", settings)
        }
    }

    @Test
    fun resolvesSystemLocaleTagsIncludingTraditionalChinese() {
        assertEquals("zh-CN", L.resolveSystemLang(Locale.forLanguageTag("zh-CN")))
        assertEquals("zh-CN", L.resolveSystemLang(Locale.forLanguageTag("zh-Hans-CN")))
        assertEquals("zh-CN", L.resolveSystemLang(Locale.forLanguageTag("zh-SG")))
        assertEquals("zh-TW", L.resolveSystemLang(Locale.forLanguageTag("zh-TW")))
        assertEquals("zh-TW", L.resolveSystemLang(Locale.forLanguageTag("zh-HK")))
        assertEquals("zh-TW", L.resolveSystemLang(Locale.forLanguageTag("zh-MO")))
        assertEquals("zh-TW", L.resolveSystemLang(Locale.forLanguageTag("zh-Hant")))
        assertEquals("zh-TW", L.resolveSystemLang(Locale.forLanguageTag("zh-Hant-TW")))
        assertEquals("ja", L.resolveSystemLang(Locale.forLanguageTag("ja-JP")))
        assertEquals("ko", L.resolveSystemLang(Locale.forLanguageTag("ko-KR")))
        assertEquals("ru", L.resolveSystemLang(Locale.forLanguageTag("ru-RU")))
        assertEquals("es", L.resolveSystemLang(Locale.forLanguageTag("es-ES")))
        assertEquals("fr", L.resolveSystemLang(Locale.forLanguageTag("fr-FR")))
        assertEquals("de", L.resolveSystemLang(Locale.forLanguageTag("de-DE")))
        assertEquals("en", L.resolveSystemLang(Locale.forLanguageTag("en-US")))
        assertEquals("en", L.resolveSystemLang(Locale.forLanguageTag("pt-BR")))
    }

    @Test
    fun resolvesRussianFourFormAndEuropeanTwoFormPlurals() {
        L.lang = "ru"
        assertEquals("1 шаг", L.t("notifSteps", mapOf("n" to 1)))
        assertEquals("21 шаг", L.t("notifSteps", mapOf("n" to 21)))
        assertEquals("2 шага", L.t("notifSteps", mapOf("n" to 2)))
        assertEquals("4 шага", L.t("notifSteps", mapOf("n" to 4)))
        assertEquals("22 шага", L.t("notifSteps", mapOf("n" to 22)))
        assertEquals("0 шагов", L.t("notifSteps", mapOf("n" to 0)))
        assertEquals("5 шагов", L.t("notifSteps", mapOf("n" to 5)))
        assertEquals("11 шагов", L.t("notifSteps", mapOf("n" to 11)))
        assertEquals("12 шагов", L.t("notifSteps", mapOf("n" to 12)))
        assertEquals("14 шагов", L.t("notifSteps", mapOf("n" to 14)))
        assertEquals("111 шагов", L.t("notifSteps", mapOf("n" to 111)))
        assertEquals("1.5 шага", L.t("notifSteps", mapOf("n" to 1.5)))

        L.lang = "fr"
        assertEquals("0 projet", L.t("projectCount", mapOf("n" to 0)))
        assertEquals("1 projet", L.t("projectCount", mapOf("n" to 1)))
        assertEquals("2 projets", L.t("projectCount", mapOf("n" to 2)))

        L.lang = "de"
        assertEquals("1 Projekt", L.t("projectCount", mapOf("n" to 1)))
        assertEquals("2 Projekte", L.t("projectCount", mapOf("n" to 2)))

        L.lang = "es"
        assertEquals("1 proyecto", L.t("projectCount", mapOf("n" to 1)))
        assertEquals("2 proyectos", L.t("projectCount", mapOf("n" to 2)))

        L.lang = "en"
        assertEquals("0 projects", L.t("projectCount", mapOf("n" to 0)))
        assertEquals("1 project", L.t("projectCount", mapOf("n" to 1)))
        assertEquals("2 projects", L.t("projectCount", mapOf("n" to 2)))
    }

    @Test
    fun resolvesPushLocTemplatesAcrossAllNineLocales() {
        for (loc in L.supportedLangs) {
            L.lang = loc
            val title = NotificationHelper.resolvePushLocText(
                key = "push_project_diverged_title",
                args = listOf("Pebble"),
                fallback = "Repo sync diverged: Pebble",
            )
            assertTrue("push_project_diverged_title should contain Pebble for $loc", title.contains("Pebble"))
            assertNotEquals("push_project_diverged_title should resolve for $loc", "push_project_diverged_title", title)
        }

        L.lang = "zh-CN"
        assertEquals(
            "分支：main（Mac mini, Predator）",
            NotificationHelper.resolvePushLocText(
                key = "push_project_diverged_body_branch_peers",
                args = listOf("main", "Mac mini, Predator"),
                fallback = "Branch: main (Mac mini, Predator)",
            ),
        )
        assertEquals(
            "v0.3.280 启动自检失败，已自动恢复至 v0.3.279。",
            NotificationHelper.resolvePushLocText(
                key = "push_system_update_rollback_body",
                args = listOf("0.3.279", "0.3.280"),
                fallback = "Restored v0.3.279 after v0.3.280 failed startup health checks.",
            ),
        )
        assertEquals(
            "Fallback text",
            NotificationHelper.resolvePushLocText(
                key = "push_future_unknown_key",
                args = emptyList(),
                fallback = "Fallback text",
            ),
        )
    }
}
