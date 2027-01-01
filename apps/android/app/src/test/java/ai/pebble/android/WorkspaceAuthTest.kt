package ai.pebble.android

import ai.pebble.android.data.AddNodeWorkspaceResponse
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotUpdate
import ai.pebble.android.data.ClusterHostView
import ai.pebble.android.data.ClusterNodeView
import ai.pebble.android.data.CreateBotRequest
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.NodeAuthorizedWorkspace
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.NodeSettings
import ai.pebble.android.data.NodeWorkspace
import ai.pebble.android.data.NodeWorkspacesResponse
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PermissionCapabilities
import ai.pebble.android.data.PermissionOption
import ai.pebble.android.data.RemoveNodeWorkspaceResponse
import ai.pebble.android.data.SettingsData
import ai.pebble.android.data.buildHubExceptionFromResponse
import ai.pebble.android.data.buildNodeWorkspacePolicyBody
import ai.pebble.android.data.buildNodeWorkspacePolicyPath
import ai.pebble.android.data.buildNodeWorkspacesPath
import ai.pebble.android.data.canEditPeerWorkspaces
import ai.pebble.android.data.clampBotPermissionModeSelectionFor
import ai.pebble.android.data.fallbackAuthorizedWorkspaces
import ai.pebble.android.data.isWorkspaceBoundToProjectError
import ai.pebble.android.data.resolveEffectiveBotPermissionModeFor
import ai.pebble.android.data.resolveExplicitBotPermissionModeFor
import ai.pebble.android.data.resolveGlobalPermissionModeFor
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.buildChatSettingsPatch
import ai.pebble.android.ui.chat.extractUpdateApprovalDetails
import ai.pebble.android.ui.chat.extractWorkspaceAuthDetails
import ai.pebble.android.ui.chat.isHighRiskApproval
import ai.pebble.android.ui.chat.isUpdateApproval
import ai.pebble.android.ui.chat.formatApprovalRawInput
import ai.pebble.android.ui.chat.hasApprovalRawInput
import ai.pebble.android.ui.chat.parseApprovalRawInput
import ai.pebble.android.ui.chat.resolveApprovalActions
import okio.Buffer
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class WorkspaceAuthTest {

    @Test
    fun decodesNodeWorkspacesModelsAndFallbackHelpers() {
        val resp = HubJson.decodeFromString<NodeWorkspacesResponse>(
            """
            {
              "homeDir": "/Users/alice",
              "workspaces": [
                {
                  "id": "ws-1",
                  "name": "codespace",
                  "path": "/Users/alice/codespace",
                  "displayPath": "~/codespace",
                  "exists": true
                },
                {
                  "id": "ws-2",
                  "name": "pebble-app",
                  "path": "/Users/alice/codespace/pebble-app",
                  "projectId": "pebble",
                  "exists": false
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals("/Users/alice", resp.homeDir)
        assertEquals(2, resp.workspaces.size)

        val first = resp.workspaces[0]
        assertEquals("ws-1", first.id)
        assertEquals("~/codespace", first.displayLabel)
        assertFalse(first.isSyncedProject)
        assertFalse(first.isMissing)

        val second = resp.workspaces[1]
        assertEquals("ws-2", second.id)
        assertEquals("/Users/alice/codespace/pebble-app", second.displayLabel)
        assertTrue(second.isSyncedProject)
        assertTrue(second.isMissing)

        val addResp = HubJson.decodeFromString<AddNodeWorkspaceResponse>(
            """
            {
              "workspace": {
                "id": "ws-3",
                "name": "work",
                "path": "/Users/alice/work",
                "displayPath": "~/work",
                "exists": true
              },
              "workspaces": [
                { "id": "ws-3", "name": "work", "path": "/Users/alice/work", "displayPath": "~/work" }
              ]
            }
            """.trimIndent(),
        )
        assertEquals("ws-3", addResp.workspace?.id)
        assertEquals(1, addResp.workspaces.size)

        val removeResp = HubJson.decodeFromString<RemoveNodeWorkspaceResponse>(
            """{"ok":true,"workspaces":[]}""",
        )
        assertTrue(removeResp.ok)
        assertTrue(removeResp.workspaces.isEmpty())

        val offlineFallback = fallbackAuthorizedWorkspaces(
            listOf(
                NodeWorkspace(
                    id = "ws-off",
                    name = "repo",
                    path = "/srv/repo",
                    displayPath = "~/repo",
                    projectId = "proj-1",
                    exists = false,
                ),
            ),
        )
        assertEquals(1, offlineFallback.size)
        assertEquals("~/repo", offlineFallback.single().displayLabel)
        assertTrue(offlineFallback.single().isSyncedProject)
        assertTrue(offlineFallback.single().isMissing)
        assertTrue(fallbackAuthorizedWorkspaces(null).isEmpty())

        assertTrue(canEditPeerWorkspaces(MeshPeerItem(id = "self", name = "Self", isSelf = true, online = true, scheduleMode = "auto")))
        assertTrue(canEditPeerWorkspaces(MeshPeerItem(id = "self", name = "Self", isSelf = true, online = false, scheduleMode = "auto")))
        assertTrue(canEditPeerWorkspaces(MeshPeerItem(id = "mac", name = "Mac", isSelf = false, online = true, scheduleMode = "on_demand")))
        assertFalse(canEditPeerWorkspaces(MeshPeerItem(id = "mac", name = "Mac", isSelf = false, online = false, scheduleMode = "auto")))
        assertFalse(canEditPeerWorkspaces(MeshPeerItem(id = "phone", name = "Phone", isSelf = false, online = true, scheduleMode = "client_only")))
        assertFalse(canEditPeerWorkspaces(null))
    }

    @Test
    fun buildsEncodedNodeWorkspacesPathsAndDetectsBoundProjectError() {
        assertEquals("/api/node/workspaces", buildNodeWorkspacesPath())
        assertEquals("/api/node/workspaces", buildNodeWorkspacesPath(peerId = "   "))
        assertEquals(
            "/api/node/workspaces?peerId=peer%2Fmac%20mini",
            buildNodeWorkspacesPath(peerId = " peer/mac mini "),
        )
        assertEquals(
            "/api/node/workspaces/ws%2F1?peerId=mac-mini",
            buildNodeWorkspacesPath(id = "ws/1", peerId = "mac-mini"),
        )
        assertEquals(
            "/api/node/workspaces/ws-local",
            buildNodeWorkspacesPath(id = "ws-local", peerId = null),
        )

        val boundErr = buildHubExceptionFromResponse(
            status = 409,
            bytes = """{"error":"workspace is bound to a synced project","code":"workspace_bound_to_project"}""".toByteArray(),
        )
        assertEquals(409, boundErr.status)
        assertEquals(HubException.CODE_WORKSPACE_BOUND_TO_PROJECT, boundErr.code)
        assertTrue(boundErr.isWorkspaceBoundToProject)
        assertTrue(isWorkspaceBoundToProjectError(boundErr))

        val boundByMsg = HubException(
            message = "cannot delete: workspace_bound_to_project",
            status = 409,
            code = "",
        )
        assertTrue(isWorkspaceBoundToProjectError(boundByMsg))

        val otherConflict = HubException(message = "already exists", status = 409, code = "conflict")
        assertFalse(isWorkspaceBoundToProjectError(otherConflict))
        assertFalse(isWorkspaceBoundToProjectError(IllegalStateException("nope")))
    }

    @Test
    fun parsesWorkspaceAuthRawInputFromObjectAndJsonString() {
        val fromObject = HubJson.decodeFromString<PendingApproval>(
            """
            {
              "id": "apr-1",
              "botId": "bot-1",
              "deviceId": "fallback-dev",
              "taskTitle": "Fallback Task",
              "toolName": "workspace_auth",
              "kind": "workspace_auth",
              "rawInput": {
                "deviceId": "mac-mini",
                "deviceName": "Mac mini",
                "path": "/Users/alice/codespace/demo",
                "taskTitle": "Build Android APK",
                "taskSummary": "Run gradle test in ~/codespace/demo"
              },
              "options": [
                { "id": "once", "kind": "allow_once", "label": "Allow once" },
                { "id": "always", "kind": "allow_always" },
                { "id": "deny", "kind": "reject", "label": "Deny" }
              ]
            }
            """.trimIndent(),
        )
        val detailsObj = extractWorkspaceAuthDetails(fromObject)
        assertNotNull(detailsObj)
        assertEquals("mac-mini", detailsObj!!.deviceId)
        assertEquals("Mac mini", detailsObj.deviceName)
        assertEquals("/Users/alice/codespace/demo", detailsObj.path)
        assertEquals("Build Android APK", detailsObj.taskTitle)
        assertEquals("Run gradle test in ~/codespace/demo", detailsObj.taskSummary)
        assertTrue(detailsObj.hasContent)
        assertEquals("", fromObject.options!![1].label)

        val fromJsonString = HubJson.decodeFromString<PendingApproval>(
            """
            {
              "id": "apr-2",
              "botId": "bot-1",
              "deviceId": "linux-box",
              "taskTitle": "Sync repo",
              "toolName": "workspace_auth",
              "kind": "workspace_auth",
              "rawInput": "{\"path\":\" /srv/work/app \",\"taskSummary\":\"Check git status\"}"
            }
            """.trimIndent(),
        )
        val detailsStr = extractWorkspaceAuthDetails(fromJsonString)
        assertNotNull(detailsStr)
        assertEquals("linux-box", detailsStr!!.deviceId)
        assertEquals("linux-box", detailsStr.deviceName)
        assertEquals("/srv/work/app", detailsStr.path)
        assertEquals("Sync repo", detailsStr.taskTitle)
        assertEquals("Check git status", detailsStr.taskSummary)

        val nonWsApproval = PendingApproval(
            id = "apr-3",
            botId = "bot-1",
            toolName = "bash",
            kind = "shell",
            rawInput = buildJsonObject { put("command", "ls -la") },
        )
        assertNull(extractWorkspaceAuthDetails(nonWsApproval))
        assertTrue(hasApprovalRawInput(nonWsApproval.rawInput))
        assertTrue(formatApprovalRawInput(nonWsApproval.rawInput).contains("\"command\": \"ls -la\""))

        assertNull(parseApprovalRawInput(null))
        assertNull(parseApprovalRawInput(JsonNull))
        assertNull(parseApprovalRawInput(JsonPrimitive("   ")))
        assertNull(parseApprovalRawInput(JsonPrimitive("not-json")))
        assertNull(parseApprovalRawInput(JsonPrimitive("[1, 2, 3]")))
        assertFalse(hasApprovalRawInput(JsonNull))
        assertFalse(hasApprovalRawInput(JsonPrimitive("   ")))
        assertEquals("plain text", formatApprovalRawInput(JsonPrimitive(" plain text ")))
    }

    @Test
    fun mapsApprovalActionLabelsForWorkspaceAuthAndStandardApprovals() {
        val prevLang = L.lang
        try {
            L.lang = "en"

            val wsApproval = PendingApproval(
                id = "apr-ws",
                botId = "bot-1",
                toolName = "workspace_auth",
                kind = "workspace_auth",
                options = listOf(
                    PermissionOption(id = "o1", kind = "allow_once", label = "Server once"),
                    PermissionOption(id = "o2", kind = "allow_always", label = "Server always"),
                    PermissionOption(id = "o3", kind = "reject", label = "Server deny"),
                ),
            )
            val wsActions = resolveApprovalActions(wsApproval) { L.t(it) }
            assertEquals(L.t("approvalWorkspaceAllowOnce"), wsActions.allowOnceLabel)
            assertEquals(L.t("approvalWorkspaceAllowAlways"), wsActions.allowAlwaysLabel)
            assertEquals(L.t("approvalReject"), wsActions.rejectLabel)
            assertTrue(wsActions.showAllowAlways)
            assertEquals("o1", wsActions.allowOnceOpt?.id)
            assertEquals("o2", wsActions.allowAlwaysOpt?.id)
            assertEquals("o3", wsActions.rejectOpt?.id)

            val wsNoOptions = PendingApproval(
                id = "apr-ws-empty",
                botId = "bot-1",
                toolName = "workspace_auth",
                kind = "workspace_auth",
                options = emptyList(),
            )
            assertTrue(resolveApprovalActions(wsNoOptions) { L.t(it) }.showAllowAlways)

            val wsOnlyOnce = PendingApproval(
                id = "apr-ws-once",
                botId = "bot-1",
                toolName = "workspace_auth",
                kind = "workspace_auth",
                options = listOf(
                    PermissionOption(id = "o1", kind = "allow_once", label = ""),
                    PermissionOption(id = "o3", kind = "reject", label = ""),
                ),
            )
            assertFalse(resolveApprovalActions(wsOnlyOnce) { L.t(it) }.showAllowAlways)

            val shellCustom = PendingApproval(
                id = "apr-shell",
                botId = "bot-1",
                toolName = "bash",
                kind = "shell",
                options = listOf(
                    PermissionOption(id = "s1", kind = "allow_once", label = "Run Once"),
                    PermissionOption(id = "s2", kind = "allow_always", label = "Always Run"),
                    PermissionOption(id = "s3", kind = "reject", label = "Block"),
                ),
            )
            val shellCustomActions = resolveApprovalActions(shellCustom) { L.t(it) }
            assertEquals("Run Once", shellCustomActions.allowOnceLabel)
            assertEquals("Always Run", shellCustomActions.allowAlwaysLabel)
            assertEquals("Block", shellCustomActions.rejectLabel)
            assertTrue(shellCustomActions.showAllowAlways)

            val shellFallback = PendingApproval(
                id = "apr-shell-fb",
                botId = "bot-1",
                toolName = "bash",
                kind = "shell",
                options = listOf(
                    PermissionOption(id = "s1", kind = "allow_once", label = "   "),
                    PermissionOption(id = "s3", kind = "reject", label = ""),
                ),
            )
            val shellFallbackActions = resolveApprovalActions(shellFallback) { L.t(it) }
            assertEquals(L.t("approvalAllowOnce"), shellFallbackActions.allowOnceLabel)
            assertEquals(L.t("approvalAllowAlways"), shellFallbackActions.allowAlwaysLabel)
            assertEquals(L.t("approvalReject"), shellFallbackActions.rejectLabel)
            assertFalse(shellFallbackActions.showAllowAlways)

            val updateApproval = HubJson.decodeFromString<PendingApproval>(
                """
                {
                  "id": "apr-upd-1",
                  "botId": "chief",
                  "toolName": "pebble.update.apply",
                  "kind": "update",
                  "expiresAt": "2027-01-02T00:00:00Z",
                  "rawInput": {
                    "hostName": "Mac mini",
                    "hostPlatform": "darwin/arm64",
                    "currentVersion": "0.8.9",
                    "targetVersion": "0.8.10",
                    "source": "local",
                    "localPath": "/tmp/Pebble.app",
                    "sha256": "deadbeef"
                  },
                  "options": [
                    { "id": "upgrade_graceful", "kind": "allow_once", "label": "Graceful upgrade" },
                    { "id": "upgrade_immediate", "kind": "allow_once", "label": "Restart now" },
                    { "id": "reject", "kind": "reject", "label": "Reject" }
                  ]
                }
                """.trimIndent(),
            )
            assertTrue(isUpdateApproval(updateApproval))
            assertTrue(isHighRiskApproval(updateApproval))
            val updDetails = extractUpdateApprovalDetails(updateApproval)
            assertEquals("Mac mini", updDetails?.hostLabel)
            assertEquals("0.8.9 -> 0.8.10", updDetails?.versionChange)
            assertEquals("deadbeef", updDetails?.sha256)
            val updActions = resolveApprovalActions(updateApproval) { L.t(it) }
            assertTrue(updActions.isUpdate)
            assertEquals("upgrade_graceful", updActions.allowOnceOpt?.id)
            assertEquals("upgrade_immediate", updActions.immediateOpt?.id)
            assertEquals("reject", updActions.rejectOpt?.id)
            assertFalse(updActions.showAllowAlways)

            val requiredKeys = listOf(
                "peerAuthorizedFoldersTitle",
                "peerAuthorizedFoldersHint",
                "peerAuthorizedFoldersEmpty",
                "peerAuthorizedFolderPathPlaceholder",
                "peerAuthorizedFolderAddBtn",
                "peerAuthorizedFolderRemoveBtn",
                "peerAuthorizedFolderRemoveConfirm",
                "peerAuthorizedFolderSyncedBadge",
                "peerAuthorizedFolderBoundHint",
                "peerAuthorizedFolderOfflineHint",
                "peerAuthorizedFolderMissingBadge",
                "permKind_workspace_auth",
                "approvalWorkspaceDeviceLabel",
                "approvalWorkspacePathLabel",
                "approvalWorkspaceTaskLabel",
                "approvalWorkspaceAllowOnce",
                "approvalWorkspaceAllowAlways",
            )
            for (lang in listOf("en", "zh-CN")) {
                L.lang = lang
                for (key in requiredKeys) {
                    val value = L.t(key)
                    assertNotEquals("Missing translation for $key in $lang", key, value)
                    assertTrue("Empty translation for $key in $lang", value.isNotBlank())
                }
                val confirm = L.t("peerAuthorizedFolderRemoveConfirm", mapOf("path" to "~/codespace"))
                assertTrue(confirm.contains("~/codespace"))
                assertFalse(confirm.contains("{path}"))
            }
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun decodesPermissionModeInheritedAndResolvesGlobalLinkage() {
        val inheritedBot = HubJson.decodeFromString<BotStatus>(
            """{"id":"b1","name":"Bot 1","harness":"claude","permissionMode":"ask","permissionModeInherited":true}""",
        )
        assertTrue(inheritedBot.permissionModeInherited)
        assertEquals("", resolveExplicitBotPermissionModeFor(inheritedBot))

        val explicitBot = HubJson.decodeFromString<BotStatus>(
            """{"id":"b2","name":"Bot 2","harness":"claude","permissionMode":"plan","permissionModeInherited":false}""",
        )
        assertFalse(explicitBot.permissionModeInherited)
        assertEquals("plan", resolveExplicitBotPermissionModeFor(explicitBot))

        val legacyBot = HubJson.decodeFromString<BotStatus>(
            """{"id":"b3","name":"Bot 3","harness":"claude","permissionMode":"edit"}""",
        )
        assertFalse(legacyBot.permissionModeInherited)
        assertEquals("ask", resolveExplicitBotPermissionModeFor(legacyBot))

        val settingsAsk = SettingsData(
            defaultPermissionMode = "ask",
            harnesses = listOf(
                HarnessInfo(
                    id = "claude",
                    permissions = PermissionCapabilities(modes = listOf("auto", "ask", "plan")),
                ),
                HarnessInfo(
                    id = "limited",
                    permissions = PermissionCapabilities(modes = listOf("auto", "plan")),
                ),
            ),
        )
        val settingsPlan = settingsAsk.copy(defaultPermissionMode = "plan")

        assertEquals("ask", resolveGlobalPermissionModeFor(settingsAsk, "claude"))
        assertEquals("auto", resolveGlobalPermissionModeFor(settingsAsk, "limited"))
        assertEquals("plan", resolveGlobalPermissionModeFor(settingsPlan, "limited"))

        // Follow-global selection stays empty even when switching harnesses
        assertEquals("", clampBotPermissionModeSelectionFor("", settingsAsk, "limited"))
        assertEquals("", clampBotPermissionModeSelectionFor("   ", settingsAsk, "limited"))
        assertEquals("auto", clampBotPermissionModeSelectionFor("ask", settingsAsk, "limited"))
        assertEquals("plan", clampBotPermissionModeSelectionFor("plan", settingsAsk, "limited"))

        // Inherited bot immediately tracks global permission mode changes
        assertEquals("ask", resolveEffectiveBotPermissionModeFor(inheritedBot, settingsAsk, "claude"))
        assertEquals("plan", resolveEffectiveBotPermissionModeFor(inheritedBot, settingsPlan, "claude"))
        // Explicit override bot keeps its own mode when global changes
        assertEquals("plan", resolveEffectiveBotPermissionModeFor(explicitBot, settingsAsk, "claude"))

        // Serialization preserves explicit "" (follow global) and omits null
        val createFollowGlobal = CreateBotRequest(
            id = "bot-follow",
            name = "Follow Bot",
            harness = "claude",
            permissionMode = "",
        ).toBodyMap()
        assertTrue(createFollowGlobal.containsKey("permissionMode"))
        assertEquals("", createFollowGlobal["permissionMode"])

        val createExplicit = CreateBotRequest(
            id = "bot-ask",
            name = "Ask Bot",
            harness = "claude",
            permissionMode = "ask",
        ).toBodyMap()
        assertEquals("ask", createExplicit["permissionMode"])

        val createOmitted = CreateBotRequest(
            id = "bot-nil",
            name = "Nil Bot",
            harness = "claude",
            permissionMode = null,
        ).toBodyMap()
        assertFalse(createOmitted.containsKey("permissionMode"))

        val updateFollowGlobal = BotUpdate(permissionMode = "").toBodyMap()
        assertTrue(updateFollowGlobal.containsKey("permissionMode"))
        assertEquals("", updateFollowGlobal["permissionMode"])

        val updateOmitted = BotUpdate(name = "Renamed").toBodyMap()
        assertFalse(updateOmitted.containsKey("permissionMode"))

        // ChatSettings patch supports switching between explicit override and follow-global ("")
        assertEquals(
            mapOf("permissionMode" to ""),
            buildChatSettingsPatch(
                currentHarness = "claude",
                currentExplicitModel = "",
                currentPermMode = "plan",
                nextHarness = "claude",
                nextModel = "",
                nextPermMode = "",
                allowEmptyPermMode = true,
            ),
        )
        assertEquals(
            mapOf("permissionMode" to "ask"),
            buildChatSettingsPatch(
                currentHarness = "claude",
                currentExplicitModel = "",
                currentPermMode = "",
                nextHarness = "claude",
                nextModel = "",
                nextPermMode = "ask",
                allowEmptyPermMode = true,
            ),
        )
        assertTrue(
            buildChatSettingsPatch(
                currentHarness = "claude",
                currentExplicitModel = "",
                currentPermMode = "",
                nextHarness = "claude",
                nextModel = "",
                nextPermMode = "",
                allowEmptyPermMode = true,
            ).isEmpty(),
        )
        assertTrue(
            buildChatSettingsPatch(
                currentHarness = "claude",
                currentExplicitModel = "",
                currentPermMode = "plan",
                nextHarness = "claude",
                nextModel = "",
                nextPermMode = "",
                allowEmptyPermMode = false,
            ).isEmpty(),
        )
    }

    @Test
    fun decodesRestrictWorkspacesAndBuildsWorkspacePolicyPutRequest() {
        val wsRespOn = HubJson.decodeFromString<NodeWorkspacesResponse>(
            """{"homeDir":"/home/dev","workspaces":[],"restrictWorkspaces":true}""",
        )
        assertTrue(wsRespOn.restrictWorkspaces)

        val wsRespDefault = HubJson.decodeFromString<NodeWorkspacesResponse>(
            """{"homeDir":"/home/dev","workspaces":[]}""",
        )
        assertFalse(wsRespDefault.restrictWorkspaces)

        val addResp = HubJson.decodeFromString<AddNodeWorkspaceResponse>(
            """{"workspaces":[],"restrictWorkspaces":true}""",
        )
        assertEquals(true, addResp.restrictWorkspaces)

        val removeResp = HubJson.decodeFromString<RemoveNodeWorkspaceResponse>(
            """{"ok":true,"workspaces":[],"restrictWorkspaces":false}""",
        )
        assertEquals(false, removeResp.restrictWorkspaces)

        val peerOn = HubJson.decodeFromString<MeshPeerItem>(
            """{"id":"mac-mini","name":"Mac mini","online":true,"restrictWorkspaces":true}""",
        )
        assertTrue(peerOn.restrictWorkspaces)

        val peerDefault = HubJson.decodeFromString<MeshPeerItem>(
            """{"id":"mac-mini","name":"Mac mini","online":true}""",
        )
        assertFalse(peerDefault.restrictWorkspaces)

        val hostOn = HubJson.decodeFromString<ClusterHostView>(
            """{"hostId":"h1","name":"Host 1","restrictWorkspaces":true}""",
        )
        assertTrue(hostOn.restrictWorkspaces)

        val clusterNodeOn = HubJson.decodeFromString<ClusterNodeView>(
            """{"id":"n1","name":"Node 1","restrictWorkspaces":true}""",
        )
        assertTrue(clusterNodeOn.restrictWorkspaces)

        val nodeInfoOn = HubJson.decodeFromString<NodeInfo>(
            """{"id":"n1","restrictWorkspaces":true}""",
        )
        assertTrue(nodeInfoOn.restrictWorkspaces)

        val nodeSettingsOn = HubJson.decodeFromString<NodeSettings>(
            """{"id":"h1","name":"Self","restrictWorkspaces":true}""",
        )
        assertTrue(nodeSettingsOn.restrictWorkspaces)

        assertEquals("/api/node/workspaces/policy", buildNodeWorkspacePolicyPath())
        assertEquals("/api/node/workspaces/policy", buildNodeWorkspacePolicyPath("   "))
        assertEquals(
            "/api/node/workspaces/policy?peerId=peer%2Fmac%20mini",
            buildNodeWorkspacePolicyPath(" peer/mac mini "),
        )
        assertEquals(mapOf("restrictWorkspaces" to true), buildNodeWorkspacePolicyBody(true))
        assertEquals(mapOf("restrictWorkspaces" to false), buildNodeWorkspacePolicyBody(false))

        val client = ApiClient(base = "http://127.0.0.1:3789", token = "tok-test")
        val localReq = client.buildRequest(
            path = buildNodeWorkspacePolicyPath(null),
            method = "PUT",
            body = buildNodeWorkspacePolicyBody(true),
        )
        assertEquals("PUT", localReq.method)
        assertEquals("http://127.0.0.1:3789/api/node/workspaces/policy", localReq.url.toString())
        val localBuf = Buffer()
        localReq.body!!.writeTo(localBuf)
        assertEquals("""{"restrictWorkspaces":true}""", localBuf.readUtf8())

        val remoteReq = client.buildRequest(
            path = buildNodeWorkspacePolicyPath("peer/mac mini"),
            method = "PUT",
            body = buildNodeWorkspacePolicyBody(false),
        )
        assertEquals("PUT", remoteReq.method)
        assertEquals(
            "http://127.0.0.1:3789/api/node/workspaces/policy?peerId=peer%2Fmac%20mini",
            remoteReq.url.toString(),
        )
        val remoteBuf = Buffer()
        remoteReq.body!!.writeTo(remoteBuf)
        assertEquals("""{"restrictWorkspaces":false}""", remoteBuf.readUtf8())

        val prevLang = L.lang
        try {
            val newKeys = listOf(
                "permDefaultMode",
                "permGlobalModeDesc",
                "permModeFollowGlobal",
                "permModeFollowGlobalShort",
                "peerWorkspaceRestrictTitle",
                "peerWorkspaceRestrictOffSummary",
                "peerWorkspaceRestrictOnSummary",
                "peerWorkspaceRestrictHint",
            )
            for (lang in listOf("en", "zh-CN")) {
                L.lang = lang
                for (key in newKeys) {
                    val value = L.t(key)
                    assertNotEquals("Missing translation for $key in $lang", key, value)
                    assertTrue("Empty translation for $key in $lang", value.isNotBlank())
                }
                val rendered = L.t("permModeFollowGlobal", mapOf("mode" to L.t("permMode_auto")))
                assertTrue(rendered.contains(L.t("permMode_auto")))
                assertFalse(rendered.contains("{mode}"))
            }
        } finally {
            L.lang = prevLang
        }
    }
}
