package ai.pebble.android
import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.BotTask; import ai.pebble.android.data.BotTaskEvent; import ai.pebble.android.data.BotsResp; import ai.pebble.android.data.CreateBotRequest; import ai.pebble.android.data.CANONICAL_PERMISSION_MODES; import ai.pebble.android.data.CLIENT_PROTOCOL; import ai.pebble.android.data.CacheProbeCancelResp; import ai.pebble.android.data.CacheProbeJob; import ai.pebble.android.data.CacheProfileDeleteResp; import ai.pebble.android.data.CacheWindowProfile; import ai.pebble.android.data.CacheWindowsResponse; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.CompactModelDisplay; import ai.pebble.android.data.ContextFillLevel; import ai.pebble.android.data.ContextRotationRecord; import ai.pebble.android.data.ContextStatsSummary; import ai.pebble.android.data.DEFAULT_CONTEXT_WINDOW_TOKENS; import ai.pebble.android.data.HarnessInfo; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.NodeInfo; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PendingApproval; import ai.pebble.android.data.PendingChatInsert; import ai.pebble.android.data.PendingQuestion; import ai.pebble.android.data.PermissionCapabilities; import ai.pebble.android.data.ServerInfo; import ai.pebble.android.data.SessionContextConfig; import ai.pebble.android.data.SessionRecord; import ai.pebble.android.data.SettingsData; import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageOpenEvent; import ai.pebble.android.data.StageRef; import ai.pebble.android.data.TakeoverRequest; import ai.pebble.android.data.TaskPlacementView; import ai.pebble.android.data.TaskDiffResult; import ai.pebble.android.data.applyBotSessionContextPatch; import ai.pebble.android.data.applyContextRotationToSession; import ai.pebble.android.data.buildPairingLink; import ai.pebble.android.data.clampPermissionModeFor; import ai.pebble.android.data.computeContextFillState; import ai.pebble.android.data.computeContextThermal; import ai.pebble.android.data.countToolCalls; import ai.pebble.android.data.effectiveNewContextTokens; import ai.pebble.android.data.effectiveSavedTokens; import ai.pebble.android.data.findGroupedModel; import ai.pebble.android.data.formatCacheBounds; import ai.pebble.android.data.formatCacheDurationSec; import ai.pebble.android.data.formatCacheTargetLabel; import ai.pebble.android.data.formatCacheWindowTtl; import ai.pebble.android.data.formatCompactModelLabelWithLogo; import ai.pebble.android.data.formatCompactModelName; import ai.pebble.android.data.formatCompactModelSummary; import ai.pebble.android.data.ModelLogoVendor; import ai.pebble.android.data.resolveHarnessLogoVendor; import ai.pebble.android.data.formatCompactTokens; import ai.pebble.android.data.formatDurationMs; import ai.pebble.android.data.formatTokenSpeed; import ai.pebble.android.data.formatLastMessagePreview; import ai.pebble.android.data.formatModelDisplayName; import ai.pebble.android.data.formatPercent; import ai.pebble.android.data.groupModelVariants; import ai.pebble.android.data.humanizeModelSlug; import ai.pebble.android.data.localizedRotationReason
import ai.pebble.android.data.mapToJsonObject; import ai.pebble.android.data.maskedPairingLink; import ai.pebble.android.data.normalizeAddress; import ai.pebble.android.data.normalizePermissionMode; import ai.pebble.android.data.normalizeSupportedPermissionModes; import ai.pebble.android.data.pickLastPreviewMessage; import ai.pebble.android.data.pickModelVariant; import ai.pebble.android.data.resolveCatalogForModel; import ai.pebble.android.data.resolveDefaultModel; import ai.pebble.android.data.resolveGroupDisplayName; import ai.pebble.android.data.splitCompactModelDisplay; import ai.pebble.android.data.splitThinkingLevelSuffix; import ai.pebble.android.data.resolveEffectiveBotModel; import ai.pebble.android.data.shouldSuppressAgentReplyPreview; import ai.pebble.android.data.stripLinkFragment; import ai.pebble.android.data.supportedPermissionModesFor; import ai.pebble.android.ui.chat.buildChatSettingsPatch; import ai.pebble.android.ui.chat.formatAgentReplyPillMeta; import ai.pebble.android.ui.chat.formatContextFillText; import ai.pebble.android.ui.chat.formatReplyContextMeta; import ai.pebble.android.ui.chat.formatRotationSummary; import kotlinx.serialization.encodeToString; import java.time.Instant; import ai.pebble.android.ui.desktop.BotStageState; import ai.pebble.android.ui.desktop.StageStateOps; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.chat.MarkdownBlock; import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.TableAlign; import ai.pebble.android.ui.chat.buildInlineMarkdown; import ai.pebble.android.ui.chat.formatChatErrorPill; import ai.pebble.android.ui.chat.formatChatErrorTitle; import ai.pebble.android.ui.chat.localizeRoutineReceiptText; import ai.pebble.android.ui.chat.parseChatError; import ai.pebble.android.ui.chat.renderMathAnnotated; import ai.pebble.android.ui.theme.PebblePalette; import ai.pebble.android.ui.theme.botColorHex; import ai.pebble.android.ui.theme.pebbleHash; import ai.pebble.android.ui.theme.normalizePebbleAvatar; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertTrue; import org.junit.Test
class PebbleCoreTest {
    @Test fun normalizeAddressHandlesAllSchemesAndTokens() {
        val tc = normalizeAddress("tailcat://connect/tc123?port=3789#token=secret%2B1"); assertEquals("tailcat://connect/tc123?port=3789", tc.cleanAddress); assertEquals("secret+1", tc.token); assertTrue(tc.isTailcat); assertFalse(tc.isTailscale); val ts = normalizeAddress("tailscale://mac-mini.ts.net:3789#token=abc"); assertEquals("tailscale://mac-mini.ts.net:3789", ts.cleanAddress); assertEquals("abc", ts.token); assertTrue(ts.isTailscale); val lan = normalizeAddress("192.168.1.10:3789/"); assertEquals("http://192.168.1.10:3789", lan.cleanAddress); assertEquals("", lan.token); assertFalse(lan.isTailcat)
    }
    @Test fun markdownParserSplitsCodeHeadingsListsAndQuotes() {
        val blocks = MarkdownParser.parse(
            """
            # Title
            > Quote line

            - item one
            - item two

            ```kotlin
            println("hi")
            ```
            """.trimIndent(),
        )
        assertEquals(4, blocks.size); assertTrue(blocks[0] is MarkdownBlock.Heading); assertTrue(blocks[1] is MarkdownBlock.Quote); assertTrue(blocks[2] is MarkdownBlock.ListBlock); val code = blocks[3] as MarkdownBlock.Code; assertEquals("kotlin", code.lang); assertEquals("println(\"hi\")", code.body)
    }
    @Test fun storeHelpersAndLenientDecodingWork() {
        assertEquals("claude-sonnet-4", resolveDefaultModel("claude-sonnet-4", "claude")); assertEquals("openai/gpt-5", resolveDefaultModel("openai/gpt-5", "opencode")); assertEquals("", resolveDefaultModel("openai/gpt-5", "claude")); assertEquals("gemini-4-neon-medium", resolveDefaultModel("gemini-4-neon-medium", "agy", "agy")); assertEquals("", resolveDefaultModel("gemini-4-neon-medium", "opencode", "agy")); assertEquals(5, countToolCalls(listOf("bash×3", "read_file", "grep"))); assertEquals("1m 5s", formatDurationMs(65_000.0)); assertEquals("", formatTokenSpeed(null, 1000.0)); assertEquals("", formatTokenSpeed(0, 1000.0)); assertEquals("", formatTokenSpeed(100, 0.0)); assertEquals("", formatTokenSpeed(1, 30_000.0)); assertEquals("46.7", formatTokenSpeed(2529, 54_128.0)); assertEquals("101", formatTokenSpeed(14_461, 143_373.0)); assertEquals("100", formatTokenSpeed(250, 10_000.0, 2_500.0)); assertEquals("50.0", formatTokenSpeed(250, 10_000.0, 5_000.0)); assertEquals("25.0", formatTokenSpeed(250, 10_000.0, null)); assertEquals("25.0", formatTokenSpeed(250, 10_000.0, 0.0)); assertEquals("25.0", formatTokenSpeed(250, 10_000.0, -100.0)); assertEquals("", formatTokenSpeed(1, 1_000.0, 20_000.0)); assertEquals("pebble-2", normalizePebbleAvatar("cat")); assertEquals(pebbleHash("assistant"), pebbleHash("assistant")); assertEquals("#7aaa98", botColorHex("assistant", 3))
        val decoded = HubJson.decodeFromString<BotStatus>("""{"id":"a","name":"Test","unknownField":123}""")
        assertEquals("Test", decoded.displayName); assertFalse(decoded.isBusy)
        val harness = HubJson.decodeFromString<HarnessInfo>(
            """{"id":"codex","label":"Codex","installed":true,"magpie":{"installed":true,"connected":false,"nativeModel":"codex/gpt-6-luna"}}""",
        )
        assertEquals(true, harness.installed)
    }
    @Test fun markdownSupportsGfmTablesTasksLatexDetailsAndSanitization() {
        val blocks = MarkdownParser.parse(
            """
            | Name | Score | Trend |
            | :--- | :---: | ---: |
            | Alpha | 95 | +5 |

            - [x] Done task
            - [ ] Pending task

            $$
            E = mc^2
            $$

            \[
            \frac{a + b}{c}
            \]

            <details open>
            <summary>Logs</summary>
            Hidden **detail**
            </details>

            <script>alert(1)</script>
            """.trimIndent(),
        )
        val table = blocks.filterIsInstance<MarkdownBlock.Table>().single(); assertEquals(listOf("Name", "Score", "Trend"), table.headers); assertEquals(listOf(TableAlign.LEFT, TableAlign.CENTER, TableAlign.RIGHT), table.aligns); assertEquals(listOf("Alpha", "95", "+5"), table.rows.single()); val list = blocks.filterIsInstance<MarkdownBlock.ListBlock>().single(); assertEquals(2, list.items.size); assertTrue(list.items[0].task && list.items[0].checked); assertTrue(list.items[1].task && !list.items[1].checked); val maths = blocks.filterIsInstance<MarkdownBlock.Math>(); assertEquals(2, maths.size); assertEquals("E = mc^2", maths[0].expr); assertEquals("\\frac{a + b}{c}", maths[1].expr); val details = blocks.filterIsInstance<MarkdownBlock.Details>().single(); assertEquals("Logs", details.summary); assertTrue(details.isOpen); assertEquals(1, details.body.size); assertFalse(blocks.any { it.toString().contains("alert(1)") }); val palette = PebblePalette.of(false); val inlineEscaped = buildInlineMarkdown("Price is \\\$100 and math is \$\\alpha + \\beta\$ and \\(\\gamma\\)", palette, palette.text); assertTrue(inlineEscaped.text.contains("$100")); assertTrue(inlineEscaped.text.contains("α + β")); assertTrue(inlineEscaped.text.contains("γ")); val unsafeInline = buildInlineMarkdown("<script>bad()</script><b>Safe</b>", palette, palette.text); assertFalse(unsafeInline.text.contains("bad()")); assertTrue(unsafeInline.text.contains("Safe"))
        val mathRendered = renderMathAnnotated("\\frac{\\alpha}{\\beta} + x^2", palette.text); assertTrue(mathRendered.text.contains("α/β"))
    }
    @Test fun protocolCompatibilityModelsAndTargetHelpersWork() {
        val modern = HubJson.decodeFromString<BotsResp>(
            """
            {
              "bots": [{"id": "b1", "name": "Alpha"}],
              "server": {
                "protocolVersion": 2,
                "minClientProtocol": 1,
                "minNodeProtocol": 1,
                "version": "0.1.0",
                "capabilities": ["desktop.ws_h264", "stage.files"],
                "futureField": {"nested": true}
              }
            }
            """.trimIndent(),
        )
        assertEquals(2, modern.server?.protocolVersion); assertEquals(listOf("desktop.ws_h264", "stage.files"), modern.server?.capabilities)
        val legacy = HubJson.decodeFromString<BotsResp>("""{"bots":[{"id":"b1"}]}""")
        assertEquals(null, legacy.server); assertEquals(1, legacy.bots?.size)
        val unknownServer = HubJson.decodeFromString<ServerInfo>("""{"protocolVersion":3,"brandNewFlag":true}""")
        assertEquals(3, unknownServer.protocolVersion); assertTrue(NodeInfo(id = "n1", protocolVersion = 1).isOutdated); assertTrue(NodeInfo(id = "n2", protocolVersion = null).isOutdated); assertFalse(NodeInfo(id = "n3", protocolVersion = CLIENT_PROTOCOL).isOutdated); assertTrue(PebbleStore.isLocalDesktopTarget("")); assertTrue(PebbleStore.isLocalDesktopTarget("local")); assertTrue(PebbleStore.isLocalDesktopTarget("virtual:bot1")); assertTrue(PebbleStore.isLocalDesktopTarget("local:virtual:bot1")); assertFalse(PebbleStore.isLocalDesktopTarget("node-1")); assertFalse(PebbleStore.isLocalDesktopTarget("node-1:virtual:bot1"))
    }
    @Test fun pairingLinkFormattingAndRoundTrip() {
        val plain = buildPairingLink("tailcat://connect/tc123?port=3789", "tok123"); assertEquals("tailcat://connect/tc123?port=3789#token=tok123", plain); val special = buildPairingLink("tailcat://connect/tc123?port=3789", "a+b&c=1 #2"); assertEquals("tailcat://connect/tc123?port=3789#token=a%2Bb%26c%3D1%20%232", special); val parsed = normalizeAddress(special!!); assertEquals("tailcat://connect/tc123?port=3789", parsed.cleanAddress); assertEquals("a+b&c=1 #2", parsed.token); assertTrue(parsed.isTailcat); val stripped = buildPairingLink("tailscale://mac.ts.net:3789#token=old", "newTok"); assertEquals("tailscale://mac.ts.net:3789#token=newTok", stripped); assertEquals("tailscale://mac.ts.net:3789", stripLinkFragment("tailscale://mac.ts.net:3789#token=old")); assertEquals(null, buildPairingLink("", "tok")); assertEquals(null, buildPairingLink("tailcat://connect/tc123?port=3789", "   ")); assertEquals("tailcat://connect/tc123?port=3789#token=••••••••", maskedPairingLink("tailcat://connect/tc123?port=3789#token=old")); assertEquals("", maskedPairingLink("   "))
    }
    @Test fun taskAndNodeCapabilityModelsDecodeCleanly() {
        val task = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "tsk_1",
              "botId": "b1",
              "kind": "worker",
              "title": "Run tests",
              "prompt": "go test ./...",
              "status": "waiting_approval",
              "deviceId": "mac-mini",
              "harness": "claude",
              "durationMs": 1250
            }
            """.trimIndent(),
        )
        assertEquals("Run tests", task.displayTitle); assertTrue(task.isActive); assertTrue(task.isWaiting); assertFalse(task.isTerminal)
        val ev = HubJson.decodeFromString<BotTaskEvent>(
            """{"seq": 7, "taskId": "tsk_1", "botId": "b1", "eventType": "tool_use", "payload": {"tool": "bash"}}""",
        )
        assertEquals(7L, ev.seq); assertEquals("tool_use", ev.eventType)
        val node = HubJson.decodeFromString<NodeInfo>(
            """
            {
              "id": "n1",
              "name": "Mac Mini",
              "permissions": ["files", "exec", "desktop", "agent"],
              "maxPermissionMode": "edit",
              "activeTaskIds": ["tsk_1"],
              "harnesses": [{"kind": "claude", "label": "Claude Code", "installed": true, "authStatus": "ready"}],
              "workspaces": [{"id": "ws1", "name": "app", "path": "/Users/dev/app", "isGit": true, "defaultBranch": "main"}]
            }
            """.trimIndent(),
        )
        assertEquals("edit", node.maxPermissionMode); assertEquals(1, node.harnesses?.size); assertEquals("Claude Code", node.harnesses?.first()?.title); assertEquals(1, node.workspaces?.size); assertEquals(listOf("tsk_1"), node.activeTaskIds)
        val apr = HubJson.decodeFromString<PendingApproval>(
            """{"id": "apr_1", "botId": "b1", "taskId": "tsk_1", "deviceId": "mac-mini", "toolName": "bash"}""",
        )
        assertEquals("tsk_1", apr.taskId); assertEquals("mac-mini", apr.deviceId)
        val q = HubJson.decodeFromString<PendingQuestion>(
            """{"id": "q_1", "botId": "b1", "taskId": "tsk_1", "deviceId": "mac-mini", "fields": []}""",
        )
        assertEquals("tsk_1", q.taskId)
        val to = HubJson.decodeFromString<TakeoverRequest>(
            """{"id": "to_1", "botId": "b1", "taskId": "tsk_1", "deviceId": "mac-mini", "reason": "Sign in"}""",
        )
        assertEquals("tsk_1", to.taskId); assertEquals("mac-mini", to.deviceId)
    }
    @Test fun stageStateOpsAndRefDecodingWork() {
        val bot = HubJson.decodeFromString<BotStatus>(
            """{"id":"b1","latestStage":{"id":"file:notes/plan.md","kind":"file","path":"notes/plan.md","title":"Plan"}}""",
        )
        assertEquals(StageKind.FILE, bot.latestStage?.resolvedKind); assertEquals("Plan", bot.latestStage?.title); val ev = StageOpenEvent(id = "file:README.md", kind = "file", path = "README.md", autoOpen = false); val fileTab = StageStateOps.tabFromOpenEvent(ev, filesTitle = "Files", desktopTitle = "Desktop", newTabTitle = "New Tab"); assertEquals("README.md", fileTab.title); var st = BotStageState(); st = StageStateOps.ensureNonEmpty(st, newTabTitle = "New Tab"); assertEquals(1, st.tabs.size); assertEquals(StageKind.NEW, st.activeTab?.kind); val desk = StageStateOps.desktopTab(target = "local", title = "Desktop"); st = StageStateOps.replaceNewOrOpen(st, desk); assertEquals(1, st.tabs.size); assertEquals("desktop", st.activeTabId); st = StageStateOps.upsert(st, fileTab, activate = true); assertEquals(2, st.tabs.size); assertEquals("file:README.md", st.activeTabId); st = StageStateOps.close(st, "file:README.md", newTabTitle = "New Tab"); assertEquals(1, st.tabs.size); assertEquals("desktop", st.activeTabId); st = StageStateOps.close(st, "desktop", newTabTitle = "New Tab"); assertEquals(1, st.tabs.size); assertEquals(StageKind.NEW, st.activeTab?.kind); val taskRef = StageRef(id = "task:tsk_1", kind = "task", taskId = "tsk_1", title = "Audit"); assertEquals(StageKind.TASK, taskRef.resolvedKind)
        val splitTask = BotTask(id = "tsk_split", botId = "ops", kind = "desktop", status = "waiting_takeover", deviceId = "predator-a0c1", placement = TaskPlacementView(mode = "split_remote_tools", agentHostId = "predator-a0c1", targetDeviceId = "luks-macbook-pro")); assertEquals("luks-macbook-pro", StageStateOps.resolveTakeoverTarget(TakeoverRequest(id = "to1", target = "luks-macbook-pro", deviceId = "predator-a0c1"), splitTask)); assertEquals("luks-macbook-pro", StageStateOps.resolveTakeoverTarget(TakeoverRequest(id = "to2", target = " ", deviceId = "luks-macbook-pro"), splitTask)); assertEquals("luks-macbook-pro", StageStateOps.resolveTakeoverTarget(TakeoverRequest(id = "to3", target = "", deviceId = null), splitTask)); assertEquals("local", StageStateOps.resolveTakeoverTarget(null, null)); val taskTab = StageStateOps.tabFromRef(ref = taskRef, botId = "b1", filesTitle = "Files", desktopTitle = "Desktop", newTabTitle = "New Tab"); assertEquals(StageKind.TASK, taskTab.kind); assertEquals("tsk_1", taskTab.taskId); assertEquals("Audit", taskTab.title)
        val diff = HubJson.decodeFromString<TaskDiffResult>(
            """{"taskId":"tsk_1","branch":"pebble/tsk_1","checkpointRef":"refs/pebble/ckpt/tsk_1","files":[{"path":"README.md","status":"M","additions":2,"deletions":1}],"patch":"diff --git a/README.md b/README.md"}""",
        )
        assertEquals("tsk_1", diff.taskId); assertEquals("pebble/tsk_1", diff.branch); assertEquals(1, diff.files.size); val allTasks = listOf(BotTask(id = "t_run", botId = "b1", kind = "worker", prompt = "run", status = "running"), BotTask(id = "t_wait", botId = "b1", kind = "worker", prompt = "wait", status = "waiting_approval"), BotTask(id = "t_takeover", botId = "b1", kind = "desktop", prompt = "desk", status = "waiting_takeover"), BotTask(id = "t_sleep", botId = "b1", kind = "worker", prompt = "sleep", status = "waiting"), BotTask(id = "t_done", botId = "b1", kind = "worker", prompt = "done", status = "completed"), BotTask(id = "t_fail", botId = "b1", kind = "worker", prompt = "fail", status = "failed")); val blockedFiltered = ai.pebble.android.ui.chat.blockedTasksForDock(allTasks); assertEquals(listOf("t_takeover", "t_wait"), blockedFiltered.map { it.id }); val summary = ai.pebble.android.ui.chat.subBotHeaderSummary(allTasks); assertEquals(1, summary.runningCount); assertEquals(2, summary.blockedCount); val idleRipple = ai.pebble.android.data.Ripple(id = "r_idle", botId = "b1", title = "Idle", status = "active", activeCount = 0); assertTrue(ai.pebble.android.ui.chat.isRippleIdle(idleRipple, listOf(BotTask(id = "t_m1", botId = "b1", kind = "worker", prompt = "m1", status = "waiting", rippleId = "r_idle"))))
        val tEn: (String, Map<String, String>) -> String = { key, vars -> var s = ai.pebble.android.i18n.enStrings[key] ?: key; for ((k, v) in vars) s = s.replace("{$k}", v); s }
        val namedTask = BotTask(id = "t_named", botId = "b1", kind = "worker", title = "Long prompt instruction that should never enter composer", prompt = "Long prompt instruction", status = "running", alias = "worker-1"); val desktopTask = BotTask(id = "t_desk", botId = "b1", kind = "desktop", title = "Gemini: Resume interrupted desktop task based on logs", prompt = "Resume interrupted desktop task based on logs", status = "running"); assertEquals("@worker-1", ai.pebble.android.ui.chat.subBotComposerTargetName(namedTask, "Sub-bot")); assertEquals("Message @worker-1…", ai.pebble.android.ui.chat.subBotComposerPlaceholder(namedTask, tEn)); assertEquals("Sub-bot", ai.pebble.android.ui.chat.subBotComposerTargetName(desktopTask, "Sub-bot")); assertEquals("Message sub-bot…", ai.pebble.android.ui.chat.subBotComposerPlaceholder(desktopTask, tEn)); assertEquals("Message sub-bot…", ai.pebble.android.ui.chat.subBotComposerPlaceholder(null, tEn))
    }
    @Test fun stageBotSwitchingStressPreservesPerBotTabsAndClearsUnread() {
        val router = PebbleRouter(); router.translate = { it }; val bots = (1..8).map { "bot-$it" }
        bots.forEachIndexed { idx, botId -> router.openStage(botId = botId, tab = StageStateOps.fileTab(path = "docs/$botId.md"), replaceNew = false); if (idx % 2 == 0) { router.openStage(botId = botId, tab = StageStateOps.filesTab(title = "Files"), replaceNew = false) }; router.handleStageOpen(StageOpenEvent(id = "ev-$botId", botId = botId, kind = "file", path = "inbox/$botId.txt", autoOpen = false)) }
        router.openBot("bot-1"); assertEquals("bot-1", router.desktop?.botId); assertFalse(router.hasUnreadLatestStage("bot-1"))
        for (step in 0 until 1000) { val targetBot = bots[(step * 3 + 1) % bots.size]; router.openBot(targetBot); assertEquals(targetBot, router.selectedBotId); assertEquals(targetBot, router.desktop?.botId); assertFalse("unread stage should clear on switch to $targetBot", router.hasUnreadLatestStage(targetBot)); if (step % 17 == 0) { router.openStage(botId = targetBot, tab = StageStateOps.fileTab(path = "step/$targetBot-$step.md"), replaceNew = false); assertEquals(targetBot, router.desktop?.botId) } }
        bots.forEach { botId -> val st = router.botStages[botId]!!; assertTrue(st.tabs.isNotEmpty()); val otherBots = bots.filter { it != botId }; st.tabs.forEach { tab -> val path = tab.path.orEmpty(); otherBots.forEach { other -> assertFalse("tab $path in $botId leaked from $other", path.contains(other)) } } }
        val scopedInsert = PendingChatInsert(seq = 1, text = "@docs/bot-1.md ", botId = "bot-1"); assertEquals("bot-1", scopedInsert.botId); assertEquals("@docs/bot-1.md ", scopedInsert.text)
    }
    @Test fun sessionContextAndCacheWindowModelsAndHelpersWork() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "defaultHarness": "claude",
              "sessionContext": {
                "autoRotate": true,
                "recentMessages": 16,
                "minRotateTokens": 24000,
                "seedMaxChars": 28000,
                "fallbackTtlSec": 300
              }
            }
            """.trimIndent(),
        )
        assertEquals(true, settings.sessionContext?.autoRotate); assertEquals(16, settings.sessionContext?.recentMessages); assertEquals(24000, settings.sessionContext?.minRotateTokens); assertEquals(28000, settings.sessionContext?.seedMaxChars); assertEquals(300, settings.sessionContext?.fallbackTtlSec)
        val bot = HubJson.decodeFromString<BotStatus>(
            """
            {
              "id": "b1",
              "sessionContext": {"recentMessages": 8},
              "session": {
                "sessionId": "s1",
                "turnCount": 4,
                "lastCacheReadTokens": 12000,
                "lastCacheWriteTokens": 4000,
                "lastContextTokens": 18000,
                "lastCacheTouchAt": "2026-11-28T20:00:00Z",
                "provider": "anthropic"
              }
            }
            """.trimIndent(),
        )
        assertEquals(8, bot.sessionContext?.recentMessages); assertEquals(12000, bot.session?.lastCacheReadTokens); assertEquals(4000, bot.session?.lastCacheWriteTokens); assertEquals(18000, bot.session?.lastContextTokens); assertEquals("anthropic", bot.session?.provider)
        val resp = HubJson.decodeFromString<CacheWindowsResponse>(
            """
            {
              "profiles": [
                {
                  "profileKey": "pi::openrouter::anthropic/claude-sonnet-4-5",
                  "harness": "pi",
                  "provider": "openrouter",
                  "model": "anthropic/claude-sonnet-4-5",
                  "status": "probed",
                  "lowerBoundSec": 270,
                  "upperBoundSec": 315,
                  "estimatedTtlSec": 300,
                  "confidence": 0.92,
                  "sampleCount": 7
                }
              ],
              "activeProbes": [
                {
                  "profileKey": "claude::anthropic::claude-sonnet-4-5",
                  "harness": "claude",
                  "provider": "anthropic",
                  "model": "claude-sonnet-4-5",
                  "phase": "bracketing",
                  "step": 2,
                  "lowerBoundSec": 120,
                  "upperBoundSec": 360,
                  "startedAt": "2026-11-28T20:05:00Z",
                  "message": "Waiting 360s anchor"
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals(1, resp.profiles.size); val prof = resp.profiles.single(); assertEquals("~5m (270\u2013315s)", formatCacheWindowTtl(prof)); assertEquals("openrouter / anthropic/claude-sonnet-4-5", formatCacheTargetLabel(prof.provider, prof.model)); assertEquals("5m", formatCacheDurationSec(300)); assertEquals("4m 30s", formatCacheDurationSec(270)); assertEquals("120\u2013360s", formatCacheBounds(120, 360)); assertEquals("\u22653960s", formatCacheBounds(3960, 0)); assertEquals("\u2014", formatCacheWindowTtl(CacheWindowProfile(profileKey = "k", status = "unsupported", estimatedTtlSec = 300))); val job = resp.activeProbes.single(); assertFalse(job.isTerminal); assertTrue(job.copy(phase = "done").isTerminal); assertTrue(job.copy(phase = "error").isTerminal); assertTrue(job.copy(phase = "cancelled").isTerminal)
        assertTrue(HubJson.decodeFromString<CacheProbeCancelResp>("""{"cancelled":true}""").cancelled)
        assertTrue(HubJson.decodeFromString<CacheProfileDeleteResp>("""{"deleted":true}""").deleted)
        val setPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(setPayload, existing = null, recentMessagesInput = "24"); assertEquals(mapOf("recentMessages" to 24), setPayload["sessionContext"]); assertFalse(setPayload.containsKey("clearSessionContext")); val zeroPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(zeroPayload, existing = null, recentMessagesInput = "0"); assertEquals(mapOf("recentMessages" to 0), zeroPayload["sessionContext"]); val clampedPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(clampedPayload, existing = null, recentMessagesInput = "250"); assertEquals(mapOf("recentMessages" to 100), clampedPayload["sessionContext"]); val clearPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(clearPayload, existing = SessionContextConfig(recentMessages = 8), recentMessagesInput = ""); assertEquals(true, clearPayload["clearSessionContext"]); assertFalse(clearPayload.containsKey("sessionContext")); val noopPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(noopPayload, existing = null, recentMessagesInput = "  "); assertTrue(noopPayload.isEmpty())
    }
    @Test fun contextStatsRotationAndThermalHelpersWork() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "sessionContext": {
                "autoRotate": true,
                "fallbackTtlSec": 300,
                "showContextStats": true
              }
            }
            """.trimIndent(),
        )
        assertEquals(true, settings.sessionContext?.showContextStats)
        val summary = HubJson.decodeFromString<ContextStatsSummary>(
            """
            {
              "days": 30,
              "totalCacheHitRate": 0.87,
              "cacheHitCount": 87,
              "cacheEvalCount": 100,
              "rotationCount": 4,
              "completedRotationCount": 3,
              "avgFirstTurnContextTokens": 10600,
              "totalSavedTokens": 312000,
              "recentRotations": [
                {
                  "id": "rot_1",
                  "botId": "assistant",
                  "oldSessionId": "s1",
                  "newSessionId": "s2",
                  "harness": "claude",
                  "provider": "anthropic",
                  "model": "claude-sonnet-4-5",
                  "reason": "cache_expired",
                  "idleSec": 420,
                  "effectiveTtlSec": 300,
                  "hitProb": 0.12,
                  "prevContextTokens": 142000,
                  "seedMessages": 16,
                  "seedChars": 12400,
                  "memorySnapshotChars": 3200,
                  "estSeedTokens": 9800,
                  "actualFirstTurnContextTokens": 10600,
                  "savedTokens": 131400,
                  "createdAt": "2026-11-29T20:00:00Z",
                  "completedAt": "2026-11-29T20:00:12Z"
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals(30, summary.days); assertEquals(87, summary.cacheHitCount); assertEquals(4, summary.rotationCount); assertEquals(1, summary.recentRotations.size); val rot = summary.recentRotations.single(); assertEquals(10600, rot.effectiveNewContextTokens()); assertEquals(131400, rot.effectiveSavedTokens()); val pendingRot = rot.copy(actualFirstTurnContextTokens = 0, savedTokens = 0); assertEquals(9800, pendingRot.effectiveNewContextTokens()); assertEquals(0, pendingRot.effectiveSavedTokens())
        val rotMsg = HubJson.decodeFromString<ChatMessage>(
            """
            {
              "id": "m_rot",
              "botId": "assistant",
              "role": "context_rotation",
              "rotation": {
                "id": "rot_1",
                "prevContextTokens": 142000,
                "actualFirstTurnContextTokens": 10600,
                "savedTokens": 131400
              }
            }
            """.trimIndent(),
        )
        assertEquals("context_rotation", rotMsg.role); assertEquals(131400, rotMsg.rotation?.savedTokens)
        val replyMsg = HubJson.decodeFromString<ChatMessage>(
            """
            {
              "id": "m_1",
              "role": "assistant",
              "text": "Done",
              "contextTokens": 18400,
              "cacheReadTokens": 16744,
              "cacheWriteTokens": 1656,
              "cacheHitRate": 0.91
            }
            """.trimIndent(),
        )
        val fakeT: (String, Map<String, Any>) -> String = { k, vars ->
            when (k) {
                "msgCtxTokens" -> "${vars["tokens"]} ctx"; "msgCacheHit" -> "${vars["pct"]} cached"
                "msgCacheCold" -> "cold"
                else -> k
            }
        }
        assertEquals(listOf("18.4K ctx", "91% cached"), formatReplyContextMeta(fakeT, replyMsg)); assertEquals(listOf("18.4K ctx", "cold"), formatReplyContextMeta(fakeT, replyMsg.copy(cacheHitRate = 0.0))); assertEquals(listOf("18.4K ctx"), formatReplyContextMeta(fakeT, replyMsg.copy(cacheHitRate = null))); assertEquals("0", formatCompactTokens(0)); assertEquals("950", formatCompactTokens(950)); assertEquals("10.6K", formatCompactTokens(10600)); assertEquals("18.4K", formatCompactTokens(18400)); assertEquals("24K", formatCompactTokens(24000)); assertEquals("142K", formatCompactTokens(142000)); assertEquals("131K", formatCompactTokens(131400)); assertEquals("1.2M", formatCompactTokens(1_200_000)); assertEquals("91%", formatPercent(0.91)); val now = Instant.parse("2026-11-29T20:03:00Z")
        val hotSession = HubJson.decodeFromString<SessionRecord>(
            """
            {
              "lastContextTokens": 24000,
              "lastCacheTouchAt": "2026-11-29T20:00:00Z",
              "effectiveTtlSec": 300
            }
            """.trimIndent(),
        )
        val hotInfo = computeContextThermal(hotSession, fallbackTtlSec = 120, now = now); assertTrue(hotInfo != null && hotInfo.isHot); assertEquals(300, hotInfo?.ttlSec); assertEquals(180L, hotInfo?.idleSec); val coldInfo = computeContextThermal(hotSession.copy(effectiveTtlSec = 120), fallbackTtlSec = 300, now = now); assertTrue(coldInfo != null && !coldInfo.isHot); val fallbackHot = computeContextThermal(hotSession.copy(effectiveTtlSec = null), fallbackTtlSec = 300, now = now); assertTrue(fallbackHot != null && fallbackHot.isHot); assertEquals(300, fallbackHot?.ttlSec); assertEquals(null, computeContextThermal(SessionRecord(lastContextTokens = 0), now = now))
    }
    @Test fun parseChatErrorExtractsSummarySourceCodeAndDetails() {
        val verbose =
            "执行失败: opencode failed for bot \"assistant\": Acer: magpie knows no model \"antigravity-work/auto\"; did you mean trae-cn/doubao-for-auto, auto/glm-5.3-flash, auto/hy4free? Name a model as provider/model (as /v1/models lists it), a routing group's id or name; it has agy-cli/claude-opus-5-5, agy-cli/claude-sonnet-5-5 (HTTP 404, not_found_error)"
        val p1 = parseChatError(verbose); assertEquals("opencode", p1.source); assertEquals("HTTP 404", p1.code); assertEquals("Acer: magpie knows no model \"antigravity-work/auto\"; did you mean trae-cn/doubao-for-auto, auto/glm-5.3-flash, auto/hy4free?", p1.summary); assertTrue(p1.hasDetails); val shortErr = parseChatError("Execution failed: context deadline exceeded"); assertEquals(null, shortErr.source); assertEquals(null, shortErr.code); assertEquals("context deadline exceeded", shortErr.summary); assertFalse(shortErr.hasDetails); val shortHarness = parseChatError("Execution failed: claude failed for bot \"coder\": Invalid API key (HTTP 401)"); assertEquals("claude", shortHarness.source); assertEquals("HTTP 401", shortHarness.code); assertEquals("Invalid API key", shortHarness.summary); assertFalse(shortHarness.hasDetails); val jsonErr = parseChatError("Execution failed: codex failed for bot \"dev\": HTTP 429: {\"error\":{\"message\":\"You exceeded your current quota.\",\"type\":\"insufficient_quota\"}}"); assertEquals("codex", jsonErr.source); assertEquals("HTTP 429", jsonErr.code); assertEquals("You exceeded your current quota.", jsonErr.summary); assertTrue(jsonErr.hasDetails); val multi = parseChatError("Execution failed: pi failed for bot \"a\": exit status 1\nError: ENOENT\n    at fs.js:1"); assertEquals("pi", multi.source); assertEquals("Error: ENOENT", multi.summary); assertTrue(multi.hasDetails)
        val rtFailed = parseChatError("Routine \"Disk Check\" failed: opencode failed for bot \"ops\": context deadline exceeded (HTTP 504)")
        assertEquals("failed", rtFailed.routineKind)
        assertEquals("Disk Check", rtFailed.routineName)
        assertEquals("opencode", rtFailed.source)
        assertEquals("HTTP 504", rtFailed.code)
        assertEquals("context deadline exceeded", rtFailed.summary)
        assertFalse(rtFailed.hasDetails)
        val mockT: (String, Map<String, Any>) -> String = { k, vars -> "$k|${vars["name"] ?: ""}|${vars["summary"] ?: ""}" }
        assertEquals("chatErrorRoutineFailedTitle|Disk Check|", formatChatErrorTitle(rtFailed, mockT))
        assertEquals("chatErrorRoutineFailed|Disk Check|context deadline exceeded", formatChatErrorPill(rtFailed, mockT))
        val rtHealedRaw = "Auto-healed routine \"Disk \\\"Root\\\" Check\" after error: timed out after 600s"
        val rtHealed = parseChatError(rtHealedRaw)
        assertEquals("auto_healed", rtHealed.routineKind)
        assertEquals("Disk \"Root\" Check", rtHealed.routineName)
        assertEquals("timed out after 600s", rtHealed.summary)
        assertEquals("chatErrorRoutineAutoHealedTitle|Disk \"Root\" Check|", formatChatErrorTitle(rtHealed, mockT))
        assertEquals("chatErrorRoutineAutoHealed|Disk \"Root\" Check|timed out after 600s", localizeRoutineReceiptText(rtHealedRaw, mockT))
        assertEquals("All checks passed.", localizeRoutineReceiptText("All checks passed.", mockT))
    }
    @Test fun contextFillStateAndAutoCompactModelsWork() {
        assertEquals(200_000, DEFAULT_CONTEXT_WINDOW_TOKENS); assertEquals(null, computeContextFillState(null)); assertEquals(null, computeContextFillState(SessionRecord(lastContextTokens = null))); assertEquals(null, computeContextFillState(SessionRecord(lastContextTokens = 0))); assertEquals(null, computeContextFillState(SessionRecord(lastContextTokens = -50))); val normal = computeContextFillState(SessionRecord(lastContextTokens = 128_000))!!; assertEquals(128_000, normal.usedTokens); assertEquals(200_000, normal.windowTokens); assertEquals(64, normal.pct); assertEquals(128_000f / 200_000f, normal.fillRatio, 0.0001f); assertEquals(ContextFillLevel.NORMAL, normal.level); assertEquals("128K / 200K \u00b7 64%", formatContextFillText(normal)); val warn = computeContextFillState(SessionRecord(lastContextTokens = 195_000, contextWindowTokens = 300_000), fallbackWindowTokens = 500_000)!!; assertEquals(300_000, warn.windowTokens); assertEquals(65, warn.pct); assertEquals(ContextFillLevel.WARN, warn.level); val fallbackWindow = computeContextFillState(SessionRecord(lastContextTokens = 160_000, contextWindowTokens = 0), fallbackWindowTokens = 200_000)!!; assertEquals(200_000, fallbackWindow.windowTokens); assertEquals(80, fallbackWindow.pct); assertEquals(ContextFillLevel.HIGH, fallbackWindow.level); val defaultFallback = computeContextFillState(SessionRecord(lastContextTokens = 160_000, contextWindowTokens = null), fallbackWindowTokens = 0)!!
        assertEquals(200_000, defaultFallback.windowTokens); assertEquals(80, defaultFallback.pct); assertEquals(ContextFillLevel.HIGH, defaultFallback.level); val overflow = computeContextFillState(SessionRecord(lastContextTokens = 360_000, contextWindowTokens = 300_000))!!; assertEquals(120, overflow.pct); assertEquals(1f, overflow.fillRatio, 0.0001f); assertEquals(ContextFillLevel.HIGH, overflow.level)
        val decodedSettings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "sessionContext": {
                "contextWindowTokens": 200000,
                "autoCompactThresholdPct": 80
              }
            }
            """.trimIndent(),
        )
        val sc = decodedSettings.sessionContext!!; assertEquals(200_000, sc.contextWindowTokens); assertEquals(80, sc.autoCompactThresholdPct)
        val bot = HubJson.decodeFromString<BotStatus>(
            """
            {
              "id": "b1",
              "busy": true,
              "compacting": true,
              "session": {
                "lastContextTokens": 232000,
                "lastContextWindowTokens": 200000,
                "contextWindowTokens": 200000
              }
            }
            """.trimIndent(),
        )
        assertTrue(bot.compacting); assertEquals(200_000, bot.session?.lastContextWindowTokens); assertEquals(200_000, bot.session?.contextWindowTokens)
        assertFalse(HubJson.decodeFromString<BotStatus>("""{"id":"b2"}""").compacting)
        val existingSc = SessionContextConfig(recentMessages = 12, contextWindowTokens = 250_000, autoCompactThresholdPct = 70); val clearedRecentPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(clearedRecentPayload, existing = existingSc, recentMessagesInput = ""); assertFalse(clearedRecentPayload.containsKey("clearSessionContext"))
        @Suppress("UNCHECKED_CAST") val keptSc = clearedRecentPayload["sessionContext"] as Map<String, Any?>
        assertEquals(250_000, keptSc["contextWindowTokens"]); assertEquals(70, keptSc["autoCompactThresholdPct"]); val updatedRecentPayload = mutableMapOf<String, Any?>(); applyBotSessionContextPatch(updatedRecentPayload, existing = existingSc, recentMessagesInput = "20")
        @Suppress("UNCHECKED_CAST") val updatedSc = updatedRecentPayload["sessionContext"] as Map<String, Any?>
        assertEquals(20, updatedSc["recentMessages"]); assertEquals(250_000, updatedSc["contextWindowTokens"]); assertEquals(70, updatedSc["autoCompactThresholdPct"])
        val fakeT: (String) -> String = { key ->
            when (key) {
                "ctxRotAutoCompacted" -> "Auto-compacted"; "ctxRotCleanStart" -> "Clean start"; "ctxRotManual" -> "Manual rotate"
                "ctxRotReason_auto_compact" -> "Auto-compact"
                "ctxRotationReason_checkpoint_session" -> "Session checkpoint"
                "ctxRotationReason_pebble_compact" -> "Pebble compact"
                "ctxRotationReason_cold_turn_compact" -> "Cold-turn compact"
                "ctxRotationReason_model_switched" -> "Model switched"
                "ctxRotationReason_cross_host_superseded" -> "Cross-host handoff"
                else -> key
            }
        }
        assertEquals("Auto-compact", localizedRotationReason(fakeT, "auto_compact")); assertEquals("Session checkpoint", localizedRotationReason(fakeT, "checkpoint_session")); assertEquals("Pebble compact", localizedRotationReason(fakeT, "pebble_compact")); assertEquals("Cold-turn compact", localizedRotationReason(fakeT, "cold_turn_compact")); assertEquals("Model switched", localizedRotationReason(fakeT, "model_switched")); assertEquals("Cross-host handoff", localizedRotationReason(fakeT, "cross_host_superseded")); val compactCompleted = ContextRotationRecord(reason = "auto_compact", prevContextTokens = 232_000, actualFirstTurnContextTokens = 48_000, savedTokens = 184_000); val sumCompleted = formatRotationSummary(fakeT, compactCompleted); assertTrue(sumCompleted.isAutoCompact); assertEquals("Auto-compacted \u00b7 232K \u2192 48K", sumCompleted.headline); assertEquals("232K \u2192 48K", sumCompleted.deltaText); assertEquals(184_000, sumCompleted.savedTokens); val compactPending = ContextRotationRecord(reason = "auto_compact", prevContextTokens = 232_000, actualFirstTurnContextTokens = 0, savedTokens = 0); val sumPending = formatRotationSummary(fakeT, compactPending); assertTrue(sumPending.isAutoCompact); assertEquals("Auto-compacted \u00b7 232K", sumPending.headline); assertEquals("232K", sumPending.deltaText); assertEquals(0, sumPending.savedTokens); val manualRot = ContextRotationRecord(reason = "manual", prevContextTokens = 120_000); val sumManual = formatRotationSummary(fakeT, manualRot); assertTrue(sumManual.isManual); assertFalse(sumManual.isAutoCompact); assertEquals("Manual rotate \u00b7 120K \u2192 \u2014", sumManual.headline); assertEquals("120K \u2192 \u2014", sumManual.deltaText); assertEquals(0, sumManual.savedTokens); val manualRotBackfilled = manualRot.copy(actualFirstTurnContextTokens = 18_000); val sumManualBackfilled = formatRotationSummary(fakeT, manualRotBackfilled); assertTrue(sumManualBackfilled.isManual); assertEquals("Manual rotate \u00b7 120K \u2192 18K", sumManualBackfilled.headline); assertEquals("120K \u2192 18K", sumManualBackfilled.deltaText); assertEquals(102_000, sumManualBackfilled.savedTokens); val checkpointPending = ContextRotationRecord(reason = "checkpoint_session", prevContextTokens = 140_000); val sumCheckpointPending = formatRotationSummary(fakeT, checkpointPending); assertFalse(sumCheckpointPending.isAutoCompact); assertFalse(sumCheckpointPending.isManual); assertEquals("Session checkpoint \u00b7 140K \u2192 \u2014", sumCheckpointPending.headline); assertEquals("140K \u2192 \u2014", sumCheckpointPending.deltaText); assertEquals(0, sumCheckpointPending.savedTokens); val checkpointDone = checkpointPending.copy(actualFirstTurnContextTokens = 22_000, savedTokens = 118_000); val sumCheckpointDone = formatRotationSummary(fakeT, checkpointDone); assertEquals("Session checkpoint \u00b7 140K \u2192 22K", sumCheckpointDone.headline); assertEquals("140K \u2192 22K", sumCheckpointDone.deltaText); assertEquals(118_000, sumCheckpointDone.savedTokens); assertEquals("Pebble compact \u00b7 90K \u2192 \u2014", formatRotationSummary(fakeT, ContextRotationRecord(reason = "pebble_compact", prevContextTokens = 90_000)).headline); assertEquals("Cold-turn compact \u00b7 90K \u2192 \u2014", formatRotationSummary(fakeT, ContextRotationRecord(reason = "cold_turn_compact", prevContextTokens = 90_000)).headline); assertEquals("Cross-host handoff \u00b7 140K \u2192 \u2014", formatRotationSummary(fakeT, ContextRotationRecord(reason = "cross_host_superseded", prevContextTokens = 140_000)).headline); val crossHostDone = formatRotationSummary(fakeT, ContextRotationRecord(reason = "cross_host_superseded", prevContextTokens = 140_000, actualFirstTurnContextTokens = 32_000, savedTokens = 108_000)); assertEquals("Cross-host handoff \u00b7 140K \u2192 32K", crossHostDone.headline); assertEquals(108_000, crossHostDone.savedTokens); assertEquals("Cross-host handoff", formatRotationSummary(fakeT, ContextRotationRecord(reason = "cross_host_superseded", prevContextTokens = 140_000), showMetrics = false).headline); assertEquals("Clean start \u00b7 90K \u2192 \u2014", formatRotationSummary(fakeT, ContextRotationRecord(reason = "cache_expired", prevContextTokens = 90_000)).headline)
    }
    @Test fun agentReplyPreviewPrecedenceAndFormattingWork() {
        val decoded = HubJson.decodeFromString<ChatMessage>(
            """
            {
              "id": "m_ar_1",
              "botId": "assistant",
              "sessionId": "s1",
              "turn": 2,
              "role": "agent_reply",
              "text": "**Summary** complete",
              "tools": ["bash×2", "read_file"],
              "durationMs": 4200
            }
            """.trimIndent(),
        )
        assertEquals("agent_reply", decoded.role); assertEquals("s1", decoded.sessionId); assertEquals(2, decoded.turn); val userT1 = ChatMessage(id = "u1", sessionId = "s1", turn = 1, role = "user", text = "Hi"); val formalT1 = ChatMessage(id = "a1", sessionId = "s1", turn = 1, role = "assistant", text = "Formal reply"); val agentT1 = ChatMessage(id = "ar1", sessionId = "s1", turn = 1, role = "agent_reply", text = "Native wrap-up"); val rot = ChatMessage(id = "rot1", sessionId = "s2", turn = 0, role = "context_rotation"); val userT2 = ChatMessage(id = "u2", sessionId = "s1", turn = 2, role = "user", text = "Next"); val agentT2 = ChatMessage(id = "ar2", sessionId = "s1", turn = 2, role = "agent_reply", text = "Direct native answer"); val agentNewSessionT1 = ChatMessage(id = "ar_s2_1", sessionId = "s2", turn = 1, role = "agent_reply", text = "Fresh session reply"); assertEquals(formalT1, pickLastPreviewMessage(listOf(userT1, formalT1, agentT1))); assertEquals(formalT1, pickLastPreviewMessage(listOf(userT1, formalT1, agentT1, rot))); assertTrue(shouldSuppressAgentReplyPreview(incoming = agentT1, currentLast = formalT1, history = listOf(userT1, formalT1))); assertTrue(shouldSuppressAgentReplyPreview(incoming = agentT1, currentLast = formalT1, history = emptyList())); val stageT1 = ChatMessage(id = "st1", sessionId = "s1", turn = 1, role = "stage", stage = StageRef(id = "f1", kind = "file", title = "Report"))
        assertTrue(shouldSuppressAgentReplyPreview(incoming = agentT1, currentLast = stageT1, history = listOf(userT1, formalT1, stageT1))); assertEquals(stageT1, pickLastPreviewMessage(listOf(userT1, formalT1, stageT1, agentT1))); assertEquals(userT2, pickLastPreviewMessage(listOf(userT1, formalT1, agentT1, userT2, agentT2))); assertTrue(shouldSuppressAgentReplyPreview(incoming = agentT2, currentLast = formalT1, history = listOf(userT1, formalT1, userT2))); assertEquals(formalT1, pickLastPreviewMessage(listOf(formalT1, rot, agentNewSessionT1))); assertTrue(shouldSuppressAgentReplyPreview(incoming = agentNewSessionT1, currentLast = formalT1, history = listOf(formalT1)))
        val fakeT: (String) -> String = { key ->
            when (key) {
                "agentReplyLabel" -> "Agent reply"; "youPrefix" -> "You: "; "stageCardSubmitted" -> "Sent to Stage"; "stageLatestTab" -> "Stage"
                "attachments" -> "Attachments"
                else -> key
            }
        }
        assertEquals("Agent reply: Summary complete", formatLastMessagePreview(decoded, fakeT)); assertEquals("Agent reply", formatLastMessagePreview(decoded.copy(text = "   "), fakeT)); assertEquals("Formal reply", formatLastMessagePreview(formalT1, fakeT)); assertEquals("You: Hi", formatLastMessagePreview(userT1, fakeT)); assertEquals("Sent to Stage: Report", formatLastMessagePreview(stageT1, fakeT))
        val fakeTVars: (String, Map<String, Any>) -> String = { key, vars ->
            when (key) {
                "msgToolCalls" -> "${vars["count"]} calls"
                else -> key
            }
        }
        assertEquals("3 calls \u00b7 4.2s", formatAgentReplyPillMeta(fakeTVars, decoded)); assertEquals("3 calls", formatAgentReplyPillMeta(fakeTVars, decoded.copy(durationMs = 850.0))); assertEquals("4.2s", formatAgentReplyPillMeta(fakeTVars, decoded.copy(tools = emptyList()))); assertEquals("", formatAgentReplyPillMeta(fakeTVars, decoded.copy(tools = null, durationMs = 500.0)))
    }
    @Test fun effectiveBotModelFormattingAndChatSettingsPatchWork() {
        val settings = SettingsData(defaultHarness = "claude", defaultModel = "openai/gpt-5-20250801", defaultModels = mapOf("codex" to "gpt-5-codex"), harnesses = listOf(HarnessInfo(id = "claude", label = "Claude Code", defaultModel = "claude-sonnet-4-5-20250929"), HarnessInfo(id = "codex", label = "Codex", defaultModel = "o3"), HarnessInfo(id = "opencode", label = "OpenCode", defaultModel = "anthropic/claude-opus-4"))); val explicitBot = BotStatus(id = "b1", harness = "claude", model = "  claude-opus-4-20250514  ", modelInherited = false); assertEquals("claude-opus-4-20250514", resolveEffectiveBotModel(explicitBot, settings)); assertEquals("claude-opus-4", formatCompactModelName(resolveEffectiveBotModel(explicitBot, settings), "Default")); val inheritedPopulated = BotStatus(id = "b2", harness = "opencode", model = "anthropic/claude-sonnet-4-5-20250929", modelInherited = true); assertEquals("openai/gpt-5-20250801", resolveEffectiveBotModel(inheritedPopulated, settings)); assertEquals("anthropic/claude-sonnet-4-5-20250929", resolveEffectiveBotModel(inheritedPopulated, null)); assertEquals("claude-sonnet-4-5", formatCompactModelName(resolveEffectiveBotModel(inheritedPopulated, null), "Default")); val inheritedPerHarness = BotStatus(id = "b3", harness = "codex", model = "", modelInherited = true); assertEquals("gpt-5-codex", resolveEffectiveBotModel(inheritedPerHarness, settings)); val inheritedOpencode = BotStatus(id = "b4", harness = "opencode", model = "", modelInherited = true)
        assertEquals("openai/gpt-5-20250801", resolveEffectiveBotModel(inheritedOpencode, settings)); assertEquals("gpt-5", formatCompactModelName(resolveEffectiveBotModel(inheritedOpencode, settings), "Default")); val inheritedClaude = BotStatus(id = "b5", harness = "claude", model = null, modelInherited = true); assertEquals("claude-sonnet-4-5-20250929", resolveEffectiveBotModel(inheritedClaude, settings)); assertEquals("claude-sonnet-4-5", formatCompactModelName(resolveEffectiveBotModel(inheritedClaude, settings), "Default")); val blankHarnessBot = BotStatus(id = "b6", harness = "", model = "", modelInherited = true); assertEquals("claude-sonnet-4-5-20250929", resolveEffectiveBotModel(blankHarnessBot, settings)); assertEquals("", resolveEffectiveBotModel(BotStatus(id = "b7", harness = "unknown"), null)); assertEquals("Default", formatCompactModelName("", "Default")); assertEquals("Default", formatCompactModelName("   ", "Default")); assertEquals("claude-sonnet-4-5", formatCompactModelName("anthropic/claude-sonnet-4-5-20250929", "Default")); assertEquals("claude-opus-4", formatCompactModelName("openrouter/anthropic/claude-opus-4-20250514", "Default")); assertEquals("gpt-4-0125", formatCompactModelName("gpt-4-0125", "Default")); assertEquals("provider/", formatCompactModelName("provider/", "Default")); assertEquals("Default", formatCompactModelName("-20250929", "Default"))
        assertTrue(buildChatSettingsPatch(currentHarness = "claude", currentExplicitModel = "claude-sonnet-4-5", currentPermMode = "auto", nextHarness = "claude", nextModel = "claude-sonnet-4-5", nextPermMode = "auto").isEmpty()); assertEquals(mapOf("model" to ""), buildChatSettingsPatch(currentHarness = "claude", currentExplicitModel = "claude-opus-4", currentPermMode = "auto", nextHarness = "claude", nextModel = "", nextPermMode = "auto")); assertEquals(mapOf("harness" to "codex", "model" to "gpt-5-codex", "permissionMode" to "plan"), buildChatSettingsPatch(currentHarness = "claude", currentExplicitModel = "", currentPermMode = "auto", nextHarness = "codex", nextModel = "gpt-5-codex", nextPermMode = "plan"))
    }
    @Test fun permissionModeNormalizationAndClampingUseThreeCanonicalTiers() {
        assertEquals(listOf("auto", "ask", "plan"), CANONICAL_PERMISSION_MODES); assertEquals("ask", normalizePermissionMode("edit")); assertEquals("ask", normalizePermissionMode("  edit  ")); assertEquals("ask", normalizePermissionMode("EDIT")); assertEquals("auto", normalizePermissionMode("auto")); assertEquals("ask", normalizePermissionMode("ask")); assertEquals("plan", normalizePermissionMode("plan")); assertEquals("", normalizePermissionMode(null)); assertEquals("", normalizePermissionMode("   ")); assertEquals(listOf("auto", "ask", "plan"), normalizeSupportedPermissionModes(null)); assertEquals(listOf("auto", "ask", "plan"), normalizeSupportedPermissionModes(emptyList())); assertEquals(listOf("auto", "ask", "plan"), normalizeSupportedPermissionModes(listOf("", "  "))); assertEquals(listOf("auto", "ask", "plan"), normalizeSupportedPermissionModes(listOf("auto", "edit", "ask", "plan"))); assertEquals(listOf("auto", "ask", "plan"), normalizeSupportedPermissionModes(listOf("auto", "edit", "plan"))); assertEquals(listOf("ask", "auto"), normalizeSupportedPermissionModes(listOf("edit", "ask", "auto"))); assertEquals(listOf("auto"), normalizeSupportedPermissionModes(listOf("auto")))
        val settings = SettingsData(harnesses = listOf(HarnessInfo(id = "claude", permissions = PermissionCapabilities(modes = listOf("auto", "edit", "ask", "plan"))), HarnessInfo(id = "codex", permissions = PermissionCapabilities(modes = listOf("auto", "edit"))), HarnessInfo(id = "auto-only", permissions = PermissionCapabilities(modes = listOf("auto"))), HarnessInfo(id = "plan-only", permissions = PermissionCapabilities(modes = listOf("plan"))), HarnessInfo(id = "no-perms"))); assertEquals(listOf("auto", "ask", "plan"), supportedPermissionModesFor(null, "claude")); assertEquals(listOf("auto", "ask", "plan"), supportedPermissionModesFor(settings, null)); assertEquals(listOf("auto", "ask", "plan"), supportedPermissionModesFor(settings, "unknown")); assertEquals(listOf("auto", "ask", "plan"), supportedPermissionModesFor(settings, "no-perms")); assertEquals(listOf("auto", "ask", "plan"), supportedPermissionModesFor(settings, "claude")); assertEquals(listOf("auto", "ask"), supportedPermissionModesFor(settings, "codex")); assertEquals(listOf("auto"), supportedPermissionModesFor(settings, "auto-only")); assertEquals(listOf("plan"), supportedPermissionModesFor(settings, "plan-only")); assertEquals("ask", clampPermissionModeFor("edit", settings, "claude")); assertEquals("ask", clampPermissionModeFor(" edit ", settings, "claude")); assertEquals("ask", clampPermissionModeFor("edit", settings, "codex")); assertEquals("ask", clampPermissionModeFor("edit", null, "claude"))
        assertEquals("plan", clampPermissionModeFor("plan", settings, "claude")); assertEquals("auto", clampPermissionModeFor("plan", settings, "codex")); assertEquals("auto", clampPermissionModeFor("edit", settings, "auto-only")); assertEquals("plan", clampPermissionModeFor("edit", settings, "plan-only")); assertEquals("auto", clampPermissionModeFor(null, settings, "claude")); assertEquals("auto", clampPermissionModeFor("unknown", settings, "claude")); assertEquals("plan", clampPermissionModeFor(null, settings, "plan-only"))
    }
    @Test fun groupModelVariantsMergesThinkingLevelsAndPreservesSingletons() {
        assertEquals("gemini-4-neon" to "xhigh", splitThinkingLevelSuffix("gemini-4-neon-xhigh")); assertEquals("sonnet" to "high", splitThinkingLevelSuffix("sonnet:high")); assertEquals(null, splitThinkingLevelSuffix("provider/high")); assertEquals(null, splitThinkingLevelSuffix("gemini-pro-orchestrator-neon")); val rawAgy = listOf("gemini-4-neon-high", "gemini-4-neon-xhigh", "gemini-4-neon-medium", "gemini-4-neon-low", "gemini-pro-orchestrator-neon", "claude-opus-5-5-low", "claude-opus-5-5-medium", "claude-opus-5-5-high", "gpt-oss-120b-medium", "deepseek-v4.1-flash", "deepseek-v4.1-flash-max"); val grouped = groupModelVariants(rawAgy); assertEquals(listOf("gemini-4-neon", "gemini-pro-orchestrator-neon", "claude-opus-5-5", "gpt-oss-120b-medium", "deepseek-v4.1-flash", "deepseek-v4.1-flash-max"), grouped.map { it.id }); val neon = grouped[0]; assertTrue(neon.hasVariants); assertEquals(listOf("low", "medium", "high", "xhigh"), neon.variants.map { it.level }); assertEquals("gemini-4-neon-high", neon.defaultModelId); val opus = grouped[2]; assertTrue(opus.hasVariants); assertEquals(listOf("low", "medium", "high"), opus.variants.map { it.level }); assertEquals("claude-opus-5-5-high", opus.defaultModelId); assertFalse(grouped[3].hasVariants); assertFalse(grouped[5].hasVariants); val hit = findGroupedModel(grouped, "gemini-4-neon-xhigh"); assertEquals("gemini-4-neon", hit?.group?.id); assertEquals("xhigh", hit?.variant?.level)
        assertEquals("claude-opus-5-5-medium", pickModelVariant(opus, "medium")); assertEquals("claude-opus-5-5-high", pickModelVariant(opus, "xhigh")); assertEquals("gemini-4-neon-xhigh", pickModelVariant(neon, "low", "xhigh")); val agyNames = mapOf("gemini-4-neon-high" to "Gemini 4 Neon (High)", "gemini-4-neon-xhigh" to "Gemini 4 Neon (XHigh)", "gemini-pro-orchestrator-neon" to "Orchestrator (Neon)", "gpt-oss-120b-medium" to "GPT-OSS 120B (Medium)"); assertEquals(CompactModelDisplay("Gemini 4 Neon", "xhigh"), splitCompactModelDisplay("gemini-4-neon-xhigh", rawAgy, "Default", agyNames)); assertEquals(CompactModelDisplay("Orchestrator (Neon)", null), splitCompactModelDisplay("gemini-pro-orchestrator-neon", rawAgy, "Default", agyNames)); assertEquals(CompactModelDisplay("GPT-OSS 120B (Medium)", null), splitCompactModelDisplay("gpt-oss-120b-medium", rawAgy, "Default", agyNames)); assertEquals("Gemini 4 Neon", humanizeModelSlug("gemini-4-neon")); assertEquals("Claude Opus 5.5", humanizeModelSlug("claude-opus-5-5")); assertEquals("GPT-5.3 Codex", humanizeModelSlug("gpt-5.3-codex")); assertEquals("GPT-OSS 120B", humanizeModelSlug("gpt-oss-120b")); assertEquals("DeepSeek V4.1 Flash", humanizeModelSlug("magpie/acer/auto/deepseek-v4.1-flash")); assertEquals("Grok 4.7 (500K)", humanizeModelSlug("magpie/acer/grok/grok-4.7@500k")); assertEquals("o3", humanizeModelSlug("o3")); assertEquals("Gemini 4 Neon", formatModelDisplayName("gemini-4-neon-high", agyNames, stripThinking = true))
        assertEquals("Gemini 4 Neon", resolveGroupDisplayName(neon, agyNames)); assertEquals("Claude Opus 5.5", resolveGroupDisplayName(opus, null)); assertEquals("Gemini 4 Neon · Extra", formatCompactModelSummary("gemini-4-neon-xhigh", rawAgy, agyNames, t = { if (it == "thinkingLevel_xhigh") "Extra" else it })); assertEquals("Orchestrator (Neon)", formatCompactModelSummary("gemini-pro-orchestrator-neon", rawAgy, agyNames)); val resolvedMulti = resolveCatalogForModel(rawModel = "gemini-4-neon-xhigh", harness = "", harnesses = listOf(HarnessInfo(id = "codex", label = "Codex", installed = true), HarnessInfo(id = "agy", label = "Antigravity CLI", installed = true)), models = mapOf("codex" to listOf("gpt-5.3-codex"), "agy" to rawAgy), modelNames = mapOf("agy" to agyNames)); assertEquals("agy", resolvedMulti.matchedHarnessId); assertEquals(rawAgy, resolvedMulti.catalog); assertEquals(agyNames, resolvedMulti.displayNames)
    }
    @Test fun workspaceLinkResolverAndBotTagWork() {
        val ctxWorkspace = "/home/acer/srv/pebble/workspaces/mica"; assertEquals(ai.pebble.android.ui.chat.MarkdownHrefKind.EXTERNAL, ai.pebble.android.ui.chat.WorkspaceLinkResolver.classifyHref("https://example.com")); assertEquals(ai.pebble.android.ui.chat.MarkdownHrefKind.FILE, ai.pebble.android.ui.chat.WorkspaceLinkResolver.classifyHref("file:///home/acer/srv/pebble/workspaces/_shared/a.md")); assertEquals(ai.pebble.android.ui.chat.MarkdownHrefKind.UNSAFE, ai.pebble.android.ui.chat.WorkspaceLinkResolver.classifyHref("javascript:alert(1)")); assertEquals(ai.pebble.android.ui.chat.ResolvedWorkspaceLink.File("_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12/2026-12-12 Pebble.md"), ai.pebble.android.ui.chat.WorkspaceLinkResolver.resolve("file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12/2026-12-12%20Pebble.md", botId = "mica", botWorkspace = ctxWorkspace)); assertEquals(ai.pebble.android.ui.chat.ResolvedWorkspaceLink.Files("_shared/kb-repo/2026-12"), ai.pebble.android.ui.chat.WorkspaceLinkResolver.resolve("file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/2026-12/", botId = "mica", botWorkspace = ctxWorkspace)); assertEquals(ai.pebble.android.ui.chat.ResolvedWorkspaceLink.File("_shared/kb-repo/2026-12/2026-12-12.md"), ai.pebble.android.ui.chat.WorkspaceLinkResolver.resolve("./2026-12-12.md", botId = "mica", botWorkspace = ctxWorkspace, currentFilePath = "_shared/kb-repo/2026-12/2026-12-11.md"))
        assertEquals(ai.pebble.android.ui.chat.ResolvedWorkspaceLink.UnmappedFile("/etc/hosts"), ai.pebble.android.ui.chat.WorkspaceLinkResolver.resolve("file:///etc/hosts", botId = "mica", botWorkspace = ctxWorkspace)); val lightPalette = ai.pebble.android.ui.theme.PebblePalette.of(false); val inline = ai.pebble.android.ui.chat.buildInlineMarkdown("[2026-12-11.md](file:///home/acer/srv/pebble/workspaces/_shared/2026-12-11.md)", lightPalette, lightPalette.text); assertEquals("2026-12-11.md", inline.text); assertTrue(inline.getLinkAnnotations(0, inline.length).isNotEmpty())
        val decoded = HubJson.decodeFromString<BotStatus>("""{"id":"mica","name":"Mica","tag":"Architect"}""")
        assertEquals("Architect", decoded.trimmedTag); val reqMap = CreateBotRequest(id = "mica", name = "Mica", harness = "opencode", tag = "  Ops  ").toBodyMap(); assertEquals("Ops", reqMap["tag"]); assertEquals("1234567890123456", ai.pebble.android.ui.theme.clampBotTagInput("12345678901234567890")); assertEquals("See 2026-12-11.md now", ai.pebble.android.data.plainPreview("See [2026-12-11.md](file:///home/acer/srv/pebble/workspaces/_shared/2026-12-11.md) now"))
    }
    @Test fun i18nResolvesEnglishPlurals() { val prev = ai.pebble.android.i18n.L.lang; try { ai.pebble.android.i18n.L.lang = "en"; assertEquals("0 projects", ai.pebble.android.i18n.L.t("projectCount", mapOf("n" to 0))); assertEquals("1 project", ai.pebble.android.i18n.L.t("projectCount", mapOf("n" to 1))); assertEquals("2 projects", ai.pebble.android.i18n.L.t("projectCount", mapOf("n" to 2))); assertEquals("1 mount", ai.pebble.android.i18n.L.t("projectMountsCount", mapOf("n" to 1))); assertEquals("3 mounts", ai.pebble.android.i18n.L.t("projectMountsCount", mapOf("n" to 3))); assertEquals("1 routine", ai.pebble.android.i18n.L.t("rtCount", mapOf("n" to 1))); assertEquals("1 peer", ai.pebble.android.i18n.L.t("lanPeerCount", mapOf("n" to 1))); assertEquals("4 peers", ai.pebble.android.i18n.L.t("lanPeerCount", mapOf("n" to 4))); ai.pebble.android.i18n.L.lang = "zh-CN"; assertEquals("1 个项目", ai.pebble.android.i18n.L.t("projectCount", mapOf("n" to 1))) } finally { ai.pebble.android.i18n.L.lang = prev } }
    @Test fun coldReasonAndLegacyPreExpiryWarmCompactCompatWork() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "sessionContext": {
                "autoRotate": true,
                "preExpiryWarmCompact": false,
                "preExpiryWarmHarnesses": ["opencode", "claude", "pi"]
              }
            }
            """.trimIndent(),
        )
        assertEquals(true, settings.sessionContext?.autoRotate)
        val preserved = mutableMapOf<String, Any?>()
        applyBotSessionContextPatch(
            preserved,
            existing = SessionContextConfig(
                recentMessages = 10,
                harnessAutoRotate = mapOf("claude" to false, "codex" to true),
                harnessDefaultTtlSec = mapOf("claude" to 300),
            ),
            recentMessagesInput = "",
        )
        assertFalse(preserved.containsKey("clearSessionContext"))
        @Suppress("UNCHECKED_CAST") val keptSc = preserved["sessionContext"] as Map<String, Any?>
        assertFalse(keptSc.containsKey("preExpiryWarmCompact"))
        assertEquals(mapOf("claude" to false, "codex" to true), keptSc["harnessAutoRotate"])
        assertEquals(mapOf("claude" to 300), keptSc["harnessDefaultTtlSec"])
        val coldMsg = HubJson.decodeFromString<ChatMessage>(
            """
            {
              "id": "m_cold",
              "role": "assistant",
              "text": "Hi",
              "contextTokens": 18400,
              "cacheHitRate": 0.0,
              "coldReason": "implicit_cache_miss"
            }
            """.trimIndent(),
        )
        assertEquals("implicit_cache_miss", coldMsg.coldReason)
        val allReasons = listOf(
            "new_session", "implicit_cache_miss", "provider_ttl_expired", "cross_host_superseded",
            "harness_switched", "model_switched", "auto_rotated", "auto_compacted",
            "resume_failed_fallback", "pool_env_digest_changed", "proc_idle_reaped",
            "missing_runtime_session", "context_overflow_reset",
        )
        val prev = ai.pebble.android.i18n.L.lang
        try {
            ai.pebble.android.i18n.L.lang = "en"
            assertEquals(listOf("18.4K ctx", "cold \u00b7 implicit miss"), formatReplyContextMeta(ai.pebble.android.i18n.L::t, coldMsg))
            assertEquals(listOf("18.4K ctx", "cold"), formatReplyContextMeta(ai.pebble.android.i18n.L::t, coldMsg.copy(coldReason = null)))
            assertEquals(listOf("18.4K ctx", "cold"), formatReplyContextMeta(ai.pebble.android.i18n.L::t, coldMsg.copy(coldReason = "")))
            assertEquals(listOf("18.4K ctx", "cold"), formatReplyContextMeta(ai.pebble.android.i18n.L::t, coldMsg.copy(coldReason = "unknown_reason")))
            for (r in allReasons) {
                val enLabel = ai.pebble.android.ui.chat.localizedColdReason(ai.pebble.android.i18n.L::t, r)
                assertTrue("missing EN label for $r", enLabel.isNotBlank())
            }
            ai.pebble.android.i18n.L.lang = "zh-CN"
            val zhMeta = formatReplyContextMeta(ai.pebble.android.i18n.L::t, coldMsg)
            assertEquals(2, zhMeta.size)
            assertTrue(zhMeta[1].contains("\u00b7"))
            for (r in allReasons) {
                val zhLabel = ai.pebble.android.ui.chat.localizedColdReason(ai.pebble.android.i18n.L::t, r)
                assertTrue("missing ZH label for $r", zhLabel.isNotBlank())
            }
        } finally {
            ai.pebble.android.i18n.L.lang = prev
        }
    }
    @Test fun applyContextRotationToSessionSyncsCleanStartCompactAndManualRotate() {
        val oldSess = HubJson.decodeFromString<SessionRecord>(
            """
            {
              "id": "ses_old",
              "sessionId": "rt_old",
              "turnCount": 4,
              "lastContextTokens": 103000,
              "contextWindowTokens": 400000,
              "lastCacheTouchAt": "2026-12-25T04:00:00Z",
              "effectiveTtlSec": 3600
            }
            """.trimIndent(),
        )
        assertEquals("ses_old", oldSess.id)
        val cleanStart = ContextRotationRecord(
            id = "rot_1", botId = "amber", oldSessionId = "ses_old", newSessionId = "ses_new",
            reason = "cache_expired", prevContextTokens = 103_000, estSeedTokens = 34_000,
        )
        val afterClean = applyContextRotationToSession(oldSess, cleanStart)!!
        assertEquals("ses_new", afterClean.id)
        assertEquals("ses_new", afterClean.sessionId)
        assertEquals(34_000, afterClean.lastContextTokens)
        assertEquals(400_000, afterClean.contextWindowTokens)
        assertEquals(null, afterClean.lastCacheTouchAt)
        assertEquals(0, afterClean.turnCount)
        val liveNew = afterClean.copy(lastContextTokens = 38_500)
        assertEquals(38_500, applyContextRotationToSession(liveNew, cleanStart)?.lastContextTokens)
        val stale = cleanStart.copy(oldSessionId = "ses_other", newSessionId = "ses_other_2")
        assertEquals(oldSess, applyContextRotationToSession(oldSess, stale))
        assertEquals(null, applyContextRotationToSession(oldSess, cleanStart.copy(reason = "manual", newSessionId = "", estSeedTokens = 0)))
        assertEquals(null, applyContextRotationToSession(oldSess, cleanStart.copy(reason = "pebble_compact", newSessionId = "", estSeedTokens = 0)))
        val acZero = applyContextRotationToSession(oldSess, cleanStart.copy(reason = "auto_compact", newSessionId = "ses_old", estSeedTokens = 0, actualFirstTurnContextTokens = 0))!!
        assertEquals(0, acZero.lastContextTokens)
        assertEquals(null, acZero.lastCacheTouchAt)
        val acActual = applyContextRotationToSession(oldSess, cleanStart.copy(reason = "auto_compact", newSessionId = "ses_old", estSeedTokens = 0, actualFirstTurnContextTokens = 42_000))!!
        assertEquals(42_000, acActual.lastContextTokens)
        assertEquals(null, acActual.lastCacheTouchAt)
    }

    @Test fun compactModelLabelWithLogoStripsVendorPrefixesSafely() {
        assertEquals(ModelLogoVendor.GOOGLE, resolveHarnessLogoVendor("agy"))
        assertEquals(ModelLogoVendor.ANTHROPIC, resolveHarnessLogoVendor("  CLAUDE "))
        assertEquals(ModelLogoVendor.OPENAI, resolveHarnessLogoVendor("codex"))
        assertEquals(ModelLogoVendor.DEEPSEEK, resolveHarnessLogoVendor("dsh"))
        assertEquals(ModelLogoVendor.XAI, resolveHarnessLogoVendor("grok"))
        assertEquals(null, resolveHarnessLogoVendor("opencode"))
        assertEquals(null, resolveHarnessLogoVendor("pi"))
        assertEquals(null, resolveHarnessLogoVendor("codebuddy"))
        assertEquals(null, resolveHarnessLogoVendor("qoder"))
        assertEquals(null, resolveHarnessLogoVendor("trae"))
        assertEquals(null, resolveHarnessLogoVendor("custom-acp"))
        assertEquals(null, resolveHarnessLogoVendor(""))
        assertEquals(null, resolveHarnessLogoVendor(null))

        // Gemini / Google
        assertEquals("Neon", formatCompactModelLabelWithLogo("Gemini Neon", harnessId = "agy"))
        assertEquals("Neon (Medium)", formatCompactModelLabelWithLogo("Gemini Neon (Medium)", harnessId = "agy"))
        assertEquals("4 Neon", formatCompactModelLabelWithLogo("Gemini 4 Neon", harnessId = "agy"))
        assertEquals("2.5 Pro", formatCompactModelLabelWithLogo("Gemini 2.5 Pro", harnessId = "agy"))
        assertEquals("2.5 Pro", formatCompactModelLabelWithLogo("Google Gemini 2.5 Pro", harnessId = "agy"))
        assertEquals("2.5 Pro", formatCompactModelLabelWithLogo("google/gemini-2.5-pro", harnessId = "agy"))
        assertEquals("2.5 Pro", formatCompactModelLabelWithLogo("openrouter/google/gemini-2.5-pro", hasVendorLogo = true))
        assertEquals("Gemma 3 27B", formatCompactModelLabelWithLogo("Google Gemma 3 27B", harnessId = "agy"))
        assertEquals("Gemini", formatCompactModelLabelWithLogo("Gemini", harnessId = "agy"))
        assertEquals("Gemini (High)", formatCompactModelLabelWithLogo("Gemini (High)", harnessId = "agy"))
        assertEquals("Gemini 2", formatCompactModelLabelWithLogo("Gemini 2", harnessId = "agy"))
        assertEquals("Google AI", formatCompactModelLabelWithLogo("Google AI", harnessId = "agy"))

        // Claude / Anthropic
        assertEquals("Sonnet 4.6", formatCompactModelLabelWithLogo("Claude Sonnet 4.6", harnessId = "claude"))
        assertEquals("3.7 Sonnet", formatCompactModelLabelWithLogo("Claude 3.7 Sonnet", harnessId = "claude"))
        assertEquals("Opus 4.6 (High)", formatCompactModelLabelWithLogo("Claude Opus 4.6 (High)", harnessId = "claude"))
        assertEquals("Sonnet 4.6", formatCompactModelLabelWithLogo("Anthropic Claude Sonnet 4.6", harnessId = "claude"))
        assertEquals("3.7 Sonnet", formatCompactModelLabelWithLogo("anthropic/claude-3-7-sonnet-20250219", hasVendorLogo = true))
        assertEquals("Claude", formatCompactModelLabelWithLogo("Claude", harnessId = "claude"))

        // OpenAI / GPT / o3 / Codex
        assertEquals("GPT-5.4", formatCompactModelLabelWithLogo("OpenAI GPT-5.4", harnessId = "codex"))
        assertEquals("GPT-5.4", formatCompactModelLabelWithLogo("openai/gpt-5.4", harnessId = "codex"))
        assertEquals("GPT-5.4", formatCompactModelLabelWithLogo("GPT-5.4", harnessId = "codex"))
        assertEquals("GPT-5.3 Codex", formatCompactModelLabelWithLogo("GPT-5.3 Codex", harnessId = "codex"))
        assertEquals("GPT-5.3 Codex", formatCompactModelLabelWithLogo("OpenAI GPT-5.3 Codex", harnessId = "codex"))
        assertEquals("o3", formatCompactModelLabelWithLogo("OpenAI o3", harnessId = "codex"))
        assertEquals("o3-mini", formatCompactModelLabelWithLogo("OpenAI o3-mini", harnessId = "codex"))
        assertEquals("o3", formatCompactModelLabelWithLogo("o3", harnessId = "codex"))
        assertEquals("o4-mini", formatCompactModelLabelWithLogo("o4-mini", harnessId = "codex"))
        assertEquals("Codex", formatCompactModelLabelWithLogo("OpenAI Codex", harnessId = "codex"))
        assertEquals("Codex Mini", formatCompactModelLabelWithLogo("Codex Mini", harnessId = "codex"))
        assertEquals("4o", formatCompactModelLabelWithLogo("ChatGPT 4o", harnessId = "codex"))

        // DeepSeek
        assertEquals("R1", formatCompactModelLabelWithLogo("DeepSeek R1", harnessId = "dsh"))
        assertEquals("V3", formatCompactModelLabelWithLogo("DeepSeek-V3", harnessId = "dsh"))
        assertEquals("V3.2", formatCompactModelLabelWithLogo("DeepSeek V3.2", harnessId = "dsh"))
        assertEquals("R1", formatCompactModelLabelWithLogo("deepseek/deepseek-r1", harnessId = "dsh"))
        assertEquals("V4.1 Flash", formatCompactModelLabelWithLogo("magpie/acer/auto/deepseek-v4.1-flash", harnessId = "dsh"))
        assertEquals("DeepSeek AI", formatCompactModelLabelWithLogo("DeepSeek AI", harnessId = "dsh"))
        assertEquals("DeepSeek", formatCompactModelLabelWithLogo("DeepSeek", harnessId = "dsh"))

        // Qwen / Grok / Kimi / GLM / MiniMax / Meta / Mistral
        assertEquals("3 Coder", formatCompactModelLabelWithLogo("Qwen 3 Coder", hasVendorLogo = true))
        assertEquals("3 Coder", formatCompactModelLabelWithLogo("Qwen3 Coder", hasVendorLogo = true))
        assertEquals("Qwen3", formatCompactModelLabelWithLogo("Qwen3", hasVendorLogo = true))
        assertEquals("Qwen 3", formatCompactModelLabelWithLogo("Qwen 3", hasVendorLogo = true))
        assertEquals("Qwen 3", formatCompactModelLabelWithLogo("Alibaba Qwen 3", hasVendorLogo = true))
        assertEquals("3 Coder", formatCompactModelLabelWithLogo("Alibaba Qwen 3 Coder", hasVendorLogo = true))
        assertEquals("3 Coder", formatCompactModelLabelWithLogo("qwen/qwen-3-coder", hasVendorLogo = true))
        assertEquals("2.5", formatCompactModelLabelWithLogo("Qwen2.5", hasVendorLogo = true))
        assertEquals("QwenBot", formatCompactModelLabelWithLogo("QwenBot", hasVendorLogo = true))

        assertEquals("3 Mini", formatCompactModelLabelWithLogo("Grok 3 Mini", harnessId = "grok"))
        assertEquals("3 Mini", formatCompactModelLabelWithLogo("xAI Grok 3 Mini", harnessId = "grok"))
        assertEquals("Grok 3", formatCompactModelLabelWithLogo("Grok 3", harnessId = "grok"))
        assertEquals("Grok 3", formatCompactModelLabelWithLogo("xAI Grok 3", harnessId = "grok"))
        assertEquals("Grokking", formatCompactModelLabelWithLogo("Grokking", harnessId = "grok"))

        assertEquals("K2", formatCompactModelLabelWithLogo("Kimi K2", hasVendorLogo = true))
        assertEquals("K2", formatCompactModelLabelWithLogo("Moonshot Kimi K2", hasVendorLogo = true))
        assertEquals("K2", formatCompactModelLabelWithLogo("moonshot/kimi-k2", hasVendorLogo = true))
        assertEquals("Kimi", formatCompactModelLabelWithLogo("Kimi", hasVendorLogo = true))

        assertEquals("4.7", formatCompactModelLabelWithLogo("GLM-4.7", hasVendorLogo = true))
        assertEquals("4.5 Air", formatCompactModelLabelWithLogo("GLM 4.5 Air", hasVendorLogo = true))
        assertEquals("4.7", formatCompactModelLabelWithLogo("Zhipu GLM-4.7", hasVendorLogo = true))
        assertEquals("4.7", formatCompactModelLabelWithLogo("zhipu/glm-4.7", hasVendorLogo = true))
        assertEquals("GLM-4", formatCompactModelLabelWithLogo("GLM-4", hasVendorLogo = true))
        assertEquals("GLM-4", formatCompactModelLabelWithLogo("Zhipu GLM-4", hasVendorLogo = true))

        assertEquals("M2.5", formatCompactModelLabelWithLogo("MiniMax M2.5", hasVendorLogo = true))
        assertEquals("MiniMax-01", formatCompactModelLabelWithLogo("MiniMax-01", hasVendorLogo = true))
        assertEquals("3.3 70B", formatCompactModelLabelWithLogo("Meta Llama 3.3 70B", hasVendorLogo = true))
        assertEquals("Llama 3", formatCompactModelLabelWithLogo("Meta Llama 3", hasVendorLogo = true))
        assertEquals("Large 2", formatCompactModelLabelWithLogo("Mistral Large 2", hasVendorLogo = true))

        // Cross-vendor mismatch, generic icon / no logo, unknown models, and empty inputs
        assertEquals("Claude Sonnet 4.6", formatCompactModelLabelWithLogo("Claude Sonnet 4.6", harnessId = "agy"))
        assertEquals("Gemini Neon", formatCompactModelLabelWithLogo("Gemini Neon", harnessId = "claude"))
        assertEquals("Gemini Neon", formatCompactModelLabelWithLogo("Gemini Neon", harnessId = "opencode"))
        assertEquals("Gemini Neon", formatCompactModelLabelWithLogo("Gemini Neon", harnessId = "custom-acp"))
        assertEquals("Gemini Neon", formatCompactModelLabelWithLogo("Gemini Neon", hasVendorLogo = false))
        assertEquals("my-custom-model", formatCompactModelLabelWithLogo("my-custom-model", hasVendorLogo = true))
        assertEquals("Gemini ---", formatCompactModelLabelWithLogo("Gemini ---", harnessId = "agy"))
        assertEquals("", formatCompactModelLabelWithLogo("", hasVendorLogo = true))
        assertEquals("", formatCompactModelLabelWithLogo("   ", hasVendorLogo = true))

        // End-to-end with splitCompactModelDisplay + thinking level
        val agyCatalog = listOf("gemini-neon-low", "gemini-neon-medium", "gemini-neon-high")
        val agyNames = mapOf("gemini-neon-medium" to "Gemini Neon (Medium)")
        val split = splitCompactModelDisplay("gemini-neon-medium", agyCatalog, "Default", agyNames)
        assertEquals(CompactModelDisplay("Gemini Neon", "medium"), split)
        assertEquals("Neon", formatCompactModelLabelWithLogo(split.label, harnessId = "agy"))
    }
}
