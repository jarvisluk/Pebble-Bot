package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardAction
import ai.pebble.android.data.ChatCardField
import ai.pebble.android.data.ChatCardItem
import ai.pebble.android.data.ChatCardOption
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.data.TaskPlacementView
import ai.pebble.android.data.formatTakeoverSubBotLabel
import ai.pebble.android.data.reconcileTakeoverNotificationDiff
import ai.pebble.android.i18n.L
import ai.pebble.android.notify.NotificationHelper
import ai.pebble.android.ui.chat.hasDreamDemoteAction
import ai.pebble.android.ui.chat.isCardItemResolved
import ai.pebble.android.ui.chat.isTaskCoveredByTopTakeover
import ai.pebble.android.ui.chat.isVaultSaveCardCode
import ai.pebble.android.ui.chat.resolveActionCardItems
import ai.pebble.android.ui.chat.resolveCardEyebrow
import ai.pebble.android.ui.chat.resolveCardItemStatusKey
import ai.pebble.android.ui.chat.resolveChatTakeoverBannerModel
import ai.pebble.android.ui.chat.resolveTakeoverActionBotId
import ai.pebble.android.ui.chat.resolveTakeoverActionDesktopTarget
import ai.pebble.android.ui.chat.resolveTakeoverCardDeviceName
import ai.pebble.android.ui.chat.resolveTakeoverProgressTerminalKey
import ai.pebble.android.ui.chat.resolveVaultCardErrorKey
import ai.pebble.android.ui.chat.resolveVaultKindLabelKey
import ai.pebble.android.ui.chat.resolveVaultSaveTerminalKey
import ai.pebble.android.ui.chat.selectChatBannerTakeover
import ai.pebble.android.ui.chat.visibleBlockedTasksForDock
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TakeoverCardAndVaultReceiptTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    @Test
    fun frozenNineKeysExistAcrossAllNineLocales() {
        val keys = listOf(
            "secretReceiptVaultAuto",
            "cardTakeoverBadge",
            "cardTakeoverTitle",
            "cardTakeoverOpenAction",
            "cardTakeoverResolved",
            "cardTakeoverRevoked",
            "cardTakeoverSuperseded",
            "cardTakeoverCancelled",
            "cardFieldApp",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (key in keys) {
                val value = L.t(key)
                assertTrue("key $key should be non-blank in $loc", value.isNotBlank())
                assertNotEquals("key $key should be translated in $loc", key, value)
            }
            val interpolated = L.t("secretReceiptVaultAuto", mapOf("name" to "GitHub"))
            assertTrue("secretReceiptVaultAuto should interpolate {name} in $loc: $interpolated", interpolated.contains("GitHub"))
        }

        L.lang = "en"
        assertEquals("Auto-reused Vault · GitHub", L.t("secretReceiptVaultAuto", mapOf("name" to "GitHub")))
        assertEquals("Takeover", L.t("cardTakeoverBadge"))
        assertEquals("Human takeover required", L.t("cardTakeoverTitle"))
        assertEquals("Take over", L.t("cardTakeoverOpenAction"))
        assertEquals("Resumed", L.t("cardTakeoverResolved"))
        assertEquals("Revoked & redirected", L.t("cardTakeoverRevoked"))
        assertEquals("Superseded by newer takeover", L.t("cardTakeoverSuperseded"))
        assertEquals("Takeover cancelled", L.t("cardTakeoverCancelled"))
        assertEquals("App", L.t("cardFieldApp"))
    }

    @Test
    fun vaultSaveProposalKeysExistAcrossAllNineLocales() {
        val keys = listOf(
            "cardFieldVaultItem",
            "cardFieldVaultKind",
            "cardFieldVaultSource",
            "cardFieldVaultSummary",
            "cardFieldVaultTarget",
            "cardVaultErrExpired",
            "cardVaultErrSystemProtected",
            "cardVaultKindApiEnv",
            "cardVaultKindOsPassword",
            "cardVaultKindPersonalInfo",
            "cardVaultKindSshKey",
            "cardVaultKindWebsiteLogin",
            "cardVaultOverwriteApproveAction",
            "cardVaultOverwriteBadge",
            "cardVaultOverwriteTitle",
            "cardVaultOverwriteWarning",
            "cardVaultSaveApproveAction",
            "cardVaultSaveBadge",
            "cardVaultSaveRejectAction",
            "cardVaultSaveTitle",
            "cardVaultStatusCancelled",
            "cardVaultStatusExpired",
            "cardVaultStatusRejected",
            "cardVaultStatusSaved",
            "cardVaultStatusUpdated",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (key in keys) {
                val value = L.t(key)
                assertTrue("key $key should be non-blank in $loc", value.isNotBlank())
                assertNotEquals("key $key should be translated in $loc", key, value)
            }
        }
        L.lang = "zh-CN"
        assertEquals("同意存入", L.t("cardVaultSaveApproveAction"))
        assertEquals("同意覆盖更新", L.t("cardVaultOverwriteApproveAction"))
        assertEquals("拒绝", L.t("cardVaultSaveRejectAction"))
    }

    @Test
    fun vaultSaveProposalCardHelpersAndActionDeserialization() {
        assertTrue(isVaultSaveCardCode("vault_save_proposal"))
        assertTrue(isVaultSaveCardCode("vault_save_overwrite"))
        assertEquals(false, isVaultSaveCardCode("takeover_progress"))

        assertNull(resolveVaultSaveTerminalKey("vault_save_proposal", "pending", null))
        assertEquals("cardVaultStatusSaved" to true, resolveVaultSaveTerminalKey("vault_save_proposal", "confirmed", "saved"))
        assertEquals("cardVaultStatusUpdated" to true, resolveVaultSaveTerminalKey("vault_save_overwrite", "confirmed", "updated"))
        assertEquals("cardVaultStatusRejected" to false, resolveVaultSaveTerminalKey("vault_save_proposal", "dismissed", "rejected"))
        assertEquals("cardVaultStatusExpired" to false, resolveVaultSaveTerminalKey("vault_save_proposal", "dismissed", "expired"))
        assertEquals("cardVaultStatusCancelled" to false, resolveVaultSaveTerminalKey("vault_save_proposal", "dismissed", "cancelled"))

        assertEquals("cardVaultKindWebsiteLogin", resolveVaultKindLabelKey("website_login"))
        assertEquals("cardVaultKindApiEnv", resolveVaultKindLabelKey("api_env"))
        assertEquals("cardVaultKindOsPassword", resolveVaultKindLabelKey("os_password"))
        assertEquals("cardVaultKindSshKey", resolveVaultKindLabelKey("ssh_key"))
        assertEquals("cardVaultKindPersonalInfo", resolveVaultKindLabelKey("personal_info"))
        assertNull(resolveVaultKindLabelKey("unknown"))

        assertEquals("cardVaultErrExpired", resolveVaultCardErrorKey("vault_proposal_expired"))
        assertEquals("cardVaultErrSystemProtected", resolveVaultCardErrorKey("vault_system_managed_protected"))
        assertNull(resolveVaultCardErrorKey("other"))

        val act = HubJson.decodeFromString<ChatCardAction>(
            """{"id":"approve","label":"Approve & Overwrite","style":"primary","kind":"vault_save_approve","payload":{"proposalId":"vsp_123","overwrite":true}}""",
        )
        assertEquals("vault_save_approve", act.kind)
        assertEquals("true", act.payload?.get("overwrite")?.toString())
    }

    @Test
    fun chatCardActionDeserializesPayloadAndDefaultsToNull() {
        val withPayload = HubJson.decodeFromString<ChatCardAction>(
            """
            {
              "id": "open_desktop",
              "label": "Take over",
              "style": "primary",
              "kind": "takeover_open_desktop",
              "payload": {
                "target": "local",
                "deviceId": "",
                "originHostId": "predator-a0c1",
                "botId": "ops",
                "takeoverId": "to_123",
                "taskId": "tsk_456"
              }
            }
            """.trimIndent(),
        )
        assertEquals("takeover_open_desktop", withPayload.kind)
        assertEquals("predator-a0c1", withPayload.payload?.get("originHostId")?.toString()?.trim('"'))

        val withoutPayload = HubJson.decodeFromString<ChatCardAction>(
            """{"id":"dismiss","label":"Dismiss","kind":"dismiss"}""",
        )
        assertNull(withoutPayload.payload)
    }

    @Test
    fun takeoverProgressTerminalStatusMapping() {
        assertNull(resolveTakeoverProgressTerminalKey("pending", null))
        assertNull(resolveTakeoverProgressTerminalKey("failed", null))
        assertEquals("cardTakeoverResolved", resolveTakeoverProgressTerminalKey("confirmed", "resolved"))
        assertEquals("cardTakeoverRevoked", resolveTakeoverProgressTerminalKey("dismissed", "revoked"))
        assertEquals("cardTakeoverSuperseded", resolveTakeoverProgressTerminalKey("dismissed", "superseded"))
        assertEquals("cardTakeoverCancelled", resolveTakeoverProgressTerminalKey("dismissed", "cancelled"))
        assertEquals("cardTakeoverResolved", resolveTakeoverProgressTerminalKey("resolved", null))
        assertEquals("cardTakeoverRevoked", resolveTakeoverProgressTerminalKey("revoked", null))
        assertEquals("cardTakeoverSuperseded", resolveTakeoverProgressTerminalKey("superseded", null))
        assertEquals("cardTakeoverCancelled", resolveTakeoverProgressTerminalKey("cancelled", null))
        assertEquals("cardTakeoverCancelled", resolveTakeoverProgressTerminalKey("dismissed", null))
    }

    @Test
    fun takeoverOpenDesktopActionTargetResolution() {
        val targets = listOf(
            DesktopTarget(id = "local", canonicalId = "host:self-1", hostId = "self-1", name = "MacBook Pro", local = true, isSelf = true),
            DesktopTarget(id = "host:predator-a0c1", canonicalId = "predator-a0c1", hostId = "predator-a0c1", name = "Predator Linux", local = false),
        )

        val remoteOriginLocalTarget = buildJsonObject {
            put("target", "local")
            put("originHostId", "predator-a0c1")
            put("botId", "ops")
        }
        assertEquals(
            "host:predator-a0c1",
            resolveTakeoverActionDesktopTarget(
                payload = remoteOriginLocalTarget,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val selfOriginLocalTarget = buildJsonObject {
            put("target", "local")
            put("originHostId", "self-1")
        }
        assertEquals(
            "local",
            resolveTakeoverActionDesktopTarget(
                payload = selfOriginLocalTarget,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val explicitTarget = buildJsonObject {
            put("target", "host:predator-a0c1")
            put("originHostId", "self-1")
        }
        assertEquals(
            "host:predator-a0c1",
            resolveTakeoverActionDesktopTarget(
                payload = explicitTarget,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val deviceIdFallback = buildJsonObject {
            put("target", "local")
            put("deviceId", "node-gpu")
        }
        assertEquals(
            "node-gpu",
            resolveTakeoverActionDesktopTarget(
                payload = deviceIdFallback,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val virtualLocalRemoteOrigin = buildJsonObject {
            put("target", "local:virtual:ops")
            put("originHostId", "predator-a0c1")
        }
        assertEquals(
            "host:predator-a0c1:virtual:ops",
            resolveTakeoverActionDesktopTarget(
                payload = virtualLocalRemoteOrigin,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val bareVirtualRemoteOrigin = buildJsonObject {
            put("target", "virtual:beacon")
            put("originHostId", "predator-a0c1")
        }
        assertEquals(
            "host:predator-a0c1:virtual:beacon",
            resolveTakeoverActionDesktopTarget(
                payload = bareVirtualRemoteOrigin,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        val taskFallback = BotTask(
            id = "tsk_1",
            botId = "ops",
            kind = "desktop",
            status = "waiting_takeover",
            placement = TaskPlacementView(mode = "remote", targetDeviceId = "predator-a0c1", targetDeviceName = "Predator Linux"),
        )
        assertEquals(
            "predator-a0c1",
            resolveTakeoverActionDesktopTarget(
                payload = null,
                fallbackTakeover = TakeoverRequest(id = "to_1", target = "local"),
                fallbackTask = taskFallback,
                desktopTargets = targets,
                selfHostId = "self-1",
            ),
        )

        assertEquals(
            "ops",
            resolveTakeoverActionBotId(
                payload = remoteOriginLocalTarget,
                fallbackTakeover = TakeoverRequest(id = "to_1", botId = "other"),
                fallbackBotId = "fallback",
            ),
        )
        assertEquals(
            "other",
            resolveTakeoverActionBotId(
                payload = null,
                fallbackTakeover = TakeoverRequest(id = "to_1", botId = "other"),
                fallbackBotId = "fallback",
            ),
        )
    }

    @Test
    fun takeoverCardDeviceNameResolvesFromFieldOrPayload() {
        val targets = listOf(
            DesktopTarget(id = "local", canonicalId = "host:self-1", hostId = "self-1", name = "MacBook Pro", local = true, isSelf = true),
            DesktopTarget(id = "host:predator-a0c1", canonicalId = "predator-a0c1", hostId = "predator-a0c1", name = "Predator Linux", local = false),
        )
        val fromField = ChatCard(
            id = "c1",
            kind = "info",
            code = "takeover_progress",
            badge = "Takeover",
            title = "Human takeover required",
            fields = listOf(
                ChatCardField(label = "Device", value = "Predator"),
                ChatCardField(label = "App", value = "Chrome"),
            ),
            status = "pending",
        )
        assertEquals(
            "Predator",
            resolveTakeoverCardDeviceName(
                card = fromField,
                desktopTargets = targets,
                nodes = listOf(NodeInfo(id = "node-1", name = "Studio")),
                selfHostId = "self-1",
                selfDeviceName = "MacBook Pro",
                localizedBadge = "Takeover",
            ),
        )

        val fromPayload = ChatCard(
            id = "c2",
            kind = "info",
            code = "takeover_progress",
            badge = "Takeover",
            title = "Human takeover required",
            actions = listOf(
                ChatCardAction(
                    id = "open",
                    label = "Take over",
                    style = "primary",
                    kind = "takeover_open_desktop",
                    payload = buildJsonObject {
                        put("target", "local")
                        put("originHostId", "predator-a0c1")
                    },
                ),
            ),
            status = "pending",
        )
        assertEquals(
            "Predator Linux",
            resolveTakeoverCardDeviceName(
                card = fromPayload,
                desktopTargets = targets,
                selfHostId = "self-1",
                selfDeviceName = "MacBook Pro",
                localizedBadge = "Takeover",
            ),
        )
    }

    @Test
    fun stallCardEyebrowDeduplicatesTaskTitleAndProgressLabelIsNonMisleading() {
        val stalled = ChatCard(
            id = "c_stall",
            kind = "confirm",
            code = "task_stalled",
            badge = "May be stalled",
            title = "Sub-bot has no new progress",
            taskTitle = "Long task title that should only appear once",
            fields = listOf(
                ChatCardField(label = "Task", value = "Long task title that should only appear once"),
                ChatCardField(label = "Silent", value = "11m"),
                ChatCardField(label = "Summary", value = "Waiting for sub-agent"),
            ),
            status = "pending",
        )
        assertEquals("May be stalled", resolveCardEyebrow(stalled, "May be stalled"))
        assertEquals("@builder · May be stalled", resolveCardEyebrow(stalled.copy(taskAlias = "builder"), "May be stalled"))
        assertEquals(
            "May be stalled",
            resolveCardEyebrow(
                stalled.copy(taskAlias = "builder", fields = listOf(ChatCardField(label = "Task", value = "@builder"))),
                "May be stalled",
            ),
        )
        assertEquals(
            "Browser Checkout · Takeover",
            resolveCardEyebrow(
                stalled.copy(taskTitle = "Browser Checkout", fields = listOf(ChatCardField(label = "Device", value = "mac"))),
                "Takeover",
            ),
        )

        L.lang = "en"
        assertEquals("Recent progress", L.t("cardFieldProgress"))
        L.lang = "zh-CN"
        assertEquals("最近进展", L.t("cardFieldProgress"))
        L.lang = "zh-TW"
        assertEquals("最近進展", L.t("cardFieldProgress"))
    }

    @Test
    fun takeoverNotificationSpecCarriesBotColorSubBotAndFriendlyTarget() {
        L.lang = "zh-CN"
        val subTask = BotTask(
            id = "tsk_ph_1",
            botId = "beacon",
            kind = "desktop",
            title = "PostHog Login",
            alias = "posthog",
            status = "waiting_takeover",
        )
        val subLabel = formatTakeoverSubBotLabel(subTask, "tsk_ph_1")
        assertEquals("@posthog", subLabel)

        val subSpec = NotificationHelper.buildTakeoverNotificationSpec(
            reason = "需要人工完成 PostHog 验证",
            target = "host:predator-a0c1",
            targetName = "Predator",
            botId = "beacon",
            botName = "Beacon",
            botColor = "#c4605e",
            botIndex = 6,
            taskId = "tsk_ph_1",
            taskLabel = subLabel,
        )
        assertEquals("beacon", subSpec.botId)
        assertEquals("Beacon · @posthog", subSpec.title)
        assertEquals("需要接管远程桌面 (Predator)", subSpec.subText)
        assertEquals("需要人工完成 PostHog 验证", subSpec.body)
        assertEquals("#c4605e", subSpec.accentColorHex)
        assertEquals("tsk_ph_1", subSpec.subBotSeed)
        assertTrue(!subSpec.subBotColorHex.isNullOrBlank() && subSpec.subBotColorHex != "#c4605e")
        assertTrue(subSpec.deepLink.contains("bot=beacon"))

        val mainSpec = NotificationHelper.buildTakeoverNotificationSpec(
            reason = "Scan QR",
            target = "local",
            targetName = "Mac mini",
            botId = "beacon",
            botName = "Beacon",
            botColor = "#c4605e",
            botIndex = 6,
        )
        assertEquals("Beacon", mainSpec.title)
        assertEquals("需要接管远程桌面 (Mac mini)", mainSpec.subText)
        assertNull(mainSpec.subBotSeed)

        val anonSpec = NotificationHelper.buildTakeoverNotificationSpec(
            reason = "",
            target = "host:predator-a0c1",
        )
        assertEquals("需要接管远程桌面 (host:predator-a0c1)", anonSpec.title)
        assertNull(anonSpec.subText)
        assertEquals("#f59e0b", anonSpec.accentColorHex)
    }

    @Test
    fun reconcileTakeoverNotificationDiffCancelsRevokedAndTracksActive() {
        val activeIds = mutableSetOf<String>()
        val shown = mutableListOf<String>()
        val cancelled = mutableListOf<String>()

        val tk1 = TakeoverRequest(id = "to_1", target = "host:predator-a0c1", botId = "beacon", taskId = "tsk_1", reason = "CAPTCHA")
        reconcileTakeoverNotificationDiff(
            activeIds = activeIds,
            items = listOf(tk1),
            notifyNew = true,
            cancelAlert = { cancelled.add(it) },
            showAlert = { shown.add(it.id) },
        )
        assertEquals(listOf("to_1"), shown)
        assertTrue(cancelled.isEmpty())
        assertEquals(setOf("to_1"), activeIds)

        // Revoked -> empty takeover list must immediately cancel notification
        reconcileTakeoverNotificationDiff(
            activeIds = activeIds,
            items = emptyList(),
            notifyNew = true,
            cancelAlert = { cancelled.add(it) },
            showAlert = { shown.add(it.id) },
        )
        assertEquals(listOf("to_1"), cancelled)
        assertTrue(activeIds.isEmpty())

        // Re-added via HTTP bootstrap/refresh with notifyNew=false tracks ID without duplicate alert,
        // and subsequent HTTP refresh with empty list still cancels cleanly.
        val tk2 = TakeoverRequest(id = "to_2", target = "local", botId = "beacon", reason = "2FA")
        reconcileTakeoverNotificationDiff(
            activeIds = activeIds,
            items = listOf(tk2),
            notifyNew = false,
            cancelAlert = { cancelled.add(it) },
            showAlert = { shown.add(it.id) },
        )
        assertEquals(listOf("to_1"), shown)
        assertEquals(setOf("to_2"), activeIds)

        reconcileTakeoverNotificationDiff(
            activeIds = activeIds,
            items = emptyList(),
            notifyNew = false,
            cancelAlert = { cancelled.add(it) },
            showAlert = { shown.add(it.id) },
        )
        assertEquals(listOf("to_1", "to_2"), cancelled)
        assertTrue(activeIds.isEmpty())
    }

    @Test
    fun dreamGlobalRulePerItemCardAndLegacyChoiceCompatibility() {
        val dreamKeys = listOf(
            "cardDreamGlobalRuleDesc",
            "cardDreamGlobalRuleDescRevertOnly",
            "cardDreamGlobalRuleStatusDemoted",
            "cardDreamGlobalRuleStatusReverted",
            "cardActionDemoteToProject",
            "cardActionRevertGlobalRule",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (key in dreamKeys) {
                val value = L.t(key)
                assertTrue("key $key should be non-blank in $loc", value.isNotBlank())
                assertNotEquals("key $key should be translated in $loc", key, value)
            }
        }

        val card = HubJson.decodeFromString<ChatCard>(
            """
            {
              "id": "card_dream_1",
              "kind": "info",
              "code": "dream_global_rule",
              "badge": "Dream",
              "title": "Global rule auto-activated",
              "status": "pending",
              "revision": 1,
              "items": [
                {
                  "id": "mem_1",
                  "title": "Rule A",
                  "description": "Body A",
                  "badge": "pebble",
                  "status": "pending",
                  "actions": [
                    {"id":"demote","label":"Keep in project only","style":"secondary","kind":"memory_demote_to_project"},
                    {"id":"revert","label":"Revert","style":"danger","kind":"memory_revert_global"}
                  ]
                },
                {
                  "id": "mem_2",
                  "title": "Rule B",
                  "status": "confirmed",
                  "resolvedActionId": "revert",
                  "resolvedActionKind": "memory_revert_global"
                }
              ]
            }
            """.trimIndent(),
        )
        val items = resolveActionCardItems(card)
        assertEquals(2, items.size)
        assertEquals(1, card.revision)
        assertEquals(false, isCardItemResolved(items[0]))
        assertEquals(true, isCardItemResolved(items[1]))
        assertEquals("cardDreamGlobalRuleStatusReverted", resolveCardItemStatusKey(items[1]))
        assertEquals(
            "cardDreamGlobalRuleStatusDemoted",
            resolveCardItemStatusKey(
                ChatCardItem(
                    id = "mem_3",
                    title = "Rule C",
                    status = "confirmed",
                    resolvedActionId = "demote",
                    resolvedActionKind = "memory_demote_to_project",
                ),
            ),
        )
        assertTrue(hasDreamDemoteAction(card, items))

        val revertOnly = ChatCard(
            id = "card_dream_2",
            kind = "info",
            code = "dream_global_rule",
            title = "Global rule auto-activated",
            status = "pending",
            items = listOf(
                ChatCardItem(
                    id = "mem_x",
                    title = "Universal Rule",
                    status = "pending",
                    actions = listOf(ChatCardAction(id = "revert", label = "Revert", style = "danger", kind = "memory_revert_global")),
                ),
            ),
        )
        assertEquals(false, hasDreamDemoteAction(revertOnly, resolveActionCardItems(revertOnly)))

        val legacyChoice = ChatCard(
            id = "card_dream_legacy",
            kind = "choice",
            code = "dream_global_rule",
            title = "Global rule auto-activated",
            status = "pending",
            options = listOf(
                ChatCardOption(id = "mem_a", label = "Legacy A", description = "Desc A", badge = "pebble"),
                ChatCardOption(id = "mem_b", label = "Legacy B", description = "Desc B"),
            ),
        )
        val migrated = resolveActionCardItems(legacyChoice)
        assertEquals(2, migrated.size)
        assertEquals(listOf("memory_demote_to_project", "memory_revert_global"), migrated[0].actions?.map { it.kind })
        assertEquals(listOf("memory_revert_global"), migrated[1].actions?.map { it.kind })
    }

    @Test
    fun bottomTaskDockHidesSameSourceTakeoverTaskWhenTopBannerShowsIt() {
        val takeoverTask = BotTask(
            id = "tsk_to_1",
            botId = "b1",
            kind = "desktop",
            title = "Virtual screen login",
            status = "waiting_takeover",
            deviceId = "host:mac:virtual:1",
        )
        val secondTakeoverTask = BotTask(
            id = "tsk_to_2",
            botId = "b1",
            kind = "desktop",
            title = "Second screen login",
            status = "waiting_takeover",
            deviceId = "host:mac:virtual:2",
        )
        val desktopApprovalTask = BotTask(
            id = "tsk_appr",
            botId = "b1",
            kind = "desktop",
            title = "Confirm desktop action",
            status = "waiting_approval",
            deviceId = "host:mac:virtual:1",
        )
        val topTakeover = TakeoverRequest(
            id = "to_1",
            target = "host:mac:virtual:1",
            botId = "b1",
            taskId = "tsk_to_1",
            reason = "Complete CAPTCHA",
        )
        val otherBotTakeover = TakeoverRequest(
            id = "to_other",
            target = "local",
            botId = "b2",
            taskId = "tsk_other",
            reason = "Other bot takeover",
        )

        assertEquals("to_1", selectChatBannerTakeover(listOf(otherBotTakeover, topTakeover), "b1")?.id)
        assertEquals("to_other", selectChatBannerTakeover(listOf(otherBotTakeover), "b1")?.id)
        assertNull(selectChatBannerTakeover(emptyList(), "b1"))

        assertTrue(isTaskCoveredByTopTakeover(takeoverTask, topTakeover, listOf(topTakeover), "b1"))
        assertTrue(visibleBlockedTasksForDock(listOf(takeoverTask), listOf(topTakeover), "b1").isEmpty())

        // Non-takeover desktop task remains visible in bottom dock
        assertEquals(
            listOf("tsk_appr"),
            visibleBlockedTasksForDock(listOf(takeoverTask, desktopApprovalTask), listOf(topTakeover), "b1").map { it.id },
        )

        // Second waiting_takeover task with distinct taskId remains visible while first is on top
        val secondTakeover = TakeoverRequest(id = "to_2", target = "host:mac:virtual:2", botId = "b1", taskId = "tsk_to_2")
        assertEquals(
            listOf("tsk_to_2"),
            visibleBlockedTasksForDock(listOf(takeoverTask, secondTakeoverTask), listOf(topTakeover, secondTakeover), "b1").map { it.id },
        )

        // Bot-level takeover without taskId hides same-bot waiting_takeover task unless owned by another takeover
        val botLevelTakeover = TakeoverRequest(id = "to_bot", target = "host:mac:virtual:1", botId = "b1")
        assertTrue(visibleBlockedTasksForDock(listOf(takeoverTask), listOf(botLevelTakeover), "b1").isEmpty())
        assertEquals(
            listOf("tsk_to_1"),
            visibleBlockedTasksForDock(listOf(takeoverTask), listOf(botLevelTakeover, topTakeover), "b1").map { it.id },
        )

        // Empty takeovers or unrelated bot takeover never hide bottom dock
        assertEquals(listOf("tsk_to_1"), visibleBlockedTasksForDock(listOf(takeoverTask), emptyList(), "b1").map { it.id })
        assertEquals(listOf("tsk_to_1"), visibleBlockedTasksForDock(listOf(takeoverTask), listOf(otherBotTakeover), "b1").map { it.id })
    }

    @Test
    fun chatTakeoverBannerModelCollapsesToSingleSlimRowAndExpandsFully() {
        val longReason = "Finish auth at https://example.com/auth/callback?file=/home/acer/srv/pebble/long/path\nLine 2\nLine 3"

        val mobileCollapsed = resolveChatTakeoverBannerModel(
            titleBase = "人工接管",
            deviceName = "Mac mini 虚拟屏",
            botName = "OpsBot",
            takeoverBotId = "ops",
            activeBotId = "ops",
            reason = longReason,
            compact = true,
            expanded = false,
        )
        assertEquals("人工接管", mobileCollapsed.headerTitle)
        assertTrue(mobileCollapsed.canExpand)
        assertFalse(mobileCollapsed.showExpandedDetails)
        assertFalse(mobileCollapsed.showExpandedDeviceInfo)
        assertFalse(mobileCollapsed.showReason)
        assertTrue(mobileCollapsed.showHeaderActions)
        assertFalse(mobileCollapsed.showHeaderCancel)
        assertFalse(mobileCollapsed.showExpandedActions)

        val mobileExpanded = resolveChatTakeoverBannerModel(
            titleBase = "人工接管",
            deviceName = "Mac mini 虚拟屏",
            botName = "OtherBot",
            takeoverBotId = "other",
            activeBotId = "ops",
            reason = longReason,
            compact = true,
            expanded = true,
        )
        assertEquals("人工接管", mobileExpanded.headerTitle)
        assertEquals("Mac mini 虚拟屏 · OtherBot", mobileExpanded.deviceInfo)
        assertTrue(mobileExpanded.showExpandedDetails)
        assertTrue(mobileExpanded.showExpandedDeviceInfo)
        assertTrue(mobileExpanded.showReason)
        assertEquals(longReason, mobileExpanded.reason)
        assertFalse(mobileExpanded.showHeaderActions)
        assertTrue(mobileExpanded.showExpandedActions)

        val wideCollapsed = resolveChatTakeoverBannerModel(
            titleBase = "人工接管",
            deviceName = "Mac mini 虚拟屏",
            botName = "OpsBot",
            takeoverBotId = "ops",
            activeBotId = "ops",
            reason = longReason,
            compact = false,
            expanded = false,
        )
        assertEquals("人工接管 · Mac mini 虚拟屏", wideCollapsed.headerTitle)
        assertTrue(wideCollapsed.canExpand)
        assertFalse(wideCollapsed.showExpandedDetails)
        assertFalse(wideCollapsed.showReason)
        assertTrue(wideCollapsed.showHeaderActions)
        assertTrue(wideCollapsed.showHeaderCancel)
        assertFalse(wideCollapsed.showExpandedActions)

        val wideExpanded = resolveChatTakeoverBannerModel(
            titleBase = "人工接管",
            deviceName = "Mac mini 虚拟屏",
            botName = "OpsBot",
            takeoverBotId = "ops",
            activeBotId = "ops",
            reason = longReason,
            compact = false,
            expanded = true,
        )
        assertTrue(wideExpanded.showExpandedDetails)
        assertFalse(wideExpanded.showExpandedDeviceInfo)
        assertTrue(wideExpanded.showReason)
        assertTrue(wideExpanded.showHeaderActions)
        assertTrue(wideExpanded.showHeaderCancel)
        assertFalse(wideExpanded.showExpandedActions)
    }
}
