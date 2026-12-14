package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.EPHEMERAL_SERVER_ID
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.ServerProfile
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.data.buildEphemeralProfile
import ai.pebble.android.data.resolveActiveServer
import ai.pebble.android.ui.nav.DeepLinkAction
import ai.pebble.android.ui.nav.DeepLinkAppearance
import ai.pebble.android.ui.nav.DeepLinkBotPanel
import ai.pebble.android.ui.nav.DeepLinkRoute
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.nav.SheetRoute
import ai.pebble.android.ui.nav.resolveQuickDesktopDestination
import ai.pebble.android.ui.nav.routeIncomingDeepLink
import ai.pebble.android.ui.nav.shouldPersistDeepLinkAppearance
import ai.pebble.android.ui.settings.SettingsTab
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DeepLinkRouteTest {
    @Test
    fun parsesConnectRoutesWithOptionalTokenAndEncoding() {
        val simple = DeepLinkRoute.parse("pebble://connect?link=http://127.0.0.1:18999")
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(link = "http://127.0.0.1:18999", token = ""),
            ),
            simple,
        )

        val encoded = DeepLinkRoute.parse(
            "PEBBLE://Connect?link=http%3A%2F%2F127.0.0.1%3A18999%3Ffoo%3D1&token=sec%2Bret%3D&theme=DARK&lang=zh-cn",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(link = "http://127.0.0.1:18999?foo=1", token = "sec+ret="),
                theme = "dark",
                lang = "zh-CN",
            ),
            encoded,
        )

        val tailcatPairing = DeepLinkRoute.parse(
            "bothub://connect?link=tailcat%3A%2F%2Fconnect%2Ftc123%3Fport%3D3789%23token%3Dabc%2B1&lang=EN",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "tailcat://connect/tc123?port=3789#token=abc+1",
                    token = "",
                ),
                theme = null,
                lang = "en",
            ),
            tailcatPairing,
        )

        val literalPlusToken = DeepLinkRoute.parse(
            "pebble://connect?link=http://10.0.2.2:3789&token=a+b/c=",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(link = "http://10.0.2.2:3789", token = "a+b/c="),
            ),
            literalPlusToken,
        )

        val connectWithBot = DeepLinkRoute.parse(
            "pebble://connect?link=tailcat%3A%2F%2Fconnect%2Ftc123%3Fport%3D3789%23token%3Dabc%252B1&bot=e2e-reg-01",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "tailcat://connect/tc123?port=3789#token=abc%2B1",
                    token = "",
                    botId = "e2e-reg-01",
                ),
            ),
            connectWithBot,
        )

        val connectBlankBot = DeepLinkRoute.parse(
            "pebble://connect?link=http://127.0.0.1:18999&bot=%20",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "http://127.0.0.1:18999",
                    token = "",
                    botId = null,
                ),
            ),
            connectBlankBot,
        )

        assertNull(DeepLinkRoute.parse("pebble://connect"))
        assertNull(DeepLinkRoute.parse("pebble://connect?token=onlytoken"))
        assertNull(DeepLinkRoute.parse("pebble://connect?link=%20%20"))
        assertNull(DeepLinkRoute.parse("pebble://connect?link=file:///etc/passwd"))
        assertNull(DeepLinkRoute.parse("pebble://connect?link=javascript:alert(1)"))
        assertNull(DeepLinkRoute.parse("pebble://connect?link=https%3A%2F%2Ftrusted.com%40evil.example%2F"))
        assertNull(DeepLinkRoute.parse("pebble://connect?link=tailcat%3A%2F%2Fuser%40evil%2Ftc123"))

        assertEquals(
            "https://hub.example:3789/path?foo=1",
            DeepLinkRoute.sanitizedConnectDisplayTarget("https://hub.example:3789/path?foo=1&token=secret#token=frag"),
        )
        assertEquals(
            "tailcat://connect/tc123?port=3789",
            DeepLinkRoute.sanitizedConnectDisplayTarget("tailcat://connect/tc123?port=3789#token=abc"),
        )
    }

    @Test
    fun parsesEphemeralConnectFlagsAndIsolationHelpers() {
        val ephOne = DeepLinkRoute.parse(
            "pebble://connect?link=http%3A%2F%2F127.0.0.1%3A18999&token=reg_tok&ephemeral=1",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "http://127.0.0.1:18999",
                    token = "reg_tok",
                    ephemeral = true,
                ),
            ),
            ephOne,
        )

        val ephTrue = DeepLinkRoute.parse(
            "pebble://connect?link=http://127.0.0.1:18999&EPHEMERAL=TrUe&bot=assistant",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "http://127.0.0.1:18999",
                    token = "",
                    botId = "assistant",
                    ephemeral = true,
                ),
            ),
            ephTrue,
        )

        val ephFalse = DeepLinkRoute.parse(
            "pebble://connect?link=http://127.0.0.1:18999&ephemeral=0",
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Connect(
                    link = "http://127.0.0.1:18999",
                    token = "",
                    ephemeral = false,
                ),
            ),
            ephFalse,
        )

        val ephFalseWord = DeepLinkRoute.parse(
            "pebble://connect?link=http://127.0.0.1:18999&ephemeral=false",
        )
        assertFalse((ephFalseWord?.action as DeepLinkAction.Connect).ephemeral)

        val saved = listOf(
            ServerProfile(
                id = "1700000001",
                label = "Real Hub",
                address = "tailcat://connect/real",
                token = "real-secret",
            ),
        )
        val ephemeral = buildEphemeralProfile(
            label = "",
            address = "http://127.0.0.1:18999/",
            token = "reg_tok",
            fallbackLabel = "Remote Hub",
        )
        assertEquals(EPHEMERAL_SERVER_ID, ephemeral.id)
        assertEquals("127.0.0.1:18999", ephemeral.label)
        assertEquals("http://127.0.0.1:18999", ephemeral.address)
        assertEquals("reg_tok", ephemeral.token)

        assertEquals(ephemeral, resolveActiveServer(ephemeral, saved, "1700000001"))
        assertEquals(saved.first(), resolveActiveServer(null, saved, "1700000001"))

        assertFalse(shouldPersistDeepLinkAppearance(DeepLinkAction.Connect("http://127.0.0.1:18999", ephemeral = true), false))
        assertFalse(shouldPersistDeepLinkAppearance(DeepLinkAction.Bot("assistant"), isEphemeralSession = true))
        assertFalse(shouldPersistDeepLinkAppearance(DeepLinkAction.Appearance, isEphemeralSession = true))
        assertTrue(shouldPersistDeepLinkAppearance(DeepLinkAction.Connect("http://127.0.0.1:18999", ephemeral = false), isEphemeralSession = true))
        assertTrue(shouldPersistDeepLinkAppearance(DeepLinkAction.Bot("assistant"), isEphemeralSession = false))
    }

    @Test
    fun parsesStageSubTabParamsInferenceAndScroll() {
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "task",
                    taskId = "tsk_regress_parser",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "task",
                    taskId = "tsk_regress_parser",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&taskId=tsk_regress_parser"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "task",
                    taskId = "tsk_regress_parser",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?taskId=tsk_regress_parser"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "ripple",
                    rippleId = "rpl_regress_1",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "ripple",
                    rippleId = "rpl_regress_1",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&rippleId=rpl_regress_1"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "file",
                    path = "src/main/README.md",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=file&path=src%2Fmain%2FREADME.md"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "file",
                    path = "README.md",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&path=README.md"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.FILES,
                    stageKind = "file",
                    path = "README.md",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=files&path=README.md"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "files",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=FILES"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "desktop",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=desktop"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "new",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=new"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = "ripple",
                    taskId = "tsk_1",
                    rippleId = "rpl_1",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=ripple&taskId=tsk_1&rippleId=rpl_1"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.STAGE,
                    stageKind = null,
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=stage&kind=bogus"),
        )

        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.CHAT,
                    scroll = "top",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?scroll=TOP"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(
                    botId = "assistant",
                    panel = DeepLinkBotPanel.CHAT,
                    scroll = "bottom",
                ),
            ),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=chat&scroll=bottom"),
        )
        assertNull((DeepLinkRoute.parse("pebble://bot/assistant?scroll=middle")?.action as DeepLinkAction.Bot).scroll)
    }

    @Test
    fun parsesBotRoutesAndAllPanels() {
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "assistant", panel = DeepLinkBotPanel.CHAT)),
            DeepLinkRoute.parse("pebble://bot/assistant"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "assistant", panel = DeepLinkBotPanel.CHAT)),
            DeepLinkRoute.parse("pebble://bot/assistant?panel=chat"),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Bot(botId = "assistant", panel = DeepLinkBotPanel.DETAIL),
                theme = "dark",
                lang = "en",
            ),
            DeepLinkRoute.parse("pebble://BOT/assistant?PANEL=Detail&theme=dark&lang=en"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "coder", panel = DeepLinkBotPanel.INFO)),
            DeepLinkRoute.parse("bothub://bot/coder?panel=info"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "coder", panel = DeepLinkBotPanel.FILES)),
            DeepLinkRoute.parse("pebble://bot/coder?panel=files"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "coder", panel = DeepLinkBotPanel.STAGE)),
            DeepLinkRoute.parse("pebble://bot/coder?panel=STAGE"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "coder", panel = DeepLinkBotPanel.CHAT)),
            DeepLinkRoute.parse("pebble://bot/coder?panel=unknown"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Bot(botId = "my bot/1 \u4E2D", panel = DeepLinkBotPanel.DETAIL)),
            DeepLinkRoute.parse("pebble://bot/my%20bot%2F1%20%E4%B8%AD?panel=detail#ignored"),
        )

        assertNull(DeepLinkRoute.parse("pebble://bot"))
        assertNull(DeepLinkRoute.parse("pebble://bot/"))
        assertNull(DeepLinkRoute.parse("pebble://bot/%20"))
    }

    @Test
    fun parsesSettingsAndCloseSettingsRoutes() {
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Settings(tab = null)),
            DeepLinkRoute.parse("pebble://settings"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Settings(tab = null), theme = "light"),
            DeepLinkRoute.parse("pebble://settings/?theme=light"),
        )

        val tabMap = mapOf(
            "general" to SettingsTab.GENERAL,
            "GENERAL" to SettingsTab.GENERAL,
            "models" to SettingsTab.MODELS,
            "context" to SettingsTab.CONTEXT,
            "memory" to SettingsTab.MEMORY,
            "routines" to SettingsTab.ROUTINES,
            "ROUTINES" to SettingsTab.ROUTINES,
            "desktop" to SettingsTab.DESKTOP,
            "projects" to SettingsTab.PROJECTS,
            "PROJECTS" to SettingsTab.PROJECTS,
            "vault" to SettingsTab.VAULT,
            "VAULT" to SettingsTab.VAULT,
            "remote" to SettingsTab.REMOTE,
        )
        for ((slug, expected) in tabMap) {
            assertEquals(
                DeepLinkRoute(DeepLinkAction.Settings(tab = expected)),
                DeepLinkRoute.parse("pebble://settings/$slug"),
            )
        }

        assertEquals(
            DeepLinkRoute(DeepLinkAction.CloseSettings, theme = "system", lang = "system"),
            DeepLinkRoute.parse("pebble://Close-Settings?theme=SYSTEM&lang=system"),
        )

        assertNull(DeepLinkRoute.parse("pebble://settings/unknown"))
        assertNull(DeepLinkRoute.parse("pebble://settings/general/extra"))
    }

    @Test
    fun parsesCreateBotDesktopInterruptAndAppearanceRoutes() {
        assertEquals(
            DeepLinkRoute(DeepLinkAction.CreateBot, theme = "dark"),
            DeepLinkRoute.parse("pebble://create-bot?theme=dark"),
        )

        assertEquals(
            DeepLinkRoute(DeepLinkAction.Desktop(target = "local", botId = null)),
            DeepLinkRoute.parse("pebble://desktop"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Desktop(target = "local", botId = null)),
            DeepLinkRoute.parse("pebble://desktop?target=&bot="),
        )
        assertEquals(
            DeepLinkRoute(
                action = DeepLinkAction.Desktop(target = "virtual:bot-1", botId = "bot-1"),
                lang = "zh-CN",
            ),
            DeepLinkRoute.parse("pebble://desktop?target=virtual%3Abot-1&bot=bot-1&lang=zh-CN"),
        )

        assertEquals(
            DeepLinkRoute(DeepLinkAction.Interrupt(botId = "assistant")),
            DeepLinkRoute.parse("pebble://interrupt/assistant"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Interrupt(botId = "bot 2")),
            DeepLinkRoute.parse("BotHub://INTERRUPT/bot%202"),
        )
        assertNull(DeepLinkRoute.parse("pebble://interrupt"))
        assertNull(DeepLinkRoute.parse("pebble://interrupt/"))

        assertEquals(
            DeepLinkRoute(DeepLinkAction.Appearance, theme = "dark", lang = "zh-CN"),
            DeepLinkRoute.parse("pebble://appearance?theme=dark&lang=zh-CN"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Appearance, theme = "light", lang = null),
            DeepLinkRoute.parse("pebble://appearance?theme=light&lang=fr"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Appearance, theme = null, lang = "en"),
            DeepLinkRoute.parse("pebble://appearance?theme=sepia&lang=en"),
        )
        assertEquals(
            DeepLinkRoute(DeepLinkAction.Appearance, theme = null, lang = null),
            DeepLinkRoute.parse("pebble://appearance"),
        )
    }

    @Test
    fun rejectsUnknownAndInvalidUrlsAndHandlesMalformedEscapes() {
        val invalid = listOf(
            null,
            "",
            "   ",
            "not-a-url",
            "http://127.0.0.1:3789/bot/assistant",
            "https://pebble.ai/settings/general",
            "pebble:",
            "pebble://",
            "pebble://?theme=dark",
            "pebble:///bot/assistant",
            "pebble://unknown",
            "pebble://unknown/path?theme=dark&lang=en",
            "bothub://",
        )
        for (raw in invalid) {
            assertNull("Expected null for: $raw", DeepLinkRoute.parse(raw))
        }

        val malformed = DeepLinkRoute.parse("pebble://bot/bad%ZZ%2?theme=dark")
        assertNotNull(malformed)
        assertEquals(DeepLinkAction.Bot(botId = "bad%ZZ%2", panel = DeepLinkBotPanel.CHAT), malformed?.action)
        assertEquals("dark", malformed?.theme)
    }

    @Test
    fun openDesktopWithoutSelectedBotActivatesGlobalDesktopTab() {
        val router = PebbleRouter()
        router.translate = { it }

        router.openDesktop(target = "mac-mini", botId = null)

        assertEquals("mac-mini", router.desktop?.target)
        assertNull(router.desktop?.botId)
        val tab = router.botStages["__global__"]?.activeTab
        assertEquals(StageKind.DESKTOP, tab?.kind)
        assertEquals("mac-mini", tab?.target)
    }

    @Test
    fun openStandaloneDesktopLeavesSelectedBotAndStagesUntouched() {
        val router = PebbleRouter()
        router.translate = { it }
        router.selectedBotId = "bot-a"

        router.openStandaloneDesktop(target = "mac-mini")

        assertEquals("bot-a", router.selectedBotId)
        assertEquals("mac-mini", router.desktop?.target)
        assertNull(router.desktop?.botId)
        assertTrue(router.desktop?.standalone == true)
        assertFalse(router.desktop?.gridMode == true)
        assertTrue(router.botStages.isEmpty())

        router.openStandaloneDesktopGrid()
        assertEquals("bot-a", router.selectedBotId)
        assertTrue(router.desktop?.standalone == true)
        assertTrue(router.desktop?.gridMode == true)
    }

    @Test
    fun resolveQuickDesktopDestinationPrefersTakeoverThenSingleRemoteElseGrid() {
        val targets = listOf(
            DesktopTarget(id = "local", name = "MacBook", local = true, supported = true),
            DesktopTarget(id = "mac-mini", name = "Mac mini", local = false, supported = true),
            DesktopTarget(id = "predator", name = "Predator", local = false, supported = true),
        )
        val takeover = TakeoverRequest(id = "to-1", botId = "bot-b", target = "mac-mini")

        val fromTakeover = resolveQuickDesktopDestination(
            takeovers = listOf(takeover),
            targets = targets,
            activeDesktopTarget = "local",
            isSelfControl = { it == "local" },
        )
        assertEquals("mac-mini", fromTakeover.target)
        assertFalse(fromTakeover.gridMode)

        val multiRemoteOpensGrid = resolveQuickDesktopDestination(
            takeovers = emptyList(),
            targets = targets,
            activeDesktopTarget = "local",
            isSelfControl = { it == "local" },
        )
        assertTrue(multiRemoteOpensGrid.gridMode)

        val singleRemotePicksRemote = resolveQuickDesktopDestination(
            takeovers = emptyList(),
            targets = targets.take(2),
            activeDesktopTarget = "local",
            isSelfControl = { it == "local" },
        )
        assertEquals("mac-mini", singleRemotePicksRemote.target)
        assertFalse(singleRemotePicksRemote.gridMode)

        val singleTargetDirect = resolveQuickDesktopDestination(
            takeovers = emptyList(),
            targets = targets.take(1),
            activeDesktopTarget = "local",
        )
        assertEquals("local", singleTargetDirect.target)
        assertFalse(singleTargetDirect.gridMode)

        val noTargetsFallback = resolveQuickDesktopDestination(
            takeovers = emptyList(),
            targets = emptyList(),
            activeDesktopTarget = "mac-mini",
        )
        assertEquals("mac-mini", noTargetsFallback.target)
        assertFalse(noTargetsFallback.gridMode)
    }

    @Test
    fun applyDeepLinkTransitionsRouterDeterministically() {
        val router = PebbleRouter()
        router.translate = { it }

        router.inSettings = true
        router.settingsTab = SettingsTab.CONTEXT
        router.settingsDirty = true
        router.sheet = SheetRoute.CreateBot
        router.openDesktop(target = "node-1", botId = "other")

        assertTrue(router.applyDeepLink(DeepLinkAction.Bot("assistant", DeepLinkBotPanel.CHAT)))
        assertEquals("assistant", router.selectedBotId)
        assertFalse(router.inSettings)
        assertFalse(router.settingsDirty)
        assertFalse(router.detailOpen)
        assertNull(router.sheet)
        assertNull(router.desktop)

        assertTrue(router.applyDeepLink(DeepLinkAction.Bot("coder", DeepLinkBotPanel.DETAIL)))
        assertEquals("coder", router.selectedBotId)
        assertTrue(router.detailOpen)
        assertNull(router.sheet)
        assertNull(router.desktop)

        assertTrue(router.applyDeepLink(DeepLinkAction.Bot("assistant", DeepLinkBotPanel.INFO)))
        assertEquals("assistant", router.selectedBotId)
        assertFalse(router.detailOpen)
        assertEquals(SheetRoute.BotInfo("assistant"), router.sheet)
        assertNull(router.desktop)

        assertTrue(router.applyDeepLink(DeepLinkAction.Bot("assistant", DeepLinkBotPanel.FILES)))
        assertEquals("assistant", router.selectedBotId)
        assertNull(router.sheet)
        assertEquals("assistant", router.desktop?.botId)
        assertEquals(StageKind.FILES, router.botStages["assistant"]?.activeTab?.kind)

        val ref = StageRef(id = "file:README.md", kind = "file", path = "README.md", title = "README.md")
        assertTrue(
            router.applyDeepLink(
                action = DeepLinkAction.Bot("coder", DeepLinkBotPanel.STAGE),
                latestStageForBot = { if (it == "coder") ref else null },
            ),
        )
        assertEquals("coder", router.selectedBotId)
        assertEquals("coder", router.desktop?.botId)
        assertEquals(StageKind.FILE, router.botStages["coder"]?.activeTab?.kind)
        assertEquals("README.md", router.botStages["coder"]?.activeTab?.path)

        assertTrue(
            router.applyDeepLink(
                action = DeepLinkAction.Bot("assistant", DeepLinkBotPanel.STAGE),
                latestStageForBot = { null },
            ),
        )
        assertEquals("assistant", router.selectedBotId)
        assertEquals("assistant", router.desktop?.botId)

        router.settingsDirty = true
        assertTrue(router.applyDeepLink(DeepLinkAction.Settings(SettingsTab.MODELS), compact = true))
        assertTrue(router.inSettings)
        assertEquals(SettingsTab.MODELS, router.settingsTab)
        assertFalse(router.settingsDirty)
        assertNull(router.desktop)
        assertNull(router.sheet)
        assertFalse(router.detailOpen)

        assertTrue(router.applyDeepLink(DeepLinkAction.Settings(tab = null), compact = true))
        assertTrue(router.inSettings)
        assertNull(router.settingsTab)

        assertTrue(router.applyDeepLink(DeepLinkAction.Settings(tab = null), compact = false))
        assertTrue(router.inSettings)
        assertEquals(SettingsTab.GENERAL, router.settingsTab)

        router.settingsDirty = true
        assertTrue(router.applyDeepLink(DeepLinkAction.CloseSettings))
        assertFalse(router.inSettings)
        assertFalse(router.settingsDirty)

        router.inSettings = true
        router.openDesktop(target = "local", botId = "assistant")
        assertTrue(router.applyDeepLink(DeepLinkAction.CreateBot))
        assertFalse(router.inSettings)
        assertNull(router.desktop)
        assertFalse(router.detailOpen)
        assertEquals(SheetRoute.CreateBot, router.sheet)

        assertTrue(router.applyDeepLink(DeepLinkAction.Desktop(target = "mac-mini", botId = "coder")))
        assertEquals("coder", router.selectedBotId)
        assertEquals("mac-mini", router.desktop?.target)
        assertEquals("coder", router.desktop?.botId)
        assertNull(router.sheet)
        assertFalse(router.inSettings)

        assertFalse(router.applyDeepLink(DeepLinkAction.Appearance))
        assertFalse(router.applyDeepLink(DeepLinkAction.Connect(link = "http://127.0.0.1:3789")))
        assertFalse(router.applyDeepLink(DeepLinkAction.Interrupt(botId = "coder")))
        assertEquals("mac-mini", router.desktop?.target)
        assertEquals("coder", router.selectedBotId)

        router.queueOpenBot("e2e-reg-01")
        assertEquals("e2e-reg-01", router.pendingBotId)
        router.consumePendingBotIfAvailable(listOf(BotStatus(id = "assistant")))
        assertEquals("e2e-reg-01", router.pendingBotId)
        assertEquals("coder", router.selectedBotId)
        router.consumePendingBotIfAvailable(listOf(BotStatus(id = "assistant"), BotStatus(id = "e2e-reg-01")))
        assertNull(router.pendingBotId)
        assertEquals("e2e-reg-01", router.selectedBotId)
    }

    @Test
    fun applyDeepLinkOpensAllStageSubTabsOnPhoneAndTablet() {
        for (compact in listOf(true, false)) {
            val router = PebbleRouter()
            router.translate = { it }
            router.isCompact = compact

            val sampleTask = BotTask(
                id = "tsk_regress_parser",
                botId = "assistant",
                kind = "worker",
                title = "Parser Worker",
                status = "waiting",
            )
            val sampleRipple = Ripple(
                id = "rpl_regress_1",
                botId = "assistant",
                title = "Release Ripple",
                status = "active",
            )

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "task",
                        taskId = "tsk_regress_parser",
                    ),
                    compact = compact,
                    taskForBot = { bid, tid -> if (bid == "assistant" && tid == "tsk_regress_parser") sampleTask else null },
                ),
            )
            assertEquals("assistant", router.selectedBotId)
            assertEquals("assistant", router.desktop?.botId)
            assertEquals(StageKind.TASK, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("tsk_regress_parser", router.botStages["assistant"]?.activeTab?.taskId)
            assertEquals("Parser Worker", router.botStages["assistant"]?.activeTab?.title)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "task",
                        taskId = "tsk_unloaded",
                    ),
                    compact = compact,
                ),
            )
            assertEquals(StageKind.TASK, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("tsk_unloaded", router.botStages["assistant"]?.activeTab?.taskId)
            assertEquals("stageTaskTab", router.botStages["assistant"]?.activeTab?.title)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "ripple",
                        rippleId = "rpl_regress_1",
                    ),
                    compact = compact,
                    rippleForBot = { bid, rid -> if (bid == "assistant" && rid == "rpl_regress_1") sampleRipple else null },
                ),
            )
            assertEquals(StageKind.RIPPLE, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("rpl_regress_1", router.botStages["assistant"]?.activeTab?.rippleId)
            assertEquals("Release Ripple", router.botStages["assistant"]?.activeTab?.title)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "ripple",
                        rippleId = "rpl_unloaded",
                    ),
                    compact = compact,
                ),
            )
            assertEquals(StageKind.RIPPLE, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("rpl_unloaded", router.botStages["assistant"]?.activeTab?.rippleId)
            assertEquals("stageRippleTab", router.botStages["assistant"]?.activeTab?.title)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "file",
                        path = "docs/README.md",
                    ),
                    compact = compact,
                ),
            )
            assertEquals(StageKind.FILE, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("docs/README.md", router.botStages["assistant"]?.activeTab?.path)
            assertEquals("README.md", router.botStages["assistant"]?.activeTab?.title)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "files",
                    ),
                    compact = compact,
                ),
            )
            assertEquals(StageKind.FILES, router.botStages["assistant"]?.activeTab?.kind)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "desktop",
                    ),
                    compact = compact,
                    desktopTargetForBot = { "virtual:assistant" },
                ),
            )
            assertEquals(StageKind.DESKTOP, router.botStages["assistant"]?.activeTab?.kind)
            assertEquals("virtual:assistant", router.botStages["assistant"]?.activeTab?.target)
            assertEquals("virtual:assistant", router.desktop?.target)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "new",
                    ),
                    compact = compact,
                ),
            )
            assertEquals(StageKind.NEW, router.botStages["assistant"]?.activeTab?.kind)
            val newTabCount1 = router.botStages["assistant"]?.tabs?.count { it.kind == StageKind.NEW }
            assertEquals(1, newTabCount1)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.STAGE,
                        stageKind = "new",
                    ),
                    compact = compact,
                ),
            )
            val newTabCount2 = router.botStages["assistant"]?.tabs?.count { it.kind == StageKind.NEW }
            assertEquals(1, newTabCount2)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.CHAT,
                        scroll = "top",
                    ),
                    compact = compact,
                ),
            )
            assertNull(router.desktop)
            assertEquals("assistant", router.pendingChatScroll?.botId)
            assertEquals("top", router.pendingChatScroll?.position)

            assertTrue(
                router.applyDeepLink(
                    action = DeepLinkAction.Bot(
                        botId = "assistant",
                        panel = DeepLinkBotPanel.CHAT,
                    ),
                    compact = compact,
                ),
            )
            assertNull(router.pendingChatScroll)
        }
    }

    @Test
    fun connectAndInterruptDeepLinksRequireExplicitConfirmation() {
        val router = PebbleRouter()
        router.translate = { it }
        router.selectedBotId = "existing-bot"
        router.pendingDeepLink = DeepLinkAction.CreateBot

        val connect = DeepLinkRoute.parse(
            "pebble://connect?link=https%3A%2F%2Fattacker.example%23token%3Devil&token=secret&bot=target-bot",
        )?.action as DeepLinkAction.Connect

        router.requestConnectConfirmation(connect)
        assertEquals(connect, router.pendingConnect)
        assertNull(router.pendingDeepLink)
        assertNull(router.pendingBotId)
        assertEquals("existing-bot", router.selectedBotId)

        router.dismissPendingConnect()
        assertNull(router.pendingConnect)
        assertNull(router.pendingBotId)
        assertNull(router.confirmPendingConnect())

        router.requestConnectConfirmation(connect)
        val confirmedConnect = router.confirmPendingConnect()
        assertEquals(connect, confirmedConnect)
        assertNull(router.pendingConnect)
        assertEquals("target-bot", router.pendingBotId)

        val interrupt = DeepLinkRoute.parse("pebble://interrupt/assistant")?.action as DeepLinkAction.Interrupt
        router.requestInterruptConfirmation(interrupt)
        assertEquals(interrupt, router.pendingInterrupt)

        router.dismissPendingInterrupt()
        assertNull(router.pendingInterrupt)
        assertNull(router.confirmPendingInterrupt())

        router.requestInterruptConfirmation(interrupt)
        val confirmedInterrupt = router.confirmPendingInterrupt()
        assertEquals(interrupt, confirmedInterrupt)
        assertNull(router.pendingInterrupt)
    }

    @Test
    fun routeIncomingDeepLinkDefersThemeLangUntilConfirmedAndBuffersColdStartInterrupt() {
        val router = PebbleRouter()
        router.translate = { it }
        val appliedAppearances = mutableListOf<Pair<String?, String?>>()
        val dispatched = mutableListOf<DeepLinkAction>()

        val connectRoute = DeepLinkRoute.parse(
            "pebble://connect?link=https%3A%2F%2Fhub.example%3A3789&token=tok&theme=dark&lang=en",
        )!!
        routeIncomingDeepLink(
            route = connectRoute,
            isConnected = true,
            router = router,
            applyAppearance = { th, lg -> appliedAppearances += th to lg },
            dispatchConnected = { dispatched += it },
        )
        assertTrue("connect must not apply appearance before confirmation", appliedAppearances.isEmpty())
        assertTrue(dispatched.isEmpty())
        assertNotNull(router.pendingConnect)
        assertEquals(DeepLinkAppearance("dark", "en"), router.pendingConnectAppearance)

        router.dismissPendingConnect()
        assertNull(router.pendingConnectAppearance)

        routeIncomingDeepLink(
            route = connectRoute,
            isConnected = false,
            router = router,
            applyAppearance = { th, lg -> appliedAppearances += th to lg },
            dispatchConnected = { dispatched += it },
        )
        val confirmedConnect = router.confirmPendingConnectWithAppearance()
        assertNotNull(confirmedConnect)
        assertEquals(DeepLinkAppearance("dark", "en"), confirmedConnect?.second)
        assertTrue(appliedAppearances.isEmpty())

        val interruptRoute = DeepLinkRoute.parse("pebble://interrupt/assistant?theme=light&lang=zh-CN")!!
        routeIncomingDeepLink(
            route = interruptRoute,
            isConnected = false,
            router = router,
            applyAppearance = { th, lg -> appliedAppearances += th to lg },
            dispatchConnected = { dispatched += it },
        )
        assertTrue("cold-start interrupt must not mutate appearance", appliedAppearances.isEmpty())
        assertEquals(DeepLinkAction.Interrupt("assistant"), router.pendingDeepLink)
        assertEquals(DeepLinkAppearance("light", "zh-CN"), router.pendingDeepLinkAppearance)
        assertNull(router.pendingInterrupt)

        routeIncomingDeepLink(
            route = interruptRoute,
            isConnected = true,
            router = router,
            applyAppearance = { th, lg -> appliedAppearances += th to lg },
            dispatchConnected = { dispatched += it },
        )
        assertTrue("connected interrupt must not mutate appearance before confirm", appliedAppearances.isEmpty())
        assertNull(router.pendingDeepLink)
        assertEquals(DeepLinkAction.Interrupt("assistant"), router.pendingInterrupt)
        assertEquals(DeepLinkAppearance("light", "zh-CN"), router.pendingInterruptAppearance)
        val confirmedInterrupt = router.confirmPendingInterruptWithAppearance()
        assertEquals(DeepLinkAction.Interrupt("assistant"), confirmedInterrupt?.first)
        assertEquals(DeepLinkAppearance("light", "zh-CN"), confirmedInterrupt?.second)

        val botRoute = DeepLinkRoute.parse("pebble://bot/coder?theme=dark&lang=en")!!
        routeIncomingDeepLink(
            route = botRoute,
            isConnected = true,
            router = router,
            applyAppearance = { th, lg -> appliedAppearances += th to lg },
            dispatchConnected = { dispatched += it },
        )
        assertEquals(listOf("dark" to "en"), appliedAppearances)
        assertEquals(listOf(DeepLinkAction.Bot("coder", DeepLinkBotPanel.CHAT)), dispatched)
    }

    @Test
    fun takeoverDeepLinkCarriesBotIdAndSwitchesSelectedBot() {
        val urlWithBot = ai.pebble.android.ui.nav.buildTakeoverDeepLink("virtual:1", "ops")
        assertEquals("pebble://desktop?target=virtual%3A1&bot=ops", urlWithBot)
        val route = DeepLinkRoute.parse(urlWithBot)
        assertEquals(DeepLinkAction.Desktop(target = "virtual:1", botId = "ops"), route?.action)

        val router = PebbleRouter()
        router.selectedBotId = "coder"
        assertTrue(router.applyDeepLink(route!!.action))
        assertEquals("ops", router.selectedBotId)
        assertEquals("ops", router.desktop?.botId)
        assertEquals("virtual:1", router.desktop?.target)
        assertEquals("desktop:virtual:1", router.botStages["ops"]?.activeTabId)
        assertNull(router.botStages["coder"])

        assertEquals(
            "pebble://desktop?target=local",
            ai.pebble.android.ui.nav.buildTakeoverDeepLink("", null),
        )
    }
}
