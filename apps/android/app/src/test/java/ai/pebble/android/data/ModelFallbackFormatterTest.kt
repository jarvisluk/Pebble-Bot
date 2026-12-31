package ai.pebble.android.data

import ai.pebble.android.i18n.L
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelFallbackFormatterTest {
    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun chatMessageAndRoutineRun_decodeModelFallbackAndPreserveLegacyCompat() {
        val legacyJson = """{"id":"msg_1","role":"assistant","from":"routine:Check","text":"All good."}"""
        val legacyMsg = json.decodeFromString(ChatMessage.serializer(), legacyJson)
        assertNull(legacyMsg.modelFallback)
        assertEquals("All good.", legacyMsg.body)

        val structuredJson = """
            {
              "id": "msg_2",
              "role": "assistant",
              "from": "routine:Morning Patrol",
              "text": "巡检正常",
              "modelFallback": {
                "fromHarness": "pi",
                "fromModel": "magpie/auto/deepseek-v4.1-flash:high",
                "fromDisplayName": "DeepSeek V4.1 Flash",
                "toHarness": "claude",
                "toModel": "claude-sonnet-4-6",
                "toDisplayName": "Claude Sonnet 4.6",
                "tier": "global_default",
                "routineName": "Morning Patrol"
              }
            }
        """.trimIndent()
        val msg = json.decodeFromString(ChatMessage.serializer(), structuredJson)
        assertNotNull(msg.modelFallback)
        assertEquals("DeepSeek V4.1 Flash", msg.modelFallback?.fromDisplayName)
        assertEquals("Claude Sonnet 4.6", msg.modelFallback?.toDisplayName)
        assertEquals("巡检正常", msg.body)

        val merged = mergeMessageUpdate(existing = msg, incoming = msg.copy(modelFallback = null))
        assertEquals(msg.modelFallback, merged.modelFallback)

        val runJson = """
            {
              "id": "tsk_1",
              "routineId": "patrol",
              "status": "ok",
              "output": "Healthy",
              "modelFallback": {
                "fromModel": "pi/magpie/auto/deepseek-v4.1-flash:high",
                "toModel": "claude-sonnet-4-6"
              }
            }
        """.trimIndent()
        val run = json.decodeFromString(RoutineRun.serializer(), runJson)
        assertNotNull(run.modelFallback)
        assertTrue(run.modelFallback!!.hasContent)
    }

    @Test
    fun formatModelFallbackNotice_humanizesAndLocalizesCleanly() {
        val prevLang = L.lang
        try {
            val tFor: (String) -> (String, Map<String, Any>) -> String = { locale ->
                { k, vars ->
                    L.lang = locale
                    if (vars.isEmpty()) L.t(k) else L.t(k, vars)
                }
            }
            val tZh = tFor("zh-CN")
            val tEn = tFor("en")

            val info = ModelFallbackInfo(
                fromHarness = "pi",
                fromModel = "magpie/auto/deepseek-v4.1-flash:high",
                fromDisplayName = "DeepSeek V4.1 Flash",
                toHarness = "claude",
                toModel = "claude-sonnet-4-6",
                toDisplayName = "Claude Sonnet 4.6",
                routineName = "Morning Patrol",
            )
            assertEquals(
                "原模型 DeepSeek V4.1 Flash 暂不可用，已自动改用 Claude Sonnet 4.6 执行",
                formatModelFallbackNotice(info, t = tZh),
            )
            assertEquals(
                "Morning Patrol · 原模型 DeepSeek V4.1 Flash 暂不可用，已自动改用 Claude Sonnet 4.6 执行",
                formatModelFallbackNotice(info, includeRoutineName = true, t = tZh),
            )

            // Humanize raw slugs when server display names are absent
            val rawOnly = ModelFallbackInfo(
                fromHarness = "pi",
                fromModel = "pi/magpie/auto/deepseek-v4.1-flash:high",
                toHarness = "claude",
                toModel = "claude-sonnet-4-6",
            )
            assertEquals(
                "Model DeepSeek V4.1 Flash was unavailable; ran with Claude Sonnet 4.6 instead.",
                formatModelFallbackNotice(rawOnly, t = tEn),
            )

            // Default fallback phrasing when model names are omitted
            assertEquals(
                "原模型暂不可用，已自动改用默认模型执行",
                formatModelFallbackNotice(ModelFallbackInfo(tier = "global_default"), t = tZh),
            )

            // Verify all 9 supported locales produce localized strings without legacy brackets
            for (locale in L.supportedLangs) {
                val rendered = formatModelFallbackNotice(info, t = tFor(locale))
                assertTrue("locale $locale rendered empty", rendered.isNotBlank())
                assertTrue("locale $locale missing from model", rendered.contains("DeepSeek V4.1 Flash"))
                assertTrue("locale $locale missing to model", rendered.contains("Claude Sonnet 4.6"))
                assertTrue("locale $locale leaked legacy bracket", !rendered.contains("[Model fallback:"))
            }
        } finally {
            L.lang = prevLang
        }
    }
}
