package ai.pebble.android

import ai.pebble.android.data.AddNodeWorkspaceResponse
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.NodeAuthorizedWorkspace
import ai.pebble.android.data.NodeWorkspace
import ai.pebble.android.data.NodeWorkspacesResponse
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PermissionOption
import ai.pebble.android.data.RemoveNodeWorkspaceResponse
import ai.pebble.android.data.buildHubExceptionFromResponse
import ai.pebble.android.data.buildNodeWorkspacesPath
import ai.pebble.android.data.canEditPeerWorkspaces
import ai.pebble.android.data.fallbackAuthorizedWorkspaces
import ai.pebble.android.data.isWorkspaceBoundToProjectError
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.extractWorkspaceAuthDetails
import ai.pebble.android.ui.chat.formatApprovalRawInput
import ai.pebble.android.ui.chat.hasApprovalRawInput
import ai.pebble.android.ui.chat.parseApprovalRawInput
import ai.pebble.android.ui.chat.resolveApprovalActions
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
}
