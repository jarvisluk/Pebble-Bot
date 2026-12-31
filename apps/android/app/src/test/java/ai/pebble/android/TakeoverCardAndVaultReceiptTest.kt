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
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.hasDreamDemoteAction
import ai.pebble.android.ui.chat.isCardItemResolved
import ai.pebble.android.ui.chat.isVaultSaveCardCode
import ai.pebble.android.ui.chat.resolveActionCardItems
import ai.pebble.android.ui.chat.resolveCardItemStatusKey
import ai.pebble.android.ui.chat.resolveTakeoverActionBotId
import ai.pebble.android.ui.chat.resolveTakeoverActionDesktopTarget
import ai.pebble.android.ui.chat.resolveTakeoverCardDeviceName
import ai.pebble.android.ui.chat.resolveTakeoverProgressTerminalKey
import ai.pebble.android.ui.chat.resolveVaultCardErrorKey
import ai.pebble.android.ui.chat.resolveVaultKindLabelKey
import ai.pebble.android.ui.chat.resolveVaultSaveTerminalKey
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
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
}
