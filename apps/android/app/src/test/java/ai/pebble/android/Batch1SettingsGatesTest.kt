package ai.pebble.android

import ai.pebble.android.data.ALL_DEVICE_PERMISSIONS
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.BotUpdate
import ai.pebble.android.data.ClusterHostView
import ai.pebble.android.data.CreateBotRequest
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.NodeSettings
import ai.pebble.android.data.PeerGatesPatch
import ai.pebble.android.data.PermissionClampInfo
import ai.pebble.android.data.SettingsData
import ai.pebble.android.data.buildGlobalDefaultModelPatch
import ai.pebble.android.data.buildPeerGatesPath
import ai.pebble.android.data.canEditPeerGates
import ai.pebble.android.data.countOnlineExecutableHosts
import ai.pebble.android.data.effectivePeerPermissions
import ai.pebble.android.data.formatDeviceGateError
import ai.pebble.android.data.formatFollowGlobalSummary
import ai.pebble.android.data.formatPermissionClampBadgeText
import ai.pebble.android.data.formatPermissionClampBannerText
import ai.pebble.android.data.formatPermissionClampDetailText
import ai.pebble.android.data.isBotCustomHarness
import ai.pebble.android.data.isBotOverridingGlobalEngineOrModel
import ai.pebble.android.data.isPeerExecutableHost
import ai.pebble.android.data.normalizeDeviceMaxPermMode
import ai.pebble.android.data.parsePermissionClampPayload
import ai.pebble.android.data.resolveEffectiveBotHarness
import ai.pebble.android.data.resolveEffectiveBotModel
import ai.pebble.android.data.resolveExplicitBotHarness
import ai.pebble.android.data.resolvePeerRoleTier
import ai.pebble.android.data.resolveTaskPermissionClamp
import ai.pebble.android.data.toggleDevicePermission
import ai.pebble.android.data.wouldLeaveNoExecutableHost
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.buildChatSettingsPatch
import ai.pebble.android.ui.chat.resolveInitialChatSettingsSeed
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.settings.RemoteSubTab
import ai.pebble.android.ui.settings.SettingsTab
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class Batch1SettingsGatesTest {

    @Test
    fun globalHarnessAndModelLinkageSupportsFollowGlobalAndOverrides() {
        val inheritedBot = HubJson.decodeFromString<BotStatus>(
            """
            {
              "id": "bot-follow",
              "name": "Follow Bot",
              "harness": "claude",
              "harnessInherited": true,
              "model": "claude-sonnet-4-5",
              "modelInherited": true
            }
            """.trimIndent(),
        )
        assertEquals(true, inheritedBot.harnessInherited)
        assertEquals("", resolveExplicitBotHarness(inheritedBot))

        val customHarnessBot = HubJson.decodeFromString<BotStatus>(
            """
            {
              "id": "bot-custom",
              "name": "Custom Bot",
              "harness": "codex",
              "harnessInherited": false,
              "model": "",
              "modelInherited": true
            }
            """.trimIndent(),
        )
        assertEquals(false, customHarnessBot.harnessInherited)
        assertEquals("codex", resolveExplicitBotHarness(customHarnessBot))

        val settingsCodex = SettingsData(
            defaultHarness = "codex",
            defaultModel = "gpt-5.3-codex",
            defaultModels = mapOf("claude" to "claude-sonnet-4-6", "codex" to "gpt-5.3-codex"),
            harnesses = listOf(
                HarnessInfo(id = "claude", label = "Claude Code", installed = true),
                HarnessInfo(id = "codex", label = "Codex", installed = true),
            ),
        )
        // Follow-global bot tracks new global defaultHarness & defaultModel immediately
        assertEquals("codex", resolveEffectiveBotHarness(inheritedBot, settingsCodex))
        assertEquals("gpt-5.3-codex", resolveEffectiveBotModel(inheritedBot, settingsCodex))
        assertFalse(isBotCustomHarness(inheritedBot, settingsCodex))
        assertFalse(isBotOverridingGlobalEngineOrModel(inheritedBot, settingsCodex))

        // Custom harness bot keeps its own harness and resolves that harness's per-harness default
        assertEquals("codex", resolveEffectiveBotHarness(customHarnessBot, settingsCodex))
        assertTrue(isBotCustomHarness(customHarnessBot, settingsCodex))
        assertTrue(isBotOverridingGlobalEngineOrModel(customHarnessBot, settingsCodex))

        val settingsClaude = settingsCodex.copy(defaultHarness = "claude", defaultModel = "claude-sonnet-4-6")
        assertEquals("claude", resolveEffectiveBotHarness(inheritedBot, settingsClaude))
        assertEquals("claude-sonnet-4-6", resolveEffectiveBotModel(inheritedBot, settingsClaude))
        assertEquals("codex", resolveEffectiveBotHarness(customHarnessBot, settingsClaude))
        assertEquals("gpt-5.3-codex", resolveEffectiveBotModel(customHarnessBot, settingsClaude))

        // Per-harness defaultModelsPatch preserves other harnesses and writes target harness
        val setPatch = buildGlobalDefaultModelPatch("claude", "claude-opus-4-6")
        assertEquals("claude", setPatch.defaultHarness)
        assertEquals("claude-opus-4-6", setPatch.defaultModel)
        assertEquals(mapOf("claude" to "claude-opus-4-6"), setPatch.defaultModelsPatch)

        val clearPatch = buildGlobalDefaultModelPatch("claude", "")
        assertEquals("claude", clearPatch.defaultHarness)
        assertEquals("", clearPatch.defaultModel)
        assertEquals(mapOf("claude" to ""), clearPatch.defaultModelsPatch)

        val summary = formatFollowGlobalSummary(
            settings = settingsCodex,
            models = mapOf("codex" to listOf("gpt-5.3-codex")),
            modelNames = emptyMap(),
        )
        assertTrue(summary.contains("Codex"))
        assertTrue(summary.contains("GPT-5.3 Codex", ignoreCase = true))

        // Serialization preserves explicit "" for harness & model
        val createFollow = CreateBotRequest(id = "b-new", name = "New", harness = "", model = "").toBodyMap()
        assertTrue(createFollow.containsKey("harness"))
        assertEquals("", createFollow["harness"])
        assertTrue(createFollow.containsKey("model"))
        assertEquals("", createFollow["model"])

        val updateFollow = BotUpdate(harness = "", model = "").toBodyMap()
        assertTrue(updateFollow.containsKey("harness"))
        assertEquals("", updateFollow["harness"])
        assertTrue(updateFollow.containsKey("model"))
        assertEquals("", updateFollow["model"])

        // ChatSettings seed & patch support follow-global ("") harness bidirectional toggle
        val seedFollow = resolveInitialChatSettingsSeed(inheritedBot, settingsCodex, allowFollowGlobalHarness = true)
        assertEquals("", seedFollow.harness)
        assertEquals("", seedFollow.explicitModel)

        val seedCustom = resolveInitialChatSettingsSeed(customHarnessBot, settingsCodex, allowFollowGlobalHarness = true)
        assertEquals("codex", seedCustom.harness)

        val patchResetToGlobal = buildChatSettingsPatch(
            currentHarness = "codex",
            currentExplicitModel = "gpt-5.3-codex",
            currentPermMode = "",
            nextHarness = "",
            nextModel = "",
            nextPermMode = "",
            allowEmptyHarness = true,
        )
        assertEquals(mapOf("harness" to "", "model" to ""), patchResetToGlobal)

        val patchOverrideHarness = buildChatSettingsPatch(
            currentHarness = "",
            currentExplicitModel = "",
            currentPermMode = "",
            nextHarness = "claude",
            nextModel = "",
            nextPermMode = "",
            allowEmptyHarness = true,
        )
        assertEquals(mapOf("harness" to "claude"), patchOverrideHarness)

        val patchNoopFollow = buildChatSettingsPatch(
            currentHarness = "",
            currentExplicitModel = "",
            currentPermMode = "",
            nextHarness = "",
            nextModel = "",
            nextPermMode = "",
            allowEmptyHarness = true,
        )
        assertTrue(patchNoopFollow.isEmpty())
    }

    @Test
    fun deviceGatesDecodeEvaluateSafeguardsAndBuildPatchRequests() {
        val nodeSettings = HubJson.decodeFromString<NodeSettings>(
            """
            {
              "id": "mac-mini",
              "name": "Mac mini",
              "priorityTier": "primary",
              "permissions": ["agent", "files"],
              "permissionsExplicit": true,
              "maxPermissionMode": "ask"
            }
            """.trimIndent(),
        )
        assertEquals(listOf("agent", "files"), nodeSettings.permissions)
        assertTrue(nodeSettings.permissionsExplicit)
        assertEquals("ask", nodeSettings.maxPermissionMode)

        val hostView = HubJson.decodeFromString<ClusterHostView>(
            """
            {
              "hostId": "mac-mini",
              "name": "Mac mini",
              "permissions": ["agent", "exec", "files", "desktop"],
              "maxPermissionMode": "plan"
            }
            """.trimIndent(),
        )
        assertEquals(listOf("agent", "exec", "files", "desktop"), hostView.permissions)
        assertEquals("plan", hostView.maxPermissionMode)

        val hostSelf = MeshPeerItem(
            id = "self-host",
            name = "Self",
            isSelf = true,
            online = true,
            scheduleMode = "auto",
            priorityTier = "primary",
            sourceKind = "host",
            permissions = null,
            maxPermissionMode = "",
        )
        val peerClientOnly = MeshPeerItem(
            id = "laptop",
            name = "Laptop",
            isSelf = false,
            online = true,
            scheduleMode = "client_only",
            priorityTier = "client_only",
            sourceKind = "host",
            permissions = listOf("agent", "files"),
            maxPermissionMode = "ask",
        )
        val offlinePeer = MeshPeerItem(
            id = "offline-box",
            name = "Offline",
            isSelf = false,
            online = false,
            scheduleMode = "auto",
            priorityTier = "standard",
            sourceKind = "host",
        )
        val thinNode = MeshPeerItem(
            id = "node/linux 1",
            name = "Linux Node",
            isSelf = false,
            online = true,
            scheduleMode = "on_demand",
            priorityTier = "on_demand",
            sourceKind = "node",
            permissions = listOf("agent", "exec"),
            maxPermissionMode = "plan",
        )

        assertEquals(ALL_DEVICE_PERMISSIONS, effectivePeerPermissions(hostSelf))
        assertEquals(listOf("agent", "files"), effectivePeerPermissions(peerClientOnly))
        assertEquals("", normalizeDeviceMaxPermMode("auto"))
        assertEquals("ask", normalizeDeviceMaxPermMode(" ASK "))
        assertEquals("plan", normalizeDeviceMaxPermMode("plan"))
        assertEquals("primary", resolvePeerRoleTier(hostSelf))
        assertEquals("client_only", resolvePeerRoleTier(peerClientOnly))
        assertEquals("on_demand", resolvePeerRoleTier(thinNode))

        assertTrue(isPeerExecutableHost(hostSelf))
        assertFalse(isPeerExecutableHost(peerClientOnly))
        assertFalse(isPeerExecutableHost(offlinePeer))
        assertTrue(isPeerExecutableHost(thinNode))
        assertEquals(2, countOnlineExecutableHosts(listOf(hostSelf, peerClientOnly, offlinePeer, thinNode)))
        assertEquals(1, countOnlineExecutableHosts(listOf(hostSelf, peerClientOnly, offlinePeer)))

        // Last executable host safeguard
        assertTrue(wouldLeaveNoExecutableHost(hostSelf, PeerGatesPatch(priorityTier = "client_only"), onlineExecutableHostCount = 1))
        assertTrue(wouldLeaveNoExecutableHost(hostSelf, PeerGatesPatch(permissions = listOf("files", "desktop")), onlineExecutableHostCount = 1))
        assertFalse(wouldLeaveNoExecutableHost(hostSelf, PeerGatesPatch(priorityTier = "on_demand"), onlineExecutableHostCount = 1))
        assertFalse(wouldLeaveNoExecutableHost(hostSelf, PeerGatesPatch(priorityTier = "client_only"), onlineExecutableHostCount = 2))
        assertFalse(wouldLeaveNoExecutableHost(peerClientOnly, PeerGatesPatch(priorityTier = "standard"), onlineExecutableHostCount = 1))

        assertTrue(canEditPeerGates(hostSelf))
        assertTrue(canEditPeerGates(peerClientOnly))
        assertFalse(canEditPeerGates(offlinePeer))

        assertEquals(listOf("agent", "files", "desktop"), toggleDevicePermission(ALL_DEVICE_PERMISSIONS, "exec", false))
        assertEquals(listOf("agent", "exec", "files", "desktop"), toggleDevicePermission(listOf("files", "agent", "desktop"), "exec", true))

        // API path & request body serialization
        assertEquals("/api/cluster/hosts/local", buildPeerGatesPath(hostSelf))
        assertEquals("/api/cluster/hosts/laptop", buildPeerGatesPath(peerClientOnly))
        assertEquals("/api/nodes/node%2Flinux%201", buildPeerGatesPath(thinNode))

        val hostPatch = PeerGatesPatch(
            priorityTier = "standard",
            permissions = listOf("agent", "files"),
            maxPermissionMode = "ask",
            allowPeerView = true,
            allowPeerControl = false,
            allowPeerIntranet = true,
        )
        val client = ApiClient(base = "http://127.0.0.1:3789", token = "tok")
        val hostReq = client.buildRequest(
            path = buildPeerGatesPath(peerClientOnly),
            method = "PATCH",
            body = hostPatch.toBodyMap(forThinNode = false),
        )
        assertEquals("PATCH", hostReq.method)
        assertEquals("http://127.0.0.1:3789/api/cluster/hosts/laptop", hostReq.url.toString())
        val hostBuf = Buffer()
        hostReq.body!!.writeTo(hostBuf)
        val hostJson = hostBuf.readUtf8()
        assertTrue(hostJson.contains(""""priorityTier":"standard""""))
        assertTrue(hostJson.contains(""""maxPermissionMode":"ask""""))
        assertTrue(hostJson.contains(""""allowPeerControl":false"""))

        val nodeReq = client.buildRequest(
            path = buildPeerGatesPath(thinNode),
            method = "PATCH",
            body = hostPatch.toBodyMap(forThinNode = true),
        )
        assertEquals("PATCH", nodeReq.method)
        assertEquals("http://127.0.0.1:3789/api/nodes/node%2Flinux%201", nodeReq.url.toString())
        val nodeBuf = Buffer()
        nodeReq.body!!.writeTo(nodeBuf)
        val nodeJson = nodeBuf.readUtf8()
        assertTrue(nodeJson.contains(""""maxPermissionMode":"ask""""))
        assertFalse(nodeJson.contains("allowPeerView"))

        val prevLang = L.lang
        try {
            L.lang = "en"
            assertEquals(
                L.t("deviceGatesAdminOnlyHint"),
                formatDeviceGateError(HubException("forbidden", status = 403, code = "device_gate_admin_required"), L::t),
            )
            assertEquals(
                L.t("deviceGatesAdminOnlyHint"),
                formatDeviceGateError(HubException("forbidden", status = 403, code = "peer_proxy_forbidden"), L::t),
            )
            assertEquals(
                L.t("deviceGateUnsupportedNode"),
                formatDeviceGateError(HubException("unsupported", status = 400, code = "unsupported_remote_gate_update"), L::t),
            )
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun permissionClampDecodesResolvesFormatsAndRoutesToDeviceSettings() {
        val taskWithClamp = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "tsk_clamp_1",
              "botId": "bot-1",
              "kind": "worker",
              "status": "running",
              "deviceId": "mac-mini",
              "permissionMode": "ask",
              "permissionClamp": {
                "requestedMode": "auto",
                "effectiveMode": "ask",
                "ceilingMode": "ask",
                "deviceId": "mac-mini",
                "deviceName": "Mac mini",
                "reason": "device_max_permission_mode"
              }
            }
            """.trimIndent(),
        )
        assertNotNull(taskWithClamp.permissionClamp)
        assertEquals("auto", taskWithClamp.permissionClamp?.requestedMode)
        assertEquals("ask", taskWithClamp.permissionClamp?.effectiveMode)
        assertEquals("Mac mini", taskWithClamp.permissionClamp?.deviceName)

        // Fallback to task event when task.permissionClamp is absent
        val taskWithoutDirect = BotTask(id = "tsk_clamp_2", botId = "bot-1", kind = "worker", status = "running")
        val clampEvent = BotTaskEvent(
            seq = 12L,
            taskId = "tsk_clamp_2",
            botId = "bot-1",
            eventType = "permission_clamped",
            payload = buildJsonObject {
                put("requestedMode", "auto")
                put("effectiveMode", "plan")
                put("ceilingMode", "plan")
                put("deviceId", "linux-box")
                put("deviceName", "Linux Box")
                put("reason", "device_max_permission_mode")
            },
        )
        val resolvedFromEvent = resolveTaskPermissionClamp(taskWithoutDirect, listOf(clampEvent))
        assertNotNull(resolvedFromEvent)
        assertEquals("plan", resolvedFromEvent?.effectiveMode)
        assertEquals("Linux Box", resolvedFromEvent?.deviceName)
        assertNull(parsePermissionClampPayload(buildJsonObject { put("requestedMode", "auto") }))

        val prevLang = L.lang
        try {
            L.lang = "en"
            val deviceBanner = formatPermissionClampBannerText(taskWithClamp.permissionClamp!!, L::t)
            assertTrue(deviceBanner.contains("Mac mini"))
            assertTrue(deviceBanner.contains(L.t("permMode_auto")))
            assertTrue(deviceBanner.contains(L.t("permMode_ask")))

            val parentClamp = PermissionClampInfo(
                requestedMode = "auto",
                effectiveMode = "plan",
                reason = "parent_task_ceiling",
            )
            val parentBanner = formatPermissionClampBannerText(parentClamp, L::t)
            assertTrue(parentBanner.contains(L.t("permMode_auto")))
            assertTrue(parentBanner.contains(L.t("permMode_plan")))

            val detailText = formatPermissionClampDetailText(taskWithClamp.permissionClamp!!, L::t)
            assertTrue(detailText.contains("Mac mini"))
            assertTrue(detailText.contains(L.t("permMode_ask")))

            val badgeText = formatPermissionClampBadgeText(taskWithClamp.permissionClamp!!, L::t)
            assertTrue(badgeText.contains(L.t("permMode_ask")))
        } finally {
            L.lang = prevLang
        }

        // Router jump to device settings focuses target peer in Mesh tab
        val router = PebbleRouter()
        router.openDeviceSettings("mac-mini")
        assertTrue(router.inSettings)
        assertEquals(SettingsTab.REMOTE, router.settingsTab)
        assertEquals(RemoteSubTab.MESH, router.remoteSubTab)
        assertEquals("mac-mini", router.pendingFocusPeerId)
    }

    @Test
    fun coordinatorCanApproveAndBatch1I18nKeysWork() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "defaultHarness": "claude",
              "coordinatorCanApprove": true,
              "sessionContext": {
                "autoRotate": true,
                "preExpiryWarmCompact": true
              }
            }
            """.trimIndent(),
        )
        assertEquals(true, settings.coordinatorCanApprove)
        assertEquals(true, settings.sessionContext?.autoRotate)

        val botFollow = HubJson.decodeFromString<BotStatus>(
            """{"id":"chief","name":"Chief","effectiveCoordinatorCanApprove":true}""",
        )
        assertNull(botFollow.coordinatorCanApprove)
        assertEquals(true, botFollow.effectiveCoordinatorCanApprove)

        val botExplicitOff = HubJson.decodeFromString<BotStatus>(
            """{"id":"sub","name":"Sub","coordinatorCanApprove":false,"effectiveCoordinatorCanApprove":false}""",
        )
        assertEquals(false, botExplicitOff.coordinatorCanApprove)
        assertEquals(false, botExplicitOff.effectiveCoordinatorCanApprove)

        val patchEnable = BotUpdate(coordinatorCanApprove = true).toBodyMap()
        assertEquals(true, patchEnable["coordinatorCanApprove"])
        assertFalse(patchEnable.containsKey("clearCoordinatorCanApprove"))

        val patchClear = BotUpdate(clearCoordinatorCanApprove = true).toBodyMap()
        assertEquals(true, patchClear["clearCoordinatorCanApprove"])
        assertFalse(patchClear.containsKey("coordinatorCanApprove"))

        val requiredKeys = listOf(
            "followGlobalDefault",
            "followGlobalCurrent",
            "followGlobalHarnessModelHint",
            "botCustomHarnessOverride",
            "botResetToGlobal",
            "botOverridesSectionDesc",
            "deviceGatesSection",
            "deviceRoleLabel",
            "deviceRoleRestoreHost",
            "deviceRoleLastHostWarnTitle",
            "deviceRoleLastHostWarnDesc",
            "deviceMaxPermModeLabel",
            "deviceMaxPermModeHint",
            "deviceMaxPermModeUnlimited",
            "deviceCapabilitiesLabel",
            "devicePermAgent",
            "devicePermExec",
            "devicePermFiles",
            "devicePermDesktop",
            "deviceGatesAdminOnlyHint",
            "deviceGateUnsupportedNode",
            "taskPermClampedBanner",
            "taskPermClampedParentBanner",
            "taskPermClampedBadge",
            "taskPermClampedDetail",
            "taskPermClampedOpenDevice",
            "coordCanApproveLabel",
            "coordCanApproveDesc",
            "coordCanApproveBotDesc",
            "coordCanApproveFollowGlobal",
            "coordCanApproveOn",
            "coordCanApproveOff",
        )
        val prevLang = L.lang
        try {
            for (lang in listOf("en", "zh-CN")) {
                L.lang = lang
                for (key in requiredKeys) {
                    val value = L.t(key)
                    assertNotEquals("Missing translation for $key in $lang", key, value)
                    assertTrue("Empty translation for $key in $lang", value.isNotBlank())
                }
            }
        } finally {
            L.lang = prevLang
        }
    }
}
