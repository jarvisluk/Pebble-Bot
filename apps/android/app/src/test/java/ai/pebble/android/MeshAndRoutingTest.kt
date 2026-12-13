package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotUpdate
import ai.pebble.android.data.ClusterStatus
import ai.pebble.android.data.CreateBotRequest
import ai.pebble.android.data.DesktopState
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.MeshDeviceScheduleResp
import ai.pebble.android.data.MeshStatus
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.NodeWorkspace
import ai.pebble.android.data.PermissionCapabilities
import ai.pebble.android.data.SettingsData
import ai.pebble.android.data.TaskPlacementView
import ai.pebble.android.data.supportsNativeSandboxFor
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.buildChatSettingsPatch
import ai.pebble.android.ui.chat.formatTaskRouting
import ai.pebble.android.ui.chat.taskPlacementModeKey
import ai.pebble.android.ui.settings.NODE_PRIORITY_TIERS
import ai.pebble.android.ui.settings.nodePriorityDescKey
import ai.pebble.android.ui.settings.nodePriorityLabelKey
import ai.pebble.android.ui.settings.nodePriorityTierDesc
import ai.pebble.android.ui.settings.nodePriorityTierText
import ai.pebble.android.ui.settings.normalizeNodePriorityTier
import ai.pebble.android.ui.settings.shortMeshPeerId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MeshAndRoutingTest {

    @Test
    fun botWorkspaceSandboxSerializationAndHarnessCapabilityCheck() {
        val status = HubJson.decodeFromString<BotStatus>(
            """
            {
              "id": "dev-bot",
              "name": "Dev Bot",
              "harness": "claude",
              "workspaceSandbox": true
            }
            """.trimIndent(),
        )
        assertTrue(status.workspaceSandbox)

        val defaultStatus = HubJson.decodeFromString<BotStatus>("""{"id":"plain"}""")
        assertFalse(defaultStatus.workspaceSandbox)

        val createReq = CreateBotRequest(
            id = "dev-bot",
            name = "Dev Bot",
            harness = "claude",
            workspaceSandbox = true,
        )
        assertEquals(true, createReq.toBodyMap()["workspaceSandbox"])

        val createOmitted = CreateBotRequest(id = "plain", name = "Plain", harness = "opencode")
        assertFalse(createOmitted.toBodyMap().containsKey("workspaceSandbox"))

        val patchOff = BotUpdate(workspaceSandbox = false).toBodyMap()
        assertEquals(mapOf("workspaceSandbox" to false), patchOff)

        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "defaultHarness": "claude",
              "harnesses": [
                {
                  "id": "claude",
                  "label": "Claude Code",
                  "installed": true,
                  "permissions": {
                    "modes": ["auto", "ask", "plan"],
                    "supportsNativeSandbox": true
                  }
                },
                {
                  "id": "codex",
                  "label": "Codex",
                  "installed": true,
                  "permissionCapabilities": {
                    "modes": ["auto", "ask"],
                    "supportsNativeSandbox": true
                  }
                },
                {
                  "id": "opencode",
                  "label": "OpenCode",
                  "installed": true,
                  "permissions": {
                    "modes": ["auto"]
                  }
                }
              ]
            }
            """.trimIndent(),
        )
        assertTrue(supportsNativeSandboxFor(settings, "claude"))
        assertTrue(supportsNativeSandboxFor(settings, "codex"))
        assertFalse(supportsNativeSandboxFor(settings, "opencode"))
        assertFalse(supportsNativeSandboxFor(settings, "unknown"))
        assertFalse(supportsNativeSandboxFor(null, "claude"))

        val sandboxPatchOn = buildChatSettingsPatch(
            currentHarness = "claude",
            currentExplicitModel = "",
            currentPermMode = "auto",
            nextHarness = "claude",
            nextModel = "",
            nextPermMode = "auto",
            currentWorkspaceSandbox = false,
            nextWorkspaceSandbox = true,
        )
        assertEquals(mapOf("workspaceSandbox" to true), sandboxPatchOn)

        val sandboxPatchSwitchHarness = buildChatSettingsPatch(
            currentHarness = "claude",
            currentExplicitModel = "",
            currentPermMode = "auto",
            nextHarness = "opencode",
            nextModel = "",
            nextPermMode = "auto",
            currentWorkspaceSandbox = true,
            nextWorkspaceSandbox = false,
        )
        assertEquals(mapOf("harness" to "opencode", "workspaceSandbox" to false), sandboxPatchSwitchHarness)
    }

    @Test
    fun decodesSettingsNodePriorityMeshStatusNodesAndClusterPayload() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "node": {
                "id": "mac-studio",
                "name": "Mac Studio",
                "priorityTier": "primary",
                "priorityWeight": 90
              },
              "mesh": {
                "enabled": true,
                "peerId": "12D3KooWABCDEF0123456789XYZ",
                "listenAddrs": ["127.0.0.1:45123"],
                "relayAddr": "relay.pebble.local:443",
                "connectedPeers": ["12D3KooWPEER111111111111", "12D3KooWPEER222222222222"],
                "eventLogCount": 42
              }
            }
            """.trimIndent(),
        )
        assertEquals("mac-studio", settings.node?.id)
        assertEquals("Mac Studio", settings.node?.name)
        assertEquals("primary", settings.node?.priorityTier)
        assertEquals(90, settings.node?.priorityWeight)

        val mesh: MeshStatus? = settings.mesh
        assertNotNull(mesh)
        assertTrue(mesh!!.enabled)
        assertEquals("12D3KooWABCDEF0123456789XYZ", mesh.peerId)
        assertEquals(listOf("127.0.0.1:45123"), mesh.listenAddrs)
        assertEquals("relay.pebble.local:443", mesh.relayAddr)
        assertEquals(2, mesh.connectedPeers.size)
        assertEquals(42L, mesh.eventLogCount)

        val node = HubJson.decodeFromString<NodeInfo>(
            """
            {
              "id": "gpu-box",
              "name": "GPU Box",
              "os": "linux",
              "arch": "amd64",
              "connected": true,
              "priorityTier": "on_demand",
              "priorityWeight": 25,
              "activeTaskCount": 3,
              "onBattery": false,
              "rttMs": 14
            }
            """.trimIndent(),
        )
        assertEquals("on_demand", node.priorityTier)
        assertEquals(25, node.priorityWeight)
        assertEquals(3, node.activeTaskCount)
        assertEquals(3, node.effectiveActiveTaskCount)
        assertEquals(false, node.onBattery)
        assertEquals(14, node.rttMs)

        val cluster = HubJson.decodeFromString<ClusterStatus>(
            """
            {
              "selfHostId": "mac-studio",
              "activeHostId": "mac-studio",
              "hosts": [
                {
                  "hostId": "mac-studio",
                  "name": "Mac Studio",
                  "isSelf": true,
                  "priorityTier": "primary",
                  "priorityWeight": 90
                }
              ],
              "nodes": [
                {
                  "id": "gpu-box",
                  "name": "GPU Box",
                  "online": true,
                  "priorityTier": "on_demand",
                  "priorityWeight": 25,
                  "activeTaskCount": 2,
                  "rttMs": 18
                }
              ],
              "mesh": {
                "enabled": true,
                "peerId": "12D3KooWSELF",
                "connectedPeers": [],
                "eventLogCount": 7
              }
            }
            """.trimIndent(),
        )
        assertEquals("primary", cluster.hosts.first().priorityTier)
        assertEquals("on_demand", cluster.nodes.first().priorityTier)
        assertEquals(7L, cluster.mesh?.eventLogCount)
    }

    @Test
    fun priorityHelpersAndPeerIdFormatting() {
        assertEquals(listOf("primary", "standard", "on_demand", "client_only"), NODE_PRIORITY_TIERS)
        assertEquals("primary", normalizeNodePriorityTier("PRIMARY"))
        assertEquals("standard", normalizeNodePriorityTier(null))
        assertEquals("standard", normalizeNodePriorityTier("unknown"))
        assertEquals("on_demand", normalizeNodePriorityTier("on_demand"))
        assertEquals("client_only", normalizeNodePriorityTier("client_only"))

        assertEquals("12D3KooWAB…456789", shortMeshPeerId("12D3KooWABCDEF0123456789"))
        assertEquals("short-peer", shortMeshPeerId("short-peer"))

        val prevLang = L.lang
        try {
            for (lang in listOf("en", "zh-CN")) {
                L.lang = lang
                for (tier in NODE_PRIORITY_TIERS) {
                    val labelKey = nodePriorityLabelKey(tier)
                    val descKey = nodePriorityDescKey(tier)
                    val label = nodePriorityTierText(tier, L::t)
                    val desc = nodePriorityTierDesc(tier, L::t)
                    assertNotEquals(labelKey, label)
                    assertNotEquals(descKey, desc)
                    assertTrue(label.isNotBlank())
                    assertTrue(desc.isNotBlank())
                }
            }
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun taskPlacementDecodingAndRoutingFormattingAcrossAllModes() {
        val task = HubJson.decodeFromString<BotTask>(
            """
            {
              "id": "task-1",
              "botId": "bot-1",
              "kind": "worker",
              "status": "running",
              "deviceId": "win-pc",
              "placement": {
                "mode": "split_git_sync",
                "agentHostId": "mac-studio",
                "agentHostName": "Mac Studio",
                "targetDeviceId": "win-pc",
                "targetDeviceName": "Windows PC",
                "reason": "Routed agent host to higher-priority peer"
              }
            }
            """.trimIndent(),
        )
        assertNotNull(task.placement)
        assertEquals("split_git_sync", task.placement?.mode)

        val nodes = listOf(
            NodeInfo(id = "win-pc", name = "Windows PC"),
            NodeInfo(id = "linux-dev", name = "Linux Dev"),
        )

        val prevLang = L.lang
        try {
            L.lang = "en"
            val splitGit = formatTaskRouting(task.placement, task.deviceId, nodes, L::t)
            assertNotNull(splitGit)
            assertTrue(splitGit!!.isSplit)
            assertTrue(splitGit.isRemote)
            assertEquals("Git Sync", splitGit.badgeText)
            assertEquals("Runs on Mac Studio → Windows PC", splitGit.summary)
            assertEquals("Mac Studio", splitGit.agentHostLabel)
            assertEquals("Windows PC", splitGit.targetDeviceLabel)

            val localDirect = formatTaskRouting(
                TaskPlacementView(mode = "local_same_peer", agentHostId = "local", agentHostName = "local", targetDeviceId = "local", targetDeviceName = "local"),
                "local",
                nodes,
                L::t,
            )
            assertNotNull(localDirect)
            assertFalse(localDirect!!.isSplit)
            assertFalse(localDirect.isRemote)
            assertEquals("Direct (Local)", localDirect.badgeText)
            assertEquals("Direct (Local)", localDirect.summary)
            assertEquals("This Device", localDirect.agentHostLabel)

            val remoteDirect = formatTaskRouting(
                TaskPlacementView(mode = "remote_same_peer", agentHostId = "linux-dev", targetDeviceId = "linux-dev"),
                "linux-dev",
                nodes,
                L::t,
            )
            assertNotNull(remoteDirect)
            assertFalse(remoteDirect!!.isSplit)
            assertTrue(remoteDirect.isRemote)
            assertEquals("Direct on Target", remoteDirect.badgeText)
            assertEquals("Direct on Target · Linux Dev", remoteDirect.summary)

            val splitShell = formatTaskRouting(
                TaskPlacementView(mode = "split_remote_shell", agentHostId = "local", agentHostName = "Mac Studio", targetDeviceId = "linux-dev"),
                "linux-dev",
                nodes,
                L::t,
            )
            assertEquals("Remote Shell", splitShell?.badgeText)
            assertEquals("Runs on Mac Studio → Linux Dev", splitShell?.summary)

            val splitTools = formatTaskRouting(
                TaskPlacementView(mode = "split_remote_tools", agentHostId = "local", agentHostName = "Mac Studio", targetDeviceId = "win-pc"),
                "win-pc",
                nodes,
                L::t,
            )
            assertEquals("Remote Tools", splitTools?.badgeText)
            assertEquals("Runs on Mac Studio → Windows PC", splitTools?.summary)

            assertNull(formatTaskRouting(null, "local", nodes, L::t))
            assertNull(formatTaskRouting(TaskPlacementView(mode = ""), "local", nodes, L::t))

            L.lang = "zh-CN"
            val splitZh = formatTaskRouting(task.placement, task.deviceId, nodes, L::t)
            assertNotNull(splitZh)
            assertTrue(splitZh!!.summary.contains("Mac Studio"))
            assertTrue(splitZh.summary.contains("Windows PC"))
            assertFalse(splitZh.summary.contains("{host}"))
            assertFalse(splitZh.summary.contains("{target}"))
            for (mode in listOf("local_same_peer", "remote_same_peer", "split_git_sync", "split_remote_shell", "split_remote_tools")) {
                val key = taskPlacementModeKey(mode)
                assertTrue(key.isNotEmpty())
                assertNotEquals(key, L.t(key))
            }
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun decodesFlatMeshPeersScheduleAndDesktopSharingPayloads() {
        val settings = HubJson.decodeFromString<SettingsData>(
            """
            {
              "desktop": {
                "allowPeerView": true,
                "allowPeerControl": false
              }
            }
            """.trimIndent(),
        )
        val desktop = requireNotNull(settings.desktop)
        assertTrue(desktop.allowPeerView)
        assertFalse(desktop.allowPeerControl)

        val target = HubJson.decodeFromString<DesktopTarget>(
            """
            {
              "id": "host:mac-mini",
              "name": "Mac Mini",
              "isSelf": false,
              "allowPeerView": true,
              "allowPeerControl": false
            }
            """.trimIndent(),
        )
        assertEquals(false, target.isSelf)
        assertEquals(true, target.allowPeerView)
        assertEquals(false, target.allowPeerControl)

        val state = HubJson.decodeFromString<DesktopState>(
            """
            {
              "target": "local",
              "isSelf": true,
              "allowPeerView": true,
              "allowPeerControl": true
            }
            """.trimIndent(),
        )
        assertEquals(true, state.isSelf)
        assertEquals(true, state.allowPeerView)
        assertEquals(true, state.allowPeerControl)

        val cluster = HubJson.decodeFromString<ClusterStatus>(
            """
            {
              "selfHostId": "studio",
              "activeHostId": "studio",
              "deviceOrder": ["studio", "mini"],
              "onDemandDevices": ["win"],
              "deviceOrderUpdatedAt": "2026-12-13T10:00:00Z",
              "peers": [
                {
                  "id": "studio",
                  "name": "Mac Studio",
                  "isSelf": true,
                  "online": true,
                  "scheduleMode": "auto",
                  "scheduleRank": 1,
                  "allowPeerView": true,
                  "allowPeerControl": true,
                  "desktopTarget": "local",
                  "workspaces": [
                    { "id": "repo-1" }
                  ],
                  "harnesses": ["codex"],
                  "activeBots": [
                    { "id": "bot-1", "name": "Dev Bot" }
                  ]
                },
                {
                  "id": "win",
                  "name": "Windows PC",
                  "isSelf": false,
                  "online": true,
                  "scheduleMode": "on_demand",
                  "scheduleRank": 0,
                  "allowPeerView": false,
                  "allowPeerControl": false,
                  "desktopTarget": "host:win",
                  "canRemove": true
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals(listOf("studio", "mini"), cluster.deviceOrder)
        assertEquals(listOf("win"), cluster.onDemandDevices)
        assertEquals("2026-12-13T10:00:00Z", cluster.deviceOrderUpdatedAt)
        val peers = cluster.peers
        assertNotNull(peers)
        assertEquals(2, peers!!.size)
        assertTrue(peers[0].isSelf)
        assertEquals("auto", peers[0].scheduleMode)
        assertEquals(1, peers[0].scheduleRank)
        assertEquals(listOf(NodeWorkspace(id = "repo-1")), peers[0].workspaces)
        assertEquals("on_demand", peers[1].scheduleMode)
        assertFalse(peers[1].allowPeerView)
        assertTrue(peers[1].canRemove)

        val schedResp = HubJson.decodeFromString<MeshDeviceScheduleResp>(
            """
            {
              "deviceOrder": ["mini", "studio"],
              "onDemandDevices": ["win"],
              "updatedAt": "2026-12-13T10:05:00Z",
              "peers": []
            }
            """.trimIndent(),
        )
        assertEquals(listOf("mini", "studio"), schedResp.deviceOrder)
        assertEquals(listOf("win"), schedResp.onDemandDevices)
        assertEquals("2026-12-13T10:05:00Z", schedResp.updatedAt)
        assertEquals(0, schedResp.peers?.size)
    }
}
